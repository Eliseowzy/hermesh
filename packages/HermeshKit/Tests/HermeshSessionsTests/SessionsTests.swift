import Foundation
import HermeshProto
import SwiftProtobuf
import Testing
@testable import HermeshSessions

let now = Date(timeIntervalSince1970: 1_792_652_400) // Thursday 2026-10-22, 18:20 in Shanghai
var utc: Calendar {
    var c = Calendar(identifier: .gregorian)
    c.timeZone = TimeZone(identifier: "Asia/Shanghai")!
    return c
}

func ts(_ offset: Double) -> Google_Protobuf_Timestamp { Google_Protobuf_Timestamp(date: now.addingTimeInterval(offset)) }

func session(_ id: String, _ status: SessionStatus, updated: Double = -60, created: Double? = nil, by: String = "c1", project: String = "app",
             agent: String = "claude", machine: String = "m1") -> Session {
    var s = Session()
    s.sessionID = id
    s.status = status
    s.updatedAt = ts(updated)
    s.createdAt = ts(created ?? updated)
    s.createdBy = by
    s.projectID = project
    s.agent = agent
    s.machineID = machine
    return s
}

func ask(_ s: inout Session) {
    var q = Question()
    q.questionID = "q1"
    s.progress.pendingQuestion = q
}

@Test func byStatusByDefault() {
    var waiting = session("w", .waitingInput, updated: -600)
    ask(&waiting)
    let all = [session("today", .idle, updated: -3600), session("old", .idle, updated: -30 * 86400), session("run", .running),
               session("crash", .crashed, updated: -120), waiting, session("arch", .archived, updated: -100)]
    let secs = sessionSections(all, view: SessionListLayout(), archived: false, now: now, calendar: utc)
    #expect(secs.map(\.key) == ["attention", "active", "done"])
    #expect(secs[0].sessions.map(\.sessionID) == ["crash", "w"]) // by last activity
    #expect(!SessionListLayout().metadata, "titles alone until the owner shows the metadata")
    let shown = sessionSections(all, view: SessionListLayout(), archived: true, now: now, calendar: utc)
    #expect(shown.last?.grouping == nil && shown.last?.sessions.map(\.sessionID) == ["arch"])
    let oldest = sessionSections(all, view: SessionListLayout(newestFirst: false), archived: false, now: now, calendar: utc)
    #expect(oldest.map(\.key) == ["attention", "active", "done"] && oldest[0].sessions.map(\.sessionID) == ["w", "crash"])
}

@Test func runningSessionsStayOrderedByCreationAndRespectManualAndPinnedOrder() throws {
    let rOld = session("rOld", .running, updated: -1, created: -600)
    var rMid = session("rMid", .running, updated: -50, created: -300)
    let rNew = session("rNew", .running, updated: -55, created: -60)
    let dOld = session("dOld", .idle, updated: -10, created: -5000)
    var dEarly = session("dEarly", .idle, updated: -400, created: -200)

    let secs = sessionSections([rOld, rMid, rNew, dOld, dEarly], view: SessionListLayout(), archived: false, now: now, calendar: utc)
    #expect(secs.map { "\($0.key):\($0.sessions.map(\.sessionID).joined(separator: ","))" } == ["active:rNew,rMid,rOld", "done:dOld,dEarly"])

    let dragged = reorderIDs(["rNew", "rMid", "rOld"], movedID: "rOld", slot: 0)
    #expect(dragged == ["rOld", "rNew", "rMid"])
    let brandNew = session("rBrandNew", .running, updated: -5, created: -5)
    let ancient = session("rAncient", .running, updated: -2, created: -86400)
    let withDrag = sessionSections([rOld, rMid, rNew, brandNew, ancient], view: SessionListLayout(), archived: false, now: now, activeOrder: dragged, calendar: utc)
    #expect(withDrag[0].sessions.map(\.sessionID) == ["rBrandNew", "rOld", "rNew", "rMid", "rAncient"])

    dEarly.pinned = true
    rMid.pinned = true
    let withPin = sessionSections([rOld, rMid, rNew, dOld, dEarly], view: SessionListLayout(), archived: false, now: now, pinnedOrder: ["dEarly", "rMid"], calendar: utc)
    #expect(withPin.map { "\($0.key):\($0.sessions.map(\.sessionID).joined(separator: ","))" } == ["pinned:dEarly,rMid", "active:rNew,rOld", "done:dOld"])
    #expect(withPin[0].id == "pinned:pinned")
    #expect(sessionSections([dEarly], view: SessionListLayout(), archived: false, now: now, alwaysActive: true, calendar: utc).map(\.key) == ["pinned", "active"])

    // Legacy saved JSON without `sort` decodes cleanly to `.default`.
    let legacy = try JSONDecoder().decode(SessionListLayout.self, from: Data(#"{"group":"project","newestFirst":false,"metadata":true}"#.utf8))
    #expect(legacy == SessionListLayout(group: .project, sort: .default, newestFirst: false, metadata: true))
}

@Test func theMenuKeepsTheRunningSectionWhileNothingRuns() {
    var waiting = session("w", .waitingInput)
    ask(&waiting)
    let done = session("d", .idle)
    func keep(_ list: [Session], _ view: SessionListLayout = SessionListLayout()) -> [String] {
        sessionSections(list, view: view, archived: true, now: now, alwaysActive: true, calendar: utc).map { "\($0.key):\($0.sessions.map(\.sessionID).joined(separator: ","))" }
    }
    #expect(keep([done]) == ["active:", "done:d"])
    #expect(keep([waiting, done]) == ["attention:w", "active:", "done:d"])
    #expect(keep([]).isEmpty, "no session at all: no section")
    #expect(keep([session("a", .archived)]) == ["archived:a"])
    #expect(keep([done], SessionListLayout(group: .agent)) == ["claude:d"])
    #expect(sessionSections([done], view: SessionListLayout(), archived: false, now: now, calendar: utc).map(\.key) == ["done"])
}

@Test func theRailListsTheAgentsAtWork() {
    var w = session("w", .waitingInput, agent: "codex")
    ask(&w)
    let team = teamState([session("r1", .running, agent: "claude"), w, session("r2", .running, agent: "codex"), session("d", .idle, agent: "gemini")], requests: 0)
    #expect(liveByAgent(team).map { "\($0.agent):\($0.sessions.map(\.sessionID).joined(separator: ","))" } == ["codex:w,r2", "claude:r1"])
}

@Test func byDateTheDaysFollowTheSort() {
    let all = [session("today", .idle, updated: -3600), session("yday", .idle, updated: -86400), session("week", .idle, updated: -4 * 86400),
               session("old", .idle, updated: -30 * 86400)]
    #expect(sessionSections(all, view: SessionListLayout(group: .date), archived: false, now: now, calendar: utc).map(\.key) == ["today", "yesterday", "week", "earlier"])
    #expect(sessionSections(all, view: SessionListLayout(group: .date, newestFirst: false), archived: false, now: now, calendar: utc).map(\.key)
        == ["earlier", "week", "yesterday", "today"])
}

@Test func byProjectByAgentAndByMachine() {
    let all = [session("a", .idle, updated: -10, project: "web", agent: "gemini", machine: "m2"), session("b", .idle, updated: -20, project: "api", agent: "claude", machine: "m1"),
               session("c", .idle, updated: -30, project: "web", agent: "codex", machine: "m3")]
    let projects = sessionSections(all, view: SessionListLayout(group: .project), archived: false, now: now)
    #expect(projects.map(\.key) == ["api", "web"] && projects[1].sessions.map(\.sessionID) == ["a", "c"])
    #expect(sessionSections(all, view: SessionListLayout(group: .agent), archived: false, now: now).map(\.key) == ["claude", "codex", "gemini"])
    #expect(sessionSections(all, view: SessionListLayout(group: .machine), archived: false, now: now, machines: ["m2", "m1"]).map(\.key) == ["m2", "m1", "m3"])
}

@Test func byProjectASessionAtWorkMovesUpAndByLastActivitySoDoesItsProject() {
    let day = 86400.0
    var going = session("going", .running, updated: -1, created: -3 * day, project: "web")
    going.progress.turnStartedAt = ts(-300)
    let all = [session("api1", .idle, updated: -5 * day, project: "api"), session("web1", .idle, updated: -day, project: "web"),
               session("web2", .idle, updated: -10, project: "web"), going] // web2 was done after that turn started
    func shown(_ view: SessionListLayout) -> [[String]] {
        sessionSections(all, view: view, archived: false, now: now).map { [$0.key] + $0.sessions.map(\.sessionID) }
    }
    #expect(shown(SessionListLayout(group: .project)) == [["api", "api1"], ["web", "web2", "going", "web1"]])
    #expect(shown(SessionListLayout(group: .project, sort: .updated)) == [["web", "web2", "going", "web1"], ["api", "api1"]])
    #expect(shown(SessionListLayout(group: .project, sort: .updated, newestFirst: false)) == [["api", "api1"], ["web", "web1", "going", "web2"]])
    #expect(shown(SessionListLayout(group: .project, sort: .created)) == [["api", "api1"], ["web", "web2", "web1", "going"]])
    // By status, those at work stay by creation.
    var later = session("later", .running, created: -2 * day)
    later.progress.turnStartedAt = ts(-600)
    #expect(sessionSections([going, later], view: SessionListLayout(), archived: false, now: now)[0].sessions.map(\.sessionID) == ["later", "going"])
}

@Test func sectionPlusTargetResolvesProjectMachineAgentAndHerRegardlessOfSort() {
    let herConv = session("h1", .idle, updated: -5, project: scratchProject, agent: herAgent, machine: "m1")
    let newerWeb = session("a", .idle, updated: -10, project: "web", agent: "codex", machine: "m2")
    let olderWeb = session("c", .idle, updated: -300, project: "web", agent: "codex", machine: "m3")
    var pinned = session("p1", .idle, updated: -2, project: "api", agent: "claude", machine: "m1")
    pinned.pinned = true
    let archived = session("ar", .archived, updated: -1, project: "api", agent: "claude", machine: "m1")
    let all = [herConv, newerWeb, olderWeb, pinned, archived]

    let byProjectOldest = sessionSections(all, view: SessionListLayout(group: .project, newestFirst: false), archived: true, now: now)
    #expect(sectionNewTarget(byProjectOldest.first { $0.key == "pinned" }!) == nil)
    #expect(sectionNewTarget(byProjectOldest.first { $0.key == "archived" }!) == nil)
    #expect(sectionNewTarget(byProjectOldest.first { $0.key == herSection }!) == SectionNewTarget(agentID: herAgent))
    #expect(sectionNewTarget(byProjectOldest.first { $0.key == "web" }!) == SectionNewTarget(machineID: "m2", projectID: "web"))
    #expect(sectionNewTarget(byProjectOldest.first { $0.key == "web" }!, machineFilter: "m3") == SectionNewTarget(machineID: "m3", projectID: "web"))
    #expect(
        sectionNewTarget(
            byProjectOldest.first { $0.key == "web" }!,
            projectMachines: ["web": "m3"],
            projects: [
                .with { $0.machineID = "m2"; $0.projectID = "web" },
                .with { $0.machineID = "m3"; $0.projectID = "web" },
            ],
            machines: [
                .with { $0.machineID = "m2" },
                .with { $0.machineID = "m3" },
            ]
        ) == SectionNewTarget(machineID: "m3", projectID: "web")
    )
    #expect(
        sectionNewTarget(
            byProjectOldest.first { $0.key == "web" }!,
            projectMachines: ["web": "m3"],
            projects: [.with { $0.machineID = "m2"; $0.projectID = "web" }],
            machines: [.with { $0.machineID = "m2" }, .with { $0.machineID = "m3" }]
        ) == SectionNewTarget(machineID: "m2", projectID: "web")
    )

    let m1WithCoding = all + [session("m1c", .idle, updated: -60, project: "hermesh", agent: "claude", machine: "m1")]
    let byMachine = sessionSections(m1WithCoding, view: SessionListLayout(group: .machine), archived: false, now: now)
    #expect(sectionNewTarget(byMachine.first { $0.key == "m1" }!) == SectionNewTarget(machineID: "m1", fallbackProjectID: "hermesh"))

    let byAgent = sessionSections(all, view: SessionListLayout(group: .agent, newestFirst: false), archived: false, now: now)
    #expect(sectionNewTarget(byAgent.first { $0.key == herAgent }!) == SectionNewTarget(agentID: herAgent))
    #expect(sectionNewTarget(byAgent.first { $0.key == "codex" }!) == SectionNewTarget(preferredMachineID: "m2", fallbackProjectID: "web", agentID: "codex"))
    #expect(sectionNewTarget(byAgent.first { $0.key == "codex" }!, machineFilter: "m3") == SectionNewTarget(machineID: "m3", fallbackProjectID: "web", agentID: "codex"))

    for g: SessionGrouping in [.status, .date] {
        for sec in sessionSections(all, view: SessionListLayout(group: g), archived: false, now: now, calendar: utc) {
            #expect(sectionNewTarget(sec) == nil)
        }
    }
}

@Test func entitySectionsFoldPastFiveWhileStatusDateAndPinnedStayVisible() {
    let ten = (1 ... 10).map { i in session("s\(i)", .idle, updated: Double(-i * 10)) }
    // Status, date and archived never fold.
    for g: SessionGrouping? in [.status, .date, nil] {
        let s = sliceSectionSessions(ten, grouping: g)
        #expect(s.visible.count == 10 && s.hiddenCount == 0)
    }
    // Six rows do not fold for a single orphan row; seven fold to five + two.
    let six = Array(ten.prefix(6))
    #expect(sliceSectionSessions(six, grouping: .project).visible.count == 6)
    #expect(sliceSectionSessions(six, grouping: .project).hiddenCount == 0)
    let seven = Array(ten.prefix(7))
    let folded7 = sliceSectionSessions(seven, grouping: .project)
    #expect(folded7.visible.map(\.sessionID) == ["s1", "s2", "s3", "s4", "s5"] && folded7.hiddenCount == 2)

    // Entity groupings (project, agent, machine) all fold to 5, and +10 reveals all 10.
    for g: SessionGrouping in [.project, .agent, .machine] {
        let f = sliceSectionSessions(ten, grouping: g)
        #expect(f.visible.count == sectionInitialLimit && f.hiddenCount == 5)
        let expanded = sliceSectionSessions(ten, grouping: g, limit: sectionInitialLimit + sectionExpandStep)
        #expect(expanded.visible.count == 10 && expanded.hiddenCount == 0)
    }

    // Selected, running, waiting and failed sessions in the tail stay visible in place.
    var mixed = ten
    mixed[6].status = .running
    ask(&mixed[8])
    mixed[8].status = .waitingInput
    let pinned = sliceSectionSessions(mixed, grouping: .project, selectedID: "s10")
    #expect(pinned.visible.map(\.sessionID) == ["s1", "s2", "s3", "s4", "s5", "s7", "s9", "s10"])
    #expect(pinned.hiddenCount == 2)

    // If pinning leaves only 1 hidden idle row, the orphan guard reveals all rows.
    let sevenWithRunningTail = Array(mixed.prefix(7))
    let noOrphan = sliceSectionSessions(sevenWithRunningTail, grouping: .project)
    #expect(noOrphan.visible.count == 7 && noOrphan.hiddenCount == 0)
}

@Test func aFailedTurnNeedsTheOwnerAnInterruptedOneDoesNot() {
    var f = session("f", .idle)
    f.progress.lastFailure.kind = .contextOverflow
    #expect(f.isFailed && f.needsAttention && statusOf(f) == .attention)
    for active: SessionStatus in [.queued, .preparing, .running] {
        f.status = active
        #expect(!f.isFailed && !f.needsAttention && statusOf(f) == .active)
    }
    let resumedTeam = teamState([f], requests: 0)
    #expect(resumedTeam.failed.isEmpty && resumedTeam.running.map(\.sessionID) == ["f"] && resumedTeam.tag == .working(1))
    #expect(liveByAgent(resumedTeam).map { "\($0.agent):\($0.sessions.map(\.sessionID).joined(separator: ","))" } == ["claude:f"])
    var i = session("i", .idle)
    i.progress.lastFailure.kind = .interrupted
    #expect(!i.isFailed && !i.needsAttention && statusOf(i) == .done && dayOf(i, now: now, calendar: utc) == .today)
}

@Test func theFilterNarrows() {
    let all = [session("a", .idle, by: "c1", project: "app", agent: "claude", machine: "m1"), session("b", .idle, by: "c2", project: "api", agent: "codex", machine: "m2")]
    for f in [SessionFilter(grant: "c2"), SessionFilter(project: "api"), SessionFilter(agent: "codex"), SessionFilter(machine: "m2")] {
        #expect(all.filter(f.matches).map(\.sessionID) == ["b"])
        #expect(f.narrowed && f.any)
    }
    #expect(!SessionFilter().any && SessionFilter(archived: true).any && !SessionFilter(archived: true).narrowed)
}

@Test func mergeKeepsTheLaterState() {
    var old = session("a", .running)
    old.progress.lastEventSeq = 5
    var newer = old
    newer.progress.lastEventSeq = 7
    newer.status = .idle
    #expect(mergeSessions([old], [newer]).map(\.status) == [.idle])
    #expect(mergeSessions([newer], [old]).map(\.status) == [.idle])
    #expect(mergeSessions([old], [session("b", .idle)]).map(\.sessionID) == ["a", "b"])
    #expect(mergeSessions([old, session("b", .idle)], [], deleted: ["a"]).map(\.sessionID) == ["b"])
}

@Test func searchRanksWhatNeedsTheOwnerFirst() {
    var w = session("w", .waitingInput, updated: -900)
    ask(&w)
    let all = [session("i", .idle, updated: -10), session("r", .running, updated: -500), w, session("x", .archived)]
    #expect(searchSessions(all, query: "", filter: SessionFilter(), text: { $0.projectID }).map(\.sessionID) == ["w", "r", "i"])
    #expect(searchSessions(all, query: "", filter: SessionFilter(archived: true), text: { $0.projectID }).map(\.sessionID).contains("x"))
    #expect(searchSessions(all, query: " APP ", filter: SessionFilter(), text: { $0.projectID }).count == 3)
    #expect(searchSessions(all, query: "nothing", filter: SessionFilter(), text: { $0.projectID }).isEmpty)
}

@Test func searchHelpersExtractBranchExcerptAndHighlights() {
    var s = session("s", .idle)
    s.branch = "feat/legacy"
    #expect(s.effectiveBranch == "feat/legacy")
    s.workspaceStrategy.branch = "feat/strategy"
    #expect(s.effectiveBranch == "feat/strategy")
    s.gitStatus.branch = " feat/live-git "
    #expect(s.effectiveBranch == "feat/live-git")

    s.result = "All\n  done   cleanly"
    #expect(s.searchExcerpt == SessionExcerpt(kind: .latest, text: "All done cleanly"))

    s.progress.lastMessageExcerpt = "Updated   search\nsheet"
    #expect(s.searchExcerpt == SessionExcerpt(kind: .latest, text: "Updated search sheet"))

    s.status = .running
    s.progress.lastMessageExcerpt = ""
    s.progress.currentTool = "swift test"
    #expect(s.searchExcerpt == SessionExcerpt(kind: .running, text: "swift test"))

    s.status = .idle
    s.progress.lastFailure.kind = .providerError
    s.progress.lastFailure.message = "Rate limit\nexceeded"
    #expect(s.searchExcerpt == SessionExcerpt(kind: .failed, text: "Rate limit exceeded"))

    s.status = .waitingInput
    s.progress.pendingQuestion.items = [.with { $0.text = "Which   theme\nshould we ship?" }]
    #expect(s.searchExcerpt == SessionExcerpt(kind: .waiting, text: "Which theme should we ship?"))

    #expect(highlightSegments("扩展主题配色与主题切换", query: "主题") == [
        HighlightSegment("扩展", highlighted: false),
        HighlightSegment("主题", highlighted: true),
        HighlightSegment("配色与", highlighted: false),
        HighlightSegment("主题", highlighted: true),
        HighlightSegment("切换", highlighted: false),
    ])
    #expect(highlightSegments("Choose a Greeting", query: "greeting") == [
        HighlightSegment("Choose a ", highlighted: false),
        HighlightSegment("Greeting", highlighted: true),
    ])
    #expect(highlightSegments("Plain text", query: "   ") == [
        HighlightSegment("Plain text", highlighted: false),
    ])
}

@Test func rangeWorkAddsUpBucketsAgentsAndPairs() {
    func group(_ client: String, _ agent: String) -> Hermesh_Local_V1_WorkGroup {
        var g = Hermesh_Local_V1_WorkGroup()
        g.client = client
        g.agent = agent
        return g
    }
    func sessions(_ b: UInt32, _ by: String, _ agent: String, _ n: UInt32, done: UInt32 = 0) -> Hermesh_Local_V1_SessionCount {
        var x = Hermesh_Local_V1_SessionCount()
        x.bucket = b
        x.group = group(by, agent)
        x.sessions = n
        x.done = done
        return x
    }
    func turns(_ by: String, _ agent: String, _ n: UInt32, tokens: UInt64) -> Hermesh_Local_V1_TurnCount {
        var x = Hermesh_Local_V1_TurnCount()
        x.group = group(by, agent)
        x.turns = n
        x.inputTokens = tokens
        return x
    }
    var r = Hermesh_Local_V1_QueryWorkResponse()
    r.sessions = [sessions(9, "c_bot", "claude", 2), sessions(9, "c_cursor", "claude", 1), sessions(9, "c_bot", "codex", 1), sessions(14, "c_bot", "codex", 1)]
    r.rangeSessions = [sessions(0, "c_bot", "claude", 2, done: 1), sessions(0, "c_bot", "codex", 1, done: 1), sessions(0, "c_cursor", "claude", 1)]
    // Grok asked for a turn in a session bot started: its own pair, turns and no sessions.
    r.rangeTurns = [turns("c_bot", "claude", 5, tokens: 1000), turns("c_bot", "codex", 2, tokens: 300), turns("c_cursor", "claude", 1, tokens: 50), turns("c_grok", "claude", 1, tokens: 7)]
    let a = RangeWork(period: .today, firstDay: "2026-03-04", r)
    #expect(a.buckets.count == 24 && a.buckets[9] == 4 && a.buckets[14] == 1 && a.buckets.reduce(0, +) == 5)
    #expect(a.byAgent["claude"]?[9] == 3 && a.byAgent["codex"]?[9] == 1 && a.byAgent["codex"]?[14] == 1 && a.byAgent["claude"]?[14] == 0)
    #expect(a.sessions == 4 && a.done == 2 && a.turns == 9 && a.tokens == 1357)
    #expect(a.pairs.count == 4 && a.pairs[0] == .init(client: "c_bot", agent: "claude", sessions: 2, turns: 5, tokens: 1000))
    #expect(a.pairs[3] == .init(client: "c_grok", agent: "claude", sessions: 0, turns: 1, tokens: 7))
    #expect(a.turns(agent: "claude") == 7 && a.sessions(agent: "claude") == 3 && a.turns(agent: "codex") == 2)
    // Seven days: a bucket a day.
    #expect(RangeWork(period: .week, firstDay: "2026-03-04", Hermesh_Local_V1_QueryWorkResponse()).buckets.count == 7)
}

@Test func workPeriodsAsk() {
    let now = utc.date(from: DateComponents(year: 2026, month: 3, day: 10, hour: 15))!
    let today = WorkPeriod.today.request(now, calendar: utc), week = WorkPeriod.week.request(now, calendar: utc)
    #expect(today.firstDay == "2026-03-10" && today.days == 1 && today.bucket == .hour && today.timeZone == utc.timeZone.identifier)
    #expect(week.firstDay == "2026-03-04" && week.days == 7 && week.bucket == .day && week.groupBy == [.client, .agent])
    #expect(WorkPeriod.month.request(now, calendar: utc).firstDay == "2026-02-09")
}

@Test func workFlowKeepsTheBusiestAndJoinsTheRest() {
    func pair(_ by: String, _ agent: String, _ turns: Int, sessions: Int = 1) -> RangeWork.Pair {
        .init(client: by, agent: agent, sessions: sessions, turns: turns, tokens: 0)
    }
    let f = WorkFlow([pair("claude", "cc", 30), pair("claude", "cx", 6), pair("grok", "cc", 16), pair("grok", "cx", 12), pair("old", "", 9)])
    #expect(f.clients.map(\.id) == ["claude", "grok"] && f.clients.map(\.turns) == [36, 28])
    #expect(f.agents.map(\.id) == ["cc", "cx"] && f.agents.map(\.turns) == [46, 18])
    #expect(f.bands.count == 4 && f.bands.reduce(0) { $0 + $1.turns } == 64, "a machine that doesn't say the agent is left out")

    // Four clients: the busiest two, then the other two together; a client
    // whose session hasn't ended a turn yet still counts, after those that did.
    let g = WorkFlow([pair("a", "cc", 9), pair("b", "cc", 5), pair("c", "cc", 1), pair("d", "cx", 0, sessions: 2), pair("a", "cx", 1)])
    #expect(g.clients.map(\.id) == ["a", "b", ""] && g.clients.map(\.turns) == [10, 5, 1] && g.clients.last?.count == 2)
    #expect(g.bands.contains(.init(client: "", agent: "cc", turns: 1)) && g.bands.contains(.init(client: "", agent: "cx", turns: 0)))
    #expect(WorkFlow([]).clients.isEmpty && WorkFlow([]).bands.isEmpty)

    // A band joined from several pairs adds up their tokens too (what tapping it says).
    let h = WorkFlow([.init(client: "a", agent: "cc", sessions: 1, turns: 2, tokens: 300), .init(client: "b", agent: "cc", sessions: 1, turns: 1, tokens: 200),
                      .init(client: "c", agent: "cc", sessions: 1, turns: 1, tokens: 50), .init(client: "d", agent: "cc", sessions: 1, turns: 1, tokens: 25)])
    #expect(h.bands.first { $0.client == "" }.map { ($0.turns, $0.tokens) } ?? (0, 0) == (2, 75))
}

@Test func turnsAndQuestions() {
    var s = session("s", .waitingInput)
    s.progress.turnCount = 2
    ask(&s)
    #expect(s.currentTurn == 3 && s.pendingQuestion?.questionID == "q1")
    s.status = .idle
    #expect(s.currentTurn == 2 && s.pendingQuestion == nil)
}

@Test func stateUnknownOnAnUnreachableMachine() {
    var asking = session("q", .waitingInput, machine: "m2")
    ask(&asking)
    let all = [session("r", .running, machine: "m2"), asking, session("a", .archived, machine: "m2"), session("here", .running, machine: "m1")]
    #expect(withKnownState(all, unreachable: []).map(\.status) == all.map(\.status))
    let shown = withKnownState(all, unreachable: ["m2"])
    #expect(shown.map(\.status) == [.unspecified, .unspecified, .archived, .running])
    #expect(!shown[0].isActive && !shown[1].needsAttention && !shown[1].isInterruptible && !shown[0].isArchivable)
    #expect(statusTitle(shown[0].status) == "State unknown")
}

@Test func aResetForgetsWhatWasDeletedMeanwhile() {
    // Held: what the app showed before it left (or was closed); an older
    // page of m1's; m2's, a machine being read again; m3's, offline.
    let held = [session("kept", .idle, updated: -60), session("gone", .idle, updated: -120), session("older", .idle, updated: -9000),
                session("m2s", .idle, updated: -90, machine: "m2"), session("m3s", .idle, updated: -30, machine: "m3")]
    var later = session("kept", .running, updated: -5)
    later.progress.lastEventSeq = 9
    var cursor = SessionCursor()
    cursor.updatedAt = ts(-3600)
    cursor.sessionID = "x"
    let out = resetSessions(held, [later, session("new", .idle, updated: -10)], next: cursor, readNow: ["m1"])
    #expect(Set(out.map(\.sessionID)) == ["kept", "new", "older", "m2s", "m3s"]) // m1 is read now, and "gone" is within its first page
    #expect(out.first { $0.sessionID == "kept" }?.status == .running)
    // Without a cursor the first page is all m1 has.
    #expect(!resetSessions(held, [], next: nil, readNow: ["m1"]).contains { $0.sessionID == "older" })
    // A machine not read now keeps all it had.
    #expect(resetSessions(held, [], next: nil, readNow: []).count == held.count)
}

@Test func aMachineBeingReadAgainKeepsTheStateItWasShownWith() {
    func machine(_ id: String, agents: [String]? = nil, syncing: Bool = false, online: Bool = true) -> Hermesh_Local_V1_Machine {
        var m = Hermesh_Local_V1_Machine()
        m.machineID = id
        m.online = online
        m.syncing = syncing
        if let agents {
            m.status.agents = agents.map { var a = Hermesh_Machine_V1_AgentStatus(); a.name = $0; a.available = true; return a }
        }
        return m
    }
    // Shown before the app left the front (or kept on the phone): m1 with Claude
    // Code, m2 with Codex, m3 with Gemini CLI.
    let known = [machine("m1", agents: ["claude"]), machine("m2", agents: ["codex"]), machine("m3", agents: ["gemini"])]
    // The watch's first message: m1 being read again, m2 read and now with
    // Claude Code too, m3 offline; m4 new, being read.
    let out = holdingState([machine("m1", syncing: true), machine("m2", agents: ["codex", "claude"]), machine("m3", online: false),
                            machine("m4", syncing: true)], known: known)
    #expect(out.map { $0.status.agents.map(\.name) } == [["claude"], ["codex", "claude"], [], []])
    #expect(out[0].syncing && !out[3].hasStatus)
    // Without the relay, whether m3 is online is not known: keep what was last shown.
    let offlineOut = holdingState([machine("m3", online: false)], known: known, relayConnected: false)
    #expect(offlineOut.map { $0.status.agents.map(\.name) } == [["gemini"]])
}

@Test func aFailureIsToldOfTheCodingAgentEveryKindInItsOwnWords() {
    #expect(failureHeadline(.startFailed, agent: "Codex") == "Codex couldn’t start")
    let generic = failureHeadline(.unspecified, agent: "Codex")
    let kinds = FailureKind.allCases.filter { ![.unspecified, .unknown, .interrupted].contains($0) }
    #expect(kinds.filter { failureHeadline($0, agent: "Codex") == generic }.isEmpty)
    // Every one has its Chinese, Japanese, Korean, and German.
    for locale in ["zh-Hans", "ja", "ko", "de"] {
        let lang = Bundle.module.localizations.first { $0.lowercased() == locale.lowercased() }
        let b = lang.flatMap { Bundle.module.path(forResource: $0, ofType: "lproj") }.flatMap(Bundle.init(path:))
        #expect(b != nil, "missing bundle for \(locale)")
        for k in kinds + [.unspecified] {
            let en = failureHeadline(k, agent: "%@")
            #expect(b?.localizedString(forKey: en, value: nil, table: nil) != en, "no \(locale) for \(en)")
        }
    }
}

@Test func aMissingBaseRefExplainsHowToRetryTheOriginalTask() {
    var failure = Failure()
    failure.kind = .baseRefUnavailable
    failure.message = "Project movieclaw: base ref ios-v0.12.2 unavailable."
    #expect(failureHeadline(failure.kind, agent: "Codex") == "The worktree’s base ref was not found")
    #expect(failureAdvice(failure) == failure.message + " Check the base ref name, and that the branch or tag is on the project’s remote (the machine fetches it from there). Then send another message in this task to retry the original request.")

    var wsFailure = Failure()
    wsFailure.kind = .workspace
    wsFailure.message = "/repo has uncommitted changes"
    #expect(failureTitle(.workspace) == "Workspace unavailable")
    #expect(failureHeadline(.workspace, agent: "Antigravity") == "Couldn’t set up the workspace")
    #expect(failureAdvice(wsFailure).contains("Git branch"))
}

@Test func modelsReadAsTheirAgentNamesThem() {
    var astra = Hermesh_Machine_V1_AgentModel()
    astra.id = "gpt-6-astra"
    astra.name = "GPT-6 Astra"
    #expect(modelTitle("gpt-6-astra", [astra]) == "GPT-6 Astra")
    #expect(modelTitle("claude-opus-5-5") == "Opus 5.5")
    #expect(modelTitle("claude-haiku-5-5") == "Haiku 5.5")
    #expect(modelTitle("claude-fable-5-1[1m]") == "Fable 5.1 (1M)")
    #expect(modelTitle("claude-sonnet-4-20250514") == "Sonnet 4")
    #expect(modelTitle("claude-3-5-sonnet-20241022") == "claude-3-5-sonnet-20241022")
    #expect(modelTitle("gemini-3-pro") == "gemini-3-pro")
    #expect(modelTitle(#"["deepseek-official","deepseek-v4-flash"]"#) == "deepseek-v4-flash")
}

@Test func theTeamsStateSaysWhatTheNameTagShows() {
    var asked = session("w", .waitingInput, updated: -600, agent: "codex")
    ask(&asked)
    var failed = session("f", .idle, updated: -300)
    failed.progress.lastFailure.kind = .auth
    let run = session("r", .running, created: -50, agent: "claude"), run2 = session("r2", .queued, created: -20, agent: "claude")
    let done = session("d", .idle, updated: -10), archived = session("a", .archived)

    #expect(teamState([done, archived], requests: 0).tag == .quiet)
    #expect(teamState([done, run, run2], requests: 0).tag == .working(2))
    #expect(teamState([run, failed], requests: 0).tag == .failed(1), "a failure shows before what runs")
    #expect(teamState([run, failed, asked], requests: 0).tag == .waiting(agent: "codex"), "one question names its agent")
    #expect(teamState([asked], requests: 1).tag == .needYou(2))
    #expect(teamState([], requests: 1).tag == .needYou(1), "a request to connect alone has no agent to name")

    let t = teamState([done, archived, run, run2, failed, asked], requests: 0)
    #expect(t.waiting.map(\.sessionID) == ["w"] && t.failed.map(\.sessionID) == ["f"])
    #expect(t.running.map(\.sessionID) == ["r2", "r"], "the newest first")
    #expect(t.finished.map(\.sessionID) == ["d"], "archived sessions are no part of it")
    #expect(t.runningAgents == ["claude"])
}

@Test func aQuestionWithOneChoiceIsAnsweredWhereItIsListed() {
    func question(_ change: (inout Hermesh_Session_V1_QuestionItem) -> Void = { _ in }, items: Int = 1) -> Question {
        var item = Hermesh_Session_V1_QuestionItem()
        item.id = "i"
        item.options = ["pnpm", "npm"].map { l in var o = Hermesh_Session_V1_QuestionOption(); o.label = l; return o }
        change(&item)
        var q = Question()
        q.items = Array(repeating: item, count: items)
        return q
    }
    #expect(quickChoice(question())?.options.map(\.label) == ["pnpm", "npm"])
    #expect(quickChoice(question { $0.multiSelect = true }) == nil)
    #expect(quickChoice(question { $0.secret = true }) == nil)
    #expect(quickChoice(question { $0.options = [] }) == nil)
    #expect(quickChoice(question(items: 2)) == nil)
    #expect(quickChoice(question(items: 0)) == nil)
    #expect(quickChoice(question { $0.optional = true })?.id == "i", "a single optional choice still works")
    #expect(quickChoice(question({ $0.optional = true }, items: 2)) == nil, "several optional choices need the full form")

    var withNotes = question()
    let note = Hermesh_Session_V1_QuestionItem.with {
        $0.id = "note"
        $0.text = "Anything else?"
        $0.optional = true
    }
    withNotes.items.append(note)
    #expect(quickChoice(withNotes)?.options.map(\.label) == ["pnpm", "npm"], "optional notes can be left blank")
    withNotes.items.reverse()
    #expect(quickChoice(withNotes)?.options.map(\.label) == ["pnpm", "npm"], "the choice need not be first")
    #expect(quickChoice(withNotes)?.id == "i", "send the answer to the choice, not the first item")
    withNotes.items[0].optional = false
    #expect(quickChoice(withNotes) == nil, "another required answer needs the full form")
}

@Test func questionStepsAndRecommendedLabels() {
    #expect(parseOptionLabel("(Recommended) 一次性完整落地") == ParsedOptionLabel(recommended: true, text: "一次性完整落地"))
    #expect(parseOptionLabel("（推荐）零配置自动选择") == ParsedOptionLabel(recommended: true, text: "零配置自动选择"))
    #expect(parseOptionLabel("分两阶段落地") == ParsedOptionLabel(recommended: false, text: "分两阶段落地"))

    let items: [Hermesh_Session_V1_QuestionItem] = [
        .with { $0.id = "q1"; $0.text = "第一项" },
        .with { $0.id = "q2"; $0.text = "第二项" },
        .with { $0.id = "q3"; $0.text = "第三项"; $0.optional = true },
    ]
    var picked: [String: Set<String>] = [:]
    var text: [String: String] = [:]

    #expect(initialQuestionStep(items, picked: picked, text: text) == 0)
    applyQuestionChoice(items[0], label: "(Recommended) A", picked: &picked, text: &text)
    #expect(nextAutoQuestionStep(items, picked: picked, text: text, from: 0) == 1)
    #expect(!isQuestionReady(items, picked: picked, text: text))

    applyQuestionChoice(items[1], label: "B", picked: &picked, text: &text)
    #expect(nextAutoQuestionStep(items, picked: picked, text: text, from: 1) == nil, "trailing optional item does not hijack auto-advance")
    #expect(nextManualQuestionStep(items, picked: picked, text: text, from: 1) == 2)
    #expect(isQuestionReady(items, picked: picked, text: text))

    applyQuestionCustomText(items[0], value: "自定义方案", picked: &picked, text: &text)
    #expect(picked["q1"]?.isEmpty == true)
    #expect(text["q1"] == "自定义方案")
}

@Test func gitStatusMarksDiffBarAndRefreshCandidates() {
    func withGit(_ id: String, status: SessionStatus = .idle, state: GitState, machine: String = "m1") -> Session {
        var s = session(id, status, machine: machine)
        if state != .unspecified {
            s.gitStatus.state = state
        }
        return s
    }

    // Only settled pushed/merged sessions show a sidebar mark; attention, active, unknown, clean, dirty and unpushed do not.
    #expect(withGit("pushed", state: .pushed).gitMark == .pushed)
    #expect(withGit("merged", state: .merged).gitMark == .merged)
    #expect(withGit("archPushed", status: .archived, state: .pushed).gitMark == .pushed)
    #expect(withGit("clean", state: .clean).gitMark == nil)
    #expect(withGit("dirty", state: .dirty).gitMark == nil)
    #expect(withGit("unpushed", state: .unpushed).gitMark == nil)
    #expect(withGit("none", state: .unspecified).gitMark == nil)
    #expect(withGit("runningPushed", status: .running, state: .pushed).gitMark == nil)
    #expect(withGit("unknownPushed", status: .unspecified, state: .pushed).gitMark == nil)

    var waitingPushed = withGit("waitingPushed", status: .waitingInput, state: .pushed)
    ask(&waitingPushed)
    #expect(waitingPushed.gitMark == nil)

    var failedMerged = withGit("failedMerged", status: .idle, state: .merged)
    failedMerged.progress.lastFailure.kind = .auth
    #expect(failedMerged.gitMark == nil)

    // 5-square proportional diff bar matches @hermesh/core.
    #expect(diffBarBlocks(insertions: 0, deletions: 0) == [.empty, .empty, .empty, .empty, .empty])
    #expect(diffBarBlocks(insertions: 2, deletions: 1) == [.add, .add, .del, .empty, .empty])
    #expect(diffBarBlocks(insertions: 99, deletions: 1) == [.add, .add, .add, .add, .del])
    #expect(diffBarBlocks(insertions: 1, deletions: 99) == [.add, .del, .del, .del, .del])
    #expect(diffBarBlocks(insertions: 50, deletions: 50) == [.add, .add, .add, .del, .del])

    // Refresh candidates prioritize selectedID, then remote-pending PR/pushed over local states, newest-first, and skip Her/projectless/clean/merged/active/archived/unreachable.
    var herChat = session("herChat", .idle, agent: "her")
    herChat.projectID = ""
    var noProj = session("noProj", .idle)
    noProj.projectID = ""
    var newPRAtTail = session("pr113", .idle, updated: -5)
    newPRAtTail.gitStatus.state = .pushed
    newPRAtTail.gitStatus.prNumber = 113
    newPRAtTail.gitStatus.prState = .open

    let candidates = [
        withGit("clean", state: .clean),
        herChat,
        noProj,
        withGit("dirty", state: .dirty),
        withGit("unpushed", state: .unpushed),
        withGit("pushed", state: .pushed),
        withGit("merged", state: .merged),
        withGit("unspec", state: .unspecified),
        withGit("running", status: .running, state: .dirty),
        withGit("archived", status: .archived, state: .dirty),
        withGit("offline", state: .dirty, machine: "m_off"),
        newPRAtTail,
    ]
    #expect(
        sessionsNeedingGitRefresh(candidates, selectedID: "dirty", unreachable: ["m_off"], limit: 3)
            == ["dirty", "pr113", "pushed"]
    )
    #expect(
        sessionsNeedingGitRefresh(candidates, unreachable: ["m_off"])
            == ["pr113", "pushed", "dirty", "unpushed", "unspec"]
    )

    // Recency windows skip >7d remote PRs and >48h local dirty sessions in off-screen sweeps, while promoting visible & focused items.
    var stalePR = session("stalePR", .idle, updated: -10 * 86_400)
    stalePR.gitStatus.state = .pushed
    stalePR.gitStatus.prNumber = 50
    stalePR.gitStatus.prState = .open

    var staleDirty = session("staleDirty", .idle, updated: -3 * 86_400)
    staleDirty.gitStatus.state = .dirty

    var recentPR = session("recentPR", .idle, updated: -600)
    recentPR.gitStatus.state = .pushed
    recentPR.gitStatus.prNumber = 114
    recentPR.gitStatus.prState = .open

    var recentDirty = session("recentDirty", .idle, updated: -3_600)
    recentDirty.gitStatus.state = .dirty

    #expect(
        selectGitRefreshBatch([stalePR, staleDirty, recentDirty, recentPR], now: now, applyRecency: true)
            == ["recentPR", "recentDirty"]
    )
    #expect(
        selectGitRefreshBatch(
            [stalePR, staleDirty, recentDirty, recentPR],
            focusedIDs: ["staleDirty"],
            visibleIDs: ["stalePR"],
            now: now,
            applyRecency: true
        ) == ["staleDirty", "stalePR", "recentPR", "recentDirty"]
    )

    // Merging a RefreshGitStatus result with identical seq and updatedAt replaces gitStatus in place.
    let before = withGit("s1", state: .unpushed)
    var refreshed = before
    refreshed.gitStatus.state = .pushed
    #expect(mergeSessions([before], [refreshed]).first?.gitMark == .pushed)

    // Draft PR shows .draft, unmerged closed PR suppresses the green mark and becomes terminal in refresh selection.
    var draftPR = withGit("prDraft", state: .pushed)
    draftPR.gitStatus.prNumber = 71
    draftPR.gitStatus.prState = .draft
    #expect(draftPR.gitMark == .draft)

    var closedPR = withGit("prClosed", state: .pushed)
    closedPR.gitStatus.prNumber = 71
    closedPR.gitStatus.prState = .closed
    #expect(closedPR.gitMark == nil)
    #expect(sessionsNeedingGitRefresh([draftPR, closedPR]) == ["prDraft"])

    // Multi-PR sessions track every PR and keep active mark/refresh while any PR remains non-terminal.
    var multiPR = withGit("multiPR", state: .pushed)
    multiPR.gitStatus.branch = "fix/dm-routing"
    var pr284 = Hermesh_Session_V1_SessionPullRequest()
    pr284.number = 284
    pr284.url = "https://github.com/hermeshai/hermesh/pull/284"
    pr284.state = .merged
    pr284.headRef = "fix/topic-titles"
    pr284.baseRef = "main"
    var pr285 = Hermesh_Session_V1_SessionPullRequest()
    pr285.number = 285
    pr285.url = "https://github.com/hermeshai/hermesh/pull/285"
    pr285.state = .open
    pr285.headRef = "fix/dm-routing"
    pr285.baseRef = "main"
    multiPR.gitStatus.pullRequests = [pr284, pr285]
    #expect(multiPR.gitStatus.trackedPullRequests.map(\.number) == [284, 285])
    #expect(multiPR.gitMark == .pushed)
    #expect(multiPR.needsGitRefresh)

    multiPR.gitStatus.pullRequests[0].state = .closed
    multiPR.gitStatus.pullRequests[1].state = .merged
    multiPR.gitStatus.state = .merged
    #expect(multiPR.gitMark == .merged)
    #expect(!multiPR.needsGitRefresh)

    multiPR.gitStatus.pullRequests[0].state = .merged
    multiPR.gitStatus.state = .pushed
    multiPR.gitStatus.branch = "fix/part-3"
    #expect(multiPR.gitMark == .pushed)
    #expect(multiPR.needsGitRefresh)
}

@Test func pausedQueueAndDaemonRestartFailureSemantics() {
    var held = session("hq", .queued, updated: -10, agent: "antigravity")
    held.queueHeld = true
    held.queuedRunCount = 1
    #expect(!held.isActive)
    #expect(!held.isInterruptible)
    #expect(!held.isFailed)
    #expect(held.needsAttention)
    #expect(held.isArchivable)
    #expect(statusOf(held) == .attention)
    #expect(treeMark(held, children: []) == .waiting)
    #expect(phaseText(held) == "Queue paused")
    let team = teamState([held], requests: 0)
    #expect(team.running.isEmpty)
    #expect(team.finished.isEmpty)

    var restartFailure = Failure()
    restartFailure.kind = .agentCrashed
    restartFailure.message = "hermeshd restarted while turn was active"
    restartFailure.retryable = true
    #expect(failureHeadline(restartFailure.kind, agent: "Antigravity", failure: restartFailure) == "Hermesh restarted during this turn")
    #expect(failureTitle(restartFailure.kind, failure: restartFailure) == "Hermesh restarted")

    var regularCrash = Failure()
    regularCrash.kind = .agentCrashed
    regularCrash.message = "signal: killed"
    #expect(failureHeadline(regularCrash.kind, agent: "Antigravity", failure: regularCrash) == "Antigravity quit unexpectedly")

    var busy503 = Failure()
    busy503.kind = .rateLimit
    busy503.httpStatus = 503
    busy503.message = "UNAVAILABLE (code 503): No capacity available for model gemini-4-neon-high on the server"
    #expect(failureTitle(busy503.kind, failure: busy503) == "Service busy")
    #expect(failureHeadline(busy503.kind, agent: "Antigravity", failure: busy503) == "Antigravity’s service is busy")

    var true429 = Failure()
    true429.kind = .rateLimit
    true429.httpStatus = 429
    true429.message = "Too Many Requests"
    #expect(failureTitle(true429.kind, failure: true429) == "Rate limited")
    #expect(failureHeadline(true429.kind, agent: "Codex", failure: true429) == "Codex was rate limited")

    var server500 = Failure()
    server500.kind = .providerError
    server500.httpStatus = 500
    server500.message = "Internal server error"
    #expect(failureTitle(server500.kind, failure: server500) == "Model service error")
}

// The same table as @hermesh/core's team.test.ts (docs/her-team.md §17), so both apps say the same.
@Test func aConversationsTasksAreThoseWithACardInIt() {
    var w1 = session("w1", .waitingInput, updated: -50, agent: "codex"), other = session("other", .waitingInput, updated: -5)
    ask(&w1)
    ask(&other)
    var f1 = session("f1", .idle, updated: -30)
    f1.progress.lastFailure.kind = .contextOverflow
    let all = [w1, other, f1, session("r1", .running, updated: -395, created: -400), session("r2", .running, updated: -95, created: -100, agent: "codex"),
               session("d1", .idle, updated: -20), session("old", .idle, updated: -25 * 3600), session("gone", .archived)]

    let c = conversationTasks(all, ids: ["w1", "f1", "r1", "r2", "d1", "old", "gone"], now: now)
    #expect(c.team.waiting.map(\.sessionID) == ["w1"] && c.team.failed.map(\.sessionID) == ["f1"])
    #expect(c.team.running.map(\.sessionID) == ["r2", "r1"])
    #expect(c.team.finished.map(\.sessionID) == ["d1"], "what finished, for 24 hours; archived ones are no part of it")
    #expect(c.team.requests == 0 && c.team.tag == .waiting(agent: "codex"))

    let order = conversationTasks(all, ids: ["d1", "r1", "f1", "w1", "r2"], now: now)
    #expect(order.active.map(\.sessionID) == ["w1", "f1", "r2", "r1"])
    #expect(order.list.map(\.sessionID) == ["w1", "f1", "r2", "r1", "d1"])

    #expect(conversationTasks(all, ids: ["f1", "r1"], now: now).team.tag == .failed(1))
    #expect(conversationTasks(all, ids: ["r1", "r2"], now: now).team.tag == .working(2))
    #expect(conversationTasks(all, ids: ["r1", "r2"], now: now).team.runningAgents == ["codex", "claude"])
    #expect(conversationTasks(all, ids: ["d1", "old"], now: now).team.tag == .quiet)
    #expect(conversationTasks(all, ids: [], now: now).list.isEmpty)
}

@MainActor
@Test func gitRefreshSchedulerQueuesWhileBusyAndRollsBackFailure() async {
    struct OfflineError: Error {}
    var clock = now
    var calls: [GitRefreshRequestParams] = []
    var shouldFail = false
    var gate: CheckedContinuation<Void, Never>?

    var pr1 = session("pr1", .idle, updated: -30, machine: "m1")
    pr1.gitStatus.state = .pushed
    pr1.gitStatus.prNumber = 1
    pr1.gitStatus.prState = .open

    var pr2 = session("pr2", .idle, updated: -60, machine: "m2")
    pr2.gitStatus.state = .pushed
    pr2.gitStatus.prNumber = 2
    pr2.gitStatus.prState = .open

    var blockFirst = true
    let scheduler = GitRefreshScheduler(
        coalesceInterval: .milliseconds(10),
        nowFn: { clock },
        getSnapshot: {
            GitRefreshSnapshot(ready: true, sessions: [pr1, pr2])
        },
        runRPC: { params in
            calls.append(params)
            if blockFirst {
                blockFirst = false
                await withCheckedContinuation { cont in
                    gate = cont
                }
            }
            if shouldFail { throw OfflineError() }
            return params.sessionIDs
        }
    )

    let t1 = Task { await scheduler.inspect(["pr1"]) }
    for _ in 0..<40 where gate == nil {
        try? await Task.sleep(for: .milliseconds(10))
    }
    #expect(calls == [GitRefreshRequestParams(sessionIDs: ["pr1"], syncRemote: true, force: false)])

    // Queue a machine-reconnect sweep while pr1 is still in flight: must NOT be dropped!
    let t2 = Task { await scheduler.sweep(machineID: "m2") }
    try? await Task.sleep(for: .milliseconds(15))
    gate?.resume()
    gate = nil
    await t1.value
    await t2.value

    #expect(calls == [
        GitRefreshRequestParams(sessionIDs: ["pr1"], syncRemote: true, force: false),
        GitRefreshRequestParams(sessionIDs: ["pr2"], syncRemote: false, force: false),
    ])

    // Cooldown skips repeated inspect within 5s.
    clock = clock.addingTimeInterval(1)
    await scheduler.inspect(["pr1"])
    #expect(calls.count == 2)

    // Failed RPC rolls back cooldown so immediate retry succeeds.
    clock = clock.addingTimeInterval(6)
    shouldFail = true
    await scheduler.inspect(["pr1"])
    #expect(calls.count == 3)

    shouldFail = false
    clock = clock.addingTimeInterval(0.1)
    await scheduler.inspect(["pr1"])
    #expect(calls.count == 4)
    scheduler.dispose()
}

@Test func sectionOrderReordersAnySectionAndIncludeEmptyMachinesExposesDropTargets() {
    let d1 = session("d1", .idle, updated: -10, machine: "m1")
    let d2 = session("d2", .idle, updated: -20, machine: "m1")
    let d3 = session("d3", .idle, updated: -30, machine: "m1")

    let byStatus = sessionSections(
        [d1, d2, d3],
        view: SessionListLayout(group: .status),
        archived: false,
        now: now,
        sectionOrder: ["status:done": ["d3", "d1", "d2"]],
        calendar: utc
    )
    #expect(byStatus.first { $0.key == "done" }?.sessions.map(\.sessionID) == ["d3", "d1", "d2"])

    let byMachineWithEmpty = sessionSections(
        [d1, d2],
        view: SessionListLayout(group: .machine),
        archived: false,
        now: now,
        machines: ["m1", "m2", "m3"],
        includeEmptyMachines: true,
        sectionOrder: ["machine:m1": ["d2", "d1"]],
        calendar: utc
    )
    #expect(byMachineWithEmpty.map(\.key) == ["m1", "m2", "m3"])
    #expect(byMachineWithEmpty[0].sessions.map(\.sessionID) == ["d2", "d1"])
    #expect(byMachineWithEmpty[1].sessions.isEmpty)
    #expect(byMachineWithEmpty[2].sessions.isEmpty)
}
