import UIKit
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
            || name.contains("testLightboxSaveToPhotosDoesNotCrash")
            || name.contains("testNestedListAndMarkdownSelectionPixelAlignmentDragAndCopy")
            || name.contains("testCrossParagraphHandleDragQuoteMarkDetailsAndHerBubbleSelection")
            || name.contains("testScrollingOverFilesAndChangesDoesNotMisfire")
            || name.contains("testGitBranchPopoverPositioning") {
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
        XCTAssertFalse(element(containing: "Changes").exists, "Task Info should not display session changes list")
        XCTAssertFalse(element(containing: "改动").exists, "Task Info should not display Chinese session changes list")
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

    /// Backgrounding a long coding session while scrolled up and returning after >80 new items arrive (disjoint tail)
    /// must preserve the exact reading position instead of jumping into the new tail, and flush to the latest turn when
    /// tapping Back to the Bottom.
    func testBackgroundResumePreservesScrollPositionOnDisjointTail() {
        app.launchArguments = ["-AppleLanguages", "(en)", "-AppleLocale", "en_US", "-DemoBackgroundDisjointTail"]
        app.launch()
        let tryDemo = app.buttons["try-demo"]
        XCTAssertTrue(tryDemo.waitForExistence(timeout: 15), "try-demo")
        tryDemo.tap()
        openOverview()
        openSessionFromDrawer("Paginated 60-turn session")

        let latest60 = text(beginningWith: "Paged latest #60")
        XCTAssertTrue(waitUntil(timeout: 8) { latest60.exists && self.isVisibleInViewport(latest60) },
                      "60-turn session opens at turn #60")

        // Scroll up well into mid-history so atEnd == false and to-end button appears.
        for _ in 0 ..< 5 { app.swipeDown() }
        XCTAssertTrue(app.buttons["to-end"].waitForExistence(timeout: 5), "scrolled up away from bottom")
        sleep(1)

        let win = app.windows.firstMatch
        func visiblePagedTexts() -> [(label: String, minY: CGFloat)] {
            let vpMinY = win.frame.minY + 100
            let vpMaxY = win.frame.maxY - 120
            guard let snap = try? app.snapshot() else { return [] }
            var out: [(String, CGFloat)] = []
            func walk(_ node: XCUIElementSnapshot) {
                if node.elementType == .staticText, node.label.hasPrefix("Paged ") {
                    let f = node.frame
                    if f.height > 0, f.minY >= vpMinY, f.maxY <= vpMaxY {
                        out.append((node.label, f.minY))
                    }
                }
                for child in node.children { walk(child) }
            }
            walk(snap)
            return out.sorted { $0.1 < $1.1 }
        }

        let before = visiblePagedTexts()
        guard let anchor = before.first else {
            XCTFail("expected at least one visible Paged landmark before backgrounding")
            return
        }

        // Background the app (DemoService triggers a 90-item disjoint tail burst on Watch reconnect) and return.
        XCUIDevice.shared.press(.home)
        sleep(2)
        app.activate()
        sleep(2)

        let after = visiblePagedTexts()
        let matched = after.first { $0.label == anchor.label }
        XCTAssertNotNil(matched, "reading landmark '\(anchor.label)' must remain visible after background disjoint tail; after=\(after)")
        if let matched {
            XCTAssertEqual(matched.minY, anchor.minY, accuracy: 6,
                           "scroll position must stay anchored after background resume (\(anchor.minY) -> \(matched.minY))")
        }
        XCTAssertTrue(app.buttons["to-end"].exists, "to-end button remains available while holding deferred tail")

        // Tapping Back to the Bottom flushes the deferred tail and lands on the latest burst turn #105.
        app.buttons["to-end"].tap()
        let latest105 = text(beginningWith: "Paged burst latest #105")
        XCTAssertTrue(waitUntil(timeout: 8) { latest105.exists && self.isVisibleInViewport(latest105) },
                      "tapping to-end should flush deferred tail and reveal Paged burst latest #105")
        XCTAssertTrue(app.buttons["to-end"].waitForNonExistence(timeout: 5), "settled cleanly at bottom")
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
        if shot1.frame.midY < 140 {
            let s = app.windows.firstMatch.coordinate(withNormalizedOffset: CGVector(dx: 0.5, dy: 0.35))
            let e = app.windows.firstMatch.coordinate(withNormalizedOffset: CGVector(dx: 0.5, dy: 0.58))
            s.press(forDuration: 0.08, thenDragTo: e, withVelocity: .slow, thenHoldForDuration: 0.35)
            waitForStableY(shot1)
        }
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

    // MARK: - Selection Alignment, Handle Dragging, and Copy Regression Suite

    private struct SelectionPixelReport {
        var highlightBounds: CGRect = .null
        var rowRanges: [ClosedRange<CGFloat>] = []
        var gutterHighlightPixels = 0
        var totalHighlightPixels = 0
        var startKnob: CGPoint?
        var endKnob: CGPoint?
    }

    /// Compares `before` (unselected) and `after` (selected) screenshots in screen-point coordinates, separating
    /// opaque selection handles from translucent selection highlight rectangles and counting any highlight pixels
    /// that leaked into `leftGutter` (e.g. left of a nested list item's text column).
    private func inspectSelectionPixels(
        before: UIImage,
        after: UIImage,
        in region: CGRect,
        leftGutter: CGRect? = nil,
        excluded: [CGRect] = [],
        whiteTint: Bool = false
    ) -> SelectionPixelReport {
        var report = SelectionPixelReport()
        guard let cg0 = before.cgImage, let cg1 = after.cgImage,
              cg0.width == cg1.width, cg0.height == cg1.height,
              before.size.width > 0, before.size.height > 0 else { return report }
        let w = cg0.width, h = cg0.height
        let scale = CGFloat(w) / before.size.width
        let space = CGColorSpaceCreateDeviceRGB()
        let info = CGImageAlphaInfo.premultipliedLast.rawValue
        var buf0 = [UInt8](repeating: 0, count: w * h * 4)
        var buf1 = [UInt8](repeating: 0, count: w * h * 4)
        guard let ctx0 = CGContext(data: &buf0, width: w, height: h, bitsPerComponent: 8, bytesPerRow: w * 4, space: space, bitmapInfo: info),
              let ctx1 = CGContext(data: &buf1, width: w, height: h, bitsPerComponent: 8, bytesPerRow: w * 4, space: space, bitmapInfo: info)
        else { return report }
        ctx0.draw(cg0, in: CGRect(x: 0, y: 0, width: w, height: h))
        ctx1.draw(cg1, in: CGRect(x: 0, y: 0, width: w, height: h))

        let pxRegion = CGRect(x: region.minX * scale, y: region.minY * scale, width: region.width * scale, height: region.height * scale)
            .intersection(CGRect(x: 0, y: 0, width: CGFloat(w), height: CGFloat(h))).integral
        guard !pxRegion.isNull, !pxRegion.isEmpty else { return report }
        let pxExcluded = excluded.map { CGRect(x: $0.minX * scale, y: $0.minY * scale, width: $0.width * scale, height: $0.height * scale) }
        let pxGutter = leftGutter.map { CGRect(x: $0.minX * scale, y: $0.minY * scale, width: $0.width * scale, height: $0.height * scale) }

        let minRowHighlightPx = max(6, Int(8 * scale))
        let rx0 = Int(pxRegion.minX), rx1 = Int(pxRegion.maxX)
        let ry0 = Int(pxRegion.minY), ry1 = Int(pxRegion.maxY)
        let rw = max(1, rx1 - rx0), rh = max(1, ry1 - ry0)
        var handleMask = [Bool](repeating: false, count: rw * rh)
        var handlePts: [(x: Int, y: Int)] = []

        // Pass 1: locate opaque lollipop handle pixels (knobs + stems) so we can exclude their 2.5pt anti-aliased
        // perimeter rim from highlight bounds and gutter bleed counts.
        for py in ry0 ..< ry1 {
            for px in rx0 ..< rx1 {
                let off = (py * w + px) * 4
                let r0 = Int(buf0[off]), b0 = Int(buf0[off + 2])
                let r1 = Int(buf1[off]), g1 = Int(buf1[off + 1]), b1 = Int(buf1[off + 2])
                let dr = r1 - r0, db = b1 - b0
                let isHandle: Bool
                if whiteTint {
                    isHandle = r1 >= 232 && g1 >= 232 && b1 >= 232 && dr >= 70
                } else {
                    let blueGain = db - dr
                    isHandle = b1 >= 185 && (b1 - r1) >= 115 && blueGain >= 105
                }
                if isHandle {
                    handlePts.append((px, py))
                    handleMask[(py - ry0) * rw + (px - rx0)] = true
                }
            }
        }

        let rimRadius = max(2, Int(ceil(2.5 * scale)))
        func nearHandle(_ px: Int, _ py: Int) -> Bool {
            guard !handlePts.isEmpty else { return false }
            let lx = px - rx0, ly = py - ry0
            let yLo = max(0, ly - rimRadius), yHi = min(rh - 1, ly + rimRadius)
            let xLo = max(0, lx - rimRadius), xHi = min(rw - 1, lx + rimRadius)
            for ny in yLo ... yHi {
                let base = ny * rw
                for nx in xLo ... xHi where handleMask[base + nx] {
                    return true
                }
            }
            return false
        }

        // Pass 2: measure pure translucent highlight bands (excluding edit menu glass & handle anti-aliased rims).
        var minHX = Int.max, maxHX = Int.min, minHY = Int.max, maxHY = Int.min
        var firstRowMinHX = Int.max
        var lastRowMaxHX = Int.min
        var activeRowStart: Int?

        for py in ry0 ..< ry1 {
            var rowCount = 0
            var rowMinX = Int.max
            var rowMaxX = Int.min
            for px in rx0 ..< rx1 {
                if nearHandle(px, py) { continue }
                let pt = CGPoint(x: CGFloat(px) + 0.5, y: CGFloat(py) + 0.5)
                if pxExcluded.contains(where: { $0.contains(pt) }) { continue }
                let off = (py * w + px) * 4
                let r0 = Int(buf0[off]), g0 = Int(buf0[off + 1]), b0 = Int(buf0[off + 2])
                let r1 = Int(buf1[off]), g1 = Int(buf1[off + 1]), b1 = Int(buf1[off + 2])
                let dr = r1 - r0, dg = g1 - g0, db = b1 - b0

                let isHighlight: Bool
                if whiteTint {
                    isHighlight = dr >= 14 && dg >= 12
                } else {
                    let blueGain = db - dr
                    isHighlight = blueGain >= 14 && (b1 - r1) >= 12
                }
                if isHighlight {
                    rowCount += 1
                    rowMinX = min(rowMinX, px)
                    rowMaxX = max(rowMaxX, px)
                    report.totalHighlightPixels += 1
                    if let g = pxGutter, g.contains(pt) {
                        report.gutterHighlightPixels += 1
                    }
                }
            }
            if rowCount >= minRowHighlightPx {
                if minHY == Int.max || py <= minHY + Int(4 * scale) {
                    firstRowMinHX = min(firstRowMinHX, rowMinX)
                }
                if maxHY == Int.min || py >= maxHY - Int(4 * scale) {
                    if maxHY == Int.min || py > maxHY + Int(4 * scale) {
                        lastRowMaxHX = rowMaxX
                    } else {
                        lastRowMaxHX = max(lastRowMaxHX, rowMaxX)
                    }
                }
                minHX = min(minHX, rowMinX)
                maxHX = max(maxHX, rowMaxX)
                minHY = min(minHY, py)
                maxHY = max(maxHY, py)
                if activeRowStart == nil { activeRowStart = py }
            } else if let start = activeRowStart {
                if CGFloat(py - start) >= 6 * scale {
                    report.rowRanges.append((CGFloat(start) / scale) ... (CGFloat(py) / scale))
                }
                activeRowStart = nil
            }
        }
        if let start = activeRowStart, CGFloat(ry1 - start) >= 6 * scale {
            report.rowRanges.append((CGFloat(start) / scale) ... (CGFloat(ry1) / scale))
        }
        if minHX <= maxHX, minHY <= maxHY {
            report.highlightBounds = CGRect(
                x: CGFloat(minHX) / scale,
                y: CGFloat(minHY) / scale,
                width: CGFloat(maxHX - minHX + 1) / scale,
                height: CGFloat(maxHY - minHY + 1) / scale
            )
        }
        if !handlePts.isEmpty, minHY <= maxHY {
            let knobBand = Int(13 * scale)
            let topCandidates = handlePts.filter { $0.y <= minHY + Int(8 * scale) }
            if let topY = topCandidates.map(\.y).min() {
                let topCluster = topCandidates.filter { $0.y <= topY + knobBand }
                let cx = CGFloat(topCluster.map(\.x).reduce(0, +)) / CGFloat(topCluster.count) / scale
                let cy = CGFloat(topCluster.map(\.y).reduce(0, +)) / CGFloat(topCluster.count) / scale
                report.startKnob = CGPoint(x: cx, y: cy)
            }
            let botCandidates = handlePts.filter { $0.y >= maxHY - Int(8 * scale) }
            if let botY = botCandidates.map(\.y).max() {
                let botCluster = botCandidates.filter { $0.y >= botY - knobBand }
                let cx = CGFloat(botCluster.map(\.x).reduce(0, +)) / CGFloat(botCluster.count) / scale
                let cy = CGFloat(botCluster.map(\.y).reduce(0, +)) / CGFloat(botCluster.count) / scale
                report.endKnob = CGPoint(x: cx, y: cy)
            }
        }
        if !report.highlightBounds.isNull {
            if report.startKnob == nil {
                let startX = firstRowMinHX < Int.max ? CGFloat(firstRowMinHX) / scale : report.highlightBounds.minX
                report.startKnob = CGPoint(x: startX + 1, y: report.highlightBounds.minY - 6)
            }
            if report.endKnob == nil {
                let endX = lastRowMaxHX > Int.min ? CGFloat(lastRowMaxHX) / scale : report.highlightBounds.maxX
                report.endKnob = CGPoint(x: endX - 1, y: report.highlightBounds.maxY + 6)
            }
        }
        return report
    }

    private func currentEditMenuExclusionRects() -> [CGRect] {
        var out: [CGRect] = []
        let items = app.menuItems.allElementsBoundByIndex.filter(\.exists)
        if !items.isEmpty {
            let union = items.map(\.frame).reduce(CGRect.null) { $0.union($1) }
            if !union.isNull {
                out.append(union.insetBy(dx: -36, dy: -2))
            }
        }
        return out
    }

    private func attachShot(_ image: UIImage, named title: String) {
        let att = XCTAttachment(image: image)
        att.name = title
        att.lifetime = .keepAlways
        add(att)
    }

    private func settledEditMenuItem(_ title: String, timeout: TimeInterval = 12) -> XCUIElement? {
        var last: CGRect?
        var checks = 0
        let deadline = Date().addingTimeInterval(timeout)
        while Date() < deadline {
            if let item = [app.menuItems[title], app.buttons[title]].first(where: { $0.exists && $0.isHittable }) {
                let frame = item.frame
                if let last, abs(last.minX - frame.minX) < 1, abs(last.minY - frame.minY) < 1 {
                    return item
                }
                last = frame
                usleep(150_000)
                continue
            }
            last = nil
            checks += 1
            if checks >= 3, checks % 4 == 0 {
                let visible = app.menuItems.allElementsBoundByIndex.filter(\.isHittable).sorted { $0.frame.minX < $1.frame.minX }
                if let right = visible.last {
                    let rowY = right.frame.midY
                    let chevrons = app.buttons.allElementsBoundByIndex.filter {
                        $0.isHittable && abs($0.frame.midY - rowY) < 18 && $0.frame.minX >= right.frame.maxX - 8 && $0.frame.width < 60
                    }
                    if let next = chevrons.min(by: { $0.frame.minX < $1.frame.minX }) {
                        next.tap()
                    } else if let left = visible.first, right.frame.minX > left.frame.minX + 20 {
                        right.coordinate(withNormalizedOffset: CGVector(dx: 0.5, dy: 0.5))
                            .press(forDuration: 0.02, thenDragTo: left.coordinate(withNormalizedOffset: CGVector(dx: 0.5, dy: 0.5)))
                    }
                }
            }
            usleep(150_000)
        }
        return nil
    }

    private func pressAt(_ point: CGPoint, duration: TimeInterval = 0.75) {
        app.coordinate(withNormalizedOffset: .zero)
            .withOffset(CGVector(dx: point.x, dy: point.y))
            .press(forDuration: duration)
    }

    private func dragPoint(from start: CGPoint, to end: CGPoint) {
        let c0 = app.coordinate(withNormalizedOffset: .zero).withOffset(CGVector(dx: start.x, dy: start.y))
        let c1 = app.coordinate(withNormalizedOffset: .zero).withOffset(CGVector(dx: end.x, dy: end.y))
        c0.press(forDuration: 0.14, thenDragTo: c1, withVelocity: .slow, thenHoldForDuration: 0.18)
    }

    /// Reads the copied clipboard string inside `Hermesh.app` itself by pasting into `composer` (avoiding iOS's
    /// cross-process UIPasteboard permission alert), then clears `composer` and dismisses the keyboard.
    private func readClipboardViaComposer(_ composerID: String = "thread-composer") -> String {
        let field = app.descendants(matching: .any)[composerID].firstMatch
        XCTAssertTrue(field.waitForExistence(timeout: 8), composerID)
        func menuAction(_ title: String) -> XCUIElement? {
            [app.menuItems[title], app.buttons[title]].first { $0.exists && $0.isHittable }
        }
        field.tap()
        _ = app.keyboards.firstMatch.waitForExistence(timeout: 4)
        for _ in 0 ..< 4 where menuAction("粘贴") == nil {
            field.tap()
            if !waitUntil(timeout: 1.2, { menuAction("粘贴") != nil }) {
                field.press(forDuration: 0.9)
            }
            _ = waitUntil(timeout: 2.0) { menuAction("粘贴") != nil }
        }
        guard let paste = menuAction("粘贴") else {
            XCTFail("Paste menu item not found in \(composerID)")
            return ""
        }
        paste.tap()
        usleep(300_000)
        let pasted = (field.value as? String) ?? ""

        // Clear composer so subsequent checks start clean.
        for _ in 0 ..< 3 where menuAction("全选") == nil {
            field.press(forDuration: 0.9)
            _ = waitUntil(timeout: 1.8) { menuAction("全选") != nil }
        }
        if let selectAll = menuAction("全选") {
            selectAll.tap()
            usleep(150_000)
            field.typeText(XCUIKeyboardKey.delete.rawValue)
        }
        _ = waitUntil(timeout: 3) {
            let v = (field.value as? String) ?? ""
            return v.isEmpty || v == field.placeholderValue
        }
        app.windows.firstMatch.coordinate(withNormalizedOffset: CGVector(dx: 0.04, dy: 0.28)).tap()
        _ = app.keyboards.firstMatch.waitForNonExistence(timeout: 4)
        usleep(250_000)
        return pasted
    }

    private func waitForStableY(_ element: XCUIElement, timeout: TimeInterval = 3.0) {
        var prev = element.frame.minY
        _ = waitUntil(timeout: timeout) {
            usleep(220_000)
            let cur = element.frame.minY
            defer { prev = cur }
            return abs(cur - prev) < 0.5
        }
    }

    /// End-to-end pixel alignment, handle dragging, and clipboard verification across nested lists (the exact mobile
    /// bug report layout), headings, GFM inline HTML (`<sup>`/`<kbd>`), inline code, task lists, callouts, and owner bubbles.
    func testNestedListAndMarkdownSelectionPixelAlignmentDragAndCopy() throws {
        app.launchArguments = [
            "-AppleLanguages", "(zh-Hans)",
            "-AppleLocale", "zh_CN",
            "-DemoDarkAppearance",
            "-DemoSelectionRegression",
        ]
        app.launch()
        let tryDemo = app.buttons["try-demo"]
        XCTAssertTrue(tryDemo.waitForExistence(timeout: 15), "try-demo")
        tryDemo.tap()

        openSessionFromDrawer("Release Audit Selection")
        let selecting = app.textViews["selecting-text"]
        let winFrame = app.windows.firstMatch.frame

        // Scroll slightly if needed so the entire nested list section sits comfortably inside the middle viewport.
        let heading = text(beginningWith: "发版前各端核对清单")
        let androidItem = text(beginningWith: "Android / Android TV / Windows:")
        let hongmengItem = text(beginningWith: "鸿蒙：从未单独发布")
        let macTranscoder = text(beginningWith: "Mac 转码器：无改动")
        XCTAssertTrue(androidItem.waitForExistence(timeout: 10), "nested Android list item")
        XCTAssertTrue(hongmengItem.waitForExistence(timeout: 10), "nested HarmonyOS list item")
        waitForStableY(androidItem)
        for _ in 0 ..< 4 where androidItem.frame.maxY > winFrame.height - 180 {
            let s = app.windows.firstMatch.coordinate(withNormalizedOffset: CGVector(dx: 0.5, dy: 0.68))
            let e = app.windows.firstMatch.coordinate(withNormalizedOffset: CGVector(dx: 0.5, dy: 0.46))
            s.press(forDuration: 0.08, thenDragTo: e, withVelocity: .slow, thenHoldForDuration: 0.35)
            usleep(350_000)
        }
        for _ in 0 ..< 4 where androidItem.frame.minY < 160 {
            let s = app.windows.firstMatch.coordinate(withNormalizedOffset: CGVector(dx: 0.5, dy: 0.38))
            let e = app.windows.firstMatch.coordinate(withNormalizedOffset: CGVector(dx: 0.5, dy: 0.58))
            s.press(forDuration: 0.08, thenDragTo: e, withVelocity: .slow, thenHoldForDuration: 0.35)
            usleep(350_000)
        }
        waitForStableY(androidItem)

        let replyLeft = heading.exists ? heading.frame.minX : 16
        let macFrame = macTranscoder.frame
        let androidFrame = androidItem.frame
        let hongmengFrame = hongmengItem.frame
        XCTAssertGreaterThan(androidFrame.minX, replyLeft + 30, "nested list text column is indented past outer and inner markers")
        XCTAssertGreaterThan(androidFrame.height, 42, "nested Android item wraps across multiple lines: \(androidFrame)")

        let beforeNested = app.screenshot().image
        attachShot(beforeNested, named: "1-Before nested list selection")

        // 1. Touch-and-hold on line 1 of the nested Android list item (below heading, GFM HTML, and prior nested list).
        pressAt(CGPoint(x: androidFrame.minX + 22, y: androidFrame.minY + 12))
        XCTAssertFalse(app.buttons["选择文本"].exists, "no intermediate Select Text popup")
        XCTAssertTrue(selecting.waitForExistence(timeout: 8), "selecting-text active on nested list item")
        usleep(400_000)

        let initialPicked = (selecting.value as? String) ?? ""
        XCTAssertTrue(!initialPicked.isEmpty && "Android / Android TV / Windows".contains(initialPicked),
                      "pressing line 1 of Android item must select Android words, not upper item (got “\(initialPicked)”)")
        XCTAssertFalse(initialPicked.contains("转码器") || initialPicked.contains("0.33.1"),
                       "must not drift into upper list item: \(initialPicked)")

        let afterInitial = app.screenshot().image
        attachShot(afterInitial, named: "2-Nested list initial word selection")
        let scanRegion = CGRect(
            x: max(4, replyLeft - 4),
            y: max(92, macFrame.minY - 16),
            width: winFrame.width - 40 - max(4, replyLeft - 4),
            height: hongmengFrame.maxY - max(92, macFrame.minY - 16) + 28
        )
        let leftGutter = CGRect(
            x: max(4, replyLeft - 2),
            y: androidFrame.minY - 2,
            width: max(6, androidFrame.minX - max(4, replyLeft - 2) - 4),
            height: hongmengFrame.maxY - androidFrame.minY + 6
        )
        let initialDiff = inspectSelectionPixels(
            before: beforeNested,
            after: afterInitial,
            in: scanRegion,
            leftGutter: leftGutter,
            excluded: currentEditMenuExclusionRects()
        )
        XCTAssertFalse(initialDiff.highlightBounds.isNull, "blue selection highlight pixels detected")
        XCTAssertEqual(initialDiff.highlightBounds.minY, androidFrame.minY, accuracy: 4.5,
                       "line 1 selection highlight top must align with Android text frame top (\(androidFrame.minY)), got \(initialDiff.highlightBounds)")
        XCTAssertLessThanOrEqual(initialDiff.highlightBounds.maxY, androidFrame.minY + 34,
                                 "single-word line 1 selection must stay on line 1, got \(initialDiff.highlightBounds)")
        XCTAssertEqual(initialDiff.gutterHighlightPixels, 0,
                       "no highlight pixels may leak into left bullet gutter on line 1")

        // 2. Drag the end lollipop handle onto line 2 of the nested Android item (exact 2-line wrapped case from bug screenshot).
        // Empirical iOS 27 handle calibration: `ΔcaretY ≈ Δy - 43pt` (`fingerEndY ≈ targetCaretMidY + 64pt`).
        let knob1 = try XCTUnwrap(initialDiff.endKnob, "end handle knob for line 1 selection")
        let line2Target = CGPoint(x: min(androidFrame.minX + 145, winFrame.width - 80), y: knob1.y + 70)
        dragPoint(from: knob1, to: line2Target)
        usleep(450_000)

        let wrappedPicked = (selecting.value as? String) ?? ""
        XCTAssertTrue(wrappedPicked.contains("Android") && (wrappedPicked.contains("改动") || wrappedPicked.contains("版本") || wrappedPicked.contains("0.11.0")),
                      "dragging handle to line 2 must select across wrapped lines (got “\(wrappedPicked)”)")
        XCTAssertFalse(wrappedPicked.contains("•"), "selected words must strip list bullet markers: \(wrappedPicked)")

        let afterWrappedDrag = app.screenshot().image
        attachShot(afterWrappedDrag, named: "3-Nested list 2-line wrapped drag selection")
        let wrappedDiff = inspectSelectionPixels(
            before: beforeNested,
            after: afterWrappedDrag,
            in: scanRegion,
            leftGutter: leftGutter,
            excluded: currentEditMenuExclusionRects()
        )
        XCTAssertFalse(wrappedDiff.highlightBounds.isNull, "wrapped 2-line highlight detected")
        XCTAssertEqual(wrappedDiff.highlightBounds.minY, androidFrame.minY, accuracy: 4.5,
                       "wrapped highlight top stays aligned with Android line 1 (\(androidFrame.minY)), got \(wrappedDiff.highlightBounds)")
        XCTAssertLessThanOrEqual(wrappedDiff.highlightBounds.maxY, androidFrame.maxY + 4.5,
                                 "wrapped highlight inside Android item must not shift down into HarmonyOS item (\(androidFrame.maxY)), got \(wrappedDiff.highlightBounds)")
        XCTAssertGreaterThanOrEqual(wrappedDiff.highlightBounds.minX, androidFrame.minX - 4.5,
                                    "wrapped line 2 highlight left edge (\(wrappedDiff.highlightBounds.minX)) must stay aligned with indented text column (\(androidFrame.minX))")
        XCTAssertEqual(wrappedDiff.gutterHighlightPixels, 0,
                       "wrapped list selection must paint 0 blue highlight pixels in the left indent/bullet gutter")

        // 3. Drag the end handle further down across list items into the HarmonyOS item, then Copy & verify clipboard!
        let knob2 = try XCTUnwrap(wrappedDiff.endKnob, "end handle knob after wrapped drag")
        let crossItemTarget = CGPoint(x: min(hongmengFrame.minX + 165, winFrame.width - 70), y: hongmengFrame.midY + 62)
        dragPoint(from: knob2, to: crossItemTarget)
        usleep(450_000)

        let crossItemPicked = (selecting.value as? String) ?? ""
        XCTAssertTrue(crossItemPicked.contains("Android") && crossItemPicked.contains("0.2.0") && crossItemPicked.contains("鸿蒙"),
                      "dragging across nested list items must span Android through HarmonyOS (got “\(crossItemPicked)”)")
        XCTAssertFalse(crossItemPicked.contains("•"), "cross-item selection must omit bullet markers: \(crossItemPicked)")

        let afterCrossItem = app.screenshot().image
        attachShot(afterCrossItem, named: "4-Cross-list-item drag selection")
        let crossItemDiff = inspectSelectionPixels(
            before: beforeNested,
            after: afterCrossItem,
            in: scanRegion,
            leftGutter: leftGutter,
            excluded: currentEditMenuExclusionRects()
        )
        XCTAssertGreaterThanOrEqual(crossItemDiff.highlightBounds.maxY, hongmengFrame.minY + 10,
                                    "highlight reaches HarmonyOS item")
        XCTAssertLessThanOrEqual(crossItemDiff.highlightBounds.maxY, hongmengFrame.maxY + 5,
                                 "highlight bottom aligns with HarmonyOS item bottom (\(hongmengFrame.maxY)), got \(crossItemDiff.highlightBounds)")
        XCTAssertEqual(crossItemDiff.gutterHighlightPixels, 0,
                       "cross-item selection must still leave the left bullet gutter completely clear")

        let beforePasteCount = UIPasteboard.general.changeCount
        let copyBtn = try XCTUnwrap(settledEditMenuItem("拷贝"), "Copy in edit menu")
        copyBtn.tap()
        XCTAssertTrue(waitUntil(timeout: 5) { UIPasteboard.general.changeCount != beforePasteCount }, "Copy updated clipboard")
        let pastedCrossList = readClipboardViaComposer()
        XCTAssertTrue(selecting.waitForNonExistence(timeout: 5), "focusing composer cleared active text selection")
        XCTAssertEqual(pastedCrossList, crossItemPicked, "copied text matches exact dragged cross-list selection without markers")

        // 4. Task list item & Callout (`> [!NOTE]`) below all headings and nested lists: verify zero cumulative drift!
        let taskItem = text(beginningWith: "待确认移动端版本号递增策略")
        let calloutBody = text(beginningWith: "提示框说明：若本轮暂不递增")
        for _ in 0 ..< 4 where !calloutBody.exists || calloutBody.frame.maxY > winFrame.height - 130 {
            let s = app.windows.firstMatch.coordinate(withNormalizedOffset: CGVector(dx: 0.5, dy: 0.68))
            let e = app.windows.firstMatch.coordinate(withNormalizedOffset: CGVector(dx: 0.5, dy: 0.44))
            s.press(forDuration: 0.08, thenDragTo: e, withVelocity: .slow, thenHoldForDuration: 0.35)
            usleep(350_000)
        }
        XCTAssertTrue(taskItem.exists && calloutBody.exists, "task item and callout visible")
        waitForStableY(calloutBody)
        let taskFrame = taskItem.frame
        let calloutFrame = calloutBody.frame
        let beforeBottom = app.screenshot().image

        pressAt(CGPoint(x: taskFrame.minX + 36, y: taskFrame.midY))
        XCTAssertTrue(selecting.waitForExistence(timeout: 8), "selected task list item")
        usleep(350_000)
        let taskPicked = (selecting.value as? String) ?? ""
        XCTAssertTrue(!taskPicked.isEmpty && "待确认移动端版本号递增策略".contains(taskPicked),
                      "task list selection landed on exact task words (got “\(taskPicked)”)")
        XCTAssertFalse(taskPicked.contains("☐") || taskPicked.contains("☑"), "task checkbox excluded from words")
        let taskDiff = inspectSelectionPixels(
            before: beforeBottom,
            after: app.screenshot().image,
            in: CGRect(x: 8, y: taskFrame.minY - 18, width: winFrame.width - 64, height: taskFrame.height + 36),
            leftGutter: CGRect(x: 8, y: taskFrame.minY, width: max(4, taskFrame.minX - 12), height: taskFrame.height),
            excluded: currentEditMenuExclusionRects()
        )
        XCTAssertEqual(taskDiff.highlightBounds.minY, taskFrame.minY, accuracy: 4.5, "task list highlight Y aligned")
        XCTAssertEqual(taskDiff.gutterHighlightPixels, 0, "task list checkbox gutter untouched")

        // Tap into Callout (`> [!NOTE]`) after clearing task selection, drag handle across callout lines, and Copy.
        app.windows.firstMatch.coordinate(withNormalizedOffset: CGVector(dx: 0.04, dy: 0.28)).tap()
        XCTAssertTrue(selecting.waitForNonExistence(timeout: 5))
        usleep(250_000)
        let beforeCallout = app.screenshot().image

        pressAt(CGPoint(x: calloutFrame.minX + 30, y: calloutFrame.minY + 12))
        XCTAssertTrue(selecting.waitForExistence(timeout: 8), "selected inside callout")
        usleep(350_000)
        let calloutDiff1 = inspectSelectionPixels(
            before: beforeCallout,
            after: app.screenshot().image,
            in: CGRect(x: 8, y: calloutFrame.minY - 14, width: winFrame.width - 64, height: calloutFrame.height + 28),
            leftGutter: CGRect(x: 8, y: calloutFrame.minY, width: max(4, calloutFrame.minX - 12), height: calloutFrame.height),
            excluded: currentEditMenuExclusionRects()
        )
        if let endKnob = calloutDiff1.endKnob, calloutFrame.height > 34 {
            dragPoint(from: endKnob, to: CGPoint(x: min(endKnob.x + 42, calloutFrame.maxX - 24), y: endKnob.y + 64))
            usleep(350_000)
        }
        let calloutPicked = (selecting.value as? String) ?? ""
        XCTAssertTrue(calloutPicked.contains("提示") || calloutPicked.contains("说明") || calloutPicked.contains("0.11.0"),
                      "callout selection words: \(calloutPicked)")
        let afterCallout = app.screenshot().image
        attachShot(afterCallout, named: "5-Callout multi-line selection")
        let calloutDiff2 = inspectSelectionPixels(
            before: beforeCallout,
            after: afterCallout,
            in: CGRect(x: 8, y: calloutFrame.minY - 14, width: winFrame.width - 64, height: calloutFrame.height + 28),
            leftGutter: CGRect(x: 8, y: calloutFrame.minY, width: max(4, calloutFrame.minX - 12), height: calloutFrame.height),
            excluded: currentEditMenuExclusionRects()
        )
        XCTAssertEqual(calloutDiff2.highlightBounds.minY, calloutFrame.minY, accuracy: 4.5, "callout highlight Y aligned")
        XCTAssertEqual(calloutDiff2.gutterHighlightPixels, 0, "callout left border gutter clear")
        let beforeCalloutPaste = UIPasteboard.general.changeCount
        try XCTUnwrap(settledEditMenuItem("拷贝")).tap()
        XCTAssertTrue(waitUntil(timeout: 5) { UIPasteboard.general.changeCount != beforeCalloutPaste })
        XCTAssertEqual(readClipboardViaComposer(), calloutPicked, "callout Copy matches selected text")
        XCTAssertFalse(selecting.exists)

        // 5. Scroll back to top and verify Owner's multi-line blue PromptBubble selection, handle drag, and Copy!
        let ownerPrompt = text(beginningWith: "请帮我核对 v0.7.1 各平台发版状态")
        for _ in 0 ..< 5 where !ownerPrompt.exists || ownerPrompt.frame.minY < 135 {
            scrollUpConversation(times: 1)
        }
        XCTAssertTrue(ownerPrompt.waitForExistence(timeout: 8), "owner multi-line prompt bubble")
        waitForStableY(ownerPrompt)
        let ownerFrame = ownerPrompt.frame
        let beforeOwner = app.screenshot().image

        pressAt(CGPoint(x: ownerFrame.minX + 36, y: ownerFrame.minY + 12))
        XCTAssertTrue(selecting.waitForExistence(timeout: 8), "selected inside owner prompt bubble")
        usleep(350_000)
        let ownerDiff1 = inspectSelectionPixels(
            before: beforeOwner,
            after: app.screenshot().image,
            in: ownerFrame.insetBy(dx: -8, dy: -16),
            excluded: currentEditMenuExclusionRects(),
            whiteTint: true
        )
        if let knob = ownerDiff1.endKnob {
            dragPoint(from: knob, to: CGPoint(x: min(knob.x + 40, ownerFrame.maxX - 20), y: knob.y + 64))
            usleep(350_000)
        }
        let ownerPicked = (selecting.value as? String) ?? ""
        XCTAssertFalse(ownerPicked.isEmpty, "owner prompt selection non-empty")
        attachShot(app.screenshot().image, named: "6-Owner multi-line bubble selection")
        let beforeOwnerPaste = UIPasteboard.general.changeCount
        try XCTUnwrap(settledEditMenuItem("拷贝")).tap()
        XCTAssertTrue(waitUntil(timeout: 5) { UIPasteboard.general.changeCount != beforeOwnerPaste })
        XCTAssertEqual(readClipboardViaComposer(), ownerPicked, "owner bubble Copy matches selected words")
        XCTAssertFalse(selecting.exists)
    }

    /// End-to-end verification of cross-paragraph handle dragging, 6-line mixed CJK/code wrapped tail alignment,
    /// `<details>` disclosure selection, Mark/Reply quoting on dragged spans, and Her bubble full selection + drag narrowing.
    func testCrossParagraphHandleDragQuoteMarkDetailsAndHerBubbleSelection() throws {
        app.launchArguments = [
            "-AppleLanguages", "(zh-Hans)",
            "-AppleLocale", "zh_CN",
            "-DemoSelectionRegression",
        ]
        app.launch()
        let tryDemo = app.buttons["try-demo"]
        XCTAssertTrue(tryDemo.waitForExistence(timeout: 15), "try-demo")
        tryDemo.tap()

        let selecting = app.textViews["selecting-text"]
        let winFrame = app.windows.firstMatch.frame

        // Part A: Her Conversation Bubble (`selectAll = true` WeChat-style full selection + handle drag narrowing)!
        let herHeading = text(beginningWith: "多端发版摘要")
        let herDesktopItem = text(beginningWith: "桌面端：0.7.1")
        let herAndroidItem = text(beginningWith: "Android / Windows：")
        let herHarmonyItem = text(beginningWith: "鸿蒙：暂未单独发布")
        XCTAssertTrue(herHeading.waitForExistence(timeout: 15), "Her bubble heading")
        XCTAssertTrue(herAndroidItem.waitForExistence(timeout: 10), "Her bubble Android bullet")
        usleep(400_000)

        let hHeadFrame = herHeading.frame
        let hDeskFrame = herDesktopItem.frame
        let hAndFrame = herAndroidItem.frame
        let hHarFrame = herHarmonyItem.frame
        let beforeHer = app.screenshot().image

        // Long-pressing Her's bubble selects ALL of it in place with handles at top-left and bottom-right.
        pressAt(CGPoint(x: hAndFrame.midX, y: hAndFrame.midY), duration: 0.65)
        XCTAssertTrue(selecting.waitForExistence(timeout: 8), "Her bubble full selection active")
        usleep(450_000)

        let herFullPicked = (selecting.value as? String) ?? ""
        XCTAssertTrue(herFullPicked.hasPrefix("多端发版摘要") && herFullPicked.contains("0.11.0") && herFullPicked.contains("1.0.0"),
                      "Her long-press selects all prose words (got “\(herFullPicked)”)")
        XCTAssertFalse(herFullPicked.contains("•"), "Her full selection value excludes bullet markers")

        let afterHerFull = app.screenshot().image
        attachShot(afterHerFull, named: "7-Her bubble full selection with nested list")
        let herRegion = CGRect(
            x: max(4, hHeadFrame.minX - 6),
            y: hHeadFrame.minY - 22,
            width: winFrame.width - 30 - max(4, hHeadFrame.minX - 6),
            height: hHarFrame.maxY - hHeadFrame.minY + 44
        )
        let herListGutter = CGRect(
            x: hHeadFrame.minX,
            y: hDeskFrame.minY,
            width: max(4, hDeskFrame.minX - hHeadFrame.minX - 4),
            height: hHarFrame.maxY - hDeskFrame.minY
        )
        let herFullDiff = inspectSelectionPixels(
            before: beforeHer,
            after: afterHerFull,
            in: herRegion,
            leftGutter: herListGutter,
            excluded: currentEditMenuExclusionRects()
        )
        XCTAssertFalse(herFullDiff.highlightBounds.isNull, "Her full selection highlight detected")
        XCTAssertEqual(herFullDiff.highlightBounds.minY, hHeadFrame.minY, accuracy: 4.5,
                       "Her full selection top aligns with heading (\(hHeadFrame.minY)), got \(herFullDiff.highlightBounds)")
        XCTAssertEqual(herFullDiff.highlightBounds.maxY, hHarFrame.maxY, accuracy: 5.5,
                       "Her full selection bottom aligns with last bullet (\(hHarFrame.maxY)), got \(herFullDiff.highlightBounds)")
        XCTAssertEqual(herFullDiff.gutterHighlightPixels, 0,
                       "Her bubble list bullets and left indent must have 0 leaked blue highlight pixels")

        // Drag the start handle downward into the 2nd bullet (`Android / Windows`) to narrow full selection into partial quote!
        // Start knob sits ~16pt above the line center (`minY - 5pt`), so `hAndFrame.minY - 3` lands the start caret on line 1 of `hAndFrame`.
        let herStartKnob = try XCTUnwrap(herFullDiff.startKnob, "Her start handle knob")
        dragPoint(from: herStartKnob, to: CGPoint(x: hAndFrame.minX + 24, y: hAndFrame.minY - 3))
        usleep(450_000)

        let herNarrowed = (selecting.value as? String) ?? ""
        XCTAssertFalse(herNarrowed.contains("多端发版摘要") || herNarrowed.contains("桌面端"),
                       "dragging start handle down narrowed out heading and first bullet (got “\(herNarrowed)”)")
        XCTAssertTrue(herNarrowed.contains("0.11.0") && herNarrowed.contains("鸿蒙"),
                      "narrowed selection keeps remaining bullets (got “\(herNarrowed)”)")
        attachShot(app.screenshot().image, named: "8-Her bubble narrowed partial selection")

        try XCTUnwrap(settledEditMenuItem("回复"), "Reply in Her edit menu").tap()
        XCTAssertTrue(selecting.waitForNonExistence(timeout: 6), "Her Reply dismissed selection")
        let herReplyBar = app.descendants(matching: .any)["her-reply-bar"].firstMatch
        XCTAssertTrue(herReplyBar.waitForExistence(timeout: 6), "Her partial quote bar above composer")
        let hasPartialLabel = waitUntil(timeout: 5) {
            herReplyBar.descendants(matching: .any)
                .matching(NSPredicate(format: "label CONTAINS %@", "引用 Her 的一段")).count > 0
        }
        XCTAssertTrue(hasPartialLabel, "narrowed selection creates partial quote bar")
        tap("her-reply-cancel")
        XCTAssertTrue(herReplyBar.waitForNonExistence(timeout: 5))

        // Part B: Coding Session `"Multi-Paragraph Drag Selection"` — cross-paragraph drag, 6-line wrapped tail, Mark, and `<details>`!
        openSessionFromDrawer("Multi-Paragraph Drag Selection")
        let para1 = text(beginningWith: "第一段导语：这里用于验证跨段落拖动手柄")
        let para2 = text(beginningWith: "第二段正文：拖动手柄跨过段落间距")
        let longWrap = text(beginningWith: "长段折行校验：这一段专门包含连续多行")
        let detailsText = text(beginningWith: "折叠块内部文字：展开状态下")
        XCTAssertTrue(para1.waitForExistence(timeout: 10), "para1")
        XCTAssertTrue(para2.waitForExistence(timeout: 10), "para2")
        XCTAssertTrue(longWrap.waitForExistence(timeout: 10), "longWrap")
        waitForStableY(para1)

        let p1Frame = para1.frame
        let p2Frame = para2.frame
        let beforeProse = app.screenshot().image

        // 1. Long-press paragraph 1, then drag end handle across the 12pt paragraph gap into paragraph 2!
        pressAt(CGPoint(x: p1Frame.minX + 40, y: p1Frame.minY + 12))
        XCTAssertTrue(selecting.waitForExistence(timeout: 8), "selected in paragraph 1")
        usleep(350_000)
        let p1Diff = inspectSelectionPixels(
            before: beforeProse,
            after: app.screenshot().image,
            in: p1Frame.union(p2Frame).insetBy(dx: -8, dy: -22),
            excluded: currentEditMenuExclusionRects()
        )
        let p1EndKnob = try XCTUnwrap(p1Diff.endKnob, "paragraph 1 end handle")
        dragPoint(from: p1EndKnob, to: CGPoint(x: p2Frame.minX + 130, y: p2Frame.maxY + 8))
        usleep(450_000)

        let crossParaPicked = (selecting.value as? String) ?? ""
        XCTAssertTrue(crossParaPicked.contains("alpha-1") && crossParaPicked.contains("第二段正文"),
                      "dragging handle across paragraph break spans both paragraphs (got “\(crossParaPicked)”)")
        let afterCrossPara = app.screenshot().image
        attachShot(afterCrossPara, named: "9-Cross-paragraph handle drag selection")
        let crossParaDiff = inspectSelectionPixels(
            before: beforeProse,
            after: afterCrossPara,
            in: p1Frame.union(p2Frame).insetBy(dx: -4, dy: -10),
            excluded: currentEditMenuExclusionRects()
        )
        XCTAssertEqual(crossParaDiff.highlightBounds.minY, p1Frame.minY, accuracy: 4.5, "cross-paragraph top aligned with para 1")
        XCTAssertGreaterThanOrEqual(crossParaDiff.highlightBounds.maxY, p2Frame.minY + 14, "cross-paragraph highlight enters para 2")

        // Tap 标记 (Mark) on the dragged cross-paragraph selection and verify quote-tray keeps it!
        try XCTUnwrap(settledEditMenuItem("标记"), "Mark in edit menu").tap()
        XCTAssertTrue(selecting.waitForNonExistence(timeout: 6))
        let markSheet = app.descendants(matching: .any)["mark-sheet"].firstMatch
        XCTAssertTrue(markSheet.waitForExistence(timeout: 8), "mark sheet opened")
        tap("mark-done")
        XCTAssertTrue(markSheet.waitForNonExistence(timeout: 8))
        let quoteTray = app.descendants(matching: .any)["quote-tray"].firstMatch
        XCTAssertTrue(quoteTray.waitForExistence(timeout: 8), "quote-tray shows marked cross-paragraph span")

        // 2. Verify bottom line of the 5-7 line mixed CJK + English + inline code paragraph aligns vertically!
        for _ in 0 ..< 3 where longWrap.frame.maxY > winFrame.height - 150 {
            let s = app.windows.firstMatch.coordinate(withNormalizedOffset: CGVector(dx: 0.5, dy: 0.68))
            let e = app.windows.firstMatch.coordinate(withNormalizedOffset: CGVector(dx: 0.5, dy: 0.46))
            s.press(forDuration: 0.08, thenDragTo: e, withVelocity: .slow, thenHoldForDuration: 0.35)
            usleep(350_000)
        }
        waitForStableY(longWrap)
        let lwFrame = longWrap.frame
        XCTAssertGreaterThan(lwFrame.height, 110, "long paragraph wraps across 5+ lines: \(lwFrame)")
        let beforeLong = app.screenshot().image

        pressAt(CGPoint(x: lwFrame.minX + 18, y: lwFrame.maxY - 12))
        XCTAssertTrue(selecting.waitForExistence(timeout: 8), "selected on bottom line of multi-line paragraph")
        usleep(350_000)
        let tailPicked = (selecting.value as? String) ?? ""
        let bottomTailWindow = "无论是段首第一行、中间折行还是末尾最后一行「末端锚点词组」，按住选中的文字和蓝色高亮框都与可见字形严丝合缝。"
        XCTAssertTrue(!tailPicked.isEmpty && bottomTailWindow.contains(tailPicked),
                      "bottom line press must hit bottom line words, not an upper line (got “\(tailPicked)”)")
        let tailDiff = inspectSelectionPixels(
            before: beforeLong,
            after: app.screenshot().image,
            in: lwFrame.insetBy(dx: -4, dy: -10),
            excluded: currentEditMenuExclusionRects()
        )
        XCTAssertEqual(tailDiff.highlightBounds.maxY, lwFrame.maxY, accuracy: 5.5,
                       "bottom line highlight maxY (\(tailDiff.highlightBounds.maxY)) must align with paragraph bottom (\(lwFrame.maxY))")
        app.windows.firstMatch.coordinate(withNormalizedOffset: CGVector(dx: 0.04, dy: 0.28)).tap()
        _ = selecting.waitForNonExistence(timeout: 5)

        // 3. Verify `<details open>` disclosure block inner text is selectable and copies cleanly!
        for _ in 0 ..< 3 where !detailsText.exists || detailsText.frame.maxY > winFrame.height - 140 {
            let s = app.windows.firstMatch.coordinate(withNormalizedOffset: CGVector(dx: 0.5, dy: 0.68))
            let e = app.windows.firstMatch.coordinate(withNormalizedOffset: CGVector(dx: 0.5, dy: 0.46))
            s.press(forDuration: 0.08, thenDragTo: e, withVelocity: .slow, thenHoldForDuration: 0.35)
            usleep(350_000)
        }
        XCTAssertTrue(detailsText.exists, "expanded details body visible")
        waitForStableY(detailsText)
        pressAt(CGPoint(x: detailsText.frame.minX + 40, y: detailsText.frame.midY))
        XCTAssertTrue(selecting.waitForExistence(timeout: 8), "text inside <details> is selectable in place")
        let detailsPicked = (selecting.value as? String) ?? ""
        XCTAssertFalse(detailsPicked.isEmpty, "selected words inside <details>")
        let beforeDetailsPaste = UIPasteboard.general.changeCount
        try XCTUnwrap(settledEditMenuItem("拷贝")).tap()
        XCTAssertTrue(waitUntil(timeout: 5) { UIPasteboard.general.changeCount != beforeDetailsPaste })
        XCTAssertEqual(readClipboardViaComposer(), detailsPicked, "copied text from <details> matches")
    }

    /// Scrolling or short-flicking directly across inline file tags, deliverable pills, and the turn-changes button
    /// must never accidentally open a file preview or the Changes sheet, while stationary single taps still open each immediately.
    func testScrollingOverFilesAndChangesDoesNotMisfire() {
        app.launchArguments = [
            "-AppleLanguages", "(en)",
            "-AppleLocale", "en_US",
            "-DemoPerfSuite",
        ]
        app.launch()
        let tryDemo = app.buttons["try-demo"]
        XCTAssertTrue(tryDemo.waitForExistence(timeout: 15), "try-demo")
        tryDemo.tap()
        openSessionFromDrawer("Mega 80-Turn Architecture")

        let filePage = app.descendants(matching: .any)["session-file-page"].firstMatch
        let changesNav = app.navigationBars["Changes"]
        let lightbox = app.descendants(matching: .any)["session-image-lightbox"].firstMatch

        func scrollIntoSafeBand(_ element: XCUIElement, label: String) {
            let win = app.windows.firstMatch
            for _ in 0 ..< 10 {
                if element.exists {
                    let midY = element.frame.midY
                    if midY > 180 && midY < win.frame.height - 200 && element.isHittable {
                        return
                    }
                    // Drag down (positive dy) to reveal content above viewport; drag up (negative dy) to reveal content below.
                    let dy: CGFloat = midY <= 180 ? 0.30 : -0.30
                    let s = win.coordinate(withNormalizedOffset: CGVector(dx: 0.5, dy: 0.5))
                    let e = win.coordinate(withNormalizedOffset: CGVector(dx: 0.5, dy: 0.5 + dy))
                    s.press(forDuration: 0.05, thenDragTo: e, withVelocity: .slow, thenHoldForDuration: 0.25)
                    usleep(250_000)
                } else {
                    let s = win.coordinate(withNormalizedOffset: CGVector(dx: 0.5, dy: 0.35))
                    let e = win.coordinate(withNormalizedOffset: CGVector(dx: 0.5, dy: 0.72))
                    s.press(forDuration: 0.05, thenDragTo: e, withVelocity: .default, thenHoldForDuration: 0.15)
                    usleep(250_000)
                }
            }
            XCTAssertTrue(element.exists && element.isHittable, "\(label) visible in viewport: \(element.frame)")
        }

        // 1. Short (26pt, < UIKit's default 45pt tap tolerance) and medium (120pt) flicks starting directly on Turn 80's inline file tag.
        let engineTag = app.links.containing(NSPredicate(format: "label CONTAINS %@", "Engine.ts:120-145")).firstMatch
        XCTAssertTrue(engineTag.waitForExistence(timeout: 15), "Turn 80 inline Engine.ts:120-145 file tag")
        scrollIntoSafeBand(engineTag, label: "Engine.ts:120-145 tag")
        for deltaY in [-26.0, 28.0, -120.0] as [CGFloat] {
            scrollIntoSafeBand(engineTag, label: "Engine.ts:120-145 tag before \(deltaY)pt drag")
            let beforeY = engineTag.frame.midY
            let start = engineTag.coordinate(withNormalizedOffset: CGVector(dx: 0.5, dy: 0.5))
            start.press(forDuration: 0.03, thenDragTo: start.withOffset(CGVector(dx: 0, dy: deltaY)), withVelocity: .fast, thenHoldForDuration: 0)
            usleep(450_000)
            XCTAssertFalse(filePage.exists, "drag of \(deltaY)pt on inline file tag must not open file page")
            XCTAssertFalse(changesNav.exists, "drag of \(deltaY)pt on inline file tag must not open Changes sheet")
            XCTAssertGreaterThan(abs(engineTag.frame.midY - beforeY), 4, "drag of \(deltaY)pt on inline file tag scrolled conversation")
        }

        // 2. Short and fast scroll drags starting directly on a deliverable pill (per-turn change footnotes are retired to the docked capsule).
        let demoPill = app.buttons["reply-deliverable-interactive-demo.html"].firstMatch
        let capsuleChanges = app.buttons["session-git-capsule-changes"].firstMatch
        XCTAssertEqual(app.buttons.matching(identifier: "turn-changes-btn").count, 0, "per-turn change footnotes retired")
        XCTAssertTrue(demoPill.waitForExistence(timeout: 10), "deliverable pill")
        XCTAssertTrue(capsuleChanges.waitForExistence(timeout: 10), "session-git-capsule-changes")
        scrollIntoSafeBand(demoPill, label: "deliverable pill")

        for deltaY in [-26.0, 110.0] as [CGFloat] {
            scrollIntoSafeBand(demoPill, label: "deliverable pill before \(deltaY)pt drag")
            let start = demoPill.coordinate(withNormalizedOffset: CGVector(dx: 0.5, dy: 0.5))
            start.press(forDuration: 0.03, thenDragTo: start.withOffset(CGVector(dx: 0, dy: deltaY)), withVelocity: .fast, thenHoldForDuration: 0)
            usleep(450_000)
            XCTAssertFalse(filePage.exists, "drag of \(deltaY)pt on deliverable pill must not open file page")
            XCTAssertFalse(changesNav.exists, "drag of \(deltaY)pt on deliverable pill must not open Changes sheet")
            XCTAssertFalse(lightbox.exists, "drag of \(deltaY)pt on deliverable pill must not open Lightbox")
        }

        // 3. Long-press text selection in the same prose block still activates in-place selection without opening files.
        let auditProse = app.staticTexts.containing(NSPredicate(format: "label CONTAINS %@", "240 automated verification steps")).firstMatch
        scrollIntoSafeBand(auditProse, label: "Turn 80 prose")
        auditProse.coordinate(withNormalizedOffset: CGVector(dx: 0.35, dy: 0.5)).press(forDuration: 0.8)
        let selecting = app.textViews["selecting-text"]
        XCTAssertTrue(selecting.waitForExistence(timeout: 8), "long-press prose selects words in place")
        XCTAssertFalse(filePage.exists, "long-press prose does not open file page")
        app.windows.firstMatch.coordinate(withNormalizedOffset: CGVector(dx: 0.04, dy: 0.28)).tap()
        XCTAssertTrue(selecting.waitForNonExistence(timeout: 5), "margin tap clears text selection")
        usleep(250_000)

        // 4. Clean stationary single taps still open inline file tags, deliverable pills, and the docked workspace capsule Changes sheet.
        scrollIntoSafeBand(engineTag, label: "Engine.ts:120-145 tag for intentional tap")
        usleep(200_000)
        engineTag.tap()
        XCTAssertTrue(filePage.waitForExistence(timeout: 10), "stationary tap on inline file tag opens file page")
        app.navigationBars.buttons.element(boundBy: 0).tap()
        XCTAssertTrue(filePage.waitForNonExistence(timeout: 10), "popped back from inline file tag preview")

        scrollIntoSafeBand(demoPill, label: "deliverable pill for intentional tap")
        usleep(200_000)
        demoPill.tap()
        XCTAssertTrue(filePage.waitForExistence(timeout: 10), "stationary tap on deliverable pill opens preview")
        app.navigationBars.buttons.element(boundBy: 0).tap()
        XCTAssertTrue(filePage.waitForNonExistence(timeout: 10), "popped back from deliverable preview")

        usleep(200_000)
        capsuleChanges.tap()
        XCTAssertTrue(changesNav.waitForExistence(timeout: 10), "tap on workspace capsule changes segment opens Changes sheet")
        app.buttons["close"].tap()
        XCTAssertTrue(changesNav.waitForNonExistence(timeout: 10), "closed Changes sheet")
    }

    /// Branch popover anchored to `SessionGitCapsule` must open strictly above or below the tail pill within the
    /// capped card width and never clip its leading/trailing content across narrow portrait and compact landscape.
    func testGitBranchPopoverPositioning() {
        defer { XCUIDevice.shared.orientation = .portrait }
        XCUIDevice.shared.orientation = .portrait
        app.launchArguments = [
            "-AppleLanguages", "(zh-Hans)", "-AppleLocale", "zh_CN",
            "-DemoPerfSuite",
            "-HermeshTestTurns", "YES",
        ]
        app.launch()
        let tryDemo = app.buttons["try-demo"]
        if tryDemo.waitForExistence(timeout: 8) { tryDemo.tap() }

        openSessionFromDrawer("Mega 80-Turn Architecture")

        for (label, landscape) in [("portrait", false), ("landscape", true)] {
            XCUIDevice.shared.orientation = landscape ? .landscapeLeft : .portrait
            usleep(600_000)

            let capsuleBranch = app.buttons["session-git-capsule-branch"].firstMatch
            XCTAssertTrue(capsuleBranch.waitForExistence(timeout: 10), "branch capsule (\(label))")
            capsuleBranch.tap()

            let gitCard = app.descendants(matching: .any)["session-git-popover"].firstMatch
            XCTAssertTrue(gitCard.waitForExistence(timeout: 10), "branch popover opened (\(label))")
            let capsuleFrame = capsuleBranch.frame
            let windowFrame = app.windows.firstMatch.frame
            let cardFrame = gitCard.frame
            let stateLabel = app.staticTexts["session-git-preview-state"].firstMatch
            XCTAssertTrue(stateLabel.waitForExistence(timeout: 5), "state headline (\(label))")
            let stateFrame = stateLabel.frame
            let copyBranch = app.buttons["session-git-copy-branch"].firstMatch
            let copyFrame = copyBranch.exists ? copyBranch.frame : .zero

            let dismiss = app.otherElements["PopoverDismissRegion"].firstMatch
            if dismiss.exists { dismiss.tap() } else { app.coordinate(withNormalizedOffset: CGVector(dx: 0.9, dy: 0.1)).tap() }
            XCTAssertTrue(gitCard.waitForNonExistence(timeout: 5), "dismiss popover (\(label))")

            let diag = "mode=\(label) window=\(windowFrame) capsule=\(capsuleFrame) card=\(cardFrame) state=\(stateFrame) copy=\(copyFrame)"
            let strictlyVertical = cardFrame.maxY <= capsuleFrame.minY + 4 || cardFrame.minY >= capsuleFrame.maxY - 4
            XCTAssertTrue(strictlyVertical, "popover must appear strictly above or below capsule, never beside/overlapping it: \(diag)")
            XCTAssertLessThanOrEqual(cardFrame.width, 316, "popover width stays capped: \(diag)")
            XCTAssertGreaterThanOrEqual(cardFrame.minX, windowFrame.minX, "popover left edge within window: \(diag)")
            XCTAssertLessThanOrEqual(cardFrame.maxX, windowFrame.maxX, "popover right edge within window: \(diag)")
            XCTAssertGreaterThanOrEqual(stateFrame.minX, cardFrame.minX, "state label not clipped left: \(diag)")
            if copyFrame != .zero {
                XCTAssertLessThanOrEqual(copyFrame.maxX, cardFrame.maxX, "copy button not clipped right: \(diag)")
            }
        }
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
        XCTAssertFalse(app.descendants(matching: .any)["thread-composer"].firstMatch.exists, "bottom composer hides while typing plan feedback")
        feedbackField.typeText("Keep last generated title offline")
        let sendFeedback = app.buttons["thread-send-plan-feedback"]
        XCTAssertTrue(sendFeedback.wait(for: \.isEnabled, toEqual: true, timeout: 5), "non-empty feedback enables Send Feedback")

        app.buttons["thread-cancel-plan-feedback"].tap()
        XCTAssertTrue(app.keyboards.firstMatch.waitForNonExistence(timeout: 5), "Cancel dismisses keyboard")
        XCTAssertTrue(app.descendants(matching: .any)["thread-composer"].firstMatch.waitForExistence(timeout: 5), "bottom composer returns after Cancel")

        // Tapping Approve & Start settles into the quiet inline receipt.
        XCTAssertTrue(approveBtn.waitForExistence(timeout: 5) && approveBtn.isHittable)
        approveBtn.tap()
        let settled = app.descendants(matching: .any)["settled-plan-review"].firstMatch
        XCTAssertTrue(settled.waitForExistence(timeout: 10), "settled inline plan receipt")
        XCTAssertTrue(panel.waitForNonExistence(timeout: 5), "pending plan review card gone")
        XCTAssertTrue(app.staticTexts["Plan approved"].exists, "approved receipt copy")
    }

    func testPlanReviewModelSwitchDoesNotFreeze() {
        let panel = app.descendants(matching: .any)["thread-plan-review"].firstMatch
        XCTAssertTrue(panel.waitForExistence(timeout: 10), "inline plan review panel")

        let composer = app.descendants(matching: .any)["thread-composer"].firstMatch
        XCTAssertTrue(composer.waitForExistence(timeout: 5), "composer exists below plan review")
        composer.tap()
        XCTAssertTrue(app.keyboards.firstMatch.waitForExistence(timeout: 5), "keyboard opens on composer")

        let modelBtn = app.buttons["thread-model"]
        XCTAssertTrue(modelBtn.waitForExistence(timeout: 5) && modelBtn.isHittable, "model switcher chip visible")
        modelBtn.tap()

        let doneBtn = app.buttons["model-done"]
        XCTAssertTrue(doneBtn.waitForExistence(timeout: 10), "model sheet opens without hanging")
        doneBtn.tap()
        XCTAssertTrue(doneBtn.waitForNonExistence(timeout: 5), "model sheet dismisses cleanly")
        XCTAssertTrue(panel.exists, "plan review card remains visible after model switch")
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
        XCTAssertTrue(app.descendants(matching: .any)["thread-queued-1"].waitForNonExistence(timeout: 5),
                      "Only the real queued message should remain after offline replay")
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
