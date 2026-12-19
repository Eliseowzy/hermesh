import AppKit
import PilotCore

// P0 runs only against these two owned windows. No global input, capture or network.
@MainActor
final class Lab: NSObject, NSApplicationDelegate, NSWindowDelegate {
    private let gate = RunGate()
    private var escapes = EscapePair()
    private let editor = NSWindow(contentRect: .zero, styleMask: [.titled, .closable, .resizable],
                                  backing: .buffered, defer: false)
    private let target = NSPanel(contentRect: .zero, styleMask: [.titled, .closable, .resizable, .nonactivatingPanel],
                                 backing: .buffered, defer: false)
    private let text = NSTextView()
    private let list = NSScrollView()
    private let status = NSTextField(labelWithString: "")
    private lazy var editorToggle = NSButton(title: "开始", target: self, action: #selector(showAndChange))
    private lazy var toggle = NSButton(title: "开始", target: self, action: #selector(change))
    private lazy var stopButton = NSButton(title: "停止", target: self, action: #selector(stop))
    private lazy var next = NSButton(title: "下一条", target: self, action: #selector(advance))
    private let pointer = NSPanel(contentRect: NSRect(x: 0, y: 0, width: 36, height: 42),
                                  styleMask: [.borderless, .nonactivatingPanel], backing: .buffered, defer: false)
    private var task: Task<Void, Never>?
    private var monitor: Any?
    private let cross = CommandLine.arguments.contains("--cross-test") ? CrossCheck() : nil
    private let fixture = CommandLine.arguments.count == 3 && CommandLine.arguments[1] == "--fixture"
        ? UUID(uuidString: CommandLine.arguments[2])?.uuidString : nil
    private var permitPress = true
    private let checking = CommandLine.arguments.contains("--self-test")
    private let rowHeight: CGFloat = 102

    func applicationDidFinishLaunching(_ notification: Notification) {
        guard let screen = NSScreen.main else { exit(2) }
        let area = screen.visibleFrame.insetBy(dx: 32, dy: 44)
        let width = min(540, (area.width - 16) / 2)
        let height = min(590, area.height)
        guard width >= 365, height >= 320 else { exit(2) }
        for (i, window) in [editor, target].enumerated() {
            window.isReleasedWhenClosed = false
            window.minSize = NSSize(width: 365, height: 320)
            let x = i == 0 ? area.midX - width - 8 : area.midX + 8
            window.setFrame(NSRect(x: x, y: area.midY - height / 2, width: width, height: height), display: false)
        }
        editor.title = "文稿 · 仅本地，关闭后清空"
        let accessory = NSTitlebarAccessoryViewController()
        accessory.layoutAttribute = .right
        accessory.view = NSView(frame: NSRect(x: 0, y: 0, width: 86, height: 28))
        editorToggle.frame = NSRect(x: 0, y: 0, width: 80, height: 28)
        editorToggle.bezelColor = .systemIndigo
        accessory.view.addSubview(editorToggle)
        editor.addTitlebarAccessoryViewController(accessory)
        let paper = NSScrollView()
        paper.hasVerticalScroller = true
        editor.contentView = paper
        text.frame = paper.contentView.bounds
        text.autoresizingMask = [.width]
        text.textContainer?.widthTracksTextView = true
        text.isVerticallyResizable = true
        text.textContainerInset = NSSize(width: 24, height: 24)
        text.font = .systemFont(ofSize: 18)
        text.isRichText = false
        text.allowsUndo = true
        text.string = "在这里输入，点击本窗右上角「开始」测试分屏。\n\n"
        text.setSelectedRange(NSRange(location: text.string.utf16.count, length: 0))
        paper.documentView = text

        target.title = "Her Pilot · 本地分屏实验"
        target.hidesOnDeactivate = false
        target.becomesKeyOnlyIfNeeded = true
        let body = target.contentView!
        let bar = NSStackView(views: [status, toggle, stopButton])
        bar.spacing = 10
        status.font = .systemFont(ofSize: 13, weight: .medium)
        status.textColor = .systemIndigo
        status.setContentHuggingPriority(.defaultLow, for: .horizontal)
        for item in [bar, list, next] {
            item.translatesAutoresizingMaskIntoConstraints = false
            body.addSubview(item)
        }
        NSLayoutConstraint.activate([
            bar.topAnchor.constraint(equalTo: body.topAnchor, constant: 16),
            bar.leadingAnchor.constraint(equalTo: body.leadingAnchor, constant: 16),
            bar.trailingAnchor.constraint(equalTo: body.trailingAnchor, constant: -16),
            list.topAnchor.constraint(equalTo: bar.bottomAnchor, constant: 16),
            list.leadingAnchor.constraint(equalTo: body.leadingAnchor),
            list.trailingAnchor.constraint(equalTo: body.trailingAnchor),
            list.bottomAnchor.constraint(equalTo: next.topAnchor, constant: -14),
            next.centerXAnchor.constraint(equalTo: body.centerXAnchor),
            next.bottomAnchor.constraint(equalTo: body.bottomAnchor, constant: -14)
        ])
        body.layoutSubtreeIfNeeded()
        list.hasVerticalScroller = true
        let rows = Flipped(frame: NSRect(x: 0, y: 0, width: list.contentSize.width, height: 16 * rowHeight))
        rows.autoresizingMask = [.width]
        for i in 0..<16 {
            let label = NSTextField(labelWithString: "资料 \(i + 1)　·　分屏操作测试\n点击或滚动此区域即可接管")
            label.font = .systemFont(ofSize: 16)
            label.frame = NSRect(x: 24, y: CGFloat(i) * rowHeight + 22, width: 310, height: 58)
            rows.addSubview(label)
        }
        list.documentView = rows
        if let fixture {
            target.title = "Her Pilot · 跨进程验证"
            status.stringValue = "仅供测试 · 点击或滚动取消"
            toggle.isHidden = true
            stopButton.isHidden = true
            next.setAccessibilityIdentifier(fixture)
            next.setAccessibilityHelp("0")
            target.orderFront(nil)
            target.delegate = self
            monitor = NSEvent.addLocalMonitorForEvents(matching: [.leftMouseDown, .rightMouseDown, .otherMouseDown, .scrollWheel]) { [weak self] event in
                self?.invalidateFixture()
                return event
            }
            FileHandle.standardInput.readabilityHandler = { handle in
                let command = handle.availableData
                guard command == Data([1]) else { exit(0) }
                Task { @MainActor in
                    guard let click = NSEvent.mouseEvent(with: .leftMouseDown, location: .init(x: 80, y: 150),
                        modifierFlags: [], timestamp: ProcessInfo.processInfo.systemUptime,
                        windowNumber: self.target.windowNumber, context: nil,
                        eventNumber: 0, clickCount: 1, pressure: 1) else { exit(5) }
                    NSApp.sendEvent(click)
                }
            }
            Task {
                try? await Task.sleep(for: .seconds(10))
                exit(0)
            }
            return
        }
        pointer.isOpaque = false
        pointer.backgroundColor = .clear
        pointer.ignoresMouseEvents = true
        pointer.hasShadow = false
        pointer.contentView = Arrow()
        refresh()
        NSApp.activate()
        editor.makeKeyAndOrderFront(nil)
        if cross == nil { target.orderFront(nil) }
        editor.makeFirstResponder(text)
        editor.delegate = self
        target.delegate = self
        monitor = NSEvent.addLocalMonitorForEvents(matching: [.keyDown, .leftMouseDown, .rightMouseDown,
                                                               .otherMouseDown, .scrollWheel]) { [weak self] event in
            self?.handle(event)
            return event
        }
        if let cross {
            editorToggle.title = "停止"
            editorToggle.action = #selector(stop)
            Task {
                await self.waitForEditor()
                let result = await cross.run(editor: editor, text: text)
                if result != 0 { print("Cross check exited", result) }
                exit(result)
            }
        } else if checking {
            Task {
                await self.waitForEditor()
                await self.check()
            }
        }
    }

    private func waitForEditor() async {
        try? await Task.sleep(for: .milliseconds(350))
        for _ in 0..<100 {
            if NSApp.isActive && editor.isKeyWindow && editor.firstResponder === text { return }
            editor.title = "请点击文稿区以继续测试"
            try? await Task.sleep(for: .milliseconds(50))
        }
        print("Test editor did not become active")
        exit(16)
    }

    private func handle(_ event: NSEvent) {
        if event.type == .keyDown && event.keyCode == 53 && !event.isARepeat {
            if escapes.push(at: event.timestamp) { stop() }
        } else if event.window === target {
            let point = event.locationInWindow
            if event.type == .leftMouseDown && [toggle, stopButton].contains(where: {
                $0.bounds.contains($0.convert(point, from: nil))
            }) { return }
            pause()
        }
    }

    func applicationDidResignActive(_ notification: Notification) { pause() }
    func windowWillMove(_ notification: Notification) { pause() }
    func windowDidResize(_ notification: Notification) { pause() }
    func windowWillMiniaturize(_ notification: Notification) { pause() }
    func windowDidChangeScreen(_ notification: Notification) { pause() }
    func windowDidChangeOcclusionState(_ notification: Notification) {
        if !target.occlusionState.contains(.visible) { pause() }
    }
    func windowWillClose(_ notification: Notification) {
        stop()
        NSApp.terminate(nil)
    }

    private func refresh() {
        switch gate.phase {
        case .ready: status.stringValue = "仅操作右窗"; toggle.title = "开始"
        case .running: status.stringValue = "正在浏览 · 双按 Esc 停止"; toggle.title = "暂停"
        case .paused: status.stringValue = "已暂停 · 等待你继续"; toggle.title = "继续"
        case .stopped: status.stringValue = "已停止"; toggle.isHidden = true; stopButton.isEnabled = false
        }
        editorToggle.title = toggle.title
        editorToggle.isHidden = toggle.isHidden
        if gate.phase != .running {
            task?.cancel()
            task = nil
            if pointer.parent != nil { target.removeChildWindow(pointer) }
            pointer.orderOut(nil)
        }
    }

    private func invalidateFixture() {
        guard fixture != nil else { return }
        permitPress = false
        next.isEnabled = false
    }

    private func pause() {
        cross?.cancelIfRunning()
        invalidateFixture()
        guard gate.phase == .running else { return }
        gate.pause()
        refresh()
    }

    @objc private func stop() {
        cross?.cancel()
        gate.stop()
        refresh()
    }

    @objc private func showAndChange() {
        if target.isMiniaturized { target.deminiaturize(nil) }
        target.orderFront(nil)
        change()
    }

    @objc private func change() {
        if gate.phase == .running { pause(); return }
        guard visible() else {
            status.stringValue = "请并排显示两窗，点回左窗"
            return
        }
        guard gate.start() else { return }
        refresh()
        task = Task {
            while !Task.isCancelled, let ticket = gate.prepare() {
                guard visible() else { pause(); return }
                let frame = target.frame
                let rect = target.convertToScreen(next.convert(next.bounds, to: nil))
                pointer.setFrameTopLeftPoint(NSPoint(x: rect.midX, y: rect.midY))
                target.addChildWindow(pointer, ordered: .above)
                do { try await Task.sleep(for: .milliseconds(420)) } catch { return }
                target.removeChildWindow(pointer)
                pointer.orderOut(nil)
                guard frame == target.frame, visible() else { pause(); return }
                perform(ticket)
                do { try await Task.sleep(for: .milliseconds(1400)) } catch { return }
            }
        }
    }

    private func visible() -> Bool {
        guard NSApp.isActive, editor.isKeyWindow, !editor.frame.intersects(target.frame),
              target.isOnActiveSpace, target.occlusionState.contains(.visible),
              target.screen?.visibleFrame.contains(target.frame) == true else { return false }
        // Only lab controls can be pressed. Test both the stop control and the destination.
        return [stopButton, next].allSatisfy { button in
            let rect = target.convertToScreen(button.convert(button.bounds, to: nil))
            return NSWindow.windowNumber(at: NSPoint(x: rect.midX, y: rect.midY),
                                         belowWindowWithWindowNumber: 0) == target.windowNumber
        }
    }

    @objc private func advance() {
        guard permitPress else { return }
        if fixture != nil {
            let rect = target.convertToScreen(next.convert(next.bounds, to: nil))
            guard target.isOnActiveSpace, target.occlusionState.contains(.visible),
                  NSWindow.windowNumber(at: .init(x: rect.midX, y: rect.midY),
                                        belowWindowWithWindowNumber: 0) == target.windowNumber else {
                invalidateFixture()
                return
            }
        }
        let clip = list.contentView
        let before = clip.bounds.minY
        clip.scroll(to: NSPoint(x: 0, y: clip.bounds.minY + rowHeight))
        list.reflectScrolledClipView(clip)
        if fixture != nil, clip.bounds.minY > before {
            next.setAccessibilityHelp(String(Int(clip.bounds.minY)))
        }
    }

    private func perform(_ ticket: RunGate.Ticket) {
        let before = list.contentView.bounds.minY
        guard gate.admit(ticket) else { return }
        // AppKit may return false after dispatch. Only the scroll position proves progress.
        _ = next.accessibilityPerformPress()
        let after = list.contentView.bounds.minY
        if !gate.finish(ticket, verified: after > before) { refresh(); return }
        if list.contentView.bounds.maxY >= list.documentView!.bounds.height - 1 {
            stop()
            status.stringValue = "已浏览完毕"
        }
    }

    private func check() async {
        // Exercise marked text without changing the user's active system input source.
        text.setMarkedText("fen ping", selectedRange: NSRange(location: 8, length: 0),
                           replacementRange: NSRange(location: NSNotFound, length: 0))
        let selection = text.selectedRange()
        let marked = text.markedRange()
        guard text.hasMarkedText() else { exit(9) }
        let original = text.string
        target.orderOut(nil)
        guard editorToggle.window === editor, !editorToggle.visibleRect.isEmpty else { exit(11) }
        editorToggle.performClick(nil)
        try? await Task.sleep(for: .milliseconds(150))
        guard pointer.isVisible, pointer.ignoresMouseEvents else {
            print("Pointer unavailable", NSApp.isActive, editor.isKeyWindow, visible(), status.stringValue)
            exit(3)
        }
        try? await Task.sleep(for: .milliseconds(600))
        guard list.contentView.bounds.minY > 0, text.string == original, text.selectedRange() == selection,
              text.hasMarkedText(), text.markedRange() == marked, editor.isKeyWindow,
              editor.firstResponder === text, let second = gate.prepare() else { exit(4) }
        text.insertText("分屏", replacementRange: marked)
        guard text.string.hasSuffix("分屏"), !text.hasMarkedText() else { exit(10) }
        let y = list.contentView.bounds.minY
        guard let click = NSEvent.mouseEvent(with: .leftMouseDown, location: .init(x: 80, y: 150),
            modifierFlags: [], timestamp: 1, windowNumber: target.windowNumber, context: nil,
            eventNumber: 0, clickCount: 1, pressure: 1) else { exit(5) }
        NSApp.sendEvent(click)
        guard gate.phase == .paused, gate.start() else { exit(6) }
        perform(second)
        guard y == list.contentView.bounds.minY else { exit(7) }
        stopButton.performClick(nil)
        guard gate.phase == .stopped, !pointer.isVisible else { exit(8) }
        print("PASS native press, scroll readback, marked text and selection, takeover, stale action rejection")
        exit(0)
    }
}

final class Flipped: NSView {
    override var isFlipped: Bool { true }
}

final class Arrow: NSView {
    override func draw(_ dirtyRect: NSRect) {
        let shape = NSBezierPath()
        shape.move(to: .init(x: 3, y: 39))
        for p in [NSPoint(x: 30, y: 21), NSPoint(x: 18, y: 19), NSPoint(x: 9, y: 7)] {
            shape.line(to: p)
        }
        shape.close()
        shape.lineJoinStyle = .round
        shape.lineWidth = 3
        NSGradient(starting: .systemBlue, ending: .systemPurple)?.draw(in: shape, angle: -90)
        NSColor.white.setStroke()
        shape.stroke()
    }
}

let lab = Lab()
NSApplication.shared.delegate = lab
NSApplication.shared.run()
