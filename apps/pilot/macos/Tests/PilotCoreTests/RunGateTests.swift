import Testing
import PilotCore

@Test func noReplayAcrossTakeover() throws {
    let gate = RunGate()
    #expect(gate.prepare() == nil)
    #expect(gate.start())
    let old = try #require(gate.prepare())
    gate.pause()
    #expect(!gate.admit(old))
    #expect(gate.start())
    let fresh = try #require(gate.prepare())
    #expect(!gate.admit(old))
    #expect(gate.admit(fresh))
    #expect(!gate.admit(fresh))
    #expect(gate.prepare() == nil)
    #expect(!gate.finish(old, verified: true))
    #expect(gate.finish(fresh, verified: true))
}

@Test func awaitingReceiptBlocksResume() throws {
    let gate = RunGate()
    gate.start()
    let t = try #require(gate.prepare())
    #expect(gate.admit(t))
    gate.pause()
    #expect(!gate.start())
    #expect(!gate.finish(t, verified: true))
    #expect(gate.start())
    let second = try #require(gate.prepare())
    #expect(gate.admit(second))
    #expect(!gate.finish(second, verified: false))
    #expect(gate.phase == .paused)
}

@Test func stopIsTerminal() throws {
    for admitted in [true, false] {
        let gate = RunGate()
        gate.start()
        let t = try #require(gate.prepare())
        if admitted { #expect(gate.admit(t)) }
        gate.stop()
        gate.pause()
        #expect(!gate.admit(t))
        #expect(!gate.finish(t, verified: true))
        #expect(!gate.start())
        #expect(gate.phase == .stopped)
    }
}

@Test func escapeTiming() {
    var pair = EscapePair()
    let results = [1.0, 1.6, 1.8, 1.9].map { pair.push(at: $0) }
    #expect(results == [false, false, true, false])
}

@Test func concurrentStopAndAdmission() async throws {
    for _ in 0..<1000 {
        let gate = RunGate()
        gate.start()
        let t = try #require(gate.prepare())
        await withTaskGroup(of: Void.self) { group in
            group.addTask { gate.stop() }
            group.addTask {
                let alreadyStopped = gate.phase == .stopped
                let admitted = gate.admit(t)
                if alreadyStopped { #expect(!admitted) }
            }
        }
        #expect(!gate.admit(t))
        #expect(!gate.finish(t, verified: true))
        #expect(gate.phase == .stopped)
    }
}

@Test func deadlineBlocksAnAlreadyPreparedTicket() throws {
    let gate = RunGate(deadline:.now - .milliseconds(1))
    gate.start()
    let ticket = try #require(gate.prepare())
    #expect(!gate.admit(ticket))
}
