package io.hermesh.sessions

import hermesh.session.v1.SessionOuterClass.SessionStatus
import hermesh.session.v1.SessionOuterClass.SideChatSummary
import kotlin.test.Test
import kotlin.test.assertEquals
import kotlin.test.assertFalse
import kotlin.test.assertNull
import kotlin.test.assertTrue

class SideChatTest {
    @Test fun aSideQuestionIsBtwOrSideAtTheStart() {
        assertEquals("why three times?", sideCommand("/btw why three times?"))
        assertEquals("two\nlines", sideCommand("  /side\n  two\nlines "))
        assertEquals("", sideCommand("/btw"))
        assertEquals("", sideCommand("/btw "))
        assertNull(sideCommand("/btwx no"))
        assertNull(sideCommand("say /btw no"))
    }

    @Test fun aSideChatIsUnreadOnceAnAnswerEnded() {
        fun side(turns: Int, seen: Int, status: SessionStatus) =
            sideChatUnread(SideChatSummary.newBuilder().setTurnCount(turns).setSeenTurns(seen).setStatus(status).build())
        assertFalse(sideChatUnread(SideChatSummary.getDefaultInstance()))
        assertFalse(side(1, 0, SessionStatus.SESSION_STATUS_RUNNING))
        assertTrue(side(1, 0, SessionStatus.SESSION_STATUS_IDLE))
        assertFalse(side(1, 1, SessionStatus.SESSION_STATUS_IDLE))
        assertFalse(side(0, 0, SessionStatus.SESSION_STATUS_RUNNING))
        assertTrue(side(3, 1, SessionStatus.SESSION_STATUS_RUNNING))
    }
}
