import CoreGraphics
import UIKit
import XCTest

/// Regression tests for the iPhone session sidebar's floating account button over a long list
/// in both dark and light mode (no horizontal mask covering rows beside the avatar, avatar tap
/// and row taps beside it work, and scrolling reaches the final row above the avatar).
/// Also checks the Overview row while tasks are running and the connection is down.
///
///     xcodebuild test -project apps/ios/Hermesh.xcodeproj -scheme Hermesh \
///         -destination 'platform=iOS Simulator,name=…' -only-testing:HermeshUITests/SidebarUITests
final class SidebarUITests: XCTestCase {
    let app = XCUIApplication()

    private func launchDemo(_ arguments: [String]) {
        continueAfterFailure = false
        app.launchArguments = ["-AppleLanguages", "(en)", "-AppleLocale", "en_US"] + arguments
        app.launch()
        // Enter demo if onboarding shows (standalone run without a signed-in owner).
        let tryDemo = app.buttons["try-demo"]
        if tryDemo.waitForExistence(timeout: 10) {
            tryDemo.tap()
        }
    }

    func testLongSidebarNoBottomMaskDarkAndLight() throws {
        launchDemo(["-DemoSessions", "24"])
        openDrawer()
        for mode in ["dark", "light"] {
            setAppearance(mode)
            verifyLongSidebar(mode: mode)
        }
        // Verify tapping a row directly beside the floating account button opens that session.
        let drawer = app.descendants(matching: .any)["drawer"].firstMatch
        let account = app.buttons["account"]
        scrollDrawerToTop(drawer)
        let rowBeside = try XCTUnwrap(
            drawer.buttons.matching(NSPredicate(format: "identifier BEGINSWITH %@", "session-"))
                .allElementsBoundByIndex
                .first { $0.exists && $0.frame.maxY > account.frame.minY && $0.frame.minY < account.frame.maxY },
            "a session row aligned with the floating account button"
        )
        let tapX = (account.frame.maxX + drawer.frame.maxX) / 2
        let tapY = max(rowBeside.frame.minY + 4, min(rowBeside.frame.maxY - 4, account.frame.midY))
        app.coordinate(withNormalizedOffset: .zero)
            .withOffset(CGVector(dx: tapX, dy: tapY))
            .tap()
        XCTAssertTrue(app.buttons["session-info"].waitForExistence(timeout: 10),
                      "tapping a row beside the floating account button should open its session")
    }

    /// The avatar button opens a pull-up menu of two, as on the Mac: Usage and Limits, and Settings. Pairing is in the
    /// overview's +, and New Session / Her / Overview are the sidebar's own.
    func testAccountMenuIsUsageAndSettings() {
        launchDemo(["-DemoSessions", "24"])
        openDrawer()
        let drawer = app.descendants(matching: .any)["drawer"].firstMatch
        let account = app.buttons["account"]
        XCTAssertTrue(account.waitForExistence(timeout: 10))

        // Scroll to the very bottom of the 24-session list.
        let lastRow = app.buttons["session-Sidebar Task 24"]
        for _ in 0..<8 where !lastRow.exists || !lastRow.isHittable {
            let start = drawer.coordinate(withNormalizedOffset: CGVector(dx: 0.6, dy: 0.72))
            let end = drawer.coordinate(withNormalizedOffset: CGVector(dx: 0.6, dy: 0.2))
            start.press(forDuration: 0.05, thenDragTo: end, withVelocity: .default, thenHoldForDuration: 0)
            usleep(300_000)
        }
        XCTAssertTrue(lastRow.isHittable, "scrolled to bottom of 24-session list")

        // The native pull-up menu of the avatar button: the two, and nothing that has its place elsewhere.
        account.tap()
        XCTAssertTrue(app.accountSettingsItem.waitForExistence(timeout: 5), "expected account-settings-open in account menu")
        for redundant in ["account-menu-new", "account-menu-her", "account-menu-overview"] {
            XCTAssertFalse(app.buttons[redundant].exists, "redundant \(redundant) should not appear in account menu")
        }
        for title in ["Connect an Agent…", "Add Environment…", "Scan a Code…", "Enter a Pairing Code…"] {
            XCTAssertFalse(app.buttons[title].exists, "'\(title)' is in the overview's +")
        }
        XCTAssertLessThan(app.accountUsageItem.frame.minY, app.accountSettingsItem.frame.minY, "Settings last")
        attach(XCUIScreen.main.screenshot(), name: "sidebar-account-menu")

        app.openUsageLimits()
        XCTAssertTrue(app.descendants(matching: .any)["limit-claude-300"].firstMatch.waitForExistence(timeout: 10), "it opens on Limits")
        app.buttons["close"].tap()
        XCTAssertTrue(account.waitForExistence(timeout: 5), "back to the sidebar")
    }

    /// With Duo's bars on the side, Usage and Limits has its two pages as its title, at the cards' edge, not a control
    /// alone in the bar the cross has left.
    func testDuoUsageAndLimitsTitles() {
        launchDemo(["-HermeshTestDuoTabs", "YES"])
        app.buttons["menu"].tap()
        XCTAssertTrue(app.buttons["account"].waitForExistence(timeout: 10))
        app.buttons["account"].tap()
        XCTAssertTrue(app.accountSettingsItem.waitForExistence(timeout: 10))
        app.accountUsageItem.tap()
        let limits = app.buttons["limits-title"], usage = app.buttons["usage-title"]
        XCTAssertTrue(limits.waitForExistence(timeout: 10))
        XCTAssertFalse(app.segmentedControls["usage-limits-views"].exists)
        XCTAssertTrue(limits.isSelected && !usage.isSelected, "it opens on Limits")
        XCTAssertTrue(app.descendants(matching: .any)["limit-claude-300"].firstMatch.waitForExistence(timeout: 10))
        attach(XCUIScreen.main.screenshot(), name: "duo-limits")
        usage.tap()
        XCTAssertTrue(app.segmentedControls["usage-group"].waitForExistence(timeout: 10))
        XCTAssertTrue(usage.isSelected && !limits.isSelected)
        XCTAssertEqual(limits.frame.minX, app.segmentedControls["usage-group"].frame.minX, accuracy: 6, "in line with what is under it")
        attach(XCUIScreen.main.screenshot(), name: "duo-usage")
        app.buttons["close"].tap()
        XCTAssertTrue(limits.waitForNonExistence(timeout: 10))
    }

    /// A session that cleanly completes while the owner is viewing another page lights up with the brand-blue
    /// unread dot (taking priority over the Git pushed icon) in both the standalone Sessions Hub and the sidebar
    /// drawer, then clears immediately once opened to reveal the underlying Git mark.
    func testFreshlyCompletedSessionShowsUnreadBlueDotUntilOpened() {
        launchDemo(["-HermeshTestDuoTabs", "YES"])
        let tabBar = app.tabBars.firstMatch
        XCTAssertTrue(tabBar.waitForExistence(timeout: 10))

        // Open the standalone All Sessions hub: pre-existing settled sessions never start with an unread dot.
        tabBar.buttons["sessions-place"].tap()
        let hub = app.descendants(matching: .any)["sessions-hub"].firstMatch
        XCTAssertTrue(hub.waitForExistence(timeout: 10))
        let oldDone = hub.buttons["session-Add a welcome page"]
        XCTAssertTrue(oldDone.waitForExistence(timeout: 10))
        XCTAssertNotEqual(oldDone.value as? String, "Completed, unread")

        // Answer "Choose a greeting" and immediately return to the All Sessions hub before its 8s run completes.
        let taskRow = hub.buttons["session-Choose a greeting"]
        XCTAssertTrue(taskRow.waitForExistence(timeout: 10))
        taskRow.tap()
        let choice = app.buttons["Welcome aboard!"]
        XCTAssertTrue(choice.waitForExistence(timeout: 10))
        choice.tap()
        let answer = app.buttons["answer"]
        XCTAssertTrue(answer.waitForExistence(timeout: 10))
        answer.tap()

        // Re-tap Sessions </> tab to return immediately to SessionsHubView while the turn is running.
        tabBar.buttons["sessions-place"].tap()
        XCTAssertTrue(hub.waitForExistence(timeout: 10))

        // Once the turn finishes while away, the row shows the unread completion state in SessionsHubView.
        let unreadPred = NSPredicate(format: "value == %@", "Completed, unread")
        let hubUnread = XCTNSPredicateExpectation(predicate: unreadPred, object: taskRow)
        XCTAssertEqual(XCTWaiter.wait(for: [hubUnread], timeout: 20), .completed,
                       "freshly completed session should show unread dot in All Sessions hub (got \(String(describing: taskRow.value)))")

        // Open the sidebar drawer: the same session row also shows the unread blue dot there.
        openDrawer()
        let drawer = app.descendants(matching: .any)["drawer"].firstMatch
        let drawerRow = drawer.buttons["session-Choose a greeting"]
        XCTAssertTrue(drawerRow.waitForExistence(timeout: 10))
        XCTAssertEqual(drawerRow.value as? String, "Completed, unread",
                       "freshly completed session should show unread dot in sidebar drawer")

        // Tapping the row opens the session and clears the unread dot, revealing the underlying Pushed mark.
        drawerRow.tap()
        XCTAssertTrue(app.buttons["session-info"].waitForExistence(timeout: 10))
        openDrawer()
        XCTAssertTrue(drawerRow.waitForExistence(timeout: 10))
        XCTAssertEqual(drawerRow.value as? String, "Pushed",
                       "viewing the completed session clears the unread dot and reveals Pushed")
    }

    /// Exercises Duo's decoupled two-state vertical bar when closed (`[ Conversations -> New Session | Sessions </> | Her | Overview ]`
    /// in `UITabBar` while a page is in view, locking `Sessions </>` while viewing any session so a single thumb tap returns
    /// to `SessionsHubView` and `Conversations 💬` jumps straight to New Session; hiding `UITabBar` and all page toolbar items
    /// when the sidebar slides out) and conventional split-view mode when unfolded beside the page.
    func testDuoNativeTabBarAndUnfoldedSidebarFooter() {
        launchDemo(["-HermeshTestDuoTabs", "YES", "-HermeshTestTurns", "YES"])
        let tabBar = app.tabBars.firstMatch
        XCTAssertTrue(tabBar.waitForExistence(timeout: 10), "native UITabBar shown on Duo closed page")
        for id in ["conversations-place", "sessions-place", "her-place", "overview-place"] {
            XCTAssertTrue(tabBar.buttons[id].exists, "expected \(id) in native 4-button UITabBar")
        }
        for forbiddenWhenClosed in ["account", "new-session-place", "new", "menu-close", "search", "view-options"] {
            XCTAssertFalse(app.buttons[forbiddenWhenClosed].exists, "\(forbiddenWhenClosed) must not appear while sidebar is closed on Her")
        }

        // Overview tab opens Overview, its + the only place for pairing on Duo closed; tapping See All switches straight to the
        // Sessions </> tab (full SessionsHubView) instead of pushing a stale list.
        tabBar.buttons["overview-place"].tap()
        XCTAssertTrue(app.navigationBars["Overview"].waitForExistence(timeout: 10))
        XCTAssertTrue(tabBar.buttons["overview-place"].isSelected)
        XCTAssertTrue(app.buttons["new"].waitForExistence(timeout: 5), "+ on Overview when Duo sidebar is closed")
        attach(XCUIScreen.main.screenshot(), name: "duo-closed-overview")
        let seeAll = app.buttons["see-all"]
        for _ in 0 ..< 5 where !seeAll.isHittable { app.swipeUp() }
        XCTAssertTrue(seeAll.waitForExistence(timeout: 5) && seeAll.isHittable, "See All under Recently Finished on Overview")
        seeAll.tap()
        let hubFromOverview = app.descendants(matching: .any)["sessions-hub"].firstMatch
        XCTAssertTrue(hubFromOverview.waitForExistence(timeout: 10), "See All on Duo closed opens SessionsHubView")
        XCTAssertTrue(tabBar.buttons["sessions-place"].isSelected, "See All switches vertical tab bar to Sessions </>")
        XCTAssertFalse(tabBar.buttons["overview-place"].isSelected)
        XCTAssertEqual(app.staticTexts["sessions-hub-title"].label, "Tasks", "unified Tasks title on SessionsHubView")

        tabBar.buttons["conversations-place"].tap()
        XCTAssertTrue(app.descendants(matching: .any)["new-session-title"].firstMatch.waitForExistence(timeout: 10),
                      "Conversations bubble opens New Session")
        XCTAssertTrue(tabBar.buttons["conversations-place"].isSelected)
        XCTAssertFalse(tabBar.buttons["sessions-place"].isSelected)

        // Sessions </> tab opens the standalone SessionsHubView (with environment filter pills, Search + View Options,
        // and no redundant floating + button).
        tabBar.buttons["sessions-place"].tap()
        let hub = app.descendants(matching: .any)["sessions-hub"].firstMatch
        XCTAssertTrue(hub.waitForExistence(timeout: 10), "Sessions </> tab opens standalone SessionsHubView")
        XCTAssertTrue(tabBar.buttons["sessions-place"].isSelected)
        XCTAssertFalse(tabBar.buttons["conversations-place"].isSelected)
        XCTAssertTrue(app.buttons["hub-env-all"].exists, "environment filter strip shown at top of SessionsHubView")
        XCTAssertTrue(app.buttons["search"].exists && app.buttons["view-options"].exists,
                      "Search and ViewMenu shown on SessionsHubView")
        XCTAssertFalse(app.buttons["new-session-place"].exists && app.buttons["new"].exists,
                       "no redundant + button on SessionsHubView since Conversations bubble is adjacent")

        // Tapping a session row inside SessionsHubView pushes that session onto the navigation stack (keeping
        // `sessions-place` </> locked) so swiping back from the left edge returns to SessionsHubView rather than
        // sliding open the sidebar.
        app.buttons["session-Add a welcome page"].tap()
        XCTAssertTrue(app.buttons["session-info"].waitForExistence(timeout: 10))
        XCTAssertTrue(tabBar.buttons["sessions-place"].isSelected, "entering a session locks highlight onto Sessions </> tab")
        XCTAssertFalse(tabBar.buttons["conversations-place"].isSelected, "Conversations bubble stays unlocked while viewing an existing session")
        let edgeStart = app.coordinate(withNormalizedOffset: CGVector(dx: 0.02, dy: 0.5))
        let edgeEnd = app.coordinate(withNormalizedOffset: CGVector(dx: 0.78, dy: 0.5))
        edgeStart.press(forDuration: 0.05, thenDragTo: edgeEnd, withVelocity: .fast, thenHoldForDuration: 0)
        XCTAssertTrue(hub.waitForExistence(timeout: 10), "left-edge swipe back from a hub-opened session returns to SessionsHubView")
        XCTAssertFalse(app.buttons["menu-close"].exists, "swipe back from a hub-opened session must NOT open the sidebar")

        // Entering again and re-tapping `sessions-place` (</>) also returns directly to SessionsHubView!
        app.buttons["session-Add a welcome page"].tap()
        XCTAssertTrue(app.buttons["session-info"].waitForExistence(timeout: 10))
        tabBar.buttons["sessions-place"].tap()
        XCTAssertTrue(hub.waitForExistence(timeout: 10), "re-tapping Sessions </> from a session returns straight to SessionsHubView")

        // Sliding out the sidebar via top menu button switches to the sidebar's dedicated controls:
        // top `[ Collapse, Search, View Options ]`, bottom `[ Account | + New ]`, and hides the page's UITabBar completely.
        app.buttons["menu"].tap()
        XCTAssertTrue(app.buttons["menu-close"].waitForExistence(timeout: 5), "top Collapse button shown in sidebar")
        XCTAssertTrue(app.buttons["search"].exists && app.buttons["view-options"].exists,
                      "Search and View Options shown in the sidebar's top vertical bar")
        XCTAssertFalse(tabBar.isHittable, "page UITabBar hidden while sidebar is open")
        XCTAssertFalse(app.buttons["her-place"].isHittable && app.buttons["overview-place"].isHittable,
                       "no duplicate Her / Overview buttons in slid-out sidebar")
        for id in ["account", "new-session-place"] {
            XCTAssertTrue(app.buttons[id].waitForExistence(timeout: 5), "expected \(id) in slid-out sidebar bottom bar")
        }
        attach(XCUIScreen.main.screenshot(), name: "duo-closed-sidebar-clean")

        // Tapping a session opens that session (`session-more` ⋯ appears while sidebar is closed, and disappears completely
        // when the sidebar slides out again).
        app.buttons["session-Add a welcome page"].tap()
        XCTAssertTrue(app.buttons["session-info"].waitForExistence(timeout: 10))
        XCTAssertTrue(app.buttons["session-more"].waitForExistence(timeout: 5), "session ⋯ shown on session page while sidebar is closed")
        XCTAssertTrue(tabBar.buttons["sessions-place"].isSelected, "Sessions </> tab stays locked when opening session from sidebar")
        XCTAssertFalse(app.buttons["account"].exists, "no avatar leaked on session page while sidebar is closed")
        XCTAssertFalse(app.buttons["new-session-place"].exists, "no + leaked on session page while sidebar is closed")
        XCTAssertTrue(tabBar.waitForExistence(timeout: 5) && tabBar.isHittable, "page UITabBar returns on session page")

        let wordmark = app.descendants(matching: .any)["drawer"].descendants(matching: .any).matching(NSPredicate(format: "label == %@", "Hermesh")).firstMatch
        app.buttons["menu"].tap()
        XCTAssertTrue(app.buttons["menu-close"].waitForExistence(timeout: 5))
        let wordmarkOpenY = wordmark.frame.minY
        XCTAssertEqual(wordmarkOpenY, 35, accuracy: 2.5,
                       "DrawerView ignores NavigationStack top safe area so Wordmark sits at fixed 24pt+11pt=35pt even when navigationBar is visible")
        XCTAssertFalse(app.buttons["session-more"].exists, "session ⋯ must NOT bleed into vertical bar while sidebar is open")
        XCTAssertTrue(app.buttons["search"].exists && app.buttons["view-options"].exists,
                      "Search and View Options present at top of vertical bar while sidebar is open over a session")
        app.buttons["menu-close"].tap()
        XCTAssertTrue(app.buttons["session-more"].waitForExistence(timeout: 5), "session ⋯ returns once sidebar closes")
        XCTAssertFalse(app.buttons["account"].exists && app.buttons["new-session-place"].exists,
                       "sidebar bottom buttons disappear once sidebar closes")

        // Swiping open the sidebar keeps Wordmark at the exact same Y without navigation-bar safe-area jitter.
        swipeOpenDrawer()
        XCTAssertTrue(app.buttons["menu-close"].waitForExistence(timeout: 5))
        XCTAssertEqual(wordmark.frame.minY, wordmarkOpenY, accuracy: 0.5, "Wordmark Y stays stable across swipe and button open")
        app.buttons["menu-close"].tap()
        XCTAssertTrue(app.buttons["session-more"].waitForExistence(timeout: 5))

        tabBar.buttons["conversations-place"].tap()
        XCTAssertTrue(app.descendants(matching: .any)["new-session-title"].firstMatch.waitForExistence(timeout: 10),
                      "tapping Conversations bubble from a session goes straight to New Session")

        // When unfolded beside the page, Duo returns to conventional split-view mode: no thumb UITabBar, Her and
        // Overview rows in the left sidebar list, and Liquid Glass [ Account ··· + New ] over a soft bottom edge blur.
        XCUIDevice.shared.orientation = .landscapeLeft
        defer { XCUIDevice.shared.orientation = .portrait }
        sleep(2)
        let drawer = app.descendants(matching: .any)["drawer"].firstMatch
        if app.frame.width > app.frame.height, drawer.exists, !app.buttons["menu"].exists {
            XCTAssertFalse(tabBar.isHittable, "no thumb UITabBar when unfolded beside the page")
            XCTAssertTrue(drawer.buttons["her-place"].exists && drawer.buttons["overview-place"].exists,
                          "Her and Overview return to the left sidebar list when unfolded")
            let search = drawer.buttons["search"], hide = drawer.buttons["menu-hide"]
            XCTAssertTrue(search.exists && hide.exists, "Search and Collapse sit in the unfolded sidebar's own top bar")
            XCTAssertGreaterThan(hide.frame.minX, search.frame.maxX, "Collapse sits to the right of Search in the sidebar header")
            XCTAssertEqual(hide.frame.midY, search.frame.midY, accuracy: 4, "Collapse aligned horizontally with Search")
            XCTAssertFalse(app.navigationBars.firstMatch.buttons["menu-hide"].exists, "no Collapse button in Duo's right-edge page navigation bar")
            let account = drawer.buttons["account"]
            let plusNew = drawer.buttons["new-session-place"]
            XCTAssertTrue(account.exists && plusNew.exists, "avatar and Liquid Glass + New sit at the unfolded sidebar's foot")
            XCTAssertGreaterThan(plusNew.frame.minX, account.frame.maxX, "+ New sits to the right of the avatar")
            XCTAssertEqual(plusNew.frame.midY, account.frame.midY, accuracy: 4, "+ New aligned horizontally with avatar")
            attach(XCUIScreen.main.screenshot(), name: "duo-unfolded-liquid-glass-blur")
        }
    }

    /// Verifies that both SessionPage and HerConversation host their bottom composers in a soft-edge `.safeAreaBar(edge: .bottom)`
    /// (matching the top SessionBar and the unfolded Sidebar footer), while keeping the `to-end` button hittable above the bar
    /// on both slab portrait and unfolded wide split-screen layouts.
    func testComposerBottomSoftEdgeBlurSlabAndUnfolded() throws {
        XCUIDevice.shared.orientation = .portrait
        defer { XCUIDevice.shared.orientation = .portrait }
        launchDemo(["-DemoSessionDetailRegression", "-DemoSessions", "16", "-HerDemo", "24", "-HermeshTestTurns", "YES"])

        // 1. Slab portrait: open Long history session, scroll up so messages pass under both top SessionBar and bottom composer,
        //    and verify `to-end` sits above the composer and scrolls back to the bottom when tapped.
        openDrawer()
        let longRow = app.descendants(matching: .any)["session-Long history session"].firstMatch
        XCTAssertTrue(longRow.waitForExistence(timeout: 10), "Long history session in drawer")
        longRow.tap()

        let composer = app.descendants(matching: .any)["thread-composer"].firstMatch
        let latest = app.staticTexts.matching(NSPredicate(format: "label BEGINSWITH %@", "Long latest #24")).firstMatch
        XCTAssertTrue(composer.waitForExistence(timeout: 10), "session composer")
        XCTAssertTrue(latest.waitForExistence(timeout: 10), "opened at bottom message")

        let win = app.windows.firstMatch
        for _ in 0..<3 {
            let s = win.coordinate(withNormalizedOffset: CGVector(dx: 0.5, dy: 0.32))
            let e = win.coordinate(withNormalizedOffset: CGVector(dx: 0.5, dy: 0.78))
            s.press(forDuration: 0.05, thenDragTo: e, withVelocity: .default, thenHoldForDuration: 0.2)
            usleep(200_000)
        }
        let toEnd = app.buttons["to-end"]
        XCTAssertTrue(toEnd.waitForExistence(timeout: 5), "to-end appears above bottom safeAreaBar when scrolled up")
        XCTAssertTrue(toEnd.isHittable, "to-end remains hittable above bottom safeAreaBar")
        XCTAssertLessThan(toEnd.frame.maxY, composer.frame.minY, "to-end floats above composer")
        usleep(300_000)
        let slabShot = XCUIScreen.main.screenshot()
        attach(slabShot, name: "slab-session-top-and-bottom-soft-blur")

        // Pixel check: text scrolled into the bottom safeAreaBar pocket (just below the composer glass) is softened/attenuated
        // compared to sharp full-contrast conversation rows in the middle of the viewport.
        let midViewport = CGRect(x: win.frame.minX + 24, y: win.frame.midY - 80, width: win.frame.width - 48, height: 140)
        let underPocket = CGRect(x: win.frame.minX + 24, y: composer.frame.maxY + 7, width: win.frame.width - 48, height: 3)
        let midContrast = contrastStats(in: slabShot.image, rectInPoints: midViewport)
        let pocketContrast = contrastStats(in: slabShot.image, rectInPoints: underPocket)
        XCTAssertGreaterThan(midContrast.range, 0.5, "expected sharp message text in middle viewport")
        XCTAssertLessThan(pocketContrast.range, midContrast.range * 0.65,
                          "bottom safeAreaBar soft edge attenuates content under composer (pocket=\(pocketContrast.range), mid=\(midContrast.range))")

        toEnd.tap()
        XCTAssertTrue(toEnd.waitForNonExistence(timeout: 6), "tapping to-end returns session to bottom")

        // 2. Unfolded wide split-screen: Sidebar footer on the left and Session / Her composers on the right share symmetrical
        //    bottom soft scroll-edge blurs, and `to-end` works on both SessionPage and HerConversation.
        XCUIDevice.shared.orientation = .landscapeLeft
        sleep(2)
        let drawer = app.descendants(matching: .any)["drawer"].firstMatch
        guard app.frame.width > app.frame.height, drawer.waitForExistence(timeout: 5), !app.buttons["menu"].exists else {
            throw XCTSkip("no wide beside layout on this simulator")
        }

        let convX = (drawer.frame.maxX + app.frame.maxX) / 2
        for _ in 0..<3 {
            let s = app.coordinate(withNormalizedOffset: .zero).withOffset(CGVector(dx: convX, dy: app.frame.height * 0.32))
            let e = app.coordinate(withNormalizedOffset: .zero).withOffset(CGVector(dx: convX, dy: app.frame.height * 0.78))
            s.press(forDuration: 0.05, thenDragTo: e, withVelocity: .default, thenHoldForDuration: 0.2)
            usleep(200_000)
        }
        XCTAssertTrue(toEnd.waitForExistence(timeout: 5), "to-end appears in unfolded session view")
        usleep(300_000)
        attach(XCUIScreen.main.screenshot(), name: "unfolded-symmetrical-session-bottom-blur")
        toEnd.tap()
        XCTAssertTrue(toEnd.waitForNonExistence(timeout: 6), "tapping to-end in unfolded session returns to bottom")

        // Switch to Her beside the sidebar, scroll up so messages pass under HerComposer, and verify Her's `to-end` + blur.
        drawer.buttons["her-place"].tap()
        let herComposer = app.descendants(matching: .any)["her-composer"].firstMatch
        XCTAssertTrue(herComposer.waitForExistence(timeout: 10), "Her composer beside sidebar")
        usleep(500_000)
        for _ in 0..<3 {
            let s = app.coordinate(withNormalizedOffset: .zero).withOffset(CGVector(dx: convX, dy: app.frame.height * 0.36))
            let e = app.coordinate(withNormalizedOffset: .zero).withOffset(CGVector(dx: convX, dy: app.frame.height * 0.80))
            s.press(forDuration: 0.05, thenDragTo: e, withVelocity: .default, thenHoldForDuration: 0.2)
            usleep(200_000)
        }
        XCTAssertTrue(toEnd.waitForExistence(timeout: 5), "to-end appears above HerComposer when scrolled up")
        XCTAssertTrue(toEnd.isHittable, "Her to-end is hittable above safeAreaBar")
        XCTAssertLessThan(toEnd.frame.maxY, herComposer.frame.minY, "Her to-end floats above HerComposer")
        usleep(300_000)
        let herShot = XCUIScreen.main.screenshot()
        attach(herShot, name: "unfolded-symmetrical-her-bottom-blur")

        let herMid = CGRect(x: drawer.frame.maxX + 24, y: app.frame.midY - 70, width: app.frame.maxX - drawer.frame.maxX - 48, height: 120)
        let herUnder = CGRect(x: drawer.frame.maxX + 24, y: herComposer.frame.maxY + 7, width: app.frame.maxX - drawer.frame.maxX - 48, height: 4)
        let herMidContrast = contrastStats(in: herShot.image, rectInPoints: herMid)
        let herPocketContrast = contrastStats(in: herShot.image, rectInPoints: herUnder)
        XCTAssertGreaterThan(herMidContrast.range, 0.4, "expected sharp Her message content in middle viewport")
        XCTAssertLessThan(herPocketContrast.range, herMidContrast.range * 0.65,
                          "HerComposer safeAreaBar soft edge blurs and attenuates content under composer (pocket=\(herPocketContrast.range), mid=\(herMidContrast.range))")

        toEnd.tap()
        XCTAssertTrue(toEnd.waitForNonExistence(timeout: 6), "tapping Her to-end returns HerConversation to bottom")
    }

    /// Verifies that standalone `SessionsHubView` runs live provider-orbit and shimmer animations (not frozen when
    /// `drawerOpen == false`), reflects real disconnected/connecting Relay states on machine pills instead of stale
    /// green dots, and opens `ConnectionDiagnosticsSheet` from its live sync banner.
    func testDuoSessionsHubAnimationsAndNetworkStates() {
        launchDemo(["-HermeshTestDuoTabs", "YES", "-DemoSidebarActivity", "YES"])
        let tabBar = app.tabBars.firstMatch
        XCTAssertTrue(tabBar.waitForExistence(timeout: 10))
        tabBar.buttons["sessions-place"].tap()

        let hub = app.descendants(matching: .any)["sessions-hub"].firstMatch
        XCTAssertTrue(hub.waitForExistence(timeout: 10), "SessionsHubView opened")

        // 1. Disconnected Relay (`DemoSidebarActivity` sets `relayConnected = false`):
        //    sync banner appears and machine pill reports Connecting/Reconnecting rather than stale Online.
        let syncLine = app.descendants(matching: .any)["sync-line"].firstMatch
        XCTAssertTrue(syncLine.waitForExistence(timeout: 10), "live sync banner shown on SessionsHubView when Relay is down")
        XCTAssertTrue(syncLine.label.contains("Connecting to Hermesh") || syncLine.label.contains("Can’t reach Hermesh"))

        let macPill = app.buttons["hub-env-Mac mini"]
        XCTAssertTrue(macPill.waitForExistence(timeout: 5))
        let pillVal = (macPill.value as? String) ?? ""
        XCTAssertTrue(pillVal.contains("Connecting") || pillVal.contains("Reconnecting"),
                      "machine pill must reflect Connecting/Reconnecting when Relay is disconnected, got '\(pillVal)'")

        // 2. Live running-session animation on SessionsHubView (`drawerOpen == false`):
        //    coding row omits leading provider logo/orbit and animates the trailing brand-blue 3-dot wave.
        let runningRow = app.buttons["session-Running sidebar task"]
        XCTAssertTrue(runningRow.waitForExistence(timeout: 10), "running session row in SessionsHubView")
        usleep(400_000)
        let shot1 = XCUIScreen.main.screenshot()
        usleep(380_000)
        let shot2 = XCUIScreen.main.screenshot()
        attach(shot1, name: "sessions-hub-live-wave-and-connecting")

        let leading = CGRect(x: runningRow.frame.minX + 20, y: runningRow.frame.minY + 4, width: 32, height: 30)
        let leadingBlue = blueOrbitStats(first: shot1.image, second: shot2.image, rectInPoints: leading)
        XCTAssertEqual(leadingBlue.bluePixels, 0, "coding session row must not render a leading blue provider orbit (got \(leadingBlue.bluePixels))")

        let trailing = CGRect(x: runningRow.frame.maxX - 50, y: runningRow.frame.minY + 4, width: 34, height: 30)
        let wave = blueOrbitStats(first: shot1.image, second: shot2.image, rectInPoints: trailing)
        XCTAssertGreaterThan(wave.bluePixels, 6, "expected brand-blue wave-dot pixels at trailing end of SessionsHubView running row (got \(wave.bluePixels))")
        XCTAssertGreaterThan(wave.changedPixels, 4, "expected trailing 3-dot wave animation to advance over time on SessionsHubView (got \(wave.changedPixels))")

        // 3. Tapping the sync banner opens ConnectionDiagnosticsSheet with Reconnect Now.
        syncLine.tap()
        XCTAssertTrue(app.navigationBars["Connection Diagnostics"].waitForExistence(timeout: 5),
                      "tapping sync banner opens ConnectionDiagnosticsSheet")
        let reconnect = app.buttons["connection-diagnostics-reconnect"]
        for _ in 0..<3 where !reconnect.exists || !reconnect.isHittable { app.swipeUp() }
        XCTAssertTrue(reconnect.waitForExistence(timeout: 5), "Reconnect Now available in ConnectionDiagnosticsSheet")
    }

    /// Verifies that an offline environment in `SessionsHubView` stays quiet on All / online filters (expressed only
    /// via the offline environment capsule), sorts online ahead of slow ahead of offline despite alphabetical names,
    /// renders offline session rows with a compact offline icon instead of "State unknown" text, and reveals the
    /// contextual glass notice banner only when selected.
    func testDuoSessionsHubOfflineCapsuleAndContextualNotice() {
        launchDemo(["-HermeshTestDuoTabs", "YES", "-DemoOfflineMachine", "YES", "-DemoSlowMachine", "YES"])
        let tabBar = app.tabBars.firstMatch
        XCTAssertTrue(tabBar.waitForExistence(timeout: 10))
        tabBar.buttons["sessions-place"].tap()

        let hub = app.descendants(matching: .any)["sessions-hub"].firstMatch
        XCTAssertTrue(hub.waitForExistence(timeout: 10), "SessionsHubView opened")

        let linuxPill = app.buttons["hub-env-Linux Studio"]
        let slowPill = app.buttons["hub-env-Alpha Slow"]
        let macPill = app.buttons["hub-env-Mac mini"]
        let allPill = app.buttons["hub-env-all"]
        XCTAssertTrue(linuxPill.waitForExistence(timeout: 5), "offline environment pill shown")
        XCTAssertTrue(slowPill.exists, "slow environment pill shown")
        XCTAssertTrue(macPill.exists, "online environment pill shown")
        XCTAssertEqual(linuxPill.value as? String, "Offline", "offline pill reports Offline state")
        XCTAssertEqual(slowPill.value as? String, "Online", "slow online pill reports Online state")
        XCTAssertEqual(macPill.value as? String, "Online", "online pill reports Online state")

        // Availability ordering overrides alphabetical names ("Alpha Slow" < "Linux Studio" < "Mac mini"):
        // All -> Mac mini (fast online) -> Alpha Slow (slow online) -> Linux Studio (offline).
        XCTAssertLessThan(allPill.frame.minX, macPill.frame.minX, "All stays leftmost")
        XCTAssertLessThan(macPill.frame.minX, slowPill.frame.minX, "fast online environment appears before slow environment")
        XCTAssertLessThan(slowPill.frame.minX, linuxPill.frame.minX, "slow online environment appears before offline environment")

        // Session belonging to the offline machine shows an offline icon (not verbose "State unknown" text).
        let offlineSession = app.buttons["session-Add a welcome page"]
        XCTAssertTrue(offlineSession.waitForExistence(timeout: 5), "session on offline machine shown")
        XCTAssertFalse(offlineSession.label.contains("State unknown"), "offline session row must not render 'State unknown' text")
        XCTAssertEqual(offlineSession.value as? String, "Offline", "offline session row exposes Offline accessibility value")

        attach(XCUIScreen.main.screenshot(), name: "sessions-hub-env-order-and-offline-icon")

        let heavyBanner = app.descendants(matching: .any)["unreachable"].firstMatch
        let contextualBanner = app.buttons["hub-machine-offline-banner"]
        XCTAssertFalse(heavyBanner.exists, "heavy UnreachableNotice must not appear on All filter")
        XCTAssertFalse(contextualBanner.exists, "contextual offline banner stays hidden on All filter")

        // Selecting an online environment keeps the top clean.
        macPill.tap()
        XCTAssertFalse(heavyBanner.exists, "heavy UnreachableNotice must not appear on online environment filter")
        XCTAssertFalse(contextualBanner.exists, "contextual offline banner stays hidden on online environment filter")

        // Selecting the offline environment reveals the contextual glass notice banner.
        linuxPill.tap()
        XCTAssertTrue(contextualBanner.waitForExistence(timeout: 5), "contextual offline banner appears when offline pill is selected")
        XCTAssertFalse(heavyBanner.exists, "heavy UnreachableNotice remains absent")

        // Tapping the contextual banner opens Connection Diagnostics for that offline environment.
        contextualBanner.tap()
        XCTAssertTrue(app.navigationBars["Connection Diagnostics"].waitForExistence(timeout: 5),
                      "tapping contextual offline banner opens Connection Diagnostics")
        let done = app.buttons["Done"].firstMatch
        if done.waitForExistence(timeout: 3) { done.tap() } else { app.swipeDown() }

        // Returning to All hides the contextual banner again.
        XCTAssertTrue(allPill.waitForExistence(timeout: 5))
        allPill.tap()
        XCTAssertTrue(contextualBanner.waitForNonExistence(timeout: 5), "contextual offline banner hides when returning to All")
    }

    func testOverviewHidesTaskSpinnerAndKeepsConnectionNotice() {
        launchDemo(["-DemoSidebarActivity", "YES"])
        openDrawer()
        let overview = app.buttons["overview-place"]
        XCTAssertTrue(overview.waitForExistence(timeout: 10))
        XCTAssertTrue(overview.label.contains("1 working"), "the demo task is running")

        let screenshot = XCUIScreen.main.screenshot()
        attach(screenshot, name: "sidebar-overview-running")
        // The trailing region has the orange attention dot. Any neutral contrast here is the task spinner.
        let trailing = CGRect(x: overview.frame.maxX - 48, y: overview.frame.midY - 10, width: 37, height: 20)
        let stats = contrastStats(in: screenshot.image, rectInPoints: trailing, ignoringOrange: true)
        XCTAssertLessThan(stats.range, 0.08, "task spinner next to Overview (neutral luminance range: \(stats.range))")

        overview.tap()
        let syncLine = app.descendants(matching: .any)["sync-line"].firstMatch
        XCTAssertTrue(syncLine.waitForExistence(timeout: 10))
        XCTAssertTrue(syncLine.label.contains("Connecting to Hermesh") || syncLine.label.contains("Can’t reach Hermesh"))
        attach(XCUIScreen.main.screenshot(), name: "overview-connection-notice")
    }

    /// A running coding session has no UIKit spinner and no leading provider logo/orbit: its title shimmers left-to-right
    /// and a brand-blue three-dot wave animates at its trailing end.
    func testRunningSessionShimmersWithoutSpinner() {
        launchDemo(["-DemoSidebarActivity", "YES"])
        openDrawer()
        let row = app.buttons["session-Running sidebar task"]
        XCTAssertTrue(row.waitForExistence(timeout: 10), "the running demo session in the menu")
        usleep(400_000)
        let menuShot = XCUIScreen.main.screenshot()
        usleep(380_000)
        let menuShot2 = XCUIScreen.main.screenshot()
        attach(menuShot, name: "sidebar-running-row")
        // Leading region: coding sessions omit the provider logo and squircle orbit.
        let leading = CGRect(x: row.frame.minX + 20, y: row.frame.midY - 15, width: 32, height: 30)
        let leadingBlue = blueOrbitStats(first: menuShot.image, second: menuShot2.image, rectInPoints: leading)
        XCTAssertEqual(leadingBlue.bluePixels, 0, "coding session must not show a leading blue squircle orbit (got \(leadingBlue.bluePixels))")
        // Trailing end: brand-blue 3-dot wave is visible and animates over time, with no UIActivityIndicatorView.
        let trailing = CGRect(x: row.frame.maxX - 50, y: row.frame.midY - 12, width: 34, height: 24)
        let wave = blueOrbitStats(first: menuShot.image, second: menuShot2.image, rectInPoints: trailing)
        XCTAssertGreaterThan(wave.bluePixels, 6, "expected brand-blue 3-dot wave pixels at running row's trailing end (got \(wave.bluePixels))")
        XCTAssertGreaterThan(wave.changedPixels, 4, "expected trailing 3-dot wave to animate over time (got \(wave.changedPixels))")
        XCTAssertTrue(app.activityIndicators.allElementsBoundByIndex.filter { abs($0.frame.midY - row.frame.midY) < 22 }.isEmpty,
                      "an activity indicator on the running row")

        row.tap()
        let steps = app.buttons.matching(NSPredicate(format: "label CONTAINS %@", "Ran 1 command")).firstMatch
        XCTAssertTrue(steps.waitForExistence(timeout: 10), "the running tool group")
        attach(XCUIScreen.main.screenshot(), name: "session-running-steps")
        XCTAssertTrue(app.activityIndicators.allElementsBoundByIndex.filter { abs($0.frame.midY - steps.frame.midY) < 22 }.isEmpty,
                      "an activity indicator on the running tool group")
        steps.tap()
        let step = app.buttons.matching(NSPredicate(format: "label CONTAINS %@", "npm test")).firstMatch
        XCTAssertTrue(step.waitForExistence(timeout: 10), "the running step in the opened group")
        attach(XCUIScreen.main.screenshot(), name: "session-running-step-open")
        XCTAssertTrue(app.activityIndicators.allElementsBoundByIndex.filter { abs($0.frame.midY - step.frame.midY) < 22 }.isEmpty,
                      "an activity indicator on the running step")
    }

    func testProjectGroupingTruncatesToFiveAndResetsOnCollapse() {
        launchDemo(["-DemoMultiProject", "YES"])
        openDrawer()

        let viewOptions = app.buttons["view-options"]
        XCTAssertTrue(viewOptions.waitForExistence(timeout: 10), "view-options button")
        viewOptions.tap()
        let groupMenu = app.buttons.matching(NSPredicate(format: "label CONTAINS %@", "Group")).firstMatch
        XCTAssertTrue(groupMenu.waitForExistence(timeout: 5), "Group submenu")
        groupMenu.tap()
        let byProject = app.buttons["By Project"]
        XCTAssertTrue(byProject.waitForExistence(timeout: 5), "By Project option")
        byProject.tap()

        // Both projects stay visible at once because alpha folds to 5 rows + "Show more (3)".
        let alphaHeader = app.buttons["group-alpha"]
        let helloHeader = app.buttons["group-hello-world"]
        XCTAssertTrue(alphaHeader.waitForExistence(timeout: 5), "alpha group header")
        XCTAssertTrue(helloHeader.waitForExistence(timeout: 5), "hello-world group header")
        XCTAssertTrue(helloHeader.isHittable, "second project header stays visible on the first screen")

        XCTAssertTrue(app.buttons["session-Alpha Task 1"].exists)
        XCTAssertTrue(app.buttons["session-Alpha Task 5"].exists)
        XCTAssertFalse(app.buttons["session-Alpha Task 6"].exists, "6th idle task folded behind Show more")

        let showMore = app.buttons["show-more-alpha"]
        XCTAssertTrue(showMore.waitForExistence(timeout: 5), "Show more button for alpha")
        XCTAssertEqual(showMore.label, "Show more (3)")
        let alphaShot = XCUIScreen.main.screenshot()
        attach(alphaShot, name: "sidebar-by-project-show-more")
        let alphaTask1 = app.buttons["session-Alpha Task 1"]
        let alphaInkX = firstInkX(in: alphaShot.image, rectInPoints: CGRect(x: alphaTask1.frame.minX + 14, y: alphaTask1.frame.minY + 6, width: 60, height: max(12, alphaTask1.frame.height - 12)))
        let moreInkX = firstInkX(in: alphaShot.image, rectInPoints: CGRect(x: showMore.frame.minX + 14, y: showMore.frame.minY + 4, width: 60, height: max(12, showMore.frame.height - 8)))
        if let ax = alphaInkX, let mx = moreInkX {
            XCTAssertEqual(mx, ax, accuracy: 2.0, "Show more label aligns flush with coding session titles (more=\(mx), row=\(ax))")
        }

        // Tapping Show more reveals the remaining 3 tasks and removes the button.
        showMore.tap()
        XCTAssertTrue(app.buttons["session-Alpha Task 6"].waitForExistence(timeout: 5))
        XCTAssertTrue(app.buttons["session-Alpha Task 8"].exists)
        XCTAssertFalse(showMore.exists)

        // Collapsing and reopening the group resets it back to the compact 5-row view.
        alphaHeader.tap()
        XCTAssertTrue(app.buttons["session-Alpha Task 1"].waitForNonExistence(timeout: 5))
        alphaHeader.tap()
        XCTAssertTrue(app.buttons["session-Alpha Task 5"].waitForExistence(timeout: 5))
        XCTAssertFalse(app.buttons["session-Alpha Task 6"].exists, "collapsing resets expanded state back to 5")
        XCTAssertTrue(showMore.waitForExistence(timeout: 5))

        // Restore default By Status grouping so persisted view preferences don't bleed into later tests.
        viewOptions.tap()
        XCTAssertTrue(groupMenu.waitForExistence(timeout: 5))
        groupMenu.tap()
        let byStatus = app.buttons["By Status"]
        XCTAssertTrue(byStatus.waitForExistence(timeout: 5))
        byStatus.tap()
    }

    func testGroupHeaderQuickNewSessionAcrossGroupings() {
        launchDemo(["-DemoSessions", "2", "-DemoMultiProject", "YES"])
        openDrawer()

        let viewOptions = app.buttons["view-options"]
        XCTAssertTrue(viewOptions.waitForExistence(timeout: 10), "view-options button")

        func switchGrouping(_ label: String) {
            if !viewOptions.isHittable { openDrawer() }
            viewOptions.tap()
            let groupMenu = app.buttons.matching(NSPredicate(format: "label CONTAINS %@", "Group")).firstMatch
            XCTAssertTrue(groupMenu.waitForExistence(timeout: 5), "Group submenu")
            groupMenu.tap()
            let option = app.buttons[label]
            XCTAssertTrue(option.waitForExistence(timeout: 5), "\(label) option")
            option.tap()
        }

        // 1. By Status & By Date have no group header ＋ buttons.
        switchGrouping("By Status")
        XCTAssertEqual(app.buttons.matching(NSPredicate(format: "identifier BEGINSWITH 'new-in-'")).count, 0)
        switchGrouping("By Date")
        XCTAssertEqual(app.buttons.matching(NSPredicate(format: "identifier BEGINSWITH 'new-in-'")).count, 0)

        // 2. By Project: tapping ＋ on alpha selects Mac mini + alpha.
        switchGrouping("By Project")
        let newInAlpha = app.buttons["new-in-alpha"]
        XCTAssertTrue(newInAlpha.waitForExistence(timeout: 5), "alpha ＋ button")
        XCTAssertEqual(newInAlpha.label, "New Session in alpha")
        newInAlpha.tap()
        let machineChip = app.descendants(matching: .any)["thread-machine"].firstMatch
        let projectChip = app.descendants(matching: .any)
            .matching(NSPredicate(format: "identifier == 'thread-project' OR identifier == 'project-scratch'")).firstMatch
        XCTAssertTrue(machineChip.waitForExistence(timeout: 10), "thread-machine chip")
        XCTAssertTrue(projectChip.waitForExistence(timeout: 10), "project chip")
        XCTAssertTrue(machineChip.label.contains("Mac mini"), machineChip.label)
        XCTAssertTrue(projectChip.label.contains("alpha"), projectChip.label)

        // 3. By Machine: tapping ＋ on Linux Studio selects Linux Studio + hello-world; re-tapping after switching to Her resets back.
        openDrawer()
        switchGrouping("By Machine")
        let newOnLinux = app.buttons["new-in-demo-linux"]
        XCTAssertTrue(newOnLinux.waitForExistence(timeout: 5), "Linux Studio ＋ button")
        XCTAssertEqual(newOnLinux.label, "New Session on Linux Studio")
        newOnLinux.tap()
        XCTAssertTrue(machineChip.waitForExistence(timeout: 10), "thread-machine chip")
        XCTAssertTrue(machineChip.label.contains("Linux Studio"), machineChip.label)
        XCTAssertTrue(projectChip.label.contains("hello-world"), projectChip.label)

        // Manually switch role to Her on New Session, then tap the same Linux Studio ＋ again -> snaps back to Agent on Linux Studio.
        let herRole = app.buttons["presence-her"]
        let agentRole = app.buttons["presence-agent"]
        XCTAssertTrue(herRole.waitForExistence(timeout: 5), "presence-her button")
        herRole.tap()
        let herSelected = expectation(for: NSPredicate(format: "isSelected == true"), evaluatedWith: herRole)
        XCTAssertEqual(XCTWaiter.wait(for: [herSelected], timeout: 5), .completed)
        openDrawer()
        XCTAssertTrue(newOnLinux.waitForExistence(timeout: 5))
        newOnLinux.tap()
        let agentSelected = expectation(for: NSPredicate(format: "isSelected == true"), evaluatedWith: agentRole)
        let resetMachine = expectation(for: NSPredicate(format: "label CONTAINS %@", "Linux Studio"), evaluatedWith: machineChip)
        XCTAssertEqual(XCTWaiter.wait(for: [agentSelected, resetMachine], timeout: 5), .completed)
        XCTAssertTrue(projectChip.label.contains("hello-world"), projectChip.label)

        // 4. By Agent: tapping ＋ on Codex pre-selects Codex (even though Claude is first); sending creates a Codex session.
        openDrawer()
        switchGrouping("By Agent")
        let newWithCodex = app.buttons["new-in-codex"]
        XCTAssertTrue(newWithCodex.waitForExistence(timeout: 5), "Codex ＋ button")
        XCTAssertEqual(newWithCodex.label, "New Session with Codex")
        newWithCodex.tap()
        let composer = app.descendants(matching: .any)["thread-composer"].firstMatch
        XCTAssertTrue(composer.waitForExistence(timeout: 10), "composer")
        composer.tap()
        composer.typeText("Codex quick start task")
        let send = app.buttons["thread-send"]
        XCTAssertTrue(send.waitForExistence(timeout: 5), "send button")
        send.tap()
        XCTAssertTrue(app.buttons["session-info"].waitForExistence(timeout: 10), "started session page")

        // Verify the started session appears under Codex (stays visible even when Claude Code's group is collapsed).
        openDrawer()
        let claudeGroup = app.buttons["group-Claude Code"]
        XCTAssertTrue(claudeGroup.waitForExistence(timeout: 5), "Claude Code group header")
        claudeGroup.tap()
        XCTAssertTrue(app.buttons["session-Codex quick start task"].waitForExistence(timeout: 10), "listed under Codex")
        claudeGroup.tap()

        // Restore default By Status grouping.
        switchGrouping("By Status")
    }

    /// Verifies Plan B visual parity across both the sliding sidebar (`DrawerView`) and standalone `SessionsHubView`
    /// in dark and light mode: Her conversations keep Her's leading avatar (without a blue orbit), coding sessions
    /// omit provider logos and start flush with group headings and `Show more`, running rows animate the trailing
    /// brand-blue 3-dot wave, and collapsing `In Progress` surfaces the 3-dot wave on the group header.
    func testHerOnlyAvatarWaveDotsAndFlushAlignmentAcrossDrawerAndHub() {
        launchDemo(["-HermeshTestDuoTabs", "YES", "-DemoHerOnlySidebar", "YES"])
        let tabBar = app.tabBars.firstMatch
        XCTAssertTrue(tabBar.waitForExistence(timeout: 10))

        // 1. Standalone SessionsHubView (`</>` tab, 2-line metadata rows by default).
        tabBar.buttons["sessions-place"].tap()
        let hub = app.descendants(matching: .any)["sessions-hub"].firstMatch
        XCTAssertTrue(hub.waitForExistence(timeout: 10), "SessionsHubView opened")

        let herRunning = hub.buttons["session-Coordinating release rollout"]
        let codingRunning = hub.buttons["session-Refactor mobile session hierarchy"]
        let inProgressGroup = hub.buttons["group-In Progress"]
        XCTAssertTrue(herRunning.waitForExistence(timeout: 10), "running Her conversation in SessionsHubView")
        XCTAssertTrue(codingRunning.waitForExistence(timeout: 10), "running coding session in SessionsHubView")
        XCTAssertTrue(inProgressGroup.exists, "In Progress group header in SessionsHubView")

        usleep(400_000)
        let hubShot1 = XCUIScreen.main.screenshot()
        usleep(380_000)
        let hubShot2 = XCUIScreen.main.screenshot()
        attach(hubShot1, name: "plan-b-sessions-hub-open")

        // Pixel-level flush left alignment between the `In Progress` group heading and coding session title (~26pt).
        let groupInkX = firstInkX(in: hubShot1.image, rectInPoints: CGRect(x: inProgressGroup.frame.minX + 14, y: inProgressGroup.frame.minY + 4, width: 60, height: max(12, inProgressGroup.frame.height - 6)))
        let codingInkX = firstInkX(in: hubShot1.image, rectInPoints: CGRect(x: codingRunning.frame.minX + 14, y: codingRunning.frame.minY + 4, width: 60, height: 26))
        XCTAssertNotNil(groupInkX, "expected visible ink for In Progress group header")
        XCTAssertNotNil(codingInkX, "expected visible ink for coding session title")
        if let gx = groupInkX, let cx = codingInkX {
            XCTAssertEqual(cx, gx, accuracy: 2.0, "coding session title starts flush with group header (coding=\(cx), group=\(gx))")
        }

        // Running Her row renders Her's static periwinkle cat avatar with NO rotating orbit, and animates trailing 3-dot wave.
        let herLead = CGRect(x: herRunning.frame.minX + 20, y: herRunning.frame.minY + 4, width: 28, height: 28)
        let herLeadBlue = blueOrbitStats(first: hubShot1.image, second: hubShot2.image, rectInPoints: herLead)
        XCTAssertGreaterThan(herLeadBlue.bluePixels, 100, "Her cat avatar must be visibly rendered in leading slot (got \(herLeadBlue.bluePixels))")
        XCTAssertEqual(herLeadBlue.changedPixels, 0, "Her avatar must stay static without a rotating squircle orbit (got \(herLeadBlue.changedPixels))")

        let herTrail = CGRect(x: herRunning.frame.maxX - 50, y: herRunning.frame.minY + 4, width: 34, height: 28)
        let herWave = blueOrbitStats(first: hubShot1.image, second: hubShot2.image, rectInPoints: herTrail)
        XCTAssertGreaterThan(herWave.bluePixels, 6, "running Her row shows trailing 3-dot wave on SessionsHubView")
        XCTAssertGreaterThan(herWave.changedPixels, 4, "running Her row trailing 3-dot wave animates on SessionsHubView")

        // Collapsing `In Progress` keeps the running 3-dot wave visible at the collapsed group header's trailing end.
        inProgressGroup.tap()
        XCTAssertTrue(codingRunning.waitForNonExistence(timeout: 5), "In Progress rows folded")
        usleep(350_000)
        let collapsedShot1 = XCUIScreen.main.screenshot()
        usleep(380_000)
        let collapsedShot2 = XCUIScreen.main.screenshot()
        attach(collapsedShot1, name: "plan-b-sessions-hub-collapsed-running-group")
        let groupTrail = CGRect(x: inProgressGroup.frame.maxX - 52, y: inProgressGroup.frame.minY, width: 36, height: inProgressGroup.frame.height)
        let groupWave = blueOrbitStats(first: collapsedShot1.image, second: collapsedShot2.image, rectInPoints: groupTrail)
        XCTAssertGreaterThan(groupWave.bluePixels, 4, "collapsed In Progress header shows trailing 3-dot wave (got \(groupWave.bluePixels))")
        XCTAssertGreaterThan(groupWave.changedPixels, 3, "collapsed In Progress header 3-dot wave animates (got \(groupWave.changedPixels))")

        // Re-expand `In Progress` and check `Show more` + nested Her tree in DrawerView as well.
        inProgressGroup.tap()
        XCTAssertTrue(codingRunning.waitForExistence(timeout: 5))

        openDrawer()
        let drawer = app.descendants(matching: .any)["drawer"].firstMatch
        XCTAssertTrue(drawer.waitForExistence(timeout: 10))
        let drawerHerPinned = drawer.buttons["session-Weekly sprint plan with Her"]
        let drawerCodingRunning = drawer.buttons["session-Refactor mobile session hierarchy"]
        XCTAssertTrue(drawerHerPinned.waitForExistence(timeout: 5))
        XCTAssertTrue(drawerCodingRunning.waitForExistence(timeout: 5))
        usleep(350_000)
        attach(XCUIScreen.main.screenshot(), name: "plan-b-drawer-dark")

        // Scroll down in drawer to verify nested Her tree children + `show-more-kids` flush pixel alignment.
        let showMoreKids = drawer.buttons["show-more-kids-demo-her-tree"]
        for _ in 0..<5 where !showMoreKids.exists || !showMoreKids.isHittable {
            let start = drawer.coordinate(withNormalizedOffset: CGVector(dx: 0.6, dy: 0.75))
            let end = drawer.coordinate(withNormalizedOffset: CGVector(dx: 0.6, dy: 0.25))
            start.press(forDuration: 0.05, thenDragTo: end, withVelocity: .default, thenHoldForDuration: 0)
            usleep(300_000)
        }
        XCTAssertTrue(showMoreKids.waitForExistence(timeout: 5), "nested Show more button under Her tree")
        let tree = drawer.descendants(matching: .any).matching(NSPredicate(format: "identifier BEGINSWITH 'tree-'")).firstMatch
        XCTAssertTrue(tree.exists, "nested Her tree row")
        let twist = tree.buttons.matching(NSPredicate(format: "identifier BEGINSWITH 'twist-'")).firstMatch
        XCTAssertTrue(twist.exists, "nested Her tree chevron")
        XCTAssertGreaterThan(twist.frame.midX, tree.frame.midX, "tree expand chevron sits on the trailing right side")
        let childRow = drawer.buttons["session-Subtask check 1"]
        XCTAssertTrue(childRow.exists)
        usleep(300_000)
        let drawerBottomShot = XCUIScreen.main.screenshot()
        attach(drawerBottomShot, name: "plan-b-drawer-tree-and-show-more")
        // Verify tapping the trailing right chevron collapses and re-expands children without opening the session.
        twist.tap()
        XCTAssertTrue(childRow.waitForNonExistence(timeout: 5), "tapping trailing chevron collapses children")
        twist.tap()
        XCTAssertTrue(childRow.waitForExistence(timeout: 5), "tapping trailing chevron re-expands children")
        // Skip past the 1.5pt vertical tree guide line at ~28pt by scanning from +36pt onward.
        let childInkX = firstInkX(in: drawerBottomShot.image, rectInPoints: CGRect(x: childRow.frame.minX + 36, y: childRow.frame.minY + 4, width: 60, height: max(12, childRow.frame.height - 8)))
        let moreKidsInkX = firstInkX(in: drawerBottomShot.image, rectInPoints: CGRect(x: showMoreKids.frame.minX + 36, y: showMoreKids.frame.minY + 4, width: 60, height: max(12, showMoreKids.frame.height - 8)))
        XCTAssertNotNil(childInkX, "expected visible ink for nested child coding row")
        XCTAssertNotNil(moreKidsInkX, "expected visible ink for nested Show more row")
        if let cx = childInkX, let kx = moreKidsInkX {
            XCTAssertEqual(kx, cx, accuracy: 2.0, "nested Show more label aligns flush with child coding titles (moreKids=\(kx), child=\(cx))")
        }
    }

    /// Verifies that nested Her tree rows place their expand/collapse chevron on the trailing right side in both
    /// single-line `DrawerView` and two-line metadata `SessionsHubView`, and that tapping it toggles children
    /// without opening the session.
    func testHerTreeTrailingChevronCollapseAndAlignment() {
        launchDemo(["-HermeshTestDuoTabs", "YES", "-DemoHerOnlySidebar", "YES"])
        let tabBar = app.tabBars.firstMatch
        XCTAssertTrue(tabBar.waitForExistence(timeout: 10))

        // 1. Metadata mode in SessionsHubView (`</>` tab)
        tabBar.buttons["sessions-place"].tap()
        let hub = app.descendants(matching: .any)["sessions-hub"].firstMatch
        XCTAssertTrue(hub.waitForExistence(timeout: 10), "SessionsHubView opened")
        let hubTree = hub.descendants(matching: .any).matching(NSPredicate(format: "identifier BEGINSWITH 'tree-'")).firstMatch
        for _ in 0..<4 where !hubTree.exists || !hubTree.isHittable {
            let start = hub.coordinate(withNormalizedOffset: CGVector(dx: 0.5, dy: 0.72))
            let end = hub.coordinate(withNormalizedOffset: CGVector(dx: 0.5, dy: 0.28))
            start.press(forDuration: 0.05, thenDragTo: end, withVelocity: .default, thenHoldForDuration: 0)
            usleep(250_000)
        }
        XCTAssertTrue(hubTree.waitForExistence(timeout: 5), "Her tree row in SessionsHubView")
        let hubTwist = hubTree.buttons.matching(NSPredicate(format: "identifier BEGINSWITH 'twist-'")).firstMatch
        XCTAssertTrue(hubTwist.waitForExistence(timeout: 5), "Her tree chevron in SessionsHubView")
        XCTAssertGreaterThan(hubTwist.frame.midX, hubTree.frame.midX, "metadata-mode chevron sits on trailing right")
        let hubChild = hub.buttons["session-Subtask check 1"]
        XCTAssertTrue(hubChild.waitForExistence(timeout: 5), "child visible before collapsing in SessionsHubView")
        usleep(250_000)
        attach(XCUIScreen.main.screenshot(), name: "ios-tree-hub-metadata-open")

        hubTwist.tap()
        XCTAssertTrue(hubChild.waitForNonExistence(timeout: 5), "tapping trailing chevron collapses children in metadata mode")
        usleep(250_000)
        attach(XCUIScreen.main.screenshot(), name: "ios-tree-hub-metadata-collapsed")
        hubTwist.tap()
        XCTAssertTrue(hubChild.waitForExistence(timeout: 5), "tapping trailing chevron re-expands children in metadata mode")

        // 2. Single-line mode in DrawerView
        openDrawer()
        let drawer = app.descendants(matching: .any)["drawer"].firstMatch
        XCTAssertTrue(drawer.waitForExistence(timeout: 10))
        let drawerTree = drawer.descendants(matching: .any).matching(NSPredicate(format: "identifier BEGINSWITH 'tree-'")).firstMatch
        for _ in 0..<5 where !drawerTree.exists || !drawerTree.isHittable {
            let start = drawer.coordinate(withNormalizedOffset: CGVector(dx: 0.5, dy: 0.75))
            let end = drawer.coordinate(withNormalizedOffset: CGVector(dx: 0.5, dy: 0.25))
            start.press(forDuration: 0.05, thenDragTo: end, withVelocity: .default, thenHoldForDuration: 0)
            usleep(250_000)
        }
        XCTAssertTrue(drawerTree.waitForExistence(timeout: 5), "Her tree row in DrawerView")
        let drawerTwist = drawerTree.buttons.matching(NSPredicate(format: "identifier BEGINSWITH 'twist-'")).firstMatch
        XCTAssertTrue(drawerTwist.waitForExistence(timeout: 5), "Her tree chevron in DrawerView")
        XCTAssertGreaterThan(drawerTwist.frame.midX, drawerTree.frame.midX, "drawer chevron sits on trailing right")
        let drawerChild = drawer.buttons["session-Subtask check 1"]
        XCTAssertTrue(drawerChild.waitForExistence(timeout: 5), "child visible in DrawerView")
        usleep(250_000)
        attach(XCUIScreen.main.screenshot(), name: "ios-tree-drawer-open")

        drawerTwist.tap()
        XCTAssertTrue(drawerChild.waitForNonExistence(timeout: 5), "tapping trailing chevron collapses children in DrawerView")
        usleep(250_000)
        attach(XCUIScreen.main.screenshot(), name: "ios-tree-drawer-collapsed")
        drawerTwist.tap()
        XCTAssertTrue(drawerChild.waitForExistence(timeout: 5), "tapping trailing chevron re-expands children in DrawerView")
    }

    func testGitStatusMarksAndLongPressPreviewCard() {
        launchDemo(["-DemoGitStatus", "YES"])
        openDrawer()

        let pushedRow = app.buttons["session-Git Pushed Task"]
        let mergedRow = app.buttons["session-Git Merged Task"]
        let unpushedRow = app.buttons["session-Git Unpushed Task"]
        let dirtyTitle = "Git Dirty Task — Refactor sidebar delivery perception and long-press status card"
        let dirtyRow = app.buttons["session-\(dirtyTitle)"]
        let cleanRow = app.buttons["session-Git Clean Task"]

        for row in [pushedRow, mergedRow, unpushedRow, dirtyRow, cleanRow] {
            XCTAssertTrue(row.waitForExistence(timeout: 10), "expected \(row.identifier) in sidebar")
        }

        // Delivered-only sidebar marks: only pushed & merged expose row status marks; unpushed/dirty/clean stay unmarked.
        XCTAssertEqual(pushedRow.value as? String, "Pushed")
        XCTAssertEqual(mergedRow.value as? String, "Merged")
        XCTAssertEqual((unpushedRow.value as? String) ?? "", "")
        XCTAssertEqual((dirtyRow.value as? String) ?? "", "")
        XCTAssertEqual((cleanRow.value as? String) ?? "", "")
        attach(XCUIScreen.main.screenshot(), name: "sidebar-git-marks")

        // Long-press a pushed session: read-only Git preview platter + native context menu actions appear, with zero buttons inside the preview card.
        pushedRow.press(forDuration: 0.85)
        let preview = app.otherElements["Preview"].firstMatch
        XCTAssertTrue(preview.waitForExistence(timeout: 5), "long-press Git status preview card")
        for expected in [
            "Git Pushed Task",
            "Committed & pushed",
            "+42",
            "−8",
            "hermesh/pushed",
            "origin/hermesh/pushed",
            "7b2e91f",
            "feat(sidebar): sync pushed git mark",
            "Synced to remote branch origin/hermesh/pushed",
        ] {
            XCTAssertTrue(
                preview.descendants(matching: .any).matching(NSPredicate(format: "label == %@", expected)).firstMatch.exists,
                "expected '\(expected)' inside preview platter"
            )
        }
        XCTAssertEqual(preview.buttons.count, 0, "preview card must remain strictly read-only without action buttons")
        XCTAssertTrue(app.buttons["Rename"].waitForExistence(timeout: 5), "native context menu actions remain below preview")
        attach(XCUIScreen.main.screenshot(), name: "sidebar-git-preview-pushed")

        // Dismiss context menu by tapping outside near top-right.
        app.coordinate(withNormalizedOffset: CGVector(dx: 0.92, dy: 0.12)).tap()
        XCTAssertTrue(app.buttons["Rename"].waitForNonExistence(timeout: 5))

        // Long-press a dirty session with a long truncated row title: preview shows full multi-line title + uncommitted file status.
        dirtyRow.press(forDuration: 0.85)
        XCTAssertTrue(preview.waitForExistence(timeout: 5), "long-press preview for dirty session")
        XCTAssertTrue(
            preview.descendants(matching: .any).matching(NSPredicate(format: "label == %@", "3 uncommitted files")).firstMatch.exists,
            "expected uncommitted files label in preview"
        )
        let fullTitle = preview.descendants(matching: .any).matching(NSPredicate(format: "label == %@", dirtyTitle)).firstMatch
        XCTAssertTrue(fullTitle.exists, "expected full untruncated title in preview")
        XCTAssertGreaterThan(fullTitle.frame.height, 26, "long title wraps across multiple lines in preview card")
        attach(XCUIScreen.main.screenshot(), name: "sidebar-git-preview-dirty")
        app.coordinate(withNormalizedOffset: CGVector(dx: 0.92, dy: 0.12)).tap()
        XCTAssertTrue(app.buttons["Rename"].waitForNonExistence(timeout: 5))

        // Also check light mode sidebar marks + merged preview card.
        setAppearance("light")
        attach(XCUIScreen.main.screenshot(), name: "sidebar-git-marks-light")
        mergedRow.press(forDuration: 0.85)
        XCTAssertTrue(preview.waitForExistence(timeout: 5), "long-press preview for merged session in light mode")
        XCTAssertTrue(
            preview.descendants(matching: .any).matching(NSPredicate(format: "label == %@", "Merged into main")).firstMatch.exists,
            "expected Merged into main in preview"
        )
        attach(XCUIScreen.main.screenshot(), name: "sidebar-git-preview-merged-light")
        app.coordinate(withNormalizedOffset: CGVector(dx: 0.92, dy: 0.12)).tap()
    }

    func testLongPressPreviewRefreshesOpenPRToMergedLive() {
        launchDemo(["-DemoGitStatus", "YES", "-DemoGitRemoteMerge", "YES"])
        openDrawer()

        let prRow = app.buttons["session-PR 113 Session"]
        XCTAssertTrue(prRow.waitForExistence(timeout: 10), "expected PR 113 Session at top despite 25 older sessions")
        XCTAssertEqual(prRow.value as? String, "Pushed")

        // Long-pressing triggers P0 `inspect` with `syncRemote: true`, flipping the open preview card live to Merged.
        prRow.press(forDuration: 0.85)
        let preview = app.otherElements["Preview"].firstMatch
        XCTAssertTrue(preview.waitForExistence(timeout: 5), "long-press Git status preview card")

        let mergedHeadline = preview.descendants(matching: .any)
            .matching(NSPredicate(format: "label == %@", "PR #113 · Merged into main"))
            .firstMatch
        XCTAssertTrue(mergedHeadline.waitForExistence(timeout: 5), "expected preview card to live-refresh to PR #113 · Merged into main")
        let mergedHint = preview.descendants(matching: .any)
            .matching(NSPredicate(format: "label == %@", "Changes are already in main"))
            .firstMatch
        XCTAssertTrue(mergedHint.exists, "expected merged hint in refreshed preview card")

        app.coordinate(withNormalizedOffset: CGVector(dx: 0.92, dy: 0.12)).tap()
        XCTAssertTrue(app.buttons["Rename"].waitForNonExistence(timeout: 5))
        XCTAssertEqual(prRow.value as? String, "Merged", "sidebar row glyph must also update to Merged")
    }

    /// Keyboard dismissal across compact drawer (standard iPhone) and cover (iPhone Duo closed):
    /// opening the sidebar by button or swipe, opening Session Info, and sending a message all dismiss the keyboard.
    func testKeyboardDismissesOnSidebarAndSend() {
        launchDemo(["-DemoSessions", "6"])
        let keyboard = app.keyboards.firstMatch

        // 1. Her conversation: menu button, horizontal swipe to open sidebar, and Send all dismiss the keyboard.
        let herComposer = app.descendants(matching: .any)["her-composer"].firstMatch
        XCTAssertTrue(herComposer.waitForExistence(timeout: 15), "Her composer")
        herComposer.tap()
        XCTAssertTrue(keyboard.waitForExistence(timeout: 5), "keyboard up in Her")
        openDrawer()
        XCTAssertTrue(keyboard.waitForNonExistence(timeout: 5), "menu button dismisses Her keyboard")
        closeDrawer()

        herComposer.tap()
        XCTAssertTrue(keyboard.waitForExistence(timeout: 5), "keyboard up in Her before swipe")
        swipeOpenDrawer()
        XCTAssertTrue(keyboard.waitForNonExistence(timeout: 5), "swiping sidebar open dismisses Her keyboard")

        // 2. Session page: menu button, swipe to open sidebar, Session Info sheet, and Send all dismiss the keyboard.
        let sessionRow = app.buttons["session-Sidebar Task 1"]
        XCTAssertTrue(sessionRow.waitForExistence(timeout: 10), "session row in drawer")
        sessionRow.tap()

        let composer = app.descendants(matching: .any)["thread-composer"].firstMatch
        XCTAssertTrue(composer.waitForExistence(timeout: 10), "session composer")
        composer.tap()
        XCTAssertTrue(keyboard.waitForExistence(timeout: 5), "keyboard up in session")
        openDrawer()
        XCTAssertTrue(keyboard.waitForNonExistence(timeout: 5), "menu button dismisses session keyboard")
        closeDrawer()

        composer.tap()
        XCTAssertTrue(keyboard.waitForExistence(timeout: 5), "keyboard up before swipe")
        swipeOpenDrawer()
        XCTAssertTrue(keyboard.waitForNonExistence(timeout: 5), "swiping sidebar open dismisses session keyboard")
        closeDrawer()

        composer.tap()
        XCTAssertTrue(keyboard.waitForExistence(timeout: 5), "keyboard up before Session Info")
        app.buttons["session-info"].tap()
        XCTAssertTrue(keyboard.waitForNonExistence(timeout: 5), "opening Session Info sheet dismisses keyboard")
        app.buttons["close"].tap()
        XCTAssertTrue(composer.waitForExistence(timeout: 5))
        XCTAssertFalse(keyboard.exists, "closing Session Info does not re-open keyboard")

        composer.tap()
        XCTAssertTrue(keyboard.waitForExistence(timeout: 5), "keyboard up before send")
        composer.typeText("Dismiss on send check")
        app.buttons["thread-send"].tap()
        XCTAssertTrue(keyboard.waitForNonExistence(timeout: 5), "sending message dismisses keyboard")
    }

    private func closeDrawer() {
        let close = app.buttons["menu-close"]
        let dim = app.descendants(matching: .any)["drawer-dim"].firstMatch
        if close.exists && close.isHittable {
            close.tap()
        } else if dim.waitForExistence(timeout: 5) {
            dim.tap()
        }
        XCTAssertTrue(app.buttons["menu"].waitForExistence(timeout: 5), "page back in front")
    }

    private func swipeOpenDrawer() {
        let start = app.coordinate(withNormalizedOffset: CGVector(dx: 0.08, dy: 0.28))
        let end = app.coordinate(withNormalizedOffset: CGVector(dx: 0.88, dy: 0.28))
        start.press(forDuration: 0.05, thenDragTo: end, withVelocity: 400, thenHoldForDuration: 0.05)
        XCTAssertTrue(app.descendants(matching: .any)["drawer"].firstMatch.waitForExistence(timeout: 5), "drawer swiped open")
    }

    private func verifyLongSidebar(mode: String) {
        let drawer = app.descendants(matching: .any)["drawer"].firstMatch
        let account = app.buttons["account"]
        XCTAssertTrue(drawer.waitForExistence(timeout: 10), "drawer open (\(mode))")
        XCTAssertTrue(account.waitForExistence(timeout: 5), "account button (\(mode))")

        scrollDrawerToTop(drawer)
        usleep(400_000)

        let topShot = XCUIScreen.main.screenshot()
        attach(topShot, name: "sidebar-\(mode)-top")

        // The horizontal band directly beside the circular account button must show visible row text,
        // not a flat opaque mask matching the sidebar background.
        let sampleRect = CGRect(
            x: account.frame.maxX + 12,
            y: account.frame.minY + 10,
            width: max(20, drawer.frame.maxX - account.frame.maxX - 36),
            height: max(16, account.frame.height - 14)
        )
        let stats = contrastStats(in: topShot.image, rectInPoints: sampleRect)
        XCTAssertGreaterThan(stats.range, 0.35,
                             "row beside account button appears masked in \(mode) mode (luminance range=\(stats.range), contrastPixels=\(stats.contrastPixels))")
        XCTAssertGreaterThan(stats.contrastPixels, 200,
                             "expected visible text pixels beside account button in \(mode) mode (got \(stats.contrastPixels))")

        // Scroll to the very bottom and confirm the final session row is completely visible above the account button.
        let lastRow = app.buttons["session-Sidebar Task 24"]
        for _ in 0..<8 where !lastRow.exists || !lastRow.isHittable || lastRow.frame.maxY > account.frame.minY {
            let start = drawer.coordinate(withNormalizedOffset: CGVector(dx: 0.6, dy: 0.72))
            let end = drawer.coordinate(withNormalizedOffset: CGVector(dx: 0.6, dy: 0.2))
            start.press(forDuration: 0.05, thenDragTo: end, withVelocity: .default, thenHoldForDuration: 0)
            usleep(400_000)
        }
        usleep(400_000)
        attach(XCUIScreen.main.screenshot(), name: "sidebar-\(mode)-bottom")

        XCTAssertTrue(lastRow.exists, "final session row exists (\(mode))")
        XCTAssertTrue(lastRow.isHittable, "final session row is hittable (\(mode))")
        XCTAssertLessThan(lastRow.frame.maxY, account.frame.minY + 4,
                          "final row (maxY=\(lastRow.frame.maxY)) should scroll above account button (minY=\(account.frame.minY)) in \(mode) mode")
    }

    /// Reproduces iPhone Duo's swipe-back transition where SwiftUI clears `@Environment(\.toolbarVerticalEdge)` on
    /// non-top `NavigationStack` pages: `SessionsHubView` must keep its buttons (`menu`, `search`, `view-options`) in
    /// the system navigation bar rather than rendering inline header buttons at the top and jumping them to the side
    /// bar once the pop settles, and root vs pushed `SessionPage` must keep stable leading items across child pushes.
    func testDuoSessionsHubSwipeBackKeepsButtonsInSystemBar() {
        launchDemo(["-HermeshTestDuoTabs", "YES", "-HermeshTestPhysicalVerticalBar", "YES"])
        let tabBar = app.tabBars.firstMatch
        XCTAssertTrue(tabBar.waitForExistence(timeout: 10))

        // 1. Standalone SessionsHubView (`</>`): even with `toolbarVerticalEdge == nil`, buttons live exclusively in
        //    `UINavigationBar` (never in the inline header beside `sessions-hub-title`), and the header keeps Duo's
        //    24pt top/leading insets.
        tabBar.buttons["sessions-place"].tap()
        let hub = app.descendants(matching: .any)["sessions-hub"].firstMatch
        let hubTitle = app.staticTexts["sessions-hub-title"]
        XCTAssertTrue(hub.waitForExistence(timeout: 10))
        XCTAssertTrue(hubTitle.waitForExistence(timeout: 5))
        let navBar = app.navigationBars.firstMatch
        for id in ["menu", "search", "view-options"] {
            XCTAssertTrue(navBar.buttons[id].exists, "\(id) belongs in system navigation bar on Duo")
            XCTAssertFalse(hub.buttons[id].exists, "\(id) must never render inline at the top of SessionsHubView on Duo")
        }
        let restMinX = hubTitle.frame.minX
        let restMinY = hubTitle.frame.minY
        XCTAssertEqual(restMinX, 24, accuracy: 2.5, "SessionsHubView title sits at 24pt leading without inline GlassMenuButton")
        XCTAssertEqual(restMinY, 29.2, accuracy: 2.5, "SessionsHubView title ignores top safe area (24pt + centered in 44pt header) on physical Duo bar")

        // 2. Push a session from SessionsHubView: pushed `SessionPage` shows back (not `menu`) and `session-more` in
        //    the system navigation bar, with zero inline top-bar buttons.
        app.buttons["session-Add a welcome page"].tap()
        XCTAssertTrue(app.buttons["session-info"].waitForExistence(timeout: 10))
        XCTAssertTrue(navBar.buttons["session-more"].waitForExistence(timeout: 5))
        XCTAssertTrue(navBar.buttons["BackButton"].exists, "pushed SessionPage shows system bar back button on Duo")
        XCTAssertEqual(app.buttons.matching(identifier: "BackButton").count, 1, "only the system navigation bar BackButton exists, no duplicate inline BackButton")
        XCTAssertEqual(app.buttons.matching(identifier: "session-more").count, 1, "only the system navigation bar session-more exists")
        XCTAssertFalse(navBar.buttons["menu"].exists, "pushed SessionPage must not show root menu button")

        // 3. Cancelled partial swipe-back followed by full interactive swipe-back to SessionsHubView:
        //    no inline header buttons appear, system bar items return cleanly, and title position never jumps.
        let edgeStart = app.coordinate(withNormalizedOffset: CGVector(dx: 0.02, dy: 0.5))
        let partialEnd = app.coordinate(withNormalizedOffset: CGVector(dx: 0.22, dy: 0.5))
        edgeStart.press(forDuration: 0.05, thenDragTo: partialEnd, withVelocity: .slow, thenHoldForDuration: 0.15)
        XCTAssertTrue(app.buttons["session-info"].waitForExistence(timeout: 5), "cancelled swipe stays on SessionPage")
        XCTAssertFalse(navBar.buttons["menu"].exists, "pushed SessionPage still has no root menu button after cancelled swipe")

        let fullEnd = app.coordinate(withNormalizedOffset: CGVector(dx: 0.82, dy: 0.5))
        edgeStart.press(forDuration: 0.05, thenDragTo: fullEnd, withVelocity: .fast, thenHoldForDuration: 0)
        XCTAssertTrue(hub.waitForExistence(timeout: 10), "interactive swipe-back returns to SessionsHubView")
        for id in ["menu", "search", "view-options"] {
            XCTAssertTrue(navBar.buttons[id].exists, "\(id) remains in system navigation bar after swipe-back")
            XCTAssertFalse(hub.buttons[id].exists, "\(id) must not appear inline in SessionsHubView header")
        }
        XCTAssertEqual(hubTitle.frame.minX, restMinX, accuracy: 0.5, "title X does not jump after swipe-back")
        XCTAssertEqual(hubTitle.frame.minY, restMinY, accuracy: 0.5, "title Y does not jump after swipe-back")

        // 4. Root SessionPage (opened from sidebar drawer) -> push Project Files -> swipe back:
        //    root `menu` button returns in system bar and inline `BackButton` never appears.
        openDrawer()
        app.buttons["session-Add a welcome page"].tap()
        XCTAssertTrue(app.buttons["session-info"].waitForExistence(timeout: 10))
        XCTAssertTrue(navBar.buttons["menu"].exists, "root SessionPage shows menu button in system bar")
        navBar.buttons["session-more"].tap()
        let filesBtn = app.buttons["session-files"]
        XCTAssertTrue(filesBtn.waitForExistence(timeout: 5))
        filesBtn.tap()
        XCTAssertFalse(navBar.buttons["menu"].exists, "pushed Project Files page shows back instead of menu")
        edgeStart.press(forDuration: 0.05, thenDragTo: fullEnd, withVelocity: .fast, thenHoldForDuration: 0)
        XCTAssertTrue(app.buttons["session-info"].waitForExistence(timeout: 10), "swiped back from Project Files to root SessionPage")
        XCTAssertTrue(navBar.buttons["menu"].waitForExistence(timeout: 5), "root SessionPage keeps menu button in system bar after swipe-back")
        XCTAssertFalse(app.buttons["BackButton"].exists, "root SessionPage never renders inline BackButton")
    }

    private func openDrawer() {
        let menu = app.buttons["menu"]
        XCTAssertTrue(menu.waitForExistence(timeout: 20), "menu button")
        menu.tap()
        XCTAssertTrue(app.descendants(matching: .any)["drawer"].firstMatch.waitForExistence(timeout: 10), "drawer")
    }

    private func setAppearance(_ tag: String) {
        let account = app.buttons["account"]
        XCTAssertTrue(account.waitForExistence(timeout: 10), "account button")
        XCTAssertTrue(account.isHittable, "account button hittable")
        account.tap()
        let openSettings = app.accountSettingsItem
        XCTAssertTrue(openSettings.waitForExistence(timeout: 5), "account-settings-open in menu")
        openSettings.tap()
        // Appearance is a page of the account sheet's own.
        let page = app.descendants(matching: .any)["account-appearance"].firstMatch
        XCTAssertTrue(page.waitForExistence(timeout: 10), "account-appearance")
        page.tap()
        let option = app.buttons["appearance-\(tag)"]
        for _ in 0..<4 where !option.exists || !option.isHittable { app.swipeUp() }
        XCTAssertTrue(option.waitForExistence(timeout: 10), "appearance-\(tag)")
        option.tap()
        app.navigationBars.buttons.element(boundBy: 0).tap()
        let close = app.buttons["close"]
        XCTAssertTrue(close.waitForExistence(timeout: 10), "close account sheet")
        close.tap()
        XCTAssertTrue(account.waitForExistence(timeout: 10), "back in drawer")
    }

    private func scrollDrawerToTop(_ drawer: XCUIElement) {
        let her = app.buttons["her-place"]
        for _ in 0..<8 where !her.exists || !her.isHittable {
            let start = drawer.coordinate(withNormalizedOffset: CGVector(dx: 0.6, dy: 0.28))
            let end = drawer.coordinate(withNormalizedOffset: CGVector(dx: 0.6, dy: 0.8))
            start.press(forDuration: 0.05, thenDragTo: end, withVelocity: .default, thenHoldForDuration: 0)
            usleep(350_000)
        }
    }

    private func attach(_ screenshot: XCUIScreenshot, name: String) {
        let a = XCTAttachment(screenshot: screenshot)
        a.name = name
        a.lifetime = .keepAlways
        add(a)
        if let dir = ProcessInfo.processInfo.environment["HERMESH_SIDEBAR_SHOTS"] {
            try? screenshot.pngRepresentation.write(to: URL(fileURLWithPath: dir).appendingPathComponent("\(name).png"))
        }
    }

    private func contrastStats(in image: UIImage, rectInPoints: CGRect, ignoringOrange: Bool = false) -> (range: Double, contrastPixels: Int) {
        let normalized: UIImage
        if image.imageOrientation == .up {
            normalized = image
        } else {
            let fmt = UIGraphicsImageRendererFormat()
            fmt.scale = image.scale
            normalized = UIGraphicsImageRenderer(size: image.size, format: fmt).image { _ in
                image.draw(in: CGRect(origin: .zero, size: image.size))
            }
        }
        guard let cg = normalized.cgImage else { return (0, 0) }
        let scale = CGFloat(cg.width) / max(1, normalized.size.width)
        let pixelRect = CGRect(
            x: floor(rectInPoints.minX * scale),
            y: floor(rectInPoints.minY * scale),
            width: floor(rectInPoints.width * scale),
            height: floor(rectInPoints.height * scale)
        ).intersection(CGRect(x: 0, y: 0, width: cg.width, height: cg.height))
        guard let cropped = cg.cropping(to: pixelRect), cropped.width > 0, cropped.height > 0 else { return (0, 0) }

        let w = cropped.width, h = cropped.height
        var rgba = [UInt8](repeating: 0, count: w * h * 4)
        let colorSpace = CGColorSpaceCreateDeviceRGB()
        guard let ctx = CGContext(
            data: &rgba, width: w, height: h, bitsPerComponent: 8, bytesPerRow: w * 4,
            space: colorSpace, bitmapInfo: CGImageAlphaInfo.premultipliedLast.rawValue
        ) else { return (0, 0) }
        ctx.draw(cropped, in: CGRect(x: 0, y: 0, width: w, height: h))

        var luminances = [Double]()
        luminances.reserveCapacity(w * h)
        var minL = 1.0, maxL = 0.0
        for i in stride(from: 0, to: rgba.count, by: 4) {
            if ignoringOrange && Int(rgba[i]) - Int(rgba[i + 2]) > 10 { continue }
            let l = (0.299 * Double(rgba[i]) + 0.587 * Double(rgba[i + 1]) + 0.114 * Double(rgba[i + 2])) / 255.0
            luminances.append(l)
            if l < minL { minL = l }
            if l > maxL { maxL = l }
        }
        guard !luminances.isEmpty else { return (0, 0) }
        luminances.sort()
        let bgL = luminances[luminances.count / 2]
        let contrastPixels = luminances.reduce(0) { $0 + (abs($1 - bgL) > 0.25 ? 1 : 0) }
        return (maxL - minL, contrastPixels)
    }

    private func blueOrbitStats(first: UIImage, second: UIImage, rectInPoints: CGRect) -> (bluePixels: Int, changedPixels: Int) {
        func rgbaBytes(_ image: UIImage) -> [UInt8]? {
            guard let cg = image.cgImage else { return nil }
            let scale = CGFloat(cg.width) / max(1, image.size.width)
            let pixelRect = CGRect(
                x: floor(rectInPoints.minX * scale),
                y: floor(rectInPoints.minY * scale),
                width: floor(rectInPoints.width * scale),
                height: floor(rectInPoints.height * scale)
            ).intersection(CGRect(x: 0, y: 0, width: cg.width, height: cg.height))
            guard let cropped = cg.cropping(to: pixelRect), cropped.width > 0, cropped.height > 0 else { return nil }
            var buf = [UInt8](repeating: 0, count: cropped.width * cropped.height * 4)
            guard let ctx = CGContext(
                data: &buf, width: cropped.width, height: cropped.height, bitsPerComponent: 8,
                bytesPerRow: cropped.width * 4, space: CGColorSpaceCreateDeviceRGB(),
                bitmapInfo: CGImageAlphaInfo.premultipliedLast.rawValue
            ) else { return nil }
            ctx.draw(cropped, in: CGRect(x: 0, y: 0, width: cropped.width, height: cropped.height))
            return buf
        }
        guard let a = rgbaBytes(first), let b = rgbaBytes(second), a.count == b.count else { return (0, 0) }
        var blue = 0, changed = 0
        for i in stride(from: 0, to: a.count, by: 4) {
            let r1 = Int(a[i]), g1 = Int(a[i + 1]), b1 = Int(a[i + 2])
            let r2 = Int(b[i]), g2 = Int(b[i + 1]), b2 = Int(b[i + 2])
            if b1 > 140 && b1 - max(r1, g1) > 35 { blue += 1 }
            if abs(r1 - r2) + abs(g1 - g2) + abs(b1 - b2) > 45 { changed += 1 }
        }
        return (blue, changed)
    }

    private func firstInkX(in image: UIImage, rectInPoints: CGRect) -> CGFloat? {
        guard let cg = image.cgImage else { return nil }
        let scale = CGFloat(cg.width) / max(1, image.size.width)
        let pixelRect = CGRect(
            x: floor(rectInPoints.minX * scale),
            y: floor(rectInPoints.minY * scale),
            width: floor(rectInPoints.width * scale),
            height: floor(rectInPoints.height * scale)
        ).intersection(CGRect(x: 0, y: 0, width: cg.width, height: cg.height))
        guard let cropped = cg.cropping(to: pixelRect), cropped.width > 0, cropped.height > 0 else { return nil }
        let w = cropped.width, h = cropped.height
        var rgba = [UInt8](repeating: 0, count: w * h * 4)
        guard let ctx = CGContext(
            data: &rgba, width: w, height: h, bitsPerComponent: 8, bytesPerRow: w * 4,
            space: CGColorSpaceCreateDeviceRGB(), bitmapInfo: CGImageAlphaInfo.premultipliedLast.rawValue
        ) else { return nil }
        ctx.draw(cropped, in: CGRect(x: 0, y: 0, width: w, height: h))
        // Sample background luminance from top-left 3x3 pixels of the scan box.
        let bgL = (0.299 * Double(rgba[0]) + 0.587 * Double(rgba[1]) + 0.114 * Double(rgba[2])) / 255.0
        for x in 0..<w {
            for y in 0..<h {
                let i = (y * w + x) * 4
                let l = (0.299 * Double(rgba[i]) + 0.587 * Double(rgba[i + 1]) + 0.114 * Double(rgba[i + 2])) / 255.0
                if abs(l - bgL) > 0.12 {
                    return rectInPoints.minX + CGFloat(x) / scale
                }
            }
        }
        return nil
    }
}
