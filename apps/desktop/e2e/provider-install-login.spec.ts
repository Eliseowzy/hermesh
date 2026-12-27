import { expect, test, type Page } from "@playwright/test";
import fs from "node:fs";
import { launch } from "./app";

test("fresh CLI install, Terminal login, and returning focus immediately surface auth state and models", async () => {
  const authFile = process.env.HERMESH_E2E_QODER_AUTH;
  const modelsFile = process.env.HERMESH_E2E_QODER_MODELS;
  test.skip(!authFile || !modelsFile, "requires TestDesktopProviderInstallAndLogin fixture");

  const { app, page } = await launch();
  try {
    // Capture Terminal sign-in launches in-memory so the test never opens macOS Terminal.app.
    await app.evaluate(({ ipcMain }) => {
      (globalThis as { ranInTerminal?: string[] }).ranInTerminal = [];
      ipcMain.removeAllListeners("run-in-terminal");
      ipcMain.on("run-in-terminal", (_e, cmd: string) => {
        (globalThis as { ranInTerminal?: string[] }).ranInTerminal!.push(cmd);
      });
    });

    const setWindowFocused = async (target: Page, focused: boolean) => {
      await (await app.browserWindow(target)).evaluate((win, on) => {
        win.isFocused = () => on;
        win.webContents.send("window-focus", on);
      }, focused);
    };

    // 1. Warm SessionPage's listProviders state and catalog.Service's 5-minute cache
    // while qodercli is NOT installed yet: with no agent provider and no Her, New Session
    // asks to connect one instead of showing a composer.
    await page.getByTestId("nav-new-thread").click();
    await expect(page.getByTestId("launch-both-empty")).toBeVisible({ timeout: 30_000 });
    await expect(page.getByTestId("thread-composer-input")).toHaveCount(0);
    const picker = page.getByTestId("model-traits-popover");

    // 2. Open Settings -> Agent 提供方 and install Qoder via Hermesh's managed installer.
    const [settings] = await Promise.all([
      app.waitForEvent("window"),
      page.evaluate(() => window.hermesh?.openSettings("providers")),
    ]);
    await settings.waitForLoadState();

    const providers = settings.getByRole("main", { name: "Agent 提供方" });
    const installedOrTroubled = providers.getByRole("list", { name: "Agent 提供方" });
    const missingQoder = providers.getByRole("list", { name: "未安装" }).getByRole("listitem", { name: "Qoder", exact: true });
    const troubledQoder = installedOrTroubled.getByRole("listitem", { name: "Qoder", exact: true });

    // Depending on whether /Applications/Qoder.app exists on the host Mac, Qoder starts
    // either in "未安装" ("安装…") or as APP_WITHOUT_CLI ("安装命令行工具…").
    const fold = providers.getByRole("button", { name: /^未安装（\d+）$/ });
    await expect(fold).toBeVisible({ timeout: 30_000 });
    if ((await fold.getAttribute("aria-expanded")) === "false") await fold.click();
    await expect(missingQoder.or(troubledQoder)).toBeVisible({ timeout: 30_000 });
    if (await missingQoder.isVisible()) {
      await missingQoder.getByRole("button", { name: "安装…" }).click();
      const dialog = settings.getByRole("dialog");
      await expect(dialog).toContainText("@qoder-ai/qodercli@1.1.100");
      await dialog.getByRole("button", { name: "安装", exact: true }).click();
      await expect(installedOrTroubled.getByRole("listitem", { name: "Qoder", exact: true })).toContainText("还没登录", { timeout: 30_000 });
      await installedOrTroubled.getByRole("listitem", { name: "Qoder", exact: true }).click();
    } else {
      await troubledQoder.click();
      const detail = settings.getByRole("main", { name: "Qoder", exact: true });
      await detail.getByRole("button", { name: "安装命令行工具…" }).click();
      const dialog = settings.getByRole("dialog");
      await expect(dialog).toContainText("@qoder-ai/qodercli@1.1.100");
      await dialog.getByRole("button", { name: "安装", exact: true }).click();
    }

    const qoderDetail = settings.getByRole("main", { name: "Qoder", exact: true });
    await expect(qoderDetail).toContainText("1.1.100", { timeout: 30_000 });
    await expect(qoderDetail).toContainText("还没登录");

    // Immediately after install (before sign-in), Main Window's New Session must reflect the
    // invalidated catalog and ask to sign in to Qoder (not stale uninstalled, and not falsely
    // authenticated by acp --version); its composer stays, and in the model picker's place a
    // chip says Qoder is signed out (no models to pick until it is signed in, e37880a9).
    await expect(page.getByTestId("agent-signedout-ask")).toContainText("登录 Qoder 后即可开始", { timeout: 15_000 });
    await expect(page.getByTestId("launch-model-signin-chip")).toHaveText("Qoder · 未登录");
    await expect(page.getByRole("button", { name: "模型" })).toHaveCount(0);

    // 3. Click "在终端运行" to launch Terminal sign-in, then close the Settings window completely.
    // Pending login tracking must survive closing Settings so MainWindow detects sign-in automatically.
    await qoderDetail.getByRole("button", { name: "在终端运行" }).click();
    await expect(qoderDetail).toContainText("等你在终端里登录…");
    expect(await app.evaluate(() => (globalThis as { ranInTerminal?: string[] }).ranInTerminal)).toEqual(["qoderLogin"]);
    await settings.close();

    // User finishes authentication in Terminal (initially 0 models available).
    fs.writeFileSync(authFile!, "ok");
    await expect
      .poll(() => page.evaluate(() => localStorage.getItem("hermesh.pendingLogins")), { timeout: 15_000 })
      .toBeNull();

    // Verify Main Window immediately reflects authenticated status (no "未登录" badge).
    await page.getByRole("button", { name: "模型" }).click();
    await expect(picker.getByTestId("picker-provider-qoder")).toBeVisible();
    await expect(picker.getByTestId("picker-provider-qoder")).not.toContainText("未登录");
    await page.keyboard.press("Escape");
    await expect(picker).toHaveCount(0);

    // 4. Now pendingLogins is cleared (no 3s polling running). Models become available externally
    // (e.g. account quota/plan finishes provisioning in browser) and the user switches back to Hermesh.
    await setWindowFocused(page, false);
    await page.waitForTimeout(1600); // past FOCUS_COOLDOWN_MS
    fs.writeFileSync(modelsFile!, "ok");
    await setWindowFocused(page, true);

    // Without clicking any Recheck button, returning focus to Hermesh discovers Qoder's models,
    // invalidates the catalog cache, upgrades New Session's placeholder selection to "Auto",
    // and offers both "Auto" and "Qwen3 Coder" in the model picker.
    await expect(page.getByTestId("model-picker-trigger")).toHaveText("Auto", { timeout: 15_000 });
    await page.getByRole("button", { name: "模型" }).click();
    await expect(picker.getByTestId("picker-provider-qoder").locator("[role=menuitemradio]")).toHaveText(["Auto", "Qwen3 Coder"]);
    await picker.getByTestId("picker-model-qwen3-coder").click();
    await expect(page.getByTestId("model-picker-trigger")).toHaveText("Qwen3 Coder");

    // Reopening Settings -> Qoder confirms signed-in state and discovered default model there too.
    const [settingsAfter] = await Promise.all([
      app.waitForEvent("window"),
      page.evaluate(() => window.hermesh?.openSettings("env/this/providers/qoder")),
    ]);
    await settingsAfter.waitForLoadState();
    const qoderAfter = settingsAfter.getByRole("main", { name: "Qoder", exact: true });
    await expect(qoderAfter).toContainText("已登录");
    await expect(qoderAfter.locator('section[aria-label="默认模型"]').getByRole("group", { name: "模型" })).toContainText("跟随 Qoder（Auto）");
  } finally {
    await app.close();
  }
});
