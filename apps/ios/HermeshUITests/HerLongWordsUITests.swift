import UIKit
import UniformTypeIdentifiers
import XCTest

/// Long words to Her (her model her-mock), as on the Mac (her.spec.ts): words pasted too long for the composer (over
/// 5000 characters) are attached as a file of them and the composer keeps what was written; Insert as Text puts a
/// file of up to 20000 characters back as words; a longer one stays a file, goes with the message into Her's folder
/// and opens from there. A message of very long words shows their beginning in its bubble, and all of them on the
/// sheet Show All opens: a bubble of a hundred thousand characters drew nothing.
///
///     HERMESH_IPHONE_E2E=1 HERMESH_IPHONE_GREP=testHerLongWords go test ./e2e -run 'TestIPhone$' -v -timeout 40m
extension HermeshUITests {
    @objc func testHerLongWords() throws {
        guard ProcessInfo.processInfo.environment["HERMESH_E2E_HER"] != nil else { throw XCTSkip("run with Her built") }
        try join()
        try herTurnOn()
        try herOnboarding()
        let composer = app.descendants(matching: .any)["her-composer"].firstMatch
        let chip = app.staticTexts["pasted-text.txt"]
        let asText = app.buttons["her-pasted-as-text"]
        func lines(_ n: Int) -> String { (1 ... n).map { "Line \($0): a long paragraph pasted into the composer" }.joined(separator: "\n") }

        // Over 5000 characters: a file of them, and the words written stay.
        let long = lines(120)
        XCTAssertGreaterThan(long.count, 5000)
        XCTAssertTrue(composer.waitForExistence(timeout: 30), "the composer")
        composer.tap()
        composer.typeText("see this")
        try herPaste(long, into: composer)
        if !chip.waitForExistence(timeout: 10) { herShot("Her: long words pasted, no file") }
        XCTAssertTrue(chip.exists, "the pasted words, as a file; the composer holds \((composer.value as? String ?? "").count) characters")
        XCTAssertEqual(composer.value as? String, "see this", "the composer keeps what was written")
        XCTAssertTrue(asText.exists, "a file short enough goes back as words")
        herShot("Her: long words pasted, as a file")
        // Insert as Text: words again, after what was written, and not a file once more.
        asText.tap()
        XCTAssertTrue(chip.waitForNonExistence(timeout: 10), "no file any more")
        // The words as pasted: after a word, the iPhone's paste puts a space before them.
        let back = composer.value as? String ?? ""
        XCTAssertTrue(back.hasPrefix("see this\n") && back.hasSuffix(long), "the words again, after what was written")

        // Over 20000 characters it stays a file, and goes with the message.
        herClear(composer)
        let longer = lines(450)
        XCTAssertGreaterThan(longer.count, 20000)
        try herPaste(longer, into: composer)
        XCTAssertTrue(chip.waitForExistence(timeout: 10), "the longer words, as a file")
        XCTAssertFalse(asText.exists, "too long to go back as words")
        herSend("[[mock:send:got the file]] hi")
        XCTAssertTrue(app.staticTexts["got the file"].waitForExistence(timeout: 60), "Her's reply")
        let sent = app.buttons["her-sent-pasted-text.txt"].firstMatch
        XCTAssertTrue(sent.waitForExistence(timeout: 30), "the file in the message, where it was uploaded on Her's machine")
        sent.tap()
        // Plain text reads in Quick Look, as the owner's other files do.
        let quickLook = app.navigationBars.matching(NSPredicate(format: "identifier CONTAINS 'pasted-text'")).firstMatch
        XCTAssertTrue(quickLook.waitForExistence(timeout: 60), "the file, brought from Her's machine")
        herShot("Her: the pasted words, read from Her's machine")
        app.buttons["QLOverlayDoneButtonAccessibilityIdentifier"].tap()
        XCTAssertTrue(quickLook.waitForNonExistence(timeout: 10))

        // Words of up to 5000 characters paste as words; sent, the bubble shows their beginning and Show All the rest.
        let words = lines(90)
        XCTAssertTrue(words.count > 3000 && words.count <= 5000)
        XCTAssertTrue(composer.waitForExistence(timeout: 30))
        composer.tap()
        composer.typeText("[[mock:send:got the words]] ")
        try herPaste(words, into: composer)
        XCTAssertTrue((composer.value as? String)?.hasSuffix(words) == true, "short enough for the composer")
        tap("her-send")
        XCTAssertTrue(app.staticTexts["got the words"].waitForExistence(timeout: 60), "Her's reply")
        let bubble = app.staticTexts.matching(NSPredicate(format: "label BEGINSWITH %@ AND label ENDSWITH %@", "[[mock:send:got the words]] Line 1:", "…")).firstMatch
        XCTAssertTrue(bubble.waitForExistence(timeout: 30), "the bubble shows the beginning of the words")
        XCTAssertFalse(bubble.label.contains("Line 90:"), "and not their end")
        herShot("Her: very long words in a bubble")
        tap("her-show-all")
        let whole = app.textViews["her-select-text"]
        XCTAssertTrue(whole.waitForExistence(timeout: 10), "all of the words on a sheet")
        XCTAssertTrue((whole.value as? String)?.hasSuffix("Line 90: a long paragraph pasted into the composer") == true)
        tap("her-select-done")
    }

    /// Puts `text` on the phone's clipboard and pastes it into the field from the edit menu, as the owner does.
    private func herPaste(_ text: String, into field: XCUIElement) throws {
        // Local to the Simulator: sharing the clipboard with the Mac can replace it mid-paste.
        UIPasteboard.general.setItems([[UTType.utf8PlainText.identifier: text]], options: [.localOnly: true])
        let paste = app.menuItems["粘贴"]
        for _ in 0 ..< 3 where !paste.exists {
            field.tap()
            if !paste.waitForExistence(timeout: 2) { field.press(forDuration: 1.2) }
            _ = paste.waitForExistence(timeout: 3)
        }
        XCTAssertTrue(paste.exists, "Paste in the edit menu")
        paste.tap()
    }

    /// Empties the composer.
    private func herClear(_ field: XCUIElement) {
        field.tap()
        field.press(forDuration: 1.2)
        let all = app.menuItems["全选"]
        if all.waitForExistence(timeout: 3) {
            all.tap()
            field.typeText(XCUIKeyboardKey.delete.rawValue)
        }
        XCTAssertTrue(waitUntil { (field.value as? String ?? "").isEmpty || field.value as? String == field.placeholderValue }, "the composer, empty")
    }
}
