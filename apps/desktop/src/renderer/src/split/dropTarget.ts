import { dropRefusal, isSplit, paneShowing, type DropSide, type Rect, type Refusal, type Split } from "./model.ts";

// Where a session being dragged would go, by where the pointer is. Pure: dragSession.ts reads the page and draws it.

/** How near a pane's edge (of its width or height) is that side; the rest is the pane itself. */
const edge = 0.28;

export type SessionDrop = { kind: "window" } | { kind: "open" } | { kind: "pane"; paneId: string; side: DropSide };
type Side = Exclude<DropSide, "center">;
type Cap = { left: "Left"; right: "Right"; top: "Top"; bottom: "Bottom" };
/** What letting go does, in common.json's sessionDrag. */
export type DropLabel = `${"open" | "move"}${Cap[Side]}` | "openInPane" | "openHere" | "swap";
/** drop: null when letting go does nothing. area: what is marked. refused: why the side pointed at cannot be had. */
export type Aim = { drop: SessionDrop | null; area?: Rect; label?: DropLabel; refused?: Exclude<Refusal, "same"> };
export type Places = {
  window: { width: number; height: number };
  /** The session area while a page that is no pane's covers it (the overview, Her). */
  page: Rect | null;
  /** Where the panes are, and those that show. */
  area: Rect;
  panes: { id: string; rect: Rect }[];
};

const within = (r: Rect, x: number, y: number) => x >= r.x && x < r.x + r.width && y >= r.y && y < r.y + r.height;
export const inWindow = (w: { width: number; height: number }, x: number, y: number) => within({ x: 0, y: 0, ...w }, x, y);

export function aimAt(x: number, y: number, split: Split, sessionId: string, at: Places): Aim | null {
  if (!inWindow(at.window, x, y)) return { drop: { kind: "window" } };
  if (at.page) return within(at.page, x, y) ? { drop: { kind: "open" }, area: at.page, label: "openHere" } : null;
  const pane = at.panes.find((p) => within(p.rect, x, y));
  if (!pane) return null;
  const r = pane.rect;
  const [u, v] = [(x - r.x) / r.width, (y - r.y) / r.height];
  const [side, near] = ([["left", u], ["right", 1 - u], ["top", v], ["bottom", 1 - v]] as [Side, number][]).reduce((a, b) => (b[1] < a[1] ? b : a));
  const shown = !!paneShowing(split, sessionId);
  let refused: Aim["refused"];
  if (near < edge) {
    const no = dropRefusal(split, sessionId, pane.id, side, { width: at.window.width, height: at.area.height });
    if (!no) {
      const cap = (side[0]!.toUpperCase() + side.slice(1)) as Cap[Side];
      return { drop: { kind: "pane", paneId: pane.id, side }, area: half(r, side, at.area), label: `${shown ? "move" : "open"}${cap}` };
    }
    if (no !== "same") refused = no;
  }
  if (dropRefusal(split, sessionId, pane.id, "center", at.area)) return refused ? { drop: null, refused } : null;
  return { drop: { kind: "pane", paneId: pane.id, side: "center" }, area: r, label: shown ? "swap" : isSplit(split) ? "openInPane" : "openHere", refused };
}

/** The half of a pane a session dropped on that side would take; a new column is as high as the area. */
function half(r: Rect, side: Side, area: Rect): Rect {
  if (side === "left" || side === "right") return { x: side === "right" ? r.x + r.width / 2 : r.x, y: area.y, width: r.width / 2, height: area.height };
  return { ...r, y: side === "bottom" ? r.y + r.height / 2 : r.y, height: r.height / 2 };
}
