import Foundation
import HermeshProto

public let gitRefreshBudget = 20
public let gitRefreshInspectCooldown: TimeInterval = 5
public let gitRefreshSweepThrottle: TimeInterval = 1.5
public let gitRefreshCoalesceInterval: Duration = .milliseconds(80)
public let gitRefreshRemoteRecency: TimeInterval = 7 * 86_400
public let gitRefreshLocalRecency: TimeInterval = 48 * 3_600

public extension Session {
    /// Whether this settled session is in a non-terminal Git/PR state whose delivery
    /// status can still advance externally. Her conversations, projectless non-PR
    /// sessions, clean Q&A sessions, and merged/closed PRs are terminal and excluded.
    var needsGitRefresh: Bool {
        if isHerConversation { return false }
        if isActive || status == .waitingInput || status == .archived || status == .unspecified {
            return false
        }
        let hasGS = hasGitStatus
        let prNum = hasGS ? gitStatus.prNumber : 0
        let hasPR = prNum > 0 || (hasGS && !gitStatus.prURL.isEmpty)
        if projectID.isEmpty && !hasPR { return false }

        let st: GitState = hasGS ? gitStatus.state : .unspecified
        if st == .dirty || st == .unpushed { return true }

        let prSt: PullRequestState = hasGS ? gitStatus.prState : .unspecified
        if prSt == .merged || prSt == .closed { return false }
        if prSt == .open || prSt == .draft || hasPR { return true }

        return st == .unspecified || st == .pushed
    }

    /// Whether the session's next expected transition can happen on a remote host
    /// (pushed branch awaiting PR creation/merge, or an open/draft PR).
    var isRemotePendingGit: Bool {
        let hasGS = hasGitStatus
        let st: GitState = hasGS ? gitStatus.state : .unspecified
        if st == .dirty || st == .unpushed { return false }
        let prSt: PullRequestState = hasGS ? gitStatus.prState : .unspecified
        if prSt == .merged || prSt == .closed { return false }
        let hasPR = hasGS && (gitStatus.prNumber > 0 || !gitStatus.prURL.isEmpty)
        return prSt == .open || prSt == .draft || hasPR || st == .pushed
    }
}

/// Selects up to `limit` non-terminal sessions for Git/PR refresh using the shared
/// attention + recency priority tiers (matching `@hermesh/core` `selectGitRefreshBatch`):
///   Tier 0: Actively focused/inspected sessions (`selectedID` + `focusedIDs`), unbounded age
///   Tier 1: Viewport-visible sessions with open/draft PR or pushed branch, unbounded age
///   Tier 2: Viewport-visible sessions with local dirty/unpushed/unspecified state (<= 7d when recency applies)
///   Tier 3: Off-screen recently active (<= 7d) open/draft PR or pushed sessions
///   Tier 4: Off-screen recently modified (<= 48h) dirty/unpushed/unspecified sessions
/// Within each tier, sessions are ordered newest `updatedDate` first.
public func selectGitRefreshBatch(
    _ sessions: [Session],
    selectedID: String? = nil,
    focusedIDs: Set<String> = [],
    visibleIDs: Set<String> = [],
    unreachable: Set<String> = [],
    machineIDs: Set<String>? = nil,
    refreshedAt: [String: Date] = [:],
    cooldown: TimeInterval = gitRefreshInspectCooldown,
    now: Date = Date(),
    applyRecency: Bool = false,
    force: Bool = false,
    limit: Int = gitRefreshBudget
) -> [String] {
    guard limit > 0, !sessions.isEmpty else { return [] }

    var focused = focusedIDs
    if let selectedID, !selectedID.isEmpty {
        focused.insert(selectedID)
    }

    struct Candidate {
        let id: String
        let tier: Int
        let isPrimarySelected: Bool
        let updated: Date
        let index: Int
    }

    var candidates: [Candidate] = []
    var seen: Set<String> = []

    for (idx, s) in sessions.enumerated() {
        let id = s.sessionID
        guard !id.isEmpty, !seen.contains(id) else { continue }
        seen.insert(id)

        if unreachable.contains(s.machineID) { continue }
        if let machineIDs, !machineIDs.isEmpty, !machineIDs.contains(s.machineID) { continue }
        if !s.needsGitRefresh { continue }

        if !force, let last = refreshedAt[id], now.timeIntervalSince(last) < cooldown {
            continue
        }

        let updated = s.updatedDate
        let age = max(0, now.timeIntervalSince(updated))
        let isFocused = focused.contains(id)
        if !isFocused && s.needsAttention { continue }
        let isVisible = visibleIDs.contains(id)
        let remotePending = s.isRemotePendingGit

        let tier: Int
        if isFocused {
            tier = 0
        } else if isVisible && remotePending {
            tier = 1
        } else if isVisible {
            if applyRecency && age > gitRefreshRemoteRecency { continue }
            tier = 2
        } else if remotePending {
            if applyRecency && age > gitRefreshRemoteRecency { continue }
            tier = 3
        } else {
            if applyRecency && age > gitRefreshLocalRecency { continue }
            tier = 4
        }

        candidates.append(
            Candidate(
                id: id,
                tier: tier,
                isPrimarySelected: id == selectedID,
                updated: updated,
                index: idx
            )
        )
    }

    candidates.sort { a, b in
        if a.tier != b.tier { return a.tier < b.tier }
        if a.isPrimarySelected != b.isPrimarySelected { return a.isPrimarySelected }
        if a.updated != b.updated { return a.updated > b.updated }
        return a.index < b.index
    }

    return Array(candidates.prefix(limit).map(\.id))
}

public struct GitRefreshSnapshot: Sendable {
    public let ready: Bool
    public let sessions: [Session]
    public let selectedID: String?
    public let visibleIDs: Set<String>
    public let unreachable: Set<String>

    public init(
        ready: Bool,
        sessions: [Session],
        selectedID: String? = nil,
        visibleIDs: Set<String> = [],
        unreachable: Set<String> = []
    ) {
        self.ready = ready
        self.sessions = sessions
        self.selectedID = selectedID
        self.visibleIDs = visibleIDs
        self.unreachable = unreachable
    }
}

public struct GitRefreshRequestParams: Equatable, Sendable {
    public let sessionIDs: [String]
    public let syncRemote: Bool
    public let force: Bool

    public init(sessionIDs: [String], syncRemote: Bool, force: Bool) {
        self.sessionIDs = sessionIDs
        self.syncRemote = syncRemote
        self.force = force
    }
}

/// Unified priority + budget Git refresh scheduler mirroring `@hermesh/core` `createGitRefreshScheduler`:
/// - Coalesces micro-bursts (`coalesceInterval`, default 80ms)
/// - Queues work arriving while an RPC is in flight instead of dropping it
/// - Dispatches P0 `inspect` batches (`syncRemote: true`) ahead of ambient sweeps
/// - Rolls back per-session cooldown timestamps on RPC failure or unreachable skip
@MainActor
public final class GitRefreshScheduler {
    private let getSnapshot: () -> GitRefreshSnapshot
    private let runRPC: (GitRefreshRequestParams) async throws -> [String]
    private let nowFn: () -> Date
    private let budget: Int
    private let inspectCooldown: TimeInterval
    private let sweepThrottle: TimeInterval
    private let coalesceInterval: Duration

    private var refreshedAt: [String: Date] = [:]
    private var pendingInspect: Set<String> = []
    private var pendingMachines: Set<String> = []
    private var pendingFullSweep = false
    private var pendingForce = false
    private var pendingResetCooldown = false
    private var lastFocusSweep: Date = .distantPast

    private var timerTask: Task<Void, Never>?
    private var inFlight = false
    private var disposed = false
    private var drainContinuations: [CheckedContinuation<Void, Never>] = []

    public init(
        budget: Int = gitRefreshBudget,
        inspectCooldown: TimeInterval = gitRefreshInspectCooldown,
        sweepThrottle: TimeInterval = gitRefreshSweepThrottle,
        coalesceInterval: Duration = gitRefreshCoalesceInterval,
        nowFn: @escaping () -> Date = Date.init,
        getSnapshot: @escaping () -> GitRefreshSnapshot,
        runRPC: @escaping (GitRefreshRequestParams) async throws -> [String]
    ) {
        self.budget = budget
        self.inspectCooldown = inspectCooldown
        self.sweepThrottle = sweepThrottle
        self.coalesceInterval = coalesceInterval
        self.nowFn = nowFn
        self.getSnapshot = getSnapshot
        self.runRPC = runRPC
    }

    private var hasPendingWork: Bool {
        !pendingInspect.isEmpty || pendingFullSweep || !pendingMachines.isEmpty
    }

    private func resolveIdle() {
        guard !inFlight, timerTask == nil, !hasPendingWork else { return }
        let waiters = drainContinuations
        drainContinuations.removeAll()
        for w in waiters { w.resume() }
    }

    private func waitForDrain() async {
        if disposed || (!inFlight && timerTask == nil && !hasPendingWork) {
            return
        }
        await withCheckedContinuation { cont in
            drainContinuations.append(cont)
        }
    }

    private func scheduleFlush(immediate: Bool) {
        guard !disposed, !inFlight else { return }
        if immediate {
            timerTask?.cancel()
            timerTask = nil
            Task { await flush() }
            return
        }
        guard timerTask == nil else { return }
        let delay = coalesceInterval
        timerTask = Task { [weak self] in
            try? await Task.sleep(for: delay)
            guard let self, !Task.isCancelled else { return }
            self.timerTask = nil
            await self.flush()
        }
    }

    private func flush() async {
        guard !disposed, !inFlight else { return }
        let snap = getSnapshot()
        guard snap.ready else {
            let waiters = drainContinuations
            drainContinuations.removeAll()
            for w in waiters { w.resume() }
            return
        }

        let now = nowFn()
        if pendingResetCooldown {
            pendingResetCooldown = false
            refreshedAt.removeAll()
        }

        // 1. Drain P0 direct-attention inspections first (`syncRemote: true`) unless `force` merges everything.
        if !pendingInspect.isEmpty && !pendingForce {
            let requested = Array(pendingInspect)
            pendingInspect.removeAll()
            var byID: [String: Session] = [:]
            byID.reserveCapacity(snap.sessions.count)
            for s in snap.sessions { byID[s.sessionID] = s }

            var ids: [String] = []
            for id in requested {
                guard let s = byID[id] else { continue }
                if snap.unreachable.contains(s.machineID) { continue }
                if !s.needsGitRefresh { continue }
                if let last = refreshedAt[id], now.timeIntervalSince(last) < inspectCooldown { continue }
                ids.append(id)
                if ids.count >= budget { break }
            }
            if !ids.isEmpty {
                await executeRPC(ids: ids, syncRemote: true, force: false, start: now)
                if !disposed && hasPendingWork {
                    scheduleFlush(immediate: true)
                } else {
                    resolveIdle()
                }
                return
            }
        }

        // 2. Drain pending sweep (and any force-combined inspect IDs).
        guard pendingFullSweep || !pendingMachines.isEmpty || !pendingInspect.isEmpty else {
            resolveIdle()
            return
        }

        let force = pendingForce
        let fullSweep = pendingFullSweep
        let machineFilter: Set<String>? = (fullSweep || pendingMachines.isEmpty) ? nil : pendingMachines
        let focusedIDs = pendingInspect

        pendingInspect.removeAll()
        pendingMachines.removeAll()
        pendingFullSweep = false
        pendingForce = false

        let ids = selectGitRefreshBatch(
            snap.sessions,
            selectedID: snap.selectedID,
            focusedIDs: focusedIDs,
            visibleIDs: snap.visibleIDs,
            unreachable: snap.unreachable,
            machineIDs: machineFilter,
            refreshedAt: refreshedAt,
            cooldown: inspectCooldown,
            now: now,
            applyRecency: true,
            force: force,
            limit: budget
        )

        if !ids.isEmpty {
            await executeRPC(ids: ids, syncRemote: force, force: force, start: now)
        }

        if !disposed && hasPendingWork {
            scheduleFlush(immediate: true)
        } else {
            resolveIdle()
        }
    }

    private func executeRPC(ids: [String], syncRemote: Bool, force: Bool, start: Date) async {
        inFlight = true
        var prevStamps: [String: Date?] = [:]
        for id in ids {
            prevStamps[id] = refreshedAt[id]
            refreshedAt[id] = start
        }
        defer { inFlight = false }
        do {
            let returned = try await runRPC(GitRefreshRequestParams(sessionIDs: ids, syncRemote: syncRemote, force: force))
            let returnedSet = Set(returned)
            for id in ids where !returnedSet.contains(id) {
                if let prev = prevStamps[id] ?? nil {
                    refreshedAt[id] = prev
                } else {
                    refreshedAt.removeValue(forKey: id)
                }
            }
        } catch {
            for (id, prev) in prevStamps {
                if let prev {
                    refreshedAt[id] = prev
                } else {
                    refreshedAt.removeValue(forKey: id)
                }
            }
        }
    }

    public func inspect(_ ids: [String], force: Bool = false) async {
        guard !disposed else { return }
        var added = false
        for id in ids where !id.isEmpty {
            pendingInspect.insert(id)
            added = true
        }
        guard added else { return }
        if force { pendingForce = true }
        scheduleFlush(immediate: force)
        await waitForDrain()
    }

    public func sweep(machineID: String? = nil, force: Bool = false, resetCooldown: Bool = false) async {
        guard !disposed else { return }
        let now = nowFn()
        if resetCooldown && !force {
            if now.timeIntervalSince(lastFocusSweep) < sweepThrottle {
                await waitForDrain()
                return
            }
            lastFocusSweep = now
        }
        if resetCooldown || force {
            pendingResetCooldown = true
        }
        if force {
            pendingForce = true
        }
        if let machineID, !machineID.isEmpty {
            pendingMachines.insert(machineID)
        } else {
            pendingFullSweep = true
        }
        scheduleFlush(immediate: force)
        await waitForDrain()
    }

    public func dispose() {
        disposed = true
        timerTask?.cancel()
        timerTask = nil
        pendingInspect.removeAll()
        pendingMachines.removeAll()
        pendingFullSweep = false
        let waiters = drainContinuations
        drainContinuations.removeAll()
        for w in waiters { w.resume() }
    }
}
