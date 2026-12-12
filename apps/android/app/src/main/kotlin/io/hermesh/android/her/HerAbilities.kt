package io.hermesh.android.her

import androidx.activity.compose.rememberLauncherForActivityResult
import androidx.activity.result.contract.ActivityResultContracts
import androidx.compose.foundation.background
import androidx.compose.foundation.gestures.detectDragGestures
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.text.selection.SelectionContainer
import androidx.compose.foundation.verticalScroll
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.Stable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.key
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.alpha
import androidx.compose.ui.graphics.graphicsLayer
import androidx.compose.ui.input.pointer.pointerInput
import androidx.compose.ui.layout.onSizeChanged
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.LocalUriHandler
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.input.KeyboardType
import androidx.compose.ui.unit.dp
import androidx.compose.ui.zIndex
import io.hermesh.android.AppModel
import io.hermesh.android.LocalModel
import io.hermesh.android.Route
import io.hermesh.android.links.NeedsUpdateView
import io.hermesh.android.ui.ActivityIndicator
import io.hermesh.android.ui.Alert
import io.hermesh.android.ui.AlertButton
import io.hermesh.android.ui.BarTextButton
import io.hermesh.android.ui.ButtonRow
import io.hermesh.android.ui.Capsule
import io.hermesh.android.ui.ConfirmAnchor
import io.hermesh.android.ui.ContextMenu
import io.hermesh.android.ui.DoneButton
import io.hermesh.android.ui.Field
import io.hermesh.android.ui.LabeledRow
import io.hermesh.android.ui.ListRow
import io.hermesh.android.ui.MenuItem
import io.hermesh.android.ui.Page
import io.hermesh.android.ui.PickerRow
import io.hermesh.android.ui.PresentedSheet
import io.hermesh.android.ui.PullDownMenu
import io.hermesh.android.ui.Section
import io.hermesh.android.ui.SheetBar
import io.hermesh.android.ui.SheetHeight
import io.hermesh.android.ui.SmallButton
import io.hermesh.android.ui.SwipeAction
import io.hermesh.android.ui.SwipeRow
import io.hermesh.android.ui.Switch
import io.hermesh.android.ui.Sym
import io.hermesh.android.ui.T
import io.hermesh.android.ui.Type
import io.hermesh.android.ui.Unavailable
import io.hermesh.android.ui.colors
import io.hermesh.android.ui.confirmAnchor
import io.hermesh.android.ui.copyText
import io.hermesh.android.ui.listEnd
import io.hermesh.android.ui.monospaced
import io.hermesh.android.ui.section
import io.hermesh.android.ui.semibold
import io.hermesh.android.ui.tap
import io.hermesh.her.HerBrowsers
import io.hermesh.her.HerMachine
import io.hermesh.her.HerSearch
import io.hermesh.her.HerSearchSource
import io.hermesh.her.HerSiteLevel
import io.hermesh.her.HerSkill
import io.hermesh.her.HerSkillFile
import io.hermesh.her.HerSkills
import io.hermesh.her.JSON
import io.hermesh.her.herAnswers
import io.hermesh.her.herReachable
import io.hermesh.her.herSiteOrigin
import io.hermesh.kit.Formats
import io.hermesh.kit.L
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext

// The pages under Her's Abilities tab that her environment's console also has (docs/her-panel-demo.html,
// docs/her-server.md §10): her skills, each with a page of its own and added by uploading an archive; web search, its
// services in the order they are tried; and the browsers, with the sites she may open without asking. They write her
// user file as the console does, and read again when her says it changed. As iOS's HerAbilities.swift.

/** A page about one of her methods, or what says the machine is too old for it (docs/version-skew.md §6.2). */
@Composable
private fun HerNeeds(machine: HerMachine, method: String, title: String, content: @Composable () -> Unit) {
    if (herAnswers(machine.her, method) == false) {
        Page(title) { item(key = "needs-update") { NeedsUpdateView(machine.machineName) } }
    } else {
        content()
    }
}

private fun Exception.said(): String = message ?: ""

// Skills

/**
 * Her's skills: her own (uploaded or put there), those in configured folders, and those built into her; each turned
 * on or off here, opening a page of its own. A skill is added by uploading a .zip or .skill archive.
 */
@Composable
fun HerSkillsPage() {
    HerEnvironmentPage { chat, machine ->
        HerNeeds(machine, "skills/list", L("Skills")) { key(chat) { HerSkillsList(chat, machine) } }
    }
}

/** The skills as a page holds them, with switches turned here shown at once. */
@Stable
class HerSkillsState(val chat: HerChat) {
    var skills by mutableStateOf<HerSkills?>(null)
        private set
    var failed by mutableStateOf<String?>(null)
        private set
    var switching by mutableStateOf<Map<String, Boolean>>(emptyMap())

    fun shown(s: HerSkill): HerSkill = switching[s.dir]?.let { s.copy(on = it) } ?: s

    suspend fun load() {
        try {
            val l = chat.abilities.skills()
            skills = l
            failed = null
            switching = switching.filter { (k, v) -> l.skills.firstOrNull { it.dir == k }?.on != v }
        } catch (e: CancellationException) {
            throw e
        } catch (e: Exception) {
            failed = e.said()
        }
    }

    suspend fun set(s: HerSkill, on: Boolean, model: AppModel) {
        switching = switching + (s.dir to on)
        try {
            chat.abilities.setSkill(s, on)
            load()
            model.show(if (on) L("Turned on %@ for new conversations", s.name) else L("Turned off %@ for new conversations", s.name))
        } catch (e: CancellationException) {
            throw e
        } catch (e: Exception) {
            switching = switching - s.dir
            model.show(e.said())
        }
    }
}

/** An uploaded archive her read: the skill in it, where it goes, and one of the same name there. */
private data class HerSkillFound(val path: String, val skill: HerSkill?, val target: String, val conflict: String?)

@Composable
private fun HerSkillsList(chat: HerChat, machine: HerMachine) {
    val model = LocalModel.current
    val context = LocalContext.current
    val p = colors
    val scope = rememberCoroutineScope()
    val state = remember { HerSkillsState(chat) }
    var found by remember { mutableStateOf<HerSkillFound?>(null) }
    var foundShown by remember { mutableStateOf<HerSkillFound?>(null) }
    if (found != null) foundShown = found
    var reading by remember { mutableStateOf(false) }
    var brokenShown by remember { mutableStateOf(false) }
    var brokenMounted by remember { mutableStateOf(false) }
    if (brokenShown) brokenMounted = true
    val reachable = herReachable(machine)
    LaunchedEffect(reachable, chat.settingsChanged) { if (reachable) state.load() }

    // Puts the archive on the machine and asks her to read it (a dry run): what it holds is shown before it is added.
    val picker = rememberLauncherForActivityResult(ActivityResultContracts.OpenDocument()) { uri ->
        if (uri == null) return@rememberLauncherForActivityResult
        reading = true
        scope.launch {
            try {
                val file = withContext(Dispatchers.IO) { keepPicked(context, uri) } ?: return@launch
                val path = chat.upload(file)
                val r = chat.abilities.installSkill(path, dryRun = true)
                found = HerSkillFound(path, r.skill, r.target, r.conflict)
            } catch (e: CancellationException) {
                throw e
            } catch (e: Exception) {
                model.show(e.said())
            } finally {
                reading = false
            }
        }
    }

    fun install(f: HerSkillFound, replace: Boolean) {
        scope.launch {
            try {
                val r = chat.abilities.installSkill(f.path, dryRun = false, replace = replace)
                val name = r.skill?.name ?: f.skill?.name ?: ""
                model.show(if (replace) L("Replaced %@; the old one is in the Trash", name) else L("Added %@; new conversations can use it", name))
                state.load()
            } catch (e: CancellationException) {
                throw e
            } catch (e: Exception) {
                model.show(e.said())
            }
        }
    }

    val skills = state.skills
    val failed = state.failed
    Page(L("Skills"), Modifier.testTag("her-skills-page")) {
        when {
            skills != null -> {
                if (skills.broken.isNotEmpty()) {
                    section("broken") {
                        ListRow(onClick = { brokenShown = true }) {
                            Sym("exclamationmark.triangle.fill", 18.dp, color = p.orange)
                            T(L("%lld skills didn’t load", skills.broken.size.toLong()), Modifier.weight(1f), style = Type.body)
                        }
                    }
                }
                section("user", L("Installed")) {
                    if (skills.group(HerSkill.Group.USER).isEmpty()) {
                        Column(Modifier.padding(horizontal = 20.dp, vertical = 15.dp), verticalArrangement = Arrangement.spacedBy(4.dp)) {
                            T(L("No skills of your own yet"), style = Type.body)
                            T(L("Upload one as a .zip or .skill archive."), style = Type.footnote, color = p.secondaryLabel)
                        }
                    }
                    for (s in skills.group(HerSkill.Group.USER)) SkillRow(state, s, reachable)
                }
                if (skills.group(HerSkill.Group.EXTRA).isNotEmpty()) {
                    section("extra", L("Configured Paths"), L("Folders in skills.paths.")) {
                        for (s in skills.group(HerSkill.Group.EXTRA)) SkillRow(state, s, reachable)
                    }
                }
                if (skills.group(HerSkill.Group.SYSTEM).isNotEmpty()) {
                    section("system", L("Built In"), L("Updated with Her.")) {
                        for (s in skills.group(HerSkill.Group.SYSTEM)) SkillRow(state, s, reachable)
                    }
                }
                section(
                    "upload",
                    footer = L("A skill is a folder with a SKILL.md, uploaded as a .zip or .skill archive from Files. Her checks its header, then copies it into ~/.her/skills on %@.", machine.machineName),
                ) {
                    ListRow(onClick = { picker.launch(arrayOf("application/zip", "application/octet-stream")) }, id = "her-skill-upload", enabled = !reading && reachable) {
                        T(L("Upload a Skill"), Modifier.weight(1f), style = Type.body, color = if (!reading && reachable) p.accent else p.tertiaryLabel)
                        if (reading) ActivityIndicator()
                    }
                }
            }
            failed != null -> section("failed") { ListRow { T(failed, style = Type.body, color = p.secondaryLabel) } }
            else -> section("loading") { ListRow { Box(Modifier.weight(1f), contentAlignment = Alignment.Center) { ActivityIndicator() } } }
        }
        listEnd()
    }
    foundShown?.let { f ->
        PresentedSheet(found != null, { found = null }, id = "her-skill-found", height = SheetHeight.MEDIUM) {
            Box(Modifier.weight(1f)) {
                Page(
                    L("Upload a Skill"),
                    leading = { BarTextButton(L("Cancel"), onClick = { found = null }) },
                    trailing = {
                        BarTextButton(if (f.conflict != null) L("Replace") else L("Add"), id = "her-skill-add", enabled = f.skill != null, prominent = true) {
                            install(f, f.conflict != null)
                            found = null
                        }
                    },
                ) {
                    val s = f.skill
                    if (s != null) {
                        section("found", L("Found a skill. Check it:")) {
                            ListRow {
                                Sym("checkmark.seal.fill", 18.dp, color = p.green)
                                T(L("Well formed"), style = Type.body, color = p.green)
                            }
                            Column(Modifier.padding(horizontal = 20.dp, vertical = 11.dp), verticalArrangement = Arrangement.spacedBy(4.dp)) {
                                T(s.name, style = Type.headline.monospaced)
                                if (s.description.isNotEmpty()) T(s.description, style = Type.body, color = p.secondaryLabel)
                            }
                        }
                        section("target", L("Copies To")) { ListRow { SelectionContainer { T(f.target, style = Type.footnote.monospaced) } } }
                        if (f.conflict != null) {
                            section("conflict") { ListRow { T(L("There is a skill of this name. Replacing it moves the old one to the Trash first."), style = Type.body, color = p.orange) } }
                        }
                    }
                    listEnd()
                }
            }
        }
    }
    if (brokenMounted) {
        PresentedSheet(brokenShown, { brokenShown = false }, id = "her-skills-broken") {
            SheetBar(L("Skills That Didn’t Load"), null) { DoneButton { brokenShown = false } }
            Column(Modifier.weight(1f).verticalScroll(rememberScrollState())) {
                T(
                    L("Her skipped them; the other skills are not affected. Once they are fixed, the list updates by itself."),
                    Modifier.padding(horizontal = 20.dp).padding(top = 4.dp), style = Type.footnote, color = p.secondaryLabel,
                )
                Section {
                    for (s in state.skills?.broken ?: emptyList()) {
                        Column(Modifier.padding(horizontal = 20.dp, vertical = 11.dp), verticalArrangement = Arrangement.spacedBy(4.dp)) {
                            SelectionContainer { T(s.path, style = Type.footnote.monospaced) }
                            s.problem?.let { T(it, style = Type.body, color = p.secondaryLabel) }
                        }
                    }
                }
            }
        }
    }
}

/** A skill's row: its page, and its switch beside it, not in it (two controls, one opening its page). */
@Composable
private fun SkillRow(state: HerSkillsState, s: HerSkill, reachable: Boolean) {
    val model = LocalModel.current
    val p = colors
    val scope = rememberCoroutineScope()
    val shown = state.shown(s)
    Row(Modifier.fillMaxWidth(), verticalAlignment = Alignment.CenterVertically) {
        ListRow(Modifier.weight(1f), onClick = { model.push(Route.HerSkill(s.dir)) }, id = "her-skill-${s.name}") {
            Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(2.dp)) {
                T(s.name, style = Type.body.monospaced)
                T(if (shown.on) s.description.ifEmpty { " " } else L("Turned off"), style = Type.footnote, color = p.secondaryLabel, maxLines = 2)
            }
            Sym("chevron.right", 14.dp, color = p.tertiaryLabel)
        }
        Box(
            Modifier.padding(end = 20.dp).tap(enabled = reachable, id = "her-skill-switch-${s.name}", label = L("Turn On %@", s.name)) {
                scope.launch { state.set(s, !shown.on, model) }
            },
        ) { Switch(shown.on, reachable) }
    }
}

/**
 * A skill of Her's: on or off, where it came from, how it is called, where it is on the machine, what it does, its
 * files (each shown as text), and deleting it, which moves it to the Trash there.
 */
@Composable
fun HerSkillPage(dir: String) {
    HerEnvironmentPage { chat, machine -> key(chat) { HerSkillView(chat, machine, dir) } }
}

private data class HerShownFile(val name: String, val text: String?)

@Composable
private fun HerSkillView(chat: HerChat, machine: HerMachine, dir: String) {
    val model = LocalModel.current
    val context = LocalContext.current
    val p = colors
    val scope = rememberCoroutineScope()
    val state = remember { HerSkillsState(chat) }
    var files by remember { mutableStateOf<List<HerSkillFile>?>(null) }
    var filesFailed by remember { mutableStateOf<String?>(null) }
    var shownFile by remember { mutableStateOf<HerShownFile?>(null) }
    var fileKept by remember { mutableStateOf<HerShownFile?>(null) }
    if (shownFile != null) fileKept = shownFile
    var removing by remember { mutableStateOf(false) }
    val removeFrom = remember { ConfirmAnchor() }
    val reachable = herReachable(machine)
    LaunchedEffect(reachable, chat.settingsChanged) {
        if (!reachable) return@LaunchedEffect
        state.load()
        val s = state.skills?.skills?.firstOrNull { it.dir == dir }
        if (files == null && s != null) {
            try { files = chat.abilities.skillFiles(s) } catch (e: CancellationException) { throw e } catch (e: Exception) { filesFailed = e.said() }
        }
    }
    val skill = state.skills?.skills?.firstOrNull { it.dir == dir }?.let(state::shown)
    Page(skill?.name ?: "", Modifier.testTag("her-skill-page")) {
        when {
            skill != null -> {
                val s = skill
                val foot = when {
                    !s.modelInvocable -> L("Her uses it only when you name it.")
                    s.source == HerSkill.Source.EXTRA -> L("This skill comes from a folder in skills.paths. It can only be turned off here.")
                    else -> null
                }
                section("about-skill", footer = foot) {
                    ListRow(Modifier.semantics(mergeDescendants = true) {}, onClick = { scope.launch { state.set(s, !s.on, model) } }, id = "her-skill-on", enabled = reachable) {
                        T(L("On"), Modifier.weight(1f), style = Type.body)
                        Switch(s.on, reachable)
                    }
                    LabeledRow(L("Source"), source(s.source))
                    ListRow {
                        T(L("Invoke"), Modifier.weight(1f), style = Type.body)
                        T(s.command, style = Type.body.monospaced, color = p.secondaryLabel)
                        T(L("Copy"), Modifier.tap {
                            copyText(context, s.command, model)
                            model.show(L("Copied %@", s.command))
                        }, style = Type.body, color = p.accent)
                    }
                }
                section("path", L("Path")) { ListRow { SelectionContainer { T(s.dir, style = Type.footnote.monospaced) } } }
                if (s.description.isNotEmpty()) section("description", L("About")) { ListRow { SelectionContainer { T(s.description, style = Type.body) } } }
                section("files", L("Files")) {
                    val fl = files
                    val ff = filesFailed
                    when {
                        fl != null -> for (f in fl.filter { !it.dir }) {
                            ListRow(onClick = {
                                scope.launch {
                                    try { shownFile = HerShownFile(f.path, chat.abilities.skillFile(s, f.path)) } catch (e: CancellationException) { throw e } catch (e: Exception) { model.show(e.said()) }
                                }
                            }) {
                                T(f.path, Modifier.weight(1f), style = Type.body)
                                T(herBytes(f.size), style = Type.body, color = p.secondaryLabel)
                            }
                        }
                        ff != null -> ListRow { T(L("Could not read the files: %@", ff), style = Type.body, color = p.secondaryLabel) }
                        else -> ListRow { Box(Modifier.weight(1f), contentAlignment = Alignment.Center) { ActivityIndicator() } }
                    }
                }
                if (s.removable) {
                    section("delete") { ButtonRow(L("Delete Skill"), id = "her-skill-delete", destructive = true, enabled = reachable, modifier = Modifier.confirmAnchor(removeFrom)) { removing = true } }
                }
            }
            state.skills != null -> item(key = "gone") { Unavailable("book.closed", L("This Skill Is Gone"), L("It was removed, here or elsewhere."), Modifier.padding(top = 120.dp)) }
            else -> section("loading") { ListRow { Box(Modifier.weight(1f), contentAlignment = Alignment.Center) { ActivityIndicator() } } }
        }
        listEnd()
    }
    if (removing && skill != null) {
        Alert(
            L("Delete %@?", skill.name), L("It moves to the Trash on %@, and new conversations no longer have it.", machine.machineName), { removing = false },
            buttons = listOf(
                AlertButton(L("Cancel"), AlertButton.Role.CANCEL),
                AlertButton(L("Delete"), AlertButton.Role.DESTRUCTIVE) {
                    val s = state.skills?.skills?.firstOrNull { it.dir == dir } ?: return@AlertButton
                    scope.launch {
                        try {
                            chat.abilities.removeSkill(s)
                            model.show(L("Deleted %@; it is in the Trash", s.name))
                            model.pop()
                        } catch (e: CancellationException) {
                            throw e
                        } catch (e: Exception) {
                            model.show(e.said())
                        }
                    }
                },
            ),
            from = removeFrom,
        )
    }
    fileKept?.let { f ->
        PresentedSheet(shownFile != null, { shownFile = null }, id = "her-skill-file") {
            SheetBar(f.name, null) { DoneButton { shownFile = null } }
            Column(Modifier.weight(1f).fillMaxWidth().verticalScroll(rememberScrollState())) {
                val text = f.text
                if (text != null) {
                    SelectionContainer { T(text, Modifier.fillMaxWidth().padding(16.dp), style = Type.footnote.monospaced) }
                } else {
                    T(L("This file isn’t text, so it can’t be shown here."), Modifier.padding(24.dp), style = Type.body, color = p.secondaryLabel)
                }
            }
        }
    }
}

private fun source(s: HerSkill.Source): String = when (s) {
    HerSkill.Source.SYSTEM -> L("Built into Her")
    HerSkill.Source.CATALOG -> L("Featured")
    HerSkill.Source.UPLOAD -> L("Uploaded")
    HerSkill.Source.LOCAL -> L("Local")
    HerSkill.Source.EXTRA -> L("Configured Paths")
}

// Web search

/**
 * Whether the model may search the web, and the services it uses, tried from the top down: each switched on or off,
 * moved, given a key, tested.
 */
@Composable
fun HerSearchPage() {
    HerEnvironmentPage { chat, machine ->
        HerNeeds(machine, "web_search/status", L("Web Search")) { key(chat) { HerSearchList(chat, machine) } }
    }
}

/** What a search service says of itself: its cost and what it needs, as the console words it. */
private fun herSearchAbout(s: HerSearchSource): String? {
    val keyed = s.key == HerSearchSource.Key.SAVED
    return when (s.id) {
        "deepseek" -> L("Shares your model key · $0.75 per 1,000")
        "exa" -> if (keyed) L("Key added · $4 per 1,000, $10 free a month") else L("Free tier, no key needed")
        "parallel" -> if (keyed) L("Key added, higher limits") else L("Free tier, no key needed")
        "tavily" -> if (keyed) L("Key added · 1,000 free a month") else L("1,000 free a month, needs a key")
        "brave" -> if (keyed) L("Key added · $5 free a month") else L("$5 free a month, needs a key")
        "bocha" -> if (keyed) L("Key added") else L("Chinese content, needs a key")
        else -> null
    }
}

/** Why a search failed, in a few words. */
private fun herSearchWhy(kind: String): String = when (kind) {
    "auth_failed" -> L("key rejected")
    "quota_exhausted" -> L("out of quota")
    "rate_limited" -> L("limiting requests")
    "bad_response" -> L("unreadable answer")
    else -> L("could not be reached")
}

private fun seconds(s: Double): String = String.format(Formats.locale, "%.1f", s)

@Composable
private fun HerSearchList(chat: HerChat, machine: HerMachine) {
    val model = LocalModel.current
    val p = colors
    val scope = rememberCoroutineScope()
    var search by remember { mutableStateOf<HerSearch?>(null) }
    var failed by remember { mutableStateOf<String?>(null) }
    var keyFor by remember { mutableStateOf<HerSearchSource?>(null) }
    var keyKept by remember { mutableStateOf<HerSearchSource?>(null) }
    if (keyFor != null) keyKept = keyFor
    var removingKey by remember { mutableStateOf<HerSearchSource?>(null) }
    var keyFrom by remember { mutableStateOf<ConfirmAnchor?>(null) }
    var testing by remember { mutableStateOf<Set<String>>(emptySet()) }
    var editing by remember { mutableStateOf(false) }
    val reachable = herReachable(machine)

    suspend fun load() {
        if (!herReachable(machine)) return
        try {
            search = chat.abilities.search()
            failed = null
        } catch (e: CancellationException) {
            throw e
        } catch (e: Exception) {
            failed = e.said()
        }
    }
    LaunchedEffect(reachable, chat.settingsChanged) { load() }

    // Writes to her user file, then reads again: a failed write puts the page back.
    fun write(edits: JSON, done: String? = null) {
        scope.launch {
            try {
                chat.abilities.write(edits)
                if (done != null) model.show(done)
            } catch (e: CancellationException) {
                throw e
            } catch (e: Exception) {
                model.show(e.said())
            }
            load()
        }
    }

    fun test(src: HerSearchSource) {
        testing = testing + src.id
        scope.launch {
            try {
                val r = chat.abilities.testSearch(src.id)
                model.show(if (r.ok) L("%@ works · %lld results · %@ s", src.name, r.count.toLong(), seconds(r.seconds)) else L("%@ did not work: %@", src.name, herSearchWhy(r.error ?: "")))
            } catch (e: CancellationException) {
                throw e
            } catch (e: Exception) {
                model.show(e.said())
            } finally {
                testing = testing - src.id
            }
            load()
        }
    }

    val s = search
    val f = failed
    Page(L("Web Search"), Modifier.testTag("her-search-page")) {
        when {
            s != null -> {
                section("on", footer = L("The model searches when it needs to. What it searches for is sent to the services below.")) {
                    ListRow(Modifier.semantics(mergeDescendants = true) {}, onClick = {
                        val on = !s.enabled
                        search = s.copy(enabled = on)
                        write(HerSearch.enabledEdits(on), if (on) L("Web search is on") else L("Web search is off"))
                    }, id = "her-search-on") {
                        T(L("Let the Model Search the Web"), Modifier.weight(1f), style = Type.body)
                        Switch(s.enabled)
                    }
                }
                item(key = "services") {
                    Section(
                        L("Search Services"),
                        footerContent = {
                            if (s.noneLeft) T(L("Every service is off, so the model can’t search right now."), color = p.orange)
                            else T(L("From the top down, the first one that can be used goes first; if it fails, the next."))
                        },
                        headerTrailing = {
                            T(if (editing) L("Done") else L("Reorder"), Modifier.tap(id = "her-search-reorder") { editing = !editing }, style = Type.footnote.semibold, color = p.accent)
                        },
                    ) {
                        Reorderable(s.sources, editing, s.enabled, { it.id }, { order ->
                            search = s.copy(sources = order.mapNotNull { id -> s.sources.firstOrNull { it.id == id } })
                            write(HerSearch.orderEdits(order))
                        }) { src, handle ->
                            SearchRow(
                                src, s.current, editing, s.enabled, src.id in testing, handle,
                                set = { on ->
                                    search = s.copy(sources = s.sources.map { if (it.id == src.id) it.copy(enabled = on) else it })
                                    write(s.switchEdits(src.id, on))
                                },
                                key = { keyFor = src },
                                connect = { model.push(Route.HerModel) },
                                test = { test(src) },
                                removeKey = { a ->
                                    keyFrom = a
                                    removingKey = src
                                },
                            )
                        }
                    }
                }
            }
            f != null -> section("failed") { ListRow { T(f, style = Type.body, color = p.secondaryLabel) } }
            else -> section("loading") { ListRow { Box(Modifier.weight(1f), contentAlignment = Alignment.Center) { ActivityIndicator() } } }
        }
        listEnd()
    }
    removingKey?.let { src ->
        Alert(
            L("Remove the %@ key?", src.name),
            if (src.needs == HerSearchSource.Needs.KEY) L("The key is deleted from the credential store, and searches skip this service.")
            else L("The key is deleted from the credential store, and searches go on with the free tier."),
            { removingKey = null },
            buttons = listOf(
                AlertButton(L("Cancel"), AlertButton.Role.CANCEL),
                AlertButton(L("Remove"), AlertButton.Role.DESTRUCTIVE) {
                    scope.launch {
                        try {
                            chat.abilities.removeSearchKey(src.id)
                            model.show(if (src.needs == HerSearchSource.Needs.KEY) L("Key removed. Searches skip %@", src.name) else L("Key removed. Searches go on with the free tier"))
                        } catch (e: CancellationException) {
                            throw e
                        } catch (e: Exception) {
                            model.show(e.said())
                        }
                        load()
                    }
                },
            ),
            from = keyFrom,
        )
    }
    keyKept?.let { src ->
        HerSearchKeySheet(chat, machine, src, keyFor != null, { keyFor = null }) { said ->
            model.show(said)
            scope.launch { load() }
        }
    }
}

/**
 * Rows on a card that a handle drags up and down while editing (a List's onMove): the row follows the finger, the
 * others make room, and the order is told once the finger lifts. The rows stay where they are laid out while the
 * finger is down, moved only in how they are drawn: moving them would end the drag.
 */
@Composable
private fun <T> Reorderable(
    items: List<T>,
    editing: Boolean,
    enabled: Boolean,
    id: (T) -> String,
    moved: (List<String>) -> Unit,
    row: @Composable (T, Modifier) -> Unit,
) {
    val ids = items.map(id)
    var dragging by remember { mutableStateOf<String?>(null) }
    var dy by remember { mutableStateOf(0f) }
    val heights = remember { HashMap<String, Int>() }
    fun h(i: Int) = (heights[ids[i]] ?: 0).toFloat()

    /** Where the dragged row would go, from where it was and how far the finger moved. */
    fun target(from: Int): Int {
        var t = from
        var left = dy
        while (left > 0 && t < ids.size - 1 && left > h(t + 1) / 2) { left -= h(t + 1); t++ }
        while (left < 0 && t > 0 && -left > h(t - 1) / 2) { left += h(t - 1); t-- }
        return t
    }
    val from = dragging?.let(ids::indexOf) ?: -1
    val to = if (from >= 0) target(from) else -1
    items.forEachIndexed { j, item ->
        val rid = ids[j]
        key(rid) {
            val handle = if (!editing || !enabled) Modifier else Modifier.pointerInput(rid, ids) {
                detectDragGestures(
                    onDragStart = { dragging = rid; dy = 0f },
                    onDragEnd = {
                        val i = ids.indexOf(rid)
                        val t = target(i)
                        dragging = null
                        dy = 0f
                        if (t != i) moved(ids.toMutableList().apply { add(t, removeAt(i)) })
                    },
                    onDragCancel = {
                        dragging = null
                        dy = 0f
                    },
                ) { change, drag ->
                    change.consume()
                    dy += drag.y
                }
            }
            val shift = when {
                from < 0 -> 0f
                j == from -> dy
                to > from && j in (from + 1)..to -> -h(from)
                to < from && j in to until from -> h(from)
                else -> 0f
            }
            Box(
                Modifier.onSizeChanged { heights[rid] = it.height }
                    .zIndex(if (j == from) 1f else 0f)
                    .graphicsLayer {
                        translationY = shift
                        shadowElevation = if (j == from) 8f else 0f
                    }
                    .background(if (j == from) colors.secondaryGroupedBackground else androidx.compose.ui.graphics.Color.Transparent),
            ) { row(item, handle) }
        }
    }
}

@Composable
private fun SearchRow(
    src: HerSearchSource,
    current: String?,
    editing: Boolean,
    enabled: Boolean,
    testing: Boolean,
    handle: Modifier,
    set: (Boolean) -> Unit,
    key: () -> Unit,
    connect: () -> Unit,
    test: () -> Unit,
    removeKey: (ConfirmAnchor) -> Unit,
) {
    val model = LocalModel.current
    val p = colors
    val from = remember { ConfirmAnchor() }
    val items = {
        buildList {
            if (src.configured) add(MenuItem.Action(L("Test Search"), "magnifyingglass") { test() })
            if (src.needs != HerSearchSource.Needs.ACCOUNT && src.key != HerSearchSource.Key.ENV) {
                add(MenuItem.Action(if (src.key == HerSearchSource.Key.SAVED) L("Replace Key") else L("Add Key"), "key") { key() })
            }
            if (src.key == HerSearchSource.Key.SAVED) add(MenuItem.Action(L("Remove Key"), "trash", destructive = true) { removeKey(from) })
        }
    }
    ContextMenu(items, Modifier.testTag("her-search-${src.id}").confirmAnchor(from), enabled = enabled && !editing) {
        ListRow(Modifier.alpha(if (enabled) 1f else 0.45f)) {
            Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(2.dp)) {
                Row(horizontalArrangement = Arrangement.spacedBy(6.dp), verticalAlignment = Alignment.CenterVertically) {
                    T(src.name, style = Type.body)
                    if (src.id == current) {
                        T(L("In use"), Modifier.background(p.accent.copy(alpha = 0.15f), Capsule).padding(horizontal = 7.dp, vertical = 1.dp), style = Type.caption.semibold, color = p.accent)
                    }
                }
                val failure = src.failure
                val env = src.keyEnv
                when {
                    src.wantsAccount -> T(L("Connect %@ under Models first", src.name), style = Type.footnote, color = p.secondaryLabel, maxLines = 2)
                    failure != null -> T(L("%@ · %@", herSearchWhy(failure.kind), herRelative(failure.at, model.now)), style = Type.footnote, color = p.orange, maxLines = 2)
                    src.key == HerSearchSource.Key.ENV && env != null -> T(L("Key from the environment variable %@", env), style = Type.footnote, color = p.secondaryLabel, maxLines = 2)
                    else -> herSearchAbout(src)?.let { T(it, style = Type.footnote, color = p.secondaryLabel, maxLines = 2) }
                }
            }
            if (editing) {
                Box(handle.size(44.dp).semantics { contentDescription = L("Reorder") }, contentAlignment = Alignment.Center) {
                    Sym("line.3.horizontal", 20.dp, color = p.tertiaryLabel)
                }
            } else when {
                testing -> ActivityIndicator()
                src.wantsKey -> SmallButton(L("Add Key"), enabled = enabled, id = "her-search-key-${src.id}") { key() }
                src.wantsAccount -> SmallButton(L("Connect"), enabled = enabled) { connect() }
                else -> Box(Modifier.tap(enabled = enabled, id = "her-search-switch-${src.id}", label = L("Use %@", src.name)) { set(!src.enabled) }) { Switch(src.enabled, enabled) }
            }
        }
    }
}

/** A search service's key: pasted here, saved in her credential store and tested at once. A key the service refuses is not saved. */
@Composable
private fun HerSearchKeySheet(chat: HerChat, machine: HerMachine, source: HerSearchSource, shown: Boolean, close: () -> Unit, saved: (String) -> Unit) {
    val p = colors
    val scope = rememberCoroutineScope()
    val uri = LocalUriHandler.current
    var key by remember(shown) { mutableStateOf("") }
    var busy by remember { mutableStateOf(false) }
    var error by remember(shown) { mutableStateOf<String?>(null) }

    fun save() {
        if (busy || key.isBlank()) return
        busy = true
        error = null
        scope.launch {
            try {
                val (ok, test) = chat.abilities.setSearchKey(source.id, key)
                if (!ok) {
                    error = L("%@ refused this key. It was not saved.", source.name)
                    return@launch
                }
                saved(if (test.ok) L("%@ works · %lld results · %@ s", source.name, test.count.toLong(), seconds(test.seconds)) else L("Key saved, but the test did not get through"))
                close()
            } catch (e: CancellationException) {
                throw e
            } catch (e: Exception) {
                error = e.said()
            } finally {
                busy = false
            }
        }
    }

    val about = when (source.id) {
        "exa" -> L("Works without a key. With one it uses your own credit, at higher limits.")
        "parallel" -> L("Works without a key. With one the limits are higher.")
        "tavily" -> L("1,000 searches free a month, then about $0.008 each.")
        "brave" -> L("$5 free a month, about 1,000 searches. Signing up needs a card.")
        "bocha" -> L("A search service for Chinese content.")
        else -> null
    }
    PresentedSheet(shown, close, id = "her-search-key-sheet", height = SheetHeight.MEDIUM) {
        Box(Modifier.weight(1f)) {
            Page(
                if (source.key == HerSearchSource.Key.SAVED) L("Replace %@ Key", source.name) else L("Add %@ Key", source.name),
                leading = { BarTextButton(L("Cancel"), onClick = close) },
                trailing = {
                    if (busy) ActivityIndicator() else BarTextButton(L("Save and Test"), id = "her-search-key-save", enabled = key.isNotBlank(), prominent = true) { save() }
                },
            ) {
                section("key", about, footerContent = {
                    Column(verticalArrangement = Arrangement.spacedBy(6.dp)) {
                        error?.let { T(it, color = p.red) }
                        T(L("Kept in the credential store on %@.", machine.machineName))
                    }
                }) {
                    ListRow { Field(key, { key = it }, L("API Key"), Modifier.weight(1f), style = Type.body, id = "her-search-key", corrections = false, secure = true, done = ::save) }
                    val page = source.keyPage
                    if (page != null) ButtonRow(L("Get one from %@", source.name)) { runCatching { uri.openUri(page.toString()) } }
                }
                listEnd()
            }
        }
    }
}

// Browser

/**
 * Whether Her controls browsers and where new pages open; the owner's own Chrome on her machine and Her's built-in
 * browser there; and the sites she may open and act on without asking. Connecting the owner's Chrome is done on that
 * computer, where the extension is added; here it shows how it stands, and is used once connected.
 */
@Composable
fun HerBrowserPage() {
    HerEnvironmentPage { chat, machine ->
        HerNeeds(machine, "browser/status", L("Browser")) { key(chat) { HerBrowserList(chat, machine) } }
    }
}

private fun herSiteLevelName(l: HerSiteLevel): String = when (l) {
    HerSiteLevel.ACT -> L("Open and Act")
    HerSiteLevel.NAVIGATE -> L("Open Only")
    HerSiteLevel.ASK -> L("Ask First")
    HerSiteLevel.DENY -> L("Deny")
}

/** "Google Chrome" of "Google Chrome 141.0.7390.54". */
private fun herChromeName(s: String): String = s.replace(Regex("\\s+[\\d.]+$"), "")

@Composable
private fun HerBrowserList(chat: HerChat, machine: HerMachine) {
    val model = LocalModel.current
    val p = colors
    val scope = rememberCoroutineScope()
    var browser by remember { mutableStateOf<HerBrowsers?>(null) }
    var failed by remember { mutableStateOf<String?>(null) }
    var installing by remember { mutableStateOf(false) }
    var site by remember { mutableStateOf("") }
    var level by remember { mutableStateOf(HerSiteLevel.ACT) }
    val reachable = herReachable(machine)

    suspend fun load() {
        if (!herReachable(machine)) return
        try {
            browser = chat.abilities.browser()
            failed = null
        } catch (e: CancellationException) {
            throw e
        } catch (e: Exception) {
            failed = e.said()
        }
    }
    LaunchedEffect(reachable, chat.settingsChanged) { load() }

    fun write(edits: JSON) {
        scope.launch {
            try { chat.abilities.write(edits) } catch (e: CancellationException) { throw e } catch (e: Exception) { model.show(e.said()) }
            load()
        }
    }

    fun add() {
        val origin = herSiteOrigin(site)
        if (origin == null) {
            model.show(L("Enter a site such as example.com or https://example.com."))
            return
        }
        val chosen = level
        scope.launch {
            try {
                chat.abilities.write(HerBrowsers.siteEdits(origin, chosen))
                site = ""
                model.show("${origin.replace("https://", "")}: ${herSiteLevelName(chosen)}")
            } catch (e: CancellationException) {
                throw e
            } catch (e: Exception) {
                model.show(e.said())
            }
            load()
        }
    }

    val b = browser
    val f = failed
    Page(L("Browser"), Modifier.testTag("her-browser-page")) {
        when {
            b != null -> {
                val computer = if (b.os == "linux") L("Linux computer") else L("Mac")
                section("control", footer = L("Her opens web pages and acts in them. Which sites she may use without asking is below.")) {
                    ListRow(Modifier.semantics(mergeDescendants = true) {}, onClick = { write(HerBrowsers.controlEdits(!b.controlling)) }, id = "her-browser-on") {
                        T(L("Allow Her to Control Browsers"), Modifier.weight(1f), style = Type.body)
                        Switch(b.controlling)
                    }
                }
                val on = b.controlling
                val dim = Modifier.alpha(if (on) 1f else 0.5f)
                val headlessLinux = b.os == "linux" && !b.window && b.systemProgram == null && b.yours == HerBrowsers.Yours.OFF
                val canInstall = herAnswers(machine.her, "browser/install") != false && b.canInstall
                if (!headlessLinux) {
                    item(key = "default") {
                        Section(
                            footer = if (b.yours == HerBrowsers.Yours.ON) L("When the agent doesn’t name a browser, new pages open here.")
                            else L("Connect your Chrome to choose it. Until then, new pages open in the built-in browser."),
                            modifier = dim,
                        ) {
                            val choices = buildList {
                                add(false to L("Built-in Browser"))
                                if (b.yours == HerBrowsers.Yours.ON) add(true to L("%@ (Your Browser)", b.chrome?.let(::herChromeName) ?: "Chrome"))
                            }
                            PickerRow(L("Default Browser"), choices, b.opensInYours, enabled = on && b.yours == HerBrowsers.Yours.ON) { write(HerBrowsers.defaultEdits(it)) }
                        }
                    }
                    item(key = "yours") {
                        Section(footer = yoursNote(b, computer), modifier = dim) {
                            ListRow {
                                T(L("Your Chrome"), Modifier.weight(1f), style = Type.body)
                                T(
                                    badge(b.yours), style = Type.footnote.semibold,
                                    color = when (b.yours) {
                                        HerBrowsers.Yours.ON -> p.green
                                        HerBrowsers.Yours.OUTDATED, HerBrowsers.Yours.LOST -> p.orange
                                        else -> p.secondaryLabel
                                    },
                                )
                            }
                            if (b.yours == HerBrowsers.Yours.READY) {
                                ButtonRow(L("Use"), id = "her-browser-use", enabled = on) { write(b.extensionEdits(true)) }
                            } else if (b.yours == HerBrowsers.Yours.ON || b.yours == HerBrowsers.Yours.LOST) {
                                ButtonRow(L("Stop Using"), destructive = true, enabled = on) { write(b.extensionEdits(false)) }
                            }
                        }
                    }
                }
                item(key = "builtin") {
                    Section(L("Built-in Browser"), modifier = dim) {
                        ListRow { T(builtinNote(b, computer), style = Type.body, color = p.secondaryLabel) }
                        if (b.program == null) {
                            val rec = b.installReceived
                            if (installing || rec != null) {
                                ListRow {
                                    ActivityIndicator()
                                    val tot = b.installTotal
                                    T(
                                        when {
                                            rec != null && tot != null && tot > 0 -> L("Installing… %lld / %lld MB", rec / 1_048_576, tot / 1_048_576)
                                            rec != null -> L("Installing… %lld MB", rec / 1_048_576)
                                            else -> L("Installing…")
                                        },
                                        style = Type.body, color = p.secondaryLabel,
                                    )
                                }
                            } else if (canInstall) {
                                ButtonRow(L("Install Browser"), id = "her-browser-install", enabled = on) {
                                    installing = true
                                    scope.launch {
                                        try {
                                            chat.abilities.installBrowser()
                                            load()
                                        } catch (e: CancellationException) {
                                            throw e
                                        } catch (e: Exception) {
                                            failed = e.said()
                                        } finally {
                                            installing = false
                                        }
                                    }
                                }
                            }
                        }
                    }
                }
                item(key = "all-sites") {
                    Section(L("Site Permissions"), allSitesNote(b.allSites), modifier = dim) {
                        PickerRow(
                            L("All Sites"), listOf(HerSiteLevel.ASK, HerSiteLevel.NAVIGATE, HerSiteLevel.ACT).map { it to herSiteLevelName(it) }, b.allSites,
                            id = "her-browser-all-sites", enabled = on,
                        ) { write(HerBrowsers.allSitesEdits(it)) }
                    }
                }
                item(key = "exceptions") {
                    Section(L("Exceptions"), L("Both browsers share these. Addresses on a private network don’t follow All Sites: each asks the first time."), modifier = dim) {
                        if (b.exceptions.isEmpty()) ListRow { T(L("No exceptions yet. “Always allow” in a conversation adds a site here."), style = Type.body, color = p.secondaryLabel) }
                        for ((origin, l) in b.exceptions) {
                            key(origin) {
                                SwipeRow(listOf(SwipeAction(L("Remove"), destructive = true) { write(HerBrowsers.siteEdits(origin, null)) })) {
                                    PickerRow(origin.replace("https://", ""), HerSiteLevel.entries.map { it to herSiteLevelName(it) }, l, enabled = on) {
                                        write(HerBrowsers.siteEdits(origin, it))
                                    }
                                }
                            }
                        }
                        ListRow {
                            Field(
                                site, { site = it }, "example.com", Modifier.weight(1f), style = Type.body, id = "her-browser-site",
                                keyboard = KeyboardType.Uri, corrections = false, done = ::add, enabled = on,
                            )
                            PullDownMenu({ HerSiteLevel.entries.map { l -> MenuItem.Action(herSiteLevelName(l), checked = l == level) { level = l } } }) { open ->
                                T(herSiteLevelName(level), Modifier.tap(enabled = on, onClick = open), style = Type.body, color = if (on) p.accent else p.tertiaryLabel)
                            }
                            val ready = on && site.isNotBlank()
                            T(L("Add"), Modifier.tap(enabled = ready, id = "her-browser-site-add", onClick = ::add), style = Type.body, color = if (ready) p.accent else p.tertiaryLabel)
                        }
                    }
                }
            }
            f != null -> section("failed") { ListRow { T(f, style = Type.body, color = p.secondaryLabel) } }
            else -> section("loading") { ListRow { Box(Modifier.weight(1f), contentAlignment = Alignment.Center) { ActivityIndicator() } } }
        }
        listEnd()
    }
}

private fun badge(y: HerBrowsers.Yours): String = when (y) {
    HerBrowsers.Yours.ON -> L("In use")
    HerBrowsers.Yours.READY -> L("Connected")
    HerBrowsers.Yours.OUTDATED -> L("Needs update")
    HerBrowsers.Yours.OFF, HerBrowsers.Yours.LOST -> L("Not connected")
}

private fun yoursNote(b: HerBrowsers, computer: String): String = when (b.yours) {
    HerBrowsers.Yours.OFF -> L("Let Her open sites that need your sign-ins in your own Chrome, on the %@ Her runs on. It is connected there, by adding the Hermesh extension; here you can see how it stands.", computer)
    HerBrowsers.Yours.READY -> L("The extension is connected, but Her doesn’t use it yet.")
    HerBrowsers.Yours.ON -> L("Her’s tabs go in a “Hermesh” tab group and work in the background. Closing the “debugging” bar at the top of Chrome takes a tab back.")
    HerBrowsers.Yours.LOST -> L("The extension is not connected. Check that Chrome is open on the %@ Her runs on, and that Hermesh is on in its extensions page.", computer)
    HerBrowsers.Yours.OUTDATED -> L("The extension and Hermesh on the %@ Her runs on are not the same version; the older one needs an update.", computer)
}

private fun builtinNote(b: HerBrowsers, computer: String): String {
    val program = b.program ?: return L("There is no Chrome on the %@ Her runs on. Install Google Chrome there, and Her finds it.", computer)
    return if (b.window) L("Her opens pages in her own %@ on the %@ she runs on, without your sign-ins, in a window there.", program, computer)
    else L("Her opens pages in her own %@ on the %@ she runs on, without your sign-ins, with no window.", program, computer)
}

private fun allSitesNote(l: HerSiteLevel): String = when (l) {
    HerSiteLevel.NAVIGATE -> L("Sites open without asking; acting on them asks first")
    HerSiteLevel.ACT -> L("Sites open and are acted on without asking")
    else -> L("Each site asks the first time it’s used")
}
