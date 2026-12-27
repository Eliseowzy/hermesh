import { test } from "node:test";
import assert from "node:assert/strict";
import type { Machine } from "@hermesh/proto/local";
import type { ScreenStatus } from "@hermesh/proto/machine";
import { canShowRemoteDesktopInMenu, macosScreenPermissions, remoteDesktopOf, screenState } from "./screenModel.ts";

function makeScreen(s: Partial<ScreenStatus>): ScreenStatus {
  return {
    available: false,
    viewer: "",
    session: "",
    off: false,
    way: "",
    error: "",
    canControl: false,
    ...s,
  } as unknown as ScreenStatus;
}

function makeMachine(opts: { local?: boolean; online?: boolean; screen?: Partial<ScreenStatus> | null }): Machine {
  return {
    machineId: "m_1",
    machineName: "mac-mini",
    local: opts.local ?? false,
    online: opts.online ?? true,
    status: {
      platform: "darwin/arm64",
      screen: opts.screen ? makeScreen(opts.screen) : undefined,
    },
  } as unknown as Machine;
}

test("screenState classifies ready, off, missing permissions, watch-only, locked, none, and legacy machines", () => {
  assert.deepEqual(screenState(undefined), { kind: "none" });
  assert.deepEqual(screenState(makeMachine({ screen: null })), { kind: "none" });
  assert.deepEqual(
    screenState(makeMachine({ screen: { available: true, way: "darwin", canControl: true } })),
    { kind: "ready", way: "darwin", viewer: "" },
  );
  assert.deepEqual(
    screenState(makeMachine({ screen: { available: false, off: true, way: "x11", canControl: true } })),
    { kind: "off", way: "x11" },
  );
  assert.deepEqual(
    screenState(makeMachine({ screen: { available: true, way: "darwin", error: "screen_recording", canControl: false } })),
    { kind: "permission", way: "darwin", error: "screen_recording", canControl: false },
  );
  assert.deepEqual(
    screenState(makeMachine({ screen: { available: true, way: "darwin", error: "", canControl: false, viewer: "iPhone" } })),
    { kind: "watchOnly", way: "darwin", viewer: "iPhone" },
  );
  assert.deepEqual(
    screenState(makeMachine({ screen: { available: true, way: "gnome", error: "locked", canControl: true } })),
    { kind: "locked", way: "gnome" },
  );
  // Legacy hermeshd before way/canControl fields:
  assert.deepEqual(
    screenState(makeMachine({ screen: { available: true, viewer: "Pad" } })),
    { kind: "ready", way: "", viewer: "Pad" },
  );
});

test("canShowRemoteDesktopInMenu hides local, offline, headless, and machineOnly devices", () => {
  const remoteReady = makeMachine({ local: false, online: true, screen: { available: true, way: "darwin", canControl: true } });
  assert.equal(canShowRemoteDesktopInMenu(remoteReady, true), true);
  assert.equal(canShowRemoteDesktopInMenu(remoteReady, false), false, "machineOnly cannot view remote desktops");

  const localMac = makeMachine({ local: true, online: true, screen: { available: true, way: "darwin", canControl: true } });
  assert.equal(canShowRemoteDesktopInMenu(localMac, true), false, "never shown for this computer itself");

  const offline = makeMachine({ local: false, online: false, screen: { available: true, way: "darwin", canControl: true } });
  assert.equal(canShowRemoteDesktopInMenu(offline, true), false, "offline machine hidden from session more menu");

  const headless = makeMachine({ local: false, online: true, screen: null });
  assert.equal(canShowRemoteDesktopInMenu(headless, true), false, "headless server hidden");

  const missingPerm = makeMachine({ local: false, online: true, screen: { available: true, way: "darwin", error: "screen_recording" } });
  assert.equal(canShowRemoteDesktopInMenu(missingPerm, true), true, "shown so owner gets permission guidance");
});

test("remoteDesktopOf keeps an offline computer's Remote Desktop, to say it is offline", () => {
  const screen = { available: true, way: "darwin", canControl: true };
  assert.equal(remoteDesktopOf(makeMachine({ local: false, online: true, screen }), true), "ready");
  assert.equal(remoteDesktopOf(makeMachine({ local: false, online: false, screen: null }), true), "offline");
  assert.equal(remoteDesktopOf(makeMachine({ local: false, online: true, screen: null }), true), "none", "headless server");
  assert.equal(remoteDesktopOf(makeMachine({ local: true, online: false, screen }), true), "none", "this computer itself");
  assert.equal(remoteDesktopOf(makeMachine({ local: false, online: false, screen: null }), false), "none", "a machine only");
});

test("macosScreenPermissions maps OS version labels and permission booleans without Her", () => {
  const s = makeScreen({ available: true, way: "darwin", error: "screen_recording", canControl: true });
  assert.deepEqual(macosScreenPermissions(s, 15), [
    { kind: "screen", list: "screenAudio", granted: false },
    { kind: "accessibility", list: "accessibility", granted: true },
  ]);
  assert.deepEqual(macosScreenPermissions(s, 27)[1], {
    kind: "accessibility",
    list: "deviceControl",
    granted: true,
  });
});
