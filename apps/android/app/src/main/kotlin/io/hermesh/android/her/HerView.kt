package io.hermesh.android.her

import androidx.compose.animation.AnimatedVisibility
import androidx.compose.animation.core.tween
import androidx.compose.animation.fadeIn
import androidx.compose.animation.fadeOut
import androidx.compose.animation.scaleIn
import androidx.compose.animation.scaleOut
import androidx.compose.foundation.background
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
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.requiredSize
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.statusBars
import androidx.compose.foundation.layout.statusBarsPadding
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.layout.widthIn
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.alpha
import androidx.compose.ui.draw.drawBehind
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.geometry.Rect
import androidx.compose.ui.graphics.Brush
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.TransformOrigin
import androidx.compose.ui.layout.boundsInWindow
import androidx.compose.ui.layout.onGloballyPositioned
import androidx.compose.ui.layout.onSizeChanged
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.Dp
import androidx.compose.ui.unit.dp
import androidx.compose.ui.zIndex
import io.hermesh.android.LocalModel
import io.hermesh.android.Route
import io.hermesh.android.getSession
import io.hermesh.android.hideKeyboard
import io.hermesh.android.links.hasRemoteDesktop
import io.hermesh.android.main.MenuButton
import io.hermesh.android.main.SessionDialogs
import io.hermesh.android.main.continueOnItems
import io.hermesh.android.main.sessionActions
import io.hermesh.android.session.ArchivedNote
import io.hermesh.android.session.ConnectionLine
import io.hermesh.android.session.EnvironmentPopover
import io.hermesh.android.session.EnvironmentPopoverRow
import io.hermesh.android.session.PromptBubble
import io.hermesh.android.session.PromptNote
import io.hermesh.android.session.sceneActive
import io.hermesh.android.ui.Alert
import io.hermesh.android.ui.AlertButton
import io.hermesh.android.ui.BadgeSize
import io.hermesh.android.ui.BarButton
import io.hermesh.android.ui.ButtonLook
import io.hermesh.android.ui.Capsule
import io.hermesh.android.ui.ConfirmAnchor
import io.hermesh.android.ui.Divider
import io.hermesh.android.ui.EnvironmentBadge
import io.hermesh.android.ui.MenuItem
import io.hermesh.android.ui.PageLoader
import io.hermesh.android.ui.PresentedSheet
import io.hermesh.android.ui.PullDownMenu
import io.hermesh.android.ui.Ripple
import io.hermesh.android.ui.SmallButton
import io.hermesh.android.ui.Sym
import io.hermesh.android.ui.T
import io.hermesh.android.ui.Type
import io.hermesh.android.ui.Unavailable
import io.hermesh.android.ui.colors
import io.hermesh.android.ui.confirmAnchor
import io.hermesh.android.ui.environmentState
import io.hermesh.android.ui.glass
import io.hermesh.android.ui.medium
import io.hermesh.android.ui.menuGroups
import io.hermesh.android.ui.reduceMotion
import io.hermesh.android.ui.tap
import io.hermesh.her.HerEnvState
import io.hermesh.her.HerMachine
import io.hermesh.her.herBusy
import io.hermesh.her.herEnvironments
import io.hermesh.her.herPick
import io.hermesh.her.herReachable
import io.hermesh.her.herState
import io.hermesh.her.herUnreadElsewhere
import io.hermesh.kit.L
import io.hermesh.sessions.Session
import io.hermesh.sessions.agoText
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch
import java.time.Instant

// The Her entry (docs/her-server.md §9): the conversation with Her, the environment's assistant, as the whole page,
// under her mark and her name; a tap on them opens her settings, where her environments are. The first run while Her
// runs nowhere. As iOS's HerView.swift.

@Composable
fun HerView() {
    val model = LocalModel.current
    val envs = herEnvironments(model.machines)
    val m = herPick(envs, model.her.machine)
    when {
        m != null -> androidx.compose.runtime.key(m.machineId) { HerPage(m) }
        model.hasWorld -> HerFirstRun()
        // The machines are not read yet: whether she runs is not known.
        else -> Box(Modifier.fillMaxSize().background(colors.background)) {
            PageLoader(L("Reading your machines…"), modifier = Modifier.fillMaxSize())
            Box(Modifier.statusBarsPadding().padding(horizontal = 16.dp, vertical = 5.dp)) { MenuButton() }
        }
    }
}

/**
 * One environment's Her: the menu button, her mark large in the middle with the capsule over its lower edge, and the
 * conversation scrolling under them, fading as it reaches them. The capsule says what goes on in this conversation
 * (docs/her-team.md §17); her mark opens her page, or closes ⌄'s list while it shows.
 */
@Composable
private fun HerPage(machine: HerMachine) {
    val model = LocalModel.current
    val chat = model.her.chat(machine.machineId, model = model)
    val state = herState(machine)
    var team by remember { mutableStateOf(false) }
    var header by remember { mutableIntStateOf(0) }
    val density = LocalDensity.current
    val headerDp = with(density) { header.toDp() }
    // A row opened, or a sheet: the panel is done.
    LaunchedEffect(model.path, model.sheet, model.drawerOpen) { team = false }
    LaunchedEffect(Unit) {
        model.her.machine = machine.machineId
        model.her.conversation = null
    }
    HerConnections(chat, machine)
    // Nothing is unread while the owner looks.
    val active = sceneActive()
    LaunchedEffect(chat.bot?.unread ?: 0, chat.envUp, active) { if (active) chat.markRead() }
    HerStage(chat, headerDp, team, { team = false }) {
        if (chat.bot != null) HerConversation(chat, machine, state, topPad = headerDp, elsewhere = true)
        else HerStatus(machine, state)
    }
    HerHeader(Modifier.onSizeChanged { header = it.height }, chat, machine, team, { showTeam(it) { team = it } }) {
        if (chat.bot != null) HerProgressButton(herProgressMarks(chat))
        PullDownMenu({ herMoreItems(model, machine) }) { open -> BarButton("ellipsis", L("More"), "her-more", onClick = open) }
    }
    HerAISharingAlert(chat)
}

/** ⋯: the environment's Remote Desktop and console, Her's settings. */
private fun herMoreItems(model: io.hermesh.android.AppModel, machine: HerMachine): List<MenuItem> {
    val out = mutableListOf<MenuItem>()
    if (!machine.local && machine.online && machine.hasRemoteDesktop) {
        out += MenuItem.Action(L("Remote Desktop"), "display", id = "her-more-remote-desktop") { model.openRemoteDesktop(machine) }
        out += MenuItem.Divider
    }
    out += MenuItem.Action(L("Manage Configuration"), "arrow.up.right.square", enabled = herReachable(machine), id = "her-more-console") { model.path = model.path + Route.HerConsole }
    out += MenuItem.Action(L("Her’s Settings"), "gearshape", id = "her-more-settings") { model.path = model.path + Route.HerSettings }
    return out
}

private fun showTeam(on: Boolean, set: (Boolean) -> Unit) {
    if (on) hideKeyboard()
    set(on)
}

/**
 * What a Her page shows under its header: the conversation (or her status) as the whole page, the band at the top
 * where it fades out under the header, and ⌄'s list of tasks over it.
 */
@Composable
private fun HerStage(chat: HerChat, header: Dp, team: Boolean, closeTeam: () -> Unit, content: @Composable () -> Unit) {
    val p = colors
    Box(Modifier.fillMaxSize().background(p.background)) {
        content()
        // Scrolled up, the conversation fades out in a short band at the header's lower edge and is gone under her
        // mark, the buttons and the clock.
        val fade = 20.dp
        val solid = (header - fade).coerceAtLeast(WindowInsets.statusBars.asPaddingValues().calculateTopPadding())
        Column(Modifier.fillMaxWidth()) {
            Box(Modifier.fillMaxWidth().height(solid).background(p.background))
            Box(Modifier.fillMaxWidth().height(fade).background(Brush.verticalGradient(listOf(p.background, p.background.copy(alpha = 0f)))))
        }
        // Over the conversation and its composer, under the capsule, not dimming them: the list grows from the capsule.
        HerTaskListOverlay(team, chat, header + 6.dp, closeTeam)
    }
}

/** Her's header: the menu or back button, her mark large in the middle with the capsule over its lower edge, the page's buttons. */
@Composable
private fun HerHeader(
    modifier: Modifier,
    chat: HerChat,
    machine: HerMachine,
    team: Boolean,
    setTeam: (Boolean) -> Unit,
    leading: @Composable () -> Unit = { MenuButton() },
    openSettings: () -> Unit = {},
    trailing: @Composable () -> Unit,
) {
    val model = LocalModel.current
    Box(modifier.fillMaxWidth().statusBarsPadding().padding(start = 16.dp, end = 16.dp, top = 5.dp, bottom = 4.dp)) {
        Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.spacedBy(8.dp), verticalAlignment = Alignment.CenterVertically) {
            leading()
            Spacer(Modifier.weight(1f))
            trailing()
        }
        Column(Modifier.align(Alignment.TopCenter), verticalArrangement = Arrangement.spacedBy((-16).dp), horizontalAlignment = Alignment.CenterHorizontally) {
            Box(
                Modifier.zIndex(1f).size(72.dp).tap(
                    id = "her-avatar",
                    label = chat.bot?.name ?: "Her",
                ) {
                    // Over the panel, it closes it: her page would open from under it.
                    if (team) setTeam(false) else {
                        openSettings()
                        model.path = model.path + Route.HerSettings
                    }
                },
                contentAlignment = Alignment.Center,
            ) {
                HerArrival()
                HerAvatar(72.dp, busy = chat.live?.let(::herBusy) ?: false, greet = true)
            }
            HerCapsule(chat, machine, chat.bot?.name ?: "Her", team, setTeam)
        }
    }
}

/**
 * Her's connections while a page of hers shows the environment (docs/her-server.md §5.1): the environment's, while
 * her runs there; the conversation's, opened again when what it follows changes; and what this phone keeps.
 */
@Composable
fun HerConnections(chat: HerChat, machine: HerMachine) {
    val running = herReachable(machine) && machine.her.running
    // A task conversation whose id Her has not created yet ("") never opens her main conversation.
    val bot = if (chat.conversation == "") null else chat.bot?.id
    val session = chat.conversation ?: chat.bot?.sessionID
    val following = HerChat.Following(bot = bot, session = session, conversation = chat.conversation, running = running, modelReady = machine.her.modelReady)
    LaunchedEffect(chat) { if (chat.isMainConversation && chat.kept == null) chat.loadKept() }
    LaunchedEffect(following) {
        if (chat.isMainConversation && chat.kept == null) chat.loadKept()
        val b = if (chat.conversation == "") null else chat.bot?.id
        val s = chat.conversation ?: chat.bot?.sessionID
        chat.hold(HerChat.Following(bot = b, session = s, conversation = chat.conversation, running = running, modelReady = machine.her.modelReady))
    }
    LaunchedEffect(herReachable(machine)) { chat.refreshWaiting() }
    // Delivered meanwhile: what waits is asked for again as the conversation grows.
    LaunchedEffect(chat.live?.entries?.size) { if (chat.waiting.isNotEmpty()) chat.refreshWaiting() }
}

/**
 * Over Her's box while she runs on more than one machine (docs/her-team.md §17): the machine shown, opening the
 * environments (each with what is unread there, the one shown checked, then Add Environment); beside it another one
 * with something unread, the most first, which goes there.
 */
@Composable
fun HerEnvPlace(machine: HerMachine, dimmed: Boolean = false) {
    val model = LocalModel.current
    val p = colors
    val envs = herEnvironments(model.machines)
    if (envs.size <= 1) return
    var picking by remember { mutableStateOf(false) }
    var adding by remember { mutableStateOf(false) }
    var anchor by remember { mutableStateOf(Rect.Zero) }
    val lit = model.environmentState(machine).isLit
    val quiet = dimmed && !picking
    fun go(id: String) {
        if (id != machine.machineId) model.her.machine = id
    }
    Row(
        Modifier.fillMaxWidth().padding(start = 18.dp, end = 18.dp, bottom = 8.dp).alpha(if (quiet) 0.24f else 1f),
        horizontalArrangement = Arrangement.spacedBy(6.dp),
        verticalAlignment = Alignment.CenterVertically,
    ) {
        Row(
            Modifier.onGloballyPositioned { anchor = it.boundsInWindow() }.height(32.dp).background(p.secondaryBackground, Capsule)
                .tap(id = "her-env", label = machine.machineName) { picking = true }.padding(horizontal = 10.dp),
            horizontalArrangement = Arrangement.spacedBy(6.dp),
            verticalAlignment = Alignment.CenterVertically,
        ) {
            EnvironmentBadge(machine, BadgeSize.SM, tiled = false)
            T(machine.machineName, Modifier.widthIn(max = 160.dp), style = Type.footnote.medium, color = if (lit) p.label else p.secondaryLabel, maxLines = 1, overflow = TextOverflow.MiddleEllipsis)
            Sym("chevron.down", 10.dp, color = p.tertiaryLabel)
        }
        herUnreadElsewhere(model.machines, machine.machineId).firstOrNull()?.let { e ->
            Row(
                Modifier.height(30.dp).background(p.secondaryBackground, Capsule).tap(id = "her-elsewhere") { go(e.machineId) }.padding(horizontal = 10.dp),
                horizontalArrangement = Arrangement.spacedBy(6.dp),
                verticalAlignment = Alignment.CenterVertically,
            ) {
                EnvironmentBadge(e, BadgeSize.SM, tiled = false)
                T(L("%lld unread on %@", e.her.unread.toLong(), e.machineName), style = Type.footnote, color = p.secondaryLabel, maxLines = 1)
            }
        }
        Spacer(Modifier.weight(1f))
    }
    if (picking) {
        EnvironmentPopover(anchor, { picking = false }) {
            for (e in envs) {
                EnvironmentPopoverRow(e, e.machineId == machine.machineId, "her-env-${e.machineName}", trailingCount = e.her.unread.takeIf { it > 0 }) {
                    picking = false
                    go(e.machineId)
                }
            }
            Divider(Modifier.padding(vertical = 4.dp))
            Row(
                Modifier.fillMaxWidth().heightIn(min = 40.dp).tap(id = "her-env-add") {
                    picking = false
                    adding = true
                }.padding(horizontal = 14.dp),
                horizontalArrangement = Arrangement.spacedBy(10.dp),
                verticalAlignment = Alignment.CenterVertically,
            ) {
                Box(Modifier.width(14.dp)) { Sym("plus", 13.dp, color = p.label) }
                T(L("Add Environment…"), style = Type.subheadline)
            }
        }
    }
    PresentedSheet(adding, { adding = false }, id = "her-add-sheet") { HerAddSheet { adding = false } }
}

/**
 * A conversation of the owner's with Her besides her main one, opened from the task list
 * (docs/her-conversations.md §3.2): Her's chat on that conversation, under the same header as her main page, plus ⋯
 * for this conversation's actions and Her's settings.
 */
@Composable
fun HerConversationPage(sessionID: String, isRoot: Boolean) {
    val model = LocalModel.current
    val session = model.session(sessionID)
    val machine = session?.let { s -> model.machines.firstOrNull { it.machineId == s.machineId } }
    if (session == null || machine == null) {
        HerLoadingPage(isRoot)
        return
    }
    val convID = session.providerSessionRef
    val chat = model.her.chat(machine.machineId, conversation = convID, model = model)
    val state = herState(machine)
    var team by remember { mutableStateOf(false) }
    var header by remember { mutableIntStateOf(0) }
    val headerDp = with(LocalDensity.current) { header.toDp() }
    var renaming by remember { mutableStateOf(false) }
    var archiving by remember { mutableStateOf(false) }
    var deleting by remember { mutableStateOf(false) }
    val anchor = remember { ConfirmAnchor() }
    LaunchedEffect(model.path, model.sheet, model.drawerOpen) { team = false }
    LaunchedEffect(convID) {
        model.her.machine = machine.machineId
        model.her.conversation = convID.ifEmpty { null }
    }
    LaunchedEffect(archiving, deleting) { if (archiving || deleting) hideKeyboard() }
    HerConnections(chat, machine)
    val archived = session.status == hermesh.session.v1.SessionOuterClass.SessionStatus.SESSION_STATUS_ARCHIVED
    HerStage(chat, headerDp, team, { team = false }) {
        when {
            chat.bot != null && convID.isNotEmpty() -> HerConversation(chat, machine, state, topPad = headerDp, archived = archived)
            session.offlineQueued -> HerOfflineQueued(session, machine, headerDp)
            else -> HerStatus(machine, state)
        }
    }
    val nav = io.hermesh.android.ui.LocalNav.current
    Column(Modifier.onSizeChanged { header = it.height }) {
        HerHeader(
            Modifier, chat, machine, team, { showTeam(it) { team = it } },
            leading = { if (!isRoot && nav.canPop) BarButton("chevron.left", L("Back"), "BackButton", onClick = nav.pop) else MenuButton() },
            openSettings = { model.her.machine = machine.machineId },
        ) {
            if (chat.bot != null && convID.isNotEmpty()) HerProgressButton(herProgressMarks(chat))
            PullDownMenu({
                // The order of every session menu: what moves it on; pin, rename, archive; delete. Then Her's own.
                val moves = continueOnItems(model, session).toMutableList()
                if (!machine.local && machine.online && machine.hasRemoteDesktop) {
                    moves += MenuItem.Action(L("Remote Desktop"), "display", id = "session-remote-desktop") { model.openRemoteDesktop(machine) }
                }
                val out = menuGroups(moves, sessionActions(model, session, isChild = false, rename = { renaming = true }, archive = { archiving = true }, delete = { deleting = true }, continueOn = false)).toMutableList()
                out += MenuItem.Divider
                out += MenuItem.Action(L("Her’s Settings"), "gearshape", id = "her-conversation-settings") {
                    model.her.machine = machine.machineId
                    model.path = model.path + Route.HerSettings
                }
                out
            }, Modifier.confirmAnchor(anchor)) { open -> BarButton("ellipsis", L("More"), "session-more", onClick = open) }
        }
        if (archived) Box(Modifier.padding(horizontal = 16.dp)) { ArchivedNote(session) }
    }
    SessionDialogs(session, renaming, { renaming = false }, archiving, { archiving = false }, deleting, { deleting = false }, anchor)
    HerAISharingAlert(chat)
}

@Composable
private fun HerLoadingPage(isRoot: Boolean) {
    val nav = io.hermesh.android.ui.LocalNav.current
    Box(Modifier.fillMaxSize().background(colors.background)) {
        PageLoader(L("Reading the conversation…"), bare = true, modifier = Modifier.fillMaxSize())
        Box(Modifier.statusBarsPadding().padding(horizontal = 16.dp, vertical = 5.dp)) {
            if (!isRoot && nav.canPop) BarButton("chevron.left", L("Back"), "BackButton", onClick = nav.pop) else MenuButton()
        }
    }
}

/** A conversation started while its machine was away: the message waiting for it, and the connection's line. */
@Composable
private fun HerOfflineQueued(session: Session, machine: HerMachine, top: Dp) {
    val model = LocalModel.current
    val scope = rememberCoroutineScope()
    var prompt by remember { mutableStateOf<Triple<String, Instant?, List<hermesh.session.v1.SessionOuterClass.AttachmentRef>>?>(null) }
    LaunchedEffect(session.sessionId, session.offlineQueued) {
        if (!session.offlineQueued || session.providerSessionRef.isNotEmpty()) return@LaunchedEffect
        val res = runCatching { model.api?.getSession(session.sessionId, cachedOnly = true) }.getOrNull() ?: return@LaunchedEffect
        val item = res.projection.itemsList.firstOrNull { it.kind == hermesh.session.v1.SessionOuterClass.TurnItemKind.TURN_ITEM_KIND_USER_MESSAGE }
        prompt = if (item != null) {
            Triple(item.text, if (item.hasCreatedAt()) Instant.ofEpochSecond(item.createdAt.seconds, item.createdAt.nanos.toLong()) else null, item.attachmentsList)
        } else {
            res.projection.runsList.firstOrNull()?.let { run ->
                Triple(run.prompt, if (run.hasCreatedAt()) Instant.ofEpochSecond(run.createdAt.seconds, run.createdAt.nanos.toLong()) else null, run.attachmentsList)
            }
        }
    }
    val reachable = machine.local || (model.status.relayConnected && machine.online && machine.unreachable.isEmpty())
    LazyColumn(
        Modifier.fillMaxSize(),
        reverseLayout = true,
        contentPadding = PaddingValues(start = 20.dp, end = 20.dp, top = top + 13.dp, bottom = 21.dp),
        verticalArrangement = Arrangement.spacedBy(13.dp, Alignment.Bottom),
    ) {
        item { ConnectionLine(machine, reachable) }
        prompt?.let { pr ->
            item {
                PromptBubble(
                    pr.first, pr.second, attachments = pr.third, sessionID = session.sessionId, machineID = session.machineId, faded = true,
                    note = PromptNote.Kind.Waiting(machine.machineName) { scope.launch { model.delete(session) } },
                )
            }
        }
    }
}

/**
 * Progress, at the top right of Her's conversation: the work she sent out to her sub-agents (docs/her-team.md §15),
 * marked orange while one waits for the owner, else blue while one is at work.
 */
@Composable
private fun HerProgressButton(marks: Pair<Int, Int>) {
    val model = LocalModel.current
    val p = colors
    val (waiting, running) = marks
    val dot = if (waiting > 0) p.orange else if (running > 0) p.accent else null
    val label = when {
        waiting > 0 -> L("Progress, %lld waiting for you", waiting.toLong())
        running > 0 -> L("Progress, %lld at work", running.toLong())
        else -> L("Progress")
    }
    Box(Modifier.size(44.dp).glass(CircleShape).tap(id = "her-progress", label = label) { model.path = model.path + Route.Progress }, contentAlignment = Alignment.Center) {
        Sym("waveform.path.ecg", 19.dp, color = p.label)
        if (dot != null) Box(Modifier.align(Alignment.TopEnd).padding(top = 11.dp, end = 9.dp).size(8.dp).background(dot, CircleShape))
    }
}

/** How many of Her's sub-agents wait for the owner, and how many are at work. */
fun herProgressMarks(chat: HerChat): Pair<Int, Int> {
    val all = chat.progress.flatMap { it.tasks }.map { t ->
        when (t) {
            is io.hermesh.her.HerProgressTask.Agent -> io.hermesh.her.herAgentState(t.launch)
        }
    }
    return all.count { it == io.hermesh.her.HerAgentState.WAITING } to
        all.count { it == io.hermesh.her.HerAgentState.RUNNING || it == io.hermesh.her.HerAgentState.STARTING }
}

/** In place of the conversation while the environment has none to show: Her starting there, failing to, or the machine away. */
@Composable
private fun HerStatus(machine: HerMachine, state: HerEnvState) {
    val model = LocalModel.current
    val name = machine.machineName
    Box(Modifier.fillMaxSize(), contentAlignment = Alignment.Center) {
        when (state) {
            is HerEnvState.Offline -> Unavailable(
                "wifi.slash", L("%@ is offline", name),
                state.lastSeen?.let { L("Her’s conversation is kept on that machine; it shows here once the machine is back. Last online %@.", agoText(it, model.now)) }
                    ?: L("Her’s conversation is kept on that machine; it shows here once the machine is back."),
            )
            is HerEnvState.Failed -> Unavailable("exclamationmark.triangle", L("Her couldn’t start on %@", name), state.error) { HerWayOut() }
            HerEnvState.Starting -> HerStarting(name)
            else -> PageLoader(L("Reading the conversation…"), bare = true, modifier = Modifier.fillMaxSize())
        }
    }
}

/** Her starting on a machine; past the while it usually takes, it says so, and what the owner can do meanwhile. */
@Composable
private fun HerStarting(name: String) {
    var long by remember { mutableStateOf(false) }
    LaunchedEffect(Unit) {
        delay(15_000)
        long = true
    }
    Column(Modifier.fillMaxSize(), verticalArrangement = Arrangement.Center, horizontalAlignment = Alignment.CenterHorizontally) {
        PageLoader(L("Her is starting on %@…", name), modifier = Modifier.heightIn(min = 120.dp))
        AnimatedVisibility(long, enter = fadeIn(), exit = fadeOut()) {
            Column(Modifier.padding(horizontal = 32.dp).testTag("her-starting-long"), horizontalAlignment = Alignment.CenterHorizontally, verticalArrangement = Arrangement.spacedBy(16.dp)) {
                T(
                    L("This is taking longer than usual. You can keep waiting, look at Her’s settings, or run her on another machine."),
                    style = Type.footnote, color = colors.secondaryLabel, align = TextAlign.Center,
                )
                HerWayOut()
            }
        }
    }
}

/** Where the owner can go while Her doesn't run where she was turned on: her settings, or another machine to run her on. */
@Composable
private fun HerWayOut() {
    val model = LocalModel.current
    var adding by remember { mutableStateOf(false) }
    Column(horizontalAlignment = Alignment.CenterHorizontally, verticalArrangement = Arrangement.spacedBy(10.dp)) {
        SmallButton(L("Her’s Settings"), look = ButtonLook.GLASS, id = "her-status-settings") { model.path = model.path + Route.HerSettings }
        SmallButton(L("Turn On Her on Another Machine…"), look = ButtonLook.GLASS, id = "her-status-another") { adding = true }
    }
    PresentedSheet(adding, { adding = false }, id = "her-add-sheet") { HerAddSheet { adding = false } }
}

/** The first-use disclosure of what Her shares with the AI model service, before her first message goes. */
@Composable
fun HerAISharingAlert(chat: HerChat) {
    val consent = chat.aiConsentPrompt ?: return
    val data = L("Data: messages, chat history, images, attachment contents, memory, and tool results, which may include data from connected services.\n\nPurpose: generate replies and perform Her’s tasks, including scheduled tasks on your computer.\n\nNote: Her sends data through your computer to the AI model service configured there, including any custom provider or gateway.")
    Alert(
        L("Share data with third-party AI?"),
        if (consent.provider != null && consent.model != null) L("Provider: %@\nModel: %@\n\nData: messages, chat history, images, attachment contents, memory, and tool results, which may include data from connected services.\n\nPurpose: generate replies and perform Her’s tasks, including scheduled tasks on your computer.\n\nNote: Her sends data through your computer to the AI model service configured there, including any custom provider or gateway.", consent.provider, consent.model) else data,
        dismiss = { chat.aiConsentPrompt = null },
        buttons = listOf(AlertButton(L("Allow AI Sharing")) { consent.allow() }, AlertButton(L("Don’t Allow"), AlertButton.Role.CANCEL)),
    )
}

/**
 * Her met for the first time, right after the first run (docs/cold-start-iphone.md): a soft pink and blue light
 * behind her and a thin ring, once, gone in about three seconds.
 */
@Composable
private fun HerArrival() {
    val model = LocalModel.current
    if (!model.arrived) return
    val still = reduceMotion()
    var glow by remember { mutableStateOf(false) }
    val alpha by androidx.compose.animation.core.animateFloatAsState(if (glow && !still) 1f else 0f, tween(1200), label = "arrival")
    LaunchedEffect(Unit) {
        glow = true
        delay(1800)
        glow = false
        delay(1200)
        model.arrived = false
    }
    // Behind her, as a background: it takes no room of its own, and the rings start at her size.
    Box(Modifier.requiredSize(180.dp), contentAlignment = Alignment.Center) {
        Box(
            Modifier.size(180.dp).alpha(alpha).drawBehind {
                for (i in 0..1) {
                    val c = if (i == 0) Color(0.7f, 0.74f, 0.95f) else Color(1f, 0.64f, 0.75f)
                    val center = Offset(size.width / 2 + (if (i == 0) -26 else 26).dp.toPx(), size.height / 2 + 6.dp.toPx())
                    drawCircle(Brush.radialGradient(listOf(c.copy(alpha = 0.55f), Color.Transparent), center, 90.dp.toPx()), 90.dp.toPx(), center)
                }
            },
        )
        Ripple(Color(0.8f, 0.83f, 0.98f), Modifier.size(72.dp), delay = 0.4)
    }
}

/** The task list over the conversation, grown from the capsule; a tap anywhere else closes it. */
@Composable
private fun HerTaskListOverlay(shown: Boolean, chat: HerChat, top: Dp, close: () -> Unit) {
    val still = reduceMotion()
    AnimatedVisibility(shown, enter = fadeIn(tween(150)), exit = fadeOut(tween(150))) {
        Box(Modifier.fillMaxSize()) {
            Box(Modifier.fillMaxSize().tap(id = "her-tasks-close", label = L("Close"), pressedAlpha = 1f, onClick = close))
            AnimatedVisibility(
                shown,
                Modifier.align(Alignment.TopCenter).padding(top = top),
                enter = if (still) fadeIn() else scaleIn(tween(300), 0.6f, TransformOrigin(0.5f, 0f)) + fadeIn(),
                exit = if (still) fadeOut() else scaleOut(tween(200), 0.6f, TransformOrigin(0.5f, 0f)) + fadeOut(),
            ) { HerTaskList(chat, close) }
        }
    }
}
