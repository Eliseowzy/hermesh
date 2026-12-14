/**
 * The Lightbox's view of a picture (docs/image-viewer.md §2, §3): `s` CSS px per picture pixel, the picture's
 * top-left at (`x`, `y`) in the stage. Fit shows all of it within the stage's margins; it never enlarges a small
 * picture, but a vector (a diagram) grows to fill the stage. A side that fits is centred, a side that does not keeps
 * its edges at the stage's. The least scale is fit, or 100% for a vector fit above it.
 */
export type Size = { w: number; h: number };
export type View = { s: number; x: number; y: number };
export type Point = { x: number; y: number };

export const MAX_SCALE = 8;
/** Fit's margin: room for the previous/next buttons at the sides. */
export const FIT_INSET: Size = { w: 64, h: 20 };
const STEPS = [0.1, 0.25, 1 / 3, 0.5, 2 / 3, 0.75, 1, 1.25, 1.5, 2, 3, 4, 5, 6, 8];

export function fitScale(img: Size, stage: Size, vector = false): number {
  return Math.max(0.01, Math.min(vector ? MAX_SCALE : 1, (stage.w - 2 * FIT_INSET.w) / img.w, (stage.h - 2 * FIT_INSET.h) / img.h));
}

export const minScale = (fit: number): number => Math.min(fit, 1);

const clampAxis = (pos: number, len: number, room: number) => (len <= room ? (room - len) / 2 : Math.min(0, Math.max(room - len, pos)));

export function clampView(v: View, img: Size, stage: Size): View {
  return { s: v.s, x: clampAxis(v.x, img.w * v.s, stage.w), y: clampAxis(v.y, img.h * v.s, stage.h) };
}

export const fitView = (img: Size, stage: Size, vector = false): View => clampView({ s: fitScale(img, stage, vector), x: 0, y: 0 }, img, stage);

/** Scale to `next` (kept within the least scale and 800%), the picture's pixel under `at` staying under it. */
export function zoomAt(v: View, next: number, at: Point, img: Size, stage: Size, vector = false): View {
  const s = Math.max(minScale(fitScale(img, stage, vector)), Math.min(MAX_SCALE, next));
  const k = s / v.s;
  return clampView({ s, x: at.x - (at.x - v.x) * k, y: at.y - (at.y - v.y) * k }, img, stage);
}

export const panBy = (v: View, dx: number, dy: number, img: Size, stage: Size): View => clampView({ s: v.s, x: v.x - dx, y: v.y - dy }, img, stage);

/** Which sides of the picture are larger than the stage, and so move. */
export const overflow = (v: View, img: Size, stage: Size) => ({ x: img.w * v.s > stage.w + 0.5, y: img.h * v.s > stage.h + 0.5 });

/** ⌘+ / ⌘−: the next step of the ladder (fit among them), at most 800% and at least the least scale. */
export function stepUp(s: number, fit: number): number {
  return Math.min(MAX_SCALE, ...[...STEPS, fit].filter((t) => t > s * 1.01));
}

export function stepDown(s: number, fit: number): number {
  return Math.max(minScale(fit), ...[...STEPS, fit].filter((t) => t < s / 1.01));
}

/** A double-click: from fit to 100% (twice fit when fit is 100% or more); from anywhere else back to fit. */
export const doubleClickScale = (s: number, fit: number): number => (Math.abs(s - fit) > 0.001 ? fit : fit < 1 ? 1 : Math.min(MAX_SCALE, fit * 2));

/** A wheel's distance in CSS px: lines are 16px, pages the stage. */
export function wheelPixels(e: { deltaX: number; deltaY: number; deltaMode: number }, stage: Size): Point {
  const k = e.deltaMode === 1 ? { x: 16, y: 16 } : e.deltaMode === 2 ? { x: stage.w, y: stage.h } : { x: 1, y: 1 };
  return { x: e.deltaX * k.x, y: e.deltaY * k.y };
}

/** A pinch (or ⌘ + wheel) step's factor: a pinch's small deltas zoom smoothly, a mouse notch about ×1.6. */
export const wheelZoomFactor = (deltaY: number): number => Math.exp(-Math.max(-60, Math.min(60, deltaY)) * 0.008);

/** After the stage changes size: fit stays fit; any other scale keeps the pixel at the stage's centre there. */
export function resizeView(v: View, fitted: boolean, img: Size, from: Size, to: Size, vector = false): View {
  if (fitted) return fitView(img, to, vector);
  const cx = (from.w / 2 - v.x) / v.s;
  const cy = (from.h / 2 - v.y) / v.s;
  return clampView({ s: v.s, x: to.w / 2 - cx * v.s, y: to.h / 2 - cy * v.s }, img, to);
}

/** An overlay scroller's thumb along one side: where it starts and how long it is, at least 32px. */
export function scrollerThumb(pos: number, len: number, room: number): { start: number; size: number } {
  const size = Math.max(32, (room * room) / len);
  const travel = room - size;
  const t = len > room ? -pos / (len - room) : 0;
  return { start: travel * t, size };
}

/** Dragging a thumb by `d` px moves the picture by this much. */
export const scrollerToPan = (d: number, len: number, room: number): number => {
  const size = Math.max(32, (room * room) / len);
  return room > size ? (d * (len - room)) / (room - size) : 0;
};
