import assert from "node:assert/strict";
import { test } from "node:test";
import { createKeyedSingleflight } from "./singleflight.ts";

test("createKeyedSingleflight coalesces concurrent calls per key and allows fresh calls after settle", async () => {
  const sf = createKeyedSingleflight<number>();
  let calls = 0;
  let release!: () => void;
  const gate = new Promise<void>((r) => {
    release = r;
  });

  const p1 = sf.run("s1\0", async () => {
    calls++;
    await gate;
    return 42;
  });
  const p2 = sf.run("s1\0", async () => {
    calls++;
    return 99;
  });
  const pOther = sf.run("s1\0src", async () => {
    calls++;
    return 7;
  });

  assert.equal(sf.has("s1\0"), true);
  assert.equal(await pOther, 7);
  release();
  assert.deepEqual(await Promise.all([p1, p2]), [42, 42]);
  assert.equal(calls, 2);
  assert.equal(sf.has("s1\0"), false);

  // Subsequent refresh after completion executes anew.
  const next = await sf.run("s1\0", async () => {
    calls++;
    return 43;
  });
  assert.equal(next, 43);
  assert.equal(calls, 3);
});
