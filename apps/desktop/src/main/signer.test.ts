import assert from "node:assert/strict";
import test from "node:test";
import { followExternalSigner, type ExternalSignerStatus, type TimerHandle } from "./signerWatch.ts";

function createFakeTimers() {
  let now = 0;
  let nextId = 1;
  const tasks = new Map<number, { at: number; fn: () => void }>();

  return {
    setTimer(fn: () => void, ms: number): TimerHandle {
      const id = nextId++;
      tasks.set(id, { at: now + ms, fn });
      return id as unknown as TimerHandle;
    },
    clearTimer(handle: TimerHandle) {
      tasks.delete(handle as unknown as number);
    },
    pendingCount() {
      return tasks.size;
    },
    advance(ms: number) {
      const target = now + ms;
      for (;;) {
        let earliestId: number | undefined;
        let earliestAt = Infinity;
        for (const [id, task] of tasks) {
          if (task.at <= target && task.at < earliestAt) {
            earliestAt = task.at;
            earliestId = id;
          }
        }
        if (earliestId === undefined) break;
        const task = tasks.get(earliestId)!;
        tasks.delete(earliestId);
        now = task.at;
        task.fn();
      }
      now = target;
    },
  };
}

test("Windows signer supervision tolerates brief daemon restarts, revives stopped tasks with backoff, and resets on reconnect", () => {
  const timers = createFakeTimers();
  let status: ExternalSignerStatus = { initialized: true, signer: { connected: true, busy: false } };
  let busy = false;
  let linuxReady = 0;
  let winStarts = 0;

  const watcher = followExternalSigner({
    token: "win",
    getStatus: () => status,
    setBusy: (b) => {
      busy = b;
    },
    readyLinuxSigner: () => {
      linuxReady++;
    },
    startWindowsSigner: () => {
      winStarts++;
    },
    setTimer: timers.setTimer,
    clearTimer: timers.clearTimer,
  });

  // Healthy connected signer: no timer armed and no task start.
  watcher.update();
  assert.equal(busy, false);
  assert.equal(timers.pendingCount(), 0);
  assert.equal(winStarts, 0);

  // Brief disconnect during hermeshd restart (< 2s) cancels retry without spawning schtasks.
  status = { initialized: true, signer: { connected: false, busy: false } };
  watcher.update();
  assert.equal(timers.pendingCount(), 1);
  timers.advance(400);
  assert.equal(winStarts, 0);
  status = { initialized: true, signer: { connected: true, busy: true } };
  watcher.update();
  assert.equal(busy, true);
  assert.equal(timers.pendingCount(), 0);
  timers.advance(5_000);
  assert.equal(winStarts, 0);

  // Signer genuinely stops (e.g. after an update or external kill): revives at 2s, backs off 4s -> 8s.
  status = { initialized: true, signer: { connected: false, busy: false } };
  watcher.update();
  assert.equal(busy, false);
  timers.advance(1_999);
  assert.equal(winStarts, 0);
  timers.advance(1);
  assert.equal(winStarts, 1);

  timers.advance(3_999);
  assert.equal(winStarts, 1);
  timers.advance(1);
  assert.equal(winStarts, 2);

  timers.advance(8_000);
  assert.equal(winStarts, 3);

  // Reconnecting clears pending timers and resets backoff to initial 2s.
  status = { initialized: true, signer: { connected: true, busy: false } };
  watcher.update();
  assert.equal(timers.pendingCount(), 0);
  timers.advance(60_000);
  assert.equal(winStarts, 3);

  // Next disconnect starts back at 2s, and wake() triggers immediate start.
  status = { initialized: true, signer: { connected: false, busy: false } };
  watcher.update();
  watcher.wake();
  assert.equal(winStarts, 4);
  assert.equal(linuxReady, 0);

  watcher.stop();
  assert.equal(timers.pendingCount(), 0);
});

test("Windows signer supervision stays idle while uninitialized, signed out, removed, or daemon unreachable, and Linux runs readySigner once", () => {
  const timers = createFakeTimers();
  let status: ExternalSignerStatus = null;
  let winStarts = 0;
  let linuxReady = 0;

  const winWatcher = followExternalSigner({
    token: "win",
    getStatus: () => status,
    setBusy: () => {},
    readyLinuxSigner: () => {},
    startWindowsSigner: () => {
      winStarts++;
    },
    setTimer: timers.setTimer,
    clearTimer: timers.clearTimer,
  });

  for (const inactive of [
    null,
    { initialized: false, signer: { connected: false } },
    { initialized: true, signedOut: true, signer: { connected: false } },
    { initialized: true, removed: true, signer: { connected: false } },
  ] satisfies ExternalSignerStatus[]) {
    status = inactive;
    winWatcher.update();
    winWatcher.wake();
    assert.equal(timers.pendingCount(), 0);
    timers.advance(10_000);
    assert.equal(winStarts, 0);
  }
  winWatcher.stop();

  status = { initialized: false };
  const linuxWatcher = followExternalSigner({
    token: "linux",
    getStatus: () => status,
    setBusy: () => {},
    readyLinuxSigner: () => {
      linuxReady++;
    },
    startWindowsSigner: () => {
      winStarts++;
    },
    setTimer: timers.setTimer,
    clearTimer: timers.clearTimer,
  });
  linuxWatcher.update();
  assert.equal(linuxReady, 0);
  status = { initialized: true };
  linuxWatcher.update();
  linuxWatcher.update();
  assert.equal(linuxReady, 1);
  assert.equal(winStarts, 0);
  linuxWatcher.stop();
});
