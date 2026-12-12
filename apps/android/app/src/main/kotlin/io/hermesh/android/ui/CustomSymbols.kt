package io.hermesh.android.ui

import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.SolidColor
import androidx.compose.ui.graphics.StrokeCap
import androidx.compose.ui.graphics.StrokeJoin
import androidx.compose.ui.graphics.vector.ImageVector
import androidx.compose.ui.graphics.vector.path
import androidx.compose.ui.unit.dp

// The app's own glyphs, drawn as iOS draws them (DrawerView.swift): tinted like the symbols.

/** The three-line menu button: two full strokes and a shorter bottom one (sidebarMenuUIImage). */
val MenuGlyph: ImageVector = ImageVector.Builder("menu", 22.dp, 22.dp, 22f, 22f).path(
    stroke = SolidColor(Color.Black), strokeLineWidth = 1.8f, strokeLineCap = StrokeCap.Round,
) {
    moveTo(3.6f, 6.2f); lineTo(18.4f, 6.2f)
    moveTo(3.6f, 11f); lineTo(18.4f, 11f)
    moveTo(3.6f, 15.8f); lineTo(12.2f, 15.8f)
}.build()

/** Her's cat as an outline, for the menu (herCatUIImage). */
val HerCatGlyph: ImageVector = run {
    val k = 22f / 20f
    ImageVector.Builder("her-cat", 22.dp, 22.dp, 22f, 22f).path(
        stroke = SolidColor(Color.Black), strokeLineWidth = 1.65f * k, strokeLineCap = StrokeCap.Round, strokeLineJoin = StrokeJoin.Round,
    ) {
        moveTo(5.2f * k, 7.2f * k)
        lineTo(4.3f * k, 3.4f * k)
        lineTo(7.9f * k, 5.4f * k)
        quadTo(10f * k, 4.85f * k, 12.1f * k, 5.4f * k)
        lineTo(15.7f * k, 3.4f * k)
        lineTo(14.8f * k, 7.2f * k)
        quadTo(16.35f * k, 9.1f * k, 16.6f * k, 12f * k)
        curveTo(16.6f * k, 15.1f * k, 14f * k, 16.8f * k, 10f * k, 16.8f * k)
        curveTo(6f * k, 16.8f * k, 3.4f * k, 15.1f * k, 3.4f * k, 12f * k)
        quadTo(3.65f * k, 9.1f * k, 5.2f * k, 7.2f * k)
        close()
    }.path(fill = SolidColor(Color.Black)) {
        val r = 1.05f * k
        for (x in floatArrayOf(7.8f * k, 12.2f * k)) {
            val y = 11.3f * k
            moveTo(x - r, y)
            arcTo(r, r, 0f, isMoreThanHalf = true, isPositiveArc = true, x1 = x + r, y1 = y)
            arcTo(r, r, 0f, isMoreThanHalf = true, isPositiveArc = true, x1 = x - r, y1 = y)
            close()
        }
    }.build()
}
