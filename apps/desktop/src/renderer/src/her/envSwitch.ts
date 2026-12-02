import { useEffect, type RefObject } from "react";
import type { Machine } from "@hermesh/proto/local";
import { neighborEnv, swipeArmed } from "./environments";

// Going to the next or previous environment from Her's page (docs/her-env-switch-demo.html): ⇧⌘[ and ⇧⌘], and a
// two-finger swipe on the trackpad, which the conversation follows until it ends. Not on a task's conversation, which
// is one environment's.

/** Until then, the wheel is a switch's momentum still coming in: the new page doesn't take it as a swipe of its own. */
let quietUntil = 0;
/** Which way the page last went by key or swipe, for the next page to come in from that side. */
let entering: { from: "left" | "right"; at: number } | null = null;

/** Once, right after a switch by key or swipe: the side the new environment's conversation comes in from. */
export function takeEntering(): "left" | "right" | null {
  const e = entering;
  entering = null;
  return e && performance.now() - e.at < 1000 ? e.from : null;
}

/** Whether something between `from` and `page` scrolls sideways itself (a code block, a wide table): the wheel is its. */
function scrollsSideways(from: Element | null, page: Element): boolean {
  for (let el = from; el && el !== page; el = el.parentElement) {
    if (el.scrollWidth > el.clientWidth + 1 && /auto|scroll/.test(getComputedStyle(el).overflowX)) return true;
  }
  return false;
}

export function useEnvSwitching(page: RefObject<HTMLElement | null>, envs: Machine[], current: string, choose: (machineId: string) => void, on: boolean) {
  useEffect(() => {
    const el = page.current;
    if (!on || !el) return;
    const go = (step: -1 | 1) => {
      const next = neighborEnv(envs, current, step);
      if (!next) return;
      entering = { from: step > 0 ? "right" : "left", at: performance.now() };
      choose(next.machineId);
    };
    const onKey = (e: KeyboardEvent) => {
      if (!(e.metaKey || e.ctrlKey) || !e.shiftKey || e.altKey) return;
      const step = e.code === "BracketLeft" ? -1 : e.code === "BracketRight" ? 1 : 0;
      if (!step || document.querySelector("[role=dialog]")) return;
      e.preventDefault();
      go(step);
    };
    // The conversation follows the fingers; letting go past the line switches, else it springs back.
    const body = () => el.querySelector<HTMLElement>(".dwrap");
    const paint = (dx: number) => {
      const b = body();
      if (!b) return;
      b.style.transform = dx ? `translateX(${dx}px)` : "";
      b.style.opacity = dx ? String(1 - Math.min(0.5, (Math.abs(dx) / el.clientWidth) * 0.7)) : "";
    };
    let swipe: { dx: number; armed: boolean; end?: number } | null = null;
    const onWheel = (e: WheelEvent) => {
      if (!swipe) {
        if (e.shiftKey || e.ctrlKey || Math.abs(e.deltaX) < 2 || Math.abs(e.deltaX) <= Math.abs(e.deltaY)) return;
        const target = e.target as Element;
        if (target.closest("[role=menu],[role=dialog]") || scrollsSideways(target, el)) return;
      }
      e.preventDefault();
      if (performance.now() < quietUntil) return;
      if (!swipe) {
        swipe = { dx: 0, armed: false };
        const b = body();
        if (b) b.style.transition = "none";
      }
      const s = swipe;
      const raw = s.dx - e.deltaX * (e.deltaMode === 1 ? 16 : 1);
      const can = !!neighborEnv(envs, current, raw < 0 ? 1 : -1);
      s.dx = can ? raw : raw * 0.22;
      s.armed = can && swipeArmed(s.dx, el.clientWidth, s.armed);
      paint(s.dx);
      clearTimeout(s.end);
      // A swipe ends when its wheel stops.
      s.end = window.setTimeout(() => {
        swipe = null;
        if (s.armed) {
          quietUntil = performance.now() + 600;
          go(s.dx < 0 ? 1 : -1);
          return;
        }
        const b = body();
        if (b) b.style.transition = "transform .25s cubic-bezier(.2,.9,.3,1.1), opacity .2s";
        paint(0);
      }, 140);
    };
    window.addEventListener("keydown", onKey);
    el.addEventListener("wheel", onWheel, { passive: false });
    return () => {
      window.removeEventListener("keydown", onKey);
      el.removeEventListener("wheel", onWheel);
      clearTimeout(swipe?.end);
    };
  }, [page, envs, current, choose, on]);
}
