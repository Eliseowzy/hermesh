package io.hermesh.android.her

import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.text.selection.SelectionContainer
import androidx.compose.runtime.Composable
import androidx.compose.runtime.DisposableEffect
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.text.input.KeyboardType
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import io.hermesh.android.LocalModel
import io.hermesh.android.Route
import io.hermesh.android.session.PanelButton
import io.hermesh.android.session.sceneActive
import io.hermesh.android.ui.ActivityIndicator
import io.hermesh.android.ui.Capsule
import io.hermesh.android.ui.Field
import io.hermesh.android.ui.Rounded
import io.hermesh.android.ui.SmallButton
import io.hermesh.android.ui.Sym
import io.hermesh.android.ui.T
import io.hermesh.android.ui.Type
import io.hermesh.android.ui.colors
import io.hermesh.android.ui.medium
import io.hermesh.android.ui.semibold
import io.hermesh.android.ui.tap
import io.hermesh.her.HerCard
import io.hermesh.her.HerCardShown
import io.hermesh.her.HerMachine
import io.hermesh.her.JSON
import io.hermesh.her.herCardNow
import io.hermesh.her.herCardShown
import io.hermesh.her.herConnectorName
import io.hermesh.kit.L
import kotlinx.coroutines.launch

/**
 * A secure card under Her's words (docs/her-secure-cards.md §4): a lock, what it asks for ("MCP Connection") and the
 * machine it is for, drawn by the app alone, as a message's words can't be. A `connect` card asks to add a connector
 * (or sign in to one again): what the owner types goes into the answer and leaves the page as it is sent; a sign-in
 * then runs on this phone. Once it ended, one line stays. As iOS's HerCards.swift.
 */
@Composable
fun HerSecureCard(chat: HerChat, card: HerCard?, machine: HerMachine) {
    val model = LocalModel.current
    val session = chat.session
    if (card == null || session == null || (card.connect == null && card.siteLogin == null)) {
        Row(horizontalArrangement = Arrangement.spacedBy(6.dp), verticalAlignment = Alignment.CenterVertically) {
            Sym("lock", 13.dp, color = colors.secondaryLabel)
            T(L("Update Hermesh to answer this request"), style = Type.footnote, color = colors.secondaryLabel)
        }
        return
    }
    val scope = rememberCoroutineScope()
    // What the owner typed: never kept past the form, a lost connection, or the card leaving the screen.
    var values by remember { mutableStateOf<Map<String, String>>(emptyMap()) }
    var revealed by remember { mutableStateOf<Set<String>>(emptySet()) }
    var sending by remember { mutableStateOf(false) }
    val here = chat.answered[card.id] != null
    val shown = herCardShown(herCardNow(card, session, chat.answered[card.id], model.now), here)
    val front = sceneActive()
    LaunchedEffect(shown is HerCardShown.Form) { if (shown !is HerCardShown.Form) { values = emptyMap(); revealed = emptySet() } }
    LaunchedEffect(chat.convUp) { if (!chat.convUp) { values = emptyMap(); revealed = emptySet() } }
    // Leaving the app for a password manager keeps what was typed, but hides it again.
    LaunchedEffect(front) { if (!front) revealed = emptySet() }
    DisposableEffect(card.id) { onDispose { values = emptyMap(); revealed = emptySet() } }
    // her waits for the owner to sign in: the browser opens here, once for each answer.
    LaunchedEffect(shown == HerCardShown.SignIn) {
        if (card.connect != null && shown == HerCardShown.SignIn && card.id !in chat.signInStarted) {
            chat.signInStarted.add(card.id)
            chat.signIn(card)
        }
    }
    fun answer(a: JSON) {
        sending = true
        scope.launch {
            chat.answer(card, a)
            sending = false
        }
    }
    fun cancel(signingIn: Boolean) {
        values = emptyMap()
        if (signingIn) chat.stopSignIn(card)
        answer(HerCard.decline)
    }
    val connect = card.connect
    val site = card.siteLogin
    if (connect != null) {
        val name = herConnectorName(connect.name)
        if (shown is HerCardShown.Ended) {
            Row(horizontalArrangement = Arrangement.spacedBy(10.dp), verticalAlignment = Alignment.CenterVertically) {
                EndedConnect(shown.outcome, shown.tools, name, connect.isKeyRotate)
                // Connected: its page is a tap away.
                if (shown.outcome == "done") {
                    SmallButton(L("Manage"), id = "her-card-manage") { model.path = model.path + Route.HerConnector(connect.name) }
                }
            }
            return
        }
        val busy = sending || shown == HerCardShown.Form(null, true)
        val ready = connect.fields.all { (values[it.id] ?: "").isNotBlank() }
        val title = when {
            connect.isKeyRotate -> L("Update key for %@", name)
            connect.reconnect -> L("Her needs to sign in to %@ again", name)
            else -> L("Her wants to connect to %@", name)
        }
        HerCardBox {
            Column(Modifier.padding(14.dp), verticalArrangement = Arrangement.spacedBy(10.dp)) {
                HerCardHeader(L("MCP Connection · %@", machine.machineName), card.askedBy == "her")
                // Who wants to connect to what, then the address or command, large: where what Her sends goes.
                Column(verticalArrangement = Arrangement.spacedBy(2.dp)) {
                    T(title, style = Type.subheadline, color = colors.secondaryLabel)
                    SelectionContainer { T(connect.commandLine ?: connect.host, Modifier.testTag("her-card-target"), style = Type.headline) }
                    if (connect.url.isNotEmpty()) SelectionContainer { T(connect.url, style = Type.caption, color = colors.secondaryLabel) }
                }
                val m = machine.machineName
                val note = when {
                    connect.isCommand && !connect.reconnect && connect.isPackageRunner ->
                        L("Authorizes Her to download and run this package command on %@. Secrets go straight to %@’s credential store and are never shown to the AI model.", m, m)
                    connect.isCommand && !connect.reconnect ->
                        L("Authorizes Her to run this command on %@ as your user. Secrets go straight to %@’s credential store and are never shown to the AI model.", m, m)
                    connect.fields.isEmpty() -> L("Once connected, Her can use its tools and sends them what they need. Only connect services you trust.")
                    else -> L("Encrypted in transit to %@’s credential store and never shown to the AI model. Only connect services you trust.", m)
                }
                T(note, style = Type.subheadline, color = colors.secondaryLabel)
                if (shown == HerCardShown.SignIn) {
                    Row(horizontalArrangement = Arrangement.spacedBy(8.dp), verticalAlignment = Alignment.CenterVertically) {
                        ActivityIndicator()
                        T(L("Waiting for you to sign in and authorize in your browser…"), style = Type.subheadline, color = colors.secondaryLabel)
                    }
                    Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                        PanelButton(L("Cancel"), Modifier.weight(1f), prominent = false, enabled = chat.convUp) { cancel(true) }
                        PanelButton(L("Open Sign-In Page Again"), Modifier.weight(1f), prominent = false, enabled = chat.convUp) { chat.signIn(card) }
                    }
                } else {
                    for (f in connect.fields) {
                        // A secret for her alone: nothing fills, remembers or corrects it.
                        Field(
                            values[f.id] ?: "", { values = values + (f.id to it) }, f.label,
                            Modifier.fillMaxWidth().background(colors.fill2, Rounded(12.dp)).padding(horizontal = 12.dp, vertical = 10.dp),
                            style = Type.body, corrections = false, secure = true, enabled = !busy && chat.convUp,
                        )
                    }
                    if (!chat.convUp) T(L("%@ is offline. Credentials aren’t saved or queued offline.", m), style = Type.footnote, color = colors.secondaryLabel)
                    if (shown is HerCardShown.Form && shown.note != null) SelectionContainer { T(shown.note!!, style = Type.footnote, color = colors.red) }
                    Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                        PanelButton(L("Deny"), Modifier.weight(1f), prominent = false, enabled = chat.convUp, id = "her-card-deny") { cancel(false) }
                        PanelButton(
                            when {
                                busy -> L("Connecting…")
                                connect.isKeyRotate -> L("Update Key")
                                connect.reconnect -> L("Sign In Again")
                                else -> L("Authorize")
                            },
                            Modifier.weight(1f), prominent = true, enabled = !busy && ready && chat.convUp, id = "her-card-connect",
                        ) {
                            val typed = connect.fields.associate { it.id to (values[it.id] ?: "").trim() }
                            val retrying = shown is HerCardShown.Form && shown.note != null
                            values = emptyMap()
                            chat.signInStarted.remove(card.id)
                            sending = true
                            scope.launch {
                                chat.approveConnect(card, typed, retrying)
                                sending = false
                            }
                        }
                    }
                }
            }
        }
    } else if (site != null) {
        when {
            shown is HerCardShown.Ended -> EndedSiteLogin(shown.outcome, site, shown.note)
            site.isChromeTakeover -> HerCardBox {
                val busy = sending || shown == HerCardShown.Form(null, true)
                val tabLine = listOfNotNull(site.tab?.let { L("Tab %@", it) }, site.title, site.browser).filter { it.isNotEmpty() }.joinToString(" · ")
                Column(Modifier.padding(14.dp), verticalArrangement = Arrangement.spacedBy(10.dp)) {
                    HerCardHeader(L("Chrome Sign-In · %@", machine.machineName), card.askedBy == "her")
                    Column(verticalArrangement = Arrangement.spacedBy(2.dp)) {
                        T(L("Confirm Chrome sign-in target"), style = Type.subheadline, color = colors.secondaryLabel)
                        SelectionContainer { T(site.origin, Modifier.testTag("her-card-target"), style = Type.headline) }
                        if (tabLine.isNotEmpty()) SelectionContainer { T(tabLine, style = Type.caption, color = colors.secondaryLabel) }
                    }
                    T(
                        L("Opens this Chrome tab on %@ so you can sign in directly with Chrome’s login or password manager. Model access to the page, screenshots, and debugging is paused while active. Hermesh never reads, stores, or forwards Chrome passwords or cookies, and never auto-submits.", machine.machineName),
                        style = Type.subheadline, color = colors.secondaryLabel,
                    )
                    if (!chat.convUp) T(L("%@ is offline. Secrets are not queued offline.", machine.machineName), style = Type.footnote, color = colors.secondaryLabel)
                    val enabled = !busy && chat.convUp
                    if (shown == HerCardShown.SignIn) {
                        Row(horizontalArrangement = Arrangement.spacedBy(8.dp), verticalAlignment = Alignment.CenterVertically) {
                            ActivityIndicator()
                            T(L("Sign in natively in Chrome. Model access is paused."), style = Type.subheadline, color = colors.secondaryLabel)
                        }
                        Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                            PanelButton(L("Cancel"), Modifier.weight(1f), prominent = false, enabled = enabled, id = "her-card-deny") { cancel(false) }
                            PanelButton(L("Bring Tab to Front"), Modifier.weight(1f), prominent = false, enabled = enabled) { answer(HerCard.takeoverStart) }
                            PanelButton(L("I’m Signed In"), Modifier.weight(1f), prominent = true, enabled = enabled, id = "her-card-done") { answer(HerCard.takeoverDone) }
                        }
                    } else {
                        if (shown is HerCardShown.Form && shown.note != null) SelectionContainer { T(shown.note!!, style = Type.footnote, color = colors.red) }
                        Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                            PanelButton(L("Cancel"), Modifier.weight(1f), prominent = false, enabled = enabled, id = "her-card-deny") { cancel(false) }
                            PanelButton(L("Confirm & Open in Chrome"), Modifier.weight(1f), prominent = true, enabled = enabled, id = "her-card-open") { answer(HerCard.takeoverStart) }
                        }
                    }
                }
            }
            else -> HerCardBox {
                SiteLoginForm(
                    card, site, machine, chat, shown, sending, values, revealed,
                    set = { id, v -> values = values + (id to v) },
                    reveal = { id -> revealed = if (id in revealed) revealed - id else revealed + id },
                    manual = {
                        values = emptyMap()
                        revealed = emptySet()
                        cancel(false)
                    },
                    fill = {
                        val typed = site.fields.associate { f -> f.id to (values[f.id] ?: "").let { if (f.secret) it else it.trim() } }
                        values = emptyMap()
                        revealed = emptySet()
                        answer(card.fill(typed))
                    },
                )
            }
        }
    }
}

/** The card itself: on Her's side, in her bubble's shade, one element to reach. */
@Composable
private fun HerCardBox(content: @Composable () -> Unit) {
    HerSide {
        Box(Modifier.herReply().testTag("her-card")) { content() }
    }
}

@Composable
private fun HerCardHeader(title: String, unasked: Boolean) {
    Row(horizontalArrangement = Arrangement.spacedBy(5.dp), verticalAlignment = Alignment.CenterVertically) {
        Sym("lock.fill", 11.dp, color = colors.secondaryLabel)
        T(title, style = Type.caption, color = colors.secondaryLabel, maxLines = 1)
        if (unasked) {
            Sym("exclamationmark.triangle", 11.dp, color = colors.orange)
            T(L("You didn’t request this"), style = Type.caption, color = colors.orange, maxLines = 1)
        }
    }
}

@Composable
private fun EndedConnect(outcome: String, tools: Int?, name: String, rotated: Boolean) {
    val text = when (outcome) {
        "done" -> when {
            rotated && tools != null -> L("%@ key updated · %lld tools", name, tools.toLong())
            rotated -> L("%@ key updated", name)
            tools != null -> L("%@ connected · %lld tools", name, tools.toLong())
            else -> L("%@ connected", name)
        }
        "failed" -> L("Couldn’t connect to %@", name)
        "declined" -> L("Declined")
        "replaced" -> L("Replaced by a newer request")
        "elsewhere" -> L("Answered on another device")
        else -> L("Expired")
    }
    Row(Modifier.testTag("her-card-ended"), horizontalArrangement = Arrangement.spacedBy(6.dp), verticalAlignment = Alignment.CenterVertically) {
        Sym(if (outcome == "done") "checkmark" else "lock", 13.dp, color = colors.secondaryLabel)
        T(text, style = Type.footnote, color = colors.secondaryLabel)
    }
}

@Composable
private fun EndedSiteLogin(outcome: String, site: HerCard.SiteLogin, note: String?) {
    val host = site.host
    val browser = site.browser?.takeIf { it.isNotEmpty() }
    val text = when (outcome) {
        "done" -> when {
            site.isChromeTakeover -> L("Signed in via Chrome on %@", host)
            site.isAppFill -> if (site.isVerifyOnly) L("Verification submitted in %@", host) else L("Submitted securely in %@", host)
            site.isVerifyOnly -> if (browser != null) L("Verification submitted on %@ (%@)", host, browser) else L("Verification submitted on %@", host)
            browser != null -> L("Sign-in submitted on %@ (%@)", host, browser)
            else -> L("Sign-in submitted on %@", host)
        }
        "failed" -> note ?: when {
            site.isChromeTakeover -> L("Chrome sign-in invalidated on %@", host)
            site.isAppFill -> L("Couldn’t fill fields in %@", host)
            else -> L("Couldn’t fill sign-in for %@", host)
        }
        "declined" -> when {
            site.isChromeTakeover -> L("Cancelled — fall back to manual login")
            site.isAppFill -> L("Switched to manual entry")
            site.isVerifyOnly -> L("Switched to manual verification")
            else -> L("Switched to manual sign-in")
        }
        "replaced" -> L("Replaced by a newer request")
        "elsewhere" -> L("Answered on another device")
        else -> L("Expired")
    }
    Row(Modifier.testTag("her-card-ended"), horizontalArrangement = Arrangement.spacedBy(6.dp), verticalAlignment = Alignment.CenterVertically) {
        Sym(if (outcome == "done") "checkmark.circle.fill" else "lock.fill", 13.dp, color = if (outcome == "done") colors.green else colors.secondaryLabel)
        T(text, style = Type.footnote, color = colors.secondaryLabel)
    }
}

@Composable
private fun SiteLoginForm(
    card: HerCard,
    site: HerCard.SiteLogin,
    machine: HerMachine,
    chat: HerChat,
    shown: HerCardShown,
    sending: Boolean,
    values: Map<String, String>,
    revealed: Set<String>,
    set: (String, String) -> Unit,
    reveal: (String) -> Unit,
    manual: () -> Unit,
    fill: () -> Unit,
) {
    val p = colors
    val busy = sending || shown == HerCardShown.Form(null, true)
    val ready = site.fields.all { f -> (values[f.id] ?: "").let { if (f.secret) it.isNotEmpty() else it.isNotBlank() } }
    val appFill = site.isAppFill
    val verifyOnly = site.isVerifyOnly
    val https = !appFill && site.origin.startsWith("https://")
    val safe = https || appFill
    val meta = if (appFill) {
        listOfNotNull(site.title, machine.machineName).filter { it.isNotEmpty() }.joinToString(" · ")
    } else {
        "${site.browser?.takeIf { it.isNotEmpty() } ?: L("Built-in Browser")} · ${machine.machineName}"
    }
    val enabled = !busy && chat.convUp
    Column {
        Column(Modifier.padding(14.dp), verticalArrangement = Arrangement.spacedBy(12.dp)) {
            Row(horizontalArrangement = Arrangement.spacedBy(10.dp), verticalAlignment = Alignment.CenterVertically) {
                Box(Modifier.size(36.dp).background(if (safe) p.green.copy(alpha = 0.14f) else p.fill2, Rounded(10.dp)), contentAlignment = Alignment.Center) {
                    Sym(if (appFill) "macwindow" else if (https) "checkmark.shield.fill" else "lock.fill", 17.dp, color = if (safe) p.green else p.secondaryLabel)
                }
                Column(verticalArrangement = Arrangement.spacedBy(2.dp)) {
                    Row(horizontalArrangement = Arrangement.spacedBy(6.dp), verticalAlignment = Alignment.CenterVertically) {
                        SelectionContainer(Modifier.weight(1f, fill = false)) {
                            T(site.host, Modifier.testTag("her-card-target"), style = Type.headline, maxLines = 1, overflow = TextOverflow.MiddleEllipsis)
                        }
                        if (safe) {
                            T(
                                if (appFill) L("App") else "HTTPS",
                                Modifier.background(p.green.copy(alpha = 0.14f), Capsule).padding(horizontal = 6.dp, vertical = 2.dp),
                                style = Type.caption2.semibold, color = p.green, maxLines = 1,
                            )
                        }
                    }
                    T(meta, style = Type.caption, color = p.secondaryLabel, maxLines = 1)
                }
            }
            if (card.askedBy == "her") {
                Row(
                    Modifier.fillMaxWidth().background(p.orange.copy(alpha = 0.14f), Rounded(10.dp)).padding(horizontal = 10.dp, vertical = 6.dp),
                    horizontalArrangement = Arrangement.spacedBy(5.dp),
                    verticalAlignment = Alignment.CenterVertically,
                ) {
                    Sym("exclamationmark.triangle.fill", 12.dp, color = p.orange)
                    T(L("You didn’t request this"), style = Type.caption.medium, color = p.orange)
                }
            }
            Column(verticalArrangement = Arrangement.spacedBy(9.dp)) {
                for (f in site.fields) {
                    if (f.secret) {
                        val isShown = f.id in revealed
                        Row(
                            Modifier.fillMaxWidth().background(p.fill2, Rounded(12.dp)).padding(start = 12.dp, end = 6.dp, top = 7.dp, bottom = 7.dp),
                            verticalAlignment = Alignment.CenterVertically,
                        ) {
                            Field(
                                values[f.id] ?: "", { set(f.id, it) }, f.label, Modifier.weight(1f),
                                style = Type.body, corrections = false, secure = !isShown, enabled = enabled,
                                keyboard = if (f.kind == "one_time_code") KeyboardType.NumberPassword else KeyboardType.Password,
                            )
                            Box(
                                Modifier.size(28.dp).tap(enabled = enabled, label = if (isShown) L("Hide password") else L("Show password")) { reveal(f.id) },
                                contentAlignment = Alignment.Center,
                            ) { Sym(if (isShown) "eye.slash" else "eye", 15.dp, color = p.secondaryLabel) }
                        }
                    } else {
                        Field(
                            values[f.id] ?: "", { set(f.id, it) }, f.label,
                            Modifier.fillMaxWidth().background(p.fill2, Rounded(12.dp)).padding(horizontal = 12.dp, vertical = 10.dp),
                            style = Type.body, corrections = false, enabled = enabled,
                            keyboard = if (f.kind == "email") KeyboardType.Email else KeyboardType.Text,
                        )
                    }
                }
            }
            if (!chat.convUp) T(L("%@ is offline. Credentials aren’t saved or queued offline.", machine.machineName), style = Type.footnote, color = p.secondaryLabel)
            if (shown is HerCardShown.Form && shown.note != null) SelectionContainer { T(shown.note!!, style = Type.footnote, color = p.red) }
            Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                PanelButton(
                    if (appFill) L("Enter Manually") else if (verifyOnly) L("Verify Manually") else L("Sign In Manually"),
                    Modifier.weight(1f), prominent = false, enabled = chat.convUp, id = "her-card-deny",
                ) { manual() }
                PanelButton(
                    if (busy) {
                        if (verifyOnly) L("Verifying…") else if (appFill) L("Submitting…") else L("Signing in…")
                    } else {
                        if (verifyOnly) L("Fill & Verify") else if (appFill) L("Fill & Submit") else L("Fill & Sign In")
                    },
                    Modifier.weight(1f), prominent = true, enabled = enabled && ready, id = "her-card-fill",
                ) { fill() }
            }
        }
        Box(Modifier.fillMaxWidth().height(0.5.dp).background(p.separator))
        Row(
            Modifier.fillMaxWidth().background(p.fill).padding(horizontal = 14.dp, vertical = 9.dp),
            horizontalArrangement = Arrangement.spacedBy(6.dp),
            verticalAlignment = Alignment.CenterVertically,
        ) {
            Sym("lock.fill", 10.dp, color = p.green)
            T(
                if (appFill) L("Filled directly into app · never saved or seen by AI") else L("Filled directly · never saved or seen by AI"),
                style = Type.caption, color = p.secondaryLabel, maxLines = 2,
            )
        }
    }
}
