import { expect, test } from "@playwright/test";
import fs from "node:fs";
import { launch, thisComputer } from "./app";

test("managed providers hide upgrade actions when installed version is newer than recipe target", async () => {
  const { app, page } = await launch();
  try {
    const [settings] = await Promise.all([
      app.waitForEvent("window"),
      page.evaluate(() => window.hermesh?.openSettings("env")),
    ]);
    await settings.waitForLoadState();
    const panel = settings.getByRole("main", { name: thisComputer });
    await panel.getByRole("list", { name: "owner-mac" }).getByRole("listitem", { name: "Agent 提供方" }).click();

    const providers = settings.getByRole("main", { name: "Agent 提供方" });
    const list = providers.getByRole("list", { name: "Agent 提供方" });

    // Qoder is installed at 1.1.101 while the approved recipe target is 1.1.100:
    // never advertise a downgrade as an available update.
    const qoderRow = list.getByRole("listitem", { name: "Qoder" });
    await expect(qoderRow).toContainText("1.1.101", { timeout: 30_000 });
    await expect(qoderRow).not.toContainText("可更新至");

    await qoderRow.click();
    const qoderDetail = settings.getByRole("main", { name: "Qoder" });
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

    // OpenCode is installed at 2.4.1 while the approved recipe target is 2.4.2:
    // genuine semver upgrades on the same release line still show the update action.
    const opencodeRow = list.getByRole("listitem", { name: "OpenCode" });
    await expect(opencodeRow).toContainText("2.4.1", { timeout: 30_000 });
    await expect(opencodeRow).toContainText("可更新至 2.4.2");

    await opencodeRow.click();
    const opencodeDetail = settings.getByRole("main", { name: "OpenCode" });
    await expect(opencodeDetail).toContainText("当前版本 2.4.1");
    await expect(opencodeDetail).toContainText("可更新至 2.4.2");
    await expect(opencodeDetail.getByRole("button", { name: "更新", exact: true })).toBeVisible();
  } finally {
    await app.close();
  }
});
