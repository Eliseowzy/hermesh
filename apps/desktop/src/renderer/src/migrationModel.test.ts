import assert from "node:assert/strict";
import { test } from "node:test";
import { computeOversizeRemaining, formatMigrationBytes, isMigrationActivePhase } from "./migrationModel.ts";

const MiB = 1024 * 1024;

test("formatMigrationBytes formats human-readable units cleanly", () => {
  assert.equal(formatMigrationBytes(0), "0 B");
  assert.equal(formatMigrationBytes(512), "512 B");
  assert.equal(formatMigrationBytes(1536), "1.5 KB");
  assert.equal(formatMigrationBytes(90 * MiB), "90 MB");
  assert.equal(formatMigrationBytes(1.4 * 1024 * MiB), "1.4 GB");
});

test("isMigrationActivePhase distinguishes in-flight vs terminal phases", () => {
  for (const p of ["waiting", "preparing", "transferring", "restoring", "finalizing"] as const) {
    assert.equal(isMigrationActivePhase(p), true);
  }
  for (const p of ["completed", "cancelled", "failed", undefined] as const) {
    assert.equal(isMigrationActivePhase(p), false);
  }
});

test("computeOversizeRemaining recalculates live against dynamic target limit", () => {
  // Target machine has only 180 MiB budget (< 256 MiB protocol cap).
  const decision = {
    effectiveLimitBytes: BigInt(180 * MiB),
    baseChangesBytes: BigInt(12 * MiB),
    oversizeFiles: [
      { path: "output/model.bin", sizeBytes: BigInt(200 * MiB) },
      { path: "testdata/dump.sql", sizeBytes: BigInt(80 * MiB) },
    ],
  };

  // Skipping nothing -> exceeds 180 MiB limit and single-file 100 MiB cap.
  const none = computeOversizeRemaining(decision, new Set());
  assert.equal(none.fits, false);
  assert.equal(none.remainingBytes, (12 + 200 + 80) * MiB);

  // Skipping only model.bin -> remaining is 12 + 80 = 92 MiB <= 180 MiB -> fits immediately!
  const skipBig = computeOversizeRemaining(decision, new Set(["output/model.bin"]));
  assert.equal(skipBig.fits, true);
  assert.equal(skipBig.remainingBytes, 92 * MiB);
});
