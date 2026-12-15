package io.hermesh.android.links

import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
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
import androidx.compose.ui.draw.alpha
import androidx.compose.ui.draw.drawWithContent
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.ColorMatrix
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.SpanStyle
import androidx.compose.ui.text.buildAnnotatedString
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.text.withStyle
import androidx.compose.ui.unit.dp
import hermesh.identity.v1.Identity
import hermesh.identity.v1.Identity.AgentSpeed
import hermesh.local.v1.Local
import hermesh.machine.v1.Machine.AgentProblem
import hermesh.machine.v1.Machine.AgentStatus
import hermesh.machine.v1.Machine.ProviderMaintenance
import hermesh.machine.v1.Machine.ProviderOperation
import hermesh.machine.v1.Machine.TestAgentResponse
import io.hermesh.android.LocalModel
import io.hermesh.android.Root
import io.hermesh.android.Route
import io.hermesh.android.her.HerSmallCat
import io.hermesh.android.onboarding.openURL
import io.hermesh.android.sheets.HostedSheet
import io.hermesh.android.sheets.codingAgentIDs
import io.hermesh.android.testAgent
import io.hermesh.android.ui.ActivityIndicator
import io.hermesh.android.ui.AgentLogo
import io.hermesh.android.ui.BarTextButton
import io.hermesh.android.ui.ButtonLook
import io.hermesh.android.ui.ButtonRow
import io.hermesh.android.ui.LabeledRow
import io.hermesh.android.ui.ListRow
import io.hermesh.android.ui.NavRow
import io.hermesh.android.ui.Page
import io.hermesh.android.ui.PickerRow
import io.hermesh.android.ui.Section
import io.hermesh.android.ui.SmallButton
import io.hermesh.android.ui.SwipeAction
import io.hermesh.android.ui.SwipeRow
import io.hermesh.android.ui.Switch
import io.hermesh.android.ui.Sym
import io.hermesh.android.ui.T
import io.hermesh.android.ui.ToggleRow
import io.hermesh.android.ui.Type
import io.hermesh.android.ui.Unavailable
import io.hermesh.android.ui.bold
import io.hermesh.android.ui.colors
import io.hermesh.android.ui.listEnd
import io.hermesh.android.ui.monospaced
import io.hermesh.android.ui.section
import io.hermesh.android.ui.separatorInset
import io.hermesh.android.ui.tap
import io.hermesh.kit.APIError
import io.hermesh.kit.Formats
import io.hermesh.kit.L
import io.hermesh.sessions.HerProviderInstallKind
import io.hermesh.sessions.HerProviderInstallPhase
import io.hermesh.sessions.agentTitle
import io.hermesh.sessions.canAskHerToInstall
import io.hermesh.sessions.hasProviderUpdate
import io.hermesh.sessions.modelTitle
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.launch
import java.time.Instant
import java.time.ZoneId
import java.time.format.DateTimeFormatter
import java.util.UUID

// A port of the Agent Providers page (Environments.swift), MachineAgentView.swift and ProviderMaintenanceView.swift:
// an environment's coding agents, each one's page, installing and updating their command-line tools.

/** What a provider maintenance request asks for. */
enum class MaintenanceAction(val raw: String, val title: String) {
    INSTALL("install", "Install"),
    UPDATE("update", "Update"),
    VERIFY("verify", "Check Again"),
    CANCEL("cancel", "Cancel"),
    ENABLE_AUTO("enable_auto", "Enable Automatic Updates"),
    DISABLE_AUTO("disable_auto", "Disable Automatic Updates"),
    ;

    companion object {
        fun of(raw: String) = entries.firstOrNull { it.raw == raw }
    }
}

fun providerOperationActive(phase: String): Boolean = phase in setOf("preflight", "waiting", "installing", "verifying")

fun providerPhaseTitle(phase: String): String = L(
    when (phase) {
        "preflight" -> "Checking Requirements"
        "waiting" -> "Waiting for Machine to Be Idle"
        "installing" -> "Running Installer"
        "verifying" -> "Verifying Command-Line Tool"
        "succeeded" -> "Completed"
        "failed" -> "Failed"
        "cancelled" -> "Cancelled"
        "interrupted" -> "Interrupted"
        else -> "Unknown"
    },
)

fun effortName(e: String): String = when (e) {
    "off" -> L("Off")
    "low" -> L("Low")
    "medium" -> L("Medium")
    "high" -> L("High")
    "xhigh" -> L("Extra High")
    "max" -> L("Max")
    "ultra" -> L("Ultra")
    else -> e
}

fun speedName(s: AgentSpeed): String = if (s == AgentSpeed.AGENT_SPEED_FAST) L("Fast") else L("Standard")

/** The operation to send, with the request id of the same one asked before, or a new one. */
private fun withRequestID(op: Identity.MaintainProvider.Builder, pending: Identity.MaintainProvider?, latestID: String?): Identity.MaintainProvider {
    var built = op.setRequestId(pending?.requestId ?: "").build()
    if (built != pending || built.requestId == latestID || built.requestId.isEmpty()) built = built.toBuilder().setRequestId(UUID.randomUUID().toString().uppercase()).build()
    return built
}

private val grayscale = androidx.compose.ui.graphics.ColorFilter.colorMatrix(ColorMatrix().apply { setToSaturation(0f) })

/** An agent's logo, grey and faded when off (.grayscale with .opacity). */
@Composable
private fun Logo(id: String, size: androidx.compose.ui.unit.Dp, dim: Boolean, faded: Float = 0.45f) {
    Box(Modifier.alpha(if (dim) faded else 1f).then(if (dim) Modifier.grayscaleLayer() else Modifier)) { AgentLogo(id, size) }
}

private fun Modifier.grayscaleLayer(): Modifier = this.drawWithContent {
    val paint = androidx.compose.ui.graphics.Paint().apply { colorFilter = grayscale }
    drawContext.canvas.saveLayer(androidx.compose.ui.geometry.Rect(0f, 0f, size.width, size.height), paint)
    drawContent()
    drawContext.canvas.restore()
}

/** A spinner and a word, as a row's value. */
@Composable
private fun Busy(text: String) {
    Row(horizontalArrangement = Arrangement.spacedBy(6.dp), verticalAlignment = Alignment.CenterVertically) {
        ActivityIndicator(size = 16.dp)
        T(text, style = Type.subheadline, color = colors.secondaryLabel)
    }
}

/** An environment's Agent Providers: those installed, those that can't run, those still checked, and those it lacks. */
@Composable
fun ProvidersView(id: String) {
    val model = LocalModel.current
    val scope = rememberCoroutineScope()
    val context = LocalContext.current
    var checking by remember { mutableStateOf(false) }
    var installTarget by remember { mutableStateOf<String?>(null) }
    var cancelling by remember { mutableStateOf(false) }
    var startingHerAgent by remember { mutableStateOf<String?>(null) }
    val m = model.machines.firstOrNull { it.machineId == id }?.let(model::providerMachine)
    val herReady = canAskHerToInstall(m)
    val agents = sortedAgents(m?.status?.agentsList ?: emptyList())
    fun capOf(name: String): ProviderMaintenance? = m?.status?.providerMaintenanceList?.firstOrNull { it.provider == name }
    fun latestOf(name: String): ProviderOperation? = m?.status?.providerOperationsList?.lastOrNull { it.request.provider == name }
    val orderedMissing = agents.missing.sortedBy { if (capOf(it)?.`package`?.isNotEmpty() == true) 0 else 1 }
    val activeHerAgents = codingAgentIDs.filter { model.linkedHerInstall(id, it)?.second?.isActive == true }.toSet()
    var prevHerActive by remember { mutableStateOf<Set<String>?>(null) }
    LaunchedEffect(activeHerAgents) {
        val finished = (prevHerActive ?: activeHerAgents) - activeHerAgents
        prevHerActive = activeHerAgents
        if (finished.isNotEmpty() && m?.online == true) model.recheck(id)
    }
    val online = m?.online == true
    fun startHer(mm: Local.Machine, a: String, kind: HerProviderInstallKind, packageSpec: String? = null, failure: String? = null) {
        startingHerAgent = a
        scope.launch {
            try {
                model.startHerProviderInstall(mm, a, kind, installPage[a], packageSpec, failure, providerLoginCommands[a])
            } finally {
                startingHerAgent = null
            }
        }
    }
    Box {
        Page(L("Agent Providers")) {
            section("installed", footer = L("Hermesh runs them on the command line as you do, never reading API keys or tokens.")) {
                for (a in agents.installed) {
                    val cap = capOf(a.name)
                    val latest = latestOf(a.name)
                    val active = providerOperationActive(latest?.phase ?: "")
                    val hasUpdate = !a.disabled && hasProviderUpdate(cap?.managedVersion, cap?.targetVersion)
                    val actions = if (online && m != null) listOf(
                        SwipeAction(if (a.disabled) L("Enable") else L("Disable"), tint = if (a.disabled) colors.green else Color(0xFF8E8E93)) {
                            scope.launch { model.setAgentEnabled(m, a.name, a.disabled) }
                        },
                    ) else emptyList()
                    SwipeRow(actions, Modifier.separatorInset(62.dp)) {
                        NavRow(
                            agentTitle(a.name), id = "agent-${a.name}",
                            leading = { Logo(a.name, 30.dp, a.disabled) },
                            titleContent = {
                                Column(verticalArrangement = Arrangement.spacedBy(2.dp)) {
                                    T(agentTitle(a.name), color = if (a.disabled) colors.secondaryLabel else colors.label)
                                    val badge = providerProxyBadge(a)
                                    val suffix = if (badge.isEmpty()) "" else " · $badge"
                                    val line = if (hasUpdate && cap != null) "${a.version} · ${L("Update %@ available", cap.targetVersion)}$suffix" else "${a.version}$suffix"
                                    T(line, style = Type.caption.monospaced, color = colors.secondaryLabel)
                                }
                            },
                            valueContent = {
                                when {
                                    a.disabled -> T(L("Disabled"), color = colors.secondaryLabel)
                                    active && online -> Busy(providerPhaseTitle(latest?.phase ?: ""))
                                    else -> T(if (a.loggedIn) L("Signed in") else L("Not signed in"), color = if (a.loggedIn) colors.secondaryLabel else colors.orange)
                                }
                            },
                        ) { model.push(Route.MachineAgent(id, a.name)) }
                    }
                }
                for (a in agents.troubled) {
                    val linked = model.linkedHerInstall(id, a.name)
                    NavRow(
                        agentTitle(a.name), Modifier.separatorInset(62.dp), id = "agent-${a.name}",
                        leading = { AgentLogo(a.name, 30.dp) },
                        valueContent = {
                            when (linked?.second) {
                                HerProviderInstallPhase.Attention -> T(L("Confirm in Chat"), color = colors.orange)
                                HerProviderInstallPhase.Running -> Busy(L("In Progress"))
                                else -> T(if (a.problem == AgentProblem.AGENT_PROBLEM_APP_WITHOUT_CLI) L("Needs CLI") else L("Cannot run"), color = colors.orange)
                            }
                        },
                    ) { model.push(Route.MachineAgent(id, a.name)) }
                }
                for (a in agents.checking) {
                    ListRow(Modifier.separatorInset(62.dp)) {
                        AgentLogo(a.name, 30.dp)
                        T(agentTitle(a.name), Modifier.weight(1f))
                        ActivityIndicator(size = 16.dp)
                    }
                }
                if (agents.installed.isEmpty() && agents.troubled.isEmpty() && agents.checking.isEmpty()) {
                    ListRow { T(L("No agent provider found here."), color = colors.secondaryLabel) }
                }
                ListRow(
                    id = "check-again", enabled = !checking && online,
                    onClick = {
                        checking = true
                        scope.launch {
                            model.recheck(id)
                            checking = false
                        }
                    },
                ) {
                    T(L("Check Again"), Modifier.weight(1f), color = if (!checking && online) colors.accent else colors.tertiaryLabel)
                    if (checking) ActivityIndicator(size = 16.dp)
                }
            }
            if (orderedMissing.isNotEmpty()) {
                val rootOnly = m != null && m.status.providerMaintenanceList.any { it.account == "root" } && m.status.providerMaintenanceList.all { it.`package`.isEmpty() }
                section(
                    "missing", header = L("Not Installed"),
                    footer = if (rootOnly) L("Hermesh runs as root in this environment, so remote tool installation is off. Install one in a terminal or reinstall Hermesh for a non-root user (--user), then Check Again.") else null,
                ) {
                    for (a in orderedMissing) {
                        val cap = capOf(a)
                        val canManage = cap?.`package`?.isNotEmpty() == true
                        val job = latestOf(a)
                        val active = providerOperationActive(job?.phase ?: "")
                        val failed = job?.phase == "failed" || job?.phase == "interrupted"
                        val url = installPage[a]
                        val linked = model.linkedHerInstall(id, a)
                        val starting = startingHerAgent == a
                        val herActive = starting || linked?.second?.isActive == true
                        val canAskHerExternal = !canManage && url != null && herReady
                        val bright = canManage || active || herActive || canAskHerExternal
                        fun viewChat() = linked?.let { model.open(Root.Session(it.first)) }
                        ListRow(Modifier.separatorInset(62.dp), id = "missing-$a") {
                            Logo(a, 30.dp, !bright, 0.5f)
                            Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(2.dp)) {
                                T(agentTitle(a))
                                when {
                                    active -> T(job?.detail?.ifEmpty { null } ?: L("Running installer"), style = Type.caption, color = colors.secondaryLabel)
                                    starting -> T(L("Starting Her conversation…"), style = Type.caption, color = colors.secondaryLabel)
                                    linked?.second == HerProviderInstallPhase.Attention -> T(L("Waiting for your confirmation in chat"), style = Type.caption, color = colors.orange)
                                    linked?.second == HerProviderInstallPhase.Running -> T(L("Her is handling the installation…"), style = Type.caption, color = colors.secondaryLabel)
                                    failed && !job?.detail.isNullOrEmpty() -> T(job!!.detail, style = Type.caption, color = colors.orange)
                                    linked?.second == HerProviderInstallPhase.Failed -> T(L("Her conversation ran into an issue"), style = Type.caption, color = colors.orange)
                                    linked?.second == HerProviderInstallPhase.Done -> T(L("Her conversation ended · CLI not detected yet"), style = Type.caption, color = colors.secondaryLabel)
                                    cap != null && canManage -> T("npm · ${cap.`package`}@${cap.targetVersion}", style = Type.caption.monospaced, color = colors.secondaryLabel)
                                    canAskHerExternal -> T(L("Her can install this from the official guide"), style = Type.caption, color = colors.secondaryLabel)
                                    else -> T(L("Not installed"), style = Type.subheadline, color = colors.secondaryLabel)
                                }
                            }
                            Row(horizontalArrangement = Arrangement.spacedBy(6.dp), verticalAlignment = Alignment.CenterVertically) {
                                when {
                                    active -> {
                                        if (online) ActivityIndicator(size = 16.dp)
                                        T(if (online) providerPhaseTitle(job?.phase ?: "") else L("Offline"), style = Type.subheadline, color = colors.secondaryLabel)
                                        if (online && job != null && job.phase in setOf("preflight", "waiting")) {
                                            SmallButton(L("Cancel"), enabled = !cancelling) {
                                                cancelling = true
                                                val op = Identity.MaintainProvider.newBuilder().setProvider(a).setAction("cancel").setRequestId(job.request.requestId).build()
                                                scope.launch {
                                                    try {
                                                        model.maintainProvider(id, op)
                                                    } finally {
                                                        cancelling = false
                                                    }
                                                }
                                            }
                                        }
                                    }
                                    starting -> Busy(L("In Progress"))
                                    linked?.second == HerProviderInstallPhase.Attention ->
                                        SmallButton(L("Confirm in Chat"), look = ButtonLook.PROMINENT, tint = colors.orange, symbol = "arrow.up.right", id = "her-confirm-$a") { viewChat() }
                                    linked?.second == HerProviderInstallPhase.Running -> {
                                        ActivityIndicator(size = 16.dp)
                                        SmallButton(L("View Chat"), id = "her-chat-$a") { viewChat() }
                                    }
                                    canManage -> {
                                        if (linked != null) SmallButton(L("View Chat")) { viewChat() }
                                        if (failed && herReady && m != null) {
                                            SmallButton(L("Ask Her to Fix"), enabled = startingHerAgent == null, id = "her-fix-$a") {
                                                startHer(m, a, HerProviderInstallKind.FixManaged, cap?.let { "${it.`package`}@${it.targetVersion}" }, job?.detail)
                                            }
                                        }
                                        SmallButton(if (failed) L("Retry") else L("Install…"), enabled = online, id = "install-$a") { installTarget = a }
                                    }
                                    canAskHerExternal && m != null -> {
                                        if (linked != null) {
                                            SmallButton(L("View Chat")) { viewChat() }
                                        } else if (url != null) {
                                            Box(Modifier.padding(horizontal = 4.dp).tap(label = L("How to Install")) { openURL(context, url) }) {
                                                Sym("arrow.up.right.square", 19.dp, color = colors.accent)
                                            }
                                        }
                                        SmallButton(L("Ask Her to Install"), enabled = startingHerAgent == null, id = "her-install-$a", leading = { HerSmallCat(14.dp) }) {
                                            startHer(m, a, HerProviderInstallKind.Install)
                                        }
                                    }
                                    url != null -> T(L("How to Install"), Modifier.tap { openURL(context, url) }, style = Type.subheadline, color = colors.accent)
                                }
                            }
                        }
                    }
                }
            }
            if (m != null && m.status.providerOperationsCount > 0) {
                section("history") {
                    NavRow(
                        L("Installation and Update Activity"), id = "provider-history",
                        leading = { Sym("clock.arrow.circlepath", 19.dp, color = colors.accent) },
                    ) { model.push(Route.ProviderHistory(id)) }
                }
            }
            // The network proxy, as the providers reach the network (it was the environment's own row).
            model.machines.firstOrNull { it.machineId == id }?.let { net ->
                section("network") {
                    NavRow(
                        L("Network Proxy"), id = "env-network", enabled = net.online,
                        value = when {
                            !net.online -> "—"
                            machineAnswers(net, "TestNetworkProxy") == false -> L("Needs Update")
                            else -> networkSummaryText(net)
                        },
                    ) { model.push(Route.Network(id)) }
                }
            }
            listEnd()
        }
        HostedSheet(installTarget != null, dismiss = { installTarget = null }) {
            installTarget?.let { ProviderInstallSheet(id, it) { installTarget = null } }
        }
    }
}

/** Installing a provider's command-line tool, confirmed first. */
@Composable
fun ProviderInstallSheet(machineID: String, provider: String, close: () -> Unit) {
    val model = LocalModel.current
    val scope = rememberCoroutineScope()
    var sending by remember { mutableStateOf(false) }
    var pending by remember { mutableStateOf<Identity.MaintainProvider?>(null) }
    val m = model.machines.firstOrNull { it.machineId == machineID }?.let(model::providerMachine)
    val cap = m?.status?.providerMaintenanceList?.firstOrNull { it.provider == provider }
    Page(agentTitle(provider), leading = { BarTextButton(L("Cancel"), id = "cancel", enabled = !sending, onClick = close) }) {
        if (m == null || cap == null) return@Page
        val latest = m.status.providerOperationsList.lastOrNull { it.request.provider == provider }
        item(key = "hero") {
            Column(
                Modifier.fillMaxWidth().padding(start = 36.dp, end = 36.dp, top = 20.dp),
                horizontalAlignment = Alignment.CenterHorizontally, verticalArrangement = Arrangement.spacedBy(8.dp),
            ) {
                AgentLogo(provider, 54.dp)
                T(L("Install %@ on “%@”?", agentTitle(provider), m.machineName), style = Type.headline, align = TextAlign.Center)
                T(L("Installed into the default command-line directory so you can also run it directly in Terminal."), style = Type.subheadline, color = colors.secondaryLabel, align = TextAlign.Center)
            }
        }
        section("facts", footer = L("Requires Face ID approval. After installation completes, sign in to %@ to start tasks.", agentTitle(provider))) {
            LabeledRow(L("Environment"), m.machineName)
            if (cap.account.isNotEmpty()) LabeledRow(L("Account"), cap.account)
            LabeledRow(L("Package"), "npm · ${cap.`package`}@${cap.targetVersion}")
        }
        section("install") {
            ListRow(
                id = "maintenance-install", enabled = m.online && !sending,
                onClick = {
                    val op = withRequestID(
                        Identity.MaintainProvider.newBuilder().setProvider(provider).setAction(MaintenanceAction.INSTALL.raw)
                            .setExpectedVersion(cap.managedVersion).setTargetVersion(cap.targetVersion),
                        pending, latest?.request?.requestId,
                    )
                    pending = op
                    sending = true
                    scope.launch {
                        try {
                            model.maintainProvider(machineID, op)
                            close()
                        } finally {
                            sending = false
                        }
                    }
                },
            ) {
                Box(Modifier.weight(1f), contentAlignment = Alignment.Center) {
                    if (sending) ActivityIndicator(size = 18.dp) else T(L("Install"), style = Type.body.bold, color = if (m.online) colors.accent else colors.tertiaryLabel)
                }
            }
        }
        listEnd()
    }
}

/** A provider's command-line tool: its version and updates when Hermesh installed it, and a test of one turn. */
@Composable
private fun ProviderMaintenanceSection(machine: Local.Machine, agent: String, info: AgentStatus, testing: Boolean, testResult: (@Composable () -> Unit)?, runTest: () -> Unit) {
    val model = LocalModel.current
    val scope = rememberCoroutineScope()
    var sending by remember { mutableStateOf(false) }
    var pending by remember { mutableStateOf<Identity.MaintainProvider?>(null) }
    val cap = machine.status.providerMaintenanceList.firstOrNull { it.provider == agent }
    val latest = machine.status.providerOperationsList.lastOrNull { it.request.provider == agent }
    val active = providerOperationActive(latest?.phase ?: "")
    val managed = cap?.managedVersion?.isNotEmpty() == true
    val hasUpdate = managed && hasProviderUpdate(cap?.managedVersion, cap?.targetVersion)
    val disabled = !machine.online || sending || active
    val title = agentTitle(agent)
    fun submit(action: MaintenanceAction, cap: ProviderMaintenance) {
        val b = Identity.MaintainProvider.newBuilder().setProvider(agent).setAction(action.raw).setExpectedVersion(cap.managedVersion).setTargetVersion(cap.targetVersion)
        val op = if (action == MaintenanceAction.CANCEL) {
            b.setRequestId((latest ?: return).request.requestId).build()
        } else {
            withRequestID(b, pending, latest?.request?.requestId).also { pending = it }
        }
        sending = true
        scope.launch {
            try {
                model.maintainProvider(machine.machineId, op)
            } finally {
                sending = false
            }
        }
    }
    Section(
        header = if (managed) L("Installation and Updates") else L("Command-Line Tool"),
        footer = if (managed) L("One short turn, in a folder of its own, confirms %@ works on %@. It keeps no session.", title, machine.machineName)
        else L("Updates are managed by the original installer. Testing runs one short turn on %@ without keeping a session.", machine.machineName),
    ) {
        if (managed && cap != null) {
            ListRow {
                Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(2.dp)) {
                    T(L("Installed Version"))
                    T("${info.version} · npm (${cap.`package`})", style = Type.caption.monospaced, color = colors.secondaryLabel)
                    if (hasUpdate) {
                        T(L("Update %@ available", cap.targetVersion), style = Type.caption, color = colors.accent)
                    } else if (latest?.phase == "failed" && latest.request.action != "update" && latest.detail.isNotEmpty()) {
                        T(latest.detail, style = Type.caption, color = colors.orange)
                    }
                }
                when {
                    active -> Row(horizontalArrangement = Arrangement.spacedBy(8.dp), verticalAlignment = Alignment.CenterVertically) {
                        if (machine.online) ActivityIndicator(size = 16.dp)
                        T(if (machine.online) providerPhaseTitle(latest?.phase ?: "") else L("Offline"), style = Type.subheadline, color = colors.secondaryLabel)
                        if (machine.online && latest != null && latest.phase in setOf("preflight", "waiting")) {
                            SmallButton(L("Cancel"), enabled = !sending, id = "maintenance-cancel") { submit(MaintenanceAction.CANCEL, cap) }
                        }
                    }
                    latest?.phase == "interrupted" -> SmallButton(L("Check Again"), enabled = !disabled, id = "maintenance-verify") { submit(MaintenanceAction.VERIFY, cap) }
                    hasUpdate -> SmallButton(
                        if (machine.status.runningSessions > 0) L("Update When Idle") else L("Update"), enabled = !disabled, id = "maintenance-update",
                    ) { submit(MaintenanceAction.UPDATE, cap) }
                    else -> T(L("Up to date"), color = colors.secondaryLabel)
                }
            }
            ListRow(id = "maintenance-auto", enabled = !disabled, onClick = { submit(if (cap.autoUpdate) MaintenanceAction.DISABLE_AUTO else MaintenanceAction.ENABLE_AUTO, cap) }) {
                Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(2.dp)) {
                    T(L("Update Automatically When Idle"), color = if (disabled) colors.tertiaryLabel else colors.label)
                    T(L("Upgrades when no tasks are running on %@", machine.machineName), style = Type.caption, color = colors.secondaryLabel)
                }
                Switch(cap.autoUpdate, !disabled)
            }
        } else {
            LabeledRow(L("Installation Source"), L("External"))
        }
        val canTest = !testing && machine.online && info.loggedIn && !active
        ListRow(id = "test-agent", enabled = canTest, onClick = runTest) {
            Sym("play.circle", 18.dp, color = if (canTest) colors.accent else colors.tertiaryLabel)
            T(L("Test"), Modifier.weight(1f), color = if (canTest) colors.accent else colors.tertiaryLabel)
            if (testing) ActivityIndicator(size = 16.dp)
        }
        testResult?.invoke()
    }
}

/** What providers' installs and updates on an environment did, the latest first. */
@Composable
fun ProviderHistoryView(machineID: String) {
    val model = LocalModel.current
    val m = model.machines.firstOrNull { it.machineId == machineID }?.let(model::providerMachine)
    val format = remember(Formats.locale) { DateTimeFormatter.ofPattern(android.text.format.DateFormat.getBestDateTimePattern(Formats.locale, "MMMdjmm"), Formats.locale).withZone(ZoneId.systemDefault()) }
    Page(L("Installation and Update Activity")) {
        if (m == null) return@Page
        if (!m.online) {
            section("offline") {
                ListRow {
                    Sym("wifi.slash", 17.dp, color = colors.accent)
                    T(L("Offline"))
                }
            }
        }
        section("jobs") {
            if (m.status.providerOperationsCount == 0) ListRow { T(L("No provider tasks yet."), color = colors.secondaryLabel) }
            for (job in m.status.providerOperationsList.sortedByDescending { it.updatedUnixMs }) {
                val r = job.request
                ListRow(Modifier.separatorInset(60.dp).semantics(mergeDescendants = true) {}, id = "history-${r.provider}-${r.action}-${job.phase}") {
                    AgentLogo(r.provider, 28.dp)
                    Column(Modifier.weight(1f).padding(vertical = 4.dp), verticalArrangement = Arrangement.spacedBy(3.dp)) {
                        T(agentTitle(r.provider), style = Type.subheadline.bold)
                        Row(horizontalArrangement = Arrangement.spacedBy(6.dp)) {
                            T(L(MaintenanceAction.of(r.action)?.title ?: "Unknown"), style = Type.subheadline, color = colors.secondaryLabel)
                            if (r.targetVersion.isNotEmpty()) T(r.targetVersion, style = Type.subheadline.monospaced, color = colors.secondaryLabel)
                            T("·", style = Type.subheadline, color = colors.secondaryLabel)
                            T(providerPhaseTitle(job.phase), style = Type.subheadline, color = colors.secondaryLabel)
                        }
                        T(format.format(Instant.ofEpochMilli(job.updatedUnixMs)), style = Type.caption, color = colors.secondaryLabel)
                        if (job.detail.isNotEmpty()) T(job.detail, style = Type.caption)
                    }
                }
            }
        }
        listEnd()
    }
}

/**
 * A provider on an environment, from Agent Providers: on or off, signing in when it isn't, its default model, its
 * network, installing and updating its command-line tool, and a test.
 */
@Composable
fun MachineAgentView(machineID: String, agent: String) {
    val model = LocalModel.current
    val scope = rememberCoroutineScope()
    val context = LocalContext.current
    var testing by remember { mutableStateOf(false) }
    var test by remember { mutableStateOf<Result<TestAgentResponse>?>(null) }
    var showInstall by remember { mutableStateOf(false) }
    var startingHer by remember { mutableStateOf(false) }
    val m = model.machines.firstOrNull { it.machineId == machineID }?.let(model::providerMachine)
    val a = m?.status?.agentsList?.firstOrNull {
        it.name == agent && (it.available || it.disabled || (it.problem != AgentProblem.AGENT_PROBLEM_UNSPECIFIED && it.problem != AgentProblem.AGENT_PROBLEM_NOT_FOUND))
    }
    val title = agentTitle(agent)
    Box {
        Page(title, onRefresh = { model.recheck(machineID) }) {
            if (m == null || a == null) {
                item { Unavailable("questionmark.circle", L("This coding agent isn’t on this machine"), modifier = Modifier.padding(top = 120.dp)) }
                return@Page
            }
            val editable = m.online
            val cap = m.status.providerMaintenanceList.firstOrNull { it.provider == agent }
            val latest = m.status.providerOperationsList.lastOrNull { it.request.provider == agent }
            val activeOp = providerOperationActive(latest?.phase ?: "")
            val herReady = canAskHerToInstall(m)
            val linked = model.linkedHerInstall(machineID, agent)
            fun openLinked() = linked?.let { model.open(Root.Session(it.first)) }
            item(key = "hero") {
                Column(
                    Modifier.fillMaxWidth().padding(top = 12.dp, bottom = 4.dp).semantics(mergeDescendants = true) {},
                    horizontalAlignment = Alignment.CenterHorizontally, verticalArrangement = Arrangement.spacedBy(8.dp),
                ) {
                    Logo(agent, 58.dp, a.disabled)
                    T(title, style = Type.title2.bold)
                    val secondary = colors.secondaryLabel
                    val orange = colors.orange
                    val line = buildAnnotatedString {
                        when {
                            a.disabled -> append("${m.machineName}${if (a.version.isEmpty()) "" else " · ${a.version}"} · ${L("Disabled")}")
                            a.available -> {
                                append("${m.machineName} · ${a.version} · ")
                                withStyle(SpanStyle(color = if (a.loggedIn) secondary else orange)) { append(if (a.loggedIn) L("Signed in") else L("Not signed in")) }
                            }
                            else -> {
                                append("${m.machineName} · ")
                                withStyle(SpanStyle(color = orange)) { append(if (a.problem == AgentProblem.AGENT_PROBLEM_APP_WITHOUT_CLI) L("Needs CLI") else L("Cannot run")) }
                            }
                        }
                    }
                    T(line, Modifier.then(if (a.available && !a.disabled) Modifier.testTag("installed-version-${a.version}") else Modifier), style = Type.subheadline, color = secondary)
                }
            }
            if (a.available || a.disabled) {
                section("enabled", footer = L("When off, %@ hides this provider from model pickers, mesh, MCP, and CLI, and refuses new tasks.", m.machineName)) {
                    ToggleRow(L("Use %@", title), !a.disabled, { next -> scope.launch { model.setAgentEnabled(m, agent, next) } }, id = "provider-enabled", enabled = editable)
                }
            }
            if (!a.disabled && !a.available) {
                val canInstallCli = cap?.`package`?.isNotEmpty() == true && cap.managedVersion.isEmpty() && a.problem == AgentProblem.AGENT_PROBLEM_APP_WITHOUT_CLI
                section("broken") {
                    if (a.problem == AgentProblem.AGENT_PROBLEM_APP_WITHOUT_CLI) {
                        ListRow { T(L("Found the desktop app, but its command-line tool isn’t installed yet."), style = Type.subheadline) }
                    } else if (a.detail.isNotEmpty()) {
                        ListRow { T(a.detail, style = Type.subheadline, color = colors.secondaryLabel) }
                    }
                    when {
                        canInstallCli -> ButtonRow(L("Install Command-Line Tool…"), id = "install-$agent", enabled = m.online && !activeOp) { showInstall = true }
                        linked?.second == HerProviderInstallPhase.Attention -> ListRow(id = "her-confirm-$agent", onClick = { openLinked() }) {
                            Sym("arrow.up.right", 17.dp, color = colors.orange)
                            T(L("Confirm in Chat"), Modifier.weight(1f), color = colors.orange)
                        }
                        linked?.second == HerProviderInstallPhase.Running -> ListRow(id = "her-chat-$agent", onClick = { openLinked() }) {
                            Sym("arrow.up.right", 17.dp, color = colors.accent)
                            T(L("View Chat"), Modifier.weight(1f), color = colors.accent)
                            ActivityIndicator(size = 16.dp)
                        }
                        else -> {
                            if (herReady) {
                                ListRow(
                                    id = "her-fix-$agent", enabled = !startingHer,
                                    onClick = {
                                        startingHer = true
                                        scope.launch {
                                            try {
                                                model.startHerProviderInstall(m, agent, HerProviderInstallKind.FixBroken, installPage[agent], null, a.detail.ifEmpty { null }, providerLoginCommands[agent])
                                            } finally {
                                                startingHer = false
                                            }
                                        }
                                    },
                                ) {
                                    HerSmallCat(16.dp)
                                    T(L("Ask Her to Fix"), Modifier.weight(1f), color = if (startingHer) colors.tertiaryLabel else colors.accent)
                                    if (startingHer) ActivityIndicator(size = 16.dp)
                                }
                            }
                            if (linked != null) ButtonRow(L("View Chat")) { openLinked() }
                            installPage[agent]?.let { url -> ButtonRow(L("How to Install")) { openURL(context, url) } }
                        }
                    }
                    ButtonRow(L("Check Again"), enabled = m.online) { scope.launch { model.recheck(machineID) } }
                }
            }
            if (!a.disabled && a.available && linked != null) {
                section("install-chat") { ButtonRow(L("Install Chat"), symbol = "arrow.up.right") { openLinked() } }
            }
            if (!a.disabled && a.available && !a.loggedIn) {
                section("sign-in") {
                    ListRow {
                        Sym("exclamationmark.triangle", 17.dp, color = colors.orange)
                        T(L("Sign in to %@ first so Hermesh can use it.", title), Modifier.weight(1f), color = colors.orange)
                    }
                    providerLoginCommands[agent]?.let { command ->
                        ListRow {
                            val text = L("On %@, run %@ in Terminal", m.machineName, command)
                            val at = text.indexOf(command)
                            T(
                                buildAnnotatedString {
                                    append(text)
                                    if (at >= 0) addStyle(SpanStyle(fontFamily = FontFamily.Monospace), at, at + command.length)
                                },
                                style = Type.subheadline, color = colors.secondaryLabel,
                            )
                        }
                        ListRow { T(L("On a server without a browser, it shows a link: open it on this iPhone."), style = Type.subheadline, color = colors.secondaryLabel) }
                    }
                }
            }
            if (!a.disabled && a.available) {
                if (a.modelsCount > 0) {
                    item(key = "defaults") { DefaultsSection(m, a, title, editable) }
                } else if (a.loggedIn && a.modelsState in setOf("known", "unsupported", "error")) {
                    section("models", header = L("Default Model")) {
                        when (a.modelsState) {
                            "known" -> {
                                ListRow {
                                    Sym("exclamationmark.triangle", 17.dp, color = colors.orange)
                                    T(L("No available models for this account"), Modifier.weight(1f), color = colors.orange)
                                }
                                ListRow { T(L("Check your plan or credits, or configure an available model in %@, then check again.", title), style = Type.subheadline, color = colors.secondaryLabel) }
                                ButtonRow(L("Check Again"), enabled = editable) { scope.launch { model.recheck(machineID) } }
                            }
                            "error" -> {
                                ListRow { T(L("Couldn’t read the models %@ offers; the next check tries again. Its sessions use its own settings.", title), style = Type.subheadline, color = colors.secondaryLabel) }
                                ButtonRow(L("Check Again"), enabled = editable) { scope.launch { model.recheck(machineID) } }
                            }
                            else -> ListRow { T(L("%@ offers no choice of model; its sessions use its own settings.", title), style = Type.subheadline, color = colors.secondaryLabel) }
                        }
                    }
                }
                item(key = "network") { ProviderNetworkSection(m, a) }
                item(key = "maintenance") {
                    ProviderMaintenanceSection(
                        m, agent, a, testing,
                        test?.let { r -> { TestResult(r) } },
                    ) {
                        testing = true
                        test = null
                        scope.launch {
                            try {
                                val api = model.api ?: return@launch
                                test = try {
                                    Result.success(api.testAgent(machineID, agent))
                                } catch (e: CancellationException) {
                                    throw e
                                } catch (e: Throwable) {
                                    Result.failure(e)
                                }
                            } finally {
                                testing = false
                            }
                        }
                    }
                }
            }
            listEnd()
        }
        HostedSheet(showInstall, dismiss = { showInstall = false }) { ProviderInstallSheet(machineID, agent) { showInstall = false } }
    }
}

/** How the last test went. */
@Composable
private fun TestResult(r: Result<TestAgentResponse>) {
    val t = r.getOrNull()
    val ok = t?.ok == true
    ListRow(id = "test-result") {
        Sym(if (ok) "checkmark.circle.fill" else "xmark.circle.fill", 17.dp, color = if (ok) colors.green else colors.red)
        T(
            when {
                t == null -> (r.exceptionOrNull() as? APIError)?.message ?: r.exceptionOrNull()?.message ?: ""
                t.ok -> L("Replied in %@ s: “%@”", Formats.fixed(t.millis / 1000.0, 1), t.reply)
                else -> t.reply.ifEmpty { L("It didn’t reply.") }
            },
            Modifier.weight(1f), style = Type.subheadline,
        )
    }
}

/** The model, reasoning effort and (Codex) speed sessions here start with: the agent's own unless set. */
@Composable
private fun DefaultsSection(m: Local.Machine, a: AgentStatus, title: String, editable: Boolean) {
    val model = LocalModel.current
    val scope = rememberCoroutineScope()
    val d = a.defaults
    val own = a.own
    fun same(v: String) = if (v.isEmpty()) L("Same as %@", title) else L("Same as %@ (%@)", title, v)
    fun effortsOf(id: String): List<String>? = a.modelsList.firstOrNull { it.id == id }?.effortsList
    val efforts = effortsOf(d.model.ifEmpty { own.model }) ?: a.modelsList.firstOrNull { it.effortsCount > 0 }?.effortsList ?: emptyList()
    fun save(next: Identity.AgentDefaults) {
        if (editable) scope.launch { model.setAgentDefaults(m, next) }
    }
    Section(header = L("Default Model"), footer = L("Sessions an agent starts here without naming a model use these. %@’s own settings stay as they are.", title)) {
        PickerRow(
            L("Model"),
            listOf("" to same(if (own.model.isEmpty()) "" else modelTitle(own.model, a.modelsList))) + a.modelsList.map { it.id to it.name.ifEmpty { it.id } },
            d.model, id = "default-model", enabled = editable,
        ) { v ->
            val next = d.toBuilder().setAgent(a.name).setModel(v)
            // An effort the newly picked model lacks goes back to the agent's own.
            val ok = effortsOf(v.ifEmpty { own.model })
            if (d.effort.isNotEmpty() && ok != null && d.effort !in ok) next.effort = ""
            save(next.build())
        }
        // An agent whose models take no reasoning effort has no picker for it.
        if (a.modelsList.any { it.effortsCount > 0 }) {
            PickerRow(
                L("Reasoning Effort"),
                listOf("" to same(if (own.effort.isEmpty()) "" else effortName(own.effort))) + efforts.map { it to effortName(it) },
                d.effort, id = "default-effort", enabled = editable,
            ) { v -> save(d.toBuilder().setAgent(a.name).setEffort(v).build()) }
        }
        if (a.name == "codex") {
            PickerRow(
                L("Speed"),
                listOf(
                    AgentSpeed.AGENT_SPEED_UNSPECIFIED to same(if (own.speed == AgentSpeed.AGENT_SPEED_UNSPECIFIED) "" else speedName(own.speed)),
                    AgentSpeed.AGENT_SPEED_STANDARD to L("Standard"),
                    AgentSpeed.AGENT_SPEED_FAST to L("Fast"),
                ),
                d.speed, id = "default-speed", enabled = editable,
            ) { v -> save(d.toBuilder().setAgent(a.name).setSpeed(v).build()) }
        }
    }
}
