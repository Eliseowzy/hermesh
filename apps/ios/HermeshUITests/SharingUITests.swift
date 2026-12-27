import XCTest

/// Sharing a session with another person to observe (docs/collaboration.md §3), in the demo's sharing scenario
/// (-DemoSharing, DemoSharing.swift): the owner's share panel, an invite opened here, a session someone shares with
/// this owner, and Settings › Sharing.
final class SharingUITests: XCTestCase {
    let app = XCUIApplication()

    override func setUp() {
        continueAfterFailure = false
        // Each test sees the nickname said once, whatever an earlier one accepted.
        app.launchArguments = ["-DemoSharing", "-share.nickShown", "NO", "-AppleLanguages", "(zh-Hans)", "-AppleLocale", "zh_CN"]
    }

    /// The owner's side: someone asking to observe, approved from Needs You; an invite link made after the
    /// nickname is said once; someone removed.
    func testOwnerSharesASession() {
        app.launch()
        enter()
        XCTAssertTrue(app.descendants(matching: .any)["need-share-request"].waitForExistence(timeout: 15), "someone asking to observe, on Work")
        shot("owner-needs")
        tap("share-request-review")
        XCTAssertTrue(element("share-panel").waitForExistence(timeout: 10))
        XCTAssertEqual(all("share-person").count, 1, "shared with one person")
        XCTAssertTrue(element("share-request").exists && element("share-emailed").exists)
        XCTAssertTrue(element("share-email").exists, "invites by email")
        XCTAssertLessThan(element("share-request").frame.minY, element("share-person").frame.minY, "who waits for an answer comes first")
        shot("owner-panel")

        // One menu of three roles; picking another moves nothing below it.
        let y = element("share-email").frame.minY
        tap("share-invite-role")
        shot("owner-roles")
        menuItem("协作者 · 直接发送").tap()
        XCTAssertTrue(waitLabel("share-invite-role", "协作者 · 直接发送"))
        XCTAssertEqual(element("share-email").frame.minY, y, accuracy: 0.5)
        shot("owner-direct")

        // The last one waiting confirmed: the panel closes, and the page says who it is shared with now.
        tap("share-approve")
        approved("owner-approved")
        XCTAssertFalse(element("need-share-request").exists, "nothing left to answer")

        openMenu()
        labelled("添加欢迎页面").tap()
        tap("share-faces")
        tap("share-manage")
        XCTAssertTrue(element("share-panel").waitForExistence(timeout: 10))
        XCTAssertEqual(all("share-person").count, 2, "the one asking is now shared with")

        tap("share-invite")
        XCTAssertTrue(element("share-nick").waitForExistence(timeout: 10), "the first invite says the nickname they see")
        shot("owner-nickname")
        tap("share-nick-go")
        XCTAssertTrue(element("share-link").waitForExistence(timeout: 10))
        XCTAssertEqual(element("share-link").label, "已拷贝邀请链接")
        tap("share-qr")
        shot("owner-link")
        tap("share-qr")

        tap("share-withdraw")
        XCTAssertTrue(element("share-emailed").waitForNonExistence(timeout: 10), "the invite by email withdrawn")
        all("share-role-menu").firstMatch.tap()
        tap("share-revoke")
        tapAlert("停止共享")
        XCTAssertTrue(waitCount("share-person", 1), "one stopped")
        tap("share-done")
        XCTAssertTrue(element("share-panel").waitForNonExistence(timeout: 10))
    }

    /// A session shared as a web page (docs/session-web-share.md): what making a link means, someone asking to see it
    /// from Needs You, the list, everyone, and stopping.
    func testOwnerSharesAWebPage() {
        app.launchArguments = ["-DemoPublish", "-AppleLanguages", "(zh-Hans)", "-AppleLocale", "zh_CN"]
        app.launch()
        tap("try-demo")
        openMenu()
        labelled("添加欢迎页面").tap()
        tap("session-more")
        tap("session-publish")
        XCTAssertTrue(waitLabel("publish-notice", "名单里的人能查看"))
        shot("web-new")
        app.segmentedControls.buttons["所有人"].tap()
        XCTAssertTrue(waitLabel("publish-notice", "有链接的任何人都能查看"), "what making it means, for whom it is made")
        app.segmentedControls.buttons["指定的人"].tap()
        tap("publish-create")
        XCTAssertTrue(waitLabel("publish-url", "hermesh.io/share/"))
        XCTAssertTrue(element("publish-ask").waitForExistence(timeout: 10))
        XCTAssertFalse(element("publish-update").exists, "just made: nothing newer")
        shot("web-made")
        tap("publish-done")

        // Who asks is among what needs the owner, and answered in the panel.
        openMenu()
        tap("overview-place")
        XCTAssertTrue(element("need-page-ask").waitForExistence(timeout: 10))
        shot("web-needs")
        tap("page-ask-review")
        tap("publish-allow")
        XCTAssertTrue(waitCount("publish-viewer", 1) && !element("publish-ask").exists)

        // The owner's own address is refused, in the app's words; another is added.
        tap("publish-email")
        element("publish-email").typeText("demo@example.com")
        tap("publish-add")
        XCTAssertTrue(waitLabel("publish-error", "不能添加这个邮箱"))
        tap("publish-email")
        element("publish-email").typeText(String(repeating: XCUIKeyboardKey.delete.rawValue, count: 20) + "lin@example.com")
        tap("publish-add")
        XCTAssertTrue(waitCount("publish-viewer", 2))
        shot("web-list")

        app.segmentedControls.buttons["所有人"].tap()
        tapAlert("所有人可见")
        XCTAssertTrue(element("publish-email").waitForNonExistence(timeout: 10), "no list while everyone may see it")
        shot("web-public")
        tap("publish-stop")
        tapAlert("停止分享")
        XCTAssertTrue(element("publish-panel").waitForNonExistence(timeout: 10))
        XCTAssertFalse(element("need-page-ask").exists)
    }

    /// On the owner's own server both entries stay, and say what they need.
    func testOwnServerSaysWhatSharingNeeds() {
        app.launchArguments = ["-DemoOwnServer", "-AppleLanguages", "(zh-Hans)", "-AppleLocale", "zh_CN"]
        app.launch()
        tap("try-demo")
        openMenu()
        labelled("添加欢迎页面").tap()
        for (entry, words) in [("session-publish", "服务器能读取"), ("session-share", "端到端加密")] {
            tap("session-more")
            tap(entry)
            XCTAssertTrue(waitLabel("official-only", words))
            XCTAssertTrue(element("official-learn").exists)
            shot("own-server-\(entry)")
            tap("official-done")
            XCTAssertTrue(element("official-only").waitForNonExistence(timeout: 10))
        }
    }

    /// The observer's side: an invite by email accepted, the shared session in the menu, watched only, who is here,
    /// and leaving it.
    func testObserverWatchesASession() {
        app.launch()
        enter()
        XCTAssertTrue(element("need-share-invite").waitForExistence(timeout: 15), "an invite to observe, on Work")
        tap("share-invite-review")
        XCTAssertTrue(element("share-accept").waitForExistence(timeout: 10))
        shot("observer-accept")
        tap("share-accept-go")
        XCTAssertTrue(element("share-accepted").waitForExistence(timeout: 10))
        shot("observer-waiting")
        tap("share-accepted-ok")

        openMenu()
        XCTAssertTrue(element("shared-demo-shared-session").waitForExistence(timeout: 10), "Shared with Me, in the menu")
        XCTAssertEqual(all("shared-pending").count, 2, "the invite accepted waits for its owner, with the one before it")
        shot("observer-menu")
        tap("shared-demo-shared-session")

        XCTAssertTrue(element("observer-bar").waitForExistence(timeout: 15), "the composer's place says it can only be watched")
        XCTAssertTrue(element("observer-request").waitForExistence(timeout: 10), "its question, waiting for its owner")
        XCTAssertFalse(element("prompt-sender").exists, "no composer")
        XCTAssertFalse(app.buttons["answer"].isEnabled, "the question can't be answered here")
        shot("observer-session")

        tap("share-faces")
        XCTAssertTrue(element("share-who").waitForExistence(timeout: 10))
        XCTAssertEqual(all("share-who-person").count, 2, "its owner and the other observer, not this one")
        XCTAssertTrue(element("share-who-person").label.contains("拥有者"), element("share-who-person").label)
        XCTAssertFalse(element("share-manage").exists, "nothing to manage")
        // Over the bar at the foot, all of it on screen.
        XCTAssertLessThan(element("share-who").frame.maxY, element("share-faces").frame.midY)
        shot("observer-who")
        away()
        XCTAssertTrue(element("share-who").waitForNonExistence(timeout: 10))

        tap("session-more")
        XCTAssertTrue(element("share-remove").waitForExistence(timeout: 10))
        XCTAssertFalse(element("session-share").exists, "nothing of the owner's menu")
        shot("observer-more")
        tap("share-remove")
        tapAlert("移除")
        XCTAssertTrue(element("observer-bar").waitForNonExistence(timeout: 10), "left the session")
        XCTAssertFalse(element("share-gone").exists, "leaving it is no news")
    }

    /// Its owner stops sharing the session while it is open (-DemoSharingRevoke: three seconds after it opens).
    func testOwnerStopsSharing() {
        app.launchArguments.append("-DemoSharingRevoke")
        app.launch()
        tap("try-demo")
        openMenu()
        tap("shared-demo-shared-session")
        XCTAssertTrue(element("observer-bar").waitForExistence(timeout: 15))
        XCTAssertTrue(element("share-gone").waitForExistence(timeout: 20), "the page says so")
        shot("observer-gone")
    }

    /// Its owner archived the shared session (-DemoSharingArchived): the page says so, with nothing to unarchive it.
    /// Deleting one's own shared session says how many people lose it.
    func testArchivedAndDeleted() {
        app.launchArguments.append("-DemoSharingArchived")
        app.launch()
        tap("try-demo")
        openMenu()
        tap("shared-demo-shared-session")
        XCTAssertTrue(labelled("Alex Kim 已归档这个会话").exists)
        XCTAssertFalse(app.buttons["取消归档"].exists, "only its owner unarchives it")
        shot("observer-archived")

        openMenu()
        labelled("添加欢迎页面").tap()
        tap("session-more")
        app.buttons.matching(NSPredicate(format: "label BEGINSWITH %@", "删除")).firstMatch.tap()
        XCTAssertTrue(element("delete-confirm").waitForExistence(timeout: 10))
        XCTAssertTrue(app.staticTexts.matching(NSPredicate(format: "label CONTAINS %@", "1 位协作者将无法再查看。")).firstMatch.exists)
        shot("owner-delete")
    }

    /// A session on a machine too old to be observed (-DemoSharingOutdated): the panel says to update it, and
    /// offers no invite.
    func testOutdatedMachineOffersNoInvite() {
        app.launchArguments.append("-DemoSharingOutdated")
        app.launch()
        enter()
        tap("share-request-review")
        XCTAssertTrue(element("share-outdated").waitForExistence(timeout: 10), "the panel says to update the machine")
        shot("owner-outdated")
        XCTAssertFalse(element("share-invite").exists, "no invite link")
        XCTAssertFalse(element("share-email").exists, "no invite by email")
        XCTAssertTrue(element("share-person").exists, "who it is shared with, as before")
    }

    /// A share notice tapped: an accepted invite opens its share panel, an email invite the accept sheet.
    func testShareNoticeOpensItsPage() {
        app.launchArguments += ["-DemoShareNotice", "offer-sam"]
        app.launch()
        tap("try-demo")
        XCTAssertTrue(element("share-approve").waitForExistence(timeout: 15), "the share panel with Sam's invite to confirm")
        tap("share-approve")
        approved("notice-approved")
        app.terminate()
        app.launchArguments = app.launchArguments.dropLast(2) + ["-DemoShareNotice", "offer-mo"]
        app.launch()
        tap("try-demo")
        XCTAssertTrue(element("share-accept").waitForExistence(timeout: 15), "the accept sheet for Mo's invite")
    }

    /// What the share panel did is said over the panel, not on the page it covers.
    func testSharePanelSaysWhatItDid() {
        app.launchArguments += ["-DemoShareNotice", "offer-sam"]
        app.launch()
        tap("try-demo")
        XCTAssertTrue(element("share-email").waitForExistence(timeout: 15))
        invite("kim@example.com")
        XCTAssertTrue(said("已发送邀请到 kim@example.com"))
        shot("said-invited")
        invite("kim@example.com")
        XCTAssertTrue(said("已经邀请过 kim@example.com，对方还没有接受"))
        shot("said-already")
        tap("share-decline")
        XCTAssertTrue(said("已拒绝 Sam Lee 的请求"))
        XCTAssertTrue(element("share-panel").exists, "declining leaves the panel open")
    }

    /// Settings › Sharing: the nickname, what this owner shares by person, and what is shared with it.
    func testSharingSettings() {
        app.launch()
        tap("try-demo")
        openMenu()
        tap("account")
        app.openAccountSettings()
        tap("account-sharing")
        XCTAssertTrue(element("nickname-row").waitForExistence(timeout: 10))
        shot("settings-sharing")
        XCTAssertTrue(element("sharing-share").exists, "what this owner shares")
        XCTAssertTrue(element("sharing-with-me").exists, "what is shared with it")
    }

    /// Collaborators (-DemoCollab, docs/collaboration-collaborator.md §3): the owner finds a waiting message by its
    /// count, sends it and changes the person's role; a collaborator submits a message, which waits, then edits and
    /// withdraws it.
    func testCollaborators() {
        app.launchArguments.append("-DemoCollab")
        app.launch()
        tap("try-demo")
        openMenu()
        XCTAssertTrue(element("row-proposals").waitForExistence(timeout: 15), "the session counts its waiting message")
        shot("collab-menu")
        labelled("添加欢迎页面").tap()
        XCTAssertTrue(element("proposals").waitForExistence(timeout: 15), "Lin's message waits for the owner")
        XCTAssertTrue(all("message-byline").allElementsBoundByIndex.contains { $0.label.contains("Lin Chen") }, "who wrote it")
        tap("proposal")
        XCTAssertTrue(element("proposal-send").waitForExistence(timeout: 10))
        shot("collab-owner-waiting")
        tap("proposal-send")
        XCTAssertTrue(element("proposals").waitForNonExistence(timeout: 10), "sent")
        XCTAssertTrue(waitCount("message-byline", 2), "the sent message says who wrote it")

        // The faces say who is here, and only from there the panel opens.
        tap("share-faces")
        XCTAssertTrue(element("share-who").waitForExistence(timeout: 10))
        XCTAssertEqual(all("share-who-person").count, 1)
        XCTAssertTrue(element("share-who-person").label.contains("协作者 · 需确认"), element("share-who-person").label)
        XCTAssertTrue(element("share-manage").label.contains("1 个待确认"), element("share-manage").label)
        shot("collab-owner-who")
        tap("share-manage")
        XCTAssertTrue(element("share-role-menu").waitForExistence(timeout: 10))
        XCTAssertTrue(element("share-role-menu").label.contains("协作者 · 需确认"), element("share-role-menu").label)
        tap("share-role-menu")
        labelled("观察者").tap()
        XCTAssertTrue(waitLabel("share-role-menu", "观察者"), "Lin is now an observer")
        shot("collab-owner-panel")
        tap("share-done")

        openMenu()
        tap("shared-demo-shared-session")
        XCTAssertTrue(element("collab-note").waitForExistence(timeout: 15), "a collaborator's messages wait for Alex")
        XCTAssertFalse(element("observer-bar").exists, "not only watching")
        tap("share-faces")
        XCTAssertTrue(element("share-who-person").waitForExistence(timeout: 10), "who is here, for a collaborator too")
        shot("collab-who")
        away()
        XCTAssertTrue(element("share-who").waitForNonExistence(timeout: 10))
        tap("session-more")
        XCTAssertTrue(element("observer-changes").waitForExistence(timeout: 10), "the code changes, in the menu")
        shot("collab-more")
        away()
        XCTAssertTrue(all("message-byline").allElementsBoundByIndex.contains { $0.label.contains("Alex Kim") }, "the owner's message names Alex")
        tap("thread-composer")
        app.typeText("Check the sign-out page too.")
        tap("thread-send")
        XCTAssertTrue(element("proposals").waitForExistence(timeout: 10), "the message waits")
        shot("collab-waiting")
        tap("proposal")
        tap("proposal-edit")
        app.typeText(" Thanks.")
        tap("thread-send")
        XCTAssertTrue(element("proposal-text").waitForExistence(timeout: 10))
        XCTAssertTrue(waitLabel("proposal-text", "Thanks."), "saved as its next version")
        tap("proposal-withdraw")
        XCTAssertTrue(element("proposals").waitForNonExistence(timeout: 10), "withdrawn")
    }

    // MARK: Helpers

    private func labelled(_ prefix: String) -> XCUIElement {
        let e = app.descendants(matching: .any).matching(NSPredicate(format: "label BEGINSWITH %@", prefix)).firstMatch
        XCTAssertTrue(e.waitForExistence(timeout: 10), prefix)
        return e
    }

    private func waitLabel(_ id: String, _ text: String) -> Bool {
        let deadline = Date().addingTimeInterval(10)
        while Date() < deadline {
            if element(id).label.contains(text) { return true }
            RunLoop.current.run(until: Date().addingTimeInterval(0.25))
        }
        return false
    }

    private func invite(_ email: String) {
        tap("share-email")
        app.typeText(email)
        tap("share-email-go")
        // Asked each time here: the launch argument keeps the nickname unsaid.
        tap("share-nick-go")
    }

    /// A toast that can be seen: one under a sheet can't be touched.
    private func said(_ text: String) -> Bool {
        let toasts = app.staticTexts.matching(NSPredicate(format: "label == %@", text))
        let deadline = Date().addingTimeInterval(10)
        while Date() < deadline {
            if toasts.allElementsBoundByIndex.contains(where: { $0.exists && $0.isHittable }) { return true }
            RunLoop.current.run(until: Date().addingTimeInterval(0.1))
        }
        return false
    }

    /// Sam's request confirmed: the panel closes over what says so, which is there for two seconds, so looked for first.
    private func approved(_ name: String) {
        XCTAssertTrue(app.staticTexts["已共享给 Sam Lee"].waitForExistence(timeout: 10), "the page says who it is shared with")
        shot(name)
        XCTAssertTrue(element("share-panel").waitForNonExistence(timeout: 10), "nothing left to confirm")
    }

    private func menuItem(_ prefix: String) -> XCUIElement {
        let e = app.buttons.matching(NSPredicate(format: "label BEGINSWITH %@", prefix)).allElementsBoundByIndex.last { $0.isHittable }
        XCTAssertNotNil(e, prefix)
        return e ?? app.buttons[prefix]
    }

    /// A touch outside a popover or a menu, which closes it.
    private func away() { app.coordinate(withNormalizedOffset: CGVector(dx: 0.5, dy: 0.6)).tap() }

    private func enter() {
        tap("try-demo")
        openMenu()
        tap("overview-place")
    }

    /// The menu: beside the page on a wide iPad, behind its button elsewhere.
    private func openMenu() {
        if app.buttons["menu"].waitForExistence(timeout: 5), app.buttons["menu"].isHittable { app.buttons["menu"].tap() }
    }

    private func element(_ id: String) -> XCUIElement { app.descendants(matching: .any)[id].firstMatch }

    private func all(_ id: String) -> XCUIElementQuery { app.descendants(matching: .any).matching(identifier: id) }

    private func waitCount(_ id: String, _ n: Int) -> Bool {
        let deadline = Date().addingTimeInterval(10)
        while Date() < deadline {
            if all(id).count == n { return true }
            RunLoop.current.run(until: Date().addingTimeInterval(0.25))
        }
        return false
    }

    private func tapAlert(_ title: String) {
        let button = app.alerts.buttons[title].firstMatch
        XCTAssertTrue(button.waitForExistence(timeout: 10), title)
        button.tap()
    }

    private func shot(_ name: String) {
        let s = XCTAttachment(screenshot: app.screenshot())
        s.name = name
        s.lifetime = .keepAlways
        add(s)
    }

    private func tap(_ identifier: String) {
        let all = all(identifier)
        XCTAssertTrue(all.firstMatch.waitForExistence(timeout: 20), identifier)
        let deadline = Date().addingTimeInterval(5)
        var front = all.allElementsBoundByIndex.first { $0.isHittable }
        while front == nil && Date() < deadline {
            RunLoop.current.run(until: Date().addingTimeInterval(0.25))
            front = all.allElementsBoundByIndex.first { $0.isHittable }
        }
        (front ?? all.firstMatch).tap()
    }
}
