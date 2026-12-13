import { expect, test } from "@playwright/test";
import { fixture, launch, pickFrom, snap } from "./app";

// Her's page (docs/her-panel-demo.html), as the owner uses it, against her itself with her-mock as its model. Run by
// TestDesktopHerPage, which needs her built. One story: Her is turned on on work-mac, with Tencent Cloud's Token
// Plan (her-mock in its place) connected as she asks; her avatar opens her page beside the conversation.
// Under Abilities, her built-in skill is turned off and on and its page shows its SKILL.md; web search is switched
// off, which its card says, and on again; Her is let control browsers and a site is set apart. Under Settings, the
// Model page lists the plan connected, which opens its models, and a service of the owner's own, removed from its
// page; her Environment page opens the storage of her data.
// Every page has its way back to her page.

test("Her's page: its tabs, and the pages its cards and rows open beside the conversation", async () => {
  test.setTimeout(240_000);
  const { app, page } = await launch(fixture.socket, {});
  await page.locator(".side-nav").getByRole("button", { name: /^Her/ }).click();
  const choices = page.getByRole("list", { name: "选择 Her 在哪里运行" });
  await choices.getByRole("listitem").filter({ hasText: "work-mac" }).getByRole("button", { name: "开启 Her" }).click({ timeout: 60_000 });
  const log = page.getByRole("log", { name: "对话" });
  await expect(log.getByText(/^你好，我是 .+，在 work-mac 上为你做事。开始之前，我需要接上一个模型/)).toBeVisible({ timeout: 120_000 });
  await log.getByRole("group", { name: "接入方式" }).getByRole("button", { name: "接入 Token Plan" }).click();
  await log.getByRole("group", { name: "Token Plan" }).getByRole("button", { name: "腾讯云 Token Plan" }).click();
  await log.getByLabel("腾讯云 Token Plan 的 API Key").fill("sk-e2e-plan-key");
  await log.getByRole("button", { name: "保存" }).click();
  await expect(log).toContainText("已接上 腾讯云 Token Plan", { timeout: 60_000 });

  // Inline action-permissions card right below Her's greeting; no status bar pills under the composer.
  const inlineCaps = page.getByTestId("her-inline-caps");
  await expect(inlineCaps).toBeVisible({ timeout: 30_000 });
  await expect(inlineCaps).toContainText("行动权限与本机能力");
  await expect(page.getByTestId("her-composer-meta")).toHaveCount(0);
  expect((await page.locator(".her .cmp").boundingBox())!.height).toBeLessThan(50);
  await inlineCaps.getByRole("button", { name: "先开始聊" }).click();
  await expect(inlineCaps).toBeHidden();

  const herPage = page.getByRole("complementary", { name: "助手设置" });
  await page.getByTestId("her-avatar").click();
  await expect(herPage.getByRole("tab", { name: "工作" })).toHaveAttribute("aria-selected", "true");

  // Skills: her built-in skill-creator, turned off and on here, and its page with its files.
  await herPage.getByRole("tab", { name: "能力" }).click();
  await herPage.getByTestId("her-skills").click();
  const skills = page.getByTestId("her-skills-page");
  const creator = skills.getByTestId("her-skill-skill-creator");
  await expect(creator).toBeVisible({ timeout: 30_000 });
  await expect(skills).toContainText("还没有自己的技能");
  await expect(skills).toContainText("内置");
  await snap(page, "her-page-skills");
  const toggle = skills.getByTestId("her-skill-switch-skill-creator");
  await expect(toggle).toHaveAttribute("aria-checked", "true");
  await toggle.click();
  await expect(toggle).toHaveAttribute("aria-checked", "false", { timeout: 30_000 });
  await expect(creator).toContainText("已停用");
  await creator.locator(".hp-open").click();
  const skill = page.getByTestId("her-skill-page");
  await expect(skill).toContainText("/skill:skill-creator", { timeout: 30_000 });
  await expect(skill).toContainText("Her 内置");
  await expect(skill).toContainText("只能手动调用");
  await skill.getByRole("button", { name: /^SKILL\.md/ }).click();
  await expect(skill.locator(".hp-file")).toContainText("name: skill-creator", { timeout: 30_000 });
  await snap(page, "her-page-skill");
  const on = skill.getByTestId("her-skill-on");
  await expect(on).toHaveAttribute("aria-checked", "false");
  await on.click();
  await expect(on).toHaveAttribute("aria-checked", "true", { timeout: 30_000 });
  await skill.getByRole("button", { name: "返回" }).click();
  await expect(toggle).toHaveAttribute("aria-checked", "true");
  await skills.getByRole("button", { name: "返回" }).click();

  // Web search: its card says how it stands; switched off on its page, the card says so, and on again.
  const searchCard = herPage.getByTestId("her-search");
  await expect(searchCard).toHaveAttribute("aria-label", "联网搜索，已开启", { timeout: 30_000 });
  await searchCard.click();
  const search = page.getByTestId("her-search-page");
  const master = search.getByTestId("her-search-on");
  await expect(master).toHaveAttribute("aria-checked", "true", { timeout: 30_000 });
  await expect(search).toContainText("搜索服务");
  await snap(page, "her-page-search");
  await master.click();
  await expect(page.getByText("联网搜索已关闭")).toBeVisible({ timeout: 30_000 });
  await expect(master).toHaveAttribute("aria-checked", "false");
  await search.getByRole("button", { name: "返回" }).click();
  await expect(searchCard).toHaveAttribute("aria-label", "联网搜索，已关闭", { timeout: 30_000 });
  await searchCard.click();
  await master.click();
  await expect(master).toHaveAttribute("aria-checked", "true", { timeout: 30_000 });
  await search.getByRole("button", { name: "返回" }).click();

  // The browsers: work-mac has no window of its own, so Her controls none until she is let; then the owner's
  // Chrome as it stands, and a site set apart from All Sites.
  const browserCard = herPage.getByTestId("her-browser");
  await expect(browserCard).toHaveAttribute("aria-label", "浏览器，已关闭", { timeout: 30_000 });
  await browserCard.click();
  const browser = page.getByTestId("her-browser-page");
  const control = browser.getByTestId("her-browser-on");
  await expect(control).toHaveAttribute("aria-checked", "false", { timeout: 30_000 });
  await expect(browser).toContainText("开启后，Her 可以打开网页并协助你完成浏览与页面操作。");
  await expect(browser).not.toContainText("你的浏览器");
  await expect(browser).not.toContainText("网站权限");
  await control.click();
  await expect(control).toHaveAttribute("aria-checked", "true", { timeout: 30_000 });
  await expect(browser).not.toContainText("开启后，Her 可以打开网页并协助你完成浏览与页面操作。");
  await expect(browser).toContainText("默认浏览器");
  await expect(browser).not.toContainText("点击可切换默认");
  await expect(browser).toContainText("你的浏览器");
  await browser.getByRole("button", { name: "去连接…" }).click();
  const chromeDialog = page.getByTestId("her-chrome-connect");
  await expect(chromeDialog).toBeVisible();
  await chromeDialog.getByRole("button", { name: "稍后再说" }).click();
  await expect(chromeDialog).toBeHidden();
  await expect(browser).toContainText("按网站设置");
  await browser.getByTestId("her-browser-site").fill("example.com");
  await browser.getByTestId("her-browser-site-add").click();
  await expect(page.getByText("example.com: 打开和操作")).toBeVisible({ timeout: 30_000 });
  await expect(browser).toContainText("example.com");
  const paths = browser.getByTestId("her-browser-paths");
  await paths.getByRole("textbox").fill("reports.example.com");
  await paths.getByRole("button", { name: "开启学习" }).click();
  await expect(paths).toContainText("https://reports.example.com");
  await paths.getByRole("button", { name: "暂停" }).click();
  await expect(paths).toContainText("已暂停");
  await paths.getByRole("button", { name: "继续学习" }).click();
  await expect(paths).not.toContainText("已暂停");
  await paths.getByRole("button", { name: "忘记" }).click();
  await expect(paths).not.toContainText("reports.example.com");
  await expect(browser.getByTestId("her-browser-all-sites")).toHaveValue("ask");
  await snap(page, "her-page-browser");
  await browser.getByRole("button", { name: "返回" }).click();
  await expect(browserCard).toHaveAttribute("aria-label", "浏览器，已开启", { timeout: 30_000 });

  // Settings: the Model page, with the providers she has, each opening its models, and her thinking forced off by
  // default on models that offer it, asking for confirmation before turning thinking on.
  await herPage.getByRole("tab", { name: "设置" }).click();
  await herPage.getByTestId("her-model-page").click();
  const models = page.getByTestId("her-models-page");
  await expect(models).toContainText("使用订阅");
  await expect(models).toContainText("API 与自定义服务");
  await expect(models).not.toContainText("撤回第三方 AI 共享授权");
  await expect(models).not.toContainText("Revoke Third-Party AI Sharing");
  await expect(models.getByTestId("her-chatgpt-sign-in")).toBeVisible();
  const modelButton = models.locator(".bmodel").getByRole("button", { name: "模型", exact: true });
  await modelButton.click();
  await page.getByRole("menuitemradio", { name: /^Hy3/ }).click();
  const thinkingButton = models.locator(".bmodel").getByRole("button", { name: "思考强度", exact: true });
  await expect(thinkingButton).toHaveText("不思考", { timeout: 30_000 });
  await thinkingButton.click();
  await page.getByRole("menuitemradio", { name: "高", exact: true }).click();
  const confirmThinking = page.getByRole("dialog", { name: "开启思维链？" });
  await expect(confirmThinking).toContainText("为了获得更好的效果和更快的响应，不建议开启思维链。");
  await confirmThinking.getByRole("button", { name: "取消" }).click();
  await expect(confirmThinking).toBeHidden();
  await expect(thinkingButton).toHaveText("不思考");
  await thinkingButton.click();
  await page.getByRole("menuitemradio", { name: "高", exact: true }).click();
  await expect(confirmThinking).toBeVisible();
  await confirmThinking.getByRole("button", { name: "仍然开启" }).click();
  await expect(confirmThinking).toBeHidden();
  await expect(thinkingButton).toHaveText("高", { timeout: 30_000 });
  await thinkingButton.click();
  await page.getByRole("menuitemradio", { name: "不思考", exact: true }).click();
  await expect(page.getByRole("dialog", { name: "开启思维链？" })).toHaveCount(0);
  await expect(thinkingButton).toHaveText("不思考", { timeout: 30_000 });
  await modelButton.click();
  await page.getByRole("menuitemradio", { name: /^Auto/ }).click();
  await expect(thinkingButton).toHaveCount(0);
  const provider = models.getByTestId("her-provider-tencent-token-plan");
  await expect(provider).toContainText("腾讯云 Token Plan", { timeout: 30_000 });
  await snap(page, "her-page-model");
  await provider.click();
  const providerPage = page.getByTestId("her-provider-page");
  await expect(providerPage.locator('[data-testid^="her-model-shown-"]').first()).toBeVisible({ timeout: 30_000 });
  await snap(page, "her-page-provider");
  await providerPage.getByRole("button", { name: "返回" }).click();
  // A service of the owner's own in work-mac's models.toml, added by its address with no key yet: listed by its host
  // under API and custom services; its page offers its key, and removes it altogether (providers/remove).
  const custom = models.getByTestId("her-provider-acme");
  await expect(custom).toContainText(`Acme Gateway${new URL(fixture.modelService!).host}`);
  await custom.click();
  await expect(providerPage.getByRole("button", { name: "设置密钥…" })).toBeVisible();
  await providerPage.getByTestId("her-provider-remove").click();
  const removing = page.getByRole("dialog", { name: "移除 Acme Gateway？" });
  await expect(removing).toContainText("移除后它的模型从菜单里消失，保存的密钥一并删除。");
  await removing.getByRole("button", { name: "移除" }).click();
  await expect(custom).toBeHidden({ timeout: 30_000 });
  await models.getByRole("button", { name: "返回" }).click();

  // Her environment, and the storage of her data there.
  await herPage.getByTestId("her-environment").click();
  const env = page.getByTestId("her-environment-page");
  await expect(env).toContainText("运行在");
  await expect(env.getByTestId("her-console")).toHaveText("管理当前配置");
  await expect(env.getByTestId("her-turn-off")).toBeVisible();
  await env.getByTestId("her-storage").click();
  const storage = page.getByTestId("her-storage-page");
  await expect(storage).toContainText("存放内容", { timeout: 30_000 });
  await expect(storage).toContainText("这个文件夹是 Her 的助手、对话、记忆和产出文件的唯一一份");
  await snap(page, "her-page-storage");
  await storage.getByRole("button", { name: "返回" }).click();
  await env.getByRole("button", { name: "返回" }).click();
  await expect(herPage.getByRole("tab", { name: "设置" })).toHaveAttribute("aria-selected", "true");
  await herPage.getByRole("button", { name: "关闭" }).click();
  await expect(herPage).toBeHidden();

  // Approval banner upgrades: 1-click Full Access + auto-approve on command approval, then All Sites Full Access on site approval.
  const composer = page.getByRole("textbox", { name: "消息" });
  await composer.fill("[[mock:bash:touch 批准.txt]] 建个文件");
  await composer.press("Enter");
  const cmdApproval = page.getByRole("region", { name: "等你批准" });
  await expect(cmdApproval).toContainText("touch 批准.txt", { timeout: 60_000 });
  await cmdApproval.getByTestId("her-approval-full-access").click();
  const accessDialog = page.getByRole("dialog", { name: /完全访问/ });
  await expect(accessDialog).toContainText("开启后将同时自动批准当前等待你确认的操作。");
  await expect(accessDialog.getByTestId("her-access-confirm")).toHaveText("开启完全访问并放行");
  await accessDialog.getByTestId("her-access-confirm").click();
  await expect(cmdApproval).toBeHidden({ timeout: 30_000 });
  await page.getByTestId("her-avatar").click();
  await herPage.getByRole("tab", { name: "设置" }).click();
  await expect(herPage.getByRole("button", { name: "权限模式" })).toContainText("完全访问", { timeout: 30_000 });
  await herPage.getByRole("button", { name: "关闭" }).click();
  await expect(herPage).toBeHidden();

  // A failed scheduled task: no dot on Her's avatar; the warning dot lives on Scheduled Tasks and clears once
  // the owner opens the failed run, where Run Again and Ask Her to Check are right at hand.
  await composer.fill("[[mock:routine:早报检查|0 8 * * *|fail]] 建个早报检查");
  await composer.press("Enter");
  await expect(log.getByRole("button", { name: /已创建定时任务「早报检查」/ })).toBeVisible({ timeout: 60_000 });
  await page.getByTestId("her-avatar").click();
  await herPage.getByRole("tab", { name: "工作" }).click();
  await herPage.getByTestId("her-routines").click();
  const routines = page.getByRole("complementary", { name: "定时任务" });
  await routines.locator(".rtn-row").filter({ hasText: "早报检查" }).click();
  await routines.getByRole("button", { name: "立即运行" }).click();
  await expect(routines.locator(".rtn-runrow").filter({ hasText: "没做成" })).toHaveCount(1, { timeout: 60_000 });
  await routines.getByRole("button", { name: "返回" }).click();
  await expect(routines.locator(".rtn-row").filter({ hasText: "早报检查" }).locator(".rtn-d.warn .hp-dot")).toBeVisible();
  await routines.getByRole("button", { name: "返回" }).click();
  await expect(page.getByTestId("her-avatar")).toHaveAttribute("aria-label", "助手设置");
  await expect(page.getByTestId("her-avatar").locator(".her-id-dot")).toHaveCount(0);
  await expect(herPage.getByTestId("her-routines")).toHaveAttribute("aria-label", "定时任务，上次没做成");
  await expect(herPage.getByTestId("her-routines").locator(".hp-dot")).toBeVisible();
  await herPage.getByRole("tab", { name: "设置" }).click();
  await expect(herPage.getByRole("tab", { name: "工作" }).locator(".hp-dot")).toBeVisible();
  await herPage.getByRole("tab", { name: "工作" }).click();
  await herPage.getByTestId("her-routines").click();
  await routines.locator(".rtn-row").filter({ hasText: "早报检查" }).click();
  await routines.locator(".rtn-runrow").filter({ hasText: "没做成" }).first().click();
  await expect(routines.getByTestId("routine-run-retry")).toBeVisible({ timeout: 30_000 });
  await expect(routines.getByTestId("routine-run-ask")).toBeVisible();
  // Viewing the failed run clears the dot on the list row, card, and Work tab immediately.
  await routines.getByRole("button", { name: "返回" }).click();
  await routines.getByRole("button", { name: "返回" }).click();
  await expect(routines.locator(".rtn-row").filter({ hasText: "早报检查" }).locator(".rtn-d.warn")).toHaveCount(0);
  await routines.getByRole("button", { name: "返回" }).click();
  await expect(herPage.getByTestId("her-routines")).toHaveAttribute("aria-label", "定时任务");
  await expect(herPage.getByTestId("her-routines").locator(".hp-dot")).toHaveCount(0);
  await herPage.getByRole("tab", { name: "设置" }).click();
  await expect(herPage.getByRole("tab", { name: "工作" }).locator(".hp-dot")).toHaveCount(0);
  await herPage.getByRole("tab", { name: "工作" }).click();
  // Run Again from the failed run triggers a fresh run; when that fails too, the dot returns for the new failure.
  await herPage.getByTestId("her-routines").click();
  await routines.locator(".rtn-row").filter({ hasText: "早报检查" }).click();
  await routines.locator(".rtn-runrow").filter({ hasText: "没做成" }).first().click();
  await routines.getByTestId("routine-run-retry").click();
  await expect(routines.locator(".rtn-runrow").filter({ hasText: "没做成" })).toHaveCount(2, { timeout: 60_000 });
  await routines.getByRole("button", { name: "返回" }).click();
  await expect(routines.locator(".rtn-row").filter({ hasText: "早报检查" }).locator(".rtn-d.warn .hp-dot")).toBeVisible();
  await routines.locator(".rtn-row").filter({ hasText: "早报检查" }).click();
  await routines.locator(".rtn-runrow").filter({ hasText: "没做成" }).first().click();
  await routines.getByTestId("routine-run-ask").click();
  await expect(routines).toBeHidden();
  await expect(composer).toContainText("定时任务「早报检查」上次没做成");
  await composer.fill("");
  await page.getByTestId("her-avatar").click();
  await herPage.getByTestId("her-routines").click();
  await routines.locator(".rtn-row").filter({ hasText: "早报检查" }).click();
  await routines.getByRole("button", { name: "删除" }).click();
  await page.getByRole("dialog", { name: "删除定时任务「早报检查」？" }).getByRole("button", { name: "删除" }).click();
  await expect(routines).toContainText("还没有定时任务", { timeout: 30_000 });
  await routines.getByRole("button", { name: "关闭" }).click();
  await expect(routines).toBeHidden();

  // Add this Mac (which has browser.extension = true) to verify All Sites Full Access on user's Chrome even under Full Access mode.
  // Her runs on one machine, so her page says where in words, with no menu; ⋯ no longer adds one
  // (docs/her-team.md §17). Settings › Environment does.
  await page.getByTestId("her-avatar").click();
  expect(await herPage.getByTestId("her-runs-on").evaluate((e) => e.tagName)).toBe("SPAN");
  await herPage.getByRole("tab", { name: "设置" }).click();
  await herPage.getByTestId("her-environment").click();
  await page.getByTestId("her-env-add").click();
  const addEnv = page.getByRole("dialog", { name: "添加环境" });
  await addEnv.getByRole("listitem").filter({ hasText: "这台 Mac" }).getByRole("button", { name: "开启 Her" }).click();
  await expect(addEnv).toBeHidden({ timeout: 60_000 });
  await expect(composer).toBeEnabled({ timeout: 60_000 });
  await page.getByTestId("her-avatar").click();
  await herPage.getByRole("tab", { name: "设置" }).click();
  await pickFrom(herPage.getByRole("button", { name: "权限模式" }), page.getByRole("menuitemradio", { name: /完全访问/ }));
  await page.getByTestId("her-access-confirm").click();
  await expect(herPage.getByRole("button", { name: "权限模式" })).toContainText("完全访问", { timeout: 30_000 });
  await herPage.getByRole("button", { name: "关闭" }).click();
  await expect(herPage).toBeHidden();

  await composer.fill("[[mock:yours:https://news.ycombinator.com/]] 看看");
  await composer.press("Enter");
  const siteApproval = page.getByRole("region", { name: "等你批准" });
  await expect(siteApproval).toContainText("news.ycombinator.com", { timeout: 60_000 });
  await expect(siteApproval).toContainText("你的浏览器含真实登录态");
  await siteApproval.getByTestId("her-approval-all-sites").click();
  const chromeWait = page.getByRole("region", { name: "连接你的 Chrome？" });
  await expect(chromeWait).toBeVisible({ timeout: 60_000 });
  await chromeWait.getByRole("button", { name: "这次用内置浏览器" }).click();
  await expect(chromeWait).toBeHidden({ timeout: 30_000 });
  await page.getByTestId("her-avatar").click();
  await herPage.getByRole("tab", { name: "能力" }).click();
  await herPage.getByTestId("her-browser").click();
  await expect(page.getByTestId("her-browser-page").getByTestId("her-browser-all-sites")).toHaveValue("act", { timeout: 30_000 });
  await page.getByTestId("her-browser-page").getByRole("button", { name: "关闭" }).click();
  await app.close();

  // English UI against the same Her environment: desktop sends directly without a backend AI-sharing modal,
  // and the Model page has no AI sharing review or revoke entry.
  const en = await launch(fixture.socket, { systemLanguages: ["en"] });
  try {
    const enPage = en.page;
    await enPage.locator(".side-nav").getByRole("button", { name: /^Her/ }).click();
    // A new profile shows this Mac first; Hy3 is work-mac's, from its Token Plan.
    await pickFrom(enPage.getByTestId("her-env"), enPage.getByRole("menuitemradio", { name: /^work-mac/ }));
    const enLog = enPage.getByRole("log", { name: "Conversation" });
    const enComposer = enPage.getByRole("textbox", { name: "Message" });
    await expect(enComposer).toBeEnabled({ timeout: 60_000 });
    const draft = "[[mock:send:English consent ok]] hi";
    await enComposer.fill(draft);
    await enComposer.press("Enter");
    await expect(enPage.getByRole("dialog", { name: "Share data with third-party AI?" })).toHaveCount(0);
    await expect(enLog).toContainText("English consent ok", { timeout: 60_000 });

    const enHerPage = enPage.getByRole("complementary", { name: "Assistant Settings" });
    await enPage.getByTestId("her-avatar").click();
    await enHerPage.getByRole("tab", { name: "Settings" }).click();
    await enHerPage.getByTestId("her-model-page").click();
    const enModels = enPage.getByTestId("her-models-page");
    await expect(enModels).toContainText("Use a Subscription", { timeout: 30_000 });
    await expect(enModels).not.toContainText("Revoke Third-Party AI Sharing");
    await expect(enModels).not.toContainText("撤回第三方 AI 共享授权");
    await expect(enModels).not.toContainText("Review Third-Party AI Sharing");
    const enModelButton = enModels.locator(".bmodel").getByRole("button", { name: "Model", exact: true });
    // As elsewhere here: the menu closes when its window loses focus, as a second app's launch can make it.
    await pickFrom(enModelButton, enPage.getByRole("menuitemradio", { name: /^Hy3/ }));
    const enThinkingButton = enModels.locator(".bmodel").getByRole("button", { name: "Thinking", exact: true });
    await expect(enThinkingButton).toHaveText("Off", { timeout: 30_000 });
    await pickFrom(enThinkingButton, enPage.getByRole("menuitemradio", { name: "High", exact: true }));
    const enConfirm = enPage.getByRole("dialog", { name: "Turn on thinking?" });
    await expect(enConfirm).toContainText("Turning on thinking isn’t recommended for this model");
    await enConfirm.getByRole("button", { name: "Turn On Anyway" }).click();
    await expect(enConfirm).toBeHidden();
    await expect(enThinkingButton).toHaveText("High", { timeout: 30_000 });
    await enModels.getByRole("button", { name: "Back" }).click();
    await enHerPage.getByTestId("her-environment").click();
    await expect(enPage.getByTestId("her-environment-page").getByTestId("her-console")).toHaveText("Manage Configuration");
    await enPage.getByTestId("her-more-btn").click();
    await expect(enPage.getByRole("menuitem", { name: "Manage Configuration", exact: true })).toBeVisible();
    await enPage.keyboard.press("Escape");
  } finally {
    await en.app.close();
  }
});
