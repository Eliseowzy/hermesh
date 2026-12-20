import HermeshHer
import SwiftUI

/// How a file Her sent reads on a page of the app's: Markdown as the conversation renders it, or code in the Mac's
/// colours. Quick Look shows the rest (a PDF, a picture, a document) as it looks, but it shows Markdown with its
/// marks, and code in a language it has no type for not at all.
enum HerFileKind: Equatable {
    case markdown
    /// Its language, by a name the highlighter knows it by.
    case code(String)

    /// By the file's name: Markdown by its extension; code when its extension (or its name, as "Dockerfile") names a
    /// language, but not a web page or a table, which Quick Look lays out. Nil for Quick Look's, as for a file over
    /// 1 MiB, which a page here would be slow to lay out.
    init?(name: String, size: Int) {
        guard size <= 1 << 20 else { return nil }
        let ext = (name as NSString).pathExtension.lowercased()
        if ["md", "markdown", "mdown", "mkd", "mkdn"].contains(ext) {
            self = .markdown
            return
        }
        let lang = ext.isEmpty ? name.lowercased() : ext
        guard Highlighter.languages.contains(lang), !["html", "csv", "tsv"].contains(lang) else { return nil }
        self = .code(lang)
    }
}

/// A file Her sent, brought to this iPhone and read, for its page; `file`, the file as she sent it, when where it was
/// read to is kept for it (docs/her-reading.md §3).
struct HerFileText: Identifiable {
    let url: URL
    let text: String
    let kind: HerFileKind
    var file: HerFile? = nil
    var id: URL { url }
}

/// A file Her sent, on a page of its own: Markdown as the conversation renders it, or code in numbered lines, each
/// wrapped to the page. Either is laid out as it scrolls into view, so a long file opens at once. Share saves it or
/// sends it on.
///
/// Reading on, the bar steps aside; scrolling back brings it. It opens at `start` (ten-thousandths of the way, as it
/// was last left on any device) and is never moved after; leaving it tells `onLeave` how far it was read, or nil when
/// it was not scrolled at all (so a place left on another device stands), and whether it was put away (pulled down,
/// to come back to from a row over Her's box) or closed.
struct HerFilePage: View {
    let file: HerFileText
    var start: Int? = nil
    var onLeave: ((_ at: Int?, _ how: HerFileLeaving) -> Void)? = nil
    @Environment(\.dismiss) private var dismiss
    @Environment(\.scenePhase) private var phase
    @Environment(\.accessibilityReduceMotion) private var still
    @State private var position = ScrollPosition()
    @State private var bare = false
    @State private var closed = false
    /// The owner has scrolled it: until then it keeps to where it was left, as its laid-out length settles.
    @State private var touched = false
    /// The owner's finger, or the glide after it, moves it: only then does the bar step aside or come back (the bar
    /// moving changes the page's insets, which must not move it again).
    @State private var scrolling = false
    /// Where it is: offset, and the room it can scroll through.
    @State private var now = (offset: CGFloat(0), content: CGFloat(0), container: CGFloat(0))

    var body: some View {
        NavigationStack {
            ScrollView {
                switch file.kind {
                case .markdown:
                    MarkdownText(text: file.text, lazy: true).frame(maxWidth: .infinity, alignment: .leading).padding(.horizontal, 20)
                case .code(let lang):
                    HerCodeLines(text: file.text, lang: lang).padding(.horizontal, 13)
                }
            }
            .scrollPosition($position)
            .contentMargins(.top, 13, for: .scrollContent)
            .contentMargins(.bottom, 34, for: .scrollContent)
            .onScrollGeometryChange(for: [CGFloat].self) {
                [$0.contentOffset.y + $0.contentInsets.top, $0.contentSize.height, $0.containerSize.height - $0.contentInsets.top - $0.contentInsets.bottom]
            } action: { was, g in
                now = (g[0], g[1], g[2])
                place()
                // Read on past the top, the bar steps aside; any way back up brings it.
                guard scrolling, was.count == 3, abs(g[2] - was[2]) < 1 else { return }
                let delta = g[0] - was[0]
                let hide = delta > 4 && g[0] > 60 ? true : (delta < -4 || g[0] <= 0 ? false : bare)
                if hide != bare { withAnimation(still ? nil : .easeOut(duration: 0.2)) { bare = hide } }
            }
            .onScrollPhaseChange { _, p in
                if p == .interacting { touched = true }
                scrolling = p == .interacting || p == .decelerating
            }
            .accessibilityIdentifier("her-file-page")
            .navigationTitle(file.url.lastPathComponent)
            .navigationBarTitleDisplayMode(.inline)
            .toolbarVisibility(bare ? .hidden : .visible, for: .navigationBar)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) {
                    Button("Close", systemImage: "xmark") {
                        closed = true
                        dismiss()
                    }
                    .accessibilityIdentifier("close")
                }
                ToolbarItem(placement: .primaryAction) {
                    ShareLink(item: file.url).accessibilityIdentifier("her-file-share")
                }
            }
        }
        .onDisappear { onLeave?(readAt, closed ? .closed : .putAway) }
        .onChange(of: phase) { _, p in
            if p == .background { onLeave?(readAt, .background) }
        }
    }

    /// How far it was read, or nil while the owner has not scrolled it.
    private var readAt: Int? {
        touched ? herReadAt(offset: now.offset, content: now.content, container: now.container) : nil
    }

    /// Until the owner scrolls it, it stays where it was left, as its rows are laid out and its length settles.
    private func place() {
        guard !touched, let start, start > 0, now.content > now.container else { return }
        let y = CGFloat(start) / CGFloat(herReadEnd) * (now.content - now.container)
        if abs(now.offset - y) > 1 { position.scrollTo(y: y) }
    }
}

/// How a file's page was left: pulled down (to come back to), closed, or the app gone to the background with it open.
enum HerFileLeaving { case putAway, closed, background }

/// Code in numbered lines, coloured as the Mac colours it once the highlighter has read it: plain until then, and
/// for code too long to colour quickly.
struct HerCodeLines: View {
    let rawText: String
    let lang: String
    /// Lines a reply pointed at, marked (a session's file, docs/session-files.md §4); each row is `.id` by its index.
    var target: ClosedRange<Int>?
    @Environment(\.colorScheme) private var scheme
    @State private var split: (raw: String, code: String, lines: [Substring])?
    @State private var colored: Highlighter.Lines?

    init(text: String, lang: String, target: ClosedRange<Int>? = nil) {
        self.rawText = text
        self.lang = lang
        self.target = target
    }

    private static func makeSplit(_ text: String) -> (raw: String, code: String, lines: [Substring]) {
        var code = text.contains("\r\n") ? text.replacingOccurrences(of: "\r\n", with: "\n") : text
        if code.hasSuffix("\n") { code.removeLast() }
        let lines = code.split(separator: "\n", omittingEmptySubsequences: false)
        return (text, code, lines)
    }

    var body: some View {
        let current = (split?.raw == rawText) ? split! : Self.makeSplit(rawText)
        let lines = current.lines
        let widest = String(repeating: "0", count: String(lines.count).count)
        let colors = colored.flatMap { $0.count == lines.count ? $0 : nil }
        LazyVStack(alignment: .leading, spacing: 0) {
            ForEach(lines.indices, id: \.self) { i in
                HStack(alignment: .firstTextBaseline, spacing: 13) {
                    // The number, right-aligned in a column as wide as the last one's.
                    ZStack(alignment: .trailing) {
                        Text(widest).hidden()
                        Text(String(i + 1)).foregroundStyle(.tertiary)
                    }
                    .accessibilityHidden(true)
                    Text(colors.map { Highlighter.text($0[i], dark: scheme == .dark) } ?? AttributedString(lines[i]))
                        .lineSpacing(2)
                        .frame(maxWidth: .infinity, alignment: .leading)
                }
                .padding(.vertical, 1.5)
                .background(target?.contains(i + 1) == true ? Palette.target : .clear)
                .id(i)
            }
        }
        .font(.footnote.monospaced())
        .task(id: "\(lang)\u{0}\(rawText)") {
            let built = (split?.raw == rawText) ? split! : Self.makeSplit(rawText)
            if split?.raw != rawText { split = built }
            colored = await Highlighter.shared.lines(built.code, lang: lang)
        }
    }
}
