package io.hermesh.android.her

import androidx.compose.foundation.Image
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.WindowInsets
import androidx.compose.foundation.layout.asPaddingValues
import androidx.compose.foundation.layout.aspectRatio
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.statusBars
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.layout.widthIn
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.verticalScroll
import androidx.compose.runtime.Composable
import androidx.compose.runtime.DisposableEffect
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.key
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.rememberUpdatedState
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.alpha
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.ImageBitmap
import androidx.compose.ui.layout.ContentScale
import androidx.compose.ui.layout.onSizeChanged
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.selected
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import io.hermesh.android.LocalModel
import io.hermesh.android.links.NeedsUpdateView
import io.hermesh.android.session.CodePage
import io.hermesh.android.session.FileCard
import io.hermesh.android.session.MarkdownText
import io.hermesh.android.session.PdfPages
import io.hermesh.android.session.SearchField
import io.hermesh.android.session.SessionImageStore
import io.hermesh.android.session.ZoomableImage
import io.hermesh.android.ui.ActivityIndicator
import io.hermesh.android.ui.BarButton
import io.hermesh.android.ui.BarHeight
import io.hermesh.android.ui.Capsule
import io.hermesh.android.ui.ContextMenu
import io.hermesh.android.ui.GroupCard
import io.hermesh.android.ui.ListRow
import io.hermesh.android.ui.LocalSystemBars
import io.hermesh.android.ui.MenuItem
import io.hermesh.android.ui.Page
import io.hermesh.android.ui.PageLoader
import io.hermesh.android.ui.PresentedSheet
import io.hermesh.android.ui.Rounded
import io.hermesh.android.ui.SECTION_MARGIN
import io.hermesh.android.ui.Segmented
import io.hermesh.android.ui.SheetBar
import io.hermesh.android.ui.SheetHeight
import io.hermesh.android.ui.Sym
import io.hermesh.android.ui.T
import io.hermesh.android.ui.Type
import io.hermesh.android.ui.Unavailable
import io.hermesh.android.ui.colors
import io.hermesh.android.ui.glass
import io.hermesh.android.ui.listEnd
import io.hermesh.android.ui.medium
import io.hermesh.android.ui.previewFile
import io.hermesh.android.ui.section
import io.hermesh.android.ui.semibold
import io.hermesh.android.ui.shareFile
import io.hermesh.android.ui.tap
import io.hermesh.her.HerBot
import io.hermesh.her.HerDeliveredFile
import io.hermesh.her.HerDeliveries
import io.hermesh.her.HerDelivery
import io.hermesh.her.HerDeliveryDay
import io.hermesh.her.HerDeliverySourceCount
import io.hermesh.her.HerDeliverySources
import io.hermesh.her.HerMachine
import io.hermesh.her.HerSourceFilter
import io.hermesh.her.JSON
import io.hermesh.her.herAnswers
import io.hermesh.her.herDeliveryGroups
import io.hermesh.her.herEnvironments
import io.hermesh.her.herPick
import io.hermesh.her.herReachable
import io.hermesh.kit.Formats
import io.hermesh.kit.L
import io.hermesh.kit.trimSpaces
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext
import java.io.File
import java.time.Instant
import java.time.LocalDate
import java.time.ZoneId
import java.time.format.DateTimeFormatter
import java.time.format.FormatStyle

// The files Her sent, in a place of their own (docs/her-deliverables.md §3.3): a page pushed from her page's top, as
// the Mac's panel lists them. Newest first, searched and filtered by her, grouped here by time; a file sent again from
// the same path is one row, its versions under it. A file opens on a page of its own, from the copy her kept of it as
// it was sent, with Her's words at the head of the text and Reply, Show in Conversation and Share in the bar. Three
// tabs: all of them, documents and media, the media as a grid. Once read, a file is kept on this phone by its hash, so
// it opens while her machine is offline too. Where the files came from is in a sheet from the bar's filter button
// (§3.5). As iOS's HerFilesPage.swift.

/** The environment her page shows, with Her as it lists her. */
@Composable
fun HerFilesPage() {
    val model = LocalModel.current
    val m = herPick(herEnvironments(model.machines), model.her.machine)
    if (m == null) {
        Page(L("Files")) {
            item(key = "off") {
                Unavailable("tray", L("Her isn’t on"), L("The files Her sends you show here once she runs on one of your machines."), Modifier.padding(top = 120.dp))
            }
        }
        return
    }
    val chat = model.her.chat(m.machineId, model = model)
    HerConnections(chat, m)
    val bot = chat.bot
    when {
        herAnswers(m.her, "deliveries/list") == false -> Page(L("Files")) { item(key = "needs-update") { NeedsUpdateView(m.machineName) } }
        bot != null -> key(chat) { HerFilesList(chat, m, bot) }
        else -> Page(L("Files")) { item(key = "loading") { PageLoader(L("Reading the conversation…"), bare = true) } }
    }
}

/** A file and which of its versions shows. */
private data class Shown(val file: HerDeliveredFile, val version: Int)

/** Which of the files show. */
private enum class FilesTab { ALL, DOCUMENTS, MEDIA }

/** What the list asks her for, again whenever it changes. */
private data class Asked(val query: String, val tab: FilesTab, val source: HerSourceFilter?, val latest: Int, val online: Boolean)

@Composable
private fun HerFilesList(chat: HerChat, machine: HerMachine, bot: HerBot) {
    val model = LocalModel.current
    val context = LocalContext.current
    val scope = rememberCoroutineScope()
    val p = colors
    var query by remember { mutableStateOf("") }
    var tab by remember { mutableStateOf(FilesTab.ALL) }
    var source by remember { mutableStateOf<HerSourceFilter?>(null) }
    var sources by remember { mutableStateOf<HerDeliverySources?>(null) }
    var choosing by remember { mutableStateOf(false) }
    var list by remember { mutableStateOf<HerDeliveries?>(null) }
    var failed by remember { mutableStateOf<String?>(null) }
    var older by remember { mutableStateOf(false) }
    var loadingMore by remember { mutableStateOf(false) }
    var shown by remember { mutableStateOf<Shown?>(null) }
    // The latest send the list showed, and the mark it opened with: leaving is having seen it.
    var sawUpTo by remember { mutableIntStateOf(0) }
    var seenBefore by remember { mutableStateOf<Int?>(null) }

    // The machine can be reached: the list is asked for at once, on a connection of its own.
    val online = herReachable(machine)
    // What a tab shows: all (null), only media, or only documents.
    val media: Boolean? = if (tab == FilesTab.ALL) null else tab == FilesTab.MEDIA
    val q = trimSpaces(query)

    // Offline, or until her answers: the first page this phone keeps, searched and filtered here.
    val keptList: HerDeliveries? = chat.kept?.deliveries?.let { kept ->
        val lq = q.lowercase()
        HerDeliveries(
            kept.files.filter { f ->
                (tab == FilesTab.ALL || f.kind.isMedia == (tab == FilesTab.MEDIA)) && (source?.let(f::from) ?: true) &&
                    (lq.isEmpty() || (listOf(f.name) + f.versions.flatMap { listOf(it.text ?: "", it.source?.name ?: "") }).any { it.lowercase().contains(lq) })
            },
            kept.seen,
        )
    }
    val shownList = list ?: keptList
    val seen = shownList?.seen ?: 0
    val groups = shownList?.let { herDeliveryGroups(it.files, model.now, ZoneId.systemDefault()) } ?: emptyList()

    fun params(before: Int? = null): JSON {
        val pairs = mutableListOf<Pair<String, Any?>>("bot_id" to bot.id)
        if (q.isNotEmpty()) pairs += "query" to q
        if (media != null) pairs += "media" to media
        source?.let { pairs += "source" to it.json }
        if (before != null) pairs += "before" to before
        return JSON.obj(*pairs.toTypedArray())
    }

    // The pages under this one are hidden, and their effects with them: the environment's connection is this page's to hold while it shows.
    val running = online && machine.her.running
    LaunchedEffect(running) { if (running) chat.followEnvironment() }
    LaunchedEffect(Asked(q, tab, source, bot.deliveriesLatest, online)) {
        if (!online) return@LaunchedEffect
        try {
            list = HerDeliveries.of(chat.callAlone("deliveries/list", params()))?.only(media)
            failed = null
            older = false
        } catch (ce: CancellationException) {
            throw ce
        } catch (e: Exception) {
            older = needsUpdate(e)
            failed = e.message ?: ""
        }
    }
    // Where the files came from, for the filter: none from a her that cannot say, and then no filter button.
    LaunchedEffect(bot.deliveriesLatest, online) {
        if (!online) return@LaunchedEffect
        sources = runCatching { chat.callAlone("deliveries/sources", JSON.obj("bot_id" to bot.id)) }.getOrNull()?.let(HerDeliverySources::of)
    }
    // What the list showed, from the first time it shows: leaving is having seen up to there.
    LaunchedEffect(shownList?.files?.mapNotNull { it.latest?.seq }) {
        val s = shownList ?: return@LaunchedEffect
        if (seenBefore == null) seenBefore = s.seen
        sawUpTo = maxOf(sawUpTo, s.files.mapNotNull { it.latest?.seq }.maxOrNull() ?: 0)
    }
    val leaving by rememberUpdatedState {
        if (sawUpTo > (seenBefore ?: 0) && herReachable(machine)) {
            val upTo = sawUpTo
            seenBefore = upTo
            model.scope.launch { chat.seeDeliveries(bot.id, upTo) }
        }
    }
    DisposableEffect(Unit) { onDispose { leaving() } }

    fun canOpen(f: HerDeliveredFile, version: Int): Boolean {
        val v = f.versions.getOrNull(version) ?: return false
        return online || chat.keeps(v.sha256, f.name)
    }

    fun open(f: HerDeliveredFile, version: Int) {
        if (!canOpen(f, version)) return model.show(L("%@ is offline; this file opens once it is back", machine.machineName))
        shown = Shown(f, version)
    }

    fun show(f: HerDeliveredFile, version: Int) {
        val v = f.versions[version]
        val current = bot.sessionID
        if (current != null && v.sessionID != current) return model.show(L("This came from a cleared conversation"))
        shown = null
        model.openHer(chat.machineID)
        model.scope.launch { chat.reveal(v.callID) }
    }

    fun reply(f: HerDeliveredFile, version: Int) {
        shown = null
        chat.reply(f.quote(f.versions[version]))
        model.openHer(chat.machineID)
    }

    fun share(f: HerDeliveredFile, version: Int) {
        if (!canOpen(f, version)) return model.show(L("%@ is offline; this file opens once it is back", machine.machineName))
        val v = f.versions[version]
        scope.launch { chat.download(f.path, v.snapshot, v.sha256)?.let { shareFile(context, sharedCopy(it), herMime(it)) } }
    }

    fun loadMore() {
        val next = list?.next ?: return
        if (loadingMore) return
        loadingMore = true
        scope.launch {
            try {
                val page = runCatching { chat.callAlone("deliveries/list", params(before = next)) }.getOrNull()?.let(HerDeliveries::of)
                val had = list
                if (page != null && had != null) list = had.joined(page.only(media))
            } finally {
                loadingMore = false
            }
        }
    }

    // The search, the tabs and the source chosen stay under the bar, as iOS keeps its search and the tabs' inset.
    val density = LocalDensity.current
    var header by remember { mutableIntStateOf(0) }
    val top = (if (LocalSystemBars.current) WindowInsets.statusBars.asPaddingValues().calculateTopPadding() else 0.dp) + BarHeight
    Box(Modifier.fillMaxSize().testTag("her-files")) {
        Page(
            L("Files"),
            contentPadding = PaddingValues(top = with(density) { header.toDp() }),
            trailing = sources?.let { s ->
                {
                    val chosen = source
                    val label = L("Filter by Source")
                    Box(
                        Modifier.size(44.dp).then(if (chosen != null) Modifier.background(p.accent, CircleShape) else Modifier.glass(CircleShape))
                            .tap(enabled = online || chosen != null, id = "her-files-sources", label = label) { choosing = true }
                            .semantics { if (chosen != null) contentDescription = "$label, ${sourceName(chosen, s.source(chosen))}" },
                        contentAlignment = Alignment.Center,
                    ) {
                        Sym("line.3.horizontal.decrease", 19.dp, color = if (chosen != null) Color.White else if (online) p.label else p.tertiaryLabel)
                    }
                }
            },
        ) {
            if (!online && shownList != null) {
                section("offline") {
                    ListRow(Modifier.testTag("her-files-offline")) {
                        Sym("icloud.slash", 15.dp, color = p.secondaryLabel)
                        T(
                            L("%@ is offline. This is the list as last seen; files opened before are on this iPhone, the rest wait for it.", machine.machineName),
                            Modifier.weight(1f), style = Type.footnote, color = p.secondaryLabel,
                        )
                    }
                }
            }
            for (g in groups) {
                item(key = "group-${g.id}") {
                    DaySection(dayTitle(g.day), g.files.size) {
                        if (tab == FilesTab.MEDIA) {
                            Column(Modifier.padding(horizontal = 16.dp, vertical = 8.dp), verticalArrangement = Arrangement.spacedBy(8.dp)) {
                                for (row in g.files.chunked(3)) {
                                    Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                                        for (f in row) Box(Modifier.weight(1f)) { HerFileThumb(chat, f, f.isNew(seen), canOpen(f, 0)) { open(f, 0) } }
                                        repeat(3 - row.size) { Spacer(Modifier.weight(1f)) }
                                    }
                                }
                            }
                        } else {
                            for (f in g.files) {
                                val earlier = bot.sessionID != null && f.versions[0].sessionID != bot.sessionID
                                ContextMenu(
                                    {
                                        buildList {
                                            add(MenuItem.Action(L("Preview"), "eye") { open(f, 0) })
                                            if (!earlier) add(MenuItem.Action(L("Show in Conversation"), "text.bubble") { show(f, 0) })
                                            add(MenuItem.Action(L("Reply to Have Her Revise"), "arrowshape.turn.up.left") { reply(f, 0) })
                                            add(MenuItem.Action(L("Share…"), "square.and.arrow.up") { share(f, 0) })
                                        }
                                    },
                                    onTap = { open(f, 0) },
                                ) { HerFileRow(f, f.isNew(seen), canOpen(f, 0)) }
                            }
                        }
                    }
                }
            }
            if (list?.next != null) {
                section("more") {
                    ListRow(Modifier.tap(id = "her-files-more") { loadMore() }) {
                        Box(Modifier.weight(1f), contentAlignment = Alignment.Center) {
                            if (loadingMore) ActivityIndicator() else T(L("Load More"), color = p.accent)
                        }
                    }
                }
            }
            val s = shownList
            when {
                s != null && s.files.isEmpty() -> item(key = "empty") {
                    val searching = q.isNotEmpty() || tab != FilesTab.ALL || source != null
                    Unavailable(
                        if (searching) "magnifyingglass" else "tray",
                        if (searching) L("Nothing Found") else L("The files Her sends you are kept here"),
                        if (searching) L("Try other words: names and what Her said with each file are both searched.")
                        else L("Reports, sheets, pictures: every file she sends in the conversation can be found here again."),
                        Modifier.padding(top = 100.dp).testTag("her-files-empty"),
                    )
                }
                s == null && older -> item(key = "needs-update") { NeedsUpdateView(machine.machineName) }
                s == null && failed != null -> item(key = "failed") {
                    Unavailable("exclamationmark.triangle", L("Can’t Read the Files"), failed, Modifier.padding(top = 100.dp))
                }
                s == null -> item(key = "loading") { Box(Modifier.fillMaxWidth().padding(top = 140.dp), contentAlignment = Alignment.Center) { ActivityIndicator() } }
            }
            listEnd()
        }
        Column(
            Modifier.padding(top = top).fillMaxWidth().background(p.groupedBackground).onSizeChanged { header = it.height }.padding(top = 4.dp, bottom = 8.dp),
            verticalArrangement = Arrangement.spacedBy(10.dp),
        ) {
            SearchField(query, { query = it }, L("Search names, or what Her said"), id = "her-files-search")
            Segmented(
                listOf(FilesTab.ALL to L("All"), FilesTab.DOCUMENTS to L("Documents"), FilesTab.MEDIA to L("Media")),
                tab, Modifier.padding(horizontal = 16.dp), id = "her-files-tabs",
            ) { tab = it }
            source?.let { f -> ChosenSource(f, sources?.source(f), media) { source = null } }
        }
    }

    sources?.let { s ->
        if (choosing) {
            HerSourcesSheet(s, media, source, close = { choosing = false }) { picked ->
                source = picked
                choosing = false
            }
        }
    }
    shown?.let { s ->
        key(s.file.path) {
            HerDeliveryPage(
                chat, bot, s.file, s.version,
                canOpen = { canOpen(s.file, it) },
                show = { show(s.file, it) },
                reply = { reply(s.file, it) },
                close = { if (shown?.file?.path == s.file.path) shown = null },
            )
        }
    }
}

/** What a day group is called. */
private fun dayTitle(day: HerDeliveryDay): String = when (day) {
    HerDeliveryDay.TODAY -> L("Today")
    HerDeliveryDay.YESTERDAY -> L("Yesterday")
    HerDeliveryDay.WEEK -> L("Past 7 Days")
    HerDeliveryDay.EARLIER -> L("Earlier")
}

/** A file's type, for the share panel and the apps that open it. */
private fun herMime(file: File): String =
    android.webkit.MimeTypeMap.getSingleton().getMimeTypeFromExtension(file.extension.lowercase()) ?: "application/octet-stream"

/** The source whose files show: its name and how many, and clearing it. */
@Composable
private fun ChosenSource(f: HerSourceFilter, s: HerDeliverySourceCount?, media: Boolean?, clear: () -> Unit) {
    val p = colors
    Row(
        Modifier.padding(horizontal = 16.dp).fillMaxWidth().background(p.accent.copy(alpha = 0.12f), Rounded(14.dp))
            .padding(start = 12.dp, end = 7.dp, top = 7.dp, bottom = 7.dp).testTag("her-files-source"),
        verticalAlignment = Alignment.CenterVertically,
        horizontalArrangement = Arrangement.spacedBy(8.dp),
    ) {
        Sym(sourceSymbol(f), 15.dp, color = p.accent)
        Row(Modifier.weight(1f), verticalAlignment = Alignment.CenterVertically) {
            T(sourceName(f, s), Modifier.weight(1f, fill = false), style = Type.subheadline.semibold, color = p.accent, maxLines = 1, overflow = TextOverflow.Ellipsis)
            if (s != null) T(" · " + L("%lld files", s.count(media)), style = Type.subheadline, color = p.accent.copy(alpha = 0.8f), maxLines = 1)
        }
        Box(
            Modifier.size(26.dp).background(p.accent.copy(alpha = 0.16f), CircleShape).tap(id = "her-files-source-clear", label = L("Show All Sources"), onClick = clear),
            contentAlignment = Alignment.Center,
        ) { Sym("xmark", 11.dp, color = p.accent) }
    }
}

/**
 * A row, two lines: the name, with the new dot and when it was last sent; then Her's words with it (its size when she
 * said nothing), and how many versions there are. The rest is on its page.
 */
@Composable
private fun HerFileRow(f: HerDeliveredFile, fresh: Boolean, enabled: Boolean) {
    val p = colors
    val context = LocalContext.current
    val v = f.versions[0]
    val size = android.text.format.Formatter.formatShortFileSize(context, v.size)
    val label = listOfNotNull(
        f.name, if (fresh) L("New file") else null, v.text, herWhen(v.sentAt),
        if (f.versions.size > 1) L("%lld versions", f.versions.size) else null,
    ).joinToString(", ")
    ListRow(Modifier.alpha(if (enabled) 1f else 0.45f).testTag("her-file-row-${f.name}").semantics(mergeDescendants = true) { contentDescription = label }) {
        HerFileIcon(f)
        Column(Modifier.weight(1f).padding(vertical = 2.dp), verticalArrangement = Arrangement.spacedBy(3.dp)) {
            Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(6.dp)) {
                T(f.name, Modifier.weight(1f, fill = false), style = Type.body.medium, maxLines = 1, overflow = TextOverflow.MiddleEllipsis)
                if (fresh) Box(Modifier.size(8.dp).background(p.accent, CircleShape))
                Spacer(Modifier.weight(1f).widthIn(min = 8.dp))
                T(herWhen(v.sentAt), style = Type.footnote.copy(fontFeatureSettings = "tnum"), color = p.secondaryLabel, maxLines = 1)
            }
            Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(6.dp)) {
                T(v.text ?: size, Modifier.weight(1f), style = Type.subheadline, color = p.secondaryLabel, maxLines = 1, overflow = TextOverflow.Ellipsis)
                if (f.versions.size > 1) {
                    T(
                        L("%lld versions", f.versions.size),
                        Modifier.background(p.accent.copy(alpha = 0.12f), Capsule).padding(horizontal = 7.dp, vertical = 2.dp),
                        style = Type.caption.semibold, color = p.accent, maxLines = 1,
                    )
                }
            }
        }
    }
}

/** When a file was last sent, as its row says it: the time under Today and Yesterday, the day before that. */
private fun herWhen(d: Instant): String {
    val zone = ZoneId.systemDefault()
    val day = d.atZone(zone).toLocalDate()
    val today = LocalDate.now(zone)
    return if (day == today || day == today.minusDays(1)) {
        DateTimeFormatter.ofLocalizedTime(FormatStyle.SHORT).withLocale(Formats.locale).withZone(zone).format(d)
    } else {
        Formats.monthDay(d, zone)
    }
}

/** A file's icon: its extension on its kind's colour. */
@Composable
private fun HerFileIcon(file: HerDeliveredFile) {
    val p = colors
    val ext = file.name.substringAfterLast('.', "").uppercase()
    val tint = when {
        ext == "PDF" -> p.red
        ext == "MD" || file.kind == HerDeliveredFile.Kind.IMAGE || file.kind == HerDeliveredFile.Kind.OTHER -> p.gray
        file.kind == HerDeliveredFile.Kind.VIDEO || file.kind == HerDeliveredFile.Kind.AUDIO -> if (p.dark) Color(0xFFFF375F) else Color(0xFFFF2D55)
        file.kind == HerDeliveredFile.Kind.DOC -> p.blue
        file.kind == HerDeliveredFile.Kind.SHEET -> p.green
        file.kind == HerDeliveredFile.Kind.SLIDE -> p.orange
        else -> p.purple
    }
    Box(Modifier.size(36.dp, 44.dp).background(tint.copy(alpha = 0.14f), Rounded(7.dp))) {
        Column(Modifier.align(Alignment.TopCenter).fillMaxWidth().padding(start = 8.dp, end = 8.dp, top = 9.dp), verticalArrangement = Arrangement.spacedBy(3.dp)) {
            repeat(3) { Box(Modifier.fillMaxWidth().height(2.dp).background(tint.copy(alpha = 0.45f), Capsule)) }
        }
        T(ext.take(4), Modifier.align(Alignment.BottomCenter).padding(bottom = 5.dp), style = Type.caption.copy(fontSize = 8.5.sp, fontWeight = FontWeight.Bold), color = tint, maxLines = 1)
    }
}

/** A picture Her sent, in the grid of media: read once it shows. */
@Composable
private fun HerFileThumb(chat: HerChat, file: HerDeliveredFile, fresh: Boolean, enabled: Boolean, open: () -> Unit) {
    val p = colors
    var picture by remember(file.path) { mutableStateOf<ImageBitmap?>(null) }
    LaunchedEffect(file.latest?.seq) {
        val v = file.latest ?: return@LaunchedEffect
        if (!enabled || file.kind != HerDeliveredFile.Kind.IMAGE) return@LaunchedEffect
        val got = chat.download(file.path, v.snapshot, v.sha256) ?: return@LaunchedEffect
        picture = withContext(Dispatchers.IO) { runCatching { SessionImageStore.decode(got.readBytes(), 600)?.image }.getOrNull() }
    }
    Box(
        Modifier.fillMaxWidth().aspectRatio(1f).clip(Rounded(10.dp)).background(p.tertiaryFill).alpha(if (enabled) 1f else 0.45f)
            .tap(id = "her-file-thumb-${file.name}", label = file.name, onClick = open),
        contentAlignment = Alignment.Center,
    ) {
        val pic = picture
        if (pic != null) Image(pic, null, Modifier.fillMaxSize(), contentScale = ContentScale.Crop) else HerFileIcon(file)
        if (fresh) Box(Modifier.align(Alignment.TopEnd).padding(7.dp).size(9.dp).background(p.accent, CircleShape))
    }
}

/**
 * A version of a file on a page of its own: what it shows as, the switch between versions, Her's words at the head of
 * its text, and Reply, Show in Conversation and Share in the bar.
 */
@Composable
private fun HerDeliveryPage(
    chat: HerChat,
    bot: HerBot,
    file: HerDeliveredFile,
    start: Int,
    canOpen: (Int) -> Boolean,
    show: (Int) -> Unit,
    reply: (Int) -> Unit,
    close: () -> Unit,
) {
    val p = colors
    val context = LocalContext.current
    var shown by remember { mutableStateOf(true) }
    var version by remember { mutableIntStateOf(start) }
    var got by remember { mutableStateOf<File?>(null) }
    var text by remember { mutableStateOf<Pair<String, Boolean>?>(null) }
    var picture by remember { mutableStateOf<ImageBitmap?>(null) }
    var failed by remember { mutableStateOf(false) }
    LaunchedEffect(shown) { if (!shown) { delay(300); close() } }
    val v = file.versions[version]
    val earlier = bot.sessionID != null && v.sessionID != bot.sessionID
    val words = v.text?.trim()?.takeIf { it.isNotEmpty() }
    LaunchedEffect(v.seq) {
        got = null
        text = null
        picture = null
        failed = false
        val f = if (canOpen(version)) chat.download(file.path, v.snapshot, v.sha256) else null
        if (f == null) {
            failed = true
            return@LaunchedEffect
        }
        withContext(Dispatchers.IO) {
            val kind = herFileKind(file.name, f.length())
            if (kind != null) runCatching { f.readText() }.getOrNull()?.let { text = it to kind }
            if (text == null && file.kind == HerDeliveredFile.Kind.IMAGE) picture = runCatching { SessionImageStore.decode(f.readBytes(), 4096)?.image }.getOrNull()
        }
        got = f
    }
    PresentedSheet(shown, { shown = false }, id = "her-delivery-page") {
        SheetBar(file.name, { shown = false }) {
            Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                if (!earlier) BarButton("text.bubble", L("Show in Conversation"), "her-delivery-show") { show(version) }
                BarButton("arrowshape.turn.up.left", L("Reply"), "her-delivery-reply") { reply(version) }
                got?.let { f -> BarButton("square.and.arrow.up", L("Share"), "her-delivery-share") { shareFile(context, sharedCopy(f), herMime(f)) } }
            }
        }
        if (file.versions.size > 1) {
            Segmented(
                file.versions.indices.map { it to L("Version %lld", file.versions.size - it) }, version,
                Modifier.padding(horizontal = 16.dp, vertical = 8.dp), id = "her-delivery-versions",
            ) { version = it }
        }
        Box(Modifier.weight(1f).fillMaxWidth(), contentAlignment = Alignment.Center) {
            val read = text
            val f = got
            when {
                read != null && read.second -> Column(Modifier.fillMaxSize().verticalScroll(rememberScrollState()).padding(top = 13.dp, bottom = 34.dp).testTag("her-delivery-text")) {
                    if (words != null) HerDeliveryNote(bot, v, words)
                    MarkdownText(read.first, Modifier.fillMaxWidth().padding(horizontal = 20.dp))
                }
                // Code scrolls in its own list of lines, Her's words above it.
                read != null -> Column(Modifier.fillMaxSize().padding(top = 13.dp).testTag("her-delivery-text")) {
                    if (words != null) HerDeliveryNote(bot, v, words)
                    Box(Modifier.weight(1f).fillMaxWidth()) { CodePage(read.first, file.name, null) }
                }
                f != null && picture != null -> ZoomableImage(picture!!, isCurrent = true, onZoom = {}, dismiss = {})
                f != null && f.extension.lowercase() == "pdf" -> PdfPages(f)
                f != null -> FileCard(file.name, android.text.format.Formatter.formatShortFileSize(context, f.length())) {
                    T(
                        L("Open"),
                        Modifier.padding(top = 6.dp).background(p.fill2, Capsule).tap(id = "her-delivery-open") { previewFile(context, sharedCopy(f), herMime(f)) }
                            .padding(horizontal = 16.dp, vertical = 8.dp),
                        style = Type.subheadline.medium, color = p.accent,
                    )
                }
                failed -> Unavailable("exclamationmark.triangle", L("Can’t Open This File"))
                else -> ActivityIndicator()
            }
        }
    }
}

/** Her's words with a file, at the head of its text. */
@Composable
private fun HerDeliveryNote(bot: HerBot, v: HerDelivery, words: String) {
    val p = colors
    val zone = ZoneId.systemDefault()
    val at = DateTimeFormatter.ofPattern(android.text.format.DateFormat.getBestDateTimePattern(Formats.locale, "MMMdjmm"), Formats.locale).withZone(zone).format(v.sentAt)
    Row(
        Modifier.padding(start = 20.dp, end = 20.dp, bottom = 6.dp).fillMaxWidth().herReplyCard().padding(horizontal = 12.dp, vertical = 9.dp),
        horizontalArrangement = Arrangement.spacedBy(9.dp),
    ) {
        HerAvatar(24.dp)
        Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(2.dp)) {
            T(L("%@ · %@", bot.name, at), style = Type.caption.semibold, color = p.secondaryLabel)
            T(words, Modifier.testTag("her-delivery-words"), style = Type.subheadline)
        }
    }
}

/** Her's colour with a hairline, on a 12-point card (the note's, smaller than her bubble's). */
@Composable
private fun Modifier.herReplyCard(): Modifier {
    val p = colors
    val shape = Rounded(12.dp)
    return this.clip(shape).background(p.reply, shape).border(0.5.dp, p.separator, shape)
}

/** A day's files on a card, under the day and how many, as iOS's header has them side by side. */
@Composable
private fun DaySection(title: String, count: Int, rows: @Composable () -> Unit) {
    Column(Modifier.fillMaxWidth().padding(horizontal = SECTION_MARGIN).padding(top = 18.dp)) {
        Row(Modifier.padding(start = 20.dp, end = 20.dp, bottom = 7.dp), horizontalArrangement = Arrangement.spacedBy(8.dp)) {
            T(title, style = Type.headline, color = colors.secondaryLabel)
            T("$count", style = Type.headline, color = colors.tertiaryLabel)
        }
        GroupCard { rows() }
    }
}

/** A source's symbol: a routine's clock, a session's code, the conversation's bubble. */
private fun sourceSymbol(f: HerSourceFilter): String = when (f) {
    HerSourceFilter.Conversation -> "bubble.left"
    is HerSourceFilter.Routine -> "clock"
    is HerSourceFilter.Session -> "chevron.left.forwardslash.chevron.right"
}

/** What a source is called: the conversation by what it is, the rest by their names as her says them now. */
private fun sourceName(f: HerSourceFilter, s: HerDeliverySourceCount?): String = when (f) {
    HerSourceFilter.Conversation -> L("Asked in the Conversation")
    is HerSourceFilter.Routine -> s?.name ?: f.id
    is HerSourceFilter.Session -> s?.name ?: f.name
}

/**
 * The filter, from the bottom: all sources; the conversation; the routines and the coding sessions that sent files, the
 * latest first, each with how many files the tab shows (one with none there can't be chosen); with many, a search. A
 * deleted routine stays, as its files do; the routines that sent no file are a line at the end.
 */
@Composable
private fun HerSourcesSheet(sources: HerDeliverySources, media: Boolean?, source: HerSourceFilter?, close: () -> Unit, pick: (HerSourceFilter?) -> Unit) {
    var shown by remember { mutableStateOf(true) }
    var query by remember { mutableStateOf("") }
    var picked by remember { mutableStateOf<Pair<HerSourceFilter?, Boolean>?>(null) }
    LaunchedEffect(shown) {
        if (!shown) {
            delay(300)
            picked?.let { pick(it.first) } ?: close()
        }
    }
    fun choose(f: HerSourceFilter?) {
        picked = f to true
        shown = false
    }
    val g = sources.groups(query)
    val searching = trimSpaces(query).isNotEmpty()
    PresentedSheet(shown, { shown = false }, id = "her-sources", height = SheetHeight.MEDIUM) {
        Box(Modifier.weight(1f)) {
            Page(
                L("Filter by Source"),
                leading = if (source != null) ({ io.hermesh.android.ui.BarTextButton(L("Clear"), "her-source-clear") { choose(null) } }) else ({}),
                trailing = { BarButton("xmark", L("Close"), "close") { shown = false } },
            ) {
                // With more sources than this, a search.
                if (sources.sources.size > 8) item(key = "search") { Box(Modifier.padding(top = 4.dp)) { SearchField(query, { query = it }, L("Search routines"), id = "her-sources-search") } }
                if (!searching) {
                    section("all") {
                        SourceOption("tray.2", L("All Sources"), sources.sources.sumOf { it.count(media) }, source == null, false, "her-source-all") { choose(null) }
                    }
                }
                g.conversation?.let { c -> section("conversation") { SourceRow(c, media, source) { choose(it) } } }
                if (g.routines.isNotEmpty()) section("routines", header = L("Routines")) { for (r in g.routines) SourceRow(r, media, source) { choose(it) } }
                if (g.sessions.isNotEmpty()) section("sessions", header = L("Coding Sessions")) { for (r in g.sessions) SourceRow(r, media, source) { choose(it) } }
                if (!searching && sources.silent > 0) {
                    item(key = "silent") {
                        T(L("%lld more routines haven’t sent a file, so they aren’t listed.", sources.silent), Modifier.padding(start = 36.dp, end = 36.dp, top = 12.dp), style = Type.footnote, color = colors.secondaryLabel)
                    }
                }
                if (searching && g.conversation == null && g.routines.isEmpty() && g.sessions.isEmpty()) {
                    item(key = "none") { Unavailable("magnifyingglass", L("No Results for “%@”", query), L("Check the spelling or try a new search."), Modifier.padding(top = 60.dp)) }
                }
                listEnd()
            }
        }
    }
}

@Composable
private fun SourceRow(s: HerDeliverySourceCount, media: Boolean?, source: HerSourceFilter?, pick: (HerSourceFilter) -> Unit) {
    val name = sourceName(s.filter, s)
    SourceOption(sourceSymbol(s.filter), name, s.count(media), s.filter == source, s.gone, "her-source-$name") { pick(s.filter) }
}

@Composable
private fun SourceOption(icon: String, name: String, count: Int, on: Boolean, gone: Boolean, id: String, action: () -> Unit) {
    val p = colors
    val enabled = count > 0 || on
    ListRow(Modifier.alpha(if (enabled) 1f else 0.42f).tap(enabled = enabled, id = id, onClick = action).semantics { selected = on }) {
        Box(Modifier.size(30.dp).background(if (on) p.accent.copy(alpha = 0.16f) else p.tertiaryFill, CircleShape), contentAlignment = Alignment.Center) {
            Sym(icon, 15.dp, color = if (on) p.accent else p.secondaryLabel)
        }
        Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(1.dp)) {
            T(name, maxLines = 1, overflow = TextOverflow.Ellipsis)
            if (gone) T(L("Deleted"), style = Type.caption, color = p.secondaryLabel)
        }
        T("$count", style = Type.body.copy(fontFeatureSettings = "tnum"), color = p.secondaryLabel)
        Box(Modifier.width(20.dp).alpha(if (on) 1f else 0f)) { Sym("checkmark", 15.dp, color = p.accent) }
    }
}
