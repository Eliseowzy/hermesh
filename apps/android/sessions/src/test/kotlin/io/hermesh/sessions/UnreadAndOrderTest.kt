package io.hermesh.sessions

import hermesh.session.v1.SessionOuterClass.FailureKind
import hermesh.session.v1.SessionOuterClass.HerSource
import hermesh.session.v1.SessionOuterClass.SessionStatus
import java.time.Instant
import kotlin.test.Test
import kotlin.test.assertEquals
import kotlin.test.assertFalse
import kotlin.test.assertNull
import kotlin.test.assertTrue

// Ports of UnreadTests and EnvironmentOrderTests.

private fun ms(d: Instant) = d.epochSecond * 1000.0 + d.nano / 1e6

private fun unreadSession(id: String, status: SessionStatus, updated: Double = -60.0, turns: Int = 0, agent: String = "claude", parent: String? = null, failure: FailureKind? = null) =
    session(id, status, updated, agent = agent) {
        progress = progress.toBuilder().setTurnCount(turns).apply { if (failure != null) lastFailure = Failure.newBuilder().setKind(failure).build() }.build()
        if (parent != null) lineage = lineage.toBuilder().setRelationship(HER_AGENT).setParentSessionId(parent).build()
    }

class UnreadTest {
    @Test fun bootstrapSeedsExistingIdleAndLightsUpAfterRunFinishes() {
        val oldDone = unreadSession("old", IDLE, -600.0, 2)
        val skewedDone = unreadSession("skew", IDLE, 30.0, 1)
        val active = unreadSession("run", RUNNING, -5.0, 1)
        val boot = reconcileSessionReadState(null, listOf(oldDone, skewedDone, active), NOW, foreground = true)
        assertTrue(boot.changed)
        assertEquals(ms(at(30.0)), boot.state.baselineMs)
        assertEquals(mapOf("old" to 2, "skew" to 1, "run" to 0), boot.state.seenTurns)
        assertTrue(unreadCompletedSessionIds(listOf(oldDone, skewedDone, active), boot.state).isEmpty())

        val finished = unreadSession("run", IDLE, 10.0, 1)
        val next = reconcileSessionReadState(boot.state, listOf(oldDone, skewedDone, finished), at(10.0), viewedSessionId = "old", foreground = true)
        assertEquals(setOf("run"), unreadCompletedSessionIds(listOf(oldDone, skewedDone, finished), next.state))
    }

    @Test fun aChannelPlacesConversationIsNamedAfterThePlaceAndNeverUnread() {
        val boot = reconcileSessionReadState(null, emptyList(), NOW, foreground = true).state
        val place = session("place", IDLE, 10.0, agent = HER_AGENT) {
            title = ""
            progress = progress.toBuilder().setTurnCount(1).build()
            herSource = HerSource.newBuilder().setChannel("telegram").setPlaceKind("group").setPlaceName("前端组").build()
        }
        val done = unreadSession("done", IDLE, 10.0, 1)
        assertTrue(place.isChannelPlace && !done.isChannelPlace)
        assertEquals("前端组", place.displayTitle)
        assertEquals("排查昨日报错日志", place.toBuilder().setTitle("排查昨日报错日志").build().displayTitle)
        assertEquals(setOf("done"), unreadCompletedSessionIds(listOf(place, done), boot))
    }

    @Test fun whatTheOwnerSawOnAnotherDeviceIsReadHere() {
        val base = SessionReadState(ms(NOW), mapOf("s1" to 1))
        fun unread(seen: Int): Set<String> {
            val s = unreadSession("s1", IDLE, 5.0, 3).toBuilder().setSeenTurns(seen).build()
            return unreadCompletedSessionIds(listOf(s), reconcileSessionReadState(base, listOf(s), at(5.0)).state)
        }
        assertEquals(setOf("s1"), unread(0))
        assertEquals(setOf("s1"), unread(2))
        assertTrue(unread(3).isEmpty())
    }

    @Test fun aTurnStoppedOnAQuestionItGoesOnFromIsNotFinished() {
        val s = unreadSession("s1", SessionStatus.SESSION_STATUS_WAITING_INPUT, turns = 2)
        assertEquals(2, s.finishedTurns)
        assertEquals(1, s.toBuilder().setActiveRunId("r2").build().finishedTurns)
    }

    @Test fun respectsForegroundViewingAndClearsOnReturn() {
        val base = SessionReadState(ms(NOW), mapOf("s1" to 1))
        val done = unreadSession("s1", IDLE, 5.0, 2)
        val bg = reconcileSessionReadState(base, listOf(done), at(5.0), viewedSessionId = "s1", foreground = false)
        assertFalse(bg.changed)
        assertEquals(setOf("s1"), unreadCompletedSessionIds(listOf(done), bg.state))
        val fg = reconcileSessionReadState(bg.state, listOf(done), at(6.0), viewedSessionId = "s1", foreground = true)
        assertTrue(fg.changed)
        assertEquals(2, fg.state.seenTurns["s1"])
        assertTrue(unreadCompletedSessionIds(listOf(done), fg.state).isEmpty())
    }

    @Test fun handlesOfflineCompletionOlderPagesAndNonCleanSettlement() {
        val base = SessionReadState(ms(NOW))
        val list = listOf(
            unreadSession("new_done", IDLE, 15.0, 1),
            unreadSession("ancient", IDLE, -3600.0, 4),
            unreadSession("stop", IDLE, 10.0, 1, failure = FailureKind.FAILURE_KIND_INTERRUPTED),
            unreadSession("fail", IDLE, 10.0, 1, failure = FailureKind.FAILURE_KIND_RATE_LIMIT),
            unreadSession("arch", ARCHIVED, 10.0, 1),
            unreadSession("zero", IDLE, 10.0, 0),
        )
        val r = reconcileSessionReadState(base, list, at(20.0), foreground = true)
        assertEquals(setOf("new_done"), unreadCompletedSessionIds(list, r.state))
        assertEquals(4, r.state.seenTurns["ancient"])
        assertEquals(1, r.state.seenTurns["stop"])
        assertEquals(1, r.state.seenTurns["fail"])
        assertEquals(1, r.state.seenTurns["arch"])
        assertTrue(unreadCompletedSessionIds(listOf(unreadSession("ancient", IDLE, 40.0, 4)), r.state).isEmpty())
    }

    @Test fun bubblesUpCollapsedHerTreeWithStrictPriority() {
        val base = SessionReadState(ms(NOW), mapOf("h" to 1))
        val parent = unreadSession("h", IDLE, 5.0, 1, agent = HER_AGENT)
        val runningChild = unreadSession("c1", RUNNING, 6.0, 0, parent = "h")
        val doneChild = unreadSession("c2", IDLE, 7.0, 1, parent = "h")
        val unreadActive = unreadCompletedSessionIds(listOf(parent, runningChild, doneChild), base)
        assertEquals(setOf("c2"), unreadActive)
        assertNull(treeMark(parent, listOf(runningChild, doneChild), unreadActive))

        val c1Done = unreadSession("c1", IDLE, 8.0, 1, parent = "h")
        val unreadSettled = unreadCompletedSessionIds(listOf(parent, c1Done, doneChild), base)
        assertEquals(TreeMark.Unread, treeMark(parent, listOf(c1Done, doneChild), unreadSettled))
        val failedChild = unreadSession("c3", CRASHED, 9.0, 1, parent = "h")
        assertEquals(TreeMark.Failed, treeMark(parent, listOf(doneChild, failedChild), unreadSettled))
        val waitingChild = unreadSession("c4", WAITING, 10.0, 1, parent = "h")
        assertEquals(TreeMark.Waiting, treeMark(parent, listOf(doneChild, failedChild, waitingChild), unreadSettled))
    }

    @Test fun readStatePersistsAsJson() {
        val s = SessionReadState(1.5e12, mapOf("a" to 3))
        val json = kotlinx.serialization.json.Json
        assertEquals(s, json.decodeFromString(SessionReadState.serializer(), json.encodeToString(SessionReadState.serializer(), s)))
    }
}

class EnvironmentOrderTest {
    private fun item(id: String, name: String, tier: EnvironmentSortTier, rtt: Long? = null) = EnvironmentOrderItem(id, name, tier, rtt)
    private fun t(s: Double) = Instant.ofEpochMilli((s * 1000).toLong())

    @Test fun ranksAllTiersWithNameTieBreak() {
        val res = EnvironmentOrderStabilizer().update(
            listOf(
                item("off-a", "Alpha Offline", EnvironmentSortTier.Offline),
                item("unr", "Bravo Unreachable", EnvironmentSortTier.Unreachable),
                item("pause", "Charlie Paused", EnvironmentSortTier.Paused),
                item("conn", "Delta Connecting", EnvironmentSortTier.Connecting),
                item("slow", "Echo Slow", EnvironmentSortTier.Slow, 320),
                item("on-b", "Zulu Online", EnvironmentSortTier.Online, 35),
                item("on-a", "Foxtrot Online", EnvironmentSortTier.Online, 90),
            ),
            t(1000.0),
        )
        assertEquals(listOf("on-a", "on-b", "slow", "conn", "pause", "unr", "off-a"), res.orderedIds)
        assertNull(res.nextDeadline)
        assertFalse(res.didReorder)
    }

    @Test fun snapsImmediatelyOnFirstConnectedSnapshotAfterColdStart() {
        val st = EnvironmentOrderStabilizer()
        val r0 = st.update(listOf(item("linux", "Linux Studio", EnvironmentSortTier.Connecting), item("mac", "Mac mini", EnvironmentSortTier.Connecting)), t(1000.0), globalConnectivityDown = true)
        assertEquals(listOf("linux", "mac"), r0.orderedIds)
        val r1 = st.update(listOf(item("linux", "Linux Studio", EnvironmentSortTier.Offline), item("mac", "Mac mini", EnvironmentSortTier.Online, 40)), t(1000.2))
        assertEquals(listOf("mac", "linux"), r1.orderedIds)
        assertTrue(r1.didReorder)
        assertNull(r1.nextDeadline)
    }

    @Test fun resistsBriefBlipsAndRttBoundaryOscillation() {
        val st = EnvironmentOrderStabilizer(250, 180, 1.0, 2.5)
        fun two(a: EnvironmentSortTier, rttA: Long?, at: Double) = st.update(listOf(item("a", "Alpha", a, rttA), item("b", "Bravo", EnvironmentSortTier.Online, 50)), t(at))
        two(EnvironmentSortTier.Online, 50, 2000.0)
        val blip = two(EnvironmentSortTier.Connecting, null, 2001.0)
        assertEquals(listOf("a", "b"), blip.orderedIds)
        assertEquals(t(2003.5), blip.nextDeadline)
        val recovered = two(EnvironmentSortTier.Online, 60, 2002.5)
        assertEquals(listOf("a", "b"), recovered.orderedIds)
        assertNull(recovered.nextDeadline)

        assertEquals(listOf("a", "b"), two(EnvironmentSortTier.Slow, 265, 2010.0).orderedIds)
        val s2 = two(EnvironmentSortTier.Online, 230, 2011.5)
        assertEquals(listOf("a", "b"), s2.orderedIds)
        assertEquals(t(2012.5), s2.nextDeadline)
        val s3 = two(EnvironmentSortTier.Online, 220, 2012.5)
        assertEquals(listOf("b", "a"), s3.orderedIds)
        assertTrue(s3.didReorder)
        val deadband = two(EnvironmentSortTier.Online, 195, 2020.0)
        assertEquals(listOf("b", "a"), deadband.orderedIds)
        assertNull(deadband.nextDeadline)
        val h1 = two(EnvironmentSortTier.Online, 160, 2022.0)
        assertEquals(listOf("b", "a"), h1.orderedIds)
        assertEquals(t(2023.0), h1.nextDeadline)
        val h2 = two(EnvironmentSortTier.Online, 155, 2023.0)
        assertEquals(listOf("a", "b"), h2.orderedIds)
        assertTrue(h2.didReorder)
    }

    @Test fun coalescesBurstPromotionsIntoOneReorder() {
        val st = EnvironmentOrderStabilizer(promoteDwell = 1.0, demoteDwell = 2.5, coalesceMinAge = 0.4)
        val on = EnvironmentSortTier.Online
        val off = EnvironmentSortTier.Offline
        st.update(listOf(item("c", "Charlie", on, 30), item("a", "Alpha", off), item("b", "Bravo", off)), t(3000.0))
        st.update(listOf(item("c", "Charlie", on, 30), item("a", "Alpha", on, 30), item("b", "Bravo", off)), t(3001.0))
        st.update(listOf(item("c", "Charlie", on, 30), item("a", "Alpha", on, 30), item("b", "Bravo", on, 30)), t(3001.4))
        val burst = st.update(listOf(item("c", "Charlie", on, 30), item("a", "Alpha", on, 30), item("b", "Bravo", on, 30)), t(3002.0))
        assertEquals(listOf("a", "b", "c"), burst.orderedIds)
        assertTrue(burst.didReorder)
        assertNull(burst.nextDeadline)
    }

    @Test fun freezesDuringGlobalOutageAndActiveScroll() {
        val st = EnvironmentOrderStabilizer(promoteDwell = 1.0, demoteDwell = 2.5)
        assertEquals(listOf("z", "a"), st.update(listOf(item("z", "Zulu", EnvironmentSortTier.Online, 40), item("a", "Alpha", EnvironmentSortTier.Offline)), t(4000.0)).orderedIds)
        val outage = st.update(
            listOf(item("z", "Zulu", EnvironmentSortTier.Connecting), item("a", "Alpha", EnvironmentSortTier.Connecting)), t(4005.0), globalConnectivityDown = true,
        )
        assertEquals(listOf("z", "a"), outage.orderedIds)
        assertNull(outage.nextDeadline)
        val both = listOf(item("z", "Zulu", EnvironmentSortTier.Online, 40), item("a", "Alpha", EnvironmentSortTier.Online, 40))
        st.update(both, t(4010.0), interactionLocked = true)
        val stillScrolling = st.update(both, t(4015.0), interactionLocked = true)
        assertEquals(listOf("z", "a"), stillScrolling.orderedIds)
        assertNull(stillScrolling.nextDeadline)
        val released = st.update(both, t(4015.1))
        assertEquals(listOf("a", "z"), released.orderedIds)
        assertTrue(released.didReorder)
    }
}
