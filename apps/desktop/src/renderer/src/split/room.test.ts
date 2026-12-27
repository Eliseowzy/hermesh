import assert from "node:assert/strict";
import { test } from "node:test";
import { moveDivider, sideOwner, sideRoom, type Side } from "./room.ts";

const at = (width: number, cols: number, more: object = {}) => ({ width, sidebarWidth: 288, sidebar: true, inspector: true, peek: null, areaMin: cols * 400, ...more });

test("sideRoom: nothing gives way without a panel, or while everything fits", () => {
  assert.deepEqual(sideRoom(at(900, 2), 2, null, false), { sidebar: null, solo: false });
  // 288 + 2 × 400 + 360
  assert.deepEqual(sideRoom(at(1448, 2), 2, "files", false), { sidebar: null, solo: false });
  assert.deepEqual(sideRoom(at(1340, 2), 2, "background", false), { sidebar: null, solo: false });
});

test("sideRoom: the sidebar gives way first, then the other panes", () => {
  assert.deepEqual(sideRoom(at(1447, 2), 2, "files", false), { sidebar: "beside", solo: false });
  assert.deepEqual(sideRoom(at(1160, 2), 2, "files", false), { sidebar: "beside", solo: false });
  assert.deepEqual(sideRoom(at(1159, 2), 2, "files", false), { sidebar: null, solo: true });
  // Too narrow for the sidebar, the owner's pane and the panel as well.
  assert.deepEqual(sideRoom(at(960, 2), 2, "files", false), { sidebar: "beside", solo: true });
  // Three columns: the sidebar stays beside the one pane left.
  assert.deepEqual(sideRoom(at(1512, 3), 3, "files", false), { sidebar: null, solo: true });
});

test("sideRoom: the sidebar brought back by the person leaves the other panes no room", () => {
  assert.deepEqual(sideRoom(at(1240, 2, { sideKept: true }), 2, "files", false), { sidebar: "beside", solo: true });
  assert.deepEqual(sideRoom(at(1240, 2, { sidebar: false }), 2, "files", false), { sidebar: "beside", solo: false });
});

test("sideRoom: rows take no width, and an enlarged panel has the area", () => {
  assert.deepEqual(sideRoom(at(1048, 1), 1, "files", false), { sidebar: null, solo: false });
  assert.deepEqual(sideRoom(at(1000, 2), 2, "files", true), { sidebar: "max", solo: false });
});

test("sideOwner: what is opened takes the place; what comes into view open does not", () => {
  const files = (session: string): Side => ({ kind: "files", session });
  const before = { owner: "files:a", open: ["files:a"], sessions: ["a", "b"] };
  assert.deepEqual(sideOwner([files("a")], before), files("a"));
  assert.deepEqual(sideOwner([files("a"), files("b")], before), files("b"));
  assert.deepEqual(sideOwner([files("a"), { kind: "background", session: "a" }], before), { kind: "background", session: "a" });
  assert.deepEqual(sideOwner([files("a"), files("c")], before), files("a"));
  // The owner gone, the one that came into view open has it.
  assert.deepEqual(sideOwner([files("c")], before), files("c"));
  assert.equal(sideOwner([], before), null);
});

test("moveDivider: the two beside it change, each keeping its least", () => {
  assert.deepEqual(moveDivider([500, 500, 600], 1, 60, 400), [560, 440, 600]);
  assert.deepEqual(moveDivider([500, 500, 600], 1, 300, 400), [600, 400, 600]);
  assert.deepEqual(moveDivider([500, 500, 600], 2, -Infinity, 400), [500, 400, 700]);
  // No room to move in.
  assert.deepEqual(moveDivider([300, 300], 1, 50, 400), [300, 300]);
});
