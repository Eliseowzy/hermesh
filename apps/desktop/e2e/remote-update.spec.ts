import { expect, test, type ElectronApplication, type Page } from "@playwright/test";
import { cli, fixture, launch } from "./app";

type PostedNote = { id: string; title: string; subtitle: string; body: string };

async function openSettings(app: ElectronApplication, page: Page, tab?: string): Promise<Page> {
  const [win] = await Promise.all([app.waitForEvent("window"), page.evaluate((t) => window.hermesh?.openSettings(t), tab)]);
  await win.waitForLoadState();
  return win;
}

async function api<T = Record<string, never>>(page: Page, method: string, body: object = {}): Promise<T> {
  return page.evaluate(
    async ([m, b]) => {
      const r = await fetch(`app://hermesh/api/hermesh.local.v1.LocalService/${m}`, {
        method: "POST",
        headers: { "content-type": "application/json" },
        body: JSON.stringify(b),
      });
      return r.json();
    },
    [method, body] as const,
  );
}

test("remote environment settings shows version and upgrade button, asks secondary confirmation when busy or idle, disables button while updating, and notifies on completion", async () => {
  const target = fixture.remoteUpdate;
  test.skip(!target, "requires TestDesktopRemoteMachineUpdate fixture");
  test.setTimeout(3 * 60_000);

  const { app, page } = await launch();
  try {
    const posted = () =>
      app.evaluate(() =>
        (globalThis as unknown as { hermeshTest: { notifications: () => PostedNote[] } }).hermeshTest
          .notifications()
          .map((n) => ({ id: n.id, title: n.title, subtitle: n.subtitle, body: n.body })),
      );

    const settings = await openSettings(app, page, `env/${target!.machineId}`);
    const hero = settings.locator(".set-hero");
    await expect(hero).toContainText("vps-1");
    await expect(hero).toContainText("Hermesh 0.0.1");

    const updateBtn = hero.getByTestId("machine-update");
    await expect(updateBtn).toBeVisible({ timeout: 20_000 });
    await expect(updateBtn).toHaveText("升级");

    // 1. Start an active task on vps-1 so clicking "升级" shows the 3-choice running-tasks confirmation.
    const startedRaw = await cli("session", "start", "--project", "vps-1/demo", "-o", "json", "--agent", "gemini", "--title", "升级前任务", "--prompt", "sleep 4s\nsay 跑完了");
    const sessId = (JSON.parse(startedRaw) as { session?: { session_id?: string } }).session?.session_id ?? "";
    expect(sessId).toBeTruthy();

    await expect
      .poll(async () => {
        const res = await api<{ machines?: { machineId: string; status?: { runningSessions?: number } }[] }>(page, "ListMachines");
        return res.machines?.find((m) => m.machineId === target!.machineId)?.status?.runningSessions ?? 0;
      }, { timeout: 15_000 })
      .toBeGreaterThan(0);

    await updateBtn.click();
    const busyDialog = settings.getByRole("dialog", { name: "「vps-1」当前有 1 个任务正在运行" });
    await expect(busyDialog).toBeVisible();
    await expect(busyDialog).toContainText("「空闲后升级」会等当前运行中的任务结束后再自动重启");
    await expect(busyDialog.getByRole("button", { name: "取消", exact: true })).toBeVisible();
    await expect(busyDialog.getByRole("button", { name: "立即中断并升级", exact: true })).toBeVisible();
    await expect(busyDialog.getByRole("button", { name: "空闲后升级", exact: true })).toBeVisible();

    // Cancel keeps the button active and starts nothing.
    await busyDialog.getByRole("button", { name: "取消", exact: true }).click();
    await expect(busyDialog).toBeHidden();
    await expect(updateBtn).toBeVisible();

    // Confirm "空闲后升级": button immediately disappears and non-clickable waiting/updating text appears.
    await updateBtn.click();
    await expect(busyDialog).toBeVisible();
    await busyDialog.getByRole("button", { name: "空闲后升级", exact: true }).click();
    await expect(busyDialog).toBeHidden();
    await expect(updateBtn).toHaveCount(0);
    await expect(hero.getByTestId("machine-updating")).toHaveText(/等待空闲升级…|正在升级…/);

    // Once the 4s task completes, vps-1 downloads 0.0.2, swaps its binary, and restarts onto 0.0.2
    // without showing an offline banner, then emits both a toast and an OS notification.
    await expect(hero).toContainText("Hermesh 0.0.2", { timeout: 60_000 });
    await expect(hero.getByTestId("machine-updating")).toHaveCount(0);
    await expect(updateBtn).toHaveCount(0);
    await expect(settings.locator("body")).toContainText("「vps-1」已升级至 Hermesh 0.0.2");
    await expect
      .poll(posted, { timeout: 20_000 })
      .toContainEqual({ id: `machine-update-${target!.machineId}`, title: "「vps-1」升级完成", subtitle: "", body: "已升级至 Hermesh 0.0.2。" });

    // 2. Publish 0.0.3, inject a corrupted binary download to verify UI failure handling,
    // OS failure notification, button unlocking, and clean retry once the server recovers.
    const pubRes = await fetch(`${target!.controlURL}/publish?v=0.0.3`, { method: "POST" });
    expect(pubRes.ok).toBe(true);
    await api(page, "CheckAgents", { machineId: target!.machineId });

    await expect(updateBtn).toBeVisible({ timeout: 20_000 });
    expect((await fetch(`${target!.controlURL}/fault?mode=corruptBinary`, { method: "POST" })).ok).toBe(true);

    await updateBtn.click();
    const idleDialog = settings.getByRole("dialog", { name: "升级「vps-1」上的 Hermesh？" });
    await expect(idleDialog).toBeVisible();
    await expect(idleDialog).toContainText("「vps-1」将升级至 Hermesh 0.0.3 并短暂重启。");
    await expect(idleDialog.getByRole("button", { name: "取消", exact: true })).toBeVisible();
    await expect(idleDialog.getByRole("button", { name: "升级", exact: true })).toBeVisible();
    await expect(idleDialog.getByRole("button", { name: "立即中断并升级", exact: true })).toHaveCount(0);

    await idleDialog.getByRole("button", { name: "升级", exact: true }).click();
    await expect(idleDialog).toBeHidden();
    await expect(settings.locator("body")).toContainText("does not match its checksum", { timeout: 20_000 });
    await expect
      .poll(posted, { timeout: 20_000 })
      .toContainEqual({
        id: `machine-update-${target!.machineId}`,
        title: "「vps-1」升级失败",
        subtitle: "",
        body: expect.stringContaining("does not match its checksum"),
      });
    // Still on 0.0.2, not stuck in updating, and the upgrade button is unlocked for retry!
    await expect(hero).toContainText("Hermesh 0.0.2");
    await expect(hero.getByTestId("machine-updating")).toHaveCount(0);
    await expect(updateBtn).toBeVisible();

    // 3. Clear the fault and retry: stale failed requestId must not cancel the retry.
    expect((await fetch(`${target!.controlURL}/fault?mode=`, { method: "POST" })).ok).toBe(true);
    await updateBtn.click();
    await expect(idleDialog).toBeVisible();
    await idleDialog.getByRole("button", { name: "升级", exact: true }).click();
    await expect(idleDialog).toBeHidden();
    await expect(updateBtn).toHaveCount(0);
    await expect(hero.getByTestId("machine-updating")).toHaveText("正在升级…");

    await expect(hero).toContainText("Hermesh 0.0.3", { timeout: 60_000 });
    await expect(hero.getByTestId("machine-updating")).toHaveCount(0);
    await expect
      .poll(posted, { timeout: 20_000 })
      .toContainEqual({ id: `machine-update-${target!.machineId}`, title: "「vps-1」升级完成", subtitle: "", body: "已升级至 Hermesh 0.0.3。" });
  } finally {
    await app.close();
  }
});
