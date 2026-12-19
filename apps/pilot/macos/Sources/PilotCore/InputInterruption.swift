import Foundation
import CoreGraphics

/// Physical user input class used by the shared-control conflict matrix.
public enum UserActivity: Sendable, Equatable, Hashable {
    case pointer
    case keyboard
    case click
}

/// Filters synthetic events posted by Pilot so monitors only react to real physical input.
public enum PhysicalEventFilter {
    /// Default jitter floor (points) for physical mouseMoved events.
    public static let pointerJitterThreshold: Double = 1.0

    public static func isSynthetic(sourcePID: Int64, ownPID: Int64, userData: Int64, pilotTag: Int64) -> Bool {
        if userData == pilotTag { return true }
        if ownPID != 0 && sourcePID == ownPID { return true }
        return false
    }

    public static func isSignificantMove(deltaX: Int64, deltaY: Int64, from: CGPoint?, to: CGPoint,
                                         threshold: Double = pointerJitterThreshold) -> Bool {
        if deltaX == 0 && deltaY == 0 {
            guard let from else { return false }
            return abs(to.x - from.x) > threshold || abs(to.y - from.y) > threshold
        }
        if abs(Double(deltaX)) > threshold || abs(Double(deltaY)) > threshold { return true }
        guard let from else { return true }
        return abs(to.x - from.x) > threshold || abs(to.y - from.y) > threshold
    }
}

/// Outcome of checking an action against recorded physical input boundaries.
public enum GuardDecision: Sendable, Equatable {
    case allow
    case deferFreshFrame(reason: String)
    case interrupted(reason: String)
}

/// Thread-safe shared-control conflict matrix modeled on Skydive's UserInputInterruption.
///
/// Moving the pointer never terminates a task; it only yields cursor ownership and asks
/// pre-move mouse-button actions to wait for a fresh picture. Clicking, dragging, scrolling,
/// or pressing keys during active input scopes interrupts cleanly.
public final class InputInterruption: @unchecked Sendable {
    public struct Boundary: Sendable, Equatable {
        public let revision: UInt64
        public let latest: ContinuousClock.Instant
        public let resumeAfter: ContinuousClock.Instant
    }

    public struct RecordResult: Sendable, Equatable {
        public let revision: UInt64
        public let shouldInterrupt: Bool
    }

    private let lock = NSLock()
    private var revision: UInt64 = 0
    private var boundaries: [UserActivity: Boundary] = [:]
    private var activeScope: InputScope?
    private var activeStartRevision: UInt64?
    private var quietPeriods: [UserActivity: Duration]
    private var hasConflictingHold = false
    private var interruptedReason: String?

    public init(pointerQuietPeriod: Duration = .zero,
                keyboardQuietPeriod: Duration = .zero,
                clickQuietPeriod: Duration = .zero) {
        self.quietPeriods = [
            .pointer: pointerQuietPeriod,
            .keyboard: keyboardQuietPeriod,
            .click: clickQuietPeriod,
        ]
    }

    /// 3 x 5 conflict matrix between physical user activity and Pilot's active action scope.
    public static func conflicts(activity: UserActivity, scope: InputScope) -> Bool {
        switch scope {
        case .drawing:
            return false
        case .passive:
            return activity == .click
        case .pointer, .keyboard:
            return activity != .pointer
        case .mouseButton:
            return true
        }
    }

    /// Whether a live activity immediately interrupts an in-flight scope.
    /// Pointer movement only yields/defers; it never kills the whole task.
    public static func interruptsImmediately(activity: UserActivity, scope: InputScope) -> Bool {
        switch activity {
        case .pointer:
            return false
        case .keyboard:
            return scope == .pointer || scope == .mouseButton || scope == .keyboard
        case .click:
            return scope != .drawing
        }
    }

    public var currentRevision: UInt64 { lock.withLock { revision } }

    public func reset() {
        lock.withLock {
            revision = 0
            boundaries.removeAll()
            activeScope = nil
            activeStartRevision = nil
            hasConflictingHold = false
            interruptedReason = nil
        }
    }

    public func setConflictingHold(_ held: Bool) {
        lock.withLock { hasConflictingHold = held }
    }

    @discardableResult
    public func record(_ activity: UserActivity, at time: ContinuousClock.Instant = .now) -> RecordResult {
        lock.withLock {
            revision &+= 1
            let quiet = quietPeriods[activity] ?? .zero
            let resumeAfter = time.advanced(by: quiet)
            let existing = boundaries[activity]
            let latest = existing.map { max($0.latest, time) } ?? time
            let effectiveResume = existing.map { max($0.resumeAfter, resumeAfter) } ?? resumeAfter
            boundaries[activity] = Boundary(revision: revision, latest: latest, resumeAfter: effectiveResume)

            let scope = activeScope ?? .passive
            let interrupt = Self.interruptsImmediately(activity: activity, scope: scope)
            if interrupt && interruptedReason == nil {
                interruptedReason = "你已接管，已停止。"
            }
            return RecordResult(revision: revision, shouldInterrupt: interrupt)
        }
    }

    public func hasNewConflict(since startRevision: UInt64, for scope: InputScope) -> Bool {
        lock.withLock {
            if interruptedReason != nil { return true }
            return boundaries.contains { activity, boundary in
                boundary.revision > startRevision && Self.conflicts(activity: activity, scope: scope)
            }
        }
    }

    public func resumeDeadline(for scope: InputScope, capturedAt: ContinuousClock.Instant) -> ContinuousClock.Instant? {
        lock.withLock {
            var latest: ContinuousClock.Instant?
            for (activity, boundary) in boundaries where Self.conflicts(activity: activity, scope: scope) {
                if capturedAt <= boundary.resumeAfter {
                    latest = latest.map { max($0, boundary.resumeAfter) } ?? boundary.resumeAfter
                }
            }
            return latest
        }
    }

    public func isActiveActionValid() -> Bool {
        lock.withLock {
            if interruptedReason != nil { return false }
            guard let scope = activeScope, let startRev = activeStartRevision else { return true }
            return !boundaries.contains { activity, boundary in
                boundary.revision > startRev && Self.conflicts(activity: activity, scope: scope)
            }
        }
    }

    public func beginAction(_ scope: InputScope, capturedAt: ContinuousClock.Instant) -> GuardDecision {
        lock.withLock {
            if let reason = interruptedReason, scope != .drawing {
                return .interrupted(reason: reason)
            }
            if hasConflictingHold && scope != .drawing {
                return .deferFreshFrame(reason: "A button or key is currently held. Wait for the fresh picture.")
            }
            for activity in [UserActivity.click, .keyboard, .pointer] where Self.conflicts(activity: activity, scope: scope) {
                if let boundary = boundaries[activity], capturedAt <= boundary.resumeAfter {
                    if activity == .pointer {
                        return .deferFreshFrame(reason: "The user moved the pointer after this frame. Check the next picture before acting.")
                    }
                    if activity == .keyboard {
                        return .deferFreshFrame(reason: "The user pressed a key after this frame. Check the next picture before continuing.")
                    }
                    return .interrupted(reason: "你已接管，已停止。")
                }
            }
            activeScope = scope
            activeStartRevision = revision
            return .allow
        }
    }

    public func endAction() {
        lock.withLock {
            activeScope = nil
            activeStartRevision = nil
        }
    }
}

/// Tracks parked user cursor position while Pilot temporarily drives the system pointer.
public final class SharedPointerState: @unchecked Sendable {
    private let lock = NSLock()
    private var ownsCursor = false
    private var userPosition: CGPoint?
    private var modelPosition: CGPoint?
    private var heldButtonCount = 0
    private var pendingUserRestore = false

    public init() {}

    public var isOwnedByModel: Bool { lock.withLock { ownsCursor } }
    public var parkedUserPosition: CGPoint? { lock.withLock { userPosition } }

    /// Records the user's current pointer before Pilot moves/clicks, without overwriting it on consecutive actions.
    public func beginModelAction(currentSystemLocation: CGPoint) {
        lock.withLock {
            if !ownsCursor {
                userPosition = currentSystemLocation
                modelPosition = currentSystemLocation
                ownsCursor = true
            }
        }
    }

    public func modelMoved(to target: CGPoint) {
        lock.withLock { modelPosition = target }
    }

    public func setHeldButtonCount(_ count: Int) {
        lock.withLock { heldButtonCount = max(0, count) }
    }

    /// Returns the parked user position if ownership should be handed back immediately.
    /// If Pilot currently holds a mouse button, defers warp until release to prevent unintended drags.
    public func userMoved() -> CGPoint? {
        lock.withLock {
            guard ownsCursor, let parked = userPosition else { return nil }
            if heldButtonCount > 0 {
                pendingUserRestore = true
                return nil
            }
            ownsCursor = false
            userPosition = nil
            pendingUserRestore = false
            return parked
        }
    }

    /// Pops a deferred cursor restoration after Pilot releases a held button.
    public func consumePendingRestore() -> CGPoint? {
        lock.withLock {
            guard pendingUserRestore, heldButtonCount == 0, let parked = userPosition else { return nil }
            ownsCursor = false
            userPosition = nil
            pendingUserRestore = false
            return parked
        }
    }

    /// Ends Pilot cursor ownership and returns the parked user position to restore, if any.
    public func releaseOwnership() -> CGPoint? {
        lock.withLock {
            let parked = ownsCursor ? userPosition : nil
            ownsCursor = false
            userPosition = nil
            modelPosition = nil
            pendingUserRestore = false
            return parked
        }
    }

    /// Last known model pointer position (used to compute relative mouse deltas).
    public func lastModelPosition() -> CGPoint? {
        lock.withLock { modelPosition }
    }
}

public struct EscapePair {
    private var previous: TimeInterval?
    public init() {}
    public mutating func push(at time: TimeInterval) -> Bool {
        if let previous, time >= previous, time - previous <= 0.45 {
            self.previous = nil
            return true
        }
        previous = time
        return false
    }
}
