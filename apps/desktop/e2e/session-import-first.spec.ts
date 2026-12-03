import { expect, test } from "@playwright/test";
import { fixture, launch, snap } from "./app";

// The first run's offer to import (docs/session-import.md §2.1), on a computer nobody has set up
// (TestDesktopFirstRunImport): Codex and Gemini CLI each keep conversations, so one card for both
// (Antigravity keeps the same, but is not signed in here, so not offered); its sheet groups their folders, those of work ticked; they are imported
// one agent after another while the owner goes on, and are in the sidebar after.

test.describe.configure({ timeout: 180_000 });

test("one card for every agent's sessions; imported agent after agent, they wait in the sidebar", async () => {
  const { app, page } = await launch(fixture.fresh[0].socket, { start: true });
  try {
    await page.getByRole("button", { name: "开始设置" }).click();
    await expect(page.getByRole("heading", { name: /^已找到 \d+ 个 Agent 提供方$/ })).toBeVisible({ timeout: 30_000 });
    const card = page.getByTestId("fr-import-card");
    // Codex's one of work (its two in a temporary folder aren't counted), and Gemini's.
    await expect(card).toContainText(/^Codex 和 Gemini CLI 里有 2 个最近的会话在 hermesh-e2e-/, { timeout: 30_000 });
    await snap(page, "session-import-first-card");

    await card.getByTestId("fr-import-choose").click();
    const sheet = page.getByTestId("fr-import-sheet");
    await expect(sheet).toHaveAttribute("aria-label", "导入会话");
    await expect(sheet.getByTestId("fr-import-group-antigravity")).toHaveCount(0);
    for (const agent of ["codex", "gemini"]) {
      const group = sheet.getByTestId(`fr-import-group-${agent}`);
      await expect(group.locator('[data-testid^="fr-import-folder-hermesh-e2e-"]')).toHaveAttribute("aria-checked", "true");
    }
    // The temporary folder: offered, not chosen.
    await expect(sheet.getByTestId("fr-import-group-codex").getByTestId("fr-import-folder-web")).toHaveAttribute("aria-checked", "false");
    await expect(sheet.getByTestId("fr-import-go")).toHaveText("导入 2 个会话");
    await snap(page, "session-import-first-sheet");

    await sheet.getByTestId("fr-import-go").click();
    await expect(sheet).toHaveCount(0);
    await expect(card).toContainText("已导入 2 个会话", { timeout: 60_000 });
    await snap(page, "session-import-first-done");

    // On, without an account, into the main window: there they are, and nothing reminds again.
    await page.getByRole("button", { name: "继续" }).click();
    await page.getByRole("button", { name: "暂不登录" }).click();
    await page.getByRole("button", { name: "进入 Hermesh" }).click();
    const rows = page.locator(".side-sessions [role=listitem]");
    await expect(rows.filter({ hasText: "Fix the login page" })).toHaveCount(1, { timeout: 30_000 });
    await expect(rows.filter({ hasText: "Sticky header" })).toHaveCount(1);
    await expect(page.getByTestId("import-reminder")).toHaveCount(0);
  } finally {
    await app.close();
  }
});
