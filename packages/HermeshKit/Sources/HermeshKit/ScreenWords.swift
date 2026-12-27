import Compression
import CoreGraphics
import CoreText
import Foundation
import ImageIO

/// A page as the viewer draws it by itself, until the picture of it comes:
/// the whole screen, tiny, and its words over that, sharp. Written by
/// Words.swift in apps/screen/macos, which says how it is laid out.
enum ScreenWords {
    static func draw(_ body: Data, width: Int, height: Int, in c: CGContext) -> Bool {
        let b = [UInt8](body)
        func n(_ at: Int, _ bytes: Int) -> Int { (0 ..< bytes).reduce(0) { $0 << 8 | Int(b[at + $1]) } }
        guard b.count > 8 else { return false }
        let packed = n(0, 4), size = n(4, 4)
        guard packed > 0, 8 + packed <= b.count, size > 0, size < 1 << 22 else { return false }
        var raw = [UInt8](repeating: 0, count: size)
        guard b.withUnsafeBufferPointer({ compression_decode_buffer(&raw, size, $0.baseAddress! + 8, packed, nil, COMPRESSION_ZLIB) }) == size else { return false }

        let all = CGRect(x: 0, y: 0, width: width, height: height)
        guard let s = CGImageSourceCreateWithData(Data(b[(8 + packed)...]) as CFData, nil), let small = CGImageSourceCreateImageAtIndex(s, 0, nil) else { return false }
        c.interpolationQuality = .high
        c.draw(small, in: all)
        var i = 0
        func next() -> Int { defer { i += 2 }; return Int(raw[i]) << 8 | Int(raw[i + 1]) }
        while i + 16 <= raw.count {
            let x = next(), y = next(), w = next(), h = next(), long = next()
            let colours = raw[i ..< i + 6].map { CGFloat($0) / 255 }
            i += 6
            guard i + long <= raw.count else { return false }
            let text = String(decoding: raw[i ..< i + long], as: UTF8.self)
            i += long
            let box = CGRect(x: x, y: height - y - h, width: w, height: h) // from the bottom, as CoreGraphics has it
            c.setFillColor(red: colours[0], green: colours[1], blue: colours[2], alpha: 1)
            c.fill(box)
            c.saveGState()
            c.clip(to: box)
            write(text, in: box, CGColor(srgbRed: colours[3], green: colours[4], blue: colours[5], alpha: 1), c)
            c.restoreGState()
        }
        return true
    }

    private static func write(_ text: String, in box: CGRect, _ colour: CGColor, _ c: CGContext) {
        func set(_ size: CGFloat) -> NSAttributedString {
            NSAttributedString(string: text, attributes: [NSAttributedString.Key(kCTFontAttributeName as String): CTFontCreateUIFontForLanguage(.system, size, nil)!,
                                                          NSAttributedString.Key(kCTForegroundColorAttributeName as String): colour])
        }
        // One line, as wide as it is there: the font is another.
        let size = min(box.height * 0.78, 96), line = CTLineCreateWithAttributedString(set(size)), wide = CTLineGetTypographicBounds(line, nil, nil, nil)
        if wide < box.width * 1.7 || box.height < 30 {
            c.saveGState()
            c.translateBy(x: box.minX, y: box.minY + box.height * 0.24)
            c.scaleBy(x: wide > 0 ? min(1.15, box.width / wide) : 1, y: 1)
            c.textPosition = .zero
            CTLineDraw(line, c)
            c.restoreGState()
            return
        }
        // A paragraph: the largest size it fits in.
        var fits = CGFloat(8)
        for s in stride(from: CGFloat(10), through: 60, by: 2) {
            let need = CTFramesetterSuggestFrameSizeWithConstraints(CTFramesetterCreateWithAttributedString(set(s)), CFRange(), nil, CGSize(width: box.width, height: .greatestFiniteMagnitude), nil)
            if need.height > box.height { break }
            fits = s
        }
        CTFrameDraw(CTFramesetterCreateFrame(CTFramesetterCreateWithAttributedString(set(fits)), CFRange(), CGPath(rect: box, transform: nil), nil), c)
    }
}
