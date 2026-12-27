package io.hermesh.android.main

import androidx.compose.animation.animateContentSize
import androidx.compose.foundation.Canvas
import androidx.compose.foundation.background
import androidx.compose.foundation.gestures.detectDragGesturesAfterLongPress
import androidx.compose.foundation.gestures.detectTapGestures
import androidx.compose.foundation.horizontalScroll
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.BoxWithConstraints
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.IntrinsicSize
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.aspectRatio
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.offset
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.layout.widthIn
import androidx.compose.foundation.layout.wrapContentHeight
import androidx.compose.foundation.rememberScrollState
import androidx.compose.runtime.Composable
import androidx.compose.runtime.DisposableEffect
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.alpha
import androidx.compose.ui.draw.clip
import androidx.compose.ui.draw.shadow
import androidx.compose.ui.geometry.CornerRadius
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.geometry.Size
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.input.pointer.pointerInput
import androidx.compose.ui.layout.layout
import androidx.compose.ui.layout.onSizeChanged
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.selected
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.unit.IntOffset
import androidx.compose.ui.unit.IntSize
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import hermesh.local.v1.Local
import io.hermesh.android.LocalModel
import io.hermesh.android.sheets.codingAgentIDs
import io.hermesh.android.ui.AgentLogo
import io.hermesh.android.ui.BarButton
import io.hermesh.android.ui.Capsule
import io.hermesh.android.ui.MenuItem
import io.hermesh.android.ui.NavStack
import io.hermesh.android.ui.Page
import io.hermesh.android.ui.PullDownMenu
import io.hermesh.android.ui.Rounded
import io.hermesh.android.ui.Segmented
import io.hermesh.android.ui.Sym
import io.hermesh.android.ui.T
import io.hermesh.android.ui.Type
import io.hermesh.android.ui.colors
import io.hermesh.android.ui.size
import io.hermesh.android.ui.skeletonGrey
import io.hermesh.android.ui.tap
import io.hermesh.android.ui.weight
import io.hermesh.kit.Formats
import io.hermesh.kit.L
import io.hermesh.sessions.AgentLimitsCard
import io.hermesh.sessions.LIMIT_LOW
import io.hermesh.sessions.LimitShown
import io.hermesh.sessions.MachineAgents
import io.hermesh.sessions.UsageChoice
import io.hermesh.sessions.UsageChoices
import io.hermesh.sessions.UsageGroup
import io.hermesh.sessions.UsagePart
import io.hermesh.sessions.UsageParts
import io.hermesh.sessions.UsageYear
import io.hermesh.sessions.WorkPeriod
import io.hermesh.sessions.agentLimits
import io.hermesh.sessions.agentTitle
import io.hermesh.sessions.agoText
import io.hermesh.sessions.dateOf
import io.hermesh.sessions.listText
import io.hermesh.sessions.tokensText
import io.hermesh.sessions.usageChoices
import io.hermesh.sessions.usagePage
import io.hermesh.sessions.usageParts
import io.hermesh.sessions.usageYear
import java.time.Duration
import java.time.Instant
import java.time.ZoneId
import java.time.format.DateTimeFormatter
import java.time.format.FormatStyle
import kotlin.math.abs
import kotlin.math.roundToInt

// The overview's numbers (StatsPages.swift): Usage, what was used over a range under its filters; Limits, what is left
// of each coding agent's account.

/**
 * "Usage and Limits", from the account menu (StatsPages.swift): what is left of each coding agent's account, which it
 * opens on, and what was used over a range, under its filters.
 */
@Composable
fun UsageLimitsSheet() {
    val model = LocalModel.current
    val stats = model.stats
    var usage by remember { mutableStateOf(false) }
    // Usage asks only while it shows, again for each state, and when the counts move (AppModel.workChanged).
    LaunchedEffect(model.now.epochSecond / 86400, usage, stats.period, stats.filter, stats.group) {
        stats.shown = usage
        if (usage) stats.load(model.api, Instant.now())
    }
    DisposableEffect(Unit) { onDispose { stats.shown = false } }
    NavStack(listOf(Unit), pop = {}) {
        Page(
            L("Usage and Limits"),
            leading = { BarButton("xmark", L("Close"), "close") { model.sheet = null } },
            principal = { Segmented(listOf(false to L("Limits"), true to L("Usage")), usage, id = "usage-limits-views") { usage = it } },
            onRefresh = { if (usage) stats.load(model.api, Instant.now()) else model.refreshLimits() },
        ) {
            item("page") {
                Box(Modifier.padding(start = 16.dp, end = 16.dp, top = 8.dp, bottom = 40.dp)) { if (usage) UsagePage() else LimitsPage() }
            }
        }
    }
}

/**
 * How the page is looked at, in one row (the range, what the bars are in parts of, and the button the filters are
 * behind; under it the filters in force), then a card a measure (sessions, tokens) with its number, its change against
 * the span before, its parts, its bars and its figures, then 18 weeks of tokens.
 */
@Composable
fun UsagePage() {
    val model = LocalModel.current
    val stats = model.stats
    // The part seen alone in the charts, the bar picked in them, and whether Other is opened to the parts in it.
    var solo by remember { mutableStateOf<String?>(null) }
    var picked by remember { mutableStateOf<Int?>(null) }
    var opened by remember { mutableStateOf(false) }
    val period = stats.period
    val res = stats.page(model.now)
    val page = usagePage(res, period, model.now)
    val choices = usageChoices(stats.answer(stats.menusRequest(model.now)), stats.filter)
    val weeks = stats.answer(stats.weeksRequest(model.now))
    // The last answer shows while a new state's is asked: one of another grouping has no parts to draw.
    val split = usageParts(res, period, stats.group, stats.filter, codingAgentIDs, model.machines.map { it.machineId })?.takeIf { it.all.isNotEmpty() }
    // Where splits into projects once one environment is chosen, or only one worked in the range.
    val byProject = stats.filter.machineId.isNotEmpty() || choices.machines.size == 1
    // What was picked in one state says nothing of another.
    LaunchedEffect(stats.group) {
        solo = null
        picked = null
        opened = false
    }
    LaunchedEffect(stats.period, stats.filter) { picked = null }
    val alone = { id: String -> solo = if (solo == id) null else id }

    fun measured(value: (Int, Long) -> Double): MeasureParts? {
        val s = split ?: return null
        fun row(p: UsagePart): MeasureParts.Row {
            val other = p.id == UsagePart.OTHER
            val name = if (other) L("Other") else when (s.by) {
                UsageParts.By.Agent -> agentTitle(p.id)
                UsageParts.By.Machine -> model.machineName(p.id)
                UsageParts.By.Project -> p.id
            }
            return MeasureParts.Row(p.id, name, if (p.color >= 0) p.color else if (p.id == solo && !other) -2 else -1, value(p.sessions, p.tokens), p.buckets.map { value(it.sessions, it.tokens) })
        }
        val all = s.all.map(::row)
        val drawn = s.drawn.map(::row)
        return MeasureParts(all, drawn, s.folded, if ((all + drawn).any { it.id == solo }) solo else null)
    }

    Column(verticalArrangement = Arrangement.spacedBy(10.dp)) {
        Controls(choices, byProject)
        MeasureHeading(L("Sessions"), page.sessionsDelta)
        MeasureCard(
            "usage-sessions", "${page.sessions}", L("sessions worked"), page.buckets.map { it.sessions.toDouble() }, page.now, period, loading = res == null,
            facts = listOf(L("Done") to "${page.done}", L("Failed") to L("%lld turns", page.failedTurns), L("Time at work") to durationText(page.busySeconds)),
            parts = measured { s, _ -> s.toDouble() }, whole = page.sessions.toDouble(), day = model.now,
            text = { "${it.toInt()}" }, said = { L("%lld sessions", it.toInt()) }, picked = picked, setPicked = { picked = it }, opened = opened, setOpened = { opened = it }, onSolo = alone,
        )
        MeasureHeading("Token", page.tokensDelta)
        MeasureCard(
            "usage-tokens", tokensText(page.tokens), "token", page.buckets.map { it.tokens.toDouble() }, page.now, period, loading = res == null,
            facts = listOf(L("Input") to tokensText(page.inputTokens), L("Output") to tokensText(page.outputTokens)),
            parts = measured { _, t -> t.toDouble() }, whole = page.tokens.toDouble(), day = model.now,
            text = { tokensText(it.toLong()) }, said = { "${tokensText(it.toLong())} token" }, picked = picked, setPicked = { picked = it }, opened = opened, setOpened = { opened = it }, onSolo = alone,
        )
        WeeksCard(weeks?.let { usageYear(it.turnsList, model.now, weeks = 18) })
        T(foot(res, model), Modifier.padding(horizontal = 4.dp).testTag("usage-foot"), style = Type.caption, color = colors.secondaryLabel)
    }
}

/** A measure's heading: its name, and its change against the span before. */
@Composable
private fun MeasureHeading(title: String, delta: Int?) {
    val model = LocalModel.current
    OverviewHeading(title, Modifier.padding(top = 6.dp)) {
        if (delta != null) {
            val prefix = when (model.stats.period) {
                WorkPeriod.Today -> L("Than yesterday at this time")
                WorkPeriod.Week -> L("Than the 7 days before")
                WorkPeriod.Month -> L("Than the 30 days before")
            }
            T("$prefix ${if (delta >= 0) "↑" else "↓"} ${abs(delta)}%", style = Type.footnote.copy(fontFeatureSettings = "tnum"))
        }
    }
}

private fun periodTitle(p: WorkPeriod) = when (p) {
    WorkPeriod.Today -> L("Today")
    WorkPeriod.Week -> L("7 Days")
    WorkPeriod.Month -> L("30 Days")
}

/**
 * How the page is looked at, in one row: what the bars are in parts of, then the range and the one button the filters
 * are behind. A filter in force is said under the row and let go by its cross.
 */
@Composable
private fun Controls(c: UsageChoices, byProject: Boolean) {
    val model = LocalModel.current
    val stats = model.stats
    val f = stats.filter
    val place = if (f.machineId.isEmpty()) "" else model.machineName(f.machineId) + (if (f.projectId.isEmpty()) "" else "/" + f.projectId)
    val inForce = listOfNotNull(
        if (f.agent.isEmpty()) null else Triple("agent", agentTitle(f.agent)) { stats.filter = stats.filter.copy(agent = "") },
        if (f.machineId.isEmpty()) null else Triple("place", place) { stats.filter = stats.filter.copy(machineId = "", projectId = "") },
        if (f.client.isEmpty()) null else Triple("client", model.senderName(f.client)) { stats.filter = stats.filter.copy(client = "") },
    )
    Column(verticalArrangement = Arrangement.spacedBy(10.dp)) {
        Row(horizontalArrangement = Arrangement.spacedBy(8.dp), verticalAlignment = Alignment.CenterVertically) {
            Segmented(
                listOf(
                    // Not split: every way shows the same totals, so the first is named for what it leaves out.
                    UsageGroup.Total to L("None · bars"),
                    UsageGroup.Agent to L("Agents · bars"),
                    UsageGroup.Place to if (byProject) L("Projects · bars") else L("Machines · bars"),
                ),
                stats.group, Modifier.weight(1f), id = "usage-group",
            ) { stats.group = it }
            PullDownMenu({
                WorkPeriod.entries.map { p -> MenuItem.Action(periodTitle(p), checked = stats.period == p) { stats.period = p } }
            }) { open ->
                Chip(periodTitle(stats.period), Modifier.tap(id = "filter-range", onClick = open))
            }
            PullDownMenu({ filterMenus(c, model) }) { open ->
                Row(
                    Modifier.heightIn(min = 32.dp).widthIn(min = 32.dp)
                        .background(if (inForce.isEmpty()) colors.secondaryGroupedBackground else colors.accent.copy(alpha = 0.14f), Capsule)
                        .tap(id = "filters", label = L("Filters"), onClick = open).padding(horizontal = 9.dp),
                    horizontalArrangement = Arrangement.spacedBy(4.dp, Alignment.CenterHorizontally),
                    verticalAlignment = Alignment.CenterVertically,
                ) {
                    val tint = if (inForce.isEmpty()) colors.label else colors.accent
                    Sym("line.3.horizontal.decrease", 16.dp, color = tint)
                    if (inForce.isNotEmpty()) T("${inForce.size}", style = Type.subheadline.weight(FontWeight.SemiBold), color = tint)
                }
            }
        }
        if (inForce.isNotEmpty()) {
            Row(Modifier.horizontalScroll(rememberScrollState()), horizontalArrangement = Arrangement.spacedBy(6.dp)) {
                for ((id, name, clear) in inForce) {
                    Row(
                        Modifier.height(32.dp).background(colors.accent.copy(alpha = 0.14f), Capsule)
                            .tap(id = "filter-in-force-$id", label = L("Remove %@", name), onClick = clear).padding(horizontal = 10.dp),
                        horizontalArrangement = Arrangement.spacedBy(6.dp),
                        verticalAlignment = Alignment.CenterVertically,
                    ) {
                        T(name, style = Type.subheadline, color = colors.accent, maxLines = 1)
                        Sym("xmark", 10.dp, color = colors.accent)
                    }
                }
            }
        }
    }
}

@Composable
private fun Chip(title: String, modifier: Modifier = Modifier) {
    Row(
        Modifier.height(32.dp).background(colors.secondaryGroupedBackground, Capsule).then(modifier).padding(horizontal = 10.dp),
        horizontalArrangement = Arrangement.spacedBy(3.dp),
        verticalAlignment = Alignment.CenterVertically,
    ) {
        T(title, style = Type.subheadline, maxLines = 1)
        Sym("chevron.down", 10.dp, color = colors.label)
    }
}

/** The three filters, a menu each inside the one button's: the coding agent, where and the sender; each says under its name what is chosen. */
private fun filterMenus(c: UsageChoices, model: io.hermesh.android.AppModel): List<MenuItem> {
    val stats = model.stats
    val f = stats.filter
    fun counts(x: UsageChoice) = if (x.sessions == 0 && x.tokens == 0L) L("No sessions") else L("%lld sessions · %@ token", x.sessions, tokensText(x.tokens))
    return listOf(
        MenuItem.Sub(
            L("Agent Provider"),
            listOf(MenuItem.Action(L("All"), checked = f.agent.isEmpty()) { stats.filter = stats.filter.copy(agent = "") }, MenuItem.Divider) +
                c.agents.map { a -> MenuItem.Action(agentTitle(a.id), subtitle = counts(a), checked = a.id == f.agent) { stats.filter = stats.filter.copy(agent = a.id) } },
            symbol = if (f.agent.isNotEmpty()) "checkmark" else null,
            subtitle = if (f.agent.isEmpty()) L("All") else agentTitle(f.agent),
            id = "filter-agent",
        ),
        MenuItem.Sub(
            L("Environment / Project"),
            listOf(MenuItem.Action(L("All"), checked = f.machineId.isEmpty()) { stats.filter = stats.filter.copy(machineId = "", projectId = "") }, MenuItem.Divider) +
                c.machines.map { m ->
                    MenuItem.Sub(
                        model.machineName(m.id),
                        listOf(MenuItem.Action(L("All Projects"), subtitle = counts(m), checked = f.machineId == m.id && f.projectId.isEmpty()) { stats.filter = stats.filter.copy(machineId = m.id, projectId = "") }, MenuItem.Divider) +
                            m.projects.map { p ->
                                MenuItem.Action(p.id, subtitle = counts(p), checked = f.machineId == m.id && f.projectId == p.id) { stats.filter = stats.filter.copy(machineId = m.id, projectId = p.id) }
                            },
                        symbol = if (f.machineId == m.id) "checkmark" else null,
                        subtitle = counts(m),
                    )
                },
            symbol = if (f.machineId.isNotEmpty()) "checkmark" else null,
            subtitle = if (f.machineId.isEmpty()) L("All") else model.machineName(f.machineId) + (if (f.projectId.isEmpty()) "" else "/" + f.projectId),
            id = "filter-place",
        ),
        MenuItem.Sub(
            L("Sender"),
            listOf(MenuItem.Action(L("All"), checked = f.client.isEmpty()) { stats.filter = stats.filter.copy(client = "") }, MenuItem.Divider) +
                c.clients.map { s -> MenuItem.Action(model.senderName(s.id), subtitle = counts(s), checked = s.id == f.client) { stats.filter = stats.filter.copy(client = s.id) } },
            symbol = if (f.client.isNotEmpty()) "checkmark" else null,
            subtitle = if (f.client.isEmpty()) L("All") else model.senderName(f.client),
            id = "filter-client",
        ),
    )
}

/** Under the cards: that input tokens include caches, and machines counted only up to their last sync. */
private fun foot(res: Local.QueryWorkResponse?, model: io.hermesh.android.AppModel): String {
    var out = L("Input includes each provider’s cache reads and writes.")
    val sources = res?.sourcesList ?: emptyList()
    val syncing = sources.filter { it.syncing }.map { model.machineName(it.machineId) }
    val behind = sources.filter { !it.live && !it.syncing && it.hasSyncedAt() }
    val oldest = behind.mapNotNull { dateOf(it.syncedAt) }.minOrNull()
    if (syncing.isNotEmpty()) {
        out += " " + L("Syncing %@’s work…", listText(syncing))
    } else if (oldest != null) {
        val at = DateTimeFormatter.ofLocalizedDateTime(FormatStyle.MEDIUM, FormatStyle.SHORT).withLocale(Formats.locale).withZone(ZoneId.systemDefault()).format(oldest)
        out += " " + L("%@ counted up to %@", listText(behind.map { model.machineName(it.machineId) }), at)
    }
    return out
}

/** "20 hr 8 min" of work. */
fun durationText(seconds: Long): String {
    val m = (seconds / 60.0).roundToInt()
    if (m < 1) return L("Under 1 min")
    if (m < 60) return L("%lld min", m)
    return if (m % 60 == 0) L("%lld hr", m / 60) else L("%lld hr %lld min", m / 60, m % 60)
}

/** The colours the parts are told apart by: the Mac's six (overview.css --us-s1…), in light and in dark. */
private val partColors = listOf(0x2A78D6 to 0x3987E5, 0xEB6834 to 0xD95926, 0x1BAF7A to 0x199E70, 0xEDA100 to 0xC98500, 0xE87BA4 to 0xD55181, 0x008300 to 0x0CA30C)

private fun rgb(v: Int) = Color(0xFF000000.toInt() or v)

/** A part's colour: one of the six; -1 Other's grey; -2 the accent (one among Other seen alone). */
@Composable
private fun partColor(i: Int): Color = when {
    i == -2 -> colors.accent
    i < 0 -> if (colors.dark) rgb(0x6E6E75) else rgb(0xA1A1A8)
    else -> partColors[i % partColors.size].let { rgb(if (colors.dark) it.second else it.first) }
}

/** A measure's parts as its card draws them: every one (the busiest first), those the bars are coloured by, how many are added up as Other, and the one seen alone. */
data class MeasureParts(val all: List<Row>, val drawn: List<Row>, val folded: Int, val solo: String?) {
    /** color: a part colour index (partColor). */
    data class Row(val id: String, val name: String, val color: Int, val value: Double, val buckets: List<Double>)

    val alone: Row? get() = solo?.let { id -> (all + drawn).firstOrNull { it.id == id } }
}

private const val CHART_HEIGHT = 72

/**
 * A measure: its number and unit, its parts when it is in parts, its bars an hour or a day, the axis under them, and
 * its figures. Whole, a bar is ink grey (now in the accent, to come faint); in parts, its parts one on another, the
 * busiest at its foot, each in its colour. A part tapped is seen alone; Other opens in place to the parts in it. A bar
 * tapped (or, held, the one under the finger) says over itself what it stands for.
 */
@Composable
private fun MeasureCard(
    id: String,
    big: String,
    unit: String,
    values: List<Double>,
    now: Int,
    period: WorkPeriod,
    loading: Boolean,
    facts: List<Pair<String, String>>,
    parts: MeasureParts?,
    whole: Double,
    day: Instant,
    text: (Double) -> String,
    said: (Double) -> String,
    picked: Int?,
    setPicked: (Int?) -> Unit,
    opened: Boolean,
    setOpened: (Boolean) -> Unit,
    onSolo: (String) -> Unit,
) {
    val top = maxOf(values.maxOrNull() ?: 0.0, 1.0)
    Column(
        Modifier.fillMaxWidth().background(colors.secondaryGroupedBackground, Rounded(26.dp)).padding(start = 18.dp, end = 18.dp, top = 16.dp, bottom = 14.dp).testTag(id),
        verticalArrangement = Arrangement.spacedBy(14.dp),
    ) {
        Row(Modifier.testTag("$id-big").semantics(mergeDescendants = true) {}.alpha(if (loading) 0f else 1f), horizontalArrangement = Arrangement.spacedBy(8.dp), verticalAlignment = Alignment.Bottom) {
            T(big, Modifier.alignByBaseline(), style = Type.body.size(48.sp).copy(fontWeight = FontWeight.Bold, fontFeatureSettings = "tnum"), maxLines = 1)
            T(unit, Modifier.alignByBaseline(), style = Type.body, color = colors.secondaryLabel, maxLines = 1)
        }
        if (parts != null && !loading) Legend(id, parts, whole, text, said, opened, setOpened, onSolo)
        Chart(id, values, top, now, period, loading, parts, day, text, said, picked, setPicked)
        if (period.hourly) HourAxis(now) else DayAxis(period, day)
        Box(Modifier.fillMaxWidth().height(0.5.dp).background(colors.separator))
        Row(Modifier.alpha(if (loading) 0.3f else 1f), horizontalArrangement = Arrangement.spacedBy(8.dp)) {
            for ((k, v) in facts) {
                Column(Modifier.weight(1f).semantics(mergeDescendants = true) {}, verticalArrangement = Arrangement.spacedBy(2.dp)) {
                    T(k, style = Type.caption, color = colors.secondaryLabel)
                    T(v, style = Type.callout.copy(fontWeight = FontWeight.SemiBold, fontFeatureSettings = "tnum"), maxLines = 1)
                }
            }
        }
    }
}

@Composable
private fun Chart(
    id: String,
    values: List<Double>,
    top: Double,
    now: Int,
    period: WorkPeriod,
    loading: Boolean,
    parts: MeasureParts?,
    day: Instant,
    text: (Double) -> String,
    said: (Double) -> String,
    picked: Int?,
    setPicked: (Int?) -> Unit,
) {
    val p = colors
    val grey = skeletonGrey
    val partCols = (parts?.all.orEmpty() + parts?.drawn.orEmpty()).associate { it.id to it.color }.mapValues { partColor(it.value) }
    BoxWithConstraints(Modifier.fillMaxWidth().height(CHART_HEIGHT.dp)) {
        val widthPx = constraints.maxWidth.toFloat()
        val n = values.size.coerceAtLeast(1)
        fun index(x: Float): Int = (x / widthPx.coerceAtLeast(1f) * n).toInt().coerceIn(0, maxOf(minOf(now, n - 1), 0))
        Canvas(
            Modifier.fillMaxWidth().height(CHART_HEIGHT.dp)
                .pointerInput(n, now, picked) {
                    detectTapGestures { o -> val i = index(o.x); setPicked(if (picked == i) null else i) }
                }
                .pointerInput(n, now) {
                    detectDragGesturesAfterLongPress(onDragStart = { setPicked(index(it.x)) }) { change, _ -> setPicked(index(change.position.x)) }
                },
        ) {
            val k = density
            val gap = (if (period == WorkPeriod.Month) 2 else if (period == WorkPeriod.Week) 8 else 3) * k
            val bw = (size.width - gap * (n - 1)) / n
            val radius = (if (period == WorkPeriod.Week) 5 else 3) * k
            val h = size.height
            for (i in values.indices) {
                val x = i * (bw + gap)
                val dim = if (picked != null && picked != i) 0.35f else 1f
                fun stub(c: Color) = drawRoundRect(c.copy(alpha = c.alpha * dim), Offset(x, h - 3 * k), Size(bw, 3 * k), CornerRadius(radius))
                if (loading || i > now) {
                    stub(if (loading) grey else p.quaternaryLabel)
                    continue
                }
                if (parts != null) {
                    val shown = (parts.alone?.let { listOf(it) } ?: parts.drawn).filter { i < it.buckets.size && it.buckets[i] > 0 }
                    val v = shown.sumOf { it.buckets[i] }
                    if (v <= 0) {
                        stub(p.quaternaryLabel)
                        continue
                    }
                    val bh = maxOf(3 * k, (v / top).toFloat() * h)
                    val hair = 1.5f * k
                    val room = maxOf(bh - hair * (shown.size - 1), 1f)
                    // The busiest at the foot; rounded as one bar.
                    clipBar(x, h - bh, bw, bh, radius) {
                        var y = h
                        for (part in shown) {
                            val ph = room * (part.buckets[i] / v).toFloat()
                            drawRect((partCols[part.id] ?: Color.Gray).let { it.copy(alpha = it.alpha * dim) }, Offset(x, y - ph), Size(bw, ph))
                            y -= ph + hair
                        }
                    }
                } else {
                    val c = if (i == now) p.accent else p.label.copy(alpha = 0.32f)
                    val bh = maxOf(3 * k, (values[i] / top).toFloat() * h)
                    drawRoundRect(c.copy(alpha = c.alpha * dim), Offset(x, h - bh), Size(bw, bh), CornerRadius(radius))
                }
            }
        }
        val i = picked
        if (i != null && i <= now && i < values.size && !loading) {
            var callout by remember { mutableStateOf(IntSize.Zero) }
            val density = LocalDensity.current
            val x = widthPx * (i + 0.5f) / n
            val left = (x - callout.width / 2f).coerceIn(0f, maxOf(widthPx - callout.width, 0f))
            Box(
                Modifier.offset { IntOffset(left.roundToInt(), -callout.height - with(density) { 8.dp.roundToPx() }) }
                    .widthIn(max = with(density) { widthPx.toDp() })
                    .wrapContentHeight(Alignment.Top, unbounded = true)
                    .onSizeChanged { callout = it }
                    .testTag("$id-callout"),
            ) { Callout(i, values, parts, partCols, day, period, text, said) }
        }
    }
}

private inline fun androidx.compose.ui.graphics.drawscope.DrawScope.clipBar(x: Float, y: Float, w: Float, h: Float, r: Float, block: androidx.compose.ui.graphics.drawscope.DrawScope.() -> Unit) {
    val path = androidx.compose.ui.graphics.Path().apply { addRoundRect(androidx.compose.ui.geometry.RoundRect(x, y, x + w, y + h, CornerRadius(r))) }
    drawContext.canvas.save()
    drawContext.canvas.clipPath(path)
    block()
    drawContext.canvas.restore()
}

/** What a picked bar stands for: its whole, when, and each part that has any; with one part seen alone, that part's. */
@Composable
private fun Callout(i: Int, values: List<Double>, parts: MeasureParts?, partCols: Map<String, Color>, day: Instant, period: WorkPeriod, text: (Double) -> String, said: (Double) -> String) {
    val alone = parts?.alone
    val rows = if (alone == null) (parts?.drawn ?: emptyList()).filter { i < it.buckets.size && it.buckets[i] > 0 } else emptyList()
    Column(
        Modifier.width(IntrinsicSize.Max).shadow(12.dp, Rounded(13.dp), ambientColor = Color.Black.copy(alpha = 0.2f), spotColor = Color.Black.copy(alpha = 0.2f))
            .background(if (colors.dark) rgb(0x2C2C2E) else Color.White, Rounded(13.dp)).padding(horizontal = 11.dp, vertical = 8.dp)
            .semantics(mergeDescendants = true) {},
    ) {
        T(said(alone?.buckets?.getOrNull(i) ?: values[i]), style = Type.subheadline.copy(fontWeight = FontWeight.SemiBold, fontFeatureSettings = "tnum"))
        T((alone?.let { it.name + " · " } ?: "") + barWhen(i, day, period), style = Type.caption.copy(fontFeatureSettings = "tnum"), color = colors.secondaryLabel)
        if (rows.isNotEmpty()) {
            Box(Modifier.padding(vertical = 6.dp).fillMaxWidth().height(0.5.dp).background(colors.separator))
            for (r in rows) {
                Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.spacedBy(16.dp), verticalAlignment = Alignment.CenterVertically) {
                    Row(Modifier.weight(1f), horizontalArrangement = Arrangement.spacedBy(6.dp), verticalAlignment = Alignment.CenterVertically) {
                        Box(Modifier.size(8.dp).background(partCols[r.id] ?: Color.Gray, Rounded(2.5.dp)))
                        T(r.name, style = Type.footnote, maxLines = 2)
                    }
                    T(text(r.buckets[i]), style = Type.footnote.copy(fontWeight = FontWeight.SemiBold, fontFeatureSettings = "tnum"), maxLines = 1)
                }
            }
        }
    }
}

/** The hour or the day of a bar: "14:00–15:00", "Nov 23, Mon". */
private fun barWhen(i: Int, day: Instant, period: WorkPeriod): String {
    if (period.hourly) return "$i:00–${i + 1}:00"
    val d = period.firstDay(day).plusDays(i.toLong())
    return DateTimeFormatter.ofPattern(android.text.format.DateFormat.getBestDateTimePattern(Formats.locale, "MMMdEEE"), Formats.locale).format(d)
}

/**
 * The parts with their number and share, one row a part: full names wrap instead of truncating, while numbers stay
 * aligned on the trailing edge. Many: the busiest and Other, which opens in place to every part; those in it are grey.
 */
@Composable
private fun Legend(id: String, parts: MeasureParts, whole: Double, text: (Double) -> String, said: (Double) -> String, opened: Boolean, setOpened: (Boolean) -> Unit, onSolo: (String) -> Unit) {
    val other = parts.drawn.firstOrNull { it.id == UsagePart.OTHER }
    val shown = if (other != null && opened) parts.all else parts.drawn.filter { it.id != UsagePart.OTHER }
    fun share(v: Double) = if (whole > 0) "${(v / whole * 100).roundToInt()}%" else ""
    // Drawn 4 higher than the card's spacing puts it (iOS's .padding(.top, -4)).
    Column(Modifier.pullUp(4.dp).outset(8.dp).animateContentSize(), verticalArrangement = Arrangement.spacedBy(2.dp)) {
        for (pt in shown) {
            val on = parts.solo == pt.id
            Box(
                Modifier.alpha(if (parts.solo != null && !on) 0.4f else 1f)
                    .tap(id = "$id-part-${pt.id}") { onSolo(pt.id) }
                    .semantics(mergeDescendants = true) {
                        contentDescription = "${pt.name}, ${said(pt.value)}, ${share(pt.value)}"
                        selected = on
                    },
            ) { Cell(pt.color, pt.name, text(pt.value), share(pt.value), on) }
        }
        if (other != null) {
            if (opened) {
                Row(
                    Modifier.fillMaxWidth().heightIn(min = 34.dp).tap(id = "$id-others") { setOpened(false) },
                    horizontalArrangement = Arrangement.spacedBy(4.dp, Alignment.CenterHorizontally),
                    verticalAlignment = Alignment.CenterVertically,
                ) {
                    T(L("Show Less"), style = Type.subheadline, color = colors.accent)
                    Sym("chevron.up", 10.dp, color = colors.accent)
                }
            } else {
                Box(Modifier.tap(id = "$id-others") { setOpened(true) }) { Cell(other.color, L("%lld others", parts.folded), text(other.value), share(other.value), false, more = true) }
            }
        }
    }
}

@Composable
private fun Cell(color: Int, name: String, number: String, share: String, on: Boolean, more: Boolean = false) {
    Row(
        Modifier.fillMaxWidth().heightIn(min = 34.dp).background(if (on) colors.tertiaryFill else Color.Transparent, Rounded(10.dp)).padding(horizontal = 8.dp, vertical = 6.dp),
        horizontalArrangement = Arrangement.spacedBy(6.dp),
        verticalAlignment = Alignment.CenterVertically,
    ) {
        Box(Modifier.size(9.dp).background(partColor(color), Rounded(2.5.dp)))
        if (more) {
            Row(Modifier.weight(1f), horizontalArrangement = Arrangement.spacedBy(4.dp), verticalAlignment = Alignment.CenterVertically) {
                T(name, style = Type.subheadline, maxLines = 1)
                Sym("chevron.down", 10.dp, color = colors.tertiaryLabel)
            }
        } else {
            T(name, Modifier.weight(1f), style = Type.subheadline, maxLines = 3)
        }
        Spacer(Modifier.size(2.dp))
        T(number, style = Type.subheadline.copy(fontWeight = FontWeight.SemiBold, fontFeatureSettings = "tnum"), maxLines = 1)
        T(share, Modifier.widthIn(min = 34.dp), style = Type.caption.copy(fontFeatureSettings = "tnum"), color = colors.secondaryLabel, maxLines = 1, align = androidx.compose.ui.text.style.TextAlign.End)
    }
}

/** Under the days of a range: its first, its middle and today. */
@Composable
private fun DayAxis(period: WorkPeriod, now: Instant) {
    val first = period.firstDay(now)
    val mid = first.plusDays((period.days / 2).toLong())
    val f = DateTimeFormatter.ofPattern(android.text.format.DateFormat.getBestDateTimePattern(Formats.locale, "MMMd"), Formats.locale)
    val style = Type.caption2.copy(fontFeatureSettings = "tnum")
    Row(Modifier.fillMaxWidth().height(12.dp), verticalAlignment = Alignment.CenterVertically) {
        T(f.format(first), style = style, color = colors.tertiaryLabel)
        Spacer(Modifier.weight(1f))
        T(f.format(mid), style = style, color = colors.tertiaryLabel)
        Spacer(Modifier.weight(1f))
        T(L("Today"), style = style, color = colors.accent)
    }
}

/** Under the hours: midnight, every six hours and now, where they don't crowd each other. */
@Composable
private fun HourAxis(hour: Int) {
    val style = Type.caption2.copy(fontFeatureSettings = "tnum")
    BoxWithConstraints(Modifier.fillMaxWidth().height(12.dp)) {
        val w = maxWidth.value
        val now = w * (hour + 0.5f) / 24
        @Composable
        fun at(x: Float, label: String, color: Color) {
            var tw by remember { mutableStateOf(0) }
            val d = LocalDensity.current
            Box(Modifier.offset { IntOffset((with(d) { x.coerceIn(14f, w - 14f).dp.roundToPx() } - tw / 2), 0) }.onSizeChanged { tw = it.width }) {
                T(label, style = style, color = color, maxLines = 1)
            }
        }
        for (mark in listOf(0, 6, 12, 18, 24)) {
            val x = w * mark / 24
            if (abs(x - now) > 30) at(x, if (mark == 0 || mark == 24) L("%lld h", mark) else "$mark", colors.tertiaryLabel)
        }
        at(now, L("Now"), colors.accent)
    }
}

/** 18 weeks of tokens by day, under the filters, with the active days and the streak. */
@Composable
private fun WeeksCard(usage: UsageYear?) {
    val grey = skeletonGrey
    val accent = colors.accent
    Column(verticalArrangement = Arrangement.spacedBy(10.dp)) {
        OverviewHeading(L("Last 18 Weeks"), Modifier.padding(top = 6.dp)) {
            if (usage != null) T(L("%lld active days · %lld-day streak", usage.active, usage.streak), style = Type.footnote.copy(fontFeatureSettings = "tnum"))
        }
        val weeks = usage?.weeks ?: 18
        Box(
            Modifier.fillMaxWidth().background(colors.secondaryGroupedBackground, Rounded(26.dp)).padding(14.dp)
                .semantics { contentDescription = L("Usage over the last %lld weeks", weeks) }.testTag("usage-weeks"),
        ) {
            Canvas(Modifier.fillMaxWidth().aspectRatio(weeks / 7f)) {
                val gap = 3 * density
                val cell = (size.width - gap * (weeks - 1)) / weeks
                for (col in 0 until weeks) for (row in 0 until 7) {
                    val c = if (usage == null) grey else usage.cells.getOrNull(col * 7 + row)?.let { accent.copy(alpha = listOf(0.1f, 0.3f, 0.5f, 0.75f, 1f)[it.level]) } ?: continue
                    drawRoundRect(c, Offset(col * (cell + gap), row * (cell + gap)), Size(cell, cell), CornerRadius(2.5f * density))
                }
            }
        }
    }
}

// Limits

/** What each coding agent last said of its account's rate limits (§7.4): a card an agent, the one with the least left first; a row a window. */
@Composable
fun LimitsPage() {
    val model = LocalModel.current
    val cards = agentLimits(model.machines.map { MachineAgents(it.machineId, it.status.agentsList) }, model.now)
    LaunchedEffect(Unit) { model.refreshLimits() }
    Column(verticalArrangement = Arrangement.spacedBy(10.dp)) {
        for (c in cards) LimitsCard(c)
        T(
            L("Each provider gives its own limits: each computer asks Claude Code, Codex and Antigravity when it checks its agents, and running a task updates them too. Hermesh only passes them on and doesn’t read your accounts."),
            Modifier.padding(horizontal = 4.dp), style = Type.caption, color = colors.secondaryLabel,
        )
    }
}

/** The agents that report their limits (the others never will). */
private val reporting = setOf("claude", "codex", "antigravity")

/** Harnesses without an official compliant quota query API. */
private val googleHarnesses = setOf("gemini")

@Composable
private fun LimitsCard(c: AgentLimitsCard) {
    val model = LocalModel.current
    val showReported = c.observedAt != null && (c.agent !in googleHarnesses || c.windows.isNotEmpty())
    Column(
        Modifier.fillMaxWidth().background(colors.secondaryGroupedBackground, Rounded(26.dp)).padding(16.dp).testTag("limits-${c.agent}"),
        verticalArrangement = Arrangement.spacedBy(14.dp),
    ) {
        Row(horizontalArrangement = Arrangement.spacedBy(10.dp), verticalAlignment = Alignment.CenterVertically) {
            AgentLogo(c.agent, 30.dp)
            Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(1.dp)) {
                T(agentTitle(c.agent), style = Type.headline)
                if (showReported) T(L("Reported by %@ · %@", model.machineName(c.machineId), c.observedAt?.let { agoText(it, model.now) } ?: ""), style = Type.caption, color = colors.secondaryLabel, maxLines = 1)
            }
            // What the account is, always: a window running low is said by its own row.
            if (c.plan.isNotEmpty()) {
                Box(Modifier.height(24.dp).background(colors.tertiaryFill, Capsule).padding(horizontal = 8.dp), contentAlignment = Alignment.Center) {
                    T(c.plan.replaceFirstChar { it.uppercase() }, style = Type.caption.weight(FontWeight.Medium), color = colors.secondaryLabel)
                }
            }
        }
        if (c.windows.isEmpty()) {
            T(
                when {
                    c.agent in googleHarnesses -> L("No official compliant quota query supported yet")
                    c.stale -> L("Its windows have reset; updates after the next check or run")
                    c.agent in reporting -> L("Not read yet; shows once it’s signed in with a subscription")
                    else -> L("It doesn’t report its limits")
                },
                style = Type.subheadline, color = colors.secondaryLabel,
            )
        }
        for (w in c.windows) {
            // An agent that counts groups of models apart: each group's name over its windows.
            if (w.group.isNotEmpty() && w.id == c.windows.firstOrNull { it.group == w.group }?.id) {
                T(w.group, Modifier.padding(top = if (w.id == c.windows.first().id) 0.dp else 4.dp), style = Type.subheadline.weight(FontWeight.SemiBold))
            }
            val low = w.left <= LIMIT_LOW
            Column(
                Modifier.semantics(mergeDescendants = true) {}.testTag(if (w.group.isEmpty()) "limit-${c.agent}-${w.minutes}" else "limit-${c.agent}-${w.group}-${w.minutes}"),
                verticalArrangement = Arrangement.spacedBy(6.dp),
            ) {
                Row(verticalAlignment = Alignment.Bottom) {
                    T(windowName(w.minutes), Modifier.weight(1f).alignByBaseline(), style = Type.subheadline.weight(FontWeight.Medium))
                    T(L("Left"), Modifier.alignByBaseline().padding(end = 8.dp), style = Type.footnote, color = colors.secondaryLabel)
                    T("${w.left}%", Modifier.alignByBaseline(), style = Type.title3.copy(fontWeight = FontWeight.Bold, fontFeatureSettings = "tnum"), color = if (low) colors.orange else colors.label)
                }
                Box(Modifier.fillMaxWidth().height(6.dp).clip(Capsule).background(colors.tertiaryFill)) {
                    Box(Modifier.fillMaxWidth(w.left / 100f).height(6.dp).background(if (low) colors.orange else colors.label.copy(alpha = 0.4f), Capsule))
                }
                T(resetText(w, model.now), style = Type.caption.copy(fontFeatureSettings = "tnum"), color = colors.secondaryLabel)
            }
        }
    }
}

/** "5-Hour Window", "Weekly Window". */
fun windowName(minutes: Int): String = when {
    minutes == 300 -> L("5-Hour Window")
    minutes == 10080 -> L("Weekly Window")
    minutes < 1440 -> L("%lld-Hour Window", minutes / 60)
    else -> L("%lld-Day Window", minutes / 1440)
}

/**
 * "Resets at 16:40", or on another day "Resets Thu 09:00"; for a window of a day or less, with how long is left. One
 * not started: that it counts from its first use.
 */
fun resetText(w: LimitShown, now: Instant): String {
    val resets = w.resetsAt ?: return L("Starts counting when first used")
    val zone = ZoneId.systemDefault()
    val time = DateTimeFormatter.ofPattern("HH:mm").format(resets.atZone(zone))
    val at = if (resets.atZone(zone).toLocalDate() == now.atZone(zone).toLocalDate()) L("Resets at %@", time)
    else L("Resets %@ %@", DateTimeFormatter.ofPattern("EEE", Formats.locale).format(resets.atZone(zone)), time)
    if (w.minutes > 1440) return at
    val m = maxOf(1, Math.ceil(Duration.between(now, resets).seconds / 60.0).toInt())
    val left = if (m < 60) L("%lld min left", m) else if (m % 60 == 0) L("%lld hr left", m / 60) else L("%lld hr %lld min left", m / 60, m % 60)
    return "$at · $left"
}

/** Wider than the space given by h at either side (a negative padding). */
private fun Modifier.outset(h: androidx.compose.ui.unit.Dp): Modifier = layout { m, c ->
    val p = h.roundToPx()
    val placeable = m.measure(c.copy(minWidth = c.maxWidth + 2 * p, maxWidth = c.maxWidth + 2 * p))
    layout(c.maxWidth, placeable.height) { placeable.place(-p, 0) }
}

/** Drawn the given amount higher, and that much shorter to what follows (a negative top padding). */
private fun Modifier.pullUp(top: androidx.compose.ui.unit.Dp): Modifier = layout { m, c ->
    val t = top.roundToPx()
    val placeable = m.measure(c)
    layout(placeable.width, maxOf(placeable.height - t, 0)) { placeable.place(0, -t) }
}
