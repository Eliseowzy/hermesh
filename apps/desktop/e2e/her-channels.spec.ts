import { expect, test } from "@playwright/test";
import { fixture, launch, sessionList, snap } from "./app";

// Her's chat channels in the app (docs/her-channels.md §4.6, docs/her-channels-demo.html), against her-server, whose
// Her is on a fake Telegram and a fake Feishu. Run by TestDesktopHerChannels, which has connected and claimed a
// Telegram bot, had 小周 ask in 前端组 after 王磊 said something there, had 小周 write to Her directly, and left a
// question in 发版群 waiting for the owner's approval. The card under Abilities says how the channels stand; the
// pages show the account, its places, one place with its switch and the people who asked; adding a channel by
// token refuses a wrong one, Feishu's QR makes an app that waits for an administrator, and Lark's form says why its
// app does not work. In the session list a place's conversation has the channel's mark, the place's name, the
// channel and kind, no rename, and deleting it is clearing the place; its conversation shows who asked, the
// group's talk before it folded away, and where the composer's words go.

test("Her's chat channels: the card, the pages, adding one, and the places' conversations", async () => {
  test.setTimeout(400_000);
  const { app, page } = await launch(fixture.socket, {});
  await page.setViewportSize({ width: 1440, height: 900 });
  // Links open in the owner's browser; here they open nothing.
  await app.evaluate(({ shell }) => {
    shell.openExternal = async () => {};
  });
  await page.locator(".side-nav").getByRole("button", { name: /^Her/ }).click();
  const avatar = page.getByTestId("her-avatar");
  await expect(avatar).toBeVisible({ timeout: 120_000 });
  await avatar.click();
  const herPage = page.getByRole("complementary", { name: "助手设置" });
  await herPage.getByRole("tab", { name: "能力" }).click();

  // The card, right under the connectors, a whole row.
  const card = herPage.getByTestId("her-channels");
  await expect(card).toHaveAttribute("aria-label", "渠道，1 个已接入", { timeout: 30_000 });
  const tray = await herPage.getByTestId("her-connectors-tray").boundingBox();
  const cardBox = await card.boundingBox();
  expect(cardBox!.y).toBeGreaterThan(tray!.y + tray!.height - 1);
  expect(Math.abs(cardBox!.width - tray!.width)).toBeLessThan(2);
  await snap(page, "channels-card");

  // The channels: the Telegram bot, then what can be added, and what the channels' servers see.
  await card.click();
  const channels = page.getByTestId("her-channels-page");
  const connected = channels.locator("section").filter({ has: page.getByRole("heading", { name: "已接入" }) });
  const tgRow = connected.getByRole("button", { name: /Telegram/ });
  await expect(tgRow).toContainText("@her_test_bot · 已连接 · ", { timeout: 30_000 });
  await expect(channels.getByTestId("her-channel-add-feishu")).toContainText("扫码创建应用，一步完成");
  await expect(channels.getByTestId("her-channel-add-telegram")).toContainText("填入在 @BotFather 创建的 bot token");
  await expect(channels.getByTestId("her-channel-add-lark")).toContainText("Lark（国际版）");
  // On the machine Her runs on: her-server, this Mac (HERMESH_HER_ON_MAC) or linux-her (HERMESH_DOCKER).
  await expect(channels).toContainText(/应用凭据保存在 (her-server|owner-mac|linux-her) 上，不经过 Hermesh 的服务器。/);
  await snap(page, "channels-page");

  // The account: its places, the owner's own chat first.
  await tgRow.click();
  const account = page.getByTestId("her-channel-account-page");
  await expect(account.getByTestId("her-channel-state")).toHaveText(/^已连接 · \d+ 个场所$/, { timeout: 30_000 });
  const places = account.getByTestId("her-channel-places");
  await expect(places.getByRole("button").first()).toContainText("你单聊 · 主对话");
  await expect(places.getByTestId("her-channel-place-前端组")).toContainText("群");
  await expect(places.getByTestId("her-channel-place-发版群")).toContainText("群");
  await expect(places.getByTestId("her-channel-place-小周")).toContainText("单聊");
  await expect(account).toContainText("需要批准的操作仍然只有你能批。");
  await snap(page, "channels-account");

  // One place: whether Her replies there, and the people who asked, one of them blocked and let back.
  await places.getByTestId("her-channel-place-前端组").click();
  const place = page.getByTestId("her-channel-place-page");
  const reply = place.getByTestId("her-channel-reply");
  await expect(reply).toHaveAttribute("aria-checked", "true", { timeout: 30_000 });
  const askers = place.getByTestId("her-channel-askers");
  await expect(askers).toContainText("小周");
  await expect(askers).not.toContainText("王磊");
  await askers.getByTestId("her-channel-block-小周").click();
  await expect(askers).toContainText("已拉黑", { timeout: 30_000 });
  await expect(askers.getByTestId("her-channel-block-小周")).toHaveText("解除");
  await askers.getByTestId("her-channel-block-小周").click();
  await expect(askers).not.toContainText("已拉黑", { timeout: 30_000 });
  await reply.click();
  await expect(reply).toHaveAttribute("aria-checked", "false", { timeout: 30_000 });
  await snap(page, "channels-place");
  await place.getByRole("button", { name: "返回" }).click();
  await expect(places.getByTestId("her-channel-place-前端组")).toContainText("群 · 已暂停", { timeout: 30_000 });
  await places.getByTestId("her-channel-place-前端组").click();
  await reply.click();
  await expect(reply).toHaveAttribute("aria-checked", "true", { timeout: 30_000 });
  // Clearing asks first; not now.
  await place.getByTestId("her-channel-clear").click();
  const sheet = page.getByRole("dialog");
  await expect(sheet).toContainText("清空「前端组」的对话？");
  await expect(sheet).toContainText("Her 仍在群里；要让它离开，请在 Telegram 里把它移出。");
  await sheet.getByRole("button", { name: "取消" }).click();
  await place.getByRole("button", { name: "返回" }).click();
  await account.getByRole("button", { name: "返回" }).click();

  // A wrong token is refused where it was typed.
  await channels.getByTestId("her-channel-add-telegram").click();
  const addTg = page.getByTestId("her-channel-add-telegram-page");
  await addTg.getByLabel("Bot token").fill("123456:WRONG");
  await addTg.getByTestId("her-channel-connect").click();
  await expect(addTg).toContainText("Telegram 不认这个 token", { timeout: 30_000 });
  await snap(page, "channels-add-telegram");
  await addTg.getByRole("button", { name: "取消" }).click();

  // Feishu by QR: the code, a scan, and an app that waits for its administrator.
  await channels.getByTestId("her-channel-add-feishu").click();
  const addFs = page.getByTestId("her-channel-add-feishu-page");
  await expect(addFs.getByTestId("her-channel-qr").locator("svg")).toBeVisible({ timeout: 30_000 });
  await expect(addFs).toContainText("用飞书扫码");
  await expect(addFs).toContainText("二维码 1 小时内有效 · 正在等待扫码");
  await snap(page, "channels-add-feishu");
  await fetch(`${fixture.feishu}/e2e/scan`, { method: "POST" });
  const notYet = addFs.getByTestId("her-channel-not-yet");
  await expect(notYet).toContainText("还不能使用", { timeout: 60_000 });
  await expect(notYet).toContainText("飞书拒绝了这个应用的机器人");
  await snap(page, "channels-feishu-not-yet");
  await notYet.getByRole("button", { name: "稍后再说" }).click();
  const fsRow = connected.getByRole("button", { name: /^飞书/ });
  await expect(fsRow.locator(".fdesc.warn")).toContainText("飞书拒绝了这个应用的机器人", { timeout: 30_000 });
  await channels.getByRole("button", { name: "返回" }).click();
  await expect(card).toHaveAttribute("aria-label", "渠道，1 个要处理", { timeout: 30_000 });
  await card.click();
  await fsRow.click();
  await account.getByTestId("her-channel-remove").click();
  await expect(sheet).toContainText("断开飞书？");
  await sheet.getByRole("button", { name: "断开飞书" }).click();
  await expect(connected.getByRole("button", { name: /^飞书/ })).toHaveCount(0, { timeout: 30_000 });

  // Lark by hand: what to set up, copied as a scan asks for it, and why its app does not work.
  await channels.getByTestId("her-channel-add-lark").click();
  const addLark = page.getByTestId("her-channel-add-lark-page");
  await expect(addLark.getByTestId("her-channel-copy-scopes")).toBeVisible({ timeout: 30_000 });
  await addLark.getByLabel("App ID").fill("cli_e2e_lark");
  await addLark.getByLabel("App Secret").fill("e2e-lark-secret");
  await snap(page, "channels-add-lark");
  await addLark.getByTestId("her-channel-connect").click();
  await expect(addLark.locator(".ch-err")).toBeVisible({ timeout: 30_000 });
  await addLark.getByRole("button", { name: "取消" }).click();

  // WeChat by QR: a scan, the digits WeChat shows on the phone (a wrong try first), and the bot is the scanner's
  // at once, with nothing about groups.
  await expect(channels.getByTestId("her-channel-add-weixin")).toContainText("用微信扫码，就能在微信里和 Her 对话");
  await channels.getByTestId("her-channel-add-weixin").click();
  const addWx = page.getByTestId("her-channel-add-weixin-page");
  await expect(addWx.getByTestId("her-channel-qr").locator("svg")).toBeVisible({ timeout: 30_000 });
  await expect(addWx).toContainText("用微信扫码");
  await expect(addWx).toContainText("微信里只能和 Her 单聊，不能把它拉进群。");
  await expect(addWx.getByTestId("her-channel-wx-state")).toContainText("二维码 5 分钟内有效 · 正在等待扫码");
  await snap(page, "channels-add-weixin");
  await fetch(`${fixture.weixin}/e2e/scan`, { method: "POST", body: JSON.stringify({ owner: "wx-lin", code: "246810" }) });
  const digits = addWx.getByTestId("her-channel-wx-code");
  await expect(digits).toContainText("输入手机上显示的数字", { timeout: 30_000 });
  await digits.getByLabel("输入手机上显示的数字").fill("111111");
  await digits.getByRole("button", { name: "继续" }).click();
  await expect(digits).toContainText("数字不对，请对照手机重新输入。", { timeout: 30_000 });
  await snap(page, "channels-weixin-code");
  await digits.getByLabel("输入手机上显示的数字").fill("246810");
  await digits.getByRole("button", { name: "继续" }).click();
  const wxMade = addWx.getByTestId("her-channel-made");
  await expect(wxMade).toContainText("在微信里给 Her 发一句话就能开始。", { timeout: 30_000 });
  await expect(wxMade).toContainText("和 Her 单聊");
  await expect(wxMade).not.toContainText("把 Her 拉进群");
  await snap(page, "channels-weixin-made");
  await wxMade.getByRole("button", { name: "完成" }).click();
  await expect(account.getByTestId("her-channel-state")).toHaveText(/^已连接 · \d+ 个场所$/, { timeout: 30_000 });
  await expect(account.getByTestId("her-channel-places").getByRole("button").first()).toContainText("你单聊 · 主对话");
  await snap(page, "channels-weixin-account");
  await account.getByRole("button", { name: "返回" }).click();
  await expect(connected.getByRole("button", { name: /^微信/ })).toContainText("已连接", { timeout: 30_000 });
  await channels.getByRole("button", { name: "关闭" }).click();

  // The places in the session list: the channel's mark, the place's name, channel and kind; the approval waits.
  const list = await sessionList(page);
  const front = list.getByRole("listitem").filter({ hasText: "前端组" });
  const mark = front.locator(".slogo .ch-mark");
  await expect(mark).toHaveAttribute("data-kind", "telegram", { timeout: 60_000 });
  // Telegram's app icon, drawn: the picture loaded, at the list's size.
  expect(await mark.evaluate((m: HTMLImageElement) => [m.complete && m.naturalWidth > 0, m.getBoundingClientRect().width])).toEqual([true, 16]);
  // The hover card says where the place is.
  await front.hover();
  const hover = page.getByTestId("session-hover-card");
  await expect(hover).toContainText(/Telegram · 群 · (her-server|owner-mac|linux-her)/);
  await expect(hover.locator(".shover-logo .ch-mark")).toHaveAttribute("data-kind", "telegram");
  await snap(page, "channels-session-hover");
  await expect(front.locator(".dot-u")).toHaveCount(0);
  await expect(list.getByRole("group", { name: "需要处理" }).getByRole("listitem").filter({ hasText: "发版群" }).locator(".dot-w")).toBeVisible({ timeout: 60_000 });
  await front.hover();
  await front.getByRole("button", { name: "更多操作" }).click();
  const menu = page.getByRole("menu");
  await expect(menu.getByRole("menuitem", { name: "删除" })).toBeVisible();
  await expect(menu.getByRole("menuitem", { name: "重命名" })).toHaveCount(0);
  await menu.getByRole("menuitem", { name: "删除" }).click();
  await expect(sheet).toContainText("清空「前端组」的对话？");
  await sheet.getByRole("button", { name: "取消" }).click();
  await snap(page, "channels-session-list");

  // The group's conversation: who asked, the talk before it folded away, and where the owner's words go.
  await front.click();
  const log = page.getByRole("log", { name: "对话" });
  const asker = log.getByTestId("her-asker").first();
  await expect(asker).toContainText("小周", { timeout: 60_000 });
  await expect(asker).toContainText("Telegram群「前端组」");
  // The owner's side shows the words alone: no header, no background tags (the mock model's echo of the prompt is
  // Her's side, not checked here).
  const asked = log.locator(".um").filter({ has: page.getByTestId("her-asker") }).first();
  await expect(asked).toContainText("这周什么时候发版？");
  await expect(asked).not.toContainText("消息号");
  await expect(asked).not.toContainText("<background>");
  // Its time and buttons sit beside the bubble, not beside the wider line of who asked, and level with the bubble's foot.
  await asked.hover();
  const said = (await asked.locator(".bub").boundingBox())!;
  const acts = (await asked.locator(".msg-in").boundingBox())!;
  expect(said.x - (acts.x + acts.width)).toBeGreaterThanOrEqual(4);
  expect(said.x - (acts.x + acts.width)).toBeLessThan(10);
  expect(Math.abs(acts.y + acts.height - (said.y + said.height))).toBeLessThan(1);
  await snap(page, "channels-message-actions");
  const earlier = asked.locator(".um-bg");
  await expect(earlier).not.toHaveAttribute("open");
  await earlier.locator("summary").click();
  await expect(earlier).toContainText("王磊：周五之前别合并大改动");
  await expect(page.locator(".her .cmp-ph")).toHaveText("发到「前端组」");
  await snap(page, "channels-group-conversation");

  // Someone's direct chat goes to that person.
  await list.getByRole("listitem").filter({ hasText: "小周" }).click();
  await expect(page.locator(".her .cmp-ph")).toHaveText("发给 小周", { timeout: 60_000 });

  // The owner approves the group's request in the app.
  await list.getByRole("listitem").filter({ hasText: "发版群" }).click();
  const approval = page.getByRole("region", { name: "等你批准" });
  await expect(approval).toBeVisible({ timeout: 60_000 });
  await snap(page, "channels-approval");
  await approval.getByRole("button", { name: /^允许/ }).click();
  await expect(list.getByRole("group", { name: "需要处理" }).getByRole("listitem").filter({ hasText: "发版群" })).toHaveCount(0, { timeout: 60_000 });
  await app.close();
});
