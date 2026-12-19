import AppKit
import Carbon
import PilotCore

/// Marks every synthetic event so takeover detection can tell Pilot's input from the user's.
let pilotEventTag: Int64 = 0x50494C4F

struct Refusal: Error { let reason: String }
struct DeferredAction: Error { let reason: String }

@MainActor protocol Hands: AnyObject {
    /// Executes one action and returns a short factual receipt for the model.
    func perform(_ action: ComputerAction, on shot: Shot) async throws -> String
    /// Releases any held keys, modifiers, or mouse buttons and restores parked pointer state.
    func releaseAll()
}

/// Real mouse and keyboard through CGEvent. Requires Accessibility permission.
@MainActor final class Desktop: Hands {
    private static let unacceleratedDeltaX = CGEventField(rawValue: 170)!
    private static let unacceleratedDeltaY = CGEventField(rawValue: 171)!

    var showPointer: ((CGPoint?) -> Void)?
    /// Optional conflict check invoked right before dispatching a click/drag after animation.
    var checkPointerValid: (() -> Bool)?
    let sharedPointer: SharedPointerState
    private let source: CGEventSource?
    private var heldButtons: [(CGMouseButton, CGPoint)] = []
    private var heldKeys: [CGKeyCode] = []
    private var heldModifiers: [(CGEventFlags, CGKeyCode)] = []
    private var systemCursorHidden = false

    init(sharedPointer: SharedPointerState = SharedPointerState()) {
        self.sharedPointer = sharedPointer
        let src = CGEventSource(stateID: .privateState)
        src?.userData = pilotEventTag
        self.source = src
    }

    static func currentSystemLocation() -> CGPoint {
        CGEvent(source: nil)?.location ?? .zero
    }

    /// Warps the system pointer without triggering macOS's default 250 ms post-warp suppression freeze.
    static func warpWithoutSuppression(to point: CGPoint, source: CGEventSource?) {
        let previous = source?.localEventsSuppressionInterval
        source?.localEventsSuppressionInterval = 0
        CGWarpMouseCursorPosition(point)
        if let previous { source?.localEventsSuppressionInterval = previous }
    }

    func hideSystemCursorIfNeeded() {
        guard !systemCursorHidden else { return }
        if CGDisplayHideCursor(CGMainDisplayID()) == .success {
            systemCursorHidden = true
        }
    }

    func showSystemCursorIfNeeded() {
        guard systemCursorHidden else { return }
        CGDisplayShowCursor(CGMainDisplayID())
        systemCursorHidden = false
    }

    /// Restores the visible system cursor to the user's parked location without post-warp freeze.
    func restoreCursor(to point: CGPoint) {
        showSystemCursorIfNeeded()
        Self.warpWithoutSuppression(to: point, source: source)
    }

    /// Restores the parked user cursor if Pilot owns it and no mouse button is currently held.
    func restoreParkedCursor() {
        showSystemCursorIfNeeded()
        if let parked = sharedPointer.releaseOwnership() {
            Self.warpWithoutSuppression(to: parked, source: source)
        }
    }

    /// Synchronously releases any Pilot-held mouse buttons, keys, and modifiers, then restores the cursor.
    func releaseAll() {
        if !heldButtons.isEmpty {
            let buttons = heldButtons.reversed()
            heldButtons.removeAll()
            sharedPointer.setHeldButtonCount(0)
            for (button, point) in buttons {
                let upType: CGEventType = button == .right ? .rightMouseUp : .leftMouseUp
                let event = CGEvent(mouseEventSource: source, mouseType: upType, mouseCursorPosition: point, mouseButton: button)
                postMouse(event, to: point)
            }
        }
        if !heldKeys.isEmpty {
            let keys = heldKeys.reversed()
            heldKeys.removeAll()
            for key in keys {
                let event = CGEvent(keyboardEventSource: source, virtualKey: key, keyDown: false)
                event?.flags = currentModifierFlags()
                post(event)
            }
        }
        if !heldModifiers.isEmpty {
            let mods = heldModifiers.reversed()
            heldModifiers.removeAll()
            var flags = mods.reduce(into: CGEventFlags()) { $0.insert($1.0) }
            for (flag, key) in mods {
                flags.remove(flag)
                let event = CGEvent(keyboardEventSource: source, virtualKey: key, keyDown: false)
                event?.flags = flags
                post(event)
            }
        }
        if let parked = sharedPointer.consumePendingRestore() {
            showSystemCursorIfNeeded()
            Self.warpWithoutSuppression(to: parked, source: source)
        } else if !sharedPointer.isOwnedByModel {
            showSystemCursorIfNeeded()
        }
    }

    private func currentModifierFlags() -> CGEventFlags {
        heldModifiers.reduce(into: CGEventFlags()) { $0.insert($1.0) }
    }

    func perform(_ action: ComputerAction, on shot: Shot) async throws -> String {
        guard AXIsProcessTrusted() else { throw Failure.permissions }
        try Task.checkCancellation()
        if let displayID = shot.displayID, action.scope == .mouseButton || action.scope == .pointer {
            guard Self.displayIsActive(displayID) else {
                throw DeferredAction(reason: "The display changed after this frame. Check the next picture.")
            }
        }
        switch action {
        case .click(let x, let y, let button, let count):
            let p = shot.point(x, y)
            try await mark(p, checkConflict: true)
            beginMouseOwnership()
            try await click(p, right: button == .right, count: count)
            return count > 1 ? "Clicked \(count) times." : "Clicked."
        case .move(let x, let y):
            let p = shot.point(x, y)
            try await mark(p, checkConflict: false)
            beginMouseOwnership()
            postMouseMove(to: p)
            return "Moved the pointer."
        case .drag(let fx, let fy, let tx, let ty):
            let (a, b) = (shot.point(fx, fy), shot.point(tx, ty))
            try await mark(a, checkConflict: true)
            beginMouseOwnership()
            try await drag(a, b)
            return "Dragged."
        case .type(let text, let enter):
            try guardSecureInput()
            try await type(text)
            if enter { try await press(KeyCombo(flags: [], key: .code(36))) }
            return enter ? "Typed the text and pressed Return." : "Typed the text."
        case .key(let combo):
            guard !combo.forbidden else { throw Refusal(reason: "This shortcut quits apps or logs out, which Pilot never does.") }
            try guardSecureInput()
            try await press(combo)
            return "Pressed the key."
        case .scroll(let x, let y, let dx, let dy):
            let target = if let x, let y {
                shot.point(x, y)
            } else {
                Shot.defaultScrollPoint(windowRect: Self.frontmostWindowBounds(), displayFrame: shot.frame)
            }
            beginMouseOwnership()
            postMouseMove(to: target)
            try await Task.sleep(for: .milliseconds(40))
            if checkPointerValid?() == false {
                throw DeferredAction(reason: "The user moved the pointer before scrolling. Check the next picture.")
            }
            post(CGEvent(scrollWheelEvent2Source: source, units: .pixel, wheelCount: 2, wheel1: Int32(dy), wheel2: Int32(dx), wheel3: 0))
            return "Scrolled."
        case .openApp(let name):
            return try await open(name)
        case .wait(let seconds):
            try await Task.sleep(for: .seconds(seconds))
            return "Waited \(seconds) s."
        case .ask, .finish:
            throw Failure.protocolError
        }
    }

    private static func frontmostWindowBounds() -> CGRect? {
        guard let front = NSWorkspace.shared.frontmostApplication?.processIdentifier,
              let infos = CGWindowListCopyWindowInfo([.optionOnScreenOnly, .excludeDesktopElements], kCGNullWindowID) as? [Object],
              let info = infos.first(where: { $0[kCGWindowOwnerPID as String] as? pid_t == front && $0[kCGWindowLayer as String] as? Int == 0 }),
              let dict = info[kCGWindowBounds as String] as? NSDictionary else {
            return nil
        }
        return CGRect(dictionaryRepresentation: dict)
    }

    private static func displayIsActive(_ id: CGDirectDisplayID) -> Bool {
        var count: UInt32 = 0
        guard CGGetActiveDisplayList(0, nil, &count) == .success, count > 0 else { return true }
        var ids = [CGDirectDisplayID](repeating: 0, count: Int(count))
        guard CGGetActiveDisplayList(count, &ids, &count) == .success else { return true }
        return ids.prefix(Int(count)).contains(id)
    }

    private func beginMouseOwnership() {
        let userLocation = Self.currentSystemLocation()
        sharedPointer.beginModelAction(currentSystemLocation: userLocation)
        hideSystemCursorIfNeeded()
    }

    private func post(_ event: CGEvent?) {
        guard let event else { return }
        event.setIntegerValueField(.eventSourceUserData, value: pilotEventTag)
        event.post(tap: .cghidEventTap)
    }

    /// Sets both standard and unaccelerated delta fields (matching Skydive's mouse synthesis)
    /// so macOS pointer acceleration does not distort synthetic movement.
    private func postMouse(_ event: CGEvent?, to point: CGPoint) {
        guard let event else { return }
        let prev = sharedPointer.lastModelPosition() ?? point
        let dx = Int64((point.x - prev.x).rounded())
        let dy = Int64((point.y - prev.y).rounded())
        event.setIntegerValueField(.mouseEventDeltaX, value: dx)
        event.setIntegerValueField(.mouseEventDeltaY, value: dy)
        event.setIntegerValueField(Self.unacceleratedDeltaX, value: dx)
        event.setIntegerValueField(Self.unacceleratedDeltaY, value: dy)
        sharedPointer.modelMoved(to: point)
        post(event)
    }

    private func postMouseMove(to point: CGPoint) {
        let event = CGEvent(mouseEventSource: source, mouseType: .mouseMoved, mouseCursorPosition: point, mouseButton: .left)
        postMouse(event, to: point)
    }

    private func mark(_ p: CGPoint, checkConflict: Bool) async throws {
        showPointer?(p)
        try await Task.sleep(for: .milliseconds(250))
        try Task.checkCancellation()
        if checkConflict, checkPointerValid?() == false {
            throw DeferredAction(reason: "The user moved the pointer after this frame. Check the next picture before acting.")
        }
    }

    private func click(_ p: CGPoint, right: Bool, count: Int) async throws {
        defer { releaseAll() }
        postMouseMove(to: p)
        try await Task.sleep(for: .milliseconds(40))
        if checkPointerValid?() == false {
            throw DeferredAction(reason: "The user moved the pointer after this frame. Check the next picture before clicking.")
        }
        let (down, up, button): (CGEventType, CGEventType, CGMouseButton) =
            right ? (.rightMouseDown, .rightMouseUp, .right) : (.leftMouseDown, .leftMouseUp, .left)
        for n in 1...count {
            try Task.checkCancellation()
            let downEvent = CGEvent(mouseEventSource: source, mouseType: down, mouseCursorPosition: p, mouseButton: button)
            downEvent?.setIntegerValueField(.mouseEventClickState, value: Int64(n))
            heldButtons.append((button, p))
            sharedPointer.setHeldButtonCount(heldButtons.count)
            postMouse(downEvent, to: p)
            try await Task.sleep(for: .milliseconds(60))

            let upEvent = CGEvent(mouseEventSource: source, mouseType: up, mouseCursorPosition: p, mouseButton: button)
            upEvent?.setIntegerValueField(.mouseEventClickState, value: Int64(n))
            if let idx = heldButtons.lastIndex(where: { $0.0 == button }) { heldButtons.remove(at: idx) }
            sharedPointer.setHeldButtonCount(heldButtons.count)
            postMouse(upEvent, to: p)
            try await Task.sleep(for: .milliseconds(40))
        }
    }

    private func drag(_ a: CGPoint, _ b: CGPoint) async throws {
        defer { releaseAll() }
        postMouseMove(to: a)
        heldButtons.append((.left, a))
        sharedPointer.setHeldButtonCount(heldButtons.count)
        postMouse(CGEvent(mouseEventSource: source, mouseType: .leftMouseDown, mouseCursorPosition: a, mouseButton: .left), to: a)
        for step in 1...12 {
            try await Task.sleep(for: .milliseconds(16))
            try Task.checkCancellation()
            let t = Double(step) / 12
            let p = CGPoint(x: a.x + (b.x - a.x) * t, y: a.y + (b.y - a.y) * t)
            if let idx = heldButtons.lastIndex(where: { $0.0 == .left }) { heldButtons[idx] = (.left, p) }
            postMouse(CGEvent(mouseEventSource: source, mouseType: .leftMouseDragged, mouseCursorPosition: p, mouseButton: .left), to: p)
        }
        if let idx = heldButtons.lastIndex(where: { $0.0 == .left }) { heldButtons.remove(at: idx) }
        sharedPointer.setHeldButtonCount(heldButtons.count)
        postMouse(CGEvent(mouseEventSource: source, mouseType: .leftMouseUp, mouseCursorPosition: b, mouseButton: .left), to: b)
    }

    private func type(_ text: String) async throws {
        for (index, line) in text.split(separator: "\n", omittingEmptySubsequences: false).enumerated() {
            if index > 0 { try await press(KeyCombo(flags: [], key: .code(36))) }
            var chunk = [UniChar]()
            for character in line {
                let units = Array(String(character).utf16)
                if chunk.count + units.count > 20 { try await unicode(chunk); chunk = [] }
                chunk += units
            }
            if !chunk.isEmpty { try await unicode(chunk) }
        }
    }

    private func unicode(_ units: [UniChar]) async throws {
        try Task.checkCancellation()
        for down in [true, false] {
            let event = CGEvent(keyboardEventSource: source, virtualKey: 0, keyDown: down)
            event?.flags = []
            units.withUnsafeBufferPointer { event?.keyboardSetUnicodeString(stringLength: units.count, unicodeString: $0.baseAddress) }
            post(event)
        }
        try await Task.sleep(for: .milliseconds(8))
    }

    private func press(_ combo: KeyCombo) async throws {
        let code: CGKeyCode
        switch combo.key {
        case .code(let value): code = value
        case .character(let c):
            guard let value = Self.layout()[c] ?? KeyCombo.ansiCode(c) else {
                guard combo.flags.isEmpty else { throw Refusal(reason: "No key on this keyboard produces \(c).") }
                return try await type(String(c))
            }
            code = value
        }
        defer { releaseAll() }
        let modifiers: [(CGEventFlags, CGKeyCode)] = [(.maskCommand, 55), (.maskShift, 56), (.maskAlternate, 58), (.maskControl, 59)]
            .filter { combo.flags.contains($0.0) }
        var flags = CGEventFlags()
        for (flag, key) in modifiers {
            try Task.checkCancellation()
            flags.insert(flag)
            heldModifiers.append((flag, key))
            let event = CGEvent(keyboardEventSource: source, virtualKey: key, keyDown: true)
            event?.flags = flags
            post(event)
        }
        try Task.checkCancellation()
        heldKeys.append(code)
        let downEvent = CGEvent(keyboardEventSource: source, virtualKey: code, keyDown: true)
        downEvent?.flags = flags
        post(downEvent)
        try await Task.sleep(for: .milliseconds(30))

        heldKeys.removeAll { $0 == code }
        let upEvent = CGEvent(keyboardEventSource: source, virtualKey: code, keyDown: false)
        upEvent?.flags = flags
        post(upEvent)
        try await Task.sleep(for: .milliseconds(30))

        for (flag, key) in modifiers.reversed() {
            flags.remove(flag)
            heldModifiers.removeAll { $0.1 == key }
            let event = CGEvent(keyboardEventSource: source, virtualKey: key, keyDown: false)
            event?.flags = flags
            post(event)
        }
    }

    /// Reverse map of the current keyboard layout, so shortcuts work on non-ANSI layouts.
    private static func layout() -> [Character: CGKeyCode] {
        guard let source = TISCopyCurrentKeyboardLayoutInputSource()?.takeRetainedValue(),
              let raw = TISGetInputSourceProperty(source, kTISPropertyUnicodeKeyLayoutData) else { return [:] }
        let data = Unmanaged<CFData>.fromOpaque(raw).takeUnretainedValue() as Data
        var map = [Character: CGKeyCode]()
        data.withUnsafeBytes { bytes in
            guard let layout = bytes.bindMemory(to: UCKeyboardLayout.self).baseAddress else { return }
            for code in 0..<128 {
                var dead: UInt32 = 0
                var length = 0
                var chars = [UniChar](repeating: 0, count: 4)
                let status = UCKeyTranslate(layout, UInt16(code), UInt16(kUCKeyActionDown), 0, UInt32(LMGetKbdType()),
                                            OptionBits(kUCKeyTranslateNoDeadKeysBit), &dead, 4, &length, &chars)
                guard status == noErr, length == 1, let c = String(utf16CodeUnits: chars, count: 1).lowercased().first,
                      map[c] == nil else { continue }
                map[c] = CGKeyCode(code)
            }
        }
        return map
    }

    /// Hard floor: never type into password fields or secure input.
    private func guardSecureInput() throws {
        let refusal = Refusal(reason: "The focused field is a password or secure input. Ask the user to enter it themselves.")
        if IsSecureEventInputEnabled() { throw refusal }
        let system = AXUIElementCreateSystemWide()
        AXUIElementSetMessagingTimeout(system, 0.25)
        var focused: CFTypeRef?
        guard AXUIElementCopyAttributeValue(system, kAXFocusedUIElementAttribute as CFString, &focused) == .success,
              let focused, CFGetTypeID(focused) == AXUIElementGetTypeID() else { return }
        var subrole: CFTypeRef?
        AXUIElementCopyAttributeValue(focused as! AXUIElement, kAXSubroleAttribute as CFString, &subrole)
        if subrole as? String == kAXSecureTextFieldSubrole { throw refusal }
    }

    static let aliases: [String: String] = [
        "chrome": "Google Chrome", "谷歌浏览器": "Google Chrome", "微信": "WeChat", "访达": "Finder",
        "备忘录": "Notes", "邮件": "Mail", "日历": "Calendar", "音乐": "Music", "照片": "Photos", "地图": "Maps",
    ]

    private func open(_ name: String) async throws -> String {
        let query = name.trimmingCharacters(in: .whitespaces).lowercased()
        var target: URL?
        if ["browser", "default browser", "浏览器", "默认浏览器"].contains(query) {
            target = NSWorkspace.shared.urlForApplication(toOpen: URL(string: "https://example.com")!)
        }
        let wanted = (Self.aliases[query] ?? name).lowercased()
        let home = FileManager.default.homeDirectoryForCurrentUser.path
        let apps = ["/Applications", "/Applications/Utilities", "/System/Applications", "/System/Applications/Utilities",
                    home + "/Applications", "/System/Library/CoreServices"]
            .flatMap { dir in ((try? FileManager.default.contentsOfDirectory(atPath: dir)) ?? [])
                .filter { $0.hasSuffix(".app") }.map { URL(fileURLWithPath: dir).appendingPathComponent($0) } }
        func names(_ url: URL) -> [String] {
            let info = Bundle(url: url)?.localizedInfoDictionary ?? [:]
            return [url.deletingPathExtension().lastPathComponent, info["CFBundleDisplayName"] as? String, info["CFBundleName"] as? String]
                .compactMap { $0?.lowercased() }
        }
        if target == nil { target = apps.first { names($0).contains(wanted) } }
        if target == nil { target = apps.first { names($0).contains { $0.contains(wanted) } } }
        guard let url = target else {
            let close = apps.map { $0.deletingPathExtension().lastPathComponent }
                .filter { $0.lowercased().contains(query.prefix(3)) }.prefix(8)
            return "No app named \(name). Similar installed apps: \(close.joined(separator: ", "))."
        }
        if let id = Bundle(url: url)?.bundleIdentifier, Floor.blockedApps.contains(id) {
            throw Refusal(reason: "Pilot does not open \(url.deletingPathExtension().lastPathComponent).")
        }
        let config = NSWorkspace.OpenConfiguration()
        config.activates = true
        let app = try await NSWorkspace.shared.openApplication(at: url, configuration: config)
        for _ in 0..<30 where !app.isActive {
            app.activate()
            try await Task.sleep(for: .milliseconds(100))
        }
        return "Opened \(url.deletingPathExtension().lastPathComponent)" + (app.isActive ? "; it is frontmost." : ".")
    }
}
