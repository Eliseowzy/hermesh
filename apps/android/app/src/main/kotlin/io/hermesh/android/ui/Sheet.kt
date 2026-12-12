package io.hermesh.android.ui

import androidx.activity.compose.PredictiveBackHandler
import androidx.compose.animation.core.Animatable
import androidx.compose.animation.core.tween
import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.gestures.Orientation
import androidx.compose.foundation.gestures.draggable
import androidx.compose.foundation.gestures.rememberDraggableState
import androidx.compose.foundation.interaction.MutableInteractionSource
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.BoxScope
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ColumnScope
import androidx.compose.foundation.layout.ExperimentalLayoutApi
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.WindowInsets
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.isImeVisible
import androidx.compose.foundation.layout.navigationBars
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.statusBars
import androidx.compose.foundation.layout.windowInsetsPadding
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.runtime.Composable
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.DisposableEffect
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.MutableState
import androidx.compose.runtime.SideEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.rememberUpdatedState
import androidx.compose.runtime.setValue
import androidx.compose.runtime.staticCompositionLocalOf
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.graphicsLayer
import androidx.compose.ui.input.nestedscroll.NestedScrollConnection
import androidx.compose.ui.input.nestedscroll.NestedScrollSource
import androidx.compose.ui.input.nestedscroll.nestedScroll
import androidx.compose.ui.layout.onSizeChanged
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.semantics.heading
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.semantics.testTagsAsResourceId
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.Velocity
import androidx.compose.ui.unit.dp
import io.hermesh.kit.L
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.launch

// Sheets (docs/android-plan.md §9.2): drawn by the app, as iOS's own, over the page and its bars. A sheet rises from the
// bottom over a dimmed page; it goes with a drag down, a tap on the page, or the system's back, which it follows as
// the finger moves (predictive back).

/** How tall a sheet is. */
enum class SheetHeight {
    /** Up to under the status bar (iOS's large detent). */
    LARGE,
    /** Just as tall as what it shows, floating as a card (fittedSheet, presentationDetents([.height])). */
    FITTED,
    /**
     * Half the screen at first, pulled up to large (presentationDetents([.medium, .large])): a drag on the sheet, or
     * scrolling what it shows, moves it between the two; down from half, it goes.
     */
    MEDIUM,
}

/**
 * A sheet, while shown is true, over the rest of the box it is in (the page, full size). dismiss is asked for when
 * the owner drags it away, taps beside it or goes back; it goes once shown turns false. background: its ground
 * (the palette's grouped background unless given).
 */
@OptIn(ExperimentalLayoutApi::class)
@Composable
fun BoxScope.Sheet(
    shown: Boolean,
    dismiss: () -> Unit,
    height: SheetHeight = SheetHeight.LARGE,
    background: Color? = null,
    id: String? = null,
    medium: Float = 0.5f,
    content: @Composable ColumnScope.() -> Unit,
) {
    // Kept on screen until it has gone down.
    var present by remember { mutableStateOf(shown) }
    val offset = remember { Animatable(1f) } // 0 up, 1 down (by its own height)
    var panel by remember { mutableStateOf(1) }
    val scope = rememberCoroutineScope()
    val onDismiss by rememberUpdatedState(dismiss)
    LaunchedEffect(shown) {
        if (shown) {
            val probe = MotionProbe("sheet", 1f, 0f)
            present = true
            afterFirstDraw()
            offset.animateTo(0f, tween(380, easing = Ink.ease)) { probe.frame(value) }
            probe.done()
        } else if (present) {
            offset.animateTo(1f, tween(260))
            present = false
        }
    }
    if (!present) return
    val ground = background ?: colors.groupedBackground
    // The page, dimmed; a tap on it puts the sheet away.
    Box(
        Modifier
            .matchParentSize()
            .graphicsLayer { alpha = 1 - offset.value }
            .background(Color.Black.copy(alpha = if (colors.dark) 0.45f else 0.25f))
            .clickable(remember { MutableInteractionSource() }, indication = null) { onDismiss() },
    )
    PredictiveBackHandler(shown) { progress ->
        try {
            progress.collect { e -> offset.snapTo(e.progress * 0.15f) }
            onDismiss()
        } catch (_: CancellationException) {
            scope.launch { offset.animateTo(0f) }
        }
    }
    val fitted = height == SheetHeight.FITTED
    val mediumPart = medium
    val medium = height == SheetHeight.MEDIUM
    // A medium sheet: how much of its full height is cut from the top, 0 (large) to rest (half the screen, or mediumPart of it).
    val density = LocalDensity.current
    var full by remember { mutableStateOf(0) }
    val above = WindowInsets.statusBars.getTop(density) + with(density) { 10.dp.toPx() }
    fun restOf(f: Int) = if (f > 0) (1f - (f + above) * mediumPart / f).coerceIn(0f, 0.9f) else 0f
    val rest = restOf(full)
    val cut = remember { Animatable(-1f) }
    // From full as it is when each runs: it is measured after the composition that launched them.
    LaunchedEffect(medium, full > 0) { if (medium && full > 0 && cut.value < 0f) cut.snapTo(restOf(full)) }
    LaunchedEffect(shown) { if (shown && medium && full > 0) cut.snapTo(restOf(full)) }
    val shownCut = if (medium) cut.value.coerceAtLeast(0f) else 0f
    // Typing wants the room: as iOS, a medium sheet goes large while the keyboard is up.
    val typing = WindowInsets.isImeVisible
    LaunchedEffect(typing) { if (medium && typing && cut.value > 0f) cut.animateTo(0f, tween(260)) }
    val onSettle = { v: Float ->
        scope.launch {
            when {
                offset.value > 0f -> if (offset.value > 0.25f || v > 1500f) onDismiss() else offset.animateTo(0f, tween(220))
                !medium -> {}
                v > 1500f && cut.value >= rest - 0.01f -> onDismiss()
                else -> cut.animateTo(if (v < -1200f || (v <= 1200f && cut.value < rest / 2)) 0f else rest, tween(300, easing = Ink.ease))
            }
        }
        Unit
    }
    /** A move of the finger by d pixels (down positive): the cut first, then the sheet itself. Returns what it used. */
    fun move(d: Float): Float {
        if (!medium) {
            scope.launch { offset.snapTo((offset.value + d / panel).coerceIn(0f, 1f)) }
            return d
        }
        val c = cut.value.coerceAtLeast(0f)
        return when {
            offset.value > 0f || (d > 0f && c >= rest) -> {
                val next = (offset.value + d / panel).coerceIn(0f, 1f)
                scope.launch { offset.snapTo(next) }
                d
            }
            else -> {
                val next = (c + d / full).coerceIn(0f, rest)
                scope.launch { cut.snapTo(next) }
                (next - c) * full
            }
        }
    }
    val drag = rememberDraggableState { d -> move(d) }
    // A lambda, not ::move: references to a local function are equal across compositions, so the state would keep the first.
    val moveNow by rememberUpdatedState({ d: Float -> move(d) })
    val settleNow by rememberUpdatedState(onSettle)
    val restNow by rememberUpdatedState(rest)
    // Scrolling what a medium sheet shows: up pulls it large before the list moves; down at the list's top brings it back.
    val nested = remember(medium) {
        object : NestedScrollConnection {
            override fun onPreScroll(available: Offset, source: NestedScrollSource): Offset =
                if (medium && available.y < 0f && (cut.value > 0f || offset.value > 0f)) Offset(0f, moveNow(available.y)) else Offset.Zero

            override fun onPostScroll(consumed: Offset, available: Offset, source: NestedScrollSource): Offset =
                if (medium && available.y > 0f && source == NestedScrollSource.UserInput) Offset(0f, moveNow(available.y)) else Offset.Zero

            override suspend fun onPreFling(available: Velocity): Velocity {
                if (!medium || (offset.value == 0f && (cut.value <= 0f || cut.value >= restNow))) return Velocity.Zero
                settleNow(available.y)
                return available
            }
        }
    }
    val shape = if (fitted) RoundedCornerShape(36.dp) else RoundedCornerShape(topStart = 36.dp, topEnd = 36.dp)
    Box(
        Modifier
            .align(Alignment.BottomCenter)
            .then(if (fitted) Modifier.windowInsetsPadding(WindowInsets.navigationBars).padding(8.dp) else Modifier.windowInsetsPadding(WindowInsets.statusBars).padding(top = 10.dp))
            .fillMaxWidth()
            .then(if (fitted) Modifier else Modifier.fillMaxSize().onSizeChanged { full = it.height }),
        contentAlignment = Alignment.BottomCenter,
    ) {
        Column(
            Modifier
                .fillMaxWidth()
                .then(
                    when {
                        fitted -> Modifier
                        medium && full > 0 -> Modifier.height(with(density) { (full * (1f - shownCut)).toDp() })
                        else -> Modifier.fillMaxSize()
                    },
                )
                .onSizeChanged { panel = it.height.coerceAtLeast(1) }
                .graphicsLayer { translationY = offset.value * (panel + 40.dp.toPx()) }
                .clip(shape)
                .background(ground)
                .clickable(remember { MutableInteractionSource() }, indication = null) {} // taps stay in the sheet
                .draggable(drag, Orientation.Vertical, onDragStopped = { v -> onSettle(v) })
                .nestedScroll(nested)
                .then(if (id != null) Modifier.testTag(id) else Modifier)
                .then(if (fitted) Modifier else Modifier.windowInsetsPadding(WindowInsets.navigationBars)),
        ) {
            CompositionLocalProvider(LocalSystemBars provides false) { content() }
        }
    }
}

/** What a sheet's content sets its height with (fittedSheet). */
val LocalSheetHeight = staticCompositionLocalOf<MutableState<SheetHeight>?> { null }

/** Makes the sheet this is in half the screen at first, pulled up to large (presentationDetents([.medium, .large])). */
@Composable
fun MediumSheet() {
    val height = LocalSheetHeight.current ?: return
    SideEffect { height.value = SheetHeight.MEDIUM }
    DisposableEffect(height) { onDispose { height.value = SheetHeight.LARGE } }
}

/** Makes the sheet this is in just as tall as what it shows, while this is in it (iOS's fittedSheet). */
@Composable
fun FittedSheet(fitted: Boolean = true) {
    val height = LocalSheetHeight.current ?: return
    SideEffect { height.value = if (fitted) SheetHeight.FITTED else SheetHeight.LARGE }
    DisposableEffect(height) { onDispose { height.value = SheetHeight.LARGE } }
}

/**
 * A sheet's bar: Close at its leading end (the cancellation action), its title in the middle, and an action at the
 * trailing end when there is one.
 */
@Composable
fun SheetBar(title: String, close: (() -> Unit)?, trailing: (@Composable () -> Unit)? = null) {
    // The title centred on the bar where it fits, else moved into the room between the ends, and shortened only when
    // that is not enough (as iOS's bar places a title beside several buttons).
    androidx.compose.ui.layout.Layout(
        {
            Box(Modifier.size(44.dp)) {
                if (close != null) {
                    Box(Modifier.size(44.dp).glass(CircleShape).tap(id = "close", label = L("Close"), onClick = close), contentAlignment = Alignment.Center) {
                        Sym("xmark", 17.dp, color = colors.label)
                    }
                }
            }
            T(title, Modifier.semantics { heading() }, style = Type.headline, maxLines = 1, align = TextAlign.Center, overflow = TextOverflow.Ellipsis)
            Box { trailing?.invoke() }
        },
        Modifier.fillMaxWidth().height(60.dp).padding(horizontal = 16.dp),
    ) { (lead, name, trail), c ->
        val loose = c.copy(minWidth = 0, minHeight = 0)
        val l = lead.measure(loose)
        val r = trail.measure(loose)
        val gap = 8.dp.roundToPx()
        val left = if (close != null) l.width + gap else 0
        val right = if (r.width > 0) r.width + gap else 0
        val room = (c.maxWidth - left - right).coerceAtLeast(0)
        // Centred, the title keeps as far from both ends as the wider one needs.
        val centredRoom = (c.maxWidth - 2 * maxOf(left, right, 44.dp.roundToPx() + gap)).coerceAtLeast(0)
        val t = name.measure(loose.copy(maxWidth = room))
        val x = if (t.width <= centredRoom) (c.maxWidth - t.width) / 2 else (left + (room - t.width) / 2)
        layout(c.maxWidth, c.maxHeight) {
            l.placeRelative(0, (c.maxHeight - l.height) / 2)
            t.placeRelative(x, (c.maxHeight - t.height) / 2)
            r.placeRelative(c.maxWidth - r.width, (c.maxHeight - r.height) / 2)
        }
    }
}

/**
 * Nothing to show, and why (SwiftUI's ContentUnavailableView): a symbol, a title, a line, and what can be done.
 */
@Composable
fun Unavailable(symbol: String, title: String, description: String? = null, modifier: Modifier = Modifier, actions: (@Composable () -> Unit)? = null) {
    Column(modifier.fillMaxWidth().padding(horizontal = 32.dp), horizontalAlignment = Alignment.CenterHorizontally, verticalArrangement = Arrangement.spacedBy(8.dp)) {
        Sym(symbol, 44.dp, color = colors.secondaryLabel)
        Spacer(Modifier.height(4.dp))
        T(title, style = Type.title2.bold, align = TextAlign.Center)
        if (description != null) T(description, style = Type.subheadline, color = colors.secondaryLabel, align = TextAlign.Center)
        if (actions != null) {
            Spacer(Modifier.height(6.dp))
            actions()
        }
    }
}

/**
 * A sheet presented from within a part of a page (a diagram in a reply opened large), as SwiftUI's .sheet is from any
 * view: the app's own sheet, in a window of its own over the rest. It stays until it has gone down.
 */
@Composable
fun PresentedSheet(
    shown: Boolean,
    dismiss: () -> Unit,
    id: String? = null,
    height: SheetHeight = SheetHeight.LARGE,
    medium: Float = 0.5f,
    content: @Composable ColumnScope.() -> Unit,
) {
    var up by remember { mutableStateOf(false) }
    LaunchedEffect(shown) {
        if (shown) up = true
        else if (up) {
            kotlinx.coroutines.delay(280)
            up = false
        }
    }
    if (!up && !shown) return
    androidx.compose.ui.window.Dialog(
        onDismissRequest = dismiss,
        properties = androidx.compose.ui.window.DialogProperties(usePlatformDefaultWidth = false, decorFitsSystemWindows = false),
    ) {
        val window = (androidx.compose.ui.platform.LocalView.current.parent as? androidx.compose.ui.window.DialogWindowProvider)?.window
        SideEffect {
            window?.setDimAmount(0f)
            window?.setWindowAnimations(0)
        }
        // Its own window: test tags show as ids here too, as at the activity's root.
        val tags = if (io.hermesh.android.BuildConfig.TEST_IDS) Modifier.semantics { testTagsAsResourceId = true } else Modifier
        Box(Modifier.fillMaxSize().then(tags)) { Sheet(shown, dismiss, height = height, id = id, medium = medium, content = content) }
    }
}
