import HermeshSessions
import Markdown
import SwiftUI

/// Whether parsed Markdown has at least one text block (`SelectableRun`) for in-place selection.
func markdownHasSelectableWords(_ text: String) -> Bool {
    parsedReply(text, basePath: "").blocks.contains(where: \.isWords)
}

/// An agent's reply as GitHub Markdown (swift-markdown), as the Mac app
/// shows it: raw HTML stays text, images show their alt text, and only http
/// and https links open, so a reply never loads anything. Agents write for
/// chat: a single newline breaks the line, and a bare link stops where
/// Chinese text starts.
struct MarkdownText: View {
    let text: String
    var style: MarkdownStyle = .reply
    var basePath = ""
    /// Its blocks laid out as they scroll into view (a file's page), not all at once (a reply).
    var lazy = false
    /// Its words being selected in, where they are (docs/message-select-reply.md §3): its text drawn by the system's
    /// text view for as long as that lasts, the rest as ever.
    var selecting: MessageSelecting?

    @Environment(\.sessionFiles) private var files
    @Environment(\.filesRun) private var run

    var body: some View {
        let entry = parsedReply(text, basePath: basePath)
        MarkdownBlocks(blocks: entry.blocks, style: style, lazy: lazy, selecting: selecting, wholeMessage: true)
            .environment(\.replyImages, entry.images)
            // In a session's reply, which of the paths it writes are files is asked of its machine once.
            .task(id: files == nil ? "" : "\(run)\u{0}\(basePath)\u{0}\(text)") {
                if let files {
                    files.registerGallery(run: run, gallery: entry.images.gallery)
                    files.want(run: run, paths: entry.filePaths)
                }
            }
    }
}

/// A reply the agent is still writing (docs/reply-streaming.md): its
/// finished blocks as they will stay, each parsed once, then the last one
/// with what is still open closed, or without a table that has no delimiter
/// row yet, so nothing shows as raw Markdown on its way.
struct DraftMarkdownText: View, Equatable {
    let text: String
    var animatedFromBlock: Int = .max

    var body: some View {
        var blocks = splitBlocks(unwrapCarousels(text))
        let last = closingOpenMarks(withoutOpenTable(blocks.removeLast()))
        let settledCount = blocks.count
        return VStack(alignment: .leading, spacing: MarkdownStyle.reply.gap) {
            ForEach(Array(blocks.enumerated()), id: \.offset) { i, b in
                MarkdownBlocks(blocks: parsed(b), style: .reply)
                    .modifier(SilkWipeEffect(active: i >= animatedFromBlock))
            }
            if !last.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
                MarkdownBlocks(blocks: parsed(last), style: .reply, draft: true, wipeTail: settledCount >= animatedFromBlock || animatedFromBlock < .max)
            }
        }
    }
}

private final class StreamingLatestBox {
    var text = ""
}

/// Releases a live reply one visual row at a time with a left-to-right silk wipe mask,
/// and settles to static `MarkdownText` with zero overhead on completed replies.
struct StreamingMarkdownText: View {
    private let text: String
    let streaming: Bool
    /// Its words being selected in (a finished reply only).
    var selecting: MessageSelecting?
    @Environment(\.accessibilityReduceMotion) private var still
    @State private var shownCount: Int = 0
    @State private var animating = false
    @State private var startBlock: Int = .max
    @State private var initialized = false
    @State private var latestBox = StreamingLatestBox()

    init(text: String, streaming: Bool, selecting: MessageSelecting? = nil) {
        self.text = unwrapCarousels(text)
        self.streaming = streaming
        self.selecting = selecting
    }

    var body: some View {
        let _ = { latestBox.text = text }()
        if !streaming && !animating {
            MarkdownText(text: text, selecting: selecting)
                .onChange(of: streaming) { _, now in
                    if now && !still {
                        shownCount = firstRowCount(of: text)
                        startBlock = 0
                        animating = true
                    }
                }
        } else {
            let visible = streaming && !still ? String(text.prefix(min(shownCount, text.count))) : text
            DraftMarkdownText(text: visible, animatedFromBlock: still ? .max : startBlock)
                .equatable()
                .onAppear {
                    guard !initialized else { return }
                    initialized = true
                    if streaming && !still {
                        let first = firstRowCount(of: text)
                        if first > 0 && first < text.count {
                            // Re-entering or switching into an already-streaming multi-row reply:
                            // show all text received so far at once without replaying from row 1,
                            // and wipe only rows appended after this mount.
                            shownCount = text.count
                            startBlock = .max
                            animating = true
                        } else {
                            shownCount = first
                            startBlock = 0
                            animating = true
                        }
                    } else {
                        shownCount = text.count
                    }
                }
                .onChange(of: streaming) { _, now in
                    if !now {
                        shownCount = text.count
                        Task { @MainActor in
                            try? await Task.sleep(for: .milliseconds(720))
                            if !streaming { animating = false }
                        }
                    }
                }
                .task(id: streaming && !still) {
                    guard streaming, !still else { return }
                    while !Task.isCancelled, streaming {
                        let cur = latestBox.text
                        if shownCount >= cur.count {
                            try? await Task.sleep(for: .milliseconds(50))
                            continue
                        }
                        let idx = cur.index(cur.startIndex, offsetBy: min(shownCount, cur.count))
                        let ready = nextStreamRowEnd(cur, from: idx, flushTail: false)
                        let cadenceMs = cur.count - shownCount > 220 ? 55 : 120
                        try? await Task.sleep(for: .milliseconds(ready != nil ? cadenceMs : 160))
                        guard !Task.isCancelled, streaming else { return }
                        let latest = latestBox.text
                        let curIdx = latest.index(latest.startIndex, offsetBy: min(shownCount, latest.count))
                        if let cut = nextStreamRowEnd(latest, from: curIdx, flushTail: ready == nil) {
                            let nextCount = latest.distance(from: latest.startIndex, to: cut)
                            if nextCount > shownCount {
                                if startBlock == .max {
                                    let prior = String(latest.prefix(min(shownCount, latest.count)))
                                    startBlock = max(0, splitBlocks(prior).count - 1)
                                }
                                shownCount = nextCount
                            }
                        }
                    }
                }
        }
    }

    private func firstRowCount(of s: String) -> Int {
        guard let cut = nextStreamRowEnd(s, from: s.startIndex, flushTail: false) else { return 0 }
        return s.distance(from: s.startIndex, to: cut)
    }
}

/// One-shot 300% horizontal alpha mask wipe matching `.md-wipe` on the Mac. A row once wiped keeps its mask, opaque
/// from then on, for as long as the reply streams (finished, the reply is MarkdownText, with none): taking the mask
/// off is another view to SwiftUI, and each row, a table or a code block as much as a line, was made a second time
/// two thirds of a second after the first.
private struct SilkWipeEffect: ViewModifier {
    let active: Bool
    @Environment(\.accessibilityReduceMotion) private var still
    @State private var wiped = false

    func body(content: Content) -> some View {
        if still || !(active || wiped) {
            content
        } else {
            content
                .mask { SilkWipeMask() }
                .onAppear { wiped = true }
        }
    }
}

/// The wipe's mask: a band three times the row's width, opaque over its first third and clear over its last, drawn
/// from the left until its opaque third lies over the row. The render server moves it: animated by SwiftUI, each
/// row let out had the whole page drawn at every frame of the display for its two thirds of a second, which while a
/// reply streams is all the time.
private struct SilkWipeMask: UIViewRepresentable {
    func makeUIView(context: Context) -> Band { Band() }
    func updateUIView(_ view: Band, context: Context) {}

    final class Band: UIView {
        private static let duration: CFTimeInterval = 0.68
        private let band = CAGradientLayer()
        private var began: CFTimeInterval?

        override init(frame: CGRect) {
            super.init(frame: frame)
            isUserInteractionEnabled = false
            band.colors = [1, 1, 0.72, 0.22, 0, 0].map { UIColor.black.withAlphaComponent($0).cgColor }
            band.locations = [0, 0.335, 0.43, 0.56, 0.665, 1]
            band.startPoint = CGPoint(x: 0, y: 0.5)
            band.endPoint = CGPoint(x: 1, y: 0.5)
            band.anchorPoint = CGPoint(x: 0, y: 0.5)
            layer.addSublayer(band)
        }

        required init?(coder: NSCoder) { fatalError() }

        override func didMoveToWindow() {
            super.didMoveToWindow()
            setNeedsLayout()
        }

        override func layoutSubviews() {
            super.layoutSubviews()
            let width = max(1, bounds.width)
            CATransaction.begin()
            CATransaction.setDisableActions(true)
            band.bounds = CGRect(x: 0, y: 0, width: width * 3, height: bounds.height)
            band.position = CGPoint(x: 0, y: bounds.midY)
            CATransaction.commit()
            // Once, from when the row first shows; a row that changes size on its way goes on from where it was.
            guard window != nil, bounds.height > 0 else { return }
            let now = CACurrentMediaTime()
            let start = began ?? now
            began = start
            band.removeAnimation(forKey: "wipe")
            guard now - start < Self.duration else { return }
            let wipe = CABasicAnimation(keyPath: "position.x")
            wipe.fromValue = -2 * width
            wipe.toValue = 0
            wipe.duration = Self.duration
            wipe.timingFunction = CAMediaTimingFunction(controlPoints: 0.24, 0.86, 0.28, 1)
            wipe.beginTime = band.convertTime(start, from: nil)
            band.add(wipe, forKey: "wipe")
        }
    }
}

/// The type a reply is set in: an agent's own (the body), Her's in her
/// bubble, or a message between agents (a size down, as on the Mac).
struct MarkdownStyle {
    var font: Font
    var code: Font
    var table: Font
    var gap: CGFloat
    /// What a fenced block is set on.
    var codeGround = Palette.code
    /// The sizes of `font` and `table`, for math set beside them.
    var size = UIFont.TextStyle.body
    var tableSize = UIFont.TextStyle.subheadline

    static let reply = MarkdownStyle(font: .body, code: .subheadline.monospaced(), table: .subheadline, gap: 12)
    /// In Her's bubble, as on the Mac: blocks closer, and code on the page's own ground so it stands out from the bubble.
    static let bubble = MarkdownStyle(font: .body, code: .subheadline.monospaced(), table: .subheadline, gap: 9, codeGround: Color(.systemBackground))
    static let small = MarkdownStyle(font: .subheadline, code: .footnote.monospaced(), table: .footnote, gap: 9, size: .subheadline, tableSize: .footnote)
}

// MARK: Blocks

enum CalloutKind: String {
    case note, tip, important, warning, caution

    var color: Color {
        switch self {
        case .note, .important: .accentColor
        case .tip: .green
        case .warning: .orange
        case .caution: .red
        }
    }
}

indirect enum MarkdownBlock {
    case paragraph(AttributedString)
    case images(items: [ReplyImageItem], fromLinks: Bool)
    case heading(level: Int, AttributedString)
    case list(ordered: Bool, start: Int, items: [MarkdownItem])
    case code(lang: String, text: String)
    case quote([MarkdownBlock])
    case callout(CalloutKind, [MarkdownBlock])
    case details(open: Bool, summary: AttributedString, [MarkdownBlock])
    /// Its rows as wide as its head, each column set as its delimiter row says.
    case table(head: [AttributedString], rows: [[AttributedString]], align: [Markdown.Table.ColumnAlignment?])
    case rule
    /// Math set apart from the text: its TeX.
    case math(String)
    /// A Mermaid diagram: its source.
    case diagram(String)
    /// The notes its references point to, in their order, after the reply (HermeshSessions' Footnotes.swift).
    case footnotes([[MarkdownBlock]])
}

struct MarkdownItem {
    /// A task list item's box: checked or not; nil for a plain item.
    let checked: Bool?
    let blocks: [MarkdownBlock]
}

private struct ParsedReply {
    let blocks: [MarkdownBlock]
    let images: ReplyImages
    let filePaths: [String]
}

/// Parsed replies, so a row laid out again parses nothing.
@MainActor private var parsedReplies: [String: ParsedReply] = [:]
@MainActor private var parsedRepliesOrder: [String] = []
@MainActor private var longestWordCache: [String: CGFloat] = [:]
@MainActor private var parsedMemoryHookInstalled = false

@MainActor private func parsed(_ text: String, basePath: String = "") -> [MarkdownBlock] {
    parsedReply(text, basePath: basePath).blocks
}

@MainActor private func parsedReply(_ text: String, basePath: String = "") -> ParsedReply {
    if !parsedMemoryHookInstalled {
        parsedMemoryHookInstalled = true
        NotificationCenter.default.addObserver(forName: UIApplication.didReceiveMemoryWarningNotification, object: nil, queue: .main) { _ in
            MainActor.assumeIsolated {
                parsedReplies.removeAll()
                parsedRepliesOrder.removeAll()
                longestWordCache.removeAll()
                fencedAnalysisCache.removeAll()
            }
        }
    }
    let cacheKey = basePath.isEmpty ? text : "\(basePath)\u{0}\(text)"
    if let hit = parsedReplies[cacheKey] { return hit }
    // Footnotes come out of the source before Markdown reads it, which has none of its own, and show after it.
    let notes = liftFootnotes(unwrapCarousels(text))
    var blocks = markdownBlocks(notes.text, basePath: basePath)
    if !notes.notes.isEmpty { blocks.append(.footnotes(notes.notes.map { markdownBlocks($0, basePath: basePath) })) }
    let entry = ParsedReply(blocks: blocks, images: replyImagesOf(blocks), filePaths: fileRefPaths(blocks))
    if parsedRepliesOrder.count >= 1200 {
        let dropCount = 240
        for old in parsedRepliesOrder.prefix(dropCount) { parsedReplies.removeValue(forKey: old) }
        parsedRepliesOrder.removeFirst(dropCount)
    }
    parsedReplies[cacheKey] = entry
    parsedRepliesOrder.append(cacheKey)
    return entry
}

private func markdownBlocks(_ text: String, basePath: String = "") -> [MarkdownBlock] {
    // Math comes out of the source before Markdown reads it, and goes back in after (HermeshSessions' Math.swift).
    let lifted = liftMath(text)
    let doc = Document(parsing: insertCjkFlankMarks(lifted.text))
    let explicit = collectExplicitImages(doc, basePath: basePath)
    var claimed = explicit
    return convertChildren(Array(doc.blockChildren), claimed: &claimed, topLevel: true, basePath: basePath).flatMap { withMath($0, lifted.spans) }
}

private func replyImagesOf(_ blocks: [MarkdownBlock]) -> ReplyImages {
    var explicit: [String] = []
    var gallery: [ReplyImageItem] = []
    func walk(_ b: MarkdownBlock) {
        switch b {
        case .images(let items, let fromLinks):
            for it in items {
                if !fromLinks, !explicit.contains(where: { sameImagePath($0, it.path) }) { explicit.append(it.path) }
                if !gallery.contains(where: { sameImagePath($0.path, it.path) }) { gallery.append(it) }
            }
        case .list(_, _, let items): items.forEach { $0.blocks.forEach(walk) }
        case .quote(let bs), .callout(_, let bs), .details(_, _, let bs): bs.forEach(walk)
        case .footnotes(let notes): notes.forEach { $0.forEach(walk) }
        default: break
        }
    }
    blocks.forEach(walk)
    return ReplyImages(explicit: explicit, gallery: gallery)
}

private func collectExplicitImages(_ root: Markup, basePath: String) -> [String] {
    var out: [String] = []
    func addPath(_ src: String) {
        guard let raw = sessionImageRef(src) else { return }
        let p = resolveDocPath(basePath, raw)
        if !out.contains(where: { sameImagePath($0, p) }) { out.append(p) }
    }
    func walk(_ m: Markup) {
        if let img = m as? Markdown.Image {
            addPath(img.source ?? "")
            return
        }
        if let h = m as? InlineHTML, case .image(let src, _) = parseInlineHTML(h.rawHTML) {
            addPath(src)
            return
        }
        if let hb = m as? HTMLBlock {
            for hit in hb.rawHTML.matches(of: #/<img(\b[^<>]*)\/?>/#.ignoresCase()) {
                if let src = parseHTMLAttribute(hit.output.1, name: "src") { addPath(src) }
            }
            return
        }
        for c in m.children { walk(c) }
    }
    walk(root)
    return out
}

private func collectLinkedImages(_ root: Markup, claimed: inout [String], basePath: String) -> [ReplyImageItem] {
    var out: [ReplyImageItem] = []
    func walk(_ m: Markup) {
        if m is InlineCode || m is Markdown.CodeBlock { return }
        if let link = m as? Markdown.Link {
            if let raw = sessionImageRef(link.destination ?? "") {
                let p = resolveDocPath(basePath, raw)
                if !claimed.contains(where: { sameImagePath($0, p) }),
                   !out.contains(where: { sameImagePath($0.path, p) }) {
                    claimed.append(p)
                    out.append(ReplyImageItem(path: p, caption: stripCjkFlankMarks(link.plainText).trimmingCharacters(in: .whitespacesAndNewlines)))
                }
            }
            return
        }
        for c in m.children { walk(c) }
    }
    walk(root)
    return out
}

private let calloutHead = #/^\[!(NOTE|TIP|IMPORTANT|WARNING|CAUTION)\](?:[ \t]+|\n|$)/#.ignoresCase()

private func parseCallout(_ blocks: [MarkdownBlock]) -> (CalloutKind, [MarkdownBlock])? {
    guard case .paragraph(let first)? = blocks.first else { return nil }
    let plain = String(first.characters)
    guard let m = plain.firstMatch(of: calloutHead),
          let kind = CalloutKind(rawValue: m.output.1.lowercased()) else { return nil }
    let dropCount = plain.distance(from: plain.startIndex, to: m.range.upperBound)
    let cutIdx = first.characters.index(first.startIndex, offsetBy: dropCount)
    let rest = trimmed(first[cutIdx ..< first.endIndex])
    var tail = Array(blocks.dropFirst())
    if !rest.characters.isEmpty { tail.insert(.paragraph(rest), at: 0) }
    return (kind, tail)
}

private func appendMarkdownBlock(_ b: MarkdownBlock, to out: inout [MarkdownBlock]) {
    if case .images(let nextItems, false) = b,
       case .images(var prevItems, false)? = out.last {
        for it in nextItems where !prevItems.contains(where: { sameImagePath($0.path, it.path) }) {
            prevItems.append(it)
        }
        out[out.count - 1] = .images(items: prevItems, fromLinks: false)
    } else {
        out.append(b)
    }
}

private func pureImageListItems(_ items: [MarkdownItem]) -> [ReplyImageItem]? {
    var out: [ReplyImageItem] = []
    for it in items {
        guard it.checked == nil, it.blocks.count == 1,
              case .images(let sub, false) = it.blocks[0], !sub.isEmpty else { return nil }
        for img in sub where !out.contains(where: { sameImagePath($0.path, img.path) }) {
            out.append(img)
        }
    }
    return out.count >= 2 ? out : nil
}

private func inlineFragment(_ raw: String, basePath: String) -> AttributedString {
    let trimmedRaw = raw.trimmingCharacters(in: .whitespacesAndNewlines)
    guard !trimmedRaw.isEmpty else { return AttributedString() }
    let doc = Document(parsing: trimmedRaw)
    var out = AttributedString()
    for child in doc.blockChildren {
        let piece = inlines(child, basePath: basePath)
        if !piece.characters.isEmpty {
            if !out.characters.isEmpty { out += AttributedString("\n") }
            out += piece
        }
    }
    return out
}

private func htmlFragmentBlocks(_ raw: String, claimed: inout [String], basePath: String) -> [MarkdownBlock] {
    if isIgnorableHTMLBlock(raw) { return [] }
    if isHTMLThematicBreak(raw) { return [.rule] }
    if let table = parseHTMLTableBlock(raw) {
        let cols = table.head.count
        let head = table.head.map { inlineFragment($0, basePath: basePath) }
        let rows: [[AttributedString]] = table.rows.map { r in
            (r.map { inlineFragment($0, basePath: basePath) } + Array(repeating: AttributedString(), count: cols)).prefix(cols).map { $0 }
        }
        return [.table(head: head, rows: rows, align: Array(repeating: nil, count: cols))]
    }
    if let unwrapped = unwrapHTMLProseBlock(raw) {
        if let level = unwrapped.headingLevel {
            let s = inlineFragment(unwrapped.inner, basePath: basePath)
            return s.characters.isEmpty ? [] : [.heading(level: level, s)]
        }
        // Extract standalone local session `<img>` items if present inside `<p>` / `<div>` / `<picture>`.
        var imgs: [ReplyImageItem] = []
        for hit in unwrapped.inner.matches(of: #/<img(\b[^<>]*)\/?>/#.ignoresCase()) {
            let attrs = hit.output.1
            if let src = parseHTMLAttribute(attrs, name: "src"), let rawPath = sessionImageRef(src) {
                let path = resolveDocPath(basePath, rawPath)
                let alt = (parseHTMLAttribute(attrs, name: "alt") ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
                if !imgs.contains(where: { sameImagePath($0.path, path) }) {
                    imgs.append(ReplyImageItem(path: path, caption: alt))
                }
            }
        }
        let doc = Document(parsing: unwrapped.inner)
        var innerBlocks = convertChildren(Array(doc.blockChildren), claimed: &claimed, topLevel: false, basePath: basePath)
        if !imgs.isEmpty && !innerBlocks.contains(where: { if case .images = $0 { true } else { false } }) {
            innerBlocks.insert(.images(items: imgs, fromLinks: false), at: 0)
        }
        return innerBlocks
    }
    if startsWithKnownHTMLBlockTag(raw) {
        return []
    }
    return [.paragraph(AttributedString(raw.trimmingCharacters(in: .newlines)))]
}

private func convertChildren(_ children: [BlockMarkup], claimed: inout [String], topLevel: Bool, basePath: String) -> [MarkdownBlock] {
    var out: [MarkdownBlock] = []
    var idx = 0
    while idx < children.count {
        let m = children[idx]
        idx += 1
        switch m {
        case let h as HTMLBlock:
            if let det = parseDetailsStartBlock(h.rawHTML) {
                let summaryAttr = inlineFragment(det.summary, basePath: basePath)
                var bodyBlocks: [MarkdownBlock] = []
                if !det.body.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
                    let bodyDoc = Document(parsing: det.body)
                    bodyBlocks.append(contentsOf: convertChildren(Array(bodyDoc.blockChildren), claimed: &claimed, topLevel: false, basePath: basePath))
                }
                if !det.closedInSameBlock {
                    var depth = max(1, detailsNetDelta(h.rawHTML))
                    var middle: [BlockMarkup] = []
                    while idx < children.count && depth > 0 {
                        let next = children[idx]
                        idx += 1
                        if let nh = next as? HTMLBlock {
                            let delta = detailsNetDelta(nh.rawHTML)
                            if depth + delta <= 0 {
                                let beforeClose = nh.rawHTML.replacing(#/<\/details>\s*$/#.ignoresCase(), with: "")
                                    .trimmingCharacters(in: .whitespacesAndNewlines)
                                if !beforeClose.isEmpty {
                                    let tailDoc = Document(parsing: beforeClose)
                                    middle.append(contentsOf: tailDoc.blockChildren)
                                }
                                depth = 0
                                break
                            }
                            depth += delta
                        }
                        middle.append(next)
                    }
                    if !middle.isEmpty {
                        bodyBlocks.append(contentsOf: convertChildren(middle, claimed: &claimed, topLevel: false, basePath: basePath))
                    }
                }
                out.append(.details(open: det.isOpen, summary: summaryAttr, bodyBlocks))
                continue
            }
            for hb in htmlFragmentBlocks(stripCjkFlankMarks(h.rawHTML), claimed: &claimed, basePath: basePath) {
                appendMarkdownBlock(hb, to: &out)
            }
        case let p as Paragraph:
            for pb in paragraphBlocks(p, basePath: basePath) {
                appendMarkdownBlock(pb, to: &out)
            }
            if topLevel {
                let linked = collectLinkedImages(p, claimed: &claimed, basePath: basePath)
                if !linked.isEmpty { out.append(.images(items: linked, fromLinks: true)) }
            }
        case let l as OrderedList:
            let mapped: [MarkdownItem] = Array(l.listItems).map { item($0, claimed: &claimed, basePath: basePath) }
            let linked = topLevel ? collectLinkedImages(l, claimed: &claimed, basePath: basePath) : []
            if linked.isEmpty, let pure = pureImageListItems(mapped) {
                appendMarkdownBlock(.images(items: pure, fromLinks: false), to: &out)
            } else {
                out.append(.list(ordered: true, start: Int(l.startIndex), items: mapped))
            }
            if !linked.isEmpty { out.append(.images(items: linked, fromLinks: true)) }
        case let l as UnorderedList:
            let mapped: [MarkdownItem] = Array(l.listItems).map { item($0, claimed: &claimed, basePath: basePath) }
            let linked = topLevel ? collectLinkedImages(l, claimed: &claimed, basePath: basePath) : []
            if linked.isEmpty, let pure = pureImageListItems(mapped) {
                appendMarkdownBlock(.images(items: pure, fromLinks: false), to: &out)
            } else {
                out.append(.list(ordered: false, start: 1, items: mapped))
            }
            if !linked.isEmpty { out.append(.images(items: linked, fromLinks: true)) }
        case let q as BlockQuote:
            let inner = convertChildren(Array(q.blockChildren), claimed: &claimed, topLevel: false, basePath: basePath)
            if let (kind, calloutBlocks) = parseCallout(inner), !calloutBlocks.isEmpty {
                out.append(.callout(kind, calloutBlocks))
            } else {
                out.append(.quote(inner))
            }
            if topLevel {
                let linked = collectLinkedImages(q, claimed: &claimed, basePath: basePath)
                if !linked.isEmpty { out.append(.images(items: linked, fromLinks: true)) }
            }
        default:
            if let b = block(m, basePath: basePath) { out.append(b) }
        }
    }
    return out
}

private func paragraphBlocks(_ p: Paragraph, basePath: String) -> [MarkdownBlock] {
    var out: [MarkdownBlock] = []
    var prose = AttributedString()
    var imgBuf: [ReplyImageItem] = []
    var htmlStack: [(tag: GFMInlineTag, href: String?)] = []
    func flushProse() {
        let part = trimmed(prose[prose.startIndex ..< prose.endIndex])
        prose = AttributedString()
        if !part.characters.isEmpty { out.append(.paragraph(part)) }
    }
    func flushImgs() {
        if !imgBuf.isEmpty {
            out.append(.images(items: imgBuf, fromLinks: false))
            imgBuf.removeAll()
        }
    }
    for c in p.children {
        if let img = c as? Markdown.Image, let raw = sessionImageRef(img.source ?? "") {
            let path = resolveDocPath(basePath, raw)
            flushProse()
            if !imgBuf.contains(where: { sameImagePath($0.path, path) }) {
                imgBuf.append(ReplyImageItem(path: path, caption: stripCjkFlankMarks(img.plainText).trimmingCharacters(in: .whitespacesAndNewlines)))
            }
            continue
        }
        if let h = c as? InlineHTML {
            switch parseInlineHTML(h.rawHTML) {
            case .comment, .ignoredKnownTag:
                continue
            case .lineBreak:
                if !imgBuf.isEmpty { continue }
                prose += AttributedString("\n")
                continue
            case .image(let src, let alt):
                if let raw = sessionImageRef(src) {
                    let path = resolveDocPath(basePath, raw)
                    flushProse()
                    if !imgBuf.contains(where: { sameImagePath($0.path, path) }) {
                        imgBuf.append(ReplyImageItem(path: path, caption: alt.trimmingCharacters(in: .whitespacesAndNewlines)))
                    }
                } else if !alt.isEmpty {
                    flushImgs()
                    prose += applyHTMLStack(AttributedString(alt), stack: htmlStack, basePath: basePath)
                }
                continue
            case .styleOpen(let kind, let href):
                htmlStack.append((kind, href))
                continue
            case .styleClose(let kind):
                if let pos = htmlStack.lastIndex(where: { $0.tag == kind }) { htmlStack.remove(at: pos) }
                continue
            case .literal(let rawText):
                flushImgs()
                prose += applyHTMLStack(AttributedString(rawText), stack: htmlStack, basePath: basePath)
                continue
            }
        }
        if !imgBuf.isEmpty {
            if c is SoftBreak || c is LineBreak { continue }
            if let t = c as? Markdown.Text, stripCjkFlankMarks(t.string).trimmingCharacters(in: .whitespacesAndNewlines).isEmpty { continue }
        }
        flushImgs()
        prose += applyHTMLStack(inline(c, basePath: basePath), stack: htmlStack, basePath: basePath)
    }
    flushImgs()
    flushProse()
    return out
}

private func block(_ m: Markup, basePath: String) -> MarkdownBlock? {
    switch m {
    case let p as Paragraph: return .paragraph(inlines(p, basePath: basePath))
    case let h as Heading: return .heading(level: h.level, inlines(h, basePath: basePath))
    case let c as Markdown.CodeBlock: return .code(lang: c.language ?? "", text: stripCjkFlankMarks(c.code.hasSuffix("\n") ? String(c.code.dropLast()) : c.code))
    case let t as Markdown.Table:
        let head = Array(t.head.cells.map { inlines($0, basePath: basePath) })
        // A row short of cells is filled out; cells past the head's are not shown, as GitHub does.
        let rows: [[AttributedString]] = t.body.rows.map { r in (Array(r.cells.map { inlines($0, basePath: basePath) }) + Array(repeating: AttributedString(), count: head.count)).prefix(head.count).map { $0 } }
        return .table(head: head, rows: rows, align: (0 ..< head.count).map { $0 < t.columnAlignments.count ? t.columnAlignments[$0] : nil })
    case is ThematicBreak: return .rule
    case let h as HTMLBlock: return .paragraph(AttributedString(stripCjkFlankMarks(h.rawHTML.trimmingCharacters(in: .newlines))))
    default: return nil
    }
}

/// A block with its math and diagrams in place: the marks `liftMath` left become runs that carry
/// their TeX, math set apart leaves its paragraph for a block of its own, and a fenced block of
/// math or Mermaid becomes one. Code keeps what was written.
private func withMath(_ block: MarkdownBlock, _ spans: [MathSpan]) -> [MarkdownBlock] {
    switch block {
    case .paragraph(let s):
        let text = withMath(s, spans)
        guard text.runs.contains(where: { $0[MathAttribute.self]?.display == true }) else { return [.paragraph(text)] }
        var out: [MarkdownBlock] = []
        var from = text.startIndex
        func flush(_ to: AttributedString.Index) {
            let part = trimmed(text[from..<to])
            if !part.characters.isEmpty { out.append(.paragraph(part)) }
        }
        for run in text.runs {
            guard let span = run[MathAttribute.self], span.display else { continue }
            flush(run.range.lowerBound)
            out.append(.math(span.tex))
            from = run.range.upperBound
        }
        flush(text.endIndex)
        return out
    case .heading(let level, let s): return [.heading(level: level, withMath(s, spans))]
    case .list(let ordered, let start, let items):
        return [.list(ordered: ordered, start: start, items: items.map { MarkdownItem(checked: $0.checked, blocks: $0.blocks.flatMap { withMath($0, spans) }) })]
    case .code(let lang, let text):
        let source = loweringMath(text, spans)
        switch lang.lowercased() {
        case "mermaid": return [.diagram(source)]
        case "math": return [source.count <= maxMathLength ? .math(source) : .code(lang: "latex", text: source)]
        default: return [.code(lang: lang, text: source)]
        }
    case .quote(let blocks): return [.quote(blocks.flatMap { withMath($0, spans) })]
    case .callout(let kind, let blocks): return [.callout(kind, blocks.flatMap { withMath($0, spans) })]
    case .details(let isOpen, let summary, let blocks): return [.details(open: isOpen, summary: withMath(summary, spans), blocks.flatMap { withMath($0, spans) })]
    case .table(let head, let rows, let align): return [.table(head: head.map { withMath($0, spans) }, rows: rows.map { $0.map { withMath($0, spans) } }, align: align)]
    case .images, .rule, .math, .diagram, .footnotes: return [block]
    }
}

private func withMath(_ text: AttributedString, _ spans: [MathSpan]) -> AttributedString {
    let pieces = mathPieces(String(text.characters))
    guard pieces.contains(where: { if case .math = $0 { true } else { false } }) else { return text }
    var out = AttributedString()
    var at = text.startIndex
    for piece in pieces {
        switch piece {
        case .text(let s):
            let to = text.characters.index(at, offsetBy: s.count)
            out += AttributedString(text[at..<to])
            at = to
        case .math(let n):
            // The mark: its two ends and its number.
            let to = text.characters.index(at, offsetBy: String(n).count + 2)
            if spans.indices.contains(n) {
                var math = AttributedString(spans[n].tex)
                math[MathAttribute.self] = spans[n]
                out += math
            }
            at = to
        }
    }
    return out
}

/// Text without the line ends and spaces around it.
private func trimmed(_ text: AttributedSubstring) -> AttributedString {
    var from = text.startIndex
    var to = text.endIndex
    while from < to, text.characters[from].isWhitespace { from = text.characters.index(after: from) }
    while from < to, text.characters[text.characters.index(before: to)].isWhitespace { to = text.characters.index(before: to) }
    return AttributedString(text[from..<to])
}

private func item(_ i: ListItem, claimed: inout [String], basePath: String) -> MarkdownItem {
    MarkdownItem(checked: i.checkbox.map { $0 == .checked }, blocks: convertChildren(Array(i.blockChildren), claimed: &claimed, topLevel: false, basePath: basePath))
}

private let web = #/^https?:\/\//#.ignoresCase()
/// CJK and Hangul text and punctuation: a bare link ends before them.
private let wide = #/[\x{3000}-\x{30FF}\x{3130}-\x{318F}\x{3400}-\x{9FFF}\x{AC00}-\x{D7AF}\x{FF00}-\x{FFEF}]/#

private func applyHTMLStack(_ input: AttributedString, stack: [(tag: GFMInlineTag, href: String?)], basePath: String) -> AttributedString {
    guard !stack.isEmpty, !input.characters.isEmpty else { return input }
    var s = input
    var extraIntent: InlinePresentationIntent = []
    var isMark = false
    var isUnderline = false
    var scriptOffset: CGFloat?
    var activeHref: String?
    for entry in stack {
        switch entry.tag {
        case .bold: extraIntent.insert(.stronglyEmphasized)
        case .italic: extraIntent.insert(.emphasized)
        case .strikethrough: extraIntent.insert(.strikethrough)
        case .code, .kbd: extraIntent.insert(.code)
        case .mark: isMark = true
        case .underline: isUnderline = true
        case .superscript: scriptOffset = 4
        case .subscriptTag: scriptOffset = -3
        case .link: if let h = entry.href { activeHref = h }
        case .neutral: break
        }
    }
    if !extraIntent.isEmpty {
        for run in s.runs {
            s[run.range].inlinePresentationIntent = (run.inlinePresentationIntent ?? []).union(extraIntent)
        }
    }
    if isMark { s.backgroundColor = Color.orange.opacity(0.22) }
    if isUnderline { s.underlineStyle = .single }
    if let offset = scriptOffset {
        s.baselineOffset = offset
        s.font = .caption2
    }
    if let dest = activeHref, !dest.isEmpty {
        if let r = fileOfLink(dest) {
            let resolved = dest.lowercased().hasPrefix("file:") ? r.path : resolveDocPath(basePath, r.path)
            s[FileRefAttribute.self] = FileRefMark(path: resolved, line: r.line, endLine: r.endLine, code: false)
        } else {
            s = linked(s, dest)
        }
    }
    return s
}

private func inlines(_ m: Markup, basePath: String) -> AttributedString {
    var out = AttributedString()
    var stack: [(tag: GFMInlineTag, href: String?)] = []
    for child in m.children {
        if let h = child as? InlineHTML {
            switch parseInlineHTML(h.rawHTML) {
            case .comment, .ignoredKnownTag:
                continue
            case .lineBreak:
                out += AttributedString("\n")
            case .image(_, let alt):
                if !alt.isEmpty {
                    out += applyHTMLStack(AttributedString(alt), stack: stack, basePath: basePath)
                }
            case .styleOpen(let kind, let href):
                stack.append((kind, href))
            case .styleClose(let kind):
                if let pos = stack.lastIndex(where: { $0.tag == kind }) { stack.remove(at: pos) }
            case .literal(let rawText):
                out += applyHTMLStack(AttributedString(rawText), stack: stack, basePath: basePath)
            }
        } else {
            out += applyHTMLStack(inline(child, basePath: basePath), stack: stack, basePath: basePath)
        }
    }
    return out
}

private func inline(_ m: Markup, basePath: String) -> AttributedString {
    switch m {
    case let t as Markdown.Text: return bareLinks(stripCjkFlankMarks(t.string))
    case is SoftBreak, is LineBreak: return AttributedString("\n")
    case let c as InlineCode:
        let code = stripCjkFlankMarks(c.code)
        var s = AttributedString(code)
        s.inlinePresentationIntent = .code
        // A path the session's machine may say is a file (SessionFiles.swift): a tag once it does.
        if let r = fileOfCode(code) {
            s[FileRefAttribute.self] = FileRefMark(path: resolveDocPath(basePath, r.path), line: r.line, endLine: r.endLine, code: true)
        }
        return s
    case let h as InlineHTML: return AttributedString(stripCjkFlankMarks(h.rawHTML))
    case let i as Markdown.Image: return AttributedString(stripCjkFlankMarks(i.plainText))
    case let l as Markdown.Link:
        let label = stripCjkFlankMarks(l.plainText)
        // A bare link stops where Chinese text starts ("见 https://x.io，然后" links https://x.io).
        if l.childCount == 1, l.child(at: 0) is Markdown.Text, label.firstMatch(of: web) != nil || label.hasPrefix("www."),
           let cut = label.firstMatch(of: wide), cut.range.lowerBound > label.startIndex {
            let shown = String(label[..<cut.range.lowerBound])
            return linked(AttributedString(shown), shown.firstMatch(of: web) != nil ? shown : "http://\(shown)")
                + AttributedString(String(label[cut.range.lowerBound...]))
        }
        // A link to a session's file: a tag in a session's reply (SessionFiles.swift), its words elsewhere.
        if let r = fileOfLink(l.destination ?? "") {
            var s = inlines(l, basePath: basePath)
            let resolved = (l.destination ?? "").lowercased().hasPrefix("file:") ? r.path : resolveDocPath(basePath, r.path)
            s[FileRefAttribute.self] = FileRefMark(path: resolved, line: r.line, endLine: r.endLine, code: false)
            return s
        }
        return linked(inlines(l, basePath: basePath), l.destination ?? "")
    default:
        var s = inlines(m, basePath: basePath)
        let intent: InlinePresentationIntent? = switch m {
        case is Emphasis: .emphasized
        case is Strong: .stronglyEmphasized
        case is Strikethrough: .strikethrough
        default: nil
        }
        if let intent {
            for run in s.runs { s[run.range].inlinePresentationIntent = (run.inlinePresentationIntent ?? []).union(intent) }
        }
        return s
    }
}

/// Bare links in text, as GitHub links them ("https://…", "www.…"): up to a
/// space or Chinese text, without the punctuation that ends a sentence.
private func bareLinks(_ text: String) -> AttributedString {
    var out = AttributedString()
    var rest = text[...]
    while let m = rest.firstMatch(of: #/(?:https?:\/\/|www\.)[^\s<>\x{3000}-\x{30FF}\x{3130}-\x{318F}\x{3400}-\x{9FFF}\x{AC00}-\x{D7AF}\x{FF00}-\x{FFEF}]+/#.ignoresCase()) {
        var url = m.output[...]
        while let last = url.last, ".,:;!?'\")*_~".contains(last) { url = url.dropLast() }
        out += AttributedString(String(rest[..<m.range.lowerBound]))
        out += linked(AttributedString(String(url)), url.firstMatch(of: web) != nil ? String(url) : "http://\(url)")
        rest = rest[url.endIndex...]
    }
    return out + AttributedString(String(rest))
}

/// Text that opens its link in the browser when it is http or https; else plain.
private func linked(_ text: AttributedString, _ destination: String) -> AttributedString {
    guard destination.firstMatch(of: web) != nil, let url = URL(string: destination) else { return text }
    var s = text
    s.link = url
    return s
}

// MARK: Views

private struct MarkdownBlocks: View {
    let blocks: [MarkdownBlock]
    let style: MarkdownStyle
    var lazy = false
    /// Still being written: a diagram waits as its source until it is whole.
    var draft = false
    var wipeTail = false
    var selecting: MessageSelecting?
    var wholeMessage = false

    var body: some View {
        if lazy {
            LazyVStack(alignment: .leading, spacing: style.gap) { rows }
        } else {
            VStack(alignment: .leading, spacing: style.gap) { rows }
        }
    }

    @ViewBuilder private var rows: some View {
        if let selecting, !draft {
            let parts = selectableParts(blocks)
            ForEach(Array(parts.enumerated()), id: \.offset) { _, part in
                switch part.kind {
                case .text(let runBlocks):
                    if runBlocks.contains(where: \.isList) || runBlocks.count >= 3 {
                        SelectableProseView(blocks: runBlocks, style: style, draft: draft,
                                            whole: wholeMessage && parts.count == 1, selecting: selecting)
                            .padding(.top, part.start > 0 && part.startsWithHeading ? 8 : 0)
                    } else {
                        VStack(alignment: .leading, spacing: style.gap) {
                            ForEach(Array(runBlocks.enumerated()), id: \.offset) { j, b in
                                BlockView(block: b, style: style, draft: draft)
                                    .padding(.top, j > 0 && b.isHeading ? 8 : 0)
                            }
                        }
                        .overlay {
                            SelectableProseOverlay(blocks: runBlocks, style: style,
                                                   whole: wholeMessage && parts.count == 1,
                                                   selecting: selecting, layoutBox: nil)
                        }
                        .padding(.top, part.start > 0 && part.startsWithHeading ? 8 : 0)
                    }
                case .block(let b):
                    BlockView(block: b, style: style, draft: draft, selecting: selecting)
                        .padding(.top, part.start > 0 && b.isHeading ? 8 : 0)
                }
            }
        } else {
            ForEach(Array(blocks.enumerated()), id: \.offset) { i, b in
                // A heading after other blocks starts a part: more room above it, as on the Mac.
                BlockView(block: b, style: style, draft: draft)
                    .padding(.top, i > 0 && b.isHeading ? 8 : 0)
                    .modifier(SilkWipeEffect(active: wipeTail && i == blocks.count - 1))
            }
        }
    }
}

private func leafOffsets(of blocks: [MarkdownBlock], from base: Int = 0) -> [Int] {
    var out: [Int] = []
    out.reserveCapacity(blocks.count)
    var cur = base
    for b in blocks {
        out.append(cur)
        cur += b.leafCount
    }
    return out
}

private struct ProseLeafGeometry: ViewModifier {
    let box: ProseLayoutBox?
    let index: Int

    func body(content: Content) -> some View {
        if let box {
            let spaceID = box.spaceID
            let idx = index
            content.onGeometryChange(for: CGRect.self) { $0.frame(in: .named(spaceID)) } action: { box.update(index: idx, rect: $0) }
        } else {
            content
        }
    }
}

private struct SelectableProseView: View {
    let blocks: [MarkdownBlock]
    let style: MarkdownStyle
    let draft: Bool
    let whole: Bool
    let selecting: MessageSelecting
    @State private var layoutBox = ProseLayoutBox()

    var body: some View {
        let starts = leafOffsets(of: blocks)
        VStack(alignment: .leading, spacing: style.gap) {
            ForEach(Array(blocks.enumerated()), id: \.offset) { j, b in
                BlockView(block: b, style: style, draft: draft, proseLayout: layoutBox, leafBase: starts[j])
                    .padding(.top, j > 0 && b.isHeading ? 8 : 0)
            }
        }
        .coordinateSpace(.named(layoutBox.spaceID))
        .overlay {
            SelectableProseOverlay(blocks: blocks, style: style, whole: whole, selecting: selecting, layoutBox: layoutBox)
        }
    }
}

/// Own View body so @Observable reads on SessionFilesModel.known re-build the overlay's links as ResolveFiles answers.
private struct SelectableProseOverlay: View {
    let blocks: [MarkdownBlock]
    let style: MarkdownStyle
    let whole: Bool
    let selecting: MessageSelecting
    let layoutBox: ProseLayoutBox?
    @Environment(\.dynamicTypeSize) private var typeSize
    @Environment(\.sessionFiles) private var files
    @Environment(\.filesRun) private var run

    var body: some View {
        let _ = typeSize
        SelectableRun(document: selectableDocument(blocks, style: style, files: files, fileRun: run),
                      whole: whole,
                      selecting: selecting,
                      layoutBox: layoutBox,
                      isProseRun: true)
    }
}

private extension MarkdownBlock {
    var isHeading: Bool { if case .heading = self { true } else { false } }
    var isList: Bool { if case .list = self { true } else { false } }
}

private struct BlockView: View {
    let block: MarkdownBlock
    let style: MarkdownStyle
    var draft = false
    var selecting: MessageSelecting?
    var proseLayout: ProseLayoutBox?
    var leafBase = 0
    /// Math is drawn at the text's size, so it is drawn again when that changes.
    @Environment(\.dynamicTypeSize) private var typeSize
    /// Words of this message the owner marked, waiting to be sent (docs/message-select-reply.md §4.1).
    @Environment(\.messageMarks) private var marks
    /// A quote's words, brought here from it a moment.
    @Environment(\.messageFlash) private var flash
    @Environment(\.sessionFiles) private var files
    @Environment(\.filesRun) private var run

    var body: some View {
        switch block {
        case .paragraph(let s):
            text(s, style.size).font(style.font).lineSpacing(3).fixedSize(horizontal: false, vertical: true)
                .modifier(ProseLeafGeometry(box: proseLayout, index: leafBase))
        case .images(let items, let fromLinks):
            if files != nil {
                SessionImageStrip(items: items, fromLinks: fromLinks, draft: draft)
            } else if !fromLinks {
                let alt = items.map(\.caption).filter { !$0.isEmpty }.joined(separator: " ")
                if !alt.isEmpty {
                    SwiftUI.Text(verbatim: alt).font(style.font)
                }
            }
        case .heading(let level, let s):
            // A step down each level, as the Mac's 20, 18, 16 and 14 beside its 15: the last three under the text's size.
            let (size, font): (UIFont.TextStyle, Font) = switch level {
            case 1: (.title2, .title2.weight(.semibold))
            case 2: (.title3, .title3.weight(.semibold))
            case 3: (.headline, .headline)
            default: (.subheadline, .subheadline.weight(.semibold))
            }
            text(s, size).font(font).fixedSize(horizontal: false, vertical: true)
                .accessibilityAddTraits(.isHeader)
                .modifier(ProseLeafGeometry(box: proseLayout, index: leafBase))
        case .list(let ordered, let start, let items):
            let itemOffsets: [Int] = {
                var out: [Int] = []
                out.reserveCapacity(items.count)
                var cur = leafBase
                for it in items {
                    out.append(cur)
                    cur += it.blocks.reduce(0) { $0 + $1.leafCount }
                }
                return out
            }()
            VStack(alignment: .leading, spacing: 4) {
                ForEach(Array(items.enumerated()), id: \.offset) { i, it in
                    let innerOffsets = leafOffsets(of: it.blocks, from: itemOffsets[i])
                    HStack(alignment: .firstTextBaseline, spacing: 6) {
                        marker(ordered ? "\(start + i)." : nil, checked: it.checked).frame(minWidth: 14, alignment: .leading)
                        VStack(alignment: .leading, spacing: 6) {
                            ForEach(Array(it.blocks.enumerated()), id: \.offset) { j, b in
                                BlockView(block: b, style: style, draft: draft, proseLayout: proseLayout, leafBase: innerOffsets[j])
                            }
                        }
                    }
                }
            }
            .padding(.leading, 4)
        case .code(let lang, let text):
            FencedCode(text: text, lang: lang, font: style.code, ground: style.codeGround)
        case .quote(let blocks):
            MarkdownBlocks(blocks: blocks, style: style, draft: draft, selecting: selecting)
                .foregroundStyle(.secondary)
                .padding(.leading, 12)
                .overlay(alignment: .leading) { Rectangle().fill(Palette.fill3).frame(width: 2) }
        case .callout(let kind, let blocks):
            MarkdownBlocks(blocks: blocks, style: style, draft: draft, selecting: selecting)
                .padding(.leading, 14).padding(.trailing, 12).padding(.vertical, 10)
                .frame(maxWidth: .infinity, alignment: .leading)
                .background(Palette.fill, in: RoundedRectangle(cornerRadius: 10, style: .continuous))
                .overlay(alignment: .leading) {
                    UnevenRoundedRectangle(topLeadingRadius: 10, bottomLeadingRadius: 10, style: .continuous)
                        .fill(kind.color).frame(width: 3)
                }
                .overlay { RoundedRectangle(cornerRadius: 10, style: .continuous).strokeBorder(Palette.separator, lineWidth: 0.5) }
                .accessibilityElement(children: .contain)
                .accessibilityIdentifier("markdown-callout-\(kind.rawValue)")
        case .details(let isOpen, let summary, let blocks):
            DisclosureBlock(initiallyOpen: isOpen, summary: summary, blocks: blocks, style: style, draft: draft, selecting: selecting)
        case .table(let head, let rows, let align):
            // In a box with its header shaded and its numbers in columns, as on the Mac; as wide as it is, its text
            // wrapping to fit the page, and scrolling sideways once its columns are as narrow as they go.
            let table = TableLayout(columns: head.count, unwrapped: Set(align.indices.filter { align[$0] == .right })) {
                ForEach(Array(head.enumerated()), id: \.offset) { c, s in cell(s, align[c], head: true, last: rows.isEmpty).background(Palette.fill, in: Rectangle()) }
                ForEach(Array(rows.enumerated()), id: \.offset) { i, r in
                    ForEach(Array(r.enumerated()), id: \.offset) { c, s in cell(s, align[c], last: i == rows.count - 1) }
                }
            }
            .font(style.table).monospacedDigit()
            // The box is the page's part the table shows in, as on the Mac: a table scrolled sideways keeps both its edges.
            SidewaysWhenWide { table }
            .clipShape(RoundedRectangle(cornerRadius: 10, style: .continuous))
            .overlay(RoundedRectangle(cornerRadius: 10, style: .continuous).strokeBorder(Palette.separator, lineWidth: 0.5))
        case .rule:
            Rectangle().fill(Palette.separator).frame(height: 0.5)
        case .math(let tex):
            MathBlock(tex: tex, style: style)
        case .diagram(let source):
            if draft {
                FencedCode(text: source, lang: "mermaid", font: style.code, ground: style.codeGround)
            } else {
                DiagramBlock(source: source, style: style)
            }
        case .footnotes(let notes):
            // As on the Mac: a size down and muted, under a hairline, each by its number.
            let small = MarkdownStyle(font: .subheadline, code: .footnote.monospaced(), table: .footnote, gap: 6, codeGround: style.codeGround,
                                      size: .subheadline, tableSize: .footnote)
            VStack(alignment: .leading, spacing: 6) {
                ForEach(Array(notes.enumerated()), id: \.offset) { i, blocks in
                    HStack(alignment: .firstTextBaseline, spacing: 6) {
                        Text(verbatim: "\(i + 1).").font(small.font).foregroundStyle(.tertiary).monospacedDigit().frame(minWidth: 14, alignment: .leading)
                        MarkdownBlocks(blocks: blocks, style: small, draft: draft, selecting: selecting)
                    }
                }
            }
            .foregroundStyle(.secondary)
            .padding(.top, 10)
            .frame(maxWidth: .infinity, alignment: .leading)
            .overlay(alignment: .top) { Rectangle().fill(Palette.separator).frame(height: 0.5) }
            .accessibilityElement(children: .contain)
            .accessibilityIdentifier("footnotes")
        }
    }

    /// A line of text: inline code in its face, math drawn at the size of the text beside it.
    /// A picture in a line has no words of its own, so a line with math reads out with its TeX.
    @ViewBuilder private func text(_ s: AttributedString, _ size: UIFont.TextStyle) -> some View {
        let line = if let files, !draft, s.runs.contains(where: { $0[FileRefAttribute.self] != nil }) {
            fileText(styled(s), files: files, run: run, size: MathSetter.size(size), code: style.code)
        } else {
            mathText(styled(s), size: MathSetter.size(size), code: style.code)
        }
        if s.runs.contains(where: { $0[MathAttribute.self] != nil }) {
            line.accessibilityLabel(SwiftUI.Text(verbatim: String(s.characters)))
        } else {
            line
        }
    }

    @ViewBuilder private func marker(_ number: String?, checked: Bool?) -> some View {
        if let checked {
            Image(systemName: checked ? "checkmark.square" : "square").foregroundStyle(.secondary).font(style.font)
        } else {
            Text(number ?? "•").font(style.font).foregroundStyle(.tertiary).monospacedDigit()
        }
    }

    /// A cell of a table, filling its place in the row, a hairline under it but in the last row.
    private func cell(_ s: AttributedString, _ align: Markdown.Table.ColumnAlignment?, head: Bool = false, last: Bool) -> some View {
        text(s, style.tableSize).fontWeight(head ? .semibold : nil).lineSpacing(2).fixedSize(horizontal: false, vertical: true)
            .multilineTextAlignment(align == .right ? .trailing : align == .center ? .center : .leading)
            .padding(.horizontal, 12).padding(.vertical, 7)
            .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: align == .right ? .topTrailing : align == .center ? .top : .topLeading)
            .overlay(alignment: .bottom) { if !last { Rectangle().fill(Palette.separator).frame(height: 0.5) } }
            .layoutValue(key: LongestWord.self, value: longestWord(s, head: head) + 24)
    }

    /// How wide the cell's longest word is in the table's type: a run of letters between spaces, or a single Chinese
    /// character (a line may break after any).
    private func longestWord(_ s: AttributedString, head: Bool) -> CGFloat {
        let plain = String(s.characters)
        let key = "\(style.tableSize.rawValue)\u{0}\(head)\u{0}\(plain)"
        if let hit = longestWordCache[key] { return hit }
        var font = UIFont.preferredFont(forTextStyle: style.tableSize)
        if head, let bold = font.fontDescriptor.withSymbolicTraits(.traitBold) { font = UIFont(descriptor: bold, size: 0) }
        let words = plain.split { c in c.isWhitespace || c.unicodeScalars.contains { (0x3000 ... 0x9FFF).contains($0.value) || (0xAC00 ... 0xD7AF).contains($0.value) || (0xFF00 ... 0xFFEF).contains($0.value) } }
        let width = words.map { ceil(String($0).size(withAttributes: [.font: font]).width) }.max() ?? 0
        if longestWordCache.count > 4000 { longestWordCache.removeAll(keepingCapacity: true) }
        longestWordCache[key] = width
        return width
    }

    /// Inline code in the code face, on a grey ground; words the owner marked, or a quote's words brought here, marked.
    private func styled(_ s: AttributedString) -> AttributedString {
        var out = s
        for run in s.runs where run.inlinePresentationIntent?.contains(.code) == true {
            out[run.range].font = style.code
            out[run.range].backgroundColor = Palette.fill2
        }
        guard !marks.isEmpty || flash != nil else { return out }
        let plain = String(s.characters)
        for (words, flashing) in marks.map({ ($0, false) }) + (flash.map { [($0, true)] } ?? []) {
            for line in words.split(separator: "\n") {
                let line = line.trimmingCharacters(in: .whitespaces)
                guard !line.isEmpty, let found = plain.range(of: line) else { continue }
                let from = plain.distance(from: plain.startIndex, to: found.lowerBound), count = line.count
                let lo = out.characters.index(out.startIndex, offsetBy: from), hi = out.characters.index(lo, offsetBy: count)
                if flashing {
                    out[lo ..< hi].backgroundColor = Color.yellow.opacity(0.35)
                } else {
                    out[lo ..< hi].backgroundColor = Palette.mark
                    out[lo ..< hi].underlineStyle = Text.LineStyle(pattern: .solid, color: Palette.markLine)
                }
            }
        }
        return out
    }
}

private struct DisclosureBlock: View {
    let initiallyOpen: Bool
    let summary: AttributedString
    let blocks: [MarkdownBlock]
    let style: MarkdownStyle
    let draft: Bool
    var selecting: MessageSelecting?
    @State private var expanded: Bool

    init(initiallyOpen: Bool, summary: AttributedString, blocks: [MarkdownBlock], style: MarkdownStyle, draft: Bool, selecting: MessageSelecting? = nil) {
        self.initiallyOpen = initiallyOpen
        self.summary = summary
        self.blocks = blocks
        self.style = style
        self.draft = draft
        self.selecting = selecting
        _expanded = State(initialValue: initiallyOpen)
    }

    var body: some View {
        VStack(alignment: .leading, spacing: expanded && !blocks.isEmpty ? 8 : 0) {
            Button {
                withAnimation(.snappy(duration: 0.18)) { expanded.toggle() }
            } label: {
                HStack(alignment: .firstTextBaseline, spacing: 6) {
                    Image(systemName: expanded ? "chevron.down" : "chevron.right")
                        .font(.caption.weight(.semibold))
                        .foregroundStyle(.secondary)
                        .frame(width: 12)
                    Group {
                        if summary.characters.isEmpty {
                            SwiftUI.Text("Details")
                        } else {
                            SwiftUI.Text(summary)
                        }
                    }
                    .font(style.font.weight(.semibold))
                    .foregroundStyle(Color.accentColor)
                    .multilineTextAlignment(.leading)
                    Spacer(minLength: 0)
                }
                .contentShape(.rect)
            }
            .buttonStyle(.plain)

            if expanded && !blocks.isEmpty {
                MarkdownBlocks(blocks: blocks, style: style, draft: draft, selecting: selecting)
            }
        }
        .padding(.horizontal, 12)
        .padding(.vertical, 10)
        .frame(maxWidth: .infinity, alignment: .leading)
        .overlay(RoundedRectangle(cornerRadius: 10, style: .continuous).strokeBorder(Palette.separator, lineWidth: 0.5))
        .accessibilityElement(children: .contain)
        .accessibilityIdentifier("markdown-details")
    }
}

/// What is as wide as it is while that fits the page, and scrolls sideways once it does not. Not ViewThatFits between
/// the two: that chooses again each time it is measured, and a parent that asks how wide it would like to be (Her's
/// bubble does, to know whether her words fit on a line) had it make one and then the other at every layout, each
/// asking for the next: a wide table in Her's conversation kept a third of a core busy with nothing moving. Here the
/// choice follows the widths it was laid out with, and a measurement changes nothing.
struct SidewaysWhenWide<Content: View>: View {
    @ViewBuilder let content: Content
    /// How wide it came out, and how wide the part of the page it shows in.
    @State private var own: CGFloat = 0
    @State private var page: CGFloat = 0

    var body: some View {
        let measured = content.onGeometryChange(for: CGFloat.self) { $0.size.width } action: { own = $0 }
        Group {
            if own > page + 0.5 {
                ScrollView(.horizontal, showsIndicators: false) { measured }
            } else {
                // No wider than the page has for it: cut there for the moment before it scrolls.
                measured.frame(minWidth: 0, alignment: .leading).clipped()
            }
        }
        .onGeometryChange(for: CGFloat.self) { $0.size.width } action: { page = $0 }
    }
}

/// A table's cells, a row at a time, laid out as a browser lays out the Mac's: each column as wide as its widest
/// cell when the table fits the page; else each narrowed, the most where there is most to wrap, but none under its
/// floor; and with no width to fit (scrolling sideways), every column at its floor. A row is as tall as its tallest
/// cell, so no cell's lines run into the next row.
private struct TableLayout: Layout {
    let columns: Int
    /// The columns that never wrap (numbers, set to the right): their floor is their whole width.
    let unwrapped: Set<Int>
    /// How narrow a column that wraps may get (the Mac's 104px), unless a word in it is wider, up to `widestWord`.
    static let narrowest: CGFloat = 104
    /// A word wider than this (a hash, a long link) breaks rather than widen its column.
    static let widestWord: CGFloat = 180

    struct Cache {
        var subviewCount = 0
        var most: [CGFloat] = []
        var word: [CGFloat] = []
        var lastWidth: CGFloat? = .nan
        var widths: [CGFloat] = []
        var heights: [CGFloat] = []
    }

    func makeCache(subviews: Subviews) -> Cache { Cache() }

    func sizeThatFits(proposal: ProposedViewSize, subviews: Subviews, cache: inout Cache) -> CGSize {
        let (widths, heights) = measure(proposal.width, subviews, cache: &cache)
        return CGSize(width: widths.reduce(0, +), height: heights.reduce(0, +))
    }

    func placeSubviews(in bounds: CGRect, proposal: ProposedViewSize, subviews: Subviews, cache: inout Cache) {
        let (widths, heights) = measure(bounds.width, subviews, cache: &cache)
        var y = bounds.minY
        for (r, height) in heights.enumerated() {
            var x = bounds.minX
            for (c, width) in widths.enumerated() {
                subviews[r * columns + c].place(at: CGPoint(x: x, y: y), proposal: ProposedViewSize(width: width, height: height))
                x += width
            }
            y += height
        }
    }

    private func measure(_ width: CGFloat?, _ subviews: Subviews, cache: inout Cache) -> (widths: [CGFloat], heights: [CGFloat]) {
        let rows = subviews.count / max(columns, 1)
        if cache.subviewCount != subviews.count || cache.most.count != columns {
            var most = [CGFloat](repeating: 0, count: columns)
            var word = [CGFloat](repeating: 0, count: columns)
            for (i, cell) in subviews.enumerated() {
                most[i % columns] = max(most[i % columns], ceil(cell.sizeThatFits(.unspecified).width))
                word[i % columns] = max(word[i % columns], cell[LongestWord.self])
            }
            cache.subviewCount = subviews.count
            cache.most = most
            cache.word = word
            cache.lastWidth = .nan
        }
        if !cache.widths.isEmpty, cache.lastWidth == width {
            return (cache.widths, cache.heights)
        }
        let most = cache.most
        let word = cache.word
        let least = most.indices.map { unwrapped.contains($0) ? most[$0] : min(most[$0], max(Self.narrowest, min(word[$0], Self.widestWord))) }
        var widths = least
        let room = (width ?? 0) - least.reduce(0, +)
        let give = zip(most, least).map { $0 - $1 }
        let wanted = give.reduce(0, +)
        if room > 0, wanted > 0 {
            // Not rounded: laid out at the width this gives, the table gets these same widths again.
            widths = widths.indices.map { least[$0] + give[$0] * min(1, room / wanted) }
        }
        let heights = (0 ..< rows).map { r in
            (0 ..< columns).map { c in ceil(subviews[r * columns + c].sizeThatFits(ProposedViewSize(width: widths[c], height: nil)).height) }.max() ?? 0
        }
        cache.lastWidth = width
        cache.widths = widths
        cache.heights = heights
        return (widths, heights)
    }
}

/// A table cell's longest word, with the cell's padding.
nonisolated private struct LongestWord: LayoutValueKey {
    static let defaultValue: CGFloat = 0
}

private struct FencedAnalysis {
    let eff: EffectiveCodeLang
    let secret: Bool
    let masked: String
    let copyTarget: String
    let runnablePlan: RunnableShellPlan?
    let hasHidden: Bool
}

@MainActor private var fencedAnalysisCache: [String: FencedAnalysis] = [:]

@MainActor private func analyzeFenced(lang: String, text: String) -> FencedAnalysis {
    let key = "\(lang)\u{0}\(text)"
    if let hit = fencedAnalysisCache[key] { return hit }
    let eff = effectiveCodeLang(lang: lang, text: text)
    let secret = hasSecrets(text)
    let masked = secret ? maskSecrets(text) : text
    let copyTarget = eff.shell ? cleanShellCommand(text) : text
    let runnablePlan = inspectRunnableShell(lang: lang, text: text)
    let hasHidden = hiddenChars(text)
    let result = FencedAnalysis(eff: eff, secret: secret, masked: masked, copyTarget: copyTarget, runnablePlan: runnablePlan, hasHidden: hasHidden)
    if fencedAnalysisCache.count > 160 { fencedAnalysisCache.removeAll(keepingCapacity: true) }
    fencedAnalysisCache[key] = result
    return result
}

/// A fenced block, as on the Mac: keeps the original script or code intact on top,
/// offers prompt-stripped Copy, secret masking, and 1-click workspace execution with
/// a destructive-command confirmation bar and an attached bottom terminal output drawer.
struct FencedCode: View {
    @Environment(\.sessionCodeActions) private var actions
    let text: String
    let lang: String
    let font: Font
    var ground = Palette.code
    /// Just copied: the button shows a check a moment.
    @State private var copied = false
    @State private var revealed = false
    @State private var confirming = false

    var body: some View {
        let info = analyzeFenced(lang: lang, text: text)
        let eff = info.eff
        let secret = info.secret
        let shownText = (secret && !revealed) ? info.masked : text
        let copyTarget = info.copyTarget
        let plan = (!secret || revealed) ? info.runnablePlan : nil
        let runState = CodeBlockRunStore.shared.state(sessionID: actions?.sessionID ?? "", blockText: text)
        let isRunning = runState?.status == .running

        VStack(alignment: .leading, spacing: 0) {
            HStack(spacing: 5) {
                if !eff.lang.isEmpty {
                    if eff.shell { Image(systemName: "terminal") }
                    Text(verbatim: eff.lang).font(.caption.monospaced()).lineLimit(1)
                }
                if info.hasHidden {
                    Label("Hidden characters", systemImage: "exclamationmark.triangle.fill")
                        .font(.caption2.weight(.medium))
                        .foregroundStyle(.orange)
                        .lineLimit(1)
                }
                Spacer(minLength: 6)
                if secret {
                    Button {
                        revealed.toggle()
                    } label: {
                        Image(systemName: revealed ? "eye.slash" : "eye")
                            .padding(.horizontal, 8).frame(maxHeight: .infinity).contentShape(.rect)
                    }
                    .buttonStyle(.plain)
                    .accessibilityLabel(Text(revealed ? "Hide Secrets" : "Reveal Masked Secrets"))
                    .accessibilityIdentifier("code-secret-toggle")
                }
                if let actions, isRunning {
                    Button {
                        CodeBlockRunStore.shared.stop(sessionID: actions.sessionID, blockText: text)
                    } label: {
                        Label("Stop", systemImage: "stop.fill")
                            .foregroundStyle(.red)
                            .padding(.horizontal, 8).frame(maxHeight: .infinity).contentShape(.rect)
                    }
                    .buttonStyle(.plain)
                    .accessibilityIdentifier("code-stop")
                } else if let actions, let plan {
                    Button {
                        triggerRun(actions: actions, plan: plan)
                    } label: {
                        if runState != nil {
                            Label("Rerun", systemImage: "arrow.clockwise")
                                .padding(.horizontal, 8).frame(maxHeight: .infinity).contentShape(.rect)
                        } else if plan.destructive {
                            Label("Run…", systemImage: "play.fill")
                                .foregroundStyle(.orange)
                                .padding(.horizontal, 8).frame(maxHeight: .infinity).contentShape(.rect)
                        } else {
                            Label("Run", systemImage: "play.fill")
                                .foregroundStyle(.green)
                                .padding(.horizontal, 8).frame(maxHeight: .infinity).contentShape(.rect)
                        }
                    }
                    .buttonStyle(.plain)
                    .accessibilityLabel(Text(runState != nil ? "Rerun" : "Run"))
                    .accessibilityIdentifier("code-run")
                }
                Button {
                    UIPasteboard.general.string = copyTarget
                    copied = true
                } label: {
                    Label("Copy", systemImage: copied ? "checkmark" : "doc.on.doc")
                        .padding(.horizontal, 10).frame(maxHeight: .infinity).contentShape(.rect)
                }
                .buttonStyle(.plain)
                .accessibilityLabel(copied ? Text("Copied") : Text(eff.shell ? "Copy Command" : "Copy Code"))
                .accessibilityIdentifier("code-copy")
            }
            .font(.caption).foregroundStyle(.secondary)
            .padding(.leading, 12)
            .frame(height: 30)
            .overlay(alignment: .bottom) { Rectangle().fill(Palette.separator).frame(height: 0.5) }

            ScrollView(.horizontal, showsIndicators: false) {
                Group {
                    if eff.lang.isEmpty { SwiftUI.Text(shownText) } else { CodeText(text: shownText, lang: eff.lang) }
                }
                .font(font).lineSpacing(4)
                .fixedSize()
                .padding(.horizontal, 12).padding(.vertical, 10)
            }
            .textSelection(.enabled)

            if confirming, let actions, let plan {
                Rectangle().fill(Palette.separator).frame(height: 0.5)
                VStack(alignment: .leading, spacing: 8) {
                    HStack(alignment: .firstTextBaseline, spacing: 6) {
                        Image(systemName: "exclamationmark.triangle.fill").foregroundStyle(.orange)
                        Text("This script contains destructive operations. Run it in the current workspace?")
                            .foregroundStyle(.primary)
                            .fixedSize(horizontal: false, vertical: true)
                    }
                    HStack(spacing: 12) {
                        Spacer(minLength: 0)
                        Button("Cancel") {
                            confirming = false
                        }
                        .foregroundStyle(.secondary)
                        .accessibilityIdentifier("code-confirm-cancel")
                        Button("Run Anyway") {
                            confirming = false
                            CodeBlockRunStore.shared.start(actions: actions, blockText: text, command: plan.command)
                        }
                        .fontWeight(.semibold)
                        .foregroundStyle(.orange)
                        .accessibilityIdentifier("code-confirm-run")
                    }
                }
                .font(.caption)
                .padding(.horizontal, 12).padding(.vertical, 9)
                .background(Color.orange.opacity(0.08))
                .accessibilityElement(children: .contain)
                .accessibilityIdentifier("code-confirm-bar")
            }

            if let runState, let actions {
                InlineTerminalDrawer(run: runState, actions: actions, blockText: text)
            }
        }
        .frame(maxWidth: .infinity, alignment: .leading)
        .clipShape(RoundedRectangle(cornerRadius: 10, style: .continuous))
        .background(ground, in: RoundedRectangle(cornerRadius: 10, style: .continuous))
        .overlay(
            RoundedRectangle(cornerRadius: 10, style: .continuous)
                .strokeBorder(isRunning ? Color.accentColor.opacity(0.45) : Palette.separator, lineWidth: isRunning ? 1 : 0.5)
        )
        .task(id: copied) {
            guard copied else { return }
            try? await Task.sleep(for: .seconds(1.5))
            copied = false
        }
        .accessibilityElement(children: .contain)
        .accessibilityIdentifier("code-block")
    }

    private func triggerRun(actions: SessionCodeActions, plan: RunnableShellPlan) {
        if plan.destructive {
            confirming = true
            return
        }
        confirming = false
        CodeBlockRunStore.shared.start(actions: actions, blockText: text, command: plan.command)
    }
}


// MARK: Selecting in place (docs/message-select-reply.md §3)

extension EnvironmentValues {
    /// Words of the message the owner marked, waiting to be sent: an amber underline.
    @Entry var messageMarks: [String] = []
    /// A quote's words, brought into view from the quote: yellow a moment.
    @Entry var messageFlash: String?
}

private struct SelectablePart {
    enum Kind {
        case text([MarkdownBlock])
        case block(MarkdownBlock)
    }

    let start: Int
    let kind: Kind

    var startsWithHeading: Bool {
        if case .text(let bs) = kind, let first = bs.first { return first.isHeading }
        if case .block(let b) = kind { return b.isHeading }
        return false
    }
}

/// A message's blocks as consecutive runs of words and the blocks between them.
private func selectableParts(_ blocks: [MarkdownBlock]) -> [SelectablePart] {
    var out: [SelectablePart] = []
    for (i, b) in blocks.enumerated() {
        if b.isWords {
            if case .text(var run) = out.last?.kind, let start = out.last?.start {
                run.append(b)
                out[out.count - 1] = SelectablePart(start: start, kind: .text(run))
            } else {
                out.append(SelectablePart(start: i, kind: .text([b])))
            }
        } else {
            out.append(SelectablePart(start: i, kind: .block(b)))
        }
    }
    return out
}

private extension MarkdownBlock {
    /// Words laid out in a single selectable text run: paragraphs, headings and lists (including inline math and file tags).
    var isWords: Bool {
        switch self {
        case .paragraph(let s), .heading(_, let s):
            return !s.characters.isEmpty
        case .list(_, _, let items):
            return !items.isEmpty && items.allSatisfy { !$0.blocks.isEmpty && $0.blocks.allSatisfy(\.isWords) }
        default:
            return false
        }
    }

    var leafCount: Int {
        switch self {
        case .paragraph(let s), .heading(_, let s):
            return s.characters.isEmpty ? 0 : 1
        case .list(_, _, let items):
            return items.reduce(0) { $0 + $1.blocks.reduce(0) { $0 + $1.leafCount } }
        default:
            return 0
        }
    }
}

private func headingStyle(level: Int) -> (size: UIFont.TextStyle, font: UIFont) {
    let (size, weight): (UIFont.TextStyle, UIFont.Weight) = switch level {
    case 1: (.title2, .semibold)
    case 2: (.title3, .semibold)
    case 3: (.headline, .semibold)
    default: (.subheadline, .semibold)
    }
    let base = UIFont.preferredFont(forTextStyle: size)
    if size == .headline { return (size, base) }
    let desc = base.fontDescriptor.addingAttributes([.traits: [UIFontDescriptor.TraitKey.weight: weight]])
    return (size, UIFont(descriptor: desc, size: 0))
}

@MainActor private func selectableDocument(_ blocks: [MarkdownBlock], style: MarkdownStyle, files: SessionFilesModel?, fileRun: String) -> SelectableDocument {
    let out = NSMutableAttributedString()
    var leaves: [SelectableLeaf] = []
    let body = UIFont.preferredFont(forTextStyle: style.size)
    let codeSize = UIFont.preferredFont(forTextStyle: style.size == .body ? .subheadline : .footnote).pointSize
    let code = UIFont.monospacedSystemFont(ofSize: codeSize, weight: .regular)
    let boldCode = UIFont.monospacedSystemFont(ofSize: codeSize, weight: .semibold)

    func appendLeaf(
        _ s: AttributedString,
        font: UIFont,
        textStyle: UIFont.TextStyle,
        line: CGFloat,
        before: CGFloat,
        after: CGFloat,
        firstIndent: CGFloat,
        head: CGFloat,
        marker: (text: String, font: UIFont)? = nil
    ) {
        let paraStart = out.length
        if let marker {
            out.append(NSAttributedString(string: marker.text + "\t", attributes: [.font: marker.font, .foregroundColor: UIColor.clear, .notWords: true]))
        }
        let wordsStart = out.length
        out.append(inline(s, font: font, textStyle: textStyle, code: code, boldCode: boldCode, files: files, fileRun: fileRun))
        let wordsEnd = out.length
        var hasNewline = false
        if out.length > paraStart, !out.string.hasSuffix("\n") {
            out.append(NSAttributedString(string: "\n", attributes: [.font: font, .foregroundColor: UIColor.clear]))
            hasNewline = true
        }
        let p = NSMutableParagraphStyle()
        // Lines break where SwiftUI's Text breaks them (no closing punctuation starting a line), so selection rects
        // align with the visible words underneath.
        p.lineBreakStrategy = .standard
        p.lineSpacing = line
        p.paragraphSpacing = max(0, after - line)
        p.paragraphSpacingBefore = before
        p.firstLineHeadIndent = firstIndent
        p.headIndent = head
        p.tabStops = marker != nil ? [NSTextTab(textAlignment: .left, location: head)] : []
        p.defaultTabInterval = head > 0 ? head : 28
        let paraRange = NSRange(location: paraStart, length: out.length - paraStart)
        out.addAttribute(.paragraphStyle, value: p, range: paraRange)
        leaves.append(SelectableLeaf(
            paragraphRange: paraRange,
            wordsRange: NSRange(location: wordsStart, length: wordsEnd - wordsStart),
            hasMarker: marker != nil,
            markerIndent: firstIndent,
            baseLineSpacing: line,
            fallbackSpacing: after,
            fallbackBefore: before,
            hasTrailingNewline: hasNewline
        ))
    }

    func add(_ b: MarkdownBlock, first: Bool, after: CGFloat, indent: CGFloat, marker: (text: String, font: UIFont, indent: CGFloat)? = nil) {
        switch b {
        case .paragraph(let s):
            appendLeaf(
                s,
                font: body,
                textStyle: style.size,
                line: 3,
                before: 0,
                after: after,
                firstIndent: marker?.indent ?? indent,
                head: indent,
                marker: marker.map { ($0.text, $0.font) }
            )
        case .heading(let level, let s):
            let h = headingStyle(level: level)
            appendLeaf(
                s,
                font: h.font,
                textStyle: h.size,
                line: 0,
                before: !first && indent == 0 && marker == nil ? 8 : 0,
                after: after,
                firstIndent: marker?.indent ?? indent,
                head: indent,
                marker: marker.map { ($0.text, $0.font) }
            )
        case .list(let ordered, let start, let items):
            for (i, it) in items.enumerated() {
                let markerText = it.checked.map { $0 ? "☑" : "☐" } ?? (ordered ? "\(start + i)." : "•")
                let markerFont = UIFont.monospacedDigitSystemFont(ofSize: body.pointSize, weight: .regular)
                let markerWidth: CGFloat = if let checked = it.checked,
                                              let img = UIImage(systemName: checked ? "checkmark.square" : "square",
                                                                withConfiguration: UIImage.SymbolConfiguration(font: body)) {
                    img.size.width
                } else {
                    (markerText as NSString).size(withAttributes: [.font: markerFont]).width
                }
                let width = max(14, markerWidth)
                let head = indent + 4 + width + 6
                let lastItem = i == items.count - 1
                for (j, inner) in it.blocks.enumerated() {
                    let lastInner = j == it.blocks.count - 1
                    let innerAfter: CGFloat = !lastInner ? 6 : (!lastItem ? 4 : after)
                    if case .list = inner {
                        add(inner, first: false, after: innerAfter, indent: head)
                    } else {
                        let lead = j == 0 ? (text: markerText, font: markerFont, indent: indent + 4) : nil
                        add(inner, first: false, after: innerAfter, indent: head, marker: lead)
                    }
                }
            }
        default:
            break
        }
    }

    for (i, b) in blocks.enumerated() {
        let after: CGFloat = i == blocks.count - 1 ? 0 : style.gap
        add(b, first: i == 0, after: after, indent: 0)
    }
    // No line break after the last block.
    if out.string.hasSuffix("\n") {
        out.deleteCharacters(in: NSRange(location: out.length - 1, length: 1))
        if let last = leaves.indices.last {
            let r = leaves[last].paragraphRange
            leaves[last].paragraphRange = NSRange(location: r.location, length: max(0, min(r.length, out.length - r.location)))
            leaves[last].hasTrailingNewline = false
        }
    }
    return SelectableDocument(text: out, leaves: leaves)
}

/// A block's words with matching font metrics, inline math bounds, file tag widths and tappable links, drawn clear.
@MainActor private func inline(_ s: AttributedString, font: UIFont, textStyle: UIFont.TextStyle, code: UIFont, boldCode: UIFont, files: SessionFilesModel?, fileRun: String) -> NSAttributedString {
    let out = NSMutableAttributedString()
    let mathSize = MathSetter.size(textStyle)
    for run in s.runs {
        if let span = run[MathAttribute.self] {
            if let picture = MathSetter.picture(span.tex, display: false, size: mathSize) {
                let att = NSTextAttachment()
                att.image = UIImage()
                att.bounds = CGRect(x: 0, y: -picture.baseline, width: picture.image.size.width, height: picture.image.size.height)
                let m = NSMutableAttributedString(attachment: att)
                m.addAttributes([.foregroundColor: UIColor.clear, .mathSource: span.raw], range: NSRange(location: 0, length: m.length))
                out.append(m)
            } else {
                out.append(NSAttributedString(string: span.raw, attributes: [.font: code, .foregroundColor: UIColor.clear]))
            }
            continue
        }
        let words = String(s[run.range].characters).replacingOccurrences(of: "\n", with: "\u{2028}")
        let intent = run.inlinePresentationIntent ?? []
        var f = font
        if let offset = run.baselineOffset, offset != 0 {
            f = UIFont.preferredFont(forTextStyle: .caption2)
            var traits = f.fontDescriptor.symbolicTraits
            if intent.contains(.stronglyEmphasized) { traits.insert(.traitBold) }
            if intent.contains(.emphasized) { traits.insert(.traitItalic) }
            if let d = f.fontDescriptor.withSymbolicTraits(traits) { f = UIFont(descriptor: d, size: 0) }
        } else if intent.contains(.code) {
            f = intent.contains(.stronglyEmphasized) ? boldCode : code
        } else {
            var traits = f.fontDescriptor.symbolicTraits
            if intent.contains(.stronglyEmphasized) { traits.insert(.traitBold) }
            if intent.contains(.emphasized) { traits.insert(.traitItalic) }
            if let d = f.fontDescriptor.withSymbolicTraits(traits) { f = UIFont(descriptor: d, size: 0) }
        }
        var attrs: [NSAttributedString.Key: Any] = [.font: f, .foregroundColor: UIColor.clear]
        if let offset = run.baselineOffset, offset != 0 {
            attrs[.baselineOffset] = offset
        }
        if let files, let mark = run[FileRefAttribute.self] {
            let info = files.info(run: fileRun, path: mark.path)
            let found = info?.kind == .file || info?.kind == .folder
            if !(mark.code && !found) {
                let gone = info?.kind == .missing || info?.kind == .outside
                let opens = info == nil ? !mark.code : found
                let folder = info.map { $0.kind == .folder } ?? (mark.path.hasSuffix("/") || mark.path.hasSuffix("\\"))
                let path = if let info, !gone, !info.path.isEmpty { info.path } else { mark.path }
                if opens, let url = FileRefLink.url(run: fileRun, path: path, line: mark.line, endLine: mark.endLine, folder: folder) {
                    attrs[.tapLink] = url
                }
                var padAttrs: [NSAttributedString.Key: Any] = [.font: font, .foregroundColor: UIColor.clear, .notWords: true]
                if let url = attrs[.tapLink] { padAttrs[.tapLink] = url }
                out.append(NSAttributedString(string: "\u{2009}", attributes: padAttrs))
                out.append(NSAttributedString(string: words, attributes: attrs))
                if let line = mark.line, !mark.code {
                    var lineAttrs: [NSAttributedString.Key: Any] = [.font: code, .foregroundColor: UIColor.clear]
                    if let url = attrs[.tapLink] { lineAttrs[.tapLink] = url }
                    out.append(NSAttributedString(string: ":\(line)" + (mark.endLine.map { "-\($0)" } ?? ""), attributes: lineAttrs))
                }
                out.append(NSAttributedString(string: "\u{2009}", attributes: padAttrs))
                continue
            }
        }
        if let url = run.link { attrs[.tapLink] = url }
        out.append(NSAttributedString(string: words, attributes: attrs))
    }
    return out
}
