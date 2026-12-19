package io.hermesh.android.session

import android.net.Uri
import androidx.compose.runtime.compositionLocalOf
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateMapOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import androidx.compose.ui.graphics.ImageBitmap
import hermesh.session.v1.SessionOuterClass.AttachmentRef
import hermesh.session.v1.SessionOuterClass.ListFilesResponse
import hermesh.session.v1.SessionOuterClass.ResolvedFile
import io.hermesh.android.AppAPI
import io.hermesh.android.Route
import io.hermesh.android.listFiles
import io.hermesh.android.resolveFiles
import io.hermesh.sessions.FileView
import io.hermesh.sessions.fileAppearance
import io.hermesh.sessions.fileView
import io.hermesh.sessions.isSessionImage
import io.hermesh.sessions.sameImagePath
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.async
import kotlinx.coroutines.awaitAll
import kotlinx.coroutines.launch
import kotlinx.coroutines.sync.Semaphore
import kotlinx.coroutines.sync.withPermit
import kotlinx.coroutines.yield
import java.util.UUID

// A coding session's files on the phone (docs/session-files.md §4), as the Mac shows them: the files a reply links
// are tags, which the session's machine is asked about once per reply; a tap opens the file on a page of its own, as
// the reply's turn left it, with the current one a tap away.

/** The session whose replies are shown, for their tags; null outside a session (Her's words). */
val LocalSessionFiles = compositionLocalOf<SessionFilesModel?> { null }

/** The turn a reply belongs to: its links open the files as that turn left them. */
val LocalFilesRun = compositionLocalOf { "" }

/** Flattened visible entry in the session's tree. */
data class SessionTreeRow(val path: String, val name: String, val dir: Boolean, val size: Long, val sizeLabel: String, val depth: Int, val dimmed: Boolean)

/** Resolved file tags of recent sessions, so reopening one needs no second wait. */
class SessionFilesCache {
    private val keeps = 20
    private val held = HashMap<String, SessionFilesModel>()
    private val order = ArrayList<String>()

    fun model(sessionID: String, api: AppAPI?): SessionFilesModel {
        if (sessionID.isEmpty()) return SessionFilesModel("", api)
        val m = held[sessionID] ?: SessionFilesModel(sessionID, api)
        m.api = api
        held[sessionID] = m
        order.remove(sessionID)
        order.add(sessionID)
        while (order.size > keeps) held.remove(order.removeAt(0))
        return m
    }

    fun forget(sessionID: String) {
        held.remove(sessionID)
        order.remove(sessionID)
    }

    fun forgetAll() {
        held.clear()
        order.clear()
    }
}

/** One picture in the Lightbox: a reply's file, a picture the owner sent with a prompt, or one already on the phone. */
sealed class LightboxItem {
    data class File(val item: ReplyImageItem) : LightboxItem()
    data class Attachment(val ref: AttachmentRef) : LightboxItem()

    /** A picture already here (Her's conversation): its name, and whether it can be kept. */
    data class Picture(val name: String, val image: ImageBitmap, val keep: Boolean) : LightboxItem()
}

data class SessionLightboxPresentation(
    val sessionID: String,
    val machineID: String,
    val run: String,
    val items: List<LightboxItem>,
    val initialIndex: Int,
    val id: String = UUID.randomUUID().toString(),
)

/** What the session's machine said the paths its replies wrote are, asked a frame's worth at a time and per turn. */
class SessionFilesModel(var sessionID: String, var api: AppAPI?) {
    private val scope = CoroutineScope(SupervisorJob() + Dispatchers.Main.immediate)
    var known by mutableStateOf(emptyMap<String, ResolvedFile>())
        private set
    var lightbox by mutableStateOf<SessionLightboxPresentation?>(null)
    private val galleriesByRun = HashMap<String, MutableList<List<ReplyImageItem>>>()
    private val askedAt = HashMap<String, Long>()
    private val pending = LinkedHashMap<String, MutableSet<String>>()
    private val order = ArrayList<String>()
    private var scheduled = false

    private fun key(run: String, path: String) = "$run\u0000$path"

    fun info(run: String, path: String): ResolvedFile? = known[key(run, path)]

    fun registerGallery(run: String, gallery: List<ReplyImageItem>) {
        if (gallery.isEmpty()) return
        val list = galleriesByRun.getOrPut(run) { mutableListOf() }
        if (gallery !in list) list.add(gallery)
    }

    fun gallery(run: String, containing: String): List<ReplyImageItem>? =
        galleriesByRun[run]?.firstOrNull { g -> g.any { sameImagePath(it.path, containing) } }

    fun openLightbox(run: String, path: String, machineID: String = "", gallery: List<ReplyImageItem>? = null) {
        val list = gallery ?: gallery(run, path) ?: listOf(ReplyImageItem(path, ""))
        val idx = list.indexOfFirst { sameImagePath(it.path, path) }.coerceAtLeast(0)
        lightbox = SessionLightboxPresentation(sessionID, machineID, run, list.map { LightboxItem.File(it) }, idx)
    }

    // The folder's tree, as it is now (the drawer on a file's page, the side panel's tree).

    /** A folder's entries once read, or why not. */
    val dirs = mutableStateMapOf<String, Result<ListFilesResponse>>()

    /** The folders opened in the tree. */
    var expanded by mutableStateOf(emptySet<String>())

    val treeRows: List<SessionTreeRow>
        get() {
            val out = mutableListOf<SessionTreeRow>()
            fun walk(dir: String, depth: Int) {
                val res = dirs[dir]?.getOrNull() ?: return
                for (e in res.entriesList) {
                    val path = if (dir.isEmpty()) e.name else "$dir/${e.name}"
                    val app = fileAppearance(e.name, e.dir)
                    out += SessionTreeRow(path, e.name, e.dir, e.size, if (e.dir) "" else sessionFileSizeText(e.size), depth, app.dimmed)
                    if (e.dir && path in expanded) walk(path, depth + 1)
                }
            }
            walk("", 0)
            return out
        }

    suspend fun listDir(dir: String) {
        val api = api ?: return
        if (sessionID.isEmpty()) return
        dirs[dir] = runCatching { api.listFiles(sessionID, "", dir) }
    }

    fun toggleDir(dir: String) {
        if (dir in expanded) {
            expanded = expanded - dir
        } else {
            expanded = expanded + dir
            if (dirs[dir] == null) scope.launch { listDir(dir) }
        }
    }

    /** The tree opened down to a file: every folder above it. */
    fun reveal(path: String) {
        val parts = path.split("/").filter { it.isNotEmpty() }.dropLast(1)
        for (i in parts.indices) {
            val dir = parts.subList(0, i + 1).joinToString("/")
            expanded = expanded + dir
            if (dirs[dir] == null) scope.launch { listDir(dir) }
        }
        if (dirs[""] == null) scope.launch { listDir("") }
    }

    // The side panel, on a wide screen (docs/session-files.md §15).

    /** Shown beside the conversation; taking the page whole. */
    var panelOpen by mutableStateOf(false)
    var panelMax by mutableStateOf(false)

    /** Whether the bottom directory-tree drawer is up over the active file tab. */
    var panelDrawer by mutableStateOf(false)
    var tabs by mutableStateOf(emptyList<PanelTab>())
    var activeTab by mutableStateOf<String?>(null)

    /** A file being shared from the side panel. */
    var sharing by mutableStateOf<Uri?>(null)

    /** Resolved workspace folder per tab, for Copy Path. */
    var folders by mutableStateOf(emptyMap<String, String>())

    /** Opens a file a reply names, or an attachment, in a tab of its own; the tab it already has comes forward. */
    fun openTab(run: String, path: String, line: Int? = null, endLine: Int? = null, pageTitle: String = "", attachment: AttachmentRef? = null) {
        val kind = when {
            attachment == null && fileView(path) == FileView.Page -> PanelTab.Kind.Page
            attachment == null -> PanelTab.Kind.Files
            else -> PanelTab.Kind.Attachment
        }
        val i = tabs.indexOfFirst { it.kind == kind && it.run == run && it.path == path && it.attachment == attachment }
        if (i >= 0) {
            var t = tabs[i]
            if (line != null) t = t.copy(line = line, endLine = endLine)
            if (pageTitle.isNotEmpty() && t.pageTitle.isEmpty()) t = t.copy(pageTitle = pageTitle)
            tabs = tabs.toMutableList().also { it[i] = t }
            activeTab = t.id
        } else {
            add(PanelTab(kind = kind, run = run, path = path, line = line, endLine = endLine, replyRun = run, pageTitle = pageTitle, attachment = attachment))
        }
        if (attachment == null && path.isNotEmpty()) reveal(path)
        panelDrawer = false
        panelOpen = true
    }

    /** 项目文件: the tree alone, a files tab with no file yet. */
    fun openProject() {
        val t = tabs.firstOrNull { it.kind == PanelTab.Kind.Files && it.path.isEmpty() }
        if (t != null) activeTab = t.id else add(PanelTab(kind = PanelTab.Kind.Files))
        panelDrawer = false
        reveal("")
        panelOpen = true
    }

    /** 改动: per-turn or cumulative workspace changes in the wide side panel. */
    fun openChanges(turn: Int = 0) {
        val i = tabs.indexOfFirst { it.kind == PanelTab.Kind.Changes }
        val scope = if (turn > 0) PanelTab.ChangesScope.Turn else PanelTab.ChangesScope.All
        if (i >= 0) {
            val t = tabs[i].copy(changesScope = scope, changesTurn = if (turn > 0) turn else tabs[i].changesTurn, changesPath = "")
            tabs = tabs.toMutableList().also { it[i] = t }
            activeTab = t.id
        } else {
            add(PanelTab(kind = PanelTab.Kind.Changes, changesScope = scope, changesTurn = turn.coerceAtLeast(0)))
        }
        panelDrawer = false
        panelOpen = true
    }

    /** From ⋯ › 项目文件 on a wide screen: the bottom tree drawer when a file tab is in front, else 项目文件. */
    fun showProjectFiles() {
        val t = tabs.firstOrNull { it.id == activeTab }
        if (panelOpen && t != null && t.kind == PanelTab.Kind.Files && t.path.isNotEmpty()) {
            reveal(t.path)
            panelDrawer = true
        } else {
            openProject()
        }
    }

    /** A file picked in the tree: in the tab the tree is in; a .html is a page, its own tab; a picture, the Lightbox. */
    fun openFromTree(path: String, machineID: String = "") {
        if (isSessionImage(path)) {
            openLightbox("", path, machineID)
            return
        }
        val i = tabs.indexOfFirst { it.id == activeTab }
        if (fileView(path) == FileView.Page || i < 0 || tabs[i].kind != PanelTab.Kind.Files) return openTab("", path)
        tabs = tabs.toMutableList().also { it[i] = it[i].copy(path = path, run = "", replyRun = "", line = null, endLine = null, source = false) }
        reveal(path)
    }

    fun closeTab(id: String) {
        val i = tabs.indexOfFirst { it.id == id }
        if (i < 0) return
        tabs = tabs.toMutableList().also { it.removeAt(i) }
        folders = folders - id
        if (activeTab == id) {
            activeTab = tabs.getOrNull(i)?.id ?: tabs.lastOrNull()?.id
            panelDrawer = false
        }
        // The last one closed, the panel goes.
        if (tabs.isEmpty()) {
            panelOpen = false
            panelMax = false
            panelDrawer = false
        }
    }

    fun updateTab(id: String, change: (PanelTab) -> PanelTab) {
        tabs = tabs.map { if (it.id == id) change(it) else it }
    }

    private fun add(tab: PanelTab) {
        val at = tabs.indexOfFirst { it.id == activeTab }.let { if (it >= 0) it + 1 else tabs.size }
        tabs = tabs.toMutableList().also { it.add(at, tab) }
        activeTab = tab.id
    }

    fun want(run: String, paths: List<String>) {
        if (paths.isEmpty()) return
        val now = System.nanoTime()
        var added = false
        for (p in paths) {
            val k = key(run, p)
            val recent = askedAt[k]?.let { now - it < NOW_TTL } ?: false
            val had = known[k]
            if (had != null && (had.turn > 0 || recent)) continue
            if (had == null && recent) continue
            askedAt[k] = now
            if (pending[run] == null) order.add(run)
            pending.getOrPut(run) { mutableSetOf() }.add(p)
            added = true
        }
        if (!added || scheduled) return
        scheduled = true
        scope.launch {
            yield()
            flush()
        }
    }

    /** Re-asks paths that were resolved before their turn captured a checkpoint, once the turn ends. */
    fun refreshLive() {
        val retry = HashMap<String, MutableList<String>>()
        for ((k, f) in known) {
            if (f.turn != 0) continue
            val parts = k.split("\u0000", limit = 2)
            if (parts.size != 2 || parts[0].isEmpty()) continue
            askedAt.remove(k)
            retry.getOrPut(parts[0]) { mutableListOf() }.add(parts[1])
        }
        for ((run, paths) in retry) want(run, paths)
        SessionImageStore.forgetMissing(sessionID)
    }

    private fun flush() {
        val runs = order.toList()
        val batch = pending.mapValues { it.value.toList() }
        order.clear()
        pending.clear()
        scheduled = false
        val api = api
        if (api == null || sessionID.isEmpty()) {
            for ((run, list) in batch) for (p in list) askedAt.remove(key(run, p))
            return
        }
        val sid = sessionID
        val work = runs.reversed().mapNotNull { run -> batch[run]?.takeIf { it.isNotEmpty() }?.let { run to it } }
        if (work.isEmpty()) return
        // Newest replies first, at most 4 at once, all the answers written in one change.
        scope.launch {
            val gate = Semaphore(4)
            val outcomes = work.map { (run, paths) ->
                async { gate.withPermit { Triple(run, paths, runCatching { api.resolveFiles(sid, run, paths).filesList }.getOrNull()) } }
            }.awaitAll()
            val next = known.toMutableMap()
            var changed = false
            for ((run, paths, files) in outcomes) {
                if (files == null) {
                    for (p in paths) askedAt.remove(key(run, p))
                    continue
                }
                files.forEachIndexed { i, f ->
                    if (i >= paths.size) return@forEachIndexed
                    val k = key(run, paths[i])
                    if (next[k] != f) {
                        next[k] = f
                        changed = true
                    }
                }
            }
            if (changed) known = next
        }
    }

    companion object {
        /** A path read before its turn had a checkpoint (turn == 0) may be asked again after this long, as on the Mac. */
        private const val NOW_TTL = 10_000_000_000L
    }
}

/**
 * A tab of the side panel: a file at a turn ("" for as it is now; with no path, the tree alone: 项目文件); a .html
 * running; a file the owner sent with a prompt; the session's changes.
 */
data class PanelTab(
    val kind: Kind,
    val run: String = "",
    val path: String = "",
    val line: Int? = null,
    val endLine: Int? = null,
    /** The turn of the reply it was opened from: where "Show Version at Reply" goes back to. */
    val replyRun: String = "",
    /** The running HTML page's document title, once reported; empty falls back to the filename without .html. */
    val pageTitle: String = "",
    val source: Boolean = false,
    val attachment: AttachmentRef? = null,
    val changesScope: ChangesScope = ChangesScope.All,
    val changesTurn: Int = 0,
    val changesPath: String = "",
    val id: String = UUID.randomUUID().toString(),
) {
    enum class Kind { Files, Page, Attachment, Changes }
    enum class ChangesScope { Turn, All }
}

/** Where a tag goes when tapped: the session page's link handler takes it. */
object FileRefLink {
    const val SCHEME = "hermesh-file-ref"

    fun url(run: String, path: String, line: Int?, endLine: Int?, folder: Boolean = false): String =
        Uri.Builder().scheme(SCHEME).authority(if (folder) "folder" else "open")
            .appendQueryParameter("r", run).appendQueryParameter("p", path)
            .apply {
                line?.let { appendQueryParameter("l", it.toString()) }
                endLine?.let { appendQueryParameter("e", it.toString()) }
            }.build().toString()

    fun route(url: String, session: String): Route? {
        val u = runCatching { Uri.parse(url) }.getOrNull() ?: return null
        if (u.scheme != SCHEME) return null
        val path = u.getQueryParameter("p") ?: return null
        if (u.authority == "folder") return Route.SessionFolder(session, path)
        return Route.SessionFile(session, u.getQueryParameter("r") ?: "", path, u.getQueryParameter("l")?.toIntOrNull() ?: 0, u.getQueryParameter("e")?.toIntOrNull() ?: 0)
    }
}

/** Compact tabular byte units matching the Mac tree (459 B, 2 KB, 9.4 KB). */
fun sessionFileSizeText(bytes: Long): String {
    if (bytes < 1024) return "$bytes B"
    val units = listOf("KB", "MB", "GB")
    var v = bytes / 1024.0
    var u = 0
    while (v >= 1024 && u < units.size - 1) {
        v /= 1024
        u += 1
    }
    if (v < 10 && kotlin.math.abs(v - kotlin.math.round(v)) >= 0.05) return String.format(java.util.Locale.ROOT, "%.1f %s", v, units[u])
    return "${kotlin.math.round(v).toLong()} ${units[u]}"
}
