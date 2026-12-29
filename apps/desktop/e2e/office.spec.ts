import { expect, test } from "@playwright/test";
import fs from "node:fs";
import path from "node:path";
import { dragFiles, launch, sessionList } from "./app";

test("Office attachments reopen the session working file after reloading the desktop app", async () => {
  const { app, page } = await launch();
  try {
    await (await sessionList(page)).getByText("写 hello", { exact: true }).click();
    const composer = page.getByTestId("thread-composer-input");
    await expect(composer).toBeVisible();
    const base64 = fs.readFileSync(path.resolve("../../her/crates/her-word/tests/fixtures/report.docx")).toString("base64");
    const file = { name: "paper.docx", type: "application/vnd.openxmlformats-officedocument.wordprocessingml.document", base64 };
    await (await dragFiles(page, [file])).drop();
    await expect(page.locator(".cmp")).toContainText(file.name);
    await composer.fill("say attached");
    await composer.press("Enter");
    const attachment = page.getByRole("log", { name: "对话" }).getByRole("button", { name: /paper.docx/ });
    await attachment.click();
    const panel = page.getByTestId("side-panel");
    const surface = panel.locator(".paged-editor__page").first();
    await expect(surface).toBeVisible({ timeout: 30000 });
    await surface.click({ position: { x: 120, y: 160 } });
    await page.keyboard.type("UserRevision");
    await expect(panel).toContainText("UserRevision");
    await expect(panel.getByText("已保存到文件")).toBeVisible();
    await page.reload();
    await (await sessionList(page)).getByText("写 hello", { exact: true }).click();
    await attachment.click();
    await expect(panel).toContainText("UserRevision", { timeout: 30000 });
  } finally {
    await app.close();
  }
});
