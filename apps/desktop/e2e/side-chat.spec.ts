import { expect, test, type ElectronApplication, type Locator, type Page } from "@playwright/test";
import { answerMenu, cli, fixture, launch, sessionList, snap } from "./app";

// A session's side chat (docs/side-chat.md), as the owner uses it on the Mac, against the real hermeshd and the scripted
// agent: asked while the session is at work, opened again from every entry, an answer taken back, the whole of it made a
// session, and cleared. The scripted agent runs each line it is sent, and echo-prompt answers with what it was sent.

const said = "只重试网络错误和 5xx，4xx 直接返回。";

async function start(title: string): Promise<string> {
  const s = JSON.parse(await cli("session", "start", "--project", "side-mac/old", "--agent", "gemini", "--title", title, "--prompt", `say ${said}`, "--wait", "-o", "json"));
  expect(s.session.status).toBe("idle");
  return s.session.session_id;
}

async function open(page: Page, title: string) {
  await (await sessionList(page)).getByText(title, { exact: true }).click();
  await expect(page.getByTestId("thread-title")).toHaveText(title);
}

/** What the panel's ＋ offers, picking nothing. */
async function offered(app: ElectronApplication, page: Page): Promise<string[]> {
  await app.evaluate(({ ipcMain }) => {
    ipcMain.removeHandler("popup-menu");
    ipcMain.handle("popup-menu", (_e, items: { label: string }[]) => {
      (globalThis as { __menu?: string[] }).__menu = items.map((x) => x.label);
      return null;
    });
  });
  await page.getByTestId("side-panel-new").click();
  return app.evaluate(() => (globalThis as { __menu?: string[] }).__menu ?? []);
}

async function send(box: Locator, text: string) {
  await box.fill(text);
  await box.press("Enter");
}

async function selectWords(el: Locator, words: string) {
  await el.evaluate((root, w) => {
    const walk = document.createTreeWalker(root, NodeFilter.SHOW_TEXT);
    for (let n = walk.nextNode(); n; n = walk.nextNode()) {
      const i = (n as Text).data.indexOf(w);
      if (i < 0) continue;
      const r = document.createRange();
      r.setStart(n, i);
      r.setEnd(n, i + w.length);
      getSelection()!.removeAllRanges();
      getSelection()!.addRange(r);
      return;
    }
    throw new Error(`no “${w}”`);
  }, words);
}

test("questions beside a session at work: /btw, the selection, ⌘;, ＋; an answer taken back; reopened, unread, a restart", async () => {
  test.setTimeout(240_000);
  const title = "上传失败重试";
  await start(title);
  const profile = test.info().outputPath("profile");
  let { app, page } = await launch(fixture.socket, { profile });
  try {
    await open(page, title);
    const main = page.locator(".scol");
    const box = page.getByTestId("thread-composer-input");
    const side = page.getByTestId("side-chat");
    const sideBox = page.getByTestId("side-composer-input");
    const tab = page.locator('.sfp-tab[data-kind="side"]');

    // Opened with nothing asked, it is a blank page; no side chat is made, so ＋ has no count.
    await page.keyboard.press("ControlOrMeta+;");
    await expect(page.getByTestId("side-blank")).toContainText("随便问，不打断主对话");
    await expect(sideBox).toBeFocused();
    await snap(page, "side-blank");
    await expect.poll(() => offered(app, page)).toEqual(["改动", "项目文件"]);
    await page.keyboard.press("ControlOrMeta+;");
    await expect(side).toBeHidden();
    await expect(box).toBeFocused();

    // The session is at work; /btw goes to the side chat at once, not into its queue.
    await send(box, "tool-sleep 45s");
    await expect(main.getByTestId("thread-working")).toBeVisible();
    await box.fill("/bt");
    await expect(page.locator(".th-slash")).toContainText("/btw");
    await box.fill("/btw echo-prompt");
    await expect(page.getByTestId("composer-note")).toHaveText("发到旁聊");
    await snap(page, "side-btw");
    await box.press("Enter");
    const told = side.locator(".am pre, .am").first();
    await expect(told).toContainText("[Doing now]: sleep 45s", { timeout: 30_000 });
    // It is told only what it doesn't know: the turn before is in the conversation it came from.
    await expect(told).not.toContainText(said);
    await expect(box).toHaveText("");
    await expect(side.locator(".um .bub")).toHaveText("echo-prompt");
    await expect(main.locator(".um")).toHaveCount(2);
    await expect(main.getByTestId("queued-runs-strip")).toBeHidden();
    await expect(main.getByTestId("thread-working")).toBeVisible();

    // Words of the main conversation asked about.
    const reply = main.locator(".am").filter({ hasText: said }).first();
    await selectWords(reply, "4xx 直接返回");
    await page.getByTestId("quote-side").click();
    await expect(sideBox).toBeFocused();
    await expect(side.getByTestId("her-reply-bar")).toContainText("主对话里的这段");
    await snap(page, "side-quote");
    await send(sideBox, "say 4xx 说明请求本身有错，再发多少次都一样。");
    const answer = side.locator(".am").filter({ hasText: "再发多少次都一样" });
    await expect(answer).toBeVisible({ timeout: 30_000 });
    await expect(side.locator(".um").nth(1).getByTestId("message-quote")).toContainText("主对话里的这段“4xx 直接返回”");
    await snap(page, "side-answers");

    // Taken back: a quote in the main box, which the owner adds to and sends.
    await answer.getByTestId("side-bring").click();
    await expect(box).toBeFocused();
    await expect(main.getByTestId("her-reply-bar")).toContainText("来自旁聊");
    await expect(main.getByTestId("her-reply-bar")).toContainText("再发多少次都一样");
    await snap(page, "side-brought");
    await page.getByTestId("composer-stop-btn").click();
    await expect(main.getByTestId("thread-working")).toBeHidden({ timeout: 30_000 });
    await send(box, "echo-prompt");
    await expect(main.locator(".am").last()).toContainText("an answer I got in a side chat", { timeout: 30_000 });
    const quote = main.locator(".um").last().getByTestId("message-quote");
    await expect(quote).toContainText("旁聊");

    // Its tab closed, every entry has the same side chat again; one that is open is not offered.
    await tab.getByRole("button").click();
    await expect(tab).toBeHidden();
    await quote.click();
    await expect(answer).toBeVisible();
    await tab.getByRole("button").click();
    await page.getByTestId("toolbar-panel-btn").click();
    await expect.poll(() => offered(app, page)).toContain("旁聊（2 个问题）");
    await answerMenu(app, "side");
    await page.getByTestId("side-panel-new").click();
    await expect(answer).toBeVisible();
    await expect.poll(async () => (await offered(app, page)).some((x) => x.startsWith("旁聊"))).toBe(false);
    await answerMenu(app, "changes");
    if (!(await page.locator('.sfp-tab[data-kind="changes"]').isVisible())) await page.getByTestId("side-panel-new").click();
    await answerMenu(app, "files");
    if (await page.getByTestId("side-panel-new").isVisible()) await page.getByTestId("side-panel-new").click();
    await expect(page.locator(".sfp-tab")).toHaveCount(3);
    await expect(page.getByTestId("side-panel-new")).toBeHidden();

    // An answer that comes while another tab is in front, or the panel is away, is unread until it is seen.
    await tab.click();
    await send(sideBox, "sleep 2s\nsay 答完了");
    await page.locator('.sfp-tab[data-kind="files"]').click();
    await expect(page.getByTestId("side-unread")).toBeVisible({ timeout: 30_000 });
    await page.getByTestId("side-panel").getByTestId("toolbar-panel-btn").click();
    await expect(page.getByTestId("panel-side-unread")).toBeVisible();
    await snap(page, "side-unread");
    await page.getByTestId("toolbar-panel-btn").click();
    await expect(side.locator(".am").filter({ hasText: "答完了" })).toBeVisible();
    await page.mouse.move(400, 400);
    await page.mouse.move(420, 420);
    await page.keyboard.press("ControlOrMeta+;");
    await expect(side).toBeHidden();
    await expect(page.getByTestId("panel-side-unread")).toBeHidden();

    // The app started again: the side chat is as it was.
    await app.close();
    ({ app, page } = await launch(fixture.socket, { profile }));
    await open(page, title);
    await page.keyboard.press("ControlOrMeta+;");
    await expect(page.getByTestId("side-chat").locator(".um")).toHaveCount(3);
    // In no list, and in no search.
    const listed = JSON.parse(await cli("session", "list", "-o", "json"));
    expect(listed.sessions.filter((s: { title: string }) => s.title === title)).toHaveLength(1);
    expect(JSON.stringify(listed)).not.toContain('"side"');
  } finally {
    await app.close();
  }
});

test("a side chat only reads; enlarged it says the session waits; it becomes a session; it is cleared", async () => {
  test.setTimeout(240_000);
  const title = "旁聊只看不改";
  await start(title);
  const { app, page } = await launch(fixture.socket, { dark: true });
  try {
    await open(page, title);
    const side = page.getByTestId("side-chat");
    const box = page.getByTestId("thread-composer-input");
    await send(box, "/btw");
    const sideBox = page.getByTestId("side-composer-input");
    await expect(sideBox).toBeFocused();

    // A command that writes is refused, with no card; one that reads runs.
    await send(sideBox, "shell touch made-by-side-chat");
    await expect(side.locator(".tl, .am, .fail").first()).toBeVisible({ timeout: 30_000 });
    await expect(side.getByTestId("side-stop")).toBeHidden({ timeout: 30_000 });
    await expect(page.getByTestId("request-card")).toBeHidden();
    await send(sideBox, "shell ls");
    const ls = side.getByRole("button", { name: /^已运行\s*ls/ });
    await expect(ls).toBeVisible({ timeout: 30_000 });
    await ls.click();
    await expect(ls.locator("..").locator(".out")).toContainText("simulated");
    await snap(page, "side-dark");

    // The main conversation waits for an approval behind the enlarged panel.
    await page.getByRole("button", { name: "放大" }).click();
    await expect(page.getByTestId("side-main-waits")).toBeHidden();
    await cli("session", "send", (JSON.parse(await cli("session", "list", "-o", "json")).sessions as { title: string; session_id: string }[]).find((s) => s.title === title)!.session_id, "--message", "ask 继续吗？");
    await expect(page.getByTestId("side-main-waits")).toBeVisible({ timeout: 30_000 });
    await snap(page, "side-max-waits");
    await page.getByTestId("side-main-waits").click();
    await expect(page.locator(".scol")).toBeVisible();
    await expect(side).toBeVisible();

    // Made a session of its own: open, titled by its first question, and an ordinary one.
    await page.getByTestId("side-more").click();
    await snap(page, "side-menu");
    await page.getByRole("menuitem", { name: "转成独立会话" }).click();
    await expect(page.getByTestId("thread-title")).toContainText("shell touch", { timeout: 30_000 });
    await expect(page.locator(".scol .um")).toHaveCount(2);
    await expect(side).toBeHidden();
    await snap(page, "side-promoted");

    // Cleared, once confirmed: blank again, and nothing left to open.
    await open(page, title);
    if (!(await side.isVisible())) await page.keyboard.press("ControlOrMeta+;");
    await expect(side.locator(".um")).toHaveCount(2);
    await page.getByTestId("side-more").click();
    await page.getByRole("menuitem", { name: "清空旁聊" }).click();
    const sheet = page.getByRole("dialog");
    await expect(sheet).toContainText("清空这段旁聊？");
    await snap(page, "side-clear");
    await sheet.getByRole("button", { name: "清空旁聊" }).click();
    await expect(page.getByTestId("side-blank")).toContainText("随便问");
    await expect(page.getByTestId("side-more")).toBeDisabled();
    // Asked again, it starts anew.
    await page.getByTestId("side-blank").getByRole("button").first().click();
    await expect(side.locator(".um")).toHaveCount(1);
    // Cleared on another device while it is open here: blank, and asked again it starts anew.
    await expect(side.getByTestId("side-stop")).toBeHidden({ timeout: 30_000 });
    const other = await launch(fixture.socket, {});
    try {
      await open(other.page, title);
      await other.page.keyboard.press("ControlOrMeta+;");
      await expect(other.page.getByTestId("side-chat").locator(".um")).toHaveCount(1);
      await other.page.getByTestId("side-more").click();
      await other.page.getByRole("menuitem", { name: "清空旁聊" }).click();
      await other.page.getByRole("dialog").getByRole("button", { name: "清空旁聊" }).click();
      await expect(other.page.getByTestId("side-blank")).toBeVisible();
    } finally {
      await other.app.close();
    }
    await expect(page.getByTestId("side-blank")).toBeVisible();
    await send(sideBox, "say 又开一段");
    await expect(side.locator(".am").filter({ hasText: "又开一段" })).toBeVisible({ timeout: 30_000 });
  } finally {
    await app.close();
  }
});

test("on another machine; not beside an agent that has none; and on one from before side chats, which says it needs an update", async () => {
  test.setTimeout(180_000);
  const { app, page } = await launch(fixture.socket, {});
  try {
    await open(page, "另一台电脑上的会话");
    const box = page.getByTestId("thread-composer-input");
    await send(box, "/side say 从这边问的");
    await expect(page.getByTestId("side-chat").locator(".am").filter({ hasText: "从这边问的" })).toBeVisible({ timeout: 60_000 });
    // An agent that has none (an ACP one here) is not offered one.
    await open(page, "崩溃");
    // (The key may come before its agent is read: whatever opened goes.)
    await page.keyboard.press("ControlOrMeta+;");
    await expect(page.getByTestId("side-panel")).toBeHidden();
    await box.fill("/bt");
    await page.waitForTimeout(500);
    await expect(page.locator(".th-slash")).toBeHidden();
    await box.fill("");
    await snap(page, "side-none");
    await page.getByTestId("toolbar-panel-btn").click();
    expect((await offered(app, page)).join()).not.toContain("旁聊");
    await open(page, "旧电脑上的会话");
    await page.keyboard.press("ControlOrMeta+;");
    await expect(page.getByText("old-mac 上的 Hermesh 需要更新，更新后就能用旁聊")).toBeVisible();
    await expect(page.getByTestId("side-chat")).toBeHidden();
  } finally {
    await app.close();
  }
});
