import Foundation
import HermeshProto

public extension Hermesh_Session_V1_SessionProjection {
    var hasEarlierItems: Bool {
        get { hasEarlierItems_p }
        set { hasEarlierItems_p = newValue }
    }
}

public extension Hermesh_Session_V1_GetSessionResponse {
    var hasEarlierItems: Bool {
        get { hasEarlierItems_p }
        set { hasEarlierItems_p = newValue }
    }
}

/// Ordered runtime autonomy modes from strictest to broadest.
public let orderedRuntimeModes: [Hermesh_Identity_V1_RuntimeMode] = [
    .supervised,
    .autoEdits,
    .auto,
    .fullAccess,
]

public func runtimeModeRank(_ mode: Hermesh_Identity_V1_RuntimeMode) -> Int {
    switch mode {
    case .supervised: 1
    case .autoEdits: 2
    case .auto, .unspecified, .UNRECOGNIZED: 3
    case .fullAccess: 4
    }
}

/// Clamps a requested `RuntimeMode` to a principal's cryptographic `Grant` ceiling.
/// An `.unspecified` ceiling defaults to `.fullAccess` for owners or unconstrained principals.
public func clampRuntimeMode(
    _ requested: Hermesh_Identity_V1_RuntimeMode,
    ceiling: Hermesh_Identity_V1_RuntimeMode
) -> Hermesh_Identity_V1_RuntimeMode {
    let req: Hermesh_Identity_V1_RuntimeMode = requested == .unspecified ? .auto : requested
    let cap: Hermesh_Identity_V1_RuntimeMode = ceiling == .unspecified ? .fullAccess : ceiling
    return runtimeModeRank(req) <= runtimeModeRank(cap) ? req : cap
}

public func isRuntimeModeAllowed(
    _ candidate: Hermesh_Identity_V1_RuntimeMode,
    ceiling: Hermesh_Identity_V1_RuntimeMode
) -> Bool {
    let cap: Hermesh_Identity_V1_RuntimeMode = ceiling == .unspecified ? .fullAccess : ceiling
    return runtimeModeRank(candidate) <= runtimeModeRank(cap)
}

/// How broadly the user grants a pending tool approval on iOS (trust-ladder segmented control).
public enum ApprovalScope: String, CaseIterable, Hashable, Sendable {
    case once
    case always
    case fullAccess
}

/// Ordered trust-ladder options offered on an approval card.
public func availableApprovalScopes(
    canAlwaysAllow: Bool,
    canSwitchToFullAccess: Bool
) -> [ApprovalScope] {
    var scopes: [ApprovalScope] = [.once]
    if canAlwaysAllow { scopes.append(.always) }
    if canSwitchToFullAccess { scopes.append(.fullAccess) }
    return scopes
}

/// Keeps the selected scope valid when available options change (e.g. ceiling lowered or mode switched).
public func clampedApprovalScope(
    _ selected: ApprovalScope,
    available: [ApprovalScope]
) -> ApprovalScope {
    available.contains(selected) ? selected : .once
}

/// Whether a session approval panel should offer a shortcut to Full Access.
public func canOfferSessionFullAccess(
    currentMode: Hermesh_Identity_V1_RuntimeMode,
    ceiling: Hermesh_Identity_V1_RuntimeMode
) -> Bool {
    let clamped = clampRuntimeMode(currentMode, ceiling: ceiling)
    return clamped != .fullAccess && isRuntimeModeAllowed(.fullAccess, ceiling: ceiling)
}

public func runtimeModeTitle(_ mode: Hermesh_Identity_V1_RuntimeMode) -> String {
    switch mode {
    case .supervised: String(localized: "Supervised", bundle: .module)
    case .autoEdits: String(localized: "Auto Edits", bundle: .module)
    case .auto, .unspecified, .UNRECOGNIZED: String(localized: "Auto", bundle: .module)
    case .fullAccess: String(localized: "Full Access", bundle: .module)
    }
}

public func interactionModeTitle(_ mode: Hermesh_Session_V1_InteractionMode) -> String {
    switch mode {
    case .plan: String(localized: "Plan", bundle: .module)
    default: String(localized: "Code", bundle: .module)
    }
}

public func isPurePlanApproval(_ p: Hermesh_Session_V1_MessageProposal) -> Bool {
    !p.requestID.isEmpty && p.approvePlan && p.answers.isEmpty && p.text.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
}

/// What a proposal says in one line: its words, else what it answers, quotes, or attaches.
public func proposalPreview(_ p: Hermesh_Session_V1_MessageProposal, approvesPlan: String) -> String {
    let text = p.text.trimmingCharacters(in: .whitespacesAndNewlines)
    if !p.requestID.isEmpty {
        if isPurePlanApproval(p) { return approvesPlan }
        let said = p.answers.keys.sorted().flatMap { k -> [String] in
            guard let a = p.answers[k] else { return [] }
            let custom = a.customText.trimmingCharacters(in: .whitespacesAndNewlines)
            return a.selectedOptions + (custom.isEmpty ? [] : [custom])
        }
        if !said.isEmpty { return text.isEmpty ? said.joined(separator: " · ") : "\(said.joined(separator: " · ")) · \(p.text)" }
        if !text.isEmpty { return p.text }
    }
    if !text.isEmpty { return p.text }
    for q in p.quotes {
        let note = q.note.trimmingCharacters(in: .whitespacesAndNewlines)
        if !note.isEmpty { return note }
        let excerpt = q.text.trimmingCharacters(in: .whitespacesAndNewlines)
        if !excerpt.isEmpty { return excerpt }
    }
    return p.attachments.map(\.name).joined(separator: ", ")
}

public func sessionStatusTitle(_ status: Hermesh_Session_V1_SessionStatus) -> String {
    switch status {
    case .preparing: String(localized: "Preparing", bundle: .module)
    case .running: String(localized: "Running", bundle: .module)
    case .waitingInput: String(localized: "Waiting for you", bundle: .module)
    case .queued: String(localized: "Queued", bundle: .module)
    case .crashed: String(localized: "Failed", bundle: .module)
    case .archived: String(localized: "Archived", bundle: .module)
    default: String(localized: "Idle", bundle: .module)
    }
}

/// Polymorphic primary composer action in unified session UI.
public enum SessionComposerAction: String, Equatable, Sendable {
    case start
    case send
    case stop
    case steer
    case queue
    case queueOffline

    public var title: String {
        switch self {
        case .start: String(localized: "Start Thread", bundle: .module)
        case .send: String(localized: "Send", bundle: .module)
        case .stop: String(localized: "Stop", bundle: .module)
        case .steer: String(localized: "Steer", bundle: .module)
        case .queue: String(localized: "Queue", bundle: .module)
        case .queueOffline: String(localized: "Queue (Offline)", bundle: .module)
        }
    }
}

public func composerPrimaryAction(
    hasSession: Bool,
    status: Hermesh_Session_V1_SessionStatus,
    draftNotEmpty: Bool,
    machineOnline: Bool,
    supportsLiveSteer: Bool
) -> SessionComposerAction {
    if !machineOnline {
        return .queueOffline
    }
    if !hasSession {
        return .start
    }
    let running = status == .preparing || status == .running
    if running {
        if !draftNotEmpty {
            return .stop
        }
        return supportsLiveSteer && status == .running ? .steer : .queue
    }
    if status == .waitingInput {
        return draftNotEmpty ? .send : .stop
    }
    if status == .queued {
        return .queue
    }
    return .send
}

/// Shared localized labels for unified Session UI surfaces.
public enum SessionWorkspaceStrings {
    public static var newSession: String { String(localized: "New Thread", bundle: .module) }
    public static var approveOnce: String { String(localized: "Approve Once", bundle: .module) }
    public static var allowInSession: String { String(localized: "Allow in Thread", bundle: .module) }
    public static var decline: String { String(localized: "Decline", bundle: .module) }
    public static var approvePlan: String { String(localized: "Approve Plan & Code", bundle: .module) }
    public static var checkpoints: String { String(localized: "Checkpoints", bundle: .module) }
    public static var changes: String { String(localized: "Changes", bundle: .module) }
    public static var rewindFiles: String { String(localized: "Rewind Files", bundle: .module) }
}

/// Whether a message waiting for a session's owner still shows: while it waits, or declined until its author has seen that.
public func shownProposal(_ p: Hermesh_Session_V1_MessageProposal) -> Bool {
    p.status == .pending || (p.status == .declined && !p.acknowledged)
}

/// Deterministic client-side event-sourced reducer matching Go `kernel.Engine` and `@hermesh/core`.
public func applySessionEvent(
    _ event: Hermesh_Session_V1_SessionEvent,
    to current: Hermesh_Session_V1_SessionProjection?
) -> Hermesh_Session_V1_SessionProjection {
    var next = current ?? Hermesh_Session_V1_SessionProjection()
    let prevLastSeq = next.session.progress.lastEventSeq
    if event.hasSession {
        next.session = event.session
    }
    let maxSeq = max(prevLastSeq, max(next.session.progress.lastEventSeq, event.seq))
    if next.session.progress.lastEventSeq != maxSeq {
        next.session.progress.lastEventSeq = maxSeq
    }

    if event.hasRun {
        if let idx = next.runs.firstIndex(where: { $0.runID == event.run.runID }) {
            next.runs[idx] = event.run
        } else {
            next.runs.append(event.run)
        }
    }

    if event.type == "item.delta" && !event.targetItemID.isEmpty && !event.textDelta.isEmpty && !event.hasItem {
        if event.seq == 0 || event.seq != prevLastSeq,
           let idx = next.items.firstIndex(where: { $0.itemID == event.targetItemID }) {
            next.items[idx].text += event.textDelta
            next.items[idx].streaming = true
        }
    } else if event.hasItem {
        if let idx = next.items.firstIndex(where: { $0.itemID == event.item.itemID }) {
            next.items[idx] = event.item
        } else {
            next.items.append(event.item)
        }
        next.items.sort(by: { (a: Hermesh_Session_V1_TurnItem, b: Hermesh_Session_V1_TurnItem) -> Bool in
            a.seq < b.seq
        })
    }

    if event.hasBackgroundTask {
        if let idx = next.backgroundTasks.firstIndex(where: { $0.taskID == event.backgroundTask.taskID }) {
            next.backgroundTasks[idx] = event.backgroundTask
        } else {
            next.backgroundTasks.append(event.backgroundTask)
        }
    }

    if event.type == "session.rolled_back" && event.hasCheckpoint {
        let maxOrd = event.checkpoint.runOrdinal
        let removedRunIDs = Set(
            next.runs
                .filter { $0.ordinal > maxOrd && $0.status != .queued && $0.status != .cancelled }
                .map(\.runID)
        )
        for i in next.runs.indices where removedRunIDs.contains(next.runs[i].runID) {
            next.runs[i].status = .rolledBack
        }
        next.items.removeAll { removedRunIDs.contains($0.runID) }
        next.backgroundTasks.removeAll { removedRunIDs.contains($0.runID) }
        next.checkpoints.removeAll { $0.runOrdinal > maxOrd }
        if maxOrd == 0 {
            next.hasEarlierItems = false
        }
    }

    // A message a person the session is shared with wrote, waiting for its owner (docs/collaboration-collaborator.md §3.2):
    // kept while it waits, or declined and not yet seen by its author.
    if event.hasProposal {
        if let idx = next.proposals.firstIndex(where: { $0.proposalID == event.proposal.proposalID }) {
            next.proposals[idx] = event.proposal
        } else {
            next.proposals.append(event.proposal)
        }
        next.proposals.removeAll { !shownProposal($0) }
    }

    if event.hasRequest {
        if let idx = next.requests.firstIndex(where: { $0.requestID == event.request.requestID }) {
            next.requests[idx] = event.request
        } else {
            next.requests.append(event.request)
        }
    }

    if event.hasCheckpoint && !event.checkpoint.checkpointID.isEmpty {
        if let idx = next.checkpoints.firstIndex(where: { $0.checkpointID == event.checkpoint.checkpointID }) {
            next.checkpoints[idx] = event.checkpoint
        } else {
            next.checkpoints.append(event.checkpoint)
        }
    }

    return next
}

/// Folds a batch of ordered `SessionEvent` frames into `current` in a single pass.
public func applySessionEventBatch(
    _ events: [Hermesh_Session_V1_SessionEvent],
    to current: Hermesh_Session_V1_SessionProjection?
) -> Hermesh_Session_V1_SessionProjection {
    var next = current ?? Hermesh_Session_V1_SessionProjection()
    for ev in events {
        next = applySessionEvent(ev, to: next)
    }
    return next
}

/// Slices `proj.items` to a tail or earlier page of at most `itemLimit` items, snapping page
/// starts to run boundaries when reasonable so turn headers stay stable across upward pagination.
public func paginateSessionProjection(
    _ proj: Hermesh_Session_V1_SessionProjection,
    itemLimit: UInt32,
    beforeItemSeq: UInt64 = 0
) -> (projection: Hermesh_Session_V1_SessionProjection, hasEarlier: Bool) {
    guard itemLimit > 0 else { return (proj, proj.hasEarlierItems) }
    let items = proj.items
    let limit = Int(itemLimit)
    if beforeItemSeq > 0 {
        let end = items.firstIndex { $0.seq >= beforeItemSeq } ?? items.count
        var start = max(0, end - limit)
        if start > 0 && start < end {
            let rid = items[start].runID
            while start > 0 && items[start - 1].runID == rid && end - start < limit * 2 {
                start -= 1
            }
        }
        let hasEarlier = start > 0 || proj.hasEarlierItems
        var out = proj
        out.items = Array(items[start..<end])
        out.hasEarlierItems = hasEarlier
        return (out, hasEarlier)
    }
    if items.count <= limit {
        return (proj, proj.hasEarlierItems)
    }
    var start = items.count - limit
    let activeID = proj.session.activeRunID
    if !activeID.isEmpty {
        var i = start - 1
        while i >= 0 && start - i < 256 {
            if items[i].runID == activeID { start = i }
            i -= 1
        }
    }
    if start > 0 {
        let rid = items[start].runID
        while start > 0 && items[start - 1].runID == rid && items.count - start < limit * 2 {
            start -= 1
        }
    }
    if start == 0 {
        return (proj, proj.hasEarlierItems)
    }
    var out = proj
    out.items = Array(items[start...])
    out.hasEarlierItems = true
    return (out, true)
}

/// Merges a fetched tail or earlier `GetSession` page into `existing`, maintaining a strictly
/// contiguous suffix of `TurnItem`s with no sequence holes.
public func mergeSessionProjectionPage(
    existing: Hermesh_Session_V1_SessionProjection?,
    incoming: Hermesh_Session_V1_SessionProjection,
    beforeItemSeq: UInt64 = 0
) -> (projection: Hermesh_Session_V1_SessionProjection, replacedDisjointTail: Bool) {
    guard let existing, !existing.items.isEmpty else {
        return (incoming, false)
    }
    func mergeItems(
        older: [Hermesh_Session_V1_TurnItem],
        newer: [Hermesh_Session_V1_TurnItem],
        runs: [Hermesh_Session_V1_Run]
    ) -> [Hermesh_Session_V1_TurnItem] {
        let rolledBack = Set(runs.filter { $0.status == .rolledBack }.map(\.runID))
        var byID: [String: Hermesh_Session_V1_TurnItem] = [:]
        byID.reserveCapacity(older.count + newer.count)
        for it in older where !rolledBack.contains(it.runID) { byID[it.itemID] = it }
        for it in newer where !rolledBack.contains(it.runID) { byID[it.itemID] = it }
        return byID.values.sorted { $0.seq < $1.seq }
    }

    if beforeItemSeq > 0 {
        if incoming.items.isEmpty {
            var copy = existing
            copy.hasEarlierItems = incoming.hasEarlierItems
            return (copy, false)
        }
        let minExSeq = existing.items[0].seq
        if beforeItemSeq < minExSeq {
            return (existing, false)
        }
        var out = incoming.session.progress.lastEventSeq > existing.session.progress.lastEventSeq ? incoming : existing
        out.items = mergeItems(older: incoming.items, newer: existing.items, runs: out.runs)
        out.hasEarlierItems = incoming.hasEarlierItems
        return (out, false)
    }

    if !incoming.hasEarlierItems || incoming.items.isEmpty {
        return (incoming, false)
    }
    let maxExSeq = existing.items[existing.items.count - 1].seq
    let minInSeq = incoming.items[0].seq
    if maxExSeq < minInSeq {
        return (incoming, true)
    }
    var out = incoming
    out.items = mergeItems(older: existing.items, newer: incoming.items, runs: incoming.runs)
    out.hasEarlierItems = existing.hasEarlierItems
    return (out, false)
}

/// Runs waiting for a turn, in their order. One whose message is in the conversation already (a session kept on this
/// device for its offline machine shows its first message) is that bubble, not the queue's; a machine writes a queued
/// run's message only once it starts.
public func queuedRuns(of projection: Hermesh_Session_V1_SessionProjection?) -> [Hermesh_Session_V1_Run] {
    guard let projection else { return [] }
    let shown = Set(projection.items.filter { $0.kind == .userMessage }.map(\.runID))
    return projection.runs
        .filter { $0.status == .queued && !shown.contains($0.runID) }
        .sorted(by: { (a: Hermesh_Session_V1_Run, b: Hermesh_Session_V1_Run) -> Bool in
            a.queueOrder < b.queueOrder
        })
}

/// Offline dispatches get a new run ID on the machine. Only the local outbox
/// knows which temporary IDs still belong in the queue, even for identical prompts.
public func expiredOfflineRunIDs(
    queued: [Hermesh_Session_V1_Run], outbox: Hermesh_Session_V1_ListOutboxResponse
) -> Set<String> {
    let pending = Set(outbox.entries.map { "offline_" + $0.commandID })
    return Set(queued.map(\.runID).filter { $0.hasPrefix("offline_") && !pending.contains($0) })
}

/// Clean user-facing text for a queued run, preferring the raw inbound mail body over internal prompt wrappers.
public func queuedRunText(of projection: Hermesh_Session_V1_SessionProjection?, run: Hermesh_Session_V1_Run) -> String {
    if let mail = projection?.items.first(where: { $0.runID == run.runID && $0.kind == .messageReceived }),
       !mail.text.isEmpty {
        return mail.text
    }
    return run.prompt
}

/// Display name of a non-owner sender when a queued run came from Her or another agent; nil for owner runs.
public func queuedRunSender(of projection: Hermesh_Session_V1_SessionProjection?, run: Hermesh_Session_V1_Run) -> String? {
    let mail = projection?.items.first(where: { $0.runID == run.runID && $0.kind == .messageReceived })
    let kind = run.hasAuthor ? run.author.kind : .unspecified
    if mail == nil && (kind == .unspecified || kind == .owner) {
        return nil
    }
    for candidate in [mail?.mailName, run.hasAuthor ? run.author.label : nil, mail?.mailAddress, run.hasAuthor ? run.author.id : nil] {
        if let s = candidate?.trimmingCharacters(in: .whitespacesAndNewlines), !s.isEmpty {
            return s
        }
    }
    return nil
}

public func pendingRequest(of projection: Hermesh_Session_V1_SessionProjection?) -> Hermesh_Session_V1_RuntimeRequest? {
    guard let projection else { return nil }
    if projection.hasSession {
        let pid = projection.session.pendingRequestID
        guard !pid.isEmpty else { return nil }
        return projection.requests.first(where: { $0.requestID == pid && $0.status == .pending })
    }
    return projection.requests.first(where: { $0.status == .pending })
}

public func activeBackgroundTasks(of projection: Hermesh_Session_V1_SessionProjection?) -> [Hermesh_Session_V1_BackgroundTask] {
    guard let projection else { return [] }
    return projection.backgroundTasks
        .filter { $0.status == .running }
        .sorted { a, b in
            if a.awaited != b.awaited { return a.awaited && !b.awaited }
            return a.startedAt.seconds < b.startedAt.seconds
        }
}

public func backgroundTasks(of projection: Hermesh_Session_V1_SessionProjection?) -> [Hermesh_Session_V1_BackgroundTask] {
    guard let projection else { return [] }
    return projection.backgroundTasks.sorted { a, b in
        let ar = a.status == .running
        let br = b.status == .running
        if ar != br { return ar }
        if ar {
            if a.awaited != b.awaited { return a.awaited && !b.awaited }
            return a.startedAt.seconds < b.startedAt.seconds
        }
        let at = a.hasCompletedAt ? a.completedAt.seconds : a.startedAt.seconds
        let bt = b.hasCompletedAt ? b.completedAt.seconds : b.startedAt.seconds
        return at > bt
    }
}

public func activeBackgroundItemIDs(of projection: Hermesh_Session_V1_SessionProjection?) -> Set<String> {
    guard let projection else { return [] }
    var out = Set<String>()
    for bt in projection.backgroundTasks where bt.status == .running && !bt.itemID.isEmpty {
        out.insert(bt.itemID)
    }
    return out
}
