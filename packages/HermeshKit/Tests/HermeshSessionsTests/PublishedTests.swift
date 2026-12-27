import Foundation
import HermeshProto
import SwiftProtobuf
import Testing
@testable import HermeshSessions

private func page(turns: UInt32, mode: Hermesh_Publish_V1_PublishMode = .people, captured: TimeInterval = 0) -> PublishedSession {
    .with {
        $0.publishID = "p1"; $0.sessionID = "s1"; $0.mode = mode; $0.turnCount = turns
        $0.capturedAt = .init(date: Date(timeIntervalSince1970: 1000 + captured))
        $0.viewers = [.with { $0.viewerID = "a"; $0.state = .asked }, .with { $0.viewerID = "b"; $0.state = .added },
                      .with { $0.viewerID = "c"; $0.state = .declined }]
    }
}

private func at(_ turns: UInt32, _ status: Hermesh_Session_V1_SessionStatus = .idle, started: TimeInterval = -60) -> Session {
    var s = session("s1", status)
    s.progress.turnCount = turns
    s.progress.turnStartedAt = .init(date: Date(timeIntervalSince1970: 1000 + started))
    if status == .waitingInput { s.activeRunID = "r" }
    return s
}

@Test func aPageKnowsWhatTheSessionHasSince() {
    #expect(page(turns: 2).newerTurns(at(2)) == nil)
    #expect(page(turns: 2).newerTurns(at(5)) == 3)
    #expect(page(turns: 2).newerTurns(at(3, .running, started: 5)) == nil, "one still running is not there to share yet")
    #expect(page(turns: 2).newerTurns(at(3, .waitingInput, started: 5)) == nil)
    #expect(page(turns: 2).newerTurns(at(1)) == 0, "rewound")
    #expect(page(turns: 2).newerTurns(at(2, started: 5)) == 0, "rewound, and went on to as many")
}

@Test func whoAsksAndWhoMayShare() {
    #expect(page(turns: 1).asks.map(\.viewerID) == ["a"] && page(turns: 1).added.map(\.viewerID) == ["b"])
    #expect(page(turns: 1, mode: .public).asks.isEmpty, "with everyone let in, nobody has to ask")

    var list = Hermesh_Local_V1_PublishedSessions()
    #expect(!list.canPublish(at(1)), "the center serves no pages")
    #expect(list.canPublish(at(1), selfHosted: true) && !list.canPublish(at(0), selfHosted: true), "an own server's entry says what sharing needs")
    list.available = true
    #expect(list.canPublish(at(1)) && !list.canPublish(at(0)) && !list.canPublish(at(1, .running)))
    list.sessions = [page(turns: 1)]
    #expect(list.canPublish(at(1, .running)) && list.page(of: "s1")?.publishID == "p1" && list.page(of: "s2") == nil)
}
