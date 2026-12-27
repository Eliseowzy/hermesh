// Syncs shared iOS/monorepo assets into apps/harmony/entry/src/main/resources/ & bundles the TS SDK:
//   1. App icon PNG -> AppScope & entry base/media/app_icon.png
//   2. 5-language strings (en, de, ja, ko, zh-Hans) across 5 bundles -> rawfile/strings/<bundle>/<lang>.json
//   3. Shiki Highlighter (242 langs) & Mermaid Diagram bundles -> rawfile/{Highlighter,Diagram}/
//   4. Latin Modern Math font -> rawfile/fonts/latinmodern-math.otf
//   5. Agent, connector, channel & brand SVG/PNG icons -> rawfile/icons/
//   6. Monorepo TS SDK (apps/harmony/sdk/index.ts) via esbuild -> entry/src/main/ets/gen/hermesh_sdk.js + .d.ts
import { execFileSync } from "node:child_process";
import fs from "node:fs";
import { createRequire } from "node:module";
import path from "node:path";
import { fileURLToPath } from "node:url";

const here = path.dirname(fileURLToPath(import.meta.url));
const appDir = path.resolve(here, "..");
const repoRoot = path.resolve(appDir, "../..");
const rawDir = path.join(appDir, "entry/src/main/resources/rawfile");
const genDir = path.join(appDir, "entry/src/main/ets/gen");

fs.mkdirSync(rawDir, { recursive: true });
fs.mkdirSync(genDir, { recursive: true });

function copyDir(src, dst) {
  fs.rmSync(dst, { recursive: true, force: true });
  fs.mkdirSync(dst, { recursive: true });
  for (const ent of fs.readdirSync(src, { withFileTypes: true })) {
    const sp = path.join(src, ent.name);
    const dp = path.join(dst, ent.name);
    if (ent.isDirectory()) copyDir(sp, dp);
    else fs.copyFileSync(sp, dp);
  }
}

// 1. App icon
const appIconCandidates = [
  path.join(repoRoot, "apps/ios/Hermesh/Assets.xcassets/AppIcon.appiconset"),
  path.join(repoRoot, "apps/desktop/resources"),
];
let iconCopied = false;
for (const dir of appIconCandidates) {
  if (!fs.existsSync(dir)) continue;
  const png = fs.readdirSync(dir).find((f) => f.endsWith(".png"));
  if (png) {
    for (const target of [
      path.join(appDir, "AppScope/resources/base/media/app_icon.png"),
      path.join(appDir, "entry/src/main/resources/base/media/app_icon.png"),
    ]) {
      fs.mkdirSync(path.dirname(target), { recursive: true });
      fs.copyFileSync(path.join(dir, png), target);
    }
    iconCopied = true;
    break;
  }
}
if (!iconCopied) {
  // Minimal valid 1x1 dark PNG fallback so Hvigor resource compiler never fails.
  const minPng = Buffer.from(
    "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNk+M9QDwADhgGAWjR9awAAAABJRU5ErkJggg==",
    "base64",
  );
  for (const target of [
    path.join(appDir, "AppScope/resources/base/media/app_icon.png"),
    path.join(appDir, "entry/src/main/resources/base/media/app_icon.png"),
  ]) {
    fs.mkdirSync(path.dirname(target), { recursive: true });
    fs.writeFileSync(target, minPng);
  }
}

// 2. Build 5-language x 5-bundle localization tables from iOS catalogs + HermeshKit .strings + harmony.json
const catalogs = {
  app: path.join(repoRoot, "apps/ios/Hermesh/Localizable.xcstrings"),
  notifications: path.join(repoRoot, "apps/ios/HermeshNotifications/Localizable.xcstrings"),
};
const bundles = {};
function putStr(bundle, lang, key, val) {
  if (lang === "en" && val === key) return;
  bundles[bundle] ??= {};
  bundles[bundle][lang] ??= {};
  if (!(key in bundles[bundle][lang])) {
    bundles[bundle][lang][key] = val;
  }
}

for (const [bundle, file] of Object.entries(catalogs)) {
  if (!fs.existsSync(file)) continue;
  const doc = JSON.parse(fs.readFileSync(file, "utf8"));
  const strings = doc.strings ?? {};
  for (const [key, entry] of Object.entries(strings)) {
    const locs = entry?.localizations;
    if (!locs) continue;
    for (const [lang, loc] of Object.entries(locs)) {
      if (loc?.stringUnit?.value !== undefined) {
        putStr(bundle, lang, key, loc.stringUnit.value);
      } else if (loc?.variations?.plural) {
        const pl = {};
        for (const [form, v] of Object.entries(loc.variations.plural)) {
          if (v?.stringUnit?.value !== undefined) pl[form] = v.stringUnit.value;
        }
        putStr(bundle, lang, key, pl);
      }
    }
  }
}

const kitSources = path.join(repoRoot, "packages/HermeshKit/Sources");
const lineRe = /^\s*"((?:[^"\\]|\\.)*)"\s*=\s*"((?:[^"\\]|\\.)*)"\s*;/;
const unesc = (s) => s.replace(/\\"/g, '"').replace(/\\n/g, "\n").replace(/\\\\/g, "\\");
if (fs.existsSync(kitSources)) {
  for (const modName of fs.readdirSync(kitSources).sort()) {
    const resDir = path.join(kitSources, modName, "Resources");
    if (!fs.existsSync(resDir)) continue;
    for (const lproj of fs.readdirSync(resDir).filter((d) => d.endsWith(".lproj")).sort()) {
      const lang = lproj.slice(0, -".lproj".length);
      const sf = path.join(resDir, lproj, "Localizable.strings");
      if (!fs.existsSync(sf)) continue;
      for (const line of fs.readFileSync(sf, "utf8").split("\n")) {
        const m = line.match(lineRe);
        if (m) putStr(modName, lang, unesc(m[1]), unesc(m[2]));
      }
    }
  }
}

function phoneWord(lang, s) {
  switch (lang) {
    case "en":
      return s.replace(/(^|· )iPhone/g, "$1Phone").replace(/an iPhone/g, "a phone").replace(/iPhone/g, "phone");
    case "de":
      return s.replace(/iPhone/g, "Telefon");
    case "ja":
      return s.replace(/iPhone/g, "スマートフォン");
    case "ko":
      return s.replace(/iPhone/g, "휴대폰");
    case "zh-Hans":
      return s.replace(/这台 iPhone ?/g, "这部手机").replace(/ ?iPhone ?/g, "手机");
    default:
      return s;
  }
}

const overrides = JSON.parse(fs.readFileSync(path.join(appDir, "strings/harmony.json"), "utf8"));
for (const tables of Object.values(bundles)) {
  const allKeys = new Set();
  for (const tbl of Object.values(tables)) {
    for (const k of Object.keys(tbl)) allKeys.add(k);
  }
  const langs = ["en", ...Object.keys(tables).filter((l) => l !== "en")];
  for (const lang of langs) {
    tables[lang] ??= {};
    for (const key of allKeys) {
      if (!key.includes("iPhone")) continue;
      const val = tables[lang][key] ?? (lang === "en" ? key : undefined);
      if (val === undefined) continue;
      if (typeof val === "string") {
        tables[lang][key] = phoneWord(lang, val);
      } else if (val && typeof val === "object") {
        const mapped = {};
        for (const [fk, fv] of Object.entries(val)) mapped[fk] = phoneWord(lang, String(fv));
        tables[lang][key] = mapped;
      }
    }
  }
  for (const [key, byLang] of Object.entries(overrides)) {
    if (key === "_comment" || !byLang || typeof byLang !== "object") continue;
    for (const [lang, value] of Object.entries(byLang)) {
      tables[lang] ??= {};
      tables[lang][key] = value;
    }
  }
}

const stringsRoot = path.join(rawDir, "strings");
fs.rmSync(stringsRoot, { recursive: true, force: true });
let stringBundlesWritten = 0;
for (const [bundle, tables] of Object.entries(bundles)) {
  const bDir = path.join(stringsRoot, bundle);
  fs.mkdirSync(bDir, { recursive: true });
  for (const [lang, table] of Object.entries(tables)) {
    fs.writeFileSync(path.join(bDir, `${lang}.json`), JSON.stringify(table));
    stringBundlesWritten++;
  }
}

if (process.argv.includes("--strings-only")) {
  console.log(`› synced ${stringBundlesWritten} string tables (--strings-only)`);
  process.exit(0);
}

// 3. Highlighter & Diagram bundles (build via iOS scripts if not already built)
const iosHl = path.join(repoRoot, "apps/ios/build/Highlighter");
if (!fs.existsSync(path.join(iosHl, "langs/index.json"))) {
  execFileSync("/bin/bash", [path.join(repoRoot, "apps/ios/scripts/build-highlighter.sh")], {
    cwd: repoRoot,
    stdio: "inherit",
  });
}
copyDir(iosHl, path.join(rawDir, "Highlighter"));

const iosDiag = path.join(repoRoot, "apps/ios/build/Diagram");
if (!fs.existsSync(iosDiag)) {
  execFileSync("/bin/bash", [path.join(repoRoot, "apps/ios/scripts/build-diagram.sh")], {
    cwd: repoRoot,
    stdio: "inherit",
  });
}
copyDir(iosDiag, path.join(rawDir, "Diagram"));

// 4. Latin Modern Math font
const fontCandidates = [
  path.join(appDir, ".native-cache/fonts/latinmodern-math.otf"),
  path.join(repoRoot, "apps/android/build/androidmath/fonts/fonts/latinmodern-math.otf"),
];
const fontFound = fontCandidates.find((p) => fs.existsSync(p));
if (fontFound) {
  fs.mkdirSync(path.join(rawDir, "fonts"), { recursive: true });
  fs.copyFileSync(fontFound, path.join(rawDir, "fonts/latinmodern-math.otf"));
}

function flattenSvgForArkUI(rawSvg) {
  let out = rawSvg.replace(
    /<svg\s+((?:(?!xmlns=)[^>])*?\bx=["'][^"']+["'][^>]*?)>([\s\S]*?)<\/svg>/gi,
    (full, attrs, inner) => {
      const numAttr = (name) => {
        const m = new RegExp(`\\b${name}=["']([^"']+)["']`, "i").exec(attrs);
        return m ? Number.parseFloat(m[1]) : Number.NaN;
      };
      const vbMatch = /\bviewBox=["']([^"']+)["']/i.exec(attrs);
      if (!vbMatch) return full;
      const vb = vbMatch[1].trim().split(/[\s,]+/).map(Number.parseFloat);
      const x = Number.isFinite(numAttr("x")) ? numAttr("x") : 0;
      const y = Number.isFinite(numAttr("y")) ? numAttr("y") : 0;
      const w = numAttr("width");
      const h = numAttr("height");
      if (vb.length !== 4 || !vb.every(Number.isFinite) || !Number.isFinite(w) || !Number.isFinite(h)) {
        return full;
      }
      const [vx, vy, vw, vh] = vb;
      if (vw <= 0 || vh <= 0) return full;
      const s = Math.min(w / vw, h / vh);
      const tx = x + (w - vw * s) / 2 - vx * s;
      const ty = y + (h - vh * s) / 2 - vy * s;
      return `<g transform="translate(${tx.toFixed(3)} ${ty.toFixed(3)}) scale(${s.toFixed(5)})">${inner}</g>`;
    },
  );
  out = out.replace(/currentColor/g, "#18181B");
  return out;
}

// 5. Icons (Logos, Connectors, Channels, Brand SVG & PNG)
const xcassets = path.join(repoRoot, "apps/ios/Hermesh/Assets.xcassets");
const iconsOut = path.join(rawDir, "icons");
fs.rmSync(iconsOut, { recursive: true, force: true });
fs.mkdirSync(iconsOut, { recursive: true });
let iconCount = 0;
if (fs.existsSync(xcassets)) {
  const normName = (prefix, file) =>
    `${prefix}_${path.parse(file).name.toLowerCase().replace(/[^a-z0-9]+/g, "_")}${path.extname(file).toLowerCase()}`;
  for (const [dir, prefix] of [
    ["Logos", "logo"],
    ["Connectors", "connector"],
    ["Channels", "channel"],
    [".", "brand"],
  ]) {
    const base = path.join(xcassets, dir);
    if (!fs.existsSync(base)) continue;
    for (const set of fs.readdirSync(base).filter((d) => d.endsWith(".imageset"))) {
      const setDir = path.join(base, set);
      for (const file of fs.readdirSync(setDir).filter((f) => f.endsWith(".svg") || f.endsWith(".png"))) {
        const srcFile = path.join(setDir, file);
        const dstFile = path.join(iconsOut, normName(prefix, file));
        if (file.toLowerCase().endsWith(".svg")) {
          fs.writeFileSync(dstFile, flattenSvgForArkUI(fs.readFileSync(srcFile, "utf8")));
        } else {
          fs.copyFileSync(srcFile, dstFile);
        }
        iconCount++;
      }
    }
  }
}

// 6. Bundle apps/harmony/sdk/index.ts -> entry/src/main/ets/gen/hermesh_sdk.js + .d.ts (offline via workspace Vite)
const sdkEntry = path.join(appDir, "sdk/index.ts");
const sdkDts = path.join(appDir, "sdk/hermesh_sdk.d.ts");
if (fs.existsSync(sdkEntry)) {
  const { build } = createRequire(path.join(repoRoot, "apps/desktop/package.json"))("vite");
  const protoPkg = path.join(repoRoot, "packages/proto");
  const protobufDir = fs.realpathSync(path.join(protoPkg, "node_modules/@bufbuild/protobuf"));
  await build({
    configFile: false,
    logLevel: "warn",
    resolve: {
      alias: [
        ...["local", "session", "identity", "machine", "screen", "publish", "her"].map((m) => ({
          find: `@hermesh/proto/${m}`,
          replacement: path.join(protoPkg, `src/gen/hermesh/${m}/v1/${m}_pb.ts`),
        })),
        {
          find: "@bufbuild/protobuf/codegenv2",
          replacement: path.join(protobufDir, "dist/esm/codegenv2/index.js"),
        },
        {
          find: "@bufbuild/protobuf/wkt",
          replacement: path.join(protobufDir, "dist/esm/wkt/index.js"),
        },
        {
          find: "@bufbuild/protobuf",
          replacement: path.join(protobufDir, "dist/esm/index.js"),
        },
        {
          find: "@hermesh/her-protocol",
          replacement: path.join(repoRoot, "packages/her-protocol/src/index.ts"),
        },
        {
          find: "@hermesh/her-client/text",
          replacement: path.join(repoRoot, "packages/her-client/src/text.ts"),
        },
        {
          find: "@hermesh/her-client",
          replacement: path.join(repoRoot, "packages/her-client/src/index.ts"),
        },
        {
          find: /^@hermesh\/core\/(.*)$/,
          replacement: path.join(repoRoot, "packages/core/src/$1.ts"),
        },
      ],
    },
    build: {
      outDir: genDir,
      emptyOutDir: true,
      minify: false,
      sourcemap: false,
      target: "es2022",
      lib: {
        entry: sdkEntry,
        formats: ["es"],
        fileName: () => "hermesh_sdk.js",
      },
      rollupOptions: {
        external: [],
      },
    },
  });
  if (fs.existsSync(sdkDts)) {
    fs.copyFileSync(sdkDts, path.join(genDir, "hermesh_sdk.d.ts"));
  }
}

console.log(`› synced ${stringBundlesWritten} string tables, ${iconCount} icons, Highlighter, Diagram, and SDK`);
