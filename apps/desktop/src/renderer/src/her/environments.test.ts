import assert from "node:assert/strict";
import { test } from "node:test";
import type { Machine } from "@hermesh/proto/local";
import { environments, envState, herChoices, herDataKept, lacksGrant, neighborEnv, newServer, pickEnvironment, swipeArmed, unreadCount, unreadElsewhere } from "./environments.ts";

type Her = NonNullable<Machine["her"]>;

/**
 * A machine as Watch lists it: online unless said, Her as given (none when undefined). With a platform it has
 * answered: its status has Her in it, as every hermeshd's since Her, unless it is from before Her (beforeHer).
 */
function machine(id: string, name: string, o: { local?: boolean; online?: boolean; her?: Partial<Her>; platform?: string; seen?: number; beforeHer?: boolean } = {}): Machine {
  const her = (h: Partial<Her>) => ({ enabled: false, running: false, version: "", modelReady: false, unsupported: "", unread: 0, error: "", ...h }) as Her;
  return {
    machineId: id,
    machineName: name,
    local: o.local ?? false,
    online: o.online ?? true,
    lastSeen: o.seen === undefined ? undefined : { seconds: BigInt(o.seen), nanos: 0 },
    status: o.platform ? { platform: o.platform, her: o.beforeHer ? undefined : her(o.her ?? {}) } : undefined,
    her: o.her ? her(o.her) : undefined,
  } as Machine;
}

const ready = { enabled: true, running: true, modelReady: true };

test("the environments are the machines Her is on for, this Mac first, then by name", () => {
  const list = [
    machine("m3", "cloud", { her: ready }),
    machine("m4", "work-mac", { her: { enabled: false } }),
    machine("m1", "this", { local: true, her: ready }),
    machine("m2", "Mac mini", { online: false, her: ready }),
    machine("m5", "no-her"),
  ];
  assert.deepEqual(environments(list).map((m) => m.machineId), ["m1", "m3", "m2"]);
});

test("the remembered environment is shown while it is one; else the first", () => {
  const envs = environments([machine("m1", "a", { her: ready }), machine("m2", "b", { her: ready })]);
  assert.equal(pickEnvironment(envs, "m2")?.machineId, "m2");
  assert.equal(pickEnvironment(envs, "m9")?.machineId, "m1");
  assert.equal(pickEnvironment(envs, undefined)?.machineId, "m1");
  assert.equal(pickEnvironment([], "m1"), undefined);
});

test("the sidebar's count is every environment's unread, as Watch brings it", () => {
  const list = [machine("m1", "a", { her: { ...ready, unread: 2 } }), machine("m2", "b", { her: { ...ready, unread: 3 } }), machine("m3", "c", { her: { enabled: false, unread: 9 } })];
  assert.equal(unreadCount(list), 5);
});

test("the next and previous environment follow the menu's order and stop at its ends", () => {
  const envs = environments([machine("m2", "b", { her: ready }), machine("m1", "this", { local: true, her: ready }), machine("m3", "c", { her: ready })]);
  assert.equal(neighborEnv(envs, "m1", 1)?.machineId, "m2");
  assert.equal(neighborEnv(envs, "m2", 1)?.machineId, "m3");
  assert.equal(neighborEnv(envs, "m2", -1)?.machineId, "m1");
  assert.equal(neighborEnv(envs, "m1", -1), undefined);
  assert.equal(neighborEnv(envs, "m3", 1), undefined);
  assert.equal(neighborEnv(envs, "gone", 1), undefined);
});

test("the line above the composer names the other environments with something unread, the most first", () => {
  const envs = [
    machine("m1", "this", { local: true, her: { ...ready, unread: 4 } }),
    machine("m2", "b", { her: { ...ready, unread: 1 } }),
    machine("m3", "c", { her: { ...ready, unread: 3 } }),
    machine("m4", "d", { her: ready }),
    machine("m5", "off", { her: { enabled: false, unread: 9 } }),
  ];
  assert.deepEqual(unreadElsewhere(envs, "m1").map((m) => m.machineId), ["m3", "m2"]);
  assert.deepEqual(unreadElsewhere(envs, "m3").map((m) => m.machineId), ["m1", "m2"]);
});

test("a sideways swipe switches past 22% of the page, and stays set until back under 16%", () => {
  assert.equal(swipeArmed(-100, 800, false), false);
  assert.equal(swipeArmed(-180, 800, false), true);
  assert.equal(swipeArmed(150, 800, false), false);
  assert.equal(swipeArmed(150, 800, true), true);
  assert.equal(swipeArmed(120, 800, true), false);
  assert.equal(swipeArmed(10, 0, false), true);
});

test("an environment's state: offline with when it was seen, starting, failed, no model, ready; this Mac is never offline", () => {
  assert.deepEqual(envState(machine("m", "a", { online: false, seen: 1_800_000_000, her: ready })), { kind: "offline", seen: new Date(1_800_000_000_000) });
  assert.deepEqual(envState(machine("m", "a", { local: true, online: false, her: ready })), { kind: "ready" });
  assert.deepEqual(envState(machine("m", "a", { her: { enabled: true } })), { kind: "starting" });
  assert.deepEqual(envState(machine("m", "a", { her: { enabled: true, error: "her exited: status 1" } })), { kind: "failed", error: "her exited: status 1" });
  assert.deepEqual(envState(machine("m", "a", { her: { enabled: true, running: true } })), { kind: "noModel" });
});

test("the first run offers this Mac first, then machines that can run Her, then those that can't and why", () => {
  const choices = herChoices([
    machine("w", "gaming-pc", { platform: "windows/amd64" }),
    machine("p", "old-pc", { platform: "windows/amd64", her: { unsupported: "windows" } }),
    machine("o", "old-mac", { online: false, platform: "darwin/arm64" }),
    machine("c", "cloud", { platform: "linux/amd64" }),
    machine("l", "this", { local: true, platform: "darwin/arm64" }),
    machine("e", "already", { platform: "linux/amd64", her: ready }),
    machine("n", "nas", { platform: "linux/arm", her: { unsupported: "no her" } }),
    // From before Her: it answers, without Her in its status. Not read yet: unknown, so it may be chosen.
    machine("b", "homeserver", { platform: "linux/amd64", beforeHer: true }),
    machine("u", "unread"),
  ]);
  assert.deepEqual(
    choices.map((c) => [c.machine.machineId, c.why, c.detail]),
    [
      ["l", null, undefined],
      ["c", null, undefined],
      ["w", null, undefined],
      ["u", null, undefined],
      ["b", "needsUpdate", undefined],
      ["n", "unsupported", "no her"],
      ["o", "offline", undefined],
      ["p", "windows", undefined],
    ],
  );
  // Never on there, so Machine.her is not kept: what it says of Her is in its status.
  const nas = machine("n", "nas", { platform: "linux/arm", her: { unsupported: "no her" } });
  assert.equal(herChoices([{ ...nas, her: undefined }])[0].why, "unsupported");
  // A PC running the app: its own machine runs Her too.
  assert.equal(herChoices([machine("l", "this", { local: true, platform: "windows/amd64" })])[0].why, null);
  // A Hermesh from before her ran on Windows says it can't, whatever the platform says.
  assert.equal(herChoices([machine("x", "box", { her: { unsupported: "windows" } })])[0].why, "windows");
});

test("a new server is offered once it is paired, online and able to run Her; never a machine there before", () => {
  const before = new Set(["l", "c"]);
  const there = [machine("l", "this", { local: true, platform: "darwin/arm64" }), machine("c", "cloud", { platform: "linux/amd64" })];
  assert.equal(newServer(there, before), undefined);
  assert.equal(newServer([...there, machine("n", "her-1", { online: false, platform: "linux/amd64" })], before), undefined);
  assert.equal(newServer([...there, machine("n", "her-1", { platform: "linux/amd64", her: { unsupported: "no her" } })], before), undefined);
  assert.equal(newServer([...there, machine("n", "her-1", { platform: "linux/amd64", her: {} })], before)?.machineId, "n");
});

test("Her lacks her grant while she is on, her machine keeps a key for her, and she holds none", () => {
  const key = new Uint8Array([1, 2, 3]);
  const none = new Uint8Array();
  assert.equal(lacksGrant(machine("m1", "a", { her: { ...ready, clientPublicKey: key, mesh: false } }).her), true);
  // She holds it.
  assert.equal(lacksGrant(machine("m1", "a", { her: { ...ready, clientPublicKey: key, mesh: true } }).her), false);
  // Software from before the mesh keeps no key for her: nothing to sign.
  assert.equal(lacksGrant(machine("m1", "a", { her: { ...ready, clientPublicKey: none, mesh: false } }).her), false);
  // Off, turning her on signs it.
  assert.equal(lacksGrant(machine("m1", "a", { her: { enabled: false, clientPublicKey: key, mesh: false } }).her), false);
  assert.equal(lacksGrant(machine("m1", "a").her), false);
});

test("Her's data is kept as the machine says while it answers, else as last seen", () => {
  const her = (data: boolean) => ({ enabled: false, data }) as Her;
  // Offline: what this device kept.
  assert.equal(herDataKept(machine("m1", "a", { online: false, her: { data: true } })), true);
  // Answering: its status, over what was kept.
  assert.equal(herDataKept({ ...machine("m1", "a", { her: { data: true } }), status: { her: her(false) } } as Machine), false);
  assert.equal(herDataKept({ ...machine("m1", "a"), status: { her: her(true) } } as Machine), true);
  // Never on, or software older than HerStatus.data.
  assert.equal(herDataKept(machine("m1", "a")), false);
  assert.equal(herDataKept(machine("m1", "a", { her: { enabled: false } })), false);
});
