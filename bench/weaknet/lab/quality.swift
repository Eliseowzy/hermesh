import CoreGraphics
import Foundation
import ImageIO
import Vision

/// A picture as grey pixels, for SSIM, and as an image, for reading its text.
struct Picture {
    let image: CGImage
    let grey: [UInt8]
    var width: Int { image.width }
    var height: Int { image.height }

    init(_ image: CGImage) {
        self.image = image
        var g = [UInt8](repeating: 0, count: image.width * image.height)
        g.withUnsafeMutableBytes { p in
            let c = CGContext(data: p.baseAddress, width: image.width, height: image.height, bitsPerComponent: 8, bytesPerRow: image.width, space: CGColorSpaceCreateDeviceGray(), bitmapInfo: CGImageAlphaInfo.none.rawValue)!
            c.draw(image, in: CGRect(x: 0, y: 0, width: image.width, height: image.height))
        }
        grey = g
    }

    init?(path: String) {
        guard let s = CGImageSourceCreateWithURL(URL(fileURLWithPath: path) as CFURL, nil), let i = CGImageSourceCreateImageAtIndex(s, 0, nil) else { return nil }
        self.init(i)
    }
}

/// SSIM over the 8x8 blocks that have something in them: flat background would hide what text looks like. In the original, or in what
/// is seen: what was there before and is still seen counts too.
func ssim(_ a: Picture, _ b: Picture) -> Double {
    let w = a.width, h = a.height, c1 = 6.5025, c2 = 58.5225
    var sum = 0.0, n = 0.0
    a.grey.withUnsafeBufferPointer { pa in b.grey.withUnsafeBufferPointer { pb in
        for by in stride(from: 0, to: h - 7, by: 8) { for bx in stride(from: 0, to: w - 7, by: 8) {
            var ma = 0, mb = 0, aa = 0, bb = 0, ab = 0
            for y in by ..< by + 8 { for x in bx ..< bx + 8 { let u = Int(pa[y * w + x]), v = Int(pb[y * w + x]); ma += u; mb += v; aa += u * u; bb += v * v; ab += u * v } }
            let ua = Double(ma) / 64, ub = Double(mb) / 64, va = Double(aa) / 64 - ua * ua, vb = Double(bb) / 64 - ub * ub
            guard va > 20 || vb > 100 else { continue }
            sum += (2 * ua * ub + c1) * (2 * (Double(ab) / 64 - ua * ub) + c2) / ((ua * ua + ub * ub + c1) * (va + vb + c2)); n += 1
        } }
    } }
    return n == 0 ? 1 : sum / n
}

struct Line: Codable { var text: String, box: CGRect }
func read(_ p: Picture) -> [Line] {
    let r = VNRecognizeTextRequest()
    r.recognitionLevel = .accurate
    r.usesCPUOnly = true // several at once, and the same each time
    r.usesLanguageCorrection = false // what is there, not what it guesses
    r.recognitionLanguages = ["zh-Hans", "en-US"]
    try? VNImageRequestHandler(cgImage: p.image).perform([r])
    return (r.results ?? []).compactMap { o in o.topCandidates(1).first.map { Line(text: $0.string.filter { !$0.isWhitespace }, box: o.boundingBox) } }
}

/// How much of the original's text can be read in the other picture, 0 to 1: line by line, by edit distance.
func readable(_ want: [Line], _ got: [Line]) -> Double {
    var right = 0.0, all = 0.0
    for l in want {
        let near = got.filter { abs($0.box.midY - l.box.midY) < l.box.height * 0.6 && $0.box.maxX > l.box.minX && $0.box.minX < l.box.maxX }.sorted { $0.box.minX < $1.box.minX }
        let a = Array(l.text), b = Array(near.map(\.text).joined())
        var row = Array(0 ... b.count)
        for i in 0 ..< a.count { var d = row[0]; row[0] = i + 1; for j in 0 ..< b.count { let t = row[j + 1]; row[j + 1] = min(t + 1, row[j] + 1, d + (a[i] == b[j] ? 0 : 1)); d = t } }
        all += Double(a.count); right += max(0, Double(a.count - row[b.count]))
    }
    return all == 0 ? 1 : right / all
}
