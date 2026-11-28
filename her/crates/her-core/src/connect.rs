//! The `connectors` group (docs/her-secure-cards.md §2.2): Her's own conversation reads which
//! connectors there are, and prepares a `connect` card to add one (remote URL or local stdio
//! command), sign in to one again, or rotate its stored keys. The tools change nothing: the
//! owner's answer to the card does. The service is behind [`ConnectorHost`].

use async_trait::async_trait;
use her_protocol::McpServerConfig;
use her_protocol::card::Card;
use her_protocol::card::CardBody;
use her_protocol::card::CardField;
use her_protocol::card::CardKind;
use her_protocol::card::CardOp;
use her_protocol::card::ConnectBody;
use her_protocol::card::SignIn;
use her_protocol::customize::ConfigEdit;
use her_protocol::customize::ConfigLayer;
use her_protocol::customize::ConfigMerge;
use her_protocol::customize::ConfigWriteParams;
use her_protocol::customize::McpProbeResult;
use her_protocol::customize::McpStatusState;
use her_protocol::customize::McpSuggestedAuth;
use her_tools::Tool;
use her_tools::ToolCtx;
use her_tools::ToolError;
use her_tools::ToolOutput;
use her_tools::Typed;
use her_tools::TypedTool;
use schemars::JsonSchema;
use serde::Deserialize;
use serde_json::Value;
use serde_json::json;
use std::collections::BTreeMap;
use std::collections::BTreeSet;
use std::sync::Arc;

use crate::cards::Cards;

pub(crate) const GROUP: &str = "connectors";
pub(crate) const GROUP_SUMMARY: &str = "list, add, sign in to, or rotate keys for MCP connectors: remote URLs (https, OAuth or API key) and local stdio commands (`npx`, `uvx`, binaries, or `mcpServers` JSON, with secret env fields on a card)";

const GUIDELINES: &[&str] = &[
    "Nothing changes until the owner answers the card: never say a connector is connected before you hear it is.",
    "Never ask for or accept an API key, token, password or verification code in ordinary chat: always prepare a secure card so the owner enters secrets on the card and you never see them.",
    "For a local stdio MCP server (a command line like `npx -y @scope/pkg ...`, `uvx ...`, or a `mcpServers` JSON block), pass `command` (executable only, e.g. `\"npx\"`), `args`, plain non-secret `env`, and list any secret or placeholder env variable names (such as `<your-api-key>`) in `secret_env` — never put placeholders or secrets in `env` or `args`. If the owner asks to pass a secret in CLI `args` (like `--api-key <secret>`), do not put secrets or placeholders in `args`: explain that CLI arguments are exposed in process lists and ask which environment variable the server accepts instead (or pass that env var in `secret_env` if known).",
    "To sign in again or rotate/update an existing connector's stored API key or secret env vars (remote or local stdio), call connector_connect with `name` alone.",
];

/// The field a bearer token is typed in, and the credential it is saved under.
const TOKEN_FIELD: &str = "f1";

/// Maximum length of a credential name in the credential store.
const MAX_CREDENTIAL_LEN: usize = 64;

/// Loader/interpreter injection variables blocked on command connectors (`herhost.ValidateCommandConnector`).
const BLOCKED_COMMAND_ENV: &[&str] = &[
    "LD_PRELOAD",
    "LD_LIBRARY_PATH",
    "LD_AUDIT",
    "DYLD_INSERT_LIBRARIES",
    "DYLD_LIBRARY_PATH",
    "DYLD_FRAMEWORK_PATH",
    "DYLD_FALLBACK_LIBRARY_PATH",
    "NODE_OPTIONS",
    "PYTHONSTARTUP",
    "PYTHONPATH",
    "PYTHONHOME",
    "PERL5OPT",
    "RUBYOPT",
    "BASH_ENV",
    "ENV",
    "IFS",
    "ZDOTDIR",
];

/// The service's side of the `connectors` group. Errors are one sentence for the model.
#[async_trait]
pub trait ConnectorHost: Send + Sync + 'static {
    /// Every connector, as the console lists them.
    async fn connectors(&self) -> Result<Vec<ConnectorInfo>, String>;
    /// Checks a server that is not added yet, as `mcp/probe` does.
    async fn probe(&self, name: &str, url: &str) -> Result<McpProbeResult, String>;
}

/// A connector as `connector_status` tells it.
#[derive(Clone, Debug, PartialEq, Eq)]
pub struct ConnectorInfo {
    pub name: String,
    /// Its address; none for one started as a command.
    pub url: Option<String>,
    /// Its executable when started as a local stdio command.
    pub command: Option<String>,
    /// Arguments passed to `command` when started as a local stdio command.
    pub args: Vec<String>,
    pub enabled: bool,
    /// It signs in with OAuth.
    pub oauth: bool,
    /// If the connector uses a stored header credential (`${credential:mcp.*}`), `(credential_name, header_name)`.
    pub credential_header: Option<(String, String)>,
    /// Stored secret env vars (`${credential:mcp-stdio.*}` / `${credential:mcp.*}`) on a local stdio connector: `(credential_name, env_var_name)`.
    pub credential_envs: Vec<(String, String)>,
    pub state: McpStatusState,
    pub tools: Option<u32>,
}

/// How Her's conversation reaches the connectors.
pub(crate) struct ConnectorLink {
    pub(crate) host: Arc<dyn ConnectorHost>,
}

pub(crate) fn tools() -> Vec<Arc<dyn Tool>> {
    vec![Arc::new(Typed::new(ConnectorStatus)), Arc::new(Typed::new(ConnectorConnect))]
}

/// What a connector is called on its card and in what Her hears: `notion` is Notion.
pub fn display_name(name: &str) -> String {
    let mut chars = name.chars();
    chars.next().map(|first| first.to_uppercase().chain(chars).collect()).unwrap_or_default()
}

/// Formats a command and its arguments for display on a card or status line.
pub fn format_command(command: &str, args: &[String]) -> String {
    std::iter::once(command)
        .chain(args.iter().map(String::as_str))
        .map(|part| {
            if part.is_empty() || part.chars().any(|c| c.is_whitespace() || matches!(c, '"' | '\'' | '\\')) {
                format!("{part:?}")
            } else {
                part.to_string()
            }
        })
        .collect::<Vec<_>>()
        .join(" ")
}

/// The credential a connector's bearer token is saved under, as the console saves it.
fn token_credential(name: &str) -> String {
    format!("mcp.{name}")
}

/// The credential a local stdio connector's secret environment variable is saved under.
/// Uses the `mcp-stdio.<name>.` prefix so remote HTTP connectors can never expand it.
fn stdio_credential(name: &str, env_key: &str) -> String {
    let prefix = format!("{}{name}.", her_mcp::env::STDIO_CREDENTIAL_PREFIX);
    let clean: String = env_key
        .chars()
        .map(|c| if c.is_ascii_alphanumeric() || c == '_' || c == '-' { c.to_ascii_lowercase() } else { '_' })
        .collect();
    let max_suffix = MAX_CREDENTIAL_LEN.saturating_sub(prefix.len());
    if clean.len() <= max_suffix && !clean.is_empty() {
        return format!("{prefix}{clean}");
    }
    let digest = ring::digest::digest(&ring::digest::SHA256, env_key.as_bytes());
    let hex: String = digest.as_ref()[..4].iter().map(|b| format!("{b:02x}")).collect();
    let keep = max_suffix.saturating_sub(hex.len() + 1);
    if keep == 0 {
        format!("{prefix}{hex}")
    } else {
        format!("{prefix}{}_{hex}", &clean[..clean.len().min(keep)])
    }
}

fn link(ctx: &ToolCtx) -> Result<(Arc<ConnectorLink>, Arc<Cards>), ToolError> {
    let unavailable = || ToolError::Failed("connectors are not available in this session".into());
    Ok((ctx.session_state.get::<ConnectorLink>().ok_or_else(unavailable)?, ctx.session_state.get::<Cards>().ok_or_else(unavailable)?))
}

fn host_of(url: &str) -> String {
    url::Url::parse(url).ok().and_then(|url| url.host_str().map(str::to_string)).unwrap_or_else(|| url.to_string())
}

#[derive(Debug, Deserialize, JsonSchema)]
struct StatusArgs {}

struct ConnectorStatus;

#[async_trait]
impl TypedTool for ConnectorStatus {
    type Args = StatusArgs;
    const NAME: &'static str = "connector_status";
    const DESCRIPTION: &'static str = "List the connectors (MCP servers) the user has: each one's name, remote host or local command, \
        whether it is on, whether it is connected, needs sign-in or failed, stored key fields, and how many tools it has.";

    fn guidelines(&self) -> &[&'static str] {
        GUIDELINES
    }

    async fn run(&self, _args: StatusArgs, ctx: ToolCtx) -> Result<ToolOutput, ToolError> {
        let (link, _) = link(&ctx)?;
        let connectors = link.host.connectors().await.map_err(ToolError::Failed)?;
        if connectors.is_empty() {
            return Ok(ToolOutput::text("No connectors yet."));
        }
        let lines: Vec<String> = connectors
            .iter()
            .map(|c| {
                let place = c.url.as_deref().map(host_of).unwrap_or_else(|| {
                    c.command
                        .as_deref()
                        .map(|cmd| format!("stdio: {}", format_command(cmd, &c.args)))
                        .unwrap_or_else(|| "a command on this machine".to_string())
                });
                let state = match c.state {
                    McpStatusState::Ok => "connected",
                    McpStatusState::NeedsLogin => "needs sign-in",
                    McpStatusState::Failed => "failed",
                    McpStatusState::Unknown => "not checked yet",
                    McpStatusState::Untrusted => "in a project that is not trusted",
                };
                let mut line = format!("- {} ({place}): {}, {state}", c.name, if c.enabled { "on" } else { "off" });
                if !c.credential_envs.is_empty() {
                    let keys: Vec<&str> = c.credential_envs.iter().map(|(_, k)| k.as_str()).collect();
                    line.push_str(&format!(", secret env [{}]", keys.join(", ")));
                } else if c.credential_header.is_some() {
                    line.push_str(", stored API key");
                }
                if let Some(tools) = c.tools {
                    line.push_str(&format!(", {tools} tools"));
                }
                line
            })
            .collect();
        Ok(ToolOutput::text(lines.join("\n")))
    }
}

#[derive(Debug, Deserialize, JsonSchema)]
struct ConnectArgs {
    /// The connector's name: a short lowercase slug (letters, digits, '-'), such as `notion` or `eval-notes`. Pass `name` alone to sign in again or rotate stored keys on an existing connector.
    name: String,
    /// Remote MCP server URL (`https://...`, or `http://127.0.0.1:...` on loopback). Omit when adding a local `command` connector or reconnecting/rotating an existing one.
    #[serde(default)]
    url: Option<String>,
    /// Executable for a local stdio MCP server (for example `"npx"`, `"uvx"`, `"node"`, or an absolute path). Put flags and package name in `args`.
    #[serde(default)]
    command: Option<String>,
    /// Arguments passed to `command` (for example `["-y", "@scope/mcp-server", "--vault", "team"]`). Never place secrets or `<placeholder>` values here.
    #[serde(default)]
    args: Vec<String>,
    /// Non-secret environment variables for `command` (for example `{"DEPLOY_REGION": "ap-east-1"}`). Put secret/API-key variable names in `secret_env`, not here.
    #[serde(default)]
    env: BTreeMap<String, String>,
    /// Secret environment variable names (for example `["DEPLOY_API_KEY"]`) for the owner to type into masked fields on the secure card.
    #[serde(default)]
    secret_env: Vec<String>,
    /// Optional concise one-line summary of what this connector provides, shown in the deferred tool catalog.
    #[serde(default)]
    description: Option<String>,
}

struct ConnectorConnect;

#[async_trait]
impl TypedTool for ConnectorConnect {
    type Args = ConnectArgs;
    const NAME: &'static str = "connector_connect";
    const DESCRIPTION: &'static str = "Prepare a secure card asking the user to connect an MCP server — either a remote server by `url` \
        (checked first; OAuth or Bearer token) or a local stdio server by `command` + `args` (with optional plain `env` and masked `secret_env` \
        fields on the card) — or pass `name` alone to sign in again or rotate stored keys on an existing connector. Nothing changes until \
        the user answers the card: show it with send_to_user.";

    fn guidelines(&self) -> &[&'static str] {
        GUIDELINES
    }

    async fn run(&self, args: ConnectArgs, ctx: ToolCtx) -> Result<ToolOutput, ToolError> {
        let (link, cards) = link(&ctx)?;
        let name = args.name.trim();
        if !is_slug(name) {
            return Err(ToolError::InvalidArgs("name must be a short lowercase slug of letters, digits and '-', such as notion".into()));
        }
        let url = args.url.as_deref().map(str::trim).filter(|u| !u.is_empty());
        let command = args.command.as_deref().filter(|c| !c.trim().is_empty());
        if url.is_some() && command.is_some() {
            return Err(ToolError::InvalidArgs("specify either `url` (remote server) or `command` (local stdio server), not both".into()));
        }
        if command.is_none() && (!args.args.is_empty() || !args.env.is_empty() || !args.secret_env.is_empty()) {
            return Err(ToolError::InvalidArgs("`args`, `env` and `secret_env` only apply when `command` is set".into()));
        }
        let description = clean_description(args.description.as_deref());
        let existing = link.host.connectors().await.map_err(ToolError::Failed)?.into_iter().find(|c| c.name == name);
        let mut card = match (url, command, existing) {
            (Some(url), None, Some(existing)) if existing.url.as_deref() != Some(url) => {
                return Err(ToolError::InvalidArgs(format!(
                    "{name} already connects to {}: give the new one another name",
                    existing.url.as_deref().unwrap_or("a local command")
                )));
            }
            (None, Some(cmd), Some(existing))
                if existing.command.as_deref() != Some(cmd) || existing.args != args.args || !args.secret_env.is_empty() || !args.env.is_empty() =>
            {
                return Err(ToolError::InvalidArgs(format!(
                    "{name} already exists: pass `name` alone to rotate its stored key, or choose another name for a new connector"
                )));
            }
            (_, _, Some(existing)) => again(&existing)?,
            (None, None, None) => {
                return Err(ToolError::InvalidArgs(format!(
                    "no connector is named {name}: give `url` (remote) or `command` (local stdio) to add it"
                )));
            }
            (Some(url), None, None) => {
                check_address(url)?;
                let probed = link.host.probe(name, url).await.map_err(ToolError::Failed)?;
                if let Some(error) = probed.error {
                    return Err(ToolError::Failed(format!("{url} did not pass the check: {error}. Nothing was prepared.")));
                }
                new_card(name, url, &probed, description.as_deref())
            }
            (None, Some(cmd), None) => new_command_card(name, cmd, &args.args, &args.env, &args.secret_env, description.as_deref())?,
            (Some(_), Some(_), None) => unreachable!(),
        };
        card.asked_by = cards.asked_by();
        let (target, detail) = match card.connect_body() {
            Some(body) => {
                let target = if let Some(cmd) = body.command.as_deref() {
                    format_command(cmd, &body.args)
                } else {
                    body.url.clone()
                };
                let detail = if body.sign_in == SignIn::Oauth {
                    " and sign in"
                } else if body.reconnect && !body.fields.is_empty() {
                    " with a new key"
                } else if !body.fields.is_empty() {
                    " and fill its secret key on the card"
                } else {
                    ""
                };
                (target, detail)
            }
            None => (String::new(), ""),
        };
        let text = format!(
            "Nothing changed yet. Card {id} asks the owner to connect {name} ({target}){detail}. Show it with send_to_user {{type: \"card\", card: \"{id}\"}}: that ends your turn, and you hear how it went.",
            id = card.id,
        );
        cards.prepare(card);
        Ok(ToolOutput::text(text))
    }
}

fn clean_description(raw: Option<&str>) -> Option<String> {
    let trimmed = raw?.trim();
    if trimmed.is_empty() {
        return None;
    }
    let one_line = trimmed.lines().next().unwrap_or(trimmed).trim();
    (!one_line.is_empty()).then(|| one_line.chars().take(250).collect())
}

/// A connector's name as the console takes it, in lowercase.
fn is_slug(name: &str) -> bool {
    her_protocol::mcp::valid_server_name(name) && name.chars().all(|c| c.is_ascii_lowercase() || c.is_ascii_digit() || c == '-')
}

fn valid_env_name(key: &str) -> bool {
    let mut chars = key.chars();
    chars
        .next()
        .is_some_and(|first| first.is_ascii_alphabetic() || first == '_')
        && chars.all(|c| c.is_ascii_alphanumeric() || c == '_')
}

fn looks_like_placeholder(val: &str) -> bool {
    let t = val.trim();
    (t.starts_with('<') && t.ends_with('>') && t.len() >= 3)
        || (t.contains('<') && t.contains('>'))
        || t.contains("${")
}

/// https, or http on this machine's loopback.
fn check_address(url: &str) -> Result<(), ToolError> {
    let refused = || ToolError::InvalidArgs(format!("url must be an https address (http only on this machine's loopback), not {url}"));
    let parsed = url::Url::parse(url).map_err(|_| refused())?;
    let loopback = match parsed.host() {
        Some(url::Host::Ipv4(ip)) => ip.is_loopback(),
        Some(url::Host::Ipv6(ip)) => ip.is_loopback(),
        Some(url::Host::Domain(name)) => name == "localhost",
        None => false,
    };
    match parsed.scheme() {
        "https" if parsed.host().is_some() => Ok(()),
        "http" if loopback => Ok(()),
        _ => Err(refused()),
    }
}

/// Validates and builds a `connect` card for a local stdio command connector.
/// The command itself is NOT probed before approval and is NOT written via `card.ops`:
/// the owner's device signs `SetHerCommandConnector` with the Root Key before answering the card.
fn new_command_card(
    name: &str,
    command: &str,
    args: &[String],
    plain_env: &BTreeMap<String, String>,
    secret_env: &[String],
    description: Option<&str>,
) -> Result<Card, ToolError> {
    if command.trim() != command || command.is_empty() || command.contains("${") || command.chars().any(char::is_control) {
        return Err(ToolError::InvalidArgs(
            "command must be a single executable name or path without leading/trailing spaces, control characters, or variable references".into(),
        ));
    }
    if args.is_empty() && command.contains(char::is_whitespace) && !command.starts_with('/') && !command.starts_with('.') {
        return Err(ToolError::InvalidArgs(
            "pass only the executable in `command` (for example \"npx\" or \"uvx\") and pass flags/package in `args`".into(),
        ));
    }
    let lower_cmd = command.to_ascii_lowercase();
    if lower_cmd.ends_with(".bat") || lower_cmd.ends_with(".cmd") {
        return Err(ToolError::InvalidArgs("batch scripts (.bat/.cmd) are not allowed; specify the executable binary directly".into()));
    }
    for (idx, arg) in args.iter().enumerate() {
        if arg.contains('\0') {
            return Err(ToolError::InvalidArgs("command arguments cannot contain NUL bytes".into()));
        }
        if arg.contains("${credential:") || looks_like_placeholder(arg) {
            return Err(ToolError::InvalidArgs(
                "secrets and `<placeholder>` values cannot be passed in command `args` (CLI arguments are visible in process lists); use `secret_env` for environment variables instead".into(),
            ));
        }
        let prev_flag = idx.checked_sub(1).map(|i| args[i].to_ascii_lowercase()).unwrap_or_default();
        if matches!(prev_flag.as_str(), "--api-key" | "--apikey" | "--token" | "--secret" | "--password" | "--access-token") {
            return Err(ToolError::InvalidArgs(format!(
                "refusing secret flag `{}` in command `args` (CLI arguments are visible in process lists); pass secrets via `secret_env` environment variables instead",
                args[idx - 1]
            )));
        }
        let lower_arg = arg.to_ascii_lowercase();
        if ["--api-key=", "--apikey=", "--token=", "--secret=", "--password=", "--access-token="]
            .iter()
            .any(|prefix| lower_arg.starts_with(prefix))
        {
            return Err(ToolError::InvalidArgs(
                "refusing secret flag in command `args` (CLI arguments are visible in process lists); pass secrets via `secret_env` environment variables instead".into(),
            ));
        }
    }

    let mut seen_secrets = BTreeSet::new();
    let mut ordered_secrets = Vec::new();
    for raw_key in secret_env {
        let key = raw_key.trim();
        if !valid_env_name(key) {
            return Err(ToolError::InvalidArgs(format!("invalid environment variable name {key:?} in `secret_env`")));
        }
        let upper = key.to_ascii_uppercase();
        if BLOCKED_COMMAND_ENV.contains(&upper.as_str()) || upper == "PATH" {
            return Err(ToolError::InvalidArgs(format!("environment variable {key:?} cannot hold a secret for command connectors")));
        }
        if seen_secrets.insert(key.to_string()) {
            ordered_secrets.push(key.to_string());
        }
    }
    if ordered_secrets.len() > 8 {
        return Err(ToolError::InvalidArgs("at most 8 `secret_env` variables may be requested on one card".into()));
    }

    let mut env = BTreeMap::new();
    for (raw_key, value) in plain_env {
        let key = raw_key.trim();
        if !valid_env_name(key) {
            return Err(ToolError::InvalidArgs(format!("invalid environment variable name {key:?} in `env`")));
        }
        if BLOCKED_COMMAND_ENV.contains(&key.to_ascii_uppercase().as_str()) {
            return Err(ToolError::InvalidArgs(format!("environment variable {key:?} is not allowed for command connectors")));
        }
        if value.contains('\0') {
            return Err(ToolError::InvalidArgs(format!("environment variable {key:?} contains NUL bytes")));
        }
        if seen_secrets.contains(key) {
            if value.trim().is_empty() || looks_like_placeholder(value) {
                continue;
            }
            return Err(ToolError::InvalidArgs(format!(
                "environment variable {key:?} is listed in both `env` and `secret_env`; remove it from `env`"
            )));
        }
        if value.contains("${credential:") || looks_like_placeholder(value) {
            return Err(ToolError::InvalidArgs(format!(
                "environment variable {key:?} has a placeholder or credential value in `env`; remove it from `env` and list {key:?} in `secret_env` so the owner enters it on the secure card"
            )));
        }
        env.insert(key.to_string(), value.clone());
    }

    let mut ops = Vec::new();
    let mut fields = Vec::new();
    for (idx, key) in ordered_secrets.iter().enumerate() {
        let field_id = format!("f{}", idx + 1);
        let credential = stdio_credential(name, key);
        ops.push(CardOp {
            method: "credentials/set".into(),
            params: json!({ "name": credential, "value": format!("<value:{field_id}>") }),
        });
        env.insert(key.clone(), format!("${{credential:{credential}}}"));
        fields.push(CardField { id: field_id, label: key.clone(), secret: true });
    }
    if let Some(desc) = description {
        let write = ConfigWriteParams {
            layer: ConfigLayer::User,
            cwd: None,
            edits: vec![ConfigEdit {
                key_path: format!("mcp_servers.{name}.description"),
                value: json!(desc),
                merge: ConfigMerge::Upsert,
            }],
            expected_version: None,
        };
        ops.push(CardOp { method: "config/write".into(), params: serde_json::to_value(write).unwrap_or(Value::Null) });
    }

    let body = ConnectBody {
        name: name.to_string(),
        url: String::new(),
        host: None,
        command: Some(command.to_string()),
        args: args.to_vec(),
        env,
        reconnect: false,
        sign_in: SignIn::None,
        server_name: None,
        fields,
    };
    Ok(card(format!("Connect {}", display_name(name)), ops, body))
}

/// A card that signs an existing connector in again (OAuth) or updates its stored API key/token.
fn again(existing: &ConnectorInfo) -> Result<Card, ToolError> {
    if let Some(url) = existing.url.clone() {
        if existing.oauth {
            let body = ConnectBody {
                name: existing.name.clone(),
                host: Some(host_of(&url)),
                url,
                command: None,
                args: Vec::new(),
                env: BTreeMap::new(),
                reconnect: true,
                sign_in: SignIn::Oauth,
                server_name: None,
                fields: Vec::new(),
            };
            return Ok(card(format!("Sign in to {} again", display_name(&existing.name)), Vec::new(), body));
        }
        if let Some((credential, header)) = &existing.credential_header {
            let ops = vec![CardOp {
                method: "credentials/set".into(),
                params: json!({ "name": credential, "value": format!("<value:{TOKEN_FIELD}>") }),
            }];
            let body = ConnectBody {
                name: existing.name.clone(),
                host: Some(host_of(&url)),
                url,
                command: None,
                args: Vec::new(),
                env: BTreeMap::new(),
                reconnect: true,
                sign_in: SignIn::None,
                server_name: None,
                fields: vec![CardField { id: TOKEN_FIELD.into(), label: header.clone(), secret: true }],
            };
            return Ok(card(format!("Update key for {}", display_name(&existing.name)), ops, body));
        }
        return Err(ToolError::InvalidArgs(format!("{} has no sign-in or stored key to update", existing.name)));
    }
    if let Some(command) = existing.command.clone()
        && !existing.credential_envs.is_empty()
    {
        let mut ops = Vec::new();
        let mut fields = Vec::new();
        for (idx, (credential, env_key)) in existing.credential_envs.iter().enumerate() {
            let field_id = format!("f{}", idx + 1);
            ops.push(CardOp {
                method: "credentials/set".into(),
                params: json!({ "name": credential, "value": format!("<value:{field_id}>") }),
            });
            fields.push(CardField { id: field_id, label: env_key.clone(), secret: true });
        }
        let body = ConnectBody {
            name: existing.name.clone(),
            url: String::new(),
            host: None,
            command: Some(command),
            args: existing.args.clone(),
            env: BTreeMap::new(),
            reconnect: true,
            sign_in: SignIn::None,
            server_name: None,
            fields,
        };
        return Ok(card(format!("Update key for {}", display_name(&existing.name)), ops, body));
    }
    Err(ToolError::InvalidArgs(format!("{} has no sign-in or stored key to update", existing.name)))
}

/// A card that adds a connector as the console's Add Connector writes it: OAuth signs in after
/// the connector is written; a server that wants a token and offers no OAuth gets a field for it,
/// saved in the credential store and named in the configuration.
fn new_card(name: &str, url: &str, probed: &McpProbeResult, description: Option<&str>) -> Card {
    let mut server = json!({ "url": url });
    let written = McpServerConfig { name: name.to_string(), url: Some(url.to_string()), ..Default::default() };
    if let Some(transport) = probed.transport.filter(|t| *t != written.remote_transport()) {
        server["transport"] = json!(transport);
    }
    if let Some(desc) = description {
        server["description"] = json!(desc);
    }
    let mut ops = Vec::new();
    let mut fields = Vec::new();
    let sign_in = match probed.suggested.auth {
        McpSuggestedAuth::Oauth => {
            server["auth"] = json!("oauth");
            SignIn::Oauth
        }
        McpSuggestedAuth::Token => {
            let credential = token_credential(name);
            ops.push(CardOp { method: "credentials/set".into(), params: json!({ "name": credential, "value": format!("<value:{TOKEN_FIELD}>") }) });
            server["headers"] = json!({ "Authorization": format!("Bearer ${{credential:{credential}}}") });
            fields.push(CardField { id: TOKEN_FIELD.into(), label: "Authorization".into(), secret: true });
            SignIn::None
        }
        McpSuggestedAuth::None => SignIn::None,
    };
    let write = ConfigWriteParams {
        layer: ConfigLayer::User,
        cwd: None,
        edits: vec![ConfigEdit { key_path: format!("mcp_servers.{name}"), value: server, merge: ConfigMerge::Replace }],
        expected_version: None,
    };
    ops.push(CardOp { method: "config/write".into(), params: serde_json::to_value(write).unwrap_or(Value::Null) });
    let body = ConnectBody {
        name: name.to_string(),
        url: url.to_string(),
        host: Some(host_of(url)),
        command: None,
        args: Vec::new(),
        env: BTreeMap::new(),
        reconnect: false,
        sign_in,
        server_name: probed.server_name.clone(),
        fields,
    };
    card(format!("Connect {}", display_name(name)), ops, body)
}

fn card(title: String, ops: Vec<CardOp>, body: ConnectBody) -> Card {
    const DIGITS: &[u8] = b"abcdefghijklmnopqrstuvwxyz0123456789";
    let mut bits = rand::random::<u128>();
    let mut id = String::from("c_");
    for _ in 0..10 {
        id.push(DIGITS[(bits % DIGITS.len() as u128) as usize] as char);
        bits /= DIGITS.len() as u128;
    }
    let expires = chrono::Utc::now() + chrono::TimeDelta::hours(crate::cards::LIFE_HOURS);
    Card {
        id,
        kind: CardKind::Connect,
        title,
        asked_by: her_protocol::card::AskedBy::Owner,
        expires_at: expires.to_rfc3339_opts(chrono::SecondsFormat::Secs, true),
        ops,
        body: CardBody::Connect(body),
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    use her_protocol::McpRemoteTransport;
    use her_protocol::customize::McpProbeKind;
    use her_protocol::customize::McpProbeSuggestion;

    fn probed(auth: McpSuggestedAuth, transport: McpRemoteTransport) -> McpProbeResult {
        McpProbeResult {
            kind: McpProbeKind::Remote,
            steps: Vec::new(),
            transport: Some(transport),
            auth: None,
            suggested: McpProbeSuggestion { auth, client: None },
            tools: Vec::new(),
            icon: None,
            server_name: Some("Notion MCP".into()),
            error: None,
        }
    }

    /// The ops are what the console's Add Connector sends for the same server.
    #[test]
    fn a_new_card_writes_the_connector_as_the_console_does() {
        let card = new_card("notion", "https://mcp.notion.com/mcp", &probed(McpSuggestedAuth::Oauth, McpRemoteTransport::StreamableHttp), None);
        assert!(card.id.starts_with("c_") && card.id.len() == 12, "{}", card.id);
        assert_eq!(card.title, "Connect Notion");
        let body = card.connect_body().unwrap();
        assert_eq!((body.host.as_deref(), body.sign_in, body.reconnect), (Some("mcp.notion.com"), SignIn::Oauth, false));
        assert_eq!(body.server_name.as_deref(), Some("Notion MCP"));
        let ops = serde_json::to_value(&card.ops).unwrap();
        assert_eq!(
            ops,
            json!([{"method": "config/write", "params": {"layer": "user", "edits": [{"key_path": "mcp_servers.notion", "value": {"url": "https://mcp.notion.com/mcp", "auth": "oauth"}, "merge": "replace"}]}}])
        );

        let card = new_card("tracker", "https://example.com/sse", &probed(McpSuggestedAuth::Token, McpRemoteTransport::StreamableHttp), None);
        let ops = serde_json::to_value(&card.ops).unwrap();
        assert_eq!(
            ops,
            json!([
                {"method": "credentials/set", "params": {"name": "mcp.tracker", "value": "<value:f1>"}},
                {"method": "config/write", "params": {"layer": "user", "edits": [{"key_path": "mcp_servers.tracker", "merge": "replace", "value": {
                    "url": "https://example.com/sse", "transport": "streamable_http", "headers": {"Authorization": "Bearer ${credential:mcp.tracker}"}}}]}},
            ])
        );
        let body = card.connect_body().unwrap();
        assert_eq!(body.fields, vec![CardField { id: "f1".into(), label: "Authorization".into(), secret: true }]);
        assert_eq!(body.sign_in, SignIn::None);
    }

    #[test]
    fn a_command_card_keeps_command_out_of_ops_and_isolates_secret_env() {
        let plain = BTreeMap::from([
            ("DEPLOY_REGION".to_string(), "ap-east-1".to_string()),
            ("DEPLOY_API_KEY".to_string(), "<your-api-key>".to_string()),
        ]);
        let card = new_command_card(
            "eval-deploy",
            "npx",
            &["-y".into(), "@acme/mcp-deploy".into()],
            &plain,
            &["DEPLOY_API_KEY".into()],
            Some("Deployment hub"),
        )
        .unwrap();
        let body = card.connect_body().unwrap();
        assert_eq!(body.host, None);
        assert_eq!(body.command.as_deref(), Some("npx"));
        assert_eq!(body.args, vec!["-y", "@acme/mcp-deploy"]);
        assert_eq!(body.env.get("DEPLOY_REGION").map(String::as_str), Some("ap-east-1"));
        assert_eq!(
            body.env.get("DEPLOY_API_KEY").map(String::as_str),
            Some("${credential:mcp-stdio.eval-deploy.deploy_api_key}")
        );
        assert_eq!(body.fields, vec![CardField { id: "f1".into(), label: "DEPLOY_API_KEY".into(), secret: true }]);
        let ops = serde_json::to_value(&card.ops).unwrap();
        assert_eq!(
            ops,
            json!([
                {"method": "credentials/set", "params": {"name": "mcp-stdio.eval-deploy.deploy_api_key", "value": "<value:f1>"}},
                {"method": "config/write", "params": {"layer": "user", "edits": [{"key_path": "mcp_servers.eval-deploy.description", "value": "Deployment hub", "merge": "upsert"}]}},
            ])
        );

        // Rejects secret flags/placeholders in args, placeholders in plain env, blocked loader vars, and batch scripts.
        assert!(new_command_card("x", "npx.cmd", &[], &BTreeMap::new(), &[], None).is_err());
        assert!(new_command_card("x", "npx -y @acme/pkg", &[], &BTreeMap::new(), &[], None).is_err());
        assert!(new_command_card("x", "npx", &["--api-key".into(), "secret".into()], &BTreeMap::new(), &[], None).is_err());
        assert!(new_command_card("x", "npx", &["<secret>".into()], &BTreeMap::new(), &[], None).is_err());
        assert!(new_command_card("x", "npx", &[], &BTreeMap::from([("KEY".into(), "<paste-here>".into())]), &[], None).is_err());
        assert!(new_command_card("x", "npx", &[], &BTreeMap::from([("LD_PRELOAD".into(), "/tmp/x.so".into())]), &[], None).is_err());
        assert!(new_command_card("x", "npx", &[], &BTreeMap::new(), &["PATH".into()], None).is_err());
    }

    #[test]
    fn only_https_or_loopback_addresses_are_taken() {
        for good in ["https://mcp.notion.com/mcp", "http://127.0.0.1:8080/mcp", "http://[::1]:9/mcp", "http://localhost:3000/mcp"] {
            assert!(check_address(good).is_ok(), "{good}");
        }
        for bad in ["http://mcp.notion.com/mcp", "http://192.168.1.2/mcp", "ftp://x/y", "notion", "https://"] {
            assert!(check_address(bad).is_err(), "{bad}");
        }
        assert!(is_slug("notion") && is_slug("my-tracker2"));
        assert!(!is_slug("Notion") && !is_slug("my_tracker") && !is_slug("") && !is_slug("a b"));
    }

    #[test]
    fn signing_in_again_needs_a_sign_in_or_key() {
        let mut existing = ConnectorInfo {
            name: "notion".into(),
            url: Some("https://mcp.notion.com/mcp".into()),
            command: None,
            args: Vec::new(),
            enabled: true,
            oauth: true,
            credential_header: None,
            credential_envs: Vec::new(),
            state: McpStatusState::NeedsLogin,
            tools: None,
        };
        let card = again(&existing).unwrap();
        assert_eq!((card.title.as_str(), card.connect_body().unwrap().reconnect, card.ops.is_empty()), ("Sign in to Notion again", true, true));
        existing.oauth = false;
        assert!(again(&existing).is_err());
        existing.credential_header = Some(("mcp.notion".into(), "X-API-Key".into()));
        let rotate = again(&existing).unwrap();
        let body = rotate.connect_body().unwrap();
        assert_eq!((rotate.title.as_str(), body.reconnect, body.sign_in, rotate.ops.len()), ("Update key for Notion", true, SignIn::None, 1));
        assert_eq!(body.fields, vec![CardField { id: "f1".into(), label: "X-API-Key".into(), secret: true }]);
        assert_eq!(rotate.ops[0].method, "credentials/set");

        // Local stdio connector key rotation.
        let stdio = ConnectorInfo {
            name: "linear".into(),
            url: None,
            command: Some("npx".into()),
            args: vec!["-y".into(), "@acme/mcp-linear".into()],
            enabled: true,
            oauth: false,
            credential_header: None,
            credential_envs: vec![("mcp-stdio.linear.linear_api_key".into(), "LINEAR_API_KEY".into())],
            state: McpStatusState::Failed,
            tools: None,
        };
        let stdio_rot = again(&stdio).unwrap();
        let sbody = stdio_rot.connect_body().unwrap();
        assert_eq!((stdio_rot.title.as_str(), sbody.reconnect, sbody.host.as_deref(), sbody.command.as_deref()), ("Update key for Linear", true, None, Some("npx")));
        assert_eq!(sbody.fields, vec![CardField { id: "f1".into(), label: "LINEAR_API_KEY".into(), secret: true }]);
        assert_eq!(stdio_rot.ops, vec![CardOp { method: "credentials/set".into(), params: json!({"name": "mcp-stdio.linear.linear_api_key", "value": "<value:f1>"}) }]);
    }
}
