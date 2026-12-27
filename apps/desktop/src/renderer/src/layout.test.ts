import { test } from "node:test";
import assert from "node:assert/strict";
import { cardRoom, clampSidebarWidth, conversationMin, layoutOf, setCard, setSidebar, sideYieldFor, sidebarMax, sidebarMin, sidebarWidth, type Peek, type SideYield } from "./layout.ts";
import type { Store } from "./store.tsx";

const at = (width: number, peek: Peek = null, sidebar = true, inspector = true, sw?: number) => layoutOf({ width, peek, sidebar, inspector, sidebarWidth: sw });
const both = sidebarWidth + conversationMin + cardRoom; // 1118
const sidebarOnly = sidebarWidth + conversationMin; // 848

test("layoutOf: wide, both sit beside the conversation as the person chose", () => {
  assert.deepEqual(at(1240), { sidebar: "docked", card: "docked" });
  assert.deepEqual(at(both), { sidebar: "docked", card: "docked" });
  assert.deepEqual(at(1240, null, false, false), { sidebar: "hidden", card: "hidden" });
});

test("layoutOf: narrowing, the card gives way first, then the sidebar", () => {
  assert.deepEqual(at(both - 1), { sidebar: "docked", card: "hidden" });
  assert.deepEqual(at(sidebarOnly), { sidebar: "docked", card: "hidden" });
  assert.deepEqual(at(sidebarOnly - 1), { sidebar: "hidden", card: "hidden" });
  assert.deepEqual(at(480), { sidebar: "hidden", card: "hidden" });
});

test("layoutOf: with the sidebar hidden, the card keeps its place while the sidebar would fit", () => {
  assert.deepEqual(at(both - 1, null, false), { sidebar: "hidden", card: "docked" });
  assert.deepEqual(at(sidebarOnly, null, false), { sidebar: "hidden", card: "docked" });
  assert.deepEqual(at(sidebarOnly - 1, null, false), { sidebar: "hidden", card: "hidden" });
});

test("layoutOf: what gave way, asked for, shows over the conversation", () => {
  assert.deepEqual(at(700, "sidebar"), { sidebar: "over", card: "hidden" });
  assert.deepEqual(at(700, "card"), { sidebar: "hidden", card: "over" });
  // A peek also holds against the person's own choice: it is what they asked for now.
  assert.deepEqual(at(700, "sidebar", false), { sidebar: "over", card: "hidden" });
  // Between the sidebar's room and both, the card is over the conversation, the sidebar beside it.
  assert.deepEqual(at(1000, "card"), { sidebar: "docked", card: "over" });
});

test("layoutOf: a peek of what fits beside the conversation changes nothing", () => {
  assert.deepEqual(at(1240, "sidebar", false), { sidebar: "hidden", card: "docked" });
  assert.deepEqual(at(1240, "card", true, false), { sidebar: "docked", card: "hidden" });
});

test("setCard: showing or hiding the info card puts the background panel away", () => {
  const patches: Record<string, unknown>[] = [];
  const wide = { width: 1240, sidebar: true, inspector: true, peek: null, background: true, set: (p: Record<string, unknown>) => patches.push(p) } as unknown as Store;
  setCard(wide, true);
  assert.deepEqual(patches.at(-1), { inspector: true, peek: null, background: false });

  const narrow = { width: 900, sidebar: true, inspector: true, peek: null, background: true, set: (p: Record<string, unknown>) => patches.push(p) } as unknown as Store;
  setCard(narrow, true);
  assert.deepEqual(patches.at(-1), { peek: "card", background: false });
});

test("clampSidebarWidth: bounds width to [sidebarMin, sidebarMax] and leaves conversationMin", () => {
  assert.equal(sidebarWidth, 288);
  assert.equal(clampSidebarWidth(120), sidebarMin);
  assert.equal(clampSidebarWidth(600), sidebarMax);
  assert.equal(clampSidebarWidth(312.6), 313);
  assert.equal(clampSidebarWidth(Number.NaN), sidebarWidth);
  assert.equal(clampSidebarWidth(400, 900), 900 - conversationMin);
  assert.equal(clampSidebarWidth(400, 700), sidebarMin);
});

test("layoutOf: respects a custom resized sidebar width", () => {
  // Wider sidebar (360) pushes breakpoints out to 360 + 560 = 920 and 920 + 270 = 1190.
  assert.deepEqual(at(919, null, true, true, 360), { sidebar: "hidden", card: "hidden" });
  assert.deepEqual(at(920, null, true, true, 360), { sidebar: "docked", card: "hidden" });
  assert.deepEqual(at(1190, null, true, true, 360), { sidebar: "docked", card: "docked" });
  // Narrower sidebar (220) fits at 800 (220 + 560 = 780).
  assert.deepEqual(at(800, null, true, true, 220), { sidebar: "docked", card: "hidden" });
});

test("sideYieldFor: the sidebar gives way where it, the conversation and the panel don't fit, and to an enlarged panel", () => {
  const st = (width: number) => ({ width, sidebarWidth });
  // Her's files: 288 + 400 + 720 = 1408.
  assert.equal(sideYieldFor(st(1408), true, false, 400, 720), null);
  assert.equal(sideYieldFor(st(1407), true, false, 400, 720), "beside");
  assert.equal(sideYieldFor(st(1240), true, true, 400, 720), "max");
  assert.equal(sideYieldFor(st(1240), false, true, 400, 720), null);
  // A session's side panel: 288 + 320 + 420 = 1028, so the default window keeps its sidebar.
  assert.equal(sideYieldFor(st(1240), true, false, 320, 420), null);
  assert.equal(sideYieldFor(st(1000), true, false, 320, 420), "beside");
});

test("layoutOf / setSidebar: a panel's give-way, and the person's choice over it", () => {
  type S = { width: number; sidebar: boolean; inspector: boolean; peek: Peek; sideYield: SideYield; sideKept: boolean; sideInMax: boolean };
  let s: S = { width: 1240, sidebar: true, inspector: true, peek: null, sideYield: "beside", sideKept: false, sideInMax: false };
  const store = () => ({ ...s, set: (p: Partial<S>) => (s = { ...s, ...p }) }) as unknown as Store;
  assert.equal(layoutOf(s).sidebar, "hidden");
  // Brought back beside the panel: kept while it is open; put away again: the panel has the room.
  setSidebar(store(), true);
  assert.deepEqual([s.sidebar, s.sideKept, layoutOf(s).sidebar], [true, true, "docked"]);
  setSidebar(store(), false);
  assert.deepEqual([s.sidebar, s.sideKept, layoutOf(s).sidebar], [true, false, "hidden"]);
  // Enlarged: hidden, and brought back it stays in every enlarged panel until put away there.
  s = { ...s, sideYield: "max" };
  assert.equal(layoutOf(s).sidebar, "hidden");
  setSidebar(store(), true);
  assert.deepEqual([s.sideInMax, layoutOf(s).sidebar], [true, "docked"]);
  s = { ...s, sideYield: null };
  assert.equal(layoutOf(s).sidebar, "docked");
  s = { ...s, sideYield: "max" };
  assert.equal(layoutOf(s).sidebar, "docked");
  setSidebar(store(), false);
  assert.deepEqual([s.sidebar, s.sideInMax, layoutOf(s).sidebar], [true, false, "hidden"]);
  // Hidden by the person, nothing brings it back when the panel goes.
  s = { ...s, sideYield: null, sidebar: false };
  assert.equal(layoutOf(s).sidebar, "hidden");
});

test("layoutOf: in a split pane the info card only shows over it, whatever the width", () => {
  const pane = { width: 2400, sidebar: true, inspector: true, sidebarWidth: 288, areaMin: 800, cardFloats: true };
  assert.deepEqual(layoutOf({ ...pane, peek: null }), { sidebar: "docked", card: "hidden" });
  assert.deepEqual(layoutOf({ ...pane, peek: "card" }), { sidebar: "docked", card: "over" });
  const patches: Record<string, unknown>[] = [];
  setCard({ ...pane, peek: null, set: (p: Record<string, unknown>) => patches.push(p) } as unknown as Store, true);
  assert.deepEqual(patches, [{ peek: "card" }]);
});

test("layoutOf: the sidebar docks where the panes keep their room beside it", () => {
  const two = { sidebar: true, inspector: true, peek: null, sidebarWidth: 288, areaMin: 800 };
  assert.equal(layoutOf({ ...two, width: 1088 }).sidebar, "docked");
  assert.equal(layoutOf({ ...two, width: 1087 }).sidebar, "hidden");
});
