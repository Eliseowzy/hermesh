import type { SessionReadState } from "@hermesh/core";

// What the main window and sessions' own windows share through localStorage. Each writes only what changed in it, over
// what is there now, and takes in what the others wrote as it is told of it (the `storage` event, which a window
// never gets for its own writes). Kept free of runtime imports so Node's strip-only test runner runs its tests.

type Json = Record<string, unknown>;

function parse(raw: string | null): Json {
  try {
    const v: unknown = JSON.parse(raw ?? "{}");
    return v && typeof v === "object" && !Array.isArray(v) ? (v as Json) : {};
  } catch {
    return {};
  }
}

/** A stored object with some of its keys changed, the others as they are. */
export function withKeys(raw: string | null, changes: Json): string {
  return JSON.stringify({ ...parse(raw), ...changes });
}

/** Which of these keys a write to a stored object changed. */
export function changedKeys<K extends string>(keys: readonly K[], before: string | null, after: string | null): K[] {
  const [a, b] = [parse(before), parse(after)];
  return keys.filter((k) => JSON.stringify(a[k]) !== JSON.stringify(b[k]));
}

/**
 * What two windows have read, together: of each session, the more turns. New sessions are taken in only up to `max`
 * (core's own bound, past which it forgets some): one window would otherwise forget what another puts back, for ever.
 */
export function mergeReadState(own: SessionReadState | null, other: SessionReadState | null, max = 2000): SessionReadState | null {
  if (!own || !other) return own ?? other;
  const seenTurns = { ...own.seenTurns };
  let count = Object.keys(seenTurns).length;
  let changed = false;
  for (const [id, turns] of Object.entries(other.seenTurns)) {
    const cur = seenTurns[id];
    if (cur === undefined ? count >= max : turns <= cur) continue;
    if (cur === undefined) count++;
    seenTurns[id] = turns;
    changed = true;
  }
  return changed ? { baselineMs: own.baselineMs, seenTurns } : own;
}
