import { expect, test } from "@playwright/test";
import { launch, pickFrom, snap } from "./app";

// Importing agents' own sessions (docs/session-import.md) on this Mac (TestDesktopSessionImport).
// A fake Codex keeps four threads: one of the owner's in the project "demo", one Hermesh started
// there (never offered), and two in a folder "web" under the system's temporary folder, so not a
// project and offered under Other Places. The fake ACP agent, as Gemini CLI, lists one session in
// "demo", as Antigravity does. Each launch is a new profile: the sidebar reminds once more, every
// agent with something left on one card.

type Page = import("@playwright/test").Page;
const sideRow = (page: Page, title: string) => page.locator(".side-sessions [role=listitem]").filter({ hasText: title });
const codexCard = (page: Page) => page.getByTestId("import-reminder").filter({ hasText: "Codex" });
const tab = (page: Page, agent: string) => page.getByTestId(`import-tab-${agent}`);

test("the sidebar reminds once of both agents' sessions; one sheet, a tab each, imports from both, and they go on", async () => {
  test.setTimeout(150_000);
  const { app, page } = await launch();
  try {
    // Above the account: every agent's on one card (web's are temporary, so not counted).
    const card = page.getByTestId("import-reminder");
    await expect(card).toContainText("导入 2 个会话", { timeout: 30_000 });
    await expect(card).toContainText("来自 2 个 Agent");
    await expect(card.locator("em")).toHaveCount(0);
    await snap(page, "session-import-reminder");

    await card.click();
    const sheet = page.getByTestId("import-sessions-sheet");
    await expect(sheet.getByRole("heading")).toHaveText("导入会话");
    await expect(tab(page, "codex")).toHaveAttribute("aria-selected", "true");
    await expect(tab(page, "gemini")).toContainText("Gemini");
    // Codex's: the project's folder (its name is the test's temporary one), open, its session unticked.
    const demo = sheet.locator(".im-fold").filter({ has: page.getByTestId("import-session-thr_login") });
    await expect(demo.getByTestId("import-session-thr_login")).toContainText("Fix the login page", { timeout: 30_000 });
    await expect(demo.getByTestId("import-session-thr_login")).toHaveAttribute("aria-checked", "false");
    await expect(sheet).not.toContainText("A Hermesh session");
    await expect(sheet).toContainText("其他位置");
    const web = sheet.getByTestId("import-folder-web");
    // Temporary and not chosen: it says it becomes a project only once ticked.
    await expect(web.getByRole("checkbox", { name: "web" })).toHaveAttribute("aria-checked", "false");
    await expect(web).not.toContainText("将添加为项目");
    await expect(sheet.getByTestId("import-sessions-go")).toBeDisabled();
    await expect(sheet).toContainText("在各个 Agent 下勾选，一起导入");
    await snap(page, "session-import-sheet");

    // Codex's whole folder, then Gemini's one session; back on Codex, its ticks are kept.
    await web.getByRole("checkbox", { name: "web" }).click();
    await expect(web).toContainText("将添加为项目");
    await expect(tab(page, "codex")).toContainText("2/");
    await tab(page, "gemini").click();
    await expect(sheet.getByTestId("import-session-g_header")).toContainText("Sticky header", { timeout: 30_000 });
    await sheet.getByTestId("import-session-g_header").click();
    await tab(page, "codex").click();
    await expect(web.getByRole("checkbox", { name: "web" })).toHaveAttribute("aria-checked", "true");
    await expect(sheet.locator(".im-left")).toHaveText(/^已选 3 个 · Codex 2、Gemini.* 1 · 会添加 1 个项目$/);
    await expect(sheet.getByTestId("import-sessions-go")).toHaveText("导入 3 个会话");
    await snap(page, "session-import-sheet-tabs");

    // Several agents': in the background, one after another, then told in a toast.
    await sheet.getByTestId("import-sessions-go").click();
    await expect(sheet).toHaveCount(0);
    await expect(page.getByRole("status").filter({ hasText: "已导入 3 个会话" })).toBeVisible({ timeout: 60_000 });
    // Reminded once: imported, it does not come back.
    await expect(card).toHaveCount(0);

    // In the sidebar; each goes on with its conversation, from where its agent left it.
    await expect(sideRow(page, "Fix the table")).toHaveCount(1);
    await expect(sideRow(page, "Upload images")).toHaveCount(1);
    await expect(sideRow(page, "Sticky header")).toHaveCount(1);
    await sideRow(page, "Fix the table").click();
    await expect(page.getByTestId("thread-title")).toHaveText("Fix the table");
    await expect(page.getByTestId("imported-from")).toHaveText("从 Codex 导入");
    const log = page.getByRole("log");
    await expect(log.locator(".um").first()).toContainText("The table scrolls slowly.");
    await expect(log.locator(".am").first()).toContainText("Virtualized its rows.");
    await snap(page, "session-import-opened");
    const input = page.getByTestId("thread-composer-input");
    await input.fill("Now on mobile.");
    await input.press("Enter");
    await expect(log.locator(".am").nth(1)).toContainText("done: Now on mobile.", { timeout: 30_000 });

    // Gemini's, as the agent replays it, going on in the agent's session.
    await sideRow(page, "Sticky header").click();
    await expect(page.getByTestId("thread-title")).toHaveText("Sticky header");
    await expect(page.getByTestId("imported-from")).toHaveText(/从 Gemini.* 导入/);
    await expect(log.locator(".um").first()).toContainText("Make the header sticky.");
    await expect(log.locator(".am").first()).toContainText("replayed Make the header sticky.");
    await input.fill("say Footer done.");
    await input.press("Enter");
    await expect(log.locator(".am").nth(1)).toContainText("Footer done.", { timeout: 30_000 });
  } finally {
    await app.close();
  }
});

test("dismissed, the reminder points to Settings, where one session is imported and opened, and new ones can be imported on their own", async () => {
  test.setTimeout(120_000);
  const { app, page } = await launch();
  try {
    // Only Codex has some left: its own card, as one agent's.
    const card = page.getByTestId("import-reminder");
    await expect(card.locator("em")).toHaveText("1", { timeout: 30_000 });
    await expect(card).toContainText("导入 Codex 会话");
    await expect(card).toContainText("Fix the login page");

    // Settings' providers say it quietly, on Codex's row.
    const [list] = await Promise.all([app.waitForEvent("window"), page.evaluate(() => window.hermesh?.openSettings("env/this/providers"))]);
    await list.waitForLoadState();
    await expect(list.getByTestId("provider-importable-codex")).toHaveText("1 个会话可导入", { timeout: 30_000 });
    await expect(list.getByTestId("provider-importable-gemini")).toHaveCount(0);
    await snap(list, "session-import-providers");
    await list.close();

    await card.hover();
    await card.getByTestId("import-reminder-dismiss").click();
    await expect(codexCard(page)).toHaveCount(0);
    const toast = page.getByRole("status").filter({ hasText: "之后可以在 设置 › Agent 提供方 › Codex 里导入" });
    const [settings] = await Promise.all([app.waitForEvent("window"), toast.getByRole("button", { name: "去看看" }).click()]);
    await settings.waitForLoadState();

    // The passive entry: what is left and what came in, in plain words.
    const section = settings.getByTestId("session-import-settings");
    await expect(section).toContainText("会话导入", { timeout: 30_000 });
    await expect(section).toContainText("最近 30 天有 1 个会话可以导入，在 1 个文件夹里；已导入 2 个。");
    const auto = section.getByRole("switch", { name: "自动导入新会话" });
    await expect(auto).toHaveAttribute("aria-checked", "false");
    await auto.click();
    await expect(auto).toHaveAttribute("aria-checked", "true");
    await snap(settings, "session-import-settings");

    // One session alone: imported at once and opened in the main window.
    await section.getByTestId("session-import-open").click();
    const sheet = settings.getByTestId("import-sessions-sheet");
    await sheet.getByTestId("import-session-thr_login").click();
    await expect(sheet.getByTestId("import-sessions-go")).toHaveText("导入 1 个会话");
    await sheet.getByTestId("import-sessions-go").click();
    await expect(page.getByTestId("thread-title")).toHaveText("Fix the login page", { timeout: 30_000 });
    const log = page.getByRole("log");
    await expect(log.locator(".um").first()).toContainText("The login page is blank.");
    await expect(log.locator(".am").nth(1)).toContainText("Added login_test.go; it passes.");
    await expect(page.locator(".insp").filter({ hasText: "从 Codex 导入" }).first()).toBeVisible();

    // The switch is the machine's: it stays on.
    await settings.close();
    const [again] = await Promise.all([app.waitForEvent("window"), page.evaluate(() => window.hermesh?.openSettings("env/this/providers/codex"))]);
    await again.waitForLoadState();
    await expect(again.getByTestId("session-import-settings").getByRole("switch", { name: "自动导入新会话" })).toHaveAttribute("aria-checked", "true", { timeout: 30_000 });
    await expect(again.getByTestId("session-import-settings")).toContainText("最近 30 天没有可导入的会话；已导入 3 个。");
  } finally {
    await app.close();
  }
});

test("the project menu has one entry, for every agent; an imported session says so and opens; nothing is left to remind of", async () => {
  test.setTimeout(60_000);
  const { app, page } = await launch();
  try {
    await page.getByTestId("nav-new-thread").click();
    const projectMenu = page.getByRole("button", { name: "项目" });
    await pickFrom(projectMenu, page.getByTestId("project-item-demo"));
    await pickFrom(projectMenu, page.getByTestId("project-import"));
    const sheet = page.getByTestId("import-sessions-sheet");
    await expect(sheet.getByRole("heading")).toHaveText("导入会话");
    await expect(sheet.locator(".im-chip")).toContainText("demo");
    await expect(tab(page, "codex")).toBeVisible();
    await expect(tab(page, "gemini")).toBeVisible();
    await snap(page, "session-import-project-sheet");
    const row = sheet.getByTestId("import-session-thr_login");
    await expect(row).toContainText("已导入", { timeout: 30_000 });
    await row.click();
    await expect(page.getByTestId("thread-title")).toHaveText("Fix the login page");
    await expect(sideRow(page, "Fix the login page")).toHaveCount(1);
    await expect(page.getByTestId("import-reminder")).toHaveCount(0);
  } finally {
    await app.close();
  }
});
