package io.hermesh.android

import java.net.URI
import java.net.URLDecoder
import java.util.Base64

/** A URI's query (or a fragment holding one) as name → first value. */
private fun queryItems(raw: String?): Map<String, String>? {
    if (raw == null) return null
    val out = linkedMapOf<String, String>()
    for (part in raw.split("&")) {
        if (part.isEmpty()) continue
        val i = part.indexOf('=')
        val name = URLDecoder.decode(if (i < 0) part else part.substring(0, i), "UTF-8")
        val value = if (i < 0) "" else URLDecoder.decode(part.substring(i + 1), "UTF-8")
        out.putIfAbsent(name, value)
    }
    return out
}

/**
 * A join invite, as the QR a computer shows holds it: relay=…, owner=…, key=…, name=… (internal/owner/invite.go).
 * hermesh://invite?…, or a hosted center's https://<console>/j#…, whose fragment never reaches its server.
 */
data class InviteLink(val relay: String, val owner: String, val name: String, val key: ByteArray) {
    override fun equals(other: Any?) = other is InviteLink && relay == other.relay && owner == other.owner && name == other.name && key.contentEquals(other.key)
    override fun hashCode() = relay.hashCode() * 31 + owner.hashCode()

    companion object {
        fun of(url: URI): InviteLink? {
            val raw = when {
                url.scheme == "hermesh" && url.host == "invite" -> url.rawQuery
                url.scheme == "https" && url.path == "/j" -> url.rawFragment
                else -> null
            }
            val items = queryItems(raw) ?: return null
            fun value(n: String) = items[n] ?: ""
            var k = value("key").replace('-', '+').replace('_', '/')
            k += "=".repeat((4 - k.length % 4) % 4)
            val key = runCatching { Base64.getDecoder().decode(k) }.getOrNull() ?: return null
            if (key.size < 16 || value("relay").isEmpty() || !value("owner").startsWith("o_")) return null
            return InviteLink(value("relay"), value("owner"), value("name"), key)
        }
    }
}

/** hermesh://link?code=… (signed in; no owner yet) or hermesh://join?owner=… (join the account's owner). */
sealed class AppLink {
    data class Link(val code: String) : AppLink()
    data class Join(val owner: String) : AppLink()

    companion object {
        fun of(url: URI): AppLink? {
            if (url.scheme != "hermesh") return null
            val items = queryItems(url.rawQuery) ?: return null
            return when (url.host) {
                "link" -> items["code"]?.takeIf { it.isNotEmpty() }?.let { Link(it) }
                "join" -> items["owner"]?.takeIf { it.isNotEmpty() }?.let { Join(it) }
                else -> null
            }
        }
    }
}

/** A pairing code to look up, from a link or a scan: hermesh://pair?code=…, a center's https://host/p/CODE, or the bare code as a machine shows it. */
object PairingLink {
    private val pattern = Regex("[0-9A-Z]{4}-[0-9A-Z]{4}-[0-9A-Z]{4}")

    fun code(url: URI): String? {
        if (url.scheme == "hermesh" && url.host == "pair") return queryItems(url.rawQuery)?.get("code")?.let(::bare)
        if (url.scheme !in setOf("https", "http")) return null
        val parts = (url.path ?: "").split("/").filter { it.isNotEmpty() }
        if (parts.size != 2 || parts[0] != "p") return null
        return bare(parts[1])
    }

    fun code(scanned: String): String? {
        val t = scanned.trim()
        val u = runCatching { URI(t) }.getOrNull()
        if (u?.scheme != null) return code(u)
        return bare(t)
    }

    private fun bare(s: String): String? {
        val c = s.uppercase()
        return if (pattern.matches(c)) c else null
    }
}

/** A connection address, "relay.example.com/o_…": where devices connect and the owner. */
class ConnectAddress private constructor(val relay: String, val owner: String) {
    companion object {
        fun of(s: String): ConnectAddress? {
            var t = s.trim()
            if (t.isEmpty()) return null
            if (!t.contains("://")) t = "https://$t"
            val u = runCatching { URI(t) }.getOrNull() ?: return null
            val scheme = u.scheme ?: return null
            if (scheme != "https" && scheme != "http") return null
            val host = u.host ?: return null
            val parts = (u.path ?: "").split("/").filter { it.isNotEmpty() }
            val owner = parts.lastOrNull() ?: return null
            if (!owner.startsWith("o_") || owner.length != 26) return null
            val prefix = if (parts.size > 1) "/" + parts.dropLast(1).joinToString("/") else ""
            val port = if (u.port >= 0) ":${u.port}" else ""
            return ConnectAddress("$scheme://$host$port$prefix", owner)
        }
    }
}

/**
 * Where a center's devices connect: its .well-known/hermesh.json, else itself. A server by plain HTTP is a relay of
 * one's own, which has none.
 */
suspend fun connectURL(center: URI): String = kotlinx.coroutines.withContext(kotlinx.coroutines.Dispatchers.IO) {
    val base = center.toString().trim('/')
    if (center.scheme == "http") return@withContext base
    val c = java.net.URL("$base/.well-known/hermesh.json").openConnection() as java.net.HttpURLConnection
    c.connectTimeout = 15_000
    c.readTimeout = 15_000
    try {
        val status = c.responseCode
        if (status == 404) return@withContext base
        if (status != 200) throw io.hermesh.kit.APIError("unavailable", "${center.host ?: base}: HTTP $status")
        val text = c.inputStream.use { it.readBytes().decodeToString() }
        val s = runCatching {
            (kotlinx.serialization.json.Json.parseToJsonElement(text) as kotlinx.serialization.json.JsonObject)["connect_url"]
                ?.let { (it as kotlinx.serialization.json.JsonPrimitive).content }
        }.getOrNull() ?: ""
        if (s.isEmpty()) return@withContext base
        val u = runCatching { URI(s) }.getOrNull()
        val scheme = u?.scheme
        val ok = u != null && (scheme == "https" || (scheme == "http" && base.startsWith("http://"))) && u.host != null &&
            u.rawQuery == null && u.rawFragment == null && (u.path ?: "").replace("/", "").isEmpty()
        if (!ok) throw io.hermesh.kit.APIError("invalid", "The service gave an invalid connect URL: $s")
        "$scheme://${u!!.host}${if (u.port >= 0) ":${u.port}" else ""}"
    } finally {
        c.disconnect()
    }
}

/** An address's host, without scheme, path or port: "203.0.113.7" for "203.0.113.7:8080", "2001:db8::1" for "[2001:db8::1]:8080". */
fun addressHost(address: String): String {
    var s = address.trim()
    s.indexOf("://").let { if (it >= 0) s = s.substring(it + 3) }
    s = s.split("/", limit = 2).first()
    if (s.startsWith("[")) {
        val end = s.indexOf(']')
        if (end > 0) return s.substring(1, end)
    }
    val colon = s.lastIndexOf(':')
    return if (colon >= 0) s.substring(0, colon) else s
}

private val ipv4 = Regex("""^((25[0-5]|2[0-4]\d|1\d\d|[1-9]?\d)\.){3}(25[0-5]|2[0-4]\d|1\d\d|[1-9]?\d)$""")

/** Whether host is an IPv4 or IPv6 address, written as one (no name is looked up). */
fun isIPAddress(host: String): Boolean {
    if (ipv4.matches(host)) return true
    if (!host.contains(':') || !host.all { it.isLetterOrDigit() || it == ':' || it == '.' || it == '%' }) return false
    return runCatching { java.net.InetAddress.getByName(host) is java.net.Inet6Address }.getOrDefault(false)
}

/**
 * Whether a server address is plain HTTP to another device: "http://…", or an IP address, which is reached by HTTP (the
 * relay gets certificates for domain names only; internal/owner's normalizeRelayURL).
 */
fun plainHTTP(address: String): Boolean {
    val s = address.trim().lowercase()
    val host = addressHost(s)
    if (!(s.startsWith("http://") || (!s.contains("://") && isIPAddress(host)))) return false
    return !(host == "localhost" || host.startsWith("127.") || host == "::1")
}

/** Base64 for URLs, without padding. */
val ByteArray.base64URL: String get() = Base64.getUrlEncoder().withoutPadding().encodeToString(this)
