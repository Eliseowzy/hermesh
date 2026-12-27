import type { SectionNewTarget } from "@hermesh/core";

// The session area split into panes: columns, each of one or two rows, four panes at most. Every session is
// in one pane at most. All of it is plain data changed by pure functions; the store keeps it (store.tsx).

export const maxPanes = 4;
export const maxRows = 2;
/** The least a pane takes (px). */
export const paneMinWidth = 400;
export const paneMinHeight = 360;

export type PaneSelection = { kind: "session"; id: string } | ({ kind: "newSession" } & SectionNewTarget);
/** share: its part of the column's height, or the column's of the area's width, relative to its neighbours'. */
export type Pane = { id: string; share: number; show: PaneSelection };
export type Column = { share: number; rows: Pane[] };
export type Split = { cols: Column[]; focus: string };
/** Where a session dropped on a pane goes: a new pane on that side, or the pane itself. */
export type DropSide = "left" | "right" | "top" | "bottom" | "center";
export type Rect = { x: number; y: number; width: number; height: number };

const newId = () => `p${Math.random().toString(36).slice(2, 10)}`;
const paneFor = (show: PaneSelection): Pane => ({ id: newId(), share: 1, show });

export const singlePane = (show: PaneSelection = { kind: "newSession" }): Split => {
  const pane = paneFor(show);
  return { cols: [{ share: 1, rows: [pane] }], focus: pane.id };
};
export const panesOf = (s: Split): Pane[] => s.cols.flatMap((c) => c.rows);
export const paneById = (s: Split, id: string): Pane | undefined => panesOf(s).find((p) => p.id === id);
export const focusedPane = (s: Split): Pane => paneById(s, s.focus) ?? panesOf(s)[0]!;
export const paneShowing = (s: Split, sessionId: string): Pane | undefined => panesOf(s).find((p) => p.show.kind === "session" && p.show.id === sessionId);
export const isSplit = (s: Split): boolean => panesOf(s).length > 1;

const same = (a: PaneSelection, b: PaneSelection) => (a.kind === "session" ? b.kind === "session" && a.id === b.id : b.kind === "newSession");
const mapPanes = (s: Split, f: (p: Pane) => Pane): Split => ({ ...s, cols: s.cols.map((c) => ({ ...c, rows: c.rows.map(f) })) });

export const focusPane = (s: Split, id: string): Split => (s.focus === id || !paneById(s, id) ? s : { ...s, focus: id });

/** Shows something in a pane (the focused one unless said); a pane that already shows it is focused instead. */
export function showIn(s: Split, show: PaneSelection, id = s.focus): Split {
  const at = panesOf(s).find((p) => same(p.show, show)) ?? paneById(s, id) ?? focusedPane(s);
  return { ...mapPanes(s, (p) => (p.id === at.id ? { ...p, show } : p)), focus: at.id };
}

/**
 * A session made from what a pane shows (a new session started; a fork, from the session `from`), which took a while:
 * it opens in the pane that shows that now, and the current pane stays so. Undefined when no pane does any more.
 */
export function showMade(s: Split, from: string | null, sessionId: string): Split | undefined {
  const pane = from === null ? panesOf(s).find((p) => p.show.kind === "newSession") : paneShowing(s, from);
  return pane && { ...showIn(s, { kind: "session", id: sessionId }, pane.id), focus: s.focus };
}

function without(s: Split, id: string): Split {
  const cols = s.cols.flatMap((c) => {
    if (!c.rows.some((p) => p.id === id)) return [c];
    const rows = c.rows.filter((p) => p.id !== id).map((p) => ({ ...p, share: 1 }));
    return rows.length ? [{ ...c, rows }] : [];
  });
  return { ...s, cols };
}

/** Closes a pane; the one before it has the focus then. The last pane stays. */
export function closePane(s: Split, id: string): Split {
  const all = panesOf(s);
  const i = all.findIndex((p) => p.id === id);
  if (i < 0 || all.length < 2) return s;
  const next = without(s, id);
  return s.focus === id ? { ...next, focus: panesOf(next)[Math.max(0, i - 1)]!.id } : next;
}

export type Refusal = "same" | "full" | "narrow" | "rows" | "short";

/**
 * Why a session cannot be dropped on that side of a pane, or null when it can. area: the most the panes can have, the
 * sidebar and the panel beside them put away.
 */
export function dropRefusal(s: Split, sessionId: string, paneId: string, side: DropSide, area: { width: number; height: number }): Refusal | null {
  const old = paneShowing(s, sessionId);
  const own = old?.id === paneId;
  if (side === "center") return own ? "same" : null;
  const col = s.cols.find((c) => c.rows.some((p) => p.id === paneId));
  if (!col) return "same";
  const beside = side === "left" || side === "right";
  // A pane on its own side: it moves only out of a column it shares.
  if (own && (col.rows.length < 2 || !beside)) return "same";
  if (panesOf(s).length + (old ? 0 : 1) > maxPanes) return "full";
  if (beside) {
    const oldAlone = old && s.cols.some((c) => c.rows.length === 1 && c.rows[0]!.id === old.id) ? 1 : 0;
    return (s.cols.length - oldAlone + 1) * paneMinWidth > area.width ? "narrow" : null;
  }
  if (col.rows.length - (old && col.rows.includes(old) ? 1 : 0) >= maxRows) return "rows";
  return area.height < maxRows * paneMinHeight ? "short" : null;
}

/** Puts a session on a side of a pane, or in it; one already shown moves (in it: the two change places). */
export function dropSession(s: Split, sessionId: string, paneId: string, side: DropSide): Split {
  const target = paneById(s, paneId);
  if (!target) return s;
  const old = paneShowing(s, sessionId);
  if (side === "center") {
    const show: PaneSelection = { kind: "session", id: sessionId };
    return { ...mapPanes(s, (p) => (p.id === paneId ? { ...p, show } : p.id === old?.id ? { ...p, show: target.show } : p)), focus: paneId };
  }
  const moved: Pane = old ? { ...old, share: 1 } : paneFor({ kind: "session", id: sessionId });
  // Moved out of its own column: beside what is left of it.
  const col = s.cols.find((c) => c.rows.includes(target))!;
  const beside = old?.id === paneId ? col.rows.find((p) => p.id !== paneId) : target;
  if (!beside) return s;
  const rest = old ? without(s, old.id) : s;
  const at = rest.cols.findIndex((c) => c.rows.some((p) => p.id === beside.id));
  const cols = [...rest.cols];
  if (side === "left" || side === "right") {
    cols.splice(side === "left" ? at : at + 1, 0, { share: 1, rows: [moved] });
    return { cols: cols.map((c) => ({ ...c, share: 1 })), focus: moved.id };
  }
  const rows = cols[at]!.rows.map((p) => ({ ...p, share: 1 }));
  cols[at] = { ...cols[at]!, rows: side === "top" ? [moved, ...rows] : [...rows, moved] };
  return { cols, focus: moved.id };
}

/** Lengths by share that add up to total, none under min while the total allows it. */
function lengths(shares: number[], total: number, min: number): number[] {
  const sum = shares.reduce((a, b) => a + b, 0) || 1;
  if (total <= min * shares.length) return shares.map(() => total / shares.length);
  const small = new Set<number>();
  for (;;) {
    const room = total - small.size * min;
    const of = shares.reduce((a, x, i) => a + (small.has(i) ? 0 : x), 0) || sum;
    const out = shares.map((x, i) => (small.has(i) ? min : (x / of) * room));
    const low = out.findIndex((x, i) => !small.has(i) && x < min - 0.01);
    if (low < 0) return out;
    small.add(low);
  }
}

/** Where each pane is in an area of that size, by its id. */
export function paneRects(s: Split, width: number, height: number): Map<string, Rect> {
  const out = new Map<string, Rect>();
  const widths = lengths(s.cols.map((c) => c.share), width, paneMinWidth);
  let x = 0;
  s.cols.forEach((c, i) => {
    const heights = lengths(c.rows.map((p) => p.share), height, paneMinHeight);
    let y = 0;
    c.rows.forEach((p, j) => {
      out.set(p.id, { x, y, width: widths[i]!, height: heights[j]! });
      y += heights[j]!;
    });
    x += widths[i]!;
  });
  return out;
}

/** The widths of the columns, or the heights of a column's rows, as they are now set (from a divider dragged); all alike without. */
export function resizeSplit(s: Split, col: number | null, sizes?: number[]): Split {
  if (col === null) return { ...s, cols: s.cols.map((c, i) => ({ ...c, share: sizes?.[i] ?? 1 })) };
  return { ...s, cols: s.cols.map((c, i) => (i === col ? { ...c, rows: c.rows.map((p, j) => ({ ...p, share: sizes?.[j] ?? 1 })) } : c)) };
}

/** A split read back from storage, or undefined when it is not one. */
export function parseSplit(raw: unknown): Split | undefined {
  const share = (v: unknown) => (typeof v === "number" && Number.isFinite(v) && v > 0 ? v : 1);
  const r = raw as { cols?: unknown; focus?: unknown } | null | undefined;
  if (!r || !Array.isArray(r.cols)) return undefined;
  const ids = new Set<string>();
  const sessions = new Set<string>();
  let news = 0;
  const cols: Column[] = [];
  for (const c of r.cols as { share?: unknown; rows?: unknown }[]) {
    if (!Array.isArray(c?.rows)) return undefined;
    const rows: Pane[] = [];
    for (const p of c.rows as { id?: unknown; share?: unknown; show?: PaneSelection }[]) {
      const show = p?.show;
      if (typeof p?.id !== "string" || ids.has(p.id) || !show) return undefined;
      if (show.kind === "session" ? typeof show.id !== "string" || sessions.has(show.id) : show.kind !== "newSession" || news++ > 0) return undefined;
      if (show.kind === "session") sessions.add(show.id);
      ids.add(p.id);
      rows.push({ id: p.id, share: share(p.share), show });
    }
    if (rows.length === 0 || rows.length > maxRows) return undefined;
    cols.push({ share: share(c.share), rows });
  }
  if (ids.size === 0 || ids.size > maxPanes) return undefined;
  return { cols, focus: typeof r.focus === "string" && ids.has(r.focus) ? r.focus : cols[0]!.rows[0]!.id };
}
