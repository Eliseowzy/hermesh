package io.hermesh.android.session

import androidx.compose.animation.core.LinearOutSlowInEasing
import androidx.compose.foundation.Canvas
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.alpha
import androidx.compose.ui.draw.drawBehind
import androidx.compose.ui.geometry.CornerRadius
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.geometry.RoundRect
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.Path
import androidx.compose.ui.graphics.PathEffect
import androidx.compose.ui.graphics.drawscope.Stroke
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.text.AnnotatedString
import androidx.compose.ui.text.buildAnnotatedString
import androidx.compose.ui.text.withStyle
import androidx.compose.ui.unit.dp
import io.hermesh.android.ui.Rounded
import io.hermesh.android.ui.Sym
import io.hermesh.android.ui.T
import io.hermesh.android.ui.Type
import io.hermesh.android.ui.colors
import io.hermesh.android.ui.medium
import io.hermesh.android.ui.monospaced
import io.hermesh.android.ui.monospacedDigits
import io.hermesh.android.ui.reduceMotion
import io.hermesh.kit.L
import io.hermesh.sessions.IndexedTodoStep
import io.hermesh.sessions.TodoRailPosition
import io.hermesh.sessions.TodoSpineWindow
import io.hermesh.sessions.TodoStepStatus

// The live checklist at the foot of the conversation: an icon column in line with the connection line, a spine down
// it (done steps solid sage, what is to come dashed), and a tinted rail behind steps that run together. A port of
// SessionPage.swift's SessionTodoSpine.

private enum class SpineSegment { None, Traversed, ActiveBridge, Future }

private val tokenRegex = Regex("`([^`]+)`|(\\b[a-zA-Z0-9_.-]+/[a-zA-Z0-9_./-]+|\\b[a-zA-Z0-9_-]+\\.(?:swift|tsx?|jsx?|go|rs|py|css|html|md|json|ya?ml|sql|db|app)\\b)")

@Composable
fun SessionTodoSpine(window: TodoSpineWindow) {
    val active = window.active.map { it.index }.toSet()
    val firstActive = window.active.firstOrNull()?.index ?: 0
    val lastActive = window.active.lastOrNull()?.index ?: 0
    fun segment(step: IndexedTodoStep): SpineSegment = when {
        step.index >= window.total - 1 -> SpineSegment.None
        // On a rail, the rail joins the steps: only its last step has a line, to what comes after.
        step.rail != null && step.rail != TodoRailPosition.Last -> SpineSegment.None
        step.index < firstActive && (step.status == TodoStepStatus.Completed || step.status == TodoStepStatus.Skipped) -> SpineSegment.Traversed
        step.index >= lastActive -> SpineSegment.Future
        else -> SpineSegment.ActiveBridge
    }
    Column(Modifier.fillMaxWidth().padding(top = 3.dp).testTag("thread-todo-card")) {
        for (step in window.all) {
            val toRail = step.index + 1 < window.all.size && window.all[step.index + 1].rail == TodoRailPosition.First
            TodoNode(step, step.index in active, window.total, segment(step), toRail)
        }
    }
}

@Composable
private fun TodoNode(step: IndexedTodoStep, active: Boolean, total: Int, seg: SpineSegment, toRail: Boolean) {
    val p = colors
    val railColor = p.accent.copy(alpha = 0.15f)
    val lineColor = when (seg) {
        SpineSegment.Traversed -> p.green.copy(alpha = 0.34f)
        SpineSegment.Future -> p.quaternaryLabel
        else -> p.separator
    }
    val code = p.tertiaryFill
    val tertiary = p.tertiaryLabel
    Row(
        Modifier.fillMaxWidth()
            .drawBehind {
                // The rail behind the glyph, rounded where it starts and ends, the step's whole height between.
                step.rail?.let { rail ->
                    val top = if (rail == TodoRailPosition.First) 3.5.dp.toPx() else 0f
                    val bottom = if (rail == TodoRailPosition.Last) 29.5.dp.toPx() else size.height
                    if (bottom > top) {
                        val r = CornerRadius(11.dp.toPx())
                        val path = Path().apply {
                            addRoundRect(
                                RoundRect(
                                    -3.dp.toPx(), top, 19.dp.toPx(), bottom,
                                    topLeftCornerRadius = if (rail == TodoRailPosition.First) r else CornerRadius.Zero,
                                    topRightCornerRadius = if (rail == TodoRailPosition.First) r else CornerRadius.Zero,
                                    bottomRightCornerRadius = if (rail == TodoRailPosition.Last) r else CornerRadius.Zero,
                                    bottomLeftCornerRadius = if (rail == TodoRailPosition.Last) r else CornerRadius.Zero,
                                ),
                            )
                        }
                        drawPath(path, railColor)
                    }
                }
                // The spine down to the next step; below a rail's end and up to a rail's start it stops at the rail.
                if (seg != SpineSegment.None) {
                    val startY = (if (step.rail == TodoRailPosition.Last) 31.5.dp else if (active) 25.dp else 22.5.dp).toPx()
                    val endY = size.height + (if (toRail) 1.5.dp else 6.5.dp).toPx()
                    if (endY > startY) {
                        val x = 8.dp.toPx()
                        drawLine(
                            lineColor, Offset(x, startY), Offset(x, endY), strokeWidth = 1.dp.toPx(),
                            pathEffect = if (seg == SpineSegment.Future) PathEffect.dashPathEffect(floatArrayOf(2.5.dp.toPx(), 2.5.dp.toPx())) else null,
                        )
                    }
                }
            }
            .padding(vertical = if (active) 6.5.dp else 4.5.dp)
            .testTag("thread-todo-step-${step.index}"),
        horizontalArrangement = Arrangement.spacedBy(9.dp),
    ) {
        Box(Modifier.size(16.dp, 20.dp), contentAlignment = Alignment.Center) { StepGlyph(step.status) }
        if (active) {
            val failed = step.status == TodoStepStatus.Failed
            T(
                styledStepText(step.text, if (failed) null else "${step.index + 1}/$total", code, tertiary),
                Modifier.weight(1f), style = Type.subheadline.medium, color = if (failed) p.red else p.label,
            )
        } else {
            Row(Modifier.weight(1f), verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(6.dp)) {
                val pending = step.status == TodoStepStatus.Pending
                T(
                    styledStepText(step.text, null, code, tertiary), Modifier.weight(1f, fill = false).alpha(if (pending) 0.88f else 1f),
                    style = Type.subheadline, color = if (pending) p.secondaryLabel else p.tertiaryLabel,
                )
                if (step.status == TodoStepStatus.Skipped) {
                    T(L("Skipped"), Modifier.background(p.fill2, Rounded(4.dp)).padding(horizontal = 5.dp, vertical = 1.dp), style = Type.caption2.medium, color = p.tertiaryLabel)
                }
            }
        }
    }
}

@Composable
private fun StepGlyph(status: TodoStepStatus) {
    val p = colors
    when (status) {
        TodoStepStatus.InProgress -> TodoRunningDot()
        TodoStepStatus.Completed -> Sym("checkmark", 11.dp, color = p.green.copy(alpha = 0.8f))
        TodoStepStatus.Skipped -> Sym("minus", 11.dp, color = p.tertiaryLabel)
        TodoStepStatus.Failed -> Sym("xmark", 11.dp, color = p.red)
        TodoStepStatus.Pending -> Box(Modifier.size(10.dp).border(1.35.dp, p.quaternaryLabel, CircleShape))
    }
}

/** A step in progress: a dot, a ring going out from it and fading every 1.6 s (still, with animations off). */
@Composable
private fun TodoRunningDot() {
    val p = colors
    val still = reduceMotion
    Box(Modifier.size(14.dp), contentAlignment = Alignment.Center) {
        if (still) {
            Box(Modifier.size(14.dp).alpha(0.4f).border(1.dp, p.accent, CircleShape))
        } else {
            val t by io.hermesh.android.ui.clockSeconds()
            Canvas(Modifier.size(14.dp)) {
                val k = LinearOutSlowInEasing.transform(((t % 1.6) / 1.6).toFloat())
                val scale = 0.55f + (1.1f - 0.55f) * k
                drawCircle(p.accent.copy(alpha = 0.9f * (1 - k)), radius = (size.minDimension / 2 - 0.5.dp.toPx()) * scale, style = Stroke(1.dp.toPx()))
            }
        }
        Box(Modifier.size(6.dp).background(p.accent, CircleShape))
    }
}

/** A step's words, file names and code set in small monospace on a tint, and its place (3/7) after them. */
private fun styledStepText(raw: String, meta: String?, code: Color, metaColor: Color): AnnotatedString = buildAnnotatedString {
    var cursor = 0
    for (m in tokenRegex.findAll(raw)) {
        if (m.range.first > cursor) append(raw.substring(cursor, m.range.first))
        val token = (m.groups[1]?.value ?: m.groups[2]?.value ?: m.value).replace("/", "/​")
        withStyle(Type.footnote.monospaced.toSpanStyle().copy(background = code)) { append(" $token ") }
        cursor = m.range.last + 1
    }
    if (cursor < raw.length) append(raw.substring(cursor))
    if (!meta.isNullOrEmpty()) withStyle(Type.caption.monospacedDigits.toSpanStyle().copy(color = metaColor)) { append("  $meta") }
}
