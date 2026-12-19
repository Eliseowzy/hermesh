import { expect, test, type ElectronApplication, type Page } from "@playwright/test";
import { randomUUID } from "node:crypto";
import { once } from "node:events";
import fs from "node:fs";
import http from "node:http";
import net, { type AddressInfo } from "node:net";
import os from "node:os";
import path from "node:path";
import { answerMenu, cli, fixture, gitRepo, launch, onWindows, pickAnswers, snap, sys, thisComputer } from "./app";

// The settings window: a window of its own (⌘,), laid out as System
// Settings, for what is set up once and changed rarely.

async function openSettings(app: ElectronApplication, page: Page, tab?: string): Promise<Page> {
  const [win] = await Promise.all([app.waitForEvent("window"), page.evaluate((t) => window.hermesh?.openSettings(t), tab)]);
  await win.waitForLoadState();
  return win;
}

async function api<T = Record<string, never>>(page: Page, method: string, body: object = {}): Promise<T> {
  return page.evaluate(
    async ([m, b]) => {
      const r = await fetch(`app://hermesh/api/hermesh.local.v1.LocalService/${m}`, { method: "POST", headers: { "content-type": "application/json" }, body: JSON.stringify(b) });
      return r.json();
    },
    [method, body] as const,
  );
}

const projects = async (page: Page) => (await api<{ projects?: { path: string; agents?: string[]; workspace?: string }[] }>(page, "ListProjects")).projects ?? [];

const page_ = (settings: Page, name: string) => settings.getByRole("main", { name });
const nav = (settings: Page, name: string) => settings.getByRole("navigation", { name: "设置" }).getByRole("button", { name: new RegExp(`^${name}`) });

test("settings opens on 账号; 授权 lists the grants, one opens its scope, and disconnecting asks first", async () => {
  const profile = fs.mkdtempSync(path.join(os.tmpdir(), "hm-settings-"));
  fs.writeFileSync(path.join(profile, "preferences.json"), JSON.stringify({ notifyFailed: true, notifyTurnDone: false }));
  const { app, page } = await launch(fixture.socket, { profile });
  const settings = await openSettings(app, page);
  await expect(nav(settings, "账号")).toHaveAttribute("aria-current", "page");
  await expect(page_(settings, "账号")).toBeVisible();
  // Its rows are the main sidebar's: a bare line icon in the text's colour, 18px, on a 32px row; no coloured tiles.
  const side = settings.locator(".set-side");
  await expect(side.locator(".set-tile")).toHaveCount(0);
  for (const row of await side.locator(".nav-i").all()) {
    const looks = await row.evaluate((el) => {
      const ic = el.querySelector(":scope > .ic")!;
      return { row: el.getBoundingClientRect().height, ic: ic.getBoundingClientRect().width, colour: getComputedStyle(ic).color === getComputedStyle(el).color };
    });
    expect(looks).toEqual({ row: 32, ic: 18, colour: true });
  }
  await nav(settings, "通用").click();
  const general = page_(settings, "通用");
  await expect(general.getByRole("group", { name: "外观" })).toBeVisible();
  await expect(general.getByRole("combobox", { name: "语言" })).toBeVisible();
  await expect(general.getByRole("switch", { name: "自动下载更新" })).toBeVisible();
  // Starting at login is a switch of its own; the service always runs on after quitting (docs/settings-environments.md §5.4).
  await expect(general.getByRole("switch", { name: "后台运行" })).toHaveCount(0);
  await expect(general.getByRole("switch", { name: "开机自动启动" })).toBeVisible();
  await snap(settings, "settings-general");

  // Notifications, a page of their own.
  await nav(settings, "通知").click();
  const notify = page_(settings, "通知");
  // Requests to connect always notify: said, not a switch that can't be turned.
  await expect(notify.getByRole("switch", { name: "连接请求" })).toHaveCount(0);
  await expect(notify.locator(".frow").filter({ hasText: "连接请求" })).toContainText("一直通知");
  await expect(notify.getByRole("switch", { name: "新任务" })).toHaveAttribute("aria-checked", "false");
  await expect(notify.getByRole("switch", { name: "Her 回复" })).toBeEnabled();
  await expect(notify.getByRole("switch", { name: "Her 提问与审批" })).toBeEnabled();
  const sessions = notify.locator("section").filter({ has: settings.getByRole("heading", { name: "会话", exact: true }) });
  await expect(sessions.getByRole("switch")).toHaveCount(3);
  await expect(sessions.getByRole("switch", { name: "新任务" })).toBeVisible();
  const result = sessions.getByRole("switch", { name: "会话结果" });
  await expect(result).toHaveAttribute("aria-checked", "true");
  await result.click();
  await expect(result).toHaveAttribute("aria-checked", "false");
  // Kept by the main process, which posts the notifications.
  expect((await page.evaluate(() => window.hermesh?.getPreferences()))?.notifyResult).toBe(false);
  // Named after where the icon is on this platform: the menu bar, the notification area, the system tray.
  const badge = process.platform === "win32" ? "通知区域图标显示圆点" : process.platform === "linux" ? "系统托盘图标显示圆点" : "菜单栏图标显示圆点";
  await expect(notify.getByRole("switch", { name: badge })).toHaveAttribute("aria-checked", "true");
  await snap(settings, "settings-notifications");

  await nav(settings, "授权").click();
  await expect(settings).toHaveTitle("授权");
  await settings.getByRole("button", { name: "关于授权" }).click();
  await expect(settings.getByRole("dialog", { name: "关于授权" })).toContainText("GrokBot / Muse / 小豆");
  await expect(settings.getByRole("dialog", { name: "关于授权" })).toContainText("本机自用无需配置");
  // How each way of connecting keeps its key is told here, not down the page.
  await expect(settings.getByRole("dialog", { name: "关于授权" })).toContainText("服务器只转发密文");
  await settings.keyboard.press("Escape"); // closes the popover, not the settings window
  await expect(settings.getByRole("dialog", { name: "关于授权" })).toHaveCount(0);
  const grants = page_(settings, "授权");
  const bot = grants.getByRole("list", { name: "CLI 连接" }).getByRole("button", { name: /bot/ });
  // A row says its project scope and when it was last used, which tells grants apart.
  await expect(bot).toContainText("全部项目");
  await expect(bot).toContainText(/(刚刚|分钟前|小时前)用过/);
  await expect(bot).toContainText("还剩 30 天");
  await snap(settings, "settings-grants");

  // Adding happens in a sheet over the settings window: the first run's connect page.
  await grants.getByRole("button", { name: "连接 agent…" }).click();
  await expect(settings.getByRole("dialog", { name: "连接你的 Agent" })).toBeVisible();
  await settings.keyboard.press("Escape");
  await expect(settings.getByRole("dialog")).toHaveCount(0);

  await bot.click();
  await expect(grants).toContainText("所有项目（包括以后添加的）");
  await expect(grants).toContainText("Gemini CLI");
  await expect(grants).toContainText("还剩 30 天");
  // The rarely needed, folded.
  await expect(grants).not.toContainText(/今天 \d+ 个/);
  await grants.getByRole("button", { name: "更多" }).click();
  await expect(grants).toContainText(/今天 \d+ 个 · 一共 \d+ 个/);
  await snap(settings, "settings-grant");

  await grants.getByRole("button", { name: "断开…" }).click();
  const dialog = settings.getByRole("dialog", { name: "断开「bot」？" });
  await expect(dialog).toContainText("它会立即失去访问");
  await snap(settings, "settings-grants-revoke");
  await dialog.getByRole("button", { name: "取消" }).click();
  await expect(dialog).toBeHidden();

  await grants.getByRole("button", { name: "修改范围…" }).click();
  await expect(settings.getByRole("dialog", { name: "修改「bot」能用什么" })).toBeVisible();
  await settings.keyboard.press("Escape");
  await expect(settings.getByRole("dialog")).toHaveCount(0);

  // ‹ goes back to the list.
  await settings.getByRole("button", { name: "返回授权" }).click();
  await expect(bot).toBeVisible();
  await bot.click();

  // The main window's search, narrowed to this grant.
  await grants.getByRole("button", { name: "更多" }).click();
  await Promise.all([
    settings.waitForEvent("close"),
    grants.getByRole("button", { name: "在主窗口里查看" }).click(),
  ]);
  const palette = page.getByRole("dialog", { name: "搜索任务" });
  await expect(palette.getByRole("button", { name: "授权：bot" })).toBeVisible();
  await expect(palette.getByRole("listbox", { name: "搜索结果" }).getByRole("option").first()).toBeVisible();
  await app.close();
});

test("授权 splits agents by how they connect: the CLI is always there and zero trust, MCP is off until the owner turns it on, and each agent says which it takes", async () => {
  // docs/connect-methods.md. This relay serves MCP; a new owner has MCP connections off.
  const { app, page } = await launch();
  await api(page, "SetMCPAllowed", { allowed: false }); // as a new owner, also when run again against the same daemon
  const status = await api<{ connectAddress: string; mcpUrl: string; relayUrl: string; mcpAllowed?: boolean }>(page, "GetStatus");
  expect(status.mcpAllowed ?? false).toBe(false);
  const server = new URL(status.relayUrl).host;
  const settings = await openSettings(app, page, "grants");
  const grants = page_(settings, "授权");

  // The agents that hold their own key; then MCP, with its switch off and what turning it on risks.
  const cli = grants.getByTestId("cli-section");
  await expect(cli.getByRole("list", { name: "CLI 连接" }).getByRole("button", { name: /bot/ })).toBeVisible();
  const mcp = grants.getByTestId("mcp-section");
  const allow = mcp.getByRole("switch", { name: "允许 MCP 连接" });
  await expect(allow).toHaveAttribute("aria-checked", "false");
  await expect(mcp).toContainText("服务器被攻破时，攻击者可以操控这些连接");
  await snap(settings, "settings-grants-mcp-off");

  // Connect Agent…: the CLI first, with its message whole in itself.
  await grants.getByRole("button", { name: "连接 agent…" }).click();
  const sheet = settings.getByRole("dialog", { name: "连接你的 Agent" });
  const tabs = sheet.getByRole("tablist", { name: "连接方式" });
  await expect(tabs.getByRole("tab", { name: /^CLI/ })).toHaveAttribute("aria-selected", "true");
  await expect(tabs.getByRole("tab", { name: /^CLI/ })).toContainText("推荐");
  await expect(sheet).toContainText("端到端加密 · 零信任架构");
  const text = sheet.getByTestId("connect-text");
  await expect(text).toContainText(`hermesh auth login ${status.connectAddress} --name "Grok Bot"`);
  await expect(text).toContainText("核对码");
  await expect(text).toContainText("不要改用别的方式");
  await expect(text).not.toContainText("/connect"); // nothing in it is read from a server
  await snap(settings, "sheet-connect-cli");
  // A chat app runs no commands: dimmed, marked, and nothing to send it this way.
  const chatgpt = sheet.getByRole("radio", { name: "ChatGPT" });
  await expect(chatgpt).toContainText("仅 MCP");
  await chatgpt.click();
  await expect(sheet.getByTestId("method-blocked")).toContainText("ChatGPT 用不了 CLI");
  await expect(text).toHaveCount(0);
  await snap(settings, "sheet-connect-cli-chat-app");
  // By the CLI, Claude is Claude Code; Hermes Agent takes the CLI.
  await sheet.getByRole("radio", { name: "Claude Code" }).click();
  await expect(text).toContainText('--name "Claude Code"');
  await expect(sheet).toContainText("claude.ai 网页和手机上的对话不能运行命令");
  await sheet.getByRole("radio", { name: "Hermes Agent" }).click();
  await expect(text).toContainText('--name "Hermes Agent"');
  await expect(sheet.getByRole("radio", { name: "OpenClaw" })).toHaveCount(0);

  // MCP: locked, with no address and nothing to send, until it is turned on.
  await tabs.getByRole("tab", { name: /^MCP/ }).click();
  await expect(sheet.getByTestId("mcp-off")).toContainText("MCP 连接未开启");
  await expect(sheet.getByTestId("mcp-off")).toContainText(`密钥由 ${server} 保管`);
  await expect(text).toHaveCount(0);
  await expect(sheet).not.toContainText(status.mcpUrl);
  await snap(settings, "sheet-connect-mcp-off");
  await sheet.getByRole("button", { name: "开启 MCP 连接…" }).click();

  // Turning it on: what it costs, a box to tick, then the signer.
  const on = settings.getByRole("dialog", { name: "开启 MCP 连接？" });
  await expect(on).toContainText(`如果 ${server} 被攻破`);
  await expect(on).toContainText("读写文件、运行命令");
  await expect(on).toContainText("CLI 连接和你自己的设备不受影响");
  const turnOn = on.getByRole("button", { name: "开启", exact: true });
  await expect(turnOn).toBeDisabled();
  await snap(settings, "sheet-mcp-on");
  // Cancel goes back to where it was asked from, still off.
  await on.getByRole("button", { name: "取消" }).click();
  await expect(sheet.getByTestId("mcp-off")).toBeVisible();
  await sheet.getByRole("button", { name: "开启 MCP 连接…" }).click();
  await on.getByRole("checkbox").check();
  await turnOn.click(); // the signer asks the owner, and says yes
  await expect(settings.getByRole("status")).toContainText("已开启 MCP 连接", { timeout: 30_000 });
  expect((await api<{ mcpAllowed?: boolean; mcpInherited?: boolean }>(page, "GetStatus"))).toMatchObject({ mcpAllowed: true });

  // Back on MCP, now with what to send, and who holds the key.
  await expect(tabs.getByRole("tab", { name: /^MCP/ })).toHaveAttribute("aria-selected", "true");
  await expect(sheet).toContainText(`经由 ${server} 连接，由它保管密钥`);
  await expect(text).toContainText(`添加 MCP 服务器 ${status.mcpUrl}`);
  await expect(sheet).toContainText("Grok Bot 也支持 CLI");
  // An app that takes a connector gets the address; its chat can't take the CLI, so no word of it.
  await sheet.getByRole("radio", { name: "ChatGPT" }).click();
  await expect(sheet).toContainText("在 ChatGPT 里添加这个连接器");
  await expect(text).toHaveText(status.mcpUrl);
  await expect(sheet).not.toContainText("也支持 CLI");
  await snap(settings, "sheet-connect-mcp-connector");
  await sheet.getByRole("tab", { name: "发送指令" }).click();
  await expect(text).toContainText("用 MCP 连接 Hermesh");
  // An agent that runs commands is sent to the CLI.
  const hermes = sheet.getByRole("radio", { name: "Hermes Agent" });
  await expect(hermes).toContainText("用 CLI");
  await hermes.click();
  await expect(sheet.getByTestId("method-blocked")).toContainText("Hermes Agent 请用 CLI");
  await sheet.getByTestId("method-blocked").getByRole("button", { name: "改用 CLI" }).click();
  await expect(text).toContainText('--name "Hermes Agent"');
  await settings.keyboard.press("Escape");
  await expect(settings.getByRole("dialog")).toHaveCount(0);

  // The switch is on; turning it off asks first and says what it ends.
  await expect(allow).toHaveAttribute("aria-checked", "true");
  await expect(mcp).toContainText(`${server} 可以在你批准的范围内代表这些连接操作`);
  await snap(settings, "settings-grants-mcp-on");
  await allow.click();
  const off = settings.getByRole("dialog", { name: "关闭 MCP 连接？" });
  await expect(off).toContainText("任何应用都不能再通过 MCP 访问你的电脑");
  await expect(off).toContainText("CLI 连接不受影响");
  await off.getByRole("button", { name: "取消" }).click();
  await expect(allow).toHaveAttribute("aria-checked", "true");
  await allow.click();
  await off.getByRole("button", { name: "关闭", exact: true }).click();
  await expect(settings.getByRole("status")).toContainText("已关闭 MCP 连接", { timeout: 30_000 });
  await expect(allow).toHaveAttribute("aria-checked", "false");
  expect((await api<{ mcpAllowed?: boolean }>(page, "GetStatus")).mcpAllowed ?? false).toBe(false);
  // The agent connected by the CLI is as it was.
  await expect(cli.getByRole("list", { name: "CLI 连接" }).getByRole("button", { name: /bot/ })).toBeVisible();
  await app.close();
});

test("an agent's name and icon change together: an app's logo, or a picture of the owner's, kept in its grant and shown in the list", async () => {
  const { app, page } = await launch();
  const settings = await openSettings(app, page, "grants");
  const grants = page_(settings, "授权");
  const list = grants.getByRole("list", { name: "CLI 连接" });
  await list.getByRole("button", { name: /bot/ }).click();
  const grant = async () => (await api<{ clients?: { label: string; icon?: string; image?: string }[] }>(settings, "ListClients")).clients?.find((c) => /bot/i.test(c.label));

  // Clicking its face opens the sheet; an app picked before the name is typed names it too.
  await grants.locator(".dhero-av").click();
  const dialog = settings.getByRole("dialog", { name: "名字和图标" });
  const name = dialog.getByRole("textbox", { name: "名字" });
  await expect(name).toHaveValue("bot");
  await expect(dialog.getByRole("button", { name: "自动" })).toHaveAttribute("aria-pressed", "true");
  await dialog.getByRole("button", { name: "Grok Bot" }).click();
  await expect(name).toHaveValue("Grok Bot");
  await name.fill("bot of mine");
  await dialog.getByRole("button", { name: "Cursor" }).click();
  await expect(name).toHaveValue("bot of mine");
  await dialog.getByRole("button", { name: "Grok Bot" }).click();
  await snap(settings, "settings-grant-look");
  await dialog.getByRole("button", { name: "存储" }).click();
  await expect(dialog).toBeHidden();
  await expect(grants.locator(".dhero")).toContainText("bot of mine");
  expect(await grant()).toMatchObject({ label: "bot of mine", icon: "app:grokbot" });

  // A picture of the owner's: not square, cut to its middle at 128 px.
  await grants.getByRole("button", { name: "名字和图标…" }).click();
  await expect(dialog.getByRole("button", { name: "Grok Bot" })).toHaveAttribute("aria-pressed", "true");
  const png = await settings.evaluate(async () => {
    const c = document.createElement("canvas");
    c.width = 300;
    c.height = 200;
    const g = c.getContext("2d")!;
    g.fillStyle = "#2a7";
    g.fillRect(0, 0, 300, 200);
    g.fillStyle = "#fc3";
    g.fillRect(100, 50, 100, 100);
    return c.toDataURL("image/png").split(",")[1];
  });
  await dialog.locator("input[type=file]").setInputFiles({ name: "me.png", mimeType: "image/png", buffer: Buffer.from(png, "base64") });
  await expect(dialog.getByRole("button", { name: "你的图片" })).toHaveAttribute("aria-pressed", "true");
  await dialog.getByRole("button", { name: "存储" }).click();
  await expect(dialog).toBeHidden();
  const pic = await grant();
  expect(pic?.icon).toBe("image");
  const kept = Buffer.from(pic!.image!, "base64"); // a PNG: its IHDR says width and height
  expect([kept.toString("latin1", 1, 4), kept.readUInt32BE(16), kept.readUInt32BE(20)]).toEqual(["PNG", 128, 128]);
  await expect(grants.locator(".dhero img.gpic")).toBeVisible();
  await settings.getByRole("button", { name: "返回授权" }).click();
  await expect(list.getByRole("button", { name: /bot of mine/ }).locator("img.gpic")).toBeVisible();
  await snap(settings, "settings-grants-picture");

  // Back as it was, for the other tests: its name, its icon automatic.
  await list.getByRole("button", { name: /bot of mine/ }).click();
  await grants.getByRole("button", { name: "名字和图标…" }).click();
  await name.fill("bot");
  await dialog.getByRole("button", { name: "自动" }).click();
  await dialog.getByRole("button", { name: "存储" }).click();
  await expect(dialog).toBeHidden();
  expect(await grant()).toMatchObject({ label: "bot" });
  expect((await grant())?.icon ?? "").toBe("");
  await app.close();
});

test("only an agent that asked to be woken has a wake group: its link opens the setup, a pasted block split, a wrong key caught, then it wakes for every name, shows its rings, and stops", async () => {
  // The bot's routine: a webhook that takes one key.
  const calls: { type?: string; as?: string; raw: string }[] = [];
  const server = http.createServer((req, res) => {
    let raw = "";
    req.on("data", (c) => (raw += c));
    req.on("end", () => {
      calls.push({ ...JSON.parse(raw || "{}"), raw });
      res.statusCode = req.headers.authorization === "Bearer crsr_test" ? 200 : 401;
      res.end();
    });
  });
  await new Promise<void>((r) => server.listen(0, "127.0.0.1", r));
  const url = `http://127.0.0.1:${(server.address() as AddressInfo).port}/hook`;
  const { app, page } = await launch();
  // The bot asks to be woken (message wake); its owner opens the link it gives, as macOS hands the app a hermesh:// link.
  const askedLink = async (...as: string[]) => {
    const link: string = JSON.parse(await cli(...as, "message", "wake", "-o", "json")).wake.link;
    expect(link).toMatch(/^hermesh:\/\/wake\?code=/);
    await app.evaluate(({ app }, l) => app.emit("open-url", { preventDefault() {} }, l), link);
  };
  try {
    const settings = await openSettings(app, page);
    const grants = page_(settings, "授权");
    const openBot = async () => {
      await nav(settings, "通用").click();
      await nav(settings, "授权").click();
      await grants.getByRole("list", { name: "CLI 连接" }).getByRole("button", { name: /bot/ }).click();
      await expect(grants.getByText("能用什么")).toBeVisible();
    };
    await openBot();
    const wake = grants.getByRole("list", { name: "新消息提醒" });
    // Nothing to set up from here: not every agent can be woken.
    await expect(wake).toHaveCount(0);
    await expect(grants.getByRole("button", { name: "设置…" })).toHaveCount(0);

    await askedLink();
    const dialog = page.getByRole("dialog");
    await expect(dialog).toContainText("第 1 步，共 2 步");
    await expect(dialog.getByRole("heading", { name: "叫醒 bot" })).toBeVisible();
    await expect(dialog).toContainText("bot 已经建好一个只由 Webhook 触发的定时任务");
    await snap(page, "main-wake-link");
    // Grok's Webhook section pasted whole: the URL and key go to their boxes.
    await dialog.getByLabel("地址（POST to）").fill(`POST to\n${url}\nkey\nwrong`);
    await expect(dialog.getByLabel("地址（POST to）")).toHaveValue(url);
    await expect(dialog.getByLabel("密钥（key）")).toHaveValue("wrong");
    // A wrong key: the first ring says so, and nothing is kept.
    await dialog.getByRole("button", { name: "叫醒一次试试" }).click();
    await expect(dialog).toContainText("没叫醒");
    await expect(dialog).toContainText("对方回复 401：密钥不对");
    await dialog.getByRole("button", { name: "返回修改" }).click();
    await dialog.getByLabel("密钥（key）").fill("crsr_test");
    await dialog.getByRole("button", { name: "叫醒一次试试" }).click();
    await expect(dialog).toContainText("设置好了");
    await expect(dialog).toContainText("以后有新消息，Hermesh 都会这样叫醒它");
    expect(calls.map((c) => c.type)).toEqual(["hermesh.check", "hermesh.check"]);
    await snap(page, "main-wake-ok");
    await dialog.getByRole("button", { name: "完成" }).click();

    await openBot();
    const row = wake.getByRole("button", { name: /叫醒 bot/ });
    await expect(row).toContainText("已开");
    await expect(row).toContainText("叫醒过");
    await snap(settings, "settings-wake-listed");

    // A message for a bot of it without a doorbell of its own wakes it, naming
    // the bot and nothing more.
    await cli("message", "send", "--to", "bot/Tech Demos", "--message", "the review is ready");
    await expect.poll(() => calls.find((c) => c.type === "hermesh.message")?.as, { timeout: 30_000 }).toBe("tech-demos");
    expect(calls.map((c) => c.raw).join()).not.toContain("the review is ready");

    // Its rings, newest first; then it stops, and the group goes with it.
    await row.click();
    const sheet = settings.getByRole("dialog");
    await expect(sheet.getByRole("heading", { name: "叫醒 bot" })).toBeVisible();
    const recent = sheet.getByRole("list", { name: "最近几次" });
    await expect(recent.getByRole("listitem").first()).toContainText("tech-demos 有新消息 · 收到了");
    await expect(recent).toContainText("试一次 · 收到了");
    await snap(settings, "settings-wake-manage");
    await sheet.getByRole("button", { name: "停止叫醒…" }).click();
    await settings.getByRole("dialog", { name: "不再叫醒 bot？" }).getByRole("button", { name: "停止叫醒" }).click();
    await expect(wake).toHaveCount(0);

    // One bot of several sharing the connection asks for itself: its link names it.
    await askedLink("--as", "Research");
    await expect(dialog.getByRole("heading", { name: "叫醒 research" })).toBeVisible();
    await dialog.getByLabel("地址（POST to）").fill(`${url} crsr_test`);
    await dialog.getByRole("button", { name: "叫醒一次试试" }).click();
    await expect(dialog).toContainText("设置好了");
    await dialog.getByRole("button", { name: "完成" }).click();
    await openBot();
    await expect(wake.getByRole("button", { name: /叫醒 research/ })).toBeVisible();
    await expect(wake.getByRole("button")).toHaveCount(1);
  } finally {
    await app.close();
    server.close();
  }
});

const pipePrefix = "\\\\.\\pipe\\";

// The Windows fixture points to a file holding the daemon's pipe name. Read it
// for each request because the name changes when hermeshd restarts.
const daemonEndpoint = () => (onWindows && !fixture.socket.startsWith(pipePrefix) ? fs.readFileSync(fixture.socket, "utf8").trim() : fixture.socket);

async function listenDaemonProxy(proxy: http.Server): Promise<string> {
  // Keep Unix socket paths short even when TMPDIR is deeply nested.
  const socket = onWindows ? `${pipePrefix}hms-${randomUUID()}` : path.join(fs.mkdtempSync("/tmp/hms-"), "d.sock");
  await once(proxy.listen(socket), "listening");
  return socket;
}

test("an app just updated finds the previous hermeshd, which keeps no doorbells; once that is restarted, the agent's page has them", async () => {
  // The daemon through a proxy: first as the previous version (no
  // ListWakes), then, its connections dropped as a restart drops them, as
  // itself.
  let previous = true;
  const proxy = http.createServer((req, res) => {
    if (previous && req.url?.endsWith("/ListWakes")) {
      res.writeHead(404, { "content-type": "application/json" });
      res.end(JSON.stringify({ code: "unimplemented", message: "not in this version" }));
      return;
    }
    const up = http.request({ socketPath: daemonEndpoint(), path: req.url, method: req.method, headers: req.headers }, (r) => {
      res.writeHead(r.statusCode ?? 502, r.headers);
      r.pipe(res);
    });
    up.on("error", () => res.destroy());
    res.on("close", () => up.destroy());
    req.pipe(up);
  });
  const { app, page } = await launch(await listenDaemonProxy(proxy));
  // The bot has a doorbell (kept though nothing answers its webhook).
  const bot = (await api<{ clients: { clientId: string; label: string }[] }>(page, "ListClients")).clients.find((c) => c.label === "bot")!.clientId;
  await api(page, "SetWake", { clientId: bot, url: "http://127.0.0.1:9/hook", keep: true });
  try {
    const settings = await openSettings(app, page);
    await nav(settings, "授权").click();
    const grants = page_(settings, "授权");
    await grants.getByRole("list", { name: "CLI 连接" }).getByRole("button", { name: /bot/ }).click();
    await expect(grants.getByRole("button", { name: "修改范围…" })).toBeVisible();
    await expect(grants.getByRole("list", { name: "新消息提醒" })).toHaveCount(0);

    previous = false;
    proxy.closeAllConnections();
    await expect(grants.getByRole("list", { name: "新消息提醒" }).getByRole("button", { name: /叫醒 bot/ })).toBeVisible();
  } finally {
    await api(page, "ClearWake", { clientId: bot }).catch(() => {});
    await app.close();
    proxy.close();
  }
});

test("settings: this Mac's own pages — General names it and opens it at login, Agent providers, Projects, Remote Control, and pausing", async () => {
  const { app, page } = await launch();
  // An old link to this Mac as an environment opens General, where this Mac is now.
  const settings = await openSettings(app, page, "env");
  await expect(nav(settings, "通用")).toHaveAttribute("aria-current", "page");
  const general = page_(settings, "通用");
  const mac = general.getByRole("region", { name: thisComputer });
  await expect(mac).toContainText(/Hermesh \d/);
  // Not an environment in the sidebar: those are the other computers, under 其他环境.
  await expect(nav(settings, thisComputer)).toHaveCount(0);
  await expect(settings.getByRole("navigation", { name: "设置" })).toContainText("其他环境");
  await expect(mac.getByRole("button", { name: "移除…" })).toHaveCount(0);
  await snap(settings, "settings-general-this");

  // The name, changed in place, as hermeshd keeps it (no alignment jump or layout shift).
  const localName = async () => (await api<{ machines: { local?: boolean; machineName: string }[] }>(settings, "ListMachines")).machines.find((m) => m.local)?.machineName;
  const name = mac.getByRole("textbox", { name: "名称" });
  const storageRow = mac.getByRole("listitem", { name: "储存空间" });
  await expect(name).toHaveValue("owner-mac");
  const alignUnfocused = await name.evaluate((el) => getComputedStyle(el).textAlign);
  const storageY = (await storageRow.boundingBox())!.y;
  await name.focus();
  expect(await name.evaluate((el) => getComputedStyle(el).textAlign)).toBe(alignUnfocused);
  expect(alignUnfocused).not.toBe("right");
  await name.fill("Home/Work");
  await expect(mac).toContainText("名称不能包含 /");
  expect((await storageRow.boundingBox())!.y).toBe(storageY);
  await name.press("Escape");
  await expect(name).toHaveValue("owner-mac");
  await expect(name).not.toBeFocused();
  await name.fill("机".repeat(22));
  await expect(mac).toContainText("名称太长了，最多 64 字节");
  await name.press("Escape");
  await expect(name).toHaveValue("owner-mac");
  await name.fill("temp-mac");
  await name.press("Escape");
  await expect(name).toHaveValue("owner-mac");
  await name.fill("工作室 MacBook Pro");
  await name.press("Enter");
  await expect.poll(localName).toBe("工作室 MacBook Pro");
  await name.fill("owner-mac");
  await name.press("Enter");
  await expect.poll(localName).toBe("owner-mac");

  // Open at login: on, the login item with it; off at once, nothing to ask, as quitting leaves the service running anyway.
  const atLogin = general.getByRole("switch", { name: "开机自动启动" });
  await expect(atLogin).toHaveAttribute("aria-checked", "true");
  expect((await page.evaluate(() => window.hermesh?.loginItem()))?.on).toBe(true);
  await atLogin.click();
  await expect(atLogin).toHaveAttribute("aria-checked", "false");
  await expect(settings.getByRole("dialog")).toHaveCount(0);
  expect((await page.evaluate(() => window.hermesh?.getPreferences()))?.launchAtLogin).toBe(false);
  await expect.poll(async () => (await page.evaluate(() => window.hermesh?.loginItem()))?.on).toBe(false);
  await atLogin.click();
  await expect(atLogin).toHaveAttribute("aria-checked", "true");
  await expect.poll(async () => (await page.evaluate(() => window.hermesh?.loginItem()))?.on).toBe(true);

  // Nothing here pauses new tasks or copies diagnostics (Help does); paused by an older Hermesh, a banner says so and resumes.
  await expect(mac.getByRole("button", { name: /暂停接受新任务|复制诊断信息/ })).toHaveCount(0);
  await expect(mac.locator(".set-this-head")).not.toContainText("arm64");
  const { machines: environments } = await api<{ machines: { local?: boolean; machineId: string }[] }>(settings, "ListMachines");
  const localId = environments.find((m) => m.local)!.machineId;
  await api(settings, "SetMachinePaused", { machineId: localId, paused: true });
  await expect(mac.locator(".set-banner")).toContainText("已暂停接受新任务");
  await expect(mac.locator(".set-this-head")).toContainText("已暂停");
  await snap(settings, "settings-env-paused");
  await mac.locator(".set-banner").getByRole("button", { name: "恢复" }).click();
  await expect(mac.locator(".set-banner")).toHaveCount(0);
  await expect(mac.locator(".set-this-head")).not.toContainText("已暂停");

  // Agent providers, a page of this Mac's: the installed ones, each opening its page; the others not installed.
  await nav(settings, "Agent 提供方").click();
  const providers = page_(settings, "Agent 提供方");
  const gemini = providers.getByRole("list", { name: "Agent 提供方" }).getByRole("listitem", { name: "Gemini CLI" });
  await expect(gemini).toContainText("已登录", { timeout: 30_000 });
  // Those not installed are folded under their count.
  const missing = providers.getByRole("list", { name: "未安装" });
  const fold = providers.getByRole("button", { name: /^未安装（\d+）$/ });
  await expect(fold).toHaveAttribute("aria-expanded", "false");
  await expect(missing).toHaveCount(0);
  await snap(settings, "settings-providers-folded");
  await fold.click();
  await expect(missing.getByRole("listitem", { name: "Antigravity" })).toContainText("安装后会自动发现");
  if ((await missing.getByRole("button", { name: "安装…" }).count()) > 0) {
    await missing.getByRole("button", { name: "安装…" }).first().click();
    await expect(settings.getByRole("dialog")).toContainText("owner-mac");
    await settings.getByRole("dialog").getByRole("button", { name: "取消" }).click();
    await expect(settings.getByRole("dialog")).toHaveCount(0);
  }
  await expect(missing.getByRole("listitem", { name: "Augment" })).toBeVisible();
  await expect(missing.getByRole("listitem", { name: "DeepSeek Harness" })).toBeVisible();
  await expect(missing.getByRole("listitem", { name: "Gemini CLI" })).toHaveCount(0);
  await snap(settings, "settings-providers");

  // The network proxy, as the providers reach the network, opens from here and goes back here.
  await providers.getByRole("button", { name: "网络代理" }).click();
  await expect(page_(settings, "网络代理")).toBeVisible();
  await expect(nav(settings, "Agent 提供方")).toHaveAttribute("aria-current", "page");
  await settings.getByRole("button", { name: "返回Agent 提供方" }).click();

  await gemini.click();
  await expect(page_(settings, "Gemini CLI").getByRole("region", { name: "Gemini CLI" })).toContainText("owner-mac");
  await page_(settings, "Gemini CLI").getByRole("button", { name: "测试" }).click();
  // The scripted CLI ignores a natural-language prompt; a completed process alone cannot pass.
  await expect(page_(settings, "Gemini CLI").getByRole("status").filter({ hasText: "会话未通过" })).toBeVisible({ timeout: 30_000 });
  // No projects of its own: projects are the environment's.
  await expect(page_(settings, "Gemini CLI")).not.toContainText("添加项目");
  await settings.getByRole("button", { name: "返回Agent 提供方" }).click();
  await expect(providers).toBeVisible();

  // Projects, a page of this Mac's: for every provider. ? and footer popovers explain without prose; empty state guides adding the first folder.
  await nav(settings, "项目").click();
  const projPage = page_(settings, "项目");
  await settings.getByRole("button", { name: "关于项目" }).click();
  await expect(settings.getByRole("dialog", { name: "关于项目" })).toContainText("快捷选目录");
  await settings.keyboard.press("Escape"); // closes the popover, not the settings window
  await expect(settings.getByRole("dialog", { name: "关于项目" })).toHaveCount(0);
  await projPage.getByRole("button", { name: "图示对比" }).click();
  await expect(projPage.getByRole("dialog", { name: "图示对比" })).toContainText("每个任务切独立分支");
  await projPage.getByRole("button", { name: "授权范围" }).click();
  await expect(projPage.getByRole("dialog", { name: "授权范围" })).toContainText("bot");
  await settings.keyboard.press("Escape");
  await expect(projPage.getByRole("dialog")).toHaveCount(0);

  const list = projPage.getByRole("listbox", { name: "项目" });
  const demoOption = list.getByRole("option", { name: "demo" });
  await expect(demoOption).toBeVisible();
  const demoPath = (await api<{ projects?: { projectId: string; path: string }[] }>(settings, "ListProjects")).projects!.find((p) => p.projectId === "demo")!.path;
  // Removing the only project reveals the empty dropzone; adding from empty shows the nudge.
  await demoOption.click();
  await projPage.getByRole("button", { name: "移除", exact: true }).click();
  await settings.getByRole("dialog", { name: "移除项目「demo」？" }).getByRole("button", { name: "移除" }).click();
  await expect(projPage.getByTestId("projects-empty")).toContainText("添加工作文件夹");

  const repo = gitRepo(`app-${process.pid}`);
  await pickAnswers(app, repo);
  await projPage.getByRole("button", { name: "选择文件夹…" }).click();
  const added = list.getByRole("option", { name: `app-${process.pid}` });
  await expect(added).toContainText(repo);
  await expect(projPage.locator(".proj-nudge")).toContainText(`已可在新建任务时直接选「app-${process.pid}」`);
  await projPage.locator(".proj-nudge").getByRole("button", { name: "预览 ↗" }).click();
  await expect(settings.getByRole("dialog", { name: "主窗口新建任务效果" })).toContainText(`app-${process.pid}`);
  await settings.keyboard.press("Escape");
  await expect(settings.getByRole("dialog", { name: "主窗口新建任务效果" })).toHaveCount(0);

  await api(settings, "AddProject", { machineId: localId, projectId: "demo", path: demoPath });
  await expect(list.getByRole("option", { name: "demo" })).toBeVisible();
  await expect(added.getByRole("combobox")).toHaveValue("worktree");
  expect((await projects(settings)).find((p) => p.path === repo)?.agents ?? []).toEqual([]);
  await added.getByRole("combobox").selectOption("inPlace");
  await expect.poll(async () => (await projects(settings)).find((p) => p.path === repo)?.workspace).toBe("WORKSPACE_IN_PLACE");
  await snap(settings, "settings-projects");
  // Added, it is the one selected, as in Login Items.
  await expect(added).toHaveAttribute("aria-selected", "true");
  await projPage.getByRole("button", { name: "移除", exact: true }).click();
  const removing = settings.getByRole("dialog", { name: `移除项目「app-${process.pid}」？` });
  await expect(removing).toContainText("目录本身不会被删除");
  await removing.getByRole("button", { name: "移除" }).click();
  await expect(added).toHaveCount(0);
  expect((await projects(settings)).some((p) => p.path === repo)).toBe(false);
  expect(fs.existsSync(repo)).toBe(true);

  // Remote Control: off, this Mac still works for itself; its Remote Desktop waits for it. On again needs no Touch ID.
  await nav(settings, "远程控制").click();
  const remote = page_(settings, "远程控制");
  const allow = remote.getByRole("switch", { name: sys("允许远程控制这台 Mac", "允许远程控制这台电脑") });
  await expect(allow).toHaveAttribute("aria-checked", "true");
  await expect(remote.getByRole("switch", { name: "允许远程桌面连接" })).toBeEnabled();
  await snap(settings, "settings-remote");
  await allow.click();
  await expect(allow).toHaveAttribute("aria-checked", "false");
  await expect(remote).toContainText("照常可用");
  await expect(remote.getByRole("switch", { name: "允许远程桌面连接" })).toBeDisabled();
  await snap(settings, "settings-remote-off");
  expect((await api<{ remoteControl?: boolean; localMachineEnabled?: boolean }>(settings, "GetStatus"))).toMatchObject({ localMachineEnabled: true });
  expect((await api<{ remoteControl?: boolean }>(settings, "GetStatus")).remoteControl ?? false).toBe(false);
  await allow.click();
  await expect(allow).toHaveAttribute("aria-checked", "true");
  expect((await api<{ remoteControl?: boolean }>(settings, "GetStatus")).remoteControl).toBe(true);
  // Its sessions' permission limit (docs/thread-composer.md §5.4) on Remote Control: picked from a menu, kept on the machine.
  const limit = remote.getByTestId("machine-max-mode");
  await expect(limit).toHaveText("不限制");
  await answerMenu(app, "2"); // RuntimeMode.AUTO_EDITS
  await limit.click();
  await expect(settings.getByRole("status")).toContainText("已把 owner-mac 的会话权限上限设为「自动接受编辑」");
  await expect(limit).toHaveText("自动接受编辑");
  const machines = await api<{ machines: { local?: boolean; status?: { maxRuntimeMode?: string } }[] }>(settings, "ListMachines");
  expect(machines.machines.find((m) => m.local)?.status?.maxRuntimeMode).toBe("RUNTIME_MODE_AUTO_EDITS");
  await answerMenu(app, "0");
  await limit.click();
  await expect(limit).toHaveText("不限制");

  // + beside 其他环境 adds another computer.
  await settings.getByRole("button", { name: "添加环境…" }).click();
  await expect(settings.getByRole("dialog")).toBeVisible();
  await settings.keyboard.press("Escape");
  await app.close();
});

test("settings 环境: Codex's page sets the model, effort and speed its sessions run with, its own until set, for Hermesh only", async () => {
  test.skip(onWindows, "the fixture's Codex is a shell script");
  const { app, page } = await launch();
  const settings = await openSettings(app, page, "providers");
  const codex = page_(settings, "Agent 提供方").getByRole("list", { name: "Agent 提供方" }).getByRole("listitem", { name: "Codex" });
  await expect(codex).toContainText("还没登录", { timeout: 30_000 });
  await codex.click();
  const row = (name: string) => page_(settings, "Codex").getByRole("region", { name: "Codex" }).getByRole("group", { name });
  // Each follows Codex, saying what that is.
  await expect(row("模型")).toContainText("跟随 Codex（GPT-Fake-Big）");
  await expect(row("推理强度")).toContainText("跟随 Codex（高）");
  await expect(row("速度")).toContainText("跟随 Codex（标准）");
  await snap(settings, "settings-agent");

  // Each row's button opens the choices for that row alone, Codex's own first.
  const pick = async (name: string, id: string) => {
    await app.evaluate(({ ipcMain }, id) => {
      ipcMain.removeHandler("popup-menu");
      ipcMain.handle("popup-menu", (_e, items: { label?: string; checked?: boolean }[]) => {
        (globalThis as unknown as { shown: unknown }).shown = items.map((i) => (i.checked ? "✓ " : "") + i.label);
        return id;
      });
    }, id);
    await row(name).getByRole("button").click();
    return app.evaluate(() => (globalThis as unknown as { shown: unknown }).shown);
  };
  expect(await pick("模型", "gpt-fake-small")).toEqual(["✓ 跟随 Codex（GPT-Fake-Big）", "GPT-Fake-Big", "GPT-Fake-Small"]);
  await expect(row("模型")).toHaveText("模型GPT-Fake-Small");
  expect(await pick("推理强度", "low")).toEqual(["✓ 跟随 Codex（高）", "低", "高"]);
  await expect(row("推理强度")).toHaveText("推理强度低");
  expect(await pick("速度", "2")).toEqual(["✓ 跟随 Codex（标准）", "标准", "快速"]);
  await expect(row("速度")).toHaveText("速度快速");
  await snap(settings, "settings-agent-set");
  const codexStatus = async () => {
    const r = await api<{ machines?: { status?: { agents?: { name: string; defaults?: object }[] } }[] }>(settings, "ListMachines");
    return r.machines?.[0]?.status?.agents?.find((a) => a.name === "codex");
  };
  expect((await codexStatus())?.defaults).toEqual({ agent: "codex", model: "gpt-fake-small", effort: "low", speed: "AGENT_SPEED_FAST" });

  // Back to Codex's own, one by one.
  expect(await pick("模型", "")).toContain("✓ GPT-Fake-Small");
  await expect(row("模型")).toContainText("跟随 Codex（GPT-Fake-Big）");
  await pick("推理强度", "");
  await expect(row("推理强度")).toContainText("跟随 Codex（高）");
  await pick("速度", "0");
  await expect(row("速度")).toContainText("跟随 Codex（标准）");
  expect((await codexStatus())?.defaults).toEqual({ agent: "codex" });
  await app.close();
});

test("settings 账号 shows the account and, folded, the addresses; 设备 lists the devices", async () => {
  const { app, page } = await launch();
  const status = await page.evaluate(() =>
    fetch("app://hermesh/api/hermesh.local.v1.LocalService/GetStatus", { method: "POST", headers: { "content-type": "application/json" }, body: "{}" }).then((r) => r.json()),
  );
  const settings = await openSettings(app, page, "account");
  const panel = page_(settings, "账号");
  // The account alone: its portrait, the server it connects to; the devices are a page of their own.
  await expect(panel.locator(".acct-hero b")).toHaveText(/\S/);
  await expect(panel).toContainText("已连接");
  await expect(panel.getByRole("list", { name: "设备" })).toHaveCount(0);
  await expect(panel).not.toContainText(status.ownerId);
  await snap(settings, "settings-account");

  await panel.getByRole("button", { name: "高级…" }).click();
  const advanced = settings.getByRole("dialog", { name: "高级" });
  await expect(advanced).toContainText(status.ownerId);
  await expect(advanced).toContainText(status.connectAddress);
  // Connecting an environment or an agent has its own sheet; the commands are not repeated here.
  await expect(advanced).not.toContainText("hermeshd pair");
  await expect(advanced).not.toContainText("hermesh auth login");
  // Erasing everything ends the account, as signing out does: beside it, not among the addresses.
  await expect(advanced.getByRole("button", { name: "全部清空…" })).toHaveCount(0);
  await expect(panel.getByRole("button", { name: "全部清空…" })).toBeVisible();
  await advanced.getByRole("button", { name: "拷贝身份 ID" }).click();
  await expect(settings.getByRole("status")).toContainText("已拷贝");
  expect(await app.evaluate(({ clipboard }) => clipboard.readText())).toBe(status.ownerId);
  // This server's MCP address, with its key in it.
  expect(status.mcpUrl).toMatch(/\/mcp\/[0-9a-z]{26}$/);
  await advanced.getByRole("button", { name: "拷贝MCP 地址" }).click();
  await expect.poll(() => app.evaluate(({ clipboard }) => clipboard.readText())).toBe(status.mcpUrl);
  await snap(settings, "settings-account-advanced");
  await advanced.getByRole("button", { name: "完成" }).click();
  await expect(advanced).toBeHidden();

  // Signing out asks first, and says what stays (signing out itself: onboarding.spec.ts); cancelled here.
  await panel.getByRole("button", { name: "退出登录…" }).click();
  const dialog = settings.getByRole("dialog", { name: "要退出登录吗？" });
  await expect(dialog).toContainText("项目、任务和 Her 都会保留");
  await dialog.getByRole("button", { name: "取消" }).click();
  await expect(dialog).toBeHidden();
  await expect(panel).toContainText("已连接");

  // 设备: this computer first, by its own name (docs/cold-start-prd.md §7.2), and adding another.
  await nav(settings, "设备").click();
  const devices = page_(settings, "设备").getByRole("list", { name: "设备" });
  await expect(devices.getByRole("listitem").first()).toContainText(thisComputer);
  await expect(devices.getByRole("listitem").first()).not.toContainText("—");
  await expect(devices.getByRole("button", { name: "移除…" })).toHaveCount(0);
  await snap(settings, "settings-devices");
  await page_(settings, "设备").getByRole("button", { name: "添加设备…" }).click();
  await expect(settings.getByRole("dialog", { name: "添加设备" })).toBeVisible();
  await settings.keyboard.press("Escape");
  await expect(settings.getByRole("dialog")).toHaveCount(0);

  // Another page opens in the same window, and so does the devices link.
  await page.evaluate(() => window.hermesh?.openSettings("general"));
  await expect(nav(settings, "通用")).toHaveAttribute("aria-current", "page");
  await page.evaluate(() => window.hermesh?.openSettings("devices"));
  await expect(nav(settings, "设备")).toHaveAttribute("aria-current", "page");
  expect(app.windows()).toHaveLength(2);
  await Promise.all([settings.waitForEvent("close"), settings.keyboard.down("Escape")]); // closes the window
  expect(app.windows()).toHaveLength(1);
  await app.close();
});

test("通用's 外观 follows the system (remembering the chosen light and dark pair) and keeps glass vs solid styles across launches without switching on hover", async () => {
  const profile = fs.mkdtempSync(path.join(os.tmpdir(), "hmdesk-"));
  let { app, page } = await launch(undefined, { profile, systemColors: true });
  const dark = (p: Page) => p.evaluate(() => matchMedia("(prefers-color-scheme: dark)").matches);
  const lightStyle = (p: Page) => p.evaluate(() => document.documentElement.dataset.lightStyle);
  const darkStyle = (p: Page) => p.evaluate(() => document.documentElement.dataset.darkStyle);
  const vibrant = (p: Page) => p.evaluate(() => document.documentElement.classList.contains("vibrant"));
  const hasMaterial = await page.evaluate(() => !!window.hermesh?.material);
  const source = () => app.evaluate(({ nativeTheme }) => nativeTheme.themeSource);
  let settings = await openSettings(app, page, "general");
  const appearance = () => page_(settings, "通用").getByRole("group", { name: "外观" });
  await expect(appearance().getByRole("button")).toHaveText(["跟随系统", "浅色", "柔白", "深色", "暗黑"]);
  await expect(appearance().getByRole("button", { name: "跟随系统" })).toHaveAttribute("aria-pressed", "true");
  expect(await source()).toBe("system");
  // Each appearance card's miniature preview reflects its per-theme Nebula Indigo bubble gradient.
  await expect(settings.locator(".mini-win.m-light .mw-bub")).toHaveCSS("background-image", "linear-gradient(145deg, rgb(67, 94, 247), rgb(87, 77, 242))");
  await expect(settings.locator(".mini-win.m-soft .mw-bub")).toHaveCSS("background-image", "linear-gradient(145deg, rgb(57, 102, 208), rgb(72, 90, 196))");
  await expect(settings.locator(".mini-win.m-dark .mw-bub")).toHaveCSS("background-image", "linear-gradient(145deg, rgb(57, 79, 196), rgb(70, 66, 179))");
  await expect(settings.locator(".mini-win.m-black .mw-bub")).toHaveCSS("background-image", "linear-gradient(145deg, rgb(40, 59, 150), rgb(50, 49, 134))");

  // Start an owner session on the main window so its user bubble can be verified across all four themes.
  await page.getByTestId("nav-new-thread").click();
  await page.getByTestId("thread-composer-input").fill("say 气泡配色检查");
  await page.getByTestId("composer-submit-btn").click();
  const ownerBubble = (p: Page) => p.locator(".dwrap .um:not(.from) .bub").first();
  await expect(ownerBubble(page)).toBeVisible();
  const sessionId = await page.locator(".side .srow.sel").getAttribute("data-session-id");
  expect(sessionId).toBeTruthy();

  // Hovering a card never triggers an expensive live theme switch across windows; only clicking commits.
  await appearance().getByRole("button", { name: "暗黑" }).hover();
  await page.waitForTimeout(200);
  expect(await source()).toBe("system");
  expect(await darkStyle(page)).toBe("dark");

  await appearance().getByRole("button", { name: "深色" }).click();
  await expect(appearance().getByRole("button", { name: "深色" })).toHaveAttribute("aria-pressed", "true");
  await expect.poll(() => dark(page)).toBe(true);
  await expect.poll(() => dark(settings)).toBe(true);
  await expect.poll(() => darkStyle(page)).toBe("dark");
  await expect.poll(() => vibrant(page)).toBe(hasMaterial);
  await expect(settings.locator(".set-main")).toHaveCSS("background-color", "rgb(30, 30, 33)");
  await expect(ownerBubble(page)).toHaveCSS("background-image", "linear-gradient(160deg, rgb(39, 48, 77), rgb(36, 42, 67))");
  await expect(ownerBubble(page)).toHaveCSS("color", "rgb(238, 241, 250)");
  await snap(settings, "settings-appearance-dark");

  await appearance().getByRole("button", { name: "暗黑" }).click();
  await expect(appearance().getByRole("button", { name: "暗黑" })).toHaveAttribute("aria-pressed", "true");
  await expect.poll(() => dark(page)).toBe(true);
  await expect.poll(() => darkStyle(page)).toBe("black");
  await expect.poll(() => darkStyle(settings)).toBe("black");
  await expect.poll(() => vibrant(page)).toBe(false);
  await expect.poll(() => vibrant(settings)).toBe(false);
  await expect(settings.locator(".set-main")).toHaveCSS("background-color", "rgb(7, 7, 9)");
  await expect(page.locator(".side")).toHaveCSS("background-color", "rgb(17, 17, 20)");
  await expect(ownerBubble(page)).toHaveCSS("background-image", "linear-gradient(160deg, rgb(23, 32, 56), rgb(20, 26, 46))");
  await expect(ownerBubble(page)).toHaveCSS("color", "rgb(240, 243, 252)");

  // Kept for next time, from the very first frame (including 暗黑 with solid sidebar).
  // Even when starting in a solid palette, platform.frame() must seed the transparent
  // material pipeline (#00000000 + vibrancy/mica) before applyMaterial sets the solid
  // background, so switching to a glass theme later never leaves NSWindow/HWND opaque
  // and accumulating alpha on partial sidebar repaints.
  const winBg = (p: Page) => app.evaluate(({ BrowserWindow }, url) => BrowserWindow.getAllWindows().find((w) => w.webContents.getURL() === url)?.getBackgroundColor().toLowerCase(), p.url());
  const initFrame = (kind: "main" | "settings") =>
    app.evaluate((_, k) => (globalThis as unknown as { hermeshTest: { frame: (x: string) => Record<string, unknown> } }).hermeshTest.frame(k), kind);
  await app.close();
  ({ app, page } = await launch(undefined, { profile, systemColors: true }));
  expect(await source()).toBe("dark");
  expect(await dark(page)).toBe(true);
  expect(await darkStyle(page)).toBe("black");
  expect(await vibrant(page)).toBe(false);
  expect(await winBg(page)).toBe("#070709");
  if (hasMaterial) {
    expect(await initFrame("main")).toMatchObject({
      backgroundColor: "#00000000",
      ...(process.platform === "darwin" ? { vibrancy: "sidebar" } : { backgroundMaterial: "mica" }),
    });
  }
  await expect(page.locator(".side")).toHaveCSS("background-color", "rgb(17, 17, 20)");
  settings = await openSettings(app, page, "general");
  expect(await winBg(settings)).toBe("#070709");
  await expect(appearance().getByRole("button", { name: "暗黑" })).toHaveAttribute("aria-pressed", "true");
  await expect(settings.locator(".set-main")).toHaveCSS("background-color", "rgb(7, 7, 9)");

  // Soft paper light ("柔白"): opaque #eef0f4 sidebar, #f4f5f7 ground, persisted across restarts.
  await page.locator(`.side .srow[data-session-id="${sessionId}"]`).click();
  await appearance().getByRole("button", { name: "柔白" }).click();
  await expect(appearance().getByRole("button", { name: "柔白" })).toHaveAttribute("aria-pressed", "true");
  await expect.poll(() => dark(page)).toBe(false);
  await expect.poll(() => lightStyle(page)).toBe("soft");
  await expect.poll(() => vibrant(page)).toBe(false);
  await expect.poll(() => vibrant(settings)).toBe(false);
  expect(await winBg(page)).toBe("#f4f5f7");
  expect(await winBg(settings)).toBe("#f4f5f7");
  await expect(settings.locator(".set-main")).toHaveCSS("background-color", "rgb(244, 245, 247)");
  await expect(page.locator(".side")).toHaveCSS("background-color", "rgb(238, 240, 244)");
  await expect(ownerBubble(page)).toHaveCSS("background-image", "linear-gradient(160deg, rgb(219, 230, 248), rgb(216, 225, 245))");
  await expect(ownerBubble(page)).toHaveCSS("color", "rgb(27, 35, 52)");

  await app.close();
  ({ app, page } = await launch(undefined, { profile, systemColors: true }));
  expect(await source()).toBe("light");
  expect(await dark(page)).toBe(false);
  expect(await lightStyle(page)).toBe("soft");
  expect(await vibrant(page)).toBe(false);
  expect(await winBg(page)).toBe("#f4f5f7");
  if (hasMaterial) {
    expect(await initFrame("settings")).toMatchObject({
      backgroundColor: "#00000000",
      ...(process.platform === "darwin" ? { vibrancy: "sidebar" } : { backgroundMaterial: "mica" }),
    });
  }
  await expect(page.locator(".side")).toHaveCSS("background-color", "rgb(238, 240, 244)");
  settings = await openSettings(app, page, "general");
  expect(await winBg(settings)).toBe("#f4f5f7");
  await expect(appearance().getByRole("button", { name: "柔白" })).toHaveAttribute("aria-pressed", "true");
  await expect(settings.locator(".set-main")).toHaveCSS("background-color", "rgb(244, 245, 247)");

  // Crisp light ("浅色") restores sidebar vibrancy, and "跟随系统" remembers the chosen pair.
  await page.locator(`.side .srow[data-session-id="${sessionId}"]`).click();
  await appearance().getByRole("button", { name: "浅色" }).click();
  await expect.poll(() => lightStyle(page)).toBe("light");
  await expect.poll(() => vibrant(page)).toBe(hasMaterial);
  if (hasMaterial) {
    expect(await winBg(page)).toMatch(/^#0{6}(00)?$/);
    expect(await winBg(settings)).toMatch(/^#0{6}(00)?$/);
  }
  await expect(settings.locator(".set-main")).toHaveCSS("background-color", "rgb(255, 255, 255)");
  await expect(ownerBubble(page)).toHaveCSS("background-image", "linear-gradient(160deg, rgb(231, 237, 255), rgb(228, 232, 255))");
  await expect(ownerBubble(page)).toHaveCSS("color", "rgb(24, 32, 56)");

  await appearance().getByRole("button", { name: "柔白" }).click();
  await appearance().getByRole("button", { name: "跟随系统" }).click();
  await expect.poll(source).toBe("system");
  await expect(settings.locator(".sys-win.day.m-soft")).toBeVisible();
  await expect(settings.locator(".sys-win.night.m-black")).toBeVisible();
  await app.close();
});

test("nothing signed: a signer older than the app offers its update, else the failure says nothing was signed", async () => {
  // hermeshd as it answers when its signer didn't sign a rename: as an older signer does with a request it can't show, or when confirmation timed out.
  let failure = "the owner declined to sign";
  const proxy = http.createServer((req, res) => {
    if (req.url?.endsWith("/RenameMachine")) {
      res.writeHead(500, { "content-type": "application/json" });
      res.end(JSON.stringify({ code: "unknown", message: failure }));
      return;
    }
    const up = http.request({ socketPath: daemonEndpoint(), path: req.url, method: req.method, headers: req.headers }, (r) => {
      res.writeHead(r.statusCode ?? 502, r.headers);
      r.pipe(res);
    });
    up.on("error", () => res.destroy());
    res.on("close", () => up.destroy());
    req.pipe(up);
  });
  const { app, page } = await launch(await listenDaemonProxy(proxy));
  // The signer set up here (Windows: a copy in Program Files), older than the app or not; updating it is counted.
  const signer = (version?: string) =>
    app.evaluate(({ ipcMain }, v) => {
      const g = globalThis as unknown as { updates: number };
      g.updates = 0;
      ipcMain.removeHandler("signer-update");
      ipcMain.handle("signer-update", () => ({ value: v }));
      ipcMain.removeHandler("update-signer");
      ipcMain.handle("update-signer", () => ({ value: void g.updates++ }));
    }, version);
  try {
    const settings = await openSettings(app, page, "general");
    const panel = page_(settings, "通用");
    const rename = async () => {
      const field = panel.getByRole("textbox", { name: "名称" });
      await field.fill("studio-mac");
      await field.press("Enter");
    };

    await signer("0.0.1");
    await rename();
    const update = settings.getByRole("dialog", { name: "更新 Hermesh 签名器" });
    await expect(update).toContainText("这台电脑的签名器（0.0.1）比 Hermesh 旧");
    await snap(settings, "settings-signer-older");
    await update.getByRole("button", { name: "更新签名器" }).click();
    await expect(settings.getByRole("status")).toContainText("签名器已更新，请再试一次");
    await expect(update).toBeHidden();
    expect(await app.evaluate(() => (globalThis as unknown as { updates: number }).updates)).toBe(1);

    await signer(undefined);
    await rename();
    const toast = settings.getByRole("status");
    await expect(toast).toContainText("没有签名：请求在签名器里被拒绝了，或者没有完成确认。");
    await expect(toast).not.toContainText("declined");
    await expect(settings.getByRole("dialog")).toHaveCount(0);
    // What failed to save goes back to the name it has.
    await expect(panel.getByRole("textbox", { name: "名称" })).toHaveValue("owner-mac");

    failure = "timed out waiting for the owner to confirm";
    await rename();
    await expect(toast).toContainText("没有签名：等待确认超时了，准备好后再试一次。");
    await expect(toast).not.toContainText("timed out");
    await expect(panel.getByRole("textbox", { name: "名称" })).toHaveValue("owner-mac");
  } finally {
    await app.close();
    proxy.close();
  }
});

test("storage: cached summary, refresh detects local changes, clean release + task resume, force release, and auto-release switch", async () => {
  const { app, page } = await launch();
  try {
    const title = "工作区恢复验证";
    const kept = "有改动的任务";
    const started = JSON.parse(await cli("session", "start", "--project", "demo", "--agent", "gemini", "--title", title, "--prompt", "write saved.txt first turn", "--wait", "-o", "json")).session;
    const other = JSON.parse(await cli("session", "start", "--project", "demo", "--agent", "gemini", "--title", kept, "--prompt", "say ready", "--wait", "-o", "json")).session;
    const { localMachineId } = await api<{ localMachineId: string }>(page, "GetStatus");
    const { workspaces } = await api<{ workspaces: { sessionId: string; path: string }[] }>(page, "ListWorkspaces", { machineId: localMachineId });
    const dir = workspaces.find((w) => w.sessionId === started.session_id)!.path;
    const otherDir = workspaces.find((w) => w.sessionId === other.session_id)!.path;
    const draft = path.join(otherDir, "unsaved.txt");
    fs.writeFileSync(draft, "keep me");

    const settings = await openSettings(app, page, `env/${localMachineId}/storage`);
    const panel = page_(settings, "储存空间");
    await expect(panel.locator(".st-num")).toHaveText(/^\d+(\.\d)? (B|KB|MB|GB)$/);
    await expect(panel.locator(".st-sub")).toContainText(/\d+ 个会话工作目录 · 本机可用 \d+(\.\d)? (B|KB|MB|GB)/);

    // Explicit refresh re-scans on demand and picks up unsaved.txt written outside Hermesh.
    await settings.getByRole("button", { name: "重新统计" }).click();
    const keptRow = panel.getByRole("option", { name: kept });
    await expect(keptRow).toContainText("有未提交的改动 · unsaved.txt");
    await expect(panel.getByRole("tab", { name: /^含本地改动 \d+/ })).toBeVisible();
    await snap(settings, "settings-storage");

    // Clean Up dialog offers both safe-only (default) and force-all scopes when dirty idle worktrees exist.
    await panel.getByRole("button", { name: "清理…" }).click();
    const cleanSheet = settings.getByRole("dialog", { name: "清理空闲工作目录" });
    await expect(cleanSheet).toContainText("仅无改动目录（推荐）");
    await expect(cleanSheet).toContainText("全部空闲目录");
    await snap(settings, "settings-storage-sheet");
    await cleanSheet.getByRole("button", { name: "取消" }).click();
    await expect(cleanSheet).toBeHidden();

    // Select a clean worktree in the table and release it; dirty worktree stays untouched.
    const row = panel.getByRole("option", { name: title });
    await row.click();
    await expect(row).toHaveAttribute("aria-selected", "true");
    await panel.getByRole("button", { name: /^释放 \d/ }).click();
    const confirm = settings.getByRole("dialog", { name: "释放所选的 1 个目录？" });
    await confirm.getByRole("button", { name: /^释放 \d/ }).click();
    await expect(settings.getByRole("status").filter({ hasText: `已释放「${title}」的本地工作区。` })).toBeVisible();
    await expect(row).toHaveCount(0);
    expect(fs.existsSync(dir)).toBe(false);
    expect(fs.readFileSync(draft, "utf8")).toBe("keep me");

    // Auto-release uses a direct native switch on this environment.
    const autoSwitch = panel.getByRole("switch", { name: "自动释放空闲目录" });
    await expect(autoSwitch).toHaveAttribute("aria-checked", "false");
    await autoSwitch.click();
    await expect(autoSwitch).toHaveAttribute("aria-checked", "true");
    expect((await api<{ autoRelease?: boolean }>(page, "ListWorkspaces", { machineId: localMachineId, cached: true })).autoRelease).toBe(true);
    await autoSwitch.click();
    await expect(autoSwitch).toHaveAttribute("aria-checked", "false");

    // The released task goes on where it was: next message restores its worktree and prior files.
    await cli("session", "send", started.session_id, "--message", "write resumed.txt second turn", "--wait");
    expect(fs.readFileSync(path.join(dir, "saved.txt"), "utf8")).toContain("first turn");
    expect(fs.readFileSync(path.join(dir, "resumed.txt"), "utf8")).toContain("second turn");

    // Force-releasing a dirty worktree warns explicitly and removes it from disk.
    await keptRow.click();
    await expect(keptRow).toHaveAttribute("aria-selected", "true");
    await panel.getByRole("button", { name: /^强制释放 \d/ }).click();
    const forceConfirm = settings.getByRole("dialog", { name: "释放所选的 1 个目录？" });
    await expect(forceConfirm).toContainText("含有未提交改动或本地忽略文件");
    await forceConfirm.getByRole("button", { name: /^强制释放 \d/ }).click();
    await expect(keptRow).toHaveCount(0);
    expect(fs.existsSync(otherDir)).toBe(false);
  } finally {
    await app.close();
  }
});

test("storage: clean up shows live progress, blocks Escape while running, and supports stopping mid-batch", async () => {
  const { app, page } = await launch();
  try {
    const titles = ["进度清理一", "进度清理二", "进度清理三"];
    const sessionIds: string[] = [];
    for (const title of titles) {
      const s = JSON.parse(await cli("session", "start", "--project", "demo", "--agent", "gemini", "--title", title, "--prompt", "say ok", "--wait", "-o", "json")).session;
      sessionIds.push(s.session_id);
    }
    const { localMachineId } = await api<{ localMachineId: string }>(page, "GetStatus");
    const { workspaces } = await api<{ workspaces: { sessionId: string; path: string; block?: string | number }[] }>(page, "ListWorkspaces", { machineId: localMachineId });
    const safeWorkspaces = workspaces.filter((w) => !w.block || w.block === "WORKSPACE_BLOCK_UNSPECIFIED");
    const totalClean = safeWorkspaces.length;
    expect(totalClean).toBeGreaterThanOrEqual(3);
    const dirById = new Map(safeWorkspaces.map((w) => [w.sessionId, w.path]));
    for (const id of sessionIds) expect(fs.existsSync(dirById.get(id)!)).toBe(true);

    const settings = await openSettings(app, page, `env/${localMachineId}/storage`);
    const panel = page_(settings, "储存空间");
    await settings.getByRole("button", { name: "重新统计" }).click();
    for (const title of titles) {
      await expect(panel.getByRole("option", { name: title })).toBeVisible();
    }

    // Pause each ReleaseWorkspaces request briefly so we can assert live progress and Stop behavior
    // while still forwarding every call to the real hermeshd backend.
    await settings.evaluate(() => {
      const orig = window.fetch.bind(window);
      const gates: (() => void)[] = [];
      let inFlight = 0;
      (window as unknown as Record<string, unknown>).__releaseCtrl = {
        inFlight: () => inFlight,
        next: () => gates.shift()?.(),
        restore: () => {
          window.fetch = orig;
          while (gates.length) gates.shift()?.();
        },
      };
      window.fetch = async (input, init) => {
        const url = typeof input === "string" ? input : input instanceof URL ? input.href : input.url;
        if (url.endsWith("/ReleaseWorkspaces")) {
          inFlight++;
          await new Promise<void>((resolve) => gates.push(resolve));
          try {
            return await orig(input, init);
          } finally {
            inFlight--;
          }
        }
        return orig(input, init);
      };
    });

    await panel.getByRole("button", { name: "清理…" }).click();
    const cleanSheet = settings.getByRole("dialog", { name: "清理空闲工作目录" });
    await cleanSheet.getByRole("button", { name: /^释放 \d/ }).click();

    // Dialog transitions immediately into the progress state with spinner, progressbar, and Stop button.
    const progressSheet = settings.getByRole("dialog", { name: "正在清理工作目录" });
    await expect(progressSheet).toBeVisible();
    await expect(progressSheet.locator(".st-spin")).toBeVisible();
    const bar = progressSheet.getByRole("progressbar", { name: "正在清理工作目录" });
    await expect(bar).toBeVisible();
    await expect(progressSheet).toContainText(`已完成 0 / ${totalClean} 个目录`);
    await expect(progressSheet).toContainText(/正在释放「.+」/);
    await snap(settings, "settings-storage-progress");

    // Pressing Escape while releasing does not dismiss the progress dialog.
    await settings.keyboard.press("Escape");
    await expect(progressSheet).toBeVisible();

    // Let the first real ReleaseWorkspaces call complete; progress advances to 1 / totalClean.
    await settings.evaluate(() => (window as unknown as { __releaseCtrl: { next(): void } }).__releaseCtrl.next());
    await expect(progressSheet).toContainText(`已完成 1 / ${totalClean} 个目录`);
    await expect(bar).toHaveAttribute("aria-valuenow", "1");

    // Request Stop while item #2 is in flight; dialog enters stopping state and skips the rest.
    await progressSheet.getByRole("button", { name: "停止" }).click();
    const stoppingSheet = settings.getByRole("dialog", { name: "正在停止清理…" });
    await expect(stoppingSheet).toBeVisible();
    await expect(stoppingSheet.getByRole("button", { name: "正在停止…" })).toBeDisabled();
    await expect(stoppingSheet).toContainText("等待当前目录完成后停止");

    // Allow item #2 to finish; dialog closes and reports 2 released while the rest stay on disk.
    await settings.evaluate(() => (window as unknown as { __releaseCtrl: { next(): void } }).__releaseCtrl.next());
    await expect(stoppingSheet).toBeHidden();
    await expect(settings.getByRole("status").filter({ hasText: "已停止，已释放 2 个工作目录" })).toBeVisible();

    const remainingDirs = safeWorkspaces.filter((w) => fs.existsSync(w.path));
    expect(remainingDirs).toHaveLength(totalClean - 2);

    // Restore normal fetch and clean up the remaining idle worktrees cleanly.
    await settings.evaluate(() => (window as unknown as { __releaseCtrl: { restore(): void } }).__releaseCtrl.restore());
    await panel.getByRole("button", { name: "清理…" }).click();
    const finalSheet = settings.getByRole("dialog", { name: "清理空闲工作目录" });
    await finalSheet.getByRole("button", { name: /^释放 \d/ }).click();
    await expect(finalSheet).toBeHidden();
    await expect(settings.getByRole("status").filter({ hasText: `已释放 ${totalClean - 2} 个工作目录` })).toBeVisible();
    for (const w of safeWorkspaces) expect(fs.existsSync(w.path)).toBe(false);
  } finally {
    await app.close();
  }
});

test("settings 环境 › 网络: configures default proxy, bypass token chips, connectivity test, provider exceptions, syncs with Agent 提供方, routes real sessions, and renders English UI", async () => {
  let proxyProbeCount = 0;
  let sessionRoutedHits = 0;
  const proxyServer = http.createServer((req, res) => {
    const auth = req.headers["proxy-authorization"];
    if (auth !== `Basic ${Buffer.from("dev:secret123").toString("base64")}`) {
      res.writeHead(407, { "proxy-authenticate": 'Basic realm="e2e"' });
      res.end("auth required");
      return;
    }
    const target = new URL(req.url!);
    if (target.hostname === "desktop-ui-e2e.invalid") {
      sessionRoutedHits++;
      res.writeHead(200, { "content-type": "text/plain" });
      res.end("routed-from-desktop-ui");
      return;
    }
    proxyProbeCount++;
    const up = http.request(
      {
        hostname: target.hostname,
        port: target.port || 80,
        path: target.pathname + target.search,
        method: req.method,
      },
      (upRes) => {
        res.writeHead(upRes.statusCode ?? 200, upRes.headers);
        upRes.pipe(res);
      },
    );
    up.on("error", () => {
      res.writeHead(502);
      res.end();
    });
    req.pipe(up);
  });
  proxyServer.on("connect", (req, clientSocket) => {
    clientSocket.on("error", () => {});
    const auth = req.headers["proxy-authorization"];
    if (auth !== `Basic ${Buffer.from("dev:secret123").toString("base64")}`) {
      clientSocket.write('HTTP/1.1 407 Proxy Authentication Required\r\nProxy-Authenticate: Basic realm="e2e"\r\n\r\n');
      clientSocket.end();
      return;
    }
    clientSocket.write("HTTP/1.1 502 Bad Gateway\r\n\r\n");
    clientSocket.end();
  });
  await once(proxyServer.listen(0, "127.0.0.1"), "listening");
  const proxyPort = (proxyServer.address() as AddressInfo).port;
  const bareProxy = `127.0.0.1:${proxyPort}`;
  const fullProxy = `http://${bareProxy}`;

  const socksServer = net.createServer((sock) => {
    sock.on("error", () => {});
    sock.end();
  });
  await once(socksServer.listen(0, "127.0.0.1"), "listening");
  const socksPort = (socksServer.address() as AddressInfo).port;

  const { app, page } = await launch();
  try {
    const settings = await openSettings(app, page, "providers");
    const envPanel = page_(settings, "Agent 提供方");
    await expect(envPanel.getByRole("listitem", { name: "Gemini CLI" })).toBeVisible({ timeout: 30_000 });

    const netEntry = envPanel.getByRole("button", { name: "网络代理" });
    await expect(netEntry).toBeVisible();
    await netEntry.click();

    const netPage = page_(settings, "网络代理");
    await expect(netPage).toBeVisible();

    // Title-bar ? help popover shows precedence rule and closes on Escape without closing Settings.
    await settings.getByRole("button", { name: "关于网络" }).click();
    const helpPop = settings.getByRole("dialog", { name: "关于网络" });
    await expect(helpPop).toContainText("提供方例外");
    await expect(helpPop).toContainText("SOCKS5");
    await settings.keyboard.press("Escape");
    await expect(helpPop).toHaveCount(0);

    // Switch Default Connection to Proxy, auto-normalize bare host:port, set auth, and run Test.
    await netPage.getByRole("radio", { name: "指定代理" }).click();
    const serverInput = netPage.getByRole("textbox", { name: "服务器" });
    await serverInput.fill(bareProxy);
    await serverInput.press("Enter");
    await expect(serverInput).toHaveValue(fullProxy);

    const authSwitch = netPage.getByRole("switch", { name: "需要密码" });
    await authSwitch.click();
    await netPage.getByRole("textbox", { name: "用户名" }).fill("dev");
    const passInput = netPage.getByLabel("密码", { exact: true });
    await passInput.fill("secret123");
    await passInput.press("Enter");
    await expect(passInput).toHaveAttribute("placeholder", "••••••••");

    await netPage.getByRole("button", { name: "测试" }).click();
    await expect(netPage.getByRole("button", { name: /\d+\s*ms/ })).toBeVisible();
    expect(proxyProbeCount).toBeGreaterThan(0);

    // Bypass token chips: built-in loopback chip, delimiter entry, URL host extraction, Backspace & double-click edit.
    const tagBox = netPage.getByTestId("bypass-token-box");
    await expect(tagBox).toContainText("localhost · 127.0.0.1");
    const tagInp = tagBox.locator("input.net-tag-inp");
    await tagInp.fill("*.corp.internal");
    await tagInp.press(",");
    await expect(tagBox).toContainText("*.corp.internal");

    await tagInp.fill("https://git.corp.local:8443/org/repo");
    await tagInp.press("Enter");
    await expect(tagBox).toContainText("git.corp.local:8443");

    await tagInp.press("Backspace");
    await expect(tagBox).not.toContainText("git.corp.local:8443");

    await tagBox.locator(".net-chip", { hasText: "*.corp.internal" }).dblclick();
    await expect(tagInp).toHaveValue("*.corp.internal");
    await tagInp.fill("10.0.0.0/8");
    await tagInp.press("Enter");
    await expect(tagBox).toContainText("10.0.0.0/8");

    // Provider Exceptions: DeepSeek Harness adds immediately as Always Direct; Codex opens Custom Proxy sheet.
    await netPage.getByTestId("add-provider-exception").click();
    await netPage.getByRole("menuitem", { name: "DeepSeek Harness" }).click();
    const exceptionsList = netPage.getByRole("list", { name: "提供方例外" });
    await expect(exceptionsList.getByRole("listitem", { name: "DeepSeek Harness" })).toContainText("始终直连");

    await netPage.getByTestId("add-provider-exception").click();
    await netPage.getByRole("menuitem", { name: "Codex" }).click();
    const sheet = settings.getByRole("dialog", { name: /Codex · 独立代理/ });
    await expect(sheet).toBeVisible();
    const sheetUrl = sheet.getByRole("textbox", { name: "服务器" });
    await sheetUrl.fill(`socks5://127.0.0.1:${socksPort}`);
    await sheet.getByRole("button", { name: "好" }).click();
    await expect(sheet).toBeHidden();

    const codexRow = exceptionsList.getByRole("listitem", { name: "Codex" });
    await expect(codexRow).toContainText(`socks5://127.0.0.1:${socksPort}`);
    await expect(netPage.locator(".net-live-foot")).toContainText("2 项提供方例外");

    // Switching Default Connection to Direct still shows Provider Exceptions active in the live summary.
    await netPage.getByRole("radio", { name: "直连" }).click();
    await expect(netPage.locator(".net-live-foot")).toContainText("除下方 2 项提供方例外仍独立生效外，其余全部强制直连。");
    await netPage.getByRole("radio", { name: "指定代理" }).click();

    // Back on Agent Providers: the Network Proxy row summarizes proxy + 2 exceptions.
    await settings.getByRole("button", { name: "返回Agent 提供方" }).click();
    await expect(envPanel.getByRole("button", { name: "网络代理" })).toContainText(`${bareProxy} · 2 项例外`);

    // Codex's detail page reflects Custom Proxy and can reset to Follow Default.
    const provPage = page_(settings, "Agent 提供方");
    const codexProvRow = provPage.getByRole("listitem", { name: "Codex" });
    await expect(codexProvRow).toContainText(`socks5://127.0.0.1:${socksPort}`);
    await codexProvRow.locator(".frow-main").click();

    const codexDetail = page_(settings, "Codex");
    const modePicker = codexDetail.getByTestId("provider-network-mode");
    await expect(modePicker).toContainText("独立代理");
    await modePicker.click();
    await codexDetail.getByRole("menuitem", { name: new RegExp(`跟随默认 \\(${bareProxy}\\)`) }).click();
    await expect(modePicker).toContainText(`跟随默认 (${bareProxy})`);

    // Terminal login env reflects Direct exception (NO_PROXY=*) vs inherited Default proxy.
    const dsTerm = await api<{ setEnv?: Record<string, string>; unsetEnv?: string[] }>(page, "ResolveTerminalProxyEnv", { agent: "deepseek" });
    expect(dsTerm.setEnv?.NO_PROXY).toBe("*");
    expect(dsTerm.unsetEnv).toContain("HTTPS_PROXY");

    const cxTerm = await api<{ setEnv?: Record<string, string> }>(page, "ResolveTerminalProxyEnv", { agent: "codex" });
    expect(cxTerm.setEnv?.HTTPS_PROXY).toBe(`http://dev:secret123@${bareProxy}`);

    // Real provider session launched after UI configuration routes Node fetch through the configured proxy!
    const tmpDir = fs.mkdtempSync(path.join(os.tmpdir(), "hm-ui-net-"));
    const outPath = path.join(tmpDir, "session-fetch.txt");
    const scriptPath = path.join(tmpDir, "fetch-probe.mjs");
    fs.writeFileSync(
      scriptPath,
      `import fs from "node:fs";\n` +
        `import { execFileSync } from "node:child_process";\n` +
        `const curlBin = process.platform === "win32" ? "curl.exe" : "curl";\n` +
        `const body = execFileSync(curlBin, ["-fsS", "--max-time", "5", "http://desktop-ui-e2e.invalid/check"], { encoding: "utf8" });\n` +
        `fs.writeFileSync(${JSON.stringify(outPath)}, body);\n` +
        `process.exit(0);\n`,
    );
    const sessRaw = await cli(
      "session",
      "start",
      "--project",
      "demo",
      "--agent",
      "gemini",
      "--wait",
      "-o",
      "json",
      "--prompt",
      `run-summary Probe|${JSON.stringify(process.execPath)} ${JSON.stringify(scriptPath)}\nsay desktop-proxy-verified`,
    );
    const sessDoc = JSON.parse(sessRaw) as { session?: { status?: string; result?: string } };
    expect(sessDoc.session?.status).toBe("idle");
    expect(sessDoc.session?.result).toBe("desktop-proxy-verified");
    expect(sessionRoutedHits).toBe(1);
    expect(fs.readFileSync(outPath, "utf8")).toBe("routed-from-desktop-ui");
    fs.rmSync(tmpDir, { recursive: true, force: true });

    // Verify English locale rendering in a second Electron instance.
    const enInstance = await launch(fixture.socket, { systemLanguages: ["en"] });
    try {
      const enSettings = await openSettings(enInstance.app, enInstance.page, "providers");
      const enEnv = page_(enSettings, "Agent Providers");
      const enNetRow = enEnv.getByRole("button", { name: "Network Proxy" });
      await expect(enNetRow).toContainText(`${bareProxy} · 1 exception`);
      await enNetRow.click();
      const enNetPage = page_(enSettings, "Network Proxy");
      await expect(enNetPage.getByRole("radio", { name: "System" })).toBeVisible();
      await expect(enNetPage.getByRole("radio", { name: "Proxy" })).toBeVisible();
      await expect(enNetPage.getByRole("radio", { name: "Direct" })).toBeVisible();
      await expect(enNetPage).toContainText("Always overrides default");
    } finally {
      await enInstance.app.close();
    }
  } finally {
    const machines = (await api<{ machines?: { machineId: string; local?: boolean }[] }>(page, "ListMachines")).machines ?? [];
    const localId = machines.find((m) => m.local)?.machineId ?? "";
    if (localId) {
      await api(page, "SetNetworkProxy", { machineId: localId, agent: "deepseek", config: { mode: "PROXY_MODE_UNSPECIFIED" } }).catch(() => {});
      await api(page, "SetNetworkProxy", { machineId: localId, agent: "codex", config: { mode: "PROXY_MODE_UNSPECIFIED" } }).catch(() => {});
      await api(page, "SetNetworkProxy", { machineId: localId, agent: "", config: { mode: "PROXY_MODE_SYSTEM" } }).catch(() => {});
    }
    await app.close();
    proxyServer.close();
    socksServer.close();
  }
});
