package io.hermesh.android.ui

import androidx.compose.animation.animateColorAsState
import androidx.compose.animation.core.animateDpAsState
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.RowScope
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.offset
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.lazy.LazyListScope
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.remember
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.alpha
import androidx.compose.ui.draw.clip
import androidx.compose.ui.draw.drawWithContent
import androidx.compose.ui.draw.shadow
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.graphics.Brush
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.compositeOver
import androidx.compose.ui.layout.Layout
import androidx.compose.ui.layout.ParentDataModifier
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.role
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.semantics.stateDescription
import androidx.compose.ui.semantics.toggleableState
import androidx.compose.ui.state.ToggleableState
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.unit.Density
import androidx.compose.ui.unit.Dp
import androidx.compose.ui.unit.dp
import io.hermesh.kit.L

// Grouped lists as iOS draws them (List with .insetGrouped): sections of rows on rounded cards, a header over each
// and a footer under it, a hairline between rows from their text's leading edge.

/** A row's minimum height (iOS 26). */
val ROW_HEIGHT = 52.dp

/** The space either side of a section's card. */
val SECTION_MARGIN = 16.dp

/** A section of a grouped list, as one item of the lazy list it is in. */
fun LazyListScope.section(
    key: Any,
    header: String? = null,
    footer: String? = null,
    footerContent: (@Composable () -> Unit)? = null,
    card: Boolean = true,
    headerTrailing: (@Composable () -> Unit)? = null,
    rows: @Composable () -> Unit,
) {
    item(key = key) { Section(header, footer, footerContent, card = card, headerTrailing = headerTrailing, rows = rows) }
}

/** A section: its header (as iOS 26 draws one: headline, grey), its rows on a card (or bare, card false), and its footer. */
@Composable
fun Section(
    header: String? = null,
    footer: String? = null,
    footerContent: (@Composable () -> Unit)? = null,
    modifier: Modifier = Modifier,
    card: Boolean = true,
    headerTrailing: (@Composable () -> Unit)? = null,
    rows: @Composable () -> Unit,
) {
    Column(modifier.fillMaxWidth().padding(horizontal = SECTION_MARGIN).padding(top = if (header != null) 18.dp else 20.dp)) {
        if (header != null && headerTrailing != null) {
            // A header with a control at its end (an Add menu).
            Row(Modifier.fillMaxWidth().padding(start = 20.dp, end = 20.dp, bottom = 7.dp), verticalAlignment = Alignment.CenterVertically) {
                T(header, Modifier.weight(1f), style = Type.headline, color = colors.secondaryLabel)
                headerTrailing()
            }
        } else if (header != null) {
            T(header, Modifier.padding(start = 20.dp, end = 20.dp, bottom = 7.dp), style = Type.headline, color = colors.secondaryLabel)
        }
        if (card) GroupCard { rows() } else rows()
        if (footer != null || footerContent != null) {
            Box(Modifier.padding(start = 20.dp, end = 20.dp, top = 7.dp)) {
                Styled(Type.footnote, colors.secondaryLabel) {
                    if (footer != null) T(footer) else footerContent?.invoke()
                }
            }
        }
    }
}

/** Where a row's separator starts, from the card's leading edge (its text's leading edge). */
fun Modifier.separatorInset(inset: Dp): Modifier = this.then(SeparatorInset(inset))

/** No separator above this row. */
fun Modifier.noSeparator(): Modifier = this.then(SeparatorInset(null))

private class SeparatorInset(val inset: Dp?) : ParentDataModifier {
    override fun Density.modifyParentData(parentData: Any?) = this@SeparatorInset
}

/** Rows on a card, each but the first with a hairline above it. */
@Composable
fun GroupCard(modifier: Modifier = Modifier, content: @Composable () -> Unit) {
    val line = colors.separator
    // Where each row after the first starts, and the inset of its line, as last laid out.
    val lines = remember { mutableListOf<Pair<Float, Float?>>() }
    Layout(
        content,
        // Clipped to its corners, as an inset grouped list: a row swiped aside stays inside.
        modifier.fillMaxWidth().clip(Rounded(26.dp)).background(colors.secondaryGroupedBackground).drawWithContent {
            drawContent()
            val h = 0.5.dp.toPx()
            for ((y, inset) in lines) if (inset != null) drawRect(line, Offset(inset, y - h / 2), androidx.compose.ui.geometry.Size(size.width - inset, h))
        },
    ) { measurables, constraints ->
        val placeables = measurables.map { it.measure(constraints.copy(minHeight = 0)) }
        val height = placeables.sumOf { it.height }
        lines.clear()
        var y = 0
        placeables.forEachIndexed { i, p ->
            if (i > 0) {
                val data = measurables[i].parentData as? SeparatorInset
                lines += y.toFloat() to if (data != null && data.inset == null) null else (data?.inset ?: 20.dp).toPx()
            }
            y += p.height
        }
        layout(constraints.maxWidth, height) {
            var at = 0
            for (p in placeables) {
                p.place(0, at)
                at += p.height
            }
        }
    }
}

/** A row's frame: its minimum height, its padding, its content in a line. */
@Composable
fun ListRow(modifier: Modifier = Modifier, onClick: (() -> Unit)? = null, id: String? = null, enabled: Boolean = true, content: @Composable RowScope.() -> Unit) {
    Row(
        modifier.fillMaxWidth().heightIn(min = ROW_HEIGHT).then(if (onClick != null) Modifier.tap(enabled = enabled, id = id, pressedAlpha = 0.5f, onClick = onClick) else if (id != null) Modifier.testTag(id) else Modifier)
            .padding(horizontal = 20.dp, vertical = 11.dp),
        horizontalArrangement = Arrangement.spacedBy(12.dp),
        verticalAlignment = Alignment.CenterVertically,
        content = content,
    )
}

/** A label and its value, the value at the end (LabeledContent). */
@Composable
fun LabeledRow(label: String, value: String? = null, id: String? = null, valueContent: (@Composable () -> Unit)? = null) {
    ListRow(Modifier.semantics(mergeDescendants = true) {}, id = id) {
        T(label, style = Type.body)
        Spacer(Modifier.weight(1f))
        Styled(Type.body, colors.secondaryLabel) {
            if (value != null) T(value, align = TextAlign.End) else valueContent?.invoke()
        }
    }
}

/** A row that opens a page: its title, an optional value, and a chevron. */
@Composable
fun NavRow(
    title: String,
    modifier: Modifier = Modifier,
    value: String? = null,
    id: String? = null,
    subtitle: String? = null,
    enabled: Boolean = true,
    leading: (@Composable () -> Unit)? = null,
    valueContent: (@Composable () -> Unit)? = null,
    titleContent: (@Composable () -> Unit)? = null,
    spoken: String? = null,
    onClick: () -> Unit,
) {
    // Disabled, the row greys as a disabled NavigationLink does.
    ListRow(
        modifier.alpha(if (enabled) 1f else 0.45f).then(if (spoken != null) Modifier.semantics { stateDescription = spoken } else Modifier),
        onClick = onClick, id = id, enabled = enabled,
    ) {
        if (leading != null) leading()
        Column(Modifier.weight(1f)) {
            if (titleContent != null) {
                titleContent()
            } else {
                T(title, style = Type.body)
                if (subtitle != null) T(subtitle, style = Type.subheadline, color = colors.secondaryLabel)
            }
        }
        Styled(Type.body.copy(fontFeatureSettings = "tnum"), colors.secondaryLabel) {
            if (value != null) T(value, maxLines = 1) else valueContent?.invoke()
        }
        Sym("chevron.right", 14.dp, color = colors.tertiaryLabel)
    }
}

/** A row with a switch at its end. */
@Composable
fun ToggleRow(title: String, checked: Boolean, onChange: (Boolean) -> Unit, id: String? = null, subtitle: String? = null, enabled: Boolean = true) {
    ListRow(
        Modifier.semantics(mergeDescendants = true) {
            role = Role.Switch
            toggleableState = ToggleableState(checked)
        },
        onClick = { onChange(!checked) }, id = id, enabled = enabled,
    ) {
        Column(Modifier.weight(1f)) {
            T(title, style = Type.body, color = if (enabled) colors.label else colors.tertiaryLabel)
            if (subtitle != null) T(subtitle, style = Type.subheadline, color = colors.secondaryLabel)
        }
        Switch(checked, enabled)
    }
}

/** iOS's switch: a capsule that turns green, its knob sliding over. */
@Composable
fun Switch(checked: Boolean, enabled: Boolean = true) {
    val track by animateColorAsState(if (checked) colors.green else colors.secondaryFill.copy(alpha = 0.32f).compositeOverFill(), label = "track")
    val x by animateDpAsState(if (checked) 26.dp else 2.dp, label = "knob")
    Box(Modifier.size(64.dp, 28.dp).background(track.copy(alpha = if (enabled) track.alpha else track.alpha * 0.5f), Capsule)) {
        Box(Modifier.offset(x = x, y = 2.dp).size(36.dp, 24.dp).shadow(2.dp, Capsule).background(Color.White, Capsule))
    }
}

@Composable
private fun Color.compositeOverFill(): Color = if (colors.dark) Color(0xFF39393D) else Color(0xFFE9E9EA)

/** A row that does something: its title in the accent's colour (red when it destroys). */
@Composable
fun ButtonRow(
    title: String,
    id: String? = null,
    destructive: Boolean = false,
    enabled: Boolean = true,
    center: Boolean = false,
    symbol: String? = null,
    medium: Boolean = false,
    modifier: Modifier = Modifier,
    onClick: () -> Unit,
) {
    val color = when {
        !enabled -> colors.tertiaryLabel
        destructive -> colors.red
        else -> colors.accent
    }
    ListRow(modifier, onClick = onClick, id = id, enabled = enabled) {
        if (center) {
            // The symbol and the title centred together (a Label in a full-width frame).
            Row(Modifier.weight(1f), horizontalArrangement = Arrangement.spacedBy(8.dp, Alignment.CenterHorizontally), verticalAlignment = Alignment.CenterVertically) {
                if (symbol != null) Sym(symbol, 18.dp, color = color)
                T(title, style = if (medium) Type.body.medium else Type.body, color = color)
            }
        } else {
            if (symbol != null) Sym(symbol, 18.dp, color = color)
            T(title, Modifier.weight(1f), style = if (medium) Type.body.medium else Type.body, color = color)
        }
    }
}

/** A choice of a list: its title, a line under it, and a checkmark while chosen. */
@Composable
fun CheckRow(title: String, checked: Boolean, id: String? = null, subtitle: String? = null, enabled: Boolean = true, leading: (@Composable () -> Unit)? = null, onClick: () -> Unit) {
    ListRow(
        Modifier.alpha(if (enabled) 1f else 0.45f).semantics(mergeDescendants = true) { if (checked) stateDescription = L("Selected") },
        onClick = onClick, id = id, enabled = enabled,
    ) {
        if (leading != null) leading()
        Column(Modifier.weight(1f)) {
            T(title, style = Type.body)
            if (subtitle != null) T(subtitle, style = Type.caption.monospaced, color = colors.secondaryLabel)
        }
        if (checked) Sym("checkmark", 17.dp, color = colors.accent)
    }
}

/** A picker as a row: its title, the choice made, and the menu of choices (Picker in a List). */
@Composable
fun <V> PickerRow(title: String, choices: List<Pair<V, String>>, current: V, id: String? = null, enabled: Boolean = true, set: (V) -> Unit) {
    PullDownMenu({ pickerItems(null, choices, current, set) }) { open ->
        // Disabled, the row greys as a disabled Picker does.
        ListRow(Modifier.alpha(if (enabled) 1f else 0.45f), onClick = open, id = id, enabled = enabled) {
            // The title keeps its line; a long choice takes the rest and is cut short.
            T(title, style = Type.body, maxLines = 1)
            T(choices.firstOrNull { it.first == current }?.second ?: "", Modifier.weight(1f), style = Type.body, color = colors.secondaryLabel, maxLines = 1, align = TextAlign.End)
            Sym("chevron.up.chevron.down", 13.dp, color = colors.secondaryLabel)
        }
    }
}

/** Settings' coloured tile with a white symbol, leading a row (SettingsIcon). */
@Composable
fun SettingsIcon(symbol: String, color: Color) {
    Box(
        Modifier.size(29.dp).background(Brush.verticalGradient(listOf(color.copy(alpha = 0.85f).compositeOver(Color.White), color)), Rounded(7.dp)),
        contentAlignment = Alignment.Center,
    ) { Sym(symbol, 15.dp, color = Color.White) }
}

/** A coloured square with a symbol, leading a settings row. */
@Composable
fun RowIcon(symbol: String, tint: Color, size: Dp = 30.dp) {
    Box(Modifier.size(size).background(tint, Rounded(8.dp)), contentAlignment = Alignment.Center) { Sym(symbol, size * 0.6f, color = Color.White) }
}

/** A small circle mark (status dots in rows). */
@Composable
fun DotMark(color: Color, size: Dp = 8.dp, ring: Color? = null) {
    Box(Modifier.size(size).background(color, CircleShape).then(if (ring != null) Modifier.border(1.dp, ring, CircleShape) else Modifier))
}

/** Space at the end of a list. */
fun LazyListScope.listEnd(height: Dp = 24.dp) = item(key = "list-end") { Spacer(Modifier.heightIn(min = height).width(1.dp)) }
