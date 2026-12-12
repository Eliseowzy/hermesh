package io.hermesh.android.session

import android.icu.text.MeasureFormat
import android.icu.util.Measure
import android.icu.util.MeasureUnit
import android.icu.util.ULocale
import androidx.compose.animation.AnimatedContent
import androidx.compose.animation.core.animateFloatAsState
import androidx.compose.animation.core.tween
import androidx.compose.animation.fadeIn
import androidx.compose.animation.fadeOut
import androidx.compose.animation.slideInHorizontally
import androidx.compose.animation.slideOutHorizontally
import androidx.compose.animation.togetherWith
import androidx.compose.foundation.Canvas
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ColumnScope
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.text.selection.SelectionContainer
import androidx.compose.foundation.verticalScroll
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.produceState
import androidx.compose.runtime.remember
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.draw.rotate
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.geometry.Size
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.StrokeCap
import androidx.compose.ui.graphics.drawscope.Stroke
import androidx.compose.ui.graphics.drawscope.rotate
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import hermesh.session.v1.SessionOuterClass.BackgroundTask
import hermesh.session.v1.SessionOuterClass.BackgroundTaskKind
import hermesh.session.v1.SessionOuterClass.BackgroundTaskStatus
import io.hermesh.android.LocalModel
import io.hermesh.android.ui.Capsule
import io.hermesh.android.ui.Divider
import io.hermesh.android.ui.Rounded
import io.hermesh.android.ui.Sym
import io.hermesh.android.ui.T
import io.hermesh.android.ui.Type
import io.hermesh.android.ui.colors
import io.hermesh.android.ui.copyText
import io.hermesh.android.ui.medium
import io.hermesh.android.ui.monospacedDigits
import io.hermesh.android.ui.reduceMotion
import io.hermesh.android.ui.semibold
import io.hermesh.android.ui.tap
import io.hermesh.kit.L
import io.hermesh.kit.Strings
import io.hermesh.sessions.dateOf
import kotlinx.coroutines.delay
import java.time.Instant
import kotlin.math.roundToLong

// The session's background tasks (shells, sub-agents, schedules, services): a list in running and finished groups,
// each opening to its command, its output as it comes and what it came to. A port of SessionPage.swift's
// BackgroundTasksPanel, BackgroundTaskStatusText, BackgroundStopRingButton and BackgroundTaskDetailView.

private val RUNNING = BackgroundTaskStatus.BACKGROUND_TASK_STATUS_RUNNING

internal object BackgroundTaskFormat {
    private val genericSchedules = setOf("run schedule", "schedule", "schedulewakeup")
    private val space = Regex("\\s+")
    private val ansi = Regex("\u001B\\[[0-9;]*[A-Za-z]")

    private fun squash(s: String) = s.replace(space, " ").trim()

    fun label(bt: BackgroundTask): String {
        val title = squash(bt.title)
        val cmd = squash(bt.command)
        val sum = squash(bt.summary)
        if (title.lowercase() in genericSchedules) {
            if (sum.isNotEmpty() && sum != "stopped by user") return sum
            if (cmd.isNotEmpty()) return "${L("Schedule")} · $cmd"
        }
        if (title.isNotEmpty()) return title
        if (cmd.isNotEmpty()) return cmd
        return bt.taskId
    }

    fun iconName(kind: BackgroundTaskKind) = when (kind) {
        BackgroundTaskKind.BACKGROUND_TASK_KIND_SUBAGENT -> "sparkles"
        BackgroundTaskKind.BACKGROUND_TASK_KIND_SCHEDULE -> "clock"
        BackgroundTaskKind.BACKGROUND_TASK_KIND_DAEMON -> "waveform.path.ecg"
        else -> "terminal"
    }

    fun kindTitle(kind: BackgroundTaskKind) = when (kind) {
        BackgroundTaskKind.BACKGROUND_TASK_KIND_SUBAGENT -> L("Sub-agent")
        BackgroundTaskKind.BACKGROUND_TASK_KIND_SCHEDULE -> L("Schedule")
        BackgroundTaskKind.BACKGROUND_TASK_KIND_DAEMON -> L("Service")
        else -> "Shell"
    }

    fun stripANSI(text: String) = text.replace(ansi, "")

    fun latestOutputLine(outputTail: String) = stripANSI(outputTail).lines().map { it.trim() }.lastOrNull { it.isNotEmpty() } ?: ""

    /** "3 min, 5 sec": at most two units, as iOS's Duration.formatted(.units(width: .abbreviated, maximumUnitCount: 2)). */
    private fun durationText(seconds: Long): String {
        val parts = listOf(seconds / 86400 to MeasureUnit.DAY, seconds % 86400 / 3600 to MeasureUnit.HOUR, seconds % 3600 / 60 to MeasureUnit.MINUTE, seconds % 60 to MeasureUnit.SECOND)
        val first = parts.indexOfFirst { it.first > 0 }.coerceAtLeast(0)
        val shown = parts.drop(first).take(2).filter { it.first > 0 }.map { Measure(it.first, it.second) }
        val locale = ULocale.forLanguageTag(Strings.language)
        return MeasureFormat.getInstance(locale, MeasureFormat.FormatWidth.SHORT).formatMeasures(*shown.toTypedArray())
    }

    fun timing(bt: BackgroundTask, now: Instant): String {
        val started = dateOf(bt.startedAt, bt.hasStartedAt()) ?: return ""
        val end = if (bt.status == RUNNING) now
        else dateOf(bt.completedAt, bt.hasCompletedAt()) ?: dateOf(bt.updatedAt, bt.hasUpdatedAt()) ?: return ""
        val sec = maxOf(1L, ((end.toEpochMilli() - started.toEpochMilli()) / 1000.0).roundToLong())
        return durationText(sec)
    }

    /** The line under a task, and its colour when it is not the usual grey (red failed, orange stopped). */
    @Composable
    fun statusLine(bt: BackgroundTask, now: Instant): Pair<String, Color?> {
        val dur = timing(bt, now)
        fun join(base: String) = listOf(base, dur).filter { it.isNotEmpty() }.joinToString(" · ")
        return when (bt.status) {
            RUNNING -> dur to null
            BackgroundTaskStatus.BACKGROUND_TASK_STATUS_COMPLETED -> join(L("Completed")) to null
            BackgroundTaskStatus.BACKGROUND_TASK_STATUS_FAILED ->
                join(if (bt.hasExitCode() && bt.exitCode != 0) L("Failed (exit %lld)", bt.exitCode) else L("Failed")) to colors.red
            else -> join(L("Stopped")) to colors.orange
        }
    }
}

private val cardFill @Composable get() = if (colors.dark) Color(0xFF1B1B20) else Color.White
private val panelFill @Composable get() = if (colors.dark) Color(0xFF0E0E11) else Color(0xFFF2F3F7)

/** The tasks, or the one chosen (focus: an id, title, command or label the page asked to open at). */
@Composable
fun ColumnScope.BackgroundTasksPanel(tasks: List<BackgroundTask>, focus: String, visible: Boolean, close: () -> Unit, stop: (String) -> Unit) {
    var selected by rememberSaveable(focus) {
        mutableStateOf(
            if (focus.isEmpty()) null
            else tasks.firstOrNull { it.taskId == focus || it.title == focus || it.command == focus || BackgroundTaskFormat.label(it) == focus }?.taskId,
        )
    }
    val chosen = selected?.let { id -> tasks.firstOrNull { it.taskId == id } }
    val still = reduceMotion
    Box(Modifier.weight(1f).fillMaxWidth().background(panelFill).testTag("background-tasks-panel")) {
        AnimatedContent(
            chosen?.taskId,
            transitionSpec = {
                val dur = tween<androidx.compose.ui.unit.IntOffset>(240)
                if (still) fadeIn() togetherWith fadeOut()
                else if (targetState != null) slideInHorizontally(dur) { it } togetherWith fadeOut(tween(240))
                else fadeIn(tween(240)) togetherWith slideOutHorizontally(dur) { it }
            },
            label = "bg-panel",
        ) { id ->
            val bt = id?.let { i -> tasks.firstOrNull { it.taskId == i } }
            if (bt == null) TaskList(tasks, visible, close, stop) { selected = it }
            else TaskDetail(bt, visible, back = { selected = null }, close = close, stop = stop)
        }
    }
}

@Composable
private fun TaskList(tasks: List<BackgroundTask>, visible: Boolean, close: () -> Unit, stop: (String) -> Unit, open: (String) -> Unit) {
    val p = colors
    val running = tasks.filter { it.status == RUNNING }
    val recent = tasks.filter { it.status != RUNNING }
    var foldRunning by rememberSaveable { mutableStateOf(false) }
    var foldCompleted by rememberSaveable { mutableStateOf(false) }
    var confirmStopAll by remember { mutableStateOf(false) }
    LaunchedEffect(running.size, visible) { if (running.size <= 1 || !visible) confirmStopAll = false }
    Column(Modifier.fillMaxSize()) {
        // The bar
        Row(Modifier.fillMaxWidth().padding(start = 18.dp, end = 14.dp, top = 10.dp, bottom = 6.dp), verticalAlignment = Alignment.CenterVertically) {
            T(L("Background Tasks"), Modifier.weight(1f), style = Type.title3.semibold, maxLines = 1)
            if (running.size > 1) {
                T(
                    if (confirmStopAll) L("Confirm (%lld)", running.size) else L("Stop All"),
                    Modifier
                        .background(if (confirmStopAll) p.red.copy(alpha = 0.15f) else p.fill2, Capsule)
                        .tap(id = "thread-background-stop") {
                            if (confirmStopAll) {
                                confirmStopAll = false
                                stop("")
                            } else confirmStopAll = true
                        }
                        .padding(horizontal = 11.dp, vertical = 6.dp),
                    style = if (confirmStopAll) Type.footnote.semibold else Type.footnote.medium,
                    color = if (confirmStopAll) p.red else p.secondaryLabel,
                )
                Spacer(Modifier.width(10.dp))
            }
            CloseCircle(close)
        }
        LazyColumn(Modifier.weight(1f).fillMaxWidth(), contentPadding = androidx.compose.foundation.layout.PaddingValues(start = 16.dp, end = 16.dp, top = 4.dp, bottom = 28.dp), verticalArrangement = Arrangement.spacedBy(10.dp)) {
            if (running.isNotEmpty()) {
                item("h-running") { GroupHeader(L("Running"), running.size, foldRunning) { foldRunning = !foldRunning } }
                if (!foldRunning) items(running, key = { "running-${it.taskId}" }) { bt ->
                    TaskCard(bt, visible, open = { confirmStopAll = false; open(bt.taskId) }, stop = { confirmStopAll = false; stop(bt.taskId) })
                }
            }
            if (recent.isNotEmpty()) {
                item("h-recent") {
                    GroupHeader(
                        L("Completed"), recent.size, foldCompleted,
                        note = if (recent.any { it.status == BackgroundTaskStatus.BACKGROUND_TASK_STATUS_FAILED }) L("Failed") else null,
                        modifier = Modifier.padding(top = if (running.isEmpty()) 0.dp else 6.dp),
                    ) { foldCompleted = !foldCompleted }
                }
                if (!foldCompleted) items(recent, key = { "recent-${it.taskId}-${it.status.number}" }) { bt ->
                    TaskCard(bt, visible, open = { confirmStopAll = false; open(bt.taskId) }, stop = {})
                }
            }
        }
    }
}

@Composable
private fun CloseCircle(close: () -> Unit) {
    Box(Modifier.size(40.dp).tap(id = "background-tasks-close", label = L("Close"), onClick = close), contentAlignment = Alignment.Center) {
        Box(Modifier.size(32.dp).background(colors.fill2, CircleShape), contentAlignment = Alignment.Center) {
            Sym("xmark", 13.dp, color = colors.secondaryLabel)
        }
    }
}

@Composable
private fun GroupHeader(title: String, count: Int, folded: Boolean, note: String? = null, modifier: Modifier = Modifier, toggle: () -> Unit) {
    val p = colors
    val turn by animateFloatAsState(if (folded) -90f else 0f, tween(220), label = "fold")
    Row(modifier.fillMaxWidth().tap(onClick = toggle).padding(4.dp), horizontalArrangement = Arrangement.spacedBy(5.dp), verticalAlignment = Alignment.CenterVertically) {
        T(title, style = Type.footnote.medium, color = p.secondaryLabel)
        T("$count", style = Type.footnote.medium.monospacedDigits, color = p.tertiaryLabel)
        Sym("chevron.down", 11.dp, Modifier.rotate(turn), color = p.tertiaryLabel)
        Spacer(Modifier.weight(1f))
        if (note != null) T(note, style = Type.caption2.medium, color = p.red)
    }
}

@Composable
private fun TaskCard(bt: BackgroundTask, visible: Boolean, open: () -> Unit, stop: () -> Unit) {
    val p = colors
    val isRunning = bt.status == RUNNING
    val peek = if (isRunning) BackgroundTaskFormat.latestOutputLine(bt.outputTail) else ""
    Row(
        Modifier.fillMaxWidth()
            .background(cardFill, Rounded(18.dp))
            .border(0.5.dp, p.settledAnswerBorder, Rounded(18.dp))
            .padding(horizontal = 15.dp, vertical = 14.dp),
        horizontalArrangement = Arrangement.spacedBy(6.dp),
    ) {
        Row(Modifier.weight(1f).tap(id = "bg-task-${bt.taskId}", onClick = open), horizontalArrangement = Arrangement.spacedBy(11.dp)) {
            Sym(BackgroundTaskFormat.iconName(bt.kind), 18.dp, Modifier.padding(top = 1.dp), color = if (isRunning) p.label else p.secondaryLabel)
            Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(5.dp)) {
                T(BackgroundTaskFormat.label(bt), style = Type.subheadline, color = if (isRunning) p.label.copy(alpha = 0.76f) else p.label, maxLines = 2)
                if (peek.isNotEmpty()) T(peek, style = Type.caption.copy(fontSize = 11.5.sp, fontFamily = FontFamily.Monospace), color = p.tertiaryLabel, maxLines = 1)
                Row(Modifier.padding(top = 1.dp), horizontalArrangement = Arrangement.spacedBy(8.dp), verticalAlignment = Alignment.CenterVertically) {
                    T(BackgroundTaskFormat.kindTitle(bt.kind), style = Type.caption.medium, color = p.label)
                    TaskStatusText(bt, visible, runningPrefix = false)
                }
            }
            if (!isRunning) Sym("chevron.right", 13.dp, Modifier.padding(top = 3.dp), color = p.tertiaryLabel)
        }
        if (isRunning) StopRingButton(bt.taskId, stop)
    }
}

/** The task's state and how long it has run, counting each second while it runs and is in sight. */
@Composable
private fun TaskStatusText(bt: BackgroundTask, visible: Boolean, runningPrefix: Boolean, badgeColor: Color? = null) {
    val p = colors
    val ticking = bt.status == RUNNING && visible
    val now by produceState(Instant.now(), ticking, bt) {
        value = Instant.now()
        while (ticking) {
            delay(1000)
            value = Instant.now()
        }
    }
    val (text, tint) = BackgroundTaskFormat.statusLine(bt, now)
    if (runningPrefix) {
        val shown = if (text.isEmpty()) BackgroundTaskFormat.kindTitle(bt.kind)
        else if (bt.status == RUNNING) "${L("Running")} · $text" else text
        T(shown, style = Type.caption.semibold.monospacedDigits, color = badgeColor ?: p.secondaryLabel)
    } else if (text.isNotEmpty()) {
        T(text, style = Type.caption.monospacedDigits, color = tint ?: p.secondaryLabel, maxLines = 1)
    }
}

/** A ring with an arc going round it and a square in it: stops the task. */
@Composable
private fun StopRingButton(taskID: String, stop: () -> Unit) {
    val p = colors
    val still = reduceMotion
    val t by io.hermesh.android.ui.clockSeconds(running = !still)
    Box(Modifier.size(36.dp).clip(CircleShape).tap(id = "bg-task-stop-$taskID", label = L("Stop"), onClick = stop), contentAlignment = Alignment.Center) {
        Canvas(Modifier.size(26.dp)) {
            val r = size.minDimension / 2
            drawCircle(p.label.copy(alpha = 0.24f), radius = r - 0.8.dp.toPx(), style = Stroke(1.6.dp.toPx()))
            rotate(if (still) 0f else ((t % 2.4) / 2.4 * 360).toFloat()) {
                val inset = 0.85.dp.toPx()
                drawArc(
                    p.label.copy(alpha = 0.86f), startAngle = 0f, sweepAngle = 0.28f * 360f, useCenter = false,
                    topLeft = Offset(inset, inset), size = Size(size.width - 2 * inset, size.height - 2 * inset),
                    style = Stroke(1.7.dp.toPx(), cap = StrokeCap.Round),
                )
            }
        }
        Box(Modifier.size(7.5.dp).background(p.label, Rounded(2.dp)))
    }
}

@Composable
private fun TaskDetail(bt: BackgroundTask, visible: Boolean, back: () -> Unit, close: () -> Unit, stop: (String) -> Unit) {
    val p = colors
    Column(Modifier.fillMaxSize().background(panelFill).testTag("background-task-detail")) {
        Row(Modifier.fillMaxWidth().padding(start = 16.dp, end = 12.dp, top = 8.dp, bottom = 6.dp), verticalAlignment = Alignment.CenterVertically) {
            Row(
                Modifier.heightIn(min = 38.dp).tap(id = "background-detail-back", onClick = back).padding(end = 10.dp),
                horizontalArrangement = Arrangement.spacedBy(4.dp),
                verticalAlignment = Alignment.CenterVertically,
            ) {
                Sym("chevron.left", 14.dp, color = p.label)
                T(L("Background Tasks"), style = Type.subheadline.medium, color = p.label)
            }
            Spacer(Modifier.weight(1f))
            if (bt.status == RUNNING) {
                T(
                    L("Stop"),
                    Modifier.background(p.red.copy(alpha = 0.14f), Capsule).tap(id = "bg-detail-stop-${bt.taskId}") { stop(bt.taskId) }.padding(horizontal = 11.dp, vertical = 6.dp),
                    style = Type.footnote.medium, color = p.red,
                )
                Spacer(Modifier.width(8.dp))
            }
            CloseCircle(close)
        }
        Divider()
        DetailContent(bt, visible)
    }
}

@Composable
private fun DetailContent(bt: BackgroundTask, visible: Boolean) {
    val p = colors
    val model = LocalModel.current
    val context = LocalContext.current
    val isRunning = bt.status == RUNNING
    val subagent = bt.kind == BackgroundTaskKind.BACKGROUND_TASK_KIND_SUBAGENT
    val brief = if (subagent) bt.command.trim().ifEmpty { bt.title } else bt.command.trim()
    val output = BackgroundTaskFormat.stripANSI(bt.outputTail)
    val summary = bt.summary.trim().let { if (it != "stopped by user") it else "" }
    val badge = when (bt.status) {
        RUNNING -> p.accent
        BackgroundTaskStatus.BACKGROUND_TASK_STATUS_COMPLETED -> p.green
        BackgroundTaskStatus.BACKGROUND_TASK_STATUS_FAILED -> p.red
        else -> p.orange
    }
    var briefFolded by rememberSaveable(bt.taskId) { mutableStateOf(false) }
    var copied by remember { mutableStateOf(false) }
    LaunchedEffect(copied) { if (copied) { delay(1400); copied = false } }
    val card = Modifier.fillMaxWidth().background(cardFill, Rounded(16.dp)).border(0.5.dp, p.settledAnswerBorder, Rounded(16.dp))

    Column(Modifier.fillMaxSize().verticalScroll(rememberScrollState()).padding(horizontal = 16.dp, vertical = 14.dp), verticalArrangement = Arrangement.spacedBy(12.dp)) {
        // What it is and how it stands
        Column(card.padding(15.dp), verticalArrangement = Arrangement.spacedBy(10.dp)) {
            Row(horizontalArrangement = Arrangement.spacedBy(7.dp)) {
                Box(Modifier.background(badge.copy(alpha = 0.14f), Capsule).padding(horizontal = 9.dp, vertical = 3.5.dp)) {
                    TaskStatusText(bt, visible, runningPrefix = true, badgeColor = badge)
                }
                T(BackgroundTaskFormat.kindTitle(bt.kind), Modifier.background(p.fill2, Capsule).padding(horizontal = 8.dp, vertical = 3.5.dp), style = Type.caption.medium, color = p.secondaryLabel)
            }
            SelectionContainer { T(BackgroundTaskFormat.label(bt), style = Type.callout.semibold, color = p.label) }
        }

        // The command, or the sub-agent's brief
        if (brief.isNotEmpty()) {
            val turn by animateFloatAsState(if (briefFolded) -90f else 0f, tween(180), label = "brief-fold")
            Column(card.padding(14.dp), verticalArrangement = Arrangement.spacedBy(8.dp)) {
                Row(verticalAlignment = Alignment.CenterVertically) {
                    Row(Modifier.tap(id = "bg-detail-brief-toggle") { briefFolded = !briefFolded }.padding(vertical = 4.dp), horizontalArrangement = Arrangement.spacedBy(5.dp), verticalAlignment = Alignment.CenterVertically) {
                        T(if (subagent) L("Task brief") else L("Command"), style = Type.caption.medium, color = p.secondaryLabel)
                        Sym("chevron.down", 10.dp, Modifier.rotate(turn), color = p.tertiaryLabel)
                    }
                    Spacer(Modifier.weight(1f))
                    Row(
                        Modifier.background(p.fill2, Capsule).tap(id = "bg-detail-brief-copy") {
                            copyText(context, brief, model)
                            copied = true
                        }.padding(horizontal = 8.dp, vertical = 4.dp),
                        horizontalArrangement = Arrangement.spacedBy(4.dp),
                        verticalAlignment = Alignment.CenterVertically,
                    ) {
                        Sym(if (copied) "checkmark" else "doc.on.doc", 11.dp, color = p.secondaryLabel)
                        T(if (copied) L("Copied") else L("Copy"), style = Type.caption2.medium, color = p.secondaryLabel)
                    }
                }
                if (!briefFolded) SelectionContainer {
                    T(brief, Modifier.fillMaxWidth(), style = if (subagent) Type.footnote else Type.caption.copy(fontSize = 12.sp, fontFamily = FontFamily.Monospace), color = p.label)
                }
            }
        }

        // The output, as a terminal shows it
        if (output.isNotEmpty()) {
            val lineCount = output.split('\n').size
            val shape = Rounded(16.dp)
            Column(Modifier.fillMaxWidth().clip(shape).background(Color(0xFF0A0B0F)).border(0.5.dp, Color.White.copy(alpha = 0.10f), shape)) {
                Row(Modifier.fillMaxWidth().background(Color.White.copy(alpha = 0.05f)).padding(horizontal = 13.dp, vertical = 8.dp)) {
                    T(L("Output · %lld lines", lineCount), style = Type.caption2.medium.monospacedDigits, color = Color.White.copy(alpha = 0.62f))
                    Spacer(Modifier.weight(1f))
                    if (isRunning) T(L("Live"), style = Type.caption2.semibold, color = p.green)
                }
                val scroll = rememberScrollState()
                LaunchedEffect(Unit) { scroll.scrollTo(scroll.maxValue) }
                LaunchedEffect(output, scroll.maxValue) { if (isRunning) scroll.animateScrollTo(scroll.maxValue) }
                Box(Modifier.fillMaxWidth().heightIn(max = 280.dp).verticalScroll(scroll).padding(13.dp)) {
                    SelectionContainer {
                        T(output, Modifier.fillMaxWidth(), style = Type.caption.copy(fontSize = 11.5.sp, fontFamily = FontFamily.Monospace), color = Color(0xFFE0E0E0))
                    }
                }
            }
        } else if (isRunning && summary.isEmpty()) {
            T(L("No output yet"), Modifier.padding(horizontal = 4.dp), style = Type.footnote, color = p.secondaryLabel)
        }

        // What it came to
        if (summary.isNotEmpty()) {
            Column(card.padding(14.dp), verticalArrangement = Arrangement.spacedBy(6.dp)) {
                T(L("Summary"), style = Type.caption.medium, color = p.secondaryLabel)
                MarkdownText(summary, Modifier.fillMaxWidth())
            }
        }
    }
}
