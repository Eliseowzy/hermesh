import SwiftUI
import AVFoundation
import PilotCore

@MainActor final class Assistant: ObservableObject {
    @Published var profile: Profile {
        didSet {
            guard oldValue != profile else { return }
            if oldValue.service != profile.service || oldValue.region != profile.region ||
                oldValue.model != profile.model || oldValue.workspace != profile.workspace {
                secret = ""
            }
            if config { status = "" }
        }
    }
    @Published var settingsOnly = false
    @Published var config = false
    @Published var secret = "" { didSet { if config { status = "" } } }
    @Published var minutes = UserDefaults.standard.object(forKey: "pilot.minutes") as? Int ?? 10 {
        didSet { UserDefaults.standard.set(minutes, forKey: "pilot.minutes") }
    }
    @Published var draft = "" { didSet { lastInput = Date() } }
    @Published var question = ""
    @Published var answer = ""
    @Published var status = ""
    @Published var busy = false
    @Published var recording = false
    @Published var continuous = false
    @Published var speak = false
    /// A question from the model that waits for the user.
    @Published var prompt = ""
    @Published var consentNeeded = false

    var showHistory: (() -> Void)?
    var historyStore = RunStore.local
    var historyEnabled: () -> Bool = { UserDefaults.standard.bool(forKey: "pilot.history") }
    private var history: RunRecorder?
    private var historyFailed = false

    private func endHistory(_ state: String, _ message: String) {
        history?.end(state, message)
        if historyFailed || history?.failed == true { status = [status, "运行历史保存失败"].filter { !$0.isEmpty }.joined(separator: " · ") }
        history = nil
        historyFailed = false
    }

    var resizePanel: ((CGFloat) -> Void)?
    var showPointer: ((CGPoint?) -> Void)?
    var showResults: ((ResultCard?) -> Void)?
    /// Give keyboard focus back to the user's app before Pilot types.
    var yieldFocus: (() -> Void)?

    let interruption = InputInterruption()
    let sharedPointer = SharedPointerState()
    private let mic = Microphone()
    private let speaker = AVSpeechSynthesizer()
    private let connect: @MainActor (Profile, String?) throws -> Conversation
    private let hands: Hands
    private let desktop: Desktop?
    private let eyes: Eyes
    private let permitted: () -> Bool
    private var task: Task<Void, Never>?
    private var connection: Conversation?
    private var pilot: Operator?
    private var micTimeout: Task<Void, Never>?
    private var reply: CheckedContinuation<String?, Never>?
    private var pending: Input?
    private var epoch = UUID()
    private var requesting = false
    private var lastInput = Date()

    init(connect: @escaping @MainActor (Profile, String?) throws -> Conversation = { profile, draft in
             try Transport(profile: profile, key: draft ?? Vault.secret(Vault.account(profile)))
         },
         hands: Hands? = nil, eyes: Eyes? = nil,
         permitted: @escaping () -> Bool = { AXIsProcessTrusted() && CGPreflightScreenCaptureAccess() }) {
        self.connect = connect
        let ownedDesktop = hands == nil ? Desktop(sharedPointer: sharedPointer) : nil
        self.desktop = ownedDesktop
        self.hands = hands ?? ownedDesktop!
        self.eyes = eyes ?? Screen()
        self.permitted = permitted
        profile = UserDefaults.standard.data(forKey: "profile").flatMap { try? JSONDecoder().decode(Profile.self, from: $0) } ?? Profile()
        if let ownedDesktop {
            ownedDesktop.showPointer = { [weak self] in self?.showPointer?($0) }
            ownedDesktop.checkPointerValid = { [interruption] in interruption.isActiveActionValid() }
        }
    }

    func restoreCursor(to point: CGPoint) {
        desktop?.restoreCursor(to: point)
    }

    // MARK: Settings

    private var draftKey: String { secret.trimmingCharacters(in: .whitespacesAndNewlines) }

    var configurationIssue: String? {
        if !profile.validModelID { return "请填写有效的模型 ID" }
        if profile.endpoint == nil { return "请检查业务空间 ID 和地域" }
        if !secret.isEmpty && (draftKey.isEmpty || draftKey.contains(where: { $0.isWhitespace })) {
            return "请检查 API Key，密钥中不能有空格"
        }
        return nil
    }

    func leaveSettings() {
        clear()
        profile = UserDefaults.standard.data(forKey: "profile").flatMap { try? JSONDecoder().decode(Profile.self, from: $0) } ?? Profile()
        config = false
    }

    func save() {
        if let issue = configurationIssue { status = issue; return }
        do {
            let account = try Vault.account(profile)
            if !secret.isEmpty { try Vault.save(draftKey, for: account) } else { _ = try Vault.secret(account) }
            UserDefaults.standard.set(try JSONEncoder().encode(profile), forKey: "profile")
            secret = ""
            status = "已保存设置，密钥已存入本机钥匙串"
            config = settingsOnly
        } catch {
            status = secret.isEmpty ? "未能读取已保存的密钥，请填写 API Key" : "未能保存密钥，请检查本机钥匙串权限"
        }
    }

    func forget() {
        do { try Vault.forget(Vault.account(profile)); secret = ""; status = "已清除当前模型的密钥" }
        catch { status = "无法清除，请检查钥匙串" }
    }

    /// Sends one synthetic text turn. Never screen content.
    func testConnection() {
        guard !busy else { return }
        if let issue = configurationIssue { status = issue; return }
        busy = true
        status = "正在测试连接…"
        let id = epoch
        task = Task {
            var message = "文字往返成功"
            do {
                let transport = try connect(profile, secret.isEmpty ? nil : draftKey)
                defer { transport.close() }
                try await transport.setup("Reply briefly.", tools: [])
                try await transport.send(transport.wire.text("Reply with OK"))
                var done = false
                while !done { for event in try await transport.next() { if case .end = event { done = true } } }
            } catch { message = Self.explain(error) }
            guard id == epoch else { return }
            busy = false
            status = message
        }
    }

    // MARK: Lifecycle

    func clear(keepingDraft: Bool = false) {
        interrupt("")
        if !keepingDraft { draft = "" }
        question = ""
        answer = ""
        secret = ""
        status = ""
        showResults?(nil)
        lastInput = Date()
    }

    func interrupt(_ reason: String = "已停止", failed: Bool = false) {
        epoch = UUID()
        task?.cancel()
        task = nil
        connection?.close()
        connection = nil
        pilot = nil
        hands.releaseAll()
        desktop?.restoreParkedCursor()
        interruption.reset()
        micTimeout?.cancel()
        requesting = false
        mic.stop()
        recording = false
        continuous = false
        speaker.stopSpeaking(at: .immediate)
        let waiting = reply
        reply = nil
        prompt = ""
        waiting?.resume(returning: nil)
        consentNeeded = false
        busy = false
        showPointer?(nil)
        status = reason
        endHistory(failed ? "失败" : "已停止", reason)
    }

    func poll() {
        if continuous && recording && mic.ended { endVoice() }
        if !config && !busy && Date().timeIntervalSince(lastInput) > 300 { clear() }
    }

    // MARK: Tasks

    /// The text bar: answers a pending question, otherwise starts a new goal.
    func submit() {
        let text = draft.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !text.isEmpty else { return }
        draft = ""
        if !prompt.isEmpty { answerPrompt(text); return }
        start(.text(text))
    }

    func answerPrompt(_ text: String) {
        let waiting = reply
        reply = nil
        prompt = ""
        waiting?.resume(returning: text)
    }

    func acceptConsent() {
        UserDefaults.standard.set(true, forKey: "pilot.consent")
        consentNeeded = false
        if let pending { start(pending) }
    }

    func revokeConsent() { UserDefaults.standard.removeObject(forKey: "pilot.consent") }

    func start(_ input: Input) {
        guard !settingsOnly else { return }
        if let issue = configurationIssue { status = "右键打开模型设置 · " + issue; return }
        let auto = continuous
        interrupt("")
        if case .text(let goal) = input { question = goal } else { question = "语音指令" }
        answer = ""
        showResults?(nil)
        guard UserDefaults.standard.bool(forKey: "pilot.consent") else {
            pending = input
            consentNeeded = true
            return
        }
        guard permitted() else {
            let key = kAXTrustedCheckOptionPrompt.takeUnretainedValue() as String
            _ = AXIsProcessTrustedWithOptions([key: true] as CFDictionary)
            if !CGPreflightScreenCaptureAccess() { CGRequestScreenCaptureAccess() }
            status = "需要辅助功能与屏幕录制权限。授权后重新打开 Pilot。"
            return
        }
        if historyEnabled() {
            do {
                _ = try historyStore.load()
                history = try RunRecorder(store: historyStore, goal: question, profile: profile)
            } catch { historyFailed = true }
        }
        busy = true
        status = "正在连接…"
        yieldFocus?()
        let id = epoch
        task = Task {
            do {
                guard id == epoch else { return }
                let conversation = try connect(profile, nil)
                connection = conversation
                let pilot = Operator(conversation: conversation, hands: hands, eyes: eyes, seconds: minutes * 60,
                                     interruption: interruption)
                pilot.history = history
                self.pilot = pilot
                pilot.ask = { [weak self] question in await self?.ask(question) }
                pilot.progress = { [weak self] step, text in
                    guard let self, self.epoch == id else { return }
                    self.status = step == 0 ? text : "第 \(step) 步 · \(text)"
                }
                let outcome = try await pilot.run(input)
                guard id == epoch else { return }
                finish(outcome, resumeVoice: auto)
            } catch {
                guard id == epoch else { return }
                interrupt(Self.explain(error), failed: true)
            }
        }
    }

    private func ask(_ question: String) async -> String? {
        showPointer?(nil)
        desktop?.restoreParkedCursor()
        prompt = question
        return await withCheckedContinuation { reply = $0 }
    }

    private func finish(_ outcome: Outcome, resumeVoice: Bool) {
        connection?.close()
        connection = nil
        pilot = nil
        hands.releaseAll()
        desktop?.restoreParkedCursor()
        interruption.reset()
        busy = false
        status = ""
        showPointer?(nil)
        switch outcome {
        case .answer(let text): answer = text
        case .finished(let message, let card):
            answer = message
            showResults?(card)
        }
        endHistory("已完成", answer)
        if speak && !answer.isEmpty { speaker.speak(AVSpeechUtterance(string: answer)) }
        if resumeVoice { beginVoice(automatic: true) }
    }

    static func explain(_ error: Error) -> String {
        switch error {
        case Failure.permissions: "需要辅助功能与屏幕录制权限，请在系统设置中授权。"
        case Failure.limit: "已到单次任务时长上限，已停止。"
        case Failure.key: "请先在模型设置中填写 API Key"
        case Failure.interrupted, is CancellationError: "已停止"
        case Failure.stalled(let message): message
        case Failure.server(let code, let message):
            if code == "data_inspection_failed" { "当前画面或内容被模型服务的安全审核拦截，已停止。" }
            else { "模型服务返回错误：" + (message ?? code ?? "未知错误") }
        default: "连接中断或响应不兼容，请检查服务和模型"
        }
    }

    // MARK: Voice

    /// Starts listening. While a task runs, speech steers it instead of replacing it.
    func beginVoice(automatic: Bool = false) {
        guard !settingsOnly else { return }
        let steering = busy && pilot != nil
        if !steering && (recording || !automatic) { interrupt("") }
        lastInput = Date()
        continuous = automatic
        requesting = true
        let id = epoch
        Task {
            let granted = await AVCaptureDevice.requestAccess(for: .audio)
            guard id == epoch, requesting else { return }
            requesting = false
            guard granted else { status = "麦克风不可用，仍可输入文字"; return }
            do {
                try mic.start(rate: Wire(profile).rate, automatic: automatic)
                recording = true
                if !steering { status = automatic ? "正在听 · 说完自动发送" : "正在录音" }
                micTimeout = Task {
                    try? await Task.sleep(for: .seconds(30))
                    if !Task.isCancelled && recording { mic.stop(); recording = false }
                }
            } catch { status = "无法启动麦克风" }
        }
    }

    func endVoice() {
        requesting = false
        guard recording else { return }
        recording = false
        micTimeout?.cancel()
        guard let bytes = mic.stop() else { if !busy { interrupt("录音过短或不可用，请重试") }; return }
        if steer(bytes) {
            if continuous { beginVoice(automatic: true) }
            return
        }
        start(.audio(bytes))
    }

    /// Speech during a task updates it instead of replacing it.
    @discardableResult func steer(_ audio: Data) -> Bool {
        guard busy, let pilot else { return false }
        pilot.say(audio)
        status = "已收到补充，会在下一步生效"
        return true
    }
}
