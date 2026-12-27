import { SessionStatus, type SideChatSummary } from "@hermesh/proto/session";

// A session's side chat (docs/side-chat.md): questions asked beside it, which do not interrupt it.

/** `/btw` or `/side` at the start of a message, and the question after it: "" with none, null for any other message. */
export function sideCommand(text: string): string | null {
  const m = /^\s*\/(?:btw|side)(?:\s+([^]*))?$/.exec(text);
  return m ? (m[1] ?? "").trim() : null;
}

/** Whether the side chat has an answer the owner has not seen: one that ended, as finishedTurns counts them. */
export function sideChatUnread(side: SideChatSummary | undefined): boolean {
  if (!side) return false;
  const working = side.status === SessionStatus.RUNNING || side.status === SessionStatus.PREPARING || side.status === SessionStatus.QUEUED;
  return side.turnCount - (working ? 1 : 0) > side.seenTurns;
}
