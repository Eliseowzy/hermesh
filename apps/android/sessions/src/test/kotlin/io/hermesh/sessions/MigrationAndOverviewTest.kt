package io.hermesh.sessions

import hermesh.local.v1.Local
import hermesh.machine.v1.Machine
import hermesh.session.v1.SessionOuterClass.FailureKind
import io.hermesh.kit.Pt
import kotlin.test.Test
import kotlin.test.assertEquals
import kotlin.test.assertNull
import kotlin.test.assertTrue

// Ports of MigrationTests and OverviewTests.

private fun migMachine(
    id: String,
    name: String? = null,
    online: Boolean = true,
    local: Boolean = false,
    paused: Boolean = false,
    abilities: List<String> = listOf("session_quotes", "session_migration", "git"),
    agents: List<String> = listOf("claude", "codex"),
    diskFreeBytes: Long = MIGRATION_MIN_FREE_BYTES * 20,
): Local.Machine = Local.Machine.newBuilder().setMachineId(id).setMachineName(name ?: id).setOnline(online).setLocal(local)
    .setStatus(
        Machine.MachineStatus.newBuilder().setPaused(paused).addAllAbilities(abilities).setDiskFreeBytes(diskFreeBytes)
            .addAllAgents(agents.map { Machine.AgentStatus.newBuilder().setName(it).setAvailable(true).setLoggedIn(true).build() }),
    ).build()

private fun migProject(machineId: String, projectId: String, remote: String = "github.com/hermeshai/hermesh", repo: Boolean = true): Local.Project =
    Local.Project.newBuilder().setMachineId(machineId).setProjectId(projectId).setRepo(repo)
        .apply { if (remote.isNotEmpty()) repoIdentity = repoIdentity.toBuilder().setCanonicalRemote(remote).build() }.build()

class MigrationTest {
    @Test fun evaluateMigrationTargetAndContinueOnMenuParity() {
        val mac = migMachine("m_mac", "Mac mini", local = true)
        val dev = migMachine("m_dev", "Linux Studio", agents = listOf("codex"))
        val noProj = migMachine("m_noproj", "Cloud Empty")
        val offline = migMachine("m_off", "Home Box", online = false)
        val projects = listOf(migProject("m_mac", "hermesh"), migProject("m_dev", "hermesh-dev"), migProject("m_off", "hermesh"))

        val idleCodex = session("s1", IDLE, project = "hermesh", agent = "codex", machine = "m_mac")
        assertEquals(MigrationPreflight.Ready("hermesh-dev"), evaluateMigrationTarget(idleCodex, dev, mac, projects))
        val runningClaude = session("s2", RUNNING, project = "hermesh", agent = "claude", machine = "m_mac")
        assertEquals(
            MigrationPreflight.Resolve(MigrationResolveDetails("hermesh-dev", true, listOf("codex"), true, false)),
            evaluateMigrationTarget(runningClaude, dev, mac, projects),
        )

        val menu = evaluateContinueOnMenu(idleCodex, listOf(mac, offline, noProj, dev), projects)
        val targets = (menu as ContinueOnMenuState.Submenu).targets
        assertEquals(listOf("m_noproj", "m_dev"), targets.map { it.machine.machineId })
        assertEquals(MigrationPreflight.Blocked(MigrationBlockReason.ProjectMissing("hermesh")), targets[0].preflight)
        assertEquals(MigrationPreflight.Ready("hermesh-dev"), targets[1].preflight)
        assertEquals(ContinueOnMenuState.Disabled(ContinueOnDisabledReason.NoOnlineEnvironment), evaluateContinueOnMenu(idleCodex, listOf(mac, offline), projects))
        assertEquals(ContinueOnMenuState.Hidden, evaluateContinueOnMenu(idleCodex, listOf(mac), projects))
    }

    @Test fun bytesAreFormattedAsOnTheMac() {
        assertEquals("0 B", formatMigrationBytes(0))
        assertEquals("512 B", formatMigrationBytes(512))
        assertEquals("1.5 KB", formatMigrationBytes(1536))
        assertEquals("12 MB", formatMigrationBytes(12L * 1024 * 1024))
    }
}

private fun failedSession(id: String, by: String = "c1", machine: String = "m1") =
    session(id, IDLE, by = by, machine = machine) { progress = progress.toBuilder().setLastFailure(Failure.newBuilder().setKind(FailureKind.FAILURE_KIND_UNKNOWN)).build() }

class OverviewTest {
    @Test fun whatNeedsTheOwnerIsInOrderOfUrgency() {
        val asked = ask(session("q1", WAITING, -10.0))
        val askedEarlier = ask(session("q0", WAITING, -90.0))
        val team = teamState(listOf(session("r", RUNNING), failedSession("f"), askedEarlier, asked, session("d", IDLE)), 1)
        val all = needs(team, listOf("482913"), listOf("g1"), guide = true, herOff = true, notificationsOff = true, secondDevice = true)
        assertEquals(listOf("q:q1", "q:q0", "p:482913", "f:f", "g:g1", "guide", "her", "notifications", "device"), all.map { it.id })
        assertTrue(needs(teamState(listOf(session("d", IDLE)), 0), emptyList(), emptyList(), false, false, false, false).isEmpty())
    }

    @Test fun theDeckKeepsItsPlace() {
        val all = listOf(Need.Question("a"), Need.Pairing("1"), Need.Failed("b"))
        assertEquals(0, deckFront(all, null, 0))
        assertEquals(1, deckFront(all, "p:1", 0))
        assertEquals(1, deckFront(listOf(Need.Question("a"), Need.Failed("b")), "p:1", 1))
        assertEquals(0, deckFront(listOf(Need.Question("a")), "f:b", 2))
        assertEquals(0, deckFront(emptyList(), "q:a", 0))
        assertEquals(Need.Pairing("1"), arrived(all, listOf("q:a", "f:b")))
        assertNull(arrived(all, listOf("q:a", "p:1")))
        assertNull(arrived(all, all.map { it.id }))
    }

    @Test fun theMapOfOneSenderAndOneEnvironmentDrawsThemAlone() {
        val map = linkMap(listOf(MapSender("her", "Her")), listOf(MapEnvironment("m1", "MacBook Pro", agents = listOf("claude"))), teamState(emptyList(), 0), "You")
        assertEquals(listOf("s:her"), map.senders.map { it.id })
        assertEquals(listOf("e:m1"), map.environments.map { it.id })
        assertTrue(map.lines.isEmpty())
        val layout = LinkMapLayout.of(map, 329.0)
        assertTrue(layout.frames.size == 2 && layout.links.size == 2)
    }

    @Test fun theMapMergesSessionsBetweenTheSameNodesAndWeightsTheirLine() {
        val asked = ask(session("q", WAITING, by = "her", machine = "m1"))
        val team = teamState(
            listOf(
                session("r1", RUNNING, by = "her", machine = "m1"), asked, failedSession("f", by = "gpt", machine = "m2"),
                session("r2", QUEUED, by = "cursor", machine = "m3"), session("done", IDLE, by = "claude", machine = "m3"),
                session("mine", RUNNING, by = "owner", machine = "m1"), session("gone", RUNNING, by = "revoked", machine = "m1"),
            ),
            0,
        )
        val senders = listOf("claude", "gpt", "cursor", "her").map { MapSender(it, it) }
        val environments = listOf(MapEnvironment("m3", "vps", online = false), MapEnvironment("m2", "mini"), MapEnvironment("m1", "MacBook", local = true))
        val map = linkMap(senders, environments, team, "You")
        assertEquals(listOf("s:her", "s:gpt", "s:cursor", "s:owner", "s:claude"), map.senders.map { it.id })
        assertEquals("You", map.senders.first { it.id == "s:owner" }.title)
        assertEquals(listOf("e:m1", "e:m2", "e:m3"), map.environments.map { it.id })
        assertEquals(true, map.environments.last().offline)
        assertEquals(setOf("s:her|e:m1", "s:gpt|e:m2", "s:cursor|e:m3", "s:owner|e:m1"), map.lines.map { it.id }.toSet())
        val herLine = map.lines.first { it.id == "s:her|e:m1" }
        val gptLine = map.lines.first { it.id == "s:gpt|e:m2" }
        assertTrue(herLine.count == 2 && herLine.atWork)
        assertTrue(gptLine.count == 1 && !gptLine.atWork)
        assertTrue(herLine.strokeWidth > gptLine.strokeWidth && gptLine.strokeWidth == 1.5)
        assertEquals(2.8, LinkMap.Line("s:owner", "e:m1", 10, true).strokeWidth)
        assertEquals(listOf("s:cursor|e:m3", "s:her|e:m1", "s:owner|e:m1"), map.lines.filter { it.atWork }.map { it.id }.sorted())

        val layout = LinkMapLayout.of(map, 337.0)
        assertTrue(layout.size.height == 240.0 && LinkMapLayout.height(map) == 240.0)
        val way = layout.ways.getValue("s:her|e:m1")
        val her = layout.frames.getValue("s:her")
        val m1 = layout.frames.getValue("e:m1")
        assertEquals(2, way.size)
        assertEquals(Pt(her.maxX, her.midY), way[0].from)
        assertEquals(Pt(m1.minX, m1.midY), way[1].to)
        assertEquals(setOf("s:her", "e:m1"), map.touched("s:her", team.running + team.waiting + team.failed + team.finished))
        assertEquals(listOf("r2", "done"), sessionsThrough("e:m3", team).map { it.sessionId })
    }

    @Test fun aSideWithNoRoomSaysHowManyMore() {
        val map = linkMap(
            (1..8).map { MapSender("c$it", "c$it") }, (1..3).map { MapEnvironment("m$it", "m$it") },
            teamState(listOf(session("r", RUNNING, by = "c8")), 0), "You",
        )
        assertTrue(map.senders.size == 6 && map.senders.first().id == "s:c8" && map.senders.last().kind == LinkMap.Kind.More(3))
        assertEquals(3, map.environments.size)
    }

    @Test fun theOverviewIsMadeFast() {
        val all = (0 until 500).map { i -> session("s$i", if (i % 9 == 0) RUNNING else IDLE, -i.toDouble(), by = "c${i % 5}", machine = "m${i % 3}") }
        val senders = (0 until 5).map { MapSender("c$it", "c$it") }
        val environments = (0 until 3).map { MapEnvironment("m$it", "m$it") }
        var lines = 0
        val start = System.nanoTime()
        repeat(20) {
            val team = teamState(all, 0)
            val map = linkMap(senders, environments, team, "You")
            lines += LinkMapLayout.of(map, 337.0).ways.size
            needs(team, emptyList(), emptyList(), false, false, false, false)
        }
        val took = (System.nanoTime() - start) / 1_000_000
        assertEquals(20 * 5, lines)
        assertTrue(took < 20 * 20, "500 held sessions: ${took / 20} ms a pass")
    }
}
