import assert from "node:assert/strict";
import { describe, it } from "node:test";
import { pointOnRoundedSquare } from "./orbitPath.ts";
import { MAX_SHINE_CHUNKS, splitShineChunks } from "./shineChunks.ts";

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

describe("splitShineChunks", () => {
  it("caps chunks at MAX_SHINE_CHUNKS and keeps the tail intact for flex ellipsis", () => {
    assert.deepEqual(splitShineChunks(""), []);

    const mixed = "Mac 新设备加入 Hermesh 局域网发现";
    const chunks = splitShineChunks(mixed);
    assert.equal(chunks.length, MAX_SHINE_CHUNKS);
    assert.equal(chunks.join(""), mixed);
    assert.deepEqual(chunks.slice(0, 4), ["Mac ", "新设", "备加", "入 H"]);
    assert.equal(chunks[4], "ermesh 局域网发现");
  });

  it("normalizes whitespace and preserves grapheme clusters", () => {
    const emojiTitle = "修复\n👨‍👩‍👧‍👦 侧边栏标题缩略宽度验证测试";
    const chunks = splitShineChunks(emojiTitle);
    assert.equal(chunks.length, MAX_SHINE_CHUNKS);
    assert.equal(chunks.join(""), emojiTitle.replace(/\s+/g, " "));
    assert.ok(chunks.some((c) => c.includes("👨‍👩‍👧‍👦")));
  });
});
