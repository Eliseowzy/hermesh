package io.hermesh.android.links

import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.FlowRow
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import hermesh.identity.v1.Identity.NetworkProxyConfig
import hermesh.identity.v1.Identity.ProxyMode
import hermesh.local.v1.Local
import hermesh.machine.v1.Machine.AgentStatus
import io.hermesh.android.AppModel
import io.hermesh.android.LocalModel
import io.hermesh.android.sheets.HostedSheet
import io.hermesh.android.testNetworkProxy
import io.hermesh.android.ui.ActivityIndicator
import io.hermesh.android.ui.AgentLogo
import io.hermesh.android.ui.BarButton
import io.hermesh.android.ui.BarTextButton
import io.hermesh.android.ui.Capsule
import io.hermesh.android.ui.DoneButton
import io.hermesh.android.ui.Field
import io.hermesh.android.ui.FittedSheet
import io.hermesh.android.ui.GroupCard
import io.hermesh.android.ui.ListRow
import io.hermesh.android.ui.MenuItem
import io.hermesh.android.ui.Page
import io.hermesh.android.ui.PickerRow
import io.hermesh.android.ui.PullDownMenu
import io.hermesh.android.ui.Rounded
import io.hermesh.android.ui.Segmented
import io.hermesh.android.ui.SmallButton
import io.hermesh.android.ui.Styled
import io.hermesh.android.ui.SwipeAction
import io.hermesh.android.ui.SwipeRow
import io.hermesh.android.ui.Sym
import io.hermesh.android.ui.T
import io.hermesh.android.ui.ToggleRow
import io.hermesh.android.ui.Type
import io.hermesh.android.ui.Unavailable
import io.hermesh.android.ui.colors
import io.hermesh.android.ui.inlineMarkdown
import io.hermesh.android.ui.listEnd
import io.hermesh.android.ui.medium
import io.hermesh.android.ui.monospaced
import io.hermesh.android.ui.section
import io.hermesh.android.ui.semibold
import io.hermesh.android.ui.tap
import io.hermesh.kit.L
import io.hermesh.sessions.agentTitle
import kotlinx.coroutines.launch

// A port of NetworkSettingsView.swift: an environment's default connection, the providers that override it, and the
// proxy editor both share.

/** Where a proxy test stands. */
sealed class ProxyProbe {
    data object Idle : ProxyProbe()
    data object Running : ProxyProbe()
    data class Ok(val millis: Int) : ProxyProbe()
    data class Failed(val message: String) : ProxyProbe()
}

private const val DEFAULT_PROXY = "http://127.0.0.1:7890"
private const val PROVIDER_PROXY = "socks5://127.0.0.1:7895"

private fun config(mode: ProxyMode): NetworkProxyConfig = NetworkProxyConfig.newBuilder().setMode(mode).build()

/** Tests config from the machine, the result into set. */
private suspend fun probeProxy(model: AppModel, machineID: String, agent: String, config: NetworkProxyConfig, set: (ProxyProbe) -> Unit) {
    val api = model.api ?: return
    set(ProxyProbe.Running)
    set(
        runCatching { api.testNetworkProxy(machineID, agent, config) }
            .map { if (it.ok) ProxyProbe.Ok(it.millis) else ProxyProbe.Failed(L("Unreachable")) }
            .getOrElse { ProxyProbe.Failed(L("Unreachable")) },
    )
}

/** What a status's proxy settings are, to see when they change. */
private fun signature(st: hermesh.machine.v1.Machine.NetworkProxyStatus): String =
    "${st.mode.number}|${st.url}|${st.username}|${st.hasPassword}|${st.bypassListList.joinToString(",")}"

/**
 * The draft as the machine now has it, keeping what was typed and not sent back: authentication turned on without a
 * password yet, a password typed.
 */
private fun synced(next: ProxyDraft, draft: ProxyDraft, initial: Boolean): ProxyDraft {
    var n = next
    if (!initial && n.mode == draft.mode) {
        if (draft.auth && !n.auth) n = n.copy(auth = true, username = draft.username)
        if (draft.password.isNotEmpty() && !n.hasPassword) n = n.copy(password = draft.password)
    }
    return n
}

/** The bypass list's chips (the loopback hosts always there first) and a field to add more. */
@Composable
fun BypassChipsEditor(items: List<String>, draftText: String, setDraftText: (String) -> Unit, disabled: Boolean = false, onCommit: (List<String>) -> Unit) {
    val p = colors
    fun commit(text: String) {
        val trimmed = text.trim()
        setDraftText("")
        if (trimmed.isEmpty()) return
        val next = commitBypassEntries(items, trimmed)
        if (next != items) onCommit(next)
    }
    Column(Modifier.fillMaxWidth().padding(horizontal = 20.dp, vertical = 13.dp), verticalArrangement = Arrangement.spacedBy(8.dp)) {
        T(L("Bypass"), style = Type.subheadline)
        FlowRow(horizontalArrangement = Arrangement.spacedBy(6.dp), verticalArrangement = Arrangement.spacedBy(6.dp)) {
            T(
                "localhost · 127.0.0.1", Modifier.background(p.tertiaryFill, Rounded(6.dp)).padding(horizontal = 8.dp, vertical = 4.dp),
                style = Type.caption.monospaced, color = p.secondaryLabel,
            )
            for (item in items) {
                Row(
                    Modifier.background(p.accent.copy(alpha = 0.14f), Rounded(6.dp)).padding(horizontal = 8.dp, vertical = 4.dp),
                    horizontalArrangement = Arrangement.spacedBy(4.dp), verticalAlignment = Alignment.CenterVertically,
                ) {
                    T(item, style = Type.caption.monospaced, color = p.accent, maxLines = 1)
                    if (!disabled) {
                        Box(Modifier.tap(label = L("Remove")) { onCommit(items.filter { it != item }) }) {
                            Sym("xmark", 9.dp, color = p.accent)
                        }
                    }
                }
            }
        }
        Field(
            draftText,
            { v -> if (v.any { it == ',' || it == '，' || it == ';' || it == ' ' || it == '\n' }) commit(v) else setDraftText(v) },
            if (items.isEmpty()) L("Add host or CIDR…") else L("Add…"),
            Modifier.fillMaxWidth(), style = Type.footnote.monospaced, corrections = false, id = "proxy-bypass",
            done = { commit(draftText) },
        )
    }
}

/** Test, or how the last test went (tapped, tests again). */
@Composable
fun ProxyProbeBadge(state: ProxyProbe, disabled: Boolean = false, action: () -> Unit) {
    val p = colors
    when (state) {
        ProxyProbe.Running -> ActivityIndicator(size = 16.dp)
        is ProxyProbe.Ok -> Row(
            Modifier.background(p.green.copy(alpha = 0.14f), Capsule).tap(enabled = !disabled, onClick = action).padding(horizontal = 8.dp, vertical = 4.dp),
            horizontalArrangement = Arrangement.spacedBy(4.dp), verticalAlignment = Alignment.CenterVertically,
        ) {
            Box(Modifier.size(6.dp).background(p.green, CircleShape))
            T(L("%u ms", state.millis), style = Type.caption.copy(fontFeatureSettings = "tnum"), color = p.green)
        }
        is ProxyProbe.Failed -> T(
            state.message, Modifier.background(p.red.copy(alpha = 0.14f), Capsule).tap(enabled = !disabled, onClick = action).padding(horizontal = 8.dp, vertical = 4.dp),
            style = Type.caption, color = p.red, maxLines = 1,
        )
        ProxyProbe.Idle -> SmallButton(L("Test"), enabled = !disabled, id = "proxy-test", small = true, onClick = action)
    }
}

/** The proxy editor's rows: the server and its test, authentication, the user and password, the bypass list. */
@Composable
fun ProxyConfigRows(
    draft: ProxyDraft,
    setDraft: (ProxyDraft) -> Unit,
    bypassDraft: String,
    setBypassDraft: (String) -> Unit,
    urlError: Boolean,
    probe: ProxyProbe,
    disabled: Boolean,
    placeholder: String,
    onCommit: (() -> Unit)?,
    onProbe: () -> Unit,
) {
    val trailingMono = Type.subheadline.monospaced.copy(textAlign = TextAlign.End)
    ListRow {
        T(L("Server"))
        Spacer(Modifier.width(8.dp))
        Styled(color = if (urlError) colors.red else colors.label) {
            Field(
                draft.url, { setDraft(draft.copy(url = it)) }, placeholder, Modifier.weight(1f), style = trailingMono,
                keyboard = androidx.compose.ui.text.input.KeyboardType.Uri, corrections = false, id = "proxy-server-url", done = { onCommit?.invoke() },
            )
        }
        ProxyProbeBadge(probe, disabled, onProbe)
    }
    ToggleRow(L("Authentication"), draft.auth, { on ->
        if (on) {
            setDraft(draft.copy(auth = true))
        } else {
            setDraft(draft.copy(auth = false, username = "", password = "", hasPassword = false))
            onCommit?.invoke()
        }
    }, id = "proxy-auth", enabled = !disabled)
    if (draft.auth) {
        ListRow {
            T(L("Username"))
            Field(draft.username, { setDraft(draft.copy(username = it)) }, L("Username"), Modifier.weight(1f), style = trailingMono, corrections = false, id = "proxy-username", done = { onCommit?.invoke() })
        }
        ListRow {
            T(L("Password"))
            Field(
                draft.password, { setDraft(draft.copy(password = it)) }, if (draft.hasPassword) "••••••••" else L("Password"), Modifier.weight(1f),
                style = trailingMono, corrections = false, id = "proxy-password", secure = true, done = { onCommit?.invoke() },
            )
        }
    }
    BypassChipsEditor(draft.bypassList, bypassDraft, setBypassDraft, disabled) { next ->
        setDraft(draft.copy(bypassList = next))
        onCommit?.invoke()
    }
}

/**
 * A proxy form's state: the draft, the bypass entry being typed, whether the URL is wrong, and the last test. The
 * functions read the latest values, so a commit right after an edit sends what was typed.
 */
private class ProxyForm(initial: ProxyDraft) {
    var draft by mutableStateOf(initial)
    var bypass by mutableStateOf("")
    var urlError by mutableStateOf(false)
    var probe by mutableStateOf<ProxyProbe>(ProxyProbe.Idle)

    /** Adds the bypass entry being typed. */
    fun flush() {
        if (bypass.isNotBlank()) {
            draft = draft.copy(bypassList = commitBypassEntries(draft.bypassList, bypass))
            bypass = ""
        }
    }

    /** The config to send for the draft (in custom, when given), marking the URL wrong when it isn't one. */
    fun build(custom: Boolean = false, markEmpty: Boolean = true): NetworkProxyConfig? {
        flush()
        val d = if (custom) draft.copy(mode = ProxyMode.PROXY_MODE_CUSTOM) else draft
        val built = d.toConfig()
        if (built == null) {
            if (markEmpty || draft.url.isNotBlank()) urlError = true
            return null
        }
        urlError = false
        draft = if (custom) built.second.copy(mode = draft.mode) else built.second
        return built.first
    }

    @Composable
    fun Rows(disabled: Boolean, placeholder: String, onCommit: (() -> Unit)?, onProbe: () -> Unit) = ProxyConfigRows(
        draft, { draft = it }, bypass, { bypass = it }, urlError, probe, disabled, placeholder, onCommit, onProbe,
    )
}

/** An environment's Network page: its default connection and the providers that go their own way. */
@Composable
fun EnvironmentNetworkView(id: String) {
    val model = LocalModel.current
    val scope = rememberCoroutineScope()
    val m = model.machines.firstOrNull { it.machineId == id }
    val form = remember { ProxyForm(ProxyDraft(ProxyMode.PROXY_MODE_SYSTEM, DEFAULT_PROXY)) }
    var sheetAgent by remember { mutableStateOf<String?>(null) }
    var showHelp by remember { mutableStateOf(false) }
    var initial by remember { mutableStateOf(true) }
    val sig = m?.let { signature(it.status.networkProxy) }
    LaunchedEffect(sig) {
        val mm = m ?: return@LaunchedEffect
        val detected = mm.status.networkProxy.detectedSystemUrl.ifEmpty { DEFAULT_PROXY }
        val fallback = if (!initial && form.draft.url.isNotEmpty()) form.draft.url else detected
        val st = if (mm.status.hasNetworkProxy()) mm.status.networkProxy else null
        form.draft = synced(ProxyDraft.fromStatus(st, ProxyMode.PROXY_MODE_SYSTEM, fallback), form.draft, initial)
        form.urlError = false
        initial = false
    }
    fun save(mm: Local.Machine) {
        val cfg = form.build(markEmpty = false) ?: return
        scope.launch { model.setNetworkProxy(mm, "", cfg) }
    }
    fun probe(mm: Local.Machine) {
        val cfg = if (form.draft.mode == ProxyMode.PROXY_MODE_SYSTEM) config(ProxyMode.PROXY_MODE_SYSTEM) else form.build() ?: run {
            form.probe = ProxyProbe.Failed(L("Invalid"))
            return
        }
        scope.launch { probeProxy(model, mm.machineId, "", cfg) { form.probe = it } }
    }
    fun setException(mm: Local.Machine, agent: String, mode: ProxyMode) {
        scope.launch { model.setNetworkProxy(mm, agent, config(mode)) }
    }
    androidx.compose.foundation.layout.Box {
        Page(L("Network"), trailing = { BarButton("questionmark.circle", L("About Network"), id = "network-help") { showHelp = true } }) {
            if (m == null) {
                item { Unavailable("desktopcomputer", L("This environment is gone"), modifier = Modifier.padding(top = 120.dp)) }
                return@Page
            }
            if (machineAnswers(m, "TestNetworkProxy") == false) {
                item {
                    Unavailable(
                        "globe", L("Update Hermesh on %@", m.machineName), L("Update Hermesh on “%@” to configure its network proxy.", m.machineName),
                        modifier = Modifier.padding(top = 120.dp),
                    )
                }
                return@Page
            }
            val editable = m.online
            val overrides = machineProviderExceptions(m)
            val taken = overrides.map { it.name }.toSet()
            val sorted = sortedAgents(m.status.agentsList)
            val primary = (sorted.installed + sorted.troubled).map { it.name }.filter { it !in taken }
            val secondary = sorted.missing.filter { it !in taken }
            val draft = form.draft
            val n = overrides.size
            val footer = when (draft.mode) {
                ProxyMode.PROXY_MODE_SYSTEM -> if (n == 0) L("No extra intervention; everything follows this environment’s system and shell settings.") else L("Except for the %lld provider exceptions below, everything else follows system settings.", n)
                ProxyMode.PROXY_MODE_CUSTOM -> if (n == 0) L("All providers, CLI installs, and Git on this environment use this proxy.") else L("Except for the %lld provider exceptions below, all other providers, CLI installs, and Git use this proxy.", n)
                else -> if (n == 0) L("Ignores system proxy; all providers and Git on this environment connect directly.") else L("Except for the %lld provider exceptions below, everything else connects directly.", n)
            }
            section("default", header = L("Default Connection"), footer = footer) {
                ListRow {
                    Segmented(
                        listOf(ProxyMode.PROXY_MODE_SYSTEM to L("System"), ProxyMode.PROXY_MODE_CUSTOM to L("Proxy"), ProxyMode.PROXY_MODE_DIRECT to L("Direct")),
                        draft.mode, Modifier.weight(1f), id = "network-mode", enabled = editable,
                    ) { next ->
                        if (!editable || next == form.draft.mode) return@Segmented
                        form.probe = ProxyProbe.Idle
                        form.urlError = false
                        form.draft = form.draft.copy(mode = next)
                        if (next == ProxyMode.PROXY_MODE_CUSTOM) {
                            if (form.draft.url.isEmpty()) form.draft = form.draft.copy(url = m.status.networkProxy.detectedSystemUrl.ifEmpty { DEFAULT_PROXY })
                            save(m)
                        } else {
                            scope.launch { model.setNetworkProxy(m, "", config(next)) }
                        }
                    }
                }
                if (draft.mode == ProxyMode.PROXY_MODE_SYSTEM) {
                    ListRow {
                        T(L("Detected"))
                        val detected = m.status.networkProxy.detectedSystemUrl
                        T(
                            detected.ifEmpty { L("No proxy (Direct)") }, Modifier.weight(1f), align = TextAlign.End,
                            style = if (detected.isEmpty()) Type.subheadline else Type.subheadline.monospaced, color = colors.secondaryLabel, maxLines = 1,
                        )
                        ProxyProbeBadge(form.probe, !editable) { probe(m) }
                    }
                }
                if (draft.mode == ProxyMode.PROXY_MODE_CUSTOM) {
                    form.Rows(!editable, DEFAULT_PROXY, { save(m) }, { probe(m) })
                    if (editable) {
                        // A subheadline-sized button, as iOS's .font(.subheadline.weight(.medium)).
                        ListRow(id = "network-save", onClick = { save(m) }) { T(L("Save Proxy Settings"), Modifier.weight(1f), style = Type.subheadline.medium, color = colors.accent) }
                    }
                }
            }
            section(
                "exceptions", header = L("Provider Exceptions · Always overrides default"),
                headerTrailing = if (primary.isEmpty() && secondary.isEmpty()) null else ({
                    PullDownMenu({
                        val add = { ag: String ->
                            if (ag in domesticDirectProviders) setException(m, ag, ProxyMode.PROXY_MODE_DIRECT) else sheetAgent = ag
                        }
                        primary.map { ag -> MenuItem.Action(agentTitle(ag)) { add(ag) } } +
                            (if (primary.isNotEmpty() && secondary.isNotEmpty()) listOf(MenuItem.Divider) else emptyList()) +
                            secondary.map { ag -> MenuItem.Action(agentTitle(ag)) { add(ag) } }
                    }) { open ->
                        Row(
                            Modifier.tap(enabled = editable, id = "network-add-exception", onClick = open),
                            horizontalArrangement = Arrangement.spacedBy(4.dp), verticalAlignment = Alignment.CenterVertically,
                        ) {
                            val c = if (editable) colors.accent else colors.tertiaryLabel
                            Sym("plus", 11.dp, color = c)
                            T(L("Add"), style = Type.caption.semibold, color = c)
                        }
                    }
                }),
            ) {
                if (overrides.isEmpty()) {
                    ListRow { T(L("None — all providers use Default Connection"), color = colors.secondaryLabel) }
                }
                for (a in overrides) {
                    val actions = if (editable) listOf(SwipeAction(L("Follow Default"), destructive = true) { setException(m, a.name, ProxyMode.PROXY_MODE_UNSPECIFIED) }) else emptyList()
                    SwipeRow(actions) { ExceptionRow(a, editable, { sheetAgent = a.name }) { mode -> setException(m, a.name, mode) } }
                }
            }
            listEnd()
        }
        HostedSheet(sheetAgent != null, dismiss = { sheetAgent = null }) {
            sheetAgent?.let { ag -> ProviderProxySheet(id, ag) { sheetAgent = null } }
        }
        HostedSheet(showHelp, dismiss = { showHelp = false }) { NetworkHelpSheet { showHelp = false } }
    }
}

/** A provider's exception: its logo and name, its proxy (tapped, edited), and a menu to change or drop it. */
@Composable
private fun ExceptionRow(a: AgentStatus, editable: Boolean, edit: () -> Unit, set: (ProxyMode) -> Unit) {
    val np = a.networkProxy
    val custom = np.mode == ProxyMode.PROXY_MODE_CUSTOM
    val hasAuth = np.username.isNotEmpty() || np.hasPassword
    ListRow(id = "exception-${a.name}") {
        AgentLogo(a.name, 30.dp)
        Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(2.dp)) {
            T(agentTitle(a.name))
            if (custom) {
                Row(Modifier.tap(enabled = editable, onClick = edit), horizontalArrangement = Arrangement.spacedBy(4.dp), verticalAlignment = Alignment.CenterVertically) {
                    if (hasAuth) Sym("lock.fill", 10.dp, color = colors.secondaryLabel)
                    T(np.url, Modifier.weight(1f, fill = false), style = Type.caption.monospaced, color = colors.secondaryLabel, maxLines = 1, overflow = TextOverflow.Ellipsis)
                    if (np.bypassListCount > 0) T(L("· %lld bypass", np.bypassListCount), style = Type.caption2, color = colors.secondaryLabel)
                }
            }
        }
        PullDownMenu({
            listOf(
                MenuItem.Action(L("Custom Proxy…"), checked = custom, action = edit),
                MenuItem.Action(L("Always Direct"), checked = !custom) { set(ProxyMode.PROXY_MODE_DIRECT) },
                MenuItem.Divider,
                MenuItem.Action(L("Follow Default"), destructive = true) { set(ProxyMode.PROXY_MODE_UNSPECIFIED) },
            )
        }) { open ->
            Row(
                Modifier.background(colors.tertiaryFill, Rounded(7.dp)).tap(enabled = editable, id = "exception-mode-${a.name}", onClick = open)
                    .padding(horizontal = 10.dp, vertical = 5.dp),
                horizontalArrangement = Arrangement.spacedBy(4.dp), verticalAlignment = Alignment.CenterVertically,
            ) {
                T(if (custom) L("Proxy") else L("Always Direct"), style = Type.subheadline, color = if (editable) colors.label else colors.tertiaryLabel)
                Sym("chevron.up.chevron.down", 10.dp, color = if (editable) colors.label else colors.tertiaryLabel)
            }
        }
    }
}

/** A provider's own proxy, in a sheet: the editor, Cancel and Save. */
@Composable
fun ProviderProxySheet(machineID: String, agent: String, close: () -> Unit) {
    val model = LocalModel.current
    val scope = rememberCoroutineScope()
    val form = remember(agent) {
        val m = model.machines.firstOrNull { it.machineId == machineID }
        val a = m?.status?.agentsList?.firstOrNull { it.name == agent }
        val draft = when {
            a != null && a.hasNetworkProxy() && a.networkProxy.mode == ProxyMode.PROXY_MODE_CUSTOM ->
                ProxyDraft.fromStatus(a.networkProxy, ProxyMode.PROXY_MODE_CUSTOM, PROVIDER_PROXY)
            m != null -> ProxyDraft(ProxyMode.PROXY_MODE_CUSTOM, m.status.networkProxy.url.ifEmpty { m.status.networkProxy.detectedSystemUrl })
            else -> ProxyDraft(ProxyMode.PROXY_MODE_CUSTOM)
        }
        ProxyForm(draft)
    }
    var saving by remember { mutableStateOf(false) }
    fun probe() {
        val cfg = form.build() ?: run {
            form.probe = ProxyProbe.Failed(L("Invalid"))
            return
        }
        scope.launch { probeProxy(model, machineID, agent, cfg) { form.probe = it } }
    }
    fun save() {
        val m = model.machines.firstOrNull { it.machineId == machineID }
        val cfg = form.build()
        if (m == null || cfg == null) {
            form.urlError = true
            return
        }
        saving = true
        scope.launch {
            val ok = model.setNetworkProxy(m, agent, cfg)
            saving = false
            if (ok) close()
        }
    }
    Page(
        L("Custom Proxy"),
        leading = { BarTextButton(L("Cancel"), id = "cancel", enabled = !saving, onClick = close) },
        trailing = { DoneButton(id = "save", enabled = !saving, onClick = ::save) },
    ) {
        item(key = "proxy") {
            // A Form section whose header carries the provider's logo.
            Column(Modifier.fillMaxWidth().padding(start = 16.dp, end = 16.dp, top = 18.dp)) {
                Row(Modifier.padding(start = 20.dp, end = 20.dp, bottom = 7.dp), horizontalArrangement = Arrangement.spacedBy(8.dp), verticalAlignment = Alignment.CenterVertically) {
                    AgentLogo(agent, 22.dp)
                    T(L("%@ · %@", agentTitle(agent), L("Custom Proxy")), style = Type.headline, color = colors.secondaryLabel)
                }
                GroupCard { form.Rows(saving, PROVIDER_PROXY, null, ::probe) }
            }
        }
        listEnd()
    }
}

/** How the network settings fit together. */
@Composable
fun NetworkHelpSheet(close: () -> Unit) {
    FittedSheet()
    Column {
        io.hermesh.android.ui.SheetBar(L("About Network"), close = null, trailing = { DoneButton(onClick = close) })
        io.hermesh.android.ui.Section {
            Row(Modifier.fillMaxWidth().padding(vertical = 13.dp), horizontalArrangement = Arrangement.spacedBy(8.dp, Alignment.CenterHorizontally), verticalAlignment = Alignment.CenterVertically) {
                T(L("Exceptions"), Modifier.background(colors.tertiaryFill, Rounded(6.dp)).padding(horizontal = 8.dp, vertical = 4.dp), style = Type.footnote.semibold)
                T("＞", color = colors.secondaryLabel)
                T(L("Default"), Modifier.background(colors.tertiaryFill, Rounded(6.dp)).padding(horizontal = 8.dp, vertical = 4.dp), style = Type.footnote.semibold)
            }
            Column(Modifier.padding(horizontal = 20.dp, vertical = 13.dp), verticalArrangement = Arrangement.spacedBy(8.dp)) {
                for (line in listOf(
                    "**Priority** Provider exceptions always win, even when Default is System or Direct.",
                    "**SOCKS5** Automatically bridged locally to HTTP for Claude Code compatibility.",
                    "**Safe link** Never affects Hermesh’s own encrypted relay connection to this environment.",
                )) T(inlineMarkdown(L(line)), style = Type.footnote)
            }
        }
        Spacer(Modifier.padding(bottom = 24.dp))
    }
}

/** The Network section on a provider's page: follow the default, always direct, or its own proxy. */
@Composable
fun ProviderNetworkSection(machine: Local.Machine, info: AgentStatus) {
    if (machineAnswers(machine, "TestNetworkProxy") == false) return
    val model = LocalModel.current
    val scope = rememberCoroutineScope()
    val form = remember { ProxyForm(ProxyDraft(ProxyMode.PROXY_MODE_UNSPECIFIED)) }
    var initial by remember { mutableStateOf(true) }
    LaunchedEffect(signature(info.networkProxy)) {
        val st = if (info.hasNetworkProxy()) info.networkProxy else null
        form.draft = synced(ProxyDraft.fromStatus(st, ProxyMode.PROXY_MODE_UNSPECIFIED, form.draft.url), form.draft, initial)
        form.urlError = false
        initial = false
    }
    val editable = machine.online
    fun commit() {
        val cfg = form.build(custom = true, markEmpty = false) ?: return
        scope.launch { model.setNetworkProxy(machine, info.name, cfg) }
    }
    fun probe() {
        val cfg = form.build(custom = true) ?: run {
            form.probe = ProxyProbe.Failed(L("Invalid"))
            return
        }
        scope.launch { probeProxy(model, machine.machineId, info.name, cfg) { form.probe = it } }
    }
    io.hermesh.android.ui.Section(header = L("Network")) {
        PickerRow(
            L("Network"),
            listOf(
                ProxyMode.PROXY_MODE_UNSPECIFIED to L("Follow Default (%@)", defaultEnvironmentRouteLabel(machine)),
                ProxyMode.PROXY_MODE_DIRECT to L("Always Direct"),
                ProxyMode.PROXY_MODE_CUSTOM to L("Custom Proxy"),
            ),
            form.draft.mode, id = "provider-network", enabled = editable,
        ) { next ->
            if (!editable) return@PickerRow
            form.probe = ProxyProbe.Idle
            form.urlError = false
            form.draft = form.draft.copy(mode = next)
            if (next == ProxyMode.PROXY_MODE_CUSTOM) {
                if (form.draft.url.isNotBlank()) commit()
            } else {
                scope.launch { model.setNetworkProxy(machine, info.name, config(next)) }
            }
        }
        if (form.draft.mode == ProxyMode.PROXY_MODE_CUSTOM) {
            form.Rows(!editable, PROVIDER_PROXY, ::commit, ::probe)
            if (editable) {
                ListRow(id = "provider-network-save", onClick = ::commit) { T(L("Save Proxy Settings"), Modifier.weight(1f), style = Type.subheadline.medium, color = colors.accent) }
            }
        }
    }
}
