package io.hermesh.android.main

import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.text.selection.SelectionContainer
import androidx.compose.runtime.Composable
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.unit.dp
import hermesh.local.v1.Local
import io.hermesh.android.AppModel
import io.hermesh.android.LocalModel
import io.hermesh.android.her.HerChat
import io.hermesh.android.ui.BadgeSize
import io.hermesh.android.ui.ButtonRow
import io.hermesh.android.ui.Capsule
import io.hermesh.android.ui.DoneButton
import io.hermesh.android.ui.EnvironmentBadge
import io.hermesh.android.ui.ListRow
import io.hermesh.android.ui.Page
import io.hermesh.android.ui.Rounded
import io.hermesh.android.ui.Sym
import io.hermesh.android.ui.T
import io.hermesh.android.ui.Type
import io.hermesh.android.ui.colors
import io.hermesh.android.ui.listEnd
import io.hermesh.android.ui.medium
import io.hermesh.android.ui.section
import io.hermesh.android.ui.semibold
import io.hermesh.her.HerEnvState
import io.hermesh.kit.L
import io.hermesh.sessions.agoText
import io.hermesh.sessions.dateOf
import java.net.URI

// A port of ConnectionDiagnosticsSheet (ConnectionCapsule.swift) and NetworkDiagnosticsList (AccountSheet.swift).

/** The connection diagnostics sheet: the page's machine first, and Her's connection on her page. */
@Composable
fun ConnectionDiagnosticsSheet(machine: Local.Machine?, chat: HerChat?, state: HerEnvState?, dismiss: () -> Unit) {
    val model = LocalModel.current
    Page(L("Connection Diagnostics"), leading = {}, trailing = { DoneButton(onClick = dismiss) }) {
        networkDiagnosticsList(model, machine, chat, state, "connection-diagnostics-reconnect", onReconnect = dismiss)
    }
}

/**
 * The diagnostics list shared by Settings' Network Diagnostics and the connection diagnostics sheet: a summary card,
 * then two-line rows with a compact status pill at the end so nothing wraps awkwardly.
 */
fun androidx.compose.foundation.lazy.LazyListScope.networkDiagnosticsList(
    model: AppModel,
    focusMachine: Local.Machine?,
    focusChat: HerChat?,
    focusState: HerEnvState?,
    reconnectID: String,
    onReconnect: (() -> Unit)? = null,
) {
    val d = Diagnostics(model, focusMachine, focusChat, focusState)
    section("hero") { ListRow { HeroCard(d.hero) } }
    section("path", header = L("Connection Path")) {
        val off = model.networkKind == "offline"
        DiagnosticRow(
            networkSymbol(model.networkKind), if (off) colors.red else colors.blue, null, L("This iPhone"), herNetworkLabel(model.networkKind),
            if (off) L("No network") else L("Healthy"), if (off) colors.red else colors.green,
        )
        DiagnosticRow("cloud.fill", d.relayColor(), null, L("Relay"), d.relayHost, d.relayBadge, d.relayColor(), d.relayError)
    }
    val machines = d.displayMachines
    if (machines.isNotEmpty()) {
        section("machines", header = L("Machines")) {
            for (m in machines) {
                val t = tunnelPresentation(m)
                DiagnosticRow("laptopcomputer", t.color(), m, m.machineName.ifEmpty { m.machineId }, t.subtitle, t.badge, t.color(), t.error)
            }
        }
    }
    d.activeHerChat?.let { chat ->
        section("her", header = L("Her")) {
            val h = d.herPresentation(chat)
            DiagnosticRow("sparkles", h.color(), null, L("Her"), h.subtitle, h.badge, h.color(), chat.convError ?: chat.envError)
            if (chat.waiting.isNotEmpty()) {
                ListRow {
                    Sym("clock", 17.dp, color = colors.orange)
                    T(L("%lld message(s) waiting to be delivered", chat.waiting.size), style = Type.subheadline, color = colors.secondaryLabel)
                }
            }
        }
    }
    section("reconnect") {
        ButtonRow(L("Reconnect Now"), id = reconnectID, center = true, symbol = "arrow.clockwise", medium = true) {
            model.reconnectNow()
            onReconnect?.invoke()
        }
    }
    listEnd()
}

/** A colour named for what it says, read in composition. */
private enum class Tint { GREEN, ORANGE, RED, GREY, BLUE }

@Composable
private fun Tint.color(): Color = when (this) {
    Tint.GREEN -> colors.green
    Tint.ORANGE -> colors.orange
    Tint.RED -> colors.red
    Tint.GREY -> colors.secondaryLabel
    Tint.BLUE -> colors.blue
}

private class Hero(val symbol: String, val tint: Tint, val title: String, val subtitle: String)

private class Presentation(val subtitle: String, val badge: String, val tint: Tint, val error: String? = null) {
    @Composable fun color() = tint.color()
}

private class Diagnostics(val model: AppModel, val focusMachine: Local.Machine?, val focusChat: HerChat?, val focusState: HerEnvState?) {
    val status get() = model.status

    val displayMachines: List<Local.Machine>
        get() = focusMachine?.let { f -> listOf(model.machines.firstOrNull { it.machineId == f.machineId } ?: f) } ?: model.machines

    val primaryMachine: Local.Machine?
        get() {
            focusMachine?.let { f -> return model.machines.firstOrNull { it.machineId == f.machineId } ?: f }
            model.her.machine?.let { id -> model.machines.firstOrNull { it.machineId == id }?.let { return it } }
            return model.machines.firstOrNull { it.online } ?: model.machines.firstOrNull()
        }

    val activeHerChat: HerChat?
        get() {
            focusChat?.let { return it }
            val id = model.her.machine?.takeIf { it.isNotEmpty() } ?: return null
            return model.her.existingChat(id)
        }

    val hero: Hero
        get() {
            if (model.networkKind == "offline") return Hero("wifi.slash", Tint.RED, L("No network connection"), L("Check Wi-Fi or cellular settings"))
            val m = primaryMachine
            // The machine this is about is offline (while the relay says so): that first, not the relay that is fine.
            if (status.relayConnected && m != null && !m.online && !m.local) {
                val name = m.machineName.ifEmpty { m.machineId }
                val seen = if (m.hasLastSeen()) dateOf(m.lastSeen) else null
                return Hero("desktopcomputer", Tint.GREY, L("%@ is offline", name), seen?.let { L("Last online %@", agoText(it, model.now)) } ?: L("Offline"))
            }
            if (m != null && m.online && m.hasTunnel() && m.tunnel.phase == "ready") {
                val name = m.machineName.ifEmpty { m.machineId }
                val path = herPathLabel(m.tunnel.path)
                val detail = if (m.tunnel.rttMs > 0) "$path · ${m.tunnel.rttMs.toInt()} ms" else path
                val tint = if (m.tunnel.rttMs >= 250) Tint.ORANGE else Tint.GREEN
                val direct = m.tunnel.path != "relay" && m.tunnel.path.isNotEmpty()
                return if (direct) Hero("bolt.horizontal.circle.fill", tint, L("Direct · %@", name), detail) else Hero("cloud.fill", tint, L("Relayed · %@", name), detail)
            }
            if (status.relayConnected) {
                val rtt = status.relayHealth.rttMs
                return Hero("network", if (rtt >= 250) Tint.ORANGE else Tint.GREEN, L("Relay connected"), if (rtt > 0) "$relayHost · ${rtt.toInt()} ms" else relayHost)
            }
            return Hero("arrow.trianglehead.2.clockwise", Tint.ORANGE, L("Reconnecting…"), herNetworkLabel(model.networkKind))
        }

    val relayHost: String
        get() {
            val url = status.relayUrl
            val host = runCatching { URI(url).host }.getOrNull() ?: url
            return host.ifEmpty { L("Hermesh service") }
        }

    val relayBadge: String
        get() {
            val rh = status.relayHealth
            if (status.relayConnected) return if (rh.rttMs > 0) "${rh.rttMs.toInt()} ms" else L("Connected")
            if (rh.retryCount > 0) return L("Reconnecting")
            return if (rh.phase == "offline") L("Offline") else L("Connecting…")
        }

    @Composable
    fun relayColor(): Color = when {
        status.relayConnected -> if (status.relayHealth.rttMs >= 250) colors.orange else colors.green
        status.relayHealth.phase == "offline" -> colors.red
        else -> colors.orange
    }

    val relayError: String? get() = status.relayHealth.lastError.ifEmpty { null }

    fun herPresentation(chat: HerChat): Presentation {
        val m = primaryMachine
        val name = m?.machineName?.ifEmpty { null }
        val path = if (m != null && m.hasTunnel() && m.tunnel.phase == "ready") herPathLabel(m.tunnel.path) else null
        val subtitle = when {
            name != null && path != null -> "$name · $path"
            name != null -> name
            path != null -> path
            else -> L("Assistant")
        }
        return when {
            chat.convUp -> Presentation(subtitle, L("Connected"), Tint.GREEN)
            focusState is HerEnvState.Offline -> Presentation(subtitle, L("Offline"), Tint.GREY)
            focusState is HerEnvState.Starting -> Presentation(subtitle, L("Starting…"), Tint.ORANGE)
            focusState is HerEnvState.Failed -> Presentation(subtitle, L("Failed"), Tint.RED)
            chat.convRetries > 0 -> Presentation(subtitle, L("Reconnecting"), Tint.ORANGE)
            else -> Presentation(subtitle, L("Connecting…"), if (chat.convError != null || chat.envError != null) Tint.RED else Tint.ORANGE)
        }
    }
}

private fun tunnelPresentation(m: Local.Machine): Presentation {
    val err = if (m.hasTunnel() && m.tunnel.lastError.isNotEmpty()) m.tunnel.lastError else m.unreachable.ifEmpty { null }
    if (!m.online) return Presentation(L("Offline"), L("Offline"), Tint.GREY, err)
    if (!m.hasTunnel()) return Presentation(L("Online"), L("Online"), Tint.GREEN, err)
    val th = m.tunnel
    return when (th.phase) {
        "ready" -> Presentation(herPathLabel(th.path), if (th.rttMs > 0) "${th.rttMs.toInt()} ms" else L("Connected"), if (th.rttMs >= 250) Tint.ORANGE else Tint.GREEN, err)
        "dialing" -> Presentation(L("Dialing…"), L("Connecting…"), Tint.ORANGE, err)
        "retrying" -> Presentation(L("Reconnecting…"), L("Reconnecting"), Tint.ORANGE, err)
        "unreachable" -> Presentation(L("Unreachable"), L("Unreachable"), Tint.RED, err)
        else -> Presentation(L("Offline"), L("Offline"), Tint.GREY, err)
    }
}

private fun networkSymbol(kind: String): String {
    if (kind == "offline") return "wifi.slash"
    val parts = kind.split("+")
    return when {
        "wifi" in parts -> "wifi"
        "wired" in parts -> "cable.connector"
        "cell" in parts -> "antenna.radiowaves.left.and.right"
        else -> "network"
    }
}

fun herPathLabel(path: String): String = when (path) {
    "quic_lan" -> L("QUIC LAN")
    "quic_ipv6" -> L("QUIC IPv6")
    "direct_lan" -> L("Direct LAN")
    "direct_ipv6" -> L("Direct IPv6")
    "local" -> L("Local")
    "relay" -> L("Relay")
    else -> L("Unknown")
}

fun herNetworkLabel(kind: String): String {
    if (kind == "offline") return L("Offline")
    val parts = kind.split("+")
    val vpn = "other" in parts
    return when {
        "wifi" in parts -> if (vpn) L("Wi-Fi (VPN)") else "Wi-Fi"
        "wired" in parts -> if (vpn) L("Wired (VPN)") else L("Wired")
        "cell" in parts -> if (vpn) L("Cellular (VPN)") else L("Cellular")
        else -> kind.ifEmpty { L("Unknown") }
    }
}

@Composable
private fun HeroCard(hero: Hero) {
    val c = hero.tint.color()
    Row(Modifier.padding(vertical = 4.dp), horizontalArrangement = Arrangement.spacedBy(14.dp), verticalAlignment = Alignment.CenterVertically) {
        Box(Modifier.size(44.dp).background(c.copy(alpha = 0.14f), CircleShape), contentAlignment = Alignment.Center) {
            Sym(hero.symbol, 22.dp, color = c)
        }
        Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(3.dp)) {
            T(hero.title, style = Type.headline, maxLines = 1)
            T(hero.subtitle, style = Type.subheadline.copy(fontFeatureSettings = "tnum"), color = colors.secondaryLabel, maxLines = 1)
        }
    }
}

@Composable
private fun DiagnosticRow(symbol: String, iconColor: Color, machine: Local.Machine?, title: String, subtitle: String, badge: String, badgeColor: Color, error: String? = null) {
    ListRow {
        Column(Modifier.weight(1f).padding(vertical = 2.dp), verticalArrangement = Arrangement.spacedBy(8.dp)) {
            Row(horizontalArrangement = Arrangement.spacedBy(12.dp), verticalAlignment = Alignment.CenterVertically) {
                if (machine != null) {
                    EnvironmentBadge(machine, BadgeSize.LG, tiled = true)
                } else {
                    Box(Modifier.size(30.dp).background(iconColor.copy(alpha = 0.14f), Rounded(8.dp)), contentAlignment = Alignment.Center) {
                        Sym(symbol, 14.dp, color = iconColor)
                    }
                }
                Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(2.dp)) {
                    T(title, style = Type.body.medium, maxLines = 1)
                    T(subtitle, style = Type.caption, color = colors.secondaryLabel, maxLines = 1)
                }
                Spacer(Modifier.width(8.dp))
                T(
                    badge,
                    Modifier.background(badgeColor.copy(alpha = 0.14f), Capsule).padding(horizontal = 9.dp, vertical = 4.dp),
                    style = Type.caption.semibold.copy(fontFeatureSettings = "tnum"), color = badgeColor, maxLines = 1,
                )
            }
            if (!error.isNullOrEmpty()) {
                SelectionContainer {
                    T(
                        error,
                        Modifier.fillMaxWidth().background(colors.tertiaryFill, Rounded(8.dp)).padding(horizontal = 10.dp, vertical = 6.dp),
                        style = Type.caption, color = colors.secondaryLabel,
                    )
                }
            }
        }
    }
}
