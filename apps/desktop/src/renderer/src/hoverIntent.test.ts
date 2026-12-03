import assert from "node:assert/strict";
import { describe, it } from "node:test";
import { isMovingTowardRect } from "./hoverIntent.ts";

describe("hoverIntent", () => {
  const card = { left: 280, right: 592, top: 100, bottom: 260 };

  it("returns true when moving diagonally right toward the bottom of the hover card", () => {
    const origin = { x: 180, y: 120 };
    // Moving right and down across the next sidebar row toward card bottom-left.
    assert.equal(isMovingTowardRect(origin, { x: 220, y: 165 }, card), true);
    // Moving straight right toward the card.
    assert.equal(isMovingTowardRect(origin, { x: 230, y: 120 }, card), true);
  });

  it("returns false when browsing vertically down or up the sidebar", () => {
    const origin = { x: 180, y: 120 };
    // Pure vertical move down to next row.
    assert.equal(isMovingTowardRect(origin, { x: 180, y: 165 }, card), false);
    // Moving slightly left while going down.
    assert.equal(isMovingTowardRect(origin, { x: 170, y: 165 }, card), false);
    // Steep vertical move far below the card's bottom edge.
    assert.equal(isMovingTowardRect(origin, { x: 190, y: 240 }, card), false);
  });

  it("handles cards positioned to the left and null/stationary inputs safely", () => {
    const leftCard = { left: 10, right: 200, top: 100, bottom: 260 };
    assert.equal(isMovingTowardRect({ x: 260, y: 120 }, { x: 220, y: 160 }, leftCard), true);
    assert.equal(isMovingTowardRect({ x: 260, y: 120 }, { x: 270, y: 160 }, leftCard), false);
    assert.equal(isMovingTowardRect(null, { x: 200, y: 140 }, card), false);
    assert.equal(isMovingTowardRect({ x: 180, y: 120 }, { x: 180, y: 120 }, card), false);
  });
});
