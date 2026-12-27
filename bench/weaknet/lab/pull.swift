import Compression
import CoreMedia
import Foundation
import VideoToolbox

/// The candidates: a sender that makes the next message only when the network has room for one, from the screen as it is then.
///
///     pull <pictures> <scheme> <script>
///
/// A scheme is a codec, h264 or av1, and what is done with it. Alone: whole pictures, coarser first and then finer. "-focus": a part
/// at a time, each readable as it comes, what the phone is zoomed in on first; and what the viewer has kept is shown again. "-text":
/// that, and a page's words and boxes ahead of its picture. "-focus-ahead": when there is nothing else to send, the window or tab that will
/// come next, for the viewer to keep; "-ahead3": two others before it, as the computer cannot know which it will be.
///
/// stdin: "next <bits a second> <µs since the start>" each time there is room; the clock is the caller's. stdout: kind (1),
/// length (4), payload; kind 0 with nothing in it when there is nothing to send. v: a whole picture, H.264; p: some parts of one; k: a new AV1 picture; a: the next one; f: some parts
/// of a page to keep, from an encoder of their own, and which page.
/// A picture's payload: the parts of the decoder's
/// picture (r, s: of the kept page) that are as on the screen (4), when that was on screen (8), the bytes.
func brotli(_ d: Data) -> Data {
    var o = Data(count: d.count + 1024)
    let n = o.withUnsafeMutableBytes { o in d.withUnsafeBytes { compression_encode_buffer(o.bindMemory(to: UInt8.self).baseAddress!, o.count, $0.bindMemory(to: UInt8.self).baseAddress!, d.count, nil, COMPRESSION_BROTLI) } }
    return o.prefix(n)
}

func copyPart(_ i: Int, from: [UInt8], to: inout [UInt8]) {
    let p = parts[i]
    from.withUnsafeBufferPointer { s in to.withUnsafeMutableBufferPointer { d in
        for y in p.y ..< p.y + p.h { memcpy(d.baseAddress! + y * W + p.x, s.baseAddress! + y * W + p.x, p.w) }
        for c in 0 ..< 2 { for y in p.y / 2 ..< (p.y + p.h) / 2 { let o = W * H + c * W * H / 4 + y * W / 2 + p.x / 2; memcpy(d.baseAddress! + o, s.baseAddress! + o, p.w / 2) } }
    } }
}
func samePart(_ i: Int, _ x: [UInt8], _ y: [UInt8]) -> Bool {
    let p = parts[i]
    return x.withUnsafeBufferPointer { x in y.withUnsafeBufferPointer { y in (p.y ..< p.y + p.h).allSatisfy { memcmp(x.baseAddress! + $0 * W + p.x, y.baseAddress! + $0 * W + p.x, p.w) == 0 } } }
}
/// Whether b is mostly a moved up or down: at least half of the rows that have something in them are found shifted alike.
func scrolled(_ a: [UInt8], _ b: [UInt8]) -> Bool {
    func rows(_ p: [UInt8]) -> [UInt64] {
        p.withUnsafeBufferPointer { p in (0 ..< H).map { r in
            var h: UInt64 = 1469598103934665603, flat = true; let f = p[r * W]
            for x in stride(from: 0, to: W, by: 3) { let v = p[r * W + x]; if v != f { flat = false }; h = (h ^ UInt64(v)) &* 1099511628211 }
            return flat ? 0 : h } }
    }
    let ra = rows(a), rb = rows(b); let full = rb.filter { $0 != 0 }.count
    guard full > 0 else { return false }
    for dy in -500 ... 500 where dy != 0 {
        var n = 0
        for r in max(0, -dy) ..< min(H, H - dy) where rb[r] != 0 && rb[r] == ra[r + dy] { n += 1 }
        if n * 2 > full { return true }
    }
    return false
}

@main struct Pull {
    static func main() {
        setvbuf(stdout, nil, _IOFBF, 1 << 20)
        let pages = Pages(CommandLine.arguments[1]), ahead = CommandLine.arguments[2].contains("-ahead"), mode = CommandLine.arguments[2].components(separatedBy: "-ahead")[0]
        pages.warm()
        func out(_ kind: String, _ d: Data) {
            var n = UInt32(d.count).bigEndian; var h = Data(kind.utf8); h.append(Data(bytes: &n, count: 4)); h.append(d)
            h.withUnsafeBytes { _ = fwrite($0.baseAddress, 1, $0.count, stdout) }; fflush(stdout)
        }
        let words = mode.hasSuffix("-text"), focused = words || mode.hasSuffix("-focus"), whole = !focused
        let order = focused ? parts.indices.sorted { (focus.contains($0) ? 0 : 1, $0) < (focus.contains($1) ? 0 : 1, $1) } : Array(parts.indices)
        let h264 = mode.hasPrefix("h264") ? H264() : nil, back = H264Decoder(), enc = h264 == nil ? av1enc_new(Int32(W), Int32(H), 8) : nil, dec = av1dec_new()!
        // The quality ladder, each codec on its own scale, the same to look at (lab/calibrate.swift): just readable first where the
        // network is slow, then sharp; sharp at once where it is not.
        let steps = h264 != nil ? H264.steps : [45, 36, 24]
        var recon = [UInt8](repeating: 128, count: W * H * 3 / 2) // what the viewer's decoder holds
        var held = [[UInt8]?](repeating: nil, count: parts.count) // the screen each part of what the viewer sees is from
        var stream = held // and each part of what its decoder holds: not the same after a kept page is shown again
        var level = [Int](repeating: 999, count: parts.count) // the quality each part has: lower is better
        var kept: [(content: [UInt8], held: [[UInt8]?], level: [Int], id: UInt8)] = [] // the pages the viewer keeps, the last 8
        var seen = Moment(y: -1), seenAt: UInt64 = 0, cur: [UInt8] = [], ids: UInt8 = 0, savedAs: Moment?, bigAt: UInt64 = 0, big = false // whether the last message was for such a change
        // What to fetch ahead: the screen as it will be, but for what cannot be known: title bars, which change as a window comes in
        // front, tabs, and the cursor. A hidden window can be captured by itself; a tab never shown cannot, so for realweb it is the best case.
        struct Hidden { var page: [UInt8], known: [Int], held: [[UInt8]?], level: [Int], id: UInt8 }
        var hidden: [Hidden] = [], picture = [UInt8](repeating: 128, count: W * H * 3 / 2)
        let aheadH264 = ahead ? H264() : nil, aheadBack = H264Decoder()
        if ahead, let e = Moment.events.first(where: { ["window", "tab"].contains($0.name) }) {
            let no = script == .realdesk ? [0, 1, 2, 3, 5, 7, 16] : [0, 1]
            var all = [pages.i420(Moment.at(e.until - 0.3))]
            if CommandLine.arguments[2].hasSuffix("-ahead3") { all = ["doc", "ui1"].map { pages.i420(Moment(page: $0)) } + all }
            hidden = all.enumerated().map { Hidden(page: $1, known: order.filter { !no.contains($0) }, held: held, level: level, id: UInt8(100 + $0)) }
        }
        while let line = readLine() {
            let ask = line.split(separator: " "), bw = Double(ask[1])!, at = UInt64(ask[2])!
            let m = Moment.at(Double(at) / 1e6)
            var moved = false
            func head(_ has: [[UInt8]?]) -> Data {
                var mask = parts.indices.reduce(UInt32(0)) { has[$1] != nil && samePart($1, has[$1]!, cur) ? $0 | 1 << UInt32($1) : $0 }.bigEndian, t = seenAt.bigEndian
                return Data(bytes: &mask, count: 4) + Data(bytes: &t, count: 8)
            }
            if m != seen {
                let new = pages.i420(m), changed = cur.isEmpty ? 0 : parts.indices.filter { !samePart($0, cur, new) }.count
                // It moves (scrolled, or much of it changed twice within half a second, or in two messages running where they are slow): all of it at once, or the viewer sees it torn.
                moved = changed >= 4 && (bigAt > 0 && (at - bigAt < 500_000 || big) || scrolled(cur, new))
                if focused, changed >= parts.count / 2, !moved, savedAs != seen { // another page: keep this one, as far as it came
                    let id = kept.first { $0.content == cur }?.id ?? ids % 8
                    if id == ids % 8 { ids += 1 }
                    kept.removeAll { $0.id == id }; kept.append((cur, held, level, id))
                    out("s", head(held) + Data([id])); savedAs = seen; continue
                }
                if changed >= 4 { bigAt = at }
                big = changed >= 4
                seen = m; seenAt = at; cur = new
                // A page seen before, or most of it: a real one never comes back quite the same. What differs is sent after it.
                func same(_ h: [[UInt8]?]) -> Int { parts.indices.filter { h[$0] != nil && samePart($0, h[$0]!, cur) }.count }
                if let k = kept.max(by: { same($0.held) < same($1.held) }), same(k.held) >= max(parts.count / 2, same(held) + 4) {
                    held = k.held; level = k.level
                    out("r", head(held) + Data([k.id])); continue
                }
            }
            if m == seen, seenAt != at { big = false }
            let ladder = bw < 1_500_000 ? steps : Array(steps.dropFirst())
            // A message is a fraction of a second, so what comes next does not wait long.
            let coarse = bw < 600_000 ? 2 : bw < 3_000_000 ? 6 : parts.count, finer = bw < 3_000_000 ? coarse / 2 : coarse
            let stale = order.filter { b in held[b] == nil || !samePart(b, held[b]!, cur) }
            for b in stale { level[b] = 999 }
            // What is looked at comes first, to its sharpest; then the rest.
            let near = order.filter { focused && focus.contains($0) }, first = near.isEmpty || near.allSatisfy({ level[$0] <= ladder.last! }) ? order : near
            let low = first.map { level[$0] }.max()!
            if words, !moved, m.y == 0, m.sprites.isEmpty, textFor != m, stale.count >= parts.count / 2, let j = try? Data(contentsOf: URL(fileURLWithPath: "\(pages.dir)/\(m.page).json")) {
                textFor = m; out("w", head(stream) + brotli(j)); continue
            }
            guard let next = ladder.first(where: { $0 < low }) else {
                // Nothing to send, nor for half a second (or it is in the way of the next letter): a part of what may come. It goes once it has been shown.
                guard at - seenAt > 500_000, let h = hidden.indices.first(where: { h in hidden[h].known.contains { hidden[h].level[$0] > steps.last! } }), !hidden.contains(where: { $0.page == cur }) else { out("0", Data()); continue }
                let worst = hidden[h].known.map { hidden[h].level[$0] }.max()!, q = steps.first { $0 < worst }!, some = Array(hidden[h].known.filter { hidden[h].level[$0] == worst }.prefix(1))
                if hidden[h].level.allSatisfy({ $0 == 999 }) { picture = [UInt8](repeating: 128, count: picture.count) }
                for b in some { copyPart(b, from: hidden[h].page, to: &picture); hidden[h].held[b] = hidden[h].page; hidden[h].level[b] = q }
                let body = aheadH264!.encode(picture, qp: q); if let y = aheadBack.decode(body) { picture = y }
                kept.removeAll { $0.id == hidden[h].id }; kept.append((hidden[h].page, hidden[h].held, hidden[h].level, hidden[h].id))
                var mask = hidden[h].known.reduce(UInt32(0)) { hidden[h].held[$1] == nil ? $0 : $0 | 1 << UInt32($1) }.bigEndian
                out("f", Data(bytes: &mask, count: 4) + Data(count: 8) + Data([hidden[h].id]) + body); continue
            }
            var target = moved ? stale : Array(first.filter { level[$0] == low }.prefix(low == 999 ? coarse : finer))
            if whole { target = order }
            // AV1 has its tools for screens only in a picture of its own: a new page starts as one, what is looked at first. The rest is
            // left empty in it, and the viewer goes on showing there what it had.
            let fresh = h264 == nil && !moved && stale.count >= parts.count / 2 && near.allSatisfy { level[$0] == 999 }
            if fresh { target = whole ? order : near; stream = stream.map { _ in nil } }
            for b in target { level[b] = next; held[b] = cur; stream[b] = cur }
            var src = fresh ? [UInt8](repeating: 128, count: recon.count) : recon
            for b in target { copyPart(b, from: cur, to: &src) }
            var body = Data()
            if let h264 { body = h264.encode(src, qp: next); if focused, let y = back.decode(body) { recon = y } else { recon = src } } else {
                var p: UnsafePointer<UInt8>?
                let n = src.withUnsafeMutableBufferPointer { s in av1enc_encode(enc, s.baseAddress!, s.baseAddress! + W * H, s.baseAddress! + W * H * 5 / 4, Int32(fresh ? (bw < 1_500_000 ? 52 : 40) : next), fresh ? 1 : 0, &p) }
                body = Data(bytes: p!, count: max(n, 0))
                _ = av1dec_decode(dec, p!, n, &recon, Int32(W), Int32(H))
            }
            out(h264 != nil ? (focused ? "p" : "v") : fresh ? "k" : "a", head(stream) + body)
        }
    }
    nonisolated(unsafe) static var textFor: Moment?
}
