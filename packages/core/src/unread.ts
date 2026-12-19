import { SessionStatus, type Session } from "@hermesh/proto/session";
import { herChildren, isActive, isChannelPlace, isFailed, updatedDate } from "./sessions";
import { isInterruption } from "./transcript";

/**
 * Local per-client read watermark for completed sessions, which goes up with
 * what the owner saw on their other devices (`Session.seenTurns`).
 *
 * Historical sessions settled on or before `baselineMs` are seeded as seen on
 * first load so upgrading or signing in never floods the sidebar with unread dots.
 * Thereafter, any session that cleanly finishes a new turn while not actively
 * viewed in the foreground shows a brand-blue unread dot until opened.
 */
export interface SessionReadState {
  /** Unix ms timestamp when unread tracking was initialized on this client. */
  baselineMs: number;
  /** Maximum `turnCount` already seen (or seeded) per session id. */
  seenTurns: Record<string, number>;
}

export interface ReconcileReadOptions {
  nowMs: number;
  /** Session currently visible in the foreground view, if any. */
  viewedSessionId?: string | null;
  /** Whether the app window is active/foreground. */
  foreground: boolean;
  /** Session ids known to have been deleted. */
  deletedIds?: readonly string[];
  /** Upper bound on persisted session entries to keep storage compact. */
  maxEntries?: number;
}

const DEFAULT_MAX_ENTRIES = 2000;

/**
 * Whether `s` has cleanly finished at least one turn (matching `notices.ts`
 * `turnDone` semantics): idle, not active, not failed, not user-interrupted,
 * and (for Her parent conversations) with no active or waiting subtasks.
 */
export function isCleanlyCompleted(s: Session, children?: readonly Session[]): boolean {
  if (s.status !== SessionStatus.IDLE) return false;
  if (isActive(s) || isFailed(s)) return false;
  if (isInterruption(s.progress?.lastFailure)) return false;
  if ((s.progress?.turnCount ?? 0) <= 0) return false;
  if (children && children.some((c) => isActive(c) || c.status === SessionStatus.WAITING_INPUT)) return false;
  return true;
}

/** Parses persisted JSON into a valid `SessionReadState`, or returns `null` if invalid/absent. */
export function parseSessionReadState(raw: unknown): SessionReadState | null {
  if (!raw || typeof raw !== "object" || Array.isArray(raw)) return null;
  const obj = raw as { baselineMs?: unknown; seenTurns?: unknown };
  if (typeof obj.baselineMs !== "number" || !Number.isFinite(obj.baselineMs) || obj.baselineMs <= 0) return null;
  const seenTurns: Record<string, number> = {};
  if (obj.seenTurns && typeof obj.seenTurns === "object" && !Array.isArray(obj.seenTurns)) {
    for (const [k, v] of Object.entries(obj.seenTurns as Record<string, unknown>)) {
      if (typeof v === "number" && Number.isFinite(v) && v >= 0) {
        seenTurns[k] = Math.floor(v);
      }
    }
  }
  return { baselineMs: obj.baselineMs, seenTurns };
}

/**
 * The turns a session has finished: `turnCount` counts a turn from its start,
 * so one still running, or stopped on a question it goes on from, is not yet
 * seen and lights up unread when it ends.
 */
export function finishedTurns(s: Session): number {
  const turns = s.progress?.turnCount ?? 0;
  const running =
    s.status === SessionStatus.RUNNING || s.status === SessionStatus.PREPARING || s.status === SessionStatus.QUEUED ||
    (s.status === SessionStatus.WAITING_INPUT && s.activeRunId !== "");
  return running ? Math.max(0, turns - 1) : turns;
}

/**
 * Advances the local read watermark for the current snapshot of sessions,
 * foreground viewing state, and deletions.
 */
export function reconcileSessionReadState(
  prev: SessionReadState | null,
  sessions: readonly Session[],
  opts: ReconcileReadOptions,
): { state: SessionReadState; changed: boolean } {
  if (!prev) {
    let baselineMs = opts.nowMs;
    const seenTurns: Record<string, number> = {};
    for (const s of sessions) {
      const turns = finishedTurns(s);
      seenTurns[s.sessionId] = turns;
      if (s.status === SessionStatus.IDLE) {
        const u = updatedDate(s).getTime();
        if (u > baselineMs) baselineMs = u;
      }
    }
    return { state: { baselineMs, seenTurns }, changed: true };
  }

  let nextSeen: Record<string, number> | null = null;
  const ensureCopy = () => {
    if (!nextSeen) nextSeen = { ...prev.seenTurns };
    return nextSeen;
  };
  const markSeen = (id: string, turns: number) => {
    const cur = (nextSeen ?? prev.seenTurns)[id];
    if (cur === undefined || turns > cur) {
      ensureCopy()[id] = turns;
    }
  };

  if (opts.deletedIds && opts.deletedIds.length > 0) {
    for (const id of opts.deletedIds) {
      if (id in (nextSeen ?? prev.seenTurns)) {
        delete ensureCopy()[id];
      }
    }
  }

  const viewed = opts.foreground && opts.viewedSessionId ? opts.viewedSessionId : null;
  for (const s of sessions) {
    const id = s.sessionId;
    const turns = finishedTurns(s);
    const known = (nextSeen ?? prev.seenTurns)[id];
    if (s.seenTurns > 0) markSeen(id, s.seenTurns);

    if (viewed === id) {
      markSeen(id, turns);
      continue;
    }

    if (
      s.status === SessionStatus.ARCHIVED ||
      isFailed(s) ||
      (s.status === SessionStatus.IDLE && isInterruption(s.progress?.lastFailure))
    ) {
      markSeen(id, turns);
      continue;
    }

    if (known === undefined) {
      if (updatedDate(s).getTime() <= prev.baselineMs || isActive(s) || s.status === SessionStatus.WAITING_INPUT) {
        markSeen(id, turns);
      }
    }
  }

  const maxEntries = opts.maxEntries ?? DEFAULT_MAX_ENTRIES;
  const map = nextSeen ?? prev.seenTurns;
  const keys = Object.keys(map);
  if (keys.length > maxEntries) {
    const live = new Set(sessions.map((s) => s.sessionId));
    const pruned = ensureCopy();
    let count = keys.length;
    for (const k of keys) {
      if (count <= maxEntries) break;
      if (!live.has(k)) {
        delete pruned[k];
        count--;
      }
    }
  }

  if (!nextSeen) return { state: prev, changed: false };
  return { state: { baselineMs: prev.baselineMs, seenTurns: nextSeen }, changed: true };
}

/**
 * Computes the set of session ids that cleanly completed a turn after the
 * client's read watermark and have not yet been viewed.
 */
export function unreadCompletedSessionIds(
  sessions: readonly Session[],
  state: SessionReadState | null,
  allTrees?: ReadonlyMap<string, Session[]>,
): Set<string> {
  const out = new Set<string>();
  if (!state) return out;
  const trees = allTrees ?? herChildren(sessions);
  for (const s of sessions) {
    // Others asking Her in a group and her answering is no news for the owner (docs/her-channels.md D13).
    if (isChannelPlace(s) || !isCleanlyCompleted(s, trees.get(s.sessionId))) continue;
    const turns = s.progress?.turnCount ?? 0;
    const seen = state.seenTurns[s.sessionId];
    if (seen !== undefined) {
      if (turns > seen) out.add(s.sessionId);
    } else if (updatedDate(s).getTime() > state.baselineMs) {
      out.add(s.sessionId);
    }
  }
  return out;
}
