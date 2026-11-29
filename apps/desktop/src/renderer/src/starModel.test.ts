import { test } from "node:test";
import assert from "node:assert/strict";
import {
  canPersistStarDismissal,
  canShowStarPromptNow,
  dismissStarPrompt,
  isStarDismissed,
  qualifiesForStarPrompt,
  STAR_DISMISSED_KEY,
  type StarSessionLike,
} from "./starModel.ts";

const STATUS = {
  RUNNING: 3,
  IDLE: 4,
  ARCHIVED: 5,
  CRASHED: 8,
  WAITING_INPUT: 9,
} as const;

function session(id: string, patch: Partial<StarSessionLike> = {}): StarSessionLike {
  return {
    sessionId: id,
    machineId: "m-local",
    agent: "claude",
    createdBy: "owner",
    status: STATUS.IDLE,
    updatedAt: { seconds: 100n },
    progress: { turnCount: 1 },
    ...patch,
  };
}

test("qualifiesForStarPrompt: 1 completed local coding-agent task dispatched by Her qualifies immediately", () => {
  const machines = [
    { machineId: "m-local", local: true },
    { machineId: "m-remote", local: false },
  ];
  const clients = [{ clientId: "c-her", herMachineId: "m-local" }];

  // Dispatched by Her's machine grant on this computer -> qualifies with a single session.
  assert.equal(
    qualifiesForStarPrompt({
      sessions: [session("s1", { createdBy: "c-her" })],
      clients,
      machines,
    }),
    true,
  );

  // Dispatched as a child of a Her conversation on this computer -> qualifies with a single session.
  assert.equal(
    qualifiesForStarPrompt({
      sessions: [session("s1", { lineage: { relationship: "her", parentSessionId: "h1" } })],
      clients: [],
      machines,
    }),
    true,
  );

  // Archived after finishing cleanly still counts.
  assert.equal(
    qualifiesForStarPrompt({
      sessions: [session("s1", { createdBy: "c-her", status: STATUS.ARCHIVED })],
      clients,
      machines,
    }),
    true,
  );
});

test("qualifiesForStarPrompt: non-local, Her-chat-only, running, failed, or interrupted single tasks do not fast-track", () => {
  const machines = [
    { machineId: "m-local", local: true },
    { machineId: "m-remote", local: false },
  ];
  const clients = [{ clientId: "c-her", herMachineId: "m-local" }];

  // Remote machine only (not this computer's agent) -> does not trigger 1-task fast path.
  assert.equal(
    qualifiesForStarPrompt({
      sessions: [session("s-remote", { createdBy: "c-her", machineId: "m-remote" })],
      clients,
      machines,
    }),
    false,
  );

  // Only chatting with Her herself without dispatching a coding agent -> 1 session is not enough.
  assert.equal(
    qualifiesForStarPrompt({
      sessions: [session("h1", { agent: "her" })],
      clients,
      machines,
    }),
    false,
  );

  // Still running, crashed, or interrupted -> does not count.
  for (const bad of [
    session("s-run", { createdBy: "c-her", status: STATUS.RUNNING }),
    session("s-crash", { createdBy: "c-her", status: STATUS.CRASHED }),
    session("s-int", { createdBy: "c-her", progress: { turnCount: 1, lastFailure: { kind: 4, message: "interrupted" } } }),
  ]) {
    assert.equal(qualifiesForStarPrompt({ sessions: [bad], clients, machines }), false);
  }
});

test("qualifiesForStarPrompt: regular owner sessions qualify at 3 completed sessions or 5 completed turns", () => {
  const machines = [{ machineId: "m-local", local: true }];
  assert.equal(
    qualifiesForStarPrompt({
      sessions: [session("s1"), session("s2")],
      clients: [],
      machines,
    }),
    false,
  );
  assert.equal(
    qualifiesForStarPrompt({
      sessions: [session("s1"), session("s2"), session("s3")],
      clients: [],
      machines,
    }),
    true,
  );
  assert.equal(
    qualifiesForStarPrompt({
      sessions: [session("s1", { progress: { turnCount: 3 } }), session("s2", { progress: { turnCount: 2 } })],
      clients: [],
      machines,
    }),
    true,
  );
});

test("canShowStarPromptNow: enforces trusted-device, UI overlay, attention, and fresh-failure guardrails", () => {
  const okBase = {
    status: { initialized: true, signedOut: false, machineOnly: false },
    sessions: [session("s1", { updatedAt: { seconds: 200n } })],
    pairingsCount: 0,
    hasSheet: false,
    searching: false,
    hasScreenPanel: false,
    herWaits: 0,
  };
  assert.equal(canShowStarPromptNow(okBase), true);
  assert.equal(canShowStarPromptNow({ ...okBase, status: { initialized: true, machineOnly: true } }), false);
  assert.equal(canShowStarPromptNow({ ...okBase, status: { initialized: true, signedOut: true } }), false);
  assert.equal(canShowStarPromptNow({ ...okBase, pairingsCount: 1 }), false);
  assert.equal(canShowStarPromptNow({ ...okBase, hasSheet: true }), false);
  assert.equal(canShowStarPromptNow({ ...okBase, searching: true }), false);
  assert.equal(canShowStarPromptNow({ ...okBase, hasScreenPanel: true }), false);
  assert.equal(canShowStarPromptNow({ ...okBase, herWaits: 1 }), false);

  // A session waiting on the owner blocks prompting.
  assert.equal(
    canShowStarPromptNow({
      ...okBase,
      sessions: [session("s-ok", { updatedAt: { seconds: 300n } }), session("s-wait", { status: STATUS.WAITING_INPUT, updatedAt: { seconds: 100n } })],
    }),
    false,
  );

  // Latest active/settled session failed -> hold off; once a newer session succeeds, allowed again.
  const olderFail = session("s-fail", { status: STATUS.CRASHED, updatedAt: { seconds: 150n } });
  assert.equal(canShowStarPromptNow({ ...okBase, sessions: [olderFail] }), false);
  assert.equal(
    canShowStarPromptNow({
      ...okBase,
      sessions: [olderFail, session("s-newer-ok", { updatedAt: { seconds: 250n } })],
    }),
    true,
  );
});

test("dismissal helpers persist once and refuse to prompt when storage is broken", () => {
  const map = new Map<string, string>();
  const storage = {
    getItem: (k: string) => map.get(k) ?? null,
    setItem: (k: string, v: string) => void map.set(k, v),
    removeItem: (k: string) => void map.delete(k),
  };
  assert.equal(canPersistStarDismissal(storage), true);
  assert.equal(isStarDismissed(storage), false);
  assert.equal(dismissStarPrompt(storage), true);
  assert.equal(map.get(STAR_DISMISSED_KEY), "1");
  assert.equal(isStarDismissed(storage), true);

  const broken = {
    getItem: () => null,
    setItem: () => {
      throw new Error("QuotaExceededError");
    },
  };
  assert.equal(canPersistStarDismissal(broken), false);
});
