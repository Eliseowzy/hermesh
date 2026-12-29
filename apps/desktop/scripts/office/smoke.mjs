import { checkHost } from "./host.mjs";
// node scripts/office/smoke.mjs /path/to/betteroffice
import { chromium, expect } from "@playwright/test";
import react from "@vitejs/plugin-react";
import { build, preview } from "vite";
import { createRequire } from "node:module";
import { copyFile, mkdtemp, readFile, rm } from "node:fs/promises";
import { tmpdir } from "node:os";
import { join, resolve } from "node:path";

const repo = resolve(process.argv[2]);
const JSZip = createRequire(join(repo, "package.json"))("jszip");
async function slides(bytes) {
  const zip = await JSZip.loadAsync(bytes);
  return zip.file(/^ppt\/slides\/slide[0-9]+\.xml$/).length;
}

const dir = await mkdtemp(join(tmpdir(), "hermesh-office-"));
const outDir = join(dir, "public");
const config = {
  root: import.meta.dirname,
  configFile: false,
  build: { outDir, emptyOutDir: true },
  plugins: [react()],
  worker: { format: "es" },
  resolve: { dedupe: ["react", "react-dom"] },
  logLevel: "error",
  preview: { host: "127.0.0.1", headers: {
    "Content-Security-Policy": "default-src 'self'; script-src 'self' 'wasm-unsafe-eval'; img-src 'self' data: blob: https:; style-src 'self' 'unsafe-inline'; connect-src 'self'; object-src 'none'; base-uri 'none'; frame-ancestors 'none'",
  } },
};
const files = {
  "sample.xlsx": "packages/xlsx/test-fixtures/sample.xlsx",
  "demo.pptx": "apps/demo/public/betteroffice-demo.pptx",
  "demo.docx": "apps/demo/public/betteroffice-demo.docx",
};

let server, browser;
try {
  await build(config);
  for (const [name, source] of Object.entries(files)) await copyFile(join(repo, source), join(outDir, name));
  server = await preview(config);
  browser = await chromium.launch();
  for (const name of Object.keys(files)) {
    const page = await browser.newPage({ locale: "zh-CN" });
    let working = await readFile(join(outDir, name));
    let version = 1;
    let offline = false;
    await page.exposeFunction("syncOffice", (revision, data) => {
      if (offline) throw new Error("offline");
      if (data) {
        if (revision !== String(version)) return { conflict: true };
        working = Buffer.from(data);
        version++;
      }
      return { revision: String(version), data: data || revision === String(version) ? [] : Array.from(working) };
    });
    const errors = [];
    page.on("pageerror", error => errors.push(error.message));
    await page.goto(server.resolvedUrls.local[0] + "?" + name);
    const canvas = page.locator(name.endsWith("docx") ? 'canvas[data-page-index="0"]' : "canvas").first();
    const surface = name.endsWith("docx") ? page.locator(".paged-editor__page").first() : canvas;
    await expect(canvas).toBeVisible({ timeout: 20000 });
    await expect(page.getByText("files.hostSaved")).toBeVisible();
    const fileMenu = page.getByText("文件", { exact: true }).first();
    const fileAction = async label => {
      await fileMenu.click();
      const item = page.getByRole("menu").getByText(label, { exact: true });
      await expect(item).toBeEnabled({ timeout: 20000 });
      await item.click();
    };
    const mod = await page.evaluate(() => navigator.platform.includes("Mac")) ? "Meta" : "Control";
    await expect(page.getByRole("button", { name: "撤销", exact: true }).first()).toBeVisible();
    await expect.poll(() => page.evaluate(() => window.fontRequests.length)).toBeGreaterThan(0);
    if (name.endsWith("docx") || name.endsWith("xlsx")) {
      const zoom = name.endsWith("docx")
        ? page.getByRole("combobox").filter({ hasText: /%/ })
        : page.getByTestId("xlsx-zoom");
      const percent = () => zoom.evaluate(el => parseFloat(el.value || el.textContent));
      const initial = await percent();
      await surface.hover({ position: { x: 150, y: 130 } });
      await page.keyboard.down("Control");
      await page.mouse.wheel(0, -40);
      await expect.poll(percent).toBeGreaterThan(initial);
      await page.mouse.wheel(0, 40);
      await page.keyboard.up("Control");
      await expect.poll(percent).toBe(initial);
      await expect(page.getByText("files.hostSaved")).toBeVisible();
    }
    if (name.endsWith("xlsx")) {
      await canvas.click({ position: { x: 153, y: 130 } });
      await page.keyboard.type("Draft-239");
      await page.keyboard.press("Enter");
      await expect.poll(() => version).toBeGreaterThan(1);
      await expect(page.getByText("files.hostSaved")).toBeVisible();
      await page.reload();
      await expect(page.locator("body")).toContainText("Draft-239");
    }
    if (name.endsWith("pptx")) {
      await page.getByRole("button", { name: "新建幻灯片", exact: true }).first().click({ timeout: 10000 });
      await expect.poll(() => version).toBeGreaterThan(1);
      await expect(page.getByText("files.hostSaved")).toBeVisible();
    }
    if (name.endsWith("docx")) {
      await page.evaluate(() => {
        window.open = () => null;
        document.body.style.cssText = "background:#111;color:white;color-scheme:dark";
        new MutationObserver((_, observer) => {
          for (const frame of document.querySelectorAll("iframe")) {
            observer.disconnect();
            frame.contentWindow.onbeforeprint = () => {
              window.printedPages = [...frame.contentDocument.images].filter(image => image.naturalWidth > 0).length;
            };
          }
        }).observe(document.body, { childList: true });
      });
      await fileMenu.click();
      await page.getByText("页面设置", { exact: true }).click();
      const dialog = page.getByRole("dialog", { name: "页面设置" });
      await expect(dialog).toBeVisible();
      const ink = await dialog.evaluate(el => getComputedStyle(el).color);
      expect(ink).not.toBe("rgb(255, 255, 255)");
      await expect(dialog.getByText("取消")).toHaveCSS("color", ink);
      await expect(dialog.locator("input").first()).toHaveCSS("color", ink);
      await expect(dialog.getByText("英寸").first()).toHaveCSS("white-space", "nowrap");
      await dialog.getByText("取消").click();
      await fileMenu.click();
      await page.getByText("打印", { exact: true }).click();
      await expect.poll(() => page.evaluate(() => window.printedPages), { timeout: 15000 }).toBeGreaterThan(0);
      await expect(page.locator("iframe")).toHaveCount(0);
      // The app's sheet scrim must cover even the editor's floating toolbar.
      const undo = page.getByRole("button", { name: "撤销", exact: true }).first();
      expect(await undo.evaluate(button => {
        const scrim = document.body.appendChild(document.createElement("div"));
        scrim.style.cssText = "position:fixed;inset:0;z-index:45";
        const { x, y, width, height } = button.getBoundingClientRect();
        const top = document.elementFromPoint(x + width / 2, y + height / 2);
        scrim.remove();
        return top === scrim;
      })).toBe(true);
      await surface.click({ position: { x: 120, y: 160 }, timeout: 10000 });
      await page.keyboard.type("HerDraft");
      await expect.poll(() => version).toBeGreaterThan(1);
      await expect(page.getByText("files.hostSaved")).toBeVisible();
    }
    expect(await page.evaluate(() => window.saved)).toBeUndefined();
    const previous = version;
    await fileAction("保存");
    await expect.poll(() => version).toBeGreaterThan(previous);
    await fileAction("另存为…");
    await expect.poll(() => page.evaluate(() => window.saves.length)).toBe(1);
    expect(await page.evaluate(() => Array.from(window.saved.slice(0, 4)))).toEqual([80, 75, 3, 4]);
    const exported = Buffer.from(await page.evaluate(() => Array.from(window.saved)));
    if (name.endsWith("pptx")) expect(await slides(exported)).toBe(1 + await slides(await readFile(join(outDir, name))));
    if (name.endsWith("docx")) {
      const zip = await JSZip.loadAsync(exported);
      expect(await zip.file("word/document.xml").async("string")).toContain("HerDraft");
    }
    const beforeShortcut = version;
    await fileMenu.focus();
    await page.keyboard.press(`${mod}+s`);
    await expect.poll(() => version).toBeGreaterThan(beforeShortcut);
    await page.reload();
    await expect(canvas).toBeVisible({ timeout: 20000 });
    await page.getByText("files.exportCurrent").click();
    await expect.poll(() => page.evaluate(() => window.saves.length)).toBe(1);
    const reopened = await JSZip.loadAsync(Buffer.from(await page.evaluate(() => Array.from(window.saved))));
    if (name.endsWith("docx")) expect(await reopened.file("word/document.xml").async("string")).toContain("HerDraft");
    if (name.endsWith("docx")) {
      const xml = await reopened.file("word/document.xml").async("string");
      reopened.file("word/document.xml", xml.replace("HerDraft", "AgentRevision"));
      working = await reopened.generateAsync({ type: "nodebuffer" });
      const remote = ++version;
      await expect(page.locator("body")).toContainText("AgentRevision", { timeout: 10000 });
      offline = true;
      await surface.click({ position: { x: 120, y: 160 } });
      await page.keyboard.type("PendingEdit");
      await expect(page.getByText("files.draftSaved")).toBeVisible();
      await page.reload();
      await expect(page.locator("body")).toContainText("PendingEdit", { timeout: 10000 });
      expect(version).toBe(remote);
      offline = false;
      await expect(page.getByText("files.hostSaved")).toBeVisible();
      expect(version).toBeGreaterThan(remote);
      offline = true;
      await surface.click({ position: { x: 120, y: 160 } });
      await page.keyboard.type("Conflict");
      await expect(page.getByText("files.draftSaved")).toBeVisible();
      working = await readFile(join(outDir, name));
      const concurrent = ++version;
      offline = false;
      await expect(page.getByText("files.officeConflict")).toBeVisible();
      expect(version).toBe(concurrent);
      await page.getByText("files.exportCurrent").click();
      await page.waitForFunction(() => !!window.saved);
      const retained = await JSZip.loadAsync(Buffer.from(await page.evaluate(() => Array.from(window.saved))));
      expect(await retained.file("word/document.xml").async("string")).toContain("Conflict");
      await page.getByText("files.officeDiscard").click();
      await expect(page.getByText("files.hostSaved")).toBeVisible();
      await expect(page.locator("body")).not.toContainText("Conflict");
    }
    expect(errors).toEqual([]);
    await page.close();
    console.log(name, "opened, exported and restored");
  }
  await checkHost(browser, server.resolvedUrls.local[0], dir, JSZip);
} finally {
  await browser?.close();
  await server?.close();
  await rm(dir, { recursive: true, force: true });
}
