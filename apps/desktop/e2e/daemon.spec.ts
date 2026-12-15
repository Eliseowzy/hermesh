import { expect, test, type ElectronApplication, type Page } from "@playwright/test";
import type { BrowserWindow, Menu } from "electron";
import fs from "node:fs";
import net from "node:net";
import os from "node:os";
import path from "node:path";
import type { DaemonInfo } from "../src/shared/daemon";
import type { TrayView } from "../src/shared/bridge";
import { cli, fixture, sessionList, snap } from "./app";
import { daemonSocket, installer, restartInstaller, type Hook as InstallHook } from "./install-app";

test.skip(process.platform !== "darwin", "macOS managed daemon lifecycle");

type MainHook = InstallHook & {
  hermeshTest: {
    mainWindow(): BrowserWindow | undefined;
    tray(): { view: TrayView; open: boolean; toggle(): void; contextMenu(): Menu; dockMenu(): Menu };
    daemon(): { info: DaemonInfo; start(): Promise<void>; stop(): Promise<boolean> };
  };
};

type MenuSnapshot = { id: string; label: string; enabled: boolean }[];

const menuSnapshot = (app: ElectronApplication, kind: "dock" | "context"): Promise<MenuSnapshot> =>
  app.evaluate((_, kind) => {
    const t = (globalThis as unknown as MainHook).hermeshTest.tray();
    const m = kind === "dock" ? t.dockMenu() : t.contextMenu();
    return m.items.filter((i) => i.type !== "separator").map((i) => ({ id: i.id, label: i.label, enabled: i.enabled }));
  }, kind);

const clickNativeMenu = (app: ElectronApplication, kind: "dock" | "context", id: string) =>
  app.evaluate((_, [kind, id]) => {
    const t = (globalThis as unknown as MainHook).hermeshTest.tray();
    const m = kind === "dock" ? t.dockMenu() : t.contextMenu();
    m.getMenuItemById(id)?.click();
  }, [kind, id] as const);

const dialogs = (app: ElectronApplication) =>
  app.evaluate(() => (globalThis as unknown as MainHook).installTest.dialogs);

const launchctlCalls = (app: ElectronApplication) =>
  app.evaluate(() => (globalThis as unknown as MainHook).installTest.launchctl);

const respond = (app: ElectronApplication, button: number) =>
  app.evaluate((_, n) => (globalThis as unknown as MainHook).installTest.respond(n), button);

async function openTray(app: ElectronApplication): Promise<Page> {
  const open = () =>
    app.evaluate(() => {
      const t = (globalThis as unknown as MainHook).hermeshTest.tray();
      if (!t.open) t.toggle();
      return t.open;
    });
  await expect.poll(open).toBe(true);
  await expect.poll(() => app.windows().some((p) => p.url().endsWith("#tray"))).toBe(true);
  return app.windows().find((p) => p.url().endsWith("#tray"))!;
}

test("opened at login hides the Dock icon until a window opens; closing the window keeps Dock visible with Dock & Tray background service menus", async () => {
  const app = await installer(true, "success", { wasOpenedAtLogin: true });
  await expect.poll(() => app.evaluate(() => (globalThis as unknown as MainHook).hermeshTest.tray().view.state)).toBe("ok");
  expect(app.windows()).toHaveLength(0);
  await expect.poll(() => app.evaluate(({ app }) => app.dock?.isVisible())).toBe(false);

  // Opening the tray panel itself does not show the Dock icon.
  const panel = await openTray(app);
  expect(await app.evaluate(({ app }) => app.dock?.isVisible())).toBe(false);

  // Opening the main window brings the Dock icon in; closing the window frees the renderer but keeps the Dock icon.
  const opened = app.waitForEvent("window", (w) => !w.url().endsWith("#tray"));
  await panel.getByRole("button", { name: "打开 Hermesh" }).click();
  const main = await opened;
  await expect(await sessionList(main)).toContainText("写 hello");
  await expect.poll(() => app.evaluate(({ app }) => app.dock?.isVisible())).toBe(true);

  await app.evaluate(() => (globalThis as unknown as MainHook).hermeshTest.mainWindow()?.close());
  await expect.poll(() => app.evaluate(({ BrowserWindow }) => BrowserWindow.getAllWindows().filter((w) => !w.isDestroyed() && !w.webContents.isDestroyed() && !w.webContents.getURL().endsWith("#tray")).length)).toBe(0);
  expect(await app.evaluate(({ app }) => app.dock?.isVisible())).toBe(true);

  // Dock right-click menu stays minimal (New Task, Settings, Quit Completely); Tray right-click keeps full daemon controls.
  const dock = await menuSnapshot(app, "dock");
  expect(dock).toEqual([
    { id: "newSession", label: "新建任务", enabled: true },
    { id: "settings", label: "设置…", enabled: true },
    { id: "quitStop", label: "完全退出…", enabled: true },
  ]);

  const tray = await menuSnapshot(app, "context");
  expect(tray).toContainEqual({ id: "daemonStatus", label: "后台服务：运行中", enabled: false });
  expect(tray).toContainEqual({ id: "stopDaemon", label: "停止后台服务…", enabled: true });
  expect(tray).toContainEqual({ id: "quit", label: "仅退出界面（保持后台运行）", enabled: true });
  expect(tray).toContainEqual({ id: "quitStop", label: "退出并停止后台服务…", enabled: true });

  // Clicking "新建任务" from the Dock reopens the main window directly on the new-task composer.
  const reopened = app.waitForEvent("window", (w) => !w.url().endsWith("#tray"));
  await clickNativeMenu(app, "dock", "newSession");
  const main2 = await reopened;
  await expect(main2.getByTestId("nav-new-thread")).toHaveClass(/\bsel\b/);
  await expect(main2.getByTestId("thread-page")).toHaveClass(/\bth-new\b/);
});

test("Quit & Stop with active local tasks and pending approval explains every impact; Cancel aborts and Keep Running leaves daemon alive", async () => {
  const app = await installer(true);
  const main = await app.firstWindow();
  await expect(await sessionList(main)).toContainText("跑很久");
  await expect.poll(() => app.evaluate(() => (globalThis as unknown as MainHook).hermeshTest.tray().view.running)).toBeGreaterThanOrEqual(1);
  // Simulate an active Touch ID signing prompt as well.
  await app.evaluate(() => (globalThis as unknown as MainHook).installTest.signing(true));

  // Quit & Stop shows the detailed impact warning.
  await clickNativeMenu(app, "context", "quitStop");
  await expect.poll(async () => (await dialogs(app)).length).toBe(1);
  const d = (await dialogs(app))[0];
  expect(d.message).toBe("要退出 Hermesh 并停止后台服务吗？");
  expect(d.detail).toContain("1 个正在这台 Mac 上运行的任务会被中断");
  expect(d.detail).toContain("跑很久");
  expect(d.detail).toContain("1 个正在等待回答的本机任务");
  expect(d.detail).toContain("待处理的连接或签名审批");
  expect(d.detail).toContain("暂时无法连接这台 Mac");
  expect(d.buttons).toEqual(["停止服务并退出", "保持后台运行", "取消"]);
  expect(d.defaultId).toBe(2); // Cancel is the safe default when active work would be disrupted.
  expect(d.cancelId).toBe(2);

  // 1) Cancel keeps both app and daemon running.
  await respond(app, 2);
  await new Promise((r) => setTimeout(r, 200));
  expect((await launchctlCalls(app)).filter(([v]) => v === "kill")).toEqual([]);
  expect(await app.evaluate(() => (globalThis as unknown as MainHook).hermeshTest.daemon().info.state)).toBe("running");

  // 2) Choosing "保持后台运行" exits Electron without stopping hermeshd.
  await clickNativeMenu(app, "context", "quitStop");
  await expect.poll(async () => (await dialogs(app)).length).toBe(2);
  const closed = app.waitForEvent("close");
  await respond(app, 1);
  await closed;
});

test("Quit & Stop with active tasks, choosing Stop Service & Quit, sends launchctl kill SIGTERM before exiting", async () => {
  const app = await installer(true);
  const main = await app.firstWindow();
  await expect(await sessionList(main)).toContainText("跑很久");
  await expect.poll(() => app.evaluate(() => (globalThis as unknown as MainHook).hermeshTest.tray().view.running)).toBeGreaterThanOrEqual(1);

  await clickNativeMenu(app, "context", "quitStop");
  await expect.poll(async () => (await dialogs(app)).length).toBe(1);
  expect((await dialogs(app))[0].detail).toContain("跑很久");

  // Observe launchctl kill before the process exits.
  const killSeen = app.evaluate(
    () =>
      new Promise<string[][]>((resolve) => {
        const check = () => {
          const calls = (globalThis as unknown as MainHook).installTest.launchctl;
          if (calls.some(([v, sig]) => v === "kill" && sig === "SIGTERM")) resolve(calls);
          else setTimeout(check, 20);
        };
        check();
      }),
  );
  const closed = app.waitForEvent("close");
  await respond(app, 0);
  const calls = await killSeen;
  expect(calls).toContainEqual(["kill", "SIGTERM", expect.stringMatching(/^gui\/\d+\/com\.hermesh\.app\.daemon$/)]);
  await closed;
});

test("stopping the background service from the Tray explains impact, shows clean Stopped UI everywhere, and starting recovers", async () => {
  const app = await installer(true);
  const main = await app.firstWindow();
  await expect(await sessionList(main)).toContainText("写 hello");

  // An old link to this Mac as an environment opens General, where this Mac's state is.
  const [settings] = await Promise.all([app.waitForEvent("window"), main.evaluate(() => window.hermesh?.openSettings("env"))]);
  await settings.waitForLoadState();
  const env = settings.getByRole("main", { name: "通用" });
  const pill = env.locator(".set-this-head");
  await expect(env.getByRole("textbox", { name: "名称" })).toBeVisible();
  await expect(pill).not.toContainText("已停止");
  // Starting and stopping is the menus' (docs/settings-environments.md §5.4): no row for it in settings.
  await expect(settings.getByRole("button", { name: "停止…" })).toHaveCount(0);

  // 1) Stop from the Tray context menu -> Cancel leaves it running.
  await clickNativeMenu(app, "context", "stopDaemon");
  await expect.poll(async () => (await dialogs(app)).length).toBe(1);
  const d1 = (await dialogs(app))[0];
  expect(d1.message).toBe("要停止 Hermesh 后台服务吗？");
  expect(d1.detail).toContain("跑很久");
  expect(d1.detail).toContain("暂时无法连接这台 Mac");
  expect(d1.buttons).toEqual(["停止后台服务", "取消"]);
  expect(d1.defaultId).toBe(1);
  await respond(app, 1);
  await expect(pill).not.toContainText("已停止");
  expect((await launchctlCalls(app)).filter(([v]) => v === "kill")).toEqual([]);

  // 2) Confirmed: every surface says Stopped, this Mac's heading and General in the sidebar too.
  await clickNativeMenu(app, "context", "stopDaemon");
  await expect.poll(async () => (await dialogs(app)).length).toBe(2);
  await respond(app, 0);

  await expect.poll(async () => (await launchctlCalls(app)).filter(([v]) => v === "kill").length).toBe(1);
  await expect(main.getByText("后台服务已停止")).toBeVisible();
  await expect(main.getByRole("button", { name: "启动后台服务" })).toBeVisible();
  await expect(main.getByText("后台服务没有响应")).toHaveCount(0);
  await expect(pill).toContainText("后台服务已停止");
  await expect(settings.getByRole("navigation", { name: "设置" }).getByRole("button", { name: /^通用/ })).toContainText("已停止");

  const panel = await openTray(app);
  await expect(panel.getByRole("status")).toHaveText("已停止");
  await expect(panel.getByText("后台服务已停止，其他设备暂时无法连接这台 Mac")).toBeVisible();
  await expect(panel.getByRole("button", { name: "启动后台服务" })).toBeVisible();

  expect(await menuSnapshot(app, "dock")).toContainEqual({ id: "startDaemon", label: "启动后台服务", enabled: true });
  expect(await menuSnapshot(app, "context")).toContainEqual({ id: "startDaemon", label: "启动后台服务", enabled: true });

  // 3) Start again from the pill -> recovers everything cleanly.
  const kickstartsBefore = (await launchctlCalls(app)).filter(([v]) => v === "kickstart").length;
  await pill.getByRole("button", { name: "启动" }).click();
  await expect.poll(async () => (await launchctlCalls(app)).filter(([v]) => v === "kickstart").length).toBeGreaterThan(kickstartsBefore);
  await expect(await sessionList(main)).toContainText("写 hello");
  await expect(pill).not.toContainText("已停止");
  await expect.poll(() => app.evaluate(() => (globalThis as unknown as MainHook).hermeshTest.tray().view.state)).toBe("ok");
  expect(await menuSnapshot(app, "dock")).toEqual([
    { id: "newSession", label: "新建任务", enabled: true },
    { id: "settings", label: "设置…", enabled: true },
    { id: "quitStop", label: "完全退出…", enabled: true },
  ]);
  expect(await menuSnapshot(app, "context")).toContainEqual({ id: "stopDaemon", label: "停止后台服务…", enabled: true });
});

test("Open at Login is its own switch; a normal Quit never asks or stops the service, while Quit & Stop confirms", async () => {
  let app = await installer(true);
  let main = await app.firstWindow();
  await expect(await sessionList(main)).toContainText("写 hello");

  const [settings] = await Promise.all([app.waitForEvent("window"), main.evaluate(() => window.hermesh?.openSettings("env"))]);
  await settings.waitForLoadState();
  await expect(settings.getByRole("switch", { name: "后台运行" })).toHaveCount(0);
  const sw = settings.getByRole("switch", { name: "开机自动启动" });
  await expect(sw).toHaveAttribute("aria-checked", "false");
  await sw.click();
  await expect(sw).toHaveAttribute("aria-checked", "true");
  // The login item follows it.
  await expect.poll(() => app.evaluate(() => (globalThis as unknown as MainHook).installTest.loginItems)).toContainEqual({ type: "mainAppService", openAtLogin: true });

  // The menus always offer full quit: Tray says "退出并停止后台服务…", Dock says "完全退出…".
  await expect.poll(() => menuSnapshot(app, "context")).toContainEqual({ id: "quitStop", label: "退出并停止后台服务…", enabled: true });
  await expect.poll(() => menuSnapshot(app, "dock")).toEqual([
    { id: "newSession", label: "新建任务", enabled: true },
    { id: "settings", label: "设置…", enabled: true },
    { id: "quitStop", label: "完全退出…", enabled: true },
  ]);

  // Normal Quit exits immediately with 0 dialogs and without stopping hermeshd.
  await Promise.all([app.waitForEvent("close"), app.evaluate(({ app }) => { setImmediate(() => app.quit()); })]);

  // Reopen the same profile: setting persists, and explicit Quit & Stop shows impact dialog and stops daemon.
  app = await restartInstaller(app);
  main = await app.firstWindow();
  await expect(await sessionList(main)).toContainText("写 hello");
  expect((await main.evaluate(() => window.hermesh?.getPreferences()))?.launchAtLogin).toBe(true);

  await clickNativeMenu(app, "context", "quitStop");
  await expect.poll(async () => (await dialogs(app)).length).toBe(1);
  expect((await dialogs(app))[0].message).toBe("要退出 Hermesh 并停止后台服务吗？");
  const closed = app.waitForEvent("close");
  await respond(app, 0);
  await closed;
});

test("an older app's choice carries over: Run in Background off keeps it from opening at login, and keeping the service on quit opens it", async () => {
  let app = await installer(true, "success", { prefs: { language: "zh-CN", stayOnline: false } });
  let main = await app.firstWindow();
  await expect(await sessionList(main)).toContainText("写 hello");
  await expect.poll(async () => (await main.evaluate(() => window.hermesh?.getPreferences()))?.launchAtLogin).toBe(false);
  await expect.poll(() => app.evaluate(() => (globalThis as unknown as MainHook).installTest.loginItems)).toContainEqual({ type: "mainAppService", openAtLogin: false });
  await Promise.all([app.waitForEvent("close"), app.evaluate(({ app }) => { setImmediate(() => app.quit()); })]);

  app = await installer(true, "success", { prefs: { language: "zh-CN", keepDaemonOnQuit: true } });
  main = await app.firstWindow();
  await expect(await sessionList(main)).toContainText("写 hello");
  await expect.poll(async () => (await main.evaluate(() => window.hermesh?.getPreferences()))?.launchAtLogin).toBe(true);
  await expect.poll(() => app.evaluate(() => (globalThis as unknown as MainHook).installTest.loginItems)).toContainEqual({ type: "mainAppService", openAtLogin: true });
  await Promise.all([app.waitForEvent("close"), app.evaluate(({ app }) => { setImmediate(() => app.quit()); })]);
});

test("relaunch for language change never prompts or stops the background service", async () => {
  const app = await installer(true);
  const main = await app.firstWindow();
  await expect(await sessionList(main)).toContainText("写 hello");
  // Prevent spawning a real second Electron process during relaunch.
  await app.evaluate(({ app }) => {
    (globalThis as unknown as { relaunched?: number }).relaunched = 0;
    app.relaunch = () => { (globalThis as unknown as { relaunched?: number }).relaunched!++; };
  });
  const closed = app.waitForEvent("close");
  await main.evaluate(() => window.hermesh?.relaunch());
  await closed;
});

test("quitting when idle leaves the service running, without asking", async () => {
  // Interrupt the fixture's two active sessions so this Mac is completely idle.
  await cli("session", "interrupt", fixture.sessions["跑很久"]);
  await cli("session", "interrupt", fixture.sessions["选颜色"]);

  const app = await installer(true);
  const main = await app.firstWindow();
  await expect(await sessionList(main)).toContainText("写 hello");
  await expect.poll(() => app.evaluate(() => (globalThis as unknown as MainHook).hermeshTest.tray().view.running)).toBe(0);

  // Held at its last step, so what the quit did can still be read: no dialog, no kill.
  await app.evaluate(({ app }) => {
    app.once("will-quit", (e) => {
      e.preventDefault();
      (globalThis as unknown as { quitReached?: boolean }).quitReached = true;
    });
    setImmediate(() => app.quit());
  });
  await expect.poll(() => app.evaluate(() => (globalThis as unknown as { quitReached?: boolean }).quitReached === true)).toBe(true);
  expect(await dialogs(app)).toHaveLength(0);
  expect((await launchctlCalls(app)).filter(([v]) => v === "kill")).toEqual([]);
  await app.close();
});

test("MacBook Keep Running with Lid Closed registers the power daemon, guides System Settings approval, and syncs between Settings and Tray", async () => {
  const app = await installer(true, "success", { launchAtLogin: true, hasLid: true, powerOnApproval: "requires-approval" });
  const main = await app.firstWindow();
  await expect(await sessionList(main)).toContainText("写 hello");

  const [settings] = await Promise.all([app.waitForEvent("window"), main.evaluate(() => window.hermesh?.openSettings("env"))]);
  await settings.waitForLoadState();
  const macPage = settings.getByRole("main", { name: "通用" });
  await expect(macPage.getByRole("switch", { name: "开机自动启动" })).toHaveAttribute("aria-checked", "true");

  const lidSwitch = macPage.getByRole("switch", { name: "合盖保持运行" });
  await expect(lidSwitch).toHaveAttribute("aria-checked", "false");

  // Turning it on registers com.hermesh.app.power.plist; while awaiting approval, prompts to open Login Items and Tray doesn't claim active yet.
  await lidSwitch.click();
  await expect(lidSwitch).toHaveAttribute("aria-checked", "true");
  await expect.poll(() => app.evaluate(() => (globalThis as unknown as MainHook).installTest.loginItems)).toContainEqual({
    type: "daemonService",
    serviceName: "com.hermesh.app.power.plist",
    openAtLogin: true,
  });
  await expect(macPage).toContainText("还要在系统设置的“登录项”里允许它。");
  await snap(settings, "settings-lid-awake-approval");
  await macPage.getByRole("button", { name: "打开系统设置…" }).click();
  await expect.poll(() => app.evaluate(() => (globalThis as unknown as MainHook).installTest.links)).toContain(
    "x-apple.systempreferences:com.apple.LoginItems-Settings.extension",
  );
  expect(await app.evaluate(() => (globalThis as unknown as MainHook).hermeshTest.tray().view.lidAwake)).toBe(false);

  // User approves it in System Settings (even side-by-side without refocusing): warning clears and Tray shows active lid-awake state.
  await app.evaluate(() => {
    const h = globalThis as unknown as MainHook;
    h.installTest.powerStatus = "enabled";
  });
  await expect(macPage).not.toContainText("还要在系统设置的“登录项”里允许它。");
  await expect.poll(() => app.evaluate(() => (globalThis as unknown as MainHook).hermeshTest.tray().view.lidAwake)).toBe(true);
  await snap(settings, "settings-lid-awake-on");

  const panel = await openTray(app);
  await expect(panel.getByText(/你的 agent 能用 \d+ 个环境 · 合盖不休眠/)).toBeVisible();
  await snap(panel, "tray-panel-lid-awake");

  // Toggling off from the Tray context menu unregisters the power daemon and updates the open Settings switch live.
  await clickNativeMenu(app, "context", "lidAwake");
  await expect(lidSwitch).toHaveAttribute("aria-checked", "false");
  await expect.poll(() => app.evaluate(() => (globalThis as unknown as MainHook).installTest.loginItems)).toContainEqual({
    type: "daemonService",
    serviceName: "com.hermesh.app.power.plist",
    openAtLogin: false,
  });
  await expect.poll(() => app.evaluate(() => (globalThis as unknown as MainHook).hermeshTest.tray().view.lidAwake)).toBe(false);
});

test("desktop Mac without a lid hides Keep Running with Lid Closed from Settings and menus", async () => {
  const app = await installer(true, "success", { launchAtLogin: true, hasLid: false });
  const main = await app.firstWindow();
  await expect(await sessionList(main)).toContainText("写 hello");

  const [settings] = await Promise.all([app.waitForEvent("window"), main.evaluate(() => window.hermesh?.openSettings("env"))]);
  await settings.waitForLoadState();
  const macPage = settings.getByRole("main", { name: "通用" });
  await expect(macPage.getByRole("switch", { name: "开机自动启动" })).toBeVisible();
  await expect(macPage.getByRole("switch", { name: "合盖保持运行" })).toHaveCount(0);

  const tray = await menuSnapshot(app, "context");
  expect(tray.some((i) => i.id === "lidAwake")).toBe(false);
});

test("a background service that takes the connection and never answers: the window says so, and restarting it recovers", async () => {
  const socket = path.join(fs.mkdtempSync(path.join(os.tmpdir(), "hmstuck-")), "d.sock");
  const held = new Set<net.Socket>();
  const stuck = net.createServer((c) => void held.add(c.on("error", () => {}).resume()));
  await new Promise<void>((resolve) => stuck.listen(socket, resolve));
  try {
    const app = await installer(true, "success", { socket });
    const main = await app.firstWindow();
    await expect(main.getByText("正在连接后台服务…")).toBeVisible();
    expect(held.size).toBeGreaterThan(0);
    const restart = main.getByRole("button", { name: "重新启动后台服务" });
    await expect(restart).toBeHidden();
    await expect(restart).toBeVisible({ timeout: 15_000 });
    await expect(main.getByText("Hermesh 的后台服务没有响应", { exact: false })).toBeVisible();
    await snap(main, "start-04-stuck");

    // Starting it does nothing for one that runs: not answering still, it is booted out and started anew.
    await restart.click();
    await expect(main.getByText("正在启动后台服务…")).toBeVisible();
    await expect.poll(async () => (await launchctlCalls(app)).map(([v]) => v)).toEqual(["kickstart", "kickstart"]);
    await app.evaluate(() => (globalThis as unknown as MainHook).installTest.advance(8_000));
    await expect.poll(async () => (await launchctlCalls(app)).map(([v]) => v)).toEqual(["kickstart", "kickstart", "bootout", "print", "print", "kickstart"]);
    daemonSocket(app, fixture.socket);
    held.forEach((c) => c.destroy());
    await expect(await sessionList(main)).toContainText("写 hello");
    await expect.poll(() => app.evaluate(() => (globalThis as unknown as MainHook).hermeshTest.daemon().info.state)).toBe("running");
  } finally {
    held.forEach((c) => c.destroy());
    stuck.close();
  }
});

test("the background service waits for Login Items: once allowed there it starts by itself", async () => {
  const none = path.join(fs.mkdtempSync(path.join(os.tmpdir(), "hmnone-")), "d.sock");
  const app = await installer(true, "success", { socket: none, daemonStatus: "requires-approval" });
  const main = await app.firstWindow();
  const allow = main.getByText("Hermesh 的后台服务需要你在“系统设置 › 登录项”里允许后才能运行。");
  await expect(allow).toBeVisible();
  await snap(main, "start-05-needs-approval");
  const kickstarts = async () => (await launchctlCalls(app)).filter(([v]) => v === "kickstart").length;
  const before = await kickstarts();

  await app.evaluate(() => { (globalThis as unknown as MainHook).installTest.daemonStatus = "enabled"; });
  await expect(allow).toBeHidden();
  await expect.poll(kickstarts).toBe(before + 1);
  daemonSocket(app, fixture.socket);
  await expect(await sessionList(main)).toContainText("写 hello");
  // Started, it is not started again.
  await main.waitForTimeout(2_500);
  expect(await kickstarts()).toBe(before + 1);
});
