import Testing
import Foundation
import CoreGraphics
import PilotCore
@testable import PilotAssistant

/// A scripted full-duplex session. Each queue entry is what one server read returns.
@MainActor private final class Live: Conversation {
    var wire = Wire(Profile())
    var sent = [[Object]]()
    var instructions = ""
    var offered = [String]()
    var finished = false
    var queue = [[Event]]()
    var delay: Duration?
    func send(_ events: [Object]) async throws { sent.append(events) }
    func setup(_ prompt: String, tools: [Object]) async throws { instructions = prompt; offered = tools.compactMap { $0["name"] as? String } }
    func next() async throws -> [Event] {
        if let delay { try await Task.sleep(for: delay) }
        return queue.isEmpty ? [.text("no more"), .end] : queue.removeFirst()
    }
    func close() { finished = true }
    var types: [[String]] { sent.map { $0.compactMap { $0["type"] as? String } } }
    var outputs: [String] {
        sent.flatMap { $0 }.compactMap { ($0["item"] as? Object).flatMap { $0["type"] as? String == "function_call_output" ? $0["output"] as? String : nil } }
    }
}

@MainActor private final class FakeHands: Hands {
    var actions = [ComputerAction]()
    var refuse = false
    var releases = 0
    var onPerform: ((ComputerAction) throws -> String?)?
    func perform(_ action: ComputerAction, on shot: Shot) async throws -> String {
        if refuse { throw Refusal(reason: "floor") }
        if let custom = try onPerform?(action) {
            actions.append(action)
            return custom
        }
        actions.append(action)
        return "done"
    }
    func releaseAll() { releases += 1 }
}

@MainActor private final class FakeEyes: Eyes {
    var captures = 0
    var fingerprints: [[UInt8]] = []
    func capture() async throws -> Shot {
        captures += 1
        let fp: [UInt8] = fingerprints.isEmpty ? [] : fingerprints[min(captures - 1, fingerprints.count - 1)]
        return Shot(jpeg: Data([UInt8(captures % 250)]), frame: CGRect(x: 0, y: 0, width: 1000, height: 500), fingerprint: fp)
    }
    func settle() async throws {}
    func context() -> String { "Frontmost app: Test." }
}

private func tools(_ items: (String, Object)...) -> [Event] {
    [.tools(items.map { Call(id: UUID().uuidString, name: $0.0, arguments: $0.1) })]
}

@MainActor private func make(_ live: Live, hands: FakeHands? = nil, eyes: Eyes? = nil) -> Assistant {
    UserDefaults.standard.set(true, forKey: "pilot.consent")
    let assistant = Assistant(connect: { _, _ in live }, hands: hands ?? FakeHands(), eyes: eyes ?? FakeEyes(), permitted: { true })
    assistant.profile = Profile()
    assistant.historyEnabled = { false }
    return assistant
}

@MainActor private func waitFor(_ condition: () -> Bool) async throws {
    for _ in 0..<300 {
        if condition() { return }
        try await Task.sleep(for: .milliseconds(10))
    }
    throw Failure.connection
}

@Test @MainActor func newsTaskRunsToFinishWithCards() async throws {
    let live = Live()
    let hands = FakeHands()
    live.queue = [
        tools(("open_app", ["name": "Google Chrome"])),
        tools(("hotkey", ["keys": ["cmd", "l"]]), ("type", ["text": "今日新闻", "press_enter": true])),
        tools(("click", ["coordinate": [198, 118]])),
        tools(("scroll", ["direction": "down"])),
        tools(("finish_task", ["message": "已整理 5 条新闻", "title": "12月18日 · 五条新闻", "items": ["一", "二", "三", "四", "五"]])),
    ]
    let assistant = make(live, hands: hands)
    var shown: ResultCard?
    assistant.showResults = { shown = $0 }
    assistant.draft = "搜索5条今日新闻总结成摘要给我"
    assistant.submit()
    try await waitFor { !assistant.busy }
    #expect(hands.actions.count == 5)
    #expect(hands.actions[3] == .click(x: 198, y: 118, button: .left, count: 1))
    #expect(assistant.answer == "已整理 5 条新闻")
    #expect(shown?.items.count == 5)
    #expect(live.offered.contains("click") && live.offered.contains("finish_task"))
    // First turn carries the goal and a frame; every result turn carries a fresh frame and asks for the next response.
    #expect(live.types.first == ["input_audio_buffer.append", "input_image_buffer.append", "conversation.item.create",
                                 "input_audio_buffer.commit", "response.create"])
    let resultTurns = live.sent.filter { batch in
        batch.contains { ($0["type"] as? String) == "input_audio_buffer.commit" } &&
        batch.contains { ($0["item"] as? Object)?["type"] as? String == "function_call_output" }
    }
    #expect(resultTurns.count == 4)
    #expect(live.outputs.count == 5)
    #expect(live.finished)
}

@Test @MainActor func narrationGetsAFreshFrameInsteadOfEndingTheTask() async throws {
    let live = Live()
    let hands = FakeHands()
    live.queue = [tools(("open_app", ["name": "browser"])), [.text("已经打开了百度新闻页面，让我查看具体的新闻内容。"), .end],
                  tools(("scroll", ["direction": "down"])), tools(("finish_task", ["message": "好了"]))]
    let assistant = make(live, hands: hands)
    assistant.draft = "搜索今日新闻"
    assistant.submit()
    try await waitFor { !assistant.busy }
    #expect(hands.actions.count == 2)
    #expect(assistant.answer == "好了")
    // The narration turn is answered with a frame only: no injected instruction text.
    let narrationReply = live.types[2]
    #expect(narrationReply == ["input_audio_buffer.append", "input_image_buffer.append", "input_audio_buffer.commit", "response.create"])
}

@Test @MainActor func plainReplyEndsAfterTheModelHasNothingMore() async throws {
    let live = Live()
    live.queue = [[.text("你好，"), .text("我是 Pilot"), .end], [.end]]
    let assistant = make(live)
    assistant.draft = "你好"
    assistant.submit()
    try await waitFor { !assistant.busy }
    #expect(assistant.answer == "你好，我是 Pilot")
}

@Test @MainActor func invalidAndRefusedActionsGoBackToTheModel() async throws {
    let live = Live()
    let hands = FakeHands()
    hands.refuse = true
    live.queue = [tools(("click", ["coordinate": [5000, 1]]), ("type", ["text": "secret"])),
                  tools(("finish_task", ["message": "交给你了"]))]
    let assistant = make(live, hands: hands)
    assistant.draft = "登录"
    assistant.submit()
    try await waitFor { !assistant.busy }
    #expect(live.outputs.count == 2)
    #expect(live.outputs[0].hasPrefix("Not executed"))
    #expect(live.outputs[1].hasPrefix("Refused: floor"))
    #expect(assistant.answer == "交给你了")
}

@Test @MainActor func askUserWaitsForTheAnswer() async throws {
    let live = Live()
    let hands = FakeHands()
    live.queue = [tools(("ask_user", ["question": "要发送吗？"])), tools(("finish_task", ["message": "未发送"]))]
    let assistant = make(live, hands: hands)
    assistant.draft = "给张三发消息"
    assistant.submit()
    try await waitFor { assistant.prompt == "要发送吗？" }
    #expect(assistant.busy)
    assistant.answerPrompt("No. The user did not approve this.")
    try await waitFor { !assistant.busy }
    #expect(live.outputs.first?.hasPrefix("User replied: No. The user did not approve this.") == true)
    #expect(hands.actions.isEmpty)
}

@Test @MainActor func stoppingDuringAQuestionEndsTheTask() async throws {
    let live = Live()
    live.queue = [tools(("ask_user", ["question": "继续吗？"]))]
    let assistant = make(live)
    assistant.draft = "做点什么"
    assistant.submit()
    try await waitFor { !assistant.prompt.isEmpty }
    assistant.interrupt("已停止")
    try await Task.sleep(for: .milliseconds(50))
    #expect(!assistant.busy && assistant.prompt.isEmpty)
    #expect(live.finished)
    #expect(live.outputs.isEmpty)
}

@Test @MainActor func lateReplyAfterStopIsDiscarded() async throws {
    let live = Live()
    live.delay = .milliseconds(300)
    live.queue = [[.text("late"), .end]]
    let assistant = make(live)
    assistant.draft = "慢任务"
    assistant.submit()
    try await waitFor { !live.sent.isEmpty }
    assistant.interrupt("已停止")
    try await Task.sleep(for: .milliseconds(400))
    #expect(assistant.answer.isEmpty)
    #expect(assistant.status == "已停止")
    #expect(live.finished)
}

@Test @MainActor func speechWhileWorkingJoinsTheNextTurn() async throws {
    let live = Live()
    live.delay = .milliseconds(80)
    live.queue = [tools(("wait", ["seconds": 1])), tools(("finish_task", ["message": "好"]))]
    let assistant = make(live)
    assistant.draft = "打开浏览器"
    assistant.submit()
    try await waitFor { live.sent.count == 1 }
    assistant.steer(Data(repeating: 9, count: 6400))
    try await waitFor { !assistant.busy }
    let resultTurn = try #require(live.sent.first { $0.contains { ($0["item"] as? Object)?["type"] as? String == "function_call_output" } })
    let audio = resultTurn.compactMap { $0["type"] as? String == "input_audio_buffer.append" ? $0["audio"] as? String : nil }
    #expect(audio.joined() == Data(repeating: 9, count: 3200).base64EncodedString() + Data(repeating: 9, count: 3200).base64EncodedString())
}

@Test @MainActor func consentIsAskedOnceBeforeTheFirstTask() async throws {
    let live = Live()
    live.queue = [[.text("好"), .end], [.end]]
    let assistant = make(live)
    UserDefaults.standard.removeObject(forKey: "pilot.consent")
    assistant.draft = "打开浏览器"
    assistant.submit()
    #expect(assistant.consentNeeded && !assistant.busy && live.sent.isEmpty)
    assistant.acceptConsent()
    try await waitFor { !assistant.busy && !live.sent.isEmpty }
    #expect(UserDefaults.standard.bool(forKey: "pilot.consent"))
    #expect(assistant.question == "打开浏览器")
}

@Test @MainActor func runawayGuardStopsTheLoop() async throws {
    let live = Live()
    live.queue = Array(repeating: tools(("wait", ["seconds": 1]), ("wait", ["seconds": 1])), count: 60)
    let hands = FakeHands()
    let assistant = make(live, hands: hands)
    assistant.draft = "循环"
    assistant.submit()
    try await waitFor { !assistant.busy }
    #expect(hands.actions.count == Operator.maxSteps)
    #expect(assistant.status.contains("上限"))
}

@Test @MainActor func spokenGoalStartsTheSameSession() async throws {
    let live = Live()
    live.queue = [[.text("北京明天晴"), .end], [.end]]
    let assistant = make(live)
    assistant.start(.audio(Data(repeating: 1, count: 6400)))
    try await waitFor { !assistant.busy && !live.sent.isEmpty }
    let first = live.types[0]
    #expect(first.filter { $0 == "input_audio_buffer.append" }.count == 2)
    #expect(first.contains("input_image_buffer.append"))
    #expect(assistant.answer == "北京明天晴")
}

@Test @MainActor func keyStaysWithItsDestination() {
    let assistant = Assistant()
    assistant.profile = Profile()
    assistant.secret = "fake-key"
    assistant.profile.workspace = "ws-example"
    #expect(assistant.secret.isEmpty)
    assistant.secret = "fake-key"
    assistant.profile.region = "ap-southeast-1"
    #expect(assistant.secret.isEmpty)
    assistant.secret = "has space"
    #expect(assistant.configurationIssue != nil)
}

@Test @MainActor func workspaceIsOptional() {
    let assistant = Assistant()
    assistant.profile = Profile()
    #expect(assistant.configurationIssue == nil)
    assistant.profile.workspace = "ws?bad"
    #expect(assistant.configurationIssue == "请检查业务空间 ID 和地域")
}

@Test @MainActor func disabledModeNeverRunsTasks() {
    let live = Live()
    let assistant = make(live)
    assistant.settingsOnly = true
    assistant.draft = "Private content"
    assistant.submit()
    #expect(!assistant.busy && live.sent.isEmpty)
}

@Test @MainActor func historyIsOptInAndExportsMatchingFrames() async throws {
    let temp = FileManager.default.temporaryDirectory.appending(path: UUID().uuidString)
    defer { try? FileManager.default.removeItem(at: temp) }
    let live = Live()
    let assistant = make(live)
    assistant.historyStore = RunStore(root: temp.appending(path: "history"))
    live.queue = [tools(("finish_task", ["message": "ok"]))]
    assistant.start(.text("未开启"))
    try await waitFor { !assistant.busy }
    #expect(!FileManager.default.fileExists(atPath: temp.path))

    assistant.historyEnabled = { true }
    live.queue = [tools(("click", ["coordinate": [880, 480]])), tools(("finish_task", ["message": "好了"]))]
    assistant.start(.text("下载报表"))
    try await waitFor { !assistant.busy }
    let store = RunStore(root: assistant.historyStore.root)
    let run = try #require(store.load().first)
    #expect(run.goal == "下载报表" && run.status == "已完成")
    #expect(run.steps.map(\.tool) == [nil, "click", "finish_task"])
    #expect(run.steps[1].point == [880, 480] && run.steps[1].result == "done")
    #expect(run.steps[0].frame == run.steps[1].frame)
    let export = try store.export(run, to: temp)
    #expect(try store.load(now: Date().addingTimeInterval(7 * 86400 + 1)).isEmpty)
    #expect(!FileManager.default.fileExists(atPath: store.folder(run).path))
    #expect(try Data(contentsOf: export.appending(path: #require(run.steps[1].frame))) == Data([2]))
    #expect(try Data(contentsOf: export.appending(path: #require(run.steps[2].frame))) == Data([3]))
    #expect(try String(contentsOf: export.appending(path: "run.json"), encoding: .utf8).contains("下载报表"))
}

@Test @MainActor func historyPreservesRefusalAndTakeover() async throws {
    let temp = FileManager.default.temporaryDirectory.appending(path: UUID().uuidString)
    defer { try? FileManager.default.removeItem(at: temp) }
    let live = Live()
    let hands = FakeHands()
    hands.refuse = true
    let assistant = make(live, hands: hands)
    assistant.historyStore = RunStore(root: temp)
    assistant.historyEnabled = { true }
    live.queue = [tools(("click", ["coordinate": [30, 40]])), tools(("ask_user", ["question": "继续？"]))]
    assistant.start(.text("测试"))
    try await waitFor { !assistant.prompt.isEmpty }
    assistant.interrupt("用户接管")
    let run = try #require(assistant.historyStore.load().first)
    #expect(run.status == "已停止")
    #expect(run.steps[1].result == "Refused: floor")
    #expect(run.steps.last?.result == "用户接管")
}

@Test @MainActor func supplementalFramesDoNotReplaceTheOriginal() throws {
    let store = RunStore(root: FileManager.default.temporaryDirectory.appending(path: UUID().uuidString))
    defer { try? FileManager.default.removeItem(at: store.root) }
    let recorder = try RunRecorder(store: store, goal: "测试补帧", profile: Profile())
    recorder.capture(Data([1]))
    recorder.capture(Data([2]), extra: true)
    recorder.end("失败", "连接中断")
    let run = try #require(store.load().first)
    #expect(run.steps.map(\.title) == ["用户指令", "补充画面", "失败"])
    #expect(run.steps[0].frame != run.steps[1].frame)
    #expect(run.steps.last?.frame == run.steps[1].frame)
}

@Test @MainActor func pointerMoveDuringThinkingDoesNotInterruptTask() async throws {
    let live = Live()
    live.delay = .milliseconds(40)
    live.queue = [tools(("type", ["text": "杭州天气", "press_enter": true])),
                  tools(("finish_task", ["message": "已查询", "title": "杭州天气", "items": ["7°C 小雨"]]))]
    let hands = FakeHands()
    let assistant = make(live, hands: hands)
    var shown: ResultCard?
    assistant.showResults = { shown = $0 }
    assistant.draft = "杭州天气"
    assistant.submit()
    try await waitFor { !live.sent.isEmpty }
    let res = assistant.interruption.record(.pointer)
    #expect(!res.shouldInterrupt)
    try await waitFor { !assistant.busy }
    #expect(hands.actions == [.type("杭州天气", enter: true)])
    #expect(assistant.answer == "已查询")
    #expect(shown == ResultCard(title: "杭州天气", items: ["7°C 小雨"]))
}

@Test @MainActor func pointerMoveAfterFrameDefersClickAndSkipsTrailingBatch() async throws {
    let live = Live()
    live.delay = .milliseconds(60)
    live.queue = [
        tools(("click", ["coordinate": [200, 300]]), ("type", ["text": "杭州天气", "press_enter": true])),
        tools(("click", ["coordinate": [200, 300]])),
        tools(("finish_task", ["message": "完成"])),
    ]
    let hands = FakeHands()
    let assistant = make(live, hands: hands)
    assistant.draft = "搜索杭州天气"
    assistant.submit()
    try await waitFor { !live.sent.isEmpty }
    #expect(!assistant.interruption.record(.pointer).shouldInterrupt)
    try await waitFor { !assistant.busy }
    #expect(hands.actions == [.click(x: 200, y: 300, button: .left, count: 1)])
    #expect(live.outputs.count == 3)
    #expect(live.outputs[0].hasPrefix("Skipped:"))
    #expect(live.outputs[1].hasPrefix("Skipped because the preceding action was skipped"))
    #expect(live.outputs[2].hasPrefix("done"))
    #expect(assistant.answer == "完成")
}

@Test @MainActor func interruptReleasesHeldInputs() async throws {
    let live = Live()
    live.queue = [tools(("ask_user", ["question": "继续？"]))]
    let hands = FakeHands()
    let assistant = make(live, hands: hands)
    assistant.draft = "测试"
    assistant.submit()
    try await waitFor { !assistant.prompt.isEmpty }
    let before = hands.releases
    assistant.interrupt("已停止")
    #expect(hands.releases == before + 1)
}

@Test @MainActor func clickInterruptsActiveTaskAndReleases() async throws {
    let live = Live()
    live.queue = [tools(("click", ["coordinate": [100, 100]]), ("type", ["text": "never", "press_enter": true]))]
    let hands = FakeHands()
    let assistant = make(live, hands: hands)
    hands.onPerform = { _ in
        let res = assistant.interruption.record(.click)
        #expect(res.shouldInterrupt)
        assistant.interrupt("你已接管，已停止。")
        return "done"
    }
    assistant.draft = "测试点击接管"
    assistant.submit()
    try await waitFor { !assistant.busy }
    #expect(assistant.status == "你已接管，已停止。")
    #expect(hands.releases >= 2)
}

@Test @MainActor func keyboardDuringPassiveDefersWithoutKillingWhileActiveKeyboardInterrupts() async throws {
    let live = Live()
    live.queue = [tools(("type", ["text": "abc", "press_enter": false])), tools(("finish_task", ["message": "ok"]))]
    let hands = FakeHands()
    let assistant = make(live, hands: hands)
    var sawActiveInterrupt = false
    hands.onPerform = { action in
        if case .type = action {
            sawActiveInterrupt = assistant.interruption.record(.keyboard).shouldInterrupt
            assistant.interrupt("你已接管，已停止。")
        }
        return "done"
    }
    assistant.draft = "键盘测试"
    assistant.submit()
    try await waitFor { !assistant.busy }
    #expect(sawActiveInterrupt)
    #expect(assistant.status == "你已接管，已停止。")

    let passive = InputInterruption()
    #expect(!passive.record(.keyboard).shouldInterrupt)
}

@Test @MainActor func deferredActionFromHandsSkipsBatchWithoutStopping() async throws {
    let live = Live()
    live.queue = [
        tools(("click", ["coordinate": [100, 200]]), ("type", ["text": "skip me", "press_enter": false])),
        tools(("click", ["coordinate": [100, 200]])),
        tools(("finish_task", ["message": "重试成功"])),
    ]
    let hands = FakeHands()
    var first = true
    hands.onPerform = { _ in
        if first {
            first = false
            throw DeferredAction(reason: "The user moved the pointer after this frame.")
        }
        return "done"
    }
    let assistant = make(live, hands: hands)
    assistant.draft = "测试延迟动作"
    assistant.submit()
    try await waitFor { !assistant.busy }
    #expect(hands.actions == [.click(x: 100, y: 200, button: .left, count: 1)])
    #expect(live.outputs.count == 3)
    #expect(live.outputs[0].hasPrefix("Skipped:"))
    #expect(live.outputs[1].hasPrefix("Skipped because the preceding action was skipped"))
    #expect(live.outputs[2].hasPrefix("done"))
    #expect(assistant.answer == "重试成功")
}

@Test @MainActor func scrollSchemaRequiresCoordinateAndNoChangeWarnsThenStops() async throws {
    let scrollSchema = try #require(Operator.tools.first { $0["name"] as? String == "scroll" })
    let required = (scrollSchema["parameters"] as? Object)?["required"] as? [String]
    #expect(required == ["direction", "coordinate"])

    let live = Live()
    live.queue = [
        tools(("scroll", ["direction": "down", "coordinate": [500, 500], "amount": 3])),
        tools(("click", ["coordinate": [100, 200]])),
        tools(("click", ["coordinate": [300, 400]])),
        tools(("click", ["coordinate": [500, 600]])),
        tools(("finish_task", ["message": "unreachable"])),
    ]
    let hands = FakeHands()
    let eyes = FakeEyes()
    eyes.fingerprints = [[UInt8](repeating: 90, count: 1440)]
    let assistant = make(live, hands: hands, eyes: eyes)
    assistant.draft = "滚动页面"
    assistant.submit()
    try await waitFor { !assistant.busy }

    #expect(hands.actions.count == 4)
    #expect(live.outputs.count == 3)
    #expect(live.outputs[0].contains("No visible change on screen; the target may not be scrollable or reached the boundary."))
    #expect(live.outputs[1].contains("Warning:"))
    #expect(assistant.status == "画面连续无变化，已停止。")
}

@Test @MainActor func macroCycleStopsEvenWhenScreenAlternates() async throws {
    let home = [UInt8](repeating: 40, count: 1440)
    let popup = [UInt8](repeating: 180, count: 1440)
    let typed = [UInt8](repeating: 220, count: 1440)

    let live = Live()
    live.queue = [
        tools(("click", ["coordinate": [64, 55]])),
        tools(("type", ["text": "阿里巴巴云计算新闻", "press_enter": true])),
        tools(("click", ["coordinate": [54, 180]])),
        tools(("click", ["coordinate": [64, 55]])),
        tools(("type", ["text": "阿里云新闻", "press_enter": true])),
        tools(("click", ["coordinate": [54, 180]])),
        tools(("click", ["coordinate": [64, 55]])),
        tools(("finish_task", ["message": "unreachable"])),
    ]
    let eyes = FakeEyes()
    // Initial capture + one capture after each executed tool turn.
    eyes.fingerprints = [home, popup, typed, home, popup, typed, home, popup]
    let hands = FakeHands()
    let assistant = make(live, hands: hands, eyes: eyes)
    assistant.draft = "找阿里巴巴云计算新闻"
    assistant.submit()
    try await waitFor { !assistant.busy }

    #expect(hands.actions.count == 7)
    #expect(assistant.status == "检测到重复循环且无进展，已停止。")
    #expect(live.outputs.contains { $0.contains("repeated this same action") })
}

@Test func screenFingerprintIgnoresTopMenuBarAndDetectsContentChange() throws {
    func image(menuBar: UInt8, body: UInt8) throws -> CGImage {
        let w = 128, h = 100
        var pixels = [UInt8](repeating: body, count: w * h)
        for y in 0..<5 {
            for x in 0..<w { pixels[y * w + x] = menuBar }
        }
        let ctx = try #require(CGContext(data: &pixels, width: w, height: h, bitsPerComponent: 8, bytesPerRow: w,
                                         space: CGColorSpaceCreateDeviceGray(), bitmapInfo: 0))
        return try #require(ctx.makeImage())
    }

    let a = Screen.fingerprint(of: try image(menuBar: 10, body: 120))
    let b = Screen.fingerprint(of: try image(menuBar: 240, body: 120))
    let c = Screen.fingerprint(of: try image(menuBar: 10, body: 200))
    #expect(a.count == 48 * 30)
    #expect(Shot.fingerprintsMatch(a, b))
    #expect(!Shot.fingerprintsMatch(a, c))
}

@Test @MainActor func emptyTurnAfterToolCallNudgesModelInsteadOfFinishingEmpty() async throws {
    let live = Live()
    live.queue = [
        tools(("open_app", ["name": "browser"])),
        [.end],
        tools(("finish_task", ["message": "已整理今日新闻"])),
    ]
    let hands = FakeHands()
    let assistant = make(live, hands: hands)
    assistant.draft = "整理一下今日新闻"
    assistant.submit()
    try await waitFor { !assistant.busy }

    #expect(hands.actions == [.openApp("browser")])
    #expect(assistant.answer == "已整理今日新闻")
    #expect(live.sent.count == 3)
}

@Test @MainActor func repeatedEmptyTurnsAfterToolCallStopWithReason() async throws {
    let live = Live()
    live.queue = [
        tools(("open_app", ["name": "browser"])),
        [.end],
        [.end],
        [.end],
    ]
    let hands = FakeHands()
    let assistant = make(live, hands: hands)
    assistant.draft = "整理一下今日新闻"
    assistant.submit()
    try await waitFor { !assistant.busy }

    #expect(assistant.answer.isEmpty)
    #expect(assistant.status == "模型未返回后续操作，已停止。")
}
