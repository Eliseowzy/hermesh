import XCTest

/// The README's and the website's iPhone screenshots: the app in the demo
/// world of e2e TestReadmeScreens, which serves HERMESH_E2E_CONTROL and
/// names the language (HERMESH_SCREENS_LANG). The iPhone joins while Her's
/// question stands on the desktop, shows the same page and answers it;
/// later it shows her report, as the desktop does. The screenshots are kept
/// in the result bundle, named; it is no test of the app.
final class ReadmeUITests: XCTestCase {
    let app = XCUIApplication()

    private func launch() throws -> (control: String, zh: Bool) {
        let env = ProcessInfo.processInfo.environment
        guard let lang = env["HERMESH_SCREENS_LANG"], let control = env["HERMESH_E2E_CONTROL"] else {
            throw XCTSkip("run by TestReadmeScreens")
        }
        continueAfterFailure = false
        let zh = lang == "zh"
        app.launchArguments = ["-HermeshTestApprove", "-AppleLanguages", zh ? "(zh-Hans)" : "(en)", "-AppleLocale", zh ? "zh_CN" : "en_US"]
        app.launch()
        return (control, zh)
    }

    /// Her's conversation, from wherever the app opens.
    private func openHer() {
        let composer = app.descendants(matching: .any)["her-composer"].firstMatch
        if !composer.waitForExistence(timeout: 20) {
            if app.buttons["menu"].exists { app.buttons["menu"].tap() }
            sleep(1)
            app.descendants(matching: .any)["drawer"].buttons["her-place"].tap()
        }
        XCTAssertTrue(composer.waitForExistence(timeout: 60), "Her's conversation")
    }

    /// Joins the demo world by its connection address (its Mac approves),
    /// shows Her's question, and answers it.
    func testAsk() throws {
        let (control, zh) = try launch()
        let address = try get(control, "address")["address"] as! String
        tap("other-ways")
        tap("own-server")
        let field = app.textFields["connection-address"]
        XCTAssertTrue(field.waitForExistence(timeout: 10))
        field.tap()
        field.typeText(address)
        tap("continue")
        tap("send-join", timeout: 30)
        let digits = app.textFields["digits"]
        let later = app.buttons["notifications-later"]
        let deadline = Date().addingTimeInterval(60)
        while !digits.exists && !later.exists && Date() < deadline { sleep(1) }
        if digits.exists {
            let d = try wait("the Mac's digits") { (try? self.get(control, "digits")["digits"] as? String).flatMap { $0?.isEmpty == false ? $0 : nil } }
            digits.tap()
            digits.typeText(d)
        }
        XCTAssertTrue(later.waitForExistence(timeout: 30), "joined")
        later.tap()
        openHer()
        sleep(8) // the conversation comes in from the Mac mini
        shot("iphone-ask")

        let fix = zh ? "现在修" : "Fix it now"
        let choice = app.buttons[fix].firstMatch
        XCTAssertTrue(choice.waitForExistence(timeout: 10), fix)
        choice.tap()
        // The first message from this iPhone: the owner allows sharing with Her's model.
        let allow = app.alerts.buttons[zh ? "允许与 AI 共享" : "Allow AI Sharing"]
        if allow.waitForExistence(timeout: 10) { allow.tap() }
        XCTAssertTrue(app.staticTexts[fix].waitForExistence(timeout: 20), "the answer, said")
    }

    /// After the desktop has seen Her through: her report, here too.
    func testDone() throws {
        _ = try launch()
        openHer()
        let report = app.staticTexts.containing(NSPredicate(format: "label CONTAINS %@", "#222")).firstMatch
        XCTAssertTrue(report.waitForExistence(timeout: 60), "Her's report")
        sleep(5)
        shot("iphone-done")
    }

    func shot(_ name: String) {
        let a = XCTAttachment(screenshot: XCUIScreen.main.screenshot())
        a.name = name
        a.lifetime = .keepAlways
        add(a)
    }

    func tap(_ id: String, timeout: TimeInterval = 15) {
        let e = app.descendants(matching: .any)[id]
        XCTAssertTrue(e.waitForExistence(timeout: timeout), id)
        e.tap()
    }

    func get(_ base: String, _ path: String) throws -> [String: Any] {
        var req = URLRequest(url: URL(string: "\(base)/\(path)")!)
        req.timeoutInterval = 60
        var out: [String: Any] = [:]
        let done = expectation(description: path)
        URLSession.shared.dataTask(with: req) { data, _, _ in
            if let data, let obj = try? JSONSerialization.jsonObject(with: data) as? [String: Any] { out = obj }
            done.fulfill()
        }.resume()
        wait(for: [done], timeout: 70)
        return out
    }

    func wait<T>(_ what: String, timeout: TimeInterval = 60, _ check: () throws -> T?) throws -> T {
        let deadline = Date().addingTimeInterval(timeout)
        while Date() < deadline {
            if let v = try check() { return v }
            sleep(1)
        }
        XCTFail("timed out: \(what)")
        throw XCTSkip(what)
    }
}
