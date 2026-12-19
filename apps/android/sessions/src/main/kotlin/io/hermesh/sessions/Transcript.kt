package io.hermesh.sessions

import hermesh.identity.v1.Identity
import hermesh.machine.v1.Machine
import hermesh.session.v1.SessionOuterClass
import hermesh.session.v1.SessionOuterClass.ActorKind
import hermesh.session.v1.SessionOuterClass.ApprovalDecision
import hermesh.session.v1.SessionOuterClass.BackgroundTaskKind
import hermesh.session.v1.SessionOuterClass.FailureKind
import hermesh.session.v1.SessionOuterClass.ModelSelection
import hermesh.session.v1.SessionOuterClass.QuestionResolution
import hermesh.session.v1.SessionOuterClass.RunStatus
import hermesh.session.v1.SessionOuterClass.RuntimeRequestKind
import hermesh.session.v1.SessionOuterClass.RuntimeRequestStatus
import hermesh.session.v1.SessionOuterClass.SessionStatus
import hermesh.session.v1.SessionOuterClass.TurnItemKind
import hermesh.session.v1.SessionOuterClass.WorkspaceAction
import kotlinx.serialization.json.Json
import kotlinx.serialization.json.JsonArray
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.JsonPrimitive
import java.time.Instant
import java.time.ZoneId

// A session's conversation as the app shows it, reduced from its unified SessionProjection, and how tool calls are
// summed up. A port of HermeshSessions/Transcript.swift (itself of @hermesh/core's transcript.ts and steps.ts).

typealias ToolCall = SessionOuterClass.ToolCall
typealias ToolResult = SessionOuterClass.ToolResult
typealias QuestionResolved = SessionOuterClass.QuestionResolved
typealias TurnCompleted = SessionOuterClass.TurnCompleted
typealias ErrorEvent = SessionOuterClass.ErrorEvent
typealias SessionProjection = SessionOuterClass.SessionProjection
typealias TurnItem = SessionOuterClass.TurnItem
typealias Run = SessionOuterClass.Run
typealias RuntimeRequest = SessionOuterClass.RuntimeRequest

/** One tool call with its result, once there is one (resultSeq: its event); running: the agent is still in it. */
data class ToolItem(val seq: Long, val call: ToolCall, val result: ToolResult?, val resultSeq: Long? = null, val running: Boolean)

/** Whether a call's event holds only the first 16 KiB of its input arguments. */
fun partialInput(c: ToolCall) = (c.inputTruncated && c.inputBlobSha256.isNotEmpty()) || c.inputSize > c.input.toByteArray().size

/** Whether a result's event holds only part of its output: a preview, or its first 16 KiB. */
fun partialOutput(r: ToolResult) = r.preview || r.size > r.summary.toByteArray().size

/** One row of the conversation. */
sealed class TranscriptItem {
    abstract val seq: Long

    data class Turn(override val seq: Long, val turn: Int, val at: Instant?, val wakeReason: String = "") : TranscriptItem()

    /**
     * at: when it was sent. asker: who asked for its turn (a client id, or "owner"; "" when the machine didn't say).
     * steered: injected live into an active turn. quotes: what it quotes or marks in earlier messages.
     */
    data class User(
        override val seq: Long,
        val text: String,
        val at: Instant?,
        val asker: String = "",
        val attachments: List<SessionOuterClass.AttachmentRef> = emptyList(),
        val steered: Boolean = false,
        val runId: String = "",
        val turn: Int = 0,
        val quotes: List<SessionOuterClass.MessageQuote> = emptyList(),
    ) : TranscriptItem()

    /** runId: the turn it belongs to, whose files its links open as that turn left them. */
    data class Agent(override val seq: Long, val text: String, val runId: String = "") : TranscriptItem()

    data class Tool(val item: ToolItem) : TranscriptItem() {
        override val seq get() = item.seq
    }

    data class QuestionRow(override val seq: Long, val question: Question, val resolution: QuestionResolved?) : TranscriptItem()

    /** A resolved plan review request rendered as a quiet inline receipt. */
    data class PlanReview(override val seq: Long, val title: String, val approved: Boolean, val by: String) : TranscriptItem()

    /** took: seconds since the turn started, when known. interruptedBy: structured Actor when recorded by Run. */
    data class TurnEnd(
        override val seq: Long,
        val end: TurnCompleted,
        val took: Double?,
        val interruptedBy: SessionOuterClass.Actor? = null,
    ) : TranscriptItem()

    data class Error(override val seq: Long, val error: ErrorEvent) : TranscriptItem()

    /** A message between the session and one of the owner's agents (docs/agent-messages.md). */
    data class Message(override val seq: Long, val incoming: Boolean, val name: String, val text: String, val queued: Boolean) : TranscriptItem()

    data class ModelSwitch(val row: ModelSwitchRow) : TranscriptItem() {
        override val seq get() = row.seq
    }

    data class Workspace(val row: WorkspaceRow) : TranscriptItem() {
        override val seq get() = row.seq
    }

    data class Migration(val row: EnvironmentMigrationRow) : TranscriptItem() {
        override val seq get() = row.seq
    }
}

/** Cross-environment migration divider recorded when a session moves to another environment. */
data class EnvironmentMigrationRow(val seq: Long, val itemId: String, val info: SessionOuterClass.EnvironmentMigrationInfo)

/** A model switch between records, showing the previous and target model selections. */
data class ModelSwitchRow(val seq: Long, val from: ModelSelection, val to: ModelSelection, val at: Instant? = null)

private fun normModelSlug(raw: String): String = raw.trim().let { if (it == "default") "" else it }

private fun isModelSwitchItem(it: TurnItem): Boolean {
    if ((it.kind != TurnItemKind.TURN_ITEM_KIND_MODEL_SWITCH && it.kind != TurnItemKind.TURN_ITEM_KIND_HANDOFF) ||
        !it.hasFromSelection() || !it.hasToSelection()
    ) return false
    val f = it.fromSelection
    val t = it.toSelection
    if (f.instanceId.isEmpty() && t.instanceId.isEmpty() && normModelSlug(f.model).isEmpty() && normModelSlug(t.model).isEmpty()) return false
    return f.instanceId != t.instanceId || normModelSlug(f.model) != normModelSlug(t.model)
}

/** Human-readable endpoint label for one side of a model switch divider. */
fun switchEndpointLabel(
    sel: ModelSelection,
    crossProvider: Boolean,
    providers: List<SessionOuterClass.ProviderInstance> = emptyList(),
    agents: List<Machine.AgentStatus> = emptyList(),
): String {
    val inst = providers.firstOrNull { it.instanceId == sel.instanceId }
    val providerTitle = inst?.displayName?.takeIf { it.isNotEmpty() } ?: agentTitle(sel.instanceId)
    val slug = normModelSlug(sel.model)
    if (slug.isEmpty()) return providerTitle
    val entry = inst?.modelsList?.firstOrNull { it.slug == slug }
    val mName = if (entry != null) {
        entry.shortName.ifEmpty { entry.name.ifEmpty { slug } }
    } else {
        modelTitle(slug, agents.firstOrNull { it.name == sel.instanceId }?.modelsList ?: emptyList())
    }
    return if (crossProvider && providerTitle.isNotEmpty()) "$providerTitle · $mName" else mName
}

/** A session's first turn setting its folder up (a WORKSPACE item), as its row shows it. */
data class WorkspaceRow(
    val seq: Long,
    val state: State,
    val step: SessionOuterClass.WorkspaceStep,
    /** Why it failed, as the machine said it. */
    val failure: String = "",
    /** When the machine first said it, to show a step under 400 ms by its result alone. */
    val since: Instant? = null,
) {
    enum class State { Running, Done, Failed }

    /** Its words, then the part in code: "New branch from main" `hermesh/s_…`, "Switching to branch" `feature/login`. */
    val title: Pair<String, String>
        get() {
            val base = step.baseRef
            val branch = step.branch
            // A project group's: a worktree in each repository on one branch, or each in place (docs/project-groups.md §3.5).
            val n = step.membersCount
            if (n > 0 && state != State.Failed) {
                val one = n == 1
                if (step.action == WorkspaceAction.WORKSPACE_ACTION_KEEP) {
                    return (if (one) L("Working in place in 1 repository") else L("Working in place in %lld repositories", n.toLong())) to ""
                }
                if (step.action == WorkspaceAction.WORKSPACE_ACTION_CREATE) {
                    if (state == State.Running) {
                        return (if (one) L("Making a worktree in 1 repository") else L("Making worktrees in %lld repositories", n.toLong())) to ""
                    }
                    return (if (one) L("New branch in 1 repository") else L("New branch in %lld repositories", n.toLong())) to branch
                }
            }
            return when (step.action) {
                WorkspaceAction.WORKSPACE_ACTION_FETCH ->
                    if (state == State.Running) L("Fetching from the remote") to base else L("Couldn’t fetch from the remote") to base
                WorkspaceAction.WORKSPACE_ACTION_CREATE -> when (state) {
                    State.Running -> L("Making a worktree from") to base
                    State.Done -> L("New branch from %@", base) to branch
                    State.Failed -> L("Couldn’t make the worktree") to ""
                }
                WorkspaceAction.WORKSPACE_ACTION_SWITCH -> when (state) {
                    State.Running -> L("Switching to branch") to branch
                    State.Done -> L("Switched to branch") to branch
                    State.Failed -> L("Couldn’t switch to branch") to branch
                }
                else -> L("Working in place, on branch") to branch
            }
        }

    /** Its details, opened: how, the branch, its base, the folder; or why it failed. */
    val details: List<Pair<String, String>>
        get() {
            // Stopped while it was under way: no failure of its own.
            if (state == State.Failed) return listOf(L("Why") to failure.ifEmpty { L("Stopped before it was done") })
            val out = mutableListOf<Pair<String, String>>()
            val worktree = step.mode == Identity.Workspace.WORKSPACE_WORKTREE
            out += L("Where") to (if (worktree) L("Separate worktree") else L("In place"))
            if (step.branch.isNotEmpty()) {
                val was = if (step.action == WorkspaceAction.WORKSPACE_ACTION_SWITCH && step.previousBranch.isNotEmpty()) {
                    L("%@ (was %@)", step.branch, step.previousBranch)
                } else step.branch
                out += L("Branch") to was
            }
            if (step.membersCount > 0) {
                // Each repository: its folder, where its worktree starts (or the branch it is on), and when it had no such branch.
                for (m in step.membersList) {
                    val value = if (worktree) L("%@ · from %@", m.mount, m.baseRef) else L("%@ · on %@", m.mount, m.baseRef)
                    val fell = m.baseFellBack && step.baseRef.isNotEmpty()
                    out += m.projectId to (if (fell) value + " · " + L("%@ isn’t in it: its own default base branch", step.baseRef) else value)
                }
            } else if (worktree && step.baseRef.isNotEmpty()) {
                out += L("From") to step.baseRef
            }
            if (step.path.isNotEmpty()) out += L("Folder") to step.path
            return out
        }
}

/** The run whose first turn could not set its folder up: its row says so, so the run's own error is not a row too. */
fun workspaceFailedRun(proj: SessionProjection?): String? =
    proj?.itemsList?.lastOrNull { it.kind == TurnItemKind.TURN_ITEM_KIND_WORKSPACE && it.status == "failed" }?.runId

data class FailedWorkspaceSwitch(val currentBranch: String, val targetBranch: String, val busy: Boolean = false)

private val busyFolder = Regex("\\bis (?:working|waiting for input) in\\b", RegexOption.IGNORE_CASE)

/** If the latest (or given) run failed while switching an in_place folder's branch, its current and target branches. */
fun failedWorkspaceSwitch(proj: SessionProjection?, runId: String? = null): FailedWorkspaceSwitch? {
    if (proj == null) return null
    val targetRunId = runId ?: proj.runsList.lastOrNull {
        it.status != RunStatus.RUN_STATUS_QUEUED && it.status != RunStatus.RUN_STATUS_ROLLED_BACK && it.status != RunStatus.RUN_STATUS_CANCELLED
    }?.runId
    val it = proj.itemsList.lastOrNull {
        it.kind == TurnItemKind.TURN_ITEM_KIND_WORKSPACE && it.status == "failed" && (targetRunId == null || it.runId == targetRunId)
    } ?: return null
    if (!it.hasWorkspace() || it.workspace.action != WorkspaceAction.WORKSPACE_ACTION_SWITCH || it.workspace.previousBranch.isEmpty()) return null
    val msg = it.failure.message.ifEmpty { it.text }
    return FailedWorkspaceSwitch(it.workspace.previousBranch, it.workspace.branch, busyFolder.containsMatchIn(msg))
}

data class WorkspaceSwitchFailureCopy(val headline: String, val hint: String, val stayLabel: String)

/** Localized headline, advice hint, and primary action label for a failed in_place branch switch. */
fun workspaceSwitchFailureCopy(sw: FailedWorkspaceSwitch): WorkspaceSwitchFailureCopy {
    val headline = L("Couldn’t switch to %@", sw.targetBranch)
    val hint = if (sw.busy) {
        L("Another session is currently using this folder (on %@). Finish or stop that session first, then retry.", sw.currentBranch)
    } else {
        L("The folder is on %@ with uncommitted changes. Stay on %@ to continue, or commit/stash changes and retry.", sw.currentBranch, sw.currentBranch)
    }
    val stayLabel = if (sw.busy) "" else L("Continue on %@", sw.currentBranch)
    return WorkspaceSwitchFailureCopy(headline, hint, stayLabel)
}

private fun itemSeq(it: TurnItem) = transcriptRowSeq(it.seq)

/** The seq of the row a turn item shows as: room between items for the rows that go before them (a turn's line). */
fun transcriptRowSeq(itemSeq: Long) = itemSeq * 4

/** The turn item a message's row shows, by the row's seq; null for a row that is no item's own. */
fun transcriptItemSeq(rowSeq: Long): Long? = if (rowSeq % 4 == 0L) rowSeq / 4 else null

/** The kind of step a tool is, by its name. */
internal fun sessionToolKind(name: String): String {
    if (name.startsWith("mcp__")) return "mcp"
    return when (name) {
        "Read", "NotebookRead", "read_file", "view" -> "read"
        "Grep", "Glob", "LS", "search" -> "search"
        "Edit", "MultiEdit", "Write", "NotebookEdit", "apply_patch" -> "edit"
        "Bash", "BashOutput", "KillShell", "shell" -> "shell"
        "WebFetch", "WebSearch" -> "network"
        else -> "other"
    }
}

private fun isRunActive(run: Run?) = run == null ||
    run.status == RunStatus.RUN_STATUS_PREPARING || run.status == RunStatus.RUN_STATUS_RUNNING || run.status == RunStatus.RUN_STATUS_WAITING_REQUEST

private fun actorId(actor: SessionOuterClass.Actor?): String {
    if (actor == null || actor.kind == ActorKind.ACTOR_KIND_UNSPECIFIED) return ""
    return if (actor.kind == ActorKind.ACTOR_KIND_OWNER) "owner" else actor.id
}

private fun toolItem(it: TurnItem, run: Run?, activeBgItems: Set<String>): ToolItem {
    val call = ToolCall.newBuilder().setCallId(it.itemId).setInput(it.input).setInputTruncated(it.inputTruncated)
        .setInputBlobSha256(it.inputBlobSha256).setInputSize(it.inputSize)
    if (it.status == "denied") call.decision = "deny"
    val result = ToolResult.newBuilder().setCallId(it.itemId)
    if (it.kind == TurnItemKind.TURN_ITEM_KIND_FILE_CHANGE) {
        call.setKind("edit").setName("Edit").setSummary(it.filePath.ifEmpty { it.text })
        result.setSummary(it.diff).setTruncated(it.outputTruncated).setSize(it.outputSize).setBlobSha256(it.outputBlobSha256)
        return ToolItem(itemSeq(it), call.build(), result.build(), running = false)
    }
    val shell = it.kind == TurnItemKind.TURN_ITEM_KIND_COMMAND_EXECUTION
    call.name = if (it.toolName.isEmpty() && shell) "Bash" else it.toolName
    call.kind = if (shell) "shell" else sessionToolKind(call.name)
    call.summary = if (shell) it.command else it.filePath
    val running = it.status == "running" && (isRunActive(run) || it.itemId in activeBgItems) && call.decision != "deny"
    result.setSummary(it.output).setIsError(it.status == "failed" || it.exitCode != 0).setTruncated(it.outputTruncated)
        .setSize(it.outputSize).setBlobSha256(it.outputBlobSha256)
    return ToolItem(itemSeq(it), call.build(), if (running) null else result.build(), running = running)
}

private fun formatProposedPlan(title: String, text: String): String {
    if (title.isEmpty() || text.trimStart().startsWith("#")) return text
    return "### $title\n\n$text"
}

private fun runFailure(message: String): Failure = Failure.newBuilder().setKind(FailureKind.FAILURE_KIND_UNSPECIFIED).setMessage(message).build()

private fun settledQuestionResolution(req: RuntimeRequest): QuestionResolved {
    val r = QuestionResolved.newBuilder().setQuestionId(req.requestId).setBy(actorId(if (req.hasResolvedBy()) req.resolvedBy else null))
    r.resolution = if (req.questionResolution != QuestionResolution.QUESTION_RESOLUTION_UNSPECIFIED) {
        req.questionResolution
    } else when (req.status) {
        RuntimeRequestStatus.RUNTIME_REQUEST_STATUS_EXPIRED -> QuestionResolution.QUESTION_RESOLUTION_TIMED_OUT
        RuntimeRequestStatus.RUNTIME_REQUEST_STATUS_DISMISSED -> QuestionResolution.QUESTION_RESOLUTION_CANCELLED
        else -> if (req.resolvedDecision == ApprovalDecision.APPROVAL_DECISION_DECLINE) {
            QuestionResolution.QUESTION_RESOLUTION_DECLINED
        } else QuestionResolution.QUESTION_RESOLUTION_ANSWERED
    }
    if (r.resolution == QuestionResolution.QUESTION_RESOLUTION_ANSWERED) {
        for (q in req.userInput.questionsList) {
            val ans = req.resolvedAnswersMap[q.id] ?: continue
            r.addAnswers(SessionOuterClass.Answer.newBuilder().setItemId(q.id).addAllSelected(ans.selectedOptionsList).setText(ans.customText))
        }
    }
    return r.build()
}

private fun isRedundantQuestionToolCall(it: TurnItem): Boolean {
    if (it.kind != TurnItemKind.TURN_ITEM_KIND_TOOL_CALL || it.status == "failed" || it.exitCode != 0) return false
    var norm = it.toolName.trim().lowercase()
    if (norm.startsWith("run ")) norm = norm.drop(4).trim(' ', '\t')
    return norm == "ask_question" || norm == "askuserquestion" || norm == "request_user_input"
}

private fun runDate(ts: com.google.protobuf.Timestamp, set: Boolean) = dateOf(ts, set)

/**
 * A message a person the session is shared with wrote: their owner id and name, and whether the session's owner sent
 * it for them (docs/collaboration-collaborator.md §3.4).
 */
data class Byline(val personID: String, val name: String, val approved: Boolean)

/** The bylines of a conversation's messages, by the seq of each message's row (its user step). */
fun sessionBylines(proj: SessionProjection?): Map<Long, Byline> {
    if (proj == null) return emptyMap()
    val runs = proj.runsList.associateBy { it.runId }
    val out = HashMap<Long, Byline>()
    for (it in proj.itemsList) {
        if (it.kind != TurnItemKind.TURN_ITEM_KIND_USER_MESSAGE) continue
        val run = runs[it.runId]
        val actor = if (it.hasActor()) it.actor else run?.takeIf { r -> r.hasAuthor() }?.author
        if (actor == null || actor.kind != ActorKind.ACTOR_KIND_PERSON) continue
        val approved = if (it.hasActor()) it.hasApprovedBy() else run?.hasApprovedBy() == true
        out[itemSeq(it)] = Byline(actor.id, actor.label, approved)
    }
    return out
}

/** A session's items reduced into conversation rows. */
fun sessionTranscript(proj: SessionProjection?): List<TranscriptItem> {
    if (proj == null) return emptyList()
    val runs = proj.runsList.associateBy { it.runId }
    val requests = proj.requestsList.associateBy { it.requestId }
    val questionRuns = proj.requestsList.filter { it.kind == RuntimeRequestKind.RUNTIME_REQUEST_KIND_USER_INPUT && it.runId.isNotEmpty() }
        .map { it.runId }.toSet() +
        proj.itemsList.mapNotNull {
            val req = requests[it.requestId]
            if (it.kind == TurnItemKind.TURN_ITEM_KIND_RUNTIME_REQUEST && req != null && req.kind == RuntimeRequestKind.RUNTIME_REQUEST_KIND_USER_INPUT) it.runId else null
        }
    val activeBgItems = activeBackgroundItemIds(proj)
    val items = proj.itemsList.filter {
        val r = runs[it.runId] ?: return@filter true
        if (r.status == RunStatus.RUN_STATUS_CANCELLED) return@filter false
        !(r.status == RunStatus.RUN_STATUS_QUEUED && it.kind == TurnItemKind.TURN_ITEM_KIND_MESSAGE_RECEIVED)
    }
    val setupFailed = workspaceFailedRun(proj)
    val seenUserRuns = mutableSetOf<String>()
    val out = mutableListOf<TranscriptItem>()
    for ((i, it) in items.withIndex()) {
        val run = runs[it.runId]
        val seq = itemSeq(it)
        if (run != null && (i == 0 || items[i - 1].runId != it.runId)) {
            val at = runDate(run.startedAt, run.hasStartedAt()) ?: runDate(run.createdAt, run.hasCreatedAt()) ?: dateOf(it.createdAt, it.hasCreatedAt())
            val wakeReason = if (run.author.kind == ActorKind.ACTOR_KIND_SYSTEM) run.wakeReason else ""
            out += TranscriptItem.Turn(seq - 2, run.ordinal, at, wakeReason)
        }
        when (it.kind) {
            TurnItemKind.TURN_ITEM_KIND_USER_MESSAGE -> {
                val asker = actorId(if (it.hasActor()) it.actor else if (run?.hasAuthor() == true) run.author else null)
                val steered = it.status == "steered" || it.status == "promoted_to_steer"
                var rootRunId = ""
                var rootTurn = 0
                if (run != null && run.ordinal > 0 && !steered && run.runId !in seenUserRuns) {
                    seenUserRuns += run.runId
                    rootRunId = run.runId
                    rootTurn = run.ordinal
                }
                out += TranscriptItem.User(seq, it.text, dateOf(it.createdAt, it.hasCreatedAt()), asker, it.attachmentsList, steered, rootRunId, rootTurn, it.quotesList)
            }
            TurnItemKind.TURN_ITEM_KIND_ASSISTANT_MESSAGE -> out += TranscriptItem.Agent(seq, it.text, it.runId)
            TurnItemKind.TURN_ITEM_KIND_PROPOSED_PLAN -> out += TranscriptItem.Agent(seq, formatProposedPlan(it.planTitle, it.text), it.runId)
            TurnItemKind.TURN_ITEM_KIND_TOOL_CALL -> {
                if (!(isMetaProgressToolItem(it) || (it.runId in questionRuns && isRedundantQuestionToolCall(it)))) {
                    out += TranscriptItem.Tool(toolItem(it, run, activeBgItems))
                }
            }
            TurnItemKind.TURN_ITEM_KIND_COMMAND_EXECUTION, TurnItemKind.TURN_ITEM_KIND_FILE_CHANGE ->
                out += TranscriptItem.Tool(toolItem(it, run, activeBgItems))
            TurnItemKind.TURN_ITEM_KIND_RUNTIME_REQUEST -> {
                val req = requests[it.requestId]
                if (req != null && req.status != RuntimeRequestStatus.RUNTIME_REQUEST_STATUS_PENDING) {
                    if (req.kind == RuntimeRequestKind.RUNTIME_REQUEST_KIND_USER_INPUT) {
                        out += TranscriptItem.QuestionRow(seq, sessionQuestion(req), settledQuestionResolution(req))
                    } else if (req.kind == RuntimeRequestKind.RUNTIME_REQUEST_KIND_PLAN_REVIEW && req.status == RuntimeRequestStatus.RUNTIME_REQUEST_STATUS_RESOLVED) {
                        val approved = req.resolvedDecision == ApprovalDecision.APPROVAL_DECISION_ACCEPT_ONCE ||
                            req.resolvedDecision == ApprovalDecision.APPROVAL_DECISION_ACCEPT_FOR_SESSION
                        out += TranscriptItem.PlanReview(seq, req.planReview.title.trim(), approved, actorId(if (req.hasResolvedBy()) req.resolvedBy else null))
                    }
                }
            }
            TurnItemKind.TURN_ITEM_KIND_MESSAGE_RECEIVED -> {
                val startedOwnTurn = run != null && run.ordinal > 0 && run.runId !in seenUserRuns && it.mailDelivered == "queued"
                if (run != null && run.ordinal > 0) seenUserRuns += run.runId
                out += TranscriptItem.Message(seq, true, it.mailName.ifEmpty { it.mailAddress }, it.text, !startedOwnTurn && it.mailDelivered == "queued")
            }
            TurnItemKind.TURN_ITEM_KIND_MESSAGE_SENT ->
                out += TranscriptItem.Message(seq, false, it.mailName.ifEmpty { it.mailAddress }, it.text, false)
            TurnItemKind.TURN_ITEM_KIND_MODEL_SWITCH, TurnItemKind.TURN_ITEM_KIND_HANDOFF -> if (isModelSwitchItem(it)) {
                out += TranscriptItem.ModelSwitch(ModelSwitchRow(seq, it.fromSelection, it.toSelection, dateOf(it.createdAt, it.hasCreatedAt())))
            }
            TurnItemKind.TURN_ITEM_KIND_WORKSPACE -> {
                val state = when (it.status) {
                    "completed" -> WorkspaceRow.State.Done
                    "running" -> WorkspaceRow.State.Running
                    else -> WorkspaceRow.State.Failed
                }
                out += TranscriptItem.Workspace(
                    WorkspaceRow(seq, state, it.workspace, if (it.hasFailure()) it.failure.message else it.text, dateOf(it.createdAt, it.hasCreatedAt())),
                )
            }
            TurnItemKind.TURN_ITEM_KIND_ENVIRONMENT_MIGRATION -> if (it.hasMigration()) {
                out += TranscriptItem.Migration(EnvironmentMigrationRow(seq, it.itemId, it.migration))
            }
            TurnItemKind.TURN_ITEM_KIND_ERROR -> if (it.runId != setupFailed) {
                val e = ErrorEvent.newBuilder().setMessage(it.text).setFailure(if (it.hasFailure()) it.failure else runFailure(it.text)).build()
                out += TranscriptItem.Error(seq, e)
            }
            else -> {}
        }
        // A run stopped on purpose ends with a line that says so.
        if (run?.status == RunStatus.RUN_STATUS_INTERRUPTED && (i == items.size - 1 || items[i + 1].runId != it.runId)) {
            val actor = if (run.hasInterruptedBy() && run.interruptedBy.kind != ActorKind.ACTOR_KIND_UNSPECIFIED) run.interruptedBy else null
            val end = TurnCompleted.newBuilder().setTurn(run.ordinal).setIsError(true)
            val baseFailure = if (run.hasFailure()) {
                run.failure
            } else {
                Failure.newBuilder().setKind(FailureKind.FAILURE_KIND_INTERRUPTED).setMessage(run.errorMessage).build()
            }
            end.failure = if (baseFailure.message.isEmpty() && actor != null) {
                val fallback = when {
                    actor.kind == ActorKind.ACTOR_KIND_OWNER -> "interrupted by owner"
                    actor.id.isNotEmpty() -> "interrupted by ${actor.id}"
                    else -> ""
                }
                baseFailure.toBuilder().setMessage(fallback).build()
            } else {
                baseFailure
            }
            val start = dateOf(run.startedAt, run.hasStartedAt())
            val done = dateOf(run.completedAt, run.hasCompletedAt())
            val took = if (start != null && done != null) done.secondsSince(start) else null
            out += TranscriptItem.TurnEnd(seq + 1, end.build(), took, actor)
        }
    }
    return out
}

/** What the session's active run does now: runs a tool, thinks, writes its reply, waits quietly on the model, or works. */
enum class SessionWork { Tool, Thinking, Replying, Waiting, Working }

private val toolKinds = setOf(TurnItemKind.TURN_ITEM_KIND_TOOL_CALL, TurnItemKind.TURN_ITEM_KIND_COMMAND_EXECUTION, TurnItemKind.TURN_ITEM_KIND_FILE_CHANGE)

fun sessionWork(proj: SessionProjection?): SessionWork {
    if (proj == null || proj.session.activeRunId.isEmpty()) return SessionWork.Working
    val now = proj.itemsList.filter { it.runId == proj.session.activeRunId }
    val bg = activeBackgroundItemIds(proj)
    if (now.any { it.status == "running" && it.itemId !in bg && it.kind in toolKinds && !isMetaProgressToolItem(it) }) return SessionWork.Tool
    if (now.any { it.kind == TurnItemKind.TURN_ITEM_KIND_REASONING && it.streaming }) return SessionWork.Thinking
    if (now.any { it.kind == TurnItemKind.TURN_ITEM_KIND_ASSISTANT_MESSAGE && it.streaming }) return SessionWork.Replying
    if (now.any { it.status == "running" && it.itemId in bg && it.kind in toolKinds }) return SessionWork.Tool
    if (proj.session.status == SessionStatus.SESSION_STATUS_RUNNING && proj.session.progress.hasQuietSince()) return SessionWork.Waiting
    return SessionWork.Working
}

/** Sub-phase when sessionWork is Waiting: first-token wait, post-tool analysis, or post-reasoning generation. */
enum class SessionWaitKind { FirstResponse, AnalyzingResults, GeneratingContent }

fun sessionWaitKind(proj: SessionProjection?): SessionWaitKind {
    if (proj == null || proj.session.activeRunId.isEmpty()) return SessionWaitKind.FirstResponse
    val run = proj.session.activeRunId
    for (it in proj.itemsList.asReversed()) {
        if (it.runId != run) continue
        when (it.kind) {
            TurnItemKind.TURN_ITEM_KIND_REASONING, TurnItemKind.TURN_ITEM_KIND_ASSISTANT_MESSAGE, TurnItemKind.TURN_ITEM_KIND_PROPOSED_PLAN ->
                return SessionWaitKind.GeneratingContent
            TurnItemKind.TURN_ITEM_KIND_TOOL_CALL, TurnItemKind.TURN_ITEM_KIND_COMMAND_EXECUTION, TurnItemKind.TURN_ITEM_KIND_FILE_CHANGE,
            TurnItemKind.TURN_ITEM_KIND_TODO_LIST, TurnItemKind.TURN_ITEM_KIND_RUNTIME_REQUEST, TurnItemKind.TURN_ITEM_KIND_MESSAGE_SENT,
            -> return SessionWaitKind.AnalyzingResults
            else -> continue
        }
    }
    if (proj.runsList.firstOrNull { it.runId == run }?.author?.kind == ActorKind.ACTOR_KIND_SYSTEM) return SessionWaitKind.AnalyzingResults
    return SessionWaitKind.FirstResponse
}

/** Live chain-of-thought text while the active run is thinking; null once thinking ends or when withheld. */
fun liveReasoningText(proj: SessionProjection?): String? {
    if (proj == null || proj.session.status != SessionStatus.SESSION_STATUS_RUNNING || proj.session.activeRunId.isEmpty() ||
        sessionWork(proj) != SessionWork.Thinking
    ) return null
    val run = proj.session.activeRunId
    val it = proj.itemsList.lastOrNull { it.runId == run && it.kind == TurnItemKind.TURN_ITEM_KIND_REASONING && it.streaming } ?: return null
    return it.text.trim().ifEmpty { null }
}

/** The seq values of replies the agent is still streaming, so their rows sweep in as they grow. */
fun sessionLiveReplies(proj: SessionProjection?): Set<Long> =
    proj?.itemsList?.filter { it.kind == TurnItemKind.TURN_ITEM_KIND_ASSISTANT_MESSAGE && it.streaming }?.map { itemSeq(it) }?.toSet() ?: emptySet()

enum class TodoStepStatus(val raw: String) { Pending("pending"), InProgress("in_progress"), Completed("completed"), Skipped("skipped"), Failed("failed") }

data class TodoStepView(val text: String, val status: TodoStepStatus)

fun normalizeTodoStepStatus(raw: String): TodoStepStatus = when (raw.trim().lowercase()) {
    "completed", "complete", "done" -> TodoStepStatus.Completed
    "in_progress", "inprogress", "active", "running" -> TodoStepStatus.InProgress
    "skipped", "cancelled", "canceled" -> TodoStepStatus.Skipped
    "failed", "error" -> TodoStepStatus.Failed
    else -> TodoStepStatus.Pending
}

private fun currentTurnChainRunIds(proj: SessionProjection): Set<String> {
    val out = mutableSetOf<String>()
    val activeId = proj.session.activeRunId
    var idx = if (activeId.isEmpty()) -1 else proj.runsList.indexOfFirst { it.runId == activeId }
    if (idx < 0) idx = proj.runsList.indexOfLast { it.status != RunStatus.RUN_STATUS_QUEUED && it.status != RunStatus.RUN_STATUS_ROLLED_BACK }
    if (idx < 0) {
        if (activeId.isNotEmpty()) out += activeId
        return out
    }
    var i = idx
    while (i >= 0) {
        val r = proj.runsList[i]
        out += r.runId
        if (r.author.kind != ActorKind.ACTOR_KIND_SYSTEM) break
        i--
    }
    return out
}

private fun isSessionChecklistLive(proj: SessionProjection): Boolean {
    val s = proj.session
    return when (s.status) {
        SessionStatus.SESSION_STATUS_PREPARING, SessionStatus.SESSION_STATUS_RUNNING, SessionStatus.SESSION_STATUS_WAITING_INPUT -> true
        SessionStatus.SESSION_STATUS_IDLE -> s.activeBackgroundCount > 0 || activeBackgroundTasks(proj).any { it.awaited }
        else -> false
    }
}

private fun normalizeMetaProgressToolName(rawName: String): String {
    var norm = rawName.trim().lowercase()
    for (pfx in listOf("run ", "call ", "tool: ", "tool ")) {
        if (norm.startsWith(pfx)) {
            norm = norm.drop(pfx.length).trim()
            break
        }
    }
    val dunder = norm.lastIndexOf("__")
    norm = when {
        dunder >= 0 -> norm.substring(dunder + 2)
        norm.lastIndexOf('/') >= 0 -> norm.substring(norm.lastIndexOf('/') + 1)
        norm.lastIndexOf('.') >= 0 -> norm.substring(norm.lastIndexOf('.') + 1)
        else -> norm
    }
    for (sfx in listOf("update_focus", "update_steps", "todowrite", "todo_write", "update_plan")) {
        if (norm == sfx || (norm.startsWith("mcp_") && norm.endsWith("_$sfx"))) return sfx
    }
    if (norm in setOf("todoread", "taskcreate", "taskupdate", "tasklist", "taskget")) return norm
    return ""
}

private fun isMetaProgressToolItem(it: TurnItem) =
    it.kind == TurnItemKind.TURN_ITEM_KIND_TOOL_CALL && it.command.isEmpty() && normalizeMetaProgressToolName(it.toolName).isNotEmpty()

private fun JsonObject.str(key: String) = (this[key] as? JsonPrimitive)?.takeIf { it.isString }?.content

private fun JsonObject.objects(key: String): List<JsonObject>? =
    (this[key] as? JsonArray)?.takeIf { arr -> arr.all { it is JsonObject } }?.map { it as JsonObject }

private fun settled(steps: List<TodoStepView>) = steps.isNotEmpty() && steps.all { it.status == TodoStepStatus.Completed || it.status == TodoStepStatus.Skipped }

private fun reduceChainProgress(proj: SessionProjection, chain: Set<String>): Pair<List<TodoStepView>, String> {
    var steps = emptyList<TodoStepView>()
    var focus = ""
    for (it in proj.itemsList) {
        if (it.runId !in chain) continue
        if (it.kind == TurnItemKind.TURN_ITEM_KIND_TODO_LIST) {
            if (it.todoStepsCount > 0) {
                val parsed = it.todoStepsList.mapNotNull { step ->
                    val text = step.text.trim()
                    if (text.isEmpty()) null else TodoStepView(text, normalizeTodoStepStatus(step.status))
                }
                steps = parsed
                focus = if (settled(parsed)) "" else it.text.trim()
            } else {
                focus = it.text.trim()
            }
            continue
        }
        if (it.kind != TurnItemKind.TURN_ITEM_KIND_TOOL_CALL || it.command.isNotEmpty()) continue
        val meta = normalizeMetaProgressToolName(it.toolName)
        if (meta.isEmpty()) continue
        val obj = runCatching { Json.parseToJsonElement(it.input) as? JsonObject }.getOrNull() ?: continue
        if (meta == "update_focus") {
            obj.str("focus")?.trim()?.takeIf { f -> f.isNotEmpty() }?.let { f -> focus = f }
            continue
        }
        val rawList = obj.objects("steps") ?: obj.objects("todos") ?: obj.objects("plan") ?: obj.objects("items") ?: continue
        var nextFocus = (obj.str("focus") ?: obj.str("explanation") ?: "").trim()
        val parsed = mutableListOf<TodoStepView>()
        for (rec in rawList) {
            val label = listOf("title", "content", "step", "text").mapNotNull { k -> rec.str(k) }.map { s -> s.trim() }.firstOrNull { s -> s.isNotEmpty() }
                ?: continue
            val st = normalizeTodoStepStatus(rec.str("status") ?: "")
            parsed += TodoStepView(label, st)
            if (nextFocus.isEmpty() && st == TodoStepStatus.InProgress) {
                rec.str("activeForm")?.trim()?.takeIf { af -> af.isNotEmpty() }?.let { af -> nextFocus = af }
            }
        }
        steps = parsed
        focus = if (settled(parsed)) "" else nextFocus
    }
    return steps to focus
}

/** Steps for the inline live checklist at the foot of the conversation while the session is working. */
fun activeTodoSteps(proj: SessionProjection?): List<TodoStepView> {
    if (proj == null || !isSessionChecklistLive(proj)) return emptyList()
    val chain = currentTurnChainRunIds(proj)
    if (chain.isEmpty()) return emptyList()
    val (steps, _) = reduceChainProgress(proj, chain)
    if (steps.isEmpty() || steps.all { it.status == TodoStepStatus.Completed || it.status == TodoStepStatus.Skipped }) return emptyList()
    return steps
}

/** Where a step sits on the rail that steps running together share. */
enum class TodoRailPosition { First, Middle, Last }

data class IndexedTodoStep(val index: Int, val text: String, val status: TodoStepStatus, val rail: TodoRailPosition? = null)

data class TodoSpineWindow(
    val total: Int,
    val stepNumber: Int,
    val hasFailed: Boolean,
    val all: List<IndexedTodoStep>,
    val active: List<IndexedTodoStep>,
    val subFocus: String?,
)

/**
 * The inline spine view over an active checklist: all steps in order, the active ones (in progress / failed, else the
 * first pending) highlighted, neighbouring in-progress steps on one rail, and workText dropped when it repeats one.
 */
fun windowTodoSteps(steps: List<TodoStepView>, workText: String? = null): TodoSpineWindow? {
    if (steps.isEmpty()) return null
    val all = steps.mapIndexed { i, s -> IndexedTodoStep(i, s.text, s.status) }.toMutableList()
    var i = 0
    while (i < all.size) {
        var j = i
        while (j < all.size && all[j].status == TodoStepStatus.InProgress) j++
        if (j - i >= 2) {
            for (k in i until j) {
                all[k] = all[k].copy(rail = if (k == i) TodoRailPosition.First else if (k == j - 1) TodoRailPosition.Last else TodoRailPosition.Middle)
            }
        }
        i = maxOf(j, i + 1)
    }
    var active = all.filter { it.status == TodoStepStatus.InProgress || it.status == TodoStepStatus.Failed }
    if (active.isEmpty()) active = listOf(all.firstOrNull { it.status == TodoStepStatus.Pending } ?: all.last())
    val w = workText?.trim() ?: ""
    val subFocus = if (w.isNotEmpty() && active.none { it.text.trim() == w }) w else null
    return TodoSpineWindow(all.size, active[0].index + 1, all.any { it.status == TodoStepStatus.Failed }, all, active, subFocus)
}

/** Native live focus phrase for the bottom working line when the model is not streaming thoughts or reply prose. */
fun sessionFocusText(proj: SessionProjection?): String? {
    if (proj == null || proj.session.status != SessionStatus.SESSION_STATUS_RUNNING || proj.session.activeRunId.isEmpty()) return null
    val work = sessionWork(proj)
    if (work == SessionWork.Thinking || work == SessionWork.Replying) return null
    val (_, focus) = reduceChainProgress(proj, currentTurnChainRunIds(proj))
    val curTool = proj.session.progress.currentTool.trim()
    if (work == SessionWork.Waiting) return if (curTool.isNotEmpty() && curTool != focus) curTool else null

    val bg = activeBackgroundItemIds(proj)
    val activeRunId = proj.session.activeRunId
    proj.itemsList.lastOrNull {
        it.runId == activeRunId && it.status == "running" && it.itemId !in bg &&
            (it.kind == TurnItemKind.TURN_ITEM_KIND_COMMAND_EXECUTION || (it.kind == TurnItemKind.TURN_ITEM_KIND_TOOL_CALL && !isMetaProgressToolItem(it))) &&
            it.text.trim().isNotEmpty()
    }?.let { return it.text.trim() }

    val awaitedBgs = activeBackgroundTasks(proj).filter { it.awaited && it.kind != BackgroundTaskKind.BACKGROUND_TASK_KIND_DAEMON }
    awaitedBgs.lastOrNull()?.let { latest ->
        val lbl = listOf(latest.title, latest.command).map { it.trim() }.firstOrNull { it.isNotEmpty() } ?: ""
        if (lbl.isNotEmpty()) return if (awaitedBgs.size > 1) "$lbl (+${awaitedBgs.size - 1})" else lbl
    }
    if (work == SessionWork.Working && curTool.isNotEmpty() && curTool != focus) return curTool
    if (focus.isNotEmpty()) return focus
    if (work == SessionWork.Working && curTool.isNotEmpty()) return curTool
    return activeTodoSteps(proj).firstOrNull { it.status == TodoStepStatus.InProgress }?.text
}

enum class TransientRetryKind(val raw: String) { Network("network"), RateLimit("rate_limit"), Server("server"), Generic("generic") }

data class TransientRetryInfo(val kind: TransientRetryKind, val attempt: Int? = null)

const val STEP_WAIT_TURN_GAP = 15.0
const val STEP_WAIT_MIN_SECONDS = 30.0

private val transientPattern = Regex(
    "\\b(retrying|retry in|reconnecting|overloaded|no capacity|at capacity|over capacity|capacity exceeded|high traffic|server busy|service busy|" +
        "rate[ _]limit|too many requests|429|503|529|temporarily unavailable|service is currently unavailable)\\b",
    RegexOption.IGNORE_CASE,
)
private val attemptPatterns = listOf("\\battempt\\s+(\\d+)\\b", "\\breconnecting\\.*\\s*(\\d+)\\s*/\\s*\\d+", "\\((\\d+)\\s+of\\s+\\d+\\)")
    .map { Regex(it, RegexOption.IGNORE_CASE) }
private val serverPattern = Regex(
    "\\b(500|502|503|504|529)\\b|overloaded|no capacity|at capacity|over capacity|capacity exceeded|high traffic|server busy|service busy|" +
        "unavailable|bad gateway|gateway timeout|server error",
)
private val ratePattern = Regex("\\b429\\b|rate[ _]limit|too many requests|quota|resource[ _]exhausted")
private val networkPattern = Regex(
    "\\beof\\b|connection|disconnect|reconnecting|reset|refused|timeout|timed out|network|tls|dns|stream|sending request|fetch failed|socket|post\\s+\"?https?:",
)

/** Classifies a raw transient stderr/log retry hint into a structured cause and attempt count. */
fun parseTransientRetry(text: String?): TransientRetryInfo? {
    val raw = text?.trim()
    if (raw.isNullOrEmpty() || !transientPattern.containsMatchIn(raw)) return null
    var attempt: Int? = null
    for (p in attemptPatterns) {
        val n = p.find(raw)?.groupValues?.get(1)?.toIntOrNull()
        if (n != null && n > 0) {
            attempt = n
            break
        }
    }
    val lower = raw.lowercase()
    val kind = when {
        serverPattern.containsMatchIn(lower) -> TransientRetryKind.Server
        ratePattern.containsMatchIn(lower) -> TransientRetryKind.RateLimit
        networkPattern.containsMatchIn(lower) -> TransientRetryKind.Network
        else -> TransientRetryKind.Generic
    }
    return TransientRetryInfo(kind, attempt)
}

/** The current step's quiet wait (seconds) when a turn spent >= 15 s on earlier work and the step has waited >= 30 s. */
fun shouldShowStepWait(turnSince: Instant?, quietSince: Instant?, now: Instant): Double? {
    if (quietSince == null) return null
    if (turnSince != null && quietSince.secondsSince(turnSince) < STEP_WAIT_TURN_GAP) return null
    val secs = now.secondsSince(quietSince)
    return if (secs >= STEP_WAIT_MIN_SECONDS) secs else null
}

/** Why the session stopped, or why the machine rejected what was sent, until the next run starts. */
fun sessionFailure(s: Session?): Failure? {
    if (s == null) return null
    if (s.progress.hasLastFailure() && s.progress.lastFailure.kind != FailureKind.FAILURE_KIND_INTERRUPTED) return s.progress.lastFailure
    if (s.error.isNotEmpty()) return runFailure(s.error)
    return null
}

/** A runtime USER_INPUT request projected as Question for the question panel. */
fun sessionQuestion(req: RuntimeRequest): Question {
    val q = Question.newBuilder().setQuestionId(req.requestId)
    if (req.hasCreatedAt()) q.askedAt = req.createdAt
    if (req.hasExpiresAt()) q.expiresAt = req.expiresAt
    q.addAllItems(req.userInput.questionsList)
    return q.build()
}

/** How long a turn took: "42s", "3m 05s", "1h 12m". */
fun durationText(seconds: Double): String {
    val s = maxOf(0, Math.round(seconds).toInt())
    if (s < 60) return L("%llds", s)
    val m = s / 60
    if (m < 60) return L("%lldm %@s", m, String.format(java.util.Locale.ROOT, "%02d", s % 60))
    return L("%lldh %lldm", m / 60, m % 60)
}

/** The turn was stopped on purpose (by the owner or the agent), not by a failure. */
fun isInterruption(f: Failure?) = f?.kind == FailureKind.FAILURE_KIND_INTERRUPTED

/** Who stopped an interrupted turn, as the machine recorded it: "owner" or an agent's client id. */
fun interrupter(f: Failure?): String? {
    if (f == null || !isInterruption(f)) return null
    for (prefix in listOf("interrupted by ", "steered by ")) if (f.message.startsWith(prefix)) return f.message.drop(prefix.length)
    return null
}

sealed class InterrupterAttribution {
    data object You : InterrupterAttribution()
    data class Named(val name: String) : InterrupterAttribution()
    data object Unknown : InterrupterAttribution()
}

/** Resolves who interrupted a turn, preferring structured `Run.interruptedBy` Actor metadata over legacy failure strings. */
fun interruptAttribution(
    failure: Failure?,
    actor: SessionOuterClass.Actor? = null,
    myOwnerId: String = "",
    sharedOwnerName: String? = null,
    clientName: (String) -> String? = { null },
    personName: (String, String) -> String? = { _, label -> label.ifEmpty { null } },
): InterrupterAttribution {
    val structured = actor?.takeIf { it.kind != ActorKind.ACTOR_KIND_UNSPECIFIED }
    val by: String? = when {
        structured?.kind == ActorKind.ACTOR_KIND_OWNER -> "owner"
        !structured?.id.isNullOrEmpty() -> structured?.id
        else -> interrupter(failure)
    }
    if (structured?.kind == ActorKind.ACTOR_KIND_OWNER || (structured == null && by == "owner")) {
        if (sharedOwnerName != null) {
            val name = sharedOwnerName.trim().ifEmpty { structured?.label?.trim().orEmpty() }
            return if (name.isEmpty()) InterrupterAttribution.Unknown else InterrupterAttribution.Named(name)
        }
        return InterrupterAttribution.You
    }
    if (!by.isNullOrEmpty() && myOwnerId.isNotEmpty() && by == myOwnerId) {
        return InterrupterAttribution.You
    }
    if (structured?.kind == ActorKind.ACTOR_KIND_HER) {
        val label = structured.label.trim()
        return InterrupterAttribution.Named(label.ifEmpty { "Her" })
    }
    if (!by.isNullOrEmpty()) {
        val cName = clientName(by)?.trim()
        if (!cName.isNullOrEmpty()) return InterrupterAttribution.Named(cName)
    }
    if (structured?.kind == ActorKind.ACTOR_KIND_EXTERNAL_AGENT) {
        val label = structured.label.trim()
        if (label.isNotEmpty()) return InterrupterAttribution.Named(label)
    }
    val rawLabel = structured?.label?.trim().orEmpty()
    if (!by.isNullOrEmpty()) {
        val pName = personName(by, rawLabel)?.trim()
        if (!pName.isNullOrEmpty()) return InterrupterAttribution.Named(pName)
    }
    if (rawLabel.isNotEmpty()) return InterrupterAttribution.Named(rawLabel)
    return InterrupterAttribution.Unknown
}

/** How a question was settled. name: who answered, by the id the machine recorded (the owner is "You"). */
fun resolutionTitle(r: QuestionResolved, name: (String) -> String = { it }): String {
    val you = r.by == "owner"
    return when (r.resolution) {
        QuestionResolution.QUESTION_RESOLUTION_ANSWERED -> {
            val answers = r.answersList.map { a ->
                val cleaned = a.selectedList.map { parseOptionLabel(it).text }
                val trimmed = a.text.trim()
                (cleaned + (if (trimmed.isEmpty()) emptyList() else listOf(trimmed))).joinToString(", ")
            }.filter { it.isNotEmpty() }.joinToString(L("; "))
            if (you) L("You answered: %@", answers) else L("%@ answered: %@", name(r.by), answers)
        }
        QuestionResolution.QUESTION_RESOLUTION_DECLINED -> if (you) L("You chose not to answer") else L("%@ chose not to answer", name(r.by))
        QuestionResolution.QUESTION_RESOLUTION_TIMED_OUT -> L("No one answered; the agent went on by itself")
        else -> L("The question was withdrawn")
    }
}

// Steps

/** A conversation row, with consecutive tool calls gathered into one group. */
sealed class Step {
    abstract val id: Long

    data class Item(val item: TranscriptItem) : Step() {
        override val id get() = item.seq
    }

    data class Tools(val seq: Long, val calls: List<ToolItem>) : Step() {
        override val id get() = seq
    }
}

fun groupSteps(items: List<TranscriptItem>): List<Step> {
    val out = mutableListOf<Step>()
    for (it in items) {
        if (it is TranscriptItem.Tool) {
            val last = out.lastOrNull()
            if (last is Step.Tools) out[out.size - 1] = Step.Tools(last.seq, last.calls + it.item) else out += Step.Tools(it.item.seq, listOf(it.item))
        } else {
            out += Step.Item(it)
        }
    }
    return out
}

/**
 * Each finished turn's full agent output, keyed by the seq of its last agent step: a turn that writes several times
 * across tool calls is one reply, which ends there and copies as one. running: the last turn goes on.
 */
fun turnReplies(steps: List<Step>, running: Boolean): Map<Long, String> {
    val out = mutableMapOf<Long, String>()
    var last: Long? = null
    val parts = mutableListOf<String>()
    fun flush() {
        last?.let { out[it] = parts.joinToString("\n\n") }
        last = null
        parts.clear()
    }
    for (step in steps) {
        if (step !is Step.Item) continue
        when (val it = step.item) {
            is TranscriptItem.Agent -> {
                last = it.seq
                if (it.text.isNotBlank()) parts += it.text.trim('\n')
            }
            is TranscriptItem.Turn, is TranscriptItem.TurnEnd -> flush()
            else -> {}
        }
    }
    if (!running) flush()
    return out
}

private enum class VerbKind { Read, Search, Edit, Shell, Network, Mcp, Other, Deny }

private fun verbKind(c: ToolCall): VerbKind {
    if (c.decision == "deny") return VerbKind.Deny
    return when (c.kind) {
        "read" -> VerbKind.Read
        "search" -> VerbKind.Search
        "edit" -> VerbKind.Edit
        "shell" -> VerbKind.Shell
        "network" -> VerbKind.Network
        "mcp" -> VerbKind.Mcp
        else -> VerbKind.Other
    }
}

/** The verb for a call: "Edited", "Editing"; a denied call is "Denied". */
fun toolVerb(c: ToolCall, running: Boolean): String = when (verbKind(c)) {
    VerbKind.Read -> if (running) L("Reading") else L("Read")
    VerbKind.Search -> if (running) L("Searching") else L("Searched")
    VerbKind.Edit -> if (running) L("Editing") else L("Edited")
    VerbKind.Shell -> if (running) L("verb.running") else L("Ran")
    VerbKind.Network -> if (running) L("Fetching") else L("Fetched")
    VerbKind.Mcp -> if (running) L("Calling") else L("Called")
    VerbKind.Other -> if (running) L("Using") else L("Used")
    VerbKind.Deny -> L("Denied")
}

private val toolWords = setOf("read", "write", "edit", "multiedit", "bash", "grep", "glob", "search", "fetch", "webfetch", "websearch", "ls", "list", "view", "create")
private val leadingWord = Regex("^([A-Za-z][\\w-]*)\\s+([\\s\\S]+)$")

/** What a call acted on, without the agent's own tool name in front. */
fun toolObject(c: ToolCall): String {
    val s = c.summary.trim()
    if (s.isEmpty()) return c.name
    leadingWord.find(s)?.let { m ->
        val w = m.groupValues[1].lowercase()
        if (w == c.name.lowercase() || w in toolWords) return m.groupValues[2]
    }
    return s
}

private fun countText(k: VerbKind, n: Int): String = when (k) {
    VerbKind.Read -> if (n == 1) L("Read 1 file") else L("Read %lld files", n)
    VerbKind.Search -> if (n == 1) L("Searched once") else L("Searched %lld times", n)
    VerbKind.Edit -> if (n == 1) L("Edited 1 file") else L("Edited %lld files", n)
    VerbKind.Shell -> if (n == 1) L("Ran 1 command") else L("Ran %lld commands", n)
    VerbKind.Network -> if (n == 1) L("Fetched 1 page") else L("Fetched %lld pages", n)
    VerbKind.Mcp -> if (n == 1) L("Called 1 tool") else L("Called %lld tools", n)
    VerbKind.Other -> if (n == 1) L("Used 1 tool") else L("Used %lld tools", n)
    VerbKind.Deny -> if (n == 1) L("Denied 1 action") else L("Denied %lld actions", n)
}

/** A group's line: "Read 3 files · Ran 2 commands", in the order the kinds first appear. */
fun stepSummary(calls: List<ToolItem>): String {
    val counts = linkedMapOf<VerbKind, Int>()
    for (c in calls) verbKind(c.call).let { counts[it] = (counts[it] ?: 0) + 1 }
    return counts.entries.joinToString(L(" · ")) { countText(it.key, it.value) }
}

/** A turn's time line, shown only for the first turn and after a pause of half an hour. */
fun turnTimeLine(at: Instant, previous: Instant?, now: Instant, zone: ZoneId = ZoneId.systemDefault()): String? {
    if (previous != null && at.secondsSince(previous) < 30 * 60) return null
    val day = when {
        sameDay(at, now, zone) -> L("Today")
        isYesterday(at, now, zone) -> L("Yesterday")
        withinWeek(at, now, zone) -> weekdayName(at, zone)
        else -> monthDay(at, zone)
    }
    return "$day ${hourMinute(at, zone)}"
}
