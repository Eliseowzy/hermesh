import CoreGraphics
import XCTest

/// End-to-end UI tests for mobile session drag-to-reorder, cross-environment drag migration
/// (both onto environment groups in Sidebar / Hub and onto environment filter pills in Sessions Hub),
/// secondary confirmation + continuing the session, and the "Continue On" submenu in long-press
/// and session detail ⋯ menus.
final class SessionMigrationUITests: XCTestCase {
    let app = XCUIApplication()

    private func launchDemo(_ arguments: [String]) {
        continueAfterFailure = false
        app.launchArguments = ["-AppleLanguages", "(en)", "-AppleLocale", "en_US"] + arguments
        app.launch()
        let tryDemo = app.buttons["try-demo"]
        if tryDemo.waitForExistence(timeout: 10) {
            let deadline = Date().addingTimeInterval(10)
            while !app.buttons["exit-demo"].exists && Date() < deadline {
                if tryDemo.exists && tryDemo.isHittable {
                    tryDemo.tap()
                    if app.buttons["exit-demo"].waitForExistence(timeout: 2.5) {
                        break
                    }
                }
                RunLoop.current.run(until: Date().addingTimeInterval(0.2))
            }
        }
        XCTAssertTrue(app.buttons["exit-demo"].waitForExistence(timeout: 5), "entered Demo Mode")
    }

    private func openDrawer() -> XCUIElement {
        let menu = app.buttons["menu"]
        XCTAssertTrue(menu.waitForExistence(timeout: 20), "menu button")
        menu.tap()
        let drawer = app.descendants(matching: .any)["drawer"].firstMatch
        XCTAssertTrue(drawer.waitForExistence(timeout: 10), "drawer")
        return drawer
    }

    /// Verifies in the sidebar (`DrawerView`):
    /// 1. Stationary long-press opens the context menu + preview card and exposes the "Continue On" submenu.
    /// 2. Dragging a session row above an earlier row in the same group reorders it, and Reset Custom Order restores it.
    /// 3. Switching to "By Machine" exposes 0-session empty environments ("Cloud Dev") and dragging onto it opens the confirmation sheet.
    func testSidebarLongPressSubmenuDragReorderAndEmptyEnvironmentDrop() {
        launchDemo(["-DemoSessions", "4", "-DemoEmptyMachine"])
        let drawer = openDrawer()

        let task1 = drawer.buttons["session-Sidebar Task 1"]
        let task2 = drawer.buttons["session-Sidebar Task 2"]
        XCTAssertTrue(task1.waitForExistence(timeout: 10))
        XCTAssertTrue(task2.waitForExistence(timeout: 10))

        // 1. Stationary long-press opens context menu with Git preview card + "Continue On" submenu.
        task1.press(forDuration: 0.85)
        let continueOn = app.buttons["session-continue-on"]
        XCTAssertTrue(continueOn.waitForExistence(timeout: 5), "Continue On submenu shown in long-press menu")
        XCTAssertTrue(app.otherElements["Preview"].firstMatch.waitForExistence(timeout: 5),
                      "Git preview card still shown on stationary long-press")
        continueOn.tap()
        // Task 1 is on demo-mac -> Linux Studio and Cloud Dev are the online target environments.
        XCTAssertTrue(app.buttons["continue-on-Linux Studio"].waitForExistence(timeout: 5), "Linux Studio in Continue On submenu")
        XCTAssertTrue(app.buttons["continue-on-Cloud Dev"].exists, "Cloud Dev in Continue On submenu")
        // Dismiss context menu by tapping outside.
        app.coordinate(withNormalizedOffset: CGVector(dx: 0.92, dy: 0.12)).tap()
        XCTAssertTrue(app.buttons["Rename"].waitForNonExistence(timeout: 5))

        // 2. Drag Task 2 above Task 1 in Done section -> Task 2 moves above Task 1.
        let beforeTask1Y = task1.frame.minY
        let beforeTask2Y = task2.frame.minY
        XCTAssertLessThan(beforeTask1Y, beforeTask2Y, "Task 1 starts above Task 2")

        let dragStart = task2.coordinate(withNormalizedOffset: CGVector(dx: 0.5, dy: 0.5))
        let dropAboveTask1 = task1.coordinate(withNormalizedOffset: CGVector(dx: 0.5, dy: 0.15))
        dragStart.press(forDuration: 0.52, thenDragTo: dropAboveTask1, withVelocity: .slow, thenHoldForDuration: 0.35)
        usleep(500_000)

        XCTAssertLessThan(task2.frame.minY, task1.frame.minY,
                          "dragging Task 2 onto top half of Task 1 reorders Task 2 above Task 1")

        // Reset Custom Order via View Options -> Sort -> Reset Custom Order.
        app.buttons["view-options"].tap()
        let sortMenu = app.buttons.matching(NSPredicate(format: "label CONTAINS %@", "Sort")).firstMatch
        XCTAssertTrue(sortMenu.waitForExistence(timeout: 5))
        sortMenu.tap()
        let resetBtn = app.buttons["Reset Custom Order"]
        XCTAssertTrue(resetBtn.waitForExistence(timeout: 5))
        resetBtn.tap()
        usleep(400_000)
        XCTAssertLessThan(task1.frame.minY, task2.frame.minY, "Reset Custom Order restores original order")

        // 3. Switch to "By Machine": empty Cloud Dev section is visible and accepts a cross-environment drop.
        app.buttons["view-options"].tap()
        let groupMenu = app.buttons.matching(NSPredicate(format: "label CONTAINS %@", "Group")).firstMatch
        XCTAssertTrue(groupMenu.waitForExistence(timeout: 5))
        groupMenu.tap()
        let byMachine = app.buttons["By Machine"]
        XCTAssertTrue(byMachine.waitForExistence(timeout: 5))
        byMachine.tap()

        let cloudHeader = drawer.buttons["group-Cloud Dev"]
        XCTAssertTrue(cloudHeader.waitForExistence(timeout: 5), "empty Cloud Dev environment group shown")

        let task1InMac = drawer.buttons["session-Sidebar Task 1"]
        XCTAssertTrue(task1InMac.waitForExistence(timeout: 5))
        task1InMac.coordinate(withNormalizedOffset: CGVector(dx: 0.5, dy: 0.5))
            .press(forDuration: 0.52, thenDragTo: cloudHeader.coordinate(withNormalizedOffset: CGVector(dx: 0.5, dy: 0.5)),
                   withVelocity: .slow, thenHoldForDuration: 0.35)

        let confirmBtn = app.buttons["migrate-confirm"]
        XCTAssertTrue(confirmBtn.waitForExistence(timeout: 6),
                      "dropping session onto another environment group opens secondary confirmation sheet")
        app.buttons["migrate-cancel"].tap()
    }

    /// Verifies in All Sessions (`SessionsHubView`):
    /// 1. Drag-to-reorder works in the hub list.
    /// 2. Dragging a session onto an environment pill at the top of `SessionsHubView` opens secondary confirmation.
    /// 3. Confirming with a follow-up instruction migrates the session, navigates straight into the continued session,
    ///    renders the migration divider + continued reply, and exposes "Continue On" in the detail page ⋯ menu.
    func testSessionsHubDragReorderPillDropAndContinueSession() {
        launchDemo(["-HermeshTestDuoTabs", "YES", "-DemoSessions", "4"])
        let tabBar = app.tabBars.firstMatch
        XCTAssertTrue(tabBar.waitForExistence(timeout: 10))
        tabBar.buttons["sessions-place"].tap()

        let hub = app.descendants(matching: .any)["sessions-hub"].firstMatch
        XCTAssertTrue(hub.waitForExistence(timeout: 10))

        let task1 = hub.buttons["session-Sidebar Task 1"]
        let task2 = hub.buttons["session-Sidebar Task 2"]
        XCTAssertTrue(task1.waitForExistence(timeout: 10))
        XCTAssertTrue(task2.waitForExistence(timeout: 10))
        XCTAssertLessThan(task1.frame.minY, task2.frame.minY)

        // 1. Reorder Task 2 above Task 1 in SessionsHubView.
        task2.coordinate(withNormalizedOffset: CGVector(dx: 0.5, dy: 0.5))
            .press(forDuration: 0.52, thenDragTo: task1.coordinate(withNormalizedOffset: CGVector(dx: 0.5, dy: 0.15)),
                   withVelocity: .slow, thenHoldForDuration: 0.35)
        usleep(500_000)
        XCTAssertLessThan(task2.frame.minY, task1.frame.minY, "SessionsHubView drag reorder moved Task 2 above Task 1")

        // 2. Drag Task 1 (on Mac mini) up onto the Linux Studio environment pill at the top of SessionsHubView.
        let linuxPill = hub.buttons["hub-env-Linux Studio"]
        XCTAssertTrue(linuxPill.exists, "Linux Studio pill at top of SessionsHubView")
        task1.coordinate(withNormalizedOffset: CGVector(dx: 0.5, dy: 0.5))
            .press(forDuration: 0.52, thenDragTo: linuxPill.coordinate(withNormalizedOffset: CGVector(dx: 0.5, dy: 0.5)),
                   withVelocity: .slow, thenHoldForDuration: 0.35)

        let confirmBtn = app.buttons["migrate-confirm"]
        XCTAssertTrue(confirmBtn.waitForExistence(timeout: 6),
                      "dropping onto environment pill in SessionsHubView opens secondary confirmation sheet")

        // 3. Enter optional follow-up instruction and confirm continuing on Linux Studio.
        let followUp = app.textFields["migrate-followup-field"].exists
            ? app.textFields["migrate-followup-field"]
            : app.textViews["migrate-followup-field"]
        if followUp.exists {
            followUp.tap()
            followUp.typeText("Run smoke checks")
        }
        confirmBtn.tap()

        // Lands directly inside the continued session on Linux Studio with divider + reply + detail ⋯ Continue On menu.
        let divider = app.descendants(matching: .any)["environment-migration-divider"].firstMatch
        XCTAssertTrue(divider.waitForExistence(timeout: 10), "opened migrated session showing environment migration divider")
        XCTAssertTrue(app.staticTexts.matching(NSPredicate(format: "label CONTAINS %@", "Continued on Linux Studio")).firstMatch.waitForExistence(timeout: 5),
                      "follow-up prompt ran on target environment")

        let moreBtn = app.buttons["session-more"]
        XCTAssertTrue(moreBtn.waitForExistence(timeout: 5))
        moreBtn.tap()
        let detailContinueOn = app.buttons["session-continue-on"]
        XCTAssertTrue(detailContinueOn.waitForExistence(timeout: 5),
                      "session detail ⋯ menu includes Continue On submenu")
        detailContinueOn.tap()
        XCTAssertTrue(app.buttons["continue-on-Mac mini"].waitForExistence(timeout: 5),
                      "detail Continue On submenu offers moving back to Mac mini")
    }
}
