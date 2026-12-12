package io.hermesh.android.sheets

import androidx.compose.foundation.background
import androidx.compose.foundation.border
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
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.text.selection.SelectionContainer
import androidx.compose.foundation.verticalScroll
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.alpha
import androidx.compose.ui.draw.drawWithContent
import androidx.compose.ui.graphics.ColorFilter
import androidx.compose.ui.graphics.ColorMatrix
import androidx.compose.ui.graphics.Paint
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import hermesh.identity.v1.Identity
import hermesh.local.v1.Local
import io.hermesh.android.Haptic
import io.hermesh.android.LocalModel
import io.hermesh.android.PairingLink
import io.hermesh.android.SheetKind
import io.hermesh.android.links.mcpServerName
import io.hermesh.android.lookupPairing
import io.hermesh.android.ui.AgentLogo
import io.hermesh.android.ui.BarButton
import io.hermesh.android.ui.BarTextButton
import io.hermesh.android.ui.CameraAccess
import io.hermesh.android.ui.CardButton
import io.hermesh.android.ui.CardCloseButton
import io.hermesh.android.ui.CodeScanner
import io.hermesh.android.ui.Field
import io.hermesh.android.ui.FittedSheet
import io.hermesh.android.ui.ListRow
import io.hermesh.android.ui.MediumSheet
import io.hermesh.android.ui.MenuItem
import io.hermesh.android.ui.Page
import io.hermesh.android.ui.PullDownMenu
import io.hermesh.android.ui.Rounded
import io.hermesh.android.ui.Segmented
import io.hermesh.android.ui.SheetBar
import io.hermesh.android.ui.Switch
import io.hermesh.android.ui.Sym
import io.hermesh.android.ui.T
import io.hermesh.android.ui.Type
import io.hermesh.android.ui.Unavailable
import io.hermesh.android.ui.WaitingMark
import io.hermesh.android.ui.bold
import io.hermesh.android.ui.cameraAccess
import io.hermesh.android.ui.colors
import io.hermesh.android.ui.copyText
import io.hermesh.android.ui.glass
import io.hermesh.android.ui.monospaced
import io.hermesh.android.ui.press
import io.hermesh.android.ui.section
import io.hermesh.android.ui.semibold
import io.hermesh.android.ui.shareText
import io.hermesh.android.ui.tap
import io.hermesh.kit.APIError
import io.hermesh.kit.L
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.launch
import java.net.URI

// A port of AddSheets.swift: connecting an agent, turning MCP on, adding a machine or a trusted device, a code to scan
// or type.

/** Copy and Share for a piece of text, the phone's way of getting a command or a message to where it is needed. */
@Composable
fun CopyShareButtons(text: String, shareTitle: String = L("Share…")) {
    val model = LocalModel.current
    val context = LocalContext.current
    Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.spacedBy(10.dp)) {
        Row(
            Modifier.weight(1f).height(50.dp).glass(io.hermesh.android.ui.Capsule).press(id = "copy") { copyText(context, text, model) },
            horizontalArrangement = Arrangement.spacedBy(6.dp, Alignment.CenterHorizontally), verticalAlignment = Alignment.CenterVertically,
        ) {
            Sym("doc.on.doc", 16.dp, color = colors.accent)
            T(L("Copy"), style = Type.headline, color = colors.accent)
        }
        Row(
            Modifier.weight(1f).height(50.dp).background(colors.accent, io.hermesh.android.ui.Capsule).press(id = "share") { shareText(context, text) },
            horizontalArrangement = Arrangement.spacedBy(6.dp, Alignment.CenterHorizontally), verticalAlignment = Alignment.CenterVertically,
        ) {
            Sym("square.and.arrow.up", 16.dp, color = androidx.compose.ui.graphics.Color.White)
            T(shareTitle, style = Type.headline, color = androidx.compose.ui.graphics.Color.White)
        }
    }
}

/** Text in a monospaced box, selectable. */
@Composable
fun MonoBox(text: String) {
    SelectionContainer {
        T(text, Modifier.fillMaxWidth().background(colors.tertiaryFill, Rounded(16.dp)).padding(14.dp), style = Type.footnote.monospaced)
    }
}

/** How an agent connects (docs/connect-methods.md): with the hermesh CLI, its key its own; or over MCP, its key held by the server. */
enum class ConnectMethod { CLI, MCP }

/**
 * The personal agents people connect, the popular ones first. connector: its settings add an MCP server by its
 * address. only: the one way it can connect (a chat app runs no commands; an agent that runs them keeps its own key);
 * null: both. cliName: what it is called when it connects with the CLI, where that is another app of its maker's.
 */
data class PersonalAgentKind(
    val id: String,
    val name: String,
    val logo: String?,
    val connector: Boolean = false,
    val only: ConnectMethod? = null,
    val cliName: String? = null,
) {
    fun name(method: ConnectMethod) = if (method == ConnectMethod.CLI) cliName ?: name else name
    fun blocked(method: ConnectMethod) = only != null && only != method

    companion object {
        val all = listOf(
            PersonalAgentKind("claude", "Claude", "claude", connector = true, cliName = "Claude Code"),
            PersonalAgentKind("chatgpt", "ChatGPT", "codex", connector = true, only = ConnectMethod.MCP),
            PersonalAgentKind("grok", "Grok Bot", "grokbot"),
            PersonalAgentKind("muse", "Muse", "muse"),
            PersonalAgentKind("hermes", "Hermes Agent", null, only = ConnectMethod.CLI),
        )
    }
}

/** The official service's MCP connector, as cloud apps add it. */
const val MCP_CONNECTOR_URL = "https://mcp.hermesh.io/mcp"

/** The address a cloud app adds as a connector: the official one, or an own server's. */
fun mcpConnectorAddress(status: Local.GetStatusResponse): String = if (status.hosted) MCP_CONNECTOR_URL else status.mcpUrl

/** A line under a way to connect: what holds the key, and what that means. */
@Composable
private fun TrustLine(method: ConnectMethod, server: String, modifier: Modifier = Modifier) {
    val cli = method == ConnectMethod.CLI
    Row(modifier.fillMaxWidth(), horizontalArrangement = Arrangement.spacedBy(8.dp)) {
        Sym(if (cli) "checkmark.shield" else "exclamationmark.triangle", 15.dp, Modifier.padding(top = 1.dp), color = if (cli) colors.green else colors.orange)
        Column(verticalArrangement = Arrangement.spacedBy(2.dp)) {
            T(if (cli) L("End-to-end encrypted · zero trust") else L("Connects through %@, which holds its key", server), style = Type.footnote.semibold, color = colors.label)
            T(
                if (cli) L("Only the agent holds its key: the server can’t act as it, even if it is compromised.") else L("It can act as this agent within what you approve."),
                style = Type.footnote, color = colors.secondaryLabel,
            )
        }
    }
}

/** In place of what to send: why, with one thing to do about it. */
@Composable
private fun ColumnScope.ConnectNotice(symbol: String?, title: String, message: String, button: String, id: String, action: () -> Unit) {
    Column(
        Modifier.padding(top = 18.dp).fillMaxWidth().background(colors.tertiaryFill, Rounded(16.dp)).padding(vertical = 20.dp, horizontal = 16.dp),
        horizontalAlignment = Alignment.CenterHorizontally, verticalArrangement = Arrangement.spacedBy(8.dp),
    ) {
        if (symbol != null) {
            Box(Modifier.size(40.dp).background(colors.tertiaryFill, CircleShape), contentAlignment = Alignment.Center) { Sym(symbol, 20.dp, color = colors.secondaryLabel) }
        }
        T(title, style = Type.headline, align = TextAlign.Center)
        T(message, style = Type.footnote, color = colors.secondaryLabel, align = TextAlign.Center)
    }
    CardButton(button, Modifier.padding(top = 18.dp), id = id, action = action)
}

private val grayscale = ColorFilter.colorMatrix(ColorMatrix().apply { setToSaturation(0f) })

private fun Modifier.grayscale(on: Boolean): Modifier = if (!on) this else drawWithContent {
    val paint = Paint().apply { colorFilter = grayscale }
    drawContext.canvas.saveLayer(androidx.compose.ui.geometry.Rect(0f, 0f, size.width, size.height), paint)
    drawContent()
    drawContext.canvas.restore()
}

/**
 * Connect a personal agent, as a card like the request it leads to: the way it connects (the CLI, or MCP once the
 * owner has turned it on: docs/connect-methods.md), which agent, then what to copy or send. Its request then shows up
 * here to approve.
 */
@Composable
fun ConnectAgentSheet(mcp: Boolean) {
    val model = LocalModel.current
    var method by remember { mutableStateOf(if (mcp) ConnectMethod.MCP else ConnectMethod.CLI) }
    var kind by remember { mutableStateOf(PersonalAgentKind.all[0]) }
    var byConnector by remember { mutableStateOf(true) }
    val status = model.status
    val server = mcpServerName(status)
    val mcpOff = method == ConnectMethod.MCP && !status.mcpAllowed
    Card({ model.sheet = null }) {
        T(L("Connect Your Agent"), style = Type.title2.bold)
        Segmented(
            listOf(ConnectMethod.CLI to L("CLI · Recommended"), ConnectMethod.MCP to (if (status.mcpAllowed) L("MCP") else L("MCP · Off"))),
            method, Modifier.padding(top = 18.dp), id = "connect-method",
        ) { method = it }
        if (mcpOff) {
            ConnectNotice(
                "lock", L("MCP Connections Are Off"),
                L("An MCP connection’s key is held by %@, not by the agent. If the server is compromised, an attacker can act as these connections. An agent that can run commands should use the CLI.", server),
                L("Turn On MCP Connections…"), "mcp-turn-on",
            ) { model.sheet = SheetKind.McpOn(thenConnect = true) }
        } else {
            TrustLine(method, server, Modifier.padding(top = 14.dp))
            AgentRow(method, kind, Modifier.padding(top = 18.dp)) { kind = it }
            if (kind.blocked(method)) {
                val name = kind.name(method)
                if (method == ConnectMethod.CLI) {
                    ConnectNotice(
                        null, L("%@ can’t use the CLI", name),
                        L("%@ is a chat app: it can’t run commands or keep a key of its own, so the CLI can’t connect it. It connects through MCP only.", name),
                        L("Use MCP"), "use-mcp",
                    ) { method = ConnectMethod.MCP }
                } else {
                    ConnectNotice(
                        null, L("Connect %@ with the CLI", name),
                        L("%@ can run commands. With the CLI its key stays with it, and nothing goes through %@.", name, server),
                        L("Use the CLI"), "use-cli",
                    ) { method = ConnectMethod.CLI }
                }
            } else {
                Send(method, kind, byConnector, { byConnector = it }) { method = it }
            }
        }
    }
}

/** The agents in a row: one the chosen way can't connect is dimmed, under the way it needs. */
@Composable
private fun AgentRow(method: ConnectMethod, chosen: PersonalAgentKind, modifier: Modifier, choose: (PersonalAgentKind) -> Unit) {
    Row(modifier.fillMaxWidth(), verticalAlignment = Alignment.Top) {
        for (k in PersonalAgentKind.all) {
            val off = k.blocked(method)
            val on = k == chosen
            val name = k.name(method)
            Column(
                Modifier.weight(1f).tap(id = "agent-${k.id}", label = name) { choose(k) },
                horizontalAlignment = Alignment.CenterHorizontally, verticalArrangement = Arrangement.spacedBy(6.dp),
            ) {
                Box(contentAlignment = Alignment.BottomCenter) {
                    Box(
                        Modifier.border(2.dp, if (on) (if (off) colors.secondaryLabel else colors.accent) else androidx.compose.ui.graphics.Color.Transparent, Rounded((48 * 0.26f + 4).dp))
                            .padding(4.dp),
                    ) {
                        Box(Modifier.alpha(if (off) 0.42f else 1f).grayscale(off)) { AgentLogo(k.logo ?: k.name, 48.dp) }
                    }
                    if (off) {
                        T(
                            if (k.only == ConnectMethod.MCP) L("MCP only") else L("Use CLI"),
                            Modifier.offset(y = 5.dp).background(colors.secondaryGroupedBackground, io.hermesh.android.ui.Capsule)
                                .border(0.5.dp, colors.quaternaryLabel, io.hermesh.android.ui.Capsule).padding(horizontal = 5.dp, vertical = 1.dp),
                            style = Type.caption2.copy(fontSize = 9.5.sp, fontWeight = FontWeight.SemiBold), maxLines = 1,
                        )
                    }
                }
                T(name, style = if (on) Type.caption.semibold else Type.caption, color = if (on) colors.label else colors.secondaryLabel, maxLines = 1, align = TextAlign.Center)
            }
        }
    }
}

/** What to copy or send, for the way and the agent chosen. */
@Composable
private fun ColumnScope.Send(method: ConnectMethod, kind: PersonalAgentKind, byConnector: Boolean, setByConnector: (Boolean) -> Unit, setMethod: (ConnectMethod) -> Unit) {
    val model = LocalModel.current
    val context = LocalContext.current
    val name = kind.name(method)
    val connector = mcpConnectorAddress(model.status)
    val canConnector = method == ConnectMethod.MCP && kind.connector && connector.isNotEmpty()
    val useConnector = canConnector && byConnector
    val text = when {
        method == ConnectMethod.CLI -> connectMessage(model.status, name)
        useConnector -> connector
        else -> mcpMessage(model.status, name)
    }
    if (canConnector) {
        Segmented(listOf(true to L("Connector"), false to L("Message")), byConnector, Modifier.padding(top = 18.dp), set = setByConnector)
    }
    T(
        if (useConnector) L("Add this connector in %@", name) else L("Send this to %@", name),
        Modifier.fillMaxWidth().padding(top = 18.dp), style = Type.subheadline, color = colors.secondaryLabel,
    )
    // The CLI's message is its steps, long: the box scrolls past a few lines.
    Box(Modifier.padding(top = 10.dp).fillMaxWidth().heightIn(max = 160.dp).background(colors.tertiaryFill, Rounded(16.dp)).verticalScroll(rememberScrollState()).testTag("connect-text")) {
        SelectionContainer {
            T(text, Modifier.fillMaxWidth().padding(14.dp), style = if (useConnector) Type.footnote.monospaced else Type.callout)
        }
    }
    if (method == ConnectMethod.CLI && kind.cliName != null) {
        Note(L("Send it to Code in the Claude desktop app, or to Claude Code in a terminal. Chats on claude.ai and the phone can’t run commands: connect those through MCP."), L("Use MCP")) { setMethod(ConnectMethod.MCP) }
    } else if (method == ConnectMethod.MCP && kind.only == null) {
        Note(
            if (kind.cliName != null) L("Code in the Claude desktop app and Claude Code in a terminal can run commands: prefer the CLI for them.")
            else L("%@ takes the CLI too: end-to-end encrypted and zero trust. Prefer it where you can.", name),
            L("Use the CLI"),
        ) { setMethod(ConnectMethod.CLI) }
    }
    Row(Modifier.fillMaxWidth().padding(top = 14.dp), horizontalArrangement = Arrangement.spacedBy(8.dp), verticalAlignment = Alignment.CenterVertically) {
        WaitingMark(16.dp)
        T(if (method == ConnectMethod.MCP) L("Once connected, its request shows up here.") else L("Once it runs it, its request shows up here."), style = Type.footnote, color = colors.secondaryLabel)
    }
    CardButton(L("Copy"), Modifier.padding(top = 18.dp), symbol = "doc.on.doc") { copyText(context, text, model) }
    TextButton(L("Send…"), Modifier.padding(top = 2.dp)) { shareText(context, text) }
}

@Composable
private fun Note(text: String, button: String, action: () -> Unit) {
    Column(Modifier.fillMaxWidth().padding(top = 10.dp), verticalArrangement = Arrangement.spacedBy(2.dp)) {
        T(text, style = Type.footnote, color = colors.secondaryLabel)
        T(button, Modifier.tap(onClick = action), style = Type.footnote, color = colors.accent)
    }
}

/**
 * Turn On MCP Connections (docs/connect-methods.md §4): what it costs and what bounds it, a box to tick, then the
 * phone's unlock (the next root cert says so). Asked from Connect Your Agent, it goes back there, to MCP.
 */
@Composable
fun McpOnSheet(thenConnect: Boolean) {
    val model = LocalModel.current
    val scope = rememberCoroutineScope()
    var understood by remember { mutableStateOf(false) }
    var busy by remember { mutableStateOf(false) }
    val server = mcpServerName(model.status)
    val back = { model.sheet = if (thenConnect) SheetKind.ConnectAgent(mcp = true) else null }
    Card(back, bottom = 12) {
        T(L("Turn On MCP Connections?"), style = Type.title2.bold, align = TextAlign.Center)
        T(
            L("Cloud apps such as ChatGPT and Claude connect only through MCP. An MCP connection’s key is held by %@, not by the agent.", server),
            Modifier.fillMaxWidth().padding(top = 14.dp), style = Type.subheadline, color = colors.secondaryLabel,
        )
        T(
            L("If %@ is compromised, an attacker can act as your MCP connections: read and write files and run commands in the projects you approved for them, and read those tasks.", server),
            Modifier.padding(top = 12.dp).fillMaxWidth().background(colors.orange.copy(alpha = 0.14f), Rounded(14.dp)).padding(12.dp)
                .testTag("mcp-risk"),
            style = Type.subheadline,
        )
        T(
            L("You still approve each connection, which expires after 30 days. You can turn this off at any time: every MCP connection is then disconnected. CLI connections are end-to-end encrypted and zero trust, and are not affected."),
            Modifier.fillMaxWidth().padding(top = 12.dp), style = Type.footnote, color = colors.secondaryLabel,
        )
        Row(
            Modifier.fillMaxWidth().padding(top = 16.dp).tap(id = "mcp-understood") { understood = !understood },
            horizontalArrangement = Arrangement.spacedBy(12.dp), verticalAlignment = Alignment.CenterVertically,
        ) {
            T(L("I understand: once on, these connections are only as safe as %@.", server), Modifier.weight(1f), style = Type.subheadline)
            Switch(understood)
        }
        CardButton(L("Turn On"), Modifier.padding(top = 18.dp), symbol = "lock", enabled = understood && !busy, id = "mcp-on") {
            busy = true
            scope.launch {
                val ok = model.setMCPAllowed(true)
                busy = false
                if (ok) model.sheet = if (thenConnect) SheetKind.ConnectAgent(mcp = true) else null
            }
        }
    }
}

/**
 * What the owner sends an agent to connect it with the CLI. It is whole in itself (the install command, the connection
 * address, the verification code to compare), on the official service too: nothing in it is read from a server, which
 * is what makes this way zero trust (docs/connect-methods.md §1.2).
 */
fun connectMessage(status: Local.GetStatusResponse, agent: String): String = L(
    "Please connect yourself to my computer (Hermesh):\n1. Install: curl -fsSL https://github.com/hermeshai/hermesh/releases/latest/download/install.sh | sh -s -- --cli\n2. Sign in: ~/.local/bin/hermesh auth login %@ --name \"%@\"\n3. Tell me the verification code shown on screen. Once I confirm it on my iPhone, you’re ready.\nThen use hermesh project list to see the projects you can use, hermesh session start --project <project> --prompt \"…\" to start working, and hermesh --help for every command.\nIf you can’t run commands, or can’t keep what you install for next time, tell me instead of connecting another way.",
    status.connectAddress, agent,
)

/** What the owner sends an agent that adds the MCP server itself: the official service's page for agents, or an own server's address. */
fun mcpMessage(status: Local.GetStatusResponse, agent: String): String {
    val u = runCatching { URI(status.consoleUrl) }.getOrNull()
    if (status.hosted && u?.scheme != null && u.host != null) {
        val page = "${u.scheme}://${u.host}${if (u.port > 0) ":${u.port}" else ""}/connect/mcp"
        return L("Connect to Hermesh over MCP: follow %@. Your name in Hermesh is “%@”.", page, agent)
    }
    return L("Connect to Hermesh over MCP: add the MCP server %@ and name the connector Hermesh. Your name in Hermesh is “%@”.", status.mcpUrl, agent)
}

private enum class MachineSystem(val title: String) { MAC("Mac"), WINDOWS("Windows"), LINUX("Linux") }

internal const val INSTALL = "curl -fsSL https://github.com/hermeshai/hermesh/releases/latest/download/install.sh | sh"
private const val INSTALL_SCRIPT = "https://github.com/hermeshai/hermesh/releases/latest/download/install.ps1"

/** Where that Mac or PC gets the app: the site picks the build for it. */
private const val DOWNLOAD = "hermesh.io/download"

/**
 * Add a machine: its system as three tiles, then how: the app (a Mac or a Windows PC, which then signs in to this
 * account or joins this server) or the command to run there (Linux has only this), install.sh's or install.ps1's in
 * PowerShell; the steps numbered in one card. What it waits for, and typing a pairing code instead, at the bottom;
 * with a code to scan, "Can't Scan?" offers both other ways.
 */
@Composable
fun AddMachineSheet() {
    val model = LocalModel.current
    var forThisPhone by remember { mutableStateOf(false) }
    var system by remember { mutableStateOf(MachineSystem.MAC) }
    var app by remember { mutableStateOf(true) }
    val status = model.status
    val windows = system == MachineSystem.WINDOWS
    val viaApp = app && system != MachineSystem.LINUX
    // The command with a code to scan: on the official service, from another computer.
    val scans = !viaApp && status.hosted && !forThisPhone
    val install = if (windows) "irm $INSTALL_SCRIPT | iex" else INSTALL
    // The command with this account's address in it: the machine's request comes here by itself.
    val pinned = if (windows) "& ([scriptblock]::Create((irm $INSTALL_SCRIPT))) ${status.connectAddress}" else "$INSTALL -s -- ${status.connectAddress}"
    FittedSheet()
    Box(Modifier.fillMaxWidth()) {
        Column(Modifier.fillMaxWidth().padding(start = 20.dp, end = 20.dp, top = 44.dp, bottom = 12.dp), verticalArrangement = Arrangement.spacedBy(14.dp)) {
            T(L("Add a Machine"), Modifier.fillMaxWidth().padding(bottom = 8.dp), style = Type.title2.bold, align = TextAlign.Center)
            Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.spacedBy(10.dp)) {
                for (s in MachineSystem.entries) {
                    val on = system == s
                    val c = if (on) colors.label else colors.secondaryLabel
                    Column(
                        Modifier.weight(1f).height(78.dp)
                            .background(if (on) colors.secondaryFill else colors.tertiaryFill, Rounded(18.dp))
                            .then(if (on) Modifier.border(1.5.dp, colors.label.copy(alpha = 0.5f), Rounded(18.dp)) else Modifier)
                            .tap(id = "system-${s.title}", label = s.title) { system = s; forThisPhone = false },
                        horizontalAlignment = Alignment.CenterHorizontally, verticalArrangement = Arrangement.spacedBy(8.dp, Alignment.CenterVertically),
                    ) {
                        Box(Modifier.height(24.dp), contentAlignment = Alignment.Center) {
                            when (s) {
                                MachineSystem.MAC -> Sym("apple.logo", 22.dp, color = c)
                                MachineSystem.WINDOWS -> WindowsLogo(c)
                                MachineSystem.LINUX -> Sym("apple.terminal", 20.dp, color = c)
                            }
                        }
                        T(s.title, style = Type.subheadline, color = c)
                    }
                }
            }
            Box(Modifier.alpha(if (system == MachineSystem.LINUX) 0.4f else 1f)) {
                Segmented(listOf(true to L("Install the App"), false to L("Terminal Command")), viaApp) {
                    if (system != MachineSystem.LINUX) {
                        app = it
                        forThisPhone = false
                    }
                }
            }
            T(
                if (system == MachineSystem.LINUX) L("Linux has no app: install it with the command.") + " " + L("Agents use Claude Code and Codex on it.") else L("Agents use Claude Code and Codex on it."),
                Modifier.padding(horizontal = 4.dp), style = Type.footnote, color = colors.secondaryLabel,
            )
            Column(Modifier.fillMaxWidth().background(colors.tertiaryFill, Rounded(18.dp)).padding(16.dp), verticalArrangement = Arrangement.spacedBy(18.dp)) {
                when {
                    viaApp -> {
                        Step(1, if (windows) L("On that PC, open") else L("On that Mac, open")) { LinkBox(DOWNLOAD, "https://$DOWNLOAD") }
                        if (status.hosted) {
                            Step(2, L("Install it, open it, and sign in with the same account"))
                        } else {
                            Step(2, L("Install it, open it, and join")) { LinkBox(status.connectAddress, status.connectAddress) }
                        }
                    }
                    scans -> {
                        Step(1, L("On that machine, run")) {
                            Command(install, if (windows) L("In PowerShell, as the user you code as. It shows a code.") else L("As the user you code as. It shows a code."))
                        }
                        Step(2, L("Scan the code it shows")) {
                            CardButton(L("Scan the Code"), symbol = "qrcode.viewfinder", id = "scan") { model.sheet = SheetKind.Scan }
                            PullDownMenu({
                                listOf(
                                    MenuItem.Action(L("Enter a Pairing Code"), "keyboard") { model.sheet = SheetKind.EnterCode },
                                    MenuItem.Action(L("Install from a Terminal on This iPhone"), "apple.terminal") { forThisPhone = true },
                                )
                            }, Modifier.fillMaxWidth()) { open ->
                                T(L("Can’t Scan?"), Modifier.fillMaxWidth().tap(id = "cant-scan", onClick = open), style = Type.footnote, color = colors.accent, align = TextAlign.Center)
                            }
                        }
                    }
                    else -> {
                        Step(1, L("On that machine, run")) {
                            Command(
                                pinned,
                                when {
                                    forThisPhone -> L("With nothing to scan: its request comes here by itself. Compare the verification code.")
                                    windows -> L("In PowerShell, as the user you code as on that PC (Windows 10 or later). It installs Hermesh, runs it in the background, and shows a verification code.")
                                    else -> L("As the user you code as on that machine. It installs Hermesh, runs it in the background, and shows a verification code.")
                                },
                            )
                        }
                        Step(2, L("Approve it here"))
                    }
                }
            }
            if (!scans) {
                Row(Modifier.fillMaxWidth().padding(horizontal = 4.dp).padding(top = 4.dp), verticalAlignment = Alignment.CenterVertically) {
                    Box(Modifier.weight(1f)) {
                        // The app joins as a machine only, or as a trusted device (which is a machine too).
                        val p = model.pairings.firstOrNull { it.kind == Identity.PairingKind.PAIRING_KIND_MACHINE || it.kind == Identity.PairingKind.PAIRING_KIND_DEVICE }
                        if (p != null) {
                            T(PairingText.title(p), Modifier.tap { model.sheet = SheetKind.Pairing(p.code) }, style = Type.subheadline, color = colors.accent, maxLines = 2)
                        } else {
                            Row(horizontalArrangement = Arrangement.spacedBy(10.dp), verticalAlignment = Alignment.CenterVertically) {
                                WaitingMark(22.dp)
                                T(L("Waiting for that machine to connect…"), style = Type.subheadline, color = colors.secondaryLabel)
                            }
                        }
                    }
                    Spacer(Modifier.width(8.dp))
                    T(L("Enter a Pairing Code"), Modifier.tap { model.sheet = SheetKind.EnterCode }, style = Type.subheadline, color = colors.accent)
                }
            }
        }
        CardCloseButton(Modifier.align(Alignment.TopEnd).padding(16.dp)) { model.sheet = null }
    }
}

/** A step, numbered, with what it needs under its title. */
@Composable
private fun Step(n: Int, title: String, content: (@Composable ColumnScope.() -> Unit)? = null) {
    Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.spacedBy(12.dp)) {
        Box(Modifier.size(22.dp).background(colors.tertiaryFill, CircleShape), contentAlignment = Alignment.Center) {
            T("$n", style = Type.caption.semibold, color = colors.secondaryLabel)
        }
        Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(10.dp)) {
            Box(Modifier.heightIn(min = 22.dp), contentAlignment = Alignment.CenterStart) { T(title, style = Type.subheadline) }
            content?.invoke(this)
        }
    }
}

/** An address to open or join there, with Copy and Send. */
@Composable
private fun LinkBox(text: String, copy: String) {
    Row(horizontalArrangement = Arrangement.spacedBy(8.dp), verticalAlignment = Alignment.CenterVertically) {
        SelectionContainer(Modifier.weight(1f)) {
            T(
                text, Modifier.fillMaxWidth().background(colors.background, Rounded(10.dp)).padding(horizontal = 12.dp, vertical = 10.dp),
                style = Type.subheadline.monospaced, maxLines = 1, overflow = TextOverflow.MiddleEllipsis,
            )
        }
        CopyIcons(copy)
    }
}

/** A command to run there, what to know of it, and Copy and Send. */
@Composable
private fun Command(text: String, footer: String) {
    Column(verticalArrangement = Arrangement.spacedBy(8.dp)) {
        SelectionContainer {
            T(text, Modifier.fillMaxWidth().background(colors.background, Rounded(10.dp)).padding(12.dp), style = Type.footnote.monospaced)
        }
        Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
            T(footer, Modifier.weight(1f), style = Type.footnote, color = colors.secondaryLabel)
            CopyIcons(text)
        }
    }
}

/** Copy and Send as two small glass circles. */
@Composable
fun CopyIcons(text: String) {
    val model = LocalModel.current
    val context = LocalContext.current
    Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
        Box(Modifier.size(36.dp).glass(CircleShape).press(label = L("Copy")) { copyText(context, text, model) }, contentAlignment = Alignment.Center) {
            Sym("doc.on.doc", 15.dp, color = colors.label)
        }
        Box(Modifier.size(36.dp).glass(CircleShape).press(label = L("Send…")) { shareText(context, text) }, contentAlignment = Alignment.Center) {
            Sym("square.and.arrow.up", 15.dp, color = colors.label)
        }
    }
}

/** The Windows logo: four panes. */
@Composable
private fun WindowsLogo(color: androidx.compose.ui.graphics.Color) {
    Column(Modifier.size(19.dp), verticalArrangement = Arrangement.spacedBy(1.5.dp)) {
        repeat(2) {
            Row(Modifier.weight(1f), horizontalArrangement = Arrangement.spacedBy(1.5.dp)) {
                repeat(2) { Box(Modifier.weight(1f).fillMaxSize().background(color)) }
            }
        }
    }
}

/** The camera, reading a Hermesh code: a machine's QR in its terminal, or an agent's link. */
@Composable
fun ScanSheet() {
    val model = LocalModel.current
    val scope = rememberCoroutineScope()
    var error by remember { mutableStateOf<String?>(null) }
    val access = cameraAccess()
    Column(Modifier.fillMaxSize()) {
        SheetBar(L("Scan the Code"), close = { model.sheet = null })
        Box(Modifier.fillMaxSize()) {
            when (access) {
                CameraAccess.GRANTED -> {
                    CodeScanner(Modifier.fillMaxSize()) { text ->
                        val code = PairingLink.code(scanned = text)
                        if (code == null) {
                            error = L("That isn’t a Hermesh code.")
                            false
                        } else {
                            Haptic.SUCCESS.play()
                            scope.launch { model.openPairingCode(code) }
                            true
                        }
                    }
                    T(
                        error ?: L("Point the camera at the code in the terminal."),
                        Modifier.align(Alignment.BottomCenter).padding(bottom = 40.dp, start = 20.dp, end = 20.dp).glass(io.hermesh.android.ui.Capsule)
                            .padding(horizontal = 16.dp, vertical = 10.dp),
                        style = Type.callout, align = TextAlign.Center,
                    )
                }
                CameraAccess.DENIED -> Unavailable(
                    "camera", L("No camera to scan with"), L("Allow Hermesh to use the camera in Settings, or enter the pairing code."),
                    Modifier.align(Alignment.Center),
                ) {
                    T(L("Enter the Pairing Code…"), Modifier.tap { model.sheet = SheetKind.EnterCode }, style = Type.body, color = colors.accent)
                }
                CameraAccess.UNKNOWN -> {}
            }
        }
    }
}

/** A pairing code from a terminal, for a machine or agent that came without the connection address. */
@Composable
fun EnterCodeSheet() {
    val model = LocalModel.current
    val scope = rememberCoroutineScope()
    var code by remember { mutableStateOf("") }
    var busy by remember { mutableStateOf(false) }
    var error by remember { mutableStateOf<String?>(null) }
    MediumSheet()
    LaunchedEffect(Unit) {
        val demo = model.api?.demo
        if (code.isEmpty() && demo != null) code = demo.pairing(Identity.PairingKind.PAIRING_KIND_MACHINE)
    }
    fun find() {
        busy = true
        error = null
        scope.launch {
            try {
                val p = model.api?.lookupPairing(code.trim()) ?: return@launch
                model.notePairing(p)
                model.sheet = SheetKind.Pairing(p.code)
            } catch (e: CancellationException) {
                throw e
            } catch (e: Throwable) {
                error = (e as? APIError)?.message ?: e.message
            } finally {
                busy = false
            }
        }
    }
    Page(
        L("Enter a Pairing Code"),
        leading = { BarButton("xmark", L("Close"), "close") { model.sheet = null } },
        trailing = { BarTextButton(if (busy) L("Finding…") else L("Find"), enabled = code.isNotEmpty() && !busy, prominent = true) { find() } },
    ) {
        section(
            "code",
            footerContent = {
                if (error != null) T(error!!, color = colors.red)
                else if (model.isDemo) T(L("A sample code is filled in. Tap Find to try approving a simulated machine."))
                else T(L("The code a machine or agent shows in its terminal. Its request then opens here, to approve."))
            },
        ) {
            ListRow {
                Field(
                    code, { code = it.uppercase() }, L("Pairing code"), Modifier.fillMaxWidth(), style = Type.body.monospaced, id = "pairing-code",
                    capitals = true, corrections = false, done = { if (code.isNotEmpty() && !busy) find() },
                )
            }
        }
    }
}

/** Another trusted device, so this phone is not the only one that can approve: on it, Hermesh joins this account, and its request comes here. */
@Composable
fun AddDeviceSheet() {
    val model = LocalModel.current
    val status = model.status
    Page(L("Add a Trusted Device"), leading = { BarButton("xmark", L("Close"), "close") { model.sheet = null } }) {
        item("intro") {
            T(
                L("Another iPhone or a Mac can approve too. If you lose this iPhone, it keeps your machines and agents working."),
                Modifier.padding(horizontal = 36.dp).padding(top = 12.dp), style = Type.footnote, color = colors.secondaryLabel,
            )
        }
        section("other", header = L("1. On the other device")) {
            if (status.hosted) {
                ListRow { T(L("Install Hermesh on it and sign in with the same account.")) }
            } else {
                Column(Modifier.padding(16.dp), verticalArrangement = Arrangement.spacedBy(12.dp)) {
                    T(L("Install Hermesh on it, choose Use Your Own Server…, and type this connection address:"))
                    MonoBox(status.connectAddress)
                }
            }
        }
        if (!status.hosted) {
            item("share") { Box(Modifier.padding(horizontal = 16.dp).padding(top = 12.dp)) { CopyShareButtons(status.connectAddress, L("Send…")) } }
        }
        section("approve", header = L("2. Approve it here"), footer = L("Compare the code it shows, then type the two digits this iPhone shows on it.")) {
            val p = model.pairings.firstOrNull { it.kind == Identity.PairingKind.PAIRING_KIND_DEVICE }
            if (p != null) {
                ListRow(onClick = { model.sheet = SheetKind.Pairing(p.code) }) { T(PairingText.title(p), color = colors.accent) }
            } else {
                ListRow {
                    Row(horizontalArrangement = Arrangement.spacedBy(10.dp), verticalAlignment = Alignment.CenterVertically) {
                        WaitingMark(22.dp)
                        T(L("Waiting for its request…"), color = colors.secondaryLabel)
                    }
                }
            }
        }
    }
}
