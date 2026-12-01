import assert from "node:assert/strict";
import { test } from "node:test";
import { setProgress, steps, useProgress } from "../firstrun/progress.ts";

test("Cold Start steps include perms between her and far", () => {
  assert.deepEqual(steps, ["welcome", "team", "her", "perms", "far", "done"]);
  assert.equal(typeof setProgress, "function");
  assert.equal(typeof useProgress, "function");
});
