package io.hermesh.android.ui

import android.text.format.DateFormat
import androidx.compose.animation.core.Animatable
import androidx.compose.animation.core.tween
import androidx.compose.foundation.Canvas
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.BoxWithConstraints
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ColumnScope
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.aspectRatio
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.offset
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.requiredSize
import androidx.compose.foundation.layout.safeDrawingPadding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.layout.widthIn
import androidx.compose.foundation.layout.wrapContentSize
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.verticalScroll
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.remember
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.draw.drawBehind
import androidx.compose.ui.draw.rotate
import androidx.compose.ui.draw.shadow
import androidx.compose.ui.geometry.CornerRadius
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.geometry.Size
import androidx.compose.ui.graphics.Brush
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.Path
import androidx.compose.ui.graphics.PathEffect
import androidx.compose.ui.graphics.TransformOrigin
import androidx.compose.ui.graphics.drawscope.Stroke
import androidx.compose.ui.graphics.graphicsLayer
import androidx.compose.ui.layout.layout
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.semantics.clearAndSetSemantics
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.heading
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.unit.Constraints
import androidx.compose.ui.unit.Dp
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import io.hermesh.kit.Formats
import io.hermesh.kit.L
import java.text.SimpleDateFormat
import java.util.Date
import kotlin.math.pow

// The pieces the first run and the guide share (GuidePieces.swift; docs/onboarding.md §5.1): a page with its bar and
// title, the progress, cards and rows, the key's and the join's diagrams, and the notifications a phone gets.

/** The guide's four parts: the account, a computer, its coding agents, and connecting an agent. */
enum class GuidePart { ACCOUNT, COMPUTER, CODING_AGENT, CONNECT }

/** What the last page's progress showed, so the next one grows from there. */
private var lastProgress = 0f

/** The progress through the guide, a thin bar that grows from where the last page left it. */
@Composable
fun GuideProgress(part: GuidePart, modifier: Modifier = Modifier) {
    val ink = LocalInk.current
    val target = (part.ordinal + 1) / 4f
    val shown = remember { Animatable(lastProgress) }
    LaunchedEffect(target) {
        lastProgress = target
        shown.animateTo(target, tween(700, 150))
    }
    val track = colors.systemFill
    val accent = colors.accent
    Canvas(modifier.fillMaxWidth().height(5.dp).semantics { contentDescription = L("Step %lld of 4", part.ordinal + 1) }) {
        val r = CornerRadius(size.height / 2)
        drawRoundRect(track, cornerRadius = r)
        val w = size.width * shown.value
        if (w > 0) {
            if (ink) drawRoundRect(Brush.horizontalGradient(Ink.aurora, 0f, w), size = Size(w, size.height), cornerRadius = r)
            else drawRoundRect(accent, size = Size(w, size.height), cornerRadius = r)
        }
    }
}

/** The top of a page: back, the progress and Later, each when there is one. */
@Composable
fun GuideBar(part: GuidePart? = null, back: (() -> Unit)? = null, later: (() -> Unit)? = null) {
    Row(Modifier.fillMaxWidth().height(52.dp).padding(horizontal = 16.dp), horizontalArrangement = Arrangement.spacedBy(14.dp), verticalAlignment = Alignment.CenterVertically) {
        if (back != null) {
            Box(Modifier.size(44.dp).glass(CircleShape).tap(id = "back", label = L("Back"), onClick = back), contentAlignment = Alignment.Center) {
                Sym("chevron.left", 18.dp, color = colors.label)
            }
        } else {
            Spacer(Modifier.size(44.dp))
        }
        Box(Modifier.weight(1f)) { if (part != null) GuideProgress(part) }
        if (later != null) {
            Box(Modifier.widthIn(min = 44.dp).tap(id = "later", onClick = later), contentAlignment = Alignment.CenterEnd) {
                T(L("Later"), color = colors.accent)
            }
        } else {
            Spacer(Modifier.size(44.dp))
        }
    }
}

/**
 * A page of the first run or the guide: the bar, a large title, what the page shows, and its buttons kept at the
 * bottom. Inside the system bars and the keyboard; in ink its ground is the light behind it.
 */
@Composable
fun GuidePage(
    title: String,
    part: GuidePart? = null,
    back: (() -> Unit)? = null,
    later: (() -> Unit)? = null,
    centered: Boolean = false,
    icon: (@Composable () -> Unit)? = null,
    lede: String? = null,
    footer: @Composable ColumnScope.() -> Unit = {},
    content: @Composable ColumnScope.() -> Unit = {},
) {
    val ink = LocalInk.current
    Column(Modifier.fillMaxSize().then(if (ink) Modifier else Modifier.background(colors.groupedBackground)).safeDrawingPadding()) {
        GuideBar(part, back, later)
        Column(
            Modifier.weight(1f).fillMaxWidth().verticalScroll(rememberScrollState()),
            horizontalAlignment = if (centered) Alignment.CenterHorizontally else Alignment.Start,
        ) {
            if (centered) Spacer(Modifier.height(60.dp))
            if (icon != null) Box(Modifier.padding(horizontal = 20.dp).padding(top = 18.dp).rise(0)) { icon() }
            T(
                title,
                Modifier.padding(horizontal = 20.dp).padding(top = 14.dp).semantics { heading() }.rise(1),
                style = Type.largeTitle.bold,
                align = if (centered) TextAlign.Center else TextAlign.Start,
            )
            if (lede != null) {
                T(
                    lede, Modifier.padding(horizontal = 20.dp).padding(top = 10.dp).rise(2),
                    color = colors.secondaryLabel, align = if (centered) TextAlign.Center else TextAlign.Start,
                )
            }
            Column(Modifier.fillMaxWidth().padding(top = 22.dp).rise(3), verticalArrangement = Arrangement.spacedBy(13.dp)) { content() }
        }
        Column(Modifier.fillMaxWidth().padding(horizontal = 16.dp).padding(top = 12.dp, bottom = 8.dp).rise(4), verticalArrangement = Arrangement.spacedBy(4.dp), content = footer)
    }
}

@Composable
private fun Label(title: String, symbol: String?, color: Color, style: androidx.compose.ui.text.TextStyle) {
    Row(horizontalArrangement = Arrangement.spacedBy(8.dp), verticalAlignment = Alignment.CenterVertically) {
        if (symbol != null) Sym(symbol, 18.dp, color = color)
        T(title, style = style, color = color, maxLines = 1)
    }
}

/** The page's main action, across the width: in ink, the page's one white button. */
@Composable
fun GuideButton(title: String, symbol: String? = null, id: String? = null, enabled: Boolean = true, action: () -> Unit) {
    if (LocalInk.current) {
        Box(
            Modifier
                .fillMaxWidth()
                .heightIn(min = 50.dp)
                .shadow(14.dp, Capsule, ambientColor = Ink.aurora[1].copy(alpha = 0.22f), spotColor = Ink.aurora[1].copy(alpha = 0.22f))
                .background(Color.White.copy(alpha = if (enabled) 1f else 0.55f), Capsule)
                .press(enabled, id = id, onClick = action),
            contentAlignment = Alignment.Center,
        ) { Label(title, symbol, Ink.buttonText, Type.body.semibold) }
    } else {
        CardButton(title, symbol = symbol, enabled = enabled, id = id, action = action)
    }
}

/** The page's secondary pill action, under GuideButton. */
@Composable
fun GuideSecondaryButton(title: String, symbol: String? = null, id: String? = null, enabled: Boolean = true, action: () -> Unit) {
    if (LocalInk.current) {
        Box(
            Modifier
                .fillMaxWidth()
                .heightIn(min = 50.dp)
                .background(Color.White.copy(alpha = 0.08f), Capsule)
                .border(0.5.dp, Color.White.copy(alpha = 0.13f), Capsule)
                .press(enabled, id = id, onClick = action),
            contentAlignment = Alignment.Center,
        ) { Label(title, symbol, Color.White.copy(alpha = if (enabled) 0.92f else 0.45f), Type.body.medium) }
    } else {
        Box(
            Modifier.fillMaxWidth().height(52.dp).glass(Capsule).press(enabled, id = id, onClick = action),
            contentAlignment = Alignment.Center,
        ) { Label(title, symbol, if (enabled) colors.label else colors.tertiaryLabel, Type.headline) }
    }
}

/** A plain action under the main one. */
@Composable
fun GuideLink(title: String, symbol: String? = null, id: String? = null, enabled: Boolean = true, action: () -> Unit) {
    val c = if (!enabled) colors.tertiaryLabel else if (LocalInk.current) Ink.accentText else colors.accent
    Box(Modifier.fillMaxWidth().padding(vertical = 12.dp).tap(enabled, id = id, onClick = action), contentAlignment = Alignment.Center) {
        Label(title, symbol, c, Type.body)
    }
}

/** Waiting for something on another device, under the page's content. */
@Composable
fun GuideWaiting(text: String) {
    Row(Modifier.fillMaxWidth().padding(vertical = 12.dp), horizontalArrangement = Arrangement.spacedBy(8.dp, Alignment.CenterHorizontally), verticalAlignment = Alignment.CenterVertically) {
        MovingMark(18.dp, MarkMotion.SEQ)
        T(text, color = colors.secondaryLabel)
    }
}

/** A rounded group of rows, as in the app's lists. */
@Composable
fun GuideCard(content: @Composable ColumnScope.() -> Unit) {
    val ink = LocalInk.current
    val shape = Rounded(26.dp)
    Column(
        Modifier
            .padding(horizontal = 16.dp)
            .fillMaxWidth()
            .clip(shape)
            .background(if (ink) Ink.card else colors.secondaryGroupedBackground)
            .then(if (ink) Modifier.border(0.5.dp, Ink.hairline, shape) else Modifier),
        content = content,
    )
}

/** A row's thin line, inset past its icon. */
@Composable
fun GuideDivider(inset: Dp = 60.dp) = Divider(inset = inset)

/** A small heading over a card. */
@Composable
fun GuideCaption(text: String) {
    T(text, Modifier.padding(horizontal = 20.dp).padding(top = 4.dp), style = Type.subheadline.semibold, color = colors.secondaryLabel)
}

/** A tinted square with a symbol, before a row's text. */
@Composable
fun GuideTile(symbol: String, accent: Boolean = true, size: Dp = 32.dp) {
    val ink = LocalInk.current
    val fg = if (accent) (if (ink) Ink.accentText else colors.accent) else colors.secondaryLabel
    val bg = if (accent) (if (ink) Ink.accentFill else colors.accent.copy(alpha = 0.12f)) else colors.tertiaryFill
    Box(Modifier.size(size).background(bg, Rounded(size * 0.28f)), contentAlignment = Alignment.Center) { Sym(symbol, size * 0.56f, color = fg) }
}

/** A row that leads on: an icon, a title (and a line under it) and a chevron. */
@Composable
fun GuideChoice(symbol: String, title: String, subtitle: String? = null, accent: Boolean = false, id: String? = null, action: () -> Unit) {
    Row(
        Modifier.fillMaxWidth().heightIn(min = 60.dp).tap(id = id, onClick = action).padding(horizontal = 16.dp),
        horizontalArrangement = Arrangement.spacedBy(12.dp),
        verticalAlignment = Alignment.CenterVertically,
    ) {
        GuideTile(symbol, accent)
        Column(Modifier.weight(1f).padding(vertical = 10.dp), verticalArrangement = Arrangement.spacedBy(2.dp)) {
            T(title, style = Type.body.semibold, color = colors.label)
            if (subtitle != null) T(subtitle, style = Type.subheadline, color = colors.secondaryLabel)
        }
        Sym("chevron.right", 13.dp, color = colors.tertiaryLabel)
    }
}

/** Places what it is on with its centre at (x, y) of a diagram drawn in points. */
private fun Modifier.at(x: Float, y: Float): Modifier = layout { m, _ ->
    val p = m.measure(Constraints())
    layout(0, 0) { p.place(x.dp.roundToPx() - p.width / 2, y.dp.roundToPx() - p.height / 2) }
}

/** A diagram drawn w by h points, scaled to the width it is given (as iOS's scaleEffect). */
@Composable
private fun Diagram(w: Float, h: Float, label: String, content: @Composable () -> Unit) {
    BoxWithConstraints(Modifier.fillMaxWidth().aspectRatio(w / h).clearAndSetSemantics { contentDescription = label }) {
        val k = maxWidth.value / w
        Box(
            Modifier
                .wrapContentSize(Alignment.TopStart, unbounded = true)
                .requiredSize(w.dp, h.dp)
                .graphicsLayer {
                    scaleX = k
                    scaleY = k
                    transformOrigin = TransformOrigin(0f, 0f)
                },
        ) { content() }
    }
}

/** A point on a cubic curve. */
private fun point(c: List<Offset>, t: Float): Offset {
    val u = 1 - t
    return c[0] * (u * u * u) + c[1] * (3 * u * u * t) + c[2] * (3 * u * t * t) + c[3] * (t * t * t)
}

/**
 * What the management key does: a request from a computer, an agent or a device goes through the server to this
 * phone, and the approval signed here goes back. The server only relays.
 */
@Composable
fun KeyDiagram(server: String) {
    val still = reduceMotion()
    val p = colors
    val xs = listOf(66f, 170f, 274f)
    val key = Offset(170f, 180f)
    val t by clockSeconds(!still)
    Diagram(340f, 222f, L("Requests from your computers, agents and devices go through %@ to this iPhone; you approve them here with the management key, and %@ only relays.", server, server)) {
        Canvas(Modifier.fillMaxSize()) {
            val u = density
            fun curve(x: Float) = listOf(Offset(x, 58f), Offset(x, 118f), Offset(170f, 112f), Offset(170f, 150f)).map { it * u }
            for (x in xs) {
                val c = curve(x)
                drawPath(Path().apply { moveTo(c[0].x, c[0].y); cubicTo(c[1].x, c[1].y, c[2].x, c[2].y, c[3].x, c[3].y) }, p.accent.copy(alpha = 0.55f), style = Stroke(1.6f * u))
            }
            // The server, over the lines: they go through it.
            drawRoundRect(p.groupedBackground, Offset(14 * u, 94 * u), Size(312 * u, 30 * u), CornerRadius(15 * u))
            drawRoundRect(p.separator, Offset(14 * u, 94 * u), Size(312 * u, 30 * u), CornerRadius(15 * u), style = Stroke(u))
            if (still) return@Canvas
            // Each request goes down (grey), then its approval comes back (blue).
            xs.forEachIndexed { i, x ->
                val phase = (((t - i * 0.6) % 3.6 + 3.6) % 3.6 / 3.6).toFloat()
                val c = curve(x)
                if (phase < 0.4f) drawCircle(p.tertiaryLabel, 3 * u, point(c, phase / 0.4f))
                else if (phase > 0.5f && phase < 0.9f) drawCircle(p.accent, 3.4f * u, point(c, 1 - (phase - 0.5f) / 0.4f))
            }
        }
        listOf("laptopcomputer" to L("Computer"), "sparkle" to "agent", "iphone" to L("Device")).forEachIndexed { i, (symbol, label) ->
            Box(Modifier.at(xs[i], 34f)) { KeyNode(symbol) }
            T(label, Modifier.at(xs[i] + 27 + 14, 34f), style = Type.footnote.semibold, maxLines = 1)
        }
        T(server, Modifier.at(34f + 90f, 109f).width(180.dp), style = Type.caption2.monospaced, color = p.secondaryLabel, maxLines = 1)
        T(L("Only relays"), Modifier.at(306f - 60f, 109f).width(120.dp), style = Type.caption2, color = p.secondaryLabel, align = TextAlign.End, maxLines = 1)
        Box(Modifier.at(key.x, key.y)) { KeyRing(t, still) }
        Box(Modifier.at(key.x, key.y).size(52.dp).background(p.accent, CircleShape), contentAlignment = Alignment.Center) { Sym("key", 24.dp, color = Color.White) }
        T(L("This iPhone"), Modifier.at(210f + 50f, 180f).width(100.dp), style = Type.caption2, color = p.secondaryLabel, maxLines = 1)
    }
}

@Composable
private fun KeyNode(symbol: String) {
    val p = colors
    Box(Modifier.size(42.dp)) {
        Box(Modifier.fillMaxSize().background(p.groupedBackground, CircleShape).border(1.dp, p.separator, CircleShape), contentAlignment = Alignment.Center) {
            Sym(symbol, 18.dp, color = p.label)
        }
        Box(
            Modifier.align(Alignment.TopEnd).offset(3.dp, (-3).dp).size(15.dp).background(p.green, CircleShape).border(2.dp, p.secondaryGroupedBackground, CircleShape),
            contentAlignment = Alignment.Center,
        ) { Sym("checkmark", 9.dp, color = Color.White) }
    }
}

@Composable
private fun KeyRing(t: Double, still: Boolean) {
    val accent = colors.accent
    Canvas(Modifier.size(70.dp).rotate(if (still) 0f else ((t % 18) * 20).toFloat())) {
        val lw = 1.2.dp.toPx()
        drawCircle(accent.copy(alpha = 0.5f), size.minDimension / 2 - lw / 2, style = Stroke(lw, pathEffect = PathEffect.dashPathEffect(floatArrayOf(3.dp.toPx(), 5.dp.toPx()))))
    }
}

/**
 * Joining from another device: this phone's request, signed with its new management key, goes through the server to
 * a trusted device, and the approval comes back. The server only relays.
 */
sealed class JoinStage {
    /** Nothing sent yet. */
    data object Ready : JoinStage()
    /** Signed and sent; waiting for the other device. */
    data object Sent : JoinStage()
    /** Approved, by the device named (empty when unknown). */
    data class Approved(val by: String) : JoinStage()
}

@Composable
fun JoinDiagram(server: String, stage: JoinStage, approver: String = "") {
    val still = reduceMotion()
    val ink = LocalInk.current
    val p = colors
    val phone = Offset(62f, 50f)
    val other = Offset(278f, 50f)
    val approved = stage is JoinStage.Approved
    val t by clockSeconds(!still && stage != JoinStage.Ready)
    Diagram(340f, 150f, L("This iPhone’s join request goes through %@ to your other device, which approves it; %@ only relays.", server, server)) {
        Canvas(Modifier.fillMaxSize()) {
            val u = density
            val a = Offset((phone.x + 30) * u, phone.y * u)
            val b = Offset((other.x - 30) * u, other.y * u)
            when (stage) {
                JoinStage.Ready -> drawLine(p.tertiaryLabel, a, b, 1.6f * u, pathEffect = PathEffect.dashPathEffect(floatArrayOf(4 * u, 5 * u)))
                JoinStage.Sent -> drawLine(p.accent.copy(alpha = 0.7f), a, b, 1.8f * u)
                is JoinStage.Approved -> drawLine(p.green.copy(alpha = 0.7f), a, b, 1.8f * u)
            }
            // The server, over the line: the request goes through it.
            drawRoundRect(if (ink) Ink.background else p.groupedBackground, Offset(128 * u, 16 * u), Size(84 * u, 68 * u), CornerRadius(14 * u))
            drawRoundRect(p.separator, Offset(128 * u, 16 * u), Size(84 * u, 68 * u), CornerRadius(14 * u), style = Stroke(u))
            if (still || stage == JoinStage.Ready) return@Canvas
            // The request goes over to the other device; the approval comes back.
            val phase = (t % 2.2 / 2.2).toFloat()
            if (phase >= 0.8f) return@Canvas
            val e = 1 - (1 - phase / 0.8f).pow(3)
            val x = if (approved) other.x - (other.x - phone.x) * e else phone.x + (other.x - phone.x) * e
            val c = Offset(x * u, phone.y * u)
            drawCircle(if (approved) p.green else p.accent, 5 * u, c)
            drawCircle(p.secondaryGroupedBackground, 5 * u, c, style = Stroke(2 * u))
        }
        T(server, Modifier.at(170f, 42f).width(76.dp), style = Type.caption2.monospaced, align = TextAlign.Center, maxLines = 1)
        T(L("Only relays"), Modifier.at(170f, 60f), style = Type.caption2, color = p.secondaryLabel, maxLines = 1)
        Box(Modifier.at(phone.x, phone.y).size(52.dp).background(if (ink) Ink.solid else p.accent, CircleShape), contentAlignment = Alignment.Center) { Sym("key", 24.dp, color = Color.White) }
        Box(
            Modifier.at(other.x, other.y).size(52.dp).background(if (ink) Ink.background else p.groupedBackground, CircleShape)
                .border(if (approved) 2.dp else 1.dp, if (approved) p.green else p.separator, CircleShape),
            contentAlignment = Alignment.Center,
        ) { Sym("laptopcomputer", 22.dp, color = p.label) }
        if (approved) {
            Box(
                Modifier.at(other.x + 19, other.y - 19).size(18.dp).background(p.green, CircleShape).border(2.dp, p.secondaryGroupedBackground, CircleShape),
                contentAlignment = Alignment.Center,
            ) { Sym("checkmark", 10.dp, color = Color.White) }
        }
        JoinLabel(L("This iPhone"), if (stage == JoinStage.Ready) L("Creates a management key") else L("Request signed"), phone.x)
        val otherName = (stage as? JoinStage.Approved)?.by?.takeIf { it.isNotEmpty() } ?: approver.ifEmpty { L("Other device") }
        val otherState = when (stage) {
            JoinStage.Ready -> L("Trusted")
            JoinStage.Sent -> L("Waiting for your approval")
            is JoinStage.Approved -> L("Approved")
        }
        JoinLabel(otherName, otherState, other.x, done = approved)
        val caption = when (stage) {
            JoinStage.Ready -> L("The request starts here; your device approves it")
            JoinStage.Sent -> ""
            is JoinStage.Approved -> L("The approval comes back to this iPhone")
        }
        T(caption, Modifier.at(170f, 140f).width(320.dp), style = Type.caption, color = p.secondaryLabel, align = TextAlign.Center, maxLines = 1)
    }
}

@Composable
private fun JoinLabel(title: String, detail: String, x: Float, done: Boolean = false) {
    Column(Modifier.at(x, 104f).width(124.dp), horizontalAlignment = Alignment.CenterHorizontally, verticalArrangement = Arrangement.spacedBy(2.dp)) {
        T(title, style = Type.footnote.semibold, maxLines = 1, align = TextAlign.Center)
        T(detail, style = Type.caption2, color = if (done) colors.green else colors.secondaryLabel, maxLines = 1, align = TextAlign.Center)
    }
}

/** What reaches this phone, as it shows on the lock screen: one notice of each kind a machine or the server sends. */
@Composable
fun LockScreenPreview() {
    val still = reduceMotion()
    val context = LocalContext.current
    val now = remember { Date() }
    val date = remember { SimpleDateFormat(DateFormat.getBestDateTimePattern(Formats.locale, "MMMMdEEEE"), Formats.locale).format(now) }
    val time = remember {
        val pattern = if (DateFormat.is24HourFormat(context)) "H:mm" else "h:mm"
        SimpleDateFormat(pattern, Formats.locale).format(now)
    }
    Column(
        Modifier
            .padding(horizontal = 16.dp)
            .fillMaxWidth()
            .clip(Rounded(30.dp))
            .drawBehind {
                drawRect(Color(0.04f, 0.06f, 0.13f))
                fun glow(c: Color, x: Float, y: Float, r: Float) = drawRect(Brush.radialGradient(listOf(c, Color.Transparent), Offset(size.width * x, size.height * y), r.dp.toPx()))
                glow(Color(0.13f, 0.88f, 0.79f).copy(alpha = 0.55f), 0.15f, 0.12f, 220f)
                glow(Color(0.48f, 0.38f, 1f).copy(alpha = 0.7f), 0.92f, 0.3f, 260f)
                glow(Color(0.24f, 0.48f, 1f).copy(alpha = 0.75f), 0.5f, 1f, 320f)
            }
            .padding(horizontal = 10.dp)
            .padding(top = 16.dp, bottom = 12.dp)
            .semantics(mergeDescendants = true) {},
        horizontalAlignment = Alignment.CenterHorizontally,
        verticalArrangement = Arrangement.spacedBy(8.dp),
    ) {
        T(date, Modifier.graphicsLayer { alpha = 0.9f }, style = Type.subheadline.semibold, color = Color.White)
        T(time, Modifier.padding(bottom = 6.dp), style = Type.body.size(54.sp).bold.copy(fontFeatureSettings = "tnum"), color = Color.White)
        LockNotice(0, still, L("now"), L("ChatGPT wants to connect"), L("Tap to approve"))
        LockNotice(1, still, L("2 min ago"), "Claude Code · app", L("Delete the 3 old migration files?"), actions = true)
        LockNotice(2, still, L("8 min ago"), L("ChatGPT started a session"), L("Refactor sign-in · vps-1"))
        LockNotice(3, still, L("20 min ago"), L("Refactor sign-in is done"), L("Claude Code · 12 minutes"))
    }
}

@Composable
private fun LockNotice(i: Int, still: Boolean, `when`: String, title: String, body: String, actions: Boolean = false) {
    val shown = remember { Animatable(if (still) 1f else 0f) }
    LaunchedEffect(Unit) { shown.animateTo(1f, tween(550, 150 + i * 300)) }
    Row(
        Modifier
            .fillMaxWidth()
            .graphicsLayer {
                alpha = shown.value
                translationY = (1 - shown.value) * -14.dp.toPx()
            }
            .background(Color(0xFF1C1C22).copy(alpha = 0.55f), Rounded(22.dp))
            .padding(horizontal = 13.dp, vertical = 11.dp),
        horizontalArrangement = Arrangement.spacedBy(10.dp),
    ) {
        Box(Modifier.size(34.dp).background(Color.White, Rounded(9.dp)), contentAlignment = Alignment.Center) {
            Themed(dark = false) { Mark(26.dp) }
        }
        Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(1.dp)) {
            Row(Modifier.fillMaxWidth()) {
                T("Hermesh", Modifier.weight(1f), style = Type.caption, color = Color.White.copy(alpha = 0.7f))
                T(`when`, style = Type.caption, color = Color.White.copy(alpha = 0.7f))
            }
            T(title, style = Type.subheadline.semibold, color = Color.White)
            T(body, style = Type.subheadline, color = Color.White)
            if (actions) {
                Row(Modifier.padding(top = 6.dp), horizontalArrangement = Arrangement.spacedBy(6.dp)) {
                    for (a in listOf(L("Delete"), L("Keep"))) {
                        T(a, Modifier.background(Color.White.copy(alpha = 0.2f), Capsule).padding(horizontal = 14.dp, vertical = 5.dp), style = Type.footnote.semibold, color = Color.White)
                    }
                }
            }
        }
    }
}
