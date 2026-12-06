import XCTest

/// Regression tests for iPhone session detail (Overview / Progress -> Session Detail & Drawer -> Session Detail):
/// 1. Session Info omits the unreliable "Turns" row while keeping underlying turnCount data intact.
/// 2. Long history opens positioned at the bottom latest content.
/// 3. Delayed multi-batch history waits for loading & layout completion, then positions at the bottom.
/// 4. Re-entering and switching between sessions always positions at the bottom of the target session.
/// 5. Streaming updates follow the bottom when at the bottom, and never steal scroll position once the user scrolls up.
///
///     xcodebuild test -project apps/ios/Hermesh.xcodeproj -scheme Hermesh \
///         -destination 'platform=iOS Simulator,name=…' -only-testing:HermeshUITests/SessionDetailUITests
final class SessionDetailUITests: XCTestCase {
    let app = XCUIApplication()

    override func setUp() {
        continueAfterFailure = false
        if name.contains("testSwitchingHeavySessionsNeverRendersBlank")
            || name.contains("testPaginationAndNoCompletedReplayOnSwitchAndReentry")
            || name.contains("testLightboxSaveToPhotosDoesNotCrash") {
            return
        }
        app.launchArguments = [
            "-AppleLanguages", "(en)",
            "-AppleLocale", "en_US",
            "-DemoSessionDetailRegression",
        ]
        app.launch()
        let tryDemo = app.buttons["try-demo"]
        XCTAssertTrue(tryDemo.waitForExistence(timeout: 15), "try-demo")
        tryDemo.tap()
        openOverview()
    }

    /// Task Info (SessionInfoSheet) must not show the unreliable "Turns" row even when underlying turnCount > 0.
    func testSessionInfoHidesTurnsRow() {
        openSessionFromOverview("Long history session")
        tap("session-info")
        XCTAssertTrue(app.buttons["close"].waitForExistence(timeout: 10), "Task Info sheet")
        XCTAssertTrue(app.navigationBars["Task Info"].waitForExistence(timeout: 5), "Task Info navigation bar")
        XCTAssertTrue(element(containing: "Started by").waitForExistence(timeout: 10), "Started by row")
        XCTAssertTrue(element(containing: "Coding agent").exists, "Coding agent row")
        XCTAssertFalse(element(containing: "Turns").exists, "Task Info should not display unreliable Turns row")
        XCTAssertFalse(element(containing: "轮数").exists, "Task Info should not display Chinese Turns row")
        app.swipeUp()
        XCTAssertTrue(element(containing: "Started").exists, "Started row")
        XCTAssertFalse(element(containing: "Turns").exists, "Task Info should not display Turns row after scrolling")
        XCTAssertFalse(element(containing: "轮数").exists, "Task Info should not display Chinese Turns row after scrolling")
        tap("close")
    }

    /// Unsent composer drafts stay isolated across New Session and each existing session, survive leaving for Overview,
    /// and clear only on the session that sends.
    func testComposerDraftMemoryAcrossNewSessionExistingSessionsAndOverview() {
        let composer = app.descendants(matching: .any)["thread-composer"].firstMatch
        let composerText = { (composer.value as? String) ?? "" }

        openSessionFromDrawer("Long history session")
        XCTAssertTrue(composer.waitForExistence(timeout: 10))
        composer.tap()
        composer.typeText("long session draft")
        XCTAssertEqual(composerText(), "long session draft")

        openSessionFromDrawer("Delayed history session")
        XCTAssertTrue(composer.waitForExistence(timeout: 10))
        XCTAssertNotEqual(composerText(), "long session draft", "Delayed session must not inherit Long session draft")
        composer.tap()
        composer.typeText("delayed session draft")
        XCTAssertEqual(composerText(), "delayed session draft")

        // New Session has its own draft, isolated from both existing sessions.
        tap("menu")
        tap("new-session-place")
        XCTAssertTrue(app.descendants(matching: .any)["new-session-title"].waitForExistence(timeout: 10))
        XCTAssertTrue(composer.waitForExistence(timeout: 10))
        XCTAssertFalse(["long session draft", "delayed session draft"].contains(composerText()))
        composer.tap()
        composer.typeText("new session draft")
        XCTAssertEqual(composerText(), "new session draft")

        // Leave SessionPage completely for Overview, then come back to each target.
        openOverview()

        openSessionFromDrawer("Long history session")
        XCTAssertTrue(waitUntil(timeout: 5) { composerText() == "long session draft" }, "Long session draft kept: \(composerText())")

        tap("menu")
        tap("new-session-place")
        XCTAssertTrue(waitUntil(timeout: 5) { composerText() == "new session draft" }, "New session draft kept: \(composerText())")

        openSessionFromDrawer("Delayed history session")
        XCTAssertTrue(waitUntil(timeout: 5) { composerText() == "delayed session draft" }, "Delayed session draft kept: \(composerText())")

        // Sending in Delayed clears only Delayed's draft; Long and New Session keep theirs.
        let sendBtn = app.buttons["thread-send"]
        XCTAssertTrue(waitUntil(timeout: 5) { sendBtn.isEnabled })
        sendBtn.tap()
        XCTAssertTrue(waitUntil(timeout: 5) { composerText() != "delayed session draft" })

        openSessionFromDrawer("Long history session")
        XCTAssertTrue(waitUntil(timeout: 5) { composerText() == "long session draft" }, "Long session draft untouched after Delayed sent")

        tap("menu")
        tap("new-session-place")
        XCTAssertTrue(waitUntil(timeout: 5) { composerText() == "new session draft" }, "New session draft untouched after Delayed sent")
    }

    /// Long history, delayed multi-batch loading, re-entry, and switching all land at the latest bottom content.
    func testLongDelayedReenterAndSwitchPositionAtBottom() {
        // 1. Delayed history opened cold from Overview ("查看进展 -> 会话详情").
        openSessionFromOverview("Delayed history session")
        let delayedLatest = text(beginningWith: "Delayed latest #24")
        let delayedStart = text(beginningWith: "Delayed start #1")
        XCTAssertTrue(waitUntil(timeout: 15) { delayedLatest.exists && self.isVisibleInViewport(delayedLatest) },
                      "delayed history should land at latest message #24 once loaded and laid out (frame=\(delayedLatest.frame))")
        XCTAssertFalse(isVisibleInViewport(delayedStart), "first delayed message should be scrolled above the viewport")
        XCTAssertFalse(app.buttons["to-end"].exists, "to-end should not show while positioned at the bottom")

        // 2. Scroll up inside Delayed history session, go back to Overview, and re-enter it.
        scrollUpConversation(times: 3)
        XCTAssertTrue(app.buttons["to-end"].waitForExistence(timeout: 5), "to-end appears after scrolling up")
        XCTAssertFalse(isVisibleInViewport(delayedLatest), "latest message scrolled below viewport")
        navigateBack()
        openSessionFromOverview("Delayed history session")
        XCTAssertTrue(waitUntil(timeout: 10) { delayedLatest.exists && self.isVisibleInViewport(delayedLatest) },
                      "re-entering session should position at the latest bottom content (frame=\(delayedLatest.frame))")
        XCTAssertFalse(app.buttons["to-end"].exists, "to-end should not show after re-entering at bottom")

        // 3. Open Long history session from Drawer, scroll up, switch to Delayed, and switch back to Long.
        navigateBack()
        openSessionFromDrawer("Long history session")
        let longLatest = text(beginningWith: "Long latest #24")
        let longStart = text(beginningWith: "Long start #1")
        XCTAssertTrue(waitUntil(timeout: 10) { longLatest.exists && self.isVisibleInViewport(longLatest) },
                      "long history should open at latest message #24 (frame=\(longLatest.frame))")
        XCTAssertFalse(isVisibleInViewport(longStart), "first long message should be above viewport")

        // Scroll up so the current session is away from the bottom, then switch via Drawer.
        scrollUpConversation(times: 3)
        XCTAssertTrue(app.buttons["to-end"].waitForExistence(timeout: 5), "scrolled up in long history session")
        openSessionFromDrawer("Delayed history session")
        XCTAssertTrue(waitUntil(timeout: 10) { delayedLatest.exists && self.isVisibleInViewport(delayedLatest) },
                      "switching to Delayed history session should land at bottom (frame=\(delayedLatest.frame))")
        XCTAssertFalse(app.buttons["to-end"].exists, "to-end hidden after switching")

        // Switch back to Long history session (cached) and confirm it also lands at the bottom.
        openSessionFromDrawer("Long history session")
        XCTAssertTrue(waitUntil(timeout: 10) { longLatest.exists && self.isVisibleInViewport(longLatest) },
                      "switching back to Long history session should land at bottom (frame=\(longLatest.frame))")
        XCTAssertFalse(isVisibleInViewport(longStart), "first long message still above viewport after switching back")
        XCTAssertFalse(app.buttons["to-end"].exists, "to-end hidden after switching back")
    }

    /// Streaming updates follow the bottom while at the bottom, and never steal position after the user scrolls up.
    func testStreamingFollowsBottomAndRespectsUserScrollUp() throws {
        openSessionFromOverview("Streaming session")

        // Initial load should position at the bottom and follow incoming live updates while at the end.
        XCTAssertTrue(waitUntil(timeout: 12) { self.hasVisibleLiveUpdate(atLeast: 1) },
                      "staying at bottom should follow incoming Live update into view")
        XCTAssertFalse(app.buttons["to-end"].exists, "to-end hidden while following at bottom")

        // User actively scrolls up to read earlier history while streaming continues.
        scrollUpConversation(times: 4)
        let toEnd = app.buttons["to-end"]
        XCTAssertTrue(toEnd.waitForExistence(timeout: 5), "to-end appears after user scrolls up")
        usleep(400_000) // let deceleration settle completely

        // Pick an earlier message currently visible in the viewport as our position anchor.
        let anchor = try XCTUnwrap(visibleHistoryAnchor(), "expected an earlier Stream history message in view")
        let anchorBeforeY = anchor.frame.minY
        let targetUpdateNumber = max(try liveUpdates().map(\.number).max() ?? 0, 1) + 4

        // Wait until at least 4 newer committed updates have streamed in while staying scrolled up.
        let laterUpdate = text(beginningWith: "Live update #\(targetUpdateNumber):")
        XCTAssertTrue(laterUpdate.waitForExistence(timeout: 15), "Live update #\(targetUpdateNumber) should arrive in the background")
        usleep(400_000)

        // The user's reading position must not have been stolen by the streaming updates.
        XCTAssertTrue(toEnd.exists, "to-end should remain visible while scrolled up during streaming")
        XCTAssertTrue(anchor.exists, "anchored earlier message should still exist")
        XCTAssertEqual(anchor.frame.minY, anchorBeforeY, accuracy: 4,
                       "streaming updates stole scroll position (anchor moved from \(anchorBeforeY) to \(anchor.frame.minY))")
        XCTAssertFalse(isVisibleInViewport(laterUpdate), "new streaming message should stay below viewport while user is reading earlier history")

        // Tapping Back to the Bottom returns to the latest streamed messages.
        toEnd.tap()
        XCTAssertTrue(waitUntil(timeout: 8) { !toEnd.exists && self.hasVisibleLiveUpdate(atLeast: targetUpdateNumber) },
                      "tapping to-end should bring Live update #\(targetUpdateNumber)+ into view")
    }

    /// Sending a message keeps the conversation at the very bottom over the keyboard and composer,
    /// and sending while scrolled up brings the new message and reply back to the bottom.
    func testSendingMessageScrollsToVeryBottom() {
        openSessionFromOverview("Long history session")
        let longLatest = text(beginningWith: "Long latest #24")
        let composer = app.descendants(matching: .any)["thread-composer"].firstMatch
        XCTAssertTrue(composer.waitForExistence(timeout: 10), "session composer")
        XCTAssertTrue(waitUntil(timeout: 10) { longLatest.exists && self.isAboveComposer(longLatest) },
                      "long history should open at latest message #24 above composer")

        // 1. Focus composer so keyboard rises and box expands: latest message stays above the composer.
        composer.tap()
        XCTAssertTrue(app.keyboards.firstMatch.waitForExistence(timeout: 5), "keyboard shown")
        XCTAssertTrue(waitUntil(timeout: 5) { self.isAboveComposer(longLatest) },
                      "latest message should stay above composer when keyboard opens (msg=\(longLatest.frame), composer=\(composer.frame))")
        XCTAssertFalse(app.buttons["to-end"].exists, "still at the bottom with keyboard up")

        // 2. Send a multi-line message from the bottom: keyboard dismisses and both sent prompt and reply land above the composer.
        composer.typeText("Bottom follow-up line 1\nLine 2\nLine 3")
        tap("thread-send")
        XCTAssertTrue(app.keyboards.firstMatch.waitForNonExistence(timeout: 5), "sending dismisses keyboard")
        XCTAssertFalse(app.buttons["thread-model"].exists, "composer folds back to single line after send")
        let sentAtBottom = text(beginningWith: "Bottom follow-up line 1")
        XCTAssertTrue(waitUntil(timeout: 8) {
            guard let reply = self.latestDemoFollowUpReply() else { return false }
            return sentAtBottom.exists && self.isAboveComposer(reply)
        }, "sent message and reply should auto-scroll to the very bottom above composer")
        XCTAssertFalse(app.buttons["to-end"].exists, "to-end hidden after sending at bottom")

        // 3. Scroll well up in the conversation, type in composer, and send: auto-scrolls all the way to the bottom.
        scrollUpConversation(times: 4)
        let toEnd = app.buttons["to-end"]
        XCTAssertTrue(toEnd.waitForExistence(timeout: 5), "to-end appears after scrolling up")
        composer.tap()
        composer.typeText("Sent after scrolling up")
        XCTAssertTrue(toEnd.exists, "typing in composer while scrolled up does not steal scroll position")
        tap("thread-send")
        XCTAssertTrue(app.keyboards.firstMatch.waitForNonExistence(timeout: 5), "sending from scrolled-up position dismisses keyboard")
        let sentFromUp = text(beginningWith: "Sent after scrolling up")
        XCTAssertTrue(waitUntil(timeout: 8) {
            guard let reply = self.latestDemoFollowUpReply() else { return false }
            return !toEnd.exists && sentFromUp.exists && self.isAboveComposer(sentFromUp) && self.isAboveComposer(reply)
        }, "sending from scrolled-up position should scroll to the very bottom")
    }

    // MARK: Helpers

    private func openOverview() {
        tap("menu")
        tap("overview-place")
        XCTAssertTrue(app.navigationBars["Overview"].waitForExistence(timeout: 15), "Overview page")
    }

    private func openSessionFromOverview(_ title: String) {
        let row = app.descendants(matching: .any)["session-\(title)"].firstMatch
        for _ in 0..<6 where !row.exists || !row.isHittable { app.swipeUp() }
        for _ in 0..<6 where !row.exists || !row.isHittable { app.swipeDown() }
        XCTAssertTrue(row.waitForExistence(timeout: 10), "overview row \(title)")
        row.tap()
        XCTAssertTrue(app.buttons["session-info"].waitForExistence(timeout: 10), "session page for \(title)")
    }

    private func openSessionFromDrawer(_ title: String) {
        tap("menu")
        let drawer = app.descendants(matching: .any)["drawer"].firstMatch
        XCTAssertTrue(drawer.waitForExistence(timeout: 10), "drawer")
        let row = drawer.descendants(matching: .any)["session-\(title)"].firstMatch
        for _ in 0..<5 where !row.exists || !row.isHittable {
            let start = drawer.coordinate(withNormalizedOffset: CGVector(dx: 0.5, dy: 0.72))
            let end = drawer.coordinate(withNormalizedOffset: CGVector(dx: 0.5, dy: 0.25))
            start.press(forDuration: 0.05, thenDragTo: end)
        }
        XCTAssertTrue(row.waitForExistence(timeout: 10), "drawer row \(title)")
        row.tap()
        XCTAssertTrue(app.buttons["session-info"].waitForExistence(timeout: 10), "session page for \(title)")
        XCTAssertTrue(app.descendants(matching: .any)["drawer-dim"].waitForNonExistence(timeout: 5), "drawer closed")
    }

    private func navigateBack() {
        app.buttons["BackButton"].tap()
        XCTAssertTrue(app.navigationBars["Overview"].waitForExistence(timeout: 10), "back to Overview")
    }

    private func scrollUpConversation(times: Int) {
        let win = app.windows.firstMatch
        for _ in 0..<times {
            let start = win.coordinate(withNormalizedOffset: CGVector(dx: 0.5, dy: 0.3))
            let end = win.coordinate(withNormalizedOffset: CGVector(dx: 0.5, dy: 0.8))
            start.press(forDuration: 0.05, thenDragTo: end, withVelocity: .default, thenHoldForDuration: 0.25)
            usleep(200_000)
        }
    }

    private func visibleHistoryAnchor() -> XCUIElement? {
        let win = app.windows.firstMatch.frame
        let items = app.staticTexts.matching(NSPredicate(format: "label BEGINSWITH %@", "Stream item #"))
        return items.allElementsBoundByIndex.first { el in
            el.exists && el.frame.height > 0 && el.frame.minY > win.minY + 110 && el.frame.maxY < win.maxY - 140
        }
    }

    // A single accessibility snapshot keeps the labels and frames from the same live update.
    private func liveUpdates() throws -> [(number: Int, frame: CGRect)] {
        let prefix = "Live update #"
        var nodes = [try app.snapshot()]
        var updates: [(Int, CGRect)] = []
        while let node = nodes.popLast() {
            nodes.append(contentsOf: node.children)
            if node.elementType == .staticText, node.label.hasPrefix(prefix),
               let number = Int(node.label.dropFirst(prefix.count).prefix { $0.isNumber }) {
                updates.append((number, node.frame))
            }
        }
        return updates
    }

    private func hasVisibleLiveUpdate(atLeast minimum: Int) -> Bool {
        guard let updates = try? liveUpdates() else { return false }
        let bounds = visibleVerticalBounds
        return updates.contains { $0.number >= minimum && $0.frame.height > 0 &&
            $0.frame.minY >= bounds.top && $0.frame.maxY <= bounds.bottom }
    }

    private func element(containing substring: String) -> XCUIElement {
        app.descendants(matching: .any).matching(NSPredicate(format: "label CONTAINS %@", substring)).firstMatch
    }

    private var visibleVerticalBounds: (top: CGFloat, bottom: CGFloat) {
        let win = app.windows.firstMatch.frame
        let composer = app.descendants(matching: .any)["thread-composer"].firstMatch
        let bottomLimit: CGFloat = if app.buttons["interrupt"].exists {
            app.buttons["interrupt"].frame.minY
        } else if composer.exists {
            composer.frame.minY
        } else {
            win.maxY - 20
        }
        return (win.minY + 60, bottomLimit + 10)
    }

    private func isAboveComposer(_ element: XCUIElement) -> Bool {
        guard element.exists else { return false }
        let win = app.windows.firstMatch.frame
        let composer = app.descendants(matching: .any)["thread-composer"].firstMatch
        let bottomLimit = composer.exists ? composer.frame.minY : win.maxY - 20
        let frame = element.frame
        return frame.height > 0 && frame.minY >= win.minY + 60 && frame.maxY <= bottomLimit + 14
    }

    private func latestDemoFollowUpReply() -> XCUIElement? {
        let replies = app.staticTexts.matching(NSPredicate(format: "label == %@", "Simulated follow-up reply in Demo Mode."))
        return replies.allElementsBoundByIndex.last
    }

    private func isVisibleInViewport(_ element: XCUIElement) -> Bool {
        guard element.exists else { return false }
        let frame = element.frame, bounds = visibleVerticalBounds
        return frame.height > 0 && frame.minY >= bounds.top && frame.maxY <= bounds.bottom
    }

    private func text(beginningWith prefix: String) -> XCUIElement {
        app.staticTexts.matching(NSPredicate(format: "label BEGINSWITH %@", prefix)).firstMatch
    }

    private func tap(_ identifier: String) {
        let item = app.descendants(matching: .any)[identifier].firstMatch
        XCTAssertTrue(item.waitForExistence(timeout: 15), identifier)
        item.tap()
    }

    private func waitUntil(timeout: TimeInterval, _ check: () -> Bool) -> Bool {
        let deadline = Date().addingTimeInterval(timeout)
        while Date() < deadline {
            if check() { return true }
            usleep(200_000)
        }
        return false
    }

    /// Switching between heavy coding sessions (cold, warm cached, and on iPhone Duo `.cover` / vertical tab bar)
    /// must render visible conversation content immediately in the raw framebuffer without needing a manual swipe-up.
    func testSwitchingHeavySessionsNeverRendersBlank() {
        func sampleConversationPixelRatio(in image: UIImage) -> Double {
            guard let cg = image.cgImage,
                  let data = cg.dataProvider?.data,
                  let ptr = CFDataGetBytePtr(data) else { return 0 }
            let w = cg.width, h = cg.height
            let bpr = cg.bytesPerRow, bpp = max(4, cg.bitsPerPixel / 8)
            let x0 = Int(Double(w) * 0.10), x1 = Int(Double(w) * 0.86)
            let y0 = Int(Double(h) * 0.22), y1 = Int(Double(h) * 0.78)
            let refOff = y0 * bpr + Int(Double(w) * 0.02) * bpp
            let r0 = Int(ptr[refOff]), g0 = Int(ptr[refOff + 1]), b0 = Int(ptr[refOff + 2])
            var nonBg = 0, total = 0
            for y in stride(from: y0, to: y1, by: 4) {
                for x in stride(from: x0, to: x1, by: 4) {
                    let off = y * bpr + x * bpp
                    let dr = abs(Int(ptr[off]) - r0)
                    let dg = abs(Int(ptr[off + 1]) - g0)
                    let db = abs(Int(ptr[off + 2]) - b0)
                    total += 1
                    if dr + dg + db > 18 { nonBg += 1 }
                }
            }
            return total > 0 ? Double(nonBg) / Double(total) : 0
        }

        func switchViaDrawerAndAssertVisible(title: String, landmark: String, phase: String, waitUs: useconds_t = 1_200_000) {
            let menu = app.descendants(matching: .any)["menu"].firstMatch
            if menu.waitForExistence(timeout: 3) && menu.isHittable {
                menu.tap()
            }
            let drawer = app.descendants(matching: .any)["drawer"].firstMatch
            XCTAssertTrue(drawer.waitForExistence(timeout: 8), "\(phase): drawer opened")
            let row = drawer.descendants(matching: .any)["session-\(title)"].firstMatch
            if !row.exists || !row.isHittable {
                for _ in 0 ..< 3 where !row.exists || !row.isHittable {
                    drawer.swipeDown()
                }
            }
            XCTAssertTrue(row.waitForExistence(timeout: 8), "\(phase): drawer row \(title)")
            row.tap()
            // CRITICAL: Wait for drawer close + session load and capture the raw framebuffer BEFORE any AX query,
            // because UIAccessibility tree walking forces UIHostingScrollView to materialize LazyVStack!
            usleep(waitUs)
            let beforeImage = XCUIScreen.main.screenshot().image
            let beforeRatio = sampleConversationPixelRatio(in: beforeImage)
            if beforeRatio <= 0.015 {
                app.swipeUp()
                usleep(600_000)
                let afterImage = XCUIScreen.main.screenshot().image
                let afterRatio = sampleConversationPixelRatio(in: afterImage)
                let shotBefore = XCTAttachment(image: beforeImage)
                shotBefore.name = "\(phase) BEFORE swipe (ratio=\(String(format: "%.4f", beforeRatio)))"
                shotBefore.lifetime = .keepAlways
                add(shotBefore)
                let shotAfter = XCTAttachment(image: afterImage)
                shotAfter.name = "\(phase) AFTER swipe (ratio=\(String(format: "%.4f", afterRatio)))"
                shotAfter.lifetime = .keepAlways
                add(shotAfter)
                XCTFail("Blank session viewport on \(phase) -> '\(title)' before AX query! pixelRatio=\(String(format: "%.4f", beforeRatio)) -> after swipeUp=\(String(format: "%.4f", afterRatio))")
                return
            }
            let target = app.staticTexts.matching(NSPredicate(format: "label CONTAINS %@", landmark)).firstMatch
            XCTAssertTrue(target.waitForExistence(timeout: 10), "\(phase): landmark '\(landmark)' exists")
            XCTAssertTrue(isVisibleInViewport(target), "\(phase): landmark '\(landmark)' visible at bottom (frame=\(target.frame))")
        }

        // Phase A: Delayed multi-batch session switching (VStack 0 steps -> LazyVStack >12 steps after async delay)
        app.launchArguments = ["-AppleLanguages", "(en)", "-AppleLocale", "en_US", "-DemoSessionDetailRegression"]
        app.launch()
        let tryDemo = app.buttons["try-demo"]
        XCTAssertTrue(tryDemo.waitForExistence(timeout: 15), "try-demo")
        tryDemo.tap()
        XCTAssertTrue(app.descendants(matching: .any)["menu"].firstMatch.waitForExistence(timeout: 15), "initial demo ready")

        switchViaDrawerAndAssertVisible(title: "Long history session", landmark: "Long latest #24", phase: "DelayedRepro-Long")
        switchViaDrawerAndAssertVisible(title: "Delayed history session", landmark: "Delayed latest #24", phase: "DelayedRepro-Long->Delayed", waitUs: 1_800_000)
        // Scroll up in Delayed, then switch to Long and back to Delayed (cached warm switch)
        app.swipeDown()
        app.swipeDown()
        usleep(400_000)
        switchViaDrawerAndAssertVisible(title: "Long history session", landmark: "Long latest #24", phase: "DelayedRepro-Delayed->Long")
        switchViaDrawerAndAssertVisible(title: "Delayed history session", landmark: "Delayed latest #24", phase: "DelayedRepro-Long->DelayedWarm")

        // Phase B: Heavy Switch D -> Switch A in landscape (wide / split sidebar) AND portrait
        app.terminate()
        app.launchArguments = ["-AppleLanguages", "(en)", "-AppleLocale", "en_US", "-DemoPerfSuite", "-DemoSwitchPerf"]
        app.launch()
        XCTAssertTrue(tryDemo.waitForExistence(timeout: 15), "try-demo perf")
        tryDemo.tap()
        XCTAssertTrue(app.descendants(matching: .any)["her-reply"].firstMatch.waitForExistence(timeout: 15), "initial perf ready")

        switchViaDrawerAndAssertVisible(title: "Switch D: Illustration Interrupt", landmark: "SWITCH_LANDMARK_D_READY", phase: "Perf-Portrait-D")
        switchViaDrawerAndAssertVisible(title: "Switch A: Context Compression", landmark: "SWITCH_LANDMARK_A_READY", phase: "Perf-Portrait-D->A")
        // Verify scrolling up progressively reveals earlier steps without blanking, and to-end returns to the bottom.
        for _ in 0 ..< 4 {
            app.swipeDown(velocity: .fast)
        }
        usleep(500_000)
        XCTAssertGreaterThan(sampleConversationPixelRatio(in: XCUIScreen.main.screenshot().image), 0.015,
                             "scrolling up in Switch A keeps conversation rendered")
        let toEnd = app.buttons["to-end"]
        XCTAssertTrue(toEnd.waitForExistence(timeout: 5), "to-end visible after scrolling up in Switch A")
        toEnd.tap()
        usleep(600_000)
        XCTAssertGreaterThan(sampleConversationPixelRatio(in: XCUIScreen.main.screenshot().image), 0.015,
                             "returning to bottom in Switch A keeps conversation rendered")

        // Phase C: iPhone Duo `.cover` + vertical UITabBar (`-HermeshTestDuoTabs`) cold + warm switches
        app.terminate()
        app.launchArguments = ["-AppleLanguages", "(en)", "-AppleLocale", "en_US", "-DemoPerfSuite", "-DemoSwitchPerf", "-HermeshTestDuoTabs"]
        app.launch()
        XCTAssertTrue(tryDemo.waitForExistence(timeout: 15), "try-demo duo")
        tryDemo.tap()
        XCTAssertTrue(app.descendants(matching: .any)["her-reply"].firstMatch.waitForExistence(timeout: 15), "initial duo ready")

        switchViaDrawerAndAssertVisible(title: "Switch D: Illustration Interrupt", landmark: "SWITCH_LANDMARK_D_READY", phase: "Duo-Cold-D")
        switchViaDrawerAndAssertVisible(title: "Switch A: Context Compression", landmark: "SWITCH_LANDMARK_A_READY", phase: "Duo-Cold-D->A")
        switchViaDrawerAndAssertVisible(title: "Switch B: Sidebar & New Session", landmark: "SWITCH_LANDMARK_B_READY", phase: "Duo-Cold-A->B")
        switchViaDrawerAndAssertVisible(title: "Switch A: Context Compression", landmark: "SWITCH_LANDMARK_A_READY", phase: "Duo-Warm-B->A")
    }

    /// Verifies end-to-end:
    /// 1. Opening a 60-turn (120-item) session loads only the latest tail page at the bottom without cascading earlier pages.
    /// 2. Entering an already-streaming 12-line reply renders all 12 already-generated lines immediately (no row-1 rewind).
    /// 3. Switching back to a session that completed a turn with 80 streaming deltas while away jumps straight to the settled
    ///    turn via paginated GetSession without replaying obsolete streaming deltas.
    /// 4. Scrolling up progressively fetches earlier pages via beforeItemSeq all the way to turn #1.
    func testPaginationAndNoCompletedReplayOnSwitchAndReentry() {
        app.launchArguments = ["-AppleLanguages", "(en)", "-AppleLocale", "en_US", "-DemoReplayPaginationRegression"]
        app.launch()
        let tryDemo = app.buttons["try-demo"]
        XCTAssertTrue(tryDemo.waitForExistence(timeout: 15), "try-demo")
        tryDemo.tap()
        openOverview()

        // 1. Open 60-turn paginated session: lands at turn #60 immediately; turn #1 is not even fetched yet.
        openSessionFromDrawer("Paginated 60-turn session")
        let latest60 = text(beginningWith: "Paged latest #60")
        let start1 = text(beginningWith: "Paged start #1")
        XCTAssertTrue(waitUntil(timeout: 8) { latest60.exists && self.isVisibleInViewport(latest60) },
                      "60-turn session should open at latest turn #60")
        XCTAssertFalse(start1.exists, "turn #1 must not be eagerly mounted on initial tail-paginated open")
        XCTAssertFalse(app.buttons["to-end"].exists, "positioned cleanly at bottom")

        // 2. Switch to Mid-stream entry session: 12th already-generated line must be visible immediately without 1.5s row-by-row replay!
        openSessionFromDrawer("Mid-stream entry session")
        let line12 = text(beginningWith: "MIDSTREAM_EXISTING_LINE_12_VISIBLE_AT_ONCE")
        XCTAssertTrue(line12.waitForExistence(timeout: 0.8),
                      "12th line of an already-streaming reply must render immediately on entry without replaying from row 1")

        // 3. While viewing Mid-stream, Paginated 60-turn session completed turn #61 (with 80 intermediate streaming deltas).
        //    Switch back: settled turn #61 renders immediately and OBSOLETE_REPLAY_DELTA never appears!
        openSessionFromDrawer("Paginated 60-turn session")
        let obsoleteDelta = text(beginningWith: "OBSOLETE_REPLAY_DELTA_")
        XCTAssertFalse(obsoleteDelta.exists, "completed turn's intermediate streaming deltas must never replay on switch back")
        let settled61 = text(beginningWith: "Paged settled turn #61:")
        XCTAssertTrue(waitUntil(timeout: 8) { settled61.exists && self.isVisibleInViewport(settled61) },
                      "settled turn #61 should render at bottom immediately via tail snapshot")
        XCTAssertFalse(obsoleteDelta.exists, "obsolete streaming delta never flashed")

        // 4. Scroll up across multiple pages to verify upward pagination (beforeItemSeq + windowStart) reaches turn #1.
        for _ in 0 ..< 18 {
            if start1.exists && isVisibleInViewport(start1) { break }
            app.swipeDown(velocity: .fast)
        }
        XCTAssertTrue(waitUntil(timeout: 8) { start1.exists }, "scrolling up should fetch earlier pages back to Paged start #1")
    }

    /// Saving a sent picture to Photos from the full-screen Lightbox (both Her's picture and a session's file image)
    /// must not crash when `PHPhotoLibrary.performChanges` invokes its change block off the main actor.
    func testLightboxSaveToPhotosDoesNotCrash() {
        app.launchArguments = ["-AppleLanguages", "(zh-Hans)", "-AppleLocale", "zh_CN", "-DemoPerfSuite"]
        app.launch()
        let tryDemo = app.buttons["try-demo"]
        XCTAssertTrue(tryDemo.waitForExistence(timeout: 15), "try-demo")
        tryDemo.tap()

        let springboard = XCUIApplication(bundleIdentifier: "com.apple.springboard")
        func allowPhotosIfAsked() {
            let alert = springboard.alerts.firstMatch
            guard alert.waitForExistence(timeout: 3) else { return }
            for title in ["允许", "好", "Allow", "OK", "允许完全访问", "Allow Full Access"] where alert.buttons[title].exists {
                alert.buttons[title].tap()
                return
            }
            if alert.buttons.count > 0 {
                alert.buttons.element(boundBy: alert.buttons.count - 1).tap()
            }
        }

        // 1. Her's sent picture in HerConversation -> Lightbox -> ⋯ -> 存储到相册
        let herPic = app.buttons["preview.png"].firstMatch
        for _ in 0 ..< 4 where !herPic.exists || !herPic.isHittable { app.swipeUp() }
        XCTAssertTrue(herPic.waitForExistence(timeout: 15), "Her's sent picture")
        herPic.tap()
        let lb = app.descendants(matching: .any)["session-image-lightbox"].firstMatch
        XCTAssertTrue(lb.waitForExistence(timeout: 10), "Lightbox for Her's picture")
        app.buttons["lightbox-more"].tap()
        let saveHer = app.buttons["存储到相册"].firstMatch
        XCTAssertTrue(saveHer.waitForExistence(timeout: 5), "存储到相册 in Her Lightbox")
        saveHer.tap()
        allowPhotosIfAsked()
        sleep(2)
        XCTAssertEqual(app.state, .runningForeground, "app stays alive after saving Her's picture to Photos")
        XCTAssertTrue(lb.exists, "Lightbox still open after saving Her's picture")
        app.buttons["lightbox-close"].tap()
        XCTAssertTrue(lb.waitForNonExistence(timeout: 5))

        // 2. Coding session's sent picture in SessionPage -> Lightbox -> ⋯ -> 存储到相册
        openSessionFromDrawer("Mega 80-Turn Architecture")
        let shot1 = app.buttons["session-image-shot-1.png"].firstMatch
        for _ in 0 ..< 5 where !shot1.exists || !shot1.isHittable { app.swipeUp() }
        XCTAssertTrue(shot1.waitForExistence(timeout: 15), "session inline image")
        shot1.tap()
        XCTAssertTrue(lb.waitForExistence(timeout: 10), "Lightbox for session picture")
        app.buttons["lightbox-more"].tap()
        let saveSession = app.buttons["存储到相册"].firstMatch
        XCTAssertTrue(saveSession.waitForExistence(timeout: 5), "存储到相册 in session Lightbox")
        saveSession.tap()
        allowPhotosIfAsked()
        sleep(2)
        XCTAssertEqual(app.state, .runningForeground, "app stays alive after saving session picture to Photos")
        app.buttons["lightbox-close"].tap()
        XCTAssertTrue(lb.waitForNonExistence(timeout: 5))
    }
}

final class LiveProgressUITests: XCTestCase {
    let app = XCUIApplication()

    override func setUp() {
        continueAfterFailure = false
        app.launchArguments = [
            "-AppleLanguages", "(en)",
            "-AppleLocale", "en_US",
            "-DemoLiveProgress",
        ]
        app.launch()
        let tryDemo = app.buttons["try-demo"]
        XCTAssertTrue(tryDemo.waitForExistence(timeout: 15), "try-demo")
        tryDemo.tap()
        let menu = app.descendants(matching: .any)["menu"].firstMatch
        XCTAssertTrue(menu.waitForExistence(timeout: 15), "menu")
        menu.tap()
        let overview = app.descendants(matching: .any)["overview-place"].firstMatch
        XCTAssertTrue(overview.waitForExistence(timeout: 15), "overview-place")
        overview.tap()
        XCTAssertTrue(app.navigationBars["Overview"].waitForExistence(timeout: 15), "Overview page")
    }

    func testFloatingChecklistFocusWakeLineAndAutoCollapse() {
        let row = app.descendants(matching: .any)["session-Live progress session"].firstMatch
        for _ in 0..<4 where !row.exists || !row.isHittable { app.swipeUp() }
        XCTAssertTrue(row.waitForExistence(timeout: 10), "overview row Live progress session")
        row.tap()
        XCTAssertTrue(app.buttons["session-info"].waitForExistence(timeout: 10), "session page")

        // 1. Inline B2 checklist spine flows at the foot of the conversation above the composer:
        let todoCard = app.descendants(matching: .any)["thread-todo-card"].firstMatch
        let composer = app.descendants(matching: .any)["thread-composer"].firstMatch
        XCTAssertTrue(todoCard.waitForExistence(timeout: 8), "inline checklist spine")
        XCTAssertTrue(composer.waitForExistence(timeout: 8), "composer")
        XCTAssertLessThanOrEqual(todoCard.frame.maxY, composer.frame.minY + 4, "checklist sits above composer")

        // All 5 steps render directly inline in order with no fold toggle, highlighting active step 3/5:
        XCTAssertFalse(app.buttons["thread-todo-toggle"].exists, "no fold toggle")
        XCTAssertTrue(app.descendants(matching: .any)["thread-todo-step-0"].exists, "completed step 0 visible")
        XCTAssertTrue(app.descendants(matching: .any)["thread-todo-step-4"].exists, "pending step 4 visible")
        XCTAssertTrue(app.staticTexts.matching(NSPredicate(format: "label CONTAINS %@", "Rewrite CALayer halo")).firstMatch.exists)
        XCTAssertTrue(app.staticTexts.matching(NSPredicate(format: "label CONTAINS %@", "Verify GPU usage")).firstMatch.exists)

        // Steps 3 and 4 run together: drawn alike, each with its own number, and said to be parallel. A step alone is not.
        let stepC = app.descendants(matching: .any)["thread-todo-step-2"].firstMatch
        let stepD = app.descendants(matching: .any)["thread-todo-step-3"].firstMatch
        XCTAssertTrue(stepC.label.contains("3/5"), "step 3 label: \(stepC.label)")
        XCTAssertTrue(stepD.label.contains("4/5"), "step 4 label: \(stepD.label)")
        XCTAssertEqual(stepC.value as? String, "Parallel")
        XCTAssertEqual(stepD.value as? String, "Parallel")
        XCTAssertNotEqual(app.descendants(matching: .any)["thread-todo-step-4"].firstMatch.value as? String, "Parallel")
        XCTAssertFalse(app.staticTexts.matching(NSPredicate(format: "label == %@", "Parallel")).firstMatch.exists, "no parallel label on screen")

        // 2. Long live focus phrase wraps up to two lines on iPhone without single-line truncation, and legacy Run update_steps never leaks:
        let working = app.descendants(matching: .any)["thread-working"].firstMatch
        XCTAssertTrue(working.waitForExistence(timeout: 5), "live working sub-focus")
        XCTAssertTrue(working.label.contains("Run HermeshKit tests and iOS Simulator UI tests"), "untruncated focus label: \(working.label)")
        // The working line is the session's own, under the checklist rather than inside a step:
        XCTAssertGreaterThanOrEqual(working.frame.minY, todoCard.frame.maxY - 1, "working line under the checklist")
        XCTAssertFalse(app.staticTexts["Run update_steps"].exists, "Run update_steps must not leak into chat log")

        // 3. Background continuation wake line "<task> finished" is visible and tappable:
        let wakeLine = app.buttons["thread-wake-line"].firstMatch
        XCTAssertTrue(wakeLine.waitForExistence(timeout: 5), "wake line")
        XCTAssertTrue(wakeLine.label.contains("Benchmark CALayer sprite orbit finished"), "wake label: \(wakeLine.label)")

        // 4. Auto-collapses once all steps finish and the turn settles:
        let finalReply = app.staticTexts.matching(NSPredicate(format: "label CONTAINS %@", "GPU usage reduced to 2.7%.")).firstMatch
        XCTAssertTrue(finalReply.waitForExistence(timeout: 15), "final reply streamed")
        XCTAssertTrue(todoCard.waitForNonExistence(timeout: 6), "inline checklist auto-collapsed")

        // Tapping the wake line opens Background Tasks:
        wakeLine.tap()
        XCTAssertTrue(app.staticTexts.matching(NSPredicate(format: "label CONTAINS %@", "Benchmark CALayer sprite orbit")).firstMatch.waitForExistence(timeout: 8))
    }
}

final class QuestionFlowUITests: XCTestCase {
    let app = XCUIApplication()

    override func setUp() {
        continueAfterFailure = false
        app.launchArguments = [
            "-AppleLanguages", "(en)",
            "-AppleLocale", "en_US",
            "-DemoQuestionFlow",
        ]
        app.launch()
        let tryDemo = app.buttons["try-demo"]
        XCTAssertTrue(tryDemo.waitForExistence(timeout: 15), "try-demo")
        tryDemo.tap()
        let menu = app.descendants(matching: .any)["menu"].firstMatch
        XCTAssertTrue(menu.waitForExistence(timeout: 15), "menu")
        menu.tap()
        let sessionRow = app.descendants(matching: .any)["session-Question flow session"].firstMatch
        XCTAssertTrue(sessionRow.waitForExistence(timeout: 15), "drawer row Question flow session")
        sessionRow.tap()
        XCTAssertTrue(app.buttons["session-info"].waitForExistence(timeout: 10), "session page")
    }

    func testInlineQuestionScrollsWithContentAndSettlesCleanly() {
        let panel = app.descendants(matching: .any)["question"].firstMatch
        XCTAssertTrue(panel.waitForExistence(timeout: 10), "inline question panel")

        // Redundant "Run ask_question" tool call wrapper must not show.
        XCTAssertFalse(app.staticTexts.matching(NSPredicate(format: "label CONTAINS %@", "ask_question")).firstMatch.exists)

        // All 3 options render in full inside the conversation scroll stream.
        let opt1 = app.buttons.matching(NSPredicate(format: "label CONTAINS %@", "Keep sage green & muted purple")).firstMatch
        let opt3 = app.buttons.matching(NSPredicate(format: "label CONTAINS %@", "Merge pushed and merged states")).firstMatch
        XCTAssertTrue(opt1.exists && opt3.exists, "all options exist without nested clipping")

        // Scrolling up moves the question panel down with the content so earlier messages become readable,
        // and surfaces the "Back to question" pill ("to-end").
        let conv = app.scrollViews.firstMatch
        for _ in 0..<4 {
            let start = conv.coordinate(withNormalizedOffset: CGVector(dx: 0.5, dy: 0.30))
            let finish = conv.coordinate(withNormalizedOffset: CGVector(dx: 0.5, dy: 0.82))
            start.press(forDuration: 0.02, thenDragTo: finish)
        }
        let backToQuestion = app.buttons["to-end"]
        XCTAssertTrue(backToQuestion.waitForExistence(timeout: 5), "Back to question pill appears when scrolled up")
        XCTAssertTrue(backToQuestion.label.contains("Back to question"), "pill label: \(backToQuestion.label)")

        // Tapping Back to question smoothly returns to the question panel at the bottom.
        backToQuestion.tap()
        XCTAssertTrue(backToQuestion.waitForNonExistence(timeout: 5), "pill hides once back at question")
        XCTAssertTrue(opt1.isHittable, "first option hittable again at bottom")

        // Tapping custom answer field focuses cleanly (without DismissKeyboardTapGesture stealing focus) and hides bottom composer;
        // tapping outside dismisses keyboard, and choosing an option overrides custom text and settles into Style A card.
        let customField = app.textFields["answer-text"]
        XCTAssertTrue(customField.exists && customField.isHittable, "custom answer field hittable")
        customField.tap()
        XCTAssertTrue(app.keyboards.firstMatch.waitForExistence(timeout: 5), "keyboard opens on custom answer field")
        XCTAssertFalse(app.textFields["thread-composer"].exists, "bottom composer hides while typing custom question answer")
        customField.typeText("Custom draft")

        let answerBtn = app.buttons["answer"]
        XCTAssertTrue(answerBtn.wait(for: \.isEnabled, toEqual: true, timeout: 5), "custom draft enables answer")

        // Tapping visible option 3 while keyboard is open selects it, clears custom text, dismisses keyboard, and restores composer;
        // then switching to Recommended option 1 and answering settles into Style A card.
        opt3.tap()
        XCTAssertTrue(app.keyboards.firstMatch.waitForNonExistence(timeout: 5), "picking option dismisses keyboard")
        XCTAssertTrue(app.textFields["thread-composer"].waitForExistence(timeout: 5), "bottom composer returns when keyboard closes")

        opt1.tap()
        XCTAssertTrue(answerBtn.wait(for: \.isEnabled, toEqual: true, timeout: 5))
        answerBtn.tap()

        let settled = app.descendants(matching: .any)["settled-question"].firstMatch
        XCTAssertTrue(settled.waitForExistence(timeout: 10), "settled Style A card")
        XCTAssertTrue(panel.waitForNonExistence(timeout: 5), "pending panel gone")
        XCTAssertTrue(app.textFields["thread-composer"].waitForExistence(timeout: 5), "bottom composer returns once settled")
        let rawLeak = app.staticTexts.matching(NSPredicate(format: "label CONTAINS %@", "(Recommended)")).firstMatch
        XCTAssertFalse(rawLeak.exists, "raw (Recommended) prefix must not leak into settled card")
        let cleanAnswer = app.staticTexts.matching(NSPredicate(format: "label CONTAINS %@", "Keep sage green & muted purple")).firstMatch
        XCTAssertTrue(cleanAnswer.exists, "settled card shows chosen answer with inline Recommended badge")
    }
}

final class PlanReviewFlowUITests: XCTestCase {
    let app = XCUIApplication()

    override func setUp() {
        continueAfterFailure = false
        app.launchArguments = [
            "-AppleLanguages", "(en)",
            "-AppleLocale", "en_US",
            "-DemoPlanReviewFlow",
        ]
        app.launch()
        let tryDemo = app.buttons["try-demo"]
        XCTAssertTrue(tryDemo.waitForExistence(timeout: 15), "try-demo")
        tryDemo.tap()
        let menu = app.descendants(matching: .any)["menu"].firstMatch
        XCTAssertTrue(menu.waitForExistence(timeout: 15), "menu")
        menu.tap()
        let sessionRow = app.descendants(matching: .any)["session-Plan review flow session"].firstMatch
        XCTAssertTrue(sessionRow.waitForExistence(timeout: 15), "drawer row Plan review flow session")
        sessionRow.tap()
        XCTAssertTrue(app.buttons["session-info"].waitForExistence(timeout: 10), "session page")
    }

    func testInlinePlanReviewScrollsRevisesAndApprovesCleanly() {
        let panel = app.descendants(matching: .any)["thread-plan-review"].firstMatch
        XCTAssertTrue(panel.waitForExistence(timeout: 10), "inline plan review panel")
        XCTAssertTrue(app.staticTexts["Hermesh Internationalized Session Title Design Plan"].exists, "plan title promoted as card headline")
        XCTAssertTrue(app.staticTexts["Plan → Code"].exists, "Plan -> Code mode badge")

        let approveBtn = app.buttons["thread-approve-plan"]
        let reviseBtn = app.buttons["thread-revise-plan"]
        XCTAssertTrue(approveBtn.exists && approveBtn.isHittable, "Approve & Start button")
        XCTAssertTrue(reviseBtn.exists && reviseBtn.isHittable, "Request Changes button")

        // Scrolling up moves the inline plan card down with the stream and surfaces the "Back to plan" pill.
        let conv = app.scrollViews.firstMatch
        for _ in 0..<4 {
            let start = conv.coordinate(withNormalizedOffset: CGVector(dx: 0.5, dy: 0.30))
            let finish = conv.coordinate(withNormalizedOffset: CGVector(dx: 0.5, dy: 0.82))
            start.press(forDuration: 0.02, thenDragTo: finish)
        }
        let backToPlan = app.buttons["to-end"]
        XCTAssertTrue(backToPlan.waitForExistence(timeout: 5), "Back to plan pill appears when scrolled up")
        XCTAssertTrue(backToPlan.label.contains("Back to plan"), "pill label: \(backToPlan.label)")

        // Tapping Back to plan smoothly scrolls back down to the confirmation card.
        backToPlan.tap()
        XCTAssertTrue(backToPlan.waitForNonExistence(timeout: 5), "pill hides once back at plan")
        XCTAssertTrue(reviseBtn.isHittable, "Request Changes hittable again at bottom")

        // Tapping Request Changes opens the inline feedback field and hides the bottom composer; Cancel restores both.
        reviseBtn.tap()
        let feedbackField = app.textFields["plan-feedback-text"]
        XCTAssertTrue(feedbackField.waitForExistence(timeout: 5), "inline plan feedback input")
        XCTAssertTrue(app.keyboards.firstMatch.waitForExistence(timeout: 5), "keyboard opens on plan feedback input")
        XCTAssertFalse(app.textFields["thread-composer"].exists, "bottom composer hides while typing plan feedback")
        feedbackField.typeText("Keep last generated title offline")
        let sendFeedback = app.buttons["thread-send-plan-feedback"]
        XCTAssertTrue(sendFeedback.wait(for: \.isEnabled, toEqual: true, timeout: 5), "non-empty feedback enables Send Feedback")

        app.buttons["thread-cancel-plan-feedback"].tap()
        XCTAssertTrue(app.keyboards.firstMatch.waitForNonExistence(timeout: 5), "Cancel dismisses keyboard")
        XCTAssertTrue(app.textFields["thread-composer"].waitForExistence(timeout: 5), "bottom composer returns after Cancel")

        // Tapping Approve & Start settles into the quiet inline receipt.
        XCTAssertTrue(approveBtn.waitForExistence(timeout: 5) && approveBtn.isHittable)
        approveBtn.tap()
        let settled = app.descendants(matching: .any)["settled-plan-review"].firstMatch
        XCTAssertTrue(settled.waitForExistence(timeout: 10), "settled inline plan receipt")
        XCTAssertTrue(panel.waitForNonExistence(timeout: 5), "pending plan review card gone")
        XCTAssertTrue(app.staticTexts["Plan approved"].exists, "approved receipt copy")
    }
}

final class LiveThinkingUITests: XCTestCase {
    let app = XCUIApplication()

    override func setUp() {
        continueAfterFailure = false
        app.launchArguments = [
            "-AppleLanguages", "(en)",
            "-AppleLocale", "en_US",
            "-DemoLiveThinking",
        ]
        app.launch()
        let tryDemo = app.buttons["try-demo"]
        XCTAssertTrue(tryDemo.waitForExistence(timeout: 15), "try-demo")
        tryDemo.tap()
        let menu = app.descendants(matching: .any)["menu"].firstMatch
        XCTAssertTrue(menu.waitForExistence(timeout: 15), "menu")
        menu.tap()
        let row = app.descendants(matching: .any)["session-Live thinking session"].firstMatch
        XCTAssertTrue(row.waitForExistence(timeout: 15), "drawer row Live thinking session")
        row.tap()
        XCTAssertTrue(app.buttons["session-info"].waitForExistence(timeout: 10), "session page")
    }

    func testLiveThinkingPeeksThreeLinesExpandsOnTapAndDisappearsWhenDone() {
        let toggle = app.buttons["live-thinking-toggle"].firstMatch
        let body = app.scrollViews["live-thinking-body"].firstMatch
        XCTAssertTrue(toggle.waitForExistence(timeout: 6), "live thinking toggle")
        XCTAssertTrue(body.waitForExistence(timeout: 6), "live thinking body")
        XCTAssertEqual(toggle.value as? String, "collapsed")
        let collapsedHeight = body.frame.height
        XCTAssertGreaterThan(collapsedHeight, 20)
        XCTAssertLessThanOrEqual(collapsedHeight, 72)

        // Tap toggles open to full scrollable chain-of-thought.
        toggle.tap()
        XCTAssertEqual(toggle.value as? String, "expanded")
        let expandedHeight = body.frame.height
        XCTAssertGreaterThan(expandedHeight, collapsedHeight + 20)

        // Once thinking finishes and the final answer arrives, live thinking disappears cleanly.
        let finalReply = app.staticTexts.matching(NSPredicate(format: "label CONTAINS %@", "Final answer after thinking.")).firstMatch
        XCTAssertTrue(finalReply.waitForExistence(timeout: 15), "final reply streamed")
        XCTAssertTrue(toggle.waitForNonExistence(timeout: 5), "thinking toggle disappears when thinking ends")
        XCTAssertTrue(body.waitForNonExistence(timeout: 5), "thinking body disappears when thinking ends")
        XCTAssertFalse(app.staticTexts.matching(NSPredicate(format: "label CONTAINS %@", "Line 1: Inspect SubscribeSession")).firstMatch.exists,
                       "historical thinking text must not remain in conversation")
    }
}

final class QueueSteerFlowUITests: XCTestCase {
    let app = XCUIApplication()

    override func setUp() {
        continueAfterFailure = false
        app.launchArguments = [
            "-AppleLanguages", "(en)",
            "-AppleLocale", "en_US",
            "-DemoSessionDetailRegression",
        ]
        app.launch()
        let tryDemo = app.buttons["try-demo"]
        XCTAssertTrue(tryDemo.waitForExistence(timeout: 15), "try-demo")
        tryDemo.tap()
        let menu = app.descendants(matching: .any)["menu"].firstMatch
        XCTAssertTrue(menu.waitForExistence(timeout: 15), "menu")
        menu.tap()
        let row = app.descendants(matching: .any)["session-Queue steer session"].firstMatch
        XCTAssertTrue(row.waitForExistence(timeout: 15), "drawer row Queue steer session")
        row.tap()
        XCTAssertTrue(app.buttons["session-info"].waitForExistence(timeout: 10), "session page")
    }

    func testInlineQueuedBubblesEditReorderMergeSteerAndUndo() {
        // 1. Pre-seeded queued message renders inline at the foot of the stream with full readable text and no dock card.
        let q0 = app.descendants(matching: .any)["thread-queued-0"].firstMatch
        XCTAssertTrue(q0.waitForExistence(timeout: 10), "initial inline queued bubble")
        let bubble0 = app.buttons["thread-queue-bubble-0"]
        XCTAssertTrue(bubble0.exists && bubble0.label.contains("returning flashes blank"), "full text shown: \(bubble0.label)")
        XCTAssertTrue(app.staticTexts["Next turn"].exists, "single item status")

        // 2. Queue two additional follow-ups via long-press on Send (no inline Queue pill); scroll stays pinned to the bottom.
        let composer = app.descendants(matching: .any)["thread-composer"].firstMatch
        XCTAssertTrue(composer.waitForExistence(timeout: 5))
        composer.tap()
        composer.typeText("Run favorite unit tests")
        XCTAssertFalse(app.buttons["thread-queue"].exists, "no inline Queue pill while running")
        let sendBtn = app.buttons["thread-send"]
        XCTAssertTrue(sendBtn.waitForExistence(timeout: 5) && sendBtn.isEnabled, "Send button ready")
        sendBtn.press(forDuration: 1.0)
        let queueMenu = app.buttons["Queue for Next Turn"]
        XCTAssertTrue(queueMenu.waitForExistence(timeout: 5), "Send context menu shows Queue for Next Turn")
        queueMenu.tap()

        XCTAssertTrue(app.descendants(matching: .any)["thread-queued-1"].waitForExistence(timeout: 5), "2nd queued bubble")

        composer.tap()
        composer.typeText("Verify light mode contrast")
        XCTAssertTrue(sendBtn.wait(for: \.isEnabled, toEqual: true, timeout: 5))
        sendBtn.press(forDuration: 1.0)
        XCTAssertTrue(queueMenu.waitForExistence(timeout: 5), "Send context menu shows Queue for Next Turn again")
        queueMenu.tap()

        XCTAssertTrue(app.descendants(matching: .any)["thread-queued-2"].waitForExistence(timeout: 5), "3rd queued bubble")
        XCTAssertTrue(app.staticTexts["Next #1"].exists && app.staticTexts["Next #2"].exists && app.staticTexts["Next #3"].exists)
        XCTAssertTrue(app.staticTexts["3 queued"].exists, "multi-item batch footer")

        // Dismiss composer keyboard before scrolling up.
        let conv = app.scrollViews.firstMatch
        conv.coordinate(withNormalizedOffset: CGVector(dx: 0.2, dy: 0.25)).tap()
        _ = app.keyboards.firstMatch.waitForNonExistence(timeout: 3)
        for _ in 0..<5 {
            let start = conv.coordinate(withNormalizedOffset: CGVector(dx: 0.5, dy: 0.30))
            let finish = conv.coordinate(withNormalizedOffset: CGVector(dx: 0.5, dy: 0.85))
            start.press(forDuration: 0.02, thenDragTo: finish)
        }
        let toEnd = app.buttons["to-end"]
        XCTAssertTrue(toEnd.waitForExistence(timeout: 5), "to-end button appears when scrolled up")
        XCTAssertTrue(toEnd.label.contains("3 queued"), "to-end shows queued count: \(toEnd.label)")
        toEnd.tap()
        XCTAssertTrue(toEnd.waitForNonExistence(timeout: 5), "scrolled back to pending bubbles")

        // 3. Inline direct edit: tapping Edit opens inline field, hides bottom composer while typing, and saves in place.
        let edit1 = app.buttons["thread-queue-edit-1"]
        XCTAssertTrue(edit1.waitForExistence(timeout: 5) && edit1.isHittable)
        edit1.tap()

        let editInput = app.descendants(matching: .any)["thread-queue-edit-input"].firstMatch
        XCTAssertTrue(editInput.waitForExistence(timeout: 5), "inline queue edit input")
        XCTAssertTrue(app.keyboards.firstMatch.waitForExistence(timeout: 5), "keyboard opens on inline queue edit")
        XCTAssertFalse(app.descendants(matching: .any)["thread-composer"].exists, "bottom composer hides while editing inline bubble")

        editInput.typeText(" offline")
        app.buttons["thread-queue-edit-save"].tap()
        XCTAssertTrue(app.descendants(matching: .any)["thread-composer"].waitForExistence(timeout: 5), "bottom composer returns after Save")
        XCTAssertTrue(app.buttons["thread-queue-bubble-1"].label.contains("Run favorite unit tests offline"),
                      "updated text saved in place: \(app.buttons["thread-queue-bubble-1"].label)")

        // 4. Move up reorders #2 ahead of #1.
        app.buttons["thread-queue-up-1"].tap()
        let predMoved = NSPredicate(format: "label CONTAINS %@", "Run favorite unit tests offline")
        expectation(for: predMoved, evaluatedWith: app.buttons["thread-queue-bubble-0"])
        waitForExpectations(timeout: 5)

        // 5. Steer promotes #1 into the active turn with "Joined this turn" note while #2 and #3 remain queued.
        app.buttons["thread-queue-promote-0"].tap()
        XCTAssertTrue(app.staticTexts["Joined this turn"].waitForExistence(timeout: 5), "steered bubble shows Joined this turn note")
        XCTAssertTrue(app.staticTexts["2 queued"].waitForExistence(timeout: 5), "2 items remain queued")

        // 6. Merge into one combines the remaining 2 queued items into a single pending bubble.
        app.buttons["thread-queue-merge"].tap()
        XCTAssertTrue(app.descendants(matching: .any)["thread-queued-1"].waitForNonExistence(timeout: 5), "merged down to 1 bubble")
        let mergedLabel = app.buttons["thread-queue-bubble-0"].label
        XCTAssertTrue(mergedLabel.contains("returning flashes blank") && mergedLabel.contains("Verify light mode contrast"),
                      "merged text contains both items: \(mergedLabel)")

        // 7. Withdraw removes the bubble and Undo restores it.
        app.buttons["thread-queue-cancel-0"].tap()
        XCTAssertTrue(app.descendants(matching: .any)["thread-queued-0"].waitForNonExistence(timeout: 5), "bubble withdrawn")
        let undoBtn = app.buttons["Undo"]
        XCTAssertTrue(undoBtn.waitForExistence(timeout: 5), "Undo toast appears")
        undoBtn.tap()
        XCTAssertTrue(app.descendants(matching: .any)["thread-queued-0"].waitForExistence(timeout: 5), "Undo restores withdrawn bubble")
        XCTAssertTrue(app.buttons["thread-queue-bubble-0"].label.contains("Verify light mode contrast"))
    }

    func testChineseInlineQueuedBubblesLabelsAndSteer() {
        app.terminate()
        app.launchArguments = [
            "-AppleLanguages", "(zh-Hans)",
            "-AppleLocale", "zh_CN",
            "-DemoSessionDetailRegression",
        ]
        app.launch()
        let tryDemo = app.buttons["try-demo"]
        XCTAssertTrue(tryDemo.waitForExistence(timeout: 15), "try-demo zh")
        tryDemo.tap()
        let menu = app.descendants(matching: .any)["menu"].firstMatch
        XCTAssertTrue(menu.waitForExistence(timeout: 15), "menu zh")
        menu.tap()
        let row = app.descendants(matching: .any)["session-Queue steer session"].firstMatch
        XCTAssertTrue(row.waitForExistence(timeout: 15), "drawer row zh")
        row.tap()
        XCTAssertTrue(app.buttons["session-info"].waitForExistence(timeout: 10), "session page zh")

        // Verify Chinese single-bubble labels: 排在下一轮 · 插话 · 编辑 · 撤回
        XCTAssertTrue(app.staticTexts["排在下一轮"].waitForExistence(timeout: 10), "排在下一轮")
        XCTAssertEqual(app.buttons["thread-queue-promote-0"].label, "插话")
        XCTAssertEqual(app.buttons["thread-queue-edit-0"].label, "编辑")
        XCTAssertEqual(app.buttons["thread-queue-cancel-0"].label, "撤回")

        // Queue a 2nd message in Chinese via long-press on Send (no inline Queue pill) and verify multi-bubble Chinese batch labels
        let composer = app.descendants(matching: .any)["thread-composer"].firstMatch
        composer.tap()
        composer.typeText("顺便跑一下收藏单测")
        XCTAssertFalse(app.buttons["thread-queue"].exists, "no inline Queue pill in Chinese")
        let sendBtn = app.buttons["thread-send"]
        XCTAssertTrue(sendBtn.waitForExistence(timeout: 5) && sendBtn.isEnabled)
        sendBtn.press(forDuration: 1.0)
        let queueMenu = app.buttons["排到下一轮"]
        XCTAssertTrue(queueMenu.waitForExistence(timeout: 5), "长按发送键弹出「排到下一轮」")
        queueMenu.tap()

        XCTAssertTrue(app.staticTexts["下一轮 #1"].waitForExistence(timeout: 5))
        XCTAssertTrue(app.staticTexts["下一轮 #2"].exists)
        XCTAssertEqual(app.buttons["thread-queue-up-1"].label, "前移")
        XCTAssertTrue(app.staticTexts["共 2 条待发"].exists)
        XCTAssertEqual(app.buttons["thread-queue-merge"].label, "合并为一条")
        XCTAssertEqual(app.buttons["thread-queue-steer-all"].label, "全部插话")

        // Steer #2 into active turn and verify 已并入当前轮 note
        app.buttons["thread-queue-promote-1"].tap()
        XCTAssertTrue(app.staticTexts["已并入当前轮"].waitForExistence(timeout: 5), "已并入当前轮 note")

        composer.tap()
        composer.typeText("Keep focus on this turn")
        sendBtn.tap()
        XCTAssertTrue(app.staticTexts["Keep focus on this turn"].waitForExistence(timeout: 5), "plain Send steers into this turn")
        XCTAssertFalse(app.descendants(matching: .any)["thread-queued-1"].exists, "plain Send leaves the remaining queue alone")
    }
}

final class ToolApprovalFlowUITests: XCTestCase {
    let app = XCUIApplication()

    override func setUp() {
        continueAfterFailure = false
    }

    private func openToolApprovalSession(lang: String, locale: String) {
        app.launchArguments = [
            "-AppleLanguages", "(\(lang))",
            "-AppleLocale", locale,
            "-DemoToolApprovalFlow",
        ]
        app.launch()
        let tryDemo = app.buttons["try-demo"]
        XCTAssertTrue(tryDemo.waitForExistence(timeout: 15), "try-demo")
        tryDemo.tap()
        let menu = app.descendants(matching: .any)["menu"].firstMatch
        XCTAssertTrue(menu.waitForExistence(timeout: 15), "menu")
        menu.tap()
        let row = app.descendants(matching: .any)["session-Tool approval flow session"].firstMatch
        XCTAssertTrue(row.waitForExistence(timeout: 15), "drawer row Tool approval flow session")
        row.tap()
        XCTAssertTrue(app.buttons["session-info"].waitForExistence(timeout: 10), "session page")
    }

    func testChineseTrustLadderModeSwitchAndFullAccess() {
        openToolApprovalSession(lang: "zh-Hans", locale: "zh_CN")

        let card = app.descendants(matching: .any)["thread-request"].firstMatch
        XCTAssertTrue(card.waitForExistence(timeout: 10), "tool approval card")

        let onceSeg = app.buttons["thread-scope-once"]
        let alwaysSeg = app.buttons["thread-scope-always"]
        let fullSeg = app.buttons["thread-scope-full"]
        let allowOnceBtn = app.buttons["thread-allow-once"]
        let denyBtn = app.buttons["thread-deny"]
        let modeBtn = app.buttons["thread-request-mode"]

        XCTAssertTrue(onceSeg.exists && onceSeg.isHittable, "仅这次 segment")
        XCTAssertTrue(alwaysSeg.exists && alwaysSeg.isHittable, "一直允许 segment")
        XCTAssertTrue(fullSeg.exists && fullSeg.isHittable, "完全访问 segment")
        XCTAssertTrue(allowOnceBtn.exists && allowOnceBtn.isHittable, "这次允许 CTA")
        XCTAssertTrue(denyBtn.exists && denyBtn.isHittable, "拒绝 button")
        XCTAssertTrue(modeBtn.exists && modeBtn.isHittable, "mode button")
        XCTAssertTrue(modeBtn.label.contains("受控审批"), "initial mode pill: \(modeBtn.label)")

        // Verify the CTA stays comfortably wide (not cramped into a wrapped narrow pill).
        XCTAssertGreaterThan(allowOnceBtn.frame.width, 220, "primary CTA uses full card width")
        XCTAssertLessThan(allowOnceBtn.frame.height, 56, "primary CTA stays single-line height")

        // Switch segment -> 一直允许
        alwaysSeg.tap()
        let allowAlwaysBtn = app.buttons["thread-allow-always"]
        XCTAssertTrue(allowAlwaysBtn.waitForExistence(timeout: 3) && allowAlwaysBtn.isHittable)
        XCTAssertEqual(allowAlwaysBtn.label, "一直允许")

        // Switch segment -> 完全访问
        fullSeg.tap()
        let allowFullBtn = app.buttons["thread-allow-full"]
        XCTAssertTrue(allowFullBtn.waitForExistence(timeout: 3) && allowFullBtn.isHittable)
        XCTAssertTrue(allowFullBtn.label.contains("开启完全访问并允许"), "full access CTA: \(allowFullBtn.label)")

        // Open in-card Permission Mode picker and switch to 智能自动 (.auto = rawValue 3)
        modeBtn.tap()
        let backBtn = app.buttons["thread-mode-back"]
        XCTAssertTrue(backBtn.waitForExistence(timeout: 5), "in-card mode picker back button")
        let smartAutoRow = app.buttons["thread-request-mode-3"]
        XCTAssertTrue(smartAutoRow.waitForExistence(timeout: 5) && smartAutoRow.isHittable, "Smart Auto mode row")
        smartAutoRow.tap()

        XCTAssertTrue(modeBtn.waitForExistence(timeout: 5), "returned to approval view after picking mode")
        XCTAssertTrue(modeBtn.label.contains("智能自动"), "updated mode pill: \(modeBtn.label)")
        XCTAssertTrue(app.staticTexts["已切换为智能自动"].waitForExistence(timeout: 5), "mode switched notice")

        // Turn on Full Access & approve in one flow via the Full Access CTA
        fullSeg.tap()
        XCTAssertTrue(allowFullBtn.waitForExistence(timeout: 3) && allowFullBtn.isHittable)
        allowFullBtn.tap()
        XCTAssertTrue(card.waitForNonExistence(timeout: 10), "approval card dismisses after Full Access & Allow")
    }
}
