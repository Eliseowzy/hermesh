import { useEffect, useLayoutEffect, useRef } from "react";
import { useTranslation } from "react-i18next";
import { isHerConversation } from "@hermesh/core";
import { useSidebarYield } from "../layout";
import { panelOf, setOpen, useOpenPanels } from "../session/files/panel";
import { showsPanes, type Store } from "../store";
import { isSplit, paneMinWidth, panesOf, paneShowing } from "./model";
import { paneUI, sessionIn, setPaneUI, useBackgrounds } from "./pane";
import { ownerMin, sideKey, sideOwner, sideRoom, type Side, type SideBefore } from "./room";

export type SideNow = {
  owner: Side | null;
  /** The pane it belongs to, or the current one. */
  pane: string;
  /** Only that pane shows, for as long as the panel is open. */
  solo: boolean;
  /** The panel has the area to itself. */
  max: boolean;
  /** What the panes keep beside it (px). */
  room: number;
};

const sameSide = (a: Side | null, b: Side | null) => (a && sideKey(a)) === (b && sideKey(b));

/** The window's right side: who has it while the session area is split, the others put away, and what gives way to it (room.ts). */
export function useSide(st: Store): SideNow {
  const { t } = useTranslation("session");
  const { split } = st;
  const panes = panesOf(split);
  const shown = showsPanes(st.selection);
  const many = shown && isSplit(split);
  const sessions = shown ? panes.map((p) => sessionIn(p.show)).filter(Boolean) : [];
  const files = useOpenPanels(sessions);
  // From one pane to several and back, what the window kept for the one is its pane's, and the window's again.
  const lone = isSplit(split) ? "" : sessionIn(panes[0]!.show);
  // Her's page has no such panel.
  const hers = (id: string) => st.sessions.some((s) => s.sessionId === id && isHerConversation(s));
  const wasSplit = useRef({ split: isSplit(split), lone });
  useLayoutEffect(() => {
    const was = wasSplit.current;
    wasSplit.current = { split: isSplit(split), lone };
    if (isSplit(split) && !was.split && (st.background || st.bgTask)) {
      if (was.lone && !hers(was.lone)) setPaneUI(was.lone, { background: st.background, bgTask: st.bgTask });
      st.set({ background: false, bgTask: null });
    } else if (!isSplit(split) && was.split && lone) {
      const { background, bgTask } = paneUI(lone);
      setPaneUI(lone, { peek: null, background: false, bgTask: null });
      if (background) st.set({ background, bgTask });
    }
  });
  const backgrounds = useBackgrounds(sessions);
  // Just split: what the window kept is not handed over yet.
  const handed = many && st.background ? wasSplit.current.lone : "";
  const withBackground = !many ? (st.background ? sessions : []) : handed && sessions.includes(handed) && !hers(handed) ? [handed] : backgrounds;
  const open: Side[] = [
    ...files.open.map((session) => ({ kind: "files" as const, session })),
    ...withBackground.map((session) => ({ kind: "background" as const, session })),
  ];
  const before = useRef<SideBefore>({ owner: null, open: [], sessions: [] });
  const owner = sideOwner(open, before.current);
  const pane = (owner && paneShowing(split, owner.session)?.id) ?? split.focus;
  const max = owner?.kind === "files" && files.max.includes(owner.session);
  const { sidebar, solo } = sideRoom(st, split.cols.length, many && owner ? owner.kind : null, max);
  useSidebarYield(st, sidebar, many);

  const putAway = (s: Side) => {
    if (s.kind === "files") setOpen(panelOf(s.session), false);
    else setPaneUI(s.session, { background: false, bgTask: null });
  };
  const last = useRef<{ owner: Side | null; alone: boolean; said: boolean; panes: number }>({ owner: null, alone: false, said: false, panes: 1 });
  useLayoutEffect(() => {
    const inView = !!owner && before.current.sessions.includes(owner.session);
    before.current = { owner: owner && sideKey(owner), open: open.map(sideKey), sessions };
    const was = last.current;
    const kept = sameSide(was.owner, owner);
    const alone = solo || max;
    last.current = { owner, alone, said: kept && was.said, panes: panes.length };
    if (!many || !owner) return;
    for (const s of open) if (!sameSide(s, owner)) putAway(s);
    // A session dropped in with no room for it beside the panel, or another one chosen while one pane is alone: the
    // panel goes, and the panes are back.
    if (kept && alone && (panes.length > was.panes || (was.alone && split.focus !== pane))) return putAway(owner);
    if (alone && split.focus !== pane) {
      // Just opened, or alone since the window narrowed: its pane is the current one. Not one that came into view open.
      if (!kept && !inView) return putAway(owner);
      st.focusPane(pane);
    }
    if (solo && !last.current.said) {
      last.current.said = true;
      st.show(t("split.putAway", { count: panes.length - 1 }));
    }
  });

  // The window's least size follows the panes, and a session shown alone is found again rather than opened twice.
  const only = shown && lone ? lone : null;
  const cols = split.cols.length;
  const rows = Math.max(...split.cols.map((c) => c.rows.length));
  useEffect(() => window.hermesh?.setWindowPanes({ only, cols, rows }), [only, cols, rows]);

  return { owner: many ? owner : null, pane, solo, max, room: many && !solo ? cols * paneMinWidth : ownerMin };
}
