package io.hermesh.sessions

import com.google.protobuf.Timestamp
import hermesh.local.v1.Local.PublishedSessions
import hermesh.publish.v1.Publish.PublishMode
import hermesh.publish.v1.Publish.PublishedSession
import hermesh.publish.v1.Publish.PublishedSessionViewer
import hermesh.publish.v1.Publish.PublishedViewerState
import hermesh.session.v1.SessionOuterClass.Session
import hermesh.session.v1.SessionOuterClass.SessionStatus
import kotlin.test.Test
import kotlin.test.assertEquals
import kotlin.test.assertFalse
import kotlin.test.assertNull
import kotlin.test.assertTrue

// Ports of PublishedTests.

private fun viewer(id: String, state: PublishedViewerState) = PublishedSessionViewer.newBuilder().setViewerId(id).setState(state).build()

private fun page(turns: Int, mode: PublishMode = PublishMode.PUBLISH_MODE_PEOPLE): PublishedSession =
    PublishedSession.newBuilder().setPublishId("p1").setSessionId("s1").setMode(mode).setTurnCount(turns)
        .setCapturedAt(Timestamp.newBuilder().setSeconds(1000))
        .addViewers(viewer("a", PublishedViewerState.PUBLISHED_VIEWER_STATE_ASKED))
        .addViewers(viewer("b", PublishedViewerState.PUBLISHED_VIEWER_STATE_ADDED))
        .addViewers(viewer("c", PublishedViewerState.PUBLISHED_VIEWER_STATE_DECLINED))
        .build()

private fun turns(n: Int, status: SessionStatus = IDLE, started: Long = 940): Session =
    session("s1", status) {
        progress = progress.toBuilder().setTurnCount(n).setTurnStartedAt(Timestamp.newBuilder().setSeconds(started)).build()
        if (status == SessionStatus.SESSION_STATUS_WAITING_INPUT) activeRunId = "r"
    }

class PublishedTest {
    @Test fun aPageKnowsWhatTheSessionHasSince() {
        assertNull(page(2).newerTurns(turns(2)))
        assertEquals(3, page(2).newerTurns(turns(5)))
        assertNull(page(2).newerTurns(turns(3, RUNNING, 1005)), "one still running is not there to share yet")
        assertNull(page(2).newerTurns(turns(3, SessionStatus.SESSION_STATUS_WAITING_INPUT, 1005)))
        assertEquals(0, page(2).newerTurns(turns(1)), "rewound")
        assertEquals(0, page(2).newerTurns(turns(2, IDLE, 1005)), "rewound, and went on to as many")
    }

    @Test fun whoAsksAndWhoMayShare() {
        assertEquals(listOf("a"), page(1).asks.map { it.viewerId })
        assertEquals(listOf("b"), page(1).added.map { it.viewerId })
        assertTrue(page(1, PublishMode.PUBLISH_MODE_PUBLIC).asks.isEmpty(), "with everyone let in, nobody has to ask")

        assertFalse(PublishedSessions.getDefaultInstance().canPublish(turns(1)), "the center serves no pages")
        assertTrue(PublishedSessions.getDefaultInstance().canPublish(turns(1), selfHosted = true), "an own server's entry says what sharing needs")
        assertFalse(PublishedSessions.getDefaultInstance().canPublish(turns(0), selfHosted = true))
        val list = PublishedSessions.newBuilder().setAvailable(true).build()
        assertTrue(list.canPublish(turns(1)))
        assertFalse(list.canPublish(turns(0)))
        assertFalse(list.canPublish(turns(1, RUNNING)))
        val shared = list.toBuilder().addSessions(page(1)).build()
        assertTrue(shared.canPublish(turns(1, RUNNING)))
        assertNull(shared.page("s2"))
    }
}
