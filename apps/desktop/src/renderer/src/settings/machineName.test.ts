import assert from "node:assert/strict";
import test from "node:test";
import { validateMachineName } from "./machineName.ts";

test("preserves uppercase, spaces, Chinese and symbols while collapsing whitespace", () => {
  assert.deepEqual(validateMachineName("MacBook Pro"), { name: "MacBook Pro" });
  assert.deepEqual(validateMachineName("我的电脑"), { name: "我的电脑" });
  assert.deepEqual(validateMachineName("  工作室   Mac \t"), { name: "工作室 Mac" });
  assert.deepEqual(validateMachineName("🏠 Home Mini"), { name: "🏠 Home Mini" });
  assert.deepEqual(validateMachineName("a".repeat(64)), { name: "a".repeat(64) });
  assert.deepEqual(validateMachineName("机".repeat(21)), { name: "机".repeat(21) });
});

test("rejects slash and over-length UTF-8 names, treats whitespace-only as empty", () => {
  assert.deepEqual(validateMachineName("   "), { name: "" });
  assert.deepEqual(validateMachineName("Home/Work"), { name: "", error: "slash" });
  assert.deepEqual(validateMachineName("/"), { name: "", error: "slash" });
  assert.deepEqual(validateMachineName("a".repeat(65)), { name: "", error: "tooLong" });
  assert.deepEqual(validateMachineName("机".repeat(22)), { name: "", error: "tooLong" });
});
