import { expect, test, type ElectronApplication } from "@playwright/test";
import type { BrowserWindow } from "electron";
import type { TrayView } from "../src/shared/bridge";
import { cli, fixture, launch, onMac, snap, sessionList } from "./app";

// The native shell: the app menu, the menu bar panel and notifications, as
// the person uses them. Menu items are clicked through Electron's own menu
// objects (the real items, with their real handlers).

type Item = { label: string; sublabel: string; enabled: boolean; checked: boolean };
type Hook = {
  mainWindow(): BrowserWindow | undefined;
  tray(): { view: TrayView; open: boolean; badge: boolean; toggle(): void };
  notifications(): { id: string; title: string; subtitle: string; body: string; click(): void }[];
};
const menuItem = (app: ElectronApplication, id: string) =>
  app.evaluate(({ Menu }, id): Item | null => {
    const i = Menu.getApplicationMenu()?.getMenuItemById(id);
    return i ? { label: i.label, sublabel: i.sublabel, enabled: i.enabled, checked: i.checked } : null;
  }, id);

const clickMenu = (app: ElectronApplication, id: string) =>
  app.evaluate(({ Menu }, id) => {
    Menu.getApplicationMenu()?.getMenuItemById(id)?.click();
  }, id);

const tray = (app: ElectronApplication) =>
  app.evaluate(() => {
    const t = (globalThis as unknown as { hermeshTest: Hook }).hermeshTest.tray();
    return { view: t.view, open: t.open, badge: t.badge };
  });

test("the app menu drives the main window", async () => {
  const { app, page } = await launch();
  // The session list's column, opened again where a step left it (docs/her-team.md §14.2).
  const row = async (title: string) => (await sessionList(page)).getByRole("listitem").filter({ hasText: title });
  await (await row("写 hello")).click();
  await expect(page.getByRole("heading", { name: "写 hello" })).toBeVisible();
  await expect.poll(() => menuItem(app, "overview")).toMatchObject({ checked: false, enabled: true });

  // 显示 → 概览 (⌘1)
  await clickMenu(app, "overview");
  await expect(page.getByRole("heading", { name: "概览", level: 1 })).toBeVisible();
  await expect.poll(() => menuItem(app, "overview")).toMatchObject({ checked: true });

  // ⌘K: the search palette
  await clickMenu(app, "search");
  await expect(page.getByRole("dialog", { name: "搜索任务" })).toBeVisible();
  await page.keyboard.press("Escape");
  await expect(page.getByRole("dialog", { name: "搜索任务" })).toHaveCount(0);

  // 显示 → 隐藏边栏 / 显示边栏 (⌃⌘S)
  await clickMenu(app, "toggleSidebar");
  await expect(page.getByRole("button", { name: "显示边栏" })).toBeVisible();
  await expect.poll(() => menuItem(app, "toggleSidebar")).toMatchObject({ label: "显示边栏" });
  await expect(page.getByRole("complementary", { name: "边栏" })).toHaveCount(0);
  await clickMenu(app, "toggleSidebar");
  await expect(page.getByRole("button", { name: "隐藏边栏" })).toBeVisible();
  await expect.poll(() => menuItem(app, "toggleSidebar")).toMatchObject({ label: "隐藏边栏" });

  // A session waiting on a question: 回答问题 yes, 归档 no.
  await (await row("选颜色")).click();
  await expect.poll(() => menuItem(app, "answer")).toMatchObject({ enabled: true });
  expect(await menuItem(app, "archive")).toMatchObject({ enabled: false });
  expect(await menuItem(app, "interrupt")).toMatchObject({ enabled: true });
  await clickMenu(app, "answer");
  await expect(page.getByRole("group", { name: "问题" }).locator(":focus")).toHaveCount(1);

  // The conversation is the only view: no 对话 / 改动 items.
  expect(await menuItem(app, "chatTab")).toBeNull();
  expect(await menuItem(app, "diffTab")).toBeNull();
  expect(await menuItem(app, "viewDiff")).toBeNull();

  // A finished session: 归档 (⌘E), then 编辑 → 撤销 (⌘Z) brings it back.
  await (await row("写 hello")).click();
  await expect.poll(() => menuItem(app, "archive")).toMatchObject({ enabled: true });
  expect(await menuItem(app, "answer")).toMatchObject({ enabled: false });
  await clickMenu(app, "archive");
  await expect(page.getByRole("status")).toContainText("已归档「写 hello」");
  await expect(await row("写 hello")).toHaveCount(0);
  await expect.poll(() => menuItem(app, "unarchive")).toMatchObject({ enabled: true });
  await snap(page, "menu-archived");
  await clickMenu(app, "undo");
  await expect(await row("写 hello")).toHaveCount(1);
  await expect.poll(() => menuItem(app, "archive")).toMatchObject({ enabled: true });
  // Brought back on the machine too, not only in the list, before the app goes: the tests after it list it.
  const helloStatus = async () => (JSON.parse(await cli("session", "get", fixture.sessions["写 hello"], "-o", "json")) as { session: { status: string } }).session.status;
  await expect.poll(helloStatus, { timeout: 15_000 }).not.toBe("archived");
  await app.close();
});

test("the menu bar panel counts what needs the owner and what runs; a count opens the first one", async () => {
  const { app, page } = await launch();
  const pairings = await page.evaluate(() =>
    fetch("app://hermesh/api/hermesh.local.v1.LocalService/ListPairingRequests", { method: "POST", headers: { "content-type": "application/json" }, body: "{}" })
      .then((r) => r.json())
      .then((r: { pairings?: unknown[] }) => r.pairings?.length ?? 0),
  );
  // A question and two failures, and every pairing request; one running.
  await expect.poll(async () => (await tray(app)).view).toMatchObject({ state: "ok", online: 1, attention: 3 + pairings, running: 1 });
  expect((await tray(app)).badge).toBe(true);

  // The icon opens the panel under it.
  const [win] = await Promise.all([
    app.waitForEvent("window", (w) => w.url().endsWith("#tray")),
    app.evaluate(() => (globalThis as unknown as { hermeshTest: Hook }).hermeshTest.tray().toggle()),
  ]);
  // Another app taking focus closes it, as a menu bar panel does (the specs run side by side): opened again then.
  const toggle = () => app.evaluate(() => (globalThis as unknown as { hermeshTest: Hook }).hermeshTest.tray().toggle());
  await expect.poll(async () => (await tray(app)).open || (await toggle(), false)).toBe(true);
  await expect(win.getByRole("status")).toHaveText("正常");
  await expect(win.getByText("你的 agent 能用 1 个环境")).toBeVisible();
  await expect(win.getByRole("button", { name: `需要处理 ${3 + pairings}` })).toBeVisible();
  await expect(win.getByRole("button", { name: "进行中 1" })).toBeVisible();
  await expect(win.getByRole("button", { name: "设置" })).toBeVisible();
  await expect(win.getByRole("button", { name: "退出 Hermesh" })).toBeVisible();
  await snap(win, "tray-panel");

  // 需要处理 opens the first thing waiting: a pairing request, else the question.
  await win.getByRole("button", { name: /^需要处理/ }).click();
  await expect.poll(async () => (await tray(app)).open).toBe(false);
  if (pairings) await expect(page.getByRole("dialog")).toBeVisible();
  else await expect(page.getByRole("heading", { name: "选颜色" })).toBeVisible();
  await page.keyboard.press("Escape");

  // 进行中 opens the running one.
  await app.evaluate(() => (globalThis as unknown as { hermeshTest: Hook }).hermeshTest.tray().toggle());
  await win.getByRole("button", { name: "进行中 1" }).click();
  await expect(page.getByRole("heading", { name: "跑很久" })).toBeVisible();

  // 通用's switch takes the dot off the icon.
  await page.evaluate(() => window.hermesh?.setPreferences({ menuBadge: false }));
  await expect.poll(async () => (await tray(app)).badge).toBe(false);
  expect(await page.evaluate(() => window.hermesh?.getPreferences())).toMatchObject({ menuBadge: false, notifyQuestion: true, notifyResult: true });
  await app.close();
});

test("a question notifies, and the notification opens its session", async () => {
  const { app, page } = await launch();
  const posted = () =>
    app.evaluate(() => (globalThis as unknown as { hermeshTest: Hook }).hermeshTest.notifications().map((n) => ({ id: n.id, title: n.title, subtitle: n.subtitle, body: n.body })));
  // The app has just started (as after a restart, which takes its old
  // notifications away): the question still waiting is notified again; the
  // sessions that failed before are no news.
  const waiting = fixture.sessions["选颜色"];
  await expect.poll(posted).toEqual([{ id: `session-question-${waiting}`, title: "等你回答", subtitle: "选颜色", body: "选哪个颜色" }]);

  // The agent asks something new. (In the archived session, brought back for
  // this and archived again after: a new session would change the counts
  // other tests rely on.)
  const id = fixture.sessions["归档的"];
  await cli("session", "unarchive", id);
  try {
    await cli("session", "send", id, "--message", "ask 要继续吗|是,否");
    await expect.poll(posted, { timeout: 30_000 }).toContainEqual({ id: `session-question-${id}`, title: "等你回答", subtitle: "归档的", body: "要继续吗" });
    // Clicking it opens the session (the person clicks the banner).
    await app.evaluate((_e, id) => {
      const hook = (globalThis as unknown as { hermeshTest: Hook }).hermeshTest;
      hook.notifications().find((n) => n.id === `session-question-${id}`)?.click();
    }, id);
    await expect(page.getByRole("heading", { name: "归档的" })).toBeVisible();
    await expect(page.getByRole("group", { name: "问题" })).toContainText("要继续吗");
  } finally {
    await cli("session", "interrupt", id).catch(() => "");
    await expect.poll(() => cli("session", "archive", id).then(() => true, () => false)).toBe(true);
    // Once interrupted/archived, its stale question notification is withdrawn automatically.
    await expect.poll(async () => (await posted()).map((n) => n.id)).not.toContain(`session-question-${id}`);
  }
  await app.close();
});

test("closing the window keeps Hermesh running without a renderer while keeping the Dock icon visible on macOS", async () => {
  const { app, page } = await launch();
  await expect((await sessionList(page))).toContainText("写 hello");
  const memory = async () => {
    const metrics = await app.evaluate(({ app }) => app.getAppMetrics().map((m) => ({ type: m.type, kb: m.memory.workingSetSize })));
    const mb = (kb: number) => Math.round(kb / 1024);
    return `${mb(metrics.reduce((n, m) => n + m.kb, 0))} MB (${metrics.map((m) => `${m.type} ${mb(m.kb)}`).join(", ")})`;
  };
  console.log(`memory with the window open: ${await memory()}`);
  await app.evaluate(() => (globalThis as unknown as { hermeshTest: Hook }).hermeshTest.mainWindow()?.close());
  await expect.poll(() => app.evaluate(({ app }) => app.getAppMetrics().filter((m) => m.type === "Tab").length)).toBe(0);
  // On macOS the Dock icon stays visible so the user knows Hermesh is still running and can right-click it.
  if (onMac) await expect.poll(() => app.evaluate(({ app }) => app.dock?.isVisible())).toBe(true);

  // Idle: let the closed renderer's memory go back.
  await new Promise((r) => setTimeout(r, 5000));
  console.log(`idle memory with the window closed: ${await memory()}`);

  // The menu bar panel opens the main window again.
  const [panel] = await Promise.all([
    app.waitForEvent("window", (w) => w.url().endsWith("#tray")),
    app.evaluate(() => (globalThis as unknown as { hermeshTest: Hook }).hermeshTest.tray().toggle()),
  ]);
  const opened = app.waitForEvent("window", (w) => !w.url().endsWith("#tray"));
  await panel.getByRole("button", { name: "打开 Hermesh" }).click();
  const again = await opened;
  await expect((await sessionList(again))).toContainText("写 hello");
  if (onMac) await expect.poll(() => app.evaluate(({ app }) => app.dock?.isVisible())).toBe(true);
  await app.close();
});

test("a session an agent starts notifies, once switched on", async () => {
  const { app, page } = await launch();
  expect(await page.evaluate(() => window.hermesh?.getPreferences())).toMatchObject({ notifyStarted: false });
  await page.evaluate(() => window.hermesh?.setPreferences({ notifyStarted: true }));
  const posted = () =>
    app.evaluate(() => (globalThis as unknown as { hermeshTest: Hook }).hermeshTest.notifications().map((n) => ({ id: n.id, title: n.title, subtitle: n.subtitle, body: n.body })));
  // The sessions from before the app started are no news.
  await expect.poll(posted).toEqual([{ id: `session-question-${fixture.sessions["选颜色"]}`, title: "等你回答", subtitle: "选颜色", body: "选哪个颜色" }]);

  const start = async (title: string) => JSON.parse(await cli("session", "start", "--project", "demo", "--agent", "gemini", "--title", title, "--prompt", "say 好", "--wait", "-o", "json")).session.session_id as string;
  const started: string[] = [];
  try {
    const id = await start("新会话通知");
    started.push(id);
    await expect.poll(posted).toContainEqual({ id: `session-started-${id}`, title: "新任务 · bot 发起", subtitle: "新会话通知", body: "" });
    await expect.poll(posted).toContainEqual(expect.objectContaining({ id: `session-turnDone-${id}`, title: "已完成", subtitle: "新会话通知", body: "好" }));
    // Clicking it opens the session.
    await app.evaluate((_e, id) => {
      const hook = (globalThis as unknown as { hermeshTest: Hook }).hermeshTest;
      hook.notifications().find((n) => n.id === `session-started-${id}`)?.click();
    }, id);
    await expect(page.getByRole("heading", { name: "新会话通知" })).toBeVisible();

    // A second turn advances the transcript in the focused session without replacing its notification.
    await app.evaluate(() => { (globalThis as unknown as { hermeshTest: Hook }).hermeshTest.mainWindow()!.isFocused = () => true; });
    await cli("session", "send", id, "--message", "say 已经看到的回复", "--wait");
    await expect(page.getByText("已经看到的回复", { exact: true }).last()).toBeVisible();
    expect((await posted()).find((n) => n.id === `session-turnDone-${id}`)?.body).toBe("好");

    // A turn the owner sent, finished while they look elsewhere: the reply, then what they sent.
    const input = page.getByTestId("thread-composer-input");
    await input.fill("sleep 3s\nsay 收到了");
    await input.press("Enter");
    await app.evaluate(() => { (globalThis as unknown as { hermeshTest: Hook }).hermeshTest.mainWindow()!.isFocused = () => false; });
    await expect.poll(posted, { timeout: 30_000 }).toContainEqual({ id: `session-turnDone-${id}`, title: "已完成", subtitle: "新会话通知", body: "收到了\n你：sleep 3s say 收到了" });

    // 通用's switch turns them off: the next one only shows in the list.
    await page.evaluate(() => window.hermesh?.setPreferences({ notifyStarted: false }));
    const quiet = await start("不通知的会话");
    started.push(quiet);
    await expect((await sessionList(page))).toContainText("不通知的会话");
    expect((await posted()).map((n) => n.id)).not.toContain(`session-started-${quiet}`);
  } finally {
    for (const id of started) await cli("session", "archive", id).catch(() => "");
  }
  await app.close();
});

test("a finished turn is read after a look at it, here or on another device", async () => {
  const { app, page } = await launch();
  const posted = () =>
    app.evaluate(() => (globalThis as unknown as { hermeshTest: Hook }).hermeshTest.notifications().map((n) => n.id));
  const focus = (on: boolean) => app.evaluate((_e, on) => {
    const win = (globalThis as unknown as { hermeshTest: Hook }).hermeshTest.mainWindow()!;
    win.isFocused = () => on;
    win.webContents.send("window-focus", on);
  }, on);
  const api = (method: string, body: Record<string, unknown>) =>
    page.evaluate(async ([m, b]) => {
      const r = await fetch(`app://hermesh/api/hermesh.session.v1.SessionService/${m}`, { method: "POST", headers: { "content-type": "application/json" }, body: JSON.stringify(b) });
      return r.json();
    }, [method, body] as const);
  const id = JSON.parse(await cli("session", "start", "--project", "demo", "--agent", "gemini", "--title", "看过没有", "--prompt", "say 一", "--wait", "-o", "json")).session.session_id as string;
  const seen = async () => (await api("GetSession", { sessionId: id })).projection.session.seenTurns ?? 0;
  const done = `session-turnDone-${id}`;
  try {
    await expect.poll(posted).toContain(done);
    expect(await seen()).toBe(0);

    // Opened in the window in front: read, and its notification is gone.
    await focus(true);
    await (await sessionList(page)).getByRole("listitem").filter({ hasText: "看过没有" }).click();
    await expect.poll(seen).toBe(1);
    await expect.poll(posted).not.toContain(done);

    // Left open, the next turn is not read until the owner does something there.
    await cli("session", "send", id, "--message", "say 二", "--wait");
    await expect(page.getByText("二", { exact: true }).last()).toBeVisible();
    await new Promise((r) => setTimeout(r, 2000));
    expect(await seen()).toBe(1);
    await page.mouse.move(400, 300);
    await page.mouse.move(420, 320);
    await expect.poll(seen).toBe(2);

    // Read on another device: the notification here goes too.
    await focus(false);
    await cli("session", "send", id, "--message", "say 三", "--wait");
    await expect.poll(posted).toContain(done);
    await api("MarkSessionsSeen", { sessions: [{ sessionId: id, turns: 3 }] });
    await expect.poll(posted).not.toContain(done);
  } finally {
    await cli("session", "archive", id).catch(() => "");
  }
  await app.close();
});
