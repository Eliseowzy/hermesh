// Fast static checks for iOS Swift sources and Localizable.xcstrings (`make lint-swift`, CI `changes`, and tests):
// 1. Every user-facing SwiftUI / String(localized:) literal is registered in Localizable.xcstrings with all 5 languages
//    (en, zh-Hans, ja, ko, de) and matching %@ / %lld format specifiers.
// 2. No SwiftUI `.repeatForever` or unpaused `TimelineView(.animation)` in Views/ (#126 62625af8: 64.7% -> 2.8% CPU; use LayerLoop / SpriteLoop).
// 3. No `LazyVStack` inside SessionPage.swift or HerConversation.swift (7e777f3a: blank session viewport on switch).
// 4. No `try!`, `as!`, or unstable `ForEach(..., id: \.offset)` / inline `UUID()` identities (#142, #155).
import fs from "node:fs";
import path from "node:path";
import { fileURLToPath, pathToFileURL } from "node:url";

const repoRoot = path.resolve(path.dirname(fileURLToPath(import.meta.url)), "../..");
const iosRoot = path.join(repoRoot, "apps/ios/Hermesh");

const ALLOWED_CONTINUOUS_ONBOARDING = new Set(["Views/Onboarding/Ink.swift"]);
const CONVERSATION_STREAM_VIEWS = new Set(["Views/Session/SessionPage.swift", "Views/Her/HerConversation.swift"]);

// Full-bleed media/remote-screen canvases and onboarding hero pieces that intentionally pin dark/light chrome.
const ALLOWED_FORCED_COLOR_SCHEME_VIEWS = new Set([
  "Views/Onboarding/GuidePieces.swift",
  "Views/Onboarding/OnboardingView.swift",
  "Views/Screen/ScreenControlView.swift",
  "Views/Session/SessionImages.swift",
]);

// Frozen baseline of raw Color(red:|white:) / UIColor(red:|white:) literals in Views/; new views must use adaptive semantic tokens.
const FROZEN_RAW_SWIFT_COLORS = {
  "Views/Components/Components.swift": 30,
  "Views/Components/EnvironmentBadge.swift": 37,
  "Views/Her/HerConnectors.swift": 1,
  "Views/Her/HerPages.swift": 8,
  "Views/Her/HerSettings.swift": 1,
  "Views/Her/HerView.swift": 2,
  "Views/Main/LinkMapView.swift": 1,
  "Views/Main/MainView.swift": 1,
  "Views/Main/OverviewView.swift": 1,
  "Views/Main/StatsPages.swift": 1,
  "Views/Onboarding/GuidePieces.swift": 4,
  "Views/Onboarding/Ink.swift": 8,
  "Views/Onboarding/OnboardingView.swift": 1,
  "Views/Session/CodeBlockRuns.swift": 15,
  "Views/Session/Diagram.swift": 1,
  "Views/Session/PresenceView.swift": 1,
  "Views/Session/SessionPage.swift": 5,
  "Views/Session/SessionView.swift": 4,
  "Views/Session/SessionsView.swift": 10,
  "Views/Sheets/AccountSheet.swift": 3,
  "Views/Sheets/SearchSheet.swift": 4,
};

const SWIFTPM_L10N_TARGETS = [
  "packages/HermeshKit/Sources/HermeshSessions",
  "packages/HermeshKit/Sources/HermeshKit",
  "packages/HermeshKit/Sources/HermeshHer",
  "apps/signer/macos/Sources/HermeshSigner",
];

// Frozen baseline of pre-existing static `ForEach(..., id: \.offset)` usages; counts may only shrink, never grow (#155).
const FROZEN_FOREACH_OFFSET = {
  "Views/Components/Components.swift": 2,
  "Views/Her/HerComposer.swift": 1,
  "Views/Her/HerConversation.swift": 1,
  "Views/Her/HerOnboardingView.swift": 1,
  "Views/Onboarding/GuidePieces.swift": 1,
  "Views/Session/Markdown.swift": 11,
  "Views/Session/SessionFiles.swift": 1,
  "Views/Session/SessionImages.swift": 5,
  "Views/Session/SessionPage.swift": 1,
  "Views/Session/SessionView.swift": 3,
  "Views/Session/SessionsView.swift": 1,
  "Views/Session/Tools.swift": 1,
  "Views/Sheets/AccountSheet.swift": 1,
  "Views/Sheets/EraseView.swift": 1,
  "Views/Sheets/FolderBrowser.swift": 1,
  "Views/Sheets/SheetHost.swift": 3,
  "Views/Sheets/WakeSheet.swift": 1,
};

// Frozen baselines for iOS HIG narrow-viewport & accessibility layout contracts (docs/ios-hig-contract.md);
// counts may only shrink, never grow.
const FROZEN_SEGMENTED_COUNT_BADGES = {
  "Views/Sheets/SheetHost.swift": 1,
};

const FROZEN_LABELED_CONTENT_BUTTONS = {
  "Views/Links/Environments.swift": 2,
  "Views/Links/ProviderMaintenanceView.swift": 1,
};

const FROZEN_UNLABELED_ICON_MENUS = {
  "Views/Session/SessionMigrationViews.swift": 1,
};

const PROPER_NOUNS = new Set([
  "Hermesh", "Her", "GitHub", "Google", "Apple", "Claude", "Claude Code", "Codex",
  "Antigravity", "Google Antigravity", "Qoder", "DeepSeek", "Qwen", "Qwen Code", "QwenPaw",
  "MiniMax", "TestFlight", "Mac", "macOS", "iPhone", "iOS", "Linux", "Windows",
  "HTTPS", "HTTP", "SSH", "MCP", "JSON", "CLI", "API", "OAuth", "QUIC", "Markdown",
  "Safari", "Chrome", "Face ID", "Touch ID", "Xcode", "OK", "ID", "URL", "IP",
]);

function walkSwift(dir) {
  const out = [];
  for (const ent of fs.readdirSync(dir, { withFileTypes: true })) {
    const full = path.join(dir, ent.name);
    if (ent.isDirectory()) out.push(...walkSwift(full));
    else if (ent.name.endsWith(".swift")) out.push(full);
  }
  return out.sort();
}

function findBalancedBrace(s, openIdx) {
  let depth = 0;
  let inStr = false;
  for (let i = openIdx; i < s.length; i++) {
    const c = s[i];
    if (inStr) {
      if (c === "\\") {
        i++;
        continue;
      }
      if (c === '"') inStr = false;
    } else if (c === '"') {
      inStr = true;
    } else if (c === "{") {
      depth++;
    } else if (c === "}") {
      depth--;
      if (depth === 0) return i;
    }
  }
  return -1;
}

function findUntintedListRowButtons(bodySrc, lineOf) {
  const locs = [];
  if (!/\b(?:List|Form)\b/.test(bodySrc)) return locs;
  const re = /\bButton\b/g;
  let m;
  while ((m = re.exec(bodySrc)) !== null) {
    let i = m.index + 6;
    while (i < bodySrc.length && /\s/.test(bodySrc[i])) i++;
    let labelStart = -1;
    if (bodySrc[i] === "{") {
      const actEnd = findBalancedBrace(bodySrc, i);
      if (actEnd < 0) continue;
      const lm = /^\s*label\s*:\s*\{/.exec(bodySrc.slice(actEnd + 1, actEnd + 40));
      if (!lm) continue;
      labelStart = actEnd + 1 + lm[0].length - 1;
    } else if (bodySrc[i] === "(") {
      let pDepth = 0;
      let j = i;
      let inStr = false;
      for (; j < bodySrc.length; j++) {
        const c = bodySrc[j];
        if (inStr) {
          if (c === "\\") {
            j++;
            continue;
          }
          if (c === '"') inStr = false;
        } else if (c === '"') {
          inStr = true;
        } else if (c === "(") {
          pDepth++;
        } else if (c === ")") {
          pDepth--;
          if (pDepth === 0) break;
        }
      }
      if (j >= bodySrc.length) continue;
      const tm = /^\s*\{/.exec(bodySrc.slice(j + 1, j + 40));
      if (tm) labelStart = j + 1 + tm[0].length - 1;
    }
    if (labelStart < 0) continue;
    const labelEnd = findBalancedBrace(bodySrc, labelStart);
    if (labelEnd < 0) continue;
    const labelBody = bodySrc.slice(labelStart + 1, labelEnd);
    if (!/\.foregroundStyle\(\s*\.primary\s*\)|\bFolderLabel\s*\(|\bLabeledContent\s*[\(\{]/.test(labelBody)) continue;

    const nl0 = bodySrc.indexOf("\n", labelEnd);
    let tail = nl0 >= 0 ? `${bodySrc.slice(labelEnd + 1, nl0)}\n` : "";
    let k = nl0 >= 0 ? nl0 + 1 : bodySrc.length;
    while (k < bodySrc.length) {
      const nl = bodySrc.indexOf("\n", k);
      const line = bodySrc.slice(k, nl < 0 ? bodySrc.length : nl).trim();
      if (line.startsWith(".")) {
        tail += `${line}\n`;
        let pos = k + bodySrc.slice(k).indexOf(".");
        while (pos < bodySrc.length && bodySrc[pos] !== "\n") {
          if (bodySrc[pos] === "{") {
            const end = findBalancedBrace(bodySrc, pos);
            if (end > pos) {
              pos = end + 1;
              continue;
            }
          }
          pos++;
        }
        k = pos < bodySrc.length && bodySrc[pos] === "\n" ? pos + 1 : pos;
      } else if (line.startsWith("//")) {
        k = nl < 0 ? bodySrc.length : nl + 1;
      } else {
        break;
      }
    }
    if (!/\.(?:tint|buttonStyle)\s*\(/.test(tail)) {
      locs.push(lineOf(m.index));
    }
  }
  return locs;
}

export function checkSwiftFile(rel, src) {
  const errors = [];
  const offsetLocs = [];
  const rawColorLocs = [];
  const previewIdx = src.search(/^\s*#Preview\b/m);
  const nonPreviewLineCount = previewIdx >= 0 ? src.slice(0, previewIdx).split("\n").length : Infinity;
  const lines = src.split("\n");
  for (let i = 0; i < lines.length; i++) {
    const trimmed = lines[i].trimStart();
    if (trimmed.startsWith("//")) continue;
    const loc = `apps/ios/Hermesh/${rel}:${i + 1}`;
    const inBody = i + 1 <= nonPreviewLineCount;

    if (rel.startsWith("Views/")) {
      if (trimmed.includes(".repeatForever") && !ALLOWED_CONTINUOUS_ONBOARDING.has(rel)) {
        errors.push(`${loc}: SwiftUI .repeatForever evaluates the page every display frame (#126); use LayerLoop or SpriteLoop instead.`);
      }
      if (/TimelineView\(\s*\.animation\s*\)/.test(trimmed) && !ALLOWED_CONTINUOUS_ONBOARDING.has(rel)) {
        errors.push(`${loc}: unpaused TimelineView(.animation) burns CPU continuously (#126); use LayerLoop/SpriteLoop or pass paused:.`);
      }
      if (CONVERSATION_STREAM_VIEWS.has(rel) && /\bLazyVStack\b/.test(trimmed)) {
        errors.push(`${loc}: LazyVStack inside conversation streams causes blank viewports on session switch (7e777f3a); use tail-windowed VStack.`);
      }
      if (
        inBody &&
        !ALLOWED_FORCED_COLOR_SCHEME_VIEWS.has(rel) &&
        (/preferredColorScheme\(\s*\.(?:light|dark)\s*\)/.test(trimmed) ||
          /\.environment\(\s*\\\.colorScheme\s*,\s*\.(?:light|dark)\s*\)/.test(trimmed))
      ) {
        errors.push(`${loc}: forcing .light/.dark colorScheme breaks user appearance settings; adapt to @Environment(\\.colorScheme) instead.`);
      }
      if (inBody && /\b(?:Color|UIColor)\(\s*(?:red|white)\s*:/.test(trimmed)) {
        rawColorLocs.push(loc);
      }
    }

    if (/\btry!/.test(trimmed)) {
      errors.push(`${loc}: force-try (try!) can crash the iOS app; handle the error explicitly.`);
    }
    if (/\bas!\s+[A-Z_]/.test(trimmed)) {
      errors.push(`${loc}: force-cast (as!) can crash the iOS app; use conditional as? with a safe fallback.`);
    }
    if (/\bForEach\b[^\n]*\bid:\s*\{\s*_\s+in\s+UUID\(\)/.test(trimmed)) {
      errors.push(`${loc}: unstable ForEach identity resets scroll position on model updates (#155); key rows by stable domain ID.`);
    }
    if (/\bForEach\b[^\n]*\bid:\s*\\\.offset\b/.test(trimmed)) {
      offsetLocs.push(loc);
    }
  }
  const allowedOffsets = FROZEN_FOREACH_OFFSET[rel] ?? 0;
  for (const loc of offsetLocs.slice(allowedOffsets)) {
    errors.push(`${loc}: unstable ForEach(..., id: \\.offset) exceeds frozen baseline (${allowedOffsets}) (#155); key rows by stable domain ID.`);
  }
  if (rel.startsWith("Views/")) {
    const allowedColors = FROZEN_RAW_SWIFT_COLORS[rel] ?? 0;
    for (const loc of rawColorLocs.slice(allowedColors)) {
      errors.push(`${loc}: raw Color/UIColor RGB literal exceeds frozen baseline (${allowedColors}); use adaptive semantic theme colors.`);
    }

    const bodySrc = previewIdx >= 0 ? src.slice(0, previewIdx) : src;
    const lineOf = (idx) => `apps/ios/Hermesh/${rel}:${bodySrc.slice(0, idx).split("\n").length}`;

    // 1. No parenthesized dynamic counts `(\(...))` inside `.pickerStyle(.segmented)` (truncates on Duo ~320pt & German).
    const segCountLocs = [];
    for (const m of bodySrc.matchAll(/Picker\([^)]*\)\s*\{([\s\S]*?)\}\s*\.pickerStyle\(\s*\.segmented\s*\)/g)) {
      if (/\(\s*\\\([^)]+\)\s*\)/.test(m[1])) {
        segCountLocs.push(lineOf(m.index));
      }
    }
    const allowedSegCounts = FROZEN_SEGMENTED_COUNT_BADGES[rel] ?? 0;
    for (const loc of segCountLocs.slice(allowedSegCounts)) {
      errors.push(
        `${loc}: segmented Picker embeds parenthesized dynamic count (\\(...)) which truncates on narrow iPhone/Duo screens (docs/ios-hig-contract.md); put counts in Section header instead.`,
      );
    }

    // 2. No `Button` inside `LabeledContent { ... } label:` value closures (collapses vertically to bottom-left on narrow columns).
    const lcButtonLocs = [];
    for (const m of bodySrc.matchAll(/LabeledContent\s*\{([\s\S]*?)\}\s*label\s*:/g)) {
      if (/\bButton\s*[\(\{]/.test(m[1])) {
        lcButtonLocs.push(lineOf(m.index));
      }
    }
    const allowedLcButtons = FROZEN_LABELED_CONTENT_BUTTONS[rel] ?? 0;
    for (const loc of lcButtonLocs.slice(allowedLcButtons)) {
      errors.push(
        `${loc}: LabeledContent value closure contains a Button, causing vertical left-aligned collapse on narrow Duo/Dynamic Type columns (docs/ios-hig-contract.md); use an explicit HStack with .fixedSize() or a full-row Button.`,
      );
    }

    // 3. No bare icon-only `Menu { ... } label: { Image(systemName: ...) }` without `.accessibilityLabel(...)`.
    const iconMenuLocs = [];
    for (const m of bodySrc.matchAll(/Menu\s*\{[\s\S]*?\}\s*label:\s*\{\s*Image\(systemName:[^}]+\)\s*(?:\.[a-zA-Z0-9_]+\([^)]*\)\s*)*\}([\s\S]{0,160})/g)) {
      if (!m[0].includes(".accessibilityLabel(")) {
        iconMenuLocs.push(lineOf(m.index));
      }
    }
    const allowedIconMenus = FROZEN_UNLABELED_ICON_MENUS[rel] ?? 0;
    for (const loc of iconMenuLocs.slice(allowedIconMenus)) {
      errors.push(
        `${loc}: icon-only Menu lacks .accessibilityLabel(...) (docs/ios-hig-contract.md); prefer a labeled filter pill or attach .accessibilityLabel.`,
      );
    }

    // 4. No structured `Button` row in a `List`/`Form` view using `.foregroundStyle(.primary)` / `FolderLabel` / `LabeledContent`
    //    without `.tint(.primary)` or `.buttonStyle(...)` (List's default cell ButtonStyle tints hierarchical styles blue).
    for (const loc of findUntintedListRowButtons(bodySrc, lineOf)) {
      errors.push(
        `${loc}: List/Form Button row uses hierarchical .primary / FolderLabel / LabeledContent without .tint(.primary) or .buttonStyle(...), tinting row text AccentColor blue (docs/ios-hig-contract.md).`,
      );
    }
  }
  return errors;
}

export function parseSwiftLocalizedLiterals(src) {
  const previewIdx = src.search(/^\s*#Preview\b/m);
  const body = previewIdx >= 0 ? src.slice(0, previewIdx) : src;
  const callRe = /(?:\b(?:Text|Button|Label|navigationTitle|confirmationDialog|alert)\(\s*"|String\(\s*localized:\s*")/g;
  const out = [];
  let m;
  while ((m = callRe.exec(body)) !== null) {
    const start = m.index;
    const lineStart = body.lastIndexOf("\n", start) + 1;
    if (body.slice(lineStart, start).trimStart().startsWith("//")) continue;
    let i = start + m[0].length;
    const segments = [];
    let cur = "";
    let interpolated = false;
    let ok = true;
    while (i < body.length) {
      const ch = body[i];
      if (ch === "\\" && i + 1 < body.length) {
        const nxt = body[i + 1];
        if (nxt === "(") {
          interpolated = true;
          segments.push(cur);
          cur = "";
          i += 2;
          let depth = 1;
          let inStr = false;
          while (i < body.length && depth > 0) {
            const c2 = body[i];
            if (inStr) {
              if (c2 === "\\") {
                i += 2;
                continue;
              }
              if (c2 === '"') inStr = false;
            } else {
              if (c2 === '"') inStr = true;
              else if (c2 === "(") depth++;
              else if (c2 === ")") depth--;
            }
            i++;
          }
          continue;
        }
        if (nxt === "n") {
          cur += "\n";
          i += 2;
          continue;
        }
        if (nxt === "t") {
          cur += "\t";
          i += 2;
          continue;
        }
        if (nxt === '"' || nxt === "\\" || nxt === "'") {
          cur += nxt;
          i += 2;
          continue;
        }
        ok = false;
        break;
      }
      if (ch === '"') {
        segments.push(cur);
        break;
      }
      if (ch === "\n") {
        ok = false;
        break;
      }
      cur += ch;
      i++;
    }
    if (ok && i < body.length && body[i] === '"') {
      const line = body.slice(0, start).split("\n").length;
      out.push({ line, segments, interpolated });
    }
    callRe.lastIndex = i + 1;
  }
  return out;
}

export function findMissingSwiftLiterals(swiftFiles, xcKeys, prefix = "apps/ios/Hermesh", catalogName = "Localizable.xcstrings") {
  const keyList = [...xcKeys];
  const missing = [];
  const escapeRe = (s) => s.replace(/[.*+?^${}()|[\]\\]/g, "\\$&");
  for (const { rel, src } of swiftFiles) {
    for (const { line, segments, interpolated } of parseSwiftLocalizedLiterals(src)) {
      if (!interpolated) {
        const text = segments[0];
        if (!/[A-Za-z]{3,}/.test(text) || PROPER_NOUNS.has(text)) continue;
        if (!xcKeys.has(text)) missing.push(`${prefix}/${rel}:${line}: "${text}" missing from ${catalogName}`);
      } else {
        if (!segments.some((sg) => /[A-Za-z]{3,}/.test(sg))) continue;
        const pat =
          "^" +
          segments.map((sg) => escapeRe(sg).replace(/%/g, "%%?")).join("(?:%(?:\\d+\\$)?(?:lld|llu|ld|lu|\\.[0-9]+f|[@dDuUxXoOfFeEgGcCsSp]))") +
          "$";
        const reg = new RegExp(pat);
        if (!keyList.some((k) => reg.test(k))) {
          missing.push(`${prefix}/${rel}:${line}: "${segments.join("\\(...)")}" missing from ${catalogName}`);
        }
      }
    }
  }
  return missing;
}

export function parseDotStrings(text) {
  const map = new Map();
  const re = /^\s*"((?:[^"\\]|\\.)*)"\s*=\s*"((?:[^"\\]|\\.)*)"\s*;/gm;
  const unesc = (x) => x.replace(/\\n/g, "\n").replace(/\\t/g, "\t").replace(/\\"/g, '"').replace(/\\\\/g, "\\");
  let m;
  while ((m = re.exec(text)) !== null) {
    map.set(unesc(m[1]), unesc(m[2]));
  }
  return map;
}

export function checkSwiftPmStringsBundle(targetRel, byLang, swiftFiles) {
  const langs = ["zh-Hans", "ja", "ko", "de"];
  const specRe = /%(?:\d+\$)?(?:lld|llu|ld|lu|\.[0-9]+f|[@dDuUxXoOfFeEgGcCsSp])/g;
  const normSpecs = (s) => [...(s.match(specRe) ?? [])].map((x) => x.replace(/^%\d+\$/, "%")).sort();
  const errors = [];
  const baseMap = byLang["zh-Hans"] ?? new Map();
  const baseKeys = new Set(baseMap.keys());

  for (const lng of langs) {
    const cur = byLang[lng] ?? new Map();
    for (const key of baseKeys) {
      if (!cur.has(key)) {
        errors.push(`${targetRel}/Resources/${lng}.lproj/Localizable.strings: missing key ${JSON.stringify(key)}`);
        continue;
      }
      const val = cur.get(key);
      if (!val || !val.trim()) {
        errors.push(`${targetRel}/Resources/${lng}.lproj/Localizable.strings: empty translation for ${JSON.stringify(key)}`);
        continue;
      }
      const wantSpecs = normSpecs(key);
      const gotSpecs = normSpecs(val);
      if (JSON.stringify(gotSpecs) !== JSON.stringify(wantSpecs)) {
        errors.push(
          `${targetRel}/Resources/${lng}.lproj/Localizable.strings: specifier mismatch on ${JSON.stringify(key)}: expected [${wantSpecs.join(",")}], got [${gotSpecs.join(",")}]`,
        );
      }
    }
    for (const key of cur.keys()) {
      if (!baseKeys.has(key)) {
        errors.push(`${targetRel}/Resources/${lng}.lproj/Localizable.strings: extra key ${JSON.stringify(key)} absent from zh-Hans`);
      }
    }
  }
  errors.push(...findMissingSwiftLiterals(swiftFiles, baseKeys, targetRel, `${targetRel}/Resources/*.lproj/Localizable.strings`));
  return errors;
}

export function checkXcstringsCompletenessAndSpecifiers(strings) {
  const iosLangs = ["zh-Hans", "ja", "ko", "de"];
  const specRe = /%(?:\d+\$)?(?:lld|llu|ld|lu|\.[0-9]+f|[@dDuUxXoOfFeEgGcCsSp])/g;
  const normSpecs = (s) => [...(s.match(specRe) ?? [])].map((x) => x.replace(/^%\d+\$/, "%")).sort();
  const collectUnits = (u) => {
    if (!u) return [];
    const cur = u.stringUnit?.value !== undefined ? [u.stringUnit.value] : [];
    const plurals = Object.values(u.variations?.plural ?? {}).flatMap(collectUnits);
    return [...cur, ...plurals];
  };
  const errors = [];
  for (const [key, entry] of Object.entries(strings)) {
    if (entry.shouldTranslate === false || !/[A-Za-z]/.test(key)) continue;
    const enSpecs = normSpecs(key);
    for (const lng of iosLangs) {
      const loc = entry.localizations?.[lng];
      const vals = collectUnits(loc);
      if (vals.length === 0 || vals.some((v) => !v.trim())) {
        errors.push(`Localizable.xcstrings (${lng}): missing translation for ${JSON.stringify(key)}`);
        continue;
      }
      const hasPlural = Boolean(loc?.variations?.plural);
      for (const v of vals) {
        const got = normSpecs(v);
        if (JSON.stringify(got) !== JSON.stringify(enSpecs) && !(hasPlural && enSpecs.includes("%lld"))) {
          errors.push(`Localizable.xcstrings (${lng}): specifier mismatch on ${JSON.stringify(key)}: expected [${enSpecs.join(",")}], got [${got.join(",")}]`);
        }
      }
    }
  }
  return errors;
}

export function lintSwiftRepo(root = iosRoot) {
  const errors = [];
  const swiftFilesForL10n = [];
  for (const file of walkSwift(root)) {
    const rel = path.relative(root, file).replaceAll(path.sep, "/");
    const src = fs.readFileSync(file, "utf8");
    errors.push(...checkSwiftFile(rel, src));
    if (!path.basename(file).includes("Demo") && !path.basename(file).includes("Preview")) {
      swiftFilesForL10n.push({ rel, src });
    }
  }
  const xc = JSON.parse(fs.readFileSync(path.join(root, "Localizable.xcstrings"), "utf8")).strings;
  errors.push(...findMissingSwiftLiterals(swiftFilesForL10n, new Set(Object.keys(xc))));
  errors.push(...checkXcstringsCompletenessAndSpecifiers(xc));

  for (const targetRel of SWIFTPM_L10N_TARGETS) {
    const absTarget = path.join(repoRoot, targetRel);
    const byLang = {};
    for (const lng of ["zh-Hans", "ja", "ko", "de"]) {
      const p = path.join(absTarget, "Resources", `${lng}.lproj/Localizable.strings`);
      byLang[lng] = parseDotStrings(fs.readFileSync(p, "utf8"));
    }
    const swiftFiles = walkSwift(absTarget).map((f) => ({
      rel: path.relative(absTarget, f).replaceAll(path.sep, "/"),
      src: fs.readFileSync(f, "utf8"),
    }));
    errors.push(...checkSwiftPmStringsBundle(targetRel, byLang, swiftFiles));
  }
  return errors;
}

if (process.argv[1] && import.meta.url === pathToFileURL(fs.realpathSync(process.argv[1])).href) {
  const errors = lintSwiftRepo();
  if (errors.length > 0) {
    for (const err of errors) console.error(err);
    process.exit(1);
  }
  console.log("lint-swift: ok");
}
