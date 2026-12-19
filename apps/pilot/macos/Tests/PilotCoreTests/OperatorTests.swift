import Foundation
import CoreGraphics
import Testing
import PilotCore

private func call(_ name: String, _ arguments: Object) -> Call { Call(id: UUID().uuidString, name: name, arguments: arguments) }

@Test func coordinatesAcceptQwenShapesAndRejectOutOfRange() throws {
    #expect(try ComputerAction(call("click", ["coordinate": [964, 12]])) == .click(x: 964, y: 12, button: .left, count: 1))
    #expect(try ComputerAction(call("click", ["coordinate": "[937, 13]", "count": 2])) == .click(x: 937, y: 13, button: .left, count: 2))
    #expect(throws: ComputerAction.Invalid.self) { try ComputerAction(call("click", ["coordinate": [1190, 13]])) }
    #expect(throws: ComputerAction.Invalid.self) { try ComputerAction(call("click", ["x": 1, "y": 2])) }
    #expect(throws: ComputerAction.Invalid.self) { try ComputerAction(call("launch_missiles", [:])) }
}

@Test func shotMapsModelCoordinatesToDisplayPoints() {
    let shot = Shot(jpeg: Data(), frame: CGRect(x: 1440, y: 0, width: 1920, height: 1080))
    #expect(shot.point(0, 0) == CGPoint(x: 1440, y: 0))
    #expect(shot.point(500, 500) == CGPoint(x: 2400, y: 540))
    #expect(shot.point(1000, 1000) == CGPoint(x: 3360, y: 1080))
}

@Test func scrollAndKeysParse() throws {
    #expect(try ComputerAction(call("scroll", ["direction": "down"])) == .scroll(x: nil, y: nil, dx: 0, dy: -360))
    #expect(try ComputerAction(call("hotkey", ["keys": ["Command", "L"]])) == .key(KeyCombo(flags: .maskCommand, key: .character("l"))))
    #expect(try ComputerAction(call("press_key", ["key": "回车"])) == .key(KeyCombo(flags: [], key: .code(36))))
    #expect(try KeyCombo("cmd+shift+t") == KeyCombo(flags: [.maskCommand, .maskShift], key: .character("t")))
    #expect(throws: ComputerAction.Invalid.self) { try KeyCombo("cmd+a+b") }
    #expect(throws: ComputerAction.Invalid.self) { try KeyCombo("cmd") }
}

@Test func killShortcutsAreForbidden() throws {
    for spec in ["cmd+q", "cmd+shift+q", "ctrl+cmd+q", "cmd+opt+esc"] { #expect(try KeyCombo(spec).forbidden, "\(spec)") }
    for spec in ["cmd+l", "cmd+w", "q", "escape", "cmd+a"] { #expect(try !KeyCombo(spec).forbidden, "\(spec)") }
}

@Test func finishKeepsItems() throws {
    let action = try ComputerAction(call("finish_task", ["message": "done", "title": "12月18日", "items": ["a", "", "b", 3]]))
    #expect(action == .finish(message: "done", title: "12月18日", items: ["a", "b"]))
}

@Test func qwenTurnsBindFramesToAnAudioCommit() throws {
    let wire = Wire(Profile())
    let jpeg = Data([255, 216, 255])
    let first = wire.turn(text: "goal", frame: jpeg).compactMap { $0["type"] as? String }
    #expect(first == ["input_audio_buffer.append", "input_image_buffer.append", "conversation.item.create",
                      "input_audio_buffer.commit", "response.create"])
    #expect(wire.frame(jpeg).map { $0["type"] as? String } == ["input_audio_buffer.append", "input_image_buffer.append"])
    let call = Call(id: "c1", name: "click", arguments: [:])
    let speech = Data(repeating: 7, count: 6400)
    let next = wire.results([(call, "Clicked.")], frame: jpeg, audio: speech).compactMap { $0["type"] as? String }
    #expect(next == ["input_audio_buffer.append", "input_audio_buffer.append",
                     "input_image_buffer.append", "input_audio_buffer.commit",
                     "conversation.item.create", "response.create"])
    #expect(wire.text("hi").compactMap { $0["type"] as? String } == ["conversation.item.create", "response.create"])
}

@Test func otherServicesStreamFramesWithoutRequestingResponses() {
    for service in [Service.openAI, .gemini] {
        var profile = Profile()
        profile.service = service
        let frame = Wire(profile).frame(Data([1]))
        #expect(!frame.contains { $0["type"] as? String == "response.create" })
        #expect(JSONSerialization.isValidJSONObject(Wire(profile).turn(text: "x", audio: Data(count: 3200), frame: Data([1]))))
    }
}

@Test func defaultScrollPointTargetsFrontmostWindowOrDisplayCenter() {
    let display = CGRect(x: 1440, y: 0, width: 1920, height: 1080)
    let window = CGRect(x: 1640, y: 100, width: 1000, height: 800)
    #expect(Shot.defaultScrollPoint(windowRect: window, displayFrame: display) == CGPoint(x: 2140, y: 540))

    let clipped = CGRect(x: 1200, y: 0, width: 640, height: 600)
    #expect(Shot.defaultScrollPoint(windowRect: clipped, displayFrame: display) == CGPoint(x: 1640, y: 330))

    let fallback = CGPoint(x: 2400, y: 594)
    #expect(Shot.defaultScrollPoint(windowRect: nil, displayFrame: display) == fallback)
    #expect(Shot.defaultScrollPoint(windowRect: CGRect(x: 1500, y: 20, width: 40, height: 40), displayFrame: display) == fallback)
}

@Test func fingerprintsMatchIgnoresSmallJitterAndEmptyValues() {
    #expect(!Shot.fingerprintsMatch([], []))
    let base = [UInt8](repeating: 100, count: 1440)
    var jitter = base
    for i in jitter.indices { jitter[i] = i.isMultiple(of: 2) ? 105 : 95 }
    #expect(Shot.fingerprintsMatch(base, jitter))

    var changed = base
    for i in 0..<20 { changed[i] = 220 }
    #expect(!Shot.fingerprintsMatch(base, changed))
}

@Test func stallGuardCatchesNoChangeAndMacroCyclesWithoutFalsePositives() {
    func shot(_ value: UInt8) -> Shot {
        Shot(jpeg: Data([value]), frame: CGRect(x: 0, y: 0, width: 1000, height: 600),
             fingerprint: [UInt8](repeating: value, count: 1440))
    }

    // 1a. Distinct actions with consecutive unchanged frames warn on 2nd/3rd and stop on 4th.
    var noChangeGuard = StallGuard()
    let blank = shot(240)
    let down = ComputerAction.scroll(x: 500, y: 500, dx: 0, dy: -360)
    #expect(noChangeGuard.record(actions: [down], before: blank, after: blank) == .ok)
    if case .warn = noChangeGuard.record(actions: [.click(x: 100, y: 100, button: .left, count: 1)], before: blank, after: blank) {} else { Issue.record("expected warn at 2") }
    if case .warn = noChangeGuard.record(actions: [.click(x: 300, y: 300, button: .left, count: 1)], before: blank, after: blank) {} else { Issue.record("expected warn at 3") }
    #expect(noChangeGuard.record(actions: [.click(x: 500, y: 500, button: .left, count: 1)], before: blank, after: blank) == .stop("画面连续无变化，已停止。"))

    // 1b. Identical scrolls on an unchanged frame warn on 2nd and stop on 3rd.
    var sameScrollGuard = StallGuard()
    #expect(sameScrollGuard.record(actions: [down], before: blank, after: blank) == .ok)
    if case .warn = sameScrollGuard.record(actions: [down], before: blank, after: blank) {} else { Issue.record("expected warn at 2") }
    #expect(sameScrollGuard.record(actions: [down], before: blank, after: blank) == .stop("检测到重复循环且无进展，已停止。"))

    // 2. Macro-cycle (click -> type(varied) -> wait -> click -> wait) warns on cycle 2 and stops on cycle 3.
    var cycleGuard = StallGuard()
    let home = shot(40)
    let popup = shot(180)
    let typed = shot(210)
    let openTabSearch = ComputerAction.click(x: 64, y: 55, button: .left, count: 1)
    let dismissLogo = ComputerAction.click(x: 54, y: 180, button: .left, count: 1)

    #expect(cycleGuard.record(actions: [openTabSearch], before: home, after: popup) == .ok)
    #expect(cycleGuard.record(actions: [.type("阿里巴巴云计算新闻", enter: true)], before: popup, after: typed) == .ok)
    #expect(cycleGuard.record(actions: [.wait(3)], before: typed, after: typed) == .ok)
    #expect(cycleGuard.record(actions: [dismissLogo], before: typed, after: home) == .ok)
    #expect(cycleGuard.record(actions: [.wait(2)], before: home, after: home) == .ok)

    if case .warn = cycleGuard.record(actions: [openTabSearch], before: home, after: popup) {} else { Issue.record("expected macro-cycle warn") }
    #expect(cycleGuard.record(actions: [.type("site:aliyun.com 新闻", enter: true)], before: popup, after: typed) == .ok)
    if case .warn = cycleGuard.record(actions: [dismissLogo], before: typed, after: home) {} else { Issue.record("expected dismiss warn") }

    if case .stop = cycleGuard.record(actions: [openTabSearch], before: home, after: popup) {} else { Issue.record("expected macro-cycle stop on cycle 3") }

    // 3. Legitimate scrolling that advances the page every time never triggers.
    var scrollGuard = StallGuard()
    for step in 0..<10 {
        let before = shot(UInt8(step * 20))
        let after = shot(UInt8((step + 1) * 20))
        #expect(scrollGuard.record(actions: [down], before: before, after: after) == .ok)
    }

    // 4. ask_user resets stagnation state.
    var askGuard = StallGuard()
    #expect(askGuard.record(actions: [down], before: blank, after: blank) == .ok)
    if case .warn = askGuard.record(actions: [down], before: blank, after: blank) {} else { Issue.record("expected warn before ask") }
    #expect(askGuard.record(actions: [.ask("请验证")], before: blank, after: blank) == .ok)
    #expect(askGuard.record(actions: [down], before: blank, after: blank) == .ok)
}
