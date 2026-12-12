package io.hermesh.android.ui

import androidx.compose.ui.graphics.Color
import androidx.compose.ui.text.AnnotatedString
import androidx.compose.ui.text.LinkAnnotation
import androidx.compose.ui.text.SpanStyle
import androidx.compose.ui.text.TextLinkStyles
import androidx.compose.ui.text.buildAnnotatedString
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.font.FontStyle
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.withLink
import androidx.compose.ui.text.withStyle

/**
 * A localized line's inline Markdown, as SwiftUI's Text renders a LocalizedStringKey: **bold**, *italic*, `code` and
 * [links](url). Nothing else is Markdown here (no blocks).
 */
fun inlineMarkdown(s: String, link: Color = Color.Unspecified): AnnotatedString = buildAnnotatedString {
    var i = 0
    while (i < s.length) {
        val c = s[i]
        fun closing(mark: String, from: Int): Int = s.indexOf(mark, from).takeIf { it > from } ?: -1
        when {
            s.startsWith("**", i) && closing("**", i + 2) > 0 -> {
                val end = closing("**", i + 2)
                withStyle(SpanStyle(fontWeight = FontWeight.SemiBold)) { append(s, i + 2, end) }
                i = end + 2
            }
            c == '`' && closing("`", i + 1) > 0 -> {
                val end = closing("`", i + 1)
                withStyle(SpanStyle(fontFamily = FontFamily.Monospace)) { append(s, i + 1, end) }
                i = end + 1
            }
            (c == '*' || c == '_') && closing(c.toString(), i + 1) > 0 && s.getOrNull(i + 1)?.isWhitespace() == false -> {
                val end = closing(c.toString(), i + 1)
                withStyle(SpanStyle(fontStyle = FontStyle.Italic)) { append(s, i + 1, end) }
                i = end + 1
            }
            c == '[' -> {
                val close = s.indexOf("](", i)
                val end = if (close > i) s.indexOf(')', close) else -1
                if (close > i && end > close) {
                    withLink(LinkAnnotation.Url(s.substring(close + 2, end), TextLinkStyles(SpanStyle(color = link)))) { append(s, i + 1, close) }
                    i = end + 1
                } else {
                    append(c)
                    i++
                }
            }
            else -> {
                append(c)
                i++
            }
        }
    }
}
