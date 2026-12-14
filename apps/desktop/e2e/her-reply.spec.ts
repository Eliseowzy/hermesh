import { expect, test, type Locator } from "@playwright/test";
import { fixture, launch, snap } from "./app";

// Replying to a message of Her's conversation, or to a part of one (docs/her-reply.md), as the owner does it,
// against her itself with her-mock as its model. Run by TestDesktopHerReply, which needs her built. One story: Her
// is turned on here and says two things; the owner replies to one from its buttons, to words selected in it, and
// to a message of their own. her-mock sends back the prompt it got, so what Her was told shows in her answer.

test("Her: a reply from a message's buttons, from words selected in it, and what it quotes brought into view", async () => {
  test.setTimeout(300_000);
  const { app, page } = await launch(fixture.socket, {});
  const log = page.getByRole("log", { name: "对话" });
  const composer = page.getByRole("textbox", { name: "消息" });
  const send = async (text: string) => {
    await composer.fill(text);
    await composer.press("Enter");
  };
  await page.locator(".side-nav").getByRole("button", { name: /^Her/ }).click();
  const choices = page.getByRole("list", { name: "选择 Her 在哪里运行" });
  await choices.getByRole("listitem").filter({ hasText: "这台 Mac" }).getByRole("button", { name: "开启 Her" }).click({ timeout: 60_000 });
  await expect(page.getByText(/^你好，我是 .+，在 .+ 上为你做事/)).toBeVisible({ timeout: 120_000 });
  await send("[[mock:send:酒店有两家：园区旁的，西湖边的。]] hi");
  await expect(log).toContainText("酒店有两家：园区旁的，西湖边的。", { timeout: 60_000 });
  await send("[[mock:send:周五的票已经锁好。]] hi");
  await expect(log).toContainText("周五的票已经锁好。", { timeout: 60_000 });

  // From a message's buttons: what the next message replies to shows above the composer's text, and goes with Esc.
  const hers = log.locator(".bm").filter({ hasText: "酒店有两家" }).first();
  const bar = page.getByTestId("her-reply-bar");
  // Copied, the check comes in where the copy icon was.
  await hers.hover();
  await hers.getByRole("button", { name: "拷贝" }).click();
  const tick = hers.getByRole("button", { name: "拷贝" }).locator("svg.tick-in");
  await expect(tick).toBeVisible();
  expect(await tick.evaluate((el) => getComputedStyle(el).animationName)).toBe("popin");
  await expect(tick).toHaveCount(0);
  await hers.hover();
  await hers.getByRole("button", { name: "回复" }).click();
  await expect(bar).toContainText("回复 Her");
  await expect(bar).toContainText("酒店有两家：园区旁的，西湖边的。");
  await expect(composer).toBeFocused();
  await snap(page, "her-reply-bar");
  await composer.press("Escape");
  await expect(bar).toBeHidden();
  // Sent, the message shows it at the top of its bubble, its own words under it, and Her is told of it after the
  // owner's words.
  await hers.hover();
  await hers.getByRole("button", { name: "回复" }).click();
  await send("[[mock:send]] 哪家近");
  await expect(bar).toBeHidden();
  const replied = log.locator(".um").filter({ hasText: "哪家近" });
  await expect(replied.getByTestId("her-quote")).toContainText("酒店有两家：园区旁的，西湖边的。");
  await expect(replied.locator(".bub-t")).toHaveText("[[mock:send]] 哪家近");
  // Message bubbles show the text cursor on selectable text, while buttons inside them keep the arrow.
  expect(await hers.locator(".bbub").evaluate((el) => getComputedStyle(el).cursor)).toBe("text");
  // (The sent message's bubble may still be drawn again as it is confirmed: asked of the one shown.)
  await expect(replied.locator(".bub-t")).toHaveCSS("cursor", "text");
  await expect(replied.getByTestId("her-quote")).toHaveCSS("cursor", "default");
  // Inside the owner's indigo bubble, the quote card uses a translucent light plate and crisp white ink.
  await expect(replied.getByTestId("her-quote")).toHaveCSS("background-color", "rgba(255, 255, 255, 0.16)");
  await expect(replied.getByTestId("her-quote").locator(".rq-t b")).toHaveCSS("color", "rgb(255, 255, 255)");
  await expect(replied.getByTestId("her-quote").locator(".rq-t span")).toHaveCSS("color", "rgba(255, 255, 255, 0.84)");
  const heard = log.locator(".bm").filter({ hasText: "哪家近" });
  await expect(heard).toContainText("Replying to this earlier message of yours, quoted in full:", { timeout: 60_000 });
  await expect(heard.locator("blockquote")).toHaveText("酒店有两家：园区旁的，西湖边的。");

  // From words selected in one message: Reply shows over them, and the message quotes that part.
  const dragOnce = async (from: Locator, chars: [number, number], to?: Locator) => {
    // In the middle of the page, as the owner would have it before selecting, and still.
    await from.evaluate((el) => el.scrollIntoView({ block: "center" }));
    let was = "";
    await expect.poll(async () => {
      const now = JSON.stringify(await from.boundingBox());
      const still = now === was;
      was = now;
      return still;
    }, { intervals: [150] }).toBe(true);
    const at = await from.evaluate((el, [a, b]) => {
      const text = document.createTreeWalker(el, NodeFilter.SHOW_TEXT).nextNode()!;
      const range = document.createRange();
      range.setStart(text, a);
      range.setEnd(text, b);
      const box = range.getBoundingClientRect();
      return { x: box.left + 1, y: box.top + box.height / 2, end: box.right, words: range.toString() };
    }, chars);
    const end = to ? await to.boundingBox().then((b) => ({ x: b!.x + b!.width / 2, y: b!.y + b!.height / 2 })) : { x: at.end, y: at.y };
    await page.mouse.move(at.x, at.y);
    await page.mouse.down();
    await page.mouse.move(end.x, end.y, { steps: 6 });
    await page.mouse.up();
    return at.words;
  };
  // Words of one message: dragged again if the conversation moved under the mouse (a reply arriving scrolls it).
  const drag = async (from: Locator, chars: [number, number], to?: Locator) => {
    for (let i = 0; i < 3; i++) {
      const words = await dragOnce(from, chars, to);
      if (to || (await page.evaluate(() => getSelection()?.toString().trim() ?? "")) === words.trim()) return;
      await page.mouse.click(5, 300);
    }
    throw new Error("the words could not be selected");
  };
  const pill = page.getByTestId("her-reply-pill");
  await drag(hers.locator(".bbub"), [11, 15]);
  await expect(pill).toBeVisible();
  await snap(page, "her-reply-selected");
  // Reply and 标记 over the words (docs/message-select-reply.md): Reply here.
  await expect(pill.getByTestId("quote-mark")).toBeVisible();
  await pill.getByTestId("quote-reply").click();
  await expect(pill).toBeHidden();
  await expect(bar).toContainText("西湖边的");
  await expect(bar).not.toContainText("园区");
  await send("[[mock:send]] 这家多少钱");
  const part = log.locator(".um").filter({ hasText: "这家多少钱" });
  await expect(part.getByTestId("her-quote")).toContainText("西湖边的");
  const heardPart = log.locator(".bm").filter({ hasText: "这家多少钱" });
  await expect(heardPart).toContainText("quoted in part:", { timeout: 60_000 });
  await expect(heardPart.locator("blockquote")).toHaveText("西湖边的");
  await snap(page, "her-reply");
  // Its quote brings the message replied to into view, the words it quotes washed a moment where they are
  // (docs/message-select-reply.md §4); a whole message would be marked as a whole.
  await part.getByTestId("her-quote").click();
  await expect(hers).toBeInViewport();
  await expect.poll(() => page.evaluate(() => CSS.highlights.get("hm-flash")?.size ?? 0)).toBe(1);
  // Words selected across two messages are no one message's: no Reply.
  await drag(hers.locator(".bbub"), [0, 2], log.locator(".bm").filter({ hasText: "周五的票已经锁好。" }).first().locator(".bbub"));
  await expect(pill).toBeHidden();
  await page.mouse.click(5, 300);

  // A message of the owner's own is quoted the same way, and Her is told whose it was.
  await replied.hover();
  await replied.getByRole("button", { name: "回复" }).click();
  await expect(bar).toContainText("引用自己的消息");
  await bar.getByRole("button", { name: "取消回复" }).click();
  await expect(bar).toBeHidden();
  await replied.hover();
  await replied.getByRole("button", { name: "回复" }).click();
  await send("[[mock:send]] 我是说打车");
  const own = log.locator(".um").filter({ hasText: "我是说打车" });
  await expect(own.getByTestId("her-quote")).toContainText("哪家近");
  await expect(log.locator(".bm").filter({ hasText: "我是说打车" })).toContainText("Replying to this earlier message of mine, quoted in full:", { timeout: 60_000 });

  // 标记 (docs/message-select-reply.md): words marked with a line, kept above the composer, the words underlined where
  // they are; another reply joins the list; sent, Her is told each, in order, the line after its words.
  await drag(hers.locator(".bbub"), [11, 15]);
  await pill.getByTestId("quote-mark").click();
  const card = page.getByTestId("mark-card");
  await expect(card).toContainText("西湖边的");
  // On the page's ground, not see-through over the conversation (it is put outside the Her entry).
  await expect(card).not.toHaveCSS("background-color", "rgba(0, 0, 0, 0)");
  await card.getByTestId("mark-note").fill("离晚餐的地方远吗");
  await card.getByTestId("mark-note").press("Enter");
  await expect(card).toBeHidden();
  const tray = page.getByTestId("quote-tray");
  await expect(tray).toContainText("1 处标记");
  await expect.poll(() => page.evaluate(() => CSS.highlights.get("hm-mark")?.size ?? 0)).toBe(1);
  await drag(hers.locator(".bbub"), [6, 9]);
  await pill.getByTestId("quote-reply").click();
  await expect(tray).toContainText("2 处标记");
  await snap(page, "her-marks");
  await send("[[mock:send]] 两处");
  const marked = log.locator(".um").filter({ hasText: "两处" });
  await expect(marked.getByTestId("her-quote")).toHaveCount(2);
  await expect(marked.getByTestId("her-quote").first()).toContainText("离晚餐的地方远吗");
  const heardMarks = log.locator(".bm").filter({ hasText: "两处" });
  await expect(heardMarks).toContainText("A note on this earlier message of yours, quoted in part:", { timeout: 60_000 });
  await expect(heardMarks).toContainText("My note: 离晚餐的地方远吗");
  await expect.poll(() => page.evaluate(() => CSS.highlights.get("hm-mark")?.size ?? 0)).toBe(0);

  // A message's time and buttons show on hover beside its bubble, outside it and level with its foot: right of Her's,
  // left of the owner's, however wide the bubble is (they never fall back over its words).
  const long = "第一天去园区开会，第二天去西湖边走走，".repeat(12);
  await send(`[[mock:send:${long}]] hi`);
  const longHers = log.locator(".bm").filter({ hasText: long }).last();
  await expect(longHers).toBeVisible({ timeout: 60_000 });
  // Her's turn over, so nothing more arrives to take the conversation back to its end.
  await expect(log.locator(".wb-sweep")).toHaveCount(0, { timeout: 60_000 });
  // Measured in one frame: the conversation may still move under the pointer. They hold their room hidden too.
  const beside = async (message: Locator, side: "right" | "left") => {
    await message.locator(side === "right" ? ".bbub" : ".bub").evaluate((el) => el.scrollIntoView({ block: "center" }));
    // Shown on hover (pointed at again if the conversation moved away under it).
    await expect.poll(async () => {
      await message.hover();
      return message.locator(".msg-act").evaluate((el) => getComputedStyle(el).opacity);
    }, { intervals: [300] }).toBe("1");
    const at = await message.evaluate((el, side) => {
      const bubble = el.querySelector(side === "right" ? ".bbub" : ".bub")!.getBoundingClientRect();
      const acts = el.querySelector(".msg-in")!.getBoundingClientRect();
      const view = el.closest(".cscroll")!.getBoundingClientRect();
      const dock = parseFloat(getComputedStyle(el.closest(".dbody")!).getPropertyValue("--dock")) || 0;
      // Level with the bubble's foot; with the foot under the composer, at the view's foot above it.
      const foot = Math.max(bubble.top + acts.height, Math.min(bubble.bottom, view.bottom - dock - 10));
      return { gap: side === "right" ? acts.left - bubble.right : bubble.left - acts.right, off: Math.abs(acts.bottom - foot) };
    }, side);
    expect(at.gap).toBeGreaterThanOrEqual(4);
    expect(at.gap).toBeLessThan(10);
    expect(at.off).toBeLessThan(1);
  };
  await beside(longHers, "right");
  await beside(log.locator(".um").filter({ hasText: long }).last(), "left");
  await snap(page, "her-message-actions");
  await app.close();
});
