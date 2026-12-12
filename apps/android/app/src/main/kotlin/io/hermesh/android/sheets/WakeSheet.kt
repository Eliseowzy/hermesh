package io.hermesh.android.sheets

import android.content.ClipboardManager
import android.content.Context
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.text.selection.SelectionContainer
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.text.input.KeyboardType
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.unit.dp
import hermesh.local.v1.Local
import io.hermesh.android.LocalModel
import io.hermesh.android.checkWake
import io.hermesh.android.clearWake
import io.hermesh.android.links.wakeReason
import io.hermesh.android.listWakes
import io.hermesh.android.setWake
import io.hermesh.android.ui.ActivityIndicator
import io.hermesh.android.ui.Alert
import io.hermesh.android.ui.AlertButton
import io.hermesh.android.ui.BarButton
import io.hermesh.android.ui.ButtonRow
import io.hermesh.android.ui.ConfirmAnchor
import io.hermesh.android.ui.Field
import io.hermesh.android.ui.LabeledRow
import io.hermesh.android.ui.ListRow
import io.hermesh.android.ui.Page
import io.hermesh.android.ui.Sym
import io.hermesh.android.ui.T
import io.hermesh.android.ui.Type
import io.hermesh.android.ui.colors
import io.hermesh.android.ui.confirmAnchor
import io.hermesh.android.ui.listEnd
import io.hermesh.android.ui.monospaced
import io.hermesh.android.ui.section
import io.hermesh.android.ui.tap
import io.hermesh.kit.APIError
import io.hermesh.kit.L
import io.hermesh.sessions.agoText
import io.hermesh.sessions.dateOf
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.launch
import java.net.URI
import java.time.Instant

// A port of WakeSheet.swift: an agent's doorbell (docs/agent-names.md §7), the webhook Hermesh calls when messages wait
// for the agent, or one of its bots. Here, one is seen, woken once, given another URL and key, or stopped. The key goes
// from here to Hermesh's vault; neither the bot nor its model ever sees it.

private val webhookURL = Regex("https?://[^\\s\"'<>]+")
private val webhookLabels = setOf("post", "to", "key", "header", "authorization:", "authorization", "bearer")

/** A routine's URL and key from what was pasted: one of them, or both at once (Grok's Webhook section copied whole), its labels left out. */
fun splitWebhook(text: String): Pair<String?, String?> {
    val m = webhookURL.find(text) ?: return null to text
    val rest = text.replaceRange(m.range, " ").split(Regex("\\s+")).filter { it.isNotEmpty() }
        .filter { it.lowercase() !in webhookLabels && !it.all { c -> c in ":：-" } }
    return m.value to rest.lastOrNull()
}

private enum class WakeStep { WEBHOOK, CHECK, MANAGE }

@Composable
fun WakeSheet(clientID: String, agent: String, existing: Local.Wake) {
    val model = LocalModel.current
    val scope = rememberCoroutineScope()
    val context = LocalContext.current
    var step by remember { mutableStateOf(WakeStep.MANAGE) }
    var wake by remember { mutableStateOf(existing) }
    var url by remember { mutableStateOf("") }
    var key by remember { mutableStateOf("") }
    var busy by remember { mutableStateOf(false) }
    var check by remember { mutableStateOf<Local.WakeCheck?>(null) }
    var saved by remember { mutableStateOf(false) }
    var secret by remember { mutableStateOf("") }
    var error by remember { mutableStateOf("") }
    var confirmRemove by remember { mutableStateOf(false) }
    val removeFrom = remember { ConfirmAnchor() }
    val name = existing.name
    val who = name.ifEmpty { agent }
    // Grok's routines don't check signatures: their owners never need the signing secret.
    val isGrok = runCatching { URI(url.trim()).host?.endsWith("cursor.sh") }.getOrNull() ?: false

    // As it is now: it may have rung since the list was read.
    LaunchedEffect(Unit) {
        val all = runCatching { model.api?.listWakes(clientID) }.getOrNull() ?: return@LaunchedEffect
        all.firstOrNull { it.name == existing.name }?.let { wake = it }
    }

    // Either box takes both at once.
    fun paste(text: String, intoKey: Boolean) {
        val (u, k) = splitWebhook(text)
        if (u != null && (intoKey || k != null)) {
            url = u
            key = k ?: ""
        } else if (!intoKey) {
            url = text
        } else {
            key = text
        }
    }

    fun clipboard(): String = (context.getSystemService(Context.CLIPBOARD_SERVICE) as ClipboardManager).primaryClip
        ?.takeIf { it.itemCount > 0 }?.getItemAt(0)?.coerceToText(context)?.toString() ?: ""

    fun bearer(): String {
        val k = key.trim()
        return if (k.isEmpty() || k.lowercase().startsWith("bearer ")) k else "Bearer $k"
    }

    fun save(keep: Boolean) {
        val api = model.api ?: return
        step = WakeStep.CHECK
        busy = true
        check = null
        scope.launch {
            try {
                val res = api.setWake(clientID, name, url.trim(), bearer(), keep)
                check = res.check
                saved = res.hasWake()
                secret = res.signingSecret
            } catch (e: CancellationException) {
                throw e
            } catch (e: Throwable) {
                error = (e as? APIError)?.message ?: e.message ?: ""
            } finally {
                busy = false
            }
        }
    }

    fun checkNow() {
        val api = model.api ?: return
        busy = true
        scope.launch {
            runCatching { api.checkWake(clientID, name) }.getOrNull()?.let { res ->
                wake = res.wake
                model.show(if (res.check.ok) L("Webhook verified and working.") else wakeReason(res.check.status, res.check.reason))
            }
            busy = false
        }
    }

    fun remove() {
        val api = model.api ?: return
        scope.launch {
            try {
                api.clearWake(clientID, name)
                model.show(L("No longer waking %@", who))
                model.sheet = null
            } catch (e: CancellationException) {
                throw e
            } catch (e: Throwable) {
                model.show((e as? APIError)?.message ?: e.message ?: "")
            }
        }
    }

    // What a past ring was, and what came of it.
    fun ringText(r: Local.WakeRing, doorbell: String): String {
        val why = when {
            r.check -> L("A try")
            r.`as`.isNotEmpty() && r.`as` != doorbell -> L("New messages for %@", r.`as`)
            else -> L("New messages")
        }
        val what = if (r.status in 200..299) L("it took it") else wakeReason(r.status, "unreachable")
        return "$why · $what"
    }

    Page(L("Wake %@", who), leading = { BarButton("xmark", L("Close"), "close") { model.sheet = null } }) {
        when (step) {
            WakeStep.WEBHOOK -> {
                section(
                    "webhook",
                    header = L("Paste the URL and key"),
                    footer = L("In Grok’s desktop app, open the routine the bot made: in its Webhook section, clicking “POST to” or “key” copies it. Pasting both into either box works too. The key stays in Hermesh; the bot never sees it."),
                ) {
                    ListRow {
                        Field(url, { paste(it, false) }, L("URL (POST to)"), Modifier.weight(1f), id = "wake-url", keyboard = KeyboardType.Uri, corrections = false)
                        T(L("Paste"), Modifier.tap { paste(clipboard(), false) }, color = colors.accent)
                    }
                    // Not a password of the owner's: a plain field, as iOS has it.
                    ListRow {
                        Field(key, { paste(it, true) }, L("Key"), Modifier.weight(1f), id = "wake-key", corrections = false)
                        T(L("Paste"), Modifier.tap { paste(clipboard(), true) }, color = colors.accent)
                    }
                }
                section("try") {
                    ButtonRow(L("Wake It Once"), id = "wake-check", enabled = url.trim().isNotEmpty()) { save(false) }
                }
            }
            WakeStep.CHECK -> {
                section("result") {
                    Column(
                        Modifier.fillMaxWidth().padding(horizontal = 16.dp, vertical = 18.dp),
                        horizontalAlignment = Alignment.CenterHorizontally, verticalArrangement = Arrangement.spacedBy(10.dp),
                    ) {
                        val c = check
                        when {
                            busy -> {
                                ActivityIndicator()
                                T(L("Waking it…"), style = Type.headline, align = TextAlign.Center)
                                T(L("Hermesh wakes it once; it reads any messages already waiting."), style = Type.subheadline, color = colors.secondaryLabel, align = TextAlign.Center)
                            }
                            c?.ok == true -> {
                                Sym("checkmark.circle.fill", 44.dp, color = colors.green)
                                T(L("All Set"), Modifier.testTag("wake-ok"), style = Type.headline, align = TextAlign.Center)
                                T(L("It was just woken once, so it shows one more run. From now on, Hermesh wakes it like this when messages arrive."), style = Type.subheadline, color = colors.secondaryLabel, align = TextAlign.Center)
                                T(L("Each time it’s woken, the bot runs once."), style = Type.footnote, color = colors.secondaryLabel, align = TextAlign.Center)
                            }
                            else -> {
                                Sym("exclamationmark.circle.fill", 44.dp, color = colors.red)
                                T(if (saved) L("Saved, marked as not working") else L("It Didn’t Wake"), style = Type.headline, align = TextAlign.Center)
                                T(c?.let { wakeReason(it.status, it.reason) } ?: error, Modifier.testTag("wake-reason"), style = Type.subheadline, color = colors.secondaryLabel, align = TextAlign.Center)
                            }
                        }
                    }
                }
                if (!busy) {
                    section("next") {
                        if (saved) {
                            ButtonRow(L("Done"), id = "wake-done") { model.sheet = null }
                        } else {
                            ButtonRow(L("Go Back"), id = "wake-back") { step = WakeStep.WEBHOOK }
                            if (check != null) ButtonRow(L("Save Anyway")) { save(true) }
                        }
                    }
                    if (saved && secret.isNotEmpty() && !isGrok) {
                        section("secret", header = L("Signing secret, only for a webhook you wrote yourself that checks signatures (shown this once)")) {
                            ListRow { SelectionContainer { T(secret, style = Type.footnote.monospaced) } }
                        }
                    }
                }
            }
            WakeStep.MANAGE -> {
                section(
                    "status",
                    footerContent = if (wake.state != "on") ({ T(wakeReason(wake.lastStatus, wake.reason), color = colors.red) }) else null,
                ) {
                    LabeledRow(L("Status"), if (wake.state == "on") L("Turned On") else L("Not working"))
                    LabeledRow(L("Webhook")) { T(wake.url, style = Type.body.monospaced, color = colors.secondaryLabel, maxLines = 1) }
                    LabeledRow(L("Waiting messages"), "${wake.waiting}")
                }
                section("recent", header = L("Recent")) {
                    if (wake.recentList.isEmpty()) ListRow { T(L("Not woken yet"), color = colors.secondaryLabel) }
                    for (r in wake.recentList) {
                        LabeledRow(agoText(dateOf(r.at) ?: Instant.EPOCH, model.now), ringText(r, wake.name))
                    }
                }
                section("actions") {
                    ButtonRow(L("Wake It Once"), enabled = !busy) { checkNow() }
                    ButtonRow(L("Replace URL and Key…"), id = "wake-replace") { step = WakeStep.WEBHOOK }
                    ButtonRow(L("Stop Waking…"), id = "wake-remove", destructive = true, modifier = Modifier.confirmAnchor(removeFrom)) { confirmRemove = true }
                }
            }
        }
        listEnd()
    }
    if (confirmRemove) {
        Alert(
            L("Stop waking %@?", who), L("Hermesh stops calling its webhook. Its messages still wait for it."), { confirmRemove = false },
            buttons = listOf(AlertButton(L("Cancel"), AlertButton.Role.CANCEL), AlertButton(L("Stop Waking"), AlertButton.Role.DESTRUCTIVE) { remove() }),
            from = removeFrom,
        )
    }
}
