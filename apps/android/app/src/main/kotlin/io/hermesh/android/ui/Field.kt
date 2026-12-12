package io.hermesh.android.ui

import androidx.compose.foundation.ExperimentalFoundationApi
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.WindowInsets
import androidx.compose.foundation.layout.ime
import androidx.compose.foundation.relocation.BringIntoViewRequester
import androidx.compose.foundation.relocation.bringIntoViewRequester
import androidx.compose.foundation.text.BasicTextField
import androidx.compose.foundation.text.KeyboardActions
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.runtime.snapshotFlow
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.focus.FocusRequester
import androidx.compose.ui.focus.focusRequester
import androidx.compose.ui.focus.onFocusChanged
import androidx.compose.ui.graphics.SolidColor
import androidx.compose.ui.layout.onSizeChanged
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.text.TextStyle
import androidx.compose.ui.text.input.ImeAction
import androidx.compose.ui.text.input.KeyboardCapitalization
import androidx.compose.ui.text.input.KeyboardType
import androidx.compose.ui.text.input.PasswordVisualTransformation
import androidx.compose.ui.text.input.VisualTransformation
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.unit.dp
import kotlinx.coroutines.delay
import kotlinx.coroutines.flow.collectLatest

/**
 * A line of text to type (SwiftUI's TextField): the placeholder in the tertiary colour while empty, the style and colour
 * in effect. url: a URL keyboard without capitals or corrections; capitals: every letter a capital (codes); secure: dots
 * in place of what is typed (SecureField).
 */
@OptIn(ExperimentalFoundationApi::class)
@Composable
fun Field(
    value: String,
    onChange: (String) -> Unit,
    placeholder: String,
    modifier: Modifier = Modifier,
    style: TextStyle = LocalTextStyle.current,
    id: String? = null,
    keyboard: KeyboardType = KeyboardType.Text,
    capitals: Boolean = false,
    corrections: Boolean = true,
    focus: FocusRequester? = null,
    done: (() -> Unit)? = null,
    secure: Boolean = false,
    enabled: Boolean = true,
) {
    val p = colors
    val color = LocalContentColor.current.takeIf { it != androidx.compose.ui.graphics.Color.Unspecified } ?: p.label
    // In sight once the keyboard is up, as iOS scrolls a list to what is typed into.
    val inView = remember { BringIntoViewRequester() }
    var focused by remember { mutableStateOf(false) }
    var size by remember { mutableStateOf(androidx.compose.ui.unit.IntSize.Zero) }
    val ime = WindowInsets.ime
    val density = LocalDensity.current
    LaunchedEffect(focused) {
        if (focused) snapshotFlow { ime.getBottom(density) }.collectLatest {
            delay(60)
            // With the row's room around it, as a list shows the whole row.
            val m = with(density) { 14.dp.toPx() }
            inView.bringIntoView(androidx.compose.ui.geometry.Rect(0f, -m, size.width.toFloat(), size.height + m))
        }
    }
    BasicTextField(
        value,
        onChange,
        modifier
            .bringIntoViewRequester(inView)
            .onSizeChanged { size = it }
            .onFocusChanged { focused = it.isFocused }
            .then(if (focus != null) Modifier.focusRequester(focus) else Modifier)
            .then(if (id != null) Modifier.testTag(id) else Modifier),
        enabled = enabled,
        textStyle = style.copy(color = if (enabled) color else p.tertiaryLabel),
        singleLine = true,
        cursorBrush = SolidColor(p.accent),
        keyboardOptions = KeyboardOptions(
            capitalization = if (capitals) KeyboardCapitalization.Characters else KeyboardCapitalization.None,
            autoCorrectEnabled = corrections,
            keyboardType = if (secure) KeyboardType.Password else keyboard,
            // Return submits (submitLabel(.done) with onSubmit), the hardware key too.
            imeAction = if (done != null) ImeAction.Done else ImeAction.Default,
        ),
        visualTransformation = if (secure) PasswordVisualTransformation('•') else VisualTransformation.None,
        keyboardActions = KeyboardActions(onDone = { done?.invoke() }, onGo = { done?.invoke() }),
        decorationBox = { inner ->
            Box(contentAlignment = if (style.textAlign == TextAlign.End) Alignment.CenterEnd else Alignment.CenterStart) {
                if (value.isEmpty()) T(placeholder, style = style, color = p.tertiaryLabel, maxLines = 1)
                inner()
            }
        },
    )
}
