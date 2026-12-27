import { test } from "node:test";
import assert from "node:assert/strict";
import { aimAt, type Places } from "./dropTarget.ts";
import { dropSession, focusedPane, paneRects, panesOf, paneShowing, singlePane, type Split } from "./model.ts";

const side = 260;
const one = singlePane({ kind: "session", id: "a" });
const paneOf = (s: Split, id: string) => paneShowing(s, id)!.id;
const add = (s: Split, id: string, to: string, at: "left" | "right" | "top" | "bottom") => dropSession(s, id, paneOf(s, to), at);

/** The page with that split, a sidebar 260 wide left of it. */
function page(s: Split, width = 1400, height = 860, hidden: string[] = []): Places {
  const area = { x: side, y: 0, width: width - side, height };
  const rects = paneRects(s, area.width, height);
  return {
    window: { width, height },
    page: null,
    area,
    panes: panesOf(s).filter((p) => !hidden.includes(p.id)).map((p) => ({ id: p.id, rect: { ...rects.get(p.id)!, x: rects.get(p.id)!.x + side } })),
  };
}

test("outside the window, on any side: a window of its own", () => {
  for (const [x, y] of [[1400, 300], [-1, 300], [700, -1], [700, 860]] as const) {
    assert.deepEqual(aimAt(x, y, one, "b", page(one)), { drop: { kind: "window" } });
  }
});

test("a side within 28% of the pane's nearest edge, the middle otherwise", () => {
  const id = focusedPane(one).id;
  const at = page(one);
  const aim = (u: number, v: number) => aimAt(side + 1140 * u, 860 * v, one, "b", at);
  assert.deepEqual(aim(0.9, 0.5), { drop: { kind: "pane", paneId: id, side: "right" }, area: { x: side + 570, y: 0, width: 570, height: 860 }, label: "openRight" });
  assert.equal(aim(0.1, 0.5)?.label, "openLeft");
  assert.deepEqual(aim(0.5, 0.88)?.area, { x: side, y: 430, width: 1140, height: 430 });
  assert.equal(aim(0.5, 0.88)?.label, "openBottom");
  assert.equal(aim(0.2, 0.1)?.label, "openTop");
  assert.equal(aim(0.27, 0.5)?.label, "openLeft");
  assert.deepEqual(aim(0.29, 0.5)?.drop, { kind: "pane", paneId: id, side: "center" });
  assert.equal(aim(0.5, 0.5)?.label, "openHere");
});

test("a new column is as high as the area, whichever of a column's two panes is pointed at", () => {
  const s = add(add(one, "b", "a", "right"), "c", "b", "bottom");
  const aim = aimAt(1790, 640, s, "d", page(s, 1800));
  assert.deepEqual(aim, { drop: { kind: "pane", paneId: paneOf(s, "c"), side: "right" }, area: { x: side + 770 + 385, y: 0, width: 385, height: 860 }, label: "openRight" });
});

test("a session already shown moves, or changes places; on its own pane nothing happens", () => {
  const s = add(one, "b", "a", "right");
  const at = page(s);
  assert.equal(aimAt(side + 10, 400, s, "b", at)?.label, "moveLeft");
  assert.equal(aimAt(side + 285, 400, s, "b", at)?.label, "swap");
  assert.equal(aimAt(side + 285, 400, s, "c", at)?.label, "openInPane");
  assert.equal(aimAt(side + 10, 400, s, "a", at), null);
  assert.equal(aimAt(side + 285, 400, s, "a", at), null);
});

test("a side that cannot be had says why and falls back to the pane itself", () => {
  const two = add(one, "b", "a", "right");
  const narrow = aimAt(side + 5, 400, two, "c", page(two, 1100));
  assert.equal(narrow?.refused, "narrow");
  assert.equal(narrow?.drop?.kind === "pane" && narrow.drop.side, "center");
  const three = add(two, "c", "b", "bottom");
  assert.equal(aimAt(1200, 5, three, "d", page(three))?.refused, "rows");
  assert.equal(aimAt(side + 300, 5, one, "b", page(one, 1400, 700))?.drop?.kind, "pane");
  assert.equal(aimAt(side + 570, 5, one, "b", page(one, 1400, 700))?.refused, "short");
  const four = add(three, "d", "a", "bottom");
  assert.equal(aimAt(side + 5, 100, four, "e", page(four))?.refused, "full");
});

test("panes put away are no target, and a page that covers them opens the session", () => {
  const s = add(one, "b", "a", "right");
  assert.equal(aimAt(1300, 400, s, "c", page(s, 1400, 860, [paneOf(s, "b")])), null);
  const area = { x: side, y: 0, width: 1140, height: 860 };
  const covered: Places = { ...page(s), page: area, panes: [] };
  assert.deepEqual(aimAt(800, 400, s, "c", covered), { drop: { kind: "open" }, area, label: "openHere" });
  assert.equal(aimAt(100, 400, s, "c", covered), null);
});
