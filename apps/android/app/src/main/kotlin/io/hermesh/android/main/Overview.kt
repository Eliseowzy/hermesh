package io.hermesh.android.main

import androidx.compose.foundation.Canvas
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.runtime.Composable
import androidx.compose.runtime.DisposableEffect
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.collectAsState
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.draw.drawBehind
import androidx.compose.ui.geometry.CornerRadius
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.geometry.Size
import androidx.compose.ui.graphics.PathEffect
import androidx.compose.ui.graphics.drawscope.Stroke
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.unit.dp
import androidx.lifecycle.Lifecycle
import androidx.lifecycle.compose.LocalLifecycleOwner
import io.hermesh.android.AppPrefs
import io.hermesh.android.Guide
import io.hermesh.android.LocalModel
import io.hermesh.android.Notifications
import io.hermesh.android.Root
import io.hermesh.android.Route
import io.hermesh.android.StatsModel
import io.hermesh.android.shareRequestsHere
import io.hermesh.android.ui.Capsule
import io.hermesh.android.ui.Page
import io.hermesh.android.ui.PageLoader
import io.hermesh.android.ui.Rounded
import io.hermesh.android.ui.Segmented
import io.hermesh.android.ui.Sym
import io.hermesh.android.ui.T
import io.hermesh.android.ui.Type
import io.hermesh.android.ui.clockSeconds
import io.hermesh.android.ui.clockWholeSeconds
import io.hermesh.android.ui.colors
import io.hermesh.android.ui.monospaced
import io.hermesh.android.ui.press
import io.hermesh.android.ui.reduceMotion
import io.hermesh.android.ui.tap
import io.hermesh.android.ui.weight
import io.hermesh.her.herEnvironments
import io.hermesh.kit.L
import io.hermesh.sessions.LinkMap
import io.hermesh.sessions.MachineAgents
import io.hermesh.sessions.MapEnvironment
import io.hermesh.sessions.MapSender
import io.hermesh.sessions.Need
import io.hermesh.sessions.Session
import io.hermesh.sessions.TeamState
import io.hermesh.sessions.agentLimits
import io.hermesh.sessions.arrived
import io.hermesh.sessions.deckFront
import io.hermesh.sessions.displayTitle
import io.hermesh.sessions.hasUnseenLowLimits
import io.hermesh.sessions.linkMap
import io.hermesh.sessions.needs
import io.hermesh.sessions.sessionsThrough
import io.hermesh.sessions.teamState
import io.hermesh.sessions.turnStartedDate

/**
 * The overview (docs/overview-usage.md §4), in three views picked at its top (OverviewView.swift). Live is only now:
 * what needs the owner, as a deck with the most pressing in front; the link map of who may use which environment, with
 * a line for each session that has not finished; then what runs, as live tiles, and the sessions that ended last. A
 * node of the map picked shows the sessions through it instead. Usage (what was used over a range, under its filters)
 * and Limits (what is left of each coding agent's account) are the numbers.
 */
@Composable
fun OverviewView() {
    val model = LocalModel.current
    val stats = model.stats
    val lifecycle = LocalLifecycleOwner.current.lifecycle
    val resumed = lifecycle.currentStateFlow.collectAsState().value.isAtLeast(Lifecycle.State.RESUMED)
    var notificationsOff by remember { mutableStateOf(false) }
    var picked by remember { mutableStateOf<String?>(null) }
    var front by remember { mutableStateOf<String?>(null) }
    var frontIndex by remember { mutableIntStateOf(0) }
    var spot by remember { mutableIntStateOf(0) }
    var onScreen by remember { mutableStateOf(true) }
    DisposableEffect(Unit) {
        onScreen = true
        onDispose {
            onScreen = false
            stats.shown = false
        }
    }
    val liveAwake = onScreen && resumed && model.path.isEmpty() && model.sheet == null && !model.accountPresented && !model.drawerOpen

    val guide = AppPrefs.string(Guide.KEY)
    val team = teamState(model.sessions, requests = 0)
    val step = if (guide == Guide.LATER) GuideStep.next(model) else null
    val limitCards = agentLimits(model.machines.map { MachineAgents(it.machineId, it.status.agentsList) }, model.now)
    val hasUnseenLow = hasUnseenLowLimits(limitCards, stats.seenLowLimits, model.now)
    val showLimitDot = stats.segment != StatsModel.Segment.LIMITS && hasUnseenLow
    val onlyDevice = !model.isDemo && !AppPrefs.bool("hideSecondDevice") && model.machines.isNotEmpty() && model.devices.size == 1 && model.devices[0].thisDevice
    val list = needs(
        team, model.pairings.map { it.code }, model.expiringClients.map { it.grantId }, guide = step != null,
        herOff = herEnvironments(model.machines).isEmpty(), notificationsOff = notificationsOff, secondDevice = onlyDevice,
        shareRequests = model.shareRequestsHere.map { it.offerId }, shareInvites = model.sharing.invitesForMeList.map { it.offerId },
    )
    val map = linkMap(
        model.clients.filter { !it.revoked }.map { MapSender(it.clientId, model.senderName(it.clientId)) },
        model.machines.map { m ->
            MapEnvironment(m.machineId, m.machineName, local = m.local, online = m.online || m.local, agents = m.status.agentsList.filter { it.available && !it.disabled }.map { it.name })
        },
        team, owner = L("You"),
    )
    val about = about(list.firstOrNull { it.id == front } ?: list.firstOrNull(), team, model)

    // Usage asks only while it shows, again for each state, and when the counts move.
    LaunchedEffect(model.now.epochSecond / 86400, stats.segment, stats.period, stats.filter, stats.group) {
        stats.shown = stats.segment == StatsModel.Segment.USAGE
        if (stats.shown) stats.load(model.api, java.time.Instant.now())
    }
    LaunchedEffect(resumed) { if (resumed && !model.isDemo) notificationsOff = !Notifications.allowed() }
    // The deck keeps its place as what needs the owner comes and goes. What just came to wait on the owner goes in front.
    val ids = list.map { it.id }
    var lastIds by remember { mutableStateOf<List<String>?>(null) }
    LaunchedEffect(ids) {
        val old = lastIds
        lastIds = ids
        val new = if (old != null && old != ids) arrived(list, old) else null
        if (new != null) {
            front = new.id
            return@LaunchedEffect
        }
        val at = deckFront(list, front, frontIndex)
        frontIndex = at
        val now = ids.getOrNull(at)
        if (now != front) front = now
    }
    var lastFront by remember { mutableStateOf(front) }
    LaunchedEffect(front) {
        list.indexOfFirst { it.id == front }.takeIf { it >= 0 }?.let { frontIndex = it }
        if (lastFront != null && front != null && lastFront != front) spot += 1
        lastFront = front
    }
    // A node that is gone is not picked.
    val nodeIds = (map.senders + map.environments).map { it.id }
    LaunchedEffect(nodeIds) { if (picked != null && picked !in nodeIds) picked = null }
    // The guide's steps were done elsewhere: it is gone for good.
    LaunchedEffect(guide == Guide.LATER && step == null) { if (guide == Guide.LATER && step == null) AppPrefs.set(Guide.KEY, Guide.DONE) }
    // Opening Limits (or a new low limit while it shows) clears the dot until the window resets.
    LaunchedEffect(stats.segment == StatsModel.Segment.LIMITS && hasUnseenLow) {
        if (stats.segment == StatsModel.Segment.LIMITS && hasUnseenLow) stats.markLowLimitsSeen(limitCards, model.now)
    }

    Page(L("Overview"), leading = { MenuButton() }, trailing = { NewMenu() }, principal = RootPrincipal()) {
        item("overview") {
            Column(Modifier.padding(top = 8.dp, bottom = 40.dp), verticalArrangement = Arrangement.spacedBy(22.dp)) {
                Segmented(
                    listOf(StatsModel.Segment.LIVE to L("Live"), StatsModel.Segment.USAGE to L("Usage"), StatsModel.Segment.LIMITS to L("Limits")),
                    stats.segment, Modifier.padding(horizontal = 16.dp), id = "overview-views",
                    overlay = { v ->
                        if (v == StatsModel.Segment.LIMITS && showLimitDot) {
                            Row(Modifier.semantics(mergeDescendants = true) {}, verticalAlignment = Alignment.CenterVertically) {
                                T(L("Limits"), Modifier.padding(end = 4.dp), style = Type.subheadline.weight(FontWeight.Medium), color = androidx.compose.ui.graphics.Color.Transparent)
                                Box(Modifier.size(7.dp).background(colors.orange, androidx.compose.foundation.shape.CircleShape).testTag("limits-low-dot").semantics { contentDescription = L("Limits") })
                            }
                        }
                    },
                ) { stats.segment = it }
                when (stats.segment) {
                    StatsModel.Segment.USAGE -> Box(Modifier.padding(horizontal = 16.dp)) { UsagePage() }
                    StatsModel.Segment.LIMITS -> Box(Modifier.padding(horizontal = 16.dp)) { LimitsPage() }
                    StatsModel.Segment.LIVE -> Live(list, team, step, map, about, picked, { picked = it }, front, { front = it }, spot, liveAwake)
                }
            }
        }
    }
}

/** Live: what needs the owner, the map, what runs and what finished (or, a node picked, what goes through it). */
@Composable
private fun Live(
    list: List<Need>,
    team: TeamState,
    step: GuideStep?,
    map: LinkMap,
    about: Pair<Set<String>, String?>,
    picked: String?,
    setPicked: (String?) -> Unit,
    front: String?,
    setFront: (String?) -> Unit,
    spot: Int,
    awake: Boolean,
) {
    val model = LocalModel.current
    UnreachableNotice()
    if (!model.hasWorld) { // nothing kept yet: the first launch, or after joining
        PageLoader(L("Reading your machines…"))
        return
    }
    if (model.isDemo) Demo()
    if (list.isNotEmpty()) NeedsDeck(list, team, step, front, setFront)
    Box(Modifier.padding(horizontal = 16.dp)) {
        LinkMapView(
            map, picked?.let { map.touched(it, team.waiting + team.failed + team.running + team.finished) },
            about.first, about.second, spot, awake, picked, setPicked,
        )
    }
    val node = picked?.let { p -> (map.senders + map.environments).firstOrNull { it.id == p } }
    if (node != null) {
        Through(node, team) { setPicked(null) }
    } else {
        RunningTiles(team.running, paused = !awake)
        Finished(team)
        if (team.running.isEmpty() && team.finished.isEmpty() && team.waiting.isEmpty() && team.failed.isEmpty() && model.machines.isNotEmpty()) First()
    }
}

/** The nodes of the map a need is about, and its session's line. */
private fun about(need: Need?, team: TeamState, model: io.hermesh.android.AppModel): Pair<Set<String>, String?> = when (need) {
    is Need.Question, is Need.Proposals, is Need.Failed -> {
        val id = when (need) {
            is Need.Question -> need.sessionId
            is Need.Proposals -> need.sessionId
            else -> (need as Need.Failed).sessionId
        }
        val s = (team.waiting + team.running + team.failed + team.finished).firstOrNull { it.sessionId == id }
        if (s == null) emptySet<String>() to null
        else {
            val a = LinkMap.sender(s.createdBy)
            val b = LinkMap.environment(s.machineId)
            setOf(a, b) to LinkMap.line(a, b)
        }
    }
    is Need.Expiring -> model.clients.filter { it.grantId == need.grantId }.map { LinkMap.sender(it.clientId) }.toSet() to null
    else -> emptySet<String>() to null
}

@Composable
private fun Demo() {
    val model = LocalModel.current
    Column(Modifier.padding(horizontal = 20.dp), verticalArrangement = Arrangement.spacedBy(10.dp)) {
        T(L("Explore Hermesh"), style = Type.title2.weight(FontWeight.Bold))
        T(L("Try a task, answer the agent’s question, then inspect its changes. Machines, approvals and results here are simulated."), style = Type.body, color = colors.secondaryLabel)
        Row(
            Modifier.background(colors.accent, Capsule).press(id = "run-demo-task") { model.runDemoTask() }.padding(horizontal = 14.dp, vertical = 8.dp),
            horizontalArrangement = Arrangement.spacedBy(6.dp),
            verticalAlignment = Alignment.CenterVertically,
        ) {
            Sym("play.fill", 14.dp, color = androidx.compose.ui.graphics.Color.White)
            T(L("Run Demo Task"), style = Type.body, color = androidx.compose.ui.graphics.Color.White)
        }
    }
}

/** The sessions that ended last, and the way to all of them. */
@Composable
private fun Finished(team: TeamState) {
    val model = LocalModel.current
    if (team.finished.isEmpty()) return
    Column(Modifier.padding(horizontal = 16.dp), verticalArrangement = Arrangement.spacedBy(8.dp)) {
        OverviewHeading(L("Recently Finished"))
        OverviewCard {
            team.finished.take(3).forEachIndexed { i, s ->
                if (i > 0) RowDivider()
                SessionRow(s) { model.openSession(s.sessionId) }
            }
            RowDivider(0)
            Row(
                Modifier.fillMaxWidth().heightIn(min = 44.dp).tap(id = "see-all") { model.path = model.path + Route.Sessions }.padding(horizontal = 16.dp),
                verticalAlignment = Alignment.CenterVertically,
            ) {
                T(L("See All"), Modifier.weight(1f), style = Type.body, color = colors.accent)
                Sym("chevron.right", 12.dp, color = colors.tertiaryLabel)
            }
        }
    }
}

/** Every session through the node picked, in place of what runs and what finished. */
@Composable
private fun Through(node: LinkMap.Node, team: TeamState, showAll: () -> Unit) {
    val model = LocalModel.current
    val list = sessionsThrough(node.id, team)
    Column(Modifier.padding(horizontal = 16.dp).testTag("through"), verticalArrangement = Arrangement.spacedBy(8.dp)) {
        OverviewHeading(L("Sessions through %@", node.title)) {
            T(L("Show All"), Modifier.tap(id = "show-all", onClick = showAll), style = Type.footnote, color = colors.accent)
        }
        OverviewCard {
            if (list.isEmpty()) {
                Box(Modifier.fillMaxWidth().heightIn(min = 44.dp).padding(horizontal = 16.dp), contentAlignment = Alignment.CenterStart) {
                    T(L("No sessions yet"), style = Type.body, color = colors.secondaryLabel)
                }
            }
            list.forEachIndexed { i, s ->
                if (i > 0) RowDivider()
                SessionRow(s, doing = true) { model.openSession(s.sessionId) }
            }
        }
    }
}

/** No session yet, from anyone: the way to start one, where the first tile will be. */
@Composable
private fun First() {
    val model = LocalModel.current
    val line = colors.tertiaryLabel
    Column(
        Modifier.padding(horizontal = 16.dp).fillMaxWidth()
            .tap(id = "first-session") { model.open(Root.NewSession()) }
            .drawDashedBorder(line)
            .padding(horizontal = 18.dp, vertical = 16.dp),
        verticalArrangement = Arrangement.spacedBy(3.dp),
    ) {
        Row(horizontalArrangement = Arrangement.spacedBy(6.dp), verticalAlignment = Alignment.CenterVertically) {
            Sym("plus", 15.dp, color = colors.accent)
            T(L("New Session"), style = Type.callout.weight(FontWeight.SemiBold), color = colors.accent)
        }
        T(L("Sessions from Her, a connected agent or you all show here."), style = Type.footnote, color = colors.secondaryLabel)
    }
}

private fun Modifier.drawDashedBorder(color: androidx.compose.ui.graphics.Color): Modifier = drawBehind {
    val k = density
    drawRoundRect(
        color, Offset(0.5f * k, 0.5f * k), Size(size.width - k, size.height - k), CornerRadius(26 * k),
        style = Stroke(1 * k, pathEffect = PathEffect.dashPathEffect(floatArrayOf(4 * k, 4 * k))),
    )
}

/** What runs, as tiles that show it: the time the turn has taken, the tool in use, and a bar that moves. One session takes the row. */
@Composable
fun RunningTiles(sessions: List<Session>, paused: Boolean = false) {
    val model = LocalModel.current
    if (sessions.isEmpty()) return
    Column(Modifier.padding(horizontal = 16.dp), verticalArrangement = Arrangement.spacedBy(8.dp)) {
        OverviewHeading(L("In Progress")) { T("${sessions.size}", style = Type.footnote.copy(fontFeatureSettings = "tnum")) }
        val alone = sessions.size == 1
        for (row in sessions.chunked(if (alone) 1 else 2)) {
            Row(horizontalArrangement = Arrangement.spacedBy(10.dp)) {
                for (s in row) Box(Modifier.weight(1f)) { Tile(s, alone, paused) { model.openSession(s.sessionId) } }
                if (row.size == 1 && !alone) Spacer(Modifier.weight(1f))
            }
        }
    }
}

@Composable
private fun Tile(s: Session, alone: Boolean, paused: Boolean, open: () -> Unit) {
    val model = LocalModel.current
    Column(
        Modifier.fillMaxWidth().then(if (alone) Modifier else Modifier.heightIn(min = 146.dp))
            .clip(Rounded(26.dp)).background(colors.secondaryGroupedBackground)
            .tap(id = "session-${s.displayTitle}", onClick = open)
            .semantics(mergeDescendants = true) {}
            .padding(start = 14.dp, end = 14.dp, top = 12.dp, bottom = 14.dp),
    ) {
        Row(verticalAlignment = Alignment.CenterVertically) {
            io.hermesh.android.her.SessionLogo(s, 22.dp, paused = paused)
            Spacer(Modifier.weight(1f))
            val start = s.turnStartedDate
            if (start != null) {
                val t by clockWholeSeconds(running = !paused)
                T(timerText((t - start.toEpochMilli() / 1000).toDouble()), style = Type.footnote.copy(fontFeatureSettings = "tnum"), color = colors.secondaryLabel)
            }
        }
        Box(Modifier.padding(top = 10.dp)) {
            T(s.displayTitle, style = Type.subheadline.weight(FontWeight.SemiBold), color = colors.label, maxLines = if (alone) 1 else 2)
        }
        T(model.listLine(s), Modifier.padding(top = 3.dp), style = Type.caption, color = colors.secondaryLabel, maxLines = 1)
        if (s.progress.currentTool.isNotEmpty()) {
            T(s.progress.currentTool, Modifier.padding(top = 6.dp), style = Type.caption2.monospaced, color = colors.secondaryLabel, maxLines = 1)
        }
        Spacer(Modifier.heightIn(min = 12.dp).weight(1f))
        ActivityBar(paused)
    }
}

/** A bar that says something is at work: a run of it going across every 1.7 s; still, it rests in the middle. */
@Composable
private fun ActivityBar(paused: Boolean) {
    val still = reduceMotion() || paused
    val live = liveColor
    val t by clockSeconds(running = !still)
    Canvas(Modifier.fillMaxWidth().height(3.dp).clip(Capsule).background(colors.tertiaryFill)) {
        // Read here, the clock redraws the bar alone; the page does not compose again.
        val x = if (still) 0.5f else -0.19f + 1.38f * androidx.compose.animation.core.FastOutSlowInEasing.transform(((t % 1.7) / 1.7).toFloat())
        val w = size.width * 0.38f
        drawRoundRect(live, Offset(size.width * x - w / 2, 0f), Size(w, size.height), CornerRadius(size.height / 2))
    }
}
