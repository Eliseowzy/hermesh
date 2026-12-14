import Foundation
import HermeshProto
import Testing
@testable import HermeshSessions

private func makeSession(
    _ id: String,
    _ status: SessionStatus,
    updated: Double = -60,
    turns: UInt32 = 0,
    agent: String = "claude",
    parent: String? = nil,
    failure: Hermesh_Session_V1_FailureKind? = nil
) -> Session {
    var s = session(id, status, updated: updated, agent: agent)
    s.progress.turnCount = turns
    if let parent {
        s.lineage.relationship = herAgent
        s.lineage.parentSessionID = parent
    }
    if let failure {
        var f = Hermesh_Session_V1_Failure()
        f.kind = failure
        s.progress.lastFailure = f
    }
    return s
}

@Test func unreadBootstrapSeedsExistingIdleAndLightsUpAfterRunFinishes() {
    let oldDone = makeSession("old", .idle, updated: -600, turns: 2)
    let skewedDone = makeSession("skew", .idle, updated: 30, turns: 1)
    let active = makeSession("run", .running, updated: -5, turns: 1)

    let boot = reconcileSessionReadState(nil, sessions: [oldDone, skewedDone, active], now: now, foreground: true)
    #expect(boot.changed)
    #expect(boot.state.baselineMs == now.addingTimeInterval(30).timeIntervalSince1970 * 1000)
    // turnCount counts a turn from its start: the running one has finished none yet.
    #expect(boot.state.seenTurns == ["old": 2, "skew": 1, "run": 0])
    #expect(unreadCompletedSessionIDs([oldDone, skewedDone, active], state: boot.state).isEmpty)

    // Once the running session finishes that turn while not viewed, it lights up unread.
    let finished = makeSession("run", .idle, updated: 10, turns: 1)
    let next = reconcileSessionReadState(
        boot.state,
        sessions: [oldDone, skewedDone, finished],
        now: now.addingTimeInterval(10),
        viewedSessionID: "old",
        foreground: true
    )
    #expect(unreadCompletedSessionIDs([oldDone, skewedDone, finished], state: next.state) == ["run"])
}

@Test func unreadRespectsForegroundViewingAndClearsOnReturn() {
    let base = SessionReadState(baselineMs: now.timeIntervalSince1970 * 1000, seenTurns: ["s1": 1])
    let done = makeSession("s1", .idle, updated: 5, turns: 2)

    let bg = reconcileSessionReadState(base, sessions: [done], now: now.addingTimeInterval(5), viewedSessionID: "s1", foreground: false)
    #expect(!bg.changed)
    #expect(unreadCompletedSessionIDs([done], state: bg.state) == ["s1"])

    let fg = reconcileSessionReadState(bg.state, sessions: [done], now: now.addingTimeInterval(6), viewedSessionID: "s1", foreground: true)
    #expect(fg.changed)
    #expect(fg.state.seenTurns["s1"] == 2)
    #expect(unreadCompletedSessionIDs([done], state: fg.state).isEmpty)
}

@Test func unreadHandlesOfflineCompletionOlderPagesAndNonCleanSettlement() {
    let base = SessionReadState(baselineMs: now.timeIntervalSince1970 * 1000, seenTurns: [:])
    let offlineDone = makeSession("new_done", .idle, updated: 15, turns: 1)
    let olderPage = makeSession("ancient", .idle, updated: -3600, turns: 4)
    let interrupted = makeSession("stop", .idle, updated: 10, turns: 1, failure: .interrupted)
    let failed = makeSession("fail", .idle, updated: 10, turns: 1, failure: .rateLimit)
    let archived = makeSession("arch", .archived, updated: 10, turns: 1)
    let zeroTurns = makeSession("zero", .idle, updated: 10, turns: 0)

    let list = [offlineDone, olderPage, interrupted, failed, archived, zeroTurns]
    let r = reconcileSessionReadState(base, sessions: list, now: now.addingTimeInterval(20), foreground: true)
    #expect(unreadCompletedSessionIDs(list, state: r.state) == ["new_done"])
    #expect(r.state.seenTurns["ancient"] == 4)
    #expect(r.state.seenTurns["stop"] == 1)
    #expect(r.state.seenTurns["fail"] == 1)
    #expect(r.state.seenTurns["arch"] == 1)

    // Renaming an already-seeded historical session without a new turn never lights up.
    let renamedOlder = makeSession("ancient", .idle, updated: 40, turns: 4)
    #expect(unreadCompletedSessionIDs([renamedOlder], state: r.state).isEmpty)
}

@Test func unreadBubblesUpCollapsedHerTreeWithStrictPriority() {
    let base = SessionReadState(baselineMs: now.timeIntervalSince1970 * 1000, seenTurns: ["h": 1])
    let parent = makeSession("h", .idle, updated: 5, turns: 1, agent: herAgent)
    let runningChild = makeSession("c1", .running, updated: 6, turns: 0, parent: "h")
    let doneChild = makeSession("c2", .idle, updated: 7, turns: 1, parent: "h")

    let unreadActive = unreadCompletedSessionIDs([parent, runningChild, doneChild], state: base)
    #expect(unreadActive == ["c2"])
    #expect(treeMark(parent, children: [runningChild, doneChild], unreadIDs: unreadActive) == nil)

    let c1Done = makeSession("c1", .idle, updated: 8, turns: 1, parent: "h")
    let unreadSettled = unreadCompletedSessionIDs([parent, c1Done, doneChild], state: base)
    #expect(treeMark(parent, children: [c1Done, doneChild], unreadIDs: unreadSettled) == .unread)

    let failedChild = makeSession("c3", .crashed, updated: 9, turns: 1, parent: "h")
    #expect(treeMark(parent, children: [doneChild, failedChild], unreadIDs: unreadSettled) == .failed)

    let waitingChild = makeSession("c4", .waitingInput, updated: 10, turns: 1, parent: "h")
    #expect(treeMark(parent, children: [doneChild, failedChild, waitingChild], unreadIDs: unreadSettled) == .waiting)
}

@Test func aChannelPlacesConversationIsNamedAfterThePlaceAndNeverUnread() {
    let boot = reconcileSessionReadState(nil, sessions: [], now: now, foreground: true).state
    var place = makeSession("place", .idle, updated: 10, turns: 1, agent: herAgent)
    place.title = "Telegram 群「前端组」"
    var src = Hermesh_Session_V1_HerSource()
    src.channel = "telegram"
    src.placeKind = "group"
    src.placeName = "前端组"
    place.herSource = src
    let done = makeSession("done", .idle, updated: 10, turns: 1)
    #expect(place.isChannelPlace && !done.isChannelPlace)
    #expect(place.displayTitle == "前端组")
    #expect(unreadCompletedSessionIDs([place, done], state: boot) == ["done"])
}
