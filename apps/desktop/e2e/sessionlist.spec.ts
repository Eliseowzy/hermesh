import { expect, test } from "@playwright/test";
import { execFileSync } from "node:child_process";
import fs from "node:fs";
import os from "node:os";
import path from "node:path";
import { cli, fixture, gitRepo, launch, snap, sessionList } from "./app";

// The session list as a chat app's: the newest page at once, older ones as
// the list scrolls to its end, and what changes shows up as it happens.

/** Starts n sessions that finish at once (8 at a time); returns their titles, oldest first. */
async function startSessions(n: number): Promise<string[]> {
  const titles = Array.from({ length: n }, (_, i) => `批量 ${String(i + 1).padStart(2, "0")}`);
  for (let i = 0; i < n; i += 8) {
    await Promise.all(
      titles.slice(i, i + 8).map((t) => cli("session", "start", "--project", "demo", "--agent", "gemini", "--title", t, "--prompt", "say 好", "--wait")),
    );
  }
  return titles;
}

test("the sidebar shows the newest page, and scrolling to its end loads older sessions", async () => {
  test.setTimeout(240_000);
  // 55 more: with the fixture's six, more than a page (50). The newest
  // page and every session that needs the owner or runs come first.
  const titles = await startSessions(55);
  const { app, page } = await launch();
  const list = (await sessionList(page));
  const rows = list.getByRole("listitem");
  await expect(list).toContainText(titles[54]);
  await expect(list).toContainText("选颜色"); // a question, however old
  await expect(list).toContainText("跑很久"); // running
  // The sidebar shows exactly hermeshd's first page: the 50 newest by when
  // they last changed, plus the question and the two failures (older) and the
  // running one unless it is among them (its liveness changes it as it runs);
  // the archived one is not shown.
  const first = await page.evaluate(async () => {
    const r = await fetch("app://hermesh/api/hermesh.local.v1.LocalService/ListSessions", { method: "POST", headers: { "content-type": "application/json" }, body: JSON.stringify({ limit: 50 }) });
    return ((await r.json()).sessions as { title: string }[]).map((s) => s.title);
  });
  expect(first).toEqual(expect.arrayContaining(["选颜色", "崩溃", "限流", "跑很久"]));
  expect([53, 54]).toContain(first.length);
  await expect(rows).toHaveCount(first.length);
  await expect(list).not.toContainText("写 hello");
  // The ones left out are the oldest by when they last changed: "写 hello" and
  // some of the first batches. Which ones depends on how those batches
  // finished (hermeshd stores whole seconds, and a slow runner finishes a
  // batch late).
  const shown = await list.getByText(/^批量 \d\d$/).allTextContents();
  expect(shown.sort()).toEqual(first.filter((t) => /^批量 \d\d$/.test(t)).sort());
  await expect(list.getByText("正在读取更早的任务…")).toBeAttached();
  await snap(page, "sessions-first-page");

  await list.hover();
  // Scroll to the end again as older rows come in and push it down, as someone reading would.
  await expect(async () => {
    await page.mouse.wheel(0, 20_000);
    await expect(list).toContainText("写 hello", { timeout: 2_000 });
  }).toPass({ timeout: 30_000 });
  await expect(list).toContainText(titles[0]);
  // No gaps: every session is there once the older page has come.
  await expect.poll(async () => {
    const shown = await rows.allTextContents();
    return titles.filter((t) => !shown.some((r) => r.startsWith(t)));
  }, { message: "sessions missing after the older page" }).toEqual([]);
  await expect(rows).toHaveCount(60);
  await expect(list.getByText("没有更早的任务了")).toBeVisible();
  await expect(list.getByText("正在读取更早的任务…")).toHaveCount(0);
  await snap(page, "sessions-all");
  await app.close();
});

test("a session started by an agent shows up at once, and so do its changes", async () => {
  const { app, page } = await launch();
  const list = (await sessionList(page));
  await expect(list).toContainText("选颜色");
  // The list is pushed to, not polled (that took up to 3 s).
  await cli("session", "start", "--project", "demo", "--agent", "gemini", "--title", "新来的", "--prompt", "shell sleep 3\nsay 好了");
  const row = list.getByRole("listitem").filter({ hasText: "新来的" });
  await expect(row).toBeVisible({ timeout: 1500 });
  // In progress with a ring while it runs (docs/her-team.md §16), then done with a brand-blue unread dot until opened.
  await expect(list.getByRole("group", { name: "进行中" })).toContainText("新来的");
  await expect(row.getByRole("img", { name: "运行中" })).toBeVisible();
  await expect(list.getByRole("group", { name: "已结束" })).toContainText("新来的", { timeout: 30_000 });
  await expect(row.locator(".smeta .dot-u")).toBeVisible();
  await expect(row.getByRole("img", { name: "刚完成，未查看" })).toBeVisible();
  // Hovering previews the row without clearing unread; clicking opens it and clears the blue dot.
  await row.hover();
  await page.locator(".side-h").hover();
  await expect(row.locator(".smeta .dot-u")).toBeVisible();
  await row.click();
  await expect(row.locator(".smeta [role=img]")).toHaveCount(0);
  await app.close();
});

test("a failed or crashed session resumed leaves the error state as soon as it runs", async () => {
  const { app, page } = await launch();
  const list = await sessionList(page);
  const attention = list.getByRole("group", { name: "需要处理" });
  const active = list.getByRole("group", { name: "进行中" });
  const done = list.getByRole("group", { name: "已结束" });

  const card = page.getByTestId("session-hover-card");
  for (const [title, errMark] of [["限流", "出错"], ["崩溃", "已崩溃"]] as const) {
    const row = list.getByRole("listitem").filter({ hasText: title });
    await expect(attention).toContainText(title);
    await expect(row.getByRole("img", { name: errMark })).toBeVisible();
    if (title === "限流") {
      await row.hover();
      await expect(card.locator(".shover-ex.failed")).toContainText("最近错误");
      await expect(card.locator(".shover-ex.failed")).toContainText("rate limited");
      await page.locator(".side-h").hover();
    }

    await cli("session", "send", fixture.sessions[title], "--message", "shell sleep 3\nsay 接着跑完");
    await expect(active).toContainText(title, { timeout: 5_000 });
    await expect(attention).not.toContainText(title);
    await expect(row.getByRole("img", { name: "运行中" })).toBeVisible();
    await expect(row.getByRole("img", { name: errMark })).toHaveCount(0);

    await expect(done).toContainText(title, { timeout: 30_000 });
    await expect(row.locator(".smeta .dot-u")).toBeVisible();
    await row.click();
    await expect(row.locator(".smeta [role=img]")).toHaveCount(0);
  }
  await app.close();
});

test("grouped by project, long project groups fold to five while keeping active, selected and later projects in view", async () => {
  test.setTimeout(180_000);
  const zetaDir = fs.mkdtempSync(path.join(os.tmpdir(), "hmzeta-"));
  const { app, page } = await launch();
  const existingBatch = await page.evaluate(async () => {
    const r = await fetch("app://hermesh/api/hermesh.local.v1.LocalService/ListSessions", { method: "POST", headers: { "content-type": "application/json" }, body: JSON.stringify({ limit: 50 }) });
    return ((await r.json()).sessions as { title: string }[]).some((s) => s.title === "批量 10");
  });
  if (!existingBatch) await startSessions(18);
  await page.evaluate(async (dir) => {
    const st = await fetch("app://hermesh/api/hermesh.local.v1.LocalService/GetStatus", { method: "POST", headers: { "content-type": "application/json" }, body: "{}" }).then((r) => r.json());
    await fetch("app://hermesh/api/hermesh.local.v1.LocalService/AddProject", {
      method: "POST",
      headers: { "content-type": "application/json" },
      body: JSON.stringify({ machineId: st.localMachineId, projectId: "zeta", path: dir, workspace: "WORKSPACE_IN_PLACE" }),
    });
  }, zetaDir);
  await cli("session", "start", "--project", "zeta", "--agent", "gemini", "--title", "第二个项目的任务", "--prompt", "say 好", "--wait");

  const list = await sessionList(page);
  await page.getByRole("button", { name: "视图选项" }).click();
  await page.getByRole("menu", { name: "视图选项" }).getByRole("menuitem", { name: /分组/ }).hover();
  await page.getByRole("menu", { name: "分组" }).getByRole("menuitemradio", { name: "按项目" }).click();

  const demo = list.getByRole("group", { name: "demo" });
  const zeta = list.getByRole("group", { name: "zeta" });
  await expect(zeta).toContainText("第二个项目的任务");
  // Folding demo keeps later projects visible in the first viewport without scrolling past 50+ rows.
  await expect(zeta).toBeInViewport();

  // Waiting ("选颜色") and running ("跑很久") in demo stay visible even when older than the 5 newest idle tasks.
  await expect(demo).toContainText("选颜色");
  await expect(demo).toContainText("跑很久");
  const initialVisible = await demo.getByRole("listitem").count();
  expect(initialVisible).toBeGreaterThanOrEqual(7);
  expect(initialVisible).toBeLessThanOrEqual(9);

  const more = demo.getByRole("button", { name: /^显示更多（\d+）$/ });
  await expect(more).toBeVisible();
  const hiddenBefore = Number((await more.innerText()).match(/\d+/)![0]);
  expect(hiddenBefore).toBeGreaterThan(12);

  // Clicking "显示更多" reveals 10 more rows in demo.
  await more.click();
  await expect(demo.getByRole("listitem")).toHaveCount(initialVisible + 10);
  await expect(demo.getByRole("button", { name: `显示更多（${hiddenBefore - 10}）` })).toBeVisible();

  // Collapsing and reopening demo resets its fold back to 5 (+ pinned active/attention rows) without draining extra pages.
  const demoHeading = demo.getByRole("button", { name: /^demo(\s|$)/ });
  await demoHeading.click();
  await expect(demo.getByRole("listitem")).toHaveCount(0);
  await demoHeading.click();
  await expect(demo.getByRole("listitem")).toHaveCount(initialVisible);
  await expect(demo.getByRole("button", { name: `显示更多（${hiddenBefore}）` })).toBeVisible();

  // Selecting an older folded task via Search pins it into view inside demo without unfolding the whole list.
  await page.locator(".side-top").getByRole("button", { name: "搜索" }).click();
  const palette = page.getByRole("dialog", { name: "搜索任务" });
  // One more row, unless the one picked is among the newest already: the batches start eight at a time, and a
  // second batch (when the first test's is too old to be found) has its own 批量 10.
  const shownAlready = await demo.getByRole("listitem").filter({ hasText: "批量 10" }).count();
  await palette.getByRole("textbox", { name: "搜索任务" }).fill("批量 10");
  await palette.getByRole("listbox", { name: "搜索结果" }).getByRole("option", { name: /批量 10/ }).click();
  await expect(demo).toContainText("批量 10");
  await expect(demo.getByRole("listitem")).toHaveCount(shownAlready ? initialVisible : initialVisible + 1);

  // If older pages remain on the server, the foot offers on-demand loading rather than looping automatically.
  const loadOlderBtn = list.getByRole("button", { name: "读取更早的任务" });
  if (await loadOlderBtn.count()) {
    await loadOlderBtn.click();
    await expect(list.getByText("没有更早的任务了")).toBeVisible();
  }

  await app.close();
});

test("only pushed or merged sessions show a sidebar git mark, and hovering shows an interactive git status card", async () => {
  test.setTimeout(120_000);
  const repo = gitRepo("gitdemo");
  const origin = path.join(fs.realpathSync.native(fs.mkdtempSync(path.join(os.tmpdir(), "hmorig-"))), "origin.git");
  const gitEnv = { ...process.env, GIT_AUTHOR_NAME: "t", GIT_AUTHOR_EMAIL: "t@t", GIT_COMMITTER_NAME: "t", GIT_COMMITTER_EMAIL: "t@t" };
  execFileSync("git", ["init", "-q", "--bare", "-b", "main", origin], { env: gitEnv });
  execFileSync("git", ["remote", "add", "origin", origin], { cwd: repo, env: gitEnv });
  execFileSync("git", ["push", "-q", "-u", "origin", "main"], { cwd: repo, env: gitEnv });

  const { app, page } = await launch();
  await page.evaluate(async (dir) => {
    const st = await fetch("app://hermesh/api/hermesh.local.v1.LocalService/GetStatus", { method: "POST", headers: { "content-type": "application/json" }, body: "{}" }).then((r) => r.json());
    await fetch("app://hermesh/api/hermesh.local.v1.LocalService/AddProject", {
      method: "POST",
      headers: { "content-type": "application/json" },
      body: JSON.stringify({ machineId: st.localMachineId, projectId: "gitdemo", path: dir, workspace: "WORKSPACE_WORKTREE" }),
    });
  }, repo);

  // Pure Q&A / review session with no code changes: hover card omits the noisy .shover-git box.
  await cli("session", "start", "--project", "gitdemo", "--agent", "gemini", "--title", "纯审查无改动", "--prompt", "say 只读复核完成", "--wait");
  const list = await sessionList(page);
  const qaRow = list.getByRole("listitem").filter({ hasText: "纯审查无改动" });
  await expect(qaRow).toBeVisible();
  const card = page.getByTestId("session-hover-card");
  await expect(async () => {
    await page.locator(".side-h").hover();
    await qaRow.hover();
    await expect(card).toBeVisible({ timeout: 3_000 });
  }).toPass({ timeout: 15_000 });
  await expect(card).toContainText("纯审查无改动");
  await expect(card.locator(".shover-git")).toHaveCount(0);
  // Clicking the hover card header jumps directly into the session and dismisses the card.
  await card.locator(".shover-head").click();
  await expect(card).toHaveCount(0);
  await expect(qaRow).toHaveAttribute("aria-current", "true");

  const started = JSON.parse(
    await cli("session", "start", "--project", "gitdemo", "--agent", "gemini", "--title", "实现分支感知", "--prompt", "write feature.ts export const ok = true;\nsay 改好了", "--wait", "-o", "json"),
  ).session as { session_id: string };

  const row = list.getByRole("listitem").filter({ hasText: "实现分支感知" });
  await expect(row).toBeVisible();
  // Freshly completed session starts with the brand-blue unread dot until opened; hover card does not clear it.
  await expect(row.locator(".smeta .dot-u")).toBeVisible();
  await row.hover();
  await expect(card).toBeVisible();
  await expect(card).toContainText("实现分支感知");
  await expect(card).toContainText("1 个文件改动未提交");
  await expect(card).toContainText("+1");
  await expect(card.locator(".shover-diff")).toHaveAttribute("title", "改动 1 个文件");
  // The hover card stays open when the pointer glides into it, and lets users copy the branch name.
  await card.hover();
  await expect(card).toBeVisible();
  await card.getByRole("button", { name: "复制分支名" }).click();
  await expect(card.getByRole("button", { name: "已复制分支名" })).toBeVisible();
  await page.locator(".side-h").hover();
  await expect(card).toHaveCount(0);

  // Sweeping diagonally across a neighboring row into the content area must never leave the card orphaned.
  const rowBox = (await row.boundingBox())!;
  const qaBox = (await qaRow.boundingBox())!;
  await page.mouse.move(rowBox.x + 80, rowBox.y + rowBox.height / 2);
  await expect(card).toBeVisible();
  await page.mouse.move(qaBox.x + 120, qaBox.y + qaBox.height / 2);
  await page.mouse.move(qaBox.x + qaBox.width + 420, qaBox.y + 180);
  await expect(card).toHaveCount(0);

  await row.click();
  // Dirty worktree once viewed: no sidebar row icon.
  await expect(row.locator(".smeta [role=img]")).toHaveCount(0);

  // Local commit (unpushed) while viewing this session: stays read and unmarked; hover card shows ahead commit summary.
  await cli("session", "send", started.session_id, "--message", 'shell git -c user.name=t -c user.email=t@t add -A && git -c user.name=t -c user.email=t@t commit -m "feat: add status perception"\nsay 已提交', "--wait");
  // Keep this window treated as foreground even when parallel E2E windows steal OS focus on CI.
  await (await app.browserWindow(page)).evaluate((w) => w.webContents.send("window-focus", true));
  // The row is still settling from the turn that just ended: point at it afresh until its card shows.
  await expect(async () => {
    await page.locator(".side-h").hover();
    await row.hover();
    await expect(card).toContainText("1 个本地提交待推送", { timeout: 3_000 });
  }).toPass({ timeout: 20_000 });
  await expect(card).toContainText("feat: add status perception");
  await page.locator(".side-h").hover();
  await (await app.browserWindow(page)).evaluate((w) => w.webContents.send("window-focus", true));
  await expect(row.locator(".smeta [role=img]")).toHaveCount(0);

  const info = await page.evaluate(async (sessionId) => {
    const r = await fetch("app://hermesh/api/hermesh.session.v1.SessionService/GetSession", {
      method: "POST",
      headers: { "content-type": "application/json" },
      body: JSON.stringify({ sessionId }),
    });
    const ws = (await r.json()).projection.session.workspaceStrategy;
    return { worktreePath: ws.worktreePath as string, branch: ws.branch as string };
  }, started.session_id);

  // Push externally (2 commits total) and hover row: on-demand single-session refresh updates card & row mark.
  fs.writeFileSync(path.join(info.worktreePath, "feature2.ts"), "export const v2 = 2;\n");
  execFileSync("git", ["add", "feature2.ts"], { cwd: info.worktreePath, env: gitEnv });
  execFileSync("git", ["commit", "-q", "-m", "feat: second commit"], { cwd: info.worktreePath, env: gitEnv });
  execFileSync("git", ["push", "-q", "origin", info.branch], { cwd: info.worktreePath, env: gitEnv });
  const headShort = execFileSync("git", ["rev-parse", "--short", "HEAD"], { cwd: info.worktreePath, env: gitEnv }).toString().trim();
  // Re-point origin URL to a GitHub remote after pushing (local tracking ref already exists) so
  // we can verify GitHub branch & commit hyperlinks end-to-end without network calls.
  execFileSync("git", ["remote", "set-url", "origin", "git@github.com:hermeshai/hermesh.git"], { cwd: repo, env: gitEnv });
  await app.evaluate(({ shell }) => {
    const urls: string[] = [];
    (globalThis as { __opened?: string[] }).__opened = urls;
    shell.openExternal = async (url: string) => void urls.push(url);
  });
  await page.waitForTimeout(5100);
  await expect(async () => {
    await page.locator(".side-h").hover();
    await row.hover();
    await expect(card).toContainText("已提交并推送", { timeout: 3_000 });
  }).toPass({ timeout: 20_000 });
  await expect(card).toContainText("feat: second commit");
  // Long branch / remote text must never overflow past the hover card's right edge.
  const overflow = await card.evaluate((el) => {
    const cr = el.getBoundingClientRect();
    let maxRight = cr.right;
    for (const node of el.querySelectorAll(".shover-git, .shover-row, .shover-hint, .shover-ref")) {
      const r = node.getBoundingClientRect();
      if (r.right > maxRight) maxRight = r.right;
    }
    return { cardScroll: el.scrollWidth, cardClient: el.clientWidth, excess: maxRight - cr.right };
  });
  expect(overflow.cardScroll).toBeLessThanOrEqual(overflow.cardClient + 1);
  expect(overflow.excess).toBeLessThanOrEqual(1);

  // Glide pointer into the hover card and verify middle-ellipsis + GitHub branch, commit & compare/PR links.
  await card.hover();
  await expect(card).toBeVisible();
  const branchLink = card.locator("a.shover-ref");
  await expect(branchLink).toHaveAttribute("href", `https://github.com/hermeshai/hermesh/tree/${info.branch}`);
  if (info.branch.length >= 16) {
    await expect(branchLink.locator(".shover-ref-tail")).toHaveText(info.branch.slice(-6));
  }
  await branchLink.click();
  const commitLink = card.locator("a.shover-sha");
  await expect(commitLink).toHaveAttribute("href", `https://github.com/hermeshai/hermesh/commit/${headShort}`);
  await commitLink.click();
  const compareLink = card.locator("a.shover-action-link");
  await expect(compareLink).toHaveAttribute("href", `https://github.com/hermeshai/hermesh/compare/${info.branch}?expand=1`);
  await compareLink.click();
  await expect.poll(() => app.evaluate(() => (globalThis as { __opened?: string[] }).__opened ?? [])).toEqual([
    `https://github.com/hermeshai/hermesh/tree/${info.branch}`,
    `https://github.com/hermeshai/hermesh/commit/${headShort}`,
    `https://github.com/hermeshai/hermesh/compare/${info.branch}?expand=1`,
  ]);
  await page.locator(".side-h").hover();
  await expect(row.getByRole("img", { name: "已推送" })).toBeVisible();

  // Restore local bare origin for the squash-merge sync check below.
  execFileSync("git", ["remote", "set-url", "origin", origin], { cwd: repo, env: gitEnv });

  // Squash-merge on remote origin/main via a separate clone (local repo never fetches),
  // then hover the row: on-demand remote sync flips both card and row mark to merged!
  const ghClone = path.join(fs.realpathSync.native(fs.mkdtempSync(path.join(os.tmpdir(), "hmgh-"))), "clone");
  execFileSync("git", ["clone", "-q", origin, ghClone], { env: gitEnv });
  execFileSync("git", ["fetch", "-q", "origin", info.branch], { cwd: ghClone, env: gitEnv });
  execFileSync("git", ["merge", "-q", "--squash", "FETCH_HEAD"], { cwd: ghClone, env: gitEnv });
  execFileSync("git", ["commit", "-q", "-m", "feat: squash merge (#1)"], { cwd: ghClone, env: gitEnv });
  execFileSync("git", ["push", "-q", "origin", "main"], { cwd: ghClone, env: gitEnv });

  await page.waitForTimeout(10_200);
  await expect(async () => {
    await page.locator(".side-h").hover();
    await row.hover();
    await expect(card).toContainText("已合并至 main", { timeout: 3_000 });
  }).toPass({ timeout: 20_000 });
  await page.locator(".side-h").hover();
  await expect(row.getByRole("img", { name: "已合并" })).toBeVisible();

  await app.close();
});

test("a session linked to a GitHub PR shows draft, open, and remote merge states in the sidebar and hover card", async () => {
  test.setTimeout(120_000);
  expect(fixture.githubMock).toBeTruthy();

  const setPR = async (body: { key: string; number: number; url: string; title?: string; state: string; isDraft: boolean; baseRefName: string }) => {
    const res = await fetch(`${fixture.githubMock}/set`, {
      method: "POST",
      headers: { "content-type": "application/json" },
      body: JSON.stringify(body),
    });
    expect(res.ok).toBe(true);
  };

  await setPR({
    key: "torvalds/linux#999",
    number: 999,
    url: "https://github.com/torvalds/linux/pull/999",
    state: "OPEN",
    isDraft: false,
    baseRefName: "master",
  });
  await setPR({
    key: "hermeshai/hermesh#71",
    number: 71,
    url: "https://github.com/hermeshai/hermesh/pull/71",
    state: "OPEN",
    isDraft: true,
    baseRefName: "main",
  });

  const { app, page } = await launch();
  const list = await sessionList(page);
  const card = page.getByTestId("session-hover-card");

  // Mentioning an unrelated PR URL in plain conversation does not bind the session to that PR.
  await cli("session", "start", "--project", "demo", "--agent", "gemini", "--title", "仅引用外部PR", "--prompt", "say 参考 https://github.com/torvalds/linux/pull/999 的做法即可", "--wait");
  const refRow = list.getByRole("listitem").filter({ hasText: "仅引用外部PR" });
  await expect(refRow).toBeVisible();
  await expect(async () => {
    await page.locator(".side-h").hover();
    await refRow.hover();
    await expect(card).toBeVisible({ timeout: 3_000 });
  }).toPass({ timeout: 15_000 });
  await expect(card.locator(".shover-git")).toHaveCount(0);
  await page.locator(".side-h").hover();
  await expect(card).toHaveCount(0);
  await refRow.click();
  await expect(refRow.locator(".smeta [role=img]")).toHaveCount(0);

  // Creating a PR via `gh pr create` binds the session even when the session's own worktree has 0 commits (cross-repo workflow).
  const crossPrSession = JSON.parse(
    await cli(
      "session",
      "start",
      "--project",
      "demo",
      "--agent",
      "gemini",
      "--title",
      "跨仓提交PR",
      "--prompt",
      "shell echo https://github.com/hermeshai/hermesh/pull/71 && echo gh pr create --fill\nsay PR 已创建",
      "--wait",
      "-o",
      "json",
    ),
  ).session as { session_id: string };
  const prRow = list.getByRole("listitem").filter({ hasText: "跨仓提交PR" });
  await expect(prRow).toBeVisible();
  await prRow.click();
  await page.locator(".side-h").hover();

  await expect(prRow.getByRole("img", { name: "草稿 PR" })).toBeVisible({ timeout: 10_000 });
  await expect(async () => {
    await page.locator(".side-h").hover();
    await prRow.hover();
    await expect(card).toContainText("PR #71 · 草稿", { timeout: 3_000 });
  }).toPass({ timeout: 15_000 });
  await page.locator(".side-h").hover();

  // Ready the PR on GitHub, then focus the app window: row and hover card flip from Draft -> Open.
  await setPR({
    key: "hermeshai/hermesh#71",
    number: 71,
    url: "https://github.com/hermeshai/hermesh/pull/71",
    state: "OPEN",
    isDraft: false,
    baseRefName: "main",
  });
  await page.waitForTimeout(1600);
  await page.evaluate(() => window.dispatchEvent(new Event("focus")));
  await expect(prRow.getByRole("img", { name: "已推送" })).toBeVisible({ timeout: 10_000 });
  await app.evaluate(({ shell }) => {
    const urls: string[] = [];
    (globalThis as { __prOpened?: string[] }).__prOpened = urls;
    shell.openExternal = async (url: string) => void urls.push(url);
  });
  await expect(async () => {
    await page.locator(".side-h").hover();
    await prRow.hover();
    await expect(card).toContainText("PR #71 · 已开启", { timeout: 3_000 });
  }).toPass({ timeout: 15_000 });
  await expect(card).toContainText("已在 GitHub 开启，等待合并");
  await card.hover();
  const prLink = card.locator("a.shover-state-link");
  await expect(prLink).toHaveAttribute("href", "https://github.com/hermeshai/hermesh/pull/71");
  await prLink.click();
  await expect.poll(() => app.evaluate(() => (globalThis as { __prOpened?: string[] }).__prOpened ?? [])).toEqual([
    "https://github.com/hermeshai/hermesh/pull/71",
  ]);
  await page.locator(".side-h").hover();

  // Merge PR #71 manually on GitHub without touching local git refs, then focus the app window:
  // row and hover card flip to Merged!
  await setPR({
    key: "hermeshai/hermesh#71",
    number: 71,
    url: "https://github.com/hermeshai/hermesh/pull/71",
    title: "Desktop e2e: hover a shut project",
    state: "MERGED",
    isDraft: false,
    baseRefName: "main",
  });
  await page.waitForTimeout(1600);
  await page.evaluate(() => window.dispatchEvent(new Event("focus")));
  await expect(prRow.getByRole("img", { name: "已合并" })).toBeVisible({ timeout: 10_000 });
  await expect(async () => {
    await page.locator(".side-h").hover();
    await prRow.hover();
    await expect(card).toContainText("PR #71 · 已合并至 main", { timeout: 3_000 });
  }).toPass({ timeout: 15_000 });
  await expect(card).toContainText("代码改动已合入 main");
  await page.locator(".side-h").hover();

  // Opening a second PR (#72, OPEN) in the SAME session tracks both #71 (Merged) and #72 (Open):
  // sidebar row shows the single rolled-up active pushed mark, hover card lists every PR with its
  // own status & link, and the composer capsule shows `#72 +1` with both PRs in its popover.
  await setPR({
    key: "hermeshai/hermesh#72",
    number: 72,
    url: "https://github.com/hermeshai/hermesh/pull/72",
    title: "Telegram: follow-up DM routing fix",
    state: "OPEN",
    isDraft: false,
    baseRefName: "main",
  });
  await cli(
    "session",
    "send",
    crossPrSession.session_id,
    "--message",
    "shell echo https://github.com/hermeshai/hermesh/pull/72 && echo gh pr create --fill\nsay 第二个 PR 已创建",
    "--wait",
  );
  await prRow.click();
  await page.locator(".side-h").hover();
  await expect(prRow.getByRole("img", { name: "已推送" })).toBeVisible({ timeout: 10_000 });
  await expect(async () => {
    await page.locator(".side-h").hover();
    await prRow.hover();
    await expect(card).toContainText("PR #71 · 已合并至 main", { timeout: 3_000 });
    await expect(card).toContainText("PR #72 · 已开启", { timeout: 3_000 });
  }).toPass({ timeout: 15_000 });
  await page.locator(".side-h").hover();

  const capsuleBtn = page.getByTestId("session-git-capsule-branch");
  await expect(capsuleBtn).toContainText("#72");
  await expect(capsuleBtn).toContainText("+1");
  await capsuleBtn.click();
  const popover = page.getByTestId("session-git-popover");
  await expect(popover).toContainText("PR #71 · 已合并至 main");
  await expect(popover).toContainText("PR #72 · 已开启");
  await page.keyboard.press("Escape");

  // Once PR #72 also merges, the sidebar row rolls up to Merged while keeping both PRs listed.
  await setPR({
    key: "hermeshai/hermesh#72",
    number: 72,
    url: "https://github.com/hermeshai/hermesh/pull/72",
    title: "Telegram: follow-up DM routing fix",
    state: "MERGED",
    isDraft: false,
    baseRefName: "main",
  });
  await page.waitForTimeout(5100);
  await page.evaluate(() => window.dispatchEvent(new Event("focus")));
  await expect(prRow.getByRole("img", { name: "已合并" })).toBeVisible({ timeout: 10_000 });
  await expect(async () => {
    await page.locator(".side-h").hover();
    await prRow.hover();
    await expect(card).toContainText("PR #71 · 已合并至 main", { timeout: 3_000 });
    await expect(card).toContainText("PR #72 · 已合并至 main", { timeout: 3_000 });
  }).toPass({ timeout: 15_000 });
  await page.locator(".side-h").hover();

  // A dirty session with a linked cross-repo PR keeps the uncommitted warning as primary
  // status (no pushed mark on the row) while still showing the linked PR row + repo slug.
  await setPR({
    key: "hermeshai/hermesh#94",
    number: 94,
    url: "https://github.com/hermeshai/hermesh/pull/94",
    state: "OPEN",
    isDraft: false,
    baseRefName: "main",
  });
  await cli(
    "session",
    "start",
    "--project",
    "demo",
    "--agent",
    "gemini",
    "--title",
    "本地未提交但已建PR",
    "--prompt",
    "write local-wip.txt wip\nshell echo https://github.com/hermeshai/hermesh/pull/94 && echo gh pr create --fill\nsay 已建 PR 94",
    "--wait",
  );
  const dirtyPrRow = list.getByRole("listitem").filter({ hasText: "本地未提交但已建PR" });
  await expect(dirtyPrRow).toBeVisible();
  await expect(dirtyPrRow.locator(".gmark")).toHaveCount(0);
  await expect(async () => {
    await page.locator(".side-h").hover();
    await dirtyPrRow.hover();
    await expect(card).toContainText("1 个文件改动未提交", { timeout: 3_000 });
  }).toPass({ timeout: 15_000 });
  await expect(card.locator(".shover-row-pr")).toContainText("PR #94 · 已开启");
  await expect(card.locator(".shover-row-pr")).toContainText("hermeshai/hermesh");
  await page.locator(".side-h").hover();

  // Conversation content renders GitHub PR status icons (open, merged, draft, closed),
  // autolinks `owner/repo#num` and subsequent `#num` mentions, and styles branch & commit links.
  await setPR({
    key: "acme-corp/capsule#96",
    number: 96,
    url: "https://github.com/acme-corp/capsule/pull/96",
    title: "Capsule environment switch",
    state: "OPEN",
    isDraft: false,
    baseRefName: "main",
  });
  await setPR({
    key: "acme-corp/capsule#98",
    number: 98,
    url: "https://github.com/acme-corp/capsule/pull/98",
    title: "WIP draft prototype",
    state: "OPEN",
    isDraft: true,
    baseRefName: "main",
  });
  await setPR({
    key: "acme-corp/capsule#99",
    number: 99,
    url: "https://github.com/acme-corp/capsule/pull/99",
    title: "Superseded spike",
    state: "CLOSED",
    isDraft: false,
    baseRefName: "main",
  });

  await cli(
    "session",
    "start",
    "--project",
    "demo",
    "--agent",
    "gemini",
    "--title",
    "富链接状态展示",
    "--prompt",
    [
      "say 汇总：acme-corp/capsule#96 与复核 #96；已合并 https://github.com/hermeshai/hermesh/pull/71 及 #71；草稿 acme-corp/capsule#98；关闭 acme-corp/capsule#99；分支 https://github.com/acme-corp/capsule/tree/feat/rich-links；提交 https://github.com/acme-corp/capsule/commit/631a0159abcdef",
    ].join("\n"),
    "--wait",
  );
  const richRow = list.getByRole("listitem").filter({ hasText: "富链接状态展示" });
  await expect(richRow).toBeVisible();
  await richRow.click();

  const log = page.getByRole("log", { name: "对话" });
  const ghLinks = log.getByTestId("github-link");
  await expect(ghLinks).toHaveCount(8);

  // Batch ResolvePullRequests transitions all PR chips to their exact GitHub states:
  await expect(ghLinks.nth(0)).toHaveAttribute("data-gh-state", "open", { timeout: 10_000 });
  await expect(ghLinks.nth(0)).toContainText("acme-corp/capsule#96");
  await expect(ghLinks.nth(1)).toHaveAttribute("data-gh-state", "open");
  await expect(ghLinks.nth(1)).toHaveText("#96");

  // PR #71 was already synced via L1 session gitStatus with its title, so it shows title on frame 0 with merged state!
  await expect(ghLinks.nth(2)).toHaveAttribute("data-gh-state", "merged");
  await expect(ghLinks.nth(2)).toContainText("hermeshai/hermesh#71 · Desktop e2e: hover a shut project");
  await expect(ghLinks.nth(3)).toHaveAttribute("data-gh-state", "merged");
  await expect(ghLinks.nth(3)).toHaveText("#71");

  await expect(ghLinks.nth(4)).toHaveAttribute("data-gh-state", "draft");
  await expect(ghLinks.nth(5)).toHaveAttribute("data-gh-state", "closed");
  await expect(ghLinks.nth(6)).toHaveAttribute("data-gh-kind", "branch");
  await expect(ghLinks.nth(6)).toHaveText("feat/rich-links");
  await expect(ghLinks.nth(7)).toHaveAttribute("data-gh-kind", "commit");
  await expect(ghLinks.nth(7)).toHaveText("631a015");

  await ghLinks.nth(1).click();
  await expect.poll(() => app.evaluate(() => (globalThis as { __prOpened?: string[] }).__prOpened ?? [])).toContain(
    "https://github.com/acme-corp/capsule/pull/96",
  );

  // Direct attention (hovering an open PR without any window focus event) also refreshes it to Merged live.
  await setPR({
    key: "hermeshai/hermesh#113",
    number: 113,
    url: "https://github.com/hermeshai/hermesh/pull/113",
    state: "OPEN",
    isDraft: false,
    baseRefName: "main",
  });
  await cli(
    "session",
    "start",
    "--project",
    "demo",
    "--agent",
    "gemini",
    "--title",
    "悬停实时刷新PR",
    "--prompt",
    "shell echo https://github.com/hermeshai/hermesh/pull/113 && echo gh pr create --fill\nsay PR 113 已创建",
    "--wait",
  );
  const hoverPrRow = list.getByRole("listitem").filter({ hasText: "悬停实时刷新PR" });
  await expect(hoverPrRow).toBeVisible();
  await hoverPrRow.click();
  await refRow.click();
  await page.locator(".side-h").hover();
  await expect(hoverPrRow.getByRole("img", { name: "已推送" })).toBeVisible({ timeout: 10_000 });

  await setPR({
    key: "hermeshai/hermesh#113",
    number: 113,
    url: "https://github.com/hermeshai/hermesh/pull/113",
    state: "MERGED",
    isDraft: false,
    baseRefName: "main",
  });
  // Wait past the 5s per-session inspect cooldown if needed, then hover directly (no window focus event!).
  await page.waitForTimeout(5200);
  await expect(async () => {
    await page.locator(".side-h").hover();
    await hoverPrRow.hover();
    await expect(card).toContainText("PR #113 · 已合并至 main", { timeout: 4_000 });
  }).toPass({ timeout: 15_000 });
  await page.locator(".side-h").hover();
  await expect(hoverPrRow.getByRole("img", { name: "已合并" })).toBeVisible({ timeout: 5_000 });

  await app.close();
});

test("concurrent active sessions stay in creation order without jumping, support drag reorder and reset, and pin to the top", async () => {
  test.setTimeout(120_000);
  const profile = fs.mkdtempSync(path.join(os.tmpdir(), "hmdesk-"));
  let { app, page } = await launch(fixture.socket, { profile });
  let list = await sessionList(page);

  await cli("session", "start", "--project", "demo", "--agent", "gemini", "--title", "并发任务 A", "--prompt", "shell sleep 3\nshell sleep 60\nsay A好");
  const active = () => list.getByRole("group", { name: "进行中" });
  await expect(active()).toContainText("并发任务 A");

  await cli("session", "start", "--project", "demo", "--agent", "gemini", "--title", "并发任务 B", "--prompt", "shell sleep 60\nsay B好");
  await expect(active()).toContainText("并发任务 B");

  const activeTitles = () => active().locator(".stitle").allInnerTexts();
  await expect.poll(activeTitles).toEqual(["并发任务 B", "并发任务 A", "跑很久"]);

  // Wait until "并发任务 A" finishes its first 3s tool step so its updatedAt overtakes "并发任务 B".
  await expect.poll(async () => {
    const r = await page.evaluate(async () => {
      const res = await fetch("app://hermesh/api/hermesh.local.v1.LocalService/ListSessions", {
        method: "POST",
        headers: { "content-type": "application/json" },
        body: JSON.stringify({ limit: 50 }),
      });
      return ((await res.json()).sessions as { title: string; updatedAt: string }[]).map((s) => [s.title, Date.parse(s.updatedAt)]);
    });
    const byTitle = Object.fromEntries(r);
    return (byTitle["并发任务 A"] ?? 0) > (byTitle["并发任务 B"] ?? Infinity);
  }, { timeout: 15_000 }).toBe(true);

  // Even after "并发任务 A" updated more recently, 进行中 stays rock-solid in creation order.
  expect(await activeTitles()).toEqual(["并发任务 B", "并发任务 A", "跑很久"]);

  // Drag "跑很久" above "并发任务 B" inside 进行中; the custom order persists across relaunch and resets from View Options.
  const dragRow = async (fromLocator: ReturnType<typeof page.locator>, toX: number, toY: number) => {
    const box = (await fromLocator.boundingBox())!;
    await page.mouse.move(box.x + 60, box.y + box.height / 2);
    await page.mouse.down();
    await page.mouse.move(box.x + 60, box.y - 8, { steps: 3 });
    await page.mouse.move(toX, toY, { steps: 8 });
    await page.mouse.up();
  };

  const topBox = (await active().getByRole("listitem").first().boundingBox())!;
  await dragRow(active().getByRole("listitem").filter({ hasText: "跑很久" }), topBox.x + 60, topBox.y + 2);
  await expect.poll(activeTitles).toEqual(["跑很久", "并发任务 B", "并发任务 A"]);

  await app.close();
  ({ app, page } = await launch(fixture.socket, { profile }));
  list = await sessionList(page);
  await expect.poll(activeTitles).toEqual(["跑很久", "并发任务 B", "并发任务 A"]);

  await page.getByRole("button", { name: "视图选项" }).click();
  await page.getByRole("menu", { name: "视图选项" }).getByRole("menuitem", { name: /排序/ }).hover();
  await page.getByRole("menu", { name: "排序" }).getByRole("menuitem", { name: "恢复默认顺序" }).click();
  await expect.poll(activeTitles).toEqual(["并发任务 B", "并发任务 A", "跑很久"]);

  // Pinning via ⋯ moves a task into the top 置顶 group; dragging another task into 置顶 pins and orders it too.
  const rowA = active().getByRole("listitem").filter({ hasText: "并发任务 A" });
  // Hover again if the row moves from under the pointer (running rows still settle after the sort change) and hides ⋯.
  await expect(async () => {
    await rowA.hover();
    await rowA.getByRole("button", { name: "更多操作" }).click({ timeout: 2_000 });
  }).toPass({ timeout: 15_000 });
  await page.getByRole("menu", { name: "更多操作" }).getByRole("menuitem", { name: "置顶" }).click();

  const pinned = list.getByRole("group", { name: "置顶" });
  await expect(pinned).toContainText("并发任务 A");
  await expect(active()).not.toContainText("并发任务 A");
  expect((await list.locator(".grp-h").allInnerTexts())[0]).toBe("置顶");

  await cli("session", "start", "--project", "demo", "--agent", "gemini", "--title", "刚跑完的", "--prompt", "say 好", "--wait");
  await expect(list.getByRole("group", { name: "已结束" })).toContainText("刚跑完的");

  const pinTopBox = (await pinned.getByRole("listitem").first().boundingBox())!;
  await dragRow(list.getByRole("listitem").filter({ hasText: "刚跑完的" }), pinTopBox.x + 60, pinTopBox.y + 2);
  await expect.poll(() => pinned.locator(".stitle").allInnerTexts()).toEqual(["刚跑完的", "并发任务 A"]);

  // Unpinning via ⋯ returns "刚跑完的" to 已结束; unpin "并发任务 A" too so later tests start with no pinned rows.
  const pinnedDone = pinned.getByRole("listitem").filter({ hasText: "刚跑完的" });
  // Hover again if the row moves from under the pointer (it settles after a drop) and hides ⋯.
  await expect(async () => {
    await pinnedDone.hover();
    await pinnedDone.getByRole("button", { name: "更多操作" }).click({ timeout: 2_000 });
  }).toPass({ timeout: 15_000 });
  await page.getByRole("menu", { name: "更多操作" }).getByRole("menuitem", { name: "取消置顶" }).click();
  await expect(list.getByRole("group", { name: "已结束" })).toContainText("刚跑完的");

  const pinnedActive = pinned.getByRole("listitem").filter({ hasText: "并发任务 A" });
  // Hover again if the row moves from under the pointer (it settles after a drop) and hides ⋯.
  await expect(async () => {
    await pinnedActive.hover();
    await pinnedActive.getByRole("button", { name: "更多操作" }).click({ timeout: 2_000 });
  }).toPass({ timeout: 15_000 });
  await page.getByRole("menu", { name: "更多操作" }).getByRole("menuitem", { name: "取消置顶" }).click();
  await expect(pinned).toHaveCount(0);

  await app.close();
});

test("drag-and-drop places sessions into any slot across done, attention, project, and pinned sections with clean sidebar-scoped visuals", async () => {
  test.setTimeout(150_000);
  // Seed 5 finished tasks so the top 5 of 已结束 are deterministic regardless of earlier tests: [完成 5, 完成 4, 完成 3, 完成 2, 完成 1].
  for (const title of ["完成 1", "完成 2", "完成 3", "完成 4", "完成 5"]) {
    await cli("session", "start", "--project", "demo", "--agent", "gemini", "--title", title, "--prompt", "say 好", "--wait");
  }

  const profile = fs.mkdtempSync(path.join(os.tmpdir(), "hmdrag-"));
  let { app, page } = await launch(fixture.socket, { profile });
  let list = await sessionList(page);

  const group = (name: string) => list.getByRole("group", { name });
  const titlesOf = (name: string) => group(name).locator(".stitle").allInnerTexts();
  const topDone = async (n = 5) => (await titlesOf("已结束")).slice(0, n);
  const rowIn = (gName: string, title: string) => group(gName).getByRole("listitem").filter({ hasText: title });

  // Drags a row onto another, dropping at at(the other's box). In a short window (the CI Macs' and
  // PCs' screens) the two may not both be in sight, and one at the list's edge scrolls it while
  // dragged over: as one would, it scrolls each row to the list's middle before going to it.
  const dragTo = async (from: ReturnType<typeof page.locator>, to: ReturnType<typeof page.locator>, at: (b: { y: number; height: number }) => number) => {
    const middle = (row: ReturnType<typeof page.locator>) => row.evaluate((el) => el.scrollIntoView({ block: "center" }));
    await middle(from);
    const box = (await from.boundingBox())!;
    const x = box.x + 80;
    const startY = box.y + box.height / 2;
    await page.mouse.move(x, startY);
    await page.mouse.down();
    await page.mouse.move(x, startY + 8, { steps: 3 });
    await middle(to);
    const toY = at((await to.boundingBox())!);
    await page.mouse.move(x, toY, { steps: 8 });
    await page.mouse.up();
  };

  await expect.poll(() => topDone()).toEqual(["完成 5", "完成 4", "完成 3", "完成 2", "完成 1"]);
  for (let i = (await titlesOf("需要处理")).length; i < 3; i++) {
    const title = `待处理 ${i + 1}`;
    await cli("session", "start", "--project", "demo", "--agent", "gemini", "--title", title, "--prompt", "fail rate limited", "--wait").catch(() => {});
    await expect(group("需要处理")).toContainText(title);
  }
  const initialAttention = await titlesOf("需要处理");
  expect(initialAttention).toHaveLength(3);

  // 1. Visual & geometry checks during drag on a selected row:
  //    - Starting a drag (spawning .pin-dropzone) causes 0px layout shift on existing rows.
  //    - .srow.sel.drag-ghost is opaque (alpha === 1) with no action buttons inside.
  //    - .drop-line stays strictly inside the 288px sidebar and sits between the two target rows.
  const targetSel = rowIn("已结束", "完成 3");
  await targetSel.click();
  await expect(targetSel).toHaveClass(/\bsel\b/);
  await targetSel.evaluate((el) => el.scrollIntoView({ block: "center" }));

  const sideBox = (await page.locator(".side").boundingBox())!;
  const d5Before = (await rowIn("已结束", "完成 5").boundingBox())!;
  const d4Before = (await rowIn("已结束", "完成 4").boundingBox())!;
  const d3Box = (await targetSel.boundingBox())!;

  await page.mouse.move(d3Box.x + 80, d3Box.y + d3Box.height / 2);
  await page.mouse.down();
  await page.mouse.move(d3Box.x + 80, d3Box.y + d3Box.height / 2 - 10, { steps: 3 });

  // Zero layout jump when .pin-dropzone appears!
  await expect(page.locator(".pin-dropzone")).toBeVisible();
  const d5During = (await rowIn("已结束", "完成 5").boundingBox())!;
  expect(Math.abs(d5During.y - d5Before.y)).toBeLessThanOrEqual(0.5);

  // Ghost is opaque and stripped of .rowacts.
  const ghostInfo = await page.locator(".srow.drag-ghost").evaluate((el) => {
    const bg = getComputedStyle(el).backgroundColor;
    const m = bg.match(/rgba?\(([^)]+)\)/);
    const parts = m ? m[1].split(",").map((s) => Number(s.trim())) : [];
    const alpha = parts.length === 4 ? parts[3] : 1;
    return { alpha, acts: el.querySelectorAll(".rowacts").length };
  });
  expect(ghostInfo).toEqual({ alpha: 1, acts: 0 });

  // Move between 完成 5 (index 0) and 完成 4 (index 1) -> drop-line appears inside sidebar between them.
  await page.mouse.move(d3Box.x + 80, d4Before.y + d4Before.height * 0.3, { steps: 6 });
  const lineBox = (await page.locator(".drop-line").boundingBox())!;
  expect(lineBox.x).toBeGreaterThanOrEqual(sideBox.x);
  expect(lineBox.x + lineBox.width).toBeLessThanOrEqual(sideBox.x + sideBox.width);
  expect(lineBox.y).toBeGreaterThanOrEqual(d5Before.y + d5Before.height - 3);
  expect(lineBox.y).toBeLessThanOrEqual(d4Before.y + 3);
  await snap(page, "drag-reorder-done");
  await expect(page.getByTestId("session-hover-card")).toHaveCount(0);

  // Pressing Escape cancels the active drag cleanly without changing order.
  await page.keyboard.press("Escape");
  await expect(page.locator(".srow.drag-ghost")).toHaveCount(0);
  await expect(page.locator(".drop-line")).toHaveCount(0);
  await page.mouse.up();
  expect(await topDone()).toEqual(["完成 5", "完成 4", "完成 3", "完成 2", "完成 1"]);

  // 2. Arbitrary slot reordering inside 已结束 (status:done):
  // (a) 5th -> Top (slot 0, without accidentally triggering pin-dropzone)
  await dragTo(rowIn("已结束", "完成 1"), rowIn("已结束", "完成 5"), (b) => b.y + 6);
  await expect.poll(() => topDone()).toEqual(["完成 1", "完成 5", "完成 4", "完成 3", "完成 2"]);
  await expect(group("置顶")).toHaveCount(0);

  // (b) Top -> Middle (move "完成 1" between "完成 4" and "完成 3", i.e. onto "完成 4"'s body)
  await dragTo(rowIn("已结束", "完成 1"), rowIn("已结束", "完成 4"), (b) => b.y + b.height * 0.6);
  await expect.poll(() => topDone()).toEqual(["完成 5", "完成 4", "完成 1", "完成 3", "完成 2"]);

  // (c) Middle -> 5th (move "完成 4" right after "完成 2")
  await dragTo(rowIn("已结束", "完成 4"), rowIn("已结束", "完成 2"), (b) => b.y + b.height * 0.6);
  await expect.poll(() => topDone()).toEqual(["完成 5", "完成 1", "完成 3", "完成 2", "完成 4"]);

  // (d) Adjacent 1-step swap down ("完成 1" index 1 <-> "完成 3" index 2) and back up
  await dragTo(rowIn("已结束", "完成 1"), rowIn("已结束", "完成 3"), (b) => b.y + b.height * 0.6);
  await expect.poll(() => topDone()).toEqual(["完成 5", "完成 3", "完成 1", "完成 2", "完成 4"]);

  await dragTo(rowIn("已结束", "完成 1"), rowIn("已结束", "完成 3"), (b) => b.y + b.height * 0.35);
  await expect.poll(() => topDone()).toEqual(["完成 5", "完成 1", "完成 3", "完成 2", "完成 4"]);

  // 3. Reordering inside 需要处理 (status:attention): move last item to top.
  const [att0, att1, att2] = initialAttention;
  await dragTo(rowIn("需要处理", att2), rowIn("需要处理", att0), (b) => b.y + 6);
  await expect.poll(() => titlesOf("需要处理")).toEqual([att2, att0, att1]);

  // 4. Pin via .pin-dropzone, pin into middle/bottom of 置顶, reorder within 置顶, and drag OUT of 置顶 into a specific middle slot of 已结束!
  const listBox = (await page.locator(".side-list").boundingBox())!;
  // Pin "完成 2" via top pin-dropzone (scroll source row into view first so short viewports never click past the list footer).
  const pinSrc = rowIn("已结束", "完成 2");
  await pinSrc.evaluate((el) => el.scrollIntoView({ block: "center" }));
  const pinSrcBox = (await pinSrc.boundingBox())!;
  await page.mouse.move(pinSrcBox.x + 80, pinSrcBox.y + pinSrcBox.height / 2);
  await page.mouse.down();
  await page.mouse.move(pinSrcBox.x + 80, listBox.y + 12, { steps: 10 });
  await expect(page.locator(".pin-dropzone.over")).toBeVisible();
  await snap(page, "drag-pin-dropzone");
  await page.mouse.up();
  await expect.poll(() => titlesOf("置顶")).toEqual(["完成 2"]);

  // Drag "完成 4" to bottom of 置顶 -> ["完成 2", "完成 4"].
  await dragTo(rowIn("已结束", "完成 4"), rowIn("置顶", "完成 2"), (b) => b.y + b.height * 0.8);
  await expect.poll(() => titlesOf("置顶")).toEqual(["完成 2", "完成 4"]);

  // Drag "完成 3" into the MIDDLE of 置顶 (between "完成 2" and "完成 4") -> ["完成 2", "完成 3", "完成 4"].
  await dragTo(rowIn("已结束", "完成 3"), rowIn("置顶", "完成 4"), (b) => b.y + b.height * 0.2);
  await expect.poll(() => titlesOf("置顶")).toEqual(["完成 2", "完成 3", "完成 4"]);

  // Reorder inside 置顶: move "完成 4" above "完成 2" -> ["完成 4", "完成 2", "完成 3"].
  await dragTo(rowIn("置顶", "完成 4"), rowIn("置顶", "完成 2"), (b) => b.y + 6);
  await expect.poll(() => titlesOf("置顶")).toEqual(["完成 4", "完成 2", "完成 3"]);

  // Drag "完成 4" OUT of 置顶 directly between "完成 5" and "完成 1" in 已结束, then move "完成 1" above "完成 5":
  // 置顶 keeps ["完成 2", "完成 3"] (reverse of natural ["完成 3", "完成 2"]), and top 3 of 已结束 become ["完成 1", "完成 5", "完成 4"]!
  await dragTo(rowIn("置顶", "完成 4"), rowIn("已结束", "完成 1"), (b) => b.y + b.height * 0.25);
  await expect.poll(() => titlesOf("置顶")).toEqual(["完成 2", "完成 3"]);
  await expect.poll(() => topDone(3)).toEqual(["完成 5", "完成 4", "完成 1"]);

  await dragTo(rowIn("已结束", "完成 1"), rowIn("已结束", "完成 5"), (b) => b.y + 6);
  await expect.poll(() => topDone(3)).toEqual(["完成 1", "完成 5", "完成 4"]);

  // 5. Switch to 按项目 (project grouping) and reorder mixed-status rows inside "demo".
  await page.getByRole("button", { name: "视图选项" }).click();
  await page.getByRole("menu", { name: "视图选项" }).getByRole("menuitem", { name: /分组/ }).hover();
  await page.getByRole("menu", { name: "分组" }).getByRole("menuitemradio", { name: "按项目" }).click();

  const demoBefore = await titlesOf("demo");
  expect(demoBefore.length).toBeGreaterThanOrEqual(4);
  const movedTitle = demoBefore[2];
  await dragTo(rowIn("demo", movedTitle), group("demo").getByRole("listitem").first(), (b) => b.y + 6);
  await expect.poll(() => titlesOf("demo")).toEqual([movedTitle, demoBefore[0], demoBefore[1], ...demoBefore.slice(3)]);

  // 6. Switch back to 按状态, relaunch app, verify all custom orders persisted, then reset order.
  await page.getByRole("button", { name: "视图选项" }).click();
  await page.getByRole("menu", { name: "视图选项" }).getByRole("menuitem", { name: /分组/ }).hover();
  await page.getByRole("menu", { name: "分组" }).getByRole("menuitemradio", { name: "按状态" }).click();

  await app.close();
  ({ app, page } = await launch(fixture.socket, { profile }));
  list = await sessionList(page);
  await expect.poll(() => titlesOf("置顶")).toEqual(["完成 2", "完成 3"]);
  await expect.poll(() => topDone(3)).toEqual(["完成 1", "完成 5", "完成 4"]);
  await expect.poll(() => titlesOf("需要处理")).toEqual([att2, att0, att1]);

  await page.getByRole("button", { name: "视图选项" }).click();
  await page.getByRole("menu", { name: "视图选项" }).getByRole("menuitem", { name: /排序/ }).hover();
  await page.getByRole("menu", { name: "排序" }).getByRole("menuitem", { name: "恢复默认顺序" }).click();
  await expect.poll(() => titlesOf("置顶")).toEqual(["完成 3", "完成 2"]);
  await expect.poll(() => topDone(3)).toEqual(["完成 5", "完成 4", "完成 1"]);
  await expect.poll(() => titlesOf("需要处理")).toEqual(initialAttention);

  await app.close();
});
