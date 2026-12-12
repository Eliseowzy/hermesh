package io.hermesh.android.links

import hermesh.identity.v1.Identity.NetworkProxyConfig
import hermesh.identity.v1.Identity.ProxyMode
import hermesh.local.v1.Local
import hermesh.machine.v1.Machine.AgentStatus
import hermesh.machine.v1.Machine.NetworkProxyStatus
import io.hermesh.kit.L

// The words for a machine's network route and the proxy rules, from NetworkSettingsView.swift.

private val builtinLoopbackHosts = setOf("localhost", "127.0.0.1", "::1", "[::1]")

/** Providers that reach their service from China, so an exception for one starts as Always Direct. */
val domesticDirectProviders = setOf("deepseek", "kimi", "qwen", "codebuddy", "minimax")

data class NormalizedProxyURL(val url: String, val username: String, val password: String)

/** A URL taken apart as URLComponents does: host without brackets, the rest after the authority as it was. */
private class URLParts(val scheme: String, val user: String?, val password: String?, val host: String, val port: Int?, val rest: String)

private fun percentDecode(s: String): String {
    if ('%' !in s) return s
    val out = java.io.ByteArrayOutputStream()
    var i = 0
    while (i < s.length) {
        val c = s[i]
        if (c == '%' && i + 2 < s.length && s.substring(i + 1, i + 3).all { it.isDigit() || it.lowercaseChar() in 'a'..'f' }) {
            out.write(s.substring(i + 1, i + 3).toInt(16))
            i += 3
        } else {
            out.write(c.toString().toByteArray())
            i++
        }
    }
    return out.toString(Charsets.UTF_8.name())
}

private fun splitURL(s: String): URLParts? {
    val i = s.indexOf("://")
    if (i <= 0) return null
    val scheme = s.substring(0, i)
    if (!scheme.matches(Regex("[A-Za-z][A-Za-z0-9+.-]*"))) return null
    val after = s.substring(i + 3)
    val end = after.indexOfFirst { it == '/' || it == '?' || it == '#' }.let { if (it < 0) after.length else it }
    val authority = after.substring(0, end)
    val at = authority.lastIndexOf('@')
    val userinfo = if (at >= 0) authority.substring(0, at) else null
    val hostport = authority.substring(at + 1)
    val user = userinfo?.substringBefore(':')?.let(::percentDecode)
    val password = userinfo?.takeIf { ':' in it }?.substringAfter(':')?.let(::percentDecode)
    val host: String
    val portText: String?
    if (hostport.startsWith("[")) {
        val close = hostport.indexOf(']')
        if (close < 0) return null
        host = hostport.substring(1, close)
        val tail = hostport.substring(close + 1)
        portText = when {
            tail.isEmpty() -> null
            tail.startsWith(":") -> tail.drop(1)
            else -> return null
        }
    } else {
        if (hostport.count { it == ':' } > 1) return null
        host = hostport.substringBefore(':')
        portText = if (':' in hostport) hostport.substringAfter(':') else null
    }
    if (host.isEmpty()) return null
    val port = when {
        portText.isNullOrEmpty() -> null
        !portText.all { it.isDigit() } -> return null
        portText.length > 6 -> Int.MAX_VALUE
        else -> portText.toInt()
    }
    return URLParts(scheme.lowercase(), user, password, host, port, after.substring(end))
}

/** Validates and normalizes a proxy server URL with the exact rules of Go's netproxy.ParseServerURL. */
fun normalizeProxyURL(raw: String): NormalizedProxyURL? {
    val s = raw.trim()
    if (s.isEmpty() || s.toByteArray().size > 2048 || s.any { it.code <= 0x20 || it.code == 0x7F }) return null
    val hadScheme = "://" in s
    val u = splitURL(if (hadScheme) s else "http://$s") ?: return null
    val defaultPort = when (u.scheme) {
        "http" -> 80
        "https" -> 443
        "socks5", "socks5h" -> 1080
        else -> return null
    }
    val path = u.rest.substringBefore('?').substringBefore('#')
    if ((path.isNotEmpty() && path != "/") || '?' in u.rest || '#' in u.rest) return null
    val port = u.port ?: (if (hadScheme) defaultPort else return null)
    if (port !in 1..65535) return null
    val host = if (':' in u.host) "[${u.host}]" else u.host
    return NormalizedProxyURL("${u.scheme}://$host:$port", u.user ?: "", u.password ?: "")
}

/** One bypass entry as hermeshd takes it (a host, host:port, domain suffix or CIDR), or "" when it is none. */
fun sanitizeBypassEntry(raw: String): String {
    var s = raw.trim()
    if (s.isEmpty()) return ""
    if ("://" in s) {
        splitURL(s)?.let { u -> s = if (u.port != null) (if (':' in u.host) "[${u.host}]:${u.port}" else "${u.host}:${u.port}") else u.host }
    }
    s = s.trimEnd('/')
    val allowed = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789._:*-[]/"
    if (s.isEmpty() || !s.all { it in allowed }) return ""
    return s
}

/** existing with the entries typed in raw added: split at commas, semicolons and spaces, cleaned, without repeats. */
fun commitBypassEntries(existing: List<String>, raw: String): List<String> {
    val out = existing.toMutableList()
    for (part in raw.split(',', '，', ';', '\n', '\r', '\t', ' ')) {
        val item = sanitizeBypassEntry(part)
        if (item.isEmpty()) continue
        val lower = item.lowercase()
        if (lower in builtinLoopbackHosts) continue
        if (out.any { it.lowercase() == lower }) continue
        if (out.size < 64) out += item
    }
    return out
}

/** A proxy being edited: what the form shows, made into a config to send. */
data class ProxyDraft(
    val mode: ProxyMode,
    val url: String = "",
    val auth: Boolean = false,
    val username: String = "",
    val password: String = "",
    val hasPassword: Boolean = false,
    val bypassList: List<String> = emptyList(),
) {
    /** The config to send and the draft as it then stands, or null when the server URL isn't one. */
    fun toConfig(): Pair<NetworkProxyConfig, ProxyDraft>? {
        if (mode != ProxyMode.PROXY_MODE_CUSTOM) return NetworkProxyConfig.newBuilder().setMode(mode).build() to copy(password = "")
        val parsed = normalizeProxyURL(url) ?: return null
        var nextAuth = auth
        var nextUser = username.trim()
        var nextPass = password
        var nextHasPass = hasPassword
        if (parsed.username.isNotEmpty() || parsed.password.isNotEmpty()) {
            nextAuth = true
            if (parsed.username.isNotEmpty()) nextUser = parsed.username
            if (parsed.password.isNotEmpty()) {
                nextPass = parsed.password
                nextHasPass = true
            }
        }
        if (!nextAuth) {
            nextUser = ""
            nextPass = ""
            nextHasPass = false
        }
        val keep = nextAuth && nextPass.isEmpty() && nextHasPass && nextUser.isNotEmpty()
        val cfg = NetworkProxyConfig.newBuilder().setMode(ProxyMode.PROXY_MODE_CUSTOM).setUrl(parsed.url).setUsername(nextUser)
            .setPassword(nextPass).setKeepPassword(keep).addAllBypassList(bypassList).build()
        return cfg to ProxyDraft(
            ProxyMode.PROXY_MODE_CUSTOM, parsed.url, nextAuth, nextUser, "",
            nextAuth && nextUser.isNotEmpty() && (nextPass.isNotEmpty() || nextHasPass), bypassList,
        )
    }

    companion object {
        fun fromStatus(st: NetworkProxyStatus?, fallbackMode: ProxyMode, fallbackURL: String = ""): ProxyDraft {
            val mode = if (st == null || st.mode == ProxyMode.PROXY_MODE_UNSPECIFIED) fallbackMode else st.mode
            val user = st?.username ?: ""
            val hasPass = st?.hasPassword ?: false
            return ProxyDraft(mode, st?.url?.ifEmpty { null } ?: fallbackURL, user.isNotEmpty() || hasPass, user, "", hasPass, st?.bypassListList ?: emptyList())
        }
    }
}

fun shortProxyAddress(url: String): String = when {
    url.lowercase().startsWith("http://") -> url.drop(7)
    url.lowercase().startsWith("https://") -> url.drop(8)
    else -> url
}

fun machineProviderExceptions(m: Local.Machine): List<AgentStatus> =
    m.status.agentsList.filter { it.hasNetworkProxy() && it.networkProxy.mode != ProxyMode.PROXY_MODE_UNSPECIFIED }

private fun machineMode(m: Local.Machine): ProxyMode {
    val np = m.status.networkProxy
    return if (!m.status.hasNetworkProxy() || np.mode == ProxyMode.PROXY_MODE_UNSPECIFIED) ProxyMode.PROXY_MODE_SYSTEM else np.mode
}

fun networkSummaryText(m: Local.Machine): String {
    val np = m.status.networkProxy
    val count = machineProviderExceptions(m).size
    val tail = if (count > 0) " · " + L("%lld exceptions", count) else ""
    return when (machineMode(m)) {
        ProxyMode.PROXY_MODE_DIRECT -> L("Direct") + tail
        ProxyMode.PROXY_MODE_CUSTOM -> shortProxyAddress(np.url).ifEmpty { L("Proxy") } + tail
        else -> if (np.detectedSystemUrl.isNotEmpty()) "${L("System")} (${shortProxyAddress(np.detectedSystemUrl)})$tail" else L("System") + tail
    }
}

fun defaultEnvironmentRouteLabel(m: Local.Machine): String {
    val np = m.status.networkProxy
    return when (machineMode(m)) {
        ProxyMode.PROXY_MODE_DIRECT -> L("Direct")
        ProxyMode.PROXY_MODE_CUSTOM -> shortProxyAddress(np.url).ifEmpty { L("Proxy") }
        else -> if (np.detectedSystemUrl.isNotEmpty()) "${L("System")} ${shortProxyAddress(np.detectedSystemUrl)}" else L("System")
    }
}

fun providerProxyBadge(a: AgentStatus): String {
    if (!a.hasNetworkProxy() || a.networkProxy.mode == ProxyMode.PROXY_MODE_UNSPECIFIED) return ""
    return when (a.networkProxy.mode) {
        ProxyMode.PROXY_MODE_DIRECT -> L("Always Direct")
        ProxyMode.PROXY_MODE_CUSTOM -> shortProxyAddress(a.networkProxy.url).ifEmpty { L("Custom Proxy") }
        else -> ""
    }
}
