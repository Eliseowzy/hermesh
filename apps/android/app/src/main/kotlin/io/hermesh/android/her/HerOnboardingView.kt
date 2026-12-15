package io.hermesh.android.her

import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.text.selection.SelectionContainer
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.alpha
import androidx.compose.ui.platform.LocalConfiguration
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.selected
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import io.hermesh.android.onboarding.openURL
import io.hermesh.android.ui.ButtonLook
import io.hermesh.android.ui.Capsule
import io.hermesh.android.ui.Divider
import io.hermesh.android.ui.Field
import io.hermesh.android.ui.Rounded
import io.hermesh.android.ui.SmallButton
import io.hermesh.android.ui.Sym
import io.hermesh.android.ui.T
import io.hermesh.android.ui.Type
import io.hermesh.android.ui.colors
import io.hermesh.android.ui.semibold
import io.hermesh.android.ui.tap
import io.hermesh.her.HerMachine
import io.hermesh.her.HerOnboarding
import io.hermesh.her.herKeyChoices
import io.hermesh.her.herKeyPage
import io.hermesh.her.herPlanChoices
import io.hermesh.kit.L
import kotlinx.coroutines.launch
import java.net.URI

/** A Token Plan by the name the app gives it, and the line that tells it from the others. */
fun herPlanTitle(id: String): Pair<String, String>? = when (id) {
    "bailian-token-plan" -> L("Bailian Token Plan") to L("Alibaba Cloud · multi-model")
    "tencent-token-plan" -> L("Tencent Cloud Token Plan") to L("General and Hy share a key")
    "volcengine-agent-plan" -> L("Volcengine Ark Agent Plan") to L("Agent Plan key only")
    "volcengine-coding-plan" -> L("Volcengine Ark Coding Plan") to L("Coding Plan key only")
    "zai-coding-plan" -> L("Z.ai GLM Coding Plan") to L("International account")
    "zhipu-coding-plan" -> L("Zhipu GLM Coding Plan") to L("China account")
    "opencode-go" -> L("OpenCode Go") to L("OpenCode subscription · multi-model")
    else -> null
}

/**
 * Her's onboarding in the conversation while no model works there (HerOnboarding): Her's messages, written by the app,
 * and the owner's, a quiet list of choices under Her's last one, and a masked field for a key that goes to her and
 * nowhere else. Once done, one quiet line and Her's first words. As iOS's HerOnboardingView.swift.
 */
@Composable
fun HerOnboardingView(chat: HerChat, flow: HerOnboarding, machine: HerMachine) {
    val p = colors
    val language = LocalConfiguration.current.locales[0].language
    fun provider(id: String): String = herPlanTitle(id)?.first ?: chat.models.provider(id)?.name(language) ?: id
    val name = chat.bot?.name ?: "Her"
    val m = machine.machineName
    fun folds(text: String) = text.length > 60 || text.contains('\n')
    fun text(s: HerOnboarding.Said): String = when (s) {
        HerOnboarding.Said.Greeting -> L("Hi, I’m %@. I work on %@. Before we start, I need a model to think and answer with. Pick a way to connect one.", name, m)
        HerOnboarding.Said.Browser -> L("I’ve opened ChatGPT’s sign-in page. Come back here once you’ve signed in.")
        is HerOnboarding.Said.SignedIn -> s.account?.let { L("Connected to ChatGPT (%@).", it) } ?: L("Connected to ChatGPT.")
        is HerOnboarding.Said.SignInFailed -> L("I couldn’t connect to ChatGPT this time. You can try again, or pick another way.")
        HerOnboarding.Said.SignInCancelled -> L("Sign-in cancelled. You can try again, or pick another way.")
        HerOnboarding.Said.WhichWay -> L("Sure. Which way instead?")
        HerOnboarding.Said.WhichProvider -> L("Which provider?")
        HerOnboarding.Said.WhichPlan -> L("Which plan?")
        is HerOnboarding.Said.PasteKey ->
            L("Paste your %@ API key below. It’s kept only in %@’s credential store: it won’t show in our conversation, and it’s never sent to the model.", provider(s.provider), m)
        // Short words of the provider's go inside Her's sentence; long ones under it.
        is HerOnboarding.Said.KeyRejected -> if (folds(s.message)) {
            L("%@ didn’t accept this key. Paste it again?", provider(s.provider))
        } else {
            L("%@ didn’t accept this key: %@. Paste it again?", provider(s.provider), s.message.trim { it in ".。!！ \n" })
        }
        is HerOnboarding.Said.KeyFailed -> L("I couldn’t save the key on %@. Try again?", m)
        // A Token Plan's key is checked only by the first reply (her has nothing to ask before).
        is HerOnboarding.Said.KeyUnverified -> if (chat.models.provider(s.provider)?.plan == true) {
            L("Saved. A plan’s key can only be checked on the first reply.")
        } else {
            L("Saved. I couldn’t check the key with %@ yet, so let’s carry on.", provider(s.provider))
        }
        HerOnboarding.Said.OwnerChatGPT -> L("Sign In with ChatGPT")
        HerOnboarding.Said.OwnerPlan -> L("Connect a Token Plan")
        HerOnboarding.Said.OwnerKey -> L("Enter an API Key")
        HerOnboarding.Said.OwnerOtherWay -> L("Try Another Way")
        is HerOnboarding.Said.OwnerProvider -> provider(s.provider)
    }
    // An error's own words, under Her's.
    fun detail(s: HerOnboarding.Said): String? = when (s) {
        is HerOnboarding.Said.SignInFailed -> s.message.ifEmpty { null }
        is HerOnboarding.Said.KeyFailed -> s.message.ifEmpty { null }
        is HerOnboarding.Said.KeyRejected -> if (folds(s.message)) s.message else null
        else -> null
    }
    Column(Modifier.fillMaxWidth().testTag("her-onboarding")) {
        val done = flow.done
        if (done != null) {
            val connected = when (val c = flow.connected) {
                HerOnboarding.Connected.ChatGPT -> "ChatGPT"
                is HerOnboarding.Connected.Key -> provider(c.provider)
                null -> provider(done.model.substringBefore('/'))
            }
            Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.spacedBy(5.dp, Alignment.CenterHorizontally), verticalAlignment = Alignment.CenterVertically) {
                Sym("checkmark", 12.dp, color = p.secondaryLabel)
                T(L("Connected to %@", connected), style = Type.footnote, color = p.secondaryLabel)
            }
            Column(Modifier.padding(top = 13.dp)) {
                HerWords(L("All set. I’ll talk with you using %@; you can change it in Assistant Settings. What can I do for you?", chat.models.title(done.model)))
            }
            return@Column
        }
        val controls = flow.controls
        flow.said.forEachIndexed { i, s ->
            val top = if (i == 0) 0.dp else herGap(s.byOwner == flow.said[i - 1].byOwner)
            Column(Modifier.padding(top = top)) {
                if (s.byOwner) {
                    HerBubble(text(s), emptyList(), emptyList())
                } else {
                    // Her's words in her bubble, an error's words with them; what can be done under it.
                    Column(verticalArrangement = Arrangement.spacedBy(8.dp)) {
                        HerSide {
                            Column(Modifier.herReply().padding(horizontal = 14.dp, vertical = 9.dp), verticalArrangement = Arrangement.spacedBy(4.dp)) {
                                T(text(s), style = Type.body.copy(lineHeight = 25.sp))
                                detail(s)?.let { SelectionContainer { T(it, style = Type.caption, color = p.secondaryLabel, maxLines = 4) } }
                            }
                        }
                        controls[i]?.let { HerOnboardingControl(chat, flow, machine, it, s, ::provider) }
                    }
                }
            }
        }
        if (flow.step == HerOnboarding.Step.CONNECTING) {
            Column(Modifier.padding(top = herGap(flow.said.lastOrNull()?.byOwner == false))) { HerTyping() }
        }
    }
}

@Composable
private fun HerOnboardingControl(chat: HerChat, flow: HerOnboarding, machine: HerMachine, c: HerOnboarding.Control, under: HerOnboarding.Said, provider: (String) -> String) {
    val busy = flow.step == HerOnboarding.Step.CHECKING
    // The provider or Token Plan whose key is asked for: checked in its list.
    val asked = if (flow.step == HerOnboarding.Step.KEY || flow.step == HerOnboarding.Step.CHECKING) flow.provider else null
    @Composable
    fun otherWay() {
        T(
            L("Try Another Way"),
            Modifier.heightIn(min = 32.dp).tap(enabled = !busy, id = "her-other-way") { chat.flow = chat.flow?.otherWay() }.padding(top = 6.dp).alpha(if (busy) 0.4f else 1f),
            style = Type.footnote, color = colors.accent,
        )
    }
    when (c) {
        HerOnboarding.Control.WAYS -> {
            // The ways, each with what it takes.
            val rows = buildList {
                add(HerChoiceRow("chatgpt", L("Sign In with ChatGPT"), L("Use your ChatGPT subscription; you sign in in your browser")) { chat.signInChatGPT() })
                // An older her has no Token Plans.
                if (herPlanChoices(chat.models.providers).isNotEmpty()) {
                    add(HerChoiceRow("plan", L("Connect a Token Plan"), L("A model plan you subscribe to, such as Bailian, Volcengine Ark or GLM")) { chat.flow = chat.flow?.choosePlan() })
                }
                add(HerChoiceRow("key", L("Enter an API Key"), L("A key from DeepSeek, OpenAI, Anthropic and others")) { chat.flow = chat.flow?.chooseKey() })
            }
            HerConnectChoices(rows)
            if (under == HerOnboarding.Said.Greeting) T(L("Keys and sign-ins stay on %@", machine.machineName), style = Type.caption, color = colors.tertiaryLabel)
        }
        HerOnboarding.Control.BROWSER -> {
            T(
                L("Try Another Way"),
                Modifier.border(1.dp, colors.fill3, Capsule).tap(id = "her-stop-chatgpt") { chat.stopChatGPT() }.padding(horizontal = 14.dp, vertical = 8.dp),
                style = Type.subheadline.semibold,
            )
        }
        HerOnboarding.Control.PROVIDERS -> {
            HerConnectChoices(herKeyChoices(chat.models.providers).map { pr -> HerChoiceRow(pr.id, provider(pr.id), null, pr.id == asked) { chat.flow = chat.flow?.pickProvider(pr.id) } }, enabled = !busy)
            otherWay()
        }
        HerOnboarding.Control.PLANS -> {
            HerConnectChoices(
                herPlanChoices(chat.models.providers).map { pr -> HerChoiceRow(pr.id, provider(pr.id), herPlanTitle(pr.id)?.second, pr.id == asked) { chat.flow = chat.flow?.pickProvider(pr.id) } },
                enabled = !busy,
            )
            otherWay()
        }
        HerOnboarding.Control.KEY -> flow.provider?.let { pr ->
            HerSide { HerKeyField(chat, herKeyPage(pr, chat.models.provider(pr)?.keyPage), provider(pr), busy) }
        }
    }
}

private class HerChoiceRow(val id: String, val title: String, val note: String?, val current: Boolean = false, val pick: () -> Unit)

/**
 * What to connect, as a quiet list under Her's message (drawn as Her's secure cards are): a name, a line under it when
 * the names alone don't tell the choices apart, a check on the one picked.
 */
@Composable
private fun HerConnectChoices(rows: List<HerChoiceRow>, enabled: Boolean = true) {
    val p = colors
    HerSide {
        Column(Modifier.herReply().alpha(if (enabled) 1f else 0.5f)) {
            rows.forEachIndexed { i, r ->
                if (i > 0) Divider(inset = 16.dp)
                Row(
                    Modifier.fillMaxWidth().tap(enabled = enabled, id = "her-choice-${r.id}", label = r.title, pressedAlpha = 1f, onClick = r.pick)
                        .semantics { selected = r.current; r.note?.let { contentDescription = r.title + ", " + it } }
                        .padding(horizontal = 16.dp, vertical = 12.dp),
                    horizontalArrangement = Arrangement.spacedBy(12.dp),
                    verticalAlignment = Alignment.CenterVertically,
                ) {
                    Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(2.dp)) {
                        T(r.title, style = Type.body)
                        r.note?.let { T(it, style = Type.footnote, color = p.secondaryLabel) }
                    }
                    Sym(if (r.current) "checkmark" else "chevron.right", 13.dp, color = if (r.current) p.accent else p.tertiaryLabel)
                }
            }
        }
    }
}

/** A provider's key, typed where only her gets it (auth/set), emptied as it is saved. */
@Composable
private fun HerKeyField(chat: HerChat, page: URI?, name: String, busy: Boolean) {
    val context = LocalContext.current
    val scope = rememberCoroutineScope()
    var key by remember { mutableStateOf("") }
    fun save() {
        val k = key.trim()
        if (k.isEmpty() || busy) return
        key = ""
        scope.launch { chat.saveKey(k) }
    }
    Column(verticalArrangement = Arrangement.spacedBy(8.dp)) {
        Row(horizontalArrangement = Arrangement.spacedBy(8.dp), verticalAlignment = Alignment.CenterVertically) {
            Field(
                key, { key = it }, L("API Key"),
                Modifier.weight(1f).background(colors.fill2, Rounded(12.dp)).padding(horizontal = 12.dp, vertical = 10.dp)
                    .semantics { contentDescription = L("%@ API key", name) },
                style = Type.body, id = "her-key", corrections = false, done = ::save, secure = true, enabled = !busy,
            )
            SmallButton(if (busy) L("Checking…") else L("Save"), look = ButtonLook.PROMINENT, enabled = !busy && key.isNotBlank(), id = "her-key-save") { save() }
        }
        if (page != null) {
            T(L("Get a key from %@", name), Modifier.tap { openURL(context, page.toString()) }.padding(vertical = 4.dp), style = Type.footnote, color = colors.accent)
        }
    }
}
