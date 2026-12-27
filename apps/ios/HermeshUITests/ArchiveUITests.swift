import XCTest

/// Archiving on the iPhone, against sessions whose worktrees on the Mac have build output, changes not committed, and
/// files that may not be temporary (TestIPhoneArchive, which then checks the worktrees):
///
///     HERMESH_IPHONE_E2E=1 go test ./e2e -run TestIPhoneArchive -count=1 -v -timeout 40m
extension HermeshUITests {
    @objc func testArchive() throws {
        guard ProcessInfo.processInfo.environment["HERMESH_E2E_ARCHIVE"] != nil else { throw XCTSkip("run by TestIPhoneArchive") }
        try join()
        let note = app.descendants(matching: .any)["archived-note"].firstMatch
        let confirm = app.buttons["archive-confirm"].firstMatch
        let files = app.descendants(matching: .any).matching(identifier: "archive-file")
        func shot(_ name: String) {
            sleep(1)
            let a = XCTAttachment(screenshot: app.screenshot())
            a.name = name; a.lifetime = .keepAlways; add(a)
        }
        func open(_ title: String) {
            openMenu()
            tap("session-\(title)")
            XCTAssertTrue(app.buttons["session-more"].waitForExistence(timeout: 15), title)
        }
        func archive() {
            tap("session-more")
            tap("session-archive")
            // A tap while the menu is still opening is lost, on a busy Mac: the menu stays, and is tapped again.
            let item = app.descendants(matching: .any)["session-archive"].firstMatch
            if !item.waitForNonExistence(timeout: 3) { press(item) }
        }
        /// What the note says, once the time to undo is over and the Mac has told.
        func noted(_ words: String) {
            let said = app.staticTexts.matching(identifier: "archived-note").firstMatch
            XCTAssertTrue(waitUntil(timeout: 25) { said.exists && said.label == words }, "\(words), not \(said.exists ? said.label : "")")
        }

        // Build output alone: archived at once.
        open("Only build output")
        archive()
        XCTAssertTrue(toast(containing: "已归档「Only build output」"))
        XCTAssertFalse(confirm.exists)
        noted("已归档：只读。代码都在分支上。")

        // Changes not committed: an alert with how many, and unarchiving has them back.
        open("Uncommitted code")
        archive()
        let alert = app.alerts.firstMatch
        XCTAssertTrue(alert.waitForExistence(timeout: 10), "an alert")
        XCTAssertTrue(alert.staticTexts["归档「Uncommitted code」？"].exists, alert.debugDescription)
        XCTAssertTrue(alert.staticTexts["3 个文件还没提交。归档会保存这些改动，取消归档即可恢复。"].exists, alert.debugDescription)
        shot("archive-uncommitted")
        alert.buttons["取消"].firstMatch.tap()
        XCTAssertFalse(note.waitForExistence(timeout: 2), "cancelled")
        archive()
        XCTAssertTrue(alert.waitForExistence(timeout: 10))
        alert.buttons["归档"].firstMatch.tap()
        XCTAssertTrue(toast(containing: "已归档「Uncommitted code」"))
        noted("已归档：只读。3 个文件没提交，取消归档即可恢复。")
        app.buttons["取消归档"].firstMatch.tap()
        XCTAssertTrue(note.waitForNonExistence(timeout: 15), "back")

        // Files that may not be temporary too: a card, the important first, three listed; kept unless said otherwise.
        open("Keep the files")
        archive()
        XCTAssertTrue(confirm.waitForExistence(timeout: 10), "a card")
        XCTAssertTrue(text("1 个文件还没提交。").exists && text("6 项可能不是临时文件").exists)
        XCTAssertEqual(files.allElementsBoundByIndex.map(\.label), [".env.local", "video/out/", "web/dist/demo.mp4"])
        shot("archive-files")
        tap("archive-more")
        XCTAssertTrue(app.staticTexts["b.log"].waitForExistence(timeout: 5), "the rest")
        XCTAssertEqual(files.count, 6)
        shot("archive-files-all")
        tap("close")
        XCTAssertTrue(confirm.waitForNonExistence(timeout: 5))
        XCTAssertFalse(note.exists, "cancelled")
        archive()
        XCTAssertTrue(confirm.waitForExistence(timeout: 10))
        confirm.tap()
        XCTAssertTrue(toast(containing: "已归档「Keep the files」，本地文件已保留"))
        shot("archive-kept-toast")
        noted("已归档：只读。1 个文件没提交，取消归档即可恢复。本地文件已保留。")
        shot("archive-kept")

        // Deleted once the switch is on, from the session's row in the menu this time.
        func deleteToo() {
            XCTAssertTrue(confirm.waitForExistence(timeout: 10))
            XCTAssertEqual(confirm.label, "归档")
            let toggle = app.switches["archive-delete-files"].firstMatch
            XCTAssertEqual(toggle.value as? String, "0", "off")
            toggle.coordinate(withNormalizedOffset: CGVector(dx: 0.92, dy: 0.5)).tap()
            XCTAssertTrue(waitUntil { confirm.label == "归档并删除" }, confirm.label)
        }
        openMenu()
        app.descendants(matching: .any)["session-Delete the files"].firstMatch.press(forDuration: 1)
        tap("session-archive")
        deleteToo()
        shot("archive-delete")
        confirm.tap()
        XCTAssertTrue(toast(containing: "已归档「Delete the files」"))

        // Undone in time, nothing is deleted.
        open("Undo the delete")
        archive()
        deleteToo()
        confirm.tap()
        XCTAssertTrue(app.buttons["撤销"].waitForExistence(timeout: 5))
        app.buttons["撤销"].tap()
        XCTAssertTrue(note.waitForNonExistence(timeout: 10), "undone")
        sleep(8)
    }
}
