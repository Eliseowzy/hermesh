import SwiftUI
import AppKit
import Combine
import PilotCore

private struct DragGrip: View {
    @State private var hovering = false

    var body: some View {
        VStack(spacing: 3) {
            ForEach(0..<3, id: \.self) { _ in
                HStack(spacing: 3) {
                    Circle().frame(width: 2.6, height: 2.6)
                    Circle().frame(width: 2.6, height: 2.6)
                }
            }
        }
        .foregroundStyle(.secondary.opacity(hovering ? 0.9 : 0.42))
        .padding(.vertical, 8).padding(.leading, 2).padding(.trailing, 4)
        .contentShape(Rectangle())
        .onHover { inside in
            guard inside != hovering else { return }
            hovering = inside
            if inside { NSCursor.openHand.push() } else { NSCursor.pop() }
        }
        .onDisappear {
            guard hovering else { return }
            hovering = false
            NSCursor.pop()
        }
        .help("拖动位置")
    }
}

struct PanelView: View {
    @ObservedObject var model: Assistant
    @State private var holding = false

    private var caption: String { model.status.isEmpty ? model.answer : model.status }
    private var height: CGFloat {
        if model.config { return 420 }
        if model.consentNeeded || !model.prompt.isEmpty { return 190 }
        if !caption.isEmpty { return 154 }
        return 58
    }

    var body: some View {
        VStack(spacing: 0) {
            if model.config {
                VStack(spacing: 12) {
                    HStack {
                        Text("模型设置").font(.system(size: 16, weight: .semibold))
                        Spacer()
                        Button { if model.settingsOnly { NSApp.terminate(nil) } else { model.leaveSettings() } }
                            label: { Image(systemName: "xmark.circle.fill").font(.title2).foregroundStyle(.secondary) }
                            .buttonStyle(.plain).accessibilityLabel("关闭")
                    }
                    configuration
                }.padding(18)
            } else {
                bar
                if model.consentNeeded {
                    consent.padding(.horizontal, 16).padding(.bottom, 12)
                } else if !model.prompt.isEmpty {
                    question.padding(.horizontal, 16).padding(.bottom, 12)
                } else if !caption.isEmpty {
                    HStack(alignment: .top) {
                        ScrollView {
                            Text(verbatim: caption).textSelection(.enabled).frame(maxWidth: .infinity, alignment: .leading)
                        }
                        if !model.busy && !model.recording {
                            Button { model.answer = ""; model.status = "" } label: { Image(systemName: "xmark") }.buttonStyle(.plain)
                        }
                    }.padding(.horizontal, 16).padding(.bottom, 12)
                }
            }
        }
        .frame(maxWidth: .infinity)
        .background(.regularMaterial, in: RoundedRectangle(cornerRadius: height == 58 ? 25 : 18))
        .padding(4)
        .onChange(of: height, initial: true) { _, h in model.resizePanel?(h) }
        .onChange(of: model.busy) { _, _ in if model.busy { holding = false } }
    }

    private var bar: some View {
        HStack(spacing: 10) {
            DragGrip()
            TextField(model.prompt.isEmpty ? "让 Pilot 替你操作电脑…" : "回复 Pilot…", text: $model.draft)
                .font(.system(size: 16, weight: .medium)).textFieldStyle(.plain)
                .onSubmit { model.submit() }
            if model.recording {
                Button { model.endVoice() } label: { Image(systemName: "mic.fill").foregroundStyle(.red) }.help("说完了")
            } else if model.busy {
                Button { model.beginVoice() } label: { Image(systemName: "mic") }.help("边做边说 · 补充或修改要求")
            }
            if model.busy {
                Button { model.interrupt("已停止") } label: { Image(systemName: "stop.circle.fill") }.help("停止 · 也可双按 Esc")
            } else if !model.recording && model.draft.isEmpty {
                Button { model.beginVoice(automatic: true) } label: { Image(systemName: "mic") }.help("连续语音 · 说完自动发送")
            } else {
                Button { model.submit() } label: { Image(systemName: "arrow.up.circle.fill") }
            }
            if !model.busy && !model.recording && !model.consentNeeded {
                Button { model.showHistory?() } label: { Image(systemName: "clock.arrow.circlepath") }
                    .help("运行历史").accessibilityLabel("运行历史")
            }
            Button { NSApp.terminate(nil) } label: { Image(systemName: "xmark").font(.caption) }.help("关闭")
        }
        .font(.title3).buttonStyle(.plain).padding(.leading, 12).padding(.trailing, 18).frame(height: 50)
        .contentShape(Capsule())
        .contextMenu {
            if !AXIsProcessTrusted() {
                Button("允许辅助功能") {
                    let key = kAXTrustedCheckOptionPrompt.takeUnretainedValue() as String
                    _ = AXIsProcessTrustedWithOptions([key: true] as CFDictionary)
                    model.status = "授权后请重新打开 Pilot"
                }
            }
            Toggle("朗读答复", isOn: $model.speak).disabled(model.continuous)
            Picker("单次任务时长", selection: $model.minutes) {
                ForEach([5, 10, 20], id: \.self) { Text("\($0) 分钟").tag($0) }
            }.disabled(model.busy)
            Button("运行历史") { model.showHistory?() }.disabled(model.busy || model.recording || model.consentNeeded)
            Button("模型设置") { model.clear(); model.config = true }
            Button("清空对话") { model.clear() }
            Button("撤销电脑操作授权") { model.revokeConsent(); model.status = "下次运行前会再次询问" }
        }
    }

    private var consent: some View {
        VStack(alignment: .leading, spacing: 8) {
            Text("Pilot 会看到你的屏幕，并用鼠标和键盘替你操作。").font(.headline)
            Text("每一步的屏幕画面会实时发送给 \(model.profile.model)。任务进行中挪动鼠标不会打断任务；点击、滚轮、按键或双按 Esc 可随时接管并停止。可以随时点麦克风补充要求。")
                .font(.callout).foregroundStyle(.secondary).fixedSize(horizontal: false, vertical: true)
            HStack {
                Spacer()
                Button("取消") { model.interrupt("") }
                Button("同意并开始") { model.acceptConsent() }.buttonStyle(.borderedProminent)
            }
        }
    }

    private var question: some View {
        VStack(alignment: .leading, spacing: 8) {
            ScrollView { Text(verbatim: model.prompt).font(.headline).frame(maxWidth: .infinity, alignment: .leading) }
            Text("可在上方输入回复，或直接选择：").font(.caption).foregroundStyle(.secondary)
            HStack {
                Button("停止任务") { model.interrupt("已停止") }
                Spacer()
                Button("不允许") { model.answerPrompt("No. The user did not approve this.") }
                Button("允许") { model.answerPrompt("Yes, approved.") }.buttonStyle(.borderedProminent)
            }
        }
    }

    private func settingRow(_ label: String, @ViewBuilder content: () -> some View) -> some View {
        HStack(spacing: 10) {
            Text(label).foregroundStyle(.secondary).frame(width: 64, alignment: .leading)
            content().frame(maxWidth: .infinity, alignment: .leading)
        }
        .frame(height: 38)
        .padding(.horizontal, 12)
        .background(.primary.opacity(0.055))
    }

    private func settingMenu(_ value: String, @ViewBuilder choices: () -> some View) -> some View {
        Menu(value, content: choices)
            .menuStyle(.borderlessButton).menuIndicator(.hidden)
            .overlay(alignment: .trailing) {
                Image(systemName: "chevron.up.chevron.down").font(.caption).foregroundStyle(.secondary).allowsHitTesting(false)
            }
    }

    private func regionMenu(_ selection: Binding<String>) -> some View {
        settingMenu(selection.wrappedValue == "cn-beijing" ? "北京" : "新加坡") {
            Picker("地域", selection: selection) {
                Text("北京").tag("cn-beijing")
                Text("新加坡").tag("ap-southeast-1")
            }.labelsHidden()
        }
    }

    private var configuration: some View {
        VStack(alignment: .leading, spacing: 10) {
            ScrollView {
                VStack(alignment: .leading, spacing: 10) {
                    Text("全双工实时模型 · 同时听你说话、看屏幕、操作电脑").font(.caption).foregroundStyle(.secondary)
                    VStack(spacing: 1) {
                        settingRow("实时服务") {
                            settingMenu(model.profile.service.rawValue) {
                                Picker("实时服务", selection: $model.profile.service) {
                                    ForEach(Service.allCases, id: \.self) { Text($0.rawValue).tag($0) }
                                }.labelsHidden()
                            }.onChange(of: model.profile.service) { _, value in model.profile.model = value.model }
                        }
                        settingRow("模型 ID") { TextField("模型 ID", text: $model.profile.model) }
                        if model.profile.service == .qwen {
                            settingRow("地域") { regionMenu($model.profile.region) }
                            settingRow("业务空间") { TextField("可选 · 百炼业务空间 ID", text: $model.profile.workspace) }
                        }
                        settingRow("API Key") { SecureField("留空使用已保存的密钥", text: $model.secret) }
                    }.clipShape(RoundedRectangle(cornerRadius: 10))
                    if let issue = model.configurationIssue {
                        Label(issue, systemImage: "exclamationmark.circle").foregroundStyle(.orange)
                    } else if let host = model.profile.endpoint?.host {
                        Label(host, systemImage: "network").font(.callout).foregroundStyle(.secondary).textSelection(.enabled)
                    }
                }
                .textFieldStyle(.plain)
            }
            if !model.status.isEmpty {
                Text(model.status).textSelection(.enabled)
            } else if model.configurationIssue == nil {
                Text("测试连接会发送一条合成文本，可能产生费用。").font(.callout).foregroundStyle(.secondary)
            }
            Divider()
            HStack(spacing: 10) {
                Button("清除密钥", role: .destructive) { model.forget() }.buttonStyle(.plain).foregroundStyle(.secondary)
                Spacer()
                Button("测试连接") { model.testConnection() }
                Button("保存") { model.save() }.buttonStyle(.borderedProminent)
            }.disabled(model.configurationIssue != nil)
        }.disabled(model.busy)
    }
}

struct ResultsView: View {
    let card: ResultCard
    let close: () -> Void
    var body: some View {
        VStack(alignment: .leading, spacing: 10) {
            HStack(alignment: .top) {
                Button(action: close) { Image(systemName: "xmark").font(.caption.bold()).padding(6) }
                    .buttonStyle(.plain).background(.black.opacity(0.35), in: Circle()).foregroundStyle(.white)
                    .accessibilityLabel("关闭结果卡片")
                Spacer()
            }
            VStack(alignment: .leading, spacing: 8) {
                if let title = card.title {
                    Text(verbatim: title).font(.system(size: 20, weight: .semibold)).foregroundStyle(Color(red: 0.29, green: 0.78, blue: 0.95))
                        .padding(.horizontal, 16).padding(.vertical, 12)
                        .background(Color(red: 0.2, green: 0.24, blue: 0.31), in: RoundedRectangle(cornerRadius: 18))
                }
                ForEach(Array(card.items.enumerated()), id: \.offset) { _, item in
                    Text(verbatim: item).font(.system(size: 16)).foregroundStyle(.white)
                        .fixedSize(horizontal: false, vertical: true).textSelection(.enabled)
                        .padding(.horizontal, 16).padding(.vertical, 12)
                        .background(Color(red: 0.2, green: 0.24, blue: 0.31), in: RoundedRectangle(cornerRadius: 18))
                }
            }
        }
        .padding(12)
        .frame(width: 380, alignment: .leading)
    }
}

struct GlowView: View {
    var body: some View {
        RoundedRectangle(cornerRadius: 12)
            .strokeBorder(LinearGradient(colors: [Color(red: 0.13, green: 0.88, blue: 0.79), Color(red: 0.24, green: 0.48, blue: 1),
                                                  Color(red: 0.48, green: 0.38, blue: 1)], startPoint: .topLeading, endPoint: .bottomTrailing),
                          lineWidth: 4)
            .opacity(0.85)
    }
}

final class FirstMouseHostingView<Content: View>: NSHostingView<Content> {
    override func acceptsFirstMouse(for event: NSEvent?) -> Bool { true }
}

class DraggablePanel: NSPanel {
    var beginDrag: ((NSEvent) -> Void)?

    override func mouseDown(with event: NSEvent) {
        if let beginDrag { beginDrag(event) } else { performDrag(with: event) }
    }
}

final class CommandPanel: DraggablePanel {
    override var canBecomeKey: Bool { true }

    override func performKeyEquivalent(with event: NSEvent) -> Bool {
        if event.modifierFlags.intersection(.deviceIndependentFlagsMask) == .command,
           let editor = firstResponder as? NSTextView {
            switch event.charactersIgnoringModifiers {
            case "a": editor.selectAll(nil); return true
            case "v" where editor.isEditable: editor.paste(nil); return true
            default: break
            }
        }
        return super.performKeyEquivalent(with: event)
    }
}

@MainActor final class Host: NSObject, NSApplicationDelegate, NSWindowDelegate {
    let model = Assistant()
    let panel = CommandPanel(contentRect: NSRect(x: 0, y: 0, width: 396, height: 58),
                             styleMask: [.borderless, .nonactivatingPanel], backing: .buffered, defer: false)
    let marker = NSPanel(contentRect: NSRect(x: 0, y: 0, width: 32, height: 36), styleMask: [.borderless, .nonactivatingPanel], backing: .buffered, defer: false)
    private var results: DraggablePanel?
    private var glows: [NSPanel] = []
    private var motion: Task<Void, Never>?
    private var lastPoint: CGPoint?
    private lazy var inputMonitor = InputMonitor(interruption: model.interruption, sharedPointer: model.sharedPointer)
    private var watchers: Set<AnyCancellable> = []

    private static func overlay(_ rect: NSRect) -> DraggablePanel {
        let window = DraggablePanel(contentRect: rect, styleMask: [.borderless, .nonactivatingPanel], backing: .buffered, defer: false)
        window.isOpaque = false
        window.backgroundColor = .clear
        window.level = .floating
        window.hasShadow = false
        window.hidesOnDeactivate = false
        window.isReleasedWhenClosed = false
        window.collectionBehavior = [.canJoinAllSpaces, .fullScreenAuxiliary, .stationary]
        return window
    }

    /// Animates the pointer marker to a global Quartz point. nil hides it.
    private func pointer(_ target: CGPoint?) {
        motion?.cancel()
        motion = nil
        guard let target, panel.isVisible, model.busy, let height = NSScreen.screens.first?.frame.height else {
            marker.orderOut(nil)
            if !model.busy || !panel.isVisible { lastPoint = nil }
            return
        }
        let end = CGPoint(x: target.x - 6, y: height - target.y + 6)
        let start = lastPoint ?? CGPoint(x: panel.frame.midX, y: panel.frame.midY)
        let duration = NSWorkspace.shared.accessibilityDisplayShouldReduceMotion ? 0 : 0.22
        motion = Task { [weak self] in
            guard let self else { return }
            let began = ProcessInfo.processInfo.systemUptime
            while !Task.isCancelled && panel.isVisible && model.busy {
                let elapsed = ProcessInfo.processInfo.systemUptime - began
                let t = duration == 0 ? 1 : min(1, elapsed / duration)
                let progress = t * t * (3 - 2 * t)
                let point = CGPoint(x: start.x + (end.x - start.x) * progress, y: start.y + (end.y - start.y) * progress)
                marker.setFrameTopLeftPoint(point)
                lastPoint = point
                if !marker.isVisible { marker.orderFrontRegardless() }
                if t == 1 { break }
                try? await Task.sleep(for: .milliseconds(16))
            }
            if !Task.isCancelled { try? await Task.sleep(for: .milliseconds(900)) }
            if !Task.isCancelled {
                marker.orderOut(nil)
                motion = nil
            }
        }
    }

    private func show(_ card: ResultCard?) {
        results?.orderOut(nil)
        results = nil
        guard let card, let screen = NSScreen.screens.first(where: { $0.frame.contains(NSEvent.mouseLocation) }) ?? NSScreen.main else { return }
        let host = FirstMouseHostingView(rootView: ResultsView(card: card) { [weak self] in self?.show(nil) })
        let size = host.fittingSize
        let area = screen.visibleFrame
        let height = min(size.height, area.height - 40)
        let window = Self.overlay(NSRect(x: area.maxX - size.width - 24, y: area.maxY - height - 20, width: size.width, height: height))
        window.isMovableByWindowBackground = true
        window.contentView = host
        window.orderFrontRegardless()
        results = window
    }

    private func glow(_ on: Bool) {
        glows.forEach { $0.orderOut(nil) }
        glows = []
        guard on else { return }
        for screen in NSScreen.screens {
            let window = Self.overlay(screen.frame)
            window.ignoresMouseEvents = true
            window.contentView = NSHostingView(rootView: GlowView())
            window.orderFrontRegardless()
            glows.append(window)
        }
    }

    private func yieldFocus() {
        panel.makeFirstResponder(nil)
        if let front = NSWorkspace.shared.frontmostApplication, front != NSRunningApplication.current {
            front.activate()
        } else {
            NSApp.hide(nil)
            panel.orderFrontRegardless()
        }
    }

    private var historyWindow: NSWindow?

    private func openHistory() {
        guard !model.busy, !model.recording else { return }
        let window = NSWindow(contentRect: NSRect(x: 0, y: 0, width: 1160, height: 690),
                              styleMask: [.titled, .closable, .resizable], backing: .buffered, defer: false)
        window.title = "Her Pilot"
        window.isReleasedWhenClosed = false
        window.contentView = NSHostingView(rootView: HistoryView(store: model.historyStore))
        window.center()
        historyWindow?.close()
        historyWindow = window
        NSApp.activate(ignoringOtherApps: true)
        window.makeKeyAndOrderFront(nil)
    }

    func applicationDidFinishLaunching(_ notification: Notification) {
        if CommandLine.arguments.contains("--panel-test") {
            model.historyStore = RunStore(root: FileManager.default.temporaryDirectory.appending(path: UUID().uuidString))
        }
        _ = try? model.historyStore.load()
        model.showHistory = { [weak self] in self?.openHistory() }
        panel.title = "Her Pilot"
        panel.isReleasedWhenClosed = false
        panel.becomesKeyOnlyIfNeeded = true
        panel.hidesOnDeactivate = false
        panel.level = .floating
        panel.collectionBehavior = [.fullScreenAuxiliary, .moveToActiveSpace]
        panel.delegate = self
        panel.backgroundColor = .clear
        panel.isOpaque = false
        panel.isMovableByWindowBackground = true
        panel.hasShadow = false
        model.resizePanel = { [weak self] height in
            guard let self, let screen = panel.screen ?? NSScreen.main else { return }
            let top = panel.frame.maxY
            var frame = panel.frame
            frame.size.height = height
            frame.origin.y = max(screen.visibleFrame.minY, top - height)
            panel.setFrame(frame, display: true)
        }
        let host = FirstMouseHostingView(rootView: PanelView(model: model))
        host.sizingOptions = []
        panel.contentView = host
        if let screen = NSScreen.main {
            panel.setFrameTopLeftPoint(CGPoint(x: screen.visibleFrame.midX - 198, y: screen.visibleFrame.maxY - 10))
        }
        model.resizePanel?(model.config ? 420 : 58)
        marker.isOpaque = false
        marker.backgroundColor = .clear
        marker.level = .floating
        marker.hasShadow = false
        marker.collectionBehavior = [.moveToActiveSpace, .fullScreenAuxiliary]
        marker.hidesOnDeactivate = false
        marker.ignoresMouseEvents = true
        marker.contentView = NSHostingView(rootView: Image(systemName: "location.north.fill")
            .resizable().foregroundStyle(.indigo).rotationEffect(.degrees(-35)).padding(5)
            .shadow(color: .white, radius: 1).shadow(color: .black.opacity(0.35), radius: 2, y: 1))
        model.showPointer = { [weak self] in self?.pointer($0) }
        model.showResults = { [weak self] in self?.show($0) }
        model.yieldFocus = { [weak self] in self?.yieldFocus() }
        model.$busy.removeDuplicates().sink { [weak self] busy in
            if busy {
                self?.historyWindow?.close()
                self?.historyWindow = nil
                self?.inputMonitor.start()
            }
            self?.glow(busy)
            self?.inputMonitor.resetBaseline()
        }.store(in: &watchers)
        inputMonitor.isBusy = { [weak self] in self?.model.busy ?? false }
        inputMonitor.isPromptOpen = { [weak self] in !(self?.model.prompt.isEmpty ?? true) }
        inputMonitor.isPanelKey = { [weak self] in self?.panel.isKeyWindow ?? false }
        inputMonitor.ownWindowQuartzFrames = { [weak self] in
            guard let self else { return [] }
            var frames = [CGRect]()
            if self.panel.isVisible, let rect = Self.quartzRect(for: self.panel.frame) { frames.append(rect) }
            if let results = self.results, results.isVisible, let rect = Self.quartzRect(for: results.frame) { frames.append(rect) }
            return frames
        }
        inputMonitor.onDoubleEscape = { [weak self] in
            self?.model.clear()
            self?.show(nil)
        }
        inputMonitor.onInterrupt = { [weak self] reason in
            self?.model.interrupt(reason)
        }
        inputMonitor.onRestoreCursor = { [weak self] parked in
            self?.model.restoreCursor(to: parked)
        }
        inputMonitor.start()
        NSWorkspace.shared.notificationCenter.addObserver(self, selector: #selector(reset), name: NSWorkspace.willSleepNotification, object: nil)
        NSWorkspace.shared.notificationCenter.addObserver(self, selector: #selector(reset), name: NSWorkspace.sessionDidResignActiveNotification, object: nil)
        DistributedNotificationCenter.default().addObserver(self, selector: #selector(reset), name: .init("com.apple.screenIsLocked"), object: nil)
        Timer.scheduledTimer(withTimeInterval: 0.2, repeats: true) { [weak self] _ in
            MainActor.assumeIsolated {
                guard let self else { return }
                if !self.panel.occlusionState.contains(.visible) && (self.model.recording || self.model.busy || self.model.continuous) {
                    self.model.interrupt("面板不可见，已停止")
                }
                if !self.model.busy && self.marker.isVisible { self.pointer(nil) }
                self.model.poll()
            }
        }
        if CommandLine.arguments.contains("--panel-test") {
            model.config = false
            present(false)
            DispatchQueue.main.asyncAfter(deadline: .now() + 0.6) {
                guard self.panel.isVisible, self.panel.frame.height == 58, self.panel.contentView?.frame.width ?? 0 >= 360 else { exit(2) }
                guard self.panel.contentView?.acceptsFirstMouse(for: nil) == true else { exit(12) }
                var panelDragged = false
                self.panel.beginDrag = { _ in panelDragged = true }
                if let gripDown = NSEvent.mouseEvent(with: .leftMouseDown, location: CGPoint(x: 18, y: 29), modifierFlags: [],
                                                     timestamp: ProcessInfo.processInfo.systemUptime, windowNumber: self.panel.windowNumber,
                                                     context: nil, eventNumber: 1, clickCount: 1, pressure: 1),
                   let gripUp = NSEvent.mouseEvent(with: .leftMouseUp, location: CGPoint(x: 18, y: 29), modifierFlags: [],
                                                   timestamp: ProcessInfo.processInfo.systemUptime + 0.01, windowNumber: self.panel.windowNumber,
                                                   context: nil, eventNumber: 2, clickCount: 1, pressure: 0),
                   let rightClick = NSEvent.mouseEvent(with: .rightMouseDown, location: CGPoint(x: 18, y: 29), modifierFlags: [],
                                                       timestamp: ProcessInfo.processInfo.systemUptime + 0.02, windowNumber: self.panel.windowNumber,
                                                       context: nil, eventNumber: 3, clickCount: 1, pressure: 1) {
                    self.panel.sendEvent(gripDown)
                    self.panel.sendEvent(gripUp)
                    guard panelDragged, self.panel.contentView?.menu(for: rightClick) != nil else { exit(13) }
                } else { exit(13) }
                panelDragged = false
                if let fieldDown = NSEvent.mouseEvent(with: .leftMouseDown, location: CGPoint(x: 140, y: 29), modifierFlags: [],
                                                      timestamp: ProcessInfo.processInfo.systemUptime + 0.03, windowNumber: self.panel.windowNumber,
                                                      context: nil, eventNumber: 4, clickCount: 1, pressure: 1),
                   let fieldUp = NSEvent.mouseEvent(with: .leftMouseUp, location: CGPoint(x: 140, y: 29), modifierFlags: [],
                                                    timestamp: ProcessInfo.processInfo.systemUptime + 0.04, windowNumber: self.panel.windowNumber,
                                                    context: nil, eventNumber: 5, clickCount: 1, pressure: 0) {
                    self.panel.sendEvent(fieldDown)
                    self.panel.sendEvent(fieldUp)
                    guard !panelDragged else { exit(14) }
                } else { exit(14) }
                self.panel.beginDrag = nil
                if !(self.panel.firstResponder is NSTextView) { self.panel.selectNextKeyView(nil) }
                guard let editor = self.panel.firstResponder as? NSTextView,
                      let event = NSEvent.keyEvent(with: .keyDown, location: .zero, modifierFlags: .command,
                                                   timestamp: 0, windowNumber: self.panel.windowNumber, context: nil,
                                                   characters: "a", charactersIgnoringModifiers: "a", isARepeat: false, keyCode: 0) else { exit(3) }
                editor.insertText("打开 Hermesh", replacementRange: editor.selectedRange())
                NSApp.sendEvent(event)
                editor.insertText("替换", replacementRange: editor.selectedRange())
                guard editor.string == "替换" else { exit(4) }
                self.model.busy = true
                self.pointer(CGPoint(x: 175, y: 175))
                Task { @MainActor in
                    try? await Task.sleep(for: .milliseconds(320))
                    guard self.marker.isVisible, self.marker.ignoresMouseEvents, self.glows.count == NSScreen.screens.count else { exit(5) }
                    try? await Task.sleep(for: .seconds(1))
                    guard !self.marker.isVisible, self.motion == nil else { exit(6) }
                    self.pointer(CGPoint(x: 335, y: 215))
                    try? await Task.sleep(for: .milliseconds(80))
                    guard self.marker.isVisible else { exit(7) }
                    self.show(ResultCard(title: "测试", items: ["一", "二"]))
                    guard let results = self.results, results.isVisible, results.isMovableByWindowBackground,
                          results.contentView?.acceptsFirstMouse(for: nil) == true else { exit(9) }
                    var resultsDragged = false
                    results.beginDrag = { _ in resultsDragged = true }
                    if let cardDown = NSEvent.mouseEvent(with: .leftMouseDown, location: CGPoint(x: 80, y: results.frame.height - 62),
                                                         modifierFlags: [], timestamp: ProcessInfo.processInfo.systemUptime,
                                                         windowNumber: results.windowNumber, context: nil, eventNumber: 6, clickCount: 1, pressure: 1),
                       let cardUp = NSEvent.mouseEvent(with: .leftMouseUp, location: CGPoint(x: 80, y: results.frame.height - 62),
                                                       modifierFlags: [], timestamp: ProcessInfo.processInfo.systemUptime + 0.01,
                                                       windowNumber: results.windowNumber, context: nil, eventNumber: 7, clickCount: 1, pressure: 0) {
                        results.sendEvent(cardDown)
                        results.sendEvent(cardUp)
                    }
                    results.beginDrag = nil
                    guard resultsDragged else { exit(15) }
                    self.reset()
                    try? await Task.sleep(for: .milliseconds(250))
                    guard !self.marker.isVisible, self.motion == nil, self.glows.isEmpty, self.results == nil else { exit(8) }
                    let store = self.model.historyStore
                    guard let recorder = try? RunRecorder(store: store, goal: "面板测试", profile: Profile()) else { exit(11) }
                    recorder.add("点击")
                    recorder.end("已停止", "用户接管")
                    self.model.showHistory?()
                    try? await Task.sleep(for: .milliseconds(150))
                    try? FileManager.default.removeItem(at: store.root)
                    guard self.historyWindow?.isVisible == true else { exit(10) }
                    self.historyWindow?.close()
                    self.inputMonitor.stop()
                    print("PASS history, select all, pointer, glow, result cards and reset")
                    exit(0)
                }
            }
            return
        }
        FileHandle.standardInput.readabilityHandler = { handle in
            let data = handle.availableData
            DispatchQueue.main.async {
                if data.isEmpty { self.quit(); return }
                for byte in data {
                    switch byte {
                    case 68: self.model.settingsOnly = true; self.present(true)
                    case 67: self.model.settingsOnly = false; self.present(true)
                    case 83:
                        self.model.settingsOnly = false
                        if self.model.config { self.model.leaveSettings() }
                        self.present(false)
                    default: self.quit(); return
                    }
                    FileHandle.standardOutput.write(Data([82]))
                }
            }
        }
    }

    private func present(_ settings: Bool) {
        if settings { model.clear(); model.config = true }
        panel.orderFrontRegardless()
        panel.makeKey()
    }

    private static func quartzRect(for frame: NSRect) -> CGRect? {
        guard let height = NSScreen.screens.first?.frame.height else { return nil }
        return CGRect(x: frame.minX, y: height - frame.maxY, width: frame.width, height: frame.height)
    }

    @objc private func reset() {
        model.clear()
        show(nil)
        historyWindow?.close()
        historyWindow = nil
        panel.orderOut(nil)
    }

    func applicationWillTerminate(_ notification: Notification) {
        inputMonitor.stop()
        model.interrupt()
        pointer(nil)
    }

    func windowWillClose(_ notification: Notification) { quit() }

    private func quit() {
        model.clear()
        NSApp.terminate(nil)
    }
}

MainActor.assumeIsolated {
    let host = Host()
    NSApplication.shared.delegate = host
    withExtendedLifetime(host) { NSApplication.shared.run() }
}
