@file:Suppress("TooGenericExceptionCaught") // a call that fails in any way says why on the page, as her other pages do

package io.hermesh.android.her

import androidx.compose.foundation.Image
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.widthIn
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.layout.ContentScale
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.LocalUriHandler
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.res.painterResource
import androidx.compose.ui.text.SpanStyle
import androidx.compose.ui.text.buildAnnotatedString
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.input.KeyboardType
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.text.withStyle
import androidx.compose.ui.unit.Dp
import androidx.compose.ui.unit.dp
import hermesh.session.v1.SessionOuterClass.Session
import io.hermesh.android.LocalModel
import io.hermesh.android.R
import io.hermesh.android.Route
import io.hermesh.android.ui.ActivityIndicator
import io.hermesh.android.ui.AgentLogo
import io.hermesh.android.ui.Alert
import io.hermesh.android.ui.AlertButton
import io.hermesh.android.ui.ButtonRow
import io.hermesh.android.ui.Capsule
import io.hermesh.android.ui.ConfirmAnchor
import io.hermesh.android.ui.Field
import io.hermesh.android.ui.ListRow
import io.hermesh.android.ui.NavRow
import io.hermesh.android.ui.Page
import io.hermesh.android.ui.Rounded
import io.hermesh.android.ui.Sym
import io.hermesh.android.ui.T
import io.hermesh.android.ui.ToggleRow
import io.hermesh.android.ui.Type
import io.hermesh.android.ui.colors
import io.hermesh.android.ui.confirmAnchor
import io.hermesh.android.ui.copyText
import io.hermesh.android.ui.section
import io.hermesh.android.ui.tap
import io.hermesh.her.HerChannelAccount
import io.hermesh.her.HerChannelCalls
import io.hermesh.her.HerChannelConnected
import io.hermesh.her.HerChannelKind
import io.hermesh.her.HerChannelManual
import io.hermesh.her.HerChannelMessage
import io.hermesh.her.HerChannelPlace
import io.hermesh.her.HerChannelState
import io.hermesh.her.HerChannels
import io.hermesh.her.HerMachine
import io.hermesh.her.HerRegistration
import io.hermesh.kit.L
import io.hermesh.sessions.isChannelPlace
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.NonCancellable
import kotlinx.coroutines.delay
import kotlinx.coroutines.isActive
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext

// Her's chat channels (docs/her-channels.md §4.6, docs/her-channels-demo.html), as the iPhone's HerChannels.swift: the
// accounts and what can be added; adding Feishu by a scan, Telegram by a token, Lark or a Feishu app by hand; one
// account with its places; one place with whether Her replies there and who asked. Nothing is pushed: a page open on
// them reads again every two seconds. There is no QR code here: the phone that shows the page opens it in Feishu.

/** The channels calls (channels/list and the rest), each on a request of its own as her pages' are: hermeshd answers them, not her. */
val HerChat.channels: HerChannelCalls get() = HerChannelCalls { m, p -> callAlone(m, p) }

/** A channel's name. */
fun herChannelName(k: HerChannelKind): String = when (k) {
    HerChannelKind.Feishu -> L("Feishu")
    HerChannelKind.Lark -> L("Lark")
    HerChannelKind.Telegram -> L("Telegram")
    HerChannelKind.Weixin -> L("WeChat")
}

/** A channel's name inside a sentence ("in Feishu"), spaced as the language wants it. */
fun herChannelWithin(k: HerChannelKind): String = when (k) {
    HerChannelKind.Feishu -> L("her.channel.in.feishu")
    HerChannelKind.Lark -> L("her.channel.in.lark")
    HerChannelKind.Telegram -> L("her.channel.in.telegram")
    HerChannelKind.Weixin -> L("her.channel.in.weixin")
}

/** A session's channel, when it is Her's conversation for a place on one. */
val Session.channelKind: HerChannelKind? get() = if (isChannelPlace) HerChannelKind.of(herSource.channel) else null

/** A place's line in the session list: its channel and kind, and the machine. */
fun herPlaceLine(s: Session, machine: String): String {
    val channel = HerChannelKind.of(s.herSource.channel)?.let(::herChannelName) ?: s.herSource.channel
    val kind = if (s.herSource.placeKind == "group") L("Group Chat") else L("Direct Chat")
    return listOf(channel, kind, machine).joinToString(" · ")
}

/** What clearing a place's conversation does. */
fun herClearNote(group: Boolean, kind: HerChannelKind): String =
    if (group) {
        L(
            "Clears this group’s conversation and stops what Her is doing there; the same as deleting it from the session list. Her’s memory is not affected. Her stays in the group; to remove her, do it in %@.",
            herChannelWithin(kind),
        )
    } else {
        L("Clears this direct chat’s conversation and stops what Her is doing there; the same as deleting it from the session list. Her’s memory is not affected; the next message starts a new conversation.")
    }

/** A channel's mark: its app's icon, where an assistant's logo would be (sources in ChannelMark in the iOS app). Lark wears Feishu's: they are one app. */
@Composable
fun ChannelMark(kind: HerChannelKind, size: Dp = 28.dp) {
    val icon = when (kind) {
        HerChannelKind.Feishu, HerChannelKind.Lark -> R.drawable.channel_feishu
        HerChannelKind.Telegram -> R.drawable.channel_telegram
        HerChannelKind.Weixin -> R.drawable.channel_weixin
    }
    val shape = Rounded(size * 0.26f)
    // The hairline keeps Feishu's white tile an edge on a light page.
    Image(
        painterResource(icon),
        herChannelName(kind),
        Modifier.size(size).clip(shape).border(0.5.dp, colors.label.copy(alpha = 0.08f), shape),
        contentScale = ContentScale.Fit,
    )
}

/** A session's logo: its channel's mark for a chat place's conversation, else its agent's. */
@Composable
fun SessionLogo(s: Session, size: Dp = 28.dp, modifier: Modifier = Modifier, paused: Boolean = false) {
    val kind = s.channelKind
    if (kind != null) Box(modifier) { ChannelMark(kind, size) } else AgentLogo(s.agent, size, modifier, paused = paused)
}

/** How an account stands, in a line: its handle where wanted, its state, and its places once it works. */
private fun accountLine(a: HerChannelAccount, handle: Boolean): String {
    val look = a.look
    val state = when (look) {
        HerChannelState.Claim -> L("Waiting to Be Claimed")
        HerChannelState.Unauthorized -> L("Credentials No Longer Valid")
        is HerChannelState.Failed -> look.reason ?: L("Can’t Connect")
        HerChannelState.Connected -> L("Connected")
        HerChannelState.Connecting -> L("Connecting…")
    }
    val parts = mutableListOf(state)
    if (handle && a.username != null) parts.add(0, "@${a.username}")
    if (a.claimed && !look.warns) parts += L("%lld places", a.places)
    return parts.joinToString(" · ")
}

/** Reads again every two seconds while the page is open. */
@Composable
private fun Polls(vararg keys: Any?, read: suspend () -> Unit) {
    LaunchedEffect(*keys) {
        while (isActive) {
            read()
            delay(2000)
        }
    }
}

private suspend fun <T> attempt(block: suspend () -> T): T? = try {
    block()
} catch (e: CancellationException) {
    throw e
} catch (_: Exception) {
    null
}

// MARK: - The channels

@Composable
fun HerChannelsPage() {
    HerEnvironmentPage { chat, machine -> androidx.compose.runtime.key(chat) { HerChannelsList(chat, machine) } }
}

@Composable
private fun HerChannelsList(chat: HerChat, machine: HerMachine) {
    val model = LocalModel.current
    var channels by remember { mutableStateOf<HerChannels?>(null) }
    var failed by remember { mutableStateOf<String?>(null) }
    Polls(chat) {
        try {
            channels = chat.channels.list()
            failed = null
        } catch (e: CancellationException) {
            throw e
        } catch (e: Exception) {
            if (channels == null) failed = e.message ?: ""
        }
    }
    Page(L("Channels"), Modifier.testTag("her-channels-page")) {
        val c = channels
        if (c == null) {
            val f = failed
            if (f != null) section("failed") { ListRow { T(f, style = Type.body, color = colors.secondaryLabel) } }
            else section("loading") { ListRow { Box(Modifier.fillMaxWidth(), contentAlignment = Alignment.Center) { ActivityIndicator() } } }
            return@Page
        }
        val some = c.accounts.isNotEmpty()
        if (some) {
            section("connected", header = L("Connected")) {
                for (a in c.accounts) androidx.compose.runtime.key(a.id) { AccountRow(a) { model.path = model.path + Route.HerChannelAccount(a.id) } }
            }
        } else {
            item(key = "lead") {
                T(
                    L("Once connected, you can talk with Her in Feishu or Telegram, and add her to groups, where anyone can @ her with a question."),
                    Modifier.padding(horizontal = 32.dp, vertical = 8.dp), style = Type.subheadline, color = colors.secondaryLabel,
                )
            }
        }
        section(
            "available", header = if (some) L("Available") else null,
            footerContent = {
                Column(verticalArrangement = Arrangement.spacedBy(8.dp)) {
                    if (some) T(L("A channel can be connected more than once, such as Feishu for two companies."))
                    T(
                        L(
                            "Feishu’s, Telegram’s and WeChat’s servers handle the content of these conversations, unlike end-to-end encrypted conversations in Hermesh. App credentials are stored on %@ and never pass through Hermesh’s servers.",
                            machine.machineName,
                        ),
                    )
                }
            },
        ) {
            Offer(HerChannelKind.Weixin, herChannelName(HerChannelKind.Weixin), L("Scan a QR code with WeChat to chat with Her there"), "weixin")
            Offer(HerChannelKind.Feishu, herChannelName(HerChannelKind.Feishu), L("Scan a QR code to create the app in one step"), "feishu")
            Offer(HerChannelKind.Telegram, herChannelName(HerChannelKind.Telegram), L("Enter a bot token from @BotFather"), "telegram")
            Offer(HerChannelKind.Lark, L("Lark (International)"), L("Create an app in the developer console, then enter it here"), "lark")
        }
    }
}

@Composable
private fun Offer(kind: HerChannelKind, title: String, note: String, add: String) {
    val model = LocalModel.current
    ListRow(onClick = { model.path = model.path + Route.HerChannelAdd(add) }, id = "her-channel-add-$add") {
        ChannelMark(kind, 30.dp)
        Column(Modifier.weight(1f)) {
            T(title, style = Type.body)
            T(note, style = Type.footnote, color = colors.secondaryLabel)
        }
        T(L("Connect"), style = Type.body, color = colors.accent)
    }
}

@Composable
private fun AccountRow(a: HerChannelAccount, open: () -> Unit) {
    NavRow(herChannelName(a.kind), id = "her-channel-${a.id}", leading = { ChannelMark(a.kind, 30.dp) }, titleContent = {
        T(herChannelName(a.kind), style = Type.body)
        T(accountLine(a, handle = true), style = Type.footnote, color = if (a.look.warns) colors.orange else colors.secondaryLabel, maxLines = 2)
    }, onClick = open)
}

// MARK: - Adding one

/** channel: "weixin", "feishu", "telegram", "lark" or "feishuByHand". */
@Composable
fun HerChannelAddPage(channel: String) {
    HerEnvironmentPage { chat, machine ->
        androidx.compose.runtime.key(chat) {
            when (channel) {
                "weixin" -> ChannelWeixin(chat, machine)
                "feishu" -> ChannelScan(chat, machine)
                "telegram" -> ChannelToken(chat, machine)
                else -> ChannelByHand(chat, machine, if (channel == "lark") HerChannelKind.Lark else HerChannelKind.Feishu)
            }
        }
    }
}

private fun addTitle(kind: HerChannelKind) = when (kind) {
    HerChannelKind.Feishu -> L("Connect Feishu")
    HerChannelKind.Lark -> L("Connect Lark")
    HerChannelKind.Telegram -> L("Connect Telegram")
    HerChannelKind.Weixin -> L("Connect WeChat")
}

/** Numbered steps, as the prototype writes them. */
@Composable
private fun Steps(items: List<String>) {
    ListRow {
        Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(10.dp)) {
            items.forEachIndexed { i, s ->
                Row(horizontalArrangement = Arrangement.spacedBy(10.dp)) {
                    Box(Modifier.size(22.dp).background(colors.tertiaryFill, CircleShape), contentAlignment = Alignment.Center) {
                        T("${i + 1}", style = Type.footnote.copy(fontWeight = FontWeight.SemiBold), color = colors.secondaryLabel)
                    }
                    T(s, Modifier.weight(1f), style = Type.body)
                }
            }
        }
    }
}

/** The end of an attempt, centred: what happened, why, and what to do. */
@Composable
private fun Centred(title: String, id: String? = null, mark: (@Composable () -> Unit)? = null, notes: List<String> = emptyList(), button: Pair<String, () -> Unit>? = null) {
    Column(
        Modifier.fillMaxWidth().padding(horizontal = 24.dp, vertical = 32.dp).then(if (id != null) Modifier.testTag(id) else Modifier),
        horizontalAlignment = Alignment.CenterHorizontally, verticalArrangement = Arrangement.spacedBy(12.dp),
    ) {
        mark?.invoke()
        T(title, style = Type.title3.copy(fontWeight = FontWeight.SemiBold), align = TextAlign.Center)
        for (n in notes) T(n, style = Type.subheadline, color = colors.secondaryLabel, align = TextAlign.Center)
        if (button != null) {
            Box(Modifier.padding(top = 8.dp).background(colors.accent, Capsule).tap(id = "her-channel-again", onClick = button.second).padding(horizontal = 22.dp, vertical = 12.dp)) {
                T(button.first, style = Type.headline, color = Color.White)
            }
        }
    }
}

/** Feishu by its own app: the phone's Feishu makes the app, and its user owns it (§4.1). */
@Composable
private fun ChannelScan(chat: HerChat, machine: HerMachine) {
    val model = LocalModel.current
    val context = LocalContext.current
    val uri = LocalUriHandler.current
    var reg by remember { mutableStateOf<Pair<String, String>?>(null) }
    var state by remember { mutableStateOf<HerRegistration?>(null) }
    var failed by remember { mutableStateOf<String?>(null) }
    var round by remember { mutableIntStateOf(0) }
    LaunchedEffect(round) {
        reg = null
        state = null
        failed = null
        val calls = chat.channels
        val started = try {
            calls.register(HerChannelKind.Feishu)
        } catch (e: CancellationException) {
            throw e
        } catch (e: Exception) {
            failed = e.message ?: ""
            return@LaunchedEffect
        }
        reg = started
        try {
            while (isActive) {
                val s = attempt { calls.registration(started.first) }
                if (s != null) {
                    state = s
                    if (s.state != "waiting") return@LaunchedEffect
                }
                delay(2000)
            }
        } finally {
            // The page is gone while it waits: a scan nobody waits for ends on its own within the hour.
            if (state?.state == "waiting" || state == null) model.scope.launch { withContext(NonCancellable) { attempt { calls.cancelRegistration(started.first) } } }
        }
    }
    val s = state
    val made = s?.accountId
    if (s?.state == "connected" && made != null) return ChannelMade(chat, made)
    Page(addTitle(HerChannelKind.Feishu), Modifier.testTag("her-channel-add-feishu-page")) {
        val again = L("Get a New Code") to { round += 1 }
        when {
            failed != null || s?.state == "failed" -> item(key = "failed") { Centred(L("Couldn’t Create the App"), notes = listOfNotNull(failed ?: s?.error), button = again) }
            s?.state == "expired" -> item(key = "expired") { Centred(L("The QR Code Has Expired"), button = again) }
            s?.state == "denied" -> item(key = "denied") { Centred(L("Cancelled in Feishu"), button = again) }
            else -> {
                section("steps", header = L("Scan with Feishu")) {
                    Steps(
                        listOf(
                            L("Feishu creates an app named “Her”, used only to send and receive Her’s messages."),
                            L("Whoever scans becomes Her’s owner in Feishu."),
                            L("Nothing to set up in the Feishu developer console."),
                        ),
                    )
                }
                section("open", footerContent = {
                    Row(horizontalArrangement = Arrangement.spacedBy(6.dp), verticalAlignment = Alignment.CenterVertically) {
                        T(L("The code is valid for 1 hour · Waiting for a scan"))
                        ActivityIndicator(size = 12.dp)
                    }
                }) {
                    val r = reg
                    ButtonRow(L("Open in Feishu"), id = "her-channel-open", enabled = r != null, center = true, medium = true) { if (r != null) runCatching { uri.openUri(r.second) } }
                    ButtonRow(L("Copy Link"), id = "her-channel-copy-link", enabled = r != null, center = true) { if (r != null) copyText(context, r.second, model) }
                }
                section(
                    "by-hand",
                    footer = L(
                        "Feishu’s, Telegram’s and WeChat’s servers handle the content of these conversations, unlike end-to-end encrypted conversations in Hermesh. App credentials are stored on %@ and never pass through Hermesh’s servers.",
                        machine.machineName,
                    ),
                ) {
                    ButtonRow(L("Already have a Feishu app? Enter it by hand"), id = "her-channel-by-hand") { model.path = model.path + Route.HerChannelAdd("feishuByHand") }
                }
            }
        }
    }
}

/**
 * WeChat by QR: the scanner confirms on the phone (and types the digits WeChat shows, when it asks), and the bot is
 * theirs at once; their chat with it is Her's main conversation. The code is a link here, for WeChat on another device.
 */
@Composable
private fun ChannelWeixin(chat: HerChat, machine: HerMachine) {
    val model = LocalModel.current
    val context = LocalContext.current
    val scope = rememberCoroutineScope()
    var reg by remember { mutableStateOf<Pair<String, String>?>(null) }
    var state by remember { mutableStateOf<HerRegistration?>(null) }
    var failed by remember { mutableStateOf<String?>(null) }
    var round by remember { mutableIntStateOf(0) }
    var code by remember { mutableStateOf("") }
    var sending by remember { mutableStateOf(false) }
    val ended = setOf("connected", "expired", "blocked", "failed")
    LaunchedEffect(round) {
        reg = null
        state = null
        failed = null
        code = ""
        val calls = chat.channels
        val started = try {
            calls.register(HerChannelKind.Weixin)
        } catch (e: CancellationException) {
            throw e
        } catch (e: Exception) {
            failed = e.message ?: ""
            return@LaunchedEffect
        }
        reg = started
        try {
            while (isActive) {
                val s = attempt { calls.registration(started.first) }
                if (s != null) {
                    state = s
                    if (s.state in ended) return@LaunchedEffect
                }
                delay(1000)
            }
        } finally {
            // The page is gone while it waits: a sign-in nobody waits for ends on its own within minutes.
            if (state?.state !in ended) model.scope.launch { withContext(NonCancellable) { attempt { calls.cancelRegistration(started.first) } } }
        }
    }
    fun send() {
        val r = reg ?: return
        val v = code
        if (v.isEmpty() || sending) return
        sending = true
        scope.launch {
            attempt { chat.channels.registrationCode(r.first, v) }
            code = ""
            sending = false
        }
    }
    val s = state
    val made = s?.accountId
    if (s?.state == "connected" && made != null) return ChannelMade(chat, made)
    Page(addTitle(HerChannelKind.Weixin), Modifier.testTag("her-channel-add-weixin-page")) {
        val again = L("Get a New Code") to { round += 1 }
        when {
            failed != null || s?.state == "failed" || s?.state == "blocked" -> item(key = "failed") {
                Centred(L("Couldn’t Connect WeChat"), notes = listOfNotNull(if (s?.state == "blocked") L("Too many wrong digits. Get a new code.") else failed ?: s?.error), button = again)
            }
            s?.state == "expired" -> item(key = "expired") { Centred(L("The QR Code Has Expired"), button = again) }
            s?.state == "need_code" || s?.state == "bad_code" -> {
                val wrong = s.state == "bad_code"
                section("digits", header = L("Enter the Digits on Your Phone"), footerContent = {
                    T(
                        if (wrong) L("Those digits are wrong. Check your phone and enter them again.") else L("WeChat on your phone shows a few digits. Enter them here."),
                        Modifier.testTag("her-channel-wx-note"), color = if (wrong) colors.orange else colors.secondaryLabel,
                    )
                }) {
                    ListRow {
                        Field(
                            code, { v -> code = v.filter(Char::isDigit).take(8) }, "123456", Modifier.weight(1f), style = Type.title2,
                            id = "her-channel-wx-code", keyboard = KeyboardType.NumberPassword, corrections = false, done = ::send, enabled = !sending,
                        )
                    }
                }
                section("go") {
                    if (sending) ListRow { Box(Modifier.weight(1f), contentAlignment = Alignment.Center) { ActivityIndicator() } }
                    else ButtonRow(L("Continue"), id = "her-channel-wx-continue", enabled = code.isNotEmpty(), center = true, medium = true, onClick = ::send)
                }
            }
            else -> {
                val scanned = s?.state == "scanned"
                section("steps", header = if (scanned) L("Scanned") else L("Scan with WeChat")) {
                    Steps(
                        listOf(
                            L("Open this page in Hermesh on a computer or another device, scan its code with WeChat on your phone, then confirm on the phone."),
                            L("Whoever scans becomes Her’s owner in WeChat; your WeChat chat with Her is the main conversation here."),
                            L("In WeChat, Her chats one to one and can’t be added to groups."),
                        ),
                    )
                }
                section("link", footerContent = {
                    Row(Modifier.testTag("her-channel-wx-state"), horizontalArrangement = Arrangement.spacedBy(6.dp), verticalAlignment = Alignment.CenterVertically) {
                        T(if (scanned) L("Confirm in WeChat on your phone") else L("The QR code is valid for 5 minutes · Waiting for a scan"))
                        ActivityIndicator(size = 12.dp)
                    }
                }) {
                    val url = s?.url ?: reg?.second
                    ButtonRow(L("Copy Link"), id = "her-channel-copy-link", enabled = url != null, center = true, medium = true) { if (url != null) copyText(context, url, model) }
                }
                section("plain", footer = L("Feishu’s, Telegram’s and WeChat’s servers handle the content of these conversations, unlike end-to-end encrypted conversations in Hermesh. App credentials are stored on %@ and never pass through Hermesh’s servers.", machine.machineName)) {}
            }
        }
    }
}

/** The account a page waits on, read every two seconds. */
@Composable
private fun rememberAccount(chat: HerChat, id: String): HerChannelAccount? {
    var account by remember { mutableStateOf<HerChannelAccount?>(null) }
    Polls(chat, id) { attempt { chat.channels.list() }?.let { list -> account = list.accounts.firstOrNull { it.id == id } } }
    return account
}

/** Leaves an adding page for the account it added. */
private fun io.hermesh.android.AppModel.openAccount(id: String) {
    path = path.dropLast(1) + Route.HerChannelAccount(id)
}

/** A scan that made an app: connected, with what comes next, or made but not working yet and why. */
@Composable
private fun ChannelMade(chat: HerChat, id: String) {
    val model = LocalModel.current
    val a = rememberAccount(chat, id)
    Page(addTitle(a?.kind ?: HerChannelKind.Feishu)) {
        when {
            a == null -> item(key = "wait") { Centred(L("Connecting…"), mark = { ActivityIndicator() }) }
            a.problem == null && a.state != "connected" -> item(key = "connecting") { Centred(L("Connecting…"), mark = { ActivityIndicator() }) }
            a.problem != null -> item(key = "not-yet") {
                Centred(
                    L("Not Ready Yet"), id = "her-channel-not-yet",
                    mark = { Box(Modifier.size(64.dp).background(colors.orange.copy(alpha = 0.14f), CircleShape), contentAlignment = Alignment.Center) { Sym("clock", 30.dp, color = colors.orange) } },
                    notes = listOf(
                        accountLine(a, handle = false),
                        L("The app was created. Once the problem is solved (for example, an administrator approves the app), this changes to “Connected” by itself."),
                    ),
                    button = L("Later") to { model.path = model.path.dropLast(1) },
                )
            }
            else -> done(a.kind, if (a.kind == HerChannelKind.Weixin) L("Send Her a message in WeChat to start.") else L("Her has sent you a message in %@.", herChannelWithin(a.kind))) { model.openAccount(id) }
        }
    }
}

/** Connected: what the owner can do next, and, once, what Her can do there (§5.5). */
private fun androidx.compose.foundation.lazy.LazyListScope.done(kind: HerChannelKind, note: String, finish: () -> Unit) {
    item(key = "done") {
        Centred(
            L("Connected"), id = "her-channel-made",
            mark = { Box(Modifier.size(64.dp).background(colors.green.copy(alpha = 0.14f), CircleShape), contentAlignment = Alignment.Center) { Sym("checkmark", 28.dp, color = colors.green) } },
            notes = listOf(note),
        )
    }
    section(
        "next", header = L("What’s Next"),
        footer = if (kind == HerChannelKind.Weixin) L("Her can do as much in WeChat as on this computer: read files, use your connectors and work in your projects.")
        else L(
            "Her can do as much in %@ as on this computer: people in a group can have her read files, use your connectors and work in your projects. Only add her to groups you trust.",
            herChannelWithin(kind),
        ),
    ) {
        val direct = L("Chat with Her directly") to L("It is the main conversation here; both sides are the same conversation")
        for ((t, d) in if (kind == HerChannelKind.Weixin) listOf(direct) else listOf(
            direct,
            L("Add Her to a group") to L("Anyone in it can @ her with a question; each group is its own conversation"),
            L("People in those groups can chat with Her directly") to L("Each person is their own conversation"),
        )) {
            ListRow {
                Column(Modifier.weight(1f)) {
                    T(t, style = Type.body)
                    T(d, style = Type.footnote, color = colors.secondaryLabel)
                }
            }
        }
    }
    section("finish") { ButtonRow(L("Done"), id = "her-channel-finish", center = true, medium = true, onClick = finish) }
}

/** Telegram: a token from @BotFather, then the owner claims the bot with a code. */
@Composable
private fun ChannelToken(chat: HerChat, machine: HerMachine) {
    val scope = rememberCoroutineScope()
    var token by remember { mutableStateOf("") }
    var busy by remember { mutableStateOf(false) }
    var error by remember { mutableStateOf<String?>(null) }
    var made by remember { mutableStateOf<HerChannelConnected?>(null) }
    made?.let { return ChannelClaim(chat, it.accountId, it.code, HerChannelKind.Telegram) }
    fun connect() {
        val v = token.trim()
        if (v.isEmpty() || busy) return
        busy = true
        error = null
        scope.launch {
            try {
                made = chat.channels.connectTelegram(v)
                token = ""
            } catch (e: CancellationException) {
                throw e
            } catch (e: Exception) {
                error = e.message ?: ""
            } finally {
                busy = false
            }
        }
    }
    Page(addTitle(HerChannelKind.Telegram), Modifier.testTag("her-channel-add-telegram-page")) {
        section("steps") {
            Steps(listOf(L("In Telegram, find @BotFather, send /newbot and name your bot as prompted."), L("Paste the token it gives you below.")))
        }
        section("token", header = L("Bot token"), footerContent = {
            val e = error
            if (e != null) T(e, Modifier.testTag("her-channel-error"), color = colors.red)
            else T(L("The token is stored on %@ and never passes through Hermesh’s servers.", machine.machineName))
        }) {
            ListRow {
                Field(token, { token = it }, "123456:ABC-DEF…", Modifier.weight(1f), style = Type.body, id = "her-channel-token", corrections = false, secure = true, done = ::connect, enabled = !busy)
            }
        }
        section("go") {
            if (busy) ListRow { Box(Modifier.weight(1f), contentAlignment = Alignment.Center) { ActivityIndicator() } }
            else ButtonRow(L("Continue"), id = "her-channel-connect", enabled = token.isNotBlank(), center = true, medium = true, onClick = ::connect)
        }
    }
}

/** Lark, or a Feishu app the owner made: the app's credentials, set up as a scan would, then a claim. */
@Composable
private fun ChannelByHand(chat: HerChat, machine: HerMachine, kind: HerChannelKind) {
    val model = LocalModel.current
    val context = LocalContext.current
    val scope = rememberCoroutineScope()
    var manual by remember { mutableStateOf<HerChannelManual?>(null) }
    var appId by remember { mutableStateOf("") }
    var secret by remember { mutableStateOf("") }
    var busy by remember { mutableStateOf(false) }
    var error by remember { mutableStateOf<String?>(null) }
    var made by remember { mutableStateOf<HerChannelConnected?>(null) }
    LaunchedEffect(chat) { manual = attempt { chat.channels.list() }?.manual }
    made?.let { return ChannelClaim(chat, it.accountId, it.code, kind) }
    fun connect() {
        val id = appId.trim()
        val s = secret.trim()
        if (id.isEmpty() || s.isEmpty() || busy) return
        busy = true
        error = null
        scope.launch {
            try {
                made = chat.channels.connect(kind, id, s)
                secret = ""
            } catch (e: CancellationException) {
                throw e
            } catch (e: Exception) {
                error = e.message ?: ""
            } finally {
                busy = false
            }
        }
    }
    Page(addTitle(kind), Modifier.testTag(if (kind == HerChannelKind.Lark) "her-channel-add-lark-page" else "her-channel-add-feishuByHand-page")) {
        section("steps") {
            Steps(
                listOf(
                    L("In the %@ developer console, create a custom app and enable its bot.", herChannelWithin(kind)),
                    L("Under Permissions, batch-import the permission list below."),
                    L("Under Events & Callbacks, choose the long connection, add the events and callbacks below, then publish a version."),
                    L("Enter the App ID and App Secret here."),
                ),
            )
        }
        manual?.let { m ->
            section("copy") {
                ListRow(onClick = { copyText(context, m.scopes, model) }, id = "her-channel-copy-scopes") {
                    T(L("Permission list"), Modifier.weight(1f), style = Type.body)
                    T(L("Copy"), style = Type.body, color = colors.accent)
                }
                ListRow(onClick = { copyText(context, m.events, model) }, id = "her-channel-copy-events") {
                    T(L("Events and callbacks"), Modifier.weight(1f), style = Type.body)
                    T(L("Copy"), style = Type.body, color = colors.accent)
                }
            }
        }
        section("creds", header = L("App Credentials"), footerContent = {
            val e = error
            if (e != null) T(e, Modifier.testTag("her-channel-error"), color = colors.red)
            else T(L("Stored on %@; they never pass through Hermesh’s servers.", machine.machineName))
        }) {
            ListRow {
                T(L("App ID"), Modifier.widthIn(min = 96.dp), style = Type.body)
                Field(appId, { appId = it }, "cli_…", Modifier.weight(1f), style = Type.body, id = "her-channel-app-id", corrections = false, enabled = !busy)
            }
            ListRow {
                T(L("App Secret"), Modifier.widthIn(min = 96.dp), style = Type.body)
                Field(secret, { secret = it }, "", Modifier.weight(1f), style = Type.body, id = "her-channel-app-secret", corrections = false, secure = true, done = ::connect, enabled = !busy)
            }
        }
        section("go", footer = L("Then, as with Telegram, claim the bot by sending pair and the code.")) {
            if (busy) ListRow { Box(Modifier.weight(1f), contentAlignment = Alignment.Center) { ActivityIndicator() } }
            else ButtonRow(L("Continue"), id = "her-channel-connect", enabled = appId.isNotBlank() && secret.isNotBlank(), center = true, medium = true, onClick = ::connect)
        }
    }
}

/** The code that makes whoever sends it the bot's owner, until someone does. */
private fun androidx.compose.foundation.lazy.LazyListScope.claimCode(a: HerChannelAccount, code: String, copy: (String) -> Unit) {
    val bot = a.username?.let { "@$it" } ?: a.name
    val words = "pair $code"
    section("claim", footer = L("Whoever sends this becomes Her’s owner in %@. Until then, Her answers no one.", herChannelWithin(a.kind))) {
        Column(Modifier.fillMaxWidth().padding(vertical = 16.dp, horizontal = 20.dp), horizontalAlignment = Alignment.CenterHorizontally, verticalArrangement = Arrangement.spacedBy(12.dp)) {
            // The bot's name bold inside the sentence, wherever the language puts it.
            val line = L("In %@, send this to %@", herChannelWithin(a.kind), "\u0000")
            val at = line.indexOf('\u0000')
            T(
                buildAnnotatedString {
                    append(line.substring(0, at.coerceAtLeast(0)))
                    withStyle(SpanStyle(fontWeight = FontWeight.Bold)) { append(bot) }
                    if (at >= 0) append(line.substring(at + 1))
                },
                style = Type.subheadline, align = TextAlign.Center,
            )
            Row(
                Modifier.background(colors.tertiaryFill, Rounded(12.dp)).tap(id = "her-channel-claim-code", label = words) { copy(words) }.padding(horizontal = 16.dp, vertical = 10.dp),
                horizontalArrangement = Arrangement.spacedBy(10.dp), verticalAlignment = Alignment.CenterVertically,
            ) {
                T(words, style = Type.title3.copy(fontFamily = androidx.compose.ui.text.font.FontFamily.Monospace, fontWeight = FontWeight.SemiBold))
                Sym("doc.on.doc", 17.dp, color = colors.secondaryLabel)
            }
            Row(horizontalArrangement = Arrangement.spacedBy(6.dp), verticalAlignment = Alignment.CenterVertically) {
                T(L("Valid for 1 hour · Waiting"), style = Type.footnote, color = colors.secondaryLabel)
                ActivityIndicator(size = 12.dp)
            }
        }
    }
}

/** A new account waiting for its owner's code; once claimed, connected. */
@Composable
private fun ChannelClaim(chat: HerChat, id: String, code: String, kind: HerChannelKind) {
    val model = LocalModel.current
    val context = LocalContext.current
    val a = rememberAccount(chat, id)
    Page(addTitle(kind), Modifier.testTag("her-channel-claim-page")) {
        when {
            a == null -> item(key = "wait") { Centred(L("Connecting…"), mark = { ActivityIndicator() }) }
            a.claimed -> done(a.kind, L("%@ is now claimed by you.", a.username?.let { "@$it" } ?: a.name)) { model.openAccount(id) }
            else -> {
                claimCode(a, code) { copyText(context, it, model) }
                section("cancel") {
                    // Leaving here before anyone claims it takes the half-made account away again.
                    ButtonRow(L("Cancel"), id = "her-channel-cancel", destructive = true, center = true) {
                        val calls = chat.channels
                        model.scope.launch { attempt { calls.remove(id) } }
                        model.path = model.path.dropLast(1)
                    }
                }
            }
        }
    }
}

// MARK: - One account

@Composable
fun HerChannelAccountPage(id: String) {
    HerEnvironmentPage { chat, machine -> androidx.compose.runtime.key(chat, id) { HerChannelAccountList(chat, machine, id) } }
}

private fun removeTitle(k: HerChannelKind) = when (k) {
    HerChannelKind.Feishu -> L("Disconnect Feishu")
    HerChannelKind.Lark -> L("Disconnect Lark")
    HerChannelKind.Telegram -> L("Disconnect Telegram")
    HerChannelKind.Weixin -> L("Disconnect WeChat")
}

@Composable
private fun HerChannelAccountList(chat: HerChat, machine: HerMachine, id: String) {
    val model = LocalModel.current
    val context = LocalContext.current
    var account by remember { mutableStateOf<HerChannelAccount?>(null) }
    var read by remember { mutableStateOf(false) }
    var places by remember { mutableStateOf<List<HerChannelPlace>?>(null) }
    // An account nobody claimed yet shows a fresh code: the one it was made with is not kept here.
    var code by remember { mutableStateOf<Result<String>?>(null) }
    var removing by remember { mutableStateOf(false) }
    val removeFrom = remember { ConfirmAnchor() }
    Polls(chat, id) {
        val calls = chat.channels
        val list = attempt { calls.list() } ?: return@Polls
        account = list.accounts.firstOrNull { it.id == id }
        read = true
        if (account?.claimed == true) attempt { calls.places(id) }?.let { places = it }
    }
    val unclaimed = account?.claimed == false
    LaunchedEffect(unclaimed) {
        if (!unclaimed) return@LaunchedEffect
        code = try {
            Result.success(chat.channels.claimCode(id))
        } catch (e: CancellationException) {
            throw e
        } catch (e: Exception) {
            Result.failure(e)
        }
    }
    val a = account
    Page(a?.let { herChannelName(it.kind) } ?: L("Channels"), Modifier.testTag("her-channel-account-page")) {
        if (a == null) {
            if (read) section("missing") { ListRow { T(L("This connection has been removed."), color = colors.secondaryLabel) } }
            else section("loading") { ListRow { Box(Modifier.weight(1f), contentAlignment = Alignment.Center) { ActivityIndicator() } } }
            return@Page
        }
        section(
            "account",
            footerContent = if (a.groupPrivacy) ({
                T(
                    L("Telegram’s group privacy mode is on, so @ mentions in groups don’t reach the bot. Send /setprivacy to @BotFather and choose Disable, or make it a group admin, then add it to the group again."),
                    Modifier.testTag("her-channel-privacy"), color = colors.orange,
                )
            }) else null,
        ) {
            ListRow {
                ChannelMark(a.kind, 34.dp)
                Column(Modifier.weight(1f)) {
                    T(a.username?.let { "${a.name} · @$it" } ?: a.name, style = Type.body)
                    T(accountLine(a, handle = false), Modifier.testTag("her-channel-state"), style = Type.footnote, color = if (a.look.warns) colors.orange else colors.secondaryLabel)
                }
            }
        }
        if (a.kind == HerChannelKind.Weixin && a.problem == "unauthorized") {
            section("rescan", footer = L("The WeChat sign-in has expired. Scan again with the same WeChat to restore it; earlier conversations are kept.")) {
                ButtonRow(L("Scan Again"), id = "her-channel-rescan", center = true) { model.path = model.path + Route.HerChannelAdd("weixin") }
            }
        }
        if (!a.claimed) {
            val c = code
            when {
                c == null -> section("code") { ListRow { Box(Modifier.weight(1f), contentAlignment = Alignment.Center) { ActivityIndicator() } } }
                c.isSuccess -> claimCode(a, c.getOrThrow()) { copyText(context, it, model) }
                else -> section("code") { ListRow { T(c.exceptionOrNull()?.message ?: "", color = colors.orange) } }
            }
        } else {
            section(
                "places", header = L("Places"),
                footer = L("Each place is its own conversation. Her can do as much there as on this computer, with the same memory. Only you can approve actions that need approval."),
            ) {
                val ps = places
                if (ps == null) {
                    ListRow { Box(Modifier.weight(1f), contentAlignment = Alignment.Center) { ActivityIndicator() } }
                } else {
                    for (p in ps) androidx.compose.runtime.key(p.id) {
                        PlaceRow(p, "her-channel-place-${if (p.main) "main" else p.name}") { model.path = model.path + Route.HerChannelPlace(id, p.id) }
                    }
                }
            }
        }
        section(
            "remove",
            footer = L("Once disconnected, Her no longer replies in %@. Each place’s conversation stays on %@.", herChannelWithin(a.kind), machine.machineName),
        ) {
            ButtonRow(removeTitle(a.kind), id = "her-channel-remove", destructive = true, center = true, modifier = Modifier.confirmAnchor(removeFrom)) { removing = true }
        }
    }
    if (removing && a != null) {
        Alert(
            L("Disconnect %@?", herChannelWithin(a.kind)),
            L("Her stops replying in %@, and the app credentials are deleted from %@. Each place’s conversation is kept.", herChannelWithin(a.kind), machine.machineName),
            dismiss = { removing = false },
            buttons = listOf(
                AlertButton(removeTitle(a.kind), AlertButton.Role.DESTRUCTIVE, "her-channel-remove-confirm") {
                    val calls = chat.channels
                    model.scope.launch {
                        try {
                            calls.remove(id)
                            model.show(L("Disconnected"))
                            if (model.path.lastOrNull() == Route.HerChannelAccount(id)) model.path = model.path.dropLast(1)
                        } catch (e: CancellationException) {
                            throw e
                        } catch (e: Exception) {
                            model.show(e.message ?: "")
                        }
                    }
                },
                AlertButton(L("Cancel"), AlertButton.Role.CANCEL),
            ),
            from = removeFrom,
        )
    }
}

/** A place in a line: who or which group, and how it stands. */
private fun placeState(p: HerChannelPlace): String {
    if (p.main) return L("Direct Chat · Main Conversation")
    val parts = mutableListOf(if (p.group) L("Group Chat") else L("Direct Chat"))
    if (p.gone) parts += L("No Longer in the Group")
    if (p.paused) parts += L("Paused")
    return parts.joinToString(" · ")
}

@Composable
private fun PlaceRow(p: HerChannelPlace, id: String, open: () -> Unit) {
    val name = if (p.main) L("You") else p.name
    NavRow(name, id = id, subtitle = placeState(p), leading = {
        Box(Modifier.size(30.dp).background(colors.tertiaryFill, CircleShape), contentAlignment = Alignment.Center) {
            Sym(if (p.group) "person.2.fill" else "person.fill", 15.dp, color = colors.secondaryLabel)
        }
    }, onClick = open)
}

// MARK: - One place

@Composable
fun HerChannelPlacePage(account: String, place: String) {
    HerEnvironmentPage { chat, _ -> androidx.compose.runtime.key(chat, account, place) { HerChannelPlaceList(chat, account, place) } }
}

@Composable
private fun HerChannelPlaceList(chat: HerChat, account: String, key: String) {
    val model = LocalModel.current
    var kind by remember { mutableStateOf(HerChannelKind.Feishu) }
    var place by remember { mutableStateOf<HerChannelPlace?>(null) }
    var read by remember { mutableStateOf(false) }
    var clearing by remember { mutableStateOf(false) }
    var again by remember { mutableIntStateOf(0) }
    val clearFrom = remember { ConfirmAnchor() }
    Polls(chat, again) {
        val calls = chat.channels
        attempt { calls.list() }?.accounts?.firstOrNull { it.id == account }?.let { kind = it.kind }
        val all = attempt { calls.places(account) } ?: return@Polls
        place = all.firstOrNull { it.id == key }
        read = true
    }
    fun write(done: String? = null, action: suspend (HerChannelCalls) -> Unit) {
        val calls = chat.channels
        model.scope.launch {
            try {
                action(calls)
                if (done != null) model.show(done)
            } catch (e: CancellationException) {
                throw e
            } catch (e: Exception) {
                model.show(e.message ?: "")
            }
            again += 1
        }
    }
    val p = place
    val title = p?.let { if (it.main) L("Main Conversation") else it.name } ?: L("Channels")
    Page(title, Modifier.testTag("her-channel-place-page")) {
        if (p == null) {
            if (read) section("missing") { ListRow { T(L("This place no longer exists."), color = colors.secondaryLabel) } }
            else section("loading") { ListRow { Box(Modifier.weight(1f), contentAlignment = Alignment.Center) { ActivityIndicator() } } }
            return@Page
        }
        if (p.gone) section("gone") { ListRow { T(L("Her is no longer in this group. The conversation is kept until you clear it."), color = colors.orange) } }
        val replyTitle = if (p.main) L("Reply to Your Messages") else if (p.group) L("Reply in This Group") else L("Reply to This Person")
        val replyNote = when {
            p.main -> L("When off, Her no longer replies to what you send in %@. The conversation is kept.", herChannelWithin(kind))
            p.group -> L("When off, Her ignores @ mentions in this group. The conversation is kept.")
            else -> L("When off, Her no longer replies to this person. The conversation is kept.")
        }
        section("reply", footer = replyNote) {
            ToggleRow(replyTitle, !p.paused, { on -> write { it.setPaused(account, key, !on) } }, id = "her-channel-reply")
        }
        if (!p.main) {
            section("askers", header = L("People Who Asked"), footer = L("Her ignores everything a blocked person sends in %@.", herChannelWithin(kind))) {
                Column(Modifier.testTag("her-channel-askers")) {
                    if (p.others.isEmpty()) ListRow { T(L("No one has asked anything here yet."), color = colors.secondaryLabel) }
                    for (x in p.others) androidx.compose.runtime.key(x.id) {
                        ListRow {
                            T(x.name, style = Type.body)
                            if (x.blocked) {
                                T(
                                    L("Blocked"), Modifier.background(colors.red.copy(alpha = 0.12f), Capsule).padding(horizontal = 6.dp, vertical = 2.dp),
                                    style = Type.caption.copy(fontWeight = FontWeight.SemiBold), color = colors.red,
                                )
                            }
                            Box(Modifier.weight(1f))
                            Box(
                                Modifier.background(colors.tertiaryFill, Capsule).tap(id = "her-channel-block-${x.name}") { write { it.setBlocked(account, x.id, !x.blocked) } }
                                    .padding(horizontal = 12.dp, vertical = 6.dp),
                            ) {
                                T(if (x.blocked) L("Unblock") else L("Block"), style = Type.subheadline, color = if (x.blocked) colors.accent else colors.red)
                            }
                        }
                    }
                }
            }
            section("clear", footer = herClearNote(p.group, kind)) {
                ButtonRow(L("Clear Conversation"), id = "her-channel-clear", destructive = true, center = true, modifier = Modifier.confirmAnchor(clearFrom)) { clearing = true }
            }
        }
    }
    if (clearing && p != null) {
        Alert(
            L("Clear the conversation in “%@”?", p.name), herClearNote(p.group, kind), dismiss = { clearing = false },
            buttons = listOf(
                AlertButton(L("Clear Conversation"), AlertButton.Role.DESTRUCTIVE, "her-channel-clear-confirm") { write(L("Cleared")) { it.clear(account, key) } },
                AlertButton(L("Cancel"), AlertButton.Role.CANCEL),
            ),
            from = clearFrom,
        )
    }
}

// MARK: - In the conversation

/** A message a channel brought: who asked and where above it, and the group's talk before it folded away below. */
@Composable
fun HerChannelBubble(message: HerChannelMessage, bubble: @Composable () -> Unit) {
    var earlier by remember { mutableStateOf(false) }
    Column(Modifier.fillMaxWidth(), horizontalAlignment = Alignment.End, verticalArrangement = Arrangement.spacedBy(4.dp)) {
        Row(Modifier.testTag("her-asker"), horizontalArrangement = Arrangement.spacedBy(6.dp)) {
            T(message.from, style = Type.caption.copy(fontWeight = FontWeight.SemiBold))
            T(message.place, style = Type.caption, color = colors.secondaryLabel)
        }
        bubble()
        if (message.background.isNotEmpty()) {
            Column(Modifier.widthIn(max = 320.dp).testTag("her-channel-earlier"), horizontalAlignment = Alignment.End) {
                Row(Modifier.tap(label = L("Earlier Messages in the Group")) { earlier = !earlier }, horizontalArrangement = Arrangement.spacedBy(4.dp), verticalAlignment = Alignment.CenterVertically) {
                    T(L("Earlier Messages in the Group"), style = Type.caption, color = colors.secondaryLabel)
                    Sym(if (earlier) "chevron.up" else "chevron.down", 11.dp, color = colors.secondaryLabel)
                }
                if (earlier) T(message.background, Modifier.padding(top = 4.dp), style = Type.footnote, color = colors.secondaryLabel)
            }
        }
    }
}
