package io.hermesh.android.ui

import androidx.compose.foundation.Canvas
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.offset
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.runtime.Composable
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.drawWithContent
import androidx.compose.ui.draw.shadow
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.geometry.Size
import androidx.compose.ui.graphics.BlendMode
import androidx.compose.ui.graphics.Brush
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.CompositingStrategy
import androidx.compose.ui.graphics.Path
import androidx.compose.ui.graphics.StrokeCap
import androidx.compose.ui.graphics.drawscope.Stroke
import androidx.compose.ui.graphics.drawscope.rotate
import androidx.compose.ui.graphics.drawscope.translate
import androidx.compose.ui.graphics.graphicsLayer
import androidx.compose.ui.unit.Dp
import androidx.compose.ui.unit.dp
import hermesh.local.v1.Local
import io.hermesh.android.AppModel
import io.hermesh.android.LocalModel
import io.hermesh.kit.L
import io.hermesh.sessions.EnvironmentConnectionState
import io.hermesh.sessions.MachineVisualKind
import io.hermesh.sessions.environmentConnectionState
import io.hermesh.sessions.machineVisualKind
import java.time.Duration
import java.time.Instant
import kotlin.math.PI
import kotlin.math.cos
import kotlin.math.max
import kotlin.math.sin

// The environment badge (EnvironmentBadge.swift): a machine's hardware as artwork, lit while it is reachable, and its
// connection state as a dot cut into its bottom-trailing corner.

/** The connection state of a machine, as every page shows it. */
fun AppModel.environmentState(m: Local.Machine?): EnvironmentConnectionState =
    environmentConnectionState(m, networkOffline = networkKind == "offline", relayConnecting = !watched || !status.relayConnected)

/** The state in words, for TalkBack. */
fun AppModel.environmentSpokenState(m: Local.Machine?): String = when (environmentState(m)) {
    EnvironmentConnectionState.Online, EnvironmentConnectionState.Slow -> L("Online")
    EnvironmentConnectionState.Connecting -> {
        val reconnecting = status.relayHealth.retryCount > 0 ||
            (relayDownSince?.let { Duration.between(it, Instant.now()).seconds > 10 } ?: false) ||
            (m?.hasTunnel() == true && m.tunnel.phase == "retrying")
        if (reconnecting) L("Reconnecting") else L("Connecting…")
    }
    EnvironmentConnectionState.Paused -> L("Paused")
    EnvironmentConnectionState.Unreachable -> L("Unreachable")
    EnvironmentConnectionState.Offline -> L("Offline")
}

/** The badge's sizes: compact (headers), rows of menus, settings rows, and an environment's own page. */
enum class BadgeSize(val box: Float, val bareBox: Float, val art: Float, val radius: Float, val dot: Float, val ring: Float, val tiledOffset: Float, val bareOffset: Float) {
    SM(19f, 16f, 15f, 5.5f, 5f, 1.15f, 2f, 1.5f),
    MD(23f, 20f, 17f, 6.5f, 6f, 1.3f, 2.5f, 1.8f),
    LG(30f, 24f, 21.5f, 8.5f, 7f, 1.45f, 2.8f, 2f),
    HERO(68f, 56f, 46f, 18f, 8f, 1.8f, 3.2f, 2.4f),
}

@Composable
fun EnvironmentBadge(machine: Local.Machine?, size: BadgeSize = BadgeSize.MD, tiled: Boolean = false, showDot: Boolean = true, state: EnvironmentConnectionState? = null, paused: Boolean = false) {
    val model = LocalModel.current
    val st = state ?: model.environmentState(machine)
    val lit = st.isLit
    val dark = colors.dark
    val dim = (if (tiled) size.box else size.bareBox).dp
    val shape = Rounded(size.radius.dp)
    val off = (if (tiled) size.tiledOffset else size.bareOffset).dp
    val cut = size.dot + size.ring * 2
    Box(Modifier.size(dim)) {
        Box(
            Modifier.size(dim).graphicsLayer { compositingStrategy = CompositingStrategy.Offscreen }.drawWithContent {
                drawContent()
                if (showDot) {
                    // The dot's ring cut out of the art, so it stands clear on any ground.
                    val c = Offset(this.size.width - size.dot.dp.toPx() / 2 + off.toPx(), this.size.height - size.dot.dp.toPx() / 2 + off.toPx())
                    drawCircle(Color.Black, cut.dp.toPx() / 2, c, blendMode = BlendMode.DstOut)
                }
            },
            contentAlignment = Alignment.Center,
        ) {
            if (tiled) {
                val m = if (lit) {
                    Modifier.shadow(1.8.dp, shape, ambientColor = Color.Black.copy(alpha = if (dark) 0.28f else 0.06f))
                        .background(Brush.verticalGradient(if (dark) listOf(Color.White.copy(alpha = 0.13f), Color.White.copy(alpha = 0.05f)) else listOf(Color.White, Color(0.93f, 0.95f, 0.98f))), shape)
                        .border(0.65.dp, if (dark) Color.White.copy(alpha = 0.14f) else Color.Black.copy(alpha = 0.11f), shape)
                } else {
                    Modifier.background(if (dark) Color.Black.copy(alpha = 0.3f) else Color.Black.copy(alpha = 0.048f), shape)
                        .border(0.6.dp, if (dark) Color.White.copy(alpha = 0.05f) else Color.Black.copy(alpha = 0.065f), shape)
                }
                Box(Modifier.size(dim).then(m))
            }
            DeviceArt(machineVisualKind(machine), lit, size.art.dp, Modifier.graphicsLayer { alpha = if (st.isStandby) 0.88f else 1f })
        }
        if (showDot) {
            Box(Modifier.align(Alignment.BottomEnd).offset(off, off).size(size.dot.dp), contentAlignment = Alignment.Center) {
                EnvironmentStatusDot(st, size.dot.dp, paused = paused)
            }
        }
    }
}

/** The connection state as a dot: green online, orange slow or paused, a breathing orange connecting, red unreachable, an empty ring offline. */
@Composable
fun EnvironmentStatusDot(state: EnvironmentConnectionState, dotSize: Dp = 6.dp, cutout: Color? = null, paused: Boolean = false) {
    val p = colors
    when (state) {
        EnvironmentConnectionState.Online -> Dot(p.green, dotSize, cutout)
        EnvironmentConnectionState.Slow, EnvironmentConnectionState.Paused -> Dot(p.orange, dotSize, cutout)
        EnvironmentConnectionState.Unreachable -> Dot(p.red, dotSize, cutout)
        EnvironmentConnectionState.Connecting -> PulsingDot(p.orange, dotSize, cutout, paused)
        EnvironmentConnectionState.Offline -> Box(Modifier.size(dotSize).background(cutout ?: Color.Transparent, CircleShape).border(1.25.dp, p.secondaryLabel.copy(alpha = 0.75f), CircleShape))
    }
}

@Composable
private fun Dot(color: Color, size: Dp, cutout: Color?) {
    Box(Modifier.size(size).background(color, CircleShape).then(if (cutout != null) Modifier.border(1.4.dp, cutout, CircleShape) else Modifier))
}

/** A dot that breathes while it connects: a halo grows and fades every 1.25 s. */
@Composable
fun PulsingDot(color: Color, size: Dp, cutout: Color? = null, paused: Boolean = false) {
    if (paused || reduceMotion()) return Dot(color, size, cutout)
    val time = clockSeconds()
    Canvas(Modifier.size(size)) {
        // A sine from 0 to 1 and back over 1.25 s.
        val t = (1 - cos(2 * PI * (time.value % 1.25) / 1.25).toFloat()) / 2
        val r = this.size.minDimension / 2
        drawCircle(color.copy(alpha = 0.34f * (1 - t)), r * (1 + t * (12f / 7 - 1)))
        drawCircle(color.copy(alpha = 0.48f + 0.52f * t), r)
        if (cutout != null) drawCircle(cutout, r - 0.65.dp.toPx(), style = Stroke(1.3.dp.toPx()))
    }
}

/** A machine's hardware as artwork, lit or not. (iOS etches Apple's mark on its Macs; Android has no such symbol.) */
@Composable
fun DeviceArt(kind: MachineVisualKind, lit: Boolean, size: Dp, modifier: Modifier = Modifier) {
    val dark = colors.dark
    val metal = if (lit) {
        if (dark) listOf(Color(0.98f, 0.98f, 0.98f), Color(0.85f, 0.89f, 0.94f), Color(0.62f, 0.69f, 0.78f))
        else listOf(Color(0.94f, 0.96f, 0.98f), Color(0.78f, 0.83f, 0.89f), Color(0.54f, 0.59f, 0.67f))
    } else {
        if (dark) listOf(Color(0.30f, 0.32f, 0.39f), Color(0.21f, 0.23f, 0.28f)) else listOf(Color(0.71f, 0.74f, 0.79f), Color(0.60f, 0.64f, 0.71f))
    }
    val deadScreen = if (dark) listOf(Color(0.09f, 0.10f, 0.14f), Color(0.05f, 0.06f, 0.09f)) else listOf(Color(0.28f, 0.31f, 0.38f), Color(0.20f, 0.23f, 0.29f))
    val unlitDisc = if (dark) Color(0.26f, 0.26f, 0.26f) else Color(0.68f, 0.68f, 0.68f)
    val unlitMark = if (dark) Color(0.14f, 0.14f, 0.14f) else Color(0.48f, 0.48f, 0.48f)
    val s = size.value
    Box(modifier.size(size), contentAlignment = Alignment.Center) {
        when (kind) {
            MachineVisualKind.Macbook -> {
                Box(
                    Modifier.offset(y = (-s * 0.04f).dp).size((s * 0.64f).dp, (s * 0.41f).dp).background(
                        Brush.linearGradient(if (lit) listOf(Color(0.22f, 0.74f, 0.97f), Color(0.39f, 0.40f, 0.95f), Color(0.66f, 0.33f, 0.97f), Color(0.98f, 0.44f, 0.52f)) else deadScreen),
                        Rounded((s * 0.06f).dp),
                    ),
                )
                MetalSymbol("laptopcomputer", (s * 0.9f).dp, metal)
            }
            MachineVisualKind.MacStudio -> {
                MetalSymbol("macstudio.fill", (s * 0.84f).dp, metal)
                Led(lit, (s * 0.068f).dp, Modifier.offset((s * 0.26f).dp, (s * 0.095f).dp))
            }
            MachineVisualKind.MacMini -> {
                MetalSymbol("macmini.fill", (s * 0.86f).dp, metal)
                Led(lit, (s * 0.065f).dp, Modifier.offset((s * 0.265f).dp, (s * 0.01f).dp))
            }
            MachineVisualKind.Imac -> {
                Box(
                    Modifier.offset(y = (-s * 0.115f).dp).size((s * 0.72f).dp, (s * 0.40f).dp).background(
                        Brush.linearGradient(if (lit) listOf(Color(0.13f, 0.83f, 0.93f), Color(0.23f, 0.51f, 0.96f), Color(0.55f, 0.36f, 0.96f)) else deadScreen),
                        Rounded((s * 0.05f).dp),
                    ),
                )
                MetalSymbol("desktopcomputer", (s * 0.86f).dp, metal)
            }
            MachineVisualKind.MacPro -> {
                Box(Modifier.size((s * 0.46f).dp).background(if (lit) Color(0.08f, 0.10f, 0.15f) else Color.Black.copy(alpha = 0.24f), Rounded((s * 0.06f).dp)))
                MetalSymbol("macpro.gen3.fill", (s * 0.86f).dp, metal)
                if (lit) Box(Modifier.offset((s * 0.18f).dp, (-s * 0.23f).dp).size((s * 0.055f).dp).background(colors.green, CircleShape))
            }
            MachineVisualKind.Linux -> {
                Box(Modifier.size((s * 0.72f).dp, (s * 0.56f).dp).background(if (lit) Color(0.07f, 0.09f, 0.13f) else Color.Black.copy(alpha = 0.24f), Rounded((s * 0.09f).dp)))
                MetalSymbol("server.rack", (s * 0.82f).dp, metal)
                Column(Modifier.offset(x = (s * 0.225f).dp)) {
                    for (i in 0 until 3) {
                        if (i > 0) Spacer(Modifier.size((s * 0.113f).dp))
                        Box(Modifier.size((s * 0.072f).dp).background(if (lit) (if (i == 2) Color.Cyan else colors.green) else Color.Black.copy(alpha = 0.45f), CircleShape))
                    }
                }
            }
            MachineVisualKind.LinuxUbuntu -> Canvas(Modifier.size(size)) {
                val w = this.size.minDimension
                val c = center
                if (lit) drawCircle(Brush.linearGradient(listOf(Color(1f, 0.40f, 0.20f), Color(0.87f, 0.28f, 0.08f)), Offset.Zero, Offset(w, w)), w * 0.42f, c) else drawCircle(unlitDisc, w * 0.42f, c)
                val fg = if (lit) Color.White else unlitMark
                val ringR = w * 0.21f
                val sw = max(1.1f, w * 0.068f)
                for (a in listOf(PI, -PI / 3, PI / 3)) {
                    val start = Math.toDegrees(a + 0.34).toFloat()
                    val sweep = Math.toDegrees(2 * PI / 3 - 0.68).toFloat()
                    drawArc(fg, start, sweep, false, Offset(c.x - ringR, c.y - ringR), Size(ringR * 2, ringR * 2), style = Stroke(sw, cap = StrokeCap.Butt))
                    drawCircle(fg, w * 0.064f, Offset(c.x + cos(a).toFloat() * w * 0.295f, c.y + sin(a).toFloat() * w * 0.295f))
                }
            }
            MachineVisualKind.LinuxDebian -> Canvas(Modifier.size(size)) {
                val w = this.size.minDimension
                val c = center
                if (lit) drawCircle(Brush.linearGradient(listOf(Color(0.88f, 0.11f, 0.28f), Color(0.66f, 0f, 0.19f)), Offset.Zero, Offset(w, w)), w * 0.42f, c) else drawCircle(unlitDisc, w * 0.42f, c)
                val path = Path()
                for (i in 0..42) {
                    val t = i / 42.0
                    val theta = -0.75 * PI + t * 2.85 * PI
                    val rad = w * (0.275 * (1.0 - 0.72 * t))
                    val x = c.x + (cos(theta) * rad).toFloat()
                    val y = c.y + (sin(theta) * rad).toFloat() - w * 0.02f
                    if (i == 0) path.moveTo(x, y) else path.lineTo(x, y)
                }
                drawPath(path, if (lit) Color.White else unlitMark, style = Stroke(max(1.2f, w * 0.072f), cap = StrokeCap.Round))
            }
            MachineVisualKind.LinuxArch -> Canvas(Modifier.size(size)) {
                val k = this.size.minDimension / 24f
                val p = Path().apply {
                    moveTo(12 * k, 2.4f * k)
                    lineTo(9.2f * k, 8.6f * k)
                    quadraticTo(10.4f * k, 9.8f * k, 12.1f * k, 10.9f * k)
                    quadraticTo(10.2f * k, 10.3f * k, 8.7f * k, 9.4f * k)
                    lineTo(3.1f * k, 20.8f * k)
                    quadraticTo(6.6f * k, 18.6f * k, 10.1f * k, 17.8f * k)
                    cubicTo(10f * k, 13.2f * k, 14f * k, 13.2f * k, 13.9f * k, 17.8f * k)
                    quadraticTo(17.4f * k, 18.6f * k, 20.9f * k, 20.8f * k)
                    lineTo(16.9f * k, 13f * k)
                    quadraticTo(15.6f * k, 11.8f * k, 13.9f * k, 10.9f * k)
                    quadraticTo(15.2f * k, 11.3f * k, 16.3f * k, 11.9f * k)
                    close()
                }
                if (lit) drawPath(p, Brush.verticalGradient(listOf(Color(0.22f, 0.74f, 0.97f), Color(0.09f, 0.58f, 0.82f)), 2 * k, 21 * k))
                else drawPath(p, if (dark) Color(0.28f, 0.28f, 0.28f) else Color(0.65f, 0.65f, 0.65f))
            }
            MachineVisualKind.LinuxNixos -> Canvas(Modifier.size(size)) {
                val w = this.size.minDimension
                val a = if (lit) Color(0.49f, 0.73f, 0.89f) else if (dark) Color(0.31f, 0.31f, 0.31f) else Color(0.69f, 0.69f, 0.69f)
                val b = if (lit) Color(0.32f, 0.47f, 0.76f) else if (dark) Color(0.23f, 0.23f, 0.23f) else Color(0.58f, 0.58f, 0.58f)
                val lw = max(1.15f, w * 0.082f)
                translate(center.x, center.y) {
                    for (i in 0 until 6) {
                        rotate(i * 60f, Offset.Zero) {
                            val arm = Path().apply {
                                moveTo(-w * 0.12f, -w * 0.36f); lineTo(w * 0.14f, w * 0.09f)
                                moveTo(w * 0.01f, -w * 0.135f); lineTo(-w * 0.14f, w * 0.12f)
                            }
                            drawPath(arm, if (i % 2 == 0) a else b, style = Stroke(lw, cap = StrokeCap.Round))
                        }
                    }
                }
            }
            MachineVisualKind.Windows -> {
                val inset = s * 0.135f
                val inner = s - inset * 2
                val gap = max(1f, inner * 0.085f)
                val cell = (inner - gap) / 2
                val brush = Brush.linearGradient(if (lit) listOf(Color(0.30f, 0.76f, 1f), Color(0f, 0.47f, 0.83f), Color(0f, 0.37f, 0.72f)) else metal)
                Column {
                    for (r in 0 until 2) {
                        if (r > 0) Spacer(Modifier.size(gap.dp))
                        Row {
                            for (c in 0 until 2) {
                                if (c > 0) Spacer(Modifier.size(gap.dp))
                                Box(Modifier.size(cell.dp).background(brush, Rounded(max(0.8f, cell * 0.16f).dp)))
                            }
                        }
                    }
                }
            }
        }
    }
}

/** A symbol filled with the metal's gradient. */
@Composable
private fun MetalSymbol(name: String, size: Dp, metal: List<Color>) {
    Sym(
        name, size,
        Modifier.graphicsLayer { compositingStrategy = CompositingStrategy.Offscreen }.drawWithContent {
            drawContent()
            drawRect(Brush.verticalGradient(metal), blendMode = BlendMode.SrcIn)
        },
        color = Color.Black,
    )
}

/** A machine's power light. */
@Composable
private fun Led(lit: Boolean, size: Dp, modifier: Modifier) {
    Box(modifier.size(size).background(if (lit) Color.White else Color.Black.copy(alpha = 0.45f), CircleShape))
}
