package io.hermesh.android.session

import android.annotation.SuppressLint
import android.content.Context
import android.content.Intent
import android.graphics.Bitmap
import android.graphics.pdf.PdfRenderer
import android.net.Uri
import android.os.ParcelFileDescriptor
import android.webkit.WebChromeClient
import android.webkit.WebResourceRequest
import android.webkit.WebResourceResponse
import android.webkit.WebView
import android.webkit.WebViewClient
import androidx.compose.animation.core.animateFloatAsState
import androidx.compose.foundation.Image
import androidx.compose.foundation.background
import androidx.compose.foundation.horizontalScroll
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ColumnScope
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.WindowInsets
import androidx.compose.foundation.layout.asPaddingValues
import androidx.compose.foundation.layout.aspectRatio
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.navigationBarsPadding
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.statusBars
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.lazy.rememberLazyListState
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.text.BasicTextField
import androidx.compose.foundation.text.selection.SelectionContainer
import androidx.compose.foundation.verticalScroll
import androidx.compose.runtime.Composable
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.rememberUpdatedState
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.rotate
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.SolidColor
import androidx.compose.ui.graphics.asImageBitmap
import androidx.compose.ui.graphics.graphicsLayer
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.text.AnnotatedString
import androidx.compose.ui.text.SpanStyle
import androidx.compose.ui.text.buildAnnotatedString
import androidx.compose.ui.text.font.FontStyle
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.text.withStyle
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import androidx.compose.ui.viewinterop.AndroidView
import hermesh.session.v1.SessionOuterClass.AttachmentRef
import hermesh.session.v1.SessionOuterClass.FileContentKind
import hermesh.session.v1.SessionOuterClass.FileNow
import hermesh.session.v1.SessionOuterClass.ListFilesResponse
import hermesh.session.v1.SessionOuterClass.ReadFileResponse
import io.hermesh.android.AppAPI
import io.hermesh.android.AppModel
import io.hermesh.android.LocalModel
import io.hermesh.android.Route
import io.hermesh.android.listFiles
import io.hermesh.android.readFile
import io.hermesh.android.readWholeFile
import io.hermesh.android.sharedSession
import io.hermesh.android.sheets.folderName
import io.hermesh.android.ui.BarButton
import io.hermesh.android.ui.BarHeight
import io.hermesh.android.ui.Capsule
import io.hermesh.android.ui.Divider
import io.hermesh.android.ui.GroupCard
import io.hermesh.android.ui.MenuItem
import io.hermesh.android.ui.PageBar
import io.hermesh.android.ui.PresentedSheet
import io.hermesh.android.ui.PullDownMenu
import io.hermesh.android.ui.Rounded
import io.hermesh.android.ui.Sym
import io.hermesh.android.ui.T
import io.hermesh.android.ui.Type
import io.hermesh.android.ui.colors
import io.hermesh.android.ui.copyText
import io.hermesh.android.ui.glass
import io.hermesh.android.ui.medium
import io.hermesh.android.ui.monospaced
import io.hermesh.android.ui.monospacedDigits
import io.hermesh.android.ui.previewFile
import io.hermesh.android.ui.semibold
import io.hermesh.android.ui.separatorInset
import io.hermesh.android.ui.shareFile
import io.hermesh.android.ui.tap
import io.hermesh.kit.APIError
import io.hermesh.kit.L
import io.hermesh.sessions.FileView
import io.hermesh.sessions.fileAppearance
import io.hermesh.sessions.fileBaseName
import io.hermesh.sessions.fileView
import io.hermesh.sessions.isSessionImage
import io.hermesh.sessions.pageTabTitle
import io.hermesh.sessions.splitFileName
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.launch
import kotlinx.coroutines.runBlocking
import kotlinx.coroutines.withContext
import java.io.File
import java.util.UUID

// A session's files, as pages of their own (docs/session-files.md): a file a reply names, as its turn left it or as
// it is now; the session's folder a level at a time; the tree pulled up from a file's foot; an attachment the owner
// sent. A port of SessionFiles.swift's SessionFileContent, SessionFilePage, SessionFolderPage and SessionPageWeb, and
// SessionSidePanel.swift's SessionTree, SessionTreeSheet and SessionAttachmentPage.

private fun dirOf(path: String) = if ('/' in path) path.substringBeforeLast('/') else ""

/** A page that is not a list: its bar over content that keeps clear of it, a bar at its foot when it has one. */
@Composable
private fun FilePageFrame(
    title: String?,
    id: String,
    principal: (@Composable () -> Unit)? = null,
    trailing: (@Composable androidx.compose.foundation.layout.RowScope.() -> Unit)? = null,
    bottom: (@Composable () -> Unit)? = null,
    content: @Composable () -> Unit,
) {
    val p = colors
    val top = WindowInsets.statusBars.asPaddingValues().calculateTopPadding() + BarHeight
    Box(Modifier.fillMaxSize().background(p.background).testTag(id)) {
        Column(Modifier.fillMaxSize().padding(top = top)) {
            Box(Modifier.weight(1f).fillMaxWidth(), contentAlignment = Alignment.Center) { content() }
            if (bottom != null) bottom() else Spacer(Modifier.navigationBarsPadding())
        }
        PageBar(title, p.background, trailing = trailing, principal = principal)
    }
}

/** Why a file is not shown. */
@Composable
fun FileCard(name: String, text: String, action: (@Composable () -> Unit)? = null) {
    val p = colors
    Column(Modifier.padding(24.dp).testTag("file-card"), horizontalAlignment = Alignment.CenterHorizontally, verticalArrangement = Arrangement.spacedBy(8.dp)) {
        Sym("doc", 34.dp, color = p.tertiaryLabel)
        T(name, style = Type.body.medium)
        T(text, style = Type.footnote, color = p.secondaryLabel, align = TextAlign.Center)
        action?.invoke()
    }
}

/** A session's file as a file here, in the cache's shared folder: for the app that shows its kind, and Share. */
suspend fun sessionFileCopy(context: Context, api: AppAPI, sessionID: String, run: String, path: String): Pair<File, String> {
    val (data, mime) = api.readWholeFile(sessionID, run, path)
    return withContext(Dispatchers.IO) {
        val dir = File(context.cacheDir, "shared/session-files/${UUID.randomUUID()}").apply { mkdirs() }
        File(dir, fileBaseName(path).ifEmpty { "file" }).apply { writeBytes(data) } to mime
    }
}

/** Share… and Copy Path: the menu a file's ⋯ opens on its page. */
private fun sessionFileMenu(context: Context, model: AppModel, scope: kotlinx.coroutines.CoroutineScope, sessionID: String, run: String, path: String, folder: String) = listOf(
    MenuItem.Action(L("Share…"), "square.and.arrow.up", id = "file-share") {
        scope.launch {
            val api = model.api ?: return@launch
            val (f, mime) = runCatching { sessionFileCopy(context, api, sessionID, run, path) }.getOrNull() ?: return@launch
            shareFile(context, f, mime.ifEmpty { "application/octet-stream" })
        }
    },
    MenuItem.Action(L("Copy Path"), "doc.on.doc", id = "file-copy-path") { copyText(context, SessionImageStore.fullPath(folder, path), model) },
)

// A file's content

private val quickLooks = setOf(FileView.Image, FileView.Pdf, FileView.Media, FileView.Office, FileView.Other)

/**
 * What a file shows as: its own code and text, Markdown as it reads, a page as it runs; a picture, a PDF's pages;
 * the rest handed to the app that shows its kind (iOS's Quick Look). At its foot, the bar that says when a reply's
 * file is as its turn left it.
 */
@Composable
fun SessionFileContent(
    sessionID: String,
    path: String,
    line: Int?,
    endLine: Int?,
    turnRun: String,
    run: String,
    setRun: (String) -> Unit,
    source: Boolean,
    onFolder: (String) -> Unit = {},
    onTitle: (String) -> Unit = {},
) {
    val model = LocalModel.current
    val context = LocalContext.current
    val name = fileBaseName(path)
    val view = fileView(path)
    var read by remember(run, path) { mutableStateOf<Result<ReadFileResponse>?>(null) }
    var local by remember(run, path) { mutableStateOf<Pair<File, String>?>(null) }
    val docFiles = remember(sessionID) { SessionFilesModel(sessionID, model.api) }
    docFiles.api = model.api
    LaunchedEffect(run, path) {
        val api = model.api ?: return@LaunchedEffect
        read = try {
            Result.success(api.readFile(sessionID, run, path))
        } catch (e: CancellationException) {
            throw e
        } catch (e: Exception) {
            Result.failure(e)
        }
        read?.getOrNull()?.let { res ->
            onFolder(res.folder)
            if (view in quickLooks && view != FileView.Image) local = runCatching { sessionFileCopy(context, api, sessionID, run, res.path.ifEmpty { path }) }.getOrNull()
        }
    }
    SessionLightboxHost(docFiles)

    fun errorText(e: Throwable): String = when ((e as? APIError)?.code) {
        "not_found" -> L("File not found")
        "permission_denied" ->
            if (model.sharedSession(sessionID) == null) L("This file is outside the session’s folder and can’t be opened here")
            else L("This file isn’t part of the shared session and can’t be opened here")
        "unavailable", "deadline_exceeded" -> L("%@ can’t be reached right now", model.machineName(model.session(sessionID)?.machineId ?: ""))
        else -> e.message ?: ""
    }

    Column(Modifier.fillMaxSize()) {
        Box(Modifier.weight(1f).fillMaxWidth(), contentAlignment = Alignment.Center) {
            val r = read
            val res = r?.getOrNull()
            when {
                r == null -> io.hermesh.android.ui.ActivityIndicator()
                res == null -> FileCard(name, errorText(r.exceptionOrNull()!!))
                else -> {
                    val filePath = res.path.ifEmpty { path }
                    when {
                        view == FileView.Page -> key(run) { SessionPageWeb(sessionID, run, filePath, onTitle) }
                        view == FileView.Svg && !source -> key(run) { SessionPageWeb(sessionID, run, filePath) }
                        view == FileView.Image -> {
                            val image = remember(res) { if (res.image.isEmpty) null else SessionImageStore.decode(res.image.toByteArray(), 4096)?.image }
                            if (image != null) ZoomableImage(image, isCurrent = true, onZoom = {}, dismiss = {})
                            else FileCard(name, L("This file isn’t text, so it isn’t shown here"))
                        }
                        view in quickLooks -> {
                            val got = local
                            when {
                                got == null -> io.hermesh.android.ui.ActivityIndicator()
                                view == FileView.Pdf -> PdfPages(got.first)
                                else -> FileCard(name, sessionFileSizeText(res.size)) {
                                    T(
                                        L("Open"),
                                        Modifier.padding(top = 6.dp).background(colors.fill2, Capsule).tap(id = "file-open") { previewFile(context, got.first, got.second) }
                                            .padding(horizontal = 16.dp, vertical = 8.dp),
                                        style = Type.subheadline.medium, color = colors.accent,
                                    )
                                }
                            }
                        }
                        res.kind == FileContentKind.FILE_CONTENT_KIND_BINARY -> FileCard(name, L("This file isn’t text, so it isn’t shown here"))
                        res.kind == FileContentKind.FILE_CONTENT_KIND_TOO_LARGE ->
                            FileCard(name, L("This file is %@, too large to show here", android.text.format.Formatter.formatShortFileSize(context, res.size)))
                        view == FileView.Markdown && !source && line == null -> {
                            CompositionLocalProvider(LocalSessionFiles provides docFiles, LocalFilesRun provides run) {
                                Column(Modifier.fillMaxSize().verticalScroll(rememberScrollState()).padding(horizontal = 20.dp, vertical = 13.dp).testTag("file-markdown")) {
                                    MarkdownText(res.text, Modifier.fillMaxWidth(), basePath = dirOf(filePath))
                                }
                            }
                        }
                        else -> CodePage(res.text, name, line?.let { it..maxOf(it, endLine ?: it) })
                    }
                }
            }
        }
        read?.getOrNull()?.let { VersionBar(it, run, turnRun, setRun) }
    }
}

/** What a turn's file is against the folder now, and the way to the other, as on the Mac. */
@Composable
private fun VersionBar(res: ReadFileResponse, run: String, turnRun: String, setRun: (String) -> Unit) {
    val p = colors
    var text: String? = null
    var action: Pair<String, String>? = null
    if (run.isNotEmpty() && res.turn > 0) {
        when (res.now) {
            FileNow.FILE_NOW_CHANGED -> {
                text = L("This is the file as turn %u left it; it has changed since", res.turn)
                action = L("Show Current Version") to ""
            }
            FileNow.FILE_NOW_GONE -> text = L("This is the file as turn %u left it; it has since been deleted", res.turn)
            FileNow.FILE_NOW_UNKNOWN -> text = L("The workspace was released; this is the file as turn %u left it", res.turn)
            else -> {}
        }
    } else if (run.isEmpty() && turnRun.isNotEmpty()) {
        text = L("This is the current version")
        action = L("Show Version at Reply") to turnRun
    }
    text ?: return
    Column(Modifier.fillMaxWidth().background(p.secondaryBackground).testTag("file-version")) {
        Divider()
        Row(Modifier.fillMaxWidth().padding(horizontal = 16.dp, vertical = 10.dp), horizontalArrangement = Arrangement.spacedBy(12.dp), verticalAlignment = Alignment.CenterVertically) {
            T(text, Modifier.weight(1f), style = Type.footnote, color = p.secondaryLabel)
            action?.let { (title, to) ->
                T(
                    title,
                    Modifier.background(p.fill2, Capsule).tap(id = "file-version-switch") { setRun(to) }.padding(horizontal = 12.dp, vertical = 7.dp),
                    style = Type.footnote, color = p.accent,
                )
            }
        }
    }
}

/** Code in numbered lines, the lines a reply pointed at marked and brought into view. */
@Composable
fun CodePage(text: String, name: String, target: IntRange?) {
    val p = colors
    val ext = name.substringAfterLast('.', "").lowercase()
    val lang = ext.ifEmpty { name.lowercase() }
    val code = remember(text) { expandTabs(text.replace("\r\n", "\n").removeSuffix("\n")) }
    val lines = remember(code) { code.split('\n') }
    var colored by remember(code, lang) { mutableStateOf(Highlighter.cached(code, lang)) }
    LaunchedEffect(code, lang) { if (colored == null) colored = Highlighter.lines(code, lang) }
    val tokens = colored?.takeIf { it.size == lines.size }
    val widest = lines.size.toString().length
    val state = rememberLazyListState()
    LaunchedEffect(target) {
        val t = target ?: return@LaunchedEffect
        state.scrollToItem((t.first - 1 - 6).coerceAtLeast(0))
    }
    val style = Type.footnote.monospaced
    SelectionContainer(Modifier.testTag("file-code")) {
        LazyColumn(Modifier.fillMaxSize(), state = state, contentPadding = PaddingValues(horizontal = 13.dp, vertical = 13.dp)) {
            items(lines.size) { i ->
                Row(
                    Modifier.fillMaxWidth().background(if (target != null && (i + 1) in target) p.target else Color.Transparent).padding(vertical = 1.5.dp),
                    horizontalArrangement = Arrangement.spacedBy(13.dp),
                ) {
                    T((i + 1).toString().padStart(widest, ' '), style = style, color = p.tertiaryLabel)
                    T(tokens?.let { lineText(it[i], p.dark) } ?: AnnotatedString(lines[i]), Modifier.weight(1f), style = style.copy(lineHeight = style.lineHeight))
                }
            }
        }
    }
}

private fun lineText(tokens: List<Highlighter.Token>, dark: Boolean): AnnotatedString = buildAnnotatedString {
    for (t in tokens) {
        withStyle(
            SpanStyle(
                color = (if (dark) t.dark else t.light) ?: Color.Unspecified,
                fontStyle = if (t.style and 1 != 0) FontStyle.Italic else null,
                fontWeight = if (t.style and 2 != 0) FontWeight.Bold else null,
            ),
        ) { append(t.text) }
    }
}

/** A PDF's pages, one under another, as wide as the page. */
@Composable
internal fun PdfPages(file: File) {
    val renderer = remember(file) { runCatching { PdfRenderer(ParcelFileDescriptor.open(file, ParcelFileDescriptor.MODE_READ_ONLY)) }.getOrNull() }
    androidx.compose.runtime.DisposableEffect(renderer) { onDispose { renderer?.close() } }
    renderer ?: return FileCard(file.name, L("This file isn’t text, so it isn’t shown here"))
    val context = LocalContext.current
    val width = context.resources.displayMetrics.widthPixels
    LazyColumn(Modifier.fillMaxSize().background(colors.secondaryBackground).testTag("file-quicklook"), contentPadding = PaddingValues(12.dp), verticalArrangement = Arrangement.spacedBy(12.dp)) {
        items(renderer.pageCount) { i ->
            val bitmap by androidx.compose.runtime.produceState<androidx.compose.ui.graphics.ImageBitmap?>(null, renderer, i) {
                value = withContext(Dispatchers.Default) {
                    synchronized(renderer) {
                        renderer.openPage(i).use { page ->
                            val w = width
                            val h = (w.toFloat() * page.height / page.width).toInt()
                            val b = Bitmap.createBitmap(w, h, Bitmap.Config.ARGB_8888)
                            b.eraseColor(android.graphics.Color.WHITE)
                            page.render(b, null, null, PdfRenderer.Page.RENDER_MODE_FOR_DISPLAY)
                            b.asImageBitmap()
                        }
                    }
                }
            }
            val b = bitmap
            if (b != null) Image(b, null, Modifier.fillMaxWidth().aspectRatio(b.width.toFloat() / b.height))
            else Box(Modifier.fillMaxWidth().aspectRatio(0.707f).background(Color.White))
        }
    }
}

// A page, offline, reading its own folder

/** The kinds a page may load from its folder: no dotfiles, nothing else (the Mac's rule). */
private val webKinds = Regex("(?i)\\.(html?|css|js|mjs|json|map|png|jpe?g|gif|webp|svg|ico|avif|woff2?|ttf|otf|mp4|webm|mp3|wav|m4a|ogg|txt|csv|wasm)$")

/** Where a session's page is served in the web view: a name of the app's own that never reaches the network. */
private const val PAGE_HOST = "hermesh-file.invalid"

private fun pageUrl(sessionID: String, run: String, path: String) =
    Uri.Builder().scheme("https").authority(PAGE_HOST).appendPath("files").appendPath(sessionID).appendPath(run.ifEmpty { "-" })
        .apply { path.split('/').forEach { appendPath(it) } }.build().toString()

/**
 * A session's page as it runs: a web view that keeps nothing and loads nothing from the network, reading the page's
 * folder from the session's machine. A web address it links opens in the browser when tapped.
 */
@SuppressLint("SetJavaScriptEnabled")
@Composable
fun SessionPageWeb(sessionID: String, run: String, path: String, onTitle: (String) -> Unit = {}) {
    val model = LocalModel.current
    val title by rememberUpdatedState(onTitle)
    val base = dirOf(path).let { if (it.isEmpty()) "" else "$it/" }
    AndroidView(
        factory = { ctx ->
            WebView(ctx).apply {
                settings.javaScriptEnabled = true
                settings.domStorageEnabled = false
                settings.allowFileAccess = false
                settings.allowContentAccess = false
                settings.cacheMode = android.webkit.WebSettings.LOAD_NO_CACHE
                tag = "file-page"
                fun file(u: Uri): String? {
                    if (u.scheme != "https" || u.host != PAGE_HOST) return null
                    val parts = u.pathSegments
                    if (parts.size < 4 || parts[0] != "files" || parts[1] != sessionID || parts[2] != run.ifEmpty { "-" }) return null
                    val rel = parts.drop(3).joinToString("/")
                    if (!rel.startsWith(base) || rel.split('/').any { it.isEmpty() || it.startsWith(".") } || !webKinds.containsMatchIn(rel)) return null
                    return rel
                }
                webViewClient = object : WebViewClient() {
                    override fun shouldInterceptRequest(view: WebView, request: WebResourceRequest): WebResourceResponse {
                        val rel = file(request.url) ?: return WebResourceResponse("text/plain", "utf-8", 404, "Not Found", emptyMap(), "".byteInputStream())
                        val api = model.api ?: return WebResourceResponse("text/plain", "utf-8", 503, "Unavailable", emptyMap(), "".byteInputStream())
                        return try {
                            val (data, mime) = runBlocking { api.readWholeFile(sessionID, run, rel) }
                            val headers = mapOf(
                                // Scripts and forms, nothing from anywhere but its folder.
                                "Content-Security-Policy" to "default-src https://$PAGE_HOST data: blob: 'unsafe-inline' 'unsafe-eval'; form-action 'none'",
                                "Access-Control-Allow-Origin" to "*",
                                "Cache-Control" to "no-store",
                            )
                            val type = mime.ifEmpty { "application/octet-stream" }
                            WebResourceResponse(type.substringBefore(';'), if (type.startsWith("text/")) "utf-8" else null, 200, "OK", headers, data.inputStream())
                        } catch (_: Exception) {
                            WebResourceResponse("text/plain", "utf-8", 404, "Not Found", emptyMap(), "".byteInputStream())
                        }
                    }

                    override fun shouldOverrideUrlLoading(view: WebView, request: WebResourceRequest): Boolean {
                        val u = request.url
                        if (file(u) != null || u.scheme == "about") return false
                        if ((u.scheme == "https" || u.scheme == "http") && request.hasGesture()) {
                            runCatching { context.startActivity(Intent(Intent.ACTION_VIEW, u).addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)) }
                        }
                        return true
                    }

                    override fun onPageStarted(view: WebView, url: String?, favicon: Bitmap?) = title("")
                }
                webChromeClient = object : WebChromeClient() {
                    override fun onReceivedTitle(view: WebView, t: String?) {
                        val s = t?.trim() ?: ""
                        // With no <title>, the web view names the page by its address: that is no title.
                        title(if (s.contains(PAGE_HOST) || s.startsWith("https:")) "" else s)
                    }
                }
                loadUrl(pageUrl(sessionID, run, path))
            }
        },
        modifier = Modifier.fillMaxSize().testTag("file-page"),
        onRelease = { it.destroy() },
    )
}

/** An attached page (or an SVG): a single file, run with nothing beside it and nothing from the network. */
@SuppressLint("SetJavaScriptEnabled")
@Composable
private fun AttachmentWeb(data: ByteArray, mime: String, onTitle: (String) -> Unit) {
    val title by rememberUpdatedState(onTitle)
    AndroidView(
        factory = { ctx ->
            WebView(ctx).apply {
                settings.javaScriptEnabled = true
                settings.allowFileAccess = false
                settings.allowContentAccess = false
                settings.blockNetworkLoads = true
                webViewClient = object : WebViewClient() {
                    override fun shouldOverrideUrlLoading(view: WebView, request: WebResourceRequest) = true
                }
                webChromeClient = object : WebChromeClient() {
                    override fun onReceivedTitle(view: WebView, t: String?) {
                        val s = t?.trim() ?: ""
                        title(if (s.startsWith("data:") || s.startsWith("about:")) "" else s)
                    }
                }
                loadDataWithBaseURL("about:blank", data.decodeToString(), mime, "utf-8", null)
            }
        },
        modifier = Modifier.fillMaxSize().testTag("file-page"),
        onRelease = { it.destroy() },
    )
}

@Composable
private fun <T> key(k: Any?, content: @Composable () -> T): T = androidx.compose.runtime.key(k) { content() }

// A file's page

/**
 * A file's page, pushed: the file, its name at the top (and, for a page, its folder under it, as it has no tree), ⋯
 * with Share… and Copy Path; at the foot, the bar that pulls the folder's tree up (not for a page). A file picked in
 * the tree opens here; a page picked there is pushed.
 */
@Composable
fun SessionFilePage(sessionID: String, run: String, path: String, line: Int, endLine: Int) {
    val model = LocalModel.current
    val context = LocalContext.current
    val scope = rememberCoroutineScope()
    var path by rememberSaveable { mutableStateOf(path) }
    var line by rememberSaveable { mutableStateOf(line.takeIf { it > 0 }) }
    var endLine by rememberSaveable { mutableStateOf(endLine.takeIf { it > 0 }) }
    var turnRun by rememberSaveable { mutableStateOf(run) }
    var run by rememberSaveable { mutableStateOf(run) }
    var source by rememberSaveable { mutableStateOf(false) }
    var pageTitle by remember { mutableStateOf("") }
    var folder by remember { mutableStateOf("") }
    var drawer by remember { mutableStateOf(false) }
    val files = model.sessionFiles.model(sessionID, model.api)
    LaunchedEffect(run, path) { pageTitle = "" }
    val view = fileView(path)
    val name = fileBaseName(path)
    val dir = dirOf(path)
    val pageLabel = pageTabTitle(path, pageTitle)
    val pageSubtitle = if (pageTitle.isNotBlank()) path else if (dir.isEmpty()) "" else "$dir/"
    val sourceable = view == FileView.Markdown || view == FileView.Svg

    fun open(picked: String) {
        when {
            isSessionImage(picked) -> files.lightbox = SessionLightboxPresentation(
                sessionID, model.session(sessionID)?.machineId ?: "", "", listOf(LightboxItem.File(ReplyImageItem(picked, ""))), 0,
            )
            fileView(picked) == FileView.Page -> model.path = model.path + Route.SessionFile(sessionID, "", picked, 0, 0)
            else -> {
                path = picked
                run = ""
                turnRun = ""
                line = null
                endLine = null
                source = false
            }
        }
    }

    FilePageFrame(
        title = if (view == FileView.Page) null else name,
        id = "session-file-page",
        principal = if (view == FileView.Page) ({
            Column(horizontalAlignment = Alignment.CenterHorizontally) {
                T(pageLabel, style = Type.subheadline.semibold, maxLines = 1)
                if (pageSubtitle.isNotEmpty()) T(pageSubtitle, style = Type.caption2, color = colors.secondaryLabel, maxLines = 1, overflow = TextOverflow.StartEllipsis)
            }
        }) else null,
        trailing = {
            if (sourceable) {
                BarButton(if (source) "eye" else "chevron.left.forwardslash.chevron.right", if (source) L("Preview") else L("Source"), "file-source") { source = !source }
            }
            PullDownMenu({ sessionFileMenu(context, model, scope, sessionID, run, path, folder) }) { show -> BarButton("ellipsis", L("More"), "file-more", onClick = show) }
        },
        bottom = if (view != FileView.Page && model.sharedSession(sessionID) == null) ({ SessionFileDrawerBar(model.session(sessionID)?.projectId ?: "", dir) { drawer = true } }) else null,
    ) {
        androidx.compose.runtime.key(path) {
            SessionFileContent(sessionID, path, line, endLine, turnRun, run, { run = it }, source, onFolder = { folder = it }, onTitle = { pageTitle = it })
        }
    }
    SessionLightboxHost(files)
    PresentedSheet(drawer, { drawer = false }, id = "file-tree-sheet") {
        SessionTreeSheet(sessionID, path, close = { drawer = false }) { picked ->
            drawer = false
            open(picked)
        }
    }
}

/** The folder's tree, a pull away: the glass bar at the foot of a file's page says where the file is. */
@Composable
fun SessionFileDrawerBar(project: String, dir: String, action: () -> Unit) {
    val p = colors
    val place = listOf(project, dir).filter { it.isNotEmpty() }.joinToString("/")
    Box(Modifier.fillMaxWidth().navigationBarsPadding().padding(horizontal = 10.dp, vertical = 6.dp)) {
        Row(
            Modifier.fillMaxWidth().height(50.dp).glass(Capsule).tap(id = "file-drawer", onClick = action).padding(horizontal = 16.dp),
            horizontalArrangement = Arrangement.spacedBy(11.dp),
            verticalAlignment = Alignment.CenterVertically,
        ) {
            Sym("list.bullet.indent", 17.dp, color = p.accent)
            Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(1.dp)) {
                T(L("Project Files"), style = Type.subheadline.semibold, color = p.label)
                if (place.isNotEmpty()) T(place, style = Type.caption.monospaced, color = p.secondaryLabel, maxLines = 1, overflow = TextOverflow.StartEllipsis)
            }
            Sym("chevron.up", 13.dp, color = p.tertiaryLabel)
        }
    }
}

// The tree

/** A file's name: its stem, a softened test or role suffix, and its extension muted (`stem + sub + ext == name`). */
@Composable
fun sessionFileNameText(name: String, dir: Boolean, active: Boolean = false): AnnotatedString {
    val p = colors
    if (active) return buildAnnotatedString { withStyle(SpanStyle(color = p.accent, fontWeight = FontWeight.Medium)) { append(name) } }
    if (dir) return buildAnnotatedString { withStyle(SpanStyle(color = p.label, fontWeight = FontWeight.Medium)) { append(name) } }
    val parts = splitFileName(name)
    return buildAnnotatedString {
        withStyle(SpanStyle(color = p.label)) { append(parts.stem) }
        if (parts.sub.isNotEmpty()) withStyle(SpanStyle(color = p.secondaryLabel)) { append(parts.sub) }
        if (parts.ext.isNotEmpty()) withStyle(SpanStyle(color = p.tertiaryLabel)) { append(parts.ext) }
    }
}

/**
 * The session's folder as it is now, folders opening in place: folders first, then files; the file in front marked.
 * sizes: files with their sizes.
 */
@Composable
fun SessionTree(files: SessionFilesModel, activePath: String?, sizes: Boolean = false, modifier: Modifier = Modifier, pick: (String) -> Unit) {
    val p = colors
    val rows = files.treeRows
    val state = rememberLazyListState()
    LaunchedEffect(activePath) {
        files.reveal(activePath ?: "")
        if (activePath != null) {
            kotlinx.coroutines.delay(150)
            val i = files.treeRows.indexOfFirst { it.path == activePath }
            if (i >= 0) state.scrollToItem((i - 4).coerceAtLeast(0))
        }
    }
    val root = files.dirs[""]
    LazyColumn(modifier.fillMaxSize().testTag("file-tree"), state = state, contentPadding = PaddingValues(horizontal = 8.dp, vertical = 4.dp)) {
        root?.getOrNull()?.takeIf { it.folderGone }?.let { r ->
            item("gone") { T(L("The workspace was released; these are the files as turn %u left them", r.turn), Modifier.padding(horizontal = 14.dp, vertical = 6.dp), style = Type.footnote, color = p.secondaryLabel) }
        }
        root?.exceptionOrNull()?.let { e -> item("error") { T(e.message ?: "", Modifier.padding(14.dp), style = Type.footnote, color = p.secondaryLabel) } }
        items(rows, key = { it.path }) { r ->
            val on = r.path == activePath
            val open = r.dir && r.path in files.expanded
            val turn by animateFloatAsState(if (open) 90f else 0f, label = "tree-chevron")
            Box {
                Row(
                    Modifier.fillMaxWidth().heightIn(min = 38.dp)
                        .background(if (on) p.accent.copy(alpha = 0.13f) else Color.Transparent, Rounded(10.dp))
                        .tap(id = "tree-${r.path}") { if (r.dir) files.toggleDir(r.path) else pick(r.path) }
                        .padding(start = (8 + r.depth * 14).dp, end = 10.dp)
                        .graphicsLayer { alpha = if (r.dimmed && !on) 0.68f else 1f },
                    horizontalArrangement = Arrangement.spacedBy(7.dp),
                    verticalAlignment = Alignment.CenterVertically,
                ) {
                    Box(Modifier.width(13.dp), contentAlignment = Alignment.Center) {
                        if (r.dir) Sym("chevron.forward", 10.dp, Modifier.rotate(turn), color = p.tertiaryLabel)
                    }
                    Box(Modifier.width(20.dp), contentAlignment = Alignment.Center) { SessionFileIcon(r.name, r.dir, open, 17.dp) }
                    T(sessionFileNameText(r.name, r.dir, on), Modifier.weight(1f), style = Type.subheadline, maxLines = 1, overflow = TextOverflow.MiddleEllipsis)
                    if (sizes && !r.dir) T(r.sizeLabel, style = Type.caption.monospaced, color = p.tertiaryLabel)
                }
                // The guides of the folders it is in.
                for (d in 1..r.depth) Box(Modifier.padding(start = (14 + (d - 1) * 14).dp).width(1.dp).height(38.dp).background(p.separator))
            }
        }
    }
}

/** The tree pulled up over a file's page, the file marked and its folders open. */
@Composable
fun ColumnScope.SessionTreeSheet(sessionID: String, activePath: String, close: () -> Unit, pick: (String) -> Unit) {
    val model = LocalModel.current
    val p = colors
    val files = model.sessionFiles.model(sessionID, model.api)
    val project = model.session(sessionID)?.projectId ?: ""
    val place = listOf(project, dirOf(activePath)).filter { it.isNotEmpty() }.joinToString("/")
    Row(Modifier.fillMaxWidth().padding(start = 20.dp, end = 20.dp, top = 18.dp, bottom = 8.dp), verticalAlignment = Alignment.CenterVertically) {
        Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(2.dp)) {
            T(L("Project Files"), style = Type.headline)
            if (place.isNotEmpty()) T(place, style = Type.caption.monospaced, color = p.secondaryLabel, maxLines = 1, overflow = TextOverflow.StartEllipsis)
        }
        Box(Modifier.size(34.dp).glass(CircleShape).tap(label = L("Close"), onClick = close), contentAlignment = Alignment.Center) {
            Sym("chevron.down", 14.dp, color = p.label)
        }
    }
    Divider()
    SessionTree(files, activePath, sizes = true, modifier = Modifier.weight(1f), pick = pick)
}

// The session's folder

/**
 * A folder of the session's, as it is now, a level at a time: folders first, then files; a folder opens a page of
 * its own, a file its page. When the worktree is gone, as the last turn left it.
 */
@Composable
fun SessionFolderPage(sessionID: String, dir: String) {
    val model = LocalModel.current
    val p = colors
    var list by remember(sessionID, dir) { mutableStateOf<Result<ListFilesResponse>?>(null) }
    var query by rememberSaveable { mutableStateOf("") }
    val files = model.sessionFiles.model(sessionID, model.api)
    suspend fun load() {
        val api = model.api ?: return
        list = try {
            Result.success(api.listFiles(sessionID, "", dir))
        } catch (e: CancellationException) {
            throw e
        } catch (e: Exception) {
            Result.failure(e)
        }
    }
    LaunchedEffect(sessionID, dir) { load() }
    val title = if (dir.isEmpty()) L("Project Files") else fileBaseName(dir)
    val res = list?.getOrNull()
    if (res == null) {
        FilePageFrame(title, "session-folder-page") {
            val e = list?.exceptionOrNull()
            if (e == null) io.hermesh.android.ui.ActivityIndicator() else FileCard(title, e.message ?: "")
        }
        return
    }
    val q = query.trim().lowercase()
    val filtered = res.entriesList.filter { q.isEmpty() || it.name.lowercase().contains(q) }
    val dirs = filtered.filter { it.dir }
    val fileEntries = filtered.filter { !it.dir }
    val showFilter = res.entriesCount >= 5 || q.isNotEmpty()
    val hasTopCard = showFilter || res.folderGone

    fun jump(target: String) {
        val route = Route.SessionFolder(sessionID, target)
        val i = model.path.indexOf(route)
        val last = model.path.indexOfLast { it is Route.SessionFolder && it.session == sessionID }
        model.path = when {
            i >= 0 -> model.path.subList(0, i + 1)
            last >= 0 -> model.path.toMutableList().also { it[last] = route }
            else -> model.path + route
        }
    }

    @Composable
    fun trail() {
        val rootLabel = model.session(sessionID)?.projectId?.takeIf { it.isNotEmpty() }?.let { folderName(it) }
            ?: res.folder.takeIf { it.isNotEmpty() }?.let { folderName(it) } ?: L("Project Files")
        val parts = if (dir.isEmpty()) emptyList() else dir.split('/')
        val summary = when {
            dirs.isNotEmpty() && fileEntries.isNotEmpty() -> L("%lld folders · %lld files", dirs.size, fileEntries.size)
            dirs.isNotEmpty() -> L("%lld folders", dirs.size)
            else -> L("%lld files", fileEntries.size)
        }
        val crumbs = rememberScrollState()
        LaunchedEffect(crumbs.maxValue) { crumbs.scrollTo(crumbs.maxValue) }
        Row(Modifier.fillMaxWidth().padding(start = 20.dp, end = 20.dp, bottom = 7.dp), verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(8.dp)) {
            Row(Modifier.weight(1f).horizontalScroll(crumbs), horizontalArrangement = Arrangement.spacedBy(4.dp)) {
                val st = Type.caption.monospaced
                if (parts.isEmpty()) T(rootLabel, style = st.semibold, color = p.label)
                else T(rootLabel, Modifier.tap { jump("") }, style = st, color = p.secondaryLabel)
                parts.forEachIndexed { i, seg ->
                    T("/", style = st, color = p.quaternaryLabel)
                    if (i == parts.size - 1) T(seg, style = st.semibold, color = p.label)
                    else T(seg, Modifier.tap { jump(parts.subList(0, i + 1).joinToString("/")) }, style = st, color = p.secondaryLabel)
                }
            }
            T(summary, style = Type.caption2.monospacedDigits, color = p.tertiaryLabel, maxLines = 1)
        }
    }

    @Composable
    fun countHeader(title: String, n: Int) {
        Row(Modifier.fillMaxWidth().padding(start = 20.dp, end = 20.dp, bottom = 7.dp)) {
            T(title, Modifier.weight(1f), style = Type.headline, color = p.secondaryLabel)
            T("$n", style = Type.headline.monospacedDigits, color = p.tertiaryLabel)
        }
    }

    @Composable
    fun entryRow(e: hermesh.session.v1.SessionOuterClass.FileEntry) {
        val path = if (res.dir.isEmpty()) e.name else "${res.dir}/${e.name}"
        val dimmed = fileAppearance(e.name, e.dir).dimmed
        Row(
            Modifier.fillMaxWidth().heightIn(min = 44.dp)
                .tap(id = "folder-entry-${e.name}", pressedAlpha = 0.5f) {
                    if (!e.dir && isSessionImage(path)) {
                        files.lightbox = SessionLightboxPresentation(sessionID, model.session(sessionID)?.machineId ?: "", "", listOf(LightboxItem.File(ReplyImageItem(path, ""))), 0)
                    } else {
                        model.path = model.path + if (e.dir) Route.SessionFolder(sessionID, path) else Route.SessionFile(sessionID, "", path, 0, 0)
                    }
                }
                .padding(horizontal = 16.dp, vertical = 9.dp)
                .graphicsLayer { alpha = if (dimmed) 0.68f else 1f }
                .separatorInset(49.dp),
            horizontalArrangement = Arrangement.spacedBy(11.dp),
            verticalAlignment = Alignment.CenterVertically,
        ) {
            Box(Modifier.width(22.dp), contentAlignment = Alignment.Center) { SessionFileIcon(e.name, e.dir, size = 19.dp) }
            T(sessionFileNameText(e.name, e.dir), Modifier.weight(1f), style = Type.body.copy(fontSize = 15.5.sp), maxLines = 1, overflow = TextOverflow.MiddleEllipsis)
            if (e.dir) Sym("chevron.forward", 12.dp, color = p.tertiaryLabel)
            else T(sessionFileSizeText(e.size), style = Type.caption.monospaced, color = p.tertiaryLabel)
        }
    }

    io.hermesh.android.ui.Page(title, Modifier.testTag("session-folder-page"), onRefresh = { load() }) {
        if (hasTopCard) item("top") {
            Column(Modifier.fillMaxWidth().padding(horizontal = 16.dp).padding(top = 12.dp)) {
                trail()
                GroupCard {
                    if (showFilter) {
                        Row(Modifier.fillMaxWidth().padding(horizontal = 16.dp, vertical = 12.dp), horizontalArrangement = Arrangement.spacedBy(8.dp), verticalAlignment = Alignment.CenterVertically) {
                            Sym("magnifyingglass", 13.dp, color = p.tertiaryLabel)
                            Box(Modifier.weight(1f)) {
                                if (query.isEmpty()) T(L("Filter files"), style = Type.subheadline, color = p.tertiaryLabel)
                                BasicTextField(query, { query = it }, Modifier.fillMaxWidth().testTag("folder-filter"), textStyle = Type.subheadline.copy(color = p.label), singleLine = true, cursorBrush = SolidColor(p.accent))
                            }
                            if (query.isNotEmpty()) Box(Modifier.tap(label = L("Clear")) { query = "" }) { Sym("xmark.circle.fill", 16.dp, color = p.tertiaryLabel) }
                        }
                    }
                    if (res.folderGone) T(L("The workspace was released; these are the files as turn %u left them", res.turn), Modifier.padding(horizontal = 16.dp, vertical = 12.dp), style = Type.footnote, color = p.secondaryLabel)
                }
            }
        }
        if (filtered.isEmpty() && q.isNotEmpty()) item("none") {
            Box(Modifier.padding(horizontal = 16.dp).padding(top = 12.dp)) { GroupCard { T(L("Nothing Found"), Modifier.padding(16.dp), style = Type.subheadline, color = p.secondaryLabel) } }
        }
        if (dirs.isNotEmpty()) item("dirs") {
            Column(Modifier.fillMaxWidth().padding(horizontal = 16.dp).padding(top = 12.dp)) {
                if (!hasTopCard) trail()
                if (fileEntries.isNotEmpty()) countHeader(L("Folders"), dirs.size)
                GroupCard { dirs.forEach { entryRow(it) } }
            }
        }
        if (fileEntries.isNotEmpty()) item("files") {
            Column(Modifier.fillMaxWidth().padding(horizontal = 16.dp).padding(top = 12.dp, bottom = 16.dp)) {
                if (!hasTopCard && dirs.isEmpty()) trail()
                if (dirs.isNotEmpty()) countHeader(L("Files"), fileEntries.size)
                GroupCard { fileEntries.forEach { entryRow(it) } }
            }
        }
    }
    SessionLightboxHost(files)
}

// An attachment's page

/** Whether an attached page refers to files beside it: only the page was sent, so those are not there. */
fun refersToOwnFiles(html: String): Boolean {
    val attrs = Regex("(?i)\\b(?:src|href)\\s*=\\s*[\"']([^\"']*)[\"']").findAll(html).map { it.groupValues[1] }
    val urls = Regex("(?i)url\\(\\s*[\"']?([^\"')]+)[\"']?\\s*\\)").findAll(html).map { it.groupValues[1] }
    return (attrs + urls).map { it.trim() }.any { r -> r.isNotEmpty() && !Regex("(?i)^(?:[a-z][a-z0-9+.-]*:|//|#)").containsMatchIn(r) }
}

/** An attachment's page, pushed: its name, and under it that it is an attachment, with its size. */
@Composable
fun SessionAttachmentPage(sessionID: String, machineID: String, ref: AttachmentRef) {
    val model = LocalModel.current
    val context = LocalContext.current
    val scope = rememberCoroutineScope()
    var pageTitle by remember { mutableStateOf("") }
    val view = fileView(ref.name)
    val titleLabel = if (view == FileView.Page) pageTabTitle(ref.name, pageTitle) else fileBaseName(ref.name)
    var got by remember(ref.blobSha256) { mutableStateOf<Result<ByteArray>?>(null) }
    LaunchedEffect(ref.blobSha256) {
        val api = model.api ?: return@LaunchedEffect
        got = try {
            Result.success(SessionAttachmentStore.data(api, sessionID, machineID, ref))
        } catch (e: CancellationException) {
            throw e
        } catch (e: Exception) {
            Result.failure(e)
        }
    }
    FilePageFrame(
        title = null,
        id = "session-attachment-page",
        principal = {
            Column(horizontalAlignment = Alignment.CenterHorizontally) {
                T(titleLabel, style = Type.subheadline.semibold, maxLines = 1)
                T(L("Attachment · %@", android.text.format.Formatter.formatShortFileSize(context, ref.sizeBytes)), style = Type.caption2, color = colors.secondaryLabel, maxLines = 1)
            }
        },
        trailing = {
            PullDownMenu({
                listOf(
                    MenuItem.Action(L("Share…"), "square.and.arrow.up", id = "file-share") {
                        scope.launch { SessionAttachmentStore.previewFile(model.api, sessionID, machineID, ref)?.let { shareFile(context, it, ref.mimeType.ifEmpty { "application/octet-stream" }) } }
                    },
                )
            }) { show -> BarButton("ellipsis", L("More"), "file-more", onClick = show) }
        },
        bottom = if (view == FileView.Page && got?.getOrNull()?.let { refersToOwnFiles(it.decodeToString()) } == true) ({
            Column(Modifier.fillMaxWidth().background(colors.secondaryBackground).navigationBarsPadding().testTag("attachment-alone")) {
                Divider()
                T(L("Only this file was sent; the files the page refers to aren’t here"), Modifier.padding(horizontal = 16.dp, vertical = 10.dp), style = Type.footnote, color = colors.secondaryLabel)
            }
        }) else null,
    ) {
        val r = got
        val data = r?.getOrNull()
        when {
            r == null -> io.hermesh.android.ui.ActivityIndicator()
            data == null -> FileCard(fileBaseName(ref.name), r.exceptionOrNull()?.message ?: "")
            view == FileView.Page || view == FileView.Svg -> AttachmentWeb(data, if (view == FileView.Svg) "image/svg+xml" else "text/html") { if (view == FileView.Page) pageTitle = it }
            view == FileView.Markdown -> Column(Modifier.fillMaxSize().verticalScroll(rememberScrollState()).padding(horizontal = 20.dp, vertical = 13.dp).testTag("file-markdown")) {
                MarkdownText(data.decodeToString(), Modifier.fillMaxWidth())
            }
            else -> CodePage(data.decodeToString(), fileBaseName(ref.name), null)
        }
    }
}
