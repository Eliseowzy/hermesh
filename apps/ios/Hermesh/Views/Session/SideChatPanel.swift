import HermeshKit
import HermeshProto
import HermeshSessions
import SwiftUI

// A session's side chat (docs/side-chat.md §10): questions asked beside the session, answered by an agent that knows how
// far it is and only reads. A sheet over the session, or in the side panel where the screen is wide, drawn with the
// conversation's own rows and box.

/// What this device keeps of a session's side chat: what the next question quotes, the model chosen, questions on their
/// way, and the conversation as last read. The conversation itself is its machine's.
@Observable @MainActor final class SideChatState {
    struct Sent: Identifiable {
        let id = UUID()
        let text: String
        let attachments: [Hermesh_Session_V1_AttachmentRef]
        let quotes: [QuoteDraft]
        /// The run it became: shown until the conversation has it.
        var run = ""
    }

    let mainID: String
    /// The session it is beside. Once that tells of a side chat, what it says is what there is: none, when another
    /// device cleared it.
    var main = Session() {
        didSet {
            if main.hasSideChat { opened = "" } else if opened.isEmpty { projection = nil }
        }
    }
    var providers: [Hermesh_Session_V1_ProviderInstance] = []
    var projectAgents: [String] = []
    var quotes: [QuoteDraft] = []
    /// Chosen here for the next question.
    var selection: Hermesh_Session_V1_ModelSelection?
    private(set) var sent: [Sent] = []
    /// Its box is to have the keyboard once it shows.
    var keyboard = false
    /// A question asked from the session's box that could not be sent, to go in this one.
    var unsent = ""
    /// What went wrong while its sheet is up: the app's own alert, under the sheet, would close it.
    var problem: String?
    @ObservationIgnored var covering = false
    private(set) var projection: Hermesh_Session_V1_SessionProjection?
    private(set) var following = false
    /// Its session, from this device opening it until the session it is beside tells of it.
    private var opened = ""
    let quoting = SessionQuoting()
    @ObservationIgnored fileprivate let cache = SessionRenderCache()
    @ObservationIgnored private var last: Task<Void, Never>?
    @ObservationIgnored var close: () -> Void = {}
    @ObservationIgnored var openURL: (URL) -> OpenURLAction.Result = { _ in .systemAction }

    private init(_ mainID: String) {
        self.mainID = mainID
        quoting.sideChat = true
        quoting.itemID = { [weak self] row in transcriptItemSeq(row).flatMap { seq in self?.projection?.items.first { $0.seq == seq }?.itemID } }
    }

    private static var all: [String: SideChatState] = [:]
    static func of(_ mainID: String) -> SideChatState {
        if let s = all[mainID] { return s }
        let s = SideChatState(mainID)
        all[mainID] = s
        return s
    }

    var id: String { main.sideChat.sessionID.isEmpty ? opened : main.sideChat.sessionID }
    var draftKey: String { ComposerDraftStore.key(sessionID: "\(mainID):side") }

    /// Cleared: the next question starts a new one.
    func forget() {
        opened = ""
        main.clearSideChat()
        projection = nil
        sent = []
        quotes = []
        selection = nil
    }

    /// Asks, in the side chat the first question makes. Questions go out one after another; one that could not be sent
    /// is thrown, no longer shown as sent.
    func ask(_ text: String, attachments: [Hermesh_Session_V1_AttachmentRef] = [], api: AppAPI) async throws {
        let q = Sent(text: text, attachments: attachments, quotes: quotes)
        quotes = []
        sent.append(q)
        let before = last
        let job = Task { @MainActor in
            await before?.value
            if id.isEmpty { opened = try await api.openSideChat(mainID).sessionID }
            var r = Hermesh_Session_V1_DispatchMessageRequest()
            r.commandID = UUID().uuidString
            r.sessionID = id
            r.text = q.text
            r.attachments = q.attachments
            r.quotes = q.quotes.map(\.messageQuote)
            if let selection { r.modelSelection = selection }
            return try await api.dispatchMessage(r).run.runID
        }
        last = Task { _ = try? await job.value }
        do {
            let run = try await job.value
            if let i = sent.firstIndex(where: { $0.id == q.id }) { sent[i].run = run }
            settle()
        } catch {
            sent.removeAll { $0.id == q.id }
            if quotes.isEmpty { quotes = q.quotes }
            throw error
        }
    }

    func report(_ error: Error, _ model: AppModel) {
        guard covering else { return model.report(error) }
        problem = (error as? APIError)?.message ?? error.localizedDescription
    }

    /// Those the conversation has by now are not shown twice.
    private func settle() {
        let runs = Set(projection?.runs.map(\.runID) ?? [])
        if sent.contains(where: { runs.contains($0.run) }) { sent.removeAll { runs.contains($0.run) } }
    }

    private static let page: UInt32 = 80
    @ObservationIgnored private var follows = 0

    /// Follows the conversation while it is on screen.
    func follow(_ side: String, api: AppAPI) async {
        var failures = 0
        // Its sheet closed and opened again: the one before may end after this one follows.
        follows += 1
        let mine = follows
        defer { if mine == follows { following = false } }
        while !Task.isCancelled {
            do {
                let first = try await api.getSession(side, compact: true, itemLimit: Self.page)
                guard !Task.isCancelled else { return }
                let same = projection?.session.sessionID == side ? projection : nil
                if !first.fromCache || same == nil {
                    projection = mergeSessionProjectionPage(existing: same, incoming: first.projection).projection
                    settle()
                }
                guard !first.fromCache else { throw APIError(code: "unavailable", message: "waiting for session from machine") }
                following = true
                let events = api.subscribeSessionBatched(side, afterSeq: projection?.session.progress.lastEventSeq ?? 0)
                defer { events.cancel() }
                for try await batch in events {
                    failures = 0
                    projection = applySessionEventBatch(batch, to: projection)
                    settle()
                    // As the session's page: laid out a dozen times a second, not at every token.
                    try await Task.sleep(for: .milliseconds(80))
                }
            } catch let e as APIError where e.code == "not_found" {
                return // Cleared, here or on another device.
            } catch {}
            guard mine == follows else { return }
            following = false
            failures += 1
            try? await Task.sleep(for: .seconds(min(30, 1 << min(5, failures - 1))))
        }
    }

    @ObservationIgnored private var loadingEarlier = false
    func earlier(api: AppAPI) async {
        guard !loadingEarlier, let p = projection, p.hasEarlierItems, let first = p.items.first?.seq else { return }
        loadingEarlier = true
        defer { loadingEarlier = false }
        guard let res = try? await api.getSession(p.session.sessionID, compact: true, itemLimit: Self.page, beforeItemSeq: first),
              projection?.items.first?.seq == first else { return }
        projection = mergeSessionProjectionPage(existing: projection, incoming: res.projection, beforeItemSeq: first).projection
    }
}

struct SideChatPanel: View {
    @Environment(AppModel.self) private var model
    @Environment(\.scenePhase) private var phase
    let side: SideChatState
    /// Over the session, which it hides: what that does, and what it waits for, is said here.
    let sheet: Bool

    @State private var draft = ""
    @State private var focused = false
    @State private var pickingModel = false
    @State private var clearing = false
    @State private var stopping = ""
    @State private var spoken = 0
    @State private var atEnd = true
    @State private var position = ScrollPosition(edge: .bottom)
    @State private var scrollBox = ConversationScrollBox()

    private var main: Session { side.main }
    private var session: Session? { side.projection?.session }
    private var archived: Bool { main.status == .archived }
    private var machine: Machine? { model.machines.first { $0.machineID == main.machineID } }
    private var reachable: Bool {
        machine.map { $0.local || (model.status.relayConnected && $0.online && $0.unreachable.isEmpty) } ?? false
    }
    private var running: Bool { [.queued, .preparing, .running].contains(session?.status) }
    private var asked: Bool { main.sideChat.turnCount > 0 || side.projection?.items.isEmpty == false }

    var body: some View {
        VStack(spacing: 0) {
            header
            if sheet, main.status == .waitingInput, !main.pendingRequestID.isEmpty { mainWaits }
            conversation
        }
        .background(Color(uiColor: .systemBackground).ignoresSafeArea())
        .accessibilityElement(children: .contain)
        .accessibilityIdentifier("side-chat")
        .task(id: "\(side.id)/\(!model.isBackgroundPaused)") {
            guard !side.id.isEmpty, !model.isBackgroundPaused, let api = model.api else { return }
            await side.follow(side.id, api: api)
        }
        .task(id: "\(session?.finishedTurns ?? 0)/\(phase == .active)") { await seen() }
        .onAppear {
            draft = model.drafts.draft(for: side.draftKey).text
            side.covering = sheet
            takeUnsent()
            type()
        }
        .onDisappear { side.covering = false }
        .onChange(of: side.keyboard) { type() }
        .onChange(of: side.unsent) { takeUnsent() }
        .onChange(of: draft) { _, next in model.drafts.save(ComposerDraft(text: next), for: side.draftKey) }
        .sheet(isPresented: $pickingModel) { modelSheet }
        .alert("Something went wrong", isPresented: Binding(get: { side.problem != nil }, set: { if !$0 { side.problem = nil } })) {
            Button("OK", role: .cancel) {}
        } message: { Text(side.problem ?? "") }
        .onChange(of: side.problem != nil) { _, wrong in if wrong { Haptic.error.play() } }
    }

    // MARK: The top

    private var header: some View {
        HStack(spacing: 8) {
            Menu {
                if !archived {
                    Button("Turn into a Session", systemImage: "arrow.up.forward.square") { promote() }
                        .accessibilityIdentifier("side-promote")
                    Divider()
                }
                Button("Clear Side Chat", systemImage: "trash", role: .destructive) { clearing = true }
                    .accessibilityIdentifier("side-clear")
            } label: {
                BarIcon(systemImage: "ellipsis")
            }
            .buttonStyle(.plain)
            .disabled(!asked)
            .opacity(asked ? 1 : 0.4)
            .accessibilityLabel(Text("Side Chat Menu"))
            .accessibilityIdentifier("side-more")
            .confirmationDialog("Clear this side chat?", isPresented: $clearing, titleVisibility: .visible) {
                Button("Clear Side Chat", role: .destructive) { clear() }.accessibilityIdentifier("side-clear-confirm")
            } message: {
                Text("Its questions and answers are deleted and can’t be restored. The main conversation isn’t affected.")
            }
            Spacer(minLength: 0)
            VStack(spacing: 1) {
                Text("Side Chat").font(.subheadline.weight(.semibold))
                Text(sheet ? mainStatus : String(localized: "Read-only")).font(.caption2).foregroundStyle(.secondary)
                    .accessibilityIdentifier("side-main-status")
            }
            .lineLimit(1)
            Spacer(minLength: 0)
            Button { side.close() } label: { BarIcon(systemImage: "xmark") }
                .buttonStyle(.plain)
                .accessibilityLabel(Text("Close"))
                .accessibilityIdentifier("side-close")
        }
        .padding(.horizontal, 16).padding(.top, sheet ? 16 : 8).padding(.bottom, 6)
    }

    private var mainStatus: String {
        switch main.status {
        case .queued, .preparing, .running: String(localized: "The main chat is working")
        case .waitingInput: String(localized: "The main chat is waiting for you")
        default: String(localized: "The main chat is done")
        }
    }

    private var mainWaits: some View {
        Button { side.close() } label: {
            HStack(spacing: 8) {
                Image(systemName: "exclamationmark.triangle.fill")
                Text("The main chat is waiting for you").multilineTextAlignment(.leading)
                Spacer(minLength: 0)
                Image(systemName: "chevron.right").font(.caption.weight(.semibold))
            }
            .font(.subheadline)
            .foregroundStyle(Color.orange)
            .padding(.horizontal, 14).frame(minHeight: 44)
            .background(Color.orange.opacity(0.14), in: RoundedRectangle(cornerRadius: 14, style: .continuous))
            .contentShape(.rect)
        }
        .buttonStyle(.plain)
        .padding(.horizontal, 14).padding(.bottom, 6)
        .accessibilityIdentifier("side-main-waits")
    }

    // MARK: The conversation

    private var conversation: some View {
        let memo = side.cache.resolve(side.projection, sessionID: side.id, running: running)
        let files = model.sessionFiles.model(side.mainID, api: model.api)
        let empty = memo.steps.isEmpty && side.sent.isEmpty
        return ScrollView {
            VStack(alignment: .leading, spacing: 13) {
                if empty { blank }
                if let s = session {
                    ForEach(Array(memo.steps.enumerated()), id: \.element.id) { i, step in
                        StepView(step: ofNow(step), session: s, previousTurn: memo.previousTurns[i], live: memo.writing.contains(step.id), copyText: memo.replies[step.id]).equatable()
                    }
                }
                ForEach(side.sent) { q in
                    PromptBubble(text: q.text, sent: nil, attachments: q.attachments, sessionID: side.id, machineID: main.machineID, faded: true, quotes: q.quotes.map(\.messageQuote)) { EmptyView() }
                }
                ConnectionLine(machine: machine, linkUp: reachable && (side.following || side.id.isEmpty), work: work)
                if let s = session, let f = sessionFailure(s) {
                    FailedCard(headline: failureHeadline(f.kind, agent: agentTitle(s.agent), failure: f), hints: [failureAdvice(f)], message: f.message) { EmptyView() }
                }
            }
            .environment(\.sessionFiles, files)
            .environment(\.sessionQuoting, side.quoting)
            .environment(\.openURL, OpenURLAction { url in scrollBox.allowTap() ? side.openURL(url) : .handled })
            .frame(maxWidth: .infinity, alignment: .leading)
            .padding(.horizontal, 20).padding(.top, 13).padding(.bottom, 21)
            .environment(\.conversationScrollBox, scrollBox)
            .background(ConversationScrollFinder(box: scrollBox))
        }
        .onScrollGeometryChange(for: Bool.self) { g in
            !atEnd && g.contentOffset.y + g.contentInsets.top < g.containerSize.height
        } action: { _, nearTop in
            if nearTop, let api = model.api { Task { await side.earlier(api: api) } }
        }
        .keyboardAwayOnTap()
        .followsEnd(id: side.id, ready: side.id.isEmpty || side.projection != nil,
                    contentVersion: "\(memo.steps.count):\(memo.steps.last?.id ?? 0):\(side.sent.count):\(running)",
                    spoken: spoken, atEnd: $atEnd, position: $position, scrollBox: scrollBox) {
            if !archived { box.padding(.bottom, 4) }
        }
        .overlay(alignment: .bottom) {
            // Said here while this covers the page's own.
            if sheet, let t = model.toast { ToastView(toast: t) { model.toast = nil }.padding(.bottom, 8) }
        }
        .scrollDismissesKeyboard(.interactively)
    }

    /// Its files are the session's, as they are now: a side chat changes none, and has no versions of its own.
    private func ofNow(_ step: Step) -> Step {
        if case .item(.agent(let seq, let text, _)) = step { return .item(.agent(seq: seq, text: text, runID: "")) }
        return step
    }

    private var work: SessionWorkStatus? {
        guard running || !side.sent.isEmpty else { return nil }
        let p = side.projection
        let run = p?.runs.first { $0.runID == session?.activeRunID }
        return SessionWorkStatus(text: sessionFocusText(p) ?? String(localized: "Working…"), since: run.flatMap { dateOf($0.startedAt, set: $0.hasStartedAt) },
                                 thinkingText: liveReasoningText(p))
    }

    /// Before the first question: what a side chat is, and what may be asked.
    @ViewBuilder private var blank: some View {
        if asked {
            ProgressView().frame(maxWidth: .infinity).padding(.top, 60)
        } else {
            VStack(alignment: .leading, spacing: 8) {
                Text("Ask anything without interrupting").font(.title3.weight(.semibold))
                Text("The side chat knows where the main conversation stands and can read the project’s files, but it changes nothing.")
                    .font(.subheadline).foregroundStyle(.secondary).padding(.bottom, 6)
                if side.quotes.isEmpty, !archived {
                    ForEach([String(localized: "How far along is it now?"), String(localized: "What has changed so far?"), String(localized: "Anything missed or risky?")], id: \.self) { q in
                        Button { ask(q) } label: {
                            Text(verbatim: q).font(.subheadline).padding(.horizontal, 14).frame(minHeight: 44)
                                .background(Palette.fill, in: RoundedRectangle(cornerRadius: 13, style: .continuous))
                        }
                        .buttonStyle(.plain)
                        .disabled(!reachable)
                    }
                }
            }
            .frame(maxWidth: .infinity, alignment: .leading)
            .padding(.top, 28)
            .accessibilityElement(children: .contain)
            .accessibilityIdentifier("side-blank")
        }
    }

    // MARK: The box

    private var selection: Hermesh_Session_V1_ModelSelection {
        side.selection ?? (session?.hasModelSelection == true ? session!.modelSelection : main.modelSelection)
    }

    private var box: some View {
        let ready = reachable && (!draft.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty || !side.quotes.isEmpty)
        return VStack(alignment: .leading, spacing: 6) {
            if !side.quotes.isEmpty {
                QuotesAbove(quotes: Binding(get: { side.quotes }, set: { side.quotes = $0 }), name: "", head: String(localized: "From the main chat")) { _ in }
                    .padding(.trailing, 4)
            }
            ComposerTextView(placeholder: placeholder, text: $draft, isFocused: $focused, minLines: 1, maxLines: 6)
                .padding(.vertical, 8).padding(.leading, 10)
                .accessibilityIdentifier("side-composer")
            HStack(spacing: 8) {
                modelButton
                Spacer(minLength: 0)
                if running {
                    Button { stop() } label: {
                        Image(systemName: "stop.fill").font(.footnote).frame(width: 36, height: 36).background(Palette.fill2, in: .circle)
                    }
                    .tint(.primary)
                    .accessibilityLabel(Text("Stop"))
                    .accessibilityIdentifier("side-stop")
                }
                Button { ask(draft.trimmingCharacters(in: .whitespacesAndNewlines)) } label: {
                    Image(systemName: "arrow.up").font(.body.weight(.semibold)).frame(width: 36, height: 36)
                        .foregroundStyle(.white)
                        .background(Color("AccentColor").opacity(ready ? 1 : 0.4), in: .circle)
                }
                .disabled(!ready)
                .accessibilityLabel(Text("Send"))
                .accessibilityIdentifier("side-send")
            }
        }
        .padding(6)
        .glassEffect(.regular, in: RoundedRectangle(cornerRadius: 24, style: .continuous))
        .keyboardAwayOnFlickDown()
        .padding(.horizontal, 12)
    }

    private var placeholder: String {
        if !reachable { return String(localized: "\(model.machineName(main.machineID)) is offline, so you can’t ask right now") }
        if !side.quotes.isEmpty { return String(localized: "What about this part?") }
        return asked ? String(localized: "Ask more…") : String(localized: "Ask something…")
    }

    private var modelButton: some View {
        let m = modelEntry(side.providers, selection)
        return Button { pickingModel = true } label: {
            HStack(spacing: 6) {
                AgentLogo(id: selection.instanceID, size: 16)
                Text(verbatim: m.map { $0.shortName.isEmpty ? $0.name : $0.shortName } ?? String(localized: "Model")).lineLimit(1)
                Image(systemName: "chevron.down").font(.caption2.weight(.semibold)).foregroundStyle(.tertiary)
            }
            .font(.subheadline)
            .padding(.horizontal, 11).frame(height: 36)
            .background(Palette.fill2, in: Capsule())
        }
        .tint(.primary)
        .accessibilityIdentifier("side-model")
    }

    private var modelSheet: some View {
        ModelSheet(providers: side.providers.filter(\.capabilities.sideChat),
                   selection: Binding(get: { selection }, set: { next in
                       let was = selection.instanceID
                       side.selection = next
                       // Another agent has no memory of the conversation of its own.
                       if next.instanceID != was, next.instanceID != main.modelSelection.instanceID {
                           model.show(String(localized: "Switched to \(agentTitle(next.instanceID)), which sees a summary of the main conversation"))
                       }
                   }),
                   projection: nil, hasActiveBackgroundTasks: false, continuing: false, stale: false, preferredEffort: nil,
                   machineName: model.machineName(main.machineID), projectAgents: side.projectAgents,
                   levelTitle: effortTitle, onExplicitEffort: { _ in }) { _ in }
    }

    // MARK: Doing

    private func type() {
        guard side.keyboard else { return }
        side.keyboard = false
        focused = true
    }

    private func takeUnsent() {
        guard !side.unsent.isEmpty else { return }
        if draft.isEmpty { draft = side.unsent }
        side.unsent = ""
    }

    private func ask(_ text: String) {
        guard let api = model.api, !text.isEmpty || !side.quotes.isEmpty else { return }
        if text == draft.trimmingCharacters(in: .whitespacesAndNewlines) { draft = "" }
        focused = false
        hideKeyboard()
        spoken += 1
        Task {
            do {
                try await side.ask(text.isEmpty ? String(localized: "Explain this part.") : text, api: api)
            } catch {
                side.report(error, model)
                if draft.isEmpty { draft = text }
            }
        }
    }

    private func stop() {
        let run = session?.activeRunID ?? ""
        let force = !run.isEmpty && stopping == run
        stopping = run
        Task { _ = try? await model.api?.interrupt(side.id, force: force) }
    }

    private func promote() {
        guard let api = model.api, !side.id.isEmpty else { return }
        Task {
            do {
                let res = try await api.forkSession(.with { $0.sourceSessionID = side.id })
                side.close()
                model.noteStarted(res.session)
                model.open(.session(res.session.sessionID))
                model.show(String(localized: "Turned into a session"))
            } catch {
                side.report(error, model)
            }
        }
    }

    private func clear() {
        guard let api = model.api, !side.id.isEmpty else { return }
        Task {
            do {
                try await api.delete(side.id)
                side.forget()
            } catch {
                side.report(error, model)
            }
        }
    }

    private func seen() async {
        guard phase == .active, let s = session, s.finishedTurns > main.sideChat.seenTurns else { return }
        try? await model.api?.markSeen(s.sessionID, turns: s.finishedTurns)
    }
}
