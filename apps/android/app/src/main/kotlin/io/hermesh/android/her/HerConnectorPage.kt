package io.hermesh.android.her

import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.text.selection.SelectionContainer
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.unit.dp
import io.hermesh.android.LocalModel
import io.hermesh.android.Route
import io.hermesh.android.ui.ActivityIndicator
import io.hermesh.android.ui.Alert
import io.hermesh.android.ui.AlertButton
import io.hermesh.android.ui.ButtonLook
import io.hermesh.android.ui.ButtonRow
import io.hermesh.android.ui.ConfirmAnchor
import io.hermesh.android.ui.ListRow
import io.hermesh.android.ui.NavRow
import io.hermesh.android.ui.Page
import io.hermesh.android.ui.SmallButton
import io.hermesh.android.ui.Sym
import io.hermesh.android.ui.T
import io.hermesh.android.ui.ToggleRow
import io.hermesh.android.ui.Type
import io.hermesh.android.ui.Unavailable
import io.hermesh.android.ui.bold
import io.hermesh.android.ui.colors
import io.hermesh.android.ui.confirmAnchor
import io.hermesh.android.ui.listEnd
import io.hermesh.android.ui.monospaced
import io.hermesh.android.ui.section
import io.hermesh.her.HerConnector
import io.hermesh.her.HerConnectorLook
import io.hermesh.her.HerConnectorTool
import io.hermesh.her.HerMachine
import io.hermesh.kit.L
import io.hermesh.sessions.agoText
import kotlinx.coroutines.launch

// A connector's page (docs/her-connectors-v2-demo.html): what it is, what is wrong with it if anything, how Her is
// let in, its switch, its tools, its address, and disconnecting it. As iOS's HerConnectorPage.swift.

@Composable
fun HerConnectorPage(name: String) {
    HerEnvironmentPage { chat, machine -> androidx.compose.runtime.key(chat) { HerConnectorDetail(chat, machine, name) } }
}

@Composable
private fun HerConnectorDetail(chat: HerChat, machine: HerMachine, name: String) {
    val model = LocalModel.current
    val p = colors
    val scope = rememberCoroutineScope()
    val state = remember { HerConnectorsState(chat) }
    var removing by remember { mutableStateOf(false) }
    val removeFrom = remember { ConfirmAnchor() }
    val offline = !chat.envUp
    HerLoadsConnectors(state)
    val c = state.shown.firstOrNull { it.name == name }
    if (c == null) {
        Page("", Modifier.testTag("connector-page")) {
            item {
                val failed = state.failed
                when {
                    state.list != null -> Unavailable("powerplug", L("This Connector Is Gone"), L("It was removed, here or elsewhere."), Modifier.padding(top = 120.dp))
                    failed != null -> Unavailable("exclamationmark.triangle", L("Can’t Read the Connectors"), failed, Modifier.padding(top = 120.dp))
                    else -> Box(Modifier.fillMaxWidth().padding(top = 160.dp), contentAlignment = Alignment.Center) { ActivityIndicator() }
                }
            }
        }
        return
    }
    val look = state.look(c)
    val title = herConnectorTitle(c.name)
    Page(title, Modifier.testTag("connector-page")) {
        item(key = "head") {
            Column(Modifier.fillMaxWidth().padding(start = 32.dp, end = 32.dp, top = 12.dp), horizontalAlignment = Alignment.CenterHorizontally, verticalArrangement = Arrangement.spacedBy(6.dp)) {
                Box(Modifier.padding(bottom = 6.dp)) { HerConnectorTile(c.name, c.icon, c.command, size = 84.dp) }
                T(title, style = Type.title.bold, align = TextAlign.Center)
                T(herConnectorAbout(c, machine), style = Type.callout, color = p.secondaryLabel, align = TextAlign.Center)
            }
        }
        if (offline) section("offline") { ListRow { HerOfflineNote(machine) } }
        if (c.enabled && look.needsOwner) {
            section("trouble") {
                // What is wrong, and the one thing that fixes it.
                Column(Modifier.padding(horizontal = 20.dp, vertical = 15.dp), verticalArrangement = Arrangement.spacedBy(6.dp)) {
                    T(if (look == HerConnectorLook.NeedsLogin) L("Her can’t use %@ until you sign in.", title) else L("Her can’t reach %@ now.", title), style = Type.headline)
                    val why = (look as? HerConnectorLook.Failed)?.error
                    if (why != null) SelectionContainer { T(why, style = Type.footnote.monospaced, color = p.secondaryLabel) }
                    SmallButton(
                        if (look == HerConnectorLook.NeedsLogin) L("Sign In in the Browser") else L("Retry"), Modifier.padding(top = 4.dp),
                        look = ButtonLook.PROMINENT, tint = if (look == HerConnectorLook.NeedsLogin) p.orange else p.red, enabled = !offline, id = "connector-fix",
                    ) { scope.launch { state.fix(c, model) } }
                }
            }
        }
        val (symbol, head, line) = account(c, machine)
        section("account", footer = kept(c, machine)) {
            ListRow(Modifier.padding(vertical = 2.dp)) {
                Box(Modifier.size(44.dp).background(p.fill2, CircleShape), contentAlignment = Alignment.Center) { Sym(symbol, 20.dp, color = p.secondaryLabel) }
                Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(2.dp)) {
                    T(head, style = Type.body)
                    if (line != null) T(line, style = Type.footnote, color = p.secondaryLabel)
                }
            }
        }
        section("switch", footer = L("Off, it keeps its sign-in, and Her stops using it from her next step.")) {
            ToggleRow(
                if (c.command) L("Run on %@", machine.machineName) else L("Let Her Use It"), c.enabled,
                { on -> scope.launch { state.setEnabled(c, on, model) } }, id = "connector-switch", enabled = !offline && c.editable,
            )
        }
        section("tools", footer = L("Her uses the tools %@ marks as read-only without asking, and asks you before any other.", title)) {
            NavRow(
                L("Tools"), id = "connector-tools", enabled = c.enabled,
                valueContent = { if (look == HerConnectorLook.Checking) ActivityIndicator() else T("${c.tools ?: 0}") },
            ) { model.path = model.path + Route.HerConnectorTools(c.name) }
        }
        section("address", if (c.command) L("Command") else L("Address")) {
            ListRow { SelectionContainer { T(c.summary, style = Type.footnote.monospaced) } }
            ListRow {
                T(L("Last Checked"), style = Type.body)
                Spacer(Modifier.weight(1f))
                c.checkedAt?.let { T(agoText(it, model.now), style = Type.body, color = p.secondaryLabel) }
                HerRowAction(L("Check Again"), "connector-check", enabled = !offline && c.enabled && c.name !in state.checking) {
                    scope.launch { state.check(c.name, model) }
                }
            }
        }
        if (c.editable) {
            section("remove") {
                ButtonRow(L("Disconnect"), id = "connector-remove", destructive = true, enabled = !offline, center = true, modifier = Modifier.confirmAnchor(removeFrom)) { removing = true }
            }
        }
        listEnd()
    }
    if (removing) {
        Alert(
            L("Disconnect %@?", title), L("Her stops using it from her next step, and what was saved for it on %@ is deleted.", machine.machineName), { removing = false },
            buttons = listOf(
                AlertButton(L("Cancel"), AlertButton.Role.CANCEL),
                AlertButton(L("Disconnect"), AlertButton.Role.DESTRUCTIVE, id = "connector-remove-confirm") {
                    scope.launch {
                        if (state.remove(c, model)) model.path = model.path.filter { it != Route.HerConnector(c.name) && it != Route.HerConnectorTools(c.name) }
                    }
                },
            ),
            from = removeFrom,
        )
    }
}

/** How Her is let in: with the owner's account (by its name, when her knows it), a token, or nothing. */
private fun account(c: HerConnector, machine: HerMachine): Triple<String, String, String?> {
    if (c.auth == HerConnector.Auth.OAUTH || c.curated != null) {
        val title = herConnectorTitle(c.name)
        if (c.signedIn && c.account != null) return Triple("person.fill", c.account!!, L("Signed in with your %@ account", title))
        return Triple("person.fill", L("Your %@ account", title), if (c.signedIn) L("Signed in") else L("Not signed in"))
    }
    if (c.auth == HerConnector.Auth.CREDENTIAL) return Triple("key.fill", L("Token"), L("Saved on %@", machine.machineName))
    if (c.command) return Triple("terminal.fill", L("Runs as you"), machine.machineName)
    return Triple("bolt.fill", L("No sign-in needed"), null)
}

/** Where what lets Her in is kept, for one that has any. */
private fun kept(c: HerConnector, machine: HerMachine): String? = when {
    c.auth == HerConnector.Auth.OAUTH || c.curated != null -> L("The sign-in is kept on %@, not on this iPhone or Hermesh’s servers.", machine.machineName)
    c.auth == HerConnector.Auth.CREDENTIAL -> L("The configuration only refers to the token; the token itself is kept on %@.", machine.machineName)
    else -> null
}

// A connector's tools

@Composable
fun HerConnectorToolsPage(name: String) {
    HerEnvironmentPage { chat, _ -> androidx.compose.runtime.key(chat) { HerConnectorTools(chat, name) } }
}

/** The tools a connector offered when it last connected: what each does, over its name. */
@Composable
private fun HerConnectorTools(chat: HerChat, name: String) {
    val state = remember { HerConnectorsState(chat) }
    var tools by remember { mutableStateOf<List<HerConnectorTool>?>(null) }
    // The tools again whenever what her says of it changes.
    LaunchedEffect(chat.envUp, chat.connectorsChanged) {
        if (!chat.envUp) return@LaunchedEffect
        runCatching { state.calls.tools(name) }.getOrNull()?.let { tools = it.first }
    }
    Page(L("Tools"), Modifier.testTag("connector-tools-page")) {
        val list = tools
        when {
            list != null && list.isNotEmpty() -> section("tools", footer = L("What %@ offered when it last connected.", herConnectorTitle(name))) {
                for (t in list) {
                    androidx.compose.runtime.key(t.name) {
                        ListRow(Modifier.padding(vertical = 2.dp)) {
                            Column(verticalArrangement = Arrangement.spacedBy(3.dp)) {
                                t.description?.let { T(it, style = Type.body, maxLines = 3) }
                                T(t.name, style = Type.footnote.monospaced, color = if (t.description == null) colors.label else colors.secondaryLabel)
                            }
                        }
                    }
                }
            }
            list != null -> section("none") { ListRow { T(L("Once connected, the tools it offers are listed here."), style = Type.footnote, color = colors.secondaryLabel) } }
            else -> section("loading") { ListRow { Box(Modifier.fillMaxWidth().height(24.dp), contentAlignment = Alignment.Center) { ActivityIndicator() } } }
        }
        listEnd()
    }
}
