// Her's turn rail (HerTurnRail.tsx; the coding session's is session/TurnRail.tsx): her conversation as turns, for the
// ticks down its left edge and the card a hovered one shows. Nothing here reads the page.

import type { BotItem } from "@hermesh/her-client";
import { opening } from "../session/railModel.ts";
import type { SendingItem, WaitingItem } from "./waiting";

/** One turn: the owner's message and what Her did about it, or a routine's report. */
export type HerTurn = {
  /** Its first row: what a click brings into view. */
  key: string;
  /** The owner's message, washed once it is in view; none for a routine's report. */
  promptKey?: string;
  /** When it began (ms). */
  at: number;
  /** A routine's report: the routine's name. */
  routine?: string;
  /** Its run, the report's: later items from it stay in the turn. */
  run?: string;
  prompt: string;
  images: number;
  files: number;
  /** The opening of Her's last words in it, as plain text. */
  reply: string;
  /** It ended in a failure Her didn't answer after: its kind. */
  failed: boolean;
  failure?: string;
};

type Item = BotItem | WaitingItem | SendingItem | { kind: "onboarding"; key: string; ts: number };

const own = (item: Item) => item.kind === "user" || item.kind === "waiting" || item.kind === "sending";

/** What Her sent that has words (a message, files, a question, a card); null for the rest. */
const sentText = (item: Item): string | null =>
  item.kind === "bot" || item.kind === "question" ? item.text : item.kind === "attachment" || item.kind === "card" ? (item.text ?? "") : null;

/**
 * The conversation's items as turns, and which turn each item's row belongs to. A turn starts at the owner's message
 * (messages in a row before Her answered are one turn), or at a routine's report (its first item from a run the turn
 * isn't). Items before the first turn belong to it.
 */
export function herTurns(items: readonly Item[]): { turns: HerTurn[]; turnOf: Map<string, number> } {
  const turns: HerTurn[] = [];
  const turnOf = new Map<string, number>();
  const before: string[] = [];
  // Whether Her said or did anything in the turn yet: the owner's next message then starts another.
  let answered = false;
  const start = (item: Item, o: { routine?: string; run?: string }) => {
    turns.push({ key: item.key, at: item.ts, ...o, prompt: "", images: 0, files: 0, reply: "", failed: false });
    answered = false;
    if (turns.length === 1) for (const k of before) turnOf.set(k, 0);
  };
  for (const item of items) {
    const source = "source" in item ? item.source : undefined;
    if (own(item) && (answered || !turns.at(-1)?.promptKey)) start(item, {});
    else if (source && source.run_id !== turns.at(-1)?.run) start(item, { routine: source.name, run: source.run_id });
    const t = turns.at(-1);
    if (!t) {
      before.push(item.key);
      continue;
    }
    turnOf.set(item.key, turns.length - 1);
    if (item.kind === "user" || item.kind === "waiting" || item.kind === "sending") {
      t.promptKey ??= item.key;
      if (t.prompt === "") t.prompt = opening(item.text);
      t.images += item.kind === "waiting" ? 0 : item.images.length;
      t.files += item.files.length;
      continue;
    }
    if (item.kind === "onboarding") continue;
    answered = true;
    if (item.kind === "failure") {
      t.failed = true;
      t.failure = item.error.kind;
      continue;
    }
    const text = sentText(item);
    if (text === null) continue;
    t.failed = false;
    t.failure = undefined;
    if (text.trim() !== "") t.reply = opening(text);
  }
  return { turns, turnOf };
}
