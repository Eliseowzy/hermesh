import AppKit
import ApplicationServices
import Compression
import CoreGraphics
import Foundation
import ImageIO

/// The words on the screen, for a viewer to read before the picture of them
/// has come (Parts, message w): a page's words with their places are a
/// kilobyte or two, its picture twenty times that.
///
/// They are asked of the app in front through the accessibility interface,
/// which hermeshd's owner allowed for the keyboard and mouse. A password's
/// field is not read.
enum Words {
    struct Word { var text: String, box: CGRect } // in points, from the display's top left

    /// What is asked of an app has to be answered soon, or is of no use.
    private static let within: TimeInterval = 0.4

    /// The words of the window in front. Any thread but the main one: an app may take its time.
    static func front() -> [Word] {
        guard let app = NSWorkspace.shared.frontmostApplication else { return [] }
        let e = AXUIElementCreateApplication(app.processIdentifier)
        AXUIElementSetMessagingTimeout(e, Float(within))
        guard let w = AX.get(e, kAXFocusedWindowAttribute), CFGetTypeID(w) == AXUIElementGetTypeID() else { return [] }
        let window = w as! AXUIElement
        guard let f = AX.rect(AX.get(window, "AXFrame")) else { return [] }
        var out: [Word] = []
        walk(window, in: f, until: Date(timeIntervalSinceNow: within), &out)
        return out
    }

    private static func walk(_ e: AXUIElement, in window: CGRect, until end: Date, _ out: inout [Word]) {
        guard Date() < end, out.count < 2000 else { return }
        var v: CFArray?
        guard AXUIElementCopyMultipleAttributeValues(e, [kAXRoleAttribute, "AXFrame", kAXValueAttribute, kAXChildrenAttribute, kAXSubroleAttribute] as CFArray, [], &v) == .success,
              let a = v as? [AnyObject], a.count == 5 else { return }
        let role = a[0] as? String ?? "", f = AX.rect(a[1])
        if a[4] as? String == kAXSecureTextFieldSubrole { return }
        if let f, f.width > 0, f.height > 0, !f.intersects(window) { return }
        if role == kAXTextAreaRole { let l = lines(e, until: end); if !l.isEmpty { out += l; return } }
        if [kAXStaticTextRole, kAXTextFieldRole, kAXComboBoxRole].contains(role), let s = a[2] as? String, !s.isEmpty, let f {
            out.append(Word(text: s, box: f))
            return
        }
        for k in a[3] as? [AXUIElement] ?? [] { walk(k, in: window, until: end, &out) }
    }

    /// The lines of a text field that are on the screen.
    private static func lines(_ e: AXUIElement, until end: Date) -> [Word] {
        guard let r = AX.range(AX.get(e, kAXVisibleCharacterRangeAttribute)), r.length > 0 else { return [] }
        var out: [Word] = [], at = r.location
        while at < r.location + r.length, Date() < end {
            guard let n = AX.ask(e, kAXLineForIndexParameterizedAttribute, at as CFNumber), let lr = AX.ask(e, kAXRangeForLineParameterizedAttribute, n), let l = AX.range(lr), l.location + l.length > at else { break }
            if let s = AX.ask(e, kAXStringForRangeParameterizedAttribute, lr) as? String, let b = AX.rect(AX.ask(e, kAXBoundsForRangeParameterizedAttribute, lr)), !s.allSatisfy(\.isWhitespace) {
                out.append(Word(text: s.trimmingCharacters(in: .newlines), box: b))
            }
            at = l.location + l.length
        }
        return out
    }

    /// The message's body: how long the words are, packed (4) and not (4), the words, then the
    /// whole screen, tiny, as a JPEG. Of each word: x, y, width, height in the picture, the length
    /// of its text (2 each), the colours behind it and of it (3 each), its text.
    static func body(_ words: [Word], display: CGSize, _ screen: Planes) -> Data? {
        let kx = Double(screen.w) / display.width, ky = Double(screen.h) / display.height
        var raw = Data()
        func put(_ v: Int) { raw.append(contentsOf: [UInt8(v >> 8 & 255), UInt8(v & 255)]) }
        for w in words {
            let b = CGRect(x: w.box.minX * kx, y: w.box.minY * ky, width: w.box.width * kx, height: w.box.height * ky).intersection(CGRect(x: 0, y: 0, width: screen.w, height: screen.h)).integral
            let text = Data(w.text.utf8.prefix(4000))
            guard !b.isNull, b.width > 3, b.height > 5, let c = screen.colours(b) else { continue }
            put(Int(b.minX)); put(Int(b.minY)); put(Int(b.width)); put(Int(b.height)); put(text.count)
            raw.append(contentsOf: c.behind + c.ink); raw.append(text)
        }
        guard !raw.isEmpty, let small = screen.tiny() else { return nil }
        var packed = [UInt8](repeating: 0, count: raw.count + 1024)
        let n = raw.withUnsafeBytes { compression_encode_buffer(&packed, packed.count, $0.bindMemory(to: UInt8.self).baseAddress!, raw.count, nil, COMPRESSION_ZLIB) }
        guard n > 0 else { return nil }
        var o = Data()
        for v in [n, raw.count] { for s in stride(from: 24, through: 0, by: -8) { o.append(UInt8(v >> s & 255)) } }
        return o + packed[..<n] + small
    }
}

/// Asking apps through the accessibility interface.
enum AX {
    static func get(_ e: AXUIElement, _ k: String) -> AnyObject? { var v: AnyObject?; return AXUIElementCopyAttributeValue(e, k as CFString, &v) == .success ? v : nil }
    static func ask(_ e: AXUIElement, _ k: String, _ p: AnyObject) -> AnyObject? { var v: AnyObject?; return AXUIElementCopyParameterizedAttributeValue(e, k as CFString, p, &v) == .success ? v : nil }
    static func rect(_ v: AnyObject?) -> CGRect? {
        guard let v, CFGetTypeID(v) == AXValueGetTypeID() else { return nil }
        var r = CGRect.zero
        return AXValueGetValue(v as! AXValue, .cgRect, &r) ? r : nil
    }
    static func range(_ v: AnyObject?) -> CFRange? {
        guard let v, CFGetTypeID(v) == AXValueGetTypeID() else { return nil }
        var r = CFRange()
        return AXValueGetValue(v as! AXValue, .cfRange, &r) ? r : nil
    }
}

extension Planes {
    /// The colour behind the words in a place, and theirs: the one most of it has, and the one furthest from that.
    func colours(_ b: CGRect) -> (behind: [UInt8], ink: [UInt8])? {
        var count = [Int](repeating: 0, count: 256), where_ = [Int](repeating: 0, count: 256)
        for r in stride(from: Int(b.minY), to: min(h, Int(b.maxY)), by: 1) { for x in stride(from: Int(b.minX), to: min(w, Int(b.maxX)), by: 1) { let l = Int(y[r * w + x]); count[l] += 1; where_[l] = r * w + x } }
        guard let back = count.indices.max(by: { count[$0] < count[$1] }), count[back] > 0 else { return nil }
        let total = count.reduce(0, +), least = max(1, total / 200) // not a lone pixel
        guard let ink = count.indices.filter({ count[$0] >= least }).max(by: { abs($0 - back) < abs($1 - back) }) else { return nil }
        return (rgb(where_[back]), rgb(where_[ink]))
    }

    private func rgb(_ at: Int) -> [UInt8] {
        let r = at / w, x = at % w, c = (h + r / 2) * w + x & ~1
        let l = 1.164 * (Double(y[at]) - 16), u = Double(y[c]) - 128, v = Double(y[c + 1]) - 128
        return [l + 1.793 * v, l - 0.213 * u - 0.533 * v, l + 2.112 * u].map { UInt8(max(0, min(255, $0))) }
    }

    /// The whole picture an eighth as wide and high, as a JPEG.
    func tiny() -> Data? {
        let k = 8, tw = w / k, th = h / k
        var p = [UInt8](repeating: 255, count: tw * th * 4)
        for r in 0 ..< th { for x in 0 ..< tw {
            var l = 0; for dy in stride(from: 0, to: k, by: 2) { for dx in stride(from: 0, to: k, by: 2) { l += Int(y[(r * k + dy) * w + x * k + dx]) } }
            let c = (h + (r * k + k / 2) / 2) * w + (x * k + k / 2) & ~1
            let light = 1.164 * (Double(l) / 16 - 16), u = Double(y[c]) - 128, v = Double(y[c + 1]) - 128
            for (i, q) in [light + 1.793 * v, light - 0.213 * u - 0.533 * v, light + 2.112 * u].enumerated() { p[(r * tw + x) * 4 + i] = UInt8(max(0, min(255, q))) }
        } }
        guard let image = CGContext(data: &p, width: tw, height: th, bitsPerComponent: 8, bytesPerRow: tw * 4, space: CGColorSpaceCreateDeviceRGB(), bitmapInfo: CGImageAlphaInfo.noneSkipLast.rawValue)?.makeImage() else { return nil }
        let out = NSMutableData()
        guard let d = CGImageDestinationCreateWithData(out, "public.jpeg" as CFString, 1, nil) else { return nil }
        CGImageDestinationAddImage(d, image, [kCGImageDestinationLossyCompressionQuality: 0.3] as CFDictionary)
        return CGImageDestinationFinalize(d) ? out as Data : nil
    }
}
