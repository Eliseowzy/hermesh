// Pure pointer-trajectory ("safe triangle") helper for hover menus/cards
// (kept free of DOM globals so Node's strip-only test runner executes it directly).

export type Point = { x: number; y: number };
export type Rect = { left: number; right: number; top: number; bottom: number };

function cross(o: Point, a: Point, b: Point): number {
  return (a.x - o.x) * (b.y - o.y) - (a.y - o.y) * (b.x - o.x);
}

function pointInTriangle(p: Point, a: Point, b: Point, c: Point): boolean {
  const d1 = cross(p, a, b);
  const d2 = cross(p, b, c);
  const d3 = cross(p, c, a);
  const hasNeg = d1 < 0 || d2 < 0 || d3 < 0;
  const hasPos = d1 > 0 || d2 > 0 || d3 > 0;
  return !(hasNeg && hasPos);
}

/**
 * Returns true when the pointer moved from `origin` to `current` along a path
 * heading into `target` (expanded vertically by `padY`), so hovering over an
 * adjacent sidebar row on the way to the card should not immediately swap cards.
 */
export function isMovingTowardRect(
  origin: Point | null | undefined,
  current: Point,
  target: Rect | null | undefined,
  padY = 14,
): boolean {
  if (!origin || !target) return false;
  if (origin.x === current.x && origin.y === current.y) return false;

  const top = target.top - padY;
  const bottom = target.bottom + padY;

  // Card anchored to the right of the sidebar (normal case).
  if (origin.x < target.left) {
    if (current.x <= origin.x) return false;
    return pointInTriangle(
      current,
      origin,
      { x: target.left, y: top },
      { x: target.left, y: bottom },
    );
  }

  // Fallback if card was clamped to the left of the pointer.
  if (origin.x > target.right) {
    if (current.x >= origin.x) return false;
    return pointInTriangle(
      current,
      origin,
      { x: target.right, y: top },
      { x: target.right, y: bottom },
    );
  }

  return false;
}
