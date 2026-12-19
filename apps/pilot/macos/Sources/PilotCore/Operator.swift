import Foundation
import CoreGraphics

/// One screenshot plus the display it came from. Model coordinates are 0-1000 on both axes.
public struct Shot: Sendable, Equatable {
    public let jpeg: Data
    /// Display bounds in global Quartz points (top-left origin), as used by CGEvent.
    public let frame: CGRect
    /// Active display captured in this frame, when known.
    public let displayID: CGDirectDisplayID?
    /// Monotonic timestamp binding proposed actions to the frame the model saw.
    public let capturedAt: ContinuousClock.Instant
    /// Compact grayscale sample below the menu bar, used to detect visual progress.
    public let fingerprint: [UInt8]
    public init(jpeg: Data, frame: CGRect, displayID: CGDirectDisplayID? = nil,
                capturedAt: ContinuousClock.Instant = .now, fingerprint: [UInt8] = []) {
        self.jpeg = jpeg
        self.frame = frame
        self.displayID = displayID
        self.capturedAt = capturedAt
        self.fingerprint = fingerprint
    }
    public func point(_ x: Int, _ y: Int) -> CGPoint {
        CGPoint(x: frame.minX + frame.width * Double(x) / 1000, y: frame.minY + frame.height * Double(y) / 1000)
    }
    /// Default scroll target when the model omits coordinates: the content center of the frontmost
    /// window on this display, falling back to the display center below any top toolbar.
    public static func defaultScrollPoint(windowRect: CGRect?, displayFrame: CGRect) -> CGPoint {
        if let windowRect {
            let visible = windowRect.intersection(displayFrame)
            if !visible.isNull && visible.width >= 80 && visible.height >= 80 {
                return CGPoint(x: visible.midX, y: visible.minY + visible.height * 0.55)
            }
        }
        return CGPoint(x: displayFrame.minX + displayFrame.width * 0.5, y: displayFrame.minY + displayFrame.height * 0.55)
    }
    /// Compares two non-empty grayscale fingerprints with tolerance for compression jitter and cursor movement.
    public static func fingerprintsMatch(_ lhs: [UInt8], _ rhs: [UInt8],
                                         pixelTolerance: Int = 12, maxChangedFraction: Double = 0.003) -> Bool {
        guard !lhs.isEmpty, lhs.count == rhs.count else { return false }
        let limit = Int(Double(lhs.count) * maxChangedFraction)
        var changed = 0
        for i in lhs.indices {
            if abs(Int(lhs[i]) - Int(rhs[i])) > pixelTolerance {
                changed += 1
                if changed > limit { return false }
            }
        }
        return true
    }
    public func visuallyUnchanged(from previous: Shot) -> Bool {
        Self.fingerprintsMatch(fingerprint, previous.fingerprint)
    }
}

/// Resource domain touched by an action, used for conflict checking against physical input.
public enum InputScope: Sendable, Equatable {
    case pointer
    case mouseButton
    case keyboard
    case drawing
    case passive
}

/// The model's vocabulary. Parsing is strict about shape and range, never about intent.
public enum ComputerAction: Equatable {
    public enum Button: String, Equatable, Sendable { case left, right }
    case click(x: Int, y: Int, button: Button, count: Int)
    case move(x: Int, y: Int)
    case drag(fromX: Int, fromY: Int, toX: Int, toY: Int)
    case type(String, enter: Bool)
    case key(KeyCombo)
    case scroll(x: Int?, y: Int?, dx: Int, dy: Int)
    case openApp(String)
    case wait(Int)
    case ask(String)
    case finish(message: String, title: String?, items: [String])

    public struct Invalid: Error, Equatable { public let reason: String }

    public init(_ call: Call) throws {
        let a = call.arguments
        func text(_ key: String, limit: Int = 4000) throws -> String {
            guard let value = a[key] as? String, !value.isEmpty, value.count <= limit else {
                throw Invalid(reason: "\(key) must be a non-empty string of at most \(limit) characters")
            }
            return value
        }
        func optionalText(_ key: String) -> String? {
            (a[key] as? String).flatMap { $0.isEmpty ? nil : String($0.prefix(200)) }
        }
        func int(_ key: String, _ range: ClosedRange<Int>, default value: Int) throws -> Int {
            guard let raw = a[key] else { return value }
            guard let number = raw as? NSNumber, range.contains(number.intValue) else {
                throw Invalid(reason: "\(key) must be an integer in \(range.lowerBound)...\(range.upperBound)")
            }
            return number.intValue
        }
        switch call.name {
        case "click":
            let (x, y) = try Self.coordinate(a["coordinate"])
            let button = Button(rawValue: a["button"] as? String ?? "left") ?? .left
            self = .click(x: x, y: y, button: button, count: try int("count", 1...3, default: 1))
        case "move":
            let (x, y) = try Self.coordinate(a["coordinate"])
            self = .move(x: x, y: y)
        case "drag":
            let (fx, fy) = try Self.coordinate(a["from"])
            let (tx, ty) = try Self.coordinate(a["to"])
            self = .drag(fromX: fx, fromY: fy, toX: tx, toY: ty)
        case "type":
            self = .type(try text("text"), enter: a["press_enter"] as? Bool ?? false)
        case "press_key":
            self = .key(try KeyCombo(try text("key", limit: 40)))
        case "hotkey":
            guard let keys = a["keys"] as? [String], (1...5).contains(keys.count) else {
                throw Invalid(reason: "keys must be an array of 1 to 5 key names")
            }
            self = .key(try KeyCombo(keys.joined(separator: "+")))
        case "scroll":
            let point = a["coordinate"] == nil ? nil : try Self.coordinate(a["coordinate"])
            let amount = try int("amount", 1...10, default: 3) * 120
            switch a["direction"] as? String {
            case "up": self = .scroll(x: point?.0, y: point?.1, dx: 0, dy: amount)
            case "down": self = .scroll(x: point?.0, y: point?.1, dx: 0, dy: -amount)
            case "left": self = .scroll(x: point?.0, y: point?.1, dx: amount, dy: 0)
            case "right": self = .scroll(x: point?.0, y: point?.1, dx: -amount, dy: 0)
            default: throw Invalid(reason: "direction must be up, down, left or right")
            }
        case "open_app": self = .openApp(try text("name", limit: 80))
        case "wait": self = .wait(try int("seconds", 1...10, default: 1))
        case "ask_user": self = .ask(try text("question", limit: 1000))
        case "finish_task":
            let items = (a["items"] as? [Any] ?? []).compactMap { $0 as? String }.filter { !$0.isEmpty }
            self = .finish(message: try text("message", limit: 8000), title: optionalText("title"),
                           items: items.prefix(12).map { String($0.prefix(300)) })
        default: throw Invalid(reason: "unknown tool \(call.name)")
        }
    }

    /// Accepts [x, y] as numbers or as a "[x, y]" string, which some Qwen models emit.
    static func coordinate(_ raw: Any?) throws -> (Int, Int) {
        var value = raw
        if let text = raw as? String { value = try? JSONSerialization.jsonObject(with: Data(text.utf8)) }
        guard let pair = value as? [Any], pair.count == 2,
              let x = (pair[0] as? NSNumber)?.intValue, let y = (pair[1] as? NSNumber)?.intValue,
              (0...1000).contains(x), (0...1000).contains(y) else {
            throw Invalid(reason: "coordinate must be [x, y] with both values in 0...1000")
        }
        return (x, y)
    }

    public var scope: InputScope {
        switch self {
        case .move: .pointer
        case .click, .drag, .scroll: .mouseButton
        case .type, .key: .keyboard
        case .finish: .drawing
        case .openApp, .wait, .ask: .passive
        }
    }

    public var changesScreen: Bool {
        switch self {
        case .ask, .finish: false
        default: true
        }
    }
}

public struct KeyCombo: Equatable, Sendable {
    public enum Key: Equatable, Sendable {
        case code(UInt16)
        case character(Character)
    }
    public let flags: CGEventFlags
    public let key: Key

    static let named: [String: UInt16] = [
        "return": 36, "enter": 36, "tab": 48, "space": 49, "delete": 51, "backspace": 51, "escape": 53, "esc": 53,
        "forwarddelete": 117, "home": 115, "end": 119, "pageup": 116, "pagedown": 121,
        "left": 123, "right": 124, "down": 125, "up": 126,
        "f1": 122, "f2": 120, "f3": 99, "f4": 118, "f5": 96, "f6": 97, "f7": 98, "f8": 100,
        "f9": 101, "f10": 109, "f11": 103, "f12": 111,
    ]
    static let aliases: [String: String] = [
        "回车": "return", "↩": "return", "⏎": "return", "退格": "delete", "空格": "space", "⎋": "escape",
        "arrowleft": "left", "arrowright": "right", "arrowup": "up", "arrowdown": "down",
        "page_up": "pageup", "page_down": "pagedown", "del": "forwarddelete",
    ]
    static let modifiers: [String: CGEventFlags] = [
        "cmd": .maskCommand, "command": .maskCommand, "⌘": .maskCommand, "meta": .maskCommand, "super": .maskCommand,
        "shift": .maskShift, "⇧": .maskShift,
        "opt": .maskAlternate, "option": .maskAlternate, "alt": .maskAlternate, "⌥": .maskAlternate,
        "ctrl": .maskControl, "control": .maskControl, "⌃": .maskControl,
    ]

    public init(flags: CGEventFlags, key: Key) {
        self.flags = flags
        self.key = key
    }

    public init(_ spec: String) throws {
        let tokens = spec.lowercased().split(whereSeparator: { $0 == "+" || $0 == " " }).map(String.init)
        guard !tokens.isEmpty else { throw ComputerAction.Invalid(reason: "empty key") }
        var flags = CGEventFlags()
        var key: Key?
        for token in tokens {
            if let flag = Self.modifiers[token] { flags.insert(flag); continue }
            guard key == nil else { throw ComputerAction.Invalid(reason: "only one non-modifier key is allowed: \(spec)") }
            let name = Self.aliases[token] ?? token
            if let code = Self.named[name] { key = .code(code) }
            else if name.count == 1, let c = name.first { key = .character(c) }
            else { throw ComputerAction.Invalid(reason: "unknown key \(token)") }
        }
        guard let key else { throw ComputerAction.Invalid(reason: "a non-modifier key is required: \(spec)") }
        self.flags = flags
        self.key = key
    }

    /// Shortcuts that quit apps, force quit or log out. They take control away from the user.
    public var forbidden: Bool {
        let cmd = flags.contains(.maskCommand)
        switch key {
        case .character("q"): return cmd
        case .code(53): return cmd && flags.contains(.maskAlternate)
        default: return false
        }
    }

    static let ansi: [Character: UInt16] = [
        "a": 0, "s": 1, "d": 2, "f": 3, "h": 4, "g": 5, "z": 6, "x": 7, "c": 8, "v": 9, "b": 11, "q": 12, "w": 13,
        "e": 14, "r": 15, "y": 16, "t": 17, "1": 18, "2": 19, "3": 20, "4": 21, "6": 22, "5": 23, "=": 24, "9": 25,
        "7": 26, "-": 27, "8": 28, "0": 29, "]": 30, "o": 31, "u": 32, "[": 33, "i": 34, "p": 35, "l": 37, "j": 38,
        "'": 39, "k": 40, ";": 41, "\\": 42, ",": 43, "/": 44, "n": 45, "m": 46, ".": 47, "`": 50,
    ]
    public static func ansiCode(_ c: Character) -> UInt16? { ansi[c] }
}

/// Hard floor: things the assistant never does, however capable the model becomes.
public enum Floor {
    public static let blockedApps: Set<String> = [
        "com.apple.Terminal", "com.googlecode.iterm2", "com.apple.systempreferences",
        "com.apple.keychainaccess", "com.apple.Passwords",
    ]
}
