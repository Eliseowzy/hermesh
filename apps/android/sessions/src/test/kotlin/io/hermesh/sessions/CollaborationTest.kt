package io.hermesh.sessions

import hermesh.session.v1.SessionOuterClass.Actor
import hermesh.session.v1.SessionOuterClass.ActorKind
import hermesh.session.v1.SessionOuterClass.MessageProposal
import hermesh.session.v1.SessionOuterClass.ProposalStatus
import hermesh.session.v1.SessionOuterClass.Run
import hermesh.session.v1.SessionOuterClass.RunStatus
import hermesh.session.v1.SessionOuterClass.SessionEvent
import hermesh.session.v1.SessionOuterClass.SessionProjection
import hermesh.session.v1.SessionOuterClass.TurnItem
import hermesh.session.v1.SessionOuterClass.TurnItemKind
import kotlin.test.Test
import kotlin.test.assertEquals
import kotlin.test.assertTrue

// Session collaborators (docs/collaboration-collaborator.md), as ThreadsTests.swift checks them.
class CollaborationTest {
    @Test fun waitingMessagesShowWhileTheyWaitOrUntilTheirDeclineIsSeen() {
        fun event(status: ProposalStatus, acknowledged: Boolean = false, seq: Long) = SessionEvent.newBuilder().setSeq(seq).setType("proposal.updated")
            .setProposal(MessageProposal.newBuilder().setProposalId("p1").setStatus(status).setAcknowledged(acknowledged).setText("check the tests"))
            .build()
        var state = applySessionEvent(event(ProposalStatus.PROPOSAL_STATUS_PENDING, seq = 1), null)
        assertEquals(listOf("check the tests"), state.proposalsList.map { it.text })
        state = applySessionEvent(event(ProposalStatus.PROPOSAL_STATUS_DECLINED, seq = 2), state)
        assertEquals(listOf(ProposalStatus.PROPOSAL_STATUS_DECLINED), state.proposalsList.map { it.status })
        state = applySessionEvent(event(ProposalStatus.PROPOSAL_STATUS_DECLINED, acknowledged = true, seq = 3), state)
        assertTrue(state.proposalsList.isEmpty())
        state = applySessionEvent(event(ProposalStatus.PROPOSAL_STATUS_PENDING, seq = 4), state)
        state = applySessionEvent(event(ProposalStatus.PROPOSAL_STATUS_SENT, seq = 5), state)
        assertTrue(state.proposalsList.isEmpty())
    }

    @Test fun bylinesNameThePersonWhoWroteAMessageAndWhetherItsOwnerSentIt() {
        val zhou = Actor.newBuilder().setKind(ActorKind.ACTOR_KIND_PERSON).setId("o_zhou").setLabel("Zhou").build()
        val owner = Actor.newBuilder().setKind(ActorKind.ACTOR_KIND_OWNER).setId("owner").build()
        val proj = SessionProjection.newBuilder()
            .addRuns(Run.newBuilder().setRunId("r1").setOrdinal(1).setStatus(RunStatus.RUN_STATUS_COMPLETED).setAuthor(zhou).setApprovedBy(owner))
            .addItems(TurnItem.newBuilder().setItemId("i1").setRunId("r1").setSeq(1).setKind(TurnItemKind.TURN_ITEM_KIND_USER_MESSAGE).setText("check the tests"))
            .addItems(TurnItem.newBuilder().setItemId("i2").setRunId("r1").setSeq(2).setKind(TurnItemKind.TURN_ITEM_KIND_USER_MESSAGE).setText("and the docs").setActor(owner))
            .build()
        val users = sessionTranscript(proj).filterIsInstance<TranscriptItem.User>().map { it.seq }
        val bylines = sessionBylines(proj)
        assertEquals(listOf(Byline("o_zhou", "Zhou", true), null), users.map { bylines[it] })
    }
}
