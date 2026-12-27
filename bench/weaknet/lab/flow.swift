import Foundation

/// The product's own sender (apps/screen/macos: Parts.swift) on the test's clock: flow <pictures> flow|flow-text <script>
///
/// "-text": with the page's words (Words.swift), which are taken to need a tenth of a second to be read from the app.
/// As lab/pull.swift, but that a message is written as the product sends it, after its length (4); 0: nothing to send.
@main struct Flow {
    static func main() {
        setvbuf(stdout, nil, _IOFBF, 1 << 20)
        let pages = Pages(CommandLine.arguments[1])
        pages.warm()
        let parts = Parts(width: W, height: H)
        parts.view = CGRect(x: 0, y: Double(focusTop) / Double(H), width: 1024.0 / Double(W), height: 600.0 / Double(H))
        let text = CommandLine.arguments[2] == "flow-text"; var offered = false
        var seen = Moment(y: -1), screen = Planes(W, H), at: UInt64 = 0
        while let line = readLine() {
            let ask = line.split(separator: " "), now = UInt64(ask[2])!, m = Moment.at(Double(now) / 1e6)
            if m != seen { seen = m; screen = Planes(Yuv.buffer(pages.i420(m), width: W, height: H)); at = now; offered = false }
            if text, !offered, now - at > 100_000, parts.wantsWords(Double(ask[1])!), m.y == 0, m.sprites.isEmpty, let j = try? Data(contentsOf: URL(fileURLWithPath: "\(pages.dir)/\(m.page).json")), let o = try? JSONSerialization.jsonObject(with: j) as? [String: [[Any]]], let runs = o["t"] {
                offered = true
                func n(_ x: Any) -> Double { (x as? NSNumber)?.doubleValue ?? 0 }
                let words = runs.map { Words.Word(text: ($0[8] as? String ?? "").replacingOccurrences(of: "\n", with: " "), box: CGRect(x: n($0[0]), y: n($0[1]), width: n($0[2]), height: n($0[3]))) }
                if let b = Words.body(words, display: CGSize(width: 1728, height: 1080), screen) { parts.offer(words: b, at: at) }
            }
            let d = parts.next(screen, at: at, now: now, bps: Double(ask[1])!) ?? Data()
            var n = UInt32(d.count).bigEndian; let h = Data(bytes: &n, count: 4) + d
            h.withUnsafeBytes { _ = fwrite($0.baseAddress, 1, $0.count, stdout) }; fflush(stdout)
        }
    }
}
