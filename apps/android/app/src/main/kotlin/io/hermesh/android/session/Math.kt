package io.hermesh.android.session

import android.graphics.Bitmap
import android.graphics.Canvas
import android.util.LruCache
import androidx.compose.foundation.Image
import androidx.compose.foundation.horizontalScroll
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.requiredSize
import androidx.compose.foundation.rememberScrollState
import androidx.compose.runtime.Composable
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.ColorFilter
import androidx.compose.ui.graphics.ImageBitmap
import androidx.compose.ui.graphics.asImageBitmap
import androidx.compose.ui.layout.layout
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.TextStyle
import androidx.compose.ui.unit.Density
import androidx.compose.ui.unit.dp
import com.agog.mathdisplay.MTFontManager
import com.agog.mathdisplay.parse.MTLineStyle
import com.agog.mathdisplay.parse.MTMathListBuilder
import com.agog.mathdisplay.parse.MTParseError
import com.agog.mathdisplay.parse.MTParseErrors
import com.agog.mathdisplay.render.MTTypesetter
import io.hermesh.android.HermeshApp
import io.hermesh.android.ui.LocalContentColor
import kotlin.math.ceil
import kotlin.math.max
import kotlin.math.roundToInt

/**
 * Math typeset on the phone as iOS's Math.swift sets it: AndroidMath (the Kotlin port of iosMath, as SwiftMath is the
 * Swift one), in Latin Modern, drawn once as a picture that takes the colour of the text around it.
 */
class MathPicture(
    val image: ImageBitmap,
    /** How far its baseline sits above its bottom edge, in pixels. */
    val baseline: Float
)

object MathSetter {
    private class Box(val picture: MathPicture?)

    private val kept = LruCache<String, Box>(300)

    /** The size math is set at beside text of a style, in pixels: a little over the text's, as on the Mac. */
    fun size(style: TextStyle, density: Density): Float = with(density) { (style.fontSize.value * fontScale * 1.05f).roundToInt() * this.density }

    /** The picture of some TeX, or null when it cannot be typeset; either way worked out once. */
    fun picture(tex: String, display: Boolean, size: Float): MathPicture? {
        val key = "${if (display) "d" else "t"}${size.roundToInt()}\u0000$tex"
        kept.get(key)?.let { return it.picture }
        val picture = runCatching { typeset(tex, display, size) }.getOrNull()
        kept.put(key, Box(picture))
        return picture
    }

    private fun typeset(tex: String, display: Boolean, size: Float): MathPicture? {
        MTFontManager.setContext(HermeshApp.instance)
        val font = MTFontManager.latinModernFontWithSize(size) ?: return null
        val error = MTParseError()
        val list = MTMathListBuilder.buildFromString(tex, error)
        if (list == null || error.errorcode != MTParseErrors.ErrorNone) return null
        val line = MTTypesetter.createLineForMathList(list, font, if (display) MTLineStyle.KMTLineStyleDisplay else MTLineStyle.KMTLineStyleText)
        // As the label sets it: centred, a short line standing in half a line's height.
        val height = max(line.ascent + line.descent, size / 2)
        val w = ceil(line.width).toInt()
        val h = ceil(height).toInt()
        if (w <= 0 || h <= 0) return null
        val baseline = (h - height) / 2 + line.descent
        val bitmap = Bitmap.createBitmap(w, h, Bitmap.Config.ARGB_8888)
        val canvas = Canvas(bitmap)
        line.textColor = android.graphics.Color.BLACK
        line.position.x = 0f
        line.position.y = baseline
        // The typesetter draws with its y axis up.
        canvas.translate(0f, h.toFloat())
        canvas.scale(1f, -1f)
        line.draw(canvas)
        return MathPicture(bitmap.asImageBitmap(), baseline)
    }
}

/** A picture of math in the colour given, as big as it is in pixels; its baseline where a text's would be. */
@Composable
fun MathImage(picture: MathPicture, color: Color, modifier: Modifier = Modifier) {
    val d = LocalDensity.current
    Image(
        picture.image, null,
        modifier.requiredSize(with(d) { picture.image.width.toDp() }, with(d) { picture.image.height.toDp() }),
        colorFilter = ColorFilter.tint(color),
    )
}

/** Math set apart from the text, as on the Mac: centred, scrolling sideways once wider than the page, and as its
 * source when it cannot be typeset. */
@Composable
fun MathBlock(tex: String, style: MarkdownStyle, modifier: Modifier = Modifier) {
    val density = LocalDensity.current
    val picture = MathSetter.picture(tex, true, MathSetter.size(style.font, density))
    if (picture == null) {
        FencedCode(tex, "latex", style.code, style.codeGround(io.hermesh.android.ui.colors), modifier)
        return
    }
    Box(
        modifier
            .fillMaxWidth()
            .padding(vertical = 6.dp)
            .semantics { contentDescription = tex }
            .testTag("math-block"),
        contentAlignment = Alignment.Center,
    ) {
        Box(Modifier.horizontalScroll(rememberScrollState())) {
            MathImage(picture, LocalContentColor.current)
        }
    }
}

/** Places a picture of inline math so that its baseline sits on the line's: what is under it hangs below. */
fun Modifier.mathBaseline(picture: MathPicture): Modifier = layout { m, c ->
    val p = m.measure(c.copy(minHeight = 0, maxHeight = androidx.compose.ui.unit.Constraints.Infinity))
    val above = (p.height - picture.baseline).roundToInt()
    layout(p.width, above) { p.place(0, 0) }
}
