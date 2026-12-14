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
        shared = world.sessions.first { $0.sessionID == sharedID } ?? shared
        world.sessions.removeAll { $0.sessionID == sharedID }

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
        case "SetAccountName":
            world.sharing.accountName = string("name")
            return try done(Hermesh_Local_V1_SetAccountNameResponse())
        default:
            return nil
        }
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
