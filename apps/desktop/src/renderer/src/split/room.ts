import { clampSidebarWidth, layoutOf, type SideYield } from "../layout.ts";
import type { Store } from "../store";
import { paneMinWidth } from "./model.ts";

// The session area's right, while it is split: one place for the whole window, which a session's side panel and
// its background tasks take one at a time. Who has it, and what gives way to it.

/** The least a panel there is wide (px): as each has it beside one conversation. */
const panelMin = { files: 360, background: 252 };
/** The least the owner's pane keeps beside the panel once the other panes are put away. */
export const ownerMin = 320;

/** Something of a session's open at the right. */
export type Side = { kind: keyof typeof panelMin; session: string };
export const sideKey = (s: Side) => `${s.kind}:${s.session}`;
/** The right side as it last was, and the sessions the panes showed then. */
export type SideBefore = { owner: string | null; open: readonly string[]; sessions: readonly string[] };

/**
 * Which of what is open has the place: what was just opened, else the one that had it. A session that comes into view
 * with its panel left open did not just open it, and has the place only when no other does.
 */
export function sideOwner(open: readonly Side[], before: SideBefore): Side | null {
  const opened = open.find((s) => !before.open.includes(sideKey(s)) && before.sessions.includes(s.session));
  return opened ?? open.find((s) => sideKey(s) === before.owner) ?? open[0] ?? null;
}

type RoomStore = Pick<Store, "width" | "sidebarWidth" | "sidebar" | "inspector" | "peek"> & Partial<Pick<Store, "sideKept" | "sideInMax" | "areaMin">>;

/**
 * What gives way to a panel beside `cols` columns of panes: the sidebar first, then every pane but the owner's (solo).
 * An enlarged one has the area to itself.
 */
export function sideRoom(st: RoomStore, cols: number, kind: Side["kind"] | null, max: boolean): { sidebar: SideYield; solo: boolean } {
  if (!kind) return { sidebar: null, solo: false };
  if (max) return { sidebar: "max", solo: false };
  const least = panelMin[kind];
  const all = cols * paneMinWidth + least;
  const bar = clampSidebarWidth(st.sidebarWidth);
  // Where even the whole window cannot hold every pane, the sidebar needs to leave room for the owner's only.
  const wanted = st.width < all ? ownerMin + least : all;
  const sidebar = st.width < bar + wanted ? "beside" : null;
  const docked = layoutOf({ ...st, sideYield: sidebar }).sidebar === "docked";
  return { sidebar, solo: st.width - (docked ? bar : 0) < all };
}

/** The sizes of the columns, or of a column's rows, with the divider before the i-th moved, each keeping its least. */
export function moveDivider(sizes: readonly number[], i: number, by: number, min: number): number[] {
  const both = sizes[i - 1]! + sizes[i]!;
  const first = both < 2 * min ? sizes[i - 1]! : Math.min(both - min, Math.max(min, sizes[i - 1]! + by));
  return sizes.map((x, k) => (k === i - 1 ? first : k === i ? both - first : x));
}
