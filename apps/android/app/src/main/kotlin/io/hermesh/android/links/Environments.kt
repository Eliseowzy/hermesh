package io.hermesh.android.links

import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ColumnScope
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.navigationBarsPadding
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
import androidx.compose.ui.draw.alpha
import androidx.compose.ui.draw.clip
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.geometry.Size
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.RectangleShape
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import hermesh.identity.v1.Identity
import hermesh.local.v1.Local
import hermesh.machine.v1.Machine.AgentProblem
import hermesh.machine.v1.Machine.AgentStatus
import hermesh.machine.v1.Machine.ListWorkspacesResponse
import hermesh.machine.v1.Machine.StorageCleanupPhase
import hermesh.machine.v1.Machine.StorageCleanupStatus
import hermesh.machine.v1.Machine.Workspace
import hermesh.machine.v1.Machine.WorkspaceBlock
import io.hermesh.android.BuildConfig
import io.hermesh.android.GroupAbility
import io.hermesh.android.LocalModel
import io.hermesh.android.Root
import io.hermesh.android.Route
import io.hermesh.android.SheetKind
import io.hermesh.android.can
import io.hermesh.android.groupsWith
import io.hermesh.android.isGroup
import io.hermesh.android.isNewerVersion
import io.hermesh.android.platformText
import io.hermesh.android.sheets.HostedSheet
import io.hermesh.android.sheets.ProjectGroupView
import io.hermesh.android.sheets.codingAgentIDs
import io.hermesh.android.ui.ActivityIndicator
import io.hermesh.android.ui.Alert
import io.hermesh.android.ui.AlertButton
import io.hermesh.android.ui.BadgeSize
import io.hermesh.android.ui.BarButton
import io.hermesh.android.ui.ButtonLook
import io.hermesh.android.ui.ButtonRow
import io.hermesh.android.ui.Capsule
import io.hermesh.android.ui.ConfirmAnchor
import io.hermesh.android.ui.DoneButton
import io.hermesh.android.ui.EnvironmentBadge
import io.hermesh.android.ui.EnvironmentStatusDot
import io.hermesh.android.ui.Field
import io.hermesh.android.ui.LabeledRow
import io.hermesh.android.ui.ListRow
import io.hermesh.android.ui.MenuItem
import io.hermesh.android.ui.NavRow
import io.hermesh.android.ui.Page
import io.hermesh.android.ui.PageLoader
import io.hermesh.android.ui.PresentedSheet
import io.hermesh.android.ui.PullDownMenu
import io.hermesh.android.ui.Rounded
import io.hermesh.android.ui.Segmented
import io.hermesh.android.ui.SettingsIcon
import io.hermesh.android.ui.SheetHeight
import io.hermesh.android.ui.SmallButton
import io.hermesh.android.ui.SwipeAction
import io.hermesh.android.ui.SwipeRow
import io.hermesh.android.ui.Sym
import io.hermesh.android.ui.T
import io.hermesh.android.ui.ToggleRow
import io.hermesh.android.ui.Type
import io.hermesh.android.ui.Unavailable
import io.hermesh.android.ui.bold
import io.hermesh.android.ui.colors
import io.hermesh.android.ui.confirmAnchor
import io.hermesh.android.ui.copyText
import io.hermesh.android.ui.environmentSpokenState
import io.hermesh.android.ui.environmentState
import io.hermesh.android.ui.glass
import io.hermesh.android.ui.listEnd
import io.hermesh.android.ui.medium
import io.hermesh.android.ui.monospaced
import io.hermesh.android.ui.press
import io.hermesh.android.ui.section
import io.hermesh.android.ui.semibold
import io.hermesh.android.ui.separatorInset
import io.hermesh.android.ui.shareText
import io.hermesh.android.ui.tap
import io.hermesh.her.herReachable
import io.hermesh.kit.APIError
import io.hermesh.kit.L
import io.hermesh.sessions.agentTitle
import io.hermesh.sessions.agoText
import io.hermesh.sessions.dateOf
import io.hermesh.sessions.listText
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch
import java.time.Duration
import java.time.Instant

// A port of Environments.swift and MachinesView.swift: the environments and what each has (docs/settings-environments.md
// §4.2, §5.9), one page per environment, as Settings shows a device, and its pages.

/** Whether this machine advertises a desktop screen (ready, missing permission, locked, or turned off). */
val Local.Machine.hasRemoteDesktop: Boolean
    get() = hasStatus() && status.hasScreen() && (status.screen.available || status.screen.way.isNotEmpty() || status.screen.off)

/** A size as Files counts it (decimal units, as ByteCountFormatter's .file). */
fun byteText(n: Long): String {
    if (n < 1000) return if (n == 0L) L("Zero KB") else L("%lld bytes", n)
    val units = listOf("KB", "MB", "GB", "TB", "PB")
    var v = n / 1000.0
    var i = 0
    while (v >= 1000 && i < units.size - 1) {
        v /= 1000
        i++
    }
    val digits = when (i) { 0 -> 0; 1 -> 1; else -> 2 }
    val s = String.format(io.hermesh.kit.Formats.locale, "%.${digits}f", v).let { if (digits > 0) it.trimEnd('0').trimEnd('.', ',') else it }
    return "$s ${units[i]}"
}

/** hermeshd there answers method of its admin service; null for a machine from before the list, taken as yes. */
fun machineAnswers(m: Local.Machine, method: String): Boolean? = if (m.status.methodsList.isEmpty()) null else method in m.status.methodsList

/** Her runs on it, or her data is still there. */
fun herData(m: Local.Machine): Boolean = if (m.hasStatus()) m.status.her.data else m.her.data

fun workspaceText(w: Identity.Workspace): String = if (w == Identity.Workspace.WORKSPACE_IN_PLACE) L("In place") else L("Separate worktree")

/** Where each coding agent says how to install it. */
val installPage = mapOf(
    "claude" to "https://code.claude.com/docs/en/setup",
    "codex" to "https://github.com/openai/codex",
    "antigravity" to "https://github.com/google-antigravity/antigravity-cli",
    "cursor" to "https://cursor.com/docs/cli/installation",
    "goose" to "https://github.com/aaif-goose/goose",
    "kiro" to "https://kiro.dev/docs/getting-started/installation/",
    "deepseek" to "https://github.com/deepseek-ai/deepseek-harness",
    "minimax" to "https://code.minimax.io",
)

val providerLoginCommands = mapOf(
    "claude" to "claude", "codex" to "codex login", "antigravity" to "hermesh agent login antigravity", "copilot" to "copilot",
    "opencode" to "opencode auth login", "qoder" to "qodercli", "qoder-cn" to "qoderclicn", "qwen" to "qwen", "kimi" to "kimi",
    "codebuddy" to "codebuddy", "minimax" to "mcode login", "grok" to "grok", "auggie" to "auggie login",
)

/** The command that installs or updates Hermesh on a Mac or Linux machine. */
const val INSTALL_COMMAND = "curl -fsSL https://github.com/hermeshai/hermesh/releases/latest/download/install.sh | sh"

class SortedAgents(val installed: List<AgentStatus>, val troubled: List<AgentStatus>, val checking: List<AgentStatus>, val missing: List<String>)

/**
 * A machine's coding agents sorted out: installed (signed in first, then Claude Code and Codex, then by name),
 * troubled (e.g. desktop app without CLI), still being checked, not installed (excluding retired Gemini CLI).
 */
fun sortedAgents(agents: List<AgentStatus>): SortedAgents {
    val first = listOf("claude", "codex")
    fun rank(a: AgentStatus) = first.indexOf(a.name).let { if (it < 0) first.size else it }
    val installed = agents.filter { it.available }.sortedWith(compareBy({ if (it.loggedIn) 0 else 1 }, { rank(it) }, { agentTitle(it.name) }))
    val troubled = agents.filter {
        !it.available && !it.checking && it.problem != AgentProblem.AGENT_PROBLEM_UNSPECIFIED && it.problem != AgentProblem.AGENT_PROBLEM_NOT_FOUND
    }
    val checking = agents.filter { it.checking && !it.available }
    val listed = (installed + troubled + checking).map { it.name }.toSet()
    return SortedAgents(installed, troubled, checking, codingAgentIDs.filter { it != "gemini" && it !in listed })
}

/** iOS's system colours that the palette doesn't carry, for settings tiles. */
private object Tiles {
    val gray = Color(0xFF8E8E93)
    val cyan = Color(0xFF00C0E8)
    val teal = Color(0xFF00C3D0)
    val purple = Color(0xFFAF52DE)
    val blue = Color(0xFF0088FF)
    val brown = Color(0xFFAC7F5E)
    val indigo = Color(0xFF6155F5)
}

/** The green shield of a trusted device. */
@Composable
fun TrustedMark() = Sym("checkmark.shield.fill", 13.dp, color = colors.green, label = L("Trusted device"))

/** An environment in a list: its badge, name and system (or when it was last online), and what runs there. */
@Composable
fun MachineRow(m: Local.Machine, trusted: Boolean, onClick: () -> Unit) {
    val model = LocalModel.current
    val st = model.environmentState(m)
    val running = m.status.runningSessions
    NavRow(
        m.machineName, Modifier.separatorInset(62.dp), id = "machine-${m.machineName}",
        leading = {
            Row(horizontalArrangement = Arrangement.spacedBy(12.dp), verticalAlignment = Alignment.CenterVertically) {
                EnvironmentBadge(m, BadgeSize.LG, tiled = true, state = st)
            }
        },
        valueContent = if (st.isLit && !m.status.paused && running > 0) ({ T(L("%lld running", running), style = Type.subheadline, color = colors.secondaryLabel) }) else null,
        onClick = onClick,
        titleContent = {
            Column(Modifier.semantics(mergeDescendants = true) {}, verticalArrangement = Arrangement.spacedBy(2.dp)) {
                Row(horizontalArrangement = Arrangement.spacedBy(5.dp), verticalAlignment = Alignment.CenterVertically) {
                    T(m.machineName, style = Type.body, color = if (st.isLit) colors.label else colors.secondaryLabel)
                    if (trusted) TrustedMark()
                }
                T(
                    if (m.online) platformText(m.status.platform) else L("Last online %@", lastSeenText(m)),
                    style = Type.subheadline, color = colors.secondaryLabel,
                )
            }
        },
        spoken = model.environmentSpokenState(m),
    )
}

@Composable
private fun lastSeenText(m: Local.Machine): String {
    val model = LocalModel.current
    return (if (m.hasLastSeen()) dateOf(m.lastSeen) else null)?.let { agoText(it, model.now) } ?: L("a long time ago")
}

/** The environments, each opening its page: where the overview sends the owner when several can't be reached. */
@Composable
fun EnvironmentsView(isRoot: Boolean) {
    val model = LocalModel.current
    val trusted = model.devices.map { it.machineId }.filter { it.isNotEmpty() }.toSet()
    Page(
        L("Environments"), large = true,
        leading = if (isRoot) ({ io.hermesh.android.main.MenuButton() }) else null,
        trailing = { BarButton("plus", L("Add Environment…"), "add-machine") { model.sheet = SheetKind.AddMachine } },
    ) {
        section("machines") { EnvironmentRows(trusted) }
        listEnd()
    }
}

/** One row per environment, its state on the right. */
@Composable
fun EnvironmentRows(trusted: Set<String> = emptySet()) {
    val model = LocalModel.current
    for (m in model.machines) {
        MachineRow(m, m.machineId in trusted) { model.push(Route.Machine(m.machineId)) }
    }
    if (model.machines.isEmpty()) {
        if (model.hasWorld) {
            ListRow { T(L("No environments yet."), color = colors.secondaryLabel) }
        } else {
            PageLoader(L("Reading your environments…"), bare = true)
        }
    }
}

private sealed class Confirm {
    data class Update(val running: Int) : Confirm()
    data object Remove : Confirm()
}

private enum class Help { RECONNECT, UPDATE }

/**
 * An environment: its icon, name and state; paused, a banner to resume; its name, agent providers, projects, Her and
 * storage, each a page; its system and Hermesh; pausing and removing it.
 */
@Composable
fun EnvironmentView(id: String) {
    val model = LocalModel.current
    val m = model.machines.firstOrNull { it.machineId == id }
    if (m == null) {
        Page("") { item { Unavailable("desktopcomputer", L("This environment is gone"), modifier = Modifier.padding(top = 120.dp)) } }
        return
    }
    val scope = rememberCoroutineScope()
    var confirm by remember { mutableStateOf<Confirm?>(null) }
    var help by remember { mutableStateOf<Help?>(null) }
    var storage by remember { mutableStateOf<ListWorkspacesResponse?>(null) }
    val agents = sortedAgents(m.status.agentsList)
    val enabledInstalled = agents.installed.filter { !it.disabled }
    val ready = enabledInstalled.count { it.loggedIn }
    val unsigned = enabledInstalled.size - ready
    val disabledCount = agents.installed.size - enabledInstalled.size
    val projects = model.projects.count { it.machineId == m.machineId }
    val version = m.status.version.ifEmpty { m.version }
    val updPhase = model.machineUpdatePhase(m)
    val supportsUpdateStatus = "machine_update" in m.status.abilitiesList
    val canRemoteUpdate = supportsUpdateStatus && m.status.update.supported
    val availVer = m.status.update.availableVersion
    val hasUpdate = if (supportsUpdateStatus) availVer.isNotEmpty() && isNewerVersion(availVer, version) else isOlder(version)
    val runningTasks = model.runningTasksCount(m)
    val answers = machineAnswers(m, "ListWorkspaces")
    val device = model.devices.firstOrNull { it.machineId == m.machineId }
    val hasHer = m.her.enabled || herData(m)

    LaunchedEffect(m.online) {
        // A machine looks for its coding agents when asked: opened with none listed (just joined), it is asked once.
        if (m.online && m.status.agentsList.isEmpty()) model.recheck(m.machineId)
        if (m.online && answers != false) storage = runCatching { model.workspaces(m.machineId, cached = true) }.getOrNull()
    }

    fun remove(eraseHer: Boolean) {
        scope.launch { if (device != null) model.removeDevice(device, eraseHer) else model.remove(m, eraseHer) }
    }

    Box {
        Page(m.machineName, onRefresh = { model.recheck(m.machineId) }) {
            item(key = "hero") { Hero(m, device != null) }
            if (m.online && m.status.paused) {
                item(key = "paused") {
                    Row(
                        Modifier.fillMaxWidth().padding(horizontal = 16.dp).padding(top = 16.dp).background(colors.orange.copy(alpha = 0.12f), Rounded(26.dp))
                            .padding(horizontal = 20.dp, vertical = 12.dp),
                        horizontalArrangement = Arrangement.spacedBy(12.dp), verticalAlignment = Alignment.CenterVertically,
                    ) {
                        Sym("pause.circle.fill", 20.dp, color = colors.orange)
                        Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(2.dp)) {
                            T(L("Not accepting new tasks"))
                            T(L("Running tasks go on; new ones start once you resume."), style = Type.subheadline, color = colors.secondaryLabel)
                        }
                        SmallButton(L("Resume"), id = "env-resume") { scope.launch { model.setPaused(m, false) } }
                    }
                }
            }
            if (!m.online && updPhase == null) {
                section("offline") { ButtonRow(L("How to Reconnect"), id = "machine-offline", symbol = "questionmark.circle") { help = Help.RECONNECT } }
            }
            section("name") {
                NavRow(L("Name"), value = m.machineName, id = "env-name", enabled = m.online) { model.push(Route.EnvironmentName(m.machineId)) }
            }
            section("pages") {
                Entry(L("Agent Providers"), "chevron.left.forwardslash.chevron.right", Tiles.gray, Route.Providers(m.machineId), "env-providers",
                    off = !m.online && model.providerMachine(m).status.providerMaintenanceList.isEmpty()) {
                    if (m.online) {
                        Row {
                            T(L("%lld available", ready))
                            if (unsigned > 0) T(" · $unsigned", color = colors.orange)
                            if (disabledCount > 0) T(L(" · %lld disabled", disabledCount))
                        }
                    } else {
                        T("—")
                    }
                }
                Entry(L("Network"), "globe", Tiles.cyan, Route.Network(m.machineId), "env-network", off = !m.online) {
                    T(
                        when {
                            !m.online -> "—"
                            machineAnswers(m, "TestNetworkProxy") == false -> L("Needs Update")
                            else -> networkSummaryText(m)
                        },
                    )
                }
                Entry(L("Projects"), "folder.fill", Tiles.teal, Route.Projects(m.machineId), "env-projects", off = !m.online) { T(if (m.online) "$projects" else "—") }
                Entry(L("Her"), "heart.fill", Tiles.purple, Route.EnvironmentHer(m.machineId), "env-her", off = false) { T(if (m.her.enabled) L("On") else L("Off")) }
                if (m.hasRemoteDesktop) {
                    val s = m.status.screen
                    Entry(L("Remote Desktop"), "display", Tiles.blue, Route.RemoteDesktop(m.machineId), "env-screen", off = !m.online) {
                        when {
                            !m.online -> T("—")
                            s.off -> T(L("Off"))
                            s.error == "screen_recording" || s.error == "consent" || (s.way == "darwin" && !s.canControl) -> T(L("Needs Permission"), color = colors.orange)
                            s.error == "locked" -> T(L("Locked"))
                            s.viewer.isNotEmpty() -> T(s.viewer)
                            else -> T(L("On"))
                        }
                    }
                }
                Entry(L("Storage"), "externaldrive.fill", Tiles.brown, Route.Storage(m.machineId), "env-storage", off = !m.online) {
                    val snap = model.workspaceSnapshots[m.machineId] ?: storage
                    val total = snap?.let { r -> r.workspacesList.sumOf { it.sizeBytes } + if (r.hasData()) r.data.totalBytes else 0L }
                    when {
                        !m.online -> T("—")
                        answers == false -> T(L("Needs Update"))
                        storageCleanupIsActive(model.activeStorageCleanup(m.machineId)) -> Row(horizontalArrangement = Arrangement.spacedBy(6.dp), verticalAlignment = Alignment.CenterVertically) {
                            ActivityIndicator(size = 14.dp, color = colors.accent)
                            T(if (total != null) L("Cleaning · %@", byteText(total)) else L("Cleaning…"), color = colors.accent)
                        }
                        total != null -> T(byteText(total))
                        else -> T("")
                    }
                }
            }
            section("system") {
                val platform = platformText(m.status.platform)
                if (platform.isNotEmpty()) LabeledRow(L("Operating System"), platform)
                if (version.isNotEmpty()) {
                    LabeledRow("Hermesh") {
                        Row(horizontalArrangement = Arrangement.spacedBy(10.dp), verticalAlignment = Alignment.CenterVertically) {
                            T(version, maxLines = 1, overflow = TextOverflow.MiddleEllipsis)
                            if (updPhase != null) {
                                Row(Modifier.testTag("machine-updating"), horizontalArrangement = Arrangement.spacedBy(6.dp), verticalAlignment = Alignment.CenterVertically) {
                                    ActivityIndicator(size = 16.dp)
                                    T(if (updPhase == "waiting") L("Waiting for Idle…") else L("Updating…"), style = Type.subheadline, color = colors.secondaryLabel)
                                }
                            } else if (hasUpdate) {
                                SmallButton(L("Update"), look = ButtonLook.GLASS, id = "machine-update") {
                                    if (m.online && canRemoteUpdate) confirm = Confirm.Update(runningTasks) else help = Help.UPDATE
                                }
                            }
                        }
                    }
                }
            }
            if (m.online) {
                section("accept", footer = L("Running tasks aren’t affected.")) {
                    ButtonRow(if (m.status.paused) L("Accept New Tasks") else L("Stop Accepting New Tasks"), id = "accept-sessions") {
                        scope.launch { model.setPaused(m, !m.status.paused) }
                    }
                }
            }
            section("remove", footer = if (device != null) L("“%@” is also your trusted device: removing it removes the device too.", m.machineName) else null) {
                ButtonRow(L("Remove…"), id = "env-remove", destructive = true, center = true) { confirm = Confirm.Remove }
            }
            listEnd()
        }
        HostedSheet(help != null, dismiss = { help = null }) {
            when (help) {
                Help.RECONNECT -> CommandSheet(
                    L("How to Reconnect"), L("Make sure it’s on and online, then run this there:"), "hermeshd status",
                    details = model.unreachable.firstOrNull { it.machineId == m.machineId }?.error ?: "",
                ) { help = null }
                Help.UPDATE -> CommandSheet(L("Update Hermesh"), L("On %@, run the install command again:", m.machineName), INSTALL_COMMAND) { help = null }
                null -> {}
            }
        }
    }

    when (val c = confirm) {
        is Confirm.Update -> {
            val title = if (c.running > 0) L("%lld tasks are running on “%@”", c.running, m.machineName) else L("Update Hermesh on “%@”?", m.machineName)
            val message = when {
                c.running > 0 -> L("“Update When Idle” waits for active tasks to finish before restarting. “Interrupt and Update Now” stops active turns (keeping session history) and updates immediately.")
                availVer.isNotEmpty() -> L("“%@” will update to Hermesh %@ and restart briefly.", m.machineName, availVer)
                else -> L("“%@” will update to the latest release and restart briefly.", m.machineName)
            }
            val buttons = if (c.running > 0) {
                listOf(
                    AlertButton(L("Update When Idle")) { scope.launch { model.updateMachine(m, whenIdle = true) } },
                    AlertButton(L("Interrupt and Update Now"), AlertButton.Role.DESTRUCTIVE) { scope.launch { model.updateMachine(m, whenIdle = false) } },
                    AlertButton(L("Cancel"), AlertButton.Role.CANCEL),
                )
            } else {
                listOf(AlertButton(L("Cancel"), AlertButton.Role.CANCEL), AlertButton(L("Update")) { scope.launch { model.updateMachine(m, whenIdle = false) } })
            }
            Alert(title, message, dismiss = { confirm = null }, buttons = buttons)
        }
        Confirm.Remove -> {
            val title = device?.let { L("Remove the trusted device “%@”?", it.label) } ?: L("Remove the environment “%@”?", m.machineName)
            val base = if (device != null) {
                L("This device will immediately lose approval rights and its own machine will be removed. Machines and agents it previously approved will be re-signed by this iPhone so they keep working (requires Face ID).")
            } else {
                L("This environment will disconnect immediately and running tasks will stop. You will need to pair it again to reconnect.")
            }
            val message = when {
                !hasHer -> base
                herReachable(m) -> base + "\n\n" + L("Kept, Her’s data stays on it. Erasing deletes her assistants, conversations, memory, routines, files, connectors and model logins there, and can’t be undone.")
                else -> base + "\n\n" + L("Her’s data stays on it: it’s offline, so it can’t be erased now.")
            }
            val buttons = if (hasHer && herReachable(m)) {
                listOf(
                    AlertButton(L("Remove, Keep Her’s Data"), AlertButton.Role.DESTRUCTIVE) { remove(false) },
                    AlertButton(L("Remove and Erase Her’s Data"), AlertButton.Role.DESTRUCTIVE) { remove(true) },
                    AlertButton(L("Cancel"), AlertButton.Role.CANCEL),
                )
            } else {
                listOf(AlertButton(L("Cancel"), AlertButton.Role.CANCEL), AlertButton(L("Remove"), AlertButton.Role.DESTRUCTIVE) { remove(false) })
            }
            Alert(title, message, dismiss = { confirm = null }, buttons = buttons)
        }
        null -> {}
    }
}

/** The machine's Hermesh is older than this app's. A build of no release (0.0.0) is never older. */
private fun isOlder(v: String): Boolean {
    val a = io.hermesh.android.versionParts(v) ?: return false
    if (a.all { it == 0 }) return false
    val b = io.hermesh.android.versionParts(BuildConfig.VERSION_NAME) ?: return false
    for (i in 0 until minOf(a.size, b.size)) if (a[i] != b[i]) return a[i] < b[i]
    return a.size < b.size
}

/** A row that opens one of its pages: a tile, its name and a value. */
@Composable
private fun Entry(title: String, symbol: String, color: Color, route: Route, id: String, off: Boolean, value: @Composable () -> Unit) {
    val model = LocalModel.current
    // The line under it starts at the title, past the tile (20 + 29 + 12).
    NavRow(title, Modifier.separatorInset(61.dp), id = id, enabled = !off, leading = { SettingsIcon(symbol, color) }, valueContent = value) { model.push(route) }
}

/** Its icon, name, system, and a capsule: online and what runs there, paused, or offline since when. */
@Composable
private fun Hero(m: Local.Machine, trusted: Boolean) {
    val model = LocalModel.current
    val running = m.status.runningSessions
    val st = model.environmentState(m)
    Column(
        Modifier.fillMaxWidth().padding(top = 8.dp, bottom = 4.dp).semantics(mergeDescendants = true) {},
        horizontalAlignment = Alignment.CenterHorizontally, verticalArrangement = Arrangement.spacedBy(8.dp),
    ) {
        EnvironmentBadge(m, BadgeSize.HERO, tiled = true, showDot = false, state = st)
        Row(horizontalArrangement = Arrangement.spacedBy(6.dp), verticalAlignment = Alignment.CenterVertically) {
            T(m.machineName, style = Type.title2.bold)
            if (trusted) TrustedMark()
        }
        T(platformText(m.status.platform), style = Type.subheadline, color = colors.secondaryLabel)
        Row(
            Modifier.background(colors.secondaryGroupedBackground, Capsule).padding(horizontal = 12.dp, vertical = 5.dp).testTag("env-state"),
            horizontalArrangement = Arrangement.spacedBy(6.dp), verticalAlignment = Alignment.CenterVertically,
        ) {
            EnvironmentStatusDot(st, 6.5.dp)
            T(
                when {
                    !m.online && model.machineUpdatePhase(m) != null -> L("Updating…")
                    !m.online -> L("Offline · last online %@", lastSeenText(m))
                    m.status.paused -> L("Paused")
                    running > 0 -> L("Online · %lld tasks running", running)
                    else -> L("Online")
                },
                style = Type.footnote, color = colors.secondaryLabel,
            )
        }
    }
}

/**
 * A command to run on a machine, to copy or send there: what it is for, the command, and what went wrong when that
 * is known.
 */
@Composable
fun CommandSheet(title: String, message: String, command: String, details: String = "", close: () -> Unit) {
    val model = LocalModel.current
    val context = LocalContext.current
    var open by remember { mutableStateOf(false) }
    io.hermesh.android.ui.FittedSheet()
    Column {
        io.hermesh.android.ui.SheetBar(title, close = close)
        Column(Modifier.padding(start = 20.dp, end = 20.dp, top = 8.dp, bottom = 24.dp), verticalArrangement = Arrangement.spacedBy(16.dp)) {
            T(message, color = colors.secondaryLabel)
            MonoBox(command)
            CopyShareButtons(command, L("Send…")) { copyText(context, command, model) }
            if (details.isNotEmpty()) {
                Row(Modifier.tap(label = L("Details")) { open = !open }, horizontalArrangement = Arrangement.spacedBy(6.dp), verticalAlignment = Alignment.CenterVertically) {
                    T(L("Details"), style = Type.subheadline)
                    Sym(if (open) "chevron.down" else "chevron.right", 11.dp, color = colors.accent)
                }
                if (open) {
                    SelectionContainer {
                        T(details, Modifier.fillMaxWidth(), style = Type.caption.monospaced, color = colors.secondaryLabel)
                    }
                }
            }
        }
    }
}

/** A command or address in a grey box, to select. */
@Composable
fun MonoBox(text: String) {
    SelectionContainer {
        T(text, Modifier.fillMaxWidth().background(colors.tertiaryFill, Rounded(16.dp)).padding(14.dp), style = Type.footnote.monospaced)
    }
}

/** Copy and share, side by side. */
@Composable
fun CopyShareButtons(text: String, shareTitle: String = L("Share…"), copy: () -> Unit) {
    val context = LocalContext.current
    Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.spacedBy(10.dp)) {
        Row(
            Modifier.weight(1f).size(height = 50.dp, width = 0.dp).glass(Capsule).tap(id = "copy", onClick = copy),
            horizontalArrangement = Arrangement.spacedBy(6.dp, Alignment.CenterHorizontally), verticalAlignment = Alignment.CenterVertically,
        ) {
            Sym("doc.on.doc", 17.dp, color = colors.label)
            T(L("Copy"), style = Type.body.semibold)
        }
        Row(
            Modifier.weight(1f).size(height = 50.dp, width = 0.dp).background(colors.accent, Capsule).tap(id = "share") { shareText(context, text) },
            horizontalArrangement = Arrangement.spacedBy(6.dp, Alignment.CenterHorizontally), verticalAlignment = Alignment.CenterVertically,
        ) {
            Sym("square.and.arrow.up", 17.dp, color = Color.White)
            T(shareTitle, style = Type.body.semibold, color = Color.White)
        }
    }
}

/** An environment's name, as agents find its projects ("name/project"). */
@Composable
fun EnvironmentNameView(id: String) {
    val model = LocalModel.current
    val scope = rememberCoroutineScope()
    val m = model.machines.firstOrNull { it.machineId == id }
    var name by remember { mutableStateOf(m?.machineName ?: "") }
    val normalized = name.split(Regex("\\s+")).filter { it.isNotEmpty() }.joinToString(" ")
    val valid = normalized.isNotEmpty() && '/' !in normalized && normalized.toByteArray().size <= 64
    val canSave = valid && normalized != m?.machineName
    fun save() {
        val mm = model.machines.firstOrNull { it.machineId == id } ?: return
        if (!canSave) return
        scope.launch {
            model.rename(mm, normalized)
            model.pop()
        }
    }
    Page(L("Name"), trailing = { DoneButton(id = "save", enabled = canSave, onClick = ::save) }) {
        section("field", footer = L("Agents find projects as “name/project” and will see the new name. Names can’t contain /.")) {
            ListRow { Field(name, { name = it }, L("Name"), Modifier.weight(1f), id = "env-name-field", corrections = false, done = ::save) }
        }
        listEnd()
    }
}

/** An environment's projects, for every agent provider there: each opening its page; swiped, removed. */
@Composable
fun ProjectsView(id: String) {
    val model = LocalModel.current
    val scope = rememberCoroutineScope()
    val m = model.machines.firstOrNull { it.machineId == id }
    val projects = model.projects.filter { it.machineId == id }.sortedBy { it.projectId }
    var removing by remember { mutableStateOf<Local.Project?>(null) }
    Page(L("Projects")) {
        section("projects", footer = L("Every signed-in agent provider here can work in these projects; to limit an agent, change its scope in Access.")) {
            for (p in projects) {
                val remove = SwipeAction(L("Remove"), destructive = true) {
                    // A project still in a group is taken out of the group first (§3.6).
                    val g = groupsWith(model.projects, id, p.projectId).firstOrNull()
                    if (g != null) model.show(L("“%@” is in project group “%@”: take it out of the group first.", p.projectId, g.projectId)) else removing = p
                }
                SwipeRow(listOf(remove), Modifier.separatorInset(61.dp)) {
                    NavRow(
                        p.projectId, id = "project-${p.projectId}", subtitle = null,
                        leading = { if (p.isGroup) SettingsIcon("square.stack.3d.up.fill", Tiles.indigo) else SettingsIcon("folder.fill", Tiles.teal) },
                        valueContent = {
                            T(if (p.isGroup) L("%lld repositories", p.membersCount.toLong()) else workspaceText(p.workspace), style = Type.subheadline, color = colors.secondaryLabel)
                        },
                        titleContent = {
                            Column(verticalArrangement = Arrangement.spacedBy(2.dp)) {
                                T(p.projectId)
                                // A group: its root folder, else its members.
                                T(
                                    if (p.isGroup && p.path.isEmpty()) listText(p.membersList.map { it.projectId }) else p.path,
                                    style = Type.caption.monospaced, color = colors.secondaryLabel, maxLines = 1, overflow = TextOverflow.MiddleEllipsis,
                                )
                            }
                        },
                    ) { model.push(Route.Project(id, p.projectId)) }
                }
            }
            if (projects.isEmpty()) ListRow { T(L("No projects yet"), color = colors.secondaryLabel) }
        }
        section("add") {
            ButtonRow(L("Add Project…"), id = "add-project", enabled = m?.online == true) { model.sheet = SheetKind.AddProject(id) }
            if (m?.can(GroupAbility.Groups) == true) {
                ButtonRow(L("New Project Group…"), id = "add-group", enabled = m.online) { model.sheet = SheetKind.AddGroup(id) }
            }
        }
        listEnd()
    }
    removing?.let { p ->
        Alert(
            if (p.isGroup) L("Remove project group “%@”?", p.projectId) else L("Remove project “%@”?", p.projectId),
            if (p.isGroup) {
                L("Its repositories stay projects of this environment, and the sessions it already has are kept.")
            } else {
                L("The directory itself isn’t deleted; agents can no longer start sessions there.")
            },
            dismiss = { removing = null },
            buttons = listOf(
                AlertButton(L("Cancel"), AlertButton.Role.CANCEL),
                AlertButton(L("Remove"), AlertButton.Role.DESTRUCTIVE) { scope.launch { runCatching { model.removeProject(id, p.projectId) }.onFailure { model.report(it) } } },
            ),
        )
    }
}

/** A project: its folder, how agents work in it, and removing it. */
@Composable
fun ProjectView(machineID: String, projectID: String) {
    val model = LocalModel.current
    val scope = rememberCoroutineScope()
    var removing by remember { mutableStateOf(false) }
    val anchor = remember { ConfirmAnchor() }
    val p = model.projects.firstOrNull { it.machineId == machineID && it.projectId == projectID }
    val online = model.machines.firstOrNull { it.machineId == machineID }?.online == true
    if (p != null && p.isGroup) return ProjectGroupView(p)
    Page(projectID) {
        if (p == null) {
            item { Unavailable("folder", L("This project is gone"), modifier = Modifier.padding(top = 120.dp)) }
            return@Page
        }
        section("path") {
            LabeledRow(L("Path")) { T(p.path, style = Type.subheadline.monospaced, maxLines = 2, overflow = TextOverflow.MiddleEllipsis) }
        }
        section("how", header = L("How Agents Work")) {
            for ((w, title) in listOf(
                Identity.Workspace.WORKSPACE_WORKTREE to L("Separate Worktree: Each Session on Its Own Branch"),
                Identity.Workspace.WORKSPACE_IN_PLACE to L("In Place: Change This Folder Directly"),
            )) {
                val on = (p.workspace == Identity.Workspace.WORKSPACE_IN_PLACE) == (w == Identity.Workspace.WORKSPACE_IN_PLACE)
                io.hermesh.android.ui.CheckRow(title, on, id = if (w == Identity.Workspace.WORKSPACE_IN_PLACE) "workspace-in-place" else "workspace-worktree", enabled = online) {
                    if (!on) scope.launch { runCatching { model.saveProject(p, w) }.onFailure { model.report(it) } }
                }
            }
            // An in-place project of a plain folder can become a project group of the repositories in it (§4.7).
            val machine = model.machines.firstOrNull { it.machineId == machineID }
            if (p.workspace == Identity.Workspace.WORKSPACE_IN_PLACE && !p.repo && machine?.can(GroupAbility.InPlace) == true) {
                ButtonRow(L("Make It a Project Group…"), id = "project-make-group", enabled = online) {
                    model.sheet = SheetKind.AddGroup(machineID, p.path, keeping = p.projectId)
                }
            }
        }
        section("remove", footer = L("The directory itself isn’t deleted; agents can no longer start sessions there.")) {
            ButtonRow(L("Remove Project…"), id = "project-remove", destructive = true, modifier = Modifier.confirmAnchor(anchor)) { removing = true }
        }
        listEnd()
    }
    if (removing && p != null) {
        Alert(
            L("Remove project “%@”?", p.projectId), dismiss = { removing = false },
            buttons = listOf(
                AlertButton(L("Remove"), AlertButton.Role.DESTRUCTIVE) {
                    scope.launch {
                        runCatching { model.removeProject(machineID, p.projectId) }.onSuccess { model.pop() }.onFailure { model.report(it) }
                    }
                },
                AlertButton(L("Cancel"), AlertButton.Role.CANCEL),
            ),
            from = anchor,
        )
    }
}

/** An environment's Her: running her there with the device's key, opening her chat, and erasing her kept data when off. */
@Composable
fun EnvironmentHerView(id: String) {
    val model = LocalModel.current
    val scope = rememberCoroutineScope()
    val m = model.machines.firstOrNull { it.machineId == id }
    var pending by remember { mutableStateOf<Boolean?>(null) }
    var turningOff by remember { mutableStateOf(false) }
    var erasing by remember { mutableStateOf(false) }
    val name = m?.machineName ?: ""
    fun turnOn(mm: Local.Machine) {
        pending = true
        scope.launch {
            model.setHer(mm, true)
            pending = null
        }
    }
    fun turnOff(mm: Local.Machine, erase: Boolean) {
        pending = false
        scope.launch {
            if (model.setHer(mm, false, erase)) model.show(if (erase) L("Her is off on %@, and her data is erased", mm.machineName) else L("Her is off on %@", mm.machineName))
            pending = null
        }
    }
    Page(L("Her")) {
        if (m == null) return@Page
        val on = pending ?: m.her.enabled
        val beforeHer = m.hasStatus() && !m.status.hasHer()
        val unsupported = if (beforeHer) "" else if (m.hasStatus()) m.status.her.unsupported else m.her.unsupported
        val windows = unsupported == "windows"
        val cantTurnOn = beforeHer || windows || unsupported.isNotEmpty()
        val footer = when {
            beforeHer -> L("Hermesh on this computer is older. Update it there to run Her")
            windows -> L("Update Hermesh on this PC to run Her")
            unsupported.isNotEmpty() -> L("Can’t run Her: %@", unsupported)
            m.her.enabled -> L("Her’s assistants, conversations and settings are kept in this environment. Turning Her off asks whether to keep them for next time or erase them. Turning Her on or off requires Face ID.")
            else -> L("Her’s assistants, conversations and settings will be kept in this environment. Her can use all your computers: start coding agents in any project, read their sessions and answer them. This doesn’t expire. Turn Her off to end it. Turning Her on requires Face ID.")
        }
        section("toggle", footer = footer) {
            ToggleRow(
                L("Run Her in This Environment"), on, { next -> if (next) turnOn(m) else turningOff = true }, id = "env-her-toggle",
                enabled = pending == null && !(!on && cantTurnOn) && herReachable(m),
            )
        }
        if (m.her.enabled) {
            section("chat") {
                ButtonRow(L("Go to Her Chat"), id = "env-her-chat", symbol = "bubble.left.and.text.bubble.right") {
                    model.her.machine = m.machineId
                    model.open(Root.Her)
                }
            }
        }
        if (!on && !m.her.enabled && herData(m) && herReachable(m)) {
            section("erase", footer = L("Her is off. Her’s data is still on this machine; turned on again, she carries on.")) {
                ButtonRow(L("Erase Her’s Data…"), id = "machine-erase-her", destructive = true) { erasing = true }
            }
        }
        listEnd()
    }
    if (turningOff && m != null) {
        Alert(
            L("Turn off Her on “%@”?", name),
            L("Her stops there and can no longer use your computers. Kept, her data stays, and she carries on when you turn her on again. Erasing deletes her assistants, conversations, memory, routines, files, connectors and model logins on %@, and can’t be undone.", name),
            dismiss = { turningOff = false },
            buttons = listOf(
                AlertButton(L("Turn Off, Keep Her Data")) { turnOff(m, false) },
                AlertButton(L("Turn Off and Erase Her Data"), AlertButton.Role.DESTRUCTIVE) { turnOff(m, true) },
                AlertButton(L("Cancel"), AlertButton.Role.CANCEL),
            ),
        )
    }
    if (erasing && m != null) {
        Alert(
            L("Erase Her’s data on “%@”?", name),
            L("Her’s assistants, conversations, memory, routines, files, connectors and model logins on %@ are deleted. This can’t be undone.", name),
            dismiss = { erasing = false },
            buttons = listOf(
                AlertButton(L("Cancel"), AlertButton.Role.CANCEL),
                AlertButton(L("Erase"), AlertButton.Role.DESTRUCTIVE) { scope.launch { if (model.eraseHer(m)) model.show(L("Her’s data on %@ is erased", m.machineName)) } },
            ),
        )
    }
}

/** An environment's Remote Desktop: whether trusted devices may see and operate its screen, and connecting. */
@Composable
fun EnvironmentScreenView(id: String) {
    val model = LocalModel.current
    val scope = rememberCoroutineScope()
    val m = model.machines.firstOrNull { it.machineId == id }
    Page(L("Remote Desktop")) {
        if (m == null) return@Page
        val s = m.status.screen
        val enabled = !s.off
        if (s.viewer.isNotEmpty()) {
            section("viewer") {
                ListRow {
                    Sym("display", 17.dp, color = colors.accent)
                    T(L("%@ is controlling this screen", s.viewer))
                }
            }
        }
        section("allow", footer = L("Let your trusted devices see and operate this environment’s screen over an end-to-end encrypted connection.")) {
            ToggleRow(L("Allow Remote Desktop"), enabled, { next -> scope.launch { model.setScreenPolicy(m.machineId, next) } }, id = "env-screen-allow", enabled = m.online)
        }
        if (enabled) {
            val footer = when (s.error) {
                "screen_recording" -> L("Grant Screen Recording on “%@” to view and control its screen.", m.machineName)
                "consent" -> L("“%@” is waiting for desktop permission at its screen (or run “hermeshd screen allow”).", m.machineName)
                else -> null
            }
            section("open", footer = footer) {
                ButtonRow(L("Open Remote Desktop"), id = "env-screen-open", symbol = "display", enabled = m.online) { model.openRemoteDesktop(m) }
            }
        }
        listEnd()
    }
}

/** Whether a background storage cleanup is running on the machine. */
fun storageCleanupIsActive(st: StorageCleanupStatus?): Boolean = when (st?.phase) {
    StorageCleanupPhase.STORAGE_CLEANUP_PHASE_RELEASING_WORKTREES,
    StorageCleanupPhase.STORAGE_CLEANUP_PHASE_COMPACTING_DATA,
    StorageCleanupPhase.STORAGE_CLEANUP_PHASE_PURGING_DISK,
    -> true
    else -> false
}

/** Why a worktree stays, in a line. */
fun blockText(w: Workspace): String = when (w.block) {
    WorkspaceBlock.WORKSPACE_BLOCK_BUSY -> L("Task in progress")
    WorkspaceBlock.WORKSPACE_BLOCK_CHANGES -> if (w.blockPath.isEmpty()) L("Uncommitted changes") else L("Uncommitted changes · %@", w.blockPath)
    WorkspaceBlock.WORKSPACE_BLOCK_LOCAL_FILES -> if (w.blockPath.isEmpty()) L("Local files") else L("Local files · %@", w.blockPath)
    else -> L("Unverified directory")
}

/** What a worktree's state means, in full (its detail sheet). */
private fun detailBlockExplanation(w: Workspace): String = when (w.block) {
    WorkspaceBlock.WORKSPACE_BLOCK_UNSPECIFIED -> L("No uncommitted changes or local ignored files. Releasing frees disk space while keeping the conversation and Git branch intact.")
    WorkspaceBlock.WORKSPACE_BLOCK_BUSY -> L("This task is currently running. Wait for it to finish before releasing its worktree.")
    WorkspaceBlock.WORKSPACE_BLOCK_CHANGES ->
        if (w.blockPath.isEmpty()) L("Contains uncommitted changes. Open the session to commit them first, or force-release if they are no longer needed.")
        else L("Contains uncommitted changes (%@). Open the session to commit them first, or force-release if they are no longer needed.", w.blockPath)
    WorkspaceBlock.WORKSPACE_BLOCK_LOCAL_FILES ->
        if (w.blockPath.isEmpty()) L("Contains untracked local configuration files skipped by automatic cleanup.")
        else L("Contains local ignored files (%@) skipped by automatic cleanup.", w.blockPath)
    else -> L("Residual folder inside the managed worktrees directory without a valid Git worktree link. You can delete it permanently to reclaim space.")
}

private enum class StorageFilter { ALL, SAFE, REVIEW }

private val Workspace.idle get() = block == WorkspaceBlock.WORKSPACE_BLOCK_UNSPECIFIED
private val Workspace.review get() = block == WorkspaceBlock.WORKSPACE_BLOCK_CHANGES || block == WorkspaceBlock.WORKSPACE_BLOCK_LOCAL_FILES
private val Workspace.attention get() = review || block == WorkspaceBlock.WORKSPACE_BLOCK_UNVERIFIED
private val Workspace.busy get() = block == WorkspaceBlock.WORKSPACE_BLOCK_BUSY

private const val LOW_DISK = 5L * 1024 * 1024 * 1024

/**
 * An environment's storage, as iOS's StorageView: what Hermesh takes on the disk (worktrees, caches and the database),
 * cleanups the machine runs in the background with their progress, the auto-release switch, and the task worktrees to
 * filter, open, swipe or select and release.
 */
@Composable
fun StorageView(id: String) {
    val model = LocalModel.current
    val scope = rememberCoroutineScope()
    val m = model.machines.firstOrNull { it.machineId == id }
    var res by remember { mutableStateOf<ListWorkspacesResponse?>(null) }
    var failed by remember { mutableStateOf<Throwable?>(null) }
    var refreshing by remember { mutableStateOf(false) }
    var filter by remember { mutableStateOf(StorageFilter.ALL) }
    var projectFilter by remember { mutableStateOf("all") }
    var askingClean by remember { mutableStateOf(false) }
    var askingData by remember { mutableStateOf(false) }
    var askingBatch by remember { mutableStateOf(false) }
    var selecting by remember { mutableStateOf(false) }
    var selected by remember { mutableStateOf(emptySet<String>()) }
    var detailRow by remember { mutableStateOf<Workspace?>(null) }
    var forceRow by remember { mutableStateOf<Workspace?>(null) }
    val cleanFrom = remember { ConfirmAnchor() }
    val dataFrom = remember { ConfirmAnchor() }
    val shown = model.workspaceSnapshots[id] ?: res
    val cleanup = model.activeStorageCleanup(id)
    val cleaning = storageCleanupIsActive(cleanup)
    val needsUpdate = m != null && (machineAnswers(m, "ListWorkspaces") == false || (failed as? APIError)?.code == "unimplemented")

    suspend fun load(fresh: Boolean) {
        if (shown != null && fresh) refreshing = true
        try {
            res = model.workspaces(id, cached = !fresh)
            failed = null
        } catch (e: CancellationException) {
            throw e
        } catch (e: Throwable) {
            failed = e
        } finally {
            refreshing = false
        }
    }
    LaunchedEffect(Unit) {
        load(false)
        val snap = model.workspaceSnapshots[id] ?: res ?: return@LaunchedEffect
        val age = if (snap.hasScannedAt()) Duration.between(dateOf(snap.scannedAt) ?: Instant.EPOCH, Instant.now()).seconds else Long.MAX_VALUE
        if (age > 60 && !storageCleanupIsActive(model.activeStorageCleanup(id))) load(true)
    }
    // While a cleanup runs on the machine, its progress, read again every 550 ms; once more when it ends.
    val pollToken = if (cleaning) cleanup?.jobId ?: "active" else ""
    LaunchedEffect(pollToken) {
        if (pollToken.isEmpty()) return@LaunchedEffect
        while (storageCleanupIsActive(model.activeStorageCleanup(id))) {
            delay(550)
            load(false)
        }
        load(false)
    }
    val phase = cleanup?.phase
    LaunchedEffect(phase) {
        if (phase == StorageCleanupPhase.STORAGE_CLEANUP_PHASE_COMPLETED || phase == StorageCleanupPhase.STORAGE_CLEANUP_PHASE_CANCELED ||
            phase == StorageCleanupPhase.STORAGE_CLEANUP_PHASE_FAILED
        ) {
            load(false)
        }
    }

    val ws = shown?.workspacesList.orEmpty()
    val safeList = ws.filter { it.idle }
    val reviewList = ws.filter { it.review }
    val attentionList = ws.filter { it.attention }
    val idleAll = ws.filter { it.idle || it.review }
    val selectable = ws.filter { !it.busy }
    val picked = ws.filter { it.sessionId in selected && !it.busy }
    fun sum(l: List<Workspace>) = l.sumOf { it.sizeBytes }
    fun release(list: List<Workspace>, force: Boolean = false, compactData: Boolean = false, allowUnverified: Boolean = false, async: Boolean = false) =
        scope.launch { model.releaseWorkspaces(id, list, force, compactData, allowUnverified, async) }
    fun releasePicked() {
        val targets = picked
        if (targets.isEmpty()) return
        selected = emptySet()
        selecting = false
        release(
            targets, force = targets.any { it.attention }, allowUnverified = targets.any { it.block == WorkspaceBlock.WORKSPACE_BLOCK_UNVERIFIED },
            async = targets.size > 3,
        )
    }

    Box(Modifier.fillMaxSize()) {
        Page(
            L("Storage"),
            trailing = if (m != null && m.online && machineAnswers(m, "ListWorkspaces") != false) ({
                if (refreshing) {
                    Box(Modifier.size(44.dp), contentAlignment = Alignment.Center) { ActivityIndicator(size = 18.dp) }
                } else {
                    BarButton("arrow.clockwise", L("Measure Again"), "storage-refresh") { scope.launch { load(true) } }
                }
            }) else null,
            contentPadding = PaddingValues(bottom = if (selecting) 72.dp else 0.dp),
            onRefresh = { load(true) },
        ) {
            when {
                needsUpdate -> item { NeedsUpdateView(m!!.machineName) }
                shown != null -> {
                    val name = m?.machineName ?: ""
                    val projects = ws.map { it.projectId }.filter { it.isNotEmpty() }.distinct().sortedByDescending { p -> ws.filter { it.projectId == p }.sumOf { it.sizeBytes } }
                    val activeProject = if (projectFilter != "all" && projectFilter !in projects) "all" else projectFilter
                    val rows = ws.filter { w ->
                        (activeProject == "all" || w.projectId == activeProject) && when (filter) {
                            StorageFilter.ALL -> true
                            StorageFilter.SAFE -> w.idle
                            StorageFilter.REVIEW -> w.attention
                        }
                    }
                    val wtTotal = sum(ws)
                    val dataBytes = if (shown.hasData()) shown.data.totalBytes else 0L
                    val reclaimData = if (shown.hasData()) shown.data.reclaimableBytes else 0L
                    val canCompact = reclaimData >= 4L * 1024 * 1024

                    section("summary") { StorageSummary(shown, wtTotal, dataBytes) }

                    section(
                        "cleanup",
                        footerContent = when {
                            cleaning -> ({ T(L("Continues in the background on “%@” even if you leave this page.", name)) })
                            cleanup?.phase == StorageCleanupPhase.STORAGE_CLEANUP_PHASE_COMPLETED && cleanup.freedBytes > 0 ->
                                ({ T(L("Last background cleanup freed %@.", byteText(cleanup.freedBytes))) })
                            cleanup?.phase == StorageCleanupPhase.STORAGE_CLEANUP_PHASE_FAILED && cleanup.error.isNotEmpty() -> ({ T(cleanup.error, color = colors.orange) })
                            else -> null
                        },
                    ) {
                        if (cleanup != null && cleaning) CleanupProgress(cleanup) { scope.launch { model.cancelStorageCleanup(id) } }
                        val canClean = idleAll.isNotEmpty()
                        val cleanable = sum(safeList.ifEmpty { idleAll })
                        ListRow(Modifier.confirmAnchor(cleanFrom), onClick = { askingClean = true }, id = "storage-free", enabled = canClean && !cleaning) {
                            T(L("Clean Idle Worktrees"), Modifier.weight(1f), color = if (canClean && !cleaning) colors.accent else colors.secondaryLabel, maxLines = 1)
                            Row(horizontalArrangement = Arrangement.spacedBy(5.dp), verticalAlignment = Alignment.CenterVertically) {
                                T(if (canClean) byteText(cleanable) else L("Clean"), style = Type.subheadline.copy(fontFeatureSettings = "tnum"), color = colors.secondaryLabel)
                                if (canClean) Sym("chevron.right", 12.dp, color = colors.tertiaryLabel)
                            }
                        }
                        if (shown.hasData() && dataBytes > 0) {
                            val d = shown.data
                            ListRow(Modifier.confirmAnchor(dataFrom), onClick = { askingData = true }, id = "storage-compact", enabled = canCompact && !cleaning) {
                                Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(2.dp)) {
                                    T(L("Clean Cache & Logs"), maxLines = 1)
                                    T(
                                        L("DB %@ · Cache %@", byteText(d.databaseBytes), byteText(d.blobsBytes + d.backupsAndLogsBytes)),
                                        style = Type.caption.copy(fontFeatureSettings = "tnum"), color = colors.secondaryLabel, maxLines = 1,
                                    )
                                    if (d.separateDisk && d.diskFreeBytes > 0) {
                                        T(
                                            L("Data disk %@ available", byteText(d.diskFreeBytes)), style = Type.caption2,
                                            color = if (d.diskFreeBytes < LOW_DISK) colors.orange else colors.secondaryLabel, maxLines = 1,
                                        )
                                    }
                                }
                                Row(horizontalArrangement = Arrangement.spacedBy(5.dp), verticalAlignment = Alignment.CenterVertically) {
                                    if (canCompact) {
                                        T(byteText(reclaimData), style = Type.subheadline.medium.copy(fontFeatureSettings = "tnum"), color = if (cleaning) colors.secondaryLabel else colors.accent)
                                        Sym("chevron.right", 12.dp, color = colors.tertiaryLabel)
                                    } else {
                                        Sym("checkmark.circle.fill", 12.dp, color = colors.green)
                                        T(L("Optimized"), style = Type.subheadline, color = colors.secondaryLabel)
                                    }
                                }
                            }
                        }
                    }

                    section("auto", footer = L("Automatically clean up worktrees idle for 7 days with no local changes. Conversations and Git branches stay, and restore on the next message.")) {
                        ToggleRow(L("Release Idle Worktrees Automatically"), shown.autoRelease, { on -> scope.launch { model.setWorkspacePolicy(id, on); load(false) } }, id = "storage-auto")
                    }

                    section(
                        "worktrees",
                        header = if (ws.isNotEmpty()) L("Task Worktrees (%lld)", ws.size) else null,
                        footer = L("Tap any worktree for details or swipe left to release it."),
                        headerTrailing = if (ws.isNotEmpty()) ({
                            Row(horizontalArrangement = Arrangement.spacedBy(12.dp), verticalAlignment = Alignment.CenterVertically) {
                                if (projects.size > 1) {
                                    PullDownMenu({ listOf(MenuItem.Action(L("All Projects")) { projectFilter = "all" }) + projects.map { p -> MenuItem.Action(p) { projectFilter = p } } }) { open ->
                                        Row(
                                            Modifier.tap(id = "storage-project-filter", label = L("Filter by Project"), onClick = open),
                                            horizontalArrangement = Arrangement.spacedBy(4.dp), verticalAlignment = Alignment.CenterVertically,
                                        ) {
                                            T(if (activeProject == "all") L("All Projects") else activeProject, style = Type.caption.medium, color = colors.accent, maxLines = 1)
                                            Sym("chevron.up.chevron.down", 10.dp, color = colors.accent)
                                        }
                                    }
                                }
                                if (selectable.isNotEmpty() || selecting) {
                                    T(
                                        if (selecting) L("Done") else L("Select"),
                                        Modifier.tap(id = "storage-select") {
                                            selecting = !selecting
                                            selected = emptySet()
                                        },
                                        style = Type.caption.semibold, color = colors.accent,
                                    )
                                }
                            }
                        }) else null,
                    ) {
                        if (ws.isNotEmpty() && (attentionList.isNotEmpty() || filter != StorageFilter.ALL)) {
                            Box(Modifier.fillMaxWidth().padding(horizontal = 20.dp, vertical = 10.dp)) {
                                Segmented(listOf(StorageFilter.ALL to L("All"), StorageFilter.SAFE to L("Clean"), StorageFilter.REVIEW to L("Review")), filter) { filter = it }
                            }
                        }
                        for (w in rows) {
                            val actions = when {
                                selecting -> emptyList()
                                w.idle -> listOf(SwipeAction(L("Release"), destructive = true) { release(listOf(w)) })
                                w.attention -> listOf(
                                    SwipeAction(if (w.block == WorkspaceBlock.WORKSPACE_BLOCK_UNVERIFIED) L("Delete…") else L("Force Release…"), destructive = true) { forceRow = w },
                                )
                                else -> emptyList()
                            }
                            SwipeRow(actions, Modifier.testTag("worktree-${w.title}")) {
                                WorktreeRow(w, if (projects.size > 1) w.projectId else null, selecting, w.sessionId in selected) {
                                    if (selecting) {
                                        if (!w.busy) selected = if (w.sessionId in selected) selected - w.sessionId else selected + w.sessionId
                                    } else {
                                        detailRow = w
                                    }
                                }
                            }
                        }
                        if (rows.isEmpty()) {
                            ListRow { T(if (ws.isEmpty()) L("No task worktrees take up space here.") else L("No worktrees match this filter."), color = colors.secondaryLabel) }
                        }
                    }
                }
                failed != null -> item { T((failed as? APIError)?.message ?: failed?.message ?: "", Modifier.padding(20.dp), color = colors.secondaryLabel) }
                else -> item { PageLoader(L("Measuring…"), bare = true) }
            }
            listEnd()
        }
        if (selecting) {
            Row(
                Modifier.align(Alignment.BottomCenter).navigationBarsPadding().padding(start = 16.dp, end = 16.dp, bottom = 8.dp).fillMaxWidth()
                    .glass(Capsule).padding(horizontal = 16.dp, vertical = 10.dp),
                horizontalArrangement = Arrangement.spacedBy(12.dp), verticalAlignment = Alignment.CenterVertically,
            ) {
                if (picked.isEmpty()) {
                    T(L("Select worktrees to release"), Modifier.weight(1f), style = Type.subheadline, color = colors.secondaryLabel, maxLines = 1)
                } else {
                    T(L("%lld selected · %@", picked.size, byteText(sum(picked))), Modifier.weight(1f), style = Type.subheadline.medium.copy(fontFeatureSettings = "tnum"), maxLines = 1)
                }
                SmallButton(
                    L("Release Selected"), look = ButtonLook.PROMINENT, tint = colors.red, enabled = picked.isNotEmpty() && !cleaning, id = "storage-batch-release", small = true,
                ) { if (picked.any { !it.idle }) askingBatch = true else releasePicked() }
            }
        }
    }

    val detail = detailRow
    PresentedSheet(detail != null, { detailRow = null }, id = "worktree-detail", height = SheetHeight.MEDIUM, medium = 0.64f) {
        if (detail != null) {
            WorktreeDetail(
                detail, canOpenSession = model.sessions.any { it.sessionId == detail.sessionId }, close = { detailRow = null },
                openSession = {
                    detailRow = null
                    model.open(Root.Session(detail.sessionId))
                },
                release = {
                    detailRow = null
                    if (detail.idle) release(listOf(detail)) else forceRow = detail
                },
            )
        }
    }

    if (askingClean) {
        val message = when {
            safeList.isNotEmpty() && reviewList.isNotEmpty() -> L("Unmodified worktrees restore from their branches on the next message. Force-releasing all idle worktrees also removes %lld with local files or uncommitted changes that can’t be recovered.", reviewList.size)
            reviewList.isNotEmpty() -> L("Force-releases %lld worktrees (%@). Ignored local files or uncommitted changes inside them can’t be recovered; conversations and Git branches stay.", reviewList.size, byteText(sum(reviewList)))
            else -> L("Frees %@ in the background. Conversations and Git branches stay; restored on the next message.", byteText(sum(safeList)))
        }
        Alert(
            L("Clean Up Idle Worktrees"), message, dismiss = { askingClean = false },
            buttons = buildList {
                if (safeList.isNotEmpty()) add(AlertButton(L("Release Unmodified (%@)", byteText(sum(safeList)))) { release(safeList, async = true) })
                if (reviewList.isNotEmpty()) add(AlertButton(L("Force Release All Idle (%@)", byteText(sum(idleAll))), AlertButton.Role.DESTRUCTIVE) { release(idleAll, force = true, async = true) })
                add(AlertButton(L("Cancel"), AlertButton.Role.CANCEL))
            },
            from = cleanFrom,
        )
    }
    if (askingData) {
        val reclaim = shown?.takeIf { it.hasData() }?.data?.reclaimableBytes ?: 0L
        Alert(
            L("Clean Cache & Logs"),
            L("Frees %@ of rotated logs, orphan attachment caches, migration backups, and free SQLite pages. All conversations, images, and Git branches stay intact.", byteText(reclaim)),
            dismiss = { askingData = false },
            buttons = listOf(
                AlertButton(L("Clean in Background (%@)", byteText(reclaim)), id = "storage-compact-confirm") { release(emptyList(), compactData = true, async = true) },
                AlertButton(L("Cancel"), AlertButton.Role.CANCEL),
            ),
            from = dataFrom,
        )
    }
    forceRow?.let { w ->
        val unverified = w.block == WorkspaceBlock.WORKSPACE_BLOCK_UNVERIFIED
        val title = w.title.ifEmpty { w.sessionId }
        Alert(
            if (unverified) L("Delete unverified folder “%@”?", title) else L("Force release “%@”?", title),
            if (unverified) L("This folder inside the managed worktrees directory cannot be matched to a Git worktree and will be permanently deleted.")
            else L("Uncommitted changes or local ignored files inside this worktree can’t be recovered. Conversation and Git branch stay."),
            dismiss = { forceRow = null },
            buttons = listOf(
                AlertButton(L("Cancel"), AlertButton.Role.CANCEL),
                AlertButton(
                    if (unverified) L("Delete Directory (%@)", byteText(w.sizeBytes)) else L("Force Release (%@)", byteText(w.sizeBytes)), AlertButton.Role.DESTRUCTIVE,
                ) { release(listOf(w), force = true, allowUnverified = unverified) },
            ),
        )
    }
    if (askingBatch) {
        Alert(
            L("Release %lld selected worktrees?", picked.size),
            L("Selected worktrees include uncommitted changes, local files, or unverified folders that cannot be recovered. Conversations and Git branches stay."),
            dismiss = { askingBatch = false },
            buttons = listOf(
                AlertButton(L("Cancel"), AlertButton.Role.CANCEL),
                AlertButton(L("Release (%@)", byteText(sum(picked))), AlertButton.Role.DESTRUCTIVE) { releasePicked() },
            ),
        )
    }
}

/** What Hermesh takes on the disk: the total, what is left, and a bar of worktrees, caches and the rest of the disk. */
@Composable
private fun StorageSummary(res: ListWorkspacesResponse, wtTotal: Long, dataBytes: Long) {
    val p = colors
    val total = wtTotal + dataBytes
    val diskCap = maxOf(res.diskTotalBytes, total + res.diskFreeBytes, 1L).toDouble()
    val otherUsed = if (res.diskTotalBytes > total + res.diskFreeBytes) res.diskTotalBytes - total - res.diskFreeBytes else 0L
    ListRow(Modifier.padding(vertical = 4.dp).testTag("storage-summary")) {
        Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(10.dp)) {
            Row(verticalAlignment = Alignment.Bottom, horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                T(byteText(total), Modifier.weight(1f), style = Type.title2.bold.copy(fontFeatureSettings = "tnum"))
                if (res.diskFreeBytes > 0) {
                    T(
                        L("%@ available", byteText(res.diskFreeBytes)), style = Type.subheadline.copy(fontFeatureSettings = "tnum"),
                        color = if (res.diskFreeBytes < LOW_DISK) p.orange else p.secondaryLabel, maxLines = 1,
                    )
                }
            }
            val accent = p.accent
            val indigo = p.indigo
            val other = p.secondaryLabel.copy(alpha = p.secondaryLabel.alpha * 0.28f)
            androidx.compose.foundation.Canvas(Modifier.fillMaxWidth().height(10.dp).clip(Rounded(5.dp)).background(p.tertiaryFill)) {
                val w = size.width
                val gap = 1.5.dp.toPx()
                val min = 4.dp.toPx()
                val wtW = maxOf(if (wtTotal > 0) min else 0f, w * (wtTotal / diskCap).toFloat()).coerceAtMost(w)
                val dataW = maxOf(if (dataBytes > 0) min else 0f, w * (dataBytes / diskCap).toFloat()).coerceAtMost(maxOf(0f, w - wtW))
                val otherW = (w * (otherUsed / diskCap).toFloat()).coerceIn(0f, maxOf(0f, w - wtW - dataW))
                var x = 0f
                if (wtW > 0) {
                    drawRect(accent, Offset(x, 0f), Size(wtW, size.height))
                    x += wtW + gap
                }
                if (dataW > 0) {
                    drawRect(indigo, Offset(x, 0f), Size(dataW, size.height))
                    x += dataW + gap
                }
                if (otherW > 2.dp.toPx()) drawRect(other, Offset(x, 0f), Size(otherW, size.height))
            }
            Row(horizontalArrangement = Arrangement.spacedBy(14.dp)) {
                Legend(accent, L("Worktrees %@", byteText(wtTotal)))
                if (dataBytes > 0) Legend(indigo, L("Cache & DB %@", byteText(dataBytes)))
            }
        }
    }
}

@Composable
private fun Legend(color: Color, text: String) {
    Row(horizontalArrangement = Arrangement.spacedBy(5.dp), verticalAlignment = Alignment.CenterVertically) {
        Box(Modifier.size(7.5.dp).background(color, CircleShape))
        T(text, style = Type.caption.copy(fontFeatureSettings = "tnum"), color = colors.secondaryLabel, maxLines = 1)
    }
}

/** A cleanup the machine is running: its phase, how far it is, what it freed so far and what it is on; Stop while releasing. */
@Composable
private fun CleanupProgress(st: StorageCleanupStatus, stop: () -> Unit) {
    val p = colors
    ListRow(Modifier.padding(vertical = 4.dp).testTag("storage-progress")) {
        Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(8.dp)) {
            Row(horizontalArrangement = Arrangement.spacedBy(8.dp), verticalAlignment = Alignment.CenterVertically) {
                ActivityIndicator(size = 16.dp)
                T(cleanupPhaseTitle(st), Modifier.weight(1f), style = Type.subheadline.semibold, maxLines = 1)
                if (st.phase == StorageCleanupPhase.STORAGE_CLEANUP_PHASE_RELEASING_WORKTREES) SmallButton(L("Stop"), id = "storage-stop", small = true, onClick = stop)
            }
            val fraction = when {
                st.targetBytes > 0 -> (st.freedBytes.toDouble() / st.targetBytes).coerceIn(0.04, 1.0)
                st.totalWorktrees > 0 -> (st.completedWorktrees.toDouble() / st.totalWorktrees).coerceIn(0.04, 1.0)
                else -> null
            }
            if (fraction != null) {
                Box(Modifier.fillMaxWidth().height(4.dp).clip(Capsule).background(p.tertiaryFill)) {
                    Box(Modifier.fillMaxWidth(fraction.toFloat()).height(4.dp).background(p.accent, Capsule))
                }
            } else {
                ActivityIndicator(Modifier.align(Alignment.CenterHorizontally))
            }
            Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                T(L("Freed %@", byteText(st.freedBytes)), Modifier.weight(1f), style = Type.caption.copy(fontFeatureSettings = "tnum"), color = p.secondaryLabel)
                if (st.currentTitle.isNotEmpty()) T(st.currentTitle, style = Type.caption, color = p.secondaryLabel, maxLines = 1)
            }
        }
    }
}

private fun cleanupPhaseTitle(st: StorageCleanupStatus): String = when (st.phase) {
    StorageCleanupPhase.STORAGE_CLEANUP_PHASE_COMPACTING_DATA -> L("Cleaning cache, logs & database…")
    StorageCleanupPhase.STORAGE_CLEANUP_PHASE_PURGING_DISK -> L("Reclaiming disk space…")
    else -> if (st.totalWorktrees > 0) L("Releasing worktrees (%lld/%lld)…", st.completedWorktrees, st.totalWorktrees) else L("Releasing worktrees…")
}

/** A task's worktree: its title, project, how long idle or why it stays, and its size; a circle to pick it while selecting. */
@Composable
private fun WorktreeRow(w: Workspace, project: String?, selecting: Boolean, picked: Boolean, onClick: () -> Unit) {
    val model = LocalModel.current
    val p = colors
    ListRow(onClick = onClick) {
        if (selecting) {
            Sym(if (picked) "checkmark.circle.fill" else "circle", 22.dp, Modifier.alpha(if (w.busy) 0.3f else 1f), color = if (picked) p.accent else p.secondaryLabel)
        }
        Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(3.dp)) {
            T(w.title.ifEmpty { w.sessionId }, color = if (w.busy) p.secondaryLabel else p.label, maxLines = 1)
            Row(horizontalArrangement = Arrangement.spacedBy(6.dp), verticalAlignment = Alignment.CenterVertically) {
                if (project != null && w.projectId.isNotEmpty()) {
                    T(w.projectId, Modifier.background(p.quaternaryFill, Rounded(4.dp)).padding(horizontal = 5.dp, vertical = 1.dp), style = Type.caption2.monospaced, color = p.secondaryLabel, maxLines = 1)
                }
                when {
                    w.idle -> T(if (w.hasLastActive()) dateOf(w.lastActive)?.let { agoText(it, model.now) } ?: "" else "", style = Type.caption, color = p.secondaryLabel, maxLines = 1)
                    w.busy -> T(blockText(w), style = Type.caption, color = p.secondaryLabel, maxLines = 1)
                    else -> T(blockText(w), style = Type.caption, color = p.orange, maxLines = 1)
                }
            }
        }
        Row(horizontalArrangement = Arrangement.spacedBy(5.dp), verticalAlignment = Alignment.CenterVertically) {
            T(
                if (w.sizeError.isEmpty()) byteText(w.sizeBytes) else "—", Modifier.testTag("worktree-size-${w.sessionId}"),
                style = Type.subheadline.copy(fontFeatureSettings = "tnum"), color = p.secondaryLabel,
            )
            if (!selecting) Sym("chevron.right", 12.dp, color = p.tertiaryLabel)
        }
    }
}

/** A worktree in full (iOS's WorktreeDetailSheet): its project, branch, size, path and state; open its session, or release it. */
@Composable
private fun ColumnScope.WorktreeDetail(w: Workspace, canOpenSession: Boolean, close: () -> Unit, openSession: () -> Unit, release: () -> Unit) {
    val p = colors
    Box(Modifier.weight(1f)) {
        Page(w.title.ifEmpty { w.sessionId }, leading = { BarButton("xmark", L("Close"), "close", onClick = close) }) {
            section("facts") {
                if (w.projectId.isNotEmpty()) LabeledRow(L("Project"), w.projectId)
                if (w.branch.isNotEmpty()) {
                    LabeledRow(L("Branch")) { T(w.branch, style = Type.subheadline.monospaced, maxLines = 1, overflow = TextOverflow.MiddleEllipsis) }
                }
                LabeledRow(L("Size")) { T(if (w.sizeError.isEmpty()) byteText(w.sizeBytes) else "—", style = Type.body.copy(fontFeatureSettings = "tnum"), color = p.secondaryLabel) }
                if (w.path.isNotEmpty()) {
                    ListRow(Modifier.padding(vertical = 2.dp)) {
                        Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(4.dp)) {
                            T(L("Path"), style = Type.caption, color = p.secondaryLabel)
                            SelectionContainer { T(w.path, style = Type.caption.monospaced) }
                        }
                    }
                }
            }
            section("status", header = L("Status")) {
                ListRow {
                    T(detailBlockExplanation(w), Modifier.weight(1f), style = Type.subheadline, color = if (w.idle || w.busy) p.secondaryLabel else p.orange)
                }
            }
            listEnd()
        }
    }
    Column(Modifier.fillMaxWidth().glass(RectangleShape).padding(start = 16.dp, end = 16.dp, top = 10.dp, bottom = 12.dp).navigationBarsPadding(), verticalArrangement = Arrangement.spacedBy(10.dp)) {
        if (canOpenSession) {
            Row(
                Modifier.fillMaxWidth().height(50.dp).background(p.tertiaryFill, Capsule).press(id = "worktree-detail-open-session", label = L("Open Session"), onClick = openSession),
                horizontalArrangement = Arrangement.spacedBy(8.dp, Alignment.CenterHorizontally), verticalAlignment = Alignment.CenterVertically,
            ) {
                Sym("bubble.left.and.bubble.right", 17.dp, color = p.accent)
                T(L("Open Session"), style = Type.body.semibold, color = p.accent)
            }
        }
        if (!w.busy) {
            val title = when (w.block) {
                WorkspaceBlock.WORKSPACE_BLOCK_UNSPECIFIED -> L("Release Worktree (%@)", byteText(w.sizeBytes))
                WorkspaceBlock.WORKSPACE_BLOCK_UNVERIFIED -> L("Delete Unverified Directory (%@)", byteText(w.sizeBytes))
                else -> L("Force Release Worktree (%@)", byteText(w.sizeBytes))
            }
            Box(
                Modifier.fillMaxWidth().height(50.dp).background(p.red, Capsule).press(id = "worktree-detail-release", label = title, onClick = release),
                contentAlignment = Alignment.Center,
            ) { T(title, style = Type.body.semibold, color = Color.White, maxLines = 1) }
        }
    }
}

/** Kept for deep-link compatibility with Route.StorageProject. */
@Composable
fun StorageProjectView(machineID: String, projectID: String) {
    val model = LocalModel.current
    val scope = rememberCoroutineScope()
    var ws by remember { mutableStateOf(emptyList<Workspace>()) }
    suspend fun load() {
        ws = runCatching { model.workspaces(machineID, cached = true) }.getOrNull()?.workspacesList.orEmpty().filter { it.projectId == projectID }
    }
    LaunchedEffect(Unit) { load() }
    Page(projectID) {
        section("ws", footer = L("Swipe left on an idle worktree to release it.")) {
            for (w in ws) {
                val actions = when {
                    w.idle -> listOf(SwipeAction(L("Release"), destructive = true) { scope.launch { model.releaseWorkspaces(machineID, listOf(w)); load() } })
                    w.review -> listOf(SwipeAction(L("Force Release"), destructive = true) { scope.launch { model.releaseWorkspaces(machineID, listOf(w), force = true); load() } })
                    else -> emptyList()
                }
                SwipeRow(actions, Modifier.testTag("worktree-${w.title}")) {
                    ListRow {
                        Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(2.dp)) {
                            T(w.title.ifEmpty { w.sessionId }, color = if (w.idle) colors.label else colors.secondaryLabel, maxLines = 1)
                            if (w.idle) {
                                T(if (w.hasLastActive()) dateOf(w.lastActive)?.let { agoText(it, model.now) } ?: "" else "", style = Type.caption, color = colors.secondaryLabel)
                            } else {
                                T(blockText(w), style = Type.caption, color = colors.orange)
                            }
                        }
                        T(byteText(w.sizeBytes), style = Type.subheadline.copy(fontFeatureSettings = "tnum"), color = colors.secondaryLabel)
                    }
                }
            }
            if (ws.isEmpty()) ListRow { T(L("All released."), color = colors.secondaryLabel) }
        }
        listEnd()
    }
}

/** The machine lacks what this page needs: Hermesh there is older than this app. */
@Composable
fun NeedsUpdateView(machineName: String) {
    Unavailable(
        "arrow.down.circle", L("Hermesh Needs an Update"),
        L("Hermesh on %@ doesn’t have this yet. Update Hermesh there, and this page loads by itself.", machineName),
        Modifier.padding(top = 100.dp).testTag("needs-update"),
    )
}
