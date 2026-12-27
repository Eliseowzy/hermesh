import Foundation
import HermeshProto
import UserNotifications

public typealias Notice = Hermesh_Session_V1_Notice

private let reNoticeFence = try! NSRegularExpression(pattern: #"(?m)^\s*```[^\n]*\n?"#)
private let reNoticeHeading = try! NSRegularExpression(pattern: #"(?m)^\s*#{1,6}\s+"#)
private let reNoticeQuote = try! NSRegularExpression(pattern: #"(?m)^\s*>\s?"#)
private let reNoticeImgLink = try! NSRegularExpression(pattern: #"!\[([^\]]*)\]\([^)]+\)"#)
private let reNoticeLink = try! NSRegularExpression(pattern: #"\[([^\]]+)\]\([^)]+\)"#)
private let reNoticeBold = try! NSRegularExpression(pattern: #"(\*\*|__)([^*_\n]+)(\*\*|__)"#)
private let reNoticeCode = try! NSRegularExpression(pattern: #"`([^`\n]+)`"#)
private let reNoticeBlankRun = try! NSRegularExpression(pattern: #"\n[ \t]*\n+"#)

private func replace(_ re: NSRegularExpression, in s: String, with template: String) -> String {
    re.stringByReplacingMatches(in: s, range: NSRange(s.startIndex..., in: s), withTemplate: template)
}

/// Strips leading/trailing blank lines and common Markdown tokens so lock-screen
/// banners never render blank leading lines or raw markup syntax.
public func noticeExcerpt(_ raw: String, maxChars: Int = 360) -> String {
    var s = raw.replacingOccurrences(of: "\0", with: "").replacingOccurrences(of: "\r\n", with: "\n")
    s = replace(reNoticeFence, in: s, with: "")
    s = replace(reNoticeHeading, in: s, with: "")
    s = replace(reNoticeQuote, in: s, with: "")
    s = replace(reNoticeImgLink, in: s, with: "$1")
    s = replace(reNoticeLink, in: s, with: "$1")
    s = replace(reNoticeBold, in: s, with: "$2")
    s = replace(reNoticeCode, in: s, with: "$1")
    let lines = s.split(separator: "\n", omittingEmptySubsequences: false).map { line in
        String(line).replacingOccurrences(of: #"[ \t]+$"#, with: "", options: .regularExpression)
    }
    s = replace(reNoticeBlankRun, in: lines.joined(separator: "\n"), with: "\n")
        .trimmingCharacters(in: .whitespacesAndNewlines)
    guard !s.isEmpty else { return "" }
    if s.count <= maxChars { return s }
    let end = s.index(s.startIndex, offsetBy: maxChars)
    return String(s[..<end]).trimmingCharacters(in: .whitespacesAndNewlines) + "…"
}

/// A notice's progress in about two banner lines: the excerpt on one line, cut
/// at `units` half-width characters (a CJK or other full-width character counts two).
public func noticeBrief(_ raw: String, units: Int = 80) -> String {
    let line = noticeExcerpt(raw, maxChars: .max).replacingOccurrences(of: #"\s*\n\s*"#, with: " ", options: .regularExpression)
    var width = 0
    var out = ""
    for ch in line {
        width += (ch.unicodeScalars.first?.value ?? 0) >= 0x2E80 ? 2 : 1
        if width > units { return out.trimmingCharacters(in: .whitespaces) + "…" }
        out.append(ch)
    }
    return line
}

/// A notice's words on the lock screen, as the app says them. The relay
/// and Apple carry only the notice's ciphertext; the notification extension
/// opens it and fills the notification with this. herEnvironments: how many
/// of the owner's machines run Her (a Her notice names its machine when
/// there are several, as the Mac's do).
public enum NoticeText {
    public static func fill(_ c: UNMutableNotificationContent, with n: Notice, herEnvironments: Int = 1) {
        var info = c.userInfo
        info["session"] = n.sessionID
        c.threadIdentifier = n.kind == "pairing" ? "pairing" : n.sessionID
        switch n.kind {
        case "question":
            c.title = String(localized: "Waiting for your answer", bundle: .module)
            c.subtitle = n.title
            let required = n.question.items.filter { !$0.optional }
            let shownItems = required.isEmpty ? n.question.items : required
            let qText = noticeExcerpt(shownItems.map(\.text).joined(separator: "\n"))
            c.body = qText.isEmpty ? String(localized: "Open the session to review the request.", bundle: .module) : qText
            c.categoryIdentifier = "question"
            c.interruptionLevel = .timeSensitive
            info["question"] = n.question.questionID
            info["item"] = n.question.items.first?.id ?? ""
            info["options"] = n.question.items.first?.options.map(\.label) ?? []
        case "session_request":
            switch n.requestKind {
            case "tool_cmd":
                c.title = String(localized: "Wants to run a command", bundle: .module)
            case "tool":
                c.title = String(localized: "Needs tool permission", bundle: .module)
            case "plan":
                c.title = String(localized: "Plan ready for review", bundle: .module)
            case "secret":
                c.title = String(localized: "Needs a secret", bundle: .module)
            case "proposal":
                // A collaborator's first message waiting for the owner (docs/collaboration-collaborator.md §3.5).
                let person = n.person.isEmpty ? String(localized: "Someone", bundle: .module) : n.person
                c.title = String(localized: "\(person)’s message waits for you", bundle: .module)
            default:
                c.title = String(localized: "Needs your review", bundle: .module)
            }
            c.subtitle = n.title
            let summary = noticeExcerpt(n.text, maxChars: 240)
            c.body = summary.isEmpty ? String(localized: "Open the session to review the request.", bundle: .module) : summary
            c.interruptionLevel = .timeSensitive
        case "failure":
            var f = Failure()
            f.kind = n.failure
            f.message = n.failureMessage
            let failed = String(localized: "Failed", bundle: .module)
            let reason = failureTitle(n.failure, failure: f)
            c.title = reason == failed ? failed : "\(failed) · \(reason)"
            c.subtitle = n.title
            let advice = failureAdvice(f)
            let msg = noticeExcerpt(n.failureMessage, maxChars: 240)
            c.body = !advice.isEmpty ? advice : (!msg.isEmpty ? msg : String(localized: "Open the session for details.", bundle: .module))
        case "turn_done":
            let done = String(localized: "notice.done", defaultValue: "Done", bundle: .module, comment: "A finished turn (the session status “Done” is another word in some languages)")
            c.title = n.diffStat.filesChanged > 0 ? "\(done) · +\(n.diffStat.insertions) −\(n.diffStat.deletions)" : done
            c.subtitle = n.title
            let said = noticeBrief(n.prompt, units: 34)
            c.body = [noticeBrief(n.text), said.isEmpty ? "" : String(localized: "You: \(said)", bundle: .module)]
                .filter { !$0.isEmpty }.joined(separator: "\n")
        case "session_started":
            c.title = n.grant.isEmpty
                ? String(localized: "New task", bundle: .module)
                : String(localized: "New task · started by \(n.grant)", bundle: .module)
            c.subtitle = n.title
            c.interruptionLevel = .passive
            c.sound = nil
        case "pairing":
            switch n.pairingKind {
            case .device:
                c.title = String(localized: "Wants to become a trusted device", bundle: .module)
            case .machine:
                c.title = String(localized: "Wants to join as an environment", bundle: .module)
            default:
                c.title = String(localized: "Wants to connect", bundle: .module)
            }
            let code = n.verificationCode.isEmpty ? n.pairingCode : n.verificationCode
            c.subtitle = String(localized: "\(n.pairingLabel) · Code \(code)", bundle: .module)
            c.body = String(localized: "Approve only if the code matches; deny if you don’t recognize it.", bundle: .module)
            c.interruptionLevel = .timeSensitive
            info["pairing"] = n.pairingCode
        case "her":
            let name = n.botName.isEmpty ? "Her" : n.botName
            let multi = herEnvironments > 1 && !n.machine.isEmpty
            switch n.herKind {
            case "approval":
                c.title = "\(name) · \(String(localized: "Waiting for your approval", bundle: .module))"
                c.subtitle = multi ? n.machine : ""
                c.interruptionLevel = .timeSensitive
            case "question":
                c.title = "\(name) · \(String(localized: "Waiting for your answer", bundle: .module))"
                c.subtitle = multi ? n.machine : ""
                c.interruptionLevel = .timeSensitive
            default:
                c.title = multi ? "\(name) · \(n.machine)" : name
                c.subtitle = ""
            }
            let cleaned = n.herKind == "approval" || n.herKind == "question" ? noticeExcerpt(n.text) : noticeBrief(n.text)
            c.body = cleaned.isEmpty ? n.text.trimmingCharacters(in: .whitespacesAndNewlines) : cleaned
            c.threadIdentifier = "her:\(n.machineID):\(n.botID)"
            info["her"] = n.machineID
            info["bot"] = n.botID
        case "machine_updated":
            let name = n.machine.isEmpty ? "Hermesh" : n.machine
            c.title = String(localized: "\(name) updated", bundle: .module)
            c.subtitle = ""
            c.body = String(localized: "Now running Hermesh \(n.text).", bundle: .module)
            c.threadIdentifier = "machine:\(n.machineID)"
            info["machine"] = n.machineID
        case "machine_update_failed":
            let name = n.machine.isEmpty ? "Hermesh" : n.machine
            c.title = String(localized: "\(name) update failed", bundle: .module)
            c.subtitle = ""
            c.body = noticeExcerpt(n.text, maxChars: 240)
            c.threadIdentifier = "machine:\(n.machineID)"
            info["machine"] = n.machineID
        case "share_request", "share_invite", "share_ready":
            // docs/collaboration.md §3.1: the three moments of a share.
            let person = n.person.isEmpty ? String(localized: "Someone", bundle: .module) : n.person
            switch n.kind {
            case "share_request":
                c.title = String(localized: "\(person) accepted your invite", bundle: .module)
                c.body = String(localized: "They see the session only after you confirm.", bundle: .module)
                c.interruptionLevel = .timeSensitive
            case "share_invite":
                c.title = String(localized: "\(person) invited you to collaborate on a session", bundle: .module)
                c.body = String(localized: "You’ll see it once you accept and they confirm.", bundle: .module)
            default:
                c.title = String(localized: "\(person) confirmed the share", bundle: .module)
                c.body = String(localized: "You can now open the session.", bundle: .module)
            }
            c.subtitle = ""
            c.threadIdentifier = "share"
            if !n.offerID.isEmpty { info["shareOffer"] = n.offerID }
        case "publish_request":
            let person = n.person.isEmpty ? String(localized: "Someone", bundle: .module) : n.person
            c.title = String(localized: "\(person) asks to view what you shared", bundle: .module)
            c.subtitle = ""
            c.body = String(localized: "Once you allow it, they can open the page.", bundle: .module)
            c.interruptionLevel = .timeSensitive
            c.threadIdentifier = "share"
            info["publish"] = n.sessionID
        default:
            break
        }
        c.userInfo = info
    }

    /// A question one tap answers from the notification: its first item is a
    /// single choice, and the rest may be left out.
    public static func quickAnswerable(_ q: Question) -> Bool {
        guard let item = q.items.first else { return false }
        return !item.options.isEmpty && !item.multiSelect && !item.secret && q.items.dropFirst().allSatisfy(\.optional)
    }
}
