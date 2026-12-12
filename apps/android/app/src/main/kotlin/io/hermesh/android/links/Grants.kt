package io.hermesh.android.links

import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.focus.FocusRequester
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import hermesh.local.v1.Local
import io.hermesh.android.AppPrefs
import io.hermesh.android.LocalModel
import io.hermesh.android.Route
import io.hermesh.android.SheetKind
import io.hermesh.android.listWakes
import io.hermesh.android.main.MenuButton
import io.hermesh.android.main.RootPrincipal
import io.hermesh.android.main.daysLeft
import io.hermesh.android.ui.AgentLogo
import io.hermesh.android.ui.Alert
import io.hermesh.android.ui.AlertButton
import io.hermesh.android.ui.BarButton
import io.hermesh.android.ui.ButtonRow
import io.hermesh.android.ui.Field
import io.hermesh.android.ui.GrantAvatar
import io.hermesh.android.ui.LabeledRow
import io.hermesh.android.ui.ListRow
import io.hermesh.android.ui.NavRow
import io.hermesh.android.ui.Page
import io.hermesh.android.ui.PageLoader
import io.hermesh.android.ui.Switch
import io.hermesh.android.ui.T
import io.hermesh.android.ui.Type
import io.hermesh.android.ui.Unavailable
import io.hermesh.android.ui.bold
import io.hermesh.android.ui.colors
import io.hermesh.android.ui.listEnd
import io.hermesh.android.ui.monospaced
import io.hermesh.android.ui.section
import io.hermesh.android.ui.separatorInset
import io.hermesh.android.ui.tap
import io.hermesh.kit.Formats
import io.hermesh.kit.L
import io.hermesh.kit.SigningPreview
import io.hermesh.sessions.agentTitle
import io.hermesh.sessions.agoText
import io.hermesh.sessions.dateOf
import io.hermesh.sessions.listText
import io.hermesh.sessions.updatedDate
import kotlinx.coroutines.launch
import java.net.URI
import java.time.LocalDate
import java.time.ZoneId

// A port of GrantsView.swift: which agents can use which projects, machines and coding agents, and for how long.

/** The server that holds an MCP connection's key, as it is named to the owner: hermesh.io, or an own server's host. */
fun mcpServerName(status: Local.GetStatusResponse): String {
    val raw = if (status.hosted) status.consoleUrl else status.relayUrl
    val u = runCatching { URI(raw) }.getOrNull()
    val host = u?.host ?: return raw
    return if (u.port > 0) "$host:${u.port}" else host
}

/** Why a webhook didn't take a call, from its answer, in the app's words. */
fun wakeReason(status: Int, reason: String): String = when {
    status == 400 -> L("It answered 400: is the routine paused?")
    status == 401 || status == 403 -> L("It answered %lld: the key is wrong", status)
    status == 404 || status == 410 -> L("It answered %lld: no such webhook, check the URL", status)
    status == 429 -> L("It’s busy (429): try again in a while")
    status >= 500 -> L("It failed (%lld): try again in a while", status)
    status == 0 && reason.isNotEmpty() -> L("Hermesh couldn’t reach the webhook")
    else -> reason
}

private const val INHERITED_SEEN = "mcpInheritedSeen"

/** The grants: each agent connected, by CLI (its own key) or MCP (a key the server holds), and MCP's switch. */
@Composable
fun GrantsView(isRoot: Boolean) {
    val model = LocalModel.current
    val scope = rememberCoroutineScope()
    var confirmOff by remember { mutableStateOf(false) }
    var inheritedSeen by remember { mutableStateOf(AppPrefs.bool(INHERITED_SEEN)) }
    val active = model.clients.filter { !it.revoked }
    // An MCP connection's key is held by a server; every other agent holds its own (docs/connect-methods.md).
    val own = active.filter { it.custodian.isEmpty() }
    val held = active.filter { it.custodian.isNotEmpty() }
    val server = mcpServerName(model.status)
    val on = model.status.mcpAllowed
    Page(
        L("Grants"), large = true,
        leading = if (isRoot) ({ MenuButton() }) else null,
        principal = if (isRoot) RootPrincipal() else null,
        trailing = { BarButton("plus", L("Connect an Agent"), id = "connect-agent") { model.sheet = SheetKind.ConnectAgent() } },
    ) {
        section(
            "cli", header = L("CLI Connections"),
            footer = L("End-to-end encrypted · zero trust. Only the agent holds its key: the server can’t act as it, even if it is compromised. Always available."),
        ) {
            for (c in own) GrantLink(c)
            if (own.isEmpty()) {
                if (model.hasWorld) ListRow { T(L("No grants yet."), color = colors.secondaryLabel) } else ListRow { PageLoader(L("Reading your grants…")) }
            }
        }
        section(
            "mcp", header = L("MCP Connections"),
            footer = L("Keys held by %@. If it is compromised, an attacker can act as these connections. Turning this off disconnects them at once: nothing reaches your computers by MCP.", server),
        ) {
            if (model.status.mcpInherited && !inheritedSeen) {
                Column(
                    Modifier.fillMaxWidth().background(colors.orange.copy(alpha = 0.14f)).padding(horizontal = 20.dp, vertical = 12.dp).testTag("mcp-inherited"),
                    verticalArrangement = Arrangement.spacedBy(6.dp),
                ) {
                    T(L("These connections were approved before this setting, so MCP stays on. Turn it off here if you no longer need it."), style = Type.subheadline)
                    T(
                        L("OK"), Modifier.tap(id = "mcp-inherited-ok") {
                            AppPrefs.set(INHERITED_SEEN, "true")
                            inheritedSeen = true
                        },
                        style = Type.subheadline, color = colors.accent,
                    )
                }
            }
            ListRow(id = "mcp-allowed", onClick = { if (!on) model.sheet = SheetKind.McpOn() else confirmOff = true }) {
                Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(2.dp)) {
                    T(L("Allow MCP Connections"))
                    T(
                        if (on) L("%@ can act as these connections within what you approve.", server) else L("Chat apps such as ChatGPT and Claude connect only this way. Off by default."),
                        style = Type.subheadline, color = colors.secondaryLabel,
                    )
                }
                Switch(on)
            }
            for (c in held) GrantLink(c)
        }
        item(key = "about") {
            T(
                L("A grant decides which of your projects, machines and coding agents an agent can use, and for how long."),
                Modifier.padding(start = 36.dp, end = 36.dp, top = 20.dp), style = Type.footnote, color = colors.secondaryLabel,
            )
        }
        listEnd()
    }
    if (confirmOff) {
        Alert(
            L("Turn Off MCP Connections?"),
            if (held.isEmpty()) L("Nothing will reach your computers by MCP any more, and no new MCP request will appear. CLI connections are not affected.")
            else L(
                "Nothing will reach your computers by MCP any more. %@ will be disconnected at once, and running sessions will stop. CLI connections are not affected. If you turn this on again, each MCP connection must be approved again.",
                listText(held.map { io.hermesh.android.ui.AgentLogo.name(it.label) }),
            ),
            dismiss = { confirmOff = false },
            buttons = listOf(
                AlertButton(L("Cancel"), AlertButton.Role.CANCEL),
                AlertButton(if (held.isEmpty()) L("Turn Off") else L("Turn Off and Disconnect"), AlertButton.Role.DESTRUCTIVE) { scope.launch { model.setMCPAllowed(false) } },
            ),
        )
    }
}

@Composable
private fun GrantLink(c: Local.Client) {
    val model = LocalModel.current
    NavRow("", Modifier.separatorInset(60.dp), id = "grant-${c.label}", titleContent = { GrantRow(c) }) {
        model.push(Route.Grant(c.grantId))
    }
}

/** A grant in a list: its agent, who used it last and when, and how long it has left. */
@Composable
fun GrantRow(client: Local.Client) {
    val model = LocalModel.current
    val days = client.daysLeft(model.now)
    Row(horizontalArrangement = Arrangement.spacedBy(12.dp), verticalAlignment = Alignment.CenterVertically) {
        GrantAvatar(client)
        Column(verticalArrangement = Arrangement.spacedBy(2.dp)) {
            T(io.hermesh.android.ui.AgentLogo.name(client.label))
            // Her's grant is whole and has no end (docs/her-mesh.md §3.6).
            val line = if (client.herMachineId.isNotEmpty()) {
                androidx.compose.ui.text.AnnotatedString(L("All computers · Doesn’t expire"))
            } else {
                val secondary = colors.secondaryLabel
                val orange = colors.orange
                androidx.compose.ui.text.buildAnnotatedString {
                    append(usedText(client))
                    append(" · ")
                    pushStyle(androidx.compose.ui.text.SpanStyle(color = if (days <= 7) orange else secondary))
                    append(if (days <= 7) L("ends in %lld days", days) else L("%lld days left", days))
                    pop()
                }
            }
            T(line, style = Type.subheadline, color = colors.secondaryLabel, maxLines = 1, overflow = TextOverflow.Ellipsis)
        }
    }
}

/**
 * Who used it last, and when, which tells grants apart. The names are those a hosted app's bots go by; an agent on a
 * computer names its conversations instead.
 */
@Composable
private fun usedText(client: Local.Client): String {
    val model = LocalModel.current
    val mine = model.sessions.filter { it.createdBy == client.clientId }.sortedByDescending { dateOf(it.createdAt) }
    val started = mine.firstOrNull()?.let { dateOf(it.createdAt) }
    val seen = if (client.hasLastSeen()) dateOf(client.lastSeen) else null
    val last = listOfNotNull(started, seen).maxOrNull() ?: return L("Not used yet")
    val names = mutableListOf<String>()
    if (client.custodian.isNotEmpty()) {
        for (s in mine) if (s.createdAs.isNotEmpty() && s.createdAs !in names && names.size < 2) names += s.createdAs
    }
    val ago = agoText(last, model.now)
    return if (names.isEmpty()) L("Used %@", ago) else L("%@ · used %@", listText(names), ago)
}

/** One grant: what it can use, how it connects, and renewing, changing or disconnecting it. */
@Composable
fun GrantView(id: String) {
    val model = LocalModel.current
    val scope = rememberCoroutineScope()
    var confirmDisconnect by remember { mutableStateOf(false) }
    var renaming by remember { mutableStateOf(false) }
    var newName by remember { mutableStateOf("") }
    var wakes by remember { mutableStateOf<List<Local.Wake>?>(null) }
    val c = model.grant(id)
    // Its doorbells, again whenever a sheet closes: one may have changed them.
    LaunchedEffect(model.sheet, c?.clientId) {
        val api = model.api
        if (model.sheet == null && c != null && api != null) wakes = runCatching { api.listWakes(c.clientId) }.getOrNull()
    }
    val name = c?.let { io.hermesh.android.ui.AgentLogo.name(it.label) } ?: ""
    Page(name) {
        if (c == null) {
            item { Unavailable("checkmark.shield", L("This grant is gone"), modifier = Modifier.padding(top = 120.dp)) }
            return@Page
        }
        val days = c.daysLeft(model.now)
        val sessions = model.sessions.filter { it.createdBy == c.clientId }
        // Her's own grant (docs/her-mesh.md §3.6): no scope or expiry to change (UpdateClient refuses it).
        val her = c.herMachineId.isNotEmpty()
        item(key = "hero") {
            Column(
                Modifier.fillMaxWidth().padding(top = 12.dp, bottom = 4.dp),
                horizontalAlignment = Alignment.CenterHorizontally, verticalArrangement = Arrangement.spacedBy(8.dp),
            ) {
                GrantAvatar(c, 58.dp)
                T(name, style = Type.title2.bold)
                T(
                    L("Rename…"), Modifier.tap(id = "rename-agent") {
                        newName = name
                        renaming = true
                    },
                    style = Type.subheadline, color = colors.accent,
                )
                if (her) {
                    T(L("All computers · Doesn’t expire"), style = Type.subheadline, color = colors.secondaryLabel)
                } else {
                    val until = dateOf(c.expiresAt)?.epochSecond?.let { Formats.date(it) } ?: ""
                    T(L("Valid until %@ · %lld days left", until, days), style = Type.subheadline, color = if (days <= 7) colors.orange else colors.secondaryLabel)
                }
            }
        }
        section("scope", header = L("What it can use"), footer = L("In these projects it can do anything you can.")) {
            val spec = c.spec
            LabeledRow(L("Projects"), if (SigningPreview.isAll(spec.projectIdsList)) L("All projects (including ones added later)") else listText(spec.projectIdsList))
            LabeledRow(L("Machines"), if (SigningPreview.isAll(spec.machineIdsList)) L("All machines (including ones that join later)") else listText(spec.machineIdsList.map(model::machineName)))
            LabeledRow(L("Coding agents"), if (SigningPreview.isAll(spec.agentsList)) L("All coding agents") else listText(spec.agentsList.map { agentTitle(it) }))
        }
        section("facts") {
            if (c.custodian.isNotEmpty()) {
                val host = runCatching { URI(c.custodian).host }.getOrNull() ?: c.custodian
                LabeledRow(L("Connects"), L("Through %@, which keeps its key", host))
            }
            val today = LocalDate.now()
            val todayCount = sessions.count { s -> s.updatedDate.atZone(ZoneId.systemDefault()).toLocalDate() == today }
            LabeledRow(L("Sessions"), L("%lld today · %lld in all", todayCount, sessions.size))
            LabeledRow(L("Last online"), if (c.online) L("Now") else if (c.hasLastSeen()) dateOf(c.lastSeen)?.let { agoText(it, model.now) } ?: "—" else "—")
            LabeledRow(L("Fingerprint")) { T(c.fingerprint, style = Type.body.monospaced, color = colors.secondaryLabel) }
        }
        section("actions", footer = L("Disconnecting revokes access immediately and stops any running sessions. Past session history is kept.")) {
            if (!her) {
                ButtonRow(L("Change What It Can Use…"), id = "change-scope") { model.sheet = SheetKind.Scope(c.grantId) }
                ButtonRow(L("Renew…"), id = "renew") { model.sheet = SheetKind.Renew(c.grantId) }
            }
            ButtonRow(L("Disconnect…"), id = "disconnect", destructive = true) { confirmDisconnect = true }
        }
        val w = wakes
        if (!w.isNullOrEmpty()) wakesSection(c, w)
        listEnd()
    }
    if (renaming && c != null) {
        val focus = remember { FocusRequester() }
        LaunchedEffect(Unit) { runCatching { focus.requestFocus() } }
        Alert(
            L("Rename This Agent"),
            L("The name you know it by, here and on your other devices; other agents see it too. Naming it after a known app (Grok Bot, Claude) shows that app’s icon."),
            dismiss = { renaming = false },
            field = { Field(newName, { newName = it }, L("Name"), Modifier.fillMaxWidth(), id = "agent-name", focus = focus) },
            buttons = listOf(
                AlertButton(L("Cancel"), AlertButton.Role.CANCEL),
                AlertButton(L("Rename")) { scope.launch { model.rename(c, newName) } },
            ),
        )
    }
    if (confirmDisconnect && c != null) {
        Alert(
            L("Disconnect “%@”?", name),
            L("Access will be revoked immediately and running sessions will stop. Past session history is kept. You will need to pair again to reconnect."),
            dismiss = { confirmDisconnect = false },
            buttons = listOf(
                AlertButton(L("Cancel"), AlertButton.Role.CANCEL),
                AlertButton(L("Disconnect"), AlertButton.Role.DESTRUCTIVE) { scope.launch { model.disconnect(c) } },
            ),
        )
    }
}

/**
 * An agent's doorbells (docs/agent-names.md §7): the webhook Hermesh calls to wake the agent when messages wait for
 * it, and, for a connection several bots share, one per bot.
 */
private fun androidx.compose.foundation.lazy.LazyListScope.wakesSection(client: Local.Client, wakes: List<Local.Wake>) {
    section(
        "wakes", header = L("Wake on New Messages"),
        footer = L("Hermesh calls its routine to wake it when a session it started finishes or another agent writes to it. For another bot on this connection, ask that bot."),
    ) {
        val model = LocalModel.current
        val agent = io.hermesh.android.ui.AgentLogo.name(client.label)
        for (w in wakes) {
            ListRow(id = "wake-${w.name}", onClick = { model.sheet = SheetKind.Wake(client.clientId, agent, w) }) {
                Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(2.dp)) {
                    T(L("Wake %@", w.name.ifEmpty { agent }))
                    T(wakeSub(w, model.now), style = Type.subheadline, color = colors.secondaryLabel, maxLines = 1)
                }
                T(if (w.state == "on") L("Turned On") else L("Not working"), style = Type.subheadline, color = if (w.state == "on") colors.green else colors.red)
            }
        }
    }
}

/** When it last woke it, and whether what waits was read; or why it stopped. */
private fun wakeSub(w: Local.Wake, now: java.time.Instant): String {
    if (w.state != "on") return wakeReason(w.lastStatus, w.reason)
    val at = if (w.hasLastRingAt()) dateOf(w.lastRingAt) else null
    if (at == null) return L("Not woken yet")
    val woken = L("Woken %@", agoText(at, now))
    return if (w.waiting == 0) L("%@ · all read", woken) else L("%@ · %lld waiting", woken, w.waiting)
}
