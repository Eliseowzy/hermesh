import XCTest

/// Reading a file Her sent (docs/her-reading.md §4), in the demo of a debug build (-HerDemo, DemoHer.swift, which
/// brings a long README.md when it is tapped), no Mac needed: the bar steps aside reading on and comes back scrolling
/// up; pulled down part way, a row over her box says how far and opens it there again; the file's row says it too;
/// Close leaves no row. The demo answers none of her reading/* calls: places are what this iPhone keeps.
final class HerReadingUITests: XCTestCase {
    let app = XCUIApplication()

    override func setUp() {
        continueAfterFailure = false
        // Seven turns: the last is her files (rename.sh, README.md).
        app.launchArguments = ["-AppleLanguages", "(zh-Hans)", "-AppleLocale", "zh_CN", "-HerDemo", "7"]
        app.launch()
        tap("try-demo")
        tap("menu")
        tap("her-place")
        XCTAssertTrue(app.descendants(matching: .any)["her-composer"].firstMatch.waitForExistence(timeout: 20), "Her's conversation")
    }

    func testReadPutAwayAndPickUp() {
        let file = app.buttons["her-file-README.md"].firstMatch
        XCTAssertTrue(file.waitForExistence(timeout: 15), "README.md among her files")
        file.tap()
        let page = app.descendants(matching: .any)["her-file-page"].firstMatch
        XCTAssertTrue(page.waitForExistence(timeout: 15), "its page")
        let bar = app.navigationBars["README.md"]
        XCTAssertTrue(bar.waitForExistence(timeout: 5), "its bar")
        shot("open")

        // Reading on, the bar steps aside; a little way back up, it returns.
        page.swipeUp(velocity: .slow)
        page.swipeUp(velocity: .slow)
        XCTAssertTrue(waitGone(bar), "the bar steps aside while reading on")
        shot("reading")
        page.swipeDown(velocity: .slow)
        XCTAssertTrue(bar.waitForExistence(timeout: 5), "back up, the bar returns")
        page.swipeUp(velocity: .slow)
        page.swipeUp(velocity: .slow)

        // Pulled down: put away, a row over the box says how far.
        pullDown()
        let row = app.buttons["her-put-away"]
        XCTAssertTrue(row.waitForExistence(timeout: 10), "a row over the box")
        XCTAssertTrue(row.label.contains("README.md") && row.label.contains("读到"), "its name and how far: \(row.label)")
        let pct = percent(row.label)
        XCTAssertTrue((1 ... 99).contains(pct), "part way: \(row.label)")
        XCTAssertTrue(file.label.contains("读到 \(pct)%") || app.staticTexts.matching(NSPredicate(format: "label CONTAINS %@", "读到 \(pct)%")).count > 0, "the file's row says it too")
        shot("put away")

        // The row opens it where it was left; closed, no row stays.
        row.tap()
        XCTAssertTrue(page.waitForExistence(timeout: 15), "opened again")
        XCTAssertFalse(app.staticTexts["第 1 段：读到一半收起来，处理完对话再回来接着读。"].isHittable, "not at its start")
        shot("picked up")
        page.swipeDown(velocity: .slow)
        let close = app.buttons["close"]
        XCTAssertTrue(close.waitForExistence(timeout: 5), "Close")
        close.tap()
        XCTAssertTrue(waitGone(page), "closed")
        XCTAssertFalse(app.buttons["her-put-away"].exists, "closed, no row")
    }

    /// As the owner does: a little way back up brings the bar, and the bar pulls the page down (pulled from the text,
    /// it would scroll back to the top first).
    private func pullDown() {
        let window = app.windows.firstMatch
        window.coordinate(withNormalizedOffset: CGVector(dx: 0.5, dy: 0.5))
            .press(forDuration: 0.05, thenDragTo: window.coordinate(withNormalizedOffset: CGVector(dx: 0.5, dy: 0.57)))
        let bar = app.navigationBars["README.md"]
        XCTAssertTrue(bar.waitForExistence(timeout: 5), "the bar, to pull it down by")
        bar.coordinate(withNormalizedOffset: CGVector(dx: 0.5, dy: 0.5))
            .press(forDuration: 0.05, thenDragTo: window.coordinate(withNormalizedOffset: CGVector(dx: 0.5, dy: 0.98)))
    }

    private func percent(_ label: String) -> Int {
        guard let r = label.range(of: #"读到 (\d+)%"#, options: .regularExpression) else { return -1 }
        return Int(label[r].filter(\.isNumber)) ?? -1
    }

    private func waitGone(_ e: XCUIElement) -> Bool {
        let gone = expectation(for: NSPredicate(format: "exists == false"), evaluatedWith: e)
        return XCTWaiter.wait(for: [gone], timeout: 5) == .completed
    }

    private func tap(_ id: String) {
        let e = app.descendants(matching: .any)[id].firstMatch
        XCTAssertTrue(e.waitForExistence(timeout: 15), "no \(id)")
        if e.isHittable { e.tap() } else { e.coordinate(withNormalizedOffset: CGVector(dx: 0.5, dy: 0.5)).tap() }
    }

    private func shot(_ name: String) {
        let s = XCTAttachment(screenshot: app.screenshot())
        s.name = name
        s.lifetime = .keepAlways
        add(s)
    }
}
