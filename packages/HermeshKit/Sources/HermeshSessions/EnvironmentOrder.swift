import Foundation

/// Coarse availability tier for ordering environment pills: responsive online environments first,
/// slow, connecting, paused, unreachable, and offline environments progressively toward the end.
public enum EnvironmentSortTier: Int, Comparable, Sendable, Equatable {
    /// Online and responsive (green indicator).
    case online = 0
    /// Online with elevated tunnel latency (orange indicator).
    case slow = 1
    /// Connecting, reconnecting, or syncing (pulsing orange indicator).
    case connecting = 2
    /// Online, paused from accepting new tasks (orange indicator).
    case paused = 3
    /// Online on relay, tunnel unreachable / not responding (red indicator).
    case unreachable = 4
    /// Offline (hollow gray indicator, dashed capsule).
    case offline = 5

    public static func < (lhs: Self, rhs: Self) -> Bool {
        lhs.rawValue < rhs.rawValue
    }
}

/// Live snapshot of one environment passed to `EnvironmentOrderStabilizer`.
public struct EnvironmentOrderItem: Equatable, Sendable {
    public var id: String
    public var name: String
    public var tier: EnvironmentSortTier
    /// Measured tunnel RTT in milliseconds when online (nil for local machines or non-ready tunnels).
    public var rttMs: Int64?

    public init(id: String, name: String, tier: EnvironmentSortTier, rttMs: Int64? = nil) {
        self.id = id
        self.name = name
        self.tier = tier
        self.rttMs = rttMs
    }
}

/// Output of one stabilization pass over the environment list.
public struct EnvironmentOrderResult: Equatable, Sendable {
    /// Machine IDs in their committed display order.
    public var orderedIDs: [String]
    /// Earliest timestamp when a pending tier change becomes eligible to commit, or `nil` when settled/frozen.
    public var nextDeadline: Date?
    /// Whether the committed ID sequence changed compared to the previous pass.
    public var didReorder: Bool

    public init(orderedIDs: [String], nextDeadline: Date?, didReorder: Bool) {
        self.orderedIDs = orderedIDs
        self.nextDeadline = nextDeadline
        self.didReorder = didReorder
    }
}

/// Anti-jitter order stabilizer for live connection-aware environment strips.
///
/// Visual indicators stay real-time while spatial position resists flicker through four mechanisms:
/// 1. Coarse availability tiers with deterministic name/ID tie-breaking (never sorting by raw RTT).
/// 2. Dual-threshold RTT hysteresis (`slowEnterRttMs` / `slowExitRttMs`) to eliminate boundary ping-pong.
/// 3. Asymmetric dwell + burst coalescing: promotions settle faster (`promoteDwell`) than demotions
///    (`demoteDwell`), and when one change matures, sibling changes already stable for `coalesceMinAge`
///    commit in the same pass to avoid choppy multi-step shuffles.
/// 4. Global outage and active-interaction freeze: phone/relay outages freeze the last known order so
///    reconnects don't scramble the strip; active scrolling defers reorders until the gesture settles.
public struct EnvironmentOrderStabilizer: Equatable, Sendable {
    private struct PendingChange: Equatable, Sendable {
        var tier: EnvironmentSortTier
        var since: Date
    }

    public var slowEnterRttMs: Int64
    public var slowExitRttMs: Int64
    public var promoteDwell: TimeInterval
    public var demoteDwell: TimeInterval
    public var coalesceMinAge: TimeInterval

    private var hasSettledConnected = false
    private var committedTiers: [String: EnvironmentSortTier] = [:]
    private var slowLatched: Set<String> = []
    private var pending: [String: PendingChange] = [:]
    private var lastOrderedIDs: [String] = []

    public init(
        slowEnterRttMs: Int64 = 250,
        slowExitRttMs: Int64 = 180,
        promoteDwell: TimeInterval = 1.0,
        demoteDwell: TimeInterval = 2.5,
        coalesceMinAge: TimeInterval = 0.4
    ) {
        self.slowEnterRttMs = slowEnterRttMs
        self.slowExitRttMs = slowExitRttMs
        self.promoteDwell = promoteDwell
        self.demoteDwell = demoteDwell
        self.coalesceMinAge = coalesceMinAge
    }

    /// Maps an optional RTT measurement into three hysteresis zones so SwiftUI views can avoid
    /// re-running reconciliation on harmless RTT noise inside the same band.
    public static func rttZone(rttMs: Int64?, enter: Int64 = 250, exit: Int64 = 180) -> Int {
        guard let rttMs else { return 0 }
        if rttMs >= enter { return 2 }
        if rttMs > exit { return 1 }
        return 0
    }

    /// Updates internal hysteresis/dwell state and returns the stabilized display order.
    public mutating func update(
        items: [EnvironmentOrderItem],
        now: Date,
        globalConnectivityDown: Bool = false,
        interactionLocked: Bool = false
    ) -> EnvironmentOrderResult {
        let validIDs = Set(items.map(\.id))
        committedTiers = committedTiers.filter { validIDs.contains($0.key) }
        slowLatched = slowLatched.intersection(validIDs)
        pending = pending.filter { validIDs.contains($0.key) }

        if globalConnectivityDown {
            // Freeze committed tiers across phone/relay outages; only seed newly seen machines.
            pending.removeAll()
            for item in items where committedTiers[item.id] == nil {
                committedTiers[item.id] = item.tier
                if item.tier == .slow {
                    slowLatched.insert(item.id)
                }
            }
            return finalize(items: items, nextDeadline: nil)
        }

        let isFirstConnectedSettle = !hasSettledConnected
        if !items.isEmpty {
            hasSettledConnected = true
        }

        for item in items {
            let observed = observedTier(for: item)
            if isFirstConnectedSettle || committedTiers[item.id] == nil {
                committedTiers[item.id] = observed
                pending.removeValue(forKey: item.id)
                continue
            }
            let committed = committedTiers[item.id]!
            if observed == committed {
                pending.removeValue(forKey: item.id)
            } else if pending[item.id]?.tier != observed {
                pending[item.id] = PendingChange(tier: observed, since: now)
            }
        }

        if !interactionLocked {
            let hasRipe = pending.contains { id, change in
                guard let committed = committedTiers[id] else { return false }
                return now.timeIntervalSince(change.since) >= dwell(from: committed, to: change.tier)
            }
            if hasRipe {
                var committedIDs: [String] = []
                for (id, change) in pending {
                    guard let committed = committedTiers[id] else { continue }
                    let age = now.timeIntervalSince(change.since)
                    if age >= dwell(from: committed, to: change.tier) || age >= coalesceMinAge {
                        committedTiers[id] = change.tier
                        committedIDs.append(id)
                    }
                }
                for id in committedIDs {
                    pending.removeValue(forKey: id)
                }
            }
        }

        let nextDeadline: Date? = if interactionLocked {
            nil
        } else {
            pending.compactMap { id, change -> Date? in
                guard let committed = committedTiers[id] else { return nil }
                return change.since.addingTimeInterval(dwell(from: committed, to: change.tier))
            }.min()
        }

        return finalize(items: items, nextDeadline: nextDeadline)
    }

    private mutating func observedTier(for item: EnvironmentOrderItem) -> EnvironmentSortTier {
        switch item.tier {
        case .online, .slow:
            let isSlow: Bool
            if item.tier == .slow {
                isSlow = true
            } else if let rtt = item.rttMs {
                isSlow = slowLatched.contains(item.id) ? (rtt > slowExitRttMs) : (rtt >= slowEnterRttMs)
            } else {
                isSlow = false
            }
            if isSlow {
                slowLatched.insert(item.id)
                return .slow
            } else {
                slowLatched.remove(item.id)
                return .online
            }
        default:
            slowLatched.remove(item.id)
            return item.tier
        }
    }

    private func dwell(from committed: EnvironmentSortTier, to observed: EnvironmentSortTier) -> TimeInterval {
        observed < committed ? promoteDwell : demoteDwell
    }

    private mutating func finalize(items: [EnvironmentOrderItem], nextDeadline: Date?) -> EnvironmentOrderResult {
        let orderedIDs = items.sorted { a, b in
            let ta = committedTiers[a.id] ?? a.tier
            let tb = committedTiers[b.id] ?? b.tier
            if ta != tb { return ta < tb }
            let cmp = a.name.localizedStandardCompare(b.name)
            if cmp != .orderedSame { return cmp == .orderedAscending }
            return a.id < b.id
        }.map(\.id)

        let didReorder = !lastOrderedIDs.isEmpty && orderedIDs != lastOrderedIDs
        lastOrderedIDs = orderedIDs
        return EnvironmentOrderResult(orderedIDs: orderedIDs, nextDeadline: nextDeadline, didReorder: didReorder)
    }
}
