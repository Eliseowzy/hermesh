import { useEffect } from "react";
import type { Store } from "./store";

// How the window lays itself out as it narrows. The conversation keeps at
// least `conversationMin`; what is beside it gives way, the right side
// first: the info card goes (its room is kept no longer), then the sidebar.
// Whether the sidebar shows or is hidden is the person's choice, kept as
// pages change: only a window too narrow changes it. What gave way can
// still be asked for: it then shows over the conversation instead of beside
// it (a peek) until it is put away, or the selection changes.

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

/** What is over the conversation for now, though there is no room for it beside it. */
export type Peek = "sidebar" | "card" | null;

export type Layout = {
  /** The sidebar: beside the conversation, over it for now, or not shown. */
  sidebar: "docked" | "over" | "hidden";
  /** The info card: beside the conversation, over it, or not shown. */
  card: "docked" | "over" | "hidden";
};

/** The layout at the window's width, as the person's choices and the peek have it. */
export function layoutOf(st: Pick<Store, "sidebar" | "inspector" | "peek" | "width"> & { sidebarWidth?: number }): Layout {
  const sw = st.sidebarWidth === undefined ? sidebarWidth : clampSidebarWidth(st.sidebarWidth);
  const width = st.width;
  const sidebarFits = width >= sw + conversationMin;
  const sidebar = sidebarFits ? (st.sidebar ? "docked" : "hidden") : st.peek === "sidebar" ? "over" : "hidden";
  const content = width - (sidebar === "docked" ? sw : 0);
  // The card gives way first: where the expanded sidebar has room, the card has too.
  const cardFits = sidebarFits && content >= conversationMin + cardRoom;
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

/** Shows or hides the sidebar: beside the conversation when there is room (the person's choice, kept), else over it for now. */
export function setSidebar(st: Store, show: boolean) {
  const fits = layoutOf({ ...st, sidebar: true, peek: null }).sidebar === "docked";
  st.set(fits ? { sidebar: show, peek: null } : { peek: show ? "sidebar" : null });
}

/** Shows or hides the info card, the background tasks put away: kept beside the conversation when there is room, else over it for now. */
export function setCard(st: Store, show: boolean) {
  const fits = layoutOf({ ...st, inspector: true, peek: null }).card === "docked";
  st.set(fits ? { inspector: show, peek: null, background: false } : { peek: show ? "card" : null, background: false });
}
