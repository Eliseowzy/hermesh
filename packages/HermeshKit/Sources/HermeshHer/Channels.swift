import Foundation

// Her's chat channels as the app sees them (docs/her-channels.md §4.6, §6.8), as the Mac's channels.ts does: hermeshd
// answers the channels/* calls on her environment's connection; nothing is pushed, so a page open on them reads again
// every two seconds.

/// A chat channel her can be on.
public enum HerChannelKind: String, Sendable, CaseIterable {
    case feishu, lark, telegram, weixin
}

/// An account on a channel: a Feishu or Lark app, or a Telegram bot (channels/list).
public struct HerChannelAccount: Equatable, Identifiable, Sendable {
    public var id: String
    public var kind: HerChannelKind
    /// The bot's name on its channel.
    public var name: String
    /// The owner, once claimed: their id and name on the channel.
    public var ownerName: String
    /// "connecting", "connected", "reconnecting", "unauthorized" or "failed".
    public var state: String
    public var reason: String?
    public var places: Int
    public var claimed: Bool
    /// What the owner has to do for the account to work: "claim", "unauthorized" or "failed".
    public var problem: String?
    /// Telegram: the bot hears only commands in groups.
    public var groupPrivacy: Bool
    /// Telegram's @handle, without the @.
    public var username: String?

    public init?(_ j: JSON) {
        guard let id = j["id"].string, let kind = HerChannelKind(rawValue: j["kind"].string ?? "") else { return nil }
        self.id = id
        self.kind = kind
        name = j["name"].string ?? ""
        ownerName = j["owner"]["name"].string ?? ""
        state = j["status"]["state"].string ?? "connecting"
        reason = j["status"]["reason"].text
        places = j["places"].int ?? 0
        claimed = j["claimed"].bool ?? false
        problem = j["problem"].text
        groupPrivacy = j["group_privacy"].bool ?? false
        username = j["username"].text
    }

    /// The account's state, and whether the owner has something to do.
    public var look: HerChannelState {
        if problem == "claim" { return .claim }
        if problem == "unauthorized" || state == "unauthorized" { return .unauthorized }
        if problem == "failed" || state == "failed" { return .failed(reason) }
        return state == "connected" ? .connected : .connecting
    }
}

/// An account's state in a few words.
public enum HerChannelState: Equatable, Sendable {
    /// Connected, waiting for the owner to send the claim code.
    case claim
    /// The channel no longer takes the token or the secret.
    case unauthorized
    /// It does not work, and why when the channel said.
    case failed(String?)
    case connected
    case connecting

    /// Whether the owner has something to do.
    public var warns: Bool {
        switch self {
        case .claim, .unauthorized, .failed: true
        case .connected, .connecting: false
        }
    }
}

/// One who asked Her in a place.
public struct HerChannelAsker: Equatable, Identifiable, Sendable {
    public var id: String
    public var name: String
    public var blocked: Bool
    public var owner: Bool
    public var last: Date?

    init?(_ j: JSON) {
        guard let id = j["id"].string else { return nil }
        self.id = id
        name = j["name"].string ?? id
        blocked = j["blocked"].bool ?? false
        owner = j["owner"].bool ?? false
        last = herDate(j["last"])
    }
}

/// A place Her is in on an account: a group, or a direct chat (channels/places).
public struct HerChannelPlace: Equatable, Identifiable, Sendable {
    /// The place's key in her's calls.
    public var id: String
    public var name: String
    public var group: Bool
    /// The owner's direct chat: Her's main conversation.
    public var main: Bool
    /// The place's conversation, once someone asked there.
    public var conversation: String?
    public var paused: Bool
    /// Her is no longer in the group.
    public var gone: Bool
    public var askers: [HerChannelAsker]
    public var updated: Date?

    public init?(_ j: JSON) {
        guard let key = j["key"].string else { return nil }
        id = key
        name = j["place"]["name"].string ?? ""
        group = j["place"]["kind"].string == "group"
        main = j["main"].bool ?? false
        conversation = j["conv"].text
        paused = j["paused"].bool ?? false
        gone = j["gone"].bool ?? false
        askers = (j["askers"].array ?? []).compactMap(HerChannelAsker.init)
        updated = herDate(j["updated"])
    }

    /// Who asked, the owner aside: the people the owner may block.
    public var others: [HerChannelAsker] { askers.filter { !$0.owner } }
}

/// What a Feishu or Lark app made by hand needs, as a scan sets it up.
public struct HerChannelManual: Equatable, Sendable {
    /// The permissions, as the developer console's import takes them.
    public var scopes: String
    /// The events and callbacks to subscribe to, one a line.
    public var events: String

    init?(_ j: JSON) {
        guard j.object != nil else { return nil }
        scopes = j["scopes"].prettyObjectString
        events = ((j["events"].array ?? []) + (j["callbacks"].array ?? [])).compactMap(\.string).joined(separator: "\n")
    }
}

/// The channels: the accounts, the kinds her environment can add, and what one made by hand needs.
public struct HerChannels: Equatable, Sendable {
    public var accounts: [HerChannelAccount]
    public var kinds: [HerChannelKind]
    public var manual: HerChannelManual?

    public init(_ j: JSON) {
        accounts = (j["accounts"].array ?? []).compactMap(HerChannelAccount.init)
        kinds = (j["kinds"].array ?? []).compactMap { $0.string.flatMap(HerChannelKind.init(rawValue:)) }
        manual = HerChannelManual(j["manual"])
    }

    /// What the Channels card says: how many need the owner, none yet, or how many are in.
    public var card: HerChannelsCard {
        let problems = accounts.filter { $0.problem != nil }.count
        if problems > 0 { return .attention(problems) }
        return accounts.isEmpty ? .empty : .on(accounts.count)
    }
}

public enum HerChannelsCard: Equatable, Sendable {
    case attention(Int)
    case empty
    case on(Int)
}

/// A Feishu or Lark app being made by a scan, or a WeChat bot signed in by one (channels/registration).
public struct HerRegistration: Equatable, Sendable {
    /// "waiting", "connected", "expired", "denied" or "failed"; WeChat's also "scanned" (confirm on the phone),
    /// "need_code" and "bad_code" (type the digits the phone shows), and "blocked" (too many wrong digits).
    public var state: String
    /// What WeChat's code says now: it changes when an unscanned one is refreshed.
    public var url: String?
    public var accountID: String?
    public var error: String?

    public init(_ j: JSON) {
        state = j["state"].string ?? "waiting"
        url = j["url"].text
        accountID = j["account_id"].text
        error = j["error"].text
    }
}

/// An account just connected by token or by hand, and the code its owner sends it.
public struct HerChannelConnected: Equatable, Sendable {
    public var accountID: String
    public var name: String
    public var code: String

    init(_ j: JSON) {
        accountID = j["account_id"].string ?? ""
        name = j["name"].string ?? ""
        code = j["code"].string ?? ""
    }
}

/// The channels/* calls, on the environment's connection.
public struct HerChannelCalls: Sendable {
    public var call: @Sendable (_ method: String, _ params: JSON) async throws -> JSON

    public init(call: @escaping @Sendable (_ method: String, _ params: JSON) async throws -> JSON) { self.call = call }

    public func list() async throws -> HerChannels { HerChannels(try await call("channels/list", [:])) }
    public func places(_ account: String) async throws -> [HerChannelPlace] {
        (try await call("channels/places", ["account_id": .string(account)])["places"].array ?? []).compactMap(HerChannelPlace.init)
    }
    public func setPaused(_ account: String, place: String, _ on: Bool) async throws {
        _ = try await call("channels/set_paused", ["account_id": .string(account), "place": .string(place), "on": .bool(on)])
    }
    public func setBlocked(_ account: String, person: String, _ on: Bool) async throws {
        _ = try await call("channels/set_blocked", ["account_id": .string(account), "person": .string(person), "on": .bool(on)])
    }
    public func clear(_ account: String, place: String) async throws {
        _ = try await call("channels/clear", ["account_id": .string(account), "place": .string(place)])
    }
    public func claimCode(_ account: String) async throws -> String {
        try await call("channels/claim_code", ["account_id": .string(account)])["code"].string ?? ""
    }
    public func remove(_ account: String) async throws { _ = try await call("channels/remove", ["account_id": .string(account)]) }
    public func connectTelegram(token: String) async throws -> HerChannelConnected {
        HerChannelConnected(try await call("channels/connect", ["kind": "telegram", "token": .string(token)]))
    }
    public func connect(_ kind: HerChannelKind, appID: String, secret: String) async throws -> HerChannelConnected {
        HerChannelConnected(try await call("channels/connect", ["kind": .string(kind.rawValue), "app_id": .string(appID), "app_secret": .string(secret)]))
    }
    /// Starts making an app by a scan: its id and the address the QR code holds.
    public func register(_ kind: HerChannelKind) async throws -> (id: String, url: String) {
        let j = try await call("channels/register", ["kind": .string(kind.rawValue)])
        return (j["id"].string ?? "", j["url"].string ?? "")
    }
    public func registration(_ id: String) async throws -> HerRegistration { HerRegistration(try await call("channels/registration", ["id": .string(id)])) }
    public func cancelRegistration(_ id: String) async throws { _ = try await call("channels/register_cancel", ["id": .string(id)]) }
    /// The digits WeChat shows on the phone, for a WeChat sign-in that asks for them.
    public func registrationCode(_ id: String, code: String) async throws {
        _ = try await call("channels/register_code", ["id": .string(id), "code": .string(code)])
    }
}

/// A message a channel brought, apart: where and from whom, what was said, and the group's talk before it.
public struct HerChannelMessage: Equatable, Sendable {
    public var place: String
    public var from: String
    public var number: String
    public var text: String
    public var background: String
}

/// The parts of a message a channel brought; nil for the owner's own words in the app.
public func herChannelMessage(_ text: String) -> HerChannelMessage? {
    // The first line (docs/her-channels.md §6.3), then the words, then the group's talk before them.
    let header = #/^\[([^\]\n]+?) ?· 来自 ([^\]\n]+) · 消息号 (m\d+)\]$/#
    let talk = #/\n*<background>\n?([\s\S]*?)<\/background>\s*$/#
    let nl = text.firstIndex(of: "\n")
    let first = nl.map { String(text[..<$0]) } ?? text
    guard let m = try? header.wholeMatch(in: first) else { return nil }
    var rest = nl.map { String(text[text.index(after: $0)...]) } ?? ""
    var background = ""
    if let b = try? talk.firstMatch(in: rest) {
        background = String(b.1).trimmingCharacters(in: .whitespacesAndNewlines)
        rest = String(rest[..<b.range.lowerBound])
    }
    while rest.last?.isWhitespace == true { rest.removeLast() }
    return HerChannelMessage(place: String(m.1), from: String(m.2), number: String(m.3), text: rest, background: background)
}
