import { createClient } from "@connectrpc/connect";
import { createConnectTransport } from "@connectrpc/connect-node";
import { LocalService } from "@hermesh/proto/local";
import type { BotResult } from "@hermesh/her-protocol";
import { expect, test } from "@playwright/test";
import type { BrowserWindow } from "electron";
import { fixture, launch, navTo, openWork, thisComputer } from "./app";

type Hook = {
  mainWindow(): BrowserWindow;
  notifications(): { id: string; body: string }[];
  tray(): { view: { state: string } };
  perfSnapshot(opts?: { windowMs?: number }): Promise<{ countersAfter: { watchReconnects: number } }>;
};
declare const hermeshTest: Hook;
declare const shownNotices: string[];
declare const shownNativeIds: string[];
declare let failNextNoticeShow: boolean;

test("Her notifications follow the visible, focused conversation", async () => {
  test.setTimeout(180_000);
  const { app, page } = await launch();
  try {
    // Record what reaches Electron, even when reading the chat immediately withdraws a notice.
    await app.evaluate(({ Notification }) => {
      const shown: string[] = [];
      const ids: string[] = [];
      Object.assign(globalThis, { shownNotices: shown, shownNativeIds: ids, failNextNoticeShow: false });
      const show = Notification.prototype.show;
      Notification.prototype.show = function () {
        if ((globalThis as unknown as { failNextNoticeShow: boolean }).failNextNoticeShow) {
          (globalThis as unknown as { failNextNoticeShow: boolean }).failNextNoticeShow = false;
          throw new Error("synthetic Windows toast rejection");
        }
        ids.push((this as unknown as { id: string }).id);
        shown.push(this.body);
        show.call(this);
      };
    });
    const focused = () => app.evaluate(() => hermeshTest.mainWindow().isFocused());
    const notices = () => app.evaluate(() => hermeshTest.notifications().filter((n) => n.id.startsWith("her-")).map((n) => n.body));
    // The runner keeps windows in the background. Drive Electron's focus signal for this window only.
    const setFocus = (on: boolean) => app.evaluate((_electron, on) => {
      const win = hermeshTest.mainWindow();
      if (on && win.isMinimized()) win.restore();
      win.isFocused = () => on;
      win.webContents.send("window-focus", on);
    }, on);
    await setFocus(true);

    await navTo(page, /^Her/);
    await page.getByRole("list", { name: "选择 Her 在哪里运行" }).getByRole("listitem")
      .filter({ hasText: thisComputer }).getByRole("button", { name: "开启 Her" }).click({ timeout: 60_000 });
    await expect(page.getByText(/^你好，我是 .+，在 .+ 上为你做事/)).toBeVisible({ timeout: 120_000 });
    const composer = page.getByRole("textbox", { name: "消息" });
    const replies = page.getByRole("log", { name: "对话" }).locator(".bm");
    await composer.fill("[[mock:send:foreground synthetic reply]] hi");
    await composer.press("Enter");
    await expect(replies.filter({ hasText: "foreground synthetic reply" })).toBeVisible({ timeout: 60_000 });
    await expect.poll(focused).toBe(true);
    expect(await app.evaluate(() => shownNotices)).not.toContain("foreground synthetic reply");

    const local = createClient(LocalService, createConnectTransport({
      baseUrl: "http://hermeshd", httpVersion: "1.1", nodeOptions: { socketPath: fixture.socket }, useBinaryFormat: true,
    }));
    const current = async () => (await local.listMachines({})).machines.find((m) => m.her?.latest?.botId);
    await expect.poll(async () => (await current())?.her?.latest?.text).toBe("foreground synthetic reply");
    const machine = (await current())!;
    const botId = machine.her!.latest!.botId;
    const send = async (text: string, bot = botId) => {
      const result = await local.herSend({ machineId: machine.machineId, botId: bot, text });
      expect(result.delivered).toBe(true);
    };

    await openWork(app, page);
    await expect(composer).toHaveCount(0);
    await expect.poll(focused).toBe(true);
    await send("[[mock:send:other page synthetic reply]] hi");
    await expect.poll(notices).toContain("other page synthetic reply");

    await navTo(page, /^Her/);
    await expect(replies.filter({ hasText: "other page synthetic reply" })).toBeVisible();
    await setFocus(true);
    await expect.poll(notices).not.toContain("other page synthetic reply");
    await setFocus(false);
    await expect.poll(focused).toBe(false);
    await send("[[mock:send:blurred synthetic reply]] hi");
    await expect.poll(notices).toContain("blurred synthetic reply");

    await setFocus(true);
    await expect.poll(notices).not.toContain("blurred synthetic reply");
    await app.evaluate(() => {
      const win = hermeshTest.mainWindow();
      win.minimize();
      // The OS would also report a blur for a window it had focused.
      win.webContents.send("window-focus", false);
    });
    await expect.poll(() => app.evaluate(() => hermeshTest.mainWindow().isMinimized())).toBe(true);
    await send("[[mock:send:minimized synthetic reply]] hi");
    await expect.poll(notices).toContain("minimized synthetic reply");

    await setFocus(true);
    await expect(replies.filter({ hasText: "minimized synthetic reply" })).toBeVisible();
    await expect.poll(notices).not.toContain("minimized synthetic reply");
    const created = await local.herCall({ machineId: machine.machineId, call: { request: {
      method: "bots/create", params: Buffer.from(JSON.stringify({ name: "Fixture assistant", avatar: { kind: "mono", hue: "sage" } })),
    } } });
    expect(created.response?.error).toBeUndefined();
    const other = JSON.parse(Buffer.from(created.response!.result).toString("utf8")) as BotResult;
    await expect.poll(focused).toBe(true);
    await expect.poll(async () => (await current())?.her?.unread).toBe(0);
    await send("[[mock:send:other assistant synthetic reply]] hi", other.bot.id);
    await expect.poll(async () => (await current())?.her).toMatchObject({ unread: 1, latest: { botId: other.bot.id, text: "other assistant synthetic reply" } });
    await expect.poll(() => app.evaluate(() => shownNotices)).toContain("other assistant synthetic reply");

    // Keep the prompt unread long enough to exercise the notification path.
    await page.evaluate(() => window.hermesh?.setPreferences({ notifyHerReply: false }));
    await setFocus(false);
    await send("[[mock:send:disabled synthetic reply]] hi");
    await expect(replies.filter({ hasText: "disabled synthetic reply" })).toBeVisible();
    expect(await app.evaluate(() => shownNotices)).not.toContain("disabled synthetic reply");
    await expect(page.locator("html")).toHaveClass(/\bblurred\b/);
    await send("[[mock:ask:synthetic question|yes|no]] hi");
    await expect(replies.filter({ hasText: "synthetic question" })).toBeVisible();
    await expect.poll(() => app.evaluate(() => shownNotices)).toContainEqual(expect.stringContaining("synthetic question"));

    // Windows enforces <= 64 UTF-16 code units on Electron Notification.id (`her-<26>-<36>` is 67).
    const nativeIds = await app.evaluate(() => shownNativeIds);
    expect(nativeIds.length).toBeGreaterThan(0);
    for (const id of nativeIds) {
      expect(id.length).toBeGreaterThan(0);
      expect(id.length).toBeLessThanOrEqual(64);
      expect(id).toMatch(/^[A-Za-z0-9_-]+$/);
    }

    // Even if OS notification posting throws synchronously, Watch must not abort/reconnect or drop tray status (#192).
    const reconnectsBefore = await app.evaluate(async () => (await hermeshTest.perfSnapshot({ windowMs: 1 })).countersAfter.watchReconnects);
    await page.evaluate(() => window.hermesh?.setPreferences({ notifyHerReply: true }));
    await app.evaluate(() => { failNextNoticeShow = true; });
    await send("[[mock:send:rejected toast synthetic reply]] hi", other.bot.id);
    await expect.poll(async () => (await current())?.her?.latest?.text).toBe("rejected toast synthetic reply");
    await new Promise((r) => setTimeout(r, 1500));
    const afterReject = await app.evaluate(async () => ({
      reconnects: (await hermeshTest.perfSnapshot({ windowMs: 1 })).countersAfter.watchReconnects,
      trayState: hermeshTest.tray().view.state,
    }));
    expect(afterReject.reconnects).toBe(reconnectsBefore);
    expect(afterReject.trayState).not.toBe("daemon");

    await send("[[mock:send:recovered toast synthetic reply]] hi", other.bot.id);
    await expect.poll(() => app.evaluate(() => shownNotices)).toContain("recovered toast synthetic reply");
    expect(await app.evaluate(async () => (await hermeshTest.perfSnapshot({ windowMs: 1 })).countersAfter.watchReconnects)).toBe(reconnectsBefore);
  } finally {
    await app.close();
  }
});
