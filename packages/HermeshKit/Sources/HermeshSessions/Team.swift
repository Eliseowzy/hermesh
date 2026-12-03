import Foundation
import HermeshProto

// What the owner's agents are doing, as Her's name tag, the team panel and
// Work show it (docs/her-team.md §4.2, §4.3): the sessions that wait for
// the owner, those that failed, those at work and those that are done.

public struct TeamState: Equatable {
    /// Waiting for an answer, the latest first.
    public var waiting: [Session]
    /// Requests to connect that wait.
    public var requests: Int
    /// Stopped by a failure, the latest first.
    public var failed: [Session]
    /// At work, the newest first.
    public var running: [Session]
    /// Neither at work nor in need of the owner, the latest first.
    public var finished: [Session]

    /// What the name tag says beside Her's name, the first that holds.
    public enum Tag: Equatable, Sendable {
        /// One session waits for an answer: its coding agent.
        case waiting(agent: String)
        /// Several things wait, or a request to connect.
        case needYou(Int)
        case failed(Int)
        case working(Int)
        case quiet
    }

    public var tag: Tag {
        if waiting.count == 1 && requests == 0 { return .waiting(agent: waiting[0].agent) }
        if waiting.count + requests > 0 { return .needYou(waiting.count + requests) }
        if !failed.isEmpty { return .failed(failed.count) }
        if !running.isEmpty { return .working(running.count) }
        return .quiet
    }

    /// The coding agents at work, each once, in the order of their sessions.
    public var runningAgents: [String] {
        var seen: Set<String> = []
        return running.map(\.agent).filter { seen.insert($0).inserted }
    }
}

/// The team's state from the sessions the device holds (archived ones are no part of it) and the requests to connect.
public func teamState(_ sessions: [Session], requests: Int) -> TeamState {
    let visible = sessions.filter { $0.status != .archived }
    let kids = herChildren(visible)
    func childActive(_ s: Session) -> Bool { kids[s.sessionID]?.contains(where: \.isActive) ?? false }
    func childUnsettled(_ s: Session) -> Bool {
        kids[s.sessionID]?.contains(where: { $0.isActive || $0.status == .waitingInput }) ?? false
    }
    return TeamState(
        waiting: visible.filter { $0.status == .waitingInput }.sorted { $0.updatedDate > $1.updatedDate },
        requests: requests,
        failed: visible.filter(\.isFailed).sorted { $0.updatedDate > $1.updatedDate },
        running: visible.filter { $0.isActive || (!$0.needsAttention && childActive($0)) }.sorted { $0.createdDate > $1.createdDate },
        finished: visible.filter { !$0.isActive && !$0.needsAttention && !childUnsettled($0) }.sorted { $0.updatedDate > $1.updatedDate })
}

/// How long a finished task of a conversation stays in its list.
public let conversationFinishedWindow: TimeInterval = 24 * 3600

/// The tasks of one Her conversation, as the capsule under her avatar and its list show them (docs/her-team.md §17).
public struct ConversationTasks: Equatable {
    /// The team's state over them alone: no requests to connect, and only what finished in the last 24 hours.
    public var team: TeamState
    /// What a tap on the capsule goes through, the most urgent first: what waits, what failed, what runs.
    public var active: [Session] { team.waiting + team.failed + team.running }
    /// The list's rows: the active ones, then what finished, the latest first.
    public var list: [Session] { active + team.finished }
}

/// The tasks of the conversation that holds a card of each of `ids` (Her started them there, or asked more of them
/// there): the team's state as the whole team's is drawn, so a task whose own Her sub-agents work still runs, kept to
/// those. What else waits, failed or runs is the sidebar's. The same as @hermesh/core's conversationTasks.
public func conversationTasks(_ sessions: [Session], ids: some Sequence<String>, now: Date) -> ConversationTasks {
    let mine = Set(ids)
    let all = teamState(sessions, requests: 0)
    func of(_ list: [Session]) -> [Session] { list.filter { mine.contains($0.sessionID) } }
    return ConversationTasks(team: TeamState(
        waiting: of(all.waiting), requests: 0, failed: of(all.failed), running: of(all.running),
        finished: of(all.finished).filter { now.timeIntervalSince($0.updatedDate) < conversationFinishedWindow }))
}

/// The sessions at hand by coding agent, as the menu's rail shows them (docs/her-team.md §16): those waiting for
/// the owner, then those that failed, then those at work, each kind in teamState's order; each agent once, in the
/// order of its first session, with its sessions in that order. The same as @hermesh/core's liveByAgent.
public func liveByAgent(_ team: TeamState) -> [(agent: String, sessions: [Session])] {
    var out: [(agent: String, sessions: [Session])] = []
    for s in team.waiting + team.failed + team.running {
        if let i = out.firstIndex(where: { $0.agent == s.agent }) { out[i].sessions.append(s) } else { out.append((s.agent, [s])) }
    }
    return out
}

/// The item one tap can answer: a single, non-secret choice, with any other items optional.
/// Return the item as well as its options so a preceding optional field cannot receive the answer.
public func quickChoice(_ q: Question) -> Hermesh_Session_V1_QuestionItem? {
    let items = q.items.count == 1 ? q.items : q.items.filter { !$0.optional }
    guard items.count == 1, let item = items.first, !item.options.isEmpty, !item.multiSelect, !item.secret else { return nil }
    return item
}
