package io.hermesh.sessions

import hermesh.local.v1.Local
import hermesh.machine.v1.Machine
import java.time.Instant
import java.time.ZonedDateTime
import kotlin.test.Test
import kotlin.test.assertEquals
import kotlin.test.assertFalse
import kotlin.test.assertNull
import kotlin.test.assertTrue

// A port of StatisticsTests (docs/overview-usage.md §6, §7): the Mac's cases, the same answers.

/** Tuesday 20 October 2026, 15:00 in Shanghai. */
private val TODAY: Instant = ZonedDateTime.of(2026, 10, 20, 15, 0, 0, 0, UTC).toInstant()
private fun min(n: Double): Instant = TODAY.plusMillis((n * 60_000).toLong())

private fun sc(bucket: Int = 0, sessions: Int = 0, done: Int = 0, group: Local.WorkGroup? = null) =
    Local.SessionCount.newBuilder().setBucket(bucket).setSessions(sessions).setDone(done).apply { if (group != null) setGroup(group) }.build()

private fun tc(bucket: Int = 0, input: Long = 0, output: Long = 0, turns: Int = 0, failed: Int = 0, busy: Long = 0, group: Local.WorkGroup? = null) =
    Local.TurnCount.newBuilder().setBucket(bucket).setInputTokens(input).setOutputTokens(output).setTurns(turns).setFailedTurns(failed).setBusySeconds(busy)
        .apply { if (group != null) setGroup(group) }.build()

private fun agent(name: String, available: Boolean = true, said: Instant? = null, plan: String = "", windows: List<Triple<Int, Int, Instant>> = emptyList(), groups: List<String> = emptyList()) =
    Machine.AgentStatus.newBuilder().setName(name).setAvailable(available).apply {
        if (said != null) {
            limits = Machine.AgentLimits.newBuilder().setPlan(plan).setObservedAt(ts(said)).addAllWindows(
                windows.mapIndexed { i, w ->
                    Machine.LimitWindow.newBuilder().setMinutes(w.first).setUsedPercent(w.second).setResetsAt(ts(w.third)).setGroup(groups.getOrElse(i) { "" }).build()
                },
            ).build()
        }
    }.build()

private val agentOrder = listOf("claude", "codex", "gemini", "antigravity", "cursor", "copilot", "opencode", "qwen")
private val machineOrder = listOf("mac", "vps", "mini")

private data class Row(val agent: String, val machine: String, val project: String, val bucket: Int, val sessions: Int, val tokens: Long)

/** An answer whose rows are each their own sessions: by bucket and over the range. */
private fun grouped(rows: List<Row>): Local.QueryWorkResponse = Local.QueryWorkResponse.newBuilder().apply {
    for (x in rows) {
        val g = Local.WorkGroup.newBuilder().setAgent(x.agent).setMachineId(x.machine).setProjectId(x.project).build()
        addSessions(sc(x.bucket, x.sessions, group = g))
        addTurns(tc(x.bucket, x.tokens, group = g))
        addRangeSessions(sc(sessions = x.sessions, group = g))
        addRangeTurns(tc(input = x.tokens, group = g))
    }
}.build()

private fun parts(res: Local.QueryWorkResponse?, group: UsageGroup, filter: UsageFilter = UsageFilter(), period: WorkPeriod = WorkPeriod.Week, drawn: Int = 4) =
    usageParts(res, period, group, filter, agentOrder, machineOrder, drawn)

class StatisticsTest {
    @Test fun thePageTheMenusAndTheWeeksAreThreeQuestionsOfOneRangeAndFilter() {
        val f = UsageFilter(agent = "claude", machineId = "m1", projectId = "app")
        val page = usagePageRequest(WorkPeriod.Today, f, now = TODAY, zone = UTC)
        assertTrue(page.timeZone == "Asia/Shanghai" && page.firstDay == "2026-10-20" && page.days == 1 && page.bucket == Local.WorkBucket.WORK_BUCKET_HOUR && page.previous)
        assertTrue(page.filter.agent == "claude" && page.filter.machineId == "m1" && page.filter.projectId == "app")
        assertEquals("2026-10-14", usagePageRequest(WorkPeriod.Week, UsageFilter(), now = TODAY, zone = UTC).firstDay)
        assertEquals(30, usagePageRequest(WorkPeriod.Month, UsageFilter(), now = TODAY, zone = UTC).days)
        val menus = usageMenusRequest(WorkPeriod.Week, TODAY, UTC)
        assertEquals(Local.WorkBucket.WORK_BUCKET_NONE, menus.bucket)
        assertEquals(
            listOf(Local.WorkDimension.WORK_DIMENSION_CLIENT, Local.WorkDimension.WORK_DIMENSION_AGENT, Local.WorkDimension.WORK_DIMENSION_MACHINE, Local.WorkDimension.WORK_DIMENSION_PROJECT),
            menus.groupByList,
        )
        assertTrue(!menus.hasFilter() && menus.days == 7)
        val weeks = usageWeeksRequest(f, TODAY, zone = UTC)
        assertTrue(weeks.turnsOnly && weeks.filter == f.group && weeks.days == 17 * 7 + 3 && weeks.firstDay == "2026-06-21", weeks.toString())
    }

    @Test fun thePageAddsTheRangeUpAndSetsItAgainstTheSpanBefore() {
        val res = Local.QueryWorkResponse.newBuilder()
            .addAllSessions(listOf(sc(0, 2), sc(6, 3), sc(6, 1)))
            .addAllTurns(listOf(tc(0, 900, 100), tc(6, 4000, 500)))
            .addAllRangeSessions(listOf(sc(sessions = 4, done = 3), sc(sessions = 1)))
            .addRangeTurns(tc(turns = 9, failed = 2, input = 4900, output = 600, busy = 3700))
            .addPreviousSessions(sc(sessions = 4))
            .addPreviousTurns(tc(input = 10_000, output = 1000)).build()
        val p = usagePage(res, WorkPeriod.Week, TODAY, UTC)
        assertTrue(p.buckets.size == 7 && p.buckets[0].sessions == 2 && p.buckets[0].tokens == 1000L && p.buckets[6].sessions == 4 && p.buckets[6].tokens == 4500L)
        assertTrue(p.now == 6 && p.sessions == 5 && p.done == 3 && p.failedTurns == 2 && p.busySeconds == 3700L && p.tokens == 5500L)
        assertEquals(25, p.sessionsDelta)
        assertEquals(-50, p.tokensDelta)
        val t = usagePage(Local.QueryWorkResponse.newBuilder().addSessions(sc(15, 1)).addRangeSessions(sc(sessions = 1)).build(), WorkPeriod.Today, TODAY, UTC)
        assertTrue(t.buckets.size == 24 && t.now == 15 && t.buckets[15].sessions == 1 && t.sessionsDelta == null && t.tokensDelta == null)
        assertEquals(29, usagePage(null, WorkPeriod.Month, TODAY, UTC).now)
    }

    @Test fun aMenusChoicesAreWhatWorkedUnderTheOtherFiltersAndAProjectIsItsEnvironmentsOwn() {
        fun g(client: String, agent: String, machine: String, project: String) =
            Local.WorkGroup.newBuilder().setClient(client).setAgent(agent).setMachineId(machine).setProjectId(project).build()
        val groups = listOf(
            Triple(g("her", "claude", "mac", "app"), 3, 300L), Triple(g("bot", "codex", "mac", "app"), 1, 100L),
            Triple(g("her", "claude", "vps", "app"), 5, 500L), Triple(g("her", "codex", "vps", "blog"), 2, 200L),
        )
        val res = Local.QueryWorkResponse.newBuilder().addAllRangeSessions(groups.map { sc(sessions = it.second, group = it.first) })
            .addAllRangeTurns(groups.map { tc(input = it.third, group = it.first) }).build()
        val all = usageChoices(res, UsageFilter())
        assertEquals(listOf("claude 8 800", "codex 3 300"), all.agents.map { "${it.id} ${it.sessions} ${it.tokens}" })
        assertEquals(listOf("her", "bot"), all.clients.map { it.id })
        assertEquals(listOf("vps 7", "mac 4"), all.machines.map { "${it.id} ${it.sessions}" })
        assertEquals(listOf("app 5", "blog 2"), all.machines[0].projects.map { "${it.id} ${it.sessions}" })
        assertEquals(listOf("app 4"), all.machines[1].projects.map { "${it.id} ${it.sessions}" })
        val app = usageChoices(res, UsageFilter(machineId = "mac", projectId = "app"))
        assertEquals(listOf("claude 3", "codex 1"), app.agents.map { "${it.id} ${it.sessions}" })
        assertEquals(listOf("vps", "mac"), app.machines.map { it.id })
        val codex = usageChoices(res, UsageFilter(agent = "codex", machineId = "vps", projectId = "app", client = "bot"))
        assertEquals(listOf("mac 1", "vps 0"), codex.machines.map { "${it.id} ${it.sessions}" })
        assertEquals(listOf("app"), codex.machines[1].projects.map { it.id })
        assertEquals(listOf("codex 0"), codex.agents.map { "${it.id} ${it.sessions}" })
    }

    @Test fun oneLimitsCardAnAgentFromTheMachineThatSaidItLastTheLeastLeftFirst() {
        val cards = agentLimits(
            listOf(
                MachineAgents(
                    "mac",
                    listOf(
                        agent("claude", said = min(-120.0), windows = listOf(Triple(10080, 10, min(5000.0)), Triple(300, 30, min(100.0)))),
                        agent("codex", said = min(-3.0), plan = "pro", windows = listOf(Triple(10080, 61, min(2520.0)))), agent("gemini"),
                    ),
                ),
                MachineAgents(
                    "mini",
                    listOf(agent("claude", said = min(-2.0), windows = listOf(Triple(300, 86, min(140.0)), Triple(10080, 52, min(5000.0)))), agent("kimi", available = false)),
                ),
            ),
            TODAY,
        )
        assertEquals(listOf("claude", "codex", "gemini"), cards.map { it.agent })
        assertTrue(cards[0].machineId == "mini" && cards[0].observedAt == min(-2.0) && !cards[0].stale)
        assertEquals(listOf(LimitShown(300, 14, 47, min(140.0)), LimitShown(10080, 48, 50, min(5000.0))), cards[0].windows)
        assertTrue(cards[1].plan == "pro" && cards[1].windows.map { it.left } == listOf(39) && cards[1].windows[0].timeLeft == 25)
        assertTrue(cards[2].machineId == "" && cards[2].observedAt == null && cards[2].windows.isEmpty() && !cards[2].stale)
        assertEquals(listOf("claude"), lowLimits(cards).map { it.agent })
        assertTrue(hasUnseenLowLimits(cards, emptyMap(), TODAY))
        assertFalse(hasUnseenLowLimits(cards, markLowLimitsSeen(cards, emptyMap(), TODAY), TODAY))
    }

    @Test fun lowLimitSeenStaysQuietUntilResetOrAnotherLowWindow() {
        fun mac(vararg agents: Machine.AgentStatus, now: Instant) = agentLimits(listOf(MachineAgents("mac", agents.toList())), now)
        val initial = mac(
            agent("claude", said = min(-2.0), windows = listOf(Triple(300, 86, min(140.0)), Triple(10080, 82, min(5000.0)))),
            agent("codex", said = min(-2.0), windows = listOf(Triple(300, 30, min(120.0)))), now = TODAY,
        )
        val seen = markLowLimitsSeen(initial, emptyMap(), TODAY)
        assertFalse(hasUnseenLowLimits(initial, seen, TODAY))
        val lower = mac(
            agent("claude", said = min(5.0), windows = listOf(Triple(300, 93, min(142.0)), Triple(10080, 85, min(5000.0)))),
            agent("codex", said = min(-2.0), windows = listOf(Triple(300, 30, min(120.0)))), now = min(5.0),
        )
        assertFalse(hasUnseenLowLimits(lower, seen, min(5.0)))
        val another = mac(
            agent("claude", said = min(5.0), windows = listOf(Triple(300, 93, min(142.0)), Triple(10080, 85, min(5000.0)))),
            agent("codex", said = min(6.0), windows = listOf(Triple(300, 88, min(120.0)))), now = min(6.0),
        )
        assertTrue(hasUnseenLowLimits(another, seen, min(6.0)))
        val afterFiveReset = mac(agent("claude", said = min(150.0), windows = listOf(Triple(300, 20, min(450.0)), Triple(10080, 85, min(5000.0)))), now = min(150.0))
        assertFalse(hasUnseenLowLimits(afterFiveReset, seen, min(150.0)))
        val nextCycleLow = mac(agent("claude", said = min(200.0), windows = listOf(Triple(300, 90, min(450.0)), Triple(10080, 85, min(5000.0)))), now = min(200.0))
        assertTrue(hasUnseenLowLimits(nextCycleLow, seen, min(200.0)))
        val seenAgain = markLowLimitsSeen(nextCycleLow, seen, min(200.0))
        assertFalse(hasUnseenLowLimits(nextCycleLow, seenAgain, min(200.0)))
        assertEquals(min(450.0).epochSecond.toDouble(), seenAgain["claude//300"])
    }

    @Test fun anAgentThatCountsGroupsOfModelsApartKeepsThemInItsOrder() {
        val cards = agentLimits(
            listOf(
                MachineAgents(
                    "mac",
                    listOf(
                        agent(
                            "antigravity", said = min(-1.0),
                            windows = listOf(Triple(300, 3, min(120.0)), Triple(10080, 17, min(9000.0)), Triple(10080, 88, min(1080.0)), Triple(300, 0, min(300.0))),
                            groups = listOf("Gemini Models", "Gemini Models", "Claude and GPT models", "Claude and GPT models"),
                        ),
                    ),
                ),
            ),
            TODAY,
        )
        assertEquals(
            listOf("Gemini Models 300 97", "Gemini Models 10080 83", "Claude and GPT models 300 100", "Claude and GPT models 10080 12"),
            cards[0].windows.map { "${it.group} ${it.minutes} ${it.left}" },
        )
        assertEquals("Claude and GPT models/10080", cards[0].least?.id)
        assertEquals(listOf("antigravity"), lowLimits(cards).map { it.agent })
    }

    @Test fun aWindowNotStartedIsShownWholeItsTimeToo() {
        val epoch = Instant.EPOCH
        val a = agent(
            "antigravity", said = min(-1.0), windows = listOf(Triple(10080, 0, epoch), Triple(300, 0, epoch), Triple(300, 3, min(-10.0))),
            groups = listOf("Claude and GPT models", "Claude and GPT models", "Gemini Models"),
        ).let { it.toBuilder().setLimits(it.limits.toBuilder().addWindows(Machine.LimitWindow.newBuilder().setMinutes(60).setGroup("Other"))).build() }
        val card = agentLimits(listOf(MachineAgents("mac", listOf(a))), TODAY)[0]
        assertEquals(
            listOf(
                LimitShown(300, 100, 100, null, "Claude and GPT models"), LimitShown(10080, 100, 100, null, "Claude and GPT models"),
                LimitShown(60, 100, 100, null, "Other"),
            ),
            card.windows,
        )
        assertTrue(!card.stale && lowLimits(listOf(card)).isEmpty())
    }

    @Test fun aWindowThatHasResetSinceIsNotShown() {
        val cards = agentLimits(
            listOf(
                MachineAgents(
                    "mac",
                    listOf(
                        agent("codex", said = min(-400.0), windows = listOf(Triple(300, 95, min(-100.0)), Triple(10080, 70, min(3000.0)))),
                        agent("claude", said = min(-600.0), windows = listOf(Triple(300, 99, min(-300.0)))),
                    ),
                ),
            ),
            TODAY,
        )
        assertEquals(listOf(10080), cards.first { it.agent == "codex" }.windows.map { it.minutes })
        val claude = cards.first { it.agent == "claude" }
        assertTrue(claude.windows.isEmpty() && claude.stale)
        assertTrue(lowLimits(cards).isEmpty())
    }

    @Test fun thePageIsAskedGroupedAsItsBarsAre() {
        val f = UsageFilter(agent = "claude")
        assertEquals(listOf(Local.WorkDimension.WORK_DIMENSION_AGENT), usagePageRequest(WorkPeriod.Week, f, UsageGroup.Agent, TODAY, UTC).groupByList)
        assertEquals(
            listOf(Local.WorkDimension.WORK_DIMENSION_MACHINE, Local.WorkDimension.WORK_DIMENSION_PROJECT),
            usagePageRequest(WorkPeriod.Week, f, UsageGroup.Place, TODAY, UTC).groupByList,
        )
        val total = usagePageRequest(WorkPeriod.Week, f, UsageGroup.Total, TODAY, UTC)
        assertTrue(total.groupByList.isEmpty() && total.previous && total.filter.agent == "claude")
    }

    @Test fun groupedByAgentEachAgentsWorkByDayAddsUpToThePages() {
        val res = grouped(listOf(Row("codex", "", "", 0, 1, 100), Row("gemini", "", "", 6, 3, 50), Row("codex", "", "", 6, 1, 400)))
        val p = parts(res, UsageGroup.Agent)!!
        assertEquals(UsageParts.By.Agent, p.by)
        assertEquals(listOf("gemini 3 50 2", "codex 2 500 1"), p.all.map { "${it.id} ${it.sessions} ${it.tokens} ${it.color}" })
        assertTrue(p.drawn == p.all && p.folded == 0)
        assertTrue(p.all[1].buckets[0] == UsageBucket(1, 100) && p.all[1].buckets[6] == UsageBucket(1, 400))
        val page = usagePage(res, WorkPeriod.Week, TODAY, UTC)
        for (i in page.buckets.indices) assertEquals(page.buckets[i].sessions, p.all.sumOf { it.buckets[i].sessions })
        assertNull(parts(res, UsageGroup.Total))
        assertEquals(UsageParts(UsageParts.By.Agent), parts(null, UsageGroup.Agent))
        assertEquals(1, parts(grouped(listOf(Row("claude", "", "", 15, 1, 9))), UsageGroup.Agent, period = WorkPeriod.Today)!!.all[0].buckets[15].sessions)
    }

    @Test fun groupedByPlaceTheEnvironmentsOrOneEnvironmentsProjects() {
        val res = grouped(listOf(Row("", "vps", "app", 6, 2, 20), Row("", "mac", "app", 6, 1, 10), Row("", "mac", "blog", 5, 3, 30)))
        val machines = parts(res, UsageGroup.Place)!!
        assertEquals(UsageParts.By.Machine, machines.by)
        assertEquals(listOf("mac 4 0", "vps 2 1"), machines.all.map { "${it.id} ${it.sessions} ${it.color}" })
        val mac = grouped(listOf(Row("", "mac", "app", 6, 1, 10), Row("", "mac", "blog", 5, 3, 30)))
        val projects = parts(mac, UsageGroup.Place, UsageFilter(machineId = "mac"))!!
        assertTrue(projects.by == UsageParts.By.Project && projects.machineId == "mac")
        assertEquals(listOf("blog 3 1", "app 1 0"), projects.all.map { "${it.id} ${it.sessions} ${it.color}" })
        val only = parts(mac, UsageGroup.Place)!!
        assertTrue(only.by == UsageParts.By.Project && only.machineId == "mac")
    }

    @Test fun aColourFollowsItsPartAndPastWhatCanBeDrawnTheLeastBusyAreOther() {
        val both = parts(grouped(listOf(Row("claude", "", "", 0, 1, 1), Row("codex", "", "", 0, 5, 1))), UsageGroup.Agent)!!
        val alone = parts(grouped(listOf(Row("codex", "", "", 0, 5, 1))), UsageGroup.Agent)!!
        assertEquals(alone.all[0].color, both.all.first { it.id == "codex" }.color)
        val late = parts(grouped(listOf(Row("qwen", "", "", 0, 1, 1), Row("codex", "", "", 0, 2, 1), Row("hermit", "", "", 0, 3, 1))), UsageGroup.Agent)!!
        assertEquals(listOf("hermit 2", "codex 0", "qwen 1"), late.all.map { "${it.id} ${it.color}" })
        val eightRows = agentOrder.mapIndexed { i, a -> Row(a, "", "", 0, 10 - i, 1) }
        val eight = parts(grouped(eightRows), UsageGroup.Agent)!!
        assertEquals(listOf("claude", "codex", "gemini", UsagePart.OTHER), eight.drawn.map { it.id })
        assertEquals(listOf(0, 1, 2, -1), eight.drawn.map { it.color })
        assertTrue(eight.drawn[3].sessions == 7 + 6 + 5 + 4 + 3 && eight.drawn[3].tokens == 5L && eight.drawn[3].buckets[0].sessions == 25)
        assertTrue(eight.all.size == 8 && eight.folded == 5 && eight.all.drop(3).all { it.color == -1 })
        assertEquals(
            listOf("antigravity 3", "claude 0", "codex 1", "gemini 2"),
            parts(grouped(agentOrder.take(4).map { Row(it, "", "", 0, 1, 1) }), UsageGroup.Agent)!!.drawn.map { "${it.id} ${it.color}" },
        )
        assertEquals(listOf("claude", "codex", "gemini", "antigravity", "cursor", UsagePart.OTHER), parts(grouped(eightRows), UsageGroup.Agent, drawn = 6)!!.drawn.map { it.id })
    }
}
