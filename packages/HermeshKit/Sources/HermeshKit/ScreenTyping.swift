import CoreText
import Foundation

/// Where the letters typed went, as a machine reports it (Caret.swift in
/// apps/screen/macos). All in the picture's pixels.
public struct ScreenCaret: Decodable, Sendable {
    public var number: UInt32
    public var ok: Bool
    public var typed: UInt64
    public var x, y, height, right: Double
    public var font: String
    public var size, cell: Double
    public var behind, ink: [UInt8]
    /// When the machine saw it (µs since 1970, its clock).
    public var at: UInt64 = 0

    private enum CodingKeys: String, CodingKey { case number, ok, typed, x, y, height, right, font, size, cell, behind, ink }

    /// The message's, or nil when it is of another kind (ScreenCanvas).
    public init?(message: Data) {
        guard message.first == UInt8(ascii: "c"), message.count > 13, let c = try? JSONDecoder().decode(ScreenCaret.self, from: message.dropFirst(13)) else { return nil }
        self = c
        at = message.dropFirst().prefix(8).reduce(0) { $0 << 8 | UInt64($1) }
    }
}

/// ScreenTyping decides which letters a viewer shows by itself, where the
/// machine is going to have them, until its picture has them too.
///
/// Only after the machine said that a letter went in: what is typed into a
/// password's field, or where nothing appears, is never shown. Anything but
/// letters (a key, a click, a paste) ends it until it was said again.
public struct ScreenTyping {
    public struct Letter: Equatable {
        public var text: String
        public var x, width: Double
        public var number: UInt32
        /// The machine has it: when it was seen there, and typed there.
        var seen: UInt64?, typed: UInt64 = 0
        var since: TimeInterval
    }

    /// What is to be shown, from left to right.
    public private(set) var letters: [Letter] = []
    /// What they go on from: the line's place, font and colours.
    public private(set) var caret: ScreenCaret?
    /// Typed, and not known to be in the text yet, nor shown.
    private var waiting: [(text: String, number: UInt32)] = []
    private var ended: UInt32 = 0 // what was typed up to here is over

    public init() {}

    /// Text was sent.
    public mutating func typed(_ text: String, number: UInt32, now: TimeInterval) {
        guard text.count <= 8, !text.contains(where: \.isNewline), text != "\t" else { end(number); return }
        if caret == nil { waiting.append((text, number)) } else { add(text, number, now) }
    }

    /// Something else was, or the session ended.
    public mutating func end(_ number: UInt32) {
        letters = []; caret = nil; waiting = []; ended = number
    }

    public mutating func take(_ c: ScreenCaret, now: TimeInterval) {
        guard c.number > ended else { return }
        guard c.ok, font(c) != nil, c.ink.count == 3, c.behind.count == 3 else {
            // What was typed since may go on from a later one: it is not shown, nor forgotten.
            let later = letters.filter { $0.number > c.number }.map { ($0.text, $0.number) } + waiting.filter { $0.number > c.number }
            end(c.number)
            waiting = later
            return
        }
        if let last = letters.last(where: { $0.number <= c.number }), abs(last.x + last.width - c.x) > 0.25 * c.height || abs((caret?.y ?? c.y) - c.y) > 2 {
            letters.removeAll { $0.number <= c.number } // it is elsewhere
        }
        for i in letters.indices where letters[i].number <= c.number && letters[i].seen == nil { letters[i].seen = c.at; letters[i].typed = c.typed; letters[i].since = now }
        let next = letters.filter { $0.number > c.number }.map { ($0.text, $0.number, $0.since) } + waiting.filter { $0.number > c.number }.map { ($0.text, $0.number, now) }
        letters.removeAll { $0.number > c.number }
        waiting = []
        caret = c
        var x = c.x
        for (text, number, since) in next { place(text, number, since, &x) }
    }

    private mutating func add(_ text: String, _ number: UInt32, _ now: TimeInterval) {
        var x = letters.last.map { $0.x + $0.width } ?? caret!.x
        place(text, number, now, &x)
    }

    private mutating func place(_ text: String, _ number: UInt32, _ since: TimeInterval, _ x: inout Double) {
        guard let c = caret else { return }
        let w = width(text, c)
        if x + w > c.right { end(number); return } // the next line, and where that begins is not known
        letters.append(Letter(text: text, x: x, width: w, number: number, since: since))
        x += w
    }

    /// The picture changed, or time passed: times is when each of its parts was so.
    /// Returns whether what is to be shown did.
    public mutating func seen(_ time: (_ x: Double, _ y: Double) -> UInt64, now: TimeInterval) -> Bool {
        guard let c = caret, !letters.isEmpty else { return false }
        let before = letters.count
        letters.removeAll { l in
            guard let seen = l.seen else { return false }
            let t = time(l.x + l.width / 2, c.y + c.height / 2)
            // The app can have drawn it a moment before it said so.
            return t + 20_000 >= seen || t >= l.typed && now - l.since > 1
        }
        // Nothing was heard of it for long: it may not have gone in at all.
        if letters.contains(where: { $0.seen == nil && now - $0.since > 6 }) { end(letters.last!.number) }
        return letters.count != before
    }

    /// The font the machine named, or the one a terminal's letters are nearest to; nil when this device has none like it.
    public func font(_ c: ScreenCaret) -> CTFont? {
        if c.font.isEmpty { return c.cell > 0 ? CTFontCreateWithName("Menlo-Regular" as CFString, c.cell / 0.602, nil) : nil }
        if c.font.hasPrefix(".") { return CTFontCreateUIFontForLanguage(c.font.contains("Mono") ? .userFixedPitch : .system, c.size, nil) }
        let f = CTFontCreateWithName(c.font as CFString, c.size, nil)
        return CTFontCopyPostScriptName(f) as String == c.font ? f : nil
    }

    func width(_ text: String, _ c: ScreenCaret) -> Double {
        if c.cell > 0 { return text.reduce(0) { $0 + ($1.unicodeScalars.first!.value > 0x2E7F ? 2 : 1) * c.cell } }
        guard let f = font(c) else { return 0 }
        return CTLineGetTypographicBounds(CTLineCreateWithAttributedString(NSAttributedString(string: text, attributes: [NSAttributedString.Key(kCTFontAttributeName as String): f])), nil, nil, nil)
    }
}
