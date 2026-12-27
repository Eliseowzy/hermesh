import HermeshProto
import Testing
@testable import HermeshSessions

@Test func aSideQuestionIsBtwOrSideAtTheStart() {
    #expect(sideCommand("/btw why three times?") == "why three times?")
    #expect(sideCommand("  /side\n  two\nlines ") == "two\nlines")
    #expect(sideCommand("/btw") == "")
    #expect(sideCommand("/btw ") == "")
    #expect(sideCommand("/btwx no") == nil)
    #expect(sideCommand("say /btw no") == nil)
}

@Test func aSideChatIsUnreadOnceAnAnswerEnded() {
    func side(_ turns: UInt32, _ seen: UInt32, _ status: Hermesh_Session_V1_SessionStatus) -> Hermesh_Session_V1_SideChatSummary {
        .with { $0.turnCount = turns; $0.seenTurns = seen; $0.status = status }
    }
    #expect(!sideChatUnread(.init()))
    #expect(!sideChatUnread(side(1, 0, .running)))
    #expect(sideChatUnread(side(1, 0, .idle)))
    #expect(!sideChatUnread(side(1, 1, .idle)))
    #expect(!sideChatUnread(side(0, 0, .running)))
    #expect(sideChatUnread(side(3, 1, .running)))
}
