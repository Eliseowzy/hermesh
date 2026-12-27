package io.hermesh.sessions

import hermesh.local.v1.Local.PublishedSessions
import hermesh.publish.v1.Publish.PublishMode
import hermesh.publish.v1.Publish.PublishedSession
import hermesh.publish.v1.Publish.PublishedSessionViewer
import hermesh.publish.v1.Publish.PublishedViewerState
import hermesh.session.v1.SessionOuterClass.Session
import hermesh.session.v1.SessionOuterClass.SessionStatus
import java.time.Instant

// A session shared as a web page (docs/session-web-share.md; a port of Published.swift).

/** Who asks to see it. With everyone let in, nobody has to. */
val PublishedSession.asks: List<PublishedSessionViewer>
    get() = if (mode == PublishMode.PUBLISH_MODE_PEOPLE) viewersList.filter { it.state == PublishedViewerState.PUBLISHED_VIEWER_STATE_ASKED } else emptyList()

/** Who the owner lets see it. */
val PublishedSession.added: List<PublishedSessionViewer>
    get() = viewersList.filter { it.state == PublishedViewerState.PUBLISHED_VIEWER_STATE_ADDED }

/**
 * What the session has that its page lacks: how many turns ended since, or 0 where it changed without having more (it
 * was rewound, and perhaps went on); null when the page is up to date.
 */
fun PublishedSession.newerTurns(s: Session): Int? {
    val more = s.finishedTurns - turnCount
    if (more > 0) return more
    fun at(t: com.google.protobuf.Timestamp) = Instant.ofEpochSecond(t.seconds, t.nanos.toLong())
    val again = s.finishedTurns == s.progress.turnCount && s.status != SessionStatus.SESSION_STATUS_WAITING_INPUT &&
        s.progress.hasTurnStartedAt() && hasCapturedAt() && at(s.progress.turnStartedAt) > at(capturedAt)
    return if (more < 0 || again) 0 else null
}

/** The web page of a session, if it has one. */
fun PublishedSessions.page(sessionID: String): PublishedSession? = sessionsList.firstOrNull { it.sessionId == sessionID }

/**
 * Whether a session's menu has “Share…”: the center serves pages, it is no conversation with Her, and a turn ended to show.
 * On an own server (selfHosted) too, where the panel says what sharing needs.
 */
fun PublishedSessions.canPublish(s: Session, selfHosted: Boolean = false): Boolean =
    (available || selfHosted) && !s.isHerConversation && (s.finishedTurns > 0 || page(s.sessionId) != null)
