import Foundation
import HermeshProto

// A session shared as a web page (docs/session-web-share.md; port of `@hermesh/core/published.ts`).

public typealias PublishedSession = Hermesh_Publish_V1_PublishedSession
public typealias PublishedViewer = Hermesh_Publish_V1_PublishedSessionViewer

public extension PublishedSession {
    /// Who asks to see it. With everyone let in, nobody has to.
    var asks: [PublishedViewer] { mode == .people ? viewers.filter { $0.state == .asked } : [] }

    /// Who the owner lets see it.
    var added: [PublishedViewer] { viewers.filter { $0.state == .added } }

    /// What the session has that its page lacks: how many turns ended since, or 0 where it changed without having
    /// more (it was rewound, and perhaps went on); nil when the page is up to date.
    func newerTurns(_ s: Session) -> Int? {
        let more = Int(s.finishedTurns) - Int(turnCount)
        if more > 0 { return more }
        let again = s.finishedTurns == s.progress.turnCount && s.status != .waitingInput
            && s.progress.hasTurnStartedAt && hasCapturedAt && s.progress.turnStartedAt.date > capturedAt.date
        return more < 0 || again ? 0 : nil
    }
}

public extension Hermesh_Local_V1_PublishedSessions {
    /// The web page of a session, if it has one.
    func page(of sessionID: String) -> PublishedSession? { sessions.first { $0.sessionID == sessionID } }

    /// Whether a session's menu has “Share…”: the center serves pages, it is no conversation with Her, and a turn
    /// ended to show. On an own server (selfHosted) too, where the panel says what sharing needs.
    func canPublish(_ s: Session, selfHosted: Bool = false) -> Bool {
        (available || selfHosted) && !s.isHerConversation && (s.finishedTurns > 0 || page(of: s.sessionID) != nil)
    }
}
