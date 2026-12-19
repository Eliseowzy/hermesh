import Foundation
import HermeshProto

/// Taking back a notification the owner has dealt with, on this device or
/// another (docs/notifications.md §6.3): the relay names the threads done
/// with in a background push, and the app looks for itself once it is open.
public enum NoticeSettled {
    /// The threads a background push says are dealt with, each up to a place in it.
    public static func threads(_ push: [AnyHashable: Any]) -> [String: UInt64] {
        let r = (push["hermesh"] as? [String: Any])?["r"] as? [String: Any] ?? [:]
        return r.compactMapValues { ($0 as? NSNumber)?.uint64Value }
    }

    /// Whether the notification with this userInfo is among them.
    public static func covers(_ threads: [String: UInt64], _ info: [AnyHashable: Any]) -> Bool {
        guard let h = info["hermesh"] as? [String: Any], let thread = h["t"] as? String,
              let upTo = threads[thread], let seq = (h["s"] as? NSNumber)?.uint64Value else { return false }
        return seq <= upTo
    }

    /// What the notification with this userInfo (filled in by NoticeText) adds to the app icon's badge
    /// (NoticeKey.applyingNotice).
    public static func badgeItem(_ info: [AnyHashable: Any]) -> String? {
        let (item, key): (String, String)
        switch (info["hermesh"] as? [String: Any])?["k"] as? String {
        case "question", "session_request": (item, key) = ("session", "session")
        case "pairing": (item, key) = ("pairing", "pairing")
        case "her": (item, key) = ("her", "her")
        default: return nil
        }
        guard let id = info[key] as? String, !id.isEmpty else { return nil }
        return "\(item):\(id)"
    }

    /// Whether the owner has dealt with it, as the app sees their world now.
    /// seen: the turns of each session this device saw finished, which its
    /// machine may not have told back yet.
    public static func settled(
        _ info: [AnyHashable: Any],
        sessions: [String: Session],
        pairingCodes: Set<String>,
        machines: [Hermesh_Local_V1_Machine],
        seen: [String: UInt32]
    ) -> Bool {
        switch (info["hermesh"] as? [String: Any])?["k"] as? String {
        case "question", "session_request":
            guard let s = (info["session"] as? String).flatMap({ sessions[$0] }) else { return false }
            return s.status == .archived || (s.pendingRequestID.isEmpty && s.pendingProposals == 0)
        case "turn_done", "failure":
            guard let s = (info["session"] as? String).flatMap({ sessions[$0] }) else { return false }
            return s.status == .archived || (s.finishedTurns > 0 && max(s.seenTurns, seen[s.sessionID] ?? 0) >= s.finishedTurns)
        case "her":
            guard let m = machines.first(where: { $0.machineID == info["her"] as? String }) else { return false }
            return m.online && m.her.enabled && m.her.unread == 0
        case "pairing":
            guard let code = info["pairing"] as? String else { return false }
            return !pairingCodes.contains(code)
        default:
            return false
        }
    }
}
