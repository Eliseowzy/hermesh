package io.hermesh.android.main

import androidx.compose.animation.core.animateFloatAsState
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.WindowInsets
import androidx.compose.foundation.layout.asPaddingValues
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.navigationBars
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.statusBarsPadding
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.layout.widthIn
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.LazyListScope
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.lazy.rememberLazyListState
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateMapOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.drawBehind
import androidx.compose.ui.draw.drawWithContent
import androidx.compose.ui.draw.rotate
import androidx.compose.ui.geometry.CornerRadius
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.geometry.Size
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.drawscope.Stroke
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.heading
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.semantics.stateDescription
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import hermesh.session.v1.SessionOuterClass.SessionStatus
import io.hermesh.android.AppModel
import io.hermesh.android.LocalModel
import io.hermesh.android.Root
import io.hermesh.android.SessionDropHighlight
import io.hermesh.android.SheetKind
import io.hermesh.android.sharedWithCount
import io.hermesh.android.ui.AccountPicture
import io.hermesh.android.ui.Alert
import io.hermesh.android.ui.AlertButton
import io.hermesh.android.ui.BadgeSize
import io.hermesh.android.ui.Capsule
import io.hermesh.android.ui.ConfirmAnchor
import io.hermesh.android.ui.ContextMenu
import io.hermesh.android.ui.EnvironmentBadge
import io.hermesh.android.ui.Field
import io.hermesh.android.ui.GitGlyph
import io.hermesh.android.ui.GitIcon
import io.hermesh.android.ui.GitPalette
import io.hermesh.android.ui.InlineLoader
import io.hermesh.android.ui.MenuItem
import io.hermesh.android.ui.PullDownMenu
import io.hermesh.android.ui.Rounded
import io.hermesh.android.ui.RunningWaveDots
import io.hermesh.android.ui.Sym
import io.hermesh.android.ui.T
import io.hermesh.android.ui.Type
import io.hermesh.android.ui.Wordmark
import io.hermesh.android.ui.colors
import io.hermesh.android.ui.confirmAnchor
import io.hermesh.android.ui.glass
import io.hermesh.android.ui.medium
import io.hermesh.android.ui.menuGroups
import io.hermesh.android.ui.pickerItems
import io.hermesh.android.ui.semibold
import io.hermesh.android.ui.shimmer
import io.hermesh.android.ui.tap
import io.hermesh.her.herEnvironments
import io.hermesh.her.herUnread
import io.hermesh.kit.L
import io.hermesh.kit.localizedStandardCompare
import io.hermesh.sessions.ContinueOnDisabledReason
import io.hermesh.sessions.ContinueOnMenuState
import io.hermesh.sessions.GitMark
import io.hermesh.sessions.HER_AGENT
import io.hermesh.sessions.HER_SECTION
import io.hermesh.sessions.MachineDeviceKind
import io.hermesh.sessions.SCRATCH_PROJECT
import io.hermesh.sessions.SECTION_EXPAND_STEP
import io.hermesh.sessions.SECTION_INITIAL_LIMIT
import io.hermesh.sessions.SectionSlice
import io.hermesh.sessions.Session
import io.hermesh.sessions.SessionBucket
import io.hermesh.sessions.SessionGrouping
import io.hermesh.sessions.SessionSection
import io.hermesh.sessions.SessionSort
import io.hermesh.sessions.TreeMark
import io.hermesh.sessions.agentTitle
import io.hermesh.sessions.displayTitle
import io.hermesh.sessions.evaluateContinueOnMenu
import io.hermesh.sessions.gitMark
import io.hermesh.sessions.herChildren
import io.hermesh.sessions.isActive
import io.hermesh.sessions.isArchivable
import io.hermesh.sessions.isChannelPlace
import io.hermesh.sessions.isFailed
import io.hermesh.sessions.isHerConversation
import io.hermesh.sessions.isQueuePaused
import io.hermesh.sessions.listTime
import io.hermesh.sessions.machineDeviceKind
import io.hermesh.sessions.needsAttention
import io.hermesh.sessions.sectionNewTarget
import io.hermesh.sessions.sessionSections
import io.hermesh.sessions.sliceChildren
import io.hermesh.sessions.sliceSectionSessions
import io.hermesh.sessions.statusTitle
import io.hermesh.sessions.teamState
import io.hermesh.sessions.treeMark
import io.hermesh.sessions.treeStatus
import io.hermesh.sessions.turnStartedDate
import io.hermesh.sessions.updatedDate
import kotlinx.coroutines.launch
import java.time.Duration
import java.time.Instant
import java.time.ZoneId

// The side menu (DrawerView.swift, docs/her-team.md §16), as the Mac's sidebar: search at the top, Her and the
// overview, then every session as the view lays them out (grouped, each group collapsible, the view menu by the
// heading), and at the bottom the account, its picture alone. A row opens its session; long-press it to rename,
// archive or delete it.

/** The menu's buttons: the bar's, and the smallest target there is. */
private val BUTTON = 44.dp

@Composable
fun DrawerView() {
    val model = LocalModel.current
    Box(Modifier.fillMaxSize().testTag("drawer")) {
        Column(Modifier.fillMaxSize().statusBarsPadding()) {
            // The top stays: search and the menu's own button whatever the list's length.
            Row(Modifier.fillMaxWidth().heightIn(min = BUTTON).padding(start = 24.dp, end = 16.dp, top = 8.dp, bottom = 14.dp), verticalAlignment = Alignment.CenterVertically) {
                Wordmark()
                Spacer(Modifier.weight(1f))
                Box(Modifier.size(BUTTON).glass(CircleShape).tap(id = "search", label = L("Search")) { model.sheet = SheetKind.Search }, contentAlignment = Alignment.Center) {
                    Sym("magnifyingglass", 19.dp, color = colors.label)
                }
            }
            val bottom = WindowInsets.navigationBars.asPaddingValues().calculateBottomPadding()
            val list = rememberLazyListState()
            SessionDragHost(list) { drag ->
                LazyColumn(Modifier.fillMaxWidth().weight(1f).then(drag), state = list) {
                    item(key = "new") { NewSessionPlace() }
                    item(key = "her") { HerPlace() }
                    item(key = "overview") { OverviewPlace() }
                    item(key = "sessions-heading") { SessionsHeading() }
                    menuSessions(model)
                    // Room under the floating account button.
                    item(key = "foot") { Spacer(Modifier.height(90.dp + bottom)) }
                }
            }
        }
        Box(Modifier.align(Alignment.BottomStart).padding(start = 16.dp, bottom = 8.dp + WindowInsets.navigationBars.asPaddingValues().calculateBottomPadding())) {
            AccountMenuButton()
        }
    }
}

/** A place of the menu (New, Her, the overview): highlighted while it is the page in view. */
@Composable
private fun Place(symbol: String, title: String, selected: Boolean, id: String, label: String = title, trailing: @Composable () -> Unit = {}, onClick: () -> Unit) {
    Row(
        Modifier.padding(horizontal = 10.dp).fillMaxWidth().height(48.dp)
            .background(if (selected) colors.secondaryFill else Color.Transparent, Capsule)
            .tap(id = id, label = label, pressedAlpha = 0.6f, onClick = onClick).padding(horizontal = 16.dp),
        horizontalArrangement = Arrangement.spacedBy(12.dp),
        verticalAlignment = Alignment.CenterVertically,
    ) {
        Box(Modifier.width(28.dp), contentAlignment = Alignment.Center) { Sym(symbol, 20.dp, color = colors.label) }
        T(title, Modifier.weight(1f), style = Type.body)
        trailing()
    }
}

@Composable
private fun NewSessionPlace() {
    val model = LocalModel.current
    Place("plus", L("New"), model.root is Root.NewSession && model.path.isEmpty(), "new-session-place") { model.open(Root.NewSession()) }
}

/** Her, first, as on the Mac: a dot while what she sent is unread, and "Not on" while she runs nowhere. */
@Composable
private fun HerPlace() {
    val model = LocalModel.current
    val unread = herUnread(model.machines)
    val off = herEnvironments(model.machines).isEmpty()
    val label = if (off) L("Her, not on") else if (unread > 0) L("Her, %lld unread", unread) else L("Her")
    Place("hermesh.cat", L("Her"), model.root == Root.Her && model.path.isEmpty(), "her-place", label, trailing = {
        if (off) T(L("Not on"), style = Type.footnote, color = colors.secondaryLabel)
        else if (unread > 0) Box(Modifier.size(9.dp).background(colors.accent, CircleShape))
    }) { model.open(Root.Her) }
}

/** The overview: an orange dot while something needs the owner. No numbers. */
@Composable
private fun OverviewPlace() {
    val model = LocalModel.current
    val team = teamState(model.sessions, model.pairings.size)
    val waits = team.waiting.isNotEmpty() || team.requests > 0
    val label = listOf(
        L("Overview"),
        if (waits) L("%lld need you", team.waiting.size + team.requests) else "",
        if (team.running.isEmpty()) "" else L("%lld working", team.running.size),
    ).filter { it.isNotEmpty() }.joinToString(", ")
    Place(OVERVIEW_SYMBOL, L("Overview"), model.root == Root.Overview && model.path.isEmpty(), "overview-place", label, trailing = {
        if (waits) Box(Modifier.size(9.dp).background(colors.orange, CircleShape))
    }) { model.open(Root.Overview) }
}

const val OVERVIEW_SYMBOL = "gauge.with.dots.needle.bottom.50percent"

/** "Sessions", and the view menu at its end. */
@Composable
private fun SessionsHeading() {
    Row(Modifier.fillMaxWidth().heightIn(min = BUTTON).padding(start = 26.dp, end = 14.dp), verticalAlignment = Alignment.CenterVertically) {
        T(L("Sessions"), Modifier.weight(1f), style = Type.footnote.medium, color = colors.secondaryLabel)
        Box(Modifier.size(BUTTON), contentAlignment = Alignment.Center) { ViewMenu() }
    }
}

/** The account menu at the menu's foot: pairing actions as on the Mac, and Settings. */
@Composable
fun AccountMenuButton(id: String = "account") {
    val model = LocalModel.current
    val s = model.status
    val account = s.hosted && s.account.isNotEmpty()
    val who = if (account) s.account else if (s.hosted) L("Hermesh service") else L("Your own server")
    val state = if (s.relayConnected) L("Connected") else L("Not connected")
    PullDownMenu({
        newMenuItems(model) + MenuItem.Divider + MenuItem.Action(L("Settings"), "gearshape", "$who · $state", id = "account-settings-open") { model.accountPresented = true }
    }) { open ->
        Box(
            Modifier.size(52.dp).glass(CircleShape).tap(id = id, label = L("Account and devices"), onClick = open),
            contentAlignment = Alignment.Center,
        ) { AccountPicture(s, Modifier.size(44.dp)) }
    }
}

/** Connect an agent, add an environment, or scan or enter a pairing code: the overview's + and the account menu. */
fun newMenuItems(model: AppModel): List<MenuItem> = listOf(
    MenuItem.Action(L("Connect an Agent…"), "link") { model.sheet = SheetKind.ConnectAgent() },
    MenuItem.Action(L("Add Environment…"), "desktopcomputer") { model.sheet = SheetKind.AddMachine },
    MenuItem.Action(L("Scan a Code…"), "qrcode.viewfinder") { model.sheet = SheetKind.Scan },
    MenuItem.Action(L("Enter a Pairing Code…"), "number") { model.sheet = SheetKind.EnterCode },
)

/** The list's view menu: Group, Sort and Show, each a submenu saying what it is set to. */
@Composable
fun ViewMenu(metadata: Boolean? = null, setMetadata: ((Boolean) -> Unit)? = null, inBar: Boolean = false) {
    val model = LocalModel.current
    PullDownMenu({
        val v = model.listView
        val shownMetadata = metadata ?: v.metadata
        val show = when {
            shownMetadata && v.nest -> L("Metadata, nested")
            shownMetadata -> L("Metadata")
            v.nest -> L("Nested")
            else -> L("Title Only")
        }
        listOf(
            MenuItem.Sub(
                L("Group"),
                pickerItems(null, SessionGrouping.entries.map { it to groupName(it) }, v.group) { model.listView = model.listView.copy(group = it) },
                subtitle = groupName(v.group),
            ),
            MenuItem.Sub(
                L("Sort"),
                pickerItems(
                    L("Sort By"),
                    listOf(SessionSort.Default to L("Default (In Progress by Created)"), SessionSort.Created to L("Created"), SessionSort.Updated to L("Last Active")),
                    v.sort,
                ) { model.listView = model.listView.copy(sort = it) } + MenuItem.Divider +
                    pickerItems(L("Order"), listOf(true to L("Newest First"), false to L("Oldest First")), v.newestFirst) { model.listView = model.listView.copy(newestFirst = it) } +
                    (if (model.hasCustomSessionOrder) listOf(MenuItem.Divider, MenuItem.Action(L("Reset Custom Order")) { model.resetCustomSessionOrder() }) else emptyList()),
                subtitle = if (v.newestFirst) L("Newest First") else L("Oldest First"),
            ),
            MenuItem.Sub(
                L("Show"),
                listOf(
                    MenuItem.Action(L("Metadata"), checked = shownMetadata) {
                        if (setMetadata != null) setMetadata(!shownMetadata) else model.listView = model.listView.copy(metadata = !v.metadata)
                    },
                    MenuItem.Action(L("Nest subtasks"), checked = v.nest) { model.listView = model.listView.copy(nest = !v.nest) },
                ),
                subtitle = show,
            ),
        )
    }) { open ->
        // The menu's own glass, as Search beside it: a size smaller in the menu, a bar button's in a bar.
        Box(Modifier.size(if (inBar) 44.dp else 36.dp).glass(CircleShape).tap(id = "view-options", label = L("View Options"), onClick = open), contentAlignment = Alignment.Center) {
            Sym("arrow.up.arrow.down", if (inBar) 19.dp else 15.dp, color = colors.label)
        }
    }
}

private fun groupName(g: SessionGrouping) = when (g) {
    SessionGrouping.Status -> L("By Status")
    SessionGrouping.Date -> L("By Date")
    SessionGrouping.Project -> L("By Project")
    SessionGrouping.Agent -> L("By Agent")
    SessionGrouping.Machine -> L("By Machine")
}

// The sessions

/** One row of a section: a session (twist: a tree's toggle, shut or open), a child of one, or a tree's "Show more". */
private sealed class SectionRow(val key: String) {
    class Top(val session: Session, val twistShut: Boolean?, val mark: TreeMark?) : SectionRow(session.sessionId)
    class Child(val session: Session, val first: Boolean, val last: Boolean) : SectionRow(session.sessionId)
    class MoreKids(val parent: String, val hidden: Int) : SectionRow("more-kids-$parent")
}

/** What the menu keeps while it shows: the sections opened past their first rows, and the trees opened in full. */
private class MenuState {
    var expandedGroup by mutableStateOf<SessionGrouping?>(null)
    val expandedLimits = mutableStateMapOf<String, Int>()
    val expandedTrees = mutableStateMapOf<String, Boolean>()
}

private val menuState = MenuState()

/**
 * Every session, as the view lays them out: by status, In Progress stays while nothing runs, saying so; with no
 * session at all, what will show here. Older ones load as the end comes into view; archived ones on request.
 */
fun LazyListScope.menuSessions(model: AppModel, isHub: Boolean = false, machineFilter: String? = null, metadataOverride: Boolean? = null) {
    val st = menuState
    val machines = model.machines.sortedWith { a, b ->
        if (a.local != b.local) (if (a.local) -1 else 1) else localizedStandardCompare(a.machineName, b.machineName)
    }.map { it.machineId }
    val filteredMachines = machineFilter?.let { listOf(it) } ?: machines
    val zone = ZoneId.systemDefault()
    val dayMidpoint = model.now.atZone(zone).toLocalDate().atStartOfDay(zone).toInstant().plusSeconds(43_200)
    val base = machineFilter?.let { id -> model.sessions.filter { it.machineId == id } } ?: model.sessions
    val sections = sessionSections(
        base, model.listView, model.showArchived, dayMidpoint, filteredMachines,
        includeEmptyMachines = model.listView.group == SessionGrouping.Machine && machineFilter == null,
        alwaysActive = true, pinnedOrder = model.pinnedOrder, activeOrder = model.activeOrder, sectionOrder = model.sectionOrder,
    )
    val allTrees = herChildren(if (model.showArchived) base else base.filter { it.status != SessionStatus.SESSION_STATUS_ARCHIVED })
    val trees = if (model.listView.nest) allTrees else emptyMap()
    val limits = if (st.expandedGroup == model.listView.group) st.expandedLimits else emptyMap()
    var anyTruncated = false
    val visibleIDs = HashSet<String>()
    sections.forEachIndexed { idx, section ->
        val open = section.id !in model.collapsed
        val limit = limits[section.id] ?: SECTION_INITIAL_LIMIT
        val slice = sliceSectionSessions(section.sessions, section.grouping, limit, model.chosenSession, allTrees)
        if (slice.hiddenCount > 0) anyTruncated = true
        val shutWork = if (open) emptyList() else section.sessions.flatMap { listOf(it) + (allTrees[it.sessionId] ?: emptyList()) }
        val collapsedMark: Any? = shutWork.firstOrNull()?.let { first ->
            treeMark(first, shutWork.drop(1), model.unreadSessionIDs) ?: if (shutWork.any { it.isActive }) "running" else null
        }
        val prevOpen = idx > 0 && sections[idx - 1].id !in model.collapsed
        val topPad = if (idx == 0) 10 else if (!prevOpen && !open) 6 else 18
        item(key = "h/${section.id}") {
            val target = remember { DropTarget.Section(section) }
            target.section = section
            SectionHeading(section, open, collapsedMark, topPad, machineFilter, isHub, Modifier.sessionDropTarget(target))
        }
        if (open) {
            val incoming = if (section.grouping == SessionGrouping.Machine) {
                model.migrations.values.filter { it.targetMachineID == section.key && it.phase.isActive }.sortedBy { it.migrationID }
            } else emptyList()
            items(incoming, key = { "in/${section.id}/${it.migrationID}" }) { job -> io.hermesh.android.session.IncomingMigrationListRow(job) }
            if (section.sessions.isEmpty() && incoming.isEmpty()) {
                item(key = "none/${section.id}") {
                    val machineDrop = section.grouping == SessionGrouping.Machine && machineFilter == null
                    val lit = section.grouping == SessionGrouping.Machine &&
                        (model.sessionDropHighlight as? SessionDropHighlight.MachineSection)?.machineID == section.key
                    val target = remember { DropTarget.Section(section) }
                    target.section = section
                    T(
                        if (machineDrop) L("No tasks yet · Drop a task here to move it") else L("None right now"),
                        Modifier.fillMaxWidth().padding(horizontal = 10.dp).sessionDropTarget(target)
                            .background(if (lit) colors.accent.copy(alpha = 0.10f) else Color.Transparent, Rounded(12.dp))
                            .padding(start = 26.dp, end = 16.dp, top = 8.dp, bottom = 8.dp).testTag("none-now"),
                        style = Type.subheadline, color = if (lit) colors.accent else colors.secondaryLabel.copy(alpha = 0.6f),
                    )
                }
            }
            val rows = sectionRows(model, slice, trees, allTrees, st)
            for (r in rows) {
                when (r) {
                    is SectionRow.Top -> visibleIDs += r.session.sessionId
                    is SectionRow.Child -> visibleIDs += r.session.sessionId
                    else -> {}
                }
            }
            val visibleTopIDs = slice.visible.map { it.sessionId }
            items(rows, key = { "r/${section.id}/${it.key}" }) { r ->
                when (r) {
                    is SectionRow.Top -> SessionListRow(
                        r.session, twistShut = r.twistShut, collapsedMark = r.mark, metadataOverride = metadataOverride,
                        dropSection = section, visibleTopIDs = visibleTopIDs, dayMidpoint = dayMidpoint,
                    ) {
                        if (r.twistShut != null) toggleTree(model, st, r.session.sessionId)
                    }
                    is SectionRow.Child -> SessionListRow(r.session, isChild = true, childFirst = r.first, childLast = r.last, metadataOverride = metadataOverride)
                    is SectionRow.MoreKids -> ShowMore(r.hidden, child = true, id = "show-more-kids-${r.parent}") { st.expandedTrees[r.parent] = true }
                }
            }
            if (slice.hiddenCount > 0) {
                item(key = "more/${section.id}") {
                    ShowMore(slice.hiddenCount, child = false, id = "show-more-${section.key}") {
                        val next = if (st.expandedGroup == model.listView.group) st.expandedLimits.toMap() else emptyMap()
                        st.expandedLimits.clear()
                        st.expandedLimits.putAll(next + (section.id to limit + SECTION_EXPAND_STEP))
                        st.expandedGroup = model.listView.group
                        if (slice.hiddenCount <= SECTION_EXPAND_STEP && !model.noOlder) model.scope.launch { model.loadOlder() }
                    }
                }
            }
        }
    }
    if (machineFilter == null) sharedWithMe(model)
    item(key = "end") {
        Box(Modifier.fillMaxWidth(), contentAlignment = Alignment.Center) {
            when {
                !model.hasWorld -> InlineLoader(L("Reading your sessions…"))
                !model.noOlder -> if (anyTruncated) {
                    if (model.loadingOlder) {
                        InlineLoader(L("Loading earlier sessions…"))
                    } else {
                        T(L("Load earlier tasks"), Modifier.padding(top = 14.dp).tap(id = "load-older") { model.scope.launch { model.loadOlder() } }, style = Type.footnote, color = colors.accent)
                    }
                } else {
                    InlineLoader(L("Loading earlier sessions…"))
                    LaunchedEffect(model.olderKey) { model.loadOlder() }
                }
                sections.isEmpty() -> Column(
                    Modifier.padding(horizontal = 34.dp).padding(top = 40.dp).testTag("no-sessions").semantics(mergeDescendants = true) {},
                    horizontalAlignment = Alignment.CenterHorizontally, verticalArrangement = Arrangement.spacedBy(4.dp),
                ) {
                    T(L("No sessions yet"), style = Type.callout.semibold, color = colors.secondaryLabel, align = TextAlign.Center)
                    T(L("Give Her something to do. The sessions she sends to agents show up here."), style = Type.subheadline, color = colors.tertiaryLabel, align = TextAlign.Center)
                }
                else -> Row(Modifier.padding(top = 14.dp), horizontalArrangement = Arrangement.spacedBy(4.dp)) {
                    T(L("No earlier sessions ·"), style = Type.footnote, color = colors.secondaryLabel)
                    T(
                        if (model.showArchived) L("Hide Archived") else L("Show Archived"),
                        Modifier.tap(id = "toggle-archived") { model.showArchived = !model.showArchived },
                        style = Type.footnote, color = colors.accent,
                    )
                }
            }
        }
        // The rows in view, while the menu (or the hub) shows: what is read in them counts as read.
        val shownNow = if (isHub) !model.drawerOpen && model.hubInView else model.drawerOpen || model.menuInView
        LaunchedEffect(visibleIDs, shownNow) { if (shownNow) model.updateVisibleSessions(visibleIDs) }
    }
}

/**
 * The menu's Shared with Me group (docs/collaboration.md §3.2): sessions others share with this owner, each under
 * whose it is, and invites accepted that their owner has yet to confirm. They are not this owner's: no other row's actions.
 */
private fun LazyListScope.sharedWithMe(model: AppModel) {
    val shared = model.sharing.sharedWithMeList
    val pending = model.sharing.pendingList
    if (shared.isEmpty() && pending.isEmpty()) return
    item(key = "shared-heading") {
        T(
            L("Shared with Me"),
            Modifier.fillMaxWidth().padding(start = 26.dp, end = 26.dp, top = 18.dp, bottom = 5.dp).semantics { heading() },
            style = Type.caption.medium.copy(letterSpacing = 0.2.sp), color = colors.label.copy(alpha = if (colors.dark) 0.40f else 0.44f),
        )
    }
    items(shared, key = { "shared/${it.shareId}" }) { x ->
        val who = io.hermesh.android.personName(x.sharer)
        val sub = listOf(who, if (x.hasSession()) x.session.projectId else "", if (x.online) "" else L("Offline")).filter { it.isNotEmpty() }.joinToString(" · ")
        SharedRow(
            if (x.hasSession()) x.session.displayTitle else L("%@’s session", who), sub, x.sharer,
            selected = model.chosenSession == x.sessionId, id = "shared-${x.sessionId}",
        ) { model.open(Root.Session(x.sessionId)) }
    }
    items(pending, key = { "pending/${it.offerId}" }) { p ->
        val who = io.hermesh.android.personName(p.sharer)
        SharedRow(L("%@’s session", who), L("Waiting for %@ to confirm", who), p.sharer, selected = false, id = "shared-pending", open = null)
    }
}

@Composable
private fun SharedRow(title: String, sub: String, person: hermesh.local.v1.Local.SharePerson, selected: Boolean, id: String, open: (() -> Unit)?) {
    Row(
        Modifier.padding(horizontal = 10.dp).fillMaxWidth().heightIn(min = 44.dp)
            .background(if (selected) colors.secondaryFill else Color.Transparent, Capsule)
            .then(if (open != null) Modifier.tap(id = id, onClick = open) else Modifier.testTag(id))
            .padding(horizontal = 16.dp, vertical = 7.dp),
        horizontalArrangement = Arrangement.spacedBy(10.dp),
        verticalAlignment = Alignment.CenterVertically,
    ) {
        io.hermesh.android.session.PersonAvatar(person, 22.dp)
        Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(1.dp)) {
            T(title, style = Type.body, color = if (open == null) colors.secondaryLabel else colors.label, maxLines = 1)
            T(sub, style = Type.footnote, color = colors.secondaryLabel, maxLines = 1)
        }
    }
}

private fun toggleTree(model: AppModel, st: MenuState, id: String) {
    if (id in model.collapsedTrees) {
        model.collapsedTrees = model.collapsedTrees - id
    } else {
        model.collapsedTrees = model.collapsedTrees + id
        st.expandedTrees.remove(id)
    }
}

/** Flattens each tree into rows of their own, so every parent and child has its own long-press menu. */
private fun sectionRows(model: AppModel, slice: SectionSlice, trees: Map<String, List<Session>>, allTrees: Map<String, List<Session>>, st: MenuState): List<SectionRow> {
    val out = mutableListOf<SectionRow>()
    for (s in slice.visible) {
        val kids = trees[s.sessionId] ?: emptyList()
        if (kids.isEmpty()) {
            val flat = allTrees[s.sessionId] ?: emptyList()
            out += SectionRow.Top(s, null, if (flat.isEmpty()) null else treeMark(s, flat))
            continue
        }
        val shut = s.sessionId in model.collapsedTrees
        out += SectionRow.Top(s, shut, if (shut) treeMark(s, kids, model.unreadSessionIDs) else null)
        if (shut) continue
        val shown = sliceChildren(kids, st.expandedTrees[s.sessionId] == true, model.chosenSession)
        val more = shown.hiddenCount > 0
        shown.visible.forEachIndexed { i, k -> out += SectionRow.Child(k, i == 0, !more && i == shown.visible.size - 1) }
        if (more) out += SectionRow.MoreKids(s.sessionId, shown.hiddenCount)
    }
    return out
}

/** A group's heading: recessed, smaller type, keeping the group's most pressing mark in sight when collapsed. */
@Composable
private fun SectionHeading(section: SessionSection, open: Boolean, collapsedMark: Any?, topPad: Int, machineFilter: String?, isHub: Boolean, modifier: Modifier = Modifier) {
    val model = LocalModel.current
    val dark = colors.dark
    val tone = colors.label.copy(alpha = if (dark) 0.40f else 0.44f)
    val target = sectionNewTarget(section, machineFilter)
    val title = sectionTitle(model, section)
    val turn by animateFloatAsState(if (open) 0f else -90f, label = "chevron")
    // Under a dragged session: an environment's heading takes it (orange where it cannot go), Pinned's pins it.
    val dropColor = when (val h = model.sessionDropHighlight) {
        is SessionDropHighlight.MachineSection -> if (section.grouping == SessionGrouping.Machine && h.machineID == section.key) (if (h.allowed) colors.accent else colors.orange) else null
        SessionDropHighlight.PinHeader -> if (section.key == SessionBucket.Pinned.raw) colors.accent else null
        else -> null
    }
    Row(
        modifier.fillMaxWidth().drawBehind {
            if (dropColor == null) return@drawBehind
            val inset = 10.dp.toPx()
            val top = (topPad - 4).coerceAtLeast(0).dp.toPx()
            val line = 1.2.dp.toPx()
            val r = CornerRadius(10.dp.toPx())
            val box = Size(size.width - 2 * inset, size.height - top)
            drawRoundRect(dropColor.copy(alpha = 0.12f), Offset(inset, top), box, r)
            drawRoundRect(dropColor.copy(alpha = 0.65f), Offset(inset + line / 2, top + line / 2), Size(box.width - line, box.height - line), r, style = Stroke(line))
        },
        verticalAlignment = Alignment.Top,
    ) {
        Row(
            Modifier.weight(1f).semantics {
                heading()
                stateDescription = if (open) L("Expanded") else L("Collapsed")
            }.tap(id = "group-$title", pressedAlpha = 1f) {
                if (open) {
                    if (menuState.expandedGroup == model.listView.group) menuState.expandedLimits.remove(section.id)
                    model.collapsed = model.collapsed + section.id
                } else {
                    model.collapsed = model.collapsed - section.id
                }
            }.padding(start = 26.dp, end = if (target != null) 6.dp else 26.dp, top = topPad.dp, bottom = 5.dp),
            horizontalArrangement = Arrangement.spacedBy(5.dp),
            verticalAlignment = Alignment.CenterVertically,
        ) {
            if (section.grouping == SessionGrouping.Machine) EnvironmentBadge(model.machines.firstOrNull { it.machineId == section.key }, BadgeSize.SM)
            T(title, style = Type.caption.medium.copy(letterSpacing = 0.2.sp), color = tone, maxLines = 1)
            Sym("chevron.down", 10.dp, Modifier.rotate(turn), color = colors.label.copy(alpha = if (dark) 0.30f else 0.32f))
            if (collapsedMark != null) {
                Spacer(Modifier.weight(1f).widthIn(min = 8.dp))
                when (collapsedMark) {
                    is TreeMark -> Box(Modifier.size(8.dp).background(treeMarkColor(collapsedMark), CircleShape))
                    // Still while its list is out of sight: the hub's, or the menu's.
                    else -> RunningWaveDots(compact = true, paused = if (isHub) model.drawerOpen || !model.hubInView else !(model.drawerOpen || model.menuInView))
                }
            }
        }
        if (target != null) {
            val name = title
            val label = if (target.agentId == HER_AGENT) L("New Conversation with Her") else when (section.grouping) {
                SessionGrouping.Machine -> L("New Session on %@", name)
                SessionGrouping.Agent -> L("New Session with %@", name)
                else -> L("New Session in %@", name)
            }
            Box(
                Modifier.padding(top = (topPad - 4).coerceAtLeast(0).dp, end = 10.dp).size(44.dp, 32.dp).tap(id = "new-in-${section.key}", label = label) {
                    val resolved = sectionNewTarget(section, machineFilter, projects = model.projects, machines = model.machines) ?: target
                    model.open(Root.NewSession(resolved))
                },
                contentAlignment = Alignment.Center,
            ) { Sym("plus", 13.dp, color = colors.label.copy(alpha = if (dark) 0.44f else 0.46f)) }
        }
    }
}

@Composable
private fun treeMarkColor(m: TreeMark) = when (m) {
    TreeMark.Waiting -> colors.orange
    TreeMark.Failed -> colors.red
    TreeMark.Unread -> colors.accent
}

private fun sectionTitle(model: AppModel, s: SessionSection): String = when (s.grouping) {
    SessionGrouping.Project -> if (s.key == HER_SECTION) "Her" else if (s.key == SCRATCH_PROJECT) L("Temporary Workspace") else s.key
    SessionGrouping.Agent -> agentTitle(s.key)
    SessionGrouping.Machine -> model.machineName(s.key)
    else -> SessionBucket.of(s.key)?.title ?: s.key
}

@Composable
private fun ShowMore(hidden: Int, child: Boolean, id: String, onClick: () -> Unit) {
    val line = colors.label.copy(alpha = 0.12f)
    Box(
        Modifier.fillMaxWidth().padding(horizontal = 10.dp)
            // The tree's line, 18 in from the row's edge, ending 6 short of its foot (as the children's rows draw it).
            .then(if (child) Modifier.drawBehind { drawRect(line, Offset(18.dp.toPx(), 0f), Size(1.5.dp.toPx(), size.height - 6.dp.toPx())) } else Modifier)
            .padding(start = if (child) 26.dp else 0.dp)
            .heightIn(min = if (child) 34.dp else 36.dp).tap(id = id, pressedAlpha = 0.6f, onClick = onClick)
            .padding(start = if (child) 12.dp else 16.dp, end = 16.dp),
        contentAlignment = Alignment.CenterStart,
    ) {
        T(L("Show more (%lld)", hidden), style = Type.footnote, color = colors.secondaryLabel)
    }
}

/**
 * A session in the menu: Her's avatar when it is a conversation with Her, the title (shimmering while it runs), one
 * trailing mark, and with the metadata who sent the work to which agent, the project and the time. A tap opens it;
 * a long press shows Rename, Archive and Delete.
 */
@Composable
fun SessionListRow(
    session: Session,
    isChild: Boolean = false,
    childFirst: Boolean = false,
    childLast: Boolean = false,
    twistShut: Boolean? = null,
    collapsedMark: TreeMark? = null,
    metadataOverride: Boolean? = null,
    dropSection: SessionSection? = null,
    visibleTopIDs: List<String> = emptyList(),
    dayMidpoint: Instant = Instant.now(),
    onOpen: (() -> Unit)? = null,
    onTwist: () -> Unit = {},
) {
    val model = LocalModel.current
    val selected = model.chosenSession == session.sessionId
    val metadata = metadataOverride ?: model.listView.metadata
    var pressed by remember { mutableStateOf(false) }
    var renaming by remember { mutableStateOf(false) }
    var archiving by remember { mutableStateOf(false) }
    var deleting by remember { mutableStateOf(false) }
    val anchor = remember { ConfirmAnchor() }
    // Dragging (top-level rows that are not archived): the line where a dropped session goes, the tint of an
    // environment's section it would move to.
    val host = LocalSessionDragHost.current
    val canDrag = !isChild && session.status != SessionStatus.SESSION_STATUS_ARCHIVED && host != null
    val section = if (isChild) null else dropSection
    val insertAfter = (model.sessionDropHighlight as? SessionDropHighlight.RowSlot)
        ?.takeIf { section != null && it.sectionID == section.id && it.rowID == session.sessionId }?.after
    val machineTint = (model.sessionDropHighlight as? SessionDropHighlight.MachineSection)
        ?.takeIf { section != null && section.grouping == SessionGrouping.Machine && it.machineID == section.key }
        ?.let { if (it.allowed) colors.accent else colors.orange }
    val target = remember { DropTarget.SessionRow(session, section, visibleTopIDs, dayMidpoint) }
    target.session = session
    target.section = section
    target.visibleTopIDs = visibleTopIDs
    target.dayMidpoint = dayMidpoint
    val accent = colors.accent
    val treeLine = colors.label.copy(alpha = 0.12f)
    Row(
        Modifier.padding(horizontal = 10.dp)
            // A child's tree line, 18 in from the row's edge; the first starts 6 lower, the last ends 6 higher.
            .then(
                if (isChild) {
                    Modifier.drawBehind {
                        val top = if (childFirst) 6.dp.toPx() else 0f
                        val bottom = if (childLast) 6.dp.toPx() else 0f
                        drawRect(treeLine, Offset(18.dp.toPx(), top), Size(1.5.dp.toPx(), size.height - top - bottom))
                    }
                } else Modifier,
            )
            .padding(start = if (isChild) 26.dp else 0.dp).fillMaxWidth()
            .then(if (section != null) Modifier.sessionDropTarget(target) else Modifier)
            .background(machineTint?.copy(alpha = 0.08f) ?: Color.Transparent, Capsule)
            .drawWithContent {
                drawContent()
                if (insertAfter == null) return@drawWithContent
                val h = 2.5.dp.toPx()
                val inset = 14.dp.toPx()
                val y = if (insertAfter) size.height - h else 0f
                drawRoundRect(accent, Offset(inset, y), Size(size.width - 2 * inset, h), CornerRadius(h / 2))
            },
        verticalAlignment = if (metadata) Alignment.Top else Alignment.CenterVertically,
    ) {
        if (twistShut != null) {
            val turn by animateFloatAsState(if (twistShut) -90f else 0f, label = "twist")
            Box(
                Modifier.padding(start = 4.dp).size(26.dp, if (metadata) 38.dp else 44.dp)
                    .tap(id = "twist-${session.displayTitle}", label = if (twistShut) L("Expand") else L("Collapse"), onClick = onTwist),
                contentAlignment = Alignment.Center,
            ) { Sym("chevron.down", 11.dp, Modifier.rotate(turn), color = colors.secondaryLabel) }
        }
        ContextMenu(
            { sessionActions(model, session, isChild, rename = { renaming = true }, archive = { archiving = true }, delete = { deleting = true }) },
            Modifier.weight(1f).confirmAnchor(anchor).background(if (selected || pressed) colors.secondaryFill else Color.Transparent, Capsule),
            onTap = { if (onOpen != null) onOpen() else model.open(Root.Session(session.sessionId)) },
            onPress = { pressed = it },
            preview = { SessionGitPreviewCard(session, model.listLine(session)) },
            onDragStart = if (canDrag && host != null) ({ at -> SessionDrag.start(model, host, session, at) }) else null,
        ) {
            MenuSessionRow(session, metadata, selected, isChild, twistShut != null, collapsedMark)
        }
    }
    SessionDialogs(session, renaming, { renaming = false }, archiving, { archiving = false }, deleting, { deleting = false }, anchor)
}

/** What a menu row shows: Her's avatar beside the title in single-line mode or leading the metadata line in metadata mode, the title and trailing mark, and the metadata line. */
@Composable
fun MenuSessionRow(session: Session, metadata: Boolean, selected: Boolean, isChild: Boolean, hasTwist: Boolean, collapsedMark: TreeMark?) {
    val model = LocalModel.current
    val kids = if (isChild) emptyList() else model.sentFrom(session)
    val running = (if (kids.isEmpty()) session.isActive && !session.needsAttention else treeStatus(session, kids) == SessionBucket.Active) && collapsedMark == null
    val paused = !(model.drawerOpen || model.menuInView || model.hubInView)
    val mig = model.migrations[session.sessionId]
    val showMig = mig != null && (mig.phase.isActive || mig.phase == io.hermesh.android.SessionMigrationJob.Phase.FAILED)
    val logo = if (isChild) 18.dp else 20.dp
    val metaLogo = 14.dp
    val logoInMetadata = session.isHerConversation && metadata
    Row(
        Modifier.fillMaxWidth().heightIn(min = if (isChild) 38.dp else 44.dp)
            .padding(start = if (hasTwist) 4.dp else if (isChild) 12.dp else 16.dp, end = 16.dp)
            .padding(vertical = if (isChild) (if (metadata) 6.dp else 8.dp) else (if (metadata) 8.dp else 11.dp))
            .testTag("session-${session.displayTitle}").semantics(mergeDescendants = true) { stateDescription = rowState(model, session, running, collapsedMark) ?: "" },
        horizontalArrangement = Arrangement.spacedBy(if (isChild) 8.dp else 9.dp),
        verticalAlignment = Alignment.Top,
    ) {
        if (session.isHerConversation && !logoInMetadata) {
            Box(Modifier.size(logo, if (isChild) 20.dp else 22.dp), contentAlignment = Alignment.Center) { io.hermesh.android.her.SessionLogo(session, logo, paused = paused) }
        }
        Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(2.dp)) {
            Row(horizontalArrangement = Arrangement.spacedBy(8.dp), verticalAlignment = Alignment.CenterVertically) {
                T(
                    session.displayTitle,
                    Modifier.weight(1f).shimmer(running || session.titleGenerating, paused),
                    style = if (isChild) Type.subheadline else Type.body,
                    color = if (session.status == SessionStatus.SESSION_STATUS_ARCHIVED || mig?.phase?.isActive == true) colors.secondaryLabel else colors.label,
                    maxLines = 1,
                )
                if (session.pendingProposals > 0) {
                    // Messages people wrote that wait for this owner to send them (docs/collaboration-collaborator.md §3.2).
                    Box(
                        Modifier.heightIn(min = 20.dp).widthIn(min = 20.dp).background(colors.orange.copy(alpha = 0.16f), Capsule).padding(horizontal = 7.dp)
                            .testTag("row-proposals").semantics { contentDescription = L("%lld messages wait for you", session.pendingProposals) },
                        contentAlignment = Alignment.Center,
                    ) { T("${session.pendingProposals}", style = Type.caption.semibold.copy(fontFeatureSettings = "tnum"), color = colors.orange) }
                }
                RowMark(session, running, paused, selected, collapsedMark, isChild)
            }
            if (metadata || showMig) {
                Row(horizontalArrangement = Arrangement.spacedBy(8.dp), verticalAlignment = Alignment.CenterVertically) {
                    Row(Modifier.weight(1f), horizontalArrangement = Arrangement.spacedBy(5.dp), verticalAlignment = Alignment.CenterVertically) {
                        if (logoInMetadata) io.hermesh.android.her.SessionLogo(session, metaLogo, paused = paused)
                        T(
                            subtitleLine(model, session),
                            Modifier.weight(1f),
                            style = Type.footnote,
                            color = if (mig?.phase == io.hermesh.android.SessionMigrationJob.Phase.FAILED) colors.red else colors.secondaryLabel,
                            maxLines = 1,
                        )
                    }
                    if (metadata && !showMig) SessionRowTime(session)
                }
            }
        }
    }
}

private fun subtitleLine(model: AppModel, s: Session): String {
    model.migrations[s.sessionId]?.let { mig ->
        if (mig.phase.isActive) return L("Moving to “%@”…", mig.targetMachineName)
        if (mig.phase == io.hermesh.android.SessionMigrationJob.Phase.FAILED) return L("Move failed")
    }
    val base = model.listLine(s)
    if (s.isActive && !s.needsAttention && s.progress.currentTool.isNotEmpty()) return "${s.progress.currentTool} · $base"
    return base
}

/** How long a running turn has run, else when the session last changed. */
@Composable
internal fun SessionRowTime(s: Session) {
    val model = LocalModel.current
    val start = s.turnStartedDate
    val text = if (s.status == SessionStatus.SESSION_STATUS_RUNNING && start != null) {
        val secs = Duration.between(start, model.now).seconds.coerceAtLeast(0)
        if (secs >= 3600) "%d:%02d:%02d".format(secs / 3600, secs / 60 % 60, secs % 60) else "%d:%02d".format(secs / 60, secs % 60)
    } else {
        listTime(s.updatedDate, model.now)
    }
    T(text, style = Type.footnote.copy(fontFeatureSettings = "tnum"), color = colors.secondaryLabel, maxLines = 1)
}

/** One mark: a shut tree's most urgent; else waiting, failed, offline, running, unread, or the Git mark. */
@Composable
private fun RowMark(s: Session, running: Boolean, paused: Boolean, selected: Boolean, collapsedMark: TreeMark?, isChild: Boolean) {
    val model = LocalModel.current
    val dark = colors.dark
    when {
        collapsedMark != null -> Box(Modifier.size(9.dp).background(treeMarkColor(collapsedMark), CircleShape))
        s.status == SessionStatus.SESSION_STATUS_WAITING_INPUT || s.isQueuePaused || s.isFailed ->
            Box(Modifier.size(9.dp).background(if (s.status == SessionStatus.SESSION_STATUS_WAITING_INPUT || s.isQueuePaused) colors.orange else colors.red, CircleShape))
        s.status == SessionStatus.SESSION_STATUS_UNSPECIFIED -> {
            val offline = model.machines.firstOrNull { it.machineId == s.machineId }?.online != true
            Sym(
                if (offline) "wifi.slash" else "wifi.exclamationmark", 14.dp,
                color = (if (offline) colors.secondaryLabel else colors.orange).copy(alpha = if (selected) 0.88f else 0.74f),
            )
        }
        running -> RunningWaveDots(compact = isChild, paused = paused)
        s.sessionId in model.unreadSessionIDs -> Box(Modifier.size(9.dp).background(colors.accent, CircleShape))
        else -> s.gitMark?.let { mark ->
            val color = when (mark) {
                GitMark.Pushed -> GitPalette.pushed(dark)
                GitMark.Draft -> colors.secondaryLabel
                GitMark.Merged -> GitPalette.merged(dark)
            }
            val alpha = if (s.status == SessionStatus.SESSION_STATUS_ARCHIVED) 0.52f else if (selected) 0.88f else 0.74f
            GitIcon(if (mark == GitMark.Merged) GitGlyph.MERGED else GitGlyph.PUSHED, color.copy(alpha = alpha))
        }
    }
}

/** The mark in words, for TalkBack. */
private fun rowState(model: AppModel, s: Session, running: Boolean, collapsedMark: TreeMark?): String? {
    if (collapsedMark != null) return when (collapsedMark) {
        TreeMark.Waiting -> statusTitle(SessionStatus.SESSION_STATUS_WAITING_INPUT)
        TreeMark.Failed -> L("Failed")
        TreeMark.Unread -> L("Completed, unread")
    }
    if (s.isQueuePaused) return L("Queue paused")
    if (s.isFailed && s.status != SessionStatus.SESSION_STATUS_CRASHED && s.status != SessionStatus.SESSION_STATUS_WAITING_INPUT) return L("Failed")
    return when (s.status) {
        SessionStatus.SESSION_STATUS_WAITING_INPUT, SessionStatus.SESSION_STATUS_CRASHED, SessionStatus.SESSION_STATUS_PREPARING,
        SessionStatus.SESSION_STATUS_QUEUED, SessionStatus.SESSION_STATUS_RUNNING -> statusTitle(s.status)
        SessionStatus.SESSION_STATUS_UNSPECIFIED -> if (model.machines.firstOrNull { it.machineId == s.machineId }?.online != true) L("Offline") else L("Not responding")
        else -> when {
            running -> statusTitle(SessionStatus.SESSION_STATUS_RUNNING)
            s.sessionId in model.unreadSessionIDs -> L("Completed, unread")
            else -> when (s.gitMark) {
                GitMark.Pushed -> L("Pushed")
                GitMark.Draft -> L("Draft PR")
                GitMark.Merged -> L("Merged")
                null -> null
            }
        }
    }
}

/** A machine's hardware as a symbol, for menus. */
fun deviceSymbol(kind: MachineDeviceKind) = when (kind) {
    MachineDeviceKind.Macbook -> "laptopcomputer"
    MachineDeviceKind.MacMini -> "macmini.fill"
    MachineDeviceKind.MacStudio -> "macstudio.fill"
    MachineDeviceKind.Imac -> "desktopcomputer"
    MachineDeviceKind.MacPro -> "macpro.gen3.fill"
    MachineDeviceKind.Windows -> "desktopcomputer"
    MachineDeviceKind.Linux -> "server.rack"
}

/**
 * A session's own actions, in every session menu's order: Continue On; pin, rename, archive; delete. A menu with more
 * that moves the session on (the session's ⋯) puts Continue On among them itself.
 */
fun sessionActions(model: AppModel, s: Session, isChild: Boolean, rename: () -> Unit, archive: () -> Unit, delete: () -> Unit, continueOn: Boolean = true): List<MenuItem> {
    val out = mutableListOf<MenuItem>()
    if (s.status != SessionStatus.SESSION_STATUS_ARCHIVED && !isChild) {
        out += MenuItem.Action(if (s.pinned) L("Unpin") else L("Pin"), if (s.pinned) "pin.slash" else "pin") { model.scope.launch { model.setPinned(s, !s.pinned) } }
    }
    // A chat place's conversation is named after the place.
    if (!s.isChannelPlace) out += MenuItem.Action(L("Rename"), "pencil", action = rename)
    if (s.status == SessionStatus.SESSION_STATUS_ARCHIVED) {
        out += MenuItem.Action(L("Unarchive"), "tray.and.arrow.up") { model.scope.launch { model.setArchived(s, false) } }
    } else {
        val children = model.sentFrom(s).size
        val title = if (children > 0) L("Archive…") else L("Archive")
        val archivable = model.canArchive(s)
        if (s.isArchivable && !archivable) {
            out += MenuItem.Action(title, "archivebox", L("Tasks are still running"), enabled = false, id = "archive-still-running") {}
        } else {
            out += MenuItem.Action(title, "archivebox", enabled = archivable, id = "session-archive") {
                if (children > 0) archive() else model.scope.launch { model.setArchived(s, true) }
            }
        }
    }
    return menuGroups(
        if (!isChild && continueOn) continueOnItems(model, s) else emptyList(),
        out,
        listOf(MenuItem.Action(L("Delete…"), "trash", destructive = true, action = delete)),
    )
}

/** Continue On, its environments in a submenu (or why there are none), when the session can move. */
fun continueOnItems(model: AppModel, s: Session): List<MenuItem> = when (val c = evaluateContinueOnMenu(s, model.machines, model.projects)) {
    ContinueOnMenuState.Hidden -> emptyList()
    is ContinueOnMenuState.Disabled -> {
        val why = when (c.reason) {
            ContinueOnDisabledReason.ScratchUnsupported -> L("Requires project")
            ContinueOnDisabledReason.SourceOffline -> L("Source offline")
            ContinueOnDisabledReason.NoOnlineEnvironment -> L("No other environments online")
        }
        listOf(MenuItem.Action(L("Continue On"), "arrow.left.arrow.right", why, enabled = false, id = "session-continue-on-disabled") {})
    }
    is ContinueOnMenuState.Submenu -> listOf(
        MenuItem.Sub(L("Continue On"), c.targets.map { t ->
            val name = t.machine.machineName.ifEmpty { t.machine.machineId }
            MenuItem.Action(name, deviceSymbol(machineDeviceKind(t.machine)), model.migrationShortReason(t.preflight), enabled = t.preflight.isAllowed, id = "continue-on-$name") {
                model.requestMigrateSession(s, t.machine.machineId)
            }
        }, "arrow.left.arrow.right", id = "session-continue-on"),
    )
}

/** The rename field and the archive and delete confirmations the actions ask for. */
@Composable
fun SessionDialogs(
    s: Session,
    renaming: Boolean,
    endRename: () -> Unit,
    archiving: Boolean,
    endArchive: () -> Unit,
    deleting: Boolean,
    endDelete: () -> Unit,
    from: ConfirmAnchor? = null,
) {
    val model = LocalModel.current
    if (renaming) {
        var title by remember { mutableStateOf(s.displayTitle) }
        Alert(L("Rename Session"), dismiss = endRename, field = {
            Field(title, { title = it }, L("Session title"), Modifier.fillMaxWidth(), id = "rename-field")
        }, buttons = listOf(
            AlertButton(L("Cancel"), AlertButton.Role.CANCEL),
            AlertButton(L("Rename"), id = "rename-confirm") { model.scope.launch { model.rename(s, title) } },
        ))
    }
    if (archiving) {
        val n = model.sentFrom(s).size
        Alert(
            if (n == 1) L("Archive “%@” and %lld task?", s.displayTitle, n) else L("Archive “%@” and %lld tasks?", s.displayTitle, n),
            if (n == 1) L("The %lld task it sent will be archived too, releasing its worktree while keeping changes on its branch. You can unarchive them later.", n)
            else L("The %lld tasks it sent will be archived too, releasing their worktrees while keeping changes on their branches. You can unarchive them later.", n),
            dismiss = endArchive,
            buttons = listOf(AlertButton(L("Archive All"), id = "archive-confirm") { model.scope.launch { model.setArchived(s, true) } }, AlertButton(L("Cancel"), AlertButton.Role.CANCEL)),
            from = from,
        )
    }
    if (deleting && s.isChannelPlace) {
        // Deleting a chat place's conversation is clearing it: Her stays there, and the next message starts anew.
        val kind = io.hermesh.her.HerChannelKind.of(s.herSource.channel)
        Alert(
            L("Clear the conversation in “%@”?", s.displayTitle), kind?.let { io.hermesh.android.her.herClearNote(s.herSource.placeKind == "group", it) }, dismiss = endDelete,
            buttons = listOf(AlertButton(L("Clear Conversation"), AlertButton.Role.DESTRUCTIVE, "delete-confirm") { model.scope.launch { model.delete(s) } }, AlertButton(L("Cancel"), AlertButton.Role.CANCEL)),
            from = from,
        )
    } else if (deleting) {
        val parts = mutableListOf(
            if (s.branch.isEmpty()) L("Its record and conversation are deleted for good.")
            else L("Its record, conversation and worktree are deleted for good. The agent’s changes stay on the branch %@.", s.branch),
        )
        if (s.isActive) parts += L("Its turn in progress is interrupted first.")
        if (s.isHerConversation) parts += L("The tasks it sent are kept.")
        val people = model.sharedWithCount(s.sessionId)
        if (people > 0) parts += L("%lld people it’s shared with will lose access.", people)
        Alert(
            L("Delete “%@”?", s.displayTitle), parts.joinToString(" "), dismiss = endDelete,
            buttons = listOf(AlertButton(L("Delete"), AlertButton.Role.DESTRUCTIVE, "delete-confirm") { model.scope.launch { model.delete(s) } }, AlertButton(L("Cancel"), AlertButton.Role.CANCEL)),
            from = from,
        )
    }
}
