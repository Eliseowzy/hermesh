import { test, expect } from "@playwright/test";
import fs from "node:fs";
import path from "node:path";
import { launch } from "./app";

test("Pilot is off until enabled in Explore, with a separate sidebar action", async () => {
  test.skip(process.platform !== "darwin");
  const dir = path.resolve(import.meta.dirname, "../../pilot/macos/.build/assistant");
  const built = fs.existsSync(path.join(dir, "Her Pilot.app/Contents/MacOS/PilotAssistant"));
  const { app, page } = await launch(undefined, { env: { HERMESH_PILOT_DEV_DIR: dir } });
  try {
    const launchPilot = page.getByRole("button", { name: "Her Pilot", exact: true });
    await expect(launchPilot).toHaveCount(0);
    expect(await page.evaluate(() => window.hermesh?.pilot?.("enable"))).toBe(false);
    const [settings] = await Promise.all([app.waitForEvent("window"), page.evaluate(() => window.hermesh?.openSettings("explore"))]);
    const toggle = settings.getByRole("switch", { name: "Her Pilot" });
    await expect(toggle).toHaveAttribute("aria-checked", "false");
    if (built) {
      expect(await settings.evaluate(() => window.hermesh?.pilot?.("settings"))).toBe(true);
      expect(await page.evaluate(() => window.hermesh?.pilot?.("show"))).toBe(false);
    }
    await toggle.click();
    await expect(launchPilot).toBeVisible();
    if (built) expect(await page.evaluate(() => window.hermesh?.pilot?.("show"))).toBe(true);
    await expect(page.locator(".side-foot")).toBeVisible();
    await toggle.click();
    await expect(launchPilot).toHaveCount(0);
    expect(await page.evaluate(() => window.hermesh?.pilot?.("show"))).toBe(false);
  } finally {
    await app.close();
  }
});
