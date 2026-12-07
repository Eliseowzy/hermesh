//! One task per loaded session: the only place that orders events, attaches, detaches and
//! operations for that session. It never waits on a connection.

use her_core::Kernel;
use her_core::skills::SkillRef;
use her_llm::Timestamp;
use her_protocol::ApprovalDecision;
use her_protocol::Event;
use her_protocol::EventMsg;
use her_protocol::Op;
use her_protocol::PermissionMode;
use her_protocol::api::DetachReason;
use her_protocol::api::EventClass;
use her_protocol::api::EventFilter;
use her_protocol::api::SessionDetachedParams;
use her_protocol::api::SessionInfo;
use her_protocol::api::SessionSnapshot;
use her_protocol::api::TranscriptItem;
use her_protocol::api::TranscriptPage;
use her_rpc::RpcError;
use std::collections::HashSet;
use std::collections::VecDeque;
use std::sync::Arc;
use std::sync::OnceLock;
use std::sync::Weak;
use std::sync::atomic::AtomicBool;
use std::sync::atomic::AtomicU32;
use std::sync::atomic::AtomicU64;
use std::sync::atomic::AtomicUsize;
use std::sync::atomic::Ordering;
use std::time::Duration;
use std::time::Instant;
use tokio::sync::mpsc;
use tokio::sync::oneshot;
use tokio::sync::watch;
use tokio::sync::mpsc::error::TrySendError;

use crate::conn::ConnHandle;
use crate::conn::ConnId;
use crate::conn::Outgoing;
use crate::conn::PushError;
use crate::errors;
use crate::frame::EventFrame;
use crate::frame::SessionShared;
use crate::list;
use crate::list::ListFeed;
use crate::mirror::SessionMirror;
use her_protocol::api::SessionState;
use her_protocol::api::SessionSummary;

const CONTROL_CAPACITY: usize = 64;
/// Non-delta events kept in memory per loaded hub to answer incremental
/// `bots/open` reconnects without resending a full 100-item snapshot.
const RECENT_EVENTS_CAP: usize = 1024;

/// Reply handed to an attach responder: either a full snapshot or an
/// incremental delta list when the client's `(session_id, resume_epoch,
/// after_seq)` cursor is still covered by this hub.
pub enum AttachReply<'a> {
    Snapshot {
        snapshot: &'a SessionSnapshot,
        resume_epoch: &'a str,
    },
    Incremental {
        session_id: &'a str,
        resume_epoch: &'a str,
        last_seq: u64,
        events: &'a [Event],
    },
}

/// Optional client cursor for incremental attach (`bots/open`).
pub struct AttachResume {
    pub session_id: String,
    pub resume_epoch: String,
    pub after_seq: u64,
}

/// Turns the attach outcome into what the requester sends back, queued before any later event.
pub type Responder = Box<dyn FnOnce(AttachReply<'_>) -> Vec<Outgoing> + Send>;
/// Turns the outcome of an operation into what the requester sends back.
pub type OpResponder = Box<dyn FnOnce(Result<(), RpcError>) -> Vec<Outgoing> + Send>;
pub type DetachResponder = Box<dyn FnOnce() -> Vec<Outgoing> + Send>;

pub struct AttachRequest {
    pub conn: ConnHandle,
    pub filter: EventFilter,
    /// Transcript items in the snapshot; `None` for all of them.
    pub history_limit: Option<usize>,
    /// When set, attach returns missed events incrementally if covered.
    pub resume: Option<AttachResume>,
    pub respond: Responder,
}

pub(crate) enum HubCmd {
    /// An operation the user asked for from the extension.
    FromExtension {
        op: Op,
    },
    Attach(AttachRequest),
    Detach {
        conn: ConnHandle,
        respond: Option<DetachResponder>,
    },
    Op {
        conn: ConnHandle,
        op: Op,
        /// Reject the operation while a task runs (a prompt from a client that cannot queue).
        require_idle: bool,
        respond: OpResponder,
    },
    History {
        before: String,
        limit: usize,
        reply: oneshot::Sender<Option<TranscriptPage>>,
    },
    Transcript {
        reply: oneshot::Sender<(SessionInfo, Vec<TranscriptItem>)>,
    },
    Info {
        reply: oneshot::Sender<SessionInfo>,
    },
    /// The session's skills and whether skills are on. Answered after every earlier command,
    /// an attach's reply included, is queued.
    Skills {
        reply: oneshot::Sender<(Arc<[SkillRef]>, bool)>,
    },
    /// The tools the session has now.
    Tools {
        reply: oneshot::Sender<Vec<her_protocol::api::ToolEntry>>,
    },
    /// What fills the session's context window; `None` while it has no kernel.
    Context {
        reply: oneshot::Sender<Option<her_protocol::ContextReport>>,
    },
    /// The session's files for the file panel (file-panel-design §9); `None` while it has no kernel.
    FileScope {
        reply: oneshot::Sender<Option<her_core::files::FileScope>>,
    },
    Close {
        reply: Option<oneshot::Sender<()>>,
    },
    /// Unload the session if nothing uses it: no client attached, no task running. Replies
    /// whether it is being unloaded.
    Unload {
        reply: oneshot::Sender<bool>,
    },
    ConnGone {
        conn: ConnId,
    },
    /// Checks whether `conn` may submit an operation right now, before side effects run.
    CheckSubmit {
        conn: ConnId,
        require_idle: bool,
        reply: oneshot::Sender<Result<(), RpcError>>,
    },
    /// Propagates a bot-wide permission mode change to a sibling conversation.
    SetPermissionMode {
        mode: PermissionMode,
        reply: Option<oneshot::Sender<()>>,
    },
    /// A metadata operation (title, archive) from the server, which needs no attached connection.
    Meta {
        op: Op,
        reply: oneshot::Sender<Result<(), RpcError>>,
    },
    /// The browsers' and desktop control's settings, after the configuration changed.
    System(Box<her_core::SystemSettings>),
    /// A bot's conversation: the bot's new name (bot-design §2.4).
    BotName { name: String },
    /// A bot's conversation: what its model is to know of its routines (routine-design §4.4).
    Routines { text: String },
    /// A bot's conversation: its memory changed from outside; the prompt takes it now.
    Memory,
    /// A bot's conversation: starts a routine's run (routine-design §7.2). `None` when the
    /// session is closing, so another attempt can load it again.
    StartRun {
        run: her_core::routine::RoutineRun,
        reply: oneshot::Sender<Option<Result<oneshot::Receiver<her_core::routine::RunOutcome>, String>>>,
    },
    StopRun { run_id: String },
    /// Her's conversation takes up a connector the owner just connected on a card; the reply
    /// waits until it has connected (`Kernel::add_mcp_server`).
    AddMcpServer {
        server: Box<her_protocol::McpServerConfig>,
        reply: oneshot::Sender<Option<futures::future::BoxFuture<'static, ()>>>,
    },
    /// A bot's conversation: its connectors as the configuration has them now
    /// (`Kernel::set_mcp_servers`).
    McpServers(Vec<her_protocol::McpServerConfig>),
    /// The conversation's secure cards, `card_id` taken back from its history if need be; `None`
    /// when it has none.
    Cards {
        card_id: String,
        reply: oneshot::Sender<Option<Arc<her_core::cards::Cards>>>,
    },
    /// The conversation's live bound browser session for a `site_login` card (`own == true` for local Chrome).
    SiteLoginBrowser {
        own: bool,
        url: String,
        reply: oneshot::Sender<Result<Arc<her_browser::BrowserSession>, &'static str>>,
    },
    /// Records a filled `site_login` document so observation stays blocked across extension reconnects.
    RecordSiteLoginFill {
        own: bool,
        target_id: String,
        origin: String,
        url: String,
        reply: oneshot::Sender<()>,
    },
    /// Clears a pre-recorded `site_login` fill entry when pre-write validation failed before writing.
    ClearSiteLoginFill {
        own: bool,
        target_id: String,
        reply: oneshot::Sender<()>,
    },
    /// Invalidates any open `site_login` cards (for example on Chrome disconnect or revocation).
    InvalidateSiteLogin {
        own: Option<bool>,
        reason: String,
    },
    /// A run started here has ended.
    RunEnded,
    /// A bot's conversation: news from the mesh host (`mesh/news`). The receiver in the reply
    /// hears once the conversation has it in its history; `None` when the session is closing, so
    /// another attempt can load it again.
    News {
        news: Box<her_protocol::api::MeshNewsParams>,
        reply: oneshot::Sender<Option<oneshot::Receiver<()>>>,
    },
}

/// Tells a bot's other loaded conversations its new permission mode, given the one it came from.
pub(crate) type SyncMode = Box<dyn Fn(&str, PermissionMode) + Send + Sync>;

/// Where a session's changes are listed.
pub(crate) enum Listing {
    /// The session list (`sessions/changed`).
    Sessions(Arc<ListFeed>),
    /// A bot's conversation: its bot's row instead (bot-design §5.1), when it is the main one.
    Bot {
        id: String,
        /// The bot's main conversation, which its row shows and its routines report to.
        main: bool,
        bots: Arc<crate::bots::Registry>,
        routines: Arc<crate::routines::Routines>,
        deliveries: Arc<crate::deliveries::Deliveries>,
        /// Propagates a permission mode change to the bot's other loaded conversations.
        sync_mode: SyncMode,
        /// The session list, not to be listed in: its observer tells the extension.
        sessions: Arc<ListFeed>,
    },
}

/// What the session's log says about it that its events do not: when it was created and how
/// its first message starts.
pub struct SummaryBase {
    pub created_at: String,
    pub preview: Option<String>,
    /// When a task last started or ended (the creation time before any): what "recently active"
    /// sorts by. Loading, closing, renaming, archiving or changing settings leave it alone.
    pub updated_at: String,
    /// Started without a project.
    pub no_project: bool,
}

/// State readable without asking the hub.
pub struct HubShared {
    pub session: Arc<SessionShared>,
    pub busy: AtomicBool,
    /// Routines' runs under way: none shows, but the session stays loaded for them
    /// (routine-design §7.2).
    pub routine_runs: AtomicUsize,
    pub attached: AtomicU32,
    /// The session as the list shows it, kept current by the hub.
    pub summary: parking_lot::Mutex<SessionSummary>,
    /// When the session last became unused (no client attached, no task running), on
    /// [`idle_clock`]; 0 while it is in use or closing. A full server unloads the session
    /// unused the longest.
    pub idle_since: AtomicU64,
    /// Each MCP server's latest status in this session, for the 自定义 page (`mcp/list`).
    pub mcp: parking_lot::Mutex<std::collections::BTreeMap<String, her_protocol::McpServerInfo>>,
    /// The approval that waits for the user to do something in a page.
    pub handoff: parking_lot::Mutex<Option<Handoff>>,
    /// How the user's latest message starts: the task its tab group in their browser is named for.
    pub task: parking_lot::Mutex<Option<String>>,
    /// The session's live secure cards (weak so HubShared never keeps the kernel's internal channel alive).
    pub cards: Option<Weak<her_core::cards::Cards>>,
    done: watch::Receiver<bool>,
}

/// An approval that waits for the user to do something in a page.
pub struct Handoff {
    /// The sub-agent that asks, if one does.
    pub agent: Option<String>,
    pub call_id: String,
    /// What the user is asked to do.
    pub what: String,
}

impl Handoff {
    /// What says the user did it.
    pub fn done(&self) -> Op {
        let (call_id, decision) = (self.call_id.clone(), ApprovalDecision::Approve);
        match &self.agent {
            Some(agent) => Op::AgentApproval { agent: agent.clone(), call_id, decision },
            None => Op::Approval { call_id, decision },
        }
    }
}

/// An approval among those answered. Sessions choose their call ids apart from each other, so a
/// sub-agent's goes by its id too.
fn answered_key(agent: Option<&str>, call_id: &str) -> String {
    match agent {
        Some(agent) => format!("{agent}/{call_id}"),
        None => call_id.to_string(),
    }
}

/// Milliseconds since the first call, plus one, so that 0 can mean "in use".
pub fn idle_clock() -> u64 {
    static START: OnceLock<Instant> = OnceLock::new();
    START.get_or_init(Instant::now).elapsed().as_millis() as u64 + 1
}

impl HubShared {
    /// Waits until the hub has closed the session.
    pub async fn wait_closed(&self) {
        let mut done = self.done.clone();
        let _ = done.wait_for(|d| *d).await;
    }
}

#[derive(Clone)]
pub struct HubHandle {
    /// Commands travel boxed so that the channel's slots stay small while the hub is idle.
    pub(crate) tx: mpsc::Sender<Box<HubCmd>>,
    pub shared: Arc<HubShared>,
}

impl HubHandle {
    pub(crate) async fn send(&self, cmd: HubCmd) -> Result<(), RpcError> {
        self.tx
            .send(Box::new(cmd))
            .await
            .map_err(|_| errors::session_closed(&self.shared.session.id))
    }
}

struct Subscriber {
    conn: ConnHandle,
    filter: EventFilter,
}

struct Hub {
    shared: Arc<HubShared>,
    kernel: Option<Kernel>,
    ops: mpsc::Sender<Op>,
    mirror: SessionMirror,
    subscribers: Vec<Subscriber>,
    /// Approvals forwarded to the kernel and not yet confirmed by `approval_resolved`.
    answered: HashSet<String>,
    control: mpsc::Receiver<Box<HubCmd>>,
    control_open: bool,
    idle_after: Option<Duration>,
    idle_deadline: Option<tokio::time::Instant>,
    closing: bool,
    close_reason: DetachReason,
    close_waiters: Vec<oneshot::Sender<()>>,
    mode_waiters: Vec<(PermissionMode, Option<oneshot::Sender<()>>)>,
    /// Called with the session's last summary once it is closed.
    on_exit: Option<Box<dyn FnOnce(SessionSummary) + Send>>,
    done: watch::Sender<bool>,
    listing: Listing,
    base: SummaryBase,
    /// When the session last got busy: a task started while it was idle. Sub-agents keep it busy
    /// after that task ends, until `idle`.
    busy_since: Option<Timestamp>,
    /// Unique per-load epoch paired with `after_seq` for incremental `bots/open`.
    resume_epoch: String,
    /// Recent non-delta events kept for incremental resume.
    recent: VecDeque<Event>,
    /// Highest `seq` no longer in `recent` (any `after_seq >= recent_floor` is covered).
    recent_floor: u64,
}

fn next_resume_epoch() -> String {
    static NEXT: AtomicU64 = AtomicU64::new(1);
    let n = NEXT.fetch_add(1, Ordering::Relaxed);
    let pid = std::process::id();
    let ts = std::time::SystemTime::now()
        .duration_since(std::time::UNIX_EPOCH)
        .map_or(0, |d| d.as_millis() as u64);
    format!("e_{pid}_{ts}_{n}")
}

fn event_class(event: &Event) -> Option<EventClass> {
    match &event.msg {
        EventMsg::MessageDelta { delta, .. } => Some(match delta {
            her_protocol::Delta::Text { .. } => EventClass::TextDelta,
            her_protocol::Delta::Thinking { .. } => EventClass::ThinkingDelta,
            her_protocol::Delta::ToolCallStart { .. } | her_protocol::Delta::ToolCallArgs { .. } => {
                EventClass::ToolCallDelta
            }
        }),
        EventMsg::ToolProgress { .. } => Some(EventClass::ToolProgress),
        _ => None,
    }
}

fn excludes_all_deltas(filter: &EventFilter) -> bool {
    [
        EventClass::TextDelta,
        EventClass::ThinkingDelta,
        EventClass::ToolCallDelta,
        EventClass::ToolProgress,
    ]
    .iter()
    .all(|c| filter.exclude.contains(c))
}

/// Starts the hub of a freshly started or resumed kernel. `first` attaches before any event
/// is consumed, so its snapshot has sequence number 0 and it sees every event.
pub(crate) fn spawn(
    mut kernel: Kernel,
    transcript: Vec<TranscriptItem>,
    idle_after: Option<Duration>,
    first: Option<AttachRequest>,
    listing: Listing,
    base: SummaryBase,
    on_exit: Box<dyn FnOnce(SessionSummary) + Send>,
) -> HubHandle {
    let info = kernel.info();
    let (tx, control) = mpsc::channel(CONTROL_CAPACITY);
    let (done_tx, done_rx) = watch::channel(false);
    let mut mirror = SessionMirror::new(info, transcript);
    mirror.restore_agents(kernel.take_restored_agents());
    let shared = Arc::new(HubShared {
        session: SessionShared::new(&mirror.info().session_id),
        busy: AtomicBool::new(false),
        routine_runs: AtomicUsize::new(0),
        attached: AtomicU32::new(0),
        summary: parking_lot::Mutex::new(summary_of(&mirror, &base, true, 0)),
        idle_since: AtomicU64::new(0),
        mcp: parking_lot::Mutex::new(std::collections::BTreeMap::new()),
        handoff: parking_lot::Mutex::new(None),
        task: parking_lot::Mutex::new(mirror.last_user_text().map(|text| preview(&text))),
        cards: kernel.session_cards().as_ref().map(Arc::downgrade),
        done: done_rx,
    });
    let initial_seq = mirror.last_seq();
    let mut hub = Hub {
        shared: shared.clone(),
        ops: kernel.op_sender(),
        kernel: Some(kernel),
        mirror,
        subscribers: Vec::new(),
        answered: HashSet::new(),
        control,
        control_open: true,
        idle_after,
        idle_deadline: None,
        closing: false,
        close_reason: DetachReason::Closed,
        close_waiters: Vec::new(),
        mode_waiters: Vec::new(),
        on_exit: Some(on_exit),
        done: done_tx,
        listing,
        base,
        busy_since: None,
        resume_epoch: next_resume_epoch(),
        recent: VecDeque::new(),
        recent_floor: initial_seq,
    };
    if let Some(first) = first {
        hub.attach(first);
    }
    hub.update_idle();
    tokio::spawn(hub.run());
    HubHandle { tx, shared }
}

async fn next_event(kernel: &mut Option<Kernel>) -> Option<Event> {
    match kernel {
        Some(kernel) => kernel.next_event().await,
        None => std::future::pending().await,
    }
}

async fn sleep_until(deadline: Option<tokio::time::Instant>) {
    match deadline {
        Some(deadline) => tokio::time::sleep_until(deadline).await,
        None => std::future::pending().await,
    }
}

impl Hub {
    async fn run(mut self) {
        loop {
            let deadline = self.idle_deadline;
            tokio::select! {
                event = next_event(&mut self.kernel) => match event {
                    Some(event) => {
                        let closed = matches!(event.msg, EventMsg::SessionClosed);
                        self.dispatch(event);
                        if closed {
                            break;
                        }
                    }
                    None => break,
                },
                cmd = self.control.recv(), if self.control_open => match cmd {
                    Some(cmd) => self.handle(*cmd),
                    None => {
                        self.control_open = false;
                        self.begin_close(None);
                    }
                },
                _ = sleep_until(deadline), if deadline.is_some() => self.on_idle(),
            }
        }
        self.finish().await;
    }

    fn dispatch(&mut self, event: Event) {
        self.mirror.apply(&event);
        if let Listing::Bot { id, main, bots, routines, deliveries, .. } = &self.listing {
            if *main {
                bots.on_event(id, &event, &self.mirror);
                routines.on_event(id, &event);
            }
            deliveries.on_event(id, &event, &self.mirror);
        }
        // The session's approvals, and a sub-agent's as its `agent_event` carries them.
        let (agent, asked) = match &event.msg {
            EventMsg::AgentEvent { agent_id, event } => (Some(agent_id.as_str()), &event.msg),
            msg => (None, msg),
        };
        match asked {
            EventMsg::ApprovalRequested { call_id, name, args, .. } => {
                // The browser's tools are deferred: the model runs them through `call_tool`.
                let (name, args) = if name == "call_tool" { (args.get("name").and_then(|v| v.as_str()).unwrap_or_default(), args.get("arguments")) } else { (name.as_str(), Some(args)) };
                if let Some(what) = args.and_then(|a| a.get("user")).and_then(|v| v.as_str()).filter(|_| name == "browser_wait") {
                    *self.shared.handoff.lock() = Some(Handoff {
                        agent: agent.map(str::to_string),
                        call_id: call_id.clone(),
                        what: what.to_string(),
                    });
                }
            }
            EventMsg::ApprovalResolved { call_id, .. } => {
                self.answered.remove(&answered_key(agent, call_id));
                let mut handoff = self.shared.handoff.lock();
                if handoff.as_ref().is_some_and(|h| &h.call_id == call_id && h.agent.as_deref() == agent) {
                    *handoff = None;
                }
            }
            _ => {}
        }
        match &event.msg {
            EventMsg::McpServerStatus { server, state, tools, error, .. } => {
                self.shared.mcp.lock().insert(
                    server.clone(),
                    her_protocol::McpServerInfo { server: server.clone(), state: *state, tools: *tools, error: error.clone() },
                );
            }
            EventMsg::TaskStarted { .. } => {
                if !self.shared.busy.swap(true, Ordering::Relaxed) {
                    self.busy_since = Some(event.ts);
                }
                self.base.updated_at = list::rfc3339(event.ts);
            }
            // Sub-agents may still work after a task ends: busy until the session is idle.
            msg if msg.is_task_end() => self.base.updated_at = list::rfc3339(event.ts),
            EventMsg::Idle => {
                self.shared.busy.store(false, Ordering::Relaxed);
                self.busy_since = None;
            }
            _ => {}
        }
        if self.changes_summary(&event.msg) {
            self.publish();
        }
        if event_class(&event).is_none() {
            if self.recent.len() >= RECENT_EVENTS_CAP
                && let Some(evicted) = self.recent.pop_front()
            {
                self.recent_floor = self.recent_floor.max(evicted.seq);
            }
            self.recent.push_back(event.clone());
        }
        let settings_mode = match &event.msg {
            EventMsg::SettingsChanged { permission_mode, .. } => Some(*permission_mode),
            _ => None,
        };
        if !self.subscribers.is_empty() {
            let frame = Arc::new(EventFrame::new(self.shared.session.clone(), event));
            let class = frame.class();
            let mut dropped = Vec::new();
            for (i, sub) in self.subscribers.iter().enumerate() {
                if class.is_some_and(|c| sub.filter.exclude.contains(&c)) {
                    continue;
                }
                if let Err(err) = sub.conn.queue.push_event(frame.clone()) {
                    dropped.push((i, err));
                }
            }
            for (i, err) in dropped.into_iter().rev() {
                let sub = self.subscribers.remove(i);
                if err == PushError::Overflow {
                    tracing::warn!(session = %self.shared.session.id, conn = sub.conn.id, "connection fell behind; detached");
                    sub.conn.queue.push(Outgoing::Detached(self.detached(DetachReason::Overflow)));
                }
            }
            self.count_attached();
        }
        if let Some(mode) = settings_mode {
            self.mode_waiters.retain_mut(|(target, reply)| {
                if *target == mode {
                    if let Some(tx) = reply.take() {
                        let _ = tx.send(());
                    }
                    false
                } else {
                    true
                }
            });
            if let Listing::Bot { id, bots, sync_mode, .. } = &self.listing
                && bots.note_permission_mode(id, mode)
            {
                sync_mode(&self.shared.session.id, mode);
            }
        }
        self.update_idle();
    }

    /// Whether a list row would look different after this event. Output and progress do not
    /// count, so a long task does not flood the list.
    fn changes_summary(&mut self, msg: &EventMsg) -> bool {
        match msg {
            EventMsg::SessionStarted { .. }
            | EventMsg::TaskStarted { .. }
            | EventMsg::ApprovalRequested { .. }
            | EventMsg::ApprovalResolved { .. }
            | EventMsg::SettingsChanged { .. }
            | EventMsg::TitleChanged { .. }
            | EventMsg::ArchivedChanged { .. }
            | EventMsg::Idle => true,
            msg if msg.is_task_end() => true,
            // What a sub-agent asks shows in the list like the session's own.
            EventMsg::AgentEvent { event, .. } => matches!(event.msg, EventMsg::ApprovalRequested { .. } | EventMsg::ApprovalResolved { .. }),
            // Back before the first message: the one that takes its place becomes the preview.
            EventMsg::SessionRewound { .. } => {
                if !self.mirror.has_user_message() {
                    self.base.preview = None;
                }
                true
            }
            // A new session's first message becomes its preview.
            EventMsg::MessageCompleted {
                message: her_llm::Message::User(user),
                ..
            } if self.base.preview.is_none() => {
                self.base.preview = Some(preview(&user.text_content()));
                true
            }
            // The user's next words name its tab group anew.
            EventMsg::MessageCompleted {
                message: her_llm::Message::User(user),
                mail: None,
                ..
            } => self.shared.task.lock().as_deref() != Some(preview(&user.text_content()).as_str()),
            _ => false,
        }
    }

    fn publish(&self) {
        let mut summary = summary_of(&self.mirror, &self.base, true, self.subscribers.len() as u32);
        // Busy until the session is idle, as in session lists: sub-agents may outlive the task.
        // While they work, lists show the whole stretch as one running task.
        summary.busy = self.working();
        if summary.state == SessionState::Idle && self.mirror.agents_running() {
            summary.state = SessionState::Running;
        }
        if summary.state == SessionState::Running
            && let Some(since) = self.busy_since
        {
            summary.task_started_at = Some(list::rfc3339(since));
        }
        *self.shared.summary.lock() = summary.clone();
        *self.shared.task.lock() = self.mirror.last_user_text().map(|text| preview(&text));
        match &self.listing {
            Listing::Sessions(feed) => feed.publish(vec![summary], Vec::new()),
            Listing::Bot { sessions, .. } => sessions.observed(),
        }
    }

    fn detached(&self, reason: DetachReason) -> SessionDetachedParams {
        SessionDetachedParams {
            session_id: self.shared.session.id.to_string(),
            reason,
            last_seq: self.mirror.last_seq(),
        }
    }

    fn count_attached(&self) {
        self.shared.attached.store(self.subscribers.len() as u32, Ordering::Relaxed);
    }

    fn attach(&mut self, req: AttachRequest) {
        let last_seq = self.mirror.last_seq();
        let can_resume = req.resume.as_ref().is_some_and(|r| {
            r.session_id == self.shared.session.id.as_ref()
                && r.resume_epoch == self.resume_epoch
                && r.after_seq >= self.recent_floor
                && r.after_seq <= last_seq
                && (r.after_seq == last_seq || excludes_all_deltas(&req.filter))
        });
        if can_resume && let Some(resume) = &req.resume {
            let missed: Vec<Event> = self
                .recent
                .iter()
                .filter(|e| e.seq > resume.after_seq)
                .filter(|e| !event_class(e).is_some_and(|c| req.filter.exclude.contains(&c)))
                .cloned()
                .collect();
            req.conn.queue.push_all((req.respond)(AttachReply::Incremental {
                session_id: self.shared.session.id.as_ref(),
                resume_epoch: &self.resume_epoch,
                last_seq,
                events: &missed,
            }));
        } else {
            let snapshot = self.mirror.snapshot(req.history_limit);
            req.conn.queue.push_all((req.respond)(AttachReply::Snapshot {
                snapshot: &snapshot,
                resume_epoch: &self.resume_epoch,
            }));
        }
        self.subscribers.retain(|s| s.conn.id != req.conn.id);
        self.subscribers.push(Subscriber {
            conn: req.conn,
            filter: req.filter,
        });
        self.count_attached();
        self.update_idle();
    }

    fn handle(&mut self, cmd: HubCmd) {
        match cmd {
            HubCmd::Attach(req) => self.attach(req),
            HubCmd::Detach { conn, respond } => {
                self.subscribers.retain(|s| s.conn.id != conn.id);
                self.count_attached();
                if let Some(respond) = respond {
                    conn.queue.push_all(respond());
                }
                self.update_idle();
            }
            HubCmd::Op {
                conn,
                op,
                require_idle,
                respond,
            } => {
                let result = self.submit(conn.id, op, require_idle);
                conn.queue.push_all(respond(result));
            }
            // The user asked for it from the extension, which attaches to no session.
            HubCmd::FromExtension { op } => {
                if let Err(err) = self.apply(op, false) {
                    tracing::debug!(%err, "an operation from the extension");
                }
            }
            HubCmd::History { before, limit, reply } => {
                let _ = reply.send(self.mirror.history(&before, limit));
            }
            HubCmd::Transcript { reply } => {
                let _ = reply.send((self.mirror.info().clone(), self.mirror.transcript().to_vec()));
            }
            HubCmd::Info { reply } => {
                let _ = reply.send(self.mirror.info().clone());
            }
            HubCmd::Skills { reply } => {
                let skills = match &self.kernel {
                    Some(kernel) => kernel.skills(),
                    None => (Arc::from(Vec::new()), false),
                };
                let _ = reply.send(skills);
            }
            HubCmd::Tools { reply } => {
                let _ = reply.send(self.kernel.as_ref().map(|kernel| kernel.tools()).unwrap_or_default());
            }
            HubCmd::Context { reply } => {
                let _ = reply.send(self.kernel.as_ref().and_then(|kernel| kernel.context()));
            }
            HubCmd::FileScope { reply } => {
                let _ = reply.send(self.kernel.as_ref().and_then(|kernel| kernel.file_scope()));
            }
            HubCmd::Close { reply } => {
                self.close_reason = DetachReason::Closed;
                self.begin_close(reply);
            }
            HubCmd::Unload { reply } => {
                let _ = reply.send(self.unload_if_unused());
            }
            HubCmd::ConnGone { conn } => {
                self.subscribers.retain(|s| s.conn.id != conn);
                self.count_attached();
                self.update_idle();
            }
            HubCmd::System(settings) => {
                if let Some(kernel) = &self.kernel {
                    kernel.set_system_connectors(*settings);
                }
            }
            HubCmd::BotName { name } => {
                if let Some(kernel) = &self.kernel {
                    kernel.set_bot_name(name);
                }
            }
            HubCmd::Routines { text } => {
                if let Some(kernel) = &self.kernel {
                    kernel.set_routines(text);
                }
            }
            HubCmd::Memory => {
                if let Some(kernel) = &self.kernel {
                    kernel.refresh_memory();
                }
            }
            HubCmd::StartRun { run, reply } => {
                let started = match &self.kernel {
                    Some(kernel) if !self.closing => Some(kernel.start_run(run)),
                    _ => None,
                };
                if matches!(started, Some(Ok(_))) {
                    self.shared.routine_runs.fetch_add(1, Ordering::Relaxed);
                    self.update_idle();
                }
                let _ = reply.send(started);
            }
            HubCmd::StopRun { run_id } => {
                if let Some(kernel) = &self.kernel {
                    kernel.stop_run(&run_id);
                }
            }
            HubCmd::AddMcpServer { server, reply } => {
                let settled = self.kernel.as_ref().and_then(|kernel| kernel.add_mcp_server(*server));
                let _ = reply.send(settled.map(|settled| Box::pin(settled) as futures::future::BoxFuture<'static, ()>));
            }
            HubCmd::McpServers(servers) => {
                if let Some(kernel) = &self.kernel {
                    kernel.set_mcp_servers(servers);
                }
            }
            HubCmd::Cards { card_id, reply } => {
                let _ = reply.send(self.kernel.as_ref().and_then(|kernel| kernel.cards(&card_id)));
            }
            HubCmd::SiteLoginBrowser { own, url, reply } => {
                let result = self
                    .kernel
                    .as_ref()
                    .ok_or("The conversation is closed.")
                    .and_then(|kernel| kernel.site_login_browser(own, &url));
                let _ = reply.send(result);
            }
            HubCmd::RecordSiteLoginFill { own, target_id, origin, url, reply } => {
                if let Some(kernel) = &self.kernel {
                    kernel.record_filled_site_login(own, &target_id, &origin, &url);
                }
                let _ = reply.send(());
            }
            HubCmd::ClearSiteLoginFill { own, target_id, reply } => {
                if let Some(kernel) = &self.kernel {
                    kernel.clear_filled_site_login(own, &target_id);
                }
                let _ = reply.send(());
            }
            HubCmd::InvalidateSiteLogin { own, reason } => {
                if let Some(kernel) = &self.kernel {
                    kernel.invalidate_open_site_login(own, &reason);
                }
            }
            HubCmd::RunEnded => {
                self.shared.routine_runs.fetch_sub(1, Ordering::Relaxed);
                self.update_idle();
            }
            HubCmd::News { news, reply } => {
                let recorded = match &self.kernel {
                    Some(kernel) if !self.closing => Some(kernel.news(news.id, news.from, news.text)),
                    _ => None,
                };
                let _ = reply.send(recorded);
            }
            HubCmd::CheckSubmit { conn, require_idle, reply } => {
                let _ = reply.send(self.can_submit(conn, require_idle));
            }
            HubCmd::SetPermissionMode { mode, reply } => {
                if self.closing {
                    if let Some(tx) = reply {
                        let _ = tx.send(());
                    }
                } else if self.forward(Op::SetPermissionMode { mode }).is_ok() {
                    if let Some(tx) = reply {
                        self.mode_waiters.push((mode, Some(tx)));
                    }
                } else if let Some(tx) = reply {
                    let _ = tx.send(());
                }
            }
            HubCmd::Meta { op, reply } => {
                let result = if self.closing {
                    Err(errors::session_closed(&self.shared.session.id))
                } else {
                    self.forward(op)
                };
                let _ = reply.send(result);
            }
        }
    }

    fn can_submit(&self, conn: ConnId, require_idle: bool) -> Result<(), RpcError> {
        let id = &self.shared.session.id;
        if !self.subscribers.iter().any(|s| s.conn.id == conn) {
            return Err(errors::not_attached(id));
        }
        if self.closing {
            return Err(errors::session_closed(id));
        }
        if require_idle && self.mirror.busy() {
            return Err(errors::prompt_in_progress(id));
        }
        Ok(())
    }

    fn submit(&mut self, conn: ConnId, op: Op, require_idle: bool) -> Result<(), RpcError> {
        self.can_submit(conn, require_idle)?;
        self.apply(op, require_idle)
    }

    fn apply(&mut self, op: Op, require_idle: bool) -> Result<(), RpcError> {
        let id = &self.shared.session.id;
        if self.closing {
            return Err(errors::session_closed(id));
        }
        if require_idle && self.mirror.busy() {
            return Err(errors::prompt_in_progress(id));
        }
        match &op {
            Op::Prompt { id: Some(id), .. } if !her_protocol::valid_input_id(id) => {
                return Err(RpcError::invalid_params("a prompt's id is 1 to 64 of A-Z a-z 0-9 _ -"));
            }
            Op::Shutdown => {
                self.close_reason = DetachReason::Closed;
                self.begin_close(None);
                return Ok(());
            }
            Op::Approval { call_id, .. } => {
                if !self.mirror.approval_pending(call_id) || self.answered.contains(call_id) {
                    return Err(errors::approval_not_pending(call_id));
                }
                let call_id = call_id.clone();
                self.forward(op)?;
                self.answered.insert(call_id);
                return Ok(());
            }
            Op::AgentApproval { agent, call_id, .. } => {
                let key = answered_key(Some(agent), call_id);
                if !self.mirror.agent_approval_pending(agent, call_id) || self.answered.contains(&key) {
                    return Err(errors::approval_not_pending(call_id));
                }
                self.forward(op)?;
                self.answered.insert(key);
                return Ok(());
            }
            _ => {}
        }
        self.forward(op)
    }

    fn forward(&self, op: Op) -> Result<(), RpcError> {
        self.ops.try_send(op).map_err(|err| match err {
            TrySendError::Full(_) => errors::overloaded(),
            TrySendError::Closed(_) => errors::session_closed(&self.shared.session.id),
        })
    }

    fn unused(&self) -> bool {
        self.subscribers.is_empty() && !self.working() && self.shared.routine_runs.load(Ordering::Relaxed) == 0 && !self.closing
    }

    fn update_idle(&mut self) {
        let idle = self.unused();
        if !idle {
            self.shared.idle_since.store(0, Ordering::Relaxed);
        } else if self.shared.idle_since.load(Ordering::Relaxed) == 0 {
            self.shared.idle_since.store(idle_clock(), Ordering::Relaxed);
        }
        match (idle, self.idle_after) {
            (true, Some(after)) => {
                if self.idle_deadline.is_none() {
                    self.idle_deadline = Some(tokio::time::Instant::now() + after);
                }
            }
            _ => self.idle_deadline = None,
        }
    }

    /// A task runs, or sub-agents are still working.
    fn working(&self) -> bool {
        self.mirror.busy() || self.shared.busy.load(Ordering::Relaxed)
    }

    fn on_idle(&mut self) {
        self.idle_deadline = None;
        if self.unload_if_unused() {
            tracing::info!(session = %self.shared.session.id, "unloading idle session");
        }
    }

    /// Closes the session when nothing uses it. Its log is on disk, and resuming loads it again.
    fn unload_if_unused(&mut self) -> bool {
        if !self.unused() {
            return false;
        }
        self.close_reason = DetachReason::Unloaded;
        self.begin_close(None);
        true
    }

    fn begin_close(&mut self, reply: Option<oneshot::Sender<()>>) {
        if let Some(reply) = reply {
            self.close_waiters.push(reply);
        }
        if self.closing {
            return;
        }
        self.closing = true;
        self.idle_deadline = None;
        self.shared.idle_since.store(0, Ordering::Relaxed);
        match self.ops.try_send(Op::Shutdown) {
            Ok(()) => {}
            Err(TrySendError::Full(op)) => {
                let ops = self.ops.clone();
                tokio::spawn(async move {
                    let _ = ops.send(op).await;
                });
            }
            Err(TrySendError::Closed(_)) => {}
        }
    }

    async fn finish(mut self) {
        if let Some(kernel) = self.kernel.take() {
            // The session loop has ended; this waits for the log to be closed.
            let _ = kernel.shutdown().await;
        }
        self.shared.busy.store(false, Ordering::Relaxed);
        let reason = self.close_reason;
        for sub in std::mem::take(&mut self.subscribers) {
            sub.conn.queue.push(Outgoing::Detached(self.detached(reason)));
        }
        self.count_attached();
        if let Some(on_exit) = self.on_exit.take() {
            let mut last = summary_of(&self.mirror, &self.base, false, 0);
            last.task_started_at = None;
            on_exit(last);
        }
        for (_, waiter) in self.mode_waiters.drain(..) {
            if let Some(tx) = waiter {
                let _ = tx.send(());
            }
        }
        for waiter in self.close_waiters.drain(..) {
            let _ = waiter.send(());
        }
        let _ = self.done.send(true);
    }
}

/// The list row of a loaded session (or of one just closed, with `loaded` false).
fn summary_of(mirror: &SessionMirror, base: &SummaryBase, loaded: bool, attached: u32) -> SessionSummary {
    let info = mirror.info();
    let state = match mirror.state() {
        SessionState::Failed => SessionState::Failed,
        _ if !loaded => SessionState::Idle,
        state => state,
    };
    SessionSummary {
        session_id: info.session_id.clone(),
        cwd: info.cwd.clone(),
        no_project: base.no_project,
        created_at: base.created_at.clone(),
        updated_at: base.updated_at.clone(),
        preview: base.preview.clone(),
        title: info.title.clone(),
        state,
        model: (!info.model.is_empty()).then(|| info.model.clone()),
        archived: info.archived,
        task_started_at: mirror.task_started().map(list::rfc3339),
        loaded,
        busy: loaded && mirror.busy(),
        attached_clients: attached,
    }
}

/// The start of a first message, as a list shows it: its first line, at most 120 characters.
pub(crate) fn preview(text: &str) -> String {
    let line = text.lines().next().unwrap_or("").trim();
    let mut out: String = line.chars().take(120).collect();
    if out.len() < line.len() {
        out.push('…');
    }
    out
}
