import Foundation
import HermeshProto
import Testing
@testable import HermeshSessions

// What one streamed delta costs the page's reducer (applySessionEvent), by how many items the page holds and how
// long the reply already is. Prints numbers; run with
//   HERMESH_MEASURE=1 swift test --package-path packages/HermeshKit -c release --filter streamedDeltaCost

private func measurePage(items: Int, replyChars: Int) -> Hermesh_Session_V1_SessionProjection {
    var p = Hermesh_Session_V1_SessionProjection()
    p.session = .with {
        $0.sessionID = "s"
        $0.progress.lastEventSeq = UInt64(items)
    }
    for i in 0..<(items - 1) {
        p.items.append(.with {
            $0.itemID = "i-\(i)"
            $0.sessionID = "s"
            $0.runID = "r-\(i >> 3)"
            $0.seq = UInt64(i + 1)
            $0.kind = i % 8 == 0 ? .userMessage : .toolCall
            $0.text = "Read file\(i).ts"
            $0.output = "ok\n"
            $0.status = "completed"
        })
    }
    p.items.append(.with {
        $0.itemID = "msg"
        $0.sessionID = "s"
        $0.runID = "r-live"
        $0.seq = UInt64(items)
        $0.kind = .assistantMessage
        $0.text = String(repeating: "字", count: replyChars)
        $0.streaming = true
        $0.status = "running"
    })
    return p
}

@Test(.enabled(if: ProcessInfo.processInfo.environment["HERMESH_MEASURE"] != nil))
func streamedDeltaCost() {
    var delta = Hermesh_Session_V1_SessionEvent()
    delta.sessionID = "s"
    delta.type = "item.delta"
    delta.targetItemID = "msg"
    delta.textDelta = "tok "
    let clock = ContinuousClock()
    print("items   reply chars    µs/delta (one at a time)    µs/delta (batches of 4)")
    for items in [20, 80, 400, 2000] {
        for chars in [0, 30_000] {
            let n = 5_000
            var p = measurePage(items: items, replyChars: chars)
            let one = clock.measure {
                for _ in 0..<n { p = applySessionEvent(delta, to: p) }
            }
            var q = measurePage(items: items, replyChars: chars)
            let batch = [delta, delta, delta, delta]
            let four = clock.measure {
                for _ in 0..<(n / 4) { q = applySessionEventBatch(batch, to: q) }
            }
            #expect(p.items.last?.text.utf8.count == q.items.last?.text.utf8.count)
            let us = { (d: Duration) in Double(d.components.seconds) * 1e6 + Double(d.components.attoseconds) / 1e12 }
            print(String(format: "%-7d %-14d %24.2f %26.2f", items, chars, us(one) / Double(n), us(four) / Double(n)))
        }
    }
}
