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
        let agentFull = agentTitle(n.agent)
        let agentName = agentFull.isEmpty ? "Agent" : agentFull
        switch n.kind {
        case "question":
            c.title = agentFull.isEmpty
                ? String(localized: "Waiting for your input", bundle: .module)
                : String(localized: "\(agentFull) is waiting for your input", bundle: .module)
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
                c.title = String(localized: "\(agentName) wants to run a command", bundle: .module)
            case "tool":
                c.title = String(localized: "\(agentName) needs tool permission", bundle: .module)
            case "plan":
                c.title = String(localized: "\(agentName) wants you to review a plan", bundle: .module)
            case "secret":
                c.title = String(localized: "\(agentName) needs a secret", bundle: .module)
            default:
                c.title = String(localized: "\(agentName) needs your review", bundle: .module)
            }
            c.subtitle = [n.title, n.project].filter { !$0.isEmpty }.joined(separator: " · ")
            let summary = noticeExcerpt(n.text, maxChars: 240)
            c.body = summary.isEmpty ? String(localized: "Open the session to review the request.", bundle: .module) : summary
            c.interruptionLevel = .timeSensitive
        case "failure":
            var f = Failure()
            f.kind = n.failure
            f.message = n.failureMessage
            c.title = failureHeadline(n.failure, agent: agentName, failure: f)
            c.subtitle = [n.title, n.project].filter { !$0.isEmpty }.joined(separator: " · ")
            let advice = failureAdvice(f)
            let msg = noticeExcerpt(n.failureMessage, maxChars: 240)
            c.body = !advice.isEmpty ? advice : (!msg.isEmpty ? msg : String(localized: "Open the session for details.", bundle: .module))
        case "turn_done":
            c.title = agentFull.isEmpty
                ? String(localized: "Turn \(Int(n.turn)) done", bundle: .module)
                : String(localized: "\(agentFull) · Turn \(Int(n.turn)) done", bundle: .module)
            let files = Int(n.diffStat.filesChanged)
            let ins = Int(n.diffStat.insertions)
            let del = Int(n.diffStat.deletions)
            c.subtitle = files > 0 ? "\(n.title) · +\(ins) −\(del)" : n.title
            let excerpt = noticeExcerpt(n.text)
            if !excerpt.isEmpty {
                c.body = excerpt
                break
            }
            if files == 0 {
                c.body = String(localized: "No file changes", bundle: .module)
            } else if files == 1 {
                c.body = String(localized: "1 file +\(Int(n.diffStat.insertions)) −\(Int(n.diffStat.deletions))", bundle: .module)
            } else {
                c.body = String(localized: "\(Int(n.diffStat.filesChanged)) files +\(Int(n.diffStat.insertions)) −\(Int(n.diffStat.deletions))", bundle: .module)
            }
        case "session_started":
            let short = agentShortTitle(n.agent)
            let shortName = short.isEmpty ? "Agent" : short
            c.title = !n.grant.isEmpty
                ? String(localized: "\(n.grant) started a task with \(shortName)", bundle: .module)
                : String(localized: "\(agentName) started a new task", bundle: .module)
            c.subtitle = n.title
            c.body = [agentFull, n.project, n.machine].filter { !$0.isEmpty }.joined(separator: " · ")
            c.interruptionLevel = .passive
            c.sound = nil
        case "pairing":
            switch n.pairingKind {
            case .device:
                c.title = String(localized: "“\(n.pairingLabel)” wants to become your trusted device", bundle: .module)
            case .machine:
                c.title = String(localized: "“\(n.pairingLabel)” wants to join as an environment", bundle: .module)
            default:
                c.title = String(localized: "“\(n.pairingLabel)” wants to connect", bundle: .module)
            }
            let code = n.verificationCode.isEmpty ? n.pairingCode : n.verificationCode
            c.subtitle = String(localized: "Verification code \(code)", bundle: .module)
            c.body = String(localized: "Approve if it matches the code on the other screen, or deny if you don’t recognize it.", bundle: .module)
            c.interruptionLevel = .timeSensitive
            info["pairing"] = n.pairingCode
        case "her":
            let name = n.botName.isEmpty ? "Her" : n.botName
            let multi = herEnvironments > 1 && !n.machine.isEmpty
            switch n.herKind {
            case "approval":
                c.title = String(localized: "\(name) is waiting for your approval", bundle: .module)
                c.subtitle = multi ? n.machine : ""
                c.interruptionLevel = .timeSensitive
            case "question":
                c.title = String(localized: "\(name) is waiting for your answer", bundle: .module)
                c.subtitle = multi ? n.machine : ""
                c.interruptionLevel = .timeSensitive
            default:
                c.title = multi ? "\(name) · \(n.machine)" : name
                c.subtitle = ""
            }
            let cleaned = noticeExcerpt(n.text)
            c.body = cleaned.isEmpty ? n.text.trimmingCharacters(in: .whitespacesAndNewlines) : cleaned
            c.threadIdentifier = "her:\(n.machineID):\(n.botID)"
            info["her"] = n.machineID
            info["bot"] = n.botID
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
