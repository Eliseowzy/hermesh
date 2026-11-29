import assert from "node:assert/strict";
import test from "node:test";
import { releaseWorkspacesWithProgress, type ReleaseProgress, type ReleaseTarget } from "./storageRelease.ts";

const ws = (id: string, bytes: number, title = id): ReleaseTarget => ({
  sessionId: id,
  title,
  sizeBytes: BigInt(bytes),
});

test("releases targets sequentially with live progress and freed byte totals", async () => {
  const targets = [ws("s1", 1000, "Task One"), ws("s2", 2500, "Task Two"), ws("s3", 500, "Task Three")];
  const snapshots: ReleaseProgress[] = [];
  const releasedOrder: string[] = [];

  const summary = await releaseWorkspacesWithProgress({
    targets,
    force: false,
    releaseOne: async () => ({ released: true }),
    onProgress: (p) => snapshots.push({ ...p }),
    onReleased: (t) => releasedOrder.push(t.sessionId),
    shouldStop: () => false,
    formatError: (e) => String(e),
  });

  assert.deepEqual(summary, {
    releasedIds: ["s1", "s2", "s3"],
    releasedCount: 3,
    keptCount: 0,
    failedCount: 0,
    freedBytes: 4000,
    stopped: false,
    firstError: undefined,
  });
  assert.deepEqual(releasedOrder, ["s1", "s2", "s3"]);
  // Each target emits once before starting and once after finishing.
  assert.equal(snapshots.length, 6);
  assert.equal(snapshots[0].completed, 0);
  assert.equal(snapshots[0].current?.sessionId, "s1");
  assert.equal(snapshots[0].totalBytes, 4000);
  assert.equal(snapshots[1].completed, 1);
  assert.equal(snapshots[1].freedBytes, 1000);
  assert.equal(snapshots[2].current?.sessionId, "s2");
  assert.equal(snapshots[5].completed, 3);
  assert.equal(snapshots[5].freedBytes, 4000);
});

test("stops cleanly before remaining targets when stop is requested mid-flight", async () => {
  const targets = [ws("s1", 100), ws("s2", 200), ws("s3", 300)];
  let stop = false;
  const called: string[] = [];

  const summary = await releaseWorkspacesWithProgress({
    targets,
    force: true,
    releaseOne: async (t) => {
      called.push(t.sessionId);
      if (t.sessionId === "s1") stop = true;
      return { released: true };
    },
    onProgress: () => {},
    shouldStop: () => stop,
    formatError: (e) => String(e),
  });

  assert.deepEqual(called, ["s1"]);
  assert.equal(summary.stopped, true);
  assert.equal(summary.releasedCount, 1);
  assert.deepEqual(summary.releasedIds, ["s1"]);
  assert.equal(summary.freedBytes, 100);
});

test("tracks mixed released, kept, and per-item errors without losing progress", async () => {
  const targets = [ws("s1", 500), ws("s2", 700), ws("s3", 900)];
  const outcomes: Record<string, { released: boolean; error?: string }> = {
    s1: { released: true },
    s2: { released: false },
    s3: { released: false, error: "permission denied" },
  };

  const summary = await releaseWorkspacesWithProgress({
    targets,
    force: false,
    releaseOne: async (t) => outcomes[t.sessionId]!,
    onProgress: () => {},
    shouldStop: () => false,
    formatError: (e) => String(e),
  });

  assert.deepEqual(summary, {
    releasedIds: ["s1"],
    releasedCount: 1,
    keptCount: 1,
    failedCount: 1,
    freedBytes: 500,
    stopped: false,
    firstError: "permission denied",
  });
});

test("aborts remaining calls on transport-level error", async () => {
  const targets = [ws("s1", 100), ws("s2", 200), ws("s3", 300)];
  const called: string[] = [];

  const summary = await releaseWorkspacesWithProgress({
    targets,
    force: false,
    releaseOne: async (t) => {
      called.push(t.sessionId);
      if (t.sessionId === "s2") throw new Error("machine offline");
      return { released: true };
    },
    onProgress: () => {},
    shouldStop: () => false,
    formatError: (e) => (e instanceof Error ? e.message : String(e)),
  });

  assert.deepEqual(called, ["s1", "s2"]);
  assert.equal(summary.releasedCount, 1);
  assert.equal(summary.failedCount, 1);
  assert.equal(summary.firstError, "machine offline");
  assert.equal(summary.stopped, false);
});
