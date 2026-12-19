import Foundation
import HermeshProto

/// Local per-client read watermark for completed sessions (port of `@hermesh/core/unread.ts`),
/// which goes up with what the owner saw on their other devices (`Session.seenTurns`).
///
/// Historical sessions settled on or before `baselineMs` are seeded as seen on first load
/// so upgrading or signing in never floods the sidebar with unread dots. Thereafter, any
/// session that cleanly finishes a new turn while not actively viewed in the foreground
/// shows a brand-blue unread dot until opened.
public struct SessionReadState: Codable, Equatable, Sendable {
    /// Unix ms timestamp when unread tracking was initialized on this client.
    public var baselineMs: Double
    /// Maximum `turnCount` already seen (or seeded) per session id.
    public var seenTurns: [String: UInt32]

    public init(baselineMs: Double, seenTurns: [String: UInt32] = [:]) {
        self.baselineMs = baselineMs
        self.seenTurns = seenTurns
    }
}

public extension Session {
    /// Whether this session has cleanly finished at least one turn: idle, not active,
    /// not failed, not user-interrupted, and (for Her parent conversations) with no
    /// active or waiting subtasks.
    func isCleanlyCompleted(children: [Session] = []) -> Bool {
        guard status == .idle, !isActive, !isFailed else { return false }
        if progress.hasLastFailure && isInterruption(progress.lastFailure) { return false }
        guard progress.turnCount > 0 else { return false }
        if children.contains(where: { $0.isActive || $0.status == .waitingInput }) { return false }
        return true
    }

    /// The turns it has finished: `turnCount` counts a turn from its start, so one
    /// still running, or stopped on a question it goes on from, is not yet seen and
    /// lights up unread when it ends.
    var finishedTurns: UInt32 {
        let turns = progress.turnCount
        switch status {
        case .running, .preparing, .queued: return turns > 0 ? turns - 1 : 0
        case .waitingInput where !activeRunID.isEmpty: return turns > 0 ? turns - 1 : 0
        default: return turns
        }
    }
}

/// Advances the local read watermark for the current snapshot of sessions,
/// foreground viewing state, and deletions.
public func reconcileSessionReadState(
    _ prev: SessionReadState?,
    sessions: [Session],
    now: Date,
    viewedSessionID: String? = nil,
    foreground: Bool = true,
    deletedIDs: [String] = [],
    maxEntries: Int = 2000
) -> (state: SessionReadState, changed: Bool) {
    guard let prev else {
        var baselineMs = now.timeIntervalSince1970 * 1000
        var seen: [String: UInt32] = [:]
        seen.reserveCapacity(sessions.count)
        for s in sessions {
            seen[s.sessionID] = s.finishedTurns
            if s.status == .idle {
                let u = s.updatedDate.timeIntervalSince1970 * 1000
                if u > baselineMs { baselineMs = u }
            }
        }
        return (SessionReadState(baselineMs: baselineMs, seenTurns: seen), true)
    }

    var nextSeen = prev.seenTurns
    var changed = false
    func markSeen(_ id: String, _ turns: UInt32) {
        if let cur = nextSeen[id] {
            if turns > cur {
                nextSeen[id] = turns
                changed = true
            }
        } else {
            nextSeen[id] = turns
            changed = true
        }
    }

    for id in deletedIDs where nextSeen.removeValue(forKey: id) != nil {
        changed = true
    }

    let viewed = foreground ? viewedSessionID : nil
    for s in sessions {
        let id = s.sessionID
        let turns = s.finishedTurns
        let known = nextSeen[id]
        if s.seenTurns > 0 { markSeen(id, s.seenTurns) }

        if viewed == id {
            markSeen(id, turns)
            continue
        }

        if s.status == .archived || s.isFailed || (s.status == .idle && s.progress.hasLastFailure && isInterruption(s.progress.lastFailure)) {
            markSeen(id, turns)
            continue
        }

        if known == nil {
            let updatedMs = s.updatedDate.timeIntervalSince1970 * 1000
            if updatedMs <= prev.baselineMs || s.isActive || s.status == .waitingInput {
                markSeen(id, turns)
            }
        }
    }

    if nextSeen.count > maxEntries {
        let live = Set(sessions.map(\.sessionID))
        var count = nextSeen.count
        for k in Array(nextSeen.keys) {
            if count <= maxEntries { break }
            if !live.contains(k) {
                nextSeen.removeValue(forKey: k)
                count -= 1
                changed = true
            }
        }
    }

    guard changed else { return (prev, false) }
    return (SessionReadState(baselineMs: prev.baselineMs, seenTurns: nextSeen), true)
}

/// Computes the set of session ids that cleanly completed a turn after the
/// client's read watermark and have not yet been viewed.
public func unreadCompletedSessionIDs(
    _ sessions: [Session],
    state: SessionReadState?,
    allTrees: [String: [Session]]? = nil
) -> Set<String> {
    guard let state else { return [] }
    let trees = allTrees ?? herChildren(sessions)
    var out: Set<String> = []
    for s in sessions {
        // A chat place's replies went out on its channel, where the owner sees them; they are no news here.
        guard !s.isChannelPlace, s.isCleanlyCompleted(children: trees[s.sessionID] ?? []) else { continue }
        let turns = s.progress.turnCount
        if let seen = state.seenTurns[s.sessionID] {
            if turns > seen { out.insert(s.sessionID) }
        } else if s.updatedDate.timeIntervalSince1970 * 1000 > state.baselineMs {
            out.insert(s.sessionID)
        }
    }
    return out
}
