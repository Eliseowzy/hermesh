import type { PublishedSessions } from "@hermesh/proto/local";
import { PublishMode, PublishedViewerState, type PublishedSession, type PublishedSessionViewer } from "@hermesh/proto/publish";
import { SessionStatus, type Session } from "@hermesh/proto/session";
import { dateOf, isHerConversation } from "./sessions";
import { finishedTurns } from "./unread";

// A session shared as a web page, as the app reads it from LocalService.Watch's
// published_sessions (docs/session-web-share.md).

/** The web page of a session, if it has one. */
export function pageOf(p: PublishedSessions | undefined, sessionId: string | undefined): PublishedSession | undefined {
  return sessionId ? p?.sessions.find((x) => x.sessionId === sessionId) : undefined;
}

/**
 * Whether a session's menu has “Share…”: the center serves pages, it is no conversation with Her, and a turn ended to show.
 * On an own server (selfHosted) too, where the panel says what sharing needs.
 */
export function canPublish(p: PublishedSessions | undefined, s: Session, selfHosted = false): boolean {
  return (p?.available === true || selfHosted) && !isHerConversation(s) && (finishedTurns(s) > 0 || pageOf(p, s.sessionId) !== undefined);
}

/** Who asks to see a page. With everyone let in, nobody has to. */
export function asksOf(p: PublishedSession | undefined): PublishedSessionViewer[] {
  return p?.mode === PublishMode.PEOPLE ? p.viewers.filter((v) => v.state === PublishedViewerState.ASKED) : [];
}

export function addedTo(p: PublishedSession): PublishedSessionViewer[] {
  return p.viewers.filter((v) => v.state === PublishedViewerState.ADDED);
}

/**
 * What the session has that its page lacks: how many turns ended since, or 0 where it changed without having more
 * (it was rewound, and perhaps went on); undefined when the page is up to date.
 */
export function newerTurns(p: PublishedSession, s: Session): number | undefined {
  const more = finishedTurns(s) - p.turnCount;
  if (more > 0) return more;
  const started = dateOf(s.progress?.turnStartedAt);
  const captured = dateOf(p.capturedAt);
  const again = finishedTurns(s) === s.progress?.turnCount && s.status !== SessionStatus.WAITING_INPUT && started !== undefined && captured !== undefined && started > captured;
  return more < 0 || again ? 0 : undefined;
}
