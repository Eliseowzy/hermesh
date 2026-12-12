package io.hermesh.android.onboarding

import androidx.activity.compose.BackHandler
import androidx.compose.animation.AnimatedContent
import androidx.compose.animation.core.tween
import androidx.compose.animation.slideInHorizontally
import androidx.compose.animation.slideOutHorizontally
import androidx.compose.animation.togetherWith
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.horizontalScroll
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ColumnScope
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.navigationBarsPadding
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.text.selection.SelectionContainer
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.SideEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.key
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.runtime.snapshotFlow
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.unit.dp
import hermesh.identity.v1.Identity
import hermesh.local.v1.Local
import hermesh.session.v1.SessionOuterClass
import io.hermesh.android.AppPrefs
import io.hermesh.android.Guide
import io.hermesh.android.LocalModel
import io.hermesh.android.Route
import io.hermesh.android.SheetKind
import io.hermesh.android.getSession
import io.hermesh.android.links.MachineAgentView
import io.hermesh.android.links.sortedAgents
import io.hermesh.android.platformText
import io.hermesh.android.sheets.ConnectMethod
import io.hermesh.android.sheets.CopyShareButtons
import io.hermesh.android.sheets.HostedSheet
import io.hermesh.android.sheets.INSTALL
import io.hermesh.android.sheets.PersonalAgentKind
import io.hermesh.android.sheets.ScopeChoice
import io.hermesh.android.sheets.ScopePage
import io.hermesh.android.sheets.ScopePageView
import io.hermesh.android.sheets.SheetContent
import io.hermesh.android.sheets.codingAgentIDs
import io.hermesh.android.sheets.connectMessage
import io.hermesh.android.sheets.firstTaskPrompt
import io.hermesh.android.sheets.scopeRows
import io.hermesh.android.subscribeSession
import io.hermesh.android.ui.AgentLogo
import io.hermesh.android.ui.BarButton
import io.hermesh.android.ui.Capsule
import io.hermesh.android.ui.DigitTiles
import io.hermesh.android.ui.Field
import io.hermesh.android.ui.GuideButton
import io.hermesh.android.ui.GuideCaption
import io.hermesh.android.ui.GuideCard
import io.hermesh.android.ui.GuideChoice
import io.hermesh.android.ui.GuideDivider
import io.hermesh.android.ui.GuideLink
import io.hermesh.android.ui.GuidePage
import io.hermesh.android.ui.GuidePart
import io.hermesh.android.ui.GuideTile
import io.hermesh.android.ui.GuideWaiting
import io.hermesh.android.ui.LabeledRow
import io.hermesh.android.ui.ListRow
import io.hermesh.android.ui.MarkMotion
import io.hermesh.android.ui.MovingMark
import io.hermesh.android.ui.NavStack
import io.hermesh.android.ui.Page
import io.hermesh.android.ui.SmallButton
import io.hermesh.android.ui.Sym
import io.hermesh.android.ui.T
import io.hermesh.android.ui.ToastView
import io.hermesh.android.ui.Type
import io.hermesh.android.ui.Unavailable
import io.hermesh.android.ui.WaitingMark
import io.hermesh.android.ui.bold
import io.hermesh.android.ui.colors
import io.hermesh.android.ui.copyText
import io.hermesh.android.ui.glass
import io.hermesh.android.ui.medium
import io.hermesh.android.ui.monospaced
import io.hermesh.android.ui.press
import io.hermesh.android.ui.reduceMotion
import io.hermesh.android.ui.section
import io.hermesh.android.ui.semibold
import io.hermesh.android.ui.shareText
import io.hermesh.android.ui.tap
import io.hermesh.kit.L
import io.hermesh.sessions.agentTitle
import io.hermesh.sessions.applySessionEvent
import io.hermesh.sessions.dateOf
import io.hermesh.sessions.isActive
import kotlinx.coroutines.delay
import kotlinx.coroutines.flow.drop
import kotlinx.coroutines.launch

// After this phone set an owner up (GuideView.swift; docs/onboarding.md §5): a computer (a Mac, or Linux), its coding
// agents and a project, an agent connected, and its first task. Later leaves the rest to Get Started.

/** A page of the guide, as it is kept to come back to (Guide.STEP_KEY). */
private sealed class GuideStep {
    data object Computer : GuideStep()
    data object Mac : GuideStep()
    data object Linux : GuideStep()
    data class Agents(val machine: String) : GuideStep()
    data object Connect : GuideStep()
    data class TryIt(val client: String) : GuideStep()

    val saved: String
        get() = when (this) {
            Computer -> "computer"
            Mac -> "mac"
            Linux -> "linux"
            is Agents -> "agents:$machine"
            Connect -> "connect"
            is TryIt -> "try:$client"
        }

    companion object {
        fun of(saved: String?): GuideStep? {
            val parts = saved?.split(":", limit = 2) ?: return null
            val arg = parts.getOrNull(1)
            return when (parts[0]) {
                "computer" -> Computer.takeIf { arg == null }
                "mac" -> Mac.takeIf { arg == null }
                "linux" -> Linux.takeIf { arg == null }
                "agents" -> arg?.let(::Agents)
                "connect" -> Connect.takeIf { arg == null }
                "try" -> arg?.let(::TryIt)
                else -> null
            }
        }
    }
}

private const val MAC_DOWNLOAD = "https://hermesh.io/download/mac"

/** The agents the CLI connects: the first agent comes that way, zero trust (docs/connect-methods.md). */
private val cliKinds = PersonalAgentKind.all.filter { !it.blocked(ConnectMethod.CLI) }

@Composable
fun GuideView() {
    val model = LocalModel.current
    val context = LocalContext.current
    val still = reduceMotion()
    var step by remember { mutableStateOf(GuideStep.of(AppPrefs.string(Guide.STEP_KEY))) }
    var forward by remember { mutableStateOf(true) }
    var path by remember { mutableStateOf(emptyList<Route>()) }
    // What was there when the step began: the machine or agent that joins after it is the one the guide goes on with.
    var knownMachines by remember { mutableStateOf(emptySet<String>()) }
    var knownClients by remember { mutableStateOf(emptySet<String>()) }
    var scanning by remember { mutableStateOf(false) }
    var kind by remember { mutableStateOf(cliKinds[0]) }

    // Where to start, or to come back to from Get Started: the first part not done.
    fun firstStep(): GuideStep {
        val m = model.machines.firstOrNull() ?: return GuideStep.Computer
        if (model.projects.isEmpty()) return GuideStep.Agents(m.machineId)
        val c = model.clients.firstOrNull { !it.revoked } ?: return GuideStep.Connect
        return GuideStep.TryIt(c.clientId)
    }

    // A request this step waits for opens to approve as soon as it comes.
    fun askToApprove() {
        if (model.sheet != null) return
        val kinds = when (step) {
            GuideStep.Mac -> setOf(Identity.PairingKind.PAIRING_KIND_DEVICE, Identity.PairingKind.PAIRING_KIND_MACHINE)
            GuideStep.Linux -> setOf(Identity.PairingKind.PAIRING_KIND_MACHINE)
            GuideStep.Connect -> setOf(Identity.PairingKind.PAIRING_KIND_CLIENT)
            else -> return
        }
        model.pairings.firstOrNull { it.kind in kinds }?.let { model.sheet = SheetKind.Pairing(it.code) }
    }

    fun go(next: GuideStep, back: Boolean = false) {
        forward = !back
        when (next) {
            GuideStep.Mac, GuideStep.Linux -> knownMachines = model.machines.map { it.machineId }.toSet()
            GuideStep.Connect -> knownClients = model.clients.map { it.clientId }.toSet()
            else -> {}
        }
        step = next
        askToApprove()
    }

    fun putOff() {
        AppPrefs.set(Guide.STEP_KEY, "")
        AppPrefs.set(Guide.KEY, Guide.LATER)
    }

    // A request approved and its sheet closed: on to what comes next.
    fun moveOn() {
        when (step) {
            GuideStep.Mac, GuideStep.Linux ->
                model.machines.firstOrNull { it.machineId !in knownMachines }?.let { go(GuideStep.Agents(it.machineId)) }
            GuideStep.Connect ->
                model.clients.firstOrNull { it.clientId !in knownClients && !it.revoked }?.let { go(GuideStep.TryIt(it.clientId)) }
            else -> {}
        }
    }

    LaunchedEffect(Unit) { if (step == null) step = firstStep() }
    LaunchedEffect(step) { step?.let { AppPrefs.set(Guide.STEP_KEY, it.saved) } }
    // As they change, not as they are when the guide opens (iOS's onChange): back on a page after the system ended
    // the app, what was there before is not new.
    LaunchedEffect(Unit) { snapshotFlow { model.pairings.map { it.code } }.drop(1).collect { askToApprove() } }
    LaunchedEffect(Unit) { snapshotFlow { model.sheet == null }.drop(1).collect { closed -> if (closed) moveOn() } }

    suspend fun rescan(machineID: String) {
        if (scanning) return
        scanning = true
        model.recheck(machineID)
        scanning = false
    }

    // A Mac, or Linux.
    @Composable
    fun computer() = GuidePage(
        L("Where does your code live?"), part = GuidePart.COMPUTER,
        footer = { GuideLink(L("Set Up Later"), id = "set-up-later") { putOff() } },
    ) {
        GuideCard {
            GuideChoice("laptopcomputer", "Mac", id = "computer-mac") { go(GuideStep.Mac) }
            GuideDivider()
            GuideChoice("server.rack", "Linux", L("Servers, VPS"), id = "computer-linux") { go(GuideStep.Linux) }
        }
    }

    @Composable
    fun numbered(n: Int, content: @Composable ColumnScope.() -> Unit) {
        Row(Modifier.fillMaxWidth().padding(horizontal = 16.dp, vertical = 12.dp), horizontalArrangement = Arrangement.spacedBy(12.dp)) {
            Box(Modifier.size(24.dp).background(colors.accent.copy(alpha = 0.12f), CircleShape), contentAlignment = Alignment.Center) {
                T("$n", style = Type.footnote.bold, color = colors.accent)
            }
            Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(2.dp), content = content)
        }
    }

    @Composable
    fun mac() = GuidePage(
        L("Install Hermesh on your Mac"), part = GuidePart.COMPUTER, back = { go(GuideStep.Computer, back = true) }, later = { putOff() },
        footer = { GuideWaiting(L("Waiting for your Mac to sign in…")) },
    ) {
        GuideCard {
            numbered(1) {
                T(L("Download Hermesh for Mac"), style = Type.body.semibold)
                T("hermesh.io/download/mac", style = Type.subheadline.monospaced, color = colors.secondaryLabel)
                Row(Modifier.fillMaxWidth().padding(top = 8.dp), horizontalArrangement = Arrangement.spacedBy(10.dp)) {
                    GlassAction(L("Copy Link"), "doc.on.doc", "copy-link", Modifier.weight(1f)) { copyText(context, MAC_DOWNLOAD, model) }
                    // The system's share panel, where iOS offers AirDrop.
                    GlassAction(L("Share…"), "square.and.arrow.up", "share-link", Modifier.weight(1f)) { shareText(context, MAC_DOWNLOAD) }
                }
            }
            GuideDivider(52.dp)
            numbered(2) {
                if (model.status.hosted) {
                    T(L("Sign in with the same account"), style = Type.body.semibold)
                    if (model.status.account.isNotEmpty()) T(model.status.account, style = Type.subheadline, color = colors.secondaryLabel)
                } else {
                    T(L("Choose Use Your Own Server… and type"), style = Type.body.semibold)
                    SelectionContainer { T(model.status.connectAddress, style = Type.subheadline.monospaced, color = colors.secondaryLabel) }
                }
            }
        }
    }

    @Composable
    fun linux() {
        val hosted = model.status.hosted
        // Without the official service, the address in the command brings its request here by itself.
        val command = if (hosted) INSTALL else "$INSTALL -s -- ${model.status.connectAddress}"
        GuidePage(
            L("Install Hermesh on Linux"), part = GuidePart.COMPUTER, back = { go(GuideStep.Computer, back = true) }, later = { putOff() },
            footer = {
                if (hosted) {
                    GuideButton(L("Scan the QR Code"), symbol = "qrcode.viewfinder", id = "scan") { model.sheet = SheetKind.Scan }
                } else {
                    GuideWaiting(L("Waiting for that machine to connect…"))
                }
                GuideLink(L("Enter the Pairing Code…"), id = "enter-code") { model.sheet = SheetKind.EnterCode }
            },
        ) {
            GuideCard { SelectionContainer { T(command, Modifier.fillMaxWidth().padding(14.dp), style = Type.footnote.monospaced) } }
            Box(Modifier.padding(horizontal = 16.dp)) { CopyShareButtons(command, L("Share…")) }
        }
    }

    // Its coding agents.
    @Composable
    fun agents(machineID: String) {
        val m = model.machines.firstOrNull { it.machineId == machineID }
        val name = m?.machineName ?: model.machineName(machineID)
        val sorted = sortedAgents(m?.status?.agentsList ?: emptyList())
        val found = sorted.installed
        val rest = codingAgentIDs.filter { id -> id != "gemini" && found.none { it.name == id } }
        val looking = scanning || sorted.checking.isNotEmpty()
        val online = m?.online == true
        // A machine looks for its coding agents when asked: just joined, with none listed, it is asked once (as its page does).
        LaunchedEffect(online) { if (online && m?.status?.agentsList?.isEmpty() == true) rescan(machineID) }
        GuidePage(
            L("Coding agents"), part = GuidePart.CODING_AGENT, back = { go(GuideStep.Computer, back = true) },
            footer = {
                GuideButton(L("Continue"), id = "agents-continue") { go(GuideStep.Connect) }
                GuideLink(
                    if (looking) L("Scanning %@…", name) else L("Rescan after installing on %@", name),
                    symbol = if (looking) null else "arrow.clockwise", id = "rescan", enabled = online && !looking,
                ) { model.scope.launch { rescan(machineID) } }
            },
        ) {
            GuideCaption(L("Found %lld on %@", found.size, name))
            GuideCard {
                if (found.isEmpty()) {
                    Row(Modifier.fillMaxWidth().heightIn(min = 56.dp), horizontalArrangement = Arrangement.spacedBy(10.dp, Alignment.CenterHorizontally), verticalAlignment = Alignment.CenterVertically) {
                        if (looking || !online) MovingMark(18.dp, MarkMotion.SEQ)
                        T(
                            when {
                                !online -> L("Waiting for %@ to connect…", name)
                                looking -> L("Scanning %@…", name)
                                else -> L("No coding agents yet")
                            },
                            color = colors.secondaryLabel,
                        )
                    }
                }
                found.forEachIndexed { i, a ->
                    if (i > 0) GuideDivider()
                    Row(
                        Modifier.fillMaxWidth().heightIn(min = 60.dp).tap(id = "agent-${a.name}") { path = path + Route.MachineAgent(machineID, a.name) }.padding(horizontal = 16.dp),
                        horizontalArrangement = Arrangement.spacedBy(12.dp), verticalAlignment = Alignment.CenterVertically,
                    ) {
                        AgentLogo(a.name, 32.dp)
                        Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(2.dp)) {
                            T(agentTitle(a.name))
                            if (!a.loggedIn) T(L("Not signed in"), style = Type.subheadline, color = colors.orange)
                            else T(L("Signed in"), style = Type.subheadline, color = colors.secondaryLabel)
                        }
                        Sym("chevron.right", 13.dp, color = colors.tertiaryLabel)
                    }
                }
            }
            GuideCaption(L("Also works with"))
            GuideCard {
                Column(Modifier.padding(horizontal = 8.dp, vertical = 16.dp), verticalArrangement = Arrangement.spacedBy(14.dp)) {
                    for (row in rest.chunked(5)) {
                        Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.spacedBy(4.dp)) {
                            for (id in row) {
                                Column(Modifier.weight(1f), horizontalAlignment = Alignment.CenterHorizontally, verticalArrangement = Arrangement.spacedBy(6.dp)) {
                                    AgentLogo(id, 40.dp)
                                    T(agentTitle(id), style = Type.caption2, color = colors.secondaryLabel, maxLines = 2, align = TextAlign.Center)
                                }
                            }
                            repeat(5 - row.size) { Spacer(Modifier.weight(1f)) }
                        }
                    }
                }
            }
        }
    }

    // An agent, and its first task.
    @Composable
    fun connect() {
        val text = connectMessage(model.status, kind.name(ConnectMethod.CLI))
        GuidePage(
            L("Connect your agent"), part = GuidePart.CONNECT,
            back = { model.machines.firstOrNull()?.let { go(GuideStep.Agents(it.machineId), back = true) } }, later = { putOff() },
            footer = { GuideWaiting(L("Waiting for it to connect…")) },
        ) {
            Row(Modifier.horizontalScroll(rememberScrollState()).padding(horizontal = 16.dp), horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                for (k in cliKinds) {
                    Row(
                        Modifier.height(44.dp).background(colors.secondaryGroupedBackground, Capsule)
                            .border(2.dp, if (kind == k) colors.accent else Color.Transparent, Capsule)
                            .tap(id = "kind-${k.id}") { kind = k }.padding(start = 8.dp, end = 14.dp),
                        horizontalArrangement = Arrangement.spacedBy(8.dp), verticalAlignment = Alignment.CenterVertically,
                    ) {
                        k.logo?.let { AgentLogo(it, 28.dp) }
                        T(k.name(ConnectMethod.CLI))
                    }
                }
            }
            GuideCaption(L("Send this to %@", kind.name(ConnectMethod.CLI)))
            GuideCard { SelectionContainer { T(text, Modifier.fillMaxWidth().padding(14.dp), style = Type.footnote.monospaced) } }
            Box(Modifier.padding(horizontal = 16.dp)) { CopyShareButtons(text, L("Send…")) }
            T(
                L("End-to-end encrypted · zero trust. A chat app such as ChatGPT connects through MCP instead, which you turn on in Grants."),
                Modifier.padding(horizontal = 20.dp), style = Type.footnote, color = colors.secondaryLabel,
            )
        }
    }

    @Composable
    fun tryIt(clientID: String) {
        val name = model.clientLabel(clientID)
        val first = model.sessions.filter { it.createdBy == clientID }.minByOrNull { dateOf(it.createdAt)?.toEpochMilli() ?: Long.MAX_VALUE }
        val prompt = firstTaskPrompt(model)
        val machine = model.machines.firstOrNull()
        GuidePage(
            L("Try it"), part = GuidePart.CONNECT, lede = L("Send this to %@", name),
            footer = {
                if (first != null && !first.isActive) {
                    GuideButton(L("Done"), id = "guide-done") {
                        AppPrefs.set(Guide.STEP_KEY, "")
                        AppPrefs.set(Guide.KEY, Guide.DONE)
                    }
                } else if (first == null) {
                    GuideWaiting(L("Waiting for it to start…"))
                }
            },
        ) {
            if (model.projects.isEmpty() && machine != null) {
                GuideCard {
                    Row(Modifier.fillMaxWidth().heightIn(min = 60.dp).padding(horizontal = 16.dp), horizontalArrangement = Arrangement.spacedBy(12.dp), verticalAlignment = Alignment.CenterVertically) {
                        GuideTile("folder")
                        T(L("Add a project first"), Modifier.weight(1f), style = Type.body.semibold)
                        SmallButton(L("Add…"), look = io.hermesh.android.ui.ButtonLook.PROMINENT, id = "try-add-project") { model.sheet = SheetKind.AddProject(machine.machineId) }
                    }
                }
            }
            GuideCard { SelectionContainer { T(prompt, Modifier.fillMaxWidth().padding(16.dp)) } }
            Box(Modifier.padding(horizontal = 16.dp)) { CopyShareButtons(prompt, L("Send…")) }
            if (first != null) {
                GuideCard {
                    Column(Modifier.fillMaxWidth().padding(16.dp).semantics(mergeDescendants = true) {}.testTag("first-session"), verticalArrangement = Arrangement.spacedBy(10.dp)) {
                        Row(horizontalArrangement = Arrangement.spacedBy(8.dp), verticalAlignment = Alignment.CenterVertically) {
                            AgentLogo(first.agent, 22.dp)
                            T("${agentTitle(first.agent)} · ${first.projectId}", Modifier.weight(1f), style = Type.subheadline, color = colors.secondaryLabel)
                            if (first.isActive) MovingMark(18.dp, MarkMotion.SEQ) else Sym("checkmark.circle.fill", 18.dp, color = colors.green)
                        }
                        FirstAnswer(first.sessionId)
                    }
                }
            }
        }
    }

    // The system's back does what the page's back button does.
    BackHandler(path.isEmpty() && (step == GuideStep.Mac || step == GuideStep.Linux || step is GuideStep.Agents || step == GuideStep.Connect)) {
        when (step) {
            GuideStep.Mac, GuideStep.Linux, is GuideStep.Agents -> go(GuideStep.Computer, back = true)
            else -> model.machines.firstOrNull()?.let { go(GuideStep.Agents(it.machineId), back = true) }
        }
    }

    Box(Modifier.fillMaxSize().background(colors.groupedBackground)) {
        NavStack(listOf<Any>(Unit) + path, pop = { path = path.dropLast(1) }) { e ->
            if (e is Route.MachineAgent) {
                MachineAgentView(e.machine, e.provider)
            } else {
                AnimatedContent(
                    step,
                    transitionSpec = {
                        val d = if (still) 0 else 400
                        (slideInHorizontally(tween(d)) { w -> if (forward) w else -w }) togetherWith (slideOutHorizontally(tween(d)) { w -> if (forward) -w else w })
                    },
                    label = "guide",
                ) { s ->
                    when (s) {
                        null -> Box(Modifier.fillMaxSize())
                        GuideStep.Computer -> computer()
                        GuideStep.Mac -> mac()
                        GuideStep.Linux -> linux()
                        is GuideStep.Agents -> agents(s.machine)
                        GuideStep.Connect -> connect()
                        is GuideStep.TryIt -> tryIt(s.client)
                    }
                }
            }
        }
        model.toast?.let { t ->
            Box(Modifier.align(Alignment.BottomCenter).navigationBarsPadding().padding(bottom = 24.dp)) { ToastView(t) { model.toast = null } }
        }
        // The guide's own sheets: a request it waits for, to approve here; the rest as the app shows them.
        var last by remember { mutableStateOf(model.sheet) }
        val shown = model.sheet ?: last
        SideEffect { if (model.sheet != null) last = model.sheet }
        HostedSheet(model.sheet != null, { model.sheet = null }) {
            if (shown != null) key(shown) {
                if (shown is SheetKind.Pairing) GuideApprovalSheet(shown.code) else SheetContent(shown)
            }
        }
    }
}

/** A glass capsule with a symbol and a word, side by side with another (a glass button). */
@Composable
private fun GlassAction(title: String, symbol: String, id: String, modifier: Modifier = Modifier, action: () -> Unit) {
    Row(
        modifier.height(40.dp).glass(Capsule).press(id = id, onClick = action),
        horizontalArrangement = Arrangement.spacedBy(6.dp, Alignment.CenterHorizontally), verticalAlignment = Alignment.CenterVertically,
    ) {
        Sym(symbol, 15.dp, color = colors.accent)
        T(title, style = Type.subheadline.medium, color = colors.accent, maxLines = 1)
    }
}

/** What the first session says, as it says it: its last message, from the session's events (lists leave it out). */
@Composable
private fun FirstAnswer(sessionID: String) {
    val model = LocalModel.current
    var text by remember { mutableStateOf("") }
    LaunchedEffect(sessionID) {
        val api = model.api ?: return@LaunchedEffect
        fun last(p: SessionOuterClass.SessionProjection) =
            p.itemsList.lastOrNull { it.kind == SessionOuterClass.TurnItemKind.TURN_ITEM_KIND_ASSISTANT_MESSAGE }?.text
        runCatching {
            var proj = api.getSession(sessionID).projection
            last(proj)?.let { text = it }
            api.subscribeSession(sessionID, afterSeq = proj.session.progress.lastEventSeq).collect { ev: SessionOuterClass.SessionEvent ->
                proj = applySessionEvent(ev, proj)
                last(proj)?.let { text = it }
            }
        }
    }
    T(text, style = Type.body)
}

/**
 * A request the guide waits for, to approve: a Mac or another device (a trusted device, maybe a machine too), a
 * machine, or an agent. Then the two digits to type on it, until it joins.
 */
@Composable
private fun GuideApprovalSheet(code: String) {
    val model = LocalModel.current
    val close = { model.sheet = null }
    var name by remember { mutableStateOf("") }
    val scope = remember { mutableStateOf(ScopeChoice(allProjects = true)) }
    var busy by remember { mutableStateOf(false) }
    var approving by remember { mutableStateOf<Local.PairingDetails?>(null) }
    // Approved: who joins, the digits to type there, and how to tell it joined.
    var joining by remember { mutableStateOf<Triple<String, String, String?>?>(null) }
    var pages by remember { mutableStateOf(emptyList<ScopePage>()) }
    val pairing = model.pairings.firstOrNull { it.code == code } ?: approving
    LaunchedEffect(Unit) { pairing?.let { name = it.label } }

    fun approve(p: Local.PairingDetails) {
        busy = true
        approving = p
        model.scope.launch {
            try {
                when (p.kind) {
                    Identity.PairingKind.PAIRING_KIND_CLIENT -> {
                        val spec = scope.value.spec.toBuilder().setLabel(p.label).build()
                        if (model.approveClient(p, spec)) close() else approving = null
                    }
                    Identity.PairingKind.PAIRING_KIND_MACHINE -> {
                        val res = model.approveMachine(p, name)
                        if (res != null) joining = Triple(name, res.matchCode, res.machineId.ifEmpty { p.subjectId }) else approving = null
                    }
                    else -> {
                        val res = model.approveDevice(p, inline = true)
                        if (res != null) joining = Triple(p.label, res.matchCode, null) else approving = null
                    }
                }
            } finally {
                busy = false
            }
        }
    }

    val j = joining
    when {
        j != null -> GuideJoining(j.first, j.second, j.third, close)
        pairing == null -> Page("", leading = { BarButton("xmark", L("Close"), "close", onClick = close) }) {
            item("gone") {
                Unavailable("checkmark.circle", L("This request is gone"), L("It may have been approved elsewhere, or it expired."), Modifier.padding(top = 120.dp))
            }
        }
        else -> NavStack(listOf<Any>(Unit) + pages, pop = { pages = pages.dropLast(1) }) { e ->
            if (e is ScopePage) {
                ScopePageView(e, scope, model.projects)
            } else {
                Page("", leading = { BarButton("xmark", L("Close"), "close", onClick = close) }) {
                    val p = pairing
                    section("who", card = false) {
                        Column(Modifier.fillMaxWidth(), horizontalAlignment = Alignment.CenterHorizontally, verticalArrangement = Arrangement.spacedBy(10.dp)) {
                            when (p.kind) {
                                Identity.PairingKind.PAIRING_KIND_CLIENT -> AgentLogo(p.label, 56.dp)
                                Identity.PairingKind.PAIRING_KIND_MACHINE -> GuideTile(if (p.platform.startsWith("darwin")) "laptopcomputer" else "server.rack", size = 64.dp)
                                else -> GuideTile("laptopcomputer", size = 64.dp)
                            }
                            T(
                                if (p.kind == Identity.PairingKind.PAIRING_KIND_CLIENT) L("%@ wants to connect", p.label) else L("%@ wants to join", p.label),
                                style = Type.title2.bold, align = TextAlign.Center,
                            )
                            val who = listOf(if (p.hostname == p.label) "" else p.hostname, platformText(p.platform)).filter { it.isNotEmpty() }.joinToString(" · ")
                            if (p.kind == Identity.PairingKind.PAIRING_KIND_MACHINE && who.isNotEmpty()) T(who, style = Type.subheadline, color = colors.secondaryLabel)
                        }
                    }
                    if (!p.confirmed) {
                        section("code", footer = L("Approve if it matches what %@ shows", p.label)) {
                            LabeledRow(L("Verification code"), id = "verification-code") { T(p.verificationCode, style = Type.body.monospaced) }
                        }
                    }
                    when (p.kind) {
                        Identity.PairingKind.PAIRING_KIND_MACHINE -> section("name") {
                            ListRow {
                                T(L("Name"))
                                Field(name, { name = it }, L("Machine name"), Modifier.weight(1f), style = Type.body.copy(textAlign = TextAlign.End), id = "machine-name", corrections = false)
                            }
                        }
                        Identity.PairingKind.PAIRING_KIND_CLIENT -> scopeRows(scope, showsTTL = false) { pages = pages + it }
                        else -> {}
                    }
                    section("buttons", card = false) {
                        Column(Modifier.fillMaxWidth(), verticalArrangement = Arrangement.spacedBy(4.dp)) {
                            GuideButton(
                                L("Approve"), symbol = "faceid", id = "approve",
                                enabled = !busy && !(p.kind == Identity.PairingKind.PAIRING_KIND_CLIENT && !scope.value.complete) && !(p.kind == Identity.PairingKind.PAIRING_KIND_MACHINE && name.isEmpty()),
                            ) { approve(p) }
                            GuideLink(L("Deny"), id = "deny") {
                                model.dismissedPairings = model.dismissedPairings + p.code
                                model.pairings = model.pairings.filter { it.code != p.code }
                                close()
                            }
                        }
                    }
                }
            }
        }
    }
}

/** After approving: the two digits to type on what joins, until it does. A Mac that joins makes its own machine, by its name. */
@Composable
private fun GuideJoining(label: String, digits: String, machineID: String?, close: () -> Unit) {
    val model = LocalModel.current
    val joined = model.machines.any { m -> m.online && (if (machineID != null) m.machineId == machineID else m.machineName == label) }
    LaunchedEffect(joined) {
        if (!joined) return@LaunchedEffect
        delay(1300)
        close()
    }
    Box(Modifier.fillMaxSize()) {
        Column(Modifier.fillMaxSize().padding(28.dp), horizontalAlignment = Alignment.CenterHorizontally, verticalArrangement = Arrangement.spacedBy(16.dp, Alignment.CenterVertically)) {
            when {
                joined -> {
                    Sym("checkmark.circle.fill", 60.dp, color = colors.green)
                    T(L("%@ joined", label), Modifier.testTag("machine-joined"), style = Type.title2.bold, align = TextAlign.Center)
                }
                digits.isEmpty() -> {
                    WaitingMark(64.dp)
                    T(L("Waiting for %@ to connect…", label), style = Type.title3.bold, align = TextAlign.Center)
                }
                else -> {
                    T(L("Type on %@", label), style = Type.title2.bold, align = TextAlign.Center)
                    DigitTiles(digits)
                    GuideWaiting(L("Waiting for the digits…"))
                }
            }
        }
        Box(Modifier.align(Alignment.TopStart).padding(16.dp)) { BarButton("xmark", L("Close"), "close", onClick = close) }
    }
}
