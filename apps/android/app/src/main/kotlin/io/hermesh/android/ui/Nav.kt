package io.hermesh.android.ui

import androidx.activity.compose.PredictiveBackHandler
import androidx.compose.animation.core.Animatable
import androidx.compose.animation.core.spring
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.BoxWithConstraints
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.RowScope
import androidx.compose.foundation.layout.WindowInsets
import androidx.compose.foundation.layout.asPaddingValues
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.ime
import androidx.compose.foundation.layout.navigationBars
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.statusBars
import androidx.compose.foundation.layout.windowInsetsPadding
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.LazyListScope
import androidx.compose.foundation.lazy.LazyListState
import androidx.compose.foundation.lazy.rememberLazyListState
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.runtime.Composable
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.derivedStateOf
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.saveable.rememberSaveableStateHolder
import androidx.compose.runtime.setValue
import androidx.compose.runtime.staticCompositionLocalOf
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.drawWithContent
import androidx.compose.ui.graphics.Brush
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.graphicsLayer
import androidx.compose.ui.input.nestedscroll.nestedScroll
import androidx.compose.ui.layout.onSizeChanged
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.semantics.heading
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.Dp
import androidx.compose.ui.unit.dp
import io.hermesh.kit.L
import kotlinx.coroutines.CancellationException

// Pages on a stack (docs/android-plan.md §9.2): a page pushed slides in from the right over the one under it, which
// moves a third of the way left, as on iOS; the system's back takes the top page off, following the finger
// (predictive back). The app draws this itself so that both platforms move the same way.

/** The stack a page is on: whether it can go back, and how. */
class NavScope(val canPop: Boolean, val pop: () -> Unit)

val LocalNav = staticCompositionLocalOf { NavScope(false) {} }

/** A response of iOS's push: a spring of 0.35 s with no bounce. */
private fun <T> push() = spring<T>(dampingRatio = 1f, stiffness = 322f)

/**
 * The entries of a stack, the first at the bottom, each drawn by content. pop takes the top one off the caller's
 * list; a push or a pop the caller makes is animated. enabled: whether the system's back pops (false while
 * something over the stack, such as the side menu, takes it).
 */
@Composable
fun <K : Any> NavStack(entries: List<K>, pop: () -> Unit, modifier: Modifier = Modifier, enabled: Boolean = true, content: @Composable (K) -> Unit) {
    val holder = rememberSaveableStateHolder()
    // What is drawn: the entries, or until a pop has slid away, the entries before it.
    var shown by remember { mutableStateOf(entries) }
    // Where the top page is, from 0 (in place) to 1 (off the right edge).
    val offset = remember { Animatable(0f) }
    var popping by remember { mutableStateOf(false) }
    // The back gesture took the top page off: the list that comes after needs no animation.
    var gestured by remember { mutableStateOf(false) }

    LaunchedEffect(entries) {
        val old = shown
        when {
            entries == old -> {}
            gestured -> {
                gestured = false
                shown = entries
                offset.snapTo(0f)
                popping = false
            }
            entries.size > old.size && entries.subList(0, old.size) == old -> {
                val probe = MotionProbe("push", 1f, 0f)
                shown = entries
                offset.snapTo(1f)
                afterFirstDraw()
                offset.animateTo(0f, push()) { probe.frame(value) }
                probe.done()
            }
            entries.size < old.size && old.subList(0, entries.size) == entries -> {
                val probe = MotionProbe("pop", 0f, 1f)
                popping = true
                afterFirstDraw()
                offset.animateTo(1f, push()) { probe.frame(value) }
                probe.done()
                shown = entries
                offset.snapTo(0f)
                popping = false
            }
            else -> {
                shown = entries
                offset.snapTo(0f)
            }
        }
        // Gone from the stack, a page's saved state goes too.
        old.withIndex().filter { (i, k) -> entries.getOrNull(i) != k }.forEach { (i, k) -> holder.removeState("$i/$k") }
    }

    PredictiveBackHandler(enabled && entries.size > 1 && shown == entries) { progress ->
        popping = true
        try {
            progress.collect { offset.snapTo(it.progress) }
            offset.animateTo(1f, push())
            gestured = true
            pop()
        } catch (e: CancellationException) {
            offset.animateTo(0f, push())
            popping = false
            throw e
        }
    }

    BoxWithConstraints(modifier.fillMaxSize()) {
        val width = with(LocalDensity.current) { maxWidth.toPx() }
        val moving = offset.value > 0f || popping
        // The page under the top one: the new top while a pop slides away, else the one below.
        val under: Int? = when {
            !moving || shown.size < 2 -> null
            popping && entries.size < shown.size -> entries.size - 1
            else -> shown.size - 2
        }
        shown.forEachIndexed { i, key ->
            val top = i == shown.size - 1
            if (!top && i != under) return@forEachIndexed
            // Keyed, so that the page under it coming and going around a push or a pop leaves this one as it is.
            androidx.compose.runtime.key("$i/$key") {
                Box(
                    Modifier.fillMaxSize().graphicsLayer {
                        translationX = if (top) offset.value * width else -width * 0.3f * (1f - offset.value)
                    }.then(if (!top) Modifier.drawWithContent { drawContent(); drawRect(Color.Black.copy(alpha = 0.1f * (1f - offset.value))) } else Modifier),
                ) {
                    CompositionLocalProvider(LocalNav provides NavScope(i > 0) { if (shown == entries) pop() }) {
                        holder.SaveableStateProvider("$i/$key") { content(key) }
                    }
                }
            }
        }
    }
}

/** A circle of glass in a bar, with a symbol: the back button, the menu, a page's actions. */
@Composable
fun BarButton(symbol: String, label: String, id: String? = null, enabled: Boolean = true, badge: Boolean = false, onClick: () -> Unit) {
    Box(Modifier.size(44.dp).glass(CircleShape).tap(enabled = enabled, id = id, label = label, onClick = onClick), contentAlignment = Alignment.Center) {
        Sym(symbol, 19.dp, color = if (enabled) colors.label else colors.tertiaryLabel)
        if (badge) Box(Modifier.align(Alignment.TopEnd).padding(top = 9.dp, end = 8.dp).size(8.dp).background(colors.orange, CircleShape))
    }
}

/** A sheet's Done in its bar, as iOS draws a confirmation: an accent circle with a check. */
@Composable
fun DoneButton(id: String = "done", enabled: Boolean = true, onClick: () -> Unit) {
    Box(
        Modifier.size(44.dp).background(if (enabled) colors.accent else colors.tertiaryFill, CircleShape).tap(enabled = enabled, id = id, label = L("Done"), onClick = onClick),
        contentAlignment = Alignment.Center,
    ) {
        Sym("checkmark", 19.dp, color = if (enabled) Color.White else colors.tertiaryLabel)
    }
}

/** A capsule of glass in a bar, with a word (Done, Edit). */
@Composable
fun BarTextButton(title: String, id: String? = null, enabled: Boolean = true, prominent: Boolean = false, onClick: () -> Unit) {
    Box(
        Modifier.height(44.dp).then(if (prominent) Modifier.background(if (enabled) colors.accent else colors.tertiaryFill, Capsule) else Modifier.glass(Capsule))
            .tap(enabled = enabled, id = id, onClick = onClick).padding(horizontal = 16.dp),
        contentAlignment = Alignment.Center,
    ) {
        T(title, style = Type.body.medium, color = if (!enabled) colors.tertiaryLabel else if (prominent) Color.White else colors.label, maxLines = 1)
    }
}

/** How far a page with a large title scrolls before the title moves into the bar (as iOS). */
private val smallTitleAfter = 44.dp

/**
 * A page: its bar (back or leading buttons, the title, trailing buttons) over a list that scrolls under it. large:
 * the title starts large at the top of the list, and moves into the bar once scrolled past. principal: in the bar's
 * middle in place of the title (the sync line). A page that is not the bottom of its stack gets a back button.
 */
@Composable
fun Page(
    title: String,
    modifier: Modifier = Modifier,
    subtitle: String? = null,
    large: Boolean = false,
    background: Color = colors.groupedBackground,
    state: LazyListState = rememberLazyListState(),
    leading: (@Composable RowScope.() -> Unit)? = null,
    trailing: (@Composable RowScope.() -> Unit)? = null,
    principal: (@Composable () -> Unit)? = null,
    onTitleSmall: ((Boolean) -> Unit)? = null,
    contentPadding: PaddingValues = PaddingValues(),
    onRefresh: (suspend () -> Unit)? = null,
    content: LazyListScope.() -> Unit,
) {
    val density = LocalDensity.current
    val after = with(density) { smallTitleAfter.toPx() }
    val small by remember(large) { derivedStateOf { !large || state.firstVisibleItemIndex > 0 || state.firstVisibleItemScrollOffset > after } }
    if (onTitleSmall != null) LaunchedEffect(small) { onTitleSmall(small) }
    val bars = LocalSystemBars.current
    val top = (if (bars) WindowInsets.statusBars.asPaddingValues().calculateTopPadding() else 0.dp) + BarHeight
    // Above the keyboard while it is up, as iOS's lists keep what is typed into in sight: the list ends where it starts.
    val keyboard = WindowInsets.ime.asPaddingValues().calculateBottomPadding()
    val bottom = ((if (bars) WindowInsets.navigationBars.asPaddingValues().calculateBottomPadding() else 0.dp) - keyboard).coerceAtLeast(0.dp)
    val refresh = if (onRefresh != null) rememberRefreshState(onRefresh) else null
    Box(modifier.fillMaxSize().background(background)) {
        if (refresh != null && (refresh.offset > 0f || refresh.refreshing)) {
            // The spinner in the room the pull opens under the bar.
            val pulled = with(density) { refresh.offset.toDp() }
            ActivityIndicator(
                Modifier.align(Alignment.TopCenter).padding(top = top + ((pulled - 20.dp) / 2).coerceAtLeast(0.dp)).graphicsLayer { alpha = refresh.progress },
                progress = if (refresh.refreshing) null else refresh.progress,
            )
        }
        LazyColumn(
            Modifier.fillMaxSize().padding(bottom = keyboard).then(
                if (refresh != null) Modifier.nestedScroll(refresh.connection).graphicsLayer { translationY = refresh.offset } else Modifier,
            ),
            state = state,
            contentPadding = PaddingValues(top = top + contentPadding.calculateTopPadding(), bottom = bottom + contentPadding.calculateBottomPadding()),
        ) {
            if (large) {
                item(key = "large-title") {
                    T(title, Modifier.padding(start = 16.dp, end = 16.dp, bottom = 8.dp).semantics { heading() }, style = Type.largeTitle.bold, maxLines = 2)
                }
            }
            content()
        }
        PageBar(title.takeIf { small }, background, leading, trailing, principal, subtitle.takeIf { small })
    }
}

/** Whether pages here reach under the system's bars (false in a sheet, which keeps clear of them itself). */
val LocalSystemBars = staticCompositionLocalOf { true }

/** The bar's height under the status bar. */
val BarHeight: Dp = 54.dp

/**
 * A page's bar, at the top of a box: a fade of the page's ground under the status bar and its buttons (iOS's scroll
 * edge), the buttons at its ends, the title or principal in the middle.
 */
@Composable
fun PageBar(
    title: String?,
    background: Color = colors.groupedBackground,
    leading: (@Composable RowScope.() -> Unit)? = null,
    trailing: (@Composable RowScope.() -> Unit)? = null,
    principal: (@Composable () -> Unit)? = null,
    subtitle: String? = null,
) {
    val nav = LocalNav.current
    val density = LocalDensity.current
    // The title keeps clear of the wider of the bar's two ends, centred still (as iOS's bar shortens a long title).
    var ends by remember { mutableStateOf(0) }
    Box(
        Modifier.fillMaxWidth().background(Brush.verticalGradient(0f to background, 0.6f to background.copy(alpha = 0.85f), 1f to background.copy(alpha = 0f)))
            .then(if (LocalSystemBars.current) Modifier.windowInsetsPadding(WindowInsets.statusBars) else Modifier).height(BarHeight).padding(horizontal = 16.dp),
    ) {
        Row(Modifier.align(Alignment.CenterStart).onSizeChanged { ends = maxOf(ends, it.width) }, horizontalArrangement = Arrangement.spacedBy(8.dp), verticalAlignment = Alignment.CenterVertically) {
            if (leading != null) {
                leading()
            } else if (nav.canPop) {
                BarButton("chevron.left", L("Back"), "back", onClick = nav.pop)
            }
        }
        Column(Modifier.align(Alignment.Center).padding(horizontal = maxOf(64.dp, with(density) { ends.toDp() } + 8.dp)), horizontalAlignment = Alignment.CenterHorizontally) {
            if (principal != null) {
                principal()
            } else if (title != null) {
                T(title, Modifier.semantics { heading() }, style = Type.headline, maxLines = 1, align = TextAlign.Center, overflow = TextOverflow.Ellipsis)
                // Under the title, smaller (navigationSubtitle).
                if (subtitle != null) T(subtitle, style = Type.caption, color = colors.secondaryLabel, maxLines = 1, align = TextAlign.Center, overflow = TextOverflow.Ellipsis)
            }
        }
        if (trailing != null) {
            Row(Modifier.align(Alignment.CenterEnd).onSizeChanged { ends = maxOf(ends, it.width) }, horizontalArrangement = Arrangement.spacedBy(8.dp), verticalAlignment = Alignment.CenterVertically) { trailing() }
        }
    }
}
