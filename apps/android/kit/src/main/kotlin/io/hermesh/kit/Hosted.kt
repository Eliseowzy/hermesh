package io.hermesh.kit

import java.net.URI

/**
 * The hosted center a console page belongs to: the page's origin, where /app-login and /.well-known/hermesh.json are
 * (the console itself is a page under it, e.g. https://hermesh.io/overview).
 */
fun hostedCenter(consoleUrl: String): URI? {
    val u = runCatching { URI(consoleUrl) }.getOrNull() ?: return null
    if (u.scheme == null || u.host.isNullOrEmpty()) return null
    return runCatching { URI(u.scheme, u.rawUserInfo, u.host, u.port, null, null, null) }.getOrNull()
}

object HostedAccountDeletion {
    fun browserUrl(consoleUrl: String, enabledOrigins: String): URI? {
        val u = runCatching { URI(consoleUrl) }.getOrNull() ?: return null
        if (!u.scheme.equals("https", ignoreCase = true) || u.host.isNullOrEmpty() || u.rawUserInfo != null) return null
        val port = if (u.port == 443) -1 else u.port
        val origin = URI("https", null, u.host.lowercase(), port, null, null, null).toString()
        if (origin !in enabledOrigins.split(Regex("\\s+"))) return null
        return URI("$origin/account/delete")
    }
}
