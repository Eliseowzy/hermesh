package io.hermesh.android.session

import androidx.compose.animation.AnimatedContent
import androidx.compose.animation.core.tween
import androidx.compose.animation.fadeIn
import androidx.compose.animation.fadeOut
import androidx.compose.animation.slideInHorizontally
import androidx.compose.animation.togetherWith
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.gestures.detectHorizontalDragGestures
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxHeight
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.text.BasicTextField
import androidx.compose.foundation.text.InlineTextContent
import androidx.compose.foundation.text.KeyboardActions
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.foundation.text.appendInlineContent
import androidx.compose.runtime.Composable
import androidx.compose.runtime.DisposableEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.mutableStateMapOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.focus.onFocusChanged
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.SolidColor
import androidx.compose.ui.input.pointer.pointerInput
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.platform.LocalFocusManager
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.semantics.selected
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.Placeholder
import androidx.compose.ui.text.PlaceholderVerticalAlign
import androidx.compose.ui.text.TextStyle
import androidx.compose.ui.text.buildAnnotatedString
import androidx.compose.ui.text.input.ImeAction
import androidx.compose.ui.text.input.KeyboardType
import androidx.compose.ui.text.input.PasswordVisualTransformation
import androidx.compose.ui.text.input.VisualTransformation
import androidx.compose.ui.text.rememberTextMeasurer
import androidx.compose.ui.text.withStyle
import androidx.compose.ui.unit.dp
import hermesh.session.v1.SessionOuterClass.Answer
import hermesh.session.v1.SessionOuterClass.Question
import hermesh.session.v1.SessionOuterClass.QuestionItem
import hermesh.session.v1.SessionOuterClass.Session
import io.hermesh.android.LocalModel
import io.hermesh.android.hideKeyboard
import io.hermesh.android.ui.AgentLogo
import io.hermesh.android.ui.Capsule
import io.hermesh.android.ui.Rounded
import io.hermesh.android.ui.Sym
import io.hermesh.android.ui.T
import io.hermesh.android.ui.Type
import io.hermesh.android.ui.colors
import io.hermesh.android.ui.glass
import io.hermesh.android.ui.medium
import io.hermesh.android.ui.monospacedDigits
import io.hermesh.android.ui.semibold
import io.hermesh.android.ui.tap
import io.hermesh.kit.L
import io.hermesh.sessions.ParsedOptionLabel
import io.hermesh.sessions.agentTitle
import io.hermesh.sessions.applyQuestionChoice
import io.hermesh.sessions.applyQuestionCustomText
import io.hermesh.sessions.dateOf
import io.hermesh.sessions.isQuestionItemAnswered
import io.hermesh.sessions.isQuestionReady
import io.hermesh.sessions.minutesLeft
import io.hermesh.sessions.nextAutoQuestionStep
import io.hermesh.sessions.nextManualQuestionStep
import io.hermesh.sessions.parseOptionLabel
import kotlinx.coroutines.Job
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch

// The agent's question, inline at the bottom of the conversation, so the page scrolls as one surface. Several
// questions show one at a time with a stepper at the top. A port of QuestionPanel.swift.

@Composable
fun QuestionPanel(
    session: Session,
    question: Question,
    setTyping: (Boolean) -> Unit = {},
    answer: (suspend (List<Answer>, Boolean) -> Unit)? = null,
) {
    val model = LocalModel.current
    val p = colors
    val scope = rememberCoroutineScope()
    val focus = LocalFocusManager.current
    val items = question.itemsList
    val count = items.size
    if (count == 0) return
    var step by remember(question.questionId) { mutableIntStateOf(0) }
    var forward by remember { mutableStateOf(true) }
    val picked = remember(question.questionId) { mutableStateMapOf<String, Set<String>>() }
    val text = remember(question.questionId) { mutableStateMapOf<String, String>() }
    var sending by remember { mutableStateOf(false) }
    var typing by remember { mutableStateOf(false) }
    var advanceTask by remember { mutableStateOf<Job?>(null) }
    val idx = step.coerceIn(0, count - 1)
    val multi = count > 1
    val ready = isQuestionReady(items, picked, text)
    val it = items[idx]
    val curAnswered = isQuestionItemAnswered(it, picked, text)
    val nextStep = nextManualQuestionStep(items, picked, text, idx)

    DisposableEffect(Unit) {
        onDispose {
            advanceTask?.cancel()
            setTyping(false)
        }
    }
    fun stopTyping() {
        typing = false
        focus.clearFocus()
    }
    fun go(target: Int) {
        if (target < 0 || target >= count || target == idx) return
        advanceTask?.cancel()
        stopTyping()
        forward = target > idx
        step = target
    }
    fun choose(item: QuestionItem, label: String) {
        if (sending) return
        advanceTask?.cancel()
        stopTyping()
        applyQuestionChoice(item, label, picked, text)
        if (!item.multiSelect && multi) {
            val next = nextAutoQuestionStep(items, picked, text, idx) ?: return
            advanceTask = scope.launch {
                delay(180)
                forward = next > idx
                step = next
            }
        }
    }
    fun send(decline: Boolean) {
        advanceTask?.cancel()
        stopTyping()
        hideKeyboard()
        sending = true
        val answers = if (decline) emptyList() else items.filter { q -> isQuestionItemAnswered(q, picked, text) }.map { q ->
            Answer.newBuilder().setItemId(q.id)
                .addAllSelected(q.optionsList.map { o -> o.label }.filter { l -> l in (picked[q.id] ?: emptySet()) })
                .setText((text[q.id] ?: "").trim()).build()
        }
        scope.launch {
            if (answer != null) answer(answers, decline) else model.answer(session, answers, decline)
            sending = false
        }
    }

    val density = LocalDensity.current
    val swipe = with(density) { 42.dp.toPx() }
    val shift = with(density) { 14.dp.roundToPx() }
    Column(
        Modifier.fillMaxWidth().background(p.reply, Rounded(22.dp)).border(0.5.dp, p.separator, Rounded(22.dp)).padding(14.dp).testTag("question")
            .pointerInput(multi, idx, count) {
                var dx = 0f
                detectHorizontalDragGestures(onDragStart = { dx = 0f }, onDragEnd = {
                    if (multi && !typing && !sending) {
                        if (dx < -swipe && idx + 1 < count) go(idx + 1) else if (dx > swipe && idx > 0) go(idx - 1)
                    }
                }) { _, amount -> dx += amount }
            },
        verticalArrangement = Arrangement.spacedBy(11.dp),
    ) {
        // Who asks, and the stepper (or the time left) at the end.
        Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(8.dp)) {
            Row(Modifier.weight(1f), verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(6.dp)) {
                AgentLogo(session.agent, 18.dp)
                T(L("%@ asks", agentTitle(session.agent)), style = Type.caption.medium, color = p.secondaryLabel, maxLines = 1)
                val expires = if (question.hasExpiresAt()) dateOf(question.expiresAt) else null
                if (multi && expires != null) {
                    T("·", style = Type.caption, color = p.tertiaryLabel)
                    T(minutesLeft(expires, model.now), style = Type.caption.monospacedDigits, color = p.orange, maxLines = 1)
                }
            }
            if (multi) {
                Row(Modifier.background(p.fill2, Capsule).padding(horizontal = 4.dp, vertical = 2.dp), verticalAlignment = Alignment.CenterVertically) {
                    StepperArrow("chevron.left", L("Previous"), "question-previous", idx > 0 && !sending) { go(idx - 1) }
                    T("${idx + 1}/$count", Modifier.padding(horizontal = 4.dp).testTag("question-step"), style = Type.caption.semibold.monospacedDigits)
                    StepperArrow("chevron.right", L("Next"), "question-next", idx + 1 < count && !sending) { go(idx + 1) }
                }
            } else {
                val expires = if (question.hasExpiresAt()) dateOf(question.expiresAt) else null
                if (expires != null) T(minutesLeft(expires, model.now), style = Type.caption.monospacedDigits, color = p.orange, maxLines = 1)
            }
        }

        AnimatedContent(
            it,
            transitionSpec = {
                (fadeIn(tween(220)) + slideInHorizontally(tween(220)) { if (forward) shift else -shift }) togetherWith fadeOut(tween(160))
            },
            contentKey = { q -> q.id },
            label = "question-item",
        ) { item ->
            ItemBody(
                item, picked[item.id] ?: emptySet(), text[item.id] ?: "", sending, multi, ready,
                choose = { l -> choose(item, l) },
                setText = { v ->
                    advanceTask?.cancel()
                    applyQuestionCustomText(item, v, picked, text)
                },
                onFocus = { f ->
                    typing = f
                    setTyping(f)
                },
                submit = {
                    val next = nextManualQuestionStep(items, picked, text, idx)
                    if (!ready && multi && isQuestionItemAnswered(item, picked, text) && next != null) go(next)
                    else if (ready) send(false)
                    else stopTyping()
                },
            )
        }

        // Don't Answer beside the main action: Answer, or on to the next question.
        Row(Modifier.padding(top = 2.dp), horizontalArrangement = Arrangement.spacedBy(10.dp)) {
            PanelButton(L("Don’t Answer"), Modifier.weight(1f), prominent = false, enabled = !sending, id = "decline") { send(true) }
            when {
                !ready && multi && curAnswered && nextStep != null ->
                    PanelButton(L("Continue"), Modifier.weight(1f), prominent = true, enabled = !sending, id = "question-continue") { go(nextStep) }
                !ready && multi && it.optional && nextStep != null ->
                    PanelButton(L("Skip"), Modifier.weight(1f), prominent = false, enabled = !sending, id = "question-skip") { go(nextStep) }
                else -> PanelButton(L("Answer"), Modifier.weight(1f), prominent = true, enabled = !sending && ready, id = "answer") { send(false) }
            }
        }
    }
}

@Composable
private fun StepperArrow(symbol: String, label: String, id: String, enabled: Boolean, onClick: () -> Unit) {
    Box(Modifier.size(26.dp, 24.dp).tap(enabled = enabled, id = id, label = label, onClick = onClick), contentAlignment = Alignment.Center) {
        Sym(symbol, 12.dp, color = if (enabled) colors.label else colors.tertiaryLabel)
    }
}

/** A panel's action, its share of the row: glass, or the accent's (glassProminent). */
@Composable
fun PanelButton(title: String, modifier: Modifier = Modifier, prominent: Boolean, enabled: Boolean = true, id: String? = null, onClick: () -> Unit) {
    val p = colors
    Box(
        modifier.height(44.dp)
            .then(if (prominent) Modifier.background(if (enabled) p.accent else p.tertiaryFill, Capsule) else Modifier.glass(Capsule))
            .tap(enabled = enabled, id = id, label = title, onClick = onClick),
        contentAlignment = Alignment.Center,
    ) {
        T(title, style = Type.body.medium, color = if (!enabled) p.tertiaryLabel else if (prominent) Color.White else p.label, maxLines = 1)
    }
}

@Composable
private fun ItemBody(
    it: QuestionItem,
    picked: Set<String>,
    typed: String,
    sending: Boolean,
    multi: Boolean,
    ready: Boolean,
    choose: (String) -> Unit,
    setText: (String) -> Unit,
    onFocus: (Boolean) -> Unit,
    submit: () -> Unit,
) {
    val p = colors
    val cleanHeader = it.header.trim()
    val cleanText = it.text.trim()
    Column(verticalArrangement = Arrangement.spacedBy(9.dp)) {
        if (cleanHeader.isNotEmpty() && cleanHeader != cleanText) T(cleanHeader, style = Type.caption.medium, color = p.secondaryLabel)
        val prompt = buildAnnotatedString {
            withStyle(Type.subheadline.semibold.toSpanStyle()) { append(it.text) }
            if (it.multiSelect) {
                withStyle(Type.footnote.toSpanStyle().copy(color = p.secondaryLabel)) { append(" " + L("Select multiple")) }
            }
            if (it.optional) withStyle(Type.footnote.toSpanStyle().copy(color = p.secondaryLabel)) { append(L(" (optional)")) }
        }
        T(prompt)
        if (it.optionsCount > 0) {
            Column(verticalArrangement = Arrangement.spacedBy(7.dp)) {
                for (o in it.optionsList) {
                    val on = o.label in picked
                    Row(
                        Modifier.fillMaxWidth()
                            .background(if (on) p.accent.copy(alpha = 0.14f) else p.fill, Rounded(15.dp))
                            .border(if (on) 1.3.dp else 0.5.dp, if (on) p.accent else p.separator, Rounded(15.dp))
                            .semantics { selected = on }
                            .tap(enabled = !sending, id = "option-${o.label}") { choose(o.label) }
                            .padding(horizontal = 12.dp, vertical = 10.dp),
                        horizontalArrangement = Arrangement.spacedBy(10.dp),
                    ) {
                        val symbol = if (on) (if (it.multiSelect) "checkmark.square.fill" else "checkmark.circle.fill") else (if (it.multiSelect) "square" else "circle")
                        Sym(symbol, 20.dp, Modifier.padding(top = 1.dp), color = if (on) p.accent else p.secondaryLabel)
                        Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(3.dp)) {
                            RecommendedOptionText(parseOptionLabel(o.label), on)
                            if (o.description.isNotEmpty()) T(o.description, style = Type.footnote, color = p.secondaryLabel)
                        }
                    }
                }
            }
        }
        if (it.optionsCount == 0 || it.allowOther) {
            var focused by remember { mutableStateOf(false) }
            val trimmed = typed.trim()
            val placeholder = if (it.secret) L("Your answer (secret: only the agent gets it, nothing records it)")
            else if (it.optionsCount == 0) L("Write your answer…") else L("Or write your own answer…")
            Row(
                Modifier.fillMaxWidth()
                    .background(if (trimmed.isEmpty() || focused) p.fill else p.accent.copy(alpha = 0.12f), Rounded(14.dp))
                    .border(
                        if (focused) 1.3.dp else if (trimmed.isNotEmpty()) 1.dp else 0.5.dp,
                        if (focused || trimmed.isNotEmpty()) p.accent.copy(alpha = if (focused) 0.9f else 0.55f) else p.separator,
                        Rounded(14.dp),
                    )
                    .padding(horizontal = 12.dp, vertical = 10.dp),
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(8.dp),
            ) {
                Sym(if (it.secret) "lock" else "square.and.pencil", 14.dp, color = if (trimmed.isEmpty()) p.secondaryLabel else p.accent)
                BasicTextField(
                    typed, setText,
                    Modifier.weight(1f).testTag("answer-text").onFocusChanged { f ->
                        if (f.isFocused != focused) {
                            focused = f.isFocused
                            onFocus(f.isFocused)
                        }
                    },
                    enabled = !sending,
                    textStyle = Type.subheadline.copy(color = p.label),
                    singleLine = true,
                    cursorBrush = SolidColor(p.accent),
                    visualTransformation = if (it.secret) PasswordVisualTransformation('•') else VisualTransformation.None,
                    keyboardOptions = KeyboardOptions(
                        keyboardType = if (it.secret) KeyboardType.Password else KeyboardType.Text,
                        imeAction = if (ready) ImeAction.Send else if (multi) ImeAction.Next else ImeAction.Done,
                    ),
                    keyboardActions = KeyboardActions(onSend = { submit() }, onNext = { submit() }, onDone = { submit() }),
                    decorationBox = { inner ->
                        Box {
                            if (typed.isEmpty()) T(placeholder, style = Type.subheadline, color = p.tertiaryLabel, maxLines = 1)
                            inner()
                        }
                    },
                )
            }
        }
    }
}

/** An option's words, a Recommended badge before them when it is: the accent's, filled when chosen. */
@Composable
fun RecommendedOptionText(parsed: ParsedOptionLabel, selected: Boolean, style: TextStyle = Type.subheadline.medium, badgeStyle: TextStyle = Type.caption2.semibold) {
    val p = colors
    if (!parsed.recommended) {
        T(parsed.text, style = style, color = p.label)
        return
    }
    val badge = L("Recommended")
    val measurer = rememberTextMeasurer()
    val density = LocalDensity.current
    val w = remember(badge, density) { with(density) { (measurer.measure(badge, badgeStyle).size.width + 9.dp.roundToPx()).toSp() } }
    val h = with(density) { (badgeStyle.lineHeight.toPx() + 3.dp.toPx()).toSp() }
    val annotated = buildAnnotatedString {
        appendInlineContent("badge", badge)
        append(" ")
        append(parsed.text)
    }
    val inline = mapOf(
        "badge" to InlineTextContent(Placeholder(w, h, PlaceholderVerticalAlign.TextCenter)) {
            Box(
                Modifier.fillMaxWidth().fillMaxHeight().background(if (selected) p.accent else p.accent.copy(alpha = 0.15f), Rounded(4.5.dp)),
                contentAlignment = Alignment.Center,
            ) { T(badge, style = badgeStyle, color = if (selected) Color.White else p.accent, maxLines = 1) }
        },
    )
    T(annotated, style = style, color = p.label, inline = inline)
}
