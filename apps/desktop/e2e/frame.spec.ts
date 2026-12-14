import { expect, test, type Page } from "@playwright/test";
import fs from "node:fs";
import os from "node:os";
import path from "node:path";
import { cli, fixture, launch, onMac, snap, sessionList } from "./app";

// The main window's frame (docs/her-team.md §16): the sidebar is Her, the overview, and every session as the owner
// views them: by status, titles alone, until they choose otherwise.
test("the sidebar groups sessions by status: needs you, running, done; archived only on request", async () => {
  const { app, page } = await launch(fixture.socket, { profile: fs.mkdtempSync(path.join(os.tmpdir(), "hmdesk-")) });
  const list = (await sessionList(page));
  const group = (name: string) => list.getByRole("group", { name });
  await expect(list.locator(".grp-h")).toHaveText(["需要处理", "进行中", "已结束"]);
  await expect(group("需要处理")).toContainText("选颜色");
  await expect(group("需要处理")).toContainText("限流");
  await expect(group("需要处理")).toContainText("崩溃");
  await expect(group("进行中")).toContainText("跑很久");
  await expect(group("已结束")).toContainText("写 hello");
  // Titles alone: no second line.
  await expect(list.locator(".sl2")).toHaveCount(0);
  await expect(list).not.toContainText("归档的");
  await snap(page, "main-sidebar");
  await page.getByRole("button", { name: "显示已归档" }).click();
  await expect(group("已归档")).toContainText("归档的");
  await page.getByRole("button", { name: "隐藏已归档" }).click();
  await expect(list).not.toContainText("归档的");
  await app.close();
});

// The sidebar reads calmly: Her and the overview a row apart, no line under them, the sessions' heading with the
// view menu at its end; search and the toggle in the top band; 14px titles; a quiet foot, a dot only when something
// is wrong, and no count of machines.
test("the sidebar keeps one rhythm, one heading per group and a quiet foot", async () => {
  const { app, page } = await launch();
  const box = async (l: ReturnType<typeof page.locator>) => (await l.boundingBox())!;
  const centre = async (l: ReturnType<typeof page.locator>) => ((b) => b.y + b.height / 2)(await box(l));
  const hide = await centre(page.getByRole("button", { name: "隐藏边栏" }));
  const nav = page.locator(".side-nav");
  await expect(nav.getByRole("button")).toHaveText([/^新建/, /^Her/, /^概览/]);
  // New Session's icon is a plain plus.
  expect(await nav.getByTestId("nav-new-thread").locator("svg.ic").innerHTML()).toBe('<path d="M8 3v10M3 8h10"></path>');
  const her = await box(nav.getByRole("button", { name: /^Her/ }));
  const overview = await box(nav.getByRole("button", { name: /^概览/ }));
  expect(overview.height).toBe(32);
  expect(overview.y - her.y).toBe(38);
  // Search shares the top band with the toggle, at its end.
  const search = page.locator(".side-top").getByRole("button", { name: "搜索" });
  expect(Math.abs((await centre(search)) - hide)).toBeLessThanOrEqual(1);
  const side = await box(page.locator(".side"));
  expect(side.x + side.width - ((await box(search)).x + (await box(search)).width)).toBeLessThanOrEqual(10);
  // The sessions' heading under them, with no line between, its view menu at its end.
  expect(await nav.evaluate((el) => getComputedStyle(el).borderBottomWidth)).toBe("0px");
  const heading = page.locator(".side-h");
  await expect(heading).toHaveText("任务");
  expect((await box(heading)).y).toBeGreaterThanOrEqual(overview.y + overview.height + 8);
  const view = heading.getByRole("button", { name: "视图选项" });
  expect(Math.abs((await centre(view)) - (await centre(heading)))).toBeLessThanOrEqual(1);

  const list = await sessionList(page);
  const title = list.getByRole("listitem").first().locator(".stitle");
  expect(await title.evaluate((el) => [getComputedStyle(el).fontSize, getComputedStyle(el).lineHeight])).toEqual(["14px", "20px"]);
  expect(await heading.evaluate((el) => getComputedStyle(el).fontSize)).toBe("12.5px");
  expect(await list.locator(".grp-h").first().evaluate((el) => getComputedStyle(el).fontSize)).toBe("11.5px");
  // No numbers: the group headings are their names alone.
  for (const h of await list.locator(".grp-h").allInnerTexts()) expect(h).not.toMatch(/\d/);

  const foot = page.getByRole("button", { name: "账号与设置" });
  expect((await box(foot)).height).toBe(36);
  await expect(foot).toHaveAttribute("data-signed-in", "true");
  await expect(foot).not.toContainText("在线");
  await expect(foot).not.toContainText("已登录");
  await expect(foot).not.toContainText("未登录");
  await expect(foot.locator(".dotc, .av-warn")).toHaveCount(0);
  // No hover card: the connection is read in the menu's head, a line under the name.
  await foot.hover();
  await page.waitForTimeout(400);
  await expect(page.getByTestId("account-hover-card")).toHaveCount(0);
  await foot.click();
  await expect(page.getByRole("menu", { name: "账号与设置" })).toBeVisible();
  const link = page.getByTestId("account-link");
  await expect(link).toContainText("已连接");
  // A long server address is cut with an ellipsis on one line; the whole of it is in the tooltip.
  const host = link.locator(".mono");
  expect(await host.evaluate((el) => [getComputedStyle(el).textOverflow, getComputedStyle(el).whiteSpace])).toEqual(["ellipsis", "nowrap"]);
  await expect(host).toHaveAttribute("title", /^\S+$/);
  await page.keyboard.press("Escape");
  await page.mouse.move(0, 0);
  await page.emulateMedia({ colorScheme: "dark" });
  // Selected nav item reads brighter and heavier than an unselected row in the dark, and group headings step back behind session titles.
  const selStyle = await nav.locator(".nav-i.sel").evaluate((el) => [getComputedStyle(el).color, getComputedStyle(el).fontWeight]);
  const idleStyle = await title.evaluate((el) => [getComputedStyle(el).color, getComputedStyle(el).fontWeight]);
  const grpColor = await list.locator(".grp-h").first().evaluate((el) => getComputedStyle(el).color);
  expect(selStyle).toEqual(["rgb(255, 255, 255)", "500"]);
  expect(idleStyle).toEqual(["rgba(255, 255, 255, 0.86)", "400"]);
  expect(grpColor).toBe("rgba(255, 255, 255, 0.37)");
  await snap(page, "sidebar-rhythm");
  await app.close();
});

// Coding session rows stay text-only (only Her conversations carry Her's avatar), followed by one trailing mark: an
// orange dot while waiting, a red dot when failed, a three-dot wave while running, none when done. Long titles cut with
// an ellipsis and never push the mark out.
test("long titles are cut, coding rows are text-only with one trailing mark, and the left edge is flush", async () => {
  const { app, page } = await launch();
  const long = [
    "重构登录模块并补全单元测试，同时把旧的会话迁移脚本改成幂等的，最后更新文档和变更说明",
    "Investigate flaky integration tests in the payments service after the dependency upgrade",
    "feature/a-branch-name-with-no-spaces-at-all-to-see-how-an-unbreakable-title-is-cut-off",
  ];
  for (const t of long) await cli("session", "start", "--project", "demo", "--agent", "gemini", "--title", t, "--prompt", "say 好", "--wait");
  await cli("session", "start", "--project", "demo", "--agent", "gemini", "--title", "一个正在运行、标题也很长很长很长的会话，看看计时和圆点是不是还在右边", "--prompt", "shell sleep 20\nsay 好了");
  const list = (await sessionList(page));
  for (const t of long) await expect(list.getByRole("listitem").filter({ hasText: t.slice(0, 12) })).toBeVisible();
  const running = list.getByRole("listitem").filter({ hasText: "一个正在运行" });
  await expect(running).toBeVisible();

  // Hovering a row replaces its mark with ⋯. Measure the resting layout.
  await page.mouse.move(0, 0);
  const box = async (l: ReturnType<typeof page.locator>) => (await l.boundingBox())!;
  for (const row of await list.getByRole("listitem").all()) {
    const title = row.locator(".stitle");
    const meta = row.locator(".smeta");
    const r = await box(row);
    const m = await box(meta);
    // The title is cut when it needs more room than it has, and the mark stays inside the row, after the title.
    if (await title.evaluate((e) => e.scrollWidth > e.clientWidth)) expect(await title.evaluate((e) => getComputedStyle(e).textOverflow)).toBe("ellipsis");
    expect(m.x + m.width).toBeLessThanOrEqual(r.x + r.width);
    // Coding sessions show no provider logo in the sidebar.
    await expect(row.locator(".slogo")).toHaveCount(0);
  }
  const mark = (title: string) => list.getByRole("listitem").filter({ hasText: title }).locator(".smeta [role=img]");
  await expect(mark("选颜色")).toHaveAccessibleName("等回答");
  await expect(mark("选颜色")).toHaveClass("dot-w");
  await expect(mark("限流")).toHaveClass("dot-r");
  await expect(mark("崩溃")).toHaveAccessibleName("已崩溃");
  await expect(running.locator(".smeta [role=img]")).toHaveClass("run-dots");
  await expect(running.locator(".smeta [role=img]")).toHaveAccessibleName("运行中");
  await expect(running.locator(".smeta .run-dots > i")).toHaveCount(3);
  await expect(mark("写 hello")).toHaveCount(0);
  // The running title shimmers left to right over a recessed base while the trailing three-dot wave ripples in sync.
  await expect(running.locator(".stitle")).toHaveClass(/\brun\b/);
  await expect(running.locator(".stitle .shine[aria-hidden=true]")).toHaveCount(1);
  expect(await running.locator(".stitle .shine-win").evaluate((e) => getComputedStyle(e).animationName)).toBe("stitle-glint-go");
  expect(await running.locator(".stitle .shine-txt").evaluate((e) => getComputedStyle(e).animationName)).toBe("stitle-glint-back");
  const syncedStarts = await running.evaluate((row) =>
    row
      .getAnimations({ subtree: true })
      .filter((a): a is CSSAnimation => a instanceof CSSAnimation && ["stitle-glint-go", "stitle-glint-back", "dot-wave"].includes(a.animationName))
      .map((a) => ({
        name: a.animationName,
        startTime: a.startTime,
        props: [...new Set((a.effect as KeyframeEffect).getKeyframes().flatMap((k) => Object.keys(k)))].filter(
          (p) => !["offset", "computedOffset", "easing", "composite"].includes(p),
        ).sort(),
      })),
  );
  expect(syncedStarts.map((a) => a.name).sort()).toEqual(["dot-wave", "dot-wave", "dot-wave", "stitle-glint-back", "stitle-glint-go"]);
  for (const a of syncedStarts) {
    expect(a.startTime).toBe(0);
    expect(a.props).toEqual(a.name === "dot-wave" ? ["opacity", "transform"] : ["transform"]);
  }
  const titleBaseAlpha = await running.locator(".stitle").evaluate((el) => {
    const m = getComputedStyle(el).color.match(/rgba?\([^,]+,[^,]+,[^,]+(?:,\s*([\d.]+))?\)/);
    return m ? (m[1] === undefined ? 1 : Number(m[1])) : 0;
  });
  expect(titleBaseAlpha).toBeGreaterThanOrEqual(0.55);
  await expect(running.locator(".stitle")).toHaveText((await running.locator(".stitle").getAttribute("title"))!);
  await expect(list.getByRole("listitem").filter({ hasText: "写 hello" }).locator(".stitle .shine")).toHaveCount(0);
  // Running titles size the highlight text via 100cqi so long titles fill the full .stitle width with native
  // ellipsis while leaving room for the trailing wave, and unmarked rows reclaim the empty .smeta gap.
  const runGeom = await running.evaluate((row) => {
    const sl1 = row.querySelector(".sl1")!.getBoundingClientRect();
    const title = row.querySelector(".stitle")!.getBoundingClientRect();
    const smeta = row.querySelector(".smeta")!.getBoundingClientRect();
    const txt = row.querySelector(".stitle .shine-txt")!;
    return {
      sl1Right: sl1.right,
      smetaLeft: smeta.left,
      smetaRight: smeta.right,
      titleWidth: title.width,
      titleRight: title.right,
      txtClientW: txt.clientWidth,
      txtScrollW: txt.scrollWidth,
      txtOverflow: getComputedStyle(txt).textOverflow,
    };
  });
  expect(Math.abs(runGeom.smetaRight - runGeom.sl1Right)).toBeLessThanOrEqual(1);
  expect(runGeom.smetaLeft - runGeom.titleRight).toBeGreaterThanOrEqual(5);
  expect(Math.abs(runGeom.txtClientW - runGeom.titleWidth)).toBeLessThanOrEqual(1.5);
  expect(runGeom.txtScrollW).toBeGreaterThan(runGeom.txtClientW);
  expect(runGeom.txtOverflow).toBe("ellipsis");
  const idleLongRow = list.getByRole("listitem").filter({ hasText: long[0].slice(0, 12) });
  await idleLongRow.click();
  await page.mouse.move(0, 0);
  const idleGeom = await idleLongRow.evaluate((row) => ({
    sl1Right: row.querySelector(".sl1")!.getBoundingClientRect().right,
    titleRight: row.querySelector(".stitle")!.getBoundingClientRect().right,
  }));
  expect(Math.abs(idleGeom.titleRight - idleGeom.sl1Right)).toBeLessThanOrEqual(1);
  // Marked rows still keep breathing room between the title and the mark.
  const waitingRow = list.getByRole("listitem").filter({ hasText: "选颜色" });
  expect((await box(waitingRow.locator(".smeta"))).x - ((await box(waitingRow.locator(".stitle"))).x + (await box(waitingRow.locator(".stitle"))).width)).toBeGreaterThanOrEqual(5);
  // Hovering a long running row shrinks the title cleanly for ⋯ while keeping the highlight text matched to its width.
  await running.hover();
  await expect(running.locator(".rowact")).toBeVisible();
  const runHover = await running.evaluate((row) => {
    const r = row.getBoundingClientRect();
    const title = row.querySelector(".stitle")!.getBoundingClientRect();
    const act = row.querySelector(".rowacts")!.getBoundingClientRect();
    const txt = row.querySelector(".stitle .shine-txt")!;
    return {
      titleWidth: title.width,
      titleRight: title.right,
      actLeft: act.left,
      actRight: act.right,
      rowRight: r.right,
      txtClientW: txt.clientWidth,
      txtScrollW: txt.scrollWidth,
    };
  });
  expect(runHover.actRight).toBeLessThanOrEqual(runHover.rowRight + 1);
  expect(runHover.actLeft - runHover.titleRight).toBeGreaterThanOrEqual(5);
  expect(runHover.txtClientW).toBeGreaterThan(20);
  expect(Math.abs(runHover.txtClientW - runHover.titleWidth)).toBeLessThanOrEqual(1.5);
  expect(runHover.txtScrollW).toBeGreaterThan(runHover.txtClientW);
  await page.mouse.move(0, 0);
  // The overview does not turn while sessions run (each row shows its own work); its one mark is the waiting dot.
  const overview = page.getByRole("button", { name: /^概览/ });
  await expect(overview.locator(".dot-w")).toBeVisible();
  await expect(overview.locator(".busy")).toHaveCount(0);
  // Flush left: a coding row's title starts on the exact same vertical axis as its group's heading text.
  const heading = await box(list.getByRole("group", { name: "进行中" }).locator(".grp-t"));
  expect(Math.abs((await box(running.locator(".stitle"))).x - heading.x)).toBeLessThanOrEqual(1);
  await snap(page, "sidebar-long-titles");

  // With the metadata, the second line starts under the title, the time at its end under the mark.
  await page.getByRole("button", { name: "视图选项" }).click();
  await page.getByRole("menu", { name: "视图选项" }).getByRole("menuitem", { name: /显示/ }).hover();
  await page.getByRole("menu", { name: "显示" }).getByRole("menuitemcheckbox", { name: "元数据" }).click();
  await page.mouse.move(0, 0);
  expect(Math.abs((await box(running.locator(".sl2"))).x - (await box(running.locator(".stitle"))).x)).toBeLessThanOrEqual(1);
  await expect(running.locator(".stime")).toHaveText(/^\d+:\d\d$/);
  const edge = async (l: ReturnType<typeof page.locator>) => (await box(l)).x + (await box(l)).width;
  expect(Math.abs((await edge(running.locator(".stime"))) - (await edge(running.locator(".smeta"))))).toBeLessThanOrEqual(1);
  await expect(list.getByRole("listitem").filter({ hasText: "写 hello" }).locator(".stime")).toHaveText(/^(刚刚|\d+ 分钟前|\d+ 小时前)$/);
  // The project and the machine it runs on; this machine's sessions carry no cloud.
  const hello = list.getByRole("listitem").filter({ hasText: "写 hello" });
  await expect(hello.locator(".sl2t")).toHaveText(/^demo · \S/);
  await expect(hello.locator(".sremote")).toHaveCount(0);
  await snap(page, "sidebar-metadata");
  await app.close();
});

// macOS: the window is see-through where the sidebar is, so the system's
// sidebar material shows there; the content stays opaque. The top band is 44
// high with the traffic lights in its middle, and the sidebar toggle sits
// right after them, shown or hidden.
test("the sidebar shows the window's material; the toggle sits after the traffic lights", async () => {
  test.skip(process.platform !== "darwin", "macOS only");
  const { app, page } = await launch();
  await expect(page.getByRole("heading", { name: "概览" })).toBeVisible();
  expect(await app.evaluate(({ BrowserWindow }) => BrowserWindow.getAllWindows()[0].getBackgroundColor())).toMatch(/^#0{6}(00)?$|^#00000000$/i);
  const bg = (sel: string) => page.locator(sel).first().evaluate((e) => getComputedStyle(e).backgroundColor);
  expect(await bg("body")).toBe("rgba(0, 0, 0, 0)");
  const side = await bg(".side");
  const alpha = Number(side.match(/rgba?\([^)]*,\s*([\d.]+)\)$/)?.[1] ?? 1);
  expect(alpha).toBeLessThan(0.5);
  expect(await bg(".content")).not.toMatch(/rgba\(.*,\s*0(\.\d+)?\)$/);
  expect(await app.evaluate(({ BrowserWindow }) => BrowserWindow.getAllWindows()[0].getWindowButtonPosition())).toEqual({ x: 12, y: 15 });
  expect((await page.locator(".side-top").boundingBox())!.height).toBe(44);
  expect((await page.locator(".ctool").boundingBox())!.height).toBe(44);
  const toggle = (await page.getByRole("button", { name: "隐藏边栏" }).boundingBox())!;
  expect(toggle.x).toBeGreaterThanOrEqual(77);
  expect(toggle.x).toBeLessThanOrEqual(81);
  // On the lights' line: 14 high from y 15.
  expect(Math.abs(toggle.y + toggle.height / 2 - 22)).toBeLessThanOrEqual(1);
  await page.getByRole("button", { name: "隐藏边栏" }).click();
  // Hidden, the sidebar is gone; the content fills the window, and the toggle that shows it again keeps its place.
  await expect(page.getByRole("complementary", { name: "边栏" })).toHaveCount(0);
  await expect.poll(async () => Math.round((await page.locator(".content").boundingBox())!.x)).toBe(0);
  const show = (await page.getByRole("button", { name: "显示边栏" }).boundingBox())!;
  expect(Math.abs(show.x - toggle.x)).toBeLessThanOrEqual(1);
  expect(Math.abs(show.y + show.height / 2 - 22)).toBeLessThanOrEqual(1);
  // Chromium resolves -webkit-app-region in DOM order (ignoring z-index): no later drag region may cover the toggle.
  expect(await effectiveAppRegionAt(page, show.x + show.width / 2, show.y + show.height / 2)).toBe("no-drag");
  await page.getByRole("button", { name: "显示边栏" }).click();
  await expect.poll(async () => Math.round((await page.getByRole("complementary", { name: "边栏" }).boundingBox())!.width)).toBe(288);
  await app.close();
});

// The avatar at the sidebar's foot opens the account menu upward, as wide as
// the foot and opaque over the list; it is used with the mouse and with the
// keyboard, as a native menu.
test("the avatar opens the account menu above it, opaque, by mouse and keyboard", async () => {
  const { app, page } = await launch();
  const avatar = page.getByRole("button", { name: "账号与设置" });
  const menu = page.getByRole("menu", { name: "账号与设置" });
  const item = (name: string) => menu.getByRole("menuitem", { name: new RegExp(`^${name}`) });
  await avatar.click();
  await expect(avatar).toHaveAttribute("aria-expanded", "true");
  // The account and its link at the head, then only what is used most.
  await expect(menu.getByRole("menuitem")).toHaveText(
    onMac ? [/已连接/, "连接 agent…⇧⌘N", "设置…⌘,"] : [/已连接/, "连接 agent…Ctrl+Shift+N", "设置…Ctrl+,"],
  );
  await expect(menu.locator(".acct-head")).toHaveAttribute("data-link", "connected");
  await menu.evaluate((el) => Promise.all(el.getAnimations().map((x) => x.finished))); // it rises into place
  const a = (await avatar.boundingBox())!;
  const m = (await menu.boundingBox())!;
  expect(m.y + m.height).toBeLessThanOrEqual(a.y);
  expect(Math.abs(m.x - a.x)).toBeLessThan(1);
  expect(Math.abs(m.width - a.width)).toBeLessThan(1);
  const background = await menu.evaluate((el) => getComputedStyle(el).backgroundColor);
  expect(background).toMatch(/^rgb\(/); // no alpha: the list doesn't show through
  await snap(page, "account-menu");

  // 连接 agent… opens its sheet, and the menu closes.
  await item("连接 agent").click();
  await expect(menu).toHaveCount(0);
  const sheet = page.getByRole("dialog", { name: "连接你的 Agent" });
  await expect(sheet).toBeVisible();
  await page.keyboard.press("Escape");
  await expect(sheet).toBeHidden();

  // A click elsewhere closes it; so does Esc, back to the avatar.
  await avatar.click();
  await page.getByRole("heading", { name: "概览", level: 1 }).click();
  await expect(menu).toHaveCount(0);
  await avatar.click();
  await page.keyboard.press("Escape");
  await expect(menu).toHaveCount(0);
  await expect(avatar).toBeFocused();

  // From the keyboard: the first item, the account, is chosen at once, the arrows go round, ↩ picks.
  const head = menu.locator(".acct-head");
  await page.keyboard.press("Enter");
  await expect(head).toBeFocused();
  await page.keyboard.press("ArrowUp");
  await expect(item("设置")).toBeFocused();
  await page.keyboard.press("ArrowDown");
  await expect(head).toBeFocused();
  // Waiting from before the key: the window may open before the menu is checked.
  const opened = app.waitForEvent("window", (w) => w.url().includes("#settings"));
  await page.keyboard.press("Enter");
  const settings = await opened;
  await expect(settings.getByRole("main", { name: "账号与设备" })).toBeVisible();
  await app.close();
});

/** The titles of the list's groups, top to bottom. */
const groups = async (page: Page) => (await sessionList(page)).locator(".grp-h").allInnerTexts();

/**
 * Last -webkit-app-region ("drag" | "no-drag") covering (x, y) in document order, matching Chromium's
 * CollectDraggableRegions + Electron's DraggableRegionsToSkRegion evaluation (which ignores z-index).
 */
async function effectiveAppRegionAt(page: Page, x: number, y: number): Promise<string | null> {
  return page.evaluate(({ x, y }) => {
    let last: string | null = null;
    for (const el of document.querySelectorAll("*")) {
      const style = getComputedStyle(el);
      const region = style.getPropertyValue("-webkit-app-region") || style.getPropertyValue("app-region");
      if (region !== "drag" && region !== "no-drag") continue;
      if (style.visibility === "hidden" || style.display === "none") continue;
      const r = el.getBoundingClientRect();
      if (r.width > 0 && r.height > 0 && x >= r.left && x <= r.right && y >= r.top && y <= r.bottom) {
        last = region;
      }
    }
    return last;
  }, { x, y });
}

test("the view menu groups, sorts and shows the list from submenus, opaque over it, and is kept for next time", async () => {
  const profile = fs.mkdtempSync(path.join(os.tmpdir(), "hmdesk-"));
  let { app, page } = await launch(fixture.socket, { profile });
  const list = (await sessionList(page));
  const button = page.getByRole("button", { name: "视图选项" });
  const menu = page.getByRole("menu", { name: "视图选项" });

  // Each row of the menu says what it is set to.
  await button.click();
  await expect(menu.getByRole("menuitem")).toHaveText(["分组按状态", "排序最新在前", "显示嵌套"]);
  // It opens leftward from its button, over the sidebar.
  const [m, b, side] = await Promise.all([menu.boundingBox(), button.boundingBox(), page.locator(".side").boundingBox()]);
  expect(Math.abs(m!.x + m!.width - (b!.x + b!.width))).toBeLessThanOrEqual(1);
  expect(m!.x).toBeGreaterThanOrEqual(side!.x);
  const background = await menu.evaluate((el) => getComputedStyle(el).backgroundColor);
  expect(background).toMatch(/^rgb\(/); // no alpha: the list doesn't show through
  await menu.getByRole("menuitem", { name: /分组/ }).hover();
  const group = page.getByRole("menu", { name: "分组" });
  await expect(group.getByRole("menuitemradio")).toHaveText(["按派活的人", "按状态", "按日期", "按项目", "按 Agent", "按环境"]);
  // By status, until the owner picks a view (docs/her-team.md §16).
  await expect(group.getByRole("menuitemradio", { name: "按状态" })).toHaveAttribute("aria-checked", "true");
  await expect(list.getByRole("group", { name: "已结束" })).toContainText("写 hello");
  await snap(page, "view-menu");
  await group.getByRole("menuitemradio", { name: "按派活的人" }).click();
  await expect(list.getByRole("group", { name: "bot 派的" })).toContainText("写 hello");
  await button.click();
  await menu.getByRole("menuitem", { name: /分组/ }).hover();
  await group.getByRole("menuitemradio", { name: "按 Agent" }).click();
  await expect(menu).toHaveCount(0);
  await expect(list.getByRole("group", { name: "Gemini CLI" })).toContainText("写 hello");
  // By project: a group for each, named as the project.
  await button.click();
  await menu.getByRole("menuitem", { name: /分组/ }).hover();
  await group.getByRole("menuitemradio", { name: "按项目" }).click();
  await expect(list.getByRole("group", { name: "demo" })).toContainText("写 hello");

  // From the keyboard: → opens a submenu, ↓ moves, ↩ chooses.
  await page.mouse.move(0, 0);
  await button.focus();
  await page.keyboard.press("Enter");
  await expect(menu.getByRole("menuitem", { name: /分组/ })).toBeFocused();
  await page.keyboard.press("ArrowRight");
  await expect(group.getByRole("menuitemradio", { name: "按派活的人" })).toBeFocused();
  await page.keyboard.press("ArrowDown");
  await page.keyboard.press("ArrowDown");
  await page.keyboard.press("Enter");
  await expect(menu).toHaveCount(0);
  await expect(button).toBeFocused();
  expect((await groups(page))[0]).toBe("今天");

  // Oldest first turns the days around, and each day's sessions.
  const today = list.getByRole("group", { name: "今天" }).locator(".stitle");
  const newest = await today.first().innerText();
  await button.click();
  await menu.getByRole("menuitem", { name: /排序/ }).hover();
  const sort = page.getByRole("menu", { name: "排序" });
  await expect(sort.getByRole("menuitemradio")).toHaveText(["默认（进行中按创建）", "创建时间", "最后活跃时间", "最新在前", "最早在前"]);
  await sort.getByRole("menuitemradio", { name: "最早在前" }).click();
  await expect(today.last()).toHaveText(newest);

  // With the metadata, each row says its project and the machine it runs on.
  await expect(list).not.toContainText(/demo · \S/);
  await button.click();
  await menu.getByRole("menuitem", { name: /显示/ }).hover();
  await page.getByRole("menu", { name: "显示" }).getByRole("menuitemcheckbox", { name: "元数据" }).click();
  await expect(list).toContainText(/demo · \S/);
  await expect(list).not.toContainText("→");
  await snap(page, "view-metadata");

  // The view stays as it was left.
  await app.close();
  ({ app, page } = await launch(fixture.socket, { profile }));
  await expect((await sessionList(page))).toContainText("写 hello");
  expect((await groups(page)).at(-1)).toBe("今天");
  await expect((await sessionList(page))).toContainText(/demo · \S/);
  await page.getByRole("button", { name: "视图选项" }).click();
  await expect(page.getByRole("menu", { name: "视图选项" }).getByRole("menuitem")).toHaveText(["分组按日期", "排序最早在前", "显示元数据、嵌套"]);
  await app.close();
});

test("a group's heading collapses and opens it, in every grouping, and stays so next time", async () => {
  const profile = fs.mkdtempSync(path.join(os.tmpdir(), "hmdesk-"));
  let { app, page } = await launch(fixture.socket, { profile });
  const list = (await sessionList(page));
  const heading = (name: string) => list.getByRole("group", { name }).getByRole("button", { name: new RegExp(`^${name}`) });
  const rows = (name: string) => list.getByRole("group", { name }).getByRole("listitem");
  const groupBy = async (name: string) => {
    await page.getByRole("button", { name: "视图选项" }).click();
    await page.getByRole("menu", { name: "视图选项" }).getByRole("menuitem", { name: /分组/ }).hover();
    await page.getByRole("menu", { name: "分组" }).getByRole("menuitemradio", { name }).click();
  };
  await groupBy("按状态");

  await expect(heading("已结束")).toHaveAttribute("aria-expanded", "true");
  await expect(rows("已结束")).not.toHaveCount(0);
  const openGap = await list.getByRole("group", { name: "进行中" }).locator(".grp-hrow").evaluate((el) => parseFloat(getComputedStyle(el).paddingTop));
  await heading("已结束").click();
  await expect(heading("已结束")).toHaveAttribute("aria-expanded", "false");
  await expect(rows("已结束")).toHaveCount(0);
  await expect(rows("进行中")).not.toHaveCount(0); // only that group
  await expect(list.locator(".endrow")).toContainText("没有更早的任务了");
  await snap(page, "sidebar-collapsed");

  // Shutting the rest surfaces each group's most pressing mark at the heading's end, tightens consecutive shut rows,
  // swaps the mark for the caret on hover, and drops "no earlier tasks" when nothing is open.
  await heading("需要处理").click();
  await heading("进行中").click();
  await page.mouse.move(0, 0);
  await expect(heading("需要处理").locator(".grp-tail .dot-w")).toBeVisible();
  await expect(heading("进行中").locator(".grp-tail .run-dots")).toBeVisible();
  const shutGap = await list.getByRole("group", { name: "进行中" }).locator(".grp-hrow").evaluate((el) => parseFloat(getComputedStyle(el).paddingTop));
  expect(shutGap).toBeLessThan(openGap);
  // The shut rows tighten with a transition, moving the heading under the pointer: hover once it has settled.
  await expect(async () => {
    await heading("进行中").hover();
    await expect(heading("进行中").locator(".grp-caret")).toHaveCSS("opacity", "1", { timeout: 1_000 });
    await expect(heading("进行中").locator(".grp-tail .run-dots")).toHaveCSS("opacity", "0", { timeout: 1_000 });
  }).toPass({ timeout: 15_000 });
  await expect(list.locator(".endrow")).not.toContainText("没有更早的任务了");
  await expect(list.locator(".endrow")).toContainText("显示已归档");

  // By date, its groups collapse on their own; the status groups keep theirs.
  await groupBy("按日期");
  await expect(rows("今天")).not.toHaveCount(0);
  await heading("今天").click();
  await expect(rows("今天")).toHaveCount(0);

  await app.close();
  ({ app, page } = await launch(fixture.socket, { profile }));
  const again = (await sessionList(page));
  await expect(again.getByRole("group", { name: "今天" }).getByRole("button", { name: /^今天/ })).toHaveAttribute("aria-expanded", "false");
  await expect(again.getByRole("group", { name: "今天" }).getByRole("listitem")).toHaveCount(0);
  await again.getByRole("group", { name: "今天" }).getByRole("button", { name: /^今天/ }).click();
  await expect(again.getByRole("group", { name: "今天" }).getByRole("listitem")).not.toHaveCount(0);
  await app.close();
});

test("a row's ⋯ menu renames in place, archives, and deletes once confirmed, interrupting a running turn", async () => {
  await cli("session", "start", "--project", "demo", "--agent", "gemini", "--title", "改个名字", "--prompt", "say 好", "--wait");
  await cli("session", "start", "--project", "demo", "--agent", "gemini", "--title", "还在跑的", "--prompt", "shell sleep 1800");
  const { app, page } = await launch();
  const list = (await sessionList(page));
  const row = (title: string) => list.getByRole("listitem").filter({ hasText: title });
  const more = async (title: string) => {
    // Hover again if the row moves from under the pointer (one just unarchived comes back and the list settles) and hides ⋯.
    await expect(async () => {
      await row(title).hover();
      await row(title).getByRole("button", { name: "更多操作" }).click({ timeout: 2_000 });
    }).toPass({ timeout: 15_000 });
    return page.getByRole("menu", { name: "更多操作" });
  };

  // Hovering an archivable row reveals quick archive + ⋯ (24×24) without shifting row height; pin stays in ⋯.
  const idleRow = row("改个名字");
  const idleBefore = (await idleRow.boundingBox())!;
  const quickArchive = idleRow.getByRole("button", { name: "归档" });
  const quickMore = idleRow.getByRole("button", { name: "更多操作" });
  // Measured under the pointer, hovered again if the list settles and the row is drawn anew meanwhile.
  let idleHover = idleBefore;
  let archiveBox = idleBefore;
  await expect(async () => {
    await page.locator(".side-h").hover();
    await idleRow.hover();
    await expect(quickArchive).toBeVisible({ timeout: 2_000 });
    await expect(quickMore).toBeVisible({ timeout: 2_000 });
    await expect(idleRow.getByRole("button", { name: "置顶" })).toHaveCount(0);
    idleHover = (await idleRow.boundingBox({ timeout: 2_000 }))!;
    archiveBox = (await quickArchive.boundingBox({ timeout: 2_000 }))!;
  }).toPass({ timeout: 20_000 });
  expect(idleHover.height).toBe(idleBefore.height);
  expect(Math.round(archiveBox.width)).toBe(24);
  expect(Math.round(archiveBox.height)).toBe(24);
  await quickArchive.hover();
  await snap(page, "row-hover-archive");
  await page.emulateMedia({ colorScheme: "dark" });
  await snap(page, "row-hover-archive-dark");
  await page.emulateMedia({ colorScheme: "light" });

  // Quick archive moves the row out; showing archived reveals quick unarchive to restore it.
  // Re-hover if emulateMedia / list settling dropped :hover and hid the row action button.
  await expect(async () => {
    await idleRow.hover();
    await quickArchive.click({ timeout: 2_000 });
  }).toPass({ timeout: 15_000 });
  await expect(idleRow).toHaveCount(0);
  await list.getByRole("button", { name: "显示已归档" }).click();
  await expect(idleRow).toBeVisible();
  await expect(async () => {
    await idleRow.hover();
    await idleRow.getByRole("button", { name: "取消归档" }).click({ timeout: 2_000 });
  }).toPass({ timeout: 15_000 });
  await list.getByRole("button", { name: "隐藏已归档" }).click();
  await expect(idleRow).toBeVisible();

  // ⋯ menu: pin, rename, archive, then delete after a line.
  let menu = await more("改个名字");
  await expect(menu.getByRole("menuitem")).toHaveText(["置顶", "重命名", "归档", "删除…"]);
  await snap(page, "row-menu");
  await page.keyboard.press("Escape");
  await expect(menu).toHaveCount(0);

  // Double-clicking a row renames in place without shifting its text or height; Esc cancels, ↩ saves and updates the header too.
  const targetRow = row("改个名字");
  const beforeRow = (await targetRow.boundingBox())!;
  const beforeTitle = (await targetRow.locator(".stitle").boundingBox())!;
  await targetRow.dblclick();
  const field = list.getByRole("textbox", { name: "任务标题" });
  await expect(field).toBeFocused();
  await expect(field).toHaveValue("改个名字");
  expect(await field.evaluate((el: HTMLInputElement) => [el.selectionStart, el.selectionEnd])).toEqual([0, 4]);
  const duringRow = (await list.locator(".srow.renaming").boundingBox())!;
  const fieldBox = (await field.boundingBox())!;
  expect(duringRow.height).toBe(beforeRow.height);
  expect(Math.abs(fieldBox.x + 4 - beforeTitle.x)).toBeLessThanOrEqual(1);
  await expect(list.locator(".srow.renaming .rowact")).toHaveCount(0);
  await field.fill("不要这个");
  await field.press("Escape");
  await expect(field).toHaveCount(0);
  await expect(row("改个名字")).toBeVisible();

  await row("改个名字").dblclick();
  await expect(field).toBeFocused();
  await field.fill("双击改好的名字");
  await snap(page, "row-dblclick-rename");
  await page.emulateMedia({ colorScheme: "dark" });
  await snap(page, "row-dblclick-rename-dark");
  await page.emulateMedia({ colorScheme: "light" });
  await field.press("Enter");
  await expect(row("双击改好的名字")).toBeVisible();
  await expect(page.getByRole("heading", { name: "双击改好的名字" })).toBeVisible();
  await expect(row("改个名字")).toHaveCount(0);

  // Rename from ⋯ works the same way: ↩ saves the new one.
  menu = await more("双击改好的名字");
  await menu.getByRole("menuitem", { name: "重命名" }).click();
  await expect(field).toBeFocused();
  await expect(field).toHaveValue("双击改好的名字");
  await field.fill("新的名字");
  await snap(page, "row-rename");
  await field.press("Enter");
  await expect(row("新的名字")).toBeVisible();
  await expect(row("双击改好的名字")).toHaveCount(0);

  // Delete asks first; canceling keeps it.
  menu = await more("新的名字");
  await menu.getByRole("menuitem", { name: "删除…" }).click();
  const dialog = page.getByRole("dialog", { name: "删除「新的名字」？" });
  await expect(dialog).toContainText("任务记录、对话和工作区会被永久删除，无法恢复。agent 做的改动仍保留在分支");
  await snap(page, "row-delete-confirm");
  await dialog.getByRole("button", { name: "取消" }).click();
  await expect(row("新的名字")).toBeVisible();
  menu = await more("新的名字");
  await menu.getByRole("menuitem", { name: "删除…" }).click();
  await dialog.getByRole("button", { name: "删除" }).click();
  await expect(page.getByText("已删除「新的名字」")).toBeVisible();
  await expect(row("新的名字")).toHaveCount(0);

  // A running session hides the quick archive button and disables archive in ⋯, while deleting interrupts its turn first.
  await expect(row("还在跑的")).toBeVisible();
  await row("还在跑的").hover();
  await expect(row("还在跑的").getByRole("button", { name: "归档" })).toHaveCount(0);
  menu = await more("还在跑的");
  await expect(menu.getByRole("menuitem", { name: "归档" })).toBeDisabled();
  await menu.getByRole("menuitem", { name: "删除…" }).click();
  const running = page.getByRole("dialog", { name: "删除「还在跑的」？" });
  await expect(running).toContainText("这一轮还在进行，会先被打断。");
  await running.getByRole("button", { name: "删除" }).click();
  await expect(row("还在跑的")).toHaveCount(0, { timeout: 30_000 });
  expect(await cli("session", "list")).not.toContain("还在跑的");
  await app.close();
});

// Narrowing the window, what is beside the conversation gives way, the right
// side first: the info card, then the sidebar, until the conversation is
// alone. What gave way can still be asked for: it shows over the conversation
// for now, and goes with Esc, a click beside it or another choice. Widened
// again, both are back as the owner had them.
test("a narrow window hides the info card, then the sidebar; asked for, they show over", async () => {
  const { app, page } = await launch();
  const resize = async (width: number) => {
    // Native window sizes can be clamped to the runner's display; exercise the layout at each viewport width.
    await page.setViewportSize({ width, height: 800 });
    await expect.poll(() => page.evaluate(() => innerWidth)).toBe(width);
  };
  const main = page.locator(".mainwrap");
  const sidebar = page.getByRole("complementary", { name: "边栏" });
  const card = page.getByRole("complementary", { name: "任务信息" });
  const info = page.getByRole("button", { name: "信息面板", exact: true });
  const showSidebar = page.getByRole("button", { name: "显示边栏" });
  const conversation = page.locator(".dmain");
  const docked = async () => ({ sidebar: !/\bnoside\b/.test((await main.getAttribute("class"))!), card: await page.locator(".dwrap.dock").count() === 1 });

  // 1440: the sidebar, the session and its card; two columns and the card, no list column.
  await resize(1440);
  await (await sessionList(page)).getByText("写 hello", { exact: true }).click();
  await expect(card).toBeVisible();
  expect(await docked()).toEqual({ sidebar: true, card: true });
  await expect(page.locator(".slist")).toHaveCount(0);

  // 1000: no room for the card beside the conversation; the sidebar stays.
  await resize(1000);
  await expect(card).toHaveCount(0);
  await expect(info).toHaveAttribute("aria-pressed", "false");
  expect(await docked()).toEqual({ sidebar: true, card: false });
  await expect.poll(async () => Math.round((await conversation.boundingBox())!.width)).toBe(1000 - 288);
  await snap(page, "layout-1000");
  // Asked for, the card shows over the conversation, which keeps its width; Esc puts it away.
  await info.click();
  await expect(card).toBeVisible();
  await expect(info).toHaveAttribute("aria-pressed", "true");
  expect(await docked()).toEqual({ sidebar: true, card: false });
  await snap(page, "layout-1000-card-over");
  await page.keyboard.press("Escape");
  await expect(card).toHaveCount(0);

  // 800: the sidebar is hidden; the conversation has the window.
  await resize(800);
  await expect(sidebar).toHaveCount(0);
  expect(await docked()).toEqual({ sidebar: false, card: false });
  await expect.poll(async () => Math.round((await conversation.boundingBox())!.width)).toBe(800);
  await snap(page, "layout-800");
  // Asked for, the sidebar shows over the session, which stays where it is; a click beside it puts it away.
  const showBox = (await showSidebar.boundingBox())!;
  expect(await effectiveAppRegionAt(page, showBox.x + showBox.width / 2, showBox.y + showBox.height / 2)).toBe("no-drag");
  await showSidebar.click();
  await expect(main).toHaveClass(/\bpeek\b/);
  await expect.poll(async () => Math.round((await sidebar.boundingBox())!.width)).toBe(288);
  expect(Math.round((await conversation.boundingBox())!.width)).toBe(800);
  const peekHide = (await sidebar.getByRole("button", { name: "隐藏边栏" }).boundingBox())!;
  const peekSearch = (await sidebar.getByRole("button", { name: "搜索" }).boundingBox())!;
  expect(await effectiveAppRegionAt(page, peekHide.x + peekHide.width / 2, peekHide.y + peekHide.height / 2)).toBe("no-drag");
  expect(await effectiveAppRegionAt(page, peekSearch.x + peekSearch.width / 2, peekSearch.y + peekSearch.height / 2)).toBe("no-drag");
  expect(await effectiveAppRegionAt(page, 700, 22)).toBe("no-drag");
  await snap(page, "layout-800-sidebar-over");
  await page.locator(".peek-scrim").click({ position: { x: 700, y: 400 } });
  await expect(main).not.toHaveClass(/\bpeek\b/);
  // Choosing from it puts it away too: a page, or a session.
  await showSidebar.click();
  await sidebar.getByRole("button", { name: /^概览/ }).click();
  await expect(main).not.toHaveClass(/\bpeek\b/);
  await expect(page.locator(".peek-scrim")).toHaveCount(0);
  await expect(sidebar).toHaveCount(0);
  await (await sessionList(page)).getByText("写 hello", { exact: true }).click();
  await expect(main).not.toHaveClass(/\bpeek\b/);
  await expect(page.getByRole("heading", { name: "写 hello" })).toBeVisible();
  // The card, asked for here, shows over the conversation too.
  await info.click();
  await expect(card).toBeVisible();
  await snap(page, "layout-800-card-over");
  await page.keyboard.press("Escape");

  // Wide again, both are back beside it as they were.
  await resize(1440);
  await expect(card).toBeVisible();
  expect(await docked()).toEqual({ sidebar: true, card: true });

  // Hidden by the owner, it stays hidden from page to page; the card keeps its place.
  await sidebar.getByRole("button", { name: "隐藏边栏" }).click();
  await resize(1240);
  await expect(card).toBeVisible();
  expect(await docked()).toEqual({ sidebar: false, card: true });
  await app.evaluate(({ Menu }) => Menu.getApplicationMenu()?.getMenuItemById("overview")?.click());
  await expect(page.getByRole("heading", { name: "概览", level: 1 })).toBeVisible();
  await expect(sidebar).toHaveCount(0);
  await showSidebar.click();
  expect(await docked()).toEqual({ sidebar: true, card: false });

  // The window goes no narrower than the conversation alone.
  await app.evaluate(({ BrowserWindow }) => BrowserWindow.getAllWindows()[0].setSize(300, 800));
  await expect.poll(() => app.evaluate(({ BrowserWindow }) => BrowserWindow.getAllWindows()[0].getSize()[0])).toBe(480);
  await resize(480);
  await snap(page, "layout-480");
  // The overview fits it too: nothing wider than the window.
  await showSidebar.click();
  await sidebar.getByRole("button", { name: /^概览/ }).click();
  await expect(main).not.toHaveClass(/\bpeek\b/);
  // The map scales to its measured width in ResizeObserver, after the page mounts.
  await expect.poll(() => page.evaluate(() => [...document.querySelectorAll(".content *")]
    .filter((e) => e.getBoundingClientRect().right > innerWidth + 1)
    .map((e) => ({ tag: e.tagName, class: e.getAttribute("class"), right: e.getBoundingClientRect().right })))).toEqual([]);
  await snap(page, "layout-480-overview");
  await app.close();
});

test("the sidebar edge shows an accent line on hover, drags to resize, persists, and resets on double-click", async () => {
  const { app, page } = await launch();
  const sidebar = page.getByRole("complementary", { name: "边栏" });
  const grip = page.getByRole("separator", { name: "调整边栏宽度" });
  const sideWidth = async () => Math.round((await sidebar.boundingBox())!.width);

  await expect.poll(sideWidth).toBe(288);
  await expect(grip).toBeVisible();
  expect(await grip.evaluate((el) => getComputedStyle(el).cursor)).toBe("col-resize");

  // Even inside the top titlebar row, the handle stays interactive (no-drag) and lights up on hover.
  const gBox = (await grip.boundingBox())!;
  expect(await effectiveAppRegionAt(page, gBox.x + gBox.width / 2, 22)).toBe("no-drag");
  expect(await grip.evaluate((el) => Number(getComputedStyle(el, "::after").opacity))).toBe(0);
  await page.mouse.move(gBox.x + gBox.width / 2, gBox.y + 120);
  await expect.poll(() => grip.evaluate((el) => Number(getComputedStyle(el, "::after").opacity))).toBe(1);
  await snap(page, "sidebar-grip-hover");

  // Drag right +60px: updates smoothly to 348px and survives reload.
  await page.mouse.down();
  await page.mouse.move(gBox.x + gBox.width / 2 + 60, gBox.y + 120, { steps: 6 });
  await page.mouse.up();
  await expect.poll(sideWidth).toBe(348);
  await expect(grip).toHaveAttribute("aria-valuenow", "348");
  await page.reload();
  await expect.poll(sideWidth).toBe(348);

  // Dragging beyond bounds clamps to [200, 420].
  const g2 = (await grip.boundingBox())!;
  await page.mouse.move(g2.x + g2.width / 2, g2.y + 120);
  await page.mouse.down();
  await page.mouse.move(40, g2.y + 120, { steps: 6 });
  await page.mouse.up();
  await expect.poll(sideWidth).toBe(200);

  const g3 = (await grip.boundingBox())!;
  await page.mouse.move(g3.x + g3.width / 2, g3.y + 120);
  await page.mouse.down();
  await page.mouse.move(700, g3.y + 120, { steps: 6 });
  await page.mouse.up();
  await expect.poll(sideWidth).toBe(420);

  // Keyboard arrows adjust width; double-click resets back to the 288px default.
  await grip.focus();
  await page.keyboard.press("ArrowLeft");
  await expect.poll(sideWidth).toBe(404);
  await grip.dblclick();
  await expect.poll(sideWidth).toBe(288);

  await app.close();
});
