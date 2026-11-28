import assert from "node:assert/strict";
import { describe, it } from "node:test";
import { NAMED_KEY, mapKeyEvent, normalizedPoint } from "./input.ts";

describe("screen input helpers", () => {
  it("maps coordinates inside letterboxed and pillarboxed viewports", () => {
    // 16:10 video (640x400) inside a square 400x400 container -> fitted height is 250, top margin is 75.
    const rect = { left: 100, top: 50, width: 400, height: 400 };
    assert.equal(normalizedPoint(200, 60, rect, 640, 400, false), null);
    const center = normalizedPoint(300, 250, rect, 640, 400, false);
    assert.ok(center);
    assert.ok(Math.abs(center.x - 0.5) < 1e-6);
    assert.ok(Math.abs(center.y - 0.5) < 1e-6);

    const clamped = normalizedPoint(90, 60, rect, 640, 400, true);
    assert.deepEqual(clamped, { x: 0, y: 0 });
  });

  it("maps printable text, named keys, shortcuts, and paste sentinel", () => {
    assert.deepEqual(mapKeyEvent({ key: "A", metaKey: false, altKey: false, ctrlKey: false, shiftKey: true }), {
      kind: "text",
      text: "A",
    });

    assert.deepEqual(mapKeyEvent({ key: "Enter", metaKey: false, altKey: false, ctrlKey: false, shiftKey: false }), {
      kind: "key",
      key: NAMED_KEY.RETURN,
      command: false,
      option: false,
      control: false,
      shift: false,
    });

    assert.deepEqual(mapKeyEvent({ key: "c", metaKey: true, altKey: false, ctrlKey: false, shiftKey: false }), {
      kind: "key",
      character: "c",
      command: true,
      option: false,
      control: false,
      shift: false,
    });

    assert.deepEqual(mapKeyEvent({ key: "v", metaKey: true, altKey: false, ctrlKey: false, shiftKey: false }), {
      kind: "paste",
    });
    assert.equal(mapKeyEvent({ key: "Meta", metaKey: true, altKey: false, ctrlKey: false, shiftKey: false }), null);
    assert.equal(mapKeyEvent({ key: "a", metaKey: false, altKey: false, ctrlKey: false, shiftKey: false, isComposing: true }), null);
  });
});
