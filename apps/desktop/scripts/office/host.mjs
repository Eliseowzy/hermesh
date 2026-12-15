import { expect } from "@playwright/test";
import { spawn } from "node:child_process";
import { createInterface } from "node:readline";
import { copyFile, mkdir, readFile, writeFile } from "node:fs/promises";
import { join, resolve } from "node:path";

// A real her serve / doc-worker in an isolated home. No model calls.
export async function checkHost(browser, origin, dir, JSZip) {
  const root = resolve(import.meta.dirname, "../../../../her");
  const home = join(dir, "home");
  const work = join(dir, "work");
  await mkdir(home);
  await mkdir(work);
  const name = "host.xlsx";
  const path = join(work, name);
  await copyFile(join(root, "crates/her-sheet/tests/fixtures/structure_model.xlsx"), path);
  const original = await readFile(path);
  await writeFile(join(home, "config.toml"), 'model = "mock/mock-1"\n');
  await writeFile(join(home, "models.toml"), `[providers.mock]
name = "Mock"
api = "openai-chat"
base_url = "http://127.0.0.1:1"
auth = "none"
[[providers.mock.models]]
id = "mock-1"
name = "Test"
context_window = 200000
max_output_tokens = 32000
`);
  const child = spawn(join(root, "target/debug/her"), ["serve", "--stdio"], {
    cwd: work, env: { PATH: process.env.PATH, HOME: home, HER_HOME: home, HER_CREDENTIAL_STORE: "file", HER_MODEL_CATALOG_URL: "http://127.0.0.1:1" },
    stdio: ["pipe", "pipe", "inherit"],
  });
  let id = 0;
  const pending = new Map();
  createInterface({ input: child.stdout }).on("line", line => {
    const message = JSON.parse(line);
    pending.get(message.id)?.(message);
    pending.delete(message.id);
  });
  function request(method, params) {
    return new Promise((resolve, reject) => {
      const key = ++id;
      const timer = setTimeout(() => reject(new Error(method + " timed out")), 15000);
      timer.unref();
      pending.set(key, ({ result, error }) => {
        clearTimeout(timer);
        if (error) reject(new Error(JSON.stringify(error)));
        else resolve(result);
      });
      child.stdin.write(JSON.stringify({ jsonrpc: "2.0", method, params, id: key }) + "\n");
    });
  }
  try {
    await request("initialize", { protocol_version: 2, client_info: { name: "office-check" } });
    for (const file of ["demo.pptx", "demo.docx"]) {
      const target = join(work, file);
      const bytes = await readFile(join(dir, "public", file));
      await writeFile(target, bytes);
      const word = file.endsWith("docx");
      const { session_id } = await request("session/new", { cwd: work });
      await expect(request("office/open", { session_id, path: "../public/" + file })).rejects.toThrow();
      await expect(request("office/save", { session_id, path: file, epoch: "stale" })).rejects.toThrow();
      async function peer() {
        const { session_id } = await request("session/new", { cwd: work });
        const page = await browser.newPage();
        page.on("pageerror", e => console.error(file, e.message));
        await page.exposeFunction("requestWorkbook", (method, params) => {
          if (!method.startsWith("office/")) throw new Error(method);
          (params.target ?? params).session_id = session_id;
          return request(method, params).catch(e => { console.error(file, method, e.message); throw e; });
        });
        await page.goto(origin + "?" + file);
        await page.getByText("files.officeOpen").click();
        await expect(page.locator(".sfv-bar")).toContainText("v0 · files.hostSaved", { timeout: 20000 });
        return page;
      }
      const a = await peer();
      const b = await peer();
      await expect(request("office/history", { session_id, path: file, epoch: "stale" })).rejects.toThrow();
      await b.getByText("files.reviewHistory").click();
      await expect(b.getByText("files.noChanges")).toBeVisible();
      await b.getByText("files.reviewHistory").click();
      await b.getByText("✦ AI · ⌘J").focus();
      await b.keyboard.press("Control+j");
      await b.getByPlaceholder("officeAi.ask").fill("Check the selection");
      await b.getByText("officeAi.send").click();
      const prompt = await b.evaluate(() => window.promptSent);
      expect(prompt.type).toBe("prompt");
      expect(prompt.input[1].text).toContain(file);
      expect(prompt.input[1].text).toContain(word ? "suggest mode" : '"slide":1');
      if (word) {
        await a.evaluate(() => Object.defineProperty(navigator, "onLine", { value: false }));
        await a.locator(".paged-editor__page canvas").first().click({ position: { x: 120, y: 160 }, timeout: 10000 });
        await a.keyboard.type("HostWord");
        await expect(a.locator(".sfv-bar")).toContainText("files.draftSaved");
        await expect(b.locator(".sfv-bar")).toContainText("v0 · files.hostSaved");
        await a.reload();
        await a.getByText("files.officeOpen").click();
      } else {
        const canvas = b.getByTestId("pptx-slide-canvas");
        await expect(canvas).toHaveAttribute("data-pptx-input-ready", "true");
        const box = await canvas.boundingBox();
        await b.mouse.click(box.x + box.width * 0.15, box.y + box.height * 0.25);
        await b.locator(".office-spark").click({ timeout: 5000 });
        await b.getByPlaceholder("officeAi.ask").fill("Shorten this title");
        await b.getByText("officeAi.send").click();
        expect(await b.evaluate(() => window.promptSent.input[1].text)).toContain('"shapeId":');
        await a.getByRole("button", { name: "New slide", exact: true }).first().click({ timeout: 10000 });
      }
      await expect(a.locator(".sfv-bar")).toContainText("files.hostDraft", { timeout: 15000 });
      await expect(b.locator(".sfv-bar")).toContainText("files.hostDraft", { timeout: 15000 });
      await expect(a.getByText("files.saveOriginal")).toBeEnabled({ timeout: 15000 });
      await expect.poll(async () => (await b.getByRole("status").first().textContent()) ===
        (await a.getByRole("status").first().textContent()), { timeout: 15000 }).toBe(true);
      expect((await readFile(target)).equals(bytes)).toBe(true);
      const preview = await request("office/page", { session_id, path: file, page: 1 });
      expect(preview.revision).toBeGreaterThan(0);
      expect(preview.total).toBeGreaterThan(0);
      expect(Buffer.from(preview.png, "base64").subarray(1, 4).toString()).toBe("PNG");
      await expect(request("office/page", { session_id, path: file, page: 0 })).rejects.toThrow();
      await expect(request("office/page", { session_id, path: file, page: preview.total + 1 })).rejects.toThrow();
      // Verify the second Worker's actual model, beyond the server's dirty bit.
      await b.getByText("files.exportCurrent").click();
      await b.waitForFunction(() => !!window.saved, undefined, { timeout: 10000 });
      const peerCopy = await JSZip.loadAsync(Buffer.from(await b.evaluate(() => Array.from(window.saved))));
      if (word) expect(await peerCopy.file("word/document.xml").async("string")).toContain("HostWord");
      else {
        const slides = /^ppt\/slides\/slide[0-9]+\.xml$/;
        expect(peerCopy.file(slides)).toHaveLength((await JSZip.loadAsync(bytes)).file(slides).length + 1);
      }
      await b.getByText("files.saveOriginal").click();
      await expect(a.locator(".sfv-bar")).toContainText("files.hostSaved", { timeout: 15000 });
      const after = await JSZip.loadAsync(await readFile(target));
      if (word) expect(await after.file("word/document.xml").async("string")).toContain("HostWord");
      else {
        const pattern = /^ppt\/slides\/slide[0-9]+\.xml$/;
        expect(after.file(pattern)).toHaveLength((await JSZip.loadAsync(bytes)).file(pattern).length + 1);
      }
      if (word) {
        await b.setViewportSize({ width: 1800, height: 1000 });
        await b.locator(".paged-editor__page canvas").first().click({ position: { x: 150, y: 150 } });
        const editor = b.locator(".paged-editor__input");
        await editor.press("ControlOrMeta+Home");
        await editor.press("Shift+End");
        await expect(b.locator(".office-spark")).toBeVisible();
        await b.locator(".office-spark").click();
        await b.getByText("officeAi.polish").click();
        const context = await b.evaluate(() => window.promptSent.input[1].text);
        expect(context).toMatch(/"paragraph":"[^"]+"/);
        expect(context).toMatch(/"text":"[^"]+"/);
        await editor.press("ControlOrMeta+Home");
        await editor.press("Shift+End");
        await b.getByRole("button", { name: "Add comment" }).dispatchEvent("mousedown");
        const comment = b.getByPlaceholder("Add a comment...");
        await comment.fill("@AI Check this number");
        await comment.press("Enter");
        await expect.poll(() => b.evaluate(() => window.promptSent.input[1].text), { timeout: 10000 }).toContain("reply_comment");
        expect(await b.evaluate(() => window.promptSent.input[0].text)).toContain("Check this number");
      }
      await a.close();
      await b.close();
      console.log(file, "two editors and scoped Host save verified");
    }
    // Two tracked insertions in one request and another in a separate request.
    // Exercise the real review RPC and verify what survived in the saved file.
    {
      const zip = await JSZip.loadAsync(await readFile(join(dir, "public", "demo.docx")));
      const xml = await zip.file("word/document.xml").async("string");
      const changes = [71, 72, 73].map(id =>
        `<w:ins w:id="${id}" w:author="Her" w:date="2026-01-01T00:00:00Z"><w:r><w:t>Suggestion${id}</w:t></w:r></w:ins>`).join("");
      zip.file("word/document.xml", xml.replace("</w:p>", changes + "</w:p>"));
      const bytes = await zip.generateAsync({ type: "nodebuffer" });
      const file = "review.docx";
      await writeFile(join(work, file), bytes);
      const { session_id } = await request("session/new", { cwd: work });
      const { epoch } = await request("office/open", { session_id, path: file });
      const page = await browser.newPage();
      await page.route("**/review.docx", route => route.fulfill({ body: bytes }));
      await page.exposeFunction("requestWorkbook", (method, params) => {
        if (!method.startsWith("office/")) throw new Error(method);
        (params.target ?? params).session_id = session_id;
        return request(method, params);
      });
      await page.goto(origin + "?" + file);
      await expect(page.getByText("files.officeOpen")).toBeVisible();
      await page.evaluate(epoch => window.renderChat([71, 72, 73].map(id => ({
        request: id === 73 ? "second" : "first", revision: 0, epoch, ids: [id], paragraphs: [], slides: [],
      }))), epoch);
      await page.getByText("files.officeOpen").click();
      await expect(page.getByText("officeAi.accept")).toHaveCount(2, { timeout: 15000 });
      await page.getByText("officeAi.accept").last().click();
      await expect(page.getByText("officeAi.reject")).toHaveCount(1);
      await page.getByText("officeAi.reject").click();
      await expect(page.getByText("officeAi.reject")).toHaveCount(0);
      await page.getByText("files.saveOriginal").click();
      await expect(page.locator(".sfv-bar")).toContainText("files.hostSaved");
      const saved = await JSZip.loadAsync(await readFile(join(work, file)));
      const body = await saved.file("word/document.xml").async("string");
      expect(body).toContain("Suggestion71");
      expect(body).toContain("Suggestion72");
      expect(body).not.toContain("Suggestion73");
      await page.close();
      console.log("Word request-scoped review verified");
    }
    async function openPage() {
      const { session_id } = await request("session/new", { cwd: work });
      const page = await browser.newPage();
      await page.addInitScript(() => {
        Object.defineProperty(navigator, "onLine", { get: () => !sessionStorage.getItem("offline") });
        window.setConnected = connected => {
          if (connected) sessionStorage.removeItem("offline");
          else sessionStorage.setItem("offline", "1");
          window.dispatchEvent(new Event(connected ? "online" : "offline"));
        };
      });
      await page.route("**/host.xlsx", route => route.fulfill({ body: original }));
      await page.exposeFunction("requestWorkbook", (method, params) => {
        if (!method.startsWith("xlsx/")) throw new Error(method);
        (params.version ?? params).session_id = session_id;
        return request(method, params);
      });
      await page.goto(origin + "?" + name);
      await page.getByText("files.hostOpen").click();
      await expect(page.getByLabel("files.cellInput")).toBeEnabled({ timeout: 15000 });
      return page;
    }
    const page = await openPage();
    const second = await openPage();
    const input = page.getByLabel("files.cellInput");
    await expect(input).toBeEnabled({ timeout: 15000 });
    await page.getByText("officeAi.quote").click();
    expect(await page.evaluate(() => window.quoted)).toContain("Model!A1");
    await page.evaluate(async () => {
      const state = await window.requestWorkbook("xlsx/open", { path: "host.xlsx" });
      window.renderChat([{ epoch: state.epoch, revision: state.info.revision, cells: [{ sheet: "Model", cell: "B2", row: 1, col: 1 }] }]);
    });
    await expect(page.locator('[data-office-cell="B2"]')).toBeVisible();
    await page.getByText("Model!B2", { exact: true }).click();
    await expect(page.locator(".sfv-bar b")).toHaveText("Model!B2");
    await page.reload();
    await page.getByText("files.hostOpen").click();
    await input.fill("Draft-123");
    await page.getByText("files.applyCell").click();
    await expect(page.locator("body")).toContainText("v1 · files.hostDraft");
    await expect(page.locator("body")).toContainText("Draft-123");
    await expect(second.locator("body")).toContainText("v1 · files.hostDraft");
    await expect(second.locator("body")).toContainText("Draft-123");
    await input.fill("Pending");
    await expect(page.getByText("files.draftSaved")).toBeVisible();
    await second.getByRole("button", { name: "files.structureOp" }).click();
    await expect(page.locator("body")).toContainText("v2 · files.hostDraft");
    await expect(second.locator(".sfv-bar b")).toHaveText("Model!A2");
    await expect(input).toHaveValue("Pending");
    await expect(page.getByText("files.applyCell")).toBeDisabled();
    await page.reload();
    await page.getByText("files.hostOpen").click();
    await expect(input).toHaveValue("Pending");
    await expect(page.getByText("files.applyCell")).toBeDisabled();
    await page.getByText("files.retargetInput").click();
    await expect(page.getByText("files.applyCell")).toBeEnabled();
    await expect(input).toHaveValue("Pending");
    await input.clear();
    await expect(page.getByText("files.backToPreview")).toBeEnabled();
    await page.reload();
    await page.getByText("files.hostOpen").click();
    await expect(input).toBeEnabled();
    await expect(input).toHaveValue("");
    await expect(page.getByText("files.hostUndo")).toBeDisabled();
    await input.fill("Discard me");
    await second.getByText("files.hostUndo").click();
    await expect(page.locator("body")).toContainText("v3 · files.hostDraft");
    await page.getByText("files.cancelInput").click();
    await expect(input).toHaveValue("");
    expect((await readFile(path)).equals(original)).toBe(true);
    await expect(page.getByText("files.hostUndo")).toBeEnabled();
    await expect(page.getByText("files.hostRedo")).toBeDisabled();
    await expect(page.locator("body")).toContainText("Draft-123");
    await second.getByText("files.hostRedo").click();
    await expect(page.locator("body")).toContainText("v4 · files.hostDraft");
    expect((await readFile(path)).equals(original)).toBe(true);
    await page.getByText("files.saveOriginal").click();
    await expect(page.locator("body")).toContainText("v4 · files.hostSaved");
    expect((await readFile(path)).equals(original)).toBe(false);
    await expect(second.locator("body")).toContainText("v4 · files.hostSaved");
    const saved = await readFile(path);
    await Promise.all([page, second].map(p => p.evaluate(() => window.setConnected(false))));
    await expect(page.locator("body")).toContainText("files.offlineBranch");
    await expect(second.locator("body")).toContainText("files.offlineBranch");
    await input.fill("Offline-341");
    await page.getByText("files.applyCell").click();
    await expect(page.getByText("files.exportBranch")).toBeVisible({ timeout: 15000 });
    await second.getByRole("button", { name: "files.structureOp" }).click();
    await expect(second.getByText("files.exportBranch")).toBeVisible({ timeout: 15000 });
    await page.reload();
    await page.getByText("files.hostOpen").click();
    await expect(page.getByText("files.exportBranch")).toBeVisible();
    await expect(page.locator("body")).toContainText("Offline-341");
    await second.evaluate(() => window.setConnected(true));
    await expect(second.locator("body")).toContainText("v5 · files.hostDraft", { timeout: 15000 });
    await page.evaluate(() => { window.loseReply = true; window.setConnected(true); });
    await expect(second.locator("body")).toContainText("v6 · files.hostDraft", { timeout: 15000 });
    await expect(page.getByText("files.hostRefresh")).toBeEnabled();
    await expect(page.getByText("files.exportBranch")).toBeVisible();
    await page.getByText("files.hostRefresh").click();
    await expect(page.locator("body")).toContainText("v6 · files.hostDraft", { timeout: 15000 });
    await expect(second.locator("body")).toContainText("v6 · files.hostDraft");
    await expect(second.locator("body")).toContainText("Offline-341");
    const mergedCell = await page.evaluate(async () => {
      const open = await window.requestWorkbook("xlsx/open", { path: "host.xlsx" });
      const version = { epoch: open.epoch, base_revision: open.info.revision, path: "host.xlsx" };
      return window.requestWorkbook("xlsx/cells", { version, sheet: "Model", range: "A2:A2" });
    });
    expect(mergedCell.cells[0].text).toBe("Offline-341");
    expect((await readFile(path)).equals(saved)).toBe(true);
    await page.getByText("files.saveOriginal").click();
    await expect(second.locator("body")).toContainText("v6 · files.hostSaved");
    const mergedFile = await readFile(path);
    console.log("Offline edit, restart, concurrent row insert and automatic merge verified");
    await second.evaluate(() => window.setConnected(false));
    await second.getByLabel("files.cellInput").fill("Retained offline");
    await second.getByText("files.applyCell").click();
    await expect(second.getByText("files.exportBranch")).toBeVisible({ timeout: 15000 });
    await page.getByText("files.hostUndo").click();
    await expect(page.locator("body")).toContainText("v7 · files.hostDraft");
    await second.evaluate(() => window.setConnected(true));
    await expect(second.getByText("files.exportRejoin")).toBeVisible();
    await second.getByText("files.exportRejoin").click();
    await expect(second.locator("body")).toContainText("v7 · files.hostDraft");
    const exported = Buffer.from(await second.evaluate(() => Array.from(window.saved)));
    const archive = await JSZip.loadAsync(exported);
    const xml = await Promise.all(archive.file(/^xl\/.*\.xml$/).map(file => file.async("string")));
    expect(xml.join("")).toContain("Retained offline");
    await expect(second.locator("body")).not.toContainText("Retained offline");
    await page.evaluate(() => window.setConnected(false));
    await expect(page.locator("body")).toContainText("files.offlineBranch");
    await page.getByLabel("files.sheetActions").selectOption("rename_sheet");
    await page.getByLabel("files.sheetName").fill("Forecast");
    await page.getByText("files.applyTab").click();
    await expect(page.getByText("files.exportBranch")).toBeVisible({ timeout: 15000 });
    await second.getByLabel("files.cellInput").fill("Prior sheet name");
    await second.getByText("files.applyCell").click();
    await expect(second.locator("body")).toContainText("v8 · files.hostDraft");
    await page.evaluate(() => window.setConnected(true));
    await expect(page.locator("body")).toContainText("v9 · files.hostDraft", { timeout: 15000 });
    await expect(second.locator("body")).toContainText("Forecast");
    await expect(second.locator("body")).toContainText("Prior sheet name");
    expect((await readFile(path)).equals(mergedFile)).toBe(true);
    const output = process.env.OFFICE_EXPORT_DIR;
    if (output) {
      for (const file of ["demo.docx", "demo.pptx", name]) {
        await writeFile(join(output, "hermesh-" + file), await readFile(join(work, file)), { flag: "wx" });
      }
    }
    await second.close();
    await page.close();
    console.log("Her Host edited, inserted and saved");
  } finally {
    child.kill();
  }
}
