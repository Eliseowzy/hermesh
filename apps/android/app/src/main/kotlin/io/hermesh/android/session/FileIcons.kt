package io.hermesh.android.session

import androidx.compose.foundation.Canvas
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.runtime.Composable
import androidx.compose.ui.Modifier
import androidx.compose.ui.geometry.CornerRadius
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.geometry.Rect
import androidx.compose.ui.geometry.RoundRect
import androidx.compose.ui.graphics.BlendMode
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.Path
import androidx.compose.ui.graphics.StrokeCap
import androidx.compose.ui.graphics.StrokeJoin
import androidx.compose.ui.graphics.drawscope.DrawScope
import androidx.compose.ui.graphics.drawscope.Stroke
import androidx.compose.ui.graphics.drawscope.drawIntoCanvas
import androidx.compose.ui.unit.Dp
import androidx.compose.ui.unit.dp
import io.hermesh.android.ui.Sym
import io.hermesh.android.ui.colors
import io.hermesh.sessions.FileGlyph
import io.hermesh.sessions.FileTone
import io.hermesh.sessions.fileAppearance
import kotlin.math.abs
import kotlin.math.atan2
import kotlin.math.hypot
import kotlin.math.tan

// A port of SessionFileIcon (SessionFiles.swift): Scheme A's crisp 20×20 vector file and folder icons, in the
// OKLCH-balanced tones shared by the folder page, the tree and the side panel's tabs.

/** A tone's colour, light or dark. */
fun sessionFileToneColor(tone: FileTone, dark: Boolean): Color {
    val hex = when (tone) {
        FileTone.Folder -> if (dark) 0x6EA8FE else 0x356EE0
        FileTone.FolderTest -> if (dark) 0x56C8D8 else 0x0F8A9E
        FileTone.Cyan -> if (dark) 0x2BC0E4 else 0x0084A8
        FileTone.Blue -> if (dark) 0x5C9DFF else 0x2563EB
        FileTone.Orange -> if (dark) 0xF78C45 else 0xD4580F
        FileTone.Green -> if (dark) 0x45CF8E else 0x168350
        FileTone.Amber -> if (dark) 0xE8C14A else 0xB37D05
        FileTone.Purple -> if (dark) 0xB589F2 else 0x7C45C4
        FileTone.Doc -> if (dark) 0x79B8FF else 0x2D68C4
        FileTone.Red -> if (dark) 0xF06B72 else 0xCF343D
        FileTone.Slate -> if (dark) 0x8A93A6 else 0x646D80
    }
    return Color(0xFF000000 or hex.toLong())
}

/** A file's or folder's icon, by its name. */
@Composable
fun SessionFileIcon(name: String, isDir: Boolean = false, isOpen: Boolean = false, size: Dp = 18.dp, modifier: Modifier = Modifier) {
    val a = fileAppearance(name, isDir)
    val color = sessionFileToneColor(a.tone, colors.dark)
    if (a.glyph == FileGlyph.Swift) {
        Box(modifier.size(size)) { Sym("swift", size - size * 0.16f, Modifier.padding(size * 0.08f), color = color) }
        return
    }
    Canvas(modifier.size(size)) { drawFileGlyph(a.glyph, isOpen, color) }
}

/** A path drawn in the icon's 20-unit grid, scaled by k. */
private class GridPath(val k: Float) {
    val path = Path()
    private var cur = Offset.Zero

    fun move(x: Float, y: Float) {
        cur = Offset(x * k, y * k)
        path.moveTo(cur.x, cur.y)
    }

    fun line(x: Float, y: Float) {
        cur = Offset(x * k, y * k)
        path.lineTo(cur.x, cur.y)
    }

    fun quad(x: Float, y: Float, cx: Float, cy: Float) {
        path.quadraticTo(cx * k, cy * k, x * k, y * k)
        cur = Offset(x * k, y * k)
    }

    fun close() = path.close()

    /** CoreGraphics' addArc(tangent1End:tangent2End:radius:): a line to where the arc starts, then the arc. */
    fun arcTangent(x1: Float, y1: Float, x2: Float, y2: Float, r: Float) {
        val p0 = cur
        val p1 = Offset(x1 * k, y1 * k)
        val p2 = Offset(x2 * k, y2 * k)
        val rad = r * k
        val v1 = p0 - p1
        val v2 = p2 - p1
        val l1 = hypot(v1.x, v1.y)
        val l2 = hypot(v2.x, v2.y)
        if (l1 == 0f || l2 == 0f) {
            line(x1, y1)
            return
        }
        val u1 = v1 / l1
        val u2 = v2 / l2
        val cross = u1.x * u2.y - u1.y * u2.x
        if (abs(cross) < 1e-6f) {
            line(x1, y1)
            return
        }
        val angle = atan2(abs(cross), u1.x * u2.x + u1.y * u2.y) // between the two edges
        val dist = rad / tan(angle / 2)
        val t1 = p1 + u1 * dist
        val t2 = p1 + u2 * dist
        val bis = (u1 + u2).let { it / hypot(it.x, it.y) }
        val centerDist = hypot(dist, rad)
        val c = p1 + bis * centerDist
        path.lineTo(t1.x, t1.y)
        val a1 = Math.toDegrees(atan2((t1.y - c.y).toDouble(), (t1.x - c.x).toDouble())).toFloat()
        val a2 = Math.toDegrees(atan2((t2.y - c.y).toDouble(), (t2.x - c.x).toDouble())).toFloat()
        var sweep = a2 - a1
        while (sweep > 180f) sweep -= 360f
        while (sweep < -180f) sweep += 360f
        path.arcTo(Rect(c.x - rad, c.y - rad, c.x + rad, c.y + rad), a1, sweep, false)
        cur = t2
    }
}

private fun DrawScope.drawFileGlyph(glyph: FileGlyph, isOpen: Boolean, color: Color) {
    val k = size.minDimension / 20f
    fun gp(build: GridPath.() -> Unit) = GridPath(k).apply(build).path
    fun rect(x: Float, y: Float, w: Float, h: Float) = Rect(x * k, y * k, (x + w) * k, (y + h) * k)
    fun fill(p: Path, alpha: Float = 1f) = drawPath(p, color.copy(alpha = color.alpha * alpha))
    fun stroke(p: Path, width: Float = 1.65f) = drawPath(p, color, style = Stroke(width * k, cap = StrokeCap.Round, join = StrokeJoin.Round))
    fun oval(x: Float, y: Float, w: Float, h: Float) = Path().apply { addOval(rect(x, y, w, h)) }
    fun roundRect(x: Float, y: Float, w: Float, h: Float, r: Float) = Path().apply { addRoundRect(RoundRect(rect(x, y, w, h), CornerRadius(r * k))) }

    fun closedFolder() = gp {
        move(2.2f, 8.0f)
        arcTangent(2.2f, 3.3f, 5.0f, 3.3f, 2.1f)
        arcTangent(8.1f, 3.3f, 9.5f, 4.9f, 1.2f)
        arcTangent(9.9f, 5.2f, 12.2f, 5.2f, 1.0f)
        arcTangent(17.8f, 5.2f, 17.8f, 8.0f, 2.1f)
        arcTangent(17.8f, 16.6f, 15.0f, 16.6f, 2.1f)
        arcTangent(2.2f, 16.6f, 2.2f, 13.8f, 2.1f)
        close()
    }

    fun openFolder() {
        fill(
            gp {
                move(2.2f, 7.6f)
                arcTangent(2.2f, 3.3f, 5.0f, 3.3f, 2.0f)
                arcTangent(8.1f, 3.3f, 9.5f, 4.9f, 1.2f)
                arcTangent(9.9f, 5.2f, 12.2f, 5.2f, 1.0f)
                arcTangent(17.4f, 5.2f, 17.4f, 7.6f, 2.0f)
                line(17.4f, 8.2f)
                line(2.2f, 8.2f)
                close()
            },
            0.42f,
        )
        fill(
            gp {
                move(2.4f, 11.0f)
                arcTangent(1.7f, 7.6f, 5.0f, 7.6f, 1.5f)
                arcTangent(18.3f, 7.6f, 17.5f, 11.2f, 1.5f)
                arcTangent(16.9f, 16.6f, 14.0f, 16.6f, 1.9f)
                arcTangent(3.1f, 16.6f, 2.4f, 13.5f, 1.9f)
                close()
            },
        )
    }

    fun foldedSheet() = gp {
        move(4.0f, 8.0f)
        arcTangent(4.0f, 2.8f, 8.0f, 2.8f, 1.6f)
        line(11.4f, 2.8f)
        line(15.6f, 7.0f)
        arcTangent(15.6f, 17.2f, 12.0f, 17.2f, 1.6f)
        arcTangent(4.0f, 17.2f, 4.0f, 14.0f, 1.6f)
        close()
    }

    fun GridPath.fold() {
        move(11.2f, 3.0f)
        line(11.2f, 7.1f)
        line(15.3f, 7.1f)
    }

    /** Draws into a layer of its own, so what cuts out (destinationOut) cuts this glyph only. */
    fun layer(block: () -> Unit) = drawIntoCanvas { c ->
        c.saveLayer(Rect(Offset.Zero, size), androidx.compose.ui.graphics.Paint())
        block()
        c.restore()
    }

    when (glyph) {
        FileGlyph.Folder -> if (isOpen) openFolder() else fill(closedFolder())
        FileGlyph.FolderTest -> if (isOpen) {
            openFolder()
        } else {
            layer {
                fill(closedFolder())
                drawPath(
                    gp {
                        move(7.4f, 11.3f)
                        line(9.2f, 13.1f)
                        line(12.8f, 9.4f)
                    },
                    Color.Black, style = Stroke(1.65f * k, cap = StrokeCap.Round, join = StrokeJoin.Round), blendMode = BlendMode.DstOut,
                )
            }
        }
        FileGlyph.Go -> {
            stroke(
                gp {
                    move(6.8f, 6.5f); line(3.2f, 10f); line(6.8f, 13.5f)
                    move(13.2f, 6.5f); line(16.8f, 10f); line(13.2f, 13.5f)
                },
            )
            fill(oval(8.6f, 8.6f, 2.8f, 2.8f))
        }
        FileGlyph.Test -> stroke(
            gp {
                move(8.0f, 3.2f); line(12.0f, 3.2f)
                move(8.8f, 3.2f)
                line(8.8f, 7.3f)
                arcTangent(4.5f, 16.6f, 10.0f, 16.6f, 1.7f)
                arcTangent(15.5f, 16.6f, 11.2f, 7.3f, 1.7f)
                line(11.2f, 7.3f)
                line(11.2f, 3.2f)
                move(6.7f, 12.3f); line(13.3f, 12.3f)
            },
        )
        FileGlyph.Code -> stroke(
            gp {
                move(6.8f, 6.2f); line(3.0f, 10f); line(6.8f, 13.8f)
                move(13.2f, 6.2f); line(17.0f, 10f); line(13.2f, 13.8f)
                move(11.2f, 4.5f); line(8.8f, 15.5f)
            },
        )
        FileGlyph.Braces -> stroke(
            gp {
                move(7.4f, 4.0f)
                quad(5.3f, 6.1f, 5.3f, 4.0f)
                line(5.3f, 8.3f)
                quad(3.5f, 10.0f, 5.3f, 9.7f)
                quad(5.3f, 11.7f, 5.3f, 10.3f)
                line(5.3f, 13.9f)
                quad(7.4f, 16.0f, 5.3f, 16.0f)
                move(12.6f, 4.0f)
                quad(14.7f, 6.1f, 14.7f, 4.0f)
                line(14.7f, 8.3f)
                quad(16.5f, 10.0f, 14.7f, 9.7f)
                quad(14.7f, 11.7f, 14.7f, 10.3f)
                line(14.7f, 13.9f)
                quad(12.6f, 16.0f, 14.7f, 16.0f)
            },
        )
        FileGlyph.Sliders -> layer {
            stroke(gp { for (y in listOf(6f, 10f, 14f)) { move(4f, y); line(16f, y) } })
            val knobs = listOf(7.5f to 6f, 13f to 10f, 8.5f to 14f)
            for ((x, y) in knobs) drawPath(oval(x - 1.8f, y - 1.8f, 3.6f, 3.6f), Color.Black, blendMode = BlendMode.DstOut)
            for ((x, y) in knobs) stroke(oval(x - 1.7f, y - 1.7f, 3.4f, 3.4f))
        }
        FileGlyph.Markdown -> {
            stroke(roundRect(2.6f, 4.5f, 14.8f, 11.0f, 2.2f))
            stroke(
                gp {
                    move(5.6f, 12.6f); line(5.6f, 7.4f); line(7.8f, 10.1f); line(10.0f, 7.4f); line(10.0f, 12.6f)
                    move(13.8f, 7.5f); line(13.8f, 12.5f)
                    move(12.1f, 10.7f); line(13.8f, 12.5f); line(15.5f, 10.7f)
                },
                1.5f,
            )
        }
        FileGlyph.Page -> {
            stroke(oval(3.2f, 3.2f, 13.6f, 13.6f))
            stroke(oval(7.1f, 3.2f, 5.8f, 13.6f))
            stroke(gp { move(3.4f, 10f); line(16.6f, 10f) })
        }
        FileGlyph.Terminal -> {
            stroke(roundRect(2.8f, 4.0f, 14.4f, 12.0f, 2.4f))
            stroke(
                gp {
                    move(6.2f, 8.0f); line(8.6f, 10.1f); line(6.2f, 12.2f)
                    move(10.4f, 12.2f); line(13.6f, 12.2f)
                },
            )
        }
        FileGlyph.Cube -> {
            stroke(
                gp {
                    move(10.0f, 2.8f)
                    line(16.4f, 6.4f); line(16.4f, 13.6f)
                    line(10.0f, 17.2f); line(3.6f, 13.6f)
                    line(3.6f, 6.4f); close()
                },
            )
            stroke(
                gp {
                    move(3.6f, 6.4f); line(10.0f, 10.0f); line(16.4f, 6.4f)
                    move(10.0f, 10.0f); line(10.0f, 17.2f)
                },
            )
        }
        FileGlyph.Lock -> {
            stroke(roundRect(4.5f, 9.0f, 11.0f, 7.5f, 2.0f))
            val shackle = gp {
                move(7.0f, 9.0f)
                line(7.0f, 6.6f)
            }
            shackle.arcTo(rect(7.0f, 3.6f, 6.0f, 6.0f), 180f, 180f, false)
            shackle.lineTo(13.0f * k, 9.0f * k)
            stroke(shackle)
        }
        FileGlyph.Git -> {
            stroke(oval(4.4f, 3.7f, 3.6f, 3.6f))
            stroke(oval(4.4f, 12.7f, 3.6f, 3.6f))
            stroke(oval(12.0f, 6.7f, 3.6f, 3.6f))
            stroke(
                gp {
                    move(6.2f, 7.3f); line(6.2f, 12.7f)
                    move(13.8f, 10.3f)
                    quad(6.2f, 13.1f, 13.6f, 13.1f)
                },
            )
        }
        FileGlyph.Image -> {
            stroke(roundRect(3.0f, 3.8f, 14.0f, 12.4f, 2.3f))
            fill(oval(6.1f, 6.5f, 2.6f, 2.6f))
            stroke(
                gp {
                    move(4.2f, 14.5f); line(8.4f, 10.4f); line(11.4f, 13.3f)
                    line(13.6f, 11.3f); line(16.0f, 14.5f)
                },
            )
        }
        FileGlyph.Pdf -> {
            stroke(foldedSheet())
            stroke(
                gp {
                    fold()
                    move(6.8f, 10.2f); line(9.8f, 10.2f)
                    move(6.8f, 12.8f); line(13.0f, 12.8f)
                },
            )
        }
        FileGlyph.Doc, FileGlyph.Swift -> {
            stroke(foldedSheet())
            stroke(gp { fold() })
        }
    }
}
