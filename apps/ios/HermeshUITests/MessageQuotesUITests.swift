import UIKit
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
        /// Touch and hold the agent's words: they select in place like a read-only text box, with no intermediate menu.
        @discardableResult
        func select(_ words: String) throws -> String {
            // The agent's own words, not the owner's prompt that names them.
            let at = app.staticTexts.matching(NSPredicate(format: "label == %@", words)).firstMatch
            XCTAssertTrue(at.waitForExistence(timeout: 30), "the agent's words “\(words)”")
            let before = at.frame
            at.press(forDuration: 0.8)
            XCTAssertFalse(app.buttons["选择文本"].exists, "no intermediate Select Text menu")
            XCTAssertTrue(selecting.waitForExistence(timeout: 10), "selected where they are")
            XCTAssertLessThanOrEqual(abs(selecting.frame.minY - before.minY), 1, "nothing moved: \(before) → \(selecting.frame)")
            let picked = (selecting.value as? String) ?? ""
            XCTAssertTrue(!picked.isEmpty && words.contains(picked), "selected “\(picked)” from “\(words)”")
            return picked
        }

        var firstPicked = ""
        var secondPicked = ""

        try XCTContext.runActivity(named: "each finished turn has one Copy Reply button at its end") { _ in
            let copies = app.buttons.matching(identifier: "reply-copy")
            XCTAssertTrue(waitUntil(timeout: 10) { copies.count == 2 }, "two finished turns, one Copy Reply button each")
            let firstCopy = copies.element(boundBy: 0)
            let beforeCount = UIPasteboard.general.changeCount
            firstCopy.tap()
            XCTAssertTrue(waitUntil(timeout: 5) { firstCopy.label == "已拷贝" }, "feedback on Copy Reply: \(firstCopy.label)")
            XCTAssertNotEqual(UIPasteboard.general.changeCount, beforeCount, "copied full turn reply")
        }

        try XCTContext.runActivity(named: "Touch and hold selects where the words are; 标记 keeps them with a line") { _ in
            firstPicked = try select("先写文件")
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
            secondPicked = try select("改好了")
            try editMenu("回复").tap()
            XCTAssertTrue(selecting.waitForNonExistence(timeout: 10), "Reply took: the selecting ended")
            let tray = any["quote-tray"].firstMatch
            XCTAssertTrue(waitUntil(timeout: 10) { tray.exists && tray.label.contains("2 处标记") }, "two quotes")
            tray.tap()
            let items = any.matching(identifier: "quote-tray-item")
            XCTAssertTrue(waitUntil(timeout: 10) { items.count == 2 }, "the list")
            func says(_ item: XCUIElement, _ words: String) -> Bool { item.descendants(matching: .any).matching(NSPredicate(format: "label CONTAINS %@", words)).count > 0 }
            XCTAssertTrue(says(items.element(boundBy: 0), "这里为什么先写文件"), "the mark, with what was written")
            XCTAssertTrue(says(items.element(boundBy: 1), secondPicked) && says(items.element(boundBy: 1), "加一句"), "the reply, nothing written yet")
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
            let head1 = firstPicked == "先写文件" ? "1. On your earlier message:" : "1. On this part of your earlier message:"
            let head2 = secondPicked == "改好了" ? "2. On your earlier message:" : "2. On this part of your earlier message:"
            let told = """
            echo-prompt

            [My notes on earlier messages:]

            \(head1)
            > \(firstPicked)
            My note: 这里为什么先写文件？

            \(head2)
            > \(secondPicked)
            """
            XCTAssertTrue(waitUntil(timeout: 60) { heard(told) }, "the agent was told, exactly:\n\(told)")
            let cards = any.matching(identifier: "message-quote")
            XCTAssertTrue(waitUntil(timeout: 10) { cards.count == 2 }, "the bubble quotes both")
            herShot("Session: sent with its quotes")
            cards.element(boundBy: 0).tap()
            XCTAssertTrue(waitUntil(timeout: 10) { self.app.staticTexts.matching(NSPredicate(format: "label == %@", "先写文件")).firstMatch.isHittable },
                          "the quoted words are brought into view")
        }

        try XCTContext.runActivity(named: "a long message: touch and hold selects where it is pressed, the whole message under 整条消息") { _ in
            // The agent's reply: no menu over a shrunk preview, but the pressed paragraph selected, and 整条消息 › with Copy
            // (a coding session's agent words are not replied to whole).
            func para(_ n: Int) -> XCUIElement { app.staticTexts.matching(NSPredicate(format: "label BEGINSWITH %@", "Paragraph \(n):")).firstMatch }
            let paragraph = para(7)
            openSessionSurely("长回复") { paragraph.exists }
            XCTAssertTrue(waitUntil(timeout: 10) { paragraph.isHittable })
            // Where the words are before: the selecting puts them in a text view of the system's, which must lay them
            // out where they were, or the page jumps.
            let before = para(1).frame.union(para(8).frame)
            pressVisible(paragraph)
            XCTAssertTrue(selecting.waitForExistence(timeout: 10), "selected where it was pressed, at once")
            XCTAssertFalse(app.buttons["选择文本"].exists, "no menu over a preview")
            let pickedWord = (selecting.value as? String) ?? ""
            XCTAssertTrue(!pickedWord.isEmpty && paragraph.label.contains(pickedWord), "selected “\(pickedWord)” in place")
            let after = selecting.frame
            XCTAssertLessThanOrEqual(abs(after.minY - before.minY), 3, "nothing moved: \(before) → \(after)")
            XCTAssertLessThanOrEqual(abs(after.height - before.height), 3, "as tall as before: \(before) → \(after)")
            herShot("Session: a long reply, held")
            try editMenu("整条消息").tap()
            let copyAll = try editMenu("拷贝整条消息")
            XCTAssertFalse(app.menuItems["回复整条消息"].exists || app.buttons["回复整条消息"].exists, "no whole reply in a coding session")
            herShot("Session: 整条消息")
            copyAll.tap()
            XCTAssertTrue(selecting.waitForNonExistence(timeout: 10), "done: the selecting ended")

            // The owner's own long message: 整条消息 › has Rewind to Here…, which opens its sheet.
            let own = app.staticTexts.matching(NSPredicate(format: "label BEGINSWITH %@", "say Paragraph 1:")).firstMatch
            for _ in 0 ..< 4 where !own.exists || own.frame.maxY < 150 { app.swipeDown() }
            XCTAssertTrue(own.waitForExistence(timeout: 10), "the owner's long message")
            pressVisible(own)
            XCTAssertTrue(selecting.waitForExistence(timeout: 10), "selected where it was pressed, at once")
            XCTAssertFalse(app.buttons["选择文本"].exists, "no menu over a preview")
            try editMenu("整条消息").tap()
            XCTAssertTrue(try editMenu("从此处分叉").exists)
            try editMenu("从此处重新开始…").tap()
            XCTAssertTrue(app.navigationBars["从此处重新开始？"].waitForExistence(timeout: 10), "the rewind sheet")
            app.navigationBars["从此处重新开始？"].buttons["取消"].tap()
            XCTAssertTrue(app.navigationBars["从此处重新开始？"].waitForNonExistence(timeout: 10))
            openSessionSurely("写 hello") { self.app.staticTexts["改好了"].exists }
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

    /// An item of the edit menu over a selection, once the menu has come up and stopped moving (paging the horizontal
    /// edit menu forward when the item sits past the first page): a tap while it still animates in is dropped by the system.
    func editMenuItem(_ title: String) throws -> XCUIElement {
        var last: CGRect?
        var checks = 0
        return try waitFor("\(title) in the edit menu, settled", timeout: 15) { () -> XCUIElement? in
            if let item = [self.app.menuItems[title], self.app.buttons[title]].first(where: { $0.exists && $0.isHittable }) {
                let frame = item.frame
                defer { last = frame }
                if let last, last == frame { return item }
                usleep(150_000)
                return nil
            }
            last = nil
            checks += 1
            if checks >= 3, checks % 4 == 0 {
                let visible = self.app.menuItems.allElementsBoundByIndex.filter(\.isHittable).sorted { $0.frame.minX < $1.frame.minX }
                if let right = visible.last {
                    let rowY = right.frame.midY
                    let chevrons = self.app.buttons.allElementsBoundByIndex.filter {
                        $0.isHittable && abs($0.frame.midY - rowY) < 18 && $0.frame.minX >= right.frame.maxX - 8 && $0.frame.width < 60
                    }
                    if let next = chevrons.min(by: { $0.frame.minX < $1.frame.minX }) {
                        next.tap()
                    } else if let left = visible.first, right.frame.minX > left.frame.minX + 20 {
                        right.coordinate(withNormalizedOffset: CGVector(dx: 0.5, dy: 0.5))
                            .press(forDuration: 0.02, thenDragTo: left.coordinate(withNormalizedOffset: CGVector(dx: 0.5, dy: 0.5)))
                    }
                }
            }
            usleep(150_000)
            return nil
        }
    }

    /// Touch and hold on the part of an element that is on the page: a long message's middle may be off it.
    func pressVisible(_ e: XCUIElement, duration: TimeInterval = 1.0) {
        let f = e.frame, page = app.frame
        let top = max(f.minY, page.minY + 150), bottom = min(f.maxY, page.maxY - 220)
        let at = CGVector(dx: f.midX, dy: bottom > top ? (top + bottom) / 2 : f.midY)
        app.coordinate(withNormalizedOffset: .zero).withOffset(at).press(forDuration: duration)
    }

    /// Opens a session from the menu and waits until its page shows (`shown`): a row tapped while the menu still
    /// slides in can be missed, and is tapped again.
    func openSessionSurely(_ title: String, shown: () -> Bool) {
        for _ in 0 ..< 3 {
            openSession(title, timeout: 60)
            if waitUntil(timeout: 15, shown) {
                // Open: the menu is put away if it is still out.
                if app.descendants(matching: .any)["drawer-dim"].isHittable { app.descendants(matching: .any)["drawer-dim"].tap() }
                return
            }
        }
        XCTFail("the session \(title) did not open")
    }
}
