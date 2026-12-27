import Compression
import CoreMedia
import CoreText
import Foundation
import ImageIO
import VideoToolbox

/// Plays back what a viewer received and says, for each thing that happened on the computer, when it could be read.
///
///     judge <pictures> <file.rec> <script> [folder for the pictures at 2 s and at the end of each]      one line of JSON
///
/// "read": seconds from the change until 90% of the page's text can be read (by OCR, against the same OCR of the original, as a
/// share of "best": what it reads of the original with only its colours at half the resolution, as all video has them).
/// "clear": until it also looks like the original (SSIM .95 where there is detail). "near_…": the same of the part the phone is
/// zoomed in on. null: not before the next change. "age": how old the oldest part of what is seen is, while it scrolls.

/// The page drawn on the viewer from its words and boxes.
func draw(words: Data) -> CGImage? {
    var raw = Data(count: 4 << 20)
    let n = raw.withUnsafeMutableBytes { o in words.withUnsafeBytes { compression_decode_buffer(o.bindMemory(to: UInt8.self).baseAddress!, o.count, $0.bindMemory(to: UInt8.self).baseAddress!, words.count, nil, COMPRESSION_BROTLI) } }
    guard let j = try? JSONSerialization.jsonObject(with: raw.prefix(n)) as? [String: [[Any]]], let boxes = j["b"], let runs = j["t"] else { return nil }
    let c = CGContext(data: nil, width: W, height: H, bitsPerComponent: 8, bytesPerRow: 0, space: CGColorSpaceCreateDeviceRGB(), bitmapInfo: CGImageAlphaInfo.premultipliedFirst.rawValue)!
    func num(_ x: Any) -> CGFloat { CGFloat((x as? NSNumber)?.doubleValue ?? 0) }
    func colour(_ x: Any) -> CGColor { let p = (x as? String ?? "").split(separator: ",").compactMap { Double($0) }; return p.count < 3 ? CGColor(gray: 0, alpha: 1) : CGColor(red: p[0] / 255, green: p[1] / 255, blue: p[2] / 255, alpha: p.count > 3 ? p[3] : 1) }
    c.setFillColor(CGColor(gray: 1, alpha: 1)); c.fill(CGRect(x: 0, y: 0, width: W, height: H))
    c.scaleBy(x: 1920.0 / 1728, y: 1920.0 / 1728)
    for b in boxes { c.setFillColor(colour(b[4])); c.fill(CGRect(x: num(b[0]), y: 1080 - num(b[1]) - num(b[3]), width: num(b[2]), height: num(b[3]))) }
    for r in runs {
        let size = num(r[4]), font = num(r[6]) == 1 ? CTFontCreateWithName("Menlo" as CFString, size, nil) : CTFontCreateUIFontForLanguage(num(r[5]) >= 600 ? .emphasizedSystem : .system, size, "zh-Hans" as CFString)!
        let text = (r[8] as? String ?? "").replacingOccurrences(of: "\n", with: " ")
        let l = CTLineCreateWithAttributedString(NSAttributedString(string: text, attributes: [NSAttributedString.Key(kCTFontAttributeName as String): font, NSAttributedString.Key(kCTForegroundColorAttributeName as String): colour(r[7])]))
        c.saveGState()
        c.translateBy(x: num(r[0]), y: 1080 - num(r[1]) - num(r[3]) * 0.78)
        c.scaleBy(x: min(1.1, max(0.7, num(r[2]) / CGFloat(CTLineGetTypographicBounds(l, nil, nil, nil) - CTLineGetTrailingWhitespaceWidth(l)))), y: 1) // the width it had
        c.textPosition = .zero; CTLineDraw(l, c); c.restoreGState()
    }
    return c.makeImage()
}

/// What the OCR reads of an original, kept beside the pictures: it is the same for every run.
struct Original: Codable { var lines: [Line], near: [Line], best: Double, bestNear: Double }
func original(_ name: String, _ make: () -> Original) -> Original {
    let f = URL(fileURLWithPath: "\(CommandLine.arguments[1])/\(name).ocr")
    if let d = try? Data(contentsOf: f), let o = try? JSONDecoder().decode(Original.self, from: d) { return o }
    let o = make()
    try? JSONEncoder().encode(o).write(to: f, options: .atomic)
    return o
}

func save(_ i: CGImage, _ path: String) {
    let d = CGImageDestinationCreateWithURL(URL(fileURLWithPath: path) as CFURL, "public.png" as CFString, 1, nil)!
    CGImageDestinationAddImage(d, i, nil); CGImageDestinationFinalize(d)
}

@main struct Judge {
    static func main() {
        let pages = Pages(CommandLine.arguments[1]), path = CommandLine.arguments[2], shots = CommandLine.arguments.count > 4 ? CommandLine.arguments[4] : nil
        let name = URL(fileURLWithPath: path).deletingPathExtension().lastPathComponent
        let d = [UInt8](try! Data(contentsOf: URL(fileURLWithPath: path)))
        func u64(_ i: Int) -> UInt64 { d[i ..< i + 8].reduce(0) { $0 << 8 | UInt64($1) } }
        let t0 = u64(0), carried = u64(8)
        // What the viewer shows after each message: the picture's planes, over the drawn page where a band has not come yet.
        struct Shown { var t: Double; var content: Double; var video: [UInt8]?; var under: CGImage?; var fresh: UInt32; var at: [Double] }
        var states: [Shown] = [], cur = Shown(t: 0, content: -1, video: nil, under: nil, fresh: 0, at: parts.map { _ in -1 })
        func picture(_ s: Shown) -> CGImage {
            let v = s.video.map { Yuv.image($0, width: W, height: H) }
            guard let u = s.under else { return v! }
            let c = CGContext(data: nil, width: W, height: H, bitsPerComponent: 8, bytesPerRow: 0, space: CGColorSpaceCreateDeviceRGB(), bitmapInfo: CGImageAlphaInfo.noneSkipFirst.rawValue)!
            let all = CGRect(x: 0, y: 0, width: W, height: H)
            c.draw(u, in: all)
            if let v { for (i, p) in parts.enumerated() where s.fresh & (1 << UInt32(i)) != 0 { c.saveGState(); c.clip(to: CGRect(x: p.x, y: H - p.y - p.h, width: p.w, height: p.h)); c.draw(v, in: all); c.restoreGState() } }
            return c.makeImage()!
        }
        let product = name.split(separator: ".")[1].hasPrefix("flow"), canvas = ScreenCanvas()
        let h264 = H264Decoder(), ahead = H264Decoder(), av1 = av1dec_new()!
        var slots: [UInt8: Shown] = [:], stream: [UInt8]?, bytes = 0, i = 16
        while i + 13 <= d.count {
            let t = (Double(u64(i)) - Double(t0)) / 1e6, kind = Character(UnicodeScalar(d[i + 8])), n = Int(d[i + 9]) << 24 | Int(d[i + 10]) << 16 | Int(d[i + 11]) << 8 | Int(d[i + 12])
            let p = Data(d[i + 13 ..< i + 13 + n]); i += 13 + n; bytes += n
            if product { // the viewer's own code puts it together
                switch canvas.take(Data(kind.utf8) + p) {
                case .broken: FileHandle.standardError.write(Data("broken at \(t)\n".utf8)); exit(1)
                case .same: continue
                case .changed:
                    cur = Shown(t: t, content: canvas.times.min()! == 0 ? -1 : (Double(canvas.times.min()!) - Double(t0)) / 1e6, video: Yuv.planes(canvas.shown!), under: nil, fresh: allParts, at: [])
                    if t < Moment.end { states.append(cur) }
                    continue
                }
            }
            let mask = p[0 ..< 4].reduce(UInt32(0)) { $0 << 8 | UInt32($1) }, at = p[4 ..< 12].reduce(UInt64(0)) { $0 << 8 | UInt64($1) }, body = Data(p[12...])
            cur.t = t; if at > 0 { for b in parts.indices where mask & (1 << UInt32(b)) != 0 { cur.at[b] = max(cur.at[b], (Double(at) - Double(t0)) / 1e6) }; cur.content = cur.at.min()! }
            switch kind {
            case "v": guard let y = h264.decode(body) else { continue }; cur.video = y; cur.fresh = allParts
            case "p": guard let y = h264.decode(body) else { continue }; cur.video = y; cur.fresh |= mask; if cur.fresh == allParts { cur.under = nil }
            case "a", "k":
                if kind == "k" { cur.under = cur.video == nil && cur.under == nil ? nil : picture(cur); cur.fresh = 0 }
                var y = stream ?? [UInt8](repeating: 128, count: W * H * 3 / 2)
                guard body.withUnsafeBytes({ av1dec_decode(av1, $0.bindMemory(to: UInt8.self).baseAddress!, body.count, &y, Int32(W), Int32(H)) }) == 0 else { continue }
                stream = y; cur.video = y; cur.fresh |= mask; if cur.fresh == allParts { cur.under = nil }
            case "w": cur.under = draw(words: body); cur.fresh = 0
            case "s": slots[body[0]] = cur; continue
            case "f": guard let y = ahead.decode(Data(body[1...])) else { continue }; slots[body[0]] = Shown(t: t, content: -1, video: y, under: nil, fresh: mask, at: []); continue
            case "r":
                var k = slots[body[0]]!
                if k.under == nil, k.fresh != allParts { k.under = picture(cur) } // fetched ahead, and not all of it
                cur.under = picture(k); cur.fresh = 0
            default: continue
            }
            if cur.t < Moment.end { states.append(cur) }
        }
        var out: [String: Any] = ["run": name, "video_kb": bytes / 1024, "carried_kb": carried / 1024, "messages": states.count]
        // The everyday scripts: how long until each thing that happens is seen as it is (SSIM .9 of the place it happens in).
        var events: [[String: Any]] = []
        for e in Moment.events {
            let want = Picture(pages.screen(Moment.at(e.t + 0.001)).cropping(to: e.place)!)
            var idx = states.indices.filter { states[$0].t >= e.t && states[$0].t < e.until }
            if let b = states.lastIndex(where: { $0.t < e.t }) { idx.insert(b, at: 0) }
            func ok(_ k: Int) -> Bool { ssim(want, Picture(picture(states[idx[k]]).cropping(to: e.place)!)) >= 0.9 }
            if let shots, e.name != "key", let two = idx.last(where: { states[$0].t < e.t + 1 }) { save(picture(states[two]), "\(shots)/\(name).\(e.name).1s.png") }
            guard !idx.isEmpty, ok(idx.count - 1) else { events.append(["name": e.name, "wait": e.until - e.t]); continue }
            var lo = 0, hi = idx.count - 1
            while lo < hi { let m = (lo + hi) / 2; if ok(m) { hi = m } else { lo = m + 1 } }
            events.append(["name": e.name, "s": max(0, states[idx[hi]].t - e.t)])
        }
        out["events"] = events
        if script == .read { for (what, from, to) in [("open", 0.0, 8.0), ("switch", 8, 16), ("back", 16, 22), ("jump", 22, 27), ("stop", 30, 35)] {
            let m = Moment.at(from), want = Picture(CGContext.crop(pages.image(m.page), y: m.y)), wantNear = Picture(want.image.cropping(to: focusRect)!)
            let truth = original(what) {
                let half = Yuv.image(pages.i420(m), width: W, height: H), l = read(want), n = read(wantNear)
                return Original(lines: l, near: n, best: readable(l, read(Picture(half))), bestNear: readable(n, read(Picture(half.cropping(to: focusRect)!))))
            }
            let lines = truth.lines, linesNear = truth.near, best = truth.best, bestNear = truth.bestNear
            var idx = states.indices.filter { states[$0].t >= from && states[$0].t < to }
            let before = states.lastIndex { $0.t < from }
            if let before { idx.insert(before, at: 0) }
            var seen: [Int: Double] = [:], look: [Int: Picture] = [:]
            func pic(_ k: Int) -> Picture { if let p = look[k] { return p }; let p = Picture(picture(states[idx[k]])); look[k] = p; return p }
            func reads(_ k: Int) -> Double { if let r = seen[k] { return r }; let r = readable(lines, read(pic(k))); seen[k] = r; return r }
            func first(_ ok: (Int) -> Bool) -> Any { // it only gets better between two changes: halve
                guard !idx.isEmpty, ok(idx.count - 1) else { return NSNull() }
                var lo = 0, hi = idx.count - 1
                while lo < hi { let m = (lo + hi) / 2; if ok(m) { hi = m } else { lo = m + 1 } }
                return (max(0, states[idx[hi]].t - from) * 1000).rounded() / 1000
            }
            var near: [Int: Double] = [:]
            func readsNear(_ k: Int) -> Double { if let r = near[k] { return r }; let r = readable(linesNear, read(Picture(pic(k).image.cropping(to: focusRect)!))); near[k] = r; return r }
            func ssimNear(_ k: Int) -> Double { ssim(wantNear, Picture(pic(k).image.cropping(to: focusRect)!)) }
            let end = idx.count - 1
            out[what] = ["read": first { reads($0) >= 0.9 * best }, "clear": first { ssim(want, pic($0)) >= 0.95 && reads($0) >= 0.9 * best },
                         "best": (best * 1000).rounded() / 1000, "near_read": first { readsNear($0) >= 0.9 * bestNear }, "near_clear": first { ssimNear($0) >= 0.95 && readsNear($0) >= 0.9 * bestNear }, "end_reads": idx.isEmpty ? 0 : (reads(end) * 1000).rounded() / 1000, "end_ssim": idx.isEmpty ? 0 : (ssim(want, pic(end)) * 1000).rounded() / 1000] as [String: Any]
            if let shots, !idx.isEmpty {
                if let two = idx.last(where: { states[$0].t < from + 2 }) { save(picture(states[two]), "\(shots)/\(name).\(what).2s.png") }
                save(pic(end).image, "\(shots)/\(name).\(what).end.png")
            }
        } }
        // While it moves: how old what is seen is.
        let from = Moment.moving.lowerBound, to = Moment.moving.upperBound
        var ages: [Double] = [], k = 0, last = -1.0
        let updates = states.filter { $0.t >= from && $0.t < to && $0.content >= from }.count
        for t in stride(from: from + 0.05, to: to, by: 0.05) { while k < states.count, states[k].t <= t { last = states[k].content; k += 1 }; ages.append(t - max(last, from)) }
        ages.sort()
        out["scroll"] = ["age_p50": (ages[ages.count / 2] * 1000).rounded(), "age_p95": (ages[ages.count * 95 / 100] * 1000).rounded(), "updates_per_s": Double(updates) / (to - from)]
        print(String(decoding: try! JSONSerialization.data(withJSONObject: out, options: [.sortedKeys]), as: UTF8.self))
    }
}

extension CGContext {
    static func crop(_ i: CGImage, y: Int) -> CGImage { i.cropping(to: CGRect(x: 0, y: y, width: W, height: H))! }
}
