import { expect, test, type ElectronApplication, type Page } from "@playwright/test";
import fs from "node:fs";
import { clickToClose, fixture, launch, sessionList } from "./app";

async function openSession(page: Page, title: string) {
  await (await sessionList(page)).getByText(title, { exact: true }).click();
  await expect(page.getByRole("heading", { name: title })).toBeVisible();
}

async function openSettings(app: ElectronApplication, page: Page, tab?: string): Promise<Page> {
  const [win] = await Promise.all([app.waitForEvent("window"), page.evaluate((t) => window.hermesh?.openSettings(t), tab)]);
  await win.waitForLoadState();
  return win;
}

test("Remote Desktop (Scheme B): tucked into ⋯ for remote environments only, streams live H.264 frames, forwards input, pops out, and obeys Environment Settings policy without Her", async () => {
  const { app, page } = await launch();
  try {
    await page.setViewportSize({ width: 1440, height: 820 });

    // 1. Local session ("写 hello" on owner-mac): no exposed Remote Desktop icon, and ⋯ omits 远程桌面.
    await openSession(page, "写 hello");
    await expect(page.locator(".ctool").getByRole("button", { name: "远程桌面" })).toHaveCount(0);
    await expect(page.getByTestId("inspector-screen-btn")).toHaveCount(0);
    await page.getByTestId("toolbar-more-btn").click();
    const localMenu = page.getByRole("menu", { name: "更多操作" });
    await expect(localMenu).toBeVisible();
    await expect(localMenu.getByRole("menuitem", { name: "远程桌面" })).toHaveCount(0);
    await page.keyboard.press("Escape");
    await expect(localMenu).toBeHidden();

    // 2. Remote session ("远端任务" on work-mac, Her not enabled): still no exposed top-bar display button,
    //    but ⋯ offers 远程桌面 last among what moves the session on, before 置顶; and Inspector offers the subtle quick icon.
    await openSession(page, "远端任务");
    await expect(page.locator(".ctool").getByRole("button", { name: "远程桌面" })).toHaveCount(0);
    await expect(page.getByTestId("inspector-screen-btn")).toBeVisible();
    await page.getByTestId("toolbar-more-btn").click();
    const remoteMenu = page.getByRole("menu", { name: "更多操作" });
    await expect(remoteMenu).toBeVisible();
    const names = (await remoteMenu.getByRole("menuitem").allTextContents()).map((n) => n.trim());
    expect(names.indexOf("远程桌面")).toBe(names.findIndex((n) => n === "置顶" || n === "取消置顶") - 1);
    await expect(remoteMenu.getByRole("menuitem").last()).toHaveText("删除…");

    // 3. Click 远程桌面 -> Signer confirms OpenScreen -> split ScreenPanel renders live 640x400 H.264 video.
    await remoteMenu.getByRole("menuitem", { name: "远程桌面" }).click();
    const panel = page.getByTestId("screen-panel");
    await expect(panel).toBeVisible();
    await expect(panel.getByTestId("screen-header")).toContainText("work-mac");
    await expect(panel.getByTestId("screen-stage")).toHaveAttribute("data-live", "1", { timeout: 30_000 });

    const dims = await panel.getByTestId("screen-canvas").evaluate((c: HTMLCanvasElement) => {
      const ctx = c.getContext("2d")!;
      const px = ctx.getImageData(Math.floor(c.width / 2), Math.floor(c.height / 2), 1, 1).data;
      return { width: c.width, height: c.height, nonBlack: px[0]! + px[1]! + px[2]! > 0 };
    });
    expect(dims.width).toBe(640);
    expect(dims.height).toBe(400);

    // 4. Mouse click + keyboard text on the canvas reach work-mac's hermesh-screen helper.
    const box = (await panel.getByTestId("screen-canvas").boundingBox())!;
    await page.mouse.click(box.x + box.width / 2, box.y + box.height / 2);
    await page.keyboard.type("hi");
    await expect
      .poll(() => (fixture.screenLog && fs.existsSync(fixture.screenLog) ? fs.readFileSync(fixture.screenLog, "utf8") : ""), {
        timeout: 15_000,
      })
      .toMatch(/"MOUSE_BUTTON_LEFT"/);
    await expect
      .poll(() => fs.readFileSync(fixture.screenLog!, "utf8"), { timeout: 15_000 })
      .toContain('"text":"h"');

    // 5. Pop out to standalone window (#screen/<machineId>): closes split panel and streams in its own window.
    const [popWin] = await Promise.all([app.waitForEvent("window"), panel.getByTestId("screen-popout-btn").click()]);
    await popWin.waitForLoadState();
    await expect(panel).toHaveCount(0);
    await expect(popWin).toHaveTitle("远程桌面 — work-mac");
    await expect(popWin.getByTestId("screen-stage")).toHaveAttribute("data-live", "1", { timeout: 30_000 });
    await clickToClose(popWin.getByTestId("screen-close-btn"));

    // 6. Settings › Environment (work-mac) › 远程桌面: toggle policy off without Her, then turn back on from ⋯ prompt.
    const settings = await openSettings(app, page, "env");
    await settings.getByRole("navigation", { name: "设置" }).getByRole("button", { name: /^work-mac/ }).click();
    const envMain = settings.getByRole("main", { name: "work-mac" });
    await envMain.getByRole("listitem", { name: "远程桌面" }).click();
    const screenSettings = settings.getByRole("main", { name: "远程桌面" });
    const allowSwitch = screenSettings.getByRole("switch", { name: "允许远程桌面" });
    await expect(allowSwitch).toHaveAttribute("aria-checked", "true");
    await allowSwitch.click();
    await expect(allowSwitch).toHaveAttribute("aria-checked", "false");
    // The switch turns at once; the policy holds once work-mac says it is off (closing the window sooner may cut the call short).
    await expect
      .poll(
        () =>
          page.evaluate(async () => {
            const r = await fetch("app://hermesh/api/hermesh.local.v1.LocalService/ListMachines", { method: "POST", headers: { "content-type": "application/json" }, body: "{}" });
            const { machines } = (await r.json()) as { machines: { machineName?: string; status?: { screen?: { off?: boolean } } }[] };
            return machines.find((m) => m.machineName === "work-mac")?.status?.screen?.off ?? false;
          }),
        { timeout: 30_000 },
      )
      .toBe(true);
    await Promise.all([settings.waitForEvent("close"), settings.evaluate(() => window.close())]);

    // Clicking ⋯ › 远程桌面 while off asks to turn it back on and connect in one step.
    await page.getByTestId("toolbar-more-btn").click();
    await page.getByRole("menu", { name: "更多操作" }).getByRole("menuitem", { name: "远程桌面" }).click();
    const dialog = page.getByRole("dialog", { name: "work-mac 的远程桌面已关闭" });
    await expect(dialog).toBeVisible();
    await dialog.getByRole("button", { name: "开启并连接" }).click();
    await expect(page.getByTestId("screen-stage")).toHaveAttribute("data-live", "1", { timeout: 30_000 });
    await page.getByTestId("screen-close-btn").click();
    await expect(page.getByTestId("screen-panel")).toHaveCount(0);
  } finally {
    await app.close();
  }
});
