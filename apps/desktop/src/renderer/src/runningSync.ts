export const SYNCED_RUNNING_ANIMATIONS = new Set(["stitle-glint-go", "stitle-glint-back", "shimmer-sweep", "shimmer-box", "slogo-orbit"]);

export type SyncableAnimation = {
  animationName?: string;
  playState: string;
  timeline: unknown;
  startTime: number | object | null;
};

export type AnimationContainer = {
  getAnimations(options?: { subtree?: boolean }): SyncableAnimation[];
};

/**
 * Anchors active running-row CSS animations (`stitle-glint-*` and `slogo-orbit`)
 * to `document.timeline`'s shared origin (`startTime = 0`) so rows that mount at
 * different times or resume from offscreen/hidden pause stay phase-locked with
 * zero per-frame JS work.
 */
export function syncRunningAnimations(root?: AnimationContainer | null): number {
  const target = root ?? (typeof document !== "undefined" ? (document as unknown as AnimationContainer) : null);
  if (!target || typeof target.getAnimations !== "function") return 0;
  const isDoc = typeof Document !== "undefined" && target instanceof Document;
  const anims = isDoc ? target.getAnimations() : target.getAnimations({ subtree: true });
  let synced = 0;
  for (const anim of anims) {
    const name = "animationName" in anim && typeof anim.animationName === "string" ? anim.animationName : "";
    if (!SYNCED_RUNNING_ANIMATIONS.has(name)) continue;
    if (anim.playState === "paused" || !anim.timeline) continue;
    if (anim.startTime !== 0) anim.startTime = 0;
    synced++;
  }
  return synced;
}
