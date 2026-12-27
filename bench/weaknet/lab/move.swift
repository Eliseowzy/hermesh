import Foundation

/// What it saves to say "this moved there" instead of sending the picture: move <pictures> <realweb or realdesk>
///
/// Two pictures from while a page is scrolled, or a window dragged, some time apart. sent: the second after the first, as H.264.
/// moved: the same after the first with the part shifted, as the phone would have done by itself. The part is given; how far, is
/// searched for (the computer would know). right: how much of the part looks as it should before anything of the second has come.
@main struct Move {
    static func main() {
        let pages = Pages(CommandLine.arguments[1]), web = script == .realweb, s = 1200.0 / 982, span = Moment.moving
        for gap in [0.1, 0.25, 0.5] {
            var sent: [Double] = [], moved: [Double] = [], asIs: [Double] = [], right: [Double] = [], far: [Double] = []
            for i in 0 ..< 8 {
                let t = span.lowerBound + 0.1 + (span.upperBound - span.lowerBound - gap - 0.2) * Double(i) / 7
                let a = pages.i420(Moment.at(t)), b = pages.i420(Moment.at(t + gap)); if a == b { continue }
                // The part, where it is in the first picture: the article's column, or the window (real/desk.swift has its way).
                let d = web ? 0 : min(1, max(0, (t - span.lowerBound) / 2))
                let r = web ? (x: 350, y: 226, w: 960, h: 896) : (x: 36 + Int(d * 420 * s), y: Int((40 + d * 180) * s), w: 1098, h: 852)
                func step(_ k: Int) -> (Int, Int) { web ? (0, -k) : (Int((Double(k) * 420 / 457).rounded()), Int((Double(k) * 180 / 457).rounded())) }
                /// How much of the part is alike with it shifted: (of what is still in sight, of all of it).
                func alike(_ v: (Int, Int), _ stride_: Int) -> (Double, Double) {
                    var ok = 0, seen = 0, all = 0
                    let area = web ? (r.x, r.y, r.w, r.h) : (r.x + v.0, r.y + v.1, r.w, r.h)
                    for y in stride(from: area.1, to: min(H, area.1 + area.3), by: stride_) { for x in stride(from: area.0, to: min(W, area.0 + area.2), by: stride_) {
                        all += 1; let u = x - v.0, w = y - v.1
                        if u < r.x || u >= r.x + r.w || w < r.y || w >= r.y + r.h || u >= W || w >= H { continue }
                        seen += 1; if abs(Int(a[w * W + u]) - Int(b[y * W + x])) <= 12 { ok += 1 }
                    } }
                    return (Double(ok) / Double(max(1, seen)), Double(ok) / Double(max(1, all)))
                }
                // Alike by detail, not by the empty page: rows of it, a few pixels apart, at every distance.
                func off(_ v: (Int, Int)) -> Double { var n = 0, sum = 0; for y in stride(from: r.y, to: min(H, r.y + r.h), by: 7) { for x in stride(from: r.x, to: min(W, r.x + r.w), by: 5) { let q = x + v.0, w = y + v.1; if q >= 0, q < W, w >= (web ? r.y : 0), w < H { n += 1; sum += abs(Int(a[y * W + x]) - Int(b[w * W + q])) } } }; return n < 2000 ? 1e9 : Double(sum) / Double(n) }
                let k = (0 ... 800).min { off(step($0)) < off(step($1)) }!, v = step(k)
                var guess = a // the phone's own picture: the part put where it went
                for (o, ww, div) in [(0, W, 1), (W * H, W / 2, 2), (W * H * 5 / 4, W / 2, 2)] {
                    let vx = v.0 / div, vy = v.1 / div
                    for y in r.y / div ..< min(H, r.y + r.h) / div { let ny = y + vy; guard ny >= (web ? r.y / div : 0), ny < H / div else { continue }
                        for x in r.x / div ..< min(W, r.x + r.w) / div where x + vx >= 0 && x + vx < ww { guess[o + ny * ww + x + vx] = a[o + y * ww + x] } }
                }
                func size(after first: [UInt8]) -> Double { let h = H264(); _ = h.encode(first, qp: 24); _ = h.encode(first, qp: 24); return Double(h.encode(b, qp: 30).count) / 1024 }
                sent.append(size(after: a)); moved.append(size(after: guess)); asIs.append(alike((0, 0), 3).1); right.append(alike(v, 3).1); far.append(Double(k))
            }
            func mid(_ a: [Double]) -> Double { a.sorted()[a.count / 2] }
            print(script, String(format: "%.2f s apart, %.0f px: sent %.1f KB, moved %.1f KB; looks right at once: %.0f%% (untouched %.0f%%)", gap, mid(far), mid(sent), mid(moved), 100 * mid(right), 100 * mid(asIs)), "n", sent.count)
        }
    }
}
