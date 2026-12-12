package io.hermesh.android.sheets

import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.horizontalScroll
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.LazyListScope
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.focus.FocusRequester
import androidx.compose.ui.geometry.Rect
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.input.nestedscroll.NestedScrollConnection
import androidx.compose.ui.input.nestedscroll.NestedScrollSource
import androidx.compose.ui.input.nestedscroll.nestedScroll
import androidx.compose.ui.layout.boundsInWindow
import androidx.compose.ui.layout.onGloballyPositioned
import androidx.compose.ui.platform.LocalFocusManager
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.text.AnnotatedString
import androidx.compose.ui.text.SpanStyle
import androidx.compose.ui.text.buildAnnotatedString
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.text.withStyle
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import hermesh.session.v1.SessionOuterClass.Session
import hermesh.session.v1.SessionOuterClass.SessionStatus
import io.hermesh.android.AppPrefs
import io.hermesh.android.LocalModel
import io.hermesh.android.Root
import io.hermesh.android.main.SessionDialogs
import io.hermesh.android.main.SessionGitPreviewCard
import io.hermesh.android.main.SessionRowTime
import io.hermesh.android.main.sessionActions
import io.hermesh.android.session.EnvironmentPopover
import io.hermesh.android.session.EnvironmentPopoverRow
import io.hermesh.android.ui.AgentLogo
import io.hermesh.android.ui.BadgeSize
import io.hermesh.android.ui.ButtonLook
import io.hermesh.android.ui.Capsule
import io.hermesh.android.ui.ConfirmAnchor
import io.hermesh.android.ui.ContextMenu
import io.hermesh.android.ui.Divider
import io.hermesh.android.ui.EnvironmentBadge
import io.hermesh.android.ui.Field
import io.hermesh.android.ui.GitGlyph
import io.hermesh.android.ui.GitIcon
import io.hermesh.android.ui.GitPalette
import io.hermesh.android.ui.MenuItem
import io.hermesh.android.ui.PullDownMenu
import io.hermesh.android.ui.SmallButton
import io.hermesh.android.ui.Styled
import io.hermesh.android.ui.Sym
import io.hermesh.android.ui.T
import io.hermesh.android.ui.Type
import io.hermesh.android.ui.Unavailable
import io.hermesh.android.ui.colors
import io.hermesh.android.ui.confirmAnchor
import io.hermesh.android.ui.medium
import io.hermesh.android.ui.monospaced
import io.hermesh.android.ui.semibold
import io.hermesh.android.ui.shimmer
import io.hermesh.android.ui.tap
import io.hermesh.kit.L
import io.hermesh.kit.localizedStandardCompare
import io.hermesh.sessions.GitMark
import io.hermesh.sessions.HER_AGENT
import io.hermesh.sessions.SessionFilter
import io.hermesh.sessions.agentShortTitle
import io.hermesh.sessions.agentTitle
import io.hermesh.sessions.displayTitle
import io.hermesh.sessions.effectiveBranch
import io.hermesh.sessions.gitMark
import io.hermesh.sessions.highlightSegments
import io.hermesh.sessions.isActive
import io.hermesh.sessions.isFailed
import io.hermesh.sessions.needsAttention
import io.hermesh.sessions.searchExcerpt
import io.hermesh.sessions.searchSessions
import io.hermesh.sessions.statusTitle
import org.json.JSONArray

// Search (SearchSheet.swift): as one types, the sessions that match, narrowed by project, agent, status and environment,
// with the matches marked; before typing, the recent searches and the latest sessions.

/** A state filter choice for search. */
enum class SearchState(val symbol: String) {
    WAITING("questionmark.bubble"), RUNNING("bolt"), FAILED("exclamationmark.triangle"), DONE("checkmark.circle");

    val title: String
        get() = when (this) {
            WAITING -> L("Needs You")
            RUNNING -> L("In Progress")
            FAILED -> L("Failed")
            DONE -> L("Done")
        }

    @Composable
    fun color(): Color = when (this) {
        WAITING -> colors.orange
        RUNNING -> colors.green
        FAILED -> colors.red
        DONE -> colors.secondaryLabel
    }

    fun matches(s: Session) = when (this) {
        WAITING -> s.status == SessionStatus.SESSION_STATUS_WAITING_INPUT
        RUNNING -> s.isActive
        FAILED -> s.isFailed
        DONE -> s.status == SessionStatus.SESSION_STATUS_IDLE && !s.isFailed
    }
}

/** The searches made, newest first, kept on this phone. */
object RecentSearches {
    private const val KEY = "recentSearches"

    fun load(): List<String> = AppPrefs.string(KEY)?.let { runCatching { JSONArray(it).let { a -> List(a.length()) { i -> a.getString(i) } } }.getOrNull() } ?: emptyList()

    fun save(list: List<String>) = AppPrefs.set(KEY, JSONArray(list).toString())

    fun add(q: String, list: List<String>, persistent: Boolean = true): List<String> {
        val next = (listOf(q) + list.filter { it != q }).take(8)
        if (persistent) save(next)
        return next
    }
}

private class Facets(
    val projectChoices: List<String>,
    val projectCounts: Map<String, Int>,
    val agentChoices: List<String>,
    val agentCounts: Map<String, Int>,
    val stateCounts: Map<SearchState, Int>,
    val machineCounts: Map<String, Int>,
    val archivedCount: Int,
)

@Composable
fun SearchSheet() {
    val model = LocalModel.current
    val p = colors
    var query by remember { mutableStateOf("") }
    var filter by remember { mutableStateOf(SessionFilter()) }
    var selectedState by remember { mutableStateOf<SearchState?>(null) }
    var recent by remember { mutableStateOf(emptyList<String>()) }
    val focus = remember { FocusRequester() }
    val focusManager = LocalFocusManager.current
    val q = query.trim()
    val hasActiveFilter = filter.any || selectedState != null
    fun remember(q: String) {
        if (q.isNotEmpty()) recent = RecentSearches.add(q, recent, persistent = !model.isDemo)
    }
    fun forget(q: String?) {
        recent = if (q == null) emptyList() else recent.filter { it != q }
        if (!model.isDemo) RecentSearches.save(recent)
    }
    fun reset() {
        filter = SessionFilter()
        selectedState = null
    }
    fun open(s: Session) {
        remember(q)
        if (s.status == SessionStatus.SESSION_STATUS_ARCHIVED && !model.showArchived) model.showArchived = true
        model.sheet = null
        model.open(Root.Session(s.sessionId))
    }
    LaunchedEffect(Unit) {
        if (!model.isDemo) recent = RecentSearches.load()
        runCatching { focus.requestFocus() }
        model.refreshGitStatus()
    }
    // Scrolling the list puts the keyboard away (scrollDismissesKeyboard(.immediately)).
    val dismissKeyboard = remember {
        object : NestedScrollConnection {
            override fun onPreScroll(available: androidx.compose.ui.geometry.Offset, source: NestedScrollSource): androidx.compose.ui.geometry.Offset {
                if (source == NestedScrollSource.UserInput) focusManager.clearFocus()
                return androidx.compose.ui.geometry.Offset.Zero
            }
        }
    }

    Column(Modifier.fillMaxSize().background(p.background)) {
        // The field, searching from the start, and Cancel, which puts the sheet away (searchable's drawer, presented).
        Row(Modifier.fillMaxWidth().padding(start = 16.dp, end = 8.dp, top = 14.dp, bottom = 6.dp), verticalAlignment = Alignment.CenterVertically) {
            Row(
                Modifier.weight(1f).height(40.dp).background(p.tertiaryFill, Capsule).padding(horizontal = 12.dp),
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(7.dp),
            ) {
                Sym("magnifyingglass", 17.dp, color = p.secondaryLabel)
                Styled(Type.body, p.label) {
                    Field(query, { query = it }, L("Search sessions"), Modifier.weight(1f), id = "search-field", corrections = false, focus = focus, done = { remember(q) })
                }
                if (query.isNotEmpty()) {
                    Box(Modifier.size(24.dp).tap(id = "search-field-clear", label = L("Clear")) { query = "" }, contentAlignment = Alignment.Center) {
                        Sym("xmark.circle.fill", 17.dp, color = p.tertiaryLabel)
                    }
                }
            }
            T(L("Cancel"), Modifier.tap(id = "search-cancel") { model.sheet = null }.padding(horizontal = 10.dp, vertical = 8.dp), style = Type.body, color = p.accent)
        }
        val f = facets(model.sessions, model.projects.map { it.projectId }, filter, model)
        FilterBar(f, filter, { filter = it }, selectedState, { selectedState = it }, hasActiveFilter, ::reset)
        Divider()
        LazyColumn(Modifier.fillMaxSize().nestedScroll(dismissKeyboard).testTag("session-search"), contentPadding = PaddingValues(bottom = 24.dp)) {
            if (q.isEmpty() && !hasActiveFilter) {
                initialContent(recent, { query = it }, ::forget, model.sessions, model::searchText, ::open)
            } else {
                val found = searchSessions(model.sessions, q, filter, model::searchText).filter { selectedState?.matches(it) ?: true }
                val hiddenArchived = if (filter.archived) 0 else searchSessions(
                    model.sessions.filter { it.status == SessionStatus.SESSION_STATUS_ARCHIVED },
                    q,
                    SessionFilter(filter.grant, filter.project, filter.agent, filter.machine, archived = true),
                    model::searchText,
                ).count { selectedState?.matches(it) ?: true }
                results(q, found, hiddenArchived, filter.archived, hasActiveFilter, { filter = filter.copy(archived = true) }, ::reset, ::open)
            }
        }
    }
}

private fun facets(sessions: List<Session>, projects: List<String>, filter: SessionFilter, model: io.hermesh.android.AppModel): Facets {
    val proj = HashMap<String, Int>()
    val ag = HashMap<String, Int>()
    val st = HashMap<SearchState, Int>()
    val mach = HashMap<String, Int>()
    var arch = 0
    for (s in sessions) {
        if (s.status == SessionStatus.SESSION_STATUS_ARCHIVED) {
            arch++
            if (!filter.archived) continue
        }
        if (s.projectId.isNotEmpty()) proj[s.projectId] = (proj[s.projectId] ?: 0) + 1
        if (s.agent.isNotEmpty()) ag[s.agent] = (ag[s.agent] ?: 0) + 1
        if (s.machineId.isNotEmpty()) mach[s.machineId] = (mach[s.machineId] ?: 0) + 1
        for (t in SearchState.entries) if (t.matches(s)) st[t] = (st[t] ?: 0) + 1
    }
    val projSet = proj.keys + projects.filter { it.isNotEmpty() } + listOfNotNull(filter.project.ifEmpty { null })
    val agSet = ag.keys + listOfNotNull(filter.agent.ifEmpty { null })
    return Facets(
        projSet.toSet().sortedWith { a, b -> localizedStandardCompare(a, b) },
        proj,
        agSet.toSet().sortedWith { a, b ->
            if ((a == HER_AGENT) != (b == HER_AGENT)) (if (a == HER_AGENT) -1 else 1) else localizedStandardCompare(agentTitle(a), agentTitle(b))
        },
        ag,
        st,
        mach,
        arch,
    )
}

@Composable
private fun FilterBar(
    f: Facets,
    filter: SessionFilter,
    setFilter: (SessionFilter) -> Unit,
    state: SearchState?,
    setState: (SearchState?) -> Unit,
    hasActiveFilter: Boolean,
    reset: () -> Unit,
) {
    val model = LocalModel.current
    val p = colors
    Row(
        Modifier.fillMaxWidth().horizontalScroll(rememberScrollState()).padding(horizontal = 16.dp, vertical = 8.dp),
        horizontalArrangement = Arrangement.spacedBy(7.dp),
        verticalAlignment = Alignment.CenterVertically,
    ) {
        if (f.projectChoices.isNotEmpty()) {
            val active = filter.project.isNotEmpty()
            PullDownMenu({
                listOf<MenuItem>(MenuItem.Action(L("All"), checked = !active) { setFilter(filter.copy(project = "")) }, MenuItem.Divider) +
                    f.projectChoices.map { proj ->
                        MenuItem.Action("$proj (${f.projectCounts[proj] ?: 0})", checked = filter.project == proj, id = "search-project-$proj") {
                            setFilter(filter.copy(project = if (filter.project == proj) "" else proj))
                        }
                    }
            }) { open -> FilterChip(if (active) filter.project else L("Project"), active, chevron = true, id = "search-filter-project", onClick = open) }
        }
        if (f.agentChoices.isNotEmpty()) {
            val active = filter.agent.isNotEmpty()
            PullDownMenu({
                listOf<MenuItem>(MenuItem.Action(L("All"), checked = !active) { setFilter(filter.copy(agent = "")) }, MenuItem.Divider) +
                    f.agentChoices.map { agent ->
                        MenuItem.Action("${agentTitle(agent)} (${f.agentCounts[agent] ?: 0})", checked = filter.agent == agent, id = "search-agent-$agent") {
                            setFilter(filter.copy(agent = if (filter.agent == agent) "" else agent))
                        }
                    }
            }) { open -> FilterChip(if (active) agentShortTitle(filter.agent) else L("Agent"), active, chevron = true, id = "search-filter-agent", onClick = open) }
        }
        PullDownMenu({
            listOf<MenuItem>(MenuItem.Action(L("All"), checked = state == null) { setState(null) }, MenuItem.Divider) +
                SearchState.entries.map { t ->
                    MenuItem.Action("${t.title} (${f.stateCounts[t] ?: 0})", if (state == t) null else t.symbol, checked = state == t, id = "search-state-${t.name.lowercase()}") {
                        setState(if (state == t) null else t)
                    }
                }
        }) { open -> FilterChip(state?.title ?: L("Status"), state != null, chevron = true, dot = state?.color(), id = "search-filter-status", onClick = open) }
        if (model.machines.size > 1 || filter.machine.isNotEmpty()) EnvironmentChip(f, filter, setFilter)
        val archivedTitle = if (f.archivedCount > 0 && !filter.archived) L("Include Archived (%lld)", f.archivedCount) else L("Include archived")
        FilterChip(archivedTitle, filter.archived, chevron = false, symbol = "archivebox", id = "search-filter-archived") { setFilter(filter.copy(archived = !filter.archived)) }
        if (hasActiveFilter) {
            T(
                L("Reset"),
                Modifier.height(30.dp).tap(id = "search-filter-reset", onClick = reset).padding(horizontal = 6.dp).padding(top = 5.dp),
                style = Type.subheadline.medium,
                color = p.accent,
            )
        }
    }
}

@Composable
private fun FilterChip(title: String, active: Boolean, chevron: Boolean, symbol: String? = null, dot: Color? = null, id: String, onClick: () -> Unit) {
    val p = colors
    val dark = p.dark
    val fg = if (active) (if (dark) Color(0.56f, 0.64f, 1f) else Color(0.18f, 0.29f, 0.90f)) else p.label
    val bg = if (active) p.accent.copy(alpha = if (dark) 0.20f else 0.12f) else p.tertiaryFill
    val border = if (active) p.accent.copy(alpha = if (dark) 0.34f else 0.24f) else Color.Transparent
    Row(
        Modifier.height(30.dp).background(bg, Capsule).border(0.75.dp, border, Capsule).tap(id = id, label = title, onClick = onClick).padding(horizontal = 11.dp),
        horizontalArrangement = Arrangement.spacedBy(5.dp),
        verticalAlignment = Alignment.CenterVertically,
    ) {
        if (dot != null) Box(Modifier.size(6.5.dp).background(dot, CircleShape))
        else if (symbol != null) Sym(symbol, 12.dp, color = fg)
        T(title, style = if (active) Type.footnote.semibold else Type.footnote.medium, color = fg, maxLines = 1)
        if (chevron) Sym("chevron.down", 9.5.dp, color = fg.copy(alpha = 0.65f))
    }
}

@Composable
private fun EnvironmentChip(f: Facets, filter: SessionFilter, setFilter: (SessionFilter) -> Unit) {
    val model = LocalModel.current
    val p = colors
    val active = filter.machine.isNotEmpty()
    val machine = if (active) model.machines.firstOrNull { it.machineId == filter.machine } else null
    var picking by remember { mutableStateOf(false) }
    var anchor by remember { mutableStateOf(Rect.Zero) }
    val fg = if (active) p.accent else p.label
    Row(
        Modifier.onGloballyPositioned { anchor = it.boundsInWindow() }
            .background(if (active) p.accent.copy(alpha = 0.14f) else p.tertiaryFill, Capsule)
            .tap(id = "search-filter-machine") { picking = true }
            .padding(horizontal = 11.dp, vertical = 6.dp),
        horizontalArrangement = Arrangement.spacedBy(5.dp),
        verticalAlignment = Alignment.CenterVertically,
    ) {
        if (machine != null) EnvironmentBadge(machine, BadgeSize.SM, tiled = false, showDot = false)
        T(if (active) model.machineName(filter.machine) else L("Environment"), style = if (active) Type.footnote.semibold else Type.footnote.medium, color = fg, maxLines = 1)
        Sym("chevron.down", 9.dp, color = fg.copy(alpha = 0.65f))
    }
    if (picking) {
        EnvironmentPopover(anchor, { picking = false }) {
            Row(
                Modifier.fillMaxWidth().heightIn(min = 38.dp).tap(id = "search-machine-all") {
                    setFilter(filter.copy(machine = ""))
                    picking = false
                }.padding(horizontal = 14.dp),
                horizontalArrangement = Arrangement.spacedBy(10.dp),
                verticalAlignment = Alignment.CenterVertically,
            ) {
                Box(Modifier.width(14.dp)) { if (!active) Sym("checkmark", 12.dp, color = p.accent) }
                T(L("All"), style = Type.subheadline)
            }
            Divider(Modifier.padding(vertical = 4.dp))
            for (m in model.machines) {
                EnvironmentPopoverRow(m, filter.machine == m.machineId, "search-machine-${m.machineId}", trailingCount = f.machineCounts[m.machineId] ?: 0) {
                    setFilter(filter.copy(machine = if (filter.machine == m.machineId) "" else m.machineId))
                    picking = false
                }
            }
        }
    }
}

private fun LazyListScope.sectionHeader(key: String, title: String, trailing: (@Composable () -> Unit)? = null) {
    item(key = key) {
        Row(Modifier.fillMaxWidth().padding(start = 16.dp, end = 16.dp, top = 14.dp, bottom = 6.dp), verticalAlignment = Alignment.CenterVertically) {
            T(title, Modifier.weight(1f), style = Type.footnote.semibold, color = colors.secondaryLabel)
            trailing?.invoke()
        }
    }
}

private fun LazyListScope.initialContent(
    recent: List<String>,
    pick: (String) -> Unit,
    forget: (String?) -> Unit,
    sessions: List<Session>,
    text: (Session) -> String,
    open: (Session) -> Unit,
) {
    if (recent.isNotEmpty()) {
        sectionHeader("recent-searches", L("Recent Searches")) {
            T(L("Clear"), Modifier.tap(id = "clear-recent") { forget(null) }, style = Type.subheadline, color = colors.accent)
        }
        item(key = "recent-chips") {
            Row(Modifier.fillMaxWidth().horizontalScroll(rememberScrollState()).padding(horizontal = 16.dp, vertical = 4.dp), horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                for (r in recent) {
                    ContextMenu({ listOf(MenuItem.Action(L("Delete"), "trash", destructive = true) { forget(r) }) }, onTap = { pick(r) }) {
                        Row(
                            Modifier.background(colors.tertiaryFill, Capsule).padding(horizontal = 11.dp, vertical = 6.dp),
                            horizontalArrangement = Arrangement.spacedBy(5.dp),
                            verticalAlignment = Alignment.CenterVertically,
                        ) {
                            Sym("clock.arrow.circlepath", 11.dp, color = colors.secondaryLabel)
                            T(r, style = Type.subheadline, color = colors.label, maxLines = 1)
                        }
                    }
                }
            }
        }
    }
    val latest = searchSessions(sessions, "", SessionFilter(), text).take(12)
    if (latest.isNotEmpty()) {
        sectionHeader("recent", L("Recent"))
        item(key = "inspect-recent") {
            val model = LocalModel.current
            val ids = latest.take(8).map { it.sessionId }
            LaunchedEffect(ids) { model.inspectSessionsGit(ids) }
        }
        items(latest, key = { "s:" + it.sessionId }) { s -> SearchSessionRow(s, "") { open(s) } }
    }
}

private fun LazyListScope.results(
    q: String,
    found: List<Session>,
    hiddenArchived: Int,
    archivedIncluded: Boolean,
    hasActiveFilter: Boolean,
    includeArchived: () -> Unit,
    reset: () -> Unit,
    open: (Session) -> Unit,
) {
    item(key = "inspect-found") {
        val model = LocalModel.current
        val ids = found.take(8).map { it.sessionId }
        LaunchedEffect(ids) { model.inspectSessionsGit(ids) }
    }
    if (found.isEmpty()) {
        item(key = "no-results") {
            Column(Modifier.fillMaxWidth().padding(top = 40.dp, bottom = 16.dp).testTag("no-results"), horizontalAlignment = Alignment.CenterHorizontally, verticalArrangement = Arrangement.spacedBy(12.dp)) {
                if (q.isEmpty()) {
                    Unavailable("magnifyingglass", L("No Matching Tasks"), L("Try adjusting or clearing your filters."))
                } else {
                    Unavailable("magnifyingglass", L("No Results for “%@”", q), L("Check the spelling or try a new search."))
                }
                Row(horizontalArrangement = Arrangement.spacedBy(10.dp)) {
                    if (!archivedIncluded) {
                        SmallButton(
                            if (hiddenArchived > 0) L("Include Archived (%lld)", hiddenArchived) else L("Include archived"),
                            look = ButtonLook.PROMINENT, symbol = "archivebox", id = "empty-include-archived", onClick = includeArchived,
                        )
                    }
                    if (hasActiveFilter) SmallButton(L("Reset"), id = "empty-reset-filters", onClick = reset)
                }
            }
        }
        return
    }
    sectionHeader("results", L("%lld results", found.size))
    items(found, key = { "s:" + it.sessionId }) { s -> SearchSessionRow(s, q) { open(s) } }
    if (!archivedIncluded && hiddenArchived > 0) {
        item(key = "show-archived") {
            Row(
                Modifier.fillMaxWidth().tap(id = "show-archived-matches", onClick = includeArchived).padding(horizontal = 16.dp, vertical = 10.dp),
                horizontalArrangement = Arrangement.spacedBy(8.dp),
                verticalAlignment = Alignment.CenterVertically,
            ) {
                Sym("archivebox", 13.dp, color = colors.secondaryLabel)
                T(L("Show %lld archived matches", hiddenArchived), style = Type.footnote.medium, color = colors.accent)
            }
        }
    }
}

@Composable
private fun SearchSessionRow(session: Session, query: String, onOpen: () -> Unit) {
    val model = LocalModel.current
    val p = colors
    val dark = p.dark
    var renaming by remember { mutableStateOf(false) }
    var archiving by remember { mutableStateOf(false) }
    var deleting by remember { mutableStateOf(false) }
    var pressed by remember { mutableStateOf(false) }
    val anchor = remember { ConfirmAnchor() }
    val running = session.isActive && !session.needsAttention
    val archived = session.status == SessionStatus.SESSION_STATUS_ARCHIVED
    val sender = model.senderLine(session)
    val subtitle = if (model.machines.size > 1 && session.machineId.isNotEmpty()) "$sender · ${model.machineName(session.machineId)}" else sender
    val branch = session.effectiveBranch
    val branchMatched = query.isNotEmpty() && branch.isNotEmpty() && highlightSegments(branch, query).any { it.highlighted }
    val titleMatched = query.isNotEmpty() && highlightSegments(session.displayTitle, query).any { it.highlighted }
    val excerpt = session.searchExcerpt
    val excerptMatched = query.isNotEmpty() && excerpt != null && highlightSegments(excerpt.text, query).any { it.highlighted }
    Column {
        ContextMenu(
            {
                listOf<MenuItem>(MenuItem.Action(L("Open"), "arrow.up.right", action = onOpen), MenuItem.Divider) +
                    sessionActions(model, session, false, rename = { renaming = true }, archive = { archiving = true }, delete = { deleting = true })
            },
            Modifier.fillMaxWidth().confirmAnchor(anchor).background(if (pressed) p.secondaryFill else Color.Transparent),
            onTap = onOpen,
            onPress = { pressed = it },
            preview = { SessionGitPreviewCard(session, sender, showExcerpt = true) },
        ) {
            Row(
                Modifier.fillMaxWidth().heightIn(min = 52.dp).padding(horizontal = 16.dp, vertical = 10.dp).testTag("session-${session.displayTitle}"),
                horizontalArrangement = Arrangement.spacedBy(12.dp),
                verticalAlignment = Alignment.Top,
            ) {
                Box(Modifier.padding(top = 1.dp).width(26.dp).height(22.dp), contentAlignment = Alignment.Center) { AgentLogo(session.agent, 22.dp, running = running) }
                Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(3.dp)) {
                    Row(horizontalArrangement = Arrangement.spacedBy(6.dp), verticalAlignment = Alignment.CenterVertically) {
                        if (query.isEmpty() && (running || session.titleGenerating)) {
                            T(session.displayTitle, Modifier.weight(1f).shimmer(true), style = Type.body, color = if (archived) p.secondaryLabel else p.label, maxLines = 1)
                        } else {
                            T(highlighted(session.displayTitle, query, archived), Modifier.weight(1f), style = Type.body, maxLines = 1)
                        }
                        StatusBadge(session, running, dark)
                        session.gitMark?.let { mark ->
                            val color = when (mark) {
                                GitMark.Pushed -> GitPalette.pushed(dark)
                                GitMark.Draft -> p.secondaryLabel
                                GitMark.Merged -> GitPalette.merged(dark)
                            }
                            GitIcon(if (mark == GitMark.Merged) GitGlyph.MERGED else GitGlyph.PUSHED, color.copy(alpha = if (archived) 0.55f else 0.80f), 14.5.dp)
                        }
                    }
                    Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                        T(highlighted(subtitle, query, true), Modifier.weight(1f), style = Type.footnote, maxLines = 1)
                        SessionRowTime(session)
                    }
                    if (branchMatched) {
                        Row(Modifier.padding(top = 1.dp), horizontalArrangement = Arrangement.spacedBy(5.dp), verticalAlignment = Alignment.CenterVertically) {
                            GitIcon(GitGlyph.BRANCH, p.tertiaryLabel, 11.5.dp, 1.25f)
                            T(highlighted(branch, query, true), style = Type.caption.monospaced.copy(fontSize = 11.5.sp), maxLines = 1, overflow = TextOverflow.MiddleEllipsis)
                        }
                    } else if (excerpt != null && ((excerptMatched && !titleMatched) || (query.isEmpty() && session.needsAttention))) {
                        T(highlighted(excerpt.text, query, true), Modifier.padding(top = 1.dp), style = Type.caption, maxLines = 1)
                    }
                }
            }
        }
        Divider(inset = 54.dp)
    }
    SessionDialogs(session, renaming, { renaming = false }, archiving, { archiving = false }, deleting, { deleting = false }, anchor)
}

@Composable
private fun StatusBadge(s: Session, running: Boolean, dark: Boolean) {
    val p = colors
    when {
        s.status == SessionStatus.SESSION_STATUS_WAITING_INPUT -> Pill(L("Needs You"), p.orange, p.orange.copy(alpha = if (dark) 0.16f else 0.12f))
        s.isFailed -> Pill(if (s.status == SessionStatus.SESSION_STATUS_CRASHED) statusTitle(SessionStatus.SESSION_STATUS_CRASHED) else L("Failed"), p.red, p.red.copy(alpha = if (dark) 0.16f else 0.12f))
        running -> {
            val green = if (dark) Color(0.25f, 0.81f, 0.53f) else Color(0.09f, 0.57f, 0.31f)
            Pill(L("In Progress"), green, green.copy(alpha = if (dark) 0.16f else 0.12f))
        }
        s.status == SessionStatus.SESSION_STATUS_ARCHIVED -> Pill(statusTitle(SessionStatus.SESSION_STATUS_ARCHIVED), p.secondaryLabel, p.tertiaryFill)
    }
}

@Composable
private fun Pill(text: String, fg: Color, bg: Color) {
    T(
        text,
        Modifier.background(bg, Capsule).padding(horizontal = 6.5.dp, vertical = 2.dp),
        style = Type.caption2.copy(fontSize = 11.sp, fontWeight = FontWeight.SemiBold),
        color = fg,
        maxLines = 1,
    )
}

/** The text with what matches the query marked: tinted, on a tint, in bold. */
@Composable
private fun highlighted(text: String, query: String, secondary: Boolean): AnnotatedString {
    val p = colors
    val dark = p.dark
    val base = if (secondary) p.secondaryLabel else p.label
    val markFg = if (dark) Color(0.77f, 0.82f, 1f) else Color(0.14f, 0.25f, 0.83f)
    val markBg = p.accent.copy(alpha = if (dark) 0.28f else 0.15f)
    return buildAnnotatedString {
        for (seg in highlightSegments(text, query)) {
            withStyle(if (seg.highlighted) SpanStyle(color = markFg, background = markBg, fontWeight = FontWeight.Bold) else SpanStyle(color = base)) { append(seg.text) }
        }
    }
}
