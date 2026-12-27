package io.hermesh.android.session

import androidx.compose.runtime.Stable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import androidx.compose.ui.graphics.ImageBitmap
import androidx.compose.ui.unit.dp
import hermesh.identity.v1.Identity.RuntimeMode
import hermesh.session.v1.SessionOuterClass.AttachmentRef
import hermesh.session.v1.SessionOuterClass.Checkpoint
import hermesh.session.v1.SessionOuterClass.DispatchIntent
import hermesh.session.v1.SessionOuterClass.DispatchMessageRequest
import hermesh.session.v1.SessionOuterClass.FailureKind
import hermesh.session.v1.SessionOuterClass.InteractionMode
import hermesh.session.v1.SessionOuterClass.ManageQueueRequest
import hermesh.session.v1.SessionOuterClass.ManageQueueResponse
import hermesh.session.v1.SessionOuterClass.MessageEdit
import hermesh.session.v1.SessionOuterClass.MessageProposal
import hermesh.session.v1.SessionOuterClass.ModelSelection
import hermesh.session.v1.SessionOuterClass.ProviderInstance
import hermesh.session.v1.SessionOuterClass.QueueOperation
import hermesh.session.v1.SessionOuterClass.RespondRuntimeRequestRequest
import hermesh.session.v1.SessionOuterClass.Run
import hermesh.session.v1.SessionOuterClass.RunStatus
import hermesh.session.v1.SessionOuterClass.RuntimeRequest
import hermesh.session.v1.SessionOuterClass.SessionProjection
import hermesh.session.v1.SessionOuterClass.SessionStatus
import hermesh.session.v1.SessionOuterClass.UpdateProposalRequest
import hermesh.session.v1.SessionOuterClass.UpdateSessionRequest
import io.hermesh.android.AppModel
import io.hermesh.android.QuoteDraft
import io.hermesh.android.Root
import io.hermesh.android.Route
import io.hermesh.android.SessionChoices
import io.hermesh.android.adding
import io.hermesh.android.dispatchMessage
import io.hermesh.android.getSession
import io.hermesh.android.interrupt
import io.hermesh.android.listProviders
import io.hermesh.android.manageQueue
import io.hermesh.android.respondRuntimeRequest
import io.hermesh.android.sessionModels
import io.hermesh.android.sharedSession
import io.hermesh.android.stopBackgroundTask
import io.hermesh.android.subscribeSessionBatched
import io.hermesh.android.updateProposal
import io.hermesh.android.updateSession
import io.hermesh.android.uploadBlob
import io.hermesh.kit.APIError
import io.hermesh.kit.L
import io.hermesh.sessions.ComposerDraft
import io.hermesh.sessions.ComposerDraftStore
import io.hermesh.sessions.SCRATCH_PROJECT
import io.hermesh.sessions.SectionNewTarget
import io.hermesh.sessions.Session
import io.hermesh.sessions.SessionWaitKind
import io.hermesh.sessions.SessionWork
import io.hermesh.sessions.Step
import io.hermesh.sessions.TranscriptItem
import io.hermesh.sessions.TransientRetryInfo
import io.hermesh.sessions.TransientRetryKind
import io.hermesh.sessions.activeBackgroundTasks
import io.hermesh.sessions.agentTitle
import io.hermesh.sessions.applySessionEventBatch
import io.hermesh.sessions.backgroundTasks
import io.hermesh.sessions.clampRuntimeMode
import io.hermesh.sessions.dateOf
import io.hermesh.sessions.isHerConversation
import io.hermesh.sessions.liveReasoningText
import io.hermesh.sessions.mergeSessionProjectionPage
import io.hermesh.sessions.parseTransientRetry
import io.hermesh.sessions.providerInstance
import io.hermesh.sessions.providerUnusable
import io.hermesh.sessions.providersForRole
import io.hermesh.sessions.queuedRuns
import io.hermesh.sessions.sessionFailure
import io.hermesh.sessions.sessionFocusText
import io.hermesh.sessions.sessionWaitKind
import io.hermesh.sessions.sessionWork
import io.hermesh.sessions.sideCommand
import io.hermesh.sessions.statusTitle
import io.hermesh.sessions.transcriptItemSeq
import io.hermesh.sessions.transcriptRowSeq
import io.hermesh.sessions.updatedDate
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Job
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch
import java.util.UUID

// A port of SessionPage.swift's state and what it does: a session under way (or a new one) over the same composer.
// The page's view is SessionPage.kt; the new session's ask and the composer's sheets are their own files.

/** A file or picture attached in the composer, waiting to be sent. */
data class Attached(val ref: AttachmentRef, val picture: ImageBitmap?) {
    val id: String get() = ref.blobSha256
}

/** Something a conversation's end asks to be scrolled to (SwiftUI's `spoken` counter): bumped, the list goes to its end. */
@Stable
class SessionPageState(val model: AppModel, val sessionID: String, val isRoot: Boolean, val askedTarget: SectionNewTarget, val scope: CoroutineScope) {
    companion object {
        const val PAGE_ITEM_LIMIT = 80
        const val STREAM_PACE_MS = 80L
    }

    val isNew get() = sessionID.isEmpty()

    var machineID by mutableStateOf("")
    var projectID by mutableStateOf(SCRATCH_PROJECT)
    var place by mutableStateOf(SessionPlace())
    var branches by mutableStateOf<SessionBranches?>(null)
    var pickingBranch by mutableStateOf(false)
    /** A project group's: the repositories this session takes, and the branches it can start from (null while read). */
    var groupRepos by mutableStateOf(emptyList<String>())
    var groupBranchList by mutableStateOf<List<io.hermesh.android.GroupBranch>?>(null)
    var selection by mutableStateOf(ModelSelection.getDefaultInstance())
    var mode by mutableStateOf(RuntimeMode.RUNTIME_MODE_AUTO)
    var plan by mutableStateOf(false)
    var providers by mutableStateOf(emptyList<ProviderInstance>())
    var providersStale by mutableStateOf(false)
    var providersMachineID by mutableStateOf("")
    var ceiling by mutableStateOf(RuntimeMode.RUNTIME_MODE_UNSPECIFIED)
    var draft by mutableStateOf("")
    var sending by mutableStateOf(false)
    var attached by mutableStateOf(emptyList<Attached>())
    var quotes by mutableStateOf(emptyList<QuoteDraft>())
    var marking by mutableStateOf<QuoteDraft?>(null)
    val quoting = SessionQuoting()
    var loadedDraftKey by mutableStateOf<String?>(null)
    var uploading by mutableIntStateOf(0)
    var attaching by mutableStateOf(false)
    var projection by mutableStateOf<SessionProjection?>(null)
    var initialized by mutableStateOf(false)
    var following by mutableStateOf(false)
    var pickingModel by mutableStateOf(false)
    var pickingContinuation by mutableStateOf(false)

    /** Bumped to bring the conversation to its end (something was said, or asked to be seen). */
    var spoken by mutableIntStateOf(0)
    var atEnd by mutableStateOf(true)

    /** How far the conversation is scrolled up from its end. */
    var awayFromEnd by mutableStateOf(0.dp)

    /** A quote's message to bring into view, by its row's id. */
    var scrollTo by mutableStateOf<Long?>(null)
    var loadingEarlierItems by mutableStateOf(false)
    var earlierBlockedOffline by mutableStateOf(false)
    var renaming by mutableStateOf(false)
    var deleting by mutableStateOf(false)
    var showingBackgroundTasks by mutableStateOf(false)
    var backgroundFocus by mutableStateOf("")
    var showingSide by mutableStateOf(false)
    var managingRuns by mutableStateOf(emptySet<String>())
    var batchManagingQueue by mutableStateOf(false)
    var questionTyping by mutableStateOf(false)

    /**
     * Whose session this is while another owner shares it with this one, and the same once they stopped sharing it
     * (docs/collaboration.md §3.2).
     */
    var sharer by mutableStateOf<String?>(null)
    var sharerGone by mutableStateOf<String?>(null)

    /** A collaborator's waiting message, back in the composer to be changed (docs/collaboration-collaborator.md §3.3). */
    var editingProposal by mutableStateOf<MessageProposal?>(null)
    /** The proposal being sent, declined or changed now. */
    var proposalBusy by mutableStateOf("")

    /** Sends, declines, withdraws or acknowledges a waiting message, or edits it: one call at a time for it. */
    fun proposalCall(p: MessageProposal, call: suspend (io.hermesh.android.AppAPI) -> Unit) {
        val api = model.api ?: return
        proposalBusy = p.proposalId
        scope.launch {
            try {
                call(api)
            } catch (e: CancellationException) {
                throw e
            } catch (e: Exception) {
                model.report(e)
            } finally {
                proposalBusy = ""
            }
        }
    }

    /** Saved as the next version of the same waiting message, where it was (§3.3). */
    fun saveProposal(p: MessageProposal, text: String, files: List<Attached>) {
        val key = draftKey
        val sentQuotes = quotes.map { it.messageQuote }
        proposalCall(p) { api ->
            api.updateProposal(
                UpdateProposalRequest.newBuilder().setCommandId(UUID.randomUUID().toString()).setSessionId(sessionID).setProposalId(p.proposalId)
                    .setRevision(p.revision)
                    .setEdit(MessageEdit.newBuilder().setText(text).addAllAttachments(files.map { it.ref }).addAllQuotes(sentQuotes))
                    .build(),
            )
            model.drafts.clear(key)
            draft = ""
            attached = emptyList()
            quotes = emptyList()
            editingProposal = null
        }
    }
    var queueTyping by mutableStateOf(false)
    var retryingTurn by mutableStateOf(false)
    var focused by mutableStateOf(false)

    /** Asks the composer to take the keyboard (Reply). */
    var focusAsked by mutableIntStateOf(0)
    var rewindTarget by mutableStateOf<RewindSheetTarget?>(null)
    var starting by mutableStateOf<Starting?>(null)

    /** What only a new session's page keeps (SessionNew.kt). */
    val fresh = NewSessionState()
    private var lastSend: Job? = null
    private var retrySleep: Job? = null

    // What the page reads off the model and its projection.

    val listedSession: Session? get() = if (isNew) null else model.session(sessionID)

    val canKeepConversation: Boolean
        get() = !isNew && sharerGone == null &&
            (model.sessions.any { it.sessionId == sessionID } || model.sharing.sharedWithMeList.any { it.sessionId == sessionID })

    val activeProjection: SessionProjection?
        get() {
            val p = projection
            if (p != null && p.session.sessionId == sessionID) return p
            if (isNew) return null
            return model.conversations.peek(sessionID)
        }

    val currentSession: Session?
        get() {
            val p = activeProjection
            if (!isNew && p != null) {
                val listed = listedSession
                if (listed != null && (listed.progress.lastEventSeq > p.session.progress.lastEventSeq ||
                        (listed.progress.lastEventSeq == p.session.progress.lastEventSeq && listed.updatedDate > p.session.updatedDate))
                ) return listed
                return p.session
            }
            return listedSession
        }

    val failedRun: Run?
        get() {
            if (sessionFailure(currentSession) == null) return null
            val runs = activeProjection?.runsList ?: return null
            return runs.lastOrNull { it.status != RunStatus.RUN_STATUS_QUEUED && it.status != RunStatus.RUN_STATUS_ROLLED_BACK && (it.status == RunStatus.RUN_STATUS_FAILED || it.errorMessage.isNotEmpty()) }
                ?: runs.lastOrNull { it.status != RunStatus.RUN_STATUS_QUEUED && it.status != RunStatus.RUN_STATUS_ROLLED_BACK }
        }

    val quotaRun: Run?
        get() {
            val f = sessionFailure(currentSession) ?: return null
            if (f.kind != FailureKind.FAILURE_KIND_QUOTA) return null
            return activeProjection?.runsList?.lastOrNull { it.failure.kind == FailureKind.FAILURE_KIND_QUOTA && it.failure.message == f.message }
        }

    val failedSelection: ModelSelection
        get() {
            val raw = (quotaRun ?: failedRun)?.modelSelection ?: currentSession?.modelSelection ?: ModelSelection.getDefaultInstance()
            val instID = raw.instanceId.ifEmpty { currentSession?.agent ?: "" }
            if (raw.instanceId.isNotEmpty() && raw.model.isNotEmpty()) return raw
            val inst = providers.firstOrNull { it.instanceId == instID }
            val slug = raw.model.ifEmpty { inst?.modelsList?.firstOrNull { it.isDefault }?.slug ?: inst?.modelsList?.firstOrNull()?.slug ?: "" }
            return raw.toBuilder().setInstanceId(instID).setModel(slug).build()
        }

    val canRecoverHere: Boolean
        get() {
            if (sessionFailure(currentSession) == null || isNew || !online || !reachable) return false
            val st = currentSession?.status ?: return false
            return (st == SessionStatus.SESSION_STATUS_IDLE || st == SessionStatus.SESSION_STATUS_CRASHED) && queuedRuns(activeProjection).isEmpty()
        }

    val canRetryFailure: Boolean
        get() {
            if (!canRecoverHere) return false
            val f = sessionFailure(currentSession) ?: return false
            val fs = failedSelection
            val changed = fs.instanceId.isNotEmpty() && selection.instanceId.isNotEmpty() && selection != fs
            val nonRetryableSame = setOf(FailureKind.FAILURE_KIND_QUOTA, FailureKind.FAILURE_KIND_MODEL_UNAVAILABLE, FailureKind.FAILURE_KIND_INVALID_REQUEST, FailureKind.FAILURE_KIND_REFUSED)
            if (f.kind !in nonRetryableSame) return true
            return changed && (f.kind != FailureKind.FAILURE_KIND_QUOTA || selection.instanceId != fs.instanceId)
        }

    val recoveryProviders: List<ProviderInstance>
        get() {
            if (!canRecoverHere || providersStale || providersMachineID != effectiveMachineID) return emptyList()
            val f = sessionFailure(currentSession) ?: return emptyList()
            val fs = failedSelection
            if (fs.instanceId.isEmpty()) return emptyList()
            val agents = findProject(effectiveMachineID, effectiveProjectID)?.agentsList ?: emptyList()
            val configured = providersForRole(providers, forHer = false).filter { it.modelsCount > 0 && providerUnusable(it, agents) == null }
            if (f.kind == FailureKind.FAILURE_KIND_QUOTA) {
                if (quotaRun == null || configured.size <= 1) return emptyList()
                return configured.filter { it.instanceId != fs.instanceId }
            }
            val switchKinds = setOf(
                FailureKind.FAILURE_KIND_NETWORK, FailureKind.FAILURE_KIND_RATE_LIMIT, FailureKind.FAILURE_KIND_PROVIDER_ERROR, FailureKind.FAILURE_KIND_TIMEOUT,
                FailureKind.FAILURE_KIND_STALLED, FailureKind.FAILURE_KIND_MODEL_UNAVAILABLE, FailureKind.FAILURE_KIND_CONTEXT_OVERFLOW,
            )
            if (f.kind !in switchKinds) return emptyList()
            return configured.mapNotNull { p ->
                if (p.instanceId != fs.instanceId) return@mapNotNull p
                val models = p.modelsList.filter { it.slug != fs.model }
                if (models.isEmpty()) null else p.toBuilder().clearModels().addAllModels(models).build()
            }
        }

    val activeBgTasks get() = activeBackgroundTasks(activeProjection)
    val allBgTasks get() = backgroundTasks(activeProjection)
    val effectiveMachineID: String get() = if (isNew) machineID else currentSession?.machineId ?: machineID
    val effectiveProjectID: String get() = if (isNew) projectID else currentSession?.projectId ?: projectID
    val machine get() = model.machines.firstOrNull { it.machineId == effectiveMachineID }
    val online: Boolean get() = machine?.let { it.online || it.local } ?: true
    val running: Boolean
        get() = when (currentSession?.status ?: SessionStatus.SESSION_STATUS_IDLE) {
            SessionStatus.SESSION_STATUS_PREPARING, SessionStatus.SESSION_STATUS_RUNNING -> true
            SessionStatus.SESSION_STATUS_WAITING_INPUT -> currentSession?.activeRunId?.isNotEmpty() == true
            else -> false
        }

    val reachable: Boolean
        get() {
            val m = machine ?: return true
            return m.local || (model.status.relayConnected && m.online && m.unreachable.isEmpty())
        }

    val clamped: RuntimeMode get() = clampRuntimeMode(mode, ceiling)

    val draftKey: String
        get() = when {
            !isNew -> ComposerDraftStore.key(sessionID)
            starting != null -> "starting:${starting!!.request.commandId}"
            else -> ComposerDraftStore.NEW_SESSION_KEY
        }

    /** The agent, as quotes name it. */
    val agentLabel: String get() = currentSession?.let { agentTitle(it.agent) } ?: ""

    fun projects(on: String): Pair<List<hermesh.local.v1.Local.Project>, Boolean> {
        val live = model.projects.filter { it.machineId == on }
        val m = model.machines.firstOrNull { it.machineId == on }
        if (m == null || m.online || m.local) return live to false
        val list = live.ifEmpty { SessionChoices.lastProjects(on) }
        return list to list.isNotEmpty()
    }

    fun findProject(machine: String, project: String) = projects(machine).first.firstOrNull { it.projectId == project }

    /** Whether what the page holds is the session as its list knows it (or all there is while it can't be read). */
    fun historyReady(s: Session): Boolean {
        val p = activeProjection ?: return false
        if (!initialized && model.conversations.peek(sessionID) == null) return false
        val target = listedSession?.progress?.lastEventSeq ?: s.progress.lastEventSeq
        if (p.session.progress.lastEventSeq >= target) return true
        return p.itemsCount > 0 && !reachable
    }

    fun apply(s: Session) {
        machineID = s.machineId
        projectID = s.projectId
        if (s.hasModelSelection()) selection = s.modelSelection
        if (s.runtimeMode != RuntimeMode.RUNTIME_MODE_UNSPECIFIED) mode = s.runtimeMode
        plan = s.interactionMode == InteractionMode.INTERACTION_MODE_PLAN
        if (s.maxRuntimeMode != RuntimeMode.RUNTIME_MODE_UNSPECIFIED) ceiling = s.maxRuntimeMode
    }

    // Opening and following

    /** An existing session's page opening: what this phone kept of it, at once. (A new one: SessionNew.kt's startNew.) */
    suspend fun start() {
        atEnd = true
        if (isNew) {
            startNew()
            return
        }
        if (projection?.session?.sessionId != sessionID) {
            val cached = model.conversations.peek(sessionID)
            if (cached != null) {
                model.conversations.touch(sessionID)
                apply(cached.session)
                projection = cached
            } else {
                val loaded = model.conversations.load(sessionID)
                if (loaded != null) {
                    if (projection?.session?.sessionId != sessionID || (projection?.session?.progress?.lastEventSeq ?: 0) < loaded.session.progress.lastEventSeq) {
                        apply(loaded.session)
                        projection = loaded
                    }
                } else if (projection?.session?.sessionId != sessionID) {
                    projection = null
                }
            }
        }
        initialized = true
    }

    fun wakeRetry() {
        retrySleep?.cancel()
        retrySleep = null
    }

    private suspend fun waitBeforeRetry(seconds: Int) {
        val sleep = scope.launch { delay(seconds * 1000L) }
        retrySleep = sleep
        try {
            sleep.join()
        } finally {
            if (retrySleep == sleep) retrySleep = null
        }
    }

    /**
     * A session's projection, then its events as they come, until the page goes: what this phone kept at once, the
     * latest page by GetSession whenever what is here may lag (so finished work never replays event by event), then
     * events from lastEventSeq, a burst drawn as one change.
     */
    suspend fun followSession() {
        val api = model.api ?: return
        var applied = projection != null
        // Opened right after Send on what it knew: read the whole session once, not only what comes after it.
        var seeded = model.seededSessions.remove(sessionID) || projection?.itemsList?.any { it.itemId == "starting" } == true
        if (projection == null) {
            val cached = runCatching { api.getSession(sessionID, cachedOnly = true, compact = true, itemLimit = PAGE_ITEM_LIMIT) }.getOrNull()
            if (cached != null && cached.hasProjection() && cached.projection.hasSession()) {
                applied = true
                apply(cached.projection.session)
                projection = cached.projection
            }
        }
        var failures = 0
        while (true) {
            try {
                val curSeq = projection?.session?.progress?.lastEventSeq ?: 0
                val targetSeq = listedSession?.progress?.lastEventSeq ?: 0
                val staleStream = projection?.itemsList?.any { it.streaming } == true
                val worldCurrent = model.isDemo || (model.watched && model.status.relayConnected)
                val needsSnapshot = projection == null || projection?.itemsCount == 0 || failures > 0 || seeded || !worldCurrent || targetSeq > curSeq || staleStream
                if (needsSnapshot) {
                    val first = api.getSession(sessionID, compact = true, itemLimit = PAGE_ITEM_LIMIT)
                    if (!applied && first.projection.hasSession()) {
                        applied = true
                        apply(first.projection.session)
                    }
                    if (!first.fromCache) {
                        seeded = false
                        val merged = mergeSessionProjectionPage(projection, first.projection, 0)
                        val next = merged.projection
                        val p = projection
                        val changed = p == null || curSeq != next.session.progress.lastEventSeq || staleStream || p.itemsCount != next.itemsCount ||
                            p.hasEarlierItems != next.hasEarlierItems || p.session != next.session
                        if (changed) projection = next
                        if (canKeepConversation && (next.itemsCount > 0 || next.hasSession())) model.conversations.keep(sessionID, next)
                        following = true
                        failures = 0
                    } else {
                        if (projection == null || (projection?.itemsCount == 0 && first.projection.itemsCount > 0)) projection = first.projection
                        // Read from this phone's cache, the machine out of reach: GetSession again once it can be
                        // reached, rather than subscribing from a stale or zero seq.
                        throw APIError("unavailable", "waiting for session from machine")
                    }
                }
                if (seeded) throw APIError("unavailable", "waiting for session from machine")
                val after = if (projection?.itemsCount == 0) 0 else projection?.session?.progress?.lastEventSeq ?: 0
                api.subscribeSessionBatched(sessionID, afterSeq = after).collect { batch ->
                    following = true
                    failures = 0
                    projection = applySessionEventBatch(batch, projection)
                    batch.lastOrNull { it.hasSession() && it.session.interactionMode != InteractionMode.INTERACTION_MODE_UNSPECIFIED }?.let {
                        plan = it.session.interactionMode == InteractionMode.INTERACTION_MODE_PLAN
                    }
                    // What came is on the page at once; what comes within the next moment is one change, not one each.
                    delay(STREAM_PACE_MS)
                }
            } catch (e: CancellationException) {
                throw e
            } catch (e: APIError) {
                if (e.code == "not_found") {
                    // A shared session that went: its page says so (sharerGone).
                    if (sharer != null) return
                    model.path = model.path.filterNot { it == Route.Session(sessionID) }
                    if ((model.root as? Root.Session)?.id == sessionID) model.root = Root.Overview
                    return
                }
                fallback()
            } catch (_: Exception) {
                fallback()
            }
            if (following) failures = 0
            following = false
            failures += 1
            waitBeforeRetry(minOf(30, 1 shl minOf(5, failures - 1)))
        }
    }

    private fun fallback() {
        if (projection == null) {
            model.session(sessionID)?.let {
                apply(it)
                projection = SessionProjection.newBuilder().setSession(it).build()
            }
        }
    }

    /** Earlier rows, a page more, when the conversation is scrolled near its top. */
    suspend fun loadEarlierItems() {
        if (loadingEarlierItems || earlierBlockedOffline) return
        val api = model.api ?: return
        val cur = projection ?: model.conversations.peek(sessionID) ?: return
        if (cur.session.sessionId != sessionID || !cur.hasEarlierItems) return
        val firstSeq = cur.itemsList.firstOrNull()?.seq ?: return
        if (firstSeq <= 0) return
        loadingEarlierItems = true
        try {
            val res = api.getSession(sessionID, compact = true, itemLimit = PAGE_ITEM_LIMIT, beforeItemSeq = firstSeq)
            val latest = projection ?: cur
            if (latest.session.sessionId != sessionID) return
            if (res.fromCache && res.projection.itemsCount == 0) {
                earlierBlockedOffline = true
                return
            }
            val merged = mergeSessionProjectionPage(latest, res.projection, firstSeq).projection
            projection = merged
            model.conversations.keep(sessionID, merged)
        } catch (e: CancellationException) {
            throw e
        } catch (_: Exception) {
            if (!reachable) earlierBlockedOffline = true
        } finally {
            loadingEarlierItems = false
        }
    }

    suspend fun loadProviders() {
        val mid = effectiveMachineID
        val pid = effectiveProjectID
        val api = model.api ?: return
        if (mid.isEmpty()) return
        // Another owner's session: the models its project allows, which a collaborator picks from (docs/collaboration-collaborator.md §3.3).
        val shared = model.sharedSession(sessionID)
        if (shared != null) {
            if (!io.hermesh.android.collaborates(shared.role)) return
            val list = try {
                model.sessionModels(sessionID)
            } catch (e: CancellationException) {
                throw e
            } catch (_: Exception) {
                return
            }
            if (mid != effectiveMachineID) return
            providersMachineID = mid
            providers = list
            return
        }
        val res = try {
            val r = api.listProviders(mid, if (pid == SCRATCH_PROJECT) "" else pid)
            if (mid != effectiveMachineID || pid != effectiveProjectID) return
            SessionChoices.keepProviders(mid, r)
            providersStale = false
            r
        } catch (e: CancellationException) {
            throw e
        } catch (_: Exception) {
            if (mid != effectiveMachineID || pid != effectiveProjectID) return
            providersStale = true
            SessionChoices.lastProviders(mid)
        } ?: return
        providersMachineID = mid
        providers = res.providersList
        if (res.maxRuntimeMode != RuntimeMode.RUNTIME_MODE_UNSPECIFIED) ceiling = res.maxRuntimeMode
        if (isNew) newProvidersLoaded(res, mid, pid)
    }

    // What the conversation's end says while the agent works

    fun workStatus(proj: SessionProjection?, steps: List<Step>): SessionWorkStatus? {
        val s = currentSession
        return when (s?.status) {
            SessionStatus.SESSION_STATUS_PREPARING -> SessionWorkStatus(L("Starting…"))
            SessionStatus.SESSION_STATUS_QUEUED -> if (!s.offlineQueued && !s.queueHeld) SessionWorkStatus(statusTitle(SessionStatus.SESSION_STATUS_QUEUED)) else null
            SessionStatus.SESSION_STATUS_RUNNING -> {
                val run = proj?.runsList?.firstOrNull { it.runId == s.activeRunId }
                val kind = sessionWork(proj)
                val focus = sessionFocusText(proj)
                val since = run?.let { dateOf(it.startedAt, it.hasStartedAt()) }
                val thinking = liveReasoningText(proj)
                if (kind == SessionWork.Waiting) {
                    parseTransientRetry(focus)?.let { return SessionWorkStatus(retryStatus(it), since = since, thinkingText = thinking) }
                    if (focus != null) return SessionWorkStatus(focus, since = since, thinkingText = thinking)
                    val quiet = dateOf(s.progress.quietSince, s.progress.hasQuietSince())
                    val wait = sessionWaitKind(proj)
                    val text = when (wait) {
                        SessionWaitKind.GeneratingContent -> L("Generating content…")
                        SessionWaitKind.AnalyzingResults -> L("Analyzing results…")
                        SessionWaitKind.FirstResponse -> L("Waiting for model response…")
                    }
                    return SessionWorkStatus(text, wait, since, quiet, thinking)
                }
                val text = when (kind) {
                    SessionWork.Tool -> L("Running tools…")
                    SessionWork.Thinking -> L("Thinking…")
                    SessionWork.Replying -> L("Replying…")
                    SessionWork.Waiting -> L("Waiting for model response…")
                    SessionWork.Working -> L("Working…")
                }
                SessionWorkStatus(focus ?: text, since = since, thinkingText = thinking)
            }
            SessionStatus.SESSION_STATUS_IDLE -> {
                if (sessionFailure(s) != null) return null
                val last = steps.lastOrNull() ?: return null
                if (last is Step.Item && last.item is TranscriptItem.TurnEnd) return null
                val awaited = activeBgTasks.filter { it.awaited }
                if (s.activeBackgroundCount <= 0 && awaited.isEmpty()) return null
                val count = maxOf(s.activeBackgroundCount, awaited.size)
                val since = awaited.firstOrNull()?.let { dateOf(it.startedAt, it.hasStartedAt()) }
                SessionWorkStatus(L("This reply finished; waiting for %lld background task(s) to report back…", count), since = since)
            }
            else -> null
        }
    }

    private fun retryStatus(r: TransientRetryInfo): String {
        val a = r.attempt
        return when (r.kind) {
            TransientRetryKind.Network -> if (a != null) L("Connection interrupted, retrying (attempt %lld)…", a) else L("Connection interrupted, retrying…")
            TransientRetryKind.RateLimit -> if (a != null) L("Rate limited, retrying (attempt %lld)…", a) else L("Rate limited, retrying…")
            TransientRetryKind.Server -> if (a != null) L("Service busy, retrying (attempt %lld)…", a) else L("Service busy, retrying…")
            TransientRetryKind.Generic -> if (a != null) L("Request interrupted, retrying (attempt %lld)…", a) else L("Request interrupted, retrying…")
        }
    }

    // The composer

    val isShellDraft: Boolean get() = !isNew && draft.trimStart(' ', '\t').startsWith("!")

    val canLiveSteer: Boolean
        get() {
            val cur = currentSession ?: return false
            if (cur.status != SessionStatus.SESSION_STATUS_RUNNING || cur.pendingRequestId.isNotEmpty()) return false
            val target = selection.instanceId.ifEmpty { cur.modelSelection.instanceId }
            if (providers.firstOrNull { it.instanceId == target }?.capabilities?.midTurnSteer != true) return false
            val run = activeProjection?.runsList?.firstOrNull { it.runId == cur.activeRunId && it.hasModelSelection() }
            val runningSel = run?.modelSelection ?: cur.modelSelection
            return selection.instanceId.isEmpty() || runningSel.instanceId.isEmpty() || selection == runningSel
        }

    fun loadDraftIfNeeded(key: String) {
        if (loadedDraftKey == key) return
        val saved = model.drafts.draft(key)
        loadedDraftKey = key
        draft = saved.text
        val store = SessionAttachmentStore
        attached = saved.attachments.map { Attached(it, store.pictures[it.blobSha256]) }
        for (ref in saved.attachments) {
            if (isSessionImageAttachment(ref) && store.pictures[ref.blobSha256] == null) {
                scope.launch { store.loadPicture(model.api, sessionID, effectiveMachineID, ref) }
            }
        }
    }

    fun editDraft(text: String) {
        draft = text
        if (loadedDraftKey == draftKey) model.drafts.save(ComposerDraft(text, attached.map { it.ref }), draftKey)
    }

    fun removeAttached(sha: String) {
        attached = attached.filterNot { it.id == sha }
        loadedDraftKey?.let { model.drafts.removeAttachment(sha, it) }
    }

    suspend fun upload(name: String, mime: String, data: ByteArray, targetKey: String, targetMachineID: String) {
        val api = model.api ?: return
        try {
            val ref = api.uploadBlob(targetMachineID, name, mime, data).attachment
            SessionAttachmentStore.keep(ref.blobSha256, name, data)
            model.drafts.addAttachment(ref, targetKey)
            if (loadedDraftKey == targetKey && attached.none { it.id == ref.blobSha256 }) {
                attached = attached + Attached(ref, SessionAttachmentStore.pictures[ref.blobSha256])
            }
        } catch (e: CancellationException) {
            throw e
        } catch (e: Exception) {
            model.report(e)
        }
    }

    /** Sends what the composer holds: a new session started, the next message, or a queued one. */
    fun send(explicitIntent: DispatchIntent? = null) {
        focused = false
        io.hermesh.android.hideKeyboard()
        val text = draft.trim()
        val api = model.api ?: return
        if (text.isEmpty() && attached.isEmpty() && !(!isNew && io.hermesh.android.quotesSendAlone(quotes))) return
        if (isNew) {
            sendNew(text, explicitIntent)
            return
        }
        val files = attached
        val cur = currentSession
        if (text == "/rewind" && files.isEmpty() && cur != null && !cur.isHerConversation && cur.status != SessionStatus.SESSION_STATUS_ARCHIVED && !cur.offlineQueued && online) {
            val choices = rewindTurnChoices()
            choices.firstOrNull()?.let { latest ->
                model.drafts.clear(draftKey)
                draft = ""
                openRewindSheet(latest.turn, latest.text, latest.attachments, choices)
                return
            }
        }
        val aside = sideCommand(text)
        if (aside != null && hasSide) {
            if (!openSide()) return
            model.drafts.clear(draftKey)
            draft = ""
            attached = emptyList()
            if (aside.isNotEmpty() || files.isNotEmpty()) {
                side.keyboard = false
                side.ask(aside, files.map { it.ref }, api, model.scope) { e ->
                    side.unsent = aside
                    side.report(e, model)
                }
            }
            return
        }
        editingProposal?.let {
            saveProposal(it, text, files)
            return
        }
        val targetKey = draftKey
        val drafts = model.drafts
        drafts.clear(targetKey)
        draft = ""
        attached = emptyList()
        val sentQuotes = quotes
        quotes = emptyList()
        spoken += 1
        io.hermesh.android.Haptic.SENT.play()
        // AUTO tries live steering on the machine and queues if the active provider cannot accept it.
        val queueByDefault = !online || (running && cur?.status != SessionStatus.SESSION_STATUS_WAITING_INPUT && !canLiveSteer)
        val r = DispatchMessageRequest.newBuilder()
            .setCommandId(UUID.randomUUID().toString()).setSessionId(sessionID).setText(text).setLocale(io.hermesh.android.AppLocale.current)
            .addAllAttachments(files.map { it.ref }).addAllQuotes(sentQuotes.map { it.messageQuote })
            .setIntent(explicitIntent ?: if (queueByDefault) DispatchIntent.DISPATCH_INTENT_QUEUE else DispatchIntent.DISPATCH_INTENT_AUTO)
            // The permission mode is the owner's: a collaborator's message runs with the session's (§3.3).
            .setRuntimeMode(if (model.sharedSession(sessionID) != null) RuntimeMode.RUNTIME_MODE_UNSPECIFIED else clamped)
            .setInteractionMode(if (plan) InteractionMode.INTERACTION_MODE_PLAN else InteractionMode.INTERACTION_MODE_CODE)
        if (selection.instanceId.isNotEmpty()) r.setModelSelection(selection)
        val before = lastSend
        lastSend = scope.launch {
            before?.join()
            try {
                val res = api.dispatchMessage(r.build())
                noteQueued(res.queuedOffline, if (res.hasRun()) res.run else null, if (res.hasSession()) res.session else null)
            } catch (e: CancellationException) {
                throw e
            } catch (e: Exception) {
                model.report(e)
                if (quotes.isEmpty()) quotes = sentQuotes
                val restored = drafts.restore(ComposerDraft(text, files.map { it.ref }), targetKey)
                if (loadedDraftKey == targetKey) {
                    draft = restored.text
                    val bySha = (files + attached).associate { it.id to it.picture }
                    attached = restored.attachments.map { Attached(it, bySha[it.blobSha256] ?: SessionAttachmentStore.pictures[it.blobSha256]) }
                }
            }
        }
    }

    /** A message that waits (its machine offline, or queued behind a turn): in the page at once. */
    private fun noteQueued(offline: Boolean, run: Run?, session: Session?) {
        if (!(offline || run?.status == RunStatus.RUN_STATUS_QUEUED)) return
        val next = (projection ?: SessionProjection.getDefaultInstance()).toBuilder()
        if (session != null) next.session = session
        if (run != null && next.runsList.none { it.runId == run.runId }) next.addRuns(run)
        projection = next.build()
        spoken += 1
    }

    /** The branch card's delivery actions: the agent gets the text as an ordinary message; the draft stays as it is. */
    fun askAgent(text: String) {
        val api = model.api ?: return
        val cur = currentSession
        if (isNew || cur?.status == SessionStatus.SESSION_STATUS_ARCHIVED) return
        val sid = sessionID
        spoken += 1
        io.hermesh.android.Haptic.SENT.play()
        val queueByDefault = !online || (running && cur?.status != SessionStatus.SESSION_STATUS_WAITING_INPUT && !canLiveSteer)
        val r = DispatchMessageRequest.newBuilder()
            .setCommandId(UUID.randomUUID().toString()).setSessionId(sid).setText(text).setLocale(io.hermesh.android.AppLocale.current)
            .setIntent(if (queueByDefault) DispatchIntent.DISPATCH_INTENT_QUEUE else DispatchIntent.DISPATCH_INTENT_AUTO)
            .setRuntimeMode(if (model.sharedSession(sid) != null) RuntimeMode.RUNTIME_MODE_UNSPECIFIED else clamped)
            .setInteractionMode(if (plan) InteractionMode.INTERACTION_MODE_PLAN else InteractionMode.INTERACTION_MODE_CODE)
        if (selection.instanceId.isNotEmpty()) r.setModelSelection(selection)
        val before = lastSend
        lastSend = scope.launch {
            before?.join()
            try {
                val res = api.dispatchMessage(r.build())
                if (sid == sessionID) noteQueued(res.queuedOffline, if (res.hasRun()) res.run else null, if (res.hasSession()) res.session else null)
            } catch (e: CancellationException) {
                throw e
            } catch (e: Exception) {
                model.report(e)
            }
        }
    }

    /** A turn's command output, sent to the agent as the next message. */
    fun sendOutputToChat(sid: String, command: String, exitCode: Int, output: String, stopped: Boolean) {
        val api = model.api ?: return
        if (sid.isEmpty() || currentSession?.status == SessionStatus.SESSION_STATUS_ARCHIVED) return
        val clean = io.hermesh.sessions.stripTerminalEscapes(output).trim()
        val capped = if (clean.length > 12_000) "${clean.take(6_000)}\n...[truncated]...\n${clean.takeLast(6_000)}" else clean
        val header = if (stopped) L("Command stopped manually; output so far:") else L("Command result (exit code %lld):", exitCode)
        val body = if (capped.isEmpty()) "$header\n```bash\n$command\n```\n${L("(no output)")}" else "$header\n```bash\n$command\n```\n```text\n$capped\n```"
        spoken += 1
        val r = DispatchMessageRequest.newBuilder().setCommandId(UUID.randomUUID().toString()).setSessionId(sid).setText(body)
            .setLocale(io.hermesh.android.AppLocale.current).setIntent(DispatchIntent.DISPATCH_INTENT_QUEUE).setRuntimeMode(clamped)
            .setInteractionMode(if (plan) InteractionMode.INTERACTION_MODE_PLAN else InteractionMode.INTERACTION_MODE_CODE)
        if (selection.instanceId.isNotEmpty()) r.setModelSelection(selection)
        val before = lastSend
        lastSend = scope.launch {
            before?.join()
            try {
                val res = api.dispatchMessage(r.build())
                if (sid == sessionID) noteQueued(res.queuedOffline, if (res.hasRun()) res.run else null, if (res.hasSession()) res.session else null)
            } catch (e: CancellationException) {
                throw e
            } catch (e: Exception) {
                model.report(e)
            }
        }
    }

    /** Goes on with the failed turn: again as it was, on another model, or on the branch the folder is on. */
    fun continueFailedTurn(next: ModelSelection? = null, stayOnBranch: String? = null) {
        val api = model.api ?: return
        if (isNew || retryingTurn) return
        if (next != null && recoveryProviders.none { it.instanceId == next.instanceId }) return
        val prev = selection
        if (next != null) selection = next
        val chosen = next ?: prev.takeIf { it.instanceId.isNotEmpty() }
        val failure = sessionFailure(currentSession)
        val fRun = failedRun
        val qRun = quotaRun
        val refRun = (qRun ?: fRun)?.runId ?: ""
        val tag = refRun.ifEmpty { "${currentSession?.progress?.lastEventSeq ?: 0}" }
        val sid = sessionID
        val r = DispatchMessageRequest.newBuilder().setSessionId(sid).setText(L("Continue the interrupted task.")).setLocale(io.hermesh.android.AppLocale.current)
        r.commandId = when {
            next != null && failure?.kind == FailureKind.FAILURE_KIND_QUOTA && qRun != null -> "continue-quota-${qRun.runId}"
            !stayOnBranch.isNullOrEmpty() -> "retry-branch-$tag-$stayOnBranch"
            else -> "retry-$tag-${chosen?.instanceId ?: ""}-${chosen?.model ?: ""}"
        }
        if (next == null && fRun != null && fRun.providerSessionId.isEmpty()) r.addAllAttachments(fRun.attachmentsList)
        r.intent = DispatchIntent.DISPATCH_INTENT_AUTO
        if (chosen != null && chosen.instanceId.isNotEmpty()) r.modelSelection = chosen
        r.runtimeMode = clamped
        r.interactionMode = if (plan) InteractionMode.INTERACTION_MODE_PLAN else InteractionMode.INTERACTION_MODE_CODE
        retryingTurn = true
        scope.launch {
            try {
                if (!stayOnBranch.isNullOrEmpty()) {
                    val u = api.updateSession(
                        UpdateSessionRequest.newBuilder().setCommandId("stay-branch-$tag-$stayOnBranch").setSessionId(sid).setWorkspaceBranch(stayOnBranch).build(),
                    )
                    if (u.hasSession()) model.conversations.updateSession(u.session)
                }
                val res = api.dispatchMessage(r.build())
                if (sessionID != sid) return@launch
                if (res.hasRun() && res.run.hasModelSelection()) selection = res.run.modelSelection else if (next != null) selection = next
                spoken += 1
            } catch (e: CancellationException) {
                throw e
            } catch (e: Exception) {
                if (sessionID == sid && next != null) selection = prev
                model.report(e)
            } finally {
                if (sessionID == sid) retryingTurn = false
            }
        }
    }

    fun stop() {
        scope.launch { runCatching { model.api?.interrupt(sessionID) } }
    }

    fun update(build: UpdateSessionRequest.Builder.() -> Unit) {
        val r = UpdateSessionRequest.newBuilder().setCommandId(UUID.randomUUID().toString()).setSessionId(sessionID).apply(build).build()
        scope.launch {
            try {
                val res = model.api?.updateSession(r)
                if (res != null && res.hasSession() && projection != null) projection = projection!!.toBuilder().setSession(res.session).build()
            } catch (e: CancellationException) {
                throw e
            } catch (e: Exception) {
                model.report(e)
            }
        }
    }

    suspend fun respondNow(req: RuntimeRequest, build: RespondRuntimeRequestRequest.Builder.() -> Unit) {
        val s = projection?.session
        if (s != null && s.sessionId == sessionID && s.pendingRequestId != req.requestId) {
            spoken += 1
            return
        }
        val r = RespondRuntimeRequestRequest.newBuilder().setCommandId(UUID.randomUUID().toString()).setSessionId(sessionID).setRequestId(req.requestId).apply(build).build()
        try {
            model.api?.respondRuntimeRequest(r)
            spoken += 1
        } catch (e: CancellationException) {
            throw e
        } catch (e: APIError) {
            if (e.code == "failed_precondition" && e.message.contains("already resolved", ignoreCase = true)) spoken += 1 else model.report(e)
        } catch (e: Exception) {
            model.report(e)
        }
    }

    fun manage(run: Run, op: QueueOperation) {
        val api = model.api ?: return
        if (run.runId in managingRuns || batchManagingQueue) return
        val r = ManageQueueRequest.newBuilder().setCommandId(UUID.randomUUID().toString()).setSessionId(sessionID).setRunId(run.runId).setOperation(op).build()
        managingRuns = managingRuns + run.runId
        scope.launch {
            try {
                val res = api.manageQueue(r)
                if (op == QueueOperation.QUEUE_OPERATION_PROMOTE_TO_STEER) spoken += 1
                reconcileQueueResponse(res)
            } catch (e: CancellationException) {
                throw e
            } catch (e: Exception) {
                model.report(e)
            } finally {
                managingRuns = managingRuns - run.runId
            }
        }
    }

    private fun queueRequest(run: Run? = null, op: QueueOperation): ManageQueueRequest.Builder =
        ManageQueueRequest.newBuilder().setCommandId(UUID.randomUUID().toString()).setSessionId(sessionID).setOperation(op).also { if (run != null) it.runId = run.runId }

    /** A queued message's words changed in place; true once the machine has them. */
    suspend fun editQueuedRun(run: Run, text: String): Boolean {
        val api = model.api ?: return false
        if (run.runId in managingRuns || batchManagingQueue) return false
        managingRuns = managingRuns + run.runId
        return try {
            reconcileQueueResponse(api.manageQueue(queueRequest(run, QueueOperation.QUEUE_OPERATION_EDIT).setText(text).addAllAttachments(run.attachmentsList).build()))
            true
        } catch (e: CancellationException) {
            throw e
        } catch (e: Exception) {
            model.report(e)
            false
        } finally {
            managingRuns = managingRuns - run.runId
        }
    }

    fun moveQueuedRunUp(run: Run, beforeRunID: String) {
        val api = model.api ?: return
        if (run.runId in managingRuns || batchManagingQueue) return
        managingRuns = managingRuns + run.runId
        scope.launch {
            try {
                reconcileQueueResponse(api.manageQueue(queueRequest(run, QueueOperation.QUEUE_OPERATION_REORDER).setBeforeRunId(beforeRunID).build()))
            } catch (e: CancellationException) {
                throw e
            } catch (e: Exception) {
                model.report(e)
            } finally {
                managingRuns = managingRuns - run.runId
            }
        }
    }

    /** A queued message taken back, with Undo to queue it again as it was. */
    fun withdrawQueuedRun(run: Run) {
        val api = model.api ?: return
        if (run.runId in managingRuns || batchManagingQueue) return
        val savedSel = if (run.hasModelSelection()) run.modelSelection else selection
        val savedMode = if (run.runtimeMode != RuntimeMode.RUNTIME_MODE_UNSPECIFIED) run.runtimeMode else clamped
        val savedInter = if (run.interactionMode != InteractionMode.INTERACTION_MODE_UNSPECIFIED) run.interactionMode
        else if (plan) InteractionMode.INTERACTION_MODE_PLAN else InteractionMode.INTERACTION_MODE_CODE
        val sid = sessionID
        managingRuns = managingRuns + run.runId
        scope.launch {
            try {
                reconcileQueueResponse(api.manageQueue(queueRequest(run, QueueOperation.QUEUE_OPERATION_CANCEL).build()))
                model.show(L("Withdrawn")) { requeueWithdrawn(sid, run.prompt, run.attachmentsList, savedSel, savedMode, savedInter) }
            } catch (e: CancellationException) {
                throw e
            } catch (e: Exception) {
                model.report(e)
            } finally {
                managingRuns = managingRuns - run.runId
            }
        }
    }

    private fun requeueWithdrawn(sid: String, text: String, attachments: List<AttachmentRef>, sel: ModelSelection, mode: RuntimeMode, inter: InteractionMode) {
        val api = model.api ?: return
        val r = DispatchMessageRequest.newBuilder().setCommandId(UUID.randomUUID().toString()).setSessionId(sid).setText(text)
            .setLocale(io.hermesh.android.AppLocale.current).addAllAttachments(attachments).setIntent(DispatchIntent.DISPATCH_INTENT_QUEUE)
            .setRuntimeMode(mode).setInteractionMode(inter)
        if (sel.instanceId.isNotEmpty()) r.setModelSelection(sel)
        scope.launch {
            try {
                val res = api.dispatchMessage(r.build())
                if (sid == sessionID) noteQueued(res.queuedOffline, if (res.hasRun()) res.run else null, if (res.hasSession()) res.session else null)
            } catch (e: CancellationException) {
                throw e
            } catch (e: Exception) {
                model.report(e)
            }
        }
    }

    /** Several queued messages as one: their words a line each, their attachments once each. */
    private fun combinedQueuePayload(runs: List<Run>): Pair<String, List<AttachmentRef>> {
        val text = runs.map { it.prompt.trim() }.filter { it.isNotEmpty() }.joinToString("\n")
        val seen = HashSet<String>()
        return text to runs.flatMap { it.attachmentsList }.filter { seen.add(it.blobSha256) }
    }

    private fun batch(work: suspend (io.hermesh.android.AppAPI) -> Unit) {
        val api = model.api ?: return
        if (batchManagingQueue || managingRuns.isNotEmpty()) return
        batchManagingQueue = true
        scope.launch {
            try {
                work(api)
            } catch (e: CancellationException) {
                throw e
            } catch (e: Exception) {
                model.report(e)
            } finally {
                batchManagingQueue = false
            }
        }
    }

    fun mergeQueuedRuns(runs: List<Run>) {
        if (runs.size < 2) return
        val (text, atts) = combinedQueuePayload(runs)
        batch { api ->
            var latest = api.manageQueue(queueRequest(runs[0], QueueOperation.QUEUE_OPERATION_EDIT).setText(text).addAllAttachments(atts).build())
            for (r in runs.drop(1)) {
                runCatching { api.manageQueue(queueRequest(r, QueueOperation.QUEUE_OPERATION_CANCEL).build()) }.getOrNull()?.let { latest = it }
            }
            reconcileQueueResponse(latest)
            model.show(L("Merged into one message"))
        }
    }

    /** Every queued message into the turn under way: the owner's as one, others' each as it is. */
    fun steerAllQueuedRuns(runs: List<Run>) {
        if (runs.isEmpty()) return
        val allOwner = runs.all { io.hermesh.sessions.queuedRunSender(projection, it) == null }
        val (text, atts) = combinedQueuePayload(runs)
        batch { api ->
            if (!allOwner) {
                var latest = ManageQueueResponse.getDefaultInstance()
                for (r in runs) latest = api.manageQueue(queueRequest(r, QueueOperation.QUEUE_OPERATION_PROMOTE_TO_STEER).build())
                spoken += 1
                reconcileQueueResponse(latest)
                return@batch
            }
            if (runs.size > 1) {
                api.manageQueue(queueRequest(runs[0], QueueOperation.QUEUE_OPERATION_EDIT).setText(text).addAllAttachments(atts).build())
                for (r in runs.drop(1)) runCatching { api.manageQueue(queueRequest(r, QueueOperation.QUEUE_OPERATION_CANCEL).build()) }
            }
            val res = api.manageQueue(queueRequest(runs[0], QueueOperation.QUEUE_OPERATION_PROMOTE_TO_STEER).build())
            spoken += 1
            reconcileQueueResponse(res)
        }
    }

    fun resumeHeldQueue() = batch { api ->
        val res = api.manageQueue(queueRequest(op = QueueOperation.QUEUE_OPERATION_RESUME_QUEUE).build())
        spoken += 1
        reconcileQueueResponse(res)
    }

    fun reconcileQueueResponse(res: ManageQueueResponse) {
        val cur = projection ?: return
        val prevSeq = cur.session.progress.lastEventSeq
        val resSeq = res.session.progress.lastEventSeq
        if (resSeq > 0 && prevSeq >= resSeq && !res.session.offlineQueued && !cur.session.offlineQueued) return
        val stillQueued = res.queuedRunsList.associateBy { it.runId }.toMutableMap()
        val shown = cur.itemsList.filter { it.kind == hermesh.session.v1.SessionOuterClass.TurnItemKind.TURN_ITEM_KIND_USER_MESSAGE }.map { it.runId }.toSet()
        val activeID = if (res.hasSession()) res.session.activeRunId else cur.session.activeRunId
        val b = cur.toBuilder()
        for (i in 0 until b.runsCount) {
            val rid = b.getRuns(i).runId
            val q = stillQueued.remove(rid)
            if (q != null) b.setRuns(i, q)
            else if (b.getRuns(i).status == RunStatus.RUN_STATUS_QUEUED && rid !in shown && rid != activeID) {
                b.setRuns(i, b.getRuns(i).toBuilder().setStatus(RunStatus.RUN_STATUS_CANCELLED))
            }
        }
        for (q in res.queuedRunsList) if (stillQueued.containsKey(q.runId)) b.addRuns(q)
        if (res.hasSession()) b.session = res.session
        projection = b.build()
    }

    /** The checkpoint a turn started from: the latest made before it. */
    fun checkpointBeforeTurn(turn: Int): Checkpoint? =
        activeProjection?.checkpointsList?.filter { it.runOrdinal <= maxOf(0, turn - 1) }?.maxByOrNull { it.runOrdinal }

    // Quoting (docs/message-select-reply.md)

    /** The rows' quoting, from the page's state: Reply and 标记 where the machine takes quotes, the words marked. */
    fun syncQuoting() {
        val items = activeProjection?.itemsList ?: emptyList()
        val can = !isNew && currentSession?.status != SessionStatus.SESSION_STATUS_ARCHIVED && machine?.status?.abilitiesList?.contains("session_quotes") == true
        val marks = HashMap<Long, MutableList<String>>()
        for (q in quotes) {
            if (!q.mark) continue
            items.firstOrNull { it.itemId == q.ref }?.let { marks.getOrPut(transcriptRowSeq(it.seq)) { mutableListOf() } += q.text }
        }
        if (quoting.name != agentLabel) quoting.name = agentLabel
        if (quoting.canQuote != can) quoting.canQuote = can
        quoting.canAskAside = can && hasSide
        quoting.aside = { q ->
            if (openSide()) {
                side.quotes = listOf(q)
                side.keyboard = true
            }
        }
        if (quoting.marks.toMap() != marks) {
            quoting.marks.clear()
            quoting.marks.putAll(marks)
        }
        quoting.itemID = { row -> transcriptItemSeq(row)?.let { seq -> items.firstOrNull { it.seq == seq }?.itemId } }
        quoting.reply = { q ->
            quotes = adding(q, quotes)
            focusAsked += 1
        }
        quoting.mark = { q -> marking = q }
        quoting.show = { q -> showQuoted(q) }
    }

    /** 标记's sheet done: the mark kept with what was written about it, or what was written changed. */
    fun keepMark(q: QuoteDraft, note: String) {
        val i = quotes.indexOfFirst { it.id == q.id }
        quotes = if (i >= 0) quotes.toMutableList().also { it[i] = it[i].copy(note = note, mark = true) } else adding(q.copy(note = note, mark = true), quotes)
    }

    /** The message a sent quote quotes, brought into view, its words washed a moment; one no longer here says so. */
    fun showQuoted(q: QuoteDraft) {
        if (q.side) {
            openSide()
            return
        }
        val rendered = SessionRenderCache.resolve(activeProjection, sessionID, running)
        val row = activeProjection?.itemsList?.firstOrNull { it.itemId == q.ref }?.let { transcriptRowSeq(it.seq) }
        if (row == null || rendered.steps.none { it.id == row }) {
            model.show(L("The message this replies to isn’t here anymore"))
            return
        }
        atEnd = false
        scrollTo = row
        scope.launch {
            delay(60)
            quoting.flash = SessionQuoteFlash(row, q.text)
            delay(1600)
            if (quoting.flash?.seq == row) quoting.flash = null
        }
    }

    // The side chat (docs/side-chat.md)

    val side: SideChatState get() = SideChatState.of(sessionID)
    private val sideReady get() = machine?.status?.abilitiesList?.contains("side_chat") == true

    /**
     * The owner's only, beside an agent that can answer in one: until the machine's agents are read, it is taken to be
     * one that can. A machine from before side chats says it needs an update.
     */
    val hasSide: Boolean
        get() {
            val s = currentSession ?: return false
            if (isNew || sharer != null || model.sharedSession(sessionID) != null || s.isHerConversation || s.offlineQueued) return false
            if (s.status == SessionStatus.SESSION_STATUS_ARCHIVED) return s.sideChat.turnCount > 0
            val agent = providerInstance(providers, s.modelSelection.instanceId.ifEmpty { s.agent })
            return !sideReady || agent == null || agent.capabilities.sideChat
        }

    fun openSide(): Boolean {
        if (!sideReady) {
            model.show(L("Hermesh on %@ needs an update before it can have side chats", model.machineName(effectiveMachineID)))
            return false
        }
        focused = false
        io.hermesh.android.hideKeyboard()
        syncSide()
        side.keyboard = currentSession?.sideChat?.turnCount == 0
        side.covering = true
        showingSide = true
        return true
    }

    val projectAgents: List<String> get() = findProject(effectiveMachineID, effectiveProjectID)?.agentsList ?: emptyList()

    /** What the side chat shows of this session: kept in step when it changes, not at each layout. */
    val sideShows: List<Any?>
        get() {
            val s = currentSession ?: return emptyList()
            return listOf(s.status, s.pendingRequestId, s.modelSelection, s.sideChat, providers, hasSide)
        }

    fun syncSide() {
        val s = currentSession ?: return
        if (!hasSide) showingSide = false
        val side = side
        side.beside(s)
        side.providers = providers
        side.projectAgents = projectAgents
        side.close = { showingSide = false }
        side.quoting.show = { q ->
            showingSide = false
            showQuoted(q)
        }
        // An answer goes back as a quote the owner adds to; a question of their own, as words to send.
        side.quoting.bring = { row, own, text ->
            showingSide = false
            if (own) {
                editDraft(if (draft.isEmpty()) text else "$draft\n$text")
            } else {
                quotes = adding(QuoteDraft(ref = side.quoting.itemID(row).orEmpty(), own = false, text = text, partial = false, side = true), quotes)
            }
            focusAsked += 1
        }
    }

    // Background tasks

    fun presentBackgroundTasks(focus: String = "") {
        focused = false
        backgroundFocus = focus
        if (model.wide != null) model.sessionFiles.model(sessionID, model.api).panelOpen = false
        showingBackgroundTasks = true
    }

    /** Stops one background task, or (no id) every one; the projection takes what stopped at once. */
    fun stopBackgroundTask(taskID: String = "") {
        scope.launch {
            try {
                val res = model.api?.stopBackgroundTask(sessionID, taskID) ?: return@launch
                val cur = activeProjection ?: return@launch
                val stoppedByID = res.stoppedTasksList.associateBy { it.taskId }.toMutableMap()
                val stoppedItems = res.stoppedTasksList.map { it.itemId }.filter { it.isNotEmpty() }.toSet()
                val b = cur.toBuilder()
                for (i in 0 until b.backgroundTasksCount) stoppedByID.remove(b.getBackgroundTasks(i).taskId)?.let { b.setBackgroundTasks(i, it) }
                for (bt in res.stoppedTasksList) if (stoppedByID.containsKey(bt.taskId)) b.addBackgroundTasks(bt)
                if (stoppedItems.isNotEmpty()) {
                    for (i in 0 until b.itemsCount) {
                        val it = b.getItems(i)
                        if (it.itemId in stoppedItems && it.status == "running") b.setItems(i, it.toBuilder().setStreaming(false).setStatus("interrupted"))
                    }
                }
                if (res.hasSession()) b.session = res.session
                val next = b.build()
                projection = next
                model.conversations.keep(sessionID, next)
            } catch (e: CancellationException) {
                throw e
            } catch (e: Exception) {
                model.report(e)
            }
        }
    }

    fun closeBackgroundTasks() {
        showingBackgroundTasks = false
        backgroundFocus = ""
    }
}

/** A new session being started, before its machine has answered. */
data class Starting(
    val request: hermesh.session.v1.SessionOuterClass.StartSessionRequest,
    val files: List<Attached>,
    val at: java.time.Instant = java.time.Instant.now(),
    val refused: String? = null,
)

data class SessionBranches(val current: String, val default: String, val all: List<String>, val inWorktrees: List<String>)
