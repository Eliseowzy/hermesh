package io.hermesh.her

import kotlinx.coroutines.flow.takeWhile
import kotlinx.coroutines.runBlocking
import kotlin.test.Test
import kotlin.test.assertEquals
import kotlin.test.assertFailsWith
import kotlin.test.assertFalse
import kotlin.test.assertIs
import kotlin.test.assertNotNull
import kotlin.test.assertNull
import kotlin.test.assertTrue

private suspend fun reviewCall(d: HerReviewDemo, method: String, params: JSON = j()): JSON = HerConnection.call(d, "demo-mac", method, params)

private suspend fun approve(d: HerReviewDemo, decision: String = "approve") {
    val id = assertNotNull(d.session.live?.approvals?.firstOrNull()?.callID)
    reviewCall(d, "session/op", j("op" to j("type" to "approval", "call_id" to id, "decision" to j("type" to decision))))
}

class ReviewDemoTest {
    @Test fun reviewDemoRequiresApprovalAndShowsRealCards() = runBlocking {
        val d = HerReviewDemo()
        assertTrue(herChat(d.session).any { it.kind is HerItem.Kind.Question })
        d.send(HerReviewDemo.delegate, "first")
        assertEquals(1, d.session.live?.approvals?.size)
        assertEquals("demo-linux", d.session.live?.approvals?.first()?.args?.get("arguments")?.get("machine")?.string, "Her on the sample Mac delegates to another machine")
        assertNull(d.codingState)
        approve(d)
        assertEquals(HerReviewDemo.CodingState.RUNNING, d.codingState)
        assertTrue(herChat(d.session).any { (it.kind as? HerItem.Kind.Session)?.started?.sessionID == HerReviewDemo.codingID })
        assertEquals(1, herProgress(d.session).flatMap { it.tasks }.size)
        reviewCall(d, "session/op", j("op" to j("type" to "prompt", "input" to a(j("type" to "text", "text" to HerReviewDemo.showResult)))))
        assertEquals(HerReviewDemo.CodingState.DONE, d.codingState)
        assertNull(d.session.live)
        val launch = assertIs<HerProgressTask.Agent>(herProgress(d.session).first().tasks.first()).launch
        assertEquals(HerAgentState.DONE, herAgentState(launch))
        assertFalse(herSteps(assertNotNull(launch.agent).view).isEmpty())
        d.stop()
    }

    @Test fun reviewDemoDenialAndStaleApprovalCannotStartWork() = runBlocking {
        val d = HerReviewDemo()
        d.send("a sample task", "first")
        val stale = assertNotNull(d.session.live?.approvals?.firstOrNull()?.callID)
        approve(d, decision = "deny")
        assertNull(d.codingState)
        assertNull(d.session.live)
        assertFailsWith<HerRPCError> {
            reviewCall(d, "session/op", j("op" to j("type" to "approval", "call_id" to stale, "decision" to j("type" to "approve"))))
        }
        d.send("again", "second")
        assertEquals(1, d.session.live?.approvals?.size)
        d.stop()
    }

    @Test fun reviewDemoFailureRetryAndInterruption() = runBlocking {
        val d = HerReviewDemo()
        d.send(HerReviewDemo.failure, "first")
        approve(d)
        d.complete()
        assertEquals(HerReviewDemo.CodingState.FAILED, d.codingState)
        assertNotNull(d.session.failure)
        d.send(HerReviewDemo.retry, "retry")
        approve(d)
        assertNull(d.session.failure)
        reviewCall(d, "session/op", j("op" to j("type" to "interrupt")))
        d.complete()
        assertEquals(HerReviewDemo.CodingState.STOPPED, d.codingState, "a late completion cannot undo interruption")
        assertNull(d.session.live)
        assertNull(d.session.agents.last().view.live)
        assertFailsWith<HerRPCError> { d.send(HerReviewDemo.showResult, "late-result") }
        d.stop()
    }

    @Test fun reviewDemoIsDisposableAndRefusesExternalOperations() = runBlocking {
        val d = HerReviewDemo()
        d.send("once", "same")
        val seq = d.session.lastSeq
        d.send("once", "same")
        assertEquals(seq, d.session.lastSeq)
        for (method in listOf("auth/connect", "models/connect", "files/read", "connectors/connect", "shell")) {
            assertFailsWith<HerRPCError>(method) { reviewCall(d, method) }
        }
        d.stop()
        assertFailsWith<HerRPCError> { d.send("late", "late") }
        val fresh = HerReviewDemo()
        assertEquals(0, fresh.session.lastSeq)
        assertNull(fresh.codingState)
        assertNull(fresh.session.live)
        fresh.stop()
    }

    @Test fun reviewDemoReopensByReplayingTheSameProtocolEvents() = runBlocking {
        val d = HerReviewDemo()
        d.send(HerReviewDemo.delegate, "first")
        approve(d)
        d.complete()
        val c = HerConnection(d, "demo-mac")
        var restored: HerSession? = null
        c.open(listOf("bots/open" to j("bot_id" to "her"))).takeWhile { event ->
            when (event) {
                is HerConnectionEvent.Opened -> event.responses.firstOrNull()?.getOrNull()?.let { restored = HerSession.snapshot(it["snapshot"]) }
                is HerConnectionEvent.Notification -> if (event.method == "session/event") restored?.apply(event.params["event"])
            }
            restored?.lastSeq != d.session.lastSeq
        }.collect {}
        assertEquals(d.session, restored)
        d.stop()
    }
}
