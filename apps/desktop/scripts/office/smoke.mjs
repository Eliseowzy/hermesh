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
    const errors = [];
    page.on("pageerror", error => errors.push(error.message));
    await page.goto(server.resolvedUrls.local[0] + "?" + name);
    const canvas = page.locator("canvas").first();
    await expect(canvas).toBeVisible({ timeout: 20000 });
    await page.getByText("files.editCopy").click();
    const save = page.getByText("files.save", { exact: true });
    await expect(save).toBeEnabled({ timeout: 20000 });
    await expect(page.getByRole("button", { name: "撤销", exact: true }).first()).toBeVisible();
    await expect.poll(() => page.evaluate(() => window.fontRequests.length)).toBeGreaterThan(0);
    if (name.endsWith("xlsx")) {
      await canvas.click({ position: { x: 153, y: 130 } });
      await page.keyboard.type("Draft-239");
      await page.keyboard.press("Enter");
      await expect(page.getByText("files.draftSaved")).toBeVisible();
      expect(await page.evaluate(() => window.saved)).toBeUndefined();
      await page.reload();
      await page.getByText("files.resumeDraft").click();
      await expect(page.locator("body")).toContainText("Draft-239");
    }
    if (name.endsWith("pptx")) {
      await page.getByRole("button", { name: "新建幻灯片", exact: true }).first().click({ timeout: 10000 });
      await expect(page.getByText("files.draftSaved")).toBeVisible();
    }
    if (name.endsWith("docx")) {
      await page.locator(".paged-editor__page canvas").first().click({ position: { x: 120, y: 160 }, timeout: 10000 });
      await page.keyboard.type("HerDraft");
      await expect(page.getByText("files.draftSaved")).toBeVisible();
    }
    await save.click();
    await expect(page.getByText("files.saved", { exact: true })).toBeVisible();
    expect(await page.evaluate(() => Array.from(window.saved.slice(0, 4)))).toEqual([80, 75, 3, 4]);
    const exported = Buffer.from(await page.evaluate(() => Array.from(window.saved)));
    if (name.endsWith("pptx")) expect(await slides(exported)).toBe(1 + await slides(await readFile(join(outDir, name))));
    if (name.endsWith("docx")) {
      const zip = await JSZip.loadAsync(exported);
      expect(await zip.file("word/document.xml").async("string")).toContain("HerDraft");
    }
    await page.reload();
    await page.getByText("files.resumeDraft").click();
    await expect(save).toBeEnabled({ timeout: 20000 });
    await expect(canvas).toBeVisible();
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
