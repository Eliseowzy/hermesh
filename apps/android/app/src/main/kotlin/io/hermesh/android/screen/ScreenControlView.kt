package io.hermesh.android.screen

import android.app.Activity
import androidx.activity.compose.BackHandler
import androidx.compose.animation.AnimatedVisibility
import androidx.compose.animation.core.Spring
import androidx.compose.animation.core.animateOffsetAsState
import androidx.compose.animation.core.spring
import androidx.compose.animation.fadeIn
import androidx.compose.animation.fadeOut
import androidx.compose.foundation.background
import androidx.compose.foundation.gestures.detectDragGestures
import androidx.compose.foundation.horizontalScroll
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.BoxWithConstraints
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ExperimentalLayoutApi
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.WindowInsets
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.imePadding
import androidx.compose.foundation.layout.isImeVisible
import androidx.compose.foundation.layout.offset
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.sizeIn
import androidx.compose.foundation.layout.widthIn
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.runtime.Composable
import androidx.compose.runtime.DisposableEffect
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.runtime.snapshotFlow
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.input.pointer.pointerInput
import androidx.compose.ui.input.pointer.util.VelocityTracker
import androidx.compose.ui.layout.onSizeChanged
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.platform.LocalView
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.unit.IntOffset
import androidx.compose.ui.unit.IntSize
import androidx.compose.ui.unit.dp
import androidx.compose.ui.viewinterop.AndroidView
import androidx.core.view.WindowCompat
import androidx.core.view.WindowInsetsCompat
import androidx.core.view.WindowInsetsControllerCompat
import androidx.lifecycle.Lifecycle
import androidx.lifecycle.compose.LifecycleEventEffect
import hermesh.screen.v1.Screen
import io.hermesh.android.AppPrefs
import io.hermesh.android.Core
import io.hermesh.android.LocalModel
import io.hermesh.android.onboarding.deviceName
import io.hermesh.android.ui.ActivityIndicator
import io.hermesh.android.ui.ButtonLook
import io.hermesh.android.ui.Capsule
import io.hermesh.android.ui.MenuItem
import io.hermesh.android.ui.PullDownMenu
import io.hermesh.android.ui.Rounded
import io.hermesh.android.ui.SmallButton
import io.hermesh.android.ui.Sym
import io.hermesh.android.ui.T
import io.hermesh.android.ui.Themed
import io.hermesh.android.ui.Type
import io.hermesh.android.ui.glass
import io.hermesh.android.ui.id
import io.hermesh.android.ui.monospacedDigits
import io.hermesh.android.ui.semibold
import io.hermesh.android.ui.tap
import io.hermesh.kit.L
import kotlinx.coroutines.flow.drop
import kotlin.math.roundToInt

/**
 * Computer Control's page: the machine's screen, full screen, and one small bar with the connection's quality, the
 * mode, the keyboard and Close, which folds into a round button and moves to any edge (docs/computer-control.md
 * §6.3). As iOS's ScreenControlView; the system's back closes it, as Close does.
 */
@OptIn(ExperimentalLayoutApi::class)
@Composable
fun ScreenControlView(session: ScreenSession, close: () -> Unit) {
    val model = LocalModel.current
    val context = LocalContext.current
    var away by remember { mutableStateOf(false) }
    var folded by remember { mutableStateOf(AppPrefs.bool("screen-bar-folded")) }
    var hintDismissed by remember { mutableStateOf(false) }
    val imeUp = WindowInsets.isImeVisible

    fun closeIt() {
        session.stop()
        close()
    }

    // Full screen: the system's bars stay out of the way until swiped in. The screen stays on while the owner watches.
    val view = LocalView.current
    DisposableEffect(Unit) {
        view.keepScreenOn = true
        val window = (context as? Activity)?.window
        val controller = window?.let { WindowCompat.getInsetsController(it, view) }
        controller?.systemBarsBehavior = WindowInsetsControllerCompat.BEHAVIOR_SHOW_TRANSIENT_BARS_BY_SWIPE
        controller?.hide(WindowInsetsCompat.Type.systemBars())
        if (!session.synthetic) model.api?.live?.let { session.start(it, deviceName(context)) }
        onDispose {
            view.keepScreenOn = false
            controller?.show(WindowInsetsCompat.Type.systemBars())
            session.close()
        }
    }
    // In the background the core stops serving, and nobody is looking: the session ends there, and opens again when
    // the app is back in front.
    LifecycleEventEffect(Lifecycle.Event.ON_STOP) {
        if (!session.synthetic && session.ended == null) {
            away = true
            session.stop()
        }
    }
    LifecycleEventEffect(Lifecycle.Event.ON_START) {
        if (away) {
            away = false
            // Once Core.resume has run, so the loopback listener is open again.
            Core.whenReady { view.post { if (!away) session.reconnect() } }
        }
    }
    // The keyboard went away by itself (its own key, the system's back): the bar's key is off too.
    LaunchedEffect(Unit) {
        snapshotFlow { imeUp }.drop(1).collect { up -> if (!up && session.keyboard) session.keyboard = false }
    }
    BackHandler { closeIt() }

    Themed(dark = true) {
        // Everything above the keyboard and its row, as iOS keeps the page out of the keyboard's way.
        Column(Modifier.fillMaxSize().background(Color.Black).imePadding()) {
            Box(Modifier.weight(1f).fillMaxWidth()) {
                AndroidView(
                    factory = { ctx -> ScreenSurfaceView(ctx, session.picture, session.synthetic).also(session::bind) },
                    modifier = Modifier.fillMaxSize().id("screen-surface"),
                )
                Notice(session, Modifier.align(Alignment.Center))
                Column(
                    Modifier.align(Alignment.TopCenter).padding(top = 8.dp, start = 16.dp, end = 16.dp),
                    horizontalAlignment = Alignment.CenterHorizontally,
                    verticalArrangement = Arrangement.spacedBy(8.dp),
                ) {
                    if (session.live && session.ended == null && session.link.phase == "reconnecting") {
                        Row(
                            Modifier.background(Color.Black.copy(alpha = 0.7f), Capsule).padding(horizontal = 14.dp, vertical = 8.dp).id("screen-reconnecting"),
                            verticalAlignment = Alignment.CenterVertically,
                            horizontalArrangement = Arrangement.spacedBy(8.dp),
                        ) {
                            ActivityIndicator(size = 12.dp, color = Color.White)
                            T(L("Reconnecting…"), style = Type.footnote, color = Color.White)
                        }
                    }
                    val flashed = session.flashed
                    if (session.live && session.ended == null && !session.canControl) {
                        Pill(
                            if (session.linux) L("You can watch, not control: %@ shares its screen without its keyboard and mouse.", session.machineName)
                            else L("You can watch, not control: on %@, turn on Accessibility for hermeshd.", session.machineName),
                            "screen-watch-only",
                        )
                    }
                    AnimatedVisibility(flashed != null && session.canControl, enter = fadeIn(), exit = fadeOut()) {
                        remember(flashed) { flashed }?.let { (text, id) -> Pill(text, id, Color.White.copy(alpha = 0.9f)) }
                    }
                    if (relayedNearby(session) && !hintDismissed) RelayHint(session) { hintDismissed = true }
                }
                ScreenBarHost(folded, wideKey = "screen-bar") { vertical ->
                    if (folded) Ball(session) { folded = false; AppPrefs.setBool("screen-bar-folded", false) }
                    else Bar(session, vertical, fold = { folded = true; AppPrefs.setBool("screen-bar-folded", true) }, close = ::closeIt)
                }
            }
            if (session.keyboard && imeUp) ScreenKeyBar(session)
        }
    }
}

@Composable
private fun Pill(text: String, id: String, color: Color = Color.White) {
    T(
        text,
        Modifier.background(Color.Black.copy(alpha = 0.7f), Capsule).padding(horizontal = 14.dp, vertical = 8.dp).id(id),
        style = Type.footnote,
        color = color,
        align = TextAlign.Center,
    )
}

/** What stands in the picture's place: why there is none, or that it is coming. */
@Composable
private fun Notice(session: ScreenSession, modifier: Modifier) {
    val name = session.machineName
    val e = session.machineError
    val ended = session.ended
    val (title, detail) = when {
        // GNOME ends a session when it locks, and starts none (docs/computer-control-linux.md §3.7).
        e == "locked" || ended == "the screen is locked" -> L("%@ is locked", name) to L("GNOME shares no locked screen. Unlock it at the computer, then connect again.")
        ended != null -> L("The session ended") to reason(ended, name)
        e == "screen_recording" -> L("%@ can’t show its screen yet", name) to
            L("On that Mac, open System Settings › Privacy & Security › Screen & System Audio Recording and turn on Hermesh. Then connect again.")
        // The desktop asks at the computer, the first time (docs/computer-control-linux.md §3.2).
        e == "consent" -> L("%@ is asking at its screen", name) to L("Someone at that computer allows it there, once. After that it connects without asking.")
        e == "no_display" -> L("%@ has no desktop running", name) to L("Log in to its desktop, then connect again.")
        e.isNotEmpty() -> L("%@ can’t show its screen", name) to session.machineDetail.ifEmpty { e }
        !session.live -> {
            Column(modifier, horizontalAlignment = Alignment.CenterHorizontally, verticalArrangement = Arrangement.spacedBy(14.dp)) {
                ActivityIndicator(color = Color.White)
                T(L("Connecting to %@…", name), color = Color.White.copy(alpha = 0.8f))
            }
            return
        }
        else -> return
    }
    Column(modifier.widthIn(max = 420.dp).padding(24.dp), horizontalAlignment = Alignment.CenterHorizontally, verticalArrangement = Arrangement.spacedBy(12.dp)) {
        T(title, style = Type.headline, color = Color.White, align = TextAlign.Center)
        if (detail.isNotEmpty()) T(detail, style = Type.subheadline, color = Color.White.copy(alpha = 0.7f), align = TextAlign.Center)
        SmallButton(L("Reconnect"), Modifier.padding(top = 4.dp), look = ButtonLook.PROMINENT) { session.reconnect() }
    }
}

/** Why the session ended, in the owner's words where the core's are known. */
private fun reason(ended: String, name: String) = when (ended) {
    "the machine ended the session" -> L("Another device took over, or the session was stopped on %@.", name)
    "the connection to the machine was lost" -> L("The connection to %@ was lost.", name)
    else -> ended
}

/**
 * The picture goes through the relay though the two look to be on one network. On iOS the phone itself must allow
 * the local network first; Android asks nothing of the app, so what is left is the Mac's own Local Network permission
 * for hermeshd (a Linux machine asks for none).
 */
private fun relayedNearby(s: ScreenSession) =
    !s.linux && s.live && s.ended == null && s.link.phase == "connected" && s.link.path == "relay" && s.link.nearby == true

@Composable
private fun RelayHint(session: ScreenSession, dismiss: () -> Unit) {
    Row(
        Modifier.widthIn(max = 420.dp).background(Color.Black.copy(alpha = 0.7f), Rounded(16.dp)).padding(start = 14.dp, end = 4.dp, top = 10.dp, bottom = 10.dp)
            .id("screen-relay-hint"),
        verticalAlignment = Alignment.Top,
    ) {
        T(
            L("Relayed, though %@ looks to be on this network. To connect directly, allow Local Network for hermeshd on %@.", session.machineName, session.machineName),
            Modifier.weight(1f),
            style = Type.footnote,
            color = Color.White,
        )
        Box(Modifier.size(30.dp).tap(id = "screen-relay-dismiss", label = L("Dismiss"), onClick = dismiss), contentAlignment = Alignment.Center) {
            Sym("xmark", 13.dp, color = Color.White.copy(alpha = 0.7f))
        }
    }
}

/**
 * The connection's quality in a word the owner can act on: a number while direct, and that it goes through the relay
 * when it does. Once the first frame is live, no "Connecting…" while waiting for the round trip's time.
 */
private fun quality(s: ScreenSession): String = when (s.link.phase) {
    "connected" -> {
        val ms = maxOf(1, s.link.rttMs ?: 1)
        if (s.link.path == "relay") L("Relayed · %lld ms", ms) else L("%lld ms", ms)
    }
    "reconnecting" -> L("Reconnecting…")
    else -> if (s.live) "" else L("Connecting…")
}

/** The connection's colour: green while direct and quick, orange through the relay or slow, grey until the picture comes. */
private fun health(s: ScreenSession): Color {
    if (s.link.phase != "connected" || !s.live) return Color(0xFF8E8E93)
    return if (s.link.path == "relay" || (s.link.rttMs ?: 0) > 150) Color(0xFFFF9F0A) else Color(0xFF30D158)
}

private val barGlass = Modifier.glass(Capsule, Color(0xFF2A2A2E).copy(alpha = 0.92f), Color.White.copy(alpha = 0.12f))

@Composable
private fun BarButton(symbol: String, label: String, id: String, on: Boolean = false, onClick: () -> Unit) {
    Box(
        Modifier.size(38.dp).background(if (on) Color.White.copy(alpha = 0.24f) else Color.Transparent, CircleShape).tap(id = id, label = label, onClick = onClick),
        contentAlignment = Alignment.Center,
    ) { Sym(symbol, 19.dp, color = Color.White) }
}

@Composable
private fun Bar(session: ScreenSession, vertical: Boolean, fold: () -> Unit, close: () -> Unit) {
    val q = quality(session)
    val items: @Composable () -> Unit = {
        BarButton("arrow.down.right.and.arrow.up.left", L("Hide Controls"), "screen-fold", onClick = fold)
        // Down a side, or when the bar holds both Pan and Fit, the dot alone keeps the bar compact.
        Row(
            Modifier.padding(horizontal = if (vertical) 0.dp else 6.dp, vertical = if (vertical) 6.dp else 0.dp).id("screen-quality"),
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.spacedBy(6.dp),
        ) {
            Box(Modifier.size(7.dp).background(health(session), CircleShape))
            if (!vertical && q.isNotEmpty() && !(session.mode == ScreenMode.TRACKPAD && session.viewTransformed)) {
                T(q, style = Type.caption.monospacedDigits, color = Color.White.copy(alpha = 0.8f), maxLines = 1)
            }
        }
        val trackpad = session.mode == ScreenMode.TRACKPAD
        BarButton(
            if (trackpad) "cursorarrow.motionlines" else "hand.tap",
            if (trackpad) L("Trackpad Mode") else L("Direct Touch"),
            "screen-mode",
        ) { session.mode = if (trackpad) ScreenMode.DIRECT else ScreenMode.TRACKPAD }
        if (trackpad) {
            BarButton(if (session.panning) "hand.raised.fill" else "hand.raised", L("Pan Screen"), "screen-pan", on = session.panning) { session.panning = !session.panning }
        }
        if (session.viewTransformed) BarButton("viewfinder", L("Fit Screen"), "screen-fit") { session.resetView() }
        BarButton(if (session.keyboard) "keyboard.fill" else "keyboard", L("Keyboard"), "screen-keyboard") { session.keyboard = !session.keyboard }
        BarButton("xmark", L("Close"), "screen-close", onClick = close)
    }
    if (vertical) {
        Column(barGlass.padding(3.dp), verticalArrangement = Arrangement.spacedBy(2.dp), horizontalAlignment = Alignment.CenterHorizontally) { items() }
    } else {
        Row(barGlass.padding(3.dp), horizontalArrangement = Arrangement.spacedBy(2.dp), verticalAlignment = Alignment.CenterVertically) { items() }
    }
}

@Composable
private fun Ball(session: ScreenSession, unfold: () -> Unit) {
    val q = quality(session)
    Box(
        Modifier.size(44.dp).glass(CircleShape, Color(0xFF2A2A2E).copy(alpha = 0.92f), Color.White.copy(alpha = 0.12f))
            .tap(id = "screen-unfold", label = L("Show Controls") + ", " + q.ifEmpty { L("Connected") }, onClick = unfold),
        contentAlignment = Alignment.Center,
    ) { Box(Modifier.size(10.dp).background(health(session), CircleShape)) }
}

/** Where the bar sits: against one edge of the page, a fraction of the way along it (0 at the top or start). */
private data class BarPlace(val edge: Edge, val along: Float) {
    enum class Edge { TOP, BOTTOM, LEADING, TRAILING }

    val vertical get() = edge == Edge.LEADING || edge == Edge.TRAILING

    fun center(size: IntSize, page: IntSize, margin: Float): Offset {
        fun spot(length: Float, room: Float): Float {
            val lo = margin + length / 2
            val hi = room - margin - length / 2
            return if (hi < lo) room / 2 else lo + (hi - lo) * along
        }
        val w = size.width.toFloat()
        val h = size.height.toFloat()
        return when (edge) {
            Edge.TOP -> Offset(spot(w, page.width.toFloat()), margin + h / 2)
            Edge.BOTTOM -> Offset(spot(w, page.width.toFloat()), page.height - margin - h / 2)
            Edge.LEADING -> Offset(margin + w / 2, spot(h, page.height.toFloat()))
            Edge.TRAILING -> Offset(page.width - margin - w / 2, spot(h, page.height.toFloat()))
        }
    }

    fun save(wide: Boolean) = AppPrefs.set(key(wide), "${edge.name}:$along")

    companion object {
        /** Bottom right, where the bar first was. */
        fun standard(wide: Boolean) = if (wide) BarPlace(Edge.TRAILING, 1f) else BarPlace(Edge.BOTTOM, 1f)

        fun load(wide: Boolean): BarPlace {
            val parts = AppPrefs.string(key(wide))?.split(":") ?: return standard(wide)
            val edge = Edge.entries.firstOrNull { it.name == parts.getOrNull(0) } ?: return standard(wide)
            val along = parts.getOrNull(1)?.toFloatOrNull() ?: return standard(wide)
            return BarPlace(edge, along.coerceIn(0f, 1f))
        }

        private fun key(wide: Boolean) = if (wide) "screen-bar-wide" else "screen-bar-upright"

        /** The place nearest a point the bar was let go at. */
        fun nearest(p: Offset, page: IntSize): BarPlace {
            val gaps = listOf(Edge.TOP to p.y, Edge.BOTTOM to page.height - p.y, Edge.LEADING to p.x, Edge.TRAILING to page.width - p.x)
            val edge = gaps.minBy { it.second }.first
            val along = if (edge == Edge.TOP || edge == Edge.BOTTOM) p.x / maxOf(1, page.width) else p.y / maxOf(1, page.height)
            return BarPlace(edge, along.coerceIn(0f, 1f))
        }
    }
}

/**
 * The bar's controls, laid along it, or the round button it folds into. The owner drags it; it keeps to the edge
 * nearest where it is let go, so it never stops in the middle of the picture. Upright and on its side each keep their
 * own place. As iOS's ScreenBarHost.
 */
@Composable
private fun ScreenBarHost(folded: Boolean, @Suppress("SameParameterValue") wideKey: String, content: @Composable (vertical: Boolean) -> Unit) {
    BoxWithConstraints(Modifier.fillMaxSize()) {
        val d = LocalDensity.current
        val page = with(d) { IntSize(maxWidth.roundToPx(), maxHeight.roundToPx()) }
        val wide = page.width > page.height
        var place by remember(wide, wideKey) { mutableStateOf(BarPlace.load(wide)) }
        var size by remember { mutableStateOf(IntSize(0, 0)) }
        var dragged by remember { mutableStateOf<Offset?>(null) }
        val margin = with(d) { 8.dp.toPx() }
        val target = place.center(size, page, margin)
        val settled by animateOffsetAsState(target, spring(dampingRatio = 0.8f, stiffness = Spring.StiffnessMediumLow), label = "bar")
        val at = dragged ?: settled
        Box(
            Modifier
                .offset { IntOffset((at.x - size.width / 2f).roundToInt(), (at.y - size.height / 2f).roundToInt()) }
                .onSizeChanged { size = it }
                .pointerInput(page, place, folded) {
                    val tracker = VelocityTracker()
                    var start = Offset.Zero
                    var moved = Offset.Zero
                    detectDragGestures(
                        onDragStart = {
                            tracker.resetTracking()
                            start = place.center(size, page, margin)
                            moved = Offset.Zero
                        },
                        onDrag = { change, amount ->
                            change.consume()
                            moved += amount
                            tracker.addPosition(change.uptimeMillis, change.position)
                            dragged = start + moved
                        },
                        onDragEnd = {
                            // A flick carries it on the way it was going.
                            val v = tracker.calculateVelocity()
                            val end = Offset(
                                (start.x + moved.x + v.x * 0.2f).coerceIn(0f, page.width.toFloat()),
                                (start.y + moved.y + v.y * 0.2f).coerceIn(0f, page.height.toFloat()),
                            )
                            val next = BarPlace.nearest(end, page)
                            next.save(wide)
                            place = next
                            dragged = null
                        },
                        onDragCancel = { dragged = null },
                    )
                }
                .sizeIn(minWidth = 1.dp),
        ) { content(place.vertical) }
    }
}

/**
 * The row above the keyboard (iOS's ScreenKeyBar): Paste (on Linux with how to paste), esc, tab, the modifiers, the
 * arrows, and a key that puts the keyboard away. Modifiers hold until the next key.
 */
@Composable
private fun ScreenKeyBar(session: ScreenSession) {
    Row(
        Modifier.fillMaxWidth().height(48.dp).background(Color(0xFF1C1C1E)).horizontalScroll(rememberScrollState()).padding(horizontal = 8.dp),
        verticalAlignment = Alignment.CenterVertically,
        horizontalArrangement = Arrangement.spacedBy(6.dp),
    ) {
        Key(L("Paste"), "screen-key-paste", symbol = "doc.on.clipboard") { session.surface?.keys?.pasteClipboard() }
        if (session.linux) {
            PullDownMenu({
                listOf(MenuItem.Heading(L("Paste As"))) + listOf(false, true).map { t ->
                    MenuItem.Action(if (t) L("Terminal (Ctrl+Shift+V)") else L("App (Ctrl+V)"), checked = t == session.terminalPaste) { session.terminalPaste = t }
                }
            }) { open ->
                Key(if (session.terminalPaste) "Ctrl+⇧+V" else "Ctrl+V", "screen-paste-style", symbol = "chevron.down", trailing = true, onClick = open)
            }
        }
        Key("esc", "screen-key-esc") { session.surface?.keys?.press(Screen.NamedKey.NAMED_KEY_ESCAPE) }
        Key("tab", "screen-key-tab") { session.surface?.keys?.press(Screen.NamedKey.NAMED_KEY_TAB) }
        // On Linux the modifiers are named as its desktop names them, and in its order: sent as control, option, command.
        if (session.linux) {
            Key("Ctrl", "screen-key-control", on = session.control) { session.control = !session.control }
            Key("Alt", "screen-key-option", on = session.option) { session.option = !session.option }
            Key("Super", "screen-key-command", on = session.command) { session.command = !session.command }
        } else {
            Key("⌘", "screen-key-command", on = session.command) { session.command = !session.command }
            Key("⌥", "screen-key-option", on = session.option) { session.option = !session.option }
            Key("⌃", "screen-key-control", on = session.control) { session.control = !session.control }
        }
        Key("⇧", "screen-key-shift", on = session.shift) { session.shift = !session.shift }
        for ((title, id, k) in listOf(
            Triple("←", "screen-key-left", Screen.NamedKey.NAMED_KEY_LEFT),
            Triple("↓", "screen-key-down", Screen.NamedKey.NAMED_KEY_DOWN),
            Triple("↑", "screen-key-up", Screen.NamedKey.NAMED_KEY_UP),
            Triple("→", "screen-key-right", Screen.NamedKey.NAMED_KEY_RIGHT),
        )) {
            Key(title, id) { session.surface?.keys?.press(k) }
        }
        Box(Modifier.size(40.dp).tap(id = "screen-key-hide", label = L("Hide Keyboard")) { session.keyboard = false }, contentAlignment = Alignment.Center) {
            Sym("keyboard.chevron.compact.down", 20.dp, color = Color(0xFF0A84FF))
        }
    }
}

@Composable
private fun Key(title: String, id: String, on: Boolean = false, symbol: String? = null, trailing: Boolean = false, onClick: () -> Unit) {
    Row(
        Modifier.sizeIn(minWidth = 40.dp).height(34.dp)
            .background(if (on) Color.White.copy(alpha = 0.85f) else Color(0xFF3A3A3C), Rounded(8.dp))
            .tap(id = id, onClick = onClick)
            .padding(horizontal = 11.dp),
        verticalAlignment = Alignment.CenterVertically,
        horizontalArrangement = Arrangement.spacedBy(4.dp, Alignment.CenterHorizontally),
    ) {
        val color = if (on) Color.Black else Color.White
        if (symbol != null && !trailing) Sym(symbol, 15.dp, color = color)
        T(title, style = Type.subheadline.semibold, color = color, maxLines = 1)
        if (symbol != null && trailing) Sym(symbol, 13.dp, color = color)
    }
}
