package io.hermesh.android.ui

import androidx.compose.animation.core.Animatable
import androidx.compose.animation.core.spring
import androidx.compose.foundation.Canvas
import androidx.compose.foundation.layout.size
import androidx.compose.runtime.Composable
import androidx.compose.runtime.Stable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.graphics.StrokeCap
import androidx.compose.ui.graphics.drawscope.rotate
import androidx.compose.ui.input.nestedscroll.NestedScrollConnection
import androidx.compose.ui.input.nestedscroll.NestedScrollSource
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.unit.Dp
import androidx.compose.ui.unit.Velocity
import androidx.compose.ui.unit.dp
import io.hermesh.android.Haptic
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.launch
import kotlin.math.floor
import kotlin.math.max
import kotlin.math.min

/**
 * iOS's activity indicator: eight spokes, the lit one going round. progress (0…1) draws the spokes that have come while
 * a refresh is pulled, still.
 */
@Composable
fun ActivityIndicator(modifier: Modifier = Modifier, size: Dp = 20.dp, progress: Float? = null, color: androidx.compose.ui.graphics.Color? = null) {
    val spokes = 8
    // Round once in 0.8 s, read in the draw step: it redraws the spokes alone.
    val t by clockSeconds(running = progress == null)
    val ink = color ?: colors.secondaryLabel
    Canvas(modifier.size(size)) {
        val r = this.size.minDimension / 2
        val w = r * 0.24f
        val lit = if (progress == null) floor((t % 0.8) / 0.8 * spokes).toInt() else 0
        for (i in 0 until spokes) {
            val shown = progress?.let { i < (it * spokes).toInt().coerceAtLeast(0) } ?: true
            if (!shown) continue
            // Spokes fade behind the lit one, as the system's.
            val age = ((lit - i) % spokes + spokes) % spokes
            val alpha = if (progress != null) 0.75f else 1f - age * 0.1f
            rotate(i * 360f / spokes) {
                drawLine(ink.copy(alpha = ink.alpha * alpha), Offset(center.x, center.y - r * 0.45f), Offset(center.x, center.y - r + w / 2), w, StrokeCap.Round)
            }
        }
    }
}

/** A pull to refresh at the top of a list: how far it is pulled, and whether it is refreshing. */
@Stable
class RefreshState internal constructor(private val scope: CoroutineScope, private val threshold: Float, private val hold: Float) {
    private val pull = Animatable(0f)
    var refreshing by mutableStateOf(false)
        private set
    var onRefresh: (suspend () -> Unit)? = null

    /** How far the list is pulled down, in pixels. */
    val offset: Float get() = pull.value

    /** How much of the pull is done, to the point it refreshes. */
    val progress: Float get() = min(pull.value / threshold, 1f)

    val connection = object : NestedScrollConnection {
        override fun onPreScroll(available: Offset, source: NestedScrollSource): Offset {
            // Scrolling back up takes the pull in first.
            if (available.y < 0 && pull.value > 0 && source == NestedScrollSource.UserInput) {
                val next = max(pull.value + available.y, 0f)
                val used = next - pull.value
                scope.launch { pull.snapTo(next) }
                return Offset(0f, used)
            }
            return Offset.Zero
        }

        override fun onPostScroll(consumed: Offset, available: Offset, source: NestedScrollSource): Offset {
            if (available.y > 0 && source == NestedScrollSource.UserInput) {
                // Harder the further it goes, as a rubber band.
                val resist = 0.5f * (1f - min(pull.value / (threshold * 3), 0.8f))
                scope.launch { pull.snapTo(pull.value + available.y * resist) }
                return Offset(0f, available.y)
            }
            return Offset.Zero
        }

        override suspend fun onPreFling(available: Velocity): Velocity {
            if (pull.value <= 0f) return Velocity.Zero
            release()
            return available
        }
    }

    private fun release() {
        val go = onRefresh
        if (pull.value >= threshold && !refreshing && go != null) {
            refreshing = true
            Haptic.ARMED.play()
            scope.launch {
                pull.animateTo(hold, spring(stiffness = 600f))
                try {
                    go()
                } finally {
                    refreshing = false
                    pull.animateTo(0f, spring(stiffness = 400f))
                }
            }
        } else if (refreshing) {
            scope.launch { pull.animateTo(hold, spring(stiffness = 600f)) }
        } else {
            scope.launch { pull.animateTo(0f, spring(stiffness = 600f)) }
        }
    }
}

@Composable
fun rememberRefreshState(onRefresh: (suspend () -> Unit)?): RefreshState {
    val scope = rememberCoroutineScope()
    val density = LocalDensity.current
    val state = remember { RefreshState(scope, with(density) { 90.dp.toPx() }, with(density) { 54.dp.toPx() }) }
    state.onRefresh = onRefresh
    return state
}
