package io.hermesh.android.sheets

import androidx.compose.foundation.background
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
import androidx.compose.foundation.layout.offset
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.widthIn
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.text.selection.SelectionContainer
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.MutableState
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import hermesh.identity.v1.Identity
import hermesh.local.v1.Local
import io.hermesh.android.AppModel
import io.hermesh.android.LocalModel
import io.hermesh.android.Route
import io.hermesh.android.ui.AgentLogo
import io.hermesh.android.ui.BarButton
import io.hermesh.android.ui.CardButton
import io.hermesh.android.ui.CardCloseButton
import io.hermesh.android.ui.CodeTiles
import io.hermesh.android.ui.DigitTiles
import io.hermesh.android.ui.Field
import io.hermesh.android.ui.FittedSheet
import io.hermesh.android.ui.ListRow
import io.hermesh.android.ui.NavStack
import io.hermesh.android.ui.Page
import io.hermesh.android.ui.PullDownMenu
import io.hermesh.android.ui.Rounded
import io.hermesh.android.ui.Styled
import io.hermesh.android.ui.Sym
import io.hermesh.android.ui.T
import io.hermesh.android.ui.Type
import io.hermesh.android.ui.Unavailable
import io.hermesh.android.ui.WaitingMark
import io.hermesh.android.ui.bold
import io.hermesh.android.ui.colors
import io.hermesh.android.ui.copyText
import io.hermesh.android.ui.monospaced
import io.hermesh.android.ui.pickerItems
import io.hermesh.android.ui.section
import io.hermesh.android.ui.semibold
import io.hermesh.android.ui.shareText
import io.hermesh.android.ui.size
import io.hermesh.android.ui.tap
import io.hermesh.kit.L
import io.hermesh.sessions.agentTitle
import io.hermesh.sessions.dateOf
import io.hermesh.sessions.listText
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch
import java.net.URI

// Pairing (SheetHost.swift): a request to connect, who asks, the verification code to compare, and (for an agent)
// what it may use. Approving signs at once (fingerprint or screen lock): this sheet is the confirmation. A device or
// an agent asking is a card of its own, and what follows the approval takes its place in the card.

/** What a pairing request is, in a line (StatisticsView.swift). */
object PairingText {
    fun title(p: Local.PairingDetails): String = when (p.kind) {
        Identity.PairingKind.PAIRING_KIND_DEVICE -> L("“%@” wants to become your trusted device", p.label)
        Identity.PairingKind.PAIRING_KIND_MACHINE -> L("A machine calling itself “%@” wants to join", p.label)
        else -> L("“%@” wants to connect to your computer", p.label)
    }
}

private class Joining(val id: String, val name: String, val digits: String)

@Composable
fun PairingSheet(code: String) {
    val model = LocalModel.current
    val close = { model.sheet = null }
    val scope = remember { mutableStateOf(ScopeChoice()) }
    var machineName by remember { mutableStateOf("") }
    var busy by remember { mutableStateOf(false) }
    var approving by remember { mutableStateOf<Local.PairingDetails?>(null) }
    // The device just approved: its name and the digits to type on it.
    var device by remember { mutableStateOf<Pair<String, String>?>(null) }
    // The machine just approved: its id, name and the digits to type on it.
    var joining by remember { mutableStateOf<Joining?>(null) }
    // The agent just approved: its client id and name, for the first task.
    var connected by remember { mutableStateOf<Pair<String, String>?>(null) }
    val pairing = model.pairings.firstOrNull { it.code == code } ?: approving

    fun deny(p: Local.PairingDetails) {
        model.dismissedPairings = model.dismissedPairings + p.code
        model.show(if (p.confirmed) L("Put off.") else L("Put off. Don’t approve unless the codes match."))
        close()
    }

    fun approve(p: Local.PairingDetails) {
        busy = true
        approving = p
        model.scope.launch {
            try {
                when (p.kind) {
                    Identity.PairingKind.PAIRING_KIND_CLIENT -> {
                        val spec = scope.value.spec.toBuilder().setLabel(p.label).build()
                        if (model.approveClient(p, spec)) connected = p.subjectId to p.label else approving = null
                    }
                    Identity.PairingKind.PAIRING_KIND_MACHINE -> {
                        val res = model.approveMachine(p, machineName)
                        if (res != null) joining = Joining(res.machineId.ifEmpty { p.subjectId }, machineName, res.matchCode) else approving = null
                    }
                    else -> {
                        val res = model.approveDevice(p, inline = true)
                        if (res != null) device = p.label to res.matchCode else approving = null
                    }
                }
            } finally {
                busy = false
            }
        }
    }

    val d = device
    val c = connected
    val j = joining
    when {
        d != null -> if (model.isDemo) {
            Page("", leading = { BarButton("xmark", L("Close"), "close", onClick = close) }) {
                item("demo-device") {
                    Box(Modifier.fillMaxWidth().padding(top = 120.dp)) {
                        Unavailable("checkmark.shield", L("Demo device added"), L("It now appears in Machines. No physical device was paired."))
                    }
                }
            }
        } else {
            MatchCard(d.first, d.second, close)
        }
        c != null -> FirstTask(c.first, c.second, close)
        j != null -> MachineJoining(j.id, j.name, j.digits, close)
        pairing != null && pairing.kind == Identity.PairingKind.PAIRING_KIND_DEVICE ->
            DeviceCard(pairing, busy, { approve(pairing) }, { deny(pairing) }, close)
        pairing != null && pairing.kind == Identity.PairingKind.PAIRING_KIND_CLIENT ->
            ClientCard(pairing, selfReport(pairing), scope, busy, { approve(pairing) }, { deny(pairing) }, close)
        else -> {
            LaunchedEffect(Unit) { pairing?.let { machineName = it.label } }
            Page("", leading = { BarButton("xmark", L("Close"), "close", onClick = close) }) {
                if (pairing == null) {
                    item("gone") {
                        Box(Modifier.fillMaxWidth().padding(top = 120.dp)) {
                            Unavailable("checkmark.circle", L("This request is gone"), L("It may have been approved elsewhere, or it expired."))
                        }
                    }
                } else {
                    form(pairing, machineName, { machineName = it }, busy, { approve(pairing) }, { deny(pairing) })
                }
            }
        }
    }
}

private fun androidx.compose.foundation.lazy.LazyListScope.form(
    p: Local.PairingDetails,
    machineName: String,
    setName: (String) -> Unit,
    busy: Boolean,
    approve: () -> Unit,
    deny: () -> Unit,
) {
    val machine = p.kind == Identity.PairingKind.PAIRING_KIND_MACHINE
    section("who", card = false) {
        Column(Modifier.fillMaxWidth(), horizontalAlignment = Alignment.CenterHorizontally, verticalArrangement = Arrangement.spacedBy(10.dp)) {
            AgentLogo(p.label, 58.dp)
            T(PairingText.title(p), style = Type.title2.bold, align = TextAlign.Center)
            T(selfReport(p), style = Type.subheadline, color = colors.secondaryLabel, align = TextAlign.Center)
            if (!p.confirmed) CodeTiles(p.verificationCode, L("Does it match what the other side shows?"), Modifier.padding(top = 8.dp))
        }
    }
    if (p.confirmed && machine) {
        section("matches") {
            ListRow(Modifier.semantics(mergeDescendants = true) {}, id = "code-matches") {
                Sym("checkmark.circle.fill", 20.dp, color = colors.green)
                Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(2.dp)) {
                    T(L("The pairing code matches this machine’s key"), style = Type.body)
                    T(p.code, style = Type.footnote.monospaced, color = colors.secondaryLabel)
                }
            }
        }
    }
    if (machine) {
        section(
            "name",
            header = L("Name this machine"),
            footer = L("Agents find projects as “machine/project”. Once approved, add projects to it on its page and choose which grants may use them."),
        ) {
            ListRow {
                Field(machineName, setName, L("Machine name"), Modifier.weight(1f), style = Type.body, id = "machine-name", corrections = false)
            }
        }
    }
    section("buttons", card = false) {
        Column(Modifier.fillMaxWidth(), horizontalAlignment = Alignment.CenterHorizontally, verticalArrangement = Arrangement.spacedBy(14.dp)) {
            CardButton(L("Approve"), symbol = "faceid", enabled = !busy && !(machine && machineName.isEmpty()), id = "approve", action = approve)
            TextButton(L("Deny"), action = deny)
        }
    }
}

/** Who it says it is, or what to compare. */
private fun selfReport(p: Local.PairingDetails): String {
    val who = listOf(p.hostname, p.platform).filter { it.isNotEmpty() }.joinToString(" · ")
    if (who.isEmpty()) return if (p.confirmed) "" else L("Compare the code with what it shows.")
    return L("It says it is: %@", who)
}

/** A plain button: its title in the accent's colour (a borderless Button). */
@Composable
fun TextButton(title: String, modifier: Modifier = Modifier, id: String? = null, destructive: Boolean = false, action: () -> Unit) {
    T(title, modifier.heightIn(min = 44.dp).padding(horizontal = 12.dp, vertical = 11.dp).tap(id = id, onClick = action), style = Type.body, color = if (destructive) colors.red else colors.accent, align = TextAlign.Center)
}

/** A card's frame: what it shows, centred, under its close button at the top right. */
@Composable
fun Card(close: () -> Unit, top: Int = 44, bottom: Int = 6, content: @Composable ColumnScope.() -> Unit) {
    FittedSheet()
    Box(Modifier.fillMaxWidth()) {
        Column(
            Modifier.fillMaxWidth().padding(start = 26.dp, end = 26.dp, top = top.dp, bottom = bottom.dp),
            horizontalAlignment = Alignment.CenterHorizontally,
            content = content,
        )
        CardCloseButton(Modifier.align(Alignment.TopEnd).padding(16.dp), action = close)
    }
}

/**
 * A device asking to become a trusted one, as a card like the system's own when a headset comes near: what asks, the
 * code to compare, one button.
 */
@Composable
private fun DeviceCard(p: Local.PairingDetails, busy: Boolean, approve: () -> Unit, deny: () -> Unit, close: () -> Unit) {
    Card(close) {
        Box(Modifier.height(96.dp), contentAlignment = Alignment.Center) { Sym(deviceSymbol(p.platform), 80.dp, color = colors.label) }
        T(p.label, Modifier.padding(top = 18.dp), style = Type.title2.bold, align = TextAlign.Center)
        T(deviceSubtitle(p), Modifier.padding(top = 4.dp), style = Type.subheadline, color = colors.secondaryLabel, align = TextAlign.Center)
        if (!p.confirmed) {
            Column(
                Modifier.padding(top = 26.dp).semantics(mergeDescendants = true) {}.testTag("verification-code"),
                horizontalAlignment = Alignment.CenterHorizontally,
                verticalArrangement = Arrangement.spacedBy(10.dp),
            ) {
                Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                    for (g in p.verificationCode.split("-")) {
                        Box(Modifier.weight(1f).background(colors.tertiaryFill, Rounded(14.dp)).padding(vertical = 12.dp), contentAlignment = Alignment.Center) {
                            T(g, style = Type.body.size(22.sp).semibold.monospaced.copy(letterSpacing = 1.sp))
                        }
                    }
                }
                T(L("The same as on “%@”?", p.label), style = Type.footnote, color = colors.secondaryLabel)
            }
        }
        T(
            L("Once approved, it approves machines, personal agents and new devices, as this iPhone does. Approve only if it is in your hands."),
            Modifier.padding(top = 22.dp), style = Type.footnote, color = colors.secondaryLabel, align = TextAlign.Center,
        )
        CardButton(L("Approve"), Modifier.padding(top = 26.dp), symbol = "faceid", enabled = !busy, id = "approve", action = approve)
        TextButton(L("Deny"), Modifier.padding(top = 14.dp), action = deny)
    }
}

/** Its platform, and the name its computer goes by when that differs. */
private fun deviceSubtitle(p: Local.PairingDetails): String {
    val platform = mapOf("windows" to "Windows", "macos" to "Mac", "linux" to "Linux", "ios" to "iPhone", "android" to "Android")[p.platform] ?: p.platform
    val host = if (p.hostname == p.label) "" else p.hostname
    return listOf(platform, host, L("Wants to become a trusted device")).filter { it.isNotEmpty() }.joinToString(" · ")
}

/** A device's picture by its platform. */
private fun deviceSymbol(platform: String): String = when (platform) {
    "ios", "android" -> "iphone"
    "macos" -> "laptopcomputer"
    else -> "desktopcomputer"
}

/**
 * An agent asking to connect, as a card like a device's: who asks, the code to compare when it was not confirmed
 * already, what it may use, one button. A row of its scope opens its picker, the sheet growing to full height until
 * it comes back.
 */
@Composable
private fun ClientCard(
    p: Local.PairingDetails,
    report: String,
    scope: MutableState<ScopeChoice>,
    busy: Boolean,
    approve: () -> Unit,
    deny: () -> Unit,
    close: () -> Unit,
) {
    val model = LocalModel.current
    var path by remember { mutableStateOf(emptyList<ScopePage>()) }
    FittedSheet(path.isEmpty())
    if (path.isEmpty()) {
        Card(close) { ClientCardBody(p, report, scope, busy, approve, deny) { path = listOf(it) } }
    } else {
        // Under the picker, the card's ground: the card itself comes back at its own height.
        NavStack(listOf<Any>(Unit) + path, pop = { path = path.dropLast(1) }) { page ->
            if (page is ScopePage) ScopePageView(page, scope, model.projects) else Box(Modifier.fillMaxSize().background(colors.groupedBackground))
        }
    }
}

@Composable
private fun ColumnScope.ClientCardBody(
    p: Local.PairingDetails,
    report: String,
    scope: MutableState<ScopeChoice>,
    busy: Boolean,
    approve: () -> Unit,
    deny: () -> Unit,
    open: (ScopePage) -> Unit,
) {
    val s = scope.value
    AgentLogo(p.label, 58.dp)
    T(PairingText.title(p), Modifier.padding(top = 16.dp), style = Type.title2.bold, align = TextAlign.Center)
    if (report.isNotEmpty()) T(report, Modifier.padding(top = 4.dp), style = Type.subheadline, color = colors.secondaryLabel, align = TextAlign.Center)
    if (!p.confirmed) CodeTiles(p.verificationCode, L("Does it match what the other side shows?"), Modifier.padding(top = 22.dp))
    // Its scope: projects and coding agents open their pickers; the lifetime is a menu.
    Column(Modifier.padding(top = 22.dp).fillMaxWidth().background(colors.tertiaryFill, Rounded(16.dp))) {
        ScopeCardRow(L("Projects"), "scope-projects", { open(ScopePage.PROJECTS) }) {
            if (s.allProjects || s.projects.isNotEmpty()) T(s.projectsText, maxLines = 1) else T(L("Choose…"), color = colors.accent)
        }
        Hairline()
        ScopeCardRow(L("Coding agents"), "scope-agents", { open(ScopePage.AGENTS) }) {
            val chosen = codingAgentIDs.filter { it in s.agents }
            when {
                s.allAgents -> T(s.agentsText, maxLines = 1)
                chosen.isEmpty() -> T(L("Choose…"), color = colors.accent)
                else -> Row(
                    Modifier.semantics(mergeDescendants = true) { contentDescription = listText(chosen.map(::agentTitle)) },
                    horizontalArrangement = Arrangement.spacedBy(4.dp),
                    verticalAlignment = Alignment.CenterVertically,
                ) {
                    for (a in chosen.take(4)) AgentLogo(a, 18.dp)
                    T(L("%lld chosen", chosen.size), Modifier.padding(start = 2.dp), maxLines = 1)
                }
            }
        }
        Hairline()
        PullDownMenu({ pickerItems(null, ScopeChoice.ttlChoices.map { it to L("%lld days", it) }, s.ttlDays) { scope.value = scope.value.copy(ttlDays = it) } }) { openMenu ->
            Row(
                Modifier.fillMaxWidth().heightIn(min = 44.dp).tap(onClick = openMenu).padding(start = 16.dp, end = 12.dp),
                horizontalArrangement = Arrangement.spacedBy(8.dp),
                verticalAlignment = Alignment.CenterVertically,
            ) {
                T(L("Valid for"), Modifier.weight(1f), style = Type.body)
                T(L("%lld days", s.ttlDays), style = Type.body, color = colors.secondaryLabel)
                Sym("chevron.up.chevron.down", 12.dp, color = colors.secondaryLabel)
            }
        }
    }
    Column(Modifier.padding(top = 14.dp), horizontalAlignment = Alignment.CenterHorizontally, verticalArrangement = Arrangement.spacedBy(2.dp)) {
        Styled(Type.footnote, colors.secondaryLabel) {
            T(L("In these projects it can do anything you can."), align = TextAlign.Center)
            if (p.custodian.isNotEmpty()) {
                val host = runCatching { URI(p.custodian).host }.getOrNull() ?: p.custodian
                T(L("%@ keeps its key, can act for it, and sees the sessions it reaches.", host), align = TextAlign.Center)
            }
        }
    }
    CardButton(L("Approve"), Modifier.padding(top = 22.dp), symbol = "faceid", enabled = !busy && s.complete, id = "approve", action = approve)
    TextButton(L("Deny"), Modifier.padding(top = 14.dp), action = deny)
}

@Composable
private fun ScopeCardRow(title: String, id: String, onClick: () -> Unit, value: @Composable () -> Unit) {
    Row(
        Modifier.fillMaxWidth().heightIn(min = 44.dp).tap(id = id, onClick = onClick).padding(horizontal = 16.dp),
        horizontalArrangement = Arrangement.spacedBy(8.dp),
        verticalAlignment = Alignment.CenterVertically,
    ) {
        T(title, style = Type.body)
        Spacer(Modifier.weight(1f).widthIn(min = 12.dp))
        Styled(Type.body, colors.secondaryLabel) { value() }
        Sym("chevron.right", 13.dp, color = colors.tertiaryLabel)
    }
}

@Composable
private fun Hairline() = Box(Modifier.padding(start = 16.dp).fillMaxWidth().height(0.5.dp).background(colors.separator))

/** The two digits to type on the device or machine just approved, as a card (MatchSheet, AccountSheet.swift). */
@Composable
fun MatchCard(label: String?, digits: String, done: () -> Unit) {
    FittedSheet()
    Column(Modifier.fillMaxWidth().padding(start = 26.dp, end = 26.dp, top = 40.dp, bottom = 6.dp), horizontalAlignment = Alignment.CenterHorizontally) {
        T(if (label != null) L("Type these digits on “%@”", label) else L("Type these digits on the new device"), style = Type.title2.bold, align = TextAlign.Center)
        DigitTiles(digits, Modifier.padding(top = 26.dp))
        T(L("They prove the approval came from your own device."), Modifier.padding(top = 18.dp), style = Type.subheadline, color = colors.secondaryLabel, align = TextAlign.Center)
        CardButton(L("Done"), Modifier.padding(top = 30.dp), action = done)
    }
}

/**
 * After a machine is approved, as a card like a device's: the two digits to type on it, when it asked for them, until
 * it connects; then that it joined, and its page.
 */
@Composable
fun MachineJoining(machineID: String, name: String, digits: String, close: () -> Unit) {
    val model = LocalModel.current
    var long by remember { mutableStateOf(false) }
    LaunchedEffect(Unit) {
        delay(120_000)
        long = true
    }
    val joined = model.machines.any { it.machineId == machineID && it.online }
    // The title below the close button.
    Card(close, top = 64) {
        if (joined) {
            Sym("checkmark.circle.fill", 58.dp, color = colors.green)
            T(L("“%@” joined", name), Modifier.padding(top = 16.dp).testTag("machine-joined"), style = Type.title2.bold, align = TextAlign.Center)
            T(L("Add projects to it on its page."), Modifier.padding(top = 4.dp), style = Type.subheadline, color = colors.secondaryLabel)
            CardButton(L("Open %@", name), Modifier.padding(top = 26.dp), id = "open-machine") {
                close()
                if (model.accountPresented) model.accountPath = model.accountPath + Route.Machine(machineID)
                else model.path = model.path + Route.Machine(machineID)
            }
        } else {
            if (digits.isEmpty()) {
                WaitingMark(58.dp)
            } else {
                T(L("Type these digits on “%@”", name), style = Type.title2.bold, align = TextAlign.Center)
                DigitTiles(digits, Modifier.padding(top = 22.dp))
                T(L("They prove the approval came from your own device."), Modifier.padding(top = 14.dp), style = Type.subheadline, color = colors.secondaryLabel, align = TextAlign.Center)
            }
            Styled(Type.footnote, colors.secondaryLabel) {
                Row(Modifier.padding(top = 22.dp), horizontalArrangement = Arrangement.spacedBy(8.dp), verticalAlignment = Alignment.CenterVertically) {
                    WaitingMark(16.dp)
                    T(L("Waiting for “%@” to connect…", name))
                }
            }
            if (long) {
                TextButton(L("It didn’t join? Remove it"), Modifier.padding(top = 14.dp), destructive = true) {
                    model.scope.launch {
                        model.machines.firstOrNull { it.machineId == machineID }?.let { model.remove(it, eraseHer = false) }
                        close()
                    }
                }
            }
        }
    }
}

/** What to send an agent just connected: one short task that shows the whole way works. */
fun firstTaskPrompt(model: AppModel): String {
    val agent = model.machines.flatMap { m -> m.status.agentsList.filter { it.available && it.loggedIn && !it.disabled }.map { it.name } }
        .firstOrNull()?.let(::agentTitle) ?: L("a coding agent")
    val project = model.projects.firstOrNull()?.projectId
    return if (project != null) L("Use Hermesh to have %@ say hello to me in the %@ project.", agent, project) else L("Use Hermesh to have %@ say hello to me.", agent)
}

/**
 * After an agent is approved, in the card that asked: one thing to send it that shows the whole way works (as the
 * Mac's first task), then its first session as soon as it starts.
 */
@Composable
fun FirstTask(clientID: String, name: String, close: () -> Unit) {
    val model = LocalModel.current
    val context = LocalContext.current
    val prompt = firstTaskPrompt(model)
    val first = model.sessions.filter { it.createdBy == clientID }.minByOrNull { dateOf(it.createdAt)?.toEpochMilli() ?: Long.MAX_VALUE }
    LaunchedEffect(first?.sessionId) {
        val id = first?.sessionId ?: return@LaunchedEffect
        close()
        model.openSession(id)
    }
    Card(close) {
        Box {
            AgentLogo(name, 58.dp)
            Box(Modifier.align(Alignment.BottomEnd).offset(7.dp, 7.dp).size(24.dp).background(Color.White, CircleShape)) {
                Sym("checkmark.circle.fill", 24.dp, color = colors.green)
            }
        }
        T(L("“%@” is connected", name), Modifier.padding(top = 16.dp).testTag("client-connected"), style = Type.title2.bold, align = TextAlign.Center)
        T(if (model.isDemo) L("Start a simulated task to try it:") else L("Send it this to try it:"), Modifier.padding(top = 4.dp), style = Type.subheadline, color = colors.secondaryLabel)
        SelectionContainer(Modifier.padding(top = 22.dp).fillMaxWidth().background(colors.tertiaryFill, Rounded(16.dp)).padding(14.dp)) {
            T(prompt, style = Type.callout)
        }
        Styled(Type.footnote, colors.secondaryLabel) {
            Row(Modifier.padding(top = 14.dp), horizontalArrangement = Arrangement.spacedBy(8.dp), verticalAlignment = Alignment.CenterVertically) {
                WaitingMark(16.dp)
                T(L("As soon as it starts working, its session opens here."))
            }
        }
        if (model.isDemo) {
            CardButton(L("Run Demo Task"), Modifier.padding(top = 22.dp), symbol = "play.fill", id = "run-demo-task") {
                model.runDemoTask(clientID)
                close()
            }
        } else {
            CardButton(L("Copy"), Modifier.padding(top = 22.dp), symbol = "doc.on.doc", id = "copy-prompt") { copyText(context, prompt, model) }
            TextButton(L("Send…"), Modifier.padding(top = 14.dp)) { shareText(context, prompt) }
        }
    }
}
