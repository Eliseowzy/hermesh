package io.hermesh.android.screen

import android.media.MediaCodec
import android.media.MediaFormat
import android.os.Handler
import android.os.HandlerThread
import android.os.Looper
import android.os.SystemClock
import android.util.Log
import android.view.Surface
import java.util.ArrayDeque
import java.util.concurrent.CountDownLatch
import java.util.concurrent.TimeUnit

/**
 * Shows the machine's frames, each as soon as it can: no clock. Frames come as H.264 in Annex B, a keyframe with its
 * parameter sets first. MediaCodec, in its asynchronous mode, decodes them straight onto the picture's Surface
 * (docs/android-plan.md 8.1 and 15.5 R8: a SurfaceView shows a frame in about half the time a TextureView takes).
 *
 * Everything the decoder touches happens on one thread of its own: frames are handed to it from the connection's
 * thread, the Surface from the main one. As iOS's ScreenPictureView: wait for a keyframe, ask for one (at most every
 * quarter second) while there is none, and start over from a keyframe when the decoder gives up.
 */
class ScreenPicture {
    private val thread = HandlerThread("screen-decoder").apply { start() }
    private val handler = Handler(thread.looper)
    private val main = Handler(Looper.getMainLooper())

    /** Called (on the decoder's thread) when the frames it has can't be shown and a keyframe is needed. */
    @Volatile var onNeedsKeyframe: (() -> Unit)? = null

    /** Called on the main thread when the first frame was shown. */
    var onFirstFrame: (() -> Unit)? = null

    // The decoder's thread only.
    private var surface: Surface? = null
    private var codec: MediaCodec? = null
    private var sps: ByteArray? = null
    private var free = ArrayDeque<Int>()
    private val pending = ArrayDeque<Pair<Boolean, ByteArray>>()
    private var waitingForKey = true
    private var lastKeyframeRequest = 0L
    private var shown = false
    @Volatile private var stopped = false

    /** Re-arms frame decoding before starting or reconnecting a session. */
    fun prepare() {
        stopped = false
        handler.post {
            waitingForKey = true
            lastKeyframeRequest = 0
            shown = false
            pending.clear()
        }
    }

    /** Stops accepting frames at once, without waiting, and lets the decoder go on its own thread. */
    fun stop() {
        stopped = true
        onNeedsKeyframe = null
        handler.post {
            pending.clear()
            release()
            sps = null
            waitingForKey = true
        }
    }

    /** The picture's Surface came (from the main thread). */
    fun attach(s: Surface) {
        handler.post {
            release()
            surface = s
            waitingForKey = true
            requestKeyframe(force = true)
        }
    }

    /** The Surface goes: the decoder must be done with it before this returns. */
    fun detach() {
        val done = CountDownLatch(1)
        handler.post {
            release()
            surface = null
            waitingForKey = true
            done.countDown()
        }
        done.await(500, TimeUnit.MILLISECONDS)
    }

    /** Ends the decoder's thread for good. */
    fun close() {
        stop()
        handler.post { thread.quitSafely() }
    }

    /** Shows one frame. Any thread. */
    fun show(key: Boolean, annexB: ByteArray) {
        if (stopped) return
        handler.post {
            if (stopped) return@post
            // Behind by more than the decoder can catch up on: start again from the next keyframe.
            if (pending.size > 30) {
                pending.clear()
                waitingForKey = true
            }
            pending.add(key to annexB)
            feed()
        }
    }

    private fun requestKeyframe(force: Boolean = false) {
        val now = SystemClock.uptimeMillis()
        if (!force && now - lastKeyframeRequest < 250) return
        lastKeyframeRequest = now
        onNeedsKeyframe?.invoke()
    }

    private fun feed() {
        while (pending.isNotEmpty()) {
            val (key, data) = pending.first()
            // Another stream (another size): another decoder, from its keyframe.
            val nextSps = spsOf(data)
            if (nextSps != null && !nextSps.contentEquals(sps)) {
                sps = nextSps
                release()
            }
            if (waitingForKey && !key) {
                pending.removeFirst()
                requestKeyframe()
                continue
            }
            if (codec == null && !start()) {
                pending.removeFirst()
                waitingForKey = true
                continue
            }
            val idx = free.pollFirst() ?: return
            pending.removeFirst()
            val c = codec ?: return
            try {
                val buf = c.getInputBuffer(idx) ?: continue
                buf.clear()
                buf.put(data)
                c.queueInputBuffer(idx, 0, data.size, SystemClock.uptimeMillis() * 1000, if (key) MediaCodec.BUFFER_FLAG_KEY_FRAME else 0)
                if (key) waitingForKey = false
            } catch (e: Exception) {
                restart()
                return
            }
        }
    }

    private fun start(): Boolean {
        val s = surface ?: return false
        if (!s.isValid) return false
        return try {
            val c = MediaCodec.createDecoderByType(MediaFormat.MIMETYPE_VIDEO_AVC)
            val format = MediaFormat.createVideoFormat(MediaFormat.MIMETYPE_VIDEO_AVC, 1920, 1080)
            format.setInteger(MediaFormat.KEY_PRIORITY, 0) // real time
            val self = this
            c.setCallback(object : MediaCodec.Callback() {
                override fun onInputBufferAvailable(codec: MediaCodec, index: Int) {
                    if (codec !== self.codec) return
                    free.add(index)
                    feed()
                }

                override fun onOutputBufferAvailable(codec: MediaCodec, index: Int, info: MediaCodec.BufferInfo) {
                    if (codec !== self.codec) return
                    runCatching { codec.releaseOutputBuffer(index, !stopped) }
                    if (!shown && !stopped) {
                        shown = true
                        main.post { onFirstFrame?.invoke() }
                    }
                }

                override fun onError(codec: MediaCodec, e: MediaCodec.CodecException) {
                    if (codec !== self.codec) return
                    Log.w("Screen", "decoder: ${e.diagnosticInfo}")
                    restart()
                }

                override fun onOutputFormatChanged(codec: MediaCodec, format: MediaFormat) {}
            }, handler)
            c.configure(format, s, null, 0)
            c.setVideoScalingMode(MediaCodec.VIDEO_SCALING_MODE_SCALE_TO_FIT)
            c.start()
            codec = c
            true
        } catch (e: Exception) {
            Log.w("Screen", "decoder did not start: $e")
            false
        }
    }

    /** The decoder gave up (a bad frame, the app was away): another one, from a keyframe. */
    private fun restart() {
        release()
        waitingForKey = true
        requestKeyframe(force = true)
    }

    private fun release() {
        val c = codec ?: return
        codec = null
        free.clear()
        runCatching { c.stop() }
        runCatching { c.release() }
    }

    companion object {
        /** The sequence parameter set in an Annex B access unit, or null. */
        fun spsOf(data: ByteArray): ByteArray? {
            var i = 0
            var start = -1
            while (i + 3 <= data.size) {
                if (data[i].toInt() == 0 && data[i + 1].toInt() == 0 && data[i + 2].toInt() == 1) {
                    if (start >= 0 && (data[start].toInt() and 0x1F) == 7) {
                        var end = i
                        if (end > start && data[end - 1].toInt() == 0) end -= 1
                        return data.copyOfRange(start, end)
                    }
                    start = i + 3
                    i += 3
                } else {
                    i += 1
                }
            }
            if (start in 0 until data.size && (data[start].toInt() and 0x1F) == 7) return data.copyOfRange(start, data.size)
            return null
        }
    }
}
