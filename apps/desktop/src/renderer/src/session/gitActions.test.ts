import assert from "node:assert/strict";
import { test } from "node:test";
import { gitActionChoices, primaryGitAction, rememberGitAction, type ActionStore } from "./gitActions.ts";

const memory = (): ActionStore => {
  const m = new Map<string, string>();
  return { getItem: (k) => m.get(k) ?? null, setItem: (k, v) => void m.set(k, v) };
};

test("every state with something to deliver goes all the way to a pull request first", () => {
  assert.deepEqual(gitActionChoices("dirty", "none", true)?.actions, ["commitPushPr", "commitPushDraft", "commitPush", "commitOnly"]);
  assert.deepEqual(gitActionChoices("unpushed", "none", true)?.actions, ["pushPr", "pushDraft", "push"]);
  assert.deepEqual(gitActionChoices("pushed", "none", true)?.actions, ["createPr", "createDraft"]);
});

test("an open or draft pull request takes the push, so no new one is offered", () => {
  assert.deepEqual(gitActionChoices("dirty", "open", true)?.actions, ["commitPush", "commitOnly"]);
  assert.deepEqual(gitActionChoices("unpushed", "draft", true)?.actions, ["push"]);
  assert.equal(gitActionChoices("pushed", "open", true), null);
});

test("a closed or merged pull request does not take new work", () => {
  assert.equal(gitActionChoices("dirty", "closed", true)?.slot, "dirty");
  assert.equal(gitActionChoices("dirty", "merged", true)?.slot, "dirty");
});

test("nothing to deliver, or no branch, offers nothing", () => {
  assert.equal(gitActionChoices("clean", "none", true), null);
  assert.equal(gitActionChoices("merged", "merged", true), null);
  assert.equal(gitActionChoices("dirty", "none", false), null);
});

test("a pick from the menu becomes that state's primary action, and only that state's", () => {
  const store = memory();
  const dirty = gitActionChoices("dirty", "none", true)!;
  const unpushed = gitActionChoices("unpushed", "none", true)!;
  assert.equal(primaryGitAction(dirty, store), "commitPushPr");
  rememberGitAction("dirty", "commitPush", store);
  assert.equal(primaryGitAction(dirty, store), "commitPush");
  assert.equal(primaryGitAction(unpushed, store), "pushPr");
});

test("a remembered action the state no longer offers falls back to the first", () => {
  const store = memory();
  rememberGitAction("dirty", "createPr", store);
  assert.equal(primaryGitAction(gitActionChoices("dirty", "none", true)!, store), "commitPushPr");
  store.setItem("git-quick-actions", "not json");
  assert.equal(primaryGitAction(gitActionChoices("dirty", "none", true)!, store), "commitPushPr");
});
