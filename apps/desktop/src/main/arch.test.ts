import assert from "node:assert/strict";
import fs from "node:fs";
import path from "node:path";
import test from "node:test";
import { allowed, forward } from "./gateway.ts";

const desktopRoot = path.resolve(import.meta.dirname, "../..");
const repoRoot = path.resolve(desktopRoot, "../..");

function walkCodeFiles(dir: string): string[] {
  const out: string[] = [];
  for (const ent of fs.readdirSync(dir, { withFileTypes: true })) {
    const full = path.join(dir, ent.name);
    if (ent.isDirectory()) {
      if (ent.name === "node_modules" || ent.name === "dist" || ent.name === "out") continue;
      out.push(...walkCodeFiles(full));
    } else if (/\.(ts|tsx)$/.test(ent.name) && !ent.name.includes(".test.")) {
      out.push(full);
    }
  }
  return out.sort();
}

test("gateway allows LocalService and SessionService RPCs while blocking signing stream RPCs", async () => {
  assert.equal(allowed("/hermesh.local.v1.LocalService/GetStatus"), true);
  assert.equal(allowed("/hermesh.session.v1.SessionService/GetSession"), true);
  assert.equal(allowed("/hermesh.local.v1.LocalService/WatchSigningRequests"), false);
  assert.equal(allowed("/hermesh.local.v1.LocalService/CompleteSigningRequest"), false);
  assert.equal(allowed("/hermesh.local.v1.LocalService/ReportLocalUpdate"), false);
  assert.equal(allowed("/hermesh.relay.v1.RelayService/Connect"), false);
  assert.equal(allowed("/../hermesh.local.v1.LocalService/GetStatus"), false);

  const blockedRes = await forward(
    new Request("http://localhost/api", { method: "POST" }),
    "/hermesh.local.v1.LocalService/WatchSigningRequests",
    "/nonexistent.sock",
    {},
  );
  assert.equal(blockedRes.status, 403);
});

test("renderer and shared browser packages never import Node/Electron APIs or signing RPCs", () => {
  const roots = [
    path.join(desktopRoot, "src/renderer/src"),
    path.join(repoRoot, "packages/core/src"),
    path.join(repoRoot, "packages/ui/src"),
    path.join(repoRoot, "packages/her-client/src"),
    path.join(repoRoot, "packages/her-protocol/src"),
  ];
  const forbiddenImport = /^\s*import\s+(?:[^"']*from\s+)?["'](?:electron|node:[^"']+|fs|net|child_process|http|https|os|tls)["']/m;
  const forbiddenSigning = /\b(?:WatchSigningRequests|CompleteSigningRequest|ReportLocalUpdate)\b/;

  for (const root of roots) {
    for (const file of walkCodeFiles(root)) {
      const rel = path.relative(repoRoot, file);
      const src = fs.readFileSync(file, "utf8");
      assert.equal(forbiddenImport.test(src), false, `${rel} must not import Node or Electron runtime modules`);
      assert.equal(forbiddenSigning.test(src), false, `${rel} must never touch signer stream RPCs`);
      assert.equal(/\bprocess\.platform\b/.test(src), false, `${rel} must not branch on process.platform`);
    }
  }
});

test("every BrowserWindow enforces sandbox, contextIsolation, nodeIntegration=false, and strict CSP", () => {
  const windowsSrc = fs.readFileSync(path.join(desktopRoot, "src/main/windows.ts"), "utf8");
  assert.match(windowsSrc, /sandbox:\s*true/);
  assert.match(windowsSrc, /contextIsolation:\s*true/);
  assert.match(windowsSrc, /nodeIntegration:\s*false/);

  const creations = [...windowsSrc.matchAll(/new BrowserWindow\(\{([\s\S]*?)\}\)/g)];
  assert.ok(creations.length >= 5, "expected BrowserWindow constructors in windows.ts");
  for (const [full, body] of creations) {
    const usesHelper = /webPreferences:\s*webPreferences\(\)/.test(body);
    const inlineHardened =
      /sandbox:\s*true/.test(body) &&
      /contextIsolation:\s*true/.test(body) &&
      /nodeIntegration:\s*false/.test(body);
    assert.ok(usesHelper || inlineHardened, `BrowserWindow missing hardened webPreferences:\n${full}`);
  }

  const mainSrc = fs.readFileSync(path.join(desktopRoot, "src/main/index.ts"), "utf8");
  assert.match(mainSrc, /default-src 'self'/);
  assert.match(mainSrc, /connect-src 'self'/);
  assert.match(mainSrc, /object-src 'none'; base-uri 'none'; frame-ancestors 'none'/);
  // External https images are allowed as <img> only; markdown never auto-fetches remote scripts/frames.
  const mdSrc = fs.readFileSync(path.join(desktopRoot, "src/renderer/src/session/Markdown.tsx"), "utf8");
  assert.equal(/dangerouslySetInnerHTML/.test(mdSrc), false, "Markdown.tsx must not inject raw HTML");
});

test("process.platform branching stays confined to the frozen main/preload seam allowlist", () => {
  const allowedPlatformFiles = new Set([
    "apps/desktop/src/main/computer.ts",
    "apps/desktop/src/main/ipc.ts",
    "apps/desktop/src/main/paths.ts",
    "apps/desktop/src/main/perf.ts",
    "apps/desktop/src/main/platform/index.ts",
    "apps/desktop/src/main/platform/linux.ts",
    "apps/desktop/src/main/platform/mac.ts",
    "apps/desktop/src/main/platform/win.ts",
    "apps/desktop/src/main/sessionFiles.ts",
    "apps/desktop/src/main/signin.ts",
    "apps/desktop/src/main/star.ts",
    "apps/desktop/src/main/updater.ts",
    "apps/desktop/src/preload/index.ts",
  ]);
  for (const file of walkCodeFiles(path.join(desktopRoot, "src"))) {
    const rel = path.relative(repoRoot, file).replaceAll(path.sep, "/");
    const lines = fs
      .readFileSync(file, "utf8")
      .split("\n")
      .filter((l) => !l.trimStart().startsWith("//") && !l.trimStart().startsWith("*"));
    if (lines.some((l) => /\bprocess\.platform\b/.test(l))) {
      assert.ok(allowedPlatformFiles.has(rel), `${rel} branches on process.platform outside the platform seam; move OS logic into src/main/platform/`);
    }
  }
});

function walkCssFiles(dir: string): string[] {
  const out: string[] = [];
  for (const ent of fs.readdirSync(dir, { withFileTypes: true })) {
    const full = path.join(dir, ent.name);
    if (ent.isDirectory()) out.push(...walkCssFiles(full));
    else if (ent.name.endsWith(".css")) out.push(full);
  }
  return out.sort();
}

test("shimmer, pulse, wave and spin @keyframes stay frozen outside app.css so running rows share one global phase", () => {
  const frozenNonGlobal = new Set([
    "composer.css:bgcSpinArc",
    "cat.css:cat-blink",
    "cat.css:cat-wave-arm",
    "cat.css:cat-wave-body",
    "cat.css:cat-wave-ear-l",
    "cat.css:cat-wave-ear-r",
    "ink.css:fr-spin",
    "ink.css:fr-sweep",
    "settings.css:net-chip-pulse",
    "tray.css:tp-blink",
    "sheets.css:wk-spin",
  ]);
  const motionRe = /sweep|shimmer|shine|pulse|blink|wave|spin/i;
  for (const file of walkCssFiles(path.join(desktopRoot, "src/renderer/src"))) {
    const base = path.basename(file);
    if (base === "app.css") continue;
    const src = fs.readFileSync(file, "utf8");
    for (const m of src.matchAll(/@keyframes\s+([\w-]+)/g)) {
      const name = m[1];
      if (motionRe.test(name)) {
        assert.ok(
          frozenNonGlobal.has(`${base}:${name}`),
          `${base} defines ad-hoc motion @keyframes "${name}"; reuse shared phase-aligned primitives in styles/app.css instead`,
        );
      }
    }
  }
});

export function findUndefinedCssVars(defined: Set<string>, cssSources: Array<{ rel: string; src: string }>): string[] {
  const missing: string[] = [];
  for (const { rel, src } of cssSources) {
    const clean = src.replace(/\/\*[\s\S]*?\*\//g, "");
    for (const m of clean.matchAll(/var\(\s*(--[a-zA-Z0-9_-]+)\s*\)/g)) {
      const token = m[1];
      if (token.startsWith("--shiki-")) continue;
      if (!defined.has(token)) missing.push(`${rel}: undefined CSS variable ${token}`);
    }
  }
  return missing;
}

export function findLightOnlyThemeTokens(rel: string, cssText: string, invariantTokens: Set<string>): string[] {
  const rootBlock = cssText.match(/^:root\{([\s\S]*?)\n\}/m)?.[1] ?? "";
  const darkIdx = cssText.indexOf("@media (prefers-color-scheme:dark)");
  const darkPart = darkIdx >= 0 ? cssText.slice(darkIdx) : "";
  const darkVars = new Set([...darkPart.matchAll(/(--[a-zA-Z0-9_-]+)\s*:/g)].map((m) => m[1]));
  const missing: string[] = [];
  for (const [, name, rawVal] of rootBlock.matchAll(/(--[a-zA-Z0-9_-]+)\s*:\s*([^;}\n]+)/g)) {
    const val = rawVal.trim();
    if (invariantTokens.has(name) || /^var\(--/.test(val)) continue;
    if (!/#[0-9a-fA-F]{3,8}\b|\brgba?\(|\bhsla?\(/.test(val)) continue;
    if (!darkVars.has(name)) {
      missing.push(`${rel}: light color token "${name}: ${val}" lacks a dark-mode override under @media (prefers-color-scheme:dark)`);
    }
  }
  return missing;
}

test("CSS variables resolve across desktop and console, light tokens pair with dark overrides, and non-theme hex colors stay frozen", () => {
  const brandVars = new Set(
    [...fs.readFileSync(path.join(repoRoot, "packages/ui/src/brand.css"), "utf8").matchAll(/(--[a-zA-Z0-9_-]+)\s*:/g)].map((m) => m[1]),
  );

  for (const appDir of ["apps/desktop/src/renderer/src", "her/apps/console/src"]) {
    const absApp = path.join(repoRoot, appDir);
    const defined = new Set(brandVars);
    const cssSources: Array<{ rel: string; src: string }> = [];
    for (const file of walkCssFiles(absApp)) {
      const rel = path.relative(repoRoot, file).replaceAll(path.sep, "/");
      const src = fs.readFileSync(file, "utf8");
      cssSources.push({ rel, src });
      for (const m of src.matchAll(/(--[a-zA-Z0-9_-]+)\s*:/g)) defined.add(m[1]);
    }
    for (const file of walkCodeFiles(absApp)) {
      const src = fs.readFileSync(file, "utf8");
      for (const m of src.matchAll(/["'](--[a-zA-Z0-9_-]+)["']\s*:/g)) defined.add(m[1]);
    }
    assert.deepEqual(findUndefinedCssVars(defined, cssSources), []);
  }

  // Fault injection: typo'd var(--wiin2) without fallback must be caught.
  assert.equal(findUndefinedCssVars(new Set(["--win2"]), [{ rel: "probe.css", src: ".x{background:var(--wiin2)}" }]).length, 1);

  const invariantBrandTokens = new Set(["--touch"]);
  for (const themeSheet of ["apps/desktop/src/renderer/src/styles/app.css", "her/apps/console/src/styles/base.css"]) {
    const src = fs.readFileSync(path.join(repoRoot, themeSheet), "utf8");
    assert.deepEqual(findLightOnlyThemeTokens(themeSheet, src, invariantBrandTokens), []);
  }

  // Fault injection: adding a light-only surface color token without dark override must fail.
  assert.equal(
    findLightOnlyThemeTokens(
      "probe-theme.css",
      ":root{\n  --new-card:#ffffff;\n}\n@media (prefers-color-scheme:dark){:root{\n  --win:#111114;\n}}",
      invariantBrandTokens,
    ).length,
    1,
  );

  const themeRoots = new Set(["apps/desktop/src/renderer/src/styles/app.css", "her/apps/console/src/styles/base.css"]);
  const frozenHexCounts: Record<string, number> = {
    "apps/desktop/src/renderer/src/firstrun/firstrun.css": 3,
    "apps/desktop/src/renderer/src/firstrun/ink.css": 37,
    "apps/desktop/src/renderer/src/her/her.css": 43,
    "apps/desktop/src/renderer/src/her/preview/preview.css": 4,
    "apps/desktop/src/renderer/src/her/progress.css": 1,
    "apps/desktop/src/renderer/src/importReminder.css": 2,
    "apps/desktop/src/renderer/src/overview/overview.css": 29,
    "apps/desktop/src/renderer/src/screen/screen.css": 2,
    "apps/desktop/src/renderer/src/session/composer.css": 6,
    "apps/desktop/src/renderer/src/session/files/files.css": 67,
    "apps/desktop/src/renderer/src/session/markdown/markdown.css": 4,
    "apps/desktop/src/renderer/src/session/presence.css": 14,
    "apps/desktop/src/renderer/src/session/session.css": 3,
    "apps/desktop/src/renderer/src/settings/settings.css": 70,
    "apps/desktop/src/renderer/src/sheets/sheets.css": 3,
    "apps/desktop/src/renderer/src/styles/quoting.css": 2,
    "apps/desktop/src/renderer/src/tray.css": 1,
    "her/apps/console/src/styles/customize.css": 6,
    "her/apps/console/src/styles/settings.css": 1,
    "her/apps/console/src/yours/yours.css": 1,
  };

  for (const appDir of ["apps/desktop/src/renderer/src", "her/apps/console/src"]) {
    for (const file of walkCssFiles(path.join(repoRoot, appDir))) {
      const rel = path.relative(repoRoot, file).replaceAll(path.sep, "/");
      if (themeRoots.has(rel)) continue;
      const clean = fs.readFileSync(file, "utf8").replace(/\/\*[\s\S]*?\*\//g, "");
      const count = [...clean.matchAll(/#[0-9a-fA-F]{3,8}\b/g)].length;
      const allowedCount = frozenHexCounts[rel] ?? 0;
      assert.ok(
        count <= allowedCount,
        `${rel} has ${count} hardcoded #hex colors (frozen baseline: ${allowedCount}); define light + dark semantic tokens in app.css/base.css instead`,
      );
    }
  }
});
