// Real-input probe. The child hosts a test window; the parent drives it with Pilot's Desktop executor
// and watches a global event monitor to prove Pilot's own events are tagged and distinguishable.
import AppKit
import PilotCore

@main @MainActor final class Probe: NSObject, NSApplicationDelegate, NSTextFieldDelegate {
    let window = NSWindow(contentRect: NSRect(x: 0, y: 0, width: 420, height: 300), styleMask: [.titled], backing: .buffered, defer: false)
    let field = NSTextField(frame: NSRect(x: 30, y: 230, width: 360, height: 28))
    let scroll = NSScrollView(frame: NSRect(x: 30, y: 20, width: 360, height: 190))
    var tagged = 0
    var untagged = 0

    static func main() {
        let app = NSApplication.shared
        app.setActivationPolicy(.regular)
        let probe = Probe()
        app.delegate = probe
        withExtendedLifetime(probe) { app.run() }
    }

    func applicationDidFinishLaunching(_ notification: Notification) {
        DispatchQueue.main.asyncAfter(deadline: .now() + 25) { exit(13) }
        if CommandLine.arguments.count == 2 { return child() }
        Task { await parent() }
    }

    // Child: a text field that reports its value on Return, and a long scrollable list.
    func child() {
        window.title = CommandLine.arguments[1]
        let menu = NSMenu(), app = NSMenuItem(), edit = NSMenuItem()
        menu.addItem(app); menu.addItem(edit)
        app.submenu = NSMenu()
        edit.submenu = NSMenu(title: "Edit")
        edit.submenu?.addItem(withTitle: "Select All", action: #selector(NSText.selectAll(_:)), keyEquivalent: "a")
        NSApp.mainMenu = menu
        field.target = self
        field.action = #selector(submit)
        let list = NSTextView(frame: NSRect(x: 0, y: 0, width: 340, height: 4000))
        list.string = (1...200).map { "Row \($0)" }.joined(separator: "\n")
        scroll.documentView = list
        scroll.hasVerticalScroller = true
        window.contentView!.addSubview(field)
        window.contentView!.addSubview(scroll)
        window.setFrameTopLeftPoint(NSPoint(x: 200, y: (NSScreen.screens[0].frame.height) - 120))
        window.level = .floating
        window.makeKeyAndOrderFront(nil)
        NSApp.activate()
        Timer.scheduledTimer(withTimeInterval: 0.2, repeats: true) { [self] _ in
            MainActor.assumeIsolated { print("scroll \(Int(scroll.contentView.bounds.origin.y))"); fflush(stdout) }
        }
    }
    @objc func submit() { print("value " + field.stringValue); fflush(stdout) }

    func parent() async {
        guard AXIsProcessTrusted() else { print("FAIL accessibility permission missing"); exit(12) }
        let title = "Pilot probe " + UUID().uuidString.prefix(8)
        let child = Process()
        child.executableURL = URL(fileURLWithPath: CommandLine.arguments[0])
        child.arguments = [String(title)]
        let pipe = Pipe()
        child.standardOutput = pipe
        var lines = [String]()
        pipe.fileHandleForReading.readabilityHandler = { handle in
            let text = String(decoding: handle.availableData, as: UTF8.self)
            DispatchQueue.main.async { lines += text.split(separator: "\n").map(String.init) }
        }
        try? child.run()
        defer { child.terminate() }
        NSEvent.addGlobalMonitorForEvents(matching: [.leftMouseDown, .keyDown, .scrollWheel, .mouseMoved]) { [self] event in
            if event.cgEvent?.getIntegerValueField(.eventSourceUserData) == pilotEventTag { tagged += 1 } else { untagged += 1 }
        }
        try? await Task.sleep(for: .seconds(1.5))
        // Map the child's window into a display Shot so actions use model coordinates, exactly as in production.
        guard let info = (CGWindowListCopyWindowInfo([.optionOnScreenOnly], kCGNullWindowID) as? [[String: Any]])?
                .first(where: { $0[kCGWindowName as String] as? String == title }),
              let bounds = CGRect(dictionaryRepresentation: info[kCGWindowBounds as String] as! NSDictionary) else {
            print("FAIL child window not found (screen recording permission?)"); exit(14)
        }
        let display = CGDisplayBounds(CGMainDisplayID())
        let shot = Shot(jpeg: Data(), frame: display)
        func model(_ p: CGPoint) -> (Int, Int) {
            (Int((p.x - display.minX) / display.width * 1000), Int((p.y - display.minY) / display.height * 1000))
        }
        let hands = Desktop()
        do {
            let fieldPoint = model(CGPoint(x: bounds.minX + 210, y: bounds.minY + 28 + 42 + 14))
            _ = try await hands.perform(.click(x: fieldPoint.0, y: fieldPoint.1, button: .left, count: 1), on: shot)
            _ = try await hands.perform(.type("草稿 draft", enter: false), on: shot)
            _ = try await hands.perform(.key(try KeyCombo("cmd+a")), on: shot)
            _ = try await hands.perform(.type("今日新闻 news", enter: true), on: shot)
            try await Task.sleep(for: .milliseconds(500))
            let listPoint = model(CGPoint(x: bounds.minX + 210, y: bounds.maxY - 110))
            _ = try await hands.perform(.scroll(x: listPoint.0, y: listPoint.1, dx: 0, dy: -600), on: shot)
            try await Task.sleep(for: .milliseconds(700))
            do {
                _ = try await hands.perform(.key(try KeyCombo("cmd+q")), on: shot)
                print("FAIL cmd+q was not refused"); exit(4)
            } catch is Refusal {}
        } catch {
            print("FAIL \(error)"); exit(3)
        }
        guard lines.contains("value 今日新闻 news") else { print("FAIL typed value: \(lines.filter { !$0.hasPrefix("scroll") })"); exit(5) }
        guard let last = lines.last(where: { $0.hasPrefix("scroll") }), let y = Int(last.dropFirst(7)), y > 100 else {
            print("FAIL scroll did not move"); exit(6)
        }
        guard tagged > 0 else { print("FAIL global monitor saw no tagged events"); exit(7) }
        guard untagged == 0 else { print("FAIL \(untagged) synthetic events arrived untagged"); exit(8) }
        print("PASS click, CJK typing, cmd+a, Return, scroll, cmd+q refused; \(tagged) tagged events, 0 untagged")
        exit(0)
    }
}
