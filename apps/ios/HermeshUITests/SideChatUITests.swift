import XCTest

/// A session's side chat on the iPhone (docs/side-chat.md §10), as the owner uses it, against the real hermeshd and the
/// scripted agent (side-mac, as the Mac's side-chat.spec.ts has it): asked while the session is at work, from the box and
/// from words selected in the conversation; an answer taken back; reopened from the menu; made a session; and cleared.
/// The scripted agent runs each line it is sent, and echo-prompt answers with what it was sent.
///
///     HERMESH_IPHONE_E2E=1 HERMESH_IPHONE_GREP=testSideChat go test ./e2e -run TestIPhone -v -timeout 40m
extension HermeshUITests {
    @objc func testSideChat() throws {
        try XCTContext.runActivity(named: "joins the owner by its connection address") { _ in try join() }
        let title = "上传失败重试"
        openSession(title, timeout: 60)
        let any = app.descendants(matching: .any)
        let composer = any["thread-composer"].firstMatch
        XCTAssertTrue(composer.waitForExistence(timeout: 30), "the session's composer")
        let side = any["side-chat"].firstMatch
        let box = any["side-composer"].firstMatch
        func says(_ e: XCUIElement, _ words: String) -> Bool { e.descendants(matching: .any).matching(NSPredicate(format: "label CONTAINS %@", words)).count > 0 }
        /// Types as the owner does; return puts in what the Pinyin keyboard still holds.
        func write(_ e: XCUIElement, _ words: String) {
            e.tap()
            e.typeText(words)
        }

        /// Of the menu just opened. A tap while it is still opening is lost, on a busy Mac: the menu stays, and is tapped again.
        func choose(_ id: String) {
            let item = any[id].firstMatch
            XCTAssertTrue(item.waitForExistence(timeout: 10), id)
            sleep(1)
            for _ in 0 ..< 4 {
                press(item)
                if item.waitForNonExistence(timeout: 3) { return }
            }
        }

        XCTContext.runActivity(named: "from the menu: a blank page, and no side chat made by looking") { _ in
            tap("session-more")
            choose("session-side-chat")
            XCTAssertTrue(side.waitForExistence(timeout: 10), "the sheet")
            XCTAssertTrue(says(side, "随便问，不打断主对话"), "what it is")
            XCTAssertFalse(app.buttons["side-more"].isEnabled, "nothing to clear yet")
            herShot("Side chat: blank")
            tap("side-close")
            XCTAssertTrue(side.waitForNonExistence(timeout: 10))
        }

        XCTContext.runActivity(named: "/btw while the session is at work goes to the side chat, not into its queue") { _ in
            write(composer, "tool-sleep 60s\n")
            tap("thread-send")
            XCTAssertTrue(any["thread-working"].firstMatch.waitForExistence(timeout: 30), "at work")
            write(composer, "/btw echo-prompt\n")
            XCTAssertTrue(any["thread-to-side"].firstMatch.waitForExistence(timeout: 10), "said where it goes")
            herShot("Side chat: /btw in the box")
            tap("thread-send")
            XCTAssertTrue(side.waitForExistence(timeout: 10), "the sheet")
            XCTAssertTrue(waitUntil(timeout: 40) { says(side, "[Doing now]: sleep 60s") }, "answered beside the turn, told what goes on")
            XCTAssertTrue(says(side, "主对话正在运行"), "how the main chat is, said over it")
            herShot("Side chat: an answer while the session works")
            tap("side-close")
            XCTAssertTrue(side.waitForNonExistence(timeout: 10))
            XCTAssertTrue(any["thread-working"].firstMatch.exists, "still at work")
        }

        try XCTContext.runActivity(named: "旁问 on selected words, and the answer taken back into the box") { _ in
            let words = app.staticTexts.matching(NSPredicate(format: "label == %@", "只重试网络错误和 5xx，4xx 直接返回。")).firstMatch
            XCTAssertTrue(words.waitForExistence(timeout: 10), "the agent's words")
            words.press(forDuration: 0.8)
            try editMenuItem("旁问").tap()
            XCTAssertTrue(side.waitForExistence(timeout: 10), "the sheet")
            XCTAssertTrue(says(any["quote-bar"].firstMatch, "主对话里的这段"), "the words over its box")
            herShot("Side chat: asking about a part")
            write(box, "say it is a client error\n")
            tap("side-send")
            XCTAssertTrue(waitUntil(timeout: 40) { says(side, "it is a client error") && app.buttons.matching(identifier: "side-bring").count == 2 }, "both answered")
            let card = side.descendants(matching: .any).matching(identifier: "message-quote").firstMatch
            XCTAssertTrue(card.exists && card.label.contains("主对话里的这段"), "whose words they are: \(card.label)")
            herShot("Side chat: two answers")
            app.buttons.matching(identifier: "side-bring").element(boundBy: 1).tap()
            XCTAssertTrue(side.waitForNonExistence(timeout: 10), "back in the main chat")
            let bar = any["quote-bar"].firstMatch
            XCTAssertTrue(bar.waitForExistence(timeout: 10) && says(bar, "来自旁聊") && says(bar, "it is a client error"), "the answer over the main box")
            herShot("Side chat: taken back")
            tap("thread-stop")
            XCTAssertTrue(any["thread-working"].firstMatch.waitForNonExistence(timeout: 30), "stopped")
            write(composer, "echo-prompt\n")
            tap("thread-send")
            XCTAssertTrue(waitUntil(timeout: 40) { says(app, "an answer I got in a side chat") }, "the agent is told where the words are from")
        }

        XCTContext.runActivity(named: "reopened from the menu, with how much was asked; an answer not seen is marked") { _ in
            tap("session-more")
            // A menu tells tests nothing of its second lines: the pictures have "2 个问题" and "有新回答".
            XCTAssertTrue(app.buttons["session-side-chat"].waitForExistence(timeout: 10))
            herShot("Side chat: its entry")
            choose("session-side-chat")
            XCTAssertTrue(waitUntil(timeout: 20) { says(side, "it is a client error") }, "as it was")
            write(box, "sleep 4s\n")
            tap("side-send")
            XCTAssertTrue(any["side-stop"].firstMatch.waitForExistence(timeout: 10), "under way")
            tap("side-close")
            XCTAssertTrue(any["side-unread"].firstMatch.waitForExistence(timeout: 30), "a dot on the menu's button")
            herShot("Side chat: unread")
            tap("session-more")
            XCTAssertTrue(app.buttons["session-side-chat"].waitForExistence(timeout: 10))
            herShot("Side chat: its entry, unread")
            choose("session-side-chat")
            XCTAssertTrue(side.waitForExistence(timeout: 10))
            sleep(2)
            tap("side-close")
            XCTAssertTrue(any["side-unread"].firstMatch.waitForNonExistence(timeout: 20), "seen")
        }

        XCTContext.runActivity(named: "made a session of its own, then cleared") { _ in
            tap("session-more")
            choose("session-side-chat")
            XCTAssertTrue(waitUntil(timeout: 20) { app.buttons["side-more"].isEnabled })
            tap("side-more")
            choose("side-promote")
            XCTAssertTrue(side.waitForNonExistence(timeout: 20))
            XCTAssertTrue(waitUntil(timeout: 30) { app.buttons["session-info"].label.contains("echo-prompt") || says(app.buttons["session-info"], "echo-prompt") }, "the session it became, by its first question")
            herShot("Side chat: turned into a session")
            openSessionSurely(title) { says(app.buttons["session-info"], title) || app.buttons["session-info"].label.contains(title) }
            tap("session-more")
            choose("session-side-chat")
            XCTAssertTrue(waitUntil(timeout: 20) { app.buttons["side-more"].isEnabled }, "still beside the session")
            tap("side-more")
            choose("side-clear")
            let confirm = app.buttons["side-clear-confirm"].firstMatch
            XCTAssertTrue(confirm.waitForExistence(timeout: 10), "asked first")
            herShot("Side chat: clear?")
            confirm.tap()
            XCTAssertTrue(waitUntil(timeout: 20) { says(side, "随便问，不打断主对话") }, "blank again")
            XCTAssertFalse(app.buttons["side-more"].isEnabled)
        }
    }
}
