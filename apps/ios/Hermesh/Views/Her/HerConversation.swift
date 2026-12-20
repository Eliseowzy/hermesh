import HermeshHer
import HermeshKit
import HermeshProto
import HermeshSessions
import QuickLook
import SwiftUI

/// The conversation with Her (the Mac's Conversation.tsx): the owner's
/// messages on the right in the blue bubble, what Her sent on the left in
/// hers, and under it the composer, or an approval Her waits for. Her says
/// only what she sends. Offline, what was read stays readable, and what is
/// written meanwhile waits on this iPhone.
struct HerConversation: View {
    @Environment(AppModel.self) private var model
    let chat: HerChat
    let machine: HerMachine
    let state: HerEnvState
    var archived = false
    /// Her's page, not a task's conversation: another environment with something unread says so above the box.
    var elsewhere = false
    /// Whether the conversation shows its end, so it follows what comes.
    @State private var atEnd = true
    @State private var scrolling = false
    @State private var animating = false
    @State private var position = ScrollPosition(edge: .bottom)
    @State private var alignTask: Task<Void, Never>?
    /// Whether it was scrolled well up from its end, where a button brings it back.
    @State private var far = HerFar()
    /// The top shows, where earlier messages are read.
    @State private var topSeen = false
    /// The top is less than two screens away: earlier messages are read before it shows (as on the Mac).
    @State private var nearTop = false
    /// The conversation's scroll view, to keep what is in sight where it is as earlier messages are put above it.
    @State private var scrollView = ConversationScrollBox()
    @Environment(\.accessibilityReduceMotion) private var still
    /// A file Her sent, brought here for Quick Look to preview and save.
    @State private var preview: URL?
    /// Markdown or code Her sent, brought here to read on a page of the app's.
    @State private var page: HerFileText?
    /// The message a scheduled task's run page brought into view, or one a reply quotes, marked a moment.
    @State private var marked: String?
    /// The message whose text is being selected from, to reply to a part of it (docs/her-reply.md §3.3).
    @State private var selecting: HerSelecting?

    /// No model works there: Her's onboarding, the app speaking for her, until the conversation opens on one.
    private var noModel: Bool { state == .noModel || chat.noModel }

    /// The model the conversation opened on, once it did (however one was connected).
    private var openedModel: String? { state == .ready && chat.convUp && !chat.noModel ? chat.live?.model : nil }

    var body: some View {
        let said = chat.session.map(herChat) ?? []
        let waiting = chat.bot.map { herOutbox(sending: chat.sending, waiting: chat.waiting, botID: $0.id, conversation: chat.conversation ?? "", said: said) } ?? []
        let place = herOnboardingPlace(chat.isMainConversation ? chat.flow : nil, noModel: chat.isMainConversation && noModel, session: chat.session?.sessionID, last: (said + waiting).last?.key)
        let rows = herWithOnboarding(said + waiting, place, at: chat.flow?.at ?? .now)
        let busy = chat.live.flatMap(herBusyBubble)
        let asking = chat.convUp ? chat.live.flatMap(herPendingApproval) : nil
        FollowingConnection(machine: machine, linkUp: herLinkUp(chat, state: state), chat: chat, state: state) { link, openDiagnostics in
            // The machine offline is the capsule's to say (docs/her-team.md §17); the link's own troubles stay here.
            let notice = link == .offline ? nil : link
            ScrollViewReader { proxy in
                ScrollView {
                    HerRows(chat: chat, rows: rows, earlier: chat.live?.before != nil, busy: busy, notice: notice,
                            openDiagnostics: openDiagnostics, machine: machine, marked: marked,
                            topSeen: $topSeen, preview: $preview, page: $page, selecting: $selecting)
                        .equatable()
                        .environment(\.conversationScrollBox, scrollView)
                        .background(HerScrollFinder(box: scrollView) { scheduleAlign() })
                }
                // A page read while the top is still near: the next one.
                .onChange(of: chat.live?.before) { if topSeen || nearTop { Task { await chat.earlier() } } }
                // Opened again (or for the first time) while the top is near: what could not be read then, now.
                .onChange(of: chat.convUp) { if chat.convUp, topSeen || nearTop { Task { await chat.earlier() } } }
                // A run's message, asked for from its page: brought into view and marked a moment.
                .onChange(of: chat.revealRun, initial: true) {
                    guard let run = chat.revealRun else { return }
                    chat.revealRun = nil
                    guard let key = rows.first(where: { $0.source?.runID == run })?.key else { return }
                    reveal(key, in: proxy, after: .milliseconds(450))
                }
                // The message a reply quotes, asked for from its quote: the same. One that is not among those read
                // here (earlier history) says so.
                .onChange(of: chat.revealMessage, initial: true) {
                    guard let key = chat.revealMessage else { return }
                    chat.revealMessage = nil
                    guard rows.contains(where: { $0.key == key }) else { return model.show(String(localized: "The message this replies to isn’t here anymore")) }
                    reveal(key, in: proxy, after: .zero)
                }
                // As a session's page: open at the end, and stay there as it grows unless the owner scrolled up.
                .scrollPosition($position)
                .defaultScrollAnchor(.bottom, for: .initialOffset)
                // Earlier messages are read while the top is still two screens away (read only once the top showed, the
                // page was at its very top, pulled past it even, and stayed there, showing the page just read and reading the
                // next, to the first message).
                .onScrollGeometryChange(for: Bool.self) {
                    $0.containerSize.height > 0 && $0.contentSize.height > 0
                        && (!atEnd || $0.contentSize.height <= 3 * $0.containerSize.height)
                        && $0.contentOffset.y + $0.contentInsets.top < 2 * $0.containerSize.height
                } action: { _, near in
                    nearTop = near
                    if near { Task { await chat.earlier() } }
                }
                // Put above what was first, they push what is in sight down by as much as they take: unless the end is
                // followed, it is scrolled as far again, in the layout that puts them there. On the scroll view itself: that takes it while the finger is
                // still on the page or it is still gliding, where a scroll asked of SwiftUI then (ScrollPosition, a
                // ScrollViewReader's) was dropped, and what was in sight went a page away.
                .onScrollGeometryChange(for: HerGrowth.self) { HerGrowth(first: said.first?.key, height: $0.contentSize.height) } action: { was, now in
                    guard !atEnd, was.first != now.first, let first = was.first, said.contains(where: { $0.key == first }), now.height > was.height,
                          let view = scrollView.view else { return }
                    view.contentOffset.y += now.height - was.height
                }
                .onScrollPhaseChange { oldPhase, newPhase, context in
                    let active = newPhase == .interacting || newPhase == .decelerating
                    let wasActive = oldPhase == .interacting || oldPhase == .decelerating
                    scrolling = active
                    animating = newPhase == .animating
                    let g = context.geometry
                    let d = fromEnd(g)
                    if active || wasActive {
                        if d >= 80 { atEnd = false } else if !active { atEnd = true }
                    } else if oldPhase == .animating && newPhase == .idle && d >= 80 {
                        atEnd = false
                    }
                    if g.containerSize.height > 0 && g.contentSize.height > g.containerSize.height {
                        if d <= 10 {
                            far.up = false
                        } else if d > 20 && (active || wasActive || !atEnd) {
                            far.up = true
                        }
                    } else {
                        far.up = false
                    }
                }
                .onScrollGeometryChange(for: Bool.self) { fromEnd($0) < 80 } action: { _, end in
                    if userInteracting { atEnd = end }
                }
                .onScrollGeometryChange(for: Int.self) { g in
                    guard g.containerSize.height > 0, g.contentSize.height > g.containerSize.height else { return 0 }
                    let d = fromEnd(g)
                    return d > 20 ? 2 : (d <= 10 ? 0 : 1)
                } action: { was, zone in
                    if zone == 0 {
                        far.up = false
                    } else if zone == 2, userInteracting || !atEnd || (animating && was < 2) {
                        far.up = true
                    }
                }
                // As it grows, and as less of it shows (the keyboard comes up, or top/bottom bars settle): what was last stays in view,
                // and if an idle snapshot reload shrank content while scrolled up, keep offset clamped within bounds.
                .onScrollGeometryChange(for: [CGFloat].self) {
                    [$0.contentSize.height, $0.containerSize.height, $0.contentInsets.top, $0.contentInsets.bottom]
                } action: { _, _ in
                    alignScroll()
                }
                .onScrollGeometryChange(for: Bool.self, of: scrolledAway) { _, away in far.away = away }
                .onAppear { scheduleAlign() }
                .onDisappear {
                    alignTask?.cancel()
                    alignTask = nil
                }
                .onChange(of: rows.count) { scheduleAlign() }
                .onChange(of: rows.last?.key) { scheduleAlign() }
                // The connection's bubble at the foot comes and goes with an animation: once it has settled, what
                // was last is still in view, above the row and the box (not under them).
                .onChange(of: notice) { alignAfterGrowing() }
                .scrollDismissesKeyboard(.interactively)
                .keyboardAwayOnTap()
                .overlay {
                    if rows.isEmpty && busy == nil {
                        HerEmpty(chat: chat, machine: machine, loading: noModel || (chat.session == nil && state == .ready),
                                 notice: notice, openDiagnostics: openDiagnostics)
                    }
                }
                // The machines over the box (docs/her-team.md §17): an inset of its own, not part of the bar, so the
                // bar's soft edge stays on the box alone and what scrolls under this row is not blurred; and "to the
                // end", laid out past it, keeps its place over the box.
                .safeAreaInset(edge: .bottom, spacing: 0) {
                    if !archived && asking == nil {
                        VStack(spacing: 0) {
                            if let f = chat.putAway { HerPutAway(chat: chat, file: f) { reopen(f) } }
                            if elsewhere { HerEnvBar(machine: machine, far: far) }
                        }
                        .readingColumn(ReadingWidth.composer)
                        .animation(.easeOut(duration: 0.22), value: chat.putAway?.readingKey)
                    }
                }
                .overlay(alignment: .bottom) {
                    if !archived {
                        HerToEnd(far: far) {
                            atEnd = true
                            if still { far.up = false }
                            withAnimation(still ? nil : .smooth) { position.scrollTo(edge: .bottom) }
                        }
                    }
                }
                .scrollEdgeEffectHidden(false, for: .bottom)
                .scrollEdgeEffectStyle(.soft, for: .bottom)
                .safeAreaBar(edge: .bottom) {
                    if !archived {
                        if let asking {
                            HerApprovalPanel(chat: chat, approval: asking.approval, agent: asking.agent, waiting: asking.waiting).id(asking.approval.callID)
                                .readingColumn(ReadingWidth.composer)
                        } else {
                            HerComposer(chat: chat, machine: machine, state: state, noModel: noModel)
                                .readingColumn(ReadingWidth.composer)
                        }
                    }
                }
                .background(Color(.systemBackground))
            }
        }
        .quickLookPreview($preview)
        .sheet(item: $page) { t in
            HerFilePage(file: t, start: t.file.flatMap { chat.places[$0.readingKey] }) { at, how in
                guard let f = t.file else { return }
                if let at { chat.leave(f, at: at) }
                // Put away part way, a row over the box brings it back; closed, or read to its end, nothing stays.
                let end = (chat.places[f.readingKey] ?? 0) >= herReadEnd
                switch how {
                case .putAway: chat.putAway = end ? nil : f
                case .closed: if chat.putAway?.readingKey == f.readingKey { chat.putAway = nil }
                case .background: break
                }
            }
        }
        .sheet(item: $selecting) { from in
            HerSelectText(text: from.text) { picked in chat.reply(herQuote(ref: from.id, own: from.own, whole: from.text, selected: picked)) }
        }
        .sheet(item: Binding(get: { chat.marking }, set: { chat.marking = $0 })) { q in
            MarkSheet(quote: q, name: chat.bot?.name ?? "Her") { chat.keepMark(q, note: $0) }
        }
        .onChange(of: preview != nil || page != nil || selecting != nil) { _, on in if on { hideKeyboard() } }
        // Where the owner left off in her files, on any device: read again when her row says a place moved.
        .task(id: "\(chat.bot?.id ?? "")\u{0}\(chat.bot?.readingLatest ?? 0)\u{0}\(chat.envUp)") {
            if let bot = chat.bot?.id { await chat.loadPlaces(bot: bot) }
        }
        // Her's onboarding: begun when her says no model works there, or HerStatus says so for a while (it says
        // Her runs a moment before her has listed her models); done once the conversation opens on a model.
        .task(id: state == .noModel) {
            guard state == .noModel else { return }
            try? await Task.sleep(for: .seconds(3))
            if !Task.isCancelled { chat.beginOnboarding() }
        }
        .onChange(of: chat.noModel, initial: true) { if chat.noModel { chat.beginOnboarding() } }
        // A choice in the onboarding is the owner's word: the conversation goes to its end, where Her answers it
        // (a key's field, say), even when the owner had scrolled up to a long list's first choices.
        .onChange(of: chat.flow?.said.filter(\.byOwner).count ?? 0) { _, chose in
            if chose > 0 {
                atEnd = true
                position.scrollTo(edge: .bottom)
            }
        }
        // So is a message sent, or an answer tapped: it shows at the end, wherever the owner had scrolled to.
        .onChange(of: chat.spoken) {
            if let sv = scrollView.view, sv.isDecelerating {
                sv.setContentOffset(sv.contentOffset, animated: false)
            }
            scrolling = false
            animating = false
            atEnd = true
            far.away = false
            far.up = false
            scheduleAlign()
        }
        .onChange(of: openedModel) {
            if let m = openedModel { chat.flow?.finish(model: m, session: chat.live?.sessionID, after: said.last?.key, at: .now) }
        }
    }
}

extension HerConversation {
    private var userInteracting: Bool {
        guard let sv = scrollView.view else { return scrolling }
        return scrolling || sv.isTracking || sv.isDragging || sv.isDecelerating
    }

    /// Ensures the underlying UIScrollView sits at `.bottom` while `atEnd` is true (or within valid content bounds
    /// if a shorter snapshot replaced earlier history while scrolled up), even when SwiftUI drops a redundant
    /// `ScrollPosition(edge: .bottom)` or re-attaches the scroll view across windows/tabs.
    /// The file put away, opened again where it was left.
    private func reopen(_ f: HerFile) {
        Task { await openHerFile(chat: chat, path: f.path, snapshot: f.snapshot, file: f, preview: $preview, page: $page) }
    }

    private func alignScroll() {
        guard !userInteracting else { return }
        if atEnd {
            position.scrollTo(edge: .bottom)
        }
        guard !animating, let sv = scrollView.view, sv.window != nil, sv.bounds.height > 0, sv.contentSize.height > 0 else { return }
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

    private func scheduleAlign() {
        alignTask?.cancel()
        alignScroll()
        alignTask = Task { @MainActor in
            await Task.yield()
            guard !Task.isCancelled else { return }
            alignScroll()
        }
    }

    /// As scheduleAlign, and once more after what grew at the foot has finished animating in.
    private func alignAfterGrowing() {
        scheduleAlign()
        Task { @MainActor in
            try? await Task.sleep(for: .milliseconds(350))
            alignScroll()
        }
    }

    /// Brings a row into view and marks it a moment.
    private func reveal(_ key: String, in proxy: ScrollViewProxy, after wait: Duration) {
        alignTask?.cancel()
        alignTask = nil
        atEnd = false
        Task {
            try? await Task.sleep(for: wait)
            withAnimation(still ? nil : .smooth) { proxy.scrollTo(key, anchor: .center) }
            // Words quoted from it are washed where they are (chat.quoteFlash); a whole message is marked.
            let words = chat.quoteFlash?.key == key
            if !words { withAnimation(.easeOut(duration: 0.2)) { marked = key } }
            try? await Task.sleep(for: .seconds(1.6))
            withAnimation(.easeOut(duration: 0.6)) {
                if marked == key { marked = nil }
                if chat.quoteFlash?.key == key { chat.quoteFlash = nil }
            }
        }
    }
}

/// The conversation's first message and how tall it is: earlier messages put above it.
private struct HerGrowth: Equatable {
    let first: String?
    let height: CGFloat
}

/// Finds the scroll view its content is in, for HerConversation.
private struct HerScrollFinder: UIViewRepresentable {
    let box: ConversationScrollBox
    var onWindow: () -> Void = {}

    func makeUIView(context: Context) -> Finder { Finder(box: box, onWindow: onWindow) }
    func updateUIView(_ uiView: Finder, context: Context) { uiView.onWindow = onWindow }

    final class Finder: UIView {
        let box: ConversationScrollBox
        var onWindow: () -> Void
        init(box: ConversationScrollBox, onWindow: @escaping () -> Void) {
            self.box = box
            self.onWindow = onWindow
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
            if window != nil { onWindow() }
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

/// Whether the conversation is scrolled up from its end (`up`, dimming the environment row so reading is undisturbed)
/// or well up (`away`, showing the button back), kept apart from the conversation's own state so only those chrome
/// views redraw while the conversation scrolls.
@Observable private final class HerFar {
    var away = false
    var up = false
}

/// A file put away part way (docs/her-reading.md §2.2): its name and how far it was read, over the box where the
/// environments are; tapped, it opens where it was left, and × lets it go.
private struct HerPutAway: View {
    let chat: HerChat
    let file: HerFile
    let open: () -> Void

    var body: some View {
        HStack(spacing: 6) {
            Button(action: open) {
                HStack(spacing: 4) {
                    Text(verbatim: file.name).lineLimit(1).truncationMode(.middle)
                    if let pct = herReadPercent(chat.places[file.readingKey]) {
                        Text(verbatim: "·").foregroundStyle(.secondary)
                        Text("Read \(pct)%").foregroundStyle(.secondary).monospacedDigit().fixedSize()
                    }
                }
                .font(.footnote.weight(.medium))
                .padding(.horizontal, 11).frame(height: 32)
                .background(Color(.secondarySystemBackground), in: Capsule())
            }
            .buttonStyle(.plain)
            .accessibilityIdentifier("her-put-away")
            Button { chat.putAway = nil } label: {
                Image(systemName: "xmark").font(.caption.weight(.semibold)).foregroundStyle(.secondary)
                    .frame(width: 32, height: 32)
                    .background(Color(.secondarySystemBackground), in: Circle())
            }
            .buttonStyle(.plain)
            .accessibilityLabel(Text("Close"))
            .accessibilityIdentifier("her-put-away-close")
            Spacer(minLength: 0)
        }
        .padding(.horizontal, 18)
        .padding(.bottom, 8)
        .transition(.opacity.combined(with: .offset(y: 6)))
    }
}

private struct HerEnvBar: View {
    let machine: HerMachine
    let far: HerFar

    var body: some View {
        HerEnvPlace(machine: machine, dimmed: far.up)
    }
}

/// The button back to the end, over what stands at the conversation's bottom.
private struct HerToEnd: View {
    let far: HerFar
    let action: () -> Void

    var body: some View {
        ZStack(alignment: .bottom) {
            if far.away {
                ToEndButton(action: action)
                    .transition(.opacity.combined(with: .offset(y: 6)))
            }
        }
        .padding(.horizontal, 16)
        .padding(.bottom, 12)
        .animation(.easeOut(duration: 0.18), value: far.away)
    }
}

/// The conversation's rows, a view of their own that is the same while they are: the page around them changes far
/// more often than they do (each thing Her does while she works is an event, most of which show nothing here), and a
/// long conversation laid out again each time kept the page from following the finger.
private struct HerRows: View, Equatable {
    let chat: HerChat
    let rows: [HerItem]
    /// Earlier messages can be read at the top.
    let earlier: Bool
    /// What the busy bubble shows while Her answers.
    let busy: HerBusyBubble?
    /// Connection notice shown in the bottom `···` bubble while Her's connection is down.
    let notice: ConnectionNotice?
    let openDiagnostics: () -> Void
    let machine: HerMachine
    let marked: String?
    @Binding var topSeen: Bool
    @Binding var preview: URL?
    @Binding var page: HerFileText?
    @Binding var selecting: HerSelecting?

    nonisolated static func == (a: HerRows, b: HerRows) -> Bool {
        a.rows == b.rows && a.earlier == b.earlier && a.busy == b.busy && a.notice == b.notice && a.marked == b.marked && a.machine == b.machine
    }

    var body: some View {
        VStack(alignment: .leading, spacing: 0) {
            // Earlier messages (her opens it on its last 100), read once this shows at the top, as on the Mac.
            if earlier {
                ProgressView().frame(maxWidth: .infinity).padding(.bottom, 21)
                    .onScrollVisibilityChange(threshold: 0.1) { seen in
                        topSeen = seen
                        if seen { Task { await chat.earlier() } }
                    }
                    .accessibilityIdentifier("her-earlier")
            }
            ForEach(Array(rows.enumerated()), id: \.element.key) { i, row in
                HerRow(chat: chat, row: row, previous: i > 0 ? rows[i - 1] : nil, machine: machine, preview: $preview, page: $page, selecting: $selecting, marked: marked == row.key)
            }
            if let notice, !rows.isEmpty || busy != nil {
                HerConnectionBubble(notice: notice, machine: machine, openDiagnostics: openDiagnostics)
                    .padding(.top, rows.isEmpty ? 0 : herGap(joined: rows.last?.side == .her))
            } else if let busy {
                HerTyping(her: busy.her, agents: busy.agents).padding(.top, rows.isEmpty ? 0 : herGap(joined: rows.last?.side == .her))
            }
        }
        // As wide as the page with nothing in it too: the scroll view is as wide as this, and what shows over it
        // while the conversation is empty (her greeting) was laid out 40 points wide.
        .frame(maxWidth: .infinity, alignment: .leading)
        .padding(.horizontal, 20).padding(.top, 13).padding(.bottom, 21)
        .readingColumn(ReadingWidth.column)
    }
}

/// Which bubble a message is in: the owner's, Her's, or neither (a line of its own, the onboarding).
private enum HerSide { case owner, her }

private extension HerItem {
    var side: HerSide? {
        switch kind {
        case .user, .waiting, .sending: .owner
        case .her, .attachment, .question, .card, .session, .work: .her
        case .failure, .onboarding, .routine: nil
        }
    }
}

/// The room above a message: close under one from the same side, as a run of them reads as one; apart where the
/// side changes.
func herGap(joined: Bool) -> CGFloat { joined ? 6 : 21 }

/// When a row was sent, over it after a pause: the day as it is called now, and the time.
private struct HerTimeLine: View {
    @Environment(AppModel.self) private var model
    let at: Date
    let previous: Date?

    var body: some View {
        if let line = turnTimeLine(at, previous: previous, now: model.now) {
            Text(line).font(.caption).foregroundStyle(.tertiary).frame(maxWidth: .infinity).padding(.top, 6)
        }
    }
}

/// A row of the conversation, with a time line before it after a pause.
private struct HerRow: View {
    @Environment(\.conversationScrollBox) private var scrollBox
    let chat: HerChat
    let row: HerItem
    let previous: HerItem?
    let machine: HerMachine
    @Binding var preview: URL?
    @Binding var page: HerFileText?
    @Binding var selecting: HerSelecting?
    /// Brought into view from a scheduled task's run, or from a reply that quotes it: marked a moment.
    var marked = false
    /// One of the owner's files being brought here.
    @State private var opening: String?

    var body: some View {
        let at = date(row.ts), before = previous.map { date($0.ts) }
        // Whether a time line shows is the pause before the row, whatever the time is now; what it says turns on the
        // clock, which HerTimeLine reads: a row reading it would be laid out again at each tick, every row at once.
        let timed = row.kind != .onboarding && turnTimeLine(at, previous: before, now: at) != nil
        VStack(alignment: .leading, spacing: 8) {
            if timed { HerTimeLine(at: at, previous: before) }
            VStack(alignment: .leading, spacing: 2) {
                if let source = row.source { HerRunSource(source: source) }
                content.environment(\.herReplying, replying)
                    .environment(\.messageMarks, chat.markedWords[row.key] ?? [])
                    .environment(\.messageFlash, chat.quoteFlash?.key == row.key ? chat.quoteFlash?.text : nil)
            }
            .padding(marked && !isCard ? 8 : 0)
            .background(marked && !isCard ? Color.yellow.opacity(0.22) : .clear, in: RoundedRectangle(cornerRadius: 14, style: .continuous))
            .padding(marked && !isCard ? -8 : 0)
            // A session's card the capsule went to (docs/her-team.md §17): ringed, the ring fading.
            .overlay {
                if isCard {
                    RoundedRectangle(cornerRadius: 22, style: .continuous)
                        .strokeBorder(Color.accentColor, lineWidth: 2)
                        .opacity(marked ? 1 : 0)
                        .allowsHitTesting(false)
                }
            }
        }
        .padding(.top, previous.map { herGap(joined: !timed && row.side != nil && row.side == $0.side) } ?? 0)
    }

    private func date(_ ms: Double) -> Date { Date(timeIntervalSince1970: ms / 1000) }

    private var isCard: Bool { if case .session = row.kind { true } else { false } }

    /// One of the owner's files, from where it was uploaded on Her's machine.
    private func open(_ path: String) {
        guard scrollBox?.allowTap() != false, opening == nil else { return }
        opening = path
        Task {
            await openHerFile(chat: chat, path: path, preview: $preview, page: $page)
            opening = nil
        }
    }

    /// How this row's message is replied to (docs/her-reply.md §3.1): one of the conversation that has words.
    private var replying: HerReplying? {
        let said: (words: String?, own: Bool)
        switch row.kind {
        case .user(let text, _, _, _): said = (text, true)
        case .her(let text), .question(let text, _, _): said = (text, false)
        case .attachment(_, let text), .card(_, let text): said = (text, false)
        default: return nil
        }
        guard let words = said.words, !words.isEmpty else { return nil }
        let key = row.key, own = said.own
        return HerReplying(
            reply: { chat.reply(herQuote(ref: key, own: own, whole: words)) },
            select: { selecting = HerSelecting(id: key, own: own, text: herPlainText(words)) },
            quote: { picked, partial, mark in
                let q = QuoteDraft(ref: key, own: own, text: herQuote(ref: key, own: own, whole: herPlainText(words), selected: picked).text,
                                   partial: partial, mark: mark)
                if mark { chat.marking = q } else { chat.reply(q) }
            })
    }

    /// What the owner's message replies to or marks, at the top of its bubble: a tap brings that message into view.
    private var quotes: HerBubbleQuotes {
        HerBubbleQuotes(list: row.replies.map(QuoteDraft.init), name: chat.bot?.name ?? "Her") { chat.show($0) }
    }

    @ViewBuilder private var content: some View {
        switch row.kind {
        case .user(let text, let images, let files, let queued):
            // A message a channel brought: who asked and where, the words alone in the bubble.
            if let m = herChannelMessage(text) {
                HerChannelBubble(message: m) {
                    HerBubble(text: m.text, images: images, files: files, opening: opening, open: open, quotes: quotes).opacity(queued ? 0.62 : 1)
                }
            } else {
                HerBubble(text: text, images: images, files: files, opening: opening, open: open, quotes: quotes).opacity(queued ? 0.62 : 1)
            }
        case .waiting(let id, let text, let files, let error):
            VStack(alignment: .trailing, spacing: 5) {
                HerBubble(text: text, images: [], files: files, quotes: quotes).opacity(0.62)
                // One her keeps refusing holds back those after it, so it can be discarded.
                HStack(spacing: 8) {
                    if error.isEmpty || error == "offline" {
                        Text("Delivered when \(machine.machineName) is back")
                    } else {
                        Label("Not delivered: \(error)", systemImage: "exclamationmark.triangle").lineLimit(2)
                    }
                    Button("Discard") { Task { await chat.discard(id) } }
                        .fontWeight(.semibold).foregroundStyle(.secondary)
                        .accessibilityIdentifier("her-discard")
                }
                .font(.caption).foregroundStyle(.tertiary)
            }
            .frame(maxWidth: .infinity, alignment: .trailing)
            .accessibilityElement(children: .contain)
            .accessibilityIdentifier("her-waiting")
        case .sending(let id, let text, let images, let files, let refused):
            VStack(alignment: .trailing, spacing: 5) {
                HerBubble(text: text, images: images, files: files, quotes: quotes).opacity(refused == nil ? 0.62 : 1)
                HStack(spacing: 8) {
                    if let refused {
                        Label("Not delivered: \(refused)", systemImage: "exclamationmark.triangle").lineLimit(2)
                        Button("Try Again") { chat.retry(id) }
                            .fontWeight(.semibold).foregroundStyle(.secondary)
                            .accessibilityIdentifier("her-retry")
                        Button("Edit") { chat.edit(id) }
                            .fontWeight(.semibold).foregroundStyle(.secondary)
                            .accessibilityIdentifier("her-edit")
                    } else {
                        Text("Sending…")
                    }
                }
                .font(.caption).foregroundStyle(.tertiary)
            }
            .frame(maxWidth: .infinity, alignment: .trailing)
            .accessibilityElement(children: .contain)
            .accessibilityIdentifier("her-sending")
        case .her(let text):
            HerWords(text: text)
        case .attachment(let files, let text):
            VStack(alignment: .leading, spacing: 6) {
                if let text { HerWords(text: text) }
                HerFiles(chat: chat, files: files, preview: $preview, page: $page)
            }
        case .question(let text, let options, let open):
            HerQuestion(chat: chat, text: text, options: options, open: open)
        case .card(let raw, let text):
            VStack(alignment: .leading, spacing: 6) {
                if let text { HerWords(text: text) }
                HerSecureCard(chat: chat, card: HerCard(raw), machine: machine)
            }
        case .failure(let f, _):
            FailLine(title: String(localized: "This task didn’t finish"), message: f.message)
        case .session(let started):
            HerSessionCard(started: started)
        case .work(let work):
            HerWorkCard(work: work)
        case .routine(let change):
            HerRoutineLine(change: change)
        case .onboarding:
            if let flow = chat.flow { HerOnboardingView(chat: chat, flow: flow, machine: machine) }
        }
    }
}

/// What Her did to a scheduled task, as a line of its own in the middle that opens it (the list, for one deleted).
private struct HerRoutineLine: View {
    @Environment(AppModel.self) private var model
    let change: HerRoutineChange

    var body: some View {
        Button {
            model.path.append(change.action == "delete" ? .routines : .routine(change.routineID))
        } label: {
            HStack(spacing: 6) {
                Image(systemName: "clock")
                Text(words).multilineTextAlignment(.leading)
                Image(systemName: "chevron.right").font(.caption2.weight(.semibold)).foregroundStyle(.tertiary)
            }
            .font(.footnote).foregroundStyle(.secondary)
            .padding(.horizontal, 12).padding(.vertical, 7)
            .background(Color(.secondarySystemBackground), in: .capsule)
            .frame(minHeight: 44)
            .contentShape(.rect)
        }
        .buttonStyle(.plain)
        .frame(maxWidth: .infinity)
        .accessibilityIdentifier("her-routine-line")
    }

    private var words: String {
        let time = change.nextRun.map { momentText($0, now: model.now) } ?? change.when
        let name = change.name
        return switch change.action {
        case "create": String(localized: "Created the scheduled task “\(name)” · \(time)")
        case "update": String(localized: "Changed the scheduled task “\(name)” · \(time)")
        case "pause": String(localized: "Paused the scheduled task “\(name)”")
        case "resume": String(localized: "Resumed the scheduled task “\(name)” · \(time)")
        case "delete": String(localized: "Deleted the scheduled task “\(name)”")
        default: name
        }
    }
}

/// Over a message Her passed on from a scheduled task's run: the task's name, opening the run.
private struct HerRunSource: View {
    @Environment(AppModel.self) private var model
    let source: HerRoutineSource

    var body: some View {
        Button {
            model.path.append(.routineRun(source.routineID, source.runID))
        } label: {
            HStack(spacing: 5) {
                Image(systemName: "clock")
                Text(source.name).lineLimit(1)
                Image(systemName: "chevron.right").font(.caption2.weight(.semibold)).foregroundStyle(.tertiary)
            }
            .font(.footnote).foregroundStyle(.secondary)
            .frame(minHeight: 32)
            .contentShape(.rect)
        }
        .buttonStyle(.plain)
        .accessibilityLabel(Text("From the scheduled task “\(source.name)”"))
        .accessibilityIdentifier("her-routine-source")
    }
}

/// The owner's message: its pictures and files above its words, in the blue bubble on the right. With `open`, a
/// file is tapped to read it, as one Her sent; `opening` is the one being brought here.
struct HerBubble: View {
    let text: String
    let images: [HerImage]
    let files: [String]
    var opening: String?
    var open: ((String) -> Void)?
    /// What it replies to or marks.
    var quotes: HerBubbleQuotes?
    @State private var lightbox: SessionLightboxPresentation?
    @Environment(\.conversationScrollBox) private var scrollBox
    @Environment(\.herReplying) private var replying
    @Environment(\.messageMarks) private var marks
    @Environment(\.messageFlash) private var flash
    @Environment(\.dynamicTypeSize) private var typeSize

    private static let bubbleImageCache: NSCache<NSString, UIImage> = {
        let c = NSCache<NSString, UIImage>()
        c.countLimit = 48
        return c
    }()

    private static func decodedBubbleImage(_ b64: String) -> UIImage? {
        let key = "\(b64.count):\(b64.prefix(48)):\(b64.suffix(48))" as NSString
        if let hit = bubbleImageCache.object(forKey: key) { return hit }
        guard let data = Data(base64Encoded: b64), let img = UIImage(data: data) else { return nil }
        bubbleImageCache.setObject(img, forKey: key)
        return img
    }

    var body: some View {
        // The owner's own pictures: large in the app's one picture viewer, stepping together, with no menu.
        let pictures = images.compactMap { Self.decodedBubbleImage($0.data) }
        VStack(alignment: .trailing, spacing: 6) {
            if !images.isEmpty || !files.isEmpty {
                HerWrap(spacing: 6) {
                    ForEach(Array(pictures.enumerated()), id: \.offset) { i, picture in
                        Button {
                            guard scrollBox?.allowTap() != false else { return }
                            hideKeyboard()
                            lightbox = SessionLightboxPresentation(sessionID: "", machineID: "", run: "",
                                                                   items: pictures.map { .picture(String(localized: "Picture"), $0, keep: false) }, initialIndex: i)
                        } label: {
                            Image(uiImage: picture).resizable().scaledToFill().frame(width: 72, height: 72)
                                .clipShape(RoundedRectangle(cornerRadius: 12, style: .continuous))
                        }
                        .buttonStyle(.plain)
                        .accessibilityIdentifier("her-own-picture")
                    }
                    ForEach(files, id: \.self) { f in
                        if let open {
                            Button { open(f) } label: { HerChip(name: baseName(f), busy: opening == f) }
                                .buttonStyle(.plain)
                                .accessibilityIdentifier("her-sent-\(baseName(f))")
                        } else {
                            HerChip(name: baseName(f))
                        }
                    }
                }
            }
            if !text.isEmpty || quotes?.list.isEmpty == false {
                let shape = RoundedRectangle(cornerRadius: 18, style: .continuous)
                VStack(alignment: .leading, spacing: 7) {
                    if let quotes, !quotes.list.isEmpty {
                        QuotedInBubble(quotes: quotes.list, name: quotes.name, show: quotes.show)
                    }
                    // Very long words show their beginning (herBubbleStart); all of them are on the sheet Show All opens.
                    if let start = herBubbleStart(text) {
                        let shown = start + "…"
                        CollapsibleBubbleText(text: shown, attributed: AttributedString(shown), showAllAction: replying?.select) {
                            SelectableRun(document: plainDocument(shown), whole: false, selecting: selection)
                        }
                    } else if !text.isEmpty {
                        words
                    }
                }
                .foregroundStyle(Palette.bubbleText)
                .padding(.horizontal, 14).padding(.vertical, 9)
                .background(Palette.bubble, in: shape)
                .herSwipeToReply()
            }
        }
        .padding(.leading, 48)
        .frame(maxWidth: .infinity, alignment: .trailing)
        .fullScreenCover(item: $lightbox) { SessionImageLightbox(presentation: $0) }
    }
}

/// What an owner's bubble quotes or marks, the name quotes give Her, and what a tap on one does.
struct HerBubbleQuotes {
    let list: [QuoteDraft]
    let name: String
    let show: (QuoteDraft) -> Void
}

extension HerBubble {
    /// The owner's words: as text with marked words underlined, and the system's read-only text view over them for native selection.
    fileprivate var words: some View {
        let _ = typeSize
        return CollapsibleBubbleText(text: text, attributed: markedWords(text, marks: marks, flash: flash), flash: flash) {
            SelectableRun(document: plainDocument(text), whole: true, selecting: selection)
        }
    }

    fileprivate var selection: MessageSelecting {
        MessageSelecting(tint: .white, selectAll: true, fullText: text,
                         reply: replying.map { r in { w, p in p ? r.quote(w, true, false) : r.reply() } },
                         mark: replying.map { r in { w, p in r.quote(w, p, true) } })
    }
}

/// Her's words, in Markdown, in her bubble on the left: touch and hold selects all of them in place with handles at both ends.
struct HerWords: View {
    let text: String
    @Environment(\.herReplying) private var replying

    var body: some View {
        MarkdownText(text: text, style: .bubble, selecting: selection)
            .herFill()
            .padding(.horizontal, 14).padding(.vertical, 9)
            .herReply()
            .herSwipeToReply()
            .accessibilityElement(children: .contain)
            .accessibilityIdentifier("her-reply")
            .herSide()
    }

    private var selection: MessageSelecting {
        MessageSelecting(selectAll: true, fullText: text,
                         reply: replying.map { r in { w, p in p ? r.quote(w, true, false) : r.reply() } },
                         mark: replying.map { r in { w, p in r.quote(w, p, true) } })
    }
}

extension View {
    /// Her's bubble, as the Mac draws hers: a shade off the page, with a hairline.
    func herReply() -> some View {
        let shape = RoundedRectangle(cornerRadius: 18, style: .continuous)
        return background(Palette.reply, in: shape)
            .overlay(shape.strokeBorder(Palette.separator, lineWidth: 0.5))
            .clipShape(shape)
            .contentShape(.contextMenuPreview, shape)
    }

    /// Her's side: from the left, to 20 short of the page's right margin, where all she sends ends (a messenger's
    /// proportion, most of the page).
    func herSide() -> some View { padding(.trailing, 20).frame(maxWidth: .infinity, alignment: .leading) }

    /// Words that wrap take the whole of Her's side, so her bubbles of more than a line all end on one edge rather
    /// than at each one's longest line; words that fit on a line keep a bubble as wide as they are.
    func herFill() -> some View { FillWhenWrapping { self } }
}

/// herFill's layout, of the one copy of the words. Not ViewThatFits between the words and the words made wide: that
/// keeps two copies of all she said, and measures both at every layout.
private struct FillWhenWrapping: Layout {
    func sizeThatFits(proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) -> CGSize {
        guard let words = subviews.first else { return .zero }
        let size = words.sizeThatFits(proposal)
        guard let width = proposal.width, words.sizeThatFits(ProposedViewSize(width: nil, height: proposal.height)).width > width else { return size }
        return CGSize(width: max(width, size.width), height: size.height)
    }

    func placeSubviews(in bounds: CGRect, proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) {
        subviews.first?.place(at: bounds.origin, proposal: proposal)
    }
}

/// A coding session Her started or works on, where she last did (docs/her-team.md §4.4): the agent, the title, where it
/// runs, and how it stands now, kept current from the sessions the app holds; it opens the session's page. One the
/// app holds no more (deleted, or older than what it keeps) shows as the call named it, without a state. While it
/// waits for the owner, its question under it: answered here when one tap can (docs/her-team.md §17), else a way to
/// the session to answer it there.
struct HerSessionCard: View {
    @Environment(AppModel.self) private var model
    @Environment(\.conversationScrollBox) private var scrollBox
    let started: HerStarted
    @State private var sending = false

    var body: some View {
        let s = model.session(started.sessionID)
        if let s, s.status == .waitingInput, let q = s.pendingQuestion {
            VStack(alignment: .leading, spacing: 0) {
                card(s)
                question(s, q)
            }
            .herReply()
            .herSide()
            // No identifier out here: an outer one would take the answers' own (quick-answer-…).
            .accessibilityElement(children: .contain)
        } else {
            card(s).herReply().herSide()
        }
    }

    private func question(_ s: Session, _ q: Question) -> some View {
        let choice = quickChoice(q)
        let item = choice ?? q.items.first
        return VStack(alignment: .leading, spacing: 10) {
            if let item, !(item.text.isEmpty && item.header.isEmpty) {
                Text(item.text.isEmpty ? item.header : item.text).font(.callout).lineLimit(2)
                    .accessibilityIdentifier("her-card-question")
            }
            if let choice {
                let options = choice.options.map(\.label)
                ViewThatFits(in: .horizontal) {
                    HStack(spacing: 8) { answers(s, options, item: choice.id) }
                    VStack(spacing: 8) { answers(s, options, item: choice.id) }
                }
                .disabled(sending)
            } else {
                Button {
                    guard scrollBox?.allowTap() != false else { return }
                    model.openSession(s.sessionID)
                } label: {
                    HStack(spacing: 3) {
                        Text("Open to Answer")
                        Image(systemName: "chevron.right").font(.caption.weight(.semibold))
                    }
                    .frame(minHeight: 44)
                    .contentShape(.rect)
                }
                .buttonStyle(.plain)
                .foregroundStyle(Color.accentColor)
                .accessibilityIdentifier("her-card-open-to-answer")
            }
        }
        .padding(.leading, 52).padding(.trailing, 12).padding(.bottom, 12)
    }

    private func answers(_ s: Session, _ options: [String], item: String) -> some View {
        ForEach(options, id: \.self) { o in
            Button {
                sending = true
                Task {
                    _ = await model.answer(s, answers: [Answer.with { $0.itemID = item; $0.selected = [o] }], decline: false)
                    sending = false
                }
            } label: {
                Text(o).lineLimit(1).frame(maxWidth: .infinity)
            }
            .buttonStyle(.glass)
            .accessibilityIdentifier("quick-answer-\(o)")
        }
    }

    private func card(_ s: Session?) -> some View {
        let agent = s?.agent ?? started.agent
        return Button {
            guard scrollBox?.allowTap() != false else { return }
            model.openSession(started.sessionID)
        } label: {
            HStack(alignment: .top, spacing: 10) {
                AgentLogo(id: agent, size: 30)
                VStack(alignment: .leading, spacing: 2) {
                    Text(s?.displayTitle ?? started.title).font(.callout.weight(.semibold)).lineLimit(1)
                        .shimmer(s.map { $0.isActive && !$0.needsAttention } ?? false)
                    Text(verbatim: "\(agentShortTitle(agent)) · \(s.map { model.machineName($0.machineID) } ?? started.machine)")
                        .font(.footnote).foregroundStyle(.secondary).lineLimit(1)
                    if let s { state(s) }
                }
                .frame(maxWidth: .infinity, alignment: .leading)
                if let s { mark(s).frame(height: 20) }
            }
            .padding(12)
            .contentShape(.rect)
        }
        .buttonStyle(.plain)
        .disabled(s == nil)
        .accessibilityElement(children: .combine)
        .accessibilityIdentifier("her-session-\(s?.displayTitle ?? started.title)")
    }

    /// The third line: what it does now, that it waits, how it failed, or what it changed.
    @ViewBuilder private func state(_ s: Session) -> some View {
        if s.status == .waitingInput {
            Text("Waiting for an answer").font(.footnote).foregroundStyle(.orange)
        } else if s.isFailed {
            Text("Failed").font(.footnote).foregroundStyle(.red)
        } else if s.isActive {
            HStack(spacing: 6) {
                if !s.progress.currentTool.isEmpty { Text(s.progress.currentTool).font(.caption.monospaced()).lineLimit(1) }
                if let start = s.turnStartedDate { Text(start, style: .timer).font(.caption).monospacedDigit() }
            }
            .foregroundStyle(.secondary)
        } else if s.status == .idle {
            let d = s.progress.diffStat
            if d.filesChanged > 0 {
                HStack(spacing: 6) {
                    Text("\(d.filesChanged) files")
                    Text(verbatim: "+\(d.insertions)").foregroundStyle(.green)
                    Text(verbatim: "−\(d.deletions)").foregroundStyle(.red)
                }
                .font(.footnote).foregroundStyle(.secondary).monospacedDigit()
            } else {
                Text("Done").font(.footnote).foregroundStyle(.secondary)
            }
        }
    }

    @ViewBuilder private func mark(_ s: Session) -> some View {
        if s.status == .waitingInput {
            Circle().fill(.orange).frame(width: 9, height: 9)
        } else if s.isFailed {
            Circle().fill(.red).frame(width: 9, height: 9)
        } else if s.status == .idle {
            Image(systemName: "checkmark.circle.fill").foregroundStyle(.green)
        }
    }
}

/// The team's work Her counted for the owner (docs/her-team.md §6.3), as Work's card draws it, smaller: the sessions
/// at work, what came of them, a bar for each hour or day, and the coding agents and who sent the work. It opens Work.
struct HerWorkCard: View {
    @Environment(AppModel.self) private var model
    let work: HerWork

    var body: some View {
        let top = max(work.buckets.max() ?? 0, 1)
        Button { model.open(.overview) } label: {
            VStack(alignment: .leading, spacing: 10) {
                HStack(alignment: .firstTextBaseline, spacing: 6) {
                    Text("\(work.sessions)").font(.system(size: 34, weight: .bold)).monospacedDigit()
                    Text(work.days == 1 ? "sessions today" : "sessions in \(work.days) days").foregroundStyle(.secondary)
                    Spacer()
                    Image(systemName: "chevron.right").font(.caption.weight(.semibold)).foregroundStyle(.tertiary)
                }
                Text("Done \(Text("\(work.done)").bold().foregroundStyle(.primary)) · \(work.turns) turns · \(tokensText(UInt64(work.tokens))) tokens")
                    .font(.footnote).foregroundStyle(.secondary).monospacedDigit()
                if !work.buckets.isEmpty {
                    HStack(alignment: .bottom, spacing: 2) {
                        ForEach(work.buckets.indices, id: \.self) { i in
                            RoundedRectangle(cornerRadius: 2, style: .continuous)
                                .fill(Color.primary.opacity(work.buckets[i] > 0 ? 0.32 : 0.08))
                                .frame(height: max(3, CGFloat(work.buckets[i]) / CGFloat(top) * 32))
                        }
                    }
                    .frame(height: 32, alignment: .bottom)
                    .accessibilityHidden(true)
                }
                groups(work.agents) { AgentLogo(id: $0.id, size: 18) } name: { agentShortTitle($0.id) }
                groups(work.senders) { g in sender(g.id) } name: { model.senderName($0.id) }
            }
            .padding(12)
            .contentShape(.rect)
        }
        .buttonStyle(.plain)
        .herReply()
        .herSide()
        .accessibilityElement(children: .combine)
        .accessibilityIdentifier("her-work")
    }

    /// The three busiest of a grouping, each with its picture and sessions.
    private func groups(_ gs: [HerWork.Group], @ViewBuilder picture: @escaping (HerWork.Group) -> some View, name: @escaping (HerWork.Group) -> String) -> some View {
        HStack(spacing: 12) {
            ForEach(gs.prefix(3), id: \.id) { g in
                HStack(spacing: 5) {
                    picture(g)
                    Text(verbatim: "\(name(g)) \(g.sessions)").font(.caption).foregroundStyle(.secondary).lineLimit(1).monospacedDigit()
                }
            }
        }
    }

    @ViewBuilder private func sender(_ id: String) -> some View {
        if let c = model.clients.first(where: { $0.clientID == id }) {
            GrantAvatar(client: c, size: 18)
        } else {
            Image(systemName: "person.crop.circle.fill").font(.system(size: 16)).foregroundStyle(.secondary).frame(width: 18, height: 18)
        }
    }
}

/// A file named in a message, as a small chip.
struct HerChip: View {
    let name: String
    /// Being brought here to read.
    var busy = false
    var action: (() -> Void)?

    var body: some View {
        HStack(spacing: 5) {
            if busy { ProgressView().controlSize(.mini) } else { Image(systemName: "doc").foregroundStyle(.secondary) }
            Text(name).lineLimit(1).truncationMode(.middle)
            if let action {
                Button(action: action) { Image(systemName: "xmark.circle.fill").foregroundStyle(.tertiary) }
                    .buttonStyle(.plain)
                    .accessibilityLabel(Text("Remove \(name)"))
            }
        }
        .font(.footnote)
        .padding(.horizontal, 10).padding(.vertical, 7)
        .background(Palette.fill2, in: .capsule)
        .frame(maxWidth: 220)
    }
}

/// What Her sent as files: her pictures, read from the machine, then her other files in one list in her bubble, each
/// brought here when tapped, to read on a page of the app's (Markdown, code) or for Quick Look to preview and save.
private struct HerFiles: View {
    @Environment(\.conversationScrollBox) private var scrollBox
    let chat: HerChat
    let files: [HerFile]
    @Binding var preview: URL?
    @Binding var page: HerFileText?
    @State private var workbook: HerFile?
    @State private var opening: String?
    @State private var lightbox: SessionLightboxPresentation?

    var body: some View {
        let pictures = files.filter { $0.image && !chat.unreadable($0) }
        let others = files.filter { f in !pictures.contains(f) }
        VStack(alignment: .leading, spacing: 8) {
            ForEach(pictures, id: \.path) { f in
                Button { open(f) } label: {
                    Group {
                        if let picture = chat.pictures[f.source] ?? nil {
                            Image(uiImage: picture).resizable().scaledToFit()
                        } else {
                            Palette.fill.frame(height: 180).overlay { ProgressView() }
                        }
                    }
                    .frame(maxWidth: 300, maxHeight: 360, alignment: .leading)
                    .clipShape(RoundedRectangle(cornerRadius: 18, style: .continuous))
                }
                .buttonStyle(.plain)
                .accessibilityLabel(f.name)
                .task(id: "\(f.source)\u{0}\(chat.convUp)") { await chat.loadPicture(f) }
            }
            if !others.isEmpty {
                VStack(spacing: 0) {
                    ForEach(Array(others.enumerated()), id: \.element.path) { i, f in
                        if i > 0 { Divider().padding(.leading, 56) }
                        Button { open(f) } label: {
                            HStack(spacing: 10) {
                                Image(systemName: "doc.text").font(.title3).foregroundStyle(.secondary)
                                    .frame(width: 34, height: 40)
                                    .background(Palette.fill2, in: RoundedRectangle(cornerRadius: 7, style: .continuous))
                                VStack(alignment: .leading, spacing: 2) {
                                    Text(f.name).font(.subheadline.weight(.medium)).lineLimit(1).truncationMode(.middle)
                                    let size = ByteCountFormatter.string(fromByteCount: Int64(f.size), countStyle: .file)
                                    // Left part way, on any device: how far.
                                    Group {
                                        if let pct = herReadPercent(chat.places[f.readingKey]) { Text("\(size) · Read \(pct)%") } else { Text(verbatim: size) }
                                    }
                                    .font(.caption).foregroundStyle(.secondary)
                                }
                                Spacer(minLength: 0)
                                if opening == f.path { ProgressView() }
                            }
                            .padding(.horizontal, 12).padding(.vertical, 9)
                            .contentShape(.rect)
                        }
                        .buttonStyle(HerChoiceStyle())
                        .accessibilityIdentifier("her-file-\(f.name)")
                        if f.name.lowercased().hasSuffix(".xlsx"), chat.live != nil {
                            Button("Open current workbook") { workbook = f }
                                .font(.subheadline).padding(.bottom, 10)
                        } else if chat.live != nil, ["docx", "pptx"].contains((f.name as NSString).pathExtension.lowercased()) {
                            Button("View current document") { workbook = f }
                                .font(.subheadline).padding(.bottom, 10)
                        }
                    }
                }
                .herReply()
                .herSide()
            }
        }
        .sheet(isPresented: Binding(get: { workbook != nil }, set: { if !$0 { workbook = nil } })) {
            if let workbook, let session = chat.live?.sessionID {
                if workbook.name.lowercased().hasSuffix(".xlsx") {
                    HerWorkbook(chat: chat, session: session, file: workbook).id(session)
                } else {
                    HerOfficePage(chat: chat, session: session, file: workbook).id(session)
                }
            }
        }
        .fullScreenCover(item: $lightbox) { SessionImageLightbox(presentation: $0) }
    }

    private func open(_ f: HerFile) {
        guard scrollBox?.allowTap() != false else { return }
        hideKeyboard()
        // A picture she sent, read here already: large in the app's one picture viewer, with the message's other
        // pictures, Save to Photos and Share… in its menu.
        if f.image, (chat.pictures[f.source] ?? nil) != nil {
            let shown = files.filter { $0.image }.compactMap { g in (chat.pictures[g.source] ?? nil).map { (g, $0) } }
            lightbox = SessionLightboxPresentation(sessionID: "", machineID: "", run: "", items: shown.map { .picture($0.0.name, $0.1, keep: true) },
                                                   initialIndex: shown.firstIndex { $0.0.path == f.path } ?? 0)
            return
        }
        guard opening == nil else { return }
        opening = f.path
        Task {
            await openHerFile(chat: chat, path: f.path, snapshot: f.snapshot, file: f, preview: $preview, page: $page)
            opening = nil
        }
    }
}

/// A file on Her's machine, brought here when tapped: Markdown and code to read on a page of the app's, the rest (a
/// PDF, a document) for Quick Look to preview and save. `snapshot`: the copy her kept of a file she sent, brought in
/// its place.
@MainActor func openHerFile(chat: HerChat, path: String, snapshot: String? = nil, sha256: String? = nil, file: HerFile? = nil, preview: Binding<URL?>, page: Binding<HerFileText?>) async {
    guard let url = await chat.download(path, snapshot: snapshot, sha256: sha256) else { return }
    let size = (try? url.resourceValues(forKeys: [.fileSizeKey]).fileSize) ?? .max
    if let kind = HerFileKind(name: url.lastPathComponent, size: size), let text = try? String(contentsOf: url, encoding: .utf8) {
        page.wrappedValue = HerFileText(url: url, text: text, kind: kind, file: file)
    } else {
        preview.wrappedValue = url
    }
}

/// A question in her bubble, with its answers under it as rows to tap if they can be listed (the Mac's). A tapped
/// answer is the owner's message like any other; once they said anything, the answers fold away.
private struct HerQuestion: View {
    let chat: HerChat
    let text: String
    let options: [String]
    let open: Bool
    @Environment(\.herReplying) private var replying
    @State private var sending = false

    var body: some View {
        let asking = open && !options.isEmpty
        VStack(alignment: .leading, spacing: 0) {
            MarkdownText(text: text, style: .bubble,
                         selecting: MessageSelecting(reply: replying.map { r in { w, p in r.quote(w, p, false) } },
                                                     mark: replying.map { r in { w, p in r.quote(w, p, true) } },
                                                     message: (replying.map { [MessageAction.reply($0.reply)] } ?? []) + [.copy(text)]))
                .herFill().padding(.horizontal, 14).padding(.vertical, 9)
            if asking {
                VStack(spacing: 0) {
                    ForEach(options, id: \.self) { label in
                        Divider()
                        Button {
                            sending = true
                            Task { if !(await chat.say(label)) { sending = false } }
                        } label: {
                            Text(label).frame(maxWidth: .infinity, alignment: .leading)
                                .padding(.horizontal, 14).padding(.vertical, 11)
                                .contentShape(.rect)
                        }
                        .buttonStyle(HerChoiceStyle())
                    }
                }
                .disabled(sending || !chat.convUp)
                .transition(.opacity)
            }
        }
        .frame(maxWidth: asking ? .infinity : nil, alignment: .leading)
        .herReply()
        .herSwipeToReply()
        .accessibilityElement(children: .contain)
        .accessibilityIdentifier("her-question")
        .herSide()
        .animation(.easeOut(duration: 0.25), value: open)
    }
}

/// A quiet answer to tap, as the Mac's.
struct HerPill: ButtonStyle {
    func makeBody(configuration: Configuration) -> some View {
        configuration.label
            .font(.subheadline.weight(.semibold))
            .padding(.horizontal, 14).padding(.vertical, 8)
            .background(configuration.isPressed ? Palette.fill2 : Color.clear, in: .capsule)
            .overlay(Capsule().strokeBorder(Palette.fill3))
            .contentShape(.capsule)
    }
}

/// The last bubble while something of Her's is at work (the Mac's BusyBubble, docs/her-team.md §15.6): one line, the
/// dots and who is at work, swept left to right by one light. Her while she answers ("Typing…"), then her sub-agents
/// at work by name, never what they do. One sub-agent opens its record (›). Several take turns, the next each time
/// the light has swept the line, with their number and a chevron pointing where their menu opens (up): the system's
/// menu, listing them all, each opening its record, and Progress.
struct HerTyping: View {
    @Environment(AppModel.self) private var model
    @Environment(\.accessibilityReduceMotion) private var still
    @Environment(\.scenePhase) private var phase
    var her = true
    var agents: [HerBusyBubble.Agent] = []
    /// The list of who is at work is open, and the turn the names stay at while it is; where it was left for.
    @State private var listing = false
    @State private var held: Int?
    @State private var going: Route?

    /// Matches the unified shimmer cycle (2.5 s) so sub-agent names rotate once per sweep.
    private static let sweep = 2.5

    var body: some View {
        let typing = String(localized: "Typing…")
        Group {
            if agents.isEmpty {
                line { EmptyView() }
                    .accessibilityElement(children: .ignore)
                    .accessibilityLabel(Text(verbatim: typing))
            } else if agents.count == 1 {
                Button { model.path.append(.progressAgent(agents[0].id)) } label: {
                    line { Image(systemName: "chevron.right").font(.caption.weight(.semibold)).foregroundStyle(.tertiary) }
                }
                .buttonStyle(.plain)
                .accessibilityLabel(Text(verbatim: String(localized: "Sub-agent · \(agents[0].name), at work")))
            } else {
                Button {
                    held = Int(Date.now.timeIntervalSinceReferenceDate / Self.sweep)
                    listing = true
                } label: {
                    line {
                        HStack(spacing: 3) {
                            Text(verbatim: "\(agents.count)").monospacedDigit()
                            Image(systemName: "chevron.up").font(.caption2.weight(.bold)).rotationEffect(.degrees(listing ? 180 : 0))
                        }
                        .font(.footnote).foregroundStyle(.tertiary)
                        .animation(still ? nil : .snappy(duration: 0.2), value: listing)
                    }
                }
                .buttonStyle(.plain)
                .accessibilityLabel(Text(verbatim: String(localized: "\(agents.count) sub-agents at work: \(agents.map(\.name).formatted(.list(type: .and)))")))
                .accessibilityHint(Text("Shows who is at work"))
                .popover(isPresented: $listing, attachmentAnchor: .rect(.bounds), arrowEdge: .bottom) { menu }
                // A list left open stays where it opened: once the line moves (her words coming in), it goes.
                .onGeometryChange(for: CGFloat.self) { $0.frame(in: .global).minY } action: { _, _ in if listing { listing = false } }
                .onChange(of: listing) { _, shown in
                    // Where the owner chose to go, once the list has gone.
                    guard !shown else { return }
                    held = nil
                    if let route = going {
                        going = nil
                        model.path.append(route)
                    }
                }
            }
        }
        .accessibilityIdentifier("her-typing")
    }

    /// Who is at work, each opening their record, then Progress: as the Mac's menu, over the line.
    private var menu: some View {
        VStack(alignment: .leading, spacing: 0) {
            Text("\(agents.count) sub-agents at work").font(.footnote).foregroundStyle(.secondary)
                .padding(.horizontal, 16).padding(.top, 12).padding(.bottom, 4)
            ForEach(agents, id: \.id) { a in
                Button { go(.progressAgent(a.id)) } label: {
                    HStack(spacing: 10) {
                        HStack(spacing: 3) { ForEach(0 ..< 3, id: \.self) { _ in Circle().fill(.secondary).frame(width: 5, height: 5) } }
                        Text(verbatim: a.name).lineLimit(1)
                    }
                    .frame(maxWidth: .infinity, minHeight: 44, alignment: .leading)
                    .padding(.horizontal, 16)
                    .contentShape(.rect)
                }
                .buttonStyle(.plain)
            }
            Divider().padding(.leading, 16)
            Button { go(.progress) } label: {
                Text("See All in Progress").foregroundStyle(.tint)
                    .frame(maxWidth: .infinity, minHeight: 44, alignment: .leading)
                    .padding(.horizontal, 16)
                    .contentShape(.rect)
            }
            .buttonStyle(.plain)
        }
        .padding(.bottom, 4)
        .frame(minWidth: 240, alignment: .leading)
        .presentationCompactAdaptation(.popover)
    }

    private func go(_ route: Route) {
        going = route
        listing = false
    }

    /// The bubble: the dots and the words under the unified specular shimmer, then what ends the line.
    private func line(@ViewBuilder end: () -> some View) -> some View {
        HStack(spacing: 10) {
            if agents.count > 1 && !still {
                TimelineView(.periodic(from: .now, by: Self.sweep)) { t in
                    let turn = held ?? Int(t.date.timeIntervalSinceReferenceDate / Self.sweep)
                    words(turn: turn).shimmer(paused: phase != .active)
                }
            } else {
                words(turn: 0).shimmer(paused: phase != .active)
            }
            end()
        }
        .padding(.horizontal, 15)
        .frame(minHeight: 44)
        .background(Palette.reply, in: .capsule)
        .overlay(Capsule().strokeBorder(Palette.separator, lineWidth: 0.5))
        .contentShape(.capsule)
    }

    /// The dots, still, and sub-agents at work; several by turns, in a cell as wide as the widest name.
    /// Her's own "Typing…" lives in her top capsule, so the bubble stays pure dots while she answers alone.
    private func words(turn: Int) -> some View {
        HStack(spacing: 8) {
            HStack(spacing: 3) {
                ForEach(0 ..< 3, id: \.self) { _ in Circle().fill(still ? Color(.secondaryLabel) : Color(.label)).frame(width: 5, height: 5) }
            }
            if !agents.isEmpty {
                HStack(spacing: 6) {
                    if agents.count == 1 { Text(verbatim: agents[0].name) }
                    if agents.count > 1 {
                        let shown = turn % agents.count
                        ZStack(alignment: .leading) {
                            ForEach(Array(agents.enumerated()), id: \.element.id) { i, a in
                                Text(verbatim: a.name).opacity(i == shown ? 1 : 0).offset(y: i == shown ? 0 : 3)
                            }
                        }
                        .animation(still ? nil : .easeOut(duration: 0.4), value: shown)
                    }
                }
                .font(.subheadline).foregroundStyle(still ? Color(.secondaryLabel) : Color(.label)).lineLimit(1)
            }
        }
    }
}

/// A new conversation, or one that can't be read now: Her's mark, her name, and a line; or the wait.
private struct HerEmpty: View {
    @Environment(\.scenePhase) private var phase
    let chat: HerChat
    let machine: HerMachine
    let loading: Bool
    let notice: ConnectionNotice?
    let openDiagnostics: () -> Void

    var body: some View {
        if loading {
            PageLoader(text: "Reading the conversation…", bare: true)
        } else {
            VStack(spacing: 10) {
                Mark(size: 56)
                Text(chat.bot?.name ?? "Her").font(.title3.weight(.semibold))
                Group {
                    if herReachable(machine) {
                        Text("Hi, I’m \(chat.bot?.name ?? "Her"). I work on \(machine.machineName). Tell me what you need, several things at once if you like.")
                    } else {
                        Text("This conversation is kept on \(machine.machineName). It shows once the machine is back.")
                    }
                }
                .font(.subheadline).foregroundStyle(.secondary).multilineTextAlignment(.center)
                if let notice {
                    Button(action: openDiagnostics) {
                        HStack(spacing: 8) {
                            connectionGlyph(notice, markSize: 18)
                            connectionNoticeWords(notice, machine: machine)
                                .foregroundStyle(.secondary)
                                .lineLimit(1)
                                .shimmer(notice.retrying, paused: phase != .active)
                            Image(systemName: "chevron.right").font(.caption2.weight(.semibold)).foregroundStyle(.tertiary)
                        }
                        .font(.footnote)
                        .padding(.vertical, 4)
                        .contentShape(.rect)
                    }
                    .buttonStyle(.plain)
                    .accessibilityHint(Text("Opens connection diagnostics"))
                    .accessibilityIdentifier("connection-line")
                }
            }
            .padding(.horizontal, 40)
        }
    }
}

func herPathLabel(_ path: String) -> String {
    switch path {
    case "quic_lan": String(localized: "QUIC LAN")
    case "quic_ipv6": String(localized: "QUIC IPv6")
    case "direct_lan": String(localized: "Direct LAN")
    case "direct_ipv6": String(localized: "Direct IPv6")
    case "local": String(localized: "Local")
    case "relay": String(localized: "Relay")
    default: String(localized: "Unknown")
    }
}

func herNetworkLabel(_ kind: String) -> String {
    if kind == "offline" { return String(localized: "Offline") }
    let parts = kind.split(separator: "+")
    let vpn = parts.contains("other")
    if parts.contains("wifi") { return vpn ? String(localized: "Wi-Fi (VPN)") : "Wi-Fi" }
    if parts.contains("wired") { return vpn ? String(localized: "Wired (VPN)") : String(localized: "Wired") }
    if parts.contains("cell") { return vpn ? String(localized: "Cellular (VPN)") : String(localized: "Cellular") }
    return kind.isEmpty ? String(localized: "Unknown") : kind
}

/// Whether Her's conversation is open, or her page needs no connection now (her starting there, or without a model;
/// the app in the background): what the line above her box follows. Her's machine offline, it is down.
func herLinkUp(_ chat: HerChat, state: HerEnvState) -> Bool {
    if chat.paused || chat.convUp { return true }
    if case .offline = state { return false }
    return !(state == .ready && !chat.noModel)
}

/// Views in rows as wide as they fit, the next row under: answers to tap, files.
struct HerWrap: Layout {
    var spacing: CGFloat

    func sizeThatFits(proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) -> CGSize {
        let rows = rows(subviews, width: proposal.width ?? .infinity)
        return CGSize(width: rows.map(\.width).max() ?? 0, height: rows.reduce(0) { $0 + $1.height } + spacing * CGFloat(max(0, rows.count - 1)))
    }

    func placeSubviews(in bounds: CGRect, proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) {
        var y = bounds.minY
        for row in rows(subviews, width: bounds.width) {
            var x = bounds.minX
            for i in row.items {
                let size = subviews[i].sizeThatFits(.unspecified)
                subviews[i].place(at: CGPoint(x: x, y: y), proposal: ProposedViewSize(size))
                x += size.width + spacing
            }
            y += row.height + spacing
        }
    }

    private func rows(_ subviews: Subviews, width: CGFloat) -> [(items: [Int], width: CGFloat, height: CGFloat)] {
        var rows: [(items: [Int], width: CGFloat, height: CGFloat)] = []
        for (i, v) in subviews.enumerated() {
            let size = v.sizeThatFits(.unspecified)
            if let last = rows.last, last.width + spacing + size.width <= width {
                rows[rows.count - 1] = (last.items + [i], last.width + spacing + size.width, max(last.height, size.height))
            } else {
                rows.append(([i], size.width, size.height))
            }
        }
        return rows
    }
}

