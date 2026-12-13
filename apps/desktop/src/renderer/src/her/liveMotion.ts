import type { BrowserLiveInputEvent } from "@hermesh/her-protocol";

/** Coalesce unsent motion on a slow connection without changing the scroll target or direction. */
export function mergeLiveMotion(tail: BrowserLiveInputEvent, next: BrowserLiveInputEvent): boolean {
  if (tail.type === "mouse_move" && next.type === "mouse_move") {
    tail.x = next.x;
    tail.y = next.y;
    return true;
  }
  if (tail.type === "wheel" && next.type === "wheel" && tail.x === next.x && tail.y === next.y &&
      Math.sign(tail.delta_x) === Math.sign(next.delta_x) && Math.sign(tail.delta_y) === Math.sign(next.delta_y)) {
    tail.delta_x += next.delta_x;
    tail.delta_y += next.delta_y;
    return true;
  }
  return false;
}
