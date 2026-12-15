// The turn rail (TurnRail.tsx, docs/conversation-turn-rail-demo.html): in a long conversation, one tick per turn down its left
// edge, each standing for the turn's rows; hovered, a card says what the turn was. Nothing here reads the page.

import type { Step, TranscriptActorKind } from "@hermesh/core";
import type { AttachmentRef, Failure, ToolCall } from "@hermesh/proto/session";

/** One turn, as its tick and card show it. */
export type RailTurn = {
  /** Its first row (its time line when it has one): what a click brings into view. */
  key: string;
  /** The row of the message that asked for it, washed once it is in view. */
  promptKey?: string;
  turn: number;
  at?: Date;
  /** Who asked for it: a client id, "owner", or "" when the machine didn't say. */
  asker: string;
  person?: string;
  actorKind?: TranscriptActorKind;
  actorLabel?: string;
  prompt: string;
  attachments: AttachmentRef[];
  /** When a finished background task woke it: that task. */
  wake?: string;
  /** The opening of the agent's last words in it, as plain text. */
  reply: string;
  calls: { call: ToolCall }[];
  /** It failed (not stopped): how, when the machine said. */
  failed: boolean;
  failure?: Failure;
};

/** The fewest turns, and the most screens of conversation, without a rail: a short one needs none. */
export const RAIL_TURNS = 6;
export const RAIL_SCREENS = 2.5;

export function railShown(turns: number, scrollHeight: number, clientHeight: number): boolean {
  return turns >= RAIL_TURNS && clientHeight > 0 && scrollHeight > clientHeight * RAIL_SCREENS;
}

/**
 * The conversation's rows as turns, and which turn each row belongs to. A turn starts at its time line, or at the
 * message that asked for it when that line isn't drawn; a message sent into a turn going on (it has no turn number)
 * stays in that turn. Where the machine numbers nothing (an imported history), each message starts one. Rows before
 * the first turn belong to it. `current`: the session's failure, told at the end rather than in a row, is its last turn's.
 * `stopped`: whether a failure is a turn stopped on purpose (core's isInterruption), which marks nothing.
 */
export function railTurns(
  rows: readonly { key: string; it: Step }[],
  current: Failure | undefined,
  stopped: (f: Failure | undefined) => boolean,
): { turns: RailTurn[]; turnOf: Map<string, number> } {
  const turns: RailTurn[] = [];
  const turnOf = new Map<string, number>();
  // Whether the turn being gathered has its number from the machine, so a message without one went into it.
  let numbered = false;
  let replyText = "";
  const start = (key: string, turn: number | undefined) => {
    finish();
    numbered = turn !== undefined && turn > 0;
    turns.push({ key, turn: numbered ? turn! : turns.length + 1, asker: "", prompt: "", attachments: [], reply: "", calls: [], failed: false });
  };
  const finish = () => {
    const last = turns.at(-1);
    if (last) last.reply = opening(replyText);
    replyText = "";
  };
  const pending: string[] = [];
  for (const { key, it } of rows) {
    const cur = turns.at(-1);
    if (it.kind === "turn") {
      start(key, it.turn);
      const t = turns.at(-1)!;
      t.at = it.at;
      t.asker = it.asker;
      if (it.actorKind !== undefined) t.actorKind = it.actorKind;
      if (it.actorLabel !== undefined) t.actorLabel = it.actorLabel;
      if (it.wakeReason) t.wake = it.wakeReason;
    } else if (it.kind === "user") {
      const own = it.turn !== undefined && it.turn > 0;
      const opens = !cur
        ? true
        : cur.promptKey === undefined
          ? own && numbered && cur.turn !== it.turn // a time line drawn for a turn with no message (woken)
          : own || !numbered;
      if (opens) start(key, it.turn);
      const t = turns.at(-1)!;
      if (t.promptKey === undefined) {
        t.promptKey = key;
        t.prompt = it.text;
        t.attachments = it.attachments ?? [];
        t.at = it.at ?? t.at;
        if (it.asker) t.asker = it.asker;
        if (it.person !== undefined) t.person = it.person;
        if (it.actorKind !== undefined) t.actorKind = it.actorKind;
        if (it.actorLabel !== undefined) t.actorLabel = it.actorLabel;
      }
    }
    const t = turns.at(-1);
    if (!t) {
      pending.push(key);
      continue;
    }
    turnOf.set(key, turns.length - 1);
    if (it.kind === "agent" && it.text.trim() !== "") replyText = it.text;
    else if (it.kind === "tools") t.calls.push(...it.calls);
    else if (it.kind === "turnEnd" && it.end.isError && !stopped(it.end.failure)) fail(t, it.end.failure);
    else if (it.kind === "error" && !stopped(it.error.failure)) fail(t, it.error.failure);
  }
  finish();
  for (const key of pending) turnOf.set(key, 0);
  const last = turns.at(-1);
  if (current && last) fail(last, current);
  return { turns, turnOf };
}

function fail(t: RailTurn, f: Failure | undefined) {
  t.failed = true;
  if (f) t.failure = f;
}

/** The first words of a reply as plain text: no code blocks, its lines run together, cut well past two lines. */
export function opening(text: string, max = 240): string {
  const words = text
    .replace(/```[^]*?(```|$)/g, " ")
    .split("\n")
    .map((l) =>
      l
        .replace(/^\s*(#{1,6}\s+|>\s*|[-*+]\s+|\d+[.)]\s+)/, "")
        .replace(/!?\[([^\]]*)\]\([^)]*\)/g, "$1")
        .replace(/(\*\*|__|\*|_|~~|`)(.+?)\1/g, "$2")
        .trim(),
    )
    .filter((l) => l !== "")
    .join(" ")
    .replace(/\s+/g, " ")
    .trim();
  return words.length > max ? `${words.slice(0, max)}…` : words;
}

/** Where each tick sits in a rail `height` tall: evenly spaced, at most `most` apart, the lot centred. */
export function tickPlaces(n: number, height: number, most = 11): { pitch: number; ys: number[] } {
  if (n <= 0 || height <= 0) return { pitch: 0, ys: [] };
  const pitch = Math.min(most, height / n);
  const first = (height - n * pitch) / 2 + pitch / 2;
  return { pitch, ys: Array.from({ length: n }, (_, i) => first + i * pitch) };
}

/** The tick nearest `y`, or -1 when none is within `reach`. */
export function nearestTick(ys: readonly number[], y: number, reach = 24): number {
  let best = -1;
  let gap = reach;
  ys.forEach((ty, i) => {
    const d = Math.abs(ty - y);
    if (d <= gap) {
      gap = d;
      best = i;
    }
  });
  return best;
}
