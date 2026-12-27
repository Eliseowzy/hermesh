import AppKit
import ApplicationServices
import Carbon.HIToolbox
import Foundation

/// Caret tells a viewer where the letters it typed went, so that it can show
/// the next ones by itself, before the picture of them has come
/// (ScreenTyping.swift in HermeshKit).
///
/// It says so only of what it saw: as many characters went in as were
/// typed, at the end of a line, in a field that shows them. In a password's
/// field, or where nothing appears (sudo), the viewer draws nothing.
final class Caret {
    /// All in the picture's pixels. Sent as message c (Parts) with this as JSON.
    struct Report: Encodable {
        var number: UInt32 // the last input that is in the text
        var ok = false // what is typed next goes on from here
        var typed: UInt64 = 0 // when that input was posted, µs since 1970
        var x = 0.0, y = 0.0, height = 0.0 // after the last letter
        var right = 0.0 // the field ends here
        var font = "", size = 0.0 // the font's name; empty when the app does not say
        var cell = 0.0 // the width every letter has, where all are alike
        var behind: [UInt8] = [], ink: [UInt8] = []
    }

    private let queue = DispatchQueue(label: "hermesh.screen.caret", qos: .userInitiated)
    private let report: (Report, CGRect) -> Void // and where the letters before it are, in points

    // On queue. The text's length before what was typed since, and how much each input added.
    private var base: Int?
    private var seen: (base: Int, number: UInt32)? // what the base would be, going by one letter
    private var moves = 0
    private var typed: [(number: UInt32, upTo: Int, at: UInt64)] = []
    private var until = Date.distantPast, polling = false, said: UInt32 = 0

    init(report: @escaping (Report, CGRect) -> Void) { self.report = report; moved() }

    /// Text was posted.
    func typed(_ text: String, number: UInt32) {
        let at = Stamps.now()
        queue.async { [self] in
            typed.append((number, (typed.last?.upTo ?? 0) + text.utf16.count, at))
            follow()
        }
    }

    /// Something else was: the caret may be anywhere.
    func moved() {
        queue.async { [self] in
            base = nil; seen = nil; typed = []; moves += 1
            start(moves, tries: 5)
        }
    }

    /// Finds where typing starts from. An app asked for the first time may not answer in time.
    private func start(_ move: Int, tries: Int) {
        queue.asyncAfter(deadline: .now() + 0.1) { [self] in
            guard move == moves, base == nil, typed.isEmpty else { return }
            base = place()?.at
            if base == nil, tries > 1 { start(move, tries: tries - 1) }
        }
    }

    private func follow() {
        until = Date(timeIntervalSinceNow: base == nil ? 0.15 : 0.6)
        if !polling { polling = true; look() }
    }

    private func look() {
        guard let last = typed.last else { polling = false; return }
        let p = place()
        if let p, base == nil { // typed before that was known: two letters in a row that agree tell it
            let b = p.at - last.upTo
            if let seen, seen.base == b, seen.number != last.number { base = b } else if b >= 0, b >= seen?.base ?? 0 { seen = seen?.base == b ? seen : (b, last.number) }
        }
        if let p, let base, let t = typed.last(where: { $0.upTo == p.at - base }) {
            if t.number != said { said = t.number; tell(p, t.number, t.at) }
            if t.number == last.number { self.base = p.at; typed = []; polling = false; return }
        }
        if p == nil || Date() > until {
            // Not as typed, or not to be known. A new start is from what is there now.
            if base != nil || p == nil { said = last.number; report(Report(number: last.number), .zero) }
            base = p?.at; seen = nil; typed = []; polling = false
            return
        }
        queue.asyncAfter(deadline: .now() + 0.015) { [self] in look() }
    }

    /// The caret in the field that has the keyboard: how many characters are before it, when it
    /// stands after a letter at the end of a line.
    private func place() -> (field: AXUIElement, at: Int)? {
        guard !IsSecureEventInputEnabled() else { return nil }
        let system = AXUIElementCreateSystemWide()
        AXUIElementSetMessagingTimeout(system, 0.1)
        guard let f = AX.get(system, kAXFocusedUIElementAttribute), CFGetTypeID(f) == AXUIElementGetTypeID() else { return nil }
        let field = f as! AXUIElement
        AXUIElementSetMessagingTimeout(field, 0.1)
        guard AX.get(field, kAXSubroleAttribute) as? String != kAXSecureTextFieldSubrole, let r = AX.range(AX.get(field, kAXSelectedTextRangeAttribute)), r.length == 0 else { return nil }
        return (field, r.location)
    }

    private static func range(_ at: Int, _ n: Int) -> AXValue { var r = CFRange(location: at, length: n); return AXValueCreate(.cfRange, &r)! }

    private func tell(_ p: (field: AXUIElement, at: Int), _ number: UInt32, _ at: UInt64) {
        var o = Report(number: number, typed: at), before = CGRect.zero
        defer { report(o, before) }
        func string(_ i: Int, _ n: Int) -> String { AX.ask(p.field, kAXStringForRangeParameterizedAttribute, Self.range(i, n)) as? String ?? "" }
        func box(_ i: Int) -> CGRect? { AX.rect(AX.ask(p.field, kAXBoundsForRangeParameterizedAttribute, Self.range(i, 1))) }
        guard p.at > 0, string(p.at, 1).allSatisfy(\.isWhitespace), let letter = box(p.at - 1), letter.width > 0, letter.height > 4 else { return }
        // An app that says no font: a terminal, if the letters before are as wide as each other, or twice that (Chinese; as ScreenTyping has it).
        let line = (1 ... 6).compactMap { i in p.at - i >= 0 ? box(p.at - i).map { (at: p.at - i, box: $0) } : nil }.filter { abs($0.box.midY - letter.midY) < 2 && $0.box.width > 0 }
        before = line.reduce(letter) { $0.union($1.box) }
        func cell(_ at: Int, _ b: CGRect) -> Double { b.width / (string(at, 1).unicodeScalars.first.map { $0.value > 0x2E7F } == true ? 2 : 1) }
        if let a = AX.ask(p.field, kAXAttributedStringForRangeParameterizedAttribute, Self.range(p.at - 1, 1)) as? NSAttributedString, a.length > 0,
           let font = a.attribute(NSAttributedString.Key("AXFont"), at: 0, effectiveRange: nil) as? [String: Any], let name = font["AXFontName"] as? String, let size = font["AXFontSize"] as? Double {
            o.font = name; o.size = size
        } else if line.count >= 3, case let one = cell(p.at - 1, letter), line.allSatisfy({ abs(cell($0.at, $0.box) - one) < 0.01 }) {
            o.cell = one
        } else { return }
        o.x = letter.maxX; o.y = letter.minY; o.height = letter.height
        o.right = AX.rect(AX.get(p.field, "AXFrame")).map { Double($0.maxX) } ?? .greatestFiniteMagnitude
        o.ok = true
    }
}
