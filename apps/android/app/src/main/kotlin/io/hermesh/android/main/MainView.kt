package io.hermesh.android.main

import androidx.activity.compose.BackHandler
import androidx.compose.animation.core.Animatable
import androidx.compose.animation.core.spring
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.clickable
import androidx.compose.foundation.gestures.awaitEachGesture
import androidx.compose.foundation.gestures.awaitFirstDown
import androidx.compose.foundation.interaction.MutableInteractionSource
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.WindowInsets
import androidx.compose.foundation.layout.WindowInsetsSides
import androidx.compose.foundation.layout.consumeWindowInsets
import androidx.compose.foundation.layout.fillMaxHeight
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.navigationBars
import androidx.compose.foundation.layout.navigationBarsPadding
import androidx.compose.foundation.layout.only
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.width
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.draw.shadow
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.RectangleShape
import androidx.compose.ui.graphics.graphicsLayer
import androidx.compose.ui.input.pointer.PointerEventPass
import androidx.compose.ui.input.pointer.pointerInput
import androidx.compose.ui.input.pointer.positionChange
import androidx.compose.ui.input.pointer.util.VelocityTracker
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.platform.LocalViewConfiguration
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.unit.dp
import io.hermesh.android.LocalModel
import io.hermesh.android.Root
import io.hermesh.android.Route
import io.hermesh.android.hideKeyboard
import io.hermesh.android.links.EnvironmentsView
import io.hermesh.android.links.GrantsView
import io.hermesh.android.session.SessionOrHerPage
import io.hermesh.android.session.SessionPage
import io.hermesh.android.sheets.HostedSheet
import io.hermesh.android.sheets.SheetHost
import io.hermesh.android.ui.BarButton
import io.hermesh.android.ui.NavStack
import io.hermesh.android.ui.Rounded
import io.hermesh.android.ui.SyncLine
import io.hermesh.android.ui.ToastView
import io.hermesh.android.ui.colors
import io.hermesh.kit.L
import kotlinx.coroutines.launch
import kotlin.math.abs

// The side menu and, over it, the page it leads to (MainView.swift). The page slides right to show the menu: a drag
// to the right from anywhere on a root page (the left edge is the system's back, docs/android-plan.md §9.2), or the
// menu button. The system's back closes the menu, then the page. The menu sits on the darkest layer; the page rises
// above it as a lighter card that fades back.

/** The menu's width, and how far the page moves to show it. */
private const val MENU_WIDTH = 322f

/** The page's corners while it is a card beside the menu. */
private val CARD_RADIUS = 44.dp

/** The menu's ground: in the dark a near-black grey rather than the pages' black, so it reads as a panel. */
@Composable
private fun menuBackground(): Color = if (colors.dark) Color(0.07f, 0.07f, 0.07f) else colors.background

/** Fades the page back over the menu, to a card a step lighter than it. */
@Composable
private fun pageFade(): Color = (if (colors.dark) colors.tertiaryBackground else colors.secondaryBackground).copy(alpha = 0.65f)

/** UIKit's spring of 0.32 s with no bounce, as the menu moves. */
private val menuSpring = spring<Float>(dampingRatio = 1f, stiffness = 385f)

@Composable
fun MainView(bottomBar: (@Composable () -> Unit)? = null) {
    val model = LocalModel.current
    Box(Modifier.fillMaxSize()) {
        // A bar under the app (the demo's, iOS's safeAreaInset): the page keeps clear of it, sheets and Remote Desktop go over it.
        Column(Modifier.fillMaxSize()) {
            Box(Modifier.weight(1f).then(if (bottomBar != null) Modifier.consumeWindowInsets(WindowInsets.navigationBars.only(WindowInsetsSides.Bottom)) else Modifier)) {
                SideMenu(
                    open = model.drawerOpen,
                    setOpen = { model.drawerOpen = it },
                    panAnywhere = model.path.isEmpty(),
                    menu = { DrawerView() },
                    page = { PageView() },
                )
                // Over the menu and the page alike: a session archived from the menu says so where it can be seen.
                model.toast?.let { t ->
                    Box(Modifier.align(Alignment.BottomCenter).navigationBarsPadding().padding(bottom = 8.dp)) { ToastView(t) { model.toast = null } }
                }
            }
            bottomBar?.invoke()
        }
        HostedSheet(model.accountPresented, { model.accountPresented = false }) { io.hermesh.android.sheets.AccountSheet() }
        // Over Settings while it is up, as iOS presents it from there.
        SheetHost()
        // Remote Desktop, full screen over everything (iOS's fullScreenCover).
        model.activeScreen?.let { s -> androidx.compose.runtime.key(s) { io.hermesh.android.screen.ScreenControlView(s) { model.activeScreen = null } } }
    }
}

/**
 * The menu under the page. open: whether the page stands aside; setOpen is told when the owner moves it. panAnywhere:
 * a drag to the right anywhere on the page opens the menu (on a root page; a pushed one has the system's back).
 */
@Composable
private fun SideMenu(open: Boolean, setOpen: (Boolean) -> Unit, panAnywhere: Boolean, menu: @Composable () -> Unit, page: @Composable () -> Unit) {
    val density = LocalDensity.current
    val travel = with(density) { MENU_WIDTH.dp.toPx() }
    val slop = LocalViewConfiguration.current.touchSlop
    // How far the page has moved, 0 (in place) to 1 (aside).
    val p = remember { Animatable(if (open) 1f else 0f) }
    val scope = rememberCoroutineScope()
    var dragging by remember { mutableStateOf(false) }

    LaunchedEffect(open) { if (!dragging) p.animateTo(if (open) 1f else 0f, menuSpring) }
    BackHandler(open) { setOpen(false) }

    Box(
        Modifier.fillMaxSize().background(menuBackground()).pointerInput(panAnywhere, open, travel) {
            // After the page's own scrollers (the Main pass reaches the parent last): a drag one of them took is theirs.
            awaitEachGesture {
                val down = awaitFirstDown(requireUnconsumed = false, pass = PointerEventPass.Main)
                var dx = 0f
                var dy = 0f
                val tracker = VelocityTracker()
                tracker.addPosition(down.uptimeMillis, down.position)
                // Decide whose drag it is once it has moved past the slop.
                while (true) {
                    val e = awaitPointerEvent(PointerEventPass.Main)
                    val c = e.changes.firstOrNull { it.id == down.id } ?: return@awaitEachGesture
                    if (!c.pressed || c.isConsumed) return@awaitEachGesture
                    val d = c.positionChange()
                    dx += d.x
                    dy += d.y
                    tracker.addPosition(c.uptimeMillis, c.position)
                    if (abs(dx) > slop || abs(dy) > slop) {
                        val sideways = abs(dx) > abs(dy) * 1.4f
                        val wanted = if (p.targetValue > 0.5f) dx < 0 else panAnywhere && dx > 0
                        if (!sideways || !wanted) return@awaitEachGesture
                        c.consume()
                        break
                    }
                }
                hideKeyboard()
                dragging = true
                val start = p.value * travel
                var x = start + dx
                scope.launch { p.snapTo((x / travel).coerceIn(0f, 1f)) }
                while (true) {
                    val e = awaitPointerEvent(PointerEventPass.Main)
                    val c = e.changes.firstOrNull { it.id == down.id } ?: break
                    if (!c.pressed) break
                    x += c.positionChange().x
                    tracker.addPosition(c.uptimeMillis, c.position)
                    c.consume()
                    scope.launch { p.snapTo((x / travel).coerceIn(0f, 1f)) }
                }
                val v = tracker.calculateVelocity().x
                val at = (x).coerceIn(0f, travel)
                // Where a flick would carry the page (UIScrollView's deceleration).
                val toOpen = at + v * 0.998f / (1 - 0.998f) / 1000f > travel / 2
                dragging = false
                scope.launch { p.animateTo(if (toOpen) 1f else 0f, menuSpring, initialVelocity = v / travel) }
                if (toOpen != open) setOpen(toOpen)
            }
        },
    ) {
        val f = p.value
        Box(
            Modifier.width(MENU_WIDTH.dp).fillMaxHeight().graphicsLayer {
                translationX = -travel * 0.25f * (1 - f)
                alpha = 0.4f + 0.6f * f
            },
        ) { menu() }
        val lifted = f > 0f
        val shape = if (lifted) Rounded(CARD_RADIUS) else RectangleShape
        Box(
            Modifier.fillMaxSize().graphicsLayer { translationX = travel * f }
                .then(if (lifted) Modifier.shadow(12.dp, shape, clip = false) else Modifier)
                .clip(shape),
        ) {
            page()
            if (lifted) {
                Box(
                    Modifier.fillMaxSize().graphicsLayer { alpha = f }.background(pageFade(), shape).border(0.5.dp, colors.separator, shape)
                        .testTag("drawer-dim").semantics { contentDescription = L("Close the menu") }
                        .clickable(remember { MutableInteractionSource() }, indication = null) {
                            hideKeyboard()
                            setOpen(false)
                        },
                )
            }
        }
    }
}

/** The page under the menu: the navigation stack, its bottom the root page. */
@Composable
private fun PageView() {
    val model = LocalModel.current
    LaunchedEffect(model.sync) { model.showSync(model.sync) }
    val entries: List<Any> = listOf(model.root) + model.path
    NavStack(entries, pop = { model.path = model.path.dropLast(1) }, enabled = !model.drawerOpen) { e ->
        when (e) {
            is Root -> RootPage(e)
            is Route -> RoutePage(e)
        }
    }
}

@Composable
private fun RootPage(root: Root) {
    val model = LocalModel.current
    when (root) {
        Root.Her -> io.hermesh.android.her.HerView()
        Root.Overview -> OverviewView()
        Root.Sessions -> SessionsHubView(isRoot = true)
        Root.Grants -> GrantsView(isRoot = true)
        Root.Machines -> EnvironmentsView(isRoot = true)
        // A fresh page each time New Session is opened, and one per session (iOS's .id).
        is Root.NewSession -> androidx.compose.runtime.key(model.newSessionSeq) { SessionPage(target = root.target) }
        is Root.Session -> androidx.compose.runtime.key(root.id) { SessionOrHerPage(root.id, isRoot = true) }
    }
}

/** The menu button on root pages, with a dot when something needs the owner. */
@Composable
fun MenuButton() {
    val model = LocalModel.current
    val n = model.attentionCount
    BarButton("hermesh.menu", if (n > 0) L("Menu, %lld need you", n) else L("Menu"), "menu", badge = n > 0) { model.drawerOpen = true }
}

/** In the middle of a root page's bar once its title is small: how the connection stands, while it is not current. */
@Composable
fun RootPrincipal(): (@Composable () -> Unit)? {
    val model = LocalModel.current
    return if (model.shownSync != null) ({ SyncLine() }) else null
}
