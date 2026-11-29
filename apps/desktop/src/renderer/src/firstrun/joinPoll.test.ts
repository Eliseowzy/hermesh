import assert from "node:assert/strict";
import { test } from "node:test";
import { Code, ConnectError } from "@connectrpc/connect";
import { isTerminalConfirmJoinError, waitForJoinApproval, type JoinWaitResult } from "./joinPoll.ts";

const pending: JoinWaitResult = { done: false, matchRequired: false, approvedBy: "", expired: false };
const approved: JoinWaitResult = { done: true, matchRequired: true, approvedBy: "Home Mac", expired: false };

test("waitForJoinApproval: rides through socket hang up and transient unavailable errors until approved", async () => {
  let calls = 0;
  let clock = 1_000;
  const abort = new AbortController();
  const res = await waitForJoinApproval(
    async () => {
      calls++;
      if (calls === 1) throw new ConnectError("hermeshd: socket hang up", Code.Unavailable);
      if (calls === 2) return pending;
      if (calls === 3) throw new ConnectError("hermeshd: connect ECONNREFUSED", Code.Unavailable);
      return approved;
    },
    "ABCD1234",
    abort.signal,
    "expired",
    { retryDelayMs: 5, maxUnavailableMs: 30_000, now: () => (clock += 500) },
  );
  assert.deepEqual(res, approved);
  assert.equal(calls, 4);
});

test("waitForJoinApproval: resets the unavailability window after a healthy poll", async () => {
  let calls = 0;
  let clock = 0;
  const abort = new AbortController();
  const res = await waitForJoinApproval(
    async () => {
      calls++;
      clock += 20_000;
      // 20s unavailable, then one healthy poll, then another 20s unavailable -> both windows < 30s.
      if (calls === 1 || calls === 2) throw new ConnectError("hermeshd: socket hang up", Code.Unavailable);
      if (calls === 3) return pending;
      if (calls === 4) throw new ConnectError("hermeshd: socket hang up", Code.Unavailable);
      return approved;
    },
    "ABCD1234",
    abort.signal,
    "expired",
    { retryDelayMs: 1, maxUnavailableMs: 30_000, now: () => clock },
  );
  assert.deepEqual(res, approved);
  assert.equal(calls, 5);
});

test("waitForJoinApproval: surfaces continuous unavailability past budget, expiry, and non-transient errors", async () => {
  let clock = 0;
  await assert.rejects(
    () =>
      waitForJoinApproval(
        async () => {
          clock += 16_000;
          throw new ConnectError("hermeshd: socket hang up", Code.Unavailable);
        },
        "ABCD1234",
        new AbortController().signal,
        "expired",
        { retryDelayMs: 1, maxUnavailableMs: 30_000, now: () => clock },
      ),
    (e: unknown) => e instanceof ConnectError && e.code === Code.Unavailable,
  );

  await assert.rejects(
    () =>
      waitForJoinApproval(
        async () => ({ done: false, matchRequired: false, approvedBy: "", expired: true }),
        "ABCD1234",
        new AbortController().signal,
        "join request expired",
      ),
    /join request expired/,
  );

  let notFoundCalls = 0;
  await assert.rejects(
    () =>
      waitForJoinApproval(
        async () => {
          notFoundCalls++;
          throw new ConnectError("no such join request", Code.NotFound);
        },
        "ABCD1234",
        new AbortController().signal,
        "expired",
        { retryDelayMs: 1 },
      ),
    (e: unknown) => e instanceof ConnectError && e.code === Code.NotFound,
  );
  assert.equal(notFoundCalls, 1);
});

test("waitForJoinApproval: stops immediately when cancelled during retry backoff", async () => {
  const abort = new AbortController();
  let calls = 0;
  const p = waitForJoinApproval(
    async () => {
      calls++;
      setTimeout(() => abort.abort(), 5);
      throw new ConnectError("hermeshd: socket hang up", Code.Unavailable);
    },
    "ABCD1234",
    abort.signal,
    "expired",
    { retryDelayMs: 60_000 },
  );
  await assert.rejects(p);
  assert.equal(calls, 1);
  assert.equal(abort.signal.aborted, true);
});

test("isTerminalConfirmJoinError: distinguishes lost or exhausted joins from wrong digits and transient errors", () => {
  assert.equal(isTerminalConfirmJoinError(new ConnectError("gone", Code.NotFound)), true);
  assert.equal(isTerminalConfirmJoinError(new ConnectError("three times", Code.PermissionDenied)), true);
  assert.equal(isTerminalConfirmJoinError(new ConnectError("wrong digits", Code.InvalidArgument)), false);
  assert.equal(isTerminalConfirmJoinError(new ConnectError("hermeshd: socket hang up", Code.Unavailable)), false);
});
