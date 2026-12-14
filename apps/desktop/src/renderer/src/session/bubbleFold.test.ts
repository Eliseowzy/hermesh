import assert from "node:assert/strict";
import { describe, it } from "node:test";
import { BUBBLE_MAX_LINES, exceedsLineLimit, hasExplicitLineOverflow } from "./bubbleFold.ts";

describe("bubbleFold", () => {
  it("detects explicit newline overflow above 6 lines", () => {
    assert.equal(BUBBLE_MAX_LINES, 6);
    assert.equal(hasExplicitLineOverflow(""), false);
    assert.equal(hasExplicitLineOverflow("one line"), false);
    assert.equal(hasExplicitLineOverflow("1\n2\n3\n4\n5\n6"), false);
    assert.equal(hasExplicitLineOverflow("1\n2\n3\n4\n5\n6\n7"), true);
  });

  it("checks measured DOM height with subpixel rounding tolerance", () => {
    const lh = 22.75; // 14px * 1.625
    assert.equal(exceedsLineLimit(0, lh), false);
    assert.equal(exceedsLineLimit(100, 0), false);
    // Exact 6 lines and +1px rounding should not falsely collapse
    assert.equal(exceedsLineLimit(6 * lh, lh), false);
    assert.equal(exceedsLineLimit(6 * lh + 1, lh), false);
    assert.equal(exceedsLineLimit(6 * lh + 5, lh), false);
    // 7 lines clearly exceeds limit
    assert.equal(exceedsLineLimit(7 * lh, lh), true);
  });
});
