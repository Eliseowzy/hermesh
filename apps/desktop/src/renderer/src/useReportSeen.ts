import { SeenTracker } from "@hermesh/core";
import type { Session } from "@hermesh/proto/session";
import { useEffect, useRef } from "react";
import { sessions as sessionApi } from "./api";

/** Tells the session's machine once the owner has seen how the turn of the session in front ended. */
export function useReportSeen(inFront: Session | undefined) {
  const tracker = useRef(new SeenTracker());
  useEffect(() => tell(tracker.current.view(inFront, performance.now())), [inFront]);
  useEffect(() => {
    let x = NaN;
    let y = NaN;
    const input = () => tell(tracker.current.input(performance.now()));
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
  }, []);
}

function tell(seen: { sessionId: string; turns: number } | undefined) {
  if (!seen) return;
  void sessionApi.markSessionsSeen({ sessions: [seen] }).catch(() => {
    // Nothing to tell the owner: it is read here, and told again when they open the session next.
  });
}
