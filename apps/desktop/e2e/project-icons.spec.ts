import { expect, test, type Locator, type Page } from "@playwright/test";
import { execFileSync } from "node:child_process";
import fs from "node:fs";
import os from "node:os";
import path from "node:path";
import { cli, fixture, launch, pickFrom, sessionList, snap } from "./app";

// Projects' icons (docs/project-icons.md) in the app's list and on a new session's page: found in the project's
// files, changed in the panel, followed as the files change, kept through a restart and while the machine is offline.
// The tests follow one another.

const profile = fs.mkdtempSync(path.join(os.tmpdir(), "hmicons-"));

async function groupBy(page: Page, by: string): Promise<void> {
  await page.getByRole("button", { name: "视图选项" }).click();
  await page.getByRole("menu", { name: "视图选项" }).getByRole("menuitem", { name: /分组/ }).hover();
  await page.getByRole("menu", { name: "分组" }).getByRole("menuitemradio", { name: by }).click();
}

async function byProject(page: Page): Promise<Locator> {
  const list = await sessionList(page);
  await groupBy(page, "按项目");
  await expect(list.getByRole("group", { name: "demo" })).toBeVisible();
  return list;
}

const icon = (page: Page, name: string) => page.getByTestId(`project-icon-${name}`);
const src = (at: Locator) => at.locator("img").getAttribute("src");

/** What this Mac's hermeshd's looks at projects came to so far. */
async function looks(): Promise<{ same: number; index: number; found: number }> {
  const text = await (await fetch(fixture.metrics!)).text();
  const n = (r: string) => Number(text.match(new RegExp(`^hermesh_project_icon_looks_total\\{result="${r}"\\} (\\d+)`, "m"))?.[1] ?? 0);
  return { same: n("same"), index: n("index"), found: n("found") };
}

test("found in the files, changed in the panel", async () => {
  const { app, page } = await launch(fixture.socket, { profile });
  try {
    const list = await byProject(page);
    await expect(icon(page, "aurora").locator("img")).toBeVisible();
    await expect(icon(page, "billing").locator("img")).toBeVisible(); // on work-mac
    await expect(icon(page, "demo")).toHaveText("D"); // no icon in it: a colour block

    // Wherever groups have icons, a name stands level with its icon and starts where the navigation's labels do; its
    // sessions' titles start flush with the icon.
    const box = async (at: Locator) => (await at.boundingBox())!;
    for (const [by, first, mark] of [["按 Agent", "Gemini CLI", ".grp-logo"], ["按环境", "这台 Mac", ".grp-dev"], ["按项目", "aurora", ".picon"]] as const) {
      await groupBy(page, by);
      const at = list.getByRole("group", { name: first, exact: true });
      const logo = await box(at.locator(mark));
      const name = await box(at.locator(".grp-t"));
      expect(name.y + name.height / 2).toBe(logo.y + logo.height / 2);
      expect((await box(at.locator(".stitle").first())).x).toBe(logo.x);
      expect((await box(page.getByTestId("nav-new-thread").locator(".ic + *"))).x).toBe(name.x);
    }
    const group = list.getByRole("group", { name: "aurora" });

    // The name folds the group; the icon does not.
    await group.getByRole("button", { name: "aurora", exact: true }).click();
    await expect(group).not.toContainText("极光的会话");
    await group.getByRole("button", { name: "aurora", exact: true }).click();
    await icon(page, "aurora").click();
    await expect(group).toContainText("极光的会话");
    const panel = page.getByRole("dialog", { name: "aurora 的图标" });
    const icons = panel.getByRole("radiogroup", { name: "图标" });
    const colors = panel.getByRole("radiogroup", { name: "颜色" });
    await expect(icons.getByRole("radio")).toHaveCount(2);
    await expect(icons.getByRole("radio", { name: "favicon.svg" })).toBeChecked();
    await expect(colors.getByRole("radio")).toHaveCount(8);
    await expect(panel.getByRole("switch")).toHaveCount(0);
    await expect(panel.getByRole("button", { name: "恢复自动" })).toHaveCount(0);

    for (const [scheme, dark] of [["light", "dark"], ["dark", "dark"], ["dark", "black"]] as const) {
      await page.emulateMedia({ colorScheme: scheme });
      await page.evaluate((d) => void (document.documentElement.dataset.darkStyle = d), dark);
      await snap(page, `icons-${scheme === "light" ? scheme : dark}`);
    }
    await page.emulateMedia({ colorScheme: "light" });

    // Another icon: at once, the panel staying where it is.
    await panel.evaluate((e) => Promise.all(e.getAnimations().map((a) => a.finished)));
    const at = await panel.boundingBox();
    const found = await src(icon(page, "aurora"));
    await icons.getByRole("radio", { name: "logo.svg" }).click();
    await expect(icons.getByRole("radio", { name: "logo.svg" })).toBeChecked();
    expect(await src(icon(page, "aurora"))).not.toBe(found);
    // A colour, with the letter and without.
    await colors.getByRole("radio", { name: "灰紫" }).click();
    await expect(icon(page, "aurora")).toHaveText("A");
    await expect(icon(page, "aurora").locator(".picon")).toHaveCSS("background-color", "rgb(115, 113, 154)");
    await panel.getByRole("switch", { name: "显示首字母" }).click();
    await expect(icon(page, "aurora")).toHaveText("");
    await expect(icon(page, "demo")).toHaveText("D"); // only this project
    expect(await panel.boundingBox()).toMatchObject({ x: at!.x, y: at!.y });
    await snap(page, "icons-colour");
    await panel.getByRole("button", { name: "重新识别" }).click();
    await expect(panel.getByRole("status")).toHaveText("找到 2 个图标");
    await expect(icon(page, "aurora").locator("img")).toHaveCount(0); // what was chosen stays
    await panel.getByRole("button", { name: "恢复自动" }).click();
    await expect(icons.getByRole("radio", { name: "favicon.svg" })).toBeChecked();
    expect(await src(icon(page, "aurora"))).toBe(found);
    await expect(panel.getByRole("button", { name: "恢复自动" })).toHaveCount(0);

    // From the keyboard; Esc goes back to the icon.
    await page.keyboard.press("Escape");
    await expect(panel).toHaveCount(0);
    await expect(icon(page, "aurora")).toBeFocused();
    await page.keyboard.press("Enter");
    await expect(icons.getByRole("radio", { name: "favicon.svg" })).toBeFocused();
    await page.keyboard.press("ArrowRight");
    await page.keyboard.press("Enter");
    await expect(icons.getByRole("radio", { name: "logo.svg" })).toBeChecked();
    await page.mouse.click(900, 300);
    await expect(panel).toHaveCount(0);

    // work-mac's is changed there.
    await icon(page, "billing").click();
    const there = page.getByRole("dialog", { name: "billing 的图标" });
    await there.getByRole("radio", { name: "橄榄绿" }).click();
    await expect(icon(page, "billing")).toHaveText("B");
    await there.getByRole("button", { name: "恢复自动" }).click();
    await expect(icon(page, "billing").locator("img")).toBeVisible();
    await page.keyboard.press("Escape");

    // A project removed since its session: no machine keeps its icon, so this app keeps the colour.
    await icon(page, "retired").click();
    const gone = page.getByRole("dialog", { name: "retired 的图标" });
    await expect(gone.getByRole("button", { name: "重新识别" })).toHaveCount(0);
    await gone.getByRole("radio", { name: "土黄" }).click();
    await expect(gone.getByRole("radio", { name: "土黄" })).toBeChecked();
    await gone.getByRole("switch", { name: "显示首字母" }).click();
    await expect(icon(page, "retired")).toHaveText("");
    await expect(icon(page, "retired").locator(".picon")).toHaveCSS("background-color", "rgb(138, 122, 92)");
    await page.keyboard.press("Escape");

    // A new session's page shows the same.
    await page.getByTestId("nav-new-thread").click();
    const project = page.getByRole("button", { name: "项目", exact: true });
    await pickFrom(project, page.getByTestId("project-item-aurora"));
    expect(await src(project)).toBe(await src(icon(page, "aurora")));
    await project.click();
    await expect(page.getByTestId("project-item-aurora").locator("img")).toBeVisible();
    await expect(page.getByTestId("project-item-demo").locator(".picon")).toHaveText("D");
    await snap(page, "icons-new-session");
  } finally {
    await app.close();
  }
});

test("a restart finds it kept; a new logo is found when a turn ends", async () => {
  const before = await looks();
  const { app, page } = await launch(fixture.socket, { profile });
  try {
    await sessionList(page);
    await expect(icon(page, "aurora").locator("img")).toBeVisible();
    const chosen = await src(icon(page, "aurora"));
    const after = await looks();
    expect(after.found).toBe(before.found);
    await expect(icon(page, "retired").locator(".picon")).toHaveCSS("background-color", "rgb(138, 122, 92)");
    await icon(page, "retired").click();
    await page.getByRole("dialog", { name: "retired 的图标" }).getByRole("button", { name: "恢复自动" }).click();
    await expect(icon(page, "retired")).toHaveText("R");
    await page.keyboard.press("Escape");

    // What was chosen stays as the files change; what is found follows them.
    fs.copyFileSync(`${fixture.iconRepo!}.next.svg`, path.join(fixture.iconRepo!, "favicon.svg"));
    execFileSync("git", ["add", "-A"], { cwd: fixture.iconRepo! });
    await cli("session", "send", fixture.sessions["极光的会话"]!, "--message", "say 换了标志", "--wait");
    await expect.poll(async () => (await looks()).found).toBe(before.found + 1);
    expect(await src(icon(page, "aurora"))).toBe(chosen);
    await icon(page, "aurora").click();
    const panel = page.getByRole("dialog", { name: "aurora 的图标" });
    await panel.getByRole("button", { name: "恢复自动" }).click();
    await expect(panel.getByRole("radio", { name: "favicon.svg" })).toBeChecked();
    await page.keyboard.press("Escape");
    const now = await src(icon(page, "aurora"));
    expect(now).not.toBe(chosen);
    fs.copyFileSync(path.join(fixture.iconRepo!, "logo.svg"), path.join(fixture.iconRepo!, "favicon.svg"));
    execFileSync("git", ["add", "-A"], { cwd: fixture.iconRepo! });
    await cli("session", "send", fixture.sessions["极光的会话"]!, "--message", "say 又换了", "--wait");
    await expect.poll(() => src(icon(page, "aurora"))).not.toBe(now);
  } finally {
    await app.close();
  }
  // Changed while no app was open and no session ran: found as the app opens.
  const last = (await looks()).found;
  fs.copyFileSync(`${fixture.iconRepo!}.next.svg`, path.join(fixture.iconRepo!, "favicon.svg"));
  execFileSync("git", ["add", "-A"], { cwd: fixture.iconRepo! });
  const again = await launch(fixture.socket, { profile });
  try {
    await expect.poll(async () => (await looks()).found).toBe(last + 1);
  } finally {
    await again.app.close();
  }
});

test("an offline machine's icon is still shown, and cannot be changed", async () => {
  const { app, page } = await launch(fixture.socket, { profile });
  try {
    await sessionList(page);
    await expect(icon(page, "billing").locator("img")).toBeVisible();
    const shown = await src(icon(page, "billing"));
    process.kill(-fixture.otherMac, "SIGTERM");
    await expect(icon(page, "billing")).toHaveClass(/off/, { timeout: 60_000 });
    expect(await src(icon(page, "billing"))).toBe(shown);
    await icon(page, "billing").click();
    const panel = page.getByRole("dialog", { name: "billing 的图标" });
    await expect(panel).toContainText("「work-mac」离线，上线后才能更换");
    for (const b of await panel.getByRole("radio").all()) await expect(b).toBeDisabled();
    await expect(panel.getByRole("button", { name: "重新识别" })).toHaveCount(0);
    await snap(page, "icons-offline");
  } finally {
    await app.close();
  }
  // Also in an app opened while it is: its sessions are not there, but a new session's page lists its projects.
  const again = await launch(fixture.socket, { profile });
  try {
    const { page } = again;
    await page.getByTestId("nav-new-thread").click();
    await pickFrom(page.getByRole("button", { name: "环境" }), page.getByTestId("machine-item-work-mac"));
    await page.getByRole("button", { name: "项目", exact: true }).click();
    await expect(page.getByTestId("project-item-billing").locator("img")).toBeVisible();
  } finally {
    await again.app.close();
  }
});
