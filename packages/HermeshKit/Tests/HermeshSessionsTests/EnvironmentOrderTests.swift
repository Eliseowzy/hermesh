import Foundation
import HermeshSessions
import Testing

@Test func environmentOrderRanksAllTiersWithNameTieBreak() {
    var stabilizer = EnvironmentOrderStabilizer()
    let t0 = Date(timeIntervalSince1970: 1_000)
    let items = [
        EnvironmentOrderItem(id: "off-a", name: "Alpha Offline", tier: .offline),
        EnvironmentOrderItem(id: "unr", name: "Bravo Unreachable", tier: .unreachable),
        EnvironmentOrderItem(id: "pause", name: "Charlie Paused", tier: .paused),
        EnvironmentOrderItem(id: "conn", name: "Delta Connecting", tier: .connecting),
        EnvironmentOrderItem(id: "slow", name: "Echo Slow", tier: .slow, rttMs: 320),
        EnvironmentOrderItem(id: "on-b", name: "Zulu Online", tier: .online, rttMs: 35),
        EnvironmentOrderItem(id: "on-a", name: "Foxtrot Online", tier: .online, rttMs: 90),
    ]

    let res = stabilizer.update(items: items, now: t0)
    #expect(res.orderedIDs == ["on-a", "on-b", "slow", "conn", "pause", "unr", "off-a"])
    #expect(res.nextDeadline == nil)
    #expect(!res.didReorder)
}

@Test func environmentOrderSnapsImmediatelyOnFirstConnectedSnapshotAfterColdStart() {
    var stabilizer = EnvironmentOrderStabilizer()
    let t0 = Date(timeIntervalSince1970: 1_000)

    // Cold launch before Watch connects: all remote machines provisionally appear connecting.
    let provisional = [
        EnvironmentOrderItem(id: "linux", name: "Linux Studio", tier: .connecting),
        EnvironmentOrderItem(id: "mac", name: "Mac mini", tier: .connecting),
    ]
    let r0 = stabilizer.update(items: provisional, now: t0, globalConnectivityDown: true)
    #expect(r0.orderedIDs == ["linux", "mac"])

    // 200ms later Watch settles: Mac mini is online, Linux Studio is offline.
    // First connected snapshot commits immediately without waiting demoteDwell.
    let connected = [
        EnvironmentOrderItem(id: "linux", name: "Linux Studio", tier: .offline),
        EnvironmentOrderItem(id: "mac", name: "Mac mini", tier: .online, rttMs: 40),
    ]
    let r1 = stabilizer.update(items: connected, now: t0.addingTimeInterval(0.2), globalConnectivityDown: false)
    #expect(r1.orderedIDs == ["mac", "linux"])
    #expect(r1.didReorder)
    #expect(r1.nextDeadline == nil)
}

@Test func environmentOrderResistsBriefBlipsAndRttBoundaryOscillation() {
    var stabilizer = EnvironmentOrderStabilizer(
        slowEnterRttMs: 250,
        slowExitRttMs: 180,
        promoteDwell: 1.0,
        demoteDwell: 2.5
    )
    let t0 = Date(timeIntervalSince1970: 2_000)

    // Both start online; Alpha comes before Bravo alphabetically.
    _ = stabilizer.update(items: [
        EnvironmentOrderItem(id: "a", name: "Alpha", tier: .online, rttMs: 50),
        EnvironmentOrderItem(id: "b", name: "Bravo", tier: .online, rttMs: 50),
    ], now: t0)

    // 1. Brief 1.5s reconnect blip on Alpha does NOT demote it.
    let blip = stabilizer.update(items: [
        EnvironmentOrderItem(id: "a", name: "Alpha", tier: .connecting),
        EnvironmentOrderItem(id: "b", name: "Bravo", tier: .online, rttMs: 50),
    ], now: t0.addingTimeInterval(1.0))
    #expect(blip.orderedIDs == ["a", "b"])
    #expect(blip.nextDeadline == t0.addingTimeInterval(3.5))

    let recovered = stabilizer.update(items: [
        EnvironmentOrderItem(id: "a", name: "Alpha", tier: .online, rttMs: 60),
        EnvironmentOrderItem(id: "b", name: "Bravo", tier: .online, rttMs: 50),
    ], now: t0.addingTimeInterval(2.5))
    #expect(recovered.orderedIDs == ["a", "b"])
    #expect(recovered.nextDeadline == nil)

    // 2. Sustained slow RTT (>= 250ms) demotes Alpha after demoteDwell (2.5s).
    let spikeStart = t0.addingTimeInterval(10.0)
    let s1 = stabilizer.update(items: [
        EnvironmentOrderItem(id: "a", name: "Alpha", tier: .slow, rttMs: 265),
        EnvironmentOrderItem(id: "b", name: "Bravo", tier: .online, rttMs: 50),
    ], now: spikeStart)
    #expect(s1.orderedIDs == ["a", "b"])

    // Fluctuates to 230ms (above exit threshold 180ms): stays latched slow, keeps original deadline.
    let s2 = stabilizer.update(items: [
        EnvironmentOrderItem(id: "a", name: "Alpha", tier: .online, rttMs: 230),
        EnvironmentOrderItem(id: "b", name: "Bravo", tier: .online, rttMs: 50),
    ], now: spikeStart.addingTimeInterval(1.5))
    #expect(s2.orderedIDs == ["a", "b"])
    #expect(s2.nextDeadline == spikeStart.addingTimeInterval(2.5))

    // At +2.5s, Alpha commits to .slow and moves behind Bravo.
    let s3 = stabilizer.update(items: [
        EnvironmentOrderItem(id: "a", name: "Alpha", tier: .online, rttMs: 220),
        EnvironmentOrderItem(id: "b", name: "Bravo", tier: .online, rttMs: 50),
    ], now: spikeStart.addingTimeInterval(2.5))
    #expect(s3.orderedIDs == ["b", "a"])
    #expect(s3.didReorder)

    // Still at 195ms (inside hysteresis deadband > 180ms): must NOT bounce back to fast.
    let deadband = stabilizer.update(items: [
        EnvironmentOrderItem(id: "a", name: "Alpha", tier: .online, rttMs: 195),
        EnvironmentOrderItem(id: "b", name: "Bravo", tier: .online, rttMs: 50),
    ], now: spikeStart.addingTimeInterval(10.0))
    #expect(deadband.orderedIDs == ["b", "a"])
    #expect(deadband.nextDeadline == nil)

    // Drops to 160ms (<= 180ms): promotes back after promoteDwell (1.0s).
    let healStart = spikeStart.addingTimeInterval(12.0)
    let h1 = stabilizer.update(items: [
        EnvironmentOrderItem(id: "a", name: "Alpha", tier: .online, rttMs: 160),
        EnvironmentOrderItem(id: "b", name: "Bravo", tier: .online, rttMs: 50),
    ], now: healStart)
    #expect(h1.orderedIDs == ["b", "a"])
    #expect(h1.nextDeadline == healStart.addingTimeInterval(1.0))

    let h2 = stabilizer.update(items: [
        EnvironmentOrderItem(id: "a", name: "Alpha", tier: .online, rttMs: 155),
        EnvironmentOrderItem(id: "b", name: "Bravo", tier: .online, rttMs: 50),
    ], now: healStart.addingTimeInterval(1.0))
    #expect(h2.orderedIDs == ["a", "b"])
    #expect(h2.didReorder)
}

@Test func environmentOrderCoalescesBurstPromotionsIntoOneReorder() {
    var stabilizer = EnvironmentOrderStabilizer(promoteDwell: 1.0, demoteDwell: 2.5, coalesceMinAge: 0.4)
    let t0 = Date(timeIntervalSince1970: 3_000)

    _ = stabilizer.update(items: [
        EnvironmentOrderItem(id: "c", name: "Charlie", tier: .online, rttMs: 30),
        EnvironmentOrderItem(id: "a", name: "Alpha", tier: .offline),
        EnvironmentOrderItem(id: "b", name: "Bravo", tier: .offline),
    ], now: t0)

    // Alpha comes online at t+1.0, Bravo follows at t+1.4 (0.4s later).
    _ = stabilizer.update(items: [
        EnvironmentOrderItem(id: "c", name: "Charlie", tier: .online, rttMs: 30),
        EnvironmentOrderItem(id: "a", name: "Alpha", tier: .online, rttMs: 30),
        EnvironmentOrderItem(id: "b", name: "Bravo", tier: .offline),
    ], now: t0.addingTimeInterval(1.0))

    _ = stabilizer.update(items: [
        EnvironmentOrderItem(id: "c", name: "Charlie", tier: .online, rttMs: 30),
        EnvironmentOrderItem(id: "a", name: "Alpha", tier: .online, rttMs: 30),
        EnvironmentOrderItem(id: "b", name: "Bravo", tier: .online, rttMs: 30),
    ], now: t0.addingTimeInterval(1.4))

    // At t+2.0 Alpha's 1.0s dwell matures; Bravo has been online for 0.6s (>= 0.4s coalesceMinAge),
    // so both commit together in one single reorder.
    let burst = stabilizer.update(items: [
        EnvironmentOrderItem(id: "c", name: "Charlie", tier: .online, rttMs: 30),
        EnvironmentOrderItem(id: "a", name: "Alpha", tier: .online, rttMs: 30),
        EnvironmentOrderItem(id: "b", name: "Bravo", tier: .online, rttMs: 30),
    ], now: t0.addingTimeInterval(2.0))
    #expect(burst.orderedIDs == ["a", "b", "c"])
    #expect(burst.didReorder)
    #expect(burst.nextDeadline == nil)
}

@Test func environmentOrderFreezesDuringGlobalOutageAndActiveScroll() {
    var stabilizer = EnvironmentOrderStabilizer(promoteDwell: 1.0, demoteDwell: 2.5)
    let t0 = Date(timeIntervalSince1970: 4_000)

    // Settled order: Zulu (online) before Alpha (offline).
    let initial = stabilizer.update(items: [
        EnvironmentOrderItem(id: "z", name: "Zulu", tier: .online, rttMs: 40),
        EnvironmentOrderItem(id: "a", name: "Alpha", tier: .offline),
    ], now: t0)
    #expect(initial.orderedIDs == ["z", "a"])

    // Global outage (iPhone offline / Relay dropped): order stays frozen even though all pills show offline/connecting.
    let outage = stabilizer.update(items: [
        EnvironmentOrderItem(id: "z", name: "Zulu", tier: .connecting),
        EnvironmentOrderItem(id: "a", name: "Alpha", tier: .connecting),
    ], now: t0.addingTimeInterval(5.0), globalConnectivityDown: true)
    #expect(outage.orderedIDs == ["z", "a"])
    #expect(outage.nextDeadline == nil)

    // Alpha comes online while user is scrolling the strip: deferred until scrolling ends.
    let whileScrollingStart = t0.addingTimeInterval(10.0)
    _ = stabilizer.update(items: [
        EnvironmentOrderItem(id: "z", name: "Zulu", tier: .online, rttMs: 40),
        EnvironmentOrderItem(id: "a", name: "Alpha", tier: .online, rttMs: 40),
    ], now: whileScrollingStart, interactionLocked: true)

    let stillScrolling = stabilizer.update(items: [
        EnvironmentOrderItem(id: "z", name: "Zulu", tier: .online, rttMs: 40),
        EnvironmentOrderItem(id: "a", name: "Alpha", tier: .online, rttMs: 40),
    ], now: whileScrollingStart.addingTimeInterval(5.0), interactionLocked: true)
    #expect(stillScrolling.orderedIDs == ["z", "a"])
    #expect(stillScrolling.nextDeadline == nil)

    // Scroll settles: pending promotion commits immediately.
    let released = stabilizer.update(items: [
        EnvironmentOrderItem(id: "z", name: "Zulu", tier: .online, rttMs: 40),
        EnvironmentOrderItem(id: "a", name: "Alpha", tier: .online, rttMs: 40),
    ], now: whileScrollingStart.addingTimeInterval(5.1), interactionLocked: false)
    #expect(released.orderedIDs == ["a", "z"])
    #expect(released.didReorder)
}
