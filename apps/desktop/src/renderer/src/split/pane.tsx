import { createContext, useContext, useEffect, useMemo, useRef, useSyncExternalStore, type PointerEvent as ReactPointerEvent, type ReactNode, type RefObject } from "react";
import { createPortal } from "react-dom";
import { useTranslation } from "react-i18next";
import { SessionStatus, type Session } from "@hermesh/proto/session";
import { displayTitle } from "@hermesh/core";
import { SessionLogo } from "../her/ChannelMark";
import { Icon } from "../icons";
import type { Peek } from "../layout";
import { syncRunningAnimations } from "../runningSync";
import { sharedSession } from "../share/model";
import { Ctx, showsPanes, StoreRefCtx, useStore, useStoreRef, type Store } from "../store";
import { windowKind } from "../windowKind";
import { dragSessionTitle, moveByTitle } from "./dragSession";
import type { Pane, PaneSelection } from "./model";
import { ownerMin, type Side } from "./room";

// A pane of the split session area, as the pages in it see the window. Its store is the window's, but for what is the
// pane's own: what it shows, its info card, and its background tasks. So a page asks `useStore()` in a pane as in a
// window with one. With one pane that is the window's store itself, and nothing here changes it.

/** Under this width (px) a pane's bar keeps only the title, the state, ⋯, the side panel's button and close. */
export const narrowPane = 560;
/** From this width on, a page of Her's has room for its own panel beside the conversation; in a smaller pane the panel covers it. */
export const roomyPane = 880;

/** What the window keeps once when it has one pane, and each session's pane for itself while split. */
type PaneUI = { peek: Peek; background: boolean; bgTask: string | null };
const none: PaneUI = { peek: null, background: false, bgTask: null };
// By session, which is in one pane at most: moved to another pane, it takes them along.
const uis = new Map<string, PaneUI>();
const listeners = new Set<() => void>();
const subscribe = (l: () => void) => (listeners.add(l), () => void listeners.delete(l));

export const paneUI = (session: string): PaneUI => uis.get(session) ?? none;
export function setPaneUI(session: string, patch: Partial<PaneUI>) {
  uis.set(session, { ...paneUI(session), ...patch });
  for (const l of listeners) l();
}
/** Those of the sessions whose pane has its background tasks open. */
export function useBackgrounds(sessions: readonly string[]): string[] {
  const now = useSyncExternalStore(subscribe, () => sessions.map((s) => (paneUI(s).background ? "1" : "0")).join(""));
  return sessions.filter((_, i) => now[i] === "1");
}

export const sessionIn = (show: PaneSelection): string => (show.kind === "session" ? show.id : "");

/** The store as a pane's page sees it. */
export function usePaneStore(st: Store, pane: Pane, split: boolean): Store {
  const { id, show } = pane;
  const session = sessionIn(show);
  const ui = useSyncExternalStore(subscribe, () => paneUI(session));
  const { set, showInPane } = st;
  // Stable while the pane shows the same, as the window's are: effects depend on them.
  const own = useMemo(
    () => ({
      set: ({ selection, peek, background, bgTask, ...rest }: Parameters<Store["set"]>[0]) => {
        const mine: Partial<PaneUI> = {};
        const window: Parameters<Store["set"]>[0] = rest;
        // The sidebar over the panes is the window's; the info card over a pane, the pane's.
        if (peek !== undefined) {
          mine.peek = peek === "card" ? peek : null;
          window.peek = peek === "sidebar" ? peek : null;
        }
        if (background !== undefined) mine.background = background;
        if (bgTask !== undefined) mine.bgTask = bgTask;
        if (Object.keys(mine).length > 0) setPaneUI(session, mine);
        // A page that is no pane's (Her, the overview) covers them all, as from the sidebar. What closes a pane says so (leaveSession).
        if (selection && showsPanes(selection)) showInPane(id, selection);
        else if (selection) window.selection = selection;
        if (Object.keys(window).length > 0) set(window);
      },
      select: (sessionId: string) => showInPane(id, { kind: "session", id: sessionId }),
    }),
    [id, session, set, showInPane],
  );
  return useMemo(
    () => (split ? { ...st, ...own, cardFloats: true, selection: show, peek: st.peek === "sidebar" ? st.peek : ui.peek, background: ui.background, bgTask: ui.bgTask } : st),
    [st, own, split, show, ui],
  );
}

export type PaneInfo = {
  id: string;
  /** The pane keys act on and typing goes to: always, with one. */
  active: boolean;
  /** One of several. */
  split: boolean;
  /** Not in view for now, for the panel beside another one or an enlarged one (still mounted). */
  away: boolean;
  narrow: boolean;
  roomy: boolean;
  root: RefObject<HTMLElement | null>;
  /** What of this pane's session has the window's one place at the right. */
  side: Side["kind"] | null;
  /** What the panes keep beside a panel there, together (px). */
  room: number;
  /** Where that panel goes: beside the panes. */
  slot: HTMLElement | null;
};
const alone: PaneInfo = { id: "", active: true, split: false, away: false, narrow: false, roomy: true, root: { current: null }, side: null, room: ownerMin, slot: null };
const PaneCtx = createContext<PaneInfo>(alone);

/** The pane this is in; outside of one, as if it had the window. */
export const usePane = (): PaneInfo => useContext(PaneCtx);

/** Whether the pane is the one keys act on, for handlers on the whole window. */
export function usePaneActive(): { readonly current: boolean } {
  const { active } = usePane();
  const ref = useRef(active);
  ref.current = active;
  return ref;
}

/** A pane's info card is over it, and goes with a press elsewhere or Esc, as a menu does. */
export function useFloatingCard(open: boolean, close: () => void) {
  const latest = useRef(close);
  latest.current = close;
  useEffect(() => {
    if (!open) return;
    const down = (e: PointerEvent) => {
      if (!(e.target as Element).closest(".insp-col, [data-testid=toolbar-info-btn], [role=menu], [role=dialog]")) latest.current();
    };
    const esc = (e: KeyboardEvent) => e.key === "Escape" && !e.defaultPrevented && latest.current();
    document.addEventListener("pointerdown", down);
    document.addEventListener("keydown", esc);
    return () => {
      document.removeEventListener("pointerdown", down);
      document.removeEventListener("keydown", esc);
    };
  }, [open]);
}

export function PaneProvider({ info, store, children }: { info: PaneInfo; store: Store; children: ReactNode }) {
  const windowRef = useStoreRef();
  const ref = useRef(store);
  ref.current = store;
  return (
    <PaneCtx.Provider value={info}>
      <StoreRefCtx.Provider value={info.split ? ref : windowRef}>
        <Ctx.Provider value={store}>{children}</Ctx.Provider>
      </StoreRefCtx.Provider>
    </PaneCtx.Provider>
  );
}

/** A panel at a session's right: in its page with one pane, beside all the panes while split. */
export function Beside({ children }: { children: ReactNode }) {
  const { split, slot } = usePane();
  if (!split) return children;
  return slot && createPortal(children, slot);
}

/** Whose panel it is, in its heading while split: another pane may be the current one. */
export function PanelOwner({ session }: { session: string }) {
  const st = useStore();
  const { split } = usePane();
  const s = split ? (st.sessions.find((x) => x.sessionId === session) ?? sharedSession(st.sharing, session)?.session) : undefined;
  if (!s) return null;
  const title = displayTitle(s);
  return (
    <span className="sfp-owner" title={title}>
      <SessionLogo s={s} size={14} />
      <span>{title}</span>
    </span>
  );
}

/** A session's state in its pane's bar while split: waiting for the owner, or running. */
export function PaneState({ s, running }: { s: Session; running: boolean }) {
  const { t } = useTranslation("common");
  const { split } = usePane();
  const dots = useRef<HTMLSpanElement>(null);
  const waits = s.status === SessionStatus.WAITING_INPUT;
  const runs = split && running && !waits;
  useEffect(() => {
    if (runs && dots.current) syncRunningAnimations(dots.current);
  }, [runs]);
  if (split && waits) return <span className="dot-w" role="img" aria-label={t("status.waiting")} title={t("status.waiting")} />;
  if (!runs) return null;
  return (
    <span ref={dots} className="run-dots" role="img" aria-label={t("status.running")} title={t("status.running")}>
      <i aria-hidden="true" />
      <i aria-hidden="true" />
      <i aria-hidden="true" />
    </span>
  );
}

/** Drags the pane's session by its title, while split: to another side, another pane or a window of its own. Alone, the title moves the window. */
export function useTitleDrag(session: string | undefined): ((e: ReactPointerEvent<HTMLElement>) => void) | undefined {
  const store = useStoreRef();
  const { split } = usePane();
  if (!session) return undefined;
  return split ? (e) => dragSessionTitle(e, store, session) : moveByTitle;
}

/** Her's bar names no conversation; while split it does, as the others do. */
export function PaneTitle({ s, running }: { s: Session; running: boolean }) {
  const { split } = usePane();
  const drag = useTitleDrag(s.sessionId);
  if (!split) return null;
  const title = displayTitle(s);
  return (
    <div className="ctitle" onPointerDown={drag}>
      <span className="ctitle-logo">
        <SessionLogo s={s} size={16} />
      </span>
      <h2 title={title}>{title}</h2>
      <PaneState s={s} running={running} />
    </div>
  );
}

/** The bar's last button while split. */
export function ClosePane() {
  const { t } = useTranslation("session");
  const st = useStore();
  const { split, id } = usePane();
  if (!split) return null;
  return (
    <button type="button" className="tb" data-close-pane title={t("split.close")} aria-label={t("split.close")} onClick={() => st.closePane(id)}>
      <Icon name="x" />
    </button>
  );
}

/** Where else the pane's session can be opened from its ⋯: a window of its own, and from one the main window. */
export function useOtherWindows(session: string): { ownWindow?: () => void; mainWindow?: () => void } {
  const st = useStore();
  const { split, id } = usePane();
  return {
    ownWindow: windowKind === "main" || split ? () => window.hermesh?.openSessionWindow(session) : undefined,
    mainWindow:
      windowKind === "session"
        ? () => {
            window.hermesh?.showInMain({ session });
            if (split) st.closePane(id);
            else setTimeout(() => window.close(), 0);
          }
        : undefined,
  };
}
