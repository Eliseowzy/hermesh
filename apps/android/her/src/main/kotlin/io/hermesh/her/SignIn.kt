package io.hermesh.her

import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.NonCancellable
import kotlinx.coroutines.currentCoroutineContext
import kotlinx.coroutines.delay
import kotlinx.coroutines.ensureActive
import kotlinx.coroutines.isActive
import kotlinx.coroutines.withContext
import java.net.URI
import kotlin.time.Duration
import kotlin.time.Duration.Companion.seconds

// Signing in for an environment's Her from the phone (docs/her-server.md §5.4): to ChatGPT, or to a connector a
// secure card connects, as the Mac app does (apps/desktop/src/shared/herSignin.ts). This phone's core catches the
// browser's redirect on 127.0.0.1 (the console's device-side `signin` routes, internal/owner/her_console.go); her on
// the machine makes the authorization request and keeps the PKCE verifier; the browser opens it; what the redirect
// carried goes back to her, who exchanges it and keeps the tokens there. Nothing of it stays on the phone.

/** The catcher on this device's core: a redirect it catches once, and what it caught. */
class HerCatcher(
    /** Starts a catcher for a redirect to `path`: its id, and the redirect_uri to give her. */
    val start: suspend (path: String) -> Pair<String, String>,
    /**
     * What it caught: one request, which waits a while and says {"pending": true} when nothing came yet. It throws
     * HerSignInRefusal when the catcher says no, any other error for one lost on the way (asked again).
     */
    val poll: suspend (id: String) -> JSON,
)

/** The catcher refused (its JSON's `error`, or its text). */
class HerSignInRefusal(override val message: String) : Exception(message)

class HerSignInDeps(
    val catcher: HerCatcher,
    /** A request to her on the environment, on a connection of its own: its result, or her's error thrown. */
    val call: suspend (method: String, params: JSON) -> JSON,
    /** Shows the authorization page. */
    val open: suspend (URI) -> Unit,
    /** The catcher has what the browser brought back: the page has done its part, and can go. */
    val caught: suspend () -> Unit = {},
    /** How long to wait before asking the catcher again after a request failed on the way. */
    val retry: Duration = 1.seconds,
)

private fun uriOrNull(s: String?): URI? = s?.let { runCatching { URI(it) }.getOrNull() }

/** Signs in to ChatGPT for the environment; only an https page goes to the browser. Cancelling cancels her's side too. */
suspend fun herSignInChatGPT(d: HerSignInDeps): HerSignInEnd {
    fun ended(s: JSON): HerSignInEnd = when (s["state"].string) {
        "connected" -> HerSignInEnd.Connected(s["account"].text)
        "cancelled" -> HerSignInEnd.Cancelled
        else -> HerSignInEnd.Failed(s["message"].string ?: "")
    }
    return signIn(
        d, "/auth/callback", page = { it.scheme == "https" },
        start = { redirect ->
            val s = d.call("chatgpt/login", JSON.obj("redirect_uri" to redirect))
            val url = uriOrNull(s["authorize_url"].string)
            val login = s["login_id"].string
            if (url == null || login == null) Started.Ended(HerSignInEnd.Failed(s["message"].string ?: "")) else Started.Begun(url, login)
        },
        // ChatGPT names the client it registered in the redirect of a first sign-in.
        complete = { login, got ->
            ended(d.call("chatgpt/complete", JSON.obj("login_id" to login, "code" to got["code"], "state" to got["state"], "client_id" to got["client_id"])))
        },
        cancel = { login -> runCatching { d.call("chatgpt/cancel", JSON.obj("login_id" to login)) } },
    )
}

/**
 * Signs in to the environment's connector `name`: one in her's configuration already (a card's ops added it, or the
 * connectors page), or, with `server`, one about to be added, whose sign-in her saves first. The page is an https one,
 * or http on loopback, as her lets a connector be addressed.
 */
suspend fun herSignInConnector(d: HerSignInDeps, name: String, server: JSON? = null): HerSignInEnd = signIn(
    d, "/callback", page = ::herConnectorPage,
    start = { redirect ->
        val params = JSON.obj("name" to name, "redirect_uri" to redirect).let { if (server != null) JSON.Obj(it.obj!! + ("server" to server)) else it }
        val r = d.call("mcp/login", params)
        val url = uriOrNull(r["authorize_url"].string)
        val login = r["login_id"].string
        if (url == null || login == null) Started.Ended(HerSignInEnd.Failed(r["message"].string ?: "")) else Started.Begun(url, login)
    },
    complete = { login, got ->
        d.call("mcp/login_complete", JSON.obj("login_id" to login, "code" to got["code"], "state" to got["state"], "iss" to got["iss"]))
        HerSignInEnd.Connected(null)
    },
    // Not added yet: signing out ends the sign-in and forgets what it saved.
    cancel = { runCatching { d.call(if (server == null) "mcp/login_cancel" else "mcp/logout", JSON.obj("name" to name)) } },
)

/** Where a connector's sign-in may send the browser. */
fun herConnectorPage(url: URI): Boolean =
    url.scheme == "https" || (url.scheme == "http" && (url.host ?: "").removeSurrounding("[", "]") in setOf("127.0.0.1", "localhost", "::1"))

private sealed class Started {
    data class Begun(val url: URI, val login: String) : Started()
    data class Ended(val end: HerSignInEnd) : Started()
}

/**
 * A sign-in that ends on this device: once her has the tokens, or with why not. The provider's refusal, a failure on
 * the way, or cancelling cancels her's side too.
 */
private suspend fun signIn(
    d: HerSignInDeps,
    path: String,
    page: (URI) -> Boolean,
    start: suspend (String) -> Started,
    complete: suspend (String, JSON) -> HerSignInEnd,
    cancel: suspend (String) -> Unit,
): HerSignInEnd {
    var login: String? = null
    var completed: HerSignInEnd? = null
    try {
        val (catcherID, redirectURI) = d.catcher.start(path)
        val (url, id) = when (val s = start(redirectURI)) {
            is Started.Ended -> return s.end
            is Started.Begun -> s.url to s.login
        }
        login = id
        if (!page(url)) throw HerSignInRefusal("not a page to open: $url")
        currentCoroutineContext().ensureActive()
        d.open(url)
        val got = caught(d, catcherID)
        d.caught()
        got["error"].string?.let { error ->
            withContext(NonCancellable) { cancel(id) }
            return HerSignInEnd.Failed(got["error_description"].text ?: error)
        }
        // From here her takes the code, whether or not this is cancelled now (the owner closing a browser that has
        // done its part): stopping half way would leave her signed in and this side saying it was not.
        withContext(NonCancellable) { completed = complete(id, got) }
        return completed!!
    } catch (e: Throwable) {
        // Her took the code: what she answered stands, whatever happened to this side since.
        completed?.let { return it }
        login?.let { withContext(NonCancellable) { cancel(it) } }
        if (e is CancellationException || !currentCoroutineContext().isActive) return HerSignInEnd.Cancelled
        return HerSignInEnd.Failed(e.message ?: e.toString())
    }
}

/** What the catcher caught, once it has; a request lost on the way is asked again. */
private suspend fun caught(d: HerSignInDeps, id: String): JSON {
    while (true) {
        currentCoroutineContext().ensureActive()
        val body = try {
            d.catcher.poll(id)
        } catch (e: HerSignInRefusal) {
            throw e
        } catch (e: CancellationException) {
            throw e
        } catch (_: Throwable) {
            currentCoroutineContext().ensureActive()
            delay(d.retry)
            continue
        }
        if (body["pending"].bool != true) return body
    }
}
