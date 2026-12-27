package io.hermesh.android

import android.content.Context
import android.net.ConnectivityManager
import android.net.LinkProperties
import android.net.Network
import android.net.NetworkCapabilities
import android.util.Log
import androidx.compose.runtime.MutableState
import androidx.compose.runtime.mutableStateOf
import androidx.lifecycle.Lifecycle
import androidx.lifecycle.ProcessLifecycleOwner
import hermesh.identity.v1.Identity
import hermesh.local.v1.Local
import hermesh.machine.v1.Machine
import hermesh.machine.v1.Machine.ListWorkspacesResponse
import hermesh.machine.v1.Machine.StorageCleanupPhase
import hermesh.machine.v1.Machine.StorageCleanupStatus
import hermesh.machine.v1.Machine.Workspace
import hermesh.session.v1.SessionOuterClass.Answer
import hermesh.session.v1.SessionOuterClass.ArchiveCheck
import hermesh.session.v1.SessionOuterClass.ModelSelection
import hermesh.session.v1.SessionOuterClass.SessionStatus
import hermesh.session.v1.SessionOuterClass.StartSessionRequest
import io.hermesh.android.her.HerPlace
import io.hermesh.android.links.byteText
import io.hermesh.android.links.storageCleanupIsActive
import io.hermesh.android.screen.ScreenSession
import io.hermesh.android.session.SessionFilesCache
import io.hermesh.android.ui.AgentLogo
import io.hermesh.her.herEnvironments
import io.hermesh.her.herPick
import io.hermesh.kit.APIError
import io.hermesh.kit.L
import io.hermesh.kit.NoticeBadges
import io.hermesh.kit.SigningPreview
import io.hermesh.sessions.ComposerDraftStore
import io.hermesh.sessions.GitRefreshScheduler
import io.hermesh.sessions.GitRefreshSnapshot
import io.hermesh.sessions.HER_AGENT
import io.hermesh.sessions.HerProviderInstallKind
import io.hermesh.sessions.HerProviderInstallPhase
import io.hermesh.sessions.MigrationBlockReason
import io.hermesh.sessions.MigrationPreflight
import io.hermesh.sessions.RangeWork
import io.hermesh.sessions.SCRATCH_PROJECT
import io.hermesh.sessions.Session
import io.hermesh.sessions.SessionBucket
import io.hermesh.sessions.SessionChoiceStore
import io.hermesh.sessions.SessionCursor
import io.hermesh.sessions.SessionListLayout
import io.hermesh.sessions.SessionReadState
import io.hermesh.sessions.SessionSection
import io.hermesh.sessions.WideLayout
import io.hermesh.sessions.WorkPeriod
import io.hermesh.sessions.agentShortTitle
import io.hermesh.sessions.agentTitle
import io.hermesh.sessions.canAskHerToInstall
import io.hermesh.sessions.childrenOf
import io.hermesh.sessions.cursorAt
import io.hermesh.sessions.dateOf
import io.hermesh.sessions.displayTitle
import io.hermesh.sessions.effectiveBranch
import io.hermesh.sessions.evaluateMigrationTarget
import io.hermesh.sessions.finishedTurns
import io.hermesh.sessions.herProviderInstallPhase
import io.hermesh.sessions.herProviderInstallPrompt
import io.hermesh.sessions.holdingState
import io.hermesh.sessions.isActive
import io.hermesh.sessions.isHerConversation
import io.hermesh.sessions.isTreeArchivable
import io.hermesh.sessions.linkedHerInstallKey
import io.hermesh.sessions.listText
import io.hermesh.sessions.mergeSessions
import io.hermesh.sessions.pendingQuestion
import io.hermesh.sessions.reconcileSessionReadState
import io.hermesh.sessions.relistedCursor
import io.hermesh.sessions.reorderIds
import io.hermesh.sessions.resetSessions
import io.hermesh.sessions.searchExcerpt
import io.hermesh.sessions.unreadCompletedSessionIds
import io.hermesh.sessions.updatedDate
import io.hermesh.sessions.withKnownState
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.Job
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.async
import kotlinx.coroutines.awaitAll
import kotlinx.coroutines.coroutineScope
import kotlinx.coroutines.delay
import kotlinx.coroutines.isActive
import kotlinx.coroutines.launch
import kotlinx.coroutines.suspendCancellableCoroutine
import kotlinx.coroutines.withContext
import kotlinx.serialization.json.Json
import java.io.File
import java.net.URI
import java.time.Duration
import java.time.Instant
import java.util.UUID
import kotlin.coroutines.resume
import kotlin.properties.ReadWriteProperty
import kotlin.reflect.KProperty

private const val TAG = "hermesh.connectivity"

/** The owner key (its id) this phone was last told it lost. */
private const val KEY_LOST_TOLD = "keyLostTold"

/** A Compose state with Swift's didSet: `changed(old, new)` runs after each assignment. */
private class Observed<T>(initial: T, private val changed: (T, T) -> Unit) : ReadWriteProperty<Any?, T> {
    val state: MutableState<T> = mutableStateOf(initial)
    override fun getValue(thisRef: Any?, property: KProperty<*>): T = state.value
    override fun setValue(thisRef: Any?, property: KProperty<*>, value: T) {
        val old = state.value
        state.value = value
        changed(old, value)
    }
}

private fun <T> observed(initial: T, changed: (T, T) -> Unit = { _, _ -> }) = Observed(initial, changed)

/** What a new session used last, and what each machine had when last read, kept on this phone. */
val SessionChoices: SessionChoiceStore by lazy { SessionChoiceStore(AppPrefs) }

/**
 * Everything the app shows, kept current while it is in front: the owner's world as the in-process hermeshd pushes it
 * (Watch), nothing polled; older sessions are paged. What it last showed is kept on the phone, so that a launch shows
 * it at once while the Watch brings it up to date. A port of AppModel.swift (and its SessionMigration.swift
 * extension); its fields are Compose state, so the pages that read them draw again when they change.
 */
class AppModel(demo: DemoService? = null) {
    sealed class Phase {
        data object Starting : Phase()
        data class Failed(val message: String) : Phase()
        data object Onboarding : Phase()
        data object Ready : Phase()
    }

    data class PendingMachineUpdate(
        val fromVersion: String,
        val phase: String,
        val startedAt: Instant,
        val settledAt: Instant? = null,
        val ignoredFailedReqID: String = "",
    )

    private data class PendingArchiveState(val archived: Boolean, val at: Instant)

    /** The main thread: every field here is read and written on it. */
    val scope = CoroutineScope(SupervisorJob() + Dispatchers.Main.immediate)

    val isDemo = demo != null
    private val json = Json { ignoreUnknownKeys = true; encodeDefaults = true }

    var phase by observed<Phase>(Phase.Starting)
    var status by observed(Local.GetStatusResponse.getDefaultInstance())
    val signer = Signer(scope)
    var newSessionSeq by observed(0L)

    private var sessionsCacheRev = 0L
    private var sessionsBuiltRev = Long.MIN_VALUE
    private var cachedSessionsList: List<Session> = emptyList()
    private var cachedSessionByID: Map<String, Session> = emptyMap()
    private var cachedHerChildren: Map<String, List<Session>> = emptyMap()
    private val searchTextCache = HashMap<String, Pair<String, String>>()

    private fun rebuildSessionsCacheIfNeeded() {
        if (sessionsBuiltRev == sessionsCacheRev) return
        val base = withKnownState(heldSessions, unreachable.map { it.machineId }.toSet())
        val pending = pendingArchived
        val list = if (pending.isEmpty()) base else base.map { s ->
            val p = pending[s.sessionId]
            if (p == null || (s.status == SessionStatus.SESSION_STATUS_ARCHIVED) == p.archived) s
            else s.toBuilder()
                .setStatus(if (p.archived) SessionStatus.SESSION_STATUS_ARCHIVED else SessionStatus.SESSION_STATUS_IDLE)
                .setUpdatedAt(com.google.protobuf.Timestamp.newBuilder().setSeconds(p.at.epochSecond).setNanos(p.at.nano))
                .build()
        }
        cachedSessionsList = list
        cachedSessionByID = list.associateBy { it.sessionId }
        cachedHerChildren = childrenOf(list, nest = true)
        sessionsBuiltRev = sessionsCacheRev
    }

    /** As screens show them, wherever they started: those of a machine that cannot be read now with their state unknown (withKnownState). */
    val sessions: List<Session>
        get() {
            // Read for Compose: a page reading sessions draws again when any of these change.
            heldSessionsState.state.value
            unreachableState.state.value
            pendingArchivedState.state.value
            rebuildSessionsCacheIfNeeded()
            return cachedSessionsList
        }

    val sessionsRevision: Long
        get() {
            sessions
            return sessionsBuiltRev
        }

    /** As hermeshd last told of them. */
    private val heldSessionsState = observed(emptyList<Session>()) { _, _ -> sessionsCacheRev++ }
    private var heldSessions by heldSessionsState

    /** Optimistic archive/unarchive overrides while the RPC is in flight. */
    private val pendingArchivedState = observed(emptyMap<String, PendingArchiveState>()) { _, _ ->
        sessionsCacheRev++
        reconcileReadState()
    }
    private var pendingArchived by pendingArchivedState

    /** Local read watermark for freshly completed sessions, persisted per device. */
    private var readState: SessionReadState? = null

    /** The turns this run told each session's machine the owner saw. */
    private val seenTold = HashMap<String, Int>()

    /** Sessions that cleanly completed a turn since the owner last viewed them. */
    var unreadSessionIDs by observed(emptySet<String>())
        private set
    private val archiveOps = HashMap<String, Long>()
    private var archiveChain: Job? = null
    private val awaitingCleanupTitles = HashMap<String, String>()

    /** Set by Add a Project once it added one; the new-session page takes it. */
    var addedProject by observed<AddedProject?>(null)

    /** Last-seen workspace storage snapshot per machine for instant Storage rendering. */
    var workspaceSnapshots by observed(emptyMap<String, ListWorkspacesResponse>())

    /** Active Remote Desktop session opened from any session, Her or environment page. */
    var activeScreen by observed<ScreenSession?>(null)
    var loadingOlder by observed(false)
    var noOlder by observed(false)
    private val unreachableState = observed(emptyList<Local.Unreachable>()) { _, _ -> sessionsCacheRev++ }
    var unreachable by unreachableState

    /**
     * A machine's free disk space moves every second or so while anything runs on it: an update that only moves it a
     * little keeps the machine as it was, so that every page reading the machines does not compose and draw again
     * (docs/android-performance.md). Shown to a tenth of a gigabyte, and checked before a move with room to spare.
     */
    private fun keepUnmoved(before: List<Local.Machine>, after: List<Local.Machine>): List<Local.Machine> {
        val old = before.associateBy { it.machineId }
        return after.map { m ->
            val o = old[m.machineId] ?: return@map m
            val a = o.status.diskFreeBytes
            val b = m.status.diskFreeBytes
            if (a == b || kotlin.math.abs(a - b) >= maxOf(64L shl 20, a / 100)) return@map m
            val same = m.toBuilder().setStatus(m.status.toBuilder().setDiskFreeBytes(a)).build() == o
            if (same) o else m
        }
    }

    var machines by observed(emptyList<Local.Machine>()) { _, now ->
        searchTextCache.clear()
        if (herLater && now.any { it.her.enabled }) herLater = false // she runs now: the choice is over
    }

    /** Read the last maintenance report while a machine is unreachable. */
    fun providerMachine(machine: Local.Machine): Local.Machine {
        if (machine.hasStatus()) return machine
        val last = knownMachineStatus[machine.machineId] ?: return machine
        return machine.toBuilder().setStatus(last).setOnline(false).build()
    }

    var clients by observed(emptyList<Local.Client>()) { _, _ -> searchTextCache.clear() }
    var devices by observed(emptyList<Local.Device>())
    var projects by observed(emptyList<Local.Project>())
    /** Who this owner shares sessions with, and who shares with it (docs/collaboration.md; Sharing.kt). */
    var sharing by observed(Local.Sharing.getDefaultInstance())

    /** The sessions this owner shares as web pages (Published.kt). */
    var published by observed(Local.PublishedSessions.getDefaultInstance())
    /** The shared session this owner is leaving (DropShare): its page goes without saying it was stopped. */
    var droppingShare by observed("")
    var pairings by observed(emptyList<Local.PairingDetails>())

    /** Today's work counted, for the team panel's head. */
    var work by observed(emptyMap<WorkPeriod, RangeWork>())

    /** Which of the overview's views shows, and the answers its numbers asked for. */
    val stats = StatsModel(isDemo)
    var now by observed(Instant.now())

    /** There is a world to show: kept from before, or watched. */
    var hasWorld by observed(false)

    /** The Watch's first message came since the app came to the front. */
    var watched by observed(false)

    /** Since when the relay has not been reached, while it is not. */
    var relayDownSince by observed<Instant?>(null)

    /** The phone's network ("wifi", "cell", "wired", "offline", or ""). */
    var networkKind by observed("")

    /** The last conversations opened. */
    val conversations = Conversations(persistent = demo == null)

    /** Unsent composer drafts per session and for New Session. */
    val drafts = ComposerDraftStore(persistent = demo == null, prefs = AppPrefs)

    /** Resolved file tags of recent sessions, so reopening one needs no second wait. */
    val sessionFiles = SessionFilesCache()

    /** Sessions opened right after Send on what it knew (SessionPage): their page reads them whole once. */
    val seededSessions = HashSet<String>()

    /** The Her entry: the environment shown, and each one's chat. */
    val her = HerPlace(persistent = demo == null)
    var demoAppearance by observed(if (LaunchArgs.has("-DemoDarkAppearance")) "dark" else "system")

    /** Why what shows is not current, while it is not (the sync line). */
    val sync: Sync?
        get() {
            if (phase != Phase.Ready) return null
            if (!watched) return Sync.Connecting
            if (!status.relayConnected) {
                val d = relayDownSince
                if (d != null && Duration.between(d, now).seconds > 10) return Sync.Offline
                return Sync.Connecting
            }
            val reading = machines.filter { it.syncing }
            if (reading.size == 1) return Sync.Machine(reading[0].machineName)
            if (reading.size > 1) return Sync.Machines(reading.size)
            return null
        }

    /** The sync line's: as sync, but nothing for a wait under 400 ms, and once shown for at least 500 ms, so that a short wait never flashes. */
    var shownSync by observed<Sync?>(null)
    private var syncShownAt = Instant.EPOCH

    /** Follows sync into shownSync (run again at each change of it). */
    suspend fun showSync(sync: Sync?) {
        if (sync != null) {
            if (shownSync == null) {
                delay(400)
                syncShownAt = Instant.now()
            }
            if (shownSync == null) traceSync(true)
            shownSync = sync
        } else if (shownSync != null) {
            val left = 500 - Duration.between(syncShownAt, Instant.now()).toMillis()
            if (left > 0) delay(left)
            shownSync = null
            traceSync(false)
        }
    }

    /** Debug builds: when the sync line comes and goes, for TestAndroid to time against the device's clock. */
    private fun traceSync(shown: Boolean) {
        if (BuildConfig.DEBUG) android.util.Log.i("HermeshSync", if (shown) "shown" else "current")
    }

    // Navigation

    /** Her's page first (docs/her-team.md §4.1); Work once the owner put her first run off. */
    var root by observed<Root>(Root.Overview) { old, new -> if (old != new) reconcileReadState() }
    private var startSettled = false

    /** "Not Now" on Her's first run: Work is the first page until a machine runs her. Kept on this phone. */
    var herLater by observed(if (demo == null) saved<Boolean>("herLater") ?: false else false) { _, v -> save(v, "herLater") }
    var path by observed(emptyList<Route>()) { old, new ->
        if (old != new) {
            hideKeyboard()
            reconcileReadState()
        }
    }

    /** The root page scrolled far enough that its title is small. */
    var rootTitleSmall by observed(false)
    private var drawerGitRefreshTask: Job? = null
    var drawerOpen: Boolean by observed(false) { old, new ->
        if (new && !old) {
            hideKeyboard()
            drawerGitRefreshTask?.cancel()
            drawerGitRefreshTask = scope.launch {
                delay(350)
                if (drawerOpen) refreshGitStatus()
            }
        } else if (!new) {
            drawerGitRefreshTask?.cancel()
            drawerGitRefreshTask = null
            if (old) reconcileReadState()
        }
    }

    /** How a wide screen is shared: the menu stands beside the page, expanded or as its rail. Null on any other screen. */
    var wide by observed<WideLayout?>(null)

    /** The menu stands beside the page, or its rail does: no menu button then. */
    val menuBeside: Boolean get() = wide != null

    /** The owner shrank the menu that stands beside the page to its rail, and how wide they dragged it; kept on this phone. */
    var menuRail by observed(if (demo == null) saved<Boolean>("menuRail") ?: false else false) { old, new ->
        if (old != new) hideKeyboard()
        save(new, "menuRail")
    }
    var menuWidth by observed(if (demo == null) saved<Double>("menuWidth") ?: 322.0 else 322.0) { _, v -> save(v, "menuWidth") }

    /** The expanded menu in view beside the page. */
    val menuInView: Boolean get() = wide?.let { !it.rail } ?: false

    /** Whether the sessions hub is the page in view (its root, or pushed from the overview's See All). */
    val hubInView: Boolean get() = (root == Root.Sessions && path.isEmpty()) || path.lastOrNull() == Route.Sessions

    /** The session the menu opened, while its page is in front: its row is the current one. */
    val chosenSession: String?
        get() = if (path.isEmpty()) (root as? Root.Session)?.id else null

    /** The session currently visible to the owner, whether opened from the menu or pushed onto the stack. */
    val visibleSessionID: String?
        get() {
            (path.lastOrNull() as? Route.Session)?.let { return it.id }
            if (path.isEmpty()) (root as? Root.Session)?.let { return it.id }
            return null
        }

    var accountPath by observed(emptyList<Route>())
    var accountPresented by observed(false) { old, new ->
        if (new && !old) hideKeyboard()
        if (!new) accountPath = emptyList()
        if (!new && old) reconcileReadState()
    }
    var sheet by observed<SheetKind?>(null) { old, new ->
        if (new != null && new != old) hideKeyboard()
        if (new == null && old != null) reconcileReadState()
    }

    /** How the session list is laid out, whether it shows archived sessions, and its collapsed sections ("grouping:key"); kept on this phone. */
    var listView by observed(if (demo == null) saved<SessionListLayout>("listView") ?: SessionListLayout() else SessionListLayout()) { _, v -> save(v, "listView") }
    var showArchived by observed(if (demo == null) saved<Boolean>("showArchived") ?: false else false) { _, v -> save(v, "showArchived") }
    var collapsed by observed(if (demo == null) saved<Set<String>>("collapsed") ?: emptySet() else emptySet()) { _, v -> save(v, "collapsed") }
    var collapsedTrees by observed(if (demo == null) saved<Set<String>>("collapsedTrees") ?: emptySet() else emptySet()) { _, v -> save(v, "collapsedTrees") }
    var pinnedOrder by observed(if (demo == null) saved<List<String>>("pinnedOrder") ?: emptyList() else emptyList()) { _, v -> save(v, "pinnedOrder") }
    var activeOrder by observed(if (demo == null) saved<List<String>>("activeOrder") ?: emptyList() else emptyList()) { _, v -> save(v, "activeOrder") }
    var sectionOrder by observed(if (demo == null) saved<Map<String, List<String>>>("sectionOrder") ?: emptyMap() else emptyMap()) { _, v -> save(v, "sectionOrder") }
    var draggingSessionID: String? = null
    var sessionDropHighlight by observed<SessionDropHighlight?>(null)
    var migrations by observed(emptyMap<String, SessionMigrationJob>())
    private val migrationTasks = HashMap<String, Job>()
    private val migrationClearTasks = HashMap<String, Job>()
    var toast by observed<Toast?>(null)
    var problem by observed<String?>(null)

    /** Pairing requests the owner put off ("Deny"): hidden until they expire. */
    var dismissedPairings by observed(emptySet<String>()) { old, new ->
        val added = new - old
        if (added.isNotEmpty()) {
            for (code in added) lookedUpPairings.remove(code)
            pairings = pairings.filter { it.code !in added }
            for (code in added) resolveBadgeItem("pairing:$code")
        }
    }

    /** A hermesh:// link the app was opened with, for onboarding. */
    var onboardingLink by observed<URI?>(null)

    /** A hermesh://share invite link opened before the app entered Ready. */
    var pendingShareInvite by observed<URI?>(null)

    /** The first run's sample workspace shows: it keeps the app's own look, not the first run's ink. */
    var inDemo by observed(false)

    /** Just set up or joined: the first page after the first run is met once (Her's arrival). */
    var arrived by observed(false)

    var api: AppAPI? = null
        private set
    private var cursor: SessionCursor? = null
    private var watchTask: Job? = null
    private var clockTask: Job? = null
    private var toastTask: Job? = null
    private var workTask: Job? = null
    private var workVersion = 0L
    private var herKeptVersion = 0L

    /** The core and the streams are paused: the app went to the background (docs/android-plan.md §5.3). */
    var isBackgroundPaused by observed(false)
    private var saveTask: Job? = null
    private var active = false
    private var networkCallback: ConnectivityManager.NetworkCallback? = null
    private var networkSeen: String? = null
    private var networkPending = false
    private var foregroundAt: Instant? = null
    private var loggedFirstReset = false
    private val knownMachineStatus = HashMap<String, hermesh.machine.v1.Machine.MachineStatus>()
    private var gitScheduler: GitRefreshScheduler? = null
    private var visibleSessionIDs: Set<String> = emptySet()
    private var hadVisibleSnapshot = false
    private var syncedBadgeItems: Set<String>? = null
    private val lookedUpPairings = HashMap<String, Local.PairingDetails>()

    var pendingMachineUpdates by observed(emptyMap<String, PendingMachineUpdate>())
    private val notifiedUpdateFailures = HashSet<String>()

    var herProviderInstalls by observed(
        AppPrefs.string(HER_PROVIDER_INSTALLS_KEY)?.let { runCatching { json.decodeFromString<Map<String, String>>(it) }.getOrNull() } ?: emptyMap(),
    )
    private val justStartedHerInstalls = HashMap<String, String>()

    /** Changes after each page asked for: the list's last row asks again while it still shows, or after a page failed. */
    var olderKey by observed(0)

    /** This phone erases everything: it goes to its first run itself (finishErase), not as one erased from another device. */
    private var erasing = false

    /** Going to the first run, once. */
    private var leaving = false

    /** The owner the world kept on the phone belongs to. */
    private var keptOwner = ""

    init {
        if (demo != null) {
            active = true
            api = AppAPI(demo)
            root = Root.Her
        } else {
            readState = saved("readState")
            root = if (herLater) Root.Overview else Root.Her
        }
    }

    private fun reconcileReadState(deletedIDs: List<String> = emptyList(), explicitViewedID: String? = null) {
        if (!hasWorld) return
        val viewed = explicitViewedID ?: if (!drawerOpen || menuBeside) visibleSessionID else null
        val result = reconcileSessionReadState(
            readState,
            sessions,
            now = Instant.now(),
            viewedSessionId = viewed,
            foreground = explicitViewedID != null || active,
            deletedIds = deletedIDs,
        )
        if (result.changed) {
            readState = result.state
            save(result.state, "readState")
        }
        val nextUnread = unreadCompletedSessionIds(sessions, readState)
        if (nextUnread != unreadSessionIDs) unreadSessionIDs = nextUnread
        reportSeen(viewed)
    }

    /**
     * Tells the session's machine that the owner has seen how its turn ended, for their other devices
     * (docs/notifications.md §4.1): only what really was on screen, unlike the local read watermark.
     */
    private fun reportSeen(viewed: String?) {
        if (isDemo || !active || sheet != null || accountPresented) return
        val api = api ?: return
        val s = viewed?.let(::session) ?: return
        if (sharedSession(s.sessionId) != null) return
        val turns = s.finishedTurns
        val told = seenTold[s.sessionId]?.takeIf { it <= turns } ?: 0 // past the turns there are: rewound
        if (turns <= maxOf(s.seenTurns, told)) return
        seenTold[s.sessionId] = turns
        scope.launch {
            coreReady()
            runCatching { api.markSeen(s.sessionId, turns) }
        }
    }

    private inline fun <reified T> save(v: T, key: String) {
        if (isDemo) return
        AppPrefs.set("sessions.$key", json.encodeToString(v))
    }

    private inline fun <reified T> saved(key: String): T? =
        AppPrefs.string("sessions.$key")?.let { runCatching { json.decodeFromString<T>(it) }.getOrNull() }

    // Lifecycle

    suspend fun start() {
        if (isDemo) {
            refreshStatus()
            phase = Phase.Ready
            begin()
            return
        }
        if (api == null) {
            val live = try {
                withContext(Dispatchers.IO) { Core.start(HermeshApp.instance) }
            } catch (e: Throwable) {
                phase = Phase.Failed((e as? APIError)?.message ?: e.message ?: e.toString())
                return
            }
            api = AppAPI(live)
            signer.start(live)
            val kept = restoreWorld()
            if (kept != null) phase = Phase.Ready // shown at once; the status, which the core has at hand, confirms it
            watchNetwork()
        }
        // The core answers from memory, never waiting on the network: an error means it is not answering at all, not
        // that this phone belongs to no one.
        var answered = false
        for (attempt in 0 until 5) {
            val s = runCatching { api?.status() }.getOrNull()
            if (s != null) {
                status = s
                answered = true
                break
            }
            delay(200L * (attempt + 1))
        }
        if (!answered) {
            if (phase != Phase.Ready) phase = Phase.Failed(L("The Hermesh core isn’t answering. Quit the app and open it again."))
            return
        }
        if (!status.initialized || status.signedOut || (hasWorld && keptOwner != status.ownerId)) {
            forgetWorld(keepOwnerPrefs = status.initialized && status.signedOut && (!hasWorld || keptOwner == status.ownerId))
        }
        phase = if (status.initialized && !status.signedOut) Phase.Ready else Phase.Onboarding
        if (active && phase == Phase.Ready) begin()
        if (phase == Phase.Ready) {
            consumePendingLinksOnReady()
        }
    }

    /** The app came to the front: keep everything current. */
    fun foreground() {
        active = true
        reconcileReadState()
        val fgAt = Instant.now()
        foregroundAt = fgAt
        loggedFirstReset = false
        if (isDemo) {
            isBackgroundPaused = false
            begin()
            her.resume()
            sweepGitStatus(resetCooldown = true)
            return
        }
        // Back from a pause, a new Watch begins: what shows is not current until its first message.
        if (watchTask == null) {
            watched = false
            relayDownSince = null
        }
        // If the network switched while paused, tell the core before it resumes so stale sockets of the old network
        // are dropped upfront.
        if (phase == Phase.Ready && networkPending) {
            networkPending = false
            Core.networkChanged()
        }
        Core.resume {
            scope.launch {
                Log.i(TAG, "app.foreground core_ready_ms=${Duration.between(fgAt, Instant.now()).toMillis()}")
                if (!active) return@launch
                isBackgroundPaused = false
                if (phase != Phase.Ready) return@launch
                flushNetworkChange()
                begin()
                her.resume()
                // Queues a foreground sweep; flushed once watch() delivers its first reset.
                sweepGitStatus(resetCooldown = true)
                askForNotifications()
            }
        }
    }

    /**
     * The app went to the background: keep the world, then pause the streams and the core at once. Android gives a
     * process in the background no grace to finish what it holds open (docs/android-plan.md §5.3).
     */
    fun background() {
        active = false
        if (!isDemo && phase == Phase.Ready) {
            syncBadge(force = true)
            saveWorld(now = true)
        }
        isBackgroundPaused = true
        watchTask?.cancel()
        clockTask?.cancel()
        workTask?.cancel()
        watchTask = null
        clockTask = null
        workTask = null
        her.pause()
        if (!isDemo) Core.pause()
    }

    /** Forces an immediate network and Her reconnect (used by the diagnostics sheet). */
    fun reconnectNow() {
        if (!isDemo) Core.networkChanged()
        her.reconnectNow()
    }

    /**
     * Wi-Fi to cellular and back: the connections made on the old network may be dead without anything noticing, so
     * the core connects again. Any other change is the core's to judge, by the device's addresses (one Wi-Fi to
     * another keeps the transport). Only networks the system validated count (docs/android-plan.md §5.2).
     */
    private fun watchNetwork() {
        val cm = HermeshApp.instance.getSystemService(Context.CONNECTIVITY_SERVICE) as ConnectivityManager
        val cb = object : ConnectivityManager.NetworkCallback() {
            override fun onCapabilitiesChanged(network: Network, caps: NetworkCapabilities) {
                val seen = if (caps.hasCapability(NetworkCapabilities.NET_CAPABILITY_VALIDATED)) networkSignature(caps) else null
                scope.launch { networkChanged(seen) }
            }

            override fun onLinkPropertiesChanged(network: Network, lp: LinkProperties) {
                scope.launch { networkSeen?.let { networkChanged(it) } }
            }

            override fun onLost(network: Network) {
                scope.launch { networkChanged(null) }
            }
        }
        cm.registerDefaultNetworkCallback(cb)
        networkCallback = cb
    }

    private fun networkSignature(caps: NetworkCapabilities): String {
        val kinds = listOf(
            NetworkCapabilities.TRANSPORT_WIFI to "wifi",
            NetworkCapabilities.TRANSPORT_CELLULAR to "cell",
            NetworkCapabilities.TRANSPORT_ETHERNET to "wired",
        ).filter { caps.hasTransport(it.first) }.map { it.second }
        return kinds.ifEmpty { listOf("other") }.joinToString("+")
    }

    private fun networkChanged(seen: String?) {
        networkKind = seen ?: "offline"
        if (!isDemo) {
            val parts = seen?.split("+") ?: emptyList()
            Core.setCellularOnly("cell" in parts && "wifi" !in parts && "wired" !in parts)
        }
        if (seen == null) {
            if (networkSeen != null) networkPending = true
            return
        }
        val before = networkSeen
        if (before == null) {
            networkSeen = seen
            return
        }
        val changed = before != seen || networkPending
        networkSeen = seen
        if (!active || phase != Phase.Ready) {
            if (changed) networkPending = true
            return
        }
        networkPending = false
        if (changed) {
            Core.networkChanged()
            her.wakeRetries()
        } else {
            Core.pathChanged()
        }
    }

    private fun flushNetworkChange() {
        if (isDemo || !active || phase != Phase.Ready || !networkPending) return
        networkPending = false
        Core.networkChanged()
    }

    // What is kept on the phone

    private val worldFile: File get() = File(Core.dataDirectory(HermeshApp.instance), "world.pb")

    /** The world as the app last showed it, from the phone, as a Watch's first message. */
    private fun restoreWorld(): Local.WatchResponse? {
        val kept = runCatching { Local.WatchResponse.parseFrom(worldFile.readBytes()) }.getOrNull() ?: return null
        // One kept before this phone belonged to an owner is not shown: the first run follows, with nothing before it.
        if (!kept.status.initialized) return null
        val nowAt = Instant.now()
        val live = kept.pairingsList.filter { !it.hasExpiresAt() || (dateOf(it.expiresAt) ?: nowAt) >= nowAt }
        val w = kept.toBuilder()
            .clearPairings().addAllPairings(live)
            .setStatus(kept.status.toBuilder().setRelayConnected(false))
            .build()
        apply(w)
        saveTask?.cancel() // nothing new to keep
        watched = false
        keptOwner = w.status.ownerId
        if (root == Root.Her) {
            herPick(herEnvironments(machines), her.machine)?.let { m ->
                val chat = her.chat(m.machineId, model = this)
                scope.launch { chat.loadKept() }
            }
        }
        return w
    }

    /**
     * Keeps what the app shows: the newest sessions and all else it holds. now: written before this returns, as the
     * app leaves the front (the process may be stopped right after); else off the main thread.
     */
    private fun saveWorld(now: Boolean = false) {
        if (isDemo) return
        saveTask?.cancel()
        val newest = heldSessions.sortedByDescending { it.updatedDate }.take(200)
        val b = Local.WatchResponse.newBuilder()
            .setReset(true)
            .setStatus(status)
            .addAllMachines(machines)
            .addAllClients(clients)
            .addAllDevices(devices)
            .addAllProjects(projects)
            .addAllPairings(pairings)
            .addAllSessions(newest)
        val c = if (newest.size < heldSessions.size) newest.lastOrNull()?.let(::cursorAt) else cursor
        if (c != null) b.setNext(c)
        keptOwner = status.ownerId
        val data = b.build().toByteArray()
        val f = worldFile
        val write = {
            runCatching {
                val tmp = File(f.parentFile, f.name + ".tmp")
                tmp.writeBytes(data)
                tmp.renameTo(f)
            }
        }
        if (now) write() else scope.launch(Dispatchers.IO) { write() }
    }

    /** Keeps it a little after the last change, while the app is in front. */
    private fun saveSoon() {
        if (isDemo) return
        saveTask?.cancel()
        saveTask = scope.launch {
            delay(3000)
            saveWorld()
        }
    }

    /** Forgets the world: another owner, signed out, or none. */
    private fun forgetWorld(keepOwnerPrefs: Boolean = false) {
        accountPresented = false
        drawerOpen = false
        path = emptyList()
        saveTask?.cancel()
        gitScheduler?.dispose()
        gitScheduler = null
        visibleSessionIDs = emptySet()
        hadVisibleSnapshot = false
        heldSessions = emptyList()
        machines = emptyList()
        knownMachineStatus.clear()
        clients = emptyList()
        devices = emptyList()
        projects = emptyList()
        pairings = emptyList()
        lookedUpPairings.clear()
        cursor = null
        hasWorld = false
        startSettled = false
        keptOwner = ""
        clearBadge()
        Push.shared.invalidate()
        worldFile.delete()
        if (!keepOwnerPrefs) {
            AppPrefs.remove(Guide.KEY) // the guide is the owner's
            AppPrefs.remove(Guide.STEP_KEY)
            AppPrefs.remove("sessions.readState")
        }
        readState = null
        seenTold.clear()
        unreadSessionIDs = emptySet()
        conversations.forgetAll()
        drafts.forgetAll()
        sessionFiles.forgetAll()
        io.hermesh.android.ui.clearWebPictureCache()
    }

    /** Set up or joined: show the app. */
    suspend fun ready() {
        refreshStatus()
        phase = Phase.Ready
        begin()
        consumePendingLinksOnReady()
        askForNotifications()
    }

    /** The push token, when notifications are allowed (each launch: tokens change). */
    suspend fun askForNotifications() {
        if (isDemo || !Notifications.allowed()) return
        syncBadge(force = true)
        Push.shared.requestToken()
        Push.shared.register(api?.live)
    }

    /**
     * Keeps what waits on the owner (sessions, pairing requests, Her) in step with the notifications: Android has no
     * number on the app's icon, the launcher marks it while a notification stays (docs/android-plan.md §7).
     */
    fun syncBadge(force: Boolean = false) {
        if (isDemo || phase != Phase.Ready || sync != null) return
        val items = NoticeBadges.items(sessions, pairings, machines)
        if (!force && items == syncedBadgeItems) return
        val gone = (syncedBadgeItems ?: Notifications.badgeItems) - items
        syncedBadgeItems = items
        Notifications.badgeItems = items
        gone.forEach(Notifications::resolved)
    }

    fun resolveBadgeItem(item: String) {
        if (isDemo) return
        if (phase == Phase.Ready && sync == null) {
            syncBadge(force = true)
            Notifications.resolved(item)
            return
        }
        val items = (syncedBadgeItems ?: Notifications.badgeItems).toMutableSet()
        if (!items.remove(item)) return
        syncedBadgeItems = items
        Notifications.badgeItems = items
        Notifications.resolved(item)
    }

    fun noteHerRead(machineID: String) {
        val i = machines.indexOfFirst { it.machineId == machineID }
        if (i >= 0 && machines[i].her.unread > 0) {
            val m = machines[i]
            machines = machines.toMutableList().also { it[i] = m.toBuilder().setHer(m.her.toBuilder().setUnread(0)).build() }
        }
        resolveBadgeItem("her:$machineID")
    }

    private fun clearBadge() {
        if (isDemo) return
        syncedBadgeItems = emptySet()
        Notifications.badgeItems = emptySet()
        Notifications.clearAll()
    }

    private val inFront: Boolean
        get() = ProcessLifecycleOwner.get().lifecycle.currentState.isAtLeast(Lifecycle.State.RESUMED)

    /** Whether that session is the page on screen (its notifications then stay quiet). */
    fun isShowing(sessionID: String): Boolean {
        if (!inFront || phase != Phase.Ready || drawerOpen || sheet != null || accountPresented) return false
        (path.lastOrNull() as? Route.Session)?.let { return it.id == sessionID }
        if (path.isEmpty()) (root as? Root.Session)?.let { return it.id == sessionID }
        return false
    }

    /** The Her conversation visible on this phone when a reply arrives. */
    fun isShowingHer(machineID: String, botID: String): Boolean {
        if (!inFront || phase != Phase.Ready || root != Root.Her || path.isNotEmpty() || drawerOpen || sheet != null ||
            accountPresented || machineID.isEmpty() || botID.isEmpty()
        ) return false
        if (herPick(herEnvironments(machines), her.machine)?.machineId != machineID) return false
        val chat = her.existingChat(machineID) ?: return false
        if (chat.session == null) return false
        return chat.bot?.id == botID
    }

    /** A Her notice tapped: that machine's Her (docs/her-server.md §9.1). */
    fun openHer(machineID: String) {
        sheet = null
        her.machine = machineID
        open(Root.Her)
    }

    private fun begin() {
        flushNetworkChange()
        if (api == null || watchTask != null) return
        watchTask = scope.launch { watch() }
        clockTask = scope.launch { clock() }
        scope.launch { noticeLostKey() }
    }

    /** Whether this phone still holds its owner key; without it, says so. Removing the screen lock deletes the key. */
    suspend fun holdsOwnerKey(): Boolean = api?.live == null || signer.holds(status.deviceKeyId)

    /** Says that the owner key is gone, once by itself; later only where the key is needed. */
    private suspend fun noticeLostKey() {
        if (isDemo) return
        refreshStatus()
        val key = status.deviceKeyId
        if (status.removed || AppPrefs.string(KEY_LOST_TOLD) == key || holdsOwnerKey()) return
        AppPrefs.set(KEY_LOST_TOLD, key)
    }

    // Keeping current

    fun runDemoTask(client: String? = null) {
        val demo = api?.demo ?: return
        try {
            val id = demo.runTask(client ?: clients.firstOrNull { !it.revoked }?.clientId ?: "")
            sheet = null
            openSession(id)
        } catch (e: Throwable) {
            report(e)
        }
    }

    suspend fun refreshStatus() {
        runCatching { api?.status() }.getOrNull()?.let { status = it }
    }

    /** The time, for what counts down (grants about to expire) and relative minute/day labels. */
    private suspend fun clock() {
        while (true) {
            now = Instant.now()
            delay(30_000)
        }
    }

    /** The first page, merged into what is loaded (a session a notification is about may not be in it yet). */
    suspend fun listFirstPage() {
        val page = runCatching { api?.listSessions() }.getOrNull() ?: return
        heldSessions = mergeSessions(heldSessions, page.sessionsList)
    }

    private fun ensureGitScheduler(): GitRefreshScheduler {
        gitScheduler?.let { return it }
        val s = GitRefreshScheduler(
            scope = scope,
            getSnapshot = {
                GitRefreshSnapshot(
                    ready = phase == Phase.Ready && active && (watched || isDemo) && api != null,
                    sessions = heldSessions,
                    selectedId = chosenSession,
                    visibleIds = visibleSessionIDs,
                    unreachable = unreachable.map { it.machineId }.toSet(),
                )
            },
            runRpc = { params ->
                val api = api ?: return@GitRefreshScheduler emptyList()
                val res = api.refreshGitStatus(params.sessionIds, syncRemote = params.syncRemote, force = params.force)
                if (res.sessionsCount > 0) {
                    val next = mergeSessions(heldSessions, res.sessionsList)
                    if (next != heldSessions) {
                        heldSessions = next
                        if (watched) saveSoon()
                        syncBadge()
                    }
                }
                res.sessionsList.map { it.sessionId }
            },
        )
        gitScheduler = s
        return s
    }

    /** Budgeted priority sweep of settled Git/PR sessions (awaited by pull-to-refresh). */
    suspend fun refreshGitStatus(force: Boolean = false) = ensureGitScheduler().sweep(force = force, resetCooldown = force)

    /** Non-blocking priority sweep on foreground, view transitions, or machine recovery. */
    fun sweepGitStatus(machineID: String? = null, resetCooldown: Boolean = false) {
        scope.launch { ensureGitScheduler().sweep(machineId = machineID, resetCooldown = resetCooldown) }
    }

    /** High-priority on-demand refresh for actively inspected session(s) (preview card, open session, search). */
    fun inspectSessionsGit(ids: List<String>, force: Boolean = false) {
        if (ids.isEmpty()) return
        scope.launch { ensureGitScheduler().inspect(ids, force) }
    }

    /** Updates viewport-visible session IDs from the active list surface and inspects newly revealed rows. */
    fun updateVisibleSessions(ids: Set<String>) {
        val prev = visibleSessionIDs
        visibleSessionIDs = ids
        if (!hadVisibleSnapshot) {
            hadVisibleSnapshot = true
            return
        }
        val newlyRevealed = ids - prev
        if (newlyRevealed.isNotEmpty()) inspectSessionsGit(newlyRevealed.toList())
    }

    private suspend fun watch() {
        while (true) {
            val api = api ?: return
            try {
                api.watch().collect { apply(it) }
            } catch (e: CancellationException) {
                throw e
            } catch (_: Throwable) {
            }
            // Erased from another device (docs/erase-everything.md) or signed out: the core ended this active session,
            // and onboarding is what is left.
            if (phase == Phase.Ready && !erasing) {
                val s = runCatching { api.status() }.getOrNull()
                if (s != null && (!s.initialized || s.signedOut)) {
                    status = s
                    scope.launch { ownerGone(keepOwnerPrefs = s.initialized && s.signedOut) }
                    return
                }
            }
            delay(500) // the core is in this process: it is back at once
        }
    }

    /**
     * A Watch message applied: the first replaces everything but the sessions, which are merged so older pages loaded
     * stay, less those it shows were deleted meanwhile (resetSessions).
     */
    private fun apply(r: Local.WatchResponse) {
        val known = machines
        if (r.reset) {
            cursor = relistedCursor(cursor, if (r.hasNext()) r.next else null)
            noOlder = !r.hasNext() && cursor == null
            watched = true
            hasWorld = true
            val fg = foregroundAt
            if (!loggedFirstReset && fg != null) {
                loggedFirstReset = true
                Log.i(TAG, "app.watch.first_reset after_fg_ms=${Duration.between(fg, Instant.now()).toMillis()} relay_connected=${r.status.relayConnected} machines=${r.machinesCount}")
            }
        }
        val wasRelay = status.relayConnected
        if (r.hasStatus()) {
            if (status != r.status) status = r.status
            val nextDown = if (status.relayConnected) null else relayDownSince ?: Instant.now()
            if (relayDownSince != nextDown) relayDownSince = nextDown
            if (!wasRelay && status.relayConnected) her.wakeRetries()
        }
        for (m in known) if (m.hasStatus()) knownMachineStatus[m.machineId] = m.status
        for (m in r.machinesList) if (m.hasStatus()) knownMachineStatus[m.machineId] = m.status
        val heldKnown = knownMachineStatus.map { (id, st) -> Local.Machine.newBuilder().setMachineId(id).setStatus(st).build() }
        val reachable = { m: Local.Machine -> m.online && m.unreachable.isEmpty() }
        val prevReachable = known.filter(reachable).map { it.machineId }.toSet()
        val prevSyncedReady = known.filter { reachable(it) && !it.syncing }.map { it.machineId }.toSet()
        val prevMachineIDs = known.map { it.machineId }.toSet()
        // Each list is set only when it changed: setting one has every page that reads it drawn again, changed or not,
        // and a message comes at every event of a session that is running.
        val nextMachines = upsert(
            if (r.reset) emptyList() else machines,
            holdingState(r.machinesList, heldKnown, status.relayConnected),
            r.removedMachineIdsList,
        ) { it.machineId }.sortedWith { a, b ->
            val cmp = localizedCaseInsensitiveCompare(a.machineName, b.machineName)
            if (cmp == 0) a.machineName.compareTo(b.machineName) else cmp
        }
        val keptMachines = keepUnmoved(machines, nextMachines)
        if (keptMachines != machines) {
            machines = keptMachines
            reconcileMachineUpdates()
        }
        val activeMachineIDs = machines.map { it.machineId }.toSet()
        knownMachineStatus.keys.retainAll(activeMachineIDs)
        Notifications.herEnvironments = machines.count { it.her.enabled }
        if (known.isNotEmpty() && activeMachineIDs != prevMachineIDs) {
            Push.shared.invalidate()
            scope.launch { Push.shared.register(api?.live, force = true) }
        }
        for (m in machines) if (reachable(m) && m.machineId !in prevReachable) her.wakeRetries(m.machineId)
        val newlyReadyMachineIDs = machines.filter { reachable(it) && !it.syncing && it.machineId !in prevSyncedReady }.map { it.machineId }
        val nextClients = upsert(if (r.reset) emptyList() else clients, r.clientsList, r.removedGrantIdsList) { it.grantId }.sortedBy { it.label }
        if (nextClients != clients) clients = nextClients
        val nextDevices = upsert(if (r.reset) emptyList() else devices, r.devicesList, r.removedDeviceKeyIdsList) { it.keyId }
        if (nextDevices != devices) devices = nextDevices
        val nextProjects = upsert(
            if (r.reset) emptyList() else projects,
            r.projectsList,
            r.removedProjectsList.map { "${it.machineId}/${it.projectId}" },
        ) { "${it.machineId}/${it.projectId}" }
        if (nextProjects != projects) projects = nextProjects
        val prevSharedWithMe = sharing.sharedWithMeList
        if (r.hasSharing() && r.sharing != sharing) sharing = r.sharing
        if (r.hasPublishedSessions() && r.publishedSessions != published) published = r.publishedSessions
        val evictedShared = if (r.hasSharing()) {
            val stillShared = r.sharing.sharedWithMeList.map { it.sessionId }.toSet()
            prevSharedWithMe
                .filter { it.sessionId.isNotEmpty() && it.sessionId !in stillShared && it.machineId !in activeMachineIDs }
                .map { it.sessionId }
        } else {
            emptyList()
        }
        val deletedSessionIDs = if (evictedShared.isEmpty()) r.deletedSessionIdsList else r.deletedSessionIdsList + evictedShared
        for (p in r.pairingsList) lookedUpPairings.remove(p.code)
        for (code in r.removedPairingCodesList) lookedUpPairings.remove(code)
        val nowAt = Instant.now()
        lookedUpPairings.values.removeAll { it.hasExpiresAt() && (dateOf(it.expiresAt) ?: nowAt) <= nowAt }
        val nextPairings = upsert(if (r.reset) emptyList() else pairings, r.pairingsList, r.removedPairingCodesList) { it.code }.toMutableList()
        for (p in lookedUpPairings.values) if (nextPairings.none { it.code == p.code }) nextPairings.add(p)
        val shownPairings = nextPairings.filter { it.code !in dismissedPairings }
        if (shownPairings != pairings) pairings = shownPairings
        val nextUnreachable = machines.filter { it.unreachable.isNotEmpty() }.map { m ->
            Local.Unreachable.newBuilder().setMachineId(m.machineId).setMachineName(m.machineName).setError(m.unreachable).build()
        }
        if (nextUnreachable != unreachable) unreachable = nextUnreachable
        if (r.reset) {
            val readNow = machines.filter { reachable(it) && !it.syncing }.map { it.machineId }.toSet()
            heldSessions = mergeSessions(
                resetSessions(heldSessions, r.sessionsList, if (r.hasNext()) r.next else null, readNow),
                emptyList(),
                deletedSessionIDs,
            )
            reconcileArchiveUpdates(r.sessionsList)
            reconcileReadState(deletedIDs = deletedSessionIDs)
            if (active) sweepGitStatus(resetCooldown = true)
        } else if (r.sessionsCount > 0 || deletedSessionIDs.isNotEmpty()) {
            heldSessions = mergeSessions(heldSessions, r.sessionsList, deletedSessionIDs)
            reconcileArchiveUpdates(r.sessionsList)
            reconcileReadState(deletedIDs = deletedSessionIDs)
        }
        if (!r.reset && active) for (mid in newlyReadyMachineIDs) sweepGitStatus(machineID = mid)
        if (r.workVersion != 0L && r.workVersion != workVersion) {
            workVersion = r.workVersion
            workChanged()
        }
        if (r.herKeptVersion != 0L && r.herKeptVersion != herKeptVersion) {
            herKeptVersion = r.herKeptVersion
            her.reloadKept()
        }
        for (id in deletedSessionIDs) {
            conversations.forget(id)
            drafts.forget(id)
            sessionFiles.forget(id)
        }
        if (watched) saveSoon()
        syncBadge()
        // Status-only snapshots before joining know no machines yet. Choose from the initialized owner's first
        // snapshot: with none, Work has the way to a first machine. Enabled Her wins over an old Not Now choice.
        if (r.reset && status.initialized && !status.signedOut && !startSettled) {
            startSettled = true
            if (root == Root.Her && path.isEmpty() && machines.isEmpty()) root = Root.Overview
            if (!isDemo && root == Root.Overview && path.isEmpty() && machines.any { it.her.enabled }) root = Root.Her
        }
    }

    /** The next older page, when the end of the list comes into view. */
    suspend fun loadOlder() {
        val api = api ?: return
        val cursor = cursor ?: return
        if (loadingOlder || noOlder) return
        loadingOlder = true
        try {
            val page = runCatching { api.listSessions(before = cursor) }.getOrNull()
            if (page != null) {
                heldSessions = mergeSessions(heldSessions, page.sessionsList)
                reconcileReadState()
                if (page.hasNext()) this.cursor = page.next else noOlder = true
            } else {
                delay(2000)
            }
            olderKey += 1
        } finally {
            loadingOlder = false
        }
    }

    /** A range's work counted (today's, for the team panel), from what the core holds (it answers at once). */
    suspend fun loadWork(period: WorkPeriod) {
        val api = api ?: return
        val r = period.request(Instant.now())
        val res = runCatching { api.queryWork(r) }.getOrNull() ?: return
        work = work + (period to RangeWork(period, r.firstDay, res))
    }

    /** The core's counts moved: Usage asks again while it shows. */
    private fun workChanged() {
        if (workTask != null) return
        workTask = scope.launch {
            delay(1000) // a burst of changes is one count
            workTask = null
            if (stats.shown) stats.load(api, Instant.now())
        }
    }

    // Looking things up

    fun session(id: String): Session? {
        sessions
        // A session another owner shares with this one is not among this owner's: as the machine last told of it.
        return cachedSessionByID[id] ?: sharedSession(id)?.takeIf { it.hasSession() }?.session
    }

    fun grant(id: String): Local.Client? = clients.firstOrNull { it.grantId == id }

    /** Who started a session, as the person knows them. */
    fun grantLabel(s: Session): String {
        if (s.createdBy == "owner" || s.createdBy.isEmpty()) {
            sharedSession(s.sessionId)?.let { return personName(it.sharer) }
            return L("You")
        }
        return clientLabel(s.createdBy)
    }

    /** A client by its id (a session's created_by), as the person knows it. */
    fun clientLabel(clientID: String): String = clients.firstOrNull { it.clientId == clientID }?.label ?: L("Disconnected agent")

    /** Who sent work, in a row: Her by her name alone, the owner as "You", the others as their grants name them. */
    fun senderName(clientID: String): String {
        if (clientID == "owner") return L("You")
        if (clients.any { it.clientId == clientID && it.herMachineId.isNotEmpty() }) return "Her"
        return AgentLogo.name(clientLabel(clientID))
    }

    /** Where a session is, wherever it is listed: its project and the machine it runs on; a conversation with Her, which has no project, the machine alone. */
    fun listLine(s: Session): String = when {
        s.hasHerSource() -> io.hermesh.android.her.herPlaceLine(s, machineName(s.machineId))
        s.isHerConversation -> machineName(s.machineId)
        else -> "${s.projectId} · ${machineName(s.machineId)}"
    }

    /** The work a conversation with Her sent, nested in the list or not: archived with it (docs/her-conversations.md D14). */
    fun sentFrom(s: Session): List<Session> {
        if (!s.isHerConversation) return emptyList()
        sessions
        return cachedHerChildren[s.sessionId] ?: emptyList()
    }

    /** Whether a session can be archived now: a conversation with Her only once all it sent has stopped too (D14). */
    fun canArchive(s: Session) = isTreeArchivable(s, sentFrom(s))

    /** Immediately merges a newly started session into the list before Watch arrives. */
    fun noteStarted(s: Session) = replace(s)

    fun machineName(id: String): String = machines.firstOrNull { it.machineId == id }?.machineName
        ?: sharing.sharedWithMeList.firstOrNull { it.machineId == id && it.machineName.isNotEmpty() }?.machineName
        ?: id.take(12)

    val attentionCount: Int get() = sessions.count { it.status == SessionStatus.SESSION_STATUS_WAITING_INPUT } + pairings.size

    /** Grants that end within a week. */
    val expiringClients: List<Local.Client>
        get() = clients.filter { c -> !c.revoked && c.hasExpiresAt() && dateOf(c.expiresAt)?.let { Duration.between(now, it).seconds < 7 * 86400 } == true }

    data class UnreachableMachine(val name: String, val lastSeen: Instant?, val online: Boolean)

    /** Machines whose sessions could not be listed, with how long they have been gone. */
    val unreachableMachines: List<UnreachableMachine>
        get() = unreachable.map { u ->
            val m = machines.firstOrNull { it.machineId == u.machineId }
            UnreachableMachine(
                u.machineName.ifEmpty { machineName(u.machineId) },
                m?.takeIf { it.hasLastSeen() }?.let { dateOf(it.lastSeen) },
                m?.online ?: false,
            )
        }

    fun searchText(s: Session): String {
        val rev = "${s.updatedAt.seconds}:${s.updatedAt.nanos}:${s.displayTitle}:${s.effectiveBranch}:${s.progress.lastMessageExcerpt.length}"
        searchTextCache[s.sessionId]?.let { if (it.first == rev) return it.second }
        val built = listOf(
            s.displayTitle,
            s.projectId,
            grantLabel(s),
            senderName(s.createdBy),
            machineName(s.machineId),
            agentTitle(s.agent),
            agentShortTitle(s.agent),
            s.effectiveBranch,
            s.searchExcerpt?.text ?: "",
        ).joinToString(" ")
        if (searchTextCache.size > 600) searchTextCache.clear()
        searchTextCache[s.sessionId] = rev to built
        return built
    }

    // Navigation

    fun open(r: Root) {
        hideKeyboard()
        accountPresented = false
        drawerOpen = false
        if (r is Root.NewSession) newSessionSeq += 1
        root = r
        path = emptyList()
        when (r) {
            is Root.Session -> {
                reconcileReadState(explicitViewedID = r.id)
                inspectSessionsGit(listOf(r.id))
            }
            Root.Sessions -> sweepGitStatus()
            else -> {}
        }
    }

    /** Pushes r onto the stack in front: Settings' while it shows, else the main one (as NavigationLink(value:) does). */
    fun push(r: Route) {
        if (accountPresented) accountPath = accountPath + r else path = path + r
    }

    /** Takes the top page off the stack in front. */
    fun pop() {
        if (accountPresented) accountPath = accountPath.dropLast(1) else path = path.dropLast(1)
    }

    fun openSession(id: String) {
        hideKeyboard()
        accountPresented = false
        inspectSessionsGit(listOf(id))
        if (root == Root.Session(id) && path.isEmpty() || path.lastOrNull() == Route.Session(id)) {
            reconcileReadState(explicitViewedID = id)
            return
        }
        path = path + Route.Session(id)
        reconcileReadState(explicitViewedID = id)
    }

    fun show(text: String, undo: (() -> Unit)? = null) {
        toast = Toast(text, undo)
        toastTask?.cancel()
        toastTask = scope.launch {
            delay(if (undo == null) 2400 else 5000)
            toast = null
        }
    }

    fun report(e: Throwable) {
        val raw = (e as? APIError)?.message ?: e.message ?: e.toString()
        problem = friendlyErrorText(raw)
    }

    /** The owner changed which notifications they want: tell the machines (they encrypt and send them; see Push). */
    fun notificationPrefsChanged() {
        scope.launch { Push.shared.register(api?.live) }
    }

    // Actions

    private fun replace(s: Session) {
        heldSessions = mergeSessions(heldSessions, listOf(s))
        reconcileArchiveUpdates(listOf(s))
        reconcileReadState()
        conversations.updateSession(s)
        if (s.status == SessionStatus.SESSION_STATUS_WAITING_INPUT) syncBadge() else resolveBadgeItem("session:${s.sessionId}")
    }

    private fun reconcileArchiveUpdates(updated: List<Session>) {
        for (s in updated) {
            val p = pendingArchived[s.sessionId]
            if (p != null && (s.status == SessionStatus.SESSION_STATUS_ARCHIVED) == p.archived) pendingArchived = pendingArchived - s.sessionId
            if (s.status == SessionStatus.SESSION_STATUS_ARCHIVED && !s.workspaceStrategy.archiveCleanupPending) {
                val title = awaitingCleanupTitles[s.sessionId] ?: continue
                awaitingCleanupTitles.remove(s.sessionId)
                if (s.workspaceStrategy.worktreeKept) show(L("Archived “%@”; local files kept", title))
            }
        }
    }

    suspend fun answer(s: Session, answers: List<Answer>, decline: Boolean): Boolean {
        val api = api ?: return false
        val q = s.pendingQuestion ?: return false
        return try {
            replace(api.answer(s.sessionId, q.questionId, answers, decline))
            show(if (decline) L("Told it to decide by itself") else L("Answered; %@ is working again", agentTitle(s.agent)))
            Haptic.SUCCESS.play()
            true
        } catch (e: CancellationException) {
            throw e
        } catch (e: Throwable) {
            report(e)
            false
        }
    }

    /** An answer from a notification's action: by the question's id, the session as it is now. */
    suspend fun answer(sessionID: String, question: String, answers: List<Answer>) {
        val api = api ?: return
        try {
            replace(api.answer(sessionID, question, answers, false))
        } catch (e: CancellationException) {
            throw e
        } catch (e: Throwable) {
            report(e)
        }
    }

    suspend fun interrupt(s: Session) {
        val api = api ?: return
        attempt {
            replace(api.interrupt(s.sessionId))
            show(L("Interrupted “%@”", s.displayTitle))
        }
    }

    suspend fun setPinned(s: Session, pinned: Boolean) {
        val api = api ?: return
        val curPinned = heldSessions.filter { it.pinned && it.status != SessionStatus.SESSION_STATUS_ARCHIVED }.map { it.sessionId }
        val base = (sectionOrder["pinned:pinned"] ?: pinnedOrder).filter { it in curPinned }.toMutableList()
        for (id in curPinned) if (id !in base) base.add(id)
        if (pinned) {
            val next = reorderIds(base, s.sessionId, 0)
            pinnedOrder = next
            sectionOrder = sectionOrder + ("pinned:pinned" to next)
        } else {
            pinnedOrder = pinnedOrder - s.sessionId
            sectionOrder["pinned:pinned"]?.let { sectionOrder = sectionOrder + ("pinned:pinned" to it - s.sessionId) }
        }
        attempt { replace(api.setPinned(s.sessionId, pinned)) }
    }

    val hasCustomSessionOrder: Boolean get() = activeOrder.isNotEmpty() || pinnedOrder.isNotEmpty() || sectionOrder.isNotEmpty()

    fun resetCustomSessionOrder() {
        activeOrder = emptyList()
        pinnedOrder = emptyList()
        sectionOrder = emptyMap()
    }

    /** Rows of a section moved by hand: `ids` is the section's new order. */
    fun moveSessions(section: SessionSection, ids: List<String>) {
        if (section.key == SessionBucket.Pinned.raw) {
            pinnedOrder = ids
            sectionOrder = sectionOrder + ("pinned:pinned" to ids)
        } else {
            sectionOrder = sectionOrder + (section.id to ids)
            if (section.id == "status:active") activeOrder = ids
        }
    }

    fun reorderSession(movedID: String, section: SessionSection, visibleTopIDs: List<String>, slot: Int) {
        fun insertAt(otherIDs: List<String>, slot: Int): List<String> {
            val next = otherIDs.filter { it != movedID }.toMutableList()
            next.add(slot.coerceIn(0, next.size), movedID)
            return next
        }
        val api = api
        if (section.key == SessionBucket.Pinned.raw) {
            val nextPinned = insertAt(section.sessions.map { it.sessionId }, slot)
            pinnedOrder = nextPinned
            sectionOrder = sectionOrder + ("pinned:pinned" to nextPinned)
            collapsed = collapsed - "pinned:pinned"
            val s = session(movedID)
            if (s != null && !s.pinned && api != null) scope.launch { attempt { replace(api.setPinned(movedID, true)) } }
        } else {
            val reorderedVisible = insertAt(visibleTopIDs, slot)
            val hiddenIDs = section.sessions.map { it.sessionId }.filter { it != movedID && it !in reorderedVisible }
            val nextOrder = reorderedVisible + hiddenIDs
            sectionOrder = sectionOrder + (section.id to nextOrder)
            if (section.id == "status:active") activeOrder = nextOrder
            val s = session(movedID)
            if (s != null && s.pinned) {
                pinnedOrder = pinnedOrder - movedID
                sectionOrder["pinned:pinned"]?.let { sectionOrder = sectionOrder + ("pinned:pinned" to it - movedID) }
                if (api != null) scope.launch { attempt { replace(api.setPinned(movedID, false)) } }
            }
        }
    }

    /** The local files the owner was asked about before archiving, and whether they are to be deleted. */
    class AskedFiles(val files: List<String>, val remove: Boolean)

    /**
     * What archiving a session and what it sent would find in their worktrees. Without an answer in time archiving goes
     * on: the machine then keeps what may matter.
     */
    suspend fun checkArchive(s: Session): List<ArchiveCheck> {
        val api = api ?: return emptyList()
        return runCatching { api.checkArchive((listOf(s) + sentFrom(s)).map { it.sessionId }) }.getOrDefault(emptyList())
    }

    suspend fun setArchived(s: Session, archived: Boolean, undoable: Boolean = true, asked: AskedFiles? = null) {
        setTreeArchived(if (archived) listOf(s) + sentFrom(s) else listOf(s), archived, s.displayTitle, undoable, asked)
    }

    private suspend fun setTreeArchived(tree: List<Session>, archived: Boolean, title: String, undoable: Boolean, asked: AskedFiles? = null) {
        val api = api ?: return
        if (tree.isEmpty()) return
        val at = Instant.now()
        val ops = HashMap<String, Long>()
        for (item in tree) {
            val nextOp = (archiveOps[item.sessionId] ?: 0) + 1
            archiveOps[item.sessionId] = nextOp
            ops[item.sessionId] = nextOp
        }
        pendingArchived = pendingArchived + tree.associate { it.sessionId to PendingArchiveState(archived, at) }
        val rootID = tree[0].sessionId
        val childCount = tree.size - 1
        // Files the owner chose to keep are said to be kept at once, not again after the cleanup.
        val keeps = asked != null && !asked.remove
        if (archived && !keeps) awaitingCleanupTitles[rootID] = title else awaitingCleanupTitles.remove(rootID)
        val undo: (() -> Unit)? = if (undoable) {
            { scope.launch { setTreeArchived(tree, !archived, title, undoable = false) } }
        } else null
        val immediateText = when {
            !archived -> L("Unarchived “%@”", title)
            childCount == 1 -> L("Archived “%@” and %lld task", title, childCount)
            childCount > 1 -> L("Archived “%@” and %lld tasks", title, childCount)
            keeps -> L("Archived “%@”; local files kept", title)
            else -> L("Archived “%@”", title)
        }
        show(immediateText, undo)

        val prev = archiveChain
        val grace = if (archived) ARCHIVE_UNDO_GRACE_SECONDS else 0
        val deleteFiles = if (asked != null && asked.remove) asked.files else emptyList()
        val task = scope.launch {
            prev?.join()
            try {
                val responses = coroutineScope { tree.map { item -> async { api.archive(item.sessionId, archived, grace, deleteFiles) } }.awaitAll() }
                for ((item, res) in tree.zip(responses)) {
                    if (archiveOps[item.sessionId] == ops[item.sessionId]) {
                        if (res.hasSession()) replace(res.session)
                        pendingArchived = pendingArchived - item.sessionId
                    }
                }
                if (archived && responses.any { it.transitionApplied == "workspace_kept" } && archiveOps[rootID] == ops[rootID]) {
                    awaitingCleanupTitles.remove(rootID)
                    val keptText = when {
                        childCount == 1 -> L("Archived “%@” and %lld task; local files kept", title, childCount)
                        childCount > 1 -> L("Archived “%@” and %lld tasks; local files kept", title, childCount)
                        else -> L("Archived “%@”; local files kept", title)
                    }
                    show(keptText, undo)
                }
            } catch (e: CancellationException) {
                throw e
            } catch (e: Throwable) {
                pendingArchived = pendingArchived.filterKeys { id -> tree.none { it.sessionId == id && archiveOps[id] == ops[id] } }
                if (archiveOps[rootID] == ops[rootID]) {
                    awaitingCleanupTitles.remove(rootID)
                    if (toast?.text == immediateText) toast = null
                }
                report(e)
            }
        }
        archiveChain = task
        task.join()
    }

    /** Deletes a session for good (its branch stays); off its page if it is open. */
    suspend fun delete(s: Session): Boolean {
        val api = api ?: return false
        return attempt {
            api.delete(s.sessionId)
            heldSessions = mergeSessions(heldSessions, emptyList(), listOf(s.sessionId))
            resolveBadgeItem("session:${s.sessionId}")
            conversations.forget(s.sessionId)
            drafts.forget(s.sessionId)
            sessionFiles.forget(s.sessionId)
            path = path.filter { it != Route.Session(s.sessionId) }
            if (root == Root.Session(s.sessionId)) root = Root.Overview
            show(L("Deleted “%@”", s.displayTitle))
        }
    }

    suspend fun rename(s: Session, title: String) {
        val t = title.trim()
        val api = api ?: return
        if (t.isEmpty() || t == s.displayTitle) return
        attempt { replace(api.rename(s.sessionId, t)) }
    }

    suspend fun approveClient(p: Local.PairingDetails, spec: Local.GrantSpec): Boolean {
        val api = api ?: return false
        // Confirmed requests show no code: what the person chose here is the grant.
        signer.expect(if (p.confirmed) Expectation.Types(setOf(SigningPreview.GRANT)) else Expectation.Code(p.verificationCode))
        return attempt {
            api.approveClient(p.code, spec)
            pairingDone(p.code)
            clients = runCatching { api.clients() }.getOrNull() ?: clients
            Haptic.SUCCESS.play()
        }
    }

    private fun pairingDone(code: String) {
        lookedUpPairings.remove(code)
        pairings = pairings.filter { it.code != code }
        resolveBadgeItem("pairing:$code")
    }

    /** Approves a machine; the answer carries the two digits to type on it when it asked for them (the approval sheet shows them itself). */
    suspend fun approveMachine(p: Local.PairingDetails, name: String): Local.ApproveMachinePairingResponse? {
        val api = api ?: return null
        // Found by its code: nothing to compare, the code binds its key.
        signer.expect(if (p.confirmed) Expectation.Types(setOf(SigningPreview.MACHINE_CERT)) else Expectation.Code(p.verificationCode))
        signer.inlineMatch = true
        try {
            val res = api.approveMachine(p.code, name)
            pairingDone(p.code)
            machines = runCatching { api.machines() }.getOrNull() ?: machines
            Haptic.SUCCESS.play()
            return res
        } catch (e: CancellationException) {
            throw e
        } catch (e: Throwable) {
            report(e)
            return null
        } finally {
            signer.inlineMatch = false
        }
    }

    /** Keeps a pairing request just looked up by code across a warm Watch reset until WatchOwner catches up with the relay. */
    fun notePairing(p: Local.PairingDetails) {
        dismissedPairings = dismissedPairings - p.code
        lookedUpPairings[p.code] = p
        pairings = pairings.filter { it.code != p.code } + p
        syncBadge()
    }

    /** A pairing code from a scan or a link: its request, to approve. */
    suspend fun openPairingCode(code: String) {
        val api = api ?: return
        if (!isDemo) coreReady()
        attempt {
            val p = api.lookupPairing(code)
            notePairing(p)
            sheet = SheetKind.Pairing(p.code)
        }
    }

    private suspend fun consumePendingLinksOnReady() {
        val shareURL = pendingShareInvite
        if (shareURL != null) {
            pendingShareInvite = null
            sheet = SheetKind.AcceptShare(shareURL.toString())
        }
        val url = onboardingLink
        if (url != null) {
            if (ShareLinks.isInvite(url)) {
                onboardingLink = null
                sheet = SheetKind.AcceptShare(url.toString())
            } else {
                val code = PairingLink.code(url)
                if (code != null) {
                    onboardingLink = null
                    openPairingCode(code)
                }
            }
        }
    }

    /** A link the app was opened with: a pairing code (a scanned machine, an agent's link) once set up, else onboarding's. */
    fun open(url: URI) {
        val code = if (phase == Phase.Ready) PairingLink.code(url) else null
        when {
            code != null -> scope.launch { openPairingCode(code) }
            // Someone's invite to a session (docs/collaboration.md §3.2).
            ShareLinks.isInvite(url) -> {
                if (phase == Phase.Ready) sheet = SheetKind.AcceptShare(url.toString())
                else pendingShareInvite = url
            }
            // A computer's QR, scanned with the Camera once this phone joined: nothing to do.
            phase == Phase.Ready && InviteLink.of(url) != null -> show(L("This iPhone has already joined"))
            else -> onboardingLink = url
        }
    }

    /** A pairing request's notification tapped: its request, once it is known. */
    suspend fun openPairing(code: String) {
        val api = api ?: return
        dismissedPairings = dismissedPairings - code
        if (pairings.none { it.code == code }) runCatching { api.pairings() }.getOrNull()?.let { pairings = it }
        for (i in 0 until 6) {
            if (pairings.any { it.code == code }) break
            delay(100)
        }
        sheet = SheetKind.Pairing(code)
    }

    /** Approves a trusted device; the answer carries the two digits to type on it. Inline, the caller shows them itself, not the signer's sheet. */
    suspend fun approveDevice(p: Local.PairingDetails, inline: Boolean = false): Local.ApproveDevicePairingResponse? {
        val api = api ?: return null
        signer.expect(if (p.confirmed) Expectation.Types(setOf(SigningPreview.ROOT_CERT)) else Expectation.Code(p.verificationCode))
        signer.inlineMatch = inline
        try {
            val res = api.approveDevice(p.code)
            pairingDone(p.code)
            devices = runCatching { api.devices() }.getOrNull() ?: devices
            Haptic.SUCCESS.play()
            return res
        } catch (e: CancellationException) {
            throw e
        } catch (e: Throwable) {
            report(e)
            return null
        } finally {
            signer.inlineMatch = false
        }
    }

    /** Renews or changes a grant: the new version is signed (fingerprint or screen lock). */
    suspend fun update(c: Local.Client, spec: Local.GrantSpec, done: String): Boolean {
        val api = api ?: return false
        signer.expect(Expectation.Types(setOf(SigningPreview.GRANT)))
        return attempt {
            api.updateClient(c.grantId, spec)
            clients = runCatching { api.clients() }.getOrNull() ?: clients
            show(done)
        }
    }

    /** Gives an agent another name: its grant signed again with that alone changed. */
    suspend fun rename(c: Local.Client, label: String) {
        val t = label.trim()
        val api = api ?: return
        // Kept as shown ("Claude" for "Claude (claude.ai)"): nothing to sign.
        if (t.isEmpty() || t == c.label || t == AgentLogo.name(c.label)) return
        signer.expect(Expectation.Types(setOf(SigningPreview.GRANT)))
        attempt {
            api.renameClient(c.grantId, t)
            clients = runCatching { api.clients() }.getOrNull() ?: clients
        }
    }

    suspend fun disconnect(c: Local.Client) {
        val api = api ?: return
        attempt {
            val acks = api.revokeClient(c.grantId)
            clients = runCatching { api.clients() }.getOrNull() ?: clients
            val offline = acks.filter { !it.ok }.map { it.machineName }
            show(if (offline.isEmpty()) L("Disconnected “%@”", c.label) else L("Disconnected “%@”; %@ will hear once online", c.label, listText(offline)))
            if (path.lastOrNull() == Route.Grant(c.grantId)) path = path.dropLast(1)
        }
    }

    /** Turns MCP connections on or off (docs/connect-methods.md): the next root cert says so. Off disconnects every one of them. */
    suspend fun setMCPAllowed(allowed: Boolean): Boolean {
        val api = api ?: return false
        signer.expect(Expectation.Types(setOf(SigningPreview.ROOT_CERT)))
        return attempt {
            val ended = api.setMCPAllowed(allowed)
            refreshStatus()
            clients = runCatching { api.clients() }.getOrNull() ?: clients
            show(
                when {
                    allowed -> L("MCP connections are on")
                    ended > 0 -> L("MCP connections are off · %lld disconnected", ended)
                    else -> L("MCP connections are off")
                },
            )
        }
    }

    suspend fun setPaused(m: Local.Machine, paused: Boolean) {
        val api = api ?: return
        signer.expect(Expectation.Types(setOf(SigningPreview.ADMIN_COMMAND)))
        attempt {
            api.setPaused(m.machineId, paused)
            refreshMachines()
            show(if (paused) L("“%@” takes no new sessions", m.machineName) else L("“%@” takes new sessions again", m.machineName))
        }
    }

    private suspend fun refreshMachines() {
        machines = runCatching { api?.machines() }.getOrNull() ?: machines
    }

    fun machineUpdatePhase(m: Local.Machine): String? {
        if (m.online && m.status.update.phase in setOf("waiting", "updating")) return m.status.update.phase
        val p = pendingMachineUpdates[m.machineId]
        if (p != null && Duration.between(p.startedAt, Instant.now()).seconds < 180) return p.phase
        return null
    }

    fun runningTasksCount(m: Local.Machine): Int {
        val activeSessions = sessions.count { it.machineId == m.machineId && (it.isActive || it.status == SessionStatus.SESSION_STATUS_WAITING_INPUT) }
        return maxOf(activeSessions, m.status.runningSessions)
    }

    suspend fun updateMachine(m: Local.Machine, whenIdle: Boolean) {
        val api = api ?: return
        val ver = m.status.version.ifEmpty { m.version }
        val initialPhase = if (whenIdle && runningTasksCount(m) > 0) "waiting" else "updating"
        val ignoredFailed = if (m.status.update.phase == "failed") m.status.update.requestId else ""
        pendingMachineUpdates = pendingMachineUpdates + (m.machineId to PendingMachineUpdate(ver, initialPhase, Instant.now(), ignoredFailedReqID = ignoredFailed))
        try {
            api.updateMachine(m.machineId, whenIdle)
        } catch (e: CancellationException) {
            throw e
        } catch (e: Throwable) {
            pendingMachineUpdates = pendingMachineUpdates - m.machineId
            report(e)
        }
    }

    private fun reconcileMachineUpdates() {
        val nowAt = Instant.now()
        val pending = pendingMachineUpdates.toMutableMap()
        for (m in machines) {
            val ver = m.status.version.ifEmpty { m.version }
            val upd = m.status.update
            if (m.online && upd.phase in setOf("waiting", "updating")) {
                pending[m.machineId] = PendingMachineUpdate(pending[m.machineId]?.fromVersion ?: ver, upd.phase, nowAt)
                continue
            }
            if (m.online && upd.phase == "failed" && upd.error.isNotEmpty()) {
                // Retry RPC still in flight: ignore the previous attempt's failure snapshot.
                if (pending[m.machineId]?.ignoredFailedReqID == upd.requestId) continue
                val wasPending = pending.remove(m.machineId) != null
                val key = "${m.machineId}:${upd.requestId}:${upd.error}"
                if (wasPending && notifiedUpdateFailures.add(key)) {
                    show(L("“%@” update failed: %@", m.machineName, upd.error))
                    postLocalUpdateNotice("machine_update_failed", m, upd.error)
                }
                continue
            }
            val p = pending[m.machineId] ?: continue
            if (m.online && ver.isNotEmpty() && p.fromVersion.isNotEmpty() && isNewerVersion(ver, p.fromVersion)) {
                pending.remove(m.machineId)
                show(L("“%@” updated to Hermesh %@", m.machineName, ver))
                postLocalUpdateNotice("machine_updated", m, ver)
            } else if (!m.online || m.status.version.isEmpty()) {
                if (Duration.between(p.startedAt, nowAt).seconds >= 180) pending.remove(m.machineId)
                else if (p.settledAt != null) pending[m.machineId] = p.copy(settledAt = null)
            } else if (upd.phase.isEmpty()) {
                val settled = p.settledAt ?: nowAt
                if (Duration.between(settled, nowAt).seconds > 8) pending.remove(m.machineId)
                else if (p.settledAt == null) pending[m.machineId] = p.copy(settledAt = settled)
            }
        }
        if (pending != pendingMachineUpdates) pendingMachineUpdates = pending
    }

    private fun postLocalUpdateNotice(kind: String, m: Local.Machine, text: String) {
        if (Push.shared.token != null) return
        val notice = hermesh.session.v1.SessionOuterClass.Notice.newBuilder()
            .setKind(kind).setMachineId(m.machineId).setMachine(m.machineName).setText(text).build()
        Notifications.postLocal("machine-update-${m.machineId}", notice)
    }

    suspend fun maintainProvider(machine: String, operation: Identity.MaintainProvider) {
        val api = api ?: return
        val request = Local.MaintainProviderRequest.newBuilder().setMachineId(machine).setOperation(operation).build()
        signer.expect(Expectation.Provider(machine, operation))
        attempt {
            api.call("MaintainProvider", request, Local.MaintainProviderResponse.parser(), signingTimeout)
            refreshMachines()
        }
    }

    fun linkedHerInstall(machineID: String, agent: String): Pair<String, HerProviderInstallPhase>? {
        val key = linkedHerInstallKey(machineID, agent)
        val sessionID = herProviderInstalls[key]?.takeIf { it.isNotEmpty() } ?: return null
        val s = sessions.firstOrNull { it.sessionId == sessionID }
        if (s != null) return herProviderInstallPhase(s)?.let { sessionID to it }
        if (justStartedHerInstalls[key] == sessionID) return sessionID to HerProviderInstallPhase.Running
        return null
    }

    suspend fun startHerProviderInstall(
        machine: Local.Machine,
        agent: String,
        kind: HerProviderInstallKind,
        docURL: String? = null,
        packageSpec: String? = null,
        failureDetail: String? = null,
        loginCmd: String? = null,
    ): String? {
        val api = api ?: return null
        if (!canAskHerToInstall(machine)) return null
        val locale = AppLocale.current
        val req = StartSessionRequest.newBuilder()
            .setMachineId(machine.machineId)
            .setProjectId(SCRATCH_PROJECT)
            .setModelSelection(ModelSelection.newBuilder().setInstanceId(HER_AGENT))
            .setInitialPrompt(herProviderInstallPrompt(kind, agent, machine.machineName, docURL, packageSpec, failureDetail, loginCmd, locale))
            .setCommandId(UUID.randomUUID().toString().uppercase())
            .setLocale(locale)
            .build()
        return try {
            val res = api.startSession(req)
            val sessionID = res.session.sessionId
            if (sessionID.isEmpty()) return null
            val key = linkedHerInstallKey(machine.machineId, agent)
            herProviderInstalls = herProviderInstalls + (key to sessionID)
            AppPrefs.set(HER_PROVIDER_INSTALLS_KEY, json.encodeToString(herProviderInstalls))
            justStartedHerInstalls[key] = sessionID
            if (res.hasSession()) heldSessions = listOf(res.session) + heldSessions.filter { it.sessionId != sessionID }
            sessionID
        } catch (e: CancellationException) {
            throw e
        } catch (e: Throwable) {
            report(e)
            null
        }
    }

    /** What a coding agent's sessions on m run with when the client names no model. */
    suspend fun setAgentDefaults(m: Local.Machine, d: Identity.AgentDefaults) {
        val api = api ?: return
        attempt {
            api.setAgentDefaults(m.machineId, d)
            refreshMachines()
        }
    }

    /** Turns a coding agent provider on or off on m. */
    suspend fun setAgentEnabled(m: Local.Machine, agent: String, enabled: Boolean) {
        val api = api ?: return
        attempt {
            api.setAgentEnabled(m.machineId, agent, enabled)
            refreshMachines()
        }
    }

    /** Updates the outbound network proxy for m (agent == "") or a specific provider exception on m. */
    suspend fun setNetworkProxy(m: Local.Machine, agent: String = "", config: Identity.NetworkProxyConfig): Boolean {
        val api = api ?: return false
        return attempt {
            api.setNetworkProxy(m.machineId, agent, config)
            refreshMachines()
        }
    }

    /** Adds a project (or again, to change it), as the person just asked. */
    suspend fun addProject(r: Local.AddProjectRequest) {
        signer.expect(Expectation.Types(setOf(SigningPreview.ADMIN_COMMAND)))
        api?.addProject(r)
        SessionChoices.forgetWorktree(r.machineId, r.projectId)
    }

    suspend fun createFolder(machine: String, parent: String, name: String, gitInit: Boolean) {
        signer.expect(Expectation.Types(setOf(SigningPreview.ADMIN_COMMAND)))
        api?.createFolder(machine, parent, name, gitInit)
    }

    suspend fun removeProject(machine: String, project: String) {
        signer.expect(Expectation.Types(setOf(SigningPreview.ADMIN_COMMAND)))
        api?.removeProject(machine, project)
        SessionChoices.forgetProjectChoices(machine, project)
    }

    suspend fun setProjectGroup(machine: String, group: Identity.SetProjectGroup) {
        signer.expect(Expectation.Types(setOf(SigningPreview.ADMIN_COMMAND)))
        api?.setProjectGroup(machine, group)
    }

    /** Adds p again, working another way (adding again changes it). A project is for every agent provider (docs/settings-environments.md §5.6). */
    suspend fun saveProject(p: Local.Project, workspace: Identity.Workspace) {
        addProject(
            Local.AddProjectRequest.newBuilder()
                .setMachineId(p.machineId)
                .setProjectId(p.projectId)
                .setPath(p.path)
                .setWorkspace(workspace)
                .setDefaultBaseRef(if (workspace == Identity.Workspace.WORKSPACE_IN_PLACE) "" else p.defaultBaseRef)
                .setDescription(p.description)
                .build(),
        )
    }

    /** A machine's tasks' worktrees (docs/settings-environments.md §5.7); cached, its last scan. */
    suspend fun workspaces(machine: String, cached: Boolean): ListWorkspacesResponse {
        val api = api ?: throw CancellationException()
        val res = api.workspaces(machine, cached)
        workspaceSnapshots = workspaceSnapshots + (machine to res)
        return res
    }

    /** The machine's latest background storage cleanup: from its watched status or its last scan, whichever is newer. */
    fun activeStorageCleanup(machine: String): StorageCleanupStatus? {
        val fromMachine = machines.firstOrNull { it.machineId == machine }?.status?.takeIf { it.hasStorageCleanup() }?.storageCleanup
        val fromSnap = workspaceSnapshots[machine]?.takeIf { it.hasCleanup() }?.cleanup
        return if (fromMachine != null && fromSnap != null) {
            if (fromMachine.updatedUnixMs >= fromSnap.updatedUnixMs) fromMachine else fromSnap
        } else {
            fromMachine ?: fromSnap
        }
    }

    /**
     * Releases worktrees, or starts a cleanup the machine runs in the background (asyncCleanup, or compactData for its
     * caches and logs), the page's last scan kept up to date at once: the rows released go, or the cleanup shows started.
     */
    suspend fun releaseWorkspaces(
        machine: String,
        ws: List<Workspace>,
        force: Boolean = false,
        compactData: Boolean = false,
        allowUnverified: Boolean = false,
        asyncCleanup: Boolean = false,
    ) {
        val api = api ?: return
        val prev = workspaceSnapshots[machine]
        if (asyncCleanup || compactData) {
            if (prev != null) {
                val now = System.currentTimeMillis()
                val started = StorageCleanupStatus.newBuilder().setJobId("optimistic-$now")
                    .setPhase(if (ws.isEmpty() && compactData) StorageCleanupPhase.STORAGE_CLEANUP_PHASE_COMPACTING_DATA else StorageCleanupPhase.STORAGE_CLEANUP_PHASE_RELEASING_WORKTREES)
                    .setTotalWorktrees(ws.size).setTargetBytes(ws.sumOf { it.sizeBytes } + if (compactData && prev.hasData()) prev.data.reclaimableBytes else 0)
                    .setUpdatedUnixMs(now).build()
                workspaceSnapshots = workspaceSnapshots + (machine to prev.toBuilder().setCleanup(started).build())
            }
            if (!attempt {
                    val res = api.releaseWorkspaces(machine, ws.map { it.sessionId }, force, compactData, async = true, allowUnverified = allowUnverified)
                    if (res.hasCleanup()) {
                        workspaceSnapshots[machine]?.let { workspaceSnapshots = workspaceSnapshots + (machine to it.toBuilder().setCleanup(res.cleanup).build()) }
                        if (!storageCleanupIsActive(res.cleanup)) runCatching { workspaces(machine, cached = true) }
                    } else {
                        // An older Hermesh there released them at once, without a cleanup to follow.
                        runCatching { workspaces(machine, cached = true) }
                        announceRelease(res, ws)
                    }
                }
            ) {
                prev?.let { workspaceSnapshots = workspaceSnapshots + (machine to it) }
            }
            return
        }
        // A few released at once: their rows go now.
        if (prev != null && ws.isNotEmpty()) {
            val ids = ws.map { it.sessionId }.toSet()
            val freed = prev.workspacesList.filter { it.sessionId in ids }.sumOf { it.sizeBytes }
            val b = prev.toBuilder().clearWorkspaces().addAllWorkspaces(prev.workspacesList.filter { it.sessionId !in ids })
            if (prev.diskFreeBytes > 0) b.diskFreeBytes = prev.diskFreeBytes + freed
            workspaceSnapshots = workspaceSnapshots + (machine to b.build())
        }
        if (!attempt {
                val res = api.releaseWorkspaces(machine, ws.map { it.sessionId }, force, allowUnverified = allowUnverified)
                runCatching { workspaces(machine, cached = true) }
                announceRelease(res, ws)
            }
        ) {
            prev?.let { workspaceSnapshots = workspaceSnapshots + (machine to it) }
        }
    }

    /** Stops the machine's background storage cleanup. */
    suspend fun cancelStorageCleanup(machine: String) {
        val api = api ?: return
        attempt {
            val res = api.releaseWorkspaces(machine, emptyList(), cancel = true)
            if (res.hasCleanup()) workspaceSnapshots[machine]?.let { workspaceSnapshots = workspaceSnapshots + (machine to it.toBuilder().setCleanup(res.cleanup).build()) }
            runCatching { workspaces(machine, cached = true) }
        }
    }

    /** How a release went: one by its task's name, more by their number, what was freed of caches, and those kept. */
    private fun announceRelease(res: Machine.ReleaseWorkspacesResponse, ws: List<Workspace>) {
        val done = res.resultsList.count { it.released }
        val kept = res.resultsCount - done
        if (done == 1 && ws.size == 1) show(L("Released the local worktree of “%@”.", ws[0].title))
        else if (done > 0) show(L("Released %lld worktrees", done))
        if (res.freedDataBytes > 0) show(L("Freed %@ from database and caches.", byteText(res.freedDataBytes)))
        if (res.dataError.isNotEmpty()) show(res.dataError)
        if (kept > 0) show(L("%lld worktrees changed and were kept", kept))
    }

    suspend fun setWorkspacePolicy(machine: String, autoRelease: Boolean) {
        val api = api ?: return
        attempt { api.setWorkspacePolicy(machine, autoRelease) }
    }

    suspend fun setScreenPolicy(machine: String, enabled: Boolean) {
        val api = api ?: return
        attempt { api.setScreenPolicy(machine, enabled) }
    }

    /** Opens Remote Desktop to m once the owner confirmed they hold the phone, or explains why m can't show its screen yet. */
    fun openRemoteDesktop(m: Local.Machine) {
        if (m.local || !m.online) return
        val s = m.status.screen
        if (s.off) return show(L("Remote Desktop is turned off on “%@”. Turn it on in Environment Settings.", m.machineName))
        if (s.error == "consent") return show(L("“%@” is waiting for desktop permission at its screen (or run “hermeshd screen allow”).", m.machineName))
        val linux = m.status.platform.startsWith("linux/")
        if (api?.live == null) {
            activeScreen = ScreenSession(m.machineId, m.machineName, linux, synthetic = true)
            return
        }
        scope.launch {
            if (!holdsOwnerKey() || !Authentication.confirm(L("Control %@", m.machineName))) return@launch
            activeScreen = ScreenSession(m.machineId, m.machineName, linux)
        }
    }

    suspend fun rename(m: Local.Machine, name: String) {
        val api = api ?: return
        signer.expect(Expectation.Types(setOf(SigningPreview.ADMIN_COMMAND)))
        attempt {
            api.renameMachine(m.machineId, name)
            refreshMachines()
        }
    }

    /** eraseHer: Her's data there is erased first, signed; the owner chose it in the dialog, so verification asks at once. */
    suspend fun remove(m: Local.Machine, eraseHer: Boolean) {
        val api = api ?: return
        if (eraseHer) signer.expect(Expectation.Types(setOf(SigningPreview.ADMIN_COMMAND)))
        attempt {
            api.removeMachine(m.machineId, eraseHer)
            refreshMachines()
            show(L("Removed “%@”", m.machineName))
            if (path.lastOrNull() == Route.Machine(m.machineId)) path = path.dropLast(1)
        }
    }

    /** Turns Her on or off on a machine (SetHer, docs/her-server.md §5.6 / §9.2). Called from a sheet or after a confirmation, so verification asks at once. */
    suspend fun setHer(m: Local.Machine, enabled: Boolean, erase: Boolean = false): Boolean {
        val api = api ?: return false
        signer.expect(Expectation.Types(if (enabled) setOf(SigningPreview.ADMIN_COMMAND, SigningPreview.GRANT) else setOf(SigningPreview.ADMIN_COMMAND)))
        val r = Local.SetHerRequest.newBuilder().setMachineId(m.machineId).setEnabled(enabled).setErase(erase).build()
        return attempt { api.call("SetHer", r, Local.SetHerResponse.parser(), signingTimeout) }
    }

    /** Erases Her's data on a machine where she is off (SetHer off with erase, docs/her-server.md §5.6). */
    suspend fun eraseHer(m: Local.Machine): Boolean = setHer(m, enabled = false, erase = true)

    /** Check Again: that machine looks at its coding agents now. */
    suspend fun recheck(machine: String) {
        val api = api ?: return
        attempt {
            api.checkAgents(machine)
            refreshMachines()
        }
    }

    /**
     * When a page showing updates has that machine look up its providers' latest releases: once it opens, and
     * again when the machine knows none (it restarted while the page is open).
     */
    fun releasesStamp(machine: String): String {
        val m = machines.firstOrNull { it.machineId == machine }?.takeIf { it.online } ?: return ""
        return if (m.status.providerMaintenanceList.any { it.targetVersion.isNotEmpty() }) "known" else "unknown"
    }

    /** That machine looks up its providers' latest releases, for a page showing updates: never in the background. */
    suspend fun lookUpReleases(machine: String) {
        val api = api ?: return
        runCatching {
            api.checkAgents(machine, updates = true)
            refreshMachines()
        }
    }

    /** Refreshes account rate limits on each online machine when Limits opens; stale cached limits stay visible while fresh ones arrive over Watch. */
    suspend fun refreshLimits() {
        val api = api ?: return
        val ids = machines.filter { it.online }.map { it.machineId }
        if (ids.isEmpty()) return
        coroutineScope { ids.map { id -> async { runCatching { api.checkAgents(id, limits = true) } } }.awaitAll() }
        runCatching { api.machines() }.getOrNull()?.let { machines = it }
    }

    /** A machine looks for its coding agents when asked: a page that needs them asks those with none listed (just joined, or just restarted). */
    suspend fun recheckUnlisted() {
        for (m in machines) if (m.online && m.status.agentsCount == 0) recheck(m.machineId)
    }

    suspend fun removeDevice(d: Local.Device, eraseHer: Boolean = false) {
        val api = api ?: return
        attempt {
            api.removeDevice(d.keyId, eraseHer)
            devices = runCatching { api.devices() }.getOrNull() ?: devices
            refreshMachines()
            show(L("Removed “%@”", d.label))
            if (path.lastOrNull() == Route.Machine(d.machineId)) path = path.dropLast(1)
        }
    }

    /** Signs this phone out without giving up its management key: notifications and connections stop until SignIn. */
    suspend fun signOut() {
        val api = api ?: return
        attempt {
            api.signOut()
            ownerGone(keepOwnerPrefs = true)
        }
    }

    /**
     * Leaves the owner after this phone was removed, or lost its key: forgets it, and the owner role has the signer
     * delete its key.
     */
    suspend fun leave() {
        val api = api ?: return
        attempt {
            // Without its key this phone can't wait to be removed first: it joins again with a new one.
            api.leave(forceLocal = !status.removed)
            ownerGone()
        }
    }

    /** This phone belongs to no active owner now (signed out, left, or erased): the world goes, and onboarding shows. */
    private suspend fun ownerGone(keepOwnerPrefs: Boolean = false) {
        if (leaving) return
        leaving = true
        try {
            background()
            forgetWorld(keepOwnerPrefs)
            sheet = null
            active = true // still in front: the core serves the onboarding
            coreResumed()
            refreshStatus()
            phase = Phase.Onboarding
        } finally {
            leaving = false
        }
    }

    // Erasing everything (docs/erase-everything.md)

    /** What erasing everything would reach now (and, on the official service, the account's email to type); with an erase id, how it stands. */
    suspend fun eraseStatus(eraseID: String = ""): Local.EraseStatusResponse {
        val api = api ?: throw CancellationException()
        return api.eraseStatus(eraseID)
    }

    /** Signs the erase order and hands it to the server: from now on every device, machine and agent erases itself as it hears. */
    suspend fun eraseEverything(): String {
        val api = api ?: throw CancellationException()
        signer.expect(Expectation.Types(setOf(SigningPreview.ERASE_ORDER)))
        erasing = true
        try {
            return api.eraseEverything()
        } catch (e: Throwable) {
            erasing = false
            throw e
        }
    }

    /** This phone erases itself, last, and the first run shows. */
    suspend fun finishErase() {
        api?.finishErase()
        ownerGone()
        erasing = false
    }

    /** Waits until the core listens again after a pause (at once while it does). */
    suspend fun coreReady() = suspendCancellableCoroutine { k -> Core.whenReady { k.resume(Unit) } }

    /** Resumes the core and waits until it listens. */
    suspend fun coreResumed() = suspendCancellableCoroutine { k -> Core.resume { k.resume(Unit) } }

    /** Runs an action, its error reported: whether it went through. */
    private suspend inline fun attempt(body: () -> Unit): Boolean = try {
        body()
        true
    } catch (e: CancellationException) {
        throw e
    } catch (e: Throwable) {
        report(e)
        false
    }

    // Moving a session to another machine (SessionMigration.swift)

    fun preflightMigration(session: Session, targetMachineID: String): MigrationPreflight {
        val src = machines.firstOrNull { it.machineId == session.machineId }
        val dst = machines.firstOrNull { it.machineId == targetMachineID }
        return evaluateMigrationTarget(session, dst, src, projects)
    }

    fun migrationBlockedMessage(reason: MigrationBlockReason, targetName: String): String = when (reason) {
        MigrationBlockReason.TargetOffline, MigrationBlockReason.SourceOffline, MigrationBlockReason.TargetPaused -> L("“%@” is offline", targetName)
        is MigrationBlockReason.ProjectMissing -> L("“%@” doesn’t have this project", targetName)
        MigrationBlockReason.NoReadyAgent -> L("No available agent on “%@”", targetName)
        MigrationBlockReason.HerUnsupported -> L("Her conversations can’t be moved yet")
        MigrationBlockReason.ScratchUnsupported -> L("Sessions without a project can’t be moved yet")
        MigrationBlockReason.SourceArchived -> L("Unarchive the session to move it")
        MigrationBlockReason.TargetOutdated, MigrationBlockReason.TargetNoGit -> L("Update Hermesh on “%@” to move tasks", targetName)
        MigrationBlockReason.TargetDiskLow -> L("Not enough free space on “%@”", targetName)
    }

    fun migrationShortReason(preflight: MigrationPreflight): String? {
        val reason = (preflight as? MigrationPreflight.Blocked)?.reason ?: return null
        return when (reason) {
            is MigrationBlockReason.ProjectMissing -> L("No project")
            MigrationBlockReason.NoReadyAgent -> L("No agent")
            MigrationBlockReason.TargetDiskLow -> L("Low disk")
            MigrationBlockReason.TargetOutdated, MigrationBlockReason.TargetNoGit -> L("Needs update")
            MigrationBlockReason.TargetPaused -> L("Paused")
            MigrationBlockReason.ScratchUnsupported -> L("Requires project")
            MigrationBlockReason.SourceOffline, MigrationBlockReason.TargetOffline -> L("Offline")
            MigrationBlockReason.HerUnsupported, MigrationBlockReason.SourceArchived -> null
        }
    }

    fun requestMigrateSession(session: Session, targetMachineID: String) {
        val pre = preflightMigration(session, targetMachineID)
        if (pre == MigrationPreflight.Same) return
        if (pre is MigrationPreflight.Blocked) {
            Haptic.WARNING.play()
            show(migrationBlockedMessage(pre.reason, machineName(targetMachineID)))
            return
        }
        Haptic.ARMED.play()
        // Clear any stale decision from an earlier attempt when opening a fresh confirmation sheet.
        migrations[session.sessionId]?.let { if (!it.phase.isActive) setMigration(session.sessionId, it.copy(decision = null)) }
        sheet = SheetKind.MigrateSession(session.sessionId, targetMachineID)
    }

    private fun setMigration(srcID: String, job: SessionMigrationJob?) {
        migrations = if (job == null) migrations - srcID else migrations + (srcID to job)
    }

    private inline fun updateMigration(srcID: String, change: (SessionMigrationJob) -> SessionMigrationJob) {
        migrations[srcID]?.let { setMigration(srcID, change(it)) }
    }

    fun startSessionMigration(params: StartSessionMigrationParams) {
        val api = api ?: return
        val srcID = params.session.sessionId
        val targetName = machineName(params.targetMachineID)
        migrationClearTasks.remove(srcID)?.cancel()
        migrationTasks.remove(srcID)?.cancel()
        collapsed = collapsed - "machine:${params.targetMachineID}"

        val initialPhase = if (params.runningPolicy == Local.MigrationRunningPolicy.MIGRATION_RUNNING_POLICY_WAIT_TURN_END) {
            SessionMigrationJob.Phase.WAITING
        } else {
            SessionMigrationJob.Phase.PREPARING
        }
        setMigration(
            srcID,
            SessionMigrationJob(
                migrationID = "local-${UUID.randomUUID().toString().take(8)}",
                sourceSessionID = srcID,
                targetMachineID = params.targetMachineID,
                targetMachineName = targetName,
                targetProjectID = params.targetProjectID,
                targetModel = params.targetModel,
                runningPolicy = params.runningPolicy,
                excludePaths = params.excludePaths,
                allowLargeTransfer = params.allowLargeTransfer,
                queuedPrompt = params.queuedPrompt,
                phase = initialPhase,
            ),
        )
        val req = Local.MigrateSessionRequest.newBuilder()
            .setSourceSessionId(srcID)
            .setTargetMachineId(params.targetMachineID)
            .setTargetProjectId(params.targetProjectID)
            .apply { params.targetModel?.let { setTargetModel(it) } }
            .setRunningPolicy(params.runningPolicy)
            .addAllExcludePaths(params.excludePaths)
            .setAllowLargeTransfer(params.allowLargeTransfer)
            .setMobileInitiator(true)
            .setQueuedPrompt(params.queuedPrompt)
            .build()

        migrationTasks[srcID] = scope.launch {
            try {
                api.migrateSession(req).collect { prog ->
                    if (prog.migrationId.isNotEmpty()) updateMigration(srcID) { it.copy(migrationID = prog.migrationId) }
                    when (prog.phase) {
                        Local.MigrationPhase.MIGRATION_PHASE_NEEDS_DECISION -> {
                            updateMigration(srcID) { it.copy(decision = if (prog.hasDecision()) prog.decision else null, phase = SessionMigrationJob.Phase.CANCELLED) }
                            sheet = SheetKind.MigrateSession(srcID, params.targetMachineID)
                            throw StopMigration
                        }
                        Local.MigrationPhase.MIGRATION_PHASE_COMPLETED -> {
                            val newID = prog.newSessionId
                            updateMigration(srcID) {
                                it.copy(
                                    phase = SessionMigrationJob.Phase.COMPLETED,
                                    newSessionID = newID,
                                    bytesTransferred = maxOf(prog.bytesTransferred, it.bytesTransferred),
                                    bytesTotal = maxOf(prog.bytesTotal, 1),
                                )
                            }
                            Haptic.SUCCESS.play()
                            show(prog.warning.ifEmpty { L("Continued on “%@”", targetName) })
                            if (newID.isNotEmpty()) openMigratedSession(srcID, newID)
                            scheduleMigrationCleanup(srcID)
                            throw StopMigration
                        }
                        Local.MigrationPhase.MIGRATION_PHASE_CANCELLED -> {
                            updateMigration(srcID) { it.copy(phase = SessionMigrationJob.Phase.CANCELLED) }
                            scheduleMigrationCleanup(srcID)
                            throw StopMigration
                        }
                        Local.MigrationPhase.MIGRATION_PHASE_FAILED -> {
                            updateMigration(srcID) { it.copy(phase = SessionMigrationJob.Phase.FAILED, error = prog.error) }
                            Haptic.ERROR.play()
                            throw StopMigration
                        }
                        Local.MigrationPhase.MIGRATION_PHASE_WAITING_TURN -> progress(srcID, SessionMigrationJob.Phase.WAITING, prog)
                        Local.MigrationPhase.MIGRATION_PHASE_PREPARING -> progress(srcID, SessionMigrationJob.Phase.PREPARING, prog)
                        Local.MigrationPhase.MIGRATION_PHASE_TRANSFERRING -> progress(srcID, SessionMigrationJob.Phase.TRANSFERRING, prog)
                        Local.MigrationPhase.MIGRATION_PHASE_RESTORING -> progress(srcID, SessionMigrationJob.Phase.RESTORING, prog)
                        Local.MigrationPhase.MIGRATION_PHASE_FINALIZING -> progress(srcID, SessionMigrationJob.Phase.FINALIZING, prog)
                        else -> {}
                    }
                }
            } catch (_: StopMigration) {
            } catch (e: CancellationException) {
                throw e
            } catch (e: Throwable) {
                updateMigration(srcID) { it.copy(phase = SessionMigrationJob.Phase.FAILED, error = (e as? APIError)?.message ?: e.message ?: e.toString()) }
                Haptic.ERROR.play()
            }
        }
    }

    /** Leaves a migration's progress stream once it reached its end. */
    private object StopMigration : Exception() {
        private fun readResolve(): Any = StopMigration
    }

    private fun progress(srcID: String, phase: SessionMigrationJob.Phase, prog: Local.MigrateSessionProgress) = updateMigration(srcID) {
        it.copy(
            phase = phase,
            bytesTransferred = prog.bytesTransferred,
            bytesTotal = maxOf(prog.bytesTotal, 1),
            newSessionID = prog.newSessionId.ifEmpty { it.newSessionID },
        )
    }

    private fun scheduleMigrationCleanup(srcID: String) {
        migrationClearTasks.remove(srcID)?.cancel()
        migrationClearTasks[srcID] = scope.launch {
            delay(2500)
            setMigration(srcID, null)
            migrationClearTasks.remove(srcID)
        }
    }

    fun cancelSessionMigration(sourceSessionID: String) {
        val job = migrations[sourceSessionID] ?: return
        val migID = job.migrationID
        migrationTasks.remove(sourceSessionID)?.cancel()
        updateMigration(sourceSessionID) { it.copy(phase = SessionMigrationJob.Phase.CANCELLED) }
        scheduleMigrationCleanup(sourceSessionID)
        val api = api ?: return
        if (migID.isEmpty() || migID.startsWith("local-")) return
        scope.launch { runCatching { api.cancelSessionMigration(migID) } }
    }

    fun retrySessionMigration(sourceSessionID: String) {
        val job = migrations[sourceSessionID] ?: return
        val s = session(sourceSessionID) ?: return
        startSessionMigration(
            StartSessionMigrationParams(
                session = s,
                targetMachineID = job.targetMachineID,
                targetProjectID = job.targetProjectID,
                targetModel = job.targetModel,
                runningPolicy = job.runningPolicy,
                excludePaths = job.excludePaths,
                allowLargeTransfer = job.allowLargeTransfer,
                queuedPrompt = job.queuedPrompt,
            ),
        )
    }

    fun dismissSessionMigration(sourceSessionID: String) {
        migrationClearTasks.remove(sourceSessionID)?.cancel()
        setMigration(sourceSessionID, null)
    }

    fun openMigratedSession(sourceSessionID: String, newSessionID: String) {
        hideKeyboard()
        accountPresented = false
        inspectSessionsGit(listOf(newSessionID))
        if (drawerOpen) return open(Root.Session(newSessionID))
        if (path.lastOrNull() == Route.Session(sourceSessionID)) {
            path = path.dropLast(1) + Route.Session(newSessionID)
            return
        }
        if (path.isEmpty() && root == Root.Session(sourceSessionID)) return open(Root.Session(newSessionID))
        openSession(newSessionID)
    }

    companion object {
        /** The one model: the app's window and its notification handling share it. */
        val shared: AppModel by lazy { AppModel() }

        private const val ARCHIVE_UNDO_GRACE_SECONDS = 6
        private const val HER_PROVIDER_INSTALLS_KEY = "hermesh.herProviderInstalls.v1"

        fun friendlyErrorText(raw: String): String {
            if (!raw.startsWith("workspace kept:")) return raw
            val open = raw.lastIndexOf('(')
            val close = raw.lastIndexOf(')')
            if (open in 0 until close) {
                var path = raw.substring(open + 1, close).trim()
                for (prefix in listOf("!! ", "?? ")) if (path.startsWith(prefix)) path = path.removePrefix(prefix)
                if (path.isNotEmpty()) {
                    return L("The environment kept this task’s worktree to protect local files (%@). Update Hermesh on that environment to archive without releasing the worktree.", path)
                }
            }
            return L("The environment kept this task’s worktree to protect local changes or files. Update Hermesh on that environment to archive without releasing the worktree.")
        }
    }
}

/** list with each changed item (by key) replaced where it was or added, and those removed dropped. */
private fun <T> upsert(list: List<T>, changed: List<T>, removed: List<String>, key: (T) -> String): List<T> {
    if (changed.isEmpty() && removed.isEmpty()) return list
    val gone = removed.toSet()
    val out = list.filter { key(it) !in gone }.toMutableList()
    val at = HashMap<String, Int>()
    out.forEachIndexed { i, x -> at[key(x)] = i }
    for (c in changed) {
        val i = at[key(c)]
        if (i != null) out[i] = c else {
            at[key(c)] = out.size
            out.add(c)
        }
    }
    return out
}

sealed class SessionDropHighlight {
    data class RowSlot(val sectionID: String, val rowID: String, val after: Boolean) : SessionDropHighlight()
    data object PinHeader : SessionDropHighlight()
    data class MachineSection(val machineID: String, val allowed: Boolean) : SessionDropHighlight()
    data class MachinePill(val machineID: String, val allowed: Boolean) : SessionDropHighlight()
}

data class SessionMigrationJob(
    val migrationID: String,
    val sourceSessionID: String,
    val targetMachineID: String,
    val targetMachineName: String,
    val targetProjectID: String = "",
    val targetModel: ModelSelection? = null,
    val runningPolicy: Local.MigrationRunningPolicy = Local.MigrationRunningPolicy.MIGRATION_RUNNING_POLICY_UNSPECIFIED,
    val excludePaths: List<String> = emptyList(),
    val allowLargeTransfer: Boolean = false,
    val queuedPrompt: String = "",
    val phase: Phase = Phase.PREPARING,
    val bytesTransferred: Long = 0,
    val bytesTotal: Long = 1,
    val newSessionID: String = "",
    val error: String = "",
    val decision: Local.MigrationDecision? = null,
) {
    enum class Phase {
        WAITING, PREPARING, TRANSFERRING, RESTORING, FINALIZING, COMPLETED, CANCELLED, FAILED;

        val isActive: Boolean get() = this in setOf(WAITING, PREPARING, TRANSFERRING, RESTORING, FINALIZING)
    }
}

data class StartSessionMigrationParams(
    val session: Session,
    val targetMachineID: String,
    val targetProjectID: String = "",
    val targetModel: ModelSelection? = null,
    val runningPolicy: Local.MigrationRunningPolicy = Local.MigrationRunningPolicy.MIGRATION_RUNNING_POLICY_UNSPECIFIED,
    val excludePaths: List<String> = emptyList(),
    val allowLargeTransfer: Boolean = false,
    val queuedPrompt: String = "",
)
