import Foundation

/// What each codec needs for the same look: bytes, reading and SSIM of whole pages at each quality, coming from another page; av1-key as a picture of its own, where AV1 has its tools for screens.
///
///     calibrate <pictures>
@main struct Calibrate {
    static func main() {
        let pages = Pages(CommandLine.arguments[1]), dec = av1dec_new()!
        let before = pages.i420(Moment(page: "code2"))
        for page in ["code1", "doc", "ui1", "desk", "site"] {
            let m = Moment(page: page, sprites: page == "desk" ? [Sprite(name: "win", x: 20, y: 40)] : []), src = pages.i420(m), want = Picture(Yuv.image(src, width: W, height: H)), lines = read(want)
            func line(_ codec: String, _ q: Int, _ n: Int, _ y: [UInt8]) {
                let p = Picture(Yuv.image(y, width: W, height: H))
                print(String(format: "%@ %@ q%d %d KB reads %.3f ssim %.3f", page, codec, q, n / 1024, readable(lines, read(p)), ssim(want, p)))
            }
            for q in [44, 41, 38, 35, 32, 28, 24] {
                let e = H264(), d = H264Decoder(); _ = d.decode(e.encode(before, qp: 28))
                let b = e.encode(src, qp: q); if let y = d.decode(b) { line("h264", q, b.count, y) }
            }
            for (name, key) in [("av1", false), ("av1-key", true)] { for q in key ? [63, 60, 55, 50, 45, 38, 30] : [55, 50, 45, 40, 32, 24] {
                let e = av1enc_new(Int32(W), Int32(H), 8); var y = [UInt8](repeating: 128, count: W * H * 3 / 2), n = 0
                for (s, qp, k) in [(before, 30, false), (src, q, key)] {
                    var p: UnsafePointer<UInt8>?, s = s
                    n = Int(s.withUnsafeMutableBufferPointer { s in av1enc_encode(e, s.baseAddress!, s.baseAddress! + W * H, s.baseAddress! + W * H * 5 / 4, Int32(qp), k ? 1 : 0, &p) })
                    _ = av1dec_decode(dec, p!, n, &y, Int32(W), Int32(H))
                }
                line(name, q, n, y)
            } }
        }
    }
}
