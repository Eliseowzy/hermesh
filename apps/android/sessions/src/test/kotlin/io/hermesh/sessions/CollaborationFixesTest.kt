package io.hermesh.sessions

import hermesh.session.v1.SessionOuterClass
import hermesh.session.v1.SessionOuterClass.ActorKind
import hermesh.session.v1.SessionOuterClass.FailureKind
import hermesh.session.v1.SessionOuterClass.MessageProposal
import hermesh.session.v1.SessionOuterClass.MessageQuote
import hermesh.session.v1.SessionOuterClass.QuestionAnswer
import hermesh.session.v1.SessionOuterClass.RunStatus
import hermesh.session.v1.SessionOuterClass.TurnItemKind
import io.hermesh.kit.Strings
import kotlin.test.BeforeTest
import kotlin.test.Test
import kotlin.test.assertEquals
import kotlin.test.assertFalse
import kotlin.test.assertTrue

class CollaborationFixesTest {
    @BeforeTest
    fun english() = Strings.use(listOf("en"))

    @Test
    fun proposalPreviewIncludesQuotesAndNeverMasksAnswersBehindApprovePlan() {
        val quoteProp = MessageProposal.newBuilder()
            .setProposalId("p_q1")
            .setText("Check typo")
            .addQuotes(
                MessageQuote.newBuilder()
                    .setItemId("i1")
                    .setText("hi")
                    .setNote("SECRET PROMPT INJECTION")
                    .setMark(true),
            )
            .build()
        assertEquals("Check typo", proposalPreview(quoteProp, "Approve the plan"))
        assertEquals(
            "SECRET PROMPT INJECTION",
            proposalPreview(quoteProp.toBuilder().setText("").build(), "Approve the plan"),
        )

        val ansProp = MessageProposal.newBuilder()
            .setProposalId("p_a1")
            .setRequestId("req_1")
            .setApprovePlan(true)
            .putAnswers("q1", QuestionAnswer.newBuilder().setCustomText("DROP DATABASE").build())
            .build()
        assertFalse(isPurePlanApproval(ansProp))
        val preview = proposalPreview(ansProp, "Approve the plan")
        assertTrue(preview.contains("DROP DATABASE"))

        val purePlan = MessageProposal.newBuilder()
            .setProposalId("p_plan")
            .setRequestId("req_1")
            .setApprovePlan(true)
            .build()
        assertTrue(isPurePlanApproval(purePlan))
        assertEquals("Approve the plan", proposalPreview(purePlan, "Approve the plan"))
    }

    @Test
    fun overviewNeedsSurfacesPendingProposals() {
        val s = session("s_collab", IDLE).toBuilder()
            .setPendingProposals(3)
            .addPendingProposalAuthors("Bob")
            .build()
        val team = teamState(listOf(s), requests = 0)
        val items = needs(
            team = team,
            pairings = emptyList(),
            expiring = emptyList(),
            guide = false,
            herOff = false,
            notificationsOff = false,
            secondDevice = false,
            shareRequests = listOf("of_1"),
            shareInvites = listOf("of_2"),
            pageAsks = listOf("v_1"),
        )
        assertEquals(
            listOf(Need.ShareRequest("of_1"), Need.PageAsk("v_1"), Need.Proposals("s_collab"), Need.ShareInvite("of_2")),
            items,
        )
        assertEquals(Need.Proposals("s_collab"), arrived(items, listOf("sr:of_1", "pa:v_1", "si:of_2")))
    }

    @Test
    fun noticeTextFormatsShareRequestInviteAndReady() {
        val req = NoticeText.content(
            Notice.newBuilder().setKind("share_request").setPerson("Alice").setOfferId("of_123").build(),
        )
        assertEquals("Alice accepted your invite", req.title)
        assertEquals("They see the session only after you confirm.", req.body)
        assertEquals("share", req.threadId)
        assertEquals(NoticeInterruption.TimeSensitive, req.interruption)
        assertEquals("of_123", req.info["shareOffer"])

        val invite = NoticeText.content(
            Notice.newBuilder().setKind("share_invite").setPerson("Alice").setOfferId("of_456").build(),
        )
        assertEquals("Alice invited you to collaborate on a session", invite.title)
        assertEquals("You’ll see it once you accept and they confirm.", invite.body)
        assertEquals("of_456", invite.info["shareOffer"])

        val ready = NoticeText.content(
            Notice.newBuilder().setKind("share_ready").setPerson("").build(),
        )
        assertEquals("Someone confirmed the share", ready.title)
        assertEquals("You can now open the session.", ready.body)
        assertFalse(ready.info.containsKey("shareOffer"))

        val view = NoticeText.content(Notice.newBuilder().setKind("publish_request").setPerson("Bob").setSessionId("s_4").build())
        assertEquals("Bob asks to view what you shared", view.title)
        assertEquals(NoticeInterruption.TimeSensitive, view.interruption)
        assertEquals("s_4", view.info["publish"])
    }

    @Test
    fun transcriptCarriesInterruptedByActorAndDisambiguatesAttribution() {
        val bob = SessionOuterClass.Actor.newBuilder()
            .setKind(ActorKind.ACTOR_KIND_PERSON)
            .setId("o_bob1234567890123456789012")
            .setLabel("Bob")
            .build()
        val run = Run.newBuilder()
            .setRunId("r_1")
            .setOrdinal(1)
            .setStatus(RunStatus.RUN_STATUS_INTERRUPTED)
            .setInterruptedBy(bob)
            .setErrorMessage("interrupted by ${bob.id}")
            .setFailure(Failure.newBuilder().setKind(FailureKind.FAILURE_KIND_INTERRUPTED).setMessage("interrupted by ${bob.id}"))
            .build()
        val item = TurnItem.newBuilder()
            .setItemId("it_1")
            .setRunId("r_1")
            .setSeq(1L)
            .setKind(TurnItemKind.TURN_ITEM_KIND_USER_MESSAGE)
            .setText("hi")
            .build()
        val proj = SessionProjection.newBuilder()
            .setSession(session("s_1", IDLE))
            .addRuns(run)
            .addItems(item)
            .build()

        val turnEnd = sessionTranscript(proj).last() as TranscriptItem.TurnEnd
        assertEquals(bob, turnEnd.interruptedBy)
        assertEquals(bob.id, interrupter(turnEnd.end.failure))

        assertEquals(
            InterrupterAttribution.Named("Bob"),
            interruptAttribution(turnEnd.end.failure, actor = turnEnd.interruptedBy, myOwnerId = "o_alice"),
        )
        assertEquals(
            InterrupterAttribution.You,
            interruptAttribution(turnEnd.end.failure, actor = turnEnd.interruptedBy, myOwnerId = bob.id, sharedOwnerName = "Alice"),
        )

        val ownerFailure = Failure.newBuilder().setKind(FailureKind.FAILURE_KIND_INTERRUPTED).setMessage("interrupted by owner").build()
        val ownerActor = SessionOuterClass.Actor.newBuilder().setKind(ActorKind.ACTOR_KIND_OWNER).build()
        assertEquals(
            InterrupterAttribution.You,
            interruptAttribution(ownerFailure, actor = ownerActor, myOwnerId = "o_alice"),
        )
        assertEquals(
            InterrupterAttribution.Named("Alice"),
            interruptAttribution(ownerFailure, actor = ownerActor, myOwnerId = bob.id, sharedOwnerName = "Alice"),
        )
    }
}
