package io.hermesh.android.session

import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ColumnScope
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.unit.dp
import hermesh.session.v1.SessionOuterClass.AttachmentRef
import hermesh.session.v1.SessionOuterClass.DiffStat
import hermesh.session.v1.SessionOuterClass.ForkSessionRequest
import hermesh.session.v1.SessionOuterClass.RewindMode
import hermesh.session.v1.SessionOuterClass.RollbackCheckpointRequest
import io.hermesh.android.LocalModel
import io.hermesh.android.Root
import io.hermesh.android.forkSession
import io.hermesh.android.getSession
import io.hermesh.android.getSessionDiff
import io.hermesh.android.rollbackCheckpoint
import io.hermesh.android.ui.BarTextButton
import io.hermesh.android.ui.ListRow
import io.hermesh.android.ui.SheetBar
import io.hermesh.android.ui.Styled
import io.hermesh.android.ui.Sym
import io.hermesh.android.ui.T
import io.hermesh.android.ui.Type
import io.hermesh.android.ui.colors
import io.hermesh.android.ui.medium
import io.hermesh.android.ui.monospaced
import io.hermesh.android.ui.section
import io.hermesh.kit.L
import io.hermesh.sessions.ComposerDraft
import io.hermesh.sessions.ComposerDraftStore
import io.hermesh.sessions.Step
import io.hermesh.sessions.TranscriptItem
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.launch
import java.util.UUID

// Rewind to Here… and Fork from Here (SessionPage.swift): a turn's message taken back to the composer, with or
// without the code as it was before it; or a new session from before it.

data class RewindTurnOption(val turn: Int, val text: String, val attachments: List<AttachmentRef>, val checkpointID: String, val hasGitCheckpoint: Boolean)

data class RewindSheetTarget(
    val sessionID: String,
    val machineID: String,
    val turn: Int,
    val turns: List<RewindTurnOption>,
    val text: String,
    val attachments: List<AttachmentRef>,
    val checkpointID: String,
    val hasGitCheckpoint: Boolean,
    val activeBgCount: Int,
    val running: Boolean,
    val hasDraft: Boolean,
    val id: String = UUID.randomUUID().toString(),
)

/** The turns a rewind can go back to, latest first. */
fun SessionPageState.rewindTurnChoices(): List<RewindTurnOption> {
    val steps = SessionRenderCache.resolve(activeProjection, sessionID, running).steps
    val list = mutableListOf<RewindTurnOption>()
    for (step in steps) {
        val u = (step as? Step.Item)?.item as? TranscriptItem.User ?: continue
        if (u.steered || u.turn <= 0) continue
        val cp = checkpointBeforeTurn(u.turn)
        list += RewindTurnOption(u.turn, u.text, u.attachments, cp?.checkpointId ?: "", cp != null)
    }
    return list.reversed()
}

fun SessionPageState.openRewindSheet(turn: Int, text: String, attachments: List<AttachmentRef>, turns: List<RewindTurnOption> = emptyList()) {
    val s = currentSession ?: return
    if (sessionID.isEmpty()) return
    focused = false
    val cp = checkpointBeforeTurn(turn)
    val cur = model.drafts.draft(ComposerDraftStore.key(sessionID))
    rewindTarget = RewindSheetTarget(
        sessionID, s.machineId, turn, turns, text, attachments, cp?.checkpointId ?: "", cp != null, activeBgTasks.size, running,
        cur.text.isNotBlank() || cur.attachments.isNotEmpty(),
    )
}

/** Rewound: the conversation read again, and (unless only the code went back) the message in the composer. */
fun SessionPageState.handleRewindCompleted(mode: RewindMode, text: String, attachments: List<AttachmentRef>) {
    val sid = sessionID
    val mid = effectiveMachineID
    scope.launch {
        val res = runCatching { model.api?.getSession(sid, mid, itemLimit = SessionPageState.PAGE_ITEM_LIMIT) }.getOrNull() ?: return@launch
        projection = res.projection
        model.conversations.keep(sid, res.projection)
    }
    if (mode == RewindMode.REWIND_MODE_CODE_ONLY) return
    val key = ComposerDraftStore.key(sid)
    model.drafts.save(ComposerDraft(text, attachments), key)
    loadedDraftKey = null
    loadDraftIfNeeded(key)
    focusAsked += 1
}

/** A new session from before a turn, its message waiting in the new session's composer. */
fun SessionPageState.forkFromTurn(turn: Int, text: String, attachments: List<AttachmentRef>) {
    val api = model.api ?: return
    if (sessionID.isEmpty()) return
    val sid = sessionID
    focused = false
    scope.launch {
        try {
            val res = api.forkSession(ForkSessionRequest.newBuilder().setSourceSessionId(sid).setBeforeRunOrdinal(turn).build())
            if (res.hasSession()) {
                val id = res.session.sessionId
                model.drafts.save(ComposerDraft(text, attachments), ComposerDraftStore.key(id))
                model.noteStarted(res.session)
                model.open(Root.Session(id))
            }
        } catch (e: CancellationException) {
            throw e
        } catch (e: Exception) {
            model.report(e)
        }
    }
}

/** Rewind to Here?: which message, what is restored (code, conversation or both), and what else goes with it. */
@Composable
fun ColumnScope.RewindSessionSheet(target: RewindSheetTarget, dismiss: () -> Unit, onDone: (RewindMode, String, List<AttachmentRef>) -> Unit) {
    val model = LocalModel.current
    val p = colors
    val scope = rememberCoroutineScope()
    var selectedTurn by remember { mutableStateOf(target.turn) }
    var mode by remember { mutableStateOf(if (target.hasGitCheckpoint) RewindMode.REWIND_MODE_CONVERSATION_AND_CODE else RewindMode.REWIND_MODE_CONVERSATION_ONLY) }
    var diffLoaded by remember { mutableStateOf(false) }
    var diffFailed by remember { mutableStateOf(false) }
    var diffStat by remember { mutableStateOf<DiffStat?>(null) }
    var busy by remember { mutableStateOf(false) }
    val active = target.turns.firstOrNull { it.turn == selectedTurn }
        ?: RewindTurnOption(target.turn, target.text, target.attachments, target.checkpointID, target.hasGitCheckpoint)
    val filesChanged = diffStat?.filesChanged ?: 0
    val hasCodeChanges = active.hasGitCheckpoint && (!diffLoaded || diffFailed || filesChanged > 0)
    val effective = if (hasCodeChanges) mode else RewindMode.REWIND_MODE_CONVERSATION_ONLY
    val preview = active.text.trim().ifEmpty { active.attachments.map { it.name }.filter { it.isNotEmpty() }.joinToString(", ") }
    LaunchedEffect(active.turn, active.checkpointID) {
        val api = model.api
        if (!active.hasGitCheckpoint || api == null) {
            diffLoaded = true
            diffFailed = false
            diffStat = null
            return@LaunchedEffect
        }
        diffLoaded = false
        diffFailed = false
        try {
            diffStat = api.getSessionDiff(target.sessionID, active.checkpointID, target.machineID, statOnly = true).stat
        } catch (e: CancellationException) {
            throw e
        } catch (_: Exception) {
            diffFailed = true
        }
        diffLoaded = true
    }
    fun confirm() {
        val api = model.api ?: return
        busy = true
        val chosen = active
        val chosenMode = effective
        scope.launch {
            try {
                api.rollbackCheckpoint(
                    RollbackCheckpointRequest.newBuilder().setSessionId(target.sessionID).setCheckpointId(chosen.checkpointID).setBeforeRunOrdinal(chosen.turn)
                        .setMode(chosenMode).setRestoreFiles(chosenMode != RewindMode.REWIND_MODE_CONVERSATION_ONLY).setInterruptActive(true).build(),
                )
                dismiss()
                onDone(chosenMode, chosen.text, chosen.attachments)
            } catch (e: CancellationException) {
                throw e
            } catch (e: Exception) {
                model.report(e)
            } finally {
                busy = false
            }
        }
    }
    SheetBar(L("Rewind to Here?"), close = if (busy) null else dismiss) {
        BarTextButton(if (effective == RewindMode.REWIND_MODE_CODE_ONLY) L("Restore Code") else L("Rewind"), id = "rewind-confirm", enabled = !busy, prominent = true) { confirm() }
    }
    LazyColumn(Modifier.weight(1f)) {
        if (target.turns.size > 1) {
            section("choose", L("Choose Message")) {
                for (opt in target.turns) {
                    val label = opt.text.trim().ifEmpty { opt.attachments.joinToString(", ") { it.name } }
                    ListRow(onClick = {
                        selectedTurn = opt.turn
                        if (!opt.hasGitCheckpoint) mode = RewindMode.REWIND_MODE_CONVERSATION_ONLY
                    }) {
                        T("#${opt.turn}", style = Type.caption.monospaced, color = p.secondaryLabel)
                        T(label, Modifier.weight(1f), style = Type.body, maxLines = 1)
                        if (opt.turn == active.turn) Sym("checkmark", 17.dp, color = p.accent)
                    }
                }
            }
        } else if (preview.isNotEmpty()) {
            section("selected", L("Selected Message")) {
                ListRow { T(preview, style = Type.subheadline, color = p.secondaryLabel, maxLines = 2) }
            }
        }
        when {
            !active.hasGitCheckpoint -> section("note") {
                ListRow { T(L("This folder has no Git checkpoints. Messages from here onward will be rewound and this prompt will return to the composer."), style = Type.footnote, color = p.secondaryLabel) }
            }
            diffLoaded && !diffFailed && filesChanged == 0 -> section("note") {
                ListRow { T(L("No workspace files changed after this point. Messages from here onward will be rewound and this prompt will return to the composer."), style = Type.footnote, color = p.secondaryLabel) }
            }
            else -> section(
                "restore", L("Restore"),
                footer = if (diffLoaded && !diffFailed && filesChanged > 0) {
                    L("%lld file(s) changed since before this message (+%lld −%lld).", filesChanged, diffStat?.insertions ?: 0, diffStat?.deletions ?: 0)
                } else null,
            ) {
                for ((value, title, subtitle) in listOf(
                    Triple(RewindMode.REWIND_MODE_CONVERSATION_AND_CODE, L("Code and Conversation"), L("Restore workspace files to before this message and rewind later turns.")),
                    Triple(RewindMode.REWIND_MODE_CONVERSATION_ONLY, L("Conversation Only"), L("Keep current workspace files untouched and rewind later turns.")),
                    Triple(RewindMode.REWIND_MODE_CODE_ONLY, L("Code Only"), L("Restore workspace files to before this message while keeping the conversation.")),
                )) {
                    ListRow(onClick = { mode = value }, enabled = !busy) {
                        val on = effective == value
                        Sym(if (on) "checkmark.circle.fill" else "circle", 20.dp, Modifier.padding(top = 2.dp).align(Alignment.Top), color = if (on) p.accent else p.secondaryLabel)
                        Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(2.dp)) {
                            T(title, style = Type.subheadline.medium)
                            T(subtitle, style = Type.caption, color = p.secondaryLabel)
                        }
                    }
                }
            }
        }
        val notCodeOnly = effective != RewindMode.REWIND_MODE_CODE_ONLY
        if (target.running || (target.activeBgCount > 0 && notCodeOnly) || (target.hasDraft && notCodeOnly)) {
            section("warnings") {
                Styled(Type.footnote, p.secondaryLabel) {
                    if (target.running) WarningRow("stop.circle", L("The active turn will be interrupted first."))
                    if (target.activeBgCount > 0 && notCodeOnly) WarningRow("terminal", L("Running background tasks in this session will stop."))
                    if (target.hasDraft && notCodeOnly) WarningRow("square.and.pencil", L("Your unsent draft in the composer will be replaced by this message."))
                }
            }
        }
    }
}

@Composable
private fun WarningRow(symbol: String, text: String) {
    ListRow {
        Row(horizontalArrangement = Arrangement.spacedBy(10.dp), verticalAlignment = Alignment.CenterVertically) {
            Sym(symbol, 16.dp)
            T(text, Modifier.fillMaxWidth())
        }
    }
}
