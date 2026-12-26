//! One her session's use of a browser (browser-design §6.1): a lease on the shared browser,
//! the tabs it owns, its refs, and the operations of the tools. Every operation that acts
//! checks first that the page is the one the call was approved for (§7.4).

use async_trait::async_trait;
use base64::Engine;
use parking_lot::Mutex;
use serde_json::Value;
use serde_json::json;
use std::collections::HashMap;
use std::collections::HashSet;
use std::net::IpAddr;
use std::path::PathBuf;
use std::sync::Arc;
use std::time::Duration;
use std::time::Instant;
use tokio_util::sync::CancellationToken;
use url::Url;

use crate::BrowserError;
use crate::cdp::CdpError;
use crate::input;
use crate::policy::origin_of;
use crate::pool::Browser;
use crate::router::Frame;
use crate::router::NavigationGuard;
use crate::router::OwnerId;
use crate::router::Tab;
use crate::router::TabNumbers;
use crate::router::str_of;
use crate::snapshot;
use crate::snapshot::Item;

/// Lines of diff in an action's result (D-188).
const DIFF_LINES: usize = 60;
/// Characters of a new page's snapshot in a result: about 4k tokens (D-188).
const NEW_PAGE_CHARS: usize = 16_000;
/// Characters of a snapshot before it is cut (§5.2).
const SNAPSHOT_CHARS: usize = 60_000;
/// Iframes expanded inside one another, at most.
const FRAME_DEPTH: usize = 3;
/// How long the network must stay quiet for `browser_wait` to call it idle.
const NETWORK_QUIET: Duration = Duration::from_millis(500);

tokio::task_local! {
    static BRIEF: bool;
}

/// Runs `f` with brief results: calls that change the page say what they did and where the
/// page is, without its snapshot or changes. For the steps of a batch before its last, whose
/// last step then reports every change since the batch began (§5.3).
pub async fn brief<F: std::future::Future>(f: F) -> F::Output {
    BRIEF.scope(true, f).await
}

fn is_brief() -> bool {
    BRIEF.try_with(|brief| *brief).unwrap_or(false)
}

pub struct SessionOptions {
    pub guard: Arc<dyn NavigationGuard>,
    /// Where this session's downloads go.
    pub downloads: PathBuf,
    pub navigation_timeout: Duration,
    pub action_timeout: Duration,
    /// The her session whose window shows the tabs, for an embedded browser (§8.3.4).
    pub label: Option<String>,
    /// Put before each tab's number and each ref, so that the tabs and refs of two browsers in
    /// one her session differ (connectors-entry-design §9.2): "" for the built-in browser.
    pub prefix: &'static str,
    /// How the session numbered the tabs it had before, if it had any.
    pub numbers: TabNumbers,
    /// Said in the first result, in place of what the browser says.
    pub note: Option<String>,
}

/// A page as approved: the tab, the frame, its document and origin. Execution runs only if
/// all four still hold (§7.4).
#[derive(Clone, Debug, PartialEq, Eq)]
pub struct PageTarget {
    pub tab: String,
    pub frame: String,
    pub loader: String,
    pub origin: String,
}

/// An element a ref names, on its page.
#[derive(Clone, Debug, PartialEq, Eq)]
pub struct ElementTarget {
    pub page: PageTarget,
    pub backend: i64,
    /// `button "Continue"`, for summaries.
    pub label: String,
}

#[derive(Clone, Copy, Debug, Default, PartialEq, Eq)]
pub enum SettleMode {
    #[default]
    Full,
    Fast,
    None,
}

#[derive(Clone, Debug, Default)]
pub struct AxFilter {
    pub role: Option<String>,
    pub name: Option<String>,
    pub text: Option<String>,
    pub exact: bool,
    pub root_ref: Option<String>,
}

#[derive(Clone, Debug)]
pub struct LocatedElement {
    pub reference: String,
    pub visible: bool,
    pub page: PageTarget,
    pub backend: i64,
    pub role: String,
    pub name: String,
    pub value: Option<String>,
    pub text: String,
    pub label: String,
}

#[derive(Clone, Debug)]
pub struct TabSummary {
    pub tab: String,
    pub url: String,
    pub title: String,
    pub new_errors: usize,
    pub notes: Vec<String>,
}

#[derive(Clone, Debug, PartialEq)]
pub enum Action {
    Click,
    DoubleClick,
    Hover,
    Fill(String),
    Type(String),
    Press(String),
    Select(Vec<String>),
    Check(bool),
    Scroll { dx: f64, dy: f64 },
    Upload(Vec<PathBuf>),
}

/// Set before sending the first input, even if Chrome never acknowledges it.
#[derive(Default)]
struct Dispatch<'a> {
    confirmation: Option<&'a str>,
    sent: bool,
}

impl Action {
    pub fn verb(&self) -> &'static str {
        match self {
            Action::Click => "click",
            Action::DoubleClick => "double-click",
            Action::Hover => "hover",
            Action::Fill(_) => "fill",
            Action::Type(_) => "type into",
            Action::Press(_) => "press a key on",
            Action::Select(_) => "select in",
            Action::Check(true) => "check",
            Action::Check(false) => "uncheck",
            Action::Scroll { .. } => "scroll",
            Action::Upload(_) => "upload files to",
        }
    }
}

/// Where an action happens.
#[derive(Clone, Debug, PartialEq)]
pub enum Place {
    Element(ElementTarget),
    /// Viewport coordinates, in CSS pixels, of the tab's page.
    Point { page: PageTarget, x: f64, y: f64 },
    /// The page itself: keys to the focused element, scrolling the viewport.
    Page(PageTarget),
}

impl Place {
    pub fn page(&self) -> &PageTarget {
        match self {
            Place::Element(element) => &element.page,
            Place::Point { page, .. } | Place::Page(page) => page,
        }
    }
}

#[derive(Clone, Debug, Default, PartialEq, Eq)]
pub enum SnapshotMode {
    #[default]
    Tree,
    Text,
}

#[derive(Clone, Debug, Default)]
pub struct SnapshotRequest {
    pub tab: Option<String>,
    pub mode: SnapshotMode,
    pub query: Option<String>,
    /// Only this element's subtree.
    pub root: Option<String>,
    /// An iframe's ref: snapshot its content.
    pub frame: Option<String>,
}

/// What a call reports: the page it ended on and the text for the model.
#[derive(Clone, Debug)]
pub struct Report {
    pub observation: Observation,
    pub write_observed: bool,
    pub text: String,
    pub url: String,
    pub title: String,
    pub tab: String,
}

/// The document a snapshot was of, and its lines.
type LastSnapshot = (String, Arc<Vec<String>>);

struct RefEntry {
    tab: String,
    frame: String,
    loader: String,
    backend: i64,
    label: String,
}

#[derive(Default)]
struct Refs {
    by_ref: HashMap<String, RefEntry>,
    by_node: HashMap<(String, String, String, i64), String>,
    next: u64,
}

/// Safe to include in tool details. Timings are durations in milliseconds,
/// not timestamps. "loaded" never asserts that a business condition holds.
#[derive(Clone, Debug, Default, serde::Serialize)]
pub struct Observation {
    pub readiness: &'static str,
    pub write: Option<&'static str>,
    pub navigation_ms: Option<u64>,
    pub first_content_ms: Option<u64>,
    pub verification_ms: Option<u64>,
}

/// The guard, plus the origin the model was just allowed to open: an approval for one
/// navigation covers that load, even where a page-made one would be refused. It covers a
/// private address only when the approval was for one; a name that turns private when it
/// loads is still stopped (DNS rebinding).
struct SessionGuard {
    inner: Arc<dyn NavigationGuard>,
    /// Origin → whether the approval covers a private address.
    approved: Mutex<HashMap<String, bool>>,
}

#[async_trait]
impl NavigationGuard for SessionGuard {
    async fn check_request(&self, url: &Url) -> Result<(), String> {
        if self.approved.lock().contains_key(&origin_of(url)) {
            return Ok(());
        }
        self.inner.check_request(url).await
    }

    fn check_address(&self, url: &Url, ip: IpAddr) -> Result<(), String> {
        let private_ok = self.approved.lock().get(&origin_of(url)).copied().unwrap_or(false);
        if private_ok && crate::policy::classify_ip(ip) == crate::policy::AddressClass::Private {
            return Ok(());
        }
        self.inner.check_address(url, ip)
    }
}

/// Verified login field inspected directly from the page DOM for a `site_login` card.
#[derive(Clone, Debug, PartialEq, Eq)]
pub enum LoginFieldKind {
    Email,
    Username,
    Password,
    OneTimeCode,
}

#[derive(Clone, Debug, PartialEq, Eq)]
pub struct InspectedLoginField {
    pub backend: i64,
    pub tag: String,
    pub input_type: String,
    pub label: String,
    pub kind: LoginFieldKind,
    pub secret: bool,
}

#[derive(Clone, Debug, PartialEq, Eq)]
pub struct SiteLoginInspection {
    pub tab: String,
    pub target_id: String,
    pub frame: String,
    pub loader: String,
    pub origin: String,
    pub url: String,
    pub host: String,
    pub title: Option<String>,
    pub fields: Vec<InspectedLoginField>,
}

/// Verified top-level target inspected from a local Chrome extension tab for isolated user takeover.
#[derive(Clone, Debug, PartialEq, Eq)]
pub struct ChromeTakeoverInspection {
    pub tab: String,
    pub target_id: String,
    pub frame: String,
    pub loader: String,
    pub origin: String,
    pub host: String,
    pub url: String,
    pub title: Option<String>,
}

/// Live validity of a bound `site_login` target while its card waits for the owner.
#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub enum LoginTargetStatus {
    Valid,
    Changed,
    Disconnected,
}

/// Outcome of filling (and optionally submitting) a bound `site_login` form.
#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub enum SiteLoginFillOutcome {
    /// Fields were filled, the form was submitted, and the page moved past the filled secret
    /// inputs (document navigation, SPA route change, or secret inputs removed/cleared).
    /// Observation is safely unlocked.
    SubmittedAndAdvanced,
    /// Fields were filled (and submit attempted if requested), but the filled secret inputs
    /// remain on the same page. Observation stays blocked until the page moves on.
    FilledStayedOnPage,
}

/// Active sensitive sign-in guard on a tab (pending card or filled fields).
struct SensitiveTab {
    frame: String,
    main_loader: String,
    origin: String,
    url: String,
    backends: HashSet<i64>,
    secret_backends: HashSet<i64>,
    pending_cards: HashSet<String>,
    filled: bool,
    discard_logs: bool,
}

/// Input event forwarded from a remote Live View client (Desktop or iOS) into a headless tab.
#[derive(Clone, Debug, PartialEq)]
pub enum LiveInput {
    MouseDown { x: f64, y: f64, button: String, click_count: i64 },
    MouseUp { x: f64, y: f64, button: String, click_count: i64 },
    MouseMove { x: f64, y: f64 },
    Wheel { x: f64, y: f64, delta_x: f64, delta_y: f64 },
    KeyDown { key: String, code: Option<String>, text: Option<String>, modifiers: i64 },
    KeyUp { key: String, code: Option<String>, modifiers: i64 },
    InsertText { text: String },
}

/// Authority for one stream only. A reconnect to the same tab gets a different channel.
#[derive(Clone)]
pub struct LiveLease {
    tab: String,
    stream: tokio::sync::mpsc::WeakSender<crate::router::ScreencastFrame>,
}

impl LiveLease {
    pub fn tab(&self) -> &str {
        &self.tab
    }
}

pub struct BrowserSession {
    browser: Arc<Browser>,
    owner: OwnerId,
    guard: Arc<SessionGuard>,
    options: SessionOptions,
    current: Mutex<Option<String>>,
    refs: Mutex<Refs>,
    /// The last snapshot of each (tab, frame), with its document, for diffs.
    last: Mutex<HashMap<(String, String), LastSnapshot>>,
    /// Isolated worlds by (frame, document).
    worlds: Mutex<HashMap<(String, String), i64>>,
    /// Said once, in the first result.
    pending_note: Mutex<Option<String>>,
    /// Sensitive documents by tab and loader, including filled documents in browser history.
    sensitive: Mutex<HashMap<String, HashMap<String, SensitiveTab>>>,
    /// Filled tabs adopted on reconnect before their `main_frame` was seeded (`tab.id -> origin`);
    /// fail-closed until `main_frame` arrives and promotes to `sensitive` or proves a new origin.
    filled_unseeded: Mutex<HashMap<String, String>>,
    /// Keeps a sub-agent's browser tabs alive across `settle()` when a `site_login` fill succeeded
    /// and cleared `sensitive` *before* the sub-agent finished its turn after messaging `main`.
    keep_after_fill: std::sync::atomic::AtomicBool,
}

impl BrowserSession {
    pub fn new(browser: Arc<Browser>, options: SessionOptions) -> Self {
        let guard = Arc::new(SessionGuard {
            inner: options.guard.clone(),
            approved: Mutex::new(HashMap::new()),
        });
        let owner = browser
            .router
            .add_owner(guard.clone(), options.downloads.clone(), options.label.clone(), options.prefix, &options.numbers);
        let pending_note = Mutex::new(options.note.clone().or_else(|| browser.note.clone()));
        let refs = Refs {
            next: options.numbers.next_ref,
            ..Refs::default()
        };
        Self {
            browser,
            owner,
            guard,
            options,
            current: Mutex::new(None),
            refs: Mutex::new(refs),
            last: Mutex::new(HashMap::new()),
            worlds: Mutex::new(HashMap::new()),
            pending_note,
            sensitive: Mutex::new(HashMap::new()),
            filled_unseeded: Mutex::new(HashMap::new()),
            keep_after_fill: std::sync::atomic::AtomicBool::new(false),
        }
    }

    /// Preserve the real pages (including form state and history) handed over by the UI.
    pub async fn adopt_pending(&self) -> Result<(), BrowserError> {
        for tab in self.browser.router.adopt_pending(self.owner).await? {
            self.wait_for(&tab, Duration::from_secs(5), |state| {
                state.main_frame.is_some()
            })
            .await;
            *self.current.lock() = Some(tab.id.clone());
        }
        // The tab that was current, when the session finds its tabs again.
        if let Some(current) = &self.options.numbers.current
            && self.tabs().iter().any(|t| &t.id == current)
        {
            *self.current.lock() = Some(current.clone());
        }
        Ok(())
    }

    pub fn is_dead(&self) -> bool {
        self.browser.is_dead()
    }

    /// Probes whether the underlying browser connection still responds; closes it on timeout.
    pub async fn check_alive(&self) -> bool {
        self.browser.check_alive(Duration::from_secs(2)).await
    }

    /// Ensures the tab is active in its window before input or screenshot commands that stall or
    /// drop events on inactive/minimized tabs.
    async fn activate(&self, tab: &Tab) {
        let _ = self
            .conn()
            .send_with_timeout(
                None,
                "Target.activateTarget",
                json!({ "targetId": tab.target_id }),
                Duration::from_secs(3),
            )
            .await;
    }

    /// The tabs are the user's and stay when the session lets them go.
    pub fn keeps_tabs(&self) -> bool {
        self.browser.router.keeps_tabs()
    }

    pub fn browser_kind(&self) -> crate::pool::BrowserKind {
        self.browser.kind()
    }

    /// True while any open tab in this session has a pending or filled-unsubmitted `site_login`
    /// document whose observation must remain blocked.
    pub fn has_active_sensitive(&self) -> bool {
        self.tabs().iter().any(|tab| self.sensitive_active(tab).is_some())
    }

    /// True if a settling sub-agent should retain its browser tabs — either because a `site_login`
    /// card/guard is still active, or because a `site_login` fill just succeeded before the
    /// sub-agent finished settling and needs its post-login tab intact on resume.
    pub fn keep_across_settle(&self) -> bool {
        self.has_active_sensitive()
            || self.keep_after_fill.swap(false, std::sync::atomic::Ordering::SeqCst)
    }

    /// True while the open tab matching `target_id` still has an active `site_login` sensitive guard.
    pub fn has_active_sensitive_target(&self, target_id: &str) -> bool {
        self.tabs()
            .iter()
            .find(|tab| tab.target_id == target_id)
            .is_some_and(|tab| self.sensitive_active(tab).is_some())
    }

    /// True while the open tab matching `target_id` has a filled-unsubmitted `site_login` guard.
    pub fn has_filled_target(&self, target_id: &str) -> bool {
        let Some(tab) = self.tabs().into_iter().find(|t| t.target_id == target_id) else {
            return false;
        };
        if self.sensitive_active(&tab).is_none() {
            return false;
        }
        if self.filled_unseeded.lock().contains_key(&tab.id) {
            return true;
        }
        let sensitive = self.sensitive.lock();
        sensitive
            .get(&tab.id)
            .is_some_and(|docs| docs.values().any(|entry| entry.filled))
    }

    /// Re-installs a filled-document observation guard (for example if an extension session
    /// reconnects while a previously filled login page is still loaded).
    pub fn mark_filled_document(&self, tab: &str, frame: &str, loader: &str, origin: &str, url: &str) {
        self.filled_unseeded.lock().remove(tab);
        let main_loader = self
            .tab(tab)
            .ok()
            .and_then(|t| t.state.lock().main().map(|m| m.loader.clone()))
            .unwrap_or_default();
        let mut sensitive = self.sensitive.lock();
        let entry = sensitive
            .entry(tab.to_string())
            .or_default()
            .entry(loader.to_string())
            .or_insert_with(|| SensitiveTab {
                frame: frame.to_string(),
                main_loader: main_loader.clone(),
                origin: origin.to_string(),
                url: url.to_string(),
                backends: HashSet::new(),
                secret_backends: HashSet::new(),
                pending_cards: HashSet::new(),
                filled: true,
                discard_logs: true,
            });
        entry.main_loader = main_loader;
        entry.filled = true;
        entry.discard_logs = true;
    }

    /// Installs a fail-closed tab-level filled guard when a reconnect adopts a filled tab before
    /// its `main_frame` has been seeded; promotes to a document guard once `main_frame` arrives
    /// on the same origin, or clears once a different origin loads or the tab closes.
    pub fn mark_filled_unseeded(&self, tab: &str, origin: &str) {
        self.filled_unseeded
            .lock()
            .insert(tab.to_string(), origin.to_string());
    }

    pub fn tab_handle(&self, id: &str) -> Option<Arc<Tab>> {
        self.tabs().into_iter().find(|t| t.id == id)
    }

    /// Checks whether a bound `site_login` tab still points to the exact verified document
    /// (top-level page or a verified same-site HTTPS / same-origin login iframe).
    pub fn check_login_target(
        &self,
        tab: &Tab,
        frame_id: &str,
        loader: &str,
        origin: &str,
        expected_url: &str,
    ) -> LoginTargetStatus {
        if self.is_dead() || tab.connection_dropped() {
            return LoginTargetStatus::Disconnected;
        }
        let state = tab.state.lock();
        if state.closed.is_some() {
            return LoginTargetStatus::Disconnected;
        }
        let Some((_, _, frame)) = verify_login_frame_chain_in_state(&state, frame_id) else {
            return LoginTargetStatus::Changed;
        };
        if frame.loader != loader
            || url_origin(&frame.url) != origin
            || frame.url != expected_url
            || !is_allowed_login_url(&frame.url)
        {
            return LoginTargetStatus::Changed;
        }
        LoginTargetStatus::Valid
    }

    /// How this session numbered its tabs and refs, for a later session to go on from.
    pub fn numbers(&self) -> TabNumbers {
        let (tabs, next_tab) = self.browser.router.numbers(self.owner);
        TabNumbers {
            tabs,
            next_tab,
            next_ref: self.refs.lock().next,
            current: self.current.lock().clone(),
        }
    }

    fn conn(&self) -> &crate::cdp::Conn {
        &self.browser.conn
    }

    /// The open tabs, in order.
    pub fn tabs(&self) -> Vec<Arc<Tab>> {
        self.browser
            .router
            .tabs(self.owner)
            .into_iter()
            .filter(|t| !t.is_closed())
            .collect()
    }

    fn tab(&self, id: &str) -> Result<Arc<Tab>, BrowserError> {
        let tabs = self.browser.router.tabs(self.owner);
        let tab = tabs
            .into_iter()
            .find(|t| t.id == id)
            .ok_or_else(|| BrowserError::StaleRef(format!("There is no tab {id}. List tabs with browser_tabs.")))?;
        if let Some(why) = tab.state.lock().closed.clone() {
            return Err(BrowserError::StaleRef(format!("Tab {id} is gone: {why}.")));
        }
        Ok(tab)
    }

    /// The tab a call means: the one named, else the current one.
    pub fn resolve_tab(&self, id: Option<&str>) -> Result<Arc<Tab>, BrowserError> {
        if let Some(id) = id {
            return self.tab(id);
        }
        let current = self.current.lock().clone();
        if let Some(current) = current
            && let Ok(tab) = self.tab(&current)
        {
            return Ok(tab);
        }
        // The current tab closed: the last open one takes over.
        let tab = self.tabs().pop().ok_or_else(|| {
            BrowserError::StaleRef("No page is open. Open one with browser_navigate.".into())
        })?;
        *self.current.lock() = Some(tab.id.clone());
        Ok(tab)
    }

    pub fn current_tab_id(&self) -> Option<String> {
        self.resolve_tab(None).ok().map(|t| t.id.clone())
    }

    pub fn select_tab(&self, id: &str) -> Result<Arc<Tab>, BrowserError> {
        let tab = self.tab(id)?;
        *self.current.lock() = Some(tab.id.clone());
        self.browser
            .conn
            .post(None, "Target.activateTarget", json!({ "targetId": tab.target_id }));
        Ok(tab)
    }

    pub async fn open_tab(&self) -> Result<Arc<Tab>, BrowserError> {
        let tab = self.browser.router.create_tab(self.owner).await?;
        self.wait_for(&tab, Duration::from_secs(5), |state| state.main_frame.is_some())
            .await;
        *self.current.lock() = Some(tab.id.clone());
        Ok(tab)
    }

    fn require_agent_control(&self, tab: &Tab) -> Result<(), BrowserError> {
        if self.browser.router.is_live(&tab.session) {
            return Err(BrowserError::failed("The user controls this tab in Live View. Wait for them to finish."));
        }
        Ok(())
    }

    pub async fn close_tab(&self, id: &str) -> Result<(), BrowserError> {
        let tab = self.tab(id)?;
        let _busy = tab.busy.lock().await;
        self.require_agent_control(&tab)?;
        self.conn()
            .send(None, "Target.closeTarget", json!({ "targetId": tab.target_id }))
            .await?;
        self.wait_for(&tab, Duration::from_secs(3), |state| state.closed.is_some())
            .await;
        if self.current.lock().as_deref() == Some(id) {
            *self.current.lock() = None;
        }
        Ok(())
    }

    /// The page of a tab's main frame, as an approval would name it.
    pub fn page(&self, tab: Option<&str>) -> Result<PageTarget, BrowserError> {
        let tab = self.resolve_tab(tab)?;
        let state = tab.state.lock();
        let frame_id = state
            .main_frame
            .clone()
            .ok_or_else(|| BrowserError::failed("the tab has no page yet"))?;
        let frame = state.frames.get(&frame_id).ok_or_else(|| BrowserError::failed("the tab has no page yet"))?;
        Ok(target_of(&tab.id, &frame_id, frame))
    }

    /// The element a ref names, if it is still there (D-185).
    pub async fn element(&self, reference: &str) -> Result<ElementTarget, BrowserError> {
        let (tab_id, frame_id, loader, backend, label) = {
            let refs = self.refs.lock();
            let entry = refs.by_ref.get(reference).ok_or_else(|| {
                let given = reference
                    .strip_prefix(self.options.prefix)
                    .and_then(|r| r.strip_prefix('e'))
                    .and_then(|n| n.parse::<u64>().ok())
                    .is_some_and(|n| n >= 1 && n <= refs.next);
                BrowserError::StaleRef(if given {
                    format!(
                        "Ref {reference} is from before the page navigated or its tab closed. Take a new snapshot."
                    )
                } else {
                    format!(
                        "Unknown ref {reference}. Refs come from the latest browser_snapshot or action result; take a snapshot."
                    )
                })
            })?;
            (entry.tab.clone(), entry.frame.clone(), entry.loader.clone(), entry.backend, entry.label.clone())
        };
        let tab = self.tab(&tab_id)?;
        let frame = {
            let state = tab.state.lock();
            match state.frames.get(&frame_id) {
                Some(frame) if frame.loader == loader => frame.clone(),
                Some(_) => {
                    return Err(BrowserError::StaleRef(format!(
                        "Ref {reference} is from before the page navigated (now {}). Take a new snapshot.",
                        state.url
                    )));
                }
                None => {
                    return Err(BrowserError::StaleRef(format!(
                        "Ref {reference} was in a frame that is gone. Take a new snapshot."
                    )));
                }
            }
        };
        let resolved = self
            .conn()
            .send(Some(&frame.session), "DOM.describeNode", json!({ "backendNodeId": backend, "depth": 0 }))
            .await;
        if resolved.is_err() {
            return Err(BrowserError::StaleRef(format!(
                "The element of ref {reference} ({label}) is gone from the page. Take a new snapshot."
            )));
        }
        Ok(ElementTarget {
            page: target_of(&tab.id, &frame_id, &frame),
            backend,
            label,
        })
    }

    /// Mouse input and element quads use viewport CSS pixels. Hit testing uses the
    /// document origin of the CDP target, including its current scroll offset.
    async fn hit_test(&self, session: &str, x: f64, y: f64) -> Result<Value, BrowserError> {
        let metrics = self.conn().send(Some(session), "Page.getLayoutMetrics", json!({})).await?;
        self.hit_with_metrics(session, x, y, &metrics).await
    }

    async fn hit_with_metrics(&self, session: &str, x: f64, y: f64, metrics: &Value) -> Result<Value, BrowserError> {
        let viewport = metrics.get("cssVisualViewport").unwrap_or(&metrics["visualViewport"]);
        let x = x + viewport["pageX"].as_f64().unwrap_or_default();
        let y = y + viewport["pageY"].as_f64().unwrap_or_default();
        Ok(self.conn().send(Some(session), "DOM.getNodeForLocation", json!({
            "x": x.round() as i64, "y": y.round() as i64, "includeUserAgentShadowDOM": true
        })).await?)
    }

    /// The innermost frame at a point of a tab's viewport (D-182).
    pub async fn frame_at(&self, tab: Option<&str>, x: f64, y: f64) -> Result<PageTarget, BrowserError> {
        let tab = self.resolve_tab(tab)?;
        let hit = self.hit_test(&tab.session, x, y).await
            .map_err(|_| BrowserError::failed(format!("Nothing is at ({x}, {y}) on the page.")))?;
        let mut frame_id = str_of(&hit, "frameId").to_string();
        // An out-of-process iframe shows up as its owner element in the parent document.
        if let Some(backend) = hit.get("backendNodeId").and_then(Value::as_i64)
            && let Ok(node) = self
                .conn()
                .send(Some(&tab.session), "DOM.describeNode", json!({ "backendNodeId": backend }))
                .await
            && let Some(child) = node["node"].get("frameId").and_then(Value::as_str)
            && tab.state.lock().frames.contains_key(child)
        {
            frame_id = child.to_string();
        }
        let state = tab.state.lock();
        let frame = state
            .frames
            .get(&frame_id)
            .ok_or_else(|| BrowserError::failed("cannot tell which frame is at that point; nothing was sent"))?;
        Ok(target_of(&tab.id, &frame_id, frame))
    }

    /// Fails unless the page is still the approved one (§7.4).
    fn verify(&self, target: &PageTarget) -> Result<(Arc<Tab>, Frame), BrowserError> {
        let tab = self.tab(&target.tab).map_err(|_| BrowserError::PageChanged {
            now: "the tab is closed".into(),
        })?;
        let state = tab.state.lock();
        match state.frames.get(&target.frame) {
            Some(frame)
                if frame.loader == target.loader && url_origin(&frame.url) == target.origin =>
            {
                let frame = frame.clone();
                drop(state);
                Ok((tab, frame))
            }
            _ => Err(BrowserError::PageChanged { now: state.url.clone() }),
        }
    }

    /// Registers a pending `site_login` card on `tab`, blocking model observation until the card
    /// is cancelled/expired without filling or the page safely moves past the filled login form.
    #[allow(clippy::too_many_arguments, reason = "found before reasons were required; grouping the arguments is a separate change")]
    pub fn begin_sensitive_card(
        &self,
        card_id: &str,
        tab: &str,
        frame: &str,
        loader: &str,
        origin: &str,
        url: &str,
        backends: &[i64],
        secret_backends: &[i64],
    ) {
        self.keep_after_fill.store(false, std::sync::atomic::Ordering::SeqCst);
        let main_loader = self
            .tab(tab)
            .ok()
            .and_then(|t| t.state.lock().main().map(|m| m.loader.clone()))
            .unwrap_or_default();
        let mut sensitive = self.sensitive.lock();
        let entry = sensitive
            .entry(tab.to_string())
            .or_default()
            .entry(loader.to_string())
            .or_insert_with(|| SensitiveTab {
                frame: frame.to_string(),
                main_loader: main_loader.clone(),
                origin: origin.to_string(),
                url: url.to_string(),
                backends: HashSet::new(),
                secret_backends: HashSet::new(),
                pending_cards: HashSet::new(),
                filled: false,
                discard_logs: false,
            });
        entry.main_loader = main_loader;
        entry.url = url.to_string();
        entry.backends.extend(backends.iter().copied());
        entry.secret_backends.extend(secret_backends.iter().copied());
        entry.pending_cards.insert(card_id.to_string());
    }

    /// Releases a card that ended without filling.
    pub fn end_sensitive_card(&self, card_id: &str) {
        self.sensitive.lock().retain(|_, documents| {
            documents.retain(|_, entry| {
                entry.pending_cards.remove(card_id);
                entry.filled || !entry.pending_cards.is_empty()
            });
            !documents.is_empty()
        });
    }

    /// Re-checks an active filled sensitive guard in the live DOM (for example after form submit
    /// or `browser_wait {user}`): if the page moved to a different SPA route or none of the filled
    /// secret inputs remain connected/visible/non-empty in the document, clears the guard and
    /// discards logs from the sensitive step.
    pub async fn recheck_sensitive_cleared(&self, tab: Option<&str>) -> bool {
        let Ok(tab) = self.resolve_tab(tab) else {
            return true;
        };
        if self.sensitive_active(&tab).is_none() {
            return true;
        }
        let checks: Vec<(String, String, Frame, Vec<i64>, bool)> = {
            let sensitive = self.sensitive.lock();
            let state = tab.state.lock();
            sensitive
                .get(&tab.id)
                .map(|docs| {
                    docs.iter()
                        .filter_map(|(loader, entry)| {
                            if !entry.pending_cards.is_empty() || !entry.filled {
                                return None;
                            }
                            let frame = state.frames.get(&entry.frame)?.clone();
                            if &frame.loader != loader {
                                return None;
                            }
                            Some((
                                loader.clone(),
                                entry.frame.clone(),
                                frame,
                                entry.secret_backends.iter().copied().collect(),
                                !entry.secret_backends.is_empty(),
                            ))
                        })
                        .collect()
                })
                .unwrap_or_default()
        };
        if checks.is_empty() {
            return self.sensitive_active(&tab).is_none();
        }
        for (loader, frame_id, frame, secret_backends, had_secrets) in checks {
            let still_holding_secret = if !had_secrets {
                false
            } else {
                let mut present = false;
                for backend in &secret_backends {
                    let res = self
                        .call_on(&frame_id, &frame, *backend, SECRET_INPUT_PRESENT_SCRIPT, vec![])
                        .await;
                    if matches!(res, Ok(Value::Bool(true))) {
                        present = true;
                        break;
                    }
                }
                present
            };
            if !still_holding_secret {
                self.clear_sensitive_document(&tab, &loader);
            }
        }
        self.sensitive_active(&tab).is_none()
    }

    fn clear_sensitive_document(&self, tab: &Tab, loader: &str) {
        let mut discard = false;
        {
            let mut sensitive = self.sensitive.lock();
            if let Some(docs) = sensitive.get_mut(&tab.id) {
                if let Some(entry) = docs.remove(loader) {
                    discard = entry.discard_logs || entry.filled;
                }
                if docs.is_empty() {
                    sensitive.remove(&tab.id);
                }
            }
        }
        self.filled_unseeded.lock().remove(&tab.id);
        if discard {
            let mut state = tab.state.lock();
            state.console.clear();
            state.notes.clear();
        }
    }

    fn sensitive_active(&self, tab: &Tab) -> Option<HashSet<i64>> {
        if self.browser.router.is_live(&tab.session) {
            return Some(HashSet::new());
        }
        let mut sensitive = self.sensitive.lock();
        let mut unseeded = self.filled_unseeded.lock();
        if tab.is_closed() {
            sensitive.remove(&tab.id);
            unseeded.remove(&tab.id);
            return None;
        }
        if let Some(origin) = unseeded.get(&tab.id).cloned() {
            let mut state = tab.state.lock();
            let seeded = if state.main_frame.is_none() {
                None
            } else {
                Some(
                    state
                        .frames
                        .iter()
                        .find(|(_, f)| url_origin(&f.url) == origin)
                        .map(|(fid, f)| (fid.clone(), f.loader.clone(), f.url.clone())),
                )
            };
            match seeded {
                None => {
                    return Some(HashSet::new());
                }
                Some(Some((frame_id, loader, current_url))) => {
                    let main_loader = state.main().map(|m| m.loader.clone()).unwrap_or_default();
                    unseeded.remove(&tab.id);
                    let entry = sensitive
                        .entry(tab.id.clone())
                        .or_default()
                        .entry(loader)
                        .or_insert_with(|| SensitiveTab {
                            frame: frame_id,
                            main_loader: main_loader.clone(),
                            origin,
                            url: current_url,
                            backends: HashSet::new(),
                            secret_backends: HashSet::new(),
                            pending_cards: HashSet::new(),
                            filled: true,
                            discard_logs: true,
                        });
                    entry.main_loader = main_loader;
                    entry.filled = true;
                    entry.discard_logs = true;
                    return Some(entry.backends.clone());
                }
                Some(None) => {
                    unseeded.remove(&tab.id);
                    state.console.clear();
                    state.notes.clear();
                }
            }
        }
        drop(unseeded);
        let documents = sensitive.get_mut(&tab.id)?;
        let mut state = tab.state.lock();
        let mut active = None;
        let mut discard_logs = false;
        let mut stale_loaders = Vec::new();
        for (loader, entry) in documents.iter_mut() {
            let main_still_same = entry.main_loader.is_empty()
                || state.main().is_some_and(|m| m.loader == entry.main_loader);
            let still_same = main_still_same
                && state.frames.get(&entry.frame).is_some_and(|f| {
                    &f.loader == loader
                        && url_origin(&f.url) == entry.origin
                        && (!entry.filled || entry.url.is_empty() || same_spa_route(&f.url, &entry.url))
                });
            if still_same {
                entry.discard_logs = entry.filled;
                active = Some(entry.backends.clone());
            } else {
                discard_logs |= std::mem::take(&mut entry.discard_logs);
                if entry.pending_cards.is_empty() {
                    stale_loaders.push(loader.clone());
                }
            }
        }
        for loader in stale_loaders {
            documents.remove(&loader);
        }
        if documents.is_empty() {
            sensitive.remove(&tab.id);
        }
        if discard_logs {
            state.console.clear();
            state.notes.clear();
        }
        active
    }

    /// Inspects `refs` directly in the bound browser DOM to prepare a `site_login` card.
    /// Refuses unless reliable target verification & isolation hold: live session, HTTPS or
    /// loopback origin, top-level document or same-site HTTPS / same-origin login iframe (with
    /// every ancestor frame verified), no visible CAPTCHA/anti-bot challenge, and 1–3 visible
    /// sign-in inputs (password/one-time code, or a two-step email/username input on a sign-in
    /// page).
    pub async fn inspect_site_login(&self, refs: &[String]) -> Result<SiteLoginInspection, BrowserError> {
        if self.is_dead() {
            return Err(CdpError::Closed.into());
        }
        if refs.is_empty() || refs.len() > 3 {
            return Err(BrowserError::failed(
                "ask_owner takes 1 to 3 login field refs (such as email/username, password, or one-time code).",
            ));
        }
        let mut seen = HashSet::new();
        let mut elements = Vec::with_capacity(refs.len());
        for reference in refs {
            if !seen.insert(reference.as_str()) {
                return Err(BrowserError::failed(format!("duplicate ref {reference} in ask_owner")));
            }
            elements.push(self.element(reference).await?);
        }
        let first_page = &elements[0].page;
        if elements.iter().any(|e| &e.page != first_page) {
            return Err(BrowserError::failed(
                "All sign-in fields must be on the same page and frame. Use browser_wait with user instead.",
            ));
        }
        let (tab, _) = self.verify(first_page)?;
        let _busy = tab.busy.lock().await;
        let (tab, frame) = self.verify(first_page)?;
        if self.sensitive_active(&tab).is_some() {
            return Err(BrowserError::failed("A sensitive sign-in step is already active on this page."));
        }
        let (main_id, main_frame) = self.main_frame(&tab)?;
        if !is_allowed_login_url(&main_frame.url) {
            return Err(BrowserError::failed(format!(
                "Secure sign-in cards require HTTPS (found {}). Use browser_wait with user so the owner can sign in directly.",
                url_origin(&main_frame.url)
            )));
        }
        if !is_allowed_login_url(&frame.url) {
            return Err(BrowserError::failed(format!(
                "Secure sign-in cards require HTTPS (found {}). Use browser_wait with user so the owner can sign in directly.",
                first_page.origin
            )));
        }
        let verified_chain = {
            let state = tab.state.lock();
            verify_login_frame_chain_in_state(&state, &first_page.frame)
        };
        let Some((verified_main_id, verified_main_frame, verified_frame)) = verified_chain else {
            return Err(BrowserError::failed(
                "Secure sign-in cards are disabled for third-party cross-site iframes. Use browser_wait with user so the owner can sign in directly.",
            ));
        };
        let parsed = Url::parse(&verified_frame.url)
            .map_err(|_| BrowserError::failed("cannot verify the page URL; use browser_wait with user"))?;
        let host = match (parsed.host_str(), parsed.port()) {
            (Some(h), Some(p)) => format!("{h}:{p}"),
            (Some(h), None) => h.to_string(),
            _ => first_page.origin.clone(),
        };
        self.check_no_challenge(&first_page.frame, &verified_frame).await?;
        if first_page.frame != verified_main_id {
            self.check_no_challenge(&verified_main_id, &verified_main_frame).await?;
        }
        let mut fields = Vec::with_capacity(elements.len());
        let mut login_context = false;
        for element in &elements {
            let (inspected, in_login_ctx) = self
                .inspect_login_input(&first_page.frame, &verified_frame, element)
                .await?;
            login_context |= in_login_ctx;
            fields.push(inspected);
        }
        let has_secret = fields
            .iter()
            .any(|f| matches!(f.kind, LoginFieldKind::Password | LoginFieldKind::OneTimeCode));
        if !has_secret {
            // Allow a single email/username field on a genuine two-step sign-in page, while still
            // rejecting general form collection (feedback, search, newsletter, etc.).
            let two_step_ok = fields.len() == 1
                && matches!(fields[0].kind, LoginFieldKind::Email | LoginFieldKind::Username)
                && login_context;
            if !two_step_ok {
                return Err(BrowserError::failed(
                    "Secure sign-in cards are only for login credentials (password, one-time code, or a two-step sign-in identifier on a login page), not general form collection.",
                ));
            }
        }
        self.refresh(&tab).await;
        // Re-verify the exact bound document and its ancestor chain did not jump while inspecting.
        let latest = {
            let state = tab.state.lock();
            (verify_login_frame_chain_in_state(&state, &first_page.frame), state.url.clone())
        };
        let Some((latest_main_id, latest_main_frame, latest_frame)) = latest.0 else {
            return Err(BrowserError::PageChanged { now: latest.1 });
        };
        if latest_main_id != main_id
            || latest_main_frame.loader != main_frame.loader
            || url_origin(&latest_main_frame.url) != url_origin(&main_frame.url)
            || latest_frame.loader != frame.loader
            || latest_frame.url != frame.url
            || url_origin(&latest_frame.url) != first_page.origin
        {
            return Err(BrowserError::PageChanged { now: latest_main_frame.url });
        }
        let raw_title = tab.state.lock().title.clone();
        let title = {
            let cleaned = snapshot::clean(&raw_title);
            let clipped: String = cleaned.chars().take(80).collect();
            (!clipped.is_empty()).then_some(clipped)
        };
        Ok(SiteLoginInspection {
            tab: tab.id.clone(),
            target_id: tab.target_id.clone(),
            frame: first_page.frame.clone(),
            loader: latest_frame.loader,
            origin: first_page.origin.clone(),
            url: latest_frame.url,
            host,
            title,
            fields,
        })
    }

    /// Inspects a local Chrome extension tab to prepare an isolated user-takeover `site_login`
    /// card. Never reads form values, passwords, or cookies; enforces top-level HTTPS (or loopback
    /// test fixture) origin and rejects cross-origin/nested iframe targets.
    pub async fn inspect_chrome_takeover(&self, tab: Option<&str>, refs: &[String]) -> Result<ChromeTakeoverInspection, BrowserError> {
        if !self.keeps_tabs() {
            return Err(BrowserError::failed("chrome takeover sign-in cards require the user's own Chrome extension"));
        }
        let (target_tab, first_page) = if !refs.is_empty() {
            let mut seen = HashSet::new();
            let mut elements = Vec::with_capacity(refs.len());
            for reference in refs {
                if !seen.insert(reference.as_str()) {
                    return Err(BrowserError::failed(format!("duplicate ref {reference} in ask_owner")));
                }
                elements.push(self.element(reference).await?);
            }
            let first_page = elements[0].page.clone();
            if elements.iter().any(|e| e.page != first_page) {
                return Err(BrowserError::failed(
                    "All refs in ask_owner must belong to the same page and top-level frame. Fall back to manual login.",
                ));
            }
            if let Some(requested_tab) = tab
                && requested_tab != first_page.tab
            {
                return Err(BrowserError::failed(format!(
                    "Tab {requested_tab} does not match ref tab {}. Fall back to manual login.",
                    first_page.tab
                )));
            }
            let (tab_arc, _) = self.verify(&first_page)?;
            let (main_id, main_frame) = self.main_frame(&tab_arc)?;
            let top_origin = url_origin(&main_frame.url);
            if first_page.frame != main_id || top_origin != first_page.origin {
                return Err(BrowserError::failed(
                    "Chrome sign-in cards are disabled for cross-origin or nested iframes. Fall back to manual login.",
                ));
            }
            (tab_arc, Some(first_page))
        } else {
            (self.resolve_tab(tab)?, None)
        };
        let _busy = target_tab.busy.lock().await;
        if self.has_active_sensitive() {
            return Err(BrowserError::failed("A sensitive sign-in step is already active in Chrome."));
        }
        self.refresh(&target_tab).await;
        if let Some(page) = &first_page {
            self.verify(page)?;
        }
        let (main_id, main_frame) = self.main_frame(&target_tab)?;
        let origin = url_origin(&main_frame.url);
        let parsed = Url::parse(&main_frame.url)
            .map_err(|_| BrowserError::failed("Cannot verify the Chrome page URL; fall back to manual login."))?;
        if !is_allowed_login_url(&main_frame.url) {
            return Err(BrowserError::failed(format!(
                "Chrome sign-in cards require an HTTPS origin (found {origin}). Fall back to manual login."
            )));
        }
        // Re-check tab-level URL reported by Target.getTargetInfo matches the main frame origin.
        let tab_url = target_tab.state.lock().url.clone();
        if !tab_url.is_empty() && url_origin(&tab_url) != origin {
            return Err(BrowserError::PageChanged { now: tab_url });
        }
        let host = match (parsed.host_str(), parsed.port()) {
            (Some(h), Some(p)) => format!("{h}:{p}"),
            (Some(h), None) => h.to_string(),
            _ => origin.clone(),
        };
        let raw_title = target_tab.state.lock().title.clone();
        let title = {
            let cleaned = snapshot::clean(&raw_title);
            let clipped: String = cleaned.chars().take(80).collect();
            (!clipped.is_empty()).then_some(clipped)
        };
        Ok(ChromeTakeoverInspection {
            tab: target_tab.id.clone(),
            target_id: target_tab.target_id.clone(),
            frame: main_id,
            loader: main_frame.loader,
            origin,
            host,
            url: main_frame.url,
            title,
        })
    }

    /// Explicitly detaches Chrome's debugger from every open tab owned by this extension session
    /// and awaits acknowledgement so sensitive sign-in starts only after reliable isolation holds.
    pub async fn release_all_tabs(&self) -> Result<(), BrowserError> {
        if !self.keeps_tabs() {
            return Err(BrowserError::failed("release_all_tabs requires an extension session"));
        }
        let open = self.tabs();
        for tab in open {
            if tab.is_closed() {
                continue;
            }
            self.conn()
                .send_with_timeout(
                    None,
                    "Target.detachFromTarget",
                    json!({ "targetId": tab.target_id, "herRelease": true }),
                    Duration::from_secs(5),
                )
                .await?;
        }
        Ok(())
    }

    async fn check_no_challenge(&self, frame_id: &str, frame: &Frame) -> Result<(), BrowserError> {
        let world = self.world(frame_id, frame).await?;
        let res = self
            .conn()
            .send(
                Some(&frame.session),
                "Runtime.evaluate",
                json!({
                    "expression": CHALLENGE_CHECK_SCRIPT,
                    "contextId": world,
                    "returnByValue": true,
                }),
            )
            .await?;
        if let Some(reason) = res["result"]["value"].as_str().filter(|s| !s.is_empty()) {
            return Err(BrowserError::failed(format!(
                "Secure sign-in cards are disabled on pages with {reason}. Use browser_wait with user so the owner can complete sign-in directly."
            )));
        }
        Ok(())
    }

    async fn ensure_login_input_visible(&self, frame: &Frame, element: &ElementTarget) -> Result<(), BrowserError> {
        let s = Some(frame.session.as_str());
        let _ = self
            .conn()
            .send(s, "DOM.scrollIntoViewIfNeeded", json!({ "backendNodeId": element.backend }))
            .await;
        self.verify(&element.page)?;
        let quads = self
            .conn()
            .send(s, "DOM.getContentQuads", json!({ "backendNodeId": element.backend }))
            .await
            .map_err(|_| BrowserError::failed(format!("{} is not visible on the page", element.label)))?;
        let has_box = quads["quads"]
            .as_array()
            .into_iter()
            .flatten()
            .any(|q| quad_points(q).is_some());
        if !has_box {
            return Err(BrowserError::failed(format!("{} is not visible on the page", element.label)));
        }
        Ok(())
    }

    async fn inspect_login_input(
        &self,
        frame_id: &str,
        frame: &Frame,
        element: &ElementTarget,
    ) -> Result<(InspectedLoginField, bool), BrowserError> {
        // Ensure visible in layout without rejecting floating-label overlays that sit above <input>.
        self.ensure_login_input_visible(frame, element).await?;
        let info = self
            .call_on(frame_id, frame, element.backend, INSPECT_LOGIN_INPUT_SCRIPT, vec![])
            .await?;
        if let Some(err) = info.get("error").and_then(Value::as_str) {
            return Err(BrowserError::failed(format!(
                "Field {} cannot be used on a sign-in card: {err}. Use browser_wait with user instead.",
                element.label
            )));
        }
        let tag = info["tag"].as_str().unwrap_or("").to_string();
        let input_type = info["type"].as_str().unwrap_or("text").to_string();
        let raw_label = info["label"].as_str().unwrap_or("");
        let login_context = info["loginContext"].as_bool().unwrap_or(false);
        let kind = match info["kind"].as_str() {
            Some("password") => LoginFieldKind::Password,
            Some("one_time_code") => LoginFieldKind::OneTimeCode,
            Some("email") => LoginFieldKind::Email,
            Some("username") => LoginFieldKind::Username,
            _ => {
                return Err(BrowserError::failed(format!(
                    "Field {} is not a recognized sign-in field (email, username, password, or one-time code).",
                    element.label
                )));
            }
        };
        let secret = matches!(kind, LoginFieldKind::Password | LoginFieldKind::OneTimeCode);
        let fallback = match kind {
            LoginFieldKind::Email => "Email",
            LoginFieldKind::Username => "Username",
            LoginFieldKind::Password => "Password",
            LoginFieldKind::OneTimeCode => "Verification code",
        };
        let clean_label: String = snapshot::clean(raw_label)
            .chars()
            .filter(|c| !c.is_control())
            .take(60)
            .collect();
        let label = if clean_label.is_empty() { fallback.to_string() } else { clean_label };
        Ok((
            InspectedLoginField {
                backend: element.backend,
                tag,
                input_type,
                label,
                kind,
                secret,
            },
            login_context,
        ))
    }

    /// Atomically verifies the bound page and fields, fills each field, and when `submit` is true
    /// triggers the bound login form's submission and waits briefly for the page to advance.
    /// Unlocks observation only once the document navigates, the SPA route changes, or no filled
    /// secret inputs remain connected/visible/non-empty.
    #[allow(clippy::too_many_arguments, reason = "found before reasons were required; grouping the arguments is a separate change")]
    pub async fn fill_site_login(
        &self,
        card_id: &str,
        tab_id: &str,
        frame_id: &str,
        loader: &str,
        origin: &str,
        expected_url: &str,
        fields: &[(i64, String, String)],
        submit: bool,
    ) -> Result<SiteLoginFillOutcome, BrowserError> {
        if self.is_dead() {
            return Err(CdpError::Closed.into());
        }
        let page = PageTarget {
            tab: tab_id.to_string(),
            frame: frame_id.to_string(),
            loader: loader.to_string(),
            origin: origin.to_string(),
        };
        let (tab, _) = self.verify(&page)?;
        let _busy = tab.busy.lock().await;
        if self.is_dead() || tab.connection_dropped() {
            return Err(CdpError::Closed.into());
        }
        let (tab, frame) = self.verify(&page)?;
        let verified_chain = {
            let state = tab.state.lock();
            (verify_login_frame_chain_in_state(&state, frame_id), state.url.clone())
        };
        let Some((main_id, main_frame, _)) = verified_chain.0 else {
            return Err(BrowserError::PageChanged { now: verified_chain.1 });
        };
        if url_origin(&frame.url) != origin
            || frame.url != expected_url
            || !is_allowed_login_url(&frame.url)
        {
            return Err(BrowserError::PageChanged { now: frame.url });
        }
        self.activate(&tab).await;
        self.check_no_challenge(frame_id, &frame).await?;
        if frame_id != main_id {
            self.check_no_challenge(&main_id, &main_frame).await?;
        }

        // Re-verify every bound element BEFORE typing a single character.
        for (backend, expected_type, _) in fields {
            let target = ElementTarget {
                page: page.clone(),
                backend: *backend,
                label: "sign-in field".into(),
            };
            self.ensure_login_input_visible(&frame, &target)
                .await
                .map_err(|_| BrowserError::PageChanged {
                    now: frame.url.clone(),
                })?;
            let info = self
                .call_on(frame_id, &frame, *backend, INSPECT_LOGIN_INPUT_SCRIPT, vec![])
                .await
                .map_err(|_| BrowserError::PageChanged {
                    now: frame.url.clone(),
                })?;
            if info.get("error").is_some()
                || info["tag"].as_str() != Some("INPUT")
                || info["type"].as_str() != Some(expected_type.as_str())
            {
                return Err(BrowserError::PageChanged {
                    now: frame.url.clone(),
                });
            }
        }

        // Keep observation blocked even if the card ends during a write or the page handles
        // input before a later field can be filled.
        let (had_secrets, secret_backends) = {
            let mut sensitive = self.sensitive.lock();
            let entry = sensitive
                .get_mut(&tab.id)
                .and_then(|documents| documents.get_mut(loader))
                .filter(|entry| entry.frame == frame_id && entry.origin == origin)
                .ok_or_else(|| BrowserError::failed("The sign-in card is no longer open."))?;
            if !entry.pending_cards.remove(card_id) {
                return Err(BrowserError::failed("The sign-in card is no longer open."));
            }
            entry.url = expected_url.to_string();
            entry.filled = true;
            entry.discard_logs = true;
            let secrets: Vec<i64> = entry.secret_backends.iter().copied().collect();
            (!secrets.is_empty(), secrets)
        };

        // Write to the bound DOM node without relying on the renderer's current focus.
        let mut filled_backends = Vec::with_capacity(fields.len());
        for (backend, input_type, value) in fields {
            let still_valid = {
                let state = tab.state.lock();
                verify_login_frame_chain_in_state(&state, frame_id).is_some_and(|(_, _, f)| {
                    f.loader == loader && f.url == expected_url && url_origin(&f.url) == origin
                })
            };
            if self.verify(&page).is_err() || !still_valid {
                self.clear_inputs(frame_id, &frame, &filled_backends).await;
                return Err(BrowserError::PageChanged { now: frame.url });
            }
            let result = self
                .call_on(
                    frame_id,
                    &frame,
                    *backend,
                    FILL_LOGIN_INPUT_SCRIPT,
                    vec![json!(origin), json!(expected_url), json!(input_type), json!(value)],
                )
                .await;
            if !matches!(result, Ok(Value::Bool(true))) {
                self.clear_inputs(frame_id, &frame, &filled_backends).await;
                return Err(BrowserError::PageChanged { now: frame.url });
            }
            filled_backends.push(*backend);
        }

        if !submit {
            return Ok(SiteLoginFillOutcome::FilledStayedOnPage);
        }

        let main_before = Some(main_frame.loader.clone());
        let main_url_before = main_frame.url.clone();
        let since = Instant::now();
        if let Some(&last_backend) = filled_backends.last() {
            self.submit_login_form(&tab, frame_id, &frame, last_backend, origin, expected_url)
                .await;
        }
        self.settle_login(
            &tab,
            main_before,
            &main_url_before,
            frame_id,
            loader,
            expected_url,
            since,
        )
        .await;
        self.refresh(&tab).await;

        if self.sensitive_active(&tab).is_none() {
            self.keep_after_fill.store(true, std::sync::atomic::Ordering::SeqCst);
            return Ok(SiteLoginFillOutcome::SubmittedAndAdvanced);
        }
        if !had_secrets {
            self.clear_sensitive_document(&tab, loader);
            self.keep_after_fill.store(true, std::sync::atomic::Ordering::SeqCst);
            return Ok(SiteLoginFillOutcome::SubmittedAndAdvanced);
        }
        let latest_frame = tab
            .state
            .lock()
            .frames
            .get(frame_id)
            .filter(|f| f.loader == loader)
            .cloned();
        let still_holding_secret = if let Some(latest_frame) = latest_frame {
            let mut present = false;
            for backend in &secret_backends {
                let res = self
                    .call_on(frame_id, &latest_frame, *backend, SECRET_INPUT_PRESENT_SCRIPT, vec![])
                    .await;
                if matches!(res, Ok(Value::Bool(true))) {
                    present = true;
                    break;
                }
            }
            present
        } else {
            false
        };
        if !still_holding_secret {
            self.clear_sensitive_document(&tab, loader);
            self.keep_after_fill.store(true, std::sync::atomic::Ordering::SeqCst);
            return Ok(SiteLoginFillOutcome::SubmittedAndAdvanced);
        }
        Ok(SiteLoginFillOutcome::FilledStayedOnPage)
    }

    async fn submit_login_form(
        &self,
        tab: &Tab,
        frame_id: &str,
        frame: &Frame,
        last_backend: i64,
        origin: &str,
        expected_url: &str,
    ) {
        let res = self
            .call_on(
                frame_id,
                frame,
                last_backend,
                SUBMIT_LOGIN_FORM_SCRIPT,
                vec![json!(origin), json!(expected_url)],
            )
            .await;
        let need_enter = !matches!(
            res.as_ref().ok().and_then(Value::as_str),
            Some("clicked_form_button" | "request_submit" | "clicked_container_button")
        );
        if need_enter {
            let _ = self
                .conn()
                .send(Some(&frame.session), "DOM.focus", json!({ "backendNodeId": last_backend }))
                .await;
            if let Some(enter) = input::key_for("Enter") {
                let _ = self.key(tab, &enter, 0).await;
            }
        }
    }

    #[allow(clippy::too_many_arguments, reason = "found before reasons were required; grouping the arguments is a separate change")]
    async fn settle_login(
        &self,
        tab: &Arc<Tab>,
        main_loader_before: Option<String>,
        main_url_before: &str,
        frame_id: &str,
        frame_loader_before: &str,
        frame_url_before: &str,
        since: Instant,
    ) {
        let frame_changed = |state: &crate::router::TabState| {
            state.loading
                || state.main().map(|f| f.loader.clone()) != main_loader_before
                || state
                    .frames
                    .get(frame_id)
                    .is_none_or(|f| f.loader != frame_loader_before)
        };
        tokio::time::sleep(Duration::from_millis(150)).await;
        let nav_timeout = self.options.navigation_timeout.min(Duration::from_secs(8));
        let navigating = {
            let state = tab.state.lock();
            frame_changed(&state)
        };
        if navigating {
            self.wait_for(tab, nav_timeout, |state| !state.loading).await;
        }
        self.wait_for(tab, Duration::from_millis(2000), |state| state.requests_done_since(since))
            .await;
        let post_nav = {
            let state = tab.state.lock();
            frame_changed(&state)
        };
        if post_nav {
            self.wait_for(tab, nav_timeout, |state| !state.loading).await;
        }
        // Brief window for SPA router / postMessage top-redirect / modal unmount after fetch resolves.
        let route_changed = {
            let state = tab.state.lock();
            state
                .main()
                .is_none_or(|f| !same_spa_route(&f.url, main_url_before))
                || state
                    .frames
                    .get(frame_id)
                    .is_none_or(|f| !same_spa_route(&f.url, frame_url_before))
        };
        if !route_changed {
            tokio::time::sleep(Duration::from_millis(200)).await;
            if tab.state.lock().loading {
                self.wait_for(tab, nav_timeout, |state| !state.loading).await;
            }
        }
    }

    async fn clear_inputs(&self, frame_id: &str, frame: &Frame, backends: &[i64]) {
        for backend in backends {
            let _ = self
                .call_on(
                    frame_id,
                    frame,
                    *backend,
                    "function(){ if ('value' in this) { this.value = ''; this.dispatchEvent(new Event('input', {bubbles: true})); } }",
                    vec![],
                )
                .await;
        }
    }

    // ---- Navigation ----

    fn navigation_feedback(&self, tab: &Tab, done: &str, destination: Option<&str>) -> String {
        if is_brief() || self.sensitive_active(tab).is_some() {
            return done.into();
        }
        let state = tab.state.lock();
        if state.reported_write && destination.is_none_or(|url| url_origin(url) == url_origin(&state.url)) {
            return format!("{done}\nA write was already sent before navigating. A form may reopen with defaults. Do not submit again to test persistence. Report any discrepancy with the earlier confirmation.");
        }
        done.into()
    }

    /// Opens `url` in the tab (a new one when none is open). `private_ok`: the approval was
    /// for a private network address.
    pub async fn navigate(&self, tab: Option<&str>, url: &Url, private_ok: bool) -> Result<Report, BrowserError> {
        let tab = match (tab, self.resolve_tab(None)) {
            (Some(id), _) => self.tab(id)?,
            (None, Ok(tab)) => tab,
            (None, Err(_)) => self.open_tab().await?,
        };
        *self.current.lock() = Some(tab.id.clone());
        let _busy = tab.busy.lock().await;
        self.require_agent_control(&tab)?;
        tab.state.lock().controls = Default::default();
        let done = self.navigation_feedback(&tab, "Opened the page.", Some(url.as_str()));
        let origin = origin_of(url);
        self.guard.approved.lock().insert(origin.clone(), private_ok);
        let start = Instant::now();
        let result = self.navigate_locked(&tab, url).await;
        self.guard.approved.lock().remove(&origin);
        let loaded = result?;
        let mut report = self.navigation_report(&tab, start, &done).await?;
        if !loaded {
            report.observation.readiness = "timed_out";
            report.text.insert_str(0, "Navigation wait expired. The snapshot is provisional. Wait for the requested content and read it again.\n");
        }
        if !is_brief() {
            self.path_hint(&tab, &mut report);
        }
        Ok(report)
    }

    async fn navigate_locked(&self, tab: &Arc<Tab>, url: &Url) -> Result<bool, BrowserError> {
        let notes_before = tab.state.lock().notes.len();
        let sent = self
            .conn()
            .send_with_timeout(
                Some(&tab.session),
                "Page.navigate",
                json!({ "url": url.as_str() }),
                self.options.navigation_timeout,
            )
            .await?;
        if let Some(error) = sent.get("errorText").and_then(Value::as_str).filter(|e| !e.is_empty()) {
            let blocked = tab.state.lock().notes.get(notes_before..).and_then(|notes| {
                notes.iter().find(|n| n.starts_with("Blocked loading")).cloned()
            });
            return Err(BrowserError::Failed(match blocked {
                Some(note) => note,
                None => format!("Could not open {url}: {error}"),
            }));
        }
        let Some(loader) = sent.get("loaderId").and_then(Value::as_str).map(str::to_string) else {
            // Same document: a fragment change.
            return Ok(true);
        };
        Ok(self.wait_for(tab, self.options.navigation_timeout, |state| {
            state.main().is_some_and(|f| f.loader == loader) && !state.loading
        }).await)
    }

    async fn navigation_report(&self, tab: &Arc<Tab>, start: Instant, done: &str) -> Result<Report, BrowserError> {
        let navigation_ms = start.elapsed().as_millis() as u64;
        tab.state.lock().navigation_start = Some(start);
        let mut report = self.report(tab, None, done).await?;
        report.observation.navigation_ms = Some(navigation_ms);
        Ok(report)
    }

    pub async fn history(&self, tab: Option<&str>, step: i64) -> Result<Report, BrowserError> {
        let tab = self.resolve_tab(tab)?;
        let _busy = tab.busy.lock().await;
        self.require_agent_control(&tab)?;
        let history = self.conn().send(Some(&tab.session), "Page.getNavigationHistory", json!({})).await?;
        let index = history["currentIndex"].as_i64().unwrap_or(0) + step;
        let entry = history["entries"]
            .as_array()
            .and_then(|entries| usize::try_from(index).ok().and_then(|i| entries.get(i)))
            .ok_or_else(|| {
                BrowserError::failed(if step < 0 { "There is no page to go back to." } else { "There is no page to go forward to." })
            })?;
        let done = self.navigation_feedback(&tab, if step < 0 { "Went back." } else { "Went forward." }, entry["url"].as_str());
        let before = self.main_loader(&tab);
        let since = Instant::now();
        self.conn()
            .send(
                Some(&tab.session),
                "Page.navigateToHistoryEntry",
                json!({ "entryId": entry["id"] }),
            )
            .await?;
        self.settle(&tab, before, since).await;
        self.navigation_report(&tab, since, &done).await
    }

    pub async fn reload(&self, tab: Option<&str>) -> Result<Report, BrowserError> {
        let tab = self.resolve_tab(tab)?;
        let _busy = tab.busy.lock().await;
        self.require_agent_control(&tab)?;
        let done = self.navigation_feedback(&tab, "Reloaded the page.", None);
        let before = self.main_loader(&tab);
        let since = Instant::now();
        self.conn().send(Some(&tab.session), "Page.reload", json!({})).await?;
        self.settle(&tab, before, since).await;
        self.navigation_report(&tab, since, &done).await
    }

    fn main_loader(&self, tab: &Tab) -> Option<String> {
        tab.state.lock().main().map(|f| f.loader.clone())
    }

    /// Waits for what an action set off: a navigation to load, requests to finish.
    /// `since`: when the action began; requests the page had open before do not count.
    async fn settle(&self, tab: &Arc<Tab>, loader_before: Option<String>, since: Instant) {
        self.settle_with_mode(tab, loader_before, since, SettleMode::Full, false).await;
    }

    async fn settle_with_mode(&self, tab: &Arc<Tab>, loader_before: Option<String>, since: Instant, mode: SettleMode, confirmed: bool) {
        match mode {
            SettleMode::None => return,
            SettleMode::Fast => {
                let navigating = {
                    let state = tab.state.lock();
                    state.loading || state.main().map(|f| f.loader.clone()) != loader_before
                };
                if navigating {
                    self.wait_for(tab, self.options.navigation_timeout, |state| !state.loading)
                        .await;
                }
                return;
            }
            SettleMode::Full => {}
        }
        // Keep the grace period for deferred handlers without a visible result. A
        // verified edit or synchronous DOM change still goes through both load gates.
        if !confirmed {
            self.wait_for(tab, Duration::from_millis(150), |state| {
                state.loading || state.main().map(|f| &f.loader) != loader_before.as_ref()
            }).await;
        }
        let navigating = {
            let state = tab.state.lock();
            state.loading || state.main().map(|f| f.loader.clone()) != loader_before
        };
        if navigating {
            self.wait_for(tab, self.options.navigation_timeout, |state| !state.loading)
                .await;
        }
        let settled = self.wait_for(tab, Duration::from_millis(1500), |state| state.requests_done_since(since)).await;
        if !settled && !tab.is_closed() && self.sensitive_active(tab).is_none() {
            let origin = {
                let state = tab.state.lock();
                state.main().filter(|frame| Some(&frame.loader) == loader_before.as_ref()).map(|frame| url_origin(&frame.url))
            };
            if let Some(origin) = origin
                && let Some(extend) = crate::experience::extra_wait(&self.browser.root, &origin)
            {
                let recovered = extend && self.wait_for(tab, Duration::from_millis(1500), |state| state.requests_done_since(since)).await;
                if crate::experience::record(&self.browser.root, &origin, recovered).is_err() {
                    tracing::debug!("Could not update browser timing");
                }
            }
        }
        // A request can start a navigation after the first loading check. Its document
        // must finish even when it outlasts the shorter request-settling window.
        self.wait_for(tab, self.options.navigation_timeout, |state| !state.loading)
            .await;
    }

    /// Waits until `done` holds for the tab's state, or the time is up, or the tab closed.
    async fn wait_for(&self, tab: &Tab, timeout: Duration, done: impl Fn(&crate::router::TabState) -> bool) -> bool {
        let deadline = Instant::now() + timeout;
        loop {
            let changed = tab.changed.notified();
            {
                let state = tab.state.lock();
                if done(&state) {
                    return true;
                }
                if state.closed.is_some() {
                    return false;
                }
            }
            let left = deadline.saturating_duration_since(Instant::now());
            if left.is_zero() {
                return false;
            }
            // Notifications can be missed between the check and the wait; poll as well.
            let _ = tokio::time::timeout(left.min(Duration::from_millis(100)), changed).await;
        }
    }

    // ---- Snapshots ----

    pub async fn snapshot(&self, request: &SnapshotRequest) -> Result<Report, BrowserError> {
        let requested_tab = self.resolve_tab(request.tab.as_deref())?;
        let (tab, frame_override) = match &request.frame {
            Some(reference) => {
                let (iframe_tab, frame_id, frame) = self.iframe_content(reference).await?;
                if request.tab.is_some() && iframe_tab.id != requested_tab.id {
                    return Err(BrowserError::failed(format!(
                        "{reference} is in tab {}, not tab {}",
                        iframe_tab.id, requested_tab.id
                    )));
                }
                (iframe_tab, Some((frame_id, frame)))
            }
            None => (requested_tab.clone(), None),
        };
        let _busy = tab.busy.lock().await;
        self.require_agent_control(&tab)?;
        if self.sensitive_active(&tab).is_some() || self.sensitive_active(&requested_tab).is_some() {
            return Err(BrowserError::failed(
                "Page observation is blocked during a sensitive sign-in step until the page navigates away or the step is cancelled.",
            ));
        }
        self.keep_after_fill.store(false, std::sync::atomic::Ordering::SeqCst);
        let (frame_id, frame) = match frame_override {
            Some(found) => found,
            None => self.main_frame(&tab)?,
        };
        let origin = url_origin(&frame.url);
        let body = match request.mode {
            SnapshotMode::Text => self.text(&tab, &frame_id, &frame).await?,
            SnapshotMode::Tree => {
                let root = match &request.root {
                    Some(reference) => {
                        let element = self.element(reference).await?;
                        if element.page.frame != frame_id {
                            return Err(BrowserError::failed(format!(
                                "{reference} is not in this frame; pass frame to look inside an iframe"
                            )));
                        }
                        Some(element.backend)
                    }
                    None => None,
                };
                let (lines, ()) = futures::join!(self.tree(&tab, &frame_id, &frame, root, 0), self.refresh(&tab));
                let lines = lines?;
                let text = match &request.query {
                    Some(query) => {
                        let found = snapshot::filter(&lines, query);
                        if found.is_empty() {
                            format!("(nothing matches \"{query}\")")
                        } else {
                            found.join("\n")
                        }
                    }
                    None => lines.join("\n"),
                };
                if root.is_none() {
                    self.last.lock().insert((tab.id.clone(), frame_id.clone()), (frame.loader.clone(), Arc::new(lines)));
                }
                cut(&text, SNAPSHOT_CHARS, "Use query, ref or mode \"text\" to read less at a time.")
            }
        };
        if matches!(request.mode, SnapshotMode::Text) { self.refresh(&tab).await; }
        let mut header = self.header(&tab);
        if request.frame.is_some() {
            header.push_str(&format!("\nFrame: {} (from {origin})", frame.url));
        }
        let text = format!("{header}\n{}", snapshot::wrap_page_content(&origin, &body));
        let mut report = self.finish(&tab, text);
        if !body.trim().is_empty() && !body.starts_with("(nothing matches") {
            report.observation.first_content_ms = tab.state.lock().navigation_start.take().map(|start| start.elapsed().as_millis() as u64);
        }
        if request.query.is_none() && request.root.is_none() && request.frame.is_none() && matches!(request.mode, SnapshotMode::Tree) {
            self.path_hint(&tab, &mut report);
        }
        Ok(report)
    }

    fn main_frame(&self, tab: &Tab) -> Result<(String, Frame), BrowserError> {
        let state = tab.state.lock();
        let id = state
            .main_frame
            .clone()
            .ok_or_else(|| BrowserError::failed("the tab has no page yet"))?;
        let frame = state
            .frames
            .get(&id)
            .cloned()
            .ok_or_else(|| BrowserError::failed("the tab has no page yet"))?;
        Ok((id, frame))
    }

    /// The frame inside the iframe that `reference` names, and the tab that owns it.
    async fn iframe_content(&self, reference: &str) -> Result<(Arc<Tab>, String, Frame), BrowserError> {
        let element = self.element(reference).await?;
        let tab = self.tab(&element.page.tab)?;
        let session = tab
            .state
            .lock()
            .frames
            .get(&element.page.frame)
            .map(|f| f.session.clone())
            .ok_or_else(|| BrowserError::StaleRef("The frame is gone. Take a new snapshot.".into()))?;
        let node = self
            .conn()
            .send(Some(&session), "DOM.describeNode", json!({ "backendNodeId": element.backend }))
            .await?;
        let child = node["node"]
            .get("frameId")
            .and_then(Value::as_str)
            .ok_or_else(|| BrowserError::failed(format!("{reference} is not an iframe")))?
            .to_string();
        let found = self
            .wait_for(&tab, Duration::from_secs(2), |state| state.frames.contains_key(&child))
            .await;
        let frame = tab.state.lock().frames.get(&child).cloned();
        match (found, frame) {
            (true, Some(frame)) => Ok((tab, child, frame)),
            _ => Err(BrowserError::failed(format!("the iframe {reference} has no document yet"))),
        }
    }

    // Scope automatic observations only. Explicit subtree and locator requests keep their scope.
    async fn visible_modal(&self, frame_id: &str, frame: &Frame, nodes: &[Value], attrs: &HashMap<i64, snapshot::Attrs>) -> Option<i64> {
        let mut dialogs = Vec::new();
        for node in nodes {
            if matches!(node["role"]["value"].as_str(), Some("dialog" | "alertdialog"))
                && node["ignored"] != true
                && let Some(id) = node["backendDOMNodeId"].as_i64()
                && let Some(order) = attrs.get(&id).and_then(|a| a.modal_paint)
            {
                dialogs.push((order, id));
            }
        }
        dialogs.sort_by_key(|d| d.0);
        for (_, id) in dialogs.into_iter().rev().take(8) {
            if self.call_on(frame_id, frame, id, VISIBLE_MODAL, vec![]).await.is_ok_and(|v| v == true) {
                return Some(id);
            }
        }
        None
    }

    /// The lines of a frame's accessibility tree, refs given out.
    async fn tree(
        &self,
        tab: &Tab,
        frame_id: &str,
        frame: &Frame,
        root: Option<i64>,
        nesting: usize,
    ) -> Result<Vec<String>, BrowserError> {
        let s = Some(frame.session.as_str());
        // One DOM snapshot covers every document in the frame's process, so the same-process
        // iframes expanded below use it too.
        let (tree, dom) = futures::join!(
            self.conn().send(s, "Accessibility.getFullAXTree", json!({ "frameId": frame_id })),
            self.conn().send(s, "DOMSnapshot.captureSnapshot", json!({ "computedStyles": snapshot::COMPUTED_STYLES, "includePaintOrder": true })),
        );
        let tree = tree?;
        let attrs = dom.map(|d| snapshot::attrs_from_dom_snapshot(&d)).unwrap_or_default();
        self.tree_lines(tab, frame_id, frame, &tree, &attrs, root, nesting).await
    }

    #[allow(clippy::too_many_arguments, reason = "found before reasons were required; grouping the arguments is a separate change")]
    async fn tree_lines(
        &self,
        tab: &Tab,
        frame_id: &str,
        frame: &Frame,
        tree: &Value,
        attrs: &HashMap<i64, snapshot::Attrs>,
        root: Option<i64>,
        nesting: usize,
    ) -> Result<Vec<String>, BrowserError> {
        self.prune(&tab.id, frame_id, &frame.loader);
        let nodes = tree["nodes"].as_array().map(Vec::as_slice).unwrap_or_default();
        let redacted = self.sensitive_active(tab).unwrap_or_default();
        let main = root.is_none() && frame.parent.is_none() && nesting == 0;
        let root = match root {
            Some(id) => Some(id),
            None => self.visible_modal(frame_id, frame, nodes, attrs).await,
        };
        let mut items = snapshot::build_with_redacted(nodes, attrs, root, &redacted);
        let mut controls = if main && redacted.is_empty()
            && !items.iter().any(|item| item.value.as_deref() == Some(snapshot::HIDDEN))
        {
            crate::paths::Controls::new(&self.browser.root, url_origin(&frame.url), frame.loader.clone())
        } else { None };
        snapshot::label_repeated_actions(&mut items);
        if let Some(controls) = &mut controls {
            controls.bind(&frame.url, &items);
        }
        // The frames behind the iframes, looked up all at once.
        let iframes: Vec<i64> = items.iter().filter(|i| i.iframe).filter_map(|i| i.backend).collect();
        let found = futures::future::join_all(iframes.iter().map(|b| self.child_frame(tab, &frame.session, *b))).await;
        let mut children: HashMap<i64, (String, Frame)> = iframes
            .into_iter()
            .zip(found)
            .filter_map(|(backend, child)| child.map(|c| (backend, c)))
            .collect();
        let mut lines = Vec::with_capacity(items.len());
        for item in items {
            let reference = item
                .backend
                .filter(|_| item.interactive)
                .map(|backend| self.give_ref(&tab.id, frame_id, &frame.loader, backend, &item));
            if let (Some(controls), Some(reference)) = (&mut controls, &reference) {
                controls.add(&item, reference);
            }
            if !item.iframe {
                lines.push(item.render(reference.as_deref()));
                continue;
            }
            // Same-origin iframes in the same process are shown inline; others as one line
            // whose content `frame` opens, labelled with its origin (§5.2, §7.7).
            let child = item.backend.and_then(|backend| children.remove(&backend));
            let mut item = item;
            match child {
                Some((child_id, child))
                    if child.session == frame.session
                        && url_origin(&child.url) == url_origin(&frame.url)
                        && nesting < FRAME_DEPTH =>
                {
                    lines.push(item.render(reference.as_deref()));
                    let s = Some(frame.session.as_str());
                    let tree = self
                        .conn()
                        .send(s, "Accessibility.getFullAXTree", json!({ "frameId": child_id }))
                        .await?;
                    let inner = Box::pin(self.tree_lines(tab, &child_id, &child, &tree, attrs, None, nesting + 1)).await?;
                    let indent = "  ".repeat(item.depth + 1);
                    lines.extend(inner.into_iter().map(|line| format!("{indent}{line}")));
                }
                Some((_, child)) => {
                    item.props.push(("origin".into(), url_origin(&child.url)));
                    lines.push(item.render(reference.as_deref()));
                }
                None => lines.push(item.render(reference.as_deref())),
            }
        }
        if main {
            tab.state.lock().controls.replace(controls.unwrap_or_default());
        }
        Ok(lines)
    }

    /// Forgets the refs and snapshots that can no longer resolve: those of this frame's
    /// earlier documents, and those of tabs that closed.
    fn prune(&self, tab: &str, frame: &str, loader: &str) {
        let open: Vec<String> = self.tabs().into_iter().map(|t| t.id.clone()).collect();
        let keep = |t: &str, f: &str, l: &str| open.iter().any(|o| o == t) && !(t == tab && f == frame && l != loader);
        let mut refs = self.refs.lock();
        refs.by_ref.retain(|_, e| keep(&e.tab, &e.frame, &e.loader));
        refs.by_node.retain(|(t, f, l, _), _| keep(t, f, l));
        drop(refs);
        self.last.lock().retain(|(t, f), (l, _)| keep(t, f, l));
    }

    /// A frame's tree now, kept as its last snapshot: brief results leave it for the next
    /// full one to diff against.
    async fn fresh_tree(&self, tab: &Tab, frame_id: &str, frame: &Frame) -> Arc<Vec<String>> {
        let lines = Arc::new(self.tree(tab, frame_id, frame, None, 0).await.unwrap_or_default());
        self.last
            .lock()
            .insert((tab.id.clone(), frame_id.to_string()), (frame.loader.clone(), lines.clone()));
        lines
    }

    async fn child_frame(&self, tab: &Tab, session: &str, backend: i64) -> Option<(String, Frame)> {
        let node = self
            .conn()
            .send(Some(session), "DOM.describeNode", json!({ "backendNodeId": backend }))
            .await
            .ok()?;
        let id = node["node"].get("frameId")?.as_str()?.to_string();
        let frame = tab.state.lock().frames.get(&id).cloned()?;
        Some((id, frame))
    }

    fn give_ref(&self, tab: &str, frame: &str, loader: &str, backend: i64, item: &Item) -> String {
        let label = if item.name.is_empty() {
            item.role.clone()
        } else {
            format!("{} \"{}\"", item.role, item.name)
        };
        self.give_ref_raw(tab, frame, loader, backend, label)
    }

    fn give_ref_raw(&self, tab: &str, frame: &str, loader: &str, backend: i64, label: String) -> String {
        let mut refs = self.refs.lock();
        let key = (tab.to_string(), frame.to_string(), loader.to_string(), backend);
        if let Some(existing) = refs.by_node.get(&key) {
            return existing.clone();
        }
        refs.next += 1;
        let reference = format!("{}e{}", self.options.prefix, refs.next);
        refs.by_node.insert(key, reference.clone());
        refs.by_ref.insert(
            reference.clone(),
            RefEntry {
                tab: tab.to_string(),
                frame: frame.to_string(),
                loader: loader.to_string(),
                backend,
                label,
            },
        );
        reference
    }

    /// The main text of a frame as simple Markdown; links carry refs.
    async fn text(&self, tab: &Tab, frame_id: &str, frame: &Frame) -> Result<String, BrowserError> {
        let world = self.world(frame_id, frame).await?;
        let s = Some(frame.session.as_str());
        let result = self
            .conn()
            .send(
                s,
                "Runtime.evaluate",
                json!({ "expression": TEXT_SCRIPT, "contextId": world, "returnByValue": false }),
            )
            .await?;
        let object = result["result"]["objectId"]
            .as_str()
            .ok_or_else(|| BrowserError::failed("could not read the page text"))?
            .to_string();
        let value = self
            .conn()
            .send(
                s,
                "Runtime.callFunctionOn",
                json!({ "objectId": object, "functionDeclaration": "function(){return this.text}", "returnByValue": true }),
            )
            .await?;
        let mut text = value["result"]["value"].as_str().unwrap_or("").to_string();
        let links = self
            .conn()
            .send(
                s,
                "Runtime.callFunctionOn",
                json!({ "objectId": object, "functionDeclaration": "function(){return this.links}", "returnByValue": false }),
            )
            .await?;
        if let Some(array) = links["result"]["objectId"].as_str() {
            let props = self
                .conn()
                .send(s, "Runtime.getProperties", json!({ "objectId": array, "ownProperties": true }))
                .await?;
            for prop in props["result"].as_array().into_iter().flatten() {
                let Ok(index) = str_of(prop, "name").parse::<usize>() else { continue };
                let Some(element) = prop["value"]["objectId"].as_str() else { continue };
                let Ok(node) = self.conn().send(s, "DOM.describeNode", json!({ "objectId": element })).await else {
                    continue;
                };
                let Some(backend) = node["node"]["backendNodeId"].as_i64() else { continue };
                let item = Item {
                    depth: 0,
                    role: "link".into(),
                    name: String::new(),
                    props: Vec::new(),
                    value: None,
                    backend: Some(backend),
                    interactive: true,
                    iframe: false,
                };
                let reference = self.give_ref(&tab.id, frame_id, &frame.loader, backend, &item);
                text = text.replace(&format!("\u{1}{index}\u{1}"), &format!(" [ref={reference}]"));
            }
        }
        let _ = self.conn().send(s, "Runtime.releaseObject", json!({ "objectId": object })).await;
        // Markers of links past the limit.
        let text: String = text.split('\u{1}').enumerate().filter(|(i, _)| i % 2 == 0).map(|(_, p)| p).collect();
        Ok(cut(text.trim(), SNAPSHOT_CHARS, "Use query or ref, or browser_snapshot in tree mode, for the rest."))
    }

    async fn world(&self, frame_id: &str, frame: &Frame) -> Result<i64, BrowserError> {
        let key = (frame_id.to_string(), frame.loader.clone());
        if let Some(id) = self.worlds.lock().get(&key) {
            return Ok(*id);
        }
        let created = self
            .conn()
            .send(
                Some(&frame.session),
                "Page.createIsolatedWorld",
                json!({ "frameId": frame_id, "worldName": "her" }),
            )
            .await?;
        let id = created["executionContextId"]
            .as_i64()
            .ok_or_else(|| BrowserError::failed("the frame has no document to run in"))?;
        let mut worlds = self.worlds.lock();
        if worlds.len() > 64 {
            worlds.clear();
        }
        worlds.insert(key, id);
        Ok(id)
    }

    /// Runs `function` on an element in her's isolated world; the page cannot interfere.
    async fn call_on(&self, frame_id: &str, frame: &Frame, backend: i64, function: &str, args: Vec<Value>) -> Result<Value, BrowserError> {
        let mut result = self.call_on_raw(frame_id, frame, backend, function, args, true).await?;
        Ok(result["value"].take())
    }

    /// A node returned by reference must be released by the caller.
    async fn call_on_raw(&self, frame_id: &str, frame: &Frame, backend: i64, function: &str, args: Vec<Value>, by_value: bool) -> Result<Value, BrowserError> {
        let world = self.world(frame_id, frame).await?;
        let s = Some(frame.session.as_str());
        let resolved = self
            .conn()
            .send(s, "DOM.resolveNode", json!({ "backendNodeId": backend, "executionContextId": world }))
            .await
            .map_err(|_| BrowserError::StaleRef("The element is gone from the page. Take a new snapshot.".into()))?;
        let object = str_of(&resolved["object"], "objectId").to_string();
        let arguments: Vec<Value> = args.into_iter().map(|value| json!({ "value": value })).collect();
        let result = self
            .conn()
            .send(
                s,
                "Runtime.callFunctionOn",
                json!({
                    "objectId": object,
                    "functionDeclaration": function,
                    "arguments": arguments,
                    "returnByValue": by_value,
                    "awaitPromise": true,
                }),
            )
            .await;
        self.browser.conn.post(s, "Runtime.releaseObject", json!({ "objectId": object }));
        let mut result = result?;
        if let Some(details) = result.get("exceptionDetails") {
            return Err(BrowserError::failed(format!(
                "the page refused: {}",
                details["exception"]["description"].as_str().unwrap_or("an exception")
            )));
        }
        Ok(result["result"].take())
    }

    // ---- Actions ----

    async fn action_target(&self, place: &Place, mode: &str) -> Result<Value, BrowserError> {
        static SCRIPT: std::sync::LazyLock<String> = std::sync::LazyLock::new(||
            include_str!("action_target.js").replace("__inspect__", INSPECT_LOGIN_INPUT_SCRIPT));
        let page = place.page();
        let (tab, frame) = self.verify(page)?;
        let blocked = || BrowserError::failed("Cannot verify the input target. Use a current element ref in its frame.");
        let value = match place {
            Place::Page(_) => {
                let world = self.world(&page.frame, &frame).await?;
                let reply = self.conn().send(Some(&frame.session), "Runtime.evaluate", json!({
                    "contextId": world, "expression": format!("({}).call(window, '{}')", *SCRIPT, mode), "returnByValue": true,
                })).await?;
                reply["result"]["value"].clone()
            }
            _ => {
                let backend = match place {
                    Place::Element(el) => el.backend,
                    Place::Point { x, y, .. } => self.hit_test(&tab.session, *x, *y).await?["backendNodeId"].as_i64().ok_or_else(blocked)?,
                    Place::Page(_) => unreachable!(),
                };
                self.call_on(&page.frame, &frame, backend, &SCRIPT, vec![json!(mode)]).await?
            }
        };
        if !value.is_object() || value["blocked"] == true { return Err(blocked()); }
        if value["secret"] == true {
            return Err(BrowserError::failed("Sensitive input blocked. Use ask_owner or hand off to the owner. Never send credentials as tool arguments."));
        }
        Ok(value)
    }

    /// Only the kernel can supply a confirmation. Replayed tasks and scripts get none.
    pub async fn action_confirmation(&self, action: &Action, place: &Place) -> Result<Option<String>, BrowserError> {
        let mode = match action {
            Action::Click | Action::DoubleClick | Action::Check(_) => "click",
            Action::Press(keys) => match keys.split_whitespace().next().and_then(|k| k.rsplit('+').next()) {
                Some("Enter" | "Return") => "enter",
                Some("Space") => "space",
                _ => "input",
            },
            Action::Type(_) | Action::Fill(_) => "input",
            _ => return Ok(None),
        };
        self.confirmation_for(place, mode).await
    }

    async fn confirmation_for(&self, place: &Place, mode: &str) -> Result<Option<String>, BrowserError> {
        let info = self.action_target(place, mode).await?;
        Ok(info["risk"].as_str().map(|risk| format!(
            "Confirm {risk} on {} (control {}: {})", place.page().origin, info["id"], info["label"]
        )))
    }

    async fn check_target(&self, place: &Place, mode: &str, confirmed: Option<&str>) -> Result<(), BrowserError> {
        if self.confirmation_for(place, mode).await?.as_deref() != confirmed {
            return Err(BrowserError::failed("This control needs separate owner confirmation. Inspect the page and call browser_act for this step alone."));
        }
        Ok(())
    }

    /// Performs `action` at `place`, after checking that the page is the approved one, and
    /// reports what changed (D-188).
    pub async fn act(&self, action: &Action, place: &Place, cancel: &CancellationToken) -> Result<Report, BrowserError> {
        self.act_with_settle(action, place, cancel, SettleMode::Full).await
    }

    pub async fn act_confirmed(
        &self, action: &Action, place: &Place, cancel: &CancellationToken, confirmation: Option<&str>,
    ) -> Result<Report, BrowserError> {
        let not_dispatched = |err| BrowserError::NotDispatched(Box::new(err));
        let (tab, _) = self.verify(place.page()).map_err(not_dispatched)?;
        let _busy = tab.busy.lock().await;
        let mut dispatch = Dispatch { confirmation, sent: false };
        let since = Instant::now();
        let result = self.act_locked(action, place, cancel, SettleMode::Full, false, &mut dispatch).await;
        // Scrolling, focus and hover handlers can themselves trigger a write.
        if !dispatch.sent && tab.state.lock().last_write.is_none_or(|at| at < since) {
            return result.map_err(not_dispatched);
        }
        result
    }

    pub async fn act_with_settle(
        &self,
        action: &Action,
        place: &Place,
        cancel: &CancellationToken,
        settle: SettleMode,
    ) -> Result<Report, BrowserError> {
        let (tab, _) = self.verify(place.page())?;
        let _busy = tab.busy.lock().await;
        self.act_locked(action, place, cancel, settle, false, &mut Dispatch::default()).await
    }

    pub fn plan_task(
        &self, page: &PageTarget, name: &str, inputs: std::collections::BTreeMap<String, Vec<String>>,
    ) -> Result<crate::paths::Replay, BrowserError> {
        let (tab, _) = self.verify(page)?;
        self.require_agent_control(&tab)?;
        tab.state.lock().controls.plan(name, inputs)
    }

    pub async fn remember_task(
        &self, page: &PageTarget, name: &str, count: usize, parameters: Vec<String>,
    ) -> Result<(), BrowserError> {
        let (tab, _) = self.verify(page)?;
        let _busy = tab.busy.lock().await;
        self.require_agent_control(&tab)?;
        let (_, frame) = self.verify(page)?;
        if frame.parent.is_some() || self.sensitive_active(&tab).is_some() {
            return Err(BrowserError::failed("Cannot save a task here."));
        }
        self.tree(&tab, &page.frame, &frame, None, 0).await?;
        self.verify(page)?;
        tab.state.lock().controls.remember(&self.browser.root, name, count, parameters)
    }

    /// Re-resolve the task under the input lock, after the kernel's permission check.
    pub async fn replay_step(
        &self, page: &PageTarget, plan: &crate::paths::Replay, index: usize, cancel: &CancellationToken,
    ) -> Result<Report, BrowserError> {
        let (tab, _) = self.verify(page)?;
        let _busy = tab.busy.lock().await;
        self.require_agent_control(&tab)?;
        let (_, frame) = self.verify(page)?;
        if is_brief() || frame.parent.is_some() || self.sensitive_active(&tab).is_some() {
            return Err(BrowserError::failed("Cannot replay on this page."));
        }
        self.tree(&tab, &page.frame, &frame, None, 0).await?;
        let reference = {
            let state = tab.state.lock();
            if state.loading || !state.notes.is_empty() || state.inflight.values().any(|r| !r.stream) {
                return Err(BrowserError::failed("Page is not settled. Inspect the page before continuing."));
            }
            plan.target(&state.controls, index)?
        };
        let element = self.element(&reference).await?;
        if element.page != *page || cancel.is_cancelled() {
            return Err(BrowserError::failed("Replay interrupted before dispatch."));
        }
        let report = self.act_locked(&plan.actions()[index], &Place::Element(element), cancel, SettleMode::Full, true, &mut Dispatch::default()).await?;
        if !plan.observed(&tab.state.lock().controls, index) {
            return Err(BrowserError::failed("Action sent but the expected result was not observed. Inspect before continuing."));
        }
        Ok(report)
    }

    fn verify_action(&self, page: &PageTarget) -> Result<(Arc<Tab>, Frame), BrowserError> {
        let (tab, frame) = self.verify(page)?;
        self.require_agent_control(&tab)?;
        if self.sensitive_active(&tab).is_some() {
            return Err(BrowserError::failed(
                "Cannot act on this page during sensitive sign-in. Use browser_wait with user so the owner can continue.",
            ));
        }
        Ok((tab, frame))
    }

    async fn act_locked(
        &self, action: &Action, place: &Place, cancel: &CancellationToken, settle: SettleMode, replay: bool, dispatch: &mut Dispatch<'_>,
    ) -> Result<Report, BrowserError> {
        let (tab, frame) = self.verify_action(place.page())?;
        let frame_id = place.page().frame.clone();
        // Skip pre-action snapshot fetch when brief() is active: brief reports omit diffs.
        let before = if is_brief() {
            Arc::default()
        } else {
            let cached = match self.last.lock().get(&(tab.id.clone(), frame_id.clone())) {
                Some((loader, lines)) if *loader == frame.loader => Some(lines.clone()),
                _ => None,
            };
            match cached {
                Some(lines) => lines,
                None => self.fresh_tree(&tab, &frame_id, &frame).await,
            }
        };
        // Scrolling between fields need not interrupt the path. The next
        // observation still checks the loader and the visible controls.
        let controls = if matches!(action, Action::Scroll { .. }) && !is_brief() {
            Default::default()
        } else {
            std::mem::take(&mut tab.state.lock().controls)
        };
        let transition = match (action, place) {
            (_, Place::Element(el)) if !is_brief() && frame.parent.is_none() => {
                controls.begin(&frame.loader, el.backend, action)
            }
            _ => None,
        };
        let main_before = self.main_loader(&tab);
        let since = Instant::now();
        let guarded = may_open_file_chooser(action);
        if guarded {
            futures::join!(self.activate(&tab), self.hold_file_chooser(&tab, true));
        } else {
            self.activate(&tab).await;
        }
        let done = tokio::time::timeout(self.options.action_timeout, self.perform(action, place, &tab, cancel, dispatch)).await;
        if guarded && !matches!(done, Ok(Ok(_))) {
            self.hold_file_chooser(&tab, false).await;
        }
        let mut summary = match done {
            Ok(Ok(summary)) => summary,
            Ok(Err(err)) => return Err(err),
            Err(_) if !dispatch.sent => return Err(BrowserError::failed("The action timed out before dispatch. Take a snapshot.")),
            Err(_) => {
                return Err(BrowserError::failed(match action {
                    Action::Type(_) | Action::Fill(_) => {
                        "The action timed out after part of the input was sent; retrying may repeat it. Take a snapshot first."
                    }
                    _ => "The action timed out; it may or may not have happened. Take a snapshot to see the page.",
                }));
            }
        };
        let dispatched = Instant::now();
        let confirmed = match (action, place) {
            (Action::Fill(_) | Action::Check(_) | Action::Select(_), Place::Element(_)) => true,
            (Action::Click | Action::DoubleClick | Action::Type(_) | Action::Hover | Action::Press(_), Place::Element(_))
                if settle == SettleMode::Full => {
                let world = self.worlds.lock().get(&(frame_id.clone(), frame.loader.clone())).copied();
                if let Some(world) = world {
                    self.conn().send(Some(&frame.session), "Runtime.evaluate", json!({
                        "contextId": world, "expression": "globalThis.__herActionChange?.()", "returnByValue": true
                    })).await.is_ok_and(|reply| reply["result"]["value"] == true)
                } else {
                    false
                }
            }
            _ => false,
        };
        self.settle_with_mode(&tab, main_before.clone(), since, settle, confirmed).await;
        let settled_at = Instant::now();
        if guarded {
            self.hold_file_chooser(&tab, false).await;
        }
        let write = self.write_feedback(&tab, since, &mut summary);
        let navigated = self.main_loader(&tab) != main_before;
        if !navigated && !is_brief() && matches!(action, Action::Click | Action::Press(_))
            && self.sensitive_active(&tab).is_none()
            && let Ok(info) = self.action_target(place, "selection").await
            && let Some(selection) = info.get("selection")
        {
            if info["openDropdown"] == true {
                summary.push_str("\nDropdown still open. Click listbox-option refs to change the selection. \
                    When done, click the same combobox to close it and verify the result. Changes may apply only on close. ");
            } else {
                summary.push_str("\nCheck the actual selection before submitting. ");
            }
            summary.push_str(&snapshot::wrap_page_content(&place.page().origin, &selection.to_string()));
        }
        let changes = if navigated || is_brief() {
            None
        } else {
            Some((frame_id, frame, before))
        };
        let mut result = self.report(&tab, changes, &summary).await;
        if let Ok(report) = &mut result {
            report.write_observed = write == Some("response_received");
            report.observation.write = write;
            report.observation.verification_ms = Some(dispatched.elapsed().as_millis() as u64);
        }
        if let (Some(transition), Ok(report)) = (transition, &mut result)
            && self.sensitive_active(&tab).is_none()
        {
            let update = {
                let mut state = tab.state.lock();
                if state.loading || !state.requests_done_since(since) || state.last_action_error.is_some_and(|at| at >= since) {
                    state.controls = Default::default();
                    None
                } else {
                    transition.finish(&mut state.controls, confirmed, replay)
                }
            };
            if let Some(update) = update
                && update.save(&self.browser.root).is_err()
            {
                tracing::debug!("Could not save browser path");
            }
            if !replay { self.path_hint(&tab, report); }
        }
        tracing::trace!(action = action.verb(), dispatch_us = (dispatched - since).as_micros() as u64,
            settle_us = (settled_at - dispatched).as_micros() as u64,
            report_us = settled_at.elapsed().as_micros() as u64, "browser action");
        result
    }

    pub async fn tab_summary(&self, tab: Option<&str>) -> Result<TabSummary, BrowserError> {
        let tab = self.resolve_tab(tab)?;
        let _busy = tab.busy.lock().await;
        if self.sensitive_active(&tab).is_some() {
            return Err(BrowserError::failed("Page details are unavailable during private input or Live View."));
        }
        let mut state = tab.state.lock();
        let new_errors = state.take_new_errors();
        let notes = std::mem::take(&mut state.notes);
        let url = state.url.clone();
        let title = state.title.clone();
        Ok(TabSummary {
            tab: tab.id.clone(),
            url,
            title,
            new_errors,
            notes,
        })
    }

    pub async fn query_ax(
        &self,
        tab: Option<&str>,
        frame_ref: Option<&str>,
        filter: &AxFilter,
    ) -> Result<Vec<LocatedElement>, BrowserError> {
        let (tab, frame_id, frame, root_backend) = self.resolve_query_scope(tab, frame_ref, filter.root_ref.as_deref()).await?;
        let _busy = tab.busy.lock().await;
        if self.sensitive_active(&tab).is_some() || self.has_active_sensitive() {
            return Err(BrowserError::failed(
                "Observing the page is blocked during a sensitive sign-in step.",
            ));
        }
        let s = Some(frame.session.as_str());
        let (tree, dom) = futures::join!(
            self.conn().send(s, "Accessibility.getFullAXTree", json!({ "frameId": frame_id })),
            self.conn()
                .send(s, "DOMSnapshot.captureSnapshot", json!({ "computedStyles": snapshot::COMPUTED_STYLES })),
        );
        let tree = tree?;
        let attrs = dom.map(|d| snapshot::attrs_from_dom_snapshot(&d)).unwrap_or_default();
        let mut out = Vec::new();
        self.collect_ax_matches(&tab, &frame_id, &frame, &tree, &attrs, root_backend, 0, filter, &mut out)
            .await?;
        Ok(out)
    }

    #[allow(clippy::too_many_arguments, reason = "found before reasons were required; grouping the arguments is a separate change")]
    async fn collect_ax_matches(
        &self,
        tab: &Tab,
        frame_id: &str,
        frame: &Frame,
        tree: &Value,
        attrs: &HashMap<i64, snapshot::Attrs>,
        root: Option<i64>,
        nesting: usize,
        filter: &AxFilter,
        out: &mut Vec<LocatedElement>,
    ) -> Result<(), BrowserError> {
        self.prune(&tab.id, frame_id, &frame.loader);
        let nodes = tree["nodes"].as_array().map(Vec::as_slice).unwrap_or_default();
        let redacted = self.sensitive_active(tab).unwrap_or_default();
        let items = snapshot::build_with_redacted(nodes, attrs, root, &redacted);
        let iframes: Vec<i64> = items.iter().filter(|i| i.iframe).filter_map(|i| i.backend).collect();
        let found = futures::future::join_all(iframes.iter().map(|b| self.child_frame(tab, &frame.session, *b))).await;
        let mut children: HashMap<i64, (String, Frame)> = iframes
            .into_iter()
            .zip(found)
            .filter_map(|(backend, child)| child.map(|c| (backend, c)))
            .collect();
        let page = target_of(&tab.id, frame_id, frame);
        for item in items {
            if let Some(backend) = item.backend
                && matches_ax_filter(&item, filter)
            {
                let reference = self.give_ref(&tab.id, frame_id, &frame.loader, backend, &item);
                let label = if item.name.is_empty() {
                    item.role.clone()
                } else {
                    format!("{} \"{}\"", item.role, item.name)
                };
                let text = if !item.name.is_empty() {
                    item.name.clone()
                } else {
                    item.value.clone().unwrap_or_default()
                };
                out.push(LocatedElement {
                    reference,
                    visible: true,
                    page: page.clone(),
                    backend,
                    role: item.role.clone(),
                    name: item.name.clone(),
                    value: item.value.clone(),
                    text,
                    label,
                });
            }
            if item.iframe
                && let Some(backend) = item.backend
                && let Some((child_id, child)) = children.remove(&backend)
                && child.session == frame.session
                && url_origin(&child.url) == url_origin(&frame.url)
                && nesting < FRAME_DEPTH
            {
                let s = Some(frame.session.as_str());
                let tree = self
                    .conn()
                    .send(s, "Accessibility.getFullAXTree", json!({ "frameId": child_id }))
                    .await?;
                Box::pin(self.collect_ax_matches(tab, &child_id, &child, &tree, attrs, None, nesting + 1, filter, out)).await?;
            }
        }
        Ok(())
    }

    pub async fn query_css(
        &self,
        tab: Option<&str>,
        frame_ref: Option<&str>,
        root_ref: Option<&str>,
        selector: &str,
    ) -> Result<Vec<LocatedElement>, BrowserError> {
        validate_css_selector(selector)?;
        let (tab, frame_id, frame, root_backend) = self.resolve_query_scope(tab, frame_ref, root_ref).await?;
        let _busy = tab.busy.lock().await;
        if self.sensitive_active(&tab).is_some() || self.has_active_sensitive() {
            return Err(BrowserError::failed(
                "Observing the page is blocked during a sensitive sign-in step.",
            ));
        }
        let world = self.world(&frame_id, &frame).await?;
        let s = Some(frame.session.as_str());
        let list_obj = if let Some(backend) = root_backend {
            let resolved = self
                .conn()
                .send(s, "DOM.resolveNode", json!({ "backendNodeId": backend, "executionContextId": world }))
                .await
                .map_err(|_| BrowserError::StaleRef("The parent element is gone from the page.".into()))?;
            let root_obj = str_of(&resolved["object"], "objectId").to_string();
            let res = self
                .conn()
                .send(
                    s,
                    "Runtime.callFunctionOn",
                    json!({
                        "objectId": root_obj,
                        "functionDeclaration": CSS_QUERY_FN,
                        "arguments": [{ "value": selector }],
                        "returnByValue": false,
                    }),
                )
                .await;
            let _ = self.conn().send(s, "Runtime.releaseObject", json!({ "objectId": root_obj })).await;
            res?
        } else {
            let sel_json = serde_json::to_string(selector).map_err(|e| BrowserError::failed(e.to_string()))?;
            let expr = format!("({CSS_QUERY_FN}).call(document, {sel_json})");
            self.conn()
                .send(
                    s,
                    "Runtime.evaluate",
                    json!({
                        "expression": expr,
                        "contextId": world,
                        "returnByValue": false,
                    }),
                )
                .await?
        };
        if let Some(details) = list_obj.get("exceptionDetails") {
            return Err(BrowserError::failed(format!(
                "invalid selector or query failed: {}",
                details["exception"]["description"].as_str().unwrap_or("query error")
            )));
        }
        let array_id = str_of(&list_obj["result"], "objectId").to_string();
        if array_id.is_empty() {
            return Ok(Vec::new());
        }
        let props = self
            .conn()
            .send(s, "Runtime.getProperties", json!({ "objectId": array_id, "ownProperties": true }))
            .await;
        let _ = self.conn().send(s, "Runtime.releaseObject", json!({ "objectId": array_id })).await;
        let props = props?;
        let mut obj_ids: Vec<(usize, String)> = Vec::new();
        if let Some(entries) = props["result"].as_array() {
            for entry in entries {
                let Some(idx) = entry.get("name").and_then(Value::as_str).and_then(|n| n.parse::<usize>().ok()) else {
                    continue;
                };
                if let Some(oid) = entry["value"].get("objectId").and_then(Value::as_str) {
                    obj_ids.push((idx, oid.to_string()));
                }
            }
        }
        obj_ids.sort_by_key(|(idx, _)| *idx);
        let redacted = self.sensitive_active(&tab).unwrap_or_default();
        let page = target_of(&tab.id, &frame_id, &frame);
        let mut out = Vec::with_capacity(obj_ids.len());
        for (_, oid) in obj_ids {
            let desc = self.conn().send(s, "DOM.describeNode", json!({ "objectId": oid })).await;
            let meta = self
                .conn()
                .send(
                    s,
                    "Runtime.callFunctionOn",
                    json!({
                        "objectId": oid,
                        "functionDeclaration": CSS_META_FN,
                        "returnByValue": true,
                    }),
                )
                .await;
            let _ = self.conn().send(s, "Runtime.releaseObject", json!({ "objectId": oid })).await;
            let (Ok(desc), Ok(meta)) = (desc, meta) else {
                continue;
            };
            let Some(backend) = desc["node"].get("backendNodeId").and_then(Value::as_i64) else {
                continue;
            };
            let info = &meta["result"]["value"];
            let sensitive = redacted.contains(&backend) || info["sensitive"].as_bool().unwrap_or(false);
            let role = str_of(info, "role").to_string();
            let name = str_of(info, "name").to_string();
            let text = if sensitive {
                snapshot::HIDDEN.to_string()
            } else {
                str_of(info, "text").to_string()
            };
            let value = if sensitive {
                Some(snapshot::HIDDEN.to_string())
            } else {
                info.get("value").and_then(Value::as_str).map(str::to_string)
            };
            let label = if name.is_empty() {
                role.clone()
            } else {
                format!("{role} \"{name}\"")
            };
            let reference = self.give_ref_raw(&tab.id, &frame_id, &frame.loader, backend, label.clone());
            out.push(LocatedElement {
                reference,
                visible: info["visible"] == true,
                page: page.clone(),
                backend,
                role,
                name,
                value,
                text,
                label,
            });
        }
        Ok(out)
    }

    pub async fn element_text(&self, target: &ElementTarget) -> Result<String, BrowserError> {
        let (tab, _) = self.verify(&target.page)?;
        let _busy = tab.busy.lock().await;
        let (tab, frame) = self.verify(&target.page)?;
        if self.sensitive_active(&tab).is_some() || self.has_active_sensitive() {
            return Err(BrowserError::failed(
                "Observing the page is blocked during a sensitive sign-in step.",
            ));
        }
        let redacted = self.sensitive_active(&tab).unwrap_or_default();
        if redacted.contains(&target.backend) {
            return Ok(snapshot::HIDDEN.to_string());
        }
        let val = self.call_on(&target.page.frame, &frame, target.backend, CSS_TEXT_FN, Vec::new()).await?;
        Ok(val.as_str().unwrap_or("").to_string())
    }

    async fn resolve_query_scope(
        &self,
        tab: Option<&str>,
        frame_ref: Option<&str>,
        root_ref: Option<&str>,
    ) -> Result<(Arc<Tab>, String, Frame, Option<i64>), BrowserError> {
        if let Some(root) = root_ref {
            let el = self.element(root).await?;
            let (tab, frame) = self.verify(&el.page)?;
            return Ok((tab, el.page.frame, frame, Some(el.backend)));
        }
        if let Some(fref) = frame_ref {
            let (tab, frame_id, frame) = self.iframe_content(fref).await?;
            return Ok((tab, frame_id, frame, None));
        }
        let tab = self.resolve_tab(tab)?;
        let (frame_id, frame) = self.main_frame(&tab)?;
        Ok((tab, frame_id, frame, None))
    }

    fn write_feedback(&self, tab: &Tab, since: Instant, summary: &mut String) -> Option<&'static str> {
        if self.sensitive_active(tab).is_some() {
            return None;
        }
        let mut state = tab.state.lock();
        if let Some((network, observed)) = state.network_summary(since) {
            summary.push('\n');
            summary.push_str(&network);
            if observed {
                return Some("response_received");
            }
        }
        if state.last_write.is_some_and(|at| at >= since) {
            summary.push_str("\nWrite outcome unknown. Check the record before any retry. Do not resubmit.");
            return Some("unknown");
        }
        None
    }

    /// Runs a script in the page's own world, on the page the call was approved for (§7.6),
    /// and reports its value and what changed. The value is page content.
    pub async fn eval(&self, page: &PageTarget, expression: &str) -> Result<Report, BrowserError> {
        let (tab, _) = self.verify(page)?;
        let _busy = tab.busy.lock().await;
        let (tab, frame) = self.verify(page)?;
        self.require_agent_control(&tab)?;
        if self.sensitive_active(&tab).is_some() || self.has_active_sensitive() {
            return Err(BrowserError::failed(
                "Running scripts is blocked during a sensitive sign-in step until the page navigates away or the step is cancelled.",
            ));
        }
        let before = match self.last.lock().get(&(tab.id.clone(), page.frame.clone())) {
            Some((loader, lines)) if *loader == frame.loader => Some(lines.clone()),
            _ => None,
        };
        let before = match before {
            Some(lines) => lines,
            None => self.fresh_tree(&tab, &page.frame, &frame).await,
        };
        let main_before = self.main_loader(&tab);
        let since = Instant::now();
        let timeout = self.options.action_timeout;
        self.hold_file_chooser(&tab, true).await;
        // No contextId: the main world of the session's top frame, which is the approved one.
        let sent = self
            .conn()
            .send_with_timeout(
                Some(&frame.session),
                "Runtime.evaluate",
                json!({
                    "expression": expression,
                    "returnByValue": true,
                    "awaitPromise": true,
                    "userGesture": true,
                    "timeout": timeout.as_millis() as u64,
                }),
                timeout + Duration::from_secs(1),
            )
            .await;
        self.hold_file_chooser(&tab, false).await;
        let result = match sent {
            Ok(result) => result,
            Err(CdpError::Timeout { .. }) => {
                return Err(BrowserError::failed(
                    "The script did not finish in time; it may have changed the page. Take a snapshot.",
                ));
            }
            Err(err) => return Err(err.into()),
        };
        let origin = url_origin(&frame.url);
        if let Some(details) = result.get("exceptionDetails") {
            let text = details["exception"]["description"]
                .as_str()
                .or_else(|| details["text"].as_str())
                .unwrap_or("an exception");
            return Err(BrowserError::Failed(format!(
                "The script threw; it may have changed the page before that. Take a snapshot.\n{}",
                snapshot::wrap_page_content(&origin, &cut(text, 4_000, ""))
            )));
        }
        let value = &result["result"];
        let shown = match value.get("value") {
            Some(v) => serde_json::to_string_pretty(v).unwrap_or_default(),
            None => value["description"].as_str().unwrap_or("undefined").to_string(),
        };
        let mut summary = format!(
            "Ran the script. Its value:\n{}",
            snapshot::wrap_page_content(&origin, &cut(&shown, 20_000, "The value was cut."))
        );
        let dispatched = Instant::now();
        self.settle(&tab, main_before.clone(), since).await;
        let write = self.write_feedback(&tab, since, &mut summary);
        let changes = if self.main_loader(&tab) != main_before {
            None
        } else {
            Some((page.frame.clone(), frame, before))
        };
        let mut report = self.report(&tab, changes, &summary).await?;
        report.write_observed = write == Some("response_received");
        report.observation.write = write;
        report.observation.verification_ms = Some(dispatched.elapsed().as_millis() as u64);
        Ok(report)
    }

    /// While the agent acts, a file chooser the page opens goes no further than this tab: on
    /// the person's screen it would take over the window. Only around the agent's own actions,
    /// as the person clicking in the same tab expects the real one. On the way out, says if the
    /// page asked for one.
    async fn hold_file_chooser(&self, tab: &Tab, on: bool) {
        if on {
            tab.state.lock().file_chooser = None;
        }
        // Waited for: it must reach the page before the click does.
        let _ = self
            .conn()
            .send(Some(tab.session.as_str()), "Page.setInterceptFileChooserDialog", json!({ "enabled": on }))
            .await;
        if !on {
            let mut state = tab.state.lock();
            if state.file_chooser.take().is_some() {
                state.note("The page opened a file chooser, which was not shown. Use upload with the ref of the file input or its button.".into());
            }
        }
    }

    async fn perform(&self, action: &Action, place: &Place, tab: &Arc<Tab>, cancel: &CancellationToken, dispatch: &mut Dispatch<'_>) -> Result<String, BrowserError> {
        match (action, place) {
            (Action::Scroll { dx, dy }, Place::Page(_)) => {
                let (x, y) = self.viewport_center(tab).await?;
                dispatch.sent = true;
                self.wheel(tab, x, y, *dx, *dy).await?;
                Ok(format!("Scrolled the page by ({dx}, {dy})."))
            }
            (Action::Press(keys), Place::Page(_)) => {
                self.press(tab, keys, cancel, place.page(), dispatch).await?;
                Ok(format!("Pressed {keys}."))
            }
            (Action::Type(text), Place::Page(page)) => {
                self.verify(page)?;
                self.type_text(tab, text, cancel, page, dispatch).await?;
                Ok(format!("Typed {} characters.", text.chars().count()))
            }
            (_, Place::Page(_)) => Err(BrowserError::failed(format!(
                "{} needs a ref or coordinates",
                action.verb()
            ))),
            (Action::Click | Action::DoubleClick | Action::Hover, Place::Point { page, x, y }) => {
                self.verify(page)?;
                self.mouse(tab, action, *x, *y, place, dispatch).await?;
                Ok(format!("{} at ({x}, {y}).", capitalized(action.verb())))
            }
            (Action::Scroll { dx, dy }, Place::Point { page, x, y }) => {
                self.verify(page)?;
                dispatch.sent = true;
                self.wheel(tab, *x, *y, *dx, *dy).await?;
                Ok(format!("Scrolled at ({x}, {y})."))
            }
            (_, Place::Point { .. }) => Err(BrowserError::failed(format!(
                "{} needs a ref, not coordinates",
                action.verb()
            ))),
            (action, Place::Element(element)) => self.on_element(action, element, tab, cancel, dispatch).await,
        }
    }

    async fn focus_element(&self, element: &ElementTarget, frame: &Frame, event: &str) -> Result<(), BrowserError> {
        self.conn().send(Some(&frame.session), "DOM.focus", json!({ "backendNodeId": element.backend })).await?;
        let focused = self.call_on(&element.page.frame, frame, element.backend, READY_SCRIPT, vec![json!(event)]).await?;
        if focused != true {
            return Err(BrowserError::failed("Focus moved to another element. No keys were sent."));
        }
        Ok(())
    }

    async fn on_element(&self, action: &Action, element: &ElementTarget, tab: &Arc<Tab>, cancel: &CancellationToken, dispatch: &mut Dispatch<'_>) -> Result<String, BrowserError> {
        let (_, frame) = self.verify(&element.page)?;
        let frame_id = element.page.frame.as_str();
        let label = &element.label;
        let s = Some(frame.session.as_str());
        match action {
            Action::Click | Action::DoubleClick | Action::Hover => {
                let (x, y) = if matches!(action, Action::Hover) {
                    let (watch, point) = futures::join!(
                        self.call_on(frame_id, &frame, element.backend, READY_SCRIPT, vec![json!("mouseover")]),
                        self.clickable_point(tab, element),
                    );
                    if watch? != true { return Err(BrowserError::failed("The hover target is detached.")); }
                    point?
                } else {
                    // Both checks must succeed before any pointer input is sent.
                    let (popup, point) = futures::join!(
                        self.refuse_native_popup(frame_id, &frame, element),
                        self.clickable_point(tab, element),
                    );
                    popup?;
                    point?
                };
                self.verify(&element.page)?;
                self.mouse(tab, action, x, y, &Place::Element(element.clone()), dispatch).await?;
                Ok(format!("{} {label}.", past(action)))
            }
            Action::Check(want) => {
                let state = self
                    .call_on(frame_id, &frame, element.backend, CHECKED_SCRIPT, vec![])
                    .await?;
                if !state.is_boolean() {
                    return Err(BrowserError::failed("This element has no checked state. Nothing was clicked."));
                }
                if state.as_bool() == Some(*want) {
                    return Ok(format!("{label} was already {}.", if *want { "checked" } else { "unchecked" }));
                }
                let (x, y) = self.clickable_point(tab, element).await?;
                self.verify(&element.page)?;
                self.mouse(tab, &Action::Click, x, y, &Place::Element(element.clone()), dispatch).await?;
                let uncertain = || BrowserError::failed("Click sent, but the result could not be verified. Inspect the page before retrying.");
                self.verify(&element.page).map_err(|_| uncertain())?;
                let checked = self.call_on(frame_id, &frame, element.backend, CHECKED_SCRIPT, vec![])
                    .await.map_err(|_| uncertain())?;
                if checked.as_bool() != Some(*want) {
                    return Err(BrowserError::failed("Click sent, but the requested checked state was not observed. Inspect before retrying."));
                }
                Ok(format!("{} {label}.", if *want { "Checked" } else { "Unchecked" }))
            }
            Action::Fill(text) => {
                // Submit scroll before resolving the field. SELECT_ALL_SCRIPT verifies focus.
                let (_, prepared) = futures::join!(
                    self.conn().send(s, "DOM.scrollIntoViewIfNeeded", json!({ "backendNodeId": element.backend })),
                    self.call_on(frame_id, &frame, element.backend, SELECT_ALL_SCRIPT, vec![]),
                );
                let prepared = prepared?;
                if let Some(problem) = prepared.as_str().filter(|p| *p != "ok") {
                    return Err(BrowserError::failed(format!("cannot fill {label}: {problem}")));
                }
                self.verify(&element.page)?;
                self.check_target(&Place::Page(element.page.clone()), "input", None).await?;
                dispatch.sent = true;
                if text.is_empty() {
                    self.key(tab, &input::key_for("Delete").expect("a named key"), 0).await?;
                } else {
                    self.conn()
                        .send(Some(&tab.session), "Input.insertText", json!({ "text": text }))
                        .await?;
                }
                let uncertain = || BrowserError::failed("Input sent, but the result could not be verified. Inspect the page before retrying.");
                self.verify(&element.page).map_err(|_| uncertain())?;
                let matched = self.call_on(frame_id, &frame, element.backend, FILL_MATCHES, vec![json!(text)])
                    .await.map_err(|_| uncertain())?;
                if matched != true {
                    return Err(BrowserError::failed("Input sent, but the field value differs. Check for formatting or validation before retrying."));
                }
                Ok(format!("Filled {label}."))
            }
            Action::Type(text) => {
                self.focus_element(element, &frame, "input").await?;
                self.verify(&element.page)?;
                self.type_text(tab, text, cancel, &element.page, dispatch).await?;
                Ok(format!("Typed {} characters into {label}.", text.chars().count()))
            }
            Action::Press(keys) => {
                self.focus_element(element, &frame, if keys == "Enter" { "keydown" } else { "focus" }).await?;
                self.verify(&element.page)?;
                self.press(tab, keys, cancel, &element.page, dispatch).await?;
                Ok(format!("Pressed {keys} on {label}."))
            }
            Action::Select(values) => {
                dispatch.sent = true;
                let result = self
                    .call_on(frame_id, &frame, element.backend, SELECT_SCRIPT, vec![json!(values)])
                    .await?;
                if let Some(error) = result.get("error").and_then(Value::as_str) {
                    // SELECT_SCRIPT returns validation errors before changing any option.
                    dispatch.sent = false;
                    return Err(BrowserError::failed(format!("cannot select in {label}: {error}")));
                }
                let chosen: Vec<String> = result["selected"]
                    .as_array()
                    .map(|a| a.iter().filter_map(Value::as_str).map(String::from).collect())
                    .unwrap_or_default();
                Ok(format!("Selected {} in {label}.", chosen.join(", ")))
            }
            Action::Scroll { dx, dy } => {
                dispatch.sent = true;
                self.conn()
                    .send(s, "DOM.scrollIntoViewIfNeeded", json!({ "backendNodeId": element.backend }))
                    .await?;
                if *dx != 0.0 || *dy != 0.0 {
                    let (x, y) = self.clickable_point(tab, element).await?;
                    self.wheel(tab, x, y, *dx, *dy).await?;
                }
                Ok(format!("Scrolled {label}."))
            }
            Action::Upload(paths) => {
                let files: Vec<String> = paths.iter().map(|p| p.display().to_string()).collect();
                let input = self.file_input(element, &frame, false).await?;
                if let Some(object) = input["objectId"].as_str() {
                    let result = async {
                        self.verify(&element.page)?;
                        dispatch.sent = true;
                        self.conn().send(s, "DOM.setFileInputFiles", json!({ "files": files, "objectId": object })).await?;
                        Ok::<_, BrowserError>(())
                    }.await;
                    self.browser.conn.post(s, "Runtime.releaseObject", json!({ "objectId": object }));
                    result?;
                } else {
                    self.upload_through_chooser(tab, element, &files, dispatch).await?;
                }
                Ok(format!("Uploaded {} file(s) to {label}.", files.len()))
            }
        }
    }

    /// No scrolling, focus or pointer input before approval. A chooser button
    /// outside the viewport can only be hit-tested after scrolling in perform().
    pub async fn check_upload(&self, element: &ElementTarget) -> Result<(), BrowserError> {
        let (tab, frame) = self.verify_action(&element.page)?;
        let probe = self.file_input(element, &frame, true).await?;
        if probe["value"]["chooserInView"] == true {
            self.verified_point(&tab, element, &frame).await?;
        }
        Ok(())
    }

    async fn file_input(&self, element: &ElementTarget, frame: &Frame, probe: bool) -> Result<Value, BrowserError> {
        let input = self.call_on_raw(&element.page.frame, frame, element.backend, FILE_INPUT_SCRIPT, vec![json!(probe)], probe).await?;
        if let Some(problem) = input["value"].as_str() {
            return Err(BrowserError::failed(format!("Cannot upload to {}: {problem}", element.label)));
        }
        Ok(input)
    }

    /// A real click on these opens a menu or panel of the browser's own, above every window on
    /// the person's screen, and no tool can answer it. So they are not clicked.
    async fn refuse_native_popup(&self, frame_id: &str, frame: &Frame, element: &ElementTarget) -> Result<(), BrowserError> {
        let kind = self.call_on(frame_id, frame, element.backend, NATIVE_POPUP_SCRIPT, vec![]).await?;
        let label = &element.label;
        match kind.as_str() {
            Some("select") => Err(BrowserError::failed(format!(
                "{label} is a dropdown, so it was not clicked: its menu would cover the user's screen. Use select with the option's value or label."
            ))),
            Some("color") => Err(BrowserError::failed(format!(
                "{label} is a color picker, so it was not clicked: its panel would cover the user's screen. Set its value with browser_eval."
            ))),
            _ => Ok(()),
        }
    }

    async fn upload_through_chooser(&self, tab: &Arc<Tab>, element: &ElementTarget, files: &[String], dispatch: &mut Dispatch<'_>) -> Result<(), BrowserError> {
        let session = Some(tab.session.as_str());
        tab.state.lock().file_chooser = None;
        self.conn()
            .send(session, "Page.setInterceptFileChooserDialog", json!({ "enabled": true }))
            .await?;
        let result = async {
            let (x, y) = self.clickable_point(tab, element).await?;
            self.verify(&element.page)?;
            self.mouse(tab, &Action::Click, x, y, &Place::Element(element.clone()), dispatch).await?;
            let opened = self
                .wait_for(tab, Duration::from_secs(3), |state| state.file_chooser.is_some())
                .await;
            let chooser = tab.state.lock().file_chooser.take();
            match (opened, chooser) {
                (true, Some(backend)) => {
                    self.conn()
                        .send(session, "DOM.setFileInputFiles", json!({ "files": files, "backendNodeId": backend }))
                        .await?;
                    Ok(())
                }
                _ => Err(BrowserError::failed(format!(
                    "clicking {} opened no file chooser; use the ref of the file input",
                    element.label
                ))),
            }
        }
        .await;
        let _ = self
            .conn()
            .send(session, "Page.setInterceptFileChooserDialog", json!({ "enabled": false }))
            .await;
        result
    }

    /// A verified point in the tab's viewport after scrolling the element into view (D-167).
    async fn clickable_point(&self, tab: &Tab, element: &ElementTarget) -> Result<(f64, f64), BrowserError> {
        let (_, frame) = self.verify(&element.page)?;
        let s = Some(frame.session.as_str());
        let backend = element.backend;
        let _ = self
            .conn()
            .send(s, "DOM.scrollIntoViewIfNeeded", json!({ "backendNodeId": backend }))
            .await;
        self.verify(&element.page)?;
        self.verified_point(tab, element, &frame).await
    }

    // Recheck after hover without scrolling a second time, which could move the target.
    async fn verified_point(&self, tab: &Tab, element: &ElementTarget, frame: &Frame) -> Result<(f64, f64), BrowserError> {
        let s = Some(frame.session.as_str());
        let backend = element.backend;
        let (quads, metrics) = futures::join!(
            self.conn().send(s, "DOM.getContentQuads", json!({ "backendNodeId": backend })),
            self.conn().send(s, "Page.getLayoutMetrics", json!({})),
        );
        let quads = quads.map_err(|_| BrowserError::failed(format!("{} is not visible on the page", element.label)))?;
        let points = quads["quads"]
            .as_array()
            .into_iter()
            .flatten()
            .filter_map(quad_points)
            .next()
            .ok_or_else(|| BrowserError::failed(format!("{} is not visible on the page", element.label)))?;
        let metrics = metrics?;
        let mut cover = None;
        // Probe without moving the pointer. Repeating the same hit tests after
        // hover must still yield the same point before a press is allowed.
        for (x, y) in points {
            let hit = self.hit_with_metrics(&frame.session, x, y, &metrics).await?;
            let top = hit.get("backendNodeId").and_then(Value::as_i64)
                .ok_or_else(|| BrowserError::failed("Could not verify the click target. Take a new snapshot."))?;
            if top == backend || self.contains(&element.page.frame, frame, backend, top).await? {
                let (ox, oy) = self.frame_offset(tab, &element.page.frame).await?;
                return Ok((x + ox, y + oy));
            }
            cover.get_or_insert(top);
        }
        let what = self.describe(frame, cover.expect("the center was tested")).await;
        let (x, y) = points[0];
        Err(BrowserError::failed(format!(
            "{} is covered by {what} at ({}, {}); nothing was clicked. Close or scroll past what covers it, then take a snapshot.",
            element.label, x.round(), y.round()
        )))
    }

    /// Where an out-of-process frame's viewport sits in the tab's: quads in such a frame are
    /// relative to its own viewport, while input goes to the tab.
    async fn frame_offset(&self, tab: &Tab, frame_id: &str) -> Result<(f64, f64), BrowserError> {
        let (mut x, mut y) = (0.0, 0.0);
        let mut current = frame_id.to_string();
        for _ in 0..8 {
            let (frame, parent) = {
                let state = tab.state.lock();
                let Some(frame) = state.frames.get(&current).cloned() else { break };
                let parent = frame.parent.as_ref().and_then(|p| state.frames.get(p).cloned().map(|f| (p.clone(), f)));
                (frame, parent)
            };
            let Some((parent_id, parent)) = parent else { break };
            if frame.session != parent.session {
                let owner = self
                    .conn()
                    .send(Some(&parent.session), "DOM.getFrameOwner", json!({ "frameId": current }))
                    .await?;
                let box_model = self
                    .conn()
                    .send(Some(&parent.session), "DOM.getBoxModel", json!({ "backendNodeId": owner["backendNodeId"] }))
                    .await?;
                if let Some(content) = box_model["model"]["content"].as_array() {
                    x += content.first().and_then(Value::as_f64).unwrap_or(0.0);
                    y += content.get(1).and_then(Value::as_f64).unwrap_or(0.0);
                }
            }
            current = parent_id;
        }
        Ok((x, y))
    }

    async fn contains(&self, frame_id: &str, frame: &Frame, outer: i64, inner: i64) -> Result<bool, BrowserError> {
        let world = self.world(frame_id, frame).await?;
        let s = Some(frame.session.as_str());
        let resolved = self
            .conn()
            .send(s, "DOM.resolveNode", json!({ "backendNodeId": inner, "executionContextId": world }))
            .await;
        let Ok(resolved) = resolved else {
            // In another frame: not ours.
            return Ok(false);
        };
        let inner_object = str_of(&resolved["object"], "objectId").to_string();
        let outer_resolved = self
            .conn()
            .send(s, "DOM.resolveNode", json!({ "backendNodeId": outer, "executionContextId": world }))
            .await?;
        let outer_object = str_of(&outer_resolved["object"], "objectId").to_string();
        let checked = self
            .conn()
            .send(
                s,
                "Runtime.callFunctionOn",
                json!({
                    "objectId": outer_object,
                    "functionDeclaration": r#"function(n){
                        for(let x=n;x;x=x.parentNode||x.host){
                            if(x===this || (x instanceof HTMLLabelElement && x.control===this)) return true;
                            if(x.matches?.('a[href],button,input,select,textarea,[role=button]')) return false;
                        }
                        return false
                    }"#,
                    "arguments": [{ "objectId": inner_object }],
                    "returnByValue": true,
                }),
            )
            .await?;
        let _ = self.conn().send(s, "Runtime.releaseObject", json!({ "objectId": inner_object })).await;
        let _ = self.conn().send(s, "Runtime.releaseObject", json!({ "objectId": outer_object })).await;
        Ok(checked["result"]["value"].as_bool().unwrap_or(false))
    }

    /// `div#cookie-banner "Accept all cookies"`, for a covering element.
    async fn describe(&self, frame: &Frame, backend: i64) -> String {
        let node = self
            .conn()
            .send(Some(&frame.session), "DOM.describeNode", json!({ "backendNodeId": backend }))
            .await;
        let Ok(node) = node else {
            return "another element".into();
        };
        let node = &node["node"];
        let mut out = str_of(node, "localName").to_string();
        if let Some(attrs) = node["attributes"].as_array() {
            for pair in attrs.chunks(2) {
                if let [key, value] = pair {
                    match key.as_str() {
                        Some("id") => out.push_str(&format!("#{}", value.as_str().unwrap_or(""))),
                        Some("class") => {
                            for class in value.as_str().unwrap_or("").split_whitespace().take(2) {
                                out.push_str(&format!(".{class}"));
                            }
                        }
                        _ => {}
                    }
                }
            }
        }
        if out.is_empty() { "another element".into() } else { out }
    }

    async fn mouse(&self, tab: &Tab, action: &Action, x: f64, y: f64, place: &Place, dispatch: &mut Dispatch<'_>) -> Result<(), BrowserError> {
        let s = Some(tab.session.as_str());
        let event = |kind: &str, count: i64| {
            json!({ "type": kind, "x": x, "y": y, "button": if kind == "mouseMoved" { "none" } else { "left" }, "clickCount": count })
        };
        dispatch.sent |= matches!(action, Action::Hover);
        self.conn().send(s, "Input.dispatchMouseEvent", event("mouseMoved", 0)).await?;
        if matches!(action, Action::Hover) {
            return Ok(());
        }
        let clicks = if matches!(action, Action::DoubleClick) { 2 } else { 1 };
        for count in 1..=clicks {
            // Hover handlers can move or replace a control before the press.
            if let Place::Element(element) = place {
                let (_, frame) = self.verify(&element.page)?;
                let ready = self.call_on(&element.page.frame, &frame, element.backend, READY_SCRIPT, vec![]).await?;
                if ready != true {
                    return Err(BrowserError::failed("Target disabled, detached or moving. Check the page before continuing."));
                }
                let (cx, cy) = self.verified_point(tab, element, &frame).await?;
                if (cx.round(), cy.round()) != (x.round(), y.round()) {
                    return Err(BrowserError::failed("Target moved after hover. Check the page before continuing."));
                }
                self.verify(&element.page)?;
            }
            // Hover can also change the same button's meaning without moving it.
            self.check_target(place, "click", dispatch.confirmation).await?;
            if clicks > 1 && dispatch.confirmation.is_some() {
                return Err(BrowserError::failed("Use a single click for an action that requires confirmation."));
            }
            dispatch.sent = true;
            let pressed = self.conn().send(s, "Input.dispatchMouseEvent", event("mousePressed", count)).await;
            let released = self.conn().send(s, "Input.dispatchMouseEvent", event("mouseReleased", count)).await;
            pressed?;
            released?;
        }
        Ok(())
    }

    async fn wheel(&self, tab: &Tab, x: f64, y: f64, dx: f64, dy: f64) -> Result<(), BrowserError> {
        self.conn()
            .send(
                Some(&tab.session),
                "Input.dispatchMouseEvent",
                json!({ "type": "mouseWheel", "x": x, "y": y, "deltaX": dx, "deltaY": dy }),
            )
            .await?;
        Ok(())
    }

    async fn viewport_center(&self, tab: &Tab) -> Result<(f64, f64), BrowserError> {
        let metrics = self.conn().send(Some(&tab.session), "Page.getLayoutMetrics", json!({})).await?;
        let viewport = &metrics["cssLayoutViewport"];
        let w = viewport["clientWidth"].as_f64().unwrap_or(800.0);
        let h = viewport["clientHeight"].as_f64().unwrap_or(600.0);
        Ok((w / 2.0, h / 2.0))
    }

    async fn key(&self, tab: &Tab, key: &input::Key, modifiers: i64) -> Result<(), BrowserError> {
        let s = Some(tab.session.as_str());
        let down = self.conn().send(s, "Input.dispatchKeyEvent", input::key_event("keyDown", key, modifiers)).await;
        let up = self.conn().send(s, "Input.dispatchKeyEvent", input::key_event("keyUp", key, modifiers)).await;
        down?;
        up?;
        Ok(())
    }

    /// Key by key, for fields that listen to key events. Stops at once when cancelled, and
    /// says how much was sent (D-184).
    async fn type_text(&self, tab: &Tab, text: &str, cancel: &CancellationToken, page: &PageTarget, dispatch: &mut Dispatch<'_>) -> Result<(), BrowserError> {
        let total = text.chars().count();
        for (sent, c) in text.chars().enumerate() {
            if cancel.is_cancelled() {
                return Err(partly_sent(sent, total));
            }
            let mode = match c { '\n' | '\r' => "enter", ' ' => "space", _ => "input" };
            self.check_target(&Place::Page(page.clone()), mode, None).await?;
            let key = input::char_key(c);
            dispatch.sent = true;
            let result = if key.code.is_empty() {
                // Characters without a key of their own are inserted as text.
                self.conn()
                    .send(Some(&tab.session), "Input.insertText", json!({ "text": c.to_string() }))
                    .await
                    .map(|_| ())
                    .map_err(BrowserError::from)
            } else {
                self.key(tab, &key, 0).await
            };
            if let Err(err) = result {
                return Err(if sent == 0 { err } else { partly_sent(sent, total) });
            }
        }
        Ok(())
    }

    /// Presses keys separated by spaces, each a chord such as `Control+a`. Modifiers held
    /// are released whatever happens.
    async fn press(&self, tab: &Tab, keys: &str, cancel: &CancellationToken, page: &PageTarget, dispatch: &mut Dispatch<'_>) -> Result<(), BrowserError> {
        let chords = keys
            .split_whitespace()
            .map(input::parse_chord)
            .collect::<Result<Vec<_>, _>>()
            .map_err(BrowserError::Failed)?;
        if chords.is_empty() {
            return Err(BrowserError::failed("no key to press"));
        }
        let s = Some(tab.session.as_str());
        for chord in chords {
            if cancel.is_cancelled() {
                return Err(BrowserError::failed("Cancelled before every key was pressed."));
            }
            let mode = match chord.key.code.as_str() { "Enter" => "enter", "Space" => "space", _ => "input" };
            self.check_target(&Place::Page(page.clone()), mode, dispatch.confirmation.take()).await?;
            dispatch.sent = true;
            let mut held = 0;
            let mut pressed = Vec::new();
            let mut result = Ok(());
            for modifier in &chord.modifiers {
                held |= input::modifier_bits(std::slice::from_ref(modifier));
                result = self
                    .conn()
                    .send(s, "Input.dispatchKeyEvent", input::key_event("keyDown", modifier, held))
                    .await
                    .map(|_| ());
                pressed.push(modifier.clone());
                if result.is_err() {
                    break;
                }
            }
            if result.is_ok() {
                result = self.key(tab, &chord.key, held).await.map_err(|_| CdpError::Closed);
            }
            for modifier in pressed.iter().rev() {
                held &= !input::modifier_bits(std::slice::from_ref(modifier));
                let _ = self
                    .conn()
                    .send(s, "Input.dispatchKeyEvent", input::key_event("keyUp", modifier, held))
                    .await;
            }
            result?;
        }
        Ok(())
    }

    // ---- Remote Live View (Screencast + Input) ----

    /// Starts streaming JPEG frames from `tab` (or the current tab) for remote interactive takeover.
    /// Returns `(lease, initial_url, initial_title, frame_receiver)`.
    pub async fn start_live_view(
        &self,
        tab: Option<&str>,
        max_width: u32,
        max_height: u32,
        quality: u8,
    ) -> Result<(LiveLease, String, String, tokio::sync::mpsc::Receiver<crate::router::ScreencastFrame>), BrowserError> {
        let tab = self.resolve_tab(tab)?;
        let _busy = tab.busy.lock().await;
        self.require_agent_control(&tab)?;
        if self.sensitive_active(&tab).is_some() {
            return Err(BrowserError::failed(
                "Live View cannot start while a sensitive sign-in card is active on this tab.",
            ));
        }
        self.activate(&tab).await;
        let (tx, rx) = tokio::sync::mpsc::channel(2);
        // Register before starting so even the first static frame is delivered. A cancelled
        // RPC must release isolation and stop Chrome even if its response never arrived.
        struct Starting<'a>(&'a BrowserSession, &'a str);
        impl Drop for Starting<'_> {
            fn drop(&mut self) {
                self.0.browser.router.clear_screencast(self.1);
                self.0.browser.conn.post(Some(self.1), "Page.stopScreencast", json!({}));
            }
        }
        let lease = LiveLease { tab: tab.id.clone(), stream: tx.downgrade() };
        self.browser.router.set_screencast(tab.session.clone(), tx);
        let starting = Starting(self, &tab.session);
        let params = json!({
            "format": "jpeg",
            "quality": quality.clamp(30, 95),
            "maxWidth": max_width.clamp(320, 1920),
            "maxHeight": max_height.clamp(240, 1440),
            "everyNthFrame": 1,
        });
        self.conn().send(Some(&tab.session), "Page.startScreencast", params).await?;
        std::mem::forget(starting);
        let (url, title) = {
            let s = tab.state.lock();
            (s.url.clone(), s.title.clone())
        };
        Ok((lease, url, title, rx))
    }

    /// Stops an active Live View stream on `tab` and releases the observation isolation lock.
    pub async fn stop_live_view(&self, lease: &LiveLease) {
        let Ok(tab) = self.tab(lease.tab()) else {
            return;
        };
        let _busy = tab.busy.lock().await;
        if !self.browser.router.owns_screencast(&tab.session, &lease.stream) {
            return;
        }
        // The CDP reader delivers command responses separately from queued events. Keep
        // isolation until stop responds and discard late delivery of pre-handoff logs.
        struct Handoff<'a>(&'a BrowserSession, &'a Tab);
        impl Drop for Handoff<'_> {
            fn drop(&mut self) {
                let tab = self.1;
                self.0.last.lock().retain(|(id, _), _| id != &tab.id);
                {
                    let mut state = tab.state.lock();
                    state.console_since = Some(Instant::now());
                    state.console.clear();
                    state.notes.clear();
                    state.unchanged_loader = None;
                    state.controls = Default::default();
                }
                self.0.browser.router.clear_screencast(&tab.session);
            }
        }
        let _handoff = Handoff(self, &tab);
        let _ = self
            .conn()
            .send_with_timeout(Some(&tab.session), "Page.stopScreencast", json!({}), Duration::from_secs(2))
            .await;
        // Stopping capture is acknowledged by the browser process. Round-trip through the
        // renderer too, so console events from the last input arrive before Handoff drops.
        let _ = self
            .conn()
            .send_with_timeout(Some(&tab.session), "Runtime.evaluate", json!({ "expression": "void 0" }), Duration::from_secs(2))
            .await;
    }

    /// Dispatches one remote user mouse, wheel, or keyboard event into an active Live View tab.
    pub async fn dispatch_live_input(&self, lease: &LiveLease, event: LiveInput) -> Result<(), BrowserError> {
        let tab = self.tab(lease.tab())?;
        let _busy = tab.busy.lock().await;
        if !self.browser.router.owns_screencast(&tab.session, &lease.stream) {
            return Err(BrowserError::failed("Live View is not active on this tab."));
        }
        let s = Some(tab.session.as_str());
        match event {
            LiveInput::MouseDown { x, y, button, click_count } => {
                self.conn()
                    .send(
                        s,
                        "Input.dispatchMouseEvent",
                        json!({
                            "type": "mousePressed",
                            "x": x,
                            "y": y,
                            "button": button,
                            "clickCount": click_count.max(1),
                        }),
                    )
                    .await?;
            }
            LiveInput::MouseUp { x, y, button, click_count } => {
                self.conn()
                    .send(
                        s,
                        "Input.dispatchMouseEvent",
                        json!({
                            "type": "mouseReleased",
                            "x": x,
                            "y": y,
                            "button": button,
                            "clickCount": click_count.max(1),
                        }),
                    )
                    .await?;
            }
            LiveInput::MouseMove { x, y } => {
                self.conn()
                    .send(
                        s,
                        "Input.dispatchMouseEvent",
                        json!({ "type": "mouseMoved", "x": x, "y": y }),
                    )
                    .await?;
            }
            LiveInput::Wheel { x, y, delta_x, delta_y } => {
                self.conn()
                    .send(
                        s,
                        "Input.dispatchMouseEvent",
                        json!({
                            "type": "mouseWheel",
                            "x": x,
                            "y": y,
                            "deltaX": delta_x,
                            "deltaY": delta_y,
                        }),
                    )
                    .await?;
            }
            LiveInput::KeyDown { key, code, text, modifiers } => {
                let mut params = json!({ "type": "keyDown", "key": key, "modifiers": modifiers });
                if let Some(code) = code {
                    params["code"] = json!(code);
                }
                if let Some(text) = text {
                    params["text"] = json!(text);
                }
                self.conn().send(s, "Input.dispatchKeyEvent", params).await?;
            }
            LiveInput::KeyUp { key, code, modifiers } => {
                let mut params = json!({ "type": "keyUp", "key": key, "modifiers": modifiers });
                if let Some(code) = code {
                    params["code"] = json!(code);
                }
                self.conn().send(s, "Input.dispatchKeyEvent", params).await?;
            }
            LiveInput::InsertText { text } => {
                self.conn()
                    .send(s, "Input.insertText", json!({ "text": text }))
                    .await?;
            }
        }
        Ok(())
    }

    // ---- Observing ----

    pub async fn screenshot(
        &self,
        tab: Option<&str>,
        full_page: bool,
        element: Option<&ElementTarget>,
    ) -> Result<(Vec<u8>, &'static str, Report), BrowserError> {
        let tab = match element {
            Some(element) => self.tab(&element.page.tab)?,
            None => self.resolve_tab(tab)?,
        };
        let _busy = tab.busy.lock().await;
        if self.sensitive_active(&tab).is_some() {
            return Err(BrowserError::failed(
                "Screenshots are blocked during a sensitive sign-in step until the page navigates away or the step is cancelled.",
            ));
        }
        self.activate(&tab).await;
        let s = Some(tab.session.as_str());
        // Element screenshots keep lossless PNG (sharp QR codes / CAPTCHAs / small controls);
        // viewport and full-page screenshots use JPEG quality 80 to cut bandwidth & vision tokens.
        let (mut params, mime_type) = if element.is_some() {
            (json!({ "format": "png" }), "image/png")
        } else {
            (json!({ "format": "jpeg", "quality": 80 }), "image/jpeg")
        };
        if let Some(element) = element {
            let (x, y, w, h) = self.element_box(&tab, element).await?;
            params["clip"] = json!({ "x": x, "y": y, "width": w, "height": h, "scale": 1 });
            params["captureBeyondViewport"] = json!(true);
        } else if full_page {
            let metrics = self.conn().send(s, "Page.getLayoutMetrics", json!({})).await?;
            let size = &metrics["cssContentSize"];
            let w = size["width"].as_f64().unwrap_or(800.0).min(2000.0);
            let h = size["height"].as_f64().unwrap_or(600.0).min(8000.0);
            params["clip"] = json!({ "x": 0, "y": 0, "width": w, "height": h, "scale": 1 });
            params["captureBeyondViewport"] = json!(true);
        }
        let shot = self.conn().send(s, "Page.captureScreenshot", params).await?;
        let bytes = base64::engine::general_purpose::STANDARD
            .decode(str_of(&shot, "data"))
            .map_err(|_| BrowserError::failed("the screenshot could not be read"))?;
        self.refresh(&tab).await;
        drop(_busy);
        let header = self.header(&tab);
        Ok((bytes, mime_type, self.finish(&tab, header)))
    }

    /// A low-resolution RGB grid for visual changes invisible in the accessibility tree.
    /// Only the worker retains its last sample, and only on explicit request.
    pub async fn visual_sample(&self, page: &PageTarget) -> Result<Value, BrowserError> {
        self.verify(page)?;
        let (jpeg, _, report) = self.screenshot(Some(&page.tab), false, None).await?;
        self.verify(page)?;
        let mut decoder = jpeg_decoder::Decoder::new(jpeg.as_slice());
        decoder.set_max_decoding_buffer_size(16 << 20);
        let invalid = |_| BrowserError::failed("Could not read the viewport image.");
        let (width, height) = decoder.scale(1, 1).map_err(invalid)?;
        let pixels = decoder.decode().map_err(invalid)?;
        if pixels.len() != width as usize * height as usize * 3 {
            return Err(BrowserError::failed("Expected an RGB viewport image."));
        }
        Ok(json!({ "tab": report.tab, "url": report.url, "width": width, "height": height, "pixels": pixels }))
    }

    async fn element_box(&self, tab: &Tab, element: &ElementTarget) -> Result<(f64, f64, f64, f64), BrowserError> {
        let (_, frame) = self.verify(&element.page)?;
        let s = Some(frame.session.as_str());
        let _ = self
            .conn()
            .send(s, "DOM.scrollIntoViewIfNeeded", json!({ "backendNodeId": element.backend }))
            .await;
        let model = self
            .conn()
            .send(s, "DOM.getBoxModel", json!({ "backendNodeId": element.backend }))
            .await
            .map_err(|_| BrowserError::failed(format!("{} is not visible", element.label)))?;
        let border: Vec<f64> = model["model"]["border"]
            .as_array()
            .map(|a| a.iter().filter_map(Value::as_f64).collect())
            .unwrap_or_default();
        if border.len() < 8 {
            return Err(BrowserError::failed(format!("{} is not visible", element.label)));
        }
        let xs = [border[0], border[2], border[4], border[6]];
        let ys = [border[1], border[3], border[5], border[7]];
        let (x0, x1) = (xs.iter().cloned().fold(f64::MAX, f64::min), xs.iter().cloned().fold(f64::MIN, f64::max));
        let (y0, y1) = (ys.iter().cloned().fold(f64::MAX, f64::min), ys.iter().cloned().fold(f64::MIN, f64::max));
        let (ox, oy) = self.frame_offset(tab, &element.page.frame).await?;
        // The clip is in page coordinates: add the scroll position.
        let metrics = self.conn().send(Some(&tab.session), "Page.getLayoutMetrics", json!({})).await?;
        let sx = metrics["cssVisualViewport"]["pageX"].as_f64().unwrap_or(0.0);
        let sy = metrics["cssVisualViewport"]["pageY"].as_f64().unwrap_or(0.0);
        Ok((x0 + ox + sx, y0 + oy + sy, (x1 - x0).max(1.0), (y1 - y0).max(1.0)))
    }

    /// Waits for text to appear or go, the URL to contain something, the network to be
    /// quiet, or a fixed time.
    pub async fn wait(&self, tab: Option<&str>, condition: &WaitFor, timeout: Duration) -> Result<Report, BrowserError> {
        let tab = self.resolve_tab(tab)?;
        let deadline = Instant::now() + timeout;
        let met = loop {
            let changed = tab.changed.notified();
            let remaining = deadline.saturating_duration_since(Instant::now());
            let mut delay = remaining.min(Duration::from_millis(200));
            if matches!(condition, WaitFor::Text(_) | WaitFor::TextGone(_) | WaitFor::Url(_))
                && self.sensitive_active(&tab).is_some()
            {
                return Err(BrowserError::failed("Reading the page is blocked during sensitive sign-in."));
            }
            let met = match condition {
                WaitFor::Time => false,
                WaitFor::Url(part) => tab.state.lock().url.contains(part.as_str()),
                WaitFor::NetworkIdle => {
                    let state = tab.state.lock();
                    if let Some(at) = state.network_at {
                        let quiet_in = NETWORK_QUIET.saturating_sub(at.elapsed());
                        if !quiet_in.is_zero() { delay = delay.min(quiet_in); }
                    }
                    !state.loading && state.network_idle(NETWORK_QUIET)
                }
                WaitFor::Text(text) | WaitFor::TextGone(text) => {
                    let want = matches!(condition, WaitFor::Text(_));
                    let result = self.wait_for_text(&tab, text, want, delay).await;
                    if self.sensitive_active(&tab).is_some() {
                        return Err(BrowserError::failed("Reading the page is blocked during sensitive sign-in."));
                    }
                    // A successful probe already waited in the document. A lost
                    // context is not evidence that the text disappeared.
                    if result.is_ok() { delay = Duration::ZERO; }
                    result.unwrap_or(false)
                }
            };
            if met {
                break true;
            }
            if tab.connection_dropped() {
                return Err(CdpError::Closed.into());
            }
            if tab.is_closed() {
                return Err(BrowserError::StaleRef("The tab closed while waiting.".into()));
            }
            let left = deadline.saturating_duration_since(Instant::now());
            if left.is_zero() {
                break false;
            }
            if !delay.is_zero() {
                let _ = tokio::time::timeout(left.min(delay), changed).await;
            }
        };
        self.refresh(&tab).await;
        let header = self.header(&tab);
        let what = match condition {
            WaitFor::Time => format!("Waited {:.1} s.", timeout.as_secs_f64()),
            _ if met => "The condition was met.".to_string(),
            _ => format!("The condition was not met within {:.1} s.", timeout.as_secs_f64()),
        };
        let mut report = self.finish(&tab, format!("{what}\n{header}"));
        report.observation.verification_ms = Some(timeout.saturating_sub(deadline.saturating_duration_since(Instant::now())).as_millis() as u64);
        if !met && !matches!(condition, WaitFor::Time) {
            report.observation.readiness = "timed_out";
        }
        Ok(report)
    }

    async fn wait_for_text(&self, tab: &Tab, text: &str, want: bool, delay: Duration) -> Result<bool, BrowserError> {
        let (frame_id, frame) = self.main_frame(tab)?;
        let world = self.world(&frame_id, &frame).await?;
        let result = self
            .conn()
            .send_with_timeout(
                Some(&frame.session),
                "Runtime.callFunctionOn",
                json!({
                    "executionContextId": world,
                    "functionDeclaration": WAIT_TEXT_SCRIPT,
                    "arguments": [{ "value": text }, { "value": want }, { "value": delay.as_millis() as u64 }],
                    "returnByValue": true,
                    "awaitPromise": true,
                }),
                delay + Duration::from_millis(100),
            )
            .await?;
        let same_document = tab.state.lock().main().is_some_and(|f| f.loader == frame.loader);
        Ok(same_document && result["result"]["value"] == true)
    }

    /// Console entries since the last read, optionally only `level` and worse.
    pub fn console(&self, tab: Option<&str>, min_level: Option<&str>, from_start: bool) -> Result<Report, BrowserError> {
        let tab = self.resolve_tab(tab)?;
        if self.sensitive_active(&tab).is_some() {
            return Err(BrowserError::failed(
                "Reading the browser console is blocked during a sensitive sign-in step until the page navigates away or the step is cancelled.",
            ));
        }
        let rank = |level: &str| match level {
            "error" => 3,
            "warning" => 2,
            "info" => 1,
            _ => 0,
        };
        let min = min_level.map(rank).unwrap_or(0);
        let (entries, origin) = {
            let mut state = tab.state.lock();
            let from = if from_start { 0 } else { state.console_read };
            let entries: Vec<String> = state
                .console
                .iter()
                .filter(|e| e.seq > from && rank(&e.level) >= min)
                .map(|e| format!("[{}] {}", e.level, e.text))
                .collect();
            state.console_read = state.console_seq;
            state.errors_reported = state.console_seq;
            (entries, url_origin(&state.url))
        };
        let shown = entries.len().min(200);
        let skipped = entries.len() - shown;
        let mut body = entries[skipped..].join("\n");
        if skipped > 0 {
            body = format!("({skipped} earlier messages left out)\n{body}");
        }
        let header = self.header(&tab);
        let text = if entries.is_empty() {
            format!("{header}\nNo new console messages.")
        } else {
            format!("{header}\n{}", snapshot::wrap_page_content(&origin, &body))
        };
        Ok(self.finish(&tab, text))
    }

    // ---- Results ----

    /// The title and URL as the browser has them now; the events that carry them may lag.
    async fn refresh(&self, tab: &Tab) {
        if let Ok(info) = self
            .conn()
            .send(None, "Target.getTargetInfo", json!({ "targetId": tab.target_id }))
            .await
        {
            let info = &info["targetInfo"];
            let mut state = tab.state.lock();
            state.title = str_of(info, "title").to_string();
            let url = str_of(info, "url");
            if !url.is_empty() {
                state.url = url.to_string();
            }
        }
    }

    /// `Page: <title> — <url> (tab 1 of 2)`.
    pub fn header(&self, tab: &Tab) -> String {
        let (url, title) = self.page_metadata(tab);
        let count = self.tabs().len();
        let title = snapshot::clean(&title);
        let page = if title.is_empty() { url } else { format!("\"{}\" {url}", title.replace('"', "'")) };
        format!("Page: {page} (tab {} of {count})", tab.id)
    }

    pub fn page_metadata(&self, tab: &Tab) -> (String, String) {
        let sensitive = self.sensitive_active(tab).is_some();
        let state = tab.state.lock();
        if sensitive {
            return (url_origin(&state.url), String::new());
        }
        (state.url.clone(), state.title.clone())
    }

    /// The result of a call that may have changed the page: what was done, where things
    /// stand, what happened on the side, and the snapshot's changes.
    async fn report(&self, tab: &Arc<Tab>, same_document: Option<(String, Frame, Arc<Vec<String>>)>, done: &str) -> Result<Report, BrowserError> {
        if tab.connection_dropped() {
            return Err(CdpError::Closed.into());
        }
        if tab.is_closed() {
            let why = tab.state.lock().closed.clone().unwrap_or_default();
            return Ok(Report {
                observation: Observation { readiness: "closed", ..Default::default() },
                write_observed: false,
                text: format!("{done}\nThe tab closed ({why})."),
                url: String::new(),
                title: String::new(),
                tab: tab.id.clone(),
            });
        }
        // The caller holds tab.busy through the action and its resulting snapshot.
        // Brief results leave the previous snapshot for the next full result to diff against.
        let mut refreshed = false;
        let mut first_content_ms = None;
        let body = if is_brief() {
            String::new()
        } else if same_document.is_some() {
            let before = self.main_loader(tab);
            let body = self.report_page(tab, same_document, &mut first_content_ms).await;
            // The renderer can commit during the snapshot, before its navigation events have
            // reached the router. Check the current loader before returning a same-document diff.
            let (document, ()) = futures::join!(
                self.conn().send(Some(&tab.session), "Page.getFrameTree", json!({})),
                self.refresh(tab),
            );
            let committed = document.as_ref().ok().and_then(|tree| tree["frameTree"]["frame"]["loaderId"].as_str());
            if committed.is_some_and(|current| Some(current) != before.as_deref()) {
                self.wait_for(tab, self.options.navigation_timeout, |state| {
                    !state.loading && state.main().is_some_and(|frame| Some(frame.loader.as_str()) != before.as_deref())
                })
                .await;
                self.report_page(tab, None, &mut first_content_ms).await
            } else {
                refreshed = true;
                body
            }
        } else {
            let (body, ()) = futures::join!(self.report_page(tab, None, &mut first_content_ms), self.refresh(tab));
            refreshed = true;
            body
        };
        if !refreshed { self.refresh(tab).await; }
        let text = format!("{done}\n{}{body}", self.header(tab));
        let mut report = self.finish(tab, text);
        report.observation.first_content_ms = first_content_ms;
        Ok(report)
    }

    fn path_hint(&self, tab: &Tab, report: &mut Report) {
        if self.sensitive_active(tab).is_some() { return; }
        let origin = url_origin(&report.url);
        if let Some(hint) = tab.state.lock().controls.hint(&origin)
        {
            report.text.push('\n');
            report.text.push_str(&hint);
        }
    }

    async fn report_page(
        &self, tab: &Tab, same_document: Option<(String, Frame, Arc<Vec<String>>)>, first_content_ms: &mut Option<u64>,
    ) -> String {
        if self.sensitive_active(tab).is_some() {
            return "\nPage observation remains blocked while sensitive sign-in fields stay on this document.".into();
        }
        if let Some((frame_id, frame, before)) = same_document {
            let still = tab.state.lock().frames.get(&frame_id).is_some_and(|f| f.loader == frame.loader);
            if still {
                let Ok(after) = self.tree(tab, &frame_id, &frame, None, 0).await else {
                    return "\nCould not observe the result. Verify the page before repeating the action.".into();
                };
                let changes = snapshot::diff(&before, &after, DIFF_LINES);
                self.last
                    .lock()
                    .insert((tab.id.clone(), frame_id), (frame.loader.clone(), Arc::new(after)));
                let mut state = tab.state.lock();
                let repeated = state.unchanged_loader.as_ref() == Some(&frame.loader);
                state.unchanged_loader = changes.is_none().then(|| frame.loader.clone());
                return match changes {
                    None if repeated => "\nNo visible change again. Check pending requests, errors or another tab before retrying. Avoid duplicate submissions.".into(),
                    Some(changes) => format!("\nChanges:\n{}", snapshot::wrap_page_content(&url_origin(&frame.url), &changes)),
                    None => "\nNo visible change. Verify the result before repeating a submission.".into(),
                };
            }
            if frame.parent.is_some() {
                return "\nThe frame navigated; take a snapshot to see it.".into();
            }
        }
        // A new document: the start of its snapshot.
        let Ok((frame_id, frame)) = self.main_frame(tab) else { return String::new() };
        let Ok(lines) = self.tree(tab, &frame_id, &frame, None, 0).await else {
            return "\nCould not observe the new page. Take a fresh snapshot.".into();
        };
        if lines.iter().any(|line| !line.trim().is_empty()) {
            *first_content_ms = tab.state.lock().navigation_start.take().map(|start| start.elapsed().as_millis() as u64);
        }
        let body = cut(
            &lines.join("\n"),
            NEW_PAGE_CHARS,
            "Use browser_snapshot with query or mode \"text\" to read further.",
        );
        self.last.lock().insert((tab.id.clone(), frame_id), (frame.loader.clone(), Arc::new(lines)));
        format!("\nSnapshot:\n{}", snapshot::wrap_page_content(&url_origin(&frame.url), &body))
    }

    /// Adds what happened on the side, then the page's details.
    fn finish(&self, tab: &Tab, mut text: String) -> Report {
        let (url, title) = self.page_metadata(tab);
        let (notes, errors) = if self.sensitive_active(tab).is_some() {
            (Vec::new(), 0)
        } else {
            let mut state = tab.state.lock();
            // A new tab, dialog or download is an extra outcome outside the
            // observed main document. Hand it back before another saved step.
            if !state.notes.is_empty() {
                state.controls = Default::default();
            }
            (std::mem::take(&mut state.notes), state.take_new_errors())
        };
        let mut side = Vec::new();
        if let Some(note) = self.pending_note.lock().take() {
            side.push(note);
        }
        // Notes quote the page (dialog text, URLs): they are page content too.
        if !notes.is_empty() {
            side.push(snapshot::wrap_page_content(&url_origin(&url), &notes.join("\n")));
        }
        if errors > 0 {
            side.push(format!(
                "{errors} new console error{} on the page; read {} with browser_console.",
                if errors == 1 { "" } else { "s" },
                if errors == 1 { "it" } else { "them" }
            ));
        }
        if !side.is_empty() {
            text.push_str("\n\n");
            text.push_str(&side.join("\n"));
        }
        let state = tab.state.lock();
        let readiness = if state.loading { "loading" } else if state.pending_data() { "pending" } else { "loaded" };
        if readiness != "loaded" {
            text.push_str("\nStill loading. Values may change. Wait for the target state and read it again before reporting a final value.");
        }
        Report {
            observation: Observation { readiness, ..Default::default() },
            write_observed: false,
            text,
            url,
            title,
            tab: tab.id.clone(),
        }
    }
}

impl Drop for BrowserSession {
    fn drop(&mut self) {
        // Closes this session's tabs; the lease on the browser goes with `self.browser`.
        self.browser.router.remove_owner(self.owner);
    }
}

/// What `browser_wait` waits for.
#[derive(Clone, Debug, PartialEq, Eq)]
pub enum WaitFor {
    Text(String),
    TextGone(String),
    Url(String),
    NetworkIdle,
    Time,
}

fn target_of(tab: &str, frame_id: &str, frame: &Frame) -> PageTarget {
    PageTarget {
        tab: tab.to_string(),
        frame: frame_id.to_string(),
        loader: frame.loader.clone(),
        origin: url_origin(&frame.url),
    }
}

/// Whether `raw` is a verified HTTPS URL (or loopback HTTP for local test fixtures).
pub fn is_allowed_login_url(raw: &str) -> bool {
    let Ok(parsed) = Url::parse(raw) else {
        return false;
    };
    let loopback = match parsed.host() {
        Some(url::Host::Ipv4(ip)) => ip.is_loopback(),
        Some(url::Host::Ipv6(ip)) => ip.is_loopback(),
        Some(url::Host::Domain(name)) => name.eq_ignore_ascii_case("localhost"),
        None => false,
    };
    (parsed.scheme() == "https" && parsed.host_str().is_some()) || (parsed.scheme() == "http" && loopback)
}

/// Registrable site (eTLD+1) for domain hosts; returns `None` for IPs, `localhost`, or bare
/// public suffixes so two unrelated domains under a shared suffix never match.
fn registrable_site(host: &str) -> Option<String> {
    let trimmed = host.trim_end_matches('.').to_ascii_lowercase();
    if trimmed.is_empty()
        || trimmed == "localhost"
        || trimmed.starts_with('[')
        || trimmed.parse::<std::net::IpAddr>().is_ok()
    {
        return None;
    }
    let labels: Vec<&str> = trimmed.split('.').collect();
    if labels.len() < 2 || labels.iter().any(|l| l.is_empty()) {
        return None;
    }
    const TWO_LEVEL_SUFFIXES: &[(&str, &str)] = &[
        ("com", "cn"), ("net", "cn"), ("org", "cn"), ("gov", "cn"), ("edu", "cn"),
        ("co", "uk"), ("org", "uk"), ("ac", "uk"), ("gov", "uk"),
        ("co", "jp"), ("ne", "jp"), ("or", "jp"), ("go", "jp"), ("ac", "jp"),
        ("com", "hk"), ("org", "hk"), ("edu", "hk"), ("gov", "hk"),
        ("com", "tw"), ("org", "tw"), ("edu", "tw"), ("gov", "tw"),
        ("com", "sg"), ("org", "sg"), ("edu", "sg"), ("gov", "sg"),
        ("com", "au"), ("net", "au"), ("org", "au"), ("edu", "au"), ("gov", "au"),
        ("co", "kr"), ("or", "kr"), ("go", "kr"), ("ac", "kr"),
        ("com", "br"), ("net", "br"), ("org", "br"), ("gov", "br"),
        ("co", "in"), ("org", "in"), ("gov", "in"),
        ("co", "nz"), ("org", "nz"),
        ("co", "za"),
    ];
    let n = labels.len();
    if TWO_LEVEL_SUFFIXES.contains(&(labels[n - 2], labels[n - 1])) {
        if n < 3 {
            return None;
        }
        return Some(format!("{}.{}.{}", labels[n - 3], labels[n - 2], labels[n - 1]));
    }
    Some(format!("{}.{}", labels[n - 2], labels[n - 1]))
}

/// Whether `frame_url` is allowed to host a `site_login` card inside `top_url`: either exact
/// same-origin (including loopback test pages) or same registrable site over HTTPS (such as
/// `https://passport.aliyun.com` embedded inside `https://account.aliyun.com`).
pub fn is_same_site_login_url(top_url: &str, frame_url: &str) -> bool {
    if !is_allowed_login_url(top_url) || !is_allowed_login_url(frame_url) {
        return false;
    }
    let (Ok(top), Ok(frame)) = (Url::parse(top_url), Url::parse(frame_url)) else {
        return false;
    };
    if top.origin() == frame.origin() {
        return true;
    }
    if top.scheme() != "https" || frame.scheme() != "https" {
        return false;
    }
    matches!(
        (top.host_str().and_then(registrable_site), frame.host_str().and_then(registrable_site)),
        (Some(a), Some(b)) if a == b
    )
}

/// Verifies `frame_id` is either the tab's main frame or a nested frame whose entire ancestor
/// chain up to `main_frame` consists of verified same-site login URLs (preventing sandwich
/// attacks like `account.example.com` -> `evil.com` -> `passport.example.com`).
fn verify_login_frame_chain_in_state(
    state: &crate::router::TabState,
    frame_id: &str,
) -> Option<(String, Frame, Frame)> {
    let main_id = state.main_frame.as_ref()?;
    let main_frame = state.frames.get(main_id)?;
    if !is_allowed_login_url(&main_frame.url) || url_origin(&main_frame.url) == "null" {
        return None;
    }
    let target_frame = state.frames.get(frame_id)?;
    let mut cur_id = frame_id;
    for _ in 0..16 {
        let cur = state.frames.get(cur_id)?;
        if url_origin(&cur.url) == "null" || !is_same_site_login_url(&main_frame.url, &cur.url) {
            return None;
        }
        if cur_id == main_id {
            return Some((main_id.clone(), main_frame.clone(), target_frame.clone()));
        }
        cur_id = cur.parent.as_deref()?;
    }
    None
}

/// The policy's origin of a frame's URL: `null` for `about:blank`.
pub fn url_origin(url: &str) -> String {
    Url::parse(url).map(|u| origin_of(&u)).unwrap_or_else(|_| "null".into())
}

fn quad_points(quad: &Value) -> Option<[(f64, f64); 5]> {
    let p: Vec<f64> = quad.as_array()?.iter().filter_map(Value::as_f64).collect();
    if p.len() < 8 {
        return None;
    }
    let area = ((p[0] * p[3] - p[2] * p[1]) + (p[2] * p[5] - p[4] * p[3]) + (p[4] * p[7] - p[6] * p[5]) + (p[6] * p[1] - p[0] * p[7])).abs() / 2.0;
    if area < 1.0 {
        return None;
    }
    let x = (p[0] + p[2] + p[4] + p[6]) / 4.0;
    let y = (p[1] + p[3] + p[5] + p[7]) / 4.0;
    let inset = |i: usize| ((x + p[i]) / 2.0, (y + p[i + 1]) / 2.0);
    Some([(x, y), inset(0), inset(2), inset(4), inset(6)])
}

fn cut(text: &str, max: usize, hint: &str) -> String {
    if text.len() <= max {
        return text.to_string();
    }
    let mut end = max;
    while !text.is_char_boundary(end) {
        end -= 1;
    }
    let end = text[..end].rfind('\n').unwrap_or(end);
    format!("{}\n… (cut at {} of {} characters. {hint})", &text[..end], end, text.len())
}

fn partly_sent(sent: usize, total: usize) -> BrowserError {
    BrowserError::failed(format!(
        "Stopped after {sent} of {total} characters were typed; retrying may repeat input. Take a snapshot first."
    ))
}

fn capitalized(text: &str) -> String {
    let mut chars = text.chars();
    match chars.next() {
        Some(first) => first.to_uppercase().chain(chars).collect(),
        None => String::new(),
    }
}

fn past(action: &Action) -> &'static str {
    match action {
        Action::Click => "Clicked",
        Action::DoubleClick => "Double-clicked",
        Action::Hover => "Hovered over",
        _ => "Acted on",
    }
}

/// What can make a page open a file chooser: a click, or Enter or Space on a focused control.
fn may_open_file_chooser(action: &Action) -> bool {
    matches!(action, Action::Click | Action::DoubleClick | Action::Check(_) | Action::Press(_))
}

const VISIBLE_MODAL: &str = r#"function() {
  if (!this.matches(':modal, [aria-modal="true" i]') ||
      !this.checkVisibility({opacityProperty:true, visibilityProperty:true})) return false;
  const r = this.getBoundingClientRect();
  const l = Math.max(0,r.left), t = Math.max(0,r.top);
  const w = Math.min(innerWidth,r.right)-l, h = Math.min(innerHeight,r.bottom)-t;
  if (w <= 0 || h <= 0) return false;
  return [[.5,.5],[.1,.1],[.9,.9]].some(([x,y]) =>
    this.contains(this.getRootNode().elementFromPoint(l+w*x,t+h*y)));
}"#;

// Observe only in the isolated world. Bounded probes also recheck CSS-only
// visibility changes and let Rust follow navigation into another document.
const WAIT_TEXT_SCRIPT: &str = r#"function(text, want, delay) {
  const matches = () => !!document.body && document.body.innerText.includes(text) === want;
  if (matches()) return true;
  if (!delay) return false;
  return new Promise(resolve => {
    const finish = found => {
      observer.disconnect();
      clearTimeout(timer);
      resolve(found);
    };
    const observer = new MutationObserver(() => { if (matches()) finish(true); });
    const timer = setTimeout(() => finish(matches()), delay);
    observer.observe(document, {childList:true, subtree:true, characterData:true, attributes:true});
  });
}"#;

const READY_SCRIPT: &str = r#"async function(event = 'click') {
  if (!this.isConnected) return false;
  globalThis.__herActionChange?.();
  if (event === 'focus') return this.matches(':focus');
  if ((event === 'input' || event === 'keydown') && !this.matches(':focus')) return false;
  if (event === 'click') {
    let previous = this.getBoundingClientRect();
    let stable = false;
    for (let i=0; i<12; i++) {
      await new Promise(resolve => requestAnimationFrame(resolve));
      if (!this.isConnected || this.matches(':disabled') || this.closest('[aria-disabled="true" i], [inert]')) return false;
      const rect = this.getBoundingClientRect();
      if (this.checkVisibility({opacityProperty:true,visibilityProperty:true}) &&
          ['x','y','width','height'].every(k => Math.abs(previous[k]-rect[k]) < 0.5)) {
        stable = true;
        break;
      }
      previous = rect;
    }
    if (!stable) return false;
  }
  // Start on the requested input, never on unrelated mutations before dispatch.
  let changed = false;
  const observer = new MutationObserver(() => { changed = true; observer.disconnect(); });
  const start = e => {
    if (!e.isTrusted || !e.composedPath().includes(this)) return;
    window.removeEventListener(event, start, true);
    if (event === 'input') { changed = true; return; }
    observer.observe(document, {childList:true, characterData:true, subtree:true, attributes:true,
      attributeFilter:['open','hidden','aria-expanded','aria-selected','aria-checked']});
  };
  window.addEventListener(event, start, true);
  const finish = () => {
    clearTimeout(timer);
    window.removeEventListener(event, start, true);
    observer.disconnect();
    delete globalThis.__herActionChange;
    return changed;
  };
  const timer = setTimeout(finish, 1000);
  globalThis.__herActionChange = finish;
  return true;
}"#;

const CHECKED_SCRIPT: &str = "function(){ if ('checked' in this) return this.checked; const a = this.getAttribute('aria-checked'); return a === null ? null : a === 'true'; }";

const FILL_MATCHES: &str = r#"function(expected) {
  const actual = this.isContentEditable ? this.innerText : this.value;
  return this.isConnected && actual === expected.replace(/\r\n?/g, '\n');
}"#;

const SELECT_ALL_SCRIPT: &str = r#"function(){
  if (this.isContentEditable) {
    this.focus();
    if (!this.matches(':focus')) return 'focus moved to another element';
    const range = document.createRange(); range.selectNodeContents(this);
    const sel = getSelection(); sel.removeAllRanges(); sel.addRange(range);
    return 'ok';
  }
  if (!('value' in this) || this.tagName === 'SELECT' || this.tagName === 'BUTTON') return 'it is not a text field';
  if (this.disabled) return 'it is disabled';
  if (this.readOnly) return 'it is read-only';
  this.focus();
  if (!this.matches(':focus')) return 'focus moved to another element';
  if (typeof this.select !== 'function') return 'it is not a selectable text field';
  this.select();
  return this.matches(':focus') ? 'ok' : 'focus moved to another element';
}"#;

/// True when two URLs refer to the same SPA route (same origin, path, and hash fragment).
/// Query parameter changes alone (e.g. `?error=invalid`) keep the route identical; path or
/// hash-route changes (e.g. `/login` -> `/dashboard` or `#/login` -> `#/home`) count as leaving.
fn same_spa_route(current: &str, expected: &str) -> bool {
    let (Ok(a), Ok(b)) = (Url::parse(current), Url::parse(expected)) else {
        return current == expected;
    };
    a.origin() == b.origin() && a.path() == b.path() && a.fragment() == b.fragment()
}

const FILL_LOGIN_INPUT_SCRIPT: &str = r#"function(origin, expectedUrl, type, value) {
  if (!this.isConnected || this.ownerDocument !== document || location.origin !== origin ||
      location.href !== expectedUrl ||
      this.tagName !== 'INPUT' || (this.getAttribute('type') || 'text').toLowerCase() !== type ||
      this.disabled || this.readOnly) return false;
  this.focus();
  Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, 'value').set.call(this, value);
  this.dispatchEvent(new InputEvent('input', {bubbles: true, composed: true}));
  this.dispatchEvent(new Event('change', {bubbles: true}));
  return true;
}"#;

const SECRET_INPUT_PRESENT_SCRIPT: &str = r#"function() {
  if (!this || !this.isConnected || this.ownerDocument !== document) return false;
  const style = getComputedStyle(this);
  if (style.display === 'none' || style.visibility === 'hidden' || style.opacity === '0') return false;
  const rect = this.getBoundingClientRect();
  if (rect.width <= 0 || rect.height <= 0) return false;
  return typeof this.value === 'string' && this.value.length > 0;
}"#;

const SUBMIT_LOGIN_FORM_SCRIPT: &str = r#"function(origin, expectedUrl) {
  if (!this || !this.isConnected || this.ownerDocument !== document ||
      location.origin !== origin || location.href !== expectedUrl) return 'changed';
  const visibleEnabled = (el) => {
    if (!el || !el.isConnected || el.disabled || el.getAttribute('aria-disabled') === 'true') return false;
    const style = getComputedStyle(el);
    if (style.display === 'none' || style.visibility === 'hidden' || style.opacity === '0') return false;
    const rect = el.getBoundingClientRect();
    return rect.width > 0 && rect.height > 0;
  };
  const labelOf = (el) => ((el.innerText || el.value || el.getAttribute('aria-label') || el.getAttribute('title') || '') + '').trim();
  const skipRe = /(show|hide|toggle|visibility|reveal|eye|clear|reset|forgot|recover|register|sign.?up|create.?account|cancel|back|google|github|apple|microsoft|wechat|qq|sso|passkey|qr|显示|隐藏|忘记|找回|注册|取消|返回|清除|扫码|二维码|发送验证码|获取验证码|重新发送|重发|^\d+\s*s$)/i;
  const submitRe = /(sign.?in|log.?in|login|submit|continue|next|verify|confirm|unlock|\bok\b|登录|登陆|登入|提交|下一步|继续|验证|确认|确定|解锁)/i;
  const checkFormAction = (el) => {
    const raw = (el.getAttribute('formaction') || '').trim();
    if (!raw) return true;
    try {
      const resolved = new URL(raw, document.baseURI);
      const loopback = resolved.hostname === 'localhost' || resolved.hostname === '127.0.0.1' || resolved.hostname === '[::1]';
      const schemeOk = resolved.protocol === 'https:' || (location.protocol === 'http:' && resolved.protocol === 'http:' && loopback);
      return schemeOk && resolved.origin === location.origin;
    } catch (_) {
      return false;
    }
  };
  if (this.form) {
    const form = this.form;
    const controls = [...form.querySelectorAll('button[type="submit"], input[type="submit"], button:not([type])')];
    const formId = (form.getAttribute('id') || '').trim();
    if (formId) {
      for (const el of document.querySelectorAll('button[form], input[type="submit"][form]')) {
        if (el.getAttribute('form') === formId && !controls.includes(el)) controls.push(el);
      }
    }
    const pick = (list) => list.find(el => visibleEnabled(el) && checkFormAction(el) && !skipRe.test(labelOf(el)));
    const explicit = pick(controls.filter(el => (el.getAttribute('type') || '').toLowerCase() === 'submit'));
    const btn = explicit || pick(controls) || [...form.querySelectorAll('button[type="button"], [role="button"]')].find(el => {
      if (!visibleEnabled(el) || !checkFormAction(el)) return false;
      const lbl = labelOf(el);
      return !skipRe.test(lbl) && submitRe.test(lbl);
    });
    if (btn) {
      btn.click();
      return 'clicked_form_button';
    }
    if (typeof form.requestSubmit === 'function') {
      form.requestSubmit();
      return 'request_submit';
    }
    return 'need_enter';
  }
  let container = this.parentElement;
  for (let depth = 0; depth < 6 && container && container !== document.body && container !== document.documentElement; depth++) {
    if (container.querySelectorAll('input[type="password"]').length > 1) break;
    const btns = [...container.querySelectorAll('button, input[type="submit"], [role="button"]')];
    const matched = btns.find(el => {
      if (!visibleEnabled(el) || !checkFormAction(el)) return false;
      const lbl = labelOf(el);
      if (skipRe.test(lbl)) return false;
      return (el.getAttribute('type') || '').toLowerCase() === 'submit' || submitRe.test(lbl);
    });
    if (matched) {
      matched.click();
      return 'clicked_container_button';
    }
    container = container.parentElement;
  }
  return 'need_enter';
}"#;

const SELECT_SCRIPT: &str = r#"function(values){
  if (this.tagName !== 'SELECT') return {error: 'it is not a <select>; click the option instead'};
  const options = [...this.options];
  const chosen = [];
  for (const v of values) {
    const o = options.find(o => o.value === v) || options.find(o => o.label.trim() === v) || options.find(o => o.textContent.trim() === v);
    if (!o) return {error: 'no option ' + JSON.stringify(v) + '; the options are ' + options.slice(0, 30).map(o => JSON.stringify(o.label.trim())).join(', ')};
    chosen.push(o);
  }
  if (!this.multiple && chosen.length > 1) return {error: 'only one option can be selected'};
  for (const o of options) o.selected = chosen.includes(o);
  this.dispatchEvent(new Event('input', {bubbles: true}));
  this.dispatchEvent(new Event('change', {bubbles: true}));
  return {selected: chosen.map(o => o.label.trim())};
}"#;

const NATIVE_POPUP_SCRIPT: &str = "function(){ if (this.tagName === 'SELECT' && !this.multiple && this.size <= 1) return 'select'; if (this.tagName === 'INPUT' && this.type === 'color') return 'color'; return null; }";

// Stay within the approved control or its explicit label association. A separate
// JavaScript button still needs the chooser; never guess among page-wide inputs.
const FILE_INPUT_SCRIPT: &str = r#"function(probe){
  const selector = 'input[type=file]';
  if (!this.isConnected) return 'The upload control is gone. Take a snapshot.';
  let input = this;
  if (!this.matches(selector)) {
    if (this instanceof HTMLLabelElement && this.htmlFor && this.control?.matches(selector)) {
      input = this.control;
    } else {
      const inputs = this.querySelectorAll(selector);
      if (inputs.length > 1) return 'Multiple file inputs. Use a more specific ref.';
      input = inputs[0];
    }
  }
  const disabled = ':disabled, [aria-disabled="true" i], [inert]';
  if (this.closest(disabled) || input?.closest(disabled)) return 'The upload control is disabled.';
  if (!probe) return input || null;
  if (input) return null;
  const r = this.getBoundingClientRect();
  return {chooserInView: r.left >= 0 && r.top >= 0 && r.right <= innerWidth && r.bottom <= innerHeight};
}"#;

const CHALLENGE_CHECK_SCRIPT: &str = r#"(() => {
  const isExplicitlyHidden = (el) => {
    if (el.closest('.grecaptcha-badge')) return true;
    if ((el.getAttribute('data-size') || '').toLowerCase() === 'invisible') return true;
    if (el.tagName === 'IFRAME' && /size=invisible/i.test(el.getAttribute('src') || '')) return true;
    let cur = el;
    while (cur && cur.nodeType === 1) {
      const s = getComputedStyle(cur);
      if (s.display === 'none' || s.visibility === 'hidden' || s.opacity === '0') return true;
      cur = cur.parentElement;
    }
    return false;
  };
  const selectors = [
    '.g-recaptcha', '#recaptcha', '.h-captcha', '.cf-turnstile',
    '[data-sitekey]', '[data-hcaptcha-sitekey]', '[data-turnstile-sitekey]',
    'iframe[src*="recaptcha"]', 'iframe[src*="hcaptcha"]', 'iframe[src*="turnstile"]',
    'iframe[src*="arkoselabs"]', 'iframe[src*="challenges.cloudflare"]'
  ];
  for (const sel of selectors) {
    for (const el of document.querySelectorAll(sel)) {
      if (isExplicitlyHidden(el)) continue;
      // Ignore invisible reCAPTCHA v3/Enterprise buttons that only carry data-sitekey on a submit button.
      if (sel === '[data-sitekey]' && (el.tagName === 'BUTTON' || el.tagName === 'INPUT') && !el.classList.contains('g-recaptcha')) continue;
      return 'a CAPTCHA or anti-bot challenge';
    }
  }
  return '';
})()"#;

const INSPECT_LOGIN_INPUT_SCRIPT: &str = r#"function(classifyOnly = false){
  if (!this || this.tagName !== 'INPUT') return {error: 'it is not an <input> element'};
  if (this.disabled) return {error: 'it is disabled'};
  if (this.readOnly) return {error: 'it is read-only'};
  const checkAction = (raw) => {
    try {
      const resolved = new URL(raw, document.baseURI);
      const loopback = resolved.hostname === 'localhost' || resolved.hostname === '127.0.0.1' || resolved.hostname === '[::1]';
      const schemeOk = resolved.protocol === 'https:' || (location.protocol === 'http:' && resolved.protocol === 'http:' && loopback);
      if (!schemeOk) return 'form action is not HTTPS';
      if (resolved.origin !== location.origin) return 'form action points to a different origin';
      return null;
    } catch (_) {
      return 'form action is invalid';
    }
  };
  if (!classifyOnly && this.form) {
    const rawAction = (this.form.getAttribute('action') || '').trim();
    const formErr = checkAction(rawAction || document.baseURI);
    if (formErr) return {error: formErr};
    const controls = [...this.form.querySelectorAll('[formaction]')];
    const formId = (this.form.getAttribute('id') || '').trim();
    if (formId) {
      for (const el of document.querySelectorAll('[form][formaction]')) {
        if (el.getAttribute('form') === formId) controls.push(el);
      }
    }
    for (const ctrl of controls) {
      const fa = (ctrl.getAttribute('formaction') || '').trim();
      const ctrlErr = checkAction(fa || document.baseURI);
      if (ctrlErr) return {error: ctrlErr};
    }
  }
  const style = getComputedStyle(this);
  if (!classifyOnly && (style.display === 'none' || style.visibility === 'hidden' || style.opacity === '0')) return {error: 'it is not visible'};
  const rect = this.getBoundingClientRect();
  if (!classifyOnly && (rect.width <= 0 || rect.height <= 0)) return {error: 'it has no visible box'};
  const type = (this.getAttribute('type') || 'text').toLowerCase();
  const blocked = new Set(['hidden','file','submit','button','reset','image','checkbox','radio','range','color','date','datetime-local','month','week','time']);
  if (blocked.has(type)) return {error: 'input type ' + type + ' is not allowed'};
  const ac = (this.getAttribute('autocomplete') || '').toLowerCase().split(/\s+/);
  const name = (this.getAttribute('name') || '').toLowerCase();
  const id = (this.getAttribute('id') || '').toLowerCase();
  const aria = (this.getAttribute('aria-label') || '').trim();
  const placeholder = (this.getAttribute('placeholder') || '').trim();
  let labelText = '';
  if (this.labels && this.labels.length > 0) {
    labelText = [...this.labels].map(l => (l.textContent || '').trim()).filter(Boolean).join(' ');
  }
  if (!labelText) {
    const labelledBy = (this.getAttribute('aria-labelledby') || '').trim();
    if (labelledBy) {
      labelText = labelledBy.split(/\s+/).map(ref => {
        const node = document.getElementById(ref);
        return node ? (node.textContent || '').trim() : '';
      }).filter(Boolean).join(' ');
    }
  }
  if (!labelText && this.closest('label')) {
    labelText = (this.closest('label').textContent || '').trim();
  }
  if (!labelText) {
    // Check immediate previous sibling label or single-input row label (e.g. Aliyun's <label>校验码：</label><input placeholder="6位数字">).
    const prev = this.previousElementSibling;
    if (prev && (prev.tagName === 'LABEL' || /label/i.test(prev.className || ''))) {
      labelText = (prev.textContent || '').trim();
    }
    if (!labelText && this.parentElement) {
      let row = this.parentElement;
      for (let d = 0; d < 3 && row && row !== document.body && row !== document.documentElement; d++) {
        if (row.querySelectorAll('input:not([type="hidden"])').length === 1) {
          const cand = row.querySelector('label, th, dt, [class*="label"]');
          if (cand && cand !== this) {
            const t = (cand.textContent || '').trim();
            if (t && t.length <= 40) { labelText = t; break; }
          }
        }
        row = row.parentElement;
      }
    }
  }
  const cleanLabel = labelText.replace(/[：:]\s*$/, '').trim();
  const label = aria || cleanLabel || placeholder || '';
  const hint = (name + ' ' + id + ' ' + label + ' ' + placeholder).toLowerCase();
  const inputMode = (this.getAttribute('inputmode') || '').toLowerCase();
  const pageSignals = [
    location.pathname + ' ' + location.hash,
    document.title || '',
    ...[...document.querySelectorAll('h1, h2, h3, h4, p, label, button, input[type="submit"]')].slice(0, 16).map(el => el.innerText || el.value || '')
  ].join(' ').toLowerCase();
  const verifyContext = /(\b(verify|verification|identity.?verify|two.?factor|2fa|mfa|otp|totp|security.?check|authenticate)\b|安全验证|身份验证|手机短信验证|邮箱验证|二次验证|短信校验|校验码|验证码)/.test(pageSignals);
  const loginContext = ac.includes('username') || /(\b(log.?in|sign.?in|auth|sso|oauth|authenticate)\b|登录|登陆|登入|验证身份)/.test(pageSignals);
  const otpRe = /(\b(otp|totp|2fa|mfa|passcode|check.?code|verification.?code|auth.?code|sms.?code|verify.?code|security.?code|one.?time|pin.?code|auth.?token)\b|验证码|校验码|动态码|短信码|安全码|两步验证|双重验证|口令码|动态口令)/;
  const digitPlaceholderRe = /^(\d+\s*位\s*数字|\d+-?\s*digit|enter\s+(the\s+)?code|input\s+code)$/i;
  const secretPassRe = /(\b(pin|password|passwd|passphrase|security.?password|trade.?password|pay.?password|payment.?password)\b|密码)/;
  const userRe = /(\b(user|username|userid|uid|login|login.?id|account|email|phone|mobile|identifier)\b|账号|帐号|用户名|手机号|手机|电话|邮箱|电子邮箱|登录名|工号|学号)/;
  let kind = null;
  if (type === 'password' || ac.includes('current-password') || ac.includes('new-password') || secretPassRe.test(hint)) {
    kind = 'password';
  } else if (
    ac.includes('one-time-code') ||
    otpRe.test(hint) ||
    (inputMode === 'numeric' && /(code|码|数字)/.test(hint)) ||
    (verifyContext && (digitPlaceholderRe.test(placeholder) || (/\d+\s*位/.test(placeholder) && /(text|tel|number)/.test(type))))
  ) {
    kind = 'one_time_code';
  } else if (type === 'email' || ac.includes('email')) {
    kind = 'email';
  } else if ((type === 'text' || type === 'tel' || type === 'number') && (ac.includes('username') || ac.includes('tel') || userRe.test(hint) || (this.form && this.form.querySelector('input[type="password"]')))) {
    kind = 'username';
  }
  if (!kind) return {error: 'field is not a recognized sensitive credential or verification input'};
  return {tag: 'INPUT', type, kind, label, loginContext};
}"#;

/// The main text of the document as Markdown. Links become `[text](url)` followed by a marker
/// `\x01<index>\x01` that the session turns into the link's ref.
const TEXT_SCRIPT: &str = r#"(() => {
  const SKIP = new Set(['SCRIPT','STYLE','NOSCRIPT','TEMPLATE','SVG','CANVAS','IFRAME','NAV','FOOTER','HEADER','ASIDE','FORM','BUTTON','SELECT','TEXTAREA','INPUT']);
  const visible = el => { const s = getComputedStyle(el); return s.display !== 'none' && s.visibility !== 'hidden'; };
  const sensitive = el => el.tagName === 'INPUT' && (el.type === 'password' || el.type === 'hidden');
  let root = document.querySelector('main, article, [role=main]');
  if (!root) {
    let best = document.body, bestLen = 0;
    for (const el of document.querySelectorAll('div, section')) {
      const len = (el.innerText || '').length;
      if (len > bestLen * 1.0 && el.querySelectorAll('p').length >= 2 && len > bestLen) { best = el; bestLen = len; }
    }
    root = bestLen > 500 ? best : document.body;
  }
  const links = [];
  const out = [];
  const inline = node => {
    if (node.nodeType === 3) return node.textContent.replace(/\s+/g, ' ');
    if (node.nodeType !== 1 || !visible(node) || sensitive(node)) return '';
    if (SKIP.has(node.tagName) && node.tagName !== 'BUTTON') return '';
    const inner = [...node.childNodes].map(inline).join('');
    if (node.tagName === 'A' && node.href && inner.trim()) {
      if (links.length >= 300) return '[' + inner.trim() + '](' + node.href + ')';
      links.push(node);
      return '[' + inner.trim() + '](' + node.href + ')\u0001' + (links.length - 1) + '\u0001';
    }
    if (node.tagName === 'STRONG' || node.tagName === 'B') return inner.trim() ? '**' + inner.trim() + '** ' : '';
    if (node.tagName === 'CODE') return '`' + inner + '`';
    if (node.tagName === 'BR') return '\n';
    return inner;
  };
  const block = (node, depth) => {
    if (node.nodeType === 3) { const t = node.textContent.trim(); if (t) out.push(t); return; }
    if (node.nodeType !== 1 || !visible(node) || SKIP.has(node.tagName) && node !== root) return;
    const tag = node.tagName;
    if (/^H[1-6]$/.test(tag)) { out.push('\n' + '#'.repeat(+tag[1]) + ' ' + inline(node).trim()); return; }
    if (tag === 'P' || tag === 'BLOCKQUOTE' || tag === 'FIGCAPTION' || tag === 'DT' || tag === 'DD') { const t = inline(node).trim(); if (t) out.push('\n' + (tag === 'BLOCKQUOTE' ? '> ' : '') + t); return; }
    if (tag === 'PRE') { out.push('\n```\n' + node.innerText + '\n```'); return; }
    if (tag === 'LI') { out.push('  '.repeat(depth) + '- ' + inline(node).trim()); return; }
    if (tag === 'UL' || tag === 'OL') { out.push(''); for (const c of node.children) block(c, depth + (node.parentElement && node.parentElement.closest('li') ? 1 : 0)); return; }
    if (tag === 'TABLE') {
      out.push('');
      [...node.rows].slice(0, 100).forEach((row, i) => {
        out.push('| ' + [...row.cells].map(c => inline(c).trim().replace(/\|/g, '\\|')).join(' | ') + ' |');
        if (i === 0) out.push('|' + [...row.cells].map(() => ' --- ').join('|') + '|');
      });
      return;
    }
    if (tag === 'A') { const t = inline(node).trim(); if (t) out.push(t); return; }
    const blockChildren = [...node.childNodes].some(c => c.nodeType === 1 && /^(DIV|P|H[1-6]|UL|OL|TABLE|PRE|SECTION|ARTICLE|BLOCKQUOTE|LI|DL|FIGURE|MAIN)$/.test(c.tagName));
    if (!blockChildren) { const t = inline(node).trim(); if (t) out.push(t); return; }
    for (const c of node.childNodes) block(c, depth);
  };
  block(root, 0);
  const text = (document.title ? '# ' + document.title + '\n' : '') + out.join('\n').replace(/\n{3,}/g, '\n\n');
  return { text, links };
})()"#;

const MAX_CSS_SELECTOR_LEN: usize = 1024;
const CSS_QUERY_FN: &str = r#"function(sel) {
  const root = this && typeof this.querySelectorAll === 'function' ? this : document;
  const list = root.querySelectorAll(sel);
  const out = [];
  const cap = Math.min(list.length, 200);
  for (let i = 0; i < cap; i++) out.push(list[i]);
  return out;
}"#;

const CSS_META_FN: &str = r#"function() {
  const el = this;
  const tag = (el.tagName || '').toLowerCase();
  const type = (el.getAttribute && (el.getAttribute('type') || '')).toLowerCase();
  const ac = (el.getAttribute && (el.getAttribute('autocomplete') || '')).toLowerCase();
  const acTokens = ac.split(/\s+/);
  const sensitive =
    type === 'password' ||
    type === 'hidden' ||
    acTokens.some(t => t === 'current-password' || t === 'new-password' || t === 'one-time-code' || t.startsWith('cc-'));
  const role = (el.getAttribute && el.getAttribute('role')) || tag || 'generic';
  const name = (
    (el.getAttribute && (el.getAttribute('aria-label') || el.getAttribute('title') || el.getAttribute('placeholder'))) ||
    (el.innerText || el.textContent || '')
  ).trim().slice(0, 200);
  const text = sensitive ? '<hidden>' : (el.innerText || el.textContent || '').trim().slice(0, 4000);
  let value = null;
  if ('value' in el && typeof el.value === 'string') {
    value = sensitive ? '<hidden>' : el.value.slice(0, 200);
  }
  const rect = el.getBoundingClientRect();
  const visible = rect.width > 0 && rect.height > 0 && el.checkVisibility({opacityProperty:true,visibilityProperty:true});
  return { role, name, text, value, sensitive, visible };
}"#;

const CSS_TEXT_FN: &str = r#"function() {
  const el = this;
  const type = (el.getAttribute && (el.getAttribute('type') || '')).toLowerCase();
  const ac = (el.getAttribute && (el.getAttribute('autocomplete') || '')).toLowerCase();
  const acTokens = ac.split(/\s+/);
  const sensitive =
    type === 'password' ||
    type === 'hidden' ||
    acTokens.some(t => t === 'current-password' || t === 'new-password' || t === 'one-time-code' || t.startsWith('cc-'));
  if (sensitive) return '<hidden>';
  return (el.innerText || el.textContent || '').trim().slice(0, 8000);
}"#;

pub fn validate_css_selector(selector: &str) -> Result<(), BrowserError> {
    let trimmed = selector.trim();
    if trimmed.is_empty() {
        return Err(BrowserError::failed("CSS selector must not be empty"));
    }
    if trimmed.len() > MAX_CSS_SELECTOR_LEN {
        return Err(BrowserError::failed("CSS selector is too long"));
    }
    let bytes = trimmed.as_bytes();
    let mut i = 0;
    while i < bytes.len() {
        if bytes[i] == b'[' {
            let mut j = i + 1;
            while j < bytes.len() && bytes[j].is_ascii_whitespace() {
                j += 1;
            }
            let start = j;
            while j < bytes.len() && !matches!(bytes[j], b']' | b'=' | b'~' | b'|' | b'^' | b'$' | b'*') && !bytes[j].is_ascii_whitespace() {
                if bytes[j] == b'\\' {
                    return Err(BrowserError::failed(
                        "CSS attribute selectors with backslash escapes are not allowed",
                    ));
                }
                j += 1;
            }
            let attr = &trimmed[start..j];
            if attr.eq_ignore_ascii_case("value") {
                return Err(BrowserError::failed(
                    "CSS attribute selectors on [value] are blocked to protect sensitive fields",
                ));
            }
        }
        i += 1;
    }
    Ok(())
}

fn matches_ax_filter(item: &Item, filter: &AxFilter) -> bool {
    if let Some(role) = &filter.role
        && !item.role.eq_ignore_ascii_case(role)
    {
        return false;
    }
    if let Some(name) = &filter.name {
        let matched = if filter.exact {
            item.name == *name
        } else {
            item.name.to_ascii_lowercase().contains(&name.to_ascii_lowercase())
        };
        if !matched {
            return false;
        }
    }
    if let Some(text) = &filter.text {
        let hay = if !item.name.is_empty() {
            item.name.as_str()
        } else {
            item.value.as_deref().unwrap_or("")
        };
        let matched = if filter.exact {
            hay == *text
        } else {
            hay.to_ascii_lowercase().contains(&text.to_ascii_lowercase())
        };
        if !matched {
            return false;
        }
    }
    true
}

#[cfg(test)]
mod tests {
    use super::AxFilter;
    use super::is_allowed_login_url;
    use super::is_same_site_login_url;
    use super::matches_ax_filter;
    use super::same_spa_route;
    use super::validate_css_selector;
    use super::verify_login_frame_chain_in_state;
    use crate::router::{Frame, TabState};
    use crate::snapshot::Item;

    #[test]
    fn css_selector_blocks_value_oracle_and_escapes() {
        assert!(validate_css_selector("button.primary").is_ok());
        assert!(validate_css_selector("input[type='text'][name='q']").is_ok());
        assert!(validate_css_selector("").is_err());
        assert!(validate_css_selector("input[value^='a']").is_err());
        assert!(validate_css_selector("input[ VALUE = 'secret' ]").is_err());
        assert!(validate_css_selector(r"input[\76 alue^='a']").is_err());
    }

    #[test]
    fn ax_filter_matches_role_name_and_text() {
        let item = Item {
            depth: 0,
            role: "button".into(),
            name: "Submit Order".into(),
            props: vec![],
            value: None,
            backend: Some(1),
            interactive: true,
            iframe: false,
        };
        assert!(matches_ax_filter(
            &item,
            &AxFilter { role: Some("BUTTON".into()), name: Some("submit".into()), exact: false, ..Default::default() }
        ));
        assert!(!matches_ax_filter(
            &item,
            &AxFilter { role: Some("button".into()), name: Some("submit".into()), exact: true, ..Default::default() }
        ));
        assert!(matches_ax_filter(
            &item,
            &AxFilter { text: Some("Order".into()), exact: false, ..Default::default() }
        ));
    }

    #[test]
    fn allowed_login_urls_require_https_or_loopback_fixture() {
        assert!(is_allowed_login_url("https://example.com/login"));
        assert!(is_allowed_login_url("https://accounts.example.org:8443/signin"));
        assert!(is_allowed_login_url("http://127.0.0.1:41234/login"));
        assert!(is_allowed_login_url("http://localhost:8080/login"));
        assert!(is_allowed_login_url("http://[::1]:8080/login"));

        assert!(!is_allowed_login_url("http://example.com/login"));
        assert!(!is_allowed_login_url("http://192.168.1.50/login"));
        assert!(!is_allowed_login_url("file:///tmp/login.html"));
        assert!(!is_allowed_login_url("chrome://settings"));
        assert!(!is_allowed_login_url("chrome-extension://abc/popup.html"));
        assert!(!is_allowed_login_url("about:blank"));
        assert!(!is_allowed_login_url("javascript:alert(1)"));
        assert!(!is_allowed_login_url("data:text/html,<input type=password>"));
        assert!(!is_allowed_login_url("not a url"));
    }

    #[test]
    fn same_site_login_url_allows_same_site_https_subdomains_and_blocks_third_party() {
        // Same-site HTTPS subdomains (Aliyun / enterprise passport SSO pattern).
        assert!(is_same_site_login_url(
            "https://account.aliyun.com/login/login.htm",
            "https://passport.aliyun.com/mini_login.htm"
        ));
        assert!(is_same_site_login_url(
            "https://aliyun.com/login",
            "https://passport.aliyun.com/login"
        ));
        assert!(is_same_site_login_url(
            "https://portal.example.com.cn/signin",
            "https://auth.example.com.cn/form"
        ));
        assert!(is_same_site_login_url(
            "https://app.company.co.uk/login",
            "https://id.company.co.uk/login"
        ));
        // Same-origin loopback iframe allowed.
        assert!(is_same_site_login_url(
            "http://127.0.0.1:4100/host",
            "http://127.0.0.1:4100/login-frame"
        ));

        // Third-party cross-site domains strictly rejected.
        assert!(!is_same_site_login_url(
            "https://evil.com/phish",
            "https://passport.aliyun.com/mini_login.htm"
        ));
        assert!(!is_same_site_login_url(
            "https://account.aliyun.com/login/login.htm",
            "https://evil.com/steal"
        ));
        // Unrelated domains sharing a 2-level public suffix must NOT match.
        assert!(!is_same_site_login_url(
            "https://evil.com.cn/login",
            "https://victim.com.cn/login"
        ));
        assert!(!is_same_site_login_url(
            "https://com.cn/login",
            "https://victim.com.cn/login"
        ));
        // Cross-origin loopback hosts (127.0.0.1 vs localhost) remain rejected.
        assert!(!is_same_site_login_url(
            "http://127.0.0.1:4100/iframe",
            "http://localhost:4100/login"
        ));
        // Mixed HTTP/HTTPS rejected.
        assert!(!is_same_site_login_url(
            "http://account.aliyun.com/login",
            "https://passport.aliyun.com/login"
        ));
    }

    #[test]
    fn frame_chain_rejects_third_party_sandwich_ancestor() {
        let mut state = TabState { main_frame: Some("f_main".into()), ..Default::default() };
        state.frames.insert(
            "f_main".into(),
            Frame {
                parent: None,
                loader: "l1".into(),
                url: "https://account.aliyun.com/login/login.htm".into(),
                origin: "https://account.aliyun.com".into(),
                session: "s1".into(),
            },
        );
        state.frames.insert(
            "f_mid".into(),
            Frame {
                parent: Some("f_main".into()),
                loader: "l2".into(),
                url: "https://evil.example/wrap".into(),
                origin: "https://evil.example".into(),
                session: "s2".into(),
            },
        );
        state.frames.insert(
            "f_inner".into(),
            Frame {
                parent: Some("f_mid".into()),
                loader: "l3".into(),
                url: "https://passport.aliyun.com/mini_login.htm".into(),
                origin: "https://passport.aliyun.com".into(),
                session: "s3".into(),
            },
        );
        assert!(verify_login_frame_chain_in_state(&state, "f_inner").is_none());

        // Direct same-site child passes.
        state.frames.get_mut("f_inner").unwrap().parent = Some("f_main".into());
        assert!(verify_login_frame_chain_in_state(&state, "f_inner").is_some());
    }

    #[test]
    fn spa_route_detects_path_or_hash_navigation_but_keeps_query_errors_same() {
        assert!(same_spa_route("https://app.example.com/login?error=1", "https://app.example.com/login"));
        assert!(!same_spa_route("https://app.example.com/dashboard", "https://app.example.com/login"));
        assert!(!same_spa_route("https://app.example.com/#/dashboard", "https://app.example.com/#/login"));
        assert!(!same_spa_route("https://other.example.com/login", "https://app.example.com/login"));
    }
}
