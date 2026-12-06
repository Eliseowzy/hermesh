import { useLayoutEffect, useRef } from "react";
import { SYNCED_RUNNING_ANIMATIONS, syncRunningAnimations } from "./runningSync";
import { onWindowHiddenChange } from "./visibility";

export { syncRunningAnimations };

export function initRunningMotion(): void {
  if (typeof window === "undefined") return;
  onWindowHiddenChange((hidden) => {
    if (!hidden) syncRunningAnimations();
  });
  document.addEventListener(
    "animationstart",
    (e) => {
      if (SYNCED_RUNNING_ANIMATIONS.has(e.animationName) && e.target instanceof Element) {
        syncRunningAnimations(e.target);
      }
    },
    { capture: true, passive: true },
  );
}

/**
 * Sweeps a synchronized specular highlight band across a running title using
 * a sliding feathered window whose inner pseudo-element text counter-translates
 * by the exact inverse transform (`::before` keeps `.stitle`'s `textContent`
 * intact, `100cqi` tracks `.stitle`'s live width for native ellipsis, and
 * `syncRunningAnimations` locks every row to `document.timeline` origin 0).
 */
export function TitleShine({ text }: { text: string }) {
  const ref = useRef<HTMLSpanElement | null>(null);
  const normalized = text.replace(/\s+/g, " ");
  useLayoutEffect(() => {
    if (ref.current) syncRunningAnimations(ref.current);
  }, [normalized]);
  return (
    <span ref={ref} className="shine" aria-hidden="true">
      <i className="shine-win">
        <i className="shine-txt" data-t={normalized} />
      </i>
    </span>
  );
}
