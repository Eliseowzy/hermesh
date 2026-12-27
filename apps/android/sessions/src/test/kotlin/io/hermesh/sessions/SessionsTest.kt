package io.hermesh.sessions

import hermesh.local.v1.Local
import hermesh.machine.v1.Machine
import hermesh.session.v1.SessionOuterClass
import hermesh.session.v1.SessionOuterClass.FailureKind
import hermesh.session.v1.SessionOuterClass.GitState
import hermesh.session.v1.SessionOuterClass.PullRequestState
import hermesh.session.v1.SessionOuterClass.SessionStatus
import io.hermesh.kit.Strings
import kotlinx.coroutines.CompletableDeferred
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch
import kotlinx.coroutines.runBlocking
import kotlinx.serialization.json.Json
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.jsonPrimitive
import java.time.LocalDateTime
import kotlin.test.Test
import kotlin.test.assertEquals
import kotlin.test.assertFalse
import kotlin.test.assertNotEquals
import kotlin.test.assertNotNull
import kotlin.test.assertNull
import kotlin.test.assertTrue

private fun secs(list: List<Session>, view: SessionListLayout = SessionListLayout(), archived: Boolean = false, machines: List<String> = emptyList(),
    includeEmptyMachines: Boolean = false, alwaysActive: Boolean = false, pinnedOrder: List<String> = emptyList(),
    activeOrder: List<String> = emptyList(), sectionOrder: Map<String, List<String>> = emptyMap()) =
    sessionSections(list, view, archived, NOW, machines, includeEmptyMachines, alwaysActive, pinnedOrder, activeOrder, sectionOrder, UTC)

private fun List<SessionSection>.shown() = map { "${it.key}:${it.sessions.joinToString(",") { s -> s.sessionId }}" }
private fun List<Session>.ids() = map { it.sessionId }
private fun Session.with(f: SessionOuterClass.Session.Builder.() -> Unit): Session = toBuilder().apply(f).build()
private fun SessionOuterClass.Session.Builder.askHere() {
    progress = progress.toBuilder().setPendingQuestion(Question.newBuilder().setQuestionId("q1")).build()
}
private fun SessionOuterClass.Session.Builder.fail(kind: FailureKind) {
    progress = progress.toBuilder().setLastFailure(progress.lastFailure.toBuilder().setKind(kind)).build()
}
private fun SessionOuterClass.Session.Builder.git(state: GitState, pr: Int = 0, prState: PullRequestState? = null) {
    gitStatus = gitStatus.toBuilder().setState(state).setPrNumber(pr).apply { if (prState != null) setPrState(prState) }.build()
}
private fun asked(id: String, status: SessionStatus = WAITING, updated: Double = -60.0, agent: String = "claude", machine: String = "m1") =
    session(id, status, updated, agent = agent, machine = machine) { askHere() }

class SessionsTest {
    @Test fun byStatusByDefault() {
        val all = listOf(
            session("today", IDLE, -3600.0), session("old", IDLE, -30 * 86400.0), session("run", RUNNING), session("crash", CRASHED, -120.0),
            asked("w", updated = -600.0), session("arch", ARCHIVED, -100.0),
        )
        val s = secs(all)
        assertEquals(listOf("attention", "active", "done"), s.map { it.key })
        assertEquals(listOf("crash", "w"), s[0].sessions.ids())
        assertFalse(SessionListLayout().metadata, "titles alone until the owner shows the metadata")
        val shown = secs(all, archived = true)
        assertNull(shown.last().grouping)
        assertEquals(listOf("arch"), shown.last().sessions.ids())
        val oldest = secs(all, SessionListLayout(newestFirst = false))
        assertEquals(listOf("attention", "active", "done"), oldest.map { it.key })
        assertEquals(listOf("w", "crash"), oldest[0].sessions.ids())
    }

    @Test fun runningSessionsStayOrderedByCreationAndRespectManualAndPinnedOrder() {
        val rOld = session("rOld", RUNNING, -1.0, -600.0)
        val rMid = session("rMid", RUNNING, -50.0, -300.0)
        val rNew = session("rNew", RUNNING, -55.0, -60.0)
        val dOld = session("dOld", IDLE, -10.0, -5000.0)
        val dEarly = session("dEarly", IDLE, -400.0, -200.0)
        assertEquals(listOf("active:rNew,rMid,rOld", "done:dOld,dEarly"), secs(listOf(rOld, rMid, rNew, dOld, dEarly)).shown())

        val dragged = reorderIds(listOf("rNew", "rMid", "rOld"), "rOld", 0)
        assertEquals(listOf("rOld", "rNew", "rMid"), dragged)
        val brandNew = session("rBrandNew", RUNNING, -5.0, -5.0)
        val ancient = session("rAncient", RUNNING, -2.0, -86400.0)
        assertEquals(listOf("rBrandNew", "rOld", "rNew", "rMid", "rAncient"), secs(listOf(rOld, rMid, rNew, brandNew, ancient), activeOrder = dragged)[0].sessions.ids())

        val pE = dEarly.with { pinned = true }
        val pM = rMid.with { pinned = true }
        val withPin = secs(listOf(rOld, pM, rNew, dOld, pE), pinnedOrder = listOf("dEarly", "rMid"))
        assertEquals(listOf("pinned:dEarly,rMid", "active:rNew,rOld", "done:dOld"), withPin.shown())
        assertEquals("pinned:pinned", withPin[0].id)
        assertEquals(listOf("pinned", "active"), secs(listOf(pE), alwaysActive = true).map { it.key })

        val legacy = Json.decodeFromString<SessionListLayout>("""{"group":"project","newestFirst":false,"metadata":true}""")
        assertEquals(SessionListLayout(SessionGrouping.Project, SessionSort.Default, false, true), legacy)
        assertEquals(legacy, Json.decodeFromString<SessionListLayout>(Json.encodeToString(SessionListLayout.serializer(), legacy)))
    }

    @Test fun theMenuKeepsTheRunningSectionWhileNothingRuns() {
        val waiting = asked("w")
        val done = session("d", IDLE)
        fun keep(list: List<Session>, view: SessionListLayout = SessionListLayout()) = secs(list, view, archived = true, alwaysActive = true).shown()
        assertEquals(listOf("active:", "done:d"), keep(listOf(done)))
        assertEquals(listOf("attention:w", "active:", "done:d"), keep(listOf(waiting, done)))
        assertTrue(keep(emptyList()).isEmpty(), "no session at all: no section")
        assertEquals(listOf("archived:a"), keep(listOf(session("a", ARCHIVED))))
        assertEquals(listOf("claude:d"), keep(listOf(done), SessionListLayout(group = SessionGrouping.Agent)))
        assertEquals(listOf("done"), secs(listOf(done)).map { it.key })
    }

    @Test fun theRailListsTheAgentsAtWork() {
        val team = teamState(listOf(session("r1", RUNNING, agent = "claude"), asked("w", agent = "codex"), session("r2", RUNNING, agent = "codex"), session("d", IDLE, agent = "gemini")), 0)
        assertEquals(listOf("codex:w,r2", "claude:r1"), liveByAgent(team).map { "${it.agent}:${it.sessions.ids().joinToString(",")}" })
    }

    @Test fun byDateTheDaysFollowTheSort() {
        val all = listOf(session("today", IDLE, -3600.0), session("yday", IDLE, -86400.0), session("week", IDLE, -4 * 86400.0), session("old", IDLE, -30 * 86400.0))
        assertEquals(listOf("today", "yesterday", "week", "earlier"), secs(all, SessionListLayout(group = SessionGrouping.Date)).map { it.key })
        assertEquals(listOf("earlier", "week", "yesterday", "today"), secs(all, SessionListLayout(group = SessionGrouping.Date, newestFirst = false)).map { it.key })
    }

    @Test fun byProjectByAgentAndByMachine() {
        val all = listOf(
            session("a", IDLE, -10.0, project = "web", agent = "gemini", machine = "m2"), session("b", IDLE, -20.0, project = "api", agent = "claude", machine = "m1"),
            session("c", IDLE, -30.0, project = "web", agent = "codex", machine = "m3"),
        )
        val projects = secs(all, SessionListLayout(group = SessionGrouping.Project))
        assertEquals(listOf("api", "web"), projects.map { it.key })
        assertEquals(listOf("a", "c"), projects[1].sessions.ids())
        assertEquals(listOf("claude", "codex", "gemini"), secs(all, SessionListLayout(group = SessionGrouping.Agent)).map { it.key })
        assertEquals(listOf("m2", "m1", "m3"), secs(all, SessionListLayout(group = SessionGrouping.Machine), machines = listOf("m2", "m1")).map { it.key })
    }

    @Test fun byProjectASessionAtWorkMovesUpAndByLastActivitySoDoesItsProject() {
        val day = 86400.0
        fun atWork(id: String, created: Double, turn: Double) = session(id, RUNNING, -1.0, created = created, project = "web") {
            progress = progress.toBuilder().setTurnStartedAt(ts(turn)).build()
        }
        val going = atWork("going", -3 * day, -300.0)
        val all = listOf(
            session("api1", IDLE, -5 * day, project = "api"), session("web1", IDLE, -day, project = "web"),
            session("web2", IDLE, -10.0, project = "web"), going, // web2 was done after that turn started
        )
        val project = SessionListLayout(group = SessionGrouping.Project)
        assertEquals(listOf("api:api1", "web:web2,going,web1"), secs(all, project).shown())
        assertEquals(listOf("web:web2,going,web1", "api:api1"), secs(all, project.copy(sort = SessionSort.Updated)).shown())
        assertEquals(listOf("api:api1", "web:web1,going,web2"), secs(all, project.copy(sort = SessionSort.Updated, newestFirst = false)).shown())
        assertEquals(listOf("api:api1", "web:web2,web1,going"), secs(all, project.copy(sort = SessionSort.Created)).shown())
        // By status, those at work stay by creation.
        assertEquals(listOf("later", "going"), secs(listOf(going, atWork("later", -2 * day, -600.0)))[0].sessions.ids())
    }

    @Test fun sectionPlusTargetResolvesProjectMachineAgentAndHerRegardlessOfSort() {
        val herConv = session("h1", IDLE, -5.0, project = SCRATCH_PROJECT, agent = HER_AGENT, machine = "m1")
        val newerWeb = session("a", IDLE, -10.0, project = "web", agent = "codex", machine = "m2")
        val olderWeb = session("c", IDLE, -300.0, project = "web", agent = "codex", machine = "m3")
        val pinned = session("p1", IDLE, -2.0, project = "api", agent = "claude", machine = "m1") { setPinned(true) }
        val archived = session("ar", ARCHIVED, -1.0, project = "api", agent = "claude", machine = "m1")
        val all = listOf(herConv, newerWeb, olderWeb, pinned, archived)

        val byProject = secs(all, SessionListLayout(group = SessionGrouping.Project, newestFirst = false), archived = true)
        fun sec(list: List<SessionSection>, key: String) = list.first { it.key == key }
        assertNull(sectionNewTarget(sec(byProject, "pinned")))
        assertNull(sectionNewTarget(sec(byProject, "archived")))
        assertEquals(SectionNewTarget(agentId = HER_AGENT), sectionNewTarget(sec(byProject, HER_SECTION)))
        assertEquals(SectionNewTarget(machineId = "m2", projectId = "web"), sectionNewTarget(sec(byProject, "web")))
        assertEquals(SectionNewTarget(machineId = "m3", projectId = "web"), sectionNewTarget(sec(byProject, "web"), "m3"))
        fun p(m: String) = Local.Project.newBuilder().setMachineId(m).setProjectId("web").build()
        fun m(id: String) = Local.Machine.newBuilder().setMachineId(id).build()
        assertEquals(
            SectionNewTarget(machineId = "m3", projectId = "web"),
            sectionNewTarget(sec(byProject, "web"), projectMachines = mapOf("web" to "m3"), projects = listOf(p("m2"), p("m3")), machines = listOf(m("m2"), m("m3"))),
        )
        assertEquals(
            SectionNewTarget(machineId = "m2", projectId = "web"),
            sectionNewTarget(sec(byProject, "web"), projectMachines = mapOf("web" to "m3"), projects = listOf(p("m2")), machines = listOf(m("m2"), m("m3"))),
        )

        val byMachine = secs(all + session("m1c", IDLE, -60.0, project = "hermesh", agent = "claude", machine = "m1"), SessionListLayout(group = SessionGrouping.Machine))
        assertEquals(SectionNewTarget(machineId = "m1", fallbackProjectId = "hermesh"), sectionNewTarget(sec(byMachine, "m1")))

        val byAgent = secs(all, SessionListLayout(group = SessionGrouping.Agent, newestFirst = false))
        assertEquals(SectionNewTarget(agentId = HER_AGENT), sectionNewTarget(sec(byAgent, HER_AGENT)))
        assertEquals(SectionNewTarget(preferredMachineId = "m2", fallbackProjectId = "web", agentId = "codex"), sectionNewTarget(sec(byAgent, "codex")))
        assertEquals(SectionNewTarget(machineId = "m3", fallbackProjectId = "web", agentId = "codex"), sectionNewTarget(sec(byAgent, "codex"), "m3"))

        for (g in listOf(SessionGrouping.Status, SessionGrouping.Date)) {
            for (s in secs(all, SessionListLayout(group = g))) assertNull(sectionNewTarget(s))
        }
    }

    @Test fun entitySectionsFoldPastFiveWhileStatusDateAndPinnedStayVisible() {
        val ten = (1..10).map { i -> session("s$i", IDLE, -i * 10.0) }
        for (g in listOf(SessionGrouping.Status, SessionGrouping.Date, null)) {
            val s = sliceSectionSessions(ten, g)
            assertTrue(s.visible.size == 10 && s.hiddenCount == 0)
        }
        val six = ten.take(6)
        assertEquals(6, sliceSectionSessions(six, SessionGrouping.Project).visible.size)
        assertEquals(0, sliceSectionSessions(six, SessionGrouping.Project).hiddenCount)
        val folded7 = sliceSectionSessions(ten.take(7), SessionGrouping.Project)
        assertEquals(listOf("s1", "s2", "s3", "s4", "s5"), folded7.visible.ids())
        assertEquals(2, folded7.hiddenCount)

        for (g in listOf(SessionGrouping.Project, SessionGrouping.Agent, SessionGrouping.Machine)) {
            val f = sliceSectionSessions(ten, g)
            assertTrue(f.visible.size == SECTION_INITIAL_LIMIT && f.hiddenCount == 5)
            val expanded = sliceSectionSessions(ten, g, SECTION_INITIAL_LIMIT + SECTION_EXPAND_STEP)
            assertTrue(expanded.visible.size == 10 && expanded.hiddenCount == 0)
        }

        val mixed = ten.toMutableList()
        mixed[6] = mixed[6].with { status = RUNNING }
        mixed[8] = mixed[8].with { askHere(); status = WAITING }
        val pinned = sliceSectionSessions(mixed, SessionGrouping.Project, selectedId = "s10")
        assertEquals(listOf("s1", "s2", "s3", "s4", "s5", "s7", "s9", "s10"), pinned.visible.ids())
        assertEquals(2, pinned.hiddenCount)

        val noOrphan = sliceSectionSessions(mixed.take(7), SessionGrouping.Project)
        assertTrue(noOrphan.visible.size == 7 && noOrphan.hiddenCount == 0)
    }

    @Test fun aFailedTurnNeedsTheOwnerAnInterruptedOneDoesNot() {
        var f = session("f", IDLE) { fail(FailureKind.FAILURE_KIND_CONTEXT_OVERFLOW) }
        assertTrue(f.isFailed && f.needsAttention && statusOf(f) == SessionBucket.Attention)
        for (active in listOf(QUEUED, PREPARING, RUNNING)) {
            f = f.with { status = active }
            assertTrue(!f.isFailed && !f.needsAttention && statusOf(f) == SessionBucket.Active)
        }
        val resumed = teamState(listOf(f), 0)
        assertTrue(resumed.failed.isEmpty())
        assertEquals(listOf("f"), resumed.running.ids())
        assertEquals(TeamState.Tag.Working(1), resumed.tag)
        assertEquals(listOf("claude:f"), liveByAgent(resumed).map { "${it.agent}:${it.sessions.ids().joinToString(",")}" })
        val i = session("i", IDLE) { fail(FailureKind.FAILURE_KIND_INTERRUPTED) }
        assertTrue(!i.isFailed && !i.needsAttention && statusOf(i) == SessionBucket.Done)
        assertEquals(SessionBucket.Today, dayOf(i, NOW, zone = UTC))
    }

    @Test fun theFilterNarrows() {
        val all = listOf(
            session("a", IDLE, by = "c1", project = "app", agent = "claude", machine = "m1"),
            session("b", IDLE, by = "c2", project = "api", agent = "codex", machine = "m2"),
        )
        for (f in listOf(SessionFilter(grant = "c2"), SessionFilter(project = "api"), SessionFilter(agent = "codex"), SessionFilter(machine = "m2"))) {
            assertEquals(listOf("b"), all.filter(f::matches).ids())
            assertTrue(f.narrowed && f.any)
        }
        assertTrue(!SessionFilter().any && SessionFilter(archived = true).any && !SessionFilter(archived = true).narrowed)
    }

    @Test fun mergeKeepsTheLaterState() {
        val old = session("a", RUNNING) { progress = progress.toBuilder().setLastEventSeq(5).build() }
        val newer = old.with { progress = progress.toBuilder().setLastEventSeq(7).build(); status = IDLE }
        assertEquals(listOf(IDLE), mergeSessions(listOf(old), listOf(newer)).map { it.status })
        assertEquals(listOf(IDLE), mergeSessions(listOf(newer), listOf(old)).map { it.status })
        assertEquals(listOf("a", "b"), mergeSessions(listOf(old), listOf(session("b", IDLE))).ids())
        assertEquals(listOf("b"), mergeSessions(listOf(old, session("b", IDLE)), emptyList(), listOf("a")).ids())
    }

    @Test fun searchRanksWhatNeedsTheOwnerFirst() {
        val all = listOf(session("i", IDLE, -10.0), session("r", RUNNING, -500.0), asked("w", updated = -900.0), session("x", ARCHIVED))
        assertEquals(listOf("w", "r", "i"), searchSessions(all, "", SessionFilter()) { it.projectId }.ids())
        assertTrue("x" in searchSessions(all, "", SessionFilter(archived = true)) { it.projectId }.ids())
        assertEquals(3, searchSessions(all, " APP ", SessionFilter()) { it.projectId }.size)
        assertTrue(searchSessions(all, "nothing", SessionFilter()) { it.projectId }.isEmpty())
    }

    @Test fun searchHelpersExtractBranchExcerptAndHighlights() {
        var s = session("s", IDLE) { branch = "feat/legacy" }
        assertEquals("feat/legacy", s.effectiveBranch)
        s = s.with { workspaceStrategy = workspaceStrategy.toBuilder().setBranch("feat/strategy").build() }
        assertEquals("feat/strategy", s.effectiveBranch)
        s = s.with { gitStatus = gitStatus.toBuilder().setBranch(" feat/live-git ").build() }
        assertEquals("feat/live-git", s.effectiveBranch)

        s = s.with { result = "All\n  done   cleanly" }
        assertEquals(SessionExcerpt(SessionExcerpt.Kind.Latest, "All done cleanly"), s.searchExcerpt)
        s = s.with { progress = progress.toBuilder().setLastMessageExcerpt("Updated   search\nsheet").build() }
        assertEquals(SessionExcerpt(SessionExcerpt.Kind.Latest, "Updated search sheet"), s.searchExcerpt)
        s = s.with { status = RUNNING; progress = progress.toBuilder().setLastMessageExcerpt("").setCurrentTool("swift test").build() }
        assertEquals(SessionExcerpt(SessionExcerpt.Kind.Running, "swift test"), s.searchExcerpt)
        s = s.with {
            status = IDLE
            progress = progress.toBuilder().setLastFailure(SessionOuterClass.Failure.newBuilder().setKind(FailureKind.FAILURE_KIND_PROVIDER_ERROR).setMessage("Rate limit\nexceeded")).build()
        }
        assertEquals(SessionExcerpt(SessionExcerpt.Kind.Failed, "Rate limit exceeded"), s.searchExcerpt)
        s = s.with {
            status = WAITING
            progress = progress.toBuilder().setPendingQuestion(
                progress.pendingQuestion.toBuilder().addItems(SessionOuterClass.QuestionItem.newBuilder().setText("Which   theme\nshould we ship?")),
            ).build()
        }
        assertEquals(SessionExcerpt(SessionExcerpt.Kind.Waiting, "Which theme should we ship?"), s.searchExcerpt)

        assertEquals(
            listOf(HighlightSegment("扩展", false), HighlightSegment("主题", true), HighlightSegment("配色与", false), HighlightSegment("主题", true), HighlightSegment("切换", false)),
            highlightSegments("扩展主题配色与主题切换", "主题"),
        )
        assertEquals(listOf(HighlightSegment("Choose a ", false), HighlightSegment("Greeting", true)), highlightSegments("Choose a Greeting", "greeting"))
        assertEquals(listOf(HighlightSegment("Plain text", false)), highlightSegments("Plain text", "   "))
    }

    @Test fun rangeWorkAddsUpBucketsAgentsAndPairs() {
        fun group(client: String, agent: String) = Local.WorkGroup.newBuilder().setClient(client).setAgent(agent).build()
        fun sessions(b: Int, by: String, agent: String, n: Int, done: Int = 0) =
            Local.SessionCount.newBuilder().setBucket(b).setGroup(group(by, agent)).setSessions(n).setDone(done).build()
        fun turns(by: String, agent: String, n: Int, tokens: Long) = Local.TurnCount.newBuilder().setGroup(group(by, agent)).setTurns(n).setInputTokens(tokens).build()
        val r = Local.QueryWorkResponse.newBuilder()
            .addAllSessions(listOf(sessions(9, "c_bot", "claude", 2), sessions(9, "c_cursor", "claude", 1), sessions(9, "c_bot", "codex", 1), sessions(14, "c_bot", "codex", 1)))
            .addAllRangeSessions(listOf(sessions(0, "c_bot", "claude", 2, 1), sessions(0, "c_bot", "codex", 1, 1), sessions(0, "c_cursor", "claude", 1)))
            .addAllRangeTurns(listOf(turns("c_bot", "claude", 5, 1000), turns("c_bot", "codex", 2, 300), turns("c_cursor", "claude", 1, 50), turns("c_grok", "claude", 1, 7)))
            .build()
        val a = RangeWork(WorkPeriod.Today, "2026-03-04", r)
        assertTrue(a.buckets.size == 24 && a.buckets[9] == 4 && a.buckets[14] == 1 && a.buckets.sum() == 5)
        assertTrue(a.byAgent["claude"]?.get(9) == 3 && a.byAgent["codex"]?.get(9) == 1 && a.byAgent["codex"]?.get(14) == 1 && a.byAgent["claude"]?.get(14) == 0)
        assertTrue(a.sessions == 4 && a.done == 2 && a.turns == 9 && a.tokens == 1357L)
        assertEquals(4, a.pairs.size)
        assertEquals(RangeWork.Pair("c_bot", "claude", 2, 5, 1000), a.pairs[0])
        assertEquals(RangeWork.Pair("c_grok", "claude", 0, 1, 7), a.pairs[3])
        assertTrue(a.turns("claude") == 7 && a.sessions("claude") == 3 && a.turns("codex") == 2)
        assertEquals(7, RangeWork(WorkPeriod.Week, "2026-03-04", Local.QueryWorkResponse.getDefaultInstance()).buckets.size)
    }

    @Test fun workPeriodsAsk() {
        val now = LocalDateTime.of(2026, 3, 10, 15, 0).atZone(UTC).toInstant()
        val today = WorkPeriod.Today.request(now, UTC)
        val week = WorkPeriod.Week.request(now, UTC)
        assertTrue(today.firstDay == "2026-03-10" && today.days == 1 && today.bucket == Local.WorkBucket.WORK_BUCKET_HOUR && today.timeZone == UTC.id)
        assertTrue(week.firstDay == "2026-03-04" && week.days == 7 && week.bucket == Local.WorkBucket.WORK_BUCKET_DAY)
        assertEquals(listOf(Local.WorkDimension.WORK_DIMENSION_CLIENT, Local.WorkDimension.WORK_DIMENSION_AGENT), week.groupByList)
        assertEquals("2026-02-09", WorkPeriod.Month.request(now, UTC).firstDay)
    }

    @Test fun workFlowKeepsTheBusiestAndJoinsTheRest() {
        fun pair(by: String, agent: String, turns: Int, sessions: Int = 1) = RangeWork.Pair(by, agent, sessions, turns, 0)
        val f = WorkFlow(listOf(pair("claude", "cc", 30), pair("claude", "cx", 6), pair("grok", "cc", 16), pair("grok", "cx", 12), pair("old", "", 9)))
        assertEquals(listOf("claude", "grok"), f.clients.map { it.id })
        assertEquals(listOf(36, 28), f.clients.map { it.turns })
        assertEquals(listOf("cc", "cx"), f.agents.map { it.id })
        assertEquals(listOf(46, 18), f.agents.map { it.turns })
        assertTrue(f.bands.size == 4 && f.bands.sumOf { it.turns } == 64, "a machine that doesn't say the agent is left out")

        val g = WorkFlow(listOf(pair("a", "cc", 9), pair("b", "cc", 5), pair("c", "cc", 1), pair("d", "cx", 0, 2), pair("a", "cx", 1)))
        assertEquals(listOf("a", "b", ""), g.clients.map { it.id })
        assertEquals(listOf(10, 5, 1), g.clients.map { it.turns })
        assertEquals(2, g.clients.last().count)
        assertTrue(WorkFlow.Band("", "cc", 1) in g.bands && WorkFlow.Band("", "cx", 0) in g.bands)
        assertTrue(WorkFlow(emptyList()).clients.isEmpty() && WorkFlow(emptyList()).bands.isEmpty())

        val h = WorkFlow(listOf(RangeWork.Pair("a", "cc", 1, 2, 300), RangeWork.Pair("b", "cc", 1, 1, 200), RangeWork.Pair("c", "cc", 1, 1, 50), RangeWork.Pair("d", "cc", 1, 1, 25)))
        val joined = h.bands.first { it.client == "" }
        assertEquals(2 to 75L, joined.turns to joined.tokens)
    }

    @Test fun turnsAndQuestions() {
        var s = asked("s")
        s = s.with { progress = progress.toBuilder().setTurnCount(2).build() }
        assertEquals(3, s.currentTurn)
        assertEquals("q1", s.pendingQuestion?.questionId)
        s = s.with { status = IDLE }
        assertEquals(2, s.currentTurn)
        assertNull(s.pendingQuestion)
    }

    @Test fun stateUnknownOnAnUnreachableMachine() {
        val all = listOf(session("r", RUNNING, machine = "m2"), asked("q", machine = "m2"), session("a", ARCHIVED, machine = "m2"), session("here", RUNNING, machine = "m1"))
        assertEquals(all.map { it.status }, withKnownState(all, emptySet()).map { it.status })
        val shown = withKnownState(all, setOf("m2"))
        assertEquals(listOf(SessionStatus.SESSION_STATUS_UNSPECIFIED, SessionStatus.SESSION_STATUS_UNSPECIFIED, ARCHIVED, RUNNING), shown.map { it.status })
        assertTrue(!shown[0].isActive && !shown[1].needsAttention && !shown[1].isInterruptible && !shown[0].isArchivable)
        assertEquals("State unknown", statusTitle(shown[0].status))
    }

    @Test fun aResetForgetsWhatWasDeletedMeanwhile() {
        val held = listOf(
            session("kept", IDLE, -60.0), session("gone", IDLE, -120.0), session("older", IDLE, -9000.0),
            session("m2s", IDLE, -90.0, machine = "m2"), session("m3s", IDLE, -30.0, machine = "m3"),
        )
        val later = session("kept", RUNNING, -5.0) { progress = progress.toBuilder().setLastEventSeq(9).build() }
        val cursor = SessionCursor.newBuilder().setUpdatedAt(ts(-3600.0)).setSessionId("x").build()
        val out = resetSessions(held, listOf(later, session("new", IDLE, -10.0)), cursor, setOf("m1"))
        assertEquals(setOf("kept", "new", "older", "m2s", "m3s"), out.ids().toSet())
        assertEquals(RUNNING, out.first { it.sessionId == "kept" }.status)
        assertTrue(resetSessions(held, emptyList(), null, setOf("m1")).none { it.sessionId == "older" })
        assertEquals(held.size, resetSessions(held, emptyList(), null, emptySet()).size)
    }

    @Test fun aMachineBeingReadAgainKeepsTheStateItWasShownWith() {
        fun machine(id: String, agents: List<String>? = null, syncing: Boolean = false, online: Boolean = true) =
            Local.Machine.newBuilder().setMachineId(id).setOnline(online).setSyncing(syncing).apply {
                if (agents != null) status = Machine.MachineStatus.newBuilder().addAllAgents(agents.map { Machine.AgentStatus.newBuilder().setName(it).setAvailable(true).build() }).build()
            }.build()
        val known = listOf(machine("m1", listOf("claude")), machine("m2", listOf("codex")), machine("m3", listOf("gemini")))
        val out = holdingState(listOf(machine("m1", syncing = true), machine("m2", listOf("codex", "claude")), machine("m3", online = false), machine("m4", syncing = true)), known)
        assertEquals(listOf(listOf("claude"), listOf("codex", "claude"), emptyList(), emptyList()), out.map { m -> m.status.agentsList.map { it.name } })
        assertTrue(out[0].syncing && !out[3].hasStatus())
        val offlineOut = holdingState(listOf(machine("m3", online = false)), known, relayConnected = false)
        assertEquals(listOf(listOf("gemini")), offlineOut.map { m -> m.status.agentsList.map { it.name } })
    }

    @Test fun aFailureIsToldOfTheCodingAgentEveryKindInItsOwnWords() {
        assertEquals("Codex couldn’t start", failureHeadline(FailureKind.FAILURE_KIND_START_FAILED, "Codex"))
        val generic = failureHeadline(FailureKind.FAILURE_KIND_UNSPECIFIED, "Codex")
        val skip = setOf(FailureKind.FAILURE_KIND_UNSPECIFIED, FailureKind.FAILURE_KIND_UNKNOWN, FailureKind.FAILURE_KIND_INTERRUPTED, FailureKind.UNRECOGNIZED)
        val kinds = FailureKind.entries.filter { it !in skip }
        assertTrue(kinds.none { failureHeadline(it, "Codex") == generic })
        for (lang in listOf("zh-Hans", "ja", "ko", "de")) {
            val text = Strings::class.java.getResourceAsStream("/io/hermesh/strings/${Strings.SESSIONS}/$lang.json")
            assertNotNull(text, "missing table for $lang")
            val table = Json.parseToJsonElement(text.use { it.readBytes().decodeToString() }) as JsonObject
            for (k in kinds + FailureKind.FAILURE_KIND_UNSPECIFIED) {
                val en = failureHeadline(k, "%@")
                val got = table[en]?.jsonPrimitive?.content
                assertTrue(got != null && got != en, "no $lang for $en")
            }
        }
    }

    @Test fun aMissingBaseRefExplainsHowToRetryTheOriginalTask() {
        val failure = SessionOuterClass.Failure.newBuilder().setKind(FailureKind.FAILURE_KIND_BASE_REF_UNAVAILABLE)
            .setMessage("Project movieclaw: base ref ios-v0.12.2 unavailable.").build()
        assertEquals("The worktree’s base ref was not found", failureHeadline(failure.kind, "Codex"))
        assertEquals(
            failure.message + " Check the base ref name, and that the branch or tag is on the project’s remote (the machine fetches it from there). " +
                "Then send another message in this task to retry the original request.",
            failureAdvice(failure),
        )
        val ws = SessionOuterClass.Failure.newBuilder().setKind(FailureKind.FAILURE_KIND_WORKSPACE).setMessage("/repo has uncommitted changes").build()
        assertEquals("Workspace unavailable", failureTitle(FailureKind.FAILURE_KIND_WORKSPACE))
        assertEquals("Couldn’t set up the workspace", failureHeadline(FailureKind.FAILURE_KIND_WORKSPACE, "Antigravity"))
        assertTrue("Git branch" in failureAdvice(ws))
    }

    @Test fun modelsReadAsTheirAgentNamesThem() {
        val astra = Machine.AgentModel.newBuilder().setId("gpt-6-astra").setName("GPT-6 Astra").build()
        assertEquals("GPT-6 Astra", modelTitle("gpt-6-astra", listOf(astra)))
        assertEquals("Opus 5.5", modelTitle("claude-opus-5-5"))
        assertEquals("Haiku 5.5", modelTitle("claude-haiku-5-5"))
        assertEquals("Fable 5.1 (1M)", modelTitle("claude-fable-5-1[1m]"))
        assertEquals("Sonnet 4", modelTitle("claude-sonnet-4-20250514"))
        assertEquals("claude-3-5-sonnet-20241022", modelTitle("claude-3-5-sonnet-20241022"))
        assertEquals("gemini-3-pro", modelTitle("gemini-3-pro"))
        assertEquals("deepseek-v4-flash", modelTitle("""["deepseek-official","deepseek-v4-flash"]"""))
    }

    @Test fun theTeamsStateSaysWhatTheNameTagShows() {
        val askedW = asked("w", updated = -600.0, agent = "codex")
        val failed = session("f", IDLE, -300.0) { fail(FailureKind.FAILURE_KIND_AUTH) }
        val run = session("r", RUNNING, created = -50.0, agent = "claude")
        val run2 = session("r2", QUEUED, created = -20.0, agent = "claude")
        val done = session("d", IDLE, -10.0)
        val archived = session("a", ARCHIVED)

        assertEquals(TeamState.Tag.Quiet, teamState(listOf(done, archived), 0).tag)
        assertEquals(TeamState.Tag.Working(2), teamState(listOf(done, run, run2), 0).tag)
        assertEquals(TeamState.Tag.Failed(1), teamState(listOf(run, failed), 0).tag, "a failure shows before what runs")
        assertEquals(TeamState.Tag.Waiting("codex"), teamState(listOf(run, failed, askedW), 0).tag, "one question names its agent")
        assertEquals(TeamState.Tag.NeedYou(2), teamState(listOf(askedW), 1).tag)
        assertEquals(TeamState.Tag.NeedYou(1), teamState(emptyList(), 1).tag, "a request to connect alone has no agent to name")

        val t = teamState(listOf(done, archived, run, run2, failed, askedW), 0)
        assertEquals(listOf("w"), t.waiting.ids())
        assertEquals(listOf("f"), t.failed.ids())
        assertEquals(listOf("r2", "r"), t.running.ids(), "the newest first")
        assertEquals(listOf("d"), t.finished.ids(), "archived sessions are no part of it")
        assertEquals(listOf("claude"), t.runningAgents)
    }

    @Test fun aQuestionWithOneChoiceIsAnsweredWhereItIsListed() {
        fun item(change: SessionOuterClass.QuestionItem.Builder.() -> Unit = {}) = SessionOuterClass.QuestionItem.newBuilder().setId("i")
            .addAllOptions(listOf("pnpm", "npm").map { SessionOuterClass.QuestionOption.newBuilder().setLabel(it).build() }).apply(change).build()
        fun question(items: Int = 1, change: SessionOuterClass.QuestionItem.Builder.() -> Unit = {}) =
            Question.newBuilder().addAllItems(List(items) { item(change) }).build()
        assertEquals(listOf("pnpm", "npm"), quickChoice(question())?.optionsList?.map { it.label })
        assertNull(quickChoice(question { multiSelect = true }))
        assertNull(quickChoice(question { secret = true }))
        assertNull(quickChoice(question { clearOptions() }))
        assertNull(quickChoice(question(2)))
        assertNull(quickChoice(question(0)))
        assertEquals("i", quickChoice(question { optional = true })?.id, "a single optional choice still works")
        assertNull(quickChoice(question(2) { optional = true }), "several optional choices need the full form")

        val note = SessionOuterClass.QuestionItem.newBuilder().setId("note").setText("Anything else?").setOptional(true).build()
        var withNotes = question().toBuilder().addItems(note).build()
        assertEquals(listOf("pnpm", "npm"), quickChoice(withNotes)?.optionsList?.map { it.label }, "optional notes can be left blank")
        withNotes = withNotes.toBuilder().clearItems().addAllItems(withNotes.itemsList.reversed()).build()
        assertEquals(listOf("pnpm", "npm"), quickChoice(withNotes)?.optionsList?.map { it.label }, "the choice need not be first")
        assertEquals("i", quickChoice(withNotes)?.id, "send the answer to the choice, not the first item")
        withNotes = withNotes.toBuilder().setItems(0, withNotes.getItems(0).toBuilder().setOptional(false)).build()
        assertNull(quickChoice(withNotes), "another required answer needs the full form")
    }

    @Test fun questionStepsAndRecommendedLabels() {
        assertEquals(ParsedOptionLabel(true, "一次性完整落地"), parseOptionLabel("(Recommended) 一次性完整落地"))
        assertEquals(ParsedOptionLabel(true, "零配置自动选择"), parseOptionLabel("（推荐）零配置自动选择"))
        assertEquals(ParsedOptionLabel(false, "分两阶段落地"), parseOptionLabel("分两阶段落地"))

        fun qi(id: String, text: String, optional: Boolean = false) = SessionOuterClass.QuestionItem.newBuilder().setId(id).setText(text).setOptional(optional).build()
        val items = listOf(qi("q1", "第一项"), qi("q2", "第二项"), qi("q3", "第三项", true))
        val picked = mutableMapOf<String, Set<String>>()
        val text = mutableMapOf<String, String>()
        assertEquals(0, initialQuestionStep(items, picked, text))
        applyQuestionChoice(items[0], "(Recommended) A", picked, text)
        assertEquals(1, nextAutoQuestionStep(items, picked, text, 0))
        assertFalse(isQuestionReady(items, picked, text))
        applyQuestionChoice(items[1], "B", picked, text)
        assertNull(nextAutoQuestionStep(items, picked, text, 1), "trailing optional item does not hijack auto-advance")
        assertEquals(2, nextManualQuestionStep(items, picked, text, 1))
        assertTrue(isQuestionReady(items, picked, text))
        applyQuestionCustomText(items[0], "自定义方案", picked, text)
        assertEquals(true, picked["q1"]?.isEmpty())
        assertEquals("自定义方案", text["q1"])
    }

    @Test fun gitStatusMarksDiffBarAndRefreshCandidates() {
        fun withGit(id: String, status: SessionStatus = IDLE, state: GitState, machine: String = "m1") =
            session(id, status, machine = machine) { if (state != GitState.GIT_STATE_UNSPECIFIED) git(state) }
        val PUSHED = GitState.GIT_STATE_PUSHED
        val MERGED = GitState.GIT_STATE_MERGED
        val CLEAN = GitState.GIT_STATE_CLEAN
        val DIRTY = GitState.GIT_STATE_DIRTY
        val UNPUSHED = GitState.GIT_STATE_UNPUSHED
        val NONE = GitState.GIT_STATE_UNSPECIFIED

        assertEquals(GitMark.Pushed, withGit("pushed", state = PUSHED).gitMark)
        assertEquals(GitMark.Merged, withGit("merged", state = MERGED).gitMark)
        assertEquals(GitMark.Pushed, withGit("archPushed", ARCHIVED, PUSHED).gitMark)
        for (s in listOf(withGit("clean", state = CLEAN), withGit("dirty", state = DIRTY), withGit("unpushed", state = UNPUSHED), withGit("none", state = NONE),
            withGit("runningPushed", RUNNING, PUSHED), withGit("unknownPushed", SessionStatus.SESSION_STATUS_UNSPECIFIED, PUSHED))) {
            assertNull(s.gitMark, s.sessionId)
        }
        assertNull(withGit("waitingPushed", WAITING, PUSHED).with { askHere() }.gitMark)
        assertNull(withGit("failedMerged", IDLE, MERGED).with { fail(FailureKind.FAILURE_KIND_AUTH) }.gitMark)

        val A = DiffBlock.Add
        val D = DiffBlock.Del
        val E = DiffBlock.Empty
        assertEquals(listOf(E, E, E, E, E), diffBarBlocks(0, 0))
        assertEquals(listOf(A, A, D, E, E), diffBarBlocks(2, 1))
        assertEquals(listOf(A, A, A, A, D), diffBarBlocks(99, 1))
        assertEquals(listOf(A, D, D, D, D), diffBarBlocks(1, 99))
        assertEquals(listOf(A, A, A, D, D), diffBarBlocks(50, 50))

        val herChat = session("herChat", IDLE, agent = "her") { projectId = "" }
        val noProj = session("noProj", IDLE) { projectId = "" }
        val newPRAtTail = session("pr113", IDLE, -5.0) { git(PUSHED, 113, PullRequestState.PULL_REQUEST_STATE_OPEN) }
        val candidates = listOf(
            withGit("clean", state = CLEAN), herChat, noProj, withGit("dirty", state = DIRTY), withGit("unpushed", state = UNPUSHED), withGit("pushed", state = PUSHED),
            withGit("merged", state = MERGED), withGit("unspec", state = NONE), withGit("running", RUNNING, DIRTY), withGit("archived", ARCHIVED, DIRTY),
            withGit("offline", state = DIRTY, machine = "m_off"), newPRAtTail,
        )
        assertEquals(listOf("dirty", "pr113", "pushed"), sessionsNeedingGitRefresh(candidates, "dirty", setOf("m_off"), 3))
        assertEquals(listOf("pr113", "pushed", "dirty", "unpushed", "unspec"), sessionsNeedingGitRefresh(candidates, unreachable = setOf("m_off")))

        val stalePR = session("stalePR", IDLE, -10 * 86_400.0) { git(PUSHED, 50, PullRequestState.PULL_REQUEST_STATE_OPEN) }
        val staleDirty = session("staleDirty", IDLE, -3 * 86_400.0) { git(DIRTY) }
        val recentPR = session("recentPR", IDLE, -600.0) { git(PUSHED, 114, PullRequestState.PULL_REQUEST_STATE_OPEN) }
        val recentDirty = session("recentDirty", IDLE, -3_600.0) { git(DIRTY) }
        val four = listOf(stalePR, staleDirty, recentDirty, recentPR)
        assertEquals(listOf("recentPR", "recentDirty"), selectGitRefreshBatch(four, now = NOW, applyRecency = true))
        assertEquals(
            listOf("staleDirty", "stalePR", "recentPR", "recentDirty"),
            selectGitRefreshBatch(four, focusedIds = setOf("staleDirty"), visibleIds = setOf("stalePR"), now = NOW, applyRecency = true),
        )

        val before = withGit("s1", state = UNPUSHED)
        val refreshed = before.with { git(PUSHED) }
        assertEquals(GitMark.Pushed, mergeSessions(listOf(before), listOf(refreshed)).first().gitMark)

        val draftPR = withGit("prDraft", state = PUSHED).with { git(PUSHED, 71, PullRequestState.PULL_REQUEST_STATE_DRAFT) }
        assertEquals(GitMark.Draft, draftPR.gitMark)
        val closedPR = withGit("prClosed", state = PUSHED).with { git(PUSHED, 71, PullRequestState.PULL_REQUEST_STATE_CLOSED) }
        assertNull(closedPR.gitMark)
        assertEquals(listOf("prDraft"), sessionsNeedingGitRefresh(listOf(draftPR, closedPR)))

        val pr284 = SessionOuterClass.SessionPullRequest.newBuilder()
            .setNumber(284)
            .setUrl("https://github.com/hermeshai/hermesh/pull/284")
            .setState(PullRequestState.PULL_REQUEST_STATE_MERGED)
            .setBaseRef("main")
            .setHeadRef("fix/topic-titles")
            .build()
        val pr285 = SessionOuterClass.SessionPullRequest.newBuilder()
            .setNumber(285)
            .setUrl("https://github.com/hermeshai/hermesh/pull/285")
            .setState(PullRequestState.PULL_REQUEST_STATE_OPEN)
            .setBaseRef("main")
            .setHeadRef("fix/dm-routing")
            .build()
        val multiOpen = withGit("multiOpen", state = PUSHED).toBuilder().apply {
            setGitStatus(gitStatus.toBuilder().setBranch("fix/dm-routing").addPullRequests(pr284).addPullRequests(pr285))
        }.build()
        assertEquals(listOf(284, 285), multiOpen.gitStatus.trackedPullRequests.map { it.number })
        assertEquals(GitMark.Pushed, multiOpen.gitMark)
        assertTrue(multiOpen.needsGitRefresh)

        val multiClosedAndMerged = multiOpen.toBuilder().apply {
            setGitStatus(
                gitStatus.toBuilder()
                    .setState(MERGED)
                    .setPullRequests(0, pr284.toBuilder().setState(PullRequestState.PULL_REQUEST_STATE_CLOSED))
                    .setPullRequests(1, pr285.toBuilder().setState(PullRequestState.PULL_REQUEST_STATE_MERGED)),
            )
        }.build()
        assertEquals(GitMark.Merged, multiClosedAndMerged.gitMark)
        assertFalse(multiClosedAndMerged.needsGitRefresh)
    }

    @Test fun pausedQueueAndDaemonRestartFailureSemantics() {
        val held = session("hq", QUEUED, -10.0, agent = "antigravity") { queueHeld = true; queuedRunCount = 1 }
        assertFalse(held.isActive)
        assertFalse(held.isInterruptible)
        assertFalse(held.isFailed)
        assertTrue(held.needsAttention)
        assertTrue(held.isArchivable)
        assertEquals(SessionBucket.Attention, statusOf(held))
        assertEquals(TreeMark.Waiting, treeMark(held, emptyList()))
        assertEquals("Queue paused", phaseText(held))
        val team = teamState(listOf(held), 0)
        assertTrue(team.running.isEmpty() && team.finished.isEmpty())

        fun f(kind: FailureKind, msg: String, http: Int = 0, retryable: Boolean = false) =
            SessionOuterClass.Failure.newBuilder().setKind(kind).setMessage(msg).setHttpStatus(http).setRetryable(retryable).build()
        val restart = f(FailureKind.FAILURE_KIND_AGENT_CRASHED, "hermeshd restarted while turn was active", retryable = true)
        assertEquals("Hermesh restarted during this turn", failureHeadline(restart.kind, "Antigravity", restart))
        assertEquals("Hermesh restarted", failureTitle(restart.kind, restart))
        val crash = f(FailureKind.FAILURE_KIND_AGENT_CRASHED, "signal: killed")
        assertEquals("Antigravity quit unexpectedly", failureHeadline(crash.kind, "Antigravity", crash))
        val busy503 = f(FailureKind.FAILURE_KIND_RATE_LIMIT, "UNAVAILABLE (code 503): No capacity available for model gemini-4-neon-high on the server", 503)
        assertEquals("Service busy", failureTitle(busy503.kind, busy503))
        assertEquals("Antigravity’s service is busy", failureHeadline(busy503.kind, "Antigravity", busy503))
        val true429 = f(FailureKind.FAILURE_KIND_RATE_LIMIT, "Too Many Requests", 429)
        assertEquals("Rate limited", failureTitle(true429.kind, true429))
        assertEquals("Codex was rate limited", failureHeadline(true429.kind, "Codex", true429))
        val server500 = f(FailureKind.FAILURE_KIND_PROVIDER_ERROR, "Internal server error", 500)
        assertEquals("Model service error", failureTitle(server500.kind, server500))
    }

    @Test fun aConversationsTasksAreThoseWithACardInIt() {
        val w1 = asked("w1", updated = -50.0, agent = "codex")
        val other = asked("other", updated = -5.0)
        val f1 = session("f1", IDLE, -30.0) { fail(FailureKind.FAILURE_KIND_CONTEXT_OVERFLOW) }
        val all = listOf(
            w1, other, f1, session("r1", RUNNING, -395.0, -400.0), session("r2", RUNNING, -95.0, -100.0, agent = "codex"),
            session("d1", IDLE, -20.0), session("old", IDLE, -25 * 3600.0), session("gone", ARCHIVED),
        )
        val c = conversationTasks(all, listOf("w1", "f1", "r1", "r2", "d1", "old", "gone"), NOW)
        assertEquals(listOf("w1"), c.team.waiting.ids())
        assertEquals(listOf("f1"), c.team.failed.ids())
        assertEquals(listOf("r2", "r1"), c.team.running.ids())
        assertEquals(listOf("d1"), c.team.finished.ids(), "what finished, for 24 hours; archived ones are no part of it")
        assertEquals(0, c.team.requests)
        assertEquals(TeamState.Tag.Waiting("codex"), c.team.tag)

        val order = conversationTasks(all, listOf("d1", "r1", "f1", "w1", "r2"), NOW)
        assertEquals(listOf("w1", "f1", "r2", "r1"), order.active.ids())
        assertEquals(listOf("w1", "f1", "r2", "r1", "d1"), order.list.ids())
        assertEquals(TeamState.Tag.Failed(1), conversationTasks(all, listOf("f1", "r1"), NOW).team.tag)
        assertEquals(TeamState.Tag.Working(2), conversationTasks(all, listOf("r1", "r2"), NOW).team.tag)
        assertEquals(listOf("codex", "claude"), conversationTasks(all, listOf("r1", "r2"), NOW).team.runningAgents)
        assertEquals(TeamState.Tag.Quiet, conversationTasks(all, listOf("d1", "old"), NOW).team.tag)
        assertTrue(conversationTasks(all, emptyList(), NOW).list.isEmpty())
    }

    @Test fun gitRefreshSchedulerQueuesWhileBusyAndRollsBackFailure() = runBlocking {
        var clock = NOW
        val calls = mutableListOf<GitRefreshRequestParams>()
        var shouldFail = false
        var gate: CompletableDeferred<Unit>? = null
        val pr1 = session("pr1", IDLE, -30.0, machine = "m1") { git(GitState.GIT_STATE_PUSHED, 1, PullRequestState.PULL_REQUEST_STATE_OPEN) }
        val pr2 = session("pr2", IDLE, -60.0, machine = "m2") { git(GitState.GIT_STATE_PUSHED, 2, PullRequestState.PULL_REQUEST_STATE_OPEN) }
        var blockFirst = true
        val scheduler = GitRefreshScheduler(
            scope = this,
            coalesceMillis = 10,
            nowFn = { clock },
            getSnapshot = { GitRefreshSnapshot(true, listOf(pr1, pr2)) },
            runRpc = { params ->
                calls += params
                if (blockFirst) {
                    blockFirst = false
                    val g = CompletableDeferred<Unit>()
                    gate = g
                    g.await()
                }
                if (shouldFail) throw IllegalStateException("offline")
                params.sessionIds
            },
        )
        val t1 = launch { scheduler.inspect(listOf("pr1")) }
        repeat(40) { if (gate == null) delay(10) }
        assertEquals(listOf(GitRefreshRequestParams(listOf("pr1"), true, false)), calls)

        val t2 = launch { scheduler.sweep("m2") }
        delay(15)
        gate?.complete(Unit)
        gate = null
        t1.join()
        t2.join()
        assertEquals(listOf(GitRefreshRequestParams(listOf("pr1"), true, false), GitRefreshRequestParams(listOf("pr2"), false, false)), calls)

        clock = clock.plusSeconds(1)
        scheduler.inspect(listOf("pr1"))
        assertEquals(2, calls.size)

        clock = clock.plusSeconds(6)
        shouldFail = true
        scheduler.inspect(listOf("pr1"))
        assertEquals(3, calls.size)

        shouldFail = false
        clock = clock.plusMillis(100)
        scheduler.inspect(listOf("pr1"))
        assertEquals(4, calls.size)
        scheduler.dispose()
    }

    @Test fun sectionOrderReordersAnySectionAndIncludeEmptyMachinesExposesDropTargets() {
        val d1 = session("d1", IDLE, -10.0, machine = "m1")
        val d2 = session("d2", IDLE, -20.0, machine = "m1")
        val d3 = session("d3", IDLE, -30.0, machine = "m1")
        val byStatus = secs(listOf(d1, d2, d3), SessionListLayout(group = SessionGrouping.Status), sectionOrder = mapOf("status:done" to listOf("d3", "d1", "d2")))
        assertEquals(listOf("d3", "d1", "d2"), byStatus.first { it.key == "done" }.sessions.ids())
        val byMachine = secs(
            listOf(d1, d2), SessionListLayout(group = SessionGrouping.Machine), machines = listOf("m1", "m2", "m3"), includeEmptyMachines = true,
            sectionOrder = mapOf("machine:m1" to listOf("d2", "d1")),
        )
        assertEquals(listOf("m1", "m2", "m3"), byMachine.map { it.key })
        assertEquals(listOf("d2", "d1"), byMachine[0].sessions.ids())
        assertTrue(byMachine[1].sessions.isEmpty() && byMachine[2].sessions.isEmpty())
        assertNotEquals(byMachine[0].id, byMachine[1].id)
    }
}
