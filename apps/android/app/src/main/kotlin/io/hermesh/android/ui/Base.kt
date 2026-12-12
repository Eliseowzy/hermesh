package io.hermesh.android.ui

import androidx.compose.animation.core.animateFloatAsState
import androidx.compose.animation.core.tween
import androidx.compose.foundation.Image
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.clickable
import androidx.compose.foundation.interaction.MutableInteractionSource
import androidx.compose.foundation.interaction.collectIsPressedAsState
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.text.BasicText
import androidx.compose.foundation.text.InlineTextContent
import androidx.compose.runtime.Composable
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.getValue
import androidx.compose.runtime.remember
import androidx.compose.ui.Modifier
import androidx.compose.ui.composed
import androidx.compose.ui.draw.alpha
import androidx.compose.ui.draw.scale
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.ColorFilter
import androidx.compose.ui.graphics.Shape
import androidx.compose.ui.graphics.vector.rememberVectorPainter
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.AnnotatedString
import androidx.compose.ui.text.TextLayoutResult
import androidx.compose.ui.text.TextStyle
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.Dp
import androidx.compose.ui.unit.dp

// The small pieces every page is built of: text and symbols that take the style and colour in effect (as SwiftUI's
// Text and Image do), presses that dim or shrink as iOS buttons do (no ripple), the continuous corners iOS draws.

/** Text in the style and colour in effect unless given (SwiftUI's Text). */
@Composable
fun T(
    text: String,
    modifier: Modifier = Modifier,
    style: TextStyle = LocalTextStyle.current,
    color: Color = Color.Unspecified,
    maxLines: Int = Int.MAX_VALUE,
    align: TextAlign? = null,
    overflow: TextOverflow = TextOverflow.Ellipsis,
    onLayout: ((TextLayoutResult) -> Unit)? = null,
) {
    val c = color.takeOrElse { style.color.takeOrElse { LocalContentColor.current } }
    BasicText(
        text,
        modifier,
        style = style.copy(color = c, textAlign = align ?: style.textAlign),
        maxLines = maxLines,
        overflow = overflow,
        onTextLayout = onLayout,
    )
}

/** Styled text (links, bold runs, inline symbols). */
@Composable
fun T(
    text: AnnotatedString,
    modifier: Modifier = Modifier,
    style: TextStyle = LocalTextStyle.current,
    color: Color = Color.Unspecified,
    maxLines: Int = Int.MAX_VALUE,
    align: TextAlign? = null,
    overflow: TextOverflow = TextOverflow.Ellipsis,
    inline: Map<String, InlineTextContent> = emptyMap(),
    onLayout: ((TextLayoutResult) -> Unit)? = null,
) {
    val c = color.takeOrElse { style.color.takeOrElse { LocalContentColor.current } }
    BasicText(
        text,
        modifier,
        style = style.copy(color = c, textAlign = align ?: style.textAlign),
        maxLines = maxLines,
        overflow = overflow,
        inlineContent = inline,
        onTextLayout = onLayout,
    )
}

private inline fun Color.takeOrElse(block: () -> Color) = if (this != Color.Unspecified) this else block()

/** What a part shows in: its text style and colour (SwiftUI's .font and .foregroundStyle on a container). */
@Composable
fun Styled(style: TextStyle? = null, color: Color? = null, content: @Composable () -> Unit) {
    CompositionLocalProvider(
        LocalTextStyle provides (style ?: LocalTextStyle.current),
        LocalContentColor provides (color ?: LocalContentColor.current),
        content = content,
    )
}

/** A symbol by its iOS name, in the colour in effect unless given. */
@Composable
fun Sym(name: String, size: Dp = 17.dp, modifier: Modifier = Modifier, color: Color = Color.Unspecified, label: String? = null) {
    val c = color.takeOrElse { LocalContentColor.current }
    Image(
        rememberVectorPainter(Symbols[name]),
        contentDescription = label,
        modifier = modifier.size(size),
        colorFilter = ColorFilter.tint(c),
    )
}

/** iOS's continuous rounded rectangle (the squircle), near enough: Compose's rounded corners. */
@Suppress("ktlint:standard:function-naming", "FunctionNaming") // as iOS names it
fun Rounded(radius: Dp): Shape = RoundedCornerShape(radius)

val Capsule: Shape = RoundedCornerShape(percent = 50)

/**
 * A tap, as a plain iOS button takes it: no ripple, the content dimmed while held. role and label for TalkBack;
 * id is the iOS accessibility identifier, kept as the test tag so UI tests find the same names.
 */
fun Modifier.tap(
    enabled: Boolean = true,
    id: String? = null,
    label: String? = null,
    pressedAlpha: Float = 0.55f,
    onClick: () -> Unit,
): Modifier = composed {
    val source = remember { MutableInteractionSource() }
    val pressed by source.collectIsPressedAsState()
    this
        .then(if (id != null) Modifier.testTag(id) else Modifier)
        .then(if (label != null) Modifier.semantics { contentDescription = label } else Modifier)
        .clickable(source, indication = null, enabled = enabled, role = Role.Button, onClick = onClick)
        .alpha(if (pressed) pressedAlpha else 1f)
}

/** A press in ink and on the larger buttons: a little smaller while held (InkPress). */
fun Modifier.press(enabled: Boolean = true, id: String? = null, label: String? = null, onClick: () -> Unit): Modifier = composed {
    val source = remember { MutableInteractionSource() }
    val pressed by source.collectIsPressedAsState()
    val s by animateFloatAsState(if (pressed) 0.98f else 1f, tween(150), label = "press")
    this
        .then(if (id != null) Modifier.testTag(id) else Modifier)
        .then(if (label != null) Modifier.semantics { contentDescription = label } else Modifier)
        .scale(s)
        .clickable(source, indication = null, enabled = enabled, role = Role.Button, onClick = onClick)
}

/** The iOS accessibility identifier, as the test tag. */
fun Modifier.id(id: String): Modifier = testTag(id)

/** A thin line across, as SwiftUI's Divider: inset from the leading edge. */
@Composable
fun Divider(modifier: Modifier = Modifier, inset: Dp = 0.dp, color: Color = colors.separator) {
    Box(modifier.padding(start = inset).fillMaxWidth().height(0.5.dp).background(color))
}

/** A fill with a hairline round it (the translucent surface that stands in for iOS's glass, docs/android-plan.md §9.2). */
fun Modifier.glass(shape: Shape, fill: Color, line: Color): Modifier = background(fill, shape).border(0.5.dp, line, shape)

/** The glass the current palette has. */
@Composable
fun Modifier.glass(shape: Shape = Capsule): Modifier {
    val p = colors
    return glass(
        shape,
        if (p.dark) Color(0xFF2A2A2E).copy(alpha = 0.92f) else Color.White.copy(alpha = 0.92f),
        if (p.dark) Color.White.copy(alpha = 0.12f) else Color.Black.copy(alpha = 0.08f),
    )
}

/** The system's Remove Animations (iOS's Reduce Motion): animator durations set to nothing. */
val reduceMotion: Boolean
    @Composable get() {
        val context = androidx.compose.ui.platform.LocalContext.current
        return remember(context) {
            android.provider.Settings.Global.getFloat(context.contentResolver, android.provider.Settings.Global.ANIMATOR_DURATION_SCALE, 1f) == 0f
        }
    }
