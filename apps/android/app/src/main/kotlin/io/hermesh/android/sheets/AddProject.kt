package io.hermesh.android.sheets

import androidx.compose.foundation.background
import androidx.compose.foundation.horizontalScroll
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.navigationBarsPadding
import androidx.compose.foundation.layout.offset
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.alpha
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import hermesh.identity.v1.Identity
import hermesh.local.v1.Local
import hermesh.machine.v1.Machine
import io.hermesh.android.AddedProject
import io.hermesh.android.AppPrefs
import io.hermesh.android.GroupAbility
import io.hermesh.android.LocalModel
import io.hermesh.android.SessionChoices
import io.hermesh.android.SheetKind
import io.hermesh.android.can
import io.hermesh.android.folders
import io.hermesh.android.repos
import io.hermesh.android.ui.ActivityIndicator
import io.hermesh.android.ui.Alert
import io.hermesh.android.ui.AlertButton
import io.hermesh.android.ui.BarButton
import io.hermesh.android.ui.CardButton
import io.hermesh.android.ui.DoneButton
import io.hermesh.android.ui.Field
import io.hermesh.android.ui.ListRow
import io.hermesh.android.ui.MenuItem
import io.hermesh.android.ui.NavStack
import io.hermesh.android.ui.Page
import io.hermesh.android.ui.PickerRow
import io.hermesh.android.ui.PullDownMenu
import io.hermesh.android.ui.Sym
import io.hermesh.android.ui.T
import io.hermesh.android.ui.Type
import io.hermesh.android.ui.colors
import io.hermesh.android.ui.listEnd
import io.hermesh.android.ui.monospaced
import io.hermesh.android.ui.section
import io.hermesh.android.ui.semibold
import io.hermesh.android.ui.tap
import io.hermesh.kit.APIError
import io.hermesh.kit.L
import io.hermesh.sessions.agoText
import io.hermesh.sessions.folderCrumbs
import io.hermesh.sessions.grantsReaching
import io.hermesh.sessions.isUnchoosableFolderRoot
import io.hermesh.sessions.joinFolderPath
import io.hermesh.sessions.listText
import io.hermesh.sessions.normalizeBrowserPath
import io.hermesh.sessions.parentFolder
import io.hermesh.sessions.projectWorktree
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.launch
import java.time.Instant

// A port of AddProjectSheet (AddSheets.swift) and FolderBrowser.swift: a project on a machine, a folder there chosen
// by browsing its folders (the phone can't see that machine's files otherwise).

/** The bottom of the sheet's stack: the form. */
private const val FORM = ""

/**
 * A project on a machine: a folder there. forSession: opened from a new session (docs/thread-composer.md §4.2), which
 * takes the project, one already there included, once it is added.
 */
@Composable
fun AddProjectSheet(machineID: String, forSession: Boolean) {
    val model = LocalModel.current
    val scope = rememberCoroutineScope()
    // The folder chosen, as the person writes it ("~/code/app").
    var path by remember { mutableStateOf("") }
    // What its machine said of it: null while asked, or from a machine from before ListFolders.
    var folder by remember { mutableStateOf<Machine.ListFoldersResponse?>(null) }
    var inPlace by remember { mutableStateOf(false) }
    // Where new sessions' branches start; empty: the branch checked out then.
    var baseRef by remember { mutableStateOf("") }
    var busy by remember { mutableStateOf(false) }
    var repos by remember { mutableStateOf<List<Machine.Repo>?>(null) }
    var reposError by remember { mutableStateOf<String?>(null) }
    // The folders browsed over this form, one screen each.
    var browsing by remember { mutableStateOf(listOf<String>()) }
    var homeFullPath by remember { mutableStateOf("") }
    // A chosen folder that is no repository: how many repositories are in it (a project group's root, §3.2).
    var reposInside by remember { mutableStateOf(0) }

    val machine = model.machines.firstOrNull { it.machineId == machineID }
    val online = machine?.online ?: false
    val onMac = machine?.status?.platform?.startsWith("darwin") ?: false
    val existing = folder?.fullPath?.takeIf { it.isNotEmpty() }?.let { full -> model.projects.firstOrNull { it.machineId == machineID && it.path == full } }
    val base = projectID(folderName(path))
    // What agents call the project: the folder's name, made to fit a project's, numbered when another project of this machine has it.
    val name = existing?.projectId ?: run {
        val names = model.projects.filter { it.machineId == machineID }.map { it.projectId }.toSet()
        var n = base
        var i = 2
        while (n in names) n = "$base-${i++}"
        n
    }
    // Whether the folder is a git repository; null when its machine couldn't say.
    val isRepo: Boolean? = folder?.repo ?: if (repos?.any { it.path == path } == true) true else null
    val canAdd = path.isNotEmpty() && (existing == null || forSession) && online

    LaunchedEffect(Unit) {
        try {
            repos = model.api?.repos(machineID)
        } catch (e: CancellationException) {
            throw e
        } catch (e: Throwable) {
            reposError = e.message
        }
    }

    fun describe(listing: Machine.ListFoldersResponse) {
        folder = listing
        inPlace = !listing.repo
        if (listing.repo || machine?.can(GroupAbility.Root) != true) return
        val at = listing.path
        scope.launch {
            val r = runCatching { model.api?.repos(machineID, listing.fullPath.ifEmpty { at }) }.getOrNull()
            if (r != null && path == at) reposInside = r.size
        }
    }

    // Takes a folder, with what its machine said of it, or asks.
    fun choose(p: String, listing: Machine.ListFoldersResponse? = null) {
        val clean = listing?.path ?: normalizeBrowserPath(p)
        path = clean
        folder = null
        inPlace = false
        baseRef = ""
        reposInside = 0
        browsing = emptyList()
        if (listing != null) return describe(listing)
        scope.launch {
            val l = runCatching { model.api?.folders(machineID, clean) }.getOrNull()
            if (l != null && path == l.path) describe(l)
        }
    }

    fun add() {
        busy = true
        scope.launch {
            try {
                if (existing != null && forSession) {
                    model.addedProject = AddedProject(machineID, existing.projectId, projectWorktree(existing, SessionChoices.worktree(machineID, existing.projectId)))
                } else {
                    val r = Local.AddProjectRequest.newBuilder()
                        .setMachineId(machineID)
                        .setProjectId(name)
                        .setPath(folder?.fullPath?.takeIf { it.isNotEmpty() } ?: path)
                        .setWorkspace(if (inPlace) Identity.Workspace.WORKSPACE_IN_PLACE else Identity.Workspace.WORKSPACE_WORKTREE)
                        .setDefaultBaseRef(if (inPlace) "" else baseRef)
                        .build()
                    model.addProject(r)
                    model.show(L("Added project “%@”", name))
                    if (forSession) model.addedProject = AddedProject(machineID, name, !inPlace)
                }
                model.sheet = null
            } catch (e: CancellationException) {
                throw e
            } catch (e: Throwable) {
                model.report(e)
            } finally {
                busy = false
            }
        }
    }

    NavStack(listOf(FORM) + browsing, { browsing = browsing.dropLast(1) }) { entry ->
        if (entry != FORM) {
            FolderBrowser(machineID, entry, browsing, { browsing = it }, homeFullPath, { homeFullPath = it }) { p, l -> choose(p, l) }
            return@NavStack
        }
        Page(
            L("Add a Project"),
            subtitle = model.machineName(machineID),
            leading = { BarButton("xmark", L("Close"), "close") { model.sheet = null } },
            trailing = {
                if (busy) ActivityIndicator() else DoneButton("add-project-confirm", enabled = canAdd) { add() }
            },
        ) {
            when {
                !online -> section(
                    "offline",
                    footer = L("%@ is offline. Once it’s back, you can browse its folders and add a project.", model.machineName(machineID)),
                ) {
                    ListRow { FolderRowLabel(L("Choose a Folder"), dim = true) }
                }
                path.isEmpty() -> {
                    // Before a folder is chosen: the machine's newest repositories, one tap each, and its folders to browse.
                    val added = model.projects.filter { it.machineId == machineID }.map { it.path }.toSet()
                    val recent = repos?.filter { it.path !in added }
                    section(
                        "recent",
                        header = if (recent?.isNotEmpty() == true) L("Recent Repositories") else null,
                        footerContent = {
                            Column(verticalArrangement = Arrangement.spacedBy(6.dp)) {
                                reposError?.let { T(L("Couldn’t list its repositories: %@", it)) }
                                T(L("A project is a directory agents can work in. Then choose in each grant which projects it can use."))
                                if (onMac && repos != null) T(L("Repositories in folders macOS protects, such as Documents, aren’t listed: browse to them."))
                            }
                        },
                    ) {
                        if (recent != null) {
                            for (r in recent.take(5)) {
                                val detail = (listOf(r.path, r.branch) + if (r.hasLastCommit()) listOf(agoText(Instant.ofEpochSecond(r.lastCommit.seconds), model.now)) else emptyList())
                                    .filter { it.isNotEmpty() }.joinToString(" · ")
                                ListRow(id = "repo-${r.path}", onClick = { choose(r.path) }) { FolderLabel(folderName(r.path), detail, repo = true) }
                            }
                        } else if (reposError == null) {
                            ListRow {
                                Row(horizontalArrangement = Arrangement.spacedBy(10.dp), verticalAlignment = Alignment.CenterVertically) {
                                    ActivityIndicator()
                                    T(L("Looking for repositories…"), color = colors.secondaryLabel)
                                }
                            }
                        }
                        ListRow(id = "browse-folders", onClick = { browsing = listOf("~") }) {
                            FolderRowLabel(L("Browse Other Folders…"))
                            Spacer(Modifier.weight(1f))
                            Chevron()
                        }
                        if (machine?.can(GroupAbility.Groups) == true) {
                            ListRow(id = "add-group", onClick = { model.sheet = SheetKind.AddGroup(machineID, forSession = forSession) }) {
                                FolderRowLabel(L("New Project Group…"), symbol = "square.stack.3d.up")
                            }
                        }
                    }
                }
                else -> {
                    section(
                        "chosen",
                        header = L("Folder"),
                        footerContent = {
                            if (existing != null) {
                                T(if (forSession) L("Already the project “%@”: the new session uses it.", existing.projectId) else L("“%@” is already a project here.", existing.projectId))
                            } else {
                                Column(verticalArrangement = Arrangement.spacedBy(6.dp)) {
                                    if (name != base) {
                                        T(L("Agents call it “%@”: another project here is called “%@”.", name, base))
                                    } else if (name != folderName(path)) {
                                        T(L("Agents call it “%@”.", name))
                                    }
                                    if (isRepo == false) T(L("Not a git repository: agents change the files in this folder directly."))
                                    // Which grants could use the project once it's added, without anyone signing anything (§3.2): said, not stopped.
                                    val reaching = grantsReaching(model.clients, machineID, name)
                                    val all = reaching.filter { it.all }.map { it.client.label }
                                    val named = reaching.filter { !it.all }.map { it.client.label }
                                    if (all.isNotEmpty()) T(L("%@ may use every project on this machine, so this one too once it’s added.", listText(all)))
                                    if (named.isNotEmpty()) T(L("%@ may use a project called “%@”, so this folder too once it’s added.", listText(named), name))
                                }
                            }
                        },
                    ) {
                        ListRow(id = "chosen-folder", onClick = { browsing = listOf(parentFolder(path)) }) {
                            Box(Modifier.weight(1f)) { FolderLabel(folderName(path), path, repo = isRepo == true, large = true) }
                            Chevron()
                        }
                    }
                    if (isRepo == false && existing == null && reposInside >= 2) {
                        // A folder holding several repositories, offered as a project group of them.
                        section("make-group", footer = L("It holds %lld Git repositories: as a project group, a session works in them together.", reposInside.toLong())) {
                            ListRow(id = "add-project-make-group", onClick = {
                                model.sheet = SheetKind.AddGroup(machineID, folder?.fullPath?.takeIf { it.isNotEmpty() } ?: path, forSession)
                            }) {
                                FolderRowLabel(L("Make It a Project Group…"), symbol = "square.stack.3d.up")
                            }
                        }
                    }
                    if (isRepo != false && existing == null) {
                        section("workspace", header = L("How Agents Work")) {
                            WorkspaceChoice(!inPlace, L("Separate worktree"), L("Each session gets its own branch; the files you’re changing are left alone"), "workspace-worktree") { inPlace = false }
                            WorkspaceChoice(inPlace, L("In place"), L("Agents change this folder directly, as if you worked in it yourself"), "workspace-in-place") { inPlace = true }
                            val f = folder
                            if (!inPlace && f != null && f.repo) {
                                PickerRow(
                                    L("New Branches From"),
                                    listOf("" to L("Current branch (%@)", f.branch)) + f.branchesList.map { it to it },
                                    baseRef, id = "base-branch",
                                ) { baseRef = it }
                            }
                        }
                    }
                }
            }
            listEnd()
        }
    }
}

@Composable
private fun WorkspaceChoice(on: Boolean, title: String, detail: String, id: String, choose: () -> Unit) {
    ListRow(id = id, onClick = choose) {
        Column(Modifier.weight(1f).padding(vertical = 10.dp), verticalArrangement = Arrangement.spacedBy(2.dp)) {
            T(title)
            T(detail, style = Type.footnote, color = colors.secondaryLabel)
        }
        if (on) Sym("checkmark", 17.dp, color = colors.accent)
    }
}

@Composable
private fun Chevron() = Sym("chevron.right", 13.dp, color = colors.tertiaryLabel)

/** A row's folder icon and title, in the accent's colour (a Label with "folder"). */
@Composable
private fun FolderRowLabel(title: String, dim: Boolean = false, symbol: String = "folder") {
    Row(horizontalArrangement = Arrangement.spacedBy(14.dp), verticalAlignment = Alignment.CenterVertically) {
        Sym(symbol, 20.dp, color = if (dim) colors.secondaryLabel else colors.accent)
        T(title, color = if (dim) colors.secondaryLabel else colors.accent)
    }
}

/** A project's id from a folder's name: lowercase letters, digits and ._-, at most 60. */
private fun projectID(folder: String): String {
    val s = folder.lowercase().map { c -> if ((c in 'a'..'z') || (c in '0'..'9') || c in "._-") c else '-' }.joinToString("")
    val t = s.dropWhile { it in "-._" }
    return if (t.isEmpty()) "project" else t.take(60)
}

private const val SHOW_HIDDEN = "showHiddenFolders"

/**
 * One of a machine's folders, for Add a Project: its folders, each opening a screen of its own, and Choose at the
 * bottom. Breadcrumbs step up above the home folder to "/" (or the drive root) so other mounts can be browsed, and
 * Type a Path… sits beside the trail as well as in the menu.
 */
@Composable
private fun FolderBrowser(
    machineID: String,
    path: String,
    browsing: List<String>,
    setBrowsing: (List<String>) -> Unit,
    homeFullPath: String,
    setHome: (String) -> Unit,
    choose: (String, Machine.ListFoldersResponse?) -> Unit,
) {
    val model = LocalModel.current
    val scope = rememberCoroutineScope()
    var listing by remember { mutableStateOf<Machine.ListFoldersResponse?>(null) }
    var failure by remember { mutableStateOf<String?>(null) }
    var tooOld by remember { mutableStateOf(false) }
    var demoHidden by remember { mutableStateOf(false) }
    val hidden = if (model.isDemo) demoHidden else AppPrefs.bool(SHOW_HIDDEN)
    var typing by remember { mutableStateOf(false) }
    var typed by remember { mutableStateOf("") }
    var asking by remember { mutableStateOf<Machine.Folder?>(null) }
    // A new folder here (docs/thread-composer.md §4.3): its name, while asked.
    var making by remember { mutableStateOf(false) }
    var newName by remember { mutableStateOf("") }

    val shown = listing?.path ?: path
    val unchoosable = isUnchoosableFolderRoot(shown)
    val crumbs = folderCrumbs(shown, listing?.fullPath ?: "", homeFullPath)
    val machine = model.machineName(machineID)
    val onWindows = model.machines.firstOrNull { it.machineId == machineID }?.status?.platform?.startsWith("windows") ?: false

    LaunchedEffect(path, hidden) {
        listing = null
        failure = null
        try {
            val res = model.api?.folders(machineID, path, hidden)
            listing = res
            if (res != null && res.path == "~" && res.fullPath.isNotEmpty()) setHome(res.fullPath)
        } catch (e: CancellationException) {
            throw e
        } catch (e: APIError) {
            when (e.code) {
                "unimplemented" -> {
                    tooOld = true
                    failure = L("Hermesh on %@ is too old to browse its folders. Update it there, or type a path.", machine)
                }
                "permission_denied" -> failure = L("macOS didn’t let Hermesh read this folder. On that Mac, allow it in System Settings › Privacy & Security › Files & Folders.")
                else -> failure = e.message
            }
        } catch (e: Throwable) {
            failure = e.message
        }
    }

    fun open(f: Machine.Folder) {
        if (f.protected) asking = f else setBrowsing(browsing + f.path)
    }

    // A folder above this one: back to it when it was browsed, else to it alone.
    fun jump(p: String) {
        val i = browsing.indexOf(p)
        setBrowsing(if (i >= 0) browsing.subList(0, i + 1) else listOf(p))
    }

    fun go(p: String) {
        val trimmed = p.trim()
        if (trimmed.isEmpty()) return
        val next = normalizeBrowserPath(trimmed)
        if (tooOld) choose(next, null) else setBrowsing(browsing + next)
    }

    // Makes the folder and goes into it, to choose it.
    fun make(git: Boolean) {
        val name = newName.trim()
        val parent = shown
        if (name.isEmpty()) return
        scope.launch {
            try {
                model.createFolder(machineID, parent, name, git)
                setBrowsing(browsing + joinFolderPath(parent, name))
            } catch (e: CancellationException) {
                throw e
            } catch (e: Throwable) {
                model.report(e)
            }
        }
    }

    Box(Modifier.fillMaxSize()) {
        Page(
            folderName(shown),
            subtitle = machine,
            trailing = {
                PullDownMenu({
                    listOf(
                        MenuItem.Action(L("Show Hidden Folders"), checked = hidden) { if (model.isDemo) demoHidden = !demoHidden else AppPrefs.setBool(SHOW_HIDDEN, !hidden) },
                        MenuItem.Action(L("Type a Path…"), "character.cursor.ibeam") { typed = ""; typing = true },
                        MenuItem.Action(L("New Folder…"), "folder.badge.plus", enabled = listing != null, id = "new-folder") { newName = ""; making = true },
                    )
                }) { open -> BarButton("ellipsis", L("More"), "folder-menu", onClick = open) }
            },
            contentPadding = androidx.compose.foundation.layout.PaddingValues(bottom = 80.dp),
        ) {
            item("trail") { Trail(crumbs, shown, { jump(it) }) { typed = ""; typing = true } }
            item("folders") {
                io.hermesh.android.ui.Section(
                    footerContent = listing?.let { l ->
                        {
                            Column(verticalArrangement = Arrangement.spacedBy(4.dp)) {
                                if (l.repo) T(L("A git repository, on %@.", l.branch))
                                if (l.files > 0) T(L("%d files aren’t shown.", l.files))
                            }
                        }
                    },
                    modifier = Modifier.padding(top = 0.dp),
                ) {
                    val l = listing
                    when {
                        l != null -> {
                            for (f in l.foldersList) {
                                ListRow(Modifier.alpha(if (f.name.startsWith(".")) 0.6f else 1f), id = "folder-${f.name}", onClick = { open(f) }) {
                                    Box(Modifier.weight(1f)) {
                                        FolderLabel(
                                            f.name,
                                            when {
                                                f.repo -> "git · ${f.branch}"
                                                f.protected -> L("macOS asks on that Mac before it opens")
                                                else -> ""
                                            },
                                            repo = f.repo, protected = f.protected,
                                        )
                                    }
                                    Chevron()
                                }
                            }
                            if (l.foldersList.isEmpty()) ListRow { T(L("No folders"), color = colors.secondaryLabel) }
                        }
                        failure != null -> {
                            ListRow { T(failure!!, color = colors.secondaryLabel) }
                            ListRow(onClick = { typing = true }) { T(L("Type a Path…"), color = colors.accent) }
                        }
                        else -> ListRow {
                            Row(horizontalArrangement = Arrangement.spacedBy(10.dp), verticalAlignment = Alignment.CenterVertically) {
                                ActivityIndicator()
                                T(L("Reading %@…", machine), color = colors.secondaryLabel)
                            }
                        }
                    }
                }
            }
        }
        CardButton(
            if (unchoosable) L("Open a Folder to Choose It") else L("Choose “%@”", folderName(shown)),
            Modifier.align(Alignment.BottomCenter).padding(horizontal = 20.dp).padding(bottom = 8.dp).navigationBarsPadding(),
            enabled = listing != null && !unchoosable, id = "choose-folder",
        ) { listing?.let { choose(it.path, it) } }
    }

    if (typing) {
        Alert(
            L("Type a Path"), L("A folder on %@.", machine), { typing = false },
            field = { Field(typed, { typed = it }, if (onWindows) "C:\\code\\my-app" else "/path/to/my-app", corrections = false, done = { typing = false; go(typed) }) },
            buttons = listOf(AlertButton(L("Cancel"), AlertButton.Role.CANCEL), AlertButton(L("Go")) { go(typed) }),
        )
    }
    if (making) {
        Alert(
            L("New Folder"), L("In %@ on %@. A git repository can give each session its own worktree.", folderName(shown), machine), { making = false },
            field = { Field(newName, { newName = it }, L("Folder name"), id = "new-folder-name", corrections = false) },
            buttons = listOf(
                AlertButton(L("Create Git Repository")) { make(true) },
                AlertButton(L("Create Empty Folder")) { make(false) },
                AlertButton(L("Cancel"), AlertButton.Role.CANCEL),
            ),
        )
    }
    asking?.let { f ->
        Alert(
            L("Open “%@”?", f.name), L("macOS asks on %@ whether Hermesh may read this folder. Someone at that Mac has to click Allow.", machine), { asking = null },
            buttons = listOf(AlertButton(L("Cancel"), AlertButton.Role.CANCEL), AlertButton(L("Open")) { setBrowsing(browsing + f.path) }),
        )
    }
}

/** Where this folder is, each folder above it (including "/" above Home) one tap away, with Type a Path… beside it. */
@Composable
private fun Trail(crumbs: List<io.hermesh.sessions.FolderCrumb>, shown: String, jump: (String) -> Unit, type: () -> Unit) {
    val scroll = rememberScrollState()
    LaunchedEffect(crumbs) { scroll.scrollTo(scroll.maxValue) }
    Row(Modifier.fillMaxWidth().padding(start = 36.dp, end = 36.dp, top = 18.dp, bottom = 7.dp), horizontalArrangement = Arrangement.spacedBy(12.dp), verticalAlignment = Alignment.CenterVertically) {
        Row(Modifier.weight(1f).horizontalScroll(scroll), horizontalArrangement = Arrangement.spacedBy(4.dp), verticalAlignment = Alignment.CenterVertically) {
            crumbs.forEachIndexed { i, c ->
                if (i > 0) Sym("chevron.compact.right", 12.dp, color = colors.tertiaryLabel)
                val label = if (c.label == "~") L("Home") else c.label
                if (c.path == shown) {
                    T(label, style = Type.subheadline.semibold, maxLines = 1)
                } else {
                    T(label, Modifier.tap(id = if (c.label == "~") "crumb-home" else "crumb-${c.path}") { jump(c.path) }, style = Type.subheadline, color = colors.accent, maxLines = 1)
                }
            }
        }
        T(L("Type a Path…"), Modifier.tap(id = "type-path", onClick = type), style = Type.subheadline, color = colors.accent, maxLines = 1)
    }
}

/** A folder in a list: its icon (marked when it is a git repository or macOS protects it), name and a line under it. */
@Composable
fun FolderLabel(name: String, detail: String, repo: Boolean = false, protected: Boolean = false, large: Boolean = false) {
    Row(Modifier.padding(vertical = 8.dp), horizontalArrangement = Arrangement.spacedBy(14.dp), verticalAlignment = Alignment.CenterVertically) {
        Box(Modifier.width(34.dp), contentAlignment = Alignment.Center) {
            Sym("folder.fill", if (large) 30.dp else 24.dp, color = colors.accent)
            if (repo || protected) {
                Box(
                    Modifier.align(Alignment.BottomEnd).offset(x = 5.dp, y = 4.dp).background(colors.secondaryGroupedBackground, CircleShape).padding(3.dp),
                ) { Sym(if (repo) "arrow.triangle.branch" else "lock.fill", 8.dp, color = colors.secondaryLabel) }
            }
        }
        Column(verticalArrangement = Arrangement.spacedBy(2.dp)) {
            T(name, style = if (large) Type.body.semibold else Type.body, maxLines = 1)
            if (detail.isNotEmpty()) {
                T(detail, style = if (large) Type.caption.monospaced else Type.footnote, color = colors.secondaryLabel, maxLines = 1, overflow = TextOverflow.MiddleEllipsis)
            }
        }
    }
}

/** A folder path's last part, as the person writes paths: "app" of "~/code/app". */
fun folderName(path: String): String {
    if (path == "~") return L("Home")
    // A machine's own separators: "/", or "\" on Windows.
    return path.split('/', '\\').lastOrNull { it.isNotEmpty() } ?: path
}
