import XCTest

/// A wide screen (regular width, wider than tall: an iPhone Pro Max or iPhone Duo open, on its side), in the
/// demo world: the menu, with the sessions in it, beside the page expanded or as its rail (docs/her-team.md §16),
/// the rail's logos of the agents at work, the menu over the page where there is no room for it, and one column
/// again upright (docs/iphone-app.md). An iPhone app is upright but on iPhone Duo's inner display, so the test
/// asks the app to turn on any (-HermeshTestTurns). HERMESH_WIDE_SHOTS names a folder for the screenshots.
final class WideUITests: XCTestCase {
    let app = XCUIApplication()

    override func setUp() {
        continueAfterFailure = false
        app.launchArguments = ["-HermeshTestTurns", "YES", "-AppleLanguages", "(en)", "-AppleLocale", "en_US"]
    }

    override func tearDown() {
        XCUIDevice.shared.orientation = .portrait
    }

    func testTheMenuBesideThePage() throws {
        XCUIDevice.shared.orientation = .portrait
        app.launch()
        tap("try-demo")
        tap("menu"); tap("overview-place")
        XCTAssertTrue(app.buttons["run-demo-task"].waitForExistence(timeout: 20))
        XCUIDevice.shared.orientation = .landscapeLeft
        sleep(2)
        let drawer = element("drawer"), rail = element("rail"), scrim = element("menu-scrim")
        shot("0-side")
        guard drawer.waitForExistence(timeout: 5) else { throw XCTSkip("no regular width on its side here") }

        // The menu beside the page, the sessions in it: expanded, or its rail; never hidden, and no menu button.
        XCTAssertFalse(app.buttons["menu"].exists, "no menu button beside the menu")
        XCTAssertFalse(rail.exists)
        XCTAssertFalse(element("list-column").exists, "no list column: the menu is the list")
        let rows = drawer.buttons.matching(NSPredicate(format: "identifier BEGINSWITH %@", "session-"))
        XCTAssertTrue(rows.firstMatch.waitForExistence(timeout: 10), "the demo's sessions in the menu")
        shot("1-overview-expanded")

        // A session opens beside the menu, which stays, its row the current one; another takes its place.
        rows.element(boundBy: 0).tap()
        XCTAssertTrue(app.buttons["session-info"].waitForExistence(timeout: 10), "the session")
        XCTAssertTrue(drawer.exists, "beside the menu")
        XCTAssertGreaterThan(app.buttons["session-info"].frame.minX, drawer.frame.maxX, "to the menu's right")
        XCTAssertTrue(rows.element(boundBy: 0).isSelected, "its row the current one")
        shot("2-session")
        if !rows.element(boundBy: 1).isHittable { drawer.swipeUp() }
        rows.element(boundBy: 1).tap()
        sleep(1)
        XCTAssertEqual(app.buttons.matching(identifier: "session-info").count, 1, "in the first's place, not over it")

        // The page's own button widens it over the menu, which shrinks to its rail: Her, the overview, search, and
        // the agents at work.
        XCTAssertFalse(drawer.buttons["menu-hide"].exists, "not a button of the menu's")
        XCTAssertLessThan(abs(element("menu-hide").frame.midY - app.buttons["session-info"].frame.midY), 4, "in the page's bar")
        XCTAssertGreaterThan(element("menu-hide").frame.minX, drawer.frame.maxX, "at the page's leading edge")
        tap("menu-hide")
        XCTAssertTrue(rail.waitForExistence(timeout: 5), "the rail")
        XCTAssertTrue(drawer.waitForNonExistence(timeout: 5), "in the menu's place")
        XCTAssertLessThan(rail.frame.width, 160)
        XCTAssertFalse(app.buttons["menu"].exists || element("menu-hide").exists, "the rail expands it, not a button of the page's")
        for id in ["rail-new", "rail-her", "rail-overview", "rail-search", "rail-account"] { XCTAssertTrue(element(id).exists, id) }
        XCTAssertFalse(element("rail-sessions").exists || element("rail-work").exists, "no places of the old map")
        shot("3-rail")
        tap("rail-account")
        XCTAssertTrue(app.buttons["account-settings-open"].waitForExistence(timeout: 5), "rail account opens the native menu")
        XCTAssertFalse(app.buttons["account-menu-overview"].exists, "no redundant places in account menu")
        app.coordinate(withNormalizedOffset: CGVector(dx: 0.6, dy: 0.5)).tap()
        XCTAssertTrue(app.buttons["account-settings-open"].waitForNonExistence(timeout: 5))
        tap("rail-overview")
        XCTAssertTrue(app.navigationBars["Overview"].waitForExistence(timeout: 5))
        XCTAssertTrue(rail.exists, "the rail stays from page to page")
        tap("rail-expand")
        XCTAssertTrue(drawer.waitForExistence(timeout: 5), "expanded again")
        XCTAssertTrue(rail.waitForNonExistence(timeout: 5))
        sleep(1) // until it has slid in

        if app.frame.width < drawer.frame.width + 400 {
            // No room for the expanded menu: asked for from the rail, it shows over the page; the shade or a row puts it away.
            XCTAssertTrue(scrim.isHittable, "the page shaded under it")
            shot("4-menu-over")
            scrim.tap()
            XCTAssertTrue(drawer.waitForNonExistence(timeout: 5), "put away")
            tap("rail-expand")
            XCTAssertTrue(drawer.waitForExistence(timeout: 5))
            visibleRow(rows).tap()
            XCTAssertTrue(drawer.waitForNonExistence(timeout: 5), "a row chosen puts it away")
        } else {
            visibleRow(rows).tap()
        }
        XCTAssertTrue(app.buttons["session-info"].waitForExistence(timeout: 10))

        // Upright: one column, the session in front, the menu behind its button.
        XCUIDevice.shared.orientation = .portrait
        sleep(2)
        XCTAssertTrue(app.buttons["session-info"].waitForExistence(timeout: 10), "the session still")
        XCTAssertFalse(rail.exists || drawer.exists, "alone")
        XCTAssertTrue(app.buttons["menu"].exists, "the menu behind its button")
        shot("5-upright-session")
    }

    /// On a wide screen (iPhone Duo unfolded landscape / Pro Max landscape), scrolling or tapping the standing
    /// sidebar, shrinking/expanding its rail, opening the right side panel, and sending all dismiss the keyboard.
    func testKeyboardDismissesAcrossBesideSidebarRailSidePanelAndSend() throws {
        XCUIDevice.shared.orientation = .portrait
        app.launchArguments += ["-DemoSessions", "24"]
        app.launch()
        tap("try-demo")
        XCUIDevice.shared.orientation = .landscapeLeft
        sleep(2)
        let drawer = element("drawer"), rail = element("rail"), keyboard = app.keyboards.firstMatch
        guard drawer.waitForExistence(timeout: 5) else { throw XCTSkip("no regular width on its side here") }

        let rows = drawer.buttons.matching(NSPredicate(format: "identifier BEGINSWITH %@", "session-"))
        XCTAssertTrue(rows.firstMatch.waitForExistence(timeout: 10))
        let currentRow = visibleRow(rows)
        currentRow.tap()

        let composer = element("thread-composer")
        XCTAssertTrue(composer.waitForExistence(timeout: 10), "session composer beside menu")

        // 1. Scrolling the sidebar list dismisses the keyboard.
        composer.tap()
        XCTAssertTrue(keyboard.waitForExistence(timeout: 5), "keyboard up beside sidebar")
        let startY = min(drawer.frame.maxY - 24, keyboard.frame.minY - 24)
        let endY = max(drawer.frame.minY + 72, startY - 90)
        let start = app.coordinate(withNormalizedOffset: .zero).withOffset(CGVector(dx: drawer.frame.midX, dy: startY))
        let end = app.coordinate(withNormalizedOffset: .zero).withOffset(CGVector(dx: drawer.frame.midX, dy: endY))
        start.press(forDuration: 0.05, thenDragTo: end, withVelocity: .default, thenHoldForDuration: 0)
        XCTAssertTrue(keyboard.waitForNonExistence(timeout: 5), "scrolling beside sidebar dismisses keyboard")

        // 2. Tapping the already-open session row or sidebar controls dismisses the keyboard.
        composer.tap()
        XCTAssertTrue(keyboard.waitForExistence(timeout: 5), "keyboard up before tapping sidebar")
        visibleRow(rows).tap()
        XCTAssertTrue(keyboard.waitForNonExistence(timeout: 5), "tapping sidebar row dismisses keyboard")

        // 3. Collapsing to rail and expanding from rail both dismiss the keyboard.
        composer.tap()
        XCTAssertTrue(keyboard.waitForExistence(timeout: 5), "keyboard up before menu-hide")
        tap("menu-hide")
        XCTAssertTrue(rail.waitForExistence(timeout: 5))
        XCTAssertTrue(keyboard.waitForNonExistence(timeout: 5), "collapsing sidebar to rail dismisses keyboard")

        composer.tap()
        XCTAssertTrue(keyboard.waitForExistence(timeout: 5), "keyboard up beside rail")
        tap("rail-expand")
        XCTAssertTrue(drawer.waitForExistence(timeout: 5))
        XCTAssertTrue(keyboard.waitForNonExistence(timeout: 5), "expanding rail dismisses keyboard")

        // 4. Opening and tapping inside the right-hand side panel dismisses the keyboard.
        if app.buttons["session-side-panel"].exists {
            composer.tap()
            XCTAssertTrue(keyboard.waitForExistence(timeout: 5), "keyboard up before opening side panel")
            tap("session-side-panel")
            let panel = element("side-panel")
            XCTAssertTrue(panel.waitForExistence(timeout: 5))
            XCTAssertTrue(keyboard.waitForNonExistence(timeout: 5), "opening side panel dismisses keyboard")

            composer.tap()
            XCTAssertTrue(keyboard.waitForExistence(timeout: 5), "keyboard up with side panel open")
            panel.coordinate(withNormalizedOffset: CGVector(dx: 0.5, dy: 0.25)).tap()
            XCTAssertTrue(keyboard.waitForNonExistence(timeout: 5), "tapping side panel dismisses keyboard")
            tap("session-side-panel")
        }

        // 5. Sending dismisses the keyboard on wide screen too.
        composer.tap()
        XCTAssertTrue(keyboard.waitForExistence(timeout: 5), "keyboard up before send")
        composer.typeText("Wide screen send check")
        tap("thread-send")
        XCTAssertTrue(keyboard.waitForNonExistence(timeout: 5), "sending dismisses keyboard on wide screen")
    }

    /// On iPhone Duo unfolded (`barsOnTheSide == true`), window and file tools belong in the system vertical bar,
    /// so `SessionSidePanel` hosted inside `WideSidePanelController` must NOT render duplicate top-strip buttons,
    /// while non-Duo wide screens (`barsOnTheSide == false`) still show them in the top strip.
    func testDuoUnfoldedSidePanelOmitsDuplicateTopStripButtons() throws {
        // 1. Duo unfolded (`barsOnTheSide == true`): top strip keeps only tabs, no duplicate window/file tools.
        XCUIDevice.shared.orientation = .portrait
        app.launchArguments = ["-HermeshTestTurns", "YES", "-HermeshTestDuoTabs", "YES", "-AppleLanguages", "(en)", "-AppleLocale", "en_US"]
        app.launch()
        tap("try-demo")
        XCUIDevice.shared.orientation = .landscapeLeft
        sleep(2)
        let drawer = element("drawer")
        guard drawer.waitForExistence(timeout: 5) else { throw XCTSkip("no regular width on its side here") }

        let rows = drawer.buttons.matching(NSPredicate(format: "identifier BEGINSWITH %@", "session-"))
        XCTAssertTrue(rows.firstMatch.waitForExistence(timeout: 10))
        rows.element(boundBy: 0).tap()
        XCTAssertTrue(app.buttons["session-info"].waitForExistence(timeout: 10))

        if app.buttons["session-side-panel"].exists {
            tap("session-side-panel")
        } else {
            tap("session-more")
            tap("session-files")
        }
        let panel = element("side-panel")
        XCTAssertTrue(panel.waitForExistence(timeout: 5), "side panel opens on Duo unfolded")
        XCTAssertTrue(panel.descendants(matching: .any)["side-panel-tab"].waitForExistence(timeout: 5), "tab chip shown")
        for duplicateID in ["side-panel-new", "side-panel-max", "side-panel-hide", "file-source", "file-more"] {
            XCTAssertFalse(panel.descendants(matching: .any)[duplicateID].exists,
                           "\(duplicateID) must not duplicate inside side-panel top strip when bars are on the side")
        }

        // 2. Non-Duo wide screen (`barsOnTheSide == false`): inline top-strip controls remain visible.
        app.terminate()
        XCUIDevice.shared.orientation = .portrait
        app.launchArguments = ["-HermeshTestTurns", "YES", "-AppleLanguages", "(en)", "-AppleLocale", "en_US"]
        app.launch()
        tap("try-demo")
        XCUIDevice.shared.orientation = .landscapeLeft
        sleep(2)
        XCTAssertTrue(drawer.waitForExistence(timeout: 5))
        XCTAssertTrue(rows.firstMatch.waitForExistence(timeout: 10))
        rows.element(boundBy: 0).tap()
        XCTAssertTrue(app.buttons["session-info"].waitForExistence(timeout: 10))
        tap("session-side-panel")
        XCTAssertTrue(panel.waitForExistence(timeout: 5), "side panel opens on non-Duo wide screen")
        for inlineID in ["side-panel-new", "side-panel-max", "side-panel-hide"] {
            XCTAssertTrue(panel.descendants(matching: .any)[inlineID].exists,
                          "\(inlineID) remains in side-panel top strip on non-Duo wide screen")
        }
    }

    /// Background Tasks sits inside the More (`…`) menu rather than cluttering the top/vertical toolbar,
    /// and its detail view supports back navigation, close, brief interactions, stopping tasks, and
    /// portrait <-> wide rotation without freezing or leaving stale state.
    func testBackgroundTasksInMoreMenuAndWideDetailNavigation() throws {
        XCUIDevice.shared.orientation = .portrait
        app.launchArguments = [
            "-HermeshTestTurns", "YES",
            "-HermeshTestDuoTabs", "YES",
            "-DemoPerfSuite",
            "-AppleLanguages", "(en)",
            "-AppleLocale", "en_US",
        ]
        app.launch()
        tap("try-demo")
        // Open Mega 80-Turn Architecture in portrait first (where the drawer has full vertical room),
        // then test wide landscape (Duo unfolded) and portrait <-> wide rotation end to end.
        tap("menu")
        let megaRow = app.buttons["session-Mega 80-Turn Architecture"].firstMatch
        XCTAssertTrue(megaRow.waitForExistence(timeout: 15), "mega session with background tasks")
        megaRow.tap()
        XCTAssertTrue(app.buttons["session-info"].waitForExistence(timeout: 15), "mega session opened")

        XCUIDevice.shared.orientation = .landscapeLeft
        sleep(2)
        let drawer = element("drawer")
        guard drawer.waitForExistence(timeout: 5) else { throw XCTSkip("no regular width on its side here") }
        XCTAssertTrue(app.buttons["session-info"].waitForExistence(timeout: 10))

        // 1. No standalone toolbar button; Background Tasks lives inside the More (`…`) menu.
        XCTAssertFalse(app.buttons["thread-background-tasks"].exists,
                       "background tasks button must live in the More menu rather than the toolbar")
        tap("session-more")
        let menuEntry = app.buttons["session-background-tasks"].firstMatch
        XCTAssertTrue(menuEntry.waitForExistence(timeout: 5), "Background Tasks entry in More menu")
        menuEntry.tap()

        let panel = element("background-tasks-panel")
        XCTAssertTrue(panel.waitForExistence(timeout: 5), "wide background tasks panel opens from More menu")

        // 2. Open a sub-agent task detail, interact with brief/copy, and go back cleanly (no freeze).
        let profilerRow = app.buttons["bg-task-bg-profiler"].firstMatch
        XCTAssertTrue(profilerRow.waitForExistence(timeout: 5))
        profilerRow.tap()

        let detail = element("background-task-detail")
        XCTAssertTrue(detail.waitForExistence(timeout: 5), "sub-agent detail opens")
        let briefToggle = app.buttons["bg-detail-brief-toggle"].firstMatch
        XCTAssertTrue(briefToggle.waitForExistence(timeout: 5) && briefToggle.isHittable)
        briefToggle.tap()
        briefToggle.tap()
        tap("bg-detail-brief-copy")

        let backBtn = app.buttons["background-detail-back"].firstMatch
        XCTAssertTrue(backBtn.waitForExistence(timeout: 5) && backBtn.isHittable)
        backBtn.tap()
        XCTAssertTrue(detail.waitForNonExistence(timeout: 5), "Back returns from detail to list")
        XCTAssertTrue(profilerRow.waitForExistence(timeout: 5), "list is responsive again after Back")

        // 3. Open a completed task detail and close the panel directly from detail view.
        let unitRow = app.buttons["bg-task-bg-unit-1"].firstMatch
        XCTAssertTrue(unitRow.waitForExistence(timeout: 5))
        unitRow.tap()
        XCTAssertTrue(detail.waitForExistence(timeout: 5), "completed task detail opens")

        let closeBtn = app.buttons["background-tasks-close"].firstMatch
        XCTAssertTrue(closeBtn.waitForExistence(timeout: 5) && closeBtn.isHittable)
        closeBtn.tap()
        XCTAssertTrue(panel.waitForNonExistence(timeout: 5), "Close button dismisses panel directly from detail")

        // 4. Reopening via the inline background line starts cleanly on the list (no stale detail), and stopping a task updates the count.
        let bgLine = app.buttons["thread-background-bar"].firstMatch
        XCTAssertTrue(bgLine.waitForExistence(timeout: 5), "inline background line visible at conversation end")
        XCTAssertTrue(bgLine.label.contains("2 background tasks running"), "inline line shows running count, got: \(bgLine.label)")
        // In short landscape viewports with queued messages below, ensure the inline line is clear of the top session bar before tapping.
        let topBarMaxY = app.buttons["session-info"].firstMatch.frame.maxY
        if bgLine.frame.minY < topBarMaxY + 8 {
            let scroll = app.scrollViews.allElementsBoundByIndex.max(by: { $0.frame.width < $1.frame.width })
            let from = scroll?.coordinate(withNormalizedOffset: CGVector(dx: 0.5, dy: 0.45))
            let to = scroll?.coordinate(withNormalizedOffset: CGVector(dx: 0.5, dy: 0.80))
            from?.press(forDuration: 0.02, thenDragTo: to!)
        }
        bgLine.tap()
        XCTAssertTrue(panel.waitForExistence(timeout: 5), "reopened from inline background line")
        XCTAssertFalse(detail.exists, "reopening starts on the task list, not a stale detail view")

        let stopDev = app.buttons["bg-task-stop-bg-dev-server"].firstMatch
        XCTAssertTrue(stopDev.waitForExistence(timeout: 5) && stopDev.isHittable)
        stopDev.tap()
        XCTAssertTrue(stopDev.waitForNonExistence(timeout: 5), "stopped running task leaves Running section")
        XCTAssertTrue(bgLine.label.contains("1 background task running"), "inline line updates to singular count, got: \(bgLine.label)")

        // 5. Enter detail in wide mode, rotate to portrait, and verify Back + Close + More menu work in portrait too.
        XCTAssertTrue(profilerRow.waitForExistence(timeout: 5))
        profilerRow.tap()
        XCTAssertTrue(detail.waitForExistence(timeout: 5))

        XCUIDevice.shared.orientation = .portrait
        sleep(2)
        XCTAssertTrue(detail.waitForExistence(timeout: 5), "detail remains open across wide -> portrait rotation")
        XCTAssertTrue(backBtn.waitForExistence(timeout: 5) && backBtn.isHittable)
        backBtn.tap()
        XCTAssertTrue(detail.waitForNonExistence(timeout: 5), "Back works in portrait sheet")
        XCTAssertTrue(closeBtn.waitForExistence(timeout: 5) && closeBtn.isHittable)
        closeBtn.tap()
        XCTAssertTrue(panel.waitForNonExistence(timeout: 5), "Close dismisses portrait sheet")

        XCTAssertFalse(app.buttons["thread-background-tasks"].exists,
                       "no standalone toolbar button in portrait either")
        tap("session-more")
        XCTAssertTrue(menuEntry.waitForExistence(timeout: 5), "Background Tasks remains accessible in portrait More menu")
        menuEntry.tap()
        XCTAssertTrue(panel.waitForExistence(timeout: 5), "portrait sheet opens from More menu")
    }

    /// A session row the list shows whole (it scrolls under the menu's top band, and keeps where it was left).
    private func visibleRow(_ rows: XCUIElementQuery) -> XCUIElement {
        let band = element("search").frame.maxY + 16
        let row = rows.allElementsBoundByIndex.first { $0.isHittable && $0.frame.minY >= band }
        XCTAssertNotNil(row, "a session row in view")
        return row ?? rows.firstMatch
    }

    private func element(_ identifier: String) -> XCUIElement {
        app.descendants(matching: .any).matching(identifier: identifier).firstMatch
    }

    private func tap(_ identifier: String) {
        let e = element(identifier)
        XCTAssertTrue(e.waitForExistence(timeout: 20), identifier)
        e.tap()
    }

    private func shot(_ name: String) {
        let png = XCUIScreen.main.screenshot().pngRepresentation
        let a = XCTAttachment(data: png, uniformTypeIdentifier: "public.png")
        a.name = name; a.lifetime = .keepAlways; add(a)
        guard let dir = ProcessInfo.processInfo.environment["HERMESH_WIDE_SHOTS"] else { return }
        try? png.write(to: URL(fileURLWithPath: dir).appendingPathComponent("\(name).png"))
    }
}
