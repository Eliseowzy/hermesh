import Foundation

/// Detects no-op stalls and repeated action-state cycles without encoding app or site rules.
public struct StallGuard: Sendable {
    public enum ActionSignature: Equatable, Sendable {
        case click(xBucket: Int, yBucket: Int, button: ComputerAction.Button, count: Int)
        case move(xBucket: Int, yBucket: Int)
        case drag(fx: Int, fy: Int, tx: Int, ty: Int)
        case type(String, enter: Bool)
        case key(KeyCombo)
        case scroll(xBucket: Int?, yBucket: Int?, dxSign: Int, dySign: Int)
        case openApp(String)

        public init?(_ action: ComputerAction) {
            func bucket(_ value: Int) -> Int { value / 20 }
            func sign(_ value: Int) -> Int { value == 0 ? 0 : (value > 0 ? 1 : -1) }
            switch action {
            case .click(let x, let y, let button, let count):
                self = .click(xBucket: bucket(x), yBucket: bucket(y), button: button, count: count)
            case .move(let x, let y):
                self = .move(xBucket: bucket(x), yBucket: bucket(y))
            case .drag(let fx, let fy, let tx, let ty):
                self = .drag(fx: bucket(fx), fy: bucket(fy), tx: bucket(tx), ty: bucket(ty))
            case .type(let text, let enter):
                self = .type(text, enter: enter)
            case .key(let combo):
                self = .key(combo)
            case .scroll(let x, let y, let dx, let dy):
                self = .scroll(xBucket: x.map(bucket), yBucket: y.map(bucket), dxSign: sign(dx), dySign: sign(dy))
            case .openApp(let name):
                self = .openApp(name.trimmingCharacters(in: .whitespacesAndNewlines).lowercased())
            case .wait, .ask, .finish:
                return nil
            }
        }
    }

    public enum Assessment: Equatable, Sendable {
        case ok
        case warn(String)
        case stop(String)
    }

    private struct Entry: Sendable {
        let signature: ActionSignature
        let before: [UInt8]
    }

    public let unchangedWarnLimit: Int
    public let unchangedStopLimit: Int
    public let repeatWarnLimit: Int
    public let repeatStopLimit: Int
    public let windowSize: Int

    private var unchangedStreak = 0
    private var history: [Entry] = []

    public init(unchangedWarnLimit: Int = 2, unchangedStopLimit: Int = 4,
                repeatWarnLimit: Int = 2, repeatStopLimit: Int = 3, windowSize: Int = 16) {
        self.unchangedWarnLimit = unchangedWarnLimit
        self.unchangedStopLimit = unchangedStopLimit
        self.repeatWarnLimit = repeatWarnLimit
        self.repeatStopLimit = repeatStopLimit
        self.windowSize = windowSize
    }

    public mutating func reset() {
        unchangedStreak = 0
        history.removeAll()
    }

    /// Evaluates one completed turn against the frame before and after the executed actions.
    public mutating func record(actions: [ComputerAction], before: Shot, after: Shot) -> Assessment {
        if actions.contains(where: { if case .ask = $0 { return true }; return false }) {
            reset()
            return .ok
        }

        let unchanged = after.visuallyUnchanged(from: before)
        let signatures = actions.compactMap(ActionSignature.init)

        // Pure waits do not count as stalled actions, but a visible screen update still clears any streak.
        if signatures.isEmpty {
            if !unchanged && !before.fingerprint.isEmpty && !after.fingerprint.isEmpty {
                unchangedStreak = 0
            }
            return .ok
        }

        var maxRepeats = 0
        if !before.fingerprint.isEmpty {
            var uniqueSignatures: [ActionSignature] = []
            for signature in signatures where !uniqueSignatures.contains(signature) {
                uniqueSignatures.append(signature)
            }
            for signature in uniqueSignatures {
                let entry = Entry(signature: signature, before: before.fingerprint)
                history.append(entry)
                if history.count > windowSize {
                    history.removeFirst(history.count - windowSize)
                }
                let matches = history.reduce(into: 0) { count, past in
                    if past.signature == signature && Shot.fingerprintsMatch(past.before, before.fingerprint) {
                        count += 1
                    }
                }
                if matches > maxRepeats { maxRepeats = matches }
            }
        }

        if unchanged {
            unchangedStreak += 1
        } else {
            unchangedStreak = 0
        }

        if unchangedStreak >= unchangedStopLimit {
            return .stop("画面连续无变化，已停止。")
        }
        if maxRepeats >= repeatStopLimit {
            return .stop("检测到重复循环且无进展，已停止。")
        }
        if unchangedStreak >= unchangedWarnLimit {
            return .warn("Warning: the last \(unchangedStreak) actions produced no visible change on screen. Try a different approach, keyboard shortcut, or call ask_user.")
        }
        if maxRepeats >= repeatWarnLimit {
            return .warn("Warning: you have repeated this same action on the same screen state without progress. Try a different approach (such as keyboard shortcuts) or call ask_user.")
        }
        return .ok
    }
}
