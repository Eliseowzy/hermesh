package io.hermesh.android.ui

import androidx.activity.compose.BackHandler
import androidx.compose.animation.core.Animatable
import androidx.compose.animation.core.spring
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.clickable
import androidx.compose.foundation.gestures.awaitEachGesture
import androidx.compose.foundation.gestures.awaitFirstDown
import androidx.compose.foundation.gestures.detectTapGestures
import androidx.compose.foundation.interaction.MutableInteractionSource
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.layout.widthIn
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.verticalScroll
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberUpdatedState
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.shadow
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.geometry.Rect
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.TransformOrigin
import androidx.compose.ui.input.pointer.AwaitPointerEventScope
import androidx.compose.ui.input.pointer.PointerId
import androidx.compose.ui.input.pointer.pointerInput
import androidx.compose.ui.layout.Layout
import androidx.compose.ui.layout.LayoutCoordinates
import androidx.compose.ui.layout.boundsInWindow
import androidx.compose.ui.layout.onGloballyPositioned
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.unit.IntOffset
import androidx.compose.ui.unit.IntRect
import androidx.compose.ui.unit.IntSize
import androidx.compose.ui.unit.LayoutDirection
import androidx.compose.ui.unit.dp
import androidx.compose.ui.window.Popup
import androidx.compose.ui.window.PopupPositionProvider
import androidx.compose.ui.window.PopupProperties
import io.hermesh.android.Haptic
import io.hermesh.kit.L

// Menus as iOS shows them (Menu, contextMenu): a card of rows over the page, from a button or a long press. A row
// does something, or opens a submenu in its place (iOS 26 drills in); sections are split by a thicker gap.

/** What a menu holds. */
sealed class MenuItem {
    /** A row: its title, a line under it, a symbol at its end, checked (a picker's choice, a toggle that is on). */
    class Action(
        val title: String,
        val symbol: String? = null,
        val subtitle: String? = null,
        val destructive: Boolean = false,
        val enabled: Boolean = true,
        val checked: Boolean = false,
        val id: String? = null,
        val action: () -> Unit,
    ) : MenuItem()

    /** A row that opens more rows in the menu's place. */
    class Sub(val title: String, val items: List<MenuItem>, val symbol: String? = null, val subtitle: String? = null, val id: String? = null) : MenuItem()

    /** The gap between sections. */
    data object Divider : MenuItem()

    /** A small heading over the rows after it (a picker's label). */
    class Heading(val title: String) : MenuItem()
}

/** A menu's groups with a gap between them; a group with nothing in it leaves no gap. */
fun menuGroups(vararg groups: List<MenuItem>): List<MenuItem> =
    groups.filter { it.isNotEmpty() }.flatMapIndexed { i, g -> if (i > 0) listOf(MenuItem.Divider) + g else g }

/**
 * A button that opens a menu: content draws the button, given open. The menu lays itself under the button, or over it
 * when there is no room under.
 */
@Composable
fun PullDownMenu(items: () -> List<MenuItem>, modifier: Modifier = Modifier, content: @Composable (open: () -> Unit) -> Unit) {
    var anchor by remember { mutableStateOf(Rect.Zero) }
    var shown by remember { mutableStateOf<List<MenuItem>?>(null) }
    Box(modifier.onGloballyPositioned { anchor = it.boundsInWindow() }) {
        content { shown = items() }
    }
    shown?.let { MenuPopup(it, anchor, dismiss = { shown = null }) }
}

/**
 * A long press on content opens a menu over it, and preview over the menu (the iOS context menu's preview); a tap is
 * onTap. With onDragStart, moving the finger after the long press closes the menu and starts a drag there instead
 * (UIDragInteraction beside UIContextMenuInteraction): the point is in the window.
 */
@Composable
fun ContextMenu(
    items: () -> List<MenuItem>,
    modifier: Modifier = Modifier,
    enabled: Boolean = true,
    onTap: (() -> Unit)? = null,
    onPress: ((Boolean) -> Unit)? = null,
    preview: (@Composable () -> Unit)? = null,
    onDragStart: ((Offset) -> Unit)? = null,
    content: @Composable () -> Unit,
) {
    var anchor by remember { mutableStateOf(Rect.Zero) }
    var shown by remember { mutableStateOf<List<MenuItem>?>(null) }
    val coords = remember { arrayOfNulls<LayoutCoordinates>(1) }
    val dragStart by rememberUpdatedState(onDragStart)
    val dragSlop = with(LocalDensity.current) { 10.dp.toPx() }
    Box(
        modifier.onGloballyPositioned {
            coords[0] = it
            anchor = it.boundsInWindow()
        }.pointerInput(enabled, onTap, onDragStart != null) {
            if (onDragStart == null) {
                detectTapGestures(
                    onPress = {
                        onPress?.invoke(true)
                        tryAwaitRelease()
                        onPress?.invoke(false)
                    },
                    onTap = { onTap?.invoke() },
                    onLongPress = if (enabled) ({
                        Haptic.ARMED.play()
                        shown = items()
                    }) else null,
                )
                return@pointerInput
            }
            awaitEachGesture {
                val down = awaitFirstDown()
                onPress?.invoke(true)
                val early = withTimeoutOrNull(viewConfiguration.longPressTimeoutMillis) { awaitTapOrCancel(down.id, down.position) }
                onPress?.invoke(false)
                when (early) {
                    PressEnd.Up -> onTap?.invoke()
                    PressEnd.Cancel -> {}
                    null -> if (enabled) {
                        Haptic.ARMED.play()
                        shown = items()
                        // Moved before lifting: a drag, which the list holding this goes on following.
                        while (true) {
                            val c = awaitPointerEvent().changes.firstOrNull { it.id == down.id } ?: break
                            if (!c.pressed) break
                            if ((c.position - down.position).getDistance() > dragSlop) {
                                val at = coords[0]?.takeIf { it.isAttached }?.localToWindow(c.position) ?: break
                                shown = null
                                dragStart?.invoke(at)
                                break
                            }
                        }
                    }
                }
            }
        },
    ) { content() }
    shown?.let { MenuPopup(it, anchor, dismiss = { shown = null }, preview = preview, dim = true) }
}

private enum class PressEnd { Up, Cancel }

/** Until the finger lifts (a tap) or the press is taken: moved past the slop, or consumed by a scroll. */
private suspend fun AwaitPointerEventScope.awaitTapOrCancel(id: PointerId, start: Offset): PressEnd {
    while (true) {
        val c = awaitPointerEvent().changes.firstOrNull { it.id == id } ?: return PressEnd.Cancel
        if (!c.pressed) return if (c.isConsumed) PressEnd.Cancel else PressEnd.Up.also { c.consume() }
        if (c.isConsumed || (c.position - start).getDistance() > viewConfiguration.touchSlop) return PressEnd.Cancel
    }
}

/** A popup over the whole window, from its corner: what is in it is placed by bounds in the window. */
/** Places a popup at the window's origin, to lay itself out over the whole window. */
internal object WindowOrigin : PopupPositionProvider {
    override fun calculatePosition(anchorBounds: IntRect, windowSize: IntSize, layoutDirection: LayoutDirection, popupContentSize: IntSize) = IntOffset.Zero
}

/** The menu over everything, placed by the anchor's bounds in the window. */
@Composable
private fun MenuPopup(items: List<MenuItem>, anchor: Rect, dismiss: () -> Unit, preview: (@Composable () -> Unit)? = null, dim: Boolean = false) {
    // Submenus drilled into, the last in view.
    var stack by remember { mutableStateOf(listOf<MenuItem.Sub>()) }
    val shown = stack.lastOrNull()?.items ?: items
    val grow = remember { Animatable(0f) }
    LaunchedEffect(Unit) {
        val probe = MotionProbe("menu", 0f, 1f)
        afterFirstDraw()
        grow.animateTo(1f, spring(dampingRatio = 0.86f, stiffness = 700f)) { probe.frame(value) }
        probe.done()
    }
    val density = LocalDensity.current
    val margin = with(density) { 12.dp.roundToPx() }
    val gap = with(density) { 8.dp.roundToPx() }
    Popup(popupPositionProvider = WindowOrigin, onDismissRequest = dismiss, properties = PopupProperties(focusable = true, clippingEnabled = false)) {
        BackHandler { if (stack.isNotEmpty()) stack = stack.dropLast(1) else dismiss() }
        Box(
            Modifier.fillMaxSize().background(if (dim) Color.Black.copy(alpha = 0.18f * grow.value) else Color.Transparent)
                .clickable(remember { MutableInteractionSource() }, indication = null, onClick = dismiss),
        ) {
            Layout(content = {
                Column(Modifier.widthIn(max = 360.dp), verticalArrangement = Arrangement.spacedBy(10.dp)) {
                    if (preview != null) Box(Modifier.clickable(remember { MutableInteractionSource() }, indication = null) {}) { preview() }
                    MenuCard(
                        shown,
                        title = stack.lastOrNull()?.title,
                        back = { stack = stack.dropLast(1) },
                        open = { stack = stack + it },
                        pick = { a ->
                            dismiss()
                            a.action()
                        },
                    )
                }
            }) { measurables, constraints ->
                val card = measurables.first().measure(constraints.copy(minWidth = 0, minHeight = 0, maxHeight = constraints.maxHeight - 2 * margin))
                // Under the anchor, its leading edge at the anchor's, or over it where there is no room under.
                val below = anchor.bottom.toInt() + gap
                val y = when {
                    below + card.height <= constraints.maxHeight - margin -> below
                    anchor.top.toInt() - gap - card.height >= margin -> anchor.top.toInt() - gap - card.height
                    else -> (constraints.maxHeight - margin - card.height).coerceAtLeast(margin)
                }
                val alignEnd = anchor.center.x > constraints.maxWidth / 2f
                val x = (if (alignEnd) anchor.right.toInt() - card.width else anchor.left.toInt())
                    .coerceIn(margin, (constraints.maxWidth - margin - card.width).coerceAtLeast(margin))
                layout(constraints.maxWidth, constraints.maxHeight) {
                    card.placeWithLayer(IntOffset(x, y)) {
                        val s = 0.6f + 0.4f * grow.value
                        scaleX = s
                        scaleY = s
                        alpha = grow.value.coerceIn(0f, 1f)
                        transformOrigin = TransformOrigin(if (alignEnd) 1f else 0f, if (y >= anchor.bottom) 0f else 1f)
                    }
                }
            }
        }
    }
}

/** The card of rows. */
@Composable
private fun MenuCard(items: List<MenuItem>, title: String?, back: () -> Unit, open: (MenuItem.Sub) -> Unit, pick: (MenuItem.Action) -> Unit) {
    val p = colors
    val shape = Rounded(22.dp)
    Column(
        Modifier.width(260.dp).shadow(24.dp, shape, ambientColor = Color.Black.copy(alpha = 0.25f), spotColor = Color.Black.copy(alpha = 0.25f))
            .background(if (p.dark) Color(0xFF252528) else Color(0xFFF7F7F8), shape).border(0.5.dp, p.separator, shape)
            .heightIn(max = 560.dp).verticalScroll(rememberScrollState()).padding(vertical = 6.dp).testTag("menu"),
    ) {
        if (title != null) {
            Row(Modifier.fillMaxWidth().height(44.dp).tap(label = L("Back"), onClick = back).padding(horizontal = 16.dp), verticalAlignment = Alignment.CenterVertically) {
                Sym("chevron.left", 15.dp, color = p.secondaryLabel)
                Spacer(Modifier.width(8.dp))
                T(title, style = Type.body.semibold, maxLines = 1)
            }
            MenuGap()
        }
        for (item in items) {
            when (item) {
                is MenuItem.Action -> MenuRow(item.title, item.subtitle, item.symbol, item.checked, item.destructive, item.enabled, item.id) { pick(item) }
                is MenuItem.Sub -> MenuRow(item.title, item.subtitle, item.symbol, false, false, true, item.id, chevron = true) { open(item) }
                MenuItem.Divider -> MenuGap()
                is MenuItem.Heading -> T(item.title, Modifier.padding(start = 16.dp, end = 16.dp, top = 6.dp, bottom = 2.dp), style = Type.footnote, color = p.secondaryLabel)
            }
        }
    }
}

@Composable
private fun MenuGap() {
    Box(Modifier.fillMaxWidth().padding(vertical = 4.dp).height(6.dp).background(colors.quaternaryFill))
}

@Composable
private fun MenuRow(
    title: String,
    subtitle: String?,
    symbol: String?,
    checked: Boolean,
    destructive: Boolean,
    enabled: Boolean,
    id: String?,
    chevron: Boolean = false,
    onClick: () -> Unit,
) {
    val p = colors
    val color = when {
        !enabled -> p.tertiaryLabel
        destructive -> p.red
        else -> p.label
    }
    Row(
        Modifier.fillMaxWidth().heightIn(min = 44.dp).tap(enabled = enabled, id = id, onClick = onClick).padding(horizontal = 16.dp, vertical = 8.dp),
        verticalAlignment = Alignment.CenterVertically,
    ) {
        Box(Modifier.width(22.dp)) { if (checked) Sym("checkmark", 15.dp, color = color) }
        Column(Modifier.weight(1f)) {
            T(title, style = Type.body, color = color)
            if (subtitle != null) T(subtitle, style = Type.footnote, color = p.secondaryLabel)
        }
        if (symbol != null) {
            Spacer(Modifier.width(10.dp))
            Sym(symbol, 18.dp, color = color)
        }
        if (chevron) {
            Spacer(Modifier.width(8.dp))
            Sym("chevron.right", 13.dp, color = p.tertiaryLabel)
        }
    }
}

/** Rows of a picker inside a menu: each choice, the current one checked. */
fun <V> pickerItems(heading: String?, choices: List<Pair<V, String>>, current: V, set: (V) -> Unit): List<MenuItem> =
    listOfNotNull(heading?.let { MenuItem.Heading(it) }) + choices.map { (v, t) -> MenuItem.Action(t, checked = v == current) { set(v) } }
