package io.hermesh.her

import kotlinx.coroutines.runBlocking
import java.time.Instant
import java.util.Base64
import kotlin.test.Test
import kotlin.test.assertEquals
import kotlin.test.assertFailsWith
import kotlin.test.assertFalse
import kotlin.test.assertNull
import kotlin.test.assertTrue

// The connectors page's model: her's McpServerView read, each row's look, and the calls the page makes.

fun view(
    name: String,
    enabled: Boolean = true,
    state: String = "ok",
    tools: Int? = 3,
    auth: String = "none",
    authState: String? = null,
    connector: String? = null,
    disabledBy: String? = null,
    transport: String = "http",
): JSON = j(
    "name" to name, "layer" to "user", "editable" to true, "enabled" to enabled, "disabled_by" to disabledBy, "transport" to transport,
    "summary" to "https://mcp.example.com/mcp", "auth" to auth, "auth_state" to authState, "connector" to connector,
    "status" to j("state" to state, "tools" to tools, "error" to (if (state == "failed") "timed out" else null), "checked_at" to "2026-11-15T09:12:00Z"),
)

private fun JSON.with(key: String, value: Any?): JSON = JSON.Obj((this as JSON.Obj).value + (key to JSON.of(value)))

/** Records each call and answers from `answers` by method. */
class Recorder {
    val calls = mutableListOf<Pair<String, JSON>>()
    val answers = mutableMapOf<String, JSON>()

    val calls_: HerConnectorCalls
        get() = HerConnectorCalls { method, params ->
            synchronized(this) {
                calls += method to params
                answers[method] ?: j()
            }
        }

    val methods: List<String> get() = synchronized(this) { calls.map { it.first } }
}

class ConnectorsTest {
    @Test fun aConnectorIsReadAsHerListsIt() {
        val icon = "data:image/png;base64," + Base64.getEncoder().encodeToString(byteArrayOf(1, 2, 3))
        val c = HerConnector.of(view("github", tools = 26, auth = "credential").with("icon", icon))!!
        assertEquals("github", c.name)
        assertTrue(c.enabled)
        assertFalse(c.command)
        assertEquals(HerConnector.Auth.CREDENTIAL, c.auth)
        assertEquals(HerConnector.State.OK, c.state)
        assertEquals(26, c.tools)
        assertEquals(Bytes(byteArrayOf(1, 2, 3)), c.icon)
        assertEquals(Instant.parse("2026-11-15T09:12:00Z"), c.checkedAt)
        assertTrue(HerConnector.of(view("pw", transport = "stdio"))!!.command, "started as a command")
        assertNull(HerConnector.of(j("layer" to "user")), "no name, no connector")
        assertEquals("octocat", HerConnector.of(view("github", auth = "oauth", authState = "logged_in").with("account", "octocat"))!!.account, "the account signed in to")
        assertNull(HerConnector.of(view("github", auth = "oauth", authState = "logged_in"))!!.account, "none when her doesn't know it")
    }

    @Test fun eachRowSaysWhatTheConnectorIsUpTo() {
        assertEquals(HerConnectorLook.Ok(26), herConnectorLook(HerConnector.of(view("a", tools = 26))!!))
        assertEquals(HerConnectorLook.Off, herConnectorLook(HerConnector.of(view("a", enabled = false))!!))
        assertEquals(HerConnectorLook.Checking, herConnectorLook(HerConnector.of(view("a"))!!, checking = true))
        assertEquals(HerConnectorLook.Failed("timed out"), herConnectorLook(HerConnector.of(view("a", state = "failed"))!!))
        assertEquals(HerConnectorLook.NeedsLogin, herConnectorLook(HerConnector.of(view("a", state = "needs_login", auth = "oauth", authState = "needs_login"))!!))
        assertEquals(HerConnectorLook.Unknown, herConnectorLook(HerConnector.of(view("a", state = "unknown"))!!))
        // A curated one not signed in needs the owner whatever else holds.
        assertEquals(HerConnectorLook.NeedsLogin, herConnectorLook(HerConnector.of(view("feishu", enabled = false, connector = "feishu"))!!))
        assertEquals(HerConnectorLook.Ok(3), herConnectorLook(HerConnector.of(view("feishu", authState = "logged_in", connector = "feishu"))!!))
        assertTrue(HerConnectorLook.NeedsLogin.needsOwner)
        assertTrue(HerConnectorLook.Failed(null).needsOwner)
        assertFalse(HerConnectorLook.Off.needsOwner)
    }

    @Test fun aSwitchWritesOnlyTheOwnersFile() = runBlocking {
        val r = Recorder()
        r.calls_.setEnabled(HerConnector.of(view("github"))!!, false)
        r.calls_.setEnabled(HerConnector.of(view("github", enabled = false, disabledBy = "user"))!!, true)
        r.calls_.setEnabled(HerConnector.of(view("github", enabled = false, disabledBy = "user_project"))!!, true)
        val edits = r.calls.map { it.second["edits"][0] }
        assertTrue(r.calls.all { it.first == "config/write" && it.second["layer"] == JSON.Str("user") })
        assertEquals(List(3) { "mcp_servers.github.enabled" }, edits.map { it["key_path"].string })
        assertEquals(listOf(JSON.Bool(false), JSON.Null, JSON.Bool(true)), edits.map { it["value"] }, "off; on takes `false` out; on over another file says so")
    }

    @Test fun removingTakesTheConnectorOutAndSignsACuratedOneOut() = runBlocking {
        val r = Recorder()
        r.calls_.remove(HerConnector.of(view("my server"))!!)
        assertEquals(listOf("config/write"), r.methods)
        assertEquals(j("key_path" to "mcp_servers.\"my server\"", "value" to null, "merge" to "replace"), r.calls[0].second["edits"][0])
        val c = Recorder()
        c.calls_.remove(HerConnector.of(view("feishu", connector = "feishu"))!!)
        assertEquals(listOf("mcp/logout", "config/write"), c.methods)
    }

    @Test fun addingSavesATokenBeforeWritingAndChecksOnce() = runBlocking {
        val r = Recorder()
        r.answers["mcp/check"] = j("server" to view("docs"), "tools" to a(j("name" to "search"), j("name" to "fetch", "description" to "Reads a page")))
        val tools = r.calls_.add("docs", "https://mcp.example.com/mcp", HerConnectorSignIn.Token("t-1"))
        assertEquals(listOf("search", "fetch"), tools?.map { it.name })
        assertEquals(listOf("credentials/set", "mcp/probe", "config/write", "mcp/check"), r.methods)
        assertEquals(j("name" to "mcp.docs", "value" to "t-1"), r.calls[0].second)
        val written = j("url" to "https://mcp.example.com/mcp", "headers" to j("Authorization" to "Bearer \${credential:mcp.docs}"))
        assertEquals(
            j("name" to "docs", "url" to "https://mcp.example.com/mcp", "headers" to j("Authorization" to "Bearer \${credential:mcp.docs}")),
            r.calls[1].second["server"],
            "tried as it would be written, before it is",
        )
        assertEquals(written, r.calls[2].second["edits"][0]["value"])
        assertFalse("t-1" in r.calls[2].second.encoded(), "the token itself is never written")
    }

    @Test fun aTokenTheServerRefusesLeavesNothingBehind() = runBlocking {
        val r = Recorder()
        r.answers["mcp/probe"] = j("suggested" to j("auth" to "token"), "error" to "the server refused the token (HTTP 401)")
        assertFailsWith<HerSignInRefusal> { r.calls_.add("docs", "https://mcp.example.com/mcp", HerConnectorSignIn.Token("wrong")) }
        assertEquals(listOf("credentials/set", "mcp/probe", "credentials/delete"), r.methods, "nothing is written, and the token is forgotten")
        assertEquals(j("name" to "mcp.docs"), r.calls[2].second)
    }

    @Test fun anAccountIsSignedInToBeforeItIsWritten() = runBlocking {
        val r = Recorder()
        val signedIn = Recorder()
        val tools = r.calls_.add("linear", "https://mcp.linear.app/mcp", HerConnectorSignIn.OAuth) { server ->
            runCatching { signedIn.calls_.call("sign-in", server) }
            HerSignInEnd.Connected(null)
        }
        assertEquals(emptyList(), tools)
        assertEquals(j("url" to "https://mcp.linear.app/mcp", "auth" to "oauth", "name" to "linear"), signedIn.calls[0].second, "the server, named, goes to mcp/login")
        assertEquals(listOf("config/write", "mcp/check"), r.methods)
        assertEquals(j("url" to "https://mcp.linear.app/mcp", "auth" to "oauth"), r.calls[0].second["edits"][0]["value"])

        val cancelled = Recorder()
        val none = cancelled.calls_.add("linear", "https://mcp.linear.app/mcp", HerConnectorSignIn.OAuth) { HerSignInEnd.Cancelled }
        assertNull(none)
        assertTrue(cancelled.calls.isEmpty(), "cancelled: nothing is written")
        val refused = Recorder()
        assertFailsWith<HerSignInRefusal> {
            refused.calls_.add("linear", "https://mcp.linear.app/mcp", HerConnectorSignIn.OAuth) { HerSignInEnd.Failed("access_denied") }
        }
        assertTrue(refused.calls.isEmpty())
    }

    @Test fun aProbeSaysHowToSignIn() {
        val p = HerConnectorProbe.of(
            j("kind" to "remote", "steps" to a(), "auth" to j("required" to true), "suggested" to j("auth" to "oauth", "client" to "own"), "tools" to a(j("name" to "echo")), "error" to null),
        )
        assertEquals(HerConnectorProbe.Auth.OAUTH, p.auth)
        assertTrue(p.requiresAuth)
        assertTrue(p.ownClient)
        assertEquals(listOf("echo"), p.tools.map { it.name })
        assertNull(p.error)
        assertEquals("connection refused", HerConnectorProbe.of(j("suggested" to j("auth" to "none"), "error" to "connection refused")).error)
    }

    @Test fun connectingGoesByWhatHerFound() {
        fun way(suggested: JSON) = HerConnectWay.of(HerConnectorProbe.of(j("suggested" to suggested)))
        assertEquals(HerConnectWay.Open, way(j("auth" to "none")), "nothing to sign in to")
        assertEquals(HerConnectWay.Account, way(j("auth" to "oauth", "client" to "metadata_document")), "an account her can sign in to as she is")
        assertEquals(HerConnectWay.Account, way(j("auth" to "oauth", "client" to "builtin")))
        assertEquals(HerConnectWay.Account, way(j("auth" to "oauth", "client" to "registration")))
        assertEquals(HerConnectWay.Token(HerConnectWay.TokenReason.REGISTERED_APPS_ONLY), way(j("auth" to "oauth", "client" to "own")), "an account only for apps registered there")
        assertEquals(HerConnectWay.Token(HerConnectWay.TokenReason.NO_ACCOUNT_SIGN_IN), way(j("auth" to "token")))
    }

    @Test fun aConnectorAddedByItsAddressIsNamedFromIt() {
        assertEquals("linear", herNewConnectorName("https://mcp.linear.app/mcp", emptySet()))
        assertEquals("linear-2", herNewConnectorName("https://mcp.linear.app/mcp", setOf("linear")))
        assertEquals("linear-3", herNewConnectorName("https://mcp.linear.app/mcp", setOf("linear", "linear-2")))
        assertEquals("server", herNewConnectorName("http://127.0.0.1:8080/mcp", emptySet()), "an address by number names nothing")
        val long = "a".repeat(32)
        val second = herNewConnectorName("https://$long.com/mcp", setOf(long))
        assertEquals("a".repeat(30) + "-2", second)
        assertTrue(herValidConnectorName(second))
    }

    @Test fun aNameIsSuggestedFromTheAddress() {
        assertEquals("linear", herSuggestedConnectorName("https://mcp.linear.app/mcp"))
        assertEquals("sentry", herSuggestedConnectorName("https://mcp.sentry.dev/mcp"))
        assertEquals("githubcopilot", herSuggestedConnectorName("https://api.githubcopilot.com/mcp/"))
        assertEquals("example", herSuggestedConnectorName("https://Docs.Example.com/mcp"))
        assertEquals("", herSuggestedConnectorName("http://127.0.0.1:8080/mcp"), "an address by number names nothing")
        assertEquals("", herSuggestedConnectorName("ftp://files.example.com"))
        assertEquals("", herSuggestedConnectorName("not an address"))
        assertTrue(herValidConnectorName("linear") && herValidConnectorName("my_server-2"))
        assertFalse(herValidConnectorName("") || herValidConnectorName("a b") || herValidConnectorName("a".repeat(33)))
    }
}
