package io.hermesh.android.main

import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.horizontalScroll
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.lazy.rememberLazyListState
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.drawBehind
import androidx.compose.ui.geometry.CornerRadius
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.PathEffect
import androidx.compose.ui.graphics.drawscope.Stroke
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.semantics.selected
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.semantics.stateDescription
import androidx.compose.ui.unit.dp
import hermesh.local.v1.Local
import io.hermesh.android.AppModel
import io.hermesh.android.AppPrefs
import io.hermesh.android.LocalModel
import io.hermesh.android.Route
import io.hermesh.android.SessionDropHighlight
import io.hermesh.android.SheetKind
import io.hermesh.android.Sync
import io.hermesh.android.sheets.HostedSheet
import io.hermesh.android.ui.BadgeSize
import io.hermesh.android.ui.BarButton
import io.hermesh.android.ui.Capsule
import io.hermesh.android.ui.ContextMenu
import io.hermesh.android.ui.EnvironmentBadge
import io.hermesh.android.ui.MarkMotion
import io.hermesh.android.ui.MenuItem
import io.hermesh.android.ui.MovingMark
import io.hermesh.android.ui.Page
import io.hermesh.android.ui.Sym
import io.hermesh.android.ui.T
import io.hermesh.android.ui.Type
import io.hermesh.android.ui.colors
import io.hermesh.android.ui.glass
import io.hermesh.android.ui.medium
import io.hermesh.android.ui.shimmer
import io.hermesh.android.ui.tap
import io.hermesh.kit.L
import io.hermesh.kit.localizedStandardCompare
import io.hermesh.sessions.EnvironmentConnectionState
import io.hermesh.sessions.EnvironmentOrderItem
import io.hermesh.sessions.EnvironmentOrderStabilizer
import io.hermesh.sessions.EnvironmentSortTier
import io.hermesh.sessions.agoText
import io.hermesh.sessions.dateOf
import kotlinx.coroutines.delay
import java.time.Duration
import java.time.Instant

// A port of SessionsHubView.swift: the environments as a filter strip over every session, as the menu lists them,
// with the metadata line on by default.

private const val HUB_METADATA = "sessionsHubMetadata"

@Composable
fun SessionsHubView(isRoot: Boolean) {
    val model = LocalModel.current
    val metadata = AppPrefs.string(HUB_METADATA) != "false"
    val setMetadata: (Boolean) -> Unit = { AppPrefs.set(HUB_METADATA, if (it) "true" else "false") }
    var selected by remember { mutableStateOf<String?>(null) }
    var diagnosing by remember { mutableStateOf<Local.Machine?>(null) }
    var diagnosticsShown by remember { mutableStateOf(false) }
    val paused = !model.hubInView || model.drawerOpen
    val selectedMachine = selected?.let { id -> model.machines.firstOrNull { it.machineId == id } }
    val banner = connectionBanner(model)
    val diagnose: (Local.Machine?) -> Unit = { diagnosing = it; diagnosticsShown = true }

    LaunchedEffect(model.machines.map { it.machineId }) {
        if (selected != null && model.machines.none { it.machineId == selected }) selected = null
    }
    LaunchedEffect(Unit) { model.refreshGitStatus() }

    val list = rememberLazyListState()
    Box(Modifier.testTag("sessions-hub")) {
        SessionDragHost(list) { drag ->
            Page(
                L("Sessions"),
                drag,
                background = colors.background,
                state = list,
                leading = if (isRoot) ({ MenuButton() }) else null,
                principal = if (isRoot) RootPrincipal() else null,
                trailing = {
                    BarButton("magnifyingglass", L("Search"), "search") { model.sheet = SheetKind.Search }
                    ViewMenu(metadata, setMetadata, inBar = true)
                },
                onRefresh = {
                    if (!model.status.relayConnected) model.reconnectNow()
                    model.refreshGitStatus(force = true)
                },
            ) {
                if (banner != null && !isRoot) {
                    item(key = "banner") { Banner(banner, paused) { diagnose(selectedMachine) } }
                }
                if (model.machines.isNotEmpty()) {
                    item(key = "environments") { EnvironmentStrip(selected, paused, top = isRoot || banner == null, set = { selected = it }, diagnose = diagnose) }
                }
                selectedNotice(model, selectedMachine)?.let { (m, offline) ->
                    item(key = "notice/${m.machineId}") { MachineNotice(m, offline) { diagnose(m) } }
                }
                menuSessions(model, isHub = true, machineFilter = selected, metadataOverride = metadata)
            }
        }
        HostedSheet(diagnosticsShown, dismiss = { diagnosticsShown = false }) {
            ConnectionDiagnosticsSheet(diagnosing ?: selectedMachine, null, null) { diagnosticsShown = false }
        }
    }
}

private enum class BannerKind { NO_NETWORK, CANT_REACH, SYNCING }

private fun connectionBanner(model: AppModel): Pair<BannerKind, String>? {
    if (model.networkKind == "offline") return BannerKind.NO_NETWORK to L("No network connection")
    val sync = model.shownSync ?: return null
    if (sync is Sync.Offline) return BannerKind.CANT_REACH to "${sync.text} · ${L("Reconnecting")}"
    return BannerKind.SYNCING to sync.text
}

/** The line under the bar while what shows is not current: it opens the diagnostics. */
@Composable
private fun Banner(banner: Pair<BannerKind, String>, paused: Boolean, open: () -> Unit) {
    val (kind, text) = banner
    val tint = if (kind == BannerKind.SYNCING) colors.secondaryLabel else colors.orange
    Row(
        Modifier.padding(start = 24.dp, end = 16.dp, top = 4.dp, bottom = 8.dp)
            .tap(id = "sync-line", label = text, onClick = open).padding(vertical = 2.dp),
        horizontalArrangement = Arrangement.spacedBy(7.dp),
        verticalAlignment = Alignment.CenterVertically,
    ) {
        when (kind) {
            BannerKind.NO_NETWORK -> Sym("wifi.slash", 12.dp, color = colors.orange)
            BannerKind.CANT_REACH -> Sym("icloud.slash", 12.dp, color = colors.orange)
            BannerKind.SYNCING -> MovingMark(13.dp, MarkMotion.SEQ, mono = true)
        }
        T(text, Modifier.shimmer(kind == BannerKind.SYNCING, paused), style = Type.footnote, color = tint, maxLines = 1)
        Sym("chevron.right", 10.dp, color = colors.tertiaryLabel)
    }
}

/** How an environment's pill stands, in real time: never a stale green while the phone or the relay is down. */
private sealed class PillState {
    data class Online(val slow: Boolean, val running: Int) : PillState()
    data class Connecting(val reconnecting: Boolean) : PillState()
    data object Paused : PillState()
    data object Unreachable : PillState()
    data object Offline : PillState()

    val tier: EnvironmentSortTier
        get() = when (this) {
            is Online -> if (slow) EnvironmentSortTier.Slow else EnvironmentSortTier.Online
            is Connecting -> EnvironmentSortTier.Connecting
            Paused -> EnvironmentSortTier.Paused
            Unreachable -> EnvironmentSortTier.Unreachable
            Offline -> EnvironmentSortTier.Offline
        }

    val badge: EnvironmentConnectionState
        get() = when (this) {
            is Online -> if (slow) EnvironmentConnectionState.Slow else EnvironmentConnectionState.Online
            is Connecting -> EnvironmentConnectionState.Connecting
            Paused -> EnvironmentConnectionState.Paused
            Unreachable -> EnvironmentConnectionState.Unreachable
            Offline -> EnvironmentConnectionState.Offline
        }
}

private fun pillState(model: AppModel, m: Local.Machine): PillState {
    if (m.local) return PillState.Online(false, m.status.runningSessions)
    if (model.networkKind == "offline") return PillState.Offline
    if (!model.watched || !model.status.relayConnected) {
        val down = model.relayDownSince?.let { Duration.between(it, model.now).seconds > 10 } ?: false
        return PillState.Connecting(model.status.relayHealth.retryCount > 0 || down)
    }
    if (!m.online) return PillState.Offline
    if (m.unreachable.isNotEmpty() || (m.hasTunnel() && m.tunnel.phase == "unreachable")) return PillState.Unreachable
    if (m.syncing || (m.hasTunnel() && (m.tunnel.phase == "dialing" || m.tunnel.phase == "retrying"))) {
        return PillState.Connecting(m.hasTunnel() && m.tunnel.phase == "retrying")
    }
    if (m.status.paused) return PillState.Paused
    return PillState.Online(m.hasTunnel() && m.tunnel.phase == "ready" && m.tunnel.rttMs >= 250, m.status.runningSessions)
}

private fun globalDown(model: AppModel) = model.networkKind == "offline" || !model.watched || !model.status.relayConnected

private fun orderItem(model: AppModel, m: Local.Machine): EnvironmentOrderItem {
    val rtt = if (!m.local && m.hasTunnel() && m.tunnel.phase == "ready") m.tunnel.rttMs.toLong() else null
    return EnvironmentOrderItem(m.machineId, m.machineName, pillState(model, m).tier, rtt)
}

private fun byTierThenName(model: AppModel) = Comparator<Local.Machine> { a, b ->
    val ta = pillState(model, a).tier
    val tb = pillState(model, b).tier
    if (ta != tb) return@Comparator ta.compareTo(tb)
    val c = localizedStandardCompare(a.machineName, b.machineName)
    if (c != 0) c else a.machineId.compareTo(b.machineId)
}

/** The environments over the list: All, then each by how it stands (held steady by EnvironmentOrderStabilizer). */
@Composable
private fun EnvironmentStrip(selected: String?, paused: Boolean, top: Boolean, set: (String?) -> Unit, diagnose: (Local.Machine) -> Unit) {
    val model = LocalModel.current
    val scroll = rememberScrollState()
    val stabilizer = remember { EnvironmentOrderStabilizer() }
    var ordered by remember { mutableStateOf(emptyList<String>()) }
    val items = model.machines.map { orderItem(model, it) }
    val down = globalDown(model)
    val scrolling = scroll.isScrollInProgress
    val trigger = Triple(down, scrolling, items.map { listOf(it.id, it.name, it.tier, EnvironmentOrderStabilizer.rttZone(it.rttMs)) })
    LaunchedEffect(trigger) {
        var deadline: Instant?
        do {
            val res = stabilizer.update(model.machines.map { orderItem(model, it) }, Instant.now(), globalDown(model), scroll.isScrollInProgress)
            ordered = res.orderedIds
            deadline = res.nextDeadline
            deadline?.let { delay(maxOf(50L, Duration.between(Instant.now(), it).toMillis())) }
        } while (deadline != null)
    }
    val sorted = if (ordered.isEmpty()) {
        model.machines.sortedWith(byTierThenName(model))
    } else {
        val byId = model.machines.associateBy { it.machineId }
        val known = ordered.mapNotNull { byId[it] }
        known + model.machines.filter { it.machineId !in ordered }.sortedWith(byTierThenName(model))
    }
    val dark = colors.dark
    // Under the banner, its own bottom padding is the gap (iOS: 8 only when pushed without the banner).
    Column(Modifier.fillMaxWidth().padding(top = if (top) 8.dp else 0.dp, bottom = 6.dp), verticalArrangement = Arrangement.spacedBy(8.dp)) {
        Row(Modifier.fillMaxWidth().padding(start = 26.dp, end = 14.dp), verticalAlignment = Alignment.CenterVertically) {
            T(
                L("Environments"), Modifier.weight(1f),
                style = Type.caption.medium.copy(letterSpacing = androidx.compose.ui.unit.TextUnit(0.2f, androidx.compose.ui.unit.TextUnitType.Sp)),
                color = colors.label.copy(alpha = if (dark) 0.40f else 0.44f),
            )
            Box(
                Modifier.size(32.dp, 28.dp).tap(id = "hub-add-machine", label = L("Add Environment…")) { model.sheet = SheetKind.AddMachine },
                contentAlignment = Alignment.Center,
            ) {
                Sym("plus", 12.dp, color = colors.label.copy(alpha = if (dark) 0.44f else 0.46f))
            }
        }
        Row(
            Modifier.fillMaxWidth().horizontalScroll(scroll).padding(horizontal = 24.dp, vertical = 2.dp),
            horizontalArrangement = Arrangement.spacedBy(8.dp),
        ) {
            AllPill(selected == null) { set(null) }
            for (m in sorted) {
                MachinePill(m, selected == m.machineId, paused, onClick = { set(if (selected == m.machineId) null else m.machineId) }, diagnose = { diagnose(m) })
            }
        }
    }
}

@Composable
private fun AllPill(on: Boolean, onClick: () -> Unit) {
    Box(
        Modifier.height(36.dp)
            .background(if (on) colors.secondaryFill else Color.Transparent, Capsule)
            .border(1.dp, if (on) colors.accent.copy(alpha = 0.55f) else colors.separator, Capsule)
            .semantics { selected = on }
            .tap(id = "hub-env-all", onClick = onClick).padding(horizontal = 14.dp),
        contentAlignment = Alignment.Center,
    ) {
        T(L("All"), style = Type.subheadline.medium, color = colors.label)
    }
}

@Composable
private fun MachinePill(m: Local.Machine, on: Boolean, paused: Boolean, onClick: () -> Unit, diagnose: () -> Unit) {
    val model = LocalModel.current
    val st = pillState(model, m)
    val offline = st is PillState.Offline
    val muted = !st.badge.isLit && !on
    val drop = (model.sessionDropHighlight as? SessionDropHighlight.MachinePill)?.takeIf { it.machineID == m.machineId }
    val dropColor = drop?.let { if (it.allowed) colors.accent else colors.orange }
    val fill = when {
        dropColor != null -> dropColor.copy(alpha = 0.14f)
        on -> colors.secondaryFill
        offline -> colors.tertiaryFill.copy(alpha = colors.tertiaryFill.alpha * 0.35f)
        else -> Color.Transparent
    }
    val stroke = dropColor ?: if (on) colors.accent.copy(alpha = 0.55f) else colors.separator
    val target = remember { DropTarget.MachinePill(m) }
    target.machine = m
    val spoken = when (st) {
        is PillState.Online -> L("Online")
        is PillState.Connecting -> if (st.reconnecting) L("Reconnecting") else L("Connecting…")
        PillState.Paused -> L("Paused")
        PillState.Unreachable -> L("Unreachable")
        PillState.Offline -> L("Offline")
    }
    ContextMenu(
        {
            listOf(
                MenuItem.Action(L("Connection Diagnostics"), "waveform.path.ecg", action = diagnose),
                MenuItem.Action(L("Environment"), "desktopcomputer") { model.path = model.path + Route.Machine(m.machineId) },
            )
        },
        Modifier.sessionDropTarget(target),
        onTap = onClick,
    ) {
        Row(
            Modifier.height(36.dp).background(fill, Capsule)
                .drawBehind {
                    val w = (if (dropColor != null) 1.5f else 1f) * density
                    val r = size.height / 2
                    drawRoundRect(
                        stroke, topLeft = androidx.compose.ui.geometry.Offset(w / 2, w / 2),
                        size = androidx.compose.ui.geometry.Size(size.width - w, size.height - w), cornerRadius = CornerRadius(r - w / 2),
                        style = Stroke(w, pathEffect = if (offline && dropColor == null) PathEffect.dashPathEffect(floatArrayOf(3.5f * density, 3.5f * density)) else null),
                    )
                }
                .semantics(mergeDescendants = true) {
                    selected = on
                    stateDescription = spoken
                }
                .testTag("hub-env-${m.machineName}")
                .padding(horizontal = 14.dp),
            horizontalArrangement = Arrangement.spacedBy(7.dp),
            verticalAlignment = Alignment.CenterVertically,
        ) {
            EnvironmentBadge(m, BadgeSize.SM, tiled = false, state = st.badge, paused = paused)
            T(m.machineName, style = Type.subheadline.medium, color = if (muted) colors.secondaryLabel else colors.label, maxLines = 1)
            if (st is PillState.Online && st.running > 0) {
                T("· ${st.running}", style = Type.caption.copy(fontFeatureSettings = "tnum"), color = colors.secondaryLabel)
            }
        }
    }
}

/** The chosen environment, when it is offline or not answering while all else is fine: true when offline. */
private fun selectedNotice(model: AppModel, m: Local.Machine?): Pair<Local.Machine, Boolean>? {
    if (m == null || m.local || model.networkKind == "offline" || !model.watched || !model.status.relayConnected) return null
    if (!m.online) return m to true
    if (m.unreachable.isNotEmpty() || (m.hasTunnel() && m.tunnel.phase == "unreachable")) return m to false
    return null
}

@Composable
private fun MachineNotice(m: Local.Machine, offline: Boolean, open: () -> Unit) {
    val model = LocalModel.current
    val title = if (offline) L("Offline") else L("Not responding")
    val detail = if (offline) {
        L("Last online %@", (if (m.hasLastSeen()) dateOf(m.lastSeen) else null)?.let { agoText(it, model.now) } ?: L("a long time ago"))
    } else {
        L("Retrying")
    }
    val shape = RoundedCornerShape(14.dp)
    Row(
        Modifier.fillMaxWidth().padding(start = 20.dp, end = 20.dp, bottom = 8.dp).glass(shape)
            .tap(id = "hub-machine-offline-banner", label = "$title · $detail", onClick = open)
            .padding(horizontal = 12.dp, vertical = 9.dp),
        horizontalArrangement = Arrangement.spacedBy(10.dp),
        verticalAlignment = Alignment.CenterVertically,
    ) {
        Box(
            Modifier.size(24.dp).background(if (offline) colors.tertiaryFill else colors.orange.copy(alpha = 0.14f), CircleShape),
            contentAlignment = Alignment.Center,
        ) {
            Sym(if (offline) "wifi.slash" else "arrow.clockwise", 12.dp, color = if (offline) colors.secondaryLabel else colors.orange)
        }
        Row(Modifier.weight(1f), horizontalArrangement = Arrangement.spacedBy(5.dp)) {
            T(title, style = Type.footnote.medium, color = colors.label)
            T("· $detail", style = Type.footnote, color = colors.secondaryLabel, maxLines = 1)
        }
        Row(
            Modifier.background(colors.tertiaryFill, Capsule).padding(start = 8.dp, end = 7.dp, top = 4.dp, bottom = 4.dp),
            horizontalArrangement = Arrangement.spacedBy(3.dp),
            verticalAlignment = Alignment.CenterVertically,
        ) {
            T(L("Diagnostics"), style = Type.caption2.medium, color = colors.secondaryLabel)
            Sym("chevron.right", 9.dp, color = colors.secondaryLabel)
        }
    }
}
