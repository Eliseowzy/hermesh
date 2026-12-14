import assert from "node:assert/strict";
import { test } from "node:test";
import { mapCanvasPoint } from "./livePoint.ts";

test("remote input excludes both letterbox axes and never rounds outside the viewport", () => {
  const rect = { left: 10, top: 5, width: 320, height: 400 };
  assert.equal(mapCanvasPoint(170, 20, rect, 1280, 800), null);
  assert.equal(mapCanvasPoint(11, 205, rect, 800, 1280), null);
  assert.deepEqual(mapCanvasPoint(170, 205, rect, 1280, 800), { x: 640, y: 400 });
  assert.deepEqual(mapCanvasPoint(329.99, 304.99, rect, 1280, 800), { x: 1279, y: 799 });
  assert.equal(mapCanvasPoint(170, 205, rect, 0, 800), null);
});
