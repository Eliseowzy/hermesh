import type { Who } from "./presenceKeys";

export const HER_HINT_SEEN_KEY = "new-session-her-hint-seen";
export const HER_HINT_SHOWS_KEY = "new-session-her-hint-shows";
export const HER_HINT_SENDS_KEY = "new-session-her-hint-sends";
export const HER_HINT_MAX_SHOWS = 3;
export const HER_HINT_MAX_SENDS = 2;

export interface HintStorage {
  getItem(key: string): string | null;
  setItem(key: string, value: string): void;
}

function defaultStorage(): HintStorage | null {
  try {
    return typeof localStorage !== "undefined" ? localStorage : null;
  } catch {
    return null;
  }
}

function readCount(store: HintStorage, key: string): number {
  const raw = store.getItem(key);
  if (!raw) return 0;
  const n = Number.parseInt(raw, 10);
  return Number.isFinite(n) && n > 0 ? n : 0;
}

export interface HerSwitchHintContext {
  hasHer: boolean;
  who: Who;
  agentKnown: boolean;
  agentEmpty: boolean;
  rememberedWho: Who;
}

/** Whether the one-time Scheme B tip for switching to Her should appear on this New Session visit. */
export function shouldShowHerSwitchHint(ctx: HerSwitchHintContext, store: HintStorage | null = defaultStorage()): boolean {
  if (!ctx.hasHer || ctx.who !== "agent" || !ctx.agentKnown || ctx.agentEmpty || ctx.rememberedWho === "her") {
    return false;
  }
  if (!store) return false;
  try {
    if (store.getItem(HER_HINT_SEEN_KEY) === "1") return false;
    if (readCount(store, HER_HINT_SHOWS_KEY) >= HER_HINT_MAX_SHOWS) return false;
    if (readCount(store, HER_HINT_SENDS_KEY) >= HER_HINT_MAX_SENDS) return false;
    return true;
  } catch {
    return false;
  }
}

/** Records one visit where the tip was presented (caller invokes once per eligible visit). */
export function recordHerSwitchHintShown(store: HintStorage | null = defaultStorage()): number {
  if (!store) return 0;
  try {
    const next = readCount(store, HER_HINT_SHOWS_KEY) + 1;
    store.setItem(HER_HINT_SHOWS_KEY, String(next));
    return next;
  } catch {
    return 0;
  }
}

/** Records an Agent session started while the user ignored the tip; after 2 sends, permanently silences it. */
export function recordHerSwitchHintIgnoredSend(store: HintStorage | null = defaultStorage()): number {
  if (!store) return 0;
  try {
    if (store.getItem(HER_HINT_SEEN_KEY) === "1") return HER_HINT_MAX_SENDS;
    const next = readCount(store, HER_HINT_SENDS_KEY) + 1;
    store.setItem(HER_HINT_SENDS_KEY, String(next));
    if (next >= HER_HINT_MAX_SENDS) {
      store.setItem(HER_HINT_SEEN_KEY, "1");
    }
    return next;
  } catch {
    return 0;
  }
}

/** Permanently marks the Her switch tip as learned/dismissed. */
export function markHerSwitchHintSeen(store: HintStorage | null = defaultStorage()): void {
  if (!store) return;
  try {
    store.setItem(HER_HINT_SEEN_KEY, "1");
  } catch {
    // Best-effort persistence.
  }
}
