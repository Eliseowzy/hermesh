//! QuickJS-backed browser REPL tools (`browser_js` / `browser_js_reset`) wired to `BrowserHandle`
//! and `her-core`'s existing `Judge` / `site_policy` security gates.

use async_trait::async_trait;
use base64::Engine;
use her_browser::BrowserError;
use her_browser::policy::AddressClass;
use her_browser::policy::classify_url;
use her_browser::session::Action;
use her_browser::session::AxFilter;
use her_browser::session::Place;
use her_browser::session::SettleMode;
use her_browser::session::SnapshotMode;
use her_browser::session::SnapshotRequest;
use her_browser::session::WaitFor;
use her_browser_repl::HostError;
use her_browser_repl::HostErrorKind;
use her_browser_repl::HostHandler;
use her_browser_repl::ReplError;
use her_llm::UserContent;
use her_tools::Authority;
use her_tools::Environment;
use her_tools::ToolCategory;
use her_tools::ToolCtx;
use her_tools::ToolDescription;
use her_tools::ToolError;
use her_tools::ToolKind;
use her_tools::ToolOutput;
use her_tools::TypedTool;
use schemars::JsonSchema;
use serde::Deserialize;
use serde_json::Value;
use serde_json::json;
use std::path::PathBuf;
use std::sync::Arc;
use std::time::Duration;
use url::Url;

use crate::browser::BrowserHandle;
use crate::browser::Checkpoint;
use crate::browser::Which;
use crate::browser::ensure;
use crate::browser::handle;
use crate::browser::in_use;
use crate::browser::page_target;
use crate::browser::pick;
use crate::browser::pick_new;
use crate::browser::session_of;
use crate::browser::start;
use crate::hooks::Gate;

const MAX_REPL_TIMEOUT_MS: u64 = 120_000;

#[derive(Deserialize, JsonSchema)]
pub(crate) struct JsArgs {
    /// JavaScript code to run in the persistent QuickJS browser REPL.
    /// Top-level `await` is supported; store cross-call values on `state` (e.g. `state.items = []`).
    code: String,
    /// Optional execution timeout in milliseconds (capped by `browser.repl_timeout_secs`, max 120000).
    timeout_ms: Option<u64>,
}

#[derive(Deserialize, JsonSchema)]
pub(crate) struct JsResetArgs {}

pub(crate) struct BrowserJs {
    pub(crate) both: bool,
}

pub(crate) struct BrowserJsReset;

#[async_trait]
impl TypedTool for BrowserJs {
    type Args = JsArgs;
    const NAME: &'static str = "browser_js";
    const DESCRIPTION: &'static str = "Run JavaScript in a sandboxed QuickJS REPL to automate multi-step browser \
        workflows (loops, pagination, conditionals, bulk extraction) with Playwright-style locators. \
        Globals: `page` (current tab), `tabs` (`list/open/select/close/current`), `state` (persists across calls), \
        `output` (`write(val)`, `image(shot)`), `sleep(ms)`. \
        Page & Locator API: `page.goto(url)`, `page.snapshot()`, `page.screenshot()`, `page.wait(...)`, \
        `page.frame(ref)`, `page.locator(css)`, `page.getByRole(role, {name, exact})`, `page.getByLabel(text)`, \
        `page.getByText(text)`, `.filter({hasText, role, name})`, `.first()/.last()/.nth(i)`, \
        `.click/.fill/.type/.press/.check/.uncheck/.selectOption/.scroll/.upload` (accept `{settle: 'full'|'fast'|'none', timeout}`), \
        `.count()/.isVisible()/.textContent()/.allTextContents()/.waitFor()/.ref()`. \
        Every browser action checks site permissions dynamically; if an unapproved site is hit, the script stops and \
        reports the missing approval so you can approve it via a single-step browser tool.";

    fn kind(&self) -> ToolKind {
        ToolKind::Mutating
    }

    async fn authorities(&self, _args: &JsArgs, _ctx: &ToolCtx) -> Result<Vec<Authority>, ToolError> {
        // Dynamic per-call permission checks happen inside `BrowserReplHost` via `Judge`.
        Ok(Vec::new())
    }

    fn describe(&self, args: &Value, _env: &dyn Environment) -> ToolDescription {
        let code = args.get("code").and_then(Value::as_str).unwrap_or("");
        let first = code
            .lines()
            .map(str::trim)
            .find(|l| !l.is_empty() && !l.starts_with("//"))
            .unwrap_or("script");
        let short: String = first.chars().take(72).collect();
        ToolDescription {
            category: ToolCategory::Execute,
            title: format!("browser_js: {short}"),
            locations: Vec::new(),
        }
    }

    async fn run(&self, args: JsArgs, ctx: ToolCtx) -> Result<ToolOutput, ToolError> {
        if args.code.trim().is_empty() {
            return Err(ToolError::InvalidArgs("code must not be empty".into()));
        }
        let h = handle(&ctx)?;
        let default_timeout = h.repl_timeout();
        let timeout = match args.timeout_ms {
            Some(ms) => Duration::from_millis(ms.clamp(50, MAX_REPL_TIMEOUT_MS)).min(Duration::from_millis(MAX_REPL_TIMEOUT_MS)),
            None => default_timeout,
        };
        Checkpoint::require_clear(&ctx.output_dir, "action")?;
        let repl = h.repl_client();
        let host = Arc::new(BrowserReplHost {
            ctx: ctx.clone(),
            handle: h.clone(),
            both: self.both,
            deadline: crate::task::tool_deadline(),
            steps: Default::default(),
            action: Default::default(),
        });
        let execution = repl.exec(&args.code, timeout, &ctx.cancel, host.clone()).await;
        let steps = std::mem::take(&mut *host.steps.lock());
        let action = *host.action.lock().await;
        let incomplete = action.is_some() && (action != Some(true) || !matches!(&execution, Ok(out) if out.error.is_none()));
        let mut details = json!({"browser_steps": steps});
        let mut parts = Vec::new();
        if incomplete {
            details["write_uncertain"] = json!(true);
            parts.push("Script stopped after an action may have run. Take a standalone browser_snapshot and check the record. Do not rerun the script.".to_string());
        } else if action.is_some() {
            Checkpoint::clear(&ctx.output_dir)?;
        }
        if steps.iter().any(|s| s.write.is_some()) {
            parts.push("A write was sent. Verify the record before claiming success. Do not resubmit.".into());
        }
        if steps.last().is_some_and(|s| s.readiness != "loaded") {
            parts.push("Page state is provisional. Check the target condition before reporting final values.".into());
        }
        let exec = match execution {
            Ok(out) => out,
            Err(ReplError::Cancelled) => return Err(ToolError::Cancelled),
            Err(ReplError::Timeout(ms)) => {
                parts.push(format!("browser_js timed out after {ms}ms; the REPL worker was restarted and `state` was cleared."));
                return Ok(ToolOutput::error(parts.join("\n")).with_details(details));
            }
            Err(err) => {
                parts.push(err.to_string());
                return Ok(ToolOutput::error(parts.join("\n")).with_details(details));
            }
        };

        if exec.restarted {
            parts.push("[note] The browser REPL worker was restarted; previous `state` was cleared.".into());
        }
        parts.extend(exec.texts);
        if let Some(val) = exec.return_value {
            parts.push(val);
        }

        let mut is_error = incomplete;
        if let Some(err) = exec.error {
            is_error = true;
            match err.host_error.as_ref().map(|e| &e.kind) {
                Some(HostErrorKind::ApprovalRequired { summary, reason }) => {
                    let detail = reason.as_deref().unwrap_or("site approval is required");
                    parts.push(format!(
                        "Stopped: approval required ({summary}) — {detail}. \
                         Call a single-step browser tool (e.g. browser_navigate or browser_act) on that site to request user approval. Continue only unfinished work."
                    ));
                }
                _ => {
                    parts.push(format!("Error: {}", err.message));
                }
            }
        } else if parts.is_empty() {
            // Attach a compact current-tab status header when the script produced no explicit output.
            if let Ok(which) = pick(&ctx, None, None)
                && let Some(session) = session_of(&ctx, which)
                && !session.is_dead()
                && let Ok(summary) = session.tab_summary(None).await
            {
                let mut line = format!("OK (tab {}: {} — {})", summary.tab, summary.title, summary.url);
                if summary.new_errors > 0 {
                    line.push_str(&format!(" [{} new console error(s)]", summary.new_errors));
                }
                if !summary.notes.is_empty() {
                    line.push('\n');
                    line.push_str(&summary.notes.join("\n"));
                }
                parts.push(line);
            } else {
                parts.push("OK".into());
            }
        }

        let mut content = vec![UserContent::Text { text: parts.join("\n") }];
        for img in exec.images {
            content.push(UserContent::Image {
                mime_type: img.mime,
                data: img.base64,
            });
        }
        Ok(ToolOutput {
            content,
            is_error,
            details: Some(details),
            ends_task: false,
        })
    }
}

#[async_trait]
impl TypedTool for BrowserJsReset {
    type Args = JsResetArgs;
    const NAME: &'static str = "browser_js_reset";
    const DESCRIPTION: &'static str = "Reset the QuickJS browser REPL worker and clear all variables stored in `state`.";

    fn kind(&self) -> ToolKind {
        ToolKind::Mutating
    }

    async fn authorities(&self, _args: &JsResetArgs, _ctx: &ToolCtx) -> Result<Vec<Authority>, ToolError> {
        Ok(Vec::new())
    }

    fn describe(&self, _args: &Value, _env: &dyn Environment) -> ToolDescription {
        ToolDescription {
            category: ToolCategory::Execute,
            title: "reset browser REPL".into(),
            locations: Vec::new(),
        }
    }

    async fn run(&self, _args: JsResetArgs, ctx: ToolCtx) -> Result<ToolOutput, ToolError> {
        let h = handle(&ctx)?;
        if let Some(repl) = h.existing_repl_client() {
            let _ = repl.reset().await;
        }
        Ok(ToolOutput::text("Browser REPL reset."))
    }
}

struct BrowserReplHost {
    ctx: ToolCtx,
    handle: Arc<BrowserHandle>,
    both: bool,
    deadline: Option<tokio::time::Instant>,
    steps: parking_lot::Mutex<Vec<her_browser::session::Observation>>,
    // None before the first dispatch, false while in flight or uncertain.
    action: tokio::sync::Mutex<Option<bool>>,
}

impl BrowserReplHost {
    async fn check(&self, authorities: Vec<Authority>) -> Result<(), HostError> {
        if authorities.is_empty() {
            return Ok(());
        }
        let Some(judge) = self.handle.judge_fn() else {
            return Err(HostError::permission_denied("permissions cannot be checked here"));
        };
        match judge(authorities).await {
            Gate::Allow => Ok(()),
            Gate::Deny(reason) => Err(HostError::permission_denied(reason)),
            Gate::Ask { summary, reason, .. } => Err(HostError::approval_required(summary, reason)),
        }
    }

    fn parse_which(&self, raw: Option<&str>) -> Result<Option<Which>, HostError> {
        match raw {
            None | Some("") => Ok(None),
            Some("builtin") => Ok(Some(Which::Builtin)),
            Some("yours") if self.both => Ok(Some(Which::Yours)),
            Some("yours") => Ok(Some(Which::Yours)),
            Some(other) => Err(HostError::failed(format!("unknown browser \"{other}\": use \"builtin\" or \"yours\""))),
        }
    }

    fn map_tool_err(err: ToolError) -> HostError {
        let msg = err.to_string();
        if msg.contains("paused while a Chrome sign-in card") {
            HostError::sensitive_blocked(msg)
        } else {
            HostError::failed(msg)
        }
    }

    fn map_browser_err(err: BrowserError) -> HostError {
        match err {
            BrowserError::PageChanged { now } => HostError::page_changed(now),
            BrowserError::StaleRef(msg) => HostError::stale_ref(msg),
            other => {
                let msg = other.to_string();
                if msg.contains("sensitive sign-in") {
                    HostError::sensitive_blocked(msg)
                } else {
                    HostError::failed(msg)
                }
            }
        }
    }
}

#[async_trait]
impl HostHandler for BrowserReplHost {
    async fn call(&self, method: &str, params: Value) -> Result<Value, HostError> {
        if self.deadline.is_some_and(|deadline| tokio::time::Instant::now() >= deadline) {
            return Err(HostError::failed(crate::task::RESERVED));
        }
        match method {
            "sleep" => {
                let ms = params["ms"].as_u64().unwrap_or(0).min(60_000);
                tokio::select! {
                    _ = self.ctx.cancel.cancelled() => Err(HostError::failed("cancelled")),
                    _ = tokio::time::sleep(Duration::from_millis(ms)) => Ok(json!({})),
                }
            }
            "navigate" => self.handle_navigate(&params, false).await,
            "tabs_open" => self.handle_navigate(&params, true).await,
            "tabs_list" => self.handle_tabs_list().await,
            "tabs_select" => self.handle_tabs_select(&params).await,
            "tabs_close" => self.handle_tabs_close(&params).await,
            "snapshot" => self.handle_snapshot(&params).await,
            "screenshot" => self.handle_screenshot(&params).await,
            "wait" => self.handle_wait(&params).await,
            "console" => self.handle_console(&params).await,
            "query_ax" => self.handle_query_ax(&params).await,
            "query_css" => self.handle_query_css(&params).await,
            "element_text" => self.handle_element_text(&params).await,
            "act" => self.handle_act(&params).await,
            "eval" => self.handle_eval(&params).await,
            other => Err(HostError::failed(format!("unknown host method \"{other}\""))),
        }
    }
}

impl BrowserReplHost {
    async fn begin_action(&self) -> Result<tokio::sync::MutexGuard<'_, Option<bool>>, HostError> {
        let mut action = self.action.lock().await;
        if self.deadline.is_some_and(|deadline| tokio::time::Instant::now() >= deadline) {
            return Err(HostError::failed(crate::task::RESERVED));
        }
        if *action == Some(false) {
            return Err(HostError::failed("Previous action outcome unknown. Stop and verify before retrying."));
        }
        if action.is_none() {
            Checkpoint::begin(&self.ctx.output_dir, "browser script").map_err(|e| HostError::failed(e.to_string()))?;
        }
        *action = Some(false);
        Ok(action)
    }

    async fn handle_navigate(&self, params: &Value, new_tab: bool) -> Result<Value, HostError> {
        let raw_url = params["url"].as_str().unwrap_or("").trim();
        if raw_url.is_empty() {
            return Err(HostError::failed("url must not be empty"));
        }
        let url = Url::parse(raw_url).map_err(|e| HostError::failed(format!("invalid url \"{raw_url}\": {e}")))?;
        let asked = self.parse_which(params["browser"].as_str())?;
        let tab = if new_tab { None } else { params["tab"].as_str() };
        let which = pick_new(&self.ctx, asked, tab).map_err(Self::map_tool_err)?;
        self.check(vec![Authority::Navigate {
            url: url.to_string(),
            own: which.own(),
        }])
        .await?;
        let private_ok = matches!(classify_url(&url).await, AddressClass::Private);
        let (session, _) = start(&self.ctx, which).await.map_err(Self::map_tool_err)?;
        let target_tab = if new_tab {
            let opened = session.open_tab().await.map_err(Self::map_browser_err)?;
            Some(opened.id.clone())
        } else {
            tab.map(str::to_string)
        };
        let report = her_browser::session::brief(session.navigate(target_tab.as_deref(), &url, private_ok))
            .await
            .map_err(Self::map_browser_err)?;
        self.steps.lock().push(report.observation.clone());
        Ok(json!({
            "status": report.observation,
            "tab": report.tab,
            "url": report.url,
            "title": report.title,
        }))
    }

    async fn handle_tabs_list(&self) -> Result<Value, HostError> {
        let mut out = Vec::new();
        for which in [Which::Builtin, Which::Yours] {
            if which == Which::Yours && self.handle.is_chrome_takeover_active() {
                continue;
            }
            if let Some(session) = session_of(&self.ctx, which)
                && !session.is_dead()
            {
                let cur = session.current_tab_id();
                for tab in session.tabs() {
                    let st = tab.state.lock();
                    out.push(json!({
                        "id": tab.id,
                        "url": st.url,
                        "title": st.title,
                        "current": cur.as_deref() == Some(tab.id.as_str()),
                        "browser": if which == Which::Yours { "yours" } else { "builtin" },
                    }));
                }
            }
        }
        Ok(Value::Array(out))
    }

    async fn handle_tabs_select(&self, params: &Value) -> Result<Value, HostError> {
        let id = params["tab"].as_str().ok_or_else(|| HostError::failed("tab id is required"))?;
        let which = pick(&self.ctx, None, Some(id)).map_err(Self::map_tool_err)?;
        let session = in_use(&self.ctx, which).await.map_err(Self::map_tool_err)?;
        let tab = session.select_tab(id).map_err(Self::map_browser_err)?;
        let st = tab.state.lock();
        Ok(json!({ "tab": tab.id, "url": st.url, "title": st.title }))
    }

    async fn handle_tabs_close(&self, params: &Value) -> Result<Value, HostError> {
        let id = params["tab"].as_str().ok_or_else(|| HostError::failed("tab id is required"))?;
        let which = pick(&self.ctx, None, Some(id)).map_err(Self::map_tool_err)?;
        let session = in_use(&self.ctx, which).await.map_err(Self::map_tool_err)?;
        session.close_tab(id).await.map_err(Self::map_browser_err)?;
        Ok(json!({ "closed": id }))
    }

    async fn handle_snapshot(&self, params: &Value) -> Result<Value, HostError> {
        let tab = params["tab"].as_str();
        let root = params["root"].as_str();
        let frame = params["frame"].as_str();
        let which = pick(&self.ctx, None, root.or(frame).or(tab)).map_err(Self::map_tool_err)?;
        let session = in_use(&self.ctx, which).await.map_err(Self::map_tool_err)?;
        let page = session.page(tab).map_err(Self::map_browser_err)?;
        self.check(vec![Authority::Observe {
            origin: page.origin.clone(),
        }])
        .await?;
        let mode = match params["mode"].as_str() {
            Some("text") => SnapshotMode::Text,
            _ => SnapshotMode::Tree,
        };
        let report = session
            .snapshot(&SnapshotRequest {
                tab: tab.map(str::to_string),
                mode,
                query: params["query"].as_str().map(str::to_string),
                root: root.map(str::to_string),
                frame: frame.map(str::to_string),
            })
            .await
            .map_err(Self::map_browser_err)?;
        self.steps.lock().push(report.observation.clone());
        Ok(json!({
            "status": report.observation,
            "tab": report.tab,
            "url": report.url,
            "title": report.title,
            "text": report.text,
        }))
    }

    async fn handle_screenshot(&self, params: &Value) -> Result<Value, HostError> {
        let tab = params["tab"].as_str();
        let full_page = params["full_page"].as_bool().unwrap_or(false);
        let which = pick(&self.ctx, None, tab).map_err(Self::map_tool_err)?;
        let session = in_use(&self.ctx, which).await.map_err(Self::map_tool_err)?;
        let page = session.page(tab).map_err(Self::map_browser_err)?;
        self.check(vec![Authority::Observe {
            origin: page.origin.clone(),
        }])
        .await?;
        if params["visual_sample"] == true {
            return session.visual_sample(&page).await.map_err(Self::map_browser_err);
        }
        let (bytes, mime, report) = session
            .screenshot(Some(&page.tab), full_page, None)
            .await
            .map_err(Self::map_browser_err)?;
        let base64 = base64::engine::general_purpose::STANDARD.encode(bytes);
        Ok(json!({
            "tab": report.tab,
            "base64": base64,
            "mime": mime,
        }))
    }

    async fn handle_wait(&self, params: &Value) -> Result<Value, HostError> {
        let tab = params["tab"].as_str();
        let which = pick(&self.ctx, None, tab).map_err(Self::map_tool_err)?;
        let session = in_use(&self.ctx, which).await.map_err(Self::map_tool_err)?;
        let page = session.page(tab).map_err(Self::map_browser_err)?;
        self.check(vec![Authority::Observe {
            origin: page.origin.clone(),
        }])
        .await?;
        let timeout = Duration::from_secs_f64(params["seconds"].as_f64().unwrap_or(10.0).clamp(0.1, 60.0));
        let condition = if let Some(text) = params["text"].as_str() {
            WaitFor::Text(text.to_string())
        } else if let Some(gone) = params["gone"].as_str() {
            WaitFor::TextGone(gone.to_string())
        } else if params["network_idle"].as_bool().unwrap_or(false) {
            WaitFor::NetworkIdle
        } else {
            WaitFor::Time
        };
        let report = session
            .wait(tab, &condition, timeout)
            .await
            .map_err(Self::map_browser_err)?;
        self.steps.lock().push(report.observation.clone());
        Ok(json!({ "tab": report.tab, "url": report.url, "title": report.title, "status": report.observation }))
    }

    async fn handle_console(&self, params: &Value) -> Result<Value, HostError> {
        let tab = params["tab"].as_str();
        let clear = params["clear"].as_bool().unwrap_or(false);
        let which = pick(&self.ctx, None, tab).map_err(Self::map_tool_err)?;
        let session = in_use(&self.ctx, which).await.map_err(Self::map_tool_err)?;
        let page = session.page(tab).map_err(Self::map_browser_err)?;
        self.check(vec![Authority::Observe {
            origin: page.origin.clone(),
        }])
        .await?;
        let report = session.console(tab, None, clear).map_err(Self::map_browser_err)?;
        Ok(json!({ "tab": report.tab, "text": report.text }))
    }

    async fn handle_query_ax(&self, params: &Value) -> Result<Value, HostError> {
        let tab = params["tab"].as_str();
        let frame = params["frame"].as_str();
        let root_ref = params["root_ref"].as_str();
        let which = pick(&self.ctx, None, root_ref.or(frame).or(tab)).map_err(Self::map_tool_err)?;
        let session = in_use(&self.ctx, which).await.map_err(Self::map_tool_err)?;
        let page = session.page(tab).map_err(Self::map_browser_err)?;
        self.check(vec![Authority::Observe {
            origin: page.origin.clone(),
        }])
        .await?;
        let filter = AxFilter {
            role: params["role"].as_str().map(str::to_string),
            name: params["name"].as_str().map(str::to_string),
            text: params["text"].as_str().map(str::to_string),
            exact: params["exact"].as_bool().unwrap_or(false),
            root_ref: root_ref.map(str::to_string),
        };
        let list = session
            .query_ax(tab, frame, &filter)
            .await
            .map_err(Self::map_browser_err)?;
        Ok(Value::Array(
            list.into_iter()
                .map(|e| {
                    json!({
                        "ref": e.reference,
                        "role": e.role,
                        "name": e.name,
                        "value": e.value,
                        "text": e.text,
                        "label": e.label,
                        "visible": e.visible,
                    })
                })
                .collect(),
        ))
    }

    async fn handle_query_css(&self, params: &Value) -> Result<Value, HostError> {
        let tab = params["tab"].as_str();
        let frame = params["frame"].as_str();
        let root_ref = params["root_ref"].as_str();
        let selector = params["selector"].as_str().unwrap_or("");
        let which = pick(&self.ctx, None, root_ref.or(frame).or(tab)).map_err(Self::map_tool_err)?;
        let session = in_use(&self.ctx, which).await.map_err(Self::map_tool_err)?;
        let page = session.page(tab).map_err(Self::map_browser_err)?;
        self.check(vec![Authority::Observe {
            origin: page.origin.clone(),
        }])
        .await?;
        let list = session
            .query_css(tab, frame, root_ref, selector)
            .await
            .map_err(Self::map_browser_err)?;
        Ok(Value::Array(
            list.into_iter()
                .map(|e| {
                    json!({
                        "ref": e.reference,
                        "role": e.role,
                        "name": e.name,
                        "value": e.value,
                        "text": e.text,
                        "label": e.label,
                        "visible": e.visible,
                    })
                })
                .collect(),
        ))
    }

    async fn handle_element_text(&self, params: &Value) -> Result<Value, HostError> {
        let reference = params["ref"].as_str().ok_or_else(|| HostError::failed("ref is required"))?;
        let which = pick(&self.ctx, None, Some(reference)).map_err(Self::map_tool_err)?;
        let session = in_use(&self.ctx, which).await.map_err(Self::map_tool_err)?;
        let el = session.element(reference).await.map_err(Self::map_browser_err)?;
        self.check(vec![Authority::Observe {
            origin: el.page.origin.clone(),
        }])
        .await?;
        let text = session.element_text(&el).await.map_err(Self::map_browser_err)?;
        Ok(Value::String(text))
    }

    async fn handle_act(&self, params: &Value) -> Result<Value, HostError> {
        let reference = params["ref"].as_str();
        let tab = params["tab"].as_str();
        let which = pick(&self.ctx, None, reference.or(tab)).map_err(Self::map_tool_err)?;
        let session = in_use(&self.ctx, which).await.map_err(Self::map_tool_err)?;
        let action_name = params["action"].as_str().unwrap_or("");
        let action = match action_name {
            "click" => Action::Click,
            "double_click" => Action::DoubleClick,
            "hover" => Action::Hover,
            "fill" => Action::Fill(params["text"].as_str().unwrap_or("").to_string()),
            "type" => Action::Type(params["text"].as_str().unwrap_or("").to_string()),
            "press" => Action::Press(params["keys"].as_str().unwrap_or("").to_string()),
            "select" => {
                let vals = params["values"]
                    .as_array()
                    .map(|arr| arr.iter().filter_map(Value::as_str).map(str::to_string).collect())
                    .unwrap_or_default();
                Action::Select(vals)
            }
            "check" => Action::Check(true),
            "uncheck" => Action::Check(false),
            "scroll" => Action::Scroll {
                dx: params["dx"].as_f64().unwrap_or(0.0),
                dy: params["dy"].as_f64().unwrap_or(0.0),
            },
            "upload" => {
                let paths: Vec<PathBuf> = params["paths"]
                    .as_array()
                    .map(|arr| arr.iter().filter_map(Value::as_str).map(PathBuf::from).collect())
                    .unwrap_or_default();
                Action::Upload(paths)
            }
            other => return Err(HostError::failed(format!("unknown action \"{other}\""))),
        };
        let settle = match params["settle"].as_str() {
            Some("none") => SettleMode::None,
            Some("fast") => SettleMode::Fast,
            _ => SettleMode::Full,
        };
        let (place, target_page) = if let Some(r) = reference {
            let el = session.element(r).await.map_err(Self::map_browser_err)?;
            let page = el.page.clone();
            (Place::Element(el), page)
        } else {
            let page = session.page(tab).map_err(Self::map_browser_err)?;
            (Place::Page(page.clone()), page)
        };
        let authority = match &action {
            Action::Upload(paths) => Authority::Upload {
                target: page_target(&target_page),
                origin: target_page.origin.clone(),
                paths: paths.clone(),
                own: which.own(),
            },
            _ => Authority::Act {
                target: page_target(&target_page),
                origin: target_page.origin.clone(),
                action: action.verb().to_string(),
                own: which.own(),
            },
        };
        let observe = params["observe"] == true;
        let mut permissions = vec![authority];
        if observe {
            permissions.push(Authority::Observe { origin: target_page.origin.clone() });
        }
        self.check(permissions).await?;
        let mut dispatched = self.begin_action().await?;
        let run = session.act_with_settle(&action, &place, &self.ctx.cancel, settle);
        let report = if observe { run.await } else { her_browser::session::brief(run).await }
            .map_err(Self::map_browser_err)?;
        self.steps.lock().push(report.observation.clone());
        *dispatched = Some(report.observation.write != Some("unknown"));
        let mut result = json!({
            "ok": *dispatched == Some(true),
            "status": report.observation,
            "tab": report.tab,
            "url": report.url,
            "title": report.title,
            "ref": reference,
        });
        if observe {
            result["observation"] = Value::String(report.text);
        }
        Ok(result)
    }

    async fn handle_eval(&self, params: &Value) -> Result<Value, HostError> {
        let expr = params["expression"].as_str().unwrap_or("").trim();
        if expr.is_empty() {
            return Err(HostError::failed("expression must not be empty"));
        }
        let tab = params["tab"].as_str();
        let which = pick(&self.ctx, None, tab).map_err(Self::map_tool_err)?;
        let session = ensure(&self.ctx, which).await.map_err(Self::map_tool_err)?;
        let page = session.page(tab).map_err(Self::map_browser_err)?;
        self.check(vec![Authority::Script {
            target: page_target(&page),
            origin: page.origin.clone(),
            own: which.own(),
        }])
        .await?;
        let session = in_use(&self.ctx, which).await.map_err(Self::map_tool_err)?;
        let mut dispatched = self.begin_action().await?;
        let report = her_browser::session::brief(session.eval(&page, expr))
            .await
            .map_err(Self::map_browser_err)?;
        *dispatched = Some(report.observation.write != Some("unknown"));
        self.steps.lock().push(report.observation.clone());
        Ok(json!({
            "tab": report.tab,
            "url": report.url,
            "text": report.text,
        }))
    }
}
