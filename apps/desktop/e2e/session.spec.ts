import { expect, test, type Locator, type Page } from "@playwright/test";
import { cli, dragFiles, fixture, launch, onMac, onWindows, paste, pickFrom, snap, thisComputer, sessionList, expectWords } from "./app";

// The session page: the conversation, the changes, the info panel, and the
// control area where the owner answers the agent or stops it.

async function open(page: Page, title: string) {
  await (await sessionList(page)).getByText(title, { exact: true }).click();
  await expect(page.getByRole("heading", { name: title })).toBeVisible();
}

/** The session's title line: its name and where it runs, no status (that is in the list and the bottom bar). */
function titleLine(page: Page, title: string) {
  return page.getByRole("heading", { name: title }).locator("..");
}
/** What the title line says besides the name: where the fixture's sessions run. */
const where = "owner-mac · demo";

async function status(title: string): Promise<string> {
  return JSON.parse(await cli("session", "get", fixture.sessions[title], "-o", "json")).session.status;
}

for (const language of ["zh-Hans", "en"]) {
  test(`a missing worktree base shows the project, ref and recovery advice (${language})`, async () => {
    const title = `缺少基准引用-${language}`;
    const started = JSON.parse(await cli("session", "start", "--project", "demo", "--agent", "gemini", "--title", title, "--base", "ios-v0.12.2", "--prompt", "say original task", "-o", "json"));
    const id = started.session.session_id;
    await expect.poll(async () => JSON.parse(await cli("session", "get", id, "-o", "json")).session.status).toBe("crashed");
    const { app, page } = await launch(fixture.socket, { systemLanguages: [language] });
    try {
      await (await sessionList(page)).getByText(title, { exact: true }).click();
      const failure = page.getByRole("alert");
      await expect(failure).toContainText(language === "en" ? "The worktree’s base ref was not found" : "无法创建工作目录：找不到基准引用");
      await expect(failure).toContainText('project "demo"');
      await expect(failure).toContainText('base ref "ios-v0.12.2"');
      await expect(failure).toContainText(language === "en" ? "is on the project’s remote" : "项目的远端仓库里有这个分支或 tag");
      await expect(failure).toContainText(language === "en" ? "in this task to retry the original request" : "再在这个任务里发一条消息，重试原来的请求");
      await expect(failure).not.toContainText(language === "en" ? "Hermesh Settings" : "Hermesh 设置");
      await expect(failure).not.toContainText("git branch");
    } finally {
      await app.close();
    }
  });
}

test("a finished session shows both turns, what the agent did, and that it is done", async () => {
  const { app, page } = await launch();
  await open(page, "写 hello");
  const log = page.getByRole("log", { name: "对话" });
  // A time line before the first turn only (the second came right after), and no names on the messages.
  await expect(log.locator(".tdiv")).toHaveCount(1);
  await expect(log.locator(".tdiv")).toHaveText(/^今天 \d\d:\d\d$/);
  await expect(log).not.toContainText("Gemini CLI");
  await expect(log).toContainText("先写文件");
  // bot sent the work in, not the owner: its prompts are quiet bubbles with bot's face on the corner, no name over
  // them; who sent it shows on hover, before when.
  const prompts = log.locator(".um");
  await expect(prompts.first()).toHaveClass(/\bfrom\b/);
  await expect(prompts.first().getByTestId("prompt-sender")).toHaveAttribute("aria-label", "bot 派的活");
  const accent = await page.evaluate(() => {
    const probe = document.body.appendChild(document.createElement("div"));
    probe.style.background = "var(--accent)";
    const c = getComputedStyle(probe).backgroundColor;
    probe.remove();
    return c;
  });
  expect(await prompts.first().locator(".bub").evaluate((el) => getComputedStyle(el).backgroundColor)).not.toBe(accent);
  await expect(prompts.first().locator(".msg-act")).toHaveCSS("opacity", "0");
  await prompts.first().hover();
  await expect(prompts.first().locator(".msg-act")).toBeVisible();
  await expect(prompts.first().locator(".msg-act")).toContainText(/^bot 派的活 ·/);
  // Where it runs, in the bar beside its title, as a v2 session's.
  await expect(page.getByTestId("session-where")).toHaveText(/ · demo$/);
  // The edit and the command right after it are one step; opened, each in Chinese, without the agent's tool name.
  const step = log.getByRole("button", { name: "编辑了 1 个文件、运行了 1 条命令" });
  await expect(step).toHaveAttribute("aria-expanded", "false");
  // A step is a grey line a size below the agent's words: no icon, only the caret after it.
  await expect(step.locator("svg")).toHaveCount(1);
  await expect(step.locator("svg")).toHaveClass(/chev/);
  const size = (l: typeof step) => l.evaluate((el) => parseFloat(getComputedStyle(el).fontSize));
  expect(await size(step)).toBeLessThan(await size(log.locator(".am").first()));
  // The text keeps to a column of at most 730, so lines stay short enough to read.
  expect(await log.evaluate((el) => el.getBoundingClientRect().width)).toBeLessThanOrEqual(730);
  await step.click();
  await expect(log.getByRole("button", { name: /^已编辑\s*hello\.txt/ }).first()).toBeVisible();
  await expect(log.getByRole("button", { name: /^已运行\s*echo ran > ran\.txt/ })).toBeVisible();
  // A command reads as code, in the mono face and in colour; what other tools acted on stays plain.
  const command = log.getByRole("button", { name: /^已运行\s*echo ran > ran\.txt/ }).locator("code.cmd");
  await expect(command.locator(".hl")).toBeVisible();
  expect(await command.evaluate((el) => getComputedStyle(el).fontFamily)).toMatch(/SF Mono/);
  await expect(log.getByRole("button", { name: /^已编辑\s*hello\.txt/ }).first().locator("code")).toHaveCount(0);
  await expect(log).not.toContainText("Write hello.txt");
  await expect(log).toContainText("改好了");
  // A turn that went well ends without a line of its own.
  await expect(log).not.toContainText("轮完成");
  // Nor does the session: the box under it shows it goes on.
  await expect(page.getByText("这一轮做完了", { exact: false })).toHaveCount(0);
  await expect(page.getByRole("region", { name: "这一轮" })).toHaveCount(0);
  await snap(page, "session-chat");

  // A tool's input and output open under it, without any synthetic "completed" placeholder when stdout is empty.
  const shell = log.getByRole("button", { name: /^已运行.*echo ran/ });
  await shell.click();
  await expect(shell).toHaveAttribute("aria-expanded", "true");
  const shellOut = shell.locator("..").locator(".out");
  await expect(shellOut).toContainText("输入");
  await expect(shellOut).toContainText('"command": "echo ran > ran.txt"');
  await expect(shellOut).toContainText("输出");
  await expect(shellOut).toContainText("（无输出）");
  await expect(shellOut).not.toContainText("completed");

  const editStep = log.getByRole("button", { name: /^已编辑\s*hello\.txt/ }).first();
  await editStep.click();
  const editOut = editStep.locator("..").locator(".out");
  await expect(editOut).toContainText("输入");
  await expect(editOut).toContainText('"content": "hello"');
  await expect(editOut).toContainText("输出");
  await expect(editOut).toContainText("wrote hello.txt");

  // A turn that writes several times is one reply: only its last words keep room below for when and Copy.
  const early = log.locator(".am").filter({ hasText: "先写文件" });
  const reply = log.locator(".am").filter({ has: page.locator(".md", { hasText: /^好了$/ }) });
  await expect(early.locator(".msg-act")).toHaveCount(0);
  await expect(log.locator(".am .msg-act")).toHaveCount(2);
  await expect(early).toHaveCSS("margin-bottom", "0px");
  await expect(reply).toHaveCSS("margin-bottom", "21px");
  // Copy's row shows under a message on hover: under the bubble's right edge, under the reply's text on the left.
  for (const [msg, edge] of [[log.locator(".um").first(), "right"], [reply, "left"]] as const) {
    const copy = msg.getByRole("button", { name: "拷贝" });
    await page.mouse.move(0, 0);
    await expect(copy.locator("..")).toHaveCSS("opacity", "0");
    // Hover again if it goes, as it has on a busy Windows runner.
    await expect(async () => {
      await msg.hover();
      await expect(copy.locator("..")).toHaveCSS("opacity", "1", { timeout: 2_000 });
    }).toPass({ timeout: 15_000 });
    const m = (await msg.boundingBox())!;
    const c = (await copy.locator("..").boundingBox())!;
    expect(c.y).toBeGreaterThanOrEqual(m.y + m.height);
    expect(Math.abs(edge === "right" ? c.x + c.width - (m.x + m.width) : c.x - m.x)).toBeLessThan(8);
  }
  // Both say when they were sent there too, as time ago (the prompt, who sent it first): after Copy under the reply.
  const ago = "(刚刚|\\d+ 分钟前)";
  for (const [msg, said] of [[log.locator(".um").first(), new RegExp(`^bot 派的活 ·${ago}$`)], [reply, new RegExp(`^${ago}$`)]] as const) {
    await msg.hover();
    await expect(msg.locator(".msg-act")).toHaveText(said);
  }
  const copyBtn = reply.getByRole("button", { name: "拷贝" });
  const copyBox = (await copyBtn.boundingBox())!;
  expect((await reply.locator(".msg-time").boundingBox())!.x).toBeGreaterThan(copyBox.x);
  await reply.hover();
  await copyBtn.click();
  await expect.poll(() => page.evaluate(() => navigator.clipboard.readText())).toBe("先写文件\n\n好了");
  await app.close();
});

test("the page is the conversation alone: no tabs, and no line or link after a finished turn", async () => {
  const { app, page } = await launch();
  await open(page, "写 hello");
  await expect(page.getByRole("tab")).toHaveCount(0);
  const log = page.getByRole("log", { name: "对话" });
  await expect(log).toContainText("改好了");
  await expect(log).not.toContainText("轮完成");
  await expect(log.getByRole("button", { name: "查看改动" })).toHaveCount(0);
  await app.close();
});

test("the conversation column sits 20px inside the composer at every width, with at least 32px composer and 52px content gutters from the sidebar", async () => {
  await cli("session", "start", "--project", "demo", "--agent", "gemini", "--title", "对齐", "--prompt", "say 一句话\\n\\n```\\necho hi\\n```", "--wait");
  const { app, page } = await launch();
  await page.setViewportSize({ width: 1440, height: 800 });
  const log = page.getByRole("log", { name: "对话" });
  const box = async () => (await page.locator(".th-cmp").boundingBox())!;
  /** How far a thing starts from where the box starts (+20px), and ends from where the box ends (-20px). */
  const edges = async (l: Locator) => {
    const [b, c] = [(await l.boundingBox())!, await box()];
    return { left: b.x - c.x, right: b.x + b.width - (c.x + c.width) };
  };

  await open(page, "对齐");
  const reply = log.locator(".am");
  expect(Math.abs((await edges(reply.locator(".md p"))).left - 20)).toBeLessThan(0.5);
  expect(Math.abs((await edges(reply.locator(".cblock"))).left - 20)).toBeLessThan(0.5);
  expect(Math.abs((await edges(reply.locator(".cblock"))).right + 20)).toBeLessThan(0.5);
  expect(Math.abs((await edges(log.locator(".um .bub"))).right + 20)).toBeLessThan(0.5);
  // Copy, on hover under the reply: its glyph, not its plate, starts on the content column's left line.
  await reply.hover();
  expect(Math.abs((await edges(reply.locator(".msg-act").getByRole("button", { name: "拷贝" }).locator(".ic"))).left - 20)).toBeLessThan(1);

  // Across widths (wide centered, default 1240 docked, narrow 900 with sidebar, and with the side panel open):
  // the composer stays >= 32px from the sidebar, and the content column stays 20px further in (>= 52px).
  const sideRight = async () => {
    const s = await page.locator(".side").boundingBox();
    return s ? s.x + s.width : 0;
  };
  for (const width of [1440, 1240, 900]) {
    await page.setViewportSize({ width, height: 800 });
    await expect.poll(() => page.evaluate(() => innerWidth)).toBe(width);
    // Measured again until the layout has settled at the new width (it can take a few frames).
    await expect(async () => {
      const [sr, c, p, cb] = [await sideRight(), await box(), (await reply.locator(".md p").boundingBox())!, (await reply.locator(".cblock").boundingBox())!];
      if (width === 1440) {
        expect(c.x - sr).toBeGreaterThan(32);
      } else {
        expect(Math.abs(c.x - sr - 32)).toBeLessThan(1);
      }
      expect(Math.abs(p.x - sr - (c.x - sr + 20))).toBeLessThan(1);
      expect(p.x - sr).toBeGreaterThanOrEqual(51.5);
      expect(Math.abs((c.x + c.width) - (cb.x + cb.width) - 20)).toBeLessThan(1);
    }).toPass({ timeout: 5_000 });
  }
  await page.setViewportSize({ width: 1240, height: 800 });
  await expect.poll(() => page.evaluate(() => innerWidth)).toBe(1240);
  await page.getByTestId("toolbar-panel-btn").click();
  await expect(page.getByTestId("side-panel")).toBeVisible();
  await expect(async () => {
    const [sr, c, p, cb] = [await sideRight(), await box(), (await reply.locator(".md p").boundingBox())!, (await reply.locator(".cblock").boundingBox())!];
    expect(Math.abs(c.x - sr - 32)).toBeLessThan(1);
    expect(Math.abs(p.x - sr - 52)).toBeLessThan(1);
    expect(Math.abs((c.x + c.width) - (cb.x + cb.width) - 20)).toBeLessThan(1);
  }).toPass({ timeout: 5_000 });
  await page.getByTestId("toolbar-panel-btn").click();
  await page.setViewportSize({ width: 1440, height: 800 });
  await expect.poll(() => page.evaluate(() => innerWidth)).toBe(1440);

  await open(page, "写 hello");
  expect(Math.abs((await edges(log.getByRole("button", { name: "编辑了 1 个文件、运行了 1 条命令" }))).left - 20)).toBeLessThan(0.5);
  expect(Math.abs((await edges(log.getByRole("button", { name: /^已编辑/ }))).left - 20)).toBeLessThan(0.5);

  // A session at work: its line is one more row, as far under the step as steps are from each other.
  await open(page, "跑很久");
  const working = page.getByTestId("thread-working");
  expect(Math.abs((await edges(working.locator(":scope > *").first())).left - 20)).toBeLessThan(0.5);
  const step = (await log.getByRole("button", { name: /sleep 1800/ }).boundingBox())!;
  const mark = (await working.locator(":scope > *").first().boundingBox())!;
  const rowGap = await log.evaluate((el) => parseFloat(getComputedStyle(el).rowGap));
  expect(mark.y - (step.y + step.height)).toBeGreaterThanOrEqual(rowGap);
  expect(mark.y - (step.y + step.height)).toBeLessThan(rowGap + 6);
  await app.close();
});

// The title as macOS draws a window's: 14px medium, bright in the front
// window and grey while another window has the focus. (The test windows open
// behind and never take the focus, so the test tells the window it got it.)
test("the title is 14px medium, bright in front and grey while the window is behind", async () => {
  test.skip(onWindows, "windows-latest moves the focus between windows unreliably: the title greyed in 2 of 3 runs");
  const { app, page } = await launch();
  await open(page, "写 hello");
  const title = page.getByRole("heading", { name: "写 hello" });
  expect(await title.evaluate((e) => [getComputedStyle(e).fontSize, getComputedStyle(e).fontWeight])).toEqual(["14px", "500"]);
  const colour = () => title.evaluate((e) => getComputedStyle(e).color);
  const tell = (event: "focus" | "blur") =>
    app.evaluate(({ BrowserWindow }, event) => {
      const win = BrowserWindow.getAllWindows()[0];
      win.isFocused = () => event === "focus";
      win.emit(event);
    }, event);
  const behind = await colour();
  await tell("focus");
  await expect.poll(colour).not.toBe(behind);
  const front = await colour();
  const alpha = (c: string) => Number(c.match(/,\s*([\d.]+)\)$/)?.[1] ?? 1);
  expect(alpha(behind)).toBeLessThan(alpha(front));
  await tell("blur");
  await expect.poll(colour).toBe(behind);
  await app.close();
});

test("double-clicking the top session title edits it in place without shifting the bar, and syncs with the sidebar", async () => {
  const started = JSON.parse(await cli("session", "start", "--project", "demo", "--agent", "gemini", "--title", "顶部改名", "--prompt", "say 好", "--wait", "-o", "json"));
  const id = started.session.session_id as string;
  const { app, page } = await launch();
  try {
    // On New Session there is no session yet, so the heading stays part of the window's drag bar.
    await page.getByTestId("nav-new-thread").click();
    expect(await page.getByTestId("thread-title").evaluate((el) => getComputedStyle(el).getPropertyValue("-webkit-app-region"))).not.toBe("no-drag");
    await expect(page.getByTestId("session-agent-logo")).toHaveCount(0);

    const list = await sessionList(page);
    await open(page, "顶部改名");
    const logo = page.getByTestId("session-agent-logo");
    const heading = page.getByTestId("thread-title");
    const whereTag = page.getByTestId("session-where");
    await expect(logo).toBeVisible();
    await expect(logo).toHaveAttribute("title", "Gemini CLI");
    expect(await page.locator(".ctool").evaluate((el) => getComputedStyle(el).getPropertyValue("-webkit-app-region"))).toBe("drag");
    expect(await heading.evaluate((el) => getComputedStyle(el).getPropertyValue("-webkit-app-region"))).toBe("no-drag");

    const lBox = (await logo.boundingBox())!;
    const hBox = (await heading.boundingBox())!;
    const wBox = (await whereTag.boundingBox())!;
    expect(lBox.x + lBox.width).toBeLessThan(hBox.x);

    await heading.dblclick();
    const input = page.getByTestId("thread-title-input");
    await expect(input).toBeFocused();
    await expect(input).toHaveValue("顶部改名");
    expect(await input.evaluate((el: HTMLInputElement) => [el.selectionStart, el.selectionEnd])).toEqual([0, 4]);
    // Only the header turns into an input; the sidebar row stays calm.
    await expect(list.getByRole("textbox")).toHaveCount(0);

    const lBoxEditing = (await logo.boundingBox())!;
    const iBox = (await input.boundingBox())!;
    const wBoxEditing = (await whereTag.boundingBox())!;
    expect((await page.locator(".ctool").boundingBox())!.height).toBe(44);
    expect(Math.abs(lBoxEditing.x - lBox.x)).toBeLessThanOrEqual(1);
    expect(Math.abs(iBox.x + 6 - hBox.x)).toBeLessThanOrEqual(1);
    expect(Math.abs(wBoxEditing.x - wBox.x)).toBeLessThanOrEqual(2);
    await snap(page, "header-rename");
    await page.emulateMedia({ colorScheme: "dark" });
    await snap(page, "header-rename-dark");
    await page.emulateMedia({ colorScheme: "light" });

    // Typing a longer title grows the field smoothly and slides the environment label right.
    await input.fill("这是一个更长的会话标题用来验证自适应宽度");
    expect((await input.boundingBox())!.width).toBeGreaterThan(iBox.width + 80);
    expect((await whereTag.boundingBox())!.x).toBeGreaterThan(wBoxEditing.x + 80);

    // Esc cancels and restores the original title.
    await input.press("Escape");
    await expect(input).toHaveCount(0);
    await expect(heading).toHaveText("顶部改名");

    // IME composition Enter does not prematurely commit; plain Enter saves and updates both header and sidebar.
    await heading.dblclick();
    await expect(input).toBeFocused();
    await input.fill("回车保存的新标题");
    await input.evaluate((el) => {
      el.dispatchEvent(new KeyboardEvent("keydown", { key: "Enter", keyCode: 229, isComposing: true, bubbles: true, cancelable: true }));
    });
    await expect(input).toBeFocused();
    await input.press("Enter");
    await expect(input).toHaveCount(0);
    await expect(page.getByRole("heading", { name: "回车保存的新标题" })).toBeVisible();
    await expect(list.getByRole("listitem").filter({ hasText: "回车保存的新标题" })).toBeVisible();
    await expect.poll(async () => JSON.parse(await cli("session", "get", id, "-o", "json")).session.title).toBe("回车保存的新标题");

    // Clicking outside commits the edited title as well.
    await page.getByRole("heading", { name: "回车保存的新标题" }).dblclick();
    await expect(input).toBeFocused();
    await input.fill("失焦保存的标题");
    await page.getByRole("log", { name: "对话" }).click();
    await expect(page.getByRole("heading", { name: "失焦保存的标题" })).toBeVisible();
    await expect(list.getByRole("listitem").filter({ hasText: "失焦保存的标题" })).toBeVisible();
  } finally {
    await app.close();
  }
});

test("the session title bar floats over the conversation as liquid glass, resizing its lens filter and keeping controls clickable", async () => {
  const paragraphs = Array.from({ length: 18 }, (_, i) => `### 第 ${i + 1} 节：液态玻璃验证\n\n这里是一段包含 \`inline_code_${i}\` 与彩色块的内容，用来在标题栏下方滚动并折射显示。`).join("\n\n");
  await cli("session", "start", "--project", "demo", "--agent", "gemini", "--title", "液态玻璃标题栏", "--prompt", `say ${paragraphs}`, "--wait");
  const { app, page } = await launch();
  try {
    // Glass unless the system asks for less transparency (macOS's Reduce transparency): fixed here, whatever this machine's setting.
    const cdp = await page.context().newCDPSession(page);
    const transparency = (value: "reduce" | "no-preference") =>
      cdp.send("Emulation.setEmulatedMedia", { features: [{ name: "prefers-reduced-transparency", value }] });
    await transparency("no-preference");
    await page.setViewportSize({ width: 1280, height: 720 });
    await page.getByTestId("nav-new-thread").click();
    await expect(page.locator(".ctool.glassbar")).toHaveCount(0);

    await open(page, "液态玻璃标题栏");
    const bar = page.locator(".ctool.glassbar");
    await expect(bar).toBeVisible();
    const barBox = (await bar.boundingBox())!;
    expect(barBox.y).toBe(0);
    expect(barBox.height).toBe(44);
    // Opened at its end, the conversation lies under the bar once it has scrolled there: glass, not flat.
    await expect(bar).not.toHaveClass(/\bflat\b/);

    const filterInfo = await bar.evaluate((el) => {
      const bf = getComputedStyle(el).backdropFilter || el.style.backdropFilter;
      const filter = el.querySelector("svg.glass-defs filter");
      const mapHref = el.querySelector("svg.glass-defs feImage")?.getAttribute("href") ?? "";
      const scales = [...el.querySelectorAll("feDisplacementMap")].map((n) => Number(n.getAttribute("scale")));
      const bg = getComputedStyle(el).backgroundColor;
      return {
        position: getComputedStyle(el).position,
        bf,
        filterId: filter?.id ?? "",
        w: Number(filter?.getAttribute("width") ?? 0),
        h: Number(filter?.getAttribute("height") ?? 0),
        mapSvg: mapHref.startsWith("data:image/svg+xml;utf8,") ? decodeURIComponent(mapHref.slice("data:image/svg+xml;utf8,".length)) : "",
        scales,
        bg,
      };
    });
    expect(filterInfo.position).toBe("absolute");
    expect(filterInfo.filterId).toMatch(/^lg/);
    expect(filterInfo.bf).toContain(`#${filterInfo.filterId}`);
    expect(filterInfo.w).toBe(Math.round(barBox.width));
    expect(filterInfo.h).toBe(44);
    expect(filterInfo.mapSvg).toContain(`offset="${(44 - 14) / 44}" stop-color="rgb(128,128,128)"`);
    expect(filterInfo.mapSvg).toContain('offset="1" stop-color="rgb(128,128,0)"');
    expect(filterInfo.scales).toEqual([22, 25, 28]);
    expect(filterInfo.bg).toMatch(/^rgba\(/);
    // Asked for less transparency, the bar is solid.
    await transparency("reduce");
    expect(await bar.evaluate((el) => getComputedStyle(el).backdropFilter)).toBe("none");
    await transparency("no-preference");

    const scroller = page.locator(".spage .cscroll");
    expect((await scroller.boundingBox())!.y).toBe(0);
    const card = page.getByRole("complementary", { name: "任务信息" });
    await expect(card).toBeVisible();
    expect((await card.boundingBox())!.y).toBeGreaterThanOrEqual(44 + 20);

    // At the very top (only solid --win behind the 44px bar), backdrop-filter steps aside without removing glass-defs.
    await scroller.hover();
    await page.mouse.wheel(0, -2000);
    await expect(bar).toHaveClass(/\bflat\b/);
    expect(await bar.evaluate((el) => getComputedStyle(el).backdropFilter)).toBe("none");

    await scroller.evaluate((el) => {
      el.scrollTop = 180;
    });
    await expect(bar).not.toHaveClass(/\bflat\b/);
    expect(await bar.evaluate((el) => getComputedStyle(el).backdropFilter)).toContain(`#${filterInfo.filterId}`);
    await expect.poll(async () =>
      scroller.evaluate((el) => {
        const body = el.querySelector(".dbody")!.getBoundingClientRect();
        return body.top < 0 && body.bottom > 44;
      }),
    ).toBe(true);
    await snap(page, "session-liquid-glass-light");
    await page.emulateMedia({ colorScheme: "dark" });
    await snap(page, "session-liquid-glass-dark");
    await page.emulateMedia({ colorScheme: "light" });

    if (onMac) {
      await page.getByRole("button", { name: "隐藏边栏" }).click();
      await expect.poll(async () => bar.evaluate((el) => Number(el.querySelector("svg.glass-defs filter")?.getAttribute("width") ?? 0))).toBe(1280);
      await page.getByRole("button", { name: "显示边栏" }).click();
      await expect(page.getByRole("complementary", { name: "边栏" })).toBeVisible();
    }
  } finally {
    await app.close();
  }
});

test("the session card floats over the conversation with what a glance needs, and the toolbar hides it", async () => {
  const { app, page } = await launch();
  // The card docks only when there is room beside the conversation, regardless of the runner's display size.
  await page.setViewportSize({ width: 1440, height: 800 });
  await open(page, "写 hello");
  const card = page.getByRole("complementary", { name: "任务信息" });
  const toggle = page.getByRole("button", { name: "信息面板", exact: true });
  await expect(card).toBeVisible();
  await expect(toggle).toHaveAttribute("aria-pressed", "true");
  // Its environment, one row each, under a title: who started it, with what, on which machine, in which project, on which branch
  // (a worktree session's own). No state, turns or changes: the list and the conversation say those.
  await expect(card.getByRole("heading", { name: "环境" })).toBeVisible();
  const branch = `hermesh/${fixture.sessions["写 hello"]}`;
  await expect(card.getByRole("listitem")).toHaveText([/bot 发起$/, "Gemini CLI 执行", thisComputer, "demo", branch]);
  await expect(card).not.toContainText("已完成");
  await expect(card).not.toContainText("轮");
  await expect(card).not.toContainText("tokens");
  // Every row the same height, its icon the same size.
  const rows = card.getByRole("listitem");
  const heights = await rows.evaluateAll((els) => els.map((el) => el.getBoundingClientRect().height));
  expect(new Set(heights).size).toBe(1);
  const icons = await rows.evaluateAll((els) => els.map((el) => el.querySelector(".ic, svg, img, .av")!.getBoundingClientRect().width));
  expect(new Set(icons)).toEqual(new Set([16]));
  await expect(rows.nth(2).locator("[data-device-kind]")).toHaveAttribute("data-device-kind", /.+/);
  // Under it, the session's context: the model it runs on, and its reasoning effort, which the agent
  // doesn't tell, so it follows the agent's own. The same width and rows, 8 apart.
  const context = page.getByRole("complementary", { name: "上下文" });
  await expect(context.getByRole("heading", { name: "上下文" })).toBeVisible();
  await expect(context.getByRole("listitem")).toHaveText(["gemini-3-pro", "推理强度 跟随 Gemini CLI"]);
  const env = (await card.boundingBox())!;
  const below = (await context.boundingBox())!;
  expect([below.x, below.width]).toEqual([env.x, env.width]);
  expect(Math.round(below.y - (env.y + env.height))).toBe(8);
  const contextRows = await context.getByRole("listitem").evaluateAll((els) => els.map((el) => el.getBoundingClientRect().height));
  expect(new Set([...heights, ...contextRows]).size).toBe(1);
  // A long value is cut short; hovered, it shows whole (the project: its folder).
  await expect(card.getByRole("button", { name: branch })).toHaveAttribute("title", branch);
  await expect(card.getByRole("button", { name: "demo" })).toHaveAttribute("title", onWindows ? /^[A-Z]:\\.+/ : /^\/.+/);

  // The project and the branch open a menu of what to do with them; this Mac's project can open its folder too.
  await card.getByRole("button", { name: "demo" }).click();
  const menu = page.getByRole("menu", { name: "项目" });
  await expect(menu.getByRole("menuitem")).toHaveText(["拷贝项目路径", onWindows ? "在文件资源管理器中打开" : onMac ? "在访达中打开" : "在文件管理器中打开", "在终端中打开"]);
  // Right under the project, from its left edge, inside the window.
  await menu.evaluate((el) => Promise.all(el.getAnimations().map((x) => x.finished))); // it rises into place
  const anchor =(await card.getByRole("button", { name: "demo" }).boundingBox())!;
  const box = (await menu.boundingBox())!;
  expect(Math.abs(box.x - anchor.x)).toBeLessThan(2);
  expect(box.y - (anchor.y + anchor.height)).toBeGreaterThanOrEqual(0);
  expect(box.y - (anchor.y + anchor.height)).toBeLessThan(8);
  expect(box.x + box.width).toBeLessThanOrEqual(page.viewportSize()?.width ?? (await page.evaluate(() => innerWidth)));
  await menu.getByRole("menuitem", { name: "拷贝项目路径" }).click();
  await expect(menu).toHaveCount(0);
  await expect(page.getByRole("status")).toContainText("已拷贝");
  expect(await app.evaluate(({ clipboard }) => clipboard.readText())).toBe(await card.getByRole("button", { name: "demo" }).getAttribute("title"));
  await card.getByRole("button", { name: branch }).click();
  const branchMenu = page.getByRole("menu", { name: "分支" });
  await expect(branchMenu.getByRole("menuitem")).toHaveText(["拷贝分支名称"]);
  await page.keyboard.press("Escape");
  await expect(branchMenu).toHaveCount(0);
  await card.getByRole("button", { name: branch }).click();
  await page.getByRole("menuitem", { name: "拷贝分支名称" }).click();
  await expect.poll(() => app.evaluate(({ clipboard }) => clipboard.readText())).toBe(branch);
  // The machine's settings are a click away, on its own page.
  const [settings] = await Promise.all([app.waitForEvent("window"), card.getByRole("button", { name: "环境设置" }).click()]);
  await settings.waitForLoadState();
  expect(settings.url()).toMatch(/#settings\/env\/.+/);
  await settings.close();
  // It floats over the conversation, which keeps clear of it.
  const c = (await card.boundingBox())!;
  const log = (await page.getByRole("log", { name: "对话" }).boundingBox())!;
  expect(log.x + log.width).toBeLessThanOrEqual(c.x);
  await snap(page, "session-info");

  // The toggle is a toolbar button the size of the list's view options, highlighted only while the info shows.
  const left = (await page.getByRole("button", { name: "视图选项" }).boundingBox())!;
  const right = (await toggle.boundingBox())!;
  expect([right.width, right.height]).toEqual([left.width, left.height]);
  const fill = () => toggle.evaluate((el) => getComputedStyle(el).backgroundColor);
  expect(await fill()).not.toBe("rgba(0, 0, 0, 0)");
  await toggle.click();
  await expect(card).toHaveCount(0);
  await expect(context).toHaveCount(0);
  await expect(toggle).toHaveAttribute("aria-pressed", "false");
  await page.mouse.move(0, 0);
  await expect.poll(fill).toBe("rgba(0, 0, 0, 0)");
  await snap(page, "session-chat");
  // bot sent the work in: its messages are a quiet bubble with the reading surface's words (#202127 / #dededb) and a text cursor (the owner's soft cool-grey bubble is thread-v2.spec.ts's).
  const bubble = page.getByRole("log", { name: "对话" }).locator(".um .bub").first();
  const prose = page.getByRole("log", { name: "对话" }).locator(".am .md").first();
  const colors = () => bubble.evaluate((el) => [getComputedStyle(el).backgroundColor, getComputedStyle(el).color, getComputedStyle(el).cursor]);
  expect(await colors()).toEqual(["rgba(32, 33, 39, 0.07)", "rgb(32, 33, 39)", "text"]);
  expect(await prose.evaluate((el) => [getComputedStyle(el).color, getComputedStyle(el).cursor])).toEqual(["rgb(32, 33, 39)", "text"]);
  await page.emulateMedia({ colorScheme: "dark" });
  await expect.poll(colors).toEqual(["rgba(255, 255, 255, 0.075)", "rgb(222, 222, 219)", "text"]);
  await expect.poll(() => prose.evaluate((el) => getComputedStyle(el).color)).toBe("rgb(222, 222, 219)");
  await snap(page, "session-chat-dark");
  await page.emulateMedia({ colorScheme: "light" });
  await toggle.click();
  await expect(card).toBeVisible();
  await app.close();
});

test("failed sessions tell what went wrong and what to do; an archived one says it is read-only", async () => {
  const { app, page } = await launch();
  await open(page, "崩溃");
  await expect(titleLine(page, "崩溃")).toHaveText("崩溃" + where);
  // Said once, in a quiet card where the reply would be: what happened to the coding agent, who goes on, the agent's words folded under 详情, and 归档.
  const failed = page.getByRole("alert");
  await expect(failed).toContainText("Gemini CLI 意外退出了");
  await expect(failed).not.toContainText("已崩溃"); // the sidebar says so
  await expect(failed.locator(".qf-ic")).toHaveCSS("color", /^rgb\((215, 51, 63|222, 85, 85|255, 102, 112)\)$/); // red only in its mark
  await expect(failed.locator(".qf-title")).not.toHaveCSS("color", /^rgb\((215, 51, 63|222, 85, 85|255, 102, 112)\)$/);
  await expect(failed).toContainText("bot 再发消息就会从这里接着做，之前的改动都还在。");
  await expect(failed).not.toContainText("exit status");
  await failed.getByRole("button", { name: /详情/ }).click();
  await expect(failed).toContainText("agent process exited unexpectedly");
  await expect(failed.getByRole("button", { name: "归档" })).toBeVisible();
  await snap(page, "session-crashed");

  await open(page, "限流");
  await expect(titleLine(page, "限流")).toHaveText("限流" + where);
  const log = page.getByRole("log", { name: "对话" });
  await expect(log).not.toContainText("第 1 轮失败"); // not said twice
  await expect(page.getByRole("alert")).toContainText("Gemini CLI 触发了限流");
  await expect(log).not.toContainText("出错了"); // nor as a line above the card
  await expect(page.getByRole("alert")).toContainText("bot 再发消息就会从这里接着做");
  await snap(page, "session-failed");

  await page.getByRole("button", { name: "显示已归档" }).click();
  await open(page, "归档的");
  await expect(page.getByText("已归档：只读。代码都在分支上。")).toBeVisible();
  await expect(page.getByRole("button", { name: "取消归档" }).last()).toBeVisible();
  await snap(page, "session-archived");
  await app.close();
});

test("a question waits in the control area; the owner picks an option by key and answers", async () => {
  const { app, page } = await launch();
  await open(page, "选颜色");
  const ctl = page.getByTestId("pending-question-banner");
  await expect(ctl).toContainText("Gemini CLI 问你");
  await expect(ctl).toContainText("选哪个颜色");
  await expect(ctl).toContainText("还剩");
  await expect(ctl.getByTestId("question-step")).toHaveText("1 / 2");
  // A long header tag truncates inside the card without wrapping the agent label or pushing controls off-card.
  const overflow = await ctl.evaluate((el) => {
    const tag = el.querySelector<HTMLElement>(".qx-tag");
    const who = el.querySelector<HTMLElement>(".qx-who");
    const right = el.querySelector<HTMLElement>(".qx-r");
    if (!tag || !who || !right) return null;
    const orig = tag.textContent;
    tag.textContent = "我测量了两张截图的精确像素：输入框距侧栏 32px、内容区距侧栏 52px，这是一个非常非常长的头部标签用于验证不会溢出卡片或挤压右侧控件";
    const cardRect = el.getBoundingClientRect();
    const tagRect = tag.getBoundingClientRect();
    const whoRect = who.getBoundingClientRect();
    const rightRect = right.getBoundingClientRect();
    const style = getComputedStyle(tag);
    tag.textContent = orig;
    return {
      tagFits: tagRect.right <= cardRect.right + 1,
      rightFits: rightRect.right <= cardRect.right + 1,
      whoSingleLine: whoRect.height < 24,
      ellipsis: style.textOverflow === "ellipsis" && style.overflow === "hidden",
    };
  });
  expect(overflow).toEqual({ tagFits: true, rightFits: true, whoSingleLine: true, ellipsis: true });
  const answer = ctl.getByRole("button", { name: /^回答/ });
  await expect(answer).toBeDisabled();
  await snap(page, "session-question");

  await page.keyboard.press("1");
  await expect(ctl.getByRole("radio", { name: /红/ })).toHaveAttribute("aria-checked", "true");
  await expect(ctl.getByRole("radio", { name: /蓝/ })).toHaveAttribute("aria-checked", "false");
  await page.keyboard.press("2");
  await expect(ctl.getByRole("radio", { name: /蓝/ })).toHaveAttribute("aria-checked", "true");
  await page.keyboard.press("1");
  // The form's second field (free text) is optional and reachable via Right/Left without hijacking focus.
  await expect(answer).toBeEnabled();
  await page.keyboard.press("ArrowRight");
  await expect(ctl.getByTestId("question-step")).toHaveText("2 / 2");
  await expect(ctl).toContainText("可选");
  await page.keyboard.press("ArrowLeft");
  await expect(ctl.getByTestId("question-step")).toHaveText("1 / 2");
  await snap(page, "session-question-chosen");
  await page.keyboard.press("Enter");

  await expect(page.getByRole("status")).toContainText("已回答，Gemini CLI 继续工作");
  await expect(ctl.getByText("选哪个颜色")).toHaveCount(0);
  await expect.poll(() => status("选颜色")).not.toBe("waiting_input");
  const log = page.getByRole("log", { name: "对话" });
  const settled = log.getByTestId("settled-question");
  await expect(settled).toContainText("选哪个颜色");
  await expect(settled).toContainText("红");
  await expect(log).toContainText("answer: v-红");
  await app.close();
});

test("a multi-question decision presents one item at a time, auto-advances, and lets the owner revisit earlier answers", async () => {
  const title = "多选拍板";
  const started = JSON.parse(await cli("session", "start", "--project", "demo", "--agent", "gemini", "--title", title, "--prompt", "ask3", "-o", "json"));
  const id = started.session.session_id as string;
  await expect.poll(async () => JSON.parse(await cli("session", "get", id, "-o", "json")).session.status).toBe("waiting_input");

  const { app, page } = await launch();
  try {
    await open(page, title);
    const ctl = page.getByTestId("pending-question-banner");
    await expect(ctl.getByTestId("question-step")).toHaveText("1 / 3");
    await expect(ctl).toContainText("推进节奏选哪种？");
    await expect(ctl).not.toContainText("The agent has 3 questions.");
    await expect(ctl).not.toContainText("输出如何处理？");
    await expect(ctl.locator(".qx-rec").first()).toHaveText("推荐");

    // Pick item 1 -> auto-advances to 2 / 3.
    await page.keyboard.press("1");
    await expect(ctl.getByTestId("question-step")).toHaveText("2 / 3");
    await expect(ctl).toContainText("输出如何处理？");

    // Pick item 2 -> auto-advances to 3 / 3.
    await page.keyboard.press("2");
    await expect(ctl.getByTestId("question-step")).toHaveText("3 / 3");
    await expect(ctl).toContainText("终端程序怎么选？");

    // Pick item 3 -> stays on 3 / 3 with Answer enabled so the owner can review/revise.
    await page.keyboard.press("1");
    await expect(ctl.getByTestId("question-step")).toHaveText("3 / 3");
    const answer = ctl.getByRole("button", { name: /^回答/ });
    await expect(answer).toBeEnabled();

    // Step back to 2 / 3 to revise the choice, then press Enter to submit all 3 answers.
    await ctl.getByRole("button", { name: "上一个" }).click();
    await expect(ctl.getByTestId("question-step")).toHaveText("2 / 3");
    await ctl.getByRole("radio", { name: /自动喂给模型/ }).click();
    await page.keyboard.press("Enter");

    await expect.poll(async () => JSON.parse(await cli("session", "get", id, "-o", "json")).session.status).toBe("idle");
    const log = page.getByRole("log", { name: "对话" });
    const settled = log.getByTestId("settled-question");
    await expect(settled.locator(".tq-choice")).toHaveCount(3);
    await expect(settled.locator(".tq-rec")).toHaveText(["推荐", "推荐"]);
    const settledStyle = await settled.evaluate((el) => {
      const cs = getComputedStyle(el);
      const outer = el.getBoundingClientRect();
      const firstPill = el.querySelector(".tq-ans")!.getBoundingClientRect();
      return { bg: cs.backgroundColor, shadow: cs.boxShadow, outerWidth: outer.width, pillWidth: firstPill.width };
    });
    expect(settledStyle.bg).toBe("rgba(0, 0, 0, 0)");
    expect(settledStyle.shadow).toBe("none");
    expect(settledStyle.pillWidth).toBeLessThan(settledStyle.outerWidth);
    const alignment = await settled.locator(".tq-choice").evaluateAll((rows) =>
      rows.map((row) => {
        const val = row.querySelector(".tq-val")!.getBoundingClientRect();
        const rec = row.querySelector(".tq-rec")?.getBoundingClientRect() ?? null;
        return { valLeft: val.left, valRight: val.right, recLeft: rec?.left ?? null };
      }),
    );
    for (const row of alignment) {
      expect(Math.abs(row.valLeft - alignment[0]!.valLeft)).toBeLessThanOrEqual(1);
      if (row.recLeft !== null) expect(row.recLeft).toBeGreaterThanOrEqual(row.valRight);
    }
    await expect(settled).toContainText("一步到位");
    await expect(settled).not.toContainText("(Recommended)");
    await expect(settled).not.toContainText("（推荐）");
    await expect(log).toContainText("answers3: q0=(Recommended) 一步到位|q0_other=<nil>|q1=自动喂给模型|q2=auto");
  } finally {
    await app.close();
  }
});

/** The owner's own picture in the session's Lightbox: its name, the picture, Close and a menu to copy it; not Her's lightbox. */
async function expectOwnPicture(page: Page, name: string): Promise<Locator> {
  const lb = page.getByTestId("image-lightbox");
  await expect(lb).toBeVisible();
  await expect(lb).toHaveAttribute("data-source", "attachments");
  await expect(lb.getByTestId("lightbox-title")).toHaveText(name);
  await expectImageLoaded(lb.getByTestId("lightbox-image"));
  await expect(lb.getByTestId("lightbox-close")).toBeVisible();
  await expect(lb.getByTestId("lightbox-more")).toBeVisible();
  await expect(page.locator(".lightbox")).toHaveCount(0);
  return lb;
}

async function expectImageLoaded(img: Locator, timeout = 30_000): Promise<void> {
  await expect(img).toBeVisible({ timeout });
  await expect
    .poll(() => img.evaluate((el) => el instanceof HTMLImageElement && el.complete && el.naturalWidth > 0), { timeout })
    .toBe(true);
}

test("a screenshot pasted into the box is attached and goes with the message; cells copied from a spreadsheet paste as their words", async () => {
  const { app, page } = await launch();
  try {
    await page.getByTestId("nav-new-thread").click();
    await pickFrom(page.getByRole("button", { name: "项目" }), page.getByTestId("project-item-demo"));
    const input = page.getByTestId("thread-composer-input");
    await input.click();
    await pickFrom(page.getByRole("button", { name: "模型" }), page.getByTestId("picker-provider-scripted").getByTestId("picker-model-scripted-pro"));
    const tiles = page.getByTestId("thread-composer").locator(".cmp-att .tile");
    // A spreadsheet copies its cells' words and a picture of them: the words go in the box, nothing is attached.
    await input.focus();
    await paste(app, page, { text: "收入\t123\n成本\t45", picture: true });
    await expectWords(input, "收入\t123\n成本\t45");
    await expect(tiles).toHaveCount(0);
    // A screenshot: uploaded to the machine and attached, as a file from ＋ is; the words stay as they are.
    await input.fill("images");
    let uploaded = page.waitForResponse((r) => r.url().endsWith("/UploadBlob"));
    await paste(app, page, { picture: true });
    await (await uploaded).finished();
    await expect(tiles).toHaveCount(1);
    await expect(tiles.first()).toHaveAttribute("title", "image.png");
    await expectImageLoaded(tiles.first().locator("img"));
    await expectWords(input, "images");
    // The same picture pasted again is attached once.
    uploaded = page.waitForResponse((r) => r.url().endsWith("/UploadBlob"));
    await paste(app, page, { picture: true });
    await (await uploaded).finished();
    await expect(tiles).toHaveCount(1);
    await snap(page, "session-pasted-picture");
    // Clicked in the box, it opens in the session's Lightbox (as a reply's pictures do), with no menu: it is the owner's own.
    await tiles.first().locator(".tile-open").click();
    await expectOwnPicture(page, "image.png");
    await page.keyboard.press("Escape");
    await expect(page.getByTestId("image-lightbox")).toHaveCount(0);
    await expectWords(input, "images");
    // Sent, the user's own bubble shows the picture thumbnail, and the agent has it.
    await input.press("Enter");
    const log = page.getByRole("log");
    await expectImageLoaded(log.locator(".um").first().locator(".um-att .tile.img img"));
    await expect(log.locator(".am").first()).toContainText("images: image.png", { timeout: 30_000 });
    // On the bubble, the same Lightbox.
    await log.locator(".um").first().locator(".um-att .tile.img .tile-open").click();
    await expectOwnPicture(page, "image.png");
    await snap(page, "session-own-picture-lightbox");
    await page.getByTestId("lightbox-close").click();
    await expect(page.getByTestId("image-lightbox")).toHaveCount(0);

    // An attachment-only message (no text) sends and shows its thumbnail without an empty text bubble.
    await page.getByTestId("thread-composer-input").focus();
    uploaded = page.waitForResponse((r) => r.url().endsWith("/UploadBlob"));
    await paste(app, page, { picture: true });
    await (await uploaded).finished();
    await page.getByTestId("composer-submit-btn").click();
    const onlyPic = log.locator(".um").nth(1);
    await expectImageLoaded(onlyPic.locator(".um-att .tile.img img"));
    await expect(onlyPic.locator(".bub")).toHaveCount(0);
    await snap(page, "session-sent-picture");
  } finally {
    await app.close();
  }
});

test("words pasted too long for the box are attached as a file of them; a click puts one short enough back as words", async () => {
  const { app, page } = await launch();
  try {
    await page.getByTestId("nav-new-thread").click();
    await pickFrom(page.getByRole("button", { name: "项目" }), page.getByTestId("project-item-demo"));
    const input = page.getByTestId("thread-composer-input");
    await input.click();
    await pickFrom(page.getByRole("button", { name: "模型" }), page.getByTestId("picker-provider-scripted").getByTestId("picker-model-scripted-pro"));
    const tiles = page.getByTestId("thread-composer").locator(".cmp-att .tile");
    const lines = (n: number) => Array.from({ length: n }, (_, i) => `第 ${i + 1} 行：粘贴进来的一段长文本`).join("\n");
    // Up to 5000 characters paste as words.
    await input.focus();
    await paste(app, page, { text: "字".repeat(5000) });
    await expectWords(input, "字".repeat(5000));
    await expect(tiles).toHaveCount(0);
    // Longer: uploaded and attached as a file, as one from ＋ is; the words written stay as they are.
    const long = lines(400);
    await input.fill("say 看看这段");
    let uploaded = page.waitForResponse((r) => r.url().endsWith("/UploadBlob"));
    await paste(app, page, { text: long });
    await (await uploaded).finished();
    await expect(tiles).toHaveCount(1);
    await expect(tiles.first()).toContainText("pasted-text.txt");
    await expect(tiles.first()).toContainText(`${long.length.toLocaleString("en-US")} 个字符 · 转为文本`);
    await expectWords(input, "say 看看这段");
    await snap(page, "session-pasted-text");
    // Clicked, it is words in the box again.
    await tiles.first().getByRole("button", { name: "转为文本" }).click();
    await expect(tiles).toHaveCount(0);
    await expectWords(input, `say 看看这段\n${long}`);
    // Over 20000 characters it stays a file, and goes with the message.
    const longer = lines(1300);
    expect(longer.length).toBeGreaterThan(20000);
    await input.fill("say 看看这段");
    uploaded = page.waitForResponse((r) => r.url().endsWith("/UploadBlob"));
    await paste(app, page, { text: longer });
    await (await uploaded).finished();
    await expect(tiles).toHaveCount(1);
    await expect(tiles.first()).not.toContainText("转为文本");
    await expect(tiles.first().locator(".tile-open")).toHaveClass(/inert/);
    await input.press("Enter");
    const log = page.getByRole("log");
    await expect(log.locator(".um").first().getByTestId("user-attachments")).toContainText("pasted-text.txt");
    await expect(log.locator(".um").first()).not.toContainText("第 1300 行");
    // Its menu, sent: open it, or keep a copy.
    await app.evaluate(({ ipcMain }) => {
      ipcMain.removeHandler("popup-menu");
      ipcMain.handle("popup-menu", (_e, items: { label?: string }[]) => ((globalThis as unknown as { shown: unknown }).shown = items.map((i) => i.label), "open"));
    });
    await log.locator(".um").first().getByTestId("user-attachments").locator(".tile").click({ button: "right" });
    await expect.poll(() => app.evaluate(() => (globalThis as unknown as { shown: unknown }).shown)).toEqual(["在侧边面板中打开", undefined, "存储到“下载”"]);
    await expect(page.getByTestId("attachment-bar")).toBeVisible();
    await expect(log.locator(".am").first()).toContainText("看看这段", { timeout: 30_000 });
  } finally {
    await app.close();
  }
});

test("files dragged over a session's window are attached to its box when let go, and go with the next message", async () => {
  const { app, page } = await launch();
  try {
    await page.getByTestId("nav-new-thread").click();
    await pickFrom(page.getByRole("button", { name: "项目" }), page.getByTestId("project-item-demo"));
    const input = page.getByTestId("thread-composer-input");
    await input.click();
    await pickFrom(page.getByRole("button", { name: "模型" }), page.getByTestId("picker-provider-scripted").getByTestId("picker-model-scripted-pro"));
    await input.fill("say started");
    await input.press("Enter");
    const replies = page.getByRole("log").locator(".am");
    await expect(replies.first()).toContainText("started", { timeout: 30_000 });

    // Over the window, the box says it takes them; let go, they are uploaded and attached.
    const shot = await app.evaluate(({ nativeImage }) => {
      const w = 32;
      const h = 32;
      const buf = Buffer.alloc(w * h * 4);
      for (let y = 0; y < h; y++) {
        for (let x = 0; x < w; x++) {
          const i = (y * w + x) * 4;
          buf[i + 0] = Math.round((x / (w - 1)) * 220 + 35); // B
          buf[i + 1] = Math.round(((w - 1 - x) / (w - 1)) * 120 + 80); // G
          buf[i + 2] = Math.round((y / (h - 1)) * 220 + 35); // R
          buf[i + 3] = 0xff; // A
        }
      }
      return nativeImage.createFromBitmap(buf, { width: w, height: h }).toPNG().toString("base64");
    });
    const box = page.getByTestId("thread-composer");
    const drag = await dragFiles(page, [
      { name: "shot.png", type: "image/png", base64: shot },
      { name: "notes.md", type: "text/markdown", base64: Buffer.from("# Notes\n").toString("base64") },
      { name: "page.html", type: "text/html", base64: Buffer.from('<html><body><p id="t">附件页</p><script src="page.js"></script></body></html>').toString("base64") },
    ]);
    await expect(box).toHaveClass(/\bdropping\b/);
    await expect(box.locator(".cmp-drop")).toContainText("松手添加附件");
    await snap(page, "session-dropping");
    await drag.drop();
    await expect(box).not.toHaveClass(/\bdropping\b/);
    const tiles = box.locator(".cmp-att .tile");
    await expect(tiles).toHaveCount(3);
    await expect(tiles.nth(0)).toHaveAttribute("title", "shot.png");
    await expectImageLoaded(tiles.nth(0).locator("img"));
    await expect(tiles.nth(1)).toHaveAttribute("title", "notes.md");
    await expect(input).toBeFocused();
    // The next message takes them to the agent and shows both the picture thumbnail and file tile on the user's bubble.
    await input.fill("inspect");
    await input.press("Enter");
    await expect(replies.last()).toContainText("attachments=[shot.png,notes.md,page.html]", { timeout: 30_000 });
    const sentBubble = page.getByRole("log").locator(".um").last();
    await expectImageLoaded(sentBubble.locator('.um-att .tile.img[title="shot.png"] img'));
    await expect(sentBubble.locator('.um-att .tile.file[title="notes.md"]')).toBeVisible();
    await expect(tiles).toHaveCount(0);

    // Reloading clears the in-memory blob cache; reopening the session downloads the thumbnail via DownloadBlob.
    await page.reload();
    const downloaded = page.waitForResponse((r) => r.url().endsWith("/DownloadBlob"));
    await open(page, "say started");
    await (await downloaded).finished();
    const reloadedBubble = page.getByRole("log").locator(".um").last();
    await expectImageLoaded(reloadedBubble.locator('.um-att .tile.img[title="shot.png"] img'));
    await expect(reloadedBubble.locator('.um-att .tile.file[title="notes.md"]')).toBeVisible();
    await snap(page, "session-sent-attachments");
    // Read back from the machine, the picture opens in the Lightbox at its size; the Markdown file is not a picture.
    await reloadedBubble.locator('.um-att .tile.img[title="shot.png"] .tile-open').click();
    const lb = await expectOwnPicture(page, "shot.png");
    await expect(lb.getByTestId("lightbox-meta")).toContainText("32 × 32");
    await expect(lb.getByTestId("lightbox-prev")).toHaveCount(0);
    await page.keyboard.press("Escape");
    await expect(lb).toHaveCount(0);

    // What opens shows the hand: a picture and a file on the bubble alike.
    await expect(reloadedBubble.locator('.um-att .tile.img[title="shot.png"] .tile-open')).toHaveCSS("cursor", "pointer");
    await expect(reloadedBubble.locator('.um-att .tile.file[title="page.html"] .tile-open')).toHaveCSS("cursor", "pointer");
    // A file that is not a picture opens in a tab of the side panel, read from its blob: Markdown as it reads...
    const panel = page.getByTestId("side-panel");
    await reloadedBubble.locator('.um-att .tile.file[title="notes.md"] .tile-open').click();
    await expect(panel.locator(".sfp-tab.on")).toHaveText("notes.md");
    await expect(panel.locator(".sfp-tab.on")).toHaveAttribute("data-kind", "attachment");
    await expect(panel.getByTestId("attachment-bar")).toContainText("附件 ·");
    await expect(panel.getByTestId("file-markdown").getByRole("heading", { name: "Notes" })).toBeVisible();
    // ...and a page running, on its own: the script it refers to was not sent, and the bar under it says so.
    await reloadedBubble.locator('.um-att .tile.file[title="page.html"] .tile-open').click();
    await expect(panel.getByRole("tab")).toHaveCount(2);
    await expect(panel.locator(".sfp-tab.on")).toHaveText("page");
    await expect(panel.getByTestId("panel-page")).toBeVisible();
    await expect(panel.getByTestId("attachment-alone")).toContainText("只发送了这一个文件");
    await expect
      .poll(() => app.evaluate(async ({ webContents }) => {
        const wc = webContents.getAllWebContents().find((w) => w.getURL().startsWith("hermesh-file://blob/") && !w.isLoading());
        return wc ? wc.executeJavaScript("document.getElementById('t')?.textContent ?? ''") : "";
      }), { timeout: 20_000 })
      .toBe("附件页");
    await snap(page, "session-attachment-page");
  } finally {
    await app.close();
  }
});

test("a session worked on in place shows the branch its folder is on, or that it is no git repository; another machine's can only be copied", async () => {
  const { app, page } = await launch();
  await page.setViewportSize({ width: 1440, height: 800 });
  const card = page.getByRole("complementary", { name: "任务信息" });
  await open(page, "就地");
  await expect(card.getByRole("listitem")).toHaveText([/bot 发起$/, "Gemini CLI 执行", thisComputer, "live", "feature/card"]);
  await open(page, "不在仓库里");
  await expect(card.getByRole("listitem")).toHaveText([/bot 发起$/, "Gemini CLI 执行", thisComputer, "notes", "不是 Git 仓库"]);
  // No branch, nothing to pick.
  await expect(card.getByRole("button", { name: "不是 Git 仓库" })).toHaveCount(0);
  // Another machine's project and branch can be copied, not opened here.
  await open(page, "在另一台 Mac 上");
  await expect(card.getByRole("listitem").nth(2)).toHaveText("work-mac");
  await card.getByRole("button", { name: "billing" }).click();
  await expect(page.getByRole("menu", { name: "项目" }).getByRole("menuitem")).toHaveText(["拷贝项目路径"]);
  await app.close();
});

test("a running session shows what it does, and 停止 stops the turn", async () => {
  const { app, page } = await launch();
  await page.setViewportSize({ width: 1440, height: 800 });
  await open(page, "跑很久");
  await expect(titleLine(page, "跑很久")).toHaveText("跑很久" + where);
  const working = page.getByTestId("thread-working");
  await expect(working).toContainText("处理中");
  // A live one: the card is its environment alone; the work line below says what runs.
  const card = page.getByRole("complementary", { name: "任务信息" });
  await expect(card).toContainText("Gemini CLI");
  await expect(card).not.toContainText("运行中");
  // Neither its model nor its effort known (the agent tells neither): no context card.
  await expect(page.getByRole("complementary", { name: "上下文" })).toHaveCount(0);
  // What it is doing is the running tool call in the conversation, not repeated in the work line.
  await expect(working).not.toContainText("sleep 1800");
  await expect(working).toContainText(/\d+:\d\d/);
  await expect(page.getByRole("log", { name: "对话" })).toContainText("sleep 1800");
  const runningStep = page.getByRole("log", { name: "对话" }).getByRole("button", { name: /sleep 1800/ });
  await expect(runningStep).toHaveAttribute("aria-busy", "true");
  await expect(runningStep).toHaveClass(/\bshimmer\b/);
  // Locked to the shared timeline once it starts (its animationstart, a frame after it shows).
  const unifiedShimmer = () => runningStep.evaluate((el) => {
    const cs = getComputedStyle(el);
    const anim = el.getAnimations().find((a): a is CSSAnimation => a instanceof CSSAnimation && a.animationName === "shimmer-sweep");
    return {
      name: cs.animationName,
      duration: cs.animationDuration,
      timing: cs.animationTimingFunction,
      startTime: anim?.startTime,
    };
  });
  await expect.poll(unifiedShimmer).toEqual({
    name: "shimmer-sweep",
    duration: "2.5s",
    timing: "cubic-bezier(0.42, 0, 0.24, 1)",
    startTime: 0,
  });
  await snap(page, "session-running");

  await page.getByTestId("composer-stop-btn").click();
  await expect(page.getByRole("status")).toContainText("已打断「跑很久」");
  await expect(working).toHaveCount(0);
  await expect.poll(() => status("跑很久")).not.toBe("running");
  // Who stopped it, and no more: the box under it shows it goes on.
  await expect(page.getByRole("log", { name: "对话" }).locator(".tnote")).toHaveText("你打断了这一轮");
  await expect(titleLine(page, "跑很久")).toHaveText("跑很久" + where);
  await expect(page.getByText("这一轮做完了。", { exact: false })).toHaveCount(0);
  await snap(page, "session-interrupted");
  await app.close();
});

test("a silent model retry surfaces localized retry copy without raw log noise, then recovers", async () => {
  const title = "静默重试透传";
  const prompt = [
    "steps 梳理上下文=done|分析重试链路=in_progress",
    'stderr E1129 15:42:58.123 46116 run.go:308] Run: attempt 2 failed (Post "https://daily-cloudcode-pa.googleapis.com/v1internal:streamGenerateContent?alt=sse": EOF), retrying in 6.798192s',
    "sleep 22s",
    "steps 梳理上下文=done|分析重试链路=done",
    "say 重试后恢复正常",
  ].join("\n");
  const id = JSON.parse(
    await cli("session", "start", "--project", "demo", "--agent", "gemini", "--title", title, "--prompt", prompt, "-o", "json"),
  ).session.session_id as string;
  const { app, page } = await launch();
  try {
    await open(page, title);
    const working = page.getByTestId("thread-working");
    await expect(working).toContainText("连接中断，正在第 2 次重试…", { timeout: 25_000 });
    await expect(working).not.toContainText("googleapis.com");
    await expect(working).not.toContainText("run.go");
    await expect(page.getByRole("log", { name: "对话" }).locator(".am").last()).toContainText("重试后恢复正常", { timeout: 20_000 });
    await expect.poll(async () => JSON.parse(await cli("session", "get", id, "-o", "json")).session.status).toBe("idle");
  } finally {
    await app.close();
  }
});

test("quiet model intervals distinguish first response, post-tool analysis, and post-reasoning content generation", async () => {
  test.setTimeout(120_000);
  const title = "分阶段进度提示";
  const prompt = [
    "sleep 19s",
    "read README.md",
    "sleep 19s",
    "think 梳理完成，开始生成完整页面",
    "sleep 35s",
    "say 阶段提示验证完成",
  ].join("\n");
  const id = JSON.parse(
    await cli("session", "start", "--project", "demo", "--agent", "gemini", "--title", title, "--prompt", prompt, "-o", "json"),
  ).session.session_id as string;
  const { app, page } = await launch();
  try {
    await open(page, title);
    const working = page.getByTestId("thread-working");
    await expect(working).toContainText("等待模型响应", { timeout: 25_000 });
    await expect(working).toContainText("分析结果中", { timeout: 25_000 });
    await expect(working).toContainText("思考中", { timeout: 15_000 });
    await expect(working).toContainText("生成内容中", { timeout: 25_000 });
    await expect(working).toContainText(/生成内容中（本步 0:3\d）/, { timeout: 25_000 });
    await expect(page.getByRole("log", { name: "对话" }).locator(".am").last()).toContainText("阶段提示验证完成", { timeout: 15_000 });
    await expect.poll(async () => JSON.parse(await cli("session", "get", id, "-o", "json")).session.status).toBe("idle");
  } finally {
    await app.close();
  }
});

test("a permission mode chosen while a turn runs holds for that turn's next step", async () => {
  const id = JSON.parse(await cli("session", "start", "--project", "demo", "--agent", "gemini", "--title", "中途改权限", "--prompt", "sleep 30s\nwrite mid_mode.txt 改了\nsay 写好了", "-o", "json")).session.session_id as string;
  const { app, page } = await launch();
  await open(page, "中途改权限");
  await expect(page.getByTestId("thread-working")).toBeVisible();
  // While it runs, from 完全权限 (the mode the CLI started it in, which never asks) to 受控审批.
  await page.getByTestId("thread-composer").getByRole("button", { name: "添加附件" }).click();
  const plus = page.getByTestId("composer-plus-menu");
  await expect(plus.getByRole("menuitemradio", { checked: true })).toContainText("完全权限");
  await plus.getByRole("menuitemradio", { name: /受控审批/ }).click();
  // The write the turn comes to next waits for the owner, as 受控审批 says.
  const ask = page.getByTestId("pending-approval-banner");
  await expect(ask).toContainText("mid_mode.txt", { timeout: 40_000 });
  await page.getByTestId("approve-once-btn").click();
  await expect(page.getByRole("log", { name: "对话" }).locator(".am").last()).toContainText("写好了", { timeout: 30_000 });
  await expect.poll(async () => JSON.parse(await cli("session", "get", id, "-o", "json")).session.status).toBe("idle");
  await app.close();
});

test("a turn of many steps opens them in a card that stops growing and scrolls inside, at the newest, following it while the turn runs", async () => {
  const title = "很多步";
  const steps = Array.from({ length: 60 }, (_, i) => `shell echo step-${i}`);
  const late = ["shell echo late-0", "shell echo late-1", "shell echo late-2"];
  await cli("session", "start", "--project", "demo", "--agent", "gemini", "--title", title, "--prompt", [...steps, "shell sleep 10", ...late, "shell sleep 12", "say 都做完了"].join("\n"), "-o", "json");
  const { app, page } = await launch();
  try {
    await (await sessionList(page)).getByText(title, { exact: true }).click();
    const log = page.getByRole("log", { name: "对话" });
    const head = log.locator(".tg-h").first();
    await expect(head).toContainText("运行了 61 条命令", { timeout: 60_000 });
    await head.click();
    const card = log.locator(".tg-b");
    const scroller = card.locator(".tg-s");
    const back = card.getByRole("button", { name: "回到底部" });
    // Ten and a half rows high at most, scrolling inside, and only the rows near what is in sight drawn.
    const rowHeight = await card.locator(".tg-l > .vrow").last().evaluate((el) => el.getBoundingClientRect().height);
    expect(((await card.boundingBox())!.height - 2) / rowHeight).toBeCloseTo(10.5, 0);
    expect(await scroller.evaluate((el) => el.scrollHeight > el.clientHeight)).toBe(true);
    expect(await card.locator(".tool").count()).toBeLessThan(61);
    // At the newest step, the one at work, with more above it fading; following it, so no arrow.
    const working = card.locator(".tool", { hasText: "sleep 10" });
    await expect(working).toBeInViewport();
    await expect(card).toHaveClass(/\bmore-up\b/);
    await expect(card).not.toHaveClass(/\bmore-down\b/);
    await expect(back).toBeHidden();
    await snap(page, "session-many-steps-running");
    // Scrolled up by the owner: it stays there, fading below, and offers the way back.
    await scroller.hover();
    await page.mouse.wheel(0, -500);
    await expect(card).toHaveClass(/\baway\b/);
    await expect(back).toBeVisible();
    await expect(working).not.toBeInViewport();
    await expect(card).toHaveClass(/\bmore-down\b/);
    // Steps come while it is scrolled up: it stays where the owner left it, and still offers the way back.
    const at = await scroller.evaluate((el) => el.scrollTop);
    await expect(head).toContainText("运行了 65 条命令", { timeout: 60_000 });
    expect(await scroller.evaluate((el) => el.scrollTop)).toBe(at);
    await expect(back).toBeVisible();
    await back.click();
    const newest = card.locator(".tool", { hasText: "sleep 12" });
    await expect(newest).toBeInViewport();
    await expect(back).toBeHidden();
    // The turn ends: no arrow while nothing runs.
    await expect(log).toContainText("都做完了", { timeout: 60_000 });
    await expect(back).toHaveCount(0);
    // A step opened in the card shows its output there, in view and a size down (180 at most).
    await card.locator(".tool .th[aria-expanded]").last().click();
    const out = card.locator(".tool.open .out");
    await expect(out).toBeInViewport();
    expect((await out.boundingBox())!.height).toBeLessThanOrEqual(180);
    // Opening it scrolls the card to it, smoothly, from the next frame: still for a moment before scrolling on, or that
    // scroll lands after the next one and carries the card back.
    await expect
      .poll(() => scroller.evaluate((el) => new Promise<boolean>((done) => { const top = el.scrollTop; setTimeout(() => done(el.scrollTop === top), 200); })))
      .toBe(true);
    // At the top: nothing above fades, more below does.
    await scroller.evaluate((el) => el.scrollTo({ top: 0 }));
    await expect(card).not.toHaveClass(/\bmore-up\b/);
    await expect(card).toHaveClass(/\bmore-down\b/);
    await expect(card.locator(".tool").first()).toContainText("echo step-0");
    await snap(page, "session-many-steps");
    // The scroll bar held a moment, then dragged to the top: the card goes where it is dragged and stays there (where
    // scroll bars only show while scrolling there is nothing to hold, and nothing to check).
    await card.locator(".tool.open .th").click();
    await scroller.evaluate((el) => el.scrollTo({ top: el.scrollHeight }));
    await expect(card).not.toHaveClass(/\bmore-down\b/);
    const box = (await scroller.boundingBox())!;
    await scroller.evaluate((el) => {
      (window as unknown as { __scrolls: number }).__scrolls = 0;
      el.addEventListener("scroll", () => (window as unknown as { __scrolls: number }).__scrolls++);
    });
    await page.mouse.move(box.x + box.width - 5, box.y + box.height - 14);
    await page.mouse.down();
    await page.waitForTimeout(1300);
    await page.mouse.move(box.x + box.width - 5, box.y + 4, { steps: 12 });
    await page.waitForTimeout(600);
    const dragged = await page.evaluate(() => (window as unknown as { __scrolls: number }).__scrolls);
    if (dragged > 0) {
      // Well up from the end (rows measured as they are drawn can move it a little), and still there a moment later.
      const [top, max] = await scroller.evaluate((el) => [el.scrollTop, el.scrollHeight - el.clientHeight]);
      expect(top).toBeLessThan(max / 3);
      await page.waitForTimeout(600);
      expect(await scroller.evaluate((el) => el.scrollTop)).toBe(top);
    }
    await page.mouse.up();
    test.info().annotations.push({ type: "scroll bar dragged", description: String(dragged > 0) });
  } finally {
    await app.close();
  }
});

test("a session its agent stops as it starts says the agent interrupted it, not that it failed", async () => {
  const title = "刚开始就打断";
  const id = JSON.parse(await cli("session", "start", "--project", "demo", "--agent", "gemini", "--title", title, "--prompt", "sleep 1800s\nsay 不会说", "-o", "json")).session.session_id;
  await cli("session", "interrupt", id);
  await expect.poll(async () => JSON.parse(await cli("session", "get", id, "-o", "json")).session.status).toBe("idle");
  const { app, page } = await launch();
  try {
    await (await sessionList(page)).getByText(title, { exact: true }).click();
    const log = page.getByRole("log", { name: "对话" });
    await expect(log.locator(".tnote")).toHaveText("bot 打断了这一轮");
    await expect(log).not.toContainText("出错了");
    await expect(page.getByRole("alert")).toHaveCount(0);
  } finally {
    await app.close();
  }
});

test("tool details stay folded until opened, a failed one and a running one too", async () => {
  await cli("session", "start", "--project", "demo", "--agent", "gemini", "--title", "命令失败", "--prompt", "shell ls no-such-file\nshell sleep 1800");
  const { app, page } = await launch();
  await open(page, "命令失败");
  const log = page.getByRole("log", { name: "对话" });
  const step = log.getByRole("button", { name: /运行了 2 条命令/ });
  await expect(step).toHaveAttribute("aria-busy", "true");
  await expect(step).toHaveClass(/\bshimmer\b/);
  await expect(step).toHaveAttribute("aria-expanded", "false");
  const failed = log.getByRole("button", { name: /^已运行\s*no-such-file/ });
  await expect(failed).toBeHidden();
  // Opened, each command shows; the failed one is red, its output still folded.
  await step.click();
  await expect(failed.locator("..")).toHaveClass(/\berr\b/);
  await expect(failed).toHaveAttribute("aria-expanded", "false");
  await expect(log.getByText("No such file or directory")).toBeHidden();
  await failed.click();
  await expect(failed).toHaveAttribute("aria-expanded", "true");
  await expect(log.getByText("No such file or directory")).toBeVisible();
  await page.getByTestId("composer-stop-btn").click();
  await expect(page.getByRole("status")).toContainText("已打断「命令失败」");
  await app.close();
});

test("a session's conversation appears whole as its page opens, not in pieces", async () => {
  const { app, page } = await launch();
  // Each time the conversation changes, how many rows it has.
  await page.evaluate(() => {
    const w = window as unknown as { __rows: number[] };
    w.__rows = [];
    new MutationObserver(() => {
      const n = document.querySelector(".tr")?.childElementCount ?? 0;
      if (n && n !== w.__rows.at(-1)) w.__rows.push(n);
    }).observe(document.body, { subtree: true, childList: true });
  });
  await open(page, "写 hello");
  const log = page.getByRole("log", { name: "对话" });
  await expect(log).toContainText("改好了");
  await page.waitForTimeout(300);
  const rows = await page.evaluate(() => (window as unknown as { __rows: number[] }).__rows);
  expect(rows, `the conversation's rows as it changed: ${rows}`).toEqual([await log.locator(":scope > *").count()]);
  await app.close();
});

test("an agent's Markdown shows as GitHub shows it, without HTML, images or unsafe links", async () => {
  const reply = [
    "## 结论",
    "见 https://hermesh.io/p/abc，然后再说。",
    "第二行",
    "",
    "| 项 | 值 |",
    "|---|---|",
    "| 轮 | 1 |",
    "",
    "- 外层",
    "  - 里层",
    "",
    "```go",
    'func main() { fmt.Println("hi") }',
    "```",
    "",
    "```",
    "没写语言",
    "```",
    "",
    "~~旧的~~ [危险](javascript:alert(1)) ![图](https://example.com/a.png) <b>原样</b>",
  ].join("\\n");
  await cli("session", "start", "--project", "demo", "--agent", "gemini", "--title", "排版", "--prompt", `say ${reply}`, "--wait");
  const { app, page } = await launch();
  await open(page, "排版");
  const md = page.getByRole("log", { name: "对话" }).locator(".md");
  await expect(md.getByRole("heading", { name: "结论" })).toBeVisible();
  // A bare link ends where the Chinese starts; a single newline breaks the line.
  await expect(md.getByRole("link")).toHaveCount(1);
  await expect(md.getByRole("link")).toHaveText("https://hermesh.io/p/abc");
  await expect(md.getByRole("link")).toHaveAttribute("href", "https://hermesh.io/p/abc");
  await expect(md.locator("p", { hasText: "然后再说" }).locator("br")).toHaveCount(1);
  await expect(md.getByRole("table")).toBeVisible();
  await expect(md.getByRole("columnheader", { name: "值" })).toBeVisible();
  await expect(md.getByRole("cell", { name: "1", exact: true })).toBeVisible();
  await expect(md.locator("li li")).toHaveText("里层");
  await expect(md.locator("del")).toHaveText("旧的");
  // A block that names its language is coloured, light or dark with the app; one that doesn't stays plain.
  // Each has a bar with its language and Copy.
  const go = md.locator("pre code").first();
  await expect(go).toHaveText('func main() { fmt.Println("hi") }');
  const bar = md.locator(".cblock").first().locator(".cb-h");
  await expect(bar.locator(".cb-lang")).toHaveText("go");
  await bar.getByRole("button", { name: "拷贝" }).click();
  await expect.poll(() => app.evaluate(({ clipboard }) => clipboard.readText())).toBe('func main() { fmt.Println("hi") }');
  await expect(go.locator(".hl")).toBeVisible();
  expect(await go.locator(".hl span span").evaluateAll((els) => new Set(els.map((el) => getComputedStyle(el).color)).size)).toBeGreaterThan(2);
  const themed = await go.getByText("func", { exact: true }).evaluate((el) => {
    const probe = document.createElement("span");
    probe.style.color = getComputedStyle(el).getPropertyValue(matchMedia("(prefers-color-scheme: dark)").matches ? "--shiki-dark" : "--shiki-light");
    document.body.append(probe);
    const want = getComputedStyle(probe).color;
    probe.remove();
    return getComputedStyle(el).color === want;
  });
  expect(themed).toBe(true);
  await expect(md.locator("pre code").nth(1)).toHaveText("没写语言");
  await expect(md.locator("pre code").nth(1).locator(".hl")).toHaveCount(0);
  // Not a link, no image loaded, and HTML stays text.
  await expect(md).toContainText("危险");
  await expect(md.locator("img")).toHaveCount(0);
  await expect(md).toContainText("图");
  await expect(md).toContainText("<b>原样</b>");
  // The agent's words are 14.5 on 1.625, in Google Sans Flex, with the unified heading scale, link colour and code surface.
  expect(await md.evaluate((el) => [getComputedStyle(el).fontSize, getComputedStyle(el).lineHeight])).toEqual(["14.5px", "23.5625px"]);
  expect(await md.evaluate((el) => getComputedStyle(el).fontFamily)).toMatch(/^"Google Sans Flex"/);
  expect(await md.getByRole("heading", { name: "结论" }).evaluate((el) => [getComputedStyle(el).fontSize, getComputedStyle(el).lineHeight])).toEqual(["18px", "28px"]);
  await expect(md.getByRole("link")).toHaveCSS("color", "rgb(40, 95, 184)");
  await expect(md.locator(".cblock").first()).toHaveCSS("background-color", "rgb(235, 237, 242)");
  expect(await page.evaluate(() => document.fonts.check('14px "Google Sans Flex"') && document.fonts.check('13px "Google Sans Code"'))).toBe(true);
  await snap(page, "session-markdown");
  await app.close();
});

test("formulas, diagrams, callouts, folds, footnotes and tables show as the reply means them", async () => {
  const reply = [
    "公式 \\(x_i^2 + \\frac{a}{b}\\)，金额 $100 和 $200 保持原文。",
    "",
    "$$",
    "E = mc^2",
    "$$",
    "",
    "> [!NOTE]",
    "> 这是提示。",
    "",
    ':::details{title="展开计算说明"}',
    "折叠起来的内容。",
    ":::",
    "",
    "引用一处来源[^1]。",
    "",
    "[^1]: 来源说明",
    "",
    "| 指标 | 本期 | 上期 |",
    "|:---|---:|---:|",
    "| 收入 | 123.45 | 98.76 |",
    "",
    "```mermaid",
    "flowchart LR",
    ' A["读取 profiles/<id><br/>本机"] <--> B{检查}',
    " B --> C[报告]",
    "```",
    "",
    "```sh",
    "echo ​hi",
    "```",
    "",
    // A long, wide table: 20 rows of 10 columns.
    `| ${Array.from({ length: 10 }, (_, c) => `列${c + 1}`).join(" | ")} |`,
    `|${" --- |".repeat(10)}`,
    ...Array.from({ length: 20 }, (_, r) => `| ${Array.from({ length: 10 }, (_, c) => `r${r + 1}c${c + 1}`).join(" | ")} |`),
  ].join("\\n");
  await cli("session", "start", "--project", "demo", "--agent", "gemini", "--title", "富文本", "--prompt", `say ${reply}`, "--wait");
  const { app, page } = await launch();
  await open(page, "富文本");
  const md = page.getByRole("log", { name: "对话" }).locator(".md");
  // Formulas render (a subscript smaller than its base); prices stay words.
  await expect(md.locator(".katex")).toHaveCount(2);
  await expect(md.locator(".katex-display")).toHaveCount(1);
  await expect(md).toContainText("$100 和 $200");
  const [sub, base] = await md.locator(".katex").first().evaluate((k) => [parseFloat(getComputedStyle(k.querySelector(".msupsub .mord")!).fontSize), parseFloat(getComputedStyle(k).fontSize)]);
  expect(sub).toBeLessThan(base * 0.8);
  await expect(md.locator(".md-callout[data-kind=note]")).toContainText("这是提示。");
  // A fold opens and shuts.
  const fold = md.locator("details.md-details");
  await expect(fold.locator("summary")).toHaveText("展开计算说明");
  await expect(fold.getByText("折叠起来的内容。")).toBeHidden();
  await fold.locator("summary").click();
  await expect(fold.getByText("折叠起来的内容。")).toBeVisible();
  // A footnote's mark goes to its note.
  await md.locator("[data-footnote-ref]").click();
  expect(await page.evaluate(() => document.activeElement?.closest(".footnotes") !== null)).toBe(true);
  // A diagram draws as a picture (preserving <id> placeholders and <br/> breaks), its unescaped source a click away.
  const diagram = md.locator(".md-diagram");
  await expect.poll(() => diagram.locator(".md-diagram-svg").evaluate((el) => !!el.shadowRoot?.querySelector("svg")), { timeout: 20_000 }).toBe(true);
  expect(await diagram.locator(".md-diagram-svg").evaluate((el) => el.shadowRoot?.textContent ?? "")).toContain("profiles/<id>");
  await diagram.getByRole("button", { name: "源码" }).click();
  await expect(diagram.locator(".cblock code")).toContainText("profiles/<id>");
  await expect(diagram.locator(".cblock code")).not.toContainText("#lt;");
  await diagram.getByRole("button", { name: "图形" }).click();
  await expect(diagram.locator(".md-diagram-svg")).toBeVisible();
  // A click shows it in the Lightbox (docs/image-viewer.md §9): a vector, grown to fit; ⌘0 is its own size.
  await diagram.locator(".md-diagram-svg").click();
  const lb = page.getByTestId("image-lightbox");
  await expect(lb).toHaveAttribute("data-source", "diagram");
  await expect(lb.getByTestId("lightbox-title")).toHaveText("Mermaid 图表");
  await expect(lb).toHaveAttribute("data-fitted", "true");
  expect(Number(await lb.getAttribute("data-zoom"))).toBeGreaterThan(100);
  await expect.poll(() => lb.getByTestId("lightbox-image").evaluate((el) => el.shadowRoot?.textContent ?? "")).toContain("profiles/<id>");
  await snap(page, "session-diagram-viewer");
  await page.keyboard.press(`${onMac ? "Meta" : "Control"}+0`);
  await expect(lb.getByTestId("lightbox-zoom-level")).toHaveText("100%");
  await page.keyboard.press("Escape");
  await expect(lb).toBeHidden();
  // A table's tools show under the pointer: Copy gives a sheet tabs, Expand shows it over the window until Escape.
  const table = md.locator(".md-table").first();
  const tools = table.locator(".md-table-tools");
  await expect.poll(() => tools.evaluate((el) => getComputedStyle(el).opacity)).toBe("0");
  await table.locator("table").hover();
  await expect.poll(() => tools.evaluate((el) => getComputedStyle(el).opacity)).toBe("1");
  await tools.getByRole("button", { name: "拷贝表格" }).click();
  // Windows' clipboard ends its lines with CRLF.
  await expect.poll(() => app.evaluate(({ clipboard }) => clipboard.readText()).then((text) => text.replace(/\r\n/g, "\n"))).toBe("指标\t本期\t上期\n收入\t123.45\t98.76");
  await tools.getByRole("button", { name: "展开" }).click();
  const view = page.getByTestId("table-view");
  await expect(view).toBeVisible();
  await expect(view.getByTestId("table-view-meta")).toHaveText("1 行 × 3 列");
  await page.keyboard.press("Escape");
  await expect(view).toHaveCount(0);
  // A long table shows its first 12 rows and a way to all 20, with nothing scrolling up and down inside it;
  // wider than the reply, it fades at the side with more.
  const long = md.locator(".md-table").nth(1);
  await expect(long.locator("tbody tr:visible")).toHaveCount(12);
  await expect(long.getByTestId("table-more")).toHaveText("展开全部 20 行");
  const box = long.locator(".md-table-box");
  await expect(box).toHaveAttribute("data-fade-right", "true");
  await expect(box).not.toHaveAttribute("data-fade-left");
  expect(await long.locator(".md-table-scroll").evaluate((el) => el.scrollHeight - el.clientHeight)).toBeLessThanOrEqual(1);
  await long.locator(".md-table-scroll").evaluate((el) => el.scrollBy(200, 0));
  await expect(box).toHaveAttribute("data-fade-left", "true");
  await long.getByTestId("table-more").click();
  await expect(view).toBeVisible();
  await expect(view.getByTestId("table-view-meta")).toHaveText("20 行 × 10 列");
  await expect(view.locator("tbody tr:visible")).toHaveCount(20);
  await snap(page, "session-table-view");
  // Its header row stays at the top as it scrolls; ⌘C copies it as a sheet's tabs.
  const body = view.locator(".mdv-body");
  await body.evaluate((el) => el.scrollBy(0, 400));
  const top = (await body.boundingBox())!.y;
  await expect.poll(async () => Math.round((await view.locator("th").first().boundingBox())!.y - top)).toBe(0);
  await app.evaluate(({ clipboard }) => clipboard.clear());
  await page.keyboard.press(`${onMac ? "Meta" : "Control"}+c`);
  await expect.poll(() => app.evaluate(({ clipboard }) => clipboard.readText()).then((text) => text.split(/\r?\n/)[0])).toBe(Array.from({ length: 10 }, (_, c) => `列${c + 1}`).join("\t"));
  await page.keyboard.press("Escape");
  await expect(view).toHaveCount(0);
  // A shell's block holding a character that does not show says so.
  const sh = md.locator(".cblock").filter({ hasText: "echo" });
  await expect(sh.locator(".cb-lang")).toHaveText("sh");
  await expect(sh.locator(".cb-warn")).toHaveText("含隐藏字符");
  await snap(page, "session-markdown-rich");
  await app.close();
});

test("single-dollar math and CJK bold/strikethrough next to punctuation render cleanly", async () => {
  const reply = [
    "假设单次运行真实通过概率为 $p$（例如 $p = 0.8$），同一道题独立跑 $k$ 次，金额 $100 和 $200（区间 $5-$10）保持原文。",
    "",
    "| 指标 | 随 $k$ 增大 | $p=0.8, k=3$ 时的值 |",
    "|---|---|---|",
    "| `pass@k` | 越来越高 | $1 - 0.2^3 = \\mathbf{99.2\\%}$ |",
    "| `pass^k` | 指数级暴跌 | $0.8^3 = \\mathbf{51.2%}$ |",
    "",
    "- 指出你在点金构建的**“独立冻结回放环境 + 确定性代码 Grader（`numeric_grounding`、`tool_protocol`、`side_effect_state`）”本质上就是一个生产级 Verifiable Reward RL 环境（Gym）**!",
    "- 测试的**（括号）**和~~“旧内容”~~结束。",
  ].join("\\n");
  await cli("session", "start", "--project", "demo", "--agent", "gemini", "--title", "中文公式", "--prompt", `say ${reply}`, "--wait");
  const { app, page } = await launch();
  try {
    await open(page, "中文公式");
    const md = page.getByRole("log", { name: "对话" }).locator(".md");
    await expect(md.locator(".katex")).toHaveCount(7);
    await expect(md.locator(".katex-error")).toHaveCount(0);
    await expect(md).toContainText("$100 和 $200（区间 $5-$10）");
    await expect(md).not.toContainText("$p$");
    await expect(md).not.toContainText("$1 - 0.2^3");
    await expect(md.locator(".katex .mathbf").first()).toHaveText("99.2%");
    await expect(md.locator(".katex .mathbf").nth(1)).toHaveText("51.2%");
    await expect(md.locator("strong").first()).toContainText("“独立冻结回放环境");
    await expect(md.locator("strong").first()).toContainText("环境（Gym）");
    await expect(md.locator("strong").nth(1)).toHaveText("（括号）");
    await expect(md.locator("del")).toHaveText("“旧内容”");
    await expect(md).not.toContainText("**");
    await expect(md).not.toContainText("~~");
  } finally {
    await app.close();
  }
});

test("a \\[ … \\] formula over several lines renders while it streams and after a reload", async () => {
  const reply = ["密度定义为", "\\[", "\\rho = \\frac{m}{V}", "\\]", "其中 **m** 是质量。", "", "\\[", "a", "- b", "=", "c", "\\]", "", "结束。"].join("\\n");
  const started = JSON.parse(await cli("session", "start", "--project", "demo", "--agent", "gemini", "--title", "多行公式", "--prompt", "say 准备好了", "--wait", "-o", "json"));
  const { app, page } = await launch();
  try {
    await open(page, "多行公式");
    const md = page.getByRole("log", { name: "对话" }).locator(".am .md").last();
    await expect(md).toHaveText("准备好了");
    await cli("session", "send", started.session.session_id, "--message", `stream ${reply}`);
    const rendered = async () => {
      await expect(md).toContainText("结束。");
      await expect(md.locator(".katex-display")).toHaveCount(2);
      await expect(md.locator(".katex-error")).toHaveCount(0);
      await expect(md.locator("strong")).toHaveText("m");
    };
    await rendered();
    await page.reload();
    await open(page, "多行公式");
    await rendered();
    await snap(page, "session-multiline-math");
  } finally {
    await app.close();
  }
});

test("a reply shows as the agent writes it, never as raw Markdown, and stays when the turn is interrupted", async () => {
  // Bold text and a table header long enough to stay open over several 100 ms updates.
  const reply = ["## 计划", "先看 **这一段很长很长的加粗文字会跨过好几次刷新** 的文件。", "", "| 文件名称写得很长很长 | 改动说明也写得很长很长 |", "|---|---|", "| a.go | 新增 |", "", "```go", "func main() {}", "```", "", "最后一段说明。"].join("\\n");
  // The reply streams in a second turn, sent once the page is open, so the page sees it grow however slow the machine.
  const streaming = JSON.parse(await cli("session", "start", "--project", "demo", "--agent", "gemini", "--title", "流式", "--prompt", "say 准备好了", "--wait", "-o", "json"));
  await cli("session", "start", "--project", "demo", "--agent", "gemini", "--title", "流式打断", "--prompt", "stream 被打断的回复写到一半\nsleep 1800s");
  const { app, page } = await launch();
  // Every state of the agent's words while the reply grows (the prompt shows it raw), checked for Markdown that shows raw,
  // and whether one showed part of it only.
  await page.evaluate(() => {
    const w = window as unknown as { __raw: string[]; __part: boolean; __wiped: boolean };
    w.__raw = [];
    w.__part = false;
    w.__wiped = false;
    new MutationObserver(() => {
      const text = [...document.querySelectorAll("[role=log] .am")].map((el) => (el as HTMLElement).innerText).join("\n");
      if (/\||\*\*|```/.test(text)) w.__raw.push(text);
      if (text.includes("计划") && !text.includes("最后一段说明")) w.__part = true;
      if (document.querySelector("[role=log] .am .md-wipe")) w.__wiped = true;
    }).observe(document.body, { subtree: true, childList: true, characterData: true });
  });
  await open(page, "流式");
  const log = page.getByRole("log", { name: "对话" });
  const agent = log.locator(".am");
  const stop = page.getByTestId("composer-stop-btn");
  await expect(agent.locator(".md")).toHaveText("准备好了");
  await cli("session", "send", streaming.session.session_id, "--message", `stream ${reply}\nsleep 4s`);
  // Part of the reply shows while the turn runs, swept in row by row, then all of it, still running.
  await expect(agent.last()).toContainText("最后一段说明");
  expect(await page.evaluate(() => (window as unknown as { __part: boolean }).__part)).toBe(true);
  expect(await page.evaluate(() => (window as unknown as { __wiped: boolean }).__wiped)).toBe(true);
  await expect(stop).toBeVisible();
  await expect(log.getByRole("table")).toBeVisible();
  await expect(log.locator("pre code")).toHaveText("func main() {}");
  await log.locator(".cblock").evaluate((el) => ((el as unknown as { __kept: boolean }).__kept = true));
  await snap(page, "session-streaming");
  // The stored message replaces it when the turn ends: the same, not a second one, its code block not drawn anew, and all wipe masks unwrapped.
  await expect(stop).toHaveCount(0);
  await expect(agent).toHaveCount(2);
  await expect(agent.last().locator(".md-wipe")).toHaveCount(0);
  expect(await log.locator(".cblock").evaluate((el) => (el as unknown as { __kept?: boolean }).__kept === true)).toBe(true);
  await expect(agent.last().locator("strong")).toHaveText("这一段很长很长的加粗文字会跨过好几次刷新");
  expect(await page.evaluate(() => (window as unknown as { __raw: string[] }).__raw)).toEqual([]);

  // Interrupted mid-reply: what was shown stays, as a message like any other.
  await open(page, "流式打断");
  await expect(agent).toHaveText("被打断的回复写到一半");
  await page.getByTestId("composer-stop-btn").click();
  await expect(log).toContainText("你打断了这一轮");
  // A stored message (only those have a copy button), after the turn's end.
  await expect(agent.locator(".md")).toHaveText("被打断的回复写到一半");
  await expect(agent.locator(".msg-act")).toHaveCount(1);
  await app.close();
});

test("a message an agent writes to the session shows as a card that says who wrote it", async () => {
  const started = JSON.parse(await cli("session", "start", "--project", "demo", "--agent", "gemini", "--title", "消息", "--prompt", "say 好", "--wait", "-o", "json"));
  await cli("message", "send", "--to", started.session.session_id, "--message", "say 收到", "--wait");
  const { app, page } = await launch();
  await open(page, "消息");
  const card = page.getByRole("log", { name: "对话" }).locator(".msg.in");
  await expect(card).toContainText(/来自 .+ 的消息/);
  await expect(card).toContainText("say 收到");
  await snap(page, "session-message");
  await app.close();
});

test("a live ACP session shows its inline step checklist and focus while running, animates only on the compositor, and auto-collapses when all steps finish", async () => {
  const { app, page } = await launch();
  try {
    const longFocus = "检查现有动效与测试约束，并完整验证 Run HermeshKit tests and iOS Simulator UI tests 不在单行被截断";
    const prompt = [
      `focus ${longFocus}`,
      "steps 梳理历史归约=done|清理冗余工具=done|检查现有动效实现=in_progress|重写侧边栏光环=pending|运行桌面端基准验证=skipped",
      "sleep 6s",
      "steps 梳理历史归约=done|清理冗余工具=done|检查现有动效实现=done|重写侧边栏光环=done|运行桌面端基准验证=skipped",
      "say 全部优化已完成",
    ].join("\n");
    await cli("session", "start", "--project", "demo", "--agent", "gemini", "--title", "原生进展", "--prompt", prompt);
    await open(page, "原生进展");

    const log = page.getByRole("log", { name: "对话" });
    const todoCard = page.getByTestId("thread-todo-card");
    await expect(todoCard).toBeVisible({ timeout: 10_000 });

    // All 5 steps render directly inline in order with no fold toggle, highlighting active step 3/5:
    await expect(page.getByTestId("thread-todo-toggle")).toHaveCount(0);
    await expect(page.getByTestId("thread-todo-step-0")).toHaveAttribute("data-status", "completed");
    await expect(page.getByTestId("thread-todo-step-0")).toContainText("梳理历史归约");
    await expect(page.getByTestId("thread-todo-step-1")).toHaveAttribute("data-status", "completed");
    await expect(page.getByTestId("thread-todo-step-2")).toHaveAttribute("data-status", "in_progress");
    await expect(page.getByTestId("thread-todo-step-2")).toContainText("检查现有动效实现");
    await expect(page.getByTestId("thread-todo-step-2")).toContainText("3/5");
    await expect(page.getByTestId("thread-todo-step-3")).toHaveAttribute("data-status", "pending");
    await expect(page.getByTestId("thread-todo-step-3")).toContainText("重写侧边栏光环");
    await expect(page.getByTestId("thread-todo-step-4")).toHaveAttribute("data-status", "skipped");

    // Flows inline inside .dbody above the composer (never inside .cmp-zone), and never leaks raw update_steps tool rows:
    const inScrollFlow = await todoCard.evaluate((el) => !!el.closest(".dbody") && !el.closest(".cmp-zone"));
    expect(inScrollFlow).toBe(true);
    const todoMetrics = await todoCard.evaluate((el) => {
      const cs = getComputedStyle(el);
      const meta = getComputedStyle(el.querySelector(".th-todo-meta")!);
      const passive = getComputedStyle(el.querySelector(".th-todo-row-txt")!);
      return { padTop: cs.paddingTop, metaFont: meta.fontFamily, passiveSize: passive.fontSize };
    });
    expect(todoMetrics.padTop).toBe("13px");
    expect(todoMetrics.metaFont).not.toContain("Google Sans Code");
    expect(todoMetrics.passiveSize).toBe("14px");
    const [cardBox, cmpBox] = [(await todoCard.boundingBox())!, (await page.locator(".th-cmp").boundingBox())!];
    expect(cardBox.y + cardBox.height).toBeLessThanOrEqual(cmpBox.y);
    await expect(log).not.toContainText("update_steps");
    await expect(log).not.toContainText("Run update_steps");
    await expect(log).not.toContainText("update_focus");
    await expect(log).not.toContainText("使用了");

    // Inline working sub-focus displays native update_focus text with two-line clamp support:
    const working = page.getByTestId("thread-working");
    await expect(working).toContainText(longFocus);
    const clamp = await working.locator(".th-work-t").evaluate((el) => getComputedStyle(el).webkitLineClamp);
    expect(clamp).toBe("2");

    // Every animation inside the checklist spine runs strictly on the compositor (transform / opacity only):
    const animProps = await todoCard.evaluate((el) =>
      el.getAnimations({ subtree: true }).flatMap((a) =>
        [...new Set((a.effect as KeyframeEffect).getKeyframes().flatMap((k) => Object.keys(k)))].filter(
          (p) => !["offset", "computedOffset", "easing", "composite"].includes(p),
        ),
      ),
    );
    expect(animProps.length).toBeGreaterThan(0);
    for (const p of animProps) expect(p === "transform" || p === "opacity", `unexpected animated prop: ${p}`).toBe(true);

    // Once all steps complete/skip and the turn settles, the inline checklist auto-collapses:
    await expect(log).toContainText("全部优化已完成", { timeout: 15_000 });
    await expect(todoCard).toHaveCount(0);
  } finally {
    await app.close();
  }
});

test("steps that run together share a rail in the checklist, and what the session does, for how long and what it thinks stay on the working line under it", async () => {
  const { app, page } = await launch();
  try {
    const prompt = [
      "steps 检查原会话工作区=done|补齐内核单元测试=in_progress|补齐桌面端到端测试=in_progress|执行全链路验证=pending",
      "think 第一行：两步互不依赖。\\n第二行：分头补测试。",
      "sleep 6s",
      "focus 补齐桌面端到端测试",
      "sleep 4s",
      "steps 检查原会话工作区=done|补齐内核单元测试=failed|补齐桌面端到端测试=in_progress|执行全链路验证=pending",
      "sleep 4s",
      "steps 检查原会话工作区=done|补齐内核单元测试=done|补齐桌面端到端测试=done|执行全链路验证=done",
      "say 并行清单完成",
    ].join("\n");
    await cli("session", "start", "--project", "demo", "--agent", "gemini", "--title", "并行清单", "--prompt", prompt);
    await open(page, "并行清单");

    const log = page.getByRole("log", { name: "对话" });
    const todoCard = page.getByTestId("thread-todo-card");
    const step = (i: number) => page.getByTestId(`thread-todo-step-${i}`);
    const working = page.getByTestId("thread-working");
    await expect(todoCard).toBeVisible({ timeout: 10_000 });

    // The two steps in progress are drawn alike, each with its own number, joined by one rail and no line between them.
    await expect(step(1)).toHaveAttribute("data-status", "in_progress");
    await expect(step(2)).toHaveAttribute("data-status", "in_progress");
    await expect(step(0)).toHaveClass(/\bto-par\b/);
    await expect(step(1)).toHaveClass(/\bpar-first\b/);
    await expect(step(2)).toHaveClass(/\bpar-last\b/);
    await expect(step(3)).not.toHaveClass(/\bpar\b/);
    await expect(step(1)).toContainText("2/4");
    await expect(step(2)).toContainText("3/4");
    await expect(step(1)).toHaveAttribute("title", "并行");
    await expect(todoCard).not.toContainText("并行");
    await expect(todoCard.locator(".th-todo-run")).toHaveCount(2);
    const rail = await todoCard.evaluate((el) => {
      const [a, b] = [...el.querySelectorAll<HTMLElement>(".th-todo-node.par")];
      const band = (n: HTMLElement) => {
        const cs = getComputedStyle(n, "::before");
        const top = n.getBoundingClientRect().top + parseFloat(cs.top);
        return { top, bottom: top + parseFloat(cs.height), color: cs.backgroundColor };
      };
      return { a: band(a!), b: band(b!), line: getComputedStyle(a!, "::after").display };
    });
    expect(rail.a.color).not.toBe("rgba(0, 0, 0, 0)");
    expect(rail.b.color).toBe(rail.a.color);
    expect(Math.abs(rail.a.bottom - rail.b.top)).toBeLessThan(0.6);
    expect(rail.line).toBe("none");

    // The working line is the session's own, under the checklist: its words start where the steps start theirs.
    await expect(working).toHaveCount(1);
    await expect(todoCard.getByTestId("thread-working")).toHaveCount(0);
    const toggle = working.getByTestId("live-thinking-toggle");
    await expect(toggle).toContainText("思考中");
    await expect(working.getByTestId("live-thinking-body")).toContainText("分头补测试");
    const [cardBox, workBox] = [(await todoCard.boundingBox())!, (await working.boundingBox())!];
    expect(workBox.y).toBeGreaterThanOrEqual(cardBox.y + cardBox.height);
    const [stepText, workText] = [(await step(1).locator(".th-todo-main").boundingBox())!, (await toggle.boundingBox())!];
    expect(Math.abs(stepText.x - workText.x)).toBeLessThan(0.6);
    await snap(page, "session-todo-parallel");

    // Words that only repeat a step of the checklist: the plain word for working.
    await expect(working).toContainText("工作中");
    await expect(working).not.toContainText("补齐桌面端到端测试");
    await expect(step(2)).toHaveClass(/\bpar-last\b/);

    // A failed step and the step after it do not run together: no rail, and the failed one has no number.
    await expect(step(1)).toHaveAttribute("data-status", "failed");
    await expect(step(2)).toHaveAttribute("data-status", "in_progress");
    await expect(todoCard.locator(".th-todo-node.par, .th-todo-node.to-par")).toHaveCount(0);
    await expect(step(1)).not.toHaveAttribute("title", "并行");
    await expect(step(1).locator(".th-todo-meta")).toHaveCount(0);
    await expect(step(2)).toContainText("3/4");
    await snap(page, "session-todo-failed");

    await expect(log).toContainText("并行清单完成", { timeout: 15_000 });
    await expect(todoCard).toHaveCount(0);
  } finally {
    await app.close();
  }
});

for (const language of ["zh-Hans", "en"]) {
  test(`quota recovery continues the same session with the selected provider (${language})`, async () => {
    const en = language === "en";
    const title = en ? "Notification summaries" : "通知单行摘要";
    const started = JSON.parse(await cli("session", "start", "--project", "demo", "--agent", "gemini", "--title", title, "--prompt", "把 Mac 和 iPhone 的通知正文改成单行摘要。", "--wait", "-o", "json"));
    const id = started.session.session_id;
    await cli("session", "send", id, "--message", "把每一种通知做成示例，我逐条审核。");
    const { app, page } = await launch(fixture.socket, { systemLanguages: [language], dark: !en });
    try {
      await open(page, title);
      const card = page.getByRole("alert");
      await expect(card).toContainText(en ? "out of quota" : "额度已用完");
      await expect(card).not.toContainText("Individual quota reached.");
      await expect(card.getByTestId("failure-retry-btn")).toHaveCount(0);
      const input = page.getByTestId("thread-composer-input");
      const action = card.getByRole("button", { name: en ? "Try another agent" : "换个 Agent 再试" });
      const alternative = page.getByTestId("picker-model-scripted-fast");
      if (!en) {
        await snap(page, "mac-01-session");
        await card.getByRole("button", { name: "详情" }).click();
        await snap(page, "mac-02-details");
        await card.getByRole("button", { name: "详情" }).click();
      }
      await action.click();
      await expect(page.getByTestId("picker-provider-gemini")).toHaveCount(0);
      await expect(page.getByTestId("picker-provider-codex")).toHaveCount(0);
      await expect(alternative).toBeVisible();
      if (!en) await snap(page, "mac-03-picker", "disabled");
      await alternative.click();
      const dialog = page.getByRole("dialog");
      await expect(dialog).toBeVisible();
      if (!en) await snap(page, "mac-04-confirm", "disabled");
      await dialog.getByRole("button", { name: en ? "Cancel" : "取消" }).click();
      await input.fill("保留草稿");
      await expect(action).toBeVisible();
      await pickFrom(action, alternative);
      await dialog.getByRole("button", { name: en ? "Continue with Scripted Agent" : "用 Scripted Agent 继续" }).click();
      await expect(action).toHaveCount(0);
      await expect(page.getByTestId("model-picker-trigger")).toHaveText("Scripted Fast");
      await expect(page.getByRole("log")).toContainText(en ? "Continue the interrupted task." : "继续刚才中断的任务。");
      await expectWords(input, "保留草稿");
      await expect.poll(async () => JSON.parse(await cli("session", "get", id, "-o", "json")).session.status).toBe("idle");
      const resumed = JSON.parse(await cli("session", "get", id, "-o", "json")).session;
      expect(resumed.last_failure).toBeFalsy();
      expect(resumed.result).toContain(en ? "Acknowledged:" : "接着补齐通知示例");
      expect(await cli("session", "diff", id, "--turn", "1")).toContain("+kept");
      if (!en) await snap(page, "mac-06-resumed");
    } finally {
      await app.close();
    }
  });

  test(`network failure banner localizes and supports in-place retry and same-provider model switch (${language})`, async () => {
    const en = language === "en";
    const netTitle = en ? "Storage redesign retry" : "存储空间统计重试";
    const started = JSON.parse(await cli("session", "start", "--project", "demo", "--agent", "gemini", "--model", "gemini-3-pro", "--title", netTitle, "--prompt", "整理设置页存储空间统计并生成新版示例。", "-o", "json"));
    const netId = started.session.session_id;
    await expect.poll(async () => JSON.parse(await cli("session", "get", netId, "-o", "json")).session.last_failure?.kind).toBe("network");

    const { app, page } = await launch(fixture.socket, { systemLanguages: [language] });
    try {
      await open(page, netTitle);
      const log = page.getByRole("log");
      await expect(log).not.toContainText("There was a network issue connecting to the server");
      const card = page.getByRole("alert");
      await expect(card).toContainText(en ? "Gemini CLI lost network connection" : "Gemini CLI 无法连接网络");
      await card.getByRole("button", { name: en ? "Details" : "详情" }).click();
      await expect(card).toContainText("There was a network issue connecting to the server");
      await card.getByRole("button", { name: en ? "Details" : "详情" }).click();

      const retryBtn = card.getByTestId("failure-retry-btn");
      await expect(retryBtn).toHaveText(en ? "Retry" : "重试");
      const tryModelBtn = card.getByRole("button", { name: en ? "Try another model" : "换个模型再试" });
      await expect(tryModelBtn).toBeVisible();
      await tryModelBtn.click();
      await expect(page.getByTestId("picker-model-gemini-3-pro")).toHaveCount(0);
      await expect(page.getByTestId("picker-model-scripted-fast")).toBeVisible();
      await page.keyboard.press("Escape");

      const input = page.getByTestId("thread-composer-input");
      await input.fill("保留当前草稿");
      await retryBtn.click();
      await expect(card).toHaveCount(0);
      await expect(log).toContainText(en ? "Continue the interrupted task." : "继续刚才中断的任务。");
      await expectWords(input, "保留当前草稿");
      await expect.poll(async () => JSON.parse(await cli("session", "get", netId, "-o", "json")).session.status).toBe("idle");
      const resumedNet = JSON.parse(await cli("session", "get", netId, "-o", "json")).session;
      expect(resumedNet.last_failure).toBeFalsy();
      expect(await cli("session", "diff", netId, "--turn", "1")).toContain("+<h1>ok</h1>");

      await page.getByTestId("nav-new-thread").click();
      const panel = page.getByTestId("model-traits-popover");
      await pickFrom(page.getByTestId("model-picker-trigger"), panel.getByTestId("picker-model-scripted-pro"));
      await input.fill("write kept.txt 1\nfail dial tcp: i/o timeout");
      await input.press("Enter");
      const swCard = page.getByRole("alert");
      await expect(swCard).toContainText(en ? "scripted lost network connection" : "scripted 无法连接网络", { timeout: 15_000 });
      const swTryModel = swCard.getByRole("button", { name: en ? "Try another model" : "换个模型再试" });
      await swTryModel.click();
      await expect(page.getByTestId("picker-model-scripted-pro")).toHaveCount(0);
      const fastModel = page.getByTestId("picker-model-scripted-fast");
      await expect(fastModel).toBeVisible();
      await fastModel.click();
      await expect(page.getByRole("dialog")).toHaveCount(0);
      await expect(swCard).toHaveCount(0);
      await expect(page.getByTestId("model-picker-trigger")).toHaveText("Scripted Fast");
      await expect(page.getByRole("log")).toContainText(en ? "Continue the interrupted task." : "继续刚才中断的任务。");
    } finally {
      await app.close();
    }
  });
}

test("quota recovery only offers a retry when another Agent is available on the session machine", async () => {
  const title = "单 Agent 通知示例";
  const started = JSON.parse(await cli("session", "start", "--project", "work-mac/billing", "--agent", "gemini", "--title", title, "--prompt", "把 Mac 和 iPhone 的通知正文改成单行摘要。", "--wait", "-o", "json"));
  await cli("session", "send", started.session.session_id, "--message", "把每一种通知做成示例，我逐条审核。");
  const { app, page } = await launch(fixture.socket, { dark: true });
  try {
    await open(page, title);
    const card = page.getByRole("alert");
    await expect(card).toContainText("Gemini CLI 的额度已用完");
    // Open the composer's catalog to wait for discovery on work-mac.
    await page.getByTestId("model-picker-trigger").click();
    await expect(page.getByTestId("picker-provider-gemini")).toBeVisible();
    await page.keyboard.press("Escape");
    await expect(card.getByRole("button", { name: "换个 Agent 再试" })).toHaveCount(0);
    await snap(page, "mac-05-single");
  } finally {
    await app.close();
  }
});

test("switching across providers in an active session uses agent tabs and switches with undo toast", async () => {
  const { app, page } = await launch();
  try {
    const pickAgentModel = async (openBtn: Locator, panel: Locator, providerId: string, modelSlug: string) => {
      const switcher = panel.getByTestId("model-agent-switcher");
      const tab = panel.getByTestId(`model-tab-${providerId}`);
      const item = panel.getByTestId(`picker-model-${modelSlug}`);
      for (let tries = 0; ; tries++) {
        if (!(await panel.isVisible())) await openBtn.click();
        try {
          if (await switcher.isVisible()) {
            if ((await switcher.getAttribute("aria-expanded")) !== "true") await switcher.click({ timeout: 3000 });
            await tab.click({ timeout: 3000 });
          }
          await item.click({ timeout: 3000 });
          return;
        } catch (e) {
          if (tries >= 5) throw e;
        }
      }
    };

    // 1. In a brand-new session, the model panel uses an inline agent switcher and switching needs no confirmation or toast.
    await page.getByTestId("nav-new-thread").click();
    const bar = page.getByTestId("composer-bar");
    const modelBtn = bar.getByRole("button", { name: "模型" });
    const panel = page.getByTestId("model-traits-popover");
    const toast = page.locator(".toast");

    await modelBtn.click();
    const switcher = panel.getByTestId("model-agent-switcher");
    await expect(switcher).toBeVisible();
    await expect(switcher).toContainText("Scripted Agent");
    await expect(panel.getByTestId("picker-provider-gemini")).toHaveCount(0);
    await switcher.click();
    await expect(panel.getByTestId("model-tabs")).toBeVisible();
    await expect(panel.getByTestId("model-tab-scripted")).toHaveAttribute("aria-selected", "true");
    await panel.getByTestId("model-tab-gemini").click();
    await expect(switcher).toContainText("Gemini CLI");
    await expect(panel.getByTestId("picker-provider-scripted")).toHaveCount(0);
    await panel.getByTestId("picker-model-gemini-3-pro").click();
    await expect(page.getByRole("dialog")).toHaveCount(0);
    await expect(toast).toHaveCount(0);
    await expect(page.getByTestId("model-picker-trigger")).toHaveText("Gemini 3 Pro");

    await pickAgentModel(modelBtn, panel, "scripted", "scripted-fast");
    await expect(page.getByRole("dialog")).toHaveCount(0);
    await expect(page.getByTestId("model-picker-trigger")).toHaveText("Scripted Fast");

    // 2. Start Turn 1 on Scripted Agent, then switch to Gemini CLI in the active session:
    const input = page.getByTestId("thread-composer-input");
    await input.fill("say 第一轮由Scripted完成");
    await input.press("Enter");
    const log = page.getByRole("log", { name: "对话" });
    await expect(log).toContainText("第一轮由Scripted完成", { timeout: 15_000 });

    // Same-provider model switch (Scripted Fast -> Scripted Pro): no dialog and no provider-switch toast.
    await pickAgentModel(modelBtn, panel, "scripted", "scripted-pro");
    await expect(page.getByRole("dialog")).toHaveCount(0);
    await expect(page.getByTestId("model-picker-trigger")).toHaveText("Scripted Pro");

    // Cross-provider switch without background tasks (Scripted Agent -> Gemini CLI):
    // switches immediately without top confirm sheet and offers undo in a toast.
    await pickAgentModel(modelBtn, panel, "gemini", "gemini-3-pro");
    await expect(page.getByRole("dialog")).toHaveCount(0);
    await expect(page.getByTestId("model-picker-trigger")).toHaveText("Gemini 3 Pro");
    await expect(toast).toContainText("已切换到 Gemini CLI，下一条消息会摘要交接 Scripted Agent 的对话");
    await toast.getByRole("button", { name: "撤销" }).click();
    await expect(page.getByTestId("model-picker-trigger")).toHaveText("Scripted Pro");

    // Switching away to New Session before clicking Undo must not mutate the new screen's model selection.
    await pickAgentModel(modelBtn, panel, "gemini", "gemini-3-pro");
    await expect(toast).toContainText("已切换到 Gemini CLI");
    await page.getByTestId("nav-new-thread").click();
    await expect(page.getByTestId("model-picker-trigger")).toHaveText("Scripted Fast");
    await toast.getByRole("button", { name: "撤销" }).click();
    await expect(page.getByTestId("model-picker-trigger")).toHaveText("Scripted Fast");

    // Reopen the active session: it kept Gemini 3 Pro (undo on another route was ignored), and
    // reverting manually back to still-bound Scripted Agent before sending needs no dialog or toast.
    await (await sessionList(page)).getByText(/第一轮由Scripted完成/).first().click();
    await expect(page.getByTestId("model-picker-trigger")).toHaveText("Gemini 3 Pro");
    await pickAgentModel(modelBtn, panel, "scripted", "scripted-fast");
    await expect(page.getByRole("dialog")).toHaveCount(0);
    await expect(page.getByTestId("model-picker-trigger")).toHaveText("Scripted Fast");

    // Switch to Gemini CLI again and send Turn 2 end-to-end with handoff!
    await pickAgentModel(modelBtn, panel, "gemini", "gemini-3-pro");
    await expect(page.getByRole("dialog")).toHaveCount(0);
    await input.fill("stream 第二轮由Gemini接手完成");
    await input.press("Enter");
    await expect(log.locator(".am").filter({ hasText: "第二轮由Gemini接手完成" })).toBeVisible({ timeout: 15_000 });

    // Once Turn 2 has run on Gemini CLI, switching back to Scripted Agent switches immediately with toast + undo!
    await pickAgentModel(modelBtn, panel, "scripted", "scripted-fast");
    await expect(page.getByRole("dialog")).toHaveCount(0);
    await expect(page.getByTestId("model-picker-trigger")).toHaveText("Scripted Fast");
    await expect(toast).toContainText("已切换到 Scripted Agent，下一条消息会摘要交接 Gemini CLI 的对话");
    await toast.getByRole("button", { name: "撤销" }).click();
    await expect(page.getByTestId("model-picker-trigger")).toHaveText("Gemini 3 Pro");
  } finally {
    await app.close();
  }
});

test("switching models between turns draws a minimalist divider between the records and coalesces idle multi-clicks", async () => {
  const { app, page } = await launch();
  try {
    await page.getByTestId("nav-new-thread").click();
    const bar = page.getByTestId("composer-bar");
    const modelBtn = bar.getByRole("button", { name: "模型" });
    const panel = page.getByTestId("model-traits-popover");
    await pickFrom(modelBtn, panel.getByTestId("picker-model-scripted-fast"));

    const input = page.getByTestId("thread-composer-input");
    const log = page.getByRole("log", { name: "对话" });

    // Turn 1 on Scripted Fast: no switch divider yet.
    await input.fill("say 第一轮快速定位");
    await input.press("Enter");
    const reply1 = log.locator(".am").filter({ hasText: "第一轮快速定位" });
    await expect(reply1).toBeVisible({ timeout: 15_000 });
    await expect(log.getByTestId("model-switch-line")).toHaveCount(0);

    // Multi-click while idle (Pro -> Fast -> Pro): coalesces into a single divider before Turn 2's prompt bubble.
    await pickFrom(modelBtn, panel.getByTestId("picker-model-scripted-pro"));
    await pickFrom(modelBtn, panel.getByTestId("picker-model-scripted-fast"));
    await pickFrom(modelBtn, panel.getByTestId("picker-model-scripted-pro"));
    await input.fill("say 第二轮深度重构");
    await input.press("Enter");
    const reply2 = log.locator(".am").filter({ hasText: "第二轮深度重构" });
    await expect(reply2).toBeVisible({ timeout: 15_000 });

    const dividers = log.getByTestId("model-switch-line");
    await expect(dividers).toHaveCount(1);
    await expect(dividers.first()).toContainText("Scripted Fast");
    await expect(dividers.first()).toContainText("Scripted Pro");

    const r1Box = (await reply1.boundingBox())!;
    const sw1Box = (await dividers.first().boundingBox())!;
    const u2Box = (await log.locator(".um").nth(1).boundingBox())!;
    expect(sw1Box.y).toBeGreaterThan(r1Box.y);
    expect(sw1Box.y).toBeLessThan(u2Box.y);

    // Cross-provider switch (Scripted Pro -> Gemini 3 Pro) draws both provider names on the divider before Turn 3.
    await modelBtn.click();
    await panel.getByTestId("model-agent-switcher").click();
    await panel.getByTestId("model-tab-gemini").click();
    await panel.getByTestId("picker-model-gemini-3-pro").click();
    await expect(page.getByRole("dialog")).toHaveCount(0);
    await expect(page.getByTestId("model-picker-trigger")).toHaveText("Gemini 3 Pro");
    await input.fill("say 第三轮跨Agent接手");
    await input.press("Enter");
    await expect(log.locator(".am").filter({ hasText: "第三轮跨Agent接手" })).toBeVisible({ timeout: 15_000 });

    await expect(dividers).toHaveCount(2);
    await expect(dividers.nth(1)).toContainText("Scripted Agent · Scripted Pro");
    await expect(dividers.nth(1)).toContainText("Gemini CLI · Gemini 3 Pro");
  } finally {
    await app.close();
  }
});

test("live chain-of-thought peeks three lines while thinking, expands on click, and disappears when thinking ends", async () => {
  const { app, page } = await launch();
  try {
    const prompt = [
      "think 第一行：检查 SubscribeSession 断线重连序列号。\\n第二行：确认 EventReasoningDelta 实时推送。\\n第三行：验证超过三行时顶部渐隐遮罩。\\n第四行：验证点击展开后显示完整推理内容。\\n第五行：验证思考结束后底部思维链立即消失。",
      "sleep 5s",
      "say 思考完成，这是最终答复",
    ].join("\n");
    await cli("session", "start", "--project", "demo", "--agent", "gemini", "--title", "实时思维链", "--prompt", prompt);
    await open(page, "实时思维链");

    const log = page.getByRole("log", { name: "对话" });
    const toggle = page.getByTestId("live-thinking-toggle");
    const body = page.getByTestId("live-thinking-body");

    await expect(toggle).toBeVisible({ timeout: 10_000 });
    await expect(toggle).toContainText("思考中");
    await expect(toggle).toHaveAttribute("aria-expanded", "false");
    await expect(body).toBeVisible();
    await expect(body).toHaveClass(/\bover\b/);
    await expect(body).not.toHaveClass(/\bopen\b/);

    const collapsedHeight = (await body.boundingBox())!.height;
    expect(collapsedHeight).toBeLessThanOrEqual(62);

    // Clicking expands inline to full scrollable reasoning text.
    await toggle.click();
    await expect(toggle).toHaveAttribute("aria-expanded", "true");
    await expect(body).toHaveClass(/\bopen\b/);
    await expect(body).toContainText("第一行：检查 SubscribeSession 断线重连序列号。");
    await expect(body).toContainText("第五行：验证思考结束后底部思维链立即消失。");
    const expandedHeight = (await body.boundingBox())!.height;
    expect(expandedHeight).toBeGreaterThan(collapsedHeight + 20);

    // Once thinking ends and the reply arrives, the live thinking view disappears with no leftover reasoning row.
    await expect(log).toContainText("思考完成，这是最终答复", { timeout: 15_000 });
    await expect(toggle).toHaveCount(0);
    await expect(body).toHaveCount(0);
    await expect(log.locator(".am")).toHaveCount(1);
    await expect(log.locator(".am")).not.toContainText("第一行：检查 SubscribeSession 断线重连序列号。");
  } finally {
    await app.close();
  }
});

test("in-place branch picker disables non-current branches while a session works in the folder and re-enables them once idle", async () => {
  const { app, page } = await launch();
  try {
    await page.getByTestId("nav-new-thread").click();
    await pickFrom(page.getByRole("button", { name: "环境" }), page.getByTestId("machine-item-owner-mac"));
    await pickFrom(page.getByRole("button", { name: "项目" }), page.getByTestId("project-item-live"));
    await expect(page.getByTestId("launch-worktree")).toHaveText("当前目录");
    await expect(page.getByTestId("branch-trigger")).toHaveText("feature/card");

    const panel = page.getByTestId("branch-panel");
    await page.getByRole("button", { name: "在哪个分支上工作" }).click();
    await expect(panel.getByTestId("branch-item-feature/card")).toBeEnabled();
    await expect(panel.getByTestId("branch-item-main")).toBeEnabled();
    await page.keyboard.press("Escape");

    // Preselect main while idle, then start an in-place session: the composer snaps back to feature/card and locks switching.
    await page.getByRole("button", { name: "在哪个分支上工作" }).click();
    await panel.getByTestId("branch-item-main").click();
    await expect(page.getByTestId("branch-trigger")).toHaveText("main");

    await cli("session", "start", "--project", "live", "--agent", "gemini", "--title", "移动端选区定位偏移", "--prompt", "sleep 5s\nsay 就地完成");
    await expect(page.getByTestId("branch-trigger")).toHaveText("feature/card");

    await page.getByRole("button", { name: "在哪个分支上工作" }).click();
    await expect(panel.getByTestId("branch-switch-note")).toContainText("「移动端选区定位偏移」正在此目录工作");
    await expect(panel.getByTestId("branch-item-feature/card")).toBeEnabled();
    await expect(panel.getByTestId("branch-item-main")).toBeDisabled();

    // Once the running in-place session finishes, switching branches unlocks automatically.
    await expect(panel.getByTestId("branch-item-main")).toBeEnabled({ timeout: 15_000 });
    await expect(panel.getByTestId("branch-switch-note")).toHaveCount(0);
    await page.keyboard.press("Escape");
  } finally {
    await app.close();
  }
});

test("a conversation on a machine gone offline says why: one read before shows with a line under it, one never read says so instead of a blank page", async () => {
  test.skip(onWindows, "it stops the other machine by its process group");
  const { app, page } = await launch();
  await open(page, "在另一台 Mac 上");
  const log = page.getByRole("log", { name: "对话" });
  await expect(log).toContainText("在那边");
  await open(page, "写 hello");
  process.kill(-fixture.otherMac, "SIGTERM");
  // Read before: what was read shows, and a line says it is what was last read.
  await open(page, "在另一台 Mac 上");
  await expect(log).toContainText("在那边");
  await expect(page.getByText("work-mac 离线了，这里是上次读到的内容。", { exact: true })).toBeVisible({ timeout: 60_000 });
  await snap(page, "session-machine-offline-kept");
  // Never read: the page says why it is empty, not a blank page or a wait for good.
  await open(page, "也在另一台 Mac 上");
  await expect(page.getByText("work-mac 离线了", { exact: true })).toBeVisible();
  await expect(page.getByText(/^这个任务的内容保存在那个环境里，连上后会自动显示。.*还在线。$/)).toBeVisible();
  await snap(page, "session-machine-offline");
  // The overview says it as the iPhone does: offline, when it was last seen, no raw error.
  await page.getByRole("button", { name: /^概览/ }).click();
  const warn = page.locator(".ov-warn");
  await expect(warn).toContainText("work-mac 离线了，它上面的任务暂时看不到");
  await expect(warn).toContainText("还在线 · 连上后会自动补上");
  await app.close();
});
