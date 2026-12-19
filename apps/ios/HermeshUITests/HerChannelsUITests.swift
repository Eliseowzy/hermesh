import XCTest

/// Her's chat channels on the phone (docs/her-channels.md §4.6), as on the Mac (her-channels.spec.ts), against her-server
/// on a fake Telegram and a fake Feishu (TestIPhoneHerChannels): a Telegram bot connected and claimed by the owner, the
/// group 前端组 where 小周 asked Her with talk before it, 小周's direct chat, and the group 发版群 where a question waits
/// for the owner's approval. The Abilities card counts them; the account lists its places; a place is paused, a person
/// blocked and its conversation cleared from its page; a wrong token is refused in Telegram's words; Feishu's QR is
/// scanned (by the fake) and its app is not ready yet; and the places' conversations are in the menu, named after the
/// place, with who asked Her above the words.
///
///     HERMESH_IPHONE_E2E=1 go test ./e2e -run TestIPhoneHerChannels -count=1 -v -timeout 40m
extension HermeshUITests {
    @objc func testHerChannels() throws {
        guard let feishu = ProcessInfo.processInfo.environment["HERMESH_E2E_FEISHU"] else {
            throw XCTSkip("run by TestIPhoneHerChannels")
        }
        try join(herRuns: true)
        try XCTContext.runActivity(named: "the Abilities card counts the channels, under the connectors") { _ in try channelsCard() }
        try XCTContext.runActivity(named: "the account and its places") { _ in try channelsAccount() }
        try XCTContext.runActivity(named: "a place: replies paused, a person blocked, its conversation cleared") { _ in try channelsPlace() }
        try XCTContext.runActivity(named: "a wrong Telegram token is refused in Telegram's words") { _ in try channelsWrongToken() }
        try XCTContext.runActivity(named: "Feishu by QR: scanned, the app is not ready yet, then disconnected") { _ in try channelsFeishu(feishu) }
        try XCTContext.runActivity(named: "the places in the menu: named after the place, never unread, renameable, cleared rather than deleted") { _ in try channelsMenu() }
        try XCTContext.runActivity(named: "a place's conversation: who asked, where, and what was said before") { _ in try channelsConversation() }
    }

    private func channelsCard() throws {
        tap("her-avatar", timeout: 60)
        tap("her-tab-abilities")
        let card = app.buttons["her-channels"]
        XCTAssertTrue(card.waitForExistence(timeout: 20), "the Channels card")
        try waitFor("the card counts the bot (\(card.label))") { card.label.contains("1 个已接入") ? true : nil }
        let connectors = app.descendants(matching: .any)["her-connectors"].firstMatch
        XCTAssertGreaterThan(card.frame.minY, connectors.frame.minY, "under the connectors")
        herShot("Channels: the Abilities card")
        press(card)
        XCTAssertTrue(app.navigationBars["渠道"].waitForExistence(timeout: 10), "the Channels page")
        XCTAssertTrue(telegramRow.waitForExistence(timeout: 20), "the bot's row")
        try waitFor("the bot's line (\(telegramRow.label))") { telegramRow.label.contains("@her_test_bot · 已连接") ? true : nil }
        for id in ["feishu", "telegram", "lark"] {
            XCTAssertTrue(app.descendants(matching: .any)["her-channel-add-\(id)"].firstMatch.exists, "offers \(id)")
        }
        XCTAssertTrue(text("应用凭据保存在").exists, "where the credentials are")
        herShot("Channels: the page")
    }

    /// Closes a confirmation without its action: by Cancel where it has one (an action sheet), else by a tap away from
    /// it (iOS 27 shows it as a popover from its button).
    private func dismissConfirmation() {
        let cancel = app.buttons["取消"]
        if cancel.exists { press(cancel) } else { app.coordinate(withNormalizedOffset: CGVector(dx: 0.5, dy: 0.93)).tap() }
    }

    /// What an empty field shows: its placeholder, which the composer's field reads as its label.
    private func shownPlaceholder(_ field: XCUIElement) -> String {
        if let p = field.placeholderValue, !p.isEmpty { return p }
        return field.label
    }

    /// A switch row's switch, at its right end: the row's middle is its title.
    private func flip(_ toggle: XCUIElement) {
        toggle.coordinate(withNormalizedOffset: CGVector(dx: 0.92, dy: 0.5)).tap()
    }

    private var telegramRow: XCUIElement {
        app.buttons.matching(NSPredicate(format: "identifier BEGINSWITH 'her-channel-' AND label CONTAINS 'Telegram'")).firstMatch
    }

    private func channelsAccount() throws {
        press(telegramRow)
        let state = app.descendants(matching: .any)["her-channel-state"].firstMatch
        XCTAssertTrue(state.waitForExistence(timeout: 20), "the account's state")
        try waitFor("its places counted (\(state.label))") { state.label.contains("已连接 · 4 个场所") ? true : nil }
        for (id, line) in [("main", "单聊 · 主对话"), ("前端组", "群"), ("发版群", "群"), ("小周", "单聊")] {
            let row = app.descendants(matching: .any)["her-channel-place-\(id)"].firstMatch
            XCTAssertTrue(row.waitForExistence(timeout: 10), "the place \(id)")
            XCTAssertTrue(row.label.contains(line), "\(id): \(row.label)")
        }
        herShot("Channels: the account")
    }

    private func channelsPlace() throws {
        tap("her-channel-place-前端组")
        XCTAssertTrue(app.navigationBars["前端组"].waitForExistence(timeout: 10), "the place's page")
        let reply = app.switches["her-channel-reply"]
        XCTAssertTrue(reply.waitForExistence(timeout: 10) && reply.value as? String == "1", "Her replies there")
        // Who asked Her there: 小周; 王磊 only talked.
        let zhou = app.buttons["her-channel-block-小周"]
        XCTAssertTrue(zhou.waitForExistence(timeout: 10) && zhou.label == "拉黑", zhou.label)
        XCTAssertFalse(app.buttons["her-channel-block-王磊"].exists, "王磊 never asked")
        herShot("Channels: a place")
        press(zhou)
        try waitFor("blocked") { zhou.label == "解除" && self.text("已拉黑").exists ? true : nil }
        herShot("Channels: a person blocked")
        press(zhou)
        try waitFor("unblocked") { zhou.label == "拉黑" ? true : nil }
        // Paused: the account's list says so.
        flip(reply)
        try waitFor("paused") { reply.value as? String == "0" ? true : nil }
        app.navigationBars.buttons.element(boundBy: 0).tap()
        let row = app.descendants(matching: .any)["her-channel-place-前端组"].firstMatch
        try waitFor("the place paused in the list (\(row.label))") { row.label.contains("群 · 已暂停") ? true : nil }
        herShot("Channels: a place paused")
        press(row)
        XCTAssertTrue(reply.waitForExistence(timeout: 10))
        flip(reply)
        try waitFor("replying again") { reply.value as? String == "1" ? true : nil }
        // Clearing asks first, and says Her stays in the group.
        reach("her-channel-clear")
        tap("her-channel-clear")
        XCTAssertTrue(text("清空「前端组」的对话？").waitForExistence(timeout: 10), "the question")
        XCTAssertTrue(text("Her 仍在群里").exists, "Her stays in the group")
        herShot("Channels: clearing a place")
        dismissConfirmation()
        XCTAssertTrue(app.buttons["her-channel-clear-confirm"].waitForNonExistence(timeout: 10), "kept")
        app.navigationBars.buttons.element(boundBy: 0).tap()
        app.navigationBars.buttons.element(boundBy: 0).tap()
        XCTAssertTrue(app.navigationBars["渠道"].waitForExistence(timeout: 10), "back on Channels")
    }

    private func channelsWrongToken() throws {
        tap("her-channel-add-telegram")
        let field = app.secureTextFields["her-channel-token"]
        XCTAssertTrue(field.waitForExistence(timeout: 10), "the token field")
        field.tap()
        field.typeText("123456:WRONG")
        tap("her-channel-connect")
        let error = app.staticTexts["her-channel-error"]
        XCTAssertTrue(error.waitForExistence(timeout: 30), "the refusal")
        XCTAssertTrue(error.label.contains("Telegram 不认这个 token"), error.label)
        herShot("Channels: a wrong token")
        app.navigationBars.buttons.element(boundBy: 0).tap()
    }

    private func channelsFeishu(_ feishu: String) throws {
        tap("her-channel-add-feishu")
        let qr = app.descendants(matching: .any)["her-channel-qr"].firstMatch
        XCTAssertTrue(qr.waitForExistence(timeout: 20) && text("用飞书扫码").exists, "the QR")
        try waitFor("the code drawn") { self.app.images.count > 0 && self.app.buttons["her-channel-open"].isEnabled ? true : nil }
        herShot("Channels: Feishu's QR")
        // Scanned in Feishu: the app is made, but Feishu refuses its bot for now.
        var req = URLRequest(url: URL(string: feishu + "/e2e/scan")!)
        req.httpMethod = "POST"
        let done = expectation(description: "scanned")
        URLSession.shared.dataTask(with: req) { _, _, _ in done.fulfill() }.resume()
        wait(for: [done], timeout: 15)
        let notYet = app.descendants(matching: .any)["her-channel-not-yet"].firstMatch
        XCTAssertTrue(notYet.waitForExistence(timeout: 30), "not ready yet")
        XCTAssertTrue(text("还不能使用").exists && text("飞书拒绝了这个应用的机器人").exists, "and why")
        herShot("Channels: Feishu not ready yet")
        tap("稍后")
        let feishuRow = app.buttons.matching(NSPredicate(format: "identifier BEGINSWITH 'her-channel-' AND label CONTAINS '飞书' AND NOT identifier BEGINSWITH 'her-channel-add'")).firstMatch
        XCTAssertTrue(feishuRow.waitForExistence(timeout: 20), "Feishu's row")
        herShot("Channels: Feishu needs attention")
        // Her page's card counts it as needing attention.
        app.navigationBars.buttons.element(boundBy: 0).tap()
        let card = app.buttons["her-channels"]
        try waitFor("the card asks (\(card.label))") { card.label.contains("1 个要处理") ? true : nil }
        press(card)
        XCTAssertTrue(feishuRow.waitForExistence(timeout: 20))
        press(feishuRow)
        reach("her-channel-remove")
        tap("her-channel-remove")
        tap("her-channel-remove-confirm")
        XCTAssertTrue(app.navigationBars["渠道"].waitForExistence(timeout: 20), "back on Channels")
        XCTAssertTrue(feishuRow.waitForNonExistence(timeout: 20), "Feishu disconnected")
    }

    /// The session list: the menu on a phone, the sidebar beside the page on an iPad (always there).
    private func showSessions() {
        let drawer = app.descendants(matching: .any)["drawer"].firstMatch
        if drawer.exists && !app.buttons["menu"].exists { return }
        openMenu()
    }

    /// Opens a place's conversation from the session list.
    private func openPlace(_ title: String) {
        showSessions()
        let row = app.descendants(matching: .any)["drawer"].descendants(matching: .any)["session-\(title)"].firstMatch
        XCTAssertTrue(row.waitForExistence(timeout: 15), "no session \(title)")
        press(row)
    }

    private func channelsMenu() throws {
        showSessions()
        let drawer = app.descendants(matching: .any)["drawer"]
        let front = drawer.descendants(matching: .any)["session-前端组"].firstMatch
        XCTAssertTrue(front.waitForExistence(timeout: 30), "the group's conversation, named after it")
        for title in ["小周", "发版群"] {
            XCTAssertTrue(drawer.descendants(matching: .any)["session-\(title)"].firstMatch.exists, title)
        }
        XCTAssertFalse(front.label.contains("未读"), "never unread: \(front.label)")
        // The question waiting for approval is under 需要处理.
        let needs = drawer.descendants(matching: .any)["group-需要处理"].firstMatch
        let release = drawer.descendants(matching: .any)["session-发版群"].firstMatch
        XCTAssertTrue(needs.exists && release.frame.minY > needs.frame.minY, "发版群 needs the owner")
        herShot("Channels: the places in the menu")
        // Its menu allows renaming and clears rather than deleting.
        front.press(forDuration: 1.2)
        let delete = app.buttons["删除…"].firstMatch
        XCTAssertTrue(delete.waitForExistence(timeout: 5) && app.buttons["归档"].exists)
        XCTAssertTrue(app.buttons["重命名"].exists, "a place can be renamed")
        herShot("Channels: a place's menu")
        delete.tap()
        XCTAssertTrue(text("清空「前端组」的对话？").waitForExistence(timeout: 10), "deleting is clearing")
        dismissConfirmation()
    }

    private func channelsConversation() throws {
        openPlace("前端组")
        let asker = app.descendants(matching: .any)["her-asker"].firstMatch
        XCTAssertTrue(asker.waitForExistence(timeout: 30), "who asked")
        XCTAssertTrue(asker.label.contains("小周") && asker.label.contains("Telegram群「前端组」"), asker.label)
        XCTAssertTrue(text("这周什么时候发版？").exists, "the words")
        let earlier = app.descendants(matching: .any)["her-channel-earlier"].firstMatch
        XCTAssertTrue(earlier.exists && text("之前的群消息").exists, "what was said before, folded")
        // The background's own line (the mock model's reply repeats the whole prompt, background and all).
        let background = app.staticTexts["王磊：周五之前别合并大改动"]
        XCTAssertFalse(background.exists && background.isHittable, "folded")
        let field = app.textViews["her-composer"].firstMatch
        XCTAssertTrue(field.waitForExistence(timeout: 10))
        XCTAssertEqual(shownPlaceholder(field), "发到「前端组」")
        herShot("Channels: a group's conversation")
        press(text("之前的群消息"))
        XCTAssertTrue(background.waitForExistence(timeout: 5), "unfolded")
        herShot("Channels: what was said before")

        openPlace("小周")
        XCTAssertTrue(field.waitForExistence(timeout: 30))
        try waitFor("the person's placeholder (\(shownPlaceholder(field)))") { shownPlaceholder(field) == "发消息给 小周" ? true : nil }
        herShot("Channels: a direct chat")
    }
}
