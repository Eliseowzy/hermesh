import { expect, test, type Page } from "@playwright/test";
import { execFileSync } from "node:child_process";
import fs from "node:fs";
import os from "node:os";
import path from "node:path";
import { cli, fixture, gitRepo, launch, navTo, sessionList, snap, expectWords } from "./app";

// Conversations with Her besides her main one (docs/her-conversations.md), as the owner uses them, against her
// itself with her-mock as its model. Run by TestDesktopHerConversations, which needs her built. One story: Her is
// turned on here; a new session goes to Agent the first time; the owner gives it to Her instead (the small cat, then
// ⌘N back and forth), her models first in the model panel; the conversation opens on her own chat, where she asks
// before she starts a coding agent; the session she starts nests under the conversation in the task list, which
// shows the whole tree in progress, folds and unfolds, can't be archived while the child runs, and stops nesting when
// the view says so; the child's news comes back to this conversation, not her main one; and the next new session,
// after the app restarts too, goes to Her again.

type Listed = { sessionId: string; agent: string; title: string; status?: string; lineage?: { parentSessionId?: string; relationship?: string } };

const listed = (page: Page) =>
  page.evaluate(async () => {
    const r = await fetch("app://hermesh/api/hermesh.local.v1.LocalService/ListSessions", { method: "POST", headers: { "content-type": "application/json" }, body: JSON.stringify({ limit: 50 }) });
    return ((await r.json()).sessions ?? []) as Listed[];
  });

test("Her conversations: given to Her from a new session, the work she sends nested under it, its news back in it", async () => {
  test.setTimeout(400_000);
  const profile = fs.mkdtempSync(path.join(os.tmpdir(), "hmdesk-"));
  let { app, page } = await launch(fixture.socket, { profile });
  await page.setViewportSize({ width: 1440, height: 860 });
  const nav = page.locator(".side-nav");

  // Her on, on this Mac.
  await nav.getByRole("button", { name: /^Her/ }).click();
  const choices = page.getByRole("list", { name: "选择 Her 在哪里运行" });
  await choices.getByRole("listitem").filter({ hasText: "这台 Mac" }).getByRole("button", { name: "开启 Her" }).click({ timeout: 60_000 });
  await expect(page.getByText(/^你好，我是 .+，在 .+ 上为你做事/)).toBeVisible({ timeout: 120_000 });

  // A new session goes to Agent the first time, Her small on the right.
  const newSession = async () => {
    await page.getByTestId("nav-new-thread").click();
    await expect(page.getByTestId("presence")).toBeVisible();
  };
  await newSession();
  const presence = page.getByTestId("presence");
  const agent = presence.getByRole("button", { name: "Agent" });
  const her = presence.getByRole("button", { name: "Her", exact: true });
  await expect(agent).toHaveAttribute("aria-pressed", "true");
  await expect(her).toHaveAttribute("title", "交给 Her · Tab");
  await expect(page.getByTestId("thread-page")).toHaveAttribute("data-who", "agent");
  await expect(her.locator(".cat.greet")).toHaveCount(0);
  // Dynamic provider tiles use alpha-following drop-shadow rather than a rectangular box-shadow around the PNG corners.
  const tileStyles = await agent.locator(".pr-tiles > *").evaluateAll((els) =>
    els.map((el) => {
      const cs = getComputedStyle(el);
      return { boxShadow: cs.boxShadow, filter: cs.filter };
    }),
  );
  expect(tileStyles.length).toBeGreaterThanOrEqual(1);
  expect(tileStyles.length).toBeLessThanOrEqual(3);
  for (const s of tileStyles) {
    expect(s.boxShadow).toBe("none");
    expect(s.filter).toContain("drop-shadow");
  }
  await expect(page.getByRole("heading", { level: 1 })).toContainText("里做什么？");
  // On Agent, the model panel shows only coding agent providers (no Her).
  await page.getByTestId("model-picker-trigger").click();
  const agentPanel = page.getByTestId("model-traits-popover");
  await expect(agentPanel.locator("[data-testid^=picker-provider-]").first()).toBeVisible();
  await expect(agentPanel.getByTestId("picker-provider-her")).toHaveCount(0);
  await page.keyboard.press("Escape");
  await snap(page, "her-conv-new-agent");

  // The small cat gives it to Her: she waves hello with compositor-only layers, then settles back to 3 SVGs; ⌘N back to Agent and again to Her.
  await her.click();
  await expect(her).toHaveAttribute("aria-pressed", "true");
  await expect(her.locator(".cat.greet")).toBeVisible();
  const greetAnims = await her.locator(".cat.greet").evaluate((el) =>
    el.getAnimations({ subtree: true }).map((a) => ({
      name: a instanceof CSSAnimation ? a.animationName : "script",
      props: [...new Set((a.effect as KeyframeEffect).getKeyframes().flatMap((k) => Object.keys(k)))].filter((p) => !["offset", "computedOffset", "easing", "composite"].includes(p)),
    })),
  );
  expect(greetAnims.map((a) => a.name)).toEqual(expect.arrayContaining(["cat-wave-body", "cat-wave-arm"]));
  for (const a of greetAnims) expect(a.props.every((p) => p === "transform" || p === "opacity"), `${a.name}: ${a.props}`).toBe(true);
  await expect(her.locator(".cat.greet")).toHaveCount(0, { timeout: 3000 });
  await expect(her.locator(".cat svg")).toHaveCount(3);
  await expect(page.getByRole("heading", { level: 1 })).toHaveText("要 Her 做什么？");
  await expect(page.getByTestId("launch-her-where")).toHaveText(/^Her 在 /);
  const box = page.getByTestId("thread-launch-card").getByRole("textbox");
  await expect(box).toHaveAttribute("aria-placeholder", "发消息给 Her");
  await page.keyboard.press("Meta+N");
  await expect(agent).toHaveAttribute("aria-pressed", "true");
  // Empty box: Tab toggles, and → / ← pick Her / Agent directionally.
  await page.keyboard.press("Tab");
  await expect(her).toHaveAttribute("aria-pressed", "true");
  await page.keyboard.press("ArrowLeft");
  await expect(agent).toHaveAttribute("aria-pressed", "true");
  await page.keyboard.press("ArrowRight");
  await expect(her).toHaveAttribute("aria-pressed", "true");
  // With text in the box: ← moves the caret without switching, while ⇧Tab switches and keeps the draft.
  await box.fill("保留草稿");
  await page.keyboard.press("ArrowLeft");
  await expect(her).toHaveAttribute("aria-pressed", "true");
  await page.keyboard.press("Shift+Tab");
  await expect(agent).toHaveAttribute("aria-pressed", "true");
  await expectWords(box, "保留草稿");
  await page.keyboard.press("Shift+Tab");
  await expect(her).toHaveAttribute("aria-pressed", "true");
  await expectWords(box, "保留草稿");
  await box.fill("");
  await snap(page, "her-conv-new-her");

  // On Her, the model panel shows only Her's models (no coding agent providers), her default marked.
  await page.getByTestId("model-picker-trigger").click();
  const panel = page.getByTestId("model-traits-popover");
  const groups = panel.locator("[data-testid^=picker-provider-]");
  await expect(groups).toHaveCount(1);
  await expect(groups.first()).toHaveAttribute("data-testid", "picker-provider-her");
  await expect(panel.getByTestId("picker-provider-her")).toContainText("默认");
  await page.keyboard.press("Escape");

  // Sent: the conversation opens on Her's chat under the same Her header (avatar + capsule + Progress) as entering Her.
  await box.fill(`[[mock:mesh:session_start:${JSON.stringify({ project: "owner-mac/demo", prompt: "sleep 25s\nsay 做完了", title: "对话派的活" })}]] 开工`);
  await box.press("Enter");
  await expect(page.getByTestId("her-avatar")).toBeVisible({ timeout: 60_000 });
  const convTopCat = page.getByTestId("her-avatar").locator(".cat");
  await expect(convTopCat).toHaveClass(/\bgreet\b/);
  await expect(page.getByTestId("her-cap")).toBeVisible();
  await expect(page.getByTestId("her-progress")).toBeVisible();
  const log = page.getByRole("log", { name: "对话" });
  const approval = page.getByRole("region", { name: "等你批准" });
  await expect(approval).toContainText("owner-mac/demo", { timeout: 60_000 });
  // Once the entry wave finishes while Her's live turn waits on approval, she transitions seamlessly into busy bobbing.
  await expect(convTopCat).not.toHaveClass(/\bgreet\b/, { timeout: 3000 });
  await expect(convTopCat).toHaveClass(/\bbusy\b/);
  expect(await convTopCat.locator(".cat-body").evaluate((e) => getComputedStyle(e).animationName)).toBe("cat-bob");
  await snap(page, "her-conv-approval");
  await approval.getByRole("button", { name: /^允许/ }).click();
  await expect(log.getByRole("button", { name: "对话派的活" })).toBeVisible({ timeout: 60_000 });
  // The capsule speaks of this conversation's tasks (docs/her-team.md §17): the one it sent, at work.
  await expect(page.getByTestId("her-cap-go")).toContainText("1 个进行中", { timeout: 60_000 });

  // In the task list: the conversation, and the work it sent under it.
  let conv = "";
  let child = "";
  await expect
    .poll(async () => {
      const all = await listed(page);
      conv = all.find((s) => s.agent === "her")?.sessionId ?? "";
      child = all.find((s) => s.lineage?.relationship === "her" && s.lineage.parentSessionId === conv)?.sessionId ?? "";
      return !!conv && !!child;
    }, { timeout: 60_000 })
    .toBe(true);
  const list = await sessionList(page);
  const tree = list.locator(".stree").filter({ has: page.locator(`[data-session-id="${conv}"]`) });
  const convRow = tree.locator(`[data-session-id="${conv}"]`);
  const childRow = tree.locator(`.kids [data-session-id="${child}"]`);
  await expect(childRow).toBeVisible({ timeout: 30_000 });
  await expect(childRow).toContainText("对话派的活");
  // The whole tree is in progress while the child works: Her's conversation row carries Her's avatar, shimmer and
  // trailing wave, while the coding child row stays text-only with shimmer and trailing wave.
  await expect(list.getByRole("group", { name: "进行中" }).locator(`[data-session-id="${conv}"]`)).toBeVisible();
  await expect(convRow.locator(".slogo")).toBeVisible();
  await expect(childRow.locator(".slogo")).toHaveCount(0);
  await expect(convRow.locator(".stitle.run")).toBeVisible();
  await expect(convRow.locator(".smeta .run-dots")).toBeVisible();
  await expect(childRow.locator(".smeta .run-dots")).toBeVisible();
  await snap(page, "her-conv-tree");

  // Folded and unfolded: parent row stays visibly running while folded too.
  await convRow.getByRole("button", { name: "收起" }).click();
  await expect(childRow).toBeHidden();
  await page.mouse.move(0, 0);
  await expect(convRow.locator(".stitle.run")).toBeVisible();
  await expect(convRow.locator(".smeta .run-dots")).toBeVisible();
  await convRow.getByRole("button", { name: "展开" }).click();
  await expect(childRow).toBeVisible();

  // Overview also keeps the Her conversation under In Progress (never prematurely in Just Finished) while its child runs.
  await navTo(page, /^概览/);
  await expect(page.getByRole("region", { name: "进行中" }).getByRole("button", { name: /对话派的活/ })).toBeVisible();
  await expect(page.getByRole("region", { name: "进行中" }).getByRole("button", { name: /对话派的活/ })).not.toContainText("→");

  // Entering the Her conversation greets first, then settles to breathing; toggling her panel does not re-greet.
  await convRow.click();
  const topCat = page.getByTestId("her-avatar").locator(".cat");
  await expect(topCat).toHaveClass(/\bgreet\b/);
  expect(await topCat.locator(".cat-body").evaluate((e) => getComputedStyle(e).animationName)).toBe("cat-wave-body");
  await expect(topCat).not.toHaveClass(/\bgreet\b/, { timeout: 3000 });
  await expect(topCat.locator("svg")).toHaveCount(3);
  expect(await topCat.locator(".cat-body").evaluate((e) => getComputedStyle(e).animationName)).toBe("cat-breathe");
  await page.getByTestId("her-avatar").click();
  await expect(page.getByTestId("her-panel")).toBeVisible();
  await expect(topCat).not.toHaveClass(/\bgreet\b/);
  await page.getByTestId("her-avatar").click();
  await expect(page.getByTestId("her-panel")).toBeHidden();
  await expect(topCat).not.toHaveClass(/\bgreet\b/);
  await navTo(page, /^概览/);

  // Not archived while what it sent still runs; the work under it has no pin of its own.
  await convRow.hover();
  await expect(convRow.getByRole("button", { name: "归档" })).toHaveCount(0);
  await convRow.getByRole("button", { name: "更多" }).click();
  const rowMenu = page.getByRole("menu", { name: "更多" });
  await expect(rowMenu.getByRole("menuitem", { name: "归档" })).toBeDisabled();
  await expect(rowMenu.getByRole("menuitem", { name: "归档" })).toHaveAttribute("title", "还有任务在进行");
  await page.keyboard.press("Escape");
  await childRow.hover();
  await childRow.getByRole("button", { name: "更多" }).click();
  await expect(page.getByRole("menu", { name: "更多" }).getByRole("menuitem", { name: "置顶" })).toHaveCount(0);
  await page.keyboard.press("Escape");

  // By project, Her's conversations are a group of their own, right at the top.
  const view = async (pane: RegExp, menu: string, item: string, role: "menuitemradio" | "menuitemcheckbox") => {
    await page.getByRole("button", { name: "视图选项" }).click();
    await page.getByRole("menu", { name: "视图选项" }).getByRole("menuitem", { name: pane }).hover();
    await page.getByRole("menu", { name: menu }).getByRole(role, { name: item }).click();
  };
  await view(/分组/, "分组", "按项目", "menuitemradio");
  await expect(list.getByRole("group").first()).toHaveAttribute("aria-label", "Her");
  await expect(list.getByRole("group", { name: "Her", exact: true }).locator(`.kids [data-session-id="${child}"]`)).toBeVisible();
  await snap(page, "her-conv-by-project");
  // Clicking ＋ on the Her group in By Project opens a new conversation with Her (not a coding project named "her").
  await list.getByRole("group", { name: "Her", exact: true }).getByRole("button", { name: "与 Her 新建对话" }).click();
  await expect(page.getByTestId("thread-page")).toHaveAttribute("data-who", "her");
  await expect(page.getByRole("heading", { level: 1 })).toHaveText("要 Her 做什么？");

  // Nesting off: the child goes back to its own project, and by status the parent still stays in 进行中 (not 已结束).
  await view(/显示/, "显示", "嵌套子任务", "menuitemcheckbox");
  await expect(list.locator(".stree")).toHaveCount(0);
  await expect(list.getByRole("group", { name: "demo", exact: true }).locator(`[data-session-id="${child}"]`)).toBeVisible();
  await view(/分组/, "分组", "按状态", "menuitemradio");
  await expect(list.getByRole("group", { name: "进行中" }).locator(`[data-session-id="${conv}"]`)).toBeVisible();
  await view(/显示/, "显示", "嵌套子任务", "menuitemcheckbox");
  await expect(childRow).toBeVisible();

  // The child's news comes back here, and her main conversation never hears of it; entering either Her conversation waves hello.
  await convRow.click();
  await expect(page.getByTestId("her-avatar").locator(".cat.greet")).toBeVisible();
  await expect(log.locator(".bm").filter({ hasText: "turn_done" })).toBeVisible({ timeout: 120_000 });

  // Once the whole tree has stopped: archiving a Her conversation with children asks for confirmation first,
  // archives both parent and child together with a tree toast, and Undo restores the whole tree (D14).
  await expect(list.getByRole("group", { name: "已结束" }).locator(`[data-session-id="${conv}"]`)).toBeVisible({ timeout: 60_000 });
  await convRow.hover();
  const quickArchive = convRow.getByRole("button", { name: "归档…" });
  await expect(quickArchive).toBeVisible();
  await expect(quickArchive).toHaveAttribute("title", "归档（含 1 个子任务）…");
  await quickArchive.click();
  const confirm = page.getByRole("dialog");
  await expect(confirm).toBeVisible();
  await expect(confirm.getByRole("heading")).toContainText("及 1 个子任务？");
  await expect(confirm).toContainText("将同时归档它派出的 1 个子任务");
  await expect(confirm).not.toContainText("未提交改动");
  await confirm.getByRole("button", { name: "取消" }).click();
  await expect(confirm).toHaveCount(0);
  await expect(convRow).toBeVisible();
  await expect(childRow).toBeVisible();

  // With changes not committed in the child's worktree, the confirmation says so.
  const worktree = await page.evaluate(async (id) => {
    const r = await fetch("app://hermesh/api/hermesh.local.v1.LocalService/ListSessions", { method: "POST", headers: { "content-type": "application/json" }, body: JSON.stringify({ limit: 100 }) });
    return ((await r.json()).sessions as { sessionId: string; workspaceStrategy?: { worktreePath?: string } }[]).find((s) => s.sessionId === id)?.workspaceStrategy?.worktreePath;
  }, child);
  fs.writeFileSync(path.join(worktree!, "draft.md"), "not committed\n");

  await convRow.hover();
  await convRow.getByRole("button", { name: "更多" }).click();
  const readyMenu = page.getByRole("menu", { name: "更多" });
  await expect(readyMenu.getByRole("menuitem", { name: "归档…" })).toBeEnabled();
  await readyMenu.getByRole("menuitem", { name: "归档…" }).click();
  await expect(confirm).toBeVisible();
  await expect(confirm).toContainText("其中 1 个任务有未提交改动，会一并保存。");
  await confirm.getByRole("button", { name: "全部归档" }).click();
  await expect(confirm).toHaveCount(0);
  await expect(page.getByText(/及 1 个子任务/)).toBeVisible();
  await expect(convRow).toHaveCount(0);
  await expect(childRow).toHaveCount(0);
  await page.getByRole("button", { name: "撤销" }).click();
  await expect(convRow).toBeVisible({ timeout: 15_000 });
  await expect(childRow).toBeVisible({ timeout: 15_000 });

  await navTo(page, /^Her/);
  await expect(page.getByTestId("her-avatar").locator(".cat.greet")).toBeVisible();
  await expect(page.getByText(/^你好，我是 .+，在 .+ 上为你做事/)).toBeVisible();
  await expect(page.getByRole("log", { name: "对话" })).toHaveCount(0);

  // The next new session goes to Her again (waving on mount), and remembers an explicit Her model/effort choice across restarts.
  await newSession();
  await expect(her).toHaveAttribute("aria-pressed", "true");
  await expect(her.locator(".cat.greet")).toBeVisible();
  await page.getByTestId("model-picker-trigger").click();
  await page.getByTestId("picker-model-mock/mock-2").click();
  await page.getByTestId("model-picker-trigger").click();
  await page.getByTestId("picker-level-high").click();
  await page.keyboard.press("Escape");
  const modelBtn = page.getByRole("button", { name: "模型" });
  await expect(modelBtn).toContainText("Mock Pro");
  await expect(modelBtn).toContainText("高");
  await app.close();
  ({ app, page } = await launch(fixture.socket, { profile }));
  await page.getByTestId("nav-new-thread").click();
  await expect(page.getByTestId("presence").getByRole("button", { name: "Her", exact: true })).toHaveAttribute("aria-pressed", "true");
  const modelBtnAfter = page.getByRole("button", { name: "模型" });
  await expect(modelBtnAfter).toContainText("Mock Pro");
  await expect(modelBtnAfter).toContainText("高");
  await modelBtnAfter.click();
  await expect(page.getByTestId("picker-model-mock/mock-1")).toContainText("默认");
  await app.close();
});

test("sidebar multi-state matrix: pinned, Her, trees, active, waiting, failed, unread, git, archived, metadata, rename, and all groupings", async () => {
  test.setTimeout(360_000);
  const repo = gitRepo("matrixrepo");
  const origin = path.join(fs.realpathSync.native(fs.mkdtempSync(path.join(os.tmpdir(), "hmorig-"))), "origin.git");
  const gitEnv = { ...process.env, GIT_AUTHOR_NAME: "t", GIT_AUTHOR_EMAIL: "t@t", GIT_COMMITTER_NAME: "t", GIT_COMMITTER_EMAIL: "t@t" };
  execFileSync("git", ["init", "-q", "--bare", "-b", "main", origin], { env: gitEnv });
  execFileSync("git", ["remote", "add", "origin", origin], { cwd: repo, env: gitEnv });
  execFileSync("git", ["push", "-q", "-u", "origin", "main"], { cwd: repo, env: gitEnv });

  const { app, page } = await launch(fixture.socket, { dark: true });
  await page.setViewportSize({ width: 1280, height: 920 });

  // Enable Her on this Mac so we can mix real Her conversations, nested coding tasks, and standalone coding sessions.
  await page.locator(".side-nav").getByRole("button", { name: /^Her/ }).click();
  const choices = page.getByRole("list", { name: "选择 Her 在哪里运行" });
  const thisMacTurnOn = choices.getByRole("listitem").filter({ hasText: "这台 Mac" }).getByRole("button", { name: "开启 Her" });
  if (await thisMacTurnOn.isVisible().catch(() => false)) {
    await thisMacTurnOn.click({ timeout: 60_000 });
  }
  await expect(page.getByText(/^你好，我是 .+，在 .+ 上为你做事/)).toBeVisible({ timeout: 120_000 });

  // Register git repo project for real pushed/merged Git marks and Show More (>5 sessions in one project).
  await page.evaluate(async (dir) => {
    const st = await fetch("app://hermesh/api/hermesh.local.v1.LocalService/GetStatus", { method: "POST", headers: { "content-type": "application/json" }, body: "{}" }).then((r) => r.json());
    await fetch("app://hermesh/api/hermesh.local.v1.LocalService/AddProject", {
      method: "POST",
      headers: { "content-type": "application/json" },
      body: JSON.stringify({ machineId: st.localMachineId, projectId: "matrixrepo", path: dir, workspace: "WORKSPACE_WORKTREE" }),
    });
  }, repo);

  const apiPost = (serviceMethod: string, body: Record<string, unknown>) =>
    page.evaluate(async ([m, b]) => {
      const r = await fetch(`app://hermesh/api/${m}`, { method: "POST", headers: { "content-type": "application/json" }, body: JSON.stringify(b) });
      return r.json();
    }, [serviceMethod, body] as const);

  // Helper to start a Her conversation via composer and return its sessionId.
  const startHerConv = async (title: string, prompt: string) => {
    await page.getByTestId("nav-new-thread").click();
    const herBtn = page.getByTestId("presence").getByRole("button", { name: "Her", exact: true });
    if ((await herBtn.getAttribute("aria-pressed")) !== "true") await herBtn.click();
    const box = page.getByTestId("thread-launch-card").getByRole("textbox");
    await box.fill(prompt);
    await box.press("Enter");
    await expect(page.getByTestId("her-avatar")).toBeVisible({ timeout: 30_000 });
    let sid = "";
    await expect.poll(async () => {
      const all = await listed(page);
      const found = all.find((s) => s.agent === "her" && !usedHerIds.has(s.sessionId));
      if (found) sid = found.sessionId;
      return Boolean(sid);
    }, { timeout: 30_000 }).toBe(true);
    usedHerIds.add(sid);
    await apiPost("hermesh.session.v1.SessionService/UpdateSession", { sessionId: sid, title });
    return sid;
  };
  const usedHerIds = new Set<string>((await listed(page)).filter((s) => s.agent === "her").map((s) => s.sessionId));

  // 1. Pinned Her conversation (done & read)
  const herPinnedRead = await startHerConv("AI Agent 评测方法论译文", "整理好了评测方法论框架。");
  await expect.poll(async () => (await listed(page)).find((s) => s.sessionId === herPinnedRead)?.status, { timeout: 30_000 }).toBe("SESSION_STATUS_IDLE");
  await apiPost("hermesh.session.v1.SessionService/UpdateSession", { sessionId: herPinnedRead, hasPinned: true, pinned: true });

  // 2. Her parent conversation with 2 child coding sessions (1 completed + 1 actively running)
  const herTreeId = await startHerConv(
    "全球多节点部署及就近路由实施方案",
    `[[mock:mesh:session_start:${JSON.stringify({ project: "owner-mac/demo", prompt: "say 阈值压测完成", title: "回源健康检查阈值压测" })}]] 启动第一项`,
  );
  const allowRegion = page.getByRole("region", { name: "等你批准" });
  await expect(allowRegion.getByRole("button", { name: /^允许/ })).toBeVisible({ timeout: 30_000 });
  await allowRegion.getByRole("button", { name: /^允许/ }).click();
  await expect.poll(async () => (await listed(page)).filter((s) => s.lineage?.relationship === "her" && s.lineage.parentSessionId === herTreeId).length, { timeout: 30_000 }).toBe(1);

  const chatBox = page.locator(".cmp").getByRole("textbox");
  await chatBox.fill(`[[mock:mesh:session_start:${JSON.stringify({ project: "owner-mac/demo", prompt: "sleep 120s\nsay 切流完成", title: "边缘 Relay 节点延迟探测与自动切流" })}]] 启动第二项`);
  await chatBox.press("Enter");
  await expect(allowRegion.getByRole("button", { name: /^允许/ })).toBeVisible({ timeout: 30_000 });
  await allowRegion.getByRole("button", { name: /^允许/ }).click();
  await expect.poll(async () => (await listed(page)).filter((s) => s.lineage?.relationship === "her" && s.lineage.parentSessionId === herTreeId).length, { timeout: 30_000 }).toBe(2);

  // 3. Pinned Her conversation that runs a second turn while we watch Overview -> genuine unread (.dot-u)
  const herPinnedUnread = await startHerConv("Agent群聊与人机协作产品调研总结", "先起个头");
  await expect.poll(async () => (await listed(page)).find((s) => s.sessionId === herPinnedUnread)?.status, { timeout: 30_000 }).toBe("SESSION_STATUS_IDLE");
  await navTo(page, /^概览/);
  await page.evaluate(async (sid) => {
    await fetch("app://hermesh/api/hermesh.session.v1.SessionService/DispatchMessage", {
      method: "POST",
      headers: { "content-type": "application/json" },
      body: JSON.stringify({ commandId: crypto.randomUUID(), sessionId: sid, text: "汇总群聊产品调研结论" }),
    });
  }, herPinnedUnread);
  await expect.poll(async () => (await listed(page)).find((s) => s.sessionId === herPinnedUnread)?.status, { timeout: 30_000 }).toBe("SESSION_STATUS_IDLE");
  await apiPost("hermesh.session.v1.SessionService/UpdateSession", { sessionId: herPinnedUnread, title: "Agent群聊与人机协作产品调研总结", hasPinned: true, pinned: true });

  // 4. Standalone Her conversation actively running on its own (no child tasks, bash sleep 120)
  const herRunningSolo = await startHerConv("梳理下季度多端架构演进路线图", "[[mock:bash:sleep 120]] 持续推演架构演进");
  await expect(allowRegion.getByRole("button", { name: /^允许/ })).toBeVisible({ timeout: 30_000 });
  await allowRegion.getByRole("button", { name: /^允许/ }).click();
  await navTo(page, /^概览/);

  const startCoding = async (agentName: string, title: string, prompt: string, waitDone = false) => {
    const args = ["session", "start", "--project", "matrixrepo", "--agent", agentName, "--title", title, "--prompt", prompt, "-o", "json"];
    if (waitDone) args.push("--wait");
    const sid = (JSON.parse(await cli(...args)).session as { session_id: string }).session_id;
    await apiPost("hermesh.session.v1.SessionService/UpdateSession", { sessionId: sid, title });
    return sid;
  };

  // 5. Populate all coding session states via CLI:
  // - Pinned running coding session
  const pinnedRunCoding = await startCoding("claude", "跨设备远程升级功能", "sleep 120s\nsay ok");
  await apiPost("hermesh.session.v1.SessionService/UpdateSession", { sessionId: pinnedRunCoding, title: "跨设备远程升级功能", hasPinned: true, pinned: true });

  // - Waiting for input (.dot-w)
  const waitingCoding = await startCoding("codex", "数据库迁移脚本回滚策略确认", "ask 确认回滚策略|请选择方案|保留快照,直接回退");
  await apiPost("hermesh.session.v1.SessionService/UpdateSession", { sessionId: waitingCoding, title: "数据库迁移脚本回滚策略确认" });

  // - Active coding sessions (short + super-long overflowing title)
  const selRunId = await startCoding("gemini", "hermesh #140 问题复现", "sleep 120s\nsay ok");
  await startCoding("claude", "重构登录模块并补全端到端测试同时把旧迁移脚本改成幂等执行验证长标题截断", "sleep 120s\nsay ok");

  // - Failed coding session (.dot-r)
  const failedSessId = await startCoding("gemini", "拉取私有镜像鉴权超时失败", "crash");
  await expect.poll(async () => (await listed(page)).find((s) => s.sessionId === failedSessId)?.status, { timeout: 15_000 }).toMatch(/FAILED|CRASHED/);
  await apiPost("hermesh.session.v1.SessionService/UpdateSession", { sessionId: failedSessId, title: "拉取私有镜像鉴权超时失败" });

  // - Freshly completed unread coding session (.dot-u)
  await startCoding("gemini", "CLI 离线鉴权 401 错因排查与免登更新", "say 已修复离线刷新", true);

  const getWorktree = async (sessionId: string) => {
    const info = await page.evaluate(async (sid) => {
      const r = await fetch("app://hermesh/api/hermesh.session.v1.SessionService/GetSession", {
        method: "POST",
        headers: { "content-type": "application/json" },
        body: JSON.stringify({ sessionId: sid }),
      });
      const ws = (await r.json()).projection.session.workspaceStrategy;
      return { worktreePath: ws.worktreePath as string, branch: ws.branch as string };
    }, sessionId);
    if (!info.worktreePath) throw new Error(`missing worktreePath for ${sessionId}`);
    return info;
  };

  // - Git pushed (.gmark.pushed) & Git merged (.gmark.merged) coding sessions
  const pushedSessId = await startCoding("gemini", "会话列表左侧冗余缩进回滚与对齐", "write pushed.txt ok\nsay done", true);
  const pushedWs = await getWorktree(pushedSessId);
  execFileSync("git", ["add", "-A"], { cwd: pushedWs.worktreePath, env: gitEnv });
  execFileSync("git", ["commit", "-q", "-m", "feat: align sidebar"], { cwd: pushedWs.worktreePath, env: gitEnv });
  execFileSync("git", ["push", "-q", "-u", "origin", pushedWs.branch], { cwd: pushedWs.worktreePath, env: gitEnv });

  const mergedSessId = await startCoding("claude", "桌面端环境硬件徽标与单行状态点统一", "write merged.txt ok\nsay done", true);
  const mergedWs = await getWorktree(mergedSessId);
  execFileSync("git", ["add", "-A"], { cwd: mergedWs.worktreePath, env: gitEnv });
  execFileSync("git", ["commit", "-q", "-m", "feat: unify env badge"], { cwd: mergedWs.worktreePath, env: gitEnv });
  execFileSync("git", ["push", "-q", "-u", "origin", mergedWs.branch], { cwd: mergedWs.worktreePath, env: gitEnv });
  execFileSync("git", ["merge", "-q", mergedWs.branch], { cwd: repo, env: gitEnv });
  execFileSync("git", ["push", "-q", "origin", "main"], { cwd: repo, env: gitEnv });

  // - Clean read completed sessions + 1 archived session (6 non-attention idle sessions in matrixrepo > 5 so 按项目 shows .grp-more!)
  const readDone1 = await startCoding("codex", "清理无用构建缓存脚本", "say 清理完成", true);
  const readDone2 = await startCoding("codex", "升级构建缓存压缩策略", "say 升级完成", true);
  const readDone3 = await startCoding("codex", "清理过期日志归档目录", "say 日志已清", true);
  const readDone4 = await startCoding("codex", "归整本地工作区临时快照", "say 快照已归整", true);
  const archivedSess = await startCoding("gemini", "旧版配置迁移兼容层清理", "say 已废弃", true);
  await apiPost("hermesh.session.v1.SessionService/UpdateSession", { sessionId: archivedSess, title: "旧版配置迁移兼容层清理", hasArchived: true, archived: true });
  // Second project so By Project folds long matrixrepo to keep later projects in sight (.grp-more)
  const demoSess = (JSON.parse(await cli("session", "start", "--project", "demo", "--agent", "gemini", "--title", "示例仓库健康巡检", "--prompt", "say ok", "--wait", "-o", "json")).session as { session_id: string }).session_id;
  await apiPost("hermesh.session.v1.SessionService/UpdateSession", { sessionId: demoSess, title: "示例仓库健康巡检" });

  const list = await sessionList(page);
  // Click pushed, merged, and readDone1..4 once so their unread .dot-u clears, exposing .gmark.pushed, .gmark.merged, and unmarked done!
  for (const sid of [pushedSessId, mergedSessId, readDone1, readDone2, readDone3, readDone4]) {
    await list.locator(`[data-session-id="${sid}"]`).click();
  }
  // Select "hermesh #140 问题复现" as active selected row for clear visual & geometric inspection
  await list.locator(`[data-session-id="${selRunId}"]`).click();
  await page.mouse.move(0, 0);

  // Wait for Git marks to settle
  await expect(list.locator(`[data-session-id="${pushedSessId}"] .gmark.pushed`)).toBeVisible({ timeout: 15_000 });
  await expect(list.locator(`[data-session-id="${mergedSessId}"] .gmark.merged`)).toBeVisible({ timeout: 15_000 });
  await expect(list.locator(`[data-session-id="${herPinnedUnread}"] .dot-u`)).toBeVisible();
  await expect(list.locator(`[data-session-id="${herRunningSolo}"] .run-dots`)).toBeVisible();
  await expect(list.getByRole("listitem").filter({ hasText: "数据库迁移脚本回滚策略确认" }).locator(".dot-w")).toBeVisible();
  await expect(list.getByRole("listitem").filter({ hasText: "拉取私有镜像鉴权超时失败" }).locator(".dot-r")).toBeVisible();
  await expect(list.getByRole("listitem").filter({ hasText: "CLI 离线鉴权 401" }).locator(".dot-u")).toBeVisible();

  await snap(page, "matrix-01-by-status-dark");

  // CHECK 1: Her-only avatar invariant across EVERY visible row in the multi-state sidebar
  const allSessionsById = new Map((await listed(page)).map((s) => [s.sessionId, s]));
  const rowLogos = await list.locator(".srow[data-session-id]").evaluateAll((els) =>
    els.map((el) => ({
      id: el.dataset.sessionId!,
      logos: el.querySelectorAll(":scope > .slogo").length,
      logoW: el.querySelector(":scope > .slogo")?.getBoundingClientRect().width ?? 0,
    })),
  );
  expect(rowLogos.length).toBeGreaterThanOrEqual(10);
  for (const r of rowLogos) {
    const sess = allSessionsById.get(r.id);
    if (!sess) continue;
    if (sess.agent === "her") {
      expect(r.logos, `Her row ${sess.title} must show .slogo`).toBe(1);
      expect(r.logoW).toBe(16);
    } else {
      expect(r.logos, `Coding row ${sess.title} (${sess.agent}) must have no .slogo`).toBe(0);
    }
  }

  // CHECK 2: Pixel-exact left-axis alignment & non-overlap across all 4 row layouts
  const geom = await list.evaluate((root) => {
    const grpX = root.querySelector(".grp-t")!.getBoundingClientRect().left;
    const codingTitleX = root.querySelector('[data-session-id] > .smain .stitle')!.getBoundingClientRect().left;
    const herSolo = [...root.querySelectorAll<HTMLElement>(".srow[data-session-id]:not(.tree)")].find((el) => el.querySelector(":scope > .slogo"))!;
    const herTree = root.querySelector<HTMLElement>(".srow.tree")!;
    const kidRow = root.querySelector<HTMLElement>(".kids .srow")!;
    return {
      grpX,
      codingTitleX,
      herSoloLogoX: herSolo.querySelector(".slogo")!.getBoundingClientRect().left,
      herSoloTitleX: herSolo.querySelector(".stitle")!.getBoundingClientRect().left,
      treeLogoLeft: herTree.querySelector(".slogo")!.getBoundingClientRect().left,
      treeLogoRight: herTree.querySelector(".slogo")!.getBoundingClientRect().right,
      treeTitleX: herTree.querySelector(".stitle")!.getBoundingClientRect().left,
      treeTitleRight: herTree.querySelector(".stitle")!.getBoundingClientRect().right,
      treeTwistLeft: herTree.querySelector(".sl1 > .twist")!.getBoundingClientRect().left,
      treeTwistRight: herTree.querySelector(".sl1 > .twist")!.getBoundingClientRect().right,
      treeRowRight: herTree.getBoundingClientRect().right,
      kidTitleX: kidRow.querySelector(".stitle")!.getBoundingClientRect().left,
    };
  });
  expect(Math.abs(geom.codingTitleX - geom.grpX)).toBeLessThanOrEqual(1);
  expect(Math.abs(geom.herSoloLogoX - geom.grpX)).toBeLessThanOrEqual(1);
  expect(Math.abs(geom.herSoloTitleX - (geom.grpX + 22))).toBeLessThanOrEqual(1.5);
  expect(Math.abs(geom.treeLogoLeft - geom.grpX)).toBeLessThanOrEqual(1);
  expect(geom.treeLogoRight).toBeLessThanOrEqual(geom.treeTitleX);
  expect(Math.abs(geom.treeTitleX - (geom.grpX + 22))).toBeLessThanOrEqual(1.5);
  expect(geom.treeTwistLeft).toBeGreaterThanOrEqual(geom.treeTitleRight - 0.5);
  expect(geom.treeTwistRight).toBeLessThanOrEqual(geom.treeRowRight + 1);
  // A child's title starts where its Her parent's does.
  expect(Math.abs(geom.kidTitleX - geom.treeTitleX)).toBeLessThanOrEqual(1);

  // CHECK 3: Vertical light-sheet alignment (--shine-x) across Coding row, Standalone Her row, Her Tree parent row, and Child row!
  const shineScreenXs = await list.evaluate((root) => {
    const wins = [...root.querySelectorAll<HTMLElement>(".stitle.run .shine-win")];
    return wins.map((w) => ({
      title: w.closest(".stitle")?.getAttribute("title") ?? "",
      left: w.getBoundingClientRect().left,
    }));
  });
  expect(shineScreenXs.length).toBeGreaterThanOrEqual(5);
  const minShineX = Math.min(...shineScreenXs.map((s) => s.left));
  const maxShineX = Math.max(...shineScreenXs.map((s) => s.left));
  expect(maxShineX - minShineX, `Shine windows misaligned: ${JSON.stringify(shineScreenXs)}`).toBeLessThanOrEqual(2.5);

  // CHECK 4: Inline rename (.srename) on BOTH a coding row AND a Her row (no overflow, no avatar overlap)
  const codingRow = list.locator(`[data-session-id="${selRunId}"]`);
  await codingRow.dblclick();
  await expect(codingRow.locator("input.srename")).toBeVisible();
  const codingRenameBox = await codingRow.evaluate((el) => {
    const r = el.getBoundingClientRect();
    const inp = el.querySelector("input.srename")!.getBoundingClientRect();
    return { rowLeft: r.left, rowRight: r.right, inpLeft: inp.left, inpRight: inp.right };
  });
  expect(codingRenameBox.inpLeft).toBeGreaterThanOrEqual(codingRenameBox.rowLeft + 4);
  expect(codingRenameBox.inpRight).toBeLessThanOrEqual(codingRenameBox.rowRight - 4);
  await snap(page, "matrix-02-rename-coding");
  await page.keyboard.press("Escape");

  const herRow = list.locator(`[data-session-id="${herPinnedRead}"]`);
  await herRow.dblclick();
  await expect(herRow.locator("input.srename")).toBeVisible();
  const herRenameBox = await herRow.evaluate((el) => {
    const r = el.getBoundingClientRect();
    const logo = el.querySelector(".slogo")!.getBoundingClientRect();
    const inp = el.querySelector("input.srename")!.getBoundingClientRect();
    return { rowRight: r.right, logoRight: logo.right, inpLeft: inp.left, inpRight: inp.right };
  });
  expect(herRenameBox.inpLeft).toBeGreaterThanOrEqual(herRenameBox.logoRight + 1);
  expect(herRenameBox.inpRight).toBeLessThanOrEqual(herRenameBox.rowRight - 4);
  await snap(page, "matrix-03-rename-her");
  await page.keyboard.press("Escape");
  await page.mouse.move(0, 0);

  // CHECK 5: Metadata ON (.sl2 + .stime) across coding rows, Her rows, Her tree parent, and child rows
  const pickView = async (pane: RegExp, menu: string, item: string, role: "menuitemradio" | "menuitemcheckbox") => {
    await page.getByRole("button", { name: "视图选项" }).click();
    await page.getByRole("menu", { name: "视图选项" }).getByRole("menuitem", { name: pane }).hover();
    await page.getByRole("menu", { name: menu }).getByRole(role, { name: item }).click();
    await page.mouse.move(0, 0);
  };
  await pickView(/显示/, "显示", "元数据", "menuitemcheckbox");
  await snap(page, "matrix-04-metadata-on");

  const metaChecks = await list.locator(".srow[data-session-id]").evaluateAll((els) => {
    const grpX = els[0]?.closest(".side-sessions")?.querySelector(".grp-t")?.getBoundingClientRect().left ?? 0;
    return els.map((el) => {
      const sl1 = el.querySelector(".sl1")!.getBoundingClientRect();
      const stitle = el.querySelector(".stitle")!.getBoundingClientRect();
      const sl2 = el.querySelector(".sl2")!.getBoundingClientRect();
      const outerLogoCount = el.querySelectorAll(":scope > .slogo").length;
      const metaLogo = el.querySelector(".sl2 > .slogo.slogo-meta")?.getBoundingClientRect();
      const twist = el.querySelector(".sl1 > .twist")?.getBoundingClientRect();
      return {
        id: el.dataset.sessionId!,
        isTree: el.classList.contains("tree"),
        isChild: el.hasAttribute("data-child"),
        title: stitle.width,
        dxTitleSl2: Math.abs(stitle.left - sl2.left),
        dxTitleGrp: Math.abs(stitle.left - grpX),
        outerLogoCount,
        metaLogoW: metaLogo?.width ?? 0,
        metaLogoCenterDy: metaLogo ? Math.abs((metaLogo.top + metaLogo.height / 2) - (sl2.top + sl2.height / 2)) : 0,
        twistCenterDy: twist ? Math.abs((twist.top + twist.height / 2) - (sl1.top + sl1.height / 2)) : 0,
        twistRightOfTitle: twist ? twist.left >= stitle.right - 0.5 : true,
      };
    });
  });
  for (const m of metaChecks) {
    const sess = allSessionsById.get(m.id);
    expect(m.dxTitleSl2).toBeLessThanOrEqual(1);
    expect(m.outerLogoCount, "Metadata mode moves Her .slogo into line 2 so titles stay flush-left").toBe(0);
    if (!m.isChild) {
      expect(m.dxTitleGrp, "Top-level rows (including Her trees) align their title flush with the group heading in metadata mode").toBeLessThanOrEqual(1);
    }
    if (sess?.agent === "her") {
      expect(m.metaLogoW, "Her row shows 13px .slogo.slogo-meta in metadata line 2").toBe(13);
      expect(m.metaLogoCenterDy, "Her .slogo-meta stays vertically centered on line 2").toBeLessThanOrEqual(1.5);
    } else if (sess) {
      expect(m.metaLogoW, "Coding row has no .slogo-meta in metadata mode").toBe(0);
    }
    expect(m.twistCenterDy, "Tree .twist stays vertically centered on line 1 when metadata line 2 is shown").toBeLessThanOrEqual(1.5);
    expect(m.twistRightOfTitle, "Tree .twist sits on the trailing right side of line 1").toBe(true);
  }
  // Hover a Her tree row in metadata mode: action icons appear immediately left of .twist without overlapping.
  const hoveredTreeRow = list.locator(".srow.tree").first();
  await hoveredTreeRow.hover();
  await snap(page, "matrix-04b-metadata-tree-hover");
  const hoverGeom = await hoveredTreeRow.evaluate((el) => {
    const acts = el.querySelector(".rowacts")!.getBoundingClientRect();
    const twist = el.querySelector(".sl1 > .twist")!.getBoundingClientRect();
    const row = el.getBoundingClientRect();
    return {
      actsW: acts.width,
      actsRight: acts.right,
      twistLeft: twist.left,
      twistRight: twist.right,
      rowRight: row.right,
    };
  });
  expect(hoverGeom.actsW).toBeGreaterThan(20);
  expect(hoverGeom.actsRight).toBeLessThanOrEqual(hoverGeom.twistLeft + 0.5);
  expect(hoverGeom.twistRight).toBeLessThanOrEqual(hoverGeom.rowRight + 1);
  await page.mouse.move(0, 0);
  await pickView(/显示/, "显示", "元数据", "menuitemcheckbox");

  // CHECK 6: Groupings — By Date (interleaved Her + coding), By Project (.grp-add & .grp-more alignment), By Environment (.grp-dev badge)
  await pickView(/分组/, "分组", "按日期", "menuitemradio");
  await snap(page, "matrix-05-by-date-mixed");

  await pickView(/分组/, "分组", "按项目", "menuitemradio");
  const projGroup = list.getByRole("group", { name: "matrixrepo", exact: true });
  await expect(projGroup.locator(".grp-more")).toBeVisible();
  await snap(page, "matrix-06-by-project-more");
  const projGeom = await projGroup.evaluate((g) => {
    const h = g.querySelector(".grp-h")!.getBoundingClientRect();
    const add = g.querySelector(".grp-add")!.getBoundingClientRect();
    const more = g.querySelector(".grp-more")!.getBoundingClientRect();
    const firstCodingTitle = g.querySelector(".srow .stitle")!.getBoundingClientRect();
    const morePadLeft = parseFloat(getComputedStyle(g.querySelector(".grp-more")!).paddingLeft);
    return {
      hMidY: h.top + h.height / 2,
      addMidY: add.top + add.height / 2,
      moreTextX: more.left + morePadLeft,
      titleX: firstCodingTitle.left,
    };
  });
  expect(Math.abs(projGeom.hMidY - projGeom.addMidY), ".grp-add + button vertically centered with .grp-h").toBeLessThanOrEqual(1);
  expect(Math.abs(projGeom.moreTextX - projGeom.titleX), ".grp-more text flush with .stitle").toBeLessThanOrEqual(1.5);

  await pickView(/分组/, "分组", "按环境", "menuitemradio");
  await snap(page, "matrix-07-by-environment");
  const envGeom = await list.locator(".grp-h:has(.grp-dev)").first().evaluate((h) => {
    const dev = h.querySelector(".grp-dev")!.getBoundingClientRect();
    const t = h.querySelector(".grp-t")!.getBoundingClientRect();
    return { devMidY: dev.top + dev.height / 2, tMidY: t.top + t.height / 2 };
  });
  expect(Math.abs(envGeom.devMidY - envGeom.tMidY), ".grp-dev badge vertically centered with .grp-t").toBeLessThanOrEqual(1.5);

  // Back to By Status + Show Archived + All 4 Theme Palettes (Dark, Onyx Black, Light, Soft Light)
  await pickView(/分组/, "分组", "按状态", "menuitemradio");
  await list.locator(".endrow").getByRole("button", { name: "显示已归档" }).click();
  await expect(list.locator(`[data-session-id="${archivedSess}"]`)).toHaveClass(/\barch\b/);
  await snap(page, "matrix-08-with-archived");

  // Palette checks: Onyx Black, Light, Soft Light
  await page.evaluate(() => { document.documentElement.dataset.darkStyle = "black"; });
  await snap(page, "matrix-09-theme-onyx-black");

  await page.emulateMedia({ colorScheme: "light" });
  await page.evaluate(() => { document.documentElement.dataset.lightStyle = "light"; });
  await snap(page, "matrix-10-theme-light");

  await page.evaluate(() => { document.documentElement.dataset.lightStyle = "soft"; });
  await snap(page, "matrix-11-theme-soft-light");

  await app.close();
});
