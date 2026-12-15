package io.hermesh.android.ui

import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.padding
import androidx.compose.runtime.Composable
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.unit.dp

/** How a small button is drawn, as SwiftUI's button styles. */
enum class ButtonLook {
    /** .bordered: a grey capsule, the title in the tint. */
    BORDERED,

    /** .borderedProminent: a capsule of the tint, the title white. */
    PROMINENT,

    /** .glass: a capsule of glass, the title in the label colour. */
    GLASS,
}

/**
 * A small capsule button in a row (Resume, Update, Install…). tint: the accent unless given. small: a size down, as
 * .controlSize(.small) with a caption title (24 high, as iOS draws one).
 */
@Composable
fun SmallButton(
    title: String,
    modifier: Modifier = Modifier,
    look: ButtonLook = ButtonLook.BORDERED,
    tint: Color? = null,
    symbol: String? = null,
    enabled: Boolean = true,
    id: String? = null,
    small: Boolean = false,
    leading: (@Composable () -> Unit)? = null,
    onClick: () -> Unit,
) {
    val p = colors
    val t = tint ?: p.accent
    val fill = when (look) {
        ButtonLook.BORDERED -> if (tint != null) t.copy(alpha = 0.15f) else p.tertiaryFill
        ButtonLook.PROMINENT -> if (enabled) t else p.tertiaryFill
        ButtonLook.GLASS -> Color.Transparent
    }
    val ink = when {
        !enabled -> p.tertiaryLabel
        look == ButtonLook.PROMINENT -> Color.White
        look == ButtonLook.GLASS -> p.label
        else -> t
    }
    Row(
        modifier.height(if (small) 24.dp else 34.dp)
            .then(if (look == ButtonLook.GLASS) Modifier.glass(Capsule) else Modifier.background(fill, Capsule))
            .tap(enabled = enabled, id = id, label = title, onClick = onClick)
            .padding(horizontal = if (small) 10.dp else 14.dp),
        horizontalArrangement = Arrangement.spacedBy(5.dp, Alignment.CenterHorizontally),
        verticalAlignment = Alignment.CenterVertically,
    ) {
        leading?.invoke()
        if (symbol != null) Sym(symbol, 14.dp, color = ink)
        T(title, style = if (small) Type.caption.medium else Type.subheadline.medium, color = ink, maxLines = 1)
    }
}
