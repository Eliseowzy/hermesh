package io.hermesh.android.ui

import android.graphics.Bitmap
import androidx.compose.animation.core.Animatable
import androidx.compose.animation.core.CubicBezierEasing
import androidx.compose.animation.core.animateFloatAsState
import androidx.compose.animation.core.tween
import androidx.compose.foundation.Canvas
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.aspectRatio
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.remember
import androidx.compose.ui.Modifier
import androidx.compose.ui.composed
import androidx.compose.ui.draw.blur
import androidx.compose.ui.draw.clipToBounds
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.graphics.BlendMode
import androidx.compose.ui.graphics.Brush
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.ImageShader
import androidx.compose.ui.graphics.ShaderBrush
import androidx.compose.ui.graphics.StrokeCap
import androidx.compose.ui.graphics.TileMode
import androidx.compose.ui.graphics.asImageBitmap
import androidx.compose.ui.graphics.drawscope.scale
import androidx.compose.ui.graphics.drawscope.translate
import androidx.compose.ui.graphics.graphicsLayer
import androidx.compose.ui.semantics.clearAndSetSemantics
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.unit.dp
import kotlin.math.PI
import kotlin.math.cos
import kotlin.math.max
import kotlin.math.min
import kotlin.math.pow
import kotlin.math.sin
import kotlin.random.Random

// 墨黑 (Ink.swift; docs/cold-start-iphone.md): the first run's fixed look. Near black, hairlines, a white button, and
// colour only where something moves: the mark, the light behind the page, the progress. Motion is quiet: each page's
// blocks rise in turn, the light glides to where the eye goes, and three moments are marked once each (the mark drawn
// at launch, joining, meeting Her). With animations off, everything is in place.

object Ink {
    val background = Color(0.035f, 0.035f, 0.043f) // #09090b
    val card = Color(0.075f, 0.075f, 0.086f) // #131316
    val hairline = Color.White.copy(alpha = 0.09f)
    val accentText = Color(0.616f, 0.69f, 1f) // #9db0ff
    val accentFill = Color(0.357f, 0.475f, 1f).copy(alpha = 0.16f)
    val solid = Color(0.239f, 0.357f, 1f) // #3d5bff
    val buttonText = Color(0.039f, 0.039f, 0.043f)

    /** The brand's light: teal, blue, violet. */
    val aurora = listOf(Color(0.031f, 0.569f, 0.698f), Color(0.184f, 0.42f, 0.941f), Color(0.427f, 0.235f, 0.941f))

    /** The mark's and the particles' brighter colours. */
    val bright = listOf(Color(0.133f, 0.882f, 0.788f), Color(0.243f, 0.482f, 1f), Color(0.482f, 0.38f, 1f), Color(0.796f, 0.827f, 0.984f))

    /** The standard ease of every move: cubic-bezier(.2,.8,.2,1). */
    val ease = CubicBezierEasing(0.2f, 0.8f, 0.2f, 1f)
}

/** Where the two lights sit, by what the page asks the eye to look at. */
enum class InkSpot { LAUNCH, WELCOME, TOP, JOIN, WAIT, JOINED, NOTIFY }

private class Light(val x: Float, val y: Float, val scale: Float, val opacity: Float)

private fun lights(spot: InkSpot): Triple<Light, Light, Pair<Color, Color>> {
    val a = Ink.aurora
    return when (spot) {
        InkSpot.LAUNCH -> Triple(Light(-36f, -34f, 0.5f, 0.9f), Light(36f, -14f, 0.5f, 0.9f), a[0] to a[2])
        InkSpot.WELCOME -> Triple(Light(-120f, -340f, 1f, 1f), Light(140f, -270f, 1f, 1f), a[0] to a[2])
        InkSpot.TOP -> Triple(Light(-150f, -360f, 0.9f, 0.7f), Light(160f, -330f, 0.9f, 0.5f), a[0] to a[2])
        InkSpot.JOIN -> Triple(Light(-150f, 300f, 1f, 0.7f), Light(150f, 340f, 1f, 0.6f), a[0] to a[2])
        InkSpot.WAIT -> Triple(Light(-70f, -150f, 0.8f, 0.75f), Light(80f, -120f, 0.8f, 0.75f), a[0] to a[2])
        InkSpot.JOINED -> Triple(Light(-80f, -40f, 1.25f, 1f), Light(90f, -10f, 1.25f, 1f), a[1] to a[2])
        InkSpot.NOTIFY -> Triple(Light(-150f, -360f, 0.9f, 0.35f), Light(160f, -330f, 0.9f, 0.3f), a[0] to a[2])
    }
}

/**
 * Two soft lights in the brand's colours over ink, with a faint grain. They glide (1.5 s) to the page's spot and
 * otherwise only drift, 12 s each way; waiting, they breathe. Under the system bars, as the page's ground.
 */
@Composable
fun InkBackground(spot: InkSpot, modifier: Modifier = Modifier) {
    val still = reduceMotion()
    val (one, two, cs) = lights(spot)
    val glide = tween<Float>(1500, easing = Ink.ease)
    val x1 by animateFloatAsState(one.x, glide, label = "x1")
    val y1 by animateFloatAsState(one.y, glide, label = "y1")
    val s1 by animateFloatAsState(one.scale, glide, label = "s1")
    val o1 by animateFloatAsState(one.opacity, glide, label = "o1")
    val x2 by animateFloatAsState(two.x, glide, label = "x2")
    val y2 by animateFloatAsState(two.y, glide, label = "y2")
    val s2 by animateFloatAsState(two.scale, glide, label = "s2")
    val o2 by animateFloatAsState(two.opacity, glide, label = "o2")
    // Drift, 12 s each way, and breathe, 2.2 s each way, eased in and out: at most 7 px a second, read in the draw step.
    val t by clockSeconds(running = !still, slow = true)
    val grain = remember { grainBrush() }
    Canvas(modifier.fillMaxSize().clipToBounds().clearAndSetSemantics {}) {
        val drift = -1f + 2f * inkEase.transform(backAndForth(t, 12.0))
        val breathe = inkEase.transform(backAndForth(t, 2.2))
        drawRect(Ink.background)
        val dx = if (still) 0f else 10.dp.toPx() * drift
        val dy = if (still) 0f else -6.dp.toPx() * drift
        val all = if (spot == InkSpot.WAIT && !still) 0.5f - 0.22f * breathe else 0.5f
        val c = Offset(size.width / 2 + dx, size.height / 2 + dy)
        for ((l, color) in listOf(floatArrayOf(x1, y1, s1, o1) to cs.first, floatArrayOf(x2, y2, s2, o2) to cs.second)) {
            val center = c + Offset(l[0].dp.toPx(), l[1].dp.toPx())
            val r = 220.dp.toPx() * l[2]
            drawCircle(
                Brush.radialGradient(0f to color, 0.45f to color.copy(alpha = 0.45f), 1f to Color.Transparent, center = center, radius = r),
                r, center, alpha = l[3] * all,
            )
        }
        drawRect(grain, alpha = 0.22f, blendMode = BlendMode.Softlight)
    }
}

private val inkEase = CubicBezierEasing(0.42f, 0f, 0.58f, 1f)

/** 0 to 1 in [each] seconds and back in as many again. */
private fun backAndForth(t: Double, each: Double): Float {
    val u = (t % (2 * each)) / each
    return (if (u > 1) 2 - u else u).toFloat()
}

/** A faint grain, made once: 160 pixels of random white, tiled at half size. */
private fun grainBrush(): ShaderBrush {
    val side = 160
    val pixels = IntArray(side * side) { Random.nextInt(256).let { a -> (a shl 24) or 0xffffff } }
    val bitmap = Bitmap.createBitmap(pixels, side, side, Bitmap.Config.ARGB_8888)
    return ShaderBrush(ImageShader(bitmap.asImageBitmap(), TileMode.Repeated, TileMode.Repeated))
}

/**
 * The nth block of a page coming in: from transparent, 14 dp lower and blurred to in place, 0.7 s, 80 ms after the
 * block before it. Only in ink: the guide after setting up keeps its pages still.
 */
fun Modifier.rise(n: Int, after: Double = 0.0): Modifier = composed {
    val ink = LocalInk.current
    val still = reduceMotion()
    if (!ink || still) return@composed this
    val p = remember { Animatable(0f) }
    LaunchedEffect(Unit) { p.animateTo(1f, tween(700, ((after + n * 0.08) * 1000).toInt(), Ink.ease)) }
    this
        .graphicsLayer {
            alpha = p.value
            translationY = (1 - p.value) * 14.dp.toPx()
        }
        .blur((6 * (1 - p.value)).dp)
}

/** The Hermesh mark as Mark draws it, each beam drawn from its start as far as drawn says (0…1 each). */
@Composable
fun MarkShape(drawn: List<Float> = listOf(1f, 1f, 1f), modifier: Modifier = Modifier) {
    Canvas(modifier.aspectRatio(1f).semantics { contentDescription = "Hermesh" }) {
        val k = size.width / 104
        translate(size.width / 2, size.height / 2) {
            scale(k, k, Offset.Zero) {
                for (i in 0 until 3) {
                    if (drawn[i] <= 0) continue
                    val a = i * PI / 3
                    val d = Offset(cos(a).toFloat(), sin(a).toFloat())
                    val m = Offset(-d.y, d.x) * 10f
                    val p0 = m - d * 37f
                    val p1 = m + d * 37f
                    drawLine(
                        Brush.linearGradient(Ink.bright.take(3), p0, p1), p0, p0 + (p1 - p0) * drawn[i], 12f, StrokeCap.Round,
                        alpha = 0.92f * min(1f, drawn[i] * 8), blendMode = BlendMode.Plus,
                    )
                }
            }
        }
    }
}

private val drawCurve = CubicBezierEasing(0.6f, 0f, 0.2f, 1f)

/** The mark drawing itself, beam after beam, from start (seconds on the clock of clockSeconds). */
@Composable
fun DrawingMark(start: Double, modifier: Modifier = Modifier) {
    val t by clockOnce(start, 1.3)
    val e = t - start
    MarkShape((0 until 3).map { i -> drawCurve.transform(((e - 0.15 - i * 0.16) / 0.7).toFloat().coerceIn(0f, 1f)) }, modifier)
}

/** Two thin rings that spread out from what they surround and fade, once. */
@Composable
fun Ripple(color: Color, modifier: Modifier = Modifier, delay: Double = 0.2) {
    if (reduceMotion()) return
    val rings = listOf(remember { Animatable(0f) }, remember { Animatable(0f) })
    rings.forEachIndexed { i, a ->
        LaunchedEffect(Unit) { a.animateTo(1f, tween(1600, ((delay + i * 0.35) * 1000).toInt(), Ink.ease)) }
    }
    Canvas(modifier.fillMaxSize().clearAndSetSemantics {}) {
        val lw = 1.5.dp.toPx()
        for (a in rings) {
            val v = a.value
            val r = (size.minDimension / 2 - lw / 2) * (0.7f + 1.7f * v)
            drawCircle(color, r, style = androidx.compose.ui.graphics.drawscope.Stroke(lw), alpha = if (v == 0f) 0f else 0.7f * (1 - v))
        }
    }
}

/**
 * A handful of points and short strokes in the brand's colours, flung out from the middle and gone within about a
 * second. Joining is the only moment that has them.
 */
@Composable
fun Burst(modifier: Modifier = Modifier) {
    if (reduceMotion()) return
    class Part {
        val angle = Random.nextDouble(0.0, 2 * PI)
        val speed = Random.nextDouble(1.4, 4.2)
        val line = Random.nextDouble() < 0.35
        val size = Random.nextDouble(1.0, 2.2)
        val life = Random.nextDouble(40.0, 70.0)
        val spin = Random.nextDouble(-0.05, 0.05)
        val color = Ink.bright.random()
    }
    val parts = remember { List(18) { Part() } }
    val start = remember { System.nanoTime() / 1e9 }
    val t by clockOnce(start, 70.0 / 60) // the longest part lives 70 of the iPhone's frames
    Box(modifier) {
        Canvas(Modifier.fillMaxSize().clearAndSetSemantics {}) {
            val frames = (t - start) * 60
            val c = Offset(size.width / 2, size.height / 2)
            val r = 0.95
            val u = density // the iPhone's points
            for (p in parts) {
                if (frames >= p.life) continue
                val k = frames / p.life
                val geo = (1 - r.pow(frames)) / (1 - r) // Σ rⁿ: where a speed that decays by r gets
                val x = c.x + (cos(p.angle) * p.speed * geo * u).toFloat()
                val y = c.y + ((sin(p.angle) * p.speed * geo + 0.6 * (frames - geo)) * u).toFloat() // falls a little
                val alpha = (if (k < 1.0 / 6) k * 6 else if (k > 0.7) (1 - k) / 0.3 else 1.0).toFloat()
                if (p.line) {
                    val a = p.angle + p.spin * frames
                    val h = p.size * 2.2 * u
                    drawLine(
                        p.color, Offset((x - cos(a) * h).toFloat(), (y - sin(a) * h).toFloat()), Offset((x + cos(a) * h).toFloat(), (y + sin(a) * h).toFloat()),
                        1.6f * u, StrokeCap.Round, alpha = max(0f, alpha), blendMode = BlendMode.Plus,
                    )
                } else {
                    drawCircle(p.color, (p.size * u).toFloat(), Offset(x, y), alpha = max(0f, alpha), blendMode = BlendMode.Plus)
                }
            }
        }
    }
}
