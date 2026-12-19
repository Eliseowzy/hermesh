import Foundation
import HermeshProto

// A session's conversation as the app shows it, reduced from its unified
// SessionProjection, and how tool calls are summed up. A port of
// @hermesh/core's transcript.ts and steps.ts.

public typealias ToolCall = Hermesh_Session_V1_ToolCall
public typealias ToolResult = Hermesh_Session_V1_ToolResult
public typealias QuestionResolved = Hermesh_Session_V1_QuestionResolved
public typealias TurnCompleted = Hermesh_Session_V1_TurnCompleted
public typealias ErrorEvent = Hermesh_Session_V1_ErrorEvent

/// One tool call with its result, once there is one (resultSeq: its
/// event); running: the agent is still in it.
public struct ToolItem: Equatable {
    public let seq: UInt64
    public let call: ToolCall
    public let result: ToolResult?
    public var resultSeq: UInt64? = nil
    public let running: Bool

    public init(seq: UInt64, call: ToolCall, result: ToolResult?, resultSeq: UInt64? = nil, running: Bool) {
        self.seq = seq
        self.call = call
        self.result = result
        self.resultSeq = resultSeq
        self.running = running
    }
}

/// Whether a call's event holds only the first 16 KiB of its input arguments.
public func partialInput(_ c: ToolCall) -> Bool {
    (c.inputTruncated && !c.inputBlobSha256.isEmpty) || c.inputSize > UInt64(c.input.utf8.count)
}

/// Whether a result's event holds only part of its output: a preview, or its first 16 KiB.
public func partialOutput(_ r: ToolResult) -> Bool {
    r.preview || r.size > UInt64(r.summary.utf8.count)
}

/// One row of the conversation.
public enum TranscriptItem: Equatable {
    case turn(seq: UInt64, turn: Int, at: Date?, wakeReason: String = "")
    /// at: when it was sent. asker: who asked for its turn (a client id, or "owner"; "" when the machine didn't say).
    /// steered: injected live into an active turn rather than starting a turn of its own.
    /// quotes: what it quotes or marks in earlier messages (docs/message-select-reply.md §5).
    case user(seq: UInt64, text: String, at: Date?, asker: String = "", attachments: [Hermesh_Session_V1_AttachmentRef] = [], steered: Bool = false, runID: String = "", turn: Int = 0,
              quotes: [Hermesh_Session_V1_MessageQuote] = [])
    /// runID: the turn it belongs to, whose files its links open as that turn left them (docs/session-files.md §6.2).
    case agent(seq: UInt64, text: String, runID: String = "")
    case tool(ToolItem)
    case question(seq: UInt64, question: Question, resolution: QuestionResolved?)
    /// A resolved plan review request rendered as a quiet inline receipt in the conversation stream.
    case planReview(seq: UInt64, title: String, approved: Bool, by: String)
    /// took: seconds since the turn started, when known. interruptedBy: structured Actor when recorded by Run.
    case turnEnd(seq: UInt64, end: TurnCompleted, took: Double?, interruptedBy: Hermesh_Session_V1_Actor? = nil)
    case error(seq: UInt64, error: ErrorEvent)
    /// A message between the session and one of the owner's agents
    /// (docs/agent-messages.md): incoming, written to the session (queued: it
    /// waits for a turn of its own), or written by its coding agent.
    case message(seq: UInt64, incoming: Bool, name: String, text: String, queued: Bool)
    /// A model or provider switch recorded between turns (`MODEL_SWITCH` or cross-provider `HANDOFF`).
    case modelSwitch(ModelSwitchRow)
    /// Where the session works, set up by its first turn: a worktree made, a branch switched to, or the folder kept.
    case workspace(WorkspaceRow)
    /// Cross-environment migration divider (`TURN_ITEM_KIND_ENVIRONMENT_MIGRATION`).
    case migration(EnvironmentMigrationRow)

    public var seq: UInt64 {
        switch self {
        case .turn(let s, _, _, _), .user(let s, _, _, _, _, _, _, _, _), .agent(let s, _, _), .question(let s, _, _),
             .planReview(let s, _, _, _), .turnEnd(let s, _, _, _), .error(let s, _), .message(let s, _, _, _, _): s
        case .tool(let t): t.seq
        case .modelSwitch(let m): m.seq
        case .workspace(let w): w.seq
        case .migration(let mig): mig.seq
        }
    }
}

/// Cross-environment migration divider recorded when a session moves to another environment.
public struct EnvironmentMigrationRow: Equatable, Sendable {
    public var seq: UInt64
    public var itemID: String
    public var info: Hermesh_Session_V1_EnvironmentMigrationInfo

    public init(seq: UInt64, itemID: String, info: Hermesh_Session_V1_EnvironmentMigrationInfo) {
        self.seq = seq
        self.itemID = itemID
        self.info = info
    }
}

/// A model switch between records, showing the previous and target model selections.
public struct ModelSwitchRow: Equatable, Sendable {
    public var seq: UInt64
    public var from: Hermesh_Session_V1_ModelSelection
    public var to: Hermesh_Session_V1_ModelSelection
    public var at: Date?

    public init(seq: UInt64, from: Hermesh_Session_V1_ModelSelection, to: Hermesh_Session_V1_ModelSelection, at: Date? = nil) {
        self.seq = seq
        self.from = from
        self.to = to
        self.at = at
    }
}

private func normModelSlug(_ raw: String) -> String {
    let s = raw.trimmingCharacters(in: .whitespacesAndNewlines)
    return s == "default" ? "" : s
}

private func isModelSwitchItem(_ it: Hermesh_Session_V1_TurnItem) -> Bool {
    guard it.kind == .modelSwitch || it.kind == .handoff, it.hasFromSelection, it.hasToSelection else { return false }
    let f = it.fromSelection, t = it.toSelection
    if f.instanceID.isEmpty && t.instanceID.isEmpty && normModelSlug(f.model).isEmpty && normModelSlug(t.model).isEmpty {
        return false
    }
    return f.instanceID != t.instanceID || normModelSlug(f.model) != normModelSlug(t.model)
}

/// Human-readable endpoint label for one side of a model switch divider.
public func switchEndpointLabel(
    _ sel: Hermesh_Session_V1_ModelSelection,
    crossProvider: Bool,
    providers: [Hermesh_Session_V1_ProviderInstance] = [],
    agents: [Hermesh_Machine_V1_AgentStatus] = []
) -> String {
    let inst = providers.first { $0.instanceID == sel.instanceID }
    let providerTitle = (inst?.displayName).flatMap { $0.isEmpty ? nil : $0 } ?? agentTitle(sel.instanceID)
    let slug = normModelSlug(sel.model)
    if slug.isEmpty { return providerTitle }
    let mName: String
    if let entry = inst?.models.first(where: { $0.slug == slug }) {
        mName = !entry.shortName.isEmpty ? entry.shortName : (!entry.name.isEmpty ? entry.name : slug)
    } else {
        mName = modelTitle(slug, agents.first(where: { $0.name == sel.instanceID })?.models ?? [])
    }
    return crossProvider && !providerTitle.isEmpty ? "\(providerTitle) · \(mName)" : mName
}

/// A session's first turn setting its folder up (a WORKSPACE item), as its row shows it.
public struct WorkspaceRow: Equatable, Sendable {
    public enum State: Equatable, Sendable { case running, done, failed }
    public var seq: UInt64
    public var state: State
    public var step: Hermesh_Session_V1_WorkspaceStep
    /// Why it failed, as the machine said it.
    public var failure: String
    /// When the machine first said it, to show a step under 400 ms by its result alone.
    public var since: Date?

    public init(seq: UInt64, state: State, step: Hermesh_Session_V1_WorkspaceStep, failure: String = "", since: Date? = nil) {
        self.seq = seq
        self.state = state
        self.step = step
        self.failure = failure
        self.since = since
    }

    /// Its words, then the part in code: "New branch from main" `hermesh/s_…`, "Switching to branch" `feature/login`.
    public var title: (text: String, code: String) {
        let base = step.baseRef, branch = step.branch
        // A project group's: a worktree in each repository on one branch, or each in place (docs/project-groups.md §3.5).
        let n = step.members.count
        if n > 0 && state != .failed {
            let one = n == 1
            if step.action == .keep {
                return (one ? String(localized: "Working in place in 1 repository", bundle: .module) : String(localized: "Working in place in \(n) repositories", bundle: .module), "")
            }
            if step.action == .create {
                if state == .running {
                    return (one ? String(localized: "Making a worktree in 1 repository", bundle: .module) : String(localized: "Making worktrees in \(n) repositories", bundle: .module), "")
                }
                return (one ? String(localized: "New branch in 1 repository", bundle: .module) : String(localized: "New branch in \(n) repositories", bundle: .module), branch)
            }
        }
        switch (step.action, state) {
        case (.fetch, .running): return (String(localized: "Fetching from the remote", bundle: .module), base)
        case (.fetch, _): return (String(localized: "Couldn’t fetch from the remote", bundle: .module), base)
        case (.create, .running): return (String(localized: "Making a worktree from", bundle: .module), base)
        case (.create, .done): return (String(localized: "New branch from \(base)", bundle: .module), branch)
        case (.create, _): return (String(localized: "Couldn’t make the worktree", bundle: .module), "")
        case (.switch, .running): return (String(localized: "Switching to branch", bundle: .module), branch)
        case (.switch, .done): return (String(localized: "Switched to branch", bundle: .module), branch)
        case (.switch, _): return (String(localized: "Couldn’t switch to branch", bundle: .module), branch)
        default: return (String(localized: "Working in place, on branch", bundle: .module), branch)
        }
    }

    /// Its details, opened: how, the branch, its base, the folder; or why it failed.
    public var details: [(label: String, value: String)] {
        if state == .failed {
            // Stopped while it was under way: no failure of its own.
            return [(String(localized: "Why", bundle: .module), failure.isEmpty ? String(localized: "Stopped before it was done", bundle: .module) : failure)]
        }
        var out: [(String, String)] = []
        let worktree = step.mode == .worktree
        out.append((String(localized: "Where", bundle: .module), worktree ? String(localized: "Separate worktree", bundle: .module) : String(localized: "In place", bundle: .module)))
        if !step.branch.isEmpty {
            let was = step.action == .switch && !step.previousBranch.isEmpty ? String(localized: "\(step.branch) (was \(step.previousBranch))", bundle: .module) : step.branch
            out.append((String(localized: "Branch", bundle: .module), was))
        }
        if !step.members.isEmpty {
            // Each repository: its folder, where its worktree starts (or the branch it is on), and when it had no such branch.
            for m in step.members {
                let value = worktree
                    ? String(localized: "\(m.mount) · from \(m.baseRef)", bundle: .module)
                    : String(localized: "\(m.mount) · on \(m.baseRef)", bundle: .module)
                let fell = m.baseFellBack && !step.baseRef.isEmpty
                out.append((m.projectID, fell ? value + " · " + String(localized: "\(step.baseRef) isn’t in it: its own default base branch", bundle: .module) : value))
            }
        } else if worktree && !step.baseRef.isEmpty {
            out.append((String(localized: "From", bundle: .module), step.baseRef))
        }
        if !step.path.isEmpty { out.append((String(localized: "Folder", bundle: .module), step.path)) }
        return out
    }
}

/// The run whose first turn could not set its folder up: its row says so, so the run's own error is not a row too (the
/// session's failure card still says what to do).
public func workspaceFailedRun(_ proj: Hermesh_Session_V1_SessionProjection?) -> String? {
    proj?.items.last { $0.kind == .workspace && $0.status == "failed" }?.runID
}

public struct FailedWorkspaceSwitch: Equatable, Sendable {
    public var currentBranch: String
    public var targetBranch: String
    public var busy: Bool

    public init(currentBranch: String, targetBranch: String, busy: Bool = false) {
        self.currentBranch = currentBranch
        self.targetBranch = targetBranch
        self.busy = busy
    }
}

/// If the latest (or given) run failed while switching an in_place folder's branch, return its current and target branches.
public func failedWorkspaceSwitch(_ proj: Hermesh_Session_V1_SessionProjection?, runID: String? = nil) -> FailedWorkspaceSwitch? {
    guard let proj else { return nil }
    let targetRunID = runID ?? proj.runs.last {
        $0.status != .queued && $0.status != .rolledBack && $0.status != .cancelled
    }?.runID
    guard let it = proj.items.last(where: {
        $0.kind == .workspace && $0.status == "failed" && (targetRunID == nil || $0.runID == targetRunID)
    }) else { return nil }
    guard it.hasWorkspace, it.workspace.action == .switch, !it.workspace.previousBranch.isEmpty else { return nil }
    let msg = !it.failure.message.isEmpty ? it.failure.message : it.text
    let busy = msg.range(of: #"\bis (?:working|waiting for input) in\b"#, options: [.regularExpression, .caseInsensitive]) != nil
    return FailedWorkspaceSwitch(currentBranch: it.workspace.previousBranch, targetBranch: it.workspace.branch, busy: busy)
}

/// Localized headline, advice hint, and primary action label for a failed in_place branch switch.
public func workspaceSwitchFailureCopy(_ sw: FailedWorkspaceSwitch) -> (headline: String, hint: String, stayLabel: String) {
    let headline = String(localized: "Couldn’t switch to \(sw.targetBranch)", bundle: .module)
    let hint = sw.busy
        ? String(localized: "Another session is currently using this folder (on \(sw.currentBranch)). Finish or stop that session first, then retry.", bundle: .module)
        : String(localized: "The folder is on \(sw.currentBranch) with uncommitted changes. Stay on \(sw.currentBranch) to continue, or commit/stash changes and retry.", bundle: .module)
    let stayLabel = sw.busy ? "" : String(localized: "Continue on \(sw.currentBranch)", bundle: .module)
    return (headline, hint, stayLabel)
}

/// Each row's seq, unique and in order: an item's is its own ×4, the time line
/// before its run's first item 2 less, the end of its run's last 1 more.
private func itemSeq(_ it: Hermesh_Session_V1_TurnItem) -> UInt64 { transcriptRowSeq(it.seq) }

/// The seq of the row a turn item shows as (a message's, a tool's): room between items for the rows that go before
/// them (a turn's line).
public func transcriptRowSeq(_ itemSeq: UInt64) -> UInt64 { itemSeq * 4 }

/// The turn item a message's row shows, by the row's seq; nil for a row that is no item's own.
public func transcriptItemSeq(_ rowSeq: UInt64) -> UInt64? { rowSeq % 4 == 0 ? rowSeq / 4 : nil }

/// The kind of step a tool is, by its name.
func sessionToolKind(_ name: String) -> String {
    if name.hasPrefix("mcp__") { return "mcp" }
    switch name {
    case "Read", "NotebookRead", "read_file", "view": return "read"
    case "Grep", "Glob", "LS", "search": return "search"
    case "Edit", "MultiEdit", "Write", "NotebookEdit", "apply_patch": return "edit"
    case "Bash", "BashOutput", "KillShell", "shell": return "shell"
    case "WebFetch", "WebSearch": return "network"
    default: return "other"
    }
}

private func isRunActive(_ run: Hermesh_Session_V1_Run?) -> Bool {
    guard let run else { return true }
    return run.status == .preparing || run.status == .running || run.status == .waitingRequest
}

private func actorID(_ actor: Hermesh_Session_V1_Actor?) -> String {
    guard let actor, actor.kind != .unspecified else { return "" }
    return actor.kind == .owner ? "owner" : actor.id
}

private func toolItem(_ it: Hermesh_Session_V1_TurnItem, run: Hermesh_Session_V1_Run?, activeBgItems: Set<String>) -> ToolItem {
    var call = ToolCall()
    call.callID = it.itemID
    if it.status == "denied" { call.decision = "deny" }
    call.input = it.input
    call.inputTruncated = it.inputTruncated
    call.inputBlobSha256 = it.inputBlobSha256
    call.inputSize = it.inputSize
    var result = ToolResult()
    result.callID = it.itemID
    if it.kind == .fileChange {
        call.kind = "edit"
        call.name = "Edit"
        call.summary = it.filePath.isEmpty ? it.text : it.filePath
        result.summary = it.diff
        result.truncated = it.outputTruncated
        result.size = it.outputSize
        result.blobSha256 = it.outputBlobSha256
        return ToolItem(seq: itemSeq(it), call: call, result: result, running: false)
    }
    let shell = it.kind == .commandExecution
    call.name = it.toolName.isEmpty && shell ? "Bash" : it.toolName
    call.kind = shell ? "shell" : sessionToolKind(call.name)
    call.summary = shell ? it.command : it.filePath
    let running = it.status == "running" && (isRunActive(run) || activeBgItems.contains(it.itemID)) && call.decision != "deny"
    result.summary = it.output
    result.isError = it.status == "failed" || it.exitCode != 0
    result.truncated = it.outputTruncated
    result.size = it.outputSize
    result.blobSha256 = it.outputBlobSha256
    return ToolItem(seq: itemSeq(it), call: call, result: running ? nil : result, running: running)
}

private func formatProposedPlan(title: String, text: String) -> String {
    if title.isEmpty || text.drop(while: { $0.isWhitespace || $0.isNewline }).hasPrefix("#") {
        return text
    }
    return "### \(title)\n\n\(text)"
}

private func runFailure(_ message: String) -> Failure {
    var f = Failure()
    f.kind = .unspecified
    f.message = message
    return f
}

private func settledQuestionResolution(_ req: Hermesh_Session_V1_RuntimeRequest) -> QuestionResolved {
    var r = QuestionResolved()
    r.questionID = req.requestID
    r.by = actorID(req.hasResolvedBy ? req.resolvedBy : nil)
    if req.questionResolution != .unspecified {
        r.resolution = req.questionResolution
    } else {
        switch req.status {
        case .expired: r.resolution = .timedOut
        case .dismissed: r.resolution = .cancelled
        default: r.resolution = req.resolvedDecision == .decline ? .declined : .answered
        }
    }
    if r.resolution == .answered {
        let orderedIDs = req.userInput.questions.map(\.id)
        for qid in orderedIDs {
            if let ans = req.resolvedAnswers[qid] {
                var a = Hermesh_Session_V1_Answer()
                a.itemID = qid
                a.selected = ans.selectedOptions
                a.text = ans.customText
                r.answers.append(a)
            }
        }
    }
    return r
}

private func isRedundantQuestionToolCall(_ it: Hermesh_Session_V1_TurnItem) -> Bool {
    guard it.kind == .toolCall, it.status != "failed", it.exitCode == 0 else { return false }
    var norm = it.toolName.trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
    if norm.hasPrefix("run ") { norm = String(norm.dropFirst(4)).trimmingCharacters(in: .whitespaces) }
    return norm == "ask_question" || norm == "askuserquestion" || norm == "request_user_input"
}

/// A session's items reduced into conversation rows.
/// A message a person the session is shared with wrote: their owner id and name, and whether the session's owner sent
/// it for them (docs/collaboration-collaborator.md §3.4).
public struct Byline: Equatable, Sendable {
    public let personID: String
    public let name: String
    public let approved: Bool
}

/// The bylines of a conversation's messages, by the seq of each message's row (its `.user` step).
public func sessionBylines(_ proj: Hermesh_Session_V1_SessionProjection?) -> [UInt64: Byline] {
    guard let proj else { return [:] }
    let runs = Dictionary(proj.runs.map { ($0.runID, $0) }, uniquingKeysWith: { _, b in b })
    var out: [UInt64: Byline] = [:]
    for it in proj.items where it.kind == .userMessage {
        let run = runs[it.runID]
        let actor = it.hasActor ? it.actor : run?.author
        guard let actor, actor.kind == .person else { continue }
        let approved = it.hasActor ? it.hasApprovedBy : run?.hasApprovedBy == true
        out[itemSeq(it)] = Byline(personID: actor.id, name: actor.label, approved: approved)
    }
    return out
}

public func sessionTranscript(_ proj: Hermesh_Session_V1_SessionProjection?) -> [TranscriptItem] {
    guard let proj else { return [] }
    let runs = Dictionary(proj.runs.map { ($0.runID, $0) }, uniquingKeysWith: { _, b in b })
    let requests = Dictionary(proj.requests.map { ($0.requestID, $0) }, uniquingKeysWith: { _, b in b })
    let questionRuns = Set(proj.requests.filter { $0.kind == .userInput && !$0.runID.isEmpty }.map(\.runID))
        .union(proj.items.compactMap { it -> String? in
            guard it.kind == .runtimeRequest, let req = requests[it.requestID], req.kind == .userInput else { return nil }
            return it.runID
        })
    let activeBgItems = activeBackgroundItemIDs(of: proj)
    let items = proj.items.filter { it in
        guard let r = runs[it.runID] else { return true }
        if r.status == .cancelled { return false }
        if r.status == .queued && it.kind == .messageReceived { return false }
        return true
    }
    let setupFailed = workspaceFailedRun(proj)
    var seenUserRuns = Set<String>()
    var out: [TranscriptItem] = []
    for (i, it) in items.enumerated() {
        let run = runs[it.runID]
        let seq = itemSeq(it)
        if let run, i == 0 || items[i - 1].runID != it.runID {
            let at = dateOf(run.startedAt, set: run.hasStartedAt) ?? dateOf(run.createdAt, set: run.hasCreatedAt) ?? dateOf(it.createdAt, set: it.hasCreatedAt)
            let wakeReason = run.author.kind == .system ? run.wakeReason : ""
            out.append(.turn(seq: seq - 2, turn: Int(run.ordinal), at: at, wakeReason: wakeReason))
        }
        switch it.kind {
        case .userMessage:
            let asker = actorID(it.hasActor ? it.actor : (run?.hasAuthor == true ? run?.author : nil))
            let steered = it.status == "steered" || it.status == "promoted_to_steer"
            var rootRunID = ""
            var rootTurn = 0
            if let run, run.ordinal > 0, !steered, !seenUserRuns.contains(run.runID) {
                seenUserRuns.insert(run.runID)
                rootRunID = run.runID
                rootTurn = Int(run.ordinal)
            }
            out.append(.user(seq: seq, text: it.text, at: dateOf(it.createdAt, set: it.hasCreatedAt), asker: asker, attachments: it.attachments, steered: steered, runID: rootRunID, turn: rootTurn, quotes: it.quotes))
        case .assistantMessage:
            out.append(.agent(seq: seq, text: it.text, runID: it.runID))
        case .proposedPlan:
            out.append(.agent(seq: seq, text: formatProposedPlan(title: it.planTitle, text: it.text), runID: it.runID))
        case .toolCall:
            if isMetaProgressToolItem(it) || (questionRuns.contains(it.runID) && isRedundantQuestionToolCall(it)) { break }
            out.append(.tool(toolItem(it, run: run, activeBgItems: activeBgItems)))
        case .commandExecution, .fileChange:
            out.append(.tool(toolItem(it, run: run, activeBgItems: activeBgItems)))
        case .runtimeRequest:
            if let req = requests[it.requestID], req.status != .pending {
                if req.kind == .userInput {
                    out.append(.question(seq: seq, question: sessionQuestion(req), resolution: settledQuestionResolution(req)))
                } else if req.kind == .planReview, req.status == .resolved {
                    let approved = req.resolvedDecision == .acceptOnce || req.resolvedDecision == .acceptForSession
                    let title = req.planReview.title.trimmingCharacters(in: .whitespacesAndNewlines)
                    let by = actorID(req.hasResolvedBy ? req.resolvedBy : nil)
                    out.append(.planReview(seq: seq, title: title, approved: approved, by: by))
                }
            }
        case .messageReceived:
            let startedOwnTurn = run != nil && run!.ordinal > 0 && !seenUserRuns.contains(run!.runID) && it.mailDelivered == "queued"
            if let run, run.ordinal > 0, !seenUserRuns.contains(run.runID) {
                seenUserRuns.insert(run.runID)
            }
            out.append(.message(seq: seq, incoming: true, name: it.mailName.isEmpty ? it.mailAddress : it.mailName, text: it.text, queued: !startedOwnTurn && it.mailDelivered == "queued"))
        case .messageSent:
            out.append(.message(seq: seq, incoming: false, name: it.mailName.isEmpty ? it.mailAddress : it.mailName, text: it.text, queued: false))
        case .modelSwitch, .handoff:
            if isModelSwitchItem(it) {
                out.append(.modelSwitch(ModelSwitchRow(seq: seq, from: it.fromSelection, to: it.toSelection, at: dateOf(it.createdAt, set: it.hasCreatedAt))))
            }
        case .workspace:
            let state: WorkspaceRow.State = it.status == "completed" ? .done : it.status == "running" ? .running : .failed
            out.append(.workspace(WorkspaceRow(seq: seq, state: state, step: it.workspace,
                                               failure: it.hasFailure ? it.failure.message : it.text,
                                               since: dateOf(it.createdAt, set: it.hasCreatedAt))))
        case .environmentMigration:
            if it.hasMigration {
                out.append(.migration(EnvironmentMigrationRow(seq: seq, itemID: it.itemID, info: it.migration)))
            }
        case .error where it.runID == setupFailed:
            break
        case .error:
            var e = ErrorEvent()
            e.message = it.text
            e.failure = it.hasFailure ? it.failure : runFailure(it.text)
            out.append(.error(seq: seq, error: e))
        default:
            break
        }
        // A run stopped on purpose ends with a line that says so.
        if run?.status == .interrupted, i == items.count - 1 || items[i + 1].runID != it.runID {
            var end = TurnCompleted()
            end.turn = run!.ordinal
            end.isError = true
            let actor: Hermesh_Session_V1_Actor? = (run!.hasInterruptedBy && run!.interruptedBy.kind != .unspecified) ? run!.interruptedBy : nil
            if run!.hasFailure {
                end.failure = run!.failure
            } else {
                end.failure.kind = .interrupted
                end.failure.message = run!.errorMessage
            }
            if end.failure.message.isEmpty, let actor {
                if actor.kind == .owner {
                    end.failure.message = "interrupted by owner"
                } else if !actor.id.isEmpty {
                    end.failure.message = "interrupted by \(actor.id)"
                }
            }
            let start = dateOf(run!.startedAt, set: run!.hasStartedAt)
            let done = dateOf(run!.completedAt, set: run!.hasCompletedAt)
            let took = done.flatMap { d in start.map { d.timeIntervalSince($0) } }
            out.append(.turnEnd(seq: seq + 1, end: end, took: took, interruptedBy: actor))
        }
    }
    return out
}

/// What the session's active run does now: runs a tool, thinks, writes its reply, waits quietly on the model, or works.
public enum SessionWork: Equatable, Sendable { case tool, thinking, replying, waiting, working }

public func sessionWork(_ proj: Hermesh_Session_V1_SessionProjection?) -> SessionWork {
    guard let proj, !proj.session.activeRunID.isEmpty else { return .working }
    let now = proj.items.filter { $0.runID == proj.session.activeRunID }
    let bgItemIDs = activeBackgroundItemIDs(of: proj)
    if now.contains(where: { $0.status == "running" && !bgItemIDs.contains($0.itemID) && [.toolCall, .commandExecution, .fileChange].contains($0.kind) && !isMetaProgressToolItem($0) }) { return .tool }
    if now.contains(where: { $0.kind == .reasoning && $0.streaming }) { return .thinking }
    if now.contains(where: { $0.kind == .assistantMessage && $0.streaming }) { return .replying }
    if now.contains(where: { $0.status == "running" && bgItemIDs.contains($0.itemID) && [.toolCall, .commandExecution, .fileChange].contains($0.kind) }) { return .tool }
    if proj.session.status == .running && proj.session.progress.hasQuietSince { return .waiting }
    return .working
}

/// Sub-phase when `sessionWork(proj) == .waiting`, disambiguating first-token wait, post-tool analysis, and post-reasoning content/tool-call generation.
public enum SessionWaitKind: Equatable, Sendable {
    case firstResponse
    case analyzingResults
    case generatingContent
}

public func sessionWaitKind(_ proj: Hermesh_Session_V1_SessionProjection?) -> SessionWaitKind {
    guard let proj, !proj.session.activeRunID.isEmpty else { return .firstResponse }
    let run = proj.session.activeRunID
    for it in proj.items.reversed() where it.runID == run {
        switch it.kind {
        case .reasoning, .assistantMessage, .proposedPlan:
            return .generatingContent
        case .toolCall, .commandExecution, .fileChange, .todoList, .runtimeRequest, .messageSent:
            return .analyzingResults
        default:
            continue
        }
    }
    if let activeRun = proj.runs.first(where: { $0.runID == run }), activeRun.author.kind == .system {
        return .analyzingResults
    }
    return .firstResponse
}

/// Live chain-of-thought text while the active run is thinking; `nil` once thinking ends or when withheld.
public func liveReasoningText(_ proj: Hermesh_Session_V1_SessionProjection?) -> String? {
    guard let proj,
          proj.session.status == .running,
          !proj.session.activeRunID.isEmpty,
          sessionWork(proj) == .thinking else { return nil }
    let run = proj.session.activeRunID
    for it in proj.items.reversed() where it.runID == run && it.kind == .reasoning && it.streaming {
        let trimmed = it.text.trimmingCharacters(in: .whitespacesAndNewlines)
        return trimmed.isEmpty ? nil : trimmed
    }
    return nil
}

/// The `seq` values of replies the agent is still streaming, so their rows sweep in as they grow.
public func sessionLiveReplies(_ proj: Hermesh_Session_V1_SessionProjection?) -> Set<UInt64> {
    guard let proj else { return [] }
    return Set(proj.items.filter { $0.kind == .assistantMessage && $0.streaming }.map(itemSeq))
}

public enum TodoStepStatus: String, Equatable, Sendable {
    case pending
    case inProgress = "in_progress"
    case completed
    case skipped
    case failed
}

public struct TodoStepView: Equatable, Sendable {
    public let text: String
    public let status: TodoStepStatus

    public init(text: String, status: TodoStepStatus) {
        self.text = text
        self.status = status
    }
}

public func normalizeTodoStepStatus(_ raw: String) -> TodoStepStatus {
    switch raw.trimmingCharacters(in: .whitespacesAndNewlines).lowercased() {
    case "completed", "complete", "done": .completed
    case "in_progress", "inprogress", "active", "running": .inProgress
    case "skipped", "cancelled", "canceled": .skipped
    case "failed", "error": .failed
    default: .pending
    }
}

private func currentTurnChainRunIDs(_ proj: Hermesh_Session_V1_SessionProjection) -> Set<String> {
    var out = Set<String>()
    let activeID = proj.session.activeRunID
    var idx: Int? = activeID.isEmpty ? nil : proj.runs.firstIndex(where: { $0.runID == activeID })
    if idx == nil {
        idx = proj.runs.lastIndex(where: { $0.status != .queued && $0.status != .rolledBack })
    }
    guard var i = idx else {
        if !activeID.isEmpty { out.insert(activeID) }
        return out
    }
    while i >= 0 {
        let r = proj.runs[i]
        out.insert(r.runID)
        if r.author.kind != .system { break }
        i -= 1
    }
    return out
}

private func isSessionChecklistLive(_ proj: Hermesh_Session_V1_SessionProjection) -> Bool {
    let s = proj.session
    switch s.status {
    case .preparing, .running, .waitingInput:
        return true
    case .idle:
        return s.activeBackgroundCount > 0 || activeBackgroundTasks(of: proj).contains(where: \.awaited)
    default:
        return false
    }
}

private func normalizeMetaProgressToolName(_ rawName: String) -> String {
    var norm = rawName.trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
    for pfx in ["run ", "call ", "tool: ", "tool "] where norm.hasPrefix(pfx) {
        norm = String(norm.dropFirst(pfx.count)).trimmingCharacters(in: .whitespacesAndNewlines)
        break
    }
    if let r = norm.range(of: "__", options: .backwards) {
        norm = String(norm[r.upperBound...])
    } else if let i = norm.lastIndex(of: "/") {
        norm = String(norm[norm.index(after: i)...])
    } else if let i = norm.lastIndex(of: ".") {
        norm = String(norm[norm.index(after: i)...])
    }
    for sfx in ["update_focus", "update_steps", "todowrite", "todo_write", "update_plan"] {
        if norm == sfx || (norm.hasPrefix("mcp_") && norm.hasSuffix("_\(sfx)")) { return sfx }
    }
    if ["todoread", "taskcreate", "taskupdate", "tasklist", "taskget"].contains(norm) { return norm }
    return ""
}

private func isMetaProgressToolItem(_ it: Hermesh_Session_V1_TurnItem) -> Bool {
    it.kind == .toolCall && it.command.isEmpty && !normalizeMetaProgressToolName(it.toolName).isEmpty
}

private func reduceChainProgress(_ proj: Hermesh_Session_V1_SessionProjection, chain: Set<String>) -> (steps: [TodoStepView], focus: String) {
    var steps: [TodoStepView] = []
    var focus = ""
    for it in proj.items where chain.contains(it.runID) {
        if it.kind == .todoList {
            if !it.todoSteps.isEmpty {
                let parsed: [TodoStepView] = it.todoSteps.compactMap { step in
                    let text = step.text.trimmingCharacters(in: .whitespacesAndNewlines)
                    guard !text.isEmpty else { return nil }
                    return TodoStepView(text: text, status: normalizeTodoStepStatus(step.status))
                }
                steps = parsed
                let allSettled = !parsed.isEmpty && parsed.allSatisfy { $0.status == .completed || $0.status == .skipped }
                focus = allSettled ? "" : it.text.trimmingCharacters(in: .whitespacesAndNewlines)
            } else {
                focus = it.text.trimmingCharacters(in: .whitespacesAndNewlines)
            }
            continue
        }
        guard it.kind == .toolCall, it.command.isEmpty else { continue }
        let meta = normalizeMetaProgressToolName(it.toolName)
        guard !meta.isEmpty,
              let data = it.input.data(using: .utf8),
              let obj = (try? JSONSerialization.jsonObject(with: data)) as? [String: Any] else { continue }
        if meta == "update_focus" {
            if let f = (obj["focus"] as? String)?.trimmingCharacters(in: .whitespacesAndNewlines), !f.isEmpty {
                focus = f
            }
            continue
        }
        let rawList = (obj["steps"] as? [[String: Any]])
            ?? (obj["todos"] as? [[String: Any]])
            ?? (obj["plan"] as? [[String: Any]])
            ?? (obj["items"] as? [[String: Any]])
        guard let rawList else { continue }
        var nextFocus = ((obj["focus"] as? String) ?? (obj["explanation"] as? String) ?? "")
            .trimmingCharacters(in: .whitespacesAndNewlines)
        var parsed: [TodoStepView] = []
        for rec in rawList {
            let candidates = [rec["title"], rec["content"], rec["step"], rec["text"]].compactMap { $0 as? String }
            guard let label = candidates.map({ $0.trimmingCharacters(in: .whitespacesAndNewlines) }).first(where: { !$0.isEmpty }) else {
                continue
            }
            let st = normalizeTodoStepStatus((rec["status"] as? String) ?? "")
            parsed.append(TodoStepView(text: label, status: st))
            if nextFocus.isEmpty, st == .inProgress,
               let af = (rec["activeForm"] as? String)?.trimmingCharacters(in: .whitespacesAndNewlines),
               !af.isEmpty {
                nextFocus = af
            }
        }
        steps = parsed
        let allSettled = !parsed.isEmpty && parsed.allSatisfy { $0.status == .completed || $0.status == .skipped }
        focus = allSettled ? "" : nextFocus
    }
    return (steps, focus)
}

/// Steps for the inline live checklist at the foot of the conversation while the session is working.
/// Automatically returns `[]` once the turn settles or all steps are completed/skipped.
public func activeTodoSteps(_ proj: Hermesh_Session_V1_SessionProjection?) -> [TodoStepView] {
    guard let proj, isSessionChecklistLive(proj) else { return [] }
    let chain = currentTurnChainRunIDs(proj)
    guard !chain.isEmpty else { return [] }
    let (steps, _) = reduceChainProgress(proj, chain: chain)
    if steps.isEmpty || steps.allSatisfy({ $0.status == .completed || $0.status == .skipped }) {
        return []
    }
    return steps
}

/// Where a step sits on the rail that steps running together share.
public enum TodoRailPosition: Equatable, Sendable {
    case first, middle, last
}

public struct IndexedTodoStep: Equatable, Sendable {
    public var index: Int
    public var text: String
    public var status: TodoStepStatus
    public var rail: TodoRailPosition?
    public init(index: Int, text: String, status: TodoStepStatus, rail: TodoRailPosition? = nil) {
        self.index = index
        self.text = text
        self.status = status
        self.rail = rail
    }
}

public struct TodoSpineWindow: Equatable, Sendable {
    public var total: Int
    public var stepNumber: Int
    public var hasFailed: Bool
    public var all: [IndexedTodoStep]
    public var active: [IndexedTodoStep]
    public var subFocus: String?
}

/// Computes the inline editorial spine view over an active checklist:
/// - Shows all steps in order without folding so completed progress stays visible.
/// - Highlights active (`in_progress` / `failed`, or fallback first `pending`) step(s).
/// - Puts two or more neighbouring `in_progress` steps on one rail: they run together.
/// - Deduplicates `workText` when it repeats an active step's title verbatim.
public func windowTodoSteps(_ steps: [TodoStepView], workText: String? = nil) -> TodoSpineWindow? {
    guard !steps.isEmpty else { return nil }
    var all = steps.enumerated().map { IndexedTodoStep(index: $0.offset, text: $0.element.text, status: $0.element.status) }
    var i = 0
    while i < all.count {
        var j = i
        while j < all.count, all[j].status == .inProgress { j += 1 }
        if j - i >= 2 {
            for k in i ..< j { all[k].rail = k == i ? .first : k == j - 1 ? .last : .middle }
        }
        i = max(j, i + 1)
    }
    var active = all.filter { $0.status == .inProgress || $0.status == .failed }
    if active.isEmpty, let fallback = all.first(where: { $0.status == .pending }) ?? all.last {
        active = [fallback]
    }
    let firstActive = active[0].index
    let w = workText?.trimmingCharacters(in: .whitespacesAndNewlines) ?? ""
    let subFocus = (!w.isEmpty && !active.contains { $0.text.trimmingCharacters(in: .whitespacesAndNewlines) == w }) ? w : nil

    return TodoSpineWindow(
        total: all.count,
        stepNumber: firstActive + 1,
        hasFailed: all.contains { $0.status == .failed },
        all: all,
        active: active,
        subFocus: subFocus
    )
}

/// Native live focus phrase for the bottom working line when the model is not actively streaming
/// thoughts or reply prose; `nil` falls back to the localized generic work label.
public func sessionFocusText(_ proj: Hermesh_Session_V1_SessionProjection?) -> String? {
    guard let proj,
          proj.session.status == .running,
          !proj.session.activeRunID.isEmpty else {
        return nil
    }
    let work = sessionWork(proj)
    if work == .thinking || work == .replying { return nil }

    let chain = currentTurnChainRunIDs(proj)
    let (_, focus) = reduceChainProgress(proj, chain: chain)
    let curTool = proj.session.progress.currentTool.trimmingCharacters(in: .whitespacesAndNewlines)

    if work == .waiting {
        return !curTool.isEmpty && curTool != focus ? curTool : nil
    }

    let bgItemIDs = activeBackgroundItemIDs(of: proj)
    let activeRunID = proj.session.activeRunID
    if let fgTool = proj.items.last(where: {
        $0.runID == activeRunID &&
        $0.status == "running" &&
        !bgItemIDs.contains($0.itemID) &&
        ($0.kind == .commandExecution || ($0.kind == .toolCall && !isMetaProgressToolItem($0))) &&
        !$0.text.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
    }) {
        return fgTool.text.trimmingCharacters(in: .whitespacesAndNewlines)
    }

    let awaitedBgs = activeBackgroundTasks(of: proj).filter { $0.awaited && $0.kind != .daemon }
    if let latest = awaitedBgs.last {
        let lbl = [latest.title, latest.command]
            .map { $0.trimmingCharacters(in: .whitespacesAndNewlines) }
            .first { !$0.isEmpty } ?? ""
        if !lbl.isEmpty {
            return awaitedBgs.count > 1 ? "\(lbl) (+\(awaitedBgs.count - 1))" : lbl
        }
    }

    if work == .working && !curTool.isEmpty && curTool != focus { return curTool }
    if !focus.isEmpty { return focus }
    if work == .working && !curTool.isEmpty { return curTool }

    return activeTodoSteps(proj).first(where: { $0.status == .inProgress })?.text
}

public enum TransientRetryKind: String, Equatable, Sendable {
    case network
    case rateLimit = "rate_limit"
    case server
    case generic
}

public struct TransientRetryInfo: Equatable, Sendable {
    public let kind: TransientRetryKind
    public let attempt: Int?

    public init(kind: TransientRetryKind, attempt: Int? = nil) {
        self.kind = kind
        self.attempt = attempt
    }
}

public let stepWaitTurnGap: TimeInterval = 15
public let stepWaitMinSeconds: TimeInterval = 30

/// Classifies a raw transient stderr/log retry hint into a structured cause and attempt count
/// so Desktop and iOS can render concise, locale-aware status copy instead of raw log lines.
public func parseTransientRetry(_ text: String?) -> TransientRetryInfo? {
    guard let raw = text?.trimmingCharacters(in: .whitespacesAndNewlines), !raw.isEmpty else {
        return nil
    }
    let transientPattern = #"\b(retrying|retry in|reconnecting|overloaded|no capacity|at capacity|over capacity|capacity exceeded|high traffic|server busy|service busy|rate[ _]limit|too many requests|429|503|529|temporarily unavailable|service is currently unavailable)\b"#
    guard raw.range(of: transientPattern, options: [.regularExpression, .caseInsensitive]) != nil else {
        return nil
    }

    var attempt: Int? = nil
    for pat in [#"\battempt\s+(\d+)\b"#, #"\breconnecting\.*\s*(\d+)\s*/\s*\d+"#, #"\((\d+)\s+of\s+\d+\)"#] {
        if let rx = try? NSRegularExpression(pattern: pat, options: [.caseInsensitive]),
           let m = rx.firstMatch(in: raw, range: NSRange(raw.startIndex..., in: raw)),
           let r = Range(m.range(at: 1), in: raw),
           let n = Int(raw[r]), n > 0 {
            attempt = n
            break
        }
    }

    let lower = raw.lowercased()
    let kind: TransientRetryKind
    if lower.range(of: #"\b(500|502|503|504|529)\b|overloaded|no capacity|at capacity|over capacity|capacity exceeded|high traffic|server busy|service busy|unavailable|bad gateway|gateway timeout|server error"#, options: .regularExpression) != nil {
        kind = .server
    } else if lower.range(of: #"\b429\b|rate[ _]limit|too many requests|quota|resource[ _]exhausted"#, options: .regularExpression) != nil {
        kind = .rateLimit
    } else if lower.range(of: #"\beof\b|connection|disconnect|reconnecting|reset|refused|timeout|timed out|network|tls|dns|stream|sending request|fetch failed|socket|post\s+"?https?:"#, options: .regularExpression) != nil {
        kind = .network
    } else {
        kind = .generic
    }
    return TransientRetryInfo(kind: kind, attempt: attempt)
}

/// Returns the current step's quiet wait duration (in seconds) when a multi-step turn has
/// already spent >=15s on earlier work and the current step itself has waited >=30s.
public func shouldShowStepWait(turnSince: Date?, quietSince: Date?, now: Date) -> TimeInterval? {
    guard let quietSince else { return nil }
    if let turnSince, quietSince.timeIntervalSince(turnSince) < stepWaitTurnGap {
        return nil
    }
    let secs = now.timeIntervalSince(quietSince)
    return secs >= stepWaitMinSeconds ? secs : nil
}

/// Why the session stopped, or why the machine rejected what was sent, until the next run starts.
public func sessionFailure(_ s: Session?) -> Failure? {
    guard let s else { return nil }
    if s.progress.hasLastFailure && s.progress.lastFailure.kind != .interrupted {
        return s.progress.lastFailure
    }
    if !s.error.isEmpty {
        return runFailure(s.error)
    }
    return nil
}

/// A runtime `USER_INPUT` request projected as `Question` for `QuestionPanel`.
public func sessionQuestion(_ req: Hermesh_Session_V1_RuntimeRequest) -> Question {
    var q = Question()
    q.questionID = req.requestID
    if req.hasCreatedAt { q.askedAt = req.createdAt }
    if req.hasExpiresAt { q.expiresAt = req.expiresAt }
    q.items = req.userInput.questions
    return q
}

/// How long a turn took: "42s", "3m 05s", "1h 12m".
public func durationText(_ seconds: Double) -> String {
    let s = max(0, Int(seconds.rounded()))
    if s < 60 { return String(localized: "\(s)s", bundle: .module) }
    let m = s / 60
    let seconds = String(format: "%02d", s % 60)
    if m < 60 { return String(localized: "\(m)m \(seconds)s", bundle: .module) }
    return String(localized: "\(m / 60)h \(m % 60)m", bundle: .module)
}

/// The turn was stopped on purpose (by the owner or the agent), not by a failure.
public func isInterruption(_ f: Failure?) -> Bool { f?.kind == .interrupted }

/// Who stopped an interrupted turn, as the machine recorded it: "owner" or an agent's client id.
public func interrupter(_ f: Failure?) -> String? {
    guard let f, isInterruption(f) else { return nil }
    for prefix in ["interrupted by ", "steered by "] {
        if f.message.hasPrefix(prefix) {
            return String(f.message.dropFirst(prefix.count))
        }
    }
    return nil
}

public enum InterrupterAttribution: Equatable, Sendable {
    case you
    case named(String)
    case unknown
}

/// Resolves who interrupted a turn, preferring structured `Run.interruptedBy` Actor metadata over legacy failure strings.
public func interruptAttribution(
    failure: Failure?,
    actor: Hermesh_Session_V1_Actor? = nil,
    myOwnerID: String = "",
    sharedOwnerName: String? = nil,
    clientName: (String) -> String? = { _ in nil },
    personName: (String, String) -> String? = { _, label in label.isEmpty ? nil : label }
) -> InterrupterAttribution {
    let structured = (actor != nil && actor?.kind != .unspecified) ? actor : nil
    let by: String? = if structured?.kind == .owner {
        "owner"
    } else if let id = structured?.id, !id.isEmpty {
        id
    } else {
        interrupter(failure)
    }
    if structured?.kind == .owner || (structured == nil && by == "owner") {
        if let sharedOwnerName {
            let owner = sharedOwnerName.trimmingCharacters(in: .whitespacesAndNewlines)
            let fallback = structured?.label.trimmingCharacters(in: .whitespacesAndNewlines) ?? ""
            let name = owner.isEmpty ? fallback : owner
            return name.isEmpty ? .unknown : .named(name)
        }
        return .you
    }
    if let by, !by.isEmpty, !myOwnerID.isEmpty, by == myOwnerID {
        return .you
    }
    if structured?.kind == .her {
        let label = structured?.label.trimmingCharacters(in: .whitespacesAndNewlines) ?? ""
        return .named(label.isEmpty ? "Her" : label)
    }
    if let by, !by.isEmpty, let cName = clientName(by)?.trimmingCharacters(in: .whitespacesAndNewlines), !cName.isEmpty {
        return .named(cName)
    }
    if structured?.kind == .externalAgent,
       let label = structured?.label.trimmingCharacters(in: .whitespacesAndNewlines), !label.isEmpty {
        return .named(label)
    }
    let rawLabel = structured?.label.trimmingCharacters(in: .whitespacesAndNewlines) ?? ""
    if let by, !by.isEmpty, let pName = personName(by, rawLabel)?.trimmingCharacters(in: .whitespacesAndNewlines), !pName.isEmpty {
        return .named(pName)
    }
    if !rawLabel.isEmpty {
        return .named(rawLabel)
    }
    return .unknown
}

/// How a question was settled. name: who answered, by the id the machine recorded (the owner is "You").
public func resolutionTitle(_ r: QuestionResolved, name: (String) -> String = { $0 }) -> String {
    let you = r.by == "owner"
    switch r.resolution {
    case .answered:
        let answers = r.answers.map { a in
            let cleaned = a.selected.map { parseOptionLabel($0).text }
            let trimmed = a.text.trimmingCharacters(in: .whitespacesAndNewlines)
            return (cleaned + (trimmed.isEmpty ? [] : [trimmed])).joined(separator: ", ")
        }
        .filter { !$0.isEmpty }
        .joined(separator: String(localized: "; ", bundle: .module, comment: "Separates the answers to a question's items"))
        return you ? String(localized: "You answered: \(answers)", bundle: .module) : String(localized: "\(name(r.by)) answered: \(answers)", bundle: .module)
    case .declined:
        return you ? String(localized: "You chose not to answer", bundle: .module) : String(localized: "\(name(r.by)) chose not to answer", bundle: .module)
    case .timedOut: return String(localized: "No one answered; the agent went on by itself", bundle: .module)
    default: return String(localized: "The question was withdrawn", bundle: .module)
    }
}

// MARK: Steps

/// A conversation row, with consecutive tool calls gathered into one group.
public enum Step: Identifiable, Equatable {
    case item(TranscriptItem)
    case tools(seq: UInt64, calls: [ToolItem])

    public var id: UInt64 {
        switch self {
        case .item(let i): i.seq
        case .tools(let seq, _): seq
        }
    }
}

public func groupSteps(_ items: [TranscriptItem]) -> [Step] {
    var out: [Step] = []
    for it in items {
        if case .tool(let t) = it {
            if case .tools(let seq, var calls)? = out.last {
                calls.append(t)
                out[out.count - 1] = .tools(seq: seq, calls: calls)
            } else {
                out.append(.tools(seq: t.seq, calls: [t]))
            }
        } else {
            out.append(.item(it))
        }
    }
    return out
}

/// Each finished turn's full agent output, keyed by the seq of its last agent step: a turn that writes several
/// times across tool calls is one reply, which ends there and copies as one. running: the last turn goes on.
public func turnReplies(_ steps: [Step], running: Bool) -> [UInt64: String] {
    var out: [UInt64: String] = [:]
    var last: UInt64?
    var parts: [String] = []
    func flush() {
        if let seq = last { out[seq] = parts.joined(separator: "\n\n") }
        last = nil
        parts.removeAll(keepingCapacity: true)
    }
    for step in steps {
        guard case .item(let it) = step else { continue }
        switch it {
        case .agent(let seq, let text, _):
            last = seq
            if !text.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
                parts.append(trimBlankLines(text))
            }
        case .turn, .turnEnd:
            flush()
        default:
            break
        }
    }
    if !running { flush() }
    return out
}

private func trimBlankLines(_ s: String) -> String {
    var sub = s[...]
    while sub.first == "\n" { sub = sub.dropFirst() }
    while sub.last == "\n" { sub = sub.dropLast() }
    return String(sub)
}

private enum VerbKind: String {
    case read, search, edit, shell, network, mcp, other, deny
}

private func verbKind(_ c: ToolCall) -> VerbKind {
    if c.decision == "deny" { return .deny }
    return VerbKind(rawValue: c.kind).flatMap { $0 == .other || $0 == .deny ? nil : $0 } ?? .other
}

/// The verb for a call: "Edited", "Editing"; a denied call is "Denied".
public func toolVerb(_ c: ToolCall, running: Bool) -> String {
    switch verbKind(c) {
    case .read: running ? String(localized: "Reading", bundle: .module) : String(localized: "Read", bundle: .module)
    case .search: running ? String(localized: "Searching", bundle: .module) : String(localized: "Searched", bundle: .module)
    case .edit: running ? String(localized: "Editing", bundle: .module) : String(localized: "Edited", bundle: .module)
    case .shell: running ? String(localized: "verb.running", defaultValue: "Running", bundle: .module, comment: "A command being run (the status “Running” is another word in some languages)") : String(localized: "Ran", bundle: .module)
    case .network: running ? String(localized: "Fetching", bundle: .module) : String(localized: "Fetched", bundle: .module)
    case .mcp: running ? String(localized: "Calling", bundle: .module) : String(localized: "Called", bundle: .module)
    case .other: running ? String(localized: "Using", bundle: .module) : String(localized: "Used", bundle: .module)
    case .deny: String(localized: "Denied", bundle: .module)
    }
}

private let toolWords: Set<String> = ["read", "write", "edit", "multiedit", "bash", "grep", "glob", "search", "fetch", "webfetch", "websearch", "ls", "list", "view", "create"]

/// What a call acted on, without the agent's own tool name in front.
public func toolObject(_ c: ToolCall) -> String {
    let s = c.summary.trimmingCharacters(in: .whitespacesAndNewlines)
    if s.isEmpty { return c.name }
    if let m = s.firstMatch(of: #/^([A-Za-z][\w-]*)\s+([\s\S]+)$/#) {
        let w = String(m.output.1).lowercased()
        if w == c.name.lowercased() || toolWords.contains(w) { return String(m.output.2) }
    }
    return s
}

private func countText(_ k: VerbKind, _ n: Int) -> String {
    switch k {
    case .read: n == 1 ? String(localized: "Read 1 file", bundle: .module) : String(localized: "Read \(n) files", bundle: .module)
    case .search: n == 1 ? String(localized: "Searched once", bundle: .module) : String(localized: "Searched \(n) times", bundle: .module)
    case .edit: n == 1 ? String(localized: "Edited 1 file", bundle: .module) : String(localized: "Edited \(n) files", bundle: .module)
    case .shell: n == 1 ? String(localized: "Ran 1 command", bundle: .module) : String(localized: "Ran \(n) commands", bundle: .module)
    case .network: n == 1 ? String(localized: "Fetched 1 page", bundle: .module) : String(localized: "Fetched \(n) pages", bundle: .module)
    case .mcp: n == 1 ? String(localized: "Called 1 tool", bundle: .module) : String(localized: "Called \(n) tools", bundle: .module)
    case .other: n == 1 ? String(localized: "Used 1 tool", bundle: .module) : String(localized: "Used \(n) tools", bundle: .module)
    case .deny: n == 1 ? String(localized: "Denied 1 action", bundle: .module) : String(localized: "Denied \(n) actions", bundle: .module)
    }
}

/// A group's line: "Read 3 files · Ran 2 commands", in the order the kinds first appear.
public func stepSummary(_ calls: [ToolItem]) -> String {
    var order: [VerbKind] = []
    var counts: [VerbKind: Int] = [:]
    for c in calls {
        let k = verbKind(c.call)
        if counts[k] == nil { order.append(k) }
        counts[k, default: 0] += 1
    }
    return order.map { countText($0, counts[$0]!) }.joined(separator: String(localized: " · ", bundle: .module, comment: "Separates the parts of a step's summary"))
}

/// A turn's time line, shown only for the first turn and after a pause of half an hour.
public func turnTimeLine(_ at: Date, previous: Date?, now: Date, calendar: Calendar = .current) -> String? {
    if let previous, at.timeIntervalSince(previous) < 30 * 60 { return nil }
    let day = calendar.isDate(at, inSameDayAs: now) ? String(localized: "Today", bundle: .module)
        : isYesterday(at, now: now, calendar: calendar) ? String(localized: "Yesterday", bundle: .module)
        : withinWeek(at, now: now, calendar: calendar) ? weekdayName(at) : monthDay(at)
    return "\(day) \(hourMinute(at, calendar: calendar))"
}
