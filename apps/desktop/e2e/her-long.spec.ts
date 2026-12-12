import { expect, test } from "@playwright/test";
import { fixture, launch, snap } from "./app";

// A long conversation with Her, read from its end to its first message (docs/desktop-performance.md §7). Run by
// TestDesktopHerLong, which needs her built: Her on this Mac has had 240 messages in English, short and long, a
// paragraph or many, with headings, lists, code and tables. The app opens on the last page of them; the owner
// scrolls up on the trackpad, the pointer over the messages (code blocks too), and the earlier pages come in and
// their rows are drawn as they come into sight. What is on screen moves exactly as far as each stroke,
// never jumps and is never blank, until the first message.

/** How far one stroke on the trackpad scrolls: in small steps, a frame apart, as a trackpad sends them. */
const STROKE = 480;
const STEPS = 12;
type Lab = { blank: number; frames: number; wheeled: number; settled: number };

test("Her: the turn rail, a tick a message of the owner's; hovered, what was asked and answered; clicked, that message in view", async () => {
  test.setTimeout(240_000);
  const { app, page } = await launch(fixture.socket, { systemLanguages: ["en"] });
  await page.locator(".side-nav").getByRole("button", { name: /^Her/ }).click();
  const log = page.getByRole("log", { name: "Conversation" });
  await expect(log).toContainText("Reply 240:", { timeout: 120_000 });
  const rail = page.getByTestId("turn-rail");
  const ticks = rail.locator(".trail-tick");
  await expect(rail).toHaveClass(/\bon\b/);
  // The messages read so far, a turn each: the last of them Msg 240.
  const count = await ticks.count();
  expect(count).toBeGreaterThanOrEqual(6);
  await expect(ticks.nth(count - 1)).toHaveClass(/\bin\b/);
  const card = page.getByTestId("turn-card");
  const hover = async (i: number) => {
    const b = (await ticks.nth(i).boundingBox())!;
    await page.mouse.move(b.x + 4, b.y + 1);
    return b;
  };
  await hover(count - 1);
  await expect(card).toHaveClass(/\bon\b/);
  await expect(card.locator(".trail-q")).toContainText("Msg 240:");
  await expect(card.locator(".trail-a")).toContainText("Reply 240:");
  // One a few turns up: its message, and clicked, the message in view under Her's head; the view stays there.
  const n = 240 - 4;
  const at = await hover(count - 5);
  await expect(card.locator(".trail-q")).toContainText(`Msg ${n}:`);
  await snap(page, "her-long-rail-card");
  await page.mouse.click(at.x + 4, at.y + 1);
  const msg = log.locator(".vrow", { hasText: `Msg ${n}:` }).first();
  await expect(msg).toBeVisible();
  const scroller = page.locator(".her .cscroll");
  await expect
    .poll(async () => {
      const [r, s] = [(await msg.boundingBox())!, (await scroller.boundingBox())!];
      return r.y >= s.y + 50 && r.y < s.y + s.height / 2;
    })
    .toBe(true);
  await page.waitForTimeout(1500);
  const below = () => scroller.evaluate((el) => el.scrollHeight - el.scrollTop - el.clientHeight);
  expect(await below()).toBeGreaterThan(240);
  await expect(ticks.nth(count - 5)).toHaveClass(/\bin\b/);
  await expect(ticks.nth(count - 1)).not.toHaveClass(/\bin\b/);
  // A wheel over the rail scrolls the conversation.
  const top = await scroller.evaluate((el) => el.scrollTop);
  await page.mouse.wheel(0, 400);
  await expect.poll(() => scroller.evaluate((el) => el.scrollTop)).toBeGreaterThan(top + 200);
  await snap(page, "her-long-rail");
  await app.close();
});

test("Her: a long conversation, scrolled up to its first message, moves only as far as it is scrolled", async () => {
  test.setTimeout(600_000);
  const { app, page } = await launch(fixture.socket, { systemLanguages: ["en"] });
  await page.locator(".side-nav").getByRole("button", { name: /^Her/ }).click();
  const log = page.getByRole("log", { name: "Conversation" });
  await expect(log).toContainText("Reply 240:", { timeout: 120_000 });
  // The last reply can render before the composer reports its height. Wait for
  // the initial bottom padding and follow-to-end scroll before measuring input.
  await page.waitForFunction(() => {
    const scroller = document.querySelector<HTMLElement>(".her .cscroll");
    const body = scroller?.querySelector<HTMLElement>(".dbody");
    const composer = document.querySelector<HTMLElement>(".her .cmp-col");
    return scroller && body && composer &&
      parseFloat(body.style.paddingBottom) === composer.offsetHeight + 40 &&
      Math.abs(scroller.scrollHeight - scroller.clientHeight - scroller.scrollTop) <= 1;
  });
  await snap(page, "her-long-end");

  // Every frame, whether any message is in sight: rows not drawn are a space, which must never fill the view.
  await page.evaluate(() => {
    const scroller = document.querySelector<HTMLElement>(".cscroll")!;
    const lab = ((window as unknown as { lab: Lab }).lab = { blank: 0, frames: 0, wheeled: 0, settled: 0 });
    scroller.addEventListener("wheel", (e) => { lab.wheeled -= e.deltaY; }, { passive: true });
    scroller.addEventListener("scrollend", () => { lab.settled = lab.wheeled; });
    const tick = () => {
      const top = scroller.getBoundingClientRect().top;
      const bottom = top + scroller.clientHeight;
      const seen = [...scroller.querySelectorAll(".vrow")].some((row) => {
        const r = row.getBoundingClientRect();
        return r.bottom > top && r.top < bottom;
      });
      lab.frames++;
      if (!seen) lab.blank++;
      requestAnimationFrame(tick);
    };
    requestAnimationFrame(tick);
  });

  // The pointer in the middle of the conversation, where code blocks pass under it.
  const box = (await page.locator(".cscroll").boundingBox())!;
  await page.mouse.move(box.x + box.width / 2, box.y + box.height / 2);
  /** The first row in sight and where it is, and how far the conversation is scrolled. */
  const sight = (key?: string) =>
    page.evaluate((key) => {
      const scroller = document.querySelector<HTMLElement>(".cscroll")!;
      const top = scroller.getBoundingClientRect().top;
      const row = key
        ? scroller.querySelector<HTMLElement>(`.vrow[data-step-key="${CSS.escape(key)}"]`)
        : [...scroller.querySelectorAll<HTMLElement>(".vrow")].find((r) => r.getBoundingClientRect().bottom > top + 40);
      return { key: row?.dataset.stepKey, y: row ? row.getBoundingClientRect().top - top : null, scrolled: scroller.scrollTop, earlier: !!scroller.querySelector(".tdiv.earlier") };
    }, key);

  const jumps: string[] = [];
  let steps = 0;
  for (;;) {
    const before = await sight();
    if (before.scrolled === 0 && !before.earlier) break;
    expect(steps++, "the first message is reached").toBeLessThan(600);
    for (let i = 0; i < STEPS; i++) {
      await page.mouse.wheel(0, -STROKE / STEPS);
      await page.waitForTimeout(16);
    }
    // mouse.wheel returns before Chromium finishes scrolling. A fixed delay can measure the last
    // wheel in the next stroke on a busy runner; wait for its input and scrollend before sampling.
    await page.waitForFunction((distance) => {
      const lab = (window as unknown as { lab: Lab }).lab;
      const scroller = document.querySelector<HTMLElement>(".cscroll")!;
      return lab.wheeled === distance && (lab.settled === distance || scroller.scrollTop === 0);
    }, steps * STROKE, { timeout: 5000 });
    await page.waitForTimeout(100);
    const after = await sight(before.key);
    // Scrolled a whole stroke up: the row in sight came down as far, whatever was read or drawn meanwhile.
    if (before.scrolled > STROKE + 1 && (after.y === null || Math.abs(after.y - before.y! - STROKE) > 2))
      jumps.push(`step ${steps}: ${before.key} moved ${after.y === null ? "off the page" : Math.round(after.y - before.y!)}px`);
  }
  await expect(log.locator(".vrow").first()).toContainText("Msg 1:");
  await snap(page, "her-long-start");
  const { blank, frames } = await page.evaluate(() => (window as unknown as { lab: Lab }).lab);
  expect(jumps, "every stroke moves the conversation as far").toEqual([]);
  expect(frames).toBeGreaterThan(steps);
  expect(blank, "no frame without a message in sight").toBe(0);
  await app.close();
});
