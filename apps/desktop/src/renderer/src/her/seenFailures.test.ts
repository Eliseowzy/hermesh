import assert from "node:assert/strict";
import { test } from "node:test";
import { getSeenRoutineFailures, markRoutineFailureSeen, resetSeenRoutineFailuresForTest } from "./seenFailures.ts";

function memoryStorage(): Storage {
  const map = new Map<string, string>();
  return {
    get length() {
      return map.size;
    },
    clear: () => map.clear(),
    getItem: (k: string) => map.get(k) ?? null,
    key: (i: number) => Array.from(map.keys())[i] ?? null,
    removeItem: (k: string) => void map.delete(k),
    setItem: (k: string, v: string) => void map.set(k, v),
  };
}

test("seen routine failures persist per machine and bot and update on newer failures", () => {
  resetSeenRoutineFailuresForTest();
  const storage = memoryStorage();

  assert.deepEqual(getSeenRoutineFailures("m1", "b1", storage), {});

  markRoutineFailureSeen("m1", "b1", "r1", "2026-12-01T00:58:00Z", storage);
  assert.deepEqual(getSeenRoutineFailures("m1", "b1", storage), { r1: "2026-12-01T00:58:00Z" });
  assert.deepEqual(getSeenRoutineFailures("m1", "b2", storage), {});

  // Reloading from storage restores the persisted failure markers.
  resetSeenRoutineFailuresForTest();
  assert.deepEqual(getSeenRoutineFailures("m1", "b1", storage), { r1: "2026-12-01T00:58:00Z" });

  // A newer failed run updates the stored timestamp.
  markRoutineFailureSeen("m1", "b1", "r1", "2026-12-02T00:58:00Z", storage);
  assert.deepEqual(getSeenRoutineFailures("m1", "b1", storage), { r1: "2026-12-02T00:58:00Z" });
});
