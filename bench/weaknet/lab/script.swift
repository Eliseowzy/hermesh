import CoreGraphics
import CoreText
import Foundation

let W = 1920, H = 1200
/// Where the picture is sent in parts, they are these: 12 rows of 100 lines, each in two at x = 1024.
struct Part { let x: Int, y: Int, w: Int, h: Int }
let parts: [Part] = (0 ..< 24).map { Part(x: $0 % 2 * 1024, y: $0 / 2 * 100, w: $0 % 2 == 0 ? 1024 : W - 1024, h: 100) }
let allParts = UInt32(1 << 24 - 1)
/// What the phone is zoomed in on: 1024 x 600, about a quarter, at the top left; in the recorded terminal lower, where one types. The
/// schemes that know of it send it first.
let focusTop = script == .realshell ? 400 : 0
let focus = Set(parts.indices.filter { parts[$0].x == 0 && parts[$0].y >= focusTop && parts[$0].y < focusTop + 600 }), focusRect = CGRect(x: 0, y: focusTop, width: 1024, height: 600), screenRect = CGRect(x: 0, y: 0, width: W, height: H)

/// What happens on the computer, the same for every scheme, in seconds from the start. The program's argument says which.
///
/// read: a page of code; at 8 a Chinese document; at 16 back to the code; at 22 a long file, scrolled 1800 px from 27 to 30; until 35.
/// desk: a window on a desktop; at 5 a menu, gone at 7; at 8 a dialog, gone at 11; from 12 to 14 the window is dragged; at 16 another
/// window comes in front, and goes at 20; until 24.
/// shell: a terminal; from 4 a command is typed; at 9 it answers with 12 lines; from 11 to 17 a log runs by, 10 lines a second; until 24.
/// web: a page with pictures; from 6 to 8 it is scrolled 1200 px; from 12 words are typed in the address bar; at 16 the other tab, at 20
/// back; until 24.
/// realdesk, realshell, realweb: much the same in real apps, recorded (lab/record.swift, lab/index.swift).
enum Script: String { case read, desk, shell, web, realdesk, realshell, realweb }
let script = CommandLine.arguments.compactMap(Script.init).last ?? .read
let typing = script == .shell ? (from: 4.0, each: 0.15) : (from: 12.0, each: 0.12)
let searched = "best mountain trails in october"

/// A recording of real apps: the pictures of the screen, and what was done.
final class Recording {
    struct Scene: Decodable { var end: Double, moving: [Double], events: [Entry] }
    struct Entry: Decodable { var name: String, t: Double, until: Double, x: Int, y: Int, w: Int, h: Int }
    nonisolated(unsafe) static let this: Recording? = script.rawValue.hasPrefix("real") ? Recording((ProcessInfo.processInfo.environment["WEAKNET_PICTURES"] ?? CommandLine.arguments[1]) + "/" + script.rawValue) : nil
    let scene: Scene
    private let data: Data
    private var frames: [(t: Double, at: Range<Int>)] = []
    init(_ path: String) {
        scene = try! JSONDecoder().decode(Scene.self, from: Data(contentsOf: URL(fileURLWithPath: path + ".json")))
        data = try! Data(contentsOf: URL(fileURLWithPath: path + ".rec"), options: .alwaysMapped)
        func num(_ i: Int, _ n: Int) -> UInt64 { data[i ..< i + n].reduce(0) { $0 << 8 | UInt64($1) } }
        var i = 0
        while i + 12 <= data.count { let n = Int(num(i + 8, 4)); frames.append((Double(num(i, 8)) / 1e6, i + 12 ..< i + 12 + n)); i += 12 + n }
    }
    func frame(_ t: Double) -> Int { frames.lastIndex { $0.t <= t } ?? 0 }
    func pixels(_ i: Int) -> [UInt8] { [UInt8](try! (data.subdata(in: frames[i].at) as NSData).decompressed(using: .lzfse) as Data) }
}

struct Sprite: Equatable { var name: String, x: Int, y: Int }
struct Moment: Equatable {
    var page = "", y = 0
    var sprites: [Sprite] = []
    var typed = 0, answered = false, log = 0
    var frame = -1 // of the recording
    static func at(_ t: Double) -> Moment {
        let typed = max(0, Int((t - typing.from) / typing.each + 1e-6) + (t >= typing.from ? 1 : 0))
        switch script {
        case .realdesk, .realshell, .realweb: return Moment(frame: Recording.this!.frame(t))
        case .read:
            if t < 8 { return Moment(page: "code1") }
            if t < 16 { return Moment(page: "doc") }
            if t < 22 { return Moment(page: "code1") }
            return Moment(page: "long", y: Int(min(max(t - 27, 0), 3) * 600))
        case .desk:
            let d = min(max(t - 12, 0), 2)
            var m = Moment(page: "desk", sprites: [Sprite(name: "win", x: 20 + Int(d * 250), y: 40 + Int(d * 130))])
            if t >= 5, t < 7 { m.sprites.append(Sprite(name: "menu", x: 60, y: 2)) }
            if t >= 8, t < 11 { m.sprites.append(Sprite(name: "dialog", x: 230, y: 160)) }
            if t >= 16, t < 20 { m.sprites.append(Sprite(name: "win2", x: 10, y: 50)) }
            return m
        case .shell:
            return Moment(typed: min(typed, Pages.shell.typed.count), answered: t >= 9, log: Int(min(max(t - 11, 0), 6) * 10))
        case .web:
            if t >= 16, t < 20 { return Moment(page: "ui1") }
            return Moment(page: "site", y: Int(min(max(t - 6, 0), 2) * 600), sprites: [Sprite(name: "bar", x: 0, y: 0)], typed: min(typed, searched.count))
        }
    }
    static let end = Recording.this?.scene.end ?? (script == .read ? 35.0 : 24.0)

    /// Something that happens and is then to be seen in a place, before the time it changes again.
    struct Event { var name: String, t: Double, until: Double, place: CGRect }
    static var events: [Event] {
        func e(_ n: String, _ t: Double, _ u: Double, _ r: CGRect = focusRect) -> Event { Event(name: n, t: t, until: u, place: r) }
        func keys(_ s: String, _ until: Double, _ cell: (Int) -> CGRect) -> [Event] { s.enumerated().filter { $0.element != " " }.map { e("key", typing.from + Double($0.offset) * typing.each, until, cell($0.offset)) } }
        switch script {
        case .read: return []
        case .realdesk, .realshell, .realweb: return Recording.this!.scene.events.map { e($0.name, $0.t, $0.until, CGRect(x: $0.x, y: $0.y, width: $0.w, height: $0.h)) }
        case .desk:
            let menu = CGRect(x: 100, y: 32, width: 250, height: 290), dialog = CGRect(x: 270, y: 190, width: 480, height: 240)
            return [e("open", 0, 5), e("menu", 5, 7, menu), e("menu gone", 7, 8, menu), e("dialog", 8, 11, dialog), e("dropped", 14, 16, CGRect(x: 560, y: 330, width: 900, height: 600)), e("window", 16, 20), e("window back", 20, 24)]
        case .shell:
            let row = Pages.shell.before.count
            return [e("open", 0, 4)] + keys(Pages.shell.typed, 9) { Pages.cell(row: row, column: $0 + 2) } + [e("answer", 9, 11, CGRect(x: 0, y: 10 + (row + 1) * Pages.line, width: 600, height: 12 * Pages.line)), e("log end", 17, 24), e("log end, all", 17, 24, screenRect)]
        case .web:
            return [e("open", 0, 6), e("open, all", 0, 6, screenRect), e("scrolled", 8, 12)] + keys(searched, 16) { CGRect(x: 126 + Double($0) * Pages.advance, y: 52, width: Pages.advance, height: 24) } + [e("tab", 16, 20), e("tab, all", 16, 20, screenRect), e("tab back", 20, 24)]
        }
    }
    /// When the picture moves all the time: how old it is, is what counts.
    static let moving: ClosedRange<Double> = switch script { case .realdesk, .realshell, .realweb: Recording.this!.scene.moving[0] ... Recording.this!.scene.moving[1]; case .read: 27 ... 30; case .desk: 12 ... 14; case .shell: 11 ... 17; case .web: 6 ... 8 }
}

final class Pages {
    struct Shell: Decodable { var before: [String], typed: String, answer: [String], log: [String] }
    nonisolated(unsafe) static var shell = Shell(before: [], typed: "", answer: [], log: [])
    static let line = 20, font = CTFontCreateWithName("Menlo" as CFString, 15.5, nil)
    static let advance = { var g = CGGlyph(), a = CGSize(), c: UniChar = 65; CTFontGetGlyphsForCharacters(font, &c, &g, 1); CTFontGetAdvancesForGlyphs(font, .horizontal, &g, &a, 1); return Double(a.width) }()
    static func cell(row: Int, column: Int) -> CGRect { CGRect(x: 16 + Double(column) * advance, y: Double(10 + row * line), width: advance, height: Double(line)) }

    let dir: String
    private var images: [String: CGImage] = [:]
    private var kept: [(Moment, [UInt8])] = []
    init(_ dir: String) {
        self.dir = dir
        if let d = try? Data(contentsOf: URL(fileURLWithPath: "\(dir)/shell.json")) { Pages.shell = try! JSONDecoder().decode(Shell.self, from: d) }
    }
    /// Everything read and drawn once, before the clock starts.
    func warm() { for t in stride(from: 0, to: Moment.end, by: 1) { _ = i420(Moment.at(t)) } }
    func image(_ name: String) -> CGImage {
        if let i = images[name] { return i }
        let i = Picture(path: "\(dir)/\(name).png")!.image; images[name] = i; return i
    }
    private func text(_ c: CGContext, _ s: String, x: Double, y: Double, _ grey: Double) { // y: of the line's top
        let l = CTLineCreateWithAttributedString(NSAttributedString(string: s, attributes: [NSAttributedString.Key(kCTFontAttributeName as String): Pages.font, NSAttributedString.Key(kCTForegroundColorAttributeName as String): CGColor(gray: grey, alpha: 1)]))
        c.textPosition = CGPoint(x: x, y: Double(H) - y - 15.5); CTLineDraw(l, c)
    }
    /// The screen at a moment.
    func pixels(_ m: Moment) -> [UInt8] {
        if m.frame >= 0 { return Recording.this!.pixels(m.frame) }
        var p = [UInt8](repeating: 255, count: W * H * 4)
        p.withUnsafeMutableBytes { b in
            let c = CGContext(data: b.baseAddress, width: W, height: H, bitsPerComponent: 8, bytesPerRow: W * 4, space: CGColorSpaceCreateDeviceRGB(), bitmapInfo: CGImageAlphaInfo.premultipliedFirst.rawValue | CGBitmapInfo.byteOrder32Little.rawValue)!
            func put(_ i: CGImage, _ x: Int, _ y: Int) { c.draw(i, in: CGRect(x: x, y: H - i.height - y, width: i.width, height: i.height)) }
            if !m.page.isEmpty { put(image(m.page), 0, -m.y) }
            for s in m.sprites { put(image(s.name), s.x, s.y) }
            if script == .shell {
                c.setFillColor(CGColor(gray: 0.1, alpha: 1)); c.fill(screenRect)
                let s = Pages.shell
                var lines = s.before + ["$ " + s.typed.prefix(m.typed) + (m.answered ? "" : "\u{2588}")]
                if m.answered { lines += s.answer + s.log.prefix(m.log) }
                for (r, l) in lines.suffix(59).enumerated() { text(c, l, x: 16, y: Double(10 + r * Pages.line), 0.86) }
            } else if m.typed > 0 { text(c, searched.prefix(m.typed) + "|", x: 126, y: 55, 0.1) }
        }
        return p
    }
    func screen(_ m: Moment) -> CGImage { Yuv.image(bgra: pixels(m), width: W, height: H) }
    func i420(_ m: Moment) -> [UInt8] {
        if let k = kept.first(where: { $0.0 == m }) { return k.1 }
        let p = Yuv.i420(pixels(m), width: W, height: H)
        if kept.count < 40 { kept.append((m, p)) }
        return p
    }
}
