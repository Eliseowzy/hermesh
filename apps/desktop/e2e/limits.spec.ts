import { expect, test } from "@playwright/test";
import { cli, launch, openUsageLimits, snap } from "./app";

// 额度, in 用量与额度 of the account menu: what each coding agent last said of its account's rate limits. The fixture's
// limits-mac ran a session in which its agent (the fake, as gemini) said five hours 86% used and a week 52%, on Pro;
// agy-mac's Antigravity (as the official agy CLI) was asked its quota, two groups of models, none low; Codex has not
// said any yet.
test("额度 shows what each agent last said, the least left first; the account menu names the agent that runs low", async () => {
  const { app, page } = await launch();
  try {
    // The overview has no views to switch and says nothing of a low window; the menu's item does, with what is left.
    await expect(page.getByRole("tab")).toHaveCount(0);
    await expect(page.getByRole("region", { name: "需要你处理" }).getByRole("listitem").filter({ hasText: "额度剩" })).toHaveCount(0);
    const item = page.getByRole("menuitem", { name: /^用量与额度/ });
    await page.locator(".side-foot").click();
    await expect(item).toHaveText("用量与额度Gemini 剩 14%");
    await snap(page, "account-menu-low");
    await page.keyboard.press("Escape");

    const sheet = await openUsageLimits(page);
    await expect(sheet).toHaveAccessibleName("用量与额度");
    await expect(sheet.getByRole("tab", { name: "额度" })).toHaveAttribute("aria-selected", "true");
    const limits = page.getByRole("region", { name: "额度" });
    const cards = limits.getByRole("group").filter({ has: page.locator(".lim-id") });
    await expect(cards.first()).toHaveAttribute("aria-label", "Gemini CLI");
    const gemini = cards.first();
    await expect(gemini.locator(".lim-tx")).toContainText(/limits-mac 上报 · (刚刚|\d+ 分钟前)/);
    // Its plan, though a window runs low: that is said by the window, as it may be one of several.
    await expect(gemini.locator(".lim-badge")).toHaveText("Pro");
    const five = gemini.getByRole("group", { name: "5 小时窗口" });
    const week = gemini.getByRole("group", { name: "每周窗口" });
    await expect(five.locator(".lim-left")).toHaveText("14%剩余");
    await expect(five).toHaveClass(/\bwarn\b/);
    expect(await five.locator(".lim-left b").evaluate((el) => getComputedStyle(el).color)).not.toBe(await week.locator(".lim-left b").evaluate((el) => getComputedStyle(el).color));
    await expect(five.locator(".lim-reset")).toHaveText(/^(周. )?\d\d:\d\d 重置 · 还有 (5 小时|4 小时 \d+ 分)$/);
    await expect(week.locator(".lim-left")).toHaveText("48%剩余");
    await expect(week).not.toHaveClass(/\bwarn\b/);
    await expect(week.locator(".lim-reset")).toHaveText(/^周.+ \d\d:\d\d 重置$/);
    // The allowance's ticks light what is left; the time's line, what is left of the window (all of it, just started).
    expect(await five.locator(".lim-ticks u").evaluate((el) => el.getBoundingClientRect().width / el.parentElement!.getBoundingClientRect().width)).toBeCloseTo(0.14, 2);
    expect(await week.locator(".lim-time u").evaluate((el) => el.getBoundingClientRect().width / el.parentElement!.getBoundingClientRect().width)).toBeGreaterThan(0.98);
    // Antigravity counts groups of models apart: each group's name over its windows, in the order agy gave them.
    const agy = limits.getByRole("group", { name: "Antigravity", exact: true });
    await expect(agy.locator(".lim-tx")).toContainText(/agy-mac 上报 · (刚刚|\d+ 分钟前)/);
    await expect(agy.locator(".lim-gname")).toHaveText(["Gemini Models", "Claude and GPT models"]);
    const gem = agy.getByRole("group", { name: "Gemini Models" });
    await expect(gem.getByRole("group", { name: "5 小时窗口" }).locator(".lim-left")).toHaveText("97%剩余");
    await expect(gem.getByRole("group", { name: "每周窗口" }).locator(".lim-left")).toHaveText("83%剩余");
    const third = agy.getByRole("group", { name: "Claude and GPT models" });
    // Not started (reset_time omitted): all of it left, and it counts from its first use.
    await expect(third.getByRole("group", { name: "5 小时窗口" }).locator(".lim-left")).toHaveText("100%剩余");
    await expect(third.getByRole("group", { name: "5 小时窗口" }).locator(".lim-reset")).toHaveText("使用后开始计时");
    await expect(third.getByRole("group", { name: "每周窗口" }).locator(".lim-left")).toHaveText("35%剩余");
    await expect(agy.locator(".lim-badge")).toHaveCount(0); // agy says no plan
    // An agent that reports its limits and has not yet: it says so.
    await expect(limits.getByRole("group", { name: "Codex" })).toContainText("还没有读到，用订阅账号登录后显示");
    await expect(limits).toContainText("Claude Code、Codex 和 Antigravity 查询");
    await expect(limits).toContainText("Hermesh 只转述，不读取账号");
    await snap(page, "overview-limits");

    // The agent says them again, lower: the page has it as the machine tells it, and so has the menu.
    await cli("session", "start", "--project", "limits-mac/quota", "-o", "json", "--agent", "gemini", "--title", "再用掉一些", "--prompt", "limits 300:93,10080:55,plan=pro\nsay 好了", "--wait");
    await expect(five.locator(".lim-left")).toHaveText("7%剩余", { timeout: 30_000 });
    await expect(week.locator(".lim-left")).toHaveText("45%剩余");
    await page.keyboard.press("Escape");
    await expect(sheet).toHaveCount(0);
    await page.locator(".side-foot").click();
    await expect(item).toHaveText("用量与额度Gemini 剩 7%");
    await item.click();

    // In a narrow window the windows go under the name, and nothing runs off the side.
    await app.evaluate(({ BrowserWindow }) => BrowserWindow.getAllWindows()[0].setContentSize(640, 900));
    await expect.poll(async () => (await gemini.locator(".lim-ws").boundingBox())!.y - (await gemini.locator(".lim-id").boundingBox())!.y).toBeGreaterThan(40);
    expect(await sheet.locator(".ul-b").evaluate((el) => el.scrollWidth - el.clientWidth)).toBeLessThanOrEqual(1);
    await snap(page, "overview-limits-narrow");
    // A click outside closes it, as the button does.
    await page.mouse.click(5, 450);
    await expect(sheet).toHaveCount(0);
    await app.evaluate(({ BrowserWindow }) => BrowserWindow.getAllWindows()[0].setContentSize(1240, 800)); // the sidebar again
    await openUsageLimits(page);
    await sheet.getByRole("button", { name: "关闭" }).click();
    await expect(sheet).toHaveCount(0);
  } finally {
    await app.close();
  }
});
