import AppKit
import Vision

/// What a page's words could be taken from, compared on real apps: text <process id> <name> <picture>
///
/// ax: asked of the app through the accessibility interface, a line at a time with its place. ocr: read off a picture of the
/// same app, made by record.swift just before. Prints what each took, how much of it there was, and where they disagree.
struct Word { var text: String, box: CGRect } // in points, from the window's top left

func get(_ e: AXUIElement, _ k: String) -> AnyObject? { var v: AnyObject?; return AXUIElementCopyAttributeValue(e, k as CFString, &v) == .success ? v : nil }
func ask(_ e: AXUIElement, _ k: String, _ p: AnyObject) -> AnyObject? { var v: AnyObject?; return AXUIElementCopyParameterizedAttributeValue(e, k as CFString, p, &v) == .success ? v : nil }
func rect(_ v: AnyObject?) -> CGRect? { guard let v else { return nil }; var r = CGRect.zero; return AXValueGetValue(v as! AXValue, .cgRect, &r) ? r : nil }
func frame(_ e: AXUIElement) -> CGRect? { rect(get(e, "AXFrame")) }

/// The lines of a text field that are on the screen.
func lines(_ e: AXUIElement) -> [Word] {
    var r = CFRange()
    guard let v = get(e, "AXVisibleCharacterRange"), AXValueGetValue(v as! AXValue, .cfRange, &r), r.length > 0 else { return [] }
    var out: [Word] = [], at = r.location
    while at < r.location + r.length {
        guard let n = ask(e, "AXLineForIndex", at as CFNumber), let lr = ask(e, "AXRangeForLine", n) else { break }
        var l = CFRange(); AXValueGetValue(lr as! AXValue, .cfRange, &l)
        guard l.length > 0 else { break }
        if let s = ask(e, "AXStringForRange", lr) as? String, let b = rect(ask(e, "AXBoundsForRange", lr)), !s.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty { out.append(Word(text: s, box: b)) }
        guard l.location + l.length > at else { break }
        at = l.location + l.length
    }
    return out
}
/// The words in what is to be seen of an element: each asked once for all that is needed, and what is outside the window not entered.
func walk(_ e: AXUIElement, in window: CGRect, _ out: inout [Word], _ seen: inout Int) {
    seen += 1
    var v: CFArray?
    guard AXUIElementCopyMultipleAttributeValues(e, ["AXRole", "AXFrame", "AXValue", "AXChildren"] as CFArray, [], &v) == .success, let a = v as? [AnyObject], a.count == 4 else { return }
    let role = a[0] as? String ?? "", f = CFGetTypeID(a[1]) == AXValueGetTypeID() ? rect(a[1]) : nil
    if let f, f.width > 0, f.height > 0, !f.intersects(window) { return }
    if role == "AXTextArea" { let l = lines(e); if !l.isEmpty { out += l; return } }
    if ["AXStaticText", "AXTextField", "AXComboBox"].contains(role), let s = a[2] as? String, !s.isEmpty, let f { out.append(Word(text: s, box: f)); return }
    for k in a[3] as? [AXUIElement] ?? [] { walk(k, in: window, &out, &seen) }
}
func plain(_ s: String) -> [Character] { s.filter { !$0.isWhitespace && !$0.isNewline }.map { $0 } }

@main struct Text {
    static func main() throws {
        setvbuf(stdout, nil, _IOLBF, 0); 
        let pid = pid_t(CommandLine.arguments[1])!, name = CommandLine.arguments[2], app = AXUIElementCreateApplication(pid)
        AXUIElementSetAttributeValue(app, "AXManualAccessibility" as CFString, kCFBooleanTrue)
        AXUIElementSetAttributeValue(app, "AXEnhancedUserInterface" as CFString, kCFBooleanTrue)
        Thread.sleep(forTimeInterval: 2)
        guard let win = (get(app, "AXWindows") as? [AXUIElement])?.first, let wf = frame(win) else { print(name, "no window"); return }
        func ms(_ f: () -> Void) -> Double { let t = DispatchTime.now().uptimeNanoseconds; f(); return Double(DispatchTime.now().uptimeNanoseconds - t) / 1e6 }
        var ax: [Word] = [], seen = 0, took: [Double] = []
        for _ in 0 ..< 3 { ax = []; seen = 0; took.append(ms { walk(win, in: wf, &ax, &seen) }) }
        ax = ax.map { Word(text: $0.text, box: $0.box.offsetBy(dx: -wf.minX, dy: -wf.minY)) }.filter { $0.box.intersects(CGRect(origin: .zero, size: wf.size)) && $0.box.height > 3 }

        // What drawing a typed letter ahead of the picture needs: the font, where a letter is, how wide each is, and the caret.
        func field(_ e: AXUIElement) -> AXUIElement? { if ["AXTextArea", "AXTextField", "AXComboBox", "AXSearchField"].contains(get(e, "AXRole") as? String ?? "") { return e }; for k in get(e, "AXChildren") as? [AXUIElement] ?? [] { if let f = field(k) { return f } }; return nil }
        if let f = field(win) {
            func range(_ i: Int, _ n: Int) -> AXValue { var r = CFRange(location: i, length: n); return AXValueCreate(.cfRange, &r)! }
            let first = (get(f, "AXVisibleCharacterRange").flatMap { v in var r = CFRange(); return AXValueGetValue(v as! AXValue, .cfRange, &r) ? r.location : nil }) ?? 0
            // Three letters running, on some line.
            let all = Array(((get(f, "AXValue") as? String) ?? "").utf16), at = (first ..< max(first, all.count - 3)).first { i in (0 ..< 3).allSatisfy { all[i + $0] > 32 } } ?? first
            let font = (ask(f, "AXAttributedStringForRange", range(at, 1)) as? NSAttributedString).flatMap { $0.length > 0 ? $0.attributes(at: 0, effectiveRange: nil)[NSAttributedString.Key("AXFont")] : nil }
            print("  \(name) field:", get(f, "AXRole") ?? "", "font:", font.map { "\($0)".replacingOccurrences(of: "\n", with: " ") } ?? "not said", "letters at:", (0 ..< 3).map { rect(ask(f, "AXBoundsForRange", range(at + $0, 1))).map { "\($0.minX - wf.minX),\($0.minY - wf.minY) \($0.width)x\($0.height)" } ?? "not said" }, "caret:", get(f, "AXSelectedTextRange").flatMap { rect(ask(f, "AXBoundsForRange", $0)) }.map { "\($0)" } ?? "not said")
        } else { print("  \(name): no field to type in") }

        // What it is to send: the words with their places, packed; and whether a place is one line's or a whole paragraph's.
        let packed = try! (Data(ax.map { "\(Int($0.box.minX)),\(Int($0.box.minY)),\(Int($0.box.width)),\(Int($0.box.height)),\($0.text)" }.joined(separator: "\n").utf8) as NSData).compressed(using: .zlib).length
        print(String(format: "  %@: words with their places %.1f KB packed; over several lines: %d of %d", name, Double(packed) / 1024, ax.filter { $0.box.height > 40 && $0.text.count > 12 }.count, ax.count))
        print("  \(name): \(ax.count) lines, each time ms:", took.map { Int($0) })
        let k = 1200.0 / 982, img = NSBitmapImageRep(data: try Data(contentsOf: URL(fileURLWithPath: CommandLine.arguments[3])))!.cgImage!.cropping(to: CGRect(x: 36 + wf.minX * k, y: wf.minY * k, width: wf.width * k, height: wf.height * k))!
        var ocr: [Word] = [], read: [Double] = []
        for _ in 0 ..< 5 { read.append(ms {
            let r = VNRecognizeTextRequest(); r.recognitionLevel = .accurate; r.usesLanguageCorrection = false; r.recognitionLanguages = ["zh-Hans", "en-US"]
            try? VNImageRequestHandler(cgImage: img).perform([r])
            ocr = (r.results ?? []).compactMap { o in o.topCandidates(1).first.map { Word(text: $0.string, box: CGRect(x: o.boundingBox.minX * wf.width, y: (1 - o.boundingBox.maxY) * wf.height, width: o.boundingBox.width * wf.width, height: o.boundingBox.height * wf.height)) } }
        }) }
        // Each on the other's words: the letters of a line found, in order, in what the other has at that height.
        func found(_ a: [Word], in b: [Word]) -> (Int, Int, [String]) {
            var hit = 0, all = 0, lost: [String] = []
            for w in a {
                let s = plain(w.text), near = b.filter { $0.box.minY < w.box.maxY && $0.box.maxY > w.box.minY && $0.box.minX < w.box.maxX + 4 && $0.box.maxX > w.box.minX - 4 }.sorted { ($0.box.midY, $0.box.minX) < ($1.box.midY, $1.box.minX) }
                let t = near.flatMap { plain($0.text) }
                var row = Array(repeating: 0, count: t.count + 1) // longest common subsequence
                for x in s { var d = 0; for j in 0 ..< t.count { let u = row[j + 1]; row[j + 1] = x == t[j] ? d + 1 : max(u, row[j]); d = u } }
                hit += row[t.count]; all += s.count
                if Double(row[t.count]) < 0.8 * Double(s.count) { lost.append(String(w.text.prefix(40))) }
            }
            return (hit, all, lost)
        }
        let a = found(ocr, in: ax), o = found(ax, in: ocr), bytes = ax.map(\.text).joined(separator: "\n").utf8.count
        print(String(format: "%@: ax %d lines, %d characters (%d bytes), %d elements, %.0f ms; ocr %d lines, %.0f ms", name, ax.count, o.1, bytes, seen, took.sorted()[1], ocr.count, read.sorted()[2]))
        print(String(format: "  of what ocr sees, ax has %.1f%%; of what ax says, ocr has %.1f%%", 100 * Double(a.0) / Double(max(1, a.1)), 100 * Double(o.0) / Double(max(1, o.1))))
        print("  seen, but not in ax:", a.2.prefix(8)); print("  in ax, but not seen:", o.2.prefix(8))
    }
}
