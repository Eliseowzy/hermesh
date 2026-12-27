import Foundation
import HermeshKit
import HermeshProto
import HermeshSessions
import SwiftProtobuf

extension DemoService {
    /// A session another owner shares with this one, as GetSession reads it (Sharing.swift).
    func sharedDemoSession(_ id: String) -> Session? {
        world.sharing.sharedWithMe.first { $0.sessionID == id && $0.hasSession }?.session
    }
}

#if DEBUG
/// The DEBUG-only sharing scenario (-DemoSharing): a session of the demo owner's shared with one person, someone
/// asking to observe it and an invite by email nobody took yet; and a session someone else shares with the demo
/// owner, an invite accepted that waits for its owner, and an invite by email to the demo owner
/// (docs/collaboration.md §3).
extension DemoService {
    static var sharingDemo: Bool { ProcessInfo.processInfo.arguments.contains("-DemoSharing") }

    /// -DemoCollab: both people are collaborators whose messages wait for the owner (docs/collaboration-collaborator.md):
    /// Lin's on the demo owner's session, one waiting; and the demo owner's on Alex's session.
    static var collabDemo: Bool { ProcessInfo.processInfo.arguments.contains("-DemoCollab") }

    /// -DemoPublish: the center serves web pages of sessions (docs/session-web-share.md); once one is shared,
    /// someone asks to see it.
    static var publishDemo: Bool { ProcessInfo.processInfo.arguments.contains("-DemoPublish") }

    /// -DemoOwnServer: the relay is the owner's own, which has neither sharing nor web pages.
    static var ownServerDemo: Bool { ProcessInfo.processInfo.arguments.contains("-DemoOwnServer") }

    /// -DemoShareNotice <offer id>: as if a share notice about it was tapped.
    static var shareNoticeOffer: String? { UserDefaults.standard.string(forKey: "DemoShareNotice") }

    private static func person(_ id: String, _ name: String, hint: String = "") -> Hermesh_Local_V1_SharePerson {
        .with { $0.ownerID = id; $0.name = name; $0.provider = hint.isEmpty ? "" : "GitHub"; $0.accountHint = hint }
    }

    func seedSharing(question: Question) {
        let lin = Self.person("owner-lin", "Lin Chen", hint: "l***@example.com")
        let alex = Self.person("owner-alex", "Alex Kim")
        let soon = Google_Protobuf_Timestamp(date: .now.addingTimeInterval(6 * 86400))

        // The session another owner shares: what it last said, and its question waiting for its owner.
        let sharedID = "demo-shared-session"
        var shared = session(sharedID, title: "Fix the login redirect", machine: "demo-alex-mac", status: .waitingInput)
        shared.agent = "claude"
        shared.activeRunID = "r1"
        shared.pendingRequestID = question.questionID
        shared.progress.pendingQuestion = question
        world.sessions.append(shared)
        beginRun(sharedID, runID: "r1", ordinal: 1, asker: "owner", status: .waitingRequest)
        appendItem(sharedID, runID: "r1", kind: .userMessage) {
            $0.actor = .with { $0.kind = .owner; $0.id = "owner" }
            $0.text = "After signing in, people land on the home page instead of the page they came from. Fix it."
        }
        appendItem(sharedID, runID: "r1", kind: .assistantMessage) {
            $0.text = "The sign-in page drops the return address. Before I change it, one question."
        }
        openQuestionRequest(sharedID, runID: "r1", question: question)
        if Self.collabDemo { seedCollab(lin: lin, alex: alex) }
        shared = world.sessions.first { $0.sessionID == sharedID } ?? shared
        world.sessions.removeAll { $0.sessionID == sharedID }
        // -DemoSharingArchived: its owner archived it.
        if ProcessInfo.processInfo.arguments.contains("-DemoSharingArchived") { shared.status = .archived }

        world.sharing = .with {
            $0.available = true
            $0.byEmail = true
            $0.accountName = "Demo"
            $0.accountEmail = "demo@example.com"
            // -DemoSharingOutdated: the shared session's machine runs a Hermesh too old to be observed.
            if ProcessInfo.processInfo.arguments.contains("-DemoSharingOutdated") { $0.outdatedMachineIds = ["demo-linux"] }
            $0.shares = [.with {
                $0.shareID = "share-lin"; $0.machineID = "demo-linux"; $0.sessionID = "demo-finished-session"
                $0.person = lin; $0.createdAt = .init(date: .now.addingTimeInterval(-86400))
                if Self.collabDemo { $0.role = .collaborator }
            }]
            $0.requests = [.with {
                $0.offerID = "offer-sam"; $0.requester = Self.person("owner-sam", "Sam Lee", hint: "s***@example.com")
                $0.here = true; $0.machineID = "demo-linux"; $0.sessionID = "demo-finished-session"; $0.expiresAt = soon
            }]
            $0.emailInvites = [.with {
                $0.offerID = "offer-jo"; $0.email = "jo@example.com"; $0.expiresAt = soon
                $0.here = true; $0.machineID = "demo-linux"; $0.sessionID = "demo-finished-session"
            }]
            $0.sharedWithMe = [.with {
                $0.shareID = "share-alex"; $0.sharer = alex; $0.machineID = "demo-alex-mac"; $0.machineName = "MacBook Pro"
                $0.online = true; $0.sessionID = sharedID; $0.session = shared
                $0.role = Self.collabDemo ? .collaborator : .observer
            }]
            $0.pending = [.with {
                $0.offerID = "offer-rin"; $0.sharer = Self.person("owner-rin", "Rin Sato"); $0.expiresAt = soon
            }]
            $0.invitesForMe = [.with {
                $0.offerID = "offer-mo"; $0.sharer = Self.person("owner-mo", "Mo Park"); $0.expiresAt = soon
                $0.link = "https://hermesh.io/s#relay=wss%3A%2F%2Frelay.hermesh.io&owner=owner-mo&offer=offer-mo&key=AAAAAAAAAAAAAAAAAAAAAA"
            }]
            $0.presence = [
                .with {
                    $0.sessionID = "demo-finished-session"
                    $0.viewers = [.with { $0.person = lin; $0.online = true; $0.shareID = "share-lin" }]
                },
                .with {
                    $0.sessionID = sharedID; $0.ownerOnline = true
                    $0.viewers = [
                        .with { $0.person = Self.person("demo-owner", "Demo"); $0.online = true; $0.shareID = "share-alex" },
                        .with { $0.person = Self.person("owner-kai", "Kai Wu"); $0.online = false; $0.lastSeen = .init(date: .now.addingTimeInterval(-3600)) },
                    ]
                },
            ]
        }
    }

    /// The calls about web pages, against the scenario's state.
    func publishDemo(_ rpc: String, _ data: Data) throws -> Data? {
        func done(_ m: some SwiftProtobuf.Message) throws -> Data {
            publish()
            return try m.jsonUTF8Data()
        }
        func change(_ id: String, _ edit: (inout PublishedSession) -> Void) {
            guard let i = world.publishedSessions.sessions.firstIndex(where: { $0.publishID == id }) else { return }
            edit(&world.publishedSessions.sessions[i])
        }
        switch rpc {
        case "PublishSession":
            let req = try Hermesh_Local_V1_PublishSessionRequest(jsonUTF8Data: data)
            let turns = world.sessions.first { $0.sessionID == req.sessionID }?.finishedTurns ?? 0
            if world.publishedSessions.page(of: req.sessionID) == nil {
                world.publishedSessions.sessions.append(.with {
                    $0.publishID = "demoPublishedSession01"; $0.sessionID = req.sessionID; $0.mode = req.mode
                    $0.url = "https://hermesh.io/share/demoPublishedSession01"
                    $0.viewers = [.with { $0.viewerID = "viewer-kai"; $0.state = .asked; $0.name = "Kai Wu"; $0.provider = "Google"; $0.accountHint = "k***@example.com" }]
                })
            }
            change("demoPublishedSession01") { $0.turnCount = turns; $0.capturedAt = .init(date: .now) }
            let page = world.publishedSessions.page(of: req.sessionID)
            return try done(Hermesh_Local_V1_PublishSessionResponse.with { if let page { $0.session = page } })
        case "UnpublishSession":
            let req = try Hermesh_Publish_V1_UnpublishSessionRequest(jsonUTF8Data: data)
            world.publishedSessions.sessions.removeAll { $0.publishID == req.publishID }
            return try done(Hermesh_Publish_V1_UnpublishSessionResponse())
        case "SetPublishedSessionMode":
            let req = try Hermesh_Publish_V1_SetPublishedSessionModeRequest(jsonUTF8Data: data)
            change(req.publishID) { p in
                p.mode = req.mode
                if req.mode == .public { p.viewers.removeAll { $0.state == .asked } }
            }
            return try done(Hermesh_Publish_V1_SetPublishedSessionModeResponse())
        case "AddPublishedSessionViewer":
            let req = try Hermesh_Publish_V1_AddPublishedSessionViewerRequest(jsonUTF8Data: data)
            guard req.email != "demo@example.com" else { throw APIError(code: "invalid_argument", message: "this is your own address") }
            change(req.publishID) { $0.viewers.append(.with { $0.viewerID = "viewer-\(req.email)"; $0.state = .added; $0.email = req.email }) }
            return try done(Hermesh_Publish_V1_AddPublishedSessionViewerResponse())
        case "RemovePublishedSessionViewer":
            let req = try Hermesh_Publish_V1_RemovePublishedSessionViewerRequest(jsonUTF8Data: data)
            change(req.publishID) { $0.viewers.removeAll { $0.viewerID == req.viewerID } }
            return try done(Hermesh_Publish_V1_RemovePublishedSessionViewerResponse())
        case "AnswerPublishedSessionRequest":
            let req = try Hermesh_Publish_V1_AnswerPublishedSessionRequestRequest(jsonUTF8Data: data)
            change(req.publishID) { p in
                guard let i = p.viewers.firstIndex(where: { $0.viewerID == req.viewerID }) else { return }
                p.viewers[i].state = req.allow ? .added : .declined
            }
            return try done(Hermesh_Publish_V1_AnswerPublishedSessionRequestResponse())
        default:
            return nil
        }
    }

    /// The sharing calls, against the scenario's state.
    func sharingDemo(_ rpc: String, _ r: [String: Any]) throws -> Data? {
        func string(_ key: String) -> String { r[key] as? String ?? "" }
        func done(_ m: some SwiftProtobuf.Message) throws -> Data {
            publish()
            return try m.jsonUTF8Data()
        }
        switch rpc {
        case "GetSession" where string("sessionId") == "demo-shared-session" && Self.revokeOnOpen:
            Self.revokeOnOpen = false
            Task { @MainActor [weak self] in
                try? await Task.sleep(for: .seconds(3))
                self?.stopSharingWithDemoOwner()
            }
            return nil
        case "CreateShareInvite":
            return try done(Hermesh_Local_V1_CreateShareInviteResponse.with {
                $0.link = "https://hermesh.io/s#relay=wss%3A%2F%2Frelay.hermesh.io&owner=demo-owner&offer=offer-new&key=AAAAAAAAAAAAAAAAAAAAAA"
                $0.expiresAt = .init(date: .now.addingTimeInterval(7 * 86400))
            })
        case "ApproveShareRequest":
            if let q = world.sharing.requests.first(where: { $0.offerID == string("offerId") }) {
                world.sharing.requests.removeAll { $0.offerID == q.offerID }
                world.sharing.shares.append(.with {
                    $0.shareID = "share-\(q.offerID)"; $0.machineID = q.machineID; $0.sessionID = q.sessionID
                    $0.person = q.requester; $0.createdAt = .init(date: .now)
                })
            }
            return try done(Hermesh_Local_V1_ApproveShareRequestResponse())
        case "DeclineShareRequest":
            world.sharing.requests.removeAll { $0.offerID == string("offerId") }
            world.sharing.emailInvites.removeAll { $0.offerID == string("offerId") }
            return try done(Hermesh_Local_V1_DeclineShareRequestResponse())
        case "RevokeShare":
            world.sharing.shares.removeAll { $0.shareID == string("shareId") }
            return try done(Hermesh_Local_V1_RevokeShareResponse())
        case "InviteShareByEmail":
            let email = string("email")
            let already = world.sharing.emailInvites.contains { $0.email == email }
            if !already {
                world.sharing.emailInvites.append(.with {
                    $0.offerID = "offer-\(email)"; $0.email = email; $0.here = true
                    $0.machineID = string("machineId"); $0.sessionID = string("sessionId")
                    $0.expiresAt = .init(date: .now.addingTimeInterval(7 * 86400))
                })
            }
            return try done(Hermesh_Local_V1_InviteShareByEmailResponse.with { $0.already = already })
        case "PreviewShareInvite":
            guard string("link").contains("offer=offer-mo") else { throw APIError(code: "not_found", message: "this invite is gone") }
            return try done(Hermesh_Local_V1_PreviewShareInviteResponse.with { $0.sharer = Self.person("owner-mo", "Mo Park") })
        case "AcceptShareInvite":
            if let i = world.sharing.invitesForMe.first(where: { string("link") == $0.link }) {
                world.sharing.invitesForMe.removeAll { $0.offerID == i.offerID }
                world.sharing.pending.append(.with { $0.offerID = i.offerID; $0.sharer = i.sharer; $0.expiresAt = i.expiresAt })
            }
            return try done(Hermesh_Local_V1_AcceptShareInviteResponse())
        case "DropShare":
            world.sharing.sharedWithMe.removeAll { $0.shareID == string("shareId") }
            return try done(Hermesh_Local_V1_DropShareResponse())
        case "ChangeShare":
            if let i = world.sharing.shares.firstIndex(where: { $0.shareID == string("shareId") }) {
                world.sharing.shares[i].role = (try? Hermesh_Local_V1_ChangeShareRequest(jsonUTF8Data: JSONSerialization.data(withJSONObject: r)))?.role ?? .observer
            }
            return try done(Hermesh_Local_V1_ChangeShareResponse.with { $0.applied = true })
        case "ListSessionModels" where string("sessionId") == "demo-shared-session":
            return try done(Hermesh_Machine_V1_ListSessionModelsResponse.with {
                $0.agents = [.with {
                    $0.instanceID = "claude"; $0.driver = "claude"; $0.displayName = "Claude Code"
                    $0.models = [.with { $0.slug = "demo-model"; $0.name = "Demo Model" }]
                }]
            })
        case "DispatchMessage" where string("sessionId") == "demo-shared-session":
            // A collaborator's message waits for the session's owner.
            let req = try Hermesh_Session_V1_DispatchMessageRequest(jsonUTF8Data: JSONSerialization.data(withJSONObject: r))
            let p = proposal(req.sessionID, author: Self.person("demo-owner", "Demo"), text: req.text)
            return try done(Hermesh_Session_V1_DispatchMessageResponse.with { $0.proposal = p })
        case "UpdateProposal":
            let req = try Hermesh_Session_V1_UpdateProposalRequest(jsonUTF8Data: JSONSerialization.data(withJSONObject: r))
            guard var p = projections[req.sessionID]?.proposals.first(where: { $0.proposalID == req.proposalID }) else { throw CancellationError() }
            switch req.change {
            case .edit(let e)?: p.text = e.text; p.attachments = e.attachments; p.revision += 1
            case .withdraw?: p.status = .withdrawn
            case .acknowledge?: p.acknowledged = true
            case nil: break
            }
            p.updatedAt = .init(date: .now)
            putProposal(p)
            return try done(Hermesh_Session_V1_UpdateProposalResponse())
        case "ResolveProposal":
            let req = try Hermesh_Session_V1_ResolveProposalRequest(jsonUTF8Data: JSONSerialization.data(withJSONObject: r))
            guard var p = projections[req.sessionID]?.proposals.first(where: { $0.proposalID == req.proposalID }) else { throw CancellationError() }
            p.status = req.send ? .sent : .declined
            p.resolvedBy = .with { $0.kind = .owner; $0.id = "owner" }
            p.updatedAt = .init(date: .now)
            putProposal(p)
            if req.send {
                let runID = "r-\(p.proposalID)"
                beginRun(req.sessionID, runID: runID, ordinal: 2, asker: "owner", status: .completed)
                appendItem(req.sessionID, runID: runID, kind: .userMessage) {
                    $0.actor = p.author; $0.approvedBy = p.resolvedBy; $0.text = p.text
                }
            }
            return try done(Hermesh_Session_V1_ResolveProposalResponse())
        case "SetAccountName":
            world.sharing.accountName = string("name")
            return try done(Hermesh_Local_V1_SetAccountNameResponse())
        default:
            return nil
        }
    }

    /// What -DemoCollab adds: earlier messages each person wrote and their owner confirmed, and Lin's waiting one.
    private func seedCollab(lin: Hermesh_Local_V1_SharePerson, alex: Hermesh_Local_V1_SharePerson) {
        let me = Self.person("demo-owner", "Demo")
        appendItem("demo-shared-session", runID: "r1", kind: .userMessage) {
            $0.actor = .with { $0.kind = .person; $0.id = me.ownerID; $0.label = me.name }
            $0.approvedBy = .with { $0.kind = .owner; $0.id = "owner" }
            $0.text = "Keep the return address when the session expires too."
        }
        let mine = "demo-finished-session"
        beginRun(mine, runID: "r-lin", ordinal: 2, asker: "owner", status: .completed)
        appendItem(mine, runID: "r-lin", kind: .userMessage) {
            $0.actor = .with { $0.kind = .person; $0.id = lin.ownerID; $0.label = lin.name }
            $0.approvedBy = .with { $0.kind = .owner; $0.id = "owner" }
            $0.text = "Add a test for the empty project too."
        }
        appendItem(mine, runID: "r-lin", kind: .assistantMessage) { $0.text = "Added it; all tests pass." }
        proposal(mine, author: lin, text: "Also print the version in the greeting.")
    }

    /// A message a person wrote that waits for the owner, as its session says it.
    @discardableResult
    private func proposal(_ sessionID: String, author: Hermesh_Local_V1_SharePerson, text: String) -> Hermesh_Session_V1_MessageProposal {
        let p: Hermesh_Session_V1_MessageProposal = .with {
            $0.proposalID = "p-\(UUID().uuidString.prefix(6))"; $0.sessionID = sessionID; $0.revision = 1
            $0.author = .with { $0.kind = .person; $0.id = author.ownerID; $0.label = author.name }
            $0.text = text; $0.status = .pending
            $0.createdAt = .init(date: .now); $0.updatedAt = .init(date: .now)
        }
        putProposal(p)
        return p
    }

    /// A proposal changed: the session's list and counts, and the event that says so.
    private func putProposal(_ p: Hermesh_Session_V1_MessageProposal) {
        var list = projections[p.sessionID]?.proposals ?? []
        list.removeAll { $0.proposalID == p.proposalID }
        list.append(p)
        projections[p.sessionID, default: .init()].proposals = list
        let waiting = list.filter { $0.status == .pending }
        if let i = world.sessions.firstIndex(where: { $0.sessionID == p.sessionID }) {
            world.sessions[i].pendingProposals = UInt32(waiting.count)
            world.sessions[i].pendingProposalAuthors = Array(Set(waiting.map(\.author.label))).sorted()
        }
        emitEvent(p.sessionID) { $0.type = "proposal.updated"; $0.proposal = p }
    }

    /// -DemoSharingRevoke: the owner of the shared session stops sharing it three seconds after it is first opened.
    nonisolated(unsafe) private static var revokeOnOpen = ProcessInfo.processInfo.arguments.contains("-DemoSharingRevoke")

    /// The owner of the shared session stops sharing it.
    private func stopSharingWithDemoOwner() {
        world.sharing.sharedWithMe.removeAll()
        world.sharing.presence.removeAll { $0.sessionID == "demo-shared-session" }
        publish()
    }
}
#endif
