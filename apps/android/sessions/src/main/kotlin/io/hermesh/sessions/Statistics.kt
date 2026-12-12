package io.hermesh.sessions

import hermesh.local.v1.Local
import hermesh.machine.v1.Machine
import java.time.Instant
import java.time.ZoneId

// The statistics (docs/overview-usage.md §6, §7): Usage asks three questions of QueryWork for a range and a filter,
// and Limits shows what each coding agent last said of its account's rate limits. A port of
// HermeshSessions/Statistics.swift (the Mac's are packages/core's usage.ts and limits.ts, by the same rules).

/** Only one agent's, one environment's (or one of its projects'), one sender's work; an empty field: any. */
data class UsageFilter(val agent: String = "", val machineId: String = "", val projectId: String = "", val client: String = "") {
    internal val group: Local.WorkGroup
        get() = Local.WorkGroup.newBuilder().setAgent(agent).setMachineId(machineId).setProjectId(projectId).setClient(client).build()
}

/** What the page's bars are in parts of: the total, the agents, or where. In the order the control shows them. */
enum class UsageGroup(val raw: String) { Total("total"), Agent("agent"), Place("place") }

/** The page's question: the range ending today by hour (Today) or day, under the filter, with the span before it. */
fun usagePageRequest(period: WorkPeriod, filter: UsageFilter, group: UsageGroup = UsageGroup.Total, now: Instant, zone: ZoneId = ZoneId.systemDefault()): Local.QueryWorkRequest {
    val r = Local.QueryWorkRequest.newBuilder().setTimeZone(zone.id).setFirstDay(dayKey(period.firstDay(now, zone))).setDays(period.days)
        .setBucket(if (period.hourly) Local.WorkBucket.WORK_BUCKET_HOUR else Local.WorkBucket.WORK_BUCKET_DAY).setFilter(filter.group).setPrevious(true)
    when (group) {
        UsageGroup.Agent -> r.addGroupBy(Local.WorkDimension.WORK_DIMENSION_AGENT)
        UsageGroup.Place -> r.addGroupBy(Local.WorkDimension.WORK_DIMENSION_MACHINE).addGroupBy(Local.WorkDimension.WORK_DIMENSION_PROJECT)
        UsageGroup.Total -> {}
    }
    return r.build()
}

/** The menus' question: the range's totals by all four dimensions, not filtered. */
fun usageMenusRequest(period: WorkPeriod, now: Instant, zone: ZoneId = ZoneId.systemDefault()): Local.QueryWorkRequest =
    Local.QueryWorkRequest.newBuilder().setTimeZone(zone.id).setFirstDay(dayKey(period.firstDay(now, zone))).setDays(period.days)
        .setBucket(Local.WorkBucket.WORK_BUCKET_NONE)
        .addAllGroupBy(
            listOf(
                Local.WorkDimension.WORK_DIMENSION_CLIENT, Local.WorkDimension.WORK_DIMENSION_AGENT,
                Local.WorkDimension.WORK_DIMENSION_MACHINE, Local.WorkDimension.WORK_DIMENSION_PROJECT,
            ),
        ).build()

/** The weeks' question: usageRequest's days of turns alone, under the filter (usageYear reads the answer). */
fun usageWeeksRequest(filter: UsageFilter, now: Instant, weeks: Int = 18, zone: ZoneId = ZoneId.systemDefault()): Local.QueryWorkRequest =
    usageRequest(now, weeks, zone).toBuilder().setFilter(filter.group).setTurnsOnly(true).build()

/** What the Usage page shows from the answer to usagePageRequest. */
data class UsagePage(
    /** Each hour of today or day of the range: sessions at work in it and the tokens of the turns that ended in it. */
    val buckets: List<UsageBucket>,
    /** The bucket now is in: the hour, or the last day. Those after it have not come. */
    val now: Int,
    /** Sessions at work in the range (each once), and of them those done now. */
    val sessions: Int,
    val done: Int,
    val failedTurns: Int,
    val busySeconds: Long,
    val inputTokens: Long,
    val outputTokens: Long,
    /** Against the span before, in percent; null when nothing was counted in it. */
    val sessionsDelta: Int?,
    val tokensDelta: Int?,
) {
    val tokens get() = inputTokens + outputTokens
}

data class UsageBucket(val sessions: Int = 0, val tokens: Long = 0)

fun usagePage(res: Local.QueryWorkResponse?, period: WorkPeriod, now: Instant, zone: ZoneId = ZoneId.systemDefault()): UsagePage {
    val n = if (period.hourly) 24 else period.days
    val sessionsAt = IntArray(n)
    val tokensAt = LongArray(n)
    for (x in res?.sessionsList ?: emptyList()) if (x.bucket < n) sessionsAt[x.bucket] += x.sessions
    for (x in res?.turnsList ?: emptyList()) if (x.bucket < n) tokensAt[x.bucket] += x.inputTokens + x.outputTokens
    val rangeSessions = res?.rangeSessionsList ?: emptyList()
    val rangeTurns = res?.rangeTurnsList ?: emptyList()
    val sessions = rangeSessions.sumOf { it.sessions }
    val input = rangeTurns.sumOf { it.inputTokens }
    val output = rangeTurns.sumOf { it.outputTokens }
    val before = (res?.previousSessionsList ?: emptyList()).sumOf { it.sessions }
    val tokensBefore = (res?.previousTurnsList ?: emptyList()).sumOf { it.inputTokens + it.outputTokens }
    fun delta(cur: Double, prev: Double): Int? = if (prev > 0) roundAway((cur - prev) / prev * 100).toInt() else null
    return UsagePage(
        buckets = (0 until n).map { UsageBucket(sessionsAt[it], tokensAt[it]) },
        now = if (period.hourly) now.atZone(zone).hour else n - 1,
        sessions = sessions,
        done = rangeSessions.sumOf { it.done },
        failedTurns = rangeTurns.sumOf { it.failedTurns },
        busySeconds = rangeTurns.sumOf { it.busySeconds },
        inputTokens = input,
        outputTokens = output,
        sessionsDelta = delta(sessions.toDouble(), before.toDouble()),
        tokensDelta = delta((input + output).toDouble(), tokensBefore.toDouble()),
    )
}

/**
 * A part of the page's bars: what it is, its colour (0 to 5; -1: none of its own, it is among Other or is Other), its
 * whole in the range and its share of each bucket.
 */
data class UsagePart(val id: String, val color: Int = -1, val sessions: Int = 0, val tokens: Long = 0, val buckets: List<UsageBucket>) {
    companion object {
        /** The id of the part the least busy are added up as. */
        const val OTHER = ""
    }
}

/**
 * What the bars are in parts of: agents, machines, or one machine's projects (its id in machineId). all: every part,
 * the busiest first. drawn: those the bars are coloured by, all of them when they are few, else the busiest and Other.
 */
data class UsageParts(val by: By, val machineId: String = "", val all: List<UsagePart> = emptyList(), val drawn: List<UsagePart> = emptyList()) {
    enum class By { Agent, Machine, Project }

    /** The parts added up as Other. */
    val folded get() = all.size - drawn.count { it.id != UsagePart.OTHER }
}

/** The colours the parts are told apart by (the Mac's palette). */
const val USAGE_PART_COLORS = 6

private val busiestFirst = compareByDescending<UsagePart> { it.sessions }.thenByDescending { it.tokens }.thenBy { it.id }

/**
 * The parts of the page's bars from the answer to its grouped question (the Mac's usageParts, by the same rules). A
 * part's colour follows it, not its rank. More parts than can be drawn (the phone draws four): the busiest, and Other.
 */
fun usageParts(
    res: Local.QueryWorkResponse?,
    period: WorkPeriod,
    group: UsageGroup,
    filter: UsageFilter,
    agents: List<String>,
    machines: List<String>,
    most: Int = 4,
): UsageParts? {
    if (group == UsageGroup.Total) return null
    val n = if (period.hourly) 24 else period.days
    val ids = ((res?.rangeSessionsList ?: emptyList()).map { it.group.machineId } + (res?.rangeTurnsList ?: emptyList()).map { it.group.machineId }).toSet()
    val machineId = if (group == UsageGroup.Place) filter.machineId.ifEmpty { if (ids.size == 1) ids.first() else "" } else ""
    val by = if (group == UsageGroup.Agent) UsageParts.By.Agent else if (machineId.isEmpty()) UsageParts.By.Machine else UsageParts.By.Project
    fun key(g: Local.WorkGroup): String? = when (by) {
        UsageParts.By.Agent -> g.agent
        UsageParts.By.Machine -> g.machineId
        UsageParts.By.Project -> if (g.machineId == machineId) g.projectId else null
    }

    class Acc(val id: String) {
        var sessions = 0
        var tokens = 0L
        val bs = IntArray(n)
        val bt = LongArray(n)
        fun part(color: Int = -1) = UsagePart(id, color, sessions, tokens, (0 until n).map { UsageBucket(bs[it], bt[it]) })
    }
    val parts = LinkedHashMap<String, Acc>()
    fun add(g: Local.WorkGroup, change: (Acc) -> Unit) {
        // A group with no name is the answer to another question (the last one, shown while this is asked): no part.
        val id = key(g)
        if (id.isNullOrEmpty()) return
        change(parts.getOrPut(id) { Acc(id) })
    }
    for (x in res?.rangeSessionsList ?: emptyList()) add(x.group) { it.sessions += x.sessions }
    for (x in res?.rangeTurnsList ?: emptyList()) add(x.group) { it.tokens += x.inputTokens + x.outputTokens }
    for (x in res?.sessionsList ?: emptyList()) if (x.bucket < n) add(x.group) { it.bs[x.bucket] += x.sessions }
    for (x in res?.turnsList ?: emptyList()) if (x.bucket < n) add(x.group) { it.bt[x.bucket] += x.inputTokens + x.outputTokens }

    val sorted = parts.values.filter { it.sessions > 0 || it.tokens > 0 }.map { it.part() }.sortedWith(busiestFirst)
    val top = if (sorted.size > most) most - 1 else sorted.size
    val head = sorted.subList(0, top)
    val known = when (by) {
        UsageParts.By.Agent -> agents
        UsageParts.By.Machine -> machines
        UsageParts.By.Project -> head.map { it.id }.sorted()
    }
    fun place(id: String) = known.indexOf(id).let { if (it < 0) Int.MAX_VALUE else it }
    val inOrder = head.map { it.id }.sortedWith(compareBy<String> { place(it) }.thenBy { it })
    val fits = head.all { place(it.id) < USAGE_PART_COLORS }
    val all = sorted.mapIndexed { i, p -> if (i < top) p.copy(color = if (fits) place(p.id) else inOrder.indexOf(p.id)) else p }
    val drawn = all.subList(0, top).toMutableList()
    if (top < all.size) {
        val rest = all.subList(top, all.size)
        drawn += UsagePart(
            UsagePart.OTHER, -1, rest.sumOf { it.sessions }, rest.sumOf { it.tokens },
            (0 until n).map { i -> UsageBucket(rest.sumOf { it.buckets[i].sessions }, rest.sumOf { it.buckets[i].tokens }) },
        )
    }
    return UsageParts(by, machineId, all, drawn)
}

/** A choice of a filter's menu: what it is, and its sessions and tokens in the range under the other filters. */
data class UsageChoice(val id: String, val sessions: Int, val tokens: Long, val projects: List<UsageChoice> = emptyList())

data class UsageChoices(
    val agents: List<UsageChoice> = emptyList(),
    /** Each environment with its projects (a project's id is its environment's own). */
    val machines: List<UsageChoice> = emptyList(),
    val clients: List<UsageChoice> = emptyList(),
)

/**
 * Each menu's choices from the answer to usageMenusRequest: what worked in the range under the other filters, the
 * busiest first; the one chosen stays listed when it has no work.
 */
fun usageChoices(res: Local.QueryWorkResponse?, f: UsageFilter): UsageChoices {
    val agents = HashMap<String, LongArray>()
    val machines = HashMap<String, LongArray>()
    val clients = HashMap<String, LongArray>()
    val projects = HashMap<String, HashMap<String, LongArray>>()
    fun add(to: HashMap<String, LongArray>, id: String, sessions: Int, tokens: Long) {
        val a = to.getOrPut(id) { LongArray(2) }
        a[0] += sessions.toLong()
        a[1] += tokens
    }
    fun each(g: Local.WorkGroup, sessions: Int, tokens: Long) {
        val agent = f.agent.isEmpty() || g.agent == f.agent
        val place = (f.machineId.isEmpty() || g.machineId == f.machineId) && (f.projectId.isEmpty() || g.projectId == f.projectId)
        val client = f.client.isEmpty() || g.client == f.client
        if (place && client) add(agents, g.agent, sessions, tokens)
        if (agent && place) add(clients, g.client, sessions, tokens)
        if (agent && client) {
            add(machines, g.machineId, sessions, tokens)
            add(projects.getOrPut(g.machineId) { HashMap() }, g.projectId, sessions, tokens)
        }
    }
    for (x in res?.rangeSessionsList ?: emptyList()) each(x.group, x.sessions, 0)
    for (x in res?.rangeTurnsList ?: emptyList()) each(x.group, 0, x.inputTokens + x.outputTokens)
    fun list(m: Map<String, LongArray>, chosen: String): List<UsageChoice> {
        val out = m.map { UsageChoice(it.key, it.value[0].toInt(), it.value[1]) }
            .sortedWith(compareByDescending<UsageChoice> { it.sessions }.thenByDescending { it.tokens }.thenBy { it.id }).toMutableList()
        if (chosen.isNotEmpty() && out.none { it.id == chosen }) out += UsageChoice(chosen, 0, 0)
        return out
    }
    return UsageChoices(
        agents = list(agents, f.agent),
        machines = list(machines, f.machineId).map { m -> m.copy(projects = list(projects[m.id] ?: emptyMap(), if (m.id == f.machineId) f.projectId else "")) },
        clients = list(clients, f.client),
    )
}

// Limits

/** Left of a window at or below this is flagged as low on the overview's Limits tab. */
const val LIMIT_LOW = 20

/**
 * A window as the page shows it: how long, how much is left of it and of its time, and when it starts again; and the
 * models it counts ("" for the account's). resetsAt null: it has not started, so it is whole until first used.
 */
data class LimitShown(val minutes: Int, val left: Int, val timeLeft: Int, val resetsAt: Instant?, val group: String = "") {
    val id get() = "$group/$minutes"
}

data class AgentLimitsCard(
    val agent: String,
    /** The machine that said it last, and when; "" and null when no machine has it. */
    val machineId: String,
    val observedAt: Instant?,
    val plan: String,
    /** Not yet reset, by group as the agent gave them, the shortest first in each. */
    val windows: List<LimitShown>,
    /** It said some, and every one of them has reset since: what is left now is not known. */
    val stale: Boolean,
) {
    val id get() = agent

    /** The window with the least left. */
    val least: LimitShown? get() = windows.minByOrNull { it.left }
}

data class MachineAgents(val machineId: String, val agents: List<Machine.AgentStatus>)

/**
 * A card for each coding agent available on a machine, from what the machines say (the one said last): the one with the
 * least left first, then those that said nothing.
 */
fun agentLimits(machines: List<MachineAgents>, now: Instant): List<AgentLimitsCard> {
    val cards = HashMap<String, AgentLimitsCard>()
    val order = mutableListOf<String>()
    for (m in machines) {
        for (a in m.agents) {
            if (a.disabled || !(a.available || a.hasLimits())) continue
            val at = if (a.hasLimits() && a.limits.hasObservedAt()) dateOf(a.limits.observedAt, true) ?: Instant.EPOCH else null
            val had = cards[a.name]
            if (had != null && (at == null || (had.observedAt?.let { it >= at } ?: false))) continue
            val said = if (a.hasLimits()) a.limits.windowsList else emptyList()
            val groups = said.map { it.group }.distinct()
            // One that has reset since is not shown (what is left now is not known); one not started is.
            val windows = said.mapNotNull { w ->
                val resets = if (w.hasResetsAt() && w.resetsAt.seconds > 0) dateOf(w.resetsAt, true) else null
                if (resets != null && resets <= now) return@mapNotNull null
                LimitShown(
                    w.minutes, maxOf(0, 100 - w.usedPercent),
                    resets?.let { minOf(100, maxOf(0, roundAway(it.secondsSince(now) / (w.minutes * 60.0) * 100).toInt())) } ?: 100,
                    resets, w.group,
                )
            }.sortedWith(compareBy<LimitShown> { groups.indexOf(it.group) }.thenBy { it.minutes })
            if (had == null) order += a.name
            cards[a.name] = AgentLimitsCard(a.name, if (at == null) "" else m.machineId, at, if (a.hasLimits()) a.limits.plan else "", windows, said.isNotEmpty() && windows.isEmpty())
        }
    }
    fun least(c: AgentLimitsCard) = c.least?.left ?: 101
    return order.mapNotNull { cards[it] }.withIndex().sortedWith(compareBy<IndexedValue<AgentLimitsCard>> { least(it.value) }.thenBy { it.index }).map { it.value }
}

/** The cards whose least left is at or below LIMIT_LOW. */
fun lowLimits(cards: List<AgentLimitsCard>) = cards.filter { (it.least?.left ?: 101) <= LIMIT_LOW }

private fun lowWindowKey(agent: String, w: LimitShown) = "$agent/${w.group}/${w.minutes}"

private fun lowWindowUntil(w: LimitShown, now: Instant): Double =
    (w.resetsAt ?: now.plusSeconds(w.minutes * 60L)).let { it.epochSecond + it.nano / 1e9 }

private fun epoch(now: Instant) = now.epochSecond + now.nano / 1e9

/** Whether any window at or below LIMIT_LOW has not been seen yet since its last reset. seen: key → epoch seconds. */
fun hasUnseenLowLimits(cards: List<AgentLimitsCard>, seen: Map<String, Double>, now: Instant): Boolean {
    val t = epoch(now)
    return cards.any { card -> card.windows.any { w -> w.left <= LIMIT_LOW && (seen[lowWindowKey(card.agent, w)] ?: 0.0) <= t } }
}

/** Records every currently low window as seen until it resets, dropping entries that have already reset. */
fun markLowLimitsSeen(cards: List<AgentLimitsCard>, seen: Map<String, Double>, now: Instant): Map<String, Double> {
    val t = epoch(now)
    val next = seen.filter { it.value > t }.toMutableMap()
    for (card in cards) for (w in card.windows) {
        if (w.left > LIMIT_LOW) continue
        val k = lowWindowKey(card.agent, w)
        next[k] = maxOf(next[k] ?: 0.0, lowWindowUntil(w, now))
    }
    return next
}
