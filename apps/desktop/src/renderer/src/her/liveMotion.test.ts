import assert from "node:assert/strict";
import { test } from "node:test";
import { mergeLiveMotion } from "./liveMotion.ts";

test("unsent movement keeps the last point and respects input boundaries", () => {
  const move = { type: "mouse_move" as const, x: 1, y: 4 };
  assert.ok(mergeLiveMotion(move, { ...move, x: 47, y: 81 }));
  assert.deepEqual(move, { type: "mouse_move", x: 47, y: 81 });
  assert.ok(!mergeLiveMotion(move, { type: "mouse_down", x: 1, y: 2 }));
  assert.ok(!mergeLiveMotion({ type: "key_down", key: "a" }, move));
});

test("wheel deltas accumulate only on the same point and direction", () => {
  const scroll = { type: "wheel" as const, x: 1, y: 1, delta_x: 0, delta_y: 3 };
  assert.ok(mergeLiveMotion(scroll, { ...scroll, delta_y: 4 }));
  assert.ok(!mergeLiveMotion(scroll, { ...scroll, delta_y: -3 }));
  assert.ok(!mergeLiveMotion(scroll, { ...scroll, x: 2 }));
  assert.equal(scroll.delta_y, 7);
});
