//! Task lifecycle and the agent loop.

use futures::FutureExt;
use futures::StreamExt;
use her_llm::AssistantMessage;
use her_llm::Context;
use her_llm::ErrorKind;
use her_llm::LlmError;
use her_llm::Message;
use her_llm::MessageAccumulator;
use her_llm::Model;
use her_llm::RequestOptions;
use her_llm::StopReason;
use her_llm::StreamEvent;
use her_llm::ThinkingLevel;
use her_llm::ToolCall;
use her_llm::UsageTotals;
use her_llm::UserContent;
use her_llm::UserMessage;
use her_llm::now_ms;
use her_protocol::CompactionReason;
use her_protocol::CompletionReason;
use her_protocol::Delta;
use her_protocol::ErrorInfo;
use her_protocol::EventMsg;
use her_protocol::MailKind;
use her_protocol::PromptMode;
use her_protocol::Role;
use her_protocol::TaskTrigger;
use parking_lot::Mutex;
use std::panic::AssertUnwindSafe;
use std::sync::Arc;
use std::sync::atomic::AtomicBool;
use std::sync::atomic::Ordering;
use std::time::Duration;
use tokio::time::Instant;
use tokio_util::sync::CancellationToken;

use crate::agents::Mail;
use crate::bot::Owed;
use crate::commands::Command;
use crate::compaction;
use crate::compaction::CompactError;
use crate::hooks::TurnDecision;
use crate::session::ActiveTask;
use crate::session::Delivery;
use crate::session::Input;
use crate::session::Resend;
use crate::session::Session;
use crate::session::SessionState;
use crate::store::CardResolvedEntry;
use crate::store::EntryKind;
use crate::store::TaskStatus;
use crate::tool_exec;

/// After this many compactions in one task, the user hears that detail may be getting lost.
const MANY_COMPACTIONS: u32 = 3;

/// The failure of a bot's task that sent nothing, even reminded.
const NO_REPLY: &str = "no_reply";

pub(crate) struct TaskCtx {
    pub(crate) id: String,
    pub(crate) cancel: CancellationToken,
    /// The running turn's token, a child of `cancel`, shared with the session's `ActiveTask`:
    /// the model's reply and the tool calls stop on it, so `steer_now` ends the turn alone.
    turn: Arc<Mutex<CancellationToken>>,
    pub(crate) usage: Mutex<UsageTotals>,
    /// A call of the running batch asked to end the task after it (`ToolOutput::ends_task`).
    end_requested: AtomicBool,
}

impl TaskCtx {
    pub(crate) fn turn(&self) -> CancellationToken {
        self.turn.lock().clone()
    }

    pub(crate) fn request_end(&self) {
        self.end_requested.store(true, Ordering::Relaxed);
    }

    fn take_end_request(&self) -> bool {
        self.end_requested.swap(false, Ordering::Relaxed)
    }

    fn next_turn(&self) {
        *self.turn.lock() = self.cancel.child_token();
    }
}

pub(crate) enum TaskOutcome {
    Completed {
        last_message: Option<String>,
        reason: CompletionReason,
    },
    Failed(ErrorInfo),
    Interrupted,
}

/// What a task does.
enum Work {
    /// The agent loop, starting with this message (none: continue the current history).
    Prompt(Option<Input>),
    /// Only a compaction (`Op::Compact`, `/compact`, or idle warm-cache pre-compaction).
    Compact(CompactionReason),
    /// Only the context report (`/context`).
    Context,
}

/// A soft limit on starting more work. Never interrupt an in-flight write or
/// discard a reply that is already streaming. The caller owns the hard timeout.
#[derive(Clone, Copy)]
pub(crate) struct TimeBudget {
    started: Instant,
    tool_time: Duration,
}

// Scoped to the running tool batch. Recheck after approvals, queuing and between
// browser steps, without cancelling an operation that was already dispatched.
tokio::task_local! {
    static TOOL_DEADLINE: Instant;
}

pub(crate) fn tool_deadline() -> Option<Instant> {
    TOOL_DEADLINE.try_with(|deadline| *deadline).ok()
}

pub(crate) const RESERVED: &str = "Not executed. The remaining time is reserved for the final answer.";

pub(crate) fn check_budget() -> Result<(), her_tools::ToolError> {
    if tool_deadline().is_some_and(|deadline| Instant::now() >= deadline) {
        return Err(her_tools::ToolError::Failed(RESERVED.into()));
    }
    Ok(())
}

fn final_text(call: &ToolCall) -> bool {
    if call.name != crate::bot::SEND_TO_USER || call.arguments_error.is_some() {
        return false;
    }
    let args = call.arguments.to_value();
    args["text"].as_str().is_some_and(|s| !s.trim().is_empty())
        && (args["type"].is_null() || args["type"] == "text")
        && ["files", "options"].iter().all(|key| args[*key].is_null() || args[*key].as_array().is_some_and(Vec::is_empty))
        && (args["card"].is_null() || args["card"].as_str().is_some_and(|id| id.trim().is_empty()))
}

impl TimeBudget {
    fn new(ms: u64) -> Self {
        let total = Duration::from_millis(ms);
        let reserve = (total / 3).min(Duration::from_secs(120));
        Self { started: Instant::now(), tool_time: total - reserve }
    }

    fn finish(&self) -> bool {
        self.started.elapsed() >= self.tool_time
    }

    fn prepare(&self, ctx: &mut Context) -> bool {
        if self.finish() {
            ctx.system.push_str("\nThe remaining time is reserved for your final answer. Answer now from the evidence already collected. Cite verified sources, identify missing facts and unfinished steps, and do not guess or claim unconfirmed success.");
            return true;
        }
        if self.started.elapsed() >= self.tool_time / 2 {
            ctx.system.push_str("\nOver half the tool time has elapsed. Prioritize the user's essential questions. Reuse verified evidence and finish as soon as you can. Avoid repeated searches.");
        }
        false
    }
}

pub(crate) fn on_prompt(
    session: &Arc<Session>, input: Vec<UserContent>, mode: PromptMode, commands: bool, id: Option<String>, time_budget_ms: Option<u64>,
) {
    // Taken once: a front end sending it again (its answer lost) changes nothing.
    if let Some(id) = &id {
        let mut state = session.state.lock();
        if state.knows_input(id) {
            return;
        }
        state.taken_inputs.insert(id.clone());
    }
    let mut skills = Vec::new();
    if commands {
        let known = session.state.lock().skills.clone();
        match crate::commands::resolve(&input, &known, &session.config.limits) {
            Command::Compact => return on_compact_command(session),
            Command::Context => return on_context_command(session),
            Command::Prompt { skills: loaded, warnings } => {
                for warning in warnings {
                    session.warn(warning);
                }
                skills = loaded;
            }
        }
    }
    let message = {
        let mut state = session.state.lock();
        // New input ends the hold after an interruption.
        state.hold = false;
        let message = Input {
            time_budget: time_budget_ms.map(TimeBudget::new),
            id: id.unwrap_or_else(|| state.input_id()),
            message: UserMessage {
                content: input,
                ts: now_ms(),
            },
            skills,
        };
        if state.active_task.is_some() {
            match mode {
                PromptMode::Steer => state.steer.push_back(message),
                PromptMode::FollowUp => state.follow_up.push_back(message),
            }
            session.emit_queue(&state);
            session.input_seq.send_modify(|n| *n += 1);
            return;
        }
        message
    };
    start_task(session, Some(message));
}

/// `resend`: starts again from an earlier message of the user's. Everything happens now, as one
/// step: a running task stops first, and then the conversation goes back and the new input
/// starts the next task. Until then the session is as it was.
pub(crate) fn on_resend(session: &Arc<Session>, message_id: String, input: Vec<UserContent>, commands: bool) {
    {
        let state = session.state.lock();
        let refused = if state.bot.is_some() {
            Some("a bot's conversation does not go back")
        } else if state.pending_resend.is_some() {
            Some("another resend is waiting for the running task to stop")
        } else if !state.has_user_message(&message_id) {
            Some("that message is not in the conversation")
        } else if input.iter().all(|c| matches!(c, UserContent::Text { text } if text.trim().is_empty())) {
            Some("there is nothing to send")
        } else {
            None
        };
        if let Some(why) = refused {
            return session.reject_resend(why);
        }
    }
    let mut skills = Vec::new();
    if commands {
        let known = session.state.lock().skills.clone();
        match crate::commands::resolve(&input, &known, &session.config.limits) {
            // Not a message: sending it from there would go back and send nothing.
            Command::Compact | Command::Context => return session.reject_resend("a command is not a message"),
            Command::Prompt { skills: loaded, warnings } => {
                for warning in warnings {
                    session.warn(warning);
                }
                skills = loaded;
            }
        }
    }
    let next = {
        let mut guard = session.state.lock();
        let state = &mut *guard;
        let resend = Resend {
            target: message_id,
            input: Input {
                time_budget: None,
                id: state.input_id(),
                message: UserMessage {
                    content: input,
                    ts: now_ms(),
                },
                skills,
            },
        };
        match &state.active_task {
            // This alone, not the sub-agents as a stop does: those started earlier work on.
            Some(task) => {
                task.cancel.cancel();
                state.pending_resend = Some(resend);
                None
            }
            None => Some(go_back(session, state, resend)),
        }
    };
    if let Some((task, input)) = next {
        launch(session, task, Work::Prompt(Some(input)), TaskTrigger::User);
    }
}

/// Goes back as `resend` says, and reserves the task that goes on from there. Under the state
/// lock, so that input arriving meanwhile waits for that task.
fn go_back(session: &Session, state: &mut SessionState, resend: Resend) -> (TaskCtx, Input) {
    let returned_input = hand_back(session, state);
    session.rewind(state, &resend.target, returned_input);
    (reserve(state), resend.input)
}

/// A sub-agent's report or message arrived. It joins the history at the next turn boundary, or
/// starts a task when nothing runs and it is the kind that does.
pub(crate) fn on_mail(session: &Arc<Session>, mail: Mail) {
    // From an agent a `resend` removed, it belongs to what was taken back; a sub-agent's session,
    // with no list of its own, hears only from agents at work. A routine's run is on
    // no such list, and a bot's conversation does not go back. News comes from outside the tree.
    let news = mail.info.kind == MailKind::News;
    let kept = news || mail.info.kind == MailKind::Routine || session.agents.as_ref().is_none_or(|tree| tree.has(&mail.info.from.id));
    let wake = {
        let mut state = session.state.lock();
        if kept {
            state.inbox.push_back(Delivery::Mail(mail));
        }
        state.active_task.is_none() && state.has_waking_mail()
    };
    // No agent counted news as on its way.
    if !news && let Some(tree) = &session.agents {
        tree.mail_received();
    }
    if wake {
        start(session, Work::Prompt(None), TaskTrigger::Mail);
    } else {
        session.check_idle();
    }
}

/// A card of the session ended. User-answered cards start a task when nothing runs; cards that
/// timed out (`expired`) with no sub-agent waiting, or while the session is held after a stop,
/// join the history quietly and wait for the next user turn.
pub(crate) fn on_card(session: &Arc<Session>, card: Box<CardResolvedEntry>) {
    let sub_agents_busy = session.agents.as_ref().is_some_and(|tree| !tree.settled());
    let wake = {
        let mut state = session.state.lock();
        let should_wake = !state.hold && (card.outcome != "expired" || sub_agents_busy);
        if state.active_task.is_none() && !should_wake {
            let id = state.history.new_id();
            let entry = state.history.append(id, EntryKind::CardResolved(card), now_ms());
            session.writer.append(entry);
            false
        } else {
            state.inbox.push_back(Delivery::Card { card, wake: should_wake });
            state.active_task.is_none() && state.has_waking_mail()
        }
    };
    if wake {
        start(session, Work::Prompt(None), TaskTrigger::Mail);
    } else {
        session.check_idle();
    }
}

pub(crate) fn on_continue(session: &Arc<Session>) {
    if session.is_busy() {
        session.warn("a task is already running");
        return;
    }
    match session.build_context().messages.last() {
        Some(Message::User(_)) | Some(Message::ToolResult(_)) => start_task(session, None),
        // A bot that ended up silent: retrying asks it again (bot-design §3.11).
        _ => match session.owed().reminder() {
            Some(reminder) => {
                session.record(reminder);
                start_task(session, None);
            }
            None => session.warn("nothing to continue: the conversation already ends with a complete reply"),
        },
    }
}

pub(crate) fn on_compact(session: &Arc<Session>) {
    if session.is_busy() {
        session.warn("a task is running; compact after it ends");
        return;
    }
    if !compaction::can_compact(session) {
        session.warn("nothing to compact");
        return;
    }
    start(session, Work::Compact(CompactionReason::Manual), TaskTrigger::User);
}

/// `/compact` typed as a message. Unlike `Op::Compact` it runs as a task even when there is
/// nothing to compact, so that a front end waiting for the reply (ACP, `her exec`) gets one.
fn on_compact_command(session: &Arc<Session>) {
    if session.is_busy() {
        // The running task's end answers the front end.
        session.warn("a task is running; compact after it ends");
        return;
    }
    start(session, Work::Compact(CompactionReason::Manual), TaskTrigger::User);
}

/// `/context` typed as a message: the report, in a task of its own so that a front end waiting
/// for the reply gets one; while a task runs, the report alone (that task's end answers).
fn on_context_command(session: &Arc<Session>) {
    if session.is_busy() {
        session.emit(EventMsg::ContextReported {
            report: session.context_report(),
        });
        return;
    }
    start(session, Work::Context, TaskTrigger::User);
}

pub(crate) fn start_task(session: &Arc<Session>, input: Option<Input>) {
    start(session, Work::Prompt(input), TaskTrigger::User);
}

fn start(session: &Arc<Session>, work: Work, trigger: TaskTrigger) {
    let task = reserve(&mut session.state.lock());
    launch(session, task, work, trigger);
}

/// Makes the session busy with a new task. Under the state lock, so that input arriving
/// meanwhile waits for it instead of starting a task of its own.
fn reserve(state: &mut SessionState) -> TaskCtx {
    if let Some(idle_timer) = state.idle_compact.take() {
        idle_timer.cancel();
    }
    let cancel = CancellationToken::new();
    let turn = Arc::new(Mutex::new(cancel.child_token()));
    state.idle = false;
    state.next_task_no += 1;
    let id = format!("t{}", state.next_task_no);
    state.active_task = Some(ActiveTask {
        id: id.clone(),
        cancel: cancel.clone(),
        turn: turn.clone(),
        handle: None,
    });
    TaskCtx {
        id,
        cancel,
        turn,
        usage: Mutex::new(UsageTotals::default()),
        end_requested: AtomicBool::new(false),
    }
}

fn launch(session: &Arc<Session>, task: TaskCtx, work: Work, trigger: TaskTrigger) {
    let id = task.id.clone();
    let handle = tokio::spawn(task_main(session.clone(), task, work, trigger));
    let mut state = session.state.lock();
    if let Some(active) = state.active_task.as_mut()
        && active.id == id
    {
        active.handle = Some(handle);
    }
}

async fn task_main(session: Arc<Session>, task: TaskCtx, work: Work, trigger: TaskTrigger) {
    if let Some(cards) = session.tool_state.get::<crate::cards::Cards>() {
        cards.task_started(trigger);
    }
    session.emit(EventMsg::TaskStarted {
        task_id: task.id.clone(),
        trigger,
    });
    // A report changes nothing: the log keeps no trace of it.
    let recorded = !matches!(work, Work::Context);
    if recorded {
        session.record(EntryKind::Task {
            task_id: task.id.clone(),
            status: TaskStatus::Started,
            error: None,
            reason: None,
            usage: None,
        });
    }
    let run = async {
        match work {
            Work::Prompt(input) => run_task(&session, &task, input).await,
            Work::Compact(reason) => run_compaction(&session, &task, reason).await,
            Work::Context => {
                session.emit(EventMsg::ContextReported {
                    report: session.context_report(),
                });
                TaskOutcome::Completed {
                    last_message: None,
                    reason: CompletionReason::Done,
                }
            }
        }
    };
    let outcome = match AssertUnwindSafe(run).catch_unwind().await {
        Ok(outcome) => outcome,
        Err(panic) => {
            let message = panic
                .downcast_ref::<&str>()
                .map(|s| s.to_string())
                .or_else(|| panic.downcast_ref::<String>().cloned())
                .unwrap_or_else(|| "unknown panic".to_string());
            tracing::error!(task = %task.id, %message, "task panicked");
            TaskOutcome::Failed(ErrorInfo::new("internal", format!("internal error: {message}")))
        }
    };
    finish_task(&session, &task, outcome, recorded).await;
}

async fn finish_task(session: &Arc<Session>, task: &TaskCtx, outcome: TaskOutcome, recorded: bool) {
    if let Some(cards) = session.tool_state.get::<crate::cards::Cards>() {
        cards.task_ended();
    }
    let (status, error, reason) = match &outcome {
        TaskOutcome::Completed { reason, .. } => (TaskStatus::Completed, None, Some(*reason)),
        TaskOutcome::Failed(error) => (TaskStatus::Failed, Some(error.clone()), None),
        TaskOutcome::Interrupted => (TaskStatus::Interrupted, None, None),
    };
    let usage = task.usage.lock().clone();
    if recorded {
        session.record(EntryKind::Task {
            task_id: task.id.clone(),
            status,
            error: error.map(Box::new),
            reason,
            usage: Some(Box::new(usage.clone())),
        });
        if let Err(err) = session.writer.sync().await {
            session.warn(format!("failed to save the session log: {err}"));
        }
    }
    let next = {
        let mut guard = session.state.lock();
        let state = &mut *guard;
        if state.active_task.as_ref().is_some_and(|t| t.id == task.id) {
            state.active_task = None;
        }
        // No call is open now, and the next boundary may be a long way off.
        session.write_all_told(state);
        // A `resend` waited for this end, however it came: it takes what still waits, below.
        let resend = state.pending_resend.take();
        let going_back = resend.is_some();
        let next_input = match outcome {
            TaskOutcome::Completed { last_message, reason } => {
                session.emit(EventMsg::TaskCompleted {
                    task_id: task.id.clone(),
                    usage,
                    last_message,
                    reason,
                });
                if going_back { None } else { take_next(session, state) }
            }
            TaskOutcome::Failed(error) => {
                // A bot's silence says nothing against the model: input that came after the task's
                // last look at the queue is answered, as it is a moment later (bot-design §3.11).
                let silent = error.kind == NO_REPLY;
                let returned_input = if going_back || silent { Vec::new() } else { hand_back(session, state) };
                session.emit(EventMsg::TaskFailed {
                    task_id: task.id.clone(),
                    error,
                    usage,
                    returned_input,
                });
                if silent { take_next(session, state) } else { None }
            }
            TaskOutcome::Interrupted => {
                let returned_input = if going_back { Vec::new() } else { hand_back(session, state) };
                // Stopped on purpose: reports do not restart the work until new input arrives.
                state.hold = !going_back;
                session.emit(EventMsg::TaskInterrupted {
                    task_id: task.id.clone(),
                    returned_input,
                    usage,
                });
                None
            }
        };
        // Reports that arrived while the reply was being written start a task of their own,
        // after the reply is complete. The next task is the session's before the lock goes, so
        // input arriving meanwhile waits for it instead of starting another.
        match (resend, next_input) {
            (Some(resend), _) => {
                let (next, input) = go_back(session, state, resend);
                Some((next, Work::Prompt(Some(input)), TaskTrigger::User))
            }
            (None, Some(input)) => Some((reserve(state), Work::Prompt(Some(input)), TaskTrigger::User)),
            (None, None) if state.has_waking_mail() => Some((reserve(state), Work::Prompt(None), TaskTrigger::Mail)),
            (None, None) => None,
        }
    };
    match next {
        Some((task, work, trigger)) => launch(session, task, work, trigger),
        None => {
            crate::browser::task_ended(&session.tool_state);
            session.check_idle();
            schedule_idle_compaction(session);
        }
    }
}

const WARM_CACHE_WINDOW: std::time::Duration = std::time::Duration::from_secs(240);

/// When a bot's conversation enters `Idle` past `bot_idle_message_tokens` while its provider
/// prompt cache is still warm, waits `bot_idle_delay` and pre-compacts quietly unless new work
/// arrives first.
fn schedule_idle_compaction(session: &Arc<Session>) {
    if !session.config.compaction.enabled || session.config.compaction.bot_idle_message_tokens == 0 {
        return;
    }
    if !session.is_bot() || !session.cache_warm(WARM_CACHE_WINDOW) || !compaction::can_compact(session) {
        return;
    }
    let fixed = crate::budget::scale(session.fixed_tokens(), session.estimate_ratio());
    let dynamic = session.budget().usage.tokens.saturating_sub(fixed);
    if dynamic < session.config.compaction.bot_idle_message_tokens {
        return;
    }
    let cancel = CancellationToken::new();
    {
        let mut state = session.state.lock();
        if !state.idle || state.hold || state.active_task.is_some() {
            return;
        }
        if let Some(prev) = state.idle_compact.replace(cancel.clone()) {
            prev.cancel();
        }
    }
    let delay = session.config.compaction.bot_idle_delay;
    let session = session.clone();
    tokio::spawn(async move {
        tokio::select! {
            _ = cancel.cancelled() => return,
            _ = tokio::time::sleep(delay) => {}
        }
        if !session.cache_warm(WARM_CACHE_WINDOW) || !compaction::can_compact(&session) {
            return;
        }
        let next = {
            let mut guard = session.state.lock();
            let state = &mut *guard;
            if cancel.is_cancelled()
                || !state.idle
                || state.hold
                || state.active_task.is_some()
                || !state.steer.is_empty()
                || !state.follow_up.is_empty()
                || state.has_waking_mail()
            {
                None
            } else {
                state.idle_compact = None;
                Some(reserve(state))
            }
        };
        if let Some(task) = next {
            launch(&session, task, Work::Compact(CompactionReason::Idle), TaskTrigger::Mail);
        }
    });
}

/// Input that arrived after the last turn boundary starts the next task.
fn take_next(session: &Session, state: &mut SessionState) -> Option<Input> {
    let next = state.steer.pop_front().or_else(|| state.follow_up.pop_front());
    if next.is_some() {
        session.emit_queue(state);
    }
    next
}

/// A task that ends early hands what still waits back to the front end, in the order it would
/// have joined the history.
fn hand_back(session: &Session, state: &mut SessionState) -> Vec<UserMessage> {
    if state.steer.is_empty() && state.follow_up.is_empty() {
        return Vec::new();
    }
    let returned = state
        .steer
        .drain(..)
        .chain(state.follow_up.drain(..))
        .map(|input| input.message)
        .collect();
    session.emit_queue(state);
    returned
}

/// Compaction state of one task.
#[derive(Default)]
struct Compactions {
    /// Compacted since the last successful response. Compacting again before a response could
    /// not shrink the context further, so it is not tried: no compaction loops.
    since_response: bool,
    /// Compactions in this task.
    count: u32,
}

impl Compactions {
    fn done(&mut self, session: &Session) {
        self.since_response = true;
        self.count += 1;
        if self.count == MANY_COMPACTIONS {
            session.warn(format!(
                "the context has been compacted {MANY_COMPACTIONS} times in this task; summaries lose detail \
                 each time, so consider splitting the task or a model with a larger window"
            ));
        }
    }
}

async fn run_task(session: &Arc<Session>, task: &TaskCtx, input: Option<Input>) -> TaskOutcome {
    // A new date first, then reports that arrived before this task, then the input that
    // started it.
    session.note_date();
    session.deliver_mail();
    let mut budget = input.as_ref().and_then(|i| i.time_budget);
    let mut browser = input.as_ref().map(|i| crate::browser_progress::Progress::new(&i.message.text_content())).unwrap_or_default();
    if let Some(message) = input {
        session.record_user(message);
    }
    let max_turns = session.config.max_turns;
    let mut turn: u32 = 0;
    let mut last_message: Option<String> = None;
    let mut compactions = Compactions::default();
    let mut reminded = false;
    // The next request is a reminder's: what came meanwhile joins after it.
    let mut hold_input = false;
    let mut pilot_windows = None;
    loop {
        // Turn boundary: reports first, then queued steering input, so the user has the last word.
        if !hold_input {
            // A routine's report is new, as the owner's next words are.
            if session.deliver_mail() {
                reminded = false;
            }
            for message in session.take_steer() {
                budget = message.time_budget.or(budget);
                browser = crate::browser_progress::Progress::new(&message.message.text_content());
                session.record_user(message);
                // The owner's next words count anew.
                reminded = false;
            }
        }
        session.apply_pending_model();
        // System connectors' and MCP tools join or change only here, between requests.
        session.prepare_system();
        if let Some(desktop) = session.tool_state.get::<crate::desktop::DesktopHandle>() {
            desktop.spawn_prewarm(task.cancel.clone());
        }
        if let Err(error) = session.prepare_mcp(&task.cancel, turn == 0).await {
            return TaskOutcome::Failed(error);
        }
        if task.cancel.is_cancelled() {
            return TaskOutcome::Interrupted;
        }
        // First-tier cold-cache pruning for a bot's conversation: fold old settled bulky tool
        // outputs and reports once the provider cache has expired, before measuring compaction.
        if turn == 0
            && session.is_bot()
            && session.quiet()
            && let Some((up_to, _)) = session.with_branch(|branch| {
                crate::context::plan_context_trim(
                    branch,
                    crate::context::TRIM_KEEP_RECENT_TASKS,
                    crate::context::TRIM_MIN_SAVED_TOKENS,
                )
            })
        {
            session.record(EntryKind::ContextTrim { up_to });
        }
        // Every request is checked first: each turn, each new task, after a resume.
        if let Err(outcome) = check_context(session, task, &mut compactions).await {
            return outcome;
        }
        // A bot's memory changes its system prompt, which is free only while no provider still
        // caches the conversation (docs/her-memory.md §4).
        if turn == 0 && session.quiet() {
            session.refresh_memory();
        }
        // Past midnight, or a compaction left only the system prompt's date; the same for a
        // bot's name.
        session.note_date();
        session.note_bot_name();
        session.note_routines();
        // The turn starts: `steer_now` ends it alone. Steering input that came while the MCP
        // servers or a compaction were awaited makes this request too.
        task.next_turn();
        if !hold_input {
            for message in session.take_steer() {
                budget = message.time_budget.or(budget);
                browser = crate::browser_progress::Progress::new(&message.message.text_content());
                session.record_user(message);
                reminded = false;
            }
        }
        hold_input = false;
        let (model, thinking) = session.current_model();
        let mut ctx = session.build_context();
        let bot = session.is_bot();
        let answer_only = browser.prepare(&mut ctx) || budget.is_some_and(|b| b.prepare(&mut ctx));
        if answer_only {
            ctx.tools.retain(|tool| bot && tool.name == crate::bot::SEND_TO_USER);
            if bot {
                ctx.system.push_str("\nDeliver the final answer now with exactly one send_to_user call (text only, end_turn true). No other actions.");
            }
        }
        if !answer_only && !bot && !session.sub_agent && budget.is_none() {
            if turn == 0 {
                pilot_windows = crate::desktop::initial_observations(session, task, &ctx, &model).await;
            }
            pilot_windows = pilot_windows.filter(|windows| windows.attach(session, &mut ctx, &model));
        } else {
            pilot_windows = None;
        }
        let _pilot_warmup = pilot_windows.as_ref().and_then(|windows| windows.warm(session));
        let estimated = session.estimate_request(&ctx);
        session.emit(EventMsg::TurnStarted {
            task_id: task.id.clone(),
            turn,
            context: Some(session.budget().usage),
        });
        let message = stream_turn(session, task, &model, thinking, ctx, &browser).await;
        match message.stop_reason {
            StopReason::Aborted => {
                end_turn(session, task, turn, &message);
                if task.cancel.is_cancelled() {
                    return TaskOutcome::Interrupted;
                }
                // `steer_now` ended the reply: the steering input goes in at the boundary.
                turn += 1;
                continue;
            }
            StopReason::Error => {
                end_turn(session, task, turn, &message);
                let overflow = message.error.as_ref().is_some_and(|e| e.kind == ErrorKind::ContextOverflow);
                let enabled = session.config.compaction.enabled;
                if overflow && enabled && !compactions.since_response {
                    // Compact, then retry once: the guard stops a second overflow from
                    // compacting again.
                    match compaction::compact(session, task, CompactionReason::Overflow, None).await {
                        Ok(()) => {
                            compactions.done(session);
                            turn += 1;
                            continue;
                        }
                        Err(CompactError::Interrupted) => return TaskOutcome::Interrupted,
                        Err(CompactError::Failed(_)) => {}
                    }
                }
                let mut error = message
                    .error
                    .as_deref()
                    .map(ErrorInfo::from)
                    .unwrap_or_else(|| ErrorInfo::new("unknown", "the model request failed"));
                if overflow {
                    // The next request compacts first.
                    error.retryable = enabled;
                }
                return TaskOutcome::Failed(error);
            }
            StopReason::Stop | StopReason::Length | StopReason::ToolUse => {
                compactions.since_response = false;
                session.calibrate(&message.usage, estimated);
            }
        }
        let text = message.text();
        if !text.trim().is_empty() {
            last_message = Some(text);
        }
        let calls: Vec<ToolCall> = message.tool_calls().into_iter().cloned().collect();
        let delivery = bot && calls.len() == 1 && final_text(&calls[0]);
        let mut failed: Vec<String> = Vec::new();
        let mut verified_reply = None;
        if !calls.is_empty() {
            let blocked_retry = browser.retry_blocked(&calls);
            let results = if answer_only && !delivery {
                tool_exec::reject_all(session, &calls, "Answer only. No more actions are allowed in this response.")
            } else if !delivery && budget.is_some_and(|b| b.finish()) {
                tool_exec::reject_all(session, &calls, RESERVED)
            } else if blocked_retry {
                tool_exec::reject_all(session, &calls, "Identical failed call blocked. Use tool_search, correct the arguments, or report the blocker.")
            } else if message.stop_reason == StopReason::Length {
                tool_exec::reject_all(session, &calls, tool_exec::TRUNCATED_CALL)
            } else {
                let run = tool_exec::execute_batch(session, task, calls.clone());
                match budget {
                    Some(b) if !delivery => TOOL_DEADLINE.scope(b.started + b.tool_time, run).await,
                    _ => run.await,
                }
            };
            failed = results.iter().filter(|result| result.is_error).map(|result| result.call_id.clone()).collect();
            // Persistent bots always deliver through send_to_user. A standalone
            // model may supply its own conditional reply with a single verified call.
            if !bot && !session.sub_agent && !answer_only && budget.is_none() && message.text().trim().is_empty() {
                verified_reply = crate::desktop::verified_reply(&calls, &results);
            }
            for result in results {
                if !answer_only && !blocked_retry && let Some(call) = calls.iter().find(|c| c.id == result.call_id) {
                    browser.observe(call, &result);
                }
                session.record(EntryKind::message(Message::ToolResult(result)));
            }
            if !answer_only {
                browser.end_batch(failed.len() == calls.len(), blocked_retry);
            }
        }
        // Taken now, so that it never outlives its batch.
        let mut last_word = task.take_end_request() || (delivery && failed.is_empty() && (answer_only || budget.is_some_and(|b| b.finish())));
        // A bot's note to its memory (docs/her-memory.md §5). One that failed keeps the turn
        // open, whatever a send beside it said, so the model can write it again. A step of
        // nothing but notes ends the turn once the owner has their reply: there is nothing
        // more to say about them.
        let notes: Vec<&ToolCall> = calls.iter().filter(|call| session.is_own_note(call)).collect();
        if notes.iter().any(|call| failed.contains(&call.id)) {
            last_word = false;
        } else if !notes.is_empty() && notes.len() == calls.len() && session.owed() == Owed::Nothing {
            last_word = true;
        }
        end_turn(session, task, turn, &message);
        if task.cancel.is_cancelled() {
            return TaskOutcome::Interrupted;
        }
        match finish_turn_hooks(session, &message).await {
            TurnDecision::End => {
                return TaskOutcome::Completed {
                    last_message,
                    reason: CompletionReason::Hook,
                };
            }
            TurnDecision::Continue => {
                turn += 1;
                continue;
            }
            TurnDecision::Default => {}
        }
        if let Some(reply) = verified_reply
            && !session.has_steer() && !task.turn().is_cancelled()
        {
            let response = AssistantMessage {
                content: vec![her_llm::AssistantContent::Text { text: reply.clone() }],
                provider: message.provider.clone(), api: message.api.clone(), model: message.model.clone(),
                response_id: None, usage: Default::default(), stop_reason: StopReason::Stop,
                error: None, ts: now_ms(), duration_ms: None,
            };
            let id = session.allocate_id();
            session.emit(EventMsg::MessageStarted { message_id: id.clone(), role: Role::Assistant });
            session.emit(EventMsg::MessageDelta { message_id: id.clone(), delta: Delta::Text { index: 0, text: reply.clone() } });
            record_assistant(session, id, Arc::new(response));
            return TaskOutcome::Completed { last_message: Some(reply), reason: CompletionReason::Done };
        }
        // A call said this was its last word (bot-design §3.3); input that came meanwhile is
        // answered first.
        if last_word && !session.has_steer() {
            return TaskOutcome::Completed {
                last_message,
                reason: CompletionReason::Done,
            };
        }
        if max_turns > 0 && turn + 1 >= max_turns {
            session.warn(format!("stopped after {max_turns} turns (max_turns)"));
            return TaskOutcome::Completed {
                last_message,
                reason: CompletionReason::MaxTurns,
            };
        }
        // A bot can correct a rejected call once using the usual unanswered
        // message reminder below. Keep the restricted tool list for that turn.
        let rejected = answer_only && !calls.is_empty() && !session.has_steer();
        if !calls.is_empty() && !rejected {
            turn += 1;
            continue;
        }
        if !rejected && !bot && !session.has_steer() && message.stop_reason == StopReason::Stop
            && browser.needs_rewrite(&message.text())
        {
            browser.rewrite();
            turn += 1;
            continue;
        }
        // No executable calls remain. A bot that has not answered its owner's latest
        // message is reminded once, before anything that came meanwhile joins: a reply to the
        // next message would count as answering this one too (bot-design §3.11).
        let owed = if message.stop_reason == StopReason::Length { Owed::Nothing } else { session.owed() };
        let reminder = owed.reminder();
        if !reminded && let Some(reminder) = &reminder {
            reminded = true;
            hold_input = true;
            session.record(reminder.clone());
            turn += 1;
            continue;
        }
        if rejected {
            return TaskOutcome::Failed(ErrorInfo::new("unexpected_tool", "The model called a tool during a text-only reply."));
        }
        if session.has_steer() {
            turn += 1;
            continue;
        }
        if let Some(message) = session.take_follow_up() {
            budget = message.time_budget;
            browser = crate::browser_progress::Progress::new(&message.message.text_content());
            session.record_user(message);
            reminded = false;
            turn += 1;
            continue;
        }
        match owed {
            // Reminded and still silent, with nothing else to answer: the owner is told rather than
            // left waiting (D-321).
            Owed::Reply | Owed::RoutineReport => {
                let mut error = ErrorInfo::new(NO_REPLY, "the model ended its turn without sending a reply");
                error.retryable = true;
                return TaskOutcome::Failed(error);
            }
            // What came of its work gets one reminder too, once nothing newer is waiting; it may
            // have nothing worth telling (bot-turn-design §6).
            Owed::Delivery if !reminded => {
                reminded = true;
                session.record(EntryKind::Undelivered);
                turn += 1;
                continue;
            }
            _ => {}
        }
        let reason = if message.stop_reason == StopReason::Length {
            session.warn("the reply was cut off by the output token limit");
            CompletionReason::OutputLimit
        } else {
            CompletionReason::Done
        };
        return TaskOutcome::Completed { last_message, reason };
    }
}

/// Compacts before a request when the context reached the soft limit, or when one more turn
/// like the last would not fit. `Err` ends the task.
async fn check_context(session: &Arc<Session>, task: &TaskCtx, compactions: &mut Compactions) -> Result<(), TaskOutcome> {
    if !session.config.compaction.enabled {
        return Ok(());
    }
    let budget = session.budget();
    let usage = budget.usage;
    if !budget.needs_compaction() {
        return Ok(());
    }
    let too_large = |message: String| {
        let mut error = ErrorInfo::new("context_overflow", message);
        error.retryable = true;
        TaskOutcome::Failed(error)
    };
    if compactions.since_response {
        if usage.tokens >= usage.hard_limit {
            return Err(too_large(format!(
                "the context is still too large after compaction (about {} tokens, the limit is {})",
                usage.tokens, usage.hard_limit
            )));
        }
        return Ok(());
    }
    if !compaction::can_compact(session) {
        // Only the last checkpoint is left (say, a request failed right after it). A summary
        // cannot make that smaller; let the provider judge the request.
        return Ok(());
    }
    // After a switch to a smaller window, the previous model summarizes: the history fits in
    // its window and its cache is warm.
    let (current, _) = session.current_model();
    let previous = budget
        .previous_model
        .as_deref()
        .and_then(|reference| session.llm.resolve(reference).ok())
        .map(|resolved| resolved.model)
        .filter(|previous| previous.context_window > current.context_window);
    let reason = match (&previous, budget.full) {
        (Some(_), _) => CompactionReason::ModelSwitch,
        (None, true) => CompactionReason::Overflow,
        (None, false) => CompactionReason::Threshold,
    };
    match compaction::compact(session, task, reason, previous).await {
        Ok(()) => {
            compactions.done(session);
            Ok(())
        }
        Err(CompactError::Interrupted) => Err(TaskOutcome::Interrupted),
        Err(CompactError::Failed(error)) if usage.tokens >= usage.hard_limit => {
            Err(too_large(format!("the context is too large and compaction failed: {}", error.message)))
        }
        Err(CompactError::Failed(error)) => {
            session.warn(format!("compaction failed, continuing without it: {}", error.message));
            Ok(())
        }
    }
}

/// `Op::Compact`, `/compact`, and warm-cache idle pre-compaction: a task that only compacts.
async fn run_compaction(session: &Arc<Session>, task: &TaskCtx, reason: CompactionReason) -> TaskOutcome {
    if !compaction::can_compact(session) {
        if reason == CompactionReason::Manual {
            session.warn("nothing to compact");
        }
        return TaskOutcome::Completed {
            last_message: None,
            reason: CompletionReason::Done,
        };
    }
    match compaction::compact(session, task, reason, None).await {
        Ok(()) => TaskOutcome::Completed {
            last_message: None,
            reason: CompletionReason::Done,
        },
        Err(CompactError::Interrupted) => TaskOutcome::Interrupted,
        Err(CompactError::Failed(error)) => TaskOutcome::Failed(error),
    }
}

fn end_turn(session: &Session, task: &TaskCtx, turn: u32, message: &AssistantMessage) {
    session.emit(EventMsg::TurnCompleted {
        task_id: task.id.clone(),
        turn,
        usage: message.usage.clone(),
    });
}

async fn finish_turn_hooks(session: &Session, message: &AssistantMessage) -> TurnDecision {
    for hook in &session.hooks {
        match hook.finish_turn(message).await {
            TurnDecision::Default => continue,
            decision => return decision,
        }
    }
    TurnDecision::Default
}

/// Streams one model response, forwarding deltas. Cancelling drops the stream and keeps the
/// text received so far.
async fn stream_turn(
    session: &Arc<Session>,
    task: &TaskCtx,
    model: &Arc<Model>,
    thinking: ThinkingLevel,
    ctx: Context,
    browser: &crate::browser_progress::Progress,
) -> Arc<AssistantMessage> {
    let mut message_id = session.allocate_id();
    let options = RequestOptions {
        thinking,
        cache_key: Some(session.id.clone()),
        ..Default::default()
    };
    let request_start = Instant::now();
    let mut stream = session.llm.stream(model.clone(), ctx, options);
    let mut acc = MessageAccumulator::for_model(model);
    let mut started = false;
    let turn = task.turn();
    let mut message = loop {
        tokio::select! {
            biased;
            _ = turn.cancelled() => break acc.aborted(),
            event = stream.next() => match event {
                None => break acc.fail(LlmError::new(ErrorKind::Protocol, "the model stream ended unexpectedly")),
                Some(StreamEvent::Done(message)) | Some(StreamEvent::Failed(message)) => break message,
                Some(StreamEvent::Retrying { attempt, delay, error }) => {
                    // The failed attempt's text is dropped; the next one streams a new message.
                    if started {
                        acc = MessageAccumulator::for_model(model);
                        message_id = session.allocate_id();
                        started = false;
                    }
                    session.emit(EventMsg::StreamRetry {
                        attempt,
                        delay_ms: delay.as_millis() as u64,
                        error: ErrorInfo::from(&error),
                    });
                }
                Some(event) => {
                    acc.apply(&event);
                    if !started {
                        session.emit(EventMsg::MessageStarted { message_id: message_id.clone(), role: Role::Assistant });
                        started = true;
                    }
                    if let Some(delta) = Delta::from_stream(&event) {
                        session.emit(EventMsg::MessageDelta { message_id: message_id.clone(), delta });
                    }
                }
            },
        }
    };
    drop(stream);
    if !started {
        session.emit(EventMsg::MessageStarted {
            message_id: message_id.clone(),
            role: Role::Assistant,
        });
    }
    if message.duration_ms.unwrap_or(0) == 0 {
        message.duration_ms = Some(request_start.elapsed().as_millis() as u64);
    }
    browser.clean_reply(&mut message);
    let message = Arc::new(message);
    record_assistant(session, message_id, message.clone());
    let reference = model.reference();
    session.add_usage(&reference, &message.usage);
    task.usage.lock().add(&reference, &message.usage);
    message
}

fn record_assistant(session: &Session, message_id: String, message: Arc<AssistantMessage>) {
    let record = Message::Assistant(message);
    session.record_with_id(
        message_id.clone(),
        EntryKind::message(record.clone()),
    );
    session.emit(EventMsg::MessageCompleted {
        message_id,
        message: record,
        mail: None,
        skills: Vec::new(),
    });
}
