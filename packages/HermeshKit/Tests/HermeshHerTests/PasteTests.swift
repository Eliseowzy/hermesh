import Testing
@testable import HermeshHer

@Test func wordsUpToTheLimitPasteAsWords() {
    #expect(herLongPaste(was: "看看", now: "看看" + String(repeating: "字", count: herPasteFileOver)) == nil)
    #expect(herLongPaste(was: "", now: "hello") == nil)
}

@Test func longerWordsLeaveTheComposerAsItWas() throws {
    let pasted = String(repeating: "字", count: herPasteFileOver + 1)
    let end = try #require(herLongPaste(was: "看看这段", now: "看看这段" + pasted))
    #expect(end.text == "看看这段" && end.pasted == pasted)
    // Put in the middle, and over a selection.
    let middle = try #require(herLongPaste(was: "前面后面", now: "前面" + pasted + "后面"))
    #expect(middle.text == "前面后面" && middle.pasted == pasted)
    let over = try #require(herLongPaste(was: "前面[选中]后面", now: "前面" + pasted + "后面"))
    #expect(over.text == "前面后面" && over.pasted == pasted)
}

@Test func longWordsAlreadyThereAreNotAPaste() {
    let long = String(repeating: "a", count: 30000)
    #expect(herLongPaste(was: long, now: long + "b") == nil)
    #expect(herLongPaste(was: long, now: "") == nil)
}

@Test func aFileOfPastedWordsGoesBackAfterWhatIsWritten() {
    #expect(herWithPasted("", "pasted") == "pasted")
    #expect(herWithPasted("see this", "pasted") == "see this\npasted")
    #expect(herWithPasted("see this\n", "pasted") == "see this\npasted")
}

@Test func aBubbleShowsOnlyTheBeginningOfVeryLongWords() {
    #expect(herBubbleStart("hello") == nil)
    #expect(herBubbleStart(String(repeating: "字", count: herBubbleMax)) == nil)
    #expect(herBubbleStart(String(repeating: "字", count: herBubbleMax) + "尾") == String(repeating: "字", count: herBubbleMax))
    #expect(herBubbleStart(String(repeating: "a", count: 1_000_000))?.count == herBubbleMax)
}
