import { expect, test } from "@playwright/test";
import fs from "node:fs";
import { launch } from "./app";

test("opening Agent Providers offers newer releases, never older ones, and updates on request", async () => {
  const { app, page } = await launch();
  try {
    // A new session's page, open all along: it lists what each agent offers before the update.
    const picker = page.getByTestId("model-traits-popover");
    const nativeModels = picker.getByTestId("picker-provider-qoder-cn").locator("[role=menuitemradio]");
    await page.getByTestId("nav-new-thread").click();
    await page.getByRole("button", { name: "模型" }).click({ timeout: 30_000 });
    await expect(nativeModels).toHaveText(["Auto"], { timeout: 30_000 });
    await page.keyboard.press("Escape");
    await expect(picker).toHaveCount(0);

    const [settings] = await Promise.all([
      app.waitForEvent("window"),
      page.evaluate(() => window.hermesh?.openSettings("providers")),
    ]);
    await settings.waitForLoadState();

    const providers = settings.getByRole("main", { name: "Agent 提供方" });
    const list = providers.getByRole("list", { name: "Agent 提供方" });

    // Qoder is installed at 1.1.101 while the latest release is 1.1.100:
    // never advertise a downgrade as an available update.
    const qoderRow = list.getByRole("listitem", { name: "Qoder", exact: true });
    await expect(qoderRow).toContainText("1.1.101", { timeout: 30_000 });
    await expect(qoderRow).not.toContainText("可更新至");

    await qoderRow.click();
    const qoderDetail = settings.getByRole("main", { name: "Qoder", exact: true });
    await expect(qoderDetail).toContainText("当前版本 1.1.101");
    await expect(qoderDetail).toContainText("Hermesh 托管");
    await expect(qoderDetail).toContainText("已是最新");
    await expect(qoderDetail).not.toContainText("可更新至");
    await expect(qoderDetail.getByRole("button", { name: "更新", exact: true })).toHaveCount(0);

    // When Qoder reports 0 available models for the account, explain what to do
    // and offer a direct Recheck action that recovers as soon as models appear.
    const defaultsSection = qoderDetail.locator('section[aria-label="默认模型"]');
    await expect(defaultsSection).toContainText("当前账号下没有可用模型");
    await expect(defaultsSection).toContainText("请在 Qoder 中确认账号套餐与额度，或配置可用模型后重新检测。");
    const readyFile = process.env.HERMESH_E2E_QODER_READY;
    if (readyFile) {
      // Opening the page checks the agents itself: once that check is over, the models come from Recheck, not from it.
      const recheck = defaultsSection.getByRole("button", { name: "重新检测", exact: true });
      await expect(recheck).toBeEnabled({ timeout: 30_000 });
      fs.writeFileSync(readyFile, "ok");
      await recheck.click();
      await expect(defaultsSection.getByRole("group", { name: "模型" })).toContainText("跟随 Qoder（Auto）", { timeout: 30_000 });
    }

    await settings.getByRole("button", { name: "返回Agent 提供方" }).click();

    // OpenCode is installed at 2.4.1 while the latest release is 2.4.2:
    // an older version shows the update, and nothing updates by itself.
    const opencodeRow = list.getByRole("listitem", { name: "OpenCode" });
    await expect(opencodeRow).toContainText("2.4.1", { timeout: 30_000 });
    await expect(opencodeRow).toContainText("可更新至 2.4.2", { timeout: 30_000 });

    await opencodeRow.click();
    const opencodeDetail = settings.getByRole("main", { name: "OpenCode" });
    await expect(opencodeDetail).toContainText("当前版本 2.4.1");
    await expect(opencodeDetail).toContainText("可更新至 2.4.2");
    await expect(opencodeDetail.getByRole("button", { name: "更新", exact: true })).toBeVisible();
    await expect(opencodeDetail.getByRole("switch", { name: "空闲时自动更新" })).toHaveCount(0);
    await settings.getByRole("button", { name: "返回Agent 提供方" }).click();

    // Qoder CN came from its official installer: its own update command updates it.
    const nativeRow = list.getByRole("listitem", { name: "Qoder CN" });
    await expect(nativeRow).toContainText("可更新至 1.2.3");
    await nativeRow.click();
    const nativeDetail = settings.getByRole("main", { name: "Qoder CN" });
    await expect(nativeDetail).toContainText("官方安装器安装");
    await nativeDetail.getByRole("button", { name: "更新", exact: true }).click();
    await expect(nativeDetail).toContainText("当前版本 1.2.3", { timeout: 30_000 });
    await expect(nativeDetail).toContainText("已是最新");

    // The new version's model is there at once, on the page that was open too.
    await page.getByRole("button", { name: "模型" }).click();
    await expect(nativeModels).toHaveText(["Auto", "Qwen3 Coder"], { timeout: 5_000 });
  } finally {
    await app.close();
  }
});
