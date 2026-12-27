import { SeenTracker } from "@hermesh/core";
import type { Session } from "@hermesh/proto/session";
import { useEffect, useState } from "react";
import { sessions as sessionApi } from "./api";

// The window's input is every tracker's, and one made by it (the click that opens a session makes its page) has it too.
const trackers = new Set<SeenTracker>();
let lastInput = -Infinity;

/** Tells the session's machine once the owner has seen how the turn of a session in view ended. */
export function useReportSeen(inView: Session | undefined) {
  const [tracker] = useState(() => {
    const t = new SeenTracker();
    t.input(lastInput);
    return t;
  });
  useEffect(() => {
    trackers.add(tracker);
    return () => void trackers.delete(tracker);
  }, [tracker]);
  useEffect(() => tell(tracker.view(inView, performance.now())), [tracker, inView]);
}

/** Follows the window's input, from its start. */
export function trackInput() {
  let x = NaN;
  let y = NaN;
  const input = () => {
    lastInput = performance.now();
    for (const t of trackers) tell(t.input(lastInput));
  };
  const move = (e: PointerEvent) => {
    // The page changing under a pointer that rests also makes these.
    const moved = e.screenX !== x || e.screenY !== y;
    const first = Number.isNaN(x);
    x = e.screenX;
    y = e.screenY;
    if (moved && !first) input();
  };
  const opts = { capture: true, passive: true };
  window.addEventListener("pointermove", move, opts);
  for (const type of ["pointerdown", "keydown", "wheel"]) window.addEventListener(type, input, opts);
  return () => {
    window.removeEventListener("pointermove", move, opts);
    for (const type of ["pointerdown", "keydown", "wheel"]) window.removeEventListener(type, input, opts);
  };
}

function tell(seen: { sessionId: string; turns: number } | undefined) {
  if (!seen) return;
  void sessionApi.markSessionsSeen({ sessions: [seen] }).catch(() => {
    // Nothing to tell the owner: it is read here, and told again when they open the session next.
  });
}
