import CoreGraphics
import CoreText
import Foundation

/// How well a phone could draw a typed letter by itself, before the computer's picture of it comes: echo <pictures> <script> <marks> <file with the start>
///
/// It is given what the computer could tell it: the font, its size, where the first letter went, and how wide a cell is where all are
/// alike (a terminal rounds it). From there it lays out the rest alone. Printed, for every letter after the first three: how far off its place is, and how alike the two look (SSIM), against leaving the
/// place empty.
let fonts: [(String, CGFloat)] = ["SFMono-Regular", "Menlo-Regular", "HelveticaNeue", "Helvetica", "ArialMT", ".AppleSystemUIFont"].flatMap { n in stride(from: 10.0, through: 17, by: 0.5).map { (n, CGFloat($0)) } }
let scale = CGFloat(1200.0 / 982)

@main struct Echo {
    static func main() {
        let pages = Pages(CommandLine.arguments[1])
        let typed: [String] = switch script { case .realdesk: ["Weak network notes 弱网下的远程桌面"]; case .realshell: ["ls -l /usr/share", "go test -v strings"]; default: ["remote desktop"] }
        struct Mark: Decodable { var name: String, at: Double }
        let a = CommandLine.arguments, t0 = Double(try! String(contentsOfFile: a[4], encoding: .utf8).trimmingCharacters(in: .whitespacesAndNewlines))!
        let marks = try! String(contentsOfFile: a[3], encoding: .utf8).split(separator: "\n").map { try! JSONDecoder().decode(Mark.self, from: Data($0.utf8)) }.filter { ["key", "space"].contains($0.name) }.map { $0.at - t0 }
        let keys = Moment.events.filter { $0.name == "key" }
        var from = 0, known: (String, CGFloat)? // an app's font stays the same
        for s in typed {
            let chars = Array(s), times = Array(marks[from ..< from + chars.count]); from += chars.count
            let found = keys.filter { $0.t >= times[0] && $0.t < times.last! + 0.5 }.map { e in (e, times.lastIndex { $0 <= e.t }!) }.filter { chars[$0.1] != " " }
            let mine = found.map(\.0), index = found.map(\.1)
            guard mine.count > 3, let first = mine.first else { print(script, s, "too few letters"); continue }
            let y0 = Int(first.place.minY) - 6, h = Int(first.place.height) + 12, x0 = Int(first.place.minX) - 6, w = min(W - x0, Int(mine.last!.place.maxX) - x0 + 12)
            let area = CGRect(x: x0, y: y0, width: w, height: h), after = Picture(pages.screen(Moment.at(mine.last!.t + 0.05)).cropping(to: area)!)
            let sorted = after.grey.sorted(), back = sorted[sorted.count / 2], ink = abs(Int(sorted[sorted.count - 20]) - Int(back)) > abs(Int(sorted[20]) - Int(back)) ? sorted[sorted.count - 20] : sorted[20]
            func draw(_ f: CTFont, _ dx: CGFloat, _ dy: CGFloat, _ cell: CGFloat) -> Picture {
                let c = CGContext(data: nil, width: w, height: h, bitsPerComponent: 8, bytesPerRow: w, space: CGColorSpaceCreateDeviceGray(), bitmapInfo: CGImageAlphaInfo.none.rawValue)!
                c.setFillColor(CGColor(gray: CGFloat(back) / 255, alpha: 1)); c.fill(CGRect(x: 0, y: 0, width: w, height: h))
                func put(_ s: String, _ x: CGFloat) {
                    let l = CTLineCreateWithAttributedString(NSAttributedString(string: s, attributes: [NSAttributedString.Key(kCTFontAttributeName as String): f, NSAttributedString.Key(kCTForegroundColorAttributeName as String): CGColor(gray: CGFloat(ink) / 255, alpha: 1)]))
                    c.textPosition = CGPoint(x: x, y: dy); CTLineDraw(l, c)
                }
                // dx is where the first letter that is known goes.
                if cell > 0 { for (i, ch) in chars.enumerated() { put(String(ch), dx + CGFloat(i - index[0]) * cell) } } else {
                    let l = CTLineCreateWithAttributedString(NSAttributedString(string: s, attributes: [NSAttributedString.Key(kCTFontAttributeName as String): f]))
                    put(s, dx - CTLineGetOffsetForStringIndex(l, index[0], nil))
                }
                return Picture(c.makeImage()!)
            }
            func patch(_ p: Picture, _ e: Moment.Event, _ shift: Int = 0) -> [Int] {
                let r = e.place.offsetBy(dx: -CGFloat(x0 - shift), dy: -CGFloat(y0)).insetBy(dx: -1, dy: -3)
                return (Int(r.minY) ..< Int(r.maxY)).flatMap { y in (Int(r.minX) ..< Int(r.maxX)).map { x in x < 0 || x >= w || y < 0 || y >= h ? Int(back) : Int(p.grey[y * w + x]) } }
            }
            func off(_ a: [Int], _ b: [Int]) -> Int { zip(a, b).reduce(0) { $0 + abs($1.0 - $1.1) } }
            func alike(_ a: [Int], _ b: [Int]) -> Double {
                let n = Double(a.count), ma = Double(a.reduce(0, +)) / n, mb = Double(b.reduce(0, +)) / n
                var va = 0.0, vb = 0.0, ab = 0.0; for (x, y) in zip(a, b) { va += (Double(x) - ma) * (Double(x) - ma); vb += (Double(y) - mb) * (Double(y) - mb); ab += (Double(x) - ma) * (Double(y) - mb) }
                return (2 * ma * mb + 6.5) * (2 * ab / n + 58.5) / ((ma * ma + mb * mb + 6.5) * (va / n + vb / n + 58.5))
            }
            // What the computer would tell: found here from the first three letters only.
            var best = (Int.max, "", CGFloat(0), CGFloat(0), CGFloat(0))
            let cell = script == .realshell ? 7 * scale : 0
            for (name, size) in known.map({ [$0] }) ?? fonts { let f = name.hasPrefix(".") ? CTFontCreateUIFontForLanguage(.system, size * scale, nil)! : CTFontCreateWithName(name as CFString, size * scale, nil)
                for dx in stride(from: 3.0, through: 8, by: 0.5) { for dy in stride(from: 6.0, through: 16, by: 0.5) {
                    let p = draw(f, dx, dy, cell), d = mine.prefix(3).reduce(0) { $0 + off(patch(p, $1), patch(after, $1)) }
                    if d < best.0 { best = (d, name, size, dx, dy) }
                } } }
            let f = best.1.hasPrefix(".") ? CTFontCreateUIFontForLanguage(.system, best.2 * scale, nil)! : CTFontCreateWithName(best.1 as CFString, best.2 * scale, nil), p = draw(f, best.3, best.4, cell)
            known = (best.1, best.2)
            var moves: [Int] = [], looks: [Double] = [], empty: [Double] = []
            for e in mine.dropFirst(3) {
                let t = patch(after, e)
                moves.append((-5 ... 5).min { (off(patch(p, e, $0), t), abs($0)) < (off(patch(p, e, $1), t), abs($1)) }!)
                looks.append(alike(patch(p, e), t)); empty.append(alike([Int](repeating: Int(back), count: t.count), t))
            }
            func mid(_ a: [Double]) -> Double { a.sorted()[a.count / 2] }
            print(script, "\"\(s)\"", best.1, best.2, "| letters", moves.count, "| off by, px:", moves, String(format: "| alike: median %.2f, least %.2f; left empty %.2f", mid(looks), looks.min()!, mid(empty)))
        }
    }
}
