import { test } from "node:test";
import assert from "node:assert/strict";
import type { Failure, ToolCall } from "@hermesh/proto/session";
import type { Step } from "@hermesh/core";
import { nearestTick, opening, railShown, railTurns, tickPlaces } from "./railModel.ts";

/** A step without its seq: each kind of step by itself, not the union's common fields. */
type Bare<S = Step> = S extends Step ? Omit<S, "seq"> : never;
let seq = 0n;
const row = (it: Bare) => {
  seq += 1n;
  return { key: String(seq), it: { ...it, seq } as Step };
};
const turn = (n: number, extra: { wakeReason?: string; asker?: string } = {}) => row({ kind: "turn", turn: n, at: new Date(2026, 11, 12, 9, n), asker: extra.asker ?? "owner", ...extra });
const user = (text: string, n?: number, asker = "owner") => row({ kind: "user", text, at: undefined, asker, ...(n !== undefined && { turn: n }) });
const agent = (text: string) => row({ kind: "agent", text, at: undefined });
const tools = (...kinds: string[]) => row({ kind: "tools", calls: kinds.map((k) => ({ kind: "tool", seq: 0n, call: { kind: k, name: k, summary: "" } as unknown as ToolCall, result: undefined, running: false })) } as Bare);
// Failure kinds as numbers: the proto's enums don't load under node's type stripping.
const QUOTA = 2;
const INTERRUPTED = 17;
const failure = (kind: number, message = ""): Failure => ({ kind, message }) as unknown as Failure;
const stopped = (f: Failure | undefined) => (f?.kind as number | undefined) === INTERRUPTED;
const turnEnd = (n: number, f?: Failure) => row({ kind: "turnEnd", end: { turn: n, isError: !!f, failure: f } } as Bare);

test("railTurns: a turn from its time line or its message, with what it said and did", () => {
  const rows = [turn(1), user("看一下登录流程", 1), tools("read", "read", "search"), agent("看完了。"), agent("**建议**用 `redirect` 参数。"), user("好的", 2), tools("edit"), agent("改好了")];
  const { turns, turnOf } = railTurns(rows, undefined, stopped);
  assert.equal(turns.length, 2);
  assert.deepEqual(turns.map((t) => [t.key, t.promptKey, t.turn, t.prompt, t.reply]), [
    [rows[0].key, rows[1].key, 1, "看一下登录流程", "建议用 redirect 参数。"],
    [rows[5].key, rows[5].key, 2, "好的", "改好了"],
  ]);
  assert.equal(turns[0].calls.length, 3);
  assert.equal(turns[0].at?.getMinutes(), 1);
  assert.deepEqual(rows.map((r) => turnOf.get(r.key)), [0, 0, 0, 0, 0, 1, 1, 1]);
});

test("railTurns: a message sent into a turn going on stays in it; unnumbered messages each start one", () => {
  const steered = railTurns([user("改设置页", 3), tools("edit"), user("顺便改文案"), agent("都改了")], undefined, stopped).turns;
  assert.equal(steered.length, 1);
  assert.equal(steered[0].prompt, "改设置页");
  const imported = railTurns([user("一"), agent("a"), user("二"), agent("b"), user("三")], undefined, stopped).turns;
  assert.deepEqual(imported.map((t) => [t.turn, t.prompt]), [[1, "一"], [2, "二"], [3, "三"]]);
});

test("railTurns: a woken turn has no message; who asked is kept", () => {
  const { turns } = railTurns([user("跑测试", 1, "her-client"), agent("在跑"), turn(2, { wakeReason: "pnpm test" }), agent("测试通过")], undefined, stopped);
  assert.deepEqual(turns.map((t) => [t.turn, t.asker, t.wake, t.promptKey === undefined]), [[1, "her-client", undefined, false], [2, "owner", "pnpm test", true]]);
});

test("railTurns: failures, not stops, mark a turn; the session's own failure is its last turn's", () => {
  const quota = failure(QUOTA);
  const { turns } = railTurns([
    user("一", 1), turnEnd(1, quota),
    user("二", 2), turnEnd(2, failure(INTERRUPTED)),
    user("三", 3), agent("好"),
  ], undefined, stopped);
  assert.deepEqual(turns.map((t) => t.failed), [true, false, false]);
  assert.equal(turns[0].failure, quota);
  const now = railTurns([user("一", 1), user("二", 2)], quota, stopped).turns;
  assert.deepEqual(now.map((t) => t.failed), [false, true]);
});

test("railTurns: rows before the first turn belong to it", () => {
  const ws = row({ kind: "notice", code: "forked_copy" });
  const u = user("一", 1);
  const { turns, turnOf } = railTurns([ws, u], undefined, stopped);
  assert.equal(turns.length, 1);
  assert.equal(turnOf.get(ws.key), 0);
});

test("opening: plain words, code left out, cut when long", () => {
  assert.equal(opening("# 结论\n\n- 改了 `a.ts`\n```ts\nconst x = 1\n```\n见 [文档](https://x)"), "结论 改了 a.ts 见 文档");
  assert.equal(opening("一二三四五", 3), "一二三…");
});

test("railShown: enough turns and screens", () => {
  assert.equal(railShown(6, 2600, 1000), true);
  assert.equal(railShown(5, 9000, 1000), false);
  assert.equal(railShown(30, 2400, 1000), false);
  assert.equal(railShown(30, 2400, 0), false);
});

test("tickPlaces and nearestTick: evenly spaced and centred; the nearest within reach", () => {
  assert.deepEqual(tickPlaces(3, 100), { pitch: 11, ys: [39, 50, 61] });
  const many = tickPlaces(200, 400);
  assert.equal(many.pitch, 2);
  assert.equal(many.ys[0], 1);
  assert.deepEqual(tickPlaces(0, 100), { pitch: 0, ys: [] });
  assert.equal(nearestTick([39, 50, 61], 47), 1);
  assert.equal(nearestTick([39, 50, 61], 100), -1);
});
