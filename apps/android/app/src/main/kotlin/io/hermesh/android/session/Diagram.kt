package io.hermesh.android.session

import android.annotation.SuppressLint
import android.content.ClipData
import android.content.ClipboardManager
import android.content.Context
import android.graphics.Bitmap
import android.graphics.Canvas
import android.graphics.pdf.PdfRenderer
import android.os.ParcelFileDescriptor
import android.print.PdfPrint
import android.print.PrintAttributes
import android.view.View
import android.view.ViewGroup
import android.webkit.RenderProcessGoneDetail
import android.webkit.WebResourceRequest
import android.webkit.WebResourceResponse
import android.webkit.WebView
import android.webkit.WebViewClient
import androidx.compose.animation.core.Animatable
import androidx.compose.animation.core.VectorConverter
import androidx.compose.foundation.Image
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.gestures.detectTapGestures
import androidx.compose.foundation.gestures.detectTransformGestures
import androidx.compose.foundation.horizontalScroll
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxHeight
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.widthIn
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.text.selection.SelectionContainer
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.produceState
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.draw.drawBehind
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.ImageBitmap
import androidx.compose.ui.graphics.asImageBitmap
import androidx.compose.ui.graphics.graphicsLayer
import androidx.compose.ui.input.pointer.pointerInput
import androidx.compose.ui.layout.ContentScale
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.unit.IntSize
import androidx.compose.ui.unit.dp
import io.hermesh.android.Activities
import io.hermesh.android.HermeshApp
import io.hermesh.android.ui.BarButton
import io.hermesh.android.ui.DoneButton
import io.hermesh.android.ui.PresentedSheet
import io.hermesh.android.ui.Rounded
import io.hermesh.android.ui.Styled
import io.hermesh.android.ui.Sym
import io.hermesh.android.ui.T
import io.hermesh.android.ui.Type
import io.hermesh.android.ui.colors
import io.hermesh.android.ui.monospaced
import io.hermesh.android.ui.shareFile
import io.hermesh.android.ui.tap
import io.hermesh.kit.L
import kotlinx.coroutines.CompletableDeferred
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch
import kotlinx.coroutines.sync.Mutex
import kotlinx.coroutines.sync.withLock
import kotlinx.coroutines.withContext
import kotlinx.coroutines.withTimeoutOrNull
import org.json.JSONObject
import org.json.JSONTokener
import java.io.File
import java.security.MessageDigest
import kotlin.math.ceil
import kotlin.math.max
import kotlin.math.min

/**
 * Mermaid diagrams as the Mac app draws them: iOS's Diagram page (its Mermaid and settings, apps/ios/scripts/diagram),
 * run in a WebView that is never shown. It may load nothing but its own page and script, has no files, no network
 * and nothing of the app's to call. Each diagram comes back as a picture for the conversation and, through the print
 * output, as a PDF to open large and to share. Diagrams are drawn one at a time, and the last few are kept.
 */
object DiagramRenderer {
    class Drawing(val image: ImageBitmap, val pdf: File?)

    /** The longest source drawn, as on the Mac. */
    const val MAX_LENGTH = 20000

    private val refused = Regex(
        "%%\\s*\\{|^\\s*---|\\bclick\\s|https?:|data:|javascript:|url\\s*\\(|\\bimg\\s*:|\\bicon\\s*:|@import",
        setOf(RegexOption.IGNORE_CASE, RegexOption.MULTILINE),
    )

    /** Whether a diagram may be drawn (the Mac's rule): its look comes from the app, never from the source, and it
     * holds no link or click. */
    fun valid(source: String) = source.length <= MAX_LENGTH && !refused.containsMatchIn(source)

    private const val HOST = "diagram.invalid"
    private val kept = LinkedHashMap<String, Drawing?>()
    private val lock = Mutex()
    private var page: WebView? = null
    private var loaded: CompletableDeferred<Boolean>? = null

    private fun key(source: String, dark: Boolean) = "$dark\u0000$source"

    fun cached(source: String, dark: Boolean): Drawing? = synchronized(kept) { kept[key(source, dark)] }

    /** The diagram drawn, or null when it cannot be. */
    suspend fun drawing(source: String, dark: Boolean): Drawing? {
        if (!valid(source) || !Highlighter.usable) return null
        val k = key(source, dark)
        synchronized(kept) { if (kept.containsKey(k)) return kept[k] }
        return lock.withLock {
            synchronized(kept) { if (kept.containsKey(k)) return@withLock kept[k] }
            val d = withContext(Dispatchers.Main) { runCatching { draw(source, dark) }.getOrNull() }
            synchronized(kept) {
                kept[k] = d
                while (kept.size > 64) kept.remove(kept.keys.first())
            }
            d
        }
    }

    private suspend fun draw(source: String, dark: Boolean): Drawing? {
        val web = page() ?: return null
        web.evaluateJavascript(
            "window.__r = null; draw(${JSONObject.quote(source)}, $dark)" +
                ".then(r => window.__r = JSON.stringify(r)).catch(e => window.__r = JSON.stringify({error: String(e)})); 1",
            null,
        )
        val answer = withTimeoutOrNull(15_000) {
            while (true) {
                val r = CompletableDeferred<String?>()
                web.evaluateJavascript("window.__r") { r.complete(runCatching { JSONTokener(it).nextValue() as? String }.getOrNull()) }
                r.await()?.let { return@withTimeoutOrNull it }
                delay(16)
            }
            @Suppress("UNREACHABLE_CODE")
            null
        } ?: return null
        val size = JSONObject(answer)
        if (size.has("error")) return null
        val w = size.optInt("width")
        val h = size.optInt("height")
        if (w <= 0 || h <= 0) return null
        val density = web.resources.displayMetrics.density
        web.layoutParams = web.layoutParams.apply {
            width = ceil(w * density).toInt()
            height = ceil(h * density).toInt()
        }
        // Laid out and painted at its new size before it is drawn.
        val painted = CompletableDeferred<Unit>()
        web.postVisualStateCallback(1, object : WebView.VisualStateCallback() {
            override fun onComplete(requestId: Long) {
                painted.complete(Unit)
            }
        })
        withTimeoutOrNull(3000) { painted.await() }
        delay(50)
        // For the conversation no finer than the screen, its longer side at most 1280 pixels, as on iOS.
        val scale = min(density, 1280f / max(w, h))
        val bitmap = Bitmap.createBitmap(max(1, (w * scale).toInt()), max(1, (h * scale).toInt()), Bitmap.Config.ARGB_8888)
        Canvas(bitmap).apply {
            scale(scale / density, scale / density)
            web.draw(this)
        }
        return Drawing(bitmap.asImageBitmap(), pdf(web, w, h, source, dark))
    }

    /** The page's print output: the diagram as a vector PDF of one page its size. */
    private suspend fun pdf(web: WebView, w: Int, h: Int, source: String, dark: Boolean): File? {
        val dir = File(HermeshApp.instance.cacheDir, "shared").apply { mkdirs() }
        val name = MessageDigest.getInstance("SHA-256").digest(key(source, dark).toByteArray()).take(8).joinToString("") { "%02x".format(it) }
        val file = File(dir, "diagram-$name/Diagram.pdf").apply { parentFile?.mkdirs() }
        if (file.length() > 0) return file
        // In mils (thousandths of an inch); the page's CSS pixels are 96 an inch.
        val attributes = PrintAttributes.Builder()
            .setMediaSize(PrintAttributes.MediaSize("diagram", "Diagram", ceil(w / 96.0 * 1000).toInt() + 1, ceil(h / 96.0 * 1000).toInt() + 1))
            .setResolution(PrintAttributes.Resolution("r", "r", 300, 300))
            .setMinMargins(PrintAttributes.Margins.NO_MARGINS)
            .build()
        val out = ParcelFileDescriptor.open(file, ParcelFileDescriptor.MODE_CREATE or ParcelFileDescriptor.MODE_TRUNCATE or ParcelFileDescriptor.MODE_READ_WRITE)
        val done = CompletableDeferred<Boolean>()
        runCatching { PdfPrint.print(web.createPrintDocumentAdapter("Diagram"), attributes, out) { done.complete(it) } }.onFailure { done.complete(false) }
        val ok = withTimeoutOrNull(5000) { done.await() } ?: false
        runCatching { out.close() }
        if (!ok) file.delete()
        return if (ok) file else null
    }

    /** A PDF's first page as a picture, its longer side at most pixels. */
    fun picture(pdf: File, zoom: Float, pixels: Int): Bitmap? = runCatching {
        PdfRenderer(ParcelFileDescriptor.open(pdf, ParcelFileDescriptor.MODE_READ_ONLY)).use { r ->
            r.openPage(0).use { p ->
                val density = HermeshApp.instance.resources.displayMetrics.density
                // A PDF page's size is in points, 72 an inch; the page was drawn at 96 CSS pixels an inch.
                val css = p.width * 96f / 72f
                val cssH = p.height * 96f / 72f
                val scale = min(density * zoom, pixels / max(css, cssH))
                val b = Bitmap.createBitmap(max(1, (css * scale).toInt()), max(1, (cssH * scale).toInt()), Bitmap.Config.ARGB_8888)
                b.eraseColor(android.graphics.Color.TRANSPARENT)
                p.render(b, null, null, PdfRenderer.Page.RENDER_MODE_FOR_DISPLAY)
                b
            }
        }
    }.getOrNull()

    /** The page, with Mermaid loaded, in the window of the activity in front, never shown. */
    @SuppressLint("SetJavaScriptEnabled")
    private suspend fun page(): WebView? {
        val root = Activities.current?.findViewById<ViewGroup>(android.R.id.content) ?: return null
        page?.let { web ->
            if (web.parent !== root) {
                (web.parent as? ViewGroup)?.removeView(web)
                root.addView(web, web.layoutParams)
            }
            return if (loaded?.await() == true) web else null
        }
        val ready = CompletableDeferred<Boolean>()
        loaded = ready
        val web = WebView(android.content.MutableContextWrapper(root.context))
        page = web
        web.settings.javaScriptEnabled = true
        web.settings.blockNetworkLoads = true
        web.settings.allowFileAccess = false
        web.settings.allowContentAccess = false
        web.settings.setSupportZoom(false)
        web.settings.useWideViewPort = true
        web.visibility = View.INVISIBLE
        web.webViewClient = object : WebViewClient() {
            override fun shouldInterceptRequest(view: WebView, request: WebResourceRequest): WebResourceResponse {
                val path = request.url.path?.trimStart('/') ?: ""
                val file = path.takeIf { request.url.host == HOST && (it == "index.html" || it == "mermaid.min.js") }
                    ?: return WebResourceResponse("text/plain", "utf-8", 404, "Not Found", null, null)
                val type = if (file.endsWith(".js")) "text/javascript" else "text/html"
                return WebResourceResponse(type, "utf-8", view.context.assets.open("Diagram/$file"))
            }

            override fun onPageFinished(view: WebView, url: String?) {
                // Held at one page pixel a CSS pixel whatever size it is given; otherwise growing it zooms the page.
                view.evaluateJavascript(
                    "document.head.insertAdjacentHTML('afterbegin', '<meta name=\"viewport\" content=\"width=device-width, initial-scale=1, minimum-scale=1, maximum-scale=1\">'); 1",
                ) { ready.complete(true) }
            }

            override fun onRenderProcessGone(view: WebView, detail: RenderProcessGoneDetail): Boolean {
                // The system took its process back: the next diagram loads the page again.
                if (page === view) {
                    page = null
                    loaded = null
                }
                ready.complete(false)
                (view.parent as? ViewGroup)?.removeView(view)
                view.destroy()
                return true
            }
        }
        root.addView(web, android.widget.FrameLayout.LayoutParams(1024, 768))
        web.loadUrl("https://$HOST/index.html")
        val ok = withTimeoutOrNull(10_000) { ready.await() } ?: false
        if (!ok && page === web) {
            page = null
            loaded = null
            root.removeView(web)
            web.destroy()
        }
        return if (ok) web else null
    }
}

/** The ground Mermaid draws on, light and dark (the Mac's). */
private fun diagramGround(dark: Boolean) = if (dark) Color(0xFF18181B) else Color.White

/**
 * A Mermaid diagram in a reply, as on the Mac: a bar that names it, shows its source instead and copies it, then the
 * diagram as wide as the page at most. A tap opens it large; one that cannot be drawn shows its source.
 */
@Composable
fun DiagramBlock(source: String, style: MarkdownStyle, modifier: Modifier = Modifier) {
    val p = colors
    val dark = p.dark
    val context = LocalContext.current
    val drawn by produceState<Pair<Boolean, DiagramRenderer.Drawing?>?>(
        DiagramRenderer.cached(source, dark)?.let { true to it }, source, dark,
    ) { value = true to DiagramRenderer.drawing(source, dark) }
    val drawing = drawn?.second
    var showsSource by remember { mutableStateOf(false) }
    var opened by remember { mutableStateOf(false) }
    var copied by remember { mutableStateOf(false) }
    LaunchedEffect(copied) {
        if (copied) {
            delay(1500)
            copied = false
        }
    }
    val shape = Rounded(10.dp)
    Column(
        modifier
            .fillMaxWidth()
            .clip(shape)
            .background(diagramGround(dark))
            .border(0.5.dp, p.separator, shape)
            .testTag("diagram-block"),
    ) {
        Styled(Type.caption, p.secondaryLabel) {
            Row(
                Modifier
                    .fillMaxWidth()
                    .height(30.dp)
                    .drawBehind { drawRect(p.separator, Offset(0f, size.height - 0.5.dp.toPx()), size.copy(height = 0.5.dp.toPx())) }
                    .padding(start = 12.dp),
                verticalAlignment = Alignment.CenterVertically,
            ) {
                T("Mermaid", style = Type.caption.monospaced)
                Spacer(Modifier.weight(1f).widthIn(min = 8.dp))
                if (drawing != null) {
                    Box(Modifier.fillMaxHeight().tap(id = "diagram-source") { showsSource = !showsSource }.padding(horizontal = 10.dp), contentAlignment = Alignment.Center) {
                        T(L(if (showsSource) "Diagram" else "Source"))
                    }
                }
                Row(
                    Modifier
                        .fillMaxHeight()
                        .tap(label = if (copied) L("Copied") else L("Copy Code")) {
                            (context.getSystemService(Context.CLIPBOARD_SERVICE) as ClipboardManager).setPrimaryClip(ClipData.newPlainText("Hermesh", source))
                            copied = true
                        }
                        .padding(horizontal = 10.dp),
                    horizontalArrangement = Arrangement.spacedBy(4.dp),
                    verticalAlignment = Alignment.CenterVertically,
                ) {
                    Sym(if (copied) "checkmark" else "doc.on.doc", size = 12.dp)
                    T(L("Copy"))
                }
            }
        }
        if (showsSource || (drawn != null && drawing == null)) {
            SelectionContainer {
                Box(Modifier.horizontalScroll(rememberScrollState())) {
                    CodeText(source, "mermaid", prose(style.code, 4f), Modifier.padding(horizontal = 12.dp, vertical = 10.dp))
                }
            }
            if (!showsSource) {
                T(L("This diagram could not be drawn."), Modifier.padding(start = 12.dp, end = 12.dp, bottom = 10.dp), style = Type.footnote, color = p.secondaryLabel)
            }
        } else if (drawing != null) {
            val d = LocalDensity.current
            Box(Modifier.fillMaxWidth().tap(id = "diagram-image", label = L("Diagram")) { opened = true }.padding(12.dp), contentAlignment = Alignment.Center) {
                Image(
                    drawing.image, null,
                    Modifier.widthIn(max = with(d) { drawing.image.width.toDp() }).heightIn(max = with(d) { drawing.image.height.toDp() }),
                    contentScale = ContentScale.Fit,
                )
            }
        } else {
            Box(Modifier.fillMaxWidth().heightIn(min = 120.dp), contentAlignment = Alignment.Center) { Styled(color = p.secondaryLabel) { io.hermesh.android.ui.MovingMark(15.dp, io.hermesh.android.ui.MarkMotion.SEQ, mono = true) } }
        }
    }
    val pdf = drawing?.pdf
    if (pdf != null) {
        PresentedSheet(opened, { opened = false }, id = "diagram-page") { DiagramPage(pdf, dark) { opened = false } }
    }
}

/** A diagram opened large: pinched and dragged like a photo, and shared as a document. */
@Composable
private fun DiagramPage(pdf: File, dark: Boolean, done: () -> Unit) {
    val context = LocalContext.current
    val image by produceState<ImageBitmap?>(null, pdf) { value = withContext(Dispatchers.Default) { DiagramRenderer.picture(pdf, 4f, 4000)?.asImageBitmap() } }
    Box(Modifier.fillMaxWidth().height(60.dp).padding(horizontal = 16.dp)) {
        Box(Modifier.align(Alignment.CenterStart)) { BarButton("square.and.arrow.up", L("Share")) { shareFile(context, pdf, "application/pdf") } }
        T(L("Diagram"), Modifier.align(Alignment.Center), style = Type.headline, maxLines = 1)
        Box(Modifier.align(Alignment.CenterEnd)) { DoneButton(onClick = done) }
    }
    Box(Modifier.fillMaxSize().background(diagramGround(dark)), contentAlignment = Alignment.Center) {
        image?.let { DiagramZoom(it) }
    }
}

/** A picture that fills the page at rest and grows under a pinch or a double tap, never leaving the page bare. */
@Composable
private fun DiagramZoom(image: ImageBitmap) {
    val zoom = remember { Animatable(1f) }
    val pan = remember { Animatable(Offset.Zero, Offset.VectorConverter) }
    val scope = rememberCoroutineScope()
    // As far as the grown picture can move before an edge of it comes into the page.
    fun IntSize.held(o: Offset, z: Float): Offset {
        val x = width * (z - 1) / 2
        val y = height * (z - 1) / 2
        return Offset(o.x.coerceIn(-x, x), o.y.coerceIn(-y, y))
    }
    Image(
        image, L("Diagram"),
        Modifier
            .fillMaxSize()
            .pointerInput(Unit) {
                detectTapGestures(onDoubleTap = { at ->
                    // In to where it landed, two and a half times, or back out.
                    val (z, o) = if (zoom.value > 1f) 1f to Offset.Zero
                    else 2.5f to size.held((Offset(size.width / 2f, size.height / 2f) - at) * 2.5f, 2.5f)
                    scope.launch { zoom.animateTo(z) }
                    scope.launch { pan.animateTo(o) }
                })
            }
            .pointerInput(Unit) {
                detectTransformGestures { centroid, move, scale, _ ->
                    val z = (zoom.value * scale).coerceIn(1f, 6f)
                    // The point between the fingers stays under them.
                    val c = centroid - Offset(size.width / 2f, size.height / 2f)
                    val o = c - (c - pan.value) * (z / zoom.value) + move
                    scope.launch {
                        zoom.snapTo(z)
                        pan.snapTo(size.held(o, z))
                    }
                }
            }
            .graphicsLayer {
                scaleX = zoom.value
                scaleY = zoom.value
                translationX = pan.value.x
                translationY = pan.value.y
            },
        contentScale = ContentScale.Fit,
    )
}
