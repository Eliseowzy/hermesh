import Foundation

/// Makes a script of the lab from a recording: index <raw recording> <marks> <file with the start> <pictures>/<script> <script>
///
/// Writes <script>.rec, the pictures that differ from the one before (µs since the start, length, LZFSE'd BGRA), and <script>.json: for
/// each thing done, the place on the screen that it changed, and when that had come to look as it stays until the next thing is done.
struct Mark: Decodable { var name: String, at: Double, box: [Double]? }
struct Entry: Codable { var name: String, t: Double, until: Double, x: Int, y: Int, w: Int, h: Int }
struct Scene: Codable { var end: Double, moving: [Double], events: [Entry] }

@main struct Index {
    static func main() throws {
        let a = CommandLine.arguments, raw = try Data(contentsOf: URL(fileURLWithPath: a[1]), options: .alwaysMapped)
        let t0 = Double(try String(contentsOfFile: a[3], encoding: .utf8).trimmingCharacters(in: .whitespacesAndNewlines))!
        let marks = try String(contentsOfFile: a[2], encoding: .utf8).split(separator: "\n").map { try JSONDecoder().decode(Mark.self, from: Data($0.utf8)) }
        func num(_ i: Int, _ n: Int) -> UInt64 { raw[i ..< i + n].reduce(0) { $0 << 8 | UInt64($1) } }
        var at: [Double] = [], where_: [Range<Int>] = [], i = 0
        while i + 12 <= raw.count { let n = Int(num(i + 8, 4)); at.append(Double(num(i, 8)) / 1e6 - t0); where_.append(i + 12 ..< i + 12 + n); i += 12 + n }
        func pixels(_ k: Int) -> [UInt32] { let d = try! (raw.subdata(in: where_[k]) as NSData).decompressed(using: .lzfse) as Data; return d.withUnsafeBytes { Array($0.bindMemory(to: UInt32.self)) } }
        func differs(_ p: UInt32, _ q: UInt32) -> Bool { p != q && (0 ..< 3).contains { abs(Int(p >> ($0 * 8) & 255) - Int(q >> ($0 * 8) & 255)) > 24 } }
        /// Where two pictures differ, and in how many pixels.
        func change(_ p: [UInt32], _ q: [UInt32], in r: (x: Int, y: Int, w: Int, h: Int)) -> (n: Int, x0: Int, y0: Int, x1: Int, y1: Int) {
            var c = (n: 0, x0: W, y0: H, x1: 0, y1: 0)
            p.withUnsafeBufferPointer { p in q.withUnsafeBufferPointer { q in for y in r.y ..< r.y + r.h { for x in r.x ..< r.x + r.w where differs(p[y * W + x], q[y * W + x]) { c.n += 1; c.x0 = min(c.x0, x); c.x1 = max(c.x1, x); c.y0 = min(c.y0, y); c.y1 = max(c.y1, y) } } } }
            return c
        }
        let all = (x: 0, y: 0, w: W, h: H), end = marks.last { $0.name == "end" }!.at - t0
        // The pictures of the script: the last before the start, and each that differs.
        var out = Data(), kept: [(t: Double, k: Int)] = [], last: [UInt32] = []
        for k in at.indices where at[k] < end && (k + 1 == at.count || at[k + 1] > 0) {
            let p = pixels(k); if p == last { continue }
            last = p; kept.append((max(0, at[k]), k))
            var t = UInt64(max(0, at[k]) * 1e6).bigEndian, n = UInt32(where_[k].count).bigEndian
            out.append(Data(bytes: &t, count: 8)); out.append(Data(bytes: &n, count: 4)); out.append(raw.subdata(in: where_[k]))
        }
        try out.write(to: URL(fileURLWithPath: a[4] + ".rec"))
        func shown(_ t: Double) -> Int { (kept.last { $0.t < t } ?? kept[0]).k }
        // A point on the display (1512 x 982) in the picture.
        func place(_ b: [Double]) -> (x: Int, y: Int, w: Int, h: Int) { let s = 1200.0 / 982, x = Int(b[0] * s + (1920 - 1512 * s) / 2), y = Int(b[1] * s); return (x, y, min(W - x, Int(b[2] * s)), min(H - y, Int(b[3] * s))) }
        var events: [Entry] = [], moving = [0.0, 0.0], letters: [Int: Int] = [:]
        for (i, m) in marks.enumerated() {
            let t = m.at - t0, next = i + 1 < marks.count ? marks[i + 1].at - t0 : end
            if m.name == "moving" { moving = [t, next]; continue }
            if m.name == "end" || m.name == "space" { continue }
            let key = m.name == "key", until = key ? marks[i...].first { !["key", "space"].contains($0.name) }!.at - t0 : next
            let region = m.box.map(place) ?? all
            // What it looks like when done: a letter just before the next one; anything else just before the next thing.
            let after = pixels(shown(key ? next : until)), before = m.name == "open" ? [] : pixels(shown(t))
            var c = m.name == "open" ? (n: W * H, x0: 0, y0: 0, x1: W - 1, y1: H - 1) : change(before, after, in: region)
            if m.name == "dropped" || m.name == "log end" || m.name == "scrolled" { c = change(pixels(shown(moving[0])), after, in: all) }
            guard c.n > 5 else { print("nothing changed:", m.name, t); continue }
            if key { letters[events.count] = c.x0 }
            if key { c.x1 -= 4 } // the caret after it, when no other letter comes
            // When the place last changed by more than a blinking caret.
            let r = (x: c.x0, y: c.y0, w: c.x1 - c.x0 + 1, h: c.y1 - c.y0 + 1)
            var done = t
            if m.name != "open" { for (j, f) in kept.enumerated().reversed() where f.t >= t && f.t < (key ? next : until) { if change(pixels(f.k), after, in: r).n > (key ? 5 : 300) { done = j + 1 < kept.count ? kept[j + 1].t : f.t; break }; done = f.t } }
            events.append(Entry(name: m.name, t: done, until: until, x: r.x, y: r.y, w: r.w, h: r.h))
        }
        // A letter's place ends where the next one's begins, on the same line.
        for (e, _) in letters { if let n = letters[e + 1], n > events[e].x { events[e].w = min(events[e].w, n - events[e].x) } }
        // What is changed all over is judged where the phone looks, and as a whole.
        var both: [Entry] = []
        for e in events {
            let i = CGRect(x: e.x, y: e.y, width: e.w, height: e.h).intersection(focusRect), big = !focusRect.contains(CGRect(x: e.x, y: e.y, width: e.w, height: e.h))
            var near = e; if !i.isNull { near.x = Int(i.minX); near.y = Int(i.minY); near.w = Int(i.width); near.h = Int(i.height) } else { near.w = 0 }
            if near.w > 7, near.h > 7 { both.append(near) }
            if big { var whole = e; whole.name += ", all"; both.append(whole) }
        }
        let e = JSONEncoder(); e.outputFormatting = [.prettyPrinted, .sortedKeys]
        try e.encode(Scene(end: end, moving: moving, events: both)).write(to: URL(fileURLWithPath: a[4] + ".json"))
        print(kept.count, "pictures of", at.count); for x in both { print(String(format: "%@ %.2f-%.2f  %d,%d %dx%d", x.name, x.t, x.until, x.x, x.y, x.w, x.h)) }
    }
}
