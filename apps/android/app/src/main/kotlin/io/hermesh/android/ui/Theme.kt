package io.hermesh.android.ui

import androidx.compose.foundation.isSystemInDarkTheme
import androidx.compose.foundation.text.selection.LocalTextSelectionColors
import androidx.compose.foundation.text.selection.TextSelectionColors
import androidx.compose.runtime.Composable
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.Immutable
import androidx.compose.runtime.compositionLocalOf
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import androidx.compose.runtime.staticCompositionLocalOf
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.text.TextStyle
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.LineHeightStyle
import androidx.compose.ui.unit.TextUnit
import androidx.compose.ui.unit.sp
import io.hermesh.android.AppPrefs

// The app's look, as iOS draws it: the system's colours (light and dark), its text styles at the default size, and
// the brand's accent. Compose's Material defaults are not used (docs/android-plan.md §3.1).

/**
 * The colours a page draws with: iOS's semantic colours, resolved for light or dark, as iOS 26 and 27 have them
 * (UIColor's, read on their simulators: red, orange, blue, purple and the separator changed in iOS 26).
 */
@Immutable
data class Palette(
    val dark: Boolean,
    val accent: Color,
    val label: Color,
    val secondaryLabel: Color,
    val tertiaryLabel: Color,
    val quaternaryLabel: Color,
    val background: Color,
    val secondaryBackground: Color,
    val tertiaryBackground: Color,
    val groupedBackground: Color,
    val secondaryGroupedBackground: Color,
    val tertiaryGroupedBackground: Color,
    val separator: Color,
    val opaqueSeparator: Color,
    val systemFill: Color,
    val secondaryFill: Color,
    val tertiaryFill: Color,
    val quaternaryFill: Color,
    val gray5: Color,
    val orange: Color,
    val red: Color,
    val green: Color,
    val blue: Color,
    val yellow: Color,
    val purple: Color,
    val indigo: Color,
    val gray: Color,
    // The session page's colours: the Mac app's tokens (app.css). See Components.swift's Palette.
    val fill: Color,
    val fill2: Color,
    val fill3: Color,
    val hairline: Color,
    val code: Color,
    val accentText: Color,
    val accentFill: Color,
    val accentFillActive: Color,
    val reply: Color,
    val mark: Color,
    val markLine: Color,
    val target: Color,
    val settledAnswer: Color,
    val settledAnswerBorder: Color,
    val settledAnswerShadow: Color,
    val pendingBubble: Color,
    val pendingBubbleBorder: Color,
) {
    /** The owner's messages: the brand's blue. */
    val bubble: Color get() = accent
    val bubbleText: Color get() = Color.White

    /** The text colour ("primary" in SwiftUI). */
    val primary: Color get() = label

    companion object {
        private fun rgba(r: Int, g: Int, b: Int, a: Float = 1f) = Color(r, g, b, (a * 255).toInt())
        private fun white(w: Float, a: Float) = Color(w, w, w, a)

        val Light = Palette(
            dark = false,
            accent = rgba(0x3D, 0x5B, 0xFF),
            label = Color.Black,
            secondaryLabel = rgba(60, 60, 67, 0.6f),
            tertiaryLabel = rgba(60, 60, 67, 0.3f),
            quaternaryLabel = rgba(60, 60, 67, 0.18f),
            background = Color.White,
            secondaryBackground = rgba(242, 242, 247),
            tertiaryBackground = Color.White,
            groupedBackground = rgba(242, 242, 247),
            secondaryGroupedBackground = Color.White,
            tertiaryGroupedBackground = rgba(242, 242, 247),
            separator = rgba(60, 60, 67, 0.12f),
            opaqueSeparator = rgba(198, 198, 200),
            systemFill = rgba(120, 120, 128, 0.2f),
            secondaryFill = rgba(120, 120, 128, 0.16f),
            tertiaryFill = rgba(118, 118, 128, 0.12f),
            quaternaryFill = rgba(116, 116, 128, 0.08f),
            gray5 = rgba(229, 229, 234),
            orange = rgba(255, 141, 40),
            red = rgba(255, 56, 60),
            green = rgba(52, 199, 89),
            blue = rgba(0, 136, 255),
            yellow = rgba(255, 204, 0),
            purple = rgba(203, 48, 224),
            indigo = rgba(97, 85, 245),
            gray = rgba(142, 142, 147),
            fill = Color.Black.copy(alpha = 0.045f),
            fill2 = Color.Black.copy(alpha = 0.075f),
            fill3 = Color.Black.copy(alpha = 0.12f),
            hairline = Color.Black.copy(alpha = 0.08f),
            code = rgba(0xf6, 0xf7, 0xfa),
            accentText = rgba(0x2d, 0x4a, 0xe6),
            accentFill = rgba(0x3d, 0x5b, 0xff, 0.10f),
            accentFillActive = rgba(0x3d, 0x5b, 0xff, 0.16f),
            reply = rgba(0xf4, 0xf4, 0xf7),
            mark = rgba(255, 186, 0, 0.16f),
            markLine = rgba(232, 160, 0, 0.85f),
            target = rgba(255, 196, 0, 0.22f),
            settledAnswer = white(1f, 0.92f),
            settledAnswerBorder = white(0f, 0.085f),
            settledAnswerShadow = white(0f, 0.03f),
            pendingBubble = white(0f, 0.045f),
            pendingBubbleBorder = white(0f, 0.09f),
        )

        val Dark = Palette(
            dark = true,
            accent = rgba(0x4A, 0x66, 0xFF),
            label = Color.White,
            secondaryLabel = rgba(235, 235, 245, 0.6f),
            tertiaryLabel = rgba(235, 235, 245, 0.3f),
            quaternaryLabel = rgba(235, 235, 245, 0.16f),
            background = Color.Black,
            secondaryBackground = rgba(28, 28, 30),
            tertiaryBackground = rgba(44, 44, 46),
            groupedBackground = Color.Black,
            secondaryGroupedBackground = rgba(28, 28, 30),
            tertiaryGroupedBackground = rgba(44, 44, 46),
            separator = rgba(84, 84, 88, 0.5f),
            opaqueSeparator = rgba(56, 56, 58),
            systemFill = rgba(120, 120, 128, 0.36f),
            secondaryFill = rgba(120, 120, 128, 0.32f),
            tertiaryFill = rgba(118, 118, 128, 0.24f),
            quaternaryFill = rgba(118, 118, 128, 0.18f),
            gray5 = rgba(44, 44, 46),
            orange = rgba(255, 146, 48),
            red = rgba(255, 66, 69),
            green = rgba(48, 209, 88),
            blue = rgba(0, 145, 255),
            yellow = rgba(255, 214, 0),
            purple = rgba(219, 52, 242),
            indigo = rgba(109, 124, 255),
            gray = rgba(142, 142, 147),
            fill = Color.White.copy(alpha = 0.045f),
            fill2 = Color.White.copy(alpha = 0.075f),
            fill3 = Color.White.copy(alpha = 0.12f),
            hairline = Color.White.copy(alpha = 0.08f),
            code = rgba(0x18, 0x18, 0x1b),
            accentText = rgba(0x8f, 0xa2, 0xff),
            accentFill = rgba(0x5b, 0x79, 0xff, 0.16f),
            accentFillActive = rgba(0x5b, 0x79, 0xff, 0.24f),
            reply = white(1f, 0.06f),
            mark = rgba(255, 196, 0, 0.14f),
            markLine = rgba(255, 196, 0, 0.75f),
            target = rgba(255, 196, 0, 0.16f),
            settledAnswer = white(1f, 0.055f),
            settledAnswerBorder = white(1f, 0.09f),
            settledAnswerShadow = Color.Transparent,
            pendingBubble = white(1f, 0.075f),
            pendingBubbleBorder = white(1f, 0.11f),
        )
    }
}

/**
 * iOS's text styles at the default text size (Large), in sp so they follow the system's font size as Dynamic Type
 * does. The system's own typeface stands in for SF Pro.
 */
@Immutable
object Type {
    private fun style(size: Float, line: Float, weight: FontWeight = FontWeight.Normal) = TextStyle(
        fontSize = size.sp,
        lineHeight = line.sp,
        fontWeight = weight,
        lineHeightStyle = LineHeightStyle(LineHeightStyle.Alignment.Center, LineHeightStyle.Trim.None),
    )

    val largeTitle = style(34f, 41f)
    val title = style(28f, 34f)
    val title2 = style(22f, 28f)
    val title3 = style(20f, 25f)
    val headline = style(17f, 22f, FontWeight.SemiBold)
    val body = style(17f, 22f)
    val callout = style(16f, 21f)
    val subheadline = style(15f, 20f)
    val footnote = style(13f, 18f)
    val caption = style(12f, 16f)
    val caption2 = style(11f, 13f)
}

fun TextStyle.weight(w: FontWeight) = copy(fontWeight = w)
val TextStyle.semibold get() = weight(FontWeight.SemiBold)
val TextStyle.medium get() = weight(FontWeight.Medium)
val TextStyle.bold get() = weight(FontWeight.Bold)
val TextStyle.monospaced get() = copy(fontFamily = FontFamily.Monospace)
/** Figures of one width (monospacedDigit). */
val TextStyle.monospacedDigits get() = copy(fontFeatureSettings = "tnum")
fun TextStyle.size(s: TextUnit) = copy(fontSize = s, lineHeight = (s.value * 1.2f).sp)

/** The palette in effect. */
val LocalPalette = staticCompositionLocalOf { Palette.Light }

/** The first run draws in ink (Ink.swift). */
val LocalInk = compositionLocalOf { false }

/** The text style in effect, as SwiftUI's font environment: Text without a style takes it. */
val LocalTextStyle = compositionLocalOf { Type.body }

/** The colour in effect for text and symbols without one of their own (SwiftUI's foregroundStyle). */
val LocalContentColor = compositionLocalOf { Color.Unspecified }

/** Shortcut to the palette in effect. */
val colors: Palette
    @Composable get() = LocalPalette.current

/** Light or dark, the system's ("system") or the owner's choice in Appearance: kept on this phone. */
object Appearance {
    private const val KEY = "appearance"
    var value by mutableStateOf(AppPrefs.string(KEY) ?: "system")
        private set

    fun set(v: String) {
        value = v
        AppPrefs.set(KEY, v)
    }
}

/**
 * The app's look. dark: forced dark (the first run is in ink, whatever the appearance), else the owner's choice or
 * the system's.
 */
@Composable
fun HermeshTheme(forceDark: Boolean = false, content: @Composable () -> Unit) {
    val system = isSystemInDarkTheme()
    val dark = forceDark || when (Appearance.value) {
        "light" -> false
        "dark" -> true
        else -> system
    }
    Themed(dark, content)
}

/** A part drawn light or dark, whatever the rest is (SwiftUI's colorScheme environment). */
@Composable
fun Themed(dark: Boolean, content: @Composable () -> Unit) {
    val p = if (dark) Palette.Dark else Palette.Light
    CompositionLocalProvider(
        LocalPalette provides p,
        LocalContentColor provides p.label,
        LocalTextSelectionColors provides TextSelectionColors(p.accent, p.accent.copy(alpha = 0.3f)),
        content = content,
    )
}
