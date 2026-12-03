import { test } from "node:test";
import assert from "node:assert/strict";
import { createKeyedEntityStore } from "./entityStore.ts";

test("KeyedEntityStore coalesces same-frame requests, deduplicates in-flight keys, and wakes O(1) per-key listeners", async () => {
  const seenBatches: [string, string[]][] = [];
  const store = createKeyedEntityStore<string, { val: string; terminal: boolean }>({
    maxEntries: 5,
    ttlMs: (v) => (v.terminal ? Infinity : 50),
    retryCooldownMs: 40,
    async fetchBatch(group, batch) {
      seenBatches.push([group, [...batch.keys()]]);
      await new Promise((r) => setTimeout(r, 10));
      const out = new Map<string, { val: string; terminal: boolean }>();
      for (const [k, raw] of batch) {
        out.set(k, { val: `resolved:${raw}`, terminal: !raw.startsWith("live") });
      }
      return out;
    },
  });

  // Subscribe 300 distinct keys; update only 2 keys and verify exactly 2 listener calls fire!
  let totalWakes = 0;
  const unsubs: (() => void)[] = [];
  for (let i = 0; i < 300; i++) {
    unsubs.push(store.subscribe(`k:${i}`, () => { totalWakes++; }));
  }

  store.request("k:1", "g1", "one");
  store.request("k:2", "g1", "two");
  store.request("k:1", "g1", "one-dup"); // deduplicated within frame

  await new Promise((r) => setTimeout(r, 30));
  assert.equal(seenBatches.length, 1);
  assert.deepEqual(seenBatches[0], ["g1", ["k:1", "k:2"]]);
  assert.equal(totalWakes, 2, "only the 2 resolved keys wake their listeners, not all 300");
  assert.equal(store.get("k:1")?.val, "resolved:one");
  assert.equal(store.get("k:2")?.val, "resolved:two");

  // Terminal entry does not re-fetch; live entry re-fetches after TTL expires.
  store.request("k:1", "g1", "one");
  store.request("k:3", "g1", "live-three");
  await new Promise((r) => setTimeout(r, 25));
  assert.equal(seenBatches.length, 2);
  assert.deepEqual(seenBatches[1], ["g1", ["k:3"]]);

  await new Promise((r) => setTimeout(r, 60));
  store.request("k:3", "g1", "live-three");
  await new Promise((r) => setTimeout(r, 25));
  assert.equal(seenBatches.length, 3, "expired non-terminal entry revalidates cleanly");

  // LRU eviction caps memory at maxEntries (5).
  for (let i = 10; i < 18; i++) {
    store.set(`k:${i}`, { val: String(i), terminal: true });
  }
  assert.equal(store.size(), 5);
  assert.equal(store.get("k:1"), undefined);
  assert.equal(store.get("k:17")?.val, "17");

  unsubs.forEach((fn) => fn());
});
