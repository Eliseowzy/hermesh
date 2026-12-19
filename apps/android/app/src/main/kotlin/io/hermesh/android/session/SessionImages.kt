package io.hermesh.android.session

import android.content.ContentValues
import android.content.Context
import android.graphics.ImageDecoder
import android.os.Build
import android.provider.MediaStore
import android.text.format.Formatter
import android.view.WindowManager
import androidx.compose.animation.core.Animatable
import androidx.compose.animation.core.spring
import androidx.compose.animation.core.tween
import androidx.compose.foundation.Image
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.gestures.Orientation
import androidx.compose.foundation.gestures.awaitEachGesture
import androidx.compose.foundation.gestures.awaitFirstDown
import androidx.compose.foundation.gestures.calculateCentroid
import androidx.compose.foundation.gestures.calculatePan
import androidx.compose.foundation.gestures.calculateZoom
import androidx.compose.foundation.gestures.detectTapGestures
import androidx.compose.foundation.gestures.draggable
import androidx.compose.foundation.gestures.rememberDraggableState
import androidx.compose.foundation.gestures.snapping.rememberSnapFlingBehavior
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.BoxWithConstraints
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.WindowInsets
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.navigationBarsPadding
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.statusBars
import androidx.compose.foundation.layout.widthIn
import androidx.compose.foundation.layout.windowInsetsPadding
import androidx.compose.foundation.lazy.LazyRow
import androidx.compose.foundation.lazy.itemsIndexed
import androidx.compose.foundation.lazy.rememberLazyListState
import androidx.compose.foundation.pager.HorizontalPager
import androidx.compose.foundation.pager.rememberPagerState
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.runtime.Composable
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.SideEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableFloatStateOf
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.mutableLongStateOf
import androidx.compose.runtime.mutableStateMapOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.runtime.snapshotFlow
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.graphics.Brush
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.ImageBitmap
import androidx.compose.ui.graphics.asAndroidBitmap
import androidx.compose.ui.graphics.asImageBitmap
import androidx.compose.ui.graphics.graphicsLayer
import androidx.compose.ui.input.pointer.pointerInput
import androidx.compose.ui.input.pointer.positionChanged
import androidx.compose.ui.layout.ContentScale
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.platform.LocalView
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.Dp
import androidx.compose.ui.unit.dp
import androidx.compose.ui.window.Dialog
import androidx.compose.ui.window.DialogProperties
import androidx.compose.ui.window.DialogWindowProvider
import hermesh.session.v1.SessionOuterClass.AttachmentRef
import hermesh.session.v1.SessionOuterClass.FileContentKind
import hermesh.session.v1.SessionOuterClass.FileRefKind
import io.hermesh.android.AppAPI
import io.hermesh.android.AppModel
import io.hermesh.android.LocalModel
import io.hermesh.android.hideKeyboard
import io.hermesh.android.readFile
import io.hermesh.android.ui.ActivityIndicator
import io.hermesh.android.ui.ContextMenu
import io.hermesh.android.ui.LocalPalette
import io.hermesh.android.ui.MenuItem
import io.hermesh.android.ui.Palette
import io.hermesh.android.ui.PullDownMenu
import io.hermesh.android.ui.Rounded
import io.hermesh.android.ui.Sym
import io.hermesh.android.ui.T
import io.hermesh.android.ui.ToastView
import io.hermesh.android.ui.Type
import io.hermesh.android.ui.colors
import io.hermesh.android.ui.copyText
import io.hermesh.android.ui.medium
import io.hermesh.android.ui.monospacedDigits
import io.hermesh.android.ui.semibold
import io.hermesh.android.ui.shareFile
import io.hermesh.android.ui.tap
import io.hermesh.kit.APIError
import io.hermesh.kit.L
import io.hermesh.sessions.fileBaseName
import io.hermesh.sessions.isTallStageImage
import io.hermesh.sessions.isUltraLongImage
import io.hermesh.sessions.sameImagePath
import io.hermesh.sessions.shortImageTag
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext
import java.io.ByteArrayOutputStream
import java.io.File
import java.nio.ByteBuffer
import java.util.UUID
import kotlin.math.abs
import kotlin.math.max
import kotlin.math.min

// A reply's pictures (docs/session-files.md): read from the session's machine a few at a time, shown in the reply as a
// card, a pair or a stage with its chips, and opened large in the Lightbox. A port of SessionImages.swift.

/**
 * Bounded-concurrency LRU store for a session's pictures: the reply's cards use downsampled thumbnails while the
 * Lightbox decodes full resolution on demand.
 */
object SessionImageStore {
    class Loaded(
        val thumbnail: ImageBitmap,
        val data: ByteArray,
        val mimeType: String,
        val pixelWidth: Int,
        val pixelHeight: Int,
        val sizeBytes: Long,
        val turn: Int,
        val folder: String,
        val resolvedPath: String,
    )

    sealed class State {
        data object Loading : State()
        class Ready(val loaded: Loaded) : State()
        data object Offline : State()
        data object Missing : State()
        class TooLarge(val bytes: Long) : State()
        class Failed(val message: String) : State()
    }

    private const val MAX_ENTRIES = 28
    private const val MAX_IN_FLIGHT = 3
    val entries = mutableStateMapOf<String, State>()
    private val order = ArrayList<String>()

    private class Job(val key: String, val api: AppAPI, val sessionID: String, val run: String, val path: String, val attachment: AttachmentRef? = null, val machineID: String = "")

    private val queue = ArrayList<Job>()
    private val queuedKeys = HashSet<String>()
    private val inFlightKeys = HashSet<String>()
    private var activeCount = 0
    private val scope = kotlinx.coroutines.CoroutineScope(kotlinx.coroutines.SupervisorJob() + Dispatchers.Main.immediate)

    fun key(sessionID: String, run: String, path: String) = "$sessionID\u0000$run\u0000$path"

    fun state(sessionID: String, run: String, path: String): State? = entries[key(sessionID, run, path)]

    fun state(attachment: AttachmentRef): State? = entries["blob\u0000${attachment.blobSha256}"]

    fun hasTallImage(sessionID: String, run: String, paths: List<String>): Boolean {
        if (sessionID.isEmpty() || paths.isEmpty()) return false
        val prefix = "$sessionID\u0000$run\u0000"
        for (p in paths) {
            val l = (entries[prefix + p] as? State.Ready)?.loaded ?: continue
            if (isTallStageImage(l.pixelWidth, l.pixelHeight)) return true
        }
        for ((k, v) in entries) {
            if (!k.startsWith(prefix)) continue
            val l = (v as? State.Ready)?.loaded ?: continue
            if (isTallStageImage(l.pixelWidth, l.pixelHeight) && paths.any { sameImagePath(l.resolvedPath, it) }) return true
        }
        return false
    }

    fun request(api: AppAPI?, sessionID: String, run: String, path: String, retryOffline: Boolean = false, urgent: Boolean = false) {
        if (api == null || sessionID.isEmpty() || path.isEmpty()) return
        enqueue(Job(key(sessionID, run, path), api, sessionID, run, path), retryOffline, urgent)
    }

    /** A picture the owner sent with a prompt: from this phone when it was sent from here or seen before, else its blob. */
    fun request(api: AppAPI?, sessionID: String, machineID: String, attachment: AttachmentRef, retryOffline: Boolean = false, urgent: Boolean = false) {
        if (api == null || attachment.blobSha256.isEmpty()) return
        enqueue(Job("blob\u0000${attachment.blobSha256}", api, sessionID, "", attachment.name, attachment, machineID), retryOffline, urgent)
    }

    /** A prompt's picture that could not be read, asked for again. */
    fun retry(api: AppAPI?, sessionID: String, machineID: String, attachment: AttachmentRef) {
        entries.remove("blob\u0000${attachment.blobSha256}")
        request(api, sessionID, machineID, attachment)
    }

    /** Pictures of a session that could not be read while its turn ran, to be asked for again. */
    fun forgetMissing(sessionID: String) {
        for (k in entries.filter { (k, v) -> v is State.Missing && k.startsWith("$sessionID\u0000") }.keys) {
            entries.remove(k)
            order.remove(k)
        }
    }

    private fun bringForward(k: String) {
        val i = queue.indexOfFirst { it.key == k }
        if (i > 0) queue.add(0, queue.removeAt(i))
    }

    private fun enqueue(job: Job, retryOffline: Boolean, urgent: Boolean) {
        val k = job.key
        val existing = entries[k]
        if (existing != null) {
            if (existing is State.Offline && retryOffline) {
                entries.remove(k)
            } else {
                if (urgent && k in queuedKeys) bringForward(k)
                return
            }
        }
        if (k in inFlightKeys) return
        if (k in queuedKeys) {
            if (urgent) bringForward(k)
            return
        }
        store(k, State.Loading)
        queuedKeys += k
        if (urgent) queue.add(0, job) else queue.add(job)
        pump()
    }

    private fun store(k: String, v: State) {
        entries[k] = v
        order.remove(k)
        order.add(k)
        while (order.size > MAX_ENTRIES) entries.remove(order.removeAt(0))
    }

    /** Lets go of what is not being read, when the system is short of memory. */
    fun trim() {
        val keep = inFlightKeys + queuedKeys
        for (k in order.filter { it !in keep }) entries.remove(k)
        order.retainAll(keep)
    }

    private fun pump() {
        while (activeCount < MAX_IN_FLIGHT && queue.isNotEmpty()) {
            val next = queue.removeAt(0)
            queuedKeys -= next.key
            if (next.key in inFlightKeys) continue
            val cur = entries[next.key]
            if (cur != null && cur !is State.Loading) continue
            inFlightKeys += next.key
            activeCount += 1
            scope.launch {
                try {
                    loadOne(next)
                } finally {
                    inFlightKeys -= next.key
                    activeCount -= 1
                    pump()
                }
            }
        }
    }

    private fun failure(e: Exception): State = when ((e as? APIError)?.code) {
        "unavailable", "deadline_exceeded" -> State.Offline
        "not_found", "permission_denied" -> State.Missing
        else -> State.Failed(e.message ?: "")
    }

    private suspend fun loadOne(job: Job) {
        if (job.attachment != null) return loadAttachment(job, job.attachment)
        try {
            val res = job.api.readFile(job.sessionID, job.run, job.path)
            when {
                res.kind == FileContentKind.FILE_CONTENT_KIND_IMAGE && !res.image.isEmpty -> {
                    val raw = res.image.toByteArray()
                    val decoded = withContext(Dispatchers.Default) { decode(raw, 768) }
                    if (decoded == null) store(job.key, State.Missing)
                    else store(
                        job.key,
                        State.Ready(
                            Loaded(
                                decoded.image, raw, res.mimeType.ifEmpty { "image/png" }, decoded.width, decoded.height,
                                if (res.size > 0) res.size else raw.size.toLong(), res.turn, res.folder, res.path.ifEmpty { job.path },
                            ),
                        ),
                    )
                }
                res.kind == FileContentKind.FILE_CONTENT_KIND_TOO_LARGE -> store(job.key, State.TooLarge(res.size))
                else -> store(job.key, State.Missing)
            }
        } catch (e: CancellationException) {
            throw e
        } catch (e: Exception) {
            store(job.key, failure(e))
        }
    }

    private suspend fun loadAttachment(job: Job, att: AttachmentRef) {
        try {
            val raw = SessionAttachmentStore.data(job.api, job.sessionID, job.machineID, att)
            val decoded = withContext(Dispatchers.Default) { decode(raw, 960) } ?: return store(job.key, State.Missing)
            // Read at last: the bubble's thumbnail too, where it could not be before.
            SessionAttachmentStore.keep(att.blobSha256, att.name, raw)
            store(job.key, State.Ready(Loaded(decoded.image, raw, att.mimeType.ifEmpty { "image/png" }, decoded.width, decoded.height, raw.size.toLong(), 0, "", att.name)))
        } catch (e: CancellationException) {
            throw e
        } catch (e: Exception) {
            store(job.key, failure(e))
        }
    }

    class Decoded(val image: ImageBitmap, val width: Int, val height: Int)

    /**
     * The picture at most maxPixel on its longer side (a long one taller, so its words can be read), turned as its
     * camera meant, and its size as it is.
     */
    fun decode(data: ByteArray, maxPixel: Int): Decoded? {
        if (data.isEmpty()) return null
        var width = 0
        var height = 0
        val bitmap = runCatching {
            ImageDecoder.decodeBitmap(ImageDecoder.createSource(ByteBuffer.wrap(data))) { decoder, info, _ ->
                width = info.size.width
                height = info.size.height
                var limit = maxPixel
                if (width > 0 && height > 0 && height.toDouble() / width > 2.6) {
                    limit = min(3840, max(maxPixel, (maxPixel * height.toDouble() / width * 0.55).toInt()))
                }
                val longer = max(width, height)
                if (longer > limit) {
                    val s = limit.toDouble() / longer
                    decoder.setTargetSize(max(1, (width * s).toInt()), max(1, (height * s).toInt()))
                }
                decoder.allocator = ImageDecoder.ALLOCATOR_SOFTWARE
            }
        }.getOrNull() ?: return null
        if (width == 0 || height == 0) {
            width = bitmap.width
            height = bitmap.height
        }
        return Decoded(bitmap.asImageBitmap(), width, height)
    }

    /** The picture as a file in the cache's shared folder, to hand to the share panel. */
    fun shareFile(context: Context, data: ByteArray, name: String): File? = runCatching {
        val dir = File(context.cacheDir, "shared/session-images/${UUID.randomUUID()}").apply { mkdirs() }
        File(dir, fileBaseName(name).ifEmpty { "image.png" }).apply { writeBytes(data) }
    }.getOrNull()

    /** Keeps the picture in the phone's Pictures (Hermesh), where the gallery app shows it. */
    suspend fun saveToPhotos(context: Context, data: ByteArray, name: String, mimeType: String): Boolean = withContext(Dispatchers.IO) {
        if (data.isEmpty()) return@withContext false
        val resolver = context.contentResolver
        val values = ContentValues().apply {
            put(MediaStore.Images.Media.DISPLAY_NAME, fileBaseName(name).ifEmpty { "image.png" })
            put(MediaStore.Images.Media.MIME_TYPE, mimeType.ifEmpty { "image/png" })
            put(MediaStore.Images.Media.RELATIVE_PATH, "Pictures/Hermesh")
            put(MediaStore.Images.Media.IS_PENDING, 1)
        }
        val uri = runCatching { resolver.insert(MediaStore.Images.Media.getContentUri(MediaStore.VOLUME_EXTERNAL_PRIMARY), values) }.getOrNull()
            ?: return@withContext false
        val ok = runCatching { resolver.openOutputStream(uri)?.use { it.write(data) } != null }.getOrDefault(false)
        if (ok) {
            resolver.update(uri, ContentValues().apply { put(MediaStore.Images.Media.IS_PENDING, 0) }, null, null)
        } else {
            resolver.delete(uri, null, null)
        }
        ok
    }

    fun fullPath(folder: String, path: String): String {
        val isAbs = path.startsWith("/") || path.startsWith("~/") || Regex("^[A-Za-z]:[\\\\/]").containsMatchIn(path)
        if (folder.isEmpty() || isAbs) return path
        return folder.removeSuffix("/") + "/" + path
    }
}

/** The session's machine is reachable: this one, or one online over the relay. */
private fun AppModel.machineReachable(machineID: String): Boolean {
    val m = machines.firstOrNull { it.machineId == machineID } ?: return true
    return m.local || (status.relayConnected && m.online)
}

private fun sizeText(context: Context, bytes: Long) = Formatter.formatShortFileSize(context, bytes)

private fun pngBytes(image: ImageBitmap): ByteArray = ByteArrayOutputStream().also { image.asAndroidBitmap().compress(android.graphics.Bitmap.CompressFormat.PNG, 100, it) }.toByteArray()

// The reply's pictures

private enum class CardMode { SINGLE, PAIR, STAGE, STRIP }

private fun hasDistinctImageCaption(caption: String, name: String): Boolean {
    val t = caption.trim()
    return t.isNotEmpty() && t.lowercase() != name.lowercase()
}

/** A reply's pictures where its Markdown has them: one card, a pair, or a stage with chips under it. */
@Composable
fun SessionImageStrip(items: List<ReplyImageItem>, fromLinks: Boolean, draft: Boolean) {
    val p = colors
    val files = LocalSessionFiles.current
    val run = LocalFilesRun.current
    val replyImages = LocalReplyImages.current
    if (draft) {
        if (!fromLinks) Box(
            Modifier.widthIn(max = 240.dp).fillMaxWidth().height(180.dp)
                .background(p.fill, Rounded(14.dp)).border(0.5.dp, p.separator, Rounded(14.dp)),
        )
        return
    }
    files ?: return
    val gallery = replyImages?.gallery?.takeIf { it.isNotEmpty() } ?: items
    when (items.size) {
        1 -> InlineImageCard(items[0], CardMode.SINGLE, fromLinks = fromLinks, files = files, run = run, gallery = gallery)
        2 -> Row(Modifier.fillMaxWidth().testTag("session-image-row"), horizontalArrangement = Arrangement.spacedBy(8.dp), verticalAlignment = Alignment.Top) {
            for (it in items) Box(Modifier.weight(1f)) { InlineImageCard(it, CardMode.PAIR, fromLinks = fromLinks, files = files, run = run, gallery = gallery) }
        }
        else -> ImageStage(items, fromLinks, files, run, gallery)
    }
}

@Composable
private fun ImageStage(items: List<ReplyImageItem>, fromLinks: Boolean, files: SessionFilesModel, run: String, gallery: List<ReplyImageItem>) {
    val p = colors
    var activeIndex by remember { mutableIntStateOf(0) }
    var latchedStrip by remember { mutableStateOf(false) }
    var chipSelectUntil by remember { mutableLongStateOf(0L) }
    val safeIndex = activeIndex.coerceIn(0, items.size - 1)
    val active = items[safeIndex]
    val hasTall = SessionImageStore.hasTallImage(files.sessionID, run, items.map { it.path })
    LaunchedEffect(hasTall) { if (hasTall) latchedStrip = true }
    val isStrip = latchedStrip || hasTall
    val anyCaption = items.any { hasDistinctImageCaption(it.caption, fileBaseName(it.path)) }
    fun choose(i: Int) {
        chipSelectUntil = System.currentTimeMillis() + 450
        activeIndex = i
    }

    Column(Modifier.fillMaxWidth().testTag("session-image-row"), verticalArrangement = Arrangement.spacedBy(8.dp)) {
        if (isStrip) {
            val track = rememberLazyListState()
            LaunchedEffect(track) {
                snapshotFlow { track.firstVisibleItemIndex }.collect { next ->
                    if (System.currentTimeMillis() >= chipSelectUntil && next in items.indices && next != activeIndex) activeIndex = next
                }
            }
            LaunchedEffect(safeIndex) { if (track.firstVisibleItemIndex != safeIndex) track.animateScrollToItem(safeIndex) }
            LazyRow(
                state = track,
                flingBehavior = rememberSnapFlingBehavior(track),
                horizontalArrangement = Arrangement.spacedBy(8.dp),
                verticalAlignment = Alignment.CenterVertically,
                contentPadding = PaddingValues(vertical = 2.dp),
            ) {
                itemsIndexed(items) { i, it ->
                    InlineImageCard(
                        it, CardMode.STRIP, selected = i == safeIndex, fromLinks = fromLinks, files = files, run = run, gallery = gallery,
                        urgent = abs(i - safeIndex) <= 2, onActivate = { choose(i) },
                    )
                }
            }
        } else {
            val pager = rememberPagerState(safeIndex) { items.size }
            LaunchedEffect(pager) { snapshotFlow { pager.currentPage }.collect { activeIndex = it } }
            LaunchedEffect(safeIndex) { if (pager.currentPage != safeIndex) pager.animateScrollToPage(safeIndex) }
            HorizontalPager(pager, Modifier.fillMaxWidth().height(208.dp), pageSpacing = 8.dp, verticalAlignment = Alignment.Top) { i ->
                InlineImageCard(items[i], CardMode.STAGE, fromLinks = fromLinks, files = files, run = run, gallery = gallery, urgent = abs(i - safeIndex) <= 1 || i == 0)
            }
        }

        // The chips: each picture's number and short name, and where the stage is.
        Column {
            Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                val chips = rememberLazyListState()
                LaunchedEffect(safeIndex) { chips.animateScrollToItem(max(0, safeIndex - 1)) }
                LazyRow(Modifier.weight(1f), state = chips, horizontalArrangement = Arrangement.spacedBy(4.dp)) {
                    itemsIndexed(items) { i, it ->
                        val tag = shortImageTag(it.caption, fileBaseName(it.path))
                        val selected = i == safeIndex
                        Row(
                            Modifier
                                .background(if (selected) p.fill2 else Color.Transparent, Rounded(6.dp))
                                .tap(id = "session-image-thumb-$i", label = it.caption.ifEmpty { fileBaseName(it.path) }) { choose(i) }
                                .padding(horizontal = 8.dp, vertical = 4.dp),
                            horizontalArrangement = Arrangement.spacedBy(4.dp),
                            verticalAlignment = Alignment.CenterVertically,
                        ) {
                            val c = if (selected) p.label else p.tertiaryLabel
                            T("%02d".format(i + 1), style = Type.caption2.copy(fontFamily = FontFamily.Monospace), color = c)
                            if (tag.isNotEmpty()) T(tag, style = if (selected) Type.caption.semibold else Type.caption, color = c, maxLines = 1)
                        }
                    }
                }
                T("${safeIndex + 1} / ${items.size}", Modifier.testTag("session-image-counter"), style = Type.caption2.monospacedDigits, color = p.tertiaryLabel)
            }
            Spacer(Modifier.height(5.dp))
            Box(Modifier.fillMaxWidth().height(0.5.dp).background(p.separator))
        }

        if (anyCaption) {
            T(
                active.caption.ifEmpty { fileBaseName(active.path) }, Modifier.fillMaxWidth().testTag("session-image-caption"),
                style = Type.footnote, color = p.secondaryLabel, maxLines = 2,
            )
        }
    }
}

@Composable
private fun InlineImageCard(
    item: ReplyImageItem,
    mode: CardMode,
    selected: Boolean = false,
    fromLinks: Boolean,
    files: SessionFilesModel,
    run: String,
    gallery: List<ReplyImageItem>,
    urgent: Boolean = false,
    onActivate: (() -> Unit)? = null,
) {
    val model = LocalModel.current
    val p = colors
    val context = LocalContext.current
    val sessionID = files.sessionID
    val machineID = model.session(sessionID)?.machineId ?: ""
    val online = model.machineReachable(machineID)
    val info = files.info(run, item.path)
    val goneByInfo = info?.kind == FileRefKind.FILE_REF_KIND_MISSING || info?.kind == FileRefKind.FILE_REF_KIND_OUTSIDE
    val effectivePath = if (info != null && !goneByInfo && info.path.isNotEmpty()) info.path else item.path
    val state = SessionImageStore.state(sessionID, run, effectivePath)
    val isOff = state is SessionImageStore.State.Offline
    LaunchedEffect(sessionID, run, effectivePath, online, goneByInfo, state == null) {
        if (!goneByInfo) SessionImageStore.request(model.api, sessionID, run, effectivePath, retryOffline = isOff && online, urgent = urgent)
    }

    @Composable
    fun offlineCard(text: String, icon: String, id: String? = null) {
        val stage = mode == CardMode.STAGE
        Row(
            Modifier
                .then(if (stage) Modifier.fillMaxSize() else Modifier.background(p.fill, Rounded(12.dp)).border(0.5.dp, p.separator, Rounded(12.dp)))
                .then(if (id != null) Modifier.testTag(id) else Modifier)
                .padding(horizontal = 12.dp, vertical = 10.dp),
            horizontalArrangement = Arrangement.spacedBy(8.dp),
            verticalAlignment = Alignment.CenterVertically,
        ) {
            Sym(icon, 15.dp, color = p.tertiaryLabel)
            T(text, style = Type.footnote, color = p.secondaryLabel, maxLines = 2)
        }
    }

    when {
        goneByInfo || state is SessionImageStore.State.Missing -> if (!fromLinks) {
            T(
                item.caption.ifEmpty { fileBaseName(item.path) },
                Modifier.background(p.fill2, Rounded(6.dp)).padding(horizontal = 8.dp, vertical = 4.dp),
                style = Type.footnote, color = p.secondaryLabel,
            )
        }
        state is SessionImageStore.State.Offline ->
            offlineCard(L("%@ is offline · Shows automatically when back", model.machineName(machineID)), "icloud.slash", "session-image-offline")
        state is SessionImageStore.State.TooLarge ->
            offlineCard(L("This file is %@, too large to show here", sizeText(context, state.bytes)), "doc")
        state is SessionImageStore.State.Failed -> if (!fromLinks) offlineCard(state.message, "exclamationmark.triangle")
        state is SessionImageStore.State.Ready -> ReadyCard(item, mode, selected, state.loaded, files, run, machineID, gallery, onActivate)
        else -> {
            val h = when (mode) {
                CardMode.SINGLE -> 200.dp
                CardMode.STAGE -> 208.dp
                CardMode.STRIP -> 232.dp
                CardMode.PAIR -> 184.dp
            }
            val w = when (mode) {
                CardMode.SINGLE -> Modifier.widthIn(max = 200.dp).fillMaxWidth()
                CardMode.STRIP -> Modifier.size(112.dp, h)
                else -> Modifier.fillMaxWidth()
            }
            Box(
                w.height(h).then(if (mode == CardMode.STAGE) Modifier else Modifier.background(p.fill, Rounded(14.dp)).border(0.5.dp, p.separator, Rounded(14.dp))),
                contentAlignment = Alignment.Center,
            ) { ActivityIndicator() }
        }
    }
}

/** A long picture cropped to its top in a frame, a "Long image" badge at its foot. */
@Composable
private fun FramedCrop(width: Dp, height: Dp, image: ImageBitmap, border: Color, borderWidth: Dp) {
    Box(Modifier.size(width, height).clip(Rounded(10.dp)).border(borderWidth, border, Rounded(10.dp))) {
        Image(image, null, Modifier.fillMaxSize(), contentScale = ContentScale.Crop, alignment = Alignment.TopCenter)
        Box(
            Modifier.align(Alignment.BottomCenter).fillMaxWidth().height(44.dp)
                .background(Brush.verticalGradient(listOf(Color.Transparent, Color.Black.copy(alpha = 0.76f))))
                .testTag("session-image-long-badge"),
            contentAlignment = Alignment.BottomCenter,
        ) {
            T(
                "↕ ${L("Long image")}",
                Modifier.padding(bottom = 6.dp).background(Color.White.copy(alpha = 0.18f), CircleShape).padding(horizontal = 8.dp, vertical = 2.dp),
                style = Type.caption2.medium, color = Color.White,
            )
        }
    }
}

@Composable
private fun ReadyCard(
    item: ReplyImageItem,
    mode: CardMode,
    selected: Boolean,
    loaded: SessionImageStore.Loaded,
    files: SessionFilesModel,
    run: String,
    machineID: String,
    gallery: List<ReplyImageItem>,
    onActivate: (() -> Unit)?,
) {
    val model = LocalModel.current
    val p = colors
    val context = LocalContext.current
    val scope = rememberCoroutineScope()
    val name = fileBaseName(loaded.resolvedPath)
    val ratio = max(loaded.pixelWidth, 1).toFloat() / max(loaded.pixelHeight, 1)
    val tall = isTallStageImage(loaded.pixelWidth, loaded.pixelHeight)
    val ultraLong = isUltraLongImage(loaded.pixelWidth, loaded.pixelHeight)
    val border = if (mode == CardMode.STRIP && selected) p.accent else p.separator.copy(alpha = p.separator.alpha * 0.65f)
    val borderWidth = if (mode == CardMode.STRIP && selected) 1.5.dp else 0.5.dp
    val showPairCaption = mode == CardMode.PAIR && hasDistinctImageCaption(item.caption, name)
    fun open() {
        onActivate?.invoke()
        hideKeyboard()
        files.openLightbox(run, item.path, machineID, gallery)
    }

    @Composable
    fun fitted(maxW: Dp, maxH: Dp) {
        // scaledToFit in a frame of at most maxW × maxH.
        val w = min(maxW.value, maxH.value * ratio)
        Image(
            loaded.thumbnail, null,
            Modifier.size(w.dp, (w / ratio).dp).clip(Rounded(10.dp)).border(borderWidth, border, Rounded(10.dp)),
            contentScale = ContentScale.Fit,
        )
    }

    ContextMenu(
        items = {
            listOf(
                MenuItem.Action(L("View Larger"), "arrow.up.left.and.arrow.down.right") { open() },
                MenuItem.Action(L("Save to Photos"), "square.and.arrow.down") {
                    scope.launch {
                        val ok = SessionImageStore.saveToPhotos(context, loaded.data, name, loaded.mimeType)
                        model.show(if (ok) L("Saved to Photos") else L("Couldn’t save to Photos"))
                    }
                },
                MenuItem.Action(L("Share…"), "square.and.arrow.up") {
                    SessionImageStore.shareFile(context, loaded.data, name)?.let { shareFile(context, it, loaded.mimeType) }
                },
                MenuItem.Divider,
                MenuItem.Action(L("Copy Path"), "doc.on.doc") { copyText(context, SessionImageStore.fullPath(loaded.folder, loaded.resolvedPath), model) },
            )
        },
        modifier = Modifier.testTag("session-image-$name").semantics { contentDescription = item.caption.ifEmpty { name } },
        onTap = ::open,
    ) {
        Column(verticalArrangement = Arrangement.spacedBy(6.dp)) {
            when (mode) {
                CardMode.SINGLE -> if (ultraLong) FramedCrop(164.dp, 260.dp, loaded.thumbnail, border, borderWidth)
                else BoxWithConstraints { fitted(min(310f, maxWidth.value).dp, 260.dp) }
                CardMode.PAIR -> if (ultraLong) FramedCrop(144.dp, 204.dp, loaded.thumbnail, border, borderWidth)
                else BoxWithConstraints { fitted(maxWidth, 204.dp) }
                CardMode.STAGE -> BoxWithConstraints(Modifier.fillMaxWidth().height(208.dp)) { fitted(maxWidth, 208.dp) }
                CardMode.STRIP -> if (ultraLong) FramedCrop(140.dp, 232.dp, loaded.thumbnail, border, borderWidth)
                else {
                    val idealW = min(296f, max(72f, 232f * ratio))
                    val idealH = min(232f, idealW / max(ratio, 0.01f))
                    Box(Modifier.height(232.dp), contentAlignment = Alignment.Center) {
                        Image(
                            loaded.thumbnail, null,
                            Modifier.size(idealW.dp, idealH.dp).clip(Rounded(10.dp)).border(borderWidth, border, Rounded(10.dp)),
                            contentScale = ContentScale.Fit,
                        )
                    }
                }
            }
            if (showPairCaption) {
                val capMaxW = when {
                    ultraLong -> 144.dp
                    tall -> max(110f, min(172f, 204f * ratio)).dp
                    else -> Dp.Unspecified
                }
                T(item.caption, if (capMaxW == Dp.Unspecified) Modifier else Modifier.widthIn(max = capMaxW), style = Type.caption, color = p.secondaryLabel, maxLines = 2)
            }
        }
    }
}

// The Lightbox

/** The pictures large, over a darkened page: swiped through, pinched or double-tapped closer, pulled down to go. */
@Composable
fun SessionImageLightbox(presentation: SessionLightboxPresentation, files: SessionFilesModel, dismiss: () -> Unit) {
    Dialog(dismiss, DialogProperties(usePlatformDefaultWidth = false, decorFitsSystemWindows = false)) {
        val window = (LocalView.current.parent as? DialogWindowProvider)?.window
        SideEffect {
            window?.setDimAmount(0f)
            window?.setWindowAnimations(android.R.style.Animation_Dialog)
            if (window != null && Build.VERSION.SDK_INT >= Build.VERSION_CODES.S) {
                window.addFlags(WindowManager.LayoutParams.FLAG_BLUR_BEHIND)
                window.attributes = window.attributes.apply { blurBehindRadius = 60 }
            }
        }
        CompositionLocalProvider(LocalPalette provides Palette.Dark) { LightboxContent(presentation, files, dismiss) }
    }
}

@Composable
private fun LightboxContent(presentation: SessionLightboxPresentation, files: SessionFilesModel, dismiss: () -> Unit) {
    val model = LocalModel.current
    val context = LocalContext.current
    val density = LocalDensity.current
    val scope = rememberCoroutineScope()
    val items = presentation.items
    val pager = rememberPagerState(presentation.initialIndex.coerceIn(0, max(0, items.size - 1))) { items.size }
    val index = pager.currentPage
    var zoomed by remember { mutableStateOf(false) }
    val dragY = remember { Animatable(0f) }
    LaunchedEffect(index) {
        zoomed = false
        dragY.snapTo(0f)
    }
    val online = model.machineReachable(presentation.machineID)
    val current = items.getOrNull(index) ?: return
    val curPath = askPath(files, presentation.run, current)
    val curState = itemState(presentation, current, curPath)
    val loaded = (curState as? SessionImageStore.State.Ready)?.loaded
    val name = fileBaseName(loaded?.resolvedPath ?: curPath)
    val meta = buildList {
        if (items.size > 1) add("${index + 1} / ${items.size}")
        if (loaded != null) {
            if (loaded.pixelWidth > 0 && loaded.pixelHeight > 0) add("${loaded.pixelWidth} × ${loaded.pixelHeight}")
            if (loaded.sizeBytes > 0) add(sizeText(context, loaded.sizeBytes))
        }
    }.joinToString(" · ")
    val ownPictures = current is LightboxItem.Attachment || (current is LightboxItem.Picture && !current.keep)
    val pullPx = with(density) { 320.dp.toPx() }
    val fade = max(0.25f, 1f - abs(dragY.value) / pullPx)
    val drag = rememberDraggableState { d -> scope.launch { dragY.snapTo(dragY.value + d) } }

    Box(Modifier.fillMaxSize().testTag("session-image-lightbox")) {
        Box(
            // iOS's dark ultra-thin material under black at 54%.
            Modifier.fillMaxSize().graphicsLayer { alpha = fade }.background(Color(0xFF1C1C1E).copy(alpha = 0.62f)).background(Color.Black.copy(alpha = 0.54f))
                .pointerInput(Unit) { detectTapGestures { dismiss() } },
        )
        HorizontalPager(
            pager,
            Modifier.fillMaxSize()
                .graphicsLayer {
                    translationY = dragY.value
                    val s = max(0.86f, 1f - abs(dragY.value) / with(density) { 1100.dp.toPx() })
                    scaleX = s
                    scaleY = s
                }
                .draggable(
                    drag, Orientation.Vertical, enabled = !zoomed,
                    onDragStopped = { v ->
                        if (abs(dragY.value) > with(density) { 90.dp.toPx() } || abs(v) > 1600f) dismiss()
                        else dragY.animateTo(0f, spring(dampingRatio = 0.85f, stiffness = 500f))
                    },
                ),
            userScrollEnabled = !zoomed,
            beyondViewportPageCount = 1,
        ) { i ->
            val item = items[i]
            LightboxPage(
                presentation, item, askPath(files, presentation.run, item), online, isCurrent = i == index,
                onZoom = { if (i == pager.currentPage) zoomed = it }, dismiss = dismiss,
            )
        }

        // Close · the name and what it is · More.
        Row(
            Modifier.fillMaxWidth().windowInsetsPadding(WindowInsets.statusBars).padding(horizontal = 16.dp).padding(top = 8.dp).graphicsLayer { alpha = fade },
            horizontalArrangement = Arrangement.spacedBy(10.dp),
            verticalAlignment = Alignment.CenterVertically,
        ) {
            LightboxButton("xmark", L("Close"), "lightbox-close", dismiss)
            Column(Modifier.weight(1f), horizontalAlignment = Alignment.CenterHorizontally, verticalArrangement = Arrangement.spacedBy(2.dp)) {
                T(name, Modifier.testTag("lightbox-title"), style = Type.subheadline.semibold, color = Color.White, maxLines = 1, overflow = TextOverflow.MiddleEllipsis)
                if (meta.isNotEmpty()) T(meta, Modifier.testTag("lightbox-meta"), style = Type.caption2.monospacedDigits, color = Color.White.copy(alpha = 0.66f), maxLines = 1)
            }
            if (ownPictures) Spacer(Modifier.size(38.dp))
            else PullDownMenu(items = {
                val save = { data: ByteArray, mime: String ->
                    scope.launch {
                        val ok = SessionImageStore.saveToPhotos(context, data, name, mime)
                        model.show(if (ok) L("Saved to Photos") else L("Couldn’t save to Photos"))
                    }
                    Unit
                }
                val share = { data: ByteArray, mime: String -> SessionImageStore.shareFile(context, data, name)?.let { shareFile(context, it, mime) }; Unit }
                when {
                    current is LightboxItem.Picture -> {
                        // One Her sent: kept to Photos or shared, as it is here.
                        val png = { pngBytes(current.image) }
                        listOf(
                            MenuItem.Action(L("Save to Photos"), "square.and.arrow.down") { save(png(), "image/png") },
                            MenuItem.Action(L("Share…"), "square.and.arrow.up") { share(png(), "image/png") },
                        )
                    }
                    loaded != null -> listOf(
                        MenuItem.Action(L("Save to Photos"), "square.and.arrow.down") { save(loaded.data, loaded.mimeType) },
                        MenuItem.Action(L("Share…"), "square.and.arrow.up") { share(loaded.data, loaded.mimeType) },
                        MenuItem.Divider,
                        MenuItem.Action(L("Copy Path"), "doc.on.doc") { copyText(context, SessionImageStore.fullPath(loaded.folder, loaded.resolvedPath), model) },
                    )
                    else -> listOf(MenuItem.Action(L("Copy Path"), "doc.on.doc") { copyText(context, curPath, model) })
                }
            }) { open -> LightboxButton("ellipsis", L("More"), "lightbox-more", open) }
        }
        // The page's toasts ("Saved to Photos") are under this window: shown here too.
        model.toast?.let { t ->
            Box(Modifier.align(Alignment.BottomCenter).navigationBarsPadding().padding(bottom = 8.dp)) { ToastView(t) { model.toast = null } }
        }
    }
}

@Composable
private fun LightboxButton(symbol: String, label: String, id: String, onClick: () -> Unit) {
    Box(
        Modifier.size(38.dp).background(Color.White.copy(alpha = 0.14f), CircleShape).border(0.5.dp, Color.White.copy(alpha = 0.16f), CircleShape)
            .tap(id = id, label = label, onClick = onClick),
        contentAlignment = Alignment.Center,
    ) { Sym(symbol, 15.dp, color = Color.White) }
}

private fun askPath(files: SessionFilesModel, run: String, item: LightboxItem): String = when (item) {
    is LightboxItem.Attachment -> item.ref.name
    is LightboxItem.Picture -> item.name
    is LightboxItem.File -> {
        val info = files.info(run, item.item.path)
        if (info != null && info.kind != FileRefKind.FILE_REF_KIND_MISSING && info.kind != FileRefKind.FILE_REF_KIND_OUTSIDE && info.path.isNotEmpty()) info.path
        else item.item.path
    }
}

private fun itemState(presentation: SessionLightboxPresentation, item: LightboxItem, path: String): SessionImageStore.State? = when (item) {
    is LightboxItem.Attachment -> SessionImageStore.state(item.ref)
    is LightboxItem.Picture -> SessionImageStore.State.Ready(
        SessionImageStore.Loaded(item.image, ByteArray(0), "image/png", item.image.width, item.image.height, 0, 0, "", path),
    )
    is LightboxItem.File -> SessionImageStore.state(presentation.sessionID, presentation.run, path)
}

@Composable
private fun LightboxPage(
    presentation: SessionLightboxPresentation,
    item: LightboxItem,
    path: String,
    online: Boolean,
    isCurrent: Boolean,
    onZoom: (Boolean) -> Unit,
    dismiss: () -> Unit,
) {
    val model = LocalModel.current
    val context = LocalContext.current
    val attachment = (item as? LightboxItem.Attachment)?.ref
    val state = itemState(presentation, item, path)
    val isOff = state is SessionImageStore.State.Offline
    LaunchedEffect(presentation.sessionID, presentation.run, path, online) {
        if (item is LightboxItem.Picture) return@LaunchedEffect
        if (attachment != null) SessionImageStore.request(model.api, presentation.sessionID, presentation.machineID, attachment, retryOffline = isOff && online)
        else SessionImageStore.request(model.api, presentation.sessionID, presentation.run, path, retryOffline = isOff && online)
    }
    Box(Modifier.fillMaxSize().pointerInput(Unit) { detectTapGestures { dismiss() } }, contentAlignment = Alignment.Center) {
        @Composable
        fun note(icon: String, text: String, retry: Boolean) {
            Column(
                Modifier.padding(24.dp).pointerInput(Unit) { detectTapGestures { } },
                horizontalAlignment = Alignment.CenterHorizontally,
                verticalArrangement = Arrangement.spacedBy(8.dp),
            ) {
                Sym(icon, 26.dp, color = Color.White.copy(alpha = 0.6f))
                T(fileBaseName(path), style = Type.subheadline.medium, color = Color.White)
                T(text, style = Type.footnote, color = Color.White.copy(alpha = 0.7f), align = androidx.compose.ui.text.style.TextAlign.Center)
                if (retry && attachment != null) {
                    T(
                        L("Retry"),
                        Modifier.padding(top = 4.dp).background(Color.White.copy(alpha = 0.14f), CircleShape)
                            .tap(id = "lightbox-retry") { SessionImageStore.retry(model.api, presentation.sessionID, presentation.machineID, attachment) }
                            .padding(horizontal = 16.dp, vertical = 8.dp),
                        style = Type.subheadline.medium, color = Color.White,
                    )
                }
            }
        }
        when (state) {
            null, SessionImageStore.State.Loading -> ActivityIndicator()
            is SessionImageStore.State.Ready -> {
                val loaded = state.loaded
                var full by remember(loaded.resolvedPath) { mutableStateOf<ImageBitmap?>(null) }
                LaunchedEffect(loaded.resolvedPath) {
                    if (loaded.data.isNotEmpty()) full = withContext(Dispatchers.Default) { SessionImageStore.decode(loaded.data, 4096)?.image }
                }
                ZoomableImage(full ?: loaded.thumbnail, isCurrent, onZoom, dismiss)
            }
            SessionImageStore.State.Offline -> note("icloud.slash", L("%@ is offline · Shows automatically when back", model.machineName(presentation.machineID)), true)
            is SessionImageStore.State.TooLarge -> note("doc", L("This file is %@, too large to show here", sizeText(context, state.bytes)), false)
            SessionImageStore.State.Missing, is SessionImageStore.State.Failed -> note("doc", L("File not found"), true)
        }
    }
}

/**
 * The picture fitted under the bar (68 above, 28 below, 12 at the sides), pinched up to 4×, a double tap 2.4× where
 * it falls and back; a tap beside it puts the Lightbox away. One finger moves it only while it is closer.
 */
@Composable
internal fun ZoomableImage(image: ImageBitmap, isCurrent: Boolean, onZoom: (Boolean) -> Unit, dismiss: () -> Unit) {
    val scope = rememberCoroutineScope()
    var scale by remember { mutableFloatStateOf(1f) }
    var offset by remember { mutableStateOf(Offset.Zero) }
    LaunchedEffect(isCurrent) {
        if (!isCurrent) {
            scale = 1f
            offset = Offset.Zero
        }
    }
    BoxWithConstraints(Modifier.fillMaxSize().testTag("lightbox-image")) {
        val density = LocalDensity.current
        val boxW = constraints.maxWidth.toFloat()
        val boxH = constraints.maxHeight.toFloat()
        val (padTop, padBottom, padSide, shift) = with(density) { listOf(68.dp.toPx(), 28.dp.toPx(), 12.dp.toPx(), 14.dp.toPx()) }
        val fit = min(max(1f, boxW - padSide * 2) / image.width, max(1f, boxH - padTop - padBottom) / image.height)
        val w = image.width * fit
        val h = image.height * fit
        fun clamp(o: Offset, s: Float) = Offset(
            o.x.coerceIn(-max(0f, (w * s - boxW) / 2), max(0f, (w * s - boxW) / 2)),
            o.y.coerceIn(-max(0f, (h * s - boxH) / 2), max(0f, (h * s - boxH) / 2)),
        )
        fun set(s: Float, o: Offset) {
            scale = s
            offset = clamp(o, s)
            onZoom(s > 1.02f)
        }
        fun animate(toScale: Float, toOffset: Offset) {
            val fromS = scale
            val fromO = offset
            scope.launch {
                val a = Animatable(0f)
                a.animateTo(1f, tween(260)) { set(fromS + (toScale - fromS) * value, fromO + (toOffset - fromO) * value) }
            }
        }
        val center = Offset(boxW / 2, boxH / 2 + shift)
        Box(
            Modifier
                .fillMaxSize()
                .pointerInput(image) {
                    detectTapGestures(
                        onDoubleTap = { pt ->
                            if (scale > 1.05f) animate(1f, Offset.Zero)
                            else {
                                val s = 2.4f
                                // The point tapped comes to the middle, as zoom(to:) frames it.
                                animate(s, (center - pt) * s + (offset * s))
                            }
                        },
                        onTap = { pt ->
                            val inside = abs(pt.x - (center.x + offset.x)) <= w * scale / 2 && abs(pt.y - (center.y + offset.y)) <= h * scale / 2
                            if (!inside) dismiss()
                        },
                    )
                }
                .pointerInput(image) {
                    awaitEachGesture {
                        awaitFirstDown(requireUnconsumed = false)
                        do {
                            val event = awaitPointerEvent()
                            val fingers = event.changes.count { it.pressed }
                            if (fingers >= 2 || scale > 1.01f) {
                                val zoom = event.calculateZoom()
                                val pan = event.calculatePan()
                                val c = event.calculateCentroid(useCurrent = true)
                                val s = (scale * zoom).coerceIn(1f, 4f)
                                val k = s / scale
                                // Keeps what is under the fingers there as it grows.
                                val around = if (c == Offset.Unspecified) center else c
                                set(s, (offset - (around - center)) * k + (around - center) + pan)
                                event.changes.forEach { if (it.positionChanged()) it.consume() }
                            }
                        } while (event.changes.any { it.pressed })
                        if (scale < 1.01f && (scale != 1f || offset != Offset.Zero)) set(1f, Offset.Zero)
                    }
                },
        ) {
            Image(
                image, null,
                Modifier
                    .align(Alignment.Center)
                    .size(with(density) { w.toDp() }, with(density) { h.toDp() })
                    .graphicsLayer {
                        scaleX = scale
                        scaleY = scale
                        translationX = offset.x
                        translationY = offset.y + shift
                    },
                contentScale = ContentScale.Fit,
            )
        }
    }
}

/** Where the session's pages show the Lightbox: over everything, while files has one. */
@Composable
fun SessionLightboxHost(files: SessionFilesModel) {
    val shown = files.lightbox ?: return
    androidx.compose.runtime.key(shown.id) { SessionImageLightbox(shown, files) { files.lightbox = null } }
}
