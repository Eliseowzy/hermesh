package io.hermesh.android.ui

import androidx.compose.animation.core.animateFloatAsState
import androidx.compose.animation.core.spring
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.BoxWithConstraints
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxHeight
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.offset
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.selection.selectable
import androidx.compose.foundation.selection.selectableGroup
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.shadow
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.unit.dp

/**
 * A segmented picker (Picker with .segmented): the choices side by side in a capsule, the one chosen on a thumb that
 * slides to the next. overlay: drawn over each choice (a dot beside its title). Not enabled, as .disabled: the titles
 * grey and nothing is chosen.
 */
@Composable
fun <V> Segmented(
    choices: List<Pair<V, String>>,
    current: V,
    modifier: Modifier = Modifier,
    id: String? = null,
    enabled: Boolean = true,
    overlay: (@Composable (V) -> Unit)? = null,
    set: (V) -> Unit,
) {
    val p = colors
    val index = choices.indexOfFirst { it.first == current }.coerceAtLeast(0)
    val at by animateFloatAsState(index.toFloat(), spring(0.85f, 500f), label = "thumb")
    BoxWithConstraints(
        modifier.fillMaxWidth().height(36.dp).background(p.tertiaryFill, Capsule).padding(2.dp).selectableGroup()
            .then(if (id != null) Modifier.testTag(id) else Modifier),
    ) {
        val w = maxWidth / choices.size
        Box(
            Modifier.offset(x = w * at).width(w).fillMaxHeight()
                .shadow(if (p.dark) 0.dp else 3.dp, Capsule, ambientColor = Color.Black.copy(alpha = 0.12f), spotColor = Color.Black.copy(alpha = 0.12f))
                .background(if (p.dark) Color(0xFF636366) else Color.White, Capsule),
        )
        Row(Modifier.fillMaxWidth().fillMaxHeight()) {
            choices.forEachIndexed { i, (v, title) ->
                Box(
                    Modifier.weight(1f).fillMaxHeight().selectable(i == index, enabled, Role.Tab) { if (i != index) set(v) },
                    contentAlignment = Alignment.Center,
                ) {
                    T(
                        title, style = Type.subheadline.weight(if (i == index) FontWeight.SemiBold else FontWeight.Medium),
                        color = if (enabled) Color.Unspecified else p.tertiaryLabel, maxLines = 1, align = TextAlign.Center,
                    )
                    overlay?.invoke(v)
                }
            }
        }
    }
}
