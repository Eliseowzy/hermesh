import { expect, test, type ElectronApplication, type Page } from "@playwright/test";
import fs from "node:fs";
import os from "node:os";
import path from "node:path";
import { launch, sessionList, onMac } from "./app";

// The app's language: the first of the system's preferred languages it has
// (English or Simplified Chinese), else English; or the one chosen in
// Settings › General, from the next start. The other specs run it in Chinese.

// Set by the page's script once it runs (index.html starts out in English).
const lang = (page: Page) => page.evaluate(() => document.documentElement.lang);
// A Mac's menu bar starts with the app's own menu; elsewhere the window's menu has none.
const appMenu = onMac ? ["Hermesh"] : [];
const menus = (app: ElectronApplication) => app.evaluate(({ Menu }) => Menu.getApplicationMenu()?.items.map((i) => i.label) ?? []);

test("on an English system the app is in English, menus and pages", async () => {
  const { app, page } = await launch(undefined, { systemLanguages: ["en-GB", "zh-Hans"] });
  await expect.poll(() => lang(page)).toBe("en");
  await expect.poll(() => menus(app)).toEqual([...appMenu, "File", "Edit", "View", "Task", "Window", "Help"]);
  await expect(page.getByRole("heading", { name: "Overview", level: 1 })).toBeVisible();
  await expect((await sessionList(page))).toContainText("写 hello"); // a session's title stays as written
  await app.close();
});

test("the first preferred language the app has wins; Traditional Chinese isn't Simplified", async () => {
  for (const [system, want] of [
    [["zh-Hant-TW", "en"], "en"],
    [["fr-FR", "zh-Hans-CN", "en"], "zh-CN"],
    [["ja-JP", "en"], "ja"],
    [["ko-KR", "en"], "ko"],
    [["de-DE", "en"], "de"],
    [["fr-FR"], "en"],
  ] as const) {
    const { app, page } = await launch(undefined, { systemLanguages: [...system] });
    await expect.poll(() => lang(page), { message: system.join(", ") }).toBe(want);
    await app.close();
  }
});

async function expectNoClippedControls(page: Page, context: string) {
  const clipped = await page.evaluate(() => {
    const bad: string[] = [];
    for (const el of document.querySelectorAll<HTMLElement>("button, [role=tab], .frow > label, .frow > .fl, .seg button, .look-cap")) {
      const rect = el.getBoundingClientRect();
      if (rect.width === 0 || rect.height === 0) continue;
      const cs = getComputedStyle(el);
      if (cs.textOverflow === "ellipsis" || cs.overflowX === "auto" || cs.overflowX === "scroll") continue;
      if (el.scrollWidth > el.clientWidth + 2) {
        bad.push(`${el.tagName.toLowerCase()}.${el.className}: "${(el.textContent ?? "").trim().slice(0, 30)}" (${el.scrollWidth} > ${el.clientWidth})`);
      }
    }
    return bad;
  });
  expect(clipped, `clipped controls in ${context}`).toEqual([]);
}

test("on Japanese, Korean, and German systems the app renders menus, pages, and settings without layout overflow", async () => {
  for (const c of [
    {
      sys: "ja-JP",
      code: "ja",
      menus: ["ファイル", "編集", "表示", "タスク", "ウィンドウ", "ヘルプ"],
      overview: "概要",
      usage: "使用量",
      settingsNav: "設定",
      pages: ["一般", "通知", "アクセス権", "アカウントとデバイス"],
    },
    {
      sys: "ko-KR",
      code: "ko",
      menus: ["파일", "편집", "보기", "작업", "창", "도움말"],
      overview: "개요",
      usage: "사용량",
      settingsNav: "설정",
      pages: ["일반", "알림", "액세스 권한", "계정 및 기기"],
    },
    {
      sys: "de-DE",
      code: "de",
      menus: ["Datei", "Bearbeiten", "Ansicht", "Aufgabe", "Fenster", "Hilfe"],
      overview: "Übersicht",
      usage: "Nutzung",
      settingsNav: "Einstellungen",
      pages: ["Allgemein", "Mitteilungen", "Zugriff", "Konto & Geräte"],
    },
  ] as const) {
    const { app, page } = await launch(undefined, { systemLanguages: [c.sys] });
    try {
      await page.setViewportSize({ width: 1280, height: 800 });
      await expect.poll(() => lang(page)).toBe(c.code);
      await expect.poll(() => menus(app)).toEqual([...appMenu, ...c.menus]);
      await expect(page.getByRole("heading", { name: c.overview, level: 1 })).toBeVisible();
      await expectNoClippedControls(page, `${c.code} overview`);

      await page.getByRole("tab", { name: c.usage }).click();
      await expectNoClippedControls(page, `${c.code} usage`);

      await page.getByTestId("nav-new-thread").click();
      await expect(page.getByTestId("thread-page")).toBeVisible();
      await expectNoClippedControls(page, `${c.code} new-thread`);

      const [settings] = await Promise.all([app.waitForEvent("window"), page.evaluate(() => window.hermesh?.openSettings())]);
      await settings.waitForLoadState();
      await expect.poll(() => lang(settings)).toBe(c.code);
      const nav = settings.getByRole("navigation", { name: c.settingsNav });
      await expect(nav).toBeVisible();
      await expectNoClippedControls(settings, `${c.code} settings:initial`);
      for (const tab of c.pages) {
        await nav.getByRole("button", { name: new RegExp(`^${tab}`) }).click();
        await expectNoClippedControls(settings, `${c.code} settings:${tab}`);
      }
      const envRows = settings.locator(".set-side .nav-i");
      const count = await envRows.count();
      for (let i = 0; i < count; i++) {
        await envRows.nth(i).click();
        await expectNoClippedControls(settings, `${c.code} settings:row-${i}`);
      }
    } finally {
      await app.close();
    }
  }
});

test("a language chosen in settings takes over from the next start", async () => {
  const profile = fs.mkdtempSync(path.join(os.tmpdir(), "hmdesk-"));
  const first = await launch(undefined, { systemLanguages: ["en"], profile });
  const [settings] = await Promise.all([first.app.waitForEvent("window"), first.page.evaluate(() => window.hermesh?.openSettings())]);
  await settings.waitForLoadState();
  await settings.getByRole("navigation", { name: "Settings" }).getByRole("button", { name: "General" }).click();
  const general = settings.getByRole("main", { name: "General" });
  const select = general.getByRole("combobox", { name: "Language" });
  await expect(select).toHaveValue("system");
  await expect(select.getByRole("option", { name: "System (English)" })).toBeAttached();
  await expect(select.getByRole("option", { name: "日本語" })).toBeAttached();
  await expect(select.getByRole("option", { name: "한국어" })).toBeAttached();
  await expect(select.getByRole("option", { name: "Deutsch" })).toBeAttached();
  await expect(general.getByRole("button", { name: "Restart Now" })).toHaveCount(0);

  await select.selectOption("zh-CN");
  await expect(general.getByText("Takes effect after Hermesh restarts.")).toBeVisible();
  await expect(general.getByRole("button", { name: "Restart Now" })).toBeVisible();
  expect((await first.page.evaluate(() => window.hermesh?.getPreferences()))?.language).toBe("zh-CN");
  // Still English until then.
  await expect.poll(() => lang(settings)).toBe("en");
  await first.app.close();

  const second = await launch(undefined, { systemLanguages: ["en"], profile });
  await expect.poll(() => lang(second.page)).toBe("zh-CN");
  await expect.poll(() => menus(second.app)).toContain("文件");
  await expect((await sessionList(second.page))).toContainText("写 hello");
  await second.app.close();
});
