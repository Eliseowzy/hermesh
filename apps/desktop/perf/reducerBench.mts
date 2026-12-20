import { create } from "@bufbuild/protobuf";
import { performance } from "node:perf_hooks";
import { SessionEventSchema, SessionProjectionSchema, SessionSchema, TurnItemKind, TurnItemSchema, type SessionEvent, type SessionProjection } from "@hermesh/proto/session";
import { applySessionEvent } from "../../../packages/core/src/threads.ts";

// What one streamed delta costs the page's reducer (applySessionEvent), by how many items the page holds and how
// long the reply already is: pnpm exec jiti perf/reducerBench.mts

function page(items: number, replyChars: number): SessionProjection {
  const list = Array.from({ length: items - 1 }, (_, i) =>
    create(TurnItemSchema, { itemId: `i-${i}`, sessionId: "s", runId: `r-${i >> 3}`, seq: BigInt(i + 1), kind: i % 8 === 0 ? TurnItemKind.USER_MESSAGE : TurnItemKind.TOOL_CALL, text: `Read file${i}.ts`, output: "ok\n", status: "completed" }),
  );
  list.push(create(TurnItemSchema, { itemId: "msg", sessionId: "s", runId: "r-live", seq: BigInt(items), kind: TurnItemKind.ASSISTANT_MESSAGE, text: "字".repeat(replyChars), streaming: true, status: "running" }));
  return create(SessionProjectionSchema, { session: create(SessionSchema, { sessionId: "s", progress: { lastEventSeq: BigInt(items) } }), items: list });
}

const delta: SessionEvent = create(SessionEventSchema, { seq: 0n, sessionId: "s", type: "item.delta", targetItemId: "msg", textDelta: "tok " });

function bench(items: number, replyChars: number, deltas: number) {
  let p = page(items, replyChars);
  for (let i = 0; i < 2000; i++) p = applySessionEvent(p, delta); // warm
  p = page(items, replyChars);
  const t0 = performance.now();
  for (let i = 0; i < deltas; i++) p = applySessionEvent(p, delta);
  const each = (performance.now() - t0) / deltas;
  // The text is read as the page reads it (a rope is flattened when its characters are looked at).
  const t1 = performance.now();
  let n = 0;
  for (let i = 0; i < 200; i++) {
    p = applySessionEvent(p, delta);
    n += p.items.at(-1)!.text.charCodeAt(p.items.at(-1)!.text.length - 1);
  }
  const read = (performance.now() - t1) / 200;
  return { each, read, n };
}

console.log(`${"items".padEnd(8)}${"reply chars".padEnd(14)}${"µs/delta".padStart(12)}${"µs/delta, text read".padStart(22)}`);
for (const items of [20, 80, 400, 2000]) {
  for (const chars of [0, 30_000]) {
    const r = bench(items, chars, 20_000);
    console.log(`${String(items).padEnd(8)}${String(chars).padEnd(14)}${(r.each * 1000).toFixed(2).padStart(12)}${(r.read * 1000).toFixed(2).padStart(22)}`);
  }
}
