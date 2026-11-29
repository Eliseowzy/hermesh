import assert from "node:assert/strict";
import { describe, it } from "node:test";
import { pointOnRoundedSquare } from "./orbitPath.ts";
import { syncRunningAnimations, type SyncableAnimation } from "./runningSync.ts";

describe("pointOnRoundedSquare", () => {
  it("stays on the concentric rounded-square perimeter across wrap-around", () => {
    const cx = 10;
    const cy = 10;
    const w = 16.99;
    const r = 4.575;

    // Top-center at u = 0 and u = 1
    const p0 = pointOnRoundedSquare(cx, cy, w, r, 0);
    const p1 = pointOnRoundedSquare(cx, cy, w, r, 1);
    assert.ok(Math.abs(p0.x - cx) < 1e-6);
    assert.ok(Math.abs(p0.y - (cy - w / 2)) < 1e-6);
    assert.ok(Math.hypot(p0.x - p1.x, p0.y - p1.y) < 1e-6);

    // Bottom-center at u = 0.5
    const pHalf = pointOnRoundedSquare(cx, cy, w, r, 0.5);
    assert.ok(Math.abs(pHalf.x - cx) < 1e-6);
    assert.ok(Math.abs(pHalf.y - (cy + w / 2)) < 1e-6);

    // Smoothness & negative u wrap-around continuity
    let prev = pointOnRoundedSquare(cx, cy, w, r, -0.36);
    for (let i = -35; i <= 64; i++) {
      const cur = pointOnRoundedSquare(cx, cy, w, r, i / 100);
      const step = Math.hypot(cur.x - prev.x, cur.y - prev.y);
      assert.ok(step > 0.45 && step < 0.65, `expected uniform perimeter step, got ${step}`);
      prev = cur;
    }
  });
});

describe("syncRunningAnimations", () => {
  it("anchors running glint and orbit animations to shared origin 0 while skipping paused and unrelated ones", () => {
    const timeline = { currentTime: 4200 };
    const anims: SyncableAnimation[] = [
      { animationName: "stitle-glint-go", playState: "running", timeline, startTime: 1350 },
      { animationName: "stitle-glint-back", playState: "running", timeline, startTime: 1350 },
      { animationName: "shimmer-sweep", playState: "running", timeline, startTime: 1700 },
      { animationName: "shimmer-box", playState: "running", timeline, startTime: 2100 },
      { animationName: "slogo-orbit", playState: "running", timeline, startTime: 2900 },
      { animationName: "stitle-glint-go", playState: "paused", timeline, startTime: 800 },
      { animationName: "slogo-orbit", playState: "running", timeline: null, startTime: 900 },
      { animationName: "fadein", playState: "running", timeline, startTime: 1100 },
    ];
    let seenOpts: { subtree?: boolean } | undefined;
    const count = syncRunningAnimations({
      getAnimations(opts) {
        seenOpts = opts;
        return anims;
      },
    });
    assert.deepEqual(seenOpts, { subtree: true });
    assert.equal(count, 5);
    assert.equal(anims[0].startTime, 0);
    assert.equal(anims[1].startTime, 0);
    assert.equal(anims[2].startTime, 0);
    assert.equal(anims[3].startTime, 0);
    assert.equal(anims[4].startTime, 0);
    assert.equal(anims[5].startTime, 800);
    assert.equal(anims[6].startTime, 900);
    assert.equal(anims[7].startTime, 1100);
    assert.equal(syncRunningAnimations(null), 0);
  });
});
