import Foundation
import HermeshProto

// Words and times for sessions. A port of @hermesh/core's text.ts and
// calendar.ts.

public typealias FailureKind = Hermesh_Session_V1_FailureKind
public typealias Failure = Hermesh_Session_V1_Failure

/// "09:05", on a 24-hour clock.
public func hourMinute(_ d: Date, calendar: Calendar = .current) -> String {
    let c = calendar.dateComponents([.hour, .minute], from: d)
    return String(format: "%02d:%02d", c.hour ?? 0, c.minute ?? 0)
}

/// "Oct 3" / "10月3日".
public func monthDay(_ d: Date) -> String { d.formatted(.dateTime.month(.abbreviated).day()) }

/// "Mon" / "周一".
public func weekdayName(_ d: Date) -> String { d.formatted(.dateTime.weekday(.abbreviated)) }

/// When something last changed: "15:42" today, "Yesterday", a weekday within the week, else the date.
public func shortTime(_ d: Date, now: Date, calendar: Calendar = .current) -> String {
    if calendar.isDate(d, inSameDayAs: now) { return hourMinute(d, calendar: calendar) }
    if isYesterday(d, now: now, calendar: calendar) { return String(localized: "Yesterday", bundle: .module) }
    if withinWeek(d, now: now, calendar: calendar) { return weekdayName(d) }
    return monthDay(d)
}

/// How long something has been running (seconds): "4:12", "1:02:03".
public func clockText(_ seconds: Double) -> String {
    let s = max(0, Int(seconds))
    let m = s / 60
    return m >= 60 ? String(format: "%d:%02d:%02d", m / 60, m % 60, s % 60) : String(format: "%d:%02d", m, s % 60)
}

/// "just now", "12 min ago", "3 hr ago", "Yesterday 14:20", "Oct 15".
public func agoText(_ d: Date, now: Date, calendar: Calendar = .current) -> String {
    let s = now.timeIntervalSince(d)
    if s < 60 { return String(localized: "just now", bundle: .module) }
    if s < 3600 { return String(localized: "\(Int(s / 60)) min ago", bundle: .module) }
    if calendar.isDate(d, inSameDayAs: now) { return String(localized: "\(Int(s / 3600)) hr ago", bundle: .module) }
    if isYesterday(d, now: now, calendar: calendar) { return String(localized: "Yesterday \(hourMinute(d, calendar: calendar))", bundle: .module) }
    return monthDay(d)
}

/// The session list's time: "just now", "12 min ago" today, then "Yesterday", a weekday, or the date.
public func listTime(_ d: Date, now: Date, calendar: Calendar = .current) -> String {
    calendar.isDate(d, inSameDayAs: now) ? agoText(d, now: now, calendar: calendar) : shortTime(d, now: now, calendar: calendar)
}

/// A token count in the app's display language, independent of its region.
public func tokensText(_ n: UInt64, language: String = Bundle.main.preferredLocalizations.first ?? "en") -> String {
    guard n >= 1000 else { return String(n) }
    let lang = language.lowercased().split(separator: "-").first.map { String($0.split(separator: "_").first ?? $0) } ?? "en"
    if lang == "ko" && n < 10_000 {
        let rem = n % 1000
        let tail = rem < 10 ? "00\(rem)" : rem < 100 ? "0\(rem)" : "\(rem)"
        return "\(n / 1000),\(tail)"
    }
    let cjkUnits: [(UInt64, String)]? = switch lang {
    case "zh": [(1000, "千"), (10_000, "万"), (100_000_000, "亿"), (1_000_000_000_000, "万亿")]
    case "ja": [(1000, "千"), (10_000, "万"), (100_000_000, "億"), (1_000_000_000_000, "兆")]
    case "ko": [(10_000, "만"), (100_000_000, "억"), (1_000_000_000_000, "조")]
    default: nil
    }
    if cjkUnits == nil && n < 1_000_000 { return "\(n / 1000)K" }

    let units: [(UInt64, String)] = if let cjkUnits {
        cjkUnits
    } else if lang == "de" {
        [(1_000_000, " Mio."), (1_000_000_000, " Mrd."), (1_000_000_000_000, " Bio.")]
    } else {
        [(1_000_000, "M"), (1_000_000_000, "B"), (1_000_000_000_000, "T")]
    }
    var (scale, suffix) = units[0]
    for (next, unit) in units.dropFirst() {
        if n < next - scale / 20 { break }
        (scale, suffix) = (next, unit)
    }
    if suffix == "M" || suffix == " Mio." {
        let millions = String(format: "%.1f", Double(n) / 1e6)
        let num = millions.hasSuffix(".0") ? String(millions.dropLast(2)) : millions
        return (lang == "de" ? num.replacingOccurrences(of: ".", with: ",") : num) + suffix
    }
    let step = scale / 10
    let tenths = n / step + (n % step >= step / 2 ? 1 : 0)
    let sep = lang == "de" ? "," : "."
    return (tenths % 10 == 0 ? "\(tenths / 10)" : "\(tenths / 10)\(sep)\(tenths % 10)") + suffix
}

/// "22 min left" until a question expires.
public func minutesLeft(until: Date, now: Date) -> String {
    let m = max(1, Int((until.timeIntervalSince(now) / 60).rounded(.up)))
    return String(localized: "\(m) min left", bundle: .module)
}

public func statusTitle(_ s: SessionStatus) -> String {
    switch s {
    case .queued: String(localized: "Queued", bundle: .module)
    case .preparing: String(localized: "Preparing", bundle: .module)
    case .running: String(localized: "Running", bundle: .module)
    case .idle: String(localized: "Idle", bundle: .module)
    case .archived: String(localized: "Archived", bundle: .module)
    case .crashed: String(localized: "Crashed", bundle: .module)
    case .waitingInput: String(localized: "Waiting for you", bundle: .module)
    default: String(localized: "State unknown", bundle: .module) // its machine cannot be read now
    }
}

public func isDaemonRestartFailure(_ f: Failure?) -> Bool {
    guard let f else { return false }
    return f.kind == .agentCrashed && f.message.hasPrefix("hermeshd restarted")
}

public func isServiceBusyFailure(_ f: Failure?) -> Bool {
    guard let f else { return false }
    guard f.kind == .rateLimit || f.kind == .providerError else { return false }
    if f.httpStatus == 502 || f.httpStatus == 503 || f.httpStatus == 504 || f.httpStatus == 529 {
        return true
    }
    let lower = f.message.lowercased()
    if lower.range(of: #"(?:^|[^0-9])(502|503|504|529)(?:[^0-9]|$)"#, options: .regularExpression) != nil {
        return true
    }
    return lower.range(of: #"no capacity|at capacity|over capacity|capacity exceeded|overloaded|serveroverloaded|experiencing high traffic|high traffic|service unavailable|temporarily unavailable|currently unavailable|server busy|service busy|bad gateway|gateway timeout"#, options: .regularExpression) != nil
}

public func failureTitle(_ k: FailureKind, failure: Failure? = nil) -> String {
    if isDaemonRestartFailure(failure) {
        return String(localized: "Hermesh restarted", bundle: .module)
    }
    if isServiceBusyFailure(failure) {
        return String(localized: "Service busy", bundle: .module)
    }
    return switch k {
    case .auth: String(localized: "Not signed in", bundle: .module)
    case .quota: String(localized: "Out of quota", bundle: .module)
    case .rateLimit: String(localized: "Rate limited", bundle: .module)
    case .providerError: String(localized: "Model service error", bundle: .module)
    case .network: String(localized: "Network error", bundle: .module)
    case .contextOverflow: String(localized: "Context is full", bundle: .module)
    case .modelUnavailable: String(localized: "Model unavailable", bundle: .module)
    case .invalidRequest: String(localized: "Request rejected", bundle: .module)
    case .refused: String(localized: "The model refused", bundle: .module)
    case .limitReached: String(localized: "Step limit reached", bundle: .module)
    case .resumeRejected: String(localized: "Can’t resume the task", bundle: .module)
    case .agentCrashed: String(localized: "The agent quit unexpectedly", bundle: .module)
    case .stalled: String(localized: "No progress for a long time", bundle: .module)
    case .timeout: String(localized: "Took too long", bundle: .module)
    case .startFailed: String(localized: "Couldn’t start the agent", bundle: .module)
    case .baseRefUnavailable: String(localized: "Base ref not found", bundle: .module)
    case .workspace: String(localized: "Workspace unavailable", bundle: .module)
    default: String(localized: "Failed", bundle: .module)
    }
}

/// A failure told of the coding agent, in a sentence ("Codex couldn’t
/// start"): the title of the card a failed session ends with.
public func failureHeadline(_ k: FailureKind, agent: String, failure: Failure? = nil) -> String {
    if isDaemonRestartFailure(failure) {
        return String(localized: "Hermesh restarted during this turn", bundle: .module)
    }
    if isServiceBusyFailure(failure) {
        return String(localized: "\(agent)’s service is busy", bundle: .module)
    }
    return switch k {
    case .auth: String(localized: "\(agent) isn’t signed in", bundle: .module)
    case .quota: String(localized: "\(agent) is out of quota", bundle: .module)
    case .rateLimit: String(localized: "\(agent) was rate limited", bundle: .module)
    case .providerError: String(localized: "\(agent)’s model service failed", bundle: .module)
    case .network: String(localized: "\(agent) lost the network", bundle: .module)
    case .contextOverflow: String(localized: "\(agent)’s context is full", bundle: .module)
    case .modelUnavailable: String(localized: "This model isn’t available to \(agent)", bundle: .module)
    case .invalidRequest: String(localized: "\(agent)’s request was rejected", bundle: .module)
    case .refused: String(localized: "The model refused this task", bundle: .module)
    case .limitReached: String(localized: "\(agent) reached its step limit", bundle: .module)
    case .resumeRejected: String(localized: "\(agent) couldn’t pick up the earlier conversation", bundle: .module)
    case .agentCrashed: String(localized: "\(agent) quit unexpectedly", bundle: .module)
    case .stalled: String(localized: "\(agent) made no progress for a long time", bundle: .module)
    case .timeout: String(localized: "This turn ran past its time limit", bundle: .module)
    case .startFailed: String(localized: "\(agent) couldn’t start", bundle: .module)
    case .baseRefUnavailable: String(localized: "The worktree’s base ref was not found", bundle: .module)
    case .workspace: String(localized: "Couldn’t set up the workspace", bundle: .module)
    default: String(localized: "\(agent) ran into an error", bundle: .module)
    }
}

/// What to do about a failure; the daemon's hint when there is no advice of our own.
public func failureAdvice(_ f: Failure) -> String {
    switch f.kind {
    case .auth: String(localized: "Sign in by running the coding agent’s CLI once on that machine, as the same user.", bundle: .module)
    case .quota: String(localized: "Try again once the quota resets, or use another agent or model.", bundle: .module)
    case .rateLimit, .providerError, .network: String(localized: "A temporary problem: sending another message later will do.", bundle: .module)
    case .contextOverflow, .resumeRejected: String(localized: "The next message continues in a new context; the changes in the worktree are all there.", bundle: .module)
    case .modelUnavailable: String(localized: "Start a new task with another model.", bundle: .module)
    case .limitReached: String(localized: "Say “continue” to let it go on.", bundle: .module)
    case .agentCrashed, .stalled: String(localized: "The next message resumes the task.", bundle: .module)
    case .startFailed: String(localized: "Open that machine’s page in Hermesh Settings to see what keeps it from starting agents.", bundle: .module)
    case .baseRefUnavailable: f.message + " " + String(localized: "Check the base ref name, and that the branch or tag is on the project’s remote (the machine fetches it from there). Then send another message in this task to retry the original request.", bundle: .module)
    case .workspace: String(localized: "Check the project folder or Git branch state (expand Details for the exact message), then retry or send another message.", bundle: .module)
    default: f.hint
    }
}

/// Shortens what a tool call shows: paths inside the session's worktree are
/// made relative to it, and a command run through `sh -lc '…'` is shown as
/// the command.
public func toolSummary(_ s: String, sessionID: String) -> String {
    var out = s
    if !sessionID.isEmpty, let re = try? NSRegularExpression(pattern: #"\S*/"# + NSRegularExpression.escapedPattern(for: sessionID) + "/") {
        out = re.stringByReplacingMatches(in: out, range: NSRange(out.startIndex..., in: out), withTemplate: "")
    }
    if let re = try? NSRegularExpression(pattern: #"^(?:/bin/|/usr/bin/)?(?:ba|z)?sh -l?c '(.*)'$"#, options: [.dotMatchesLineSeparators]) {
        out = re.stringByReplacingMatches(in: out, range: NSRange(out.startIndex..., in: out), withTemplate: "$1")
    }
    return out
}

/// What a session is doing now, in a few words: "Editing store_test.go",
/// "Running go test ./...", or its state.
public func phaseText(_ s: Session) -> String {
    switch s.status {
    case .queued:
        return s.queueHeld
            ? String(localized: "Queue paused", bundle: .module)
            : String(localized: "Queued", bundle: .module)
    case .preparing: return String(localized: "Preparing the worktree…", bundle: .module)
    case .waitingInput: return String(localized: "Waiting for you", bundle: .module)
    case .running: break
    default: return statusTitle(s.status)
    }
    let tool = s.progress.currentTool
    if tool.isEmpty { return String(localized: "Thinking", bundle: .module) }
    let name = String(tool.drop { $0 == ":" })
    let parts: [String]
    if let i = name.firstIndex(of: ":") {
        parts = [String(name[..<i]), String(name[name.index(after: i)...])].filter { !$0.isEmpty }.map { $0.trimmingCharacters(in: .whitespaces) }
    } else {
        parts = [name].filter { !$0.isEmpty }.map { $0.trimmingCharacters(in: .whitespaces) }
    }
    let summary = toolSummary(parts.count > 1 ? parts[1] : parts.first ?? "", sessionID: s.sessionID)
    switch s.progress.phase {
    case "editing": return String(localized: "Editing \(summary)", bundle: .module)
    case "running_shell": return String(localized: "Running \(summary)", bundle: .module)
    default: return parts.count > 1 ? "\(parts[0]) \(summary)" : summary
    }
}

/// Coding agents by the id a session or grant names.
public func agentTitle(_ id: String) -> String {
    switch id {
    case "claude": "Claude Code"
    case "codex": "Codex"
    case "gemini": "Gemini CLI"
    case "antigravity": "Antigravity"
    case "cursor": "Cursor"
    case "copilot": "Copilot CLI"
    case "opencode": "OpenCode"
    case "qwen": "Qwen Code"
    case "qwenpaw": "QwenPaw"
    case "goose": "Goose"
    case "omp": "OMP"
    case "auggie": "Augment"
    case "kimi": "Kimi"
    case "kiro": "Kiro"
    case "qoder": "Qoder"
    case "qoder-cn": "Qoder CN"
    case "deepseek": "DeepSeek Harness"
    case "codebuddy": "CodeBuddy Code"
    case "minimax": "MiniMax Code"
    case "grok": "Grok"
    // Her, the provider of her own conversations (docs/her-conversations.md).
    case "her": "Her"
    default: id
    }
}

/// A coding agent's short name, for dense lines (the Mac's codingAgentShort).
public func agentShortTitle(_ id: String) -> String {
    switch id {
    case "claude": "Claude"
    case "copilot": "Copilot"
    case "codebuddy": "CodeBuddy"
    case "deepseek": "DeepSeek"
    case "gemini": "Gemini"
    case "minimax": "MiniMax"
    default: agentTitle(id)
    }
}

/// A model as people call it: the name its agent gives it (Codex's display
/// names, Claude Code's aliases), else a Claude model's ID read out
/// ("claude-opus-5-5" → "Opus 5.5"), else the ID itself.
public func modelTitle(_ id: String, _ models: [Hermesh_Machine_V1_AgentModel] = []) -> String {
    if let n = models.first(where: { $0.id == id })?.name, !n.isEmpty { return n }
    if id.hasPrefix("["), id.hasSuffix("]"),
       let data = id.data(using: .utf8),
       let tuple = try? JSONDecoder().decode([String].self, from: data),
       tuple.count == 2, !tuple[1].isEmpty {
        return tuple[1]
    }
    guard let m = id.wholeMatch(of: #/claude-([a-z]+)-(\d+)(?:-(\d{1,2}))?(?:-\d{8})?(\[1m\])?/#) else { return id }
    return "\(m.1.prefix(1).uppercased())\(m.1.dropFirst()) \(m.2)\(m.3.map { ".\($0)" } ?? "")\(m.4 == nil ? "" : " (1M)")"
}

/// Items joined the way this language lists them ("a, b" / "a、b").
public func listText(_ items: [String]) -> String {
    items.joined(separator: String(localized: ", ", bundle: .module, comment: "Separates the items of a list"))
}
