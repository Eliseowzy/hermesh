import { expect, test } from "@playwright/test";
import { dragFiles, launch, sessionList } from "./app";
import { pdf } from "./pdf";

test("a session PDF attachment supports cross-page quotes and return to the source", async () => {
  const { app, page } = await launch();
  try {
    await (await sessionList(page)).getByText("写 hello", { exact: true }).click();
    const composer = page.getByTestId("thread-composer-input");
    await expect(composer).toBeVisible();
    const file = { name: "review.pdf", type: "application/pdf", base64: pdf(["First statement", "Second statement"]).toString("base64") };
    await (await dragFiles(page, [file])).drop();
    await expect(page.locator(".cmp")).toContainText(file.name);
    await composer.fill("say attached");
    await composer.press("Enter");
    const log = page.getByRole("log", { name: "对话" });
    await log.getByRole("button", { name: /review.pdf/ }).click();
    const panel = page.getByTestId("side-panel");
    const layers = panel.locator(".textLayer");
    await expect(layers.nth(1)).toContainText("Second statement");
    await layers.evaluateAll(els => {
      const range = document.createRange();
      range.setStartBefore(els[0]!.querySelector("span")!);
      range.setEndAfter(els[1]!.querySelector("span")!);
      window.getSelection()!.removeAllRanges();
      window.getSelection()!.addRange(range);
      els[1]!.dispatchEvent(new MouseEvent("mouseup", { bubbles: true }));
    });
    const note = panel.locator(".pdf-note textarea");
    await note.fill("Explain both");
    await note.press("Enter");
    await expect(page.locator(".pdf-card")).toContainText("第 1–2 页");
    await panel.getByTestId("toolbar-panel-btn").click();
    await composer.fill("say quoted");
    await composer.press("Enter");
    const card = log.locator(".pdf-card");
    await expect(card).toContainText("Explain both");
    await card.locator("button").first().click();
    await expect(page.locator(".pdf-detail")).toContainText("Second statement");
    await page.locator(".pdf-detail .link").click();
    await expect(panel).toBeVisible();
    await expect(panel.locator(".pdf-flash")).toHaveCount(2);
  } finally {
    await app.close();
  }
});
