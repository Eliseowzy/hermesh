package io.hermesh.android.session

import androidx.compose.foundation.background
import androidx.compose.foundation.horizontalScroll
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.BoxWithConstraints
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.requiredWidth
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.text.selection.SelectionContainer
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateListOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.graphicsLayer
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.rememberTextMeasurer
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import hermesh.session.v1.SessionOuterClass.Checkpoint
import io.hermesh.android.LocalModel
import io.hermesh.android.diffDetail
import io.hermesh.android.links.effortName
import io.hermesh.android.ui.BadgeSize
import io.hermesh.android.ui.BarButton
import io.hermesh.android.ui.Divider
import io.hermesh.android.ui.EnvironmentBadge
import io.hermesh.android.ui.InlineLoader
import io.hermesh.android.ui.LabeledRow
import io.hermesh.android.ui.MediumSheet
import io.hermesh.android.ui.NavStack
import io.hermesh.android.ui.Page
import io.hermesh.android.ui.PageBar
import io.hermesh.android.ui.Segmented
import io.hermesh.android.ui.Sym
import io.hermesh.android.ui.T
import io.hermesh.android.ui.Type
import io.hermesh.android.ui.Unavailable
import io.hermesh.android.ui.colors
import io.hermesh.android.ui.monospaced
import io.hermesh.android.ui.section
import io.hermesh.android.ui.semibold
import io.hermesh.android.ui.tap
import io.hermesh.kit.Formats
import io.hermesh.kit.L
import io.hermesh.sessions.ChangedDirGroup
import io.hermesh.sessions.ChangedFileEntry
import io.hermesh.sessions.ChangedRepoGroup
import io.hermesh.sessions.DiffFile
import io.hermesh.sessions.DiffLine
import io.hermesh.sessions.agentTitle
import io.hermesh.sessions.createdDate
import io.hermesh.sessions.displayTitle
import io.hermesh.sessions.fileAppearance
import io.hermesh.sessions.fileBaseName
import io.hermesh.sessions.groupChangedFiles
import io.hermesh.sessions.groupChangesByRepo
import io.hermesh.sessions.modelTitle
import io.hermesh.sessions.parseUnifiedDiff

// Session Info and Changes, the sheets of a session's ⋯ and of a turn's changed files (SheetHost.swift).

/** Who started the session, where it runs, and its context (the model and reasoning effort it runs with, once known). */
@Composable
fun SessionInfoSheet(id: String) {
    val model = LocalModel.current
    MediumSheet()
    Page(L("Session Info"), leading = { BarButton("xmark", L("Close"), "close") { model.sheet = null } }) {
        val s = model.session(id) ?: return@Page
        // The whole title: the bar's capsule ends a long one in ….
        section("title") {
            SelectionContainer {
                T(s.displayTitle, Modifier.fillMaxWidth().padding(horizontal = 20.dp, vertical = 11.dp).testTag("session-info-title"), style = Type.headline)
            }
        }
        section("environment", header = L("Environment")) {
            LabeledRow(L("Started by"), model.grantLabel(s))
            LabeledRow(L("Machine / project")) {
                Row(horizontalArrangement = Arrangement.spacedBy(6.dp), verticalAlignment = Alignment.CenterVertically) {
                    EnvironmentBadge(model.machines.firstOrNull { it.machineId == s.machineId }, size = BadgeSize.SM, tiled = false)
                    T("${model.machineName(s.machineId)} / ${s.projectId}")
                }
            }
            LabeledRow(L("Coding agent"), agentTitle(s.agent))
            if (s.branch.isNotEmpty()) LabeledRow(L("Branch"), s.branch)
            LabeledRow(L("Started"), Formats.dateTime(s.createdDate.epochSecond))
        }
        if (s.model.isNotEmpty() || s.effort.isNotEmpty()) {
            // What the agent does not tell (Claude Code's effort) follows its own setting.
            val same = L("Same as %@", agentTitle(s.agent))
            val models = model.machines.firstOrNull { it.machineId == s.machineId }?.status?.agentsList?.firstOrNull { it.name == s.agent }?.modelsList.orEmpty()
            section("context", header = L("Context")) {
                LabeledRow(L("Model"), if (s.model.isEmpty()) same else modelTitle(s.model, models))
                LabeledRow(L("Reasoning Effort"), if (s.effort.isEmpty()) same else effortName(s.effort))
            }
        }
    }
}

/** Per turn or all of it, by folder; a file opens on its own page, its changes unified. */
@Composable
fun SessionChangesSheet(id: String, initialTurn: Int) {
    val model = LocalModel.current
    MediumSheet()
    var turnScope by remember { mutableStateOf(initialTurn > 0) }
    // The pages in the sheet: the browser, then a file's changes ("" is the browser).
    val pages = remember { mutableStateListOf("") }
    val machineID = model.session(id)?.machineId ?: ""
    val checkpoints = model.conversations.peek(id)?.checkpointsList.orEmpty()
    val latestTurn = checkpoints.maxOfOrNull { it.runOrdinal } ?: 0
    val effectiveTurn = if (initialTurn > 0) initialTurn else latestTurn
    NavStack(pages.toList(), { pages.removeAt(pages.lastIndex) }) { page ->
        if (page.isEmpty()) {
            Column(Modifier.fillMaxSize().background(colors.groupedBackground)) {
                PageBar(L("Changes"), leading = { BarButton("xmark", L("Close"), "close") { model.sheet = null } })
                SessionChangesBrowser(id, machineID, checkpoints, initialTurn, turnScope, { turnScope = it }) { pages.add(it) }
            }
        } else {
            SingleFileDiffPage(id, machineID, if (turnScope) effectiveTurn else 0, page)
        }
    }
}

@Composable
fun SessionChangesBrowser(
    sessionID: String,
    machineID: String,
    checkpoints: List<Checkpoint>,
    initialTurn: Int,
    turnScope: Boolean,
    setTurnScope: (Boolean) -> Unit,
    onPickFile: (String) -> Unit,
) {
    val model = LocalModel.current
    val p = colors
    var allFiles by remember { mutableStateOf<List<ChangedFileEntry>?>(null) }
    var allFailed by remember { mutableStateOf(false) }
    var turnFiles by remember { mutableStateOf<List<ChangedFileEntry>?>(null) }
    var turnFailed by remember { mutableStateOf(false) }
    var query by remember { mutableStateOf("") }
    val closedDirs = remember { mutableStateListOf<String>() }

    val latestTurn = checkpoints.maxOfOrNull { it.runOrdinal } ?: 0
    val effectiveTurn = if (initialTurn > 0) initialTurn else latestTurn
    val turnCheckpoint = checkpoints.firstOrNull { it.runOrdinal == effectiveTurn }
    val files = if (turnScope && effectiveTurn > 0) turnFiles ?: turnCheckpoint?.filesList?.map(::ChangedFileEntry) else allFiles
    val failed = if (turnScope && effectiveTurn > 0) turnFailed && turnCheckpoint == null else allFailed
    val turnCount = turnFiles?.size ?: turnCheckpoint?.filesCount ?: 0
    val allCount = allFiles?.size ?: 0
    val groups = files?.let { groupChangedFiles(it, query) }.orEmpty()
    // A project group session's: under each repository (docs/project-groups.md §3.5).
    val repos = files?.let { groupChangesByRepo(it, query) }
    val totalAdd = files?.sumOf { it.additions } ?: 0
    val totalDel = files?.sumOf { it.deletions } ?: 0

    LaunchedEffect(sessionID, checkpoints.size) {
        val api = model.api ?: return@LaunchedEffect
        try {
            allFiles = api.diffDetail(sessionID, machineID, statOnly = true).filesList.map(::ChangedFileEntry)
            allFailed = false
        } catch (e: kotlinx.coroutines.CancellationException) {
            throw e
        } catch (_: Exception) {
            allFailed = true
        }
        if (effectiveTurn <= 0) return@LaunchedEffect
        try {
            turnFiles = api.diffDetail(sessionID, machineID, turn = effectiveTurn, statOnly = true).filesList.map(::ChangedFileEntry)
            turnFailed = false
        } catch (e: kotlinx.coroutines.CancellationException) {
            throw e
        } catch (_: Exception) {
            turnFailed = true
        }
    }

    Column(Modifier.fillMaxSize().testTag("session-changes-browser")) {
        Row(Modifier.fillMaxWidth().padding(horizontal = 16.dp, vertical = 9.dp), verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(10.dp)) {
            if (effectiveTurn > 0) {
                Segmented(listOf(true to L("This turn (%lld)", turnCount), false to L("All (%lld)", allCount)), turnScope, Modifier.weight(1f), id = "changes-scope") { setTurnScope(it) }
            } else {
                T(L("All (%lld)", allCount), Modifier.weight(1f), style = Type.subheadline.semibold)
            }
            if (!files.isNullOrEmpty()) Counts(totalAdd, totalDel)
        }
        if (!files.isNullOrEmpty()) {
            Row(
                Modifier.fillMaxWidth().padding(horizontal = 16.dp).padding(bottom = 8.dp).height(34.dp)
                    .background(p.fill, io.hermesh.android.ui.Rounded(9.dp)).padding(horizontal = 10.dp),
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(7.dp),
            ) {
                Sym("magnifyingglass", 13.dp, color = p.secondaryLabel)
                io.hermesh.android.ui.Styled(Type.subheadline, p.label) {
                    io.hermesh.android.ui.Field(query, { query = it }, L("Filter changed files…"), Modifier.weight(1f), id = "changes-filter", corrections = false)
                }
                if (query.isNotEmpty()) {
                    Box(Modifier.tap(id = "changes-filter-clear", label = L("Clear")) { query = "" }) { Sym("xmark.circle.fill", 15.dp, color = p.tertiaryLabel) }
                }
            }
        }
        Divider()
        when {
            files != null && files.isEmpty() ->
                Box(Modifier.fillMaxSize(), contentAlignment = Alignment.Center) { Unavailable("checkmark.circle", L("No changes")) }
            files != null && groups.isEmpty() ->
                Box(Modifier.fillMaxSize(), contentAlignment = Alignment.Center) { T(L("No matching files"), style = Type.subheadline, color = p.secondaryLabel) }
            files != null ->
                LazyColumn(Modifier.fillMaxSize(), contentPadding = PaddingValues(horizontal = 10.dp, vertical = 8.dp)) {
                    fun dirs(list: List<ChangedDirGroup>) {
                        for (g in list) {
                            val closed = g.dir in closedDirs && query.isBlank()
                            item(key = "dir:${g.dir}") {
                                DirHeader(g, closed) { if (g.dir in closedDirs) closedDirs.remove(g.dir) else closedDirs.add(g.dir) }
                            }
                            if (!closed) items(g.files, key = { "file:${it.path}" }) { f -> ChangedRow(f) { onPickFile(f.path) } }
                        }
                    }
                    if (repos != null) {
                        for (r in repos) {
                            item(key = "repo:${r.projectId}") { RepoHead(r) }
                            dirs(r.dirs)
                        }
                    } else {
                        dirs(groups)
                    }
                }
            failed ->
                Box(Modifier.fillMaxSize(), contentAlignment = Alignment.Center) { T(L("The changes can’t be fetched right now."), style = Type.subheadline, color = p.secondaryLabel) }
            else ->
                Box(Modifier.fillMaxSize(), contentAlignment = Alignment.Center) { InlineLoader(L("Reading the changes…")) }
        }
    }
}

@Composable
private fun Counts(additions: Int, deletions: Int) {
    Row(horizontalArrangement = Arrangement.spacedBy(4.dp)) {
        T("+$additions", style = Type.caption.monospaced, color = colors.green)
        if (deletions > 0) T("−$deletions", style = Type.caption.monospaced, color = colors.red)
    }
}

@Composable
private fun RepoHead(r: ChangedRepoGroup) {
    Row(
        Modifier.fillMaxWidth().semantics(mergeDescendants = true) {}.testTag("changes-repo-${r.projectId}").padding(start = 8.dp, end = 8.dp, top = 10.dp, bottom = 2.dp),
        verticalAlignment = Alignment.CenterVertically,
        horizontalArrangement = Arrangement.spacedBy(7.dp),
    ) {
        Sym("square.stack.3d.up", 13.dp, color = colors.secondaryLabel)
        T(r.projectId, Modifier.weight(1f), style = Type.subheadline.semibold, maxLines = 1)
        Counts(r.additions, r.deletions)
    }
}

@Composable
private fun DirHeader(g: ChangedDirGroup, closed: Boolean, toggle: () -> Unit) {
    val p = colors
    Row(
        Modifier.fillMaxWidth().height(28.dp).tap(id = "changes-dir-${g.dir}", pressedAlpha = 0.5f, onClick = toggle).padding(horizontal = 8.dp),
        verticalAlignment = Alignment.CenterVertically,
        horizontalArrangement = Arrangement.spacedBy(6.dp),
    ) {
        Sym("chevron.down", 10.dp, Modifier.graphicsLayer { rotationZ = if (closed) -90f else 0f }, color = p.tertiaryLabel)
        SessionFileIcon(if (g.dir == ".") "src" else g.dir, isDir = true, isOpen = !closed, size = 15.dp)
        T(
            if (g.dir == ".") L("Root") else g.dir,
            Modifier.weight(1f),
            style = Type.caption.monospaced.semibold,
            color = p.secondaryLabel,
            maxLines = 1,
            overflow = TextOverflow.StartEllipsis,
        )
        T("${g.files.size}", style = Type.caption2.monospaced, color = p.tertiaryLabel)
    }
}

@Composable
private fun ChangedRow(f: ChangedFileEntry, pick: () -> Unit) {
    val name = fileBaseName(f.path)
    val app = fileAppearance(name, false)
    Row(
        Modifier.fillMaxWidth().heightIn(min = 34.dp)
            .tap(id = "changes-row-${f.path}", pressedAlpha = 0.5f, onClick = pick)
            .semantics(mergeDescendants = true) { contentDescription = "$name, +${f.additions}, −${f.deletions}" }
            .graphicsLayer { alpha = if (app.dimmed) 0.72f else 1f }
            .padding(start = 22.dp, end = 8.dp),
        verticalAlignment = Alignment.CenterVertically,
        horizontalArrangement = Arrangement.spacedBy(7.dp),
    ) {
        SessionFileIcon(name, isDir = false, size = 16.dp)
        T(sessionFileNameText(name, false), Modifier.weight(1f).padding(end = 1.dp), style = Type.subheadline.monospaced, maxLines = 1, overflow = TextOverflow.MiddleEllipsis)
        Counts(f.additions, f.deletions)
    }
}

/** One file's changes at a turn (0: all of the session's), fetched and unified. */
@Composable
fun SingleFileDiffPage(sessionID: String, machineID: String, turn: Int, path: String) {
    val model = LocalModel.current
    var file by remember { mutableStateOf<DiffFile?>(null) }
    var failed by remember { mutableStateOf(false) }
    LaunchedEffect(sessionID, turn, path) {
        val api = model.api ?: return@LaunchedEffect
        try {
            val res = api.diffDetail(sessionID, machineID, turn = turn.coerceAtLeast(0), path = path)
            val parsed = parseUnifiedDiff(res.diff)
            file = parsed.firstOrNull { it.path == path } ?: parsed.firstOrNull() ?: DiffFile(path)
        } catch (e: kotlinx.coroutines.CancellationException) {
            throw e
        } catch (_: Exception) {
            failed = true
        }
    }
    val f = file
    Column(Modifier.fillMaxSize().background(colors.groupedBackground)) {
        PageBar(fileBaseName(path))
        when {
            f != null -> DiffView(f)
            failed -> Box(Modifier.fillMaxSize(), contentAlignment = Alignment.Center) {
                T(L("The changes can’t be fetched right now."), style = Type.subheadline, color = colors.secondaryLabel)
            }
            else -> Box(Modifier.fillMaxSize(), contentAlignment = Alignment.Center) { InlineLoader(L("Reading the changes…")) }
        }
    }
}

/** One file's changes, unified: the phone is too narrow for side by side. */
@Composable
fun DiffView(file: DiffFile) {
    val p = colors
    val style = Type.caption.monospaced.copy(fontSize = 12.5.sp, lineHeight = 16.sp)
    // The rows scroll sideways together, as wide as the longest.
    val rows = remember(file) {
        buildList<Pair<String, DiffLine?>> {
            for (h in file.hunks) {
                add(h.header to null)
                for (l in h.lines) add("" to l)
            }
        }
    }
    val measurer = rememberTextMeasurer()
    val longest = remember(file) {
        rows.maxByOrNull { (header, l) -> if (l == null) header.length else l.text.length + 1 }?.let { (header, l) -> if (l == null) header else "+" + expandTabs(l.text) } ?: ""
    }
    val density = LocalDensity.current
    val textWidth = with(density) { measurer.measure(longest, style).size.width.toDp() }
    SelectionContainer {
        BoxWithConstraints(Modifier.fillMaxSize().horizontalScroll(rememberScrollState())) {
            val width = maxOf(this@BoxWithConstraints.minWidth, textWidth + 34.dp + 8.dp + 16.dp + 24.dp)
            LazyColumn(Modifier.requiredWidth(width).fillMaxSize()) {
                if (file.binary) item { T(L("A binary file"), Modifier.padding(16.dp), color = p.secondaryLabel) }
                items(rows.size) { i ->
                    val (header, l) = rows[i]
                    if (l == null) {
                        T(header, Modifier.padding(horizontal = 12.dp, vertical = 4.dp), style = style, color = p.secondaryLabel, maxLines = 1)
                    } else {
                        Row(
                            Modifier.fillMaxWidth().background(
                                when (l.kind) {
                                    DiffLine.Kind.Added -> p.green.copy(alpha = 0.1f)
                                    DiffLine.Kind.Removed -> p.red.copy(alpha = 0.08f)
                                    else -> Color.Transparent
                                },
                            ).padding(horizontal = 8.dp, vertical = 1.dp),
                            horizontalArrangement = Arrangement.spacedBy(8.dp),
                        ) {
                            T((l.new ?: l.old)?.toString() ?: "", Modifier.width(34.dp), style = style, color = p.tertiaryLabel, align = androidx.compose.ui.text.style.TextAlign.End, maxLines = 1)
                            T(
                                when (l.kind) {
                                    DiffLine.Kind.Added -> "+"
                                    DiffLine.Kind.Removed -> "-"
                                    DiffLine.Kind.Context -> " "
                                    DiffLine.Kind.Note -> ""
                                } + expandTabs(l.text),
                                style = style,
                                color = when (l.kind) {
                                    DiffLine.Kind.Added -> p.green
                                    DiffLine.Kind.Removed -> p.red
                                    DiffLine.Kind.Note -> p.secondaryLabel
                                    DiffLine.Kind.Context -> p.label
                                },
                                maxLines = 1,
                            )
                        }
                    }
                }
            }
        }
    }
}
