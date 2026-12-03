import { useEffect } from "react";
import type { Machine } from "@hermesh/proto/local";
import { neighborEnv } from "./environments";

// Going to the next or previous environment from Her's page: ⇧⌘[ and ⇧⌘].
// Not on a task's conversation, which belongs to one environment.

/** Which way the page last went by key, for the next page to come in from that side. */
let entering: { from: "left" | "right"; at: number } | null = null;

/** Once, right after a switch by key: the side the new environment's conversation comes in from. */
export function takeEntering(): "left" | "right" | null {
  const e = entering;
  entering = null;
  return e && performance.now() - e.at < 1000 ? e.from : null;
}

export function useEnvSwitching(envs: Machine[], current: string, choose: (machineId: string) => void, on: boolean) {
  useEffect(() => {
    if (!on) return;
    const onKey = (e: KeyboardEvent) => {
      if (!(e.metaKey || e.ctrlKey) || !e.shiftKey || e.altKey) return;
      const step = e.code === "BracketLeft" ? -1 : e.code === "BracketRight" ? 1 : 0;
      if (!step || document.querySelector("[role=dialog]")) return;
      const next = neighborEnv(envs, current, step);
      if (!next) return;
      e.preventDefault();
      entering = { from: step > 0 ? "right" : "left", at: performance.now() };
      choose(next.machineId);
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, [envs, current, choose, on]);
}
