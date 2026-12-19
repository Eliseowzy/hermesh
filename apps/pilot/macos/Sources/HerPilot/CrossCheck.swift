import AppKit
import PilotCore

/// One controlled child. No lookup by application name or user-supplied PID.
@MainActor
final class CrossCheck {
    private let child = Process()
    private let lifetime = Pipe()
    private let nonce = UUID().uuidString
    private let gate = RunGate()

    func cancel() { gate.stop() }
    func cancelIfRunning() { if gate.phase == .running { cancel() } }

    func run(editor: NSWindow, text: NSTextView) async -> Int32 {
        guard let executable = Bundle.main.executableURL else { return 2 }
        child.executableURL = executable
        child.arguments = ["--fixture", nonce]
        child.standardInput = lifetime
        do { try child.run() } catch { print("Cannot start fixture"); return 2 }
        defer {
            gate.stop()
            try? lifetime.fileHandleForWriting.close()
            if child.isRunning { child.terminate() }
        }
        var application: NSRunningApplication? { NSRunningApplication(processIdentifier: child.processIdentifier) }
        guard gate.start() else { print("Cancelled before start"); return 13 }
        for _ in 0..<60 {
            if application?.isFinishedLaunching == true { break }
            try? await Task.sleep(for: .milliseconds(50))
        }
        guard child.isRunning, application?.isFinishedLaunching == true else { return 14 }
        guard AXIsProcessTrusted() else {
            print("BLOCKED: Pilot lacks Accessibility permission. No AX action attempted.")
            return 12
        }

        text.setMarkedText("fen ping", selectedRange: NSRange(location: 8, length: 0),
                           replacementRange: NSRange(location: NSNotFound, length: 0))
        let marked = text.markedRange()
        let selection = text.selectedRange()
        let initial = text.string
        guard text.hasMarkedText(), let ticket = gate.prepare() else { print("Interrupted", gate.phase, text.hasMarkedText()); return 13 }
        let driver = Probe(child: child, nonce: nonce, gate: gate)
        guard await driver.locate() else { return 15 }
        guard editor.isKeyWindow, NSApp.isActive, editor.firstResponder === text else { return 16 }
        let verified = await driver.press(ticket)
        guard verified, gate.phase == .running, editor.isKeyWindow, NSApp.isActive,
              editor.firstResponder === text, text.string == initial, text.markedRange() == marked,
              text.selectedRange() == selection else { return 17 }
        text.insertText("分屏", replacementRange: marked)
        guard text.string.hasSuffix("分屏") else { return 18 }
        // Prepare a second action, then exercise takeover in the child before its final AX check.
        guard let second = gate.prepare() else { return 19 }
        do { try lifetime.fileHandleForWriting.write(contentsOf: Data([1])) } catch { return 19 }
        guard await driver.waitForTakeover(), gate.phase == .running,
              await !driver.press(second), !gate.admit(second),
              await driver.offset() == 102 else { return 19 }
        print("PASS child AX press, scroll readback, editor focus, marked text, selection and takeover")
        return 0
    }
}

/// AX calls can block. Keep them off the AppKit thread handling cancellation.
private actor Probe {
    let child: Process
    let nonce: String
    let gate: RunGate
    private var button: AXUIElement?

    init(child: Process, nonce: String, gate: RunGate) {
        self.child = child
        self.nonce = nonce
        self.gate = gate
    }

    private func value<T>(_ element: AXUIElement, _ key: String) -> T? {
        var result: CFTypeRef?
        guard AXUIElementCopyAttributeValue(element, key as CFString, &result) == .success else { return nil }
        return result as? T
    }

    func locate() -> Bool {
        guard child.isRunning else { return false }
        let app = AXUIElementCreateApplication(child.processIdentifier)
        AXUIElementSetMessagingTimeout(app, 0.4)
        guard let windows: [AXUIElement] = value(app, kAXWindowsAttribute), windows.count == 1,
              let children: [AXUIElement] = value(windows[0], kAXChildrenAttribute) else { return false }
        let matches = children.filter {
            value($0, kAXRoleAttribute) == kAXButtonRole && value($0, kAXIdentifierAttribute) == nonce
        }
        guard matches.count == 1 else { return false }
        button = matches[0]
        return true
    }

    func offset() -> Int? {
        guard let button, let raw: String = value(button, kAXHelpAttribute) else { return nil }
        return Int(raw)
    }

    func waitForTakeover() async -> Bool {
        guard let button else { return false }
        for _ in 0..<20 {
            if value(button, kAXEnabledAttribute) == false { return true }
            try? await Task.sleep(for: .milliseconds(25))
        }
        return false
    }

    func press(_ ticket: RunGate.Ticket) async -> Bool {
        guard let button, child.isRunning, AXIsProcessTrusted(),
              value(button, kAXIdentifierAttribute) == nonce, let before = offset(),
              value(button, kAXEnabledAttribute) == true else {
            gate.pause()
            return false
        }
        AXUIElementSetMessagingTimeout(button, 0.4)
        guard gate.admit(ticket) else { return false }
        _ = AXUIElementPerformAction(button, kAXPressAction as CFString)
        for _ in 0..<10 {
            guard child.isRunning, gate.phase == .running else { break }
            if offset() == before + 102 {
                return gate.finish(ticket, verified: true)
            }
            try? await Task.sleep(for: .milliseconds(50))
        }
        gate.finish(ticket, verified: false)
        return false
    }
}
