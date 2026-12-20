import { defineConfig } from "@playwright/test";

// The new-session streaming benchmark: see stream.spec.ts.
export default defineConfig({
  testDir: ".",
  testMatch: "stream.spec.ts",
  workers: 1,
  timeout: 20 * 60_000,
  reporter: [["list"]],
  outputDir: "results/test-results",
});
