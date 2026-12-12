package io.hermesh.android.her

import android.graphics.BitmapFactory
import android.util.Base64
import android.util.Log
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import androidx.compose.ui.graphics.ImageBitmap
import androidx.compose.ui.graphics.asImageBitmap
import com.google.protobuf.ByteString
import hermesh.her.v1.Her
import hermesh.local.v1.Local
import io.hermesh.android.AppAPI
import io.hermesh.android.AppLocale
import io.hermesh.android.AppModel
import io.hermesh.android.AppPrefs
import io.hermesh.android.Expectation
import io.hermesh.android.Haptic
import io.hermesh.android.HermeshApp
import io.hermesh.android.QuoteDraft
import io.hermesh.android.adding
import io.hermesh.android.quotesSendAlone
import io.hermesh.her.HerBot
import io.hermesh.her.HerCard
import io.hermesh.her.HerCardStatus
import io.hermesh.her.HerCatcher
import io.hermesh.her.HerConnection
import io.hermesh.her.HerConnectionEvent
import io.hermesh.her.HerFile
import io.hermesh.her.HerImage
import io.hermesh.her.HerItem
import io.hermesh.her.HerKept
import io.hermesh.her.HerLiveFrame
import io.hermesh.her.HerLocal
import io.hermesh.her.HerModels
import io.hermesh.her.HerOnboarding
import io.hermesh.her.HerOutgoing
import io.hermesh.her.HerProgressGroup
import io.hermesh.her.HerRPCError
import io.hermesh.her.HerReply
import io.hermesh.her.HerSession
import io.hermesh.her.HerSignInDeps
import io.hermesh.her.HerSignInEnd
import io.hermesh.her.HerSignInRefusal
import io.hermesh.her.HerUserContent
import io.hermesh.her.JSON
import io.hermesh.her.baseName
import io.hermesh.her.herAgentHistoryCursor
import io.hermesh.her.herAgentsToRead
import io.hermesh.her.herChat
import io.hermesh.her.herKept
import io.hermesh.her.herPendingApproval
import io.hermesh.her.herProgress
import io.hermesh.her.herReturned
import io.hermesh.her.herReturnedReplies
import io.hermesh.her.herSignInChatGPT
import io.hermesh.her.herSignInConnector
import io.hermesh.her.herStillSending
import io.hermesh.her.mergeBots
import io.hermesh.her.proto
import io.hermesh.kit.APIError
import io.hermesh.kit.L
import io.hermesh.kit.LocalAPI
import io.hermesh.kit.SigningPreview
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.CompletableDeferred
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Job
import kotlinx.coroutines.async
import kotlinx.coroutines.awaitCancellation
import kotlinx.coroutines.currentCoroutineContext
import kotlinx.coroutines.delay
import kotlinx.coroutines.flow.Flow
import kotlinx.coroutines.isActive
import kotlinx.coroutines.launch
import kotlinx.coroutines.withTimeoutOrNull
import java.io.File
import java.net.URI
import java.net.URLEncoder
import java.time.Instant
import java.util.UUID
import kotlin.math.max
import kotlin.math.min

private const val TAG = "hermesh.connectivity"

/** A setup failure or the end of what a connection's stream is followed for: leaves the collection. */
private object Stop : Exception() {
    private fun readResolve(): Any = Stop
}

/**
 * One environment's Her, as the page shows it: the environment's connection (her's assistants and models), the
 * conversation's (bots/open, then its events), what this phone keeps of both, the messages waiting here for the
 * machine, the onboarding and the sign-ins. Connections are open only while the page shows the environment; the menu's
 * count comes from Watch.
 */
class HerChat(val machineID: String, val conversation: String?, private val model: AppModel) {
    val scope: CoroutineScope get() = model.scope

    var bots by mutableStateOf<List<HerBot>>(emptyList())

    /** Latest frame received for an active remote headless Live View session (`browser/live_frame`). */
    var liveFrame by mutableStateOf<HerLiveFrame?>(null)
    var models by mutableStateOf(HerModels.none)

    /** The conversation as her sends it, while it has been opened. */
    var live by mutableStateOf<HerSession?>(null)

    /** What this phone keeps of Her, until her answers and while the machine is offline. */
    var kept by mutableStateOf<HerKept?>(null)

    /** her can't open the conversation: no model works in the environment. */
    var noModel by mutableStateOf(false)
    var waiting by mutableStateOf<List<Local.HerWaiting>>(emptyList())
    var flow by mutableStateOf<HerOnboarding?>(null)

    /** Secure cards answered on this phone, by card id. */
    var answered by mutableStateOf<Map<String, HerCardStatus>>(emptyMap())

    /** The connector sign-ins this phone runs, by card id. */
    var signingIn by mutableStateOf<Map<String, Job>>(emptyMap())

    /** The cards whose sign-in started since this phone answered them: the browser opens once for each answer. */
    val signInStarted = HashSet<String>()

    /** Pictures Her sent, read from the machine, by path; a null value for one that can't be shown. */
    var pictures by mutableStateOf<Map<String, ImageBitmap?>>(emptyMap())
        private set

    private var _draft by mutableStateOf(HerDraft())

    /** What the owner wrote and has not sent. */
    var draft: HerDraft
        get() = _draft
        set(v) {
            val old = _draft
            _draft = v
            if (v.quotes == old.quotes) return
            val marks = LinkedHashMap<String, MutableList<String>>()
            for (q in v.quotes) if (q.mark) marks.getOrPut(q.ref) { mutableListOf() } += q.text
            if (marks != markedWords) markedWords = marks
        }

    /**
     * Words the owner marked in each message, by its key, waiting to be sent (docs/message-select-reply.md §4.1): kept
     * apart from the draft, so typing lays out no message again.
     */
    var markedWords by mutableStateOf<Map<String, List<String>>>(emptyMap())
        private set

    /** A quote's words brought into view from it, a moment. */
    var quoteFlash by mutableStateOf<HerQuoteFlash?>(null)

    /** The mark whose sheet is open: what to say about the words. */
    var marking by mutableStateOf<QuoteDraft?>(null)
    var aiConsentPrompt by mutableStateOf<HerAIConsentPrompt?>(null)

    /** The composer is to take the keyboard: something put words in it for the owner to finish. */
    var wantsFocus by mutableStateOf(false)

    /** The routine's run whose message the conversation is to bring into view, and mark. */
    var revealRun by mutableStateOf<String?>(null)

    /** The message one replied to, which the conversation is to bring into view and mark (docs/her-reply.md). */
    var revealMessage by mutableStateOf<String?>(null)

    /** Moves each time the owner says something here: the conversation goes to its end. */
    var spoken by mutableStateOf(0)
        private set

    /** What was sent and HerSend has not answered for, or refused (docs/her-sending.md §5.2). */
    var sending by mutableStateOf<List<HerOutgoing>>(emptyList())
        private set
    private val outgoing = HashMap<String, HerDraft>()

    /** The conversation's connection is opening again after it was open: a reply may take a moment. */
    var reconnecting by mutableStateOf(false)
        private set

    /** When the current conversation connection attempt started; null once open. */
    var convConnectingSince by mutableStateOf<Instant?>(null)
        private set

    /** Consecutive failed conversation connection attempts since last connected. */
    var convRetries by mutableStateOf(0)
        private set

    /** When the next automatic reconnect attempt is scheduled while backing off. */
    var nextRetryAt by mutableStateOf<Instant?>(null)
        private set
    var envError by mutableStateOf<String?>(null)
        private set
    var convError by mutableStateOf<String?>(null)
        private set

    /** True while the app is in the background and streams are intentionally paused. */
    var paused by mutableStateOf(false)
        private set

    /** Earlier history is being read. */
    var paging by mutableStateOf(false)
        private set

    /** The sub-agents whose earlier history is being read. */
    var agentPaging by mutableStateOf<Set<String>>(emptySet())
        private set

    /** Moves when her says a connector changed (mcp/changed): the connectors pages read them again. */
    var connectorsChanged by mutableStateOf(0)
        private set

    /** Moves when her says her settings, skills or models changed: the pages that show them read them again. */
    var settingsChanged by mutableStateOf(0)
        private set

    /** The connections are open. */
    var envUp by mutableStateOf(false)
        private set
    var convUp by mutableStateOf(false)
        private set

    private var env: HerConnection? = null
    private var conv: HerConnection? = null
    private var holders = 0
    private var following: Following? = null
    private var envTask: Job? = null
    private var convTask: Job? = null
    private var letGo: Job? = null
    private val retryWaits = HashMap<String, CompletableDeferred<Unit>>()
    private var retryGen = 0

    /** Server-issued hub epoch paired with live's lastSeq for incremental `bots/open`. */
    private var resumeEpoch: String? = null
    private var progressMemo: Pair<ProgressKey, List<HerProgressGroup>>? = null
    private var chatGPT: Job? = null

    val isMainConversation: Boolean get() = conversation == null

    /** Her: the environment's default assistant, as her lists it, else (for her main conversation) as this phone keeps it. */
    val bot: HerBot? get() = bots.firstOrNull { it.isDefault } ?: if (isMainConversation) kept?.bot else null

    /** The conversation shown: her's live stream, or (for her main conversation) a newer kept snapshot. */
    val session: HerSession?
        get() {
            val l = live ?: return if (isMainConversation) kept?.session else null
            val k = kept?.session
            if (isMainConversation && !convUp && k != null && k.sessionID == l.sessionID && k.lastSeq > l.lastSeq) return k
            return l
        }

    private val api: AppAPI? get() = model.api

    /** A demo can only open its in-memory transport; it never falls back to the core. */
    private val transport: HerLocal?
        get() {
            val a = api ?: return null
            a.demo?.let { return it.herReview }
            return a.live?.let { HerTunnel(it) }
        }

    private val name: String get() = model.machineName(machineID)

    private fun report(e: Throwable) = model.show((e as? APIError)?.message ?: e.message ?: e.toString())

    private val notConnected: APIError get() = APIError("unavailable", L("Can’t reach %@ right now", name))

    fun notePermissionMode(mode: String) {
        live = live?.copy(permissionMode = mode)
        kept = kept?.let { k -> k.copy(session = k.session?.copy(permissionMode = mode)) }
    }

    // Connections

    fun stop() {
        envTask?.cancel(); convTask?.cancel(); letGo?.cancel()
        envTask = null; convTask = null
        env = null; conv = null
        envUp = false; convUp = false
        convConnectingSince = null; nextRetryAt = null
        wakeRetry()
        signingIn.values.forEach { it.cancel() }
    }

    /** Cancels active streams on entering the background, keeping `following` so `resume()` reopens them. */
    fun pause() {
        paused = true
        envTask?.cancel(); convTask?.cancel(); letGo?.cancel()
        envTask = null; convTask = null
        env = null; conv = null
        envUp = false; convUp = false
        reconnecting = false
        convConnectingSince = null
        nextRetryAt = null
        wakeRetry()
    }

    /** Reopens streams after returning to the front, resetting retry backoff. */
    fun resume() {
        val wasPaused = paused
        paused = false
        convRetries = 0
        nextRetryAt = null
        wakeRetry()
        if (live == null) scope.launch { loadKept() }
        val f = following
        if (holders <= 0 || f == null) return
        if (wasPaused || (f.running && envTask == null) || (f.running && f.bot != null && convTask == null)) startStreams(f)
    }

    /** Forces an immediate teardown and fresh open of active Her streams. */
    fun reconnectNow() {
        paused = false
        envTask?.cancel(); convTask?.cancel(); letGo?.cancel()
        envTask = null; convTask = null
        env = null; conv = null
        envUp = false; convUp = false
        convRetries = 0; nextRetryAt = null
        envError = null; convError = null
        wakeRetry()
        val f = following
        if (holders <= 0 || f == null) return
        startStreams(f)
    }

    /** Wakes any backoff currently waiting to retry, without disturbing live streams. */
    fun wakeRetry() {
        retryGen += 1
        nextRetryAt = null
        retryWaits.values.forEach { it.complete(Unit) }
        retryWaits.clear()
        if (live == null) scope.launch { loadKept() }
    }

    /**
     * After a connection ended: again in 1 s, then up to every 30 s while it keeps failing. True if woken early (the
     * caller then resets its backoff).
     */
    private suspend fun backoff(failures: Int, forConv: Boolean = false): Boolean {
        val gen = retryGen
        val id = UUID.randomUUID().toString()
        val seconds = min(30, 1 shl min(5, max(0, failures - 1)))
        if (forConv) {
            convRetries = failures
            nextRetryAt = Instant.now().plusSeconds(seconds.toLong())
        }
        val wake = CompletableDeferred<Unit>()
        retryWaits[id] = wake
        try {
            withTimeoutOrNull(seconds * 1000L) { wake.await() }
        } finally {
            retryWaits.remove(id)
            if (forConv) nextRetryAt = null
        }
        return retryGen != gen
    }

    /** What the connections follow: they open again when it changes. */
    data class Following(
        val bot: String?,
        val session: String?,
        val conversation: String?,
        /** The machine is reached and her runs there. */
        val running: Boolean,
        val modelReady: Boolean,
    )

    /**
     * Holds the connections open for a page that shows this environment, until the caller is cancelled. Pages of Her's
     * hold them one after another, so they stay as the owner goes from one to the next, and close a moment after the
     * last one let go.
     */
    suspend fun hold(f: Following) {
        holders += 1
        letGo?.cancel()
        follow(f)
        try {
            awaitCancellation()
        } finally {
            holders -= 1
            if (holders == 0) {
                letGo = scope.launch {
                    delay(1000)
                    if (holders != 0) return@launch
                    envTask?.cancel()
                    convTask?.cancel()
                    envTask = null
                    convTask = null
                    following = null
                }
            }
        }
    }

    private fun startStreams(f: Following) {
        if (f.running && envTask == null) envTask = scope.launch { followEnvironment() }
        val b = f.bot
        if (f.running && b != null && convTask == null) convTask = scope.launch { followConversation(b) }
    }

    private fun follow(f: Following) {
        if (paused) {
            following = f
            return
        }
        if (envTask == null || f.running != following?.running) {
            envTask?.cancel()
            envTask = null
            if (f.running) envTask = scope.launch { followEnvironment() }
        }
        // Another Her (her data erased, Her on again): what was said was to the one before, and this phone's copy was
        // of hers too. Until the new one's conversation opens, it shows nothing.
        val was = following?.bot
        if (was != null && f.bot != null && was != f.bot) {
            live = null
            resumeEpoch = null
            if (kept?.bot?.id != f.bot) kept = null
        }
        // A model connected opens the conversation her refused for want of one; otherwise what the machine says of its
        // models changes nothing on an open conversation (docs/her-sending.md §5.4).
        val reopen = f.copy(modelReady = following?.modelReady ?: f.modelReady)
        if (convTask == null || reopen != following || (f.modelReady != following?.modelReady && noModel)) {
            convTask?.cancel()
            convTask = null
            if (f.running && f.bot != null) convTask = scope.launch { followConversation(f.bot) }
        }
        following = f
    }

    private suspend fun alive() = currentCoroutineContext().isActive && !paused

    /**
     * The environment's connection, until cancelled: her's assistants and models as she pushes them; one that ends opens
     * again after a while.
     */
    suspend fun followEnvironment() {
        val transport = transport ?: return
        var failures = 0
        while (alive()) {
            val started = System.nanoTime()
            val c = HerConnection(transport, machineID)
            var didOpen = false
            var setupFailed = false
            var streamFailed = false
            try {
                c.open(listOf("bots/subscribe" to JSON.obj(), "models/list" to JSON.obj())).collect { e ->
                    when (e) {
                        is HerConnectionEvent.Opened -> {
                            val first = e.responses.firstOrNull()
                            val listed = first?.getOrNull()
                            if (listed == null) {
                                setupFailed = true
                                first?.exceptionOrNull()?.let { envError = it.message }
                                throw Stop
                            }
                            didOpen = true
                            failures = 0
                            envError = null
                            bots = (listed["bots"].array ?: emptyList()).mapNotNull(HerBot::of)
                            e.responses.getOrNull(1)?.getOrNull()?.let { models = HerModels.of(it) }
                            env = c
                            envUp = true
                            Log.i(TAG, "her.env.open machine=$machineID open_ms=${(System.nanoTime() - started) / 1_000_000}")
                        }
                        is HerConnectionEvent.Notification -> when (e.method) {
                            "bots/changed" -> bots = mergeBots(bots, e.params)
                            "models/changed" -> {
                                settingsChanged += 1
                                scope.launch { runCatching { c.call("models/list") }.getOrNull()?.let { models = HerModels.of(it) } }
                            }
                            "mcp/changed" -> connectorsChanged += 1
                            "config/changed", "skills/changed", "browser/changed" -> settingsChanged += 1
                            "browser/live_frame" -> HerLiveFrame.of(e.params)?.let { liveFrame = it }
                        }
                    }
                }
            } catch (_: Stop) {
            } catch (ce: CancellationException) {
                if (env === c) { env = null; envUp = false }
                throw ce
            } catch (t: Throwable) {
                streamFailed = true
                if (alive()) {
                    val msg = (t as? APIError)?.message ?: t.message ?: t.toString()
                    envError = msg
                    Log.w(TAG, "her.env.error machine=$machineID opened=$didOpen after_ms=${(System.nanoTime() - started) / 1_000_000} err=$msg")
                }
            }
            if (env === c) { env = null; envUp = false }
            if (!alive()) break
            if (didOpen && !streamFailed && !setupFailed) {
                failures = 0
                continue
            }
            failures += 1
            if (backoff(failures)) failures = 0
        }
    }

    suspend fun startLiveBrowser(sessionID: String, tab: String?): Pair<String, String> {
        val c = env ?: throw APIError("unavailable", "Not connected to environment.")
        val p = mutableMapOf<String, Any?>("session_id" to sessionID, "max_width" to 960, "max_height" to 1280, "quality" to 70)
        if (tab != null) p["tab"] = tab
        liveFrame = null
        val res = c.call("browser/live_start", JSON.of(p))
        return (res["tab"].string ?: tab ?: "1") to (res["url"].string ?: "")
    }

    suspend fun sendLiveInput(sessionID: String, tab: String?, event: JSON) {
        val c = env ?: return
        val p = mutableMapOf<String, Any?>("session_id" to sessionID, "event" to event)
        if (tab != null) p["tab"] = tab
        runCatching { c.call("browser/live_input", JSON.of(p)) }
    }

    suspend fun stopLiveBrowser(sessionID: String, tab: String?) {
        val c = env ?: return
        val p = mutableMapOf<String, Any?>("session_id" to sessionID)
        if (tab != null) p["tab"] = tab
        runCatching { c.call("browser/live_stop", JSON.of(p)) }
        liveFrame = null
    }

    /**
     * The conversation's connection, until cancelled: opened with bots/open in its setup, so the snapshot comes ahead of
     * its events, which never carry words as they are written.
     */
    suspend fun followConversation(botID: String) {
        val transport = transport ?: return
        if (conversation == "") return
        var failures = 0
        while (alive()) {
            val started = System.nanoTime()
            if (convConnectingSince == null) convConnectingSince = Instant.now()
            val c = HerConnection(transport, machineID)
            var opened: String? = null
            var setupRefused = false
            var streamFailed = false
            // Its last items, earlier ones read as it is scrolled up (earlier()). Reconnecting to the same live
            // conversation passes (session_id, resume_epoch, after_seq) so her sends only missed events.
            val open = linkedMapOf<String, Any?>(
                "bot_id" to botID,
                "events" to JSON.obj("exclude" to listOf("text_delta", "thinking_delta", "tool_call_delta", "tool_progress")),
            )
            if (!conversation.isNullOrEmpty()) open["conversation"] = conversation
            open["history_limit"] = testWindow ?: INITIAL_HISTORY_LIMIT
            val existing = live
            val epoch = resumeEpoch
            if (existing != null && !epoch.isNullOrEmpty()) {
                open["session_id"] = existing.sessionID
                open["resume_epoch"] = epoch
                open["after_seq"] = existing.lastSeq
            }
            try {
                c.open(listOf("bots/open" to JSON.of(open))).collect { e ->
                    when (e) {
                        is HerConnectionEvent.Opened -> {
                            val r = e.responses.firstOrNull() ?: throw Stop
                            val s = r.getOrNull()
                            if (s != null) {
                                failures = 0
                                convRetries = 0
                                convError = null
                                convConnectingSince = null
                                nextRetryAt = null
                                opened = s["session_id"].string
                                s["resume_epoch"].string?.takeIf { it.isNotEmpty() }?.let { resumeEpoch = it }
                                val incremental = s["incremental"].bool == true && opened == live?.sessionID
                                if (incremental) {
                                    val was = live
                                    var next = live
                                    for (ev in s["events"].array ?: emptyList()) next = next?.applied(ev)
                                    val latest = s["last_seq"].int
                                    if (next != null && latest != null && latest > next.lastSeq) next = next.copy(lastSeq = latest)
                                    live = next
                                    feel(was, live)
                                } else {
                                    live = HerSession.snapshot(s["snapshot"])
                                }
                                noModel = false
                                conv = c
                                convUp = true
                                reconnecting = false
                                settle { true }
                                if (waiting.isNotEmpty()) scope.launch { refreshWaiting() }
                                Log.i(TAG, "her.conv.open machine=$machineID incremental=$incremental open_ms=${(System.nanoTime() - started) / 1_000_000}")
                            } else {
                                // Without a model, the page says so; deleted meanwhile, the list hears of it too. The
                                // connection stays until what it waits on changes.
                                val refused = r.exceptionOrNull()
                                setupRefused = true
                                convConnectingSince = null
                                val kind = (refused as? HerRPCError)?.kind
                                if (kind == "no_model") {
                                    noModel = true
                                } else if (kind != "bot_not_found" && refused != null) {
                                    convError = refused.message
                                    report(refused)
                                }
                            }
                        }
                        is HerConnectionEvent.Notification -> {
                            val p = e.params
                            if (e.method == "session/event" && p["session_id"].string == opened) {
                                val ev = p["event"]
                                // What a task that ended early hands back goes back into the composer, once.
                                val fresh = (ev["seq"].int ?: 0) > (live?.lastSeq ?: Int.MAX_VALUE)
                                val back = if (fresh) herReturned(ev) else emptyList()
                                if (fresh && draft.quotes.isEmpty()) draft = draft.copy(quotes = herReturnedReplies(ev).map(::QuoteDraft))
                                val was = live
                                live = live?.applied(ev)
                                feel(was, live)
                                if (back.isNotEmpty()) draft = draft.copy(text = (back + draft.text).filter { it.isNotEmpty() }.joinToString("\n\n"))
                                settle()
                            } else if (e.method == "session/detached" && p["session_id"].string == opened) {
                                throw Stop
                            }
                        }
                    }
                }
            } catch (_: Stop) {
            } catch (ce: CancellationException) {
                if (conv === c) { conv = null; convUp = false; reconnecting = false }
                convConnectingSince = null
                throw ce
            } catch (t: Throwable) {
                streamFailed = true
                if (alive()) {
                    val msg = (t as? APIError)?.message ?: t.message ?: t.toString()
                    convError = msg
                    Log.w(TAG, "her.conv.error machine=$machineID opened=${opened != null} after_ms=${(System.nanoTime() - started) / 1_000_000} retries=${failures + 1} err=$msg")
                }
            }
            if (conv === c) { conv = null; convUp = false; reconnecting = alive() }
            if (!alive()) {
                convConnectingSince = null
                break
            }
            if (convConnectingSince == null) convConnectingSince = Instant.now()
            if (opened != null && !streamFailed && !setupRefused) {
                failures = 0
                convRetries = 0
                continue
            }
            failures += 1
            if (backoff(failures, forConv = true)) failures = 0
        }
    }

    /**
     * Reads the page of the conversation before what it shows (session/history), while there is more and her is up; one
     * at a time, and a page that comes after the conversation was opened again is dropped.
     */
    suspend fun earlier() {
        val conv = conv
        val s = live
        val cursor = s?.before
        if (paging || conv == null || !convUp || s == null || cursor == null) return
        paging = true
        try {
            var page: JSON? = null
            for (attempt in 0 until 3) {
                if (attempt > 0) delay(attempt * 1000L)
                if (this.conv !== conv || live?.sessionID != s.sessionID || live?.before != cursor) return
                val p = runCatching { conv.call("session/history", JSON.of(mapOf("session_id" to s.sessionID, "before" to cursor, "limit" to testWindow))) }.getOrNull()
                if (p != null) {
                    page = p
                    break
                }
            }
            if (page == null || live?.sessionID != s.sessionID || live?.before != cursor) return
            live = live?.copy()?.also { it.prepend(page) }
            for (id in live?.let(::herAgentsToRead) ?: emptyList()) earlier(agent = id)
        } finally {
            paging = false
        }
    }

    /** Reads the page of a sub-agent's own history before what its record shows (docs/her-team.md §15.4). */
    suspend fun earlier(agent: String) {
        val conv = conv
        val s = live
        val cursor = s?.agents?.firstOrNull { it.id == agent }?.let(::herAgentHistoryCursor)
        if (agent in agentPaging || conv == null || !convUp || s == null || cursor == null) return
        agentPaging = agentPaging + agent
        try {
            val page = runCatching { conv.call("session/history", JSON.of(mapOf("session_id" to s.sessionID, "before" to cursor, "limit" to testWindow))) }.getOrNull()
                ?: return
            if (live?.sessionID != s.sessionID || live?.agents?.firstOrNull { it.id == agent }?.view?.before != cursor) return
            live = live?.copy()?.also { it.prepend(page, agent) }
        } finally {
            agentPaging = agentPaging - agent
        }
    }

    private data class ProgressKey(val session: String, val seq: Int, val entries: Int, val agentEntries: Int)

    /** The work Her sent out (herProgress), worked out once for each state of the conversation. */
    val progress: List<HerProgressGroup>
        get() {
            val s = session ?: return emptyList()
            val key = ProgressKey(s.sessionID, s.lastSeq, s.entries.size, s.agents.sumOf { it.view.entries.size })
            progressMemo?.let { if (it.first == key) return it.second }
            val groups = herProgress(s)
            progressMemo = key to groups
            return groups
        }

    /** How many items her sends at a time, or a test's few (-HerHistoryLimit), so a short conversation is longer than they. */
    private val testWindow: Int? get() = AppPrefs.int("HerHistoryLimit").takeIf { it > 0 }

    /** A request on the environment's connection; fails while it is down. */
    suspend fun call(method: String, params: JSON = JSON.obj()): JSON {
        val env = env ?: throw notConnected
        return env.call(method, params)
    }

    /** An action on the conversation (session/op); whether it went. */
    suspend fun op(o: JSON): Boolean {
        val conv = conv
        val id = live?.sessionID
        if (conv == null || id == null) {
            report(notConnected)
            return false
        }
        return try {
            conv.call("session/op", JSON.obj("session_id" to id, "op" to o))
            true
        } catch (ce: CancellationException) {
            throw ce
        } catch (rpc: HerRPCError) {
            if (rpc.kind == "approval_not_pending" && (o["type"].string == "approval" || o["type"].string == "agent_approval")) return true
            report(rpc)
            false
        } catch (t: Throwable) {
            report(t)
            false
        }
    }

    /**
     * Brings a message of the conversation into view and marks it a moment: earlier history is read until the
     * conversation holds it, or there is none.
     */
    suspend fun reveal(message: String) {
        repeat(50) {
            val s = session
            if (s != null && herChat(s).any { it.key == message }) {
                revealMessage = message
                return
            }
            if (live?.before == null || !convUp) {
                revealMessage = message
                return
            }
            earlier()
        }
        revealMessage = message
    }

    /** The owner saw the list of the files Her sent up to `seq` (deliveries/seen), on a connection of its own. */
    suspend fun seeDeliveries(bot: String, upTo: Int) {
        runCatching { callAlone("deliveries/seen", JSON.obj("bot_id" to bot, "seq" to upTo)) }
    }

    /** A request to her on a connection of its own: it goes at once, without waiting for the environment's connection. */
    suspend fun callAlone(method: String, params: JSON): JSON {
        val transport = transport ?: throw notConnected
        return HerConnection.call(transport, machineID, method, params)
    }

    /** What the next message replies to: above the composer's words, which take the keyboard. */
    fun reply(quote: HerReply) = reply(QuoteDraft(quote))

    fun reply(q: QuoteDraft) {
        draft = draft.copy(quotes = adding(q, draft.quotes))
        wantsFocus = true
    }

    /** 标记's sheet done: the mark kept with what was written about it, or what was written changed. */
    fun keepMark(q: QuoteDraft, note: String) {
        val i = draft.quotes.indexOfFirst { it.id == q.id }
        draft = if (i >= 0) {
            draft.copy(quotes = draft.quotes.toMutableList().also { it[i] = it[i].copy(note = note, mark = true) })
        } else {
            draft.copy(quotes = adding(q.copy(note = note, mark = true), draft.quotes))
        }
    }

    /** The message a sent quote quotes, brought into view: words selected from it washed a moment, a whole one marked. */
    fun show(q: QuoteDraft) {
        quoteFlash = if (q.partial) HerQuoteFlash(q.ref, q.text) else null
        revealMessage = q.ref
    }

    /** Words for the owner to finish (a scheduled task's page writes them), after what the composer holds. */
    fun put(text: String) {
        val had = draft.text.trim()
        draft = draft.copy(text = if (had.isEmpty()) text else had + "\n" + text)
        wantsFocus = true
    }

    /** A tapped answer to a question is the owner's message: while Her works, it waits for the step under way. */
    suspend fun say(text: String): Boolean {
        if (!checkAISharing { scope.launch { sendAnswer(text) } }) return false
        return sendAnswer(text)
    }

    private suspend fun sendAnswer(text: String): Boolean {
        Haptic.SENT.play()
        spoken += 1
        return op(prompt(listOf(HerUserContent.Text(text))))
    }

    private fun prompt(input: List<HerUserContent>): JSON {
        val content = input.map { it.json }
        return if (live?.live != null) JSON.obj("type" to "prompt", "input" to content, "mode" to "steer")
        else JSON.obj("type" to "prompt", "input" to content)
    }

    /** Nothing is unread while the owner looks (bots/read); unread belongs to her main conversation. */
    suspend fun markRead() {
        val bot = bot
        if (!isMainConversation || bot == null || bot.unread <= 0 || !envUp) return
        if (runCatching { call("bots/read", JSON.obj("bot_id" to bot.id)) }.isSuccess) model.noteHerRead(machineID)
    }

    // What this phone keeps

    suspend fun loadKept() {
        val api = api
        if (!isMainConversation || api == null) return
        val r = Local.GetHerConversationRequest.newBuilder().setMachineId(machineID).build()
        runCatching { api.call("GetHerConversation", r, Local.GetHerConversationResponse.parser()) }.getOrNull()?.let { kept = herKept(it) }
        if (waiting.isNotEmpty()) refreshWaiting()
    }

    suspend fun refreshWaiting() {
        val api = api ?: return
        val r = Local.ListHerWaitingRequest.newBuilder().setMachineId(machineID).build()
        runCatching { api.call("ListHerWaiting", r, Local.ListHerWaitingResponse.parser()) }.getOrNull()?.let { waiting = it.waitingList }
    }

    /** Drops a message waiting here: one her keeps refusing holds back those after it. */
    suspend fun discard(id: String) {
        val api = api ?: return
        val r = Local.DeleteHerWaitingRequest.newBuilder().setMachineId(machineID).setId(id).build()
        try {
            api.call("DeleteHerWaiting", r, Local.DeleteHerWaitingResponse.parser())
        } catch (ce: CancellationException) {
            throw ce
        } catch (t: Throwable) {
            report(t)
        }
        refreshWaiting()
    }

    // First-use local AI sharing disclosure

    /** First-use informed consent kept locally on this phone. Declining keeps the draft and sends no data. */
    private fun checkAISharing(send: () -> Unit): Boolean {
        if (model.isDemo || model.her.aiConsentAccepted) return true
        if (aiConsentPrompt != null) return false
        val reference = live?.model?.takeIf { it.isNotEmpty() }
        val providerLabel = reference?.split("/", limit = 2)?.firstOrNull()?.let { id ->
            models.providers.firstOrNull { it.id == id }?.name(AppLocale.current) ?: id
        }
        val modelLabel = reference?.let { models.title(it) }
        aiConsentPrompt = HerAIConsentPrompt(providerLabel, modelLabel) {
            model.her.aiConsentAccepted = true
            send()
        }
        return false
    }

    // Sending

    /**
     * Sends the draft (docs/her-sending.md): the composer is empty at once and the message shows as being sent, under an
     * id of its own. It goes through the core, which keeps it, then delivers it.
     */
    fun send() {
        val sent = draft
        if (bot == null || api == null || sent.isEmpty) return
        if (checkAISharing { sendIfCurrent(sent) }) sendIfCurrent(sent)
    }

    private fun sendIfCurrent(sent: HerDraft) {
        if (draft != sent) return
        Haptic.SENT.play()
        spoken += 1
        draft = HerDraft()
        val id = "hw_" + UUID.randomUUID().toString().lowercase().replace("-", "")
        outgoing[id] = sent
        sending = sending + HerOutgoing(
            id = id,
            text = sent.text.trim(),
            images = sent.photos.map { HerImage("image/jpeg", Base64.encodeToString(it.data, Base64.NO_WRAP)) },
            files = sent.files.map { it.name },
            ts = System.currentTimeMillis().toDouble(),
            replies = sent.quotes.map { it.herReply },
        )
        scope.launch { deliver(id) }
    }

    /** A message that was not sent, sent again as it was. */
    fun retry(id: String) {
        val resend = { retryIfPending(id) }
        if (checkAISharing(resend)) resend()
    }

    private fun retryIfPending(id: String) {
        if (sending.none { it.id == id }) return
        sending = sending.map { if (it.id == id) it.copy(refused = null) else it }
        scope.launch { deliver(id) }
    }

    /** A message that was not sent, back into the composer, before what is there. */
    fun edit(id: String) {
        val sent = outgoing.remove(id) ?: return
        sending = sending.filter { it.id != id }
        draft = sent.joined(draft)
    }

    /**
     * HerSend for a message being sent. Kept in the outbox, the outbox shows it; taken, the conversation will; an error
     * says it is in neither, unless the outbox has it after all (the answer was lost, not the message).
     */
    private suspend fun deliver(id: String) {
        val sent = outgoing[id] ?: return
        val bot = bot ?: return
        val api = api ?: return
        val r = Local.HerSendRequest.newBuilder()
            .setId(id).setMachineId(machineID).setConversation(conversation ?: "").setBotId(bot.id)
            .setText(sent.text).setLocale(AppLocale.current)
            .addAllLocalPaths(sent.files.map { it.path })
            .addAllPictures(sent.photos.map { Local.HerPicture.newBuilder().setName(it.name).setData(ByteString.copyFrom(it.data)).build() })
            // The list, and its first for a core from before it (docs/message-select-reply.md §5.4).
            .addAllQuotes(sent.quotes.map { it.herReply.proto })
        sent.quotes.firstOrNull()?.let { r.setReply(it.herReply.proto) }
        val connection = conv?.connectionID
        val session = live?.sessionID
        if (convUp && connection != null && session != null) r.setConnectionId(connection).setSessionId(session)
        try {
            val res = api.call("HerSend", r.build(), Local.HerSendResponse.parser(), 120)
            if (!res.delivered) {
                refreshWaiting()
                forget(id)
            } else if (sending.any { it.id == id }) {
                sending = sending.map { if (it.id == id) it.copy(delivered = true) else it }
                // Taken: the conversation shows it in a moment, unless it never will (a command such as /context).
                scope.launch {
                    delay(5000)
                    if (convUp) settle { it.id == id }
                }
            }
        } catch (ce: CancellationException) {
            throw ce
        } catch (t: Throwable) {
            refreshWaiting()
            if (waiting.any { it.id == id }) {
                forget(id)
            } else if (sending.any { it.id == id }) {
                val why = (t as? APIError)?.message ?: t.message ?: t.toString()
                sending = sending.map { if (it.id == id) it.copy(refused = why) else it }
                Haptic.ERROR.play()
            }
        }
        settle()
    }

    /**
     * What an event brought, felt while the owner looks at the conversation: an approval Her waits on, a card or a
     * question of hers, her first words since the owner's (once a turn, not each), a task that failed.
     */
    private fun feel(was: HerSession?, now: HerSession?) {
        val onScreen = when {
            isMainConversation -> model.root == io.hermesh.android.Root.Her && model.path.isEmpty()
            !conversation.isNullOrEmpty() -> model.sessions.firstOrNull { it.providerSessionRef == conversation }?.let { model.isShowing(it.sessionId) } ?: false
            else -> false
        }
        if (was == null || now == null || was == now || !onScreen) return
        val asked = herPendingApproval(now)?.approval?.callID
        if (asked != null && asked != herPendingApproval(was)?.approval?.callID) return Haptic.ASKS.play()
        if (now.failure != null && was.failure == null) return Haptic.ERROR.play()
        val said = herChat(now)
        val last = said.lastOrNull() ?: return
        if (last.key == herChat(was).lastOrNull()?.key) return
        val kind = last.kind
        when {
            kind is HerItem.Kind.Card || (kind is HerItem.Kind.Question && kind.open) -> Haptic.ASKS.play()
            kind is HerItem.Kind.Her || kind is HerItem.Kind.Attachment || kind is HerItem.Kind.Question || kind is HerItem.Kind.Session || kind is HerItem.Kind.Work ->
                if (said.size > 1 && said[said.size - 2].kind is HerItem.Kind.User) Haptic.REPLY.play()
            else -> {}
        }
    }

    private fun forget(id: String) {
        sending = sending.filter { it.id != id }
        outgoing.remove(id)
    }

    /** Drops what was sent once the conversation has it, and what her took that it doesn't have and won't (`lost`). */
    private fun settle(lost: (HerOutgoing) -> Boolean = { false }) {
        val s = live ?: return
        if (sending.isEmpty()) return
        val left = herStillSending(sending, herChat(s), lost).map { it.id }.toSet()
        for (m in sending) if (m.id !in left) forget(m.id)
    }

    // Files Her sent

    /**
     * A picture Her sent, read from the machine (files/read): the copy her kept of it as it was sent, when there is one,
     * and the file where it is now when there is none or the copy can't be read (docs/her-deliverables.md §4.8).
     */
    suspend fun loadPicture(f: HerFile) {
        if (pictures.containsKey(f.source)) return
        val conv = conv ?: return
        val id = live?.sessionID ?: return
        var picture: ImageBitmap? = null
        for (path in if (f.snapshot == null) listOf(f.path) else listOf(f.source, f.path)) {
            if (picture != null) break
            val read = runCatching { conv.call("files/read", JSON.obj("session_id" to id, "path" to path)) }.getOrNull()
            val bytes = read?.get("image")?.get("data")?.string?.let { runCatching { Base64.decode(it, Base64.DEFAULT) }.getOrNull() }
            picture = bytes?.let { BitmapFactory.decodeByteArray(it, 0, it.size) }?.asImageBitmap()
        }
        pictures = pictures + (f.source to picture)
    }

    /** A picture that was read and can't be shown: it shows as a file. */
    fun unreadable(f: HerFile): Boolean = pictures.containsKey(f.source) && pictures[f.source] == null

    /**
     * A file on Her's machine, brought to this phone (HerDownload), to preview and save. With `snapshot`, the copy her
     * kept of a sent file is brought instead; with `sha256`, a file Her sent is kept here by its hash once brought, and
     * comes from here next time, while the machine is offline too (docs/her-deliverables.md §4.6).
     */
    suspend fun download(path: String, snapshot: String? = null, sha256: String? = null): File? {
        val kept = sha256?.let { keptFile(it, baseName(path)) }
        if (kept != null && kept.exists()) return kept
        if (snapshot != null) runCatching { fetch(snapshot) }.getOrNull()?.let { return keep(it, kept) }
        return try {
            fetch(path)?.let { keep(it, kept) }
        } catch (ce: CancellationException) {
            throw ce
        } catch (t: Throwable) {
            report(t)
            null
        }
    }

    /** Where a file Her sent is kept on this phone by its content's hash: in the cache, which the system may clear. */
    fun keptFile(sha256: String, name: String): File? {
        if (sha256.length != 64 || !sha256.all { it.isDigit() || it.lowercaseChar() in 'a'..'f' } || machineID.contains("/")) return null
        return File(HermeshApp.instance.cacheDir, "Her Files/$machineID/$sha256/$name")
    }

    /** Whether this phone keeps that file. */
    fun keeps(sha256: String?, name: String): Boolean = sha256?.let { keptFile(it, name) }?.exists() ?: false

    private fun keep(file: File, at: File?): File {
        at ?: return file
        at.parentFile?.mkdirs()
        return if (runCatching { file.copyTo(at, overwrite = true) }.isSuccess) at else file
    }

    private suspend fun fetch(path: String): File? {
        val api = api ?: return null
        val bot = bot ?: return null
        val dir = File(HermeshApp.instance.cacheDir, "her/$machineID/${UUID.randomUUID()}").apply { mkdirs() }
        val r = Local.HerDownloadRequest.newBuilder().setMachineId(machineID).setBotId(bot.id).setPath(path).setLocalDir(dir.path).build()
        val res = api.call("HerDownload", r, Local.HerDownloadResponse.parser(), 120)
        return File(res.localPath)
    }

    // The onboarding

    /** No model works there: Her's onboarding begins, once (main conversation only). */
    fun beginOnboarding() {
        if (!isMainConversation) return
        if (flow == null || flow?.step == HerOnboarding.Step.DONE) flow = HerOnboarding(at = Instant.now())
    }

    /** The ChatGPT sign-in: in the browser, its redirect caught on this phone. */
    fun signInChatGPT() {
        flow = flow?.chooseChatGPT()
        chatGPT = scope.launch {
            val end = try {
                herSignInChatGPT(signInDeps { chatGPT?.cancel() })
            } catch (ce: CancellationException) {
                HerBrowser.close()
                flow = flow?.signInEnded(HerSignInEnd.Cancelled)
                throw ce
            } catch (t: Throwable) {
                HerSignInEnd.Failed(t.message ?: t.toString())
            }
            HerBrowser.close()
            flow = flow?.signInEnded(end)
        }
    }

    /** The ChatGPT sign-in from the Models page, outside the onboarding. Closing the browser, or cancelling, stops it. */
    suspend fun signInChatGPTAlone(): HerSignInEnd = signInAlone { closed -> herSignInChatGPT(signInDeps(closed)) }

    private suspend fun signInAlone(run: suspend (closed: () -> Unit) -> HerSignInEnd): HerSignInEnd {
        var task: kotlinx.coroutines.Deferred<HerSignInEnd>? = null
        task = scope.async {
            try {
                run { task?.cancel() }
            } catch (ce: CancellationException) {
                throw ce
            } catch (t: Throwable) {
                HerSignInEnd.Failed(t.message ?: t.toString())
            }
        }
        return try {
            task.await()
        } catch (ce: CancellationException) {
            task.cancel()
            if (currentCoroutineContext().isActive) HerSignInEnd.Cancelled else throw ce
        } finally {
            HerBrowser.close()
        }
    }

    /**
     * Puts a file of this phone on the machine, where her can read it, as the console's upload does (a skill's archive);
     * where it landed there.
     */
    suspend fun upload(file: File): String {
        val (port, prefix) = console()
        val name = runCatching { URLEncoder.encode(file.name, "UTF-8").replace("+", "%20") }.getOrDefault("skill.zip")
        val res = LocalAPI.loopback(port, "POST", prefix + "upload", file.readBytes(), "application/octet-stream", mapOf("Her-File-Name" to name), 120)
        val path = if (res.status == 200) JSON.parseOrNull(res.body)?.get("path")?.string else null
        return path ?: throw refusal(res.status, res.body)
    }

    /** The environment's console, as this phone serves it on a loopback address under a token (GetHerConsole). */
    suspend fun consoleURL(): URI {
        val api = api ?: throw notConnected
        val r = Local.GetHerConsoleRequest.newBuilder().setMachineId(machineID).build()
        val res = api.call("GetHerConsole", r, Local.GetHerConsoleResponse.parser())
        val base = runCatching { URI(res.url) }.getOrNull()
        if (base == null || base.scheme != "http" || base.host != "127.0.0.1" || base.port < 0) throw notConnected
        val sep = if (base.rawQuery.isNullOrEmpty()) "?" else "&"
        return URI(res.url + sep + "lang=" + URLEncoder.encode(AppLocale.current, "UTF-8"))
    }

    private suspend fun console(): Pair<Int, String> {
        val api = api ?: throw notConnected
        val r = Local.GetHerConsoleRequest.newBuilder().setMachineId(machineID).build()
        val res = api.call("GetHerConsole", r, Local.GetHerConsoleResponse.parser())
        val base = runCatching { URI(res.url) }.getOrNull()
        if (base == null || base.scheme != "http" || base.host != "127.0.0.1" || base.port < 0) throw notConnected
        val path = base.rawPath ?: "/"
        return base.port to if (path.endsWith("/")) path else "$path/"
    }

    /** Another way: the sign-in under way stops. */
    fun stopChatGPT() {
        flow = flow?.otherWay()
        chatGPT?.cancel()
    }

    /** The key goes to her (auth/set) and is let go: nothing here keeps it. */
    suspend fun saveKey(key: String) {
        val provider = flow?.provider ?: return
        flow = flow?.checking()
        try {
            val r = call("auth/set", JSON.obj("provider" to provider, "api_key" to key))
            flow = flow?.keySaved(r["verified"].bool ?: false)
        } catch (ce: CancellationException) {
            throw ce
        } catch (t: Throwable) {
            flow = flow?.keyFailed(t)
        }
    }

    // Secure cards

    /**
     * Approves a `connect` card: signs `SetHerCommandConnector` first when adding a new local command connector, then
     * sends `cards/answer` with the filled ops.
     */
    suspend fun approveConnect(card: HerCard, typed: Map<String, String>, retrying: Boolean) {
        if (!convUp || conv == null || live?.sessionID == null) return report(notConnected)
        val connect = card.connect
        val command = connect?.command
        if (connect != null && command != null && !connect.reconnect && !retrying) {
            val api = api ?: return report(notConnected)
            if (card.askedBy == "owner") model.signer.expect(Expectation.Types(setOf(SigningPreview.ADMIN_COMMAND)))
            val r = Local.SetHerCommandConnectorRequest.newBuilder().setMachineId(machineID)
                .setConnector(hermesh.identity.v1.Identity.SetHerCommandConnector.newBuilder().setName(connect.name).setCommand(command).addAllArgs(connect.args).putAllEnv(connect.env))
            try {
                api.call("SetHerCommandConnector", r.build(), Local.SetHerCommandConnectorResponse.parser(), 90)
            } catch (ce: CancellationException) {
                throw ce
            } catch (t: Throwable) {
                return report(t)
            }
        }
        answer(card, card.approve(typed))
    }

    /** The owner's answer to a card (cards/answer); strictly live, never queued offline. */
    suspend fun answer(card: HerCard, answer: JSON) {
        val conv = conv
        val id = live?.sessionID
        if (!convUp || conv == null || id == null) return report(notConnected)
        try {
            val r = conv.call("cards/answer", JSON.obj("session_id" to id, "card_id" to card.id, "answer" to answer))
            answered = answered + (card.id to HerCardStatus(r["state"].string ?: "open", r["note"].string))
            Haptic.SUCCESS.play()
        } catch (ce: CancellationException) {
            throw ce
        } catch (t: Throwable) {
            report(t)
        }
    }

    /** The connector's sign-in for a card her waits on, in the browser; closing the browser stops it. */
    fun signIn(card: HerCard) {
        val name = card.connect?.name ?: return
        signingIn[card.id]?.cancel()
        signingIn = signingIn + (card.id to scope.launch {
            try {
                // How it went, her says on the card.
                val end = herSignInConnector(signInDeps { signingIn[card.id]?.cancel() }, name)
                if (end is HerSignInEnd.Failed && end.why.isNotEmpty()) model.show(end.why)
            } catch (ce: CancellationException) {
                HerBrowser.close()
                throw ce
            } catch (t: Throwable) {
                report(t)
            }
            HerBrowser.close()
            signingIn = signingIn - card.id
        })
    }

    fun stopSignIn(card: HerCard) {
        signingIn[card.id]?.cancel()
        signingIn = signingIn - card.id
    }

    /**
     * Signs in to the connector `name` on the connectors page, in the browser: one added already, or with `server`, one
     * about to be added. Closing the browser, or cancelling, stops it.
     */
    suspend fun signIn(connector: String, server: JSON? = null): HerSignInEnd =
        signInAlone { closed -> herSignInConnector(signInDeps(closed), connector, server) }

    /** A sign-in's ways: this phone's catcher (the console's routes on its core), her on a connection of its own, and the browser. */
    private suspend fun signInDeps(closed: () -> Unit): HerSignInDeps {
        val live = api?.live ?: throw notConnected
        val (port, prefix) = console()
        val catcher = HerCatcher(
            start = { path ->
                val res = LocalAPI.loopback(port, "POST", prefix + "signin", JSON.obj("path" to path).data())
                val j = JSON.parseOrNull(res.body)
                val id = j?.get("id")?.string
                val redirect = j?.get("redirect_uri")?.string
                if (res.status != 200 || id == null || redirect == null) throw refusal(res.status, res.body)
                id to redirect
            },
            poll = { id ->
                val res = LocalAPI.loopback(port, "GET", prefix + "signin/" + id)
                if (res.status != 200) throw refusal(res.status, res.body)
                JSON.parse(res.body)
            },
        )
        val tunnel = HerTunnel(live)
        val machine = machineID
        // Once the catcher has the code the browser goes at once: its closing no longer stops the sign-in.
        return HerSignInDeps(
            catcher = catcher,
            call = { method, params -> HerConnection.call(tunnel, machine, method, params) },
            open = { url -> HerBrowser.open(url, closed) },
            caught = { HerBrowser.close() },
        )
    }

    companion object {
        /** Default cold-open tail window (raw transcript items for Her and each sub-agent); earlier pages stream via `session/history`. */
        private const val INITIAL_HISTORY_LIMIT = 40
    }
}

data class HerAIConsentPrompt(val provider: String?, val model: String?, val allow: () -> Unit)

/** Why the catcher said no: its JSON's `error`, or its text. */
private fun refusal(status: Int, body: ByteArray): HerSignInRefusal {
    val text = body.decodeToString().trim()
    return HerSignInRefusal(JSON.parseOrNull(body)?.get("error")?.string ?: text.ifEmpty { "HTTP $status" })
}

/** A quote's words, brought into view in the message of this key. */
data class HerQuoteFlash(val key: String, val text: String)

/** What the owner wrote to Her and has not sent: words, photos and files. */
data class HerDraft(
    val text: String = "",
    val photos: List<Photo> = emptyList(),
    val files: List<FileRef> = emptyList(),
    /** What the message replies to or marks: a reply is no message by itself; marks are. */
    val quotes: List<QuoteDraft> = emptyList(),
) {
    class Photo(
        val name: String,
        /** JPEG. */
        val data: ByteArray
    ) {
        val id: String = UUID.randomUUID().toString()
    }

    class FileRef(
        /** A copy in this app's cache, which the core reads. */
        val path: String,
        val name: String,
        /** How many characters, for a file of words pasted into the composer (herLongPaste). */
        val pasted: Int? = null,
    ) {
        val id: String = UUID.randomUUID().toString()
    }

    val isEmpty: Boolean get() = text.isBlank() && photos.isEmpty() && files.isEmpty() && !quotesSendAlone(quotes)

    /** This draft, then what was written since it was sent. */
    fun joined(later: HerDraft): HerDraft = HerDraft(
        text = listOf(text, later.text).filter { it.isNotEmpty() }.joinToString("\n"),
        photos = photos + later.photos,
        files = files + later.files,
        quotes = later.quotes.fold(quotes) { acc, q -> adding(q, acc) },
    )
}

/** Her's connections through this phone's core (HerOpen, HerCall). */
class HerTunnel(private val api: LocalAPI) : HerLocal {
    override fun herOpen(req: Local.HerOpenRequest): Flow<Her.OpenEvent> = api.stream("HerOpen", req, Her.OpenEvent.parser())

    // her's own requests may take a while: checking a key with its provider, connecting a connector.
    override suspend fun herCall(req: Local.HerCallRequest): Her.CallResponse = api.call("HerCall", req, Her.CallResponse.parser(), 90)
}
