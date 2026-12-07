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
