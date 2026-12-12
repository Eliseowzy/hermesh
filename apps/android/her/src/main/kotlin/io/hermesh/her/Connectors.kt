package io.hermesh.her

import java.net.URI
import java.net.URLDecoder
import java.time.Instant
import java.util.Base64
import java.util.UUID

// An environment's connectors, as the connectors page manages them (docs/her-connectors-v2-demo.html): her's MCP
// servers in the user's configuration, read with mcp/list and changed with config/write, as the console does
// (her/apps/console/src/customize). Her's conversation takes up every change from her next step.

/** Bytes compared by what they hold (Swift's Data), for the values that carry them. */
class Bytes(val bytes: ByteArray) {
    override fun equals(other: Any?) = other is Bytes && bytes.contentEquals(other.bytes)
    override fun hashCode() = bytes.contentHashCode()
    override fun toString() = "Bytes(${bytes.size})"
}

/** One connector as mcp/list gives it (her's McpServerView): secrets never, only the names they are saved under. */
data class HerConnector(
    val name: String,
    /** A curated connector her installs and signs in to itself (飞书, 钉钉…): its id. */
    val curated: String?,
    /** In a file her writes for the owner: it can be changed and removed here. */
    val editable: Boolean,
    val enabled: Boolean,
    /** The layer that turned it off, when one did. */
    val disabledBy: String?,
    /** Started as a command on the machine: only the owner's signature adds or changes one. */
    val command: Boolean,
    /** The address without its query, or the command line. */
    val summary: String,
    val auth: Auth,
    /** Signed in, for one that signs in: her's auth_state is logged_in. */
    val signedIn: Boolean,
    /** The account signed in to, when the sign-in told her. */
    val account: String?,
    val state: State,
    val tools: Int?,
    val error: String?,
    val checkedAt: Instant?,
    /** The service's logo, when her found one. */
    val icon: Bytes?,
) {
    enum class Auth(val raw: String) { NONE("none"), CREDENTIAL("credential"), OAUTH("oauth") }

    enum class State(val raw: String) { OK("ok"), FAILED("failed"), UNKNOWN("unknown"), NEEDS_LOGIN("needs_login"), UNTRUSTED("untrusted") }

    val id: String get() = name

    companion object {
        fun of(j: JSON): HerConnector? {
            val name = j["name"].string ?: return null
            val status = j["status"]
            return HerConnector(
                name, j["connector"].string, j["editable"].bool ?: false, j["enabled"].bool ?: true, j["disabled_by"].string,
                j["transport"].string == "stdio", j["summary"].string ?: "",
                Auth.entries.firstOrNull { it.raw == j["auth"].string } ?: Auth.NONE, j["auth_state"].string == "logged_in", j["account"].string,
                State.entries.firstOrNull { it.raw == status["state"].string } ?: State.UNKNOWN, status["tools"].int, status["error"].string,
                status["checked_at"].string?.let(::rfc3339), j["icon"].string?.let(::herDataURI),
            )
        }
    }
}

/** What a row says of a connector (the console's statusOf). */
sealed class HerConnectorLook {
    data object Off : HerConnectorLook()
    data object Checking : HerConnectorLook()
    data class Ok(val tools: Int) : HerConnectorLook()
    data class Failed(val error: String?) : HerConnectorLook()
    data object NeedsLogin : HerConnectorLook()
    data object Unknown : HerConnectorLook()

    /** The owner has something to do: sign in, or see why it failed. */
    val needsOwner: Boolean get() = this is Failed || this == NeedsLogin
}

fun herConnectorLook(c: HerConnector, checking: Boolean = false): HerConnectorLook {
    if (c.curated != null && !c.signedIn) return HerConnectorLook.NeedsLogin
    if (!c.enabled) return HerConnectorLook.Off
    if (checking) return HerConnectorLook.Checking
    return when (c.state) {
        HerConnector.State.OK -> HerConnectorLook.Ok(c.tools ?: 0)
        HerConnector.State.FAILED -> HerConnectorLook.Failed(c.error)
        HerConnector.State.NEEDS_LOGIN -> HerConnectorLook.NeedsLogin
        HerConnector.State.UNKNOWN, HerConnector.State.UNTRUSTED -> HerConnectorLook.Unknown
    }
}

/** A tool a connector offers (mcp/tools, mcp/check). */
data class HerConnectorTool(val name: String, val description: String?) {
    val id: String get() = name

    companion object {
        fun of(j: JSON): HerConnectorTool? = j["name"].string?.let { HerConnectorTool(it, j["title"].string ?: j["description"].string) }
    }
}

/** What mcp/probe found of an address before anything is written. */
data class HerConnectorProbe(
    /** The way to sign in her suggests: what the server asked for. */
    val auth: Auth,
    /** The server answered 401 to a request without credentials. */
    val requiresAuth: Boolean,
    /** Signing in needs an OAuth app of the owner's own: the server takes no client her can bring. */
    val ownClient: Boolean,
    val tools: List<HerConnectorTool>,
    val icon: Bytes?,
    /** Why it could not be reached; null when the probe passed. */
    val error: String?,
) {
    enum class Auth(val raw: String) { OAUTH("oauth"), TOKEN("token"), NONE("none") }

    companion object {
        fun of(j: JSON) = HerConnectorProbe(
            Auth.entries.firstOrNull { it.raw == j["suggested"]["auth"].string } ?: Auth.NONE,
            j["auth"]["required"].bool ?: false,
            j["suggested"]["client"].string == "own",
            (j["tools"].array ?: emptyList()).mapNotNull(HerConnectorTool::of),
            j["icon"].string?.let(::herDataURI),
            j["error"].string,
        )
    }
}

/**
 * How connecting goes on from what her found (docs/her-connectors-v2-demo.html): the owner presses Connect, and the
 * way is her's to find, an account before a token.
 */
sealed class HerConnectWay {
    /** Why a token is asked for. */
    enum class TokenReason {
        /** The server asks for a sign-in and offers none with an account. */
        NO_ACCOUNT_SIGN_IN,

        /** It signs in with an account, but only for apps registered with it, and her is not one. */
        REGISTERED_APPS_ONLY,

        /** The owner chose a token over the account. */
        CHOSEN,
    }

    /** Nothing to sign in to: it is added as it is. */
    data object Open : HerConnectWay()

    /** The owner's account at the service, in the browser. */
    data object Account : HerConnectWay()

    data class Token(val reason: TokenReason) : HerConnectWay()

    companion object {
        fun of(probe: HerConnectorProbe): HerConnectWay = when (probe.auth) {
            HerConnectorProbe.Auth.NONE -> Open
            HerConnectorProbe.Auth.OAUTH -> if (probe.ownClient) Token(TokenReason.REGISTERED_APPS_ONLY) else Account
            HerConnectorProbe.Auth.TOKEN -> Token(TokenReason.NO_ACCOUNT_SIGN_IN)
        }
    }
}

/** How a new connector signs in. */
sealed class HerConnectorSignIn {
    data object None : HerConnectorSignIn()

    /** A token sent as `Authorization: Bearer …`, kept in her's credential store on the machine. */
    data class Token(val value: String) : HerConnectorSignIn()

    /** The owner's account at the service: a sign-in in the browser before it is added. */
    data object OAuth : HerConnectorSignIn()
}

/** The connectors page's calls to her: `call` is a request on the environment's connection. */
class HerConnectorCalls(val call: suspend (method: String, params: JSON) -> JSON) {
    suspend fun list(): List<HerConnector> = (call("mcp/list", JSON.obj())["servers"].array ?: emptyList()).mapNotNull(HerConnector::of)

    /** The tools the connector offered when it last connected, and when that was. */
    suspend fun tools(name: String): Pair<List<HerConnectorTool>, Instant?> {
        val r = call("mcp/tools", JSON.obj("name" to name))
        return (r["tools"].array ?: emptyList()).mapNotNull(HerConnectorTool::of) to r["checked_at"].string?.let(::rfc3339)
    }

    /** Connects once and lists the tools; the connector as it is after. */
    suspend fun check(name: String): Pair<HerConnector?, List<HerConnectorTool>> {
        val r = call("mcp/check", JSON.obj("name" to name))
        return HerConnector.of(r["server"]) to (r["tools"].array ?: emptyList()).mapNotNull(HerConnectorTool::of)
    }

    /**
     * On or off in the owner's file: off writes `enabled = false`; on takes that out, or says `true` over another file
     * that turned it off.
     */
    suspend fun setEnabled(c: HerConnector, on: Boolean) {
        val value: JSON = if (on) (if (c.disabledBy == "user") JSON.Null else JSON.Bool(true)) else JSON.Bool(false)
        write("mcp_servers.${herKeySegment(c.name)}.enabled", value)
    }

    /**
     * Takes the connector out of the owner's file; her forgets what was saved for it. A curated one is signed out
     * first.
     */
    suspend fun remove(c: HerConnector) {
        if (c.curated != null) call("mcp/logout", JSON.obj("name" to c.name))
        write("mcp_servers.${herKeySegment(c.name)}", JSON.Null)
    }

    suspend fun logout(name: String) {
        call("mcp/logout", JSON.obj("name" to name))
    }

    /** Checks an address as it would be added, writing nothing. */
    suspend fun probe(name: String, url: String): HerConnectorProbe =
        HerConnectorProbe.of(call("mcp/probe", JSON.obj("probe_id" to newID(), "server" to JSON.obj("name" to name, "url" to url))))

    /**
     * Adds a remote connector: a token is saved first and tried as it would be written, and one the server refuses is
     * forgotten again (as the console does); an account is signed in to first with `signingIn`, which runs the browser
     * (herSignInConnector with the server); then it is written and checked once. The tools it offers, null when the
     * sign-in did not end with one.
     */
    suspend fun add(
        name: String,
        url: String,
        signIn: HerConnectorSignIn,
        signingIn: suspend (server: JSON) -> HerSignInEnd = { HerSignInEnd.Failed("") },
    ): List<HerConnectorTool>? {
        val server = server(url, signIn, name)
        val named = JSON.Obj((server as JSON.Obj).value + ("name" to JSON.Str(name)))
        when (signIn) {
            HerConnectorSignIn.None -> {}
            is HerConnectorSignIn.Token -> {
                call("credentials/set", JSON.obj("name" to herCredentialName(name), "value" to signIn.value))
                val tried = HerConnectorProbe.of(call("mcp/probe", JSON.obj("probe_id" to newID(), "server" to named)))
                tried.error?.let { error ->
                    runCatching { call("credentials/delete", JSON.obj("name" to herCredentialName(name))) }
                    throw HerSignInRefusal(error)
                }
            }
            HerConnectorSignIn.OAuth -> when (val end = signingIn(named)) {
                is HerSignInEnd.Connected -> {}
                HerSignInEnd.Cancelled -> return null
                is HerSignInEnd.Failed -> throw HerSignInRefusal(end.why)
            }
        }
        write("mcp_servers.${herKeySegment(name)}", server)
        return check(name).second
    }

    private suspend fun write(key: String, value: JSON) {
        call("config/write", JSON.obj("layer" to "user", "edits" to listOf(JSON.obj("key_path" to key, "value" to value, "merge" to "replace"))))
    }

    companion object {
        /** The remote connector as it is written: a token as a reference to where it is saved. */
        fun server(url: String, signIn: HerConnectorSignIn, name: String): JSON = when (signIn) {
            HerConnectorSignIn.None -> JSON.obj("url" to url)
            is HerConnectorSignIn.Token -> JSON.obj("url" to url, "headers" to JSON.obj("Authorization" to "Bearer \${credential:${herCredentialName(name)}}"))
            HerConnectorSignIn.OAuth -> JSON.obj("url" to url, "auth" to "oauth")
        }

        private fun newID() = UUID.randomUUID().toString().uppercase()
    }
}

/** Where a connector's token is saved in her's credential store (the console's `mcp.<name>`). */
fun herCredentialName(name: String): String = "mcp.$name"

private fun nameChar(c: Char) = c in 'a'..'z' || c in 'A'..'Z' || c in '0'..'9' || c == '_' || c == '-'

/** A name her accepts for a connector. */
fun herValidConnectorName(name: String): Boolean = name.length in 1..32 && name.all(::nameChar)

/** The host of an http(s) address, as Swift's URL reads it: null for anything else. */
internal fun httpHost(url: String): String? {
    val uri = runCatching { URI(url) }.getOrNull() ?: return null
    if (uri.scheme !in setOf("http", "https")) return null
    uri.host?.let { return it.removeSurrounding("[", "]").let { h -> if (h != it) "[$h]" else h } }
    // A host Java's URI won't name (an underscore in it): read it from the authority.
    var authority = uri.rawAuthority ?: return null
    authority = authority.substringAfterLast('@')
    if (!authority.startsWith("[")) authority = authority.substringBefore(':')
    return runCatching { URLDecoder.decode(authority, "UTF-8") }.getOrNull()
}

private val ignoredHostParts = setOf("mcp", "api", "www", "server")

/**
 * A name for the connector at `url` (the console's suggestName): the host's own name, without `mcp`, `api`, `www` or
 * `server`; empty for an address by number, or one that is not http(s).
 */
fun herSuggestedConnectorName(url: String): String {
    val host = httpHost(url.trim()) ?: return ""
    if (host.isEmpty() || host.none { it.isLetter() } || host.contains(':')) return ""
    val parts = host.split('.').filter { it.isNotEmpty() && it !in ignoredHostParts }
    val n = if (parts.size > 1) parts[parts.size - 2] else parts.firstOrNull() ?: host
    val out = StringBuilder()
    for (c in n.lowercase()) {
        if (nameChar(c)) out.append(c) else if (out.lastOrNull() != '-') out.append('-')
    }
    return out.toString().trim('-').take(32)
}

/**
 * The name a connector added by its address alone gets: the one its address suggests, `server` when it suggests none,
 * with a number after it while that is one of `taken`.
 */
fun herNewConnectorName(url: String, taken: Set<String>): String {
    val base = herSuggestedConnectorName(url).ifEmpty { "server" }
    var name = base
    var n = 2
    while (name in taken) {
        val suffix = "-$n"
        name = base.take(32 - suffix.length) + suffix
        n++
    }
    return name
}

/** A connector's name as one segment of a key path. */
internal fun herKeySegment(name: String): String = if (name.all(::nameChar)) name else "\"$name\""

/** The bytes of a `data:` URI in base64. */
internal fun herDataURI(s: String): Bytes? {
    if (!s.startsWith("data:")) return null
    val comma = s.indexOf(',')
    if (comma < 0 || !s.substring(0, comma).endsWith(";base64")) return null
    return runCatching { Bytes(Base64.getDecoder().decode(s.substring(comma + 1))) }.getOrNull()
}
