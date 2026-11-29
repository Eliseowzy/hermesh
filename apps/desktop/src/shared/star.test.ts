import { test } from "node:test";
import assert from "node:assert/strict";
import { classifyGhStarCheck } from "./star.ts";

test("classifyGhStarCheck maps 204 success to starred and 404 to canStar", () => {
  assert.equal(classifyGhStarCheck({ ok: true, output: "" }), "starred");
  assert.equal(classifyGhStarCheck({ ok: false, code: 1, output: "gh: Not Found (HTTP 404)\n" }), "canStar");
});

test("classifyGhStarCheck falls back to openWeb when gh is missing or unauthenticated", () => {
  assert.equal(classifyGhStarCheck({ ok: false, code: "ENOENT", output: "spawn gh ENOENT" }), "openWeb");
  assert.equal(classifyGhStarCheck({ ok: false, code: 4, output: "To get started with GitHub CLI, please run: gh auth login" }), "openWeb");
  assert.equal(classifyGhStarCheck({ ok: false, code: 1, output: "gh: Bad credentials (HTTP 401)" }), "openWeb");
  assert.equal(classifyGhStarCheck({ ok: false, code: 1, output: "gh: Resource not accessible by personal access token (HTTP 403)" }), "openWeb");
});

test("classifyGhStarCheck stays offline on network or server failures", () => {
  assert.equal(classifyGhStarCheck({ ok: false, code: 1, output: "error connecting to api.github.com" }), "offline");
  assert.equal(classifyGhStarCheck({ ok: false, code: 1, output: "HTTP 502 Bad Gateway" }), "offline");
});
