import { useSyncExternalStore } from "react";
import type { AttachmentRef, ModelSelection } from "@hermesh/proto/session";
import { language } from "@hermesh/core";
import { sessions } from "../../api";
import type { Quote } from "../../quoting";
import { sessionDraftKey } from "../draftMemory";

// What this window keeps of each session's side chat (docs/side-chat.md §10), by the session it belongs to: what the
// next question quotes, the model chosen, and questions on their way. The conversation itself is its machine's.

export type SideQuestion = { text: string; attachments: AttachmentRef[]; quotes: Quote[] };
/** A question sent: shown until the conversation has it, by the run it became. */
type Sent = SideQuestion & { id: number; run: string };

export type SideState = {
  /** The side chat's session, from this window opening it until the session tells of it (Session.sideChat). */
  id: string;
  quotes: Quote[];
  /** Chosen here for the next question. */
  sel: ModelSelection | null;
  sent: Sent[];
  /** Grows each time its box is to have the keyboard. */
  focus: number;
  last: Promise<unknown>;
  rev: number;
};

const states = new Map<string, SideState>();
const listeners = new Set<() => void>();
let ids = 0;

function stateOf(main: string): SideState {
  let s = states.get(main);
  if (!s) states.set(main, (s = { id: "", quotes: [], sel: null, sent: [], focus: 0, last: Promise.resolve(), rev: 0 }));
  return s;
}

function patch(main: string, p: Partial<SideState>) {
  const s = stateOf(main);
  Object.assign(s, p);
  s.rev++;
  for (const l of listeners) l();
}

export function useSideState(main: string): SideState {
  const s = stateOf(main);
  useSyncExternalStore(
    (l) => (listeners.add(l), () => listeners.delete(l)),
    () => s.rev,
  );
  return s;
}

/** Where what is written in its box and not sent yet is kept (draftMemory.ts). */
export const sideDraftKey = (main: string) => sessionDraftKey(`${main}:side`);

export const setSideQuotes = (main: string, quotes: Quote[]) => patch(main, { quotes });
export const setSideModel = (main: string, sel: ModelSelection) => patch(main, { sel });
export const focusSide = (main: string) => patch(main, { focus: stateOf(main).focus + 1 });
export const forgetSide = (main: string) => patch(main, { id: "", quotes: [], sel: null, sent: [] });

/** The session tells of its side chat: from now on what it says is what there is, none when another device cleared it. */
export const sideTold = (main: string) => stateOf(main).id && patch(main, { id: "" });

/** Those the conversation has by now are not shown twice. */
export function settleSent(main: string, runs: ReadonlySet<string>) {
  const s = stateOf(main);
  const left = s.sent.filter((q) => !q.run || !runs.has(q.run));
  if (left.length !== s.sent.length) patch(main, { sent: left });
}

/**
 * Asks in the session's side chat, which the first question makes. Questions go out one after another. One that
 * could not be sent is thrown, no longer shown as sent.
 */
export async function askSide(main: string, known: string, q: SideQuestion): Promise<void> {
  const s = stateOf(main);
  const id = ++ids;
  const job = s.last.then(async () => {
    let side = known || s.id;
    if (!side) patch(main, { id: (side = (await sessions.openSideChat({ parentSessionId: main })).session?.sessionId ?? "") });
    return sessions.dispatchMessage({
      sessionId: side,
      text: q.text,
      attachments: q.attachments,
      quotes: q.quotes.map((x) => ({ itemId: x.ref, own: x.own, text: x.text, partial: x.partial, note: x.note ?? "", mark: x.mark === true })),
      modelSelection: s.sel ?? undefined,
      locale: language(),
    });
  });
  const last = job.catch(() => {
    // Thrown below, to the one who asked; the next question goes all the same.
  });
  patch(main, { sent: [...s.sent, { ...q, id, run: "" }], last });
  try {
    const res = await job;
    patch(main, { sent: s.sent.map((x) => (x.id === id ? { ...x, run: res.run?.runId ?? "" } : x)) });
  } catch (e) {
    patch(main, { sent: s.sent.filter((x) => x.id !== id) });
    throw e;
  }
}
