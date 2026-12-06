import { expect, test, type ElectronApplication, type Page } from "@playwright/test";
import fs from "node:fs";
import path from "node:path";
import { answerMenu, fixture, launch, onWindows, sessionList, snap } from "./app";

// A coding session's files (docs/session-files.md): the files a reply links are tags, each opening a
// tab of the side panel; a page runs there, offline, reading its own folder from the session's machine
// (another Mac here); code opens at the line the reply named, the tree beside it when asked for; a
// reply's file is as its turn left it, and the current one is a click away; what was read once opens
// with the machine gone.

async function open(page: Page, title: string) {
  await (await sessionList(page)).getByText(title, { exact: true }).click();
  await expect(page.getByRole("heading", { name: title })).toBeVisible();
}

/** The page shown in the side panel: its own web contents, apart from the app's. */
async function inPage<T>(app: ElectronApplication, script: string): Promise<T | null> {
  return app.evaluate(async ({ webContents }, js) => {
    const wc = webContents.getAllWebContents().find((w) => w.getURL().startsWith("hermesh-file:") && !w.isLoading());
    return wc ? wc.executeJavaScript(js).catch(() => null) : null;
  }, script) as Promise<T | null>;
}

async function pageShot(app: ElectronApplication, name: string) {
  const dir = process.env.HERMESH_SCREENS;
  if (!dir) return;
  fs.mkdirSync(dir, { recursive: true });
  const png = await app.evaluate(async ({ webContents }) => {
    const wc = webContents.getAllWebContents().find((w) => w.getURL().startsWith("hermesh-file:"));
    return wc ? (await wc.capturePage()).toPNG().toString("base64") : "";
  });
  if (png) fs.writeFileSync(path.join(dir, `${name}.png`), Buffer.from(png, "base64"));
}

/** The page's own view over the window: its width, and whether it shows. */
function pageView(app: ElectronApplication) {
  return app.evaluate(({ BrowserWindow, WebContentsView }) => {
    for (const w of BrowserWindow.getAllWindows())
      for (const v of w.contentView.children) if (v instanceof WebContentsView && v.webContents.getURL().startsWith("hermesh-file:")) return { width: v.getBounds().width, visible: v.getVisible() };
    return null;
  });
}

test("a reply's files are tags opening side panel tabs; a page runs there offline; code at its line, the tree in its own tab or beside it; a turn's file and the current one", async () => {
  test.skip(onWindows, "it stops the other machine by its process group");
  // A Mac runner takes half a minute to the end, where each step after files-mac goes may take 30s.
  test.setTimeout(120_000);
  const { app, page } = await launch();
  await open(page, "文件预览");
  const log = page.getByRole("log", { name: "对话" });
  const reply = log.locator(".am").filter({ hasText: "原型：" });
  const demo = reply.locator('[data-testid=file-tag][data-path="docs/demo.html"]');
  await expect(demo).toBeVisible();
  await expect(demo).toHaveText("demo.html");
  // Inline code that is a file is a tag too, with its line; a link to nothing is grey, one outside the folder too.
  const lines = reply.locator('[data-testid=file-tag][data-path="src/lines.txt"]');
  await expect(lines).toHaveText("src/lines.txt:30");
  await expect(reply.locator('[data-testid=file-tag][data-path="gone.md"]')).toHaveClass(/\bgone\b/);
  await expect(reply.locator('[data-testid=file-tag][data-path="/etc/hosts"]')).toHaveClass(/\bgone\b/);
  await expect(reply.locator('[data-testid=file-tag][data-path="/etc/hosts"]')).toHaveAttribute("title", /会话的文件夹之外/);
  await snap(page, "files-tags");

  // Before opening, the panel toggle sits at the conversation toolbar's right end.
  const closedPanelBtn = page.locator(".ctool").getByTestId("toolbar-panel-btn");
  await expect(closedPanelBtn).toHaveAttribute("aria-pressed", "false");
  const closedBtnBox = (await closedPanelBtn.boundingBox())!;

  // The page, as turn 1 left it, in a tab of its own: it runs (its script beside it read too), and cannot reach the network.
  await demo.click();
  const panel = page.getByTestId("side-panel");
  await expect(panel).toBeVisible();
  const tabs = panel.getByRole("tab");
  await expect(tabs).toHaveCount(1);
  await expect(panel.locator(".sfp-tab.on")).toHaveAttribute("data-kind", "page");
  await expect(panel.locator(".sfp-addr")).toHaveText("docs/demo.html");
  await expect(panel.getByTestId("panel-page")).toBeVisible();
  await expect.poll(() => inPage<string>(app, "document.getElementById('t')?.textContent ?? ''"), { timeout: 20_000 }).toBe("第一版");
  await expect.poll(() => inPage<string>(app, "document.title")).toBe("demo.js 读到了");
  // Page tabs prefer the running HTML document's <title>, keeping the path in the address bar.
  await expect(panel.locator(".sfp-tab.on")).toHaveText("demo.js 读到了");
  await inPage(app, "document.getElementById('b').click()");
  await expect.poll(() => inPage<string>(app, "document.getElementById('t').textContent")).toBe("点过了");
  expect(await inPage<string>(app, "fetch('https://example.com/').then(() => 'reached', () => 'blocked')")).toBe("blocked");
  expect(await inPage<string>(app, "fetch('demo.js').then((r) => r.ok ? 'read' : 'refused', () => 'blocked')")).toBe("read");
  expect(await inPage<string>(app, "fetch('../README.md').then((r) => r.ok ? 'read' : 'refused', () => 'blocked')")).not.toBe("read");
  // While open, the panel toggle moves to the far right of the side panel's strip (same x as before, to the right of ⤢); the info card stays disabled.
  await expect(page.locator(".ctool").getByTestId("toolbar-panel-btn")).toHaveCount(0);
  const openPanelBtn = panel.getByTestId("toolbar-panel-btn");
  await expect(openPanelBtn).toHaveAttribute("aria-pressed", "true");
  const openBtnBox = (await openPanelBtn.boundingBox())!;
  const maxBtnBox = (await panel.getByRole("button", { name: "放大" }).boundingBox())!;
  expect(openBtnBox.x).toBeGreaterThan(maxBtnBox.x);
  expect(Math.abs(openBtnBox.x - closedBtnBox.x)).toBeLessThanOrEqual(1);
  await expect(page.getByTestId("toolbar-info-btn")).toBeDisabled();
  // It is a turn's file, changed since: the bar says so, and shows the current one.
  const bar = panel.getByTestId("file-version");
  await expect(bar).toContainText("这是第 1 轮结束时的版本，之后改过");
  await snap(page, "files-page-turn");
  await pageShot(app, "files-page-turn-content");
  // A page tab has no source button and no tree; it can take the window, the page with it.
  await expect(panel.getByRole("button", { name: "源码" })).toHaveCount(0);
  await expect(panel.getByRole("button", { name: "显示或隐藏目录树" })).toHaveCount(0);
  await expect(panel.getByRole("button", { name: "在浏览器中打开" })).toBeVisible();
  const before = (await pageView(app))?.width ?? 0;
  const windowWidth = await page.evaluate(() => window.innerWidth);
  await panel.getByRole("button", { name: "放大" }).click();
  await expect(page.locator(".dmain")).toBeHidden();
  await expect.poll(async () => (await pageView(app))?.width ?? 0).toBeGreaterThan(Math.max(before, windowWidth - 400));
  await snap(page, "files-panel-max");
  // Even while maximized, the collapse button stays at the far right and closes the panel directly.
  await expect(openPanelBtn).toBeVisible();
  const maxedBtnBox = (await openPanelBtn.boundingBox())!;
  expect(Math.abs(maxedBtnBox.x - closedBtnBox.x)).toBeLessThanOrEqual(1);
  await openPanelBtn.click();
  await expect(panel).toBeHidden();
  await expect(page.locator(".dmain")).toBeVisible();
  await closedPanelBtn.click();
  await expect(panel).toBeVisible();
  await panel.getByRole("button", { name: "放大" }).click();
  await expect(page.locator(".dmain")).toBeHidden();
  await panel.getByRole("button", { name: "还原" }).click();
  await expect(page.locator(".dmain")).toBeVisible();
  await expect.poll(async () => (await pageView(app))?.width ?? 0).toBeLessThan(windowWidth - 400);
  await bar.getByRole("button", { name: "查看当前版本" }).click();
  await expect.poll(() => inPage<string>(app, "document.getElementById('t')?.textContent ?? ''"), { timeout: 20_000 }).toBe("第二版");
  // Without a <title>, a page tab falls back to its filename without the .html extension.
  await expect(panel.locator(".sfp-tab.on")).toHaveText("demo");
  await expect(panel.locator(".sfp-addr")).toHaveText("docs/demo.html");
  await expect(bar).toContainText("这是当前版本");

  // Code, and anything a reply names a line of, opens in a tab of its own at that line; the tree is hidden at first.
  await lines.click();
  await expect(tabs).toHaveCount(2);
  await expect(panel.locator(".sfp-tab.on")).toHaveText("lines.txt");
  await expect(panel.locator(".sfp-tab.on")).toHaveAttribute("data-kind", "files");
  await expect(panel.locator(".sfp-path")).toHaveText("src/lines.txt");
  const code = panel.getByTestId("file-code");
  await expect(code.locator(".cm-target")).toHaveText("line 30");
  await expect(code.locator(".cm-target")).toBeInViewport();
  await expect.poll(() => app.evaluate(({ webContents }) => webContents.getAllWebContents().some((w) => w.getURL().startsWith("hermesh-file:")))).toBe(false);
  const tree = panel.getByTestId("file-tree");
  await expect(tree).toHaveCount(0);
  // The tree beside it, opened to the file.
  await panel.getByRole("button", { name: "显示或隐藏目录树" }).click();
  await expect(tree.locator('.sft-row.on[data-path="src/lines.txt"]')).toBeVisible();
  await snap(page, "files-panel-code");

  // A file picked in the tree opens in this tab, the tree kept; a page picked there goes to its page tab.
  // (docs is open already: the tree opens to each tab's file, the page's too.)
  await expect(tree.locator('.sft-row[data-path="docs"]')).toHaveAttribute("aria-expanded", "true");
  await tree.locator('.sft-row[data-path="docs/demo.js"]').click();
  await expect(tabs).toHaveCount(2);
  await expect(panel.locator(".sfp-tab.on")).toHaveText("demo.js");
  await expect(panel.getByTestId("file-code")).toContainText("document.title");
  await expect(tree.locator('.sft-row.on[data-path="docs/demo.js"]')).toBeVisible();
  await tree.locator('.sft-row[data-path="docs/demo.html"]').click();
  await expect(tabs).toHaveCount(2);
  await expect(panel.locator(".sfp-tab.on")).toHaveAttribute("data-kind", "page");
  await expect.poll(() => inPage<string>(app, "document.getElementById('t')?.textContent ?? ''"), { timeout: 20_000 }).toBe("第二版");

  // ＋: a new tab of a kind; today 项目文件, the tree alone, files with their sizes.
  await answerMenu(app, "files");
  await panel.getByTestId("side-panel-new").click();
  await expect(tabs).toHaveCount(3);
  await expect(panel.locator(".sfp-tab.on")).toHaveText("项目文件");
  const folder = (await panel.locator(".sfp-path").getAttribute("title"))!;
  await expect(tree.locator('.sft-row[data-path="README.md"] .sft-size')).toHaveText("7 B");
  await snap(page, "files-panel-tree");
  // A file picked there opens in that tab, and Refresh re-reads it from the remote machine in place.
  await tree.locator('.sft-row[data-path="README.md"]').click();
  await expect(tabs).toHaveCount(3);
  await expect(panel.locator(".sfp-tab.on")).toHaveText("README.md");
  await expect(panel.getByTestId("file-markdown")).toContainText("site");
  fs.writeFileSync(
    path.join(folder, "README.md"),
    "# site refreshed\n\n| 方法 | 优势 |\n|---|---|\n| 检查<br>测试 | 速度快<br/>成本低 |\n\n<details open><summary><b>FAQ</b></summary>\n\nPress <kbd>K</kbd>.\n\n</details>\n",
  );
  await panel.getByRole("button", { name: "刷新" }).click();
  const fileMd = panel.getByTestId("file-markdown");
  await expect(fileMd).toContainText("site refreshed");
  await expect(fileMd.locator("td br")).toHaveCount(2);
  await expect(fileMd.locator("details.md-details kbd")).toHaveText("K");

  // Refreshing a page tab reloads the HTML prototype and its title from the remote machine without reopening.
  await panel.locator('.sfp-tab[data-path="docs/demo.html"]').click();
  await expect.poll(() => inPage<string>(app, "document.getElementById('t')?.textContent ?? ''"), { timeout: 20_000 }).toBe("第二版");
  fs.writeFileSync(path.join(folder, "docs", "demo.html"), "<html><head><title>第三版标题</title></head><body><p id=t>第三版</p></body></html>");
  await panel.getByRole("button", { name: "刷新" }).click();
  await expect.poll(() => inPage<string>(app, "document.getElementById('t')?.textContent ?? ''"), { timeout: 20_000 }).toBe("第三版");
  await expect(panel.locator(".sfp-tab.on")).toHaveText("第三版标题");

  // Put away, its tabs stay for next time; every tab closed, the panel goes, and comes back with 改动 when the session has net changes.
  await page.getByTestId("toolbar-panel-btn").click();
  await expect(panel).toBeHidden();
  await expect(page.getByTestId("toolbar-info-btn")).toBeEnabled();
  await page.getByTestId("toolbar-panel-btn").click();
  await expect(tabs).toHaveCount(3);
  for (let i = 0; i < 3; i++) await tabs.first().getByRole("button").click();
  await expect(panel).toBeHidden();
  await page.getByTestId("toolbar-panel-btn").click();
  await expect(tabs).toHaveCount(1);
  await expect(panel.locator(".sfp-tab.on")).toHaveText("改动");
  await tabs.first().getByRole("button").click();
  await expect(panel).toBeHidden();

  // Inline session images & blurred Lightbox (docs/session-images.md): external simulator screenshot
  // renders inline once while its file:// link stays a clickable tag (no duplicate image); linked
  // before/after PNGs render side-by-side in an image strip; Lightbox shows centered header + ⋯/✕ only.
  const shotReply = log.locator(".am").filter({ hasText: "截图验证：" });
  await expect(shotReply.getByTestId("session-image")).toHaveCount(3);
  const shotCard = shotReply.locator('[data-testid=session-image][data-path$="ios_simulator_screenshot.png"]');
  const shotTag = shotReply.locator('[data-testid=file-tag][data-path$="ios_simulator_screenshot.png"]');
  await expect(shotCard).toBeVisible();
  await expect(shotCard.locator("img")).toBeVisible();
  // A picture and a file's tag in a reply show the hand: they open.
  await expect(shotCard).toHaveCSS("cursor", "pointer");
  await expect(shotTag).toHaveCSS("cursor", "pointer");
  await expect(shotTag).toBeVisible();
  await expect(shotTag).not.toHaveClass(/\bgone\b/);
  await expect(shotReply.getByTestId("session-image-row").getByTestId("session-image")).toHaveCount(2);
  await snap(page, "files-inline-images");

  await shotCard.click();
  const lb = page.getByTestId("image-lightbox");
  await expect(lb).toBeVisible();
  await expect(lb.getByTestId("lightbox-title")).toHaveText("ios_simulator_screenshot.png");
  await expect(lb.getByTestId("lightbox-meta")).toContainText("1 / 3 · 120 × 260");
  await expect(lb.locator(".slb-actions button")).toHaveCount(2);
  await expect(lb.getByTestId("lightbox-image")).toBeVisible();
  await snap(page, "files-image-lightbox");
  await page.keyboard.press("ArrowRight");
  await expect(lb.getByTestId("lightbox-title")).toHaveText("before.png");
  await expect(lb.getByTestId("lightbox-meta")).toContainText("2 / 3 · 160 × 120");
  await page.keyboard.press("Escape");
  await expect(lb).toBeHidden();

  // Clicking the deduplicated file:// tag opens the same Lightbox.
  await shotTag.click();
  await expect(lb).toBeVisible();
  await expect(lb.getByTestId("lightbox-title")).toHaveText("ios_simulator_screenshot.png");
  await page.keyboard.press("Escape");
  await expect(lb).toBeHidden();

  // A page tab in front, the Lightbox over the panel: the page's view, drawn over the app, steps aside meanwhile.
  await demo.click();
  await expect.poll(async () => (await pageView(app))?.visible).toBe(true);
  await shotCard.click();
  await expect(lb).toBeVisible();
  await expect.poll(async () => (await pageView(app))?.visible).toBe(false);
  await page.keyboard.press("Escape");
  await expect.poll(async () => (await pageView(app))?.visible).toBe(true);

  // Antigravity ````carousel```` + [!NOTE] callout + outside brain/walkthrough.md artifact preview with relative images.
  await open(page, "走查预览");
  const walkReply = log.locator(".am").filter({ hasText: "走查结果：" });
  await expect(walkReply.locator('.md-callout[data-kind="note"]')).toContainText("兼容 Antigravity 轮播与提示框");
  await expect(walkReply).not.toContainText("[!NOTE]");
  await expect(walkReply.locator("pre")).toHaveCount(0);
  const walkImgs = walkReply.getByTestId("session-image-row").getByTestId("session-image");
  await expect(walkImgs).toHaveCount(2);
  await log.hover();
  await page.mouse.wheel(0, -1400);
  await expect(walkImgs.first().locator("img")).toBeVisible();
  const darkPairImgBox = (await walkImgs.first().locator("img").boundingBox())!;
  expect(darkPairImgBox.width).toBeLessThan(darkPairImgBox.height);

  // 3+ consecutive standalone landscape images merge into a frameless Stage + typographic index bar.
  await log.hover();
  await page.mouse.wheel(0, 600);
  const stageReply = log.locator(".am").filter({ hasText: "多图舞台：" });
  const stageBox = stageReply.getByTestId("session-image-row");
  await expect(stageBox).toHaveAttribute("data-simg-mode", "stage");
  await expect(stageBox.getByTestId("session-image-thumb")).toHaveCount(4);
  await expect(stageBox.getByTestId("session-image-thumb").first()).toContainText("01");
  await expect(stageBox.getByTestId("session-image-thumb").first()).toContainText("方案一 [默认收起]");
  await expect(stageBox.getByTestId("session-image-counter")).toHaveText("1 / 4");
  await expect(stageBox.getByTestId("session-image-caption")).toHaveText("方案一 [默认收起]：连体抽屉托盘");
  const proseW = await stageReply.locator("p").first().evaluate((el) => el.getBoundingClientRect().width);
  const stageW = await stageBox.evaluate((el) => el.getBoundingClientRect().width);
  expect(Math.abs(stageW - proseW)).toBeLessThanOrEqual(2);
  await stageBox.getByTestId("session-image-thumb").nth(1).hover();
  await expect(stageBox.locator(".simg-loupe")).toBeVisible();
  await stageBox.getByTestId("session-image-thumb").nth(2).click();
  await expect(stageBox.getByTestId("session-image-counter")).toHaveText("3 / 4");
  await expect(stageBox.getByTestId("session-image-caption")).toHaveText("方案三：浅色模式对比");
  await stageBox.getByTestId("session-image").click();
  await expect(lb).toBeVisible();
  await expect(lb.getByTestId("lightbox-title")).toHaveText("stage_3.png");
  await expect(lb.getByTestId("lightbox-meta")).toContainText("3 / 4 · 240 × 135");
  await page.keyboard.press("Escape");
  await expect(lb).toBeHidden();

  // 3+ images containing portrait / ultra-long screenshots switch to Option A equal-height multi-up strip.
  await log.hover();
  await page.mouse.wheel(0, 1200);
  const stripReply = log.locator(".am").filter({ hasText: "竖图轨道：" });
  const stripBox = stripReply.getByTestId("session-image-row");
  await expect(stripBox).toHaveAttribute("data-simg-mode", "strip");
  const stripCards = stripBox.getByTestId("session-image");
  await expect(stripCards).toHaveCount(3);
  await expect(stripCards.nth(0).locator("img")).toBeVisible();
  await expect(stripCards.nth(1).locator("img")).toBeVisible();
  await expect(stripCards.nth(2).locator("img")).toBeVisible();
  const sBox0 = (await stripCards.nth(0).boundingBox())!;
  const sBox1 = (await stripCards.nth(1).boundingBox())!;
  const sBox2 = (await stripCards.nth(2).boundingBox())!;
  expect(Math.abs(sBox0.y - sBox1.y)).toBeLessThanOrEqual(6);
  expect(sBox0.x + sBox0.width).toBeLessThanOrEqual(sBox1.x);
  expect(sBox2.width).toBeGreaterThanOrEqual(150);
  await expect(stripBox.getByTestId("session-image-long-badge")).toContainText("长图");
  await stripBox.getByTestId("session-image-thumb").nth(1).click();
  await expect(stripBox.getByTestId("session-image-counter")).toHaveText("2 / 3");
  await expect(stripBox.getByTestId("session-image-caption")).toHaveText("02 直板机 · 不展开侧边栏");
  await stripCards.nth(2).click();
  await expect(lb).toBeVisible();
  await expect(lb.getByTestId("lightbox-title")).toHaveText("long_3.png");
  await expect(lb.getByTestId("lightbox-meta")).toContainText("3 / 3 · 120 × 520");
  await page.keyboard.press("Escape");
  await expect(lb).toBeHidden();

  await log.hover();
  await page.mouse.wheel(0, -1200);
  const walkTag = walkReply.locator('[data-testid=file-tag][data-path$="walkthrough.md"]');
  await expect(walkTag).toBeVisible();
  await expect(walkTag).not.toHaveClass(/\bgone\b/);
  await walkTag.click();
  const mdPreview = panel.getByTestId("file-markdown");
  await expect(mdPreview).toBeVisible();
  await expect(mdPreview.locator('.md-callout[data-kind="note"]')).toContainText("已合并同源连线并渲染轮播对比。");
  await expect(mdPreview.locator("pre")).toHaveCount(0);
  const mdImgs = mdPreview.getByTestId("session-image-row").getByTestId("session-image");
  await expect(mdImgs).toHaveCount(2);
  await expect(mdImgs.first().locator("img")).toBeVisible();
  await mdImgs.first().click();
  await expect(lb).toBeVisible();
  await expect(lb.getByTestId("lightbox-title")).toHaveText("carousel_dark.png");
  await expect(lb.getByTestId("lightbox-meta")).toContainText("1 / 2 · 150 × 220");
  await page.keyboard.press("Escape");
  await expect(lb).toBeHidden();

  // Real multi-turn historical scenario (docs/session-changes.md):
  // Turn 1 (pure Q&A citing existing repo .md) -> 0 deliverables, 0 footnote;
  // Turn 2 (1 HTML demo) -> HTML <title> shown, 改动 1 个文件 deduplicated;
  // Turn 3 (spec .md + updated HTML <title> + AGENTS.md) -> 2 deliverables (AGENTS.md filtered), 改动 3 个文件;
  // Turn 4 (4 code files citing Turn 3's spec .md + #L2 code link) -> 0 deliverables, cardless 改动 4 个文件 + SidePanel 改动 tab.
  await open(page, "历史回放验证");
  // Top bar stays clean of diff counts; chat stream never prints ordinal turn labels.
  await expect(page.locator(".ctool")).not.toContainText("改动");
  await expect(log).not.toContainText(/第\s*\d+\s*轮/);

  const t1 = log.locator(".am").filter({ hasText: "调研结论：" });
  const t2 = log.locator(".am").filter({ hasText: "先做了一版交互原型供预览：" });
  const t3 = log.locator(".am").filter({ hasText: "已按反馈更新定稿方案" });
  const t4 = log.locator(".am").filter({ hasText: "已按照定稿方案" });

  // Scroll up if needed so earlier turns are mounted, then check Turn 1..4.
  await log.hover();
  await page.mouse.wheel(0, -1200);
  await expect(t1).toBeVisible();
  await expect(t1.getByTestId("reply-deliverable")).toHaveCount(0);
  await expect(t1.getByTestId("turn-changes-btn")).toHaveCount(0);

  await expect(t2).toBeVisible();
  await expect(t2.getByTestId("reply-deliverable")).toHaveCount(1);
  await expect(t2.getByTestId("reply-deliverable")).toContainText("Session 与 Her 分治交互方案 · 双端原型");
  await expect(t2.getByTestId("turn-changes-btn")).toHaveCount(0);

  await expect(t3).toBeVisible();
  await expect(t3.getByTestId("reply-deliverable")).toHaveCount(2);
  await expect(t3.getByTestId("reply-deliverable").nth(0)).toContainText("session-changes.md");
  await expect(t3.getByTestId("reply-deliverable").nth(1)).toContainText("定稿方案原型 · 会话产出与改动视图（Mac & iPhone）");
  await expect(t3.getByTestId("turn-changes-btn")).toContainText("改动 3 个文件");
  await t3.getByTestId("turn-changes-btn").scrollIntoViewIfNeeded();
  await snap(page, "changes-chat-deliverables");

  // Per-turn HTML snapshot & <title> isolation: Turn 2 opens V1, Turn 3 opens V2.
  await t2.getByTestId("reply-deliverable").click();
  await expect(panel).toBeVisible();
  await expect.poll(() => inPage<string>(app, "document.getElementById('ver')?.textContent ?? ''"), { timeout: 20_000 }).toBe("原型 V1");
  await t3.getByTestId("reply-deliverable").nth(1).click();
  await expect.poll(() => inPage<string>(app, "document.getElementById('ver')?.textContent ?? ''"), { timeout: 20_000 }).toBe("定稿原型 V2");

  // Turn 4: unchanged spec .md reference & #L2 code link do NOT produce deliverable cards; cardless footnote sits on its own row above hover Copy.
  await expect(t4).toBeVisible();
  await expect(t4.getByTestId("reply-deliverable")).toHaveCount(0);
  const t4FootBtn = t4.getByTestId("turn-changes-btn");
  await expect(t4FootBtn).toContainText("改动 4 个文件");
  await t4.hover();
  const copyBtn = t4.getByRole("button", { name: "拷贝" });
  await expect(copyBtn).toBeVisible();
  const footBox = (await t4FootBtn.boundingBox())!;
  const copyBox = (await copyBtn.boundingBox())!;
  expect(copyBox.y).toBeGreaterThanOrEqual(footBox.y + footBox.height - 2);

  // Clicking Turn 4's footnote opens SidePanel 改动 tab at 本次 (4) with directory grouping.
  await t4FootBtn.click();
  await expect(panel.locator(".sfp-tab.on")).toHaveAttribute("data-kind", "changes");
  await expect(panel.getByTestId("changes-scope-turn")).toHaveText("本次 (4)");
  await expect(panel.getByTestId("changes-scope-all")).toHaveText("全部 (7)");
  await expect(panel.getByTestId("changes-file-row")).toHaveCount(4);
  await snap(page, "changes-panel-turn4-list");

  // Switch to 全部 (7), filter by substring, and collapse a directory group.
  await panel.getByTestId("changes-scope-all").click();
  await expect(panel.getByTestId("changes-file-row")).toHaveCount(7);
  await snap(page, "changes-panel-all-list");
  const filterInput = panel.getByTestId("changes-list").locator("input");
  await filterInput.fill("kernel");
  await expect(panel.getByTestId("changes-file-row")).toHaveCount(2);
  await filterInput.fill("");
  await expect(panel.getByTestId("changes-file-row")).toHaveCount(7);
  await panel.locator(".chg-dir").filter({ hasText: "internal/kernel" }).click();
  await expect(panel.getByTestId("changes-file-row")).toHaveCount(5);
  await panel.locator(".chg-dir").filter({ hasText: "internal/kernel" }).click();
  await expect(panel.getByTestId("changes-file-row")).toHaveCount(7);

  // Single-file Unified Diff + 192px right rail, then live turn switching from Turn 3's footnote.
  await panel.locator('[data-testid=changes-file-row][data-path="internal/kernel/files.go"]').click();
  await expect(panel.getByTestId("changes-diff")).toContainText("ExtractHTMLTitle");
  await expect(panel.getByTestId("changes-rail")).toBeVisible();
  await snap(page, "changes-panel-single-diff");
  await panel.getByTestId("changes-back-btn").click();
  await expect(panel.getByTestId("changes-list")).toBeVisible();

  await t3.getByTestId("turn-changes-btn").click();
  await expect(panel.getByTestId("changes-scope-turn")).toHaveText("本次 (3)");
  await expect(panel.getByTestId("changes-file-row")).toHaveCount(3);

  await open(page, "文件预览");

  // files-mac gone: what was read before still opens, in the panel and in the Lightbox.
  process.kill(-fixture.otherMac, "SIGTERM");
  // The conversation draws only the rows near what is in sight: in a short window, with the panel beside it
  // (a Mac runner's screen), its first reply is screens up, scrolled up to.
  await log.hover();
  await expect(async () => {
    await page.mouse.wheel(0, -600);
    await expect(lines).toBeVisible({ timeout: 1000 });
  }).toPass({ timeout: 30_000 });
  // An Electron page has no snapshot in error-context.md: what the page shows instead, if the tag is not there.
  await lines.click().catch(async (e: unknown) => {
    console.log("page after files-mac went:\n" + (await page.locator("body").ariaSnapshot().catch((x: unknown) => String(x))));
    throw e;
  });
  await expect(panel.getByTestId("file-code").locator(".cm-target")).toHaveText("line 30", { timeout: 30_000 });
  await demo.click();
  await expect.poll(() => inPage<string>(app, "document.getElementById('t')?.textContent ?? ''"), { timeout: 30_000 }).toBe("第一版");
  // And down again to the last reply.
  await log.hover();
  await expect(async () => {
    await page.mouse.wheel(0, 600);
    await expect(shotCard).toBeVisible({ timeout: 1000 });
  }).toPass({ timeout: 30_000 });
  await shotCard.click();
  await expect(lb.getByTestId("lightbox-image")).toBeVisible();
  await page.keyboard.press("Escape");
  await app.close();
});
