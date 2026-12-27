import assert from "node:assert/strict";
import { test } from "node:test";
import { changedKeys, mergeReadState, withKeys } from "./windowSync.ts";

test("a write changes its own keys only, over what another window wrote meanwhile", () => {
  const start = JSON.stringify({ selection: { kind: "overview" }, collapsed: [], archived: false });
  const other = withKeys(start, { collapsed: ["a"] });
  const both = withKeys(other, { archived: true });
  assert.deepEqual(JSON.parse(both), { selection: { kind: "overview" }, collapsed: ["a"], archived: true });
  assert.deepEqual(JSON.parse(withKeys(null, { archived: true })), { archived: true });
  assert.deepEqual(JSON.parse(withKeys("not json", { archived: true })), { archived: true });
});

test("only the keys a write changed are taken in", () => {
  const before = JSON.stringify({ collapsed: ["a"], view: { group: "x" }, selection: 1 });
  const after = JSON.stringify({ collapsed: ["a"], view: { group: "y" }, selection: 2, archived: true });
  assert.deepEqual(changedKeys(["collapsed", "view", "archived"], before, after), ["view", "archived"]);
  assert.deepEqual(changedKeys(["collapsed", "view", "archived"], after, after), []);
  assert.deepEqual(changedKeys(["collapsed"], null, before), ["collapsed"]);
});

test("read states merge by the larger turn count, and one with nothing new stays the same object", () => {
  const own = { baselineMs: 10, seenTurns: { a: 3, b: 1 } };
  assert.deepEqual(mergeReadState(own, { baselineMs: 20, seenTurns: { a: 2, b: 4, c: 0 } }), { baselineMs: 10, seenTurns: { a: 3, b: 4, c: 0 } });
  assert.equal(mergeReadState(own, { baselineMs: 20, seenTurns: { a: 3 } }), own);
  assert.equal(mergeReadState(null, own), own);
  assert.equal(mergeReadState(own, null), own);
});

test("a full read state takes in no more sessions, so two windows settle", () => {
  const own = { baselineMs: 1, seenTurns: { a: 1, b: 1 } };
  assert.deepEqual(mergeReadState(own, { baselineMs: 1, seenTurns: { a: 2, c: 5 } }, 2)!.seenTurns, { a: 2, b: 1 });
});
