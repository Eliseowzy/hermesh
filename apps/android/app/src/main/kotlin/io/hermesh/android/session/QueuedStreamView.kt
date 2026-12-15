package io.hermesh.android.session

import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.FlowRow
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.text.BasicTextField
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
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.text.TextRange
import androidx.compose.ui.text.input.TextFieldValue
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import hermesh.session.v1.SessionOuterClass.Run
import hermesh.session.v1.SessionOuterClass.SessionProjection
import io.hermesh.android.LocalModel
import io.hermesh.android.ui.ActivityIndicator
import io.hermesh.android.ui.ContextMenu
import io.hermesh.android.ui.MenuItem
import io.hermesh.android.ui.Rounded
import io.hermesh.android.ui.Sym
import io.hermesh.android.ui.T
import io.hermesh.android.ui.Type
import io.hermesh.android.ui.colors
import io.hermesh.android.ui.medium
import io.hermesh.android.ui.monospacedDigits
import io.hermesh.android.ui.semibold
import io.hermesh.android.ui.tap
import io.hermesh.kit.L
import io.hermesh.sessions.dateOf
import io.hermesh.sessions.queuedRunSender
import io.hermesh.sessions.queuedRunText
import kotlinx.coroutines.launch

// Messages waiting for the next turn, at the foot of the conversation as quiet bubbles: edited in place, moved up,
// merged, steered into the turn under way or taken back. A port of QueuedStreamView.swift.

@Composable
fun QueuedStreamView(
    projection: SessionProjection?,
    runs: List<Run>,
    sessionID: String,
    machineID: String,
    running: Boolean,
    queueHeld: Boolean,
    busyRunIDs: Set<String>,
    batchBusy: Boolean,
    setTyping: (Boolean) -> Unit,
    onSteer: (Run) -> Unit,
    onEdit: suspend (Run, String) -> Boolean,
    onMoveUp: (Run, String) -> Unit,
    onWithdraw: (Run) -> Unit,
    onMergeAll: () -> Unit,
    onSteerAll: () -> Unit,
    onResume: () -> Unit,
    /**
     * This person's owner id when the session is shared with them as a collaborator: they change or remove only their
     * own messages, and the order is the owner's (docs/collaboration-collaborator.md §3.3).
     */
    collaborator: String? = null,
) {
    if (runs.isEmpty()) return
    val model = LocalModel.current
    val context = LocalContext.current
    val p = colors
    val scope = rememberCoroutineScope()
    var editingRunID by remember { mutableStateOf<String?>(null) }
    var editingText by remember { mutableStateOf(TextFieldValue("")) }
    var savingEdit by remember { mutableStateOf(false) }
    val field = remember { FocusRequester() }

    fun closeEditor() {
        editingRunID = null
        savingEdit = false
        setTyping(false)
    }
    fun startEditing(run: Run) {
        editingRunID = run.runId
        editingText = TextFieldValue(run.prompt, TextRange(run.prompt.length))
    }
    val ids = runs.map { it.runId }
    LaunchedEffect(ids) { if (editingRunID != null && editingRunID !in ids) closeEditor() }
    DisposableEffect(Unit) { onDispose { setTyping(false) } }

    @Composable
    fun Dot() = T("·", style = Type.caption, color = p.quaternaryLabel)

    @Composable
    fun Action(title: String, id: String, enabled: Boolean, accent: Boolean = false, onClick: () -> Unit) {
        T(
            title, Modifier.tap(enabled = enabled, id = id, label = title, onClick = onClick),
            style = if (accent) Type.caption.medium else Type.caption, color = if (accent) p.accent else p.secondaryLabel, maxLines = 1,
        )
    }

    Column(Modifier.fillMaxWidth().padding(top = 2.dp), horizontalAlignment = Alignment.End, verticalArrangement = Arrangement.spacedBy(11.dp)) {
        runs.forEachIndexed { i, run ->
            val rowBusy = run.runId in busyRunIDs || batchBusy
            Column(
                Modifier.fillMaxWidth().padding(start = 48.dp).testTag("thread-queued-$i"),
                horizontalAlignment = Alignment.End,
                verticalArrangement = Arrangement.spacedBy(if (editingRunID == run.runId) 6.dp else 5.dp),
            ) {
                if (run.attachmentsCount > 0) {
                    FlowRow(horizontalArrangement = Arrangement.spacedBy(6.dp, Alignment.End), verticalArrangement = Arrangement.spacedBy(6.dp)) {
                        for (att in run.attachmentsList) AttachmentView(att, run.attachmentsList, sessionID, machineID)
                    }
                }
                if (editingRunID == run.runId) {
                    val trimmed = editingText.text.trim()
                    val canSave = !savingEdit && (trimmed.isNotEmpty() || run.attachmentsCount > 0)
                    Column(
                        Modifier.fillMaxWidth().background(p.fill, Rounded(16.dp)).border(1.dp, p.accent, Rounded(16.dp)).padding(horizontal = 13.dp, vertical = 9.dp),
                        verticalArrangement = Arrangement.spacedBy(8.dp),
                    ) {
                        LaunchedEffect(Unit) { runCatching { field.requestFocus() } }
                        BasicTextField(
                            editingText, { editingText = it },
                            Modifier.fillMaxWidth().focusRequester(field).testTag("thread-queue-edit-input").onFocusChanged { setTyping(it.isFocused) },
                            enabled = !savingEdit,
                            textStyle = Type.body.copy(color = p.label, lineHeight = 25.sp),
                            cursorBrush = SolidColor(p.accent),
                        )
                        Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(14.dp)) {
                            Spacer(Modifier.weight(1f))
                            if (savingEdit) ActivityIndicator(size = 12.dp)
                            T(L("Cancel"), Modifier.tap(enabled = !savingEdit, id = "thread-queue-edit-cancel") { closeEditor() }, style = Type.footnote, color = p.secondaryLabel)
                            T(
                                L("Save"),
                                Modifier.tap(enabled = canSave, id = "thread-queue-edit-save") {
                                    savingEdit = true
                                    scope.launch {
                                        val ok = onEdit(run, trimmed)
                                        savingEdit = false
                                        if (ok) closeEditor()
                                    }
                                },
                                style = Type.footnote.semibold, color = if (canSave) p.accent else p.secondaryLabel,
                            )
                        }
                    }
                } else {
                    val own = collaborator == null || run.author.id == collaborator
                    val sender = if (collaborator != null && own) null else queuedRunSender(projection, run)
                    val shown = queuedRunText(projection, run)
                    if (shown.isNotEmpty() || run.attachmentsCount == 0) {
                        val sent = if (run.hasCreatedAt()) dateOf(run.createdAt) else null
                        val bubble = Modifier.background(p.pendingBubble, Rounded(18.dp)).border(0.5.dp, p.pendingBubbleBorder, Rounded(18.dp)).padding(horizontal = 14.dp, vertical = 9.dp)
                        if (sender != null) {
                            ContextMenu({ copyMenu(context, model, shown, sent, null) }, Modifier.testTag("thread-queue-bubble-$i")) {
                                Column(bubble, verticalArrangement = Arrangement.spacedBy(4.dp)) {
                                    Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(5.dp)) {
                                        Sym("envelope", 12.dp, color = p.secondaryLabel)
                                        T(L("Message from %@", sender), style = Type.caption.semibold)
                                    }
                                    T(shown, style = Type.body.copy(lineHeight = 25.sp))
                                }
                            }
                        } else {
                            ContextMenu(
                                { (if (own) listOf(MenuItem.Action(L("Edit"), "pencil") { startEditing(run) }) else emptyList()) + copyMenu(context, model, shown, sent, null) },
                                Modifier.testTag("thread-queue-bubble-$i"), enabled = !rowBusy, onTap = { if (!rowBusy && own) startEditing(run) },
                            ) {
                                Box(bubble) { T(shown, style = Type.body.copy(lineHeight = 25.sp)) }
                            }
                        }
                    }
                    Row(Modifier.padding(end = 2.dp), verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(6.dp)) {
                        if (rowBusy) ActivityIndicator(size = 10.dp)
                        when {
                            queueHeld && i == 0 -> T(L("Queue paused"), style = Type.caption, color = p.orange)
                            runs.size > 1 -> T(L("Next #%lld", i + 1), style = Type.caption.monospacedDigits, color = p.tertiaryLabel)
                            else -> T(L("Next turn"), style = Type.caption, color = p.tertiaryLabel)
                        }
                        if (collaborator == null) {
                            Dot()
                            Action(if (queueHeld && !running) L("Resume") else L("Steer"), "thread-queue-promote-$i", !rowBusy, accent = true) { onSteer(run) }
                        }
                        if (sender == null && own) {
                            Dot()
                            Action(L("Edit"), "thread-queue-edit-$i", !rowBusy) { startEditing(run) }
                        }
                        if (i > 0 && collaborator == null) {
                            Dot()
                            Action(L("Move up"), "thread-queue-up-$i", !rowBusy) { onMoveUp(run, runs[i - 1].runId) }
                        }
                        if (own) {
                            Dot()
                            Action(L("Withdraw"), "thread-queue-cancel-$i", !rowBusy) { onWithdraw(run) }
                        }
                    }
                }
            }
        }
        if (runs.size >= 2 && collaborator == null) {
            val allOwner = runs.all { queuedRunSender(projection, it) == null }
            Row(
                Modifier.padding(end = 2.dp, top = 1.dp).testTag("thread-queue-batch"),
                verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(8.dp),
            ) {
                if (batchBusy) ActivityIndicator(size = 10.dp)
                T(L("%lld queued", runs.size), style = Type.caption.monospacedDigits, color = p.tertiaryLabel)
                if (allOwner) {
                    Dot()
                    Action(L("Merge into one"), "thread-queue-merge", !batchBusy, onClick = onMergeAll)
                }
                Dot()
                if (queueHeld) Action(L("Resume queue"), "thread-queue-resume", !batchBusy, accent = true, onClick = onResume)
                else Action(L("Steer all"), "thread-queue-steer-all", !batchBusy, accent = true, onClick = onSteerAll)
            }
        }
    }
}
