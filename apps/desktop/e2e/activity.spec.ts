import { createClient } from "@connectrpc/connect";
import { createConnectTransport } from "@connectrpc/connect-node";
import { SessionService, SessionStatus } from "@hermesh/proto/session";
import { expect, test } from "@playwright/test";
import { fixture, launch, snap } from "./app";

// Notifying only the device in use (docs/notifications-presence.md), run by
// TestDesktopActivity, which plays the owner's phone.

declare const hermeshTest: { notifications(): { id: string }[] };
declare let refuseNotices: boolean;

const phone = async <T>(path: string): Promise<T> => {
  const r = await fetch(`${fixture.phone}${path}`);
  if (!r.ok) throw new Error(await r.text());
  return (await r.json()) as T;
};
/** Whether the phone hears that another device is in use; the phone itself is not. */
const macInUse = () => phone<boolean>("/use?on=0");

test("The phone stays quiet while this Mac is in use, and this Mac while nobody uses it but the phone", async () => {
  test.setTimeout(240_000);
  const { app, page } = await launch();
  try {
    // Someone is at this Mac all along (two minutes without input are TestActivityOfAPerson's), and its notifications can be refused as when they are off.
    await app.evaluate(({ powerMonitor, Notification }) => {
      Object.assign(globalThis, { refuseNotices: false });
      powerMonitor.getSystemIdleTime = () => 0;
      powerMonitor.getSystemIdleState = () => "active";
      // Never the system's own: it refuses this unsigned app's, for real.
      Notification.prototype.show = function () {
        if (refuseNotices) this.emit("failed", {}, "Notifications are not allowed for this application");
        else this.emit("show");
      };
    });
    const monitor = (event: "lock-screen" | "unlock-screen") => app.evaluate(({ powerMonitor }, event) => { powerMonitor.emit(event); }, event);
    const sessions = createClient(SessionService, createConnectTransport({
      baseUrl: "http://hermeshd", httpVersion: "1.1", nodeOptions: { socketPath: fixture.socket }, useBinaryFormat: true,
    }));
    /** A turn that ends; whether this Mac showed it, once what comes has come. */
    const turn = async () => {
      const { session } = await sessions.startSession({ projectId: "demo", modelSelection: { instanceId: "gemini" }, initialPrompt: "say hi" });
      const id = session!.sessionId;
      await expect.poll(async () => (await sessions.getSession({ sessionId: id })).projection?.session?.status, { timeout: 40_000 }).toBe(SessionStatus.IDLE);
      await page.waitForTimeout(3000);
      return app.evaluate((_, id) => hermeshTest.notifications().some((n) => n.id === `session-turnDone-${id}`), id);
    };
    const pushes = () => phone<string[]>("/pushes");

    const settingsOpens = app.waitForEvent("window");
    await app.evaluate(({ Menu }) => Menu.getApplicationMenu()?.getMenuItemById("settings")?.click());
    const settings = await settingsOpens;
    await settings.getByRole("navigation").getByRole("button", { name: "通知" }).click();
    const row = settings.locator(".frow").filter({ hasText: "只提醒正在用的设备" });

    // Not chosen on the phone: it says where to, has nothing to switch, and nothing is reported.
    await phone("/choose?on=0");
    await expect(row).toContainText("可在 iPhone 的通知设置里开启");
    await expect(row.getByRole("switch")).toHaveCount(0);
    await snap(settings, "settings-only-in-use-off");
    expect(await turn()).toBe(true);
    expect(await pushes()).toEqual(["turn_done"]);
    expect(await macInUse()).toBe(false);

    // Chosen: this Mac says so here, and the phone stays quiet until it is locked.
    await phone("/choose?on=1");
    await expect(row.getByRole("switch")).toHaveAttribute("aria-checked", "true");
    await expect(row).toContainText("会上报是否正在使用");
    await snap(settings, "settings-only-in-use-on");
    await expect.poll(macInUse).toBe(true);
    expect(await turn()).toBe(true);
    expect(await pushes()).toEqual([]);
    await monitor("lock-screen");
    await expect.poll(pushes, { timeout: 5000 }).toEqual(["turn_done"]);
    expect(await macInUse()).toBe(false);

    // Locked, with the phone in front: the phone alone tells.
    await phone("/use?on=1");
    await page.waitForTimeout(1000);
    expect(await turn()).toBe(false);
    expect(await pushes()).toEqual(["turn_done"]);
    // Back at the Mac: both do.
    await monitor("unlock-screen");
    await page.waitForTimeout(1000);
    expect(await turn()).toBe(true);
    expect(await pushes()).toEqual(["turn_done"]);
    await expect.poll(macInUse).toBe(true);

    // The system will not show them: the phone does not wait for this Mac.
    await app.evaluate(() => { refuseNotices = true; });
    await turn();
    expect(await pushes()).toEqual(["turn_done"]);
    expect(await macInUse()).toBe(false);
    await expect(row).toContainText("部分通知没有打开");
    await snap(settings, "settings-only-in-use-alerts-off");
    await app.evaluate(() => { refuseNotices = false; });
    expect(await turn()).toBe(true);
    await pushes();
    await expect.poll(macInUse).toBe(true);

    // This Mac alone stops.
    await row.getByRole("switch").click();
    await expect(row).toContainText("这台 Mac 不上报");
    await expect.poll(macInUse).toBe(false);
    expect(await turn()).toBe(true);
    expect(await pushes()).toEqual(["turn_done"]);

    // Off on the phone, and all is as before.
    await phone("/choose?on=0");
    await expect(row).toContainText("可在 iPhone 的通知设置里开启");
  } finally {
    await app.close();
  }
});
