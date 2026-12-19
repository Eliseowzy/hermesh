import Foundation
import HermeshProto
import Testing
@testable import HermeshSessions

@Test func proposalPreviewIncludesQuotesAndNeverMasksAnswersBehindApprovePlan() {
    var quoteProp = Hermesh_Session_V1_MessageProposal()
    quoteProp.proposalID = "p_q1"
    quoteProp.text = "Check typo"
    var q = Hermesh_Session_V1_MessageQuote()
    q.itemID = "i1"
    q.text = "hi"
    q.note = "SECRET PROMPT INJECTION"
    q.mark = true
    quoteProp.quotes = [q]

    #expect(proposalPreview(quoteProp, approvesPlan: "Approve the plan") == "Check typo")

    var emptyTextQuoteProp = quoteProp
    emptyTextQuoteProp.text = ""
    #expect(proposalPreview(emptyTextQuoteProp, approvesPlan: "Approve the plan") == "SECRET PROMPT INJECTION")

    var ansProp = Hermesh_Session_V1_MessageProposal()
    ansProp.proposalID = "p_a1"
    ansProp.requestID = "req_1"
    ansProp.approvePlan = true
    var ans = Hermesh_Session_V1_QuestionAnswer()
    ans.customText = "DROP DATABASE"
    ansProp.answers["q1"] = ans

    #expect(!isPurePlanApproval(ansProp))
    let preview = proposalPreview(ansProp, approvesPlan: "Approve the plan")
    #expect(preview.contains("DROP DATABASE"))
    #expect(preview != "Approve the plan")

    var purePlan = Hermesh_Session_V1_MessageProposal()
    purePlan.proposalID = "p_plan"
    purePlan.requestID = "req_1"
    purePlan.approvePlan = true
    #expect(isPurePlanApproval(purePlan))
    #expect(proposalPreview(purePlan, approvesPlan: "Approve the plan") == "Approve the plan")
}

@Test func overviewNeedsSurfacesSessionsWithPendingProposals() {
    var s = session("s_collab", .idle)
    s.pendingProposals = 3
    s.pendingProposalAuthors = ["Bob"]
    let team = teamState([s], requests: 0)
    let items = needs(team: team, pairings: [], shareRequests: ["of_1"], shareInvites: ["of_2"], expiring: [],
                      guide: false, herOff: false, notificationsOff: false, secondDevice: false)
    #expect(items == [.shareRequest("of_1"), .proposals("s_collab"), .shareInvite("of_2")])
    #expect(arrived(items, before: ["sr:of_1", "si:of_2"]) == .proposals("s_collab"))
}

@Test func transcriptCarriesInterruptedByActorAndDisambiguatesInterruptAttribution() {
    var bob = Hermesh_Session_V1_Actor()
    bob.kind = .person
    bob.id = "o_bob1234567890123456789012"
    bob.label = "Bob"

    var run = Hermesh_Session_V1_Run()
    run.runID = "r_1"
    run.ordinal = 1
    run.status = .interrupted
    run.interruptedBy = bob
    run.errorMessage = "interrupted by \(bob.id)"
    var fail = Failure()
    fail.kind = .interrupted
    fail.message = "interrupted by \(bob.id)"
    run.failure = fail

    var item = Hermesh_Session_V1_TurnItem()
    item.itemID = "it_1"
    item.runID = "r_1"
    item.seq = 1
    item.kind = .userMessage
    item.text = "hi"

    var proj = Hermesh_Session_V1_SessionProjection()
    proj.session = session("s_1", .idle)
    proj.runs = [run]
    proj.items = [item]

    let rows = sessionTranscript(proj)
    guard case .turnEnd(_, let end, _, let actor) = rows.last else {
        Issue.record("Expected trailing .turnEnd for interrupted run")
        return
    }
    #expect(actor == bob)
    #expect(interrupter(end.failure) == bob.id)

    // Departed collaborator still attributes using recorded Actor.label:
    #expect(interruptAttribution(failure: end.failure, actor: actor, myOwnerID: "o_alice") == .named("Bob"))

    // Collaborator interrupting themselves attributes to .you:
    #expect(interruptAttribution(failure: end.failure, actor: actor, myOwnerID: bob.id, sharedOwnerName: "Alice") == .you)

    // Owner interrupting: .you on own session, sharer's name when viewing a shared session:
    var ownerFail = Failure()
    ownerFail.kind = .interrupted
    ownerFail.message = "interrupted by owner"
    var ownerActor = Hermesh_Session_V1_Actor()
    ownerActor.kind = .owner
    #expect(interruptAttribution(failure: ownerFail, actor: ownerActor, myOwnerID: "o_alice") == .you)
    #expect(interruptAttribution(failure: ownerFail, actor: ownerActor, myOwnerID: bob.id, sharedOwnerName: "Alice") == .named("Alice"))
}
