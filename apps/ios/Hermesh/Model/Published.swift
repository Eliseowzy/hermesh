import Foundation
import HermeshKit
import HermeshProto
import HermeshSessions
import SwiftProtobuf

// Sharing a session as a web page (docs/session-web-share.md): what the share panel, the menu and Needs You read
// from LocalService.Watch's published_sessions, and the calls that change it.

/// Making a copy waits for the session's computer and sends what is new of it.
private let publishTimeout = 180

/// Someone who asks to see a page.
struct PageAsk: Identifiable {
    let page: PublishedSession
    let viewer: PublishedViewer
    var id: String { viewer.viewerID }
}

/// Someone on a page's list as the app draws people.
func viewerPerson(_ v: PublishedViewer) -> SharePerson {
    .with {
        $0.ownerID = v.viewerID
        $0.name = [v.name, v.email, v.accountHint].first { !$0.isEmpty } ?? ""
        $0.avatarURL = v.avatarURL
        $0.accountHint = v.accountHint
        $0.provider = v.provider
    }
}

extension AppModel {
    var pageAsks: [PageAsk] { published.sessions.flatMap { p in p.asks.map { PageAsk(page: p, viewer: $0) } } }

    /// Makes a session's page, or brings the one it has up to date.
    func publishSession(_ sessionID: String, mode: Hermesh_Publish_V1_PublishMode) async throws -> PublishedSession {
        let r: Hermesh_Local_V1_PublishSessionResponse = try await publishCall("PublishSession", Hermesh_Local_V1_PublishSessionRequest.with {
            $0.sessionID = sessionID
            $0.mode = mode
        }, timeout: publishTimeout)
        return r.session
    }

    func unpublishSession(_ publishID: String) async throws {
        let _: Hermesh_Publish_V1_UnpublishSessionResponse = try await publishCall("UnpublishSession", Hermesh_Publish_V1_UnpublishSessionRequest.with { $0.publishID = publishID })
    }

    func setPublishedMode(_ publishID: String, _ mode: Hermesh_Publish_V1_PublishMode) async throws {
        let _: Hermesh_Publish_V1_SetPublishedSessionModeResponse = try await publishCall("SetPublishedSessionMode", Hermesh_Publish_V1_SetPublishedSessionModeRequest.with {
            $0.publishID = publishID
            $0.mode = mode
        })
    }

    /// Lets an address see a page; whether it was emailed.
    func addPublishedViewer(_ publishID: String, email: String) async throws -> Bool {
        let r: Hermesh_Publish_V1_AddPublishedSessionViewerResponse = try await publishCall("AddPublishedSessionViewer", Hermesh_Publish_V1_AddPublishedSessionViewerRequest.with {
            $0.publishID = publishID
            $0.email = email
            $0.locale = ShareLinks.mailLocale
        }, adding: true)
        return !r.notMailed
    }

    func removePublishedViewer(_ publishID: String, _ viewerID: String) async throws {
        let _: Hermesh_Publish_V1_RemovePublishedSessionViewerResponse = try await publishCall("RemovePublishedSessionViewer", Hermesh_Publish_V1_RemovePublishedSessionViewerRequest.with {
            $0.publishID = publishID
            $0.viewerID = viewerID
        })
    }

    func answerPageAsk(_ publishID: String, _ viewerID: String, allow: Bool) async throws {
        let _: Hermesh_Publish_V1_AnswerPublishedSessionRequestResponse = try await publishCall("AnswerPublishedSessionRequest", Hermesh_Publish_V1_AnswerPublishedSessionRequestRequest.with {
            $0.publishID = publishID
            $0.viewerID = viewerID
            $0.allow = allow
        }, adding: true)
    }

    /// Asks the core, with what the center refuses said in the app's words.
    private func publishCall<Req: Message, Res: Message>(_ method: String, _ req: Req, timeout: Int = 30, adding: Bool = false) async throws -> Res {
        guard let api else { throw CancellationError() }
        do {
            return try await api.call(method, req, timeout: timeout)
        } catch let e as APIError {
            switch e.code {
            case "resource_exhausted" where adding: throw ShareProblem(text: String(localized: "The list is full."))
            case "resource_exhausted": throw ShareProblem(text: String(localized: "This is more than you can share. Stop sharing another session first."))
            case "invalid_argument" where adding: throw ShareProblem(text: String(localized: "This address can’t be added. Enter someone else’s email address."))
            case "failed_precondition":
                throw ShareProblem(text: String(localized: "Hermesh on that computer is too old, or the session has nothing to share yet. Update it and try again."))
            case "unavailable", "deadline_exceeded":
                throw ShareProblem(text: String(localized: "That didn’t work. Check your network and the session’s computer, then try again."))
            case "not_found": throw ShareProblem(text: String(localized: "This share or request is no longer there."))
            default: throw e
            }
        }
    }
}
