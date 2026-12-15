import { createClient } from "@connectrpc/connect";
import { createConnectTransport } from "@connectrpc/connect-node";
import { codingAgentIds } from "@hermesh/core";
import { PairingKind } from "@hermesh/proto/identity";
import { LocalService } from "@hermesh/proto/local";
import { expect, test, type ElectronApplication, type Page } from "@playwright/test";
import { createHash } from "node:crypto";
import fs from "node:fs";
import http from "node:http";
import net, { type AddressInfo } from "node:net";
import os from "node:os";
import path from "node:path";
import { fixture, launch, snap, sys } from "./app";

// The first run against owner daemons nobody has set up (the fixture's fresh ones; each can be
// set up once), as docs/cold-start-prd.md has it: no account needed, signing in on its fourth
// step or later, with the official service in the browser, a server of one's own, or joining a
// Hermesh one has; then the account in Settings, signing out and in again. These computers can't
// run Her (their hermeshd has no her), so the first run goes past Her's step; coldstart.spec.ts
// has a computer that can.

test.describe.configure({ timeout: 180_000 });

/** The window grew into the main window. */
async function expectMainWindow(app: ElectronApplication, page: Page) {
  // A session on a small display may hide the sidebar; its toggle then stays in the top band.
  await expect(page.locator(".side-nav, .side-float")).toBeVisible({ timeout: 30_000 });
  await expect.poll(() => app.evaluate(({ BrowserWindow }) => BrowserWindow.getAllWindows()[0]?.getBounds().width ?? 0)).toBeGreaterThan(900);
}

/** From the welcome to the sign-in step: Her's step passed by on these computers. */
async function toSignIn(page: Page) {
  await page.getByRole("button", { name: "开始设置" }).click();
  await expect(page.getByRole("heading", { name: /^(已找到 \d+ 个 Agent 提供方|还没有可用的 Agent 提供方)$/ })).toBeVisible({ timeout: 30_000 });
  await page.getByRole("button", { name: /^(继续|稍后设置)$/ }).click();
  await expect(page.getByRole("heading", { name: "登录，接入 Hermesh 网络" })).toBeVisible();
}

/** From the signed-in sign-in step into the main window. */
async function finish(app: ElectronApplication, page: Page) {
  await expect(page.getByRole("heading", { name: "已接入 Hermesh 网络" })).toBeVisible({ timeout: 30_000 });
  await page.getByRole("button", { name: "继续" }).click();
  await expect(page.getByRole("heading", { name: "设置完成" })).toBeVisible();
  await page.getByRole("button", { name: "进入 Hermesh" }).click();
  await expectMainWindow(app, page);
}

/** 文件 › 连接 agent… (⇧⌘N), as the app menu sends it to the main window. */
async function connectAgent(app: ElectronApplication) {
  type Main = { hermeshTest: { mainWindow(): { webContents: { send(channel: string, c: string): void } } } };
  await app.evaluate(() => (globalThis as unknown as Main).hermeshTest.mainWindow().webContents.send("command", "newGrant"));
}

/** The settings window, on its account page. */
async function accountPage(app: ElectronApplication, page: Page) {
  const [settings] = await Promise.all([app.waitForEvent("window"), page.evaluate(() => window.hermesh?.openSettings("account"))]);
  await settings.waitForLoadState();
  return { settings, main: settings.getByRole("main", { name: "账号" }) };
}

test("the window opens at its last size, loading in the middle until hermeshd answers", async () => {
  const none = () => path.join(fs.mkdtempSync(path.join(os.tmpdir(), "hmsock-")), "none.sock");
  const width = (app: ElectronApplication) => app.evaluate(({ BrowserWindow }) => BrowserWindow.getAllWindows()[0]?.getBounds().width ?? 0);
  // A first start: the main window's size, as most starts are.
  const profile = fs.mkdtempSync(path.join(os.tmpdir(), "hmdesk-"));
  const { app, page } = await launch(none(), { profile });
  await expect(page.getByText("正在连接后台服务…")).toBeVisible();
  expect(await width(app)).toBeGreaterThan(900);
  await snap(page, "start-01-connecting");
  // The explanation only once it has kept not answering.
  await expect(page.getByText("Hermesh 的后台服务没有响应", { exact: false })).toBeHidden();
  await expect(page.getByText("Hermesh 的后台服务没有响应", { exact: false })).toBeVisible({ timeout: 15_000 });
  expect(await width(app)).toBeGreaterThan(900);
  await snap(page, "start-02-not-answering");
  await app.close();

  // The first run makes it compact, and it opens so next time.
  const first = await launch(fixture.fresh[0].socket, { profile });
  await expect(first.page.getByRole("heading", { name: "欢迎使用 Hermesh" })).toBeVisible();
  await expect.poll(() => width(first.app)).toBe(720);
  await first.app.close();
  const again = await launch(none(), { profile });
  await expect(again.page.getByText("正在连接后台服务…")).toBeVisible();
  expect(await width(again.app)).toBe(720);
  await again.app.close();
});

test("without an account: the agents looked for, the sign-in step left for later, the main window", async () => {
  const fresh = fixture.fresh[0];
  const { app, page } = await launch(fresh.socket);
  await expect(page.getByRole("heading", { name: "欢迎使用 Hermesh" })).toBeVisible();
  await snap(page, "first-01-welcome");
  await page.getByRole("button", { name: "开始设置" }).click();

  // Looking for them (the stand-ins wait for this test): every agent provider lit in turn.
  const release = (agent: string) => fs.writeFileSync(path.join(fresh.gate!, agent), "");
  await expect(page.getByRole("heading", { name: "正在查找 Agent 提供方…" })).toBeVisible();
  await expect(page.locator(".fr-sweep > span")).toHaveCount(codingAgentIds.filter((id) => id !== "gemini").length);
  await snap(page, "first-02-searching");
  for (const a of ["claude", "codex", "gemini", "antigravity"]) release(a);
  // The installed ones, signed in or not; one or more signed in lets Continue proceed right away.
  const found = page.getByRole("heading", { name: /^已找到 \d+ 个 Agent 提供方$/ });
  await expect(found).toBeVisible({ timeout: 30_000 });
  await expect(page.getByText("由个人助理帮你调度，或随处直接与它们对话。")).toBeVisible();
  const agents = page.getByRole("list", { name: "Agent 提供方" });
  await expect(found).toHaveText(`已找到 ${await agents.getByRole("listitem").count()} 个 Agent 提供方`);
  await expect(agents.getByRole("listitem", { name: "Claude Code" })).toContainText("2.1.4");
  await expect(agents.getByRole("listitem", { name: "Claude Code" })).toContainText("已登录");
  await expect(agents.getByRole("listitem", { name: "Gemini CLI" })).toContainText("已登录");
  await expect(agents.getByRole("listitem", { name: "Codex" })).toContainText("还没登录");
  await expect(agents.getByRole("listitem", { name: "Cursor" })).toHaveCount(0); // not installed: not listed
  await expect(page.getByText("绝不获取 Agent 的任何令牌和密钥，只像你自己在命令行里一样使用它们。")).toBeVisible();
  await expect(page.getByRole("list", { name: "项目" })).toHaveCount(0);
  await expect(page.getByRole("button", { name: "稍后设置" })).toHaveCount(0);
  await snap(page, "first-03-team");
  await page.getByRole("button", { name: "继续" }).click();

  // Her can't run here: on to signing in, which can wait.
  await expect(page.getByRole("heading", { name: "登录，接入 Hermesh 网络" })).toBeVisible();
  await expect(page.getByText("一张专为 AI Agent 搭的通信网：你的手机、电脑和各家 Agent 两两互通。")).toBeVisible();
  await expect(page.locator(".fr-bubble.up")).toBeVisible({ timeout: 10_000 });
  await snap(page, "first-04-network");
  await page.getByRole("button", { name: "暂不登录" }).click();
  await expect(page.getByRole("heading", { name: "设置完成" })).toBeVisible();
  await expect(page.getByText("这台电脑已准备好。")).toBeVisible();
  await page.getByRole("button", { name: "进入 Hermesh" }).click();
  await expectMainWindow(app, page);
  await expect(page.locator(".side-foot")).toContainText("未登录");
  // The main window opens on the overview: Her can't run here.
  await expect(page.getByRole("heading", { name: "概览", level: 1 })).toBeVisible();
  const status = await daemon(fresh.socket).getStatus({});
  expect([status.initialized, status.localMachineEnabled, status.relayHealth?.phase]).toEqual([false, true, "local"]);

  // What needs an account says so: from 文件 › 连接 agent…, and Settings.
  await connectAgent(app);
  await expect(page.getByRole("dialog", { name: "连接 agent需要登录" })).toBeVisible();
  await page.getByRole("dialog").getByRole("button", { name: "取消" }).click();
  const { settings, main } = await accountPage(app, page);
  await expect(main).toContainText("未登录");
  await expect(main).toContainText(sys("登录后，在任何地方都能连到这台 Mac，并接入云端助手和其他电脑。"));
  await expect(main.getByRole("button", { name: "登录", exact: true })).toBeVisible();
  await expect(main.getByRole("button", { name: "使用其他账号…" })).toHaveCount(0);
  await snap(settings, "settings-account-signed-out");
  // 设备: this Mac alone; adding an environment (the sidebar's +) needs the account.
  await settings.getByRole("navigation", { name: "设置" }).getByRole("button", { name: /^设备/ }).click();
  await expect(settings.getByRole("main", { name: "设备" }).getByRole("list", { name: "设备" }).getByRole("listitem")).toHaveCount(1);
  await settings.getByRole("button", { name: "添加环境…" }).click();
  await expect(settings.getByRole("dialog", { name: "添加环境需要登录" })).toBeVisible();
  await app.close();
});

test("the official service in the browser: the link brings the authorization, this Mac signs in on the sign-in step", async () => {
  const fresh = fixture.fresh[1];
  // A stand-in center: it only says where devices connect.
  const center = http.createServer((req, res) => {
    if (req.url !== "/.well-known/hermesh.json") return res.writeHead(404).end();
    res.writeHead(200, { "content-type": "application/json" }).end(JSON.stringify({ connect_url: fresh.relayURL }));
  });
  await new Promise<void>((r) => center.listen(0, "127.0.0.1", r));
  const centerURL = `http://127.0.0.1:${(center.address() as AddressInfo).port}`;

  const { app, page } = await launch(fresh.socket);
  await app.evaluate(({ shell }) => {
    const opened: string[] = [];
    Object.assign(globalThis, { opened });
    shell.openExternal = async (url: string) => void opened.push(url);
  });
  const link = (url: string) => app.evaluate(({ app }, u) => app.emit("open-url", { preventDefault() {} }, u), url);
  const browser = () => app.evaluate(() => (globalThis as unknown as { opened: string[] }).opened);
  // The stand-in center, as development builds take it.
  await page.evaluate((u) => localStorage.setItem("centerURL", u), centerURL);
  await toSignIn(page);

  // An account that already has an owner: joining it (cancelled here).
  await page.getByRole("button", { name: "登录", exact: true }).click();
  await expect(page.getByRole("heading", { name: "请在浏览器里完成登录" })).toBeVisible();
  await link("hermesh://join?owner=o_" + "a".repeat(24));
  await expect(page.getByText(sys("让这台 Mac 加入你的 Hermesh？"))).toBeVisible();
  await expect(page.getByText(sys("继续后按一次 Touch ID，再到你已有的设备上批准。", "继续后用一次系统密码，再到你已有的设备上批准。"))).toBeVisible();
  await page.getByRole("button", { name: "取消" }).click();
  await expect(page.getByRole("heading", { name: "登录，接入 Hermesh 网络" })).toBeVisible();

  // The browser gets only the challenge; the verifier stays in the main process's file (0600).
  await app.evaluate(() => void (globalThis as unknown as { opened: string[] }).opened.splice(0));
  await page.getByRole("button", { name: "登录", exact: true }).click();
  await expect(page.getByRole("heading", { name: "请在浏览器里完成登录" })).toBeVisible();
  await snap(page, "first-05-browser");
  await expect.poll(browser).toHaveLength(1);
  const opened = (await browser())[0];
  expect(opened.startsWith(`${centerURL}/app-login?challenge=`)).toBe(true);
  const challenge = new URL(opened).searchParams.get("challenge");
  const file = path.join(await app.evaluate(({ app }) => app.getPath("userData")), "sign-in.json");
  expect(fs.statSync(file).mode & 0o777).toBe(0o600);
  const { verifier } = JSON.parse(fs.readFileSync(file, "utf8"));
  expect(createHash("sha256").update(verifier).digest("base64url")).toBe(challenge);
  expect(await page.content()).not.toContain(verifier);

  // The link: one question, one Touch ID (the test signer), this Mac's machine kept.
  const before = (await daemon(fresh.socket).getStatus({})).localMachineId;
  await link(`hermesh://link?code=${fresh.claimCode}`);
  await expect(page.getByText(sys("让这台 Mac 成为你的可信设备？"))).toBeVisible();
  await expect(page.getByText(sys("以后有设备或 agent 要连接这台 Mac，都要你在这里按 Touch ID 批准。", "以后有设备或 agent 要连接这台电脑，都要你在这里用系统密码批准。"))).toBeVisible();
  await expect(page.getByRole("switch")).toHaveCount(0);
  await snap(page, "first-06-authorize");
  await page.getByRole("button", { name: "继续" }).click();
  await expect(page.getByRole("heading", { name: "已接入 Hermesh 网络" })).toBeVisible({ timeout: 30_000 });
  expect(fs.existsSync(file)).toBe(false);
  const status = await daemon(fresh.socket).getStatus({});
  expect([status.initialized, status.localMachineId]).toEqual([true, before]);
  await snap(page, "first-07-linked");
  // The iPhone next (docs/cold-start-iphone.md): the QR it scans, over the first run.
  await page.getByRole("button", { name: "添加 iPhone…" }).click();
  const add = page.getByRole("dialog", { name: "添加设备" });
  await expect(add.getByRole("img", { name: "给 iPhone 应用扫描的二维码" })).toHaveAttribute("data-link", /^hermesh:\/\/invite\?/, { timeout: 30_000 });
  await expect(add).toContainText("用 iPhone 上的 Hermesh 扫描");
  await snap(page, "first-07b-add-iphone");
  await add.getByRole("button", { name: "完成" }).click();
  await expect(add).toBeHidden();
  await finish(app, page);
  await expect(page.locator(".side-foot")).toHaveAttribute("data-signed-in", "true");
  await expect(page.locator(".side-foot")).not.toContainText("未登录");
  await app.close();
  center.close();
});

test("a server of one's own: its warnings, signing in on the sign-in step, then out and in again in Settings", async () => {
  const fresh = fixture.fresh[4];
  const { app, page } = await launch(fresh.socket);
  await toSignIn(page);
  await page.getByRole("button", { name: "使用自己的服务器…" }).click();
  await expect(page.getByText("连接你自己的服务器")).toBeVisible();
  await expect(page.getByRole("button", { name: "继续" })).toBeDisabled();

  // A server reached by its IP address is plain HTTP: said before going on. Not for a domain name, or this Mac.
  const plain = page.getByRole("note").filter({ hasText: "未加密（HTTP）" });
  await page.getByLabel("服务器地址").fill("203.0.113.7:8080");
  await expect(plain).toBeVisible();
  await page.getByLabel("服务器地址").fill("relay.example.com");
  await expect(plain).toHaveCount(0);

  // A network that blocks the server (a company proxy answering 403): said, with the raw cause behind 详情.
  const proxy = http.createServer((_, res) => res.writeHead(403, { "content-type": "text/html" }).end("<html>Blocked by policy</html>"));
  await new Promise<void>((r) => proxy.listen(0, "127.0.0.1", r));
  const blocked = `127.0.0.1:${(proxy.address() as AddressInfo).port}`;
  await page.getByLabel("服务器地址").fill(`http://${blocked}`);
  await page.getByLabel("认领码").fill(fresh.claimCode);
  await page.getByRole("button", { name: "继续" }).click();
  await page.getByRole("button", { name: "继续" }).click();
  const trouble = page.getByRole("alertdialog", { name: "连不上 Hermesh 服务器" });
  await expect(trouble).toHaveAccessibleDescription(sys(`当前网络可能拦住了 ${blocked}，公司网络和代理常会这样。换个网络（比如手机热点）再试，这台 Mac 上还什么都没改。`));
  await trouble.getByRole("button", { name: "详情" }).click();
  await expect(trouble.getByText("403 Forbidden")).toBeVisible();
  await trouble.getByRole("button", { name: "好" }).click();
  proxy.close();
  expect((await daemon(fresh.socket).getStatus({})).initialized).toBe(false);
  await page.getByRole("button", { name: "取消" }).click();

  await page.getByRole("button", { name: "使用自己的服务器…" }).click();
  await page.getByLabel("服务器地址").fill(fresh.relayURL);
  await page.getByLabel("认领码").fill(fresh.claimCode);
  await page.getByRole("button", { name: "继续" }).click();
  await page.getByRole("button", { name: "继续" }).click();
  await finish(app, page);

  // Settings: signed in, and the server it connects to.
  const { settings, main } = await accountPage(app, page);
  await expect(main).toContainText(`自己的服务器 · ${new URL(fresh.relayURL).host}`);
  await expect(main).toContainText("已连接");
  await expect(main).not.toContainText("需要登录");
  await expect(main.getByRole("button", { name: "高级…" })).toBeVisible();
  await snap(settings, "settings-account-signed-in");

  // Signing out keeps this Mac: its projects, sessions and Her; the others reach it no more.
  await main.getByRole("button", { name: "退出登录…" }).click();
  const ask = settings.getByRole("dialog", { name: "要退出登录吗？" });
  await expect(ask).toContainText(sys("这台 Mac 上的项目、任务和 Her 都会保留。其他设备和 agent 将无法连接这台 Mac。"));
  await ask.getByRole("button", { name: "退出登录" }).click();
  await expect(main).toContainText("已退出登录", { timeout: 30_000 });
  let status = await daemon(fresh.socket).getStatus({});
  expect([status.signedOut, status.localMachineEnabled, status.relayHealth?.phase]).toEqual([true, true, "local"]);
  await expect(page.locator(".side-foot")).toContainText("未登录");

  // Signing in again: a server of one's own only checks it; no Touch ID, the same machine.
  await main.getByRole("button", { name: "重新登录", exact: true }).click();
  await expect(main).toContainText("已连接", { timeout: 30_000 });
  status = await daemon(fresh.socket).getStatus({});
  expect([status.signedOut, status.initialized]).toEqual([false, true]);
  await expect(page.locator(".side-foot")).toHaveAttribute("data-signed-in", "true");
  await expect(page.locator(".side-foot")).not.toContainText("未登录");
  await app.close();
});

test("use another account: sign in to a new profile, cancel, and switch back to a saved profile", async () => {
  const [first, second] = fixture.fresh.slice(14, 16);
  const api = daemon(first.socket);
  const a = await api.setup({ relayUrl: first.relayURL, claimCode: first.claimCode, rootLabel: "mac-a", localMachineName: "mac-a", account: "a@example.com" });
  let relayUrl = second.relayURL;
  const center = http.createServer((req, res) => {
    if (req.url !== "/.well-known/hermesh.json") return res.writeHead(404).end();
    res.writeHead(200, { "content-type": "application/json" }).end(JSON.stringify({ connect_url: relayUrl }));
  });
  await new Promise<void>((resolve) => center.listen(0, "127.0.0.1", resolve));
  const centerURL = `http://127.0.0.1:${(center.address() as AddressInfo).port}`;
  const { app, page } = await launch(first.socket);
  try {
    await app.evaluate(({ shell }) => {
      const opened: string[] = [];
      Object.assign(globalThis, { opened });
      shell.openExternal = async (url: string) => void opened.push(url);
    });
    await expectMainWindow(app, page);
    const { settings, main } = await accountPage(app, page);
    await settings.evaluate((url) => localStorage.setItem("centerURL", url), centerURL);
    const another = main.getByRole("button", { name: "使用其他账号…" });
    const openAnother = () => another.click();
    const signOut = async () => {
      await main.getByRole("button", { name: "退出登录…" }).click();
      await settings.getByRole("dialog").getByRole("button", { name: "退出登录", exact: true }).click();
      await expect(main).toContainText("已退出登录");
    };
    const cancel = () => settings.getByRole("button", { name: "取消", exact: true }).click();
    const link = (url: string) => app.evaluate(({ app }, u) => app.emit("open-url", { preventDefault() {} }, u), url);
    const opened = () => app.evaluate(() => (globalThis as unknown as { opened: string[] }).opened);

    await expect(another).toHaveCount(0);
    await signOut();
    const hero = main.locator(".acct-hero");
    await expect(hero).toContainText("上次登录 a@example.com");
    const actions = hero.getByRole("button", { name: /^(使用其他账号…|重新登录)$/ });
    await expect(actions).toHaveText(["重新登录", "使用其他账号…"]);
    const boxes = await Promise.all([actions.nth(0).boundingBox(), actions.nth(1).boundingBox()]);
    expect(boxes[0]!.x + boxes[0]!.width).toBeLessThan(boxes[1]!.x);
    expect(Math.abs(boxes[0]!.y + boxes[0]!.height / 2 - boxes[1]!.y - boxes[1]!.height / 2)).toBeLessThan(1);
    await openAnother();
    await expect.poll(opened).toHaveLength(1);
    const browser = new URL((await opened())[0]);
    expect([browser.pathname, browser.searchParams.get("another"), browser.searchParams.get("owners")]).toEqual(["/app-login", "1", null]);
    await link(`hermesh://link?code=${second.claimCode}&account=b%40example.com`);
    await expect(settings.getByText("账号：b@example.com")).toBeVisible();
    await cancel();
    await expect(settings.getByRole("dialog")).toHaveCount(0);
    expect((await api.listProfiles({})).profiles.map((p) => [p.ownerId, p.current, p.signedOut])).toEqual([[a.ownerId, true, true]]);

    await openAnother();
    await expect.poll(opened).toHaveLength(2);
    expect(new URL((await opened())[1]).searchParams.get("challenge")).not.toBe(browser.searchParams.get("challenge"));
    await link("hermesh://link?code=invalid&account=b%40example.com");
    await settings.getByRole("button", { name: "继续", exact: true }).click();
    const trouble = settings.getByRole("alertdialog");
    await expect(trouble).toBeVisible();
    expect((await api.listProfiles({})).profiles.map((p) => [p.ownerId, p.current])).toEqual([[a.ownerId, true]]);
    await trouble.getByRole("button", { name: "好" }).click();
    await cancel();
    await expect(settings.getByRole("dialog")).toHaveCount(0);

    await openAnother();
    await expect.poll(opened).toHaveLength(3);
    await link(`hermesh://link?code=${second.claimCode}&account=b%40example.com`);
    await settings.getByRole("button", { name: "继续", exact: true }).click();
    await expect(settings.getByRole("dialog")).toHaveCount(0);
    const b = (await api.getStatus({})).ownerId;
    expect(b).toBeTruthy();
    expect(b).not.toBe(a.ownerId);
    expect((await api.listProfiles({})).profiles.map((p) => [p.ownerId, p.current, p.signedOut])).toEqual([[a.ownerId, false, true], [b, true, false]]);

    relayUrl = first.relayURL;
    await expect(another).toHaveCount(0);
    await signOut();
    await openAnother();
    await expect.poll(opened).toHaveLength(4);
    expect(new URL((await opened())[3]).searchParams.get("owners")).toBe(a.ownerId);
    await link(`hermesh://link?code=fixture-resume&owner=${a.ownerId}&account=a%40example.com`);
    await expect(settings.getByText("账号：a@example.com")).toBeVisible();
    await settings.getByRole("button", { name: "继续", exact: true }).click();
    await expect(settings.getByRole("dialog")).toHaveCount(0);
    expect((await api.listProfiles({})).profiles.map((p) => [p.ownerId, p.current, p.signedOut])).toEqual([[a.ownerId, true, false], [b, false, true]]);
    await expect(another).toHaveCount(0);
  } finally {
    await app.close();
    center.close();
  }
});

test("a Mac with no coding agent: the agents not installed, and on without them", async () => {
  const { app, page } = await launch(fixture.fresh[8].socket);
  await page.getByRole("button", { name: "开始设置" }).click();
  await expect(page.getByRole("heading", { name: "还没有可用的 Agent 提供方" })).toBeVisible({ timeout: 30_000 });
  await expect(page.getByText("安装并登录 Claude Code 或 Codex 后，Hermesh 会自己发现。")).toBeVisible();
  await expect(page.getByRole("list", { name: "Agent 提供方" }).getByRole("listitem", { name: "Claude Code" })).toContainText("没有安装");
  const others = page.getByRole("button", { name: "其他提供方（2）" });
  const folded = page.getByRole("listitem", { name: /^(DeepSeek Harness|Augment)$/ });
  await expect(folded).toHaveCount(0);
  await others.click();
  await expect(folded).toHaveCount(2);
  await others.click();
  await expect(folded).toHaveCount(0);
  await expect(page.getByRole("button", { name: "继续" })).toBeDisabled();
  // No agent provider to work: a project is not what it waits for.
  await expect(page.getByText("添加一个项目后即可继续", { exact: false })).toHaveCount(0);
  await snap(page, "first-08-no-agents");
  await page.getByRole("button", { name: "稍后设置" }).click();
  await expect(page.getByRole("heading", { name: "登录，接入 Hermesh 网络" })).toBeVisible();
  await app.close();
});

test("joining an owner: its connection address, the code compared there, the two digits typed here; removed later, set up again from the start", async () => {
  // The owner's first device (its test signer approves), and this computer joining it.
  const first = daemon(fixture.fresh[2].socket);
  const { connectAddress } = await first.setup({ relayUrl: fixture.fresh[2].relayURL, claimCode: fixture.fresh[2].claimCode, rootLabel: "first-mac" });
  const { app, page } = await launch(fixture.fresh[3].socket);
  await toSignIn(page);
  await page.getByRole("button", { name: "使用自己的服务器…" }).click();
  await page.getByRole("button", { name: "已在别的设备上用？加入它…" }).click();
  await expect(page.getByText("加入你已有的 Hermesh")).toBeVisible();
  await page.getByLabel("连接地址").fill("relay.example.com");
  await page.getByRole("button", { name: "继续" }).click();
  await expect(page.getByText("连接地址不对：应该像 relay.example.com/o_xxxxxxxx")).toBeVisible();
  await page.getByLabel("连接地址").fill(connectAddress);
  await page.getByRole("button", { name: "继续" }).click();
  await expect(page.getByText(sys("让这台 Mac 加入你的 Hermesh？"))).toBeVisible();
  await page.getByRole("button", { name: "继续" }).click();

  // The request shows the same verification code on the device that approves it.
  const code = page.getByLabel("核对码");
  await expect(code).toBeVisible({ timeout: 30_000 });
  await snap(page, "first-09-join-waiting");
  const deviceRequest = async () => (await first.listPairingRequests({})).pairings.find((p) => p.kind === PairingKind.DEVICE);
  await expect.poll(deviceRequest).toBeTruthy();
  const request = (await deviceRequest())!;
  await expect(code).toHaveAttribute("data-code", request.verificationCode);
  const { matchCode } = await first.approveDevicePairing({ code: request.code });

  await expect(page.getByText("输入已有设备上的两位数字")).toBeVisible({ timeout: 30_000 });
  const wrong = String((Number(matchCode) + 1) % 100).padStart(2, "0");
  await page.getByLabel("两位数字").fill(wrong);
  await page.getByRole("button", { name: "加入" }).click();
  await expect(page.getByText("数字不匹配。请输入你另一台设备上显示的两位数字。")).toBeVisible();
  await page.getByLabel("两位数字").fill(matchCode);
  await snap(page, "first-10-join-digits");
  await page.getByRole("button", { name: "加入" }).click();
  await finish(app, page);
  expect((await first.listDevices({})).devices.map((d) => d.label)).toHaveLength(2);

  // The first device removes it again: this one says so; set up again, from the welcome.
  const joined = (await first.listDevices({})).devices.find((d) => !d.thisDevice)!;
  await first.removeDevice({ keyId: joined.keyId });
  await expect(page.getByRole("heading", { name: sys("这台 Mac 已不在你的 Hermesh 账号里") })).toBeVisible({ timeout: 30_000 });
  await snap(page, "first-11-removed");
  await page.getByRole("button", { name: sys("重新设置这台 Mac") }).click();
  await expect(page.getByRole("heading", { name: "欢迎使用 Hermesh" })).toBeVisible({ timeout: 30_000 });
  await app.close();
});

test("adding a device in settings: the iPhone scans the QR, its join request opens there with nothing to compare, also from its notification", async () => {
  const home = daemon(fixture.fresh[6].socket);
  const { ownerId } = await home.setup({ relayUrl: fixture.fresh[6].relayURL, claimCode: fixture.fresh[6].claimCode, rootLabel: "home-mac" });
  const { app, page } = await launch(fixture.fresh[6].socket);
  await expectMainWindow(app, page);
  const { settings } = await accountPage(app, page);
  await settings.getByRole("navigation", { name: "设置" }).getByRole("button", { name: /^设备/ }).click();
  const main = settings.getByRole("main", { name: "设备" });
  await main.getByRole("button", { name: "添加设备…" }).click();
  const sheet = settings.getByRole("dialog");
  await expect(sheet.getByRole("heading", { name: "添加设备" })).toBeVisible();
  // An iPhone scans the QR (docs/cold-start-iphone.md): the relay, this owner and a key.
  const qr = sheet.getByRole("img", { name: "给 iPhone 应用扫描的二维码" });
  await expect(qr).toHaveAttribute("data-link", /^hermesh:\/\/invite\?/, { timeout: 30_000 });
  const invite = new URL((await qr.getAttribute("data-link"))!);
  expect([invite.searchParams.get("relay"), invite.searchParams.get("owner"), invite.searchParams.get("name")]).toEqual([fixture.fresh[6].relayURL, ownerId, "home-mac"]);
  await snap(settings, "settings-add-device");
  // Another computer follows the steps, an own server's with its address.
  await sheet.getByRole("button", { name: "添加另一台电脑…" }).click();
  await expect(sheet).toContainText("在那台设备上安装 Hermesh");
  await expect(sheet).toContainText("点「使用自己的服务器…」，再点「加入它…」，填入这个连接地址：");
  await snap(settings, "settings-add-computer");

  // The iPhone that scanned it asks to join: its request takes the sheet, with no code to compare.
  const { verificationCode } = await daemon(fixture.fresh[7].socket).requestJoin({ relayUrl: invite.searchParams.get("relay")!, ownerId: invite.searchParams.get("owner")!,
    rootLabel: "iphone", rootPlatform: "ios", inviteKey: new Uint8Array(Buffer.from(invite.searchParams.get("key")!, "base64url")) });
  const title = sheet.getByRole("heading", { name: "「iphone」想成为你的可信设备" });
  await expect(title).toBeVisible({ timeout: 30_000 });
  await expect(sheet).toContainText("它扫了这里显示的二维码，无需核对");
  await expect(sheet).not.toContainText(verificationCode);
  await snap(settings, "settings-add-device-invited");

  // Its notification, clicked: it stays in settings; the main window opens nothing.
  type Hook = { hermeshTest: { notifications(): { title: string; click(): void }[] } };
  const notice = "请求成为可信设备";
  await expect.poll(() => app.evaluate(() => (globalThis as unknown as Hook).hermeshTest.notifications().map((n) => n.title))).toContain(notice);
  await app.evaluate((_, t) => (globalThis as unknown as Hook).hermeshTest.notifications().find((n) => n.title === t)?.click(), notice);
  await expect(title).toBeVisible();
  await expect(page.getByRole("dialog")).toHaveCount(0);

  await sheet.getByRole("button", { name: "加为可信设备" }).click();
  await expect(settings.getByRole("status").filter({ hasText: "「iphone」已加入" })).toBeVisible({ timeout: 30_000 });
  await expect(sheet).toBeHidden();

  // The same QR again, now spent (one device per QR): its request comes from scanning, but its code is compared.
  await main.getByRole("button", { name: "添加设备…" }).click();
  await expect(qr).toHaveAttribute("data-link", /^hermesh:\/\/invite\?/, { timeout: 30_000 });
  const again = await daemon(fixture.fresh[13].socket).requestJoin({ relayUrl: invite.searchParams.get("relay")!, ownerId: invite.searchParams.get("owner")!,
    rootLabel: "second-iphone", rootPlatform: "ios", inviteKey: new Uint8Array(Buffer.from(invite.searchParams.get("key")!, "base64url")) });
  await expect(sheet.getByRole("heading", { name: "「second-iphone」想成为你的可信设备" })).toBeVisible({ timeout: 30_000 });
  await expect(sheet).toContainText("它扫的二维码已过期，请核对它显示的核对码");
  await expect(sheet).toContainText(again.verificationCode);
  await snap(settings, "settings-add-device-stale");
  await sheet.getByRole("button", { name: "拒绝" }).click();
  await expect(sheet).toBeHidden();
  await app.close();
});

test("erasing everything: what it erases, the server's address typed, Touch ID, then the first run says what was done", async () => {
  const fresh = fixture.fresh[9];
  const mac = daemon(fresh.socket);
  await mac.setup({ relayUrl: fresh.relayURL, claimCode: fresh.claimCode, rootLabel: "erase-mac", localMachineName: "erase-mac" });
  const host = new URL(fresh.relayURL).host;
  const profile = fs.mkdtempSync(path.join(os.tmpdir(), "hmdesk-"));
  const { app, page } = await launch(fresh.socket, { profile });
  await expectMainWindow(app, page);
  const { settings, main } = await accountPage(app, page);
  await main.getByRole("button", { name: "全部清空…" }).click();

  // What it erases, by name (this Mac's machine is this Mac), and what stays.
  const sheet = settings.getByRole("dialog", { name: "全部清空 Hermesh？" });
  await expect(sheet).toContainText(sys("erase-mac 这台 Mac"));
  await expect(sheet).toContainText(`自己的服务器 · ${host}`);
  await expect(sheet).toContainText("有未提交改动的 worktree：挪到一边保留");
  // Escape doesn't close it; the button waits for the server's address.
  await settings.keyboard.press("Escape");
  await expect(sheet).toBeVisible();
  const erase = sheet.getByRole("button", { name: "全部清空", exact: true });
  await expect(erase).toBeDisabled();
  await sheet.getByLabel(/清空后不能撤销/).fill(` ${host.toUpperCase()} `);
  // The test signer approves (Touch ID); this Mac is the only one, so it erases itself at once.
  await Promise.all([settings.waitForEvent("close"), erase.click()]);

  // The first run, saying once what was done.
  await expect(page.getByRole("heading", { name: "欢迎使用 Hermesh" })).toBeVisible({ timeout: 30_000 });
  const note = page.getByRole("status").filter({ hasText: "Hermesh 已全部清空" });
  await expect(note).toBeVisible();
  await snap(page, "first-erased");
  expect((await mac.getStatus({})).erased?.eraseId).toBeTruthy();
  await note.getByRole("button", { name: "关闭" }).click();
  await expect(note).toBeHidden();
  await app.close();

  // Closed, it stays closed; the first run is still to be done.
  const again = await launch(fresh.socket, { profile });
  await expect(again.page.getByRole("heading", { name: "欢迎使用 Hermesh" })).toBeVisible();
  await expect(again.page.getByText("Hermesh 已全部清空")).toHaveCount(0);
  await again.app.close();
});

test("a trusted device's environment says so, and removing it removes the device, as in 设备 (docs/settings-environments.md D13)", async () => {
  // This Mac's owner, and a PC that joins it as a trusted device with its own machine.
  const first = daemon(fixture.fresh[10].socket);
  await first.setup({ relayUrl: fixture.fresh[10].relayURL, claimCode: fixture.fresh[10].claimCode, rootLabel: "first-mac" });
  const { ownerId } = await first.getStatus({});
  const pc = daemon(fixture.fresh[11].socket);
  const join = await pc.requestJoin({ relayUrl: fixture.fresh[10].relayURL, ownerId, rootLabel: "work-pc", rootPlatform: "windows", localMachineName: "work-pc" });
  await expect.poll(async () => (await first.listPairingRequests({})).pairings.some((p) => p.kind === PairingKind.DEVICE)).toBe(true);
  const { matchCode } = await first.approveDevicePairing({ code: join.code });
  await expect.poll(async () => (await pc.waitJoin({ code: join.code })).done, { timeout: 30_000 }).toBe(true);
  await pc.confirmJoin({ code: join.code, accept: true, matchCode });
  await expect.poll(async () => (await first.listDevices({})).devices.find((d) => d.label === "work-pc")?.machineId ?? "", { timeout: 30_000 }).not.toBe("");

  const { app, page } = await launch(fixture.fresh[10].socket);
  const [settings] = await Promise.all([app.waitForEvent("window"), page.evaluate(() => window.hermesh?.openSettings("env"))]);
  await settings.getByRole("navigation", { name: "设置" }).getByRole("button", { name: /^work-pc/ }).click();
  const env = settings.getByRole("main", { name: "work-pc" });
  await expect(env.locator(".set-hero")).toContainText("可信设备");
  await snap(settings, "settings-machine-trusted-device");
  await env.getByRole("button", { name: "移除…" }).click();
  const dialog = settings.getByRole("dialog", { name: "移除可信设备「work-pc」？" });
  await expect(dialog).toContainText("该设备将立即失去批准权限，其关联的执行环境也会一并移除。");
  await dialog.getByRole("button", { name: "移除" }).click();
  await expect.poll(async () => (await first.listDevices({})).devices.map((d) => d.label), { timeout: 30_000 }).toEqual(["first-mac"]);
  await expect.poll(async () => (await pc.getStatus({})).removed, { timeout: 30_000 }).toBe(true);
  await app.close();
});

test("after cold start without signing in: hermesh://join from the browser works in the main window, in Settings, and when no sheet was open", async () => {
  // Existing owner account (as on hermesh.io when the account already has trusted devices).
  const existing = daemon(fixture.fresh[5].socket);
  await existing.setup({ relayUrl: fixture.fresh[5].relayURL, claimCode: fixture.fresh[5].claimCode, rootLabel: "home-mac" });
  const { ownerId } = await existing.getStatus({});

  const center = http.createServer((req, res) => {
    if (req.url !== "/.well-known/hermesh.json") return res.writeHead(404).end();
    res.writeHead(200, { "content-type": "application/json" }).end(JSON.stringify({ connect_url: fixture.fresh[5].relayURL }));
  });
  await new Promise<void>((r) => center.listen(0, "127.0.0.1", r));
  const centerURL = `http://127.0.0.1:${(center.address() as AddressInfo).port}`;

  // Proxy fresh[12]'s socket so we can inject both a terminal WaitJoin failure (verifying
  // TroubleSheet returns to the auth step instead of leaving a dead waiting screen) and a genuine
  // mid-WaitJoin "socket hang up" (verifying SignInFlow rides through daemon restarts seamlessly).
  let waitJoinMode: "pass" | "fail-not-found" | "hangup-once" = "pass";
  let hungUp = false;
  const proxySocket = path.join(path.dirname(fixture.fresh[12].socket), "proxy.sock");
  const proxy = net.createServer((client) => {
    let decided = false;
    const chunks: Buffer[] = [];
    let upstream: net.Socket | undefined;
    client.on("data", (chunk) => {
      if (decided) {
        upstream?.write(chunk);
        return;
      }
      chunks.push(chunk);
      const head = Buffer.concat(chunks);
      const end = head.indexOf("\r\n\r\n");
      if (end < 0) return;
      decided = true;
      const firstLine = head.subarray(0, head.indexOf("\r\n")).toString("utf8");
      if (firstLine.includes("/WaitJoin")) {
        if (waitJoinMode === "fail-not-found") {
          const body = JSON.stringify({ code: "not_found", message: "no such join request; ask again" });
          client.end(`HTTP/1.1 404 Not Found\r\nContent-Type: application/json\r\nContent-Length: ${Buffer.byteLength(body)}\r\nConnection: close\r\n\r\n${body}`);
          return;
        }
        if (waitJoinMode === "hangup-once") {
          waitJoinMode = "pass";
          hungUp = true;
          client.destroy();
          return;
        }
      }
      upstream = net.connect(fixture.fresh[12].socket);
      upstream.write(head);
      upstream.pipe(client);
      client.on("error", () => upstream?.destroy());
      upstream.on("error", () => client.destroy());
    });
  });
  await new Promise<void>((r) => proxy.listen(proxySocket, r));

  // Finish cold start without signing in, entering the main window.
  const { app, page } = await launch(proxySocket);
  await app.evaluate(({ shell }) => {
    shell.openExternal = async () => {};
  });
  await page.evaluate((u) => localStorage.setItem("centerURL", u), centerURL);
  await toSignIn(page);
  await page.getByRole("button", { name: "暂不登录" }).click();
  await expect(page.getByRole("heading", { name: "设置完成" })).toBeVisible();
  await page.getByRole("button", { name: "进入 Hermesh" }).click();
  await expectMainWindow(app, page);
  await expect(page.locator(".side-foot")).toContainText("未登录");

  const link = (url: string) => app.evaluate(({ app }, u) => app.emit("open-url", { preventDefault() {} }, u), url);
  const joinURL = `hermesh://join?owner=${ownerId}`;

  // 1. Signing in from the main window ("需要登录" -> "登录"): MainWindow's wake listener must not steal the link.
  await connectAgent(app);
  await page.getByRole("dialog", { name: "连接 agent需要登录" }).getByRole("button", { name: "登录" }).click();
  await expect(page.getByRole("heading", { name: "请在浏览器里完成登录" })).toBeVisible();
  await link(joinURL);
  await expect(page.getByText(sys("让这台 Mac 加入你的 Hermesh？"))).toBeVisible();
  await page.getByRole("button", { name: "取消" }).click();
  await expect(page.getByRole("dialog")).toHaveCount(0);

  // 2. Arriving when no sheet is open (even after the main window was closed to the menu bar): opens the window and the join confirmation directly.
  await page.evaluate(() => window.close());
  await expect.poll(() => app.windows().length).toBe(0);
  const reopened = app.waitForEvent("window");
  await link(`hermesh://join?owner=${"o_" + "b".repeat(24)}`);
  const mainPage = await reopened;
  await expect(mainPage.getByText(sys("让这台 Mac 加入你的 Hermesh？"))).toBeVisible({ timeout: 30_000 });
  await mainPage.getByRole("button", { name: "取消" }).click();
  await expect(mainPage.getByRole("dialog")).toHaveCount(0);

  // 3. Signing in from Settings › 账号 (a separate window while the main window is also open):
  // routes the join link to Settings, allows switching accounts (a second join link while on auth),
  // recovers to the Continue step after a terminal WaitJoin failure, and rides through a mid-WaitJoin
  // "hermeshd: socket hang up" without showing an error or losing the pending join.
  const { settings, main } = await accountPage(app, mainPage);
  await main.getByRole("button", { name: "登录", exact: true }).click();
  await expect(settings.getByRole("heading", { name: "请在浏览器里完成登录" })).toBeVisible();
  await link(`hermesh://join?owner=${"o_" + "c".repeat(24)}`);
  await expect(settings.getByText(sys("让这台 Mac 加入你的 Hermesh？"))).toBeVisible();
  // Switching account in the browser ("使用其他账号") and clicking Join again updates the target owner on the spot.
  await link(joinURL);
  await expect(settings.getByText(sys("让这台 Mac 加入你的 Hermesh？"))).toBeVisible();

  // 3a. Terminal WaitJoin error: dismissing TroubleSheet returns to auth with an active Continue button (not a dead wait screen).
  waitJoinMode = "fail-not-found";
  await settings.getByRole("button", { name: "继续" }).click();
  const trouble = settings.getByRole("alertdialog", { name: "没能加入你的 Hermesh" });
  await expect(trouble).toBeVisible({ timeout: 30_000 });
  await trouble.getByRole("button", { name: "好" }).click();
  await expect(trouble).toBeHidden();
  await expect(settings.getByText(sys("让这台 Mac 加入你的 Hermesh？"))).toBeVisible();

  // 3b. Real mid-WaitJoin "hermeshd: socket hang up": retried silently, then completes once approved on the other device.
  type CallsHook = { hermeshTest: { forwardedCalls(): Record<string, number> } };
  const waitCallsBefore = await app.evaluate(() => (globalThis as unknown as CallsHook).hermeshTest.forwardedCalls().WaitJoin ?? 0);
  waitJoinMode = "hangup-once";
  await settings.getByRole("button", { name: "继续" }).click();

  const code = settings.getByLabel("核对码");
  await expect(code).toBeVisible({ timeout: 30_000 });
  const shownCode = await code.getAttribute("data-code");
  expect(shownCode).toBeTruthy();
  await expect.poll(() => hungUp).toBe(true);
  await expect.poll(() => app.evaluate(() => (globalThis as unknown as CallsHook).hermeshTest.forwardedCalls().WaitJoin ?? 0)).toBeGreaterThanOrEqual(waitCallsBefore + 2);
  await expect(trouble).toHaveCount(0);

  const deviceRequest = async () =>
    (await existing.listPairingRequests({})).pairings.find((p) => p.kind === PairingKind.DEVICE && p.verificationCode === shownCode);
  await expect.poll(deviceRequest).toBeTruthy();
  const request = (await deviceRequest())!;
  const { matchCode } = await existing.approveDevicePairing({ code: request.code });
  await expect(settings.getByText("输入已有设备上的两位数字")).toBeVisible({ timeout: 30_000 });
  await settings.getByLabel("两位数字").fill(matchCode);
  await settings.getByRole("button", { name: "加入" }).click();

  await expect(main).toContainText("已连接", { timeout: 30_000 });
  await expect(mainPage.locator(".side-foot")).toHaveAttribute("data-signed-in", "true");
  await app.close();
  proxy.close();
  center.close();
});

/** hermeshd's local API on socket, as another of the owner's devices uses it. */
const daemon = (socket: string) =>
  createClient(LocalService, createConnectTransport({ baseUrl: "http://hermeshd", httpVersion: "1.1", nodeOptions: { socketPath: socket } }));
