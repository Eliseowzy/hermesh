import assert from "node:assert/strict";
import { test } from "node:test";
import type { RuntimeMode } from "@hermesh/proto/identity";
import {
  clearBranchBase,
  clearPendingCheckoutBranch,
  forgetHer,
  forgetProjectChoices,
  forgetWorktree,
  pendingCheckoutBranch,
  remember,
  rememberBranch,
  rememberEffort,
  rememberHer,
  rememberMode,
  rememberSelection,
  rememberTarget,
  rememberWorktree,
  remembered,
  rememberedBranch,
  rememberedEffort,
  rememberedHer,
  rememberedMode,
  rememberedProjectMachine,
  rememberedSelection,
  rememberedWorktree,
  setPendingCheckoutBranch,
  type ChoiceStore,
} from "./choiceMemory.ts";

function memStore(): ChoiceStore {
  const map = new Map<string, string>();
  return {
    getItem: (k) => map.get(k) ?? null,
    setItem: (k, v) => void map.set(k, v),
  };
}

test("working copy choices are remembered per machine and project independently", () => {
  const s = memStore();
  assert.equal(rememberedWorktree("mac-1", "hermesh", s), undefined);

  rememberWorktree("mac-1", "hermesh", false, s);
  rememberWorktree("mac-1", "website", true, s);
  rememberWorktree("devbox", "hermesh", true, s);
  rememberWorktree("mac-1", "scratch", false, s);

  assert.equal(rememberedWorktree("mac-1", "hermesh", s), false);
  assert.equal(rememberedWorktree("mac-1", "website", s), true);
  assert.equal(rememberedWorktree("devbox", "hermesh", s), true);
  assert.equal(rememberedWorktree("mac-1", "scratch", s), undefined);
});

test("remembering a started session preserves other projects' working copy choices", () => {
  const s = memStore();
  rememberWorktree("mac-1", "hermesh", false, s);

  remember(
    "mac-1",
    {
      projectId: "website",
      sel: { instanceId: "claude", model: "opus", options: {} },
      mode: 3 as RuntimeMode,
      worktree: true,
    },
    s,
  );

  assert.equal(remembered(s).machineId, "mac-1");
  assert.equal(remembered(s).byMachine["mac-1"]?.projectId, "website");
  assert.equal(rememberedProjectMachine("website", s), "mac-1");
  assert.equal(rememberedWorktree("mac-1", "hermesh", s), false);
  assert.equal(rememberedWorktree("mac-1", "website", s), true);

  forgetWorktree("mac-1", "hermesh", s);
  assert.equal(rememberedWorktree("mac-1", "hermesh", s), undefined);
  assert.equal(rememberedWorktree("mac-1", "website", s), true);
});

test("Her model choice is remembered per machine independently of coding agent choices", () => {
  const s = memStore();
  remember("mac-1", { projectId: "website", sel: { instanceId: "claude", model: "opus", options: {} }, mode: 3 as RuntimeMode }, s);

  rememberHer("mac-1", { instanceId: "her", model: "deepseek/v4", options: {} }, s);
  assert.deepEqual(rememberedHer("mac-1", s), { instanceId: "her", model: "deepseek/v4", options: {} });
  assert.equal(rememberedHer("mac-2", s), undefined);
  assert.equal(remembered(s).byMachine["mac-1"]?.sel?.instanceId, "claude");

  forgetHer("mac-1", s);
  assert.equal(rememberedHer("mac-1", s), undefined);
  assert.equal(remembered(s).byMachine["mac-1"]?.sel?.model, "opus");
});

test("clicking machine, project, branch, model, effort and permission mode persists immediately per project", () => {
  const s = memStore();

  rememberTarget("devbox", "hermesh", s);
  assert.equal(remembered(s).machineId, "devbox");
  assert.equal(remembered(s).byMachine["devbox"]?.projectId, "hermesh");
  assert.equal(rememberedProjectMachine("hermesh", s), "devbox");

  // Switching to scratch updates active machine/project without binding scratch in byProject.
  rememberTarget("mac-1", "scratch", s);
  assert.equal(remembered(s).machineId, "mac-1");
  assert.equal(remembered(s).byMachine["mac-1"]?.projectId, "scratch");
  assert.equal(rememberedProjectMachine("scratch", s), undefined);
  assert.equal(rememberedProjectMachine("hermesh", s), "devbox");

  // A machine picked without choosing a project: only the machine, its project left as it was.
  rememberTarget("devbox", "", s);
  assert.equal(remembered(s).machineId, "devbox");
  assert.equal(remembered(s).byMachine["devbox"]?.projectId, "hermesh");
  rememberTarget("mac-1", "scratch", s);

  // Worktree base branch & fromRemote are stored per (machine, project); clearing stale base keeps fromRemote.
  rememberBranch("devbox", "hermesh", { base: "develop", fromRemote: true }, s);
  rememberBranch("devbox", "website", { base: "release", fromRemote: false }, s);
  rememberBranch("devbox", "scratch", { base: "main", fromRemote: true }, s);
  assert.deepEqual(rememberedBranch("devbox", "hermesh", s), { base: "develop", fromRemote: true });
  assert.deepEqual(rememberedBranch("devbox", "website", s), { base: "release", fromRemote: false });
  assert.deepEqual(rememberedBranch("devbox", "scratch", s), { base: undefined, fromRemote: undefined });

  clearBranchBase("devbox", "hermesh", s);
  assert.deepEqual(rememberedBranch("devbox", "hermesh", s), { base: undefined, fromRemote: true });

  // Checkout branch (`on`) stays only for the unsent draft and clears once started.
  setPendingCheckoutBranch("devbox", "hermesh", "feat/login");
  assert.equal(pendingCheckoutBranch("devbox", "hermesh"), "feat/login");
  assert.equal(pendingCheckoutBranch("devbox", "website"), "");
  clearPendingCheckoutBranch("devbox", "hermesh");
  assert.equal(pendingCheckoutBranch("devbox", "hermesh"), "");

  // Model selection is remembered per project with machine-level fallback for unconfigured projects.
  rememberSelection("devbox", "hermesh", { instanceId: "codex", model: "gpt-5.4", options: {} }, "high", s);
  rememberSelection("devbox", "website", { instanceId: "claude", model: "sonnet", options: {} }, undefined, s);
  assert.equal(rememberedSelection("devbox", "hermesh", s)?.model, "gpt-5.4");
  assert.equal(rememberedSelection("devbox", "website", s)?.model, "sonnet");
  assert.equal(rememberedSelection("devbox", "fresh-repo", s)?.model, "sonnet");
  assert.equal(rememberedEffort(s), "high");
  rememberEffort("low", s);
  assert.equal(rememberedEffort(s), "low");

  // Permission mode is remembered per project with machine-level fallback for unconfigured projects.
  rememberMode("devbox", "scratch", 4 as RuntimeMode, s);
  assert.equal(rememberedMode("devbox", "scratch", s), 4 as RuntimeMode);
  assert.equal(rememberedMode("devbox", "hermesh", s), 4 as RuntimeMode);
  assert.equal(rememberedMode("mac-1", "hermesh", s), undefined);
  rememberMode("devbox", "hermesh", 1 as RuntimeMode, s);
  rememberMode("devbox", "website", 2 as RuntimeMode, s, false);
  assert.equal(remembered(s).byMachine.devbox?.projectId, "hermesh");
  assert.equal(rememberedMode("devbox", "scratch", s), 4 as RuntimeMode);
  assert.equal(rememberedMode("devbox", "hermesh", s), 1 as RuntimeMode);
  assert.equal(rememberedMode("devbox", "fresh-repo", s), 2 as RuntimeMode);

  // Removing a project forgets its explicit overrides (falling back to machine mode) and preferred-machine mapping.
  forgetProjectChoices("devbox", "hermesh", s);
  assert.equal(rememberedProjectMachine("hermesh", s), undefined);
  assert.equal(rememberedMode("devbox", "hermesh", s), 2 as RuntimeMode);
  assert.deepEqual(rememberedBranch("devbox", "hermesh", s), { base: undefined, fromRemote: undefined });
  assert.equal(rememberedMode("devbox", "scratch", s), 4 as RuntimeMode);
});
