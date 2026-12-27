import assert from "node:assert/strict";
import { test } from "node:test";
import { closePane, dropRefusal, dropSession, focusedPane, paneRects, paneShowing, panesOf, parseSplit, resizeSplit, showIn, showMade, singlePane, type Split } from "./model.ts";

const s = (id: string) => ({ kind: "session" as const, id });
const shape = (x: Split) => x.cols.map((c) => c.rows.map((p) => (p.show.kind === "session" ? p.show.id : "+")));
const at = (x: Split, id: string) => paneShowing(x, id)!.id;
const wide = { width: 2560, height: 1200 };
const two = () => { const a = singlePane(s("a")); return dropSession(a, "b", a.focus, "right"); };
const four = () => { let x = two(); x = dropSession(x, "c", at(x, "a"), "bottom"); return dropSession(x, "d", at(x, "b"), "bottom"); };

test("a session dropped on a side opens there, focused, and the panes there keep their identity", () => {
  const a = singlePane(s("a"));
  const x = dropSession(a, "b", a.focus, "left");
  assert.deepEqual(shape(x), [["b"], ["a"]]);
  assert.equal(at(x, "a"), a.focus);
  assert.equal(focusedPane(x).id, at(x, "b"));
  assert.deepEqual(shape(four()), [["a", "c"], ["b", "d"]]);
});

test("in the middle it replaces what the pane shows; one shown already changes places", () => {
  const x = two();
  assert.deepEqual(shape(dropSession(x, "c", at(x, "a"), "center")), [["c"], ["b"]]);
  assert.deepEqual(shape(dropSession(x, "b", at(x, "a"), "center")), [["b"], ["a"]]);
});

test("a pane moves: out of its column, to another side, never twice", () => {
  const x = four();
  assert.deepEqual(shape(dropSession(x, "c", at(x, "c"), "right")), [["a"], ["c"], ["b", "d"]]);
  assert.deepEqual(shape(dropSession(x, "a", at(x, "b"), "right")), [["c"], ["b", "d"], ["a"]]);
  assert.deepEqual(shape(dropSession(two(), "a", at(two(), "b") ?? "", "right")), [["a"], ["b"]]);
});

test("what cannot be dropped says why", () => {
  const x = two();
  assert.equal(dropRefusal(x, "a", at(x, "a"), "left", wide), "same");
  assert.equal(dropRefusal(x, "a", at(x, "a"), "center", wide), "same");
  assert.equal(dropRefusal(x, "c", at(x, "a"), "left", { width: 1199, height: 800 }), "narrow");
  assert.equal(dropRefusal(x, "c", at(x, "a"), "left", { width: 1200, height: 800 }), null);
  // Moving a pane alone in its column adds no column.
  assert.equal(dropRefusal(x, "b", at(x, "a"), "left", { width: 800, height: 800 }), null);
  assert.equal(dropRefusal(x, "c", at(x, "a"), "top", { width: 2560, height: 719 }), "short");
  const y = four();
  assert.equal(dropRefusal(y, "e", at(y, "a"), "left", wide), "full");
  assert.equal(dropRefusal(y, "e", at(y, "a"), "center", wide), null);
  assert.equal(dropRefusal(y, "d", at(y, "a"), "top", wide), "rows");
  assert.equal(dropRefusal(y, "c", at(y, "c"), "left", wide), null);
});

test("selecting shows it in the focused pane, or focuses the pane that has it", () => {
  const x = two();
  assert.equal(focusedPane(showIn(x, s("a"))).id, at(x, "a"));
  assert.deepEqual(shape(showIn(x, s("c"))), [["a"], ["c"]]);
  const y = showIn(x, { kind: "newSession" });
  const z = showIn(showIn(y, s("a")), { kind: "newSession", projectId: "p" });
  assert.deepEqual(shape(z), [["a"], ["+"]]);
  assert.deepEqual(focusedPane(z).show, { kind: "newSession", projectId: "p" });
});

test("a session made from a pane's opens there, wherever that pane is by then, and the current one stays", () => {
  const start = singlePane();
  const split = dropSession(start, "b", start.focus, "right");
  const x = showMade(split, null, "started")!;
  assert.deepEqual(shape(x), [["started"], ["b"]]);
  assert.equal(x.focus, at(split, "b"));
  // Changed places with another pane while it started.
  const swapped = dropSession(split, "b", start.focus, "center");
  assert.deepEqual(shape(showMade(swapped, null, "started")!), [["b"], ["started"]]);
  assert.deepEqual(shape(showMade(two(), "a", "fork")!), [["fork"], ["b"]]);
  assert.equal(showMade(two(), null, "started"), undefined);
});

test("closing gives the focus to the pane before; the last one stays", () => {
  const x = closePane(two(), at(two(), "b") ?? "");
  assert.equal(panesOf(x).length, 2); // another split's id closes nothing
  const y = two();
  const z = closePane(y, at(y, "b"));
  assert.deepEqual(shape(z), [["a"]]);
  assert.equal(z.focus, at(y, "a"));
  assert.equal(closePane(z, z.focus), z);
});

test("panes fill the area by their shares and keep their least size", () => {
  const x = two();
  assert.deepEqual([...paneRects(x, 952, 800).values()].map((r) => [r.x, r.width, r.height]), [[0, 476, 800], [476, 476, 800]]);
  const y = resizeSplit(x, null, [900, 100]);
  assert.deepEqual([...paneRects(y, 1000, 800).values()].map((r) => r.width), [600, 400]);
  assert.deepEqual([...paneRects(resizeSplit(y, null), 1000, 800).values()].map((r) => r.width), [500, 500]);
  // Too narrow for both: alike.
  assert.deepEqual([...paneRects(y, 600, 800).values()].map((r) => r.width), [300, 300]);
});

test("a split read back is checked", () => {
  const x = four();
  assert.deepEqual(parseSplit(JSON.parse(JSON.stringify(x))), x);
  assert.equal(parseSplit({}), undefined);
  assert.equal(parseSplit({ cols: [{ rows: [] }] }), undefined);
  const twice = JSON.parse(JSON.stringify(two()));
  twice.cols[1].rows[0].show.id = "a";
  assert.equal(parseSplit(twice), undefined);
});
