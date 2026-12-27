import HermeshHer
import HermeshProto
import SwiftUI
import UIKit
import UIKit.UIGestureRecognizerSubclass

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
    /// An answer taken back from the session's side chat (docs/side-chat.md §10).
    var side = false
}

extension QuoteDraft {
    init(_ r: HerReply) { self.init(ref: r.ref, own: r.own, text: r.text, partial: r.partial, note: r.note, mark: r.mark) }

    init(_ q: Hermesh_Session_V1_MessageQuote) { self.init(ref: q.itemID, own: q.own, text: q.text, partial: q.partial, note: q.note, mark: q.mark, side: q.side) }

    var herReply: HerReply { HerReply(ref: ref, own: own, text: text, partial: partial, note: note, mark: mark) }

    var messageQuote: Hermesh_Session_V1_MessageQuote {
        .with {
            $0.itemID = ref
            $0.own = own
            $0.text = text
            $0.partial = partial
            $0.note = note
            $0.mark = mark
            $0.side = side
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

/// What selecting in a message does: how its selection and handles are tinted, Reply and 标记 on the selected range,
/// and 整条消息 › on the whole message. `reply` is nil where a reply isn't offered.
struct MessageSelecting {
    /// The handles' and the selection's: the app's tint, or white on the owner's bubble.
    var tint: UIColor = .tintColor
    /// Selects all of the run at once on touch-and-hold (Her's bubbles), rather than the pressed word alone.
    var selectAll = false
    /// The whole message's raw text when `selectAll` is true, so Copy and Reply on the full selection act on all of it.
    var fullText: String?
    var reply: ((_ words: String, _ partial: Bool) -> Void)?
    var mark: ((_ words: String, _ partial: Bool) -> Void)?
    /// 旁问: asks about the words in the session's side chat.
    var aside: ((_ words: String, _ partial: Bool) -> Void)?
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

/// One leaf text block (paragraph or heading) within a selectable prose run, paired 1-to-1 with SwiftUI's leaf Text view.
nonisolated struct SelectableLeaf: Equatable, Sendable {
    var paragraphRange: NSRange
    var wordsRange: NSRange
    var hasMarker: Bool
    var markerIndent: CGFloat
    var baseLineSpacing: CGFloat
    var fallbackSpacing: CGFloat
    var fallbackBefore: CGFloat
    var hasTrailingNewline: Bool
}

/// A run of words as the text view takes it, laid out over the visible SwiftUI text so glyph metrics match in place.
struct SelectableDocument {
    let text: NSAttributedString
    var leaves: [SelectableLeaf] = []
}

/// Forwards each leaf SwiftUI Text's rendered frame inside a prose run directly to `SelectingHostView` without mutating
/// SwiftUI state (zero extra SwiftUI body passes or layout loops).
final class ProseLayoutBox {
    let spaceID = UUID()
    private(set) var frames: [Int: CGRect] = [:]
    weak var hostView: SelectingHostView?

    func update(index: Int, rect: CGRect) {
        guard rect.width > 0, rect.height > 0 else { return }
        if let old = frames[index],
           abs(old.minX - rect.minX) < 0.1,
           abs(old.minY - rect.minY) < 0.1,
           abs(old.width - rect.width) < 0.1,
           abs(old.height - rect.height) < 0.1 {
            return
        }
        frames[index] = rect
        hostView?.noteFramesChanged()
    }
}

private func isFullWordsRange(_ range: NSRange, in text: NSAttributedString) -> Bool {
    guard text.length > 0, range.length > 0 else { return false }
    if range.location == 0, range.length == text.length { return true }
    var firstWord: Int?
    var lastWordEnd = 0
    text.enumerateAttributes(in: NSRange(location: 0, length: text.length)) { attrs, r, _ in
        guard attrs[.notWords] == nil else { return }
        let sub = (text.string as NSString).substring(with: r)
        if sub.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty { return }
        if firstWord == nil { firstWord = r.location }
        lastWordEnd = NSMaxRange(r)
    }
    guard let firstWord, lastWordEnd > firstWord else { return false }
    return range.location <= firstWord && NSMaxRange(range) >= lastWordEnd
}

extension NSAttributedString.Key {
    /// Not the message's words (list markers, thin-space tag padding): left out of what is copied or quoted.
    static let notWords = NSAttributedString.Key("io.hermesh.notWords")
    /// A link or file tag opened on a single tap while nothing is selected, with no preview popup on touch and hold.
    static let tapLink = NSAttributedString.Key("io.hermesh.tapLink")
    /// Original TeX of an inline math attachment, restored when copied or quoted.
    static let mathSource = NSAttributedString.Key("io.hermesh.mathSource")
}

/// Plain bubble words with the body's type and line spacing, transparent so the SwiftUI text beneath draws unchanged.
func plainDocument(_ text: String) -> SelectableDocument {
    let p = NSMutableParagraphStyle()
    p.lineBreakStrategy = .standard
    p.lineSpacing = 3
    let s = NSAttributedString(string: text.replacingOccurrences(of: "\n", with: "\u{2028}"),
                               attributes: [.font: UIFont.preferredFont(forTextStyle: .body), .foregroundColor: UIColor.clear, .paragraphStyle: p])
    let r = NSRange(location: 0, length: s.length)
    let leaves = s.length > 0 ? [SelectableLeaf(paragraphRange: r, wordsRange: r, hasMarker: false, markerIndent: 0,
                                                baseLineSpacing: 3, fallbackSpacing: 0, fallbackBefore: 0, hasTrailingNewline: false)] : []
    return SelectableDocument(text: s, leaves: leaves)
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

/// A transparent read-only system text view laid directly over a message's visible SwiftUI words: visual rendering
/// never changes, while touch-and-hold, double-tap, the loupe, handles and the edit menu (Reply, 标记, Copy, Select All,
/// 整条消息 ›) work natively like a non-editable text box.
struct SelectableRun: UIViewRepresentable {
    let document: SelectableDocument
    /// The run is all of the message's words.
    let whole: Bool
    let selecting: MessageSelecting
    var layoutBox: ProseLayoutBox? = nil
    var isProseRun = false
    @Environment(\.openURL) private var openURL

    func makeUIView(context: Context) -> SelectingHostView {
        let host = SelectingHostView()
        let v = host.textView
        let c = context.coordinator
        v.delegate = c
        let linkTap = LinkTapGestureRecognizer(target: c, action: #selector(Coordinator.tappedLink(_:)))
        linkTap.cancelsTouchesInView = false
        linkTap.delegate = c
        v.addGestureRecognizer(linkTap)
        c.linkTap = linkTap
        let hold = UILongPressGestureRecognizer(target: c, action: #selector(Coordinator.heldSelectAll(_:)))
        hold.minimumPressDuration = 0.45
        hold.allowableMovement = 10
        hold.delaysTouchesBegan = false
        hold.delegate = c
        v.addGestureRecognizer(hold)
        c.selectAllHold = hold
        return host
    }

    func updateUIView(_ host: SelectingHostView, context: Context) {
        let v = host.textView
        let c = context.coordinator
        c.parent = self
        c.openURL = openURL
        host.bind(layoutBox: layoutBox, isProseRun: isProseRun)
        if c.lastText == nil || c.lastText?.isEqual(to: document.text) == false || c.lastLeaves != document.leaves {
            c.lastText = NSAttributedString(attributedString: document.text)
            c.lastLeaves = document.leaves
            let keep = c.isSelected ? v.selectedRange : nil
            c.updatingText = true
            v.setDocument(document, keepSelection: keep)
            c.updatingText = false
            if v.isFirstResponder || v.selectedRange.length > 0 {
                host.syncLeafFrames()
            }
        }
        v.tintColor = selecting.tint
        v.fullCopy = (selecting.selectAll && whole) ? selecting.fullText : nil
        v.dismissOnCopy = selecting.selectAll
        v.words = { [weak c] range in c?.words(range) ?? "" }
    }

    func sizeThatFits(_ proposal: ProposedViewSize, uiView: SelectingHostView, context: Context) -> CGSize? {
        guard let w = proposal.width, let h = proposal.height else { return nil }
        return CGSize(width: w, height: h)
    }

    func makeCoordinator() -> Coordinator { Coordinator(parent: self, openURL: openURL) }

    final class Coordinator: NSObject, UITextViewDelegate, UIGestureRecognizerDelegate, UIEditMenuInteractionDelegate {
        var parent: SelectableRun
        var openURL: OpenURLAction
        var lastText: NSAttributedString?
        var lastLeaves: [SelectableLeaf] = []
        var updatingText = false
        weak var linkTap: UITapGestureRecognizer?
        weak var selectAllHold: UILongPressGestureRecognizer?
        private var hadSelection = false
        var isSelected: Bool { hadSelection }
        private var firstMenu: UIEditMenuInteraction?
        private var holdWindowY: CGFloat = 0
        private var settleTask: Task<Void, Never>?

        init(parent: SelectableRun, openURL: OpenURLAction) {
            self.parent = parent
            self.openURL = openURL
        }

        /// The message's words in a range: list markers and tag padding left out, inline math restored to TeX, line separators as line ends.
        func words(_ range: NSRange) -> String {
            let text = parent.document.text
            let range = NSIntersectionRange(range, NSRange(location: 0, length: text.length))
            var out = ""
            text.enumerateAttributes(in: range) { attrs, r, _ in
                if attrs[.notWords] != nil { return }
                if let math = attrs[.mathSource] as? String {
                    out += math
                } else {
                    out += (text.string as NSString).substring(with: r)
                }
            }
            return out.replacingOccurrences(of: "\u{2028}", with: "\n").trimmingCharacters(in: .whitespacesAndNewlines)
        }

        func textViewDidChangeSelection(_ v: UITextView) {
            guard !updatingText else { return }
            let has = v.selectedRange.length > 0
            v.superview?.accessibilityElementsHidden = !has
            v.accessibilityElementsHidden = !has
            v.isAccessibilityElement = has
            v.accessibilityIdentifier = has ? "selecting-text" : nil
            v.accessibilityValue = has ? words(v.selectedRange) : nil
            if hadSelection, !has, v.isFirstResponder {
                if (v as? SelectingTextView)?.holdingSelectAll == true, v.textStorage.length > 0 {
                    v.selectedRange = NSRange(location: 0, length: v.textStorage.length)
                    return
                }
                hadSelection = false
                DispatchQueue.main.async { [weak v] in _ = v?.resignFirstResponder() }
            } else if has {
                hadSelection = true
            }
        }

        func textView(_ v: UITextView, editMenuForTextIn range: NSRange, suggestedActions: [UIMenuElement]) -> UIMenu? {
            let picked = words(range)
            guard !picked.isEmpty else { return UIMenu(children: suggestedActions) }
            let fullSelected = parent.whole && isFullWordsRange(range, in: v.textStorage)
            let partial = !fullSelected
            let replyWords = (parent.selecting.selectAll && fullSelected) ? (parent.selecting.fullText ?? picked) : picked
            var first: [UIMenuElement] = []
            if let reply = parent.selecting.reply {
                first.append(UIAction(title: String(localized: "Reply"), image: UIImage(systemName: "arrowshape.turn.up.left")) { [weak v] _ in
                    (v as? SelectingTextView)?.holdingSelectAll = false
                    reply(replyWords, partial)
                    _ = v?.resignFirstResponder()
                })
            }
            if let mark = parent.selecting.mark {
                first.append(UIAction(title: String(localized: "Mark"), image: UIImage(systemName: "highlighter")) { [weak v] _ in
                    (v as? SelectingTextView)?.holdingSelectAll = false
                    _ = v?.resignFirstResponder()
                    mark(replyWords, partial)
                })
            }
            if let aside = parent.selecting.aside {
                first.append(UIAction(title: String(localized: "Ask Aside"), image: UIImage(systemName: "bubble.left.and.text.bubble.right")) { [weak v] _ in
                    (v as? SelectingTextView)?.holdingSelectAll = false
                    _ = v?.resignFirstResponder()
                    aside(replyWords, partial)
                })
            }
            // 整条消息 ›, after the system's Copy and Select All, before Look Up, Translate and Share.
            var rest = suggestedActions
            if !parent.selecting.message.isEmpty {
                let whole = UIMenu(title: String(localized: "Whole Message"), image: UIImage(systemName: "text.bubble"),
                                   children: parent.selecting.message.map { a in
                                       UIAction(title: a.title, image: UIImage(systemName: a.image)) { [weak v] _ in
                                           (v as? SelectingTextView)?.holdingSelectAll = false
                                           _ = v?.resignFirstResponder()
                                           a.run()
                                       }
                                   })
                let at = rest.firstIndex { ($0 as? UIMenu)?.identifier == .standardEdit }.map { $0 + 1 } ?? rest.count
                rest.insert(whole, at: at)
            }
            return UIMenu(children: first + rest)
        }

        @objc func heldSelectAll(_ g: UILongPressGestureRecognizer) {
            guard parent.selecting.selectAll, let v = g.view as? SelectingTextView, v.textStorage.length > 0 else { return }
            let point = g.location(in: v)
            let full = NSRange(location: 0, length: v.textStorage.length)
            switch g.state {
            case .began:
                settleTask?.cancel()
                hideKeyboard()
                v.holdingSelectAll = true
                guard v.becomeFirstResponder() else {
                    v.holdingSelectAll = false
                    return
                }
                v.selectedRange = full
                Haptic.armed.play()
                holdWindowY = v.convert(v.bounds, to: nil).minY
                let menu = ensureMenu(on: v)
                DispatchQueue.main.async { [weak self, weak v] in
                    guard let self, let v, let src = self.menuSourcePoint(in: v, fallback: point) else { return }
                    menu.presentEditMenu(with: UIEditMenuConfiguration(identifier: nil, sourcePoint: src))
                }
            case .ended, .cancelled, .failed:
                if g.state == .ended, v.isFirstResponder, v.selectedRange != full {
                    v.selectedRange = full
                }
                let startY = holdWindowY
                settleTask?.cancel()
                settleTask = Task { @MainActor [weak self, weak v] in
                    guard let v else { return }
                    var prev = v.convert(v.bounds, to: nil).minY
                    for _ in 0 ..< 8 {
                        try? await Task.sleep(for: .milliseconds(60))
                        guard !Task.isCancelled, v.window != nil else { break }
                        let cur = v.convert(v.bounds, to: nil).minY
                        if abs(cur - prev) < 0.5 { break }
                        prev = cur
                    }
                    try? await Task.sleep(for: .milliseconds(80))
                    v.holdingSelectAll = false
                    guard !Task.isCancelled, g.state != .cancelled, let self, v.isFirstResponder, v.window != nil else { return }
                    let nowY = v.convert(v.bounds, to: nil).minY
                    if abs(nowY - startY) > 2, let src = self.menuSourcePoint(in: v, fallback: point) {
                        self.ensureMenu(on: v).presentEditMenu(with: UIEditMenuConfiguration(identifier: nil, sourcePoint: src))
                    }
                }
            default:
                break
            }
        }

        private func ensureMenu(on v: UIView) -> UIEditMenuInteraction {
            if let firstMenu { return firstMenu }
            let m = UIEditMenuInteraction(delegate: self)
            firstMenu = m
            v.addInteraction(m)
            return m
        }

        private func visibleRect(in v: UITextView) -> CGRect {
            guard let win = v.window else { return v.bounds }
            let safe = win.bounds.inset(by: UIEdgeInsets(
                top: max(win.safeAreaInsets.top + 52, 100),
                left: 12,
                bottom: max(win.safeAreaInsets.bottom + 64, 96),
                right: 12
            ))
            let inView = v.convert(safe, from: nil)
            let clipped = v.bounds.intersection(inView)
            return clipped.isNull || clipped.isEmpty ? v.bounds : clipped
        }

        private func menuSourcePoint(in v: UITextView, fallback: CGPoint) -> CGPoint? {
            guard let text = v.selectedTextRange else { return nil }
            let rects = v.selectionRects(for: text).map(\.rect).filter { !$0.isEmpty }
            let top = rects.min { $0.minY < $1.minY } ?? v.bounds
            let vis = visibleRect(in: v)
            let y = top.minY >= vis.minY ? top.minY : min(max(fallback.y, vis.minY), vis.maxY)
            return CGPoint(x: top.midX, y: y)
        }

        func editMenuInteraction(_ interaction: UIEditMenuInteraction, menuFor configuration: UIEditMenuConfiguration,
                                 suggestedActions: [UIMenuElement]) -> UIMenu? {
            guard let v = interaction.view as? UITextView else { return nil }
            return textView(v, editMenuForTextIn: v.selectedRange, suggestedActions: suggestedActions)
        }

        func editMenuInteraction(_ interaction: UIEditMenuInteraction, targetRectFor configuration: UIEditMenuConfiguration) -> CGRect {
            guard let v = interaction.view as? UITextView, let text = v.selectedTextRange else { return .null }
            let union = v.selectionRects(for: text).map(\.rect).filter { !$0.isEmpty }.reduce(CGRect.null) { $0.union($1) }
            guard !union.isNull else { return .null }
            let clipped = union.intersection(visibleRect(in: v))
            return clipped.isNull || clipped.isEmpty ? union : clipped
        }

        @objc func tappedLink(_ g: UITapGestureRecognizer) {
            guard g.state == .ended, let v = g.view as? UITextView, v.selectedRange.length == 0,
                  let url = link(at: g.location(in: v), in: v) else { return }
            openURL(url)
        }

        func gestureRecognizer(_ gestureRecognizer: UIGestureRecognizer, shouldReceive touch: UITouch) -> Bool {
            if gestureRecognizer === linkTap {
                guard let v = gestureRecognizer.view as? UITextView, v.selectedRange.length == 0,
                      !LinkTapGestureRecognizer.shouldSuppressOnTouchBegan(in: v) else { return false }
                return link(at: touch.location(in: v), in: v) != nil
            }
            if gestureRecognizer === selectAllHold {
                guard parent.selecting.selectAll, let v = gestureRecognizer.view as? UITextView else { return false }
                return v.selectedRange.length == 0 && v.textStorage.length > 0
            }
            return true
        }

        func gestureRecognizer(_ gestureRecognizer: UIGestureRecognizer, shouldRecognizeSimultaneouslyWith otherGestureRecognizer: UIGestureRecognizer) -> Bool {
            if gestureRecognizer === linkTap || otherGestureRecognizer === linkTap {
                if gestureRecognizer is UIPanGestureRecognizer || otherGestureRecognizer is UIPanGestureRecognizer {
                    return false
                }
            }
            if gestureRecognizer === selectAllHold, otherGestureRecognizer.view === gestureRecognizer.view, otherGestureRecognizer is UILongPressGestureRecognizer {
                return false
            }
            return true
        }

        func gestureRecognizer(_ gestureRecognizer: UIGestureRecognizer, shouldBeRequiredToFailBy otherGestureRecognizer: UIGestureRecognizer) -> Bool {
            if gestureRecognizer === selectAllHold, parent.selecting.selectAll,
               otherGestureRecognizer.view === gestureRecognizer.view,
               otherGestureRecognizer !== linkTap,
               otherGestureRecognizer is UILongPressGestureRecognizer {
                return (gestureRecognizer.view as? UITextView)?.selectedRange.length == 0
            }
            return false
        }

        private func link(at point: CGPoint, in v: UITextView) -> URL? {
            let lm = v.layoutManager, tc = v.textContainer
            guard lm.numberOfGlyphs > 0 else { return nil }
            var fraction: CGFloat = 0
            let glyph = lm.glyphIndex(for: point, in: tc, fractionOfDistanceThroughGlyph: &fraction)
            let rect = lm.boundingRect(forGlyphRange: NSRange(location: glyph, length: 1), in: tc)
            guard rect.insetBy(dx: -2, dy: -2).contains(point) else { return nil }
            let char = lm.characterIndexForGlyph(at: glyph)
            guard char < v.textStorage.length else { return nil }
            return v.textStorage.attribute(.tapLink, at: char, effectiveRange: nil) as? URL
        }
    }
}

/// Passive observer attached to a conversation's UIScrollView: records real user scroll motion, deceleration catches,
/// and swipe travel without delaying or cancelling touches, so file tags, deliverable pills, inline images, and
/// turn-changes buttons only activate on a clean stationary tap.
final class ConversationScrollTapGuard: UIGestureRecognizer, UIGestureRecognizerDelegate {
    private static let maxTapTravel: CGFloat = 10
    private static let motionCooldown: CFTimeInterval = 0.09
    private static let postScrollSuppress: CFTimeInterval = 0.16

    private var offsetObservation: NSKeyValueObservation?
    private var lastUserScrollAt: CFTimeInterval = 0
    private var suppressedUntil: CFTimeInterval = 0
    private var activeTouches = 0
    private weak var trackedTouch: UITouch?
    private var beganDuringScroll = false
    private var panBegan = false
    private var multiTouch = false
    private var startWindowPoint: CGPoint?
    private var startOffset: CGPoint = .zero
    private var maxWindowTravel: CGFloat = 0
    private var maxOffsetDelta: CGFloat = 0

    @discardableResult
    static func attach(to scrollView: UIScrollView) -> ConversationScrollTapGuard {
        if let existing = guardOn(scrollView) {
            existing.observeOffset(of: scrollView)
            return existing
        }
        let g = ConversationScrollTapGuard(target: nil, action: nil)
        scrollView.addGestureRecognizer(g)
        g.observeOffset(of: scrollView)
        return g
    }

    static func guardOn(_ scrollView: UIScrollView?) -> ConversationScrollTapGuard? {
        scrollView?.gestureRecognizers?.lazy.compactMap { $0 as? ConversationScrollTapGuard }.first
    }

    override init(target: Any?, action: Selector?) {
        super.init(target: target, action: action)
        cancelsTouchesInView = false
        delaysTouchesBegan = false
        delaysTouchesEnded = false
        delegate = self
    }

    private func observeOffset(of sv: UIScrollView) {
        guard offsetObservation == nil else { return }
        offsetObservation = sv.observe(\.contentOffset, options: [.old, .new]) { [weak self, weak sv] _, change in
            guard let self, let sv,
                  let old = change.oldValue, let now = change.newValue,
                  abs(now.x - old.x) > 0.1 || abs(now.y - old.y) > 0.1 else { return }
            if sv.isDragging || sv.isDecelerating {
                self.lastUserScrollAt = CACurrentMediaTime()
            }
        }
    }

    func isCatchingMotion(in sv: UIScrollView) -> Bool {
        if sv.isDragging || sv.isDecelerating { return true }
        if activeTouches > 0, beganDuringScroll || panBegan || multiTouch { return true }
        return (CACurrentMediaTime() - lastUserScrollAt) < Self.motionCooldown
    }

    func allowTap() -> Bool {
        let now = CACurrentMediaTime()
        if let sv = view as? UIScrollView, sv.isDragging || sv.isDecelerating {
            return false
        }
        if activeTouches > 0,
           beganDuringScroll || panBegan || multiTouch || maxWindowTravel > Self.maxTapTravel || maxOffsetDelta > 1.5 {
            return false
        }
        if now < suppressedUntil {
            return false
        }
        if (now - lastUserScrollAt) < Self.motionCooldown {
            return false
        }
        return true
    }

    func gestureRecognizer(_ gestureRecognizer: UIGestureRecognizer, shouldReceive touch: UITouch) -> Bool {
        // Called before UIScrollViewPanGestureRecognizer.touchesBegan clears isDecelerating.
        if let sv = view as? UIScrollView, sv.isDragging || sv.isDecelerating {
            lastUserScrollAt = CACurrentMediaTime()
        }
        return true
    }

    func gestureRecognizer(_ gestureRecognizer: UIGestureRecognizer, shouldRecognizeSimultaneouslyWith otherGestureRecognizer: UIGestureRecognizer) -> Bool {
        true
    }

    override func touchesBegan(_ touches: Set<UITouch>, with event: UIEvent) {
        let now = CACurrentMediaTime()
        if let sv = view as? UIScrollView {
            let catching = sv.isDragging || sv.isDecelerating || (now - lastUserScrollAt) < Self.motionCooldown
            if activeTouches == 0 {
                let first = touches.first
                trackedTouch = first
                beganDuringScroll = catching
                panBegan = false
                multiTouch = touches.count > 1
                startWindowPoint = first?.location(in: nil)
                startOffset = sv.contentOffset
                maxWindowTravel = 0
                maxOffsetDelta = 0
                if !catching && !multiTouch {
                    suppressedUntil = 0
                }
            } else {
                multiTouch = true
                if catching { beganDuringScroll = true }
            }
        }
        activeTouches += touches.count
    }

    override func touchesMoved(_ touches: Set<UITouch>, with event: UIEvent) {
        recordTouchProgress(touches)
    }

    override func touchesEnded(_ touches: Set<UITouch>, with event: UIEvent) {
        recordTouchProgress(touches)
        activeTouches = max(0, activeTouches - touches.count)
        if activeTouches == 0 {
            let wasScroll = beganDuringScroll || panBegan || multiTouch || maxWindowTravel > Self.maxTapTravel || maxOffsetDelta > 1.5
            suppressedUntil = wasScroll ? (CACurrentMediaTime() + Self.postScrollSuppress) : 0
            state = .failed
        }
    }

    override func touchesCancelled(_ touches: Set<UITouch>, with event: UIEvent) {
        activeTouches = max(0, activeTouches - touches.count)
        suppressedUntil = CACurrentMediaTime() + Self.postScrollSuppress
        if activeTouches == 0 {
            state = .failed
        }
    }

    override func reset() {
        super.reset()
        activeTouches = 0
        trackedTouch = nil
        beganDuringScroll = false
        panBegan = false
        multiTouch = false
        startWindowPoint = nil
        maxWindowTravel = 0
        maxOffsetDelta = 0
    }

    private func recordTouchProgress(_ touches: Set<UITouch>) {
        if let start = startWindowPoint, let t = trackedTouch, touches.contains(t) {
            let p = t.location(in: nil)
            maxWindowTravel = max(maxWindowTravel, hypot(p.x - start.x, p.y - start.y))
        }
        if let sv = view as? UIScrollView {
            let panState = sv.panGestureRecognizer.state
            if sv.isDragging || sv.isDecelerating || panState == .began || panState == .changed {
                panBegan = true
                lastUserScrollAt = CACurrentMediaTime()
            }
            maxOffsetDelta = max(maxOffsetDelta, hypot(sv.contentOffset.x - startOffset.x, sv.contentOffset.y - startOffset.y))
        }
    }
}

/// Tap recognizer for inline prose links and file tags: tightens window-space movement tolerance to 8pt (versus
/// UIKit's default 45pt) and fails immediately when catching scroll deceleration or shifting any enclosing UIScrollView.
private final class LinkTapGestureRecognizer: UITapGestureRecognizer {
    private static let maxTravel: CGFloat = 8
    private weak var trackedTouch: UITouch?
    private var startWindowPoint: CGPoint?
    private var scrollOffsets: [(scroll: UIScrollView, offset: CGPoint)] = []

    static func ancestorScrollViews(of view: UIView?) -> [UIScrollView] {
        var out: [UIScrollView] = []
        var cur = view?.superview
        while let v = cur {
            if let sv = v as? UIScrollView, !(sv is SelectingTextView) {
                out.append(sv)
            }
            cur = v.superview
        }
        return out
    }

    static func shouldSuppressOnTouchBegan(in view: UIView?) -> Bool {
        for sv in ancestorScrollViews(of: view) {
            if sv.isDragging || sv.isDecelerating { return true }
            if ConversationScrollTapGuard.guardOn(sv)?.isCatchingMotion(in: sv) == true { return true }
        }
        return false
    }

    override func touchesBegan(_ touches: Set<UITouch>, with event: UIEvent) {
        if touches.count > 1 || trackedTouch != nil || Self.shouldSuppressOnTouchBegan(in: view) {
            state = .failed
            return
        }
        let touch = touches.first
        trackedTouch = touch
        startWindowPoint = touch?.location(in: nil)
        scrollOffsets = Self.ancestorScrollViews(of: view).map { ($0, $0.contentOffset) }
        super.touchesBegan(touches, with: event)
    }

    override func touchesMoved(_ touches: Set<UITouch>, with event: UIEvent) {
        if exceededTapBounds(touches) {
            state = .failed
            return
        }
        super.touchesMoved(touches, with: event)
    }

    override func touchesEnded(_ touches: Set<UITouch>, with event: UIEvent) {
        if exceededTapBounds(touches) {
            state = .failed
            return
        }
        super.touchesEnded(touches, with: event)
    }

    override func reset() {
        super.reset()
        trackedTouch = nil
        startWindowPoint = nil
        scrollOffsets.removeAll(keepingCapacity: true)
    }

    private func exceededTapBounds(_ touches: Set<UITouch>) -> Bool {
        if let start = startWindowPoint, let t = trackedTouch, touches.contains(t) {
            let now = t.location(in: nil)
            if hypot(now.x - start.x, now.y - start.y) > Self.maxTravel {
                return true
            }
        }
        for entry in scrollOffsets {
            let sv = entry.scroll
            if sv.isDragging || sv.isDecelerating { return true }
            let cur = sv.contentOffset
            if hypot(cur.x - entry.offset.x, cur.y - entry.offset.y) > 1.5 {
                return true
            }
        }
        return false
    }
}

/// Pure-Swift layout state owned by `SelectingHostView` and referenced optionally by `SelectingTextView`, because
/// `UITextView(usingTextLayoutManager: false)` dispatches through Objective-C `+textViewUsingTextLayoutManager:` and
/// skips Swift stored-property initializers on `UITextView` subclasses.
final class ProseTextState {
    var isProseRun = false
    var isApplying = false
    var hasApplied = false
    var leaves: [SelectableLeaf] = []
    var rawFrames: [Int: CGRect] = [:]
    var appliedFrames: [Int: CGRect] = [:]
    var lastAppliedSize: CGSize = .zero
}

private final class ClampedSelectionRect: UITextSelectionRect {
    private let _rect: CGRect
    private let _writingDirection: NSWritingDirection
    private let _containsStart: Bool
    private let _containsEnd: Bool
    private let _isVertical: Bool

    init(
        rect: CGRect,
        writingDirection: NSWritingDirection,
        containsStart: Bool,
        containsEnd: Bool,
        isVertical: Bool
    ) {
        _rect = rect
        _writingDirection = writingDirection
        _containsStart = containsStart
        _containsEnd = containsEnd
        _isVertical = isVertical
    }

    convenience init(rect: CGRect, base: UITextSelectionRect) {
        self.init(
            rect: rect,
            writingDirection: base.writingDirection,
            containsStart: base.containsStart,
            containsEnd: base.containsEnd,
            isVertical: base.isVertical
        )
    }

    override var rect: CGRect { _rect }
    override var writingDirection: NSWritingDirection { _writingDirection }
    override var containsStart: Bool { _containsStart }
    override var containsEnd: Bool { _containsEnd }
    override var isVertical: Bool { _isVertical }
}

/// Plain host view so `accessibilityElementsHidden = true` hides the contained UITextView itself from VoiceOver and
/// XCUITest hit-testing while nothing is selected, leaving the underlying SwiftUI Text and Link elements unoccluded.
final class SelectingHostView: UIView {
    let textView: SelectingTextView
    private let proseState = ProseTextState()
    private weak var layoutBox: ProseLayoutBox?
    private var frameSyncScheduled = false

    override init(frame: CGRect) {
        // TextKit 1, whose lines leave the font's leading out, as SwiftUI's Text does: the words lie where they lay.
        let v = SelectingTextView(usingTextLayoutManager: false)
        v.prose = proseState
        v.layoutManager.usesFontLeading = false
        v.isEditable = false
        v.isSelectable = true
        v.isScrollEnabled = false
        v.showsVerticalScrollIndicator = false
        v.showsHorizontalScrollIndicator = false
        v.accessibilityElementsHidden = true
        v.backgroundColor = .clear
        v.textContainerInset = .zero
        v.textContainer.lineFragmentPadding = 0
        v.textContainer.widthTracksTextView = false
        v.textContainer.heightTracksTextView = false
        v.dataDetectorTypes = []
        v.linkTextAttributes = [.foregroundColor: UIColor.clear]
        v.textDragInteraction?.isEnabled = false
        textView = v
        super.init(frame: frame)
        backgroundColor = .clear
        accessibilityElementsHidden = true
        addSubview(v)
    }

    @available(*, unavailable)
    required init?(coder: NSCoder) { fatalError() }

    func bind(layoutBox: ProseLayoutBox?, isProseRun: Bool) {
        proseState.isProseRun = isProseRun
        if self.layoutBox !== layoutBox {
            self.layoutBox = layoutBox
            layoutBox?.hostView = self
            noteFramesChanged()
        } else {
            layoutBox?.hostView = self
        }
    }

    func noteFramesChanged() {
        guard textView.isFirstResponder || textView.selectedRange.length > 0 else { return }
        scheduleFrameSync()
    }

    func scheduleFrameSync() {
        guard !frameSyncScheduled else { return }
        frameSyncScheduled = true
        DispatchQueue.main.async { [weak self] in
            guard let self else { return }
            self.frameSyncScheduled = false
            self.syncLeafFrames()
        }
    }

    func syncLeafFrames() {
        textView.applyLeafFrames(layoutBox?.frames ?? [:])
    }

    override func hitTest(_ point: CGPoint, with event: UIEvent?) -> UIView? {
        guard self.point(inside: point, with: event) else { return nil }
        syncLeafFrames()
        return super.hitTest(point, with: event)
    }

    override func layoutSubviews() {
        super.layoutSubviews()
        textView.frame = bounds
        if textView.isFirstResponder || textView.selectedRange.length > 0 {
            syncLeafFrames()
        }
    }
}

/// The text view over a run of words: its Copy copies the message's words (no list markers), and resigning clears its selection.
/// Note: every stored property here must have a zero-bit default (`nil` or `false`) because `UITextView(usingTextLayoutManager: false)`
/// allocates via Objective-C `+textViewUsingTextLayoutManager:` without running Swift subclass stored-property initializers.
final class SelectingTextView: UITextView {
    var prose: ProseTextState?
    var words: ((NSRange) -> String)?
    var fullCopy: String?
    var dismissOnCopy = false
    var holdingSelectAll = false

    override var canResignFirstResponder: Bool {
        if holdingSelectAll && window != nil { return false }
        return super.canResignFirstResponder
    }

    override var bounds: CGRect {
        didSet {
            if bounds.width != oldValue.width || bounds.height != oldValue.height {
                syncContainerWidth()
            }
            if bounds.size != oldValue.size,
               (isFirstResponder || selectedRange.length > 0),
               let prose, !prose.isApplying {
                applyLeafFrames(prose.rawFrames)
            }
        }
    }

    override func becomeFirstResponder() -> Bool {
        (superview as? SelectingHostView)?.syncLeafFrames()
        return super.becomeFirstResponder()
    }

    override func layoutSubviews() {
        super.layoutSubviews()
        syncContainerWidth()
    }

    func setDocument(_ document: SelectableDocument, keepSelection: NSRange?) {
        if let prose {
            prose.isApplying = true
            prose.hasApplied = false
            prose.leaves = document.leaves
            prose.appliedFrames = [:]
            prose.lastAppliedSize = .zero
        }
        defer { prose?.isApplying = false }
        attributedText = document.text
        if let keep = keepSelection, keep.length > 0, NSMaxRange(keep) <= textStorage.length {
            selectedRange = keep
        }
    }

    private func syncContainerWidth() {
        guard bounds.width > 0 else { return }
        let w: CGFloat
        if prose?.isProseRun == true, bounds.height >= 32 {
            let scale = window?.screen.scale ?? traitCollection.displayScale
            let pixel = 1 / max(scale, 1)
            // Multi-line prose runs span the full column width: 1 device pixel of slack matches SwiftUI's line-wrap width
            // without letting lines swallow extra trailing characters from the next line.
            w = bounds.width + pixel
        } else {
            // Intrinsic-width bubbles (`plainDocument`) and single-line bubbles shrink-wrap to SwiftUI's widest line.
            w = ceil(bounds.width) + 1
        }
        if abs(textContainer.size.width - w) > 0.01 {
            textContainer.size = CGSize(width: w, height: .greatestFiniteMagnitude)
        }
    }

    func applyLeafFrames(_ frames: [Int: CGRect]) {
        guard let prose else { return }
        prose.rawFrames = frames
        guard !prose.isApplying, textStorage.length > 0, !prose.leaves.isEmpty, bounds.width > 0 else { return }
        prose.isApplying = true
        defer { prose.isApplying = false }

        syncContainerWidth()
        let leaves = prose.leaves
        let canSynthesize = frames.isEmpty && leaves.count <= 2 && bounds.height > 0 && leaves.allSatisfy { !$0.hasMarker }
        guard !frames.isEmpty || canSynthesize else { return }
        if prose.hasApplied,
           frames == prose.appliedFrames,
           abs(prose.lastAppliedSize.width - bounds.width) < 0.1,
           abs(prose.lastAppliedSize.height - bounds.height) < 0.1 {
            return
        }
        prose.hasApplied = true
        prose.appliedFrames = frames
        prose.lastAppliedSize = bounds.size

        // Pass 1: apply horizontal indents (`headIndent`, `firstLineHeadIndent`, `tabStops`) with zero paragraph spacing
        // so we can measure each leaf's exact unspaced vertical span in TextKit 1 (UITextView owns `layoutManager.delegate`
        // itself, so vertical pinning must be expressed directly through `NSParagraphStyle`).
        textStorage.beginEditing()
        for (k, leaf) in leaves.enumerated() {
            guard leaf.paragraphRange.length > 0, NSMaxRange(leaf.paragraphRange) <= textStorage.length else { continue }
            let base = textStorage.attribute(.paragraphStyle, at: leaf.paragraphRange.location, effectiveRange: nil) as? NSParagraphStyle
            let p = (base?.mutableCopy() as? NSMutableParagraphStyle) ?? NSMutableParagraphStyle()
            p.lineBreakStrategy = .standard
            p.lineSpacing = leaf.baseLineSpacing
            if let rect = frames[k] {
                let head = max(0, rect.minX)
                p.headIndent = head
                p.firstLineHeadIndent = leaf.hasMarker ? min(leaf.markerIndent, head) : head
                p.tabStops = leaf.hasMarker ? [NSTextTab(textAlignment: .left, location: head)] : []
                p.defaultTabInterval = head > 0 ? head : 28
                p.paragraphSpacing = 0
                p.paragraphSpacingBefore = 0
            } else if canSynthesize {
                p.headIndent = 0
                p.firstLineHeadIndent = 0
                p.tabStops = []
                p.paragraphSpacing = 0
                p.paragraphSpacingBefore = 0
            } else {
                p.paragraphSpacing = max(0, leaf.fallbackSpacing - leaf.baseLineSpacing)
                p.paragraphSpacingBefore = leaf.fallbackBefore
            }
            textStorage.addAttribute(.paragraphStyle, value: p, range: leaf.paragraphRange)
        }
        textStorage.endEditing()

        let fullRange = NSRange(location: 0, length: textStorage.length)
        layoutManager.invalidateLayout(forCharacterRange: fullRange, actualCharacterRange: nil)
        layoutManager.ensureLayout(for: textContainer)

        // Pass 2: calibrate multi-line `lineSpacing` and inter-block `paragraphSpacing` so every leaf's first line fragment
        // lands on SwiftUI's measured `effective[k].minY` with zero cumulative drift across headings and nested lists.
        var spans = [CGFloat](repeating: 0, count: leaves.count)
        var counts = [Int](repeating: 0, count: leaves.count)
        for (k, leaf) in leaves.enumerated() {
            guard leaf.paragraphRange.length > 0, NSMaxRange(leaf.paragraphRange) <= textStorage.length else { continue }
            let glyphRange = layoutManager.glyphRange(forCharacterRange: leaf.paragraphRange, actualCharacterRange: nil)
            guard glyphRange.length > 0 else { continue }
            var lineCount = 0
            var firstMinY: CGFloat = .greatestFiniteMagnitude
            var lastMaxY: CGFloat = 0
            layoutManager.enumerateLineFragments(forGlyphRange: glyphRange) { lineRect, _, _, _, _ in
                lineCount += 1
                firstMinY = min(firstMinY, lineRect.minY)
                lastMaxY = max(lastMaxY, lineRect.maxY)
            }
            counts[k] = lineCount
            if lineCount > 0, lastMaxY >= firstMinY {
                spans[k] = lastMaxY - firstMinY
            }
        }

        var effective = frames
        if canSynthesize {
            if leaves.count == 1 {
                effective = [0: CGRect(origin: .zero, size: bounds.size)]
            } else if leaves.count == 2 {
                let v0 = leaves[0].hasTrailingNewline ? max(1, spans[0] - leaves[0].baseLineSpacing) : spans[0]
                let v1 = leaves[1].hasTrailingNewline ? max(1, spans[1] - leaves[1].baseLineSpacing) : spans[1]
                let gap = leaves[0].fallbackSpacing + leaves[1].fallbackBefore
                let g0 = max(0, counts[0] - 1)
                let g1 = max(0, counts[1] - 1)
                let totalGaps = g0 + g1
                let diff = bounds.height - (v0 + gap + v1)
                let h0 = totalGaps > 0 ? max(1, v0 + diff * CGFloat(g0) / CGFloat(totalGaps)) : v0
                effective = [
                    0: CGRect(x: 0, y: 0, width: bounds.width, height: h0),
                    1: CGRect(x: 0, y: h0 + gap, width: bounds.width, height: max(1, bounds.height - (h0 + gap))),
                ]
            }
        }

        var cursorY: CGFloat = 0
        var needsSecondLayout = false
        textStorage.beginEditing()
        for (k, leaf) in leaves.enumerated() {
            guard leaf.paragraphRange.length > 0, NSMaxRange(leaf.paragraphRange) <= textStorage.length else { continue }
            let lineCount = counts[k]
            let naturalSpan = spans[k]
            let before: CGFloat = (k == 0) ? max(0, effective[0]?.minY ?? 0) : 0
            cursorY += before

            var chosenLineSpacing = leaf.baseLineSpacing
            if let rect = effective[k], lineCount >= 2 {
                let visualSpan = leaf.hasTrailingNewline ? max(1, naturalSpan - leaf.baseLineSpacing) : naturalSpan
                let diff = rect.height - visualSpan
                if abs(diff) > 0.75 {
                    chosenLineSpacing = max(0, leaf.baseLineSpacing + diff / CGFloat(lineCount - 1))
                }
            } else if lineCount == 1, leaf.hasTrailingNewline, let nextRect = effective[k + 1], cursorY + naturalSpan > nextRect.minY {
                let overshoot = (cursorY + naturalSpan) - nextRect.minY
                chosenLineSpacing = max(0, leaf.baseLineSpacing - overshoot)
            }

            let linesWithSpacing = leaf.hasTrailingNewline ? lineCount : max(0, lineCount - 1)
            let spanAfterLineSpacing = naturalSpan + CGFloat(linesWithSpacing) * (chosenLineSpacing - leaf.baseLineSpacing)
            let unspacedEnd = cursorY + spanAfterLineSpacing

            let chosenParagraphSpacing: CGFloat
            if let nextRect = effective[k + 1] {
                chosenParagraphSpacing = max(0, nextRect.minY - unspacedEnd)
            } else if k == leaves.count - 1 {
                chosenParagraphSpacing = 0
            } else {
                chosenParagraphSpacing = max(0, leaf.fallbackSpacing - chosenLineSpacing)
            }

            if before > 0.05 || abs(chosenLineSpacing - leaf.baseLineSpacing) > 0.05 || chosenParagraphSpacing > 0.05 {
                let base = textStorage.attribute(.paragraphStyle, at: leaf.paragraphRange.location, effectiveRange: nil) as? NSParagraphStyle
                let p = (base?.mutableCopy() as? NSMutableParagraphStyle) ?? NSMutableParagraphStyle()
                p.lineSpacing = chosenLineSpacing
                p.paragraphSpacing = chosenParagraphSpacing
                p.paragraphSpacingBefore = before
                textStorage.addAttribute(.paragraphStyle, value: p, range: leaf.paragraphRange)
                needsSecondLayout = true
            }
            cursorY = unspacedEnd + chosenParagraphSpacing
        }
        textStorage.endEditing()

        if needsSecondLayout {
            layoutManager.invalidateLayout(forCharacterRange: fullRange, actualCharacterRange: nil)
            layoutManager.ensureLayout(for: textContainer)
        }
        if selectedRange.length > 0 {
            inputDelegate?.selectionWillChange(self)
            inputDelegate?.selectionDidChange(self)
        }
    }

    private func headIndent(atCharIndex idx: Int) -> CGFloat {
        guard textStorage.length > 0 else { return 0 }
        let clamped = min(max(0, idx), textStorage.length - 1)
        return (textStorage.attribute(.paragraphStyle, at: clamped, effectiveRange: nil) as? NSParagraphStyle)?.headIndent ?? 0
    }

    override func caretRect(for position: UITextPosition) -> CGRect {
        var r = super.caretRect(for: position)
        guard textStorage.length > 0 else { return r }
        let off = offset(from: beginningOfDocument, to: position)
        let idx = off < textStorage.length ? off : off - 1
        let head = headIndent(atCharIndex: idx)
        if head > 0, r.origin.x < head {
            r.origin.x = head
        }
        return r
    }

    override func selectionRects(for range: UITextRange) -> [UITextSelectionRect] {
        let raw = super.selectionRects(for: range)
        guard textStorage.length > 0, layoutManager.numberOfGlyphs > 0 else { return raw }
        let len = textStorage.length
        let startOff = min(max(0, offset(from: beginningOfDocument, to: range.start)), len)
        let endOff = min(max(startOff, offset(from: beginningOfDocument, to: range.end)), len)
        let selGlyphRange = layoutManager.glyphRange(
            forCharacterRange: NSRange(location: startOff, length: endOff - startOff),
            actualCharacterRange: nil
        )
        var out: [UITextSelectionRect] = []
        out.reserveCapacity(raw.count + 4)

        for item in raw {
            let r = item.rect
            // Zero-width start/end handle sentinel rects.
            if r.width <= 0 || r.height <= 0 {
                let head: CGFloat
                if item.containsStart {
                    head = headIndent(atCharIndex: startOff)
                } else if item.containsEnd {
                    head = headIndent(atCharIndex: max(0, endOff - 1))
                } else {
                    head = 0
                }
                if head > 0, r.minX < head {
                    let clamped = CGRect(x: head, y: r.minY, width: max(0, r.maxX - head), height: r.height)
                    out.append(ClampedSelectionRect(rect: clamped, base: item))
                } else {
                    out.append(item)
                }
                continue
            }

            // Highlight rects: TextKit 1 coalesces consecutive full-width lines into a single tall CGRect, which can
            // span blocks with different `headIndent`s (e.g. a heading at x=0 followed by list items at x=24..48).
            // Split any coalesced rect along its overlapping line fragments whenever an indented line is present.
            var lines: [(rect: CGRect, head: CGFloat)] = []
            if selGlyphRange.length > 0 {
                layoutManager.enumerateLineFragments(forGlyphRange: selGlyphRange) { lineRect, _, _, glyphRange, _ in
                    let overlap = min(lineRect.maxY, r.maxY) - max(lineRect.minY, r.minY)
                    guard overlap > 1.0 else { return }
                    let charIdx = self.layoutManager.characterIndexForGlyph(at: glyphRange.location)
                    lines.append((lineRect, self.headIndent(atCharIndex: charIdx)))
                }
            }

            if lines.isEmpty {
                var fraction: CGFloat = 0
                let probeX = max(r.maxX - 1, bounds.width * 0.5, 1)
                let glyph = layoutManager.glyphIndex(for: CGPoint(x: probeX, y: r.midY), in: textContainer, fractionOfDistanceThroughGlyph: &fraction)
                let charIdx = layoutManager.characterIndexForGlyph(at: min(glyph, layoutManager.numberOfGlyphs - 1))
                let head = headIndent(atCharIndex: charIdx)
                if head > 0, r.minX < head {
                    let clamped = CGRect(x: head, y: r.minY, width: max(0, r.maxX - head), height: r.height)
                    out.append(ClampedSelectionRect(rect: clamped, base: item))
                } else {
                    out.append(item)
                }
            } else if !lines.contains(where: { $0.head > r.minX }) {
                out.append(item)
            } else if lines.count == 1 {
                let head = lines[0].head
                let clamped = CGRect(x: max(r.minX, head), y: r.minY, width: max(0, r.maxX - max(r.minX, head)), height: r.height)
                out.append(ClampedSelectionRect(rect: clamped, base: item))
            } else {
                for i in 0 ..< lines.count {
                    let y0 = i == 0 ? r.minY : max(r.minY, lines[i].rect.minY)
                    let y1 = i == lines.count - 1 ? r.maxY : min(r.maxY, lines[i + 1].rect.minY)
                    guard y1 > y0 else { continue }
                    let x0 = max(r.minX, lines[i].head)
                    let slice = CGRect(x: x0, y: y0, width: max(0, r.maxX - x0), height: y1 - y0)
                    out.append(ClampedSelectionRect(
                        rect: slice,
                        writingDirection: item.writingDirection,
                        containsStart: item.containsStart && i == 0,
                        containsEnd: item.containsEnd && i == lines.count - 1,
                        isVertical: item.isVertical
                    ))
                }
            }
        }
        return out
    }

    override func resignFirstResponder() -> Bool {
        if canResignFirstResponder, selectedRange.length > 0 { selectedRange = NSRange(location: 0, length: 0) }
        let done = super.resignFirstResponder()
        if done {
            superview?.accessibilityElementsHidden = true
            accessibilityElementsHidden = true
            isAccessibilityElement = false
            accessibilityIdentifier = nil
            accessibilityValue = nil
        }
        return done
    }

    override func copy(_ sender: Any?) {
        guard let words, selectedRange.length > 0 else { return super.copy(sender) }
        if let fullCopy, isFullWordsRange(selectedRange, in: textStorage) {
            UIPasteboard.general.string = fullCopy
        } else {
            UIPasteboard.general.string = words(selectedRange)
        }
        if dismissOnCopy {
            holdingSelectAll = false
            DispatchQueue.main.async { [weak self] in _ = self?.resignFirstResponder() }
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
    /// Said over a lone quote in place of whose words they are.
    var head: String?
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
        let head: String = if let head { head } else if q.side { String(localized: "From the side chat") } else { switch (whole, q.own, q.partial) {
        case (true, false, _): String(localized: "Replying to \(name)")
        case (true, true, _): String(localized: "Replying to Your Message")
        case (false, false, true): String(localized: "Quoting Part of \(name)’s Message")
        case (false, true, true): String(localized: "Quoting Part of Your Message")
        case (false, false, false): String(localized: "Quoting \(name)’s Message")
        case (false, true, false): String(localized: "Quoting your own message")
        } }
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
    /// Said over a quote in place of whose words they are.
    var head: String?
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
        let who = if let head { head } else if q.side { String(localized: "Side Chat") } else { switch (q.own, q.partial) {
        case (false, true): String(localized: "\(name)’s Words")
        case (true, true): String(localized: "Your Words")
        case (false, false): name
        case (true, false): String(localized: "You")
        } }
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
