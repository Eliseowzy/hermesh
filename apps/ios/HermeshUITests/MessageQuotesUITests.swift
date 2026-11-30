import XCTest

// Selecting a coding session's words where they are, and quoting them in the next message: replied to, or marked with
// what the owner wants to say (docs/message-select-reply.md). Against the real hermeshd and the fake agent, whose
// echo-prompt answers with the message exactly as it got it, so what the agent was told shows in its answer.
extension HermeshUITests {
    @objc func testMessageQuotes() throws {
        try XCTContext.runActivity(named: "joins the owner by its connection address") { _ in try join() }
        openSession("写 hello", timeout: 60)
        let any = app.descendants(matching: .any)
        let composer = any["thread-composer"].firstMatch
        XCTAssertTrue(composer.waitForExistence(timeout: 30), "the session's composer")
        func heard(_ words: String) -> Bool { any.matching(NSPredicate(format: "label CONTAINS %@", words)).count > 0 }
        let selecting = app.textViews["selecting-text"]
        func editMenu(_ title: String) throws -> XCUIElement { try editMenuItem(title) }
        /// Touch and hold the agent's words, then Select Text: they are selected where they are, with the edit menu.
        func select(_ words: String) throws {
            // The agent's own words, not the owner's prompt that names them.
            let at = app.staticTexts.matching(NSPredicate(format: "label == %@", words)).firstMatch
            XCTAssertTrue(at.waitForExistence(timeout: 30), "the agent's words “\(words)”")
            at.press(forDuration: 1.0)
            XCTAssertTrue(app.buttons["拷贝"].waitForExistence(timeout: 10) && app.buttons["选择文本"].exists, "Copy and Select Text")
            XCTAssertFalse(app.buttons["回复"].exists, "no Reply of a whole message in a coding session")
            app.buttons["选择文本"].tap()
            XCTAssertTrue(selecting.waitForExistence(timeout: 10), "selected where they are")
            XCTAssertTrue((selecting.value as? String)?.contains(words) == true, "\(String(describing: selecting.value))")
        }

        try XCTContext.runActivity(named: "Select Text selects where the words are; 标记 keeps them with a line") { _ in
            try select("先写文件")
            herShot("Session: selecting in place")
            try editMenu("标记").tap()
            XCTAssertTrue(selecting.waitForNonExistence(timeout: 10), "标记 took: the selecting ended")
            let sheet = any["mark-sheet"].firstMatch
            XCTAssertTrue(sheet.waitForExistence(timeout: 10), "标记's sheet")
            let note = any["mark-note"].firstMatch
            XCTAssertTrue(note.waitForExistence(timeout: 5))
            note.typeText("这里为什么先写文件？")
            herShot("Session: marking")
            tap("mark-done")
            XCTAssertTrue(sheet.waitForNonExistence(timeout: 10), "back to reading")
            let tray = any["quote-tray"].firstMatch
            XCTAssertTrue(tray.waitForExistence(timeout: 10) && tray.label.contains("1 处标记"), "above the composer: \(tray.label)")
            XCTAssertLessThan(tray.frame.height, 90, "a line, not the page: \(tray.frame)")
        }

        try XCTContext.runActivity(named: "Reply to other words joins the list; it opens to show both") { _ in
            try select("改好了")
            try editMenu("回复").tap()
            XCTAssertTrue(selecting.waitForNonExistence(timeout: 10), "Reply took: the selecting ended")
            let tray = any["quote-tray"].firstMatch
            XCTAssertTrue(waitUntil(timeout: 10) { tray.exists && tray.label.contains("2 处标记") }, "two quotes")
            tray.tap()
            let items = any.matching(identifier: "quote-tray-item")
            XCTAssertTrue(waitUntil(timeout: 10) { items.count == 2 }, "the list")
            func says(_ item: XCUIElement, _ words: String) -> Bool { item.descendants(matching: .any).matching(NSPredicate(format: "label CONTAINS %@", words)).count > 0 }
            XCTAssertTrue(says(items.element(boundBy: 0), "这里为什么先写文件"), "the mark, with what was written")
            XCTAssertTrue(says(items.element(boundBy: 1), "改好了") && says(items.element(boundBy: 1), "加一句"), "the reply, nothing written yet")
            herShot("Session: the marks above the composer")
            tap("quote-tray-collapse")
        }

        try XCTContext.runActivity(named: "sent: the agent reads the words, then the quotes, numbered, each with its line") { _ in
            composer.tap()
            // On the Pinyin keyboard the letters are still being composed: return puts them in as typed, as the owner
            // would.
            composer.typeText("echo-prompt\n")
            XCTAssertTrue(waitUntil(timeout: 10) { self.app.buttons["thread-send"].isEnabled }, "Send, with the words in")
            tap("thread-send")
            XCTAssertTrue(waitUntil(timeout: 10) { !any["quote-tray"].firstMatch.exists }, "gone with the message")
            // The agent's answer is the message exactly as it got it, shown as written: the owner's words, then the quotes
            // in the order added, each with its line. Each of these messages is one paragraph, which Select Text selects
            // whole: quoted in full.
            let told = """
            echo-prompt

            [My notes on earlier messages:]

            1. On your earlier message:
            > 先写文件
            My note: 这里为什么先写文件？

            2. On your earlier message:
            > 改好了
            """
            XCTAssertTrue(waitUntil(timeout: 60) { heard(told) }, "the agent was told, exactly:\n\(told)")
            let cards = any.matching(identifier: "message-quote")
            XCTAssertTrue(waitUntil(timeout: 10) { cards.count == 2 }, "the bubble quotes both")
            herShot("Session: sent with its quotes")
            cards.element(boundBy: 0).tap()
            XCTAssertTrue(waitUntil(timeout: 10) { self.app.staticTexts.matching(NSPredicate(format: "label == %@", "先写文件")).firstMatch.isHittable },
                          "the quoted words are brought into view")
        }

        try XCTContext.runActivity(named: "marks alone are a message, with no words of the owner's own") { _ in
            try select("改好了")
            try editMenu("标记").tap()
            XCTAssertTrue(selecting.waitForNonExistence(timeout: 10), "标记 took: the selecting ended")
            XCTAssertTrue(any["mark-sheet"].firstMatch.waitForExistence(timeout: 10))
            tap("mark-done")
            XCTAssertTrue(waitUntil(timeout: 10) { any["quote-tray"].firstMatch.exists })
            XCTAssertTrue(waitUntil(timeout: 10) { self.app.buttons["thread-send"].isEnabled }, "Send, with nothing typed")
            tap("thread-send")
            let cards = any.matching(identifier: "message-quote")
            XCTAssertTrue(waitUntil(timeout: 30) { cards.count == 3 }, "a bubble of the mark alone")
        }
    }

    /// An item of the edit menu over a selection, once the menu has come up and stopped moving: a tap while it still
    /// animates in is dropped by the system.
    func editMenuItem(_ title: String) throws -> XCUIElement {
        var last: CGRect?
        return try waitFor("\(title) in the edit menu, settled", timeout: 15) { () -> XCUIElement? in
            guard let item = [self.app.menuItems[title], self.app.buttons[title]].first(where: { $0.exists && $0.isHittable }) else {
                last = nil
                return nil
            }
            let frame = item.frame
            defer { last = frame }
            if let last, last == frame { return item }
            usleep(150_000)
            return nil
        }
    }
}
