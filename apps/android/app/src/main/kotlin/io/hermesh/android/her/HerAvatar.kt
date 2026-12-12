package io.hermesh.android.her

import android.graphics.Bitmap
import android.graphics.BlurMaskFilter
import android.graphics.Canvas
import android.graphics.LinearGradient
import android.graphics.Matrix
import android.graphics.Paint
import android.graphics.Path
import android.graphics.PorterDuff
import android.graphics.PorterDuffXfermode
import android.graphics.RadialGradient
import android.graphics.RectF
import android.graphics.Shader
import androidx.compose.foundation.layout.size
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.drawscope.DrawScope
import androidx.compose.ui.graphics.drawscope.drawIntoCanvas
import androidx.compose.ui.graphics.nativeCanvas
import androidx.compose.ui.semantics.clearAndSetSemantics
import androidx.compose.ui.unit.Dp
import io.hermesh.android.ui.clockSeconds
import io.hermesh.android.ui.reduceMotion
import kotlinx.coroutines.delay
import kotlin.math.PI
import kotlin.math.abs
import kotlin.math.cos
import kotlin.math.max
import androidx.compose.foundation.Canvas as ComposeCanvas

/**
 * Her's avatar: her cat, with no ground of its own (HerAvatar.swift; the Mac draws the same one, her/Avatar.tsx). She
 * breathes and blinks; entering her conversation, she waves hello; busy, she looks around and bobs; asleep, her eyes
 * are shut and she breathes slowly. Still with animations off.
 *
 * As on iOS, she is three pictures drawn once (shadow, body, eyes) and moved, not drawn again each frame, except for
 * her hello, a second and a quarter long, which is drawn as it goes.
 */
@Composable
fun HerAvatar(size: Dp, modifier: Modifier = Modifier, busy: Boolean = false, asleep: Boolean = false, greet: Boolean = false) {
    val still = reduceMotion()
    var greetStart by remember { mutableStateOf<Double?>(null) }
    // Her hello is drawn at every frame of the display, as iOS draws it; her blink and looking around at 30 frames a
    // second; her breathing alone, slow and a few pixels deep, at 15.
    val t by clockSeconds(!still, everyFrame = greetStart != null, slow = !busy, fastWhile = HerCat::blinking)
    LaunchedEffect(greet, asleep) {
        if (greet && !asleep && !still) {
            greetStart = System.nanoTime() / 1e9
            delay(1300)
        }
        greetStart = null
    }
    ComposeCanvas(modifier.size(size).clearAndSetSemantics {}) {
        val start = greetStart
        val wave = if (start != null && !asleep && t >= start && t - start < HerCat.GREET) (t - start) / HerCat.GREET else null
        if (wave != null) {
            drawIntoCanvas { HerCat.draw(it.nativeCanvas, this.size.width, t, busy, asleep, wave = wave) }
        } else {
            HerCat.drawLoop(this, busy, asleep, if (still) null else t)
        }
    }
}

/** Her's cat at small sizes (rows, model badges, subtitle lines), as Cat.tsx small: body, ears, face and larger eyes alone, still. */
@Composable
fun HerSmallCat(size: Dp, modifier: Modifier = Modifier) {
    ComposeCanvas(modifier.size(size).clearAndSetSemantics {}) {
        drawIntoCanvas { HerCat.draw(it.nativeCanvas, this.size.width, null, busy = false, small = true) }
    }
}

/** The cat, on a 120 grid of which the box 8 16 104 104 shows. */
object HerCat {
    const val GREET = 1.26

    // Her blink: every 4.8 s, its middle at 0.47 of the way, lasting 0.04 of it (0.19 s).
    private const val BLINK_EVERY = 4.8
    private const val BLINK_AT = 0.47
    private const val BLINK_HALF = 0.02

    /** Whether her eyes are shutting or opening at [t], or about to (a slow clock's step ahead): drawn at the full rate. */
    fun blinking(t: Double): Boolean = abs((t / BLINK_EVERY) % 1.0 - BLINK_AT) < BLINK_HALF + 0.1 / BLINK_EVERY

    private fun c(hex: Long, alpha: Double = 1.0): Int = ((alpha * 255).toInt().coerceIn(0, 255) shl 24) or hex.toInt()

    private fun sample(u: Double, stops: List<Pair<Double, Double>>): Double {
        if (u <= stops.first().first) return stops.first().second
        if (u >= stops.last().first) return stops.last().second
        for (i in 0 until stops.size - 1) {
            val (t0, v0) = stops[i]
            val (t1, v1) = stops[i + 1]
            if (u <= t1) {
                val p = (u - t0) / max(1e-6, t1 - t0)
                return v0 + (v1 - v0) * (1 - cos(PI * p)) / 2
            }
        }
        return stops.last().second
    }

    private val body = Path().apply {
        moveTo(60f, 30f)
        cubicTo(84f, 30f, 100f, 48f, 103f, 72f)
        cubicTo(106f, 96f, 92f, 110f, 60f, 110f)
        cubicTo(28f, 110f, 14f, 96f, 17f, 72f)
        cubicTo(20f, 48f, 36f, 30f, 60f, 30f)
        close()
    }
    private val face = Path().apply {
        moveTo(46f, 47f)
        lineTo(74f, 47f)
        cubicTo(86f, 47f, 92f, 55f, 92f, 65.5f)
        cubicTo(92f, 80f, 82f, 88f, 60f, 88f)
        cubicTo(38f, 88f, 28f, 80f, 28f, 65.5f)
        cubicTo(28f, 55f, 34f, 47f, 46f, 47f)
        close()
    }

    private fun triangle(ax: Float, ay: Float, bx: Float, by: Float, cx: Float, cy: Float) = Path().apply {
        moveTo(ax, ay)
        lineTo(bx, by)
        lineTo(cx, cy)
        close()
    }

    private val ear = triangle(30f, 53f, 26f, 25f, 50f, 37f)
    private val earInside = triangle(33f, 45f, 31.5f, 33f, 42.5f, 38.5f)
    private val mirror = Matrix().apply { setValues(floatArrayOf(-1f, 0f, 120f, 0f, 1f, 0f, 0f, 0f, 1f)) }
    private val mouth = Path().apply {
        moveTo(55.2f, 71.2f)
        quadTo(57.6f, 74.5f, 60f, 71.2f)
        quadTo(62.4f, 74.5f, 64.8f, 71.2f)
    }
    private val wavePaw = Path().apply {
        moveTo(88.5f, 77.5f)
        cubicTo(90f, 69f, 94.5f, 59f, 97.4f, 54.4f)
        cubicTo(100.4f, 49.4f, 108f, 48.8f, 111.8f, 53.6f)
        cubicTo(115.4f, 58.2f, 113.3f, 65.6f, 108.6f, 72.6f)
        cubicTo(105.2f, 77.6f, 101.4f, 82.5f, 96.4f, 83.5f)
        cubicTo(91.4f, 84.5f, 87.5f, 82.4f, 88.5f, 77.5f)
        close()
    }

    private val coat = intArrayOf(c(0xf1f3ff), c(0xd7ddff), c(0xb3bcf2)) to floatArrayOf(0f, 0.55f, 1f)
    private val pawCoat = intArrayOf(c(0xecefff), c(0xd4dcff), c(0xc3cbf6)) to floatArrayOf(0f, 0.52f, 1f)
    private val earColor = c(0xcbd3fb)
    private const val BLUSH = 0xffa3beL
    private val ink = c(0x3c2f3a)
    private val faceColor = c(0xfafbff)

    const val SHADOW = 1
    const val BODY = 2
    const val EYES = 4

    private fun paint(color: Int, blur: Float = 0f) = Paint(Paint.ANTI_ALIAS_FLAG).apply {
        this.color = color
        if (blur > 0) maskFilter = BlurMaskFilter(blur, BlurMaskFilter.Blur.NORMAL)
    }

    private fun stroke(color: Int, width: Float, round: Boolean = true, blur: Float = 0f) = paint(color, blur).apply {
        style = Paint.Style.STROKE
        strokeWidth = width
        strokeJoin = Paint.Join.ROUND
        if (round) strokeCap = Paint.Cap.ROUND
    }

    private fun oval(x: Float, y: Float, w: Float, h: Float) = RectF(x, y, x + w, y + h)

    /** Draws her in a square side px wide; time null holds her still; wave (0..<1) plays her greeting; small draws body, ears, face and larger eyes alone. */
    fun draw(cv: Canvas, side: Float, time: Double?, busy: Boolean, asleep: Boolean = false, small: Boolean = false, wave: Double? = null, parts: Int = SHADOW or BODY or EYES) {
        val k = side / 104
        cv.save()
        cv.scale(k, k)
        cv.translate(-8f, -16f)
        // Blurs by the Mac's standard deviation, in the grid's units.
        fun soft(deviation: Double) = (deviation * 1.2).toFloat()
        val fill = Paint(Paint.ANTI_ALIAS_FLAG).apply { shader = RadialGradient(44f, 50f, 72f, coat.first, coat.second, Shader.TileMode.CLAMP) }
        if (small) {
            for (side2 in listOf<Matrix?>(null, mirror)) {
                val e = Path(ear).apply { side2?.let { transform(it) } }
                cv.drawPath(e, paint(earColor))
                cv.drawPath(e, stroke(earColor, 8f, round = false))
            }
            cv.drawPath(body, fill)
            cv.drawPath(face, paint(faceColor))
            for (x in listOf(47.5f, 72.5f)) cv.drawOval(oval(x - 5.2f, 64 - 5.9f, 10.4f, 11.8f), paint(ink))
            cv.restore()
            return
        }
        if (parts and SHADOW != 0) cv.drawOval(oval(26f, 107.4f, 68f, 7.2f), paint(c(0x4b4660, 0.12), soft(1.1)))

        // She breathes from the ground up; greeting, she perks and tilts; busy, a quicker bob.
        val t = time ?: 0.0
        if (wave != null) {
            val u = wave
            val dy = sample(u, listOf(0.0 to 0.0, 0.10 to 0.0, 0.24 to -3.7, 0.44 to -2.5, 0.62 to -3.2, 0.82 to 0.0, 1.0 to 0.0))
            val rot = sample(u, listOf(0.0 to 0.0, 0.10 to 0.0, 0.24 to -4.2, 0.44 to -2.8, 0.62 to -4.0, 0.82 to 0.8, 1.0 to 0.0))
            val sx = sample(u, listOf(0.0 to 1.0, 0.10 to 1.03, 0.24 to 0.985, 0.62 to 1.0, 0.82 to 1.02, 1.0 to 1.0))
            val sy = sample(u, listOf(0.0 to 1.0, 0.10 to 0.96, 0.24 to 1.02, 0.62 to 1.0, 0.82 to 0.98, 1.0 to 1.0))
            cv.translate(60f, (110 + dy).toFloat())
            cv.rotate(rot.toFloat())
            cv.scale(sx.toFloat(), sy.toFloat())
            cv.translate(-60f, -110f)
        } else {
            val breath = if (time == null) 0.0 else (1 - cos(2 * PI * t / (if (busy) 0.8 else if (asleep) 5.0 else 3.4))) / 2
            cv.translate(60f, 110f)
            cv.scale((1 + (if (busy) 0.03 else 0.02) * breath).toFloat(), (1 - (if (busy) 0.04 else 0.025) * breath).toFloat())
            cv.translate(-60f, -110f)
        }

        if (parts and BODY != 0) {
            val earL = wave?.let { sample(it, listOf(0.0 to 0.0, 0.22 to -5.0, 0.58 to -3.0, 0.80 to 0.0, 1.0 to 0.0)) } ?: 0.0
            val earR = wave?.let { sample(it, listOf(0.0 to 0.0, 0.20 to 7.0, 0.38 to -3.0, 0.56 to 6.0, 0.76 to 0.0, 1.0 to 0.0)) } ?: 0.0
            for (right in listOf(false, true)) {
                val m = Matrix()
                if (right) m.set(mirror)
                m.postRotate((if (right) earR else earL).toFloat(), if (right) 80f else 40f, 45f)
                val e = Path(ear).apply { transform(m) }
                cv.drawPath(e, paint(earColor))
                cv.drawPath(e, stroke(earColor, 8f, round = false))
                val inside = Path(earInside).apply { transform(m) }
                cv.drawPath(inside, paint(c(BLUSH, 0.55), soft(0.8)))
                cv.drawPath(inside, stroke(c(BLUSH, 0.55), 3f, round = false, blur = soft(0.8)))
            }
            cv.drawOval(oval(8.5f, 78.5f, 15f, 15f), fill)
            val tuck = wave?.let { sample(it, listOf(0.0 to 0.0, 0.12 to -8.8, 0.84 to -8.8, 1.0 to 0.0)) } ?: 0.0
            cv.drawOval(oval((96.5 + tuck).toFloat(), 78.5f, 15f, 15f), fill)
            cv.drawPath(body, fill)
            cv.save()
            cv.rotate(-30f, 37f, 47f)
            cv.drawOval(oval(30f, 43.4f, 14f, 7.2f), paint(c(0xffffff, 0.5), soft(1.1)))
            cv.restore()
            cv.drawPath(face, paint(faceColor, soft(0.8)))
            val blushAlpha = wave?.let { sample(it, listOf(0.0 to 0.6, 0.22 to 0.85, 0.74 to 0.85, 1.0 to 0.6)) } ?: 0.6
            for (x in listOf(37f, 83f)) cv.drawOval(oval(x - 6.5f, 68.6f, 13f, 8.8f), paint(c(BLUSH, blushAlpha), soft(2.4)))
            cv.drawPath(mouth, stroke(ink, 2.1f))
        }

        // The eyes: a blink every 4.8 s; greeting, smiling arcs between two quick blinks; busy, looking from side to side.
        if (parts and EYES != 0) {
            if (wave != null) {
                val u = wave
                val smiling = u >= 0.10 && u < 0.84
                for (x in listOf(48.5f, 71.5f)) {
                    cv.save()
                    cv.translate(x, 64f)
                    if (smiling) {
                        cv.scale(1f, sample(u, listOf(0.10 to 0.35, 0.19 to 1.0, 0.75 to 1.0, 0.83 to 0.35)).toFloat())
                        val arc = Path().apply {
                            moveTo(-4.4f, 1.2f)
                            quadTo(0f, -4.6f, 4.4f, 1.2f)
                        }
                        cv.drawPath(arc, stroke(ink, 2.35f))
                    } else {
                        val open = if (u < 0.10) sample(u, listOf(0.0 to 1.0, 0.09 to 0.12)) else sample(u, listOf(0.84 to 0.12, 0.94 to 1.0, 1.0 to 1.0))
                        cv.scale(1f, open.toFloat())
                        eye(cv)
                    }
                    cv.restore()
                }
            } else {
                val phase = (t / BLINK_EVERY) % 1.0
                val open = if (time != null && abs(phase - BLINK_AT) < BLINK_HALF) 0.1 + 0.9 * abs(phase - BLINK_AT) / BLINK_HALF else 1.0
                val lookX = if (busy && time != null) (-2.5 * cos(2 * PI * t / 2.4)).toFloat() else 0f
                val lookY = if (busy && time != null) -2.5f else 0f
                for (x in listOf(48.5f, 71.5f)) {
                    if (asleep) { // shut: a lid's curve
                        val lid = Path().apply {
                            moveTo(x - 4.4f, 63.4f)
                            quadTo(x, 68.2f, x + 4.4f, 63.4f)
                        }
                        cv.drawPath(lid, stroke(ink, 2.1f))
                        continue
                    }
                    cv.save()
                    cv.translate(x + lookX, 64 + lookY)
                    cv.scale(1f, open.toFloat())
                    eye(cv)
                    cv.restore()
                }
            }
        }

        // Raised waving paw, feathered at the shoulder (94, 79), with a soft pink paw pad.
        if (wave != null) {
            val u = wave
            val alpha = sample(u, listOf(0.0 to 0.0, 0.09 to 1.0, 0.85 to 1.0, 0.93 to 0.0, 1.0 to 0.0))
            if (alpha > 0.005) {
                val dx = sample(u, listOf(0.0 to -6.8, 0.21 to 0.0, 0.37 to 1.45, 0.53 to 0.0, 0.69 to 1.25, 0.84 to -2.1, 0.93 to -6.8, 1.0 to -6.8))
                val dy = sample(u, listOf(0.0 to 12.5, 0.21 to 0.0, 0.37 to 0.6, 0.53 to 0.0, 0.69 to 0.5, 0.84 to 4.2, 0.93 to 12.5, 1.0 to 12.5))
                val rot = sample(u, listOf(0.0 to 34.0, 0.21 to -9.0, 0.37 to 20.0, 0.53 to -8.0, 0.69 to 18.0, 0.84 to 20.0, 0.93 to 34.0, 1.0 to 34.0))
                val sc = sample(u, listOf(0.0 to 0.72, 0.21 to 1.0, 0.84 to 0.92, 0.93 to 0.72, 1.0 to 0.72)).toFloat()
                cv.saveLayerAlpha(null, (alpha * 255).toInt())
                cv.translate((94 + dx).toFloat(), (79 + dy).toFloat())
                cv.rotate(rot.toFloat())
                cv.scale(sc, sc)
                cv.translate(-94f, -79f)
                cv.save()
                cv.translate(97.5f, 59.5f)
                cv.rotate(24f)
                cv.drawOval(oval(-4.2f, -6.8f, 8.4f, 13.6f), paint(c(0x4b4660, 0.09), soft(1.3)))
                cv.restore()
                cv.saveLayer(null, null)
                cv.drawPath(wavePaw, Paint(Paint.ANTI_ALIAS_FLAG).apply { shader = LinearGradient(106f, 50f, 91f, 83f, pawCoat.first, pawCoat.second, Shader.TileMode.CLAMP) })
                cv.save()
                cv.translate(104.8f, 59.4f)
                cv.rotate(22f)
                val pad = paint(c(BLUSH, 0.82), soft(0.3))
                cv.drawOval(oval(-3.4f, 2.3f - 2.5f, 6.8f, 5.0f), pad)
                for ((tx, ty, tr, rx, ry) in listOf(
                    listOf(-3.3f, -2.0f, -18f, 1.3f, 1.6f), listOf(0f, -3.2f, 0f, 1.35f, 1.7f), listOf(3.3f, -2.0f, 18f, 1.3f, 1.6f),
                )) {
                    cv.save()
                    cv.translate(tx, ty)
                    cv.rotate(tr)
                    cv.drawOval(oval(-rx, -ry, rx * 2, ry * 2), pad)
                    cv.restore()
                }
                cv.restore()
                val mask = Paint(Paint.ANTI_ALIAS_FLAG).apply {
                    shader = LinearGradient(104f, 68f, 93f, 83.5f, intArrayOf(c(0xffffff), c(0xffffff), 0), floatArrayOf(0f, 0.72f, 1f), Shader.TileMode.CLAMP)
                    xfermode = PorterDuffXfermode(PorterDuff.Mode.DST_IN)
                }
                cv.drawRect(70f, 36f, 124f, 92f, mask)
                cv.restore()
                cv.restore()
            }
        }
        cv.restore()
    }

    private fun eye(cv: Canvas) {
        cv.drawOval(oval(-4.1f, -4.7f, 8.2f, 9.4f), paint(ink))
        cv.drawOval(oval(0.05f, -2.85f, 2.5f, 2.5f), paint(c(0xffffff)))
    }

    private class Pictures(val shadow: Bitmap, val body: Bitmap, val eyes: Bitmap)

    private val made = HashMap<String, Pictures>()

    private fun pictures(px: Int, asleep: Boolean): Pictures = made.getOrPut("$px/$asleep") {
        if (made.size > 24) made.clear()
        fun picture(parts: Int) = Bitmap.createBitmap(px, px, Bitmap.Config.ARGB_8888).also {
            draw(Canvas(it), px.toFloat(), null, busy = false, asleep = asleep, parts = parts)
        }
        Pictures(picture(SHADOW), picture(BODY), picture(EYES))
    }

    /** Her at rest or moving (t), from her three pictures: her body breathing from the ground up, her eyes blinking and, busy, looking from side to side. */
    fun drawLoop(s: DrawScope, busy: Boolean, asleep: Boolean, t: Double?) {
        val px = s.size.width.toInt().coerceAtLeast(1)
        val p = pictures(px, asleep)
        val k = px / 104f
        s.drawIntoCanvas { ci ->
            val cv = ci.nativeCanvas
            cv.save()
            cv.clipRect(0f, 0f, px.toFloat(), px.toFloat())
            cv.drawBitmap(p.shadow, 0f, 0f, null)
            val period = if (busy) 0.8 else if (asleep) 5.0 else 3.4
            val breath = if (t == null) 0.0 else (1 - cos(2 * PI * t / period)) / 2
            cv.save()
            cv.scale((1 + (if (busy) 0.03 else 0.02) * breath).toFloat(), (1 - (if (busy) 0.04 else 0.025) * breath).toFloat(), 52 * k, 94 * k)
            cv.drawBitmap(p.body, 0f, 0f, null)
            var open = 1f
            var lookX = 0f
            var lookY = 0f
            if (!asleep && t != null) {
                val phase = (t / 4.8) % 1.0
                open = if (abs(phase - 0.47) < 0.02) (0.1 + 0.9 * abs(phase - 0.47) / 0.02).toFloat() else 1f
                if (busy) {
                    lookX = (-2.5 * cos(2 * PI * t / 2.4)).toFloat() * k
                    lookY = -2.5f * k
                }
            }
            cv.translate(lookX, lookY)
            cv.scale(1f, open, 52 * k, 48 * k)
            cv.drawBitmap(p.eyes, 0f, 0f, null)
            cv.restore()
            cv.restore()
        }
    }
}
