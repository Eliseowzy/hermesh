import { expect, test, type ElectronApplication, type Locator, type Page } from "@playwright/test";
import fs from "node:fs";
import path from "node:path";
import { answerMenu, fixture, launch, onMac, onWindows, sessionList, snap } from "./app";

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

/** The size of the PNG picture on the system's clipboard, or null. */
function pictureOnClipboard(app: ElectronApplication) {
  return app.evaluate(async ({ clipboard, nativeImage }) => {
    const item = (await clipboard.read()).find((i) => i.types.includes("image/png"));
    if (!item) return null;
    const blob = (await item.getType("image/png")) as Blob;
    return nativeImage.createFromBuffer(Buffer.from(await blob.arrayBuffer())).getSize();
  });
}

type Asked = { menus: string[][]; revealed: string[]; terminals: string[] };

/** The next native menus answer `id`; what they held, and what was asked of Finder and the terminal, are kept instead of shown. */
async function watchMenus(app: ElectronApplication) {
  await app.evaluate(({ ipcMain, shell }) => {
    const g = globalThis as unknown as { asked: Asked; answer: string };
    g.asked = { menus: [], revealed: [], terminals: [] };
    ipcMain.removeHandler("popup-menu");
    ipcMain.handle("popup-menu", (_e, items: { label?: string }[]) => (g.asked.menus.push(items.map((i) => i.label ?? "-")), g.answer));
    shell.showItemInFolder = (p) => void g.asked.revealed.push(p);
    const cp = process.getBuiltinModule("node:child_process");
    const run = cp.execFile;
    cp.execFile = ((file: string, args: string[], ...rest: unknown[]) =>
      file === "open" ? void g.asked.terminals.push(args.at(-1)!) : (run as (...a: unknown[]) => unknown)(file, args, ...rest)) as typeof cp.execFile;
    process.getBuiltinModule("node:module").syncBuiltinESMExports();
  });
  return {
    pick: async (target: Locator, id: string) => {
      await app.evaluate((_e, id) => void ((globalThis as unknown as { answer: string }).answer = id), id);
      await target.click({ button: "right" });
    },
    asked: () => app.evaluate(() => (globalThis as unknown as { asked: Asked }).asked),
  };
}

test("a file's menu finds it on this computer: a file, a folder, an archive outside the session's folder; one not there has its path alone", async () => {
  const { app, page } = await launch();
  await open(page, "本机文件");
  const reply = page.getByRole("log", { name: "对话" }).locator(".am").filter({ hasText: "打包好了：" });
  const tag = (name: string) => reply.locator(".fref:not(.mono)").getByText(name, { exact: true });
  const gone = (name: string) => reply.locator(".fref.gone").getByText(name, { exact: true });
  await expect(gone("site-1.0.zip")).toBeVisible();
  await expect(gone("gone.md")).toBeVisible();
  const menus = await watchMenus(app);
  const reveal = onMac ? "在访达中显示" : onWindows ? "在文件资源管理器中显示" : "在文件管理器中显示";
  const place = [reveal, "在终端中打开"];
  const paths = ["拷贝路径", "拷贝相对路径"];
  const cases: [string, string[], RegExp][] = [
    ["guide.md", ["在侧边面板中打开", "-", ...place, "-", ...paths, "-", "存储到“下载”"], /[\\/]docs[\\/]guide\.md$/],
    ["docs", ["在侧边面板中打开", "-", ...place, "-", ...paths], /[\\/]docs$/],
    ["site-1.0.zip", [...place, "-", "拷贝路径"], /[\\/]site-1\.0\.zip$/],
  ];
  for (const [i, [name, labels, where]] of cases.entries()) {
    await menus.pick(tag(name), "reveal");
    await expect.poll(async () => (await menus.asked()).revealed.length).toBe(i + 1);
    const { menus: shown, revealed } = await menus.asked();
    expect(shown.at(-1)).toEqual(labels);
    expect(revealed[i]!.replace(/[\\/]$/, "")).toMatch(where);
    expect(fs.existsSync(revealed[i]!)).toBe(true);
    if (!onMac) continue;
    // A terminal opens in the folder itself, or in the one a file is in.
    await menus.pick(tag(name), "terminal");
    await expect.poll(async () => (await menus.asked()).terminals.length).toBe(i + 1);
    const dir = revealed[i]!.replace(/\/$/, "");
    expect((await menus.asked()).terminals[i]!.replace(/\/$/, "")).toBe(name === "docs" ? dir : path.dirname(dir));
  }
  // In inline code too, only what is there: not its old copy, a route (on a Mac /library is /Library), or .git.
  const code = reply.locator(".fref.mono.gone");
  await expect(code).toHaveCount(1);
  await expect(code).toHaveText(/site-1\.0\.zip$/);
  await expect(reply.locator("code")).toHaveText([/\.old$/, "/api/v1/users", "/library", ".git/"]);
  await menus.pick(code, "none");
  await expect.poll(async () => (await menus.asked()).menus.at(-1)).toEqual([...place, "-", "拷贝路径"]);
  // A name alone is the one file that has it: found where it is, and opened in the side panel by its menu and by a click.
  const named = reply.locator(".fref.mono:not(.gone)");
  await expect(named).toHaveText("guide.md");
  await expect(named).toHaveAttribute("data-path", "docs/guide.md");
  const doc = page.getByTestId("file-markdown");
  await menus.pick(named, "open");
  await expect(doc).toContainText("指南");
  await page.getByTestId("toolbar-panel-btn").click();
  await expect(doc).toBeHidden();
  await named.click();
  await expect(doc).toContainText("指南");
  await menus.pick(tag("site-1.0.zip"), "copyPath");
  await expect.poll(() => app.evaluate(({ clipboard }) => clipboard.readText())).toBe((await menus.asked()).revealed[2]!);
  await menus.pick(tag("gone.md"), "none");
  await expect.poll(async () => (await menus.asked()).menus.at(-1)).toEqual(paths);
  await app.close();
});

// The Lightbox as macOS's Preview (docs/image-viewer.md): before the test below, which takes files-mac away at its end.
test("the Lightbox fits a long screenshot, zooms at the pointer, pans by wheel, keys and scroller, copies the picture, and strips every picture along its foot", async () => {
  test.setTimeout(120_000);
  const { app, page } = await launch();
  const mod = onMac ? "Meta" : "Control";
  await open(page, "长图查看");
  const log = page.getByRole("log", { name: "对话" });
  const reply = log.locator(".am").filter({ hasText: "长图与横幅：" });
  const card = reply.locator('[data-testid=session-image][data-path$="long_screenshot.png"]');
  await expect(card.locator("img")).toBeVisible();
  await card.click();

  const lb = page.getByTestId("image-lightbox");
  const stage = lb.getByTestId("lightbox-stage");
  const image = lb.getByTestId("lightbox-image");
  const level = lb.getByTestId("lightbox-zoom-level");
  const title = lb.getByTestId("lightbox-title");
  await expect(lb.getByTestId("lightbox-meta")).toContainText("1 / 2 · 1206 × 2622");
  await expect(lb).toHaveAttribute("data-fitted", "true");
  // A step's 180ms move over, the picture where it lands.
  const settled = () => expect.poll(() => image.evaluate((el) => el.getAnimations().length)).toBe(0);
  const box = async () => {
    await settled();
    return { s: (await stage.boundingBox())!, i: (await image.boundingBox())! };
  };
  const near = (a: number, b: number, eps = 2) => expect(Math.abs(a - b), `${a} vs ${b}`).toBeLessThanOrEqual(eps);

  // Fit: all of it, 20px from the stage's top and bottom, smaller than 100%; − is off; a wheel moves nothing.
  let { s, i } = await box();
  near(i.y, s.y + 20);
  near(i.y + i.height, s.y + s.height - 20);
  expect(i.height / 2622).toBeLessThan(1);
  expect(Number(await lb.getAttribute("data-zoom"))).toBeLessThan(100);
  await expect(lb.getByTestId("lightbox-zoom-out")).toBeDisabled();
  await expect(lb.getByTestId("lightbox-strip").getByTestId("lightbox-thumb")).toHaveCount(2);
  await expect(lb.getByTestId("lightbox-thumb").first()).toHaveAttribute("aria-current", "true");
  await snap(page, "image-viewer-fit");
  await page.mouse.move(s.x + s.width / 2, s.y + s.height / 2);
  await page.mouse.wheel(0, 300);
  await page.waitForTimeout(150);
  expect((await box()).i).toEqual(i);

  // Double-click a quarter down: 100%, that pixel staying under the pointer.
  const p = { x: s.x + s.width / 2, y: i.y + i.height / 4 };
  const before = (p.y - i.y) / (i.height / 2622);
  await page.mouse.dblclick(p.x, p.y);
  await expect(level).toHaveText("100%");
  await expect(lb).toHaveAttribute("data-fitted", "false");
  ({ s, i } = await box());
  near(i.height, 2622);
  near(p.y - i.y, before);
  await expect(lb.getByTestId("lightbox-scroller-y")).toBeAttached();
  await snap(page, "image-viewer-100");

  // The wheel pans now; End, Home and Space as a scroll view's; it stops at the edges.
  const y0 = i.y;
  await page.mouse.wheel(0, 400);
  await expect.poll(async () => (await image.boundingBox())!.y).toBeCloseTo(y0 - 400, 0);
  await page.keyboard.press("End");
  ({ s, i } = await box());
  near(i.y + i.height, s.y + s.height);
  await page.mouse.wheel(0, 500);
  await page.waitForTimeout(150);
  near((await box()).i.y, i.y);
  await page.keyboard.press("Home");
  ({ s, i } = await box());
  near(i.y, s.y);
  await page.keyboard.press("Space");
  near((await box()).i.y, s.y - s.height * 0.9);
  await page.keyboard.press("ArrowUp");
  near((await box()).i.y, s.y - s.height * 0.9 + 40);

  // Dragging the overlay scroller's thumb moves the picture the other way, further than the thumb.
  await page.keyboard.press("Home");
  ({ s, i } = await box());
  const thumb = (await lb.getByTestId("lightbox-scroller-y").locator(".slb-sthumb").boundingBox())!;
  await page.mouse.move(thumb.x + thumb.width / 2, thumb.y + thumb.height / 2);
  await page.mouse.down();
  await page.mouse.move(thumb.x + thumb.width / 2, thumb.y + thumb.height / 2 + 100, { steps: 4 });
  await page.mouse.up();
  expect((await box()).i.y).toBeLessThan(i.y - 100);

  // A pinch (ctrl + wheel) zooms at the pointer.
  ({ s, i } = await box());
  const q = { x: s.x + s.width * 0.3, y: s.y + s.height * 0.6 };
  const qBefore = { x: (q.x - i.x) / i.width, y: (q.y - i.y) / i.height };
  await page.mouse.move(q.x, q.y);
  await page.keyboard.down("Control");
  await page.mouse.wheel(0, -40);
  await page.keyboard.up("Control");
  await expect.poll(async () => Number(await lb.getAttribute("data-zoom"))).toBeGreaterThan(120);
  ({ s, i } = await box());
  near((q.x - i.x) / i.width, qBefore.x, 0.002);
  near((q.y - i.y) / i.height, qBefore.y, 0.002);

  // Preview's keys: ⌘9 fit, ⌘0 actual size, ⌘+ a step up, ⌘− back down to fit.
  await page.keyboard.press(`${mod}+9`);
  await expect(lb).toHaveAttribute("data-fitted", "true");
  ({ s, i } = await box());
  near(i.y, s.y + 20);
  await page.keyboard.press(`${mod}+0`);
  await expect(level).toHaveText("100%");
  await page.keyboard.press(`${mod}+9`);
  const fitPct = Number(await lb.getAttribute("data-zoom"));
  await page.keyboard.press(`${mod}+=`);
  await expect.poll(async () => Number(await lb.getAttribute("data-zoom"))).toBeGreaterThan(fitPct);
  await expect(lb).toHaveAttribute("data-fitted", "false");
  await page.keyboard.press(`${mod}+-`);
  await expect(lb).toHaveAttribute("data-fitted", "true");

  // ⌘C: the picture itself on the clipboard.
  await app.evaluate(({ clipboard }) => clipboard.clear());
  await page.keyboard.press(`${mod}+c`);
  await expect.poll(() => pictureOnClipboard(app)).toEqual({ width: 1206, height: 2622 });

  // A resize keeps fit fit, and 100% at 100%.
  const win = await app.browserWindow(page);
  const size = await win.evaluate((w) => w.getSize());
  await win.evaluate((w, [width, height]) => w.setSize(width, height), [size[0]!, size[1]! - 120]);
  await expect.poll(async () => (await stage.boundingBox())!.height).toBeLessThan(s.height - 60);
  ({ s, i } = await box());
  near(i.y + i.height, s.y + s.height - 20);
  await page.keyboard.press(`${mod}+0`);
  await expect(level).toHaveText("100%");
  await win.evaluate((w, [width, height]) => w.setSize(width, height), [size[0]!, size[1]!]);
  await expect.poll(async () => (await stage.boundingBox())!.height).toBeGreaterThan(s.height + 60);
  await expect(level).toHaveText("100%");

  // ← → step pictures while the picture's width fits; zoomed wider than the stage, they pan instead.
  await page.keyboard.press(`${mod}+9`);
  await page.keyboard.press("ArrowRight");
  await expect(title).toHaveText("wide_banner.png");
  await expect(lb.getByTestId("lightbox-meta")).toContainText("2 / 2 · 2400 × 900");
  await expect(lb).toHaveAttribute("data-fitted", "true");
  ({ s, i } = await box());
  near(i.width, s.width - 128);
  await expect(lb.getByTestId("lightbox-thumb").nth(1)).toHaveAttribute("aria-current", "true");
  await snap(page, "image-viewer-wide");
  await page.keyboard.press(`${mod}+0`);
  await expect(level).toHaveText("100%");
  ({ s, i } = await box());
  await page.keyboard.press("ArrowLeft");
  near((await box()).i.x, i.x + 40);
  await expect(title).toHaveText("wide_banner.png");
  await expect(lb.getByTestId("lightbox-scroller-x")).toBeAttached();

  // The filmstrip: a click shows another picture, at fit.
  await lb.getByTestId("lightbox-thumb").first().click();
  await expect(title).toHaveText("long_screenshot.png");
  await expect(lb).toHaveAttribute("data-fitted", "true");

  // The percentage's menu (Actual Size), and ⋯'s Copy Image.
  await answerMenu(app, "actual");
  await level.click();
  await expect(level).toHaveText("100%");
  await app.evaluate(({ clipboard }) => clipboard.clear());
  await answerMenu(app, "copy");
  await lb.getByTestId("lightbox-more").click();
  await expect.poll(() => pictureOnClipboard(app)).toEqual({ width: 1206, height: 2622 });

  await page.keyboard.press("Escape");
  await expect(lb).toBeHidden();
  await app.close();
});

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
  await expect(lb.locator(".slb-actions > .slb-btn")).toHaveCount(2);
  await expect(lb.getByTestId("lightbox-zoom")).toBeVisible();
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
  // Per-turn `turn-changes-btn` footnotes are retired in favor of the single concentric workspace capsule
  // docked above the composer, while per-turn explicit deliverable cards remain intact:
  // Turn 1 (pure Q&A citing existing repo .md) -> 0 deliverables;
  // Turn 2 (1 HTML demo) -> HTML <title> deliverable card;
  // Turn 3 (spec .md + updated HTML <title> + AGENTS.md) -> 2 deliverables (AGENTS.md filtered);
  // Turn 4 (4 code files citing Turn 3's spec .md + #L2 code link) -> 0 deliverables, Copy on hover.
  await open(page, "历史回放验证");
  // Top bar stays clean of diff counts; chat stream never prints ordinal turn labels or per-turn change footnotes.
  await expect(page.locator(".ctool")).not.toContainText("改动");
  await expect(log).not.toContainText(/第\s*\d+\s*轮/);
  await expect(log.getByTestId("turn-changes-btn")).toHaveCount(0);

  const t1 = log.locator(".am").filter({ hasText: "调研结论：" });
  const t2 = log.locator(".am").filter({ hasText: "先做了一版交互原型供预览：" });
  const t3 = log.locator(".am").filter({ hasText: "已按反馈更新定稿方案" });
  const t4 = log.locator(".am").filter({ hasText: "已按照定稿方案" });

  // Scroll up if needed so earlier turns are mounted, then check Turn 1..4.
  await log.hover();
  await page.mouse.wheel(0, -1200);
  await expect(t1).toBeVisible();
  await expect(t1.getByTestId("reply-deliverable")).toHaveCount(0);

  await expect(t2).toBeVisible();
  await expect(t2.getByTestId("reply-deliverable")).toHaveCount(1);
  await expect(t2.getByTestId("reply-deliverable")).toContainText("Session 与 Her 分治交互方案 · 双端原型");

  await expect(t3).toBeVisible();
  await expect(t3.getByTestId("reply-deliverable")).toHaveCount(2);
  await expect(t3.getByTestId("reply-deliverable").nth(0)).toContainText("session-changes.md");
  await expect(t3.getByTestId("reply-deliverable").nth(1)).toContainText("定稿方案原型 · 会话产出与改动视图（Mac & iPhone）");
  await t3.getByTestId("reply-deliverable").nth(1).scrollIntoViewIfNeeded();
  await snap(page, "changes-chat-deliverables");

  // Per-turn HTML snapshot & <title> isolation: Turn 2 opens V1, Turn 3 opens V2.
  await t2.getByTestId("reply-deliverable").click();
  await expect(panel).toBeVisible();
  await expect.poll(() => inPage<string>(app, "document.getElementById('ver')?.textContent ?? ''"), { timeout: 20_000 }).toBe("原型 V1");
  await t3.getByTestId("reply-deliverable").nth(1).click();
  await expect.poll(() => inPage<string>(app, "document.getElementById('ver')?.textContent ?? ''"), { timeout: 20_000 }).toBe("定稿原型 V2");

  // Turn 4: unchanged spec .md reference & #L2 code link do NOT produce deliverable cards; hover Copy still works.
  await expect(t4).toBeVisible();
  await expect(t4.getByTestId("reply-deliverable")).toHaveCount(0);
  await t4.hover();
  const copyBtn = t4.getByRole("button", { name: "拷贝" });
  await expect(copyBtn).toBeVisible();

  // Concentric workspace capsule docked above composer: left segment opens Branch & Delivery popover, right opens 改动.
  const capsuleBranch = page.getByTestId("session-git-capsule-branch");
  const capsuleChanges = page.getByTestId("session-git-capsule-changes");
  await expect(capsuleBranch).toBeVisible();
  await expect(capsuleChanges).toBeVisible();
  // The workspace footer lives in the scrollable conversation tail (not the floating composer dock), with no full-width backdrop beside it.
  const besideCapsule = await page.evaluate(() => {
    const capsule = document.querySelector<HTMLElement>('[data-testid="session-git-capsule"]');
    const track = capsule?.querySelector<HTMLElement>(".gc-track");
    const dock = document.querySelector<HTMLElement>(".cmp-zone .cmp-dock");
    if (!capsule || !track || !dock) return null;
    const tr = track.getBoundingClientRect();
    const dr = dock.getBoundingClientRect();
    const hit = document.elementFromPoint(tr.right + 40, tr.top + tr.height / 2);
    return {
      inScroll: Boolean(capsule.closest(".cscroll")),
      inComposerZone: Boolean(capsule.closest(".cmp-zone")),
      dockBelowCapsule: dr.top >= tr.bottom,
      hitInScroll: Boolean(hit?.closest(".cscroll")),
      hitInComposerZone: Boolean(hit?.closest(".cmp-zone")),
    };
  });
  expect(besideCapsule).toEqual({
    inScroll: true,
    inComposerZone: false,
    dockBelowCapsule: true,
    hitInScroll: true,
    hitInComposerZone: false,
  });
  await capsuleBranch.click();
  const gitPop = page.getByTestId("session-git-popover");
  await expect(gitPop).toBeVisible();
  // Project files are one click away in the side panel the right segment opens, so the popover has no entry for them.
  await expect(gitPop.getByTestId("session-git-open-files")).toHaveCount(0);
  // Uncommitted changes: the delivery button goes all the way to a pull request; its menu holds the shorter ways.
  await expect(gitPop.getByTestId("session-git-action-primary")).toHaveText("提交、推送并创建 PR");
  await gitPop.getByTestId("session-git-action-more").click();
  const actionMenu = gitPop.getByTestId("session-git-action-menu");
  await expect(actionMenu.getByRole("menuitemradio")).toHaveText(["提交、推送并创建 PR", "提交、推送并创建草稿 PR", "提交并推送", "仅提交"]);
  await expect(actionMenu.getByRole("menuitemradio", { checked: true })).toHaveText("提交、推送并创建 PR");
  await snap(page, "changes-git-actions-menu");
  await page.keyboard.press("Escape");
  await expect(gitPop).toBeHidden();

  // Clicking capsule right segment opens SidePanel 改动 tab at 全部 (7), with 本次 (4) switchable inside.
  await capsuleChanges.click();
  await expect(capsuleChanges).toHaveAttribute("aria-pressed", "true");
  await expect(panel.locator(".sfp-tab.on")).toHaveAttribute("data-kind", "changes");
  await expect(panel.getByTestId("changes-scope-turn")).toHaveText("本次 (4)");
  await expect(panel.getByTestId("changes-scope-all")).toHaveText("全部 (7)");
  await expect(panel.getByTestId("changes-file-row")).toHaveCount(7);
  await snap(page, "changes-panel-all-list");

  await panel.getByTestId("changes-scope-turn").click();
  await expect(panel.getByTestId("changes-file-row")).toHaveCount(4);
  await snap(page, "changes-panel-turn4-list");

  // Switch back to 全部 (7), filter by substring, and collapse a directory group.
  await panel.getByTestId("changes-scope-all").click();
  await expect(panel.getByTestId("changes-file-row")).toHaveCount(7);
  const filterInput = panel.getByTestId("changes-list").locator("input");
  await filterInput.fill("kernel");
  await expect(panel.getByTestId("changes-file-row")).toHaveCount(2);
  await filterInput.fill("");
  await expect(panel.getByTestId("changes-file-row")).toHaveCount(7);
  await panel.locator(".chg-dir").filter({ hasText: "internal/kernel" }).click();
  await expect(panel.getByTestId("changes-file-row")).toHaveCount(5);
  await panel.locator(".chg-dir").filter({ hasText: "internal/kernel" }).click();
  await expect(panel.getByTestId("changes-file-row")).toHaveCount(7);

  // Single-file Unified Diff + 192px right rail.
  await panel.locator('[data-testid=changes-file-row][data-path="internal/kernel/files.go"]').click();
  await expect(panel.getByTestId("changes-diff")).toContainText("ExtractHTMLTitle");
  await expect(panel.getByTestId("changes-rail")).toBeVisible();
  await snap(page, "changes-panel-single-diff");
  await panel.getByTestId("changes-back-btn").click();
  await expect(panel.getByTestId("changes-list")).toBeVisible();

  // The delivery button asks the agent in an ordinary message of the user's; what is typed in the composer stays.
  const draftInput = page.getByTestId("thread-composer-input");
  await draftInput.fill("还没写完的话");
  await capsuleBranch.click();
  await gitPop.getByTestId("session-git-action-primary").click();
  await expect(gitPop).toBeHidden();
  await expect(log.locator(".um").last()).toContainText("提交并推送当前改动，然后创建 PR");
  await expect(draftInput).toHaveText("还没写完的话");
  await draftInput.fill("");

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
