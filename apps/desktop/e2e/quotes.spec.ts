import { expect, test, type Locator, type Page } from "@playwright/test";
import { cli, fixture, launch, sessionList, snap } from "./app";

// Words of a coding session's messages replied to or marked with a line, and sent with the next message
// (docs/message-select-reply.md), as the owner does it on the Mac: selected with the mouse, Reply or 标记 over them, the
// marks gathered above the box, then sent. Against the real hermeshd and the scripted agent, whose echo-prompt answers
// with the message exactly as it got it, so what the agent was told shows in its answer.

const title = "引用和标记";
const said = "两种改法：去掉固定高度，用 ScrollView 包住表单。也可以保留现在的布局，把按钮放进 safeAreaInset。";

/** Drags the mouse over `words` where they are in `el`, as the owner selects them. */
async function drag(page: Page, el: Locator, words: string) {
  // In the middle of the page, clear of its title bar, as the owner would have them before selecting.
  await el.evaluate((root, w) => {
    const walk = document.createTreeWalker(root, NodeFilter.SHOW_TEXT);
    for (let n = walk.nextNode(); n; n = walk.nextNode()) if ((n as Text).data.includes(w)) return n.parentElement?.scrollIntoView({ block: "center" });
  }, words);
  // Where the words are once the page has stopped moving (a quote's click scrolls it smoothly).
  let was = "";
  await expect.poll(async () => {
    const now = JSON.stringify(await el.boundingBox());
    const still = now === was;
    was = now;
    return still;
  }, { intervals: [150] }).toBe(true);
  const at = await el.evaluate((root, w) => {
    const walk = document.createTreeWalker(root, NodeFilter.SHOW_TEXT);
    for (let n = walk.nextNode(); n; n = walk.nextNode()) {
      const i = (n as Text).data.indexOf(w);
      if (i < 0) continue;
      const range = document.createRange();
      range.setStart(n, i);
      range.setEnd(n, i + w.length);
      // From where its first line starts to where its last line ends: the words may wrap.
      const rects = [...range.getClientRects()].filter((r) => r.width > 0);
      const first = rects[0]!, last = rects[rects.length - 1]!;
      return { x: first.left + 1, y: first.top + first.height / 2, end: last.right - 1, endY: last.top + last.height / 2 };
    }
    return null;
  }, words);
  if (!at) throw new Error(`no “${words}” in the message`);
  await page.mouse.move(at.x, at.y);
  await page.mouse.down();
  await page.mouse.move(at.end, at.endY, { steps: 8 });
  await page.mouse.up();
  await expect.poll(() => page.evaluate(() => getSelection()?.toString() ?? "")).toBe(words);
}

test("a coding session: words selected in a reply are marked with a line and replied to, and the agent is told", async () => {
  test.setTimeout(240_000);
  const started = JSON.parse(await cli("session", "start", "--project", "demo", "--agent", "gemini", "--title", title, "--prompt", `say ${said}`, "--wait", "-o", "json"));
  expect(started.session.status).toBe("idle");
  const { app, page } = await launch(fixture.socket, {});
  try {
    await (await sessionList(page)).getByText(title, { exact: true }).click();
    await expect(page.getByRole("heading", { name: title })).toBeVisible();
    const reply = page.locator(".am").filter({ hasText: said }).first();
    await expect(reply).toBeVisible();
    const pill = page.getByTestId("quote-pill");

    // 标记: the card under the words, a line written, Return keeps it; the words show marked, the box gathers it.
    await drag(page, reply, "用 ScrollView 包住表单");
    await expect(pill).toBeVisible();
    await expect(pill.getByTestId("quote-reply")).toHaveText("回复");
    await snap(page, "quotes-pill");
    await pill.getByTestId("quote-mark").click();
    const card = page.getByTestId("mark-card");
    await expect(card).toContainText("用 ScrollView 包住表单");
    // On the page's ground, not see-through over the conversation.
    await expect(card).not.toHaveCSS("background-color", "rgba(0, 0, 0, 0)");
    await expect(pill).toBeHidden();
    const note = card.getByTestId("mark-note");
    await expect(note).toBeFocused();
    await note.fill("横屏时这样够吗？");
    await snap(page, "quotes-mark-card");
    await note.press("Enter");
    await expect(card).toBeHidden();
    const tray = page.getByTestId("quote-tray");
    await expect(tray).toContainText("1 处标记");
    await expect(tray).toContainText("横屏时这样够吗？");
    await expect.poll(() => page.evaluate(() => CSS.highlights.get("hm-mark")?.size ?? 0)).toBe(1);

    // Reply to other words: the second in the list, which opens to show both, each with what was written.
    await drag(page, reply, "把按钮放进 safeAreaInset");
    await pill.getByTestId("quote-reply").click();
    await expect(tray).toContainText("2 处标记");
    await expect(page.getByTestId("thread-composer-input")).toBeFocused();
    await tray.click();
    const items = page.getByTestId("quote-tray-item");
    await expect(items).toHaveCount(2);
    await expect(items.nth(0)).toContainText("横屏时这样够吗？");
    await expect(items.nth(1)).toContainText("把按钮放进 safeAreaInset");
    await expect(items.nth(1)).toContainText("加一句");
    await snap(page, "quotes-tray");

    // Sent: the agent reads the owner's words, then the quotes numbered in the order added, the mark with its line.
    const box = page.getByTestId("thread-composer-input");
    await box.fill("echo-prompt");
    await box.press("Enter");
    await expect(page.getByTestId("quote-tray-list")).toBeHidden();
    await expect.poll(() => page.evaluate(() => CSS.highlights.get("hm-mark")?.size ?? 0)).toBe(0);
    const told = page.locator(".am").filter({ hasText: "[My notes on earlier messages:]" }).locator("pre");
    await expect(told).toHaveText(
      [
        "echo-prompt",
        "",
        "[My notes on earlier messages:]",
        "",
        "1. On this part of your earlier message:",
        "> 用 ScrollView 包住表单",
        "My note: 横屏时这样够吗？",
        "",
        "2. On this part of your earlier message:",
        "> 把按钮放进 safeAreaInset",
      ].join("\n"),
      { timeout: 60_000, useInnerText: true },
    );

    // The owner's bubble quotes both at its top; a click brings the quoted words into view, washed a moment.
    const sent = page.locator(".um").filter({ hasText: "echo-prompt" });
    const quotes = sent.getByTestId("message-quote");
    await expect(quotes).toHaveCount(2);
    await expect(quotes.nth(0)).toContainText("横屏时这样够吗？");
    await snap(page, "quotes-sent");
    await quotes.nth(0).click();
    await expect.poll(() => page.evaluate(() => CSS.highlights.get("hm-flash")?.size ?? 0)).toBe(1);

    // Marks alone are a message: Send with no words of the owner's own.
    await drag(page, reply, "保留现在的布局");
    await pill.getByTestId("quote-mark").click();
    await page.getByTestId("mark-note").press("Enter");
    await expect(tray).toContainText("1 处标记");
    await page.getByTestId("thread-composer-input").press("Enter");
    await expect(page.locator(".um").getByTestId("message-quote")).toHaveCount(3);
  } finally {
    await app.close();
  }
});

test("a session on a machine from before quotes: Reply and 标记 say it needs an update", async () => {
  const { app, page } = await launch(fixture.socket, {});
  try {
    await (await sessionList(page)).getByText("旧电脑上的会话", { exact: true }).click();
    const reply = page.locator(".am").filter({ hasText: "这台电脑上的 Hermesh 还是旧版本。" }).first();
    await expect(reply).toBeVisible({ timeout: 60_000 });
    const pill = page.getByTestId("quote-pill");
    for (const button of ["quote-mark", "quote-reply"]) {
      await drag(page, reply, "还是旧版本");
      await expect(pill).toBeVisible();
      await expect(pill).not.toHaveCSS("background-color", "rgba(0, 0, 0, 0)");
      await pill.getByTestId(button).click();
      await expect(page.getByText("old-mac 上的 Hermesh 需要更新，更新后就能回复和标记").first()).toBeVisible();
      await expect(page.getByTestId("mark-card")).toBeHidden();
      await expect(page.getByTestId("quote-tray")).toBeHidden();
      await expect(page.getByTestId("her-reply-bar")).toBeHidden();
    }
  } finally {
    await app.close();
  }
});
