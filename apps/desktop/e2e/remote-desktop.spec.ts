import { expect, test, type ElectronApplication, type Page } from "@playwright/test";
import fs from "node:fs";
import { clickToClose, fixture, launch, sessionList, snap, thisComputer } from "./app";

async function openSession(page: Page, title: string) {
  await (await sessionList(page)).getByText(title, { exact: true }).click();
  await expect(page.getByRole("heading", { name: title })).toBeVisible();
}

async function openSettings(app: ElectronApplication, page: Page, tab?: string): Promise<Page> {
  const [win] = await Promise.all([app.waitForEvent("window"), page.evaluate((t) => window.hermesh?.openSettings(t), tab)]);
  await win.waitForLoadState();
  return win;
}

/** The window of its own a computer's screen opens in, once its picture is live. */
async function screenOf(app: ElectronApplication, open: () => Promise<unknown>): Promise<Page> {
  const [win] = await Promise.all([app.waitForEvent("window"), open()]);
  await win.waitForLoadState();
  await expect(win).toHaveTitle("远程桌面 — work-mac");
  await expect(win.getByTestId("screen-header")).toContainText("work-mac");
  await expect(win.getByTestId("screen-stage")).toHaveAttribute("data-live", "1", { timeout: 30_000 });
  return win;
}

async function closeScreen(win: Page) {
  await clickToClose(win.getByTestId("screen-close-btn"));
}

test("Remote Desktop (Scheme B): tucked into ⋯ for remote environments only, streams live H.264 frames, forwards input in a window of its own, and obeys Environment Settings policy without Her", async () => {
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

    // 3. Click 远程桌面 -> Signer confirms OpenScreen -> a window of its own renders live 640x400 H.264 video; the
    //    main window stays as it is.
    const win = await screenOf(app, () => remoteMenu.getByRole("menuitem", { name: "远程桌面" }).click());
    await expect(page.getByTestId("screen-panel")).toHaveCount(0);

    const dims = await win.getByTestId("screen-canvas").evaluate((c: HTMLCanvasElement) => {
      const ctx = c.getContext("2d")!;
      const px = ctx.getImageData(Math.floor(c.width / 2), Math.floor(c.height / 2), 1, 1).data;
      return { width: c.width, height: c.height, nonBlack: px[0]! + px[1]! + px[2]! > 0 };
    });
    expect(dims.width).toBe(640);
    expect(dims.height).toBe(400);

    // 4. Mouse click + keyboard text on the canvas reach work-mac's hermesh-screen helper.
    const box = (await win.getByTestId("screen-canvas").boundingBox())!;
    await win.mouse.click(box.x + box.width / 2, box.y + box.height / 2);
    await win.keyboard.type("hi");
    await expect
      .poll(() => (fixture.screenLog && fs.existsSync(fixture.screenLog) ? fs.readFileSync(fixture.screenLog, "utf8") : ""), {
        timeout: 15_000,
      })
      .toMatch(/"MOUSE_BUTTON_LEFT"/);
    await expect
      .poll(() => fs.readFileSync(fixture.screenLog!, "utf8"), { timeout: 15_000 })
      .toContain('"text":"h"');

    // 5. Asked for again while open, the same window comes to the front.
    const open = app.windows().length;
    // Which window has the system's focus is not the app's to say while another app is in front: that it asks for it is.
    await app.evaluate(({ BrowserWindow }) => {
      const win = BrowserWindow.getAllWindows().find((w) => w.getTitle() === "远程桌面 — work-mac")!;
      win.focus = () => void ((globalThis as unknown as { fronted: boolean }).fronted = true);
    });
    await page.getByTestId("toolbar-more-btn").click();
    await page.getByRole("menu", { name: "更多操作" }).getByRole("menuitem", { name: "远程桌面" }).click();
    await expect.poll(() => app.evaluate(() => Boolean((globalThis as unknown as { fronted?: boolean }).fronted))).toBe(true);
    expect(app.windows()).toHaveLength(open);
    await closeScreen(win);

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
    await closeScreen(await screenOf(app, () => dialog.getByRole("button", { name: "开启并连接" }).click()));
  } finally {
    await app.close();
  }
});

type Item = { id?: string; label?: string; detail?: string; enabled?: boolean };

/** Stands in for the system's pop-up menus: keeps the next one shown, and chooses the item named want in it. */
async function menuOf(app: ElectronApplication, open: () => Promise<void>, want = ""): Promise<string[]> {
  await app.evaluate(({ ipcMain }, want) => {
    const g = globalThis as unknown as { shown?: string[] };
    g.shown = undefined;
    ipcMain.removeHandler("popup-menu");
    ipcMain.handle("popup-menu", (_e, items: Item[]) => {
      g.shown = items.flatMap((i) => (i.label ? [i.label] : []));
      return items.find((i) => i.label === want)?.id ?? null;
    });
  }, want);
  await open();
  await expect.poll(() => app.evaluate(() => Boolean((globalThis as unknown as { shown?: string[] }).shown))).toBe(true);
  return app.evaluate(() => (globalThis as unknown as { shown: string[] }).shown);
}

test("wherever a computer shows, its menu opens Remote Desktop: over its group in the sidebar, on the overview's map, in the settings", async () => {
  const { app, page } = await launch();
  const onWorkMac = ["远程桌面", "在 work-mac 上新建会话", "环境设置…"];
  try {
    await page.setViewportSize({ width: 1440, height: 820 });

    // The map: a click still shows what goes through the computer, now beside a way onto it; its context menu has all.
    const map = page.getByRole("region", { name: "链路" });
    const node = map.getByRole("button", { name: "work-mac", exact: true });
    await node.click();
    const condition = page.locator(".wcond");
    await expect(condition).toContainText("work-mac 上的任务");
    await page.mouse.move(0, 0);
    await snap(page, "computer-overview");
    const win = await screenOf(app, () => condition.getByRole("button", { name: "远程桌面" }).click());
    await snap(win, "computer-window");
    await closeScreen(win);
    await closeScreen(await screenOf(app, async () => expect(await menuOf(app, () => node.click({ button: "right" }), "远程桌面")).toEqual(onWorkMac)));
    // This computer has none.
    await map.getByRole("button", { name: thisComputer, exact: true }).click();
    await expect(condition).toContainText(thisComputer);
    await expect(condition.getByRole("button", { name: "远程桌面" })).toHaveCount(0);

    // Grouped by environment: the computer over its group opens the menu and leaves the group as it is; the name folds it.
    const list = await sessionList(page);
    await page.getByRole("button", { name: "视图选项" }).click();
    await page.getByRole("menu", { name: "视图选项" }).getByRole("menuitem", { name: /分组/ }).hover();
    await page.getByRole("menu", { name: "分组" }).getByRole("menuitemradio", { name: "按环境" }).click();
    await page.keyboard.press("Escape");
    const group = list.getByRole("group", { name: "work-mac", exact: true });
    const icon = page.getByTestId("machine-icon-work-mac");
    await icon.hover();
    await snap(page, "computer-sidebar");
    await closeScreen(await screenOf(app, async () => expect(await menuOf(app, () => icon.click(), "远程桌面")).toEqual(onWorkMac)));
    const heading = group.getByRole("button", { name: "work-mac", exact: true });
    await expect(heading).toHaveAttribute("aria-expanded", "true");
    expect(await menuOf(app, () => heading.click({ button: "right" }))).toEqual(onWorkMac);
    await heading.click();
    await expect(heading).toHaveAttribute("aria-expanded", "false");
    expect(await menuOf(app, () => list.getByRole("button", { name: `${thisComputer} 的操作` }).click())).toEqual([
      `在 ${thisComputer} 上新建会话`,
      "环境设置…",
    ]);
    // A new session there.
    await menuOf(app, () => icon.click(), "在 work-mac 上新建会话");
    await expect(page.getByTestId("composer-submit-btn")).toBeVisible();

    // The settings' own list of environments.
    const settings = await openSettings(app, page, "env");
    const row = settings.getByRole("navigation", { name: "设置" }).getByRole("button", { name: /^work-mac/ });
    await screenOf(app, async () => expect(await menuOf(app, () => row.click({ button: "right" }), "远程桌面")).toEqual(["远程桌面"]));
  } finally {
    await app.close();
  }
});
