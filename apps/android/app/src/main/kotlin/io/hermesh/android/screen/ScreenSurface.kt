package io.hermesh.android.screen

import android.animation.ValueAnimator
import android.annotation.SuppressLint
import android.content.Context
import android.graphics.Bitmap
import android.graphics.Canvas
import android.graphics.Color
import android.graphics.Paint
import android.graphics.Path
import android.os.Handler
import android.os.Looper
import android.view.HapticFeedbackConstants
import android.view.MotionEvent
import android.view.SurfaceHolder
import android.view.SurfaceView
import android.view.View
import android.view.animation.DecelerateInterpolator
import android.widget.FrameLayout
import androidx.core.view.ViewCompat
import androidx.core.view.WindowInsetsCompat
import hermesh.screen.v1.Screen
import io.hermesh.kit.Pt
import io.hermesh.kit.Rect
import io.hermesh.kit.ScreenViewport
import io.hermesh.kit.Sz
import kotlin.math.abs
import kotlin.math.hypot
import kotlin.math.max
import kotlin.math.min

/** How touches operate the machine (docs/computer-control.md §6.1). */
enum class ScreenMode(val raw: String) {
    /** A tap clicks where it lands; one finger moves the picture. */
    DIRECT("direct"),

    /** One finger moves a pointer drawn here; a tap clicks where it is. */
    TRACKPAD("trackpad"),
    ;

    companion object {
        fun of(raw: String?) = entries.firstOrNull { it.raw == raw }
    }
}

/**
 * The machine's picture and the owner's fingers on it. Zooming and moving the picture happen here, with no round
 * trip; what the machine should do goes out through [send]. As iOS's ScreenSurfaceView; lengths are in pixels, the
 * thresholds iOS gives in points scaled by the screen's density.
 *
 * | Gesture                        | Direct touch             | Trackpad                |
 * |--------------------------------|--------------------------|-------------------------|
 * | tap                            | click where touched      | click at the pointer    |
 * | double tap                     | double click             | double click            |
 * | long press, or two-finger tap  | right click              | right click             |
 * | long press, then drag          | drag                     | drag                    |
 * | one-finger drag                | move the picture         | move the pointer        |
 * | two-finger drag                | scroll                   | scroll                  |
 * | pinch                          | zoom                     | zoom                    |
 */
@SuppressLint("ViewConstructor")
class ScreenSurfaceView(context: Context, val picture: ScreenPicture, private val synthetic: Boolean) : FrameLayout(context) {
    val keys = ScreenKeyField(context)
    var send: ((Screen.Input) -> Unit)? = null
    var onViewChanged: ((Boolean) -> Unit)? = null
    var panning = false

    private val density = resources.displayMetrics.density
    private val video = SurfaceView(context)
    private val marks = Marks(context)

    /** The picture's size in its own pixels. */
    var contentSize: Sz
        get() = viewport.contentSize
        set(value) {
            if (value == viewport.contentSize) return
            viewport.setContentSize(value)
            loc = Pt(value.width / 2, value.height / 2)
            if (!synthetic) video.holder.setFixedSize(value.width.toInt(), value.height.toInt())
            syncTransformed()
            place()
        }

    var mode = ScreenMode.DIRECT
        set(value) {
            if (value == field) return
            field = value
            if (value == ScreenMode.DIRECT) panning = false
            if (value == ScreenMode.TRACKPAD && !safeRect().contains(viewport.onScreen(loc))) loc = viewport.visiblePointerTarget()
            place()
        }

    val viewport = ScreenViewport()
    private var transformed = false

    /** The trackpad's pointer, in the picture's pixels. */
    private var loc = Pt(960.0, 600.0)
    private var safe = Rect.Zero

    init {
        setBackgroundColor(Color.BLACK)
        clipChildren = true
        addView(video, LayoutParams(0, 0))
        addView(marks, LayoutParams(LayoutParams.MATCH_PARENT, LayoutParams.MATCH_PARENT))
        addView(keys, LayoutParams(1, 1))
        contentDescription = "screen-surface"
        video.holder.addCallback(object : SurfaceHolder.Callback {
            override fun surfaceCreated(holder: SurfaceHolder) {
                if (synthetic) drawSynthetic(holder) else picture.attach(holder.surface)
            }

            override fun surfaceChanged(holder: SurfaceHolder, format: Int, width: Int, height: Int) {
                if (synthetic) drawSynthetic(holder)
            }

            override fun surfaceDestroyed(holder: SurfaceHolder) {
                if (!synthetic) picture.detach()
            }
        })
        ViewCompat.setOnApplyWindowInsetsListener(this) { _, insets ->
            val i = insets.getInsets(WindowInsetsCompat.Type.displayCutout() or WindowInsetsCompat.Type.systemBars())
            safeInsets = intArrayOf(i.left, i.top, i.right, i.bottom)
            requestLayout()
            insets
        }
    }

    private var safeInsets = intArrayOf(0, 0, 0, 0)

    override fun onLayout(changed: Boolean, left: Int, top: Int, right: Int, bottom: Int) {
        val w = (right - left).toDouble()
        val h = (bottom - top).toDouble()
        marks.layout(0, 0, right - left, bottom - top)
        keys.layout(0, 0, 1, 1)
        val r = Rect(safeInsets[0].toDouble(), safeInsets[1].toDouble(), w - safeInsets[0] - safeInsets[2], h - safeInsets[1] - safeInsets[3])
        safe = if (r.width > 0 && r.height > 0) r else Rect(0.0, 0.0, w, h)
        viewport.layout(Sz(w, h), safe)
        syncTransformed()
        place()
        // The system's back and its other edge gestures would take the fingers meant for the machine.
        systemGestureExclusionRects = listOf(android.graphics.Rect(0, 0, right - left, bottom - top))
    }

    /** Restores the picture to its default fitted placement inside the safe area. */
    fun resetView() {
        viewport.resetFit()
        panning = false
        syncTransformed()
        place()
    }

    /** Stops gestures in flight and frame decoding at once. */
    fun stop() {
        longTimer?.let(main::removeCallbacks)
        marks.ring = null
        marks.invalidate()
        touches.clear()
        gesture = Gesture.None
        picture.stop()
    }

    private fun safeRect() = safe

    private fun Rect.contains(p: Pt) = p.x >= minX && p.x <= maxX && p.y >= minY && p.y <= maxY

    private fun syncTransformed() {
        val now = viewport.isTransformed
        if (now != transformed) {
            transformed = now
            onViewChanged?.invoke(now)
        }
    }

    private fun place() {
        val f = viewport.pictureFrame
        video.layout(f.x.toInt(), f.y.toInt(), (f.x + f.width).toInt(), (f.y + f.height).toInt())
        marks.pointer = if (mode == ScreenMode.TRACKPAD) viewport.onScreen(loc) else null
        marks.invalidate()
    }

    /**
     * Where on the machine an initiated gesture at p lands, or null when it should not fire. Direct touch strictly
     * requires hitting inside the picture; trackpad mode requires not panning and the pointer being on screen.
     */
    private fun actionTarget(p: Pt): Pt? {
        if (mode == ScreenMode.TRACKPAD) {
            val at = viewport.onScreen(loc)
            if (panning || at.x < 0 || at.y < 0 || at.x > width || at.y > height) return null
            return loc
        }
        return viewport.picturePoint(p)
    }

    /** Fallback coordinate for finishing or continuing a remote drag that already started inside the picture. */
    private fun dragTarget(p: Pt) = if (mode == ScreenMode.TRACKPAD) loc else viewport.clampedPicturePoint(p)

    // What is sent

    private fun button(c: Pt, right: Boolean = false, down: Boolean, clicks: Int = 1) {
        val b = Screen.Button.newBuilder().setX(c.x / contentSize.width).setY(c.y / contentSize.height)
            .setButton(if (right) Screen.MouseButton.MOUSE_BUTTON_RIGHT else Screen.MouseButton.MOUSE_BUTTON_LEFT).setDown(down).setClicks(clicks)
        send?.invoke(Screen.Input.newBuilder().setButton(b).build())
    }

    private fun click(c: Pt, right: Boolean = false, clicks: Int = 1) {
        button(c, right, down = true, clicks = clicks)
        button(c, right, down = false, clicks = clicks)
    }

    private fun move(c: Pt) {
        send?.invoke(Screen.Input.newBuilder().setMove(Screen.Move.newBuilder().setX(c.x / contentSize.width).setY(c.y / contentSize.height)).build())
    }

    private fun wheel(c: Pt, dx: Double, dy: Double) {
        send?.invoke(Screen.Input.newBuilder().setWheel(Screen.Wheel.newBuilder().setX(c.x / contentSize.width).setY(c.y / contentSize.height).setDx(dx).setDy(dy)).build())
    }

    // Gestures

    private sealed class Gesture {
        data object None : Gesture()
        class One(val g: OneState) : Gesture()
        class Two(val g: TwoState) : Gesture()
        class Pan(val prev: Pt) : Gesture()

        /** A two-finger gesture ended with a finger still down: nothing more until all are up. */
        data object Done : Gesture()
    }

    private class OneState {
        var start = Pt(0.0, 0.0)
        var last = Pt(0.0, 0.0)
        var began = 0.0
        var lastTime = 0.0
        var moved = false
        var long = false
        var drag = false
    }

    private class TwoState {
        enum class Kind { UNDECIDED, PINCH, SCROLL }
        var kind = Kind.UNDECIDED
        var center0 = Pt(0.0, 0.0)
        var distance0 = 0.0
        var center = Pt(0.0, 0.0)
        var distance = 0.0
        var began = 0.0
    }

    private val main = Handler(Looper.getMainLooper())
    private var longTimer: Runnable? = null

    /** The fingers down, in the order they came, by pointer id; and where each is. */
    private val touches = ArrayList<Int>()
    private val at = HashMap<Int, Pt>()
    private var gesture: Gesture = Gesture.None
    private var lastTap = 0.0 to Pt(0.0, 0.0)
    private val slop get() = 10.0 * density
    private val longPress = 420L

    private fun centerAndDistance(): Pair<Pt, Double> {
        val a = at[touches[0]]!!
        val b = at[touches[1]]!!
        return Pt((a.x + b.x) / 2, (a.y + b.y) / 2) to hypot(a.x - b.x, a.y - b.y)
    }

    private fun averageCenter(): Pt {
        var x = 0.0
        var y = 0.0
        for (t in touches) {
            val p = at[t] ?: continue
            x += p.x
            y += p.y
        }
        val n = max(1, touches.size).toDouble()
        return Pt(x / n, y / n)
    }

    private fun cancelOne(g: OneState) {
        longTimer?.let(main::removeCallbacks)
        showRing(null)
        if (g.drag) button(dragTarget(g.last), down = false)
    }

    private fun showRing(p: Pt?) {
        marks.ring = p
        marks.invalidate()
    }

    // A mouse (docs/android-plan.md §9): its buttons are the machine's, where it points; it moves the machine's
    // pointer as it hovers and its wheel scrolls. Taken here, its right button is not the system's Back either.

    private var mouseRight = false
    private var mouseDown = 0.0 to Pt(0.0, 0.0)
    private var mouseClicks = 1

    private fun mousePoint(e: MotionEvent): Pt? {
        val p = viewport.picturePoint(Pt(e.x.toDouble(), e.y.toDouble())) ?: return null
        if (mode == ScreenMode.TRACKPAD) {
            loc = p
            place()
        }
        return p
    }

    private fun mouse(e: MotionEvent): Boolean {
        val now = e.eventTime / 1000.0
        when (e.actionMasked) {
            MotionEvent.ACTION_DOWN -> {
                val p = mousePoint(e) ?: return true
                mouseRight = e.buttonState and MotionEvent.BUTTON_SECONDARY != 0
                val (time, at) = mouseDown
                mouseClicks = if (now - time < 0.32 && hypot(p.x - at.x, p.y - at.y) < 6) mouseClicks + 1 else 1
                mouseDown = now to p
                button(p, mouseRight, down = true, clicks = mouseClicks)
            }
            MotionEvent.ACTION_MOVE -> move(mousePoint(e) ?: viewport.clampedPicturePoint(Pt(e.x.toDouble(), e.y.toDouble())))
            MotionEvent.ACTION_UP, MotionEvent.ACTION_CANCEL ->
                button(mousePoint(e) ?: viewport.clampedPicturePoint(Pt(e.x.toDouble(), e.y.toDouble())), mouseRight, down = false, clicks = mouseClicks)
        }
        return true
    }

    override fun onGenericMotionEvent(e: MotionEvent): Boolean {
        if (!e.isFromSource(android.view.InputDevice.SOURCE_CLASS_POINTER)) return super.onGenericMotionEvent(e)
        when (e.actionMasked) {
            MotionEvent.ACTION_HOVER_MOVE -> mousePoint(e)?.let(::move)
            MotionEvent.ACTION_SCROLL -> mousePoint(e)?.let { p ->
                // A notch of the wheel scrolls as far as a finger moving 48 dp.
                val step = 48 * density / max(viewport.scale, 0.0001)
                wheel(p, e.getAxisValue(MotionEvent.AXIS_HSCROLL) * step, -e.getAxisValue(MotionEvent.AXIS_VSCROLL) * step)
            }
            MotionEvent.ACTION_BUTTON_PRESS, MotionEvent.ACTION_BUTTON_RELEASE -> {}
            else -> return super.onGenericMotionEvent(e)
        }
        return true
    }

    @SuppressLint("ClickableViewAccessibility")
    override fun onTouchEvent(e: MotionEvent): Boolean {
        if (e.getToolType(0) == MotionEvent.TOOL_TYPE_MOUSE) return mouse(e)
        val now = e.eventTime / 1000.0
        for (i in 0 until e.pointerCount) at[e.getPointerId(i)] = Pt(e.getX(i).toDouble(), e.getY(i).toDouble())
        when (e.actionMasked) {
            MotionEvent.ACTION_DOWN, MotionEvent.ACTION_POINTER_DOWN -> {
                val id = e.getPointerId(e.actionIndex)
                if (e.actionMasked == MotionEvent.ACTION_DOWN) {
                    (gesture as? Gesture.One)?.let { cancelOne(it.g) }
                    touches.clear()
                    gesture = Gesture.None
                }
                if (id !in touches) touches.add(id)
                began(now)
            }
            MotionEvent.ACTION_MOVE -> moved(now)
            MotionEvent.ACTION_POINTER_UP -> lift(listOf(e.getPointerId(e.actionIndex)), cancelled = false, now = now)
            MotionEvent.ACTION_UP -> lift(touches.toList(), cancelled = false, now = now)
            MotionEvent.ACTION_CANCEL -> lift(touches.toList(), cancelled = true, now = now)
        }
        return true
    }

    private fun began(now: Double) {
        when {
            touches.size == 1 -> {
                val g = OneState()
                g.start = at[touches[0]]!!
                g.last = g.start
                g.began = now
                g.lastTime = now
                if (actionTarget(g.start) != null) {
                    val work = Runnable {
                        val cur = (gesture as? Gesture.One)?.g
                        if (cur !== g || g.moved || actionTarget(g.start) == null) return@Runnable
                        g.long = true
                        performHapticFeedback(HapticFeedbackConstants.LONG_PRESS)
                        showRing(if (mode == ScreenMode.TRACKPAD) viewport.onScreen(loc) else g.start)
                    }
                    longTimer = work
                    main.postDelayed(work, longPress)
                }
                gesture = Gesture.One(g)
            }
            touches.size == 2 -> {
                (gesture as? Gesture.One)?.let { cancelOne(it.g) }
                val g = TwoState()
                val (c, d) = centerAndDistance()
                g.center0 = c
                g.distance0 = d
                g.center = c
                g.distance = d
                g.began = now
                gesture = Gesture.Two(g)
            }
            touches.size >= 3 -> {
                (gesture as? Gesture.One)?.let { cancelOne(it.g) }
                gesture = Gesture.Pan(averageCenter())
            }
        }
    }

    private fun moved(now: Double) {
        when (val cur = gesture) {
            is Gesture.One -> {
                val g = cur.g
                val p = at[touches.firstOrNull() ?: return] ?: return
                if (!g.moved) {
                    if (hypot(p.x - g.start.x, p.y - g.start.y) < slop) return
                    g.moved = true
                    if (!g.long) longTimer?.let(main::removeCallbacks)
                    // Panned away so the pointer is off screen: bring it into the visible area instead of snapping back.
                    if (mode == ScreenMode.TRACKPAD && !panning && !safeRect().contains(viewport.onScreen(loc))) loc = viewport.visiblePointerTarget()
                }
                val dx = p.x - g.last.x
                val dy = p.y - g.last.y
                val dt = max(0.001, now - g.lastTime)
                g.last = p
                g.lastTime = now
                if (g.long && !g.drag) {
                    actionTarget(g.start)?.let {
                        g.drag = true
                        button(it, down = true)
                    }
                }
                if (mode == ScreenMode.DIRECT || (panning && !g.drag)) {
                    if (g.drag) {
                        move(viewport.clampedPicturePoint(p))
                        showRing(p)
                    } else {
                        viewport.pan(dx, dy)
                        syncTransformed()
                        place()
                    }
                } else {
                    // Faster fingers move the pointer further (the speed in points a millisecond, as on iOS).
                    val gain = 1 + min(2.0, hypot(dx, dy) / density / (dt * 1000) * 1.4)
                    val scale = max(viewport.scale, 0.0001)
                    loc = Pt(
                        min(contentSize.width - 1, max(0.0, loc.x + dx * gain / scale)),
                        min(contentSize.height - 1, max(0.0, loc.y + dy * gain / scale)),
                    )
                    viewport.follow(loc, 36.0 * density)
                    syncTransformed()
                    place()
                    move(loc)
                    if (g.drag) showRing(viewport.onScreen(loc))
                }
            }
            is Gesture.Two -> {
                if (touches.size != 2) return
                val g = cur.g
                val (c, d) = centerAndDistance()
                if (g.kind == TwoState.Kind.UNDECIDED) {
                    if (abs(d - g.distance0) > 16 * density) {
                        g.kind = TwoState.Kind.PINCH
                    } else if (hypot(c.x - g.center0.x, c.y - g.center0.y) > 10 * density) {
                        g.kind = TwoState.Kind.SCROLL
                    }
                }
                when (g.kind) {
                    TwoState.Kind.PINCH -> {
                        viewport.pinch(g.center, c, d / max(1.0, g.distance))
                        syncTransformed()
                        place()
                    }
                    TwoState.Kind.SCROLL -> actionTarget(g.center0)?.let { target ->
                        // The content follows the fingers.
                        val scale = max(viewport.scale, 0.0001)
                        wheel(target, -(c.x - g.center.x) / scale, -(c.y - g.center.y) / scale)
                    }
                    TwoState.Kind.UNDECIDED -> {}
                }
                g.center = c
                g.distance = d
            }
            is Gesture.Pan -> {
                val c = averageCenter()
                viewport.pan(c.x - cur.prev.x, c.y - cur.prev.y)
                syncTransformed()
                place()
                gesture = Gesture.Pan(c)
            }
            else -> {}
        }
    }

    private fun lift(ended: List<Int>, cancelled: Boolean, now: Double) {
        touches.removeAll(ended.toSet())
        when (val cur = gesture) {
            is Gesture.One -> {
                val g = cur.g
                longTimer?.let(main::removeCallbacks)
                showRing(null)
                if (g.drag) {
                    button(dragTarget(g.last), down = false)
                } else if (g.long && !g.moved) {
                    if (!cancelled) actionTarget(g.start)?.let { click(it, right = true) }
                } else if (!g.moved && !cancelled) {
                    actionTarget(g.start)?.let { target ->
                        val double = now - lastTap.first < 0.32 && hypot(g.start.x - lastTap.second.x, g.start.y - lastTap.second.y) < 28 * density
                        lastTap = if (double) 0.0 to Pt(0.0, 0.0) else now to g.start
                        marks.ripple(if (mode == ScreenMode.TRACKPAD) viewport.onScreen(loc) else g.start)
                        click(target, clicks = if (double) 2 else 1)
                    }
                }
                gesture = Gesture.None
            }
            is Gesture.Two -> {
                val g = cur.g
                if (g.kind == TwoState.Kind.UNDECIDED && now - g.began < 0.35 && !cancelled) {
                    actionTarget(g.center0)?.let { target ->
                        marks.ripple(if (mode == ScreenMode.TRACKPAD) viewport.onScreen(loc) else g.center0)
                        click(target, right = true)
                    }
                    gesture = Gesture.Done
                } else if (g.kind == TwoState.Kind.PINCH && (mode == ScreenMode.DIRECT || panning) && touches.size == 1 && !cancelled) {
                    // Lifting one finger after a pinch keeps one-finger panning continuous.
                    val next = OneState()
                    val p = at[touches[0]]!!
                    next.start = p
                    next.last = p
                    next.began = now
                    next.lastTime = now
                    next.moved = true
                    gesture = Gesture.One(next)
                } else {
                    gesture = Gesture.Done
                }
            }
            is Gesture.Pan -> gesture = if (touches.size >= 3) Gesture.Pan(averageCenter()) else Gesture.Done
            else -> {}
        }
        if (touches.isEmpty()) gesture = Gesture.None
        for (id in ended) at.remove(id)
    }

    /** A still picture for the demo (no machine, no core), as iOS's synthetic session draws. */
    private fun drawSynthetic(holder: SurfaceHolder) {
        val w = 960
        val h = 600
        val bmp = Bitmap.createBitmap(w, h, Bitmap.Config.ARGB_8888)
        val c = Canvas(bmp)
        val paint = Paint()
        fun fill(r: Float, g: Float, b: Float, l: Float, t: Float, rr: Float, bb: Float) {
            paint.color = Color.rgb((r * 255).toInt(), (g * 255).toInt(), (b * 255).toInt())
            c.drawRect(l, t, rr, bb, paint)
        }
        fill(0.12f, 0.16f, 0.24f, 0f, 0f, w.toFloat(), h.toFloat())
        val barH = h * 0.08f
        fill(0.14f, 0.56f, 0.62f, 0f, h - barH, w.toFloat(), h.toFloat())
        fill(0.96f, 0.78f, 0.22f, w * 0.45f, h - barH + 4, w * 0.55f, h - 4f)
        fill(0.22f, 0.26f, 0.36f, 0f, 0f, w.toFloat(), h * 0.05f)
        val canvas = holder.lockCanvas() ?: return
        canvas.drawBitmap(bmp, null, android.graphics.Rect(0, 0, canvas.width, canvas.height), Paint(Paint.FILTER_BITMAP_FLAG))
        holder.unlockCanvasAndPost(canvas)
    }

    /** What is drawn over the picture: the trackpad's pointer, the long press's ring, a tap's ripple. */
    private class Marks(context: Context) : View(context) {
        var pointer: Pt? = null
        var ring: Pt? = null
        private val ripples = ArrayList<Ripple>()
        private val d = resources.displayMetrics.density
        private val arrow = Path().apply {
            val pts = listOf(0f to 0f, 0f to 16f, 4.2f to 12.2f, 7f to 18.6f, 9.6f to 17.5f, 6.8f to 11.2f, 12.5f to 11.2f)
            pts.forEachIndexed { i, (x, y) -> if (i == 0) moveTo(x * d, y * d) else lineTo(x * d, y * d) }
            close()
        }
        private val fill = Paint(Paint.ANTI_ALIAS_FLAG).apply { color = Color.BLACK; setShadowLayer(1.5f * d, 0f, 1f * d, Color.argb(102, 0, 0, 0)) }
        private val edge = Paint(Paint.ANTI_ALIAS_FLAG).apply { color = Color.WHITE; style = Paint.Style.STROKE; strokeWidth = 1.2f * d; strokeJoin = Paint.Join.ROUND }
        private val blue = Color.rgb(0, 122, 255)
        private val ringFill = Paint(Paint.ANTI_ALIAS_FLAG).apply { color = Color.argb(56, 0, 122, 255) }
        private val ringEdge = Paint(Paint.ANTI_ALIAS_FLAG).apply { color = Color.argb(230, Color.red(blue), Color.green(blue), Color.blue(blue)); style = Paint.Style.STROKE; strokeWidth = 2 * d }
        private val rippleEdge = Paint(Paint.ANTI_ALIAS_FLAG).apply { style = Paint.Style.STROKE; strokeWidth = 2 * d }

        init {
            setWillNotDraw(false)
        }

        private class Ripple(val p: Pt, var t: Float = 0f)

        fun ripple(p: Pt) {
            val r = Ripple(p)
            ripples.add(r)
            ValueAnimator.ofFloat(0f, 1f).apply {
                duration = 360
                interpolator = DecelerateInterpolator()
                addUpdateListener { a ->
                    r.t = a.animatedValue as Float
                    invalidate()
                }
                addListener(object : android.animation.AnimatorListenerAdapter() {
                    override fun onAnimationEnd(animation: android.animation.Animator) {
                        ripples.remove(r)
                        invalidate()
                    }
                })
                start()
            }
        }

        override fun onDraw(canvas: Canvas) {
            ring?.let {
                canvas.drawCircle(it.x.toFloat(), it.y.toFloat(), 32 * d, ringFill)
                canvas.drawCircle(it.x.toFloat(), it.y.toFloat(), 32 * d, ringEdge)
            }
            for (r in ripples) {
                rippleEdge.color = Color.argb(((1 - r.t) * 230).toInt(), 255, 255, 255)
                canvas.drawCircle(r.p.x.toFloat(), r.p.y.toFloat(), 22 * d * (0.3f + 0.7f * r.t), rippleEdge)
            }
            pointer?.let {
                canvas.save()
                canvas.translate(it.x.toFloat(), it.y.toFloat())
                canvas.drawPath(arrow, fill)
                canvas.drawPath(arrow, edge)
                canvas.restore()
            }
        }
    }
}
