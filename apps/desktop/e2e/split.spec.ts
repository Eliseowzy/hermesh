import { expect, test, type ElectronApplication, type Locator, type Page } from "@playwright/test";
import fs from "node:fs";
import os from "node:os";
import path from "node:path";
import { cli, fixture, launch, sessionList, snap } from "./app";

// Several sessions at once: the session area split by dragging sessions onto it, and a session dragged out of the
// window into one of its own.

const pane = (page: Page, title: string) => page.locator(".split > .pane").filter({ has: page.getByRole("heading", { name: title, exact: true }) });
const panes = (page: Page) => page.locator(".split > .pane:not(.away)");
const row = async (page: Page, title: string) => (await sessionList(page)).getByText(title, { exact: true });

async function open(page: Page, title: string) {
  await (await row(page, title)).click();
  await expect(page.getByRole("heading", { name: title, exact: true })).toBeVisible();
}

/** The main window at a size (a window as wide as the tests need, whatever the display). */
async function size(app: ElectronApplication, page: Page, width: number, height = 860) {
  const win = await app.browserWindow(page);
  await win.evaluate((w, [width, height]) => w.setSize(width, height), [width, height] as const);
  await expect.poll(() => page.evaluate(() => innerWidth)).toBe(width);
}

type Side = "left" | "right" | "top" | "bottom" | "center";
async function point(target: Locator, side: Side): Promise<[number, number]> {
  const b = (await target.boundingBox())!;
  const x = side === "left" ? 0.1 : side === "right" ? 0.9 : 0.5;
  const y = side === "top" ? 0.12 : side === "bottom" ? 0.88 : 0.5;
  return [b.x + b.width * x, b.y + b.height * y];
}

/** Presses on something and drags it to a point, without letting go. */
async function dragTo(page: Page, from: Locator, [x, y]: [number, number]) {
  const b = (await from.boundingBox())!;
  await page.mouse.move(b.x + Math.min(30, b.width / 2), b.y + b.height / 2);
  await page.mouse.down();
  await page.mouse.move(b.x + Math.min(30, b.width / 2) + 4, b.y + b.height / 2 + 6, { steps: 3 });
  await page.mouse.move(x, y, { steps: 12 });
}

async function dropOn(page: Page, title: string, target: Locator, side: Side) {
  await dragTo(page, await row(page, title), await point(target, side));
  await page.mouse.up();
}

const sessionWindows = (app: ElectronApplication) => app.windows().filter((w) => w.url().includes("#session/"));

/** Drags out of the window (past its right edge) and lets go; the window that opens. */
async function dragOut(app: ElectronApplication, page: Page, from: Locator): Promise<Page> {
  const width = await page.evaluate(() => innerWidth);
  const opens = app.waitForEvent("window", { predicate: (w) => w.url().includes("#session/") });
  await dragTo(page, from, [width + 60, 300]);
  await page.mouse.up();
  const win = await opens;
  await win.waitForLoadState();
  return win;
}

test("sessions dropped on the sides of the session area split it, and closing panes undoes it", async () => {
  const { app, page } = await launch();
  await size(app, page, 1400);
  await open(page, "写 hello");
  await expect(panes(page)).toHaveCount(1);
  await expect(page.getByRole("button", { name: "关闭这一格" })).toHaveCount(0);

  // While over the right side, half of the pane is marked, and it says what letting go does.
  await dragTo(page, await row(page, "崩溃"), await point(pane(page, "写 hello"), "right"));
  await expect(page.getByText("在右侧分屏打开", { exact: true })).toBeVisible();
  await expect(page.locator(".drop-area")).toBeVisible();
  await snap(page, "split-drop-right");
  // Escape calls it off.
  await page.keyboard.press("Escape");
  await expect(page.locator(".drop-area")).toHaveCount(0);
  await page.mouse.up();
  await expect(panes(page)).toHaveCount(1);

  await dropOn(page, "崩溃", pane(page, "写 hello"), "right");
  await expect(panes(page)).toHaveCount(2);
  // Alike, once they have glided to their places.
  await expect.poll(async () => Math.abs((await pane(page, "写 hello").boundingBox())!.width - (await pane(page, "崩溃").boundingBox())!.width)).toBeLessThan(3);
  const a = (await pane(page, "写 hello").boundingBox())!;
  const b = (await pane(page, "崩溃").boundingBox())!;
  expect(b.x).toBeGreaterThanOrEqual(a.x + a.width - 2);
  expect(a.width).toBeGreaterThanOrEqual(399);

  // Below the second: two rows in its column; and in the middle: replaced.
  await dropOn(page, "限流", pane(page, "崩溃"), "bottom");
  await expect(panes(page)).toHaveCount(3);
  await dropOn(page, "选颜色", pane(page, "写 hello"), "center");
  await expect(panes(page)).toHaveCount(3);
  await expect(pane(page, "选颜色")).toBeVisible();
  await expect(pane(page, "写 hello")).toHaveCount(0);
  await snap(page, "split-three");

  // A session already shown is focused in its pane, not shown twice.
  await (await row(page, "崩溃")).click();
  await expect(panes(page)).toHaveCount(3);
  // The current pane's close button; then ⌘W's command for the next, and the window stays.
  await pane(page, "崩溃").getByRole("button", { name: "关闭这一格" }).click();
  await expect(panes(page)).toHaveCount(2);
  await app.evaluate(({ BrowserWindow }) => BrowserWindow.getAllWindows().find((w) => !w.webContents.getURL().includes("#"))!.webContents.send("command", "closePane"));
  await expect(panes(page)).toHaveCount(1);
  await app.close();
});

test("each pane takes its own words, and the split is there again after a restart", async () => {
  const profile = fs.mkdtempSync(path.join(os.tmpdir(), "hmdesk-"));
  const first = await launch(fixture.socket, { profile });
  await size(first.app, first.page, 1400);
  await open(first.page, "写 hello");
  await dropOn(first.page, "崩溃", pane(first.page, "写 hello"), "left");
  await expect(panes(first.page)).toHaveCount(2);
  const box = (title: string) => pane(first.page, title).locator(".cmp-in").last();
  await box("写 hello").click();
  await first.page.keyboard.type("给第一个");
  await box("崩溃").click();
  await first.page.keyboard.type("给第二个");
  await expect(box("写 hello")).toContainText("给第一个");
  await expect(box("崩溃")).toContainText("给第二个");
  await expect(box("崩溃")).not.toContainText("给第一个");
  await first.app.close();

  const again = await launch(fixture.socket, { profile, start: true });
  await size(again.app, again.page, 1400);
  await open(again.page, "写 hello");
  await expect(panes(again.page)).toHaveCount(2);
  await expect(pane(again.page, "崩溃").locator(".cmp-in").last()).toContainText("给第二个");
  await again.app.close();
});

test("a session dragged out of the window opens in its own, and both stay in step", async () => {
  const { app, page } = await launch();
  await size(app, page, 1240);
  await open(page, "写 hello");
  const win = await dragOut(app, page, await row(page, "写 hello"));
  await expect(win.getByRole("heading", { name: "写 hello", exact: true })).toBeVisible();
  // The one it came from is as it was.
  await expect(page.getByRole("heading", { name: "写 hello", exact: true })).toBeVisible();
  // The session area alone at first; its sidebar can be shown, and another session chosen there only.
  await expect(win.getByRole("complementary").first()).toBeHidden();
  await snap(win, "session-window");

  // What is typed in one shows in the other.
  await win.locator(".cmp-in").last().click();
  await win.keyboard.type("在新窗口里写的");
  await expect(page.locator(".cmp-in").last()).toContainText("在新窗口里写的");
  await win.keyboard.press("Enter");
  await expect(page.getByRole("log", { name: "对话" })).toContainText("在新窗口里写的");
  await expect(page.locator(".cmp-in").last()).not.toContainText("在新窗口里写的");

  // Dragged out again: that window comes, no second one.
  await dragTo(page, await row(page, "写 hello"), [1300, 300]);
  await page.mouse.up();
  await page.waitForTimeout(800);
  expect(sessionWindows(app)).toHaveLength(1);

  // Its sidebar, opened: choosing there changes that window only.
  await app.evaluate(({ BrowserWindow }) => BrowserWindow.getAllWindows().find((w) => w.webContents.getURL().includes("#session/"))!.webContents.send("command", "toggleSidebar"));
  await (await row(win, "崩溃")).click();
  await expect(win.getByRole("heading", { name: "崩溃", exact: true })).toBeVisible();
  await expect(page.getByRole("heading", { name: "写 hello", exact: true })).toBeVisible();

  // Closing it leaves the session and the main window.
  await win.close();
  await expect(page.getByRole("heading", { name: "写 hello", exact: true })).toBeVisible();
  await app.close();
});

test("a side panel in a split window: the sidebar gives way, then the other panes, and closing it brings them back", async () => {
  const { app, page } = await launch();
  await size(app, page, 1240);
  await open(page, "写 hello");
  await dropOn(page, "崩溃", pane(page, "写 hello"), "right");
  await expect(panes(page)).toHaveCount(2);
  await pane(page, "写 hello").getByTestId("toolbar-panel-btn").click();
  // 1240 holds two panes and the panel once the sidebar has given way.
  await expect(panes(page)).toHaveCount(2);
  await expect(page.getByTestId("side-panel")).toBeVisible();
  await expect(page.getByTestId("side-panel")).toContainText("写 hello");
  await snap(page, "split-panel");
  await size(app, page, 1000);
  await expect(panes(page)).toHaveCount(1);
  await expect(pane(page, "写 hello")).toBeVisible();
  await snap(page, "split-panel-solo");
  await pane(page, "写 hello").getByTestId("toolbar-panel-btn").click();
  await expect(panes(page)).toHaveCount(2);
  await app.close();
});

test("keys answer the current pane's question only", async () => {
  const start = async (title: string) => JSON.parse(await cli("session", "start", "--project", "demo", "--agent", "gemini", "--title", title, "--prompt", "ask 继续吗|好,不好", "-o", "json")).session.session_id as string;
  const [one, two] = [await start("问题一"), await start("问题二")];
  const status = async (id: string) => JSON.parse(await cli("session", "get", id, "-o", "json")).session.status as string;
  await expect.poll(() => status(one)).toBe("waiting_input");
  await expect.poll(() => status(two)).toBe("waiting_input");
  const { app, page } = await launch();
  await size(app, page, 1400);
  await open(page, "问题一");
  await dropOn(page, "问题二", pane(page, "问题一"), "right");
  await expect(panes(page)).toHaveCount(2);
  const good = (title: string) => pane(page, title).getByRole("radio", { name: /^1?\s*好/ });
  await expect(good("问题二")).toBeVisible();
  await page.keyboard.press("1");
  await expect(good("问题二")).toHaveAttribute("aria-checked", "true");
  await expect(good("问题一")).toHaveAttribute("aria-checked", "false");
  await page.keyboard.press("Enter");
  await expect.poll(() => status(two)).not.toBe("waiting_input");
  expect(await status(one)).toBe("waiting_input");
  await app.close();
});

test("a pane moves by its title, a fifth one is refused with the reason, and outside a picture shows", async () => {
  const { app, page } = await launch();
  await size(app, page, 1400);
  await open(page, "写 hello");
  await dropOn(page, "崩溃", pane(page, "写 hello"), "right");
  await expect(panes(page)).toHaveCount(2);
  const x = async (title: string) => (await pane(page, title).boundingBox())!.x;
  expect(await x("崩溃")).toBeGreaterThan(await x("写 hello"));
  const heading = (title: string) => pane(page, title).getByRole("heading", { name: title, exact: true });
  await dragTo(page, heading("崩溃"), await point(pane(page, "写 hello"), "left"));
  await page.mouse.up();
  await expect.poll(async () => (await x("崩溃")) < (await x("写 hello"))).toBe(true);
  await expect(panes(page)).toHaveCount(2);

  await dropOn(page, "限流", pane(page, "崩溃"), "bottom");
  await dropOn(page, "选颜色", pane(page, "写 hello"), "bottom");
  await expect(panes(page)).toHaveCount(4);
  await page.waitForTimeout(400); // the panes have glided to their places
  await dragTo(page, await row(page, "跑很久"), await point(pane(page, "写 hello"), "right"));
  const why = page.getByText("最多 4 格，可以拖到窗口外打开");
  await expect(why).toBeVisible();
  const said = (await why.boundingBox())!;
  expect(said.x + said.width).toBeLessThanOrEqual(1400);
  await snap(page, "split-four-refused");

  // Outside: the picture of the window shows (it takes no focus), and back inside it is gone.
  const picture = () => app.evaluate(({ BrowserWindow }) => {
    const w = BrowserWindow.getAllWindows().find((w) => w.webContents.getURL().endsWith("#drag-session"));
    return w && { visible: w.isVisible(), focused: w.isFocused() };
  });
  await page.mouse.move(1460, 400, { steps: 4 });
  await expect.poll(picture).toEqual({ visible: true, focused: false });
  const shows = app.windows().find((w) => w.url().endsWith("#drag-session"))!;
  await expect(shows.getByText("松开，在新窗口打开")).toBeVisible();
  await expect(shows.getByText("跑很久")).toBeVisible();
  await snap(shows, "drag-picture");
  await page.mouse.move(900, 400, { steps: 4 });
  await expect.poll(async () => (await picture())?.visible).toBe(false);
  await page.keyboard.press("Escape");
  await page.mouse.up();
  await expect(panes(page)).toHaveCount(4);
  expect(sessionWindows(app)).toHaveLength(0);
  await app.close();
});

test("a new session opens in the pane it was started from, not in the one typed in meanwhile", async () => {
  const { app, page } = await launch();
  await size(app, page, 1400);
  await page.getByTestId("nav-new-thread").click();
  // Its start takes a while, as on a machine far away.
  await page.evaluate(() => {
    const real = window.fetch;
    window.fetch = async (input, init) => {
      const res = await real(input, init);
      if (String(input instanceof Request ? input.url : input).endsWith("/StartSession")) await new Promise((r) => setTimeout(r, 2500));
      return res;
    };
  });
  const box = page.locator(".cmp-in").last();
  await box.click();
  await page.keyboard.type("say 从这一格开始");
  await page.keyboard.press("Enter");
  await expect(box).not.toContainText("从这一格开始");
  await dropOn(page, "崩溃", page.locator(".split > .pane").first(), "right");
  await expect(panes(page)).toHaveCount(2);
  const other = pane(page, "崩溃").locator(".cmp-in").last();
  await other.click();
  await page.keyboard.type("我正在这里打字", { delay: 250 });
  await page.waitForTimeout(1500);
  await expect(panes(page)).toHaveCount(2);
  await expect(other).toContainText("我正在这里打字");
  await expect(panes(page).filter({ hasNot: page.getByRole("heading", { name: "崩溃", exact: true }) }).getByRole("log", { name: "对话" })).toContainText("从这一格开始");
  await app.close();
});

test("the picture follows the pointer over the screens, and the window opens under it", async () => {
  const { app, page } = await launch();
  await size(app, page, 1000);
  await open(page, "写 hello");
  // The pointer as the system has it (the test's own is the page's only): a place on every display in turn.
  const point = (x: number, y: number) => app.evaluate(({ screen }, p) => void (screen.getCursorScreenPoint = () => p), { x, y });
  const areas = await app.evaluate(({ screen }) => screen.getAllDisplays().map((d) => d.workArea));
  const bounds = (hash: string) => app.evaluate(({ BrowserWindow }, hash) => BrowserWindow.getAllWindows().find((w) => w.webContents.getURL().includes(hash))?.getBounds(), hash);
  await point(areas[0].x + 500, areas[0].y + 100);
  await dragTo(page, await row(page, "崩溃"), [1060, 300]);
  for (const a of areas) {
    for (const [x, y] of [[a.x + 400, a.y + 60], [a.x + 640, a.y + 200]]) {
      await point(x, y);
      await expect.poll(() => bounds("#drag-session")).toMatchObject({ x: x - 161, y: y - 29 });
    }
  }
  const last = areas.at(-1)!;
  const at = { x: last.x + 640, y: last.y + 60 };
  await point(at.x, at.y);
  const opens = app.waitForEvent("window", { predicate: (w) => w.url().includes("#session/") });
  await page.mouse.up();
  await opens;
  const b = (await bounds("#session/"))!;
  expect(b.x).toBeLessThan(at.x);
  expect(b.x + b.width).toBeGreaterThan(at.x);
  expect(b.y).toBeGreaterThanOrEqual(last.y);
  expect(b.y).toBeLessThanOrEqual(at.y);
  expect(b.x + b.width).toBeLessThanOrEqual(last.x + last.width);
  console.log(`displays: ${areas.length}`);
  await app.close();
});

test("the title moves the window, in the main one and in a session's own; a double-click still renames", async () => {
  const { app, page } = await launch();
  await size(app, page, 1000);
  await open(page, "写 hello");
  const own = await dragOut(app, page, await row(page, "崩溃"));
  // The pointer as the system has it; the test's own is the page's only.
  const point = (x: number, y: number) => app.evaluate(({ screen }, p) => void (screen.getCursorScreenPoint = () => p), { x, y });
  for (const [win, title] of [[page, "写 hello"], [own, "崩溃"]] as const) {
    const w = await app.browserWindow(win);
    const bounds = () => w.evaluate((b) => b.getBounds());
    const heading = win.getByRole("heading", { name: title, exact: true });
    await w.evaluate((b) => b.setPosition(b.getBounds().x, 100));
    const from = await bounds();
    await point(500, 300);
    await dragTo(win, heading, [500, 300]);
    await point(460, 340);
    await expect.poll(bounds).toEqual({ ...from, x: from.x - 40, y: from.y + 40 });
    await win.mouse.up();
    // Let go: the pointer moves on alone.
    await point(700, 400);
    await win.waitForTimeout(100);
    expect(await bounds()).toEqual({ ...from, x: from.x - 40, y: from.y + 40 });
    expect(await win.locator(".drag-ghost").count()).toBe(0);
    await heading.dblclick();
    await expect(win.getByTestId("thread-title-input")).toBeVisible();
    await win.keyboard.press("Escape");
  }
  await app.close();
});
