import { describe, expect, test } from "vitest";
import { create } from "@bufbuild/protobuf";
import { FailureKind, FailureSchema, HerSourceSchema, SessionStatus } from "@hermesh/proto/session";
import { at, progressOf, session } from "./testing";
import { treeMark } from "./sessions";
import {
  isCleanlyCompleted,
  parseSessionReadState,
  reconcileSessionReadState,
  unreadCompletedSessionIds,
  type SessionReadState,
} from "./unread";

function withFailure(s: ReturnType<typeof session>, kind: FailureKind) {
  progressOf(s).lastFailure = create(FailureSchema, { kind });
  return s;
}

describe("session unread completed watermark", () => {
  test("first bootstrap seeds existing idle sessions so history never floods unread", () => {
    const oldDone = session("old", SessionStatus.IDLE, { updated: -600, turns: 2 });
    const skewedDone = session("skew", SessionStatus.IDLE, { updated: 30, turns: 1 });
    const active = session("run", SessionStatus.RUNNING, { updated: -5, turns: 1 });

    const { state, changed } = reconcileSessionReadState(null, [oldDone, skewedDone, active], {
      nowMs: at(0).getTime(),
      foreground: true,
    });
    expect(changed).toBe(true);
    expect(state.baselineMs).toBe(at(30).getTime());
    // turnCount counts a turn from its start: the running one has finished none yet.
    expect(state.seenTurns).toEqual({ old: 2, skew: 1, run: 0 });
    expect([...unreadCompletedSessionIds([oldDone, skewedDone, active], state)]).toEqual([]);

    // Once the running session finishes that turn while not viewed, it lights up unread.
    const finished = session("run", SessionStatus.IDLE, { updated: 10, turns: 1 });
    const next = reconcileSessionReadState(state, [oldDone, skewedDone, finished], {
      nowMs: at(10).getTime(),
      viewedSessionId: "old",
      foreground: true,
    });
    expect([...unreadCompletedSessionIds([oldDone, skewedDone, finished], next.state)]).toEqual(["run"]);
  });

  test("what the owner saw on another device is read here", () => {
    const base: SessionReadState = { baselineMs: at(0).getTime(), seenTurns: { s1: 1 } };
    const done = session("s1", SessionStatus.IDLE, { updated: 5, turns: 3 });
    const look = (seen: number) => {
      done.seenTurns = seen;
      const { state } = reconcileSessionReadState(base, [done], { nowMs: at(5).getTime(), foreground: true });
      return [...unreadCompletedSessionIds([done], state)];
    };
    expect(look(0)).toEqual(["s1"]);
    expect(look(2)).toEqual(["s1"]);
    expect(look(3)).toEqual([]);
  });

  test("viewing in foreground prevents or clears unread; background completion stays unread until foreground", () => {
    const base: SessionReadState = { baselineMs: at(0).getTime(), seenTurns: { s1: 1 } };
    const done = session("s1", SessionStatus.IDLE, { updated: 5, turns: 2 });

    // Window unfocused/background while selected -> stays unread.
    const bg = reconcileSessionReadState(base, [done], {
      nowMs: at(5).getTime(),
      viewedSessionId: "s1",
      foreground: false,
    });
    expect(bg.changed).toBe(false);
    expect([...unreadCompletedSessionIds([done], bg.state)]).toEqual(["s1"]);

    // Window returns to foreground on s1 -> immediately marked read.
    const fg = reconcileSessionReadState(bg.state, [done], {
      nowMs: at(6).getTime(),
      viewedSessionId: "s1",
      foreground: true,
    });
    expect(fg.changed).toBe(true);
    expect(fg.state.seenTurns.s1).toBe(2);
    expect([...unreadCompletedSessionIds([done], fg.state)]).toEqual([]);
  });

  test("a channel place's conversation never counts as unread", () => {
    const base: SessionReadState = { baselineMs: at(0).getTime(), seenTurns: { g: 1, mine: 1 } };
    const group = session("g", SessionStatus.IDLE, { updated: 5, turns: 3 });
    group.agent = "her";
    group.herSource = create(HerSourceSchema, { channel: "feishu", placeKind: "group", placeName: "前端组" });
    const mine = session("mine", SessionStatus.IDLE, { updated: 5, turns: 3 });
    expect([...unreadCompletedSessionIds([group, mine], base)]).toEqual(["mine"]);
  });

  test("brand-new session completed while app was closed lights up, older page loaded later does not", () => {
    const base: SessionReadState = { baselineMs: at(0).getTime(), seenTurns: {} };
    const offlineDone = session("new_done", SessionStatus.IDLE, { updated: 15, turns: 1 });
    const olderPage = session("ancient", SessionStatus.IDLE, { updated: -3600, turns: 4 });

    const r = reconcileSessionReadState(base, [offlineDone, olderPage], {
      nowMs: at(20).getTime(),
      foreground: true,
    });
    expect(r.state.seenTurns.ancient).toBe(4);
    expect(r.state.seenTurns.new_done).toBeUndefined();
    expect([...unreadCompletedSessionIds([offlineDone, olderPage], r.state)]).toEqual(["new_done"]);

    // Renaming/pinning the older session later bumps updatedAt without changing turnCount -> still not unread.
    const renamedOlder = session("ancient", SessionStatus.IDLE, { updated: 40, turns: 4 });
    expect([...unreadCompletedSessionIds([offlineDone, renamedOlder], r.state)]).toEqual(["new_done"]);
  });

  test("interrupted, failed, archived, or zero-turn idle sessions never light up unread", () => {
    const base: SessionReadState = { baselineMs: at(0).getTime(), seenTurns: {} };
    const interrupted = withFailure(session("stop", SessionStatus.IDLE, { updated: 10, turns: 1 }), FailureKind.INTERRUPTED);
    const failed = withFailure(session("fail", SessionStatus.IDLE, { updated: 10, turns: 1 }), FailureKind.RATE_LIMIT);
    const archived = session("arch", SessionStatus.ARCHIVED, { updated: 10, turns: 1 });
    const emptyIdle = session("zero", SessionStatus.IDLE, { updated: 10, turns: 0 });

    expect(isCleanlyCompleted(interrupted)).toBe(false);
    expect(isCleanlyCompleted(failed)).toBe(false);
    expect(isCleanlyCompleted(archived)).toBe(false);
    expect(isCleanlyCompleted(emptyIdle)).toBe(false);

    const list = [interrupted, failed, archived, emptyIdle];
    const r = reconcileSessionReadState(base, list, { nowMs: at(12).getTime(), foreground: true });
    expect([...unreadCompletedSessionIds(list, r.state)]).toEqual([]);
    // Watermarks advance for interrupted/failed/archived so unarchiving won't spuriously light up.
    expect(r.state.seenTurns).toEqual({ stop: 1, fail: 1, arch: 1 });
  });

  test("Her parent conversation waits for active subtasks and bubbles unread mark when collapsed", () => {
    const base: SessionReadState = { baselineMs: at(0).getTime(), seenTurns: { h: 1 } };
    const parent = session("h", SessionStatus.IDLE, { agent: "her", updated: 5, turns: 1 });
    const runningChild = session("c1", SessionStatus.RUNNING, { updated: 6, turns: 0 });
    const doneChild = session("c2", SessionStatus.IDLE, { updated: 7, turns: 1 });
    runningChild.lineage = { $typeName: "hermesh.session.v1.SessionLineage", relationship: "her", parentSessionId: "h" } as never;
    doneChild.lineage = { $typeName: "hermesh.session.v1.SessionLineage", relationship: "her", parentSessionId: "h" } as never;

    const unreadWhileActive = unreadCompletedSessionIds([parent, runningChild, doneChild], base);
    expect([...unreadWhileActive]).toEqual(["c2"]);
    // Collapsed tree stays in running orbit while c1 is still active.
    expect(treeMark(parent, [runningChild, doneChild], unreadWhileActive)).toBeUndefined();

    // Once c1 also settles, collapsed tree surfaces unread blue mark.
    const c1Done = session("c1", SessionStatus.IDLE, { updated: 8, turns: 1 });
    c1Done.lineage = runningChild.lineage;
    const unreadSettled = unreadCompletedSessionIds([parent, c1Done, doneChild], base);
    expect(treeMark(parent, [c1Done, doneChild], unreadSettled)).toBe("unread");

    // Waiting and failed always outrank unread.
    const failedChild = session("c3", SessionStatus.CRASHED, { updated: 9, turns: 1 });
    expect(treeMark(parent, [doneChild, failedChild], unreadSettled)).toBe("failed");
    const waitingChild = session("c4", SessionStatus.WAITING_INPUT, { updated: 10, turns: 1 });
    expect(treeMark(parent, [doneChild, failedChild, waitingChild], unreadSettled)).toBe("waiting");
  });

  test("parses persisted state safely and prunes deleted/overflow entries", () => {
    expect(parseSessionReadState(null)).toBeNull();
    expect(parseSessionReadState({ baselineMs: 0, seenTurns: {} })).toBeNull();
    expect(parseSessionReadState({ baselineMs: 1234, seenTurns: { a: 2.9, bad: -1, str: "x" } })).toEqual({
      baselineMs: 1234,
      seenTurns: { a: 2 },
    });

    const prev: SessionReadState = { baselineMs: 1000, seenTurns: { live: 1, stale1: 1, stale2: 1, del: 1 } };
    const live = session("live", SessionStatus.IDLE, { updated: -10, turns: 1 });
    const r = reconcileSessionReadState(prev, [live], {
      nowMs: at(0).getTime(),
      foreground: true,
      deletedIds: ["del"],
      maxEntries: 2,
    });
    expect(r.state.seenTurns.del).toBeUndefined();
    expect(r.state.seenTurns.live).toBe(1);
    expect(Object.keys(r.state.seenTurns).length).toBeLessThanOrEqual(2);
  });
});
