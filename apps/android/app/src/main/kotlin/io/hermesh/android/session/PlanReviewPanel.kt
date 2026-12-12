package io.hermesh.android.session

import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.text.BasicTextField
import androidx.compose.foundation.text.KeyboardActions
import androidx.compose.foundation.text.KeyboardOptions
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
import androidx.compose.ui.focus.FocusRequester
import androidx.compose.ui.focus.focusRequester
import androidx.compose.ui.focus.onFocusChanged
import androidx.compose.ui.graphics.SolidColor
import androidx.compose.ui.platform.LocalFocusManager
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.text.input.ImeAction
import androidx.compose.ui.unit.dp
import hermesh.session.v1.SessionOuterClass.InteractionMode
import hermesh.session.v1.SessionOuterClass.RespondRuntimeRequestRequest
import hermesh.session.v1.SessionOuterClass.RuntimeRequest
import hermesh.session.v1.SessionOuterClass.Session
import io.hermesh.android.hideKeyboard
import io.hermesh.android.ui.AgentLogo
import io.hermesh.android.ui.Capsule
import io.hermesh.android.ui.Rounded
import io.hermesh.android.ui.Sym
import io.hermesh.android.ui.T
import io.hermesh.android.ui.Type
import io.hermesh.android.ui.colors
import io.hermesh.android.ui.medium
import io.hermesh.android.ui.semibold
import io.hermesh.kit.L
import io.hermesh.sessions.agentTitle
import kotlinx.coroutines.launch

// The agent's plan to confirm, inline at the bottom of the conversation as the question is. A port of PlanReviewPanel.swift.

@Composable
fun PlanReviewPanel(
    session: Session,
    request: RuntimeRequest,
    setTyping: (Boolean) -> Unit = {},
    respond: suspend (RespondRuntimeRequestRequest.Builder.() -> Unit) -> Unit,
) {
    val p = colors
    val scope = rememberCoroutineScope()
    val focus = LocalFocusManager.current
    var revising by remember { mutableStateOf(false) }
    var feedback by remember { mutableStateOf("") }
    var busy by remember { mutableStateOf(false) }
    var typing by remember { mutableStateOf(false) }
    val field = remember { FocusRequester() }
    val planTitle = request.planReview.title.trim()
    val trimmed = feedback.trim()
    DisposableEffect(Unit) { onDispose { setTyping(false) } }

    fun submit(build: RespondRuntimeRequestRequest.Builder.() -> Unit) {
        focus.clearFocus()
        hideKeyboard()
        busy = true
        scope.launch {
            respond(build)
            busy = false
        }
    }
    fun sendRevision() {
        val note = trimmed
        if (note.isEmpty()) return
        submit {
            approvePlan = false
            this.feedback = note
        }
    }

    Column(
        Modifier.fillMaxWidth().background(p.reply, Rounded(22.dp)).border(0.5.dp, p.separator, Rounded(22.dp)).padding(14.dp).testTag("thread-plan-review"),
        verticalArrangement = Arrangement.spacedBy(11.dp),
    ) {
        Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(8.dp)) {
            Row(Modifier.weight(1f), verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(6.dp)) {
                AgentLogo(session.agent, 18.dp)
                T(L("%@ · Plan ready", agentTitle(session.agent)), style = Type.caption.medium, color = p.secondaryLabel, maxLines = 1)
            }
            if (session.interactionMode == InteractionMode.INTERACTION_MODE_PLAN) {
                T("Plan → Code", Modifier.background(p.fill2, Capsule).padding(horizontal = 8.dp, vertical = 3.dp), style = Type.caption2.medium, color = p.secondaryLabel)
            }
        }
        T(planTitle.ifEmpty { L("Start on this plan?") }, style = Type.subheadline.semibold)
        if (revising) {
            LaunchedEffect(Unit) { runCatching { field.requestFocus() } }
            Column(verticalArrangement = Arrangement.spacedBy(9.dp)) {
                Row(
                    Modifier.fillMaxWidth()
                        .background(if (trimmed.isEmpty() || typing) p.fill else p.accent.copy(alpha = 0.12f), Rounded(14.dp))
                        .border(
                            if (typing) 1.3.dp else if (trimmed.isNotEmpty()) 1.dp else 0.5.dp,
                            if (typing || trimmed.isNotEmpty()) p.accent.copy(alpha = if (typing) 0.9f else 0.55f) else p.separator,
                            Rounded(14.dp),
                        )
                        .padding(horizontal = 12.dp, vertical = 10.dp),
                    verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.spacedBy(8.dp),
                ) {
                    Sym("square.and.pencil", 14.dp, color = if (trimmed.isEmpty() && !typing) p.secondaryLabel else p.accent)
                    BasicTextField(
                        feedback, { feedback = it },
                        Modifier.weight(1f).focusRequester(field).testTag("plan-feedback-text").onFocusChanged { f ->
                            if (f.isFocused != typing) {
                                typing = f.isFocused
                                setTyping(f.isFocused)
                            }
                        },
                        textStyle = Type.subheadline.copy(color = p.label),
                        singleLine = true,
                        cursorBrush = SolidColor(p.accent),
                        keyboardOptions = KeyboardOptions(imeAction = ImeAction.Send),
                        keyboardActions = KeyboardActions(onSend = { sendRevision() }),
                        decorationBox = { inner ->
                            Box {
                                if (feedback.isEmpty()) T(L("Tell %@ what to adjust…", agentTitle(session.agent)), style = Type.subheadline, color = p.tertiaryLabel, maxLines = 1)
                                inner()
                            }
                        },
                    )
                }
                Row(horizontalArrangement = Arrangement.spacedBy(10.dp)) {
                    PanelButton(L("Cancel"), Modifier.weight(1f), prominent = false, enabled = !busy, id = "thread-cancel-plan-feedback") {
                        focus.clearFocus()
                        hideKeyboard()
                        feedback = ""
                        revising = false
                    }
                    PanelButton(L("Send Feedback"), Modifier.weight(1f), prominent = true, enabled = !busy && trimmed.isNotEmpty(), id = "thread-send-plan-feedback") { sendRevision() }
                }
            }
        } else {
            Row(Modifier.padding(top = 2.dp), horizontalArrangement = Arrangement.spacedBy(10.dp)) {
                PanelButton(L("Request Changes"), Modifier.weight(1f), prominent = false, enabled = !busy, id = "thread-revise-plan") { revising = true }
                PanelButton(L("Approve & Start"), Modifier.weight(1f), prominent = true, enabled = !busy, id = "thread-approve-plan") { submit { approvePlan = true } }
            }
        }
    }
}
