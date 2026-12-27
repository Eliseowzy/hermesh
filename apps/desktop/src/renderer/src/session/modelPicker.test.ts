import assert from "node:assert/strict";
import { test } from "node:test";
import {
  otherProvidersPreview,
  resolveActiveProvider,
  showAgentSwitcher,
  stepAgentOptionIndex,
} from "./modelPicker.ts";

const usable = [
  { instanceId: "claude" },
  { instanceId: "codex" },
  { instanceId: "gemini" },
  { instanceId: "cursor" },
  { instanceId: "qoder" },
];

test("showAgentSwitcher only displays when multiple usable agents exist and search is empty", () => {
  assert.equal(showAgentSwitcher(0, ""), false);
  assert.equal(showAgentSwitcher(1, ""), false);
  assert.equal(showAgentSwitcher(2, ""), true);
  assert.equal(showAgentSwitcher(5, "   "), true);
  assert.equal(showAgentSwitcher(5, "sonnet"), false);
});

test("resolveActiveProvider prefers selected tab, then session provider, then first usable provider", () => {
  assert.equal(resolveActiveProvider(usable, "gemini", "claude")?.instanceId, "gemini");
  assert.equal(resolveActiveProvider(usable, "missing", "codex")?.instanceId, "codex");
  assert.equal(resolveActiveProvider(usable, "missing", "gone")?.instanceId, "claude");
  assert.equal(resolveActiveProvider([], "claude", "claude"), undefined);
});

test("otherProvidersPreview returns up to 3 other providers excluding the active one", () => {
  assert.deepEqual(
    otherProvidersPreview(usable, "claude").map((p) => p.instanceId),
    ["codex", "gemini", "cursor"],
  );
  assert.deepEqual(
    otherProvidersPreview(usable, "codex", 2).map((p) => p.instanceId),
    ["claude", "gemini"],
  );
  assert.deepEqual(otherProvidersPreview([{ instanceId: "claude" }], "claude"), []);
});

test("stepAgentOptionIndex wraps vertically for ArrowDown/ArrowUp and jumps for Home/End", () => {
  assert.equal(stepAgentOptionIndex(0, 4, "ArrowDown"), 1);
  assert.equal(stepAgentOptionIndex(3, 4, "ArrowDown"), 0);
  assert.equal(stepAgentOptionIndex(0, 4, "ArrowUp"), 3);
  assert.equal(stepAgentOptionIndex(2, 4, "ArrowUp"), 1);
  assert.equal(stepAgentOptionIndex(2, 4, "Home"), 0);
  assert.equal(stepAgentOptionIndex(1, 4, "End"), 3);
  assert.equal(stepAgentOptionIndex(1, 4, "ArrowRight"), -1);
  assert.equal(stepAgentOptionIndex(0, 0, "ArrowDown"), -1);
});
