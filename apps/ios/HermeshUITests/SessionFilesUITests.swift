import XCTest

/// A coding session's files on the iPhone (docs/session-files.md §4), as the Mac shows them (session-files.spec.ts),
/// against files-mac, another machine over the relay (otherMacFiles in e2e/desktop_test.go): the files a reply links
/// are tags; a page opens on a page of its own and runs, as the reply's turn left it, the current one a tap away;
/// code opens at the line the reply named; a link to nothing is no link; a file's page pulls the folder's tree up from its
/// foot, and a file picked there opens in its place; the session's folder, from ⋯, a level at a time; on a wide screen the
/// page takes the menu's room, as a session's does, and the session has the side panel's tabs (docs/session-files.md
/// §15). Run it on an iPhone Pro and a Pro Max.
///
///     HERMESH_IPHONE_E2E=1 HERMESH_IPHONE_GREP=testSessionFiles go test ./e2e -run TestIPhone -v -timeout 40m
extension HermeshUITests {
    @objc func testSessionFiles() throws {
        XCUIDevice.shared.orientation = .portrait
        try join()
        openSession("文件预览")
        XCTAssertTrue(app.staticTexts.containing(NSPredicate(format: "label CONTAINS %@", "原型")).firstMatch.waitForExistence(timeout: 60), "the reply")

        // Explicit links are clickable tags on the first frame, before ResolveFiles answers; inline code joins once it
        // does, and missing or outside links drop theirs.
        let page = tag("docs/demo.html")
        let fileURLTag = app.links.containing(NSPredicate(format: "label CONTAINS %@", "新版")).firstMatch
        XCTAssertTrue(page.exists, "demo.html is a clickable tag at once")
        XCTAssertTrue(fileURLTag.exists, "a file:// link is a clickable tag at once")
        let lines = tag("src/lines.txt", line: 30)
        XCTAssertTrue(lines.waitForExistence(timeout: 20), "inline code that is a file is a tag")
        XCTAssertFalse(tag("gone.md").exists, "a link to nothing is no link")
        XCTAssertFalse(tag("/etc/hosts").exists, "a file outside the session's folder is no link")
        shot("files-tags")
        page.tap()
        XCTAssertTrue(app.descendants(matching: .any)["session-file-page"].firstMatch.waitForExistence(timeout: 20), "the file's page")
        let web = app.webViews.firstMatch
        XCTAssertTrue(web.staticTexts["第一版"].waitForExistence(timeout: 30), "the page as turn 1 left it")
        web.buttons["点我"].tap()
        XCTAssertTrue(web.staticTexts["点过了"].waitForExistence(timeout: 10), "its script runs")
        let bar = app.descendants(matching: .any)["file-version"].firstMatch
        XCTAssertTrue(bar.waitForExistence(timeout: 10))
        XCTAssertTrue(bar.staticTexts["这是第 1 轮结束时的版本，之后改过"].exists, "the version bar")
        shot("files-page-turn")
        // No source to switch to; an iPhone's page is the screen's already: no button to widen it. A page has no tree.
        XCTAssertFalse(app.buttons["file-source"].exists, "a page has no source button")
        XCTAssertFalse(app.buttons["file-drawer"].exists, "a page has no tree under it")
        XCTAssertFalse(app.descendants(matching: .any)["menu-hide"].exists, "nothing to widen upright")
        bar.buttons["查看当前版本"].tap()
        XCTAssertTrue(app.webViews.firstMatch.staticTexts["第二版"].waitForExistence(timeout: 30), "the current version")
        XCTAssertTrue(app.descendants(matching: .any)["file-version"].staticTexts["这是当前版本"].waitForExistence(timeout: 5))
        app.navigationBars.buttons.element(boundBy: 0).tap()

        // Turn 2's file:// link opens the page too; code opens at the line the reply named, in view.
        fileURLTag.tap()
        XCTAssertTrue(app.webViews.firstMatch.staticTexts["第二版"].waitForExistence(timeout: 30), "the file:// page")
        app.navigationBars.buttons.element(boundBy: 0).tap()

        XCTAssertTrue(lines.waitForExistence(timeout: 20), "inline code that is a file is a tag")
        lines.tap()
        let line = app.staticTexts["line 30"].firstMatch
        XCTAssertTrue(line.waitForExistence(timeout: 20), "the file's code")
        XCTAssertTrue(line.isHittable, "line 30 in view")
        shot("files-code-line")
        // ⋯: Share… and Copy Path.
        tap("file-more")
        XCTAssertTrue(app.buttons["file-share"].waitForExistence(timeout: 5), "Share…")
        tap("file-copy-path")
        // The tree at the page's foot, pulled up: the file marked; a file picked there opens in this page.
        let treeBar = app.buttons["file-drawer"]
        XCTAssertTrue(treeBar.waitForExistence(timeout: 5), "the tree's bar at the foot")
        XCTAssertGreaterThan(treeBar.frame.minY, app.frame.height * 0.8, "at the page's foot")
        treeBar.tap()
        let sheet = app.descendants(matching: .any)["file-tree-sheet"].firstMatch
        XCTAssertTrue(sheet.waitForExistence(timeout: 10), "the tree, pulled up")
        XCTAssertTrue(app.buttons["tree-src/lines.txt"].waitForExistence(timeout: 20), "opened to the file")
        XCTAssertTrue(app.buttons["tree-src/lines.txt"].isSelected, "the file marked")
        shot("files-drawer")
        tap("tree-README.md", timeout: 20)
        XCTAssertTrue(sheet.waitForNonExistence(timeout: 10), "the tree goes back down")
        XCTAssertTrue(app.navigationBars["README.md"].waitForExistence(timeout: 20), "README.md in the same page")
        XCTAssertTrue(app.staticTexts.containing(NSPredicate(format: "label CONTAINS %@", "site")).firstMatch.waitForExistence(timeout: 20), "its words")
        app.navigationBars.buttons.element(boundBy: 0).tap()
        XCTAssertTrue(tag("docs/demo.html").waitForExistence(timeout: 10), "one page back: the conversation")

        // Turn 3's external simulator screenshot renders inline once while its file:// link stays a clickable tag,
        // before/after PNGs sit side-by-side in one row, and tapping opens the full-screen blurred Lightbox.
        let shotCard = app.buttons["session-image-ios_simulator_screenshot.png"]
        let beforeCard = app.buttons["session-image-before.png"]
        let afterCard = app.buttons["session-image-after.png"]
        let shotTag = app.links.containing(NSPredicate(format: "label CONTAINS %@", "ios_simulator_screenshot.png")).firstMatch
        XCTAssertTrue(shotCard.waitForExistence(timeout: 20), "inline simulator screenshot card")
        XCTAssertEqual(app.buttons.matching(identifier: "session-image-ios_simulator_screenshot.png").count, 1, "deduplicated inline screenshot")
        XCTAssertTrue(shotTag.exists, "deduplicated file:// tag remains clickable")
        XCTAssertTrue(beforeCard.waitForExistence(timeout: 20) && afterCard.waitForExistence(timeout: 20), "comparison strip images")
        XCTAssertEqual(beforeCard.frame.minY, afterCard.frame.minY, accuracy: 8, "2-column side-by-side layout on iPhone")
        shot("files-inline-images")

        shotCard.tap()
        let lb = app.descendants(matching: .any)["session-image-lightbox"].firstMatch
        XCTAssertTrue(lb.waitForExistence(timeout: 10), "blurred Lightbox overlay")
        XCTAssertEqual(app.staticTexts["lightbox-title"].label, "ios_simulator_screenshot.png")
        XCTAssertTrue(app.staticTexts["lightbox-meta"].label.contains("1 / 3 · 120 × 260"), "Lightbox metadata")
        XCTAssertTrue(app.buttons["lightbox-more"].exists && app.buttons["lightbox-close"].exists, "only More and Close in Lightbox top bar")
        shot("files-image-lightbox")
        app.descendants(matching: .any)["lightbox-image"].firstMatch.swipeLeft()
        XCTAssertTrue(app.staticTexts["lightbox-title"].waitForExistence(timeout: 5))
        XCTAssertEqual(app.staticTexts["lightbox-title"].label, "before.png")
        app.buttons["lightbox-close"].tap()
        XCTAssertTrue(lb.waitForNonExistence(timeout: 5), "Lightbox closes")

        // The session's folder from ⋯, a level at a time: folders first; a file in one opens its page, as it is now.
        tap("session-more")
        tap("session-files")
        XCTAssertTrue(app.descendants(matching: .any)["session-folder-page"].firstMatch.waitForExistence(timeout: 20), "Project Files")
        let docs = app.buttons["folder-entry-docs"]
        XCTAssertTrue(docs.waitForExistence(timeout: 20), "the folder's entries")
        XCTAssertLessThan(docs.frame.minY, app.buttons["folder-entry-README.md"].frame.minY, "folders first")
        shot("files-folder")
        docs.tap()
        tap("folder-entry-demo.js", timeout: 20)
        XCTAssertTrue(app.staticTexts.containing(NSPredicate(format: "label CONTAINS %@", "document.title")).firstMatch.waitForExistence(timeout: 20), "demo.js as it is now")
        XCTAssertFalse(app.descendants(matching: .any)["file-version"].exists, "no version bar for a file as it is now")

        // Antigravity ````carousel```` + [!NOTE] callout + outside brain/walkthrough.md artifact preview with relative images.
        openSession("走查预览")
        let replyCallout = app.descendants(matching: .any)["markdown-callout-note"].firstMatch
        XCTAssertTrue(replyCallout.waitForExistence(timeout: 30), "parsed [!NOTE] callout")
        XCTAssertTrue(replyCallout.staticTexts.containing(NSPredicate(format: "label CONTAINS %@", "兼容 Antigravity 轮播与提示框")).firstMatch.exists, "callout text")
        XCTAssertFalse(replyCallout.staticTexts.containing(NSPredicate(format: "label CONTAINS %@", "[!NOTE]")).firstMatch.exists, "raw callout marker stripped")
        let darkSlide = app.buttons["session-image-carousel_dark.png"]
        let lightSlide = app.buttons["session-image-carousel_light.png"]
        XCTAssertTrue(darkSlide.waitForExistence(timeout: 20) && lightSlide.waitForExistence(timeout: 20), "unwrapped carousel images")
        XCTAssertEqual(darkSlide.frame.minY, lightSlide.frame.minY, accuracy: 8, "2-slide carousel side-by-side")
        let stageCounter = app.staticTexts.matching(identifier: "session-image-counter").firstMatch
        XCTAssertTrue(stageCounter.waitForExistence(timeout: 20), "4-image focus stage counter")
        XCTAssertEqual(stageCounter.label, "1 / 4")
        let thumb2 = app.buttons.matching(identifier: "session-image-thumb-2").firstMatch
        XCTAssertTrue(thumb2.waitForExistence(timeout: 10), "filmstrip thumbnail 3")
        reach(thumb2)
        thumb2.tap()
        XCTAssertTrue(waitUntil(timeout: 5) { stageCounter.label == "3 / 4" }, "filmstrip switches active stage slide")

        // 3+ portrait / ultra-long slides lay out side-by-side in an equal-height strip without a full-width empty box.
        let stripOne = app.buttons["session-image-portrait_1.png"]
        let stripTwo = app.buttons["session-image-portrait_2.png"]
        let stripLong = app.buttons["session-image-long_3.png"]
        reach(stripOne)
        XCTAssertTrue(stripOne.waitForExistence(timeout: 20) && stripTwo.waitForExistence(timeout: 20), "multi-up portrait strip cards")
        XCTAssertEqual(stripOne.frame.minY, stripTwo.frame.minY, accuracy: 8, "portrait strip cards share equal row top")
        XCTAssertLessThan(stripOne.frame.maxX, stripTwo.frame.minX + 2, "portrait strip cards sit side-by-side")
        XCTAssertLessThan(stripOne.frame.width, 160, "portrait card hugs bitmap width instead of full screen width")
        XCTAssertTrue(stripLong.waitForExistence(timeout: 15), "ultra-long card visible in strip")
        XCTAssertTrue(app.descendants(matching: .any)["session-image-long-badge"].firstMatch.exists, "ultra-long badge rendered")
        stripTwo.tap()
        XCTAssertTrue(lb.waitForExistence(timeout: 10), "tapping strip card opens Lightbox directly")
        XCTAssertEqual(app.staticTexts["lightbox-title"].label, "portrait_2.png")
        XCTAssertTrue(app.staticTexts["lightbox-meta"].label.contains("2 / 3 · 120 × 260"))
        app.buttons["lightbox-close"].tap()
        XCTAssertTrue(lb.waitForNonExistence(timeout: 5))
        let walkTag = app.links.containing(NSPredicate(format: "label CONTAINS %@", "walkthrough.md")).firstMatch
        XCTAssertTrue(walkTag.waitForExistence(timeout: 20), "outside artifact walkthrough.md tag")
        reach(walkTag)
        walkTag.tap()
        let mdPage = app.descendants(matching: .any)["file-markdown"].firstMatch
        XCTAssertTrue(mdPage.waitForExistence(timeout: 20), "walkthrough.md Markdown preview")
        let mdCallout = mdPage.descendants(matching: .any)["markdown-callout-note"].firstMatch
        XCTAssertTrue(mdCallout.waitForExistence(timeout: 20))
        XCTAssertTrue(mdCallout.staticTexts.containing(NSPredicate(format: "label CONTAINS %@", "已合并同源连线并渲染轮播对比")).firstMatch.exists)
        XCTAssertFalse(mdPage.staticTexts.containing(NSPredicate(format: "label CONTAINS %@", "[!NOTE]")).firstMatch.exists)
        let mdDark = mdPage.buttons["session-image-carousel_dark.png"]
        XCTAssertTrue(mdDark.waitForExistence(timeout: 20), "relative image inside walkthrough.md")
        reach(mdDark)
        mdDark.tap()
        XCTAssertTrue(lb.waitForExistence(timeout: 10), "Lightbox opened from Markdown preview")
        XCTAssertEqual(app.staticTexts["lightbox-title"].label, "carousel_dark.png")
        XCTAssertTrue(app.staticTexts["lightbox-meta"].label.contains("1 / 2 · 150 × 220"))
        app.buttons["lightbox-close"].tap()
        XCTAssertTrue(lb.waitForNonExistence(timeout: 5))

        // On its side, where the screen is wide (a Pro Max, iPhone Duo open), a pushed file page absorbs into the
        // session's side panel beside the conversation, the menu yielding to its rail and expanding back once hidden.
        app.terminate()
        XCUIDevice.shared.orientation = .portrait
        app.launchArguments += ["-HermeshTestTurns", "YES"]
        app.launch()
        openSession("文件预览")
        XCTAssertTrue(tag("docs/demo.html").waitForExistence(timeout: 30))
        tag("docs/demo.html").tap()
        XCTAssertTrue(app.webViews.firstMatch.staticTexts["第一版"].waitForExistence(timeout: 30))
        XCUIDevice.shared.orientation = .landscapeLeft
        defer { XCUIDevice.shared.orientation = .portrait }
        sleep(2)
        let drawer = app.descendants(matching: .any)["drawer"].firstMatch
        let rail = app.descendants(matching: .any)["rail"].firstMatch
        let widen = app.descendants(matching: .any)["menu-hide"].firstMatch
        let panel = app.descendants(matching: .any)["side-panel"].firstMatch
        if panel.waitForExistence(timeout: 5) {
            let tabs = app.descendants(matching: .any).matching(identifier: "side-panel-tab")
            XCTAssertFalse(app.descendants(matching: .any)["session-file-page"].exists, "the narrow file page popped into the side panel")
            XCTAssertTrue(rail.waitForExistence(timeout: 5), "the menu yields to its rail while the side panel is open")
            XCTAssertEqual(tabs.count, 1)
            XCTAssertTrue(panel.webViews.firstMatch.staticTexts["第一版"].waitForExistence(timeout: 30), "the page, in its tab")
            XCTAssertFalse(panel.descendants(matching: .any)["side-panel-path"].firstMatch.exists, "no redundant path bar under page tab")
            XCTAssertTrue(panel.staticTexts["demo.js 读到了"].waitForExistence(timeout: 10), "page tab uses HTML document title")
            XCTAssertTrue(tag("docs/demo.html").isHittable, "the conversation beside it")
            shot("files-panel-page")

            // Closing the tab closes the panel and elastically expands the menu beside the conversation again.
            tap("side-panel-close")
            XCTAssertTrue(panel.waitForNonExistence(timeout: 5), "the last tab closed puts the panel away")
            XCTAssertTrue(drawer.waitForExistence(timeout: 5), "the menu expands back once the panel goes")
            XCTAssertTrue(widen.waitForExistence(timeout: 5), "the menu's collapse button in the expanded sidebar")

            // The session's side panel: its button beside ⋯; opened empty, 项目文件 with sizes.
            tap("session-side-panel", timeout: 10)
            XCTAssertTrue(panel.waitForExistence(timeout: 10), "the side panel beside the conversation")
            XCTAssertTrue(rail.waitForExistence(timeout: 5), "the menu yields to its rail again")
            XCTAssertEqual(tabs.count, 1)
            XCTAssertTrue(app.buttons["tree-README.md"].waitForExistence(timeout: 20), "项目文件: the tree alone")
            tag("docs/demo.html").tap()
            XCTAssertTrue(panel.webViews.firstMatch.staticTexts["第一版"].waitForExistence(timeout: 30), "the page, in its tab")
            XCTAssertEqual(tabs.count, 2)
            // Code at its line, in a tab of its own across the panel's full width; at its foot the unified bottom
            // drawer bar pulls up the tree over the panel, and a file picked there opens in this tab and closes it.
            tag("src/lines.txt", line: 30).tap()
            XCTAssertTrue(app.staticTexts["line 30"].firstMatch.waitForExistence(timeout: 20), "code at its line")
            XCTAssertEqual(tabs.count, 3)
            let panelSheet = panel.descendants(matching: .any)["file-tree-sheet"].firstMatch
            XCTAssertFalse(panelSheet.exists, "the bottom tree drawer closed at first")
            let panelDrawerBar = panel.buttons["file-drawer"].firstMatch
            XCTAssertTrue(panelDrawerBar.waitForExistence(timeout: 5), "the tree's drawer bar at the panel's foot")
            panelDrawerBar.tap()
            XCTAssertTrue(panelSheet.waitForExistence(timeout: 10), "the bottom tree drawer over the panel")
            XCTAssertTrue(app.buttons["tree-src/lines.txt"].waitForExistence(timeout: 10), "opened to the file")
            XCTAssertTrue(app.buttons["tree-src/lines.txt"].isSelected, "the file marked")
            shot("files-panel-code-tree")
            tap("tree-README.md")
            XCTAssertTrue(panelSheet.waitForNonExistence(timeout: 10), "picking a file puts the drawer back down")
            XCTAssertTrue(panel.staticTexts.containing(NSPredicate(format: "label CONTAINS %@", "site")).firstMatch.waitForExistence(timeout: 20), "README.md in the same tab")
            XCTAssertEqual(tabs.count, 3)
            XCTAssertTrue(app.buttons["file-source"].exists, "Markdown source toggle on the tab")
            // Enlarged, it takes the page; Hide on the panel's own strip puts it away in one tap while keeping tabs.
            XCTAssertTrue(app.buttons["session-info"].isHittable, "conversation beside the panel")
            tap("side-panel-max")
            XCTAssertTrue(waitUntil(timeout: 5) { !app.buttons["session-info"].isHittable }, "the panel takes the page")
            shot("files-panel-max")
            if app.buttons["side-panel-hide"].exists {
                tap("side-panel-hide")
                XCTAssertTrue(panel.waitForNonExistence(timeout: 5), "one-tap hide from enlarged panel")
                XCTAssertTrue(drawer.waitForExistence(timeout: 5), "the menu expands back when the panel hides")
                XCTAssertTrue(waitUntil(timeout: 5) { app.buttons["session-info"].isHittable }, "conversation back")
                tap("session-side-panel")
                XCTAssertTrue(panel.waitForExistence(timeout: 5), "reopened with all tabs preserved")
                XCTAssertTrue(rail.waitForExistence(timeout: 5), "the menu yields to its rail again")
                XCTAssertEqual(tabs.count, 3)
                XCTAssertTrue(waitUntil(timeout: 5) { app.buttons["session-info"].isHittable }, "split view restored")
            } else {
                tap("side-panel-max")
                XCTAssertTrue(waitUntil(timeout: 5) { app.buttons["session-info"].isHittable }, "beside the conversation again")
            }
            // Swiping right from the panel's leading edge puts it away too, and expands the menu back.
            let grip = app.descendants(matching: .any)["side-panel-edge-grip"].firstMatch
            if grip.waitForExistence(timeout: 5) {
                let start = grip.coordinate(withNormalizedOffset: CGVector(dx: 0.5, dy: 0.5))
                start.press(forDuration: 0.05, thenDragTo: start.withOffset(CGVector(dx: 160, dy: 0)), withVelocity: 400, thenHoldForDuration: 0.05)
                XCTAssertTrue(panel.waitForNonExistence(timeout: 5), "put away by edge swipe")
            } else {
                tap("session-side-panel")
                XCTAssertTrue(panel.waitForNonExistence(timeout: 5), "put away")
            }
            XCTAssertTrue(drawer.waitForExistence(timeout: 5), "the menu expands back after edge-swipe dismiss")
        } else {
            XCTAssertFalse(widen.exists, "no wide screen here: nothing to widen")
        }
    }

    @objc func testSessionChanges() throws {
        XCUIDevice.shared.orientation = .portrait
        try join()
        openSession("历史回放验证")
        XCTAssertTrue(app.staticTexts.containing(NSPredicate(format: "label CONTAINS %@", "已按照定稿方案")).firstMatch.waitForExistence(timeout: 60), "Turn 4 reply")
        XCTAssertEqual(app.buttons.matching(identifier: "turn-changes-btn").count, 0, "per-turn change footnotes retired")
        let capsuleBranch = app.buttons["session-git-capsule-branch"].firstMatch
        let capsuleChanges = app.buttons["session-git-capsule-changes"].firstMatch
        XCTAssertTrue(capsuleBranch.waitForExistence(timeout: 15), "workspace capsule branch segment")
        XCTAssertTrue(capsuleChanges.waitForExistence(timeout: 15), "workspace capsule changes segment")
        let t3Deliverable = app.buttons["reply-deliverable-session-changes.md"].firstMatch
        reach(t3Deliverable)
        XCTAssertTrue(t3Deliverable.waitForExistence(timeout: 15), "Turn 3 explicit Markdown deliverable")
        let htmlDeliverables = app.buttons.matching(identifier: "reply-deliverable-message-copy-actions-demo.html")
        XCTAssertTrue(htmlDeliverables.containing(NSPredicate(format: "label CONTAINS %@", "定稿方案原型")).firstMatch.waitForExistence(timeout: 15), "Turn 3 HTML <title> deliverable")
        XCTAssertFalse(app.buttons["reply-deliverable-AGENTS.md"].exists, "AGENTS.md excluded from deliverables")
        XCTAssertFalse(app.buttons["reply-deliverable-architecture.md"].exists, "unchanged architecture.md excluded from deliverables")
        shot("changes-iphone-chat")

        // The branch card pops up over the tail pill: uncommitted changes go all the way to a pull request by default;
        // project files live in the page's ⋯ menu, so the card has no row for them.
        reach(capsuleBranch)
        capsuleBranch.tap()
        let gitCard = app.descendants(matching: .any)["session-git-popover"].firstMatch
        XCTAssertTrue(gitCard.waitForExistence(timeout: 10), "branch card opens")
        let primaryAction = app.buttons["session-git-action-primary"].firstMatch
        XCTAssertTrue(primaryAction.waitForExistence(timeout: 10), "delivery button")
        XCTAssertEqual(primaryAction.label, "提交、推送并创建 PR")
        XCTAssertTrue(app.buttons["session-git-action-more"].exists, "menu of the other delivery actions")
        XCTAssertFalse(app.buttons["session-git-open-files"].exists, "no project files row")
        shot("changes-iphone-git-card")
        let dismiss = app.otherElements["PopoverDismissRegion"].firstMatch
        if dismiss.exists { dismiss.tap() } else { app.coordinate(withNormalizedOffset: CGVector(dx: 0.5, dy: 0.15)).tap() }
        XCTAssertTrue(gitCard.waitForNonExistence(timeout: 10), "branch card closes")

        capsuleChanges.tap()
        let changesBrowser = app.descendants(matching: .any)["session-changes-browser"].firstMatch
        XCTAssertTrue(changesBrowser.waitForExistence(timeout: 15), "SessionChangesSheet opens")
        XCTAssertTrue(app.buttons["本次（4）"].waitForExistence(timeout: 10), "This turn (4) segment")
        XCTAssertTrue(app.buttons["全部（7）"].waitForExistence(timeout: 10), "All (7) segment")
        XCTAssertTrue(app.buttons["changes-row-AGENTS.md"].waitForExistence(timeout: 10), "All (7) shows cumulative changes by default")
        app.buttons["本次（4）"].tap()
        let filesGoRow = app.buttons["changes-row-internal/kernel/files.go"].firstMatch
        XCTAssertTrue(filesGoRow.waitForExistence(timeout: 10), "Turn 4 file row in directory group")
        shot("changes-iphone-sheet")
        filesGoRow.tap()
        XCTAssertTrue(app.staticTexts.containing(NSPredicate(format: "label CONTAINS %@", "ExtractHTMLTitle")).firstMatch.waitForExistence(timeout: 15), "SingleFileDiffPage renders diff")
        shot("changes-iphone-diff")
        app.navigationBars.buttons.element(boundBy: 0).tap()
        XCTAssertTrue(changesBrowser.waitForExistence(timeout: 10), "back to changes sheet")
        if app.navigationBars.buttons.count > 0 {
            app.navigationBars.buttons.element(boundBy: app.navigationBars.buttons.count - 1).tap()
        } else {
            changesBrowser.swipeDown(velocity: .fast)
        }
        XCTAssertTrue(changesBrowser.waitForNonExistence(timeout: 10), "SessionChangesSheet closes")
    }

    /// A reply's tag, by the file it opens (its words are the reply's).
    private func tag(_ path: String, line: Int? = nil) -> XCUIElement {
        app.links.matching(NSPredicate(format: "identifier ENDSWITH %@", "p=\(path)" + (line.map { "&l=\($0)" } ?? ""))).firstMatch
    }

    private func shot(_ name: String) {
        // The whole screen: on its side, the app's own screenshot comes out turned and cut.
        let a = XCTAttachment(screenshot: XCUIScreen.main.screenshot())
        a.name = name
        a.lifetime = .keepAlways
        add(a)
    }
}
