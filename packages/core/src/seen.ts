import type { Session } from "@hermesh/proto/session";
import { finishedTurns } from "./unread";

/** How long after an input a session that opens counts as opened by it. */
const OPENED_BY_INPUT_MS = 1000;

/**
 * Says when the owner has seen how the open session's turn ended, for their
 * other devices to know (docs/notifications.md §4.1).
 *
 * Having the session open is not enough on a computer, which stays as it is
 * when the owner walks away: there must be input in the window after the turn
 * ended, or the session just opened by one.
 */
export class SeenTracker {
  private id = "";
  private turns = 0;
  private since = 0;
  private lastInput = -Infinity;
  private told = 0;

  /** The session in front now (none while the window is not), at each change of it. */
  view(s: Session | undefined, now: number): { sessionId: string; turns: number } | undefined {
    if (!s) {
      this.id = "";
      return undefined;
    }
    const turns = finishedTurns(s);
    if (s.sessionId !== this.id) {
      this.id = s.sessionId;
      this.since = now - OPENED_BY_INPUT_MS;
      this.told = 0;
    } else if (turns > this.turns) {
      this.since = now;
    } else if (turns < this.turns) {
      this.told = 0; // rewound
    }
    this.turns = turns;
    this.told = Math.max(this.told, Math.min(s.seenTurns, turns));
    return this.tell();
  }

  /** A key, a click, a scroll or a move of the pointer in the window. */
  input(now: number): { sessionId: string; turns: number } | undefined {
    this.lastInput = now;
    return this.tell();
  }

  private tell() {
    if (!this.id || this.turns <= this.told || this.lastInput < this.since) return undefined;
    this.told = this.turns;
    return { sessionId: this.id, turns: this.turns };
  }
}
