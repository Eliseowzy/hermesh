package io.hermesh.android.her

import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.imePadding
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.text.selection.SelectionContainer
import androidx.compose.foundation.verticalScroll
import androidx.compose.runtime.Composable
import androidx.compose.runtime.DisposableEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.text.input.KeyboardType
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.unit.dp
import io.hermesh.android.Haptic
import io.hermesh.android.LocalModel
import io.hermesh.android.Route
import io.hermesh.android.ui.ActivityIndicator
import io.hermesh.android.ui.Capsule
import io.hermesh.android.ui.Divider
import io.hermesh.android.ui.Field
import io.hermesh.android.ui.PresentedSheet
import io.hermesh.android.ui.Rounded
import io.hermesh.android.ui.SheetHeight
import io.hermesh.android.ui.Sym
import io.hermesh.android.ui.T
import io.hermesh.android.ui.Type
import io.hermesh.android.ui.bold
import io.hermesh.android.ui.colors
import io.hermesh.android.ui.monospaced
import io.hermesh.android.ui.tap
import io.hermesh.her.HerConnectWay
import io.hermesh.her.HerConnectorProbe
import io.hermesh.her.HerConnectorSignIn
import io.hermesh.her.HerMachine
import io.hermesh.her.herNewConnectorName
import io.hermesh.kit.L
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.Job
import kotlinx.coroutines.launch
import java.net.URI

private sealed class Step {
    data object Address : Step()
    data object Intro : Step()
    data class Token(val why: HerConnectWay.TokenReason) : Step()
    data class Done(val tools: Int) : Step()
    data class Failed(val why: String) : Step()
}

/**
 * Connects one: an offered entry, or an address of the owner's own (docs/her-connectors-v2-demo.html). It says what
 * connecting means and has one button; her asks the address how it signs in, and the sheet goes on by what she found:
 * added as it is, signed in to with an account in the browser, or asked for a token when there is no account to sign
 * in with. A token can also be the owner's choice. As iOS's HerConnectSheet.swift. shown: false while it goes down.
 */
@Composable
fun HerConnectSheet(state: HerConnectorsState, machine: HerMachine, start: HerCatalogEntry?, found: HerConnectorProbe?, shown: Boolean, close: () -> Unit) {
    val model = LocalModel.current
    val scope = rememberCoroutineScope()
    // The offered entry this is about: the one it opened for, or the one the address typed turned out to be.
    var entry by remember { mutableStateOf(start) }
    var step by remember { mutableStateOf(found?.error?.let { Step.Failed(it) } ?: if (start == null) Step.Address else Step.Intro) }
    // What is under way, in the button's words.
    var busy by remember { mutableStateOf<String?>(null) }
    var name by remember { mutableStateOf(start?.id ?: "") }
    var url by remember { mutableStateOf(start?.url ?: "") }
    var probe by remember { mutableStateOf(found) }
    var token by remember { mutableStateOf("") }
    var work by remember { mutableStateOf<Job?>(null) }
    // Whatever is under way stops when the sheet goes; the list says what came of it.
    DisposableEffect(Unit) { onDispose { work?.cancel() } }
    val title = entry?.name ?: name
    val host = herHost(url)
    val way = probe?.let { HerConnectWay.of(it) } ?: entry?.way ?: HerConnectWay.Open
    val typing = step is Step.Address || step is Step.Token

    fun run(words: String, body: suspend () -> Unit) {
        busy = words
        work = scope.launch {
            try {
                body()
            } catch (e: CancellationException) {
                throw e
            } catch (e: Exception) {
                busy = null
                step = Step.Failed(e.message ?: e.toString())
            }
        }
    }

    fun add(signIn: HerConnectorSignIn) {
        token = ""
        val n = name
        val u = url
        val chat = state.chat
        run(if (signIn == HerConnectorSignIn.OAuth) L("Waiting for the Sign-In…") else L("Connecting…")) {
            val tools = state.calls.add(n, u, signIn) { server -> chat.signIn(n, server) }
            state.load()
            busy = null
            // A sign-in the owner closed leaves the sheet where it was.
            if (tools != null) {
                Haptic.SUCCESS.play()
                step = Step.Done(tools.size)
            }
        }
    }

    /** Goes on by what her found. */
    fun act(f: HerConnectorProbe) {
        when (val w = HerConnectWay.of(f)) {
            HerConnectWay.Open -> add(HerConnectorSignIn.None)
            HerConnectWay.Account -> add(HerConnectorSignIn.OAuth)
            is HerConnectWay.Token -> {
                busy = null
                step = Step.Token(w.reason)
            }
        }
    }

    /**
     * Asks the address how it signs in. For one of the owner's own this ends on what was found, for the owner to read
     * before going on; for an offered entry it goes on at once.
     */
    fun ask() {
        url = url.trim()
        // An address typed that is an offered entry's, not connected yet, is that entry.
        if (entry == null) {
            herCatalogEntryAt(url)?.takeIf { e -> state.shown.none { it.name == e.id } }?.let {
                entry = it
                url = it.url
            }
        }
        val offered = entry != null
        name = entry?.id ?: herNewConnectorName(url, state.shown.map { it.name }.toSet() + herConnectorCatalog.flatMap { g -> g.entries.map { it.id } })
        val n = name
        val u = url
        run(L("Asking %@…", herHost(u))) {
            val f = state.calls.probe(n, u)
            probe = f
            val error = f.error
            when {
                error != null -> {
                    busy = null
                    step = Step.Failed(error)
                }
                offered -> act(f)
                else -> {
                    busy = null
                    step = Step.Intro
                }
            }
        }
    }

    fun go() {
        val p = probe
        if (p != null) act(p) else ask()
    }

    PresentedSheet(shown, close, id = "connect-sheet", height = if (typing) SheetHeight.LARGE else SheetHeight.FITTED) {
        Column(
            Modifier.fillMaxWidth().verticalScroll(rememberScrollState()).imePadding().padding(start = 24.dp, end = 24.dp, top = 28.dp, bottom = 8.dp),
            horizontalAlignment = Alignment.CenterHorizontally,
        ) {
            val buttons: @Composable (String, () -> Unit, String, String, Boolean, () -> Unit) -> Unit = { back, backAction, words, id, disabled, action ->
                SheetButtons(busy, back, { if (busy != null) close() else backAction() }, words, id, disabled, action)
            }
            when (val s = step) {
                Step.Address -> {
                    // An address of the owner's own: only the address; its name comes from it.
                    T(L("Add a Custom Connector"), style = Type.title2.bold, align = TextAlign.Center)
                    Tagline(L("Enter an MCP server’s address. %@ asks it how it signs in.", machine.machineName))
                    val problem = addressProblem(url)
                    FieldBox {
                        Field(
                            url, { url = it }, "https://mcp.example.com/mcp", Modifier.fillMaxWidth(), style = Type.callout.monospaced, id = "connect-address",
                            keyboard = KeyboardType.Uri, corrections = false, enabled = busy == null,
                        )
                    }
                    if (!problem.isNullOrEmpty()) T(problem, Modifier.fillMaxWidth().padding(top = 8.dp), style = Type.footnote, color = colors.red)
                    Fine(L("Connectors that run as a command are added on the Mac."))
                    buttons(L("Cancel"), close, L("Continue"), "connect-continue", problem != null) { ask() }
                }
                Step.Intro -> {
                    HerConnectorTile(entry?.id ?: name, probe?.icon, size = 60.dp)
                    T(title, Modifier.padding(top = 12.dp), style = Type.title2.bold, align = TextAlign.Center)
                    Tagline(entry?.let { L(it.about) } ?: host)
                    Column(Modifier.fillMaxWidth().padding(top = 22.dp), verticalArrangement = Arrangement.spacedBy(16.dp)) {
                        for ((symbol, head, text) in points(way, title, host, machine.machineName)) {
                            Row(horizontalArrangement = Arrangement.spacedBy(14.dp)) {
                                Box(Modifier.width(28.dp), contentAlignment = Alignment.TopCenter) { Sym(symbol, 22.dp, color = colors.label) }
                                Column(verticalArrangement = Arrangement.spacedBy(3.dp)) {
                                    T(head, style = Type.headline)
                                    T(text, style = Type.subheadline, color = colors.secondaryLabel)
                                }
                            }
                        }
                    }
                    Divider(Modifier.padding(top = 18.dp))
                    if (entry == null) {
                        Fine(L("This connector isn’t one Her offers. Only add services you trust: Her does what their tools say."), colors.orange)
                    } else {
                        Fine(L("You can disconnect it at any time, on its page here."))
                    }
                    val goWords = when (way) {
                        HerConnectWay.Account -> L("Sign In and Connect")
                        is HerConnectWay.Token -> L("Continue")
                        HerConnectWay.Open -> L("Connect")
                    }
                    buttons(L("Cancel"), close, goWords, "connect-go", false) { go() }
                    if (busy == null && way == HerConnectWay.Account) {
                        T(
                            L("Connect with a Token Instead"),
                            Modifier.heightIn(min = 44.dp).tap(id = "connect-token-instead") { step = Step.Token(HerConnectWay.TokenReason.CHOSEN) }.padding(vertical = 12.dp),
                            style = Type.footnote, color = colors.secondaryLabel,
                        )
                    }
                }
                is Step.Token -> {
                    HerConnectorTile(entry?.id ?: name, probe?.icon, size = 64.dp)
                    T(L("Connect %@ with a Token", title), Modifier.padding(top = 14.dp), style = Type.title2.bold, align = TextAlign.Center)
                    Tagline(
                        when (s.why) {
                            HerConnectWay.TokenReason.CHOSEN -> L("A token can let Her reach less than your account does.")
                            HerConnectWay.TokenReason.NO_ACCOUNT_SIGN_IN -> L("%@ offers no sign-in with an account.", title)
                            HerConnectWay.TokenReason.REGISTERED_APPS_ONLY -> L("%@ lets only apps registered with it sign in with an account, and Her isn’t one yet.", title)
                        },
                    )
                    FieldBox {
                        Field(
                            token, { token = it }, L("Paste the Token"), Modifier.fillMaxWidth(), style = Type.callout.monospaced, id = "connect-token",
                            corrections = false, secure = true, enabled = busy == null,
                        )
                    }
                    entry?.tokenPage?.let { page ->
                        val context = LocalContext.current
                        T(
                            L("Get a token from %@", title),
                            Modifier.padding(top = 10.dp).tap { io.hermesh.android.onboarding.openURL(context, page) },
                            style = Type.footnote, color = colors.accent,
                        )
                    }
                    Fine(L("It is sent to %@ as Authorization: Bearer and kept on %@; the configuration only refers to it.", host, machine.machineName))
                    val chosen = s.why == HerConnectWay.TokenReason.CHOSEN
                    buttons(if (chosen) L("Back") else L("Cancel"), {
                        if (chosen) {
                            token = ""
                            step = Step.Intro
                        } else {
                            close()
                        }
                    }, L("Connect"), "connect-token-go", token.isBlank()) { add(HerConnectorSignIn.Token(token.trim())) }
                }
                is Step.Done -> {
                    Sym("checkmark.circle.fill", 64.dp, color = colors.green)
                    T(L("Added %@", title), Modifier.padding(top = 12.dp).then(Modifier.tap(id = "connect-done", enabled = false) {}), style = Type.title2.bold, align = TextAlign.Center)
                    Tagline(L("%lld tools · Her can use it now", s.tools.toLong()))
                    buttons(L("View %@", title), {
                        val n = name
                        close()
                        model.path = model.path + Route.HerConnector(n)
                    }, L("Done"), "connect-close", false) { close() }
                }
                is Step.Failed -> {
                    Sym("xmark.circle.fill", 64.dp, color = colors.red)
                    T(L("Couldn’t Connect %@", title), Modifier.padding(top = 12.dp), style = Type.title2.bold, align = TextAlign.Center)
                    SelectionContainer(Modifier.padding(top = 16.dp)) {
                        T(
                            s.why,
                            Modifier.fillMaxWidth().background(colors.fill2, Rounded(14.dp)).padding(12.dp).then(Modifier.tap(id = "connect-failed", enabled = false) {}),
                            style = Type.footnote.monospaced, color = colors.secondaryLabel,
                        )
                    }
                    buttons(if (entry == null) L("Edit the Address") else L("Cancel"), {
                        if (entry == null) {
                            probe = null
                            step = Step.Address
                        } else {
                            close()
                        }
                    }, L("Try Again"), "connect-retry", false) {
                        probe = null
                        ask()
                    }
                }
            }
        }
    }
}

/** What connecting means for the way it signs in: as whom Her acts, when she asks, and where what lets her in is kept. */
private fun points(way: HerConnectWay, title: String, host: String, machine: String): List<Triple<String, String, String>> {
    val asks = Triple("switch.2", L("Her asks before she changes anything"), L("She uses the tools %@ marks as read-only without asking, and asks you before any other.", title))
    return when (way) {
        HerConnectWay.Account -> listOf(
            Triple("person.crop.circle", L("Her acts as you"), L("She can see and do no more there than your account can, and no more than you agree to when you sign in.")),
            asks,
            Triple("lock", L("The sign-in stays on %@", machine), L("You sign in at %@ in this iPhone’s browser. The sign-in is kept on %@, not on this iPhone or Hermesh’s servers.", host, machine)),
        )
        is HerConnectWay.Token -> listOf(
            Triple("key", L("Her acts with a token of yours"), L("She can see and do there what the token allows.")),
            asks,
            Triple("lock", L("The token stays on %@", machine), L("It is sent to %@ and kept on %@, not on this iPhone or Hermesh’s servers.", host, machine)),
        )
        HerConnectWay.Open -> listOf(
            Triple("bolt", L("No sign-in needed"), L("It is open to anyone: Her uses the tools it offers, with no account of yours.")),
            asks,
            Triple("network", L("%@ connects to it", machine), L("%@ reaches %@ itself; nothing passes through Hermesh’s servers.", machine, host)),
        )
    }
}

/** Why the address step can't go on, if it can't: "" while it is empty. */
private fun addressProblem(text: String): String? {
    val u = text.trim()
    if (u.isEmpty()) return ""
    val parsed = runCatching { URI(u) }.getOrNull()
    if (parsed?.scheme == null || parsed.host == null) return L("Enter an address that starts with https://.")
    if (parsed.scheme !in listOf("http", "https")) return L("Only http and https addresses work.")
    return null
}

/** The line under a sheet's title. */
@Composable
private fun Tagline(text: String) = T(text, Modifier.padding(top = 6.dp), style = Type.callout, color = colors.secondaryLabel, align = TextAlign.Center)

/** A sheet's small print. */
@Composable
private fun Fine(text: String, color: Color = colors.secondaryLabel) = T(text, Modifier.fillMaxWidth().padding(top = 12.dp), style = Type.footnote, color = color)

/** A sheet's one field. */
@Composable
private fun FieldBox(content: @Composable () -> Unit) {
    Box(Modifier.padding(top = 20.dp).fillMaxWidth().background(colors.fill2, Rounded(16.dp)).padding(horizontal = 16.dp, vertical = 14.dp)) { content() }
}

/**
 * A step's two buttons side by side: the way back on the left, the way on on the right, which says what is under way
 * while something is. While it is, the way back is Cancel, which stops it and closes the sheet.
 */
@Composable
private fun SheetButtons(busy: String?, back: String, backAction: () -> Unit, words: String, id: String, disabled: Boolean, action: () -> Unit) {
    val p = colors
    Row(Modifier.fillMaxWidth().padding(top = 20.dp), horizontalArrangement = Arrangement.spacedBy(12.dp)) {
        Box(
            Modifier.weight(1f).height(44.dp).background(p.tertiaryFill, Capsule).tap(id = "connect-back", onClick = backAction),
            contentAlignment = Alignment.Center,
        ) { T(if (busy != null) L("Cancel") else back, style = Type.headline, color = p.secondaryLabel, maxLines = 1) }
        val on = !disabled && busy == null
        Row(
            Modifier.weight(1f).height(44.dp).background(if (on || busy != null) p.accent else p.tertiaryFill, Capsule).tap(enabled = on, id = id, onClick = action),
            horizontalArrangement = Arrangement.spacedBy(6.dp, Alignment.CenterHorizontally),
            verticalAlignment = Alignment.CenterVertically,
        ) {
            if (busy != null) ActivityIndicator(size = 16.dp, color = Color.White)
            T(busy ?: words, style = Type.headline, color = if (on || busy != null) Color.White else p.tertiaryLabel, maxLines = 1)
        }
    }
}
