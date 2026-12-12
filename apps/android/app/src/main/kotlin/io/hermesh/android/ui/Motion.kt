package io.hermesh.android.ui

import android.util.Log
import androidx.compose.runtime.withFrameNanos
import io.hermesh.android.BuildConfig
import java.util.Locale
import kotlin.math.abs

// Moves that bring something new on screen (a sheet, a pushed page, a menu) are timed: a frame late moves them further.
// The app's frames are drawn on its main thread, so the frame that first builds and draws what they bring would be
// one of theirs and they would jump. They wait for it instead, as UIKit lays a view out before it animates it
// (docs/android-performance.md).

/**
 * Until what was just put on screen has been composed, laid out and drawn once: the next frame starts after that
 * frame's drawing, and a move started then keeps all of its frames.
 */
suspend fun afterFirstDraw() {
    withFrameNanos {} // the frame that composes, lays out and draws it
    withFrameNanos {} // the one after
}

/**
 * In test builds, how one move went, written to the log for the performance test (e2e/android_perf_test.go): how
 * long it waited before it moved, how many frames it took, the longest wait between two of them and which frame it
 * came before, and the largest step in one frame as a share of the way. from and to: where it goes, in frame's values.
 */
class MotionProbe(private val name: String, private val from: Float, private val to: Float) {
    private val start = System.nanoTime()
    private var moved = 0L
    private var last = 0L
    private var lastValue = from
    private var frames = 0
    private var longest = 0L
    private var at = 0
    private var step = 0f

    /** A frame of the move, at value. */
    fun frame(value: Float) {
        if (!BuildConfig.TEST_IDS) return
        val now = System.nanoTime()
        if (frames == 0) {
            moved = now
        } else if (now - last > longest) {
            longest = now - last
            at = frames
        }
        step = maxOf(step, abs(value - lastValue) / abs(to - from).coerceAtLeast(1e-6f))
        last = now
        lastValue = value
        frames++
    }

    /** The move is over. */
    fun done() {
        if (!BuildConfig.TEST_IDS || frames == 0) return
        val ms = { n: Long -> n / 1_000_000 }
        Log.i("HermeshMotion", "$name waited=${ms(moved - start)} frames=$frames longest=${ms(longest)} at=$at step=${String.format(Locale.ROOT, "%.2f", step)}")
    }
}
