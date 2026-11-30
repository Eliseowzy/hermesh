import assert from "node:assert/strict";
import { test } from "node:test";
import { browserPillState, type Browsers } from "./abilities.ts";
import { setProgress, steps, useProgress } from "../firstrun/progress.ts";

function makeBrowsers(overrides: Partial<Browsers> = {}): Browsers {
  return {
    os: "macos",
    controlling: true,
    legacyBackend: false,
    opensInYours: false,
    yours: "off",
    chrome: null,
    program: "Google Chrome",
    window: false,
    allSites: "ask",
    exceptions: [],
    ...overrides,
  };
}

test("browserPillState reflects Chrome connection, site access, and built-in fallback", () => {
  assert.deepEqual(browserPillState(makeBrowsers({ yours: "on", allSites: "act" })), {
    key: "pillChromeFull",
    tone: "ok",
  });
  assert.deepEqual(browserPillState(makeBrowsers({ yours: "on", allSites: "ask" })), {
    key: "pillChromeAsk",
    tone: "warn",
  });
  assert.deepEqual(browserPillState(makeBrowsers({ yours: "on", allSites: "navigate" })), {
    key: "pillChromeAsk",
    tone: "warn",
  });
  assert.deepEqual(browserPillState(makeBrowsers({ yours: "off", controlling: true })), {
    key: "pillBuiltin",
    tone: "ok",
  });
  assert.deepEqual(browserPillState(makeBrowsers({ yours: "off", controlling: false })), {
    key: "pillConnectBrowser",
    tone: "off",
  });
  assert.deepEqual(browserPillState(null), {
    key: "pillConnectBrowser",
    tone: "off",
  });
});

test("Cold Start steps include perms between her and far", () => {
  assert.deepEqual(steps, ["welcome", "team", "her", "perms", "far", "done"]);
  assert.equal(typeof setProgress, "function");
  assert.equal(typeof useProgress, "function");
});
