package io.hermesh.android.session

import androidx.compose.animation.AnimatedContent
import androidx.compose.animation.core.tween
import androidx.compose.animation.fadeIn
import androidx.compose.animation.fadeOut
import androidx.compose.animation.slideInHorizontally
import androidx.compose.animation.togetherWith
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.text.selection.SelectionContainer
import androidx.compose.foundation.verticalScroll
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.alpha
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.semantics.selected
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.unit.dp
import hermesh.identity.v1.Identity.RuntimeMode
import hermesh.session.v1.SessionOuterClass.ApprovalDecision
import hermesh.session.v1.SessionOuterClass.RespondRuntimeRequestRequest
import hermesh.session.v1.SessionOuterClass.RuntimeRequest
import hermesh.session.v1.SessionOuterClass.RuntimeRequestKind
import hermesh.session.v1.SessionOuterClass.Session
import io.hermesh.android.ui.AgentLogo
import io.hermesh.android.ui.Capsule
import io.hermesh.android.ui.Rounded
import io.hermesh.android.ui.Sym
import io.hermesh.android.ui.T
import io.hermesh.android.ui.Type
import io.hermesh.android.ui.colors
import io.hermesh.android.ui.glass
import io.hermesh.android.ui.medium
import io.hermesh.android.ui.monospaced
import io.hermesh.android.ui.semibold
import io.hermesh.android.ui.tap
import io.hermesh.kit.L
import io.hermesh.sessions.ApprovalScope
import io.hermesh.sessions.agentTitle
import io.hermesh.sessions.availableApprovalScopes
import io.hermesh.sessions.canOfferSessionFullAccess
import io.hermesh.sessions.clampRuntimeMode
import io.hermesh.sessions.clampedApprovalScope
import io.hermesh.sessions.isRuntimeModeAllowed
import io.hermesh.sessions.orderedRuntimeModes
import kotlinx.coroutines.launch

// What a session's coding agent waits on, over the bottom of its conversation: a tool call to allow, or a secret
// (entered on the Mac). A port of SessionRequestPanel.swift, with the trust ladder Her's approvals share.

/** The trust ladder, a segmented control: once, always in this session, or Full Access. */
@Composable
fun ApprovalScopeBar(scopes: List<ApprovalScope>, selection: ApprovalScope, select: (ApprovalScope) -> Unit, idPrefix: String, disabled: Boolean = false) {
    if (scopes.size <= 1) return
    val p = colors
    Row(
        Modifier.fillMaxWidth().background(p.fill2, Rounded(13.dp)).border(0.5.dp, p.separator, Rounded(13.dp)).padding(3.dp),
        horizontalArrangement = Arrangement.spacedBy(2.dp),
    ) {
        for (item in scopes) {
            val on = selection == item
            val full = item == ApprovalScope.FullAccess
            val (label, id) = when (item) {
                ApprovalScope.Once -> L("Once") to "once"
                ApprovalScope.Always -> L("Always Allow") to "always"
                ApprovalScope.FullAccess -> L("Full Access") to "full"
            }
            Box(
                Modifier.weight(1f)
                    .then(
                        if (on) Modifier.background(if (full) p.orange.copy(alpha = 0.18f) else p.secondaryGroupedBackground, Rounded(10.dp))
                            .border(0.5.dp, if (full) p.orange.copy(alpha = 0.42f) else p.separator, Rounded(10.dp)) else Modifier,
                    )
                    .semantics { selected = on }
                    .tap(enabled = !disabled, id = "$idPrefix-scope-$id", label = label) { select(item) }
                    .padding(vertical = 7.dp, horizontal = 6.dp),
                contentAlignment = Alignment.Center,
            ) {
                T(
                    label, style = if (on) Type.footnote.semibold else Type.footnote.medium, maxLines = 1,
                    color = if (on) (if (full) p.orange else p.label) else p.secondaryLabel,
                )
            }
        }
    }
}

/** An approval's main action, its full width: the accent's, or orange when it turns on Full Access. */
@Composable
fun ApprovalPrimaryButton(title: String, symbol: String?, orange: Boolean, id: String, enabled: Boolean = true, action: () -> Unit) {
    val p = colors
    Row(
        Modifier.fillMaxWidth().heightIn(min = 44.dp)
            .background(if (orange) p.orange else p.accent, Rounded(14.dp)).border(0.5.dp, Color.White.copy(alpha = 0.18f), Rounded(14.dp))
            .alpha(if (enabled) 1f else 0.5f)
            .tap(enabled = enabled, id = id, label = title, onClick = action)
            .padding(horizontal = 14.dp),
        horizontalArrangement = Arrangement.spacedBy(6.dp, Alignment.CenterHorizontally),
        verticalAlignment = Alignment.CenterVertically,
    ) {
        if (symbol != null) Sym(symbol, 15.dp, color = Color.White)
        T(title, style = Type.subheadline.semibold, color = Color.White, maxLines = 2, align = TextAlign.Center)
    }
}

@Composable
fun SessionRequestPanel(
    session: Session,
    request: RuntimeRequest,
    mode: RuntimeMode,
    ceiling: RuntimeMode,
    setMode: suspend (RuntimeMode) -> Boolean,
    respond: suspend (RespondRuntimeRequestRequest.Builder.() -> Unit) -> Unit,
) {
    val p = colors
    val scope = rememberCoroutineScope()
    var chosen by remember { mutableStateOf(ApprovalScope.Once) }
    var showingModes by remember { mutableStateOf(false) }
    var pickedFullInList by remember { mutableStateOf(false) }
    var modeNotice by remember { mutableStateOf<String?>(null) }
    var busy by remember { mutableStateOf(false) }
    val clamped = clampRuntimeMode(mode, ceiling)
    val scopes = availableApprovalScopes(canAlwaysAllow = true, canSwitchToFullAccess = canOfferSessionFullAccess(mode, ceiling))
    val active = clampedApprovalScope(chosen, scopes)
    val approval = request.kind == RuntimeRequestKind.RUNTIME_REQUEST_KIND_TOOL_APPROVAL

    fun give(build: RespondRuntimeRequestRequest.Builder.() -> Unit) {
        busy = true
        scope.launch {
            respond(build)
            busy = false
        }
    }
    fun enableFullAccessAndApprove() {
        busy = true
        scope.launch {
            try {
                if (setMode(RuntimeMode.RUNTIME_MODE_FULL_ACCESS)) respond { decision = ApprovalDecision.APPROVAL_DECISION_ACCEPT_FOR_SESSION }
            } finally {
                busy = false
            }
        }
    }
    fun pickMode(m: RuntimeMode) {
        if (m == RuntimeMode.RUNTIME_MODE_FULL_ACCESS) {
            pickedFullInList = true
            return
        }
        busy = true
        scope.launch {
            val ok = setMode(m)
            busy = false
            if (!ok) return@launch
            modeNotice = L("Switched to %@", modeTitle(m))
            pickedFullInList = false
            showingModes = false
        }
    }

    val title = when (request.kind) {
        RuntimeRequestKind.RUNTIME_REQUEST_KIND_TOOL_APPROVAL -> {
            val a = request.approval
            if (a.command.isNotEmpty()) L("Run this command?")
            else L("Use %@ %@?", a.toolName.ifEmpty { L("a tool") }, a.targetPath.split("/").lastOrNull { it.isNotEmpty() } ?: "")
        }
        RuntimeRequestKind.RUNTIME_REQUEST_KIND_SECRET_INPUT -> L("%@ needs %@", agentTitle(session.agent), request.secretInput.label)
        else -> ""
    }
    val reason = when (request.kind) {
        RuntimeRequestKind.RUNTIME_REQUEST_KIND_TOOL_APPROVAL -> request.approval.reason
        RuntimeRequestKind.RUNTIME_REQUEST_KIND_SECRET_INPUT -> request.secretInput.reason
        else -> ""
    }
    val preview = if (!approval) "" else request.approval.command.ifEmpty { request.approval.diffPreview }

    AnimatedContent(
        showingModes,
        Modifier.fillMaxWidth().padding(horizontal = 10.dp).padding(bottom = 4.dp).glass(Rounded(26.dp)).padding(12.dp).testTag("thread-request"),
        transitionSpec = {
            if (targetState) (fadeIn(tween(220)) + slideInHorizontally(tween(220)) { it / 3 }) togetherWith fadeOut(tween(120))
            else fadeIn(tween(200)) togetherWith fadeOut(tween(120))
        },
        label = "request-panel",
    ) { modes ->
        if (!modes) {
            Column(verticalArrangement = Arrangement.spacedBy(10.dp)) {
                Row(Modifier.padding(horizontal = 2.dp), verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                    AgentLogo(session.agent, 20.dp)
                    T(title, Modifier.weight(1f), style = Type.subheadline.semibold, maxLines = 2)
                    if (approval && request.approval.outsideWorkspace) {
                        T(
                            L("Outside the project"), Modifier.background(p.orange.copy(alpha = 0.16f), Capsule).padding(horizontal = 8.dp, vertical = 3.dp),
                            style = Type.caption2.semibold, color = p.orange,
                        )
                    }
                }
                if (reason.isNotEmpty()) T(reason, Modifier.padding(horizontal = 2.dp), style = Type.caption, color = p.secondaryLabel)
                modeNotice?.let { n ->
                    Row(
                        Modifier.background(p.green.copy(alpha = 0.14f), Capsule).padding(horizontal = 9.dp, vertical = 4.dp),
                        verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(5.dp),
                    ) {
                        Sym("checkmark.circle.fill", 12.dp, color = p.green)
                        T(n, style = Type.caption.medium, color = p.green)
                    }
                }
                if (preview.isNotEmpty()) {
                    Box(
                        Modifier.fillMaxWidth().heightIn(max = 132.dp).background(p.code, Rounded(14.dp)).border(0.5.dp, p.separator, Rounded(14.dp))
                            .verticalScroll(rememberScrollState()).padding(horizontal = 11.dp, vertical = 9.dp),
                    ) {
                        SelectionContainer { T(preview, style = Type.footnote.monospaced) }
                    }
                }
                if (approval) {
                    Column(Modifier.alpha(if (busy) 0.6f else 1f), verticalArrangement = Arrangement.spacedBy(8.dp)) {
                        ApprovalScopeBar(scopes, active, { chosen = it }, "thread", disabled = busy)
                        T(
                            when (active) {
                                ApprovalScope.Once -> L("Allow this once and ask again next time.")
                                ApprovalScope.Always -> L("Don’t ask again for similar actions in this session.")
                                ApprovalScope.FullAccess -> L("Switch to Full Access — stop asking for this session.")
                            },
                            Modifier.padding(horizontal = 3.dp), style = Type.caption, color = if (active == ApprovalScope.FullAccess) p.orange else p.secondaryLabel,
                        )
                        val (primaryTitle, primaryID) = when (active) {
                            ApprovalScope.Once -> L("Allow Once") to "thread-allow-once"
                            ApprovalScope.Always -> L("Always Allow") to "thread-allow-always"
                            ApprovalScope.FullAccess -> L("Turn On Full Access & Allow") to "thread-allow-full"
                        }
                        ApprovalPrimaryButton(primaryTitle, if (active == ApprovalScope.FullAccess) "bolt.fill" else null, active == ApprovalScope.FullAccess, primaryID, enabled = !busy) {
                            when (active) {
                                ApprovalScope.Once -> give { decision = ApprovalDecision.APPROVAL_DECISION_ACCEPT_ONCE }
                                ApprovalScope.Always -> give { decision = ApprovalDecision.APPROVAL_DECISION_ACCEPT_FOR_SESSION }
                                ApprovalScope.FullAccess -> enableFullAccessAndApprove()
                            }
                        }
                        Row(verticalAlignment = Alignment.CenterVertically) {
                            Box(
                                Modifier.heightIn(min = 34.dp).tap(enabled = !busy, id = "thread-deny", label = L("Deny")) { give { decision = ApprovalDecision.APPROVAL_DECISION_DECLINE } }
                                    .padding(horizontal = 10.dp),
                                contentAlignment = Alignment.Center,
                            ) { T(L("Deny"), style = Type.subheadline.medium, color = p.red) }
                            Spacer(Modifier.weight(1f))
                            val full = clamped == RuntimeMode.RUNTIME_MODE_FULL_ACCESS
                            Row(
                                Modifier.heightIn(min = 32.dp).background(p.fill, Rounded(10.dp)).border(0.5.dp, p.separator, Rounded(10.dp))
                                    .tap(enabled = !busy, id = "thread-request-mode") {
                                        pickedFullInList = false
                                        showingModes = true
                                    }
                                    .padding(horizontal = 10.dp),
                                verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(5.dp),
                            ) {
                                Sym(if (full) "bolt.fill" else "shield", 11.dp, color = if (full) p.orange else p.secondaryLabel)
                                T(L("Mode: %@", modeTitle(clamped)), style = Type.caption.medium, color = p.secondaryLabel, maxLines = 1)
                                Sym("chevron.right", 10.dp, color = p.tertiaryLabel)
                            }
                        }
                    }
                } else {
                    T(L("Answer it on the Mac."), Modifier.padding(horizontal = 2.dp), style = Type.footnote, color = p.secondaryLabel)
                }
            }
        } else {
            Column(verticalArrangement = Arrangement.spacedBy(9.dp)) {
                Row(Modifier.padding(horizontal = 2.dp), verticalAlignment = Alignment.CenterVertically) {
                    Row(
                        Modifier.weight(1f),
                        verticalAlignment = Alignment.CenterVertically,
                    ) {
                        Row(
                            Modifier.tap(id = "thread-mode-back", label = L("Back")) {
                                pickedFullInList = false
                                showingModes = false
                            }.padding(vertical = 3.dp).padding(end = 6.dp),
                            verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(3.dp),
                        ) {
                            Sym("chevron.left", 12.dp, color = p.accentText)
                            T(L("Back"), style = Type.subheadline.medium, color = p.accentText)
                        }
                    }
                    T(L("Permission Mode"), style = Type.subheadline.semibold)
                    Spacer(Modifier.weight(1f))
                }
                Column(verticalArrangement = Arrangement.spacedBy(6.dp)) {
                    for (m in orderedRuntimeModes) {
                        val allowed = isRuntimeModeAllowed(m, ceiling)
                        val isFull = m == RuntimeMode.RUNTIME_MODE_FULL_ACCESS
                        val on = !pickedFullInList && clamped == m
                        val pickedFull = isFull && pickedFullInList
                        Row(
                            Modifier.fillMaxWidth().alpha(if (allowed) 1f else 0.45f)
                                .background(
                                    if (pickedFull || isFull) p.orange.copy(alpha = if (pickedFull) 0.16f else 0.08f) else if (on) p.accentFill else p.fill,
                                    Rounded(13.dp),
                                )
                                .border(
                                    if (pickedFull) 1.2.dp else 0.5.dp,
                                    if (pickedFull) p.orange.copy(alpha = 0.65f) else if (on) p.accent.copy(alpha = 0.45f) else p.separator,
                                    Rounded(13.dp),
                                )
                                .tap(enabled = allowed && !busy, id = "thread-request-mode-${m.number}") { pickMode(m) }
                                .padding(horizontal = 11.dp, vertical = 9.dp),
                            horizontalArrangement = Arrangement.spacedBy(9.dp),
                        ) {
                            Box(Modifier.width(14.dp).padding(top = 3.dp), contentAlignment = Alignment.Center) {
                                if (isFull) Sym("bolt.fill", 12.dp, color = p.orange)
                                else Sym("checkmark", 12.dp, Modifier.alpha(if (on) 1f else 0f), color = p.accent)
                            }
                            Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(2.dp)) {
                                T(modeTitle(m), style = Type.subheadline.medium, color = if (isFull) p.orange else p.label)
                                T(if (allowed) modeHint(m) else L("Above the limit this machine or grant allows"), style = Type.caption, color = p.secondaryLabel)
                            }
                        }
                    }
                }
                if (pickedFullInList) {
                    T(
                        L("All commands and file edits in this session will run without asking, including this one."),
                        Modifier.fillMaxWidth().background(p.orange.copy(alpha = 0.10f), Rounded(12.dp)).border(0.5.dp, p.orange.copy(alpha = 0.32f), Rounded(12.dp))
                            .padding(horizontal = 10.dp, vertical = 8.dp),
                        style = Type.caption, color = p.secondaryLabel,
                    )
                    ApprovalPrimaryButton(L("Turn On Full Access & Allow"), "bolt.fill", true, "thread-mode-confirm-full", enabled = !busy) { enableFullAccessAndApprove() }
                }
            }
        }
    }
}
