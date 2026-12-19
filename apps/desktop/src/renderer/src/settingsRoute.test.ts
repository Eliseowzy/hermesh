import assert from "node:assert/strict";
import { test } from "node:test";
import { localEnvItem, settingsRoute, settingsUp } from "./settingsRoute.ts";

test("settings links, old and new", () => {
  assert.deepEqual(settingsRoute(""), { page: "account", item: "" });
  assert.deepEqual(settingsRoute("notifications"), { page: "notifications", item: "" });
  assert.deepEqual(settingsRoute("devices"), { page: "devices", item: "" });
  assert.deepEqual(settingsRoute("explore"), { page: "explore", item: "" });
  assert.deepEqual(settingsRoute("grants/g_1"), { page: "grants", item: "g_1" });
  assert.deepEqual(settingsRoute("remote"), { page: "remote", item: "" });
  assert.deepEqual(settingsRoute("providers/codex"), { page: "providers", item: "codex" });
  assert.deepEqual(settingsRoute("machines/m_1"), { page: "env", item: "m_1" });
  assert.deepEqual(settingsRoute("machines/m_1/codex"), { page: "env", item: "m_1/providers/codex" });
  assert.deepEqual(settingsRoute("env/m_1/storage"), { page: "env", item: "m_1/storage" });
  assert.deepEqual(settingsRoute("nope/x"), { page: "account", item: "x" });
});

test("this computer's environment links open its own pages", () => {
  assert.deepEqual(settingsRoute("env"), { page: "general", item: "" });
  assert.deepEqual(settingsRoute("machines"), { page: "general", item: "" });
  assert.deepEqual(settingsRoute("env/this/providers/codex"), { page: "providers", item: "codex" });
  assert.deepEqual(settingsRoute("env/m_me/network", "m_me"), { page: "providers", item: "network" });
  assert.deepEqual(settingsRoute("env/m_me/projects", "m_me"), { page: "projects", item: "" });
  assert.deepEqual(settingsRoute("env/m_me/her", "m_me"), { page: "her", item: "" });
  assert.deepEqual(settingsRoute("env/m_me/screen", "m_me"), { page: "remote", item: "" });
  assert.deepEqual(settingsRoute("env/m_me/storage", "m_me"), { page: "general", item: "storage" });
  assert.deepEqual(settingsRoute("machines/m_me/codex", "m_me"), { page: "providers", item: "codex" });
  assert.deepEqual(settingsRoute("env/m_1", "m_me"), { page: "env", item: "m_1" });
});

test("this computer's pages show its environment's items", () => {
  assert.equal(localEnvItem("providers", "", "m_me"), "m_me/providers");
  assert.equal(localEnvItem("providers", "history", "m_me"), "m_me/providers/history");
  assert.equal(localEnvItem("providers", "network", "m_me"), "m_me/network");
  assert.equal(localEnvItem("general", "storage", "m_me"), "m_me/storage");
  assert.equal(localEnvItem("general", "", "m_me"), undefined);
  assert.equal(localEnvItem("remote", "", "m_me"), undefined);
});

test("back goes one level up, an environment being the top", () => {
  assert.equal(settingsUp("env", "m_1/providers/codex"), "m_1/providers");
  assert.equal(settingsUp("env", "m_1/storage"), "m_1");
  assert.equal(settingsUp("env", "m_1"), "m_1");
  assert.equal(settingsUp("providers", "codex"), "");
  assert.equal(settingsUp("general", "storage"), "");
  assert.equal(settingsUp("grants", "g_1"), "");
});
