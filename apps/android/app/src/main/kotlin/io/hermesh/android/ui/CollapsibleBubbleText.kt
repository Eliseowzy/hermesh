package io.hermesh.android.ui

import androidx.compose.animation.animateContentSize
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.text.selection.DisableSelection
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.alpha
import androidx.compose.ui.draw.drawWithContent
import androidx.compose.ui.graphics.BlendMode
import androidx.compose.ui.graphics.Brush
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.CompositingStrategy
import androidx.compose.ui.graphics.graphicsLayer
import androidx.compose.ui.text.AnnotatedString
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import io.hermesh.kit.L

/** Maximum visible lines for a user message bubble before auto-collapsing. */
const val BUBBLE_MAX_LINES = 6

/**
 * User message text inside a bubble: automatically collapses messages taller than [BUBBLE_MAX_LINES]
 * rendered lines with a bottom fade mask and an inline Expand/Collapse toggle, while keeping the full
 * text available for copying and quoting.
 */
@Composable
fun CollapsibleBubbleText(
    text: AnnotatedString,
    color: Color,
    stateKey: String? = null,
    showAllAction: (() -> Unit)? = null,
    flash: String? = null,
    wrapText: @Composable (@Composable () -> Unit) -> Unit = { it() },
) {
    var expanded by rememberSaveable(stateKey) { mutableStateOf(false) }
    var overflows by remember(text.text) { mutableStateOf(false) }

    LaunchedEffect(flash, overflows) {
        if (flash != null && overflows && !expanded) expanded = true
    }

    val clamped = showAllAction != null || (overflows && !expanded)
    val textModifier = if (clamped) {
        Modifier
            .graphicsLayer(compositingStrategy = CompositingStrategy.Offscreen)
            .drawWithContent {
                drawContent()
                drawRect(
                    brush = Brush.verticalGradient(
                        0f to Color.Black,
                        0.68f to Color.Black,
                        1f to Color.Transparent,
                    ),
                    blendMode = BlendMode.DstIn,
                )
            }
    } else {
        Modifier
    }

    Column(Modifier.animateContentSize(), verticalArrangement = Arrangement.spacedBy(6.dp)) {
        wrapText {
            T(
                text = text,
                modifier = textModifier,
                style = Type.body.copy(lineHeight = 25.sp),
                color = color,
                maxLines = if (expanded && showAllAction == null) Int.MAX_VALUE else BUBBLE_MAX_LINES,
                overflow = TextOverflow.Clip,
                onLayout = { result ->
                    overflows = if (expanded && showAllAction == null) {
                        result.lineCount > BUBBLE_MAX_LINES
                    } else {
                        result.hasVisualOverflow || result.lineCount > BUBBLE_MAX_LINES
                    }
                },
            )
        }

        if (showAllAction != null) {
            DisableSelection {
                Row(
                    Modifier
                        .heightIn(min = 28.dp)
                        .tap(id = "her-show-all", onClick = showAllAction)
                        .alpha(0.86f),
                    horizontalArrangement = Arrangement.spacedBy(4.dp),
                    verticalAlignment = Alignment.CenterVertically,
                ) {
                    T(L("Show All"), style = Type.subheadline.semibold, color = color)
                    Sym("chevron.down", 13.dp, color = color)
                }
            }
        } else if (overflows) {
            DisableSelection {
                Row(
                    Modifier
                        .heightIn(min = 28.dp)
                        .tap(id = "bubble-fold-toggle") { expanded = !expanded }
                        .alpha(0.82f),
                    horizontalArrangement = Arrangement.spacedBy(4.dp),
                    verticalAlignment = Alignment.CenterVertically,
                ) {
                    T(if (expanded) L("Collapse") else L("Expand"), style = Type.subheadline.medium, color = color)
                    Sym(if (expanded) "chevron.up" else "chevron.down", 13.dp, color = color)
                }
            }
        }
    }
}
