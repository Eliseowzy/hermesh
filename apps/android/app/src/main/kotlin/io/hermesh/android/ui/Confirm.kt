package io.hermesh.android.ui

import androidx.activity.compose.BackHandler
import androidx.compose.animation.core.Animatable
import androidx.compose.animation.core.spring
import androidx.compose.foundation.Canvas
import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.interaction.MutableInteractionSource
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.shadow
import androidx.compose.ui.geometry.Rect
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.Path
import androidx.compose.ui.graphics.TransformOrigin
import androidx.compose.ui.layout.Layout
import androidx.compose.ui.layout.boundsInWindow
import androidx.compose.ui.layout.onGloballyPositioned
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.semantics.testTagsAsResourceId
import androidx.compose.ui.unit.Constraints
import androidx.compose.ui.unit.IntOffset
import androidx.compose.ui.unit.dp
import androidx.compose.ui.window.Popup
import androidx.compose.ui.window.PopupProperties

// A confirmation as iOS 26 shows confirmationDialog on an iPhone: a popover from the control that asked, not an alert
// in the middle of the screen.

/** Where a confirmation comes from: the control that asked for it, as laid out in the window. */
class ConfirmAnchor {
    var bounds by mutableStateOf(Rect.Zero)
}

/** Marks the control a confirmation comes from. */
fun Modifier.confirmAnchor(anchor: ConfirmAnchor): Modifier = onGloballyPositioned { anchor.bounds = it.boundsInWindow() }

/**
 * The popover: its title, what it means, and its actions stacked as pills, under the anchor (over it where there is
 * no room under) with an arrow at its middle. As wide as the anchor, at least 240. There is no Cancel button: a tap
 * outside, or going back, runs the cancel button's action.
 */
@Composable
internal fun ConfirmPopover(anchor: ConfirmAnchor, title: String, message: String?, dismiss: () -> Unit, buttons: List<AlertButton>) {
    val p = colors
    val cancel = { buttons.firstOrNull { it.role == AlertButton.Role.CANCEL }?.action?.invoke(); dismiss() }
    val grow = remember { Animatable(0f) }
    LaunchedEffect(Unit) { grow.animateTo(1f, spring(dampingRatio = 0.86f, stiffness = 700f)) }
    val density = LocalDensity.current
    val margin = with(density) { 12.dp.roundToPx() }
    val tip = with(density) { 10.dp.roundToPx() }
    val least = with(density) { 240.dp.roundToPx() }
    val inset = with(density) { 34.dp.roundToPx() }
    val fill = if (p.dark) Color(0xFF2C2C2E) else Color(0xFFF7F7F8)
    val shape = Rounded(34.dp)
    val a = anchor.bounds
    Popup(onDismissRequest = cancel, properties = PopupProperties(focusable = true, clippingEnabled = false), popupPositionProvider = WindowOrigin) {
        BackHandler(onBack = cancel)
        var below by remember { mutableStateOf(true) }
        // Its own window: its ids are named for the tests here too, as the activity's are.
        val tags = if (io.hermesh.android.BuildConfig.TEST_IDS) Modifier.semantics { testTagsAsResourceId = true } else Modifier
        Box(tags.fillMaxSize().clickable(remember { MutableInteractionSource() }, indication = null, onClick = cancel)) {
            Layout(content = {
                Column(
                    Modifier.shadow(24.dp, shape, ambientColor = Color.Black.copy(alpha = 0.2f), spotColor = Color.Black.copy(alpha = 0.2f))
                        .background(fill, shape).clickable(remember { MutableInteractionSource() }, indication = null) {}
                        .padding(start = 15.dp, end = 15.dp, top = 22.dp, bottom = 15.dp).testTag("confirm"),
                    verticalArrangement = Arrangement.spacedBy(9.dp),
                ) {
                    Column(Modifier.fillMaxWidth().padding(horizontal = 15.dp).padding(bottom = 14.dp), verticalArrangement = Arrangement.spacedBy(4.dp)) {
                        T(title, style = Type.headline)
                        if (!message.isNullOrEmpty()) T(message, style = Type.subheadline, color = p.secondaryLabel)
                    }
                    for (b in buttons) {
                        if (b.role == AlertButton.Role.CANCEL) continue
                        Box(
                            Modifier.fillMaxWidth().height(48.dp).background(p.tertiaryFill, Capsule).press(id = b.id, label = b.title) {
                                b.action()
                                dismiss()
                            },
                            contentAlignment = Alignment.Center,
                        ) {
                            T(b.title, style = Type.body, color = if (b.role == AlertButton.Role.DESTRUCTIVE) p.red else p.label, maxLines = 1)
                        }
                    }
                }
                Canvas(Modifier.size(24.dp, 10.dp)) {
                    val path = Path().apply {
                        if (below) {
                            moveTo(0f, size.height); lineTo(size.width / 2, 0f); lineTo(size.width, size.height)
                        } else {
                            moveTo(0f, 0f); lineTo(size.width / 2, size.height); lineTo(size.width, 0f)
                        }
                        close()
                    }
                    drawPath(path, fill)
                }
            }) { measurables, constraints ->
                val w = a.width.toInt().coerceAtLeast(least).coerceAtMost(constraints.maxWidth - 2 * margin)
                val card = measurables[0].measure(Constraints.fixedWidth(w).copy(maxHeight = constraints.maxHeight - 2 * margin - tip))
                val arrow = measurables[1].measure(Constraints())
                val under = a.bottom.toInt() + tip
                val isBelow = under + card.height <= constraints.maxHeight - margin || a.top.toInt() - tip - card.height < margin
                below = isBelow
                val y = if (isBelow) under.coerceAtMost((constraints.maxHeight - margin - card.height).coerceAtLeast(margin)) else a.top.toInt() - tip - card.height
                val x = (a.center.x.toInt() - w / 2).coerceIn(margin, (constraints.maxWidth - margin - w).coerceAtLeast(margin))
                val ax = (a.center.x.toInt() - arrow.width / 2).coerceIn(x + inset, (x + w - inset - arrow.width).coerceAtLeast(x + inset))
                layout(constraints.maxWidth, constraints.maxHeight) {
                    val origin = TransformOrigin((ax + arrow.width / 2f - x) / w, if (isBelow) 0f else 1f)
                    card.placeWithLayer(IntOffset(x, y)) {
                        scaleX = 0.6f + 0.4f * grow.value
                        scaleY = scaleX
                        alpha = grow.value.coerceIn(0f, 1f)
                        transformOrigin = origin
                    }
                    arrow.placeWithLayer(IntOffset(ax, if (isBelow) y - arrow.height + 1 else y + card.height - 1)) { alpha = grow.value.coerceIn(0f, 1f) }
                }
            }
        }
    }
}
