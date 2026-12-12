package io.hermesh.android.ui

import androidx.compose.animation.core.Animatable
import androidx.compose.animation.core.spring
import androidx.compose.foundation.background
import androidx.compose.foundation.gestures.Orientation
import androidx.compose.foundation.gestures.draggable
import androidx.compose.foundation.gestures.rememberDraggableState
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxHeight
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.widthIn
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clipToBounds
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.graphicsLayer
import androidx.compose.ui.layout.onSizeChanged
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.semantics.CustomAccessibilityAction
import androidx.compose.ui.semantics.customActions
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.rememberTextMeasurer
import androidx.compose.ui.unit.dp
import io.hermesh.android.Haptic
import kotlinx.coroutines.launch
import kotlin.math.abs
import kotlin.math.min

/** A button a row shows when swiped from the trailing edge: its title and colour (red for destructive). */
class SwipeAction(val title: String, val tint: Color? = null, val destructive: Boolean = false, val action: () -> Unit)

/**
 * A list row that swipes from its trailing edge to show its actions (SwiftUI's swipeActions): a tap on one does it,
 * a swipe past most of the row does the first (allowsFullSwipe). Talkback finds them as custom actions.
 */
@Composable
fun SwipeRow(actions: List<SwipeAction>, modifier: Modifier = Modifier, fullSwipe: Boolean = true, background: Color = colors.secondaryGroupedBackground, content: @Composable () -> Unit) {
    if (actions.isEmpty()) {
        Box(modifier) { content() }
        return
    }
    val density = LocalDensity.current
    val scope = rememberCoroutineScope()
    val offset = remember { Animatable(0f) }
    var width by remember { mutableIntStateOf(0) }
    // Each button as wide as its title needs, 74 at least (as iOS's).
    val measurer = rememberTextMeasurer()
    val style = Type.subheadline.medium
    val widths = actions.map { a -> maxOf(with(density) { 74.dp.toPx() }, measurer.measure(a.title, style).size.width + with(density) { 28.dp.toPx() }) }
    val button = widths.minOrNull() ?: 0f
    val open = -widths.sum()
    val full = -width * 0.6f
    fun settle(to: Float) = scope.launch { offset.animateTo(to, spring(stiffness = 500f, dampingRatio = 0.9f)) }
    fun run(a: SwipeAction) {
        settle(0f)
        a.action()
    }
    val red = colors.red
    val grey = colors.gray
    Box(
        modifier.onSizeChanged { width = it.width }.clipToBounds().semantics {
            customActions = actions.map { a -> CustomAccessibilityAction(a.title) { a.action(); true } }
        },
    ) {
        // The actions under the row, as wide as it has moved.
        Row(Modifier.matchParentSize(), horizontalArrangement = Arrangement.End) {
            val shown = -offset.value
            val total = widths.sum()
            for ((i, a) in actions.withIndex()) {
                val each = shown * widths[i] / total
                val fill = a.tint ?: if (a.destructive) red else grey
                // Past a full swipe the first action takes the whole width.
                val w = if (fullSwipe && i == 0 && offset.value < full) shown else if (fullSwipe && offset.value < full) 0f else each
                Box(
                    Modifier.fillMaxHeight().widthIn(min = with(density) { w.toDp() }, max = with(density) { w.toDp() }).background(fill)
                        .tap(label = a.title) { run(a) },
                    contentAlignment = Alignment.Center,
                ) {
                    if (w > button * 0.5f) T(a.title, Modifier.padding(horizontal = 14.dp), style = style, color = Color.White, maxLines = 1)
                }
            }
        }
        Box(
            Modifier.graphicsLayer { translationX = offset.value }.background(background).draggable(
                rememberDraggableState { d ->
                    val next = min(0f, offset.value + d)
                    val crossed = fullSwipe && (offset.value >= full) != (next >= full)
                    if (crossed) Haptic.ARMED.play()
                    scope.launch { offset.snapTo(next) }
                },
                Orientation.Horizontal,
                onDragStopped = { v ->
                    when {
                        fullSwipe && offset.value < full -> run(actions.first())
                        offset.value < open / 2 || v < -800f -> settle(open)
                        else -> settle(0f)
                    }
                },
            ),
        ) {
            content()
            // Open, a tap on the row closes it rather than opening the row.
            if (abs(offset.value) > 1f) Box(Modifier.matchParentSize().tap(label = null) { settle(0f) })
        }
    }
}
