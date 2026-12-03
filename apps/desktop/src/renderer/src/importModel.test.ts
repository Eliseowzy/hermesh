import { test } from "node:test";
import assert from "node:assert/strict";
import { NONE, folderState, itemsOf, onlyOne, summaryOf, pickWorkFolders, pickedOf, summary, toggleFolder, toggleSession, type ImportFolder, type Picks } from "./importModel.ts";

const repo: ImportFolder = { path: "/code/repo", name: "repo", projectId: "repo", temporary: false, count: 186, imported: 6 };
const web: ImportFolder = { path: "/code/web", name: "web", projectId: "", temporary: false, count: 3, imported: 0 };
const tmp: ImportFolder = { path: "/tmp/try", name: "try", projectId: "", temporary: true, count: 4, imported: 0 };
const folders = [repo, web, tmp];

test("a folder ticked whole is every conversation of it not imported, loaded or not", () => {
  const picks = toggleFolder(new Map(), repo);
  assert.equal(folderState(repo, picks.get(repo.path)), "on");
  assert.equal(pickedOf(repo, picks.get(repo.path)), 180);
  assert.deepEqual(itemsOf(picks, folders), [{ folder: "/code/repo", projectId: "repo", wholeFolder: true, nativeIds: [], exceptNativeIds: [] }]);
  assert.equal(toggleFolder(picks, repo).size, 0);
});

test("unticking one of a whole folder excepts it; ticking it again makes the folder whole", () => {
  let picks = toggleFolder(new Map(), repo);
  picks = toggleSession(picks, repo, "r1");
  assert.equal(folderState(repo, picks.get(repo.path)), "mixed");
  assert.equal(pickedOf(repo, picks.get(repo.path)), 179);
  assert.deepEqual(itemsOf(picks, folders)[0].exceptNativeIds, ["r1"]);
  picks = toggleSession(picks, repo, "r1");
  assert.equal(folderState(repo, picks.get(repo.path)), "on");
});

test("conversations ticked one by one; all of a folder's tick its box, still named; none drops it", () => {
  let picks: Picks = new Map();
  for (const id of ["w1", "w2"]) picks = toggleSession(picks, web, id);
  assert.equal(folderState(web, picks.get(web.path)), "mixed");
  assert.deepEqual(itemsOf(picks, folders), [{ folder: "/code/web", projectId: "", wholeFolder: false, nativeIds: ["w1", "w2"], exceptNativeIds: [] }]);
  picks = toggleSession(picks, web, "w3");
  assert.equal(folderState(web, picks.get(web.path)), "on");
  assert.deepEqual(itemsOf(picks, folders)[0].nativeIds, ["w1", "w2", "w3"]);
  for (const id of ["w1", "w2", "w3"]) picks = toggleSession(picks, web, id);
  assert.equal(picks.size, 0);
});

test("the first run ticks the folders of work, not the temporary ones", () => {
  const picks = pickWorkFolders(folders);
  assert.deepEqual([...picks.keys()], ["/code/repo", "/code/web"]);
  assert.deepEqual(summary(picks, folders), { sessions: 183, folders: 2, newProjects: 1 });
});

test("one conversation named alone is imported at once; more, or a folder, make a job", () => {
  const one = toggleSession(new Map(), web, "w2");
  assert.deepEqual(onlyOne(one, folders), { folder: web, nativeId: "w2" });
  // Even when it is all its folder has left.
  const last: typeof web = { ...web, count: 1 };
  assert.deepEqual(onlyOne(toggleSession(new Map(), last, "w9"), [last]), { folder: last, nativeId: "w9" });
  assert.equal(onlyOne(toggleSession(one, web, "w1"), folders), undefined);
  assert.equal(onlyOne(toggleFolder(new Map(), tmp), folders), undefined);
});

// Several agents' conversations go one agent after another: the card counts them all together.
test("an import of several agents adds up, step by step", () => {
  const ImportState = { FAILED: 4 }, ImportWindow = { IMPORT_WINDOW_30_DAYS: 1 };
  const step = (instanceId: string, name: string, expected: number) => ({ instanceId, driver: instanceId, name, items: [], expected });
  const steps = [step("codex", "Codex", 5), step("claude", "Claude Code", 3), step("gemini", "Gemini", 2)];
  const job = (o: object) => ({ jobId: "j", instanceId: "codex", total: 5, done: 0, failed: 0, running: true, stopped: false, items: [], ...o }) as never;
  const at = (n: number, j: object, before = NONE, stopped = false) => ({ machineId: "m", instanceId: steps[n].instanceId, job: job(j), window: ImportWindow.IMPORT_WINDOW_30_DAYS as never, steps, at: n, before: before as never, stopped });

  let s = summaryOf(at(0, { done: 2 }));
  assert.deepEqual([s.done, s.total, s.running, s.step, s.steps, s.agent], [2, 10, true, 1, 3, "Codex"]);
  // Codex ended, Claude Code not begun yet: still going.
  s = summaryOf(at(0, { done: 5, running: false }));
  assert.equal(s.running, true);

  const failed = { nativeId: "c9", projectId: "repo", state: ImportState.FAILED, message: "no answer" };
  const before = { done: 5, failed: 0, total: 5, failures: [] };
  s = summaryOf(at(1, { instanceId: "claude", total: 3, done: 2, failed: 1, running: false, items: [failed] }, before));
  assert.deepEqual([s.done, s.failed, s.total, s.running, s.agent], [7, 1, 10, true, "Claude Code"]);
  assert.deepEqual(s.failures.map((f) => f.instanceId + ":" + f.status.nativeId), ["claude:c9"]);

  // The last ended: done, failures kept to retry.
  s = summaryOf(at(2, { instanceId: "gemini", total: 2, done: 2, running: false }, { done: 7, failed: 1, total: 8, failures: [{ instanceId: "claude", status: failed as never }] }));
  assert.deepEqual([s.done, s.failed, s.total, s.running, s.failures.length], [9, 1, 10, false, 1]);

  // Stopped in Claude Code: it and Gemini's are left.
  s = summaryOf(at(1, { instanceId: "claude", total: 3, done: 1, running: false, stopped: true }, before, true));
  assert.deepEqual([s.running, s.stopped, s.left], [false, true, 4]);
});
