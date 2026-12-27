import HermeshProto
import HermeshSessions
import ImageIO
import QuickLook
import SwiftUI
import UIKit

// Shared conversation row, ending, scroll-follow, toolbar, and failure components used by
// SessionPage and Her sub-agent records (ProgressPage).

/// The archived note at the top of a conversation, with Unarchive for its owner.
struct ArchivedNote: View {
    @Environment(AppModel.self) private var model
    let session: Session
    /// Who shares the session with this owner, when it is another's: only they unarchive it.
    var sharer: String? = nil

    /// What was not committed, and whether the worktree stays, once the cleanup has told.
    private var note: String {
        let ws = session.workspaceStrategy
        var parts = [String(localized: "Archived: read-only.")]
        if ws.mode == .worktree, !ws.archiveCleanupPending {
            if ws.archivedUncommittedFiles > 0 { parts.append(String(localized: "\(Int(ws.archivedUncommittedFiles)) files were not committed; unarchive to restore them.")) }
            if ws.worktreeKept {
                parts.append(String(localized: "Local files kept."))
            } else if ws.archivedUncommittedFiles == 0 {
                parts.append(String(localized: "All code is on the branch."))
            }
        }
        return joinSentences(parts)
    }

    var body: some View {
        HStack(spacing: 8) {
            Image(systemName: "archivebox")
            if let sharer {
                Text("\(sharer) archived this session. It’s read-only.")
                    .frame(maxWidth: .infinity, alignment: .leading)
            } else {
                Text(note).frame(maxWidth: .infinity, alignment: .leading)
            }
            if sharer == nil {
                Button("Unarchive") { Task { await model.setArchived(session, false) } }
                    .foregroundStyle(.tint)
            }
        }
        .font(.footnote).foregroundStyle(.secondary)
        .padding(.horizontal, 12).padding(.vertical, 8)
        .background(Palette.fill, in: RoundedRectangle(cornerRadius: 10, style: .continuous))
        .padding(.bottom, 3)
        .accessibilityIdentifier("archived-note")
    }
}

/// When the turn before step i started, for the time lines.
func previousTurn(_ steps: [Step], before i: Int) -> Date? {
    for s in steps[..<i].reversed() {
        if case .item(.turn(_, _, let at, _)) = s { return at }
    }
    return nil
}

struct PromptTurnActions {
    var rewind: (Int, String, [Hermesh_Session_V1_AttachmentRef]) -> Void
    var fork: (Int, String, [Hermesh_Session_V1_AttachmentRef]) -> Void
}

extension EnvironmentValues {
    @Entry var openBackgroundTasks: ((String) -> Void)?
    @Entry var promptTurnActions: PromptTurnActions?
    /// How the session's messages are selected in and quoted (docs/message-select-reply.md); nil where they aren't.
    @Entry var sessionQuoting: SessionQuoting?
}

/// What the session's page lets its messages do with words selected in them (docs/message-select-reply.md): Reply and
/// 标记 where its machine takes quotes (`canQuote`), Copy everywhere; the words each message has marked, and a quote's
/// words brought into view. One object for the page's life, so a row reads it again only when what it shows changes.
@Observable final class SessionQuoting {
    /// The agent, as quotes name it: Claude Code, Codex, …
    var name = ""
    var canQuote = false
    /// Words marked in each message, by its row's seq.
    var marks: [UInt64: [String]] = [:]
    /// A quote's words brought into view, in the message of this row's seq.
    var flash: SessionQuoteFlash?
    /// A row's turn item, by the row's seq (transcriptItemSeq).
    @ObservationIgnored var itemID: (UInt64) -> String? = { _ in nil }
    @ObservationIgnored var reply: (QuoteDraft) -> Void = { _ in }
    @ObservationIgnored var mark: (QuoteDraft) -> Void = { _ in }
    /// Words may be asked about in the session's side chat (docs/side-chat.md §10), and what asks.
    var canAskAside = false
    @ObservationIgnored var aside: (QuoteDraft) -> Void = { _ in }
    /// These are a side chat's own messages: an answer, or a question of the owner's, may be taken to the main chat.
    @ObservationIgnored var sideChat = false
    @ObservationIgnored var bring: (_ row: UInt64, _ own: Bool, _ text: String) -> Void = { _, _, _ in }
    /// Brings the message a sent quote quotes into view, its words marked a moment.
    @ObservationIgnored var show: (QuoteDraft) -> Void = { _ in }
}

struct SessionQuoteFlash: Equatable {
    let seq: UInt64
    let text: String
}

/// One row of the conversation, as on the Mac: the owner on the right in a
/// blue bubble, the agent's words across the page, its tool calls as quiet
/// grey lines folded until opened.
struct StepView: View, Equatable {
    @Environment(AppModel.self) private var model
    @Environment(\.openBackgroundTasks) private var openBackgroundTasks
    @Environment(\.promptTurnActions) private var promptTurnActions
    @Environment(\.sessionQuoting) private var quoting
    let step: Step
    let session: Session
    let previousTurn: Date?
    var live = false
    var copyText: String?
    var replyEnd = false
    var checkpoint: Hermesh_Session_V1_Checkpoint?
    /// A message a person the session is shared with wrote, or its owner's in a session shared with this one (§3.4).
    var byline: MessageByline?

    /// The same row while its step is, and what it reads of the session: the session itself is another value at
    /// every event (its last event's number), and every row was drawn again at each word that streamed in.
    nonisolated static func == (a: StepView, b: StepView) -> Bool {
        let (s, t) = (a.session, b.session)
        return a.step == b.step && a.previousTurn == b.previousTurn && a.live == b.live && a.copyText == b.copyText
            && a.replyEnd == b.replyEnd && a.checkpoint == b.checkpoint && a.byline == b.byline
            && s.sessionID == t.sessionID && s.machineID == t.machineID && s.status == t.status && s.createdBy == t.createdBy
            && s.offlineQueued == t.offlineQueued && s.isHerConversation == t.isHerConversation
            && s.progress.hasLastFailure == t.progress.hasLastFailure && s.progress.lastFailure == t.progress.lastFailure
    }

    var body: some View {
        switch step {
        case .tools(_, let calls):
            if calls.count == 1 {
                ToolRow(item: calls[0], sessionID: session.sessionID)
            } else {
                ToolGroup(calls: calls, sessionID: session.sessionID)
            }
        case .item(let item):
            row(item)
        }
    }

    /// Who sent a prompt when it isn't the owner: Her, or another of the owner's agents.
    private func sender(_ clientID: String) -> PromptSender? {
        clientID == "owner" ? nil : PromptSender(name: model.senderName(clientID), client: model.clients.first { $0.clientID == clientID })
    }

    @ViewBuilder private func row(_ item: TranscriptItem) -> some View {
        switch item {
        case .turn(_, _, let at, let wakeReason):
            // A time line before a turn, only for the first one and after a pause; isolated into TurnTimeLine so StepView
            // does not read model.now directly on every clock tick.
            if let at, turnTimeLine(at, previous: previousTurn, now: at) != nil {
                TurnTimeLine(at: at, previousTurn: previousTurn)
            }
            if !wakeReason.isEmpty {
                Button {
                    openBackgroundTasks?(wakeReason)
                } label: {
                    HStack(spacing: 6) {
                        Text(String(localized: "\(wakeReason) finished")).lineLimit(1)
                        Caret(open: false)
                    }
                    .font(.subheadline).foregroundStyle(.secondary)
                    .contentShape(Rectangle())
                }
                .buttonStyle(.plain)
                .accessibilityIdentifier("thread-wake-line")
            }
        case .user(_, let text, let at, let asker, let attachments, let steered, _, let turn, let quotes):
            // Who asked for the turn speaks on the right: the owner in the blue bubble, with nothing over it; another
            // of the owner's agents (Her, a granted one) in a quiet bubble with its face on the corner. Each turn says
            // its own: a session Her started can hold the owner's words too.
            // Queued on this iPhone while its machine is offline: faded, and said under it, with Discard.
            let note: PromptNote? = if session.offlineQueued {
                PromptNote(kind: .waiting(machine: model.machineName(session.machineID)) {
                    Task { _ = await model.delete(session) }
                })
            } else if steered {
                PromptNote(kind: .steered)
            } else {
                nil
            }
            let turnActions: PromptTurnActions? = (!steered && turn > 0 && !session.offlineQueued && session.status != .archived && !session.isHerConversation)
                ? promptTurnActions
                : nil
            VStack(alignment: .trailing, spacing: 4) {
                if let byline, !byline.text.isEmpty {
                    HStack(spacing: 5) {
                        if let person = byline.person { PersonAvatar(person: person, size: 16) }
                        Text(verbatim: byline.text).lineLimit(1)
                    }
                    .font(.caption).foregroundStyle(.secondary)
                    .frame(maxWidth: .infinity, alignment: .trailing)
                    .accessibilityIdentifier("message-byline")
                }
                // A person's words are theirs, not an agent's: no agent header on them; other humans still use the quiet bubble.
                PromptBubble(text: text, sent: at, from: byline != nil ? nil : sender(asker.isEmpty ? session.createdBy : asker),
                             quiet: byline != nil && !byline!.text.isEmpty,
                             attachments: attachments, sessionID: session.sessionID, machineID: session.machineID,
                             faded: session.offlineQueued,
                             note: note, turn: turn, turnActions: turnActions, seq: item.seq, quotes: quotes) { EmptyView() }
            }
        case .workspace(let row):
            WorkspaceLine(row: row)
        case .modelSwitch(let row):
            ModelSwitchLine(row: row, machineID: session.machineID)
        case .migration(let row):
            EnvironmentMigrationDivider(row: row, sessionID: session.sessionID)
        case .agent(let seq, let text, let runID):
            let settled = replyEnd && !live && !session.isHerConversation
            let changedPaths = settled ? checkpoint.map { $0.files.filter { $0.status != "D" }.map(\.path) } : nil
            let deliverables = settled ? scanReplyDeliverables(text, changedPaths: changedPaths) : []
            let hasExtraRows = settled && !deliverables.isEmpty
            VStack(alignment: .leading, spacing: hasExtraRows ? 6 : 2) {
                AgentWords(seq: seq, text: text, live: live)
                if settled, !deliverables.isEmpty {
                    ReplyDeliverablesStack(
                        sessionID: session.sessionID,
                        machineID: session.machineID,
                        runID: runID,
                        items: deliverables,
                        changedPaths: changedPaths
                    )
                }
                if let copyText, !copyText.isEmpty, !live {
                    HStack(spacing: 6) {
                        ReplyCopyButton(text: copyText)
                        if let quoting, quoting.sideChat {
                            Button { quoting.bring(seq, false, copyText) } label: {
                                Label("Take to Main Chat", systemImage: "arrowshape.turn.up.left")
                                    .font(.footnote).foregroundStyle(.secondary)
                                    .frame(minHeight: 34).contentShape(.rect)
                            }
                            .buttonStyle(.plain)
                            .accessibilityIdentifier("side-bring")
                        }
                    }
                }
            }
            .environment(\.filesRun, runID)
            .padding(.bottom, copyText != nil && !live ? 2 : 8)
        case .message(_, let incoming, let name, let text, let queued):
            VStack(alignment: .leading, spacing: 4) {
                HStack(spacing: 6) {
                    Image(systemName: "envelope").foregroundStyle(.secondary)
                    Text(incoming ? String(localized: "Message from \(name)") : String(localized: "Message to \(name)")).fontWeight(.semibold)
                    if queued {
                        Spacer(minLength: 8)
                        Text("Queued for next turn").foregroundStyle(.secondary)
                    }
                }
                .font(.caption)
                MarkdownText(text: text, style: .small, selecting: MessageSelecting(message: [.copy(text)]))
            }
            .padding(.horizontal, 12).padding(.vertical, 10)
            .frame(maxWidth: .infinity, alignment: .leading)
            .background(Palette.fill, in: RoundedRectangle(cornerRadius: 12, style: .continuous))
        case .question(_, let q, let r):
            if let r {
                SettledQuestionCard(question: q, resolution: r)
            }
        case .planReview(_, let title, let approved, let by):
            SettledPlanReviewCard(title: title, approved: approved, by: by)
        case .turnEnd(_, let end, _, let interruptedBy):
            if end.isError, isInterruption(end.hasFailure ? end.failure : nil) {
                interruptNote(end.failure, actor: interruptedBy)
            } else if end.isError, !(session.isFailed && sameFailure(session.progress.lastFailure, end.failure)) {
                FailLine(title: String(localized: "Turn \(end.turn) failed: \(failureTitle(end.failure.kind, failure: end.failure))"), message: end.failure.message)
            }
        case .error(_, let e):
            if e.hasFailure, isInterruption(e.failure) {
                interruptNote(e.failure)
            } else if !(session.isFailed && e.hasFailure && sameFailure(session.progress.lastFailure, e.failure)) {
                FailLine(title: e.hasFailure ? String(localized: "Failed: \(failureTitle(e.failure.kind, failure: e.failure))") : String(localized: "Failed"), message: e.message)
            }
        case .tool:
            EmptyView()
        }
    }

    /// A turn stopped on purpose: by you, by one of your agents, or by Hermesh. That it can go on, the box under it shows.
    private func interruptNote(_ f: Failure, actor: Hermesh_Session_V1_Actor? = nil) -> some View {
        let shared = model.sharedSession(session.sessionID)
        let attribution = interruptAttribution(
            failure: f,
            actor: actor,
            myOwnerID: model.status.ownerID,
            sharedOwnerName: shared.map { personName($0.sharer) },
            clientName: { id in model.clients.first { $0.clientID == id }.map { AgentLogo.name($0.label) } },
            personName: { id, label in
                let name = model.person(id, label: label).name
                return name.isEmpty ? nil : name
            }
        )
        let text = switch attribution {
        case .you: String(localized: "You interrupted this turn")
        case .named(let name): String(localized: "\(name) interrupted this turn")
        case .unknown: String(localized: "This turn was interrupted")
        }
        return TurnNote(text: text)
    }
}

/// Settled question record: in-stream secondary question prompt over a compact checked option pill
/// with a calm inline Recommended badge and no outer wrapper box.
struct SettledQuestionCard: View {
    @Environment(AppModel.self) private var model
    let question: Question
    let resolution: QuestionResolved

    var body: some View {
        let nameOf: (String) -> String = { AgentLogo.name(model.clientLabel($0)) }
        let rows = settledQuestionRows(question, resolution: resolution, name: nameOf)
        let byOther: String? = (resolution.by.isEmpty || resolution.by == "owner") ? nil : nameOf(resolution.by)

        VStack(alignment: .leading, spacing: 11) {
            if let byOther, resolution.resolution == .answered {
                Text("\(byOther) answered")
                    .font(.caption)
                    .foregroundStyle(.secondary)
            }
            ForEach(Array(rows.enumerated()), id: \.offset) { _, row in
                VStack(alignment: .leading, spacing: 5) {
                    if !row.prompt.isEmpty {
                        Text(verbatim: row.prompt)
                            .font(.footnote)
                            .foregroundStyle(.secondary)
                            .lineSpacing(2)
                            .fixedSize(horizontal: false, vertical: true)
                    }
                    if row.status == .answered && !row.choices.isEmpty {
                        answeredChoicesBox(row.choices)
                    } else if !row.statusText.isEmpty {
                        mutedAnswerBox(status: row.status, statusText: row.statusText)
                    }
                }
            }
        }
        .frame(maxWidth: .infinity, alignment: .leading)
        .accessibilityElement(children: .contain)
        .accessibilityIdentifier("settled-question")
    }

    @ViewBuilder private func answeredChoicesBox(_ choices: [ParsedOptionLabel]) -> some View {
        let multi = choices.count > 1
        VStack(alignment: .leading, spacing: 0) {
            ForEach(Array(choices.enumerated()), id: \.offset) { idx, choice in
                if idx > 0 {
                    Rectangle().fill(Palette.separator).frame(height: 0.5)
                }
                HStack(alignment: .top, spacing: 8) {
                    answerMark(.answered)
                        .padding(.top, 2)
                    choiceText(choice)
                        .foregroundStyle(.primary)
                        .lineSpacing(2.5)
                        .multilineTextAlignment(.leading)
                        .fixedSize(horizontal: false, vertical: true)
                        .frame(maxWidth: multi ? .infinity : nil, alignment: .leading)
                }
                .padding(.leading, 10).padding(.trailing, 12).padding(.vertical, 7)
            }
        }
        .background(Palette.settledAnswer, in: RoundedRectangle(cornerRadius: 9, style: .continuous))
        .overlay(RoundedRectangle(cornerRadius: 9, style: .continuous).strokeBorder(Palette.settledAnswerBorder, lineWidth: 0.5))
        .shadow(color: Palette.settledAnswerShadow, radius: 1.5, x: 0, y: 0.5)
    }

    @ViewBuilder private func mutedAnswerBox(status: SettledQuestionRow.StatusKind, statusText: String) -> some View {
        HStack(alignment: .top, spacing: 8) {
            answerMark(status)
                .padding(.top, 1)
            Text(verbatim: statusText)
                .font(.footnote)
                .foregroundStyle(.secondary)
                .lineSpacing(2.5)
                .multilineTextAlignment(.leading)
                .fixedSize(horizontal: false, vertical: true)
        }
        .padding(.leading, 10).padding(.trailing, 12).padding(.vertical, 7)
        .overlay(RoundedRectangle(cornerRadius: 9, style: .continuous).strokeBorder(Palette.separator, lineWidth: 0.5))
    }

    @ViewBuilder private func answerMark(_ status: SettledQuestionRow.StatusKind) -> some View {
        switch status {
        case .answered:
            Image(systemName: "checkmark")
                .font(.system(size: 9, weight: .bold))
                .foregroundStyle(.secondary)
                .frame(width: 15, height: 15)
                .background(Palette.fill2, in: .circle)
        case .timedOut:
            Image(systemName: "clock")
                .font(.system(size: 9.5, weight: .semibold))
                .foregroundStyle(.orange)
                .frame(width: 15, height: 15)
                .background(Color.orange.opacity(0.15), in: .circle)
        default:
            Image(systemName: "minus")
                .font(.system(size: 9.5, weight: .semibold))
                .foregroundStyle(.secondary)
                .frame(width: 15, height: 15)
                .background(Palette.fill2, in: .circle)
        }
    }

    @ViewBuilder private func choiceText(_ choice: ParsedOptionLabel) -> some View {
        let baseFont: Font = .subheadline
        let label = Text(verbatim: choice.text).font(baseFont)
        if choice.recommended {
            let badgeFont: Font = .caption2.weight(.medium)
            let space = Text(verbatim: " ").font(baseFont)
            let badge = Text(verbatim: "\u{00A0}\(String(localized: "Recommended"))\u{00A0}")
                .font(badgeFont)
                .foregroundStyle(.secondary)
                .baselineOffset(0.5)
                .customAttribute(RecommendedBadgeAttribute(selected: false))
            Text("\(label)\(space)\(badge)")
                .textRenderer(RecommendedTextRenderer(accent: .secondary))
        } else {
            label
        }
    }
}

/// Who sent work in when it isn't the owner: Her, or another of the owner's agents (its grant, when still known).
struct PromptSender {
    let name: String
    let client: Client?
}

private struct TurnTimeLine: View {
    @Environment(AppModel.self) private var model
    let at: Date
    let previousTurn: Date?

    var body: some View {
        if let line = turnTimeLine(at, previous: previousTurn, now: model.now) {
            Text(line).font(.caption).foregroundStyle(.tertiary).frame(maxWidth: .infinity)
                .padding(.top, 8)
                .accessibilityIdentifier("turn-time-line")
        }
    }
}

/// Minimalist hairline divider shown between records when a session switches models or providers.
private struct ModelSwitchLine: View {
    @Environment(AppModel.self) private var model
    let row: ModelSwitchRow
    let machineID: String

    var body: some View {
        let agents = model.machines.first { $0.machineID == machineID }?.status.agents ?? []
        let cross = row.from.instanceID != row.to.instanceID
        let fromLabel = switchEndpointLabel(row.from, crossProvider: cross, agents: agents)
        let toLabel = switchEndpointLabel(row.to, crossProvider: cross, agents: agents)
        HStack(spacing: 10) {
            Rectangle().fill(Palette.separator).frame(height: 0.5)
            HStack(spacing: 5) {
                if !row.from.instanceID.isEmpty {
                    AgentLogo(id: row.from.instanceID, size: 13.5)
                }
                Text(verbatim: fromLabel)
                    .foregroundStyle(.secondary)
                    .lineLimit(1)
                Image(systemName: "arrow.right")
                    .font(.system(size: 10, weight: .semibold))
                    .foregroundStyle(.tertiary)
                if cross && !row.to.instanceID.isEmpty {
                    AgentLogo(id: row.to.instanceID, size: 13.5)
                }
                Text(verbatim: toLabel)
                    .fontWeight(.medium)
                    .foregroundStyle(.primary)
                    .lineLimit(1)
            }
            .font(.caption)
            .layoutPriority(1)
            Rectangle().fill(Palette.separator).frame(height: 0.5)
        }
        .padding(.vertical, 4)
        .accessibilityElement(children: .combine)
        .accessibilityLabel(String(localized: "Switched from \(fromLabel) to \(toLabel)"))
        .accessibilityIdentifier("model-switch-line")
    }
}

/// Keeps decoded user-message attachment thumbnails and preview files on the main actor so a photo just sent in the
/// composer shows in the bubble at 0 ms with no flash, and attachments from earlier or remote turns load once by sha256.
@MainActor @Observable final class SessionAttachmentStore {
    static let shared = SessionAttachmentStore()

    private let maxEntries = 32
    private(set) var pictures: [String: UIImage?] = [:]
    @ObservationIgnored private var order: [String] = []
    @ObservationIgnored private var inFlight: Set<String> = []

    private init() {
        NotificationCenter.default.addObserver(forName: UIApplication.didReceiveMemoryWarningNotification, object: nil, queue: .main) { [weak self] _ in
            MainActor.assumeIsolated {
                self?.pictures.removeAll()
                self?.order.removeAll()
            }
        }
    }

    private nonisolated static func downsampleThumbnail(_ data: Data, maxPixelSize: Int = 320) -> UIImage? {
        guard !data.isEmpty,
              let src = CGImageSourceCreateWithData(data as CFData, [kCGImageSourceShouldCache: false] as CFDictionary)
        else { return nil }
        let opts: [CFString: Any] = [
            kCGImageSourceCreateThumbnailFromImageAlways: true,
            kCGImageSourceCreateThumbnailWithTransform: true,
            kCGImageSourceShouldCacheImmediately: true,
            kCGImageSourceThumbnailMaxPixelSize: maxPixelSize,
        ]
        if let cg = CGImageSourceCreateThumbnailAtIndex(src, 0, opts as CFDictionary) {
            return UIImage(cgImage: cg)
        }
        return UIImage(data: data)
    }

    func keep(sha256: String, name: String, data: Data, picture: UIImage?) {
        guard !sha256.isEmpty else { return }
        if let img = Self.downsampleThumbnail(data) ?? picture {
            store(sha256: sha256, picture: img)
        }
        _ = try? writeTemp(sha256: sha256, name: name, data: data)
    }

    func loadPicture(api: AppAPI?, sessionID: String, machineID: String, ref: Hermesh_Session_V1_AttachmentRef) async {
        let sha = ref.blobSha256
        guard !sha.isEmpty, pictures[sha] == nil, !inFlight.contains(sha), let api else { return }
        inFlight.insert(sha)
        defer { inFlight.remove(sha) }
        do {
            let data = try await api.downloadBlob(sessionID, sha256: sha, machineID: machineID)
            _ = try? writeTemp(sha256: sha, name: ref.name, data: data)
            let thumb = await Task.detached(priority: .userInitiated) {
                Self.downsampleThumbnail(data)
            }.value
            store(sha256: sha, picture: thumb)
        } catch {
            store(sha256: sha, picture: nil)
        }
    }

    func previewURL(api: AppAPI?, sessionID: String, machineID: String, ref: Hermesh_Session_V1_AttachmentRef) async -> URL? {
        let sha = ref.blobSha256
        guard !sha.isEmpty else { return nil }
        let existing = tempURL(sha256: sha, name: ref.name)
        if FileManager.default.fileExists(atPath: existing.path) { return existing }
        guard let api, let data = try? await api.downloadBlob(sessionID, sha256: sha, machineID: machineID) else { return nil }
        return try? writeTemp(sha256: sha, name: ref.name, data: data)
    }

    /// An attachment's bytes: kept on this iPhone when it was sent from here or opened before, else downloaded once.
    func data(api: AppAPI, sessionID: String, machineID: String, ref: Hermesh_Session_V1_AttachmentRef) async throws -> Data {
        if let kept = try? Data(contentsOf: tempURL(sha256: ref.blobSha256, name: ref.name)) { return kept }
        let data = try await api.downloadBlob(sessionID, sha256: ref.blobSha256, machineID: machineID)
        _ = try? writeTemp(sha256: ref.blobSha256, name: ref.name, data: data)
        return data
    }

    private func store(sha256: String, picture: UIImage?) {
        pictures.updateValue(picture, forKey: sha256)
        order.removeAll { $0 == sha256 }
        order.append(sha256)
        while order.count > maxEntries {
            let old = order.removeFirst()
            pictures.removeValue(forKey: old)
        }
    }

    private func tempURL(sha256: String, name: String) -> URL {
        let base = fileBaseName(name)
        let safe = base.isEmpty ? "attachment" : base
        return FileManager.default.temporaryDirectory
            .appendingPathComponent("Session Attachments/\(sha256)", isDirectory: true)
            .appendingPathComponent(safe)
    }

    private func writeTemp(sha256: String, name: String, data: Data) throws -> URL {
        let url = tempURL(sha256: sha256, name: name)
        try FileManager.default.createDirectory(at: url.deletingLastPathComponent(), withIntermediateDirectories: true)
        if !FileManager.default.fileExists(atPath: url.path) {
            try data.write(to: url, options: .atomic)
        }
        return url
    }
}

func isSessionImageAttachment(_ ref: Hermesh_Session_V1_AttachmentRef) -> Bool {
    ref.mimeType.lowercased().hasPrefix("image/") || fileView(ref.name) == .image
}

/// What was sent to the agent, on the right, under `sender`; a long press copies it. The current viewer speaks in the
/// primary blue bubble; other humans (`quiet`) and agents (`from`) speak in a quiet neutral bubble with a header above it.
struct PromptBubble<Sender: View>: View {
    @Environment(AppModel.self) private var model
    let text: String
    let sent: Date?
    var from: PromptSender?
    /// Another human wrote it: quiet bubble without an agent header (their byline sits above).
    var quiet = false
    var attachments: [Hermesh_Session_V1_AttachmentRef] = []
    var sessionID = ""
    var machineID = ""
    /// Not in the conversation yet (on its way, or waiting for its machine): the bubble faded, as Her's are.
    var faded = false
    /// Under it, where it is while it is not in the conversation, or why it was not sent.
    var note: PromptNote?
    var turn = 0
    var turnActions: PromptTurnActions?
    /// Its row's seq, for selecting in its words and quoting them; 0 where it has no row yet.
    var seq: UInt64 = 0
    /// What it quotes or marks (docs/message-select-reply.md §4).
    var quotes: [Hermesh_Session_V1_MessageQuote] = []
    @ViewBuilder let sender: () -> Sender
    @State private var preview: URL?
    @State private var opening: String?
    @State private var lightbox: SessionLightboxPresentation?
    @Environment(\.sessionQuoting) private var quoting
    @Environment(\.conversationScrollBox) private var scrollBox
    @Environment(\.dynamicTypeSize) private var typeSize

    @ViewBuilder private var bubbleMenu: some View {
        CopyMenu(text: text, sent: sent, from: from?.name)
        if let actions = turnActions, turn > 0 {
            Divider()
            Button {
                actions.rewind(turn, text, attachments)
            } label: {
                Label("Rewind to Here…", systemImage: "arrow.uturn.backward")
            }
            .accessibilityIdentifier("message-rewind")
            Button {
                actions.fork(turn, text, attachments)
            } label: {
                Label("Fork from Here", systemImage: "arrow.triangle.branch")
            }
            .accessibilityIdentifier("message-fork")
        }
    }

    var body: some View {
        let store = SessionAttachmentStore.shared
        let hasText = !text.isEmpty || attachments.isEmpty
        let isOther = from != nil || quiet
        VStack(alignment: .trailing, spacing: 5) {
            sender()
            if let from { agentHeader(from) }
            VStack(alignment: .trailing, spacing: 6) {
                if !attachments.isEmpty {
                    HerWrap(spacing: 6) {
                        ForEach(attachments, id: \.blobSha256) { att in
                            attachmentView(att, store: store)
                        }
                    }
                    .contextMenu { if !hasText { bubbleMenu } }
                }
                if hasText || !quotes.isEmpty {
                    let shape = RoundedRectangle(cornerRadius: 18, style: .continuous)
                    VStack(alignment: .leading, spacing: 7) {
                        if !quotes.isEmpty, let quoting {
                            QuotedInBubble(quotes: quotes.map(QuoteDraft.init), name: quoting.name, wholeAsReply: false,
                                           head: quoting.sideChat ? String(localized: "From the main chat") : nil, onBlue: !isOther, show: quoting.show)
                        }
                        if !text.isEmpty { words }
                    }
                    .foregroundStyle(!isOther ? Palette.bubbleText : Color.primary)
                    .padding(.horizontal, 14).padding(.vertical, 9)
                    .background(!isOther ? Palette.bubble : Palette.fill2, in: shape)
                }
            }
            .opacity(faded ? 0.62 : 1)
            if let note { note }
        }
        .padding(.leading, 48)
        .frame(maxWidth: .infinity, alignment: .trailing)
        .padding(.top, 8).padding(.bottom, 8)
        .quickLookPreview($preview)
        .fullScreenCover(item: $lightbox) { SessionImageLightbox(presentation: $0) }
    }

    @ViewBuilder private func attachmentView(_ att: Hermesh_Session_V1_AttachmentRef, store: SessionAttachmentStore) -> some View {
        let name = fileBaseName(att.name)
        let cached = store.pictures[att.blobSha256]
        let unreadable = if case .some(nil) = cached { true } else { false }
        if isSessionImageAttachment(att) && !unreadable {
            Button { openPicture(att) } label: {
                Group {
                    if let picture = cached ?? nil {
                        Image(uiImage: picture)
                            .resizable()
                            .scaledToFill()
                    } else {
                        Palette.fill2.overlay { ProgressView().controlSize(.small) }
                    }
                }
                .frame(width: 72, height: 72)
                .clipShape(RoundedRectangle(cornerRadius: 12, style: .continuous))
            }
            .buttonStyle(.plain)
            .accessibilityLabel(name)
            .accessibilityIdentifier("prompt-attachment-\(name)")
            .task(id: att.blobSha256) {
                await store.loadPicture(api: model.api, sessionID: sessionID, machineID: machineID, ref: att)
            }
        } else {
            // A picture that could not be read still opens large: the viewer says why, and tries again.
            Button { isSessionImageAttachment(att) ? openPicture(att) : open(att) } label: {
                HerChip(name: name, busy: opening == att.blobSha256)
            }
            .buttonStyle(.plain)
            .accessibilityIdentifier("prompt-attachment-\(name)")
        }
    }

    /// The bubble's pictures in the Lightbox, from the one tapped; one that could not be read says why there.
    private func openPicture(_ att: Hermesh_Session_V1_AttachmentRef) {
        guard scrollBox?.allowTap() != false else { return }
        hideKeyboard()
        let pictures = attachments.filter(isSessionImageAttachment)
        lightbox = SessionLightboxPresentation(sessionID: sessionID, machineID: machineID, run: "", items: pictures.map(LightboxItem.attachment),
                                               initialIndex: pictures.firstIndex(of: att) ?? 0)
    }

    private func open(_ att: Hermesh_Session_V1_AttachmentRef) {
        guard scrollBox?.allowTap() != false else { return }
        hideKeyboard()
        // A page, Markdown, code or text: shown by the app, as a reply's file is (a tab of the side panel on a wide
        // screen, a page of its own on a narrow one); the rest in Quick Look.
        if attachmentOpensInApp(att) {
            if model.wide != nil, !sessionID.isEmpty {
                model.sessionFiles.model(sessionID, api: model.api).openTab(run: "", path: att.name, attachment: att)
            } else {
                model.path.append(.sessionAttachment(sessionID, machineID, att))
            }
            return
        }
        guard opening == nil else { return }
        opening = att.blobSha256
        Task {
            preview = await SessionAttachmentStore.shared.previewURL(api: model.api, sessionID: sessionID, machineID: machineID, ref: att)
            opening = nil
        }
    }

    /// The owner's words: SwiftUI text as drawn, with the system's read-only text view over them for native selection.
    private var words: some View {
        let _ = typeSize
        let can = seq > 0 && quoting?.canQuote == true
        let canAsk = seq > 0 && quoting?.canAskAside == true
        let flash = quoting?.flash.flatMap { $0.seq == seq ? $0.text : nil }
        return CollapsibleBubbleText(text: text, attributed: markedWords(text, marks: quoting?.marks[seq] ?? [], flash: flash), flash: flash) {
            SelectableRun(document: plainDocument(text), whole: true,
                          selecting: MessageSelecting(tint: from == nil ? .white : .tintColor,
                                                      reply: can ? { w, partial in quote(w, partial, mark: false) } : nil,
                                                      mark: can ? { w, partial in quote(w, partial, mark: true) } : nil,
                                                      aside: canAsk ? { w, partial in quoted(w, partial).map { quoting?.aside($0) } } : nil,
                                                      message: wholeMessage))
        }
    }

    /// 整条消息 ›: Copy, and from a turn's own message, Rewind to Here… and Fork from Here.
    private var wholeMessage: [MessageAction] {
        var out = [MessageAction.copy(text)]
        if let quoting, quoting.sideChat, seq > 0 {
            let (seq, text) = (seq, text)
            out.append(MessageAction(title: String(localized: "Take to Main Chat"), image: "arrowshape.turn.up.left") { quoting.bring(seq, true, text) })
        }
        if let actions = turnActions, turn > 0 {
            let (turn, text, attachments) = (turn, text, attachments)
            out.append(MessageAction(title: String(localized: "Rewind to Here…"), image: "arrow.uturn.backward") { actions.rewind(turn, text, attachments) })
            out.append(MessageAction(title: String(localized: "Fork from Here"), image: "arrow.triangle.branch") { actions.fork(turn, text, attachments) })
        }
        return out
    }

    private func quote(_ words: String, _ partial: Bool, mark: Bool) {
        guard let quoting, let q = quoted(words, partial, mark: mark) else { return }
        if mark { quoting.mark(q) } else { quoting.reply(q) }
    }

    private func quoted(_ words: String, _ partial: Bool, mark: Bool = false) -> QuoteDraft? {
        quoting?.itemID(seq).map { QuoteDraft(ref: $0, own: true, text: words, partial: partial, mark: mark) }
    }

    /// Unified header above an agent-sent bubble (Scheme A): its grant's avatar (or neutral cpu glyph), name, and Agent tag.
    private func agentHeader(_ from: PromptSender) -> some View {
        HStack(spacing: 5) {
            if let c = from.client {
                GrantAvatar(client: c, size: 16)
            } else {
                Image(systemName: "cpu")
                    .font(.system(size: 10, weight: .medium))
                    .foregroundStyle(.secondary)
                    .frame(width: 16, height: 16)
                    .background(Palette.fill2, in: .circle)
            }
            Text(verbatim: from.name).fontWeight(.medium).lineLimit(1)
        }
        .font(.caption).foregroundStyle(.secondary)
        .accessibilityElement(children: .ignore)
        .accessibilityLabel(Text("Sent by \(from.name)"))
        .accessibilityIdentifier("prompt-sender")
    }
}

/// Under the owner's message while it is not in the conversation, in Her's words for hers (HerConversation): on its way
/// (said once that takes 400 ms), waiting for its machine to come back, or not sent and why, with what can be done.
struct PromptNote: View {
    enum Kind {
        case sending
        case steered
        case waiting(machine: String, discard: () -> Void)
        case refused(why: String, retry: () -> Void, edit: () -> Void)
    }

    let kind: Kind

    var body: some View {
        HStack(spacing: 8) {
            switch kind {
            case .sending:
                Delayed(active: true) { Text("Sending…") }
            case .steered:
                Text("Joined this turn")
            case .waiting(let machine, let discard):
                Text("Delivered when \(machine) is back")
                Button("Discard", action: discard)
                    .fontWeight(.semibold).foregroundStyle(.secondary)
                    .accessibilityIdentifier("prompt-discard")
            case .refused(let why, let retry, let edit):
                Label("Not delivered: \(why)", systemImage: "exclamationmark.triangle").lineLimit(2)
                Button("Try Again", action: retry)
                    .fontWeight(.semibold).foregroundStyle(.secondary)
                    .accessibilityIdentifier("prompt-retry")
                Button("Edit", action: edit)
                    .fontWeight(.semibold).foregroundStyle(.secondary)
                    .accessibilityIdentifier("prompt-edit")
            }
        }
        .font(.caption).foregroundStyle(.tertiary)
        .accessibilityElement(children: .contain)
        .accessibilityIdentifier("prompt-note")
    }
}

/// The long-press menu of a message: Copy, who sent it when it isn't the owner, and when.
struct CopyMenu: View {
    @Environment(AppModel.self) private var model
    let text: String
    let sent: Date?
    var from: String?

    var body: some View {
        Button("Copy", systemImage: "doc.on.doc") { UIPasteboard.general.string = text }
        if let from { Text("Sent by \(from)") }
        if let sent { Text("Sent \(agoText(sent, now: model.now))") }
    }
}

/// A session page's top, drawn by the page in place of the system's navigation bar (which the page hides): the menu
/// button on a root page, or the way back on a pushed one; in the middle the session's title over where it runs, in a
/// capsule of one width that opens Session Info; ⋯ with its actions. Each is the system's glass and nothing more. The
/// page gives it to its conversation as its top bar (`sessionBar`), so the system blurs what scrolls under it, and
/// nothing of the system's bar (what it shows or hides as a page scrolls, on one iOS or another) is in it. With the
/// system's bars on the side (iPhone Duo), the buttons are in the system's bar and only the title is here.
struct SessionBar: View {
    @Environment(AppModel.self) private var model
    @Environment(\.barsOnTheSide) private var sideBars
    /// None while the session is read: the way out of the page only.
    let session: Session?
    var isRoot = true
    /// The sync line in place of where it runs while what shows is not current (a page with no box to say it over).
    var sync = false
    @Binding var renaming: Bool
    @Binding var archiving: Bool
    @Binding var deleting: Bool
    /// A thread's background tasks, when it has any: always an entry in ⋯.
    var backgroundTasks: BackgroundTasks?
    /// The session's side chat, where it may have one.
    var sideChat: SideChat?
    /// A session being started, before its machine has answered: its title and where it runs, in the same capsule.
    var starting: Starting?

    struct BackgroundTasks {
        let runningCount: Int
        let open: () -> Void
        var running: Bool { runningCount > 0 }
    }

    struct SideChat {
        let asked: Int
        let unread: Bool
        let open: () -> Void
    }

    struct Starting {
        let title: String
        let place: String
    }

    /// The title capsule's width on every session, in points: a long title ends in …, and Session Info says it whole.
    static let titleWidth: CGFloat = 220
    /// The people a shared session's bar shows, at most two of them.
    static let facesWidth: CGFloat = 60

    var body: some View {
        // A session another owner shares with this one (docs/collaboration.md §3.2).
        let shared = session.flatMap { model.sharedSession($0.sessionID) }
        let observing = shared != nil
        let collab = collaborates(shared?.role)
        let wide = model.wide != nil && session != nil && !observing
        // Who else can see the session, lit while they have it open (§3.4); an observer's are in the composer's place.
        let faces = observing && !collab ? [] : session.map { model.faces(of: $0.sessionID) } ?? []
        // As wide on the left as on the right, so the title is in the middle.
        let buttons = 1 + (wide || (observing && !collab) ? 1 : 0)
        let side: CGFloat = (sideBars ? 0 : CGFloat(buttons) * 44 + CGFloat(buttons - 1) * 8) + (faces.isEmpty ? 0 : Self.facesWidth + 8)
        HStack(spacing: 8) {
            HStack(spacing: 8) {
                if sideBars {
                } else if !isRoot {
                    Button { model.path.removeLast() } label: { BarIcon(systemImage: "chevron.backward") }
                        .buttonStyle(.plain)
                        .accessibilityLabel("Back")
                        .accessibilityIdentifier("BackButton")
                } else {
                    GlassMenuButton()
                }
            }
            .frame(width: side, alignment: .leading)
            Spacer(minLength: 0)
            if let session { title(session).layoutPriority(1) } else if let starting { capsule(starting.title, starting.place).layoutPriority(1) }
            Spacer(minLength: 0)
            HStack(spacing: 8) {
                if let session, !faces.isEmpty {
                    ShareFacesButton(sessionID: session.sessionID) {
                        ShareFaces(faces: Array($0.prefix(2)), size: 24)
                            .frame(width: Self.facesWidth, height: 44)
                            .glassEffect(.regular.interactive(), in: .capsule)
                            .contentShape(.capsule)
                    }
                }
                if let session, !sideBars, observing {
                    ObserverButtons(session: session, collab: collab)
                } else if let session, !sideBars {
                    if wide { SidePanelButton(sessionID: session.sessionID) }
                    Menu {
                        SessionMore(session: session, renaming: $renaming, archiving: $archiving, deleting: $deleting, backgroundTasks: backgroundTasks, sideChat: sideChat)
                    } label: {
                        BarIcon(systemImage: "ellipsis").overlay(alignment: .topTrailing) { SideUnreadDot(sideChat: sideChat).padding(9) }
                    }
                    .buttonStyle(.plain)
                    .accessibilityLabel("More")
                    .accessibilityIdentifier("session-more")
                    .sessionDialogs(session, renaming: $renaming, archiving: $archiving, deleting: $deleting)
                }
            }
            .frame(width: side, alignment: .trailing)
        }
        .padding(.horizontal, 16).padding(.bottom, 4)
        // Clear of an iPad window's controls in its top leading corner.
        .containerCornerOffset(.leading, sizeToFit: true)
        .keyboardAwayOnTap()
    }

    private func title(_ s: Session) -> some View {
        let m = model.machines.first { $0.machineID == s.machineID }
        let place = "\(model.machineName(s.machineID))/\(s.projectID)"
        let sharer = model.sharedSession(s.sessionID).map { personName($0.sharer) }
        return Button { model.sheet = .sessionInfo(s.sessionID) } label: {
            capsule(s.displayTitle, sharer.map { "\($0) · \(place)" } ?? place, machine: m)
        }
        .buttonStyle(.plain)
        .accessibilityHint(Text("Session Info"))
        .accessibilityIdentifier("session-info")
    }

    private func capsule(_ title: String, _ place: String, machine: Machine? = nil) -> some View {
        let state = machine.map { model.environmentState($0) }
        return VStack(spacing: 1) {
            Text(verbatim: title).font(.subheadline.weight(.semibold)).foregroundStyle(.primary)
            if sync && model.shownSync != nil {
                SyncLine(small: true)
            } else {
                HStack(spacing: 5) {
                    if state == .offline {
                        EnvironmentStatusDot(state: .offline, dotSize: 5.5)
                            .accessibilityHidden(true)
                    }
                    Text(verbatim: place).font(.caption2).foregroundStyle(.secondary)
                }
            }
        }
        .lineLimit(1)
        .truncationMode(.tail)
        .padding(.horizontal, 16)
        .frame(maxWidth: Self.titleWidth)
        .frame(height: 44)
        .glassEffect(.regular.interactive(), in: .capsule)
        .contentShape(.capsule)
    }
}

/// A button of the page's own bar: its symbol in a circle of the system's glass, the size of the system's bar buttons.
struct BarIcon: View {
    let systemImage: String

    var body: some View {
        Image(systemName: systemImage).font(.body.weight(.medium)).foregroundStyle(.primary).frame(width: 44, height: 44)
            .glassEffect(.regular.interactive(), in: .circle)
            .contentShape(.circle)
    }
}

/// A wide screen's side panel, shown or put away: opened, the menu shrinks to its rail to give it room, and an empty
/// panel starts with 项目文件.
private struct SidePanelButton: View {
    @Environment(AppModel.self) private var model
    let sessionID: String
    var inBar = false

    var body: some View {
        let files = model.sessionFiles.model(sessionID, api: model.api)
        Group {
            if inBar {
                Button(action: { toggle(files) }) {
                    (files.panelOpen ? sidePanelHideImage() : Image(systemName: "sidebar.right"))
                        .foregroundStyle(files.panelOpen ? Color.accentColor : .primary)
                }
            } else {
                Button(action: { toggle(files) }) {
                    (files.panelOpen ? sidePanelHideImage() : Image(systemName: "sidebar.right"))
                        .font(.body.weight(.medium))
                        .foregroundStyle(files.panelOpen ? Color.accentColor : .primary)
                        .frame(width: 44, height: 44)
                        .glassEffect(.regular.interactive(), in: .circle)
                        .contentShape(.circle)
                }
                .buttonStyle(.plain)
            }
        }
        .accessibilityLabel(files.panelOpen ? String(localized: "Hide Side Panel") : String(localized: "Show Side Panel"))
        .accessibilityAddTraits(files.panelOpen ? .isSelected : [])
        .accessibilityIdentifier("session-side-panel")
    }

    private func toggle(_ files: SessionFilesModel) {
        hideKeyboard()
        if files.panelOpen {
            files.panelOpen = false
            files.panelMax = false
            files.panelDrawer = false
        } else if files.tabs.isEmpty {
            files.openProject()
        } else {
            files.panelOpen = true
        }
    }
}

/// The buttons in a shared session's bar for someone it is shared with (docs/collaboration.md §3.2): its code changes,
/// and ⋯ with Remove This Share. A collaborator's bar has the faces, so their code changes are in ⋯.
private struct ObserverButtons: View {
    @Environment(AppModel.self) private var model
    let session: Session
    let collab: Bool
    @State private var removing = false

    var body: some View {
        if !collab {
            Button { model.sheet = .sessionChanges(session.sessionID, 0) } label: { BarIcon(systemImage: "plusminus") }
                .buttonStyle(.plain)
                .accessibilityLabel("Changes")
                .accessibilityIdentifier("observer-changes")
        }
        Menu {
            if collab {
                Button("Changes", systemImage: "plusminus") { model.sheet = .sessionChanges(session.sessionID, 0) }
                    .accessibilityIdentifier("observer-changes")
                Divider()
            }
            Button("Remove This Share…", systemImage: "person.crop.circle.badge.minus", role: .destructive) { removing = true }
                .accessibilityIdentifier("share-remove")
        } label: {
            BarIcon(systemImage: "ellipsis")
        }
        .buttonStyle(.plain)
        .accessibilityLabel("More")
        .accessibilityIdentifier("session-more")
        .alert(Text("Remove this share?"), isPresented: $removing) {
            Button("Cancel", role: .cancel) {}
            Button("Remove", role: .destructive) { remove() }.accessibilityIdentifier("share-remove-go")
        } message: {
            Text("You can no longer see this session, and what this device saved of it is cleared. To see it again, \(personName(model.sharedSession(session.sessionID)?.sharer)) needs to invite you again.")
        }
    }

    private func remove() {
        guard let shared = model.sharedSession(session.sessionID) else { return }
        // Leaving it is no news to show on its page (SharedGoneView).
        model.droppingShare = session.sessionID
        Task {
            do {
                try await model.dropShare(shared.shareID)
                model.leaveSession(session.sessionID)
                model.show(String(localized: "Removed the share"))
            } catch {
                model.droppingShare = ""
                model.report(error)
            }
        }
    }
}

/// What a session's ⋯ opens.
/// On the session menu's button: the side chat has an answer that was not seen.
private struct SideUnreadDot: View {
    let sideChat: SessionBar.SideChat?

    var body: some View {
        if sideChat?.unread == true {
            Circle().fill(Color.accentColor).frame(width: 8, height: 8)
                .accessibilityLabel(Text("New answer in the side chat"))
                .accessibilityIdentifier("side-unread")
        }
    }
}

private struct SessionMore: View {
    @Environment(AppModel.self) private var model
    let session: Session
    @Binding var renaming: Bool
    @Binding var archiving: Bool
    @Binding var deleting: Bool
    let backgroundTasks: SessionBar.BackgroundTasks?
    let sideChat: SessionBar.SideChat?

    var body: some View {
        let machine = model.machines.first { $0.machineID == session.machineID }
        // What to look at; what moves the session on; then SessionActions: pin, rename, archive; delete.
        // The session's folder (docs/session-files.md §4, §15): a level at a time on a narrow screen; on a wide one,
        // pulls up the bottom tree drawer over an open file tab or starts 项目文件 in the side panel.
        Button("Project Files", systemImage: "folder") {
            if model.wide != nil {
                model.sessionFiles.model(session.sessionID, api: model.api).showProjectFiles()
            } else {
                model.path.append(.sessionFolder(session.sessionID, ""))
            }
        }
        .accessibilityIdentifier("session-files")
        if let sideChat {
            Button(action: sideChat.open) {
                // Not in a Label, of which a menu shows the first line only.
                Text("Side Chat")
                if sideChat.unread { Text("New answer") } else if sideChat.asked > 0 { Text("\(sideChat.asked) questions") }
                Image(systemName: "bubble.left.and.text.bubble.right")
            }
            .accessibilityIdentifier("session-side-chat")
        }
        if let tasks = backgroundTasks {
            Button(action: tasks.open) {
                if tasks.running {
                    Label {
                        Text("Background Tasks")
                        Text("\(tasks.runningCount) running")
                    } icon: {
                        Image(systemName: "square.stack.3d.up")
                    }
                } else {
                    Label("Background Tasks", systemImage: "square.stack.3d.up")
                }
            }
            .accessibilityIdentifier("session-background-tasks")
        }
        let forks = !session.isHerConversation && session.progress.turnCount > 0
        let remote = machine?.canShowRemoteDesktopInMenu == true
        // Her's conversations are the owner's alone (docs/collaboration.md §3.1).
        // On an own server their panels say what they need (OfficialOnly).
        let invite = !session.isHerConversation && (model.canShare || model.status.selfHosted)
        let publish = model.published.canPublish(session, selfHosted: model.status.selfHosted)
        if invite || publish || forks || ContinueOnItems.shown(session, model) || !addable(machine).isEmpty || remote {
            Divider()
        }
        if invite {
            Button("Invite to Collaborate…", systemImage: "person.badge.plus") { model.sheet = .share(session.sessionID) }
                .accessibilityIdentifier("session-share")
        }
        if publish {
            Button("Share…", systemImage: "square.and.arrow.up") { model.sheet = .publish(session.sessionID) }
                .accessibilityIdentifier("session-publish")
        }
        if forks {
            Button("Fork Session", systemImage: "arrow.triangle.branch") {
                Task { await forkWholeSession(session, model: model) }
            }
            .disabled(!(machine.map { $0.online || $0.local } ?? true))
            .accessibilityIdentifier("session-fork")
        }
        ContinueOnItems(session: session)
        addRepository(machine)
        if let machine, remote {
            Button("Remote Desktop", systemImage: "display") {
                model.openRemoteDesktop(machine)
            }
            .accessibilityIdentifier("session-remote-desktop")
        }
        Divider()
        SessionActions(session: session, continueOn: false, renaming: $renaming, archiving: $archiving, deleting: $deleting)
    }
}

extension SessionMore {
    /// A project group session's: another of the group's repositories, added while it is idle (docs/project-groups.md §4.3.7).
    /// The group's repositories the session can still add.
    func addable(_ machine: Machine?) -> [String] {
        let have = session.workspaceStrategy.members
        let group = have.isEmpty ? nil : model.projects.first { $0.machineID == session.machineID && $0.projectID == session.projectID }
        return session.status != .archived && machine?.can(.subset) == true
            ? (group?.members.map(\.projectID) ?? []).filter { id in !have.contains { $0.projectID == id } } : []
    }

    @ViewBuilder func addRepository(_ machine: Machine?) -> some View {
        let addable = addable(machine)
        if !addable.isEmpty {
            let busy = [.preparing, .running, .waitingInput].contains(session.status)
            Menu {
                ForEach(addable, id: \.self) { id in
                    Button(id) {
                        Task {
                            do {
                                var r = Hermesh_Session_V1_UpdateSessionRequest()
                                r.commandID = UUID().uuidString
                                r.machineID = session.machineID
                                r.sessionID = session.sessionID
                                r.addMemberProjectIds = [id]
                                _ = try await model.api?.updateSession(r)
                                model.show(String(localized: "Added \(id); the agent hears of it on the next turn"))
                            } catch {
                                model.report(error)
                            }
                        }
                    }
                }
            } label: {
                if busy {
                    Label { Text("Add Repository"); Text("Once the session is idle") } icon: { Image(systemName: "folder.badge.plus") }
                } else {
                    Label("Add Repository", systemImage: "folder.badge.plus")
                }
            }
            .disabled(busy || !(machine.map { $0.online || $0.local } ?? false))
            .accessibilityIdentifier("session-add-repo")
        }
    }
}

@MainActor
private func forkWholeSession(_ session: Session, model: AppModel) async {
    guard let api = model.api else { return }
    do {
        var req = Hermesh_Session_V1_ForkSessionRequest()
        req.sourceSessionID = session.sessionID
        let res = try await api.forkSession(req)
        if res.hasSession {
            model.noteStarted(res.session)
            model.open(.session(res.session.sessionID))
        }
    } catch {
        model.report(error)
    }
}

/// With the system's bars on the side (iPhone Duo): a session's page-level buttons sit in the system's right vertical
/// bar, while an open side panel owns its own top-right strip (matching iPad, Pro Max landscape, and Mac). When the
/// side panel is closed on a wide screen, `sidebar.right` appears above the pure session `⋯` menu to open it.
private struct SessionSideItems: ToolbarContent {
    @Environment(AppModel.self) private var model
    let session: Session?
    let isRoot: Bool
    @Binding var renaming: Bool
    @Binding var archiving: Bool
    @Binding var deleting: Bool
    let backgroundTasks: SessionBar.BackgroundTasks?
    let sideChat: SessionBar.SideChat?

    var body: some ToolbarContent {
        if isRoot { MenuToolbarItem() }
        if let session {
            let files = model.sessionFiles.model(session.sessionID, api: model.api)
            let showPanelButton = model.wide != nil && !files.panelOpen
            if #available(iOS 27.1, *) {
                if showPanelButton {
                    ToolbarItem(placement: .topBarTrailing) {
                        SidePanelButton(sessionID: session.sessionID, inBar: true)
                    }
                    .axisBehavior(.verticalPreferred)
                    ToolbarSpacer(.fixed, placement: .topBarTrailing)
                }
                ToolbarItem(placement: .topBarTrailing) {
                    moreMenu(session)
                }
                .axisBehavior(.verticalPreferred)
            } else {
                if showPanelButton {
                    ToolbarItem(placement: .topBarTrailing) {
                        SidePanelButton(sessionID: session.sessionID, inBar: true)
                    }
                    ToolbarSpacer(.fixed, placement: .topBarTrailing)
                }
                ToolbarItem(placement: .topBarTrailing) {
                    moreMenu(session)
                }
            }
        }
    }

    private func moreMenu(_ session: Session) -> some View {
        Menu {
            SessionMore(session: session, renaming: $renaming, archiving: $archiving, deleting: $deleting, backgroundTasks: backgroundTasks, sideChat: sideChat)
        } label: {
            Image(systemName: "ellipsis").overlay(alignment: .topTrailing) { SideUnreadDot(sideChat: sideChat) }
        }
        .accessibilityLabel("More")
        .accessibilityIdentifier("session-more")
        .sessionDialogs(session, renaming: $renaming, archiving: $archiving, deleting: $deleting)
    }
}

extension View {
    /// A session page's top: its own bar (SessionBar) over what scrolls in this view, the system's bar hidden.
    func sessionBar(_ session: Session?, isRoot: Bool = true, renaming: Binding<Bool>, archiving: Binding<Bool>, deleting: Binding<Bool>, backgroundTasks: SessionBar.BackgroundTasks? = nil,
                    sideChat: SessionBar.SideChat? = nil, starting: SessionBar.Starting? = nil) -> some View {
        modifier(SessionBarTop(session: session, isRoot: isRoot, renaming: renaming, archiving: archiving, deleting: deleting, backgroundTasks: backgroundTasks, sideChat: sideChat, starting: starting))
    }
}

private struct SessionBarTop: ViewModifier {
    @Environment(\.barsOnTheSide) private var sideBars
    @Environment(\.menuCoversPage) private var menuCoversPage
    let session: Session?
    let isRoot: Bool
    @Binding var renaming: Bool
    @Binding var archiving: Bool
    @Binding var deleting: Bool
    let backgroundTasks: SessionBar.BackgroundTasks?
    let sideChat: SessionBar.SideChat?
    let starting: SessionBar.Starting?

    func body(content: Content) -> some View {
        let ownsVerticalBar = sideBars && !menuCoversPage
        content
            // The soft edge, asked for by name: what scrolls under the bar blurs and dims away with no line. Left to
            // choose, iOS 27 draws a bar of its own the hard one (a band with a line under it); iOS 26 the soft.
            .scrollEdgeEffectStyle(.soft, for: .top)
            .safeAreaBar(edge: .top) {
                SessionBar(session: session, isRoot: isRoot, renaming: $renaming, archiving: $archiving, deleting: $deleting, backgroundTasks: backgroundTasks, sideChat: sideChat, starting: starting)
            }
            .toolbar(ownsVerticalBar ? .visible : .hidden, for: .navigationBar)
            .background {
                if !sideBars { SwipesBack() }
                if let session, sideBars && menuCoversPage {
                    Color.clear.sessionDialogs(session, renaming: $renaming, archiving: $archiving, deleting: $deleting)
                }
            }
            .toolbar {
                if ownsVerticalBar { SessionSideItems(session: session, isRoot: isRoot, renaming: $renaming, archiving: $archiving, deleting: $deleting, backgroundTasks: backgroundTasks, sideChat: sideChat) }
            }
    }
}

/// The system's swipe back from the left edge, on a page that hides the system's bar: UIKit stops that swipe with the
/// bar hidden. While the page shows, the stack's edge swipe asks this whether to begin (on a pushed page, with no
/// transition under way) and its own delegate everything else; when the page goes, the swipe is the system's again.
struct SwipesBack: UIViewControllerRepresentable {
    func makeUIViewController(context: Context) -> Controller { Controller() }
    func updateUIViewController(_ controller: Controller, context: Context) {}

    final class Controller: UIViewController {
        private var gate: Gate?

        override func viewDidAppear(_ animated: Bool) {
            super.viewDidAppear(animated)
            guard gate == nil, let stack = navigationController, let swipe = stack.interactivePopGestureRecognizer else { return }
            // Another such page's gate may still be there (it goes as this one comes): the system's delegate is under it.
            let gate = Gate(stack: stack, system: (swipe.delegate as? Gate)?.system ?? swipe.delegate)
            self.gate = gate
            swipe.delegate = gate
        }

        override func viewWillDisappear(_ animated: Bool) {
            super.viewWillDisappear(animated)
            if let gate, let swipe = navigationController?.interactivePopGestureRecognizer, swipe.delegate === gate { swipe.delegate = gate.system }
            gate = nil
        }
    }

    final class Gate: NSObject, UIGestureRecognizerDelegate {
        private weak var stack: UINavigationController?
        private(set) weak var system: UIGestureRecognizerDelegate?

        init(stack: UINavigationController, system: UIGestureRecognizerDelegate?) {
            self.stack = stack
            self.system = system
        }

        func gestureRecognizerShouldBegin(_ g: UIGestureRecognizer) -> Bool {
            guard let stack else { return false }
            return stack.viewControllers.count > 1 && stack.transitionCoordinator == nil
        }

        func gestureRecognizer(_ g: UIGestureRecognizer, shouldReceive touch: UITouch) -> Bool {
            system?.gestureRecognizer?(g, shouldReceive: touch) ?? true
        }

        func gestureRecognizer(_ g: UIGestureRecognizer, shouldRecognizeSimultaneouslyWith other: UIGestureRecognizer) -> Bool {
            system?.gestureRecognizer?(g, shouldRecognizeSimultaneouslyWith: other) ?? false
        }

        func gestureRecognizer(_ g: UIGestureRecognizer, shouldRequireFailureOf other: UIGestureRecognizer) -> Bool {
            system?.gestureRecognizer?(g, shouldRequireFailureOf: other) ?? false
        }

        func gestureRecognizer(_ g: UIGestureRecognizer, shouldBeRequiredToFailBy other: UIGestureRecognizer) -> Bool {
            system?.gestureRecognizer?(g, shouldBeRequiredToFailBy: other) ?? false
        }
    }
}

/// A quiet note in the middle of the conversation: a turn stopped on purpose, and such.
struct TurnNote: View {
    let text: String

    var body: some View {
        Text(text)
            .font(.footnote).foregroundStyle(.secondary).multilineTextAlignment(.center)
            .padding(.horizontal, 12).padding(.vertical, 5)
            .background(Palette.fill, in: RoundedRectangle(cornerRadius: 14, style: .continuous))
            .frame(maxWidth: .infinity)
    }
}

/// Under a conversation whose last turn went well: a quiet line that says so.
struct DoneLine: View {
    let text: String

    var body: some View {
        Label(text, systemImage: "checkmark")
            .font(.footnote).foregroundStyle(.secondary).multilineTextAlignment(.center)
            .frame(maxWidth: .infinity)
            .padding(.top, 5)
    }
}

/// The bottom of a live turn, a glass capsule over the conversation: who is at work (`lead`), what it does and for
/// how long (`words`), and how to stop it.
struct LiveBar<Lead: View, Words: View>: View {
    let stop: LocalizedStringKey
    let stopID: String
    var disabled = false
    let action: () -> Void
    @ViewBuilder let lead: () -> Lead
    @ViewBuilder let words: () -> Words

    var body: some View {
        HStack(spacing: 10) {
            lead()
            Group { words() }.lineLimit(1)
            Spacer(minLength: 0)
            Button(action: action) {
                Label(stop, systemImage: "stop.fill")
            }
            .buttonStyle(.glass)
            .disabled(disabled)
            .accessibilityIdentifier(stopID)
        }
        .font(.subheadline)
        .padding(.leading, 16).padding(.trailing, 8).padding(.vertical, 8)
        .glassEffect(.regular, in: .capsule)
        .padding(.horizontal, 16).padding(.bottom, 4)
    }
}

/// The UIScrollView backing a conversation ScrollView, once mounted.
final class ConversationScrollBox {
    weak var view: UIScrollView?
    var onWindow: (() -> Void)?

    func allowTap() -> Bool {
        ConversationScrollTapGuard.guardOn(view)?.allowTap() ?? true
    }
}

extension EnvironmentValues {
    @Entry var conversationScrollBox: ConversationScrollBox?
}

/// Finds the UIScrollView hosting the conversation content.
struct ConversationScrollFinder: UIViewRepresentable {
    let box: ConversationScrollBox

    func makeUIView(context: Context) -> UIView { Finder(box: box) }
    func updateUIView(_ uiView: UIView, context: Context) {}

    private final class Finder: UIView {
        let box: ConversationScrollBox
        init(box: ConversationScrollBox) {
            self.box = box
            super.init(frame: .zero)
            isUserInteractionEnabled = false
        }
        required init?(coder: NSCoder) { fatalError() }
        private func attachScrollView() {
            var v = superview
            while let view = v, !(view is UIScrollView) { v = view.superview }
            let sv = v as? UIScrollView
            box.view = sv
            if let sv { ConversationScrollTapGuard.attach(to: sv) }
            if window != nil { box.onWindow?() }
        }
        override func didMoveToSuperview() {
            super.didMoveToSuperview()
            if superview != nil { attachScrollView() }
        }
        override func didMoveToWindow() {
            super.didMoveToWindow()
            attachScrollView()
        }
    }
}

extension View {
    func followsEnd<Bottom: View>(
        id: String,
        ready: Bool,
        contentVersion: String = "",
        spoken: Int = 0,
        waitingAgent: String? = nil,
        waitingPlan: Bool = false,
        todoSummary: TodoEndSummary? = nil,
        queuedCount: Int = 0,
        atEnd: Binding<Bool>,
        position: Binding<ScrollPosition>,
        scrollBox: ConversationScrollBox,
        @ViewBuilder bottom: @escaping () -> Bottom
    ) -> some View {
        modifier(FollowsEnd(id: id, ready: ready, contentVersion: contentVersion, spoken: spoken, waitingAgent: waitingAgent, waitingPlan: waitingPlan, todoSummary: todoSummary, queuedCount: queuedCount, atEnd: atEnd, position: position, scrollBox: scrollBox, bottom: bottom))
    }
}

private struct FollowsEnd<Bottom: View>: ViewModifier {
    let id: String
    let ready: Bool
    let contentVersion: String
    let spoken: Int
    let waitingAgent: String?
    let waitingPlan: Bool
    let todoSummary: TodoEndSummary?
    let queuedCount: Int
    @Binding var atEnd: Bool
    @Binding var position: ScrollPosition
    let scrollBox: ConversationScrollBox
    let bottom: () -> Bottom
    @State private var away = false
    @State private var scrolling = false
    @State private var animating = false
    @State private var positioned = false
    @State private var alignTask: Task<Void, Never>?
    @Environment(\.accessibilityReduceMotion) private var still

    private let endThreshold: CGFloat = 64

    private var userInteracting: Bool {
        if scrolling { return true }
        guard let sv = scrollBox.view else { return false }
        return sv.isTracking || sv.isDragging || sv.isDecelerating
    }

    func body(content: Content) -> some View {
        content
            .scrollPosition($position)
            .defaultScrollAnchor(.bottom, for: .initialOffset)
            .onAppear {
                scrollBox.onWindow = { scheduleAlign(markPositioned: false) }
                scheduleAlign(markPositioned: ready && !positioned)
            }
            .onChange(of: id) { _, _ in
                reset()
            }
            .onChange(of: ready, initial: true) { _, isReady in
                if isReady && !positioned {
                    scheduleAlign(markPositioned: true)
                }
            }
            .onChange(of: contentVersion) { _, _ in
                scheduleAlign(markPositioned: false)
            }
            .onChange(of: spoken) {
                if let sv = scrollBox.view, sv.isDecelerating {
                    sv.setContentOffset(sv.contentOffset, animated: false)
                }
                scrolling = false
                animating = false
                atEnd = true
                away = false
                positioned = true
                scheduleAlign(markPositioned: false)
            }
            .onScrollPhaseChange { oldPhase, newPhase, context in
                let active = newPhase == .interacting || newPhase == .decelerating
                let wasActive = oldPhase == .interacting || oldPhase == .decelerating
                scrolling = active
                animating = newPhase == .animating
                guard active || wasActive else { return }
                let gap = fromEnd(context.geometry)
                if gap > endThreshold {
                    detachFromEnd()
                } else if !active {
                    atEnd = true
                }
            }
            .onScrollGeometryChange(for: Bool.self) { fromEnd($0) <= endThreshold } action: { _, near in
                guard userInteracting else { return }
                if !near {
                    detachFromEnd()
                } else {
                    atEnd = true
                }
            }
            .onScrollGeometryChange(for: [CGFloat].self) { g in
                [g.contentSize.height, g.containerSize.height, g.contentInsets.top, g.contentInsets.bottom]
            } action: { _, next in
                if next[0] > 0 {
                    alignScroll()
                }
            }
            .onScrollGeometryChange(for: Bool.self) { g in
                fromEnd(g) > (waitingAgent != nil ? 140 : 240)
            } action: { _, far in away = far }
            .onDisappear {
                scrollBox.onWindow = nil
                alignTask?.cancel()
                alignTask = nil
            }
            .toEndButton(away && !atEnd, waitingAgent: waitingAgent, waitingPlan: waitingPlan, todoSummary: todoSummary, queuedCount: queuedCount) {
                atEnd = true
                away = false
                positioned = true
                alignTask?.cancel()
                alignTask = nil
                withAnimation(still ? nil : .smooth) { position.scrollTo(edge: .bottom) }
            }
            .scrollEdgeEffectStyle(.soft, for: .bottom)
            .safeAreaBar(edge: .bottom) {
                VStack(spacing: 0) { bottom() }
                    .readingColumn(ReadingWidth.composer)
            }
    }

    private func reset() {
        alignTask?.cancel()
        alignTask = nil
        atEnd = true
        away = false
        scrolling = false
        animating = false
        positioned = false
        if ready { scheduleAlign(markPositioned: true) }
    }

    private func detachFromEnd() {
        atEnd = false
        positioned = true
        alignTask?.cancel()
        alignTask = nil
    }

    /// Ensures the underlying UIScrollView sits at `.bottom` while `atEnd` is true (or within valid content bounds
    /// when scrolled up), even when SwiftUI drops a redundant `ScrollPosition(edge: .bottom)` or re-attaches the
    /// scroll view across windows, tabs, or `SideMenuController` stand-ins.
    private func alignScroll() {
        guard !userInteracting else { return }
        if atEnd {
            position.scrollTo(edge: .bottom)
        }
        guard !animating, let sv = scrollBox.view, sv.window != nil, sv.bounds.height > 0, sv.contentSize.height > 0 else { return }
        let minY = -sv.adjustedContentInset.top
        let maxY = max(minY, sv.contentSize.height + sv.adjustedContentInset.bottom - sv.bounds.height)
        if atEnd {
            if abs(sv.contentOffset.y - maxY) > 1 {
                UIView.performWithoutAnimation {
                    sv.setContentOffset(CGPoint(x: sv.contentOffset.x, y: maxY), animated: false)
                }
            }
        } else if sv.contentOffset.y > maxY + 1 || sv.contentOffset.y < minY - 1 {
            let clamped = min(max(sv.contentOffset.y, minY), maxY)
            UIView.performWithoutAnimation {
                sv.setContentOffset(CGPoint(x: sv.contentOffset.x, y: clamped), animated: false)
            }
        }
    }

    private func scheduleAlign(markPositioned: Bool) {
        guard !userInteracting else { return }
        alignTask?.cancel()
        alignScroll()
        alignTask = Task { @MainActor in
            await Task.yield()
            guard !Task.isCancelled, !userInteracting else { return }
            alignScroll()
            if markPositioned, ready {
                positioned = true
            }
        }
    }
}

private func sameFailure(_ a: Failure, _ b: Failure) -> Bool { a.kind == b.kind && a.message == b.message }

private let adviceResumes: Set<FailureKind> = [.rateLimit, .providerError, .network, .contextOverflow, .resumeRejected, .agentCrashed, .stalled]

struct FailedView: View {
    @Environment(AppModel.self) private var model
    let session: Session
    let failure: Failure?
    let grant: String
    @State private var archiving = false

    var agentID: String?
    var quotaRun: Hermesh_Session_V1_Run?
    var retry: (() -> Void)?
    var retrying = false
    var chooseProviderLabel: LocalizedStringKey = "Try another Agent"
    var chooseProvider: (() -> Void)?
    var switchFail: FailedWorkspaceSwitch?
    var stayOnBranch: (() -> Void)?

    private var quotaReset: String {
        guard let run = quotaRun, run.hasCompletedAt, run.failure.retryAfterSeconds > 0 else { return "" }
        let reset = run.completedAt.date.addingTimeInterval(TimeInterval(run.failure.retryAfterSeconds))
        return String(localized: "Expected quota reset: \(reset.formatted(date: .abbreviated, time: .shortened)).")
    }

    var body: some View {
        let effectiveAgent = agentID ?? quotaRun?.modelSelection.instanceID ?? session.agent
        let swCopy = switchFail.map(workspaceSwitchFailureCopy)
        let hasStayAction = swCopy != nil && !(swCopy?.stayLabel.isEmpty ?? true) && stayOnBranch != nil
        FailedCard(headline: swCopy?.headline ?? failureHeadline(failure?.kind ?? .unspecified, agent: agentTitle(effectiveAgent), failure: failure),
                   hints: swCopy != nil
                       ? [swCopy?.hint ?? ""]
                       : failure?.kind == .quota
                           ? [String(localized: "Your changes are saved. You can continue here once the quota resets."), quotaReset]
                           : [advice, String(localized: "When \(AgentLogo.name(grant)) sends another message, it picks up from here; the earlier changes are all still there.")],
                   message: failure?.message ?? session.error) {
            if let stayLabel = swCopy?.stayLabel, !stayLabel.isEmpty, let stayOnBranch {
                Button(stayLabel, action: stayOnBranch)
                    .foregroundStyle(Color.accentColor)
                    .fontWeight(.medium)
                    .disabled(retrying)
                    .accessibilityIdentifier("failure-stay-branch")
            }
            if let retry {
                Button(action: retry) {
                    HStack(spacing: 3) {
                        Image(systemName: "arrow.clockwise").font(.caption2.weight(.semibold)).accessibilityHidden(true)
                        Text("Retry")
                    }
                }
                .foregroundStyle(hasStayAction ? Color.secondary : Color.accentColor)
                .fontWeight(hasStayAction ? .regular : .medium)
                .disabled(retrying)
                .accessibilityIdentifier("failure-retry")
            }
            if let chooseProvider {
                Button(chooseProviderLabel, action: chooseProvider)
                    .accessibilityIdentifier("quota-continue")
            }
            if session.isArchivable {
                Button("Archive") { archiving = true }
                    .archiveDialogs(session, archiving: $archiving)
            }
        }
        .accessibilityIdentifier("session-failed")
    }

    private var advice: String {
        guard let failure, !adviceResumes.contains(failure.kind) else { return "" }
        return failureAdvice(failure)
    }
}

struct FailedCard<Actions: View>: View {
    let headline: String
    let hints: [String]
    let message: String
    @ViewBuilder let actions: () -> Actions
    @State private var open = false

    var body: some View {
        HStack(alignment: .firstTextBaseline, spacing: 10) {
            Image(systemName: "exclamationmark.circle").foregroundStyle(.red)
            VStack(alignment: .leading, spacing: 3) {
                Text(headline)
                    .font(.subheadline.weight(.semibold))
                ForEach(hints.filter { !$0.isEmpty }, id: \.self) { Text($0) }
                    .font(.footnote).foregroundStyle(.secondary)
                HerWrap(spacing: 14) {
                    if !message.isEmpty {
                        Button { withAnimation(.snappy(duration: 0.25)) { open.toggle() } } label: {
                            HStack(spacing: 3) {
                                Text("Details")
                                Image(systemName: "chevron.right").font(.caption2.weight(.semibold)).rotationEffect(.degrees(open ? 90 : 0))
                            }
                        }
                        .accessibilityIdentifier("failure-details")
                    }
                    actions()
                }
                .font(.footnote).foregroundStyle(.secondary).buttonStyle(.plain)
                .padding(.top, 6)
                if open { RawMessage(text: message).padding(.top, 4) }
            }
            .frame(maxWidth: .infinity, alignment: .leading)
        }
        .padding(.horizontal, 14).padding(.vertical, 12)
        .background(Palette.fill, in: RoundedRectangle(cornerRadius: 13, style: .continuous))
        .overlay(RoundedRectangle(cornerRadius: 13, style: .continuous).strokeBorder(Palette.separator, lineWidth: 0.5))
        .padding(.top, 6)
        .accessibilityElement(children: .contain)
    }
}

struct FailLine: View {
    let title: String
    let message: String
    @State private var open = false

    var body: some View {
        VStack(alignment: .leading, spacing: 4) {
            Button {
                if !message.isEmpty { withAnimation(.snappy(duration: 0.25)) { open.toggle() } }
            } label: {
                HStack(spacing: 7) {
                    Image(systemName: "exclamationmark.circle")
                    Text(title).multilineTextAlignment(.leading)
                    if !message.isEmpty {
                        Image(systemName: "chevron.right").font(.caption2.weight(.semibold)).rotationEffect(.degrees(open ? 90 : 0))
                    }
                }
                .font(.footnote).foregroundStyle(.red)
            }
            .buttonStyle(.plain)
            if open { RawMessage(text: message).padding(.leading, 21) }
        }
    }
}

private struct RawMessage: View {
    let text: String

    var body: some View {
        Text(text)
            .font(.caption.monospaced()).foregroundStyle(.secondary)
            .textSelection(.enabled)
            .padding(.horizontal, 10).padding(.vertical, 8)
            .frame(maxWidth: .infinity, alignment: .leading)
            .background(Palette.code, in: RoundedRectangle(cornerRadius: 8, style: .continuous))
            .overlay(RoundedRectangle(cornerRadius: 8, style: .continuous).strokeBorder(Palette.separator, lineWidth: 0.5))
    }
}

struct Breathing<Content: View>: View {
    @ViewBuilder let content: () -> Content
    @Environment(\.accessibilityReduceMotion) private var reduceMotion

    var body: some View {
        content().breathes(to: 0.45, duration: 1.2, on: !reduceMotion)
    }
}

/// A quiet Copy button at the foot of a finished turn's reply, aligned with the first character above it.
struct ReplyCopyButton: View {
    let text: String
    @State private var copied = false

    var body: some View {
        Button {
            UIPasteboard.general.string = text
            copied = true
        } label: {
            Image(systemName: copied ? "checkmark" : "doc.on.doc")
                .font(.system(size: 13.5, weight: .medium))
                .foregroundStyle(copied ? Color.green : Color(UIColor.tertiaryLabel))
                .contentTransition(.symbolEffect(.replace))
                .frame(width: 30, height: 28)
                .contentShape(.rect)
        }
        .buttonStyle(.plain)
        .padding(.leading, -7)
        .accessibilityLabel(copied ? Text("Copied") : Text("Copy Reply"))
        .accessibilityIdentifier("reply-copy")
        .task(id: copied) {
            guard copied else { return }
            try? await Task.sleep(for: .seconds(1.5))
            copied = false
        }
    }
}

/// An agent's words in the conversation: natively selectable in place once settled, with Reply, 标记 and 整条消息 › in the edit menu.
private struct AgentWords: View {
    let seq: UInt64
    let text: String
    let live: Bool
    @Environment(\.sessionQuoting) private var quoting

    var body: some View {
        StreamingMarkdownText(text: text, streaming: live, selecting: live ? nil : selection)
            .environment(\.messageMarks, quoting?.marks[seq] ?? [])
            .environment(\.messageFlash, quoting?.flash.flatMap { $0.seq == seq ? $0.text : nil })
            .frame(maxWidth: .infinity, alignment: .leading)
    }

    private var selection: MessageSelecting {
        let can = quoting?.canQuote == true
        return MessageSelecting(reply: can ? { w, p in quote(w, p, mark: false) } : nil,
                                mark: can ? { w, p in quote(w, p, mark: true) } : nil,
                                aside: quoting?.canAskAside == true ? { w, p in quoted(w, p).map { quoting?.aside($0) } } : nil,
                                message: [.copy(text)])
    }

    private func quote(_ words: String, _ partial: Bool, mark: Bool) {
        guard let quoting, let q = quoted(words, partial, mark: mark) else { return }
        if mark { quoting.mark(q) } else { quoting.reply(q) }
    }

    private func quoted(_ words: String, _ partial: Bool, mark: Bool = false) -> QuoteDraft? {
        quoting?.itemID(seq).map { QuoteDraft(ref: $0, own: false, text: words, partial: partial, mark: mark) }
    }
}

// MARK: Explicit deliverables & cardless reply change footnote (docs/session-changes.md §2)

private struct ReplyDeliverablesStack: View {
    @Environment(AppModel.self) private var model
    @Environment(\.sessionFiles) private var envFiles
    @Environment(\.conversationScrollBox) private var scrollBox
    let sessionID: String
    let machineID: String
    let runID: String
    let items: [ReplyDeliverable]
    let changedPaths: [String]?

    private var visibleItems: [(item: ReplyDeliverable, info: Hermesh_Session_V1_ResolvedFile)] {
        guard let files = envFiles else { return [] }
        return items.compactMap { d in
            guard let info = files.info(run: runID, path: d.path), info.kind == .file else {
                return nil
            }
            let effectivePath = info.path.isEmpty ? d.path : info.path
            if d.kind == .md, !effectivePath.hasPrefix("/"), let changedPaths,
               !changedPaths.contains(where: { sameImagePath($0, effectivePath) }) {
                return nil
            }
            return (d, info)
        }
    }

    var body: some View {
        let shown = visibleItems
        Group {
            if !shown.isEmpty {
                DeliverablePillsWrap(spacing: 7) {
                    ForEach(Array(shown.enumerated()), id: \.offset) { _, entry in
                        deliverablePill(entry.item, info: entry.info)
                    }
                }
                .frame(maxWidth: .infinity, alignment: .leading)
                .padding(.top, 3)
                .accessibilityElement(children: .contain)
                .accessibilityIdentifier("reply-deliverables")
            }
        }
        .task(id: "\(runID):\(items.map(\.path).joined(separator: "\u{0}"))") {
            envFiles?.want(run: runID, paths: items.map(\.path))
        }
    }

    private func deliverablePill(_ item: ReplyDeliverable, info: Hermesh_Session_V1_ResolvedFile) -> some View {
        let effectivePath = info.path.isEmpty ? item.path : info.path
        let label = deliverableLabel(effectivePath, resolvedTitle: info.title)
        return Button {
            openDeliverable(path: effectivePath, title: info.title)
        } label: {
            HStack(alignment: .top, spacing: 8) {
                DeliverableIconWell(kind: item.kind, name: effectivePath)
                Text(verbatim: label.text)
                    .font(label.mono ? .system(size: 12.5, weight: .medium, design: .monospaced) : .system(size: 13.5, weight: .medium))
                    .foregroundStyle(.primary)
                    .lineSpacing(2)
                    .lineLimit(2)
                    .multilineTextAlignment(.leading)
                    .padding(.vertical, 1.5)
                    .fixedSize(horizontal: false, vertical: true)
            }
            .padding(.leading, 6.5)
            .padding(.trailing, 11.5)
            .padding(.vertical, 5.5)
            .background(Palette.settledAnswer, in: RoundedRectangle(cornerRadius: 10, style: .continuous))
            .overlay(RoundedRectangle(cornerRadius: 10, style: .continuous).strokeBorder(Palette.settledAnswerBorder, lineWidth: 0.5))
            .shadow(color: Palette.settledAnswerShadow, radius: 1.5, x: 0, y: 0.5)
            .contentShape(.rect)
        }
        .buttonStyle(.plain)
        .accessibilityIdentifier("reply-deliverable-\(fileBaseName(effectivePath))")
    }

    private func openDeliverable(path: String, title: String) {
        guard scrollBox?.allowTap() != false else { return }
        hideKeyboard()
        if model.wide != nil {
            let files = envFiles ?? model.sessionFiles.model(sessionID, api: model.api)
            files.openTab(run: runID, path: path, pageTitle: title)
        } else {
            model.path.append(.sessionFile(sessionID, runID, path, 0, 0))
        }
    }
}

private struct DeliverableIconWell: View {
    @Environment(\.colorScheme) private var colorScheme
    let kind: DeliverableKind
    let name: String

    private var tint: Color {
        let dark = colorScheme == .dark
        switch kind {
        case .html:
            return dark ? Color(red: 0.97, green: 0.55, blue: 0.27) : Color(red: 0.83, green: 0.35, blue: 0.06)
        case .md:
            return dark ? Color(red: 0.47, green: 0.72, blue: 1.0) : Color(red: 0.18, green: 0.41, blue: 0.77)
        case .pdf:
            return dark ? Color(red: 0.94, green: 0.42, blue: 0.45) : Color(red: 0.81, green: 0.20, blue: 0.24)
        case .office, .media:
            return dark ? Color(red: 0.71, green: 0.54, blue: 0.95) : Color(red: 0.49, green: 0.27, blue: 0.77)
        }
    }

    var body: some View {
        ZStack {
            RoundedRectangle(cornerRadius: 6, style: .continuous)
                .fill(tint.opacity(colorScheme == .dark ? 0.14 : 0.11))
            SessionFileIcon(name: name, isDir: false, size: 14)
        }
        .frame(width: 22, height: 22)
        .accessibilityHidden(true)
    }
}

/// Flow layout for deliverable pills: short pills sit side-by-side; long pills cap at container width and wrap up to 2 lines.
private struct DeliverablePillsWrap: Layout {
    var spacing: CGFloat

    func sizeThatFits(proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) -> CGSize {
        let maxW = proposal.width ?? .infinity
        let rows = computeRows(subviews, maxWidth: maxW)
        let width = proposal.width ?? (rows.map(\.width).max() ?? 0)
        let height = rows.reduce(0) { $0 + $1.height } + spacing * CGFloat(max(0, rows.count - 1))
        return CGSize(width: width, height: height)
    }

    func placeSubviews(in bounds: CGRect, proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) {
        let rows = computeRows(subviews, maxWidth: bounds.width)
        var y = bounds.minY
        for row in rows {
            var x = bounds.minX
            for item in row.items {
                subviews[item.index].place(at: CGPoint(x: x, y: y), proposal: ProposedViewSize(item.size))
                x += item.size.width + spacing
            }
            y += row.height + spacing
        }
    }

    private struct MeasuredItem {
        let index: Int
        let size: CGSize
    }

    private struct Row {
        var items: [MeasuredItem]
        var width: CGFloat
        var height: CGFloat
    }

    private func computeRows(_ subviews: Subviews, maxWidth: CGFloat) -> [Row] {
        var rows: [Row] = []
        for (i, v) in subviews.enumerated() {
            let ideal = v.sizeThatFits(.unspecified)
            let size: CGSize
            if maxWidth.isFinite && ideal.width > maxWidth {
                let fitted = v.sizeThatFits(ProposedViewSize(width: maxWidth, height: nil))
                size = CGSize(width: min(fitted.width, maxWidth), height: fitted.height)
            } else {
                size = ideal
            }
            let item = MeasuredItem(index: i, size: size)
            if let last = rows.last, last.width + spacing + size.width <= maxWidth {
                rows[rows.count - 1] = Row(
                    items: last.items + [item],
                    width: last.width + spacing + size.width,
                    height: max(last.height, size.height)
                )
            } else {
                rows.append(Row(items: [item], width: size.width, height: size.height))
            }
        }
        return rows
    }
}
