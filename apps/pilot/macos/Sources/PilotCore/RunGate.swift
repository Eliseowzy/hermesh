import Foundation

/// Admission is the linearization point. Never hold this lock across AppKit or AX.
public final class RunGate: @unchecked Sendable {
    public enum Phase: Sendable, Equatable { case ready, running, paused, stopped }
    public struct Ticket: Sendable, Equatable {
        fileprivate let id = UUID()
    }

    private let lock = NSLock()
    private var state: Phase = .ready
    private var pending: Ticket?
    private var inFlight: Ticket?

    private let deadline: ContinuousClock.Instant?
    public init(deadline: ContinuousClock.Instant? = nil) { self.deadline = deadline }
    public var phase: Phase { lock.withLock { state } }

    @discardableResult public func start() -> Bool {
        lock.withLock {
            guard state == .ready || state == .paused, inFlight == nil else { return false }
            state = .running
            return true
        }
    }

    public func prepare() -> Ticket? {
        lock.withLock {
            guard state == .running, pending == nil, inFlight == nil else { return nil }
            let ticket = Ticket()
            pending = ticket
            return ticket
        }
    }

    public func admit(_ ticket: Ticket) -> Bool {
        lock.withLock {
            guard deadline.map({ .now < $0 }) ?? true, state == .running, pending == ticket else { return false }
            pending = nil
            inFlight = ticket
            return true
        }
    }

    /// A late receipt may resolve an outstanding operation but never restart a run.
    @discardableResult public func finish(_ ticket: Ticket, verified: Bool) -> Bool {
        lock.withLock {
            guard inFlight == ticket else { return false }
            inFlight = nil
            if !verified && state == .running { state = .paused }
            return state == .running
        }
    }

    public func pause() {
        lock.withLock {
            pending = nil
            if state == .running { state = .paused }
        }
    }

    public func stop() {
        lock.withLock {
            pending = nil
            state = .stopped
        }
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
