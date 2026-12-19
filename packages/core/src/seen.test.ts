import { describe, expect, test } from "vitest";
import { SessionStatus } from "@hermesh/proto/session";
import { SeenTracker } from "./seen";
import { session } from "./testing";

const running = (turns: number) => session("s", SessionStatus.RUNNING, { turns });
const done = (turns: number, seen = 0) => {
  const s = session("s", SessionStatus.IDLE, { turns });
  s.seenTurns = seen;
  return s;
};

describe("seeing how a turn ended", () => {
  test("a session left open is not seen until there is input after its turn ended", () => {
    const t = new SeenTracker();
    t.input(0);
    expect(t.view(running(1), 100)).toBeUndefined(); // just sent; nothing finished
    expect(t.input(200)).toBeUndefined();
    expect(t.view(done(1), 60_000)).toBeUndefined(); // the owner may be gone
    expect(t.input(90_000)).toEqual({ sessionId: "s", turns: 1 });
    expect(t.input(90_100)).toBeUndefined(); // told once
    expect(t.view(running(2), 91_000)).toBeUndefined();
    expect(t.view(done(2), 99_000)).toBeUndefined();
    expect(t.input(99_001)).toEqual({ sessionId: "s", turns: 2 });
  });

  test("opening a finished session is seeing it; one that opens by itself is not", () => {
    const opened = new SeenTracker();
    opened.input(5_000);
    expect(opened.view(done(3), 5_050)).toEqual({ sessionId: "s", turns: 3 });

    const byItself = new SeenTracker(); // the app starts with the last session open
    expect(byItself.view(done(3), 5_000)).toBeUndefined();
    expect(byItself.input(5_100)).toEqual({ sessionId: "s", turns: 3 });
  });

  test("what is seen already, or on another device, is not told again", () => {
    const t = new SeenTracker();
    t.input(0);
    expect(t.view(done(2, 2), 10)).toBeUndefined();
    expect(t.input(20)).toBeUndefined();
  });

  test("nothing is seen while the window is not in front", () => {
    const t = new SeenTracker();
    t.input(0);
    t.view(running(1), 10);
    t.view(undefined, 20);
    expect(t.input(30)).toBeUndefined();
    expect(t.view(done(1), 9_000)).toBeUndefined();
    expect(t.input(9_001)).toEqual({ sessionId: "s", turns: 1 });
  });

  test("a turn stopped on a question it goes on from is not finished", () => {
    const t = new SeenTracker();
    const asks = session("s", SessionStatus.WAITING_INPUT, { turns: 1 });
    asks.activeRunId = "r1";
    t.input(0);
    expect(t.view(asks, 10)).toBeUndefined();
    expect(t.input(20)).toBeUndefined();
  });

  test("after a rewind, the turn run anew is told again", () => {
    const t = new SeenTracker();
    t.input(0);
    expect(t.view(done(2), 10)).toEqual({ sessionId: "s", turns: 2 });
    expect(t.view(done(1, 1), 20)).toBeUndefined();
    expect(t.view(done(2, 1), 30)).toBeUndefined();
    expect(t.input(40)).toEqual({ sessionId: "s", turns: 2 });
  });
});
