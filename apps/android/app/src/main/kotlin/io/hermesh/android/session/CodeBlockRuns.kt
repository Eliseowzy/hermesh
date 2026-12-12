package io.hermesh.android.session

import android.content.ClipData
import android.content.ClipboardManager
import android.content.Context
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.widthIn
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.text.selection.SelectionContainer
import androidx.compose.foundation.verticalScroll
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.compositionLocalOf
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateMapOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.runtime.snapshotFlow
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.semantics.stateDescription
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import hermesh.session.v1.SessionOuterClass.RunCommandEvent
import io.hermesh.android.ui.Palette
import io.hermesh.android.ui.Sym
import io.hermesh.android.ui.T
import io.hermesh.android.ui.Type
import io.hermesh.android.ui.colors
import io.hermesh.android.ui.monospaced
import io.hermesh.android.ui.monospacedDigits
import io.hermesh.android.ui.tap
import io.hermesh.kit.L
import io.hermesh.sessions.stripTerminalEscapes
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.Job
import kotlinx.coroutines.MainScope
import kotlinx.coroutines.delay
import kotlinx.coroutines.flow.Flow
import kotlinx.coroutines.launch
import java.time.Duration
import java.time.Instant
import java.util.Locale
import java.util.UUID

// Running a shell block of a reply in the session's workspace (iOS's CodeBlockRuns): Run, a bar to confirm a
// destructive one, and a terminal drawer under the block with the output, Send to Chat and Copy Output.

enum class InlineRunStatus { Running, Done, Stopped, Error }

data class InlineRunState(
    val status: InlineRunStatus,
    val command: String,
    val output: String = "",
    val exitCode: Int = 0,
    val startedAt: Instant,
    val durationMs: Long = 0,
    val timedOut: Boolean = false,
    val truncated: Boolean = false,
    val folded: Boolean = false,
    val sentToChat: Boolean = false,
    val errorMessage: String? = null,
)

/** What a session's code blocks can do: run a command in its workspace and send what it printed to the agent. */
class SessionCodeActions(
    val sessionID: String,
    val runStream: (String) -> Flow<RunCommandEvent>,
    val sendOutputToChat: (command: String, exitCode: Int, output: String, stopped: Boolean) -> Unit,
)

/** The session's code actions, where its blocks may run (an open, not archived, session). */
val LocalSessionCodeActions = compositionLocalOf<SessionCodeActions?> { null }

/**
 * The runs by session and block, outside the rows, so scrolling a long conversation never drops a running or finished
 * drawer.
 */
object CodeBlockRunStore {
    private const val MAX_RUNS = 64
    private val runs = mutableStateMapOf<String, InlineRunState>()
    private val order = mutableListOf<String>()
    private val jobs = mutableMapOf<String, Pair<UUID, Job>>()
    private val scope = MainScope()

    private fun keyOf(sessionID: String, blockText: String) = "$sessionID\u0000$blockText"

    fun state(sessionID: String, blockText: String): InlineRunState? = if (sessionID.isEmpty()) null else runs[keyOf(sessionID, blockText)]

    private fun set(key: String, next: InlineRunState) {
        if (runs[key] == null) {
            if (order.size >= MAX_RUNS) {
                val i = order.indexOfFirst { runs[it]?.status != InlineRunStatus.Running }
                if (i >= 0) runs.remove(order.removeAt(i))
            }
            order.add(key)
        }
        runs[key] = next
    }

    private fun elapsed(since: Instant) = maxOf(1L, Duration.between(since, Instant.now()).toMillis())

    fun start(actions: SessionCodeActions, blockText: String, command: String) {
        val trimmed = command.trim()
        if (actions.sessionID.isEmpty() || trimmed.isEmpty()) return
        val key = keyOf(actions.sessionID, blockText)
        jobs.remove(key)?.second?.cancel()
        val token = UUID.randomUUID()
        val startedAt = Instant.now()
        set(key, InlineRunState(InlineRunStatus.Running, trimmed, startedAt = startedAt))
        val job = scope.launch {
            var acc = ""
            fun mine() = jobs[key]?.first == token
            fun failed(e: Exception) {
                if (!mine()) return
                jobs.remove(key)
                val folded = runs[key]?.folded ?: false
                set(key, InlineRunState(InlineRunStatus.Error, trimmed, acc, -1, startedAt, elapsed(startedAt), folded = folded, errorMessage = e.message ?: e.toString()))
            }
            try {
                actions.runStream(trimmed).collect { ev ->
                    if (!mine()) throw CancellationException()
                    acc += ev.outputDelta
                    val folded = runs[key]?.folded ?: false
                    if (ev.done) {
                        jobs.remove(key)
                        set(
                            key,
                            InlineRunState(
                                InlineRunStatus.Done, trimmed, acc, ev.exitCode, startedAt,
                                if (ev.durationMs > 0) ev.durationMs.toLong() else elapsed(startedAt), ev.timedOut, ev.truncated, folded,
                            ),
                        )
                        throw CancellationException()
                    }
                    set(key, InlineRunState(InlineRunStatus.Running, trimmed, acc, 0, startedAt, elapsed(startedAt), truncated = ev.truncated, folded = folded))
                }
                if (!mine()) return@launch
                jobs.remove(key)
                runs[key]?.takeIf { it.status == InlineRunStatus.Running }?.let { set(key, it.copy(status = InlineRunStatus.Done, durationMs = elapsed(startedAt))) }
            } catch (_: CancellationException) {
                if (!mine()) return@launch
                jobs.remove(key)
                runs[key]?.takeIf { it.status == InlineRunStatus.Running }?.let {
                    set(key, it.copy(status = InlineRunStatus.Stopped, output = acc, exitCode = -1, durationMs = elapsed(startedAt)))
                }
            } catch (e: io.hermesh.kit.APIError) {
                failed(e)
            } catch (e: java.io.IOException) {
                failed(e)
            }
        }
        jobs[key] = token to job
    }

    fun stop(sessionID: String, blockText: String) {
        val key = keyOf(sessionID, blockText)
        val active = jobs.remove(key) ?: return
        active.second.cancel()
        runs[key]?.takeIf { it.status == InlineRunStatus.Running }?.let {
            set(key, it.copy(status = InlineRunStatus.Stopped, exitCode = -1, durationMs = elapsed(it.startedAt)))
        }
    }

    fun toggleFold(sessionID: String, blockText: String) {
        val key = keyOf(sessionID, blockText)
        runs[key]?.let { set(key, it.copy(folded = !it.folded)) }
    }

    fun markSent(sessionID: String, blockText: String) {
        val key = keyOf(sessionID, blockText)
        runs[key]?.let { set(key, it.copy(sentToChat = true)) }
    }
}

/** The drawer's ground: a shade off the code block's. */
private fun drawerGround(p: Palette) = if (p.dark) Color(0xFF111215) else Color(0xFFEDEFF4)

private fun formatDurationMs(ms: Long): String {
    val sec = maxOf(0.0, ms / 1000.0)
    return if (sec < 10) String.format(Locale.ROOT, "%.1fs", sec) else String.format(Locale.ROOT, "%.0fs", sec)
}

private fun statusSummary(run: InlineRunState, now: Instant): String {
    val ms = if (run.status == InlineRunStatus.Running) maxOf(0L, Duration.between(run.startedAt, now).toMillis()) else run.durationMs
    val dur = formatDurationMs(ms)
    return when (run.status) {
        InlineRunStatus.Running -> L("Running · %@", dur)
        InlineRunStatus.Stopped -> L("Stopped · %@", dur)
        InlineRunStatus.Error -> run.errorMessage ?: L("Failed to run")
        InlineRunStatus.Done -> when {
            run.timedOut -> L("Timed out · %@", dur)
            run.exitCode == 0 -> L("Exit 0 · %@", dur)
            else -> L("Exit %lld · %@", run.exitCode, dur)
        }
    }
}

/**
 * The terminal drawer under a block that ran: the status (a tap folds the output), Send to Chat once it ended, Copy
 * Output; then the output, coloured as a terminal's, at most 220 points high and following its end while it runs.
 */
@Composable
fun InlineTerminalDrawer(run: InlineRunState, actions: SessionCodeActions, blockText: String) {
    val p = colors
    val context = LocalContext.current
    val running = run.status == InlineRunStatus.Running
    val canSend = run.status == InlineRunStatus.Done || run.status == InlineRunStatus.Stopped
    var copied by remember { mutableStateOf(false) }
    LaunchedEffect(copied) {
        if (copied) {
            delay(1500)
            copied = false
        }
    }
    var now by remember { mutableStateOf(Instant.now()) }
    if (running) {
        LaunchedEffect(run.startedAt) {
            while (true) {
                now = Instant.now()
                delay(100)
            }
        }
    }
    val summary = statusSummary(run, now)
    val statusColor = when (run.status) {
        InlineRunStatus.Running, InlineRunStatus.Stopped -> p.secondaryLabel
        InlineRunStatus.Error -> p.red
        InlineRunStatus.Done -> if (run.timedOut || run.exitCode != 0) p.red else p.green
    }
    val dot = when (run.status) {
        InlineRunStatus.Running -> p.accent.copy(alpha = 0.85f)
        InlineRunStatus.Stopped -> p.secondaryLabel
        InlineRunStatus.Error -> p.red
        InlineRunStatus.Done -> if (run.timedOut || run.exitCode != 0) p.red else p.green
    }
    Column(Modifier.fillMaxWidth().background(drawerGround(p)).testTag("code-term-drawer")) {
        DrawerRule(p)
        Row(Modifier.fillMaxWidth().heightIn(min = 32.dp).padding(start = 12.dp, end = 6.dp), verticalAlignment = Alignment.CenterVertically) {
            Row(
                Modifier
                    .tap(id = "code-term-toggle", label = L(if (run.folded) "Expand Output" else "Collapse Output")) {
                        CodeBlockRunStore.toggleFold(actions.sessionID, blockText)
                    }
                    .semantics { stateDescription = summary }
                    .padding(vertical = 6.dp),
                horizontalArrangement = Arrangement.spacedBy(6.dp),
                verticalAlignment = Alignment.CenterVertically,
            ) {
                Caret(open = !run.folded)
                Box(Modifier.size(6.dp).background(dot, CircleShape))
                T(summary, style = Type.caption.monospacedDigits, color = statusColor, maxLines = 1)
            }
            Spacer(Modifier.weight(1f).widthIn(min = 6.dp))
            if (canSend) {
                val c = if (run.sentToChat) p.green else p.accent
                Row(
                    Modifier
                        .tap(enabled = !run.sentToChat, id = "code-send-to-chat") {
                            CodeBlockRunStore.markSent(actions.sessionID, blockText)
                            actions.sendOutputToChat(run.command, run.exitCode, run.output, run.status == InlineRunStatus.Stopped)
                        }
                        .background(c.copy(alpha = 0.12f), CircleShape)
                        .padding(horizontal = 8.dp, vertical = 4.dp),
                    horizontalArrangement = Arrangement.spacedBy(3.dp),
                    verticalAlignment = Alignment.CenterVertically,
                ) {
                    Sym(if (run.sentToChat) "checkmark" else "arrow.up", size = 10.dp, color = c)
                    T(L(if (run.sentToChat) "Sent to chat" else "Send to Chat"), style = Type.caption.copy(fontWeight = FontWeight.Medium), color = c, maxLines = 1)
                }
            }
            Box(
                Modifier
                    .size(28.dp)
                    .tap(id = "code-copy-output", label = L(if (copied) "Copied" else "Copy Output")) {
                        val plain = stripTerminalEscapes(run.output.ifEmpty { run.errorMessage ?: "" })
                        (context.getSystemService(Context.CLIPBOARD_SERVICE) as ClipboardManager).setPrimaryClip(ClipData.newPlainText("Hermesh", plain))
                        copied = true
                    },
                contentAlignment = Alignment.Center,
            ) { Sym(if (copied) "checkmark" else "doc.on.doc", size = 12.dp, color = if (copied) p.green else p.secondaryLabel) }
        }
        if (!run.folded) {
            DrawerRule(p)
            Box(Modifier.testTag("code-term-body")) {
                if (run.output.isEmpty()) {
                    T(
                        if (running) L("Waiting for output…") else run.errorMessage ?: L("(no output)"),
                        Modifier.fillMaxWidth().padding(horizontal = 12.dp, vertical = 9.dp),
                        style = Type.caption.monospaced, color = p.tertiaryLabel,
                    )
                } else {
                    TerminalOutput(run.output, following = running, Modifier.padding(horizontal = 12.dp, vertical = 8.dp))
                }
            }
        }
    }
}

@Composable
private fun DrawerRule(p: Palette) {
    Box(Modifier.fillMaxWidth().height(0.5.dp).background(p.separator))
}

/** The output, selectable, at most 220 high; it keeps to its end while following, unless the owner scrolled up. */
@Composable
private fun TerminalOutput(text: String, following: Boolean, modifier: Modifier) {
    val p = colors
    val shown = remember(text, p) { terminalText(text, p, p.label) }
    val scroll = rememberScrollState()
    var stick by remember { mutableStateOf(true) }
    LaunchedEffect(scroll) {
        snapshotFlow { scroll.isScrollInProgress to scroll.value }.collect { (dragging, v) -> if (dragging) stick = v >= scroll.maxValue - 32 }
    }
    LaunchedEffect(shown, following) {
        if (following && stick) scroll.scrollTo(scroll.maxValue)
    }
    Box(modifier.fillMaxWidth().heightIn(min = 18.dp, max = 220.dp)) {
        SelectionContainer {
            T(shown, Modifier.verticalScroll(scroll), style = Type.caption.copy(lineHeight = 17.sp))
        }
    }
}
