package io.hermesh.android.ui

import android.annotation.SuppressLint
import android.graphics.BitmapFactory
import android.graphics.Matrix
import android.graphics.SweepGradient
import androidx.compose.animation.core.CubicBezierEasing
import androidx.compose.foundation.Canvas
import androidx.compose.foundation.Image
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.requiredSize
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.sizeIn
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.composed
import androidx.compose.ui.draw.clip
import androidx.compose.ui.draw.drawWithContent
import androidx.compose.ui.geometry.CornerRadius
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.geometry.Size
import androidx.compose.ui.graphics.BlendMode
import androidx.compose.ui.graphics.Brush
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.Color.Companion.hsv
import androidx.compose.ui.graphics.CompositingStrategy
import androidx.compose.ui.graphics.ImageBitmap
import androidx.compose.ui.graphics.ShaderBrush
import androidx.compose.ui.graphics.StrokeCap
import androidx.compose.ui.graphics.asImageBitmap
import androidx.compose.ui.graphics.drawscope.Stroke
import androidx.compose.ui.graphics.drawscope.scale
import androidx.compose.ui.graphics.drawscope.translate
import androidx.compose.ui.graphics.graphicsLayer
import androidx.compose.ui.graphics.toArgb
import androidx.compose.ui.layout.ContentScale
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.res.painterResource
import androidx.compose.ui.semantics.clearAndSetSemantics
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.heading
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.unit.Dp
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import hermesh.local.v1.Local
import hermesh.session.v1.SessionOuterClass.SessionStatus
import io.hermesh.android.R
import io.hermesh.android.Toast
import io.hermesh.android.her.HerAvatar
import io.hermesh.android.her.HerSmallCat
import io.hermesh.kit.L
import io.hermesh.sessions.HER_AGENT
import io.hermesh.sessions.Session
import io.hermesh.sessions.needsAttention
import io.hermesh.sessions.statusTitle
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.withContext
import kotlin.math.PI
import kotlin.math.cos
import kotlin.math.max
import kotlin.math.min
import kotlin.math.sin

// Small pieces the screens share (Components.swift).

/** The brand's three colours, as the account picture's ground and the mark's beams. */
private val brandLight = listOf(Color(0.03f, 0.57f, 0.70f), Color(0.18f, 0.42f, 0.94f), Color(0.43f, 0.24f, 0.94f))
private val brandDark = listOf(Color(0.13f, 0.88f, 0.79f), Color(0.24f, 0.48f, 1f), Color(0.48f, 0.38f, 1f))

/** The Hermesh mark: three translucent beams at 0°, 60° and 120°, each 10 units off the centre so they never meet in one point. */
@Composable
fun Mark(size: Dp = 64.dp, modifier: Modifier = Modifier) {
    val dark = colors.dark
    Canvas(modifier.size(size).semantics { contentDescription = "Hermesh" }) {
        val k = this.size.width / 104
        translate(this.size.width / 2, this.size.height / 2) {
            scale(k, k, Offset.Zero) {
                for (i in 0 until 3) {
                    val a = i * PI / 3
                    val d = Offset(cos(a).toFloat(), sin(a).toFloat())
                    val m = Offset(-d.y, d.x) * 10f
                    val p0 = m - d * 37f
                    val p1 = m + d * 37f
                    drawLine(
                        Brush.linearGradient(if (dark) brandDark else brandLight, p0, p1), p0, p1, 12f, StrokeCap.Round,
                        alpha = if (dark) 0.66f else 0.78f, blendMode = if (dark) BlendMode.Plus else BlendMode.Multiply,
                    )
                }
            }
        }
    }
}

/**
 * The mark and the name, as the brand's horizontal logo lays them out: the mark 1.5 times the letters' cap height,
 * 0.42 of it apart, the letters' top a little below the mark's. height is the mark's.
 */
@Composable
fun Wordmark(height: Dp = 22.dp, modifier: Modifier = Modifier, color: Color = Color.Unspecified) {
    val u = height / 100
    val tint = if (color != Color.Unspecified) color else LocalContentColor.current.takeIf { it != Color.Unspecified } ?: colors.label
    Row(modifier.clearAndSetSemantics { contentDescription = "Hermesh"; heading() }, horizontalArrangement = Arrangement.spacedBy(u * 42)) {
        Box(Modifier.size(height), contentAlignment = Alignment.Center) { Mark(height * 104 / 86) }
        Image(
            painterResource(R.drawable.brand_wordmark), null,
            Modifier.padding(top = u * 19.3f).height(u * 70.2f),
            contentScale = ContentScale.FillHeight,
            colorFilter = androidx.compose.ui.graphics.ColorFilter.tint(tint),
        )
    }
}

/** The drawables of the agents' logos, by asset name. */
private val logoIDs = HashMap<String, Int>()

@SuppressLint("DiscouragedApi") // the logos are named by the agents' ids, as iOS's asset catalogue
@Composable
internal fun logoID(asset: String): Int {
    val context = LocalContext.current
    return logoIDs.getOrPut(asset) { context.resources.getIdentifier("logo_" + asset.replace('-', '_'), "drawable", context.packageName) }
}

/**
 * A coding agent's or personal agent's logo, or a tile with its initial. initialOnly: its initial even when id names
 * an app. running: at work in the sidebar or rail, a brand-blue light orbits its rounded square; paused: while no one
 * sees it, the orbit does not move.
 */
@Composable
fun AgentLogo(id: String, size: Dp = 28.dp, modifier: Modifier = Modifier, initialOnly: Boolean = false, running: Boolean = false, paused: Boolean = false) {
    val r = size * 0.26f
    val shape = Rounded(r)
    val tile: @Composable () -> Unit = {
        val asset = if (initialOnly) null else AgentLogo.asset(id)
        when {
            !initialOnly && id == HER_AGENT -> HerSmallCat(size)
            asset != null && logoID(asset) != 0 -> Image(painterResource(logoID(asset)), null, Modifier.size(size).clip(shape), contentScale = ContentScale.Fit)
            else -> Box(Modifier.size(size).clip(shape).background(agentColor(id)), contentAlignment = Alignment.Center) {
                T(id.take(1).uppercase(), style = Type.body.size((size.value * 0.5f).sp).semibold, color = Color.White, maxLines = 1)
            }
        }
    }
    Box(modifier.size(size).clearAndSetSemantics {}, contentAlignment = Alignment.Center) {
        if (running) {
            val lw = 1.35.dp
            // Outside the tile, by the ring's width: a size larger than the box is centred on it.
            OrbitRing(r + lw - 0.1.dp, lw, paused, Modifier.requiredSize(size + (lw - 0.1.dp) * 2))
            Box(Modifier.size(size).border(0.5.dp, colors.label.copy(alpha = if (colors.dark) 0.10f else 0.075f), shape)) { tile() }
        } else {
            tile()
        }
    }
}

/** A colour for a name without a logo, the same every time. */
fun agentColor(s: String): Color = hsv(AgentLogo.hue(s).toFloat(), 0.55f, 0.78f)

/** The light orbiting a running agent's tile: a conic sweep, round once in 1.65 s, along its rounded square. */
@Composable
private fun OrbitRing(radius: Dp, line: Dp, paused: Boolean, modifier: Modifier) {
    val still = reduceMotion()
    val p = colors
    val t by clockSeconds(!still && !paused)
    Canvas(modifier) {
        val lw = line.toPx()
        val rc = max(1f, radius.toPx() - lw / 2)
        val inset = lw / 2
        val box = Size(size.width - lw, size.height - lw)
        val style = Stroke(lw)
        if (still) {
            drawRoundRect(p.accent.copy(alpha = 0.8f), Offset(inset, inset), box, CornerRadius(rc), style = style)
            return@Canvas
        }
        drawRoundRect(p.label.copy(alpha = if (p.dark) 0.07f else 0.05f), Offset(inset, inset), box, CornerRadius(rc), style = style)
        val crest = if (p.dark) Color(0.72f, 0.78f, 1f) else Color(0.01f, 0.52f, 0.78f)
        val a = p.accent
        val sweep = SweepGradient(
            size.width / 2, size.height / 2,
            intArrayOf(a.copy(alpha = 0f).toArgb(), a.copy(alpha = 0.18f).toArgb(), a.copy(alpha = 0.65f).toArgb(), crest.toArgb(), a.toArgb(), a.copy(alpha = 0f).toArgb(), a.copy(alpha = 0f).toArgb()),
            floatArrayOf(0f, 0.12f, 0.27f, 0.34f, 0.36f, 0.38f, 1f),
        )
        sweep.setLocalMatrix(Matrix().apply { setRotate(((t % 1.65) / 1.65 * 360).toFloat(), size.width / 2, size.height / 2) })
        drawRoundRect(ShaderBrush(sweep), Offset(inset, inset), box, CornerRadius(rc), style = style)
    }
}

/**
 * A session's state as a dot: orange while it waits on the owner, red when it failed. One running has none, its title
 * shimmering instead; an idle one has none either, each keeping the dot's room so titles line up.
 */
@Composable
fun StatusDot(session: Session, modifier: Modifier = Modifier) {
    Box(modifier.width(20.dp).semantics { contentDescription = statusTitle(session.status) }, contentAlignment = Alignment.Center) {
        if (session.needsAttention) {
            Box(Modifier.size(9.dp).background(if (session.status == SessionStatus.SESSION_STATUS_WAITING_INPUT) colors.orange else colors.red, CircleShape))
        }
    }
}

private val shimmerEase = CubicBezierEasing(0.42f, 0f, 0.24f, 1f)

/**
 * Something at work, as the Mac's sidebar has a running title: a highlight band crosses a calm recessed base from left
 * to right in 1.9 s, and after a 0.6 s rest crosses again (2.5 s, all in step). Off, the content as it is; paused,
 * it does not draw; with animations off it stays still.
 */
fun Modifier.shimmer(on: Boolean = true, paused: Boolean = false): Modifier = if (!on || paused) this else composed {
    if (reduceMotion()) return@composed this
    val t by clockSeconds()
    graphicsLayer(compositingStrategy = CompositingStrategy.Offscreen).drawWithContent {
        drawContent()
        val w = size.width
        if (w <= 0) return@drawWithContent
        val beam = min(0.60f, max(0.32f, 96.dp.toPx() / w))
        val pad = 0.06f
        val u = ((t % 2.5) / 1.9).toFloat().coerceAtMost(1f)
        val e = shimmerEase.transform(u)
        val start = (-beam - pad) + (1 + 2 * pad + beam) * e
        val end = start + beam
        val black = Color.Black
        drawRect(
            Brush.horizontalGradient(
                0f to black.copy(alpha = 0.66f), 0.24f to black.copy(alpha = 0.80f), 0.5f to black, 0.76f to black.copy(alpha = 0.80f), 1f to black.copy(alpha = 0.66f),
                startX = start * w, endX = end * w,
            ),
            blendMode = BlendMode.DstIn,
        )
    }
}

/** A running session's title, shimmering. */
@Composable
fun ShimmerText(title: String, paused: Boolean, modifier: Modifier = Modifier) {
    T(title, modifier.fillMaxWidth().shimmer(paused = paused), color = colors.label, maxLines = 1)
}

/**
 * The brand-blue three-dot wave at the end of a running session's row (the Mac sidebar's .run-dots): 120° apart so the
 * crest travels left to right.
 */
@Composable
fun RunningWaveDots(compact: Boolean = false, paused: Boolean = false, modifier: Modifier = Modifier) {
    val still = reduceMotion() || paused
    val dot = if (compact) 3.2.dp else 3.8.dp
    val gap = if (compact) 2.2.dp else 2.6.dp
    val accent = colors.accent
    val t by clockSeconds(!still)
    Canvas(modifier.size(dot * 3 + gap * 2, if (compact) 12.dp else 14.dp)) {
        val d = dot.toPx()
        val g = gap.toPx()
        val mid = size.height / 2
        val up = (if (compact) 1.8.dp else 2.2.dp).toPx()
        val down = (if (compact) 1.2.dp else 1.5.dp).toPx()
        for (i in 0 until 3) {
            val x = d / 2 + i * (d + g)
            if (still) {
                drawCircle(accent, d / 2, Offset(x, mid), alpha = 0.75f)
                continue
            }
            // 0.6 s each way, the later dots behind by 0.2 s; sine in and out.
            val phase = ((t + (2 - i) * 0.2) % 1.2) / 0.6
            val p = (if (phase > 1) 2 - phase else phase)
            val s = ((1 - cos(PI * p)) / 2).toFloat()
            val y = mid + down + (-up - down) * s
            drawCircle(accent, d / 2 * (0.86f + 0.28f * s), Offset(x, y), alpha = 0.34f + 0.66f * s)
        }
    }
}

/** A picture from the web, read once with bounded HTTPS/memory limits and kept in a bounded LRU cache. */
internal const val MAX_AVATAR_BYTES = 4 * 1024 * 1024
internal const val MAX_AVATAR_DIMENSION = 256
internal const val MAX_AVATAR_CACHE_ENTRIES = 64
private const val AVATAR_TIMEOUT_MS = 10_000
private const val MAX_AVATAR_REDIRECTS = 3

private val pictures = android.util.LruCache<String, ImageBitmap>(MAX_AVATAR_CACHE_ENTRIES)

internal fun clearWebPictureCache() {
    pictures.evictAll()
}

internal fun parseHttpsPictureUri(rawUrl: String): java.net.URI? {
    val uri = runCatching { java.net.URI(rawUrl.trim()) }.getOrNull() ?: return null
    if (!uri.scheme.equals("https", ignoreCase = true)) return null
    if (uri.host.isNullOrBlank()) return null
    return uri
}

internal fun readBoundedAvatarBytes(input: java.io.InputStream, maxBytes: Int = MAX_AVATAR_BYTES): ByteArray? {
    val out = java.io.ByteArrayOutputStream()
    val buf = ByteArray(8192)
    var total = 0
    while (true) {
        val n = input.read(buf)
        if (n < 0) break
        total += n
        if (total > maxBytes) return null
        out.write(buf, 0, n)
    }
    return if (total == 0) null else out.toByteArray()
}

internal fun calculateAvatarSampleSize(width: Int, height: Int, maxDim: Int = MAX_AVATAR_DIMENSION): Int {
    if (width <= 0 || height <= 0 || maxDim <= 0) return 1
    var sample = 1
    while (width / sample > maxDim || height / sample > maxDim) {
        sample *= 2
    }
    return sample
}

private fun fetchWebPictureBytes(rawUrl: String): ByteArray? {
    var current = parseHttpsPictureUri(rawUrl) ?: return null
    repeat(MAX_AVATAR_REDIRECTS + 1) {
        val conn = (current.toURL().openConnection() as? java.net.HttpURLConnection) ?: return null
        try {
            conn.instanceFollowRedirects = false
            conn.connectTimeout = AVATAR_TIMEOUT_MS
            conn.readTimeout = AVATAR_TIMEOUT_MS
            conn.requestMethod = "GET"
            val code = conn.responseCode
            if (code in 301..308) {
                val loc = conn.getHeaderField("Location") ?: return null
                current = parseHttpsPictureUri(current.resolve(loc).toString()) ?: return null
                return@repeat
            }
            if (code != java.net.HttpURLConnection.HTTP_OK) return null
            if (conn.contentLengthLong > MAX_AVATAR_BYTES) return null
            return conn.inputStream.use { readBoundedAvatarBytes(it, MAX_AVATAR_BYTES) }
        } finally {
            conn.disconnect()
        }
    }
    return null
}

private fun decodeAvatarBitmap(bytes: ByteArray): ImageBitmap? {
    val bounds = BitmapFactory.Options().apply { inJustDecodeBounds = true }
    BitmapFactory.decodeByteArray(bytes, 0, bytes.size, bounds)
    if (bounds.outWidth <= 0 || bounds.outHeight <= 0) return null
    val opts = BitmapFactory.Options().apply {
        inSampleSize = calculateAvatarSampleSize(bounds.outWidth, bounds.outHeight, MAX_AVATAR_DIMENSION)
    }
    return BitmapFactory.decodeByteArray(bytes, 0, bytes.size, opts)?.asImageBitmap()
}

@Composable
internal fun webPicture(url: String): ImageBitmap? {
    if (parseHttpsPictureUri(url) == null) return null
    var picture by remember(url) { mutableStateOf(pictures.get(url)) }
    LaunchedEffect(url) {
        val cached = pictures.get(url)
        if (cached != null) {
            picture = cached
            return@LaunchedEffect
        }
        picture = withContext(Dispatchers.IO) {
            runCatching { fetchWebPictureBytes(url)?.let(::decodeAvatarBitmap) }.getOrNull()
        }?.also { pictures.put(url, it) }
    }
    return picture
}

/**
 * Who this phone belongs to, in a circle: on the official service the account's picture (from GitHub or Google), else
 * its initial; on a server of one's own, a server.
 */
@Composable
fun AccountPicture(status: Local.GetStatusResponse, modifier: Modifier = Modifier) {
    Box(modifier.clip(CircleShape)) {
        val picture = if (status.hosted && status.accountAvatarUrl.startsWith("https://")) webPicture(status.accountAvatarUrl) else null
        when {
            picture != null -> Image(picture, null, Modifier.fillMaxSize(), contentScale = ContentScale.Crop)
            status.hosted -> Badge {
                val first = status.account.firstOrNull()
                if (first != null) T(first.uppercase(), style = Type.title3.semibold, color = Color.White) else Sym("person.fill", 18.dp, color = Color.White)
            }
            else -> Badge { Sym("server.rack", 18.dp, color = Color.White) }
        }
    }
}

@Composable
private fun Badge(content: @Composable () -> Unit) {
    Box(Modifier.fillMaxSize().background(Brush.linearGradient(brandLight)), contentAlignment = Alignment.Center) { content() }
}

/** A verification code in three groups of four, large and monospaced, for comparing with what the other side shows. */
@Composable
fun CodeTiles(code: String, caption: String? = null, modifier: Modifier = Modifier) {
    Column(modifier.semantics(mergeDescendants = true) {}.testTag("verification-code"), horizontalAlignment = Alignment.CenterHorizontally, verticalArrangement = Arrangement.spacedBy(8.dp)) {
        Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
            for (g in code.split("-")) {
                Box(Modifier.sizeIn(minWidth = 92.dp).background(colors.tertiaryFill, Rounded(14.dp)).padding(vertical = 10.dp), contentAlignment = Alignment.Center) {
                    T(g, style = Type.body.size(24.sp).semibold.monospaced.copy(letterSpacing = 2.sp))
                }
            }
        }
        if (caption != null) T(caption, style = Type.subheadline, color = colors.secondaryLabel)
    }
}

/** The digits to type on what was just approved: each one its own tile, centred, read at a glance from the other screen. */
@Composable
fun DigitTiles(digits: String, modifier: Modifier = Modifier) {
    Row(modifier.semantics(mergeDescendants = true) {}.testTag("match-digits"), horizontalArrangement = Arrangement.spacedBy(12.dp)) {
        for (d in digits) {
            Box(Modifier.size(80.dp, 96.dp).background(colors.tertiaryFill, Rounded(22.dp)), contentAlignment = Alignment.Center) {
                T(d.toString(), style = Type.body.size(56.sp).semibold.copy(fontFeatureSettings = "tnum"))
            }
        }
    }
}

/** A card's close button, at its top right as the system's own cards have it. */
@Composable
fun CardCloseButton(modifier: Modifier = Modifier, action: () -> Unit) {
    Box(
        modifier.size(32.dp).glass(CircleShape).tap(id = "close", label = L("Close"), onClick = action),
        contentAlignment = Alignment.Center,
    ) { Sym("xmark", 15.dp, color = colors.label) }
}

/** The one main action of a card or page, its full width: the large prominent button. */
@Composable
fun CardButton(title: String, modifier: Modifier = Modifier, symbol: String? = null, enabled: Boolean = true, id: String? = null, destructive: Boolean = false, action: () -> Unit) {
    Row(
        modifier
            .fillMaxWidth()
            .height(52.dp)
            .background(if (enabled) (if (destructive) colors.red else colors.accent) else colors.tertiaryFill, Capsule)
            .press(enabled, id = id, onClick = action),
        horizontalArrangement = Arrangement.spacedBy(8.dp, Alignment.CenterHorizontally),
        verticalAlignment = Alignment.CenterVertically,
    ) {
        val c = if (enabled) Color.White else colors.tertiaryLabel
        if (symbol != null) Sym(symbol, 18.dp, color = c)
        T(title, style = Type.headline, color = c, maxLines = 1)
    }
}

/** The toast at the bottom, with Undo when there is one. */
@Composable
fun ToastView(toast: Toast, modifier: Modifier = Modifier, dismiss: () -> Unit) {
    Row(
        modifier.padding(horizontal = 24.dp).glass(Capsule).padding(horizontal = 18.dp, vertical = 12.dp).testTag("toast"),
        horizontalArrangement = Arrangement.spacedBy(12.dp),
        verticalAlignment = Alignment.CenterVertically,
    ) {
        T(toast.text, Modifier.weight(1f, fill = false), style = Type.subheadline, maxLines = 2)
        val undo = toast.undo
        if (undo != null) {
            T(
                L("Undo"),
                Modifier.tap {
                    undo()
                    dismiss()
                },
                style = Type.subheadline.semibold,
                color = colors.accent,
            )
        }
    }
}

/**
 * A grant's avatar: the icon its owner picked (a picture, an app's logo or its initial), else Her's cat for her own
 * grant, else its app's logo, else a tile with its initial.
 */
@Composable
fun GrantAvatar(client: Local.Client, size: Dp = 28.dp, modifier: Modifier = Modifier) {
    val picture = remember(client.image) {
        if (client.icon == "image") runCatching { BitmapFactory.decodeByteArray(client.image.toByteArray(), 0, client.image.size())?.asImageBitmap() }.getOrNull() else null
    }
    when {
        picture != null -> Image(picture, null, modifier.size(size).clip(Rounded(size * 0.26f)), contentScale = ContentScale.Crop)
        client.icon.startsWith("app:") -> AgentLogo(client.icon.removePrefix("app:"), size, modifier)
        client.herMachineId.isNotEmpty() && client.icon.isEmpty() -> HerAvatar(size, modifier)
        else -> AgentLogo(client.label, size, modifier, initialOnly = client.icon.isNotEmpty())
    }
}

/** The privacy policy on the official site, in the phone's language. */
fun privacyPolicyURL(): String {
    val language = if (io.hermesh.kit.Formats.locale.language == "zh") "zh" else "en"
    return "https://hermesh.io/$language/privacy"
}
