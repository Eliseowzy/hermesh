import XCTest

extension XCUIApplication {
    /// The account menu's Settings (DrawerView's `account-settings-open`). Its label is two lines, Settings over who
    /// and whether connected, and a menu item with a second line keeps no accessibility identifier; so it is also
    /// found among the open menu's items by its first line.
    var accountSettingsItem: XCUIElement { accountItem("account-settings-open", titles: ["Settings", "设置"]) }

    /// The account menu's Usage and Limits (`account-usage-open`): two lines too while a limit runs low.
    var accountUsageItem: XCUIElement { accountItem("account-usage-open", titles: ["Usage and Limits", "用量与额度"]) }

    private func accountItem(_ id: String, titles: [String]) -> XCUIElement {
        let byID = descendants(matching: .any).matching(identifier: id).firstMatch
        if byID.exists { return byID }
        let first = NSPredicate(format: "label BEGINSWITH %@ OR label BEGINSWITH %@", titles[0], titles[1])
        return collectionViews.buttons.matching(first).firstMatch
    }

    /// Waits for the account menu's Settings, then taps it.
    func openAccountSettings(file: StaticString = #filePath, line: UInt = #line) {
        waitAndTap("the account menu's Settings", file: file, line: line) { accountSettingsItem }
    }

    /// Waits for the account menu's Usage and Limits, then taps it: the sheet's views.
    @discardableResult
    func openUsageLimits(file: StaticString = #filePath, line: UInt = #line) -> XCUIElement {
        waitAndTap("the account menu's Usage and Limits", file: file, line: line) { accountUsageItem }
        let views = segmentedControls["usage-limits-views"]
        XCTAssertTrue(views.waitForExistence(timeout: 10), "Usage and Limits", file: file, line: line)
        return views
    }

    private func waitAndTap(_ name: String, file: StaticString, line: UInt, _ find: () -> XCUIElement) {
        let deadline = Date().addingTimeInterval(20)
        while !find().exists && Date() < deadline { RunLoop.current.run(until: Date().addingTimeInterval(0.2)) }
        let item = find()
        XCTAssertTrue(item.exists, name, file: file, line: line)
        item.tap()
    }
}
