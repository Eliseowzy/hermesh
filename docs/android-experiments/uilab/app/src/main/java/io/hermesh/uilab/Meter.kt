package io.hermesh.uilab

import android.app.Activity
import android.os.Debug
import android.os.Handler
import android.os.HandlerThread
import android.util.Log
import android.view.FrameMetrics
import android.view.Window

fun log(s: String) { Log.i("uilab", s) }

// Frame times of the window while a run is on: the whole frame, and the part on the UI thread
// (input, animation, measure and layout, draw), which a software GPU does not distort as much.
class Meter(private val activity: Activity) {
    private val total = ArrayList<Long>(); private val ui = ArrayList<Long>()
    private val thread = HandlerThread("meter").also { it.start() }
    private val listener = Window.OnFrameMetricsAvailableListener { _, m, _ ->
        synchronized(this) {
            total.add(m.getMetric(FrameMetrics.TOTAL_DURATION))
            ui.add(m.getMetric(FrameMetrics.INPUT_HANDLING_DURATION) + m.getMetric(FrameMetrics.ANIMATION_DURATION) + m.getMetric(FrameMetrics.LAYOUT_MEASURE_DURATION) + m.getMetric(FrameMetrics.DRAW_DURATION))
        }
    }
    fun start() { synchronized(this) { total.clear(); ui.clear() }; activity.window.addOnFrameMetricsAvailableListener(listener, Handler(thread.looper)) }
    fun stop(what: String) {
        activity.window.removeOnFrameMetricsAvailableListener(listener)
        val (t, u) = synchronized(this) { total.sorted() to ui.sorted() }
        if (t.isEmpty()) { log("RESULT $what frames=0"); return }
        fun p(l: List<Long>, q: Double) = l[minOf(l.size - 1, (l.size * q).toInt())] / 1e6
        val mi = Debug.MemoryInfo(); Debug.getMemoryInfo(mi)
        log(String.format("RESULT %s frames=%d  ui_ms p50=%.1f p90=%.1f p99=%.1f max=%.1f  ui>8ms=%.1f%% ui>16ms=%.1f%%  total_ms p50=%.1f p90=%.1f p99=%.1f  total>16.7ms=%.1f%%  pss_mb=%d",
            what, t.size, p(u, 0.5), p(u, 0.9), p(u, 0.99), u.last() / 1e6, u.count { it > 8_000_000 } * 100.0 / u.size, u.count { it > 16_000_000 } * 100.0 / u.size,
            p(t, 0.5), p(t, 0.9), p(t, 0.99), t.count { it > 16_700_000 } * 100.0 / t.size, mi.totalPss / 1024))
    }
}
