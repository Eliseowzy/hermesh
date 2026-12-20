import Foundation

// The conversation with Her as the Mac's Her entry draws it (her-client's
// botChat.ts): the owner's messages, and each message Her sent with
// send_to_user (words, files, a question, or a secure card), in the order
// they were sent, with what a sub-agent told the owner, which reads the
// same, a card for each coding session she started or worked on, where she
// last did (docs/her-team.md §4.4), one for the team's work she counted
// (§6.3), and a failure where a task
// failed. What else Her did and wrote for
// herself never shows. An approval is no part of it: it waits above the
// composer.

public let sendToUser = "send_to_user"
/// The mesh tool that starts a coding session (docs/her-mesh.md §4.2).
public let sessionStart = "session_start"
/// The mesh tools that ask more of a session she started or works on: its card follows them.
let sessionAsks: Set = ["session_send", "session_answer"]
/// The mesh tool that counts the team's work (docs/her-team.md §6.3).
public let workSummary = "work_summary"
/// The tool that makes and changes routines (bot-mode-design §6.21).
public let manageRoutine = "manage_routine"

/// A row of the conversation.
public struct HerItem: Equatable, Identifiable, Sendable {
    public let key: String
    /// When it was sent (ms).
    public let ts: Double
    public var kind: Kind
    /// The routine's run whose report this message passes on.
    public var source: HerRoutineSource?
    /// What the owner's message replies to or marks, in the order it was sent (docs/her-reply.md,
    /// docs/message-select-reply.md §5.4).
    public var replies: [HerReply]
    /// The first of them: what a message of one reply replies to.
    public var reply: HerReply? {
        get { replies.first }
        set { replies = newValue.map { [$0] } ?? [] }
    }
    public var id: String { key }

    public enum Kind: Equatable, Sendable {
        /// The owner's: its words, its pictures, the files it names (where they were uploaded on the machine). queued: sent while Her was busy, not in the conversation yet.
        case user(text: String, images: [HerImage], files: [String], queued: Bool)
        /// Words from Her, in Markdown.
        case her(String)
        /// Files and pictures Her sent, with her words if she had any.
        case attachment(files: [HerFile], text: String?)
        /// A question, with answers to tap if they can be listed; open: they can still be tapped.
        case question(text: String, options: [String], open: Bool)
        /// A secure card her made for the owner to answer (as send_to_user's result carries it), with Her's words if any.
        case card(JSON, text: String?)
        /// A task that failed; last: none ran since.
        case failure(HerFailure, last: Bool)
        /// A message this device keeps until the machine is back (HerSend); error: why the last try failed.
        case waiting(id: String, text: String, files: [String], error: String)
        /// A message this app is sending (HerSend has not answered), or couldn't: refused says why.
        case sending(id: String, text: String, images: [HerImage], files: [String], refused: String?)
        /// Her's onboarding while no model works there (HerOnboarding).
        case onboarding
        /// A coding session Her started, where she last had to do with it: one row a session.
        case session(HerStarted)
        /// The team's work over some days, as Her counted it for the owner.
        case work(HerWork)
        /// What Her did to a routine, as a line of its own.
        case routine(HerRoutineChange)
    }

    public init(key: String, ts: Double, kind: Kind, source: HerRoutineSource? = nil, reply: HerReply? = nil, replies: [HerReply] = []) {
        self.key = key
        self.ts = ts
        self.kind = kind
        self.source = source
        self.replies = replies.isEmpty ? reply.map { [$0] } ?? [] : replies
    }

    /// Drawn as the owner's: on the right.
    public var isOwner: Bool {
        switch kind {
        case .user, .waiting: true
        default: false
        }
    }
}

public struct HerImage: Equatable, Sendable {
    public var mime: String
    /// Base64.
    public var data: String

    public init(mime: String, data: String) {
        self.mime = mime
        self.data = data
    }
}

/// A file Her sent, as its call's result describes it.
public struct HerFile: Equatable, Sendable {
    /// On the machine, absolute.
    public var path: String
    public var name: String
    public var size: Int
    /// One that shows as a picture.
    public var image: Bool
    /// The copy her kept of it as it was when sent (docs/her-deliverables.md §4.1), absolute. Nil from a her that
    /// keeps none, and for a file too large.
    public var snapshot: String?
    /// Its content's SHA-256, when her knew it: what the place it was read to is kept by (docs/her-reading.md §3).
    public var sha256: String? = nil

    /// What to read of it: the copy, as it was when sent, when her kept one; else the file where it is now.
    public var source: String { snapshot ?? path }
}

/// A coding session Her started or works on, as her session_start call's result names it (its details, docs/her-team.md §6.2, or
/// the CLI's document, docs/cli-output.md): enough to find the session, and to name it when the phone holds it no more.
public struct HerStarted: Equatable, Sendable {
    public var sessionID: String
    public var title: String
    public var agent: String
    /// The machine's name.
    public var machine: String

    public init(sessionID: String, title: String, agent: String, machine: String) {
        self.sessionID = sessionID
        self.title = title
        self.agent = agent
        self.machine = machine
    }

    /// From a result: its details' session, or else its text, a command's document that succeeded and names one (a Her
    /// Server on an older hermeshd sends no details); nil when neither names a session.
    init?(result r: HerResult) {
        if r.details["session"].object != nil {
            guard let id = r.details["session"]["session_id"].string, !id.isEmpty else { return nil }
            self.init(id, r.details["session"])
            return
        }
        guard let doc = try? JSON.parse(Data(r.text.utf8)), doc["ok"].bool == true, let id = doc["session"]["session_id"].string, !id.isEmpty else { return nil }
        self.init(id, doc["session"])
    }

    private init(_ id: String, _ s: JSON) {
        self.init(sessionID: id, title: s["title"].string ?? "", agent: s["agent"].string ?? "", machine: s["machine"].string ?? "")
    }

    /// From news of a session (docs/her-mesh.md §6.2), its first line: `<session_news … session="…" title="…"
    /// agent="…" project="machine/project" …>`, each value as Go quotes it. Nil for any other text.
    init?(news text: String) {
        guard text.hasPrefix("<session_news ") else { return nil }
        let head = text[..<(text.firstIndex(of: "\n") ?? text.endIndex)]
        func attr(_ name: String) -> String? {
            guard let r = head.range(of: " \(name)=\"") else { return nil }
            var value = "", escaped = false
            for c in head[r.upperBound...] {
                if escaped { value.append(c); escaped = false } else if c == "\\" { escaped = true } else if c == "\"" { return value } else { value.append(c) }
            }
            return nil
        }
        guard let id = attr("session"), !id.isEmpty else { return nil }
        let project = attr("project") ?? ""
        self.init(sessionID: id, title: attr("title") ?? "", agent: attr("agent") ?? "", machine: project.split(separator: "/").first.map(String.init) ?? project)
    }
}

/// The team's work over some days, as Her's work_summary call's result details carry it (docs/her-team.md §6.3).
public struct HerWork: Equatable, Sendable {
    public struct Group: Equatable, Sendable {
        /// The coding agent, or who sent the work: a client id, or "owner".
        public var id: String
        public var sessions: Int
        public var turns: Int
    }

    public var days: Int
    public var sessions: Int
    public var done: Int
    public var turns: Int
    public var failedTurns: Int
    public var tokens: Int
    /// Sessions at work in each hour (one day) or day.
    public var buckets: [Int]
    /// The busiest first.
    public var agents: [Group]
    public var senders: [Group]

    public init(days: Int, sessions: Int, done: Int, turns: Int, failedTurns: Int, tokens: Int, buckets: [Int], agents: [Group], senders: [Group]) {
        self.days = days
        self.sessions = sessions
        self.done = done
        self.turns = turns
        self.failedTurns = failedTurns
        self.tokens = tokens
        self.buckets = buckets
        self.agents = agents
        self.senders = senders
    }

    /// From a result's details; nil without counts.
    init?(details d: JSON) {
        let w = d["work"]
        guard w.object != nil, let sessions = w["sessions"].int else { return nil }
        func groups(_ key: String, _ id: String) -> [Group] {
            (w[key].array ?? []).compactMap { g in g[id].string.map { Group(id: $0, sessions: g["sessions"].int ?? 0, turns: g["turns"].int ?? 0) } }
        }
        self.init(days: w["days"].int ?? 1, sessions: sessions, done: w["done"].int ?? 0, turns: w["turns"].int ?? 0, failedTurns: w["failed_turns"].int ?? 0,
                  tokens: (w["input_tokens"].int ?? 0) + (w["output_tokens"].int ?? 0), buckets: (w["buckets"].array ?? []).map { $0.int ?? 0 },
                  agents: groups("by_agent", "agent"), senders: groups("by_client", "client"))
    }
}

/// What a manage_routine call changed, as its result's details say; reading a routine changes nothing, and has none.
public struct HerRoutineChange: Equatable, Sendable {
    /// "create", "update", "pause", "resume" or "delete".
    public var action: String
    public var routineID: String
    public var name: String
    public var when: String
    public var nextRun: Date?

    public init(action: String, routineID: String, name: String, when: String, nextRun: Date? = nil) {
        self.action = action
        self.routineID = routineID
        self.name = name
        self.when = when
        self.nextRun = nextRun
    }

    init?(details d: JSON) {
        guard let action = d["action"].string, let id = d["routine_id"].string else { return nil }
        self.init(action: action, routineID: id, name: d["name"].string ?? "", when: d["when"].string ?? "", nextRun: herDate(d["next_run"]))
    }
}

/// The run of a routine whose report a message passes on: the run's mail names it.
public struct HerRoutineSource: Equatable, Sendable {
    public var routineID: String
    public var runID: String
    public var name: String

    public init(routineID: String, runID: String, name: String) {
        self.routineID = routineID
        self.runID = runID
        self.name = name
    }
}

/// How a tool call stands, from its result and the task under way.
enum CallState { case done, failed, denied, live, cancelled }

/// The conversation as rows, oldest first.
public func herChat(_ v: HerSession) -> [HerItem] {
    var results: [String: HerResult] = [:]
    for case .result(let r) in v.entries { results[r.callID] = r }
    let live = Dictionary((v.live?.tools ?? []).map { ($0.callID, $0) }, uniquingKeysWith: { $1 })
    // The last reply's calls may still run; earlier ones without a result were cancelled.
    let lastReply = v.entries.lastIndex { if case .assistant = $0 { return true } else { return false } }
    func state(_ id: String, open: Bool) -> CallState {
        if let r = results[id] { return r.isError ? (live[id]?.phase == .denied || deniedText(r.text) ? .denied : .failed) : .done }
        if let l = live[id] { return l.phase == .denied ? .denied : .live }
        return open ? .live : .cancelled
    }

    var out: [HerItem] = []
    // The run whose report the task under way passes on.
    var source: HerRoutineSource?
    // Each session as it was last named, and those whose news the task under way brought: their cards follow what
    // she then tells the owner.
    var named: [String: HerStarted] = [:]
    var news: [String] = []
    // One card a session, the last: where each is in out, and those a later one took the place of. Its key stays
    // the same, so the card moves rather than is made again.
    var cards: [String: Int] = [:]
    var gone = Set<Int>()
    func card(_ id: String, at ts: Double) {
        guard let s = named[id] else { return }
        if let was = cards[id] {
            guard ts >= out[was].ts else { return }
            gone.insert(was)
        }
        cards[id] = out.count
        out.append(HerItem(key: "session:\(id)", ts: ts, kind: .session(s)))
    }
    for (i, e) in v.entries.enumerated() {
        switch e {
        case .user(let id, let content, let ts, let mail):
            if let mail {
                // What a sub-agent told the owner reads as a message from Her.
                if mail.kind == "to_user" { out.append(HerItem(key: id, ts: ts, kind: .her(messageBody(texts(content))))) }
                if let routine = mail.routineID { source = HerRoutineSource(routineID: routine, runID: mail.fromID, name: mail.fromName) }
                // News comes from its session (hermeshd's herNews): its words are read only to name one not named yet.
                if mail.kind == "news" {
                    let id = mail.fromID
                    if named[id] == nil, let s = HerStarted(news: texts(content)), s.sessionID == id { named[id] = s }
                    if named[id] != nil, !news.contains(id) { news.append(id) }
                }
            } else {
                out.append(HerItem(key: id, ts: ts, kind: ownerKind(content, queued: false), replies: ownerReplies(content)))
                source = nil
                news = []
            }
        case .assistant(_, let calls, let ts, let duration, _):
            // Sent when the reply that called send_to_user ended.
            for c in calls {
                let target = herCallTarget(c.name, c.args)
                if c.name == sendToUser {
                    if let kind = delivered(c, state(c.id, open: v.live != nil && i == lastReply), results[c.id]) {
                        out.append(HerItem(key: c.id, ts: ts + duration, kind: kind, source: source))
                        // What she tells the owner of news: the card of its session under it.
                        for id in news { card(id, at: ts + duration) }
                    }
                } else if c.name == manageRoutine, let r = results[c.id], !r.isError, let change = HerRoutineChange(details: r.details) {
                    out.append(HerItem(key: "routine:\(c.id)", ts: ts + duration, kind: .routine(change)))
                } else if target.name == sessionStart, let r = results[c.id], !r.isError, let started = HerStarted(result: r) {
                    // A session she started: a call that was refused, failed or never ran started none.
                    named[started.sessionID] = started
                    card(started.sessionID, at: ts + duration)
                } else if sessionAsks.contains(target.name), let r = results[c.id], !r.isError, let id = target.args["session_id"].string {
                    // More asked of a session: its card comes down here. The result is read only to name one not named yet.
                    if named[id] == nil, let s = HerStarted(result: r), s.sessionID == id { named[id] = s }
                    card(id, at: ts + duration)
                } else if target.name == workSummary, let r = results[c.id], !r.isError, let work = HerWork(details: r.details) {
                    out.append(HerItem(key: c.id, ts: ts + duration, kind: .work(work)))
                }
            }
        case .taskEnd(let outcome, let error, let ts, _):
            if outcome == "failed", let error { out.append(HerItem(key: "end:\(i)", ts: ts, kind: .failure(error, last: false))) }
            source = nil
            news = []
        default:
            break
        }
    }
    if v.live == nil, v.failure != nil, let i = out.lastIndex(where: { if case .failure = $0.kind { return true } else { return false } }),
       case .failure(let f, _) = out[i].kind {
        out[i].kind = .failure(f, last: true)
    }
    // One that joined the conversation keeps its id there.
    for q in v.queued where !out.contains(where: { $0.key == q.id }) { out.append(HerItem(key: q.id, ts: q.ts, kind: ownerKind(q.content, queued: true), replies: ownerReplies(q.content))) }
    if !gone.isEmpty { out = out.indices.filter { !gone.contains($0) }.map { out[$0] } }
    // In the order things were sent; the same time keeps the history's order.
    var sorted = out.enumerated().sorted { $0.element.ts != $1.element.ts ? $0.element.ts < $1.element.ts : $0.offset < $1.offset }.map(\.element)
    // The latest question can be answered until the owner says anything.
    for i in sorted.indices.reversed() {
        if case .user = sorted[i].kind { break }
        if case .question(let text, let options, _) = sorted[i].kind {
            sorted[i].kind = .question(text: text, options: options, open: true)
            break
        }
    }
    return sorted
}

/// What a send_to_user call sent the owner. Words and questions show from the call's start (failed, refused and
/// cancelled ones did not reach them); files and cards once her let them through.
func delivered(_ c: HerCall, _ state: CallState, _ result: HerResult?) -> HerItem.Kind? {
    guard state == .done || state == .live else { return nil }
    let text = c.args["text"].text
    // Without a type, what a call carries says what it is.
    let some = { (key: String) in !(c.args[key].array ?? []).isEmpty }
    switch c.args["type"].string ?? (some("files") ? "attachment" : some("options") ? "question" : "text") {
    case "card":
        let card = state == .done ? result?.details["card"] ?? .null : .null
        return card.isNull ? nil : .card(card, text: text)
    case "attachment":
        let files = state == .done ? filesOf(result) : []
        return files.isEmpty ? nil : .attachment(files: files, text: text)
    case "question":
        let options = (c.args["options"].array ?? []).compactMap { $0["label"].string?.trimmingCharacters(in: .whitespaces) }
        return text.map { .question(text: $0, options: options, open: false) }
    default:
        return text.map { .her($0) }
    }
}

/// The files of a message of files, from its result's details.
private func filesOf(_ r: HerResult?) -> [HerFile] {
    (r?.details["files"].array ?? []).compactMap { f in
        f["path"].string.map {
            HerFile(path: $0, name: baseName($0), size: f["size"].int ?? 0, image: f["image"].bool == true, snapshot: f["snapshot"].string.flatMap { $0.isEmpty ? nil : $0 },
                    sha256: f["sha256"].string.flatMap { $0.isEmpty ? nil : $0 })
        }
    }
}

/// The owner's message: its words, pictures and the files it names, either way they name them. What it replies to
/// is no part of its words (ownerReply).
func ownerKind(_ content: [HerUserContent], queued: Bool) -> HerItem.Kind {
    var words: [String] = [], files: [String] = [], images: [HerImage] = []
    for c in content {
        switch c {
        case .text(let t):
            if let paths = attachedPaths(t) { files += paths } else if herReply(t) == nil { words.append(t) }
        case .image(let mime, let data):
            images.append(HerImage(mime: mime, data: data))
        }
    }
    var text = words.joined(separator: "\n")
    if files.isEmpty { (text, files) = splitAttached(text) }
    return .user(text: text, images: images, files: files, queued: queued)
}

/// What the owner's message replies to or marks, in order, when it says so.
func ownerReplies(_ content: [HerUserContent]) -> [HerReply] {
    content.compactMap { if case .text(let t) = $0 { herReply(t) } else { nil } }
}

/// What a message replies to or marks: an earlier message of the conversation, or a part of one (docs/her-reply.md,
/// docs/message-select-reply.md §5.4).
public struct HerReply: Equatable, Sendable {
    /// The quoted message's row key: the owner's message's id, or the id of her send_to_user call.
    public var ref: String
    /// The quoted message is the owner's own.
    public var own: Bool
    public var text: String
    /// Text is a part of the message.
    public var partial: Bool
    /// What the owner wrote about the words; may be empty.
    public var note: String
    /// Added with 标记 (true) or with Reply.
    public var mark: Bool

    public init(ref: String, own: Bool, text: String, partial: Bool, note: String = "", mark: Bool = false) {
        self.ref = ref
        self.own = own
        self.text = text
        self.partial = partial
        self.note = note
        self.mark = mark
    }
}

/// The reply a text block tells her of, as the core writes it after the owner's words (its replyBlock, §4.1): the
/// conversation shows it as a quote. Nil for any other text; both run the cases in internal/owner/testdata/her_reply.json.
public func herReply(_ block: String) -> HerReply? {
    var lines = block.components(separatedBy: "\n")
    guard lines.count >= 4, lines.removeLast() == "</resource>" else { return nil }
    let open = lines.removeFirst(), head = lines.removeFirst()
    let before = "<resource uri=\"her-reply:", after = "\">"
    guard open.hasPrefix(before), open.hasSuffix(after), open.count > before.count + after.count else { return nil }
    let ref = String(open.dropFirst(before.count).dropLast(after.count))
    let named = ref.utf8.allSatisfy { c in
        (c >= 0x30 && c <= 0x39) || (c >= 0x41 && c <= 0x5a) || (c >= 0x61 && c <= 0x7a) || c == 0x5f || c == 0x3a || c == 0x2e || c == 0x2d
    }
    guard named, ref.utf8.count <= 128 else { return nil }
    // "Replying to …" for a reply, "A note on …" for a mark (docs/message-select-reply.md §5.4).
    let mark = head.hasPrefix("A note on ")
    let said = { (whose: String, how: String) in "\(mark ? "A note on" : "Replying to") this earlier message of \(whose), quoted in \(how):" }
    let own = head == said("mine", "part") || head == said("mine", "full")
    let partial = head == said("yours", "part") || head == said("mine", "part")
    guard own || partial || head == said("yours", "full") else { return nil }
    // The quoted lines, then what the owner wrote about them, if anything: the rest of the block.
    let quoted = lines.prefix { $0 == ">" || $0.hasPrefix("> ") }
    let rest = lines.dropFirst(quoted.count)
    guard !quoted.isEmpty else { return nil }
    var note = ""
    if let first = rest.first {
        guard first.hasPrefix("My note: ") else { return nil }
        note = ([String(first.dropFirst("My note: ".count))] + rest.dropFirst()).joined(separator: "\n")
        guard !note.isEmpty else { return nil }
    }
    return HerReply(ref: ref, own: own, text: quoted.map { String($0.dropFirst(2)) }.joined(separator: "\n"), partial: partial, note: note, mark: mark)
}

/// How much of a message a reply quotes, in characters (the core cuts at the same length).
private let replyMax = 2000

/// The reply to the message `ref`: the words `selected` in it, or all of `whole`.
public func herQuote(ref: String, own: Bool, whole: String, selected: String? = nil) -> HerReply {
    let full = whole.trimmingCharacters(in: .whitespacesAndNewlines)
    var text = (selected ?? full).trimmingCharacters(in: .whitespacesAndNewlines)
    var partial = text != full
    if text.unicodeScalars.count > replyMax {
        text = String(String.UnicodeScalarView(text.unicodeScalars.prefix(replyMax))).trimmingCharacters(in: .whitespacesAndNewlines) + "…"
        partial = true
    }
    return HerReply(ref: ref, own: own, text: text, partial: partial)
}

/// A message's Markdown as plain words: the marks of emphasis, code and links gone, its lines and list marks as
/// written. What a quote's card shows of a whole message, and what Select Text offers to select from.
public func herPlainText(_ markdown: String) -> String {
    let options = AttributedString.MarkdownParsingOptions(interpretedSyntax: .inlineOnlyPreservingWhitespace)
    return (try? AttributedString(markdown: markdown, options: options)).map { String($0.characters) } ?? markdown
}

func texts(_ content: [HerUserContent]) -> String {
    content.compactMap { if case .text(let t) = $0 { return t } else { return nil } }.joined(separator: "\n")
}

/// A refusal's result: her answers a denied call with an error result.
func deniedText(_ text: String) -> Bool {
    text.range(of: #"^(denied|rejected) by (the )?user"#, options: [.regularExpression, .caseInsensitive]) != nil
}

/// A message's own words: the mail's text without its agent_message or sent_to_user wrapper.
func messageBody(_ text: String) -> String {
    let t = text.trimmingCharacters(in: .whitespacesAndNewlines)
    for tag in ["agent_message", "sent_to_user"] where t.hasPrefix("<\(tag)") && t.hasSuffix("</\(tag)>") {
        guard let open = t.firstIndex(of: ">") else { break }
        let inner = t[t.index(after: open)..<t.index(t.endIndex, offsetBy: -(tag.count + 3))]
        return inner.trimmingCharacters(in: .whitespacesAndNewlines)
    }
    return t
}

/// A path's last part, a Mac's or a PC's.
public func baseName(_ path: String) -> String {
    path.split(whereSeparator: { $0 == "/" || $0 == "\\" }).last.map(String.init) ?? path
}

// MARK: What a message names

private let attached = "Attached files:\n"
private let attachedWithWorkbooks = "Attached files. For XLSX and XLSM workbooks, use the deferred doc tools (doc_open, then doc_read) instead of unpacking them or parsing them with shell/Python:\n"

private func attachedPaths(_ text: String) -> [String]? {
    for prefix in [attachedWithWorkbooks, attached] where text.hasPrefix(prefix) {
        return text.dropFirst(prefix.count).split(separator: "\n").map(String.init)
    }
    return nil
}

/// A message hermeshd delivered with files (HerSend) names them after its words, "Attached files:" and a
/// line "- <path>" for each: its words, and the files' paths on the machine.
public func splitAttached(_ text: String) -> (text: String, files: [String]) {
    let mark = "Attached files:\n- "
    guard let r = text.range(of: mark), r.lowerBound == text.startIndex || text[..<r.lowerBound].hasSuffix("\n\n") else { return (text, []) }
    let words = String(text[..<r.lowerBound]).trimmingCharacters(in: .whitespacesAndNewlines)
    let files = text[r.lowerBound...].dropFirst("Attached files:".count).components(separatedBy: "\n- ").dropFirst().filter { !$0.isEmpty }
    return (words, Array(files))
}

// MARK: The task under way

/// What waits for the owner: Her's own question or, while she may be idle, a sub-agent's (her asks them one at a
/// time), and how many wait in all.
public func herPendingApproval(_ v: HerSession) -> (approval: HerApproval, agent: HerAgent?, waiting: Int)? {
    if let live = v.live, let a = live.approvals.first { return (a, nil, live.approvals.count) }
    for agent in v.agents where agent.status == "running" {
        if let live = agent.view.live, let a = live.approvals.first { return (a, agent, live.approvals.count) }
    }
    return nil
}

/// Her is at work: a task runs that waits for no approval, or sub-agents work.
public func herBusy(_ v: HerSession) -> Bool {
    (v.live.map { $0.approvals.isEmpty } ?? false) || v.agents.contains { $0.status == "running" }
}

/// Who the busy bubble names (her-client's busyBubble, docs/her-team.md §15.6): Her, while she answers, and her
/// sub-agents at work that wait for nobody, the one that started last first. Only who, never what they are doing.
public struct HerBusyBubble: Equatable, Sendable {
    public struct Agent: Equatable, Sendable {
        /// Its id, to open its record.
        public var id: String
        /// What it is called, as an approval names it.
        public var name: String
    }
    public var her: Bool
    public var agents: [Agent]
}

/// What Her's name tag says in place of her name while she answers (never while waiting for approval).
public enum HerStatus: Equatable, Sendable {
    case typing
    case compacting
    case retrying
}

/// Her's own capsule status (her-client's herStatus): nil while idle or waiting for approval.
public func herStatus(_ v: HerSession, now: Double = Date.now.timeIntervalSince1970 * 1000) -> HerStatus? {
    guard let live = v.live, live.approvals.isEmpty else { return nil }
    if let retryAt = live.retryAt, now - retryAt > 10_000 { return .retrying }
    if live.compacting != nil { return .compacting }
    return .typing
}

/// Nil when nothing is at work, and while Her waits for the owner: an approval in the composer's place says so.
public func herBusyBubble(_ v: HerSession) -> HerBusyBubble? {
    if let live = v.live, !live.approvals.isEmpty { return nil }
    let agents = v.agents.filter { $0.status == "running" && ($0.view.live?.approvals.isEmpty ?? true) }
        .sorted { $0.since > $1.since }
        .map { HerBusyBubble.Agent(id: $0.id, name: $0.description.isEmpty ? $0.name : $0.description) }
    return v.live != nil || !agents.isEmpty ? HerBusyBubble(her: v.live != nil, agents: agents) : nil
}

/// The op that answers an approval: Her's own, or a sub-agent's.
public func herApprovalOp(_ a: HerApproval, agent: HerAgent?, decision: JSON) -> JSON {
    if let agent { return ["type": "agent_approval", "agent": .string(agent.id), "call_id": .string(a.callID), "decision": decision] }
    return ["type": "approval", "call_id": .string(a.callID), "decision": decision]
}

/// The tool a call runs: itself, or the one call_tool names, with that tool's arguments.
public func herCallTarget(_ name: String, _ args: JSON) -> (name: String, args: JSON) {
    if name == "call_tool", let target = args["name"].string { return (target, args["arguments"]) }
    return (name, args)
}

/// What a call does, when her has not said (tool_started): from her built-in tools' names.
public func herToolCategory(_ name: String) -> String {
    switch name {
    case "bash": "execute"
    case "read": "read"
    case "write", "edit": "edit"
    case "grep", "find", "ls", "web_search": "search"
    default: "other"
    }
}

/// What a call acted on, without its tool's name in front: "read src/main.rs" is "src/main.rs" (the verb says it reads).
public func herToolObject(name: String, title: String, category: String) -> String {
    if category == "execute" { return title }
    guard let space = title.firstIndex(of: " ") else { return title }
    let first = String(title[..<space])
    let words: Set = ["read", "write", "edit", "grep", "find", "ls", "fetch", "search", "open"]
    return first == name || words.contains(first) ? title[space...].trimmingCharacters(in: .whitespaces) : title
}

/// The project a `mesh <machine>/<project>` rule remembers (docs/her-mesh.md §5): the choice names it, not the raw rule.
public func herMeshProject(_ rule: [String]?) -> String? {
    guard let rule, rule.count == 2, rule[0] == "mesh" else { return nil }
    return rule[1]
}

/// A summary of several lines ("Start Codex in homemini/hermesh", then the prompt): its first line is the
/// question, the rest shows under it. Nil for a summary of one line.
public func herSummaryParts(_ summary: String) -> (title: String, body: String)? {
    guard let cut = summary.firstIndex(of: "\n") else { return nil }
    let title = summary[..<cut].trimmingCharacters(in: .whitespaces)
    let body = String(summary[cut...].drop { $0 == "\n" }).replacingOccurrences(of: "\\s+$", with: "", options: .regularExpression)
    return title.isEmpty || body.isEmpty ? nil : (title, body)
}

/// What an approval shows of the call it asks about: the command, the change as removed and added lines,
/// what it writes, or the arguments. Long ones are cut at `max` lines, with how many more there were.
public enum HerApprovalPreview: Equatable, Sendable {
    case command(String)
    case diff([(sign: Character, text: String)], more: Int)
    case content([String], more: Int)
    case args(String)

    public static func == (a: Self, b: Self) -> Bool {
        switch (a, b) {
        case (.command(let x), .command(let y)), (.args(let x), .args(let y)): x == y
        case (.diff(let x, let m), .diff(let y, let n)): m == n && x.map { "\($0.sign)\($0.text)" } == y.map { "\($0.sign)\($0.text)" }
        case (.content(let x, let m), .content(let y, let n)): x == y && m == n
        default: false
        }
    }
}

public func herApprovalPreview(_ a: HerApproval, max: Int = 12) -> HerApprovalPreview {
    let (name, args) = herCallTarget(a.name, a.args)
    // A text's lines; the newline that ends its last line starts no line of its own.
    func lines(_ s: String) -> [String] { (s.hasSuffix("\n") ? String(s.dropLast()) : s).components(separatedBy: "\n") }
    if name == "bash" { return .command(args["command"].string ?? a.summary) }
    if name == "edit", let edits = args["edits"].array {
        var all: [(sign: Character, text: String)] = []
        for e in edits {
            all += lines(e["old_text"].string ?? "").map { (sign: "-", text: $0) }
            all += lines(e["new_text"].string ?? "").map { (sign: "+", text: $0) }
        }
        return .diff(Array(all.prefix(max)), more: Swift.max(0, all.count - max))
    }
    if let text = (name == "write" ? args["content"] : name == "browser_eval" ? args["expression"] : .null).string {
        let all = lines(text)
        return .content(Array(all.prefix(max)), more: Swift.max(0, all.count - max))
    }
    return .args(a.summary.isEmpty ? String(decoding: args.data(), as: UTF8.self) : a.summary)
}
