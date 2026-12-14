import assert from "node:assert/strict";
import fs from "node:fs";
import path from "node:path";
import test from "node:test";
import { fileURLToPath } from "node:url";
import { Linter } from "eslint";
import tseslint from "typescript-eslint";
import {
  checkPromptEvalGate,
  collectPromptToolSurface,
  discoverKnownEvalTools,
  sha256Text,
  validatePromptEvalCases,
  verifyPromptEvalAttestation,
} from "./check-prompt-eval.mjs";
import { checkRepoHygiene, checkShellPortability, checkTextHygiene } from "./check-repo-hygiene.mjs";
import { compareBaselines } from "./eslint-baseline.mjs";
import { hermeshPlugin } from "./eslint-hermesh-plugin.mjs";
import {
  checkSwiftFile,
  checkSwiftPmStringsBundle,
  checkXcstringsCompletenessAndSpecifiers,
  findMissingSwiftLiterals,
  lintSwiftRepo,
  parseDotStrings,
} from "./lint-swift.mjs";

const repoRoot = path.resolve(path.dirname(fileURLToPath(import.meta.url)), "../..");

function lintTsx(code) {
  const linter = new Linter({ configType: "flat" });
  return linter.verify(
    code,
    [
      {
        files: ["**/*.tsx"],
        languageOptions: {
          parser: tseslint.parser,
          parserOptions: { ecmaFeatures: { jsx: true } },
        },
        plugins: { hermesh: hermeshPlugin },
        rules: {
          "hermesh/no-silent-promise-catch": "error",
          "hermesh/no-sync-window-close": "error",
          "hermesh/require-effect-cleanup": "error",
          "hermesh/no-unlocalized-jsx-attr": "error",
          "hermesh/no-hardcoded-theme-color": "error",
        },
      },
    ],
    "Probe.tsx",
  );
}

test("no-silent-promise-catch rejects empty .catch() but permits documented or handled catches", () => {
  assert.equal(lintTsx("rpc().catch(() => {});").length, 1);
  assert.equal(lintTsx("rpc().catch(() => undefined);").length, 1);
  assert.equal(lintTsx("rpc().catch(() => { /* best-effort teardown */ });").length, 0);
  assert.equal(lintTsx("rpc().catch((e) => setError(String(e)));").length, 0);
});

test("no-sync-window-close rejects synchronous click close (36660b40) but permits setTimeout and post-await close", () => {
  assert.equal(lintTsx("export const B = () => <button onClick={() => window.close()} />;").length, 1);
  assert.equal(lintTsx("export const B = () => <button onClick={() => setTimeout(() => window.close(), 0)} />;").length, 0);
  assert.equal(
    lintTsx("export async function leave() { await api.leave(); window.close(); }").length,
    0,
  );
});

test("require-effect-cleanup rejects uncleaned listeners/intervals/observers while permitting cleanup returns and once/signal", () => {
  assert.equal(lintTsx('useEffect(() => { window.addEventListener("resize", fn); }, []);').length, 1);
  assert.equal(lintTsx("useEffect(() => { setInterval(fn, 1000); }, []);").length, 1);
  assert.equal(lintTsx("useEffect(() => { const ro = new ResizeObserver(fn); ro.observe(el); }, []);").length, 1);
  assert.equal(
    lintTsx('useEffect(() => { window.addEventListener("resize", fn); return () => window.removeEventListener("resize", fn); }, []);').length,
    0,
  );
  assert.equal(lintTsx('useEffect(() => { window.addEventListener("click", fn, { once: true }); }, []);').length, 0);
  assert.equal(lintTsx('useEffect(() => { window.addEventListener("click", fn, { signal: ac.signal }); }, []);').length, 0);
});

test("no-unlocalized-jsx-attr rejects hardcoded English UI labels while allowing technical placeholders", () => {
  assert.equal(lintTsx('export const B = () => <button aria-label="Previous" title="Close Settings" />;').length, 2);
  assert.equal(
    lintTsx('export const I = () => <input placeholder="http://127.0.0.1:7890" title="localhost, 127.0.0.1" />;').length,
    0,
  );
  assert.equal(lintTsx('export const B = () => <button aria-label={t("files.prevImage")} />;').length, 0);
});

test("no-hardcoded-theme-color rejects #hex, rgb/rgba, and white/black inline JSX styles while allowing semantic var(--...) tokens", () => {
  assert.equal(lintTsx('export const B = () => <div style={{ background: "#fff", color: "rgba(0,0,0,0.8)" }} />;').length, 2);
  assert.equal(lintTsx('export const B = () => <div style={{ borderColor: "black" }} />;').length, 1);
  assert.equal(
    lintTsx('export const B = () => <div style={{ background: "var(--win2)", color: "var(--l1)", borderColor: "transparent" }} />;').length,
    0,
  );
});

test("compareBaselines forbids growing existing frozen rules while allowing newly introduced rules to set initial baseline", () => {
  const baseSupp = JSON.stringify({ "a.ts": { "old/rule": { count: 2 } } });
  const baseCfg = 'rules: { "old/rule": "error", "zero/rule": "error" }';

  assert.equal(
    compareBaselines(baseSupp, JSON.stringify({ "a.ts": { "old/rule": { count: 3 } } }), baseCfg).length,
    1,
  );
  assert.equal(
    compareBaselines(baseSupp, JSON.stringify({ "a.ts": { "old/rule": { count: 2 }, "zero/rule": { count: 1 } } }), baseCfg).length,
    1,
  );
  assert.equal(
    compareBaselines(baseSupp, JSON.stringify({ "a.ts": { "old/rule": { count: 2 }, "brand/new": { count: 10 } } }), baseCfg).length,
    0,
  );
});

test("iOS Swift and Localizable.xcstrings checks pass on HEAD and reject historical heat, blank-screen, crash, scroll-reset and l10n bugs", () => {
  assert.deepEqual(lintSwiftRepo(), []);

  // #126 (62625af8): .repeatForever & unpaused TimelineView(.animation)
  assert.equal(checkSwiftFile("Views/Session/Row.swift", "withAnimation(.linear.repeatForever()) { spin = true }").length, 1);
  assert.equal(checkSwiftFile("Views/Components/Dot.swift", "TimelineView(.animation) { _ in Circle() }").length, 1);
  assert.equal(checkSwiftFile("Views/Components/Dot.swift", "TimelineView(.animation(paused: idle)) { _ in Circle() }").length, 0);

  // 7e777f3a: LazyVStack inside conversation streams
  assert.equal(checkSwiftFile("Views/Session/SessionPage.swift", "LazyVStack(alignment: .leading) { rows }").length, 1);
  assert.equal(checkSwiftFile("Views/Her/HerConversation.swift", "LazyVStack { bubbles }").length, 1);

  // #142, #155: try!, as!, unstable ForEach identity
  assert.equal(checkSwiftFile("Model/Loader.swift", "let x = try! JSONDecoder().decode(Foo.self, from: d)").length, 1);
  assert.equal(checkSwiftFile("Views/Foo.swift", "let v = cell as! CustomCell").length, 1);
  assert.equal(checkSwiftFile("Views/Foo.swift", "ForEach(Array(items.enumerated()), id: \\.offset) { _, x in Text(x) }").length, 1);

  // Dark/light adaptive theme guards: forced colorScheme lock & raw Color(red:|white:) freeze
  assert.equal(checkSwiftFile("Views/Sheets/NewSheet.swift", "VStack {}.preferredColorScheme(.light)").length, 1);
  assert.equal(checkSwiftFile("Views/Sheets/NewSheet.swift", "VStack {}.environment(\\.colorScheme, .dark)").length, 1);
  assert.equal(checkSwiftFile("Views/Sheets/NewSheet.swift", "#Preview {\n  VStack {}.preferredColorScheme(.dark)\n}").length, 0);
  assert.equal(checkSwiftFile("Views/Sheets/NewSheet.swift", "let c = Color(red: 0.9, green: 0.9, blue: 0.9)").length, 1);

  // iOS HIG narrow-viewport & accessibility layout guards (docs/ios-hig-contract.md)
  assert.equal(
    checkSwiftFile(
      "Views/Links/NewStorage.swift",
      'Picker("Filter", selection: $f) {\n  Text("All (\\(ws.count))").tag(0)\n  Text("Local Changes (\\(dirty))").tag(1)\n}.pickerStyle(.segmented)',
    ).length,
    1,
  );
  assert.equal(
    checkSwiftFile(
      "Views/Links/NewStorage.swift",
      'Picker("Filter", selection: $f) {\n  Text("All").tag(0)\n  Text("Clean").tag(1)\n  Text("Review").tag(2)\n}.pickerStyle(.segmented)',
    ).length,
    0,
  );
  assert.equal(
    checkSwiftFile(
      "Views/Links/NewStorage.swift",
      'LabeledContent {\n  Button("Compact (\\(size))") {}\n} label: {\n  Text("Database")\n}',
    ).length,
    1,
  );
  assert.equal(
    checkSwiftFile(
      "Views/Links/NewStorage.swift",
      'Menu {\n  Button("All") {}\n} label: {\n  Image(systemName: "folder")\n}',
    ).length,
    1,
  );
  assert.equal(
    checkSwiftFile(
      "Views/Links/NewStorage.swift",
      'Menu {\n  Button("All") {}\n} label: {\n  Image(systemName: "folder")\n}\n.accessibilityLabel("Filter by Project")',
    ).length,
    0,
  );
  assert.equal(
    checkSwiftFile(
      "Views/Links/NewStorage.swift",
      'List {\n  Button { open() } label: {\n    Text("Row").foregroundStyle(.primary)\n  }\n}',
    ).length,
    1,
  );
  assert.equal(
    checkSwiftFile(
      "Views/Links/NewStorage.swift",
      'List {\n  Button { open() } label: {\n    Text("Row").foregroundStyle(.primary)\n  }\n  .tint(.primary)\n}',
    ).length,
    0,
  );

  // SwiftPM .lproj bundle parity, source coverage, and format-specifier guard
  const zhSample = parseDotStrings('"Hello %@" = "你好 %@";\n');
  const deMismatch = parseDotStrings('"Hello %@" = "Hallo %lld";\n');
  assert.equal(
    checkSwiftPmStringsBundle(
      "packages/HermeshKit/Sources/Probe",
      { "zh-Hans": zhSample, ja: zhSample, ko: zhSample, de: deMismatch },
      [{ rel: "View.swift", src: 'let s = String(localized: "Untranslated Key", bundle: .module)' }],
    ).length,
    2,
  );

  // #153 & format-specifier pointer crash guard
  const xc = JSON.parse(fs.readFileSync(path.join(repoRoot, "apps/ios/Hermesh/Localizable.xcstrings"), "utf8")).strings;
  assert.equal(
    findMissingSwiftLiterals([{ rel: "Views/Probe.swift", src: 'var body: some View { Button("Untranslated Action") {} }' }], new Set(Object.keys(xc))).length,
    1,
  );
  assert.equal(
    checkXcstringsCompletenessAndSpecifiers({
      "%@ connected · %lld tools": {
        localizations: {
          "zh-Hans": { stringUnit: { value: "已连接 %1$@ · %2$@ 个工具" } },
          ja: { stringUnit: { value: "%1$@ · %2$lld" } },
          ko: { stringUnit: { value: "%1$@ · %2$lld" } },
          de: { stringUnit: { value: "" } },
        },
      },
    }).length,
    2,
  );
});

test("repository hygiene checks pass on HEAD and catch modern secrets, private home paths, retired refs and Bash 3.2 set -u crashes", () => {
  assert.deepEqual(checkRepoHygiene(), []);

  assert.equal(checkTextHygiene("internal/foo.go", 'const k = "sk-sp-H.HDXRDY.FKz1.MEUCIBlqpfkSUku5"').length, 1);
  assert.equal(
    checkTextHygiene("keys/dev.pem", "-----BEGIN PRIVATE KEY-----\nMIGHAgEAMBMGByqGSM49AgEGCCqGSM49AwEHBG0wawIBAQQg7x2q1K0p9w==\n-----END PRIVATE KEY-----\n").length,
    1,
  );
  assert.equal(checkTextHygiene("internal/foo_test.go", 'const dummy = "sk-proj-1234567890abcdefghij"').length, 0);
  assert.equal(checkTextHygiene("docs/note.md", "See /Users/zhangsan/CodeSpace/secret/a.go").length, 1);
  assert.equal(checkTextHygiene("docs/note.md", "See /Users/alice/project/a.go").length, 0);
  assert.equal(checkTextHygiene("apps/desktop/src/x.ts", "// Borrowed from t3code").length, 1);

  const buggyScript = '#!/usr/bin/env bash\nset -euo pipefail\nscratch=()\nswift build "${scratch[@]}"\n';
  const safeScript = '#!/usr/bin/env bash\nset -euo pipefail\nscratch=()\nswift build ${scratch[@]+"${scratch[@]}"}\n';
  assert.equal(checkShellPortability("scripts/build.sh", buggyScript).length, 1);
  assert.equal(checkShellPortability("scripts/build.sh", safeScript).length, 0);
  assert.equal(checkShellPortability("scripts/build.sh", "declare -A map\n").length, 1);
});

test("prompt & tool eval gate passes on HEAD and rejects unverified prompt/tool edits, unbalanced suites, or failed runs", () => {
  assert.deepEqual(checkPromptEvalGate(), []);

  const casesRaw = fs.readFileSync(path.join(repoRoot, "scripts/eval/prompt-tool-cases.json"), "utf8");
  const cases = JSON.parse(casesRaw);
  const knownTools = discoverKnownEvalTools(repoRoot);
  assert.deepEqual(validatePromptEvalCases(cases, knownTools), []);

  // Fault injection 1: suite smaller than 30 cases fails validation.
  assert.equal(validatePromptEvalCases(cases.slice(0, 10), knownTools).length, 1);

  // Fault injection 2: referencing a non-existent tool name fails validation.
  const badToolCases = structuredClone(cases);
  badToolCases[0].expect_tools = ["nonexistent_magic_tool"];
  assert.equal(validatePromptEvalCases(badToolCases, knownTools).length, 1);

  // Fault injection 3: editing even 1 character of any prompt or tool description invalidates surface_sha256 and fails CI.
  const surface = collectPromptToolSurface(repoRoot);
  const att = JSON.parse(fs.readFileSync(path.join(repoRoot, "scripts/eval/prompt-eval-attestation.json"), "utf8"));
  const mutatedSurface = structuredClone(surface);
  mutatedSurface.files["internal/herlink/tools.go"] = sha256Text("mutated tool description without running eval");
  mutatedSurface.surface_sha256 = sha256Text("mutated");
  const mutErrors = verifyPromptEvalAttestation(mutatedSurface, casesRaw, cases, att);
  assert.equal(mutErrors.length, 1);
  assert.match(mutErrors[0], /internal\/herlink\/tools\.go/);

  // Fault injection 4: an attestation with any failed case is rejected.
  const failedAtt = { ...att, passed_cases: cases.length - 1, failed_cases: ["neg_no_polling_after_session_start"] };
  assert.equal(verifyPromptEvalAttestation(surface, casesRaw, cases, failedAtt).length, 1);
});
