import { expect, test, type Page } from "@playwright/test";
import fs from "node:fs";
import os from "node:os";
import path from "node:path";
import { fixture, launch, onWindows } from "./app";

function createFakeGh(mode: "unstarred" | "unauthenticated") {
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), "hmgh-"));
  const logFile = path.join(dir, "gh.log");
  const starredFile = path.join(dir, "starred");
  const scriptJs = path.join(dir, "gh-shim.mjs");
  fs.writeFileSync(
    scriptJs,
    `import fs from "node:fs";
const args = process.argv.slice(2);
fs.appendFileSync(${JSON.stringify(logFile)}, args.join(" ") + "\\n");
if (${JSON.stringify(mode)} === "unauthenticated") {
  process.stderr.write("To get started with GitHub CLI, please run: gh auth login\\n");
  process.exit(4);
}
if (args.includes("-X") && args.includes("PUT")) {
  fs.writeFileSync(${JSON.stringify(starredFile)}, "1");
  process.exit(0);
}
if (fs.existsSync(${JSON.stringify(starredFile)})) {
  process.exit(0);
}
process.stderr.write("gh: Not Found (HTTP 404)\\n");
process.exit(1);
`,
  );
  if (onWindows) {
    fs.writeFileSync(path.join(dir, "gh.cmd"), `@echo off\r\n"${process.execPath}" "${scriptJs}" %*\r\n`);
  } else {
    const sh = path.join(dir, "gh");
    fs.writeFileSync(sh, `#!/bin/sh\nexec "${process.execPath}" "${scriptJs}" "$@"\n`, { mode: 0o755 });
  }
  const sep = path.delimiter;
  const envPath = `${dir}${sep}${process.env.PATH || process.env.Path || ""}`;
  return {
    env: { HERMESH_STAR_PROMPT: "1", PATH: envPath, ...(onWindows ? { Path: envPath } : {}) },
    calls: () => (fs.existsSync(logFile) ? fs.readFileSync(logFile, "utf8").trim().split("\n").filter(Boolean) : []),
  };
}

async function setFastStarTimers(page: Page) {
  await page.evaluate(() => {
    const w = window as Window & { __hermeshStarIdleMs?: number; __hermeshStarArchiveIdleMs?: number; __hermeshStarThanksMs?: number };
    w.__hermeshStarIdleMs = 250;
    w.__hermeshStarArchiveIdleMs = 150;
    w.__hermeshStarThanksMs = 900;
    window.dispatchEvent(new Event("pointerdown"));
  });
}

test("GitHub star prompt: 1 local Her-dispatched agent task qualifies, waits out active questions, stars in one click via gh, and falls back to browser without gh auth", async () => {
  const gh = createFakeGh("unstarred");
  const profile1 = fs.mkdtempSync(path.join(os.tmpdir(), "hmdesk-star1-"));
  let { app, page } = await launch(undefined, { profile: profile1, env: gh.env });
  await setFastStarTimers(page);

  const card = () => page.getByTestId("github-star-card");
  await expect(page.getByRole("heading", { name: "概览", level: 1 })).toBeVisible();

  // Before qualification (only 2 clean sessions in fixture, 0 Her-dispatched): nothing checks or prompts.
  await page.waitForTimeout(450);
  await expect(card()).toHaveCount(0);
  expect(gh.calls()).toEqual([]);

  // Start 1 coding-agent task on this local computer dispatched from Her (`parentRelationship: "her"`).
  const started = await page.evaluate(
    async (parentId) => {
      const stRes = await fetch("app://hermesh/api/hermesh.local.v1.LocalService/GetStatus", {
        method: "POST",
        headers: { "content-type": "application/json" },
        body: "{}",
      });
      const st = (await stRes.json()) as { localMachineId: string };
      const startRes = await fetch("app://hermesh/api/hermesh.session.v1.SessionService/StartSession", {
        method: "POST",
        headers: { "content-type": "application/json" },
        body: JSON.stringify({
          commandId: `star-e2e-${Date.now()}`,
          machineId: st.localMachineId,
          projectId: "demo",
          title: "Her 派的本机活",
          modelSelection: { instanceId: "gemini" },
          initialPrompt: "say 办妥了",
          parentSessionId: parentId,
          parentRelationship: "her",
        }),
      });
      return (await startRes.json()) as { session?: { sessionId: string } };
    },
    fixture.sessions["写 hello"],
  );
  expect(started.session?.sessionId).toBeTruthy();

  // Wait until the Her-dispatched local coding-agent task settles cleanly in Recently Finished.
  await expect(page.getByRole("region", { name: "最近完成" })).toContainText("Her 派的本机活", { timeout: 30_000 });

  // Guardrail: "选颜色" is still waiting for the owner's answer, so the star prompt holds off.
  await page.waitForTimeout(500);
  await expect(card()).toHaveCount(0);

  // Answering the waiting question clears all blockers; after brief idle, the one-click star card appears.
  const needs = page.getByRole("region", { name: "需要你处理" });
  await needs.getByRole("listitem").filter({ hasText: "选颜色" }).getByRole("button", { name: "蓝", exact: true }).click();
  await expect(card()).toBeVisible({ timeout: 10_000 });
  await expect(card()).toContainText("觉得 Hermesh 好用吗？");
  await expect(card()).toContainText("点一下即可通过本机 GitHub CLI 为我们点亮 Star。");

  // Clicking "一键点亮 Star" runs `gh api -X PUT user/starred/hermeshai/hermesh`, thanks in place, and auto-closes.
  await card().getByRole("button", { name: "一键点亮 Star" }).click();
  await expect(card()).toContainText("已点亮 Star，感谢支持！");
  expect(gh.calls()).toEqual([
    "api --hostname github.com user/starred/hermeshai/hermesh --silent",
    "api --hostname github.com -X PUT user/starred/hermeshai/hermesh --silent",
  ]);
  await expect(card()).toHaveCount(0, { timeout: 5_000 });
  await app.close();

  // Relaunching the same profile stays permanently dismissed without calling `gh` again.
  ({ app, page } = await launch(undefined, { profile: profile1, env: gh.env }));
  await setFastStarTimers(page);
  await page.waitForTimeout(450);
  await expect(card()).toHaveCount(0);
  expect(gh.calls()).toHaveLength(2);
  await app.close();

  // A fresh profile against an account that already starred the repo silently records dismissal and never shows the card.
  const profile2 = fs.mkdtempSync(path.join(os.tmpdir(), "hmdesk-star2-"));
  ({ app, page } = await launch(undefined, { profile: profile2, env: gh.env }));
  await setFastStarTimers(page);
  await expect
    .poll(() => page.evaluate(() => window.localStorage.getItem("hermesh.github-star.dismissed")))
    .toBe("1");
  await expect(card()).toHaveCount(0);
  await app.close();

  // Without `gh` login, the card offers the browser action and opens https://github.com/hermeshai/hermesh externally.
  const unauthGh = createFakeGh("unauthenticated");
  const profile3 = fs.mkdtempSync(path.join(os.tmpdir(), "hmdesk-star3-"));
  ({ app, page } = await launch(undefined, { profile: profile3, env: unauthGh.env }));
  await app.evaluate(({ shell }) => {
    (globalThis as unknown as { __openedUrls: string[] }).__openedUrls = [];
    shell.openExternal = async (url: string) => {
      (globalThis as unknown as { __openedUrls: string[] }).__openedUrls.push(url);
    };
  });
  await setFastStarTimers(page);
  await expect(card()).toBeVisible({ timeout: 10_000 });
  await expect(card()).toContainText("去 GitHub 点 Star");
  await card().getByRole("button", { name: "去 GitHub 点 Star" }).click();
  await expect(card()).toHaveCount(0);
  const opened = await app.evaluate(() => (globalThis as unknown as { __openedUrls: string[] }).__openedUrls);
  expect(opened).toEqual(["https://github.com/hermeshai/hermesh"]);
  await app.close();
});
