package io.hermesh.android.session

import androidx.compose.animation.AnimatedVisibility
import androidx.compose.animation.core.tween
import androidx.compose.animation.fadeIn
import androidx.compose.animation.fadeOut
import androidx.compose.animation.slideInVertically
import androidx.compose.animation.slideOutVertically
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.horizontalScroll
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.WindowInsets
import androidx.compose.foundation.layout.asPaddingValues
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.imePadding
import androidx.compose.foundation.layout.navigationBars
import androidx.compose.foundation.layout.navigationBarsPadding
import androidx.compose.foundation.layout.offset
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.statusBars
import androidx.compose.foundation.layout.widthIn
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.LazyListState
import androidx.compose.foundation.lazy.rememberLazyListState
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.text.BasicTextField
import androidx.compose.runtime.Composable
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.DisposableEffect
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.derivedStateOf
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.mutableStateMapOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.runtime.snapshotFlow
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.alpha
import androidx.compose.ui.draw.clip
import androidx.compose.ui.draw.shadow
import androidx.compose.ui.focus.FocusRequester
import androidx.compose.ui.focus.focusRequester
import androidx.compose.ui.focus.onFocusChanged
import androidx.compose.ui.graphics.Brush
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.SolidColor
import androidx.compose.ui.layout.ContentScale
import androidx.compose.ui.layout.onSizeChanged
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.platform.LocalUriHandler
import androidx.compose.ui.platform.UriHandler
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.TextRange
import androidx.compose.ui.text.input.TextFieldValue
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.lifecycle.Lifecycle
import androidx.lifecycle.LifecycleEventObserver
import androidx.lifecycle.compose.LocalLifecycleOwner
import hermesh.local.v1.Local
import hermesh.session.v1.SessionOuterClass.DispatchIntent
import hermesh.session.v1.SessionOuterClass.FailureKind
import hermesh.session.v1.SessionOuterClass.ForkSessionRequest
import hermesh.session.v1.SessionOuterClass.MessageProposal
import hermesh.session.v1.SessionOuterClass.ModelSelection
import hermesh.session.v1.SessionOuterClass.ProviderInstance
import hermesh.session.v1.SessionOuterClass.ResolveProposalRequest
import hermesh.session.v1.SessionOuterClass.SessionStatus
import hermesh.session.v1.SessionOuterClass.UpdateProposalRequest
import hermesh.session.v1.SessionOuterClass.UpdateSessionRequest
import io.hermesh.android.AppModel
import io.hermesh.android.GroupAbility
import io.hermesh.android.Haptic
import io.hermesh.android.LocalModel
import io.hermesh.android.Route
import io.hermesh.android.SheetKind
import io.hermesh.android.can
import io.hermesh.android.canShare
import io.hermesh.android.defaultMembers
import io.hermesh.android.dropShare
import io.hermesh.android.faces
import io.hermesh.android.forkSession
import io.hermesh.android.hideKeyboard
import io.hermesh.android.leaveSession
import io.hermesh.android.links.hasRemoteDesktop
import io.hermesh.android.main.MenuButton
import io.hermesh.android.main.SessionDialogs
import io.hermesh.android.main.continueOnItems
import io.hermesh.android.main.sessionActions
import io.hermesh.android.person
import io.hermesh.android.quotesSendAlone
import io.hermesh.android.resolveProposal
import io.hermesh.android.runCommand
import io.hermesh.android.sharedSession
import io.hermesh.android.ui.ActivityIndicator
import io.hermesh.android.ui.AgentLogo
import io.hermesh.android.ui.Alert
import io.hermesh.android.ui.AlertButton
import io.hermesh.android.ui.BarButton
import io.hermesh.android.ui.BarHeight
import io.hermesh.android.ui.Capsule
import io.hermesh.android.ui.ConfirmAnchor
import io.hermesh.android.ui.ContextMenu
import io.hermesh.android.ui.EnvironmentStatusDot
import io.hermesh.android.ui.LocalNav
import io.hermesh.android.ui.MarkMotion
import io.hermesh.android.ui.MenuItem
import io.hermesh.android.ui.MovingMark
import io.hermesh.android.ui.PageLoader
import io.hermesh.android.ui.PresentedSheet
import io.hermesh.android.ui.PullDownMenu
import io.hermesh.android.ui.Rounded
import io.hermesh.android.ui.Sym
import io.hermesh.android.ui.SyncLine
import io.hermesh.android.ui.T
import io.hermesh.android.ui.Type
import io.hermesh.android.ui.colors
import io.hermesh.android.ui.confirmAnchor
import io.hermesh.android.ui.environmentState
import io.hermesh.android.ui.glass
import io.hermesh.android.ui.medium
import io.hermesh.android.ui.menuGroups
import io.hermesh.android.ui.monospaced
import io.hermesh.android.ui.reduceMotion
import io.hermesh.android.ui.semibold
import io.hermesh.android.ui.tap
import io.hermesh.android.updateProposal
import io.hermesh.android.updateSession
import io.hermesh.kit.L
import io.hermesh.sessions.EnvironmentConnectionState
import io.hermesh.sessions.HER_AGENT
import io.hermesh.sessions.SectionNewTarget
import io.hermesh.sessions.Session
import io.hermesh.sessions.Step
import io.hermesh.sessions.TranscriptItem
import io.hermesh.sessions.agentTitle
import io.hermesh.sessions.canPublish
import io.hermesh.sessions.displayTitle
import io.hermesh.sessions.failedWorkspaceSwitch
import io.hermesh.sessions.isFailed
import io.hermesh.sessions.isHerConversation
import io.hermesh.sessions.isSessionImage
import io.hermesh.sessions.modelEntry
import io.hermesh.sessions.pendingQuestion
import io.hermesh.sessions.pendingRequest
import io.hermesh.sessions.providerInstance
import io.hermesh.sessions.queuedRuns
import io.hermesh.sessions.reasoningOf
import io.hermesh.sessions.sessionFailure
import io.hermesh.sessions.sessionQuestion
import io.hermesh.sessions.sideChatUnread
import io.hermesh.sessions.sideCommand
import io.hermesh.sessions.windowTodoSteps
import kotlinx.coroutines.launch

// A port of SessionPage.swift's view: a session's conversation over its composer, the bar with its title over it,
// and (SessionNewView.kt) a new session's ask. The state is SessionPageState.kt.

/** A new session's page, from the menu's New or a section's +. */
@Composable
fun SessionPage(target: SectionNewTarget) = SessionPageHost("", isRoot = true, askedTarget = target)

/** A session's page; Her's conversations open as hers. */
@Composable
fun SessionOrHerPage(id: String, isRoot: Boolean) = SessionPageHost(id, isRoot, SectionNewTarget())

/** How far the end may be from view and still count as at it, and how far before the button back to it shows. */
private val END_THRESHOLD = 64.dp

@Composable
private fun SessionPageHost(sessionID: String, isRoot: Boolean, askedTarget: SectionNewTarget) {
    val model = LocalModel.current
    val scope = rememberCoroutineScope()
    val st = remember(sessionID, askedTarget) { SessionPageState(model, sessionID, isRoot, askedTarget, scope) }

    LaunchedEffect(st) { st.start() }
    LaunchedEffect(st.draftKey) { st.loadDraftIfNeeded(st.draftKey) }
    // Machines arriving after a new session's page opened with none: it picks again.
    LaunchedEffect(model.machines.isEmpty()) {
        if (model.machines.isNotEmpty() && st.isNew && st.machineID.isEmpty() && st.starting == null && !st.fresh.userPickedWho) st.start()
    }
    LaunchedEffect(st.isNew, st.who, st.effectiveMachineID) { st.syncHerModeIfNeeded() }
    // Following while not paused in the background (quick app switches stay live).
    LaunchedEffect(st, model.isBackgroundPaused) { if (!st.isNew && !model.isBackgroundPaused) st.followSession() }
    LaunchedEffect(st.reachable) {
        if (st.reachable) st.earlierBlockedOffline = false
        if (st.reachable && !st.following) st.wakeRetry()
    }
    // What the models to choose from depend on: an updated CLI may offer others.
    val agents = st.machine?.status?.agentsList
    val agentsKey = remember(agents) {
        agents?.joinToString(",") { a ->
            "${a.name}:${a.available}:${a.loggedIn}:${a.disabled}:${a.version}:${a.modelsList.joinToString(" ") { "${it.id}=${it.effortsList.joinToString("/")}" }}"
        } ?: ""
    }
    LaunchedEffect(st.effectiveMachineID, st.effectiveProjectID, agentsKey) { st.loadProviders() }
    LaunchedEffect(st.machineID, st.projectID, st.isNew) { st.loadBranches() }
    LaunchedEffect(st.groupKey) {
        st.groupRepos = st.groupProject?.defaultMembers ?: emptyList()
        st.loadGroupBranches()
    }
    LaunchedEffect(model.projects) {
        io.hermesh.android.SessionChoices.keepProjects(model.projects, model.machines)
        if (st.isNew) {
            val pr = model.projects.firstOrNull { it.machineId == st.machineID && it.projectId == st.projectID }
            if (pr != null) {
                val want = io.hermesh.sessions.projectWorktree(pr, io.hermesh.android.SessionChoices.worktree(st.machineID, st.projectID))
                if (st.place.worktree != want) st.place = st.place.copy(worktree = want)
            }
        }
    }
    LaunchedEffect(model.addedProject) {
        val added = model.addedProject ?: return@LaunchedEffect
        if (added.machineID != st.machineID) return@LaunchedEffect
        st.selectProject(added.projectID)
        st.place = SessionPlace(worktree = added.worktree)
        model.addedProject = null
    }
    // Again at each change of what it follows (iOS's quotingState): the agent, whether quotes go, the items, the quotes.
    val canQuote = !st.isNew && st.currentSession?.status != SessionStatus.SESSION_STATUS_ARCHIVED &&
        st.machine?.status?.abilitiesList?.contains("session_quotes") == true
    val quotingState = listOf(st.agentLabel, "$canQuote", "${st.hasSide}", "${st.activeProjection?.itemsCount ?: 0}") + st.quotes.map { "${it.ref}\u0000${it.mark}\u0000${it.text}" }
    LaunchedEffect(quotingState) { st.syncQuoting() }
    LaunchedEffect(model.path) { st.focused = false }
    // What the page holds of the session is kept as it goes away, and as the app goes to the background.
    val lifecycle = LocalLifecycleOwner.current.lifecycle
    DisposableEffect(st, lifecycle) {
        fun keep() {
            val p = st.projection
            if (st.canKeepConversation && p != null && p.session.sessionId == st.sessionID) model.conversations.keep(st.sessionID, p)
        }
        val obs = LifecycleEventObserver { _, e -> if (e == Lifecycle.Event.ON_STOP) keep() }
        lifecycle.addObserver(obs)
        onDispose {
            lifecycle.removeObserver(obs)
            keep()
        }
    }

    // Whose session this is, while another owner shares it with this one.
    val sharerNow = if (st.isNew) null else model.sharedSession(sessionID)?.let { io.hermesh.android.personName(it.sharer) }
    LaunchedEffect(sharerNow) {
        val was = st.sharer
        if (sharerNow != null) {
            st.sharer = sharerNow
        } else if (was != null && model.droppingShare != sessionID) {
            // Its owner stopped sharing it while it was open; leaving it here is no news (SharedGoneView).
            st.projection = null
            model.conversations.forget(sessionID)
            model.drafts.forget(sessionID)
            model.sessionFiles.forget(sessionID)
            st.sharerGone = was
        }
    }

    val starting = st.starting
    val shown = st.displaySession
    val gone = st.sharerGone
    when {
        gone != null -> SessionScaffold(st, null) { pad -> Box(Modifier.padding(pad)) { SharedGoneView(gone) { model.leaveSession(sessionID) } } }
        st.isNew && starting != null -> StartingPage(st, starting)
        st.isNew -> NewSessionPage(st)
        shown != null && shown.isHerConversation -> io.hermesh.android.her.HerConversationPage(shown.sessionId, isRoot)
        shown != null -> SessionConversation(st, shown)
        else -> SessionScaffold(st, null) { _ -> PageLoader(L("Reading the session…"), bare = true, modifier = Modifier.fillMaxSize()) }
    }

    PresentedSheet(st.pickingModel, { st.pickingModel = false; st.pickingContinuation = false }, id = "model-sheet") {
        ModelSheet(st) { st.pickingModel = false; st.pickingContinuation = false }
    }
    val pickers = rememberAttachPickers(st)
    PresentedSheet(st.attaching, { st.attaching = false }, height = io.hermesh.android.ui.SheetHeight.FITTED) { AttachSheet(st, pickers) }
    PresentedSheet(st.pickingBranch && st.branches != null, { st.pickingBranch = false }, id = "branch-sheet") {
        st.branches?.let { b -> BranchSheet(st, b) { st.pickingBranch = false } }
    }
    if (st.sessionID.isNotEmpty()) SessionLightboxHost(model.sessionFiles.model(st.sessionID, model.api))
    st.marking?.let { q ->
        androidx.compose.runtime.key(q.id) { io.hermesh.android.MarkSheet(q, st.quoting.name, { st.marking = null }) { note -> st.keepMark(q, note) } }
    }
    val showingBg = st.showingBackgroundTasks && model.wide == null && st.allBgTasks.isNotEmpty()
    PresentedSheet(showingBg, { if (model.wide == null) st.closeBackgroundTasks() }, id = "background-tasks-sheet") {
        BackgroundTasksPanel(st.allBgTasks, st.backgroundFocus, showingBg, st::closeBackgroundTasks, st::stopBackgroundTask)
    }
    if (!st.isNew) {
        LaunchedEffect(st.sideShows) { st.syncSide() }
        PresentedSheet(st.showingSide, { st.showingSide = false }, id = "side-sheet", height = io.hermesh.android.ui.SheetHeight.MEDIUM, medium = 0.82f) {
            SideChatPanel(st.side, st.showingSide)
        }
    }
    PresentedSheet(st.rewindTarget != null, { st.rewindTarget = null }, id = "rewind-sheet") {
        st.rewindTarget?.let { t -> RewindSessionSheet(t, { st.rewindTarget = null }) { mode, text, atts -> st.handleRewindCompleted(mode, text, atts) } }
    }
    st.fresh.aiConsentPrompt?.let { consent ->
        val data = L("Data: messages, chat history, images, attachment contents, memory, and tool results, which may include data from connected services.\n\nPurpose: generate replies and perform Her’s tasks, including scheduled tasks on your computer.\n\nNote: Her sends data through your computer to the AI model service configured there, including any custom provider or gateway.")
        Alert(
            L("Share data with third-party AI?"),
            if (consent.provider != null && consent.model != null) L("Provider: %@\nModel: %@\n\nData: messages, chat history, images, attachment contents, memory, and tool results, which may include data from connected services.\n\nPurpose: generate replies and perform Her’s tasks, including scheduled tasks on your computer.\n\nNote: Her sends data through your computer to the AI model service configured there, including any custom provider or gateway.", consent.provider, consent.model) else data,
            dismiss = { st.fresh.aiConsentPrompt = null },
            buttons = listOf(AlertButton(L("Allow AI Sharing")) { consent.allow() }, AlertButton(L("Don’t Allow"), AlertButton.Role.CANCEL)),
        )
    }
}

/** The session as the page draws it: the model chosen here, and its failure as the page knows it. */
private val SessionPageState.displaySession: Session?
    get() {
        val cur = currentSession ?: return null
        val b = cur.toBuilder()
        if (selection.instanceId.isNotEmpty() || selection.model.isNotEmpty()) {
            val entry = modelEntry(providers, selection)
            if (entry != null) b.model = entry.shortName.ifEmpty { entry.name } else if (selection.model.isNotEmpty()) b.model = selection.model
            reasoningOf(providers, selection)?.let { b.effort = it.value }
        }
        if (b.branch.isEmpty() && b.hasWorkspaceStrategy()) b.branch = b.workspaceStrategy.branch
        sessionFailure(cur)?.let { b.setProgress(b.progress.toBuilder().setLastFailure(it)) }
        return b.build()
    }

// The page around a conversation: its bar over it, its composer under it

/**
 * A session's page: the bar at the top with its title, content between, and what stands at the bottom (the composer)
 * over it. content is given the room the bars take, top and bottom, to keep clear of.
 */
@Composable
internal fun SessionScaffold(
    st: SessionPageState,
    session: Session?,
    startingTitle: Pair<String, String>? = null,
    bottom: (@Composable () -> Unit)? = null,
    content: @Composable (PaddingValues) -> Unit,
) {
    val p = colors
    val density = LocalDensity.current
    var bottomHeight by remember { mutableIntStateOf(0) }
    val top = WindowInsets.statusBars.asPaddingValues().calculateTopPadding() + BarHeight
    val navBottom = WindowInsets.navigationBars.asPaddingValues().calculateBottomPadding()
    val bottomPad = if (bottom != null) with(density) { bottomHeight.toDp() } else navBottom
    Box(Modifier.fillMaxSize().background(p.background)) {
        content(PaddingValues(top = top, bottom = bottomPad))
        if (bottom != null) {
            Column(
                Modifier.align(Alignment.BottomCenter).fillMaxWidth()
                    .onSizeChanged { bottomHeight = it.height }
                    .background(Brush.verticalGradient(0f to p.background.copy(alpha = 0f), 0.35f to p.background.copy(alpha = 0.85f), 1f to p.background))
                    .navigationBarsPadding().imePadding().padding(bottom = 4.dp),
            ) { bottom() }
        }
        SessionBar(st, session, startingTitle)
    }
}

/** The page's own bar: the way out, the title capsule (Session Info), and ⋯. */
@Composable
private fun SessionBar(st: SessionPageState, session: Session?, starting: Pair<String, String>?) {
    val model = LocalModel.current
    val nav = LocalNav.current
    val p = colors
    var renaming by remember { mutableStateOf(false) }
    var archiving by remember { mutableStateOf(false) }
    var deleting by remember { mutableStateOf(false) }
    val anchor = remember { ConfirmAnchor() }
    Box(
        Modifier.fillMaxWidth()
            .background(Brush.verticalGradient(0f to p.background, 0.6f to p.background.copy(alpha = 0.85f), 1f to p.background.copy(alpha = 0f)))
            .padding(WindowInsets.statusBars.asPaddingValues()).height(BarHeight).padding(horizontal = 16.dp),
    ) {
        Row(Modifier.align(Alignment.CenterStart)) {
            if (!st.isRoot && nav.canPop) BarButton("chevron.left", L("Back"), "BackButton", onClick = nav.pop) else MenuButton()
        }
        // Two trailing controls (an observer's changes and ⋯, or the faces and ⋯): the title keeps clear of both, centred.
        val twoTrailing = session != null && (model.sharedSession(session.sessionId) != null || model.faces(session.sessionId).isNotEmpty())
        Box(Modifier.align(Alignment.Center).padding(horizontal = if (twoTrailing) 100.dp else 52.dp)) {
            when {
                session != null -> {
                    val m = model.machines.firstOrNull { it.machineId == session.machineId }
                    val place = "${model.machineName(session.machineId)}/${session.projectId}"
                    val sharer = model.sharedSession(session.sessionId)?.let { io.hermesh.android.personName(it.sharer) }
                    TitleCapsule(session.displayTitle, sharer?.let { "$it · $place" } ?: place, m, Modifier.tap(id = "session-info", label = L("Session Info")) {
                        model.sheet = SheetKind.SessionInfo(session.sessionId)
                    })
                }
                starting != null -> TitleCapsule(starting.first, starting.second, null)
            }
        }
        // A session another owner shares with this one: watched only (docs/collaboration.md §3.2).
        val shared = session?.let { model.sharedSession(it.sessionId) }
        if (session != null && shared != null) {
            Row(Modifier.align(Alignment.CenterEnd), horizontalArrangement = Arrangement.spacedBy(8.dp)) { ObserverButtons(session, shared) }
        } else if (session != null) {
            // Who else can see the owner's session, lit while they have it open (§3.4).
            val faces = model.faces(session.sessionId)
            Row(Modifier.align(Alignment.CenterEnd), horizontalArrangement = Arrangement.spacedBy(8.dp), verticalAlignment = Alignment.CenterVertically) {
                if (faces.isNotEmpty()) {
                    Box(Modifier.tap(id = "share-faces", label = shareFacesLabel(faces)) { model.sheet = SheetKind.Share(session.sessionId) }) {
                        ShareFaces(faces.take(2), 24.dp)
                    }
                }
                PullDownMenu({ sessionMore(st, session, rename = { renaming = true }, archive = { archiving = true }, delete = { deleting = true }) }, Modifier.confirmAnchor(anchor)) { open ->
                    Box {
                        BarButton("ellipsis", L("More"), "session-more", onClick = open)
                        // The side chat has an answer that was not seen.
                        if (st.hasSide && !st.showingSide && sideChatUnread(session.sideChat)) {
                            Box(
                                Modifier.align(Alignment.TopEnd).padding(9.dp).size(8.dp).background(p.accent, CircleShape)
                                    .semantics { contentDescription = L("New answer in the side chat") }.testTag("side-unread"),
                            )
                        }
                    }
                }
            }
            SessionDialogs(session, renaming, { renaming = false }, archiving, { archiving = false }, deleting, { deleting = false }, anchor)
        }
    }
}

@Composable
private fun TitleCapsule(title: String, place: String, machine: Local.Machine?, modifier: Modifier = Modifier) {
    val model = LocalModel.current
    val p = colors
    Column(
        modifier.widthIn(max = 220.dp).height(44.dp).glass(Capsule).padding(horizontal = 16.dp),
        verticalArrangement = Arrangement.Center,
        horizontalAlignment = Alignment.CenterHorizontally,
    ) {
        T(title, style = Type.subheadline.semibold, maxLines = 1, overflow = TextOverflow.Ellipsis)
        if (st_sync(model)) {
            SyncLine(small = true)
        } else {
            Row(horizontalArrangement = Arrangement.spacedBy(5.dp), verticalAlignment = Alignment.CenterVertically) {
                if (machine != null && model.environmentState(machine) == EnvironmentConnectionState.Offline) EnvironmentStatusDot(EnvironmentConnectionState.Offline, 5.5.dp)
                T(place, style = Type.caption2, color = p.secondaryLabel, maxLines = 1, overflow = TextOverflow.Ellipsis)
            }
        }
    }
}

/** An observer's buttons in a shared session's bar (docs/collaboration.md §3.2): its code changes, and ⋯ with only Remove This Share. */
@Composable
private fun ObserverButtons(session: Session, shared: Local.SharedSession) {
    val model = LocalModel.current
    var removing by remember { mutableStateOf(false) }
    BarButton("plusminus", L("Changes"), "observer-changes") { model.sheet = SheetKind.SessionChanges(session.sessionId, 0) }
    PullDownMenu({
        listOf(MenuItem.Action(L("Remove This Share…"), "person.crop.circle.badge.minus", destructive = true, id = "share-remove") { removing = true })
    }) { open -> BarButton("ellipsis", L("More"), "session-more", onClick = open) }
    if (removing) {
        Alert(
            L("Remove this share?"),
            L("You can no longer see this session, and what this device saved of it is cleared. To see it again, %@ needs to invite you again.", io.hermesh.android.personName(shared.sharer)),
            dismiss = { removing = false },
            buttons = listOf(
                AlertButton(L("Cancel"), AlertButton.Role.CANCEL),
                AlertButton(L("Remove"), AlertButton.Role.DESTRUCTIVE, id = "share-remove-go") {
                    // Leaving it is no news to show on its page (SharedGoneView).
                    model.droppingShare = session.sessionId
                    model.scope.launch {
                        try {
                            model.dropShare(shared.shareId)
                            model.leaveSession(session.sessionId)
                            model.show(L("Removed the share"))
                        } catch (e: kotlinx.coroutines.CancellationException) {
                            throw e
                        } catch (e: Exception) {
                            model.droppingShare = ""
                            model.report(e)
                        }
                    }
                },
            ),
        )
    }
}

/** The sync line stands in a page's title only where no composer can say it (iOS: `sync`); a session's never does. */
@Suppress("UNUSED_PARAMETER", "FunctionName")
private fun st_sync(model: io.hermesh.android.AppModel) = false

/** What a session's ⋯ opens: what to look at; what moves the session on; pin, rename, archive; delete. */
private fun sessionMore(st: SessionPageState, session: Session, rename: () -> Unit, archive: () -> Unit, delete: () -> Unit): List<MenuItem> {
    val model = st.model
    val machine = model.machines.firstOrNull { it.machineId == session.machineId }
    val look = mutableListOf<MenuItem>()
    look += MenuItem.Action(L("Project Files"), "folder", id = "session-files") {
        if (model.wide != null) {
            model.sessionFiles.model(session.sessionId, model.api).showProjectFiles()
            model.menuRail = true
        } else {
            model.path = model.path + Route.SessionFolder(session.sessionId, "")
        }
    }
    if (st.hasSide) {
        val said = when {
            sideChatUnread(session.sideChat) -> L("New answer")
            session.sideChat.turnCount > 0 -> L("%lld questions", session.sideChat.turnCount)
            else -> null
        }
        look += MenuItem.Action(L("Side Chat"), "bubble.left.and.text.bubble.right", said, id = "session-side-chat") { st.openSide() }
    }
    if (st.allBgTasks.isNotEmpty()) {
        val running = st.activeBgTasks.size
        look += MenuItem.Action(L("Background Tasks"), "square.stack.3d.up", if (running > 0) L("%lld running", running) else null, id = "session-background-tasks") {
            st.presentBackgroundTasks()
        }
    }
    val moves = mutableListOf<MenuItem>()
    // Her's conversations are the owner's alone (docs/collaboration.md §3.1).
    // On an own server their panels say what they need (OfficialOnly).
    if (!session.isHerConversation && (model.canShare || model.status.selfHosted)) {
        moves += MenuItem.Action(L("Invite to Collaborate…"), "person.badge.plus", id = "session-share") { model.sheet = SheetKind.Share(session.sessionId) }
    }
    if (model.published.canPublish(session, model.status.selfHosted)) {
        moves += MenuItem.Action(L("Share…"), "square.and.arrow.up", id = "session-publish") { model.sheet = SheetKind.Publish(session.sessionId) }
    }
    if (!session.isHerConversation && session.progress.turnCount > 0) {
        moves += MenuItem.Action(L("Fork Session"), "arrow.triangle.branch", enabled = machine?.let { it.online || it.local } ?: true, id = "session-fork") {
            model.scope.launch {
                val api = model.api ?: return@launch
                try {
                    val res = api.forkSession(ForkSessionRequest.newBuilder().setSourceSessionId(session.sessionId).build())
                    if (res.hasSession()) {
                        model.noteStarted(res.session)
                        model.open(io.hermesh.android.Root.Session(res.session.sessionId))
                    }
                } catch (e: kotlinx.coroutines.CancellationException) {
                    throw e
                } catch (e: Exception) {
                    model.report(e)
                }
            }
        }
    }
    moves += continueOnItems(model, session)
    moves += addRepository(model, session, machine)
    if (machine != null && !machine.local && machine.online && machine.hasRemoteDesktop) {
        moves += MenuItem.Action(L("Remote Desktop"), "display", id = "session-remote-desktop") { model.openRemoteDesktop(machine) }
    }
    return menuGroups(look, moves, sessionActions(model, session, isChild = false, rename = rename, archive = archive, delete = delete, continueOn = false))
}

/** A project group session's: another of the group's repositories, added while it is idle (docs/project-groups.md §4.3.7). */
private fun addRepository(model: io.hermesh.android.AppModel, session: Session, machine: hermesh.local.v1.Local.Machine?): List<MenuItem> {
    val have = session.workspaceStrategy.membersList
    val group = if (have.isEmpty()) null else model.projects.firstOrNull { it.machineId == session.machineId && it.projectId == session.projectId }
    val addable = if (session.status != SessionStatus.SESSION_STATUS_ARCHIVED && machine?.can(GroupAbility.Subset) == true) {
        group?.membersList?.map { it.projectId }?.filter { id -> have.none { it.projectId == id } }.orEmpty()
    } else {
        emptyList()
    }
    if (addable.isEmpty()) return emptyList()
    val busy = session.status in setOf(SessionStatus.SESSION_STATUS_PREPARING, SessionStatus.SESSION_STATUS_RUNNING, SessionStatus.SESSION_STATUS_WAITING_INPUT)
    val reachable = machine?.let { it.online || it.local } ?: false
    if (busy || !reachable) {
        return listOf(MenuItem.Action(L("Add Repository"), "folder.badge.plus", if (busy) L("Once the session is idle") else null, enabled = false, id = "session-add-repo") {})
    }
    val items = addable.map { id ->
        MenuItem.Action(id) {
            model.scope.launch {
                try {
                    model.api?.updateSession(
                        UpdateSessionRequest.newBuilder().setCommandId(java.util.UUID.randomUUID().toString()).setMachineId(session.machineId)
                            .setSessionId(session.sessionId).addAddMemberProjectIds(id).build(),
                    )
                    model.show(L("Added %@; the agent hears of it on the next turn", id))
                } catch (e: kotlinx.coroutines.CancellationException) {
                    throw e
                } catch (e: Exception) {
                    model.report(e)
                }
            }
        }
    }
    return listOf(MenuItem.Sub(L("Add Repository"), items, "folder.badge.plus", id = "session-add-repo"))
}

// A session under way

/** A row of the conversation, top to bottom; the list draws them from the bottom up. */
private class Row(val key: Any, val type: String, val draw: @Composable () -> Unit)

@Composable
private fun SessionConversation(st: SessionPageState, s: Session) {
    val model = LocalModel.current
    val activeProj = st.activeProjection
    val grant = model.grantLabel(s)
    val turnRunning = s.status == SessionStatus.SESSION_STATUS_PREPARING || s.status == SessionStatus.SESSION_STATUS_RUNNING ||
        (s.status == SessionStatus.SESSION_STATUS_WAITING_INPUT && s.activeRunId.isNotEmpty())
    val memo = SessionRenderCache.resolve(activeProj, s.sessionId, turnRunning)
    val steps = memo.steps
    val files = model.sessionFiles.model(s.sessionId, model.api)
    val archived = s.status == SessionStatus.SESSION_STATUS_ARCHIVED
    val pendingReq = if (archived) null else pendingRequest(activeProj)
    // Another owner's session shared with this one: watched only, of its files those it shows (docs/collaboration.md §4.4.6).
    val shared = model.sharedSession(s.sessionId)
    val observing = shared != null
    val owner = io.hermesh.android.personName(shared?.sharer)
    // A collaborator also writes: their messages, and their answers to the agent's questions and plans (§3.3).
    val collab = io.hermesh.android.collaborates(shared?.role)
    val me = model.status.ownerId
    val proposals = activeProj?.proposalsList.orEmpty()
    val myAnswerWaits = pendingReq?.let { r ->
        proposals.any { it.status == hermesh.session.v1.SessionOuterClass.ProposalStatus.PROPOSAL_STATUS_PENDING && it.requestId == r.requestId && it.author.id == me }
    } ?: false
    val answersReadOnly = observing && (!collab || myAnswerWaits)
    val bylines = if (s.isHerConversation) emptyMap() else remember(activeProj) { io.hermesh.sessions.sessionBylines(activeProj) }
    val hasInlinePlan = pendingReq?.kind == hermesh.session.v1.SessionOuterClass.RuntimeRequestKind.RUNTIME_REQUEST_KIND_PLAN_REVIEW
    val fallbackQuestion = s.pendingQuestion?.takeIf { q ->
        pendingReq == null && !archived &&
            activeProj?.requestsList?.any { it.requestId == q.questionId && it.status != hermesh.session.v1.SessionOuterClass.RuntimeRequestStatus.RUNTIME_REQUEST_STATUS_PENDING } != true
    }
    val hasInlineQuestion = pendingReq?.kind == hermesh.session.v1.SessionOuterClass.RuntimeRequestKind.RUNTIME_REQUEST_KIND_USER_INPUT || fallbackQuestion != null
    val hasInlinePrompt = hasInlineQuestion || hasInlinePlan
    val inlineTyping = (hasInlinePrompt && st.questionTyping) || st.queueTyping
    // Typing in a panel at the end: the composer steps aside and the end stays in view.
    LaunchedEffect(inlineTyping) {
        if (inlineTyping) {
            st.focused = false
            st.atEnd = true
            st.spoken += 1
        }
    }
    LaunchedEffect(hasInlinePrompt) { if (!hasInlinePrompt && st.questionTyping) st.questionTyping = false }
    val queued = if (archived) emptyList() else queuedRuns(activeProj)
    val workStatus = st.workStatus(activeProj, steps)
    val todoWindow = windowTodoSteps(memo.todos, workStatus?.text)
    // Words that only repeat a step of the checklist say nothing new: the plain word for working instead.
    val lineWork = if (todoWindow != null && todoWindow.subFocus == null) workStatus?.copy(text = L("Working…")) else workStatus
    val todoEnd = todoWindow?.let { w -> w.active.firstOrNull()?.let { TodoEndSummary(w.stepNumber, w.total, it.text, w.hasFailed) } }
    val ready = st.historyReady(s)

    // Haptics as the session changes: a question asked, a turn ended (well or not).
    val asked = s.pendingQuestion?.questionId
    var lastQuestion by remember { mutableStateOf(asked) }
    LaunchedEffect(asked) {
        if (asked != null && asked != lastQuestion) Haptic.ASKS.play()
        lastQuestion = asked
    }
    var lastStatus by remember { mutableStateOf(s.status) }
    LaunchedEffect(s.status) {
        val was = lastStatus
        lastStatus = s.status
        val busy = setOf(SessionStatus.SESSION_STATUS_QUEUED, SessionStatus.SESSION_STATUS_PREPARING, SessionStatus.SESSION_STATUS_RUNNING, SessionStatus.SESSION_STATUS_WAITING_INPUT)
        if (was in busy && (s.status == SessionStatus.SESSION_STATUS_IDLE || s.status == SessionStatus.SESSION_STATUS_CRASHED)) {
            val cur = st.currentSession ?: return@LaunchedEffect
            files.refreshLive()
            if (model.sharedSession(s.sessionId) == null) model.inspectSessionsGit(listOf(s.sessionId), force = true)
            if (cur.isFailed) Haptic.ERROR.play() else if (!cur.progress.hasLastFailure()) Haptic.SUCCESS.play()
        }
    }

    val turnActions = if (!s.isHerConversation && !archived && !s.offlineQueued && st.online && !observing) remember(st) {
        PromptTurnActions(
            rewind = { turn, text, atts -> st.openRewindSheet(turn, text, atts) },
            fork = { turn, text, atts -> st.forkFromTurn(turn, text, atts) },
        )
    } else null

    val mig = model.migrations[s.sessionId]?.takeIf { it.phase.isActive || it.phase == io.hermesh.android.SessionMigrationJob.Phase.FAILED }
    val rows = buildList {
        if (shared != null && !shared.online) {
            add(Row("observer-offline", "note") {
                Row(Modifier.testTag("observer-offline"), horizontalArrangement = Arrangement.spacedBy(6.dp), verticalAlignment = Alignment.CenterVertically) {
                    Sym("wifi.slash", 13.dp, color = colors.secondaryLabel)
                    T(L("%@’s %@ is offline. This is what was last read.", owner, model.machineName(shared.machineId)), style = Type.footnote, color = colors.secondaryLabel)
                }
            })
        }
        if (mig != null) add(Row("migration", "banner") { SessionMigrationBanner(mig) })
        if (archived) add(Row("archived", "note") { ArchivedNote(s, if (observing) owner else null) })
        if (activeProj?.hasEarlierItems == true && st.loadingEarlierItems) {
            add(Row("earlier", "spinner") { Box(Modifier.fillMaxWidth().padding(bottom = 4.dp), contentAlignment = Alignment.Center) { ActivityIndicator(size = 16.dp) } })
        }
        steps.forEachIndexed { i, step ->
            val isEnd = step.id in memo.replyEnds
            val cp = if (isEnd && step is Step.Item) (step.item as? TranscriptItem.Agent)?.runId?.takeIf { it.isNotEmpty() }?.let { memo.checkpointsByRun[it] } else null
            add(Row(step.id, if (step is Step.Tools) "tools" else "item") {
                StepView(step, s, memo.previousTurns.getOrNull(i), step.id in memo.writing, memo.replies[step.id], isEnd, cp, messageByline(model, step, bylines, me, shared))
            })
        }
        when {
            answersReadOnly && pendingReq != null && (pendingReq.kind == hermesh.session.v1.SessionOuterClass.RuntimeRequestKind.RUNTIME_REQUEST_KIND_USER_INPUT || hasInlinePlan) ->
                add(Row("observed-${pendingReq.requestId}", "question") {
                    ObserverRequest(owner, if (myAnswerWaits) L("Your answer waits for %@ to confirm it.", owner) else null) {
                        if (hasInlinePlan) PlanReviewPanel(s, pendingReq) {} else QuestionPanel(s, sessionQuestion(pendingReq))
                    }
                })
            observing && fallbackQuestion != null -> add(Row("observed-${fallbackQuestion.questionId}", "question") {
                ObserverRequest(owner) { QuestionPanel(s, fallbackQuestion) }
            })
            pendingReq != null && pendingReq.kind == hermesh.session.v1.SessionOuterClass.RuntimeRequestKind.RUNTIME_REQUEST_KIND_USER_INPUT ->
                add(Row("question-${pendingReq.requestId}", "question") {
                    QuestionPanel(s, sessionQuestion(pendingReq), { st.questionTyping = it }) { answers, decline ->
                        st.respondNow(pendingReq) {
                            this.decline = decline
                            decision = if (decline) hermesh.session.v1.SessionOuterClass.ApprovalDecision.APPROVAL_DECISION_DECLINE
                            else hermesh.session.v1.SessionOuterClass.ApprovalDecision.APPROVAL_DECISION_ACCEPT_ONCE
                            if (!decline) for (a in answers) {
                                putAnswers(a.itemId, hermesh.session.v1.SessionOuterClass.QuestionAnswer.newBuilder().addAllSelectedOptions(a.selectedList).setCustomText(a.text).build())
                            }
                        }
                    }
                })
            pendingReq != null && hasInlinePlan -> add(Row("plan-${pendingReq.requestId}", "plan") {
                PlanReviewPanel(s, pendingReq, { st.questionTyping = it }) { build -> st.respondNow(pendingReq, build) }
            })
            fallbackQuestion != null -> add(Row("question-${fallbackQuestion.questionId}", "question") {
                QuestionPanel(s, fallbackQuestion, { st.questionTyping = it }) { answers, decline ->
                    if (model.answer(s, answers, decline)) st.spoken += 1
                }
            })
        }
        if (todoWindow != null) add(Row("todo", "todo") { SessionTodoSpine(todoWindow) })
        // Under a checklist, the line's words start where the steps start theirs.
        add(Row("connection", "connection") {
            ConnectionLine(st.machine, linkUp = archived || (st.following && st.reachable), work = lineWork, modifier = if (todoWindow == null) Modifier else Modifier.offset(x = (-1).dp))
        })
        if (st.activeBgTasks.isNotEmpty()) add(Row("background", "background") { BackgroundLine(st) })
        sessionFailure(st.currentSession)?.let { f ->
            add(Row("failed", "failed") {
                val fSel = st.failedSelection
                val swFail = failedWorkspaceSwitch(activeProj, st.failedRun?.runId)
                FailedView(
                    s, f, grant,
                    agentID = st.quotaRun?.modelSelection?.instanceId ?: fSel.instanceId.ifEmpty { null },
                    quotaRun = st.quotaRun,
                    retry = if (st.canRetryFailure && !observing) ({ st.continueFailedTurn() }) else null,
                    retrying = st.retryingTurn,
                    chooseProviderLabel = if (f.kind == FailureKind.FAILURE_KIND_QUOTA) L("Try another Agent") else L("Try another model"),
                    chooseProvider = if (st.recoveryProviders.isEmpty() || observing) null else ({
                        st.focused = false
                        st.pickingContinuation = true
                        st.pickingModel = true
                    }),
                    switchFail = swFail,
                    stayOnBranch = if (swFail != null && !swFail.busy && st.canRecoverHere && !observing) ({ st.continueFailedTurn(stayOnBranch = swFail.currentBranch) }) else null,
                )
            })
        }
        if (queued.isNotEmpty()) add(Row("queued", "queued") {
            QueuedStreamView(
                activeProj, queued, s.sessionId, s.machineId,
                running = st.running, queueHeld = st.currentSession?.queueHeld == true,
                busyRunIDs = st.managingRuns, batchBusy = st.batchManagingQueue,
                setTyping = { st.queueTyping = it },
                onSteer = { st.manage(it, hermesh.session.v1.SessionOuterClass.QueueOperation.QUEUE_OPERATION_PROMOTE_TO_STEER) },
                onEdit = { run, text -> st.editQueuedRun(run, text) },
                onMoveUp = { run, before -> st.moveQueuedRunUp(run, before) },
                onWithdraw = { st.withdrawQueuedRun(it) },
                onMergeAll = { st.mergeQueuedRuns(queued) },
                onSteerAll = { st.steerAllQueuedRuns(queued) },
                onResume = { st.resumeHeldQueue() },
                // Not the owner's: only their own messages to change; an observer, who has none, changes nothing.
                collaborator = if (observing) me else null,
            )
        })
    }

    // Sent, declined or withdrawn meanwhile: nothing left to save it into.
    val editingWaits = st.editingProposal?.let { e -> proposals.any { it.proposalId == e.proposalId && it.status == hermesh.session.v1.SessionOuterClass.ProposalStatus.PROPOSAL_STATUS_PENDING } }
    LaunchedEffect(editingWaits) { if (editingWaits == false) st.editingProposal = null }
    // Told once, when the owner changes this person's role while they look (§3.1).
    var lastRole by remember { mutableStateOf(shared?.role) }
    LaunchedEffect(shared?.role) {
        val was = lastRole
        val now = shared?.role
        lastRole = now
        if (was == null || now == null || was == now) return@LaunchedEffect
        when (now) {
            hermesh.identity.v1.Identity.ShareRole.SHARE_ROLE_OBSERVER -> model.show(L("%@ made you an observer", owner))
            hermesh.identity.v1.Identity.ShareRole.SHARE_ROLE_COLLABORATOR -> model.show(L("%@ now confirms each of your messages", owner))
            hermesh.identity.v1.Identity.ShareRole.SHARE_ROLE_COLLABORATOR_DIRECT -> model.show(L("%@ now lets your messages run at once", owner))
            else -> {}
        }
    }

    val listState = rememberLazyListState()
    SessionScaffold(st, s, bottom = if (archived && !(observing && !collab)) null else ({
        val showGitCapsule = !observing && !s.isHerConversation && !turnRunning && !st.sending && pendingReq == null && fallbackQuestion == null && !inlineTyping
        val projectPath = model.projects.firstOrNull { it.machineId == s.machineId && it.projectId == s.projectId }?.path.orEmpty()
        ToEndArea(st, listState, rows.size, waitingAgent = if (hasInlinePrompt && !st.questionTyping) s.agent else null, waitingPlan = hasInlinePlan, todoSummary = todoEnd, queuedCount = queued.size)
        if (observing && !collab) {
            Column(verticalArrangement = Arrangement.spacedBy(6.dp)) {
                if (pendingReq != null && !hasInlinePrompt) {
                    ObserverRequest(owner) { SessionRequestPanel(s, pendingReq, st.mode, st.ceiling, { false }) {} }
                }
                ObserverBar(s.sessionId, owner)
            }
            return@SessionScaffold
        }
        Column(verticalArrangement = Arrangement.spacedBy(6.dp)) {
            if (proposals.isNotEmpty()) SessionProposalCards(st, s, proposals, me, shared)
            if (pendingReq != null && !hasInlinePrompt) {
                if (observing) {
                    ObserverRequest(owner) { SessionRequestPanel(s, pendingReq, st.mode, st.ceiling, { false }) {} }
                } else {
                    androidx.compose.runtime.key(pendingReq.requestId) {
                        SessionRequestPanel(s, pendingReq, st.mode, st.ceiling, { m -> st.setModeNow(m) }) { build -> st.respondNow(pendingReq, build) }
                    }
                }
            }
            if (shared != null && collab && !shared.online) {
                // Nothing a collaborator writes waits on this device for the machine (§3.3).
                T(
                    L("%@’s %@ is offline. You can send messages once it’s back.", owner, model.machineName(shared.machineId)),
                    Modifier.padding(horizontal = 12.dp).fillMaxWidth().glass(Rounded(24.dp)).padding(horizontal = 16.dp, vertical = 12.dp).testTag("collab-offline"),
                    style = Type.subheadline, color = colors.secondaryLabel,
                )
            } else if (!inlineTyping) {
                AnimatedVisibility(
                    showGitCapsule,
                    enter = fadeIn(tween(160)) + slideInVertically(tween(160)) { it / 4 },
                    exit = fadeOut(tween(140)) + slideOutVertically(tween(140)) { it / 4 },
                ) {
                    SessionGitCapsule(s, projectPath, files, onAsk = if (archived) null else { text -> st.askAgent(text) })
                }
                SessionComposer(st)
                val note = when {
                    !collab -> null
                    st.editingProposal != null -> L("Editing a message that waits")
                    shared?.role == hermesh.identity.v1.Identity.ShareRole.SHARE_ROLE_COLLABORATOR -> L("Sent once %@ confirms", owner)
                    else -> null
                }
                if (note != null) T(note, Modifier.fillMaxWidth().testTag("collab-note"), style = Type.caption, color = colors.secondaryLabel, align = androidx.compose.ui.text.style.TextAlign.Center)
            }
        }
    })) { pad ->
        val systemLinks = LocalUriHandler.current
        val links = remember(s.sessionId, s.machineId, files, systemLinks) { sessionLinks(model, files, s.sessionId, s.machineId, systemLinks) }
        val api = model.api
        val codeActions = remember(s.sessionId, s.machineId, archived, api) {
            if (s.sessionId.isEmpty() || archived || api == null) {
                null
            } else {
                val sid = s.sessionId
                val mid = s.machineId
                SessionCodeActions(sid, { cmd -> api.runCommand(sid, cmd, mid) }) { cmd, code, out, stopped -> st.sendOutputToChat(sid, cmd, code, out, stopped) }
            }
        }
        CompositionLocalProvider(
            LocalUriHandler provides links,
            LocalSessionCodeActions provides codeActions,
            LocalSessionFiles provides files,
            LocalSessionQuoting provides st.quoting,
            LocalPromptTurnActions provides turnActions,
            LocalOpenBackgroundTasks provides { reason: String -> st.presentBackgroundTasks(reason) },
        ) {
            ConversationList(st, listState, rows, ready, pad)
        }
    }

    // Near the top of what is held: the page before it.
    val nearTop by remember(listState) {
        derivedStateOf {
            val info = listState.layoutInfo
            val last = info.visibleItemsInfo.lastOrNull()
            last != null && last.index >= info.totalItemsCount - 4
        }
    }
    LaunchedEffect(nearTop, activeProj?.hasEarlierItems, ready) {
        if (nearTop && ready && activeProj?.hasEarlierItems == true && !st.earlierBlockedOffline) st.loadEarlierItems()
    }
}

/**
 * Who wrote a message over its bubble (docs/collaboration-collaborator.md §3.4): a person the
 * session is shared with, or its owner when it is shared with this one.
 */
private fun messageByline(model: AppModel, step: Step, bylines: Map<Long, io.hermesh.sessions.Byline>, me: String, shared: Local.SharedSession?): MessageByline? {
    val item = (step as? Step.Item)?.item as? TranscriptItem.User ?: return null
    val owner = io.hermesh.android.personName(shared?.sharer)
    val b = bylines[item.seq]
    if (b != null) {
        if (b.personID == me) return MessageByline(null, "")
        return MessageByline(model.person(b.personID, b.name), b.name)
    }
    if (shared != null && (item.asker.isEmpty() || item.asker == "owner")) return MessageByline(shared.sharer, owner)
    return null
}

/** Messages that wait for the owner (§3.2): everyone in the session sees them. */
@Composable
private fun SessionProposalCards(st: SessionPageState, s: Session, proposals: List<MessageProposal>, me: String, shared: Local.SharedSession?) {
    val model = st.model
    fun resolve(p: MessageProposal, send: Boolean) = st.proposalCall(p) { api ->
        api.resolveProposal(
            ResolveProposalRequest.newBuilder().setCommandId(java.util.UUID.randomUUID().toString()).setSessionId(s.sessionId)
                .setProposalId(p.proposalId).setRevision(p.revision).setSend(send).build(),
        )
    }
    fun change(p: MessageProposal, c: (UpdateProposalRequest.Builder) -> Unit) = st.proposalCall(p) { api ->
        val r = UpdateProposalRequest.newBuilder().setCommandId(java.util.UUID.randomUUID().toString()).setSessionId(s.sessionId)
            .setProposalId(p.proposalId).setRevision(p.revision)
        c(r)
        api.updateProposal(r.build())
    }
    ProposalCards(
        proposals, me, isOwner = shared == null, ownerName = io.hermesh.android.personName(shared?.sharer),
        mode = if (s.effectiveRuntimeMode == hermesh.identity.v1.Identity.RuntimeMode.RUNTIME_MODE_UNSPECIFIED) "" else modeTitle(s.effectiveRuntimeMode),
        person = { id, label -> model.person(id, label) }, busy = st.proposalBusy,
        act = ProposalActions(
            send = { resolve(it, true) },
            decline = { resolve(it, false) },
            edit = { p ->
                st.draft = p.text
                st.attached = p.attachmentsList.map { Attached(it, SessionAttachmentStore.pictures[it.blobSha256]) }
                st.quotes = p.quotesList.map { io.hermesh.android.QuoteDraft(it) }
                st.editingProposal = p
                st.focusAsked += 1
            },
            withdraw = { p -> change(p) { it.setWithdraw(true) } },
            acknowledge = { p -> change(p) { it.setAcknowledge(true) } },
        ),
        sessionID = s.sessionId,
        machineID = s.machineId,
        sessionAgent = s.agent,
        sessionModel = if (s.hasModelSelection()) s.modelSelection else null,
        sessionInteractionMode = if (s.interactionMode == hermesh.session.v1.SessionOuterClass.InteractionMode.INTERACTION_MODE_PLAN) {
            hermesh.session.v1.SessionOuterClass.InteractionMode.INTERACTION_MODE_PLAN
        } else {
            hermesh.session.v1.SessionOuterClass.InteractionMode.INTERACTION_MODE_CODE
        },
        quoting = st.quoting,
    )
}

/** The conversation, drawn from its end up: it opens at the end, and stays there as it grows while the owner is there. */
@Composable
private fun ConversationList(st: SessionPageState, listState: LazyListState, rows: List<Row>, ready: Boolean, pad: PaddingValues) {
    val density = LocalDensity.current
    val reversed = rows.asReversed()
    val sizes = remember(st) { mutableStateMapOf<Any, Int>() }
    LaunchedEffect(listState) {
        snapshotFlow { listState.layoutInfo.visibleItemsInfo.map { it.key to it.size } }.collect { list -> for ((k, v) in list) sizes[k] = v }
    }
    // How far up from the end it is: the rows under the first in view, and how much of that one is off.
    val fromEnd by remember(listState, reversed) {
        derivedStateOf {
            val i = listState.firstVisibleItemIndex
            var under = 0
            for (j in 0 until minOf(i, reversed.size)) under += sizes[reversed[j].key] ?: 200
            under + listState.firstVisibleItemScrollOffset
        }
    }
    val threshold = with(density) { END_THRESHOLD.toPx() }
    LaunchedEffect(listState) {
        snapshotFlow { listState.isScrollInProgress to (fromEnd <= threshold) }.collect { (scrolling, near) ->
            if (scrolling) st.atEnd = near else if (near) st.atEnd = true
        }
    }
    st.awayFromEnd = with(density) { fromEnd.toDp() }
    // Following the end: what was said, and what came in while it was in view.
    LaunchedEffect(st.spoken) {
        if (st.spoken > 0) {
            st.atEnd = true
            listState.scrollToItem(0)
        }
    }
    val lastKey = reversed.firstOrNull()?.key
    LaunchedEffect(rows.size, lastKey, ready) {
        if (st.atEnd && !listState.isScrollInProgress) listState.requestScrollToItem(0)
    }
    LaunchedEffect(st.scrollTo) {
        val target = st.scrollTo ?: return@LaunchedEffect
        val idx = reversed.indexOfFirst { it.key == target }
        if (idx >= 0) listState.animateScrollToItem(idx)
        st.scrollTo = null
    }
    LazyColumn(
        Modifier.fillMaxSize().testTag("session-conversation"),
        state = listState,
        reverseLayout = true,
        verticalArrangement = Arrangement.spacedBy(13.dp, Alignment.Bottom),
        contentPadding = PaddingValues(start = 20.dp, end = 20.dp, top = pad.calculateTopPadding() + 13.dp, bottom = pad.calculateBottomPadding() + 21.dp),
    ) {
        items(reversed.size, key = { reversed[it].key }, contentType = { reversed[it].type }) { i ->
            Box(Modifier.fillMaxWidth()) { reversed[i].draw() }
        }
    }
}

/** A checklist's step as the button back to the end says it. */
data class TodoEndSummary(val stepNumber: Int, val total: Int, val text: String, val failed: Boolean)

/** The button back to the end, 12 over the composer, while the conversation is scrolled well up from it. */
@Composable
private fun ToEndArea(st: SessionPageState, listState: LazyListState, @Suppress("UNUSED_PARAMETER") count: Int, waitingAgent: String?, waitingPlan: Boolean, todoSummary: TodoEndSummary?, queuedCount: Int) {
    val scope = rememberCoroutineScope()
    val still = reduceMotion()
    val away = !st.atEnd && st.awayFromEnd > (if (waitingAgent != null) 140.dp else 240.dp)
    Box(Modifier.fillMaxWidth().height(0.dp)) {
        AnimatedVisibility(
            away,
            Modifier.align(Alignment.BottomCenter).padding(bottom = 12.dp),
            enter = fadeIn(tween(180)) + slideInVertically(tween(180)) { it / 8 },
            exit = fadeOut(tween(180)) + slideOutVertically(tween(180)) { it / 8 },
        ) {
            ToEndButton(waitingAgent, waitingPlan, todoSummary, queuedCount) {
                st.atEnd = true
                scope.launch { if (still) listState.scrollToItem(0) else listState.animateScrollToItem(0) }
            }
        }
    }
}

/**
 * Back to a conversation's end: an arrow in a glass circle, a "Back to question" / "Back to plan" capsule when an
 * inline prompt waits at the bottom, a live step's capsule when a checklist runs, or how many are queued.
 */
@Composable
fun ToEndButton(waitingAgent: String?, waitingPlan: Boolean, todoSummary: TodoEndSummary?, queuedCount: Int, action: () -> Unit) {
    val p = colors
    val waitingLabel = if (waitingPlan) L("Back to plan") else L("Back to question")
    val label = when {
        waitingAgent != null -> waitingLabel
        queuedCount > 0 -> L("%lld queued", queuedCount)
        else -> L("Back to the Bottom")
    }
    @Composable
    fun Arrow() = Box(Modifier.size(20.dp).background(p.accent, CircleShape), contentAlignment = Alignment.Center) { Sym("arrow.down", 10.dp, color = Color.White) }
    val capsule = Modifier.glass(Capsule).tap(id = "to-end", label = label, onClick = action)
    when {
        waitingAgent != null -> Row(capsule.padding(start = 10.dp, end = 8.dp, top = 8.dp, bottom = 8.dp), horizontalArrangement = Arrangement.spacedBy(7.dp), verticalAlignment = Alignment.CenterVertically) {
            AgentLogo(waitingAgent, 18.dp)
            T(waitingLabel, style = Type.footnote.semibold, maxLines = 1)
            Arrow()
        }
        todoSummary != null -> Row(capsule.padding(start = 11.dp, end = 8.dp, top = 8.dp, bottom = 8.dp), horizontalArrangement = Arrangement.spacedBy(7.dp), verticalAlignment = Alignment.CenterVertically) {
            if (todoSummary.failed) Sym("xmark", 12.dp, Modifier.size(14.dp), color = p.red) else MovingMark(14.dp, MarkMotion.SEQ)
            T("${todoSummary.stepNumber}/${todoSummary.total}", style = Type.caption.monospaced, color = p.secondaryLabel, maxLines = 1)
            T(todoSummary.text, Modifier.widthIn(max = 196.dp), style = Type.footnote.medium, maxLines = 1, overflow = TextOverflow.Ellipsis)
            Arrow()
        }
        queuedCount > 0 -> Row(capsule.padding(start = 12.dp, end = 8.dp, top = 8.dp, bottom = 8.dp), horizontalArrangement = Arrangement.spacedBy(7.dp), verticalAlignment = Alignment.CenterVertically) {
            T(L("%lld queued", queuedCount), style = Type.footnote.medium, maxLines = 1)
            Arrow()
        }
        else -> Box(Modifier.size(44.dp).glass(CircleShape).tap(id = "to-end", label = label, onClick = action), contentAlignment = Alignment.Center) {
            Sym("arrow.down", 17.dp, color = p.label)
        }
    }
}

/** "N background tasks running ›": the background tasks' panel. */
@Composable
private fun BackgroundLine(st: SessionPageState) {
    val model = LocalModel.current
    val p = colors
    val open = st.showingBackgroundTasks && st.allBgTasks.isNotEmpty()
    Row(
        Modifier.offset(x = (-8).dp)
            .background(if (open) p.accentFillActive else p.accentFill, Rounded(8.dp))
            .tap(id = "thread-background-bar") { if (model.wide != null && st.showingBackgroundTasks) st.closeBackgroundTasks() else st.presentBackgroundTasks() }
            .padding(horizontal = 9.dp, vertical = 6.dp),
        horizontalArrangement = Arrangement.spacedBy(4.dp),
        verticalAlignment = Alignment.CenterVertically,
    ) {
        T(L("%lld background tasks running", st.activeBgTasks.size), style = Type.footnote, color = p.accentText)
        Sym("chevron.right", 11.dp, color = p.accentText)
    }
}

// A session starting

/** Shown from Send until the machine answers, as the session's page will be. */
@Composable
private fun StartingPage(st: SessionPageState, starting: Starting) {
    val model = LocalModel.current
    val text = starting.request.initialPrompt
    val note = starting.refused?.let { PromptNote.Kind.Refused(it, { st.retryStart() }, { st.editStart() }) } ?: PromptNote.Kind.Sending
    val place = if (starting.request.modelSelection.instanceId == HER_AGENT) "Her · ${st.machine?.machineName ?: ""}" else "${st.machine?.machineName ?: ""}/${st.projectID}"
    SessionScaffold(st, null, startingTitle = firstLine(text) to place, bottom = { SessionComposer(st) }) { pad ->
        LazyColumn(
            Modifier.fillMaxSize().testTag("session-starting"),
            reverseLayout = true,
            verticalArrangement = Arrangement.spacedBy(13.dp, Alignment.Bottom),
            contentPadding = PaddingValues(start = 20.dp, end = 20.dp, top = pad.calculateTopPadding() + 13.dp, bottom = pad.calculateBottomPadding() + 21.dp),
        ) {
            item(key = "connection") { ConnectionLine(st.machine, st.reachable) }
            item(key = "prompt") {
                PromptBubble(text, starting.at, attachments = starting.request.attachmentsList, machineID = starting.request.machineId, faded = starting.refused == null, note = note)
            }
            io.hermesh.sessions.turnTimeLine(starting.at, null, model.now)?.let { line ->
                item(key = "time") { T(line, Modifier.fillMaxWidth().padding(top = 8.dp), style = Type.caption, color = colors.tertiaryLabel, align = androidx.compose.ui.text.style.TextAlign.Center) }
            }
        }
    }
}

// The composer

/** The box at the page's bottom: the message, what is attached to it, and its buttons. */
@Composable
internal fun SessionComposer(st: SessionPageState, halo: Color? = null) {
    val model = LocalModel.current
    val p = colors
    val focus = remember { FocusRequester() }
    val focusManager = androidx.compose.ui.platform.LocalFocusManager.current
    var hasFocus by remember { mutableStateOf(false) }
    LaunchedEffect(st.focusAsked) { if (st.focusAsked > 0) focus.requestFocus() }
    // The page lets go of the field (Send, a sheet opening): the box closes as on iOS.
    LaunchedEffect(st.focused) { if (!st.focused && hasFocus) focusManager.clearFocus() }
    val agentEmpty = st.agentEmpty
    val ready = !st.sending && st.starting == null && !agentEmpty && st.uploading == 0 &&
        (st.draft.isNotBlank() || st.attached.isNotEmpty() || io.hermesh.android.quotesSendAlone(st.quotes))
    val open = st.focused || st.draft.isNotEmpty() || st.attached.isNotEmpty() || st.attaching || st.pickingModel
    val shellDraft = st.isShellDraft
    val running = st.running
    val waitingInput = st.currentSession?.status == SessionStatus.SESSION_STATUS_WAITING_INPUT
    val liveSteer = st.canLiveSteer
    val canAltSend = ready && st.online && !shellDraft && running && !waitingInput
    val signedOutAgentID = if (agentEmpty) st.agentPresence.signedOut.firstOrNull() else null
    val placeholder = when {
        st.isNew && st.starting == null -> when {
            st.who == NewSessionWho.Her -> L("Message Her")
            signedOutAgentID != null -> L("Sign in to %@ to start a task…", agentTitle(signedOutAgentID))
            agentEmpty -> L("Connect a coding agent to start a task…")
            else -> L("Describe what to build, debug or plan")
        }
        running -> if (liveSteer) L("Say more to steer this turn") else L("Say more; it goes to the next turn")
        else -> L("Keep going")
    }
    val shape = Rounded(24.dp)
    Column(
        Modifier.padding(horizontal = 12.dp).fillMaxWidth()
            // A new session's box, while typed in: a glow of who it goes to around it.
            .then(if (halo != null && st.focused) Modifier.shadow(14.dp, shape, ambientColor = halo.copy(alpha = 0.6f), spotColor = halo).border(1.dp, halo.copy(alpha = 0.45f), shape) else Modifier)
            .glass(shape).alpha(if (agentEmpty) 0.72f else 1f).padding(6.dp),
        verticalArrangement = Arrangement.spacedBy(6.dp),
    ) {
        if (st.quotes.isNotEmpty() && !st.isNew) {
            Box(Modifier.padding(end = 4.dp)) {
                io.hermesh.android.QuotesAbove(st.quotes, { st.quotes = it }, st.quoting.name, wholeAsReply = false) { st.marking = it }
            }
        }
        if (st.attached.isNotEmpty() || st.uploading > 0) {
            Row(
                Modifier.fillMaxWidth().horizontalScroll(rememberScrollState()).padding(start = 6.dp, end = 6.dp, top = 6.dp).testTag("thread-attached"),
                horizontalArrangement = Arrangement.spacedBy(6.dp),
                verticalAlignment = Alignment.CenterVertically,
            ) {
                for (a in st.attached) {
                    val picture = a.picture ?: SessionAttachmentStore.pictures[a.id]
                    if (picture != null) {
                        Box(Modifier.size(56.dp)) {
                            androidx.compose.foundation.Image(
                                picture, a.ref.name, Modifier.size(56.dp).clip(Rounded(12.dp)).tap(id = "thread-attached-${a.ref.name}", label = a.ref.name) { st.openAttached(a) },
                                contentScale = ContentScale.Crop,
                            )
                            Box(
                                Modifier.align(Alignment.TopEnd).padding(3.dp).size(20.dp).background(Color.Black.copy(alpha = 0.55f), CircleShape)
                                    .tap(label = L("Remove %@", a.ref.name)) { st.removeAttached(a.id) },
                                contentAlignment = Alignment.Center,
                            ) { Sym("xmark", 9.dp, color = Color.White) }
                        }
                    } else {
                        HerChip(a.ref.name, modifier = Modifier.tap(id = "thread-attached-${a.ref.name}") { st.openAttached(a) }) { st.removeAttached(a.id) }
                    }
                }
                repeat(st.uploading) {
                    Box(Modifier.size(56.dp).background(p.fill2, Rounded(12.dp)).testTag("thread-attach-loading"), contentAlignment = Alignment.Center) { ActivityIndicator() }
                }
            }
        }
        // A collaborator whose messages wait for the owner submits them; a waiting one being changed is saved (§3.3).
        val submitText = if (st.editingProposal != null) L("Save")
        else if (model.sharedSession(st.sessionID)?.role == hermesh.identity.v1.Identity.ShareRole.SHARE_ROLE_COLLABORATOR) L("Submit") else null
        Box(Modifier.fillMaxWidth()) {
            Column {
                val style = (if (shellDraft) Type.body.monospaced else Type.body).copy(color = p.label)
                // A draft put here from outside (a waiting message being changed, one restored) has the cursor at its end.
                var field by remember { mutableStateOf(TextFieldValue(st.draft, TextRange(st.draft.length))) }
                if (field.text != st.draft) field = TextFieldValue(st.draft, TextRange(st.draft.length))
                BasicTextField(
                    field,
                    {
                        // The keyboard ends what it was composing with the words the box had: after they were sent, that is no edit.
                        val edited = it.text != field.text
                        field = it
                        if (edited) st.editDraft(it.text)
                    },
                    Modifier.fillMaxWidth()
                        .padding(start = if (open) 10.dp else 44.dp, end = if (open) 0.dp else (if (running) 88.dp else 44.dp) + (if (submitText != null) 44.dp else 0.dp))
                        .heightIn(min = if (open) 60.dp else 36.dp)
                        .focusRequester(focus)
                        .onFocusChanged { hasFocus = it.isFocused; st.focused = it.isFocused }
                        .testTag("thread-composer"),
                    enabled = !agentEmpty,
                    textStyle = style,
                    cursorBrush = SolidColor(p.accent),
                    maxLines = 6,
                    minLines = if (open) 2 else 1,
                    decorationBox = { inner ->
                        Box(Modifier.padding(vertical = 8.dp)) {
                            if (st.draft.isEmpty()) T(placeholder, style = style, color = p.tertiaryLabel, maxLines = 1, overflow = TextOverflow.Ellipsis)
                            inner()
                        }
                    },
                )
                if (open) Spacer(Modifier.height(36.dp + 6.dp))
            }
            Row(
                Modifier.align(Alignment.BottomStart).fillMaxWidth().then(if (open) Modifier.testTag("thread-bar") else Modifier),
                horizontalArrangement = Arrangement.spacedBy(6.dp),
                verticalAlignment = Alignment.CenterVertically,
            ) {
                Box(
                    Modifier.size(36.dp).background(p.fill2, CircleShape).tap(enabled = !model.isDemo, id = "thread-attach", label = L("Add Photos or Files")) {
                        st.focused = false
                        hideKeyboard()
                        st.attaching = true
                    },
                    contentAlignment = Alignment.Center,
                ) { Sym("plus", 17.dp, color = if (model.isDemo) p.tertiaryLabel else p.label) }
                if (open) {
                    // In the model's place, which has no part in it: with both, Stop and Send can be off the screen.
                    if (st.hasSide && sideCommand(st.draft) != null) {
                        T(L("Goes to the side chat"), Modifier.padding(start = 4.dp).testTag("thread-to-side"), style = Type.caption, color = p.secondaryLabel, maxLines = 1)
                    } else {
                        ModelChip(st, signedOutAgentID, agentEmpty)
                    }
                    if (shellDraft) {
                        Row(Modifier.height(36.dp).background(p.fill2, Capsule).padding(horizontal = 9.dp).testTag("thread-shell-badge"), horizontalArrangement = Arrangement.spacedBy(4.dp), verticalAlignment = Alignment.CenterVertically) {
                            Sym("terminal", 12.dp, color = p.secondaryLabel)
                            T(L("Direct shell"), style = Type.caption.medium, color = p.secondaryLabel)
                        }
                    }
                }
                Spacer(Modifier.weight(1f))
                if (running) {
                    Box(Modifier.size(36.dp).background(p.fill2, CircleShape).tap(id = "thread-stop", label = L("Stop")) { st.stop() }, contentAlignment = Alignment.Center) {
                        Sym("stop.fill", 13.dp, color = p.label)
                    }
                }
                val sendLabel = if (st.online) (if (running && !waitingInput && !shellDraft) (if (liveSteer) L("Steer") else L("Queue")) else L("Send")) else L("Queue Until It’s Online")
                ContextMenu({
                    if (!canAltSend) emptyList()
                    else if (liveSteer) listOf(MenuItem.Action(L("Queue for Next Turn"), "text.append") { st.send(DispatchIntent.DISPATCH_INTENT_QUEUE) })
                    else listOf(MenuItem.Action(L("Interrupt & Send Now"), "bolt.fill") { st.send(DispatchIntent.DISPATCH_INTENT_STEER) })
                }, enabled = canAltSend, onTap = { if (ready) st.send() }) {
                    if (submitText != null) {
                        Box(Modifier.height(36.dp).background(p.accent.copy(alpha = if (ready) 1f else 0.4f), Capsule).padding(horizontal = 14.dp).testTag("thread-send"), contentAlignment = Alignment.Center) {
                            T(submitText, style = Type.subheadline.semibold, color = Color.White, maxLines = 1)
                        }
                    } else {
                        Box(Modifier.size(36.dp).background(p.accent.copy(alpha = if (ready) 1f else 0.4f), CircleShape).testTag("thread-send"), contentAlignment = Alignment.Center) {
                            Sym("arrow.up", 17.dp, color = Color.White, label = sendLabel)
                        }
                    }
                }
            }
        }
    }
}

/** The model the next message goes to, its thinking level, and the way to change it; or setting up an agent. */
@Composable
private fun ModelChip(st: SessionPageState, signedOutAgentID: String?, agentEmpty: Boolean) {
    val p = colors
    when {
        signedOutAgentID != null -> Row(
            Modifier.height(36.dp).background(p.orange.copy(alpha = 0.16f), Capsule).tap(id = "launch-model-signin-chip") { st.openAgentLogin(signedOutAgentID) }.padding(horizontal = 11.dp),
            horizontalArrangement = Arrangement.spacedBy(5.dp), verticalAlignment = Alignment.CenterVertically,
        ) {
            T(L("%@ · Sign in", agentTitle(signedOutAgentID)), style = Type.subheadline, color = p.orange, maxLines = 1)
            Sym("chevron.right", 10.dp, color = p.orange)
        }
        agentEmpty -> Row(
            Modifier.height(36.dp).background(p.accent.copy(alpha = 0.14f), Capsule).tap(id = "launch-model-setup-chip") { st.openAgentSetup() }.padding(horizontal = 11.dp),
            horizontalArrangement = Arrangement.spacedBy(5.dp), verticalAlignment = Alignment.CenterVertically,
        ) {
            T(L("No Agent · Set up"), style = Type.subheadline, color = p.accent, maxLines = 1)
            Sym("chevron.right", 10.dp, color = p.accent)
        }
        else -> {
            val reasoning = reasoningOf(st.providers, st.selection)
            val effort = reasoning?.let { r -> levelTitle(r.value, r.choices.firstOrNull { it.id == r.value }?.label ?: r.value) }
            Row(
                Modifier.height(36.dp).background(p.fill2, Capsule).tap(id = "thread-model") {
                    st.focused = false
                    hideKeyboard()
                    st.pickingModel = true
                }.padding(horizontal = 11.dp),
                horizontalArrangement = Arrangement.spacedBy(6.dp), verticalAlignment = Alignment.CenterVertically,
            ) {
                val inst = providerInstance(st.providers, st.selection.instanceId)
                if (inst != null) AgentLogo(inst.instanceId, 16.dp) else if (st.selection.instanceId == HER_AGENT) AgentLogo(HER_AGENT, 16.dp)
                T(st.modelTitle, style = Type.subheadline, maxLines = 1, overflow = TextOverflow.Ellipsis, modifier = Modifier.widthIn(max = 150.dp))
                if (effort != null) T(effort, style = Type.subheadline, color = p.secondaryLabel, maxLines = 1)
                Sym("chevron.down", 10.dp, color = p.tertiaryLabel)
            }
        }
    }
}

val SessionPageState.modelTitle: String get() = modelTitle(providers, selection)

fun modelTitle(providers: List<ProviderInstance>, selection: ModelSelection): String {
    val m = modelEntry(providers, selection) ?: return L("Model")
    return m.shortName.ifEmpty { m.name }
}

fun levelTitle(id: String, label: String = ""): String = when (id) {
    "minimal" -> L("Minimal")
    "low" -> L("Low")
    "medium" -> L("Medium")
    "high" -> L("High")
    "xhigh" -> L("Extra High")
    "max" -> L("Max")
    else -> label.ifEmpty { id }
}

fun modeTitle(m: hermesh.identity.v1.Identity.RuntimeMode): String = when (m) {
    hermesh.identity.v1.Identity.RuntimeMode.RUNTIME_MODE_SUPERVISED -> L("Supervised")
    hermesh.identity.v1.Identity.RuntimeMode.RUNTIME_MODE_AUTO_EDITS -> L("Auto-Accept Edits")
    hermesh.identity.v1.Identity.RuntimeMode.RUNTIME_MODE_FULL_ACCESS -> L("Full Access")
    else -> L("Smart Auto")
}

fun modeHint(m: hermesh.identity.v1.Identity.RuntimeMode): String = when (m) {
    hermesh.identity.v1.Identity.RuntimeMode.RUNTIME_MODE_SUPERVISED -> L("Asks before each file change, command or outside tool")
    hermesh.identity.v1.Identity.RuntimeMode.RUNTIME_MODE_AUTO_EDITS -> L("Changes files in the project; asks before commands and sensitive files")
    hermesh.identity.v1.Identity.RuntimeMode.RUNTIME_MODE_FULL_ACCESS -> L("Does anything, within the machine’s limit")
    else -> L("Changes files and runs routine builds and tests; asks before risky steps")
}

/** An attachment in the composer, opened: the pictures in the lightbox, a page or file in its own view. */
fun SessionPageState.openAttached(a: Attached) {
    focused = false
    hideKeyboard()
    fun hasPic(x: Attached) = (x.picture ?: SessionAttachmentStore.pictures[x.id]) != null
    if (hasPic(a)) {
        val pictures = attached.filter { hasPic(it) }
        model.sessionFiles.model(sessionID, model.api).lightbox = SessionLightboxPresentation(
            sessionID, effectiveMachineID, "", pictures.map { LightboxItem.Attachment(it.ref) }, pictures.indexOfFirst { it.id == a.id }.coerceAtLeast(0),
        )
    } else if (attachmentOpensInApp(a.ref)) {
        model.path = model.path + Route.SessionAttachment(sessionID, effectiveMachineID, a.ref)
    }
}

/**
 * The conversation's links: a file a reply names opens in the app (a picture in the Lightbox; on a wide screen a tab
 * of the side panel, the menu shrinking to its rail; else a page of its own), the rest as the system opens them.
 */
internal fun sessionLinks(model: AppModel, files: SessionFilesModel, sessionID: String, machineID: String, system: UriHandler) = object : UriHandler {
    override fun openUri(uri: String) {
        val route = FileRefLink.route(uri, sessionID) ?: return system.openUri(uri)
        if (route is Route.SessionFolder && model.sharedSession(sessionID) != null) return
        if (route is Route.SessionFile && isSessionImage(route.path, route.line.takeIf { it > 0 })) {
            files.openLightbox(route.turn, route.path, machineID)
            return
        }
        if (model.wide != null) {
            when (route) {
                is Route.SessionFile -> files.openTab(route.turn, route.path, route.line.takeIf { it > 0 }, route.lastLine.takeIf { it > 0 })
                is Route.SessionFolder -> {
                    files.reveal("${route.folder}/x")
                    files.openProject()
                }
                else -> model.path = model.path + route
            }
            model.menuRail = true
            return
        }
        model.path = model.path + route
    }
}
