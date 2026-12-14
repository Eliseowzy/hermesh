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

        // The menu's own collapse button sits to the right of search in its top bar and shrinks it to its rail:
        // Her, the overview, search, and the agents at work.
        let search = drawer.buttons["search"], hide = drawer.buttons["menu-hide"]
        XCTAssertTrue(hide.exists, "collapse button belongs to the menu's own top bar")
        XCTAssertLessThan(abs(hide.frame.midY - search.frame.midY), 4, "on the same row as search")
        XCTAssertGreaterThan(hide.frame.minX, search.frame.maxX, "to the right of search")
        XCTAssertLessThanOrEqual(hide.frame.maxX, drawer.frame.maxX, "inside the menu, not on the page")
        tap("menu-hide")
        XCTAssertTrue(rail.waitForExistence(timeout: 5), "the rail")
        XCTAssertTrue(drawer.waitForNonExistence(timeout: 5), "in the menu's place")
        XCTAssertLessThan(rail.frame.width, 160)
        XCTAssertFalse(app.buttons["menu"].exists || element("menu-hide").exists, "the rail expands it, not a button of the page's")
        for id in ["rail-new", "rail-her", "rail-overview", "rail-search", "rail-account"] { XCTAssertTrue(element(id).exists, id) }
        XCTAssertFalse(element("rail-sessions").exists || element("rail-work").exists, "no places of the old map")
        shot("3-rail")
        tap("rail-account")
        XCTAssertTrue(app.accountSettingsItem.waitForExistence(timeout: 5), "rail account opens the native menu")
        XCTAssertFalse(app.buttons["account-menu-overview"].exists, "no redundant places in account menu")
        app.coordinate(withNormalizedOffset: CGVector(dx: 0.6, dy: 0.5)).tap()
        XCTAssertTrue(app.accountSettingsItem.waitForNonExistence(timeout: 5))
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
        if (rows.allElementsBoundByIndex.first { $0.isHittable }?.frame.minY ?? 300) > 150 {
            let s = drawer.coordinate(withNormalizedOffset: CGVector(dx: 0.5, dy: 0.70))
            let e = drawer.coordinate(withNormalizedOffset: CGVector(dx: 0.5, dy: 0.30))
            s.press(forDuration: 0.05, thenDragTo: e, withVelocity: .slow, thenHoldForDuration: 0.15)
        }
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

    /// On iPhone Duo unfolded (`barsOnTheSide == true`), an open side panel owns its own top-right strip
    /// (`+`, Enlarge/Shrink, Hide, and file tools — matching iPad, Pro Max landscape, and Mac), while the system
    /// vertical bar stays page-level (`session-side-panel` appears only when the panel is closed, alongside pure `⋯`).
    func testDuoUnfoldedSidePanelPlacesControlsInTopStrip() throws {
        // 1. Duo unfolded (`barsOnTheSide == true`): top strip carries panel controls; vertical bar hides `session-side-panel` while open.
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

        XCTAssertTrue(app.buttons["session-side-panel"].waitForExistence(timeout: 5),
                      "vertical bar offers Show Side Panel while panel is closed")
        tap("session-side-panel")
        let panel = element("side-panel")
        XCTAssertTrue(panel.waitForExistence(timeout: 5), "side panel opens on Duo unfolded")
        XCTAssertTrue(panel.descendants(matching: .any)["side-panel-tab"].waitForExistence(timeout: 5), "tab chip shown")
        for inlineID in ["side-panel-new", "side-panel-max", "side-panel-hide"] {
            XCTAssertTrue(panel.descendants(matching: .any)[inlineID].exists,
                          "\(inlineID) sits in side-panel top-right strip on Duo unfolded")
        }
        XCTAssertTrue(app.buttons["session-side-panel"].waitForNonExistence(timeout: 5),
                      "vertical bar hides duplicate Show/Hide button while side panel is open")
        XCTAssertTrue(app.buttons["session-more"].exists, "session More remains in vertical bar")

        tap("side-panel-max")
        let covered = expectation(for: NSPredicate(format: "isHittable == false"), evaluatedWith: app.buttons["session-info"])
        XCTAssertEqual(XCTWaiter.wait(for: [covered], timeout: 5), .completed, "enlarge from top-right strip covers conversation")
        tap("side-panel-hide")
        XCTAssertTrue(panel.waitForNonExistence(timeout: 5), "hide from top-right strip closes enlarged panel")
        XCTAssertTrue(app.buttons["session-side-panel"].waitForExistence(timeout: 5),
                      "Show Side Panel returns to vertical bar once panel closes")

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
        // In short landscape viewports with queued messages below, ensure the inline line is clear of both top and bottom bars before tapping.
        let scroll = app.scrollViews.allElementsBoundByIndex.max(by: { $0.frame.width < $1.frame.width })
        for _ in 0..<3 {
            let topBarMaxY = app.buttons["session-info"].firstMatch.frame.maxY
            let composerMinY = element("thread-composer").frame.minY
            if bgLine.frame.minY < topBarMaxY + 8 {
                let from = scroll?.coordinate(withNormalizedOffset: CGVector(dx: 0.5, dy: 0.45))
                let to = scroll?.coordinate(withNormalizedOffset: CGVector(dx: 0.5, dy: 0.72))
                from?.press(forDuration: 0.05, thenDragTo: to!, withVelocity: .slow, thenHoldForDuration: 0.15)
            } else if composerMinY > 0 && bgLine.frame.maxY > composerMinY - 8 {
                let from = scroll?.coordinate(withNormalizedOffset: CGVector(dx: 0.5, dy: 0.72))
                let to = scroll?.coordinate(withNormalizedOffset: CGVector(dx: 0.5, dy: 0.45))
                from?.press(forDuration: 0.05, thenDragTo: to!, withVelocity: .slow, thenHoldForDuration: 0.15)
            } else {
                break
            }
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

    /// On a wide screen, the sidebar elastically yields to its rail whenever a trailing side panel or background-tasks
    /// panel opens, slides over as a peek overlay when asked from `rail-expand`, re-expands automatically whenever the
    /// panel closes or the user navigates to a single-column page (unless the user manually collapsed the sidebar),
    /// and absorbs narrow-screen file and folder views when unfolded/rotated to wide.
    func testElasticSidebarAndNarrowToWidePreviewAbsorption() throws {
        XCUIDevice.shared.orientation = .portrait
        app.launchArguments = [
            "-HermeshTestTurns", "YES",
            "-DemoPerfSuite",
            "-AppleLanguages", "(en)",
            "-AppleLocale", "en_US",
        ]
        app.launch()
        tap("try-demo")

        // 1. Narrow -> wide file absorption: open Project Files -> docs -> Architecture.md in portrait, then unfold to wide.
        tap("menu")
        let megaRow = app.buttons["session-Mega 80-Turn Architecture"].firstMatch
        XCTAssertTrue(megaRow.waitForExistence(timeout: 15), "mega session in menu")
        megaRow.tap()
        XCTAssertTrue(app.buttons["session-info"].waitForExistence(timeout: 15), "mega session opened")

        tap("session-more")
        tap("session-files")
        let folderPage = element("session-folder-page")
        XCTAssertTrue(folderPage.waitForExistence(timeout: 10), "narrow Project Files page")
        tap("folder-entry-docs")
        tap("folder-entry-Architecture.md")
        let filePage = element("session-file-page")
        XCTAssertTrue(filePage.waitForExistence(timeout: 10), "narrow file page")

        XCUIDevice.shared.orientation = .landscapeLeft
        sleep(2)
        let drawer = element("drawer"), rail = element("rail"), scrim = element("menu-scrim")
        let panel = element("side-panel")
        guard rail.waitForExistence(timeout: 5) || drawer.waitForExistence(timeout: 5) else {
            throw XCTSkip("no regular width on its side here")
        }

        XCTAssertTrue(panel.waitForExistence(timeout: 10), "narrow file page absorbed into wide side panel")
        XCTAssertTrue(filePage.waitForNonExistence(timeout: 5), "narrow file page popped")
        XCTAssertTrue(folderPage.waitForNonExistence(timeout: 5), "underlying narrow folder pages popped too")
        XCTAssertTrue(rail.waitForExistence(timeout: 5), "sidebar elastically shrank to rail for side panel")
        XCTAssertFalse(drawer.exists, "expanded sidebar hidden while side panel claims room")
        XCTAssertTrue(app.buttons["session-info"].isHittable, "conversation visible beside side panel")

        // 2. Scheme A peek: tapping rail-expand while side panel is open floats drawer over with scrim without closing panel.
        tap("rail-expand")
        XCTAssertTrue(drawer.waitForExistence(timeout: 5), "drawer peeks over page")
        XCTAssertTrue(scrim.isHittable, "scrim shades page under peeking drawer")
        scrim.tap()
        XCTAssertTrue(drawer.waitForNonExistence(timeout: 5), "tapping scrim puts peek away")
        XCTAssertTrue(panel.exists && rail.exists, "side panel and rail remain intact after peek")

        tap("rail-expand")
        XCTAssertTrue(drawer.waitForExistence(timeout: 5), "rail-expand opens floating peek again")
        tap("menu-hide")
        XCTAssertTrue(drawer.waitForNonExistence(timeout: 5), "menu-hide inside peek puts floating peek away without setting manual rail")
        XCTAssertTrue(panel.exists && rail.exists, "side panel and rail remain intact after menu-hide closes peek")

        // 3. Navigating to Overview (no trailing panel) re-expands sidebar; returning to Mega session yields back to rail.
        tap("rail-overview")
        XCTAssertTrue(drawer.waitForExistence(timeout: 5), "sidebar re-expands on Overview")
        XCTAssertTrue(rail.waitForNonExistence(timeout: 5))
        let drawerMega = drawer.buttons["session-Mega 80-Turn Architecture"].firstMatch
        XCTAssertTrue(drawerMega.waitForExistence(timeout: 10))
        let accountMinY = element("account").frame.minY
        if !drawerMega.isHittable || (accountMinY > 0 && drawerMega.frame.maxY > accountMinY - 4) {
            let from = drawer.coordinate(withNormalizedOffset: CGVector(dx: 0.5, dy: 0.65))
            let to = drawer.coordinate(withNormalizedOffset: CGVector(dx: 0.5, dy: 0.35))
            from.press(forDuration: 0.05, thenDragTo: to, withVelocity: .slow, thenHoldForDuration: 0.15)
        }
        drawerMega.tap()
        XCTAssertTrue(panel.waitForExistence(timeout: 5), "session's side panel restored")
        XCTAssertTrue(rail.waitForExistence(timeout: 5), "sidebar yields back to rail for open side panel")

        // 4. Closing the last tab closes the side panel and elastically re-expands the sidebar.
        tap("side-panel-close")
        XCTAssertTrue(panel.waitForNonExistence(timeout: 5), "closing last tab closes side panel")
        XCTAssertTrue(drawer.waitForExistence(timeout: 5), "sidebar elastically expands once side panel closes")
        XCTAssertTrue(rail.waitForNonExistence(timeout: 5))

        // 5. Toggling side panel on/off via toolbar button and Background Tasks on/off also shrink and re-expand sidebar.
        tap("session-side-panel")
        XCTAssertTrue(panel.waitForExistence(timeout: 5))
        XCTAssertTrue(rail.waitForExistence(timeout: 5), "sidebar shrinks on side-panel open")
        tap("side-panel-hide")
        XCTAssertTrue(panel.waitForNonExistence(timeout: 5))
        XCTAssertTrue(drawer.waitForExistence(timeout: 5), "sidebar expands on side-panel hide")

        tap("session-more")
        tap("session-background-tasks")
        let bgPanel = element("background-tasks-panel")
        XCTAssertTrue(bgPanel.waitForExistence(timeout: 5))
        XCTAssertTrue(rail.waitForExistence(timeout: 5), "sidebar shrinks for background tasks panel")
        tap("background-tasks-close")
        XCTAssertTrue(bgPanel.waitForNonExistence(timeout: 5))
        XCTAssertTrue(drawer.waitForExistence(timeout: 5), "sidebar expands when background tasks panel closes")

        // 6. Respect manual collapse: if user explicitly tapped menu-hide, closing side panel keeps rail.
        tap("menu-hide")
        XCTAssertTrue(rail.waitForExistence(timeout: 5))
        tap("session-side-panel")
        XCTAssertTrue(panel.waitForExistence(timeout: 5))
        tap("side-panel-hide")
        XCTAssertTrue(panel.waitForNonExistence(timeout: 5))
        XCTAssertTrue(rail.exists && !drawer.exists, "manual rail preference respected after side panel closes")
        tap("rail-expand")
        XCTAssertTrue(drawer.waitForExistence(timeout: 5), "rail-expand docks drawer again once panel is closed")

        // 7. Narrow -> wide folder absorption: drill into Project Files -> src in portrait, then unfold to wide.
        XCUIDevice.shared.orientation = .portrait
        sleep(2)
        tap("session-more")
        tap("session-files")
        XCTAssertTrue(folderPage.waitForExistence(timeout: 10))
        tap("folder-entry-src")
        XCTAssertTrue(app.buttons["folder-entry-index.ts"].waitForExistence(timeout: 10))
        XCUIDevice.shared.orientation = .landscapeLeft
        sleep(2)
        XCTAssertTrue(panel.waitForExistence(timeout: 10), "narrow folder page absorbed into wide side panel")
        XCTAssertTrue(folderPage.waitForNonExistence(timeout: 5), "narrow folder page popped")
        XCTAssertTrue(panel.buttons["tree-src/index.ts"].waitForExistence(timeout: 10), "tree opened to drilled subfolder")
        XCTAssertTrue(rail.waitForExistence(timeout: 5), "sidebar yielded to rail")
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
