import { test } from "node:test";
import assert from "node:assert/strict";
import type { BotItem } from "@hermesh/her-client";
import { herTurns } from "./herRail.ts";

let n = 0;
const user = (text: string, o: { images?: number; files?: number } = {}): BotItem => ({
  kind: "user",
  key: `u${++n}`,
  text,
  images: Array.from({ length: o.images ?? 0 }, () => ({ mime_type: "image/png", data: "" })),
  files: Array.from({ length: o.files ?? 0 }, (_, i) => `/f${i}`),
  skills: [],
  ts: n * 1000,
  queued: false,
});
const routine = (run: string, name = "早报") => ({ routine_id: "r1", run_id: run, name, at: 0 });
const bot = (text: string, run?: string): BotItem => ({ kind: "bot", key: `b${++n}`, text, ts: n * 1000, ...(run && { source: routine(run) }) });
const failure = (kind: string): BotItem => ({ kind: "failure", key: `f${++n}`, error: { kind, message: "", retryable: false }, ts: n * 1000, last: true });
const session = (): BotItem => ({ kind: "session", key: `s${++n}`, started: {} as never, ts: n * 1000 });

test("herTurns: a turn from the owner's message to Her's last words, messages in a row before she answered one turn", () => {
  const items = [bot("你好，我是 Her。"), user("帮我看下今天的日程", { images: 1 }), user("还有明天的", { files: 2 }), bot("好的。"), session(), bot("**今天**有 3 个会。"), user("谢谢")];
  const { turns, turnOf } = herTurns(items);
  assert.equal(turns.length, 2);
  assert.deepEqual(
    turns.map((t) => [t.key, t.promptKey, t.prompt, t.images, t.files, t.reply]),
    [
      [items[1].key, items[1].key, "帮我看下今天的日程", 1, 2, "今天有 3 个会。"],
      [items[6].key, items[6].key, "谢谢", 0, 0, ""],
    ],
  );
  // The greeting before the first message is the first turn's; the second message and what Her did, too.
  assert.deepEqual(items.map((i) => turnOf.get(i.key)), [0, 0, 0, 0, 0, 0, 1]);
  assert.equal(turns[0].at, items[1].ts);
});

test("herTurns: a routine's report is a turn of its own, its run's later items in it", () => {
  const items = [user("早"), bot("早上好"), bot("今天晴。", "run1"), bot("还有一件事。", "run1"), bot("今天有雨。", "run2"), user("知道了")];
  const { turns, turnOf } = herTurns(items);
  assert.deepEqual(
    turns.map((t) => [t.promptKey, t.routine, t.reply]),
    [
      [items[0].key, undefined, "早上好"],
      [undefined, "早报", "还有一件事。"],
      [undefined, "早报", "今天有雨。"],
      [items[5].key, undefined, ""],
    ],
  );
  assert.deepEqual(items.map((i) => turnOf.get(i.key)), [0, 0, 1, 1, 2, 3]);
});

test("herTurns: a turn whose last word is a failure failed; one Her answered after did not", () => {
  const { turns } = herTurns([user("a"), failure("quota_exceeded"), user("b"), failure("network"), bot("好了")]);
  assert.deepEqual(
    turns.map((t) => [t.failed, t.failure]),
    [
      [true, "quota_exceeded"],
      [false, undefined],
    ],
  );
});

test("herTurns: nothing the owner said, no turn", () => {
  const items = [bot("你好")];
  const { turns, turnOf } = herTurns(items);
  assert.equal(turns.length, 0);
  assert.equal(turnOf.size, 0);
});
