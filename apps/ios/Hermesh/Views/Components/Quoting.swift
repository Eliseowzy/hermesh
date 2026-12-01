import HermeshHer
import HermeshProto
import SwiftUI
import UIKit

// Selecting a message's words where they are, and quoting them in the next message: replied to, or marked with what
// the owner wants to say about them (docs/message-select-reply.md). Shared by a coding session's page and Her's.

/// A quote the next message carries: words of an earlier message, replied to (Reply) or marked (标记), with what the
/// owner wrote about them.
struct QuoteDraft: Identifiable, Equatable {
    var id = UUID()
    /// The quoted message: a Her row's key, or a session's turn item.
    var ref: String
    var own: Bool
    var text: String
    /// Words selected from the message, not all of it.
    var partial: Bool
    var note = ""
    var mark = false
}

extension QuoteDraft {
    init(_ r: HerReply) { self.init(ref: r.ref, own: r.own, text: r.text, partial: r.partial, note: r.note, mark: r.mark) }

    init(_ q: Hermesh_Session_V1_MessageQuote) { self.init(ref: q.itemID, own: q.own, text: q.text, partial: q.partial, note: q.note, mark: q.mark) }

    var herReply: HerReply { HerReply(ref: ref, own: own, text: text, partial: partial, note: note, mark: mark) }

    var messageQuote: Hermesh_Session_V1_MessageQuote {
        .with {
            $0.itemID = ref
            $0.own = own
            $0.text = text
            $0.partial = partial
            $0.note = note
            $0.mark = mark
        }
    }
}

/// The most quotes one message carries (the core's quotesMax).
let quotesMax = 20

/// One reply with nothing written about it shows as a reply; anything more is a list of marks.
func quotesAreMarks(_ list: [QuoteDraft]) -> Bool { list.count > 1 || list.contains { $0.mark || !$0.note.isEmpty } }

/// A message of marks alone may go with no words of the owner's own; a lone reply may not.
func quotesSendAlone(_ list: [QuoteDraft]) -> Bool { list.contains(where: \.mark) }

/// The next message's quotes with one more: the same words of the same message are kept once (a reply marked after
/// becomes a mark), at most quotesMax.
func adding(_ q: QuoteDraft, to list: [QuoteDraft]) -> [QuoteDraft] {
    var list = list
    let key = { (d: QuoteDraft) in d.text.split(whereSeparator: \.isWhitespace).joined(separator: " ") }
    if let i = list.firstIndex(where: { $0.ref == q.ref && key($0) == key(q) }) {
        if q.mark {
            list[i].mark = true
            list[i].note = q.note
        }
        return list
    }
    guard list.count < quotesMax else { return list }
    list.append(q)
    return list
}

/// The words a quote's card shows, cut as the core cuts them.
private func quoteLine(_ s: String) -> String { s.replacingOccurrences(of: "\n", with: " ") }

// MARK: Selecting in place

/// What selecting in a message does (docs/message-select-reply.md §3): where it was pressed (window coordinates), what
/// its words look like, and Reply, 标记 and the end of it. reply is nil where a reply isn't offered.
struct MessageSelecting {
    var press: CGPoint?
    /// The words' colour: the page's text, or the owner's bubble's.
    var color: UIColor = .label
    /// The handles' and the selection's: the app's tint, or white on the owner's bubble.
    var tint: UIColor = .tintColor
    var reply: ((_ words: String, _ partial: Bool) -> Void)?
    var mark: ((_ words: String, _ partial: Bool) -> Void)?
    var end: () -> Void
    /// What is done to the whole message (回复整条消息, 拷贝整条消息, 从此处重新开始…): the edit menu's 整条消息 ›.
    var message: [MessageAction] = []
}

/// Something done to a whole message, from the edit menu's 整条消息 › while its words are selected in.
struct MessageAction {
    let title: String
    let image: String
    let run: () -> Void
}

extension MessageAction {
    static func copy(_ text: String) -> MessageAction {
        MessageAction(title: String(localized: "Copy Whole Message"), image: "doc.on.doc") { UIPasteboard.general.string = text }
    }

    static func reply(_ run: @escaping () -> Void) -> MessageAction {
        MessageAction(title: String(localized: "Reply to Whole Message"), image: "arrowshape.turn.up.left", run: run)
    }
}

/// A message taller than half the page: touch and hold selects in it where it was pressed, with no preview, which
/// the system would shrink to fit and make unreadable (docs/message-select-reply.md §3.3).
@MainActor func isLongMessage(_ height: CGFloat) -> Bool {
    let page = UIApplication.shared.connectedScenes.compactMap { ($0 as? UIWindowScene)?.keyWindow }.first?.bounds.height ?? 800
    return height > page / 2
}

/// The owner's words as the text view takes them: the body's type and line spacing, as their bubble sets them.
func plainDocument(_ text: String, color: UIColor) -> SelectableDocument {
    let p = NSMutableParagraphStyle()
    p.lineBreakStrategy = .standard
    p.lineSpacing = 3
    let s = NSAttributedString(string: text.replacingOccurrences(of: "\n", with: "\u{2028}"),
                               attributes: [.font: UIFont.preferredFont(forTextStyle: .body), .foregroundColor: color, .paragraphStyle: p])
    return SelectableDocument(text: s, blocks: [NSRange(location: 0, length: s.length)])
}

/// Plain words with those the owner marked underlined in amber, and a quote's words brought here washed in yellow.
func markedWords(_ text: String, marks: [String], flash: String?) -> AttributedString {
    var out = AttributedString(text)
    guard !marks.isEmpty || flash != nil else { return out }
    for (words, flashing) in marks.map({ ($0, false) }) + (flash.map { [($0, true)] } ?? []) {
        for line in words.split(separator: "\n") {
            let line = line.trimmingCharacters(in: .whitespaces)
            guard !line.isEmpty, let found = out.range(of: line) else { continue }
            if flashing {
                out[found].backgroundColor = Color.yellow.opacity(0.45)
            } else {
                out[found].underlineStyle = Text.LineStyle(pattern: .solid, color: Palette.markLine)
                out[found].backgroundColor = Palette.mark
            }
        }
    }
    return out
}

/// A run of a message's words in the system's text view, read only and selectable: the handles, the loupe and the edit
/// menu are the iPhone's, with Reply and 标记 first in it. `press` is where in it the press was, for the run that starts
/// with what was pressed selected and its menu showing; nil for the others. The selection ending ends the selecting.
struct SelectableRun: UIViewRepresentable {
    let document: SelectableDocument
    /// The run is all of the message's words.
    let whole: Bool
    let press: CGPoint?
    let selecting: MessageSelecting

    func makeUIView(context: Context) -> SelectingTextView {
        // TextKit 1, whose lines leave the font's leading out, as SwiftUI's Text does: the words lie where they lay.
        let v = SelectingTextView(usingTextLayoutManager: false)
        v.layoutManager.usesFontLeading = false
        v.isEditable = false
        v.isSelectable = true
        v.isScrollEnabled = false
        v.backgroundColor = .clear
        v.textContainerInset = .zero
        v.textContainer.lineFragmentPadding = 0
        v.dataDetectorTypes = []
        v.delegate = context.coordinator
        v.setContentCompressionResistancePriority(.defaultLow, for: .horizontal)
        v.accessibilityIdentifier = "selecting-text"
        return v
    }

    func updateUIView(_ v: SelectingTextView, context: Context) {
        let c = context.coordinator
        c.parent = self
        if !v.attributedText.isEqual(to: document.text) { v.attributedText = document.text }
        v.tintColor = selecting.tint
        v.resigned = { [weak c] in c?.finish() }
        v.words = { [weak c] range in c?.words(range) ?? "" }
        if let press, !c.started {
            c.started = true
            DispatchQueue.main.async { c.begin(v, at: press) }
        }
    }

    func sizeThatFits(_ proposal: ProposedViewSize, uiView: SelectingTextView, context: Context) -> CGSize? {
        let most = proposal.width ?? uiView.window?.bounds.width ?? 390
        // As wide as its longest line, as the words it stands in for were: a short message keeps its bubble's width.
        let tight = ceil(document.text.boundingRect(with: CGSize(width: most, height: .greatestFiniteMagnitude),
                                                    options: [.usesLineFragmentOrigin, .usesFontLeading], context: nil).width) + 1
        let width = min(most, tight)
        let fit = uiView.sizeThatFits(CGSize(width: width, height: .greatestFiniteMagnitude))
        return CGSize(width: width, height: ceil(fit.height))
    }

    func makeCoordinator() -> Coordinator { Coordinator(parent: self) }

    final class Coordinator: NSObject, UITextViewDelegate, UIEditMenuInteractionDelegate {
        var parent: SelectableRun
        var started = false
        /// What was pressed is selected: from now on an empty selection is the owner's tap away.
        private var selected = false
        private var ended = false
        /// The edit menu shown over what was pressed when the selecting starts: the text view's own appears only on a
        /// tap of the owner's, so this one, with the same actions, is shown at first.
        private var firstMenu: UIEditMenuInteraction?

        init(parent: SelectableRun) { self.parent = parent }

        /// What was pressed selected (its paragraph, list item or heading) and the edit menu over it.
        func begin(_ v: UITextView, at point: CGPoint) {
            // Put in place a moment ago (touch and hold swaps the message for it): it can take the selection once it is
            // in the window.
            if v.window == nil, let s = v as? SelectingTextView {
                s.inWindow = { [weak self, weak s] in
                    guard let self, let s else { return }
                    s.inWindow = nil
                    self.begin(s, at: point)
                }
                return
            }
            let blocks = parent.document.blocks
            let offset = v.closestPosition(to: point).map { v.offset(from: v.beginningOfDocument, to: $0) } ?? 0
            let range = blocks.first { offset >= $0.location && offset <= NSMaxRange($0) } ?? blocks.first ?? NSRange(location: 0, length: v.textStorage.length)
            guard v.becomeFirstResponder() else { return finish() }
            v.selectedRange = range
            selected = true
            Haptic.armed.play()
            let menu = firstMenu ?? UIEditMenuInteraction(delegate: self)
            if firstMenu == nil {
                firstMenu = menu
                v.addInteraction(menu)
            }
            DispatchQueue.main.async { [weak v] in
                guard let v, let text = v.selectedTextRange else { return }
                let rects = v.selectionRects(for: text).map(\.rect).filter { !$0.isEmpty }
                let top = rects.min { $0.minY < $1.minY } ?? v.bounds
                menu.presentEditMenu(with: UIEditMenuConfiguration(identifier: nil, sourcePoint: CGPoint(x: top.midX, y: top.minY)))
            }
        }

        func editMenuInteraction(_ interaction: UIEditMenuInteraction, menuFor configuration: UIEditMenuConfiguration,
                                 suggestedActions: [UIMenuElement]) -> UIMenu? {
            guard let v = interaction.view as? UITextView else { return nil }
            return textView(v, editMenuForTextIn: v.selectedRange, suggestedActions: suggestedActions)
        }

        func editMenuInteraction(_ interaction: UIEditMenuInteraction, targetRectFor configuration: UIEditMenuConfiguration) -> CGRect {
            guard let v = interaction.view as? UITextView, let text = v.selectedTextRange else { return .null }
            return v.selectionRects(for: text).map(\.rect).filter { !$0.isEmpty }.reduce(CGRect.null) { $0.union($1) }
        }

        /// The message's words in a range: a list's markers left out, line separators as line ends.
        func words(_ range: NSRange) -> String {
            let text = parent.document.text
            let range = NSIntersectionRange(range, NSRange(location: 0, length: text.length))
            var out = ""
            text.enumerateAttribute(.notWords, in: range) { skip, r, _ in
                if skip == nil { out += (text.string as NSString).substring(with: r) }
            }
            return out.replacingOccurrences(of: "\u{2028}", with: "\n").trimmingCharacters(in: .whitespacesAndNewlines)
        }

        func textViewDidChangeSelection(_ v: UITextView) {
            // A tap that puts the selection away ends the selecting.
            if selected, v.selectedRange.length == 0, v.isFirstResponder { DispatchQueue.main.async { [weak v] in _ = v?.resignFirstResponder() } }
        }

        func textView(_ v: UITextView, editMenuForTextIn range: NSRange, suggestedActions: [UIMenuElement]) -> UIMenu? {
            let picked = words(range)
            guard !picked.isEmpty else { return UIMenu(children: suggestedActions) }
            let partial = !(parent.whole && range.location == 0 && range.length == v.textStorage.length)
            var first: [UIMenuElement] = []
            if let reply = parent.selecting.reply {
                first.append(UIAction(title: String(localized: "Reply"), image: UIImage(systemName: "arrowshape.turn.up.left")) { [weak v] _ in
                    reply(picked, partial)
                    _ = v?.resignFirstResponder()
                })
            }
            if let mark = parent.selecting.mark {
                first.append(UIAction(title: String(localized: "Mark"), image: UIImage(systemName: "highlighter")) { [weak v] _ in
                    _ = v?.resignFirstResponder()
                    mark(picked, partial)
                })
            }
            // 整条消息 ›, after the system's Copy and Select All, before Look Up, Translate and Share.
            var rest = suggestedActions
            if !parent.selecting.message.isEmpty {
                let whole = UIMenu(title: String(localized: "Whole Message"), image: UIImage(systemName: "text.bubble"),
                                   children: parent.selecting.message.map { a in
                                       UIAction(title: a.title, image: UIImage(systemName: a.image)) { [weak v] _ in
                                           _ = v?.resignFirstResponder()
                                           a.run()
                                       }
                                   })
                let at = rest.firstIndex { ($0 as? UIMenu)?.identifier == .standardEdit }.map { $0 + 1 } ?? rest.count
                rest.insert(whole, at: at)
            }
            return UIMenu(children: first + rest)
        }

        func finish() {
            guard !ended else { return }
            ended = true
            let end = parent.selecting.end
            DispatchQueue.main.async { end() }
        }
    }
}

/// The text view of a run being selected in: its Copy copies the message's words (no list markers), and its going
/// away ends the selecting.
final class SelectingTextView: UITextView {
    var resigned: (() -> Void)?
    var words: ((NSRange) -> String)?
    /// Once it is in a window.
    var inWindow: (() -> Void)?

    override func didMoveToWindow() {
        super.didMoveToWindow()
        if window != nil, let inWindow { DispatchQueue.main.async { inWindow() } }
    }

    override func resignFirstResponder() -> Bool {
        let done = super.resignFirstResponder()
        if done { resigned?() }
        return done
    }

    override func copy(_ sender: Any?) {
        guard let words, selectedRange.length > 0 else { return super.copy(sender) }
        UIPasteboard.general.string = words(selectedRange)
    }
}

/// Where a message was last pressed, in window coordinates: a recognizer that fails at once, so the touch is every
/// other gesture's (the menu of touch and hold, the scroll), and Select Text knows what was pressed.
private struct PressRecorder: UIGestureRecognizerRepresentable {
    let pressed: (CGPoint) -> Void

    func makeUIGestureRecognizer(context: Context) -> Recorder {
        let r = Recorder()
        r.cancelsTouchesInView = false
        r.delaysTouchesBegan = false
        r.delaysTouchesEnded = false
        return r
    }

    func updateUIGestureRecognizer(_ r: Recorder, context: Context) { r.pressed = pressed }

    final class Recorder: UIGestureRecognizer {
        var pressed: ((CGPoint) -> Void)?

        override func touchesBegan(_ touches: Set<UITouch>, with event: UIEvent) {
            if let at = touches.first?.location(in: nil) { pressed?(at) }
            state = .failed
        }
    }
}

extension View {
    /// Keeps where the message was last pressed, for Select Text.
    func recordsPress(_ pressed: @escaping (CGPoint) -> Void) -> some View { gesture(PressRecorder(pressed: pressed)) }

    /// Touch and hold on a long message (`long`), where it was pressed (window coordinates): it selects there at once.
    /// Off, the message's own menu is the touch and hold.
    func holdsToSelect(_ long: Bool, _ held: @escaping (CGPoint) -> Void) -> some View { gesture(HoldToSelect(enabled: long, held: held)) }

    /// While a message's words are selected in, the message is outlined faintly: 整条消息 › is about it.
    func selectingOutline(_ on: Bool, radius: CGFloat = 18, inset: CGFloat = 0) -> some View {
        overlay {
            if on {
                RoundedRectangle(cornerRadius: radius + inset, style: .continuous)
                    .stroke(Color.accentColor.opacity(0.45), lineWidth: 1.5)
                    .padding(-inset)
                    .allowsHitTesting(false)
                    .transition(.opacity)
            }
        }
    }
}

/// Touch and hold: once the finger has rested 0.45 s without moving, where it was pressed (window coordinates). It
/// never takes the touch, so no gesture around it (the conversation's scroll and its taps, the swipe that replies)
/// waits on it or keeps it waiting: it watches the touch and calls back, as PressRecorder does.
private struct HoldToSelect: UIGestureRecognizerRepresentable {
    let enabled: Bool
    let held: (CGPoint) -> Void

    func makeUIGestureRecognizer(context: Context) -> Hold {
        let r = Hold()
        r.cancelsTouchesInView = false
        r.delaysTouchesBegan = false
        r.delaysTouchesEnded = false
        return r
    }

    func updateUIGestureRecognizer(_ r: Hold, context: Context) {
        r.isEnabled = enabled
        r.held = held
    }

    final class Hold: UIGestureRecognizer {
        var held: ((CGPoint) -> Void)?
        private var from: CGPoint?
        private var timer: Timer?

        override func touchesBegan(_ touches: Set<UITouch>, with event: UIEvent) {
            guard touches.count == 1, from == nil, let at = touches.first?.location(in: nil) else { return stop() }
            from = at
            timer = Timer.scheduledTimer(withTimeInterval: 0.45, repeats: false) { [weak self] _ in
                MainActor.assumeIsolated {
                    guard let self, let from = self.from else { return }
                    self.held?(from)
                    self.stop()
                }
            }
        }

        override func touchesMoved(_ touches: Set<UITouch>, with event: UIEvent) {
            guard let from, let at = touches.first?.location(in: nil) else { return }
            if hypot(at.x - from.x, at.y - from.y) > 10 { stop() }
        }

        override func touchesEnded(_ touches: Set<UITouch>, with event: UIEvent) { stop() }
        override func touchesCancelled(_ touches: Set<UITouch>, with event: UIEvent) { stop() }

        private func stop() {
            timer?.invalidate()
            timer = nil
            from = nil
            if state == .possible { state = .failed }
        }

        override func reset() {
            super.reset()
            timer?.invalidate()
            timer = nil
            from = nil
        }
    }
}

// MARK: Above the composer

/// What the next message quotes, above its words (docs/message-select-reply.md §4): one reply as a reply's bar; marks,
/// or more than one, as a line that opens into their list. `wholeAsReply`: a whole message is pointed at (Her), not
/// quoted (a coding session).
struct QuotesAbove: View {
    @Binding var quotes: [QuoteDraft]
    /// Who the quoted messages are, when they are not the owner's: Her, Claude Code, …
    let name: String
    var wholeAsReply = true
    /// The reply bar's and its ×'s identifiers (Her's tests know them as her-reply-bar and her-reply-cancel).
    var barID = "quote-bar"
    var cancelID = "quote-remove"
    let edit: (QuoteDraft) -> Void
    @State private var open = false

    var body: some View {
        Group {
            if quotes.isEmpty {
                EmptyView()
            } else if !quotesAreMarks(quotes), let q = quotes.first {
                replyBar(q)
            } else if open {
                list
            } else {
                line
            }
        }
        .onChange(of: quotes.count) { if quotes.count < 2 && !quotes.contains(where: \.mark) { open = false } }
    }

    private func replyBar(_ q: QuoteDraft) -> some View {
        let whole = !q.partial && wholeAsReply
        let head: String = switch (whole, q.own, q.partial) {
        case (true, false, _): String(localized: "Replying to \(name)")
        case (true, true, _): String(localized: "Replying to Your Message")
        case (false, false, true): String(localized: "Quoting Part of \(name)’s Message")
        case (false, true, true): String(localized: "Quoting Part of Your Message")
        case (false, false, false): String(localized: "Quoting \(name)’s Message")
        case (false, true, false): String(localized: "Quoting your own message")
        }
        return HStack(spacing: 9) {
            if !whole { RoundedRectangle(cornerRadius: 1.5).fill(Color.accentColor).frame(width: 3) }
            VStack(alignment: .leading, spacing: 1) {
                HStack(spacing: 5) {
                    if whole { Image(systemName: "arrowshape.turn.up.left") }
                    Text(head)
                }
                .font(.footnote.weight(.semibold)).foregroundStyle(Color.accentColor)
                if whole {
                    Text(verbatim: quoteLine(q.text)).font(.subheadline).foregroundStyle(.secondary).lineLimit(1)
                } else {
                    Text(verbatim: "“\(q.text)”").font(.subheadline).foregroundStyle(.primary).lineLimit(2)
                }
            }
            .frame(maxWidth: .infinity, alignment: .leading)
            .accessibilityElement(children: .combine)
            cancel(String(localized: "Cancel Reply"), id: cancelID) { withAnimation(.snappy(duration: 0.2)) { quotes = [] } }
        }
        .fixedSize(horizontal: false, vertical: true)
        .padding(.leading, 10).padding(.top, 4)
        .transition(.opacity.combined(with: .move(edge: .bottom)))
        .accessibilityElement(children: .contain)
        .accessibilityIdentifier(barID)
    }

    /// The marks, folded: how many, and the last one's words or what was written about it.
    private var line: some View {
        let last = quotes.last!
        return Button { withAnimation(.snappy(duration: 0.22)) { open = true } } label: {
            HStack(spacing: 9) {
                RoundedRectangle(cornerRadius: 1.5).fill(Palette.markLine).frame(width: 3)
                VStack(alignment: .leading, spacing: 1) {
                    Label { Text("\(quotes.count) Marked") } icon: { Image(systemName: "highlighter").foregroundStyle(Palette.markLine) }
                        .font(.footnote.weight(.semibold)).foregroundStyle(.primary)
                    Text(verbatim: last.note.isEmpty ? "“\(quoteLine(last.text))”" : last.note)
                        .font(.subheadline).foregroundStyle(.secondary).lineLimit(1)
                }
                .frame(maxWidth: .infinity, alignment: .leading)
                Image(systemName: "chevron.up").font(.footnote.weight(.semibold)).foregroundStyle(.secondary).frame(width: 36, height: 36)
            }
            // As tall as its two lines: the bar beside them would take all the height there is.
            .fixedSize(horizontal: false, vertical: true)
            .contentShape(.rect)
        }
        .buttonStyle(.plain)
        .padding(.leading, 10).padding(.top, 4)
        .transition(.opacity.combined(with: .move(edge: .bottom)))
        .accessibilityIdentifier("quote-tray")
    }

    /// The marks, open: each its words and what was written, to change by a tap or take away.
    private var list: some View {
        VStack(alignment: .leading, spacing: 0) {
            HStack {
                Text("\(quotes.count) Marked · Sent with This Message").font(.footnote.weight(.semibold)).foregroundStyle(.secondary)
                Spacer()
                Button("Collapse") { withAnimation(.snappy(duration: 0.22)) { open = false } }
                    .font(.subheadline.weight(.semibold))
                    .accessibilityIdentifier("quote-tray-collapse")
            }
            .padding(.horizontal, 12).padding(.top, 8).padding(.bottom, 4)
            ScrollView {
                VStack(alignment: .leading, spacing: 0) {
                    ForEach(quotes) { q in
                        HStack(alignment: .top, spacing: 9) {
                            RoundedRectangle(cornerRadius: 1.5).fill(q.mark ? Palette.markLine : Color.accentColor).frame(width: 3)
                            VStack(alignment: .leading, spacing: 2) {
                                Text(verbatim: whose(q)).font(.caption).foregroundStyle(.secondary)
                                Text(verbatim: "“\(q.text)”").font(.subheadline).lineLimit(2)
                                if q.note.isEmpty {
                                    Text("Add a Line").font(.subheadline).foregroundStyle(Color.accentColor)
                                } else {
                                    Text(verbatim: q.note).font(.subheadline).foregroundStyle(.secondary)
                                }
                            }
                            .frame(maxWidth: .infinity, alignment: .leading)
                            .contentShape(.rect)
                            .onTapGesture { edit(q) }
                            cancel(String(localized: "Remove"), id: "quote-remove") { withAnimation(.snappy(duration: 0.2)) { quotes.removeAll { $0.id == q.id } } }
                        }
                        .fixedSize(horizontal: false, vertical: true)
                        .padding(.leading, 12).padding(.vertical, 7)
                        .accessibilityElement(children: .contain)
                        .accessibilityIdentifier("quote-tray-item")
                        if q.id != quotes.last?.id { Divider().padding(.leading, 24) }
                    }
                }
            }
            .frame(maxHeight: 268)
            .fixedSize(horizontal: false, vertical: true)
        }
        .transition(.opacity.combined(with: .move(edge: .bottom)))
        .accessibilityElement(children: .contain)
        .accessibilityIdentifier("quote-tray-list")
    }

    private func whose(_ q: QuoteDraft) -> String {
        switch (q.own, q.partial) {
        case (false, true): String(localized: "\(name)’s Words")
        case (true, true): String(localized: "Your Words")
        case (false, false): name
        case (true, false): String(localized: "You")
        }
    }

    private func cancel(_ label: String, id: String, _ action: @escaping () -> Void) -> some View {
        Button(action: action) {
            Image(systemName: "xmark.circle.fill").font(.title3).foregroundStyle(.tertiary).frame(width: 36, height: 36).contentShape(.rect)
        }
        .buttonStyle(.plain)
        .accessibilityLabel(Text(label))
        .accessibilityIdentifier(id)
    }
}

/// 标记's sheet: the words, and what the owner wants to say about them, if anything. Done keeps it and goes back to
/// reading.
struct MarkSheet: View {
    let quote: QuoteDraft
    let name: String
    let done: (String) -> Void
    @State private var note: String
    @FocusState private var focused: Bool
    @Environment(\.dismiss) private var dismiss

    init(quote: QuoteDraft, name: String, done: @escaping (String) -> Void) {
        self.quote = quote
        self.name = name
        self.done = done
        _note = State(initialValue: quote.note)
    }

    var body: some View {
        NavigationStack {
            VStack(alignment: .leading, spacing: 10) {
                HStack(alignment: .top, spacing: 9) {
                    RoundedRectangle(cornerRadius: 1.5).fill(Palette.markLine).frame(width: 3)
                    VStack(alignment: .leading, spacing: 2) {
                        Text(verbatim: quote.own ? String(localized: "Your Words") : String(localized: "\(name)’s Words"))
                            .font(.caption.weight(.semibold)).foregroundStyle(.secondary)
                        Text(verbatim: quote.text).font(.subheadline).lineLimit(4)
                    }
                    .frame(maxWidth: .infinity, alignment: .leading)
                }
                .fixedSize(horizontal: false, vertical: true)
                .padding(10)
                .background(Color(.systemBackground), in: RoundedRectangle(cornerRadius: 12, style: .continuous))
                TextField(String(localized: "Ask, or Say Something (Optional)"), text: $note, axis: .vertical)
                    .lineLimit(3 ... 6)
                    .focused($focused)
                    .padding(12)
                    .background(Color(.systemBackground), in: RoundedRectangle(cornerRadius: 12, style: .continuous))
                    .accessibilityIdentifier("mark-note")
                Spacer(minLength: 0)
            }
            .padding(.horizontal, 16).padding(.top, 4)
            .background(Color(.systemGroupedBackground))
            .navigationTitle("Mark")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) { Button("Cancel") { dismiss() }.accessibilityIdentifier("mark-cancel") }
                ToolbarItem(placement: .confirmationAction) {
                    Button("Done") {
                        done(note.trimmingCharacters(in: .whitespacesAndNewlines))
                        dismiss()
                    }
                    .accessibilityIdentifier("mark-done")
                }
            }
        }
        .presentationDetents([.height(320), .medium])
        .onAppear { focused = true }
        .accessibilityIdentifier("mark-sheet")
    }
}

// MARK: In the sent bubble

/// What a sent message quotes, at the top of the owner's bubble (docs/message-select-reply.md §4): a whole message
/// pointed at in one line (Her), words quoted in a panel, marks a panel each with what was written under the words,
/// the first two and how many more. A tap brings the quoted message into view.
struct QuotedInBubble: View {
    let quotes: [QuoteDraft]
    let name: String
    var wholeAsReply = true
    /// White on the owner's blue bubble; the page's text on another sender's.
    var onBlue = true
    let show: (QuoteDraft) -> Void
    @State private var all = false

    var body: some View {
        VStack(alignment: .leading, spacing: 6) {
            if !quotesAreMarks(quotes), let q = quotes.first {
                if !q.partial && wholeAsReply {
                    Button { show(q) } label: {
                        HStack(spacing: 6) {
                            Image(systemName: "arrowshape.turn.up.left").font(.footnote)
                            Text(verbatim: q.own ? String(localized: "You") : name).font(.subheadline.weight(.semibold))
                            Text(verbatim: quoteLine(q.text)).font(.subheadline).opacity(0.82).lineLimit(1)
                        }
                        .padding(.horizontal, 8).padding(.vertical, 4)
                        .frame(maxWidth: .infinity, alignment: .leading)
                        .background(panel, in: RoundedRectangle(cornerRadius: 10, style: .continuous))
                    }
                    .buttonStyle(.plain)
                    .accessibilityLabel(Text(verbatim: "\(q.own ? String(localized: "You") : name): \(q.text)"))
                    .accessibilityIdentifier("her-quote")
                } else {
                    card(q, lines: 3)
                }
            } else {
                ForEach(all ? quotes : Array(quotes.prefix(2))) { card($0, lines: 2) }
                if quotes.count > 2 && !all {
                    Button { withAnimation(.snappy(duration: 0.22)) { all = true } } label: {
                        Text("\(quotes.count - 2) More Marked").font(.subheadline.weight(.semibold)).underline()
                    }
                    .buttonStyle(.plain)
                    .frame(minHeight: 28)
                    .accessibilityIdentifier("message-quote-more")
                }
            }
        }
        .padding(.horizontal, -5).padding(.top, -1)
    }

    private var panel: Color { onBlue ? .white.opacity(0.16) : Palette.fill2 }

    private func card(_ q: QuoteDraft, lines: Int) -> some View {
        let who = switch (q.own, q.partial) {
        case (false, true): String(localized: "\(name)’s Words")
        case (true, true): String(localized: "Your Words")
        case (false, false): name
        case (true, false): String(localized: "You")
        }
        return Button { show(q) } label: {
            HStack(alignment: .top, spacing: 8) {
                RoundedRectangle(cornerRadius: 1.5).fill(onBlue ? Color.white.opacity(0.85) : Color.accentColor).frame(width: 3)
                VStack(alignment: .leading, spacing: 2) {
                    Text(verbatim: who).font(.footnote.weight(.semibold)).opacity(0.9)
                    Text(verbatim: "“\(q.text)”").font(.subheadline).opacity(0.82).lineLimit(lines).multilineTextAlignment(.leading)
                    if !q.note.isEmpty {
                        Text(verbatim: q.note).font(.body.weight(.medium)).multilineTextAlignment(.leading).padding(.top, 1)
                    }
                }
                .frame(maxWidth: .infinity, alignment: .leading)
            }
            .fixedSize(horizontal: false, vertical: true)
            .padding(.horizontal, 8).padding(.vertical, 6)
            .background(panel, in: RoundedRectangle(cornerRadius: 11, style: .continuous))
        }
        .buttonStyle(.plain)
        .accessibilityElement(children: .combine)
        .accessibilityLabel(Text(verbatim: "\(who): \(q.text)\(q.note.isEmpty ? "" : ". \(q.note)")"))
        .accessibilityIdentifier("message-quote")
    }
}
