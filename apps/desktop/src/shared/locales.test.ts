import assert from "node:assert/strict";
import fs from "node:fs";
import path from "node:path";
import { test } from "node:test";

// Every language has the same text as English, the source: the same keys
// (plural forms aside, which differ by language), each with the same
// {{values}} and <tags>.

const desktop = path.join(import.meta.dirname, "..", "locales");
const core = path.join(import.meta.dirname, "..", "..", "..", "..", "packages", "core", "src", "locales");
const languages = ["zh-CN", "ja", "ko", "de"];

/** The files of each namespace, by language: core's, and the desktop app's. */
function namespaces(): { ns: string; file: (lng: string) => string }[] {
  return [
    { ns: "core", file: (lng) => path.join(core, `${lng}.json`) },
    ...fs.readdirSync(path.join(desktop, "en")).map((f) => ({ ns: path.basename(f, ".json"), file: (lng: string) => path.join(desktop, lng, f) })),
  ];
}

/** Each text by its key, plural forms ("files_one", "files_other") under one key ("files"). */
function texts(file: string): Map<string, string[]> {
  const out = new Map<string, string[]>();
  const walk = (o: Record<string, unknown>, prefix: string) => {
    for (const [k, v] of Object.entries(o)) {
      if (typeof v === "string") {
        const key = prefix + k.replace(/_(zero|one|two|few|many|other)$/, "");
        out.set(key, [...(out.get(key) ?? []), v]);
      } else if (v && typeof v === "object") walk(v as Record<string, unknown>, `${prefix}${k}.`);
      else assert.fail(`${file}: ${prefix}${k} is neither text nor a group`);
    }
  };
  walk(JSON.parse(fs.readFileSync(file, "utf8")), "");
  return out;
}

/** The {{values}} and <tags> a text uses. */
function slots(s: string): string[] {
  return [...new Set([...s.matchAll(/\{\{\s*([\w.]+)[^}]*\}\}|<\/?(\w+)\s*\/?>/g)].map((m) => m[1] ?? `<${m[2]}>`))].sort();
}

test("every language has English's keys, no others, and the same values and tags", () => {
  for (const { ns, file } of namespaces()) {
    const en = texts(file("en"));
    for (const lng of languages) {
      const other = texts(file(lng));
      assert.deepEqual([...other.keys()].sort(), [...en.keys()].sort(), `${lng}/${ns}: keys`);
      for (const [key, forms] of en) {
        const want = slots(forms.join(" ")).filter((s) => s !== "count");
        const got = slots(other.get(key)!.join(" ")).filter((s) => s !== "count");
        assert.deepEqual(got, want, `${lng}/${ns}: ${key}`);
      }
    }
  }
});

test("tags around text aren't HTML's empty elements, which <Trans> can't wrap around text", () => {
  const empty = ["area", "base", "br", "col", "embed", "hr", "img", "input", "link", "meta", "param", "source", "track", "wbr"];
  for (const { ns, file } of namespaces()) {
    for (const lng of ["en", ...languages]) {
      for (const [key, forms] of texts(file(lng))) {
        for (const m of forms.join(" ").matchAll(/<(\w+)>/g)) assert.ok(!empty.includes(m[1]), `${lng}/${ns}: ${key} wraps text in <${m[1]}>`);
      }
    }
  }
});

test("English plural forms come in pairs", () => {
  for (const { ns, file } of namespaces()) {
    const keys = new Set<string>();
    const walk = (o: Record<string, unknown>, prefix: string) => {
      for (const [k, v] of Object.entries(o)) typeof v === "string" ? keys.add(prefix + k) : walk(v as Record<string, unknown>, `${prefix}${k}.`);
    };
    walk(JSON.parse(fs.readFileSync(file("en"), "utf8")), "");
    for (const k of keys) {
      if (k.endsWith("_one")) assert.ok(keys.has(k.replace(/_one$/, "_other")), `en/${ns}: ${k} without _other`);
      if (k.endsWith("_other")) assert.ok(keys.has(k.replace(/_other$/, "_one")), `en/${ns}: ${k} without _one`);
    }
  }
});

test("a Windows or Linux variant stands in for a key that exists, and takes its place on that system", async () => {
  const { systemWords } = await import("./words.ts");
  for (const { ns, file } of namespaces()) {
    const keys = texts(file("en"));
    for (const key of keys.keys()) {
      if (key.endsWith("_win")) assert.ok(keys.has(key.slice(0, -4)), `${ns}: ${key} has no ${key.slice(0, -4)}`);
      if (key.endsWith("_linux")) assert.ok(keys.has(key.slice(0, -6)), `${ns}: ${key} has no ${key.slice(0, -6)}`);
      // What Windows words differently, Linux does too: neither is a Mac, nor the other.
      if (key.endsWith("_win")) assert.ok(keys.has(`${key.slice(0, -4)}_linux`), `${ns}: ${key} has no Linux variant`);
    }
    for (const lang of ["en", "zh-CN", "ja", "ko", "de"]) {
      for (const [key, text] of texts(file(lang))) if (key.endsWith("_linux")) assert.doesNotMatch(String(text), /Windows|\bPC\b|Touch ID|\bMac\b|TPM/, `${ns} ${lang}: ${key}`);
    }
  }
  const words = { thisMac: "This Mac", thisMac_win: "This PC", thisMac_linux: "This Computer", n: { files_one: "a file", files_win_one: "a PC file", files_other: "files" } };
  assert.deepEqual(systemWords(words, "win"), { thisMac: "This PC", n: { files_one: "a PC file", files_other: "files" } });
  assert.deepEqual(systemWords(words, "linux"), { thisMac: "This Computer", n: { files_one: "a file", files_other: "files" } });
});

test("iPhone first-use Her local AI consent covers provider, model, data and purpose in EN and ZH while desktop has no backend consent gate", () => {
  const enHer = JSON.parse(fs.readFileSync(path.join(desktop, "en", "her.json"), "utf8"));
  const zhHer = JSON.parse(fs.readFileSync(path.join(desktop, "zh-CN", "her.json"), "utf8"));
  const jaHer = JSON.parse(fs.readFileSync(path.join(desktop, "ja", "her.json"), "utf8"));
  const koHer = JSON.parse(fs.readFileSync(path.join(desktop, "ko", "her.json"), "utf8"));
  const deHer = JSON.parse(fs.readFileSync(path.join(desktop, "de", "her.json"), "utf8"));
  assert.equal(enHer.aiSharing, undefined);
  assert.equal(zhHer.aiSharing, undefined);
  assert.equal(jaHer.aiSharing, undefined);
  assert.equal(koHer.aiSharing, undefined);
  assert.equal(deHer.aiSharing, undefined);

  const iosStringsPath = path.join(import.meta.dirname, "..", "..", "..", "ios", "Hermesh", "Localizable.xcstrings");
  const xc = JSON.parse(fs.readFileSync(iosStringsPath, "utf8")).strings as Record<string, { localizations?: Record<string, { stringUnit?: { value?: string } }> }>;
  const iosKey = Object.keys(xc).find((k) => k.startsWith("Provider: %@\nModel: %@\n\nData:"));
  assert.ok(iosKey, "iOS Localizable.xcstrings must contain the Her local first-use provider/model/data/purpose disclosure");
  assert.match(iosKey, /Purpose:/);
  assert.doesNotMatch(iosKey, /expires when Her restarts/i);
  assert.doesNotMatch(iosKey, /revoke/i);
  assert.equal(xc["Revoke Third-Party AI Sharing"], undefined);
  assert.equal(xc["Review Third-Party AI Sharing"], undefined);
  const zhIOS = xc[iosKey]?.localizations?.["zh-Hans"]?.stringUnit?.value ?? "";
  assert.match(zhIOS, /供应商：%1\$@/);
  assert.match(zhIOS, /模型：%2\$@/);
  assert.match(zhIOS, /数据：/);
  assert.match(zhIOS, /用途：/);
  assert.doesNotMatch(zhIOS, /重启后授权失效/);
  assert.doesNotMatch(zhIOS, /撤回/);

  const iosFallbackKey = Object.keys(xc).find((k) => k.startsWith("Data: messages, chat history, images, attachment contents"));
  assert.ok(iosFallbackKey, "iOS Localizable.xcstrings must contain the fallback local first-use disclosure");
  assert.match(iosFallbackKey, /Purpose:/);
  const zhIOSFallback = xc[iosFallbackKey]?.localizations?.["zh-Hans"]?.stringUnit?.value ?? "";
  assert.match(zhIOSFallback, /数据：/);
  assert.match(zhIOSFallback, /用途：/);

  const jaIOS = xc[iosKey]?.localizations?.ja?.stringUnit?.value ?? "";
  assert.match(jaIOS, /プロバイダ:\s*%1\$@/);
  assert.match(jaIOS, /モデル:\s*%2\$@/);
  assert.match(jaIOS, /データ:/);
  assert.match(jaIOS, /目的:/);
  const jaIOSFallback = xc[iosFallbackKey]?.localizations?.ja?.stringUnit?.value ?? "";
  assert.match(jaIOSFallback, /データ:/);
  assert.match(jaIOSFallback, /目的:/);

  const koIOS = xc[iosKey]?.localizations?.ko?.stringUnit?.value ?? "";
  assert.match(koIOS, /프로바이더:\s*%1\$@/);
  assert.match(koIOS, /모델:\s*%2\$@/);
  assert.match(koIOS, /데이터:/);
  assert.match(koIOS, /목적:/);
  const koIOSFallback = xc[iosFallbackKey]?.localizations?.ko?.stringUnit?.value ?? "";
  assert.match(koIOSFallback, /데이터:/);
  assert.match(koIOSFallback, /목적:/);

  const deIOS = xc[iosKey]?.localizations?.de?.stringUnit?.value ?? "";
  assert.match(deIOS, /Anbieter:\s*%1\$@/);
  assert.match(deIOS, /Modell:\s*%2\$@/);
  assert.match(deIOS, /Daten:/);
  assert.match(deIOS, /Zweck:/);
  const deIOSFallback = xc[iosFallbackKey]?.localizations?.de?.stringUnit?.value ?? "";
  assert.match(deIOSFallback, /Daten:/);
  assert.match(deIOSFallback, /Zweck:/);
});

test("Chinese calls a machine an environment (环境) and a coding agent an Agent provider (Agent 提供方)", () => {
  const old = /机器(?!人)|编码 ?agent/i;
  // Past releases' notes keep the words of their day.
  for (const { ns, file } of namespaces().filter((n) => n.ns !== "releases")) {
    for (const [key, forms] of texts(file("zh-CN"))) {
      for (const s of forms) assert.doesNotMatch(s, old, `zh-CN/${ns}: ${key}`);
    }
  }
  // The iPhone's, the signing panels' on Apple devices (HermeshKit) and on Windows and Linux (internal/preview).
  const repo = path.join(import.meta.dirname, "..", "..", "..", "..");
  for (const f of ["apps/ios/Hermesh/Localizable.xcstrings", "apps/ios/Hermesh/InfoPlist.xcstrings"]) {
    type Unit = { stringUnit?: { value?: string }; variations?: { plural?: Record<string, Unit> } };
    const strings = JSON.parse(fs.readFileSync(path.join(repo, f), "utf8")).strings as Record<string, { localizations?: Record<string, Unit> }>;
    const values = (u: Unit | undefined): string[] => (u ? [u.stringUnit?.value ?? "", ...Object.values(u.variations?.plural ?? {}).flatMap(values)] : []);
    for (const [key, s] of Object.entries(strings)) {
      for (const v of values(s.localizations?.["zh-Hans"])) assert.doesNotMatch(v, old, `${f}: ${key}`);
    }
  }
  const kit = fs.readFileSync(path.join(repo, "packages/HermeshKit/Sources/HermeshKit/Resources/zh-Hans.lproj/Localizable.strings"), "utf8");
  for (const line of kit.split("\n").filter((l) => l.includes(" = "))) assert.doesNotMatch(line.split(" = ")[1], old, `HermeshKit: ${line}`);
  const preview = JSON.parse(fs.readFileSync(path.join(repo, "internal/preview/locales/zh-CN.json"), "utf8")) as Record<string, string>;
  for (const [key, v] of Object.entries(preview)) assert.doesNotMatch(v, old, `internal/preview: ${key}`);

  for (const [lng, kitDir, forbidden] of [
    ["ja", "ja.lproj", /マシン/],
    ["ko", "ko.lproj", /머신/],
    ["de", "de.lproj", /\bMaschinen?\b/i],
  ] as const) {
    for (const { ns, file } of namespaces().filter((n) => n.ns !== "releases")) {
      for (const [key, forms] of texts(file(lng))) {
        for (const s of forms) assert.doesNotMatch(s, forbidden, `${lng}/${ns}: ${key}`);
      }
    }
    const kitStrings = fs.readFileSync(path.join(repo, `packages/HermeshKit/Sources/HermeshKit/Resources/${kitDir}/Localizable.strings`), "utf8");
    for (const line of kitStrings.split("\n").filter((l) => l.includes(" = "))) assert.doesNotMatch(line.split(" = ")[1], forbidden, `HermeshKit ${lng}: ${line}`);
    const prev = JSON.parse(fs.readFileSync(path.join(repo, `internal/preview/locales/${lng}.json`), "utf8")) as Record<string, string>;
    for (const [key, v] of Object.entries(prev)) assert.doesNotMatch(v, forbidden, `internal/preview ${lng}: ${key}`);
    for (const f of ["apps/ios/Hermesh/Localizable.xcstrings", "apps/ios/Hermesh/InfoPlist.xcstrings"]) {
      type Unit = { stringUnit?: { value?: string }; variations?: { plural?: Record<string, Unit> } };
      const strings = JSON.parse(fs.readFileSync(path.join(repo, f), "utf8")).strings as Record<string, { localizations?: Record<string, Unit> }>;
      const values = (u: Unit | undefined): string[] => (u ? [u.stringUnit?.value ?? "", ...Object.values(u.variations?.plural ?? {}).flatMap(values)] : []);
      for (const [key, s] of Object.entries(strings)) {
        for (const v of values(s.localizations?.[lng])) assert.doesNotMatch(v, forbidden, `${f} (${lng}): ${key}`);
      }
    }
  }
});

test("launch.ask has a single self-closing <project/> slot in every language for direct JSX splitting", () => {
  for (const lng of ["en", ...languages]) {
    const thread = JSON.parse(fs.readFileSync(path.join(desktop, lng, "thread.json"), "utf8")) as { launch: { ask: string } };
    const parts = thread.launch.ask.split(/<project\s*\/>/);
    assert.equal(parts.length, 2, `${lng}/thread.json launch.ask must contain exactly one <project/> placeholder`);
  }
});

test("HermeshKit Localizable.strings and internal/preview locales have identical key sets across all non-English languages", () => {
  const repo = path.join(import.meta.dirname, "..", "..", "..", "..");
  const parseStringsFile = (p: string) =>
    [...fs.readFileSync(p, "utf8").matchAll(/^"([^"]+)"\s*=\s*"([^"]*)"\s*;/gm)].map((m) => m[1]).sort();

  const kitRoot = path.join(repo, "packages/HermeshKit/Sources/HermeshKit/Resources");
  const zhKit = parseStringsFile(path.join(kitRoot, "zh-Hans.lproj/Localizable.strings"));
  assert.ok(zhKit.length > 100);
  for (const dir of ["ja.lproj", "ko.lproj", "de.lproj"]) {
    assert.deepEqual(parseStringsFile(path.join(kitRoot, `${dir}/Localizable.strings`)), zhKit, `HermeshKit ${dir} keys`);
  }

  const prevRoot = path.join(repo, "internal/preview/locales");
  const zhPrev = Object.keys(JSON.parse(fs.readFileSync(path.join(prevRoot, "zh-CN.json"), "utf8"))).sort();
  assert.ok(zhPrev.length > 100);
  for (const f of ["ja.json", "ko.json", "de.json"]) {
    assert.deepEqual(Object.keys(JSON.parse(fs.readFileSync(path.join(prevRoot, f), "utf8"))).sort(), zhPrev, `internal/preview ${f} keys`);
  }
});

test("active UI copy never reintroduces retired engineering noise or deprecated agent names", () => {
  const retiredZh = /拷贝\s*ID|复制\s*ID|目录内|目录外/;
  const retiredAny = /\bCopy\s+(?:Session\s+)?ID\b|\bGemini\s+CLI\b/i;

  for (const { ns, file } of namespaces().filter((n) => n.ns !== "releases")) {
    for (const lng of ["en", ...languages]) {
      for (const [key, forms] of texts(file(lng))) {
        for (const s of forms) {
          assert.doesNotMatch(s, retiredAny, `${lng}/${ns}: ${key}`);
          if (lng === "zh-CN") assert.doesNotMatch(s, retiredZh, `zh-CN/${ns}: ${key}`);
        }
      }
    }
  }

  const repo = path.join(import.meta.dirname, "..", "..", "..", "..");
  const xc = JSON.parse(fs.readFileSync(path.join(repo, "apps/ios/Hermesh/Localizable.xcstrings"), "utf8")).strings as Record<
    string,
    { localizations?: Record<string, { stringUnit?: { value?: string } }> }
  >;
  for (const [key, entry] of Object.entries(xc)) {
    assert.doesNotMatch(key, retiredAny, `Localizable.xcstrings key: ${key}`);
    const zh = entry.localizations?.["zh-Hans"]?.stringUnit?.value ?? "";
    assert.doesNotMatch(zh, retiredZh, `Localizable.xcstrings zh-Hans: ${key}`);
    assert.doesNotMatch(zh, retiredAny, `Localizable.xcstrings zh-Hans: ${key}`);
  }
});

export function parseProtoEnumVariants(protoSrc: string, enumName: string, prefix: string): string[] {
  const block = protoSrc.match(new RegExp(`\\benum\\s+${enumName}\\s*\\{([\\s\\S]*?)\\}`))?.[1] ?? "";
  const out: string[] = [];
  for (const m of block.matchAll(/^\s*([A-Z0-9_]+)\s*=\s*\d+\s*;/gm)) {
    const raw = m[1];
    out.push(raw.startsWith(prefix) ? raw.slice(prefix.length) : raw);
  }
  return out;
}

export function checkProtoEnumUiExhaustiveness(
  failureVariants: string[],
  blockVariants: string[],
  tsTextSrc: string,
  swiftTextSrc: string,
  tsStorageSrc: string,
): string[] {
  const errors: string[] = [];
  const toSwiftCase = (upper: string) =>
    upper
      .toLowerCase()
      .replace(/_([a-z0-9])/g, (_, ch: string) => ch.toUpperCase());

  const exemptFailures = new Set(["UNSPECIFIED", "UNKNOWN", "INTERRUPTED"]);
  for (const v of failureVariants) {
    if (exemptFailures.has(v)) continue;
    if (!new RegExp(`\\bcase\\s+FailureKind\\.${v}\\s*:`).test(tsTextSrc)) {
      errors.push(`packages/core/src/text.ts failureTitle missing explicit case FailureKind.${v}`);
    }
    if (!new RegExp(`\\[FailureKind\\.${v}\\]\\s*:`).test(tsTextSrc)) {
      errors.push(`packages/core/src/text.ts headlines missing explicit [FailureKind.${v}]`);
    }
    const sc = toSwiftCase(v);
    const swiftHits = [...swiftTextSrc.matchAll(new RegExp(`\\bcase\\s+[^:\\n]*\\.${sc}\\b`, "g"))].length;
    if (swiftHits < 2) {
      errors.push(`packages/HermeshKit/Sources/HermeshSessions/Text.swift must map .${sc} in both failureTitle and failureHeadline (found ${swiftHits})`);
    }
  }

  for (const b of blockVariants) {
    if (b === "UNSPECIFIED") continue;
    if (!new RegExp(`\\bcase\\s+WorkspaceBlock\\.${b}\\s*:`).test(tsStorageSrc)) {
      errors.push(`apps/desktop/src/renderer/src/settings/Storage.tsx blockText missing explicit case WorkspaceBlock.${b}`);
    }
  }
  return errors;
}

test("user-facing error and workspace-block switches across TypeScript and Swift exhaustively cover .proto enum variants", () => {
  const repo = path.join(import.meta.dirname, "..", "..", "..", "..");
  const sessionProto = fs.readFileSync(path.join(repo, "proto/hermesh/session/v1/session.proto"), "utf8");
  const machineProto = fs.readFileSync(path.join(repo, "proto/hermesh/machine/v1/machine.proto"), "utf8");
  const tsTextSrc = fs.readFileSync(path.join(repo, "packages/core/src/text.ts"), "utf8");
  const swiftTextSrc = fs.readFileSync(path.join(repo, "packages/HermeshKit/Sources/HermeshSessions/Text.swift"), "utf8");
  const tsStorageSrc = fs.readFileSync(path.join(repo, "apps/desktop/src/renderer/src/settings/Storage.tsx"), "utf8");

  const failureVariants = parseProtoEnumVariants(sessionProto, "FailureKind", "FAILURE_KIND_");
  const blockVariants = parseProtoEnumVariants(machineProto, "WorkspaceBlock", "WORKSPACE_BLOCK_");
  assert.ok(failureVariants.length >= 19);
  assert.ok(blockVariants.length >= 5);

  assert.deepEqual(checkProtoEnumUiExhaustiveness(failureVariants, blockVariants, tsTextSrc, swiftTextSrc, tsStorageSrc), []);

  // Fault injection: adding a new proto FailureKind or WorkspaceBlock without Desktop + iOS copy fails immediately.
  assert.equal(
    checkProtoEnumUiExhaustiveness([...failureVariants, "SANDBOX_DENIED"], [...blockVariants, "LOCKED"], tsTextSrc, swiftTextSrc, tsStorageSrc).length,
    4,
  );
});
