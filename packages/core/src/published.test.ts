import { timestampFromMs } from "@bufbuild/protobuf/wkt";
import { PublishMode, PublishedViewerState, type PublishedSession } from "@hermesh/proto/publish";
import { SessionStatus, type Session } from "@hermesh/proto/session";
import { expect, test } from "vitest";
import { asksOf, canPublish, newerTurns } from "./published";

const session = (turnCount: number, status = SessionStatus.IDLE, startedMs = 0) =>
  ({ sessionId: "s", status, activeRunId: status === SessionStatus.IDLE ? "" : "r", agent: "claude", progress: { turnCount, turnStartedAt: timestampFromMs(startedMs) } }) as unknown as Session;
const page = (turnCount: number, more = {}) =>
  ({ sessionId: "s", mode: PublishMode.PEOPLE, turnCount, capturedAt: timestampFromMs(1000), viewers: [], ...more }) as unknown as PublishedSession;

test("a page lacks the turns that ended since, not the one running", () => {
  expect(newerTurns(page(2), session(2))).toBe(undefined);
  expect(newerTurns(page(2), session(4))).toBe(2);
  expect(newerTurns(page(2), session(3, SessionStatus.RUNNING, 2000))).toBe(undefined);
  // Copied while its third turn ran, which has ended.
  expect(newerTurns(page(2), session(3, SessionStatus.IDLE, 500))).toBe(1);
});

test("a page of a session that was rewound is out of date, also when it went on to as many turns", () => {
  expect(newerTurns(page(3), session(2))).toBe(0);
  expect(newerTurns(page(3), session(3, SessionStatus.IDLE, 2000))).toBe(0);
});

test("a session is shared once a turn ended, where the center serves pages", () => {
  const there = { available: true, sessions: [] } as never;
  expect(canPublish(there, session(1))).toBe(true);
  expect(canPublish(there, session(1, SessionStatus.RUNNING))).toBe(false);
  expect(canPublish({ available: false, sessions: [] } as never, session(1))).toBe(false);
  expect(canPublish(undefined, session(1))).toBe(false);
  // An own server serves none, and its menu entry says so.
  expect(canPublish(undefined, session(1), true)).toBe(true);
  expect(canPublish(undefined, session(0), true)).toBe(false);
});

test("nobody asks once everyone may see it", () => {
  const viewers = [{ state: PublishedViewerState.ASKED }, { state: PublishedViewerState.DECLINED }];
  expect(asksOf(page(1, { viewers })).length).toBe(1);
  expect(asksOf(page(1, { viewers, mode: PublishMode.PUBLIC })).length).toBe(0);
});
