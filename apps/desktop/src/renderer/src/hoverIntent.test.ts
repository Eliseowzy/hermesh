import assert from "node:assert/strict";
import { describe, it, mock } from "node:test";
import { createHoverController, isMovingTowardRect, type HoverCardState } from "./hoverIntent.ts";

describe("hoverIntent", () => {
  const card = { left: 280, right: 592, top: 100, bottom: 260 };

  it("returns true when moving diagonally right toward the bottom of the hover card", () => {
    const origin = { x: 180, y: 120 };
    // Moving right and down across the next sidebar row toward card bottom-left.
    assert.equal(isMovingTowardRect(origin, { x: 220, y: 165 }, card), true);
    // Moving straight right toward the card.
    assert.equal(isMovingTowardRect(origin, { x: 230, y: 120 }, card), true);
  });

  it("returns false when browsing vertically down or up the sidebar, even with slight horizontal drift", () => {
    const origin = { x: 180, y: 120 };
    // Pure vertical move down to next row.
    assert.equal(isMovingTowardRect(origin, { x: 180, y: 165 }, card), false);
    // Vertical scrub down near the sidebar's right edge with +5px hand drift must NOT stall switching.
    assert.equal(isMovingTowardRect({ x: 220, y: 120 }, { x: 225, y: 152 }, card), false);
    // Moving slightly left while going down.
    assert.equal(isMovingTowardRect(origin, { x: 170, y: 165 }, card), false);
    // Steep vertical move far below the card's bottom edge.
    assert.equal(isMovingTowardRect(origin, { x: 190, y: 240 }, card), false);
  });

  it("handles cards positioned to the left and null/stationary inputs safely", () => {
    const leftCard = { left: 10, right: 200, top: 100, bottom: 260 };
    assert.equal(isMovingTowardRect({ x: 260, y: 120 }, { x: 220, y: 160 }, leftCard), true);
    assert.equal(isMovingTowardRect({ x: 260, y: 120 }, { x: 256, y: 160 }, leftCard), false);
    assert.equal(isMovingTowardRect({ x: 260, y: 120 }, { x: 270, y: 160 }, leftCard), false);
    assert.equal(isMovingTowardRect(null, { x: 200, y: 140 }, card), false);
    assert.equal(isMovingTowardRect({ x: 180, y: 120 }, { x: 180, y: 120 }, card), false);
  });
});

describe("createHoverController", () => {
  it("closes Row A when pointer briefly crosses Row B and exits (no orphaned card deadlock)", () => {
    mock.timers.enable({ apis: ["setTimeout", "Date"] });
    try {
      const state = { cur: null as HoverCardState | null };
      const rows = new Map<string, { top: number; left: number }>([
        ["a", { top: 100, left: 260 }],
        ["b", { top: 132, left: 260 }],
      ]);
      const ctrl = createHoverController<string>({
        onChange: (next) => { state.cur = next; },
        measureRow: (id) => rows.get(id) ?? null,
        canOpen: () => true,
      });

      ctrl.enter("a", "a", { x: 180, y: 112 });
      mock.timers.tick(220);
      assert.equal(state.cur?.sessionId, "a");
      assert.equal(state.cur?.closing, false);
      assert.equal(state.cur?.gliding, false);
      ctrl.setCardRect({ left: 260, right: 572, top: 96, bottom: 240 });

      // Pointer moves diagonally down-right across Row B toward chat area, then exits Row B after 20ms.
      ctrl.leave("a", { x: 200, y: 128 });
      ctrl.enter("b", "b", { x: 215, y: 140 });
      mock.timers.tick(20);
      assert.equal(state.cur?.sessionId, "a");
      ctrl.leave("b", { x: 200, y: 170 }); // exits away from card

      // Within leaveAwayDelay (55ms) it enters closing fade, then unmounts after exitDuration (110ms).
      mock.timers.tick(55);
      assert.equal(state.cur?.sessionId, "a");
      assert.equal(state.cur?.closing, true);
      mock.timers.tick(110);
      assert.equal(state.cur, null);
    } finally {
      mock.timers.reset();
    }
  });

  it("glides smoothly between nearby rows and recovers seamlessly if re-entered during exit fade", () => {
    mock.timers.enable({ apis: ["setTimeout", "Date"] });
    try {
      const state = { cur: null as HoverCardState | null };
      const rows = new Map<string, { top: number; left: number }>([
        ["a", { top: 100, left: 260 }],
        ["b", { top: 132, left: 260 }],
        ["far", { top: 600, left: 260 }],
      ]);
      const ctrl = createHoverController<string>({
        onChange: (next) => { state.cur = next; },
        measureRow: (id) => rows.get(id) ?? null,
        canOpen: () => true,
      });

      ctrl.enter("a", "a", { x: 150, y: 110 });
      mock.timers.tick(220);
      assert.equal(state.cur?.sessionId, "a");

      // Leave "a" and let it enter closing state, then enter "b" mid-fade -> glides cleanly in 32ms!
      ctrl.leave("a", { x: 150, y: 90 });
      mock.timers.tick(55);
      assert.equal(state.cur?.closing, true);

      ctrl.enter("b", "b", { x: 150, y: 140 });
      mock.timers.tick(32);
      assert.equal(state.cur?.sessionId, "b");
      assert.equal(state.cur?.closing, false);
      assert.equal(state.cur?.gliding, true);

      // Jumping >280px disables vertical glide so the card snaps to the distant row.
      ctrl.enter("far", "far", { x: 150, y: 610 });
      mock.timers.tick(32);
      assert.equal(state.cur?.sessionId, "far");
      assert.equal(state.cur?.gliding, false);

      // dismiss() drops the card synchronously without waiting for exit fade.
      ctrl.dismiss();
      assert.equal(state.cur, null);
    } finally {
      mock.timers.reset();
    }
  });

  it("closes when the active row unmounts unless pointer is inside the card, and outsideMove never starves close timer", () => {
    mock.timers.enable({ apis: ["setTimeout", "Date"] });
    try {
      let cur: HoverCardState | null = null;
      const get = (): HoverCardState | null => cur;
      const ctrl = createHoverController<string>({
        onChange: (next) => { cur = next; },
        measureRow: () => ({ top: 100, left: 260 }),
        canOpen: () => true,
      });

      ctrl.enter("a", "rowA1", { x: 160, y: 110 });
      mock.timers.tick(220);
      assert.equal(get()?.sessionId, "a");

      // While pointer is inside card, row unmount keeps card alive.
      ctrl.cardEnter();
      ctrl.unmount("a", "rowA1");
      mock.timers.tick(300);
      assert.equal(get()?.sessionId, "a");

      // Leaving card (70ms) and continuously wiggling pointer outside does NOT push the 70ms deadline out.
      ctrl.cardLeave({ x: 620, y: 150 });
      mock.timers.tick(25);
      ctrl.outsideMove({ x: 630, y: 155 });
      mock.timers.tick(25);
      ctrl.outsideMove({ x: 640, y: 160 });
      mock.timers.tick(20);
      assert.equal(get()?.closing, true);
      mock.timers.tick(110);
      assert.equal(get(), null);

      // When row unmounts while pointer is NOT in card (e.g. session moved from active to done), card closes cleanly.
      ctrl.enter("a", "rowA2", { x: 160, y: 110 });
      mock.timers.tick(220);
      assert.equal(get()?.sessionId, "a");
      ctrl.unmount("a", "rowA2");
      mock.timers.tick(55);
      assert.equal(get()?.closing, true);
      mock.timers.tick(110);
      assert.equal(get(), null);
    } finally {
      mock.timers.reset();
    }
  });
});
