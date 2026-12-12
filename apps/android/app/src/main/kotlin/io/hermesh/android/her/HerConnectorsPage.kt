package io.hermesh.android.her

import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.role
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.semantics.toggleableState
import androidx.compose.ui.state.ToggleableState
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.unit.dp
import io.hermesh.android.LocalModel
import io.hermesh.android.Route
import io.hermesh.android.session.SearchField
import io.hermesh.android.ui.ActivityIndicator
import io.hermesh.android.ui.BarButton
import io.hermesh.android.ui.ButtonRow
import io.hermesh.android.ui.DoneButton
import io.hermesh.android.ui.ListRow
import io.hermesh.android.ui.LocalSystemBars
import io.hermesh.android.ui.Page
import io.hermesh.android.ui.PresentedSheet
import io.hermesh.android.ui.SECTION_MARGIN
import io.hermesh.android.ui.SheetBar
import io.hermesh.android.ui.SheetHeight
import io.hermesh.android.ui.Switch
import io.hermesh.android.ui.Sym
import io.hermesh.android.ui.T
import io.hermesh.android.ui.Type
import io.hermesh.android.ui.bold
import io.hermesh.android.ui.colors
import io.hermesh.android.ui.listEnd
import io.hermesh.android.ui.section
import io.hermesh.android.ui.tap
import io.hermesh.her.HerMachine
import io.hermesh.kit.L
import kotlinx.coroutines.launch

// The connectors page (docs/her-connectors-v2-demo.html): the connected ones first, then the offered by what they
// are for; the whole of a group on a page of its own; and the two ways in besides Her's settings. As iOS's
// HerConnectorsPage.swift.

@Composable
fun HerConnectorsPage() {
    HerEnvironmentPage { chat, machine -> androidx.compose.runtime.key(chat) { HerConnectorsList(chat, machine) } }
}

/** How many of a group the page shows before See All. */
private const val GROUP_PREVIEW = 4

@Composable
private fun HerConnectorsList(chat: HerChat, machine: HerMachine) {
    val model = LocalModel.current
    val state = remember { HerConnectorsState(chat) }
    var target by remember { mutableStateOf<HerConnectTarget?>(null) }
    var query by remember { mutableStateOf("") }
    val offline = !chat.envUp
    val searched = query.trim()
    HerLoadsConnectors(state)
    HerStartsConnecting(state, machine, target, { target = it }) {
        Page(
            L("Connectors"),
            Modifier.testTag("connectors"),
            trailing = { BarButton("plus", L("Add a Custom Connector"), "connectors-add", enabled = !offline) { target = HerConnectTarget() } },
        ) {
            item(key = "search") { Box(Modifier.padding(top = 4.dp)) { SearchField(query, { query = it }, L("Search"), id = "connectors-search") } }
            if (offline) section("offline") { ListRow { HerOfflineNote(machine) } }
            if (searched.isNotEmpty()) {
                // The offered and the connected whose name or line has the words.
                val entries = herConnectorCatalog.flatMap { it.entries }.filter { it.name.contains(searched, true) || L(it.about).contains(searched, true) }
                val own = state.shown.filter { herCatalogEntry(it.name) == null && it.name.contains(searched, true) }
                if (entries.isEmpty() && own.isEmpty()) {
                    section("none") {
                        Column(Modifier.fillMaxWidth().padding(vertical = 20.dp, horizontal = 20.dp), horizontalAlignment = Alignment.CenterHorizontally, verticalArrangement = Arrangement.spacedBy(8.dp)) {
                            T(L("Nothing Called “%@” Here", searched), style = Type.headline, align = TextAlign.Center)
                            T(L("With its MCP address, you can add it yourself."), style = Type.subheadline, color = colors.secondaryLabel, align = TextAlign.Center)
                        }
                        ButtonRow(L("Add a Custom Connector…"), enabled = !offline) { target = HerConnectTarget() }
                    }
                } else {
                    section("results") {
                        for (c in own) androidx.compose.runtime.key(c.name) { HerConnectedRow(state, c, machine, offline) }
                        for (e in entries) androidx.compose.runtime.key(e.id) { HerEntryRow(state, e, machine, offline) }
                    }
                }
            } else {
                val all = state.shown
                val list = state.list
                if (list == null) {
                    val failed = state.failed
                    if (failed != null) {
                        section("failed") { ListRow { T(failed, style = Type.body, color = colors.secondaryLabel) } }
                    } else if (!offline) {
                        section("loading") { ListRow { Box(Modifier.fillMaxWidth(), contentAlignment = Alignment.Center) { ActivityIndicator() } } }
                    }
                } else if (all.isEmpty()) {
                    section("empty", footerContent = { T(L("You can also just tell Her: “Connect GitHub for me”."), Modifier.fillMaxWidth(), align = TextAlign.Center) }) {
                        Column(Modifier.fillMaxWidth().padding(vertical = 20.dp, horizontal = 20.dp), horizontalAlignment = Alignment.CenterHorizontally, verticalArrangement = Arrangement.spacedBy(8.dp)) {
                            T(L("No Connectors Yet"), style = Type.headline)
                            T(
                                L("Connect services such as GitHub or Notion, and Her can look things up and get things done there for you."),
                                style = Type.subheadline, color = colors.secondaryLabel, align = TextAlign.Center,
                            )
                        }
                    }
                } else {
                    // What needs the owner first; commands, which run on the machine as the owner, last.
                    val fix = all.filter { it.enabled && state.look(it).needsOwner }
                    val rest = all.filter { it !in fix }
                    item(key = "connected-header") { GroupHeader(L("Connected")) }
                    section(
                        "connected",
                        footer = L("Kept on %@ and shared by the assistants there. Turning one on or off takes effect from Her’s next step.", machine.machineName),
                    ) {
                        for (c in fix + rest.filter { !it.command } + rest.filter { it.command }) androidx.compose.runtime.key(c.name) { HerConnectedRow(state, c, machine, offline) }
                    }
                }
                // Offered once the list is read, so that a connected one is never offered again for a moment.
                if (list != null || offline) {
                    val added = state.shown.map { it.name }.toSet()
                    for (group in herConnectorCatalog) {
                        val open = group.entries.filter { it.id !in added }
                        if (open.isEmpty()) continue
                        item(key = "header-${group.id}") {
                            GroupHeader(L(group.title), if (group.entries.size > GROUP_PREVIEW) ({ model.path = model.path + Route.HerConnectorGroup(group.id) }) else null, group.id)
                        }
                        section("group-${group.id}") {
                            for (e in open.take(GROUP_PREVIEW)) androidx.compose.runtime.key(e.id) { HerOfferedRow(state, e, offline) }
                        }
                    }
                    section("custom", footer = L("Any MCP server’s address works, such as https://mcp.example.com/mcp.")) {
                        ButtonRow(L("Add a Custom Connector…"), id = "connectors-custom", enabled = !offline) { target = HerConnectTarget() }
                    }
                }
            }
            listEnd()
        }
    }
}

/** A group's name over its rows, with See All when it has more than show. */
@Composable
private fun GroupHeader(title: String, all: (() -> Unit)? = null, id: String = "") {
    Row(Modifier.fillMaxWidth().padding(start = SECTION_MARGIN + 20.dp, end = SECTION_MARGIN + 12.dp, top = 22.dp), verticalAlignment = Alignment.CenterVertically) {
        T(title, Modifier.weight(1f), style = Type.title3.bold)
        if (all != null) {
            Row(Modifier.tap(id = "connectors-all-$id", onClick = all).padding(8.dp), verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(2.dp)) {
                T(L("See All"), style = Type.subheadline, color = colors.secondaryLabel)
                Sym("chevron.right", 11.dp, color = colors.secondaryLabel)
            }
        }
    }
}

// The whole of a group

@Composable
fun HerConnectorGroupPage(id: String) {
    val group = herConnectorCatalog.firstOrNull { it.id == id } ?: return
    HerEnvironmentPage { chat, machine -> androidx.compose.runtime.key(chat) { HerConnectorGroupList(chat, machine, group) } }
}

@Composable
private fun HerConnectorGroupList(chat: HerChat, machine: HerMachine, group: HerCatalogGroup) {
    val state = remember { HerConnectorsState(chat) }
    var target by remember { mutableStateOf<HerConnectTarget?>(null) }
    val offline = !chat.envUp
    HerLoadsConnectors(state)
    HerStartsConnecting(state, machine, target, { target = it }) {
        Page(L(group.title), Modifier.testTag("connectors-group")) {
            if (offline) section("offline") { ListRow { HerOfflineNote(machine) } }
            if (state.list != null || offline) {
                section("entries") { for (e in group.entries) androidx.compose.runtime.key(e.id) { HerEntryRow(state, e, machine, offline) } }
            } else {
                section("loading") { ListRow { Box(Modifier.fillMaxWidth(), contentAlignment = Alignment.Center) { ActivityIndicator() } } }
            }
            listEnd()
        }
    }
}

// From the plus beside the composer

/** The connectors with their switches, out of the plus: one turned off for now, in two taps; managing and adding them go on from here. */
@Composable
fun HerConnectorsSheet(chat: HerChat, machine: HerMachine, shown: Boolean, close: () -> Unit) {
    val model = LocalModel.current
    val scope = rememberCoroutineScope()
    val state = remember(chat) { HerConnectorsState(chat) }
    var adding by remember { mutableStateOf<HerConnectTarget?>(null) }
    val offline = !chat.envUp
    HerLoadsConnectors(state)
    HerConnections(chat, machine)
    PresentedSheet(shown, close, id = "connectors-sheet", height = SheetHeight.MEDIUM) {
        SheetBar(L("Connectors"), null) { DoneButton(onClick = close) }
        androidx.compose.runtime.CompositionLocalProvider(LocalSystemBars provides false) {
            LazyColumn(Modifier.fillMaxSize()) {
                if (offline) section("offline") { ListRow { HerOfflineNote(machine) } }
                section("list", footer = L("Her stops using a connector turned off from her next step.")) {
                    val list = state.list
                    if (list != null && list.isEmpty()) {
                        ListRow { T(L("No connectors yet."), style = Type.body, color = colors.secondaryLabel) }
                    } else if (list == null) {
                        ListRow { Box(Modifier.fillMaxWidth(), contentAlignment = Alignment.Center) { ActivityIndicator() } }
                    }
                    for (c in state.shown) {
                        androidx.compose.runtime.key(c.name) {
                            val enabled = !offline && c.editable
                            ListRow(
                                Modifier.semantics(mergeDescendants = true) {
                                    role = Role.Switch
                                    toggleableState = ToggleableState(c.enabled)
                                },
                                onClick = { scope.launch { state.setEnabled(c, !c.enabled, model) } }, id = "connector-switch-${c.name}", enabled = enabled,
                            ) {
                                HerConnectorTile(c.name, c.icon, c.command, size = 30.dp)
                                Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(1.dp)) {
                                    T(herConnectorTitle(c.name), style = Type.body, color = if (enabled) colors.label else colors.tertiaryLabel)
                                    HerConnectorStatusLine(state.look(c))
                                }
                                Switch(c.enabled, enabled)
                            }
                        }
                    }
                }
                section("actions") {
                    ButtonRow(L("Manage Connectors"), id = "connectors-manage") {
                        close()
                        model.path = model.path + Route.HerConnectors
                    }
                    ButtonRow(L("Add a Custom Connector…"), enabled = !offline) { adding = HerConnectTarget() }
                }
                listEnd()
            }
        }
    }
    // Kept while it goes down.
    var shownAdd by remember { mutableStateOf(adding) }
    if (adding != null) shownAdd = adding
    shownAdd?.let { t -> androidx.compose.runtime.key(t.id) { HerConnectSheet(state, machine, null, null, adding != null) { adding = null } } }
}
