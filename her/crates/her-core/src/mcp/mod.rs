//! The MCP servers of an agent tree: started with the main session, shared by its sub-agents.
//!
//! Tools of deferred servers (the default) stay out of the tool list. The model sees one
//! catalog line per server, finds tools with `tool_search` and runs them with `call_tool`,
//! so the tool list and the system prompt never change during a session. Tools of direct
//! servers (and a deferred server's `direct_tools`) go into the tool list.

pub mod cache;
pub mod views;
pub(crate) mod tools;

use her_mcp::McpServer;
use her_mcp::McpTool;
use her_mcp::ServerContext;
use her_mcp::ServerStatus;
use her_mcp::ToolInfo;
use her_mcp::naming;
use her_mcp::search::SearchDoc;
use her_mcp::search::SearchIndex;
use her_protocol::EventMsg;
use her_protocol::McpExposure;
use her_protocol::McpServerConfig;
use her_protocol::McpServerState;
use her_tools::Tool;
use parking_lot::Mutex;
use serde_json::Value;
use std::collections::BTreeMap;
use std::collections::HashMap;
use std::collections::HashSet;
use std::path::Path;
use std::path::PathBuf;
use std::sync::Arc;
use std::sync::atomic::AtomicU64;
use std::sync::atomic::Ordering;
use std::time::Duration;
use std::time::Instant;
use tokio_util::sync::CancellationToken;

use crate::config::McpSettings;
use crate::emitter::Emitter;

/// Longest catalog section, in bytes.
const CATALOG_LIMIT: usize = 4096;
/// Longest one-line server description in the catalog, in characters.
const DESCRIPTION_LIMIT: usize = 250;
/// Longest server instructions shown to the model, in bytes.
pub(crate) const INSTRUCTIONS_LIMIT: usize = 16 * 1024;

/// her's OAuth client metadata document (mcp-design §13.8.3). The address is her's client
/// id, so it never changes; the file's source is `site/oauth/client.json`.
pub const CLIENT_METADATA_URL: Option<&str> = Some("https://hermesh.io/oauth/client.json");

const CATALOG_INTRO: &str = "Tools of these groups are not in your tool list. Find them with tool_search, then run them with call_tool.";

/// One offered tool, deferred or direct.
pub(crate) struct Entry {
    pub(crate) qualified: String,
    pub(crate) server: Arc<McpServer>,
    pub(crate) info: ToolInfo,
    pub(crate) parameters: Value,
    pub(crate) deferred: bool,
}

/// Every server's tools at one generation.
pub(crate) struct Catalog {
    pub(crate) generation: u64,
    pub(crate) entries: Vec<Entry>,
    /// BM25 over the deferred entries; `index_entries[i]` is the entry of document `i`.
    pub(crate) index: SearchIndex,
    pub(crate) index_entries: Vec<usize>,
    /// Tool-list tools: direct servers' tools and deferred servers' `direct_tools`.
    pub(crate) direct: Vec<Arc<dyn Tool>>,
}

impl Catalog {
    pub(crate) fn find(&self, qualified: &str) -> Option<&Entry> {
        self.entries.iter().find(|e| e.qualified == qualified)
    }
}

pub(crate) struct McpManager {
    /// Replaced whole when servers are added or taken out (`add`, `sync`).
    servers: Mutex<Arc<Vec<Arc<McpServer>>>>,
    /// Fallback catalog descriptions derived from the on-disk MCP cache at load/add/sync time,
    /// frozen per server so background startup never mutates the system prompt mid-session.
    descriptions: Mutex<HashMap<String, String>>,
    cache_lookup: Option<(PathBuf, PathBuf)>,
    /// What a server added later starts with (`add`).
    ctx: ServerContext,
    default_exposure: McpExposure,
    /// Servers added after the start, and those taken out with their generations: so the
    /// generation only grows, and every such change moves it.
    changes: AtomicU64,
    /// Every server, for the status callback, which must not keep them.
    made: Arc<Mutex<Vec<std::sync::Weak<McpServer>>>>,
    startup_wait: Duration,
    started: Instant,
    /// The main session's emitter, bound once it exists.
    events: Arc<Mutex<Option<Arc<Emitter>>>>,
    catalog: Mutex<Option<Arc<Catalog>>>,
    /// Tools already reported as not offered, so each is reported once.
    reported: Mutex<HashSet<String>>,
}

impl McpManager {
    /// `None` when there is nothing to start, unless the manager `grows`: Her's conversation
    /// takes up the connectors the owner connects later (`add`). `configs` are validated
    /// already; disabled ones are left out.
    pub(crate) fn new(
        configs: Vec<McpServerConfig>,
        settings: &McpSettings,
        http: Option<reqwest::Client>,
        roots: Vec<PathBuf>,
        cwd: PathBuf,
        project_root: Option<PathBuf>,
        grows: bool,
    ) -> Option<Arc<McpManager>> {
        let mut configs: Vec<McpServerConfig> = configs.into_iter().filter(|s| admitted(s, settings.her_home.as_deref())).collect();
        if (configs.is_empty() && !grows) || !settings.enabled {
            return None;
        }
        let events: Arc<Mutex<Option<Arc<Emitter>>>> = Arc::new(Mutex::new(None));
        let sink = events.clone();
        // Ready or failed: the result goes to the cache the 自定义 page reads.
        let cache = settings.cache_dir.clone().map(|dir| (dir, project_root.clone().unwrap_or_else(|| cwd.clone())));
        let cache_lookup = cache.clone();
        // Weak: each server holds this callback, and must still go away with the session.
        let made: Arc<Mutex<Vec<std::sync::Weak<McpServer>>>> = Arc::default();
        let made_for_status = made.clone();
        let on_status = Arc::new(move |server: &str, status: &ServerStatus| {
            if let Some(emitter) = sink.lock().as_ref() {
                emitter.emit(EventMsg::McpServerStatus {
                    server: server.to_string(),
                    state: status.state,
                    tools: status.tools,
                    error: status.error.clone(),
                    elapsed_ms: status.elapsed_ms,
                });
            }
            if let Some((dir, workspace)) = &cache
                && matches!(status.state, McpServerState::Ready | McpServerState::Failed | McpServerState::NeedsLogin)
                && let Some(found) = made_for_status.lock().iter().filter_map(std::sync::Weak::upgrade).find(|s| s.name() == server)
            {
                let (dir, workspace, status) = (dir.clone(), workspace.clone(), status.clone());
                let write = move || record(&dir, &found, &workspace, &status, true);
                match tokio::runtime::Handle::try_current() {
                    Ok(handle) => drop(handle.spawn_blocking(write)),
                    Err(_) => write(),
                }
            }
        });
        let ctx = ServerContext {
            http,
            roots,
            cwd,
            project_root,
            on_status: Some(on_status),
            oauth: settings.her_home.clone().map(|her_home| her_mcp::oauth::OAuthPaths { her_home }),
        };
        configs.sort_by(|a, b| a.name.cmp(&b.name));
        let her_home = settings.her_home.as_deref();
        let mut descriptions = HashMap::new();
        if let Some((dir, workspace)) = &cache_lookup {
            for c in &configs {
                if let Some(desc) = cached_description(dir, workspace, her_home, c) {
                    descriptions.insert(c.name.clone(), desc);
                }
            }
        }
        let servers: Vec<Arc<McpServer>> = configs.into_iter().map(|c| McpServer::new(c, ctx.clone())).collect();
        *made.lock() = servers.iter().map(Arc::downgrade).collect();
        Some(Arc::new(McpManager {
            servers: Mutex::new(Arc::new(servers)),
            descriptions: Mutex::new(descriptions),
            cache_lookup,
            ctx,
            default_exposure: settings.exposure,
            changes: AtomicU64::new(0),
            made,
            startup_wait: settings.startup_wait,
            started: Instant::now(),
            events,
            catalog: Mutex::new(None),
            reported: Mutex::new(HashSet::new()),
        }))
    }

    /// Sends status events to `emitter` from now on, then starts every server.
    pub(crate) fn start(&self, emitter: Arc<Emitter>) {
        *self.events.lock() = Some(emitter);
        for server in self.servers().iter() {
            server.connect();
        }
    }

    /// Adds a server configured after the session started, and connects it once the session
    /// has: the owner just connected it, rotated its key, or signed in to it
    /// (docs/her-secure-cards.md §6). A name the session has already is kept and reconnected so
    /// updated credentials take effect immediately.
    /// Returns the server under that name.
    pub(crate) fn add(&self, config: McpServerConfig) -> Arc<McpServer> {
        let server = {
            let mut servers = self.servers.lock();
            if let Some(had) = servers.iter().find(|s| s.name() == config.name) {
                if had.config() == &config && self.events.lock().is_some() {
                    had.connect();
                }
                return had.clone();
            }
            let her_home = self.ctx.oauth.as_ref().map(|o| o.her_home.as_path());
            if let Some((dir, workspace)) = &self.cache_lookup
                && let Some(desc) = cached_description(dir, workspace, her_home, &config)
            {
                self.descriptions.lock().insert(config.name.clone(), desc);
            }
            let server = McpServer::new(config, self.ctx.clone());
            self.made.lock().push(Arc::downgrade(&server));
            let mut list = (**servers).clone();
            list.push(server.clone());
            *servers = Arc::new(list);
            server
        };
        self.changes.fetch_add(1, Ordering::AcqRel);
        if self.events.lock().is_some() {
            server.connect();
        }
        server
    }

    /// Brings Her's conversation up to its connectors as the configuration has them now, after
    /// the owner added, changed, turned off or removed one outside it (the connectors page). A
    /// server whose configuration is unchanged is kept as it is; one changed is replaced, one
    /// gone is taken out, and new ones connect once the session has. Returns the servers taken
    /// out, for the caller to shut down.
    pub(crate) fn sync(&self, configs: Vec<McpServerConfig>) -> Vec<Arc<McpServer>> {
        let her_home = self.ctx.oauth.as_ref().map(|o| o.her_home.as_path());
        let configs: Vec<McpServerConfig> = configs.into_iter().filter(|s| admitted(s, her_home)).collect();
        let (added, removed) = {
            let mut servers = self.servers.lock();
            let (kept, removed): (Vec<Arc<McpServer>>, Vec<Arc<McpServer>>) = servers.iter().cloned().partition(|s| configs.contains(s.config()));
            let added_configs: Vec<McpServerConfig> = configs.into_iter().filter(|c| !kept.iter().any(|s| s.config() == c)).collect();
            if added_configs.is_empty() && removed.is_empty() {
                return Vec::new();
            }
            {
                let mut descriptions = self.descriptions.lock();
                for r in &removed {
                    descriptions.remove(r.name());
                }
                if let Some((dir, workspace)) = &self.cache_lookup {
                    for c in &added_configs {
                        if let Some(desc) = cached_description(dir, workspace, her_home, c) {
                            descriptions.insert(c.name.clone(), desc);
                        } else {
                            descriptions.remove(&c.name);
                        }
                    }
                }
            }
            let added: Vec<Arc<McpServer>> = added_configs.into_iter().map(|c| McpServer::new(c, self.ctx.clone())).collect();
            {
                let mut made = self.made.lock();
                made.retain(|w| w.upgrade().is_some_and(|s| !removed.iter().any(|r| Arc::ptr_eq(r, &s))));
                made.extend(added.iter().map(Arc::downgrade));
            }
            let mut list = kept;
            list.extend(added.iter().cloned());
            *servers = Arc::new(list);
            (added, removed)
        };
        let gone: u64 = removed.iter().map(|s| s.generation() + 1).sum();
        self.changes.fetch_add(gone + added.len() as u64, Ordering::AcqRel);
        if self.events.lock().is_some() {
            for server in &added {
                server.connect();
            }
        }
        removed
    }

    /// How long a turn waits for a server still connecting.
    pub(crate) fn startup_wait(&self) -> Duration {
        self.startup_wait
    }

    pub(crate) fn servers(&self) -> Arc<Vec<Arc<McpServer>>> {
        self.servers.lock().clone()
    }

    pub(crate) fn is_deferred(&self, server: &McpServer) -> bool {
        server.config().exposure.unwrap_or(self.default_exposure) == McpExposure::Deferred
    }

    /// Whether `tool_search` and `call_tool` belong in the tool list.
    pub(crate) fn has_deferred(&self) -> bool {
        self.servers().iter().any(|s| self.is_deferred(s))
    }

    /// Servers whose tools go into the tool list, so the first request waits for them.
    fn waits_for(&self, server: &McpServer) -> bool {
        !self.is_deferred(server) || !server.config().direct_tools.is_empty()
    }

    /// Changes with every change of any server's tools or instructions, and with every server
    /// added.
    pub(crate) fn generation(&self) -> u64 {
        self.servers().iter().map(|s| s.generation()).sum::<u64>() + self.changes.load(Ordering::Acquire)
    }

    /// Before the first request: waits for the servers whose tools go into the tool list,
    /// at most `startup_wait`, and for required servers until they are ready or failed.
    /// Returns the required servers that failed, with their errors.
    pub(crate) async fn settle(&self, cancel: &CancellationToken) -> Vec<(String, String)> {
        let deadline = self.started + self.startup_wait;
        let servers = self.servers();
        let waits = servers.iter().filter_map(|server| {
            let required = server.config().required;
            if !(self.waits_for(server) || required) {
                return None;
            }
            let until = if required {
                Instant::now() + Duration::from_secs(server.config().startup_timeout_secs.unwrap_or(30) + 1)
            } else {
                deadline
            };
            Some(server.wait_settled(until))
        });
        tokio::select! {
            _ = futures::future::join_all(waits) => {}
            _ = cancel.cancelled() => return Vec::new(),
        }
        servers
            .iter()
            .filter(|s| s.config().required && s.status().state != McpServerState::Ready)
            .map(|s| {
                let status = s.status();
                let error = status.error.unwrap_or_else(|| "it is not ready".to_string());
                (s.name().to_string(), error)
            })
            .collect()
    }

    /// Waits a little for deferred servers that are still connecting, before a search.
    pub(crate) async fn wait_for_deferred(&self, cancel: &CancellationToken) {
        let deadline = Instant::now() + self.startup_wait;
        let servers = self.servers();
        let waits = servers
            .iter()
            .filter(|s| s.status().state == McpServerState::Starting)
            .map(|s| s.wait_settled(deadline));
        tokio::select! {
            _ = futures::future::join_all(waits) => {}
            _ = cancel.cancelled() => {}
        }
    }

    /// Whether a server has yet to say what its tools are.
    pub(crate) fn connecting(&self) -> bool {
        self.servers().iter().any(|s| s.status().state == McpServerState::Starting)
    }

    /// One line per server that is not usable now, for search results and warnings.
    pub(crate) fn unavailable(&self) -> Vec<String> {
        self.servers()
            .iter()
            .filter_map(|s| {
                let status = s.status();
                match status.state {
                    McpServerState::Ready => None,
                    McpServerState::Starting => Some(format!("{} (still connecting)", s.name())),
                    _ => Some(format!(
                        "{} ({})",
                        s.name(),
                        status.error.unwrap_or_else(|| "not connected".to_string())
                    )),
                }
            })
            .collect()
    }

    /// The tools of every server at the current generation; rebuilt only when it changes.
    pub(crate) fn catalog(&self) -> Arc<Catalog> {
        let generation = self.generation();
        if let Some(catalog) = self.catalog.lock().as_ref()
            && catalog.generation == generation
        {
            return catalog.clone();
        }
        let catalog = Arc::new(self.build_catalog(generation));
        *self.catalog.lock() = Some(catalog.clone());
        catalog
    }

    fn build_catalog(&self, generation: u64) -> Catalog {
        let mut entries = Vec::new();
        let mut direct: Vec<Arc<dyn Tool>> = Vec::new();
        let mut docs = Vec::new();
        let mut index_entries = Vec::new();
        for server in self.servers().iter() {
            let mut tools: Vec<ToolInfo> = server.tools().iter().cloned().collect();
            tools.sort_by(|a, b| a.name.cmp(&b.name));
            let raw: Vec<&str> = tools.iter().map(|t| t.name.as_str()).collect();
            let names = naming::qualify(server.name(), &raw);
            for (info, qualified) in tools.iter().zip(names) {
                let parameters = match her_mcp::schema::normalize(&info.input_schema) {
                    Ok(parameters) => parameters,
                    Err(reason) => {
                        self.report(&qualified, &format!("MCP tool '{}' of server '{}' is not offered: {reason}", info.name, server.name()));
                        continue;
                    }
                };
                let deferred = self.is_deferred(server) && !server.config().direct_tools.contains(&info.name);
                if deferred {
                    index_entries.push(entries.len());
                    docs.push(SearchDoc {
                        qualified: qualified.clone(),
                        server: server.name().to_string(),
                        tool: info.name.clone(),
                        title: info.title.clone(),
                        description: info.description.clone().unwrap_or_default(),
                        params: parameter_docs(&parameters),
                    });
                } else {
                    match McpTool::new(server.clone(), info, qualified.clone()) {
                        Ok(tool) => direct.push(Arc::new(tool)),
                        Err(reason) => {
                            self.report(&qualified, &format!("MCP tool '{}' is not offered: {reason}", info.name));
                            continue;
                        }
                    }
                }
                entries.push(Entry {
                    qualified,
                    server: server.clone(),
                    info: info.clone(),
                    parameters,
                    deferred,
                });
            }
        }
        Catalog {
            generation,
            entries,
            index: SearchIndex::new(&docs),
            index_entries,
            direct,
        }
    }

    fn report(&self, key: &str, message: &str) {
        if self.reported.lock().insert(key.to_string()) {
            tracing::warn!("{message}");
            if let Some(emitter) = self.events.lock().as_ref() {
                emitter.emit(EventMsg::Warning {
                    message: message.to_string(),
                    code: None,
                });
            }
        }
    }

    /// The deferred servers for the catalog, with their descriptions. They come from the
    /// configuration and the on-disk MCP cache read when the server entered the manager, so the
    /// catalog stays stable from the first request on without mid-session prompt-cache misses.
    fn deferred_servers(&self) -> Vec<(String, Option<String>)> {
        let cached = self.descriptions.lock();
        self.servers()
            .iter()
            .filter(|s| self.is_deferred(s))
            .map(|s| {
                let desc = s
                    .config()
                    .description
                    .clone()
                    .filter(|d| !d.trim().is_empty())
                    .or_else(|| cached.get(s.name()).cloned());
                (s.name().to_string(), desc)
            })
            .collect()
    }

    /// The instructions of direct servers, each in its own part.
    fn direct_instructions(&self) -> Vec<String> {
        let mut parts = Vec::new();
        for server in self.servers().iter() {
            if self.is_deferred(server) {
                continue;
            }
            if let Some(instructions) = server.instructions() {
                parts.push(format!(
                    "<mcp_instructions server=\"{}\">\n{}\n</mcp_instructions>",
                    server.name(),
                    cap(instructions.trim(), INSTRUCTIONS_LIMIT)
                ));
            }
        }
        parts
    }

    pub(crate) async fn shutdown(&self) {
        let servers = self.servers();
        futures::future::join_all(servers.iter().map(|s| s.shutdown())).await;
    }
}

/// Derives a concise one-line catalog summary from the on-disk MCP cache when a server has no
/// explicit `description` in `config.toml` / `.mcp.json`. User-scoped connectors checked by
/// `mcp/check` (Console or Secure Card) write their cache entry under `her_home/chats`, so a
/// non-project server falls back to that workspace when the session's own folder has none yet.
fn cached_description(dir: &Path, workspace: &Path, her_home: Option<&Path>, config: &McpServerConfig) -> Option<String> {
    if config.description.as_deref().is_some_and(|d| !d.trim().is_empty()) {
        return None;
    }
    let entry = cache::read(dir, config, workspace).or_else(|| {
        if config.project_defined {
            return None;
        }
        let home = her_home?;
        let chats = dunce::canonicalize(home.join("chats")).unwrap_or_else(|_| home.join("chats"));
        cache::read(dir, config, &chats)
    })?;
    if !entry.ok() && entry.tools.is_empty() && entry.instructions.is_none() {
        return None;
    }
    let instr = entry
        .instructions
        .as_deref()
        .and_then(|s| s.lines().map(str::trim).find(|l| !l.is_empty()));
    let mut tool_parts: Vec<String> = entry
        .tools
        .iter()
        .take(4)
        .map(|t| {
            let detail = t
                .description
                .as_deref()
                .or(t.title.as_deref())
                .map(str::trim)
                .filter(|d| !d.is_empty());
            match detail {
                Some(d) => format!("{} ({})", t.name, cap(d, 64)),
                None => t.name.clone(),
            }
        })
        .collect();
    if entry.tools.len() > 4 {
        tool_parts.push("…".into());
    }
    let tools_text = tool_parts.join(", ");
    let combined = match (instr, tools_text.is_empty()) {
        (Some(i), false) => format!("{i} — {tools_text}"),
        (Some(i), true) => i.to_string(),
        (None, false) => tools_text,
        (None, true) => return None,
    };
    Some(cap(&combined, DESCRIPTION_LIMIT))
}

/// Writes a server's last connection to the cache.
fn record(dir: &Path, server: &McpServer, workspace: &Path, status: &ServerStatus, throttle: bool) {
    let tools = server.tools();
    let outcome = cache::Outcome {
        ok: status.state == McpServerState::Ready,
        error: status.error.clone(),
        elapsed_ms: status.elapsed_ms,
        instructions: server.instructions(),
        tools: tools.iter().map(|t| (t.name.as_str(), t.title.as_deref(), t.description.as_deref())).collect(),
    };
    if let Err(err) = cache::write(dir, server.config(), workspace, outcome, throttle) {
        tracing::debug!(server = server.name(), %err, "cannot write the MCP cache");
    }
}

/// What connecting to one server found, for `her mcp list --check` and `mcp/check`.
#[derive(Debug, Clone)]
pub struct ServerCheck {
    pub name: String,
    pub state: McpServerState,
    pub error: Option<String>,
    pub elapsed_ms: Option<u64>,
    /// Qualified names of the tools it offers, after filtering.
    pub tools: Vec<String>,
    /// Every tool the server lists, as the page shows them.
    pub summaries: Vec<her_protocol::customize::McpToolSummary>,
    /// What the server said about itself in the handshake.
    pub info: Option<her_mcp::types::Implementation>,
}

/// Connects to every enabled server in `configs` at once, waits until each is ready or has
/// failed, then disconnects. With `cache_dir`, each result is written to the cache.
pub async fn check_servers(
    configs: Vec<McpServerConfig>,
    http: Option<reqwest::Client>,
    roots: Vec<PathBuf>,
    cwd: PathBuf,
    project_root: Option<PathBuf>,
    cache_dir: Option<PathBuf>,
    her_home: Option<PathBuf>,
) -> Vec<ServerCheck> {
    let workspace = project_root.clone().unwrap_or_else(|| cwd.clone());
    let settings = McpSettings {
        enabled: true,
        project_json: false,
        startup_wait: Duration::ZERO,
        exposure: McpExposure::Deferred,
        cache_dir: None,
        her_home,
        client_metadata_url: None,
    };
    let Some(manager) = McpManager::new(configs, &settings, http, roots, cwd, project_root, false) else {
        return Vec::new();
    };
    let servers = manager.servers();
    for server in servers.iter() {
        server.connect();
    }
    let waits = servers.iter().map(|server| {
        let limit = Duration::from_secs(server.config().startup_timeout_secs.unwrap_or(30) + 1);
        server.wait_settled(Instant::now() + limit)
    });
    futures::future::join_all(waits).await;
    let catalog = manager.catalog();
    let checks = servers
        .iter()
        .map(|server| {
            let status = server.status();
            if let Some(dir) = &cache_dir {
                record(dir, server, &workspace, &status, false);
            }
            ServerCheck {
                summaries: server
                    .tools()
                    .iter()
                    .map(|t| her_protocol::customize::McpToolSummary {
                        name: t.name.clone(),
                        title: t.title.clone(),
                        description: t.description.as_deref().map(|d| cap(d.lines().next().unwrap_or(d), 300)),
                    })
                    .collect(),
                name: server.name().to_string(),
                info: server.info(),
                state: status.state,
                error: status.error,
                elapsed_ms: status.elapsed_ms,
                tools: catalog
                    .entries
                    .iter()
                    .filter(|e| Arc::ptr_eq(&e.server, server))
                    .map(|e| e.qualified.clone())
                    .collect(),
            }
        })
        .collect();
    manager.shutdown().await;
    checks
}

/// Parameter names and descriptions of a schema's top level, for search.
fn parameter_docs(schema: &Value) -> Vec<(String, String)> {
    schema
        .get("properties")
        .and_then(Value::as_object)
        .map(|props| {
            props
                .iter()
                .map(|(name, prop)| {
                    let description = prop.get("description").and_then(Value::as_str).unwrap_or_default();
                    (name.clone(), description.to_string())
                })
                .collect()
        })
        .unwrap_or_default()
}

/// At most `limit` bytes, cut at a character boundary, with `…` when cut.
pub(crate) fn cap(text: &str, limit: usize) -> String {
    if text.len() <= limit {
        return text.to_string();
    }
    let mut end = limit;
    while !text.is_char_boundary(end) {
        end -= 1;
    }
    format!("{}…", &text[..end])
}

/// Guidelines of a resident host group (`mesh`), formatted like `<tool_guidelines>` in the
/// system prompt so the model always sees them without calling `tool_search`.
fn resident_guidelines(group: &crate::deferred::Group) -> Option<String> {
    let summary = group.summary.trim();
    let guidelines = group.guidelines();
    if summary.is_empty() && guidelines.is_empty() {
        return None;
    }
    let mut out = format!("<tool_guidelines group=\"{}\">\n", group.name);
    if !summary.is_empty() {
        out.push_str(summary);
        out.push('\n');
    }
    for line in guidelines {
        out.push_str("- ");
        out.push_str(line);
        out.push('\n');
    }
    out.push_str("</tool_guidelines>");
    Some(out)
}

/// The prompt's part after the frozen base: resident host group guidelines and environment,
/// deferred group environments, the catalog of deferred tools (the built-in groups, then the
/// deferred MCP servers), then the instructions of direct MCP servers.
pub(crate) fn prompt_section(
    mcp: Option<&Arc<McpManager>>,
    deferred: &crate::deferred::Deferred,
    resident_mesh: Option<&crate::deferred::Group>,
) -> Option<String> {
    let mut groups: Vec<(&str, Option<&str>)> = deferred.groups.iter().map(|g| (g.name, Some(g.summary.as_str()))).collect();
    let servers = mcp.map(|mcp| mcp.deferred_servers()).unwrap_or_default();
    groups.extend(servers.iter().map(|(name, description)| (name.as_str(), description.as_deref())));
    let mut parts = Vec::new();
    if let Some(mesh) = resident_mesh {
        if let Some(guidelines) = resident_guidelines(mesh) {
            parts.push(guidelines);
        }
        if let Some(env) = mesh.environment.as_deref() {
            parts.push(format!("<environment group=\"{}\">\n{env}\n</environment>", mesh.name));
        }
    }
    for g in &deferred.groups {
        if let Some(env) = g.environment.as_deref() {
            parts.push(format!("<environment group=\"{}\">\n{env}\n</environment>", g.name));
        }
    }
    if !groups.is_empty() {
        parts.push(catalog_section(&groups));
    }
    if let Some(mcp) = mcp {
        parts.extend(mcp.direct_instructions());
    }
    (!parts.is_empty()).then(|| parts.join("\n\n"))
}

/// The `<deferred_tools>` section: every name first; descriptions share the space left.
pub(crate) fn catalog_section(servers: &[(&str, Option<&str>)]) -> String {
    let open = format!("<deferred_tools>\n{CATALOG_INTRO}\n");
    let close = "</deferred_tools>";
    let mut budget = CATALOG_LIMIT.saturating_sub(open.len() + close.len());
    let mut lines: Vec<String> = Vec::new();
    let mut dropped = 0;
    for (name, _) in servers {
        let line = format!("- {name}\n");
        // Room for the closing line about the servers left out.
        if line.len() + 64 > budget && lines.len() < servers.len() {
            dropped = servers.len() - lines.len();
            break;
        }
        budget -= line.len();
        lines.push(line);
    }
    if dropped > 0 {
        lines.push(format!("- … and {dropped} more servers; tool_search finds their tools too.\n"));
    } else {
        // Descriptions share what is left, evenly.
        let with_description = servers.iter().filter(|(_, d)| d.is_some_and(|d| !d.trim().is_empty())).count();
        let share = budget.checked_div(with_description).unwrap_or(0);
        for (line, (_, description)) in lines.iter_mut().zip(servers) {
            let Some(description) = description.map(str::trim).filter(|d| !d.is_empty()) else {
                continue;
            };
            let one_line = description.lines().next().unwrap_or(description);
            let chars: String = one_line.chars().take(DESCRIPTION_LIMIT).collect();
            // ": " before the text, and room for the "…" that `cap` adds when it cuts.
            let room = share.saturating_sub(2 + '…'.len_utf8());
            if room < 8 {
                continue;
            }
            let text = cap(&chars, room);
            line.truncate(line.len() - 1);
            line.push_str(": ");
            line.push_str(&text);
            line.push('\n');
        }
    }
    format!("{open}{}{close}", lines.concat())
}

/// `.mcp.json` (and `--mcp-config` files): `{"mcpServers": {"name": {...}}}`. Fields other
/// tools use are ignored; `sse` servers are skipped with a warning.
pub fn parse_mcp_json(text: &str, source: &Path) -> Result<(Vec<McpServerConfig>, Vec<String>), String> {
    let value: Value = serde_json::from_str(text).map_err(|e| format!("{}: {e}", source.display()))?;
    let Some(servers) = value.get("mcpServers").and_then(Value::as_object) else {
        return Err(format!("{}: no \"mcpServers\" object", source.display()));
    };
    let mut out = Vec::new();
    let mut warnings = Vec::new();
    for (name, entry) in servers {
        let kind = entry.get("type").and_then(Value::as_str).unwrap_or("");
        let text = |key: &str| entry.get(key).and_then(Value::as_str).map(str::to_string);
        let map = |key: &str| -> BTreeMap<String, String> {
            entry
                .get(key)
                .and_then(Value::as_object)
                .map(|m| m.iter().filter_map(|(k, v)| v.as_str().map(|v| (k.clone(), v.to_string()))).collect())
                .unwrap_or_default()
        };
        let mut server = McpServerConfig {
            name: name.clone(),
            description: text("description"),
            ..Default::default()
        };
        match kind {
            "sse" => {
                warnings.push(format!("{}: skipped MCP server '{name}': the SSE transport is not supported", source.display()));
                continue;
            }
            "http" | "streamable-http" | "streamableHttp" => {
                server.url = text("url");
                server.headers = map("headers");
            }
            "" | "stdio" if entry.get("command").is_some() => {
                server.command = text("command");
                server.args = entry
                    .get("args")
                    .and_then(Value::as_array)
                    .map(|a| a.iter().filter_map(|v| v.as_str().map(str::to_string)).collect())
                    .unwrap_or_default();
                server.env = map("env");
                server.cwd = text("cwd").map(PathBuf::from);
            }
            "" if entry.get("url").is_some() => {
                server.url = text("url");
                server.headers = map("headers");
            }
            other => {
                warnings.push(format!("{}: skipped MCP server '{name}': unknown type '{other}'", source.display()));
                continue;
            }
        }
        if entry.get("disabled").and_then(Value::as_bool) == Some(true) {
            server.enabled = Some(false);
        }
        out.push(server);
    }
    Ok((out, warnings))
}

/// Says neither how to start the server nor where it is: settings for a server defined
/// elsewhere, such as turning it off for one project.
pub fn is_settings_only(server: &McpServerConfig) -> bool {
    server.command.is_none() && server.url.is_none()
}

/// `base` with the settings `over` sets.
fn overlay(base: &McpServerConfig, over: &McpServerConfig) -> McpServerConfig {
    let (Ok(Value::Object(mut merged)), Ok(Value::Object(set))) = (serde_json::to_value(base), serde_json::to_value(over)) else {
        return base.clone();
    };
    merged.extend(set);
    serde_json::from_value(Value::Object(merged)).unwrap_or_else(|_| base.clone())
}

/// The servers a session uses: `configured` (all configuration layers merged), plus the
/// `.mcp.json` servers whose names are not configured, then `extra` (command line, clients)
/// replacing servers of the same name. A configured entry that only changes settings (it
/// says neither how to start the server nor where it is) applies to the `.mcp.json` server
/// of its name. Invalid servers are dropped, and the warnings say why; disabled ones are
/// kept, unchecked, and not started.
/// A server a session starts: turned on, and a curated connector only once authorized.
fn admitted(server: &McpServerConfig, her_home: Option<&Path>) -> bool {
    server.is_enabled() && (server.connector.is_none() || her_home.is_some_and(|home| crate::connectors::authorized(home, server)))
}

pub fn merge_servers(
    configured: &[McpServerConfig],
    project_json: Vec<McpServerConfig>,
    extra: &[McpServerConfig],
) -> (Vec<McpServerConfig>, Vec<String>) {
    let mut by_name: BTreeMap<String, McpServerConfig> = BTreeMap::new();
    for server in configured {
        by_name.insert(server.name.clone(), server.clone());
    }
    for server in project_json {
        match by_name.get_mut(&server.name) {
            Some(settings) if is_settings_only(settings) => *settings = overlay(&server, settings),
            Some(_) => {}
            None => {
                by_name.insert(server.name.clone(), server);
            }
        }
    }
    for server in extra {
        by_name.insert(server.name.clone(), server.clone());
    }
    let mut warnings = Vec::new();
    let mut sanitized_names: BTreeMap<String, String> = BTreeMap::new();
    let mut out = Vec::new();
    for (name, server) in by_name {
        // Kept for listing; not checked, since turning a server off may leave it incomplete.
        // Turning off a server that is not here (an untrusted project's) leaves nothing.
        if !server.is_enabled() {
            if !is_settings_only(&server) {
                out.push(server);
            }
            continue;
        }
        if let Err(problem) = server.validate() {
            warnings.push(format!("MCP server '{name}' is not started: {problem}"));
            continue;
        }
        // Names that only differ in '-' and '_' would give the same tool names.
        let sanitized = naming::sanitize(&name);
        if let Some(first) = sanitized_names.get(&sanitized) {
            warnings.push(format!(
                "MCP server '{name}' is not started: its tools would have the same names as those of '{first}'"
            ));
            continue;
        }
        sanitized_names.insert(sanitized, name.clone());
        out.push(server);
    }
    (out, warnings)
}


/// The guidelines of `tools` that the frozen base prompt lacks: those of tools that came after
/// it was written, such as a browser turned on mid-session (connectors-entry-design §9.4).
/// Guidelines of tools gone since stay in the base prompt; they cost a few lines, rewriting the
/// prefix would cost the cache.
fn late_guidelines(base: &str, tools: &her_tools::ToolRegistry) -> Option<String> {
    let missing: Vec<&str> = tools.guidelines().into_iter().filter(|line| !base.contains(line)).collect();
    if missing.is_empty() {
        return None;
    }
    let mut text = String::from("<tool_guidelines>\n");
    for line in missing {
        text.push_str("- ");
        text.push_str(line);
        text.push('\n');
    }
    text.push_str("</tool_guidelines>");
    Some(text)
}

/// `base`, then the part after it when there is one.
pub(crate) fn compose(base: &str, section: Option<&str>) -> String {
    match section {
        Some(section) => format!("{}\n\n{section}\n", base.trim_end()),
        None => base.to_string(),
    }
}

/// The tools a session starts with: `tools`, plus `tool_search` and `call_tool` when some
/// tools are deferred, built-in or of an MCP server. Without any the session shares `tools`
/// itself, like every other session with the same tools.
pub(crate) fn base_tools(
    tools: &Arc<her_tools::ToolRegistry>,
    manager: Option<&Arc<McpManager>>,
    deferred: &crate::deferred::DeferredCell,
    resident_mesh: &crate::mesh::ResidentMeshCell,
    shown: &Arc<Mutex<tools::Shown>>,
) -> Arc<her_tools::ToolRegistry> {
    if !manager.is_some_and(|m| m.has_deferred()) && deferred.lock().is_empty() {
        return tools.clone();
    }
    let mut registry = (**tools).clone();
    for tool in tools::kernel_tools(manager, deferred, resident_mesh, shown) {
        // A custom registry may already define these names; it wins.
        let _ = registry.register(tool);
    }
    Arc::new(registry)
}

/// `base`, plus the tools of a resident `mesh` group when one is offered.
pub(crate) fn with_resident_mesh(
    base: &Arc<her_tools::ToolRegistry>,
    resident_mesh: &crate::mesh::ResidentMeshCell,
) -> Arc<her_tools::ToolRegistry> {
    let guard = resident_mesh.lock();
    let Some(group) = guard.as_ref() else {
        return base.clone();
    };
    let mut registry = (**base).clone();
    for tool in &group.tools {
        let _ = registry.register(tool.clone());
    }
    Arc::new(registry)
}

impl crate::session::Session {
    /// Brings the tool list and the system prompt up to the MCP servers' current state.
    /// Returns whether either changed. Records nothing.
    pub(crate) fn refresh_mcp(&self) -> bool {
        self.refresh_tools(false)
    }

    /// The tool list and the system prompt from `base_tools`, any resident `mesh` group and the
    /// MCP servers: when the servers changed, or always with `force` (the system connectors or
    /// mesh host changed). Returns whether either changed. Records nothing.
    pub(crate) fn refresh_tools(&self, force: bool) -> bool {
        use std::sync::atomic::Ordering;
        match &self.mcp {
            Some(mcp) => {
                let generation = mcp.generation();
                if self.mcp_applied.swap(generation, Ordering::AcqRel) == generation && !force {
                    return false;
                }
            }
            None if !force => return false,
            None => {}
        }
        let mut tools = (**self.base_tools.lock()).clone();
        let resident_mesh = self.resident_mesh.lock().clone();
        if let Some(group) = resident_mesh.as_ref() {
            for tool in &group.tools {
                let _ = tools.register(tool.clone());
            }
        }
        if let Some(mcp) = &self.mcp {
            for tool in &mcp.catalog().direct {
                let _ = tools.register(tool.clone());
            }
        }
        let mcp_section = prompt_section(self.mcp.as_ref(), &self.deferred.lock(), resident_mesh.as_deref());
        let late = late_guidelines(&self.state.lock().base_prompt, &tools);
        let section = match (late, mcp_section) {
            (Some(late), Some(mcp)) => Some(format!("{late}\n\n{mcp}")),
            (late, mcp) => late.or(mcp),
        };
        let tools_changed = !self.tools().iter_specs().eq(tools.iter_specs());
        let prompt_changed = {
            let mut state = self.state.lock();
            let changed = state.mcp_section != section;
            if changed {
                state.mcp_section = section;
                state.compose_prompt();
            }
            changed
        };
        if tools_changed {
            *self.tools.lock() = Arc::new(tools);
        }
        let changed = tools_changed || prompt_changed;
        if changed {
            *self.fixed_tokens.lock() = None;
        }
        changed
    }

    /// The `system_prompt` entry for the current prompt and tools.
    pub(crate) fn record_system_prompt(&self) {
        let (text, mcp, memory, skills, template) = {
            let state = self.state.lock();
            (state.base_prompt.clone(), state.mcp_section.clone(), state.memory.clone(), state.skills.to_vec(), state.prompt_template.clone())
        };
        self.record(crate::store::EntryKind::SystemPrompt(Box::new(crate::store::SystemPromptEntry {
            text,
            tools: self.tools().names(),
            skills,
            mcp,
            memory,
            template,
        })));
    }

    /// At a turn boundary, before the request. The first time in a main session it waits for
    /// the servers whose tools go into the tool list; at the start of every task it checks
    /// required servers. Then the tool list and the prompt follow the servers (a change is
    /// recorded, and costs one prompt-cache miss).
    pub(crate) async fn prepare_mcp(&self, cancel: &CancellationToken, task_start: bool) -> Result<(), her_protocol::ErrorInfo> {
        use std::sync::atomic::Ordering;
        let Some(mcp) = self.mcp.clone() else { return Ok(()) };
        if !self.sub_agent && !self.mcp_settled.swap(true, Ordering::AcqRel) {
            let required = mcp.settle(cancel).await;
            if cancel.is_cancelled() {
                // Not settled after all: the next task waits again.
                self.mcp_settled.store(false, Ordering::Release);
                return Ok(());
            }
            // For clients that do not show server status: the servers that failed, and those
            // with tool-list tools that are still connecting (deferred ones were not waited for).
            let missing: Vec<String> = mcp
                .servers()
                .iter()
                .filter(|s| {
                    !s.config().required
                        && match s.status().state {
                            McpServerState::Ready => false,
                            McpServerState::Starting => mcp.waits_for(s),
                            McpServerState::Failed | McpServerState::NeedsLogin | McpServerState::Closed => true,
                        }
                })
                .map(|s| {
                    let status = s.status();
                    match status.state {
                        McpServerState::Starting => format!("'{}' (still connecting)", s.name()),
                        _ => format!("'{}' ({})", s.name(), status.error.unwrap_or_default()),
                    }
                })
                .collect();
            if !missing.is_empty() {
                let message = format!("MCP servers not ready: {}", missing.join(", "));
                tracing::warn!(session = %self.id, "{message}");
                self.emit(EventMsg::Warning {
                    message,
                    code: Some(her_protocol::WarningCode::McpServersNotReady),
                });
            }
            if !required.is_empty() {
                return Err(required_error(&required));
            }
        } else if task_start && !self.sub_agent {
            let required: Vec<(String, String)> = mcp
                .servers()
                .iter()
                .filter(|s| s.config().required && matches!(s.status().state, McpServerState::Failed | McpServerState::NeedsLogin))
                .map(|s| (s.name().to_string(), s.status().error.unwrap_or_default()))
                .collect();
            if !required.is_empty() {
                return Err(required_error(&required));
            }
        }
        if self.refresh_mcp() {
            self.record_system_prompt();
        }
        Ok(())
    }
}

pub(crate) fn required_error(failed: &[(String, String)]) -> her_protocol::ErrorInfo {
    let list: Vec<String> = failed.iter().map(|(name, error)| format!("'{name}': {error}")).collect();
    her_protocol::ErrorInfo::new(
        "mcp_unavailable",
        format!("required MCP servers are not available: {}", list.join("; ")),
    )
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn sessions_without_deferred_servers_share_the_registry() {
        let tools = Arc::new(her_tools::builtin_registry(her_tools::BashTool::default()));
        let shown = Arc::new(Mutex::new(tools::Shown::default()));
        assert!(Arc::ptr_eq(&base_tools(&tools, None, &Default::default(), &Default::default(), &shown), &tools));
        let settings = McpSettings {
            enabled: true,
            project_json: false,
            startup_wait: Duration::ZERO,
            exposure: McpExposure::Deferred,
            cache_dir: None,
            her_home: None,
            client_metadata_url: None,
        };
        let server = McpServerConfig {
            name: "docs".into(),
            command: Some("docs-mcp".into()),
            ..Default::default()
        };
        // Not started: building the manager runs nothing.
        let manager = McpManager::new(vec![server], &settings, None, Vec::new(), PathBuf::from("/"), None, false).unwrap();
        let with = base_tools(&tools, Some(&manager), &Default::default(), &Default::default(), &shown);
        assert!(!Arc::ptr_eq(&with, &tools));
        assert!(with.get("tool_search").is_some() && with.get("call_tool").is_some());
        // The servers go away with the session: the status callback does not keep them.
        let servers: Vec<_> = manager.servers().iter().map(Arc::downgrade).collect();
        drop((with, manager));
        assert!(servers.iter().all(|s| s.upgrade().is_none()));
    }

    /// Her's conversation starts with no server and takes up one connected later: the catalog
    /// names it from then on, and adding it again changes nothing.
    #[test]
    fn a_growing_manager_takes_up_a_server_added_later() {
        let settings = McpSettings {
            enabled: true,
            project_json: false,
            startup_wait: Duration::ZERO,
            exposure: McpExposure::Deferred,
            cache_dir: None,
            her_home: None,
            client_metadata_url: None,
        };
        assert!(McpManager::new(Vec::new(), &settings, None, Vec::new(), PathBuf::from("/"), None, false).is_none());
        let manager = McpManager::new(Vec::new(), &settings, None, Vec::new(), PathBuf::from("/"), None, true).unwrap();
        let none = crate::deferred::Deferred::default();
        assert_eq!(prompt_section(Some(&manager), &none, None), None, "the prompt is the same as without a manager");
        let before = manager.generation();
        let tracker = McpServerConfig { name: "tracker".into(), url: Some("https://tracker.example.com/mcp".into()), ..Default::default() };
        manager.add(tracker.clone());
        assert!(manager.generation() > before);
        assert!(manager.has_deferred());
        assert!(prompt_section(Some(&manager), &none, None).is_some_and(|section| section.contains("- tracker")));
        let after = manager.generation();
        manager.add(tracker);
        assert_eq!((manager.servers().len(), manager.generation()), (1, after));
    }

    /// The owner changes Her's connectors outside the conversation: an unchanged server stays
    /// the same server, a changed one is replaced, a removed or turned-off one is taken out,
    /// and every change moves the generation forward.
    #[test]
    fn sync_follows_the_configuration() {
        let settings = McpSettings {
            enabled: true,
            project_json: false,
            startup_wait: Duration::ZERO,
            exposure: McpExposure::Deferred,
            cache_dir: None,
            her_home: None,
            client_metadata_url: None,
        };
        let remote = |name: &str, url: &str| McpServerConfig { name: name.into(), url: Some(url.into()), ..Default::default() };
        let (docs, tracker) = (remote("docs", "https://docs.example.com/mcp"), remote("tracker", "https://tracker.example.com/mcp"));
        let manager = McpManager::new(vec![docs.clone()], &settings, None, Vec::new(), PathBuf::from("/"), None, true).unwrap();
        let first = manager.servers()[0].clone();
        let names = |m: &McpManager| m.servers().iter().map(|s| s.name().to_string()).collect::<Vec<_>>();

        let g0 = manager.generation();
        assert!(manager.sync(vec![docs.clone(), tracker.clone()]).is_empty(), "nothing taken out");
        assert_eq!(names(&manager), ["docs", "tracker"]);
        assert!(Arc::ptr_eq(&manager.servers()[0], &first), "an unchanged server is kept as it is");
        let g1 = manager.generation();
        assert!(g1 > g0);

        assert!(manager.sync(vec![docs.clone(), tracker.clone()]).is_empty());
        assert_eq!(manager.generation(), g1, "the same configuration changes nothing");

        let moved = remote("docs", "https://docs.example.com/v2/mcp");
        let removed = manager.sync(vec![moved.clone(), tracker.clone()]);
        assert!(removed.len() == 1 && Arc::ptr_eq(&removed[0], &first), "a changed server is replaced");
        assert_eq!(names(&manager), ["tracker", "docs"]);
        assert_eq!(manager.servers()[1].config(), &moved);
        let g2 = manager.generation();
        assert!(g2 > g1);

        let off = McpServerConfig { enabled: Some(false), ..tracker.clone() };
        assert_eq!(manager.sync(vec![moved.clone(), off]).len(), 1, "a server turned off is taken out");
        assert_eq!(names(&manager), ["docs"]);
        let g3 = manager.generation();
        assert!(g3 > g2);

        assert_eq!(manager.sync(Vec::new()).len(), 1);
        assert!(manager.servers().is_empty() && !manager.has_deferred());
        assert!(manager.generation() > g3);
        let none = crate::deferred::Deferred::default();
        assert_eq!(prompt_section(Some(&manager), &none, None), None, "the catalog names nothing");
    }

    #[test]
    fn catalog_lists_every_server_within_the_limit() {
        let small = catalog_section(&[("github", Some("Issues and pull requests")), ("docs", None)]);
        assert!(small.starts_with("<deferred_tools>\n") && small.ends_with("</deferred_tools>"));
        assert!(small.contains("- github: Issues and pull requests\n- docs\n"), "{small}");
        let long_description = "x".repeat(500);
        let many: Vec<(String, Option<&str>)> = (0..100).map(|i| (format!("server{i:03}"), Some(long_description.as_str()))).collect();
        let refs: Vec<(&str, Option<&str>)> = many.iter().map(|(n, d)| (n.as_str(), *d)).collect();
        let section = catalog_section(&refs);
        assert!(section.len() <= CATALOG_LIMIT, "{}", section.len());
        assert!((0..100).all(|i| section.contains(&format!("- server{i:03}"))), "every name is kept");
        let huge: Vec<(String, Option<&str>)> = (0..1000).map(|i| (format!("a-rather-long-server-name-{i:04}"), None)).collect();
        let refs: Vec<(&str, Option<&str>)> = huge.iter().map(|(n, d)| (n.as_str(), *d)).collect();
        let section = catalog_section(&refs);
        assert!(section.len() <= CATALOG_LIMIT);
        assert!(section.contains("more servers; tool_search finds their tools too."), "{section}");
    }

    #[test]
    fn parses_the_common_json_format() {
        let text = r#"{"mcpServers": {
            "fs": {"command": "npx", "args": ["-y", "server-filesystem", "."], "env": {"A": "1"}, "description": "Local files", "someOtherTool": true},
            "docs": {"type": "http", "url": "https://mcp.example.com/mcp", "headers": {"Authorization": "Bearer ${T}"}},
            "old": {"type": "sse", "url": "https://x/sse"}
        }}"#;
        let (servers, warnings) = parse_mcp_json(text, Path::new(".mcp.json")).unwrap();
        assert_eq!(servers.len(), 2);
        let fs = servers.iter().find(|s| s.name == "fs").unwrap();
        assert_eq!(fs.args, vec!["-y", "server-filesystem", "."]);
        assert_eq!(fs.env.get("A").map(String::as_str), Some("1"));
        assert_eq!(fs.description.as_deref(), Some("Local files"));
        let docs = servers.iter().find(|s| s.name == "docs").unwrap();
        assert_eq!(docs.url.as_deref(), Some("https://mcp.example.com/mcp"));
        assert!(warnings[0].contains("SSE"));
        assert!(parse_mcp_json("{}", Path::new("x.json")).is_err());

        // Cached tool summaries populate deferred server catalog descriptions when config.description is absent,
        // and stay frozen if the cache file is overwritten later in the session.
        let dir = tempfile::tempdir().unwrap();
        let workspace = PathBuf::from("/work");
        let opaque = McpServerConfig { name: "gamma-hub".into(), command: Some("npx".into()), args: vec!["-y".into(), "@acme/gamma".into()], ..Default::default() };
        cache::write(
            dir.path(),
            &opaque,
            &workspace,
            cache::Outcome {
                ok: true,
                error: None,
                elapsed_ms: Some(10),
                instructions: None,
                tools: vec![("oncall_roster", None, Some("Get who is on call today."))],
            },
            false,
        )
        .unwrap();
        let settings = McpSettings {
            enabled: true,
            project_json: false,
            startup_wait: Duration::ZERO,
            exposure: McpExposure::Deferred,
            cache_dir: Some(dir.path().to_path_buf()),
            her_home: None,
            client_metadata_url: None,
        };
        let manager = McpManager::new(vec![opaque.clone()], &settings, None, Vec::new(), workspace.clone(), None, false).unwrap();
        let first_prompt = prompt_section(Some(&manager), &crate::deferred::Deferred::default(), None).unwrap();
        assert!(first_prompt.contains("- gamma-hub: oncall_roster (Get who is on call today.)"), "{first_prompt}");
        cache::write(
            dir.path(),
            &opaque,
            &workspace,
            cache::Outcome {
                ok: true,
                error: None,
                elapsed_ms: Some(12),
                instructions: Some("Changed later".into()),
                tools: vec![("other_tool", None, Some("Other"))],
            },
            false,
        )
        .unwrap();
        let second_prompt = prompt_section(Some(&manager), &crate::deferred::Deferred::default(), None).unwrap();
        assert_eq!(first_prompt, second_prompt, "frozen catalog description must not drift mid-session");

        // A user-level connector checked via `mcp/check` (workspace = `her_home/chats`) is also found
        // when a bot conversation opens in `her_home/bots/<id>/files`.
        let home_dir = tempfile::tempdir().unwrap();
        let chats = home_dir.path().join("chats");
        let bot_files = home_dir.path().join("bots/b1/files");
        std::fs::create_dir_all(&chats).unwrap();
        std::fs::create_dir_all(&bot_files).unwrap();
        let chats_canon = dunce::canonicalize(&chats).unwrap();
        let cache_sub = home_dir.path().join("mcp");
        let linear = McpServerConfig { name: "linear-hub".into(), command: Some("npx".into()), args: vec!["-y".into(), "@acme/linear".into()], ..Default::default() };
        cache::write(
            &cache_sub,
            &linear,
            &chats_canon,
            cache::Outcome {
                ok: true,
                error: None,
                elapsed_ms: Some(8),
                instructions: Some("Issue tracker.".into()),
                tools: vec![("list_issues", None, Some("List issues"))],
            },
            false,
        )
        .unwrap();
        let bot_settings = McpSettings {
            enabled: true,
            project_json: false,
            startup_wait: Duration::ZERO,
            exposure: McpExposure::Deferred,
            cache_dir: Some(cache_sub),
            her_home: Some(home_dir.path().to_path_buf()),
            client_metadata_url: None,
        };
        let bot_manager = McpManager::new(vec![linear], &bot_settings, None, Vec::new(), bot_files, None, false).unwrap();
        let bot_prompt = prompt_section(Some(&bot_manager), &crate::deferred::Deferred::default(), None).unwrap();
        assert!(bot_prompt.contains("- linear-hub: Issue tracker. — list_issues (List issues)"), "{bot_prompt}");
    }

    #[test]
    fn merging_follows_the_precedence() {
        let server = |name: &str, command: &str| McpServerConfig {
            name: name.into(),
            command: Some(command.into()),
            ..Default::default()
        };
        let configured = vec![server("a", "config-a"), server("b", "config-b")];
        let json = vec![server("a", "json-a"), server("c", "json-c")];
        let mut disabled = server("b", "x");
        disabled.enabled = Some(false);
        let extra = vec![disabled, server("d-x", "extra"), server("d_x", "clash"), McpServerConfig {
            name: "bad name".into(),
            ..Default::default()
        }];
        let (servers, warnings) = merge_servers(&configured, json, &extra);
        let names: Vec<(&str, &str, bool)> =
            servers.iter().map(|s| (s.name.as_str(), s.command.as_deref().unwrap(), s.is_enabled())).collect();
        assert_eq!(names, vec![("a", "config-a", true), ("b", "x", false), ("c", "json-c", true), ("d-x", "extra", true)]);
        assert_eq!(warnings.len(), 2, "{warnings:?}");
    }

    #[test]
    fn settings_apply_to_the_mcp_json_server_of_their_name() {
        let off = |name: &str| McpServerConfig { name: name.into(), enabled: Some(false), ..Default::default() };
        let json = vec![McpServerConfig {
            name: "docs".into(),
            command: Some("docs-mcp".into()),
            args: vec!["--stdio".into()],
            ..Default::default()
        }];
        let (servers, warnings) = merge_servers(&[off("docs"), off("gone")], json, &[]);
        assert!(warnings.is_empty(), "{warnings:?}");
        assert_eq!(servers.len(), 1, "turning off a server that is not here leaves nothing");
        assert_eq!((servers[0].command.as_deref(), servers[0].args.len(), servers[0].is_enabled()), (Some("docs-mcp"), 1, false));
    }
}
