import { useEffect } from "react";
import type { Store } from "./store";

// How the window lays itself out as it narrows. The conversation keeps at
// least `conversationMin`; what is beside it gives way, the right side
// first: the info card goes (its room is kept no longer), then the sidebar.
// Whether the sidebar shows or is hidden is the person's choice, kept as
// pages change: only a window too narrow changes it. What gave way can
// still be asked for: it then shows over the conversation instead of beside
// it (a peek) until it is put away, or the selection changes.
//
// A panel beside the conversation (Her's files, a session's side panel) can ask for the sidebar's room while it is
// open (docs/her-reading.md §2.3): where the window cannot hold the sidebar, the conversation and the panel at their
// widths, the sidebar gives way, and comes back when the panel goes; an enlarged panel has the window to itself.
// What the person does wins: the sidebar brought back stays while that panel is open, and brought back while a panel
// is enlarged it stays in every enlarged panel, until they put it away there.

/** Widths (px): the sidebar's default and drag bounds, the room the info card keeps on the conversation's right. */
export const sidebarWidth = 288;
export const sidebarMin = 200;
export const sidebarMax = 420;
export const cardRoom = 270;

/** The least a conversation needs: a composer with its controls, and a message column that still reads as one. */
export const conversationMin = 560;

/** Clamp a sidebar width into [sidebarMin, sidebarMax], keeping at least `conversationMin` when a window width is given. */
export function clampSidebarWidth(width: number, windowWidth?: number): number {
  if (!Number.isFinite(width)) return sidebarWidth;
  const max = windowWidth === undefined ? sidebarMax : Math.max(sidebarMin, Math.min(sidebarMax, windowWidth - conversationMin));
  return Math.round(Math.min(max, Math.max(sidebarMin, width)));
}

/** Why the sidebar gives way to a panel beside the conversation: no room for the three, or the panel enlarged. */
export type SideYield = "beside" | "max" | null;

/** Whether a panel beside the conversation has the sidebar give way, as the person's choices have it. */
const yielded = (st: Pick<Store, "sideYield" | "sideKept" | "sideInMax">) => (st.sideYield === "beside" && !st.sideKept) || (st.sideYield === "max" && !st.sideInMax);

/** What a panel of width `panel` beside a conversation of at least `conversation` asks of the sidebar now. */
export function sideYieldFor(st: Pick<Store, "width" | "sidebarWidth">, open: boolean, max: boolean, conversation: number, panel: number): SideYield {
  if (!open) return null;
  if (max) return "max";
  return st.width < clampSidebarWidth(st.sidebarWidth) + conversation + panel ? "beside" : null;
}

/** Tells the window what the panel asks of the sidebar, and that it asks nothing once it goes. on: false where another one speaks for it (in split panes, SplitView). */
export function useSidebarYield(st: Store, want: SideYield, on = true) {
  const { sideYield, set } = st;
  useEffect(() => {
    if (on && sideYield !== want) set(want ? { sideYield: want } : { sideYield: null, sideKept: false });
  }, [on, want, sideYield, set]);
  useEffect(() => (on ? () => set({ sideYield: null, sideKept: false }) : undefined), [on, set]);
}

/** What is over the conversation for now, though there is no room for it beside it. */
export type Peek = "sidebar" | "card" | null;

export type Layout = {
  /** The sidebar: beside the conversation, over it for now, or not shown. */
  sidebar: "docked" | "over" | "hidden";
  /** The info card: beside the conversation, over it, or not shown. */
  card: "docked" | "over" | "hidden";
};

/** The layout at the window's width, as the person's choices and the peek have it. cardFloats: in one of several panes, the card is never beside the conversation. */
export function layoutOf(st: Pick<Store, "sidebar" | "inspector" | "peek" | "width"> & Partial<Pick<Store, "sideYield" | "sideKept" | "sideInMax" | "areaMin">> & { sidebarWidth?: number; cardFloats?: boolean }): Layout {
  const sw = st.sidebarWidth === undefined ? sidebarWidth : clampSidebarWidth(st.sidebarWidth);
  const width = st.width;
  const sidebarFits = width >= sw + (st.areaMin ?? conversationMin);
  const gave = yielded({ sideYield: st.sideYield ?? null, sideKept: !!st.sideKept, sideInMax: !!st.sideInMax });
  const sidebar = sidebarFits ? (st.sidebar && !gave ? "docked" : "hidden") : st.peek === "sidebar" ? "over" : "hidden";
  const content = width - (sidebar === "docked" ? sw : 0);
  // The card gives way first: where the expanded sidebar has room, the card has too.
  const cardFits = !st.cardFloats && sidebarFits && content >= conversationMin + cardRoom;
  const card = cardFits ? (st.inspector ? "docked" : "hidden") : st.peek === "card" ? "over" : "hidden";
  return { sidebar, card };
}

/** Ends a peek once what it showed fits beside the conversation again (where the person's own choice then holds). */
export function usePeekEnd(st: Store) {
  const ended =
    st.peek === "sidebar" ? layoutOf({ ...st, sidebar: true, peek: null }).sidebar === "docked" : st.peek === "card" && layoutOf({ ...st, inspector: true, peek: null }).card === "docked";
  useEffect(() => {
    if (ended) st.set({ peek: null });
  }, [ended, st.set]);
}

/**
 * Shows or hides the sidebar: beside the conversation when there is room (the person's choice, kept), else over it for
 * now. Where a panel had it give way, showing it is kept for that panel (for every enlarged one, when enlarged), and
 * hiding it again gives the room back to the panel.
 */
export function setSidebar(st: Store, show: boolean) {
  const fits = layoutOf({ ...st, sidebar: true, sideYield: null, peek: null }).sidebar === "docked";
  if (!fits) return st.set({ peek: show ? "sidebar" : null });
  if (show && st.sidebar && yielded(st)) return st.set(st.sideYield === "max" ? { sideInMax: true, peek: null } : { sideKept: true, peek: null });
  if (!show && st.sideYield === "max" && st.sideInMax) return st.set({ sideInMax: false, peek: null });
  if (!show && st.sideYield === "beside" && st.sideKept) return st.set({ sideKept: false, peek: null });
  st.set({ sidebar: show, peek: null });
}

/** Shows or hides the info card, the background tasks put away: kept beside the conversation when there is room, else over it for now. */
export function setCard(st: Store & { cardFloats?: boolean }, show: boolean) {
  const fits = layoutOf({ ...st, inspector: true, peek: null }).card === "docked";
  // Over a split pane it takes no place from the background tasks beside the panes.
  if (st.cardFloats) return st.set({ peek: show ? "card" : null });
  st.set(fits ? { inspector: show, peek: null, background: false } : { peek: show ? "card" : null, background: false });
}
