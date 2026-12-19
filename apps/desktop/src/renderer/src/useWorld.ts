import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { applyWatch, emptyWorld, mergeSessions, removedSharedSessionIds, type World } from "@hermesh/core";
import { SessionView, type Session } from "@hermesh/proto/session";
import { local } from "./api";
import { forgetKeptProjection } from "./SessionPage";
import { forgetSessionDraft } from "./session/draftMemory";

// What the window knows of the owner's world, as hermeshd pushes it
// (LocalService.Watch, docs/state-sync.md): everything at once, then each
// change as it happens, with no polling. The session list keeps the newest
// page and every change, and older pages as the list scrolls to its end,
// as a chat app keeps its conversations.

/** Sessions per page: more than a sidebar shows. */
export const sessionPage = 50;

export type WorldState = World & {
  /** hermeshd cannot be reached (the watch failed; it is watched again). */
  down: boolean;
  loadingOlder: boolean;
};

export function useWorld(): WorldState & {
  loadOlder: () => void;
  refreshStatus: () => Promise<void>;
  applySessions: (updated: Session[]) => void;
} {
  const [state, setState] = useState<WorldState>({ ...emptyWorld, down: false, loadingOlder: false });
  const current = useRef(state);
  current.current = state;

  useEffect(() => {
    const abort = new AbortController();
    const { signal } = abort;
    (async () => {
      while (!signal.aborted) {
        try {
          for await (const m of local.watch({}, { signal })) {
            const prev = current.current;
            const preview = applyWatch(prev, m);
            const evictedShared = m.sharing ? removedSharedSessionIds(prev.sharing, preview.sharing, preview.machines) : [];
            for (const id of [...m.deletedSessionIds, ...evictedShared]) {
              forgetSessionDraft(id);
              forgetKeptProjection(id);
            }
            setState((s) => {
              const w = s === prev ? preview : applyWatch(s, m);
              return w === s && !s.down ? s : { ...s, ...w, down: false };
            });
          }
        } catch {
          // Watched again below: hermeshd restarted, or this watch fell behind.
          if (!signal.aborted) setState((s) => (s.down ? s : { ...s, down: true }));
        }
        await new Promise((r) => setTimeout(r, 1000));
      }
    })();
    return () => abort.abort();
  }, []);

  const loadOlder = useCallback(async () => {
    const before = current.current.next;
    if (!current.current.loaded || !before || current.current.loadingOlder) return;
    setState((s) => ({ ...s, loadingOlder: true }));
    try {
      const r = await local.listSessions({ limit: sessionPage, before, view: SessionView.BASIC });
      // A reset meanwhile may have moved where older pages go on.
      setState((s) => ({ ...s, sessions: mergeSessions(s.sessions, r.sessions), next: s.next === before ? r.next : s.next, loadingOlder: false }));
    } catch {
      await new Promise((r) => setTimeout(r, 1000)); // then the list may ask again
      setState((s) => ({ ...s, loadingOlder: false }));
    }
  }, []);

  // The status at once, for a step that waits on it (signing in); Watch
  // brings it too, a moment later.
  const refreshStatus = useCallback(async () => {
    try {
      const status = await local.getStatus({});
      setState((s) => ({ ...s, status, down: false }));
    } catch {
      setState((s) => (s.down ? s : { ...s, down: true }));
    }
  }, []);

  const applySessions = useCallback((updated: Session[]) => {
    if (updated.length === 0) return;
    setState((s) => {
      const next = mergeSessions(s.sessions, updated);
      return next === s.sessions ? s : { ...s, sessions: next };
    });
  }, []);

  return useMemo(() => ({ ...state, loadOlder, refreshStatus, applySessions }), [state, loadOlder, refreshStatus, applySessions]);
}
