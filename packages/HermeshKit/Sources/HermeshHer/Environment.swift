import Foundation
import HermeshProto

// Her's environments as the iPhone shows them (docs/her-server.md §9): the
// machines Her is on for, each as its Machine.her last said, the machines
// the first run offers, and what an environment's connection follows: its
// assistants (bots/subscribe, bots/changed) and models (models/list). Her is
// the environment's default assistant; others her may hold are left alone.

public typealias HerMachine = Hermesh_Local_V1_Machine

/// Whether the owner's devices can call `method` of her's protocol on this machine
/// (docs/version-skew.md §6.1): nil while unknown (her not running there, or a machine too old to
/// list its methods), which callers take as yes.
public func herAnswers(_ her: Hermesh_Machine_V1_HerStatus, _ method: String) -> Bool? {
    her.methods.isEmpty ? nil : her.methods.contains(method)
}

/// An assistant as bots/subscribe lists it (her's BotSummary).
public struct HerBot: Equatable, Sendable {
    public var id: String
    public var name: String
    /// The assistant every environment has: Her.
    public var isDefault: Bool
    /// Messages and approvals since the owner last looked (bots/read).
    public var unread: Int
    public var muted: Bool
    /// Its conversation, once there is one: a cleared conversation is a new one.
    public var sessionID: String?
    /// It is answering: its conversation runs a task.
    public var typing: Bool
    /// Its routines, oldest first.
    public var routines: [HerRoutine]
    /// Why routines cannot be used now; `routines` is then empty.
    public var routinesError: String?
    /// The files it sent that the owner has not seen in their list (docs/her-deliverables.md §4.2), and the latest
    /// send there: the list changed when it moves.
    public var newDeliveries: Int
    public var deliveriesLatest: Int

    public init?(_ j: JSON) {
        guard let id = j["id"].string else { return nil }
        self.id = id
        name = j["name"].string ?? ""
        isDefault = j["default"].bool ?? false
        unread = j["unread"].int ?? 0
        muted = j["muted"].bool ?? false
        sessionID = j["session_id"].string
        typing = j["typing"].bool ?? false
        routines = (j["routines"].array ?? []).compactMap(HerRoutine.init)
        routinesError = j["routines_error"].text
        newDeliveries = j["new_deliveries"].int ?? 0
        deliveriesLatest = j["deliveries_latest"].int ?? 0
    }
}

/// The list with bots/changed applied: each bot replaces its earlier row or joins; deleted ones leave.
public func mergeBots(_ list: [HerBot], _ changed: JSON) -> [HerBot] {
    let deleted = Set((changed["deleted"].array ?? []).compactMap(\.string))
    let new = (changed["bots"].array ?? []).compactMap(HerBot.init)
    let ids = Set(new.map(\.id))
    return list.filter { !deleted.contains($0.id) && !ids.contains($0.id) } + new.filter { !deleted.contains($0.id) }
}

/// A model of the environment's (models/list).
public struct HerModel: Equatable, Sendable {
    /// provider/model-id
    public var id: String
    public var name: String
    public var provider: String
    /// Its provider's credentials work.
    public var available: Bool
    /// In the model menu.
    public var shown: Bool
    /// The provider's own thinking levels it offers ("off" when thinking can be switched off); "default" is always
    /// possible and not listed. Empty: no control.
    public var thinkingLevels: [String] = []
    /// The level a conversation starts with on it.
    public var defaultThinking = "default"
}

/// A provider of models, with how it is signed in to.
public struct HerProvider: Equatable, Sendable {
    public var id: String
    public var name: String
    public var names: [String: String]
    /// "api_key", "connection", "command" or "none".
    public var auth: String
    /// A Token Plan: a model plan the owner subscribes to, with a key of its own.
    public var plan: Bool
    /// A Token Plan's page for its key.
    public var keyPage: URL?

    /// Its name in the app's language (zh-Hans takes `zh`), else its own.
    public func name(language: String) -> String {
        names[language] ?? names[String(language.prefix { $0 != "-" })] ?? name
    }
}

/// What models/list says: the models and the providers.
public struct HerModels: Equatable, Sendable {
    public var models: [HerModel]
    public var providers: [HerProvider]
    public var defaultModel: String?

    public static let none = HerModels(models: [], providers: [])

    public init(models: [HerModel], providers: [HerProvider], defaultModel: String? = nil) {
        self.models = models
        self.providers = providers
        self.defaultModel = defaultModel
    }

    public init(_ j: JSON) {
        defaultModel = j["defaults"]["model"].string
        models = (j["models"].array ?? []).compactMap { m in
            m["id"].string.map { HerModel(id: $0, name: m["name"].string ?? $0, provider: m["provider"].string ?? "", available: m["available"].bool ?? false, shown: m["shown"].bool ?? false,
                                          thinkingLevels: (m["thinking_levels"].array ?? []).compactMap(\.string), defaultThinking: m["default_thinking"].string ?? "default") }
        }
        providers = (j["providers"].array ?? []).compactMap { p in
            p["id"].string.map {
                HerProvider(id: $0, name: p["name"].string ?? $0, names: (p["names"].object ?? [:]).compactMapValues(\.string),
                            auth: p["auth"].string ?? "", plan: !p["plan"].isNull, keyPage: p["plan"]["key_url"].string.flatMap(URL.init(string:)))
            }
        }
    }

    /// The models a menu offers: those the environment can use, and first the current one when it is not.
    public func menu(current: String?) -> [HerModel] {
        let list = models.filter { $0.available && $0.shown }
        guard let current, !list.contains(where: { $0.id == current }) else { return list }
        return [models.first { $0.id == current } ?? HerModel(id: current, name: herModelName(current), provider: "", available: false, shown: false)] + list
    }

    /// A model as people read it: its name, else its id without the provider.
    public func title(_ ref: String) -> String { models.first { $0.id == ref }?.name ?? herModelName(ref) }

    public func provider(_ id: String) -> HerProvider? { providers.first { $0.id == id } }

    /// The thinking levels a model offers besides "default" (the Mac's thinking menu); none: no control.
    public func thinkingLevels(_ ref: String) -> [String] { models.first { $0.id == ref }?.thinkingLevels ?? [] }

    /// The thinking level that goes with a model (the Mac's thinkingFor): `current` when the model offers it, else off
    /// when offered, else default.
    public func thinking(for ref: String, current: String) -> String {
        let m = models.first { $0.id == ref }
        if current != "default", m?.thinkingLevels.contains(current) == true { return current }
        return m?.thinkingLevels.contains("off") == true ? "off" : "default"
    }
}

/// A model's id without its provider ("deepseek/deepseek-chat": deepseek-chat).
public func herModelName(_ ref: String) -> String {
    ref.split(separator: "/", maxSplits: 1).last.map(String.init) ?? ref
}

// MARK: Environments

/// Reached now: a machine online (the iPhone is never one).
public func herReachable(_ m: HerMachine) -> Bool { m.local || m.online }

/// The environments: the machines Her is on for, by name.
public func herEnvironments(_ machines: [HerMachine]) -> [HerMachine] {
    machines.filter(\.her.enabled).sorted { $0.machineName.localizedStandardCompare($1.machineName) == .orderedAscending }
}

/// Her on without her grant (docs/her-mesh.md §3.4): her machine keeps a key for her (its software knows the
/// mesh), and the owner has not let her use the computers yet, or revoked it.
public func herLacksGrant(_ m: HerMachine) -> Bool { m.her.enabled && !m.her.mesh && !m.her.clientPublicKey.isEmpty }

/// The environment to show: the one remembered while it is one, else the first.
public func herPick(_ envs: [HerMachine], remembered: String?) -> HerMachine? {
    envs.first { $0.machineID == remembered } ?? envs.first
}

/// Unread messages and approvals over the environments (her counts them).
public func herUnread(_ machines: [HerMachine]) -> Int {
    machines.reduce(0) { $0 + ($1.her.enabled ? Int($1.her.unread) : 0) }
}

/// The other environments with something unread, the most first: the line above Her's box goes to the first
/// (docs/her-env-switch-demo.html).
public func herUnreadElsewhere(_ machines: [HerMachine], excluding currentID: String) -> [HerMachine] {
    machines.filter { $0.her.enabled && $0.machineID != currentID && $0.her.unread > 0 }.sorted { $0.her.unread > $1.her.unread }
}

/// The environment `step` places from `currentID` in `envs`, as the name tag's neighbours and the swipe go; none past
/// either end.
public func herNeighbor(_ envs: [HerMachine], of currentID: String, step: Int) -> HerMachine? {
    guard let i = envs.firstIndex(where: { $0.machineID == currentID }), envs.indices.contains(i + step) else { return nil }
    return envs[i + step]
}

/// Whether a sideways swipe of `dx` across a top `width` wide goes to the next environment when it ends: past 22% of
/// the width, and once past, until back under 16%, so it doesn't flicker at the line (as the Mac's swipeArmed).
public func herSwipeArmed(_ dx: Double, width: Double, armed: Bool) -> Bool {
    let share = abs(dx) / max(1, width)
    return armed ? share > 0.16 : share > 0.22
}

/// What an environment's Her is doing.
public enum HerEnvState: Equatable, Sendable {
    /// Offline, with when it was last seen.
    case offline(Date?)
    case starting
    case failed(String)
    /// Running, with no model connection that works.
    case noModel
    case ready
}

public func herState(_ m: HerMachine) -> HerEnvState {
    if !herReachable(m) { return .offline(m.hasLastSeen ? m.lastSeen.date : nil) }
    if !m.her.error.isEmpty { return .failed(m.her.error) }
    if !m.her.running { return .starting }
    return m.her.modelReady ? .ready : .noModel
}

/// A machine the first run offers, and why it can't be chosen when it can't.
public struct HerChoice: Equatable, Sendable {
    public enum Why: Equatable, Sendable {
        case windows, offline
        /// Its hermeshd is from before Her: it answers, and its status has no Her (docs/version-skew.md §6.7).
        case needsUpdate
        case unsupported(String)
    }

    public var machine: HerMachine
    public var why: Why?
}

/// Where Her can run (docs/her-server.md §9.2): the owner's machines Her is
/// not on for yet, those that can be chosen first. A machine whose Hermesh is
/// from before Her, or a PC's from before her ran on Windows ("windows"),
/// shows, not to be chosen until it is updated; a machine offline can't be
/// asked now. What a machine says of Her is in its status while it answers:
/// Machine.her is kept only once Her was on there.
public func herChoices(_ machines: [HerMachine]) -> [HerChoice] {
    machines.filter { !$0.her.enabled }.map { m -> HerChoice in
        if m.hasStatus && !m.status.hasHer { return HerChoice(machine: m, why: .needsUpdate) }
        let unsupported = m.hasStatus ? m.status.her.unsupported : m.her.unsupported
        if unsupported == "windows" { return HerChoice(machine: m, why: .windows) }
        if !unsupported.isEmpty { return HerChoice(machine: m, why: .unsupported(unsupported)) }
        return HerChoice(machine: m, why: herReachable(m) ? nil : .offline)
    }
    .sorted { a, b in
        (a.why == nil) != (b.why == nil) ? a.why == nil : a.machine.machineName.localizedStandardCompare(b.machine.machineName) == .orderedAscending
    }
}
