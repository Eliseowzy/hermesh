import Foundation
import Testing
@testable import HermeshKit

/// A machine's word on where the letters went, as it comes (Caret.swift).
private func caret(_ number: UInt32, x: Double, at: UInt64, ok: Bool = true, right: Double = 1000) -> ScreenCaret {
    let j = "{\"number\":\(number),\"ok\":\(ok),\"typed\":\(at - 1000),\"x\":\(x),\"y\":100,\"height\":20,\"right\":\(right),\"font\":\"\",\"size\":0,\"cell\":10,\"behind\":[255,255,255],\"ink\":[0,0,0]}"
    var m = Data([UInt8(ascii: "c")])
    for s in stride(from: 56, through: 0, by: -8) { m.append(UInt8(at >> UInt64(s) & 255)) }
    return ScreenCaret(message: m + [0, 0, 0, 0] + Data(j.utf8))!
}

@Suite struct ScreenTypingTests {
    @Test func showsNothingUntilTheMachineHasALetter() {
        var t = ScreenTyping()
        t.typed("a", number: 1, now: 0)
        t.typed("b", number: 2, now: 0.1)
        #expect(t.letters.isEmpty)
        t.take(caret(1, x: 50, at: 1_000_000), now: 0.2)
        #expect(t.letters.map(\.text) == ["b"] && t.letters[0].x == 50)
        t.typed("c", number: 3, now: 0.3)
        #expect(t.letters.map(\.x) == [50, 60])
    }

    @Test func showsNothingWhereNothingAppears() {
        var t = ScreenTyping()
        t.typed("s", number: 1, now: 0)
        t.take(caret(1, x: 0, at: 1_000_000, ok: false), now: 0.1)
        t.typed("e", number: 2, now: 0.2)
        #expect(t.letters.isEmpty)
    }

    /// A terminal's width is known from the third letter on: what was typed by then has its place after it.
    @Test func keepsWhatWasTypedSinceANo() {
        var t = ScreenTyping()
        for n in 1 ... 4 { t.typed("\(n)", number: UInt32(n), now: 0) }
        t.take(caret(2, x: 0, at: 1_000_000, ok: false), now: 0.1)
        #expect(t.letters.isEmpty)
        t.typed("5", number: 5, now: 0.2)
        t.take(caret(3, x: 70, at: 1_100_000), now: 0.3)
        #expect(t.letters.map(\.text) == ["4", "5"] && t.letters.map(\.x) == [70, 80])
    }

    @Test func lettersGoAsThePictureHasThem() {
        var t = ScreenTyping()
        t.typed("a", number: 1, now: 0)
        t.take(caret(1, x: 50, at: 1_000_000), now: 0.1)
        t.typed("b", number: 2, now: 0.2)
        t.typed("c", number: 3, now: 0.3)
        let gone1 = t.seen({ _, _ in 9_000_000 }, now: 0.4)
        #expect(!gone1) // a new picture, but the machine did not say it has them
        t.take(caret(2, x: 60, at: 2_000_000), now: 0.5)
        #expect(t.letters.map(\.text) == ["b", "c"])
        let gone2 = t.seen({ _, _ in 1_900_000 }, now: 0.6)
        #expect(!gone2)
        let gone3 = t.seen({ _, _ in 1_990_000 }, now: 0.7)
        #expect(gone3)
        #expect(t.letters.map(\.text) == ["c"])
    }

    @Test func anythingElseEndsIt() {
        var t = ScreenTyping()
        t.typed("a", number: 1, now: 0)
        t.take(caret(1, x: 50, at: 1_000_000), now: 0.1)
        t.typed("b", number: 2, now: 0.2)
        t.end(3) // backspace
        t.take(caret(2, x: 60, at: 2_000_000), now: 0.3) // late, of before it
        t.typed("c", number: 4, now: 0.4)
        #expect(t.letters.isEmpty)
        t.take(caret(4, x: 60, at: 3_000_000), now: 0.5)
        t.typed("d", number: 5, now: 0.6)
        #expect(t.letters.map(\.text) == ["d"])
        t.typed("line\n", number: 6, now: 0.7)
        #expect(t.letters.isEmpty)
    }

    @Test func movesWhatIsElsewhereAndStopsAtTheEdge() {
        var t = ScreenTyping()
        t.typed("a", number: 1, now: 0)
        t.take(caret(1, x: 50, at: 1_000_000), now: 0.1)
        t.typed("b", number: 2, now: 0.2)
        t.typed("c", number: 3, now: 0.2)
        t.take(caret(2, x: 80, at: 2_000_000), now: 0.3)
        #expect(t.letters.map(\.text) == ["c"] && t.letters[0].x == 80)
        t.take(caret(3, x: 90, at: 3_000_000, right: 105), now: 0.4)
        t.typed("d", number: 4, now: 0.5)
        t.typed("e", number: 5, now: 0.6)
        #expect(t.letters.isEmpty)
    }

    @Test func givesUpOnWhatNeverWentIn() {
        var t = ScreenTyping()
        t.typed("a", number: 1, now: 0)
        t.take(caret(1, x: 50, at: 1_000_000), now: 0.1)
        t.typed("b", number: 2, now: 0.2)
        let gone4 = t.seen({ _, _ in 0 }, now: 5)
        #expect(!gone4)
        let gone5 = t.seen({ _, _ in 0 }, now: 7)
        #expect(gone5)
        #expect(t.letters.isEmpty)
    }
}
