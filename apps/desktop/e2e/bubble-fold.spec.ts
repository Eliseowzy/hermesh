import { expect, test, type ElectronApplication, type Page } from "@playwright/test";
import fs from "node:fs";
import os from "node:os";
import path from "node:path";
import { TurnItemKind } from "@hermesh/proto/session";
import { startDaemon, type Daemon } from "../perf/daemon";
import { ids, titles } from "../perf/world";
import { launch, sessionList } from "./app";

test.describe.configure({ mode: "serial" });

let daemon: Daemon;
let app: ElectronApplication;
let page: Page;

const SHORT_MSG = ["短消息第 1 行", "短消息第 2 行", "短消息第 3 行", "短消息第 4 行"].join("\n");
const LONG_MULTILINE = Array.from({ length: 14 }, (_, i) => `长用户消息第 ${i + 1} 行：验证超过六行时自动折叠并支持展开收起。`).join("\n");
const LONG_WRAPPED =
  "无换行超长段落测试：" +
  Array.from({ length: 16 }, (_, i) => `第${i + 1}段内容用于确保单段长文本在气泡最大宽度下自动换行超过六行后也能触发折叠与展开按钮`).join("，") +
  "。";

test.beforeAll(async () => {
  daemon = await startDaemon(path.join(fs.mkdtempSync(path.join(os.tmpdir(), "hmfold-")), "d.sock"));
  const proj = daemon.world.projections.get(ids.bigIdle)!;
  const userItems = proj.items.filter((it) => it.kind === TurnItemKind.USER_MESSAGE);
  // Put our 3 test prompts on the last 3 turns so they sit right at the bottom when opened.
  userItems[userItems.length - 3]!.text = SHORT_MSG;
  userItems[userItems.length - 2]!.text = LONG_WRAPPED;
  userItems[userItems.length - 1]!.text = LONG_MULTILINE;

  ({ app, page } = await launch(daemon.socket));
  await page.setViewportSize({ width: 1280, height: 860 });
});

test.afterAll(async () => {
  await app?.close();
  await daemon?.close();
});

test("long user bubbles auto-collapse after 6 lines, toggle expand/collapse, and copy full text", async () => {
  await sessionList(page);
  await page.locator(".srow", { has: page.locator(".stitle", { hasText: titles.bigIdle }) }).first().click();
  await expect(page.locator(".ctitle h2")).toHaveText(titles.bigIdle);

  // 1. Long multi-line bubble starts collapsed with gradient mask and Expand button.
  const longBubble = page.locator(".um").filter({ hasText: "长用户消息第 1 行" }).first();
  await expect(longBubble).toBeVisible();
  const longText = longBubble.locator(".bub-t");
  const longToggle = longBubble.getByTestId("bubble-fold-toggle");
  await expect(longToggle).toBeVisible();
  await expect(longToggle).toHaveAttribute("aria-expanded", "false");
  await expect(longText).toHaveClass(/\bclamped\b/);

  const mask = await longText.evaluate((el) => getComputedStyle(el).maskImage || getComputedStyle(el).webkitMaskImage);
  expect(mask).toContain("linear-gradient");

  const collapsedHeight = (await longText.boundingBox())!.height;
  expect(collapsedHeight).toBeLessThan(180);

  // 2. Copying while collapsed still copies the complete 14-line message.
  await longBubble.hover();
  const copyBtn = longBubble.getByRole("button", { name: /^(拷贝|Copy)$/ });
  await copyBtn.click();
  await expect.poll(() => app.evaluate(({ clipboard }) => clipboard.readText())).toBe(LONG_MULTILINE);

  // 3. Clicking Expand reveals the full height and removes clamping/mask.
  await longToggle.click();
  await expect(longToggle).toHaveAttribute("aria-expanded", "true");
  await expect(longText).not.toHaveClass(/\bclamped\b/);
  const expandedHeight = (await longText.boundingBox())!.height;
  expect(expandedHeight).toBeGreaterThan(collapsedHeight * 1.8);

  // 4. Clicking Collapse folds it back to the capped height.
  await longToggle.click();
  await expect(longToggle).toHaveAttribute("aria-expanded", "false");
  await expect(longText).toHaveClass(/\bclamped\b/);
  const refoldedHeight = (await longText.boundingBox())!.height;
  expect(Math.abs(refoldedHeight - collapsedHeight)).toBeLessThanOrEqual(2);

  // 5. Long wrapped single-paragraph message (no newlines) also auto-collapses and expands.
  const wrappedBubble = page.locator(".um").filter({ hasText: "无换行超长段落测试" }).first();
  await wrappedBubble.scrollIntoViewIfNeeded();
  await expect(wrappedBubble).toBeVisible();
  const wrappedToggle = wrappedBubble.getByTestId("bubble-fold-toggle");
  await expect(wrappedToggle).toBeVisible();
  await expect(wrappedToggle).toHaveAttribute("aria-expanded", "false");
  await wrappedToggle.click();
  await expect(wrappedToggle).toHaveAttribute("aria-expanded", "true");

  // 6. Short 4-line user bubble does NOT collapse and renders no fold button.
  const shortBubble = page.locator(".um").filter({ hasText: "短消息第 1 行" }).first();
  await shortBubble.scrollIntoViewIfNeeded();
  await expect(shortBubble).toBeVisible();
  await expect(shortBubble.getByTestId("bubble-fold-toggle")).toHaveCount(0);
  await expect(shortBubble.locator(".bub-t")).not.toHaveClass(/\bclamped\b/);
});
