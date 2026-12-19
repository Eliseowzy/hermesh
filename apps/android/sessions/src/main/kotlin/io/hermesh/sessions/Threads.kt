package io.hermesh.sessions

import hermesh.identity.v1.Identity.RuntimeMode
import hermesh.session.v1.SessionOuterClass
import hermesh.session.v1.SessionOuterClass.ActorKind
import hermesh.session.v1.SessionOuterClass.BackgroundTaskStatus
import hermesh.session.v1.SessionOuterClass.InteractionMode
import hermesh.session.v1.SessionOuterClass.RunStatus
import hermesh.session.v1.SessionOuterClass.RuntimeRequestStatus
import hermesh.session.v1.SessionOuterClass.SessionStatus
import hermesh.session.v1.SessionOuterClass.TurnItemKind

// The unified session view's state: runtime modes, the composer's action, and the projection a session's events
// fold into. A port of HermeshSessions/Threads.swift.

/** Ordered runtime autonomy modes from strictest to broadest. */
val orderedRuntimeModes = listOf(
    RuntimeMode.RUNTIME_MODE_SUPERVISED, RuntimeMode.RUNTIME_MODE_AUTO_EDITS, RuntimeMode.RUNTIME_MODE_AUTO, RuntimeMode.RUNTIME_MODE_FULL_ACCESS,
)

fun runtimeModeRank(mode: RuntimeMode) = when (mode) {
    RuntimeMode.RUNTIME_MODE_SUPERVISED -> 1
    RuntimeMode.RUNTIME_MODE_AUTO_EDITS -> 2
    RuntimeMode.RUNTIME_MODE_FULL_ACCESS -> 4
    else -> 3
}

/** Clamps a requested mode to a principal's grant ceiling; an unspecified ceiling is full access. */
fun clampRuntimeMode(requested: RuntimeMode, ceiling: RuntimeMode): RuntimeMode {
    val req = if (requested == RuntimeMode.RUNTIME_MODE_UNSPECIFIED) RuntimeMode.RUNTIME_MODE_AUTO else requested
    val cap = if (ceiling == RuntimeMode.RUNTIME_MODE_UNSPECIFIED) RuntimeMode.RUNTIME_MODE_FULL_ACCESS else ceiling
    return if (runtimeModeRank(req) <= runtimeModeRank(cap)) req else cap
}

fun isRuntimeModeAllowed(candidate: RuntimeMode, ceiling: RuntimeMode): Boolean {
    val cap = if (ceiling == RuntimeMode.RUNTIME_MODE_UNSPECIFIED) RuntimeMode.RUNTIME_MODE_FULL_ACCESS else ceiling
    return runtimeModeRank(candidate) <= runtimeModeRank(cap)
}

/** How broadly the user grants a pending tool approval (trust-ladder segmented control). */
enum class ApprovalScope(val raw: String) { Once("once"), Always("always"), FullAccess("fullAccess") }

/** Ordered trust-ladder options offered on an approval card. */
fun availableApprovalScopes(canAlwaysAllow: Boolean, canSwitchToFullAccess: Boolean): List<ApprovalScope> =
    listOfNotNull(ApprovalScope.Once, ApprovalScope.Always.takeIf { canAlwaysAllow }, ApprovalScope.FullAccess.takeIf { canSwitchToFullAccess })

/** Keeps the selected scope valid when available options change. */
fun clampedApprovalScope(selected: ApprovalScope, available: List<ApprovalScope>) = if (selected in available) selected else ApprovalScope.Once

/** Whether a session approval panel should offer a shortcut to Full Access. */
fun canOfferSessionFullAccess(currentMode: RuntimeMode, ceiling: RuntimeMode) =
    clampRuntimeMode(currentMode, ceiling) != RuntimeMode.RUNTIME_MODE_FULL_ACCESS && isRuntimeModeAllowed(RuntimeMode.RUNTIME_MODE_FULL_ACCESS, ceiling)

fun runtimeModeTitle(mode: RuntimeMode): String = when (mode) {
    RuntimeMode.RUNTIME_MODE_SUPERVISED -> L("Supervised")
    RuntimeMode.RUNTIME_MODE_AUTO_EDITS -> L("Auto Edits")
    RuntimeMode.RUNTIME_MODE_FULL_ACCESS -> L("Full Access")
    else -> L("Auto")
}

fun interactionModeTitle(mode: InteractionMode): String = if (mode == InteractionMode.INTERACTION_MODE_PLAN) L("Plan") else L("Code")

fun isPurePlanApproval(p: SessionOuterClass.MessageProposal): Boolean =
    p.requestId.isNotEmpty() && p.approvePlan && p.answersCount == 0 && p.text.trim().isEmpty()

/** What a proposal says in one line: its words, else what it answers, quotes, or attaches. */
fun proposalPreview(p: SessionOuterClass.MessageProposal, approvesPlan: String): String {
    val text = p.text.trim()
    if (p.requestId.isNotEmpty()) {
        if (isPurePlanApproval(p)) return approvesPlan
        val said = p.answersMap.keys.sorted().flatMap { k ->
            val a = p.answersMap[k] ?: return@flatMap emptyList()
            val custom = a.customText.trim()
            a.selectedOptionsList + listOfNotNull(custom.ifEmpty { null })
        }
        if (said.isNotEmpty()) return if (text.isEmpty()) said.joinToString(" · ") else "${said.joinToString(" · ")} · ${p.text}"
        if (text.isNotEmpty()) return p.text
    }
    if (text.isNotEmpty()) return p.text
    for (q in p.quotesList) {
        val note = q.note.trim()
        if (note.isNotEmpty()) return note
        val excerpt = q.text.trim()
        if (excerpt.isNotEmpty()) return excerpt
    }
    return p.attachmentsList.joinToString(", ") { it.name }
}

fun sessionStatusTitle(status: SessionStatus): String = when (status) {
    SessionStatus.SESSION_STATUS_PREPARING -> L("Preparing")
    SessionStatus.SESSION_STATUS_RUNNING -> L("Running")
    SessionStatus.SESSION_STATUS_WAITING_INPUT -> L("Waiting for you")
    SessionStatus.SESSION_STATUS_QUEUED -> L("Queued")
    SessionStatus.SESSION_STATUS_CRASHED -> L("Failed")
    SessionStatus.SESSION_STATUS_ARCHIVED -> L("Archived")
    else -> L("Idle")
}

/** Polymorphic primary composer action in unified session UI. */
enum class SessionComposerAction(val raw: String) {
    Start("start"), Send("send"), Stop("stop"), Steer("steer"), Queue("queue"), QueueOffline("queueOffline");

    val title: String
        get() = when (this) {
            Start -> L("Start Thread")
            Send -> L("Send")
            Stop -> L("Stop")
            Steer -> L("Steer")
            Queue -> L("Queue")
            QueueOffline -> L("Queue (Offline)")
        }
}

fun composerPrimaryAction(hasSession: Boolean, status: SessionStatus, draftNotEmpty: Boolean, machineOnline: Boolean, supportsLiveSteer: Boolean): SessionComposerAction {
    if (!machineOnline) return SessionComposerAction.QueueOffline
    if (!hasSession) return SessionComposerAction.Start
    if (status == SessionStatus.SESSION_STATUS_PREPARING || status == SessionStatus.SESSION_STATUS_RUNNING) {
        if (!draftNotEmpty) return SessionComposerAction.Stop
        return if (supportsLiveSteer && status == SessionStatus.SESSION_STATUS_RUNNING) SessionComposerAction.Steer else SessionComposerAction.Queue
    }
    if (status == SessionStatus.SESSION_STATUS_WAITING_INPUT) return if (draftNotEmpty) SessionComposerAction.Send else SessionComposerAction.Stop
    if (status == SessionStatus.SESSION_STATUS_QUEUED) return SessionComposerAction.Queue
    return SessionComposerAction.Send
}

/** Shared localized labels for unified Session UI surfaces. */
object SessionWorkspaceStrings {
    val newSession get() = L("New Thread")
    val approveOnce get() = L("Approve Once")
    val allowInSession get() = L("Allow in Thread")
    val decline get() = L("Decline")
    val approvePlan get() = L("Approve Plan & Code")
    val checkpoints get() = L("Checkpoints")
    val changes get() = L("Changes")
    val rewindFiles get() = L("Rewind Files")
}

private inline fun <T> MutableList<T>.upsert(value: T, same: (T) -> Boolean) {
    val idx = indexOfFirst(same)
    if (idx >= 0) this[idx] = value else add(value)
}

/** Deterministic client-side event-sourced reducer matching Go kernel.Engine and @hermesh/core. */
fun applySessionEvent(event: SessionEvent, current: SessionProjection?): SessionProjection {
    val next = (current ?: SessionProjection.getDefaultInstance()).toBuilder()
    val prevLastSeq = next.session.progress.lastEventSeq
    if (event.hasSession()) next.session = event.session
    val maxSeq = maxOf(prevLastSeq, next.session.progress.lastEventSeq, event.seq, Comparator { a, b -> java.lang.Long.compareUnsigned(a, b) })
    if (next.session.progress.lastEventSeq != maxSeq) {
        next.session = next.session.toBuilder().setProgress(next.session.progress.toBuilder().setLastEventSeq(maxSeq)).build()
    }

    if (event.hasRun()) {
        val runs = next.runsList.toMutableList()
        runs.upsert(event.run) { it.runId == event.run.runId }
        next.clearRuns().addAllRuns(runs)
    }

    if (event.type == "item.delta" && event.targetItemId.isNotEmpty() && event.textDelta.isNotEmpty() && !event.hasItem()) {
        if (event.seq == 0L || event.seq != prevLastSeq) {
            val idx = next.itemsList.indexOfFirst { it.itemId == event.targetItemId }
            if (idx >= 0) {
                val it = next.itemsList[idx]
                next.setItems(idx, it.toBuilder().setText(it.text + event.textDelta).setStreaming(true))
            }
        }
    } else if (event.hasItem()) {
        val items = next.itemsList.toMutableList()
        items.upsert(event.item) { it.itemId == event.item.itemId }
        next.clearItems().addAllItems(items.sortedWith { a, b -> java.lang.Long.compareUnsigned(a.seq, b.seq) })
    }

    if (event.hasBackgroundTask()) {
        val tasks = next.backgroundTasksList.toMutableList()
        tasks.upsert(event.backgroundTask) { it.taskId == event.backgroundTask.taskId }
        next.clearBackgroundTasks().addAllBackgroundTasks(tasks)
    }

    if (event.type == "session.rolled_back" && event.hasCheckpoint()) {
        val maxOrd = event.checkpoint.runOrdinal
        val removed = next.runsList.filter {
            it.ordinal > maxOrd && it.status != RunStatus.RUN_STATUS_QUEUED && it.status != RunStatus.RUN_STATUS_CANCELLED
        }.map { it.runId }.toSet()
        val runs = next.runsList.map { if (it.runId in removed) it.toBuilder().setStatus(RunStatus.RUN_STATUS_ROLLED_BACK).build() else it }
        val items = next.itemsList.filter { it.runId !in removed }
        val tasks = next.backgroundTasksList.filter { it.runId !in removed }
        val checkpoints = next.checkpointsList.filter { it.runOrdinal <= maxOrd }
        next.clearRuns().addAllRuns(runs).clearItems().addAllItems(items).clearBackgroundTasks().addAllBackgroundTasks(tasks)
            .clearCheckpoints().addAllCheckpoints(checkpoints)
        if (maxOrd == 0) next.hasEarlierItems = false
    }

    // A message a person the session is shared with wrote, waiting for its owner (docs/collaboration-collaborator.md §3.2):
    // kept while it waits, or declined and not yet seen by its author.
    if (event.hasProposal()) {
        val list = next.proposalsList.toMutableList()
        list.upsert(event.proposal) { it.proposalId == event.proposal.proposalId }
        next.clearProposals().addAllProposals(list.filter { shownProposal(it) })
    }

    if (event.hasRequest()) {
        val reqs = next.requestsList.toMutableList()
        reqs.upsert(event.request) { it.requestId == event.request.requestId }
        next.clearRequests().addAllRequests(reqs)
    }

    if (event.hasCheckpoint() && event.checkpoint.checkpointId.isNotEmpty()) {
        val cps = next.checkpointsList.toMutableList()
        cps.upsert(event.checkpoint) { it.checkpointId == event.checkpoint.checkpointId }
        next.clearCheckpoints().addAllCheckpoints(cps)
    }
    return next.build()
}

/** Whether a proposal stays on the page: while it waits, or declined and not yet seen by its author. */
fun shownProposal(p: SessionOuterClass.MessageProposal): Boolean =
    p.status == SessionOuterClass.ProposalStatus.PROPOSAL_STATUS_PENDING ||
        (p.status == SessionOuterClass.ProposalStatus.PROPOSAL_STATUS_DECLINED && !p.acknowledged)

/** Folds a batch of ordered SessionEvent frames into current in a single pass. */
fun applySessionEventBatch(events: List<SessionEvent>, current: SessionProjection?): SessionProjection =
    events.fold(current ?: SessionProjection.getDefaultInstance()) { acc, ev -> applySessionEvent(ev, acc) }

data class ProjectionPage(val projection: SessionProjection, val hasEarlier: Boolean)

/**
 * Slices proj.items to a tail or earlier page of at most itemLimit items, snapping page starts to run boundaries when
 * reasonable so turn headers stay stable across upward pagination.
 */
fun paginateSessionProjection(proj: SessionProjection, itemLimit: Int, beforeItemSeq: Long = 0): ProjectionPage {
    if (itemLimit <= 0) return ProjectionPage(proj, proj.hasEarlierItems)
    val items = proj.itemsList
    val limit = itemLimit
    if (beforeItemSeq > 0) {
        val end = items.indexOfFirst { it.seq >= beforeItemSeq }.let { if (it < 0) items.size else it }
        var start = maxOf(0, end - limit)
        if (start in 1 until end) {
            val rid = items[start].runId
            while (start > 0 && items[start - 1].runId == rid && end - start < limit * 2) start--
        }
        val hasEarlier = start > 0 || proj.hasEarlierItems
        return ProjectionPage(proj.toBuilder().clearItems().addAllItems(items.subList(start, end)).setHasEarlierItems(hasEarlier).build(), hasEarlier)
    }
    if (items.size <= limit) return ProjectionPage(proj, proj.hasEarlierItems)
    var start = items.size - limit
    val activeId = proj.session.activeRunId
    if (activeId.isNotEmpty()) {
        var i = start - 1
        while (i >= 0 && start - i < 256) {
            if (items[i].runId == activeId) start = i
            i--
        }
    }
    if (start > 0) {
        val rid = items[start].runId
        while (start > 0 && items[start - 1].runId == rid && items.size - start < limit * 2) start--
    }
    if (start == 0) return ProjectionPage(proj, proj.hasEarlierItems)
    return ProjectionPage(proj.toBuilder().clearItems().addAllItems(items.subList(start, items.size)).setHasEarlierItems(true).build(), true)
}

data class MergedProjection(val projection: SessionProjection, val replacedDisjointTail: Boolean)

/** Merges a fetched tail or earlier GetSession page into existing, keeping a contiguous suffix of turn items. */
fun mergeSessionProjectionPage(existing: SessionProjection?, incoming: SessionProjection, beforeItemSeq: Long = 0): MergedProjection {
    if (existing == null || existing.itemsCount == 0) return MergedProjection(incoming, false)
    fun mergeItems(older: List<TurnItem>, newer: List<TurnItem>, runs: List<Run>): List<TurnItem> {
        val rolledBack = runs.filter { it.status == RunStatus.RUN_STATUS_ROLLED_BACK }.map { it.runId }.toSet()
        val byId = LinkedHashMap<String, TurnItem>()
        for (it in older) if (it.runId !in rolledBack) byId[it.itemId] = it
        for (it in newer) if (it.runId !in rolledBack) byId[it.itemId] = it
        return byId.values.sortedBy { it.seq }
    }
    if (beforeItemSeq > 0) {
        if (incoming.itemsCount == 0) return MergedProjection(existing.toBuilder().setHasEarlierItems(incoming.hasEarlierItems).build(), false)
        if (beforeItemSeq < existing.itemsList[0].seq) return MergedProjection(existing, false)
        val base = if (incoming.session.progress.lastEventSeq > existing.session.progress.lastEventSeq) incoming else existing
        val items = mergeItems(incoming.itemsList, existing.itemsList, base.runsList)
        return MergedProjection(base.toBuilder().clearItems().addAllItems(items).setHasEarlierItems(incoming.hasEarlierItems).build(), false)
    }
    if (!incoming.hasEarlierItems || incoming.itemsCount == 0) return MergedProjection(incoming, false)
    val maxExSeq = existing.itemsList.last().seq
    val minInSeq = incoming.itemsList[0].seq
    if (maxExSeq < minInSeq) return MergedProjection(incoming, true)
    val items = mergeItems(existing.itemsList, incoming.itemsList, incoming.runsList)
    return MergedProjection(incoming.toBuilder().clearItems().addAllItems(items).setHasEarlierItems(existing.hasEarlierItems).build(), false)
}

/**
 * Runs waiting for a turn, in their order. One whose message is in the conversation already is that bubble, not the
 * queue's; a machine writes a queued run's message only once it starts.
 */
fun queuedRuns(projection: SessionProjection?): List<Run> {
    if (projection == null) return emptyList()
    val shown = projection.itemsList.filter { it.kind == TurnItemKind.TURN_ITEM_KIND_USER_MESSAGE }.map { it.runId }.toSet()
    return projection.runsList.filter { it.status == RunStatus.RUN_STATUS_QUEUED && it.runId !in shown }.sortedBy { it.queueOrder }
}

/** Clean user-facing text for a queued run, preferring the raw inbound mail body over internal prompt wrappers. */
fun queuedRunText(projection: SessionProjection?, run: Run): String {
    val mail = projection?.itemsList?.firstOrNull { it.runId == run.runId && it.kind == TurnItemKind.TURN_ITEM_KIND_MESSAGE_RECEIVED }
    return if (mail != null && mail.text.isNotEmpty()) mail.text else run.prompt
}

/** Display name of a non-owner sender when a queued run came from Her or another agent; null for owner runs. */
fun queuedRunSender(projection: SessionProjection?, run: Run): String? {
    val mail = projection?.itemsList?.firstOrNull { it.runId == run.runId && it.kind == TurnItemKind.TURN_ITEM_KIND_MESSAGE_RECEIVED }
    val kind = if (run.hasAuthor()) run.author.kind else ActorKind.ACTOR_KIND_UNSPECIFIED
    if (mail == null && (kind == ActorKind.ACTOR_KIND_UNSPECIFIED || kind == ActorKind.ACTOR_KIND_OWNER)) return null
    for (candidate in listOf(mail?.mailName, if (run.hasAuthor()) run.author.label else null, mail?.mailAddress, if (run.hasAuthor()) run.author.id else null)) {
        val s = candidate?.trim()
        if (!s.isNullOrEmpty()) return s
    }
    return null
}

fun pendingRequest(projection: SessionProjection?): RuntimeRequest? {
    if (projection == null) return null
    if (projection.hasSession()) {
        val pid = projection.session.pendingRequestId
        if (pid.isEmpty()) return null
        return projection.requestsList.firstOrNull { it.requestId == pid && it.status == RuntimeRequestStatus.RUNTIME_REQUEST_STATUS_PENDING }
    }
    return projection.requestsList.firstOrNull { it.status == RuntimeRequestStatus.RUNTIME_REQUEST_STATUS_PENDING }
}

fun activeBackgroundTasks(projection: SessionProjection?): List<SessionOuterClass.BackgroundTask> =
    projection?.backgroundTasksList?.filter { it.status == BackgroundTaskStatus.BACKGROUND_TASK_STATUS_RUNNING }
        ?.sortedWith(compareBy<SessionOuterClass.BackgroundTask> { !it.awaited }.thenBy { it.startedAt.seconds }) ?: emptyList()

fun backgroundTasks(projection: SessionProjection?): List<SessionOuterClass.BackgroundTask> {
    if (projection == null) return emptyList()
    return projection.backgroundTasksList.sortedWith { a, b ->
        val ar = a.status == BackgroundTaskStatus.BACKGROUND_TASK_STATUS_RUNNING
        val br = b.status == BackgroundTaskStatus.BACKGROUND_TASK_STATUS_RUNNING
        when {
            ar != br -> if (ar) -1 else 1
            ar -> if (a.awaited != b.awaited) (if (a.awaited) -1 else 1) else a.startedAt.seconds.compareTo(b.startedAt.seconds)
            else -> {
                val at = if (a.hasCompletedAt()) a.completedAt.seconds else a.startedAt.seconds
                val bt = if (b.hasCompletedAt()) b.completedAt.seconds else b.startedAt.seconds
                bt.compareTo(at)
            }
        }
    }
}

fun activeBackgroundItemIds(projection: SessionProjection?): Set<String> =
    projection?.backgroundTasksList?.filter { it.status == BackgroundTaskStatus.BACKGROUND_TASK_STATUS_RUNNING && it.itemId.isNotEmpty() }
        ?.map { it.itemId }?.toSet() ?: emptySet()
