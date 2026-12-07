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

const PROPER_NOUNS = new Set([
  "Hermesh", "Her", "GitHub", "Google", "Apple", "Claude", "Claude Code", "Codex",
  "Antigravity", "Google Antigravity", "Qoder", "DeepSeek", "Qwen", "Qwen Code",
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

export function checkSwiftFile(rel, src) {
  const errors = [];
  const offsetLocs = [];
  const lines = src.split("\n");
  for (let i = 0; i < lines.length; i++) {
    const trimmed = lines[i].trimStart();
    if (trimmed.startsWith("//")) continue;
    const loc = `apps/ios/Hermesh/${rel}:${i + 1}`;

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

export function findMissingSwiftLiterals(swiftFiles, xcKeys) {
  const keyList = [...xcKeys];
  const missing = [];
  const escapeRe = (s) => s.replace(/[.*+?^${}()|[\]\\]/g, "\\$&");
  for (const { rel, src } of swiftFiles) {
    for (const { line, segments, interpolated } of parseSwiftLocalizedLiterals(src)) {
      if (!interpolated) {
        const text = segments[0];
        if (!/[A-Za-z]{3,}/.test(text) || PROPER_NOUNS.has(text)) continue;
        if (!xcKeys.has(text)) missing.push(`apps/ios/Hermesh/${rel}:${line}: "${text}" missing from Localizable.xcstrings`);
      } else {
        if (!segments.some((sg) => /[A-Za-z]{3,}/.test(sg))) continue;
        const pat =
          "^" +
          segments.map((sg) => escapeRe(sg).replace(/%/g, "%%?")).join("(?:%(?:\\d+\\$)?(?:lld|llu|ld|lu|\\.[0-9]+f|[@dDuUxXoOfFeEgGcCsSp]))") +
          "$";
        const reg = new RegExp(pat);
        if (!keyList.some((k) => reg.test(k))) {
          missing.push(`apps/ios/Hermesh/${rel}:${line}: "${segments.join("\\(...)")}" missing from Localizable.xcstrings`);
        }
      }
    }
  }
  return missing;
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
