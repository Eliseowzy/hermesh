import { expect, test, type Locator, type Page } from "@playwright/test";
import fs from "node:fs";
import os from "node:os";
import path from "node:path";
import { fixture, launch, thisComputer } from "./app";

type ListedSession = { sessionId: string; agent: string; title: string };

const listedSessions = (page: Page) =>
  page.evaluate(async () => {
    const r = await fetch("app://hermesh/api/hermesh.local.v1.LocalService/ListSessions", {
      method: "POST",
      headers: { "content-type": "application/json" },
      body: JSON.stringify({ limit: 50 }),
    });
    return ((await r.json()).sessions ?? []) as ListedSession[];
  });

test("Settings › Agent 提供方: environments with Her ready offer 让 Her 安装, track session state, and jump to that conversation", async () => {
  test.setTimeout(300_000);
  const profile = fs.mkdtempSync(path.join(os.tmpdir(), "hmdesk-her-prov-"));
  const { app, page } = await launch(fixture.socket, { profile });
  try {
    await page.setViewportSize({ width: 1360, height: 840 });

    // 1. Enable Her on this Mac so Her is running and model-ready.
    await page.locator(".side-nav").getByRole("button", { name: /^Her/ }).click();
    const choices = page.getByRole("list", { name: "选择 Her 在哪里运行" });
    await choices.getByRole("listitem").filter({ hasText: thisComputer }).getByRole("button", { name: "开启 Her" }).click({ timeout: 60_000 });
    await expect(page.getByText(/^你好，我是 .+，在 .+ 上为你做事/)).toBeVisible({ timeout: 120_000 });

    // 2. Open Settings -> work-mac (Her is NOT enabled there) -> Agent 提供方:
    // external-doc providers must fall back to "安装说明" with no "让 Her 安装".
    const [settings] = await Promise.all([
      app.waitForEvent("window"),
      page.evaluate(() => window.hermesh?.openSettings("env")),
    ]);
    await settings.waitForLoadState();

    const nav = settings.getByRole("navigation", { name: "设置" });
    await nav.getByRole("button", { name: /^work-mac/ }).click();
    await settings.getByRole("main", { name: "work-mac" }).getByRole("listitem", { name: "Agent 提供方" }).click();
    const workProviders = settings.getByRole("main", { name: "Agent 提供方" });
    const fold = (p: Locator) => p.getByRole("button", { name: /^未安装（\d+）$/ });
    await expect(fold(workProviders)).toBeVisible({ timeout: 30_000 });
    if ((await fold(workProviders).getAttribute("aria-expanded")) === "false") await fold(workProviders).click();
    const workMissing = workProviders.getByRole("list", { name: "未安装" });
    await expect(workMissing).toBeVisible({ timeout: 30_000 });
    await expect(workMissing.getByRole("button", { name: "让 Her 安装" })).toHaveCount(0);
    await expect(workMissing.getByRole("button", { name: "安装说明" }).first()).toBeVisible();

    // 3. Switch to this Mac (Her IS enabled and model-ready) -> Agent 提供方.
    await nav.getByRole("button", { name: "Agent 提供方" }).click();
    const localProviders = settings.getByRole("main", { name: "Agent 提供方" });
    await expect(fold(localProviders)).toBeVisible({ timeout: 30_000 });
    if ((await fold(localProviders).getAttribute("aria-expanded")) === "false") await fold(localProviders).click();
    const localMissing = localProviders.getByRole("list", { name: "未安装" });
    await expect(localMissing).toBeVisible({ timeout: 30_000 });

    // Pick an external-doc provider currently in 未安装 that exposes "让 Her 安装".
    const targetRow = localMissing.getByRole("listitem").filter({ has: settings.getByRole("button", { name: "让 Her 安装" }) }).first();
    await expect(targetRow).toBeVisible({ timeout: 30_000 });
    const askHerBtn = targetRow.getByRole("button", { name: "让 Her 安装" });
    const providerName = (await targetRow.getAttribute("aria-label")) ?? "";
    expect(providerName).not.toBe("");
    await expect(targetRow.getByRole("button", { name: "安装说明" })).toBeVisible();

    const beforeIds = new Set((await listedSessions(page)).map((s) => s.sessionId));

    // 4. Click "让 Her 安装" -> creates a linked Her conversation without closing Settings.
    await askHerBtn.click();

    let created: ListedSession | undefined;
    await expect
      .poll(async () => {
        const all = await listedSessions(page);
        created = all.find((s) => !beforeIds.has(s.sessionId) && s.agent === "her");
        return created?.sessionId ?? "";
      }, { timeout: 30_000 })
      .not.toBe("");

    // The Settings row now shows a quick-jump button ("查看对话" or "去对话确认") to that linked session.
    const jumpBtn = targetRow.getByRole("button", { name: /^(查看对话|去对话确认)$/ });
    await expect(jumpBtn).toBeVisible({ timeout: 15_000 });

    // 5. Clicking the quick-jump button opens that exact Her conversation in the main window.
    await jumpBtn.click();
    await expect(page.locator(".bub-t", { hasText: new RegExp(`安装 ${providerName}`) })).toBeVisible({ timeout: 30_000 });
    // Settings stays open so the user can return or monitor progress.
    expect(settings.isClosed()).toBe(false);
  } finally {
    await app.close();
  }
});
