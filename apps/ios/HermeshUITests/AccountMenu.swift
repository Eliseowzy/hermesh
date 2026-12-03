import XCTest

extension XCUIApplication {
    /// The account menu's Settings (DrawerView's `account-settings-open`). Its label is two lines, Settings over who
    /// and whether connected, and a menu item with a second line keeps no accessibility identifier; so it is also
    /// found among the open menu's items by its first line.
    var accountSettingsItem: XCUIElement {
        let byID = descendants(matching: .any).matching(identifier: "account-settings-open").firstMatch
        if byID.exists { return byID }
        let first = NSPredicate(format: "label BEGINSWITH %@ OR label BEGINSWITH %@", "Settings", "设置")
        return collectionViews.buttons.matching(first).firstMatch
    }

    /// Waits for the account menu's Settings, then taps it.
    func openAccountSettings(file: StaticString = #filePath, line: UInt = #line) {
        let deadline = Date().addingTimeInterval(20)
        while !accountSettingsItem.exists && Date() < deadline { RunLoop.current.run(until: Date().addingTimeInterval(0.2)) }
        let item = accountSettingsItem
        XCTAssertTrue(item.exists, "the account menu's Settings", file: file, line: line)
        item.tap()
    }
}
