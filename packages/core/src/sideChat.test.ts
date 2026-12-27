import { expect, test } from "vitest";
import { create } from "@bufbuild/protobuf";
import { SessionStatus, SideChatSummarySchema } from "@hermesh/proto/session";
import { sideChatUnread, sideCommand } from "./sideChat";

test("/btw and /side take the question after them", () => {
  expect(sideCommand("/btw 做到哪一步了？")).toBe("做到哪一步了？");
  expect(sideCommand("/side why 3 times?")).toBe("why 3 times?");
  expect(sideCommand("/btw first line\nsecond line")).toBe("first line\nsecond line");
  expect(sideCommand("/btw")).toBe("");
  expect(sideCommand("/btw  ")).toBe("");
  for (const other of ["/btwx", "/sidebar 1", "btw what", "see /btw x", "/b", ""]) expect(sideCommand(other), other).toBe(null);
});

test("an answer is unread once its turn ended and until it is seen", () => {
  const side = (status: SessionStatus, turnCount: number, seenTurns: number) => create(SideChatSummarySchema, { status, turnCount, seenTurns });
  expect(sideChatUnread(undefined)).toBe(false);
  expect(sideChatUnread(side(SessionStatus.IDLE, 0, 0))).toBe(false);
  expect(sideChatUnread(side(SessionStatus.RUNNING, 1, 0))).toBe(false);
  expect(sideChatUnread(side(SessionStatus.IDLE, 1, 0))).toBe(true);
  expect(sideChatUnread(side(SessionStatus.IDLE, 1, 1))).toBe(false);
  expect(sideChatUnread(side(SessionStatus.RUNNING, 2, 0))).toBe(true);
  expect(sideChatUnread(side(SessionStatus.CRASHED, 2, 1))).toBe(true);
});
