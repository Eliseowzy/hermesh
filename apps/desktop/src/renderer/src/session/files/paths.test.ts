import assert from "node:assert/strict";
import { test } from "node:test";
import { fullPath, plainlyOutside } from "./paths.ts";

test("a file's whole path is written as its machine's system does", () => {
  assert.equal(fullPath("/Users/me/site/", "docs/a.md"), "/Users/me/site/docs/a.md");
  assert.equal(fullPath("C:\\Users\\me\\site", "docs/a.md"), "C:\\Users\\me\\site\\docs\\a.md");
  assert.equal(fullPath("\\\\nas\\site", "docs/a.md"), "\\\\nas\\site\\docs\\a.md");
  for (const whole of ["/etc/hosts", "~/a.zip", "D:\\a.zip"]) assert.equal(fullPath("/Users/me/site", whole), whole);
  assert.equal(fullPath("", "docs/a.md"), "docs/a.md");
});

test("inline code outside the folder is a file from two steps down, and never .git", () => {
  for (const p of ["/Users/me/out/a.zip", "/opt/homebrew", "C:\\Users\\a.zip", "D:/out/a.zip"]) assert.ok(plainlyOutside(p), p);
  // Routes and containers' folders, a share, Git's own.
  for (const p of ["/library", "/tmp/", "/", "C:\\x", "//server/share", "\\\\server\\share\\a", "/Users/me/site/.git", "/Users/me/site/.git/config"]) assert.ok(!plainlyOutside(p), p);
});
