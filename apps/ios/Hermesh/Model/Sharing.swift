import Foundation
import HermeshKit
import HermeshProto
import HermeshSessions

// Sharing a session with another person to observe (docs/collaboration.md §3):
// what the session page, the menu, Needs You and Settings read from the
// owner's sharing state (LocalService.Watch's sharing, §4.6), and the calls
// that change it. The desktop app reads the same (apps/desktop/src/renderer/src/share/model.ts).

typealias Sharing = Hermesh_Local_V1_Sharing
typealias SharePerson = Hermesh_Local_V1_SharePerson
typealias SessionShare = Hermesh_Local_V1_Share
typealias ShareRequest = Hermesh_Local_V1_ShareRequest
typealias SharedSession = Hermesh_Local_V1_SharedSession
typealias SessionPresence = Hermesh_Local_V1_SessionPresence
typealias EmailInvite = Hermesh_Local_V1_EmailInvite
typealias InviteForMe = Hermesh_Local_V1_InviteForMe

/// Someone a session's top bar shows: lit while they have it open (§3.4).
struct ShareFace: Identifiable, Equatable {
    let person: SharePerson
    let online: Bool
    var id: String { person.ownerID }
}

/// The roles a share gives, in the order menus list them (docs/collaboration-collaborator.md §3.1).
let shareRoles: [Hermesh_Identity_V1_ShareRole] = [.observer, .collaborator, .collaboratorDirect]

/// Whether a role writes in the session: each message waiting for the owner, or sent at once.
func collaborates(_ r: Hermesh_Identity_V1_ShareRole?) -> Bool { r == .collaborator || r == .collaboratorDirect }

/// A role's name; one this version doesn't know is read as observing.
func roleName(_ r: Hermesh_Identity_V1_ShareRole) -> String {
    switch r {
    case .collaborator: String(localized: "Collaborator · Reviewed")
    case .collaboratorDirect: String(localized: "Collaborator · Sends Directly")
    default: String(localized: "Observer")
    }
}

/// What a role lets the person do, under its name in menus.
func roleNote(_ r: Hermesh_Identity_V1_ShareRole) -> String {
    switch r {
    case .collaborator: String(localized: "Their messages are sent after you confirm them")
    case .collaboratorDirect: String(localized: "Their messages run at once")
    default: String(localized: "Can only view")
    }
}

/// A person's name as shown: their nickname, else the start of their owner id.
func personName(_ p: SharePerson?) -> String {
    guard let p else { return "" }
    return p.name.isEmpty ? String(p.ownerID.prefix(8)) : p.name
}

enum ShareLinks {
    /// Whether a link opened in the app is a share invite: hermesh://share?… or https://<console>/s#… (§4.9.4).
    /// The core reads it again (PreviewShareInvite) and says what is wrong with it.
    static func isInvite(_ url: URL) -> Bool {
        (url.scheme == "hermesh" && url.host == "share") || (url.scheme == "https" && url.path == "/s" && url.fragment?.isEmpty == false)
    }

    /// Whether s is one bare email address, as far as the app checks: the center checks it again.
    static func looksLikeEmail(_ s: String) -> Bool {
        s.trimmingCharacters(in: .whitespaces).range(of: #"^[^\s@<>,;"]+@[^\s@<>,;"]+\.[^\s@<>,;"]+$"#, options: .regularExpression) != nil
    }

    /// The language of an invite email: the center's names for the app's languages.
    static var mailLocale: String {
        let l = AppLocale.current
        if l.hasPrefix("zh") { return "zh" }
        return ["ja", "ko", "de"].first { l.hasPrefix($0) } ?? "en"
    }

    /// Days left until a time, at least one.
    static func daysLeft(_ until: Date?, now: Date = Date()) -> Int {
        guard let until else { return 7 }
        return max(1, Int((until.timeIntervalSince(now) / 86_400).rounded()))
    }

    /// What went wrong with an invite link, in the app's words where hermeshd's and the center's are English
    /// (internal/owner/shares.go, pkg/relay/shares.go).
    static func inviteError(_ error: Error) -> String {
        let e = error as? APIError
        let raw = e?.message ?? error.localizedDescription
        if e?.code == "not_found" { return String(localized: "This link was used by someone else, withdrawn, or has expired. Ask them for a new one.") }
        if raw.hasPrefix("this is your own link") {
            return String(localized: "This is your own invite link. Send it to the person you want to share with; they open it on their device.")
        }
        if raw.hasPrefix("this link is from another server") { return String(localized: "This link is from another server. Sign in to that server to open it.") }
        if raw == "not a share link" { return String(localized: "This isn’t a Hermesh invite link. Check that it was copied in full.") }
        return raw
    }

    /// What went wrong sending an invite by email, in the app's words where the center's are English.
    static func emailError(_ error: Error) -> String {
        switch (error as? APIError)?.code {
        case "resource_exhausted":
            String(localized: "You've sent too many email invites for now. Wait until people accept them or they expire, or try again tomorrow.")
        case "invalid_argument": String(localized: "Enter one email address.")
        case "unavailable": String(localized: "Invites by email are unavailable right now. Invite with a link instead.")
        case "permission_denied": String(localized: "Invites by email are turned off for your account. Invite with a link instead.")
        default: (error as? APIError)?.message ?? error.localizedDescription
        }
    }
}

extension AppModel {
    /// Whether this account can share at all: its relay lets it (a center of many owners).
    var canShare: Bool { sharing.available }

    /// Who this owner shares a session with.
    func shares(of sessionID: String) -> [SessionShare] { sharing.shares.filter { $0.sessionID == sessionID } }

    /// How many people this owner shares a session with.
    func sharedWithCount(_ sessionID: String) -> Int { Set(shares(of: sessionID).map(\.person.ownerID)).count }

    /// Requests to observe that this device can answer: only the device that made the link knows its session.
    var shareRequestsHere: [ShareRequest] { sharing.requests.filter(\.here) }

    func shareRequests(of sessionID: String) -> [ShareRequest] { shareRequestsHere.filter { $0.sessionID == sessionID } }

    /// Invites by email this device sent for a session that nobody took yet (§4.10): only it knows their session.
    func emailInvites(of sessionID: String) -> [EmailInvite] { sharing.emailInvites.filter { $0.here && $0.sessionID == sessionID } }

    /// The session another owner shares with this one, if it is one.
    func sharedSession(_ id: String) -> SharedSession? {
        id.isEmpty ? nil : sharing.sharedWithMe.first { $0.sessionID == id }
    }

    /// A person by their owner id, as this owner's sharing knows them (for their picture); else by the name a session recorded.
    func person(_ id: String, label: String) -> SharePerson {
        let known = sharing.shares.map(\.person) + sharing.sharedWithMe.map(\.sharer) + sharing.presence.flatMap { $0.viewers.map(\.person) }
        return known.first { $0.ownerID == id } ?? .with { $0.ownerID = id; $0.name = label }
    }

    func presence(of sessionID: String) -> SessionPresence? { sharing.presence.first { $0.sessionID == sessionID } }

    /// This account as the people it shares with see it.
    var me: SharePerson {
        var p = SharePerson()
        p.ownerID = status.ownerID
        p.name = sharing.accountName
        p.avatarURL = status.accountAvatarURL
        return p
    }

    /// The people a session's top bar shows, others than this owner: for its owner, who it is shared with; for
    /// someone it is shared with, its owner and the others.
    func faces(of sessionID: String) -> [ShareFace] {
        let p = presence(of: sessionID)
        if let shared = sharedSession(sessionID) {
            var out: [ShareFace] = []
            if shared.hasSharer { out.append(ShareFace(person: shared.sharer, online: p?.ownerOnline == true)) }
            for v in p?.viewers ?? [] where v.hasPerson && v.person.ownerID != status.ownerID {
                out.append(ShareFace(person: v.person, online: v.online))
            }
            return out
        }
        return shares(of: sessionID).filter(\.hasPerson).map { s in
            ShareFace(person: s.person, online: p?.viewers.first { $0.person.ownerID == s.person.ownerID }?.online == true)
        }
    }

    /// What this owner shares, by person, for Settings: each person with the sessions shared with them.
    var sharesByPerson: [(person: SharePerson, shares: [SessionShare])] {
        var order: [String] = []
        var by: [String: (person: SharePerson, shares: [SessionShare])] = [:]
        for s in sharing.shares where s.hasPerson {
            if by[s.person.ownerID] == nil {
                order.append(s.person.ownerID)
                by[s.person.ownerID] = (s.person, [])
            }
            by[s.person.ownerID]?.shares.append(s)
        }
        return order.compactMap { by[$0] }.sorted { personName($0.person).localizedCaseInsensitiveCompare(personName($1.person)) == .orderedAscending }
    }

    /// Closes a session's page wherever it is open.
    /// A share notice tapped (docs/collaboration.md §3.1): the share panel
    /// for an accepted invite this device made, the accept sheet for an
    /// email invite. Only the device that made an invite confirms it.
    func openShareNotice(offer: String) async {
        func known() -> Bool {
            sharing.requests.contains { $0.offerID == offer } || sharing.invitesForMe.contains { $0.offerID == offer }
        }
        for _ in 0 ..< 10 where !known() {
            try? await Task.sleep(for: .milliseconds(100))
        }
        drawerOpen = false
        if let r = sharing.requests.first(where: { $0.offerID == offer }) {
            if r.here {
                sheet = .share(r.sessionID)
            } else {
                sheet = nil
                show(String(localized: "Confirm it on the device where you made the invite."))
            }
        } else if let v = sharing.invitesForMe.first(where: { $0.offerID == offer }) {
            sheet = .acceptShare(v.link)
        }
    }

    func leaveSession(_ id: String) {
        path.removeAll { $0 == .session(id) }
        if case .session(let cur) = root, cur == id { root = .overview }
    }

    // MARK: Changing it

    func createShareInvite(machineID: String, sessionID: String, role: Hermesh_Identity_V1_ShareRole = .observer) async throws -> Hermesh_Local_V1_CreateShareInviteResponse {
        guard let api else { throw CancellationError() }
        var r = Hermesh_Local_V1_CreateShareInviteRequest()
        r.machineID = machineID
        r.sessionID = sessionID
        r.role = role
        return try await api.call("CreateShareInvite", r)
    }

    /// Signs the share (the signing sheet shows what it grants, then Face ID).
    func approveShare(_ request: ShareRequest) async throws {
        guard let api else { throw CancellationError() }
        var r = Hermesh_Local_V1_ApproveShareRequestRequest()
        r.offerID = request.offerID
        let _: Hermesh_Local_V1_ApproveShareRequestResponse = try await api.call("ApproveShareRequest", r, timeout: signingTimeout)
    }

    /// Declines a request, or withdraws an invite by email nobody took.
    func declineShare(offerID: String) async throws {
        guard let api else { throw CancellationError() }
        var r = Hermesh_Local_V1_DeclineShareRequestRequest()
        r.offerID = offerID
        let _: Hermesh_Local_V1_DeclineShareRequestResponse = try await api.call("DeclineShareRequest", r)
    }

    /// Signs the share again with another role (the signing sheet shows the change, then Face ID); applied: the machine
    /// took it at once, else it takes it when it is next online (docs/collaboration-collaborator.md §5).
    func changeShare(_ shareID: String, role: Hermesh_Identity_V1_ShareRole) async throws -> Bool {
        guard let api else { throw CancellationError() }
        var r = Hermesh_Local_V1_ChangeShareRequest()
        r.shareID = shareID
        r.role = role
        let res: Hermesh_Local_V1_ChangeShareResponse = try await api.call("ChangeShare", r, timeout: signingTimeout)
        return res.applied
    }

    /// The agents and models a session shared with this owner as a collaborator may use, as a model menu lists them.
    func sessionModels(_ sessionID: String) async throws -> [Hermesh_Session_V1_ProviderInstance] {
        guard let api else { throw CancellationError() }
        var r = Hermesh_Machine_V1_ListSessionModelsRequest()
        r.sessionID = sessionID
        let res: Hermesh_Machine_V1_ListSessionModelsResponse = try await api.call("ListSessionModels", r)
        return res.agents.map { a in
            .with {
                $0.instanceID = a.instanceID
                $0.driver = a.driver
                $0.acpFlavor = a.acpFlavor
                $0.displayName = a.displayName
                $0.models = a.models
                $0.enabled = true
                $0.installed = true
            }
        }
    }

    func revokeShare(_ shareID: String) async throws {
        guard let api else { throw CancellationError() }
        var r = Hermesh_Local_V1_RevokeShareRequest()
        r.shareID = shareID
        let _: Hermesh_Local_V1_RevokeShareResponse = try await api.call("RevokeShare", r)
    }

    /// Has the center email an invite; already: that address was invited and has not accepted yet.
    func inviteByEmail(machineID: String, sessionID: String, email: String, role: Hermesh_Identity_V1_ShareRole = .observer) async throws -> Bool {
        guard let api else { throw CancellationError() }
        var r = Hermesh_Local_V1_InviteShareByEmailRequest()
        r.machineID = machineID
        r.sessionID = sessionID
        r.role = role
        r.email = email
        r.locale = ShareLinks.mailLocale
        let res: Hermesh_Local_V1_InviteShareByEmailResponse = try await api.call("InviteShareByEmail", r)
        return res.already
    }

    /// Who made an invite link, as the center knows them (a link names nobody).
    func previewShareInvite(_ link: String) async throws -> SharePerson {
        guard let api else { throw CancellationError() }
        var r = Hermesh_Local_V1_PreviewShareInviteRequest()
        r.link = link
        let res: Hermesh_Local_V1_PreviewShareInviteResponse = try await api.call("PreviewShareInvite", r)
        return res.sharer
    }

    func acceptShareInvite(_ link: String) async throws {
        guard let api else { throw CancellationError() }
        var r = Hermesh_Local_V1_AcceptShareInviteRequest()
        r.link = link
        let _: Hermesh_Local_V1_AcceptShareInviteResponse = try await api.call("AcceptShareInvite", r)
    }

    /// Leaves a session someone shares with this owner.
    func dropShare(_ shareID: String) async throws {
        guard let api else { throw CancellationError() }
        var r = Hermesh_Local_V1_DropShareRequest()
        r.shareID = shareID
        let _: Hermesh_Local_V1_DropShareResponse = try await api.call("DropShare", r)
    }

    /// The name others see this account by.
    func setAccountName(_ name: String) async throws {
        guard let api else { throw CancellationError() }
        var r = Hermesh_Local_V1_SetAccountNameRequest()
        r.name = name
        let _: Hermesh_Local_V1_SetAccountNameResponse = try await api.call("SetAccountName", r)
    }
}
