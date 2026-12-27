import CoreVideo
import Foundation
import XCTest
@testable import hermesh_screen

final class PartsTests: XCTestCase {
    private func page(_ seed: UInt8) -> Planes {
        let p = Planes(1920, 1200)
        for r in 0 ..< 1200 { for x in 0 ..< 1920 { p.y[r * 1920 + x] = UInt8(truncatingIfNeeded: (r / 8 &* 7 &+ x / 8 &* 13) &* Int(seed)) } }
        return p
    }
    private func kind(_ m: Data?) -> Character? { m.map { Character(UnicodeScalar($0[0])) } }
    private func right(_ m: Data) -> [Int] { let v = m[9 ..< 13].reduce(UInt32(0)) { $0 << 8 | UInt32($1) }; return (0 ..< 32).filter { v & 1 << UInt32($0) != 0 } }

    /// The part looked at comes first and gets sharp first; then the rest; then there is nothing to say.
    func testWhatIsLookedAtComesFirst() {
        let parts = Parts(width: 1920, height: 1200), a = page(1)
        parts.view = CGRect(x: 0, y: 0.5, width: 0.5, height: 0.25)
        let near: Set = [12, 14, 16]
        var kinds = "", messages = 0, firstOutside = 0
        while let m = parts.next(a, at: 1, now: 1, bps: 300_000), messages < 200 {
            messages += 1; kinds.append(kind(m)!)
            if firstOutside == 0, !Set(right(m)).isSubset(of: near) { firstOutside = messages }
        }
        XCTAssertEqual(Set(kinds), ["p"])
        XCTAssertGreaterThan(firstOutside, 3, "the rest came before what is looked at was sharp")
        XCTAssertLessThan(messages, 200)
    }

    /// A page is kept as another comes, and shown again at once when it is back; words are offered between.
    func testKeepsPagesAndSaysTheirWords() {
        let parts = Parts(width: 1920, height: 1200), a = page(1), b = page(3)
        while parts.next(a, at: 1, now: 1, bps: 5_000_000) != nil {}
        XCTAssertFalse(parts.wantsWords(300_000))
        XCTAssertEqual(kind(parts.next(b, at: 10_000_000, now: 10_000_000, bps: 300_000)), "s")
        XCTAssertEqual(kind(parts.next(b, at: 10_000_000, now: 10_000_000, bps: 300_000)), "p")
        XCTAssertTrue(parts.wantsWords(300_000))
        XCTAssertFalse(parts.wantsWords(800_000))
        parts.offer(words: Data([1]), at: 1) // of the page before
        XCTAssertEqual(kind(parts.next(b, at: 10_000_000, now: 10_100_000, bps: 300_000)), "p")
        parts.offer(words: Data([2]), at: 10_000_000)
        let w = parts.next(b, at: 10_000_000, now: 10_200_000, bps: 300_000)
        XCTAssertEqual(kind(w), "w"); XCTAssertEqual(w?.last, 2)
        while parts.next(b, at: 10_000_000, now: 10_300_000, bps: 5_000_000) != nil {}
        XCTAssertEqual(kind(parts.next(a, at: 20_000_000, now: 20_000_000, bps: 300_000)), "s")
        let back = parts.next(a, at: 20_000_000, now: 20_000_000, bps: 300_000)
        XCTAssertEqual(kind(back), "r"); XCTAssertEqual(right(back!).count, 24)
        XCTAssertNil(parts.next(a, at: 20_000_000, now: 20_000_000, bps: 300_000))
    }

    /// A menu over a page: the page is kept too, and is whole again at once when the menu has gone.
    func testKeepsThePageUnderAMenu() {
        let parts = Parts(width: 1920, height: 1200), a = page(1), menu = Planes(copy: a)
        for r in 110 ..< 470 { memset(menu.y + r * 1920 + 100, 235, 250) } // over 4 of the parts
        while parts.next(a, at: 1, now: 1, bps: 5_000_000) != nil {}
        XCTAssertEqual(kind(parts.next(menu, at: 10_000_000, now: 10_000_000, bps: 300_000)), "s")
        while let m = parts.next(menu, at: 10_000_000, now: 10_000_000, bps: 300_000) { XCTAssertEqual(kind(m), "p") }
        let after = Planes(copy: a)
        XCTAssertEqual(kind(parts.next(after, at: 12_000_000, now: 12_000_000, bps: 300_000)), "s")
        let back = parts.next(after, at: 12_000_000, now: 12_000_000, bps: 300_000)
        XCTAssertEqual(kind(back), "r"); XCTAssertEqual(right(back!).count, 24)
        XCTAssertNil(parts.next(after, at: 12_000_000, now: 12_000_000, bps: 300_000))
    }

    /// While much of the screen moves, a message is no more than a slow network carries in 0.6 s, what is looked at first; a fast one has all of it.
    func testMovesInWhatTheNetworkCarries() {
        let first = page(1), moves = [page(3), page(5), page(7)], near: Set = [12, 14, 16]
        for (bps, parts) in [(100_000.0, 2 ... 6), (300_000, 6 ... 18), (20_000_000, 24 ... 24)] {
            let p = Parts(width: 1920, height: 1200)
            p.view = CGRect(x: 0, y: 0.5, width: 0.5, height: 0.25)
            while p.next(first, at: 1, now: 1, bps: 5_000_000) != nil {}
            XCTAssertEqual(kind(p.next(moves[0], at: 10_000_000, now: 10_000_000, bps: bps)), "s")
            var m = Data()
            for (i, screen) in moves.enumerated() { let now = 10_000_000 + UInt64(i) * 200_000; m = p.next(screen, at: now, now: now, bps: bps)! }
            let got = Set(right(m))
            XCTAssertEqual(kind(m), "p")
            XCTAssertTrue(parts.contains(got.count) && (got.isSubset(of: near) || got.isSuperset(of: near)), "at \(bps): \(got.sorted())")
            XCTAssertLessThan(Double(m.count) * 8 / bps, 0.7)
        }
    }

    /// Whether what the viewer has is found once a message is sent, or only as the next is asked for: the messages are the same.
    func testFollowsLater() {
        let soon = Parts(width: 1920, height: 1200), late = Parts(width: 1920, height: 1200)
        for (i, seed) in [UInt8(1), 3, 1, 5].enumerated() {
            let screen = page(seed), at = UInt64(i + 1) * 10_000_000
            for _ in 0 ..< 6 {
                let a = soon.next(screen, at: at, now: at, bps: 1_000_000), b = late.next(screen, at: at, now: at, bps: 1_000_000)
                soon.follow()
                XCTAssertEqual(a, b)
            }
        }
    }

    func testWakesADecoder() { XCTAssertTrue(PartsCodec.wakeDecoder()) }

    /// The encoder comes up before a picture is asked for. When it is not to be had then, it is asked for again and again, though the screen stays as it is, and no more often as it changes.
    func testAsksForTheEncoderAgain() {
        let lock = NSLock(), pipe = Pipe(), warm = expectation(description: "an encoder ahead"), answered = expectation(description: "a picture")
        var asked: [Date] = []
        let pull = Pull(out: Output(fd: pipe.fileHandleForWriting.fileDescriptor)) { w, h in
            if w == 640 { warm.fulfill(); return PartsCodec(width: w, height: h) }
            lock.lock(); defer { lock.unlock() }
            asked.append(Date())
            return asked.count > 3 ? PartsCodec(width: w, height: h) : nil
        }
        wait(for: [warm], timeout: 10)
        Thread.detachNewThread { readMessages(fd: pipe.fileHandleForReading.fileDescriptor) { k, _ in if k == .flow { answered.fulfill() } } }
        var image: CVPixelBuffer?
        CVPixelBufferCreate(nil, 1920, 1200, kCVPixelFormatType_420YpCbCr8BiPlanarVideoRange, nil, &image)
        page(1).fill(image!)
        pull.next(bps: 300_000)
        for _ in 0 ..< 20 { pull.encode(image!, time: .zero, stamps: Stamps(displayed: 1)) }
        wait(for: [answered], timeout: 10)
        lock.lock(); defer { lock.unlock() }
        XCTAssertEqual(asked.count, 4)
        for (a, b) in zip(asked, asked.dropFirst()) { XCTAssertGreaterThan(b.timeIntervalSince(a), 0.09) }
    }
}
