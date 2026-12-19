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
    place.title = ""
    var src = Hermesh_Session_V1_HerSource()
    src.channel = "telegram"
    src.placeKind = "group"
    src.placeName = "前端组"
    place.herSource = src
    let done = makeSession("done", .idle, updated: 10, turns: 1)
    #expect(place.isChannelPlace && !done.isChannelPlace)
    #expect(place.displayTitle == "前端组")
    place.title = "排查昨日报错日志"
    #expect(place.displayTitle == "排查昨日报错日志")
    #expect(unreadCompletedSessionIDs([place, done], state: boot) == ["done"])
}

@Test func whatTheOwnerSawOnAnotherDeviceIsReadHere() {
    let base = SessionReadState(baselineMs: now.addingTimeInterval(-600).timeIntervalSince1970 * 1000, seenTurns: ["s1": 1])
    func unread(_ seen: UInt32) -> Set<String> {
        var s = makeSession("s1", .idle, updated: 5, turns: 3)
        s.seenTurns = seen
        let r = reconcileSessionReadState(base, sessions: [s], now: now)
        return unreadCompletedSessionIDs([s], state: r.state)
    }
    #expect(unread(0) == ["s1"] && unread(2) == ["s1"] && unread(3).isEmpty)
}

@Test func aTurnStoppedOnAQuestionItGoesOnFromIsNotFinished() {
    var s = makeSession("s1", .waitingInput, turns: 2)
    #expect(s.finishedTurns == 2)
    s.activeRunID = "r2"
    #expect(s.finishedTurns == 1)
}

@Test func aBackgroundPushTakesBackOnlyWhatItNames() {
    let push: [AnyHashable: Any] = ["aps": ["content-available": 1], "hermesh": ["r": ["aa": 1_765_000_000_000_001, "bb": 5]]]
    let threads = NoticeSettled.threads(push)
    func shown(_ t: String, _ s: UInt64) -> [AnyHashable: Any] { ["hermesh": ["n": "", "k": "turn_done", "t": t, "s": s] as [String: Any]] }
    #expect(NoticeSettled.covers(threads, shown("aa", 1_765_000_000_000_001)))
    #expect(!NoticeSettled.covers(threads, shown("aa", 1_765_000_000_000_002)), "a newer one stays")
    #expect(!NoticeSettled.covers(threads, shown("cc", 1)))
    #expect(!NoticeSettled.covers(threads, ["hermesh": ["t": "aa"]]), "one from an older relay stays")
    #expect(NoticeSettled.threads(shown("aa", 1)).isEmpty)
    #expect(NoticeSettled.badgeItem(["hermesh": ["k": "her"], "session": "", "her": "m1", "bot": "b"]) == "her:m1")
    #expect(NoticeSettled.badgeItem(["hermesh": ["k": "question"], "session": "s1"]) == "session:s1")
    #expect(NoticeSettled.badgeItem(["hermesh": ["k": "turn_done"], "session": "s1"]) == nil, "a finished turn adds none")
}

@Test func theAppTakesBackWhatIsDealtWith() {
    func done(_ kind: String, _ info: [String: Any], _ s: Session? = nil, machines: [Hermesh_Local_V1_Machine] = [], seen: [String: UInt32] = [:]) -> Bool {
        var all: [AnyHashable: Any] = ["hermesh": ["k": kind]]
        for (k, v) in info { all[k] = v }
        return NoticeSettled.settled(all, sessions: s.map { [$0.sessionID: $0] } ?? [:], pairingCodes: ["P1"], machines: machines, seen: seen)
    }
    var asks = makeSession("s1", .waitingInput, turns: 1)
    asks.pendingRequestID = "q1"
    #expect(!done("question", ["session": "s1"], asks))
    asks.pendingRequestID = ""
    #expect(done("question", ["session": "s1"], asks))
    asks.pendingProposals = 1
    #expect(!done("session_request", ["session": "s1"], asks))
    #expect(!done("question", ["session": "s1"]), "a session not known here")

    var ended = makeSession("s1", .idle, turns: 2)
    #expect(!done("turn_done", ["session": "s1"], ended))
    #expect(done("turn_done", ["session": "s1"], ended, seen: ["s1": 2]))
    ended.seenTurns = 2
    #expect(done("failure", ["session": "s1"], ended))
    #expect(done("turn_done", ["session": "s1"], makeSession("s1", .archived, turns: 2)))

    var m = Hermesh_Local_V1_Machine()
    m.machineID = "m1"
    m.online = true
    m.her.enabled = true
    #expect(done("her", ["her": "m1"], machines: [m]))
    m.her.unread = 1
    #expect(!done("her", ["her": "m1"], machines: [m]))
    #expect(!done("pairing", ["pairing": "P1"]) && done("pairing", ["pairing": "P2"]))
    #expect(!done("session_started", ["session": "s1"], ended))
}
