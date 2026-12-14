import assert from "node:assert/strict";
import { test } from "node:test";
import {
  clampView,
  doubleClickScale,
  fitScale,
  fitView,
  MAX_SCALE,
  overflow,
  panBy,
  resizeView,
  scrollerThumb,
  scrollerToPan,
  stepDown,
  stepUp,
  wheelPixels,
  wheelZoomFactor,
  zoomAt,
} from "./viewport.ts";

const stage = { w: 1000, h: 700 };
const tall = { w: 1206, h: 2622 };
const near = (a: number, b: number, eps = 1e-6) => assert.ok(Math.abs(a - b) <= eps, `${a} ≉ ${b}`);

test("fit shows all of a tall picture within the margins, centred, and never enlarges a small one", () => {
  const s = fitScale(tall, stage);
  near(s, (700 - 40) / 2622);
  const v = fitView(tall, stage);
  near(v.y, (700 - 2622 * s) / 2);
  near(v.x, (1000 - 1206 * s) / 2);
  assert.ok(2622 * s <= 700 - 40 + 1e-9 && 1206 * s <= 1000 - 128);
  assert.equal(fitScale({ w: 120, h: 260 }, stage), 1);
  assert.equal(fitScale({ w: 2400, h: 300 }, stage), (1000 - 128) / 2400);
});

test("a vector grows to fit, may be zoomed out to 100%, and double-clicks to twice fit", () => {
  const small = { w: 200, h: 100 };
  const fit = fitScale(small, stage, true);
  assert.equal(fit, (1000 - 128) / 200);
  assert.equal(fitView(small, stage, true).s, fit);
  assert.equal(zoomAt({ s: fit, x: 0, y: 0 }, 0.01, { x: 0, y: 0 }, small, stage, true).s, 1);
  assert.equal(stepDown(1.5, fit), 1.25);
  assert.equal(stepDown(1, fit), 1);
  assert.equal(doubleClickScale(fit, fit), MAX_SCALE);
  assert.equal(doubleClickScale(2, 1.5), 1.5);
  assert.equal(doubleClickScale(1.5, 1.5), 3);
});

test("a side that fits is centred; a side that does not keeps its edges at the stage's", () => {
  const v = clampView({ s: 1, x: 500, y: 300 }, tall, stage);
  assert.deepEqual(v, { s: 1, x: 0, y: 0 });
  const bottom = clampView({ s: 1, x: -9999, y: -9999 }, tall, stage);
  assert.deepEqual(bottom, { s: 1, x: 1000 - 1206, y: 700 - 2622 });
  const narrow = clampView({ s: 1, x: 37, y: 12 }, { w: 400, h: 2000 }, stage);
  assert.equal(narrow.x, 300);
  assert.equal(narrow.y, 0);
  assert.deepEqual(overflow(narrow, { w: 400, h: 2000 }, stage), { x: false, y: true });
});

test("zooming keeps the picture's pixel under the pointer, within fit and 800%", () => {
  const v = { s: 1, x: -100, y: -900 };
  const at = { x: 420, y: 333 };
  const before = { x: (at.x - v.x) / v.s, y: (at.y - v.y) / v.s };
  const z = zoomAt(v, 2.5, at, tall, stage);
  assert.equal(z.s, 2.5);
  near((at.x - z.x) / z.s, before.x);
  near((at.y - z.y) / z.s, before.y);
  assert.equal(zoomAt(v, 100, at, tall, stage).s, MAX_SCALE);
  assert.equal(zoomAt(v, 0.01, at, tall, stage).s, fitScale(tall, stage));
});

test("panning moves by the wheel's distance and stops at the edges", () => {
  const v = { s: 1, x: 0, y: 0 };
  assert.deepEqual(panBy(v, 0, 120, tall, stage), { s: 1, x: 0, y: -120 });
  assert.deepEqual(panBy(v, -50, -50, tall, stage), v);
  assert.equal(panBy(v, 0, 99999, tall, stage).y, 700 - 2622);
});

test("⌘+ and ⌘− walk the ladder with fit among its steps, from fit to 800%", () => {
  const fit = 0.2517;
  assert.equal(stepUp(fit, fit), 1 / 3);
  assert.equal(stepUp(1 / 3, fit), 0.5);
  assert.equal(stepUp(0.9, fit), 1);
  assert.equal(stepUp(8, fit), 8);
  assert.equal(stepDown(1 / 3, fit), fit);
  assert.equal(stepDown(fit, fit), fit);
  assert.equal(stepDown(1, fit), 0.75);
  assert.equal(stepUp(1, 1), 1.25);
  assert.equal(stepDown(1.25, 1), 1);
});

test("double-click goes from fit to 100% (200% for a small picture), and back to fit from anywhere else", () => {
  assert.equal(doubleClickScale(0.3, 0.3), 1);
  assert.equal(doubleClickScale(1, 1), 2);
  assert.equal(doubleClickScale(1, 0.3), 0.3);
  assert.equal(doubleClickScale(4, 1), 1);
});

test("wheel distances in pixels, lines and pages; zoom factors are smooth for a pinch and bounded for a notch", () => {
  assert.deepEqual(wheelPixels({ deltaX: 3, deltaY: 40, deltaMode: 0 }, stage), { x: 3, y: 40 });
  assert.deepEqual(wheelPixels({ deltaX: 0, deltaY: 3, deltaMode: 1 }, stage), { x: 0, y: 48 });
  assert.deepEqual(wheelPixels({ deltaX: 0, deltaY: 1, deltaMode: 2 }, stage), { x: 0, y: 700 });
  assert.ok(wheelZoomFactor(-4) > 1 && wheelZoomFactor(-4) < 1.05);
  assert.ok(wheelZoomFactor(4) < 1);
  near(wheelZoomFactor(-100), wheelZoomFactor(-60));
  near(wheelZoomFactor(-60) * wheelZoomFactor(60), 1);
});

test("a resized stage keeps fit fit, and keeps the centre's pixel at the centre otherwise", () => {
  const to = { w: 1400, h: 900 };
  assert.deepEqual(resizeView(fitView(tall, stage), true, tall, stage, to), fitView(tall, to));
  const v = { s: 2, x: -800, y: -1500 };
  const r = resizeView(v, false, tall, stage, to);
  assert.equal(r.s, 2);
  near((to.w / 2 - r.x) / 2, (stage.w / 2 - v.x) / 2);
  near((to.h / 2 - r.y) / 2, (stage.h / 2 - v.y) / 2);
});

test("an overlay scroller's thumb tracks the view and dragging it pans in proportion", () => {
  const len = 2622;
  const room = 700;
  const top = scrollerThumb(0, len, room);
  near(top.start, 0);
  near(top.size, (700 * 700) / 2622);
  const end = scrollerThumb(room - len, len, room);
  near(end.start + end.size, room);
  near(scrollerToPan(room - top.size, len, room), len - room);
  assert.equal(scrollerThumb(0, 30000, 700).size, 32);
});
