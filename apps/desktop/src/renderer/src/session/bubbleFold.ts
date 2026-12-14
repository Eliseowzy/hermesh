/** Maximum visible lines for a user message bubble before auto-collapsing. */
export const BUBBLE_MAX_LINES = 6;

/** Cheap pre-check for initial render before DOM layout measurement. */
export function hasExplicitLineOverflow(text: string, maxLines = BUBBLE_MAX_LINES): boolean {
  if (!text) return false;
  let lines = 1;
  for (let i = 0; i < text.length; i++) {
    if (text.charCodeAt(i) === 10) {
      lines++;
      if (lines > maxLines) return true;
    }
  }
  return false;
}

/**
 * True when the measured content height exceeds `maxLines` rendered lines.
 * A quarter-line tolerance absorbs subpixel rounding so an exact `maxLines` message never falsely collapses.
 */
export function exceedsLineLimit(scrollHeight: number, lineHeight: number, maxLines = BUBBLE_MAX_LINES): boolean {
  if (!(lineHeight > 0) || !(scrollHeight > 0)) return false;
  return scrollHeight > lineHeight * (maxLines + 0.25);
}
