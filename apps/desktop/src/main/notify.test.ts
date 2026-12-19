import assert from "node:assert/strict";
import test from "node:test";
import {
  createNotifier,
  guardNotice,
  MAX_NOTIFICATION_ID_UTF16,
  nativeNotificationId,
  type NativeNotification,
  type NativeNotificationOptions,
} from "./notifyPost.ts";

function utf16Length(value: string): number {
  return Buffer.from(value, "utf16le").length / 2;
}

/** Enforces Electron 44.9.0's Windows Notification::New check (`kMaxTagLength = 64`). */
function createWindowsMockEnv() {
  const created: Array<{
    opts: NativeNotificationOptions;
    shown: number;
    closed: number;
    triggerClick(): void;
  }> = [];
  const opened: string[] = [];
  const warnings: Array<{ msg: string; err: unknown }> = [];

  const createNotification = (opts: NativeNotificationOptions): NativeNotification => {
    if (opts.id.length > 0 && utf16Length(opts.id) > MAX_NOTIFICATION_ID_UTF16) {
      throw new Error("Notification id exceeds Windows limit of 64 UTF-16 characters");
    }
    let onClick: (() => void) | undefined;
    const record = {
      opts,
      shown: 0,
      closed: 0,
      triggerClick: () => onClick?.(),
    };
    created.push(record);
    return {
      on(event, listener) {
        if (event === "click") onClick = listener;
      },
      show() {
        record.shown++;
      },
      close() {
        record.closed++;
      },
    };
  };

  const notifier = createNotifier({
    mac: false,
    createNotification,
    onOpen: (target) => opened.push(target),
    onWarn: (msg, err) => warnings.push({ msg, err }),
  });

  return { notifier, created, opened, warnings };
}

test("67-char Her notification keys map to stable <=64-char Windows tags while keeping logical posted keys", () => {
  const machineId = "m_abcdefghij23456789012345"; // 26 chars (MachineID format)
  const botA = "0196ed12-3456-7890-abcd-ef123456789a"; // 36 chars (UUIDv7)
  const botB = "0196ed12-3456-7890-abcd-ef123456789b"; // differs only past char 64 in logical key
  const logicalA = `her-${machineId}-${botA}`;
  const logicalB = `her-${machineId}-${botB}`;
  assert.equal(logicalA.length, 67);
  assert.equal(logicalA.slice(0, 64), logicalB.slice(0, 64));

  const env = createWindowsMockEnv();
  env.notifier.post(logicalA, "Her", "Linux Box", "Task finished", `her:${machineId}`);

  assert.equal(env.warnings.length, 0);
  assert.equal(env.created.length, 1);
  assert.equal(env.created[0].shown, 1);
  assert.ok(utf16Length(env.created[0].opts.id) <= MAX_NOTIFICATION_ID_UTF16);
  assert.match(env.created[0].opts.id, /^[A-Za-z0-9_-]{1,64}$/);
  assert.equal(env.created[0].opts.body, "Linux Box\nTask finished");
  assert.equal(env.notifier.posted.length, 1);
  assert.equal(env.notifier.posted[0].id, logicalA);

  env.created[0].triggerClick();
  assert.deepEqual(env.opened, [`her:${machineId}`]);

  // Reposting the same logical key closes the prior toast and reuses the exact native tag.
  env.notifier.post(logicalA, "Her", "Linux Box", "Approval needed", `her:${machineId}`);
  assert.equal(env.created[0].closed, 1);
  assert.equal(env.created.length, 2);
  assert.equal(env.created[1].opts.id, env.created[0].opts.id);
  assert.equal(env.notifier.posted.length, 1);
  assert.equal(env.notifier.posted[0].body, "Approval needed");

  // Another bot sharing the first 64 logical chars gets a distinct native tag (no truncation collision).
  env.notifier.post(logicalB, "Researcher", "Linux Box", "Report ready", `her:${machineId}`);
  assert.equal(env.created.length, 3);
  assert.notEqual(env.created[2].opts.id, env.created[1].opts.id);
  assert.equal(env.notifier.posted.length, 2);

  // Prefix withdrawal (`her-${machineId}-`) still finds and closes every bot notice on that machine.
  for (const p of env.notifier.posted.filter((x) => x.id.startsWith(`her-${machineId}-`))) {
    env.notifier.withdraw(p.id);
  }
  assert.equal(env.notifier.posted.length, 0);
  assert.equal(env.created[1].closed, 1);
  assert.equal(env.created[2].closed, 1);
});

test("nativeNotificationId preserves short safe IDs and hashes unsafe, sha256-prefixed, or overlong UTF-16 IDs without collision", () => {
  const sessionKey = "session-turnDone-s_kouddhys_01m9pqadqsbqf663f2ay3y7sd6";
  assert.equal(sessionKey.length, 54);
  assert.equal(nativeNotificationId(sessionKey), sessionKey);

  // A literal "sha256-..." logical key is hashed so it can never collide with another key's digest.
  const crafted = `sha256-${"a".repeat(57)}`;
  assert.equal(crafted.length, 64);
  assert.notEqual(nativeNotificationId(crafted), crafted);
  assert.equal(utf16Length(nativeNotificationId(crafted)), MAX_NOTIFICATION_ID_UTF16);

  // Emoji/Unicode characters and punctuation are hashed to safe <=64-char ASCII tags.
  const unicodeKey = `pairing-🐱-${"测".repeat(30)}`;
  const mapped = nativeNotificationId(unicodeKey);
  assert.match(mapped, /^sha256-[0-9a-f]{57}$/);
  assert.equal(utf16Length(mapped), MAX_NOTIFICATION_ID_UTF16);
});

test("notification constructor, show, close, and notice-handler throws are isolated without corrupting posted state", () => {
  const warnings: string[] = [];
  let mode: "throwConstruct" | "throwShow" | "throwClose" | "ok" = "throwConstruct";

  const notifier = createNotifier({
    mac: false,
    createNotification() {
      if (mode === "throwConstruct") throw new Error("platform notification unavailable");
      return {
        on() {},
        show() {
          if (mode === "throwShow") throw new Error("toast show rejected");
        },
        close() {
          if (mode === "throwClose") throw new Error("toast close rejected");
        },
      };
    },
    onOpen() {},
    onWarn: (msg) => warnings.push(msg),
  });

  // Constructor throw: swallowed, no ghost entry left in posted.
  assert.doesNotThrow(() => notifier.post("her-m_1-b_1", "Her", "", "first", "her:m_1"));
  assert.equal(notifier.posted.length, 0);
  assert.equal(warnings.length, 1);

  // show() throw: swallowed, provisional entry cleaned out of posted.
  mode = "throwShow";
  assert.doesNotThrow(() => notifier.post("her-m_1-b_1", "Her", "", "second", "her:m_1"));
  assert.equal(notifier.posted.length, 0);
  assert.equal(warnings.length, 2);

  // Subsequent healthy notification succeeds normally.
  mode = "ok";
  notifier.post("her-m_1-b_1", "Her", "", "third", "her:m_1");
  assert.equal(notifier.posted.length, 1);

  // close() throw during withdraw: swallowed, posted still cleaned up.
  mode = "throwClose";
  assert.doesNotThrow(() => notifier.withdraw("her-m_1-b_1"));
  assert.equal(notifier.posted.length, 0);
  assert.equal(warnings.length, 3);

  // Watch-loop guardNotice isolates unexpected exceptions from tearing down the stream.
  assert.doesNotThrow(() =>
    guardNotice(
      () => {
        throw new Error("synthetic notice failure");
      },
      (msg) => warnings.push(msg),
    ),
  );
  assert.equal(warnings[3], "hermeshd notice:");
});
