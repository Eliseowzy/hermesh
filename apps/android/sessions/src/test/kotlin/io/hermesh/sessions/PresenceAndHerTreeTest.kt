package io.hermesh.sessions

import hermesh.local.v1.Local
import hermesh.machine.v1.Machine
import hermesh.session.v1.SessionOuterClass
import hermesh.session.v1.SessionOuterClass.ProviderInstance
import hermesh.session.v1.SessionOuterClass.SessionStatus
import java.time.Instant
import kotlin.test.Test
import kotlin.test.assertEquals
import kotlin.test.assertFalse
import kotlin.test.assertNull
import kotlin.test.assertTrue

// Ports of AgentPresenceTests and HerTreeTests (docs/her-conversations.md §3.4, §3.5).

private fun provider(id: String, installed: Boolean = true, authenticated: Boolean = true) =
    ProviderInstance.newBuilder().setInstanceId(id).setEnabled(true).setInstalled(installed).setAuthenticated(authenticated).build()

private fun status(name: String, available: Boolean = true, loggedIn: Boolean = false, checking: Boolean = false, disabled: Boolean = false) =
    Machine.AgentStatus.newBuilder().setName(name).setAvailable(available).setLoggedIn(loggedIn).setChecking(checking).setDisabled(disabled).build()

private fun machine(id: String, local: Boolean, online: Boolean, vararg agents: Machine.AgentStatus) = Local.Machine.newBuilder().setMachineId(id).setLocal(local)
    .setOnline(online).setStatus(Machine.MachineStatus.newBuilder().addAllAgents(agents.toList())).build()

class AgentPresenceTest {
    @Test fun ordersReadyAndSignedOutProviders() {
        val live = agentPresenceOf(
            listOf(provider("deepseek"), provider(HER_AGENT), provider("gemini", authenticated = false), provider("cursor"), provider("codex", false, false), provider("claude")),
            true, activeProviderId = "cursor",
        )
        assertEquals(AgentPresence(listOf("cursor", "claude", "deepseek"), listOf("gemini"), true), live)
        assertEquals(AgentPresence(emptyList(), listOf("gemini"), true), agentPresenceOf(listOf(provider(HER_AGENT), provider("gemini", authenticated = false)), true))
        val fromStatus = agentPresenceOf(
            emptyList(), false, listOf(status("kimi", loggedIn = true), status("gemini", loggedIn = true), status("claude", loggedIn = false)), "kimi",
        )
        assertEquals(AgentPresence(listOf("kimi", "gemini"), listOf("claude"), true), fromStatus)
        assertEquals(AgentPresence(emptyList(), emptyList(), false), agentPresenceOf(emptyList(), false, listOf(status("claude", available = false, checking = true))))
    }

    @Test fun pickAgentMachinePrefersReadyRemoteOverEmptyLocal() {
        val emptyLocal = machine("m-local", true, true, status("claude", available = false))
        val readyRemote = machine("m-mini", false, true, status("codex", loggedIn = true))
        val offlineSignedOut = machine("m-devbox", false, false, status("claude", loggedIn = false))
        val machines = listOf(emptyLocal, readyRemote, offlineSignedOut)
        assertEquals("m-mini", pickAgentMachine(machines)?.machineId)
        assertEquals("m-local", pickAgentMachine(machines, lastMachineId = "m-local")?.machineId)
        assertEquals("m-devbox", pickAgentMachine(machines, lastMachineId = "m-devbox")?.machineId)
        assertEquals("m-mini", pickAgentMachine(machines, lastMachineId = "m-removed")?.machineId)
        assertEquals("m-local", pickAgentMachine(machines, askedMachineId = "m-local", lastMachineId = "m-mini")?.machineId)
        val claudeLocal = machine("m-claude", true, true, status("claude", loggedIn = true))
        assertEquals("m-mini", pickAgentMachine(listOf(claudeLocal, readyRemote), preferredMachineId = "m-mini", askedAgentId = "codex", lastMachineId = "m-claude")?.machineId)
        assertEquals("m-mini", pickAgentMachine(listOf(claudeLocal, readyRemote), preferredMachineId = "m-claude", askedAgentId = "codex", lastMachineId = "m-claude")?.machineId)

        val projects = listOf(
            Local.Project.newBuilder().setMachineId("m-mini").setProjectId("relay").addAgents("claude").build(),
            Local.Project.newBuilder().setMachineId("m-mini").setProjectId("web").build(),
        )
        assertEquals(SCRATCH_PROJECT, projectOnMachine(projects, "m-mini", "", SCRATCH_PROJECT, "web"))
        assertEquals("web", projectOnMachine(projects, "m-mini", "", null, "web"))
        assertEquals("web", projectOnMachine(projects, "m-mini", "", "relay", "web", agentId = "codex"))

        val empty = AgentPresence(emptyList(), emptyList(), true)
        assertTrue(hasAnyReadyAgent(machines, "m-local", empty))
        assertTrue(allReachableAgentsKnown(machines, "m-local", empty))
        assertFalse(hasAnyReadyAgent(listOf(emptyLocal), "m-local", empty))
    }

    @Test fun disabledAgentsAreHiddenFromPresenceAndLimits() {
        val fromStatus = agentPresenceOf(
            emptyList(), false,
            listOf(status("claude", loggedIn = true, disabled = true), status("codex", loggedIn = true), status("cursor", loggedIn = false, disabled = true)),
        )
        assertEquals(AgentPresence(listOf("codex"), emptyList(), true), fromStatus)
        val m = machine("m1", false, false, status("claude", loggedIn = true, disabled = true), status("codex", loggedIn = true))
        assertEquals(listOf("codex"), machineReadyAgents(m))
        assertEquals(listOf("codex"), agentLimits(listOf(MachineAgents("m1", m.status.agentsList)), Instant.now()).map { it.agent })
    }
}

private fun herConv(id: String, status: SessionStatus, updated: Double = -60.0, created: Double? = null) =
    session(id, status, updated, created, by = "owner", project = "scratch", agent = "her", machine = "mHer")

private fun sentWork(id: String, parent: String, status: SessionStatus, updated: Double = -60.0, project: String = "app", agent: String = "claude") =
    session(id, status, updated, by = "cHer", project = project, agent = agent) {
        lineage = SessionOuterClass.SessionLineage.newBuilder().setParentSessionId(parent).setRelationship("her").build()
    }

private fun sections(all: List<Session>, view: SessionListLayout = SessionListLayout()) = sessionSections(all, view, false, NOW, zone = UTC)

class HerTreeTest {
    @Test fun herConversationAndParentDetection() {
        val sub = session("sub", IDLE) { lineage = SessionOuterClass.SessionLineage.newBuilder().setParentSessionId("x").setRelationship("subagent").build() }
        assertTrue(herConv("h", IDLE).isHerConversation)
        assertFalse(sub.isHerConversation)
        assertEquals("h", sentWork("t", "h", IDLE).herParentId)
        assertNull(sub.herParentId)
    }

    @Test fun nestedByStatusWorkGoesWithItsConversation() {
        val all = listOf(
            herConv("plan", IDLE, -3000.0), sentWork("bench", "plan", WAITING, -60.0), sentWork("e2e", "plan", RUNNING, -30.0),
            herConv("week", IDLE, -86400.0), session("react", RUNNING),
        )
        val secs = sections(all)
        assertEquals(listOf("attention", "active", "done"), secs.map { it.key })
        assertEquals(listOf("plan"), secs[0].sessions.map { it.sessionId })
        assertEquals(listOf("react"), secs[1].sessions.map { it.sessionId })
        assertEquals(listOf("week"), secs[2].sessions.map { it.sessionId })
        assertEquals(listOf("e2e", "bench"), childrenOf(all, SessionListLayout())["plan"]?.map { it.sessionId })
    }

    @Test fun treeStatusAndTreeMark() {
        val h = herConv("h", IDLE)
        assertEquals(SessionBucket.Done, treeStatus(h, listOf(sentWork("a", "h", IDLE))))
        assertEquals(SessionBucket.Active, treeStatus(h, listOf(sentWork("a", "h", RUNNING))))
        assertEquals(SessionBucket.Attention, treeStatus(h, listOf(sentWork("a", "h", RUNNING), sentWork("b", "h", WAITING))))
        assertEquals(TreeMark.Waiting, treeMark(h, listOf(sentWork("b", "h", WAITING))))
        assertEquals(TreeMark.Failed, treeMark(h, listOf(sentWork("b", "h", CRASHED))))
        assertNull(treeMark(h, listOf(sentWork("b", "h", RUNNING))))
    }

    @Test fun nestedByDateConversationMovesWithLatestWork() {
        val secs = sections(listOf(herConv("old", IDLE, -5 * 86400.0), sentWork("fresh", "old", IDLE, -60.0)), SessionListLayout(group = SessionGrouping.Date))
        assertEquals(listOf("today"), secs.map { it.key })
        assertEquals(listOf("old"), secs[0].sessions.map { it.sessionId })
    }

    @Test fun byProjectAndByAgentHerComesFirst() {
        val all = listOf(herConv("h", IDLE), sentWork("w", "h", IDLE, project = "web", agent = "codex"), session("a", IDLE, project = "api", agent = "claude"))
        val secs = sections(all, SessionListLayout(group = SessionGrouping.Project))
        assertEquals(listOf(HER_SECTION, "api"), secs.map { it.key })
        assertEquals(listOf("h"), secs[0].sessions.map { it.sessionId })
        assertEquals(listOf(HER_SECTION, "api", "web"), sections(all, SessionListLayout(group = SessionGrouping.Project, nest = false)).map { it.key })
        assertTrue(childrenOf(all, SessionListLayout(nest = false)).isEmpty())
        assertEquals(listOf("her", "claude"), sections(all, SessionListLayout(group = SessionGrouping.Agent)).map { it.key })
        assertEquals(listOf("her", "claude", "codex"), sections(all, SessionListLayout(group = SessionGrouping.Agent, nest = false)).map { it.key })
    }

    @Test fun pinnedAndArchivedAndSliceAndArchivableRules() {
        val h = herConv("h", IDLE).toBuilder().setPinned(true).build()
        val w = sentWork("w", "h", RUNNING).toBuilder().setPinned(true).build()
        val secs = sections(listOf(h, w))
        assertEquals(listOf("pinned"), secs.map { it.key })
        assertEquals(listOf("h"), secs[0].sessions.map { it.sessionId })

        val arch = herConv("arch", ARCHIVED)
        val orphan = sentWork("orphan", "arch", IDLE)
        assertTrue(childrenOf(listOf(arch, orphan), SessionListLayout()).isEmpty())
        assertEquals(listOf("orphan"), sections(listOf(arch, orphan)).flatMap { it.sessions }.map { it.sessionId })

        val kids = (0 until 8).map { i -> sentWork("k$i", "h", if (i == 7) RUNNING else IDLE, -60.0 * (i + 1)) }
        val folded = sliceChildren(kids, false)
        assertEquals(CHILDREN_INITIAL_LIMIT, folded.visible.size)
        assertTrue("k7" in folded.visible.map { it.sessionId })
        assertEquals(3, folded.hiddenCount)
        assertEquals(0, sliceChildren(kids, true).hiddenCount)
        assertEquals(0, sliceChildren(kids.take(5), false).hiddenCount)

        val idleHer = herConv("idleHer", IDLE)
        assertTrue(isTreeArchivable(idleHer, listOf(sentWork("a", "idleHer", IDLE))))
        assertFalse(isTreeArchivable(idleHer, listOf(sentWork("a", "idleHer", RUNNING))))
    }

    @Test fun conversationWithRunningOrWaitingChildrenStaysActiveEverywhere() {
        val h = herConv("h", IDLE, -120.0)
        val runChild = sentWork("c_run", "h", RUNNING, -30.0)
        val settledOther = session("done_1", IDLE, -10.0)
        val flat = sections(listOf(h, runChild, settledOther), SessionListLayout(group = SessionGrouping.Status, nest = false))
        assertEquals(listOf("active", "done"), flat.map { it.key })
        assertEquals(listOf("h", "c_run"), flat[0].sessions.map { it.sessionId })
        assertEquals(listOf("done_1"), flat[1].sessions.map { it.sessionId })

        val tRun = teamState(listOf(h, runChild, settledOther), 0)
        assertTrue("h" in tRun.running.map { it.sessionId })
        assertEquals(listOf("done_1"), tRun.finished.map { it.sessionId })
        val tWait = teamState(listOf(h, sentWork("c_wait", "h", WAITING, -20.0), settledOther), 0)
        assertEquals(listOf("c_wait"), tWait.waiting.map { it.sessionId })
        assertEquals(listOf("done_1"), tWait.finished.map { it.sessionId })

        assertEquals(listOf("c_run", "h", "done_1"), searchSessions(listOf(settledOther, h, runChild), "", SessionFilter()) { it.sessionId }.map { it.sessionId })
        val many = (0 until 7).map { i -> herConv("h_$i", IDLE, -10.0 * (i + 1)) }
        val lateKids = mapOf(many[6].sessionId to listOf(sentWork("c_late", many[6].sessionId, RUNNING)))
        assertTrue(many[6].sessionId in sliceSectionSessions(many, SessionGrouping.Project, 5, null, lateKids).visible.map { it.sessionId })
    }
}
