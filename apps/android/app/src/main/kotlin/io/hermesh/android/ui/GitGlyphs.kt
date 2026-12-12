package io.hermesh.android.ui

import androidx.compose.foundation.Canvas
import androidx.compose.foundation.layout.size
import androidx.compose.runtime.Composable
import androidx.compose.ui.Modifier
import androidx.compose.ui.geometry.CornerRadius
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.geometry.Rect
import androidx.compose.ui.geometry.RoundRect
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.Path
import androidx.compose.ui.graphics.StrokeCap
import androidx.compose.ui.graphics.StrokeJoin
import androidx.compose.ui.graphics.drawscope.Stroke
import androidx.compose.ui.unit.Dp
import androidx.compose.ui.unit.dp

// Repository glyphs on the desktop's 16×16 grid (SessionsView.swift, apps/desktop/src/renderer/src/icons.tsx), and
// their colours.

object GitPalette {
    fun pushed(dark: Boolean) = if (dark) Color(0xFF70A365) else Color(0xFF2F7D4A)
    fun merged(dark: Boolean) = if (dark) Color(0xFF907EC0) else Color(0xFF6E59A5)
    fun unpushed(dark: Boolean) = if (dark) Color(0xFF749AC9) else Color(0xFF3B6EA8)
    fun dirty(dark: Boolean) = if (dark) Color(0xFFC09854) else Color(0xFF9E6722)
    fun deletion(dark: Boolean) = if (dark) Color(0xFFDC848A) else Color(0xFF9F323B)
}

enum class GitGlyph { PUSHED, MERGED, UNPUSHED, DIRTY, BRANCH, COMMIT, CHECK }

/** A glyph stroked in a colour; DIRTY also fills its dot. */
@Composable
fun GitIcon(glyph: GitGlyph, color: Color, size: Dp = 15.dp, lineWidth: Float = 1.35f, modifier: Modifier = Modifier) {
    Canvas(modifier.size(size)) {
        val k = this.size.minDimension / 16f
        val path = Path()
        fun circle(cx: Float, cy: Float, r: Float) = path.addOval(Rect(Offset((cx - r) * k, (cy - r) * k), androidx.compose.ui.geometry.Size(2 * r * k, 2 * r * k)))
        fun m(x: Float, y: Float) = path.moveTo(x * k, y * k)
        fun l(x: Float, y: Float) = path.lineTo(x * k, y * k)
        fun c(x1: Float, y1: Float, x2: Float, y2: Float, x: Float, y: Float) = path.cubicTo(x1 * k, y1 * k, x2 * k, y2 * k, x * k, y * k)
        when (glyph) {
            GitGlyph.PUSHED -> {
                circle(4.5f, 3.8f, 1.55f); circle(4.5f, 12.2f, 1.55f); circle(11.5f, 12.2f, 1.55f)
                m(4.5f, 5.4f); l(4.5f, 10.6f)
                m(11.5f, 10.6f); l(11.5f, 5.6f); c(11.5f, 4.5f, 10.6f, 3.8f, 9.5f, 3.8f); l(8f, 3.8f)
                m(9.5f, 2.2f); l(7.8f, 3.8f); l(9.5f, 5.4f)
            }
            GitGlyph.MERGED -> {
                circle(4.5f, 3.8f, 1.55f); circle(4.5f, 12.2f, 1.55f); circle(11.8f, 8.8f, 1.55f)
                m(4.5f, 5.4f); l(4.5f, 10.6f)
                m(4.5f, 5.4f); c(4.5f, 7.9f, 6.9f, 8.8f, 10.2f, 8.8f)
            }
            GitGlyph.UNPUSHED -> {
                circle(8f, 11.6f, 1.75f)
                m(3.2f, 11.6f); l(6.2f, 11.6f)
                m(9.8f, 11.6f); l(12.8f, 11.6f)
                m(8f, 8.2f); l(8f, 2.6f)
                m(5.5f, 5.1f); l(8f, 2.6f); l(10.5f, 5.1f)
            }
            GitGlyph.DIRTY -> {
                path.addRoundRect(RoundRect(Rect(2.4f * k, 2.4f * k, 13.6f * k, 13.6f * k), CornerRadius(2.4f * k)))
                drawCircle(color, this.size.minDimension * (4.2f / 16f) / 2, center)
            }
            GitGlyph.BRANCH -> {
                circle(4.8f, 3.8f, 1.5f); circle(4.8f, 12.2f, 1.5f); circle(11.2f, 5.4f, 1.5f)
                m(4.8f, 5.3f); l(4.8f, 10.7f)
                m(11.2f, 6.9f); c(11.2f, 9.3f, 9f, 9.9f, 4.8f, 10.6f)
            }
            GitGlyph.COMMIT -> {
                circle(8f, 8f, 2.3f)
                m(1.8f, 8f); l(5.7f, 8f)
                m(10.3f, 8f); l(14.2f, 8f)
            }
            GitGlyph.CHECK -> {
                m(3.4f, 8.4f); l(6.4f, 11.4f); l(12.6f, 4.6f)
            }
        }
        drawPath(path, color, style = Stroke(lineWidth.dp.toPx(), cap = StrokeCap.Round, join = StrokeJoin.Round))
    }
}
