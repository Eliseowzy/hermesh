import XCTest

/// The iPhone app end to end, as a person uses it, in Chinese. Run by
/// TestIPhone (e2e/iphone_test.go), which sets up an owner Mac with a
/// session in every state and serves HERMESH_E2E_CONTROL: the world around
/// the phone (the Mac approving the join, an agent asking to connect, what
/// the machines say a session's state is).
///
/// One test, in steps: the iPhone joins once, and each step builds on it.
final class HermeshUITests: XCTestCase {
    let app = XCUIApplication()

    override func setUp() {
        continueAfterFailure = false
        app.launchArguments = ["-HermeshTestApprove", "-AppleLanguages", "(zh-Hans)", "-AppleLocale", "zh_CN"]
        app.launch()
    }

    func testTheIPhoneApp() throws {
        try XCTContext.runActivity(named: "joins the owner by its connection address") { _ in try join() }
        try XCTContext.runActivity(named: "the menu: the logo, Her and the overview, every session, and the account as a round picture") { _ in try menu() }
        try XCTContext.runActivity(named: "lists what needs the owner on Work, and answers a question there") { _ in try answerFromOverview() }
        try XCTContext.runActivity(named: "interrupts a running session") { _ in try interrupt() }
        try XCTContext.runActivity(named: "shows a reply as the agent writes it") { _ in try streamedReply() }
        try XCTContext.runActivity(named: "shows a conversation as the Mac does: Markdown, code, and tool details folded") { _ in try richConversation() }
        try XCTContext.runActivity(named: "a long conversation opens at its last message") { _ in try opensAtTheEnd() }
        try XCTContext.runActivity(named: "archives a session and undoes it") { _ in try archiveAndUndo() }
        try XCTContext.runActivity(named: "lays the session list out from the view menu") { _ in try viewMenu() }
        try XCTContext.runActivity(named: "renames a session from its row, and deletes another once confirmed") { _ in try renameAndDelete() }
        try XCTContext.runActivity(named: "shows a session's context and what it changed") { _ in try diff() }
        try XCTContext.runActivity(named: "approves an agent asking to connect") { _ in try approveAgent() }
        try XCTContext.runActivity(named: "renews a grant") { _ in try renew() }
        try XCTContext.runActivity(named: "shows waking only for an agent that asked, and gives it another URL and key after a ring that catches a wrong key") { _ in try wake() }
        try XCTContext.runActivity(named: "renames an agent, and back") { _ in try renameAgent() }
        try XCTContext.runActivity(named: "shows a machine and its projects") { _ in try machine() }
        try XCTContext.runActivity(named: "marks the trusted devices among the machines") { _ in try devices() }
        try XCTContext.runActivity(named: "approves a computer asking to be a trusted device, and shows the digits to type on it") { _ in try approveDevice() }
        try XCTContext.runActivity(named: "chooses light or dark in the account") { _ in try appearance() }
        try XCTContext.runActivity(named: "shows the work in the overview's views: usage under its filters, and limits") { _ in try usage() }
        try XCTContext.runActivity(named: "a swipe that starts on a row opens the menu, not the row") { _ in try swipeOnRow() }
        try XCTContext.runActivity(named: "offers New from the overview's top right") { _ in try newMenu() }
        try XCTContext.runActivity(named: "adds a machine: the app on a Mac or a PC, or a command; Linux has only the command") { _ in try addMachine() }
        try XCTContext.runActivity(named: "connects an agent by the CLI, and by MCP only once MCP connections are turned on") { _ in try mcpConnector() }
        try XCTContext.runActivity(named: "searches sessions from the menu") { _ in try search() }
        try XCTContext.runActivity(named: "a conversation not read yet waits in the middle of the screen") { _ in try centeredLoader() }
        try XCTContext.runActivity(named: "a conversation on a machine gone offline says why, and shows once it is back") { _ in try machineOffline() }
        try XCTContext.runActivity(named: "opened without the relay, shows what it kept and catches up") { _ in try offline() }
        try XCTContext.runActivity(named: "back and forth to the home screen, never shows its Mac unreachable") { _ in try backAndForth() }
        try XCTContext.runActivity(named: "a question arrives as a notification and opens its session") { _ in try notification() }
    }

    /// Connecting an agent, by itself (docs/connect-methods.md):
    ///     HERMESH_IPHONE_E2E=1 HERMESH_IPHONE_GREP=testConnectAnAgent go test ./e2e -run TestIPhone -v
    func testConnectAnAgent() throws {
        try join()
        try XCTContext.runActivity(named: "connects an agent by the CLI, and by MCP only once MCP connections are turned on; turning them off again from Grants") { _ in try mcpConnector() }
    }

    func testSessionNotificationPreferences() throws {
        try join()
        func expectResultSubscription(_ enabled: Bool) throws {
            try waitFor("the iPhone registers both session outcomes together") {
                let kinds = try self.control("registered")["kinds"] as? [String] ?? []
                return !kinds.contains("session_started") && kinds.contains("question") && kinds.contains("failure") == enabled &&
                    kinds.contains("turn_done") == enabled ? true : nil
            }
        }
        openMenu(); tap("account"); app.openAccountSettings(); tap("notifications")
        let replies = app.switches["notify-her-replies"]
        let requests = app.switches["notify-her-requests"]
        XCTAssertTrue(replies.waitForExistence(timeout: 10))
        let result = app.switches["notify-results"]
        XCTAssertEqual(result.value as? String, "1")
        try expectResultSubscription(true)
        let resultToggle = result.switches.firstMatch.exists ? result.switches.firstMatch : result
        resultToggle.tap()
        try expectResultSubscription(false)
        let toggle = replies.switches.firstMatch.exists ? replies.switches.firstMatch : replies
        toggle.tap()
        XCTAssertEqual(requests.value as? String, "1")
        app.navigationBars.buttons.element(boundBy: 0).tap()
        tap("notifications")
        XCTAssertEqual(replies.value as? String, "0")
        XCTAssertEqual(result.value as? String, "0")
        resultToggle.tap()
        try expectResultSubscription(true)
        toggle.tap()
        app.navigationBars.buttons.element(boundBy: 0).tap()
        tap("close")
    }

    /// Notifying only the device in use (docs/notifications-presence.md): told of once on the overview, turned on
    /// after what it takes was read, and then quiet while the Mac is in use:
    ///     HERMESH_IPHONE_E2E=1 HERMESH_IPHONE_GREP=testOnlyInUse go test ./e2e -run 'TestIPhone$' -v
    func testOnlyInUse() throws {
        func shot(_ name: String) {
            let a = XCTAttachment(screenshot: XCUIScreen.main.screenshot())
            a.name = name; a.lifetime = .keepAlways; add(a)
        }
        func registered(_ on: Bool) throws {
            try waitFor("registered, only in use: \(on)") { try self.control("registered")["onlyInUse"] as? Bool == on ? true : nil }
        }
        /// Whether the Mac hears that this iPhone is in use.
        func phoneInUse(macInUse: Bool = false) throws -> Bool { try control("mac-in-use?on=\(macInUse ? 1 : 0)", method: "POST")["other"] as? Bool == true }
        func pushed() throws -> Int { try control("pushed")["pushed"] as? Int ?? 0 }
        try join()
        XCTAssertFalse(try phoneInUse(), "nothing is told before the owner agreed")

        // The card, behind what is more pressing: it leads to the settings, and is gone for good.
        let open = app.buttons["only-in-use-open"]
        for _ in 0..<12 where !(open.exists && open.isHittable) {
            app.descendants(matching: .any)["needs"].firstMatch.swipeLeft()
            usleep(600_000)
        }
        shot("only-in-use-card")
        open.tap()
        let row = app.switches["notify-only-in-use"]
        for _ in 0..<5 where !(row.exists && row.isHittable) { app.swipeUp() }
        XCTAssertEqual(row.value as? String, "0")
        shot("only-in-use-settings")
        let toggle = row.switches.firstMatch.exists ? row.switches.firstMatch : row

        // It asks first, and Cancel leaves it off.
        let ask = app.alerts["开启「只提醒正在用的设备」？"]
        toggle.tap()
        XCTAssertTrue(ask.waitForExistence(timeout: 5))
        XCTAssertTrue(ask.staticTexts["为了知道该提醒哪台设备，你的各台设备会定时上报是否正在使用。只上报这一个状态，不包含任何其他信息。"].exists)
        shot("only-in-use-ask")
        ask.buttons["取消"].tap()
        XCTAssertTrue(ask.waitForNonExistence(timeout: 5))
        XCTAssertEqual(row.value as? String, "0")
        try registered(false)
        XCTAssertFalse(try phoneInUse())
        toggle.tap()
        ask.buttons["开启"].tap()
        XCTAssertTrue(ask.waitForNonExistence(timeout: 5))
        try registered(true)
        XCTAssertEqual(row.value as? String, "1")
        try waitFor("the Mac hears that this iPhone is in use") { try phoneInUse() ? true : nil }

        // Away from the app it no longer is, at once; the Mac in use, a finished turn waits, and rings once the Mac is left.
        XCUIDevice.shared.press(.home)
        try waitFor("the Mac hears that it no longer is") { try phoneInUse() ? nil : true }
        XCTAssertFalse(try phoneInUse(macInUse: true))
        let before = try pushed()
        _ = try control("turn", method: "POST")
        sleep(4)
        XCTAssertEqual(try pushed(), before, "quiet while the Mac is in use")
        XCTAssertFalse(try phoneInUse(macInUse: false))
        try waitFor("it rings once the Mac is left") { try pushed() > before ? true : nil }

        // Off again, with no question; the card does not come back.
        app.activate()
        XCTAssertTrue(row.waitForExistence(timeout: 10))
        toggle.tap()
        try registered(false)
        XCTAssertFalse(ask.exists)
        try waitFor("nothing is told any more") { try phoneInUse() ? nil : true }
        app.navigationBars.buttons.element(boundBy: 0).tap()
        tap("close")
        // The whole deck, once around: the card is not in it.
        let deck = app.descendants(matching: .any)["needs"].firstMatch
        XCTAssertTrue(deck.waitForExistence(timeout: 10))
        for _ in 0..<6 {
            XCTAssertFalse(open.exists)
            deck.swipeLeft()
            usleep(600_000)
        }
    }

    func testHomeScreenBadge() throws {
        try join()
        XCTAssertTrue(app.descendants(matching: .any)["session-选颜色"].firstMatch.waitForExistence(timeout: 30))
        let springboard = XCUIApplication(bundleIdentifier: "com.apple.springboard")
        let icon = springboard.icons.matching(NSPredicate(format: "label BEGINSWITH %@ AND NOT (label BEGINSWITH %@)", "Hermesh", "HermeshUI")).firstMatch
        func goHome() {
            XCUIDevice.shared.press(.home)
            if !icon.waitForExistence(timeout: 3) {
                for _ in 0..<3 where !icon.exists { springboard.swipeLeft() }
            }
        }
        func expectBadge(_ expected: Int) throws {
            var last = "missing"
            let deadline = Date().addingTimeInterval(20)
            while Date() < deadline {
                if icon.exists {
                    let value = icon.value as? String ?? ""
                    let label = icon.label
                    last = "value=\(value.debugDescription) label=\(label.debugDescription)"
                    let count = "\(value) \(label)".split(whereSeparator: { !$0.isNumber }).first.flatMap { Int($0) } ?? 0
                    if count == expected { return }
                }
                sleep(1)
            }
            XCTFail("expected Home Screen badge \(expected), got \(last)")
        }

        // Initial world: 1 waiting question ("选颜色"), 2 failed sessions, 1 running session -> badge is 1.
        goHome()
        try expectBadge(1)

        // Answering the question clears the badge.
        app.activate()
        XCTAssertTrue(app.wait(for: .runningForeground, timeout: 10))
        try answerFromOverview()
        goHome()
        try expectBadge(0)

        // A new session that finishes adds no badge.
        _ = try control("start?title=\("顺便跑完".addingPercentEncoding(withAllowedCharacters: .urlQueryAllowed)!)", method: "POST")
        app.activate()
        XCTAssertTrue(app.wait(for: .runningForeground, timeout: 10))
        openMenu()
        XCTAssertTrue(app.descendants(matching: .any)["session-顺便跑完"].firstMatch.waitForExistence(timeout: 20))
        app.descendants(matching: .any)["drawer-dim"].tap()
        goHome()
        try expectBadge(0)

        // While on the Home Screen, a question and a connection request increment the badge to 1, then 2.
        _ = try control("ask?title=\("要发布吗".addingPercentEncoding(withAllowedCharacters: .urlQueryAllowed)!)", method: "POST")
        try expectBadge(1)
        _ = try control("agent", method: "POST")
        try expectBadge(2)

        // Putting off the connection request drops the badge to 1; answering the question clears it to 0.
        app.activate()
        XCTAssertTrue(app.wait(for: .runningForeground, timeout: 10))
        showOverview()
        tap("verify-pairing", timeout: 30)
        XCTAssertTrue(text("「Cursor」想连接你的电脑").waitForExistence(timeout: 10))
        app.buttons["拒绝"].tap()
        goHome()
        try expectBadge(1)

        app.activate()
        XCTAssertTrue(app.wait(for: .runningForeground, timeout: 10))
        openSession("要发布吗")
        let panel = app.descendants(matching: .any)["question"]
        XCTAssertTrue(panel.waitForExistence(timeout: 30))
        panel.buttons["发布"].tap()
        tap("answer")
        try waitFor("answered") { try self.sessionStatus("要发布吗") != "waiting_input" ? true : nil }
        goHome()
        try expectBadge(0)
    }

    /// A notification goes once the owner has dealt with it, on the Mac (a background push) or here
    /// (docs/notifications.md §6.3), and the Mac learns what was seen here.
    func testNoticesTakenBack() throws {
        try join()
        XCTAssertTrue(app.descendants(matching: .any)["session-选颜色"].firstMatch.waitForExistence(timeout: 30))
        let springboard = XCUIApplication(bundleIdentifier: "com.apple.springboard")
        let notice = springboard.descendants(matching: .any)
            .matching(NSPredicate(format: "label CONTAINS %@ OR label CONTAINS %@ OR label CONTAINS %@", "要发布吗", "有事需要你处理", "Something needs you")).firstMatch
        func notificationCenter(_ open: Bool) {
            XCUIDevice.shared.press(.home)
            guard open else { return }
            sleep(1)
            springboard.coordinate(withNormalizedOffset: CGVector(dx: 0.2, dy: 0.005))
                .press(forDuration: 0.1, thenDragTo: springboard.coordinate(withNormalizedOffset: CGVector(dx: 0.2, dy: 0.8)))
            sleep(1)
        }
        let title = "要发布吗".addingPercentEncoding(withAllowedCharacters: .urlQueryAllowed)!
        let option = "发布".addingPercentEncoding(withAllowedCharacters: .urlQueryAllowed)!

        XCUIDevice.shared.press(.home)
        _ = try control("ask?title=\(title)", method: "POST")
        XCTAssertTrue(notice.waitForExistence(timeout: 60), "the question arrives")
        XCTAssertTrue(notice.waitForNonExistence(timeout: 20), "its banner goes up")
        notificationCenter(true)
        XCTAssertTrue(notice.waitForExistence(timeout: 10), "the question waits in Notification Center")

        // Answered on the Mac: gone from here, with the app in the background. Then the finished turn comes.
        let before = try control("pushed")["pushed"] as? Int ?? 0
        _ = try waitFor("answered on the Mac") { try? self.control("answer?title=\(title)&option=\(option)", method: "POST") }
        try waitFor("taken back, and the finished turn sent") { (try self.control("pushed")["pushed"] as? Int ?? 0) >= before + 2 ? true : nil }
        sleep(3)
        notificationCenter(false)
        notificationCenter(true)
        XCTAssertTrue(notice.waitForExistence(timeout: 10), "the finished turn")
        let shown = XCTAttachment(screenshot: XCUIScreen.main.screenshot())
        shown.name = "Notification Center after the answer"
        shown.lifetime = .keepAlways
        add(shown)
        XCTAssertEqual(try control("seen?title=\(title)")["seen"] as? Int, 0)

        // Seen here: its machine knows, and the notification is gone.
        notificationCenter(false)
        app.activate()
        XCTAssertTrue(app.wait(for: .runningForeground, timeout: 10))
        openSession("要发布吗")
        try waitFor("its machine knows it was seen") { try self.control("seen?title=\(title)")["seen"] as? Int == 1 ? true : nil }
        sleep(5)
        notificationCenter(true)
        XCTAssertFalse(notice.waitForExistence(timeout: 5), "nothing left in Notification Center")
    }

    func testAccountSettingsLayout() throws {
        try join()
        openMenu(); tap("account"); app.openAccountSettings()
        // Settings (docs/settings-environments.md §4.2): the app's own settings, then the environments, then About.
        let notifications = app.buttons["notifications"]
        XCTAssertTrue(notifications.waitForExistence(timeout: 10))
        XCTAssertTrue(app.buttons["account-grants"].exists)
        reach("add-environment")
        let machines = app.staticTexts["account-machines"], addEnvironment = app.buttons["add-environment"]
        XCTAssertLessThan(notifications.frame.minY, machines.frame.minY)
        XCTAssertLessThan(machines.frame.minY, addEnvironment.frame.minY)
        reach("account-privacy-policy")
        XCTAssertLessThan(addEnvironment.frame.minY, app.staticTexts["account-about"].frame.minY)
        // Account, from the card at the top: who and where, then what ends, at the bottom.
        let card = app.buttons["account-card"]
        for _ in 0..<8 where !card.isHittable { app.swipeDown() }
        card.tap()
        XCTAssertTrue(app.descendants(matching: .any)["account-service"].firstMatch.waitForExistence(timeout: 20))
        reach("erase-everything")
        let actions = app.staticTexts["account-actions"]
        XCTAssertTrue(actions.exists)
        XCTAssertLessThan(actions.frame.minY, app.buttons["erase-everything"].frame.minY, "account actions stay at the bottom")
        XCTAssertFalse(app.buttons["delete-hosted-account"].exists, "a self-hosted relay has no hosted account")
        let shot = XCTAttachment(screenshot: app.screenshot())
        shot.name = "account-actions-at-bottom"; shot.lifetime = .keepAlways; add(shot)
        app.navigationBars.buttons.element(boundBy: 0).tap()
        tap("close")
    }

    func testSignOutAndSignInAgain() throws {
        try join()
        openMenu(); tap("account"); app.openAccountSettings()
        let card = app.buttons["account-card"]
        for _ in 0..<8 where !card.isHittable { app.swipeDown() }
        card.tap()
        XCTAssertTrue(app.descendants(matching: .any)["account-service"].firstMatch.waitForExistence(timeout: 20))
        reach("erase-everything")
        let signOut = app.buttons["退出登录…"]
        XCTAssertTrue(signOut.exists && signOut.isHittable)
        signOut.tap()

        // Centered alert (never a buttonless floating popover) even while another trusted device (the Mac) exists.
        let alert = app.alerts["让这台 iPhone 退出登录？"]
        XCTAssertTrue(alert.waitForExistence(timeout: 5), "centered alert for signing out")
        XCTAssertTrue(alert.buttons["取消"].exists && alert.buttons["退出登录"].exists, "both Cancel and Sign Out are selectable")
        alert.buttons["取消"].tap()
        XCTAssertTrue(alert.waitForNonExistence(timeout: 5))
        XCTAssertTrue(app.navigationBars["账号"].exists)

        signOut.tap()
        XCTAssertTrue(alert.waitForExistence(timeout: 5))
        alert.buttons["退出登录"].tap()

        // Signed out: notifications stop, the key stays, and Sign In is the primary action.
        let signInAgain = app.buttons["sign-in-again"]
        XCTAssertTrue(signInAgain.waitForExistence(timeout: 15), "signed-out onboarding shows Sign In")
        try waitFor("notifications unregistered on sign out") {
            (try self.control("registered")["devices"] as? Int ?? -1) == 0 ? true : nil
        }

        // Cold relaunch while signed out stays on Sign In without flashing the main workspace.
        app.terminate()
        app.launch()
        XCTAssertTrue(app.buttons["sign-in-again"].waitForExistence(timeout: 15), "signed-out state persists across launches")

        // Signing back in needs neither Face ID nor approval on the Mac.
        app.buttons["sign-in-again"].tap()
        XCTAssertTrue(app.navigationBars["概览"].waitForExistence(timeout: 20), "back in Overview without re-pairing")
        XCTAssertTrue(app.descendants(matching: .any)["session-选颜色"].firstMatch.waitForExistence(timeout: 20))
        try waitFor("notifications registered again after signing back in") {
            (try self.control("registered")["devices"] as? Int ?? 0) > 0 ? true : nil
        }
    }

    /// On the official service, Sign In after signing out opens the center's sign-in page for the owner
    /// signed out of: at the center's root, not under the console page (the fixture answers only /app-login).
    func testHostedSignInAgain() throws {
        try join()
        openMenu(); tap("account"); app.openAccountSettings()
        let card = app.buttons["account-card"]
        for _ in 0..<8 where !card.isHittable { app.swipeDown() }
        card.tap()
        reach("erase-everything")
        app.buttons["退出登录…"].tap()
        let alert = app.alerts["让这台 iPhone 退出登录？"]
        XCTAssertTrue(alert.waitForExistence(timeout: 5))
        alert.buttons["退出登录"].tap()

        let signInAgain = app.buttons["sign-in-again"]
        XCTAssertTrue(signInAgain.waitForExistence(timeout: 15), "signed-out onboarding shows Sign In")
        // Started again while signed out (a new build installed): the core, not connected, still knows the center is hosted.
        app.terminate()
        app.launch()
        XCTAssertTrue(signInAgain.waitForExistence(timeout: 15), "signed-out state persists across launches")
        signInAgain.tap()
        let proceed = XCUIApplication(bundleIdentifier: "com.apple.springboard").buttons["继续"]
        XCTAssertTrue(proceed.waitForExistence(timeout: 30), "iOS asks before the sign-in opens")
        proceed.tap()
        let browser = XCUIApplication(bundleIdentifier: "com.apple.SafariViewService")
        let page = browser.staticTexts["Fixture: Sign in to Hermesh"]
        XCTAssertTrue(page.waitForExistence(timeout: 30), "the center's sign-in page, not a 404")
        let shot = XCTAttachment(screenshot: XCUIScreen.main.screenshot())
        shot.name = "hosted-sign-in-page"; shot.lifetime = .keepAlways; add(shot)
        browser.buttons["取消"].firstMatch.tap()
        XCTAssertTrue(signInAgain.waitForExistence(timeout: 15), "cancelled: back on Sign In")
    }

    func testHostedAccountDeletion() throws {
        try join()
        app.terminate()
        app.launch()
        openMenu(); tap("account"); app.openAccountSettings()
        tap("account-card")
        let deletion = app.buttons["delete-hosted-account"]
        reach("delete-hosted-account")
        XCTAssertTrue(app.buttons["erase-everything"].exists)
        XCTAssertEqual(deletion.label, "删除账号…")
        deletion.tap()

        let safari = XCUIApplication(bundleIdentifier: "com.apple.mobilesafari")
        XCTAssertTrue(safari.wait(for: .runningForeground, timeout: 15))
        XCTAssertTrue(safari.staticTexts["Fixture: Account deletion is unavailable"].waitForExistence(timeout: 30))
        app.activate()
        XCTAssertTrue(app.navigationBars["账号"].waitForExistence(timeout: 15))
        XCTAssertTrue(deletion.exists)
        XCTAssertTrue(app.buttons["erase-everything"].exists)
        XCTAssertFalse(app.buttons["scan-computer"].exists, "returning from the browser does not sign out or erase the phone")
    }

    func testProviderMaintenance() throws {
        try join()
        openMachines()
        reach("machine-provider-mac")
        tap("machine-provider-mac")
        tap("env-providers")
        reach("install-opencode")
        tap("install-opencode")
        tap("maintenance-install")
        XCTAssertTrue(app.buttons["agent-opencode"].waitForExistence(timeout: 180))
        tap("agent-opencode")
        let auto = app.switches["maintenance-auto"]
        XCTAssertTrue(auto.waitForExistence(timeout: 30))
        _ = try control("provider-release", method: "POST")
        XCTAssertTrue(app.buttons["maintenance-update"].waitForExistence(timeout: 90))
        tap("maintenance-update")
        XCTAssertTrue(app.descendants(matching: .any)["installed-version-2.4.2"].firstMatch.waitForExistence(timeout: 120))
        let enabled = NSPredicate(format: "enabled == true")
        XCTAssertEqual(XCTWaiter.wait(for: [XCTNSPredicateExpectation(predicate: enabled, object: auto)], timeout: 120), .completed)
        auto.switches.firstMatch.tap()
        XCTAssertEqual(auto.value as? String, "1")
        auto.switches.firstMatch.tap()
        XCTAssertEqual(auto.value as? String, "0")
        app.navigationBars.buttons.element(boundBy: 0).tap()
        reach("provider-history")
        tap("provider-history")
        for action in ["install", "update", "enable_auto", "disable_auto"] {
            reach("history-opencode-\(action)-succeeded")
        }
    }

    func testRemoteMachineUpdate() throws {
        try join()
        openMachines()
        reach("machine-vps-1")
        tap("machine-vps-1", timeout: 20)
        reach("machine-update")
        XCTAssertTrue(app.staticTexts["0.0.1"].exists)
        XCTAssertTrue(app.buttons["machine-update"].exists)

        // 1. Busy confirmation: 3 options ("空闲时更新", "立即中断并升级", "取消").
        _ = try control("remote-update-busy", method: "POST")
        sleep(1)
        reach("machine-update")
        tap("machine-update")
        let busyAlert = app.alerts.firstMatch
        XCTAssertTrue(busyAlert.waitForExistence(timeout: 10), "busy confirmation alert")
        XCTAssertEqual(busyAlert.label, "「vps-1」当前有 1 个任务正在运行")
        XCTAssertTrue(busyAlert.buttons["空闲时更新"].exists)
        XCTAssertTrue(busyAlert.buttons["立即中断并升级"].exists)
        XCTAssertTrue(busyAlert.buttons["取消"].exists)
        busyAlert.buttons["取消"].tap()
        XCTAssertTrue(busyAlert.waitForNonExistence(timeout: 5))
        XCTAssertTrue(app.buttons["machine-update"].exists)

        tap("machine-update")
        XCTAssertTrue(busyAlert.waitForExistence(timeout: 10))
        XCTAssertEqual(busyAlert.label, "「vps-1」当前有 1 个任务正在运行")
        busyAlert.buttons["空闲时更新"].tap()
        XCTAssertTrue(busyAlert.waitForNonExistence(timeout: 5))
        XCTAssertFalse(app.buttons["machine-update"].exists)
        let updating = app.descendants(matching: .any)["machine-updating"].firstMatch
        XCTAssertTrue(updating.waitForExistence(timeout: 10))

        let ver2 = app.staticTexts["0.0.2"]
        let deadline = Date().addingTimeInterval(60)
        while !ver2.exists && Date() < deadline {
            XCTAssertFalse(app.buttons["machine-offline"].exists, "no offline banner while restarting for update")
            usleep(300_000)
        }
        XCTAssertTrue(ver2.exists, "vps-1 updated to 0.0.2")
        XCTAssertTrue(updating.waitForNonExistence(timeout: 15))
        XCTAssertFalse(app.buttons["machine-update"].exists)

        // 2. Idle confirmation (2 options) + background APNs push notification routing back to vps-1.
        let beforePushed = try control("pushed")["pushed"] as? Int ?? 0
        _ = try control("remote-update-publish?v=0.0.3", method: "POST")
        XCTAssertTrue(app.buttons["machine-update"].waitForExistence(timeout: 30))
        reach("machine-update")
        tap("machine-update")
        let idleAlert = app.alerts["升级「vps-1」上的 Hermesh？"]
        XCTAssertTrue(idleAlert.waitForExistence(timeout: 5))
        XCTAssertTrue(idleAlert.buttons["更新"].exists && idleAlert.buttons["取消"].exists)
        XCTAssertFalse(idleAlert.buttons["立即中断并升级"].exists)
        idleAlert.buttons["更新"].tap()
        XCTAssertTrue(updating.waitForExistence(timeout: 5))

        app.navigationBars.buttons.element(boundBy: 0).tap()
        tap("close")
        XCUIDevice.shared.press(.home)
        try waitFor("the relay sends machine_updated push") {
            (try self.control("pushed")["pushed"] as? Int ?? 0) > beforePushed ? true : nil
        }
        let springboard = XCUIApplication(bundleIdentifier: "com.apple.springboard")
        let banner = springboard.descendants(matching: .any)
            .matching(NSPredicate(format: "label CONTAINS %@ OR label CONTAINS %@ OR label CONTAINS %@", "vps-1", "有事需要你处理", "Something needs you")).firstMatch
        XCTAssertTrue(banner.waitForExistence(timeout: 60), "the machine_updated notification arrives")
        banner.tap()
        XCTAssertTrue(app.wait(for: .runningForeground, timeout: 10))
        XCTAssertTrue(app.navigationBars["vps-1"].waitForExistence(timeout: 20), "tapping notification opens vps-1 page")
        reach("env-remove")
        XCTAssertTrue(app.staticTexts["0.0.3"].waitForExistence(timeout: 20))
    }

    func testAntigravitySetup() throws {
        try join()
        openMachines()
        tap("machine-owner-mac", timeout: 20)
        tap("env-providers", timeout: 30)
        let agent = app.buttons["agent-antigravity"]
        XCTAssertTrue(agent.waitForExistence(timeout: 20))
        XCTAssertTrue(agent.label.contains("Antigravity"), agent.label)
        agent.tap()
        XCTAssertTrue(app.staticTexts.containing(NSPredicate(format: "label CONTAINS %@", "hermesh agent login antigravity")).firstMatch.waitForExistence(timeout: 20))
    }

    /// Qwen Code, an ACP agent, offers models, each with its reasoning
    /// efforts: its default model and effort are picked from them on its
    /// page, and the Mac keeps them for its sessions.
    func testAgentModelDefaults() throws {
        try join()
        openMachines()
        tap("machine-owner-mac", timeout: 20)
        tap("env-providers", timeout: 30)
        tap("agent-qwen", timeout: 30)
        let model = app.descendants(matching: .any)["default-model"].firstMatch
        XCTAssertTrue(model.waitForExistence(timeout: 30), "its default model")
        for _ in 0..<5 where !model.isHittable { app.swipeUp() }
        XCTAssertTrue(text("跟随 Qwen Code（SMALL）").exists, "its own model until one is picked")
        press(model)
        XCTAssertTrue(app.buttons["SMALL"].waitForExistence(timeout: 5), "the models it offers")
        tap("LARGE")
        try waitFor("the model kept on the Mac") { (try self.control("agent-defaults?agent=qwen")["model"] as? String) == "large" ? true : nil }
        // The efforts are the picked model's: large's go up to Extra High.
        tap("default-effort")
        tap("超高")
        try waitFor("the effort kept on the Mac") { (try self.control("agent-defaults?agent=qwen")["effort"] as? String) == "xhigh" ? true : nil }
        let shot = XCTAttachment(screenshot: app.screenshot())
        shot.name = "default model of an ACP agent"
        shot.lifetime = .keepAlways
        add(shot)
    }

    func testSearchAndConnectivity() throws {
        try join()
        try search()
        try centeredLoader()
        try machineOffline()
        try offline()
        try backAndForth()
        try notification()
    }

    /// Waking from a full background pause (>15 s) via a pairing push notification or a pairing link must open
    /// ClientCard directly without flashing "This request is gone" ("这个请求已经不在了"), and approving must
    /// transition straight to FirstTask without flashing it either.
    func testPairingFromBackground() throws {
        try join()
        let encodedName = "灵光".addingPercentEncoding(withAllowedCharacters: .urlQueryAllowed)!
        let gone = text("这个请求已经不在了")
        let title = text("「灵光」想连接你的电脑")

        func assertNeverFlashesGone(until target: XCUIElement, holdAfter: TimeInterval = 1.2, context: String) {
            let deadline = Date().addingTimeInterval(30)
            var appearedAt: Date?
            while Date() < deadline {
                XCTAssertFalse(gone.exists, "flashed '这个请求已经不在了' (\(context))")
                if target.exists {
                    if let t = appearedAt {
                        if Date().timeIntervalSince(t) >= holdAfter { return }
                    } else {
                        appearedAt = Date()
                    }
                }
                usleep(50_000)
            }
            XCTFail("timed out waiting for \(target) (\(context))")
        }

        // 1. Push notification tap after full background pause (>15 s grace window).
        let pushedBefore = try control("pushed")["pushed"] as? Int ?? 0
        XCUIDevice.shared.press(.home)
        sleep(17)
        _ = try control("agent?name=\(encodedName)", method: "POST")
        try waitFor("the relay sends the pairing notification") {
            (try self.control("pushed")["pushed"] as? Int ?? 0) > pushedBefore ? true : nil
        }
        let springboard = XCUIApplication(bundleIdentifier: "com.apple.springboard")
        let banner = springboard.descendants(matching: .any)
            .matching(NSPredicate(format: "label CONTAINS %@ OR label CONTAINS %@ OR label CONTAINS %@", "灵光", "有事需要你处理", "Something needs you")).firstMatch
        XCTAssertTrue(banner.waitForExistence(timeout: 60), "the pairing notification arrives")
        banner.tap()
        XCTAssertTrue(app.wait(for: .runningForeground, timeout: 10))
        assertNeverFlashesGone(until: title, context: "push notification wake")
        app.buttons["拒绝"].tap()
        XCTAssertTrue(title.waitForNonExistence(timeout: 10))

        // 2. Pairing link (hermesh://pair?code=…) waking from full background pause + approving without flash.
        XCUIDevice.shared.press(.home)
        sleep(17)
        let code = try control("agent?name=\(encodedName)", method: "POST")["code"] as! String
        XCTAssertFalse(code.isEmpty)
        app.open(URL(string: "hermesh://pair?code=\(code)")!)
        XCTAssertTrue(app.wait(for: .runningForeground, timeout: 10))
        assertNeverFlashesGone(until: title, context: "pairing link wake")

        app.buttons["scope-projects"].tap()
        let all = app.switches["所有项目（包括以后添加的）"]
        XCTAssertTrue(all.waitForExistence(timeout: 10))
        all.switches.firstMatch.exists ? all.switches.firstMatch.tap() : all.tap()
        app.navigationBars.buttons.element(boundBy: 0).tap()
        XCTAssertTrue(text("所有项目").waitForExistence(timeout: 10))
        tap("approve")
        assertNeverFlashesGone(until: text("「灵光」已连接"), holdAfter: 0.3, context: "approve transition")
        tap("close")
        try waitFor("the agent is connected") { (try self.control("agent")["connected"] as? Bool) == true ? true : nil }
    }

    // MARK: Steps

    /// `herRuns`: Her runs on the owner's Mac already, so her conversation is the first page.
    /// A cold start alone: the first page, the Mac's QR code, joined with nothing to compare, and on into the app.
    @objc func testJoinByQR() throws {
        let first = XCTAttachment(screenshot: app.screenshot())
        first.name = "cold-start-welcome"; first.lifetime = .keepAlways; add(first)
        try join()
        let landed = XCTAttachment(screenshot: app.screenshot())
        landed.name = "cold-start-landed"; landed.lifetime = .keepAlways; add(landed)
    }

    /// Joins the Mac's owner the way people do (docs/cold-start-iphone.md): the first page asks for the QR code
    /// the Mac's Add a Device shows; its link is opened as the camera would. One Face ID, the Mac approves (the
    /// test at once), and there is nothing to compare or type.
    func join(herRuns: Bool = false) throws {
        XCTAssertTrue(app.buttons["scan-computer"].waitForExistence(timeout: 30), "the first page")
        let link = try control("invite", method: "POST")["link"] as! String
        // Right after a Simulator's first boot the app can be up before it takes a link, and the system drops the open:
        // the same link is opened again, as the owner would tap it again.
        let joinPage = text("加入你的 Hermesh")
        for _ in 0 ..< 3 where !joinPage.exists {
            app.open(URL(string: link)!)
            _ = joinPage.waitForExistence(timeout: 15)
        }
        // Who it joins and what joining gives, before Face ID; how it works on request; nothing is sent until the tap.
        XCTAssertTrue(joinPage.waitForExistence(timeout: 15), "the join page")
        let scanned = app.descendants(matching: .any)["scanned-computer"].firstMatch
        XCTAssertTrue(scanned.exists && scanned.label.contains("已扫描它的二维码"), "the computer scanned")
        XCTAssertFalse(text("用面容 ID 签名加入请求").exists, "how joining works, folded")
        tap("learn-join")
        XCTAssertTrue(text("用面容 ID 签名加入请求").waitForExistence(timeout: 5) && text("二维码已替你核对，只需批准").exists)
        XCTAssertFalse(app.descendants(matching: .any)["verification-code"].exists, "no request yet")
        tap("send-join")
        // Joined: no code shown, no digits asked; the Mac saw the request as the scanner's.
        let finish = app.buttons["notifications-on"]
        let deadline = Date().addingTimeInterval(60)
        while !finish.exists && Date() < deadline {
            XCTAssertFalse(app.textFields["digits"].exists, "digits asked for a scanned QR")
            XCTAssertFalse(app.descendants(matching: .any)["verification-code"].exists, "a code to compare for a scanned QR")
            sleep(1)
        }
        XCTAssertTrue(finish.waitForExistence(timeout: 30), "joined")
        XCTAssertEqual(try control("digits")["invited"] as? Bool, true, "the Mac approved it as the scanner's")
        XCTAssertTrue(text("打开通知").exists)
        allowNotifications(after: finish)
        if herRuns { return }
        // Her's page is the first one; she runs nowhere yet, so it asks where she should, and Not Now leads to
        // Work, which is then the first page.
        tap("her-not-now", timeout: 30)
        XCTAssertTrue(app.navigationBars["概览"].waitForExistence(timeout: 10) && app.buttons["menu"].exists, "Work")
        try waitFor("this iPhone registers for notifications") { (try self.control("registered")["devices"] as? Int ?? 0) > 0 ? true : nil }
    }

    func menu() throws {
        openMenu()
        let drawer = app.descendants(matching: .any)["drawer"]
        XCTAssertTrue(drawer.descendants(matching: .any)["Hermesh"].exists, "the logo")
        // Her (off, she runs nowhere) and the overview, then every session (docs/her-team.md §16); no machines
        // or agents: those are in Settings.
        for id in ["her-place", "overview-place", "view-options"] {
            XCTAssertTrue(drawer.descendants(matching: .any)[id].firstMatch.waitForExistence(timeout: 20), id)
        }
        XCTAssertTrue(drawer.buttons["her-place"].label.contains("未启用"), drawer.buttons["her-place"].label)
        XCTAssertFalse(drawer.buttons["menu-machines"].exists || drawer.buttons["menu-grants"].exists, "no map of the team")
        // By status, titles alone: what runs is under 进行中, with its mark in words; what is done, under 已结束.
        for id in ["group-需要处理", "group-进行中", "group-已结束"] {
            XCTAssertTrue(drawer.descendants(matching: .any)[id].firstMatch.waitForExistence(timeout: 20), id)
        }
        let running = drawer.descendants(matching: .any)["session-跑很久"].firstMatch
        XCTAssertTrue(running.waitForExistence(timeout: 20), "the running session in the menu")
        XCTAssertTrue(running.label.contains("跑很久") && !running.label.contains("bot"), running.label)
        XCTAssertEqual(running.value as? String, "运行中", "its mark, in words")
        XCTAssertGreaterThan(drawer.descendants(matching: .any)["group-进行中"].firstMatch.frame.minY, drawer.buttons["overview-place"].frame.maxY, "under the pages")
        // A picture alone, no name beside it: on a server of one's own, a server.
        let account = drawer.buttons["account"]
        XCTAssertTrue(account.exists)
        XCTAssertEqual(account.frame.width, account.frame.height, accuracy: 1, "round")
        XCTAssertLessThan(account.frame.width, 60, "the picture alone")
        // Machines and the connected agents are reached from its menu's Settings item.
        account.tap()
        app.openAccountSettings()
        reach("account-grants")
        XCTAssertTrue(app.staticTexts["account-machines"].exists && app.buttons["account-grants"].exists, "managed from the account")
        let shot = XCTAttachment(screenshot: app.screenshot())
        shot.name = "menu"
        shot.lifetime = .keepAlways
        add(shot)
        tap("close")
        openMenu()
        app.descendants(matching: .any)["drawer-dim"].tap()
    }

    func answerFromOverview() throws {
        // Work lists them (one asks, two failed). The question is a card that says its project and machine, and one
        // tap on an answer answers it there.
        let card = app.descendants(matching: .any)["session-选颜色"].firstMatch
        XCTAssertTrue(card.waitForExistence(timeout: 30), "the question's card")
        for _ in 0..<6 where !card.isHittable { app.swipeUp() }
        XCTAssertTrue(card.label.contains(" · ") && !card.label.contains("→"), card.label)
        XCTAssertTrue(text("需要你处理").exists)
        tap("quick-answer-蓝")
        XCTAssertTrue(toast(containing: "已回答"))
        try waitFor("the question is answered") { try self.sessionStatus("选颜色") != "waiting_input" ? true : nil }
    }

    func interrupt() throws {
        // There is running work now: its tile is on Work, under the link map.
        reach("session-跑很久")
        tap("session-跑很久")
        XCTAssertTrue(text("跑很久").waitForExistence(timeout: 20))
        tap("interrupt")
        tap("interrupt-confirm")
        try waitFor("the turn stops") { try self.sessionStatus("跑很久") == "idle" ? true : nil }
        // Who stopped it, and no more: the box under it shows it goes on.
        XCTAssertTrue(app.staticTexts.matching(NSPredicate(format: "label == %@", "你打断了这一轮")).firstMatch.waitForExistence(timeout: 20))
    }

    func streamedReply() throws {
        let title = "慢慢写".addingPercentEncoding(withAllowedCharacters: .urlQueryAllowed)!
        _ = try control("start?title=\(title)", method: "POST")
        openSession("慢慢写")
        // Start writing once the owner is looking: navigating through Work must not race a short reply.
        _ = try control("stream?title=\(title)", method: "POST")
        // The reply shows while the turn still runs...
        let draft = app.descendants(matching: .any)["session-draft"].firstMatch
        XCTAssertTrue(draft.waitForExistence(timeout: 30))
        XCTAssertEqual(try sessionStatus("慢慢写"), "running")
        try waitFor("the whole reply is written") { draft.exists && draft.label.contains("写完以后还要等一会儿") ? true : nil }
        // ...and stays, as the stored message, once it is done (the prompt above says it too).
        try waitFor("the turn ends") { try self.sessionStatus("慢慢写") == "idle" ? true : nil }
        XCTAssertTrue(draft.waitForNonExistence(timeout: 10))
        XCTAssertGreaterThanOrEqual(app.descendants(matching: .any).matching(NSPredicate(format: "label CONTAINS %@", "写完以后还要等一会儿")).count, 2)
    }

    func richConversation() throws {
        _ = try control("rich?title=\("排版".addingPercentEncoding(withAllowedCharacters: .urlQueryAllowed)!)", method: "POST")
        openSession("排版")
        // The reply as GitHub shows it, never as raw Markdown (the prompt above it is raw).
        XCTAssertTrue(app.staticTexts["计划"].waitForExistence(timeout: 20), "the heading")
        XCTAssertTrue(app.staticTexts["先看 加粗的文字 和 main.go。"].exists, "bold and code, without their marks")
        XCTAssertTrue(app.staticTexts["第一项"].exists, "the list")
        XCTAssertTrue(app.staticTexts["a.go"].exists && app.staticTexts["新增"].exists, "the table")
        XCTAssertTrue(app.staticTexts["func main() {}"].exists, "the code")
        // The code under a bar with its language and a button that copies it, as on the Mac.
        let code = app.descendants(matching: .any)["code-block"].firstMatch
        XCTAssertTrue(code.exists && code.staticTexts["go"].exists, "the code's language")
        let copyCode = code.buttons["code-copy"]
        XCTAssertEqual(copyCode.label, "拷贝代码")
        copyCode.tap()
        try waitFor("the code copied") { copyCode.label == "已拷贝" ? true : nil }
        try waitFor("ready to copy again", timeout: 5) { copyCode.label == "拷贝代码" ? true : nil }
        XCTAssertTrue(app.links["https://example.com"].exists, "a bare link, up to the Chinese text")
        // Math typeset as on the Mac, in its line and set apart: never its TeX with the marks around it.
        XCTAssertTrue(app.staticTexts["质能关系 E = mc^2 成立。"].exists, "math in the line, read out as its TeX")
        XCTAssertEqual(app.descendants(matching: .any)["math-block"].firstMatch.label, "x^2 + y^2 = z^2", "math set apart")
        // A Mermaid diagram drawn, its source a tap away, and opened large.
        let diagram = app.descendants(matching: .any)["diagram-block"].firstMatch
        let drawn = diagram.buttons["diagram-image"]
        XCTAssertTrue(drawn.waitForExistence(timeout: 30), "the diagram drawn")
        press(diagram.buttons["diagram-source"])
        XCTAssertTrue(diagram.staticTexts.matching(NSPredicate(format: "label CONTAINS %@", "flowchart LR")).firstMatch.waitForExistence(timeout: 5), "its source")
        XCTAssertFalse(drawn.exists)
        press(diagram.buttons["diagram-source"])
        XCTAssertTrue(drawn.waitForExistence(timeout: 5), "the diagram again")
        press(drawn)
        let large = app.descendants(matching: .any)["diagram-page"].firstMatch
        XCTAssertTrue(large.waitForExistence(timeout: 5), "the diagram opened large")
        press(app.buttons["完成"].firstMatch)
        try waitFor("the diagram closed", timeout: 5) { large.exists ? nil : true }
        // Two commands in a row: one folded line, opened to a row each; a row opens to its whole output.
        let row = app.buttons.containing(NSPredicate(format: "label CONTAINS %@", "seq 1 3000")).firstMatch
        XCTAssertFalse(row.exists, "folded")
        press(app.buttons["运行了 2 条命令"].firstMatch)
        XCTAssertTrue(row.waitForExistence(timeout: 5), "a row for each command")
        XCTAssertTrue(app.buttons.containing(NSPredicate(format: "label CONTAINS %@", "echo 改好了")).firstMatch.exists)
        press(row)
        let output = app.descendants(matching: .any)["tool-output"].firstMatch
        XCTAssertTrue(output.waitForExistence(timeout: 10), "its output")
        try waitFor("the whole output, read from the machine") { output.descendants(matching: .any)["2999"].exists ? true : nil }
        // A command alone is its own line, and a failed one says so.
        XCTAssertTrue(app.buttons.containing(NSPredicate(format: "label CONTAINS %@", "no-such-file")).firstMatch.exists)
        // A long-press on a reply selects in place, with Copy in the system edit menu.
        app.staticTexts["第一项"].press(forDuration: 0.8)
        XCTAssertFalse(app.buttons["选择文本"].exists)
        try editMenuItem("拷贝").tap()
    }

    func opensAtTheEnd() throws {
        _ = try control("long?title=\("长对话".addingPercentEncoding(withAllowedCharacters: .urlQueryAllowed)!)", method: "POST")
        openSession("长对话")
        XCTAssertTrue(app.descendants(matching: .any)["drawer-dim"].waitForNonExistence(timeout: 5), "the menu closed")
        // The reply's paragraphs, not the prompt above them (its lines start with "say").
        let reply = { (s: String) in self.app.staticTexts.matching(NSPredicate(format: "label BEGINSWITH %@", s)).firstMatch }
        let last = reply("这是最后一段"), first = reply("第 1 段")
        _ = last.waitForExistence(timeout: 20)
        let shot = XCTAttachment(screenshot: app.screenshot())
        shot.name = "a long conversation, opened"
        shot.lifetime = .keepAlways
        add(shot)
        try waitFor("the last message in view", timeout: 20) { last.exists && last.isHittable ? true : nil }
        sleep(2) // and still there once all of it is laid out
        XCTAssertTrue(last.isHittable, "the last message still in view")
        XCTAssertTrue(first.exists && !first.isHittable, "the first out of view")
        // Scrolled well up, a button brings it back to its end, and goes.
        let toEnd = app.buttons["to-end"]
        XCTAssertFalse(toEnd.exists, "none at the end")
        app.swipeDown()
        XCTAssertTrue(toEnd.waitForExistence(timeout: 5), "the button back to the end")
        toEnd.tap()
        try waitFor("back at the end") { last.isHittable && !toEnd.exists ? true : nil }
    }

    func archiveAndUndo() throws {
        openAllSessions()
        let row = app.descendants(matching: .any)["session-写 hello"].firstMatch
        XCTAssertTrue(row.waitForExistence(timeout: 20))
        // A long press: in the menu a swipe left closes the menu.
        row.press(forDuration: 1.0)
        app.buttons["归档"].firstMatch.tap()
        try waitFor("archived") { try self.sessionStatus("写 hello") == "archived" ? true : nil }
        let undo = app.buttons["撤销"]
        XCTAssertTrue(undo.waitForExistence(timeout: 5))
        undo.tap()
        try waitFor("unarchived") { try self.sessionStatus("写 hello") == "idle" ? true : nil }
    }

    func viewMenu() throws {
        // In the menu. By status (the default), then by date, by project.
        XCTAssertTrue(app.descendants(matching: .any)["group-已结束"].waitForExistence(timeout: 10))
        tap("view-options")
        menuItem("分组").tap()
        menuItem("按日期").tap()
        XCTAssertTrue(app.descendants(matching: .any)["group-今天"].waitForExistence(timeout: 10), "grouped by date")
        tap("view-options")
        menuItem("分组").tap()
        menuItem("按项目").tap()
        XCTAssertTrue(app.descendants(matching: .any)["group-demo"].waitForExistence(timeout: 10), "grouped by project")
        tap("view-options")
        menuItem("分组").tap()
        menuItem("按状态").tap()
        // A group's heading folds it.
        let row = app.descendants(matching: .any)["session-写 hello"].firstMatch
        XCTAssertTrue(row.waitForExistence(timeout: 10))
        tap("group-已结束")
        XCTAssertTrue(row.waitForNonExistence(timeout: 5), "folded")
        tap("group-已结束")
        XCTAssertTrue(row.waitForExistence(timeout: 5), "open again")
        // Titles alone by default; with the metadata, who sent the work to which agent; then alone again.
        XCTAssertFalse(row.label.contains("bot"), row.label)
        tap("view-options")
        menuItem("显示").tap()
        menuItem("元数据").tap()
        XCTAssertTrue(waitUntil { row.label.contains("bot") }, row.label)
        tap("view-options")
        menuItem("显示").tap()
        menuItem("元数据").tap()
        XCTAssertTrue(waitUntil { !row.label.contains("bot") }, row.label)
        tap("view-options")
        menuItem("显示").tap()
        menuItem("元数据").tap()
        XCTAssertTrue(waitUntil { row.label.contains("bot") }, row.label)
    }

    func renameAndDelete() throws {
        _ = try control("start?title=\("改个名字".addingPercentEncoding(withAllowedCharacters: .urlQueryAllowed)!)", method: "POST")
        _ = try control("start?title=\("要删的".addingPercentEncoding(withAllowedCharacters: .urlQueryAllowed)!)", method: "POST")
        // Long-press: Rename, Archive, Delete…; Rename asks for the new title.
        let row = app.descendants(matching: .any)["session-改个名字"].firstMatch
        XCTAssertTrue(row.waitForExistence(timeout: 30))
        row.press(forDuration: 1.2)
        XCTAssertTrue(app.buttons["删除…"].waitForExistence(timeout: 5))
        XCTAssertTrue(app.buttons["归档"].exists)
        XCTAssertFalse(app.buttons["重新生成标题"].exists)
        app.buttons["重命名"].tap()
        let field = app.alerts.textFields.firstMatch
        XCTAssertTrue(field.waitForExistence(timeout: 5))
        XCTAssertEqual(field.value as? String, "改个名字")
        field.tap()
        field.typeText(String(repeating: XCUIKeyboardKey.delete.rawValue, count: 8) + "新的名字")
        tapSettled(app.alerts.buttons["重命名"].firstMatch)
        try waitFor("renamed on the Mac") { (try self.control("session?title=\("改个名字".addingPercentEncoding(withAllowedCharacters: .urlQueryAllowed)!)")["title"] as? String) == "新的名字" ? true : nil }
        XCTAssertTrue(app.descendants(matching: .any)["session-新的名字"].waitForExistence(timeout: 20))
        // Long-press, Delete…: it asks first, saying what stays.
        let gone = app.descendants(matching: .any)["session-要删的"].firstMatch
        XCTAssertTrue(gone.waitForExistence(timeout: 20))
        gone.press(forDuration: 1.0)
        app.buttons["删除…"].firstMatch.tap()
        XCTAssertTrue(text("删除「要删的」？").waitForExistence(timeout: 5))
        XCTAssertTrue(text("仍保留在分支").exists)
        let confirm = app.descendants(matching: .any)["delete-confirm"].firstMatch
        if confirm.waitForExistence(timeout: 3) { press(confirm) } else { app.sheets.buttons["删除"].firstMatch.tap() }
        XCTAssertTrue(toast(containing: "已删除"))
        try waitFor("deleted on the Mac") { try self.sessionStatus("要删的") == "" ? true : nil }
        XCTAssertTrue(gone.waitForNonExistence(timeout: 10))
    }

    func diff() throws {
        openSession("写 hello")
        tap("session-info")
        // Under its environment, its context: the model it runs on; the agent tells
        // no reasoning effort, so that follows the agent's own.
        XCTAssertTrue(text("环境").waitForExistence(timeout: 10), "the environment")
        let context = text("上下文"), modelRow = text("gemini-3-pro")
        // The sheet opens half high, its rows below laid out only once in view.
        for _ in 0..<5 where !(context.exists && modelRow.exists) { app.swipeUp() }
        XCTAssertTrue(context.exists, "the context")
        XCTAssertTrue(modelRow.exists, "its model")
        XCTAssertTrue(text("推理强度").exists && text("跟随 Gemini CLI").exists, "its reasoning effort")
        XCTAssertFalse(app.buttons.matching(NSPredicate(format: "label BEGINSWITH %@", "hello.txt")).firstMatch.exists, "SessionInfo no longer embeds the diff list")
        tap("close")
        // Workspace capsule changes segment opens the changes browser sheet for the session's diff.
        let changesBtn = app.buttons["session-git-capsule-changes"].firstMatch
        XCTAssertTrue(changesBtn.waitForExistence(timeout: 20), "workspace capsule changes segment")
        changesBtn.tap()
        let file = app.buttons["changes-row-hello.txt"].firstMatch
        XCTAssertTrue(file.waitForExistence(timeout: 20), "the changed file is listed")
        file.tap()
        XCTAssertTrue(app.staticTexts.containing(NSPredicate(format: "label CONTAINS %@", "hello again")).firstMatch.waitForExistence(timeout: 10), "its diff")
        app.navigationBars.buttons.element(boundBy: 0).tap() // back to the file list
        tap("close")
    }

    func approveAgent() throws {
        showOverview()
        let code = try control("agent", method: "POST")["code"] as! String
        XCTAssertFalse(code.isEmpty)
        let verify = app.buttons["verify-pairing"]
        XCTAssertTrue(verify.waitForExistence(timeout: 30), "the request shows on the overview")
        verify.tap()
        XCTAssertTrue(text("「Cursor」想连接你的电脑").waitForExistence(timeout: 10))
        XCTAssertFalse(app.buttons["approve"].isEnabled, "no project chosen yet")
        let request = XCTAttachment(screenshot: app.screenshot())
        request.name = "agent request"
        request.lifetime = .keepAlways
        add(request)
        app.buttons["scope-projects"].tap()
        let all = app.switches["所有项目（包括以后添加的）"]
        XCTAssertTrue(all.waitForExistence(timeout: 10))
        all.switches.firstMatch.exists ? all.switches.firstMatch.tap() : all.tap()
        app.navigationBars.buttons.element(boundBy: 0).tap()
        XCTAssertTrue(text("所有项目").waitForExistence(timeout: 10), "the card shows the choice")
        XCTAssertTrue(text("所有 Agent 提供方").exists, "all coding agents, unless the owner narrows it")
        tap("scope-agents")
        let allAgents = app.switches["all-agents"]
        XCTAssertTrue(allAgents.waitForExistence(timeout: 10))
        XCTAssertEqual(allAgents.value as? String, "1", "on by default")
        allAgents.switches.firstMatch.exists ? allAgents.switches.firstMatch.tap() : allAgents.tap()
        XCTAssertTrue(app.buttons["scope-agent-gemini"].waitForExistence(timeout: 20), "an agent on the machine is listed")
        XCTAssertFalse(app.buttons["scope-agent-qoder"].exists, "one not installed is not")
        let picker = XCTAttachment(screenshot: app.screenshot())
        picker.name = "agent picker"
        picker.lifetime = .keepAlways
        add(picker)
        allAgents.switches.firstMatch.exists ? allAgents.switches.firstMatch.tap() : allAgents.tap()
        XCTAssertFalse(app.buttons["scope-agent-gemini"].waitForExistence(timeout: 2), "with all of them, nothing to pick")
        app.navigationBars.buttons.element(boundBy: 0).tap()
        XCTAssertTrue(text("所有 Agent 提供方").waitForExistence(timeout: 10), "the card shows the choice")
        tap("approve")
        XCTAssertTrue(text("「Cursor」已连接").waitForExistence(timeout: 30), "approved")
        XCTAssertTrue(app.buttons["copy-prompt"].exists, "the first task to copy")
        let connected = XCTAttachment(screenshot: app.screenshot())
        connected.name = "agent connected"
        connected.lifetime = .keepAlways
        add(connected)
        tap("close")
        try waitFor("the agent is connected") { (try self.control("agent")["connected"] as? Bool) == true ? true : nil }
        XCTAssertEqual(try control("grant?label=Cursor")["agents"] as? [String], ["*"], "all coding agents, including ones installed later")
        try narrowAgents()
    }

    /// A grant for all coding agents opens as that, and can name some instead.
    func narrowAgents() throws {
        openGrants()
        let grant = app.buttons["grant-Cursor"]
        XCTAssertTrue(grant.waitForExistence(timeout: 20))
        grant.tap()
        let change = app.buttons["change-scope"]
        for _ in 0..<5 where !change.exists { app.swipeUp() }
        tap("change-scope")
        let agents = app.buttons["scope-agents"]
        XCTAssertTrue(agents.waitForExistence(timeout: 10))
        XCTAssertTrue(agents.label.contains("所有 Agent 提供方"), agents.label)
        agents.tap()
        let allAgents = app.switches["all-agents"]
        XCTAssertTrue(allAgents.waitForExistence(timeout: 10))
        XCTAssertEqual(allAgents.value as? String, "1", "stays all")
        allAgents.switches.firstMatch.exists ? allAgents.switches.firstMatch.tap() : allAgents.tap()
        tap("scope-agent-gemini")
        app.navigationBars.buttons.element(boundBy: 0).tap()
        try waitFor("the choice stays after coming back", timeout: 10) { agents.label.contains("Gemini CLI") ? true : nil }
        app.navigationBars.buttons["保存"].tap()
        try waitFor("the grant names Gemini CLI") { (try self.control("grant?label=Cursor")["agents"] as? [String]) == ["gemini"] ? true : nil }
    }

    func renew() throws {
        let before = try control("grant?label=bot")["version"] as? Int ?? 0
        openGrants()
        let grant = app.buttons["grant-bot"]
        XCTAssertTrue(grant.waitForExistence(timeout: 20))
        grant.tap()
        let renew = app.buttons["renew"]
        for _ in 0..<5 where !renew.exists { app.swipeUp() }
        tap("renew")
        app.buttons["90 天"].tap()
        tap("renew-confirm")
        XCTAssertTrue(toast(containing: "续期 90 天"))
        try waitFor("the grant is renewed") {
            let g = try self.control("grant?label=bot")
            return (g["version"] as? Int ?? 0) > before && (g["days"] as? Int ?? 0) >= 89 ? true : nil
        }
    }

    func wake() throws {
        openGrants()
        let grant = app.buttons["grant-bot"]
        XCTAssertTrue(grant.waitForExistence(timeout: 20))
        grant.tap()
        // Not every agent can be woken: nothing to set up here until the bot asks.
        XCTAssertTrue(app.buttons["rename-agent"].waitForExistence(timeout: 20))
        for _ in 0..<3 { app.swipeUp() }
        XCTAssertTrue(app.buttons["disconnect"].waitForExistence(timeout: 10))
        XCTAssertFalse(text("新消息提醒").exists)
        // The bot asks, and its link is opened on the Mac, where its routine's URL and key show.
        _ = try control("wake", method: "POST")
        app.navigationBars.buttons.element(boundBy: 0).tap()
        grant.tap()
        let row = app.buttons["wake-"]
        for _ in 0..<5 where !row.exists { app.swipeUp() }
        XCTAssertTrue(row.waitForExistence(timeout: 20))
        XCTAssertTrue(row.label.contains("已开"), row.label)
        XCTAssertTrue(row.label.contains("叫醒 bot"), row.label)
        // Here it can be given another URL and key; a wrong key is caught by the first ring and not kept.
        let url = try control("webhook")["url"] as! String
        row.tap()
        tap("wake-replace")
        let field = app.textFields["wake-url"]
        XCTAssertTrue(field.waitForExistence(timeout: 10))
        field.tap()
        field.typeText(url)
        let key = app.textFields["wake-key"]
        key.tap()
        key.typeText("wrong")
        tap("wake-check")
        let reason = app.staticTexts["wake-reason"]
        XCTAssertTrue(reason.waitForExistence(timeout: 30))
        XCTAssertTrue(reason.label.contains("密钥不对"), reason.label)
        tap("wake-back")
        key.tap()
        key.typeText(String(repeating: XCUIKeyboardKey.delete.rawValue, count: 5) + "crsr_ok")
        tap("wake-check")
        XCTAssertTrue(app.staticTexts["wake-ok"].waitForExistence(timeout: 30))
        tap("wake-done")
        XCTAssertTrue(row.waitForExistence(timeout: 20))
        let calls = try control("webhook")["calls"] as? [String] ?? []
        XCTAssertEqual(calls, ["hermesh.check  Bearer crsr_ok", "hermesh.check  Bearer wrong", "hermesh.check  Bearer crsr_ok"])
    }

    /// On the agent's page, after wake(): its grant signed again with another name.
    func renameAgent() throws {
        let before = try control("grant?label=bot")["version"] as? Int ?? 0
        // Kept as it is: nothing to sign (the version below goes up twice, not three times).
        let rename = app.buttons["rename-agent"]
        for _ in 0..<5 where !rename.isHittable { app.swipeDown() }
        tap("rename-agent")
        XCTAssertTrue(app.alerts.textFields.firstMatch.waitForExistence(timeout: 10))
        app.alerts.buttons["重命名"].tap()
        for (from, to) in [("bot", "Grok Bot"), ("Grok Bot", "bot")] {
            for _ in 0..<5 where !rename.isHittable { app.swipeDown() }
            tap("rename-agent")
            let field = app.alerts.textFields.firstMatch
            XCTAssertTrue(field.waitForExistence(timeout: 10))
            field.coordinate(withNormalizedOffset: CGVector(dx: 0.95, dy: 0.5)).tap()
            field.typeText(String(repeating: XCUIKeyboardKey.delete.rawValue, count: from.count) + to)
            tapSettled(app.alerts.buttons["重命名"])
            XCTAssertTrue(app.navigationBars[to].waitForExistence(timeout: 30), "renamed to \(to)")
        }
        XCTAssertEqual(try control("grant?label=bot")["version"] as? Int, before + 2)
    }

    func machine() throws {
        openMachines()
        let m = app.buttons["machine-owner-mac"]
        XCTAssertTrue(m.waitForExistence(timeout: 20))
        m.tap()
        // Its page (docs/settings-environments.md §5.9): the name, its agent providers, projects, Her and storage,
        // each a page; removing at the end.
        XCTAssertTrue(app.descendants(matching: .any)["env-name"].firstMatch.waitForExistence(timeout: 20))
        XCTAssertFalse(app.descendants(matching: .any)["machine-offline"].exists, "online: nothing about reconnecting")
        reach("env-remove")
        XCTAssertTrue(app.buttons["env-remove"].exists)
        reach("env-name")
        tap("env-name")
        XCTAssertTrue(app.textFields["env-name-field"].waitForExistence(timeout: 5), "the new name asked")
        app.navigationBars.buttons.element(boundBy: 0).tap()
        tap("env-providers")
        let agent = app.buttons["agent-gemini"]
        XCTAssertTrue(agent.waitForExistence(timeout: 20), "the agent provider")
        XCTAssertTrue(agent.label.contains("已登录"), agent.label)
        app.navigationBars.buttons.element(boundBy: 0).tap()
        // Projects: the environment's, for every provider; how agents work in each set on its page.
        tap("env-projects")
        let demo = app.buttons["project-demo"]
        XCTAssertTrue(demo.waitForExistence(timeout: 20), "its project")
        demo.tap()
        tap("workspace-in-place")
        app.navigationBars.buttons.element(boundBy: 0).tap()
        try waitFor("the project works in place") { demo.label.contains("原地") ? true : nil }
        demo.tap()
        tap("workspace-worktree")
        app.navigationBars.buttons.element(boundBy: 0).tap()
        try waitFor("a separate worktree again") { demo.label.contains("独立 worktree") ? true : nil }
        // Add a Project: browse to a folder. It takes the folder's name, a
        // number added since another project has it; its new branches start
        // from one of its own branches.
        tap("add-project")
        tap("browse-folders")
        tap("folder-menu")
        app.buttons["输入路径…"].tap()
        let field = app.alerts.textFields.firstMatch
        XCTAssertTrue(field.waitForExistence(timeout: 10))
        field.typeText(try e2e("HERMESH_E2E_FOLDERS"))
        tapSettled(app.alerts.buttons["前往"])
        XCTAssertTrue(text("notes").waitForExistence(timeout: 30), "the folders there")
        tap("folder-demo")
        XCTAssertTrue(text("这是一个 git 仓库，当前分支 main").waitForExistence(timeout: 30), "a repository")
        tap("choose-folder")
        XCTAssertTrue(text("agent 里叫它「demo-2」").waitForExistence(timeout: 20), "a name of its own")
        tap("base-branch")
        app.buttons["feature"].tap()
        tap("add-project-confirm")
        XCTAssertTrue(app.buttons["project-demo-2"].waitForExistence(timeout: 30), "the project added")
        XCTAssertTrue(app.buttons["project-demo"].exists, "the project as it was")
        app.navigationBars.buttons.element(boundBy: 0).tap()
        // Storage (docs/settings-environments.md §5.7): the Mac's task worktrees, measured over its connection.
        reach("env-storage")
        tap("env-storage")
        XCTAssertTrue(app.descendants(matching: .any)["storage-summary"].firstMatch.waitForExistence(timeout: 60), "what the worktrees take")
        XCTAssertTrue(app.descendants(matching: .any).matching(NSPredicate(format: "identifier BEGINSWITH 'worktree-'")).firstMatch.waitForExistence(timeout: 30), "its tasks' worktrees")
        let shot = XCTAttachment(screenshot: app.screenshot())
        shot.name = "storage"
        shot.lifetime = .keepAlways
        add(shot)
        app.navigationBars.buttons.element(boundBy: 0).tap()
        app.navigationBars.buttons.element(boundBy: 0).tap()
    }

    func devices() throws {
        // The owner's Mac is a machine and a trusted device; this iPhone a
        // trusted device only.
        openMachines()
        let mac = app.buttons["machine-owner-mac"]
        XCTAssertTrue(mac.waitForExistence(timeout: 20))
        XCTAssertTrue(mac.label.contains("可信设备"), mac.label)
        // The trusted devices are the account's, on a page of their own, this iPhone first.
        reach("account-devices")
        tap("account-devices")
        let phone = app.descendants(matching: .any)["device-this"].firstMatch
        XCTAssertTrue(phone.waitForExistence(timeout: 20), "this iPhone")
        XCTAssertTrue(phone.label.contains("这台 iPhone"), phone.label)
        XCTAssertTrue(app.descendants(matching: .any)["device-owner-mac"].firstMatch.exists || text("可信设备").exists)
        app.navigationBars.buttons.element(boundBy: 0).tap()
    }

    func approveDevice() throws {
        showOverview()
        let asked = try control("device", method: "POST")
        let verification = asked["verification"] as! String
        let verify = app.buttons["verify-pairing"]
        XCTAssertTrue(verify.waitForExistence(timeout: 30), "the request shows on the overview")
        verify.tap()
        // A card: the computer, the code it shows to compare, Approve with Face ID.
        let code = app.descendants(matching: .any)["verification-code"].firstMatch
        XCTAssertTrue(code.waitForExistence(timeout: 10), "the code to compare")
        for g in verification.split(separator: "-") { XCTAssertTrue(code.label.contains(g), code.label) }
        XCTAssertTrue(code.label.contains("和「STUDIO-PC」上显示的一样吗"), code.label)
        // Between the two, the name of the computer the test runs on.
        let asks = text("想成为你的可信设备")
        XCTAssertTrue(asks.exists && asks.label.hasPrefix("Windows · "), asks.label)
        tap("approve")
        // Then, in the same card, the two digits it asks for.
        let digits = app.descendants(matching: .any)["match-digits"].firstMatch
        XCTAssertTrue(digits.waitForExistence(timeout: 30), "the digits")
        let d = digits.label.filter(\.isNumber)
        XCTAssertEqual(d.count, 2, digits.label)
        XCTAssertTrue(text("在「STUDIO-PC」上输入这两位数字").exists)
        XCTAssertEqual(try control("device/confirm?digits=\(d)", method: "POST")["joined"] as? Bool, true, "it took the digits")
        app.buttons["完成"].tap()
        XCTAssertTrue(digits.waitForNonExistence(timeout: 10))
    }

    func appearance() throws {
        openMenu()
        tap("account"); app.openAccountSettings()
        XCTAssertFalse(app.buttons["web-console"].exists, "a server of one's own has no web console")
        // Three small phones, as Display & Brightness has them, on a page of their own.
        tap("account-appearance")
        let system = app.buttons["appearance-system"], dark = app.buttons["appearance-dark"]
        reach("appearance-system")
        XCTAssertTrue(system.isSelected && system.label == "跟随系统", system.label)
        XCTAssertLessThan(system.frame.height, 140, "kept low")
        let shot = XCTAttachment(screenshot: app.screenshot())
        shot.name = "account"
        shot.lifetime = .keepAlways
        add(shot)
        press(dark)
        try waitFor("dark chosen") { dark.isSelected && !system.isSelected ? true : nil }
        press(system)
        try waitFor("the system's again") { system.isSelected && !dark.isSelected ? true : nil }
        app.navigationBars.buttons.element(boundBy: 0).tap()
        // Notifications are a page of their own, above appearance.
        reach("notifications")
        tap("notifications")
        XCTAssertTrue(app.switches["notify-questions"].waitForExistence(timeout: 10), "the notification settings")
        XCTAssertTrue(app.switches["notify-results"].exists && text("连接请求").exists)
        XCTAssertTrue(app.switches["notify-started"].exists && text("新任务").exists, "new tasks, off by default")
        XCTAssertEqual(app.switches["notify-started"].value as? String, "0")
        app.navigationBars.buttons.element(boundBy: 0).tap()
        // This server's MCP address, with its key, beside its connection address: on Account.
        let address = try control("mcp")["address"] as! String
        let card = app.buttons["account-card"]
        for _ in 0..<8 where !card.isHittable { app.swipeDown() }
        card.tap()
        app.swipeUp()
        let mcp = app.buttons["mcpAddress"]
        XCTAssertTrue(mcp.waitForExistence(timeout: 10), "the MCP address in the account")
        XCTAssertTrue(mcp.label.contains("MCP 地址") && mcp.label.contains(address), mcp.label)
        // At the end, together and alike: signing out and erasing everything.
        app.swipeUp()
        let erase = app.buttons["erase-everything"]
        XCTAssertTrue(erase.waitForExistence(timeout: 5) && app.buttons["退出登录…"].exists, "the buttons at the end")
        XCTAssertEqual(erase.frame.width, app.buttons["退出登录…"].frame.width, accuracy: 1, "one width")
        let end = XCTAttachment(screenshot: app.screenshot())
        end.name = "account end"
        end.lifetime = .keepAlways
        add(end)
        app.navigationBars.buttons.element(boundBy: 0).tap()
        tap("close")
    }

    func swipeOnRow() throws {
        // The page follows the finger, so the finger ends where it started on
        // the row: the row must not open as well (See All would push the sessions' page).
        for id in ["see-all"] {
            let row = app.descendants(matching: .any)[id].firstMatch
            XCTAssertTrue(row.waitForExistence(timeout: 20), id)
            // The overview is longer than the screen: the row in view first.
            for _ in 0..<4 where !row.isHittable { app.swipeUp() }
            for _ in 0..<8 where !row.isHittable { app.swipeDown() }
            row.coordinate(withNormalizedOffset: CGVector(dx: 0.2, dy: 0.5))
                .press(forDuration: 0.05, thenDragTo: row.coordinate(withNormalizedOffset: CGVector(dx: 0.9, dy: 0.5)))
            XCTAssertTrue(app.descendants(matching: .any)["drawer-dim"].waitForExistence(timeout: 5), "the menu opens from \(id)")
            app.descendants(matching: .any)["drawer-dim"].tap()
            sleep(1)
            XCTAssertTrue(app.navigationBars["概览"].exists && app.buttons["menu"].exists, "\(id) opened too")
        }
    }

    func newMenu() throws {
        tap("new")
        let code = app.buttons["输入配对码…"]
        XCTAssertTrue(code.waitForExistence(timeout: 5), "the New menu")
        XCTAssertTrue(app.buttons["连接 agent…"].exists)
        // A tap while the menu still opens is lost.
        try waitFor("the New menu, open") { code.isHittable ? true : nil }
        code.tap()
        XCTAssertTrue(app.navigationBars["输入配对码"].waitForExistence(timeout: 10), "the pairing code sheet")
        tap("close")
    }

    func addMachine() throws {
        tap("new")
        let add = app.buttons["添加环境…"]
        XCTAssertTrue(add.waitForExistence(timeout: 5), "the New menu")
        add.tap()
        // A Mac, with the app by default: the page to open on it, then this server to join.
        XCTAssertTrue(text("hermesh.io/download").waitForExistence(timeout: 10), "the download page")
        XCTAssertTrue(text("安装后打开，加入").exists, "an own server: join it from the app")
        XCTAssertFalse(text("install.sh").exists)
        let mac = XCTAttachment(screenshot: app.screenshot())
        mac.name = "add a machine, a Mac with the app"
        mac.lifetime = .keepAlways
        self.add(mac)
        app.segmentedControls.buttons["终端命令"].tap()
        XCTAssertTrue(text("install.sh | sh -s -- ").waitForExistence(timeout: 5), "the command with this server's address")
        // A Windows PC: install.ps1 in PowerShell.
        tap("system-Windows")
        XCTAssertTrue(text("install.ps1))) ").waitForExistence(timeout: 5), "the PowerShell command")
        // Linux has no app: the command only.
        tap("system-Linux")
        XCTAssertTrue(text("install.sh | sh -s -- ").waitForExistence(timeout: 5))
        XCTAssertFalse(app.segmentedControls.buttons["安装应用"].isEnabled, "no app for Linux")
        let linux = XCTAttachment(screenshot: app.screenshot())
        linux.name = "add a machine, Linux"
        linux.lifetime = .keepAlways
        self.add(linux)
        tap("close")
    }

    func mcpConnector() throws {
        let address = try control("mcp")["address"] as! String
        func shot(_ name: String) {
            let a = XCTAttachment(screenshot: app.screenshot())
            a.name = name
            a.lifetime = .keepAlways
            add(a)
        }
        tap("new")
        let connect = app.buttons["连接 agent…"]
        XCTAssertTrue(connect.waitForExistence(timeout: 5), "the New menu")
        connect.tap()
        XCTAssertTrue(text("连接你的 Agent").waitForExistence(timeout: 10), "the Connect Your Agent card")
        // The CLI first, zero trust: for Claude, picked first, that is Claude Code, the steps whole in the message.
        XCTAssertTrue(text("端到端加密 · 零信任架构").waitForExistence(timeout: 10), "what the CLI means")
        XCTAssertTrue(text("把这段话发给 Claude Code").exists)
        XCTAssertTrue(text("hermesh auth login").exists, "the steps, whole in the message")
        XCTAssertFalse(text(address).exists, "no MCP address by the CLI")
        shot("connect by the CLI")
        // A chat app runs no commands: marked, and nothing to send it this way.
        tap("agent-chatgpt")
        XCTAssertTrue(text("ChatGPT 用不了 CLI").waitForExistence(timeout: 5))
        XCTAssertFalse(text("hermesh auth login").exists, "no message for a chat app")
        shot("connect ChatGPT by the CLI")
        tap("use-mcp")
        // MCP connections are off until the owner turns them on: no address before.
        XCTAssertTrue(text("MCP 连接未开启").waitForExistence(timeout: 5))
        XCTAssertFalse(text(address).exists, "no MCP address while MCP connections are off")
        shot("MCP connections off")
        tap("mcp-turn-on")
        XCTAssertTrue(text("开启 MCP 连接？").waitForExistence(timeout: 10))
        XCTAssertTrue(text("被攻破").exists, "what a compromised server could do")
        XCTAssertFalse(app.buttons["mcp-on"].isEnabled, "not before the box is ticked")
        shot("turn on MCP connections")
        let understood = app.switches["mcp-understood"]
        understood.switches.firstMatch.exists ? understood.switches.firstMatch.tap() : understood.tap()
        tap("mcp-on")
        // Back on the card, on MCP. Claude takes a connector: this server's address, not the official one.
        XCTAssertTrue(text(address).waitForExistence(timeout: 30), "the MCP address with its key")
        XCTAssertFalse(text("https://mcp.hermesh.io/mcp").exists, "the official service's address on an own server")
        XCTAssertTrue(text("在 Claude 里添加这个连接器").exists)
        XCTAssertTrue(text("由它保管密钥").exists, "who holds the key")
        shot("connect Claude, connector")
        // Or a message to send it, one way at a time.
        app.segmentedControls.buttons["发送指令"].tap()
        XCTAssertTrue(text("把这段话发给 Claude").waitForExistence(timeout: 5))
        XCTAssertTrue(text("用 MCP 连接 Hermesh").exists)
        // Grok Bot takes no connector: the message, and the word that the CLI comes first.
        tap("agent-grok")
        XCTAssertTrue(text("把这段话发给 Grok Bot").waitForExistence(timeout: 5))
        XCTAssertFalse(app.segmentedControls.buttons["连接器"].exists, "no connector to choose")
        XCTAssertTrue(text("Grok Bot 也支持 CLI").exists)
        shot("connect Grok Bot")
        // An agent that runs commands is sent to the CLI.
        tap("agent-hermes")
        XCTAssertTrue(text("Hermes Agent 请用 CLI").waitForExistence(timeout: 5))
        tap("use-cli")
        XCTAssertTrue(text("把这段话发给 Hermes Agent").waitForExistence(timeout: 5))
        tap("close")

        // Grants: the agents by how they connect, and the switch, now on. Turning it off asks first.
        openGrants()
        XCTAssertTrue(text("CLI 连接").waitForExistence(timeout: 20), "the agents that hold their own key")
        XCTAssertTrue(app.buttons["grant-bot"].exists, "the CLI agent, as it was")
        let allowed = app.switches["mcp-allowed"]
        for _ in 0..<5 where !allowed.exists { app.swipeUp() }
        XCTAssertTrue(allowed.waitForExistence(timeout: 10), "the switch")
        XCTAssertEqual(allowed.value as? String, "1", "on, as just turned on")
        shot("grants, MCP connections on")
        allowed.switches.firstMatch.exists ? allowed.switches.firstMatch.tap() : allowed.tap()
        XCTAssertTrue(text("关闭 MCP 连接？").waitForExistence(timeout: 10))
        XCTAssertTrue(text("任何应用都不能再通过 MCP 访问你的电脑").exists, "what turning it off means")
        app.buttons["关闭"].firstMatch.tap()
        XCTAssertTrue(toast(containing: "已关闭 MCP 连接"))
        try waitFor("MCP connections are off again") { (allowed.value as? String) == "0" ? true : nil }
        XCTAssertTrue(app.buttons["grant-bot"].exists, "the CLI agent is not affected")
        shot("grants, MCP connections off")
    }

    func usage() throws {
        // The numbers are the overview's other views, at its top: Usage, then Limits. The menu has no place for them.
        openMenu()
        XCTAssertFalse(app.descendants(matching: .any)["statistics-place"].exists)
        tap("overview-place")
        XCTAssertTrue(app.descendants(matching: .any)["drawer-dim"].waitForNonExistence(timeout: 5), "the menu closed")
        let views = app.segmentedControls["overview-views"]
        XCTAssertTrue(views.waitForExistence(timeout: 20), "the overview's views")
        views.buttons["用量"].tap()
        // Today, as the machine counts it: the sessions that worked, of them those done, and their tokens.
        tap("filter-range"); tap("今天")
        let sessions = app.descendants(matching: .any)["usage-sessions"].firstMatch
        XCTAssertTrue(sessions.waitForExistence(timeout: 20))
        let big = app.descendants(matching: .any)["usage-sessions-big"].firstMatch
        try waitFor("today's work counted") { big.label.contains("个任务运行过") && !big.label.hasPrefix("0") ? true : nil }
        let worked = big.label
        XCTAssertTrue(text("完成").exists && text("工作时长").exists && text("输入").exists, "each measure's figures")
        XCTAssertTrue(app.descendants(matching: .any)["usage-tokens-big"].firstMatch.label.contains("token"))
        let shot = XCTAttachment(screenshot: app.screenshot())
        shot.name = "usage, today"
        shot.lifetime = .keepAlways
        add(shot)
        // The bars are in parts of the agents to start with (docs/overview-usage.md §6.9): Gemini CLI did all of it.
        let group = app.segmentedControls["usage-group"]
        XCTAssertTrue(group.buttons["按 Agent"].isSelected, "grouped by agent to start with")
        let part = app.buttons["usage-sessions-part-gemini"]
        XCTAssertTrue(part.waitForExistence(timeout: 10) && part.label.hasPrefix("Gemini CLI, ") && part.label.hasSuffix("100%"), part.label)
        XCTAssertTrue(app.buttons["usage-tokens-part-gemini"].label.contains("token"))
        // Tapped, a part is seen alone, and the page's number stays; a bar tapped says what it stands for.
        part.tap()
        try waitFor("Gemini CLI alone in the charts") { part.isSelected ? true : nil }
        XCTAssertEqual(big.label, worked)
        let nowMark = text("现在")
        nowMark.coordinate(withNormalizedOffset: CGVector(dx: 0.5, dy: -1.5)).tap()
        let callout = app.descendants(matching: .any)["usage-sessions-callout"].firstMatch
        XCTAssertTrue(callout.waitForExistence(timeout: 5) && callout.label.contains("个任务") && callout.label.contains("Gemini CLI"), "this hour's bar says Gemini CLI's sessions")
        let day = XCTAttachment(screenshot: app.screenshot())
        day.name = "usage, a bar picked"
        day.lifetime = .keepAlways
        add(day)
        part.tap()
        try waitFor("all the parts again") { part.isSelected ? nil : true }
        // By where: one environment worked, so its projects are the parts, and the control says so. The total has none.
        group.buttons["按项目"].tap()
        XCTAssertTrue(app.buttons["usage-sessions-part-demo"].waitForExistence(timeout: 10), "the project's part")
        group.buttons["不分组"].tap()
        XCTAssertTrue(app.buttons["usage-sessions-part-demo"].waitForNonExistence(timeout: 10), "the total is not in parts")
        group.buttons["按 Agent"].tap()
        XCTAssertTrue(part.waitForExistence(timeout: 10))
        // The filters are behind one button. The agent's menu: each coding agent that worked today, with its work
        // under it; Gemini CLI did all of it. One in force is said under the row.
        openFilter("filter-agent")
        // The menu's line, not the legend's cell (whose label goes on with its work). A menu inside the Filters
        // button's draws no second line: the work of each is the legends' when the bars are split by it.
        let gemini = app.buttons.matching(NSPredicate(format: "label == %@", "Gemini CLI")).firstMatch
        XCTAssertTrue(gemini.waitForExistence(timeout: 5), "Gemini CLI worked today")
        gemini.tap()
        let agentInForce = app.buttons["filter-in-force-agent"]
        XCTAssertTrue(agentInForce.waitForExistence(timeout: 5) && agentInForce.label.contains("Gemini CLI"), agentInForce.label)
        try waitFor("the same work, Gemini CLI's alone") { big.label == worked ? true : nil }
        // The sender's: bot sent it.
        openFilter("filter-client")
        let bot = app.buttons.matching(NSPredicate(format: "label BEGINSWITH %@", "bot")).firstMatch
        XCTAssertTrue(bot.waitForExistence(timeout: 5), "bot sent work today")
        bot.tap()
        try waitFor("bot's work") { big.label == worked ? true : nil }
        // Back to everything: each let go by its cross.
        tap("filter-in-force-client")
        tap("filter-in-force-agent")
        XCTAssertTrue(agentInForce.waitForNonExistence(timeout: 5), "no filter in force")
        // 18 weeks of tokens, today's among them; what the input counts.
        app.swipeUp()
        XCTAssertTrue(app.descendants(matching: .any)["usage-weeks"].firstMatch.exists && text("活跃天数").exists, "the weeks")
        XCTAssertTrue(app.descendants(matching: .any).matching(NSPredicate(format: "label CONTAINS %@", "输入含各提供方的缓存读写")).firstMatch.exists)
        // Limits: a card an agent; Google harnesses say no official compliant quota query is supported yet.
        views.buttons["额度"].tap()
        let limits = app.descendants(matching: .any)["limits-gemini"].firstMatch
        XCTAssertTrue(limits.waitForExistence(timeout: 10), "Gemini CLI's card")
        XCTAssertTrue(text("暂无官方合规余量查询支持").exists)
        views.buttons["实时"].tap()
        // The account sheet no longer has usage: it is Usage's last card.
        openMenu()
        tap("account"); app.openAccountSettings()
        XCTAssertTrue(app.descendants(matching: .any)["account-card"].firstMatch.waitForExistence(timeout: 20))
        XCTAssertFalse(app.descendants(matching: .any)["account-usage"].exists, "no usage in the account")
        tap("close")
        // Back on Work, where the next steps start.
        tap("overview-place")
    }

    func search() throws {
        openMenu()
        tap("search")
        // Its own page, the field at the top and focused: the states to
        // search within and the recent sessions first.
        let field = app.searchFields.firstMatch
        XCTAssertTrue(field.waitForExistence(timeout: 10), "the search page")
        let results = app.descendants(matching: .any)["session-search"].firstMatch
        XCTAssertTrue(results.waitForExistence(timeout: 10))
        XCTAssertTrue(app.descendants(matching: .any)["search-filter-status"].waitForExistence(timeout: 5), "the filter bar")
        XCTAssertTrue(results.descendants(matching: .any)["session-写 hello"].firstMatch.exists, "a recent session")
        // Status filter narrows to the failed sessions alone.
        tap("search-filter-status")
        tap("search-state-failed")
        XCTAssertTrue(text("2 个结果").waitForExistence(timeout: 10), "the failed ones")
        XCTAssertTrue(results.descendants(matching: .any)["session-崩溃"].firstMatch.exists && results.descendants(matching: .any)["session-限流"].firstMatch.exists)
        XCTAssertFalse(results.descendants(matching: .any)["session-写 hello"].firstMatch.exists, "only what matches, excluding Work under the sheet")
        cancelSearch()

        tap("search")
        XCTAssertTrue(field.waitForExistence(timeout: 10))
        sleep(1)
        field.typeText("崩溃") // live results appear immediately without suggestion overlay
        XCTAssertTrue(text("1 个结果").waitForExistence(timeout: 10))
        let result = results.descendants(matching: .any)["session-崩溃"].firstMatch
        XCTAssertTrue(result.waitForExistence(timeout: 10))
        result.tap()
        XCTAssertFalse(app.searchFields.firstMatch.exists, "the search page closes")
        XCTAssertTrue(app.descendants(matching: .any)["session-failed"].waitForExistence(timeout: 20), "the failure shows")
        // Said once, as a card: what happened to the coding agent, and who goes on.
        XCTAssertTrue(text("Gemini CLI 意外退出了").exists, "the card says what happened to the agent")
        XCTAssertTrue(text("bot 再发消息就会从这里接着做").exists, "and who goes on")
        XCTAssertFalse(text("已崩溃：").exists, "not the old red line")

        // The search is remembered, and cleared.
        openMenu()
        tap("search")
        XCTAssertTrue(text("最近搜索").waitForExistence(timeout: 10), "the recent searches")
        XCTAssertTrue(app.buttons.matching(NSPredicate(format: "label CONTAINS %@", "崩溃")).firstMatch.exists)
        tap("clear-recent")
        XCTAssertTrue(text("最近搜索").waitForNonExistence(timeout: 5), "cleared")
        cancelSearch()
    }

    /// Cancels the search, which closes its page: the button beside the
    /// field (whatever it is called).
    func cancelSearch() {
        let field = app.searchFields.firstMatch.frame
        let cancel = app.buttons.allElementsBoundByIndex.first { $0.frame.minX >= field.maxX - 2 && abs($0.frame.midY - field.midY) < 12 }
        XCTAssertNotNil(cancel, "the search's cancel button")
        cancel.map(press)
        XCTAssertTrue(app.searchFields.firstMatch.waitForNonExistence(timeout: 5), "the search page closes")
    }

    /// A conversation that can't be read yet (the relay is gone) shows the
    /// pulsing mark in the middle of the screen, not of the room the bars
    /// leave.
    func centeredLoader() throws {
        let title = "还读不到"
        _ = try control("start?title=\(title.addingPercentEncoding(withAllowedCharacters: .urlQueryAllowed)!)", method: "POST")
        showOverview()
        let row = app.descendants(matching: .any)["session-\(title)"].firstMatch
        XCTAssertTrue(row.waitForExistence(timeout: 30), "the new session on Work")
        reach(row)
        // Be ready to open it before disconnecting: menu navigation can outlast the ten-second loading state.
        _ = try control("relay?up=0", method: "POST")
        press(row)
        let loading = app.descendants(matching: .any)["loading"].firstMatch
        XCTAssertTrue(loading.waitForExistence(timeout: 10), "the conversation waits")
        let screen = app.windows.firstMatch.frame
        XCTAssertEqual(loading.frame.midY, screen.midY, accuracy: 2, "the mark in the middle of the screen: \(loading.frame) in \(screen)")
        XCTAssertEqual(loading.frame.midX, screen.midX, accuracy: 2, "the mark in the middle of the screen: \(loading.frame) in \(screen)")
        let shot = XCTAttachment(screenshot: app.screenshot())
        shot.name = "a conversation waiting"
        shot.lifetime = .keepAlways
        add(shot)
        // Once the iPhone has been away from the relay a while, the page says so.
        let unread = app.descendants(matching: .any)["session-unread"].firstMatch
        try waitFor("it says this iPhone can't reach Hermesh", timeout: 30) { unread.exists && app.staticTexts["暂时连不上 Hermesh"].exists ? true : nil }
        _ = try control("relay?up=1", method: "POST")
    }

    /// The Mac goes offline with the relay still up: a conversation read
    /// before shows with a line that says it is what was last read; one
    /// never opened says the Mac is offline instead of waiting for good, and
    /// shows once the Mac is back.
    func machineOffline() throws {
        let read = "环境离线前读过", unread = "环境离线时没读过"
        // Each says its own words, so what shows is known to be its own.
        for (title, say) in [(read, "离线前读到"), (unread, "离线时没读")] {
            let q = { (t: String) in t.addingPercentEncoding(withAllowedCharacters: .urlQueryAllowed)! }
            _ = try control("start?title=\(q(title))&say=\(q(say))", method: "POST")
        }
        openSession(read, timeout: 30)
        XCTAssertTrue(app.staticTexts["say 离线前读到"].waitForExistence(timeout: 30), "the conversation, read while the Mac is online")
        showOverview()
        XCTAssertTrue(app.descendants(matching: .any)["session-\(unread)"].waitForExistence(timeout: 30), "the other session on Work")
        openSession("还读不到") // away from it (centeredLoader's session): what was read is kept as its page goes
        _ = try control("machine?up=0", method: "POST")
        openSession(read)
        XCTAssertTrue(app.staticTexts["say 离线前读到"].waitForExistence(timeout: 5), "what was read shows")
        try waitFor("a line says it is what was last read", timeout: 60) { app.staticTexts["owner-mac 离线了，这里是上次读到的内容。"].exists ? true : nil }
        let kept = XCTAttachment(screenshot: app.screenshot())
        kept.name = "a conversation read before its machine went offline"
        kept.lifetime = .keepAlways
        add(kept)
        openSession(unread)
        let empty = app.descendants(matching: .any)["session-unread"].firstMatch
        try waitFor("it says the Mac is offline", timeout: 30) { empty.exists && app.staticTexts["owner-mac 离线了"].exists ? true : nil }
        let shot = XCTAttachment(screenshot: app.screenshot())
        shot.name = "a conversation on a machine gone offline"
        shot.lifetime = .keepAlways
        add(shot)
        // Its page: one row opens how to bring it back, the command to copy.
        openMachines()
        tap("machine-owner-mac", timeout: 20)
        tap("machine-offline", timeout: 20)
        XCTAssertTrue(text("hermeshd status").waitForExistence(timeout: 10), "the command to run there")
        let page = XCTAttachment(screenshot: app.screenshot())
        page.name = "how to reconnect a machine gone offline"
        page.lifetime = .keepAlways
        add(page)
        tap("close")
        app.navigationBars.buttons.element(boundBy: 0).tap()
        openSession(unread)
        _ = try control("machine?up=1", method: "POST")
        try waitFor("the conversation shows once the Mac is back", timeout: 90) { !empty.exists && app.staticTexts["say 离线时没读"].exists ? true : nil }
    }

    /// The relay goes away and the app is opened again: it shows what it
    /// kept at once, says it can't reach Hermesh, and catches up once the
    /// relay is back.
    func offline() throws {
        _ = try control("relay?up=0", method: "POST")
        app.terminate()
        app.launch()
        // The link map from what it kept: the agents that may use the Mac, and the Mac (its coding agents come with its status, once it is reached).
        XCTAssertTrue(app.descendants(matching: .any)["map-owner-mac"].waitForExistence(timeout: 3) && app.descendants(matching: .any)["map-bot"].exists, "what it kept shows at once")
        let line = app.descendants(matching: .any)["sync-line"].firstMatch
        XCTAssertTrue(line.waitForExistence(timeout: 5), "it says it is connecting")
        try waitFor("it says it can't reach the relay", timeout: 30) { line.exists && line.label.contains("连不上") ? true : nil }
        let bar = app.navigationBars["概览"].frame
        XCTAssertTrue(bar.contains(CGPoint(x: line.frame.midX, y: line.frame.midY)), "the sync line in the middle of the bar, not over the page: \(line.frame) in \(bar)")
        XCTAssertEqual(line.frame.midX, bar.midX, accuracy: 2, "the sync line in the middle of the bar")
        let shot = XCTAttachment(screenshot: app.screenshot())
        shot.name = "offline, what was kept"
        shot.lifetime = .keepAlways
        add(shot)
        _ = try control("relay?up=1", method: "POST")
        try waitFor("caught up once the relay is back", timeout: 90) { line.exists ? nil : true }
        let back = XCTAttachment(screenshot: app.screenshot())
        back.name = "caught up"
        back.lifetime = .keepAlways
        add(back)
    }

    /// To the home screen and back, slowly and at once, a few times: each
    /// time the app is current again, and on the way it never says its Mac
    /// can't be reached (it stayed online), nor drops the environments and
    /// their coding agents the link map showed while it reads the Mac again.
    func backAndForth() throws {
        let line = app.descendants(matching: .any)["sync-line"].firstMatch
        let unreachable = app.descendants(matching: .any)["unreachable"].firstMatch
        let agentRows = environments(with: "Gemini CLI")
        let agents = agentRows.count
        XCTAssertTrue(agents > 0, "the link map's environments with their coding agents: \(agents)")
        for away: UInt32 in [3, 0, 0, 3] {
            XCUIDevice.shared.press(.home)
            sleep(away)
            app.activate()
            XCTAssertTrue(app.wait(for: .runningForeground, timeout: 10))
            let deadline = Date().addingTimeInterval(30)
            repeat {
                XCTAssertFalse(unreachable.exists, "the Mac shown unreachable on the way back")
                XCTAssertEqual(agentRows.count, agents, "the environments and their coding agents held while the Mac is read again")
            } while line.exists && Date() < deadline
            // Foregrounding may publish its sync line just after the loop first sees it absent.
            XCTAssertTrue(line.waitForNonExistence(timeout: 30), "current again")
            XCTAssertTrue(agentRows.firstMatch.exists)
        }
        // The Notification Center pulled part way and let go: the app was
        // only inactive, and stays current.
        peekNotificationCenter()
        XCTAssertTrue(app.wait(for: .runningForeground, timeout: 10))
        let deadline = Date().addingTimeInterval(5)
        while Date() < deadline {
            XCTAssertFalse(line.exists, "current after the Notification Center")
            usleep(300_000)
        }
    }

    /// Pulls the Notification Center down a little from the top edge and
    /// lets go before it opens: the app goes inactive and back, never to the
    /// background.
    func peekNotificationCenter() {
        let top = app.coordinate(withNormalizedOffset: CGVector(dx: 0.25, dy: 0))
        top.press(forDuration: 0.05, thenDragTo: app.coordinate(withNormalizedOffset: CGVector(dx: 0.25, dy: 0.08)), withVelocity: .slow, thenHoldForDuration: 0.5)
    }

    func notification() throws {
        _ = try control("ask?title=\("要发布吗".addingPercentEncoding(withAllowedCharacters: .urlQueryAllowed)!)", method: "POST")
        XCUIDevice.shared.press(.home)
        try waitFor("the relay sends a notification") { (try self.control("pushed")["pushed"] as? Int ?? 0) > 0 ? true : nil }
        let springboard = XCUIApplication(bundleIdentifier: "com.apple.springboard")
        // On a phone the extension shows the question; a Simulator doesn't
        // run it for simulated pushes, so the generic text shows there, in
        // the Simulator's own language (the app's Chinese is only its own).
        let banner = springboard.descendants(matching: .any)
            .matching(NSPredicate(format: "label CONTAINS %@ OR label CONTAINS %@ OR label CONTAINS %@", "要发布吗", "有事需要你处理", "Something needs you")).firstMatch
        XCTAssertTrue(banner.waitForExistence(timeout: 60), "the notification arrives")
        banner.tap()
        XCTAssertTrue(app.wait(for: .runningForeground, timeout: 10))
        let panel = app.descendants(matching: .any)["question"]
        XCTAssertTrue(panel.waitForExistence(timeout: 30), "its session opens with the question")
        panel.buttons["发布"].tap()
        tap("answer")
        try waitFor("answered") { try self.sessionStatus("要发布吗") != "waiting_input" ? true : nil }
    }

    // MARK: Helpers

    /// An item of the open menu, by the start of its label (a submenu's label also says what it is set to).
    func menuItem(_ title: String) -> XCUIElement {
        // Not the list's own 显示已归档 under the menu.
        let e = app.buttons.matching(NSPredicate(format: "label BEGINSWITH %@ AND identifier != 'toggle-archived'", title)).firstMatch
        XCTAssertTrue(e.waitForExistence(timeout: 5), "no menu item \(title)")
        return e
    }

    func waitUntil(timeout: TimeInterval = 10, _ check: () -> Bool) -> Bool {
        let deadline = Date().addingTimeInterval(timeout)
        while Date() < deadline {
            if check() { return true }
            usleep(300_000)
        }
        return false
    }

    /// Text on screen that contains s.
    func text(_ s: String) -> XCUIElement {
        app.descendants(matching: .any).matching(NSPredicate(format: "label CONTAINS %@", s)).firstMatch
    }

    /// Taps an alert's button once the alert sits still. On the
    /// Simulator, typing folds the keyboard away and brings it back (since
    /// 2026-10-31), and the alert moves with it from under a tap made at
    /// once; a tap that missed leaves the alert up, and is made again.
    func tapSettled(_ e: XCUIElement) {
        for _ in 0..<3 {
            XCTAssertTrue(waitUntil {
                let at = e.frame
                usleep(800_000)
                return app.keyboards.count > 0 && e.frame == at
            }, "the alert settles")
            e.tap()
            if e.waitForNonExistence(timeout: 3) { return }
        }
        XCTFail("the alert stays up")
    }

    /// Opens one of the filters' menus, inside the Filters button's: its line leaves when the menu opens, and is
    /// tapped again if the first tap came while the outer menu still moved.
    func openFilter(_ id: String) {
        tap("filters")
        let line = app.buttons[id]
        XCTAssertTrue(line.waitForExistence(timeout: 5), "no \(id)")
        for _ in 0..<3 {
            line.tap()
            if line.waitForNonExistence(timeout: 2) { return }
        }
        XCTFail("\(id)'s menu did not open")
    }

    func tap(_ id: String, timeout: TimeInterval = 15) {
        let e = app.descendants(matching: .any)[id].firstMatch
        XCTAssertTrue(e.waitForExistence(timeout: timeout), "no \(id)")
        press(e)
    }

    /// Taps e; by its frame when XCUITest can't work out a hit point (a
    /// button on Liquid Glass).
    func press(_ e: XCUIElement) {
        if e.isHittable {
            e.tap()
        } else {
            e.coordinate(withNormalizedOffset: CGVector(dx: 0.5, dy: 0.5)).tap()
        }
    }

    func openMenu() {
        // Open already (a sheet opened from it was closed): the page behind is dimmed.
        if app.descendants(matching: .any)["drawer-dim"].isHittable { return }
        // Unwind the account's navigation stack and dismiss its sheet before opening the menu.
        for _ in 0..<10 where !app.buttons["menu"].isHittable && !app.descendants(matching: .any)["drawer-dim"].isHittable {
            let own = app.buttons["BackButton"] // a session's page draws its bar
            let back = own.exists && own.isHittable ? own : app.navigationBars.buttons.element(boundBy: 0)
            guard back.exists else { break }
            back.tap()
        }
        if app.descendants(matching: .any)["drawer-dim"].isHittable { return }
        tap("menu")
        XCTAssertTrue(app.descendants(matching: .any)["drawer"].waitForExistence(timeout: 5))
        sleep(1) // until it has slid in
    }

    /// The overview, from wherever the app is: by the menu.
    /// The link map's environments that have a coding agent (their label names them).
    func environments(with agent: String) -> XCUIElementQuery {
        app.descendants(matching: .any).matching(NSPredicate(format: "identifier BEGINSWITH 'map-' AND label CONTAINS %@", agent))
    }

    func showOverview() {
        openMenu()
        tap("overview-place")
        XCTAssertTrue(app.descendants(matching: .any)["drawer-dim"].waitForNonExistence(timeout: 5), "the menu closed")
    }

    /// Opens a session from the menu, which lists them all (docs/her-team.md §16).
    func openSession(_ title: String, timeout: TimeInterval = 15) {
        openAllSessions()
        let row = app.descendants(matching: .any)["drawer"].descendants(matching: .any)["session-\(title)"].firstMatch
        XCTAssertTrue(row.waitForExistence(timeout: timeout), "no session \(title)")
        reach(row)
        press(row)
    }

    /// The sessions: the menu, which lists them.
    func openAllSessions() {
        openMenu()
    }

    /// Machines, or the connected agents: from Settings (the menu lists sessions only).
    func openManaged(_ id: String) {
        openMenu()
        tap("account"); app.openAccountSettings()
        reach(id)
        tap(id)
        XCTAssertTrue(app.navigationBars.buttons.element(boundBy: 0).exists, "management has a way back to settings")
    }

    /// Settings, scrolled to its environments (docs/settings-environments.md §4.2).
    func openMachines() {
        openMenu()
        tap("account"); app.openAccountSettings()
        // Its last row, in sight with the rows above it (a section's header is never hittable).
        reach("add-environment")
    }
    func openGrants() { openManaged("account-grants") }

    /// Scrolls the page until an element can be tapped: down the page first, then back up.
    @nonobjc func reach(_ e: XCUIElement) {
        for _ in 0..<8 where !e.isHittable { app.swipeUp() }
        for _ in 0..<12 where !e.isHittable { app.swipeDown() }
    }

    func reach(_ id: String) {
        let e = app.descendants(matching: .any)[id].firstMatch
        // A list makes its rows as they scroll in: down the page until it is there.
        if !e.waitForExistence(timeout: 5) { for _ in 0..<8 where !e.exists { app.swipeUp() } }
        XCTAssertTrue(e.waitForExistence(timeout: 10), "no \(id)")
        reach(e)
    }

    func toast(containing text: String) -> Bool {
        app.descendants(matching: .any).matching(identifier: "toast").containing(NSPredicate(format: "label CONTAINS %@", text)).firstMatch.waitForExistence(timeout: 15)
            || app.staticTexts.containing(NSPredicate(format: "label CONTAINS %@", text)).firstMatch.waitForExistence(timeout: 2)
    }

    /// Taps button, which asks for notifications, and allows them. The tap
    /// is repeated while the button is still there (one during its
    /// appearing transition can miss). A Simulator booted for the first
    /// time keeps the request, without an alert, until SpringBoard has
    /// loaded its notification sources: two minutes and more on iOS 27.
    func allowNotifications(after button: XCUIElement) {
        let springboard = XCUIApplication(bundleIdentifier: "com.apple.springboard")
        let allow = springboard.buttons["允许"]
        let start = Date()
        var taps = 0
        while Date() < start.addingTimeInterval(240) {
            if allow.exists {
                allow.tap()
                return
            }
            if taps < 3 && Date() >= start.addingTimeInterval(Double(taps) * 8) && button.exists {
                press(button)
                taps += 1
            }
            usleep(300_000)
        }
        XCTFail("no notification permission alert")
    }

    func sessionStatus(_ title: String) throws -> String {
        try control("session?title=\(title.addingPercentEncoding(withAllowedCharacters: .urlQueryAllowed)!)")["status"] as? String ?? ""
    }

    /// A value TestIPhone hands the UI tests.
    func e2e(_ name: String) throws -> String {
        guard let v = ProcessInfo.processInfo.environment[name] else { throw XCTSkip("run by TestIPhone (\(name))") }
        return v
    }

    /// Asks the test's control server (see TestIPhone).
    func control(_ path: String, method: String = "GET") throws -> [String: Any] {
        guard let base = ProcessInfo.processInfo.environment["HERMESH_E2E_CONTROL"], let url = URL(string: "\(base)/\(path)") else {
            throw XCTSkip("run by TestIPhone (HERMESH_E2E_CONTROL)")
        }
        var req = URLRequest(url: url)
        req.httpMethod = method
        req.timeoutInterval = 60
        var out: [String: Any] = [:]
        var failure: Error?
        let done = expectation(description: path)
        URLSession.shared.dataTask(with: req) { data, response, error in
            if let response = response as? HTTPURLResponse, !(200..<300).contains(response.statusCode) {
                failure = NSError(domain: "HermeshE2EControl", code: response.statusCode,
                                  userInfo: [NSLocalizedDescriptionKey: "\(path): \(String(data: data ?? Data(), encoding: .utf8) ?? "")"])
            } else if let data, let obj = try? JSONSerialization.jsonObject(with: data) as? [String: Any] { out = obj } else { failure = error ?? URLError(.badServerResponse) }
            done.fulfill()
        }.resume()
        wait(for: [done], timeout: 70)
        if let failure { throw failure }
        return out
    }

    @discardableResult
    func waitFor<T>(_ what: String, timeout: TimeInterval = 60, _ check: () throws -> T?) throws -> T {
        let deadline = Date().addingTimeInterval(timeout)
        while Date() < deadline {
            if let v = try check() { return v }
            sleep(1)
        }
        XCTFail("timed out: \(what)")
        throw XCTSkip(what)
    }
}
