import assert from "node:assert/strict";
import { execFileSync } from "node:child_process";
import crypto from "node:crypto";
import fs from "node:fs";
import path from "node:path";
import { describe, test } from "node:test";
import { fileURLToPath } from "node:url";
import { create, toBinary } from "@bufbuild/protobuf";
import { TimestampSchema } from "@bufbuild/protobuf/wkt";
import {
  AdminCommandSchema,
  CustodialPolicy,
  EraseOrderSchema,
  GrantSchema,
  MachineCertSchema,
  OwnerDeviceCertSchema,
  PairingKind,
  PairingRequestSchema,
  RootCertSchema,
  RootKeySchema,
  RuntimeMode,
  ShareRole,
  ShareSchema,
  TaskVisibility,
  UpdateMachineSchema,
} from "@hermesh/proto/identity";
import {
  ClientSchema,
  DeviceSchema,
  GetStatusResponseSchema,
  MachineSchema,
  PairingDetailsSchema,
  ProjectRefSchema,
  ProjectSchema,
  PublishedSessionsSchema,
  SharingSchema,
  SigningRequestSchema,
  WatchResponseSchema,
  type SigningRequest,
} from "@hermesh/proto/local";
import {
  ClipboardSchema,
  FormatSchema,
  InputSchema,
  Paste,
  ScreenEventSchema,
  StateSchema,
} from "@hermesh/proto/screen";
import {
  ActorKind,
  ActorSchema,
  FailureKind,
  FailureSchema,
  ForkSessionRequestSchema,
  ForkSessionResponseSchema,
  PlanReviewPayloadSchema,
  RespondRuntimeRequestRequestSchema,
  RespondRuntimeRequestResponseSchema,
  RuntimeRequestKind,
  RuntimeRequestSchema,
  RuntimeRequestStatus,
  SessionCursorSchema,
  SessionProjectionSchema,
  SessionProgressSchema,
  SessionSchema,
  SessionStatus,
  TurnItemKind,
  TurnItemSchema,
  type ForkSessionRequest,
  type RespondRuntimeRequestRequest,
} from "@hermesh/proto/session";
import { AgentLimitsSchema, AgentStatusSchema, MachineStatusSchema } from "@hermesh/proto/machine";
import { ErasedSchema } from "@hermesh/proto/local";
import { fromBinary } from "@bufbuild/protobuf";
import {
  HER_CURATED_CONNECTOR_CATALOG,
  HerController,
  HermeshEngine,
  L,
  NamedKey,
  SCRATCH_PROJECT,
  STRING_BUNDLES,
  SUPPORTED_LANGUAGES,
  SigningRefusalBatchError,
  SigningRefusalError,
  buildHostedLoginUrl,
  buildJoinInviteUrl,
  chooseLanguage,
  cleanClientDisplayLabel,
  computeAgentLimits,
  computeOverviewNeeds,
  createPkcePair,
  decodeScreenEventToDto,
  defaultGrantScope,
  emptyWorld,
  encodeScreenClipboard,
  encodeScreenShowPointer,
  formatNoticeContent,
  hasHiddenBidiChars,
  herL,
  hexToBytes,
  inspectRunnableShell,
  isDestructiveShell,
  isFirstSetupBatch,
  isGrantScopeComplete,
  isPlainHttpAddress,
  joinMatch,
  kitL,
  liftMath,
  maskSecrets,
  normalizeNetworkProxyUrl,
  openSealedNotice,
  parseHermeshDeepLink,
  parseProxyBypassEntries,
  parseRelayConnectAddress,
  parseTerminalLines,
  parseUnifiedDiff,
  previewSigningBatch,
  previewSingleRequest,
  projectIdFromFolder,
  registerStringTable,
  resolveConnectUrlFromWellKnown,
  resolveSenderLabel,
  sanitizeStreamingMarkdown,
  selectLanguage,
  sessionsL,
  signingInput,
  splitWakeWebhookPaste,
  stripTerminalEscapes,
  translate,
  useLanguage,
  verificationCode,
  type FfiTransport,
  type MigrationProgressDto,
  type NoticeCryptoProvider,
  type SigningBatchDto,
} from "./index.ts";
import { projectRichSessionDetail } from "./sessionsController.ts";
import { SIGNING_TYPES } from "./signingPreview.ts";

const here = path.dirname(fileURLToPath(import.meta.url));
const appDir = path.resolve(here, "..");
const rawStringsDir = path.join(appDir, "entry/src/main/resources/rawfile/strings");
const harmonyJsonPath = path.join(appDir, "strings/harmony.json");
const etsRootDir = path.join(appDir, "entry/src/main/ets");

function loadAllSyncedStringTables(): Map<string, Record<string, string | Record<string, string>>> {
  const map = new Map<string, Record<string, string | Record<string, string>>>();
  if (!fs.existsSync(rawStringsDir)) {
    execFileSync(process.execPath, [path.join(appDir, "scripts/sync-assets.mjs"), "--strings-only"], {
      stdio: "inherit",
    });
  }
  assert.equal(fs.existsSync(rawStringsDir), true, "Expected synced rawfile/strings directory");
  for (const bundle of Object.values(STRING_BUNDLES)) {
    for (const lang of SUPPORTED_LANGUAGES) {
      const p = path.join(rawStringsDir, bundle, `${lang}.json`);
      assert.equal(fs.existsSync(p), true, `missing ${p}`);
      const parsed = JSON.parse(fs.readFileSync(p, "utf8")) as Record<string, string | Record<string, string>>;
      registerStringTable(bundle, lang, parsed);
      map.set(`${bundle}/${lang}`, parsed);
    }
  }
  return map;
}

const PRINTF_SPEC_RE = /%(\d+\$)?([-+ 0#]*)(\d*)(\.\d+)?(ll|l|hh|h|q|z|t|j)?([@dDiuUxXoOfFeEgGcCsSaAp%])/g;
const LEAKED_APPLE_TERMS_RE = /\b(Face ID|Touch ID|Secure Enclave|iPhone|iPad|Safari|Apple Keychain)\b/i;
const L_CALL_RE = /\b(L|kitL|sessionsL|herL)\(\s*(["'])((?:\\.|(?!\2).)*)\2/g;

function extractPlaceholderSignature(template: string): string {
  const specs: string[] = [];
  PRINTF_SPEC_RE.lastIndex = 0;
  let m: RegExpExecArray | null;
  while ((m = PRINTF_SPEC_RE.exec(template)) !== null) {
    const conv = m[6] ?? "";
    if (conv === "%") continue;
    specs.push(conv);
  }
  return specs.sort().join(",");
}

function unescapeJsStringLiteral(raw: string): string {
  return raw
    .replace(/\\n/g, "\n")
    .replace(/\\r/g, "\r")
    .replace(/\\t/g, "\t")
    .replace(/\\"/g, '"')
    .replace(/\\'/g, "'")
    .replace(/\\\\/g, "\\");
}

function walkFilesWithExt(rootDir: string, ext: string, ignoreDirs: ReadonlySet<string> = new Set(["gen"])): string[] {
  const out: string[] = [];
  if (!fs.existsSync(rootDir)) return out;
  for (const ent of fs.readdirSync(rootDir, { withFileTypes: true })) {
    if (ent.isDirectory()) {
      if (!ignoreDirs.has(ent.name)) {
        out.push(...walkFilesWithExt(path.join(rootDir, ent.name), ext, ignoreDirs));
      }
    } else if (ent.name.endsWith(ext) && !ent.name.endsWith(".test.ts") && !ent.name.endsWith(".d.ts")) {
      out.push(path.join(rootDir, ent.name));
    }
  }
  return out.sort();
}

export interface LocalizationAuditIssue {
  file: string;
  fn: string;
  key: string;
  lang: string;
  reason: string;
}

export function scanDirectoryLocalizationCoverage(
  rootDir: string,
  ext: string,
): { scannedFiles: number; callSites: number; uniqueKeys: number; issues: LocalizationAuditIssue[] } {
  loadAllSyncedStringTables();
  const prevLang = selectLanguage(["en"]);
  const files = walkFilesWithExt(rootDir, ext);
  const issues: LocalizationAuditIssue[] = [];
  const seenKeys = new Set<string>();
  let callSites = 0;

  const fnToBundle: Record<string, string> = {
    L: STRING_BUNDLES.APP,
    kitL: STRING_BUNDLES.KIT,
    sessionsL: STRING_BUNDLES.SESSIONS,
    herL: STRING_BUNDLES.HER,
  };

  try {
    for (const filePath of files) {
      const rel = path.relative(appDir, filePath);
      const src = fs.readFileSync(filePath, "utf8");
      L_CALL_RE.lastIndex = 0;
      let m: RegExpExecArray | null;
      while ((m = L_CALL_RE.exec(src)) !== null) {
        callSites++;
        const fn = m[1] ?? "L";
        const key = unescapeJsStringLiteral(m[3] ?? "");
        seenKeys.add(`${fn}:${key}`);
        const bundle = fnToBundle[fn] ?? STRING_BUNDLES.APP;

        selectLanguage(["en"]);
        const enTemplate = translate(bundle, key);
        const enSig = extractPlaceholderSignature(enTemplate);
        if (LEAKED_APPLE_TERMS_RE.test(enTemplate)) {
          issues.push({
            file: rel,
            fn,
            key,
            lang: "en",
            reason: `leaked Apple-only term in "${enTemplate}"`,
          });
        }

        for (const lang of SUPPORTED_LANGUAGES) {
          if (lang === "en") continue;
          selectLanguage([lang === "zh-Hans" ? "zh-CN" : lang]);
          const localized = translate(bundle, key);
          // Universal technical nouns identical across languages (e.g. "Her", "Token", "GitHub", "Claude")
          // or keys explicitly present in rawfile/supplemental tables must resolve cleanly.
          if (LEAKED_APPLE_TERMS_RE.test(localized)) {
            issues.push({
              file: rel,
              fn,
              key,
              lang,
              reason: `leaked Apple-only term in "${localized}"`,
            });
          }
          const locSig = extractPlaceholderSignature(localized);
          if (locSig !== enSig) {
            issues.push({
              file: rel,
              fn,
              key,
              lang,
              reason: `printf placeholder mismatch: expected [${enSig}] but got [${locSig}] in "${localized}"`,
            });
          }
        }
      }
    }
  } finally {
    selectLanguage([prevLang]);
  }

  return {
    scannedFiles: files.length,
    callSites,
    uniqueKeys: seenKeys.size,
    issues,
  };
}

// Node:crypto provider implementing X25519 + AES-128-GCM for RFC 9180 HPKE Notice decryption tests
const nodeNoticeCrypto: NoticeCryptoProvider = {
  x25519PublicFromPrivate(priv32: Uint8Array): Promise<Uint8Array> {
    const pkcs8Prefix = Buffer.from("302e020100300506032b656e04220420", "hex");
    const privKey = crypto.createPrivateKey({
      key: Buffer.concat([pkcs8Prefix, Buffer.from(priv32)]),
      format: "der",
      type: "pkcs8",
    });
    const spki = crypto.createPublicKey(privKey).export({ format: "der", type: "spki" });
    return Promise.resolve(new Uint8Array(spki.subarray(spki.length - 32)));
  },
  x25519Dh(priv32: Uint8Array, peerPub32: Uint8Array): Promise<Uint8Array> {
    const pkcs8Prefix = Buffer.from("302e020100300506032b656e04220420", "hex");
    const spkiPrefix = Buffer.from("302a300506032b656e032100", "hex");
    const privateKey = crypto.createPrivateKey({
      key: Buffer.concat([pkcs8Prefix, Buffer.from(priv32)]),
      format: "der",
      type: "pkcs8",
    });
    const publicKey = crypto.createPublicKey({
      key: Buffer.concat([spkiPrefix, Buffer.from(peerPub32)]),
      format: "der",
      type: "spki",
    });
    return Promise.resolve(new Uint8Array(crypto.diffieHellman({ privateKey, publicKey })));
  },
  aes128GcmOpen(key16: Uint8Array, nonce12: Uint8Array, ciphertextAndTag: Uint8Array): Promise<Uint8Array> {
    const ct = ciphertextAndTag.subarray(0, ciphertextAndTag.length - 16);
    const tag = ciphertextAndTag.subarray(ciphertextAndTag.length - 16);
    const decipher = crypto.createDecipheriv("aes-128-gcm", key16, nonce12);
    decipher.setAuthTag(tag);
    const p1 = decipher.update(ct);
    const p2 = decipher.final();
    return Promise.resolve(new Uint8Array(Buffer.concat([p1, p2])));
  },
};

function makeSignReq(type: string, body: Uint8Array, requestId: string = "req-1") {
  return create(SigningRequestSchema, {
    requestId,
    type,
    body,
    message: signingInput(type, body),
  });
}

describe("Notice RFC 9180 HPKE & Localized Formatting", () => {
  test("decrypts cross-language SealedNotice test vector from KitTests.swift", async () => {
    const skR = hexToBytes("e9a02f20d8bc86953f80f7bba05ab60bf736c5d7cc74bba86a7ef7672d2c2370");
    const sealed = hexToBytes(
      "dbc8510e4f35c4fbdaac8c74445d34ab2ac75dce8edf8f0bb366045bb2a4f069590d84200a8a738ae79065f6af1cd0c502b3134c1792cf640fb1f1fccd34d0dfae2177c644bc5bf76b85",
    );
    const notice = await openSealedNotice(sealed, skR, nodeNoticeCrypto);
    assert.equal(notice.kind, "question");
    assert.equal(notice.title, "选颜色");
    assert.equal(notice.sessionId, "s_1");

    useLanguage(["en"]);
    const formatted = formatNoticeContent(notice);
    assert.equal(formatted.title, "Waiting for your answer");
    assert.equal(formatted.subtitle, "选颜色");
    assert.equal(formatted.threadId, "s_1");
    assert.equal(formatted.interruption, "TimeSensitive");
  });

  test("rejects tampered SealedNotice ciphertext", async () => {
    const skR = hexToBytes("e9a02f20d8bc86953f80f7bba05ab60bf736c5d7cc74bba86a7ef7672d2c2370");
    const sealed = hexToBytes(
      "dbc8510e4f35c4fbdaac8c74445d34ab2ac75dce8edf8f0bb366045bb2a4f069590d84200a8a738ae79065f6af1cd0c502b3134c1792cf640fb1f1fccd34d0dfae2177c644bc5bf76b85",
    );
    sealed[40] ^= 0xff;
    await assert.rejects(() => openSealedNotice(sealed, skR, nodeNoticeCrypto));
  });
});

describe("SigningPreview Strict Validation & Refusal", () => {
  const samplePub = new Uint8Array(32).fill(0x42);

  test("previews all 8 signed message types and detects first setup batch", () => {
    useLanguage(["en"]);
    const rootBody = toBinary(
      RootCertSchema,
      create(RootCertSchema, {
        ownerId: "o_abc123",
        version: 1n,
        custodialPolicy: CustodialPolicy.ALLOWED,
        rootKeys: [create(RootKeySchema, { publicKey: samplePub, label: "Mate 70 Pro" })],
      }),
    );
    const devBody = toBinary(
      OwnerDeviceCertSchema,
      create(OwnerDeviceCertSchema, {
        ownerId: "o_abc123",
        devicePublicKey: samplePub,
        label: "Mate 70 Pro",
      }),
    );
    const pairingBody = toBinary(
      PairingRequestSchema,
      create(PairingRequestSchema, {
        kind: PairingKind.DEVICE,
        ownerId: "o_abc123",
        subjectPublicKey: samplePub,
        label: "MatePad",
      }),
    );
    const machineBody = toBinary(
      MachineCertSchema,
      create(MachineCertSchema, {
        ownerId: "o_abc123",
        machineId: "m_mac01",
        machinePublicKey: samplePub,
      }),
    );
    const grantBody = toBinary(
      GrantSchema,
      create(GrantSchema, {
        ownerId: "o_abc123",
        grantId: "g_1",
        version: 1n,
        clientId: "c_1",
        clientLabel: "Claude",
        clientPublicKey: samplePub,
        machineIds: ["*"],
        projectIds: ["*"],
        agents: ["claude"],
        taskVisibility: TaskVisibility.OWN,
        maxRuntimeMode: RuntimeMode.AUTO,
        expiresAt: create(TimestampSchema, { seconds: 1900000000n, nanos: 0 }),
      }),
    );
    const adminBody = toBinary(
      AdminCommandSchema,
      create(AdminCommandSchema, {
        ownerId: "o_abc123",
        commandId: "cmd_1",
        targetMachineId: "m_mac01",
        command: { case: "updateMachine", value: create(UpdateMachineSchema) },
      }),
    );
    const shareBody = toBinary(
      ShareSchema,
      create(ShareSchema, {
        shareId: "sh_1",
        version: 1n,
        ownerId: "o_abc123",
        machineId: "m_mac01",
        granteeLabel: "Alice",
        role: ShareRole.OBSERVER,
        grantee: { case: "personOwnerId", value: "o_alice" },
        resource: { case: "sessionId", value: "s_shared" },
      }),
    );
    const eraseBody = toBinary(
      EraseOrderSchema,
      create(EraseOrderSchema, {
        ownerId: "o_abc123",
        eraseId: "er_999",
      }),
    );

    const rootReq = makeSignReq(SIGNING_TYPES.ROOT_CERT, rootBody, "r1");
    const devReq = makeSignReq(SIGNING_TYPES.OWNER_DEVICE_CERT, devBody, "r2");
    assert.equal(isFirstSetupBatch([rootReq, devReq]), true);

    const allReqs = [
      rootReq,
      devReq,
      makeSignReq(SIGNING_TYPES.PAIRING_REQUEST, pairingBody, "r3"),
      makeSignReq(SIGNING_TYPES.MACHINE_CERT, machineBody, "r4"),
      makeSignReq(SIGNING_TYPES.GRANT, grantBody, "r5"),
      makeSignReq(SIGNING_TYPES.ADMIN_COMMAND, adminBody, "r6"),
      makeSignReq(SIGNING_TYPES.SHARE, shareBody, "r7"),
      makeSignReq(SIGNING_TYPES.ERASE_ORDER, eraseBody, "r8"),
    ];
    const cards = previewSigningBatch(allReqs);
    assert.equal(cards.length, 8);
    assert.match(verificationCode(PairingKind.MACHINE, samplePub, "o_abc123"), /^[0-9A-Z]{4}-[0-9A-Z]{4}-[0-9A-Z]{4}$/);
    assert.match(joinMatch(rootBody), /^\d{2}$/);
  });

  test("refuses unknown protobuf fields, message mismatch, and unknown signing types", () => {
    const validBody = toBinary(
      EraseOrderSchema,
      create(EraseOrderSchema, { ownerId: "o_1", eraseId: "e_1" }),
    );
    const injected = new Uint8Array(validBody.length + 3);
    injected.set(validBody, 0);
    injected.set([0x98, 0x06, 0x01], validBody.length);

    const badUnknown = makeSignReq(SIGNING_TYPES.ERASE_ORDER, injected);
    assert.throws(
      () => previewSingleRequest(badUnknown),
      (err: unknown) => err instanceof SigningRefusalError && err.kind === "UnknownFields",
    );

    const badMismatch = create(SigningRequestSchema, {
      requestId: "m1",
      type: SIGNING_TYPES.ERASE_ORDER,
      body: validBody,
      message: new Uint8Array([1, 2, 3]),
    });
    assert.throws(
      () => previewSigningBatch([badMismatch]),
      (err: unknown) => err instanceof SigningRefusalBatchError && err.refusals[0]?.kind === "MessageMismatch",
    );

    const badType = makeSignReq("hermesh.identity.v1.FutureMessage", validBody);
    assert.throws(
      () => previewSingleRequest(badType),
      (err: unknown) => err instanceof SigningRefusalError && err.kind === "UnknownType",
    );
  });
});

describe("5-Language Strings, Harmony Overrides & 100% SDK Key Coverage", () => {
  test("chooses language tags and loads all 5 synced localization bundles", () => {
    assert.equal(chooseLanguage(["zh-CN", "en-US"]), "zh-Hans");
    assert.equal(chooseLanguage(["zh-Hant-TW", "ja-JP"]), "ja");
    assert.equal(chooseLanguage(["de-DE"]), "de");
    assert.equal(chooseLanguage(["ko-KR"]), "ko");
    assert.equal(chooseLanguage(["fr-FR"]), "en");

    loadAllSyncedStringTables();
    useLanguage(["zh-CN"]);
    const zhCert = kitL("Issue this iPhone a certificate for end-to-end connections");
    assert.equal(zhCert.includes("iPhone"), false, `expected phone wording in zh-Hans, got: ${zhCert}`);
    assert.ok(L("Waiting for your answer").length > 0);
  });

  test("enforces 100% 5-language resolution, placeholder parity, and zero Apple terms across sdk/*.ts & harmony.json", () => {
    const tables = loadAllSyncedStringTables();
    const harmonyOverrides = JSON.parse(fs.readFileSync(harmonyJsonPath, "utf8")) as Record<
      string,
      string | Record<string, string>
    >;

    // 1. Strict check on all harmony.json keys across en, zh-Hans, ja, ko, de
    for (const [key, byLang] of Object.entries(harmonyOverrides)) {
      if (key === "_comment" || typeof byLang !== "object" || byLang === null) continue;
      selectLanguage(["en"]);
      const enText = L(key);
      const enSig = extractPlaceholderSignature(enText);
      assert.equal(
        LEAKED_APPLE_TERMS_RE.test(enText),
        false,
        `harmony.json en value for "${key}" leaked Apple term: "${enText}"`,
      );
      for (const lang of SUPPORTED_LANGUAGES) {
        if (lang === "en") continue;
        selectLanguage([lang === "zh-Hans" ? "zh-CN" : lang]);
        const val = L(key);
        assert.equal(
          LEAKED_APPLE_TERMS_RE.test(val),
          false,
          `harmony.json ${lang} value for "${key}" leaked Apple term: "${val}"`,
        );
        assert.equal(
          extractPlaceholderSignature(val),
          enSig,
          `harmony.json ${lang} placeholder mismatch for "${key}": "${val}" vs "${enText}"`,
        );
      }
    }

    // 2. Strict check on every L/kitL/sessionsL/herL call across all apps/harmony/sdk/*.ts files
    const sdkReport = scanDirectoryLocalizationCoverage(here, ".ts");
    assert.ok(sdkReport.scannedFiles >= 10, `expected >=10 SDK files, scanned ${sdkReport.scannedFiles}`);
    assert.ok(sdkReport.callSites >= 500, `expected >=500 SDK localization calls, got ${sdkReport.callSites}`);
    assert.deepEqual(sdkReport.issues, []);

    // Verify non-English table resolution explicitly for every SDK key (either in rawfile tables or SDK supplemental)
    const bundlesList = Object.values(STRING_BUNDLES);
    const hasTranslationInAnyBundle = (lang: string, key: string): boolean => {
      if (bundlesList.some((b) => key in (tables.get(`${b}/${lang}`) ?? {}))) {
        return true;
      }
      selectLanguage([lang === "zh-Hans" ? "zh-CN" : lang]);
      return L(key) !== key || herL(key) !== key || sessionsL(key) !== key || kitL(key) !== key;
    };
    const universalIdenticalKeys = new Set(["Her", "Token", "GitHub", "Claude", "Codex", "Diff", "Trackpad", "Session"]);
    for (const filePath of walkFilesWithExt(here, ".ts")) {
      const src = fs.readFileSync(filePath, "utf8");
      L_CALL_RE.lastIndex = 0;
      let m: RegExpExecArray | null;
      while ((m = L_CALL_RE.exec(src)) !== null) {
        const key = unescapeJsStringLiteral(m[3] ?? "");
        if (universalIdenticalKeys.has(key)) continue;
        for (const lang of ["zh-Hans", "ja", "ko", "de"] as const) {
          assert.equal(
            hasTranslationInAnyBundle(lang, key),
            true,
            `Missing ${lang} translation for SDK key "${key}" in ${path.basename(filePath)}`,
          );
        }
      }
    }

    // 3. Strict 100% 5-language coverage & zero Apple-term gate across ALL ArkTS entry/src/main/ets/**/*.ets files
    const etsReport = scanDirectoryLocalizationCoverage(etsRootDir, ".ets");
    assert.ok(etsReport.scannedFiles >= 18, `expected >=18 ArkTS .ets files, scanned ${etsReport.scannedFiles}`);
    assert.ok(etsReport.callSites >= 2000, `expected >=2000 ArkTS localization calls, got ${etsReport.callSites}`);
    assert.deepEqual(etsReport.issues, []);
    useLanguage(["en"]);
  });
});

describe("Strict ArkTS hermesh_sdk.d.ts Hygiene & Parity", () => {
  test("contains zero any/unknown/utility/literal-union/readonly-array types and declares all facade methods", () => {
    const dtsPath = path.join(here, "hermesh_sdk.d.ts");
    const raw = fs.readFileSync(dtsPath, "utf8");
    const codeLines = raw
      .split("\n")
      .map((line) => line.replace(/\/\/.*$/, ""))
      .filter((line) => line.trim().length > 0);
    const stripped = codeLines.join("\n");

    assert.equal(/\bany\b/.test(stripped), false, "hermesh_sdk.d.ts must have zero `any`");
    assert.equal(/\bunknown\b/.test(stripped), false, "hermesh_sdk.d.ts must have zero `unknown`");
    assert.equal(
      /\b(Partial|Pick|Omit|Readonly|ReadonlySet|ReadonlyMap|ReadonlyArray)\s*</.test(stripped),
      false,
      "hermesh_sdk.d.ts must have zero TypeScript utility types",
    );
    assert.equal(/\breadonly\s+[A-Za-z0-9_]+\[\]/.test(stripped), false, "hermesh_sdk.d.ts must have zero `readonly T[]`");
    assert.equal(/["'][^"']*["']\s*\|/.test(stripped), false, "hermesh_sdk.d.ts must have zero string-literal unions");
    assert.equal(/\|\s*["'][^"']*["']/.test(stripped), false, "hermesh_sdk.d.ts must have zero string-literal unions");
    assert.equal(/:\s*\d+\s*\|/.test(stripped), false, "hermesh_sdk.d.ts must have zero number-literal unions");

    const extractPrivateMethods = (tsFile: string): Set<string> => {
      const src = fs.readFileSync(path.join(here, tsFile), "utf8");
      const out = new Set<string>(["constructor"]);
      for (const m of src.matchAll(/^\s+private\s+(?:async\s+)?([A-Za-z0-9_]+)\s*\(/gm)) {
        if (m[1]) out.add(m[1]);
      }
      return out;
    };

    // Verify every public prototype method on HermeshEngine & HerController is declared in hermesh_sdk.d.ts
    const internalEngineMethods = extractPrivateMethods("index.ts");
    internalEngineMethods.add("getWorld");
    internalEngineMethods.add("applyWatchEvent");
    for (const name of Object.getOwnPropertyNames(HermeshEngine.prototype)) {
      if (internalEngineMethods.has(name)) continue;
      const val = (HermeshEngine.prototype as unknown as Record<string, unknown>)[name];
      if (typeof val === "function") {
        assert.equal(
          new RegExp(`\\b${name}\\s*\\(`).test(stripped),
          true,
          `HermeshEngine.${name} missing from hermesh_sdk.d.ts`,
        );
      }
    }
    const internalHerMethods = extractPrivateMethods("herController.ts");
    internalHerMethods.add("updateWorld");
    for (const name of Object.getOwnPropertyNames(HerController.prototype)) {
      if (internalHerMethods.has(name)) continue;
      const val = (HerController.prototype as unknown as Record<string, unknown>)[name];
      if (typeof val === "function") {
        assert.equal(
          new RegExp(`\\b${name}\\s*\\(`).test(stripped),
          true,
          `HerController.${name} missing from hermesh_sdk.d.ts`,
        );
      }
    }
  });
});

describe("Markdown, Math Lifting, Terminal, Deep Links, PKCE & Screen Proto", () => {
  test("lifts inline and display LaTeX math while ignoring code fences and currency", () => {
    const md = [
      "Price is $10 and $20, inline $\\alpha + \\beta = 1$, and `code $not_math$`.",
      "",
      "$$\\int_0^1 x^2 dx = \\frac{1}{3}$$",
      "",
      "```ts",
      "const s = '$$also_not_math$$';",
      "```",
    ].join("\n");

    const lifted = liftMath(md);
    assert.equal(lifted.spans.length, 2);
    assert.equal(lifted.spans[0]?.tex, "\\alpha + \\beta = 1");
    assert.equal(lifted.spans[0]?.display, false);
    assert.equal(lifted.spans[1]?.tex, "\\int_0^1 x^2 dx = \\frac{1}{3}");
    assert.equal(lifted.spans[1]?.display, true);
    assert.ok(lifted.text.includes("$10 and $20"));
    assert.ok(lifted.text.includes("$$also_not_math$$"));
  });

  test("sanitizes streaming markdown open code fences and partial GFM table rows", () => {
    const streamingFence = sanitizeStreamingMarkdown("Hello\n```ts\nconst x = 1;", true);
    assert.ok(streamingFence.endsWith("\n```"));

    const streamingTable = sanitizeStreamingMarkdown("| Col A | Col B |\n| --- | --- |\n| partial", true);
    assert.equal(streamingTable.includes("| partial"), false);
  });

  test("guards runnable shell commands, masks secrets, and parses ANSI & unified diff", () => {
    const safe = inspectRunnableShell("bash", "$ npm test");
    assert.deepEqual(safe, { command: "npm test", destructive: false });

    const dangerous = inspectRunnableShell("sh", "rm -rf build/");
    assert.deepEqual(dangerous, { command: "rm -rf build/", destructive: true });
    assert.equal(isDestructiveShell("git reset --hard HEAD~1"), true);

    assert.equal(hasHiddenBidiChars("echo \u202esafe"), true);
    assert.equal(inspectRunnableShell("bash", "echo \u202esafe"), null);

    const masked = maskSecrets("OPENAI_API_KEY=sk-proj-1234567890abcdefghijklmnop");
    assert.equal(masked.includes("1234567890abcdef"), false);
    assert.ok(masked.includes("••••••••"));

    const ansi = "\u001b[1;32mPASS\u001b[0m src/app.ts";
    assert.equal(stripTerminalEscapes(ansi), "PASS src/app.ts");
    const lines = parseTerminalLines(ansi);
    assert.equal(lines[0]?.spans[0]?.text, "PASS");
    assert.equal(lines[0]?.spans[0]?.style?.bold, true);
    assert.equal(lines[0]?.spans[0]?.style?.color?.kind, "green");

    const diffFiles = parseUnifiedDiff(
      "diff --git a/a.ts b/a.ts\n--- a/a.ts\n+++ b/a.ts\n@@ -1,1 +1,2 @@\n const a = 1;\n+const b = 2;\n",
    );
    assert.equal(diffFiles.length, 1);
    assert.equal(diffFiles[0]?.insertions, 1);
  });

  test("parses all deep link variants, RFC 7636 PKCE S256 pairs, proxy/wake strings, and project IDs", () => {
    assert.equal(parseHermeshDeepLink("abcd-1234-efgh").kind, "pairing");
    assert.equal(parseHermeshDeepLink("abcd-1234-efgh").code, "ABCD-1234-EFGH");
    assert.equal(parseHermeshDeepLink("https://hermesh.io/p/9999-AAAA-BBBB").code, "9999-AAAA-BBBB");
    assert.equal(parseHermeshDeepLink("hermesh://link?code=lc_123&owner=o_abc&account=yi@example.com").kind, "oauthLink");
    assert.equal(parseHermeshDeepLink("hermesh://join?owner=o_123456789012345678901234").kind, "oauthJoin");
    assert.equal(parseHermeshDeepLink("hermesh://wake?code=wk_99").kind, "wake");
    assert.equal(parseHermeshDeepLink("https://hermesh.io/s#offer=of_1&key=secret").kind, "shareInvite");

    const inviteKeyB64 = Buffer.alloc(32, 7).toString("base64url");
    const inviteUrl = buildJoinInviteUrl(
      "https://connect.hermesh.io",
      "o_123456789012345678901234",
      inviteKeyB64,
      "Mate 70 Pro",
      "https://hermesh.io",
    );
    assert.ok(inviteUrl.startsWith("https://hermesh.io/j#"));
    const parsedInvite = parseHermeshDeepLink(inviteUrl);
    assert.equal(parsedInvite.kind, "joinInvite");
    assert.equal(parsedInvite.owner, "o_123456789012345678901234");
    assert.equal(parsedInvite.name, "Mate 70 Pro");

    const seed = new Uint8Array(32).fill(0x5a);
    const pkce = createPkcePair(seed);
    const expectedChallenge = crypto.createHash("sha256").update(pkce.verifier, "utf8").digest("base64url");
    assert.equal(pkce.challenge, expectedChallenge);

    const loginUrl = buildHostedLoginUrl("https://hermesh.io/", pkce.challenge, ["o_prev"], true);
    assert.ok(loginUrl.includes("challenge="));
    assert.ok(loginUrl.includes("owners=o_prev"));
    assert.ok(loginUrl.includes("another=1"));
    assert.equal(
      resolveConnectUrlFromWellKnown("https://hermesh.io", 200, '{"connect_url":"https://relay.hermesh.io"}'),
      "https://relay.hermesh.io",
    );
    assert.deepEqual(parseRelayConnectAddress("relay.example.com/o_123456789012345678901234"), {
      relay: "https://relay.example.com",
      owner: "o_123456789012345678901234",
    });
    assert.equal(isPlainHttpAddress("http://192.168.1.20:8443"), true);
    assert.equal(isPlainHttpAddress("http://127.0.0.1:8443"), false);

    const normProxy = normalizeNetworkProxyUrl("socks5://alice:secret@10.0.0.2:1080");
    assert.equal(normProxy.ok, true);
    assert.equal(normProxy.url, "socks5://10.0.0.2:1080");
    assert.equal(normProxy.username, "alice");
    assert.equal(normProxy.hasEmbeddedAuth, true);
    assert.deepEqual(parseProxyBypassEntries("localhost, *.internal.corp, 10.0.0.0/8"), [
      "*.internal.corp",
      "10.0.0.0/8",
    ]);

    const wakeParts = splitWakeWebhookPaste("POST https://hooks.example.com/wake Bearer wk_secret_123");
    assert.deepEqual(wakeParts, {
      url: "https://hooks.example.com/wake",
      bearerKey: "wk_secret_123",
    });

    assert.equal(projectIdFromFolder("Scratch", ["scratch", "my-app"], true), "scratch-2");
    assert.equal(projectIdFromFolder("My App", ["my-app"], true), "my-app-2");

    const defaultScope = defaultGrantScope();
    assert.equal(isGrantScopeComplete(defaultScope), false);
    assert.equal(isGrantScopeComplete({ ...defaultScope, allProjects: true }), true);
    assert.equal(SCRATCH_PROJECT, "scratch");
    assert.equal(HER_CURATED_CONNECTOR_CATALOG.length, 25);
  });

  test("encodes ShowPointer and decodes ScreenEvent variants to nominal DTO", () => {
    const pointerBytes = encodeScreenShowPointer(false, 7);
    const decodedInput = fromBinary(InputSchema, pointerBytes);
    assert.equal(decodedInput.order, 7);
    assert.equal(decodedInput.event.case, "showPointer");
    if (decodedInput.event.case === "showPointer") {
      assert.equal(decodedInput.event.value.shown, false);
    }

    const fmtBytes = toBinary(
      ScreenEventSchema,
      create(ScreenEventSchema, {
        event: { case: "format", value: create(FormatSchema, { width: 2880, height: 1800 }) },
      }),
    );
    const fmtDto = decodeScreenEventToDto(fmtBytes);
    assert.deepEqual(fmtDto, {
      kind: "format",
      width: 2880,
      height: 1800,
      error: "",
      detail: "",
      canControl: false,
      clipboardText: "",
    });

    const stateBytes = toBinary(
      ScreenEventSchema,
      create(ScreenEventSchema, {
        event: {
          case: "state",
          value: create(StateSchema, { error: "screen_recording", detail: "Allow permission", canControl: true }),
        },
      }),
    );
    const stateDto = decodeScreenEventToDto(stateBytes);
    assert.equal(stateDto.kind, "state");
    assert.equal(stateDto.error, "screen_recording");
    assert.equal(stateDto.canControl, true);

    const clipBytes = toBinary(
      ScreenEventSchema,
      create(ScreenEventSchema, {
        event: { case: "clipboard", value: create(ClipboardSchema, { text: "copied text" }) },
      }),
    );
    assert.equal(decodeScreenEventToDto(clipBytes).clipboardText, "copied text");
    assert.equal(NamedKey.RETURN, 1);

    const outClipApp = fromBinary(InputSchema, encodeScreenClipboard("hello harmony", false, 11));
    assert.equal(outClipApp.order, 11);
    assert.equal(outClipApp.event.case, "clipboard");
    if (outClipApp.event.case === "clipboard") {
      assert.equal(outClipApp.event.value.text, "hello harmony");
      assert.equal(outClipApp.event.value.paste, Paste.APP);
    }

    const outClipTerm = fromBinary(InputSchema, encodeScreenClipboard("ls -la", true));
    assert.equal(outClipTerm.order, 0);
    assert.equal(outClipTerm.event.case, "clipboard");
    if (outClipTerm.event.case === "clipboard") {
      assert.equal(outClipTerm.event.value.text, "ls -la");
      assert.equal(outClipTerm.event.value.paste, Paste.TERMINAL);
    }
  });
});

describe("HermeshEngine Incremental applyWatch & Signer Cancel/DeleteRootKey", () => {
  test("accurately applies incremental WatchResponse deltas and signing batch cancel/deleteRootKey", async () => {
    let signEmit: ((frame: ArrayBuffer) => void) | null = null;
    const mockTransport: FfiTransport = {
      unary: () => Promise.resolve(new ArrayBuffer(0)),
      openStream: (method, _reqBytes, onFrame) => {
        if (method === "WatchSigningRequests") {
          signEmit = onFrame;
        }
        return 1;
      },
      closeStream: () => {},
    };

    const engine = HermeshEngine.createLive(mockTransport);
    try {
      // 1. Initial reset WatchResponse
      const snap1 = engine.applyWatchEvent(
        create(WatchResponseSchema, {
          reset: true,
          status: create(GetStatusResponseSchema, {
            initialized: true,
            ownerId: "o_1",
            hosted: true,
            consoleUrl: "https://hermesh.io",
            connectAddress: "relay.hermesh.io/o_1",
          }),
          workVersion: 3n,
          machines: [
            create(MachineSchema, { machineId: "m1", machineName: "Studio", online: true }),
            create(MachineSchema, { machineId: "m2", machineName: "Laptop", online: false, unreachable: "offline" }),
          ],
          projects: [
            create(ProjectSchema, { machineId: "m1", projectId: "p1", path: "~/p1" }),
            create(ProjectSchema, { machineId: "m1", projectId: "p2", path: "~/p2" }),
          ],
          clients: [
            create(ClientSchema, { clientId: "c1", grantId: "g1", label: "Claude" }),
            create(ClientSchema, { clientId: "c2", grantId: "g2", label: "Cursor" }),
          ],
          devices: [
            create(DeviceSchema, { keyId: "k1", label: "Mate 70", thisDevice: true }),
            create(DeviceSchema, { keyId: "k2", label: "MatePad", thisDevice: false }),
          ],
          pairings: [
            create(PairingDetailsSchema, { code: "AAAA-1111-BBBB", label: "Agent A" }),
            create(PairingDetailsSchema, { code: "CCCC-2222-DDDD", label: "Agent B" }),
          ],
          sessions: [
            create(SessionSchema, {
              sessionId: "s1",
              machineId: "m1",
              projectId: "p1",
              title: "First Task",
              status: SessionStatus.IDLE,
              progress: create(SessionProgressSchema, { turnCount: 1 }),
            }),
            create(SessionSchema, {
              sessionId: "s2",
              machineId: "m1",
              projectId: "p2",
              title: "Second Task",
              status: SessionStatus.RUNNING,
            }),
          ],
          next: create(SessionCursorSchema, { sessionId: "s_older" }),
          sharing: create(SharingSchema, {
            available: true,
            accountName: "Yi",
            accountEmail: "yi@example.com",
          }),
          publishedSessions: create(PublishedSessionsSchema, { available: true }),
        }),
      );

      assert.equal(snap1.loaded, true);
      assert.equal(snap1.workVersion, 3);
      assert.equal(snap1.hasMoreSessions, true);
      assert.equal(snap1.sharingAvailable, true);
      assert.equal(snap1.accountName, "Yi");
      assert.equal(snap1.publishedAvailable, true);
      assert.equal(snap1.status.consoleUrl, "https://hermesh.io");
      assert.ok(snap1.unreachableBanner !== null);
      assert.equal(snap1.unreachableBanner?.count, 1);

      // 2. Incremental WatchResponse removing single project, pairing, device, grant, machine, and session
      // while leaving existing non-removed items intact!
      const snap2 = engine.applyWatchEvent(
        create(WatchResponseSchema, {
          reset: false,
          workVersion: 4n,
          removedMachineIds: ["m2"],
          removedGrantIds: ["g2"],
          removedDeviceKeyIds: ["k2"],
          removedProjects: [create(ProjectRefSchema, { machineId: "m1", projectId: "p2" })],
          removedPairingCodes: ["CCCC-2222-DDDD"],
          deletedSessionIds: ["s2"],
        }),
      );

      assert.equal(snap2.workVersion, 4);
      assert.deepEqual(
        snap2.machines.map((m) => m.machineId),
        ["m1"],
      );
      assert.deepEqual(
        snap2.projects.map((p) => p.projectId),
        ["p1"],
      );
      assert.deepEqual(
        snap2.clients.map((c) => c.grantId),
        ["g1"],
      );
      assert.deepEqual(
        snap2.devices.map((d) => d.keyId),
        ["k1"],
      );
      assert.deepEqual(
        snap2.pairings.map((p) => p.code),
        ["AAAA-1111-BBBB"],
      );
      assert.deepEqual(
        snap2.sessions.map((s) => s.sessionId),
        ["s1"],
      );
      assert.equal(snap2.unreachableBanner, null);

      // 3. Verify signing batch cancel + deleteRootKey handling
      const receivedBatches: SigningBatchDto[] = [];
      const cancelledBatches: string[] = [];
      engine.startWatching(
        () => {},
        (b) => receivedBatches.push(b),
        (bid) => cancelledBatches.push(bid),
      );
      assert.ok(signEmit !== null);

      const pushSignReq = (r: SigningRequest) => {
        const bytes = toBinary(SigningRequestSchema, r);
        signEmit!(bytes.buffer.slice(bytes.byteOffset, bytes.byteOffset + bytes.byteLength) as ArrayBuffer);
      };

      // Queue a batch and cancel it before the 150ms settle window expires
      const eraseBody = toBinary(EraseOrderSchema, create(EraseOrderSchema, { ownerId: "o_1", eraseId: "e_1" }));
      pushSignReq(
        create(SigningRequestSchema, {
          requestId: "req_cancel_1",
          batchId: "batch_cancelled",
          type: SIGNING_TYPES.ERASE_ORDER,
          body: eraseBody,
          message: signingInput(SIGNING_TYPES.ERASE_ORDER, eraseBody),
        }),
      );
      pushSignReq(
        create(SigningRequestSchema, {
          batchId: "batch_cancelled",
          cancel: true,
        }),
      );

      // Queue a deleteRootKey request
      pushSignReq(
        create(SigningRequestSchema, {
          requestId: "req_del_key",
          batchId: "batch_del",
          deleteRootKey: true,
          rootKeyId: "rk_old_profile",
        }),
      );

      await new Promise((r) => setTimeout(r, 220));
      assert.deepEqual(cancelledBatches, ["batch_cancelled"]);
      assert.equal(receivedBatches.length, 1);
      assert.equal(receivedBatches[0]?.deleteOnly, true);
      assert.equal(receivedBatches[0]?.cards.length, 0);
      assert.equal(receivedBatches[0]?.firstSetup, false);

      const payloads = engine.getSigningPayloads(["req_del_key"]);
      assert.equal(payloads.length, 1);
      assert.equal(payloads[0]?.deleteRootKey, true);
      assert.equal(payloads[0]?.rootKeyId, "rk_old_profile");
    } finally {
      engine.stop();
    }
  });
});

describe("DemoService & HermeshEngine Full P2-P8 Facade Coverage", () => {
  test("covers Overview, LinkMap, Usage, Sessions, RichDetail, Migration, Environments & HerController", async () => {
    loadAllSyncedStringTables();
    useLanguage(["en"]);
    const engine = HermeshEngine.createDemo();
    try {
      const world = await new Promise<ReturnType<typeof engine.snapshot>>((resolve) => {
        engine.startWatching(
          (w) => {
            if (w.loaded && w.machines.length > 0 && w.sessions.length > 0) resolve(w);
          },
          () => {},
        );
      });

      assert.equal(world.status.initialized, true);
      assert.equal(world.machines.length, 2);
      assert.ok(world.sessions.length >= 2);

      // 1. Overview Needs, Guide, LinkMap, Limits & UsageView
      const needs = engine.getOverviewNeeds({
        guideState: "later",
        notificationsAllowed: true,
        hideSecondDevice: true,
        isDemo: true,
      });
      assert.ok(needs.length >= 1);
      assert.ok(needs.some((n) => n.kind === "question" || n.kind === "pairing"));

      const linkMap = engine.getLinkMap(390, "");
      assert.equal(linkMap.widthVp, 390);
      assert.ok(linkMap.environments.length >= 2);

      const limits = engine.getAgentLimits();
      assert.ok(limits.length >= 1);
      await engine.refreshAgentLimits();

      const usage = await engine.queryUsageView("week", "agent", "", "", "", "");
      assert.equal(usage.range, "week");
      assert.equal(usage.group, "agent");
      assert.ok(usage.heatmapCells.length > 0);
      assert.ok(usage.sessionsMeasure.buckets.length === 7);

      // 2. Sessions Sections, Search, ArchiveCheck, ComposerCatalog, File & Grouped Diff
      const sections = engine.getSessionSections(
        { grouping: "status", sort: "default", nest: true, showArchived: false },
        [],
        [],
      );
      assert.ok(sections.length >= 1);

      const hits = await engine.searchAllSessions("welcome", "all", "", "", "");
      assert.ok(hits.length >= 1);

      const archiveCheck = await engine.checkSessionArchive("demo-linux", "demo-finished-session");
      assert.equal(archiveCheck.timedOut, false);
      assert.ok(archiveCheck.sessionIds.includes("demo-finished-session"));

      const catalog = await engine.getComposerCatalog("demo-mac", "hello-world", false);
      assert.equal(catalog.machineId, "demo-mac");
      assert.ok(catalog.providers.length >= 2);

      const richDetail = await engine.loadRichSessionDetail("demo-linux", "demo-finished-session");
      assert.ok(richDetail.steps.length >= 2);
      assert.ok(richDetail.steps.some((s) => s.kind === "agent"));

      // Verify live subscribeRichSessionDetail event reduction
      const liveUpdates: number[] = [];
      const sub = engine.subscribeRichSessionDetail("demo-mac", "demo-question-session", (d) => {
        liveUpdates.push(d.steps.length);
      });
      await new Promise((r) => setTimeout(r, 80));
      sub.close();
      assert.ok(liveUpdates.length >= 1);

      const groupedDiff = await engine.loadGroupedSessionDiff("demo-linux", "demo-finished-session");
      assert.equal(groupedDiff.files.length, 1);
      assert.equal(groupedDiff.files[0]?.path, "src/welcome.ts");
      assert.equal(groupedDiff.byDir.length, 1);

      const dirView = await engine.listSessionDirectory("demo-linux", "demo-finished-session", "");
      assert.ok(dirView.entries.length >= 2);

      const fileDetail = await engine.readSessionFileDetail(
        "demo-linux",
        "demo-finished-session",
        "",
        "src/welcome.ts",
      );
      assert.equal(fileDetail.kind, "text");
      assert.ok(fileDetail.text.includes("renderGreeting"));

      const fileBytes = await engine.readWholeSessionFileBytes(
        "demo-linux",
        "demo-finished-session",
        "",
        "README.md",
      );
      assert.ok(new TextDecoder().decode(fileBytes).includes("Hello World"));

      const importables = await engine.listImportableCliSessions("demo-mac", "claude");
      assert.ok(importables.total >= 0);

      // 3. Answer pending question & verify turn completion
      const detailBefore = await engine.loadSessionDetail("demo-mac", "demo-question-session");
      assert.equal(detailBefore.pendingRequests.length, 1);
      const qReq = detailBefore.pendingRequests[0]!;
      await engine.answerMultiStepQuestions("demo-mac", "demo-question-session", qReq.requestId, [
        {
          itemId: qReq.questions[0]?.id ?? "greeting",
          selectedOptions: ["Hello, world!"],
          customText: "",
        },
      ]);
      await new Promise((r) => setTimeout(r, 950));
      const detailAfter = await engine.loadSessionDetail("demo-mac", "demo-question-session");
      assert.equal(detailAfter.session.status, "idle");

      // 4. Cross-Environment Session Migration stream
      const migProgress: MigrationProgressDto[] = [];
      await new Promise<void>((resolve, reject) => {
        engine.startSessionMigrationStream(
          {
            sourceSessionId: "demo-finished-session",
            targetMachineId: "demo-mac",
          },
          (p) => {
            migProgress.push(p);
          },
          (err) => {
            if (err) reject(new Error(err));
            else resolve();
          },
        );
      });
      assert.ok(migProgress.some((p) => p.phase === "completed" && p.newSessionId.length > 0));

      // 5. Collaboration, Web Publish, Environments, Storage, Folders, Grants, Profiles & Erase
      const sharing = engine.getSharingOverview();
      assert.equal(typeof sharing.available, "boolean");
      const shareLink = await engine.createCollaboratorInviteLink("demo-mac", "demo-question-session", "collaborator");
      assert.ok(shareLink.length > 0);
      const pubInfo = await engine.publishOrUpdateWebPage("demo-finished-session", true);
      assert.ok(pubInfo === null || pubInfo.url.length > 0);

      const machineDetail = engine.getMachineDetail("demo-mac");
      assert.ok(machineDetail !== null);
      assert.ok((machineDetail?.providers.length ?? 0) >= 2);
      const storage = await engine.loadMachineStorage("demo-mac", true);
      assert.ok(storage.diskTotalBytes >= 0);
      const folders = await engine.browseMachineFolders("demo-mac", "~", false);
      assert.ok(folders.folders.length >= 0);
      const repos = await engine.listRecentMachineRepos("demo-mac");
      assert.ok(repos.length >= 0);

      if (world.clients[0]) {
        const grantDetail = engine.getGrantDetail(world.clients[0].grantId);
        assert.ok(grantDetail !== null);
        assert.equal(grantDetail?.scope.isComplete, true);
      }

      const profiles = await engine.listProfiles();
      assert.ok(profiles.length >= 1);
      const eraseStatus = await engine.loadEraseStatus();
      assert.ok(Array.isArray(eraseStatus.items));
      const diag = await engine.getDiagnosticsText();
      assert.ok(diag.length > 0);

      // 6. HerController live state & sub-pages against DemoService
      await new Promise((r) => setTimeout(r, 120));
      const herState = engine.her.getState();
      assert.equal(herState.hasHerMachine, true);
      assert.equal(herState.botName, "Her");
      const sentToHer = await engine.her.sendMessage("Summarize today's progress");
      assert.equal(sentToHer, true);

      const routines = engine.her.getRoutines();
      assert.ok(Array.isArray(routines.active));
      const progressPosts = engine.her.getProgressPosts();
      assert.ok(Array.isArray(progressPosts));

      const deliverables = await engine.her.loadDeliverables("", "all");
      assert.ok(Array.isArray(deliverables.groups));

      const modelsSettings = await engine.her.loadModelsAndProviders();
      assert.ok(Array.isArray(modelsSettings.menuGroups));

      const connectors = await engine.her.loadConnectors();
      assert.equal(connectors.catalog.length, 25);

      const skills = await engine.her.loadSkills();
      assert.ok(Array.isArray(skills.systemSkills));

      const memory = await engine.her.loadMemory();
      assert.equal(typeof memory.text, "string");

      const channels = await engine.her.loadChannels();
      assert.ok(Array.isArray(channels.accounts));

      const webSearch = await engine.her.loadWebSearchSettings();
      assert.ok(Array.isArray(webSearch.sources));

      const browserSettings = await engine.her.loadBrowserSettings();
      assert.equal(typeof browserSettings.controlling, "boolean");

      // Web search source toggle writes web_search.disabled cleanly
      await engine.her.setSearchSourceEnabled("exa", false);
      const wsAfterDisable = await engine.her.loadWebSearchSettings();
      assert.equal(wsAfterDisable.sources.find((s) => s.id === "exa")?.enabled, false);
      await engine.her.setSearchSourceEnabled("exa", true);
      const wsAfterEnable = await engine.her.loadWebSearchSettings();
      assert.equal(wsAfterEnable.sources.find((s) => s.id === "exa")?.enabled, true);

      // Office review sorted groups, delText/insText without prefixes, and activity author
      const officeReview = await engine.her.loadOfficeReviewHistory(
        "her-main",
        "deliverables/quarterly-review.docx",
        "office-epoch-1",
      );
      assert.ok(officeReview.groups.length >= 1);
      assert.deepEqual(
        officeReview.groups.map((g) => g.id),
        [...officeReview.groups.map((g) => g.id)].sort(),
      );
      const firstGroupChanges = officeReview.groups[0]!.changes;
      assert.ok(firstGroupChanges.some((c) => c.delText.length > 0 && !c.delText.startsWith("− ")));
      assert.ok(firstGroupChanges.some((c) => c.insText.length > 0 && !c.insText.startsWith("+ ")));
      assert.ok(officeReview.activity.every((a) => a.author.length > 0 && a.headerText.startsWith(`v${a.revision} · `)));

      // Workbook watch returns latest revision
      const wbTile = await engine.her.openWorkbookTile(
        "her-main",
        "deliverables/metrics.xlsx",
        "Summary",
        1,
        1,
        "",
      );
      const watchedRev = await engine.her.watchWorkbook("her-main", wbTile.revision - 1);
      assert.equal(watchedRev, wbTile.revision);

      // Her mode composer catalog selects Her-enabled machine (demo-mac) & exposes Her models + reasoning
      const herCatalog = await engine.getComposerCatalog("demo-linux", "hello-world", true);
      assert.equal(herCatalog.machineId, "demo-mac");
      assert.equal(herCatalog.selectedProviderId, "her");
      assert.ok(herCatalog.providers.some((p) => p.instanceId === "her" && p.models.length >= 2));
      assert.ok(herCatalog.reasoningEfforts.length >= 2);

      // runDemoTask creates active session immediately on demo-mac and settles cleanly
      const liveTaskId = engine.runDemoTask();
      assert.ok(liveTaskId.length > 0);
      await new Promise((r) => setTimeout(r, 30));
      assert.ok(engine.snapshot().sessions.some((s) => s.sessionId === liveTaskId));

      const herStorage = await engine.her.loadStorageUsage();
      assert.ok(herStorage.totalBytes >= 0);
    } finally {
      engine.stop();
    }
  });

  test("covers parity fixes: pre-load needs, dotTone/prominent, limits, status mapping, search archive, fork, plan review & 5-lang Demo", async () => {
    loadAllSyncedStringTables();
    useLanguage(["en"]);

    // 1. Pre-watch empty world never flashes "Her isn't on"
    assert.deepEqual(
      computeOverviewNeeds(emptyWorld, {
        guideState: "done",
        notificationsAllowed: true,
        hideSecondDevice: true,
        isDemo: false,
      }),
      [],
    );

    // 2. Sender label cleaning & Her client detection
    assert.equal(cleanClientDisplayLabel("Claude (claude.ai)"), "Claude");
    assert.equal(cleanClientDisplayLabel("ChatGPT (chatgpt.com)"), "ChatGPT");
    assert.equal(cleanClientDisplayLabel("Claude (unverified.example)"), "Claude (unverified.example)");
    const herClient = create(ClientSchema, { clientId: "c-her", label: "Her Worker", herMachineId: "m1" });
    const oauthClient = create(ClientSchema, { clientId: "c-claude", label: "Claude (claude.ai)" });
    assert.equal(resolveSenderLabel("c-her", [herClient, oauthClient]), "Her");
    assert.equal(resolveSenderLabel("c-claude", [herClient, oauthClient]), "Claude");

    // 3. AgentLimits relative agoText + Gemini suppression when windows are empty
    const nowSec = 1_750_000_000;
    const limitMachines = [
      create(MachineSchema, {
        machineId: "m1",
        machineName: "Mac mini",
        online: true,
        status: create(MachineStatusSchema, {
          agents: [
            create(AgentStatusSchema, {
              name: "claude",
              available: true,
              loggedIn: true,
              limits: create(AgentLimitsSchema, {
                plan: "max",
                observedAt: create(TimestampSchema, { seconds: BigInt(nowSec - 120), nanos: 0 }),
              }),
            }),
            create(AgentStatusSchema, {
              name: "gemini",
              available: true,
              loggedIn: true,
              limits: create(AgentLimitsSchema, {
                observedAt: create(TimestampSchema, { seconds: BigInt(nowSec - 60), nanos: 0 }),
              }),
            }),
          ],
        }),
      }),
    ];
    const limitCards = computeAgentLimits(limitMachines, nowSec);
    const claudeLim = limitCards.find((c) => c.agent === "claude")!;
    assert.ok(claudeLim.reportedByLine.includes("Mac mini"));
    assert.ok(claudeLim.observedText.includes("min"));
    const geminiLim = limitCards.find((c) => c.agent === "gemini")!;
    assert.equal(geminiLim.reportedByLine, "");
    assert.equal(geminiLim.observedText, "");

    // 4. HermeshEngine status/DTO mappings, fork beforeRunOrdinal, revise_plan, and createRootOnly signing batch
    const captured: {
      forkReq: ForkSessionRequest | null;
      respondReq: RespondRuntimeRequestRequest | null;
    } = { forkReq: null, respondReq: null };
    let signEmit: ((frame: ArrayBuffer) => void) | null = null;
    const mockTransport: FfiTransport = {
      unary: (method, reqBytes) => {
        if (method.endsWith("ForkSession")) {
          captured.forkReq = fromBinary(ForkSessionRequestSchema, reqBytes);
          const bytes = toBinary(
            ForkSessionResponseSchema,
            create(ForkSessionResponseSchema, {
              session: create(SessionSchema, { sessionId: "s-forked", machineId: "m1", projectId: "app" }),
            }),
          );
          return Promise.resolve(bytes.buffer.slice(bytes.byteOffset, bytes.byteOffset + bytes.byteLength) as ArrayBuffer);
        }
        if (method.endsWith("RespondRuntimeRequest")) {
          captured.respondReq = fromBinary(RespondRuntimeRequestRequestSchema, reqBytes);
          const bytes = toBinary(RespondRuntimeRequestResponseSchema, create(RespondRuntimeRequestResponseSchema));
          return Promise.resolve(bytes.buffer.slice(bytes.byteOffset, bytes.byteOffset + bytes.byteLength) as ArrayBuffer);
        }
        return Promise.resolve(new ArrayBuffer(0));
      },
      openStream: (method, _reqBytes, onFrame) => {
        if (method === "WatchSigningRequests") signEmit = onFrame;
        return 1;
      },
      closeStream: () => {},
    };

    const eng = HermeshEngine.createLive(mockTransport);
    try {
      const nowTs = create(TimestampSchema, { seconds: BigInt(Math.floor(Date.now() / 1000) - 180), nanos: 0 });
      const snap = eng.applyWatchEvent(
        create(WatchResponseSchema, {
          reset: true,
          status: create(GetStatusResponseSchema, {
            initialized: true,
            ownerId: "o_1",
            accountAvatarUrl: "https://example.com/avatar.png",
            erased: create(ErasedSchema, { eraseId: "e_1", by: "Mate 70", pending: ["m2"] }),
          }),
          machines: [
            create(MachineSchema, { machineId: "m1", machineName: "Studio", online: true }),
            create(MachineSchema, { machineId: "m2", machineName: "EmptyBox", online: true }),
          ],
          pairings: [
            create(PairingDetailsSchema, {
              code: "1111-2222-3333",
              kind: PairingKind.MACHINE,
              label: "BuildBox",
              hostname: "buildbox.local",
              custodian: "corp-it",
            }),
          ],
          sessions: [
            create(SessionSchema, {
              sessionId: "s-failed-idle",
              machineId: "m1",
              projectId: "api",
              title: "Deploy API",
              status: SessionStatus.IDLE,
              updatedAt: nowTs,
              progress: create(SessionProgressSchema, {
                lastFailure: create(FailureSchema, { kind: FailureKind.AGENT_CRASHED, message: "crashed" }),
              }),
            }),
            create(SessionSchema, {
              sessionId: "s-paused-queue",
              machineId: "m1",
              projectId: "api",
              title: "Queued Refactor",
              status: SessionStatus.QUEUED,
              queueHeld: true,
              updatedAt: nowTs,
            }),
            create(SessionSchema, {
              sessionId: "s-bg-idle",
              machineId: "m1",
              projectId: "api",
              title: "Dev Server Task",
              status: SessionStatus.IDLE,
              activeBackgroundCount: 1,
              updatedAt: nowTs,
              progress: create(SessionProgressSchema, { currentTool: "Bash: npm run dev" }),
            }),
            create(SessionSchema, {
              sessionId: "s-archived",
              machineId: "m1",
              projectId: "api",
              title: "Old Archived Migration",
              status: SessionStatus.ARCHIVED,
              updatedAt: nowTs,
            }),
          ],
        }),
      );

      assert.equal(snap.status.accountAvatarUrl, "https://example.com/avatar.png");
      assert.equal(snap.status.erasedBy, "Mate 70");
      assert.deepEqual(snap.status.erasedPending, ["m2"]);
      assert.equal(snap.pairings[0]?.hostname, "buildbox.local");
      assert.equal(snap.pairings[0]?.custodian, "corp-it");

      const failedCard = snap.sessions.find((s) => s.sessionId === "s-failed-idle")!;
      assert.equal(failedCard.status, "failed");
      assert.equal(failedCard.needsAttention, true);

      const pausedCard = snap.sessions.find((s) => s.sessionId === "s-paused-queue")!;
      assert.equal(pausedCard.status, "paused");
      assert.equal(pausedCard.needsAttention, true);

      const bgCard = snap.sessions.find((s) => s.sessionId === "s-bg-idle")!;
      assert.equal(bgCard.status, "running");

      // NeedCard dotTone, prominent, and listLine detail
      const needs = eng.getOverviewNeeds({
        guideState: "done",
        notificationsAllowed: true,
        hideSecondDevice: true,
        isDemo: true,
      });
      const pairNeed = needs.find((n) => n.kind === "pairing")!;
      assert.equal(pairNeed.dotTone, "neutral");
      assert.equal(pairNeed.prominent, true);
      const failNeed = needs.find((n) => n.kind === "failed")!;
      assert.equal(failNeed.dotTone, "red");
      assert.equal(failNeed.prominent, false);
      assert.equal(failNeed.detail, "api · Studio");

      // Session sections: alwaysActive, includeEmptyMachines for machine grouping, and subtitle format
      const machineSections = eng.getSessionSections(
        { grouping: "machine", sort: "created_asc", nest: true, showArchived: false },
        [],
        [],
      );
      assert.equal(machineSections.length, 2);
      assert.ok(machineSections.some((sec) => sec.key === "machine:m2" && sec.totalCount === 0));
      const bgRow = machineSections.flatMap((sec) => sec.rows).find((r) => r.sessionId === "s-bg-idle")!;
      assert.equal(bgRow.subtitle, "Bash: npm run dev · api · Studio");
      const failedRow = machineSections.flatMap((sec) => sec.rows).find((r) => r.sessionId === "s-failed-idle")!;
      assert.equal(failedRow.subtitle, "api · Studio");

      // Search excludes archived when statusFilter === "all" unless includeArchived === true
      const hitsNoArch = await eng.searchAllSessions("Archived", "all", "", "", "");
      assert.equal(hitsNoArch.length, 0);
      assert.equal(eng.countArchivedSearchMatches("Archived", "", "", ""), 1);
      const hitsWithArch = await eng.searchAllSessions("Archived", "all", "", "", "", true);
      assert.equal(hitsWithArch.length, 1);

      // forkFromTurn uses beforeRunOrdinal for turn > 0 and omits both for turn <= 0
      await eng.forkFromTurn("m1", "s-bg-idle", 3, "Fork Before 3");
      assert.equal(captured.forkReq?.beforeRunOrdinal, 3);
      assert.equal(captured.forkReq?.upToRunOrdinal, 0);

      await eng.forkFromTurn("m1", "s-bg-idle", 0, "Full Fork");
      assert.equal(captured.forkReq?.beforeRunOrdinal, 0);
      assert.equal(captured.forkReq?.upToRunOrdinal, 0);

      // decideRuntimeApproval supports "revise_plan"
      await eng.decideRuntimeApproval("m1", "s-bg-idle", "req-plan-1", "revise_plan", "Add rollback step");
      assert.equal(captured.respondReq?.approvePlan, false);
      assert.equal(captured.respondReq?.decline, false);
      assert.equal(captured.respondReq?.decision, 0);
      assert.equal(captured.respondReq?.feedback, "Add rollback step");

      // Settled PLAN_REVIEW & isMine in projectRichSessionDetail
      const richProj = create(SessionProjectionSchema, {
        session: create(SessionSchema, {
          sessionId: "s-plan",
          machineId: "m1",
          projectId: "api",
          status: SessionStatus.IDLE,
          pendingRequestId: "",
        }),
        items: [
          create(TurnItemSchema, {
            itemId: "it-1",
            sessionId: "s-plan",
            runId: "r1",
            seq: 1n,
            kind: TurnItemKind.USER_MESSAGE,
            status: "completed",
            actor: create(ActorSchema, { kind: ActorKind.OWNER, id: "owner" }),
            text: "Plan the migration",
          }),
          create(TurnItemSchema, {
            itemId: "it-2",
            sessionId: "s-plan",
            runId: "r1",
            seq: 2n,
            kind: TurnItemKind.RUNTIME_REQUEST,
            status: "completed",
            requestId: "pr-1",
          }),
        ],
        requests: [
          create(RuntimeRequestSchema, {
            requestId: "pr-1",
            sessionId: "s-plan",
            runId: "r1",
            kind: RuntimeRequestKind.PLAN_REVIEW,
            status: RuntimeRequestStatus.RESOLVED,
            resolvedDecision: 1,
            resolvedFeedback: "",
            resolvedBy: create(ActorSchema, { kind: ActorKind.OWNER, id: "owner" }),
            planReview: create(PlanReviewPayloadSchema, { planId: "p1", title: "Two-phase rollout" }),
          }),
        ],
      });
      const projected = projectRichSessionDetail(richProj, eng.getWorld());
      assert.equal(projected.pendingRequests.length, 0);
      const userStep = projected.steps.find((st) => st.kind === "user")!;
      assert.equal(userStep.isMine, true);
      const settledPlanStep = projected.steps.find((st) => st.kind === "settledPlanReview")!;
      assert.equal(settledPlanStep.settledPlanApproved, true);
      assert.equal(settledPlanStep.text, "Two-phase rollout");

      // SigningBatchDto.createRootOnly
      const batches: SigningBatchDto[] = [];
      eng.startWatching(() => {}, (b) => batches.push(b));
      const rootOnlyBytes = toBinary(
        SigningRequestSchema,
        create(SigningRequestSchema, {
          requestId: "req_create_root",
          batchId: "batch_create_root",
          createRootKey: true,
        }),
      );
      signEmit!(
        rootOnlyBytes.buffer.slice(rootOnlyBytes.byteOffset, rootOnlyBytes.byteOffset + rootOnlyBytes.byteLength) as ArrayBuffer,
      );
      await new Promise((r) => setTimeout(r, 200));
      assert.equal(batches.length, 1);
      assert.equal(batches[0]?.createRootOnly, true);
    } finally {
      eng.stop();
    }

    // 5. 5-language Demo Mode localization (zh-Hans, ja, ko, de, en)
    const demoEng = HermeshEngine.createDemo();
    try {
      await new Promise<void>((resolve) => {
        demoEng.startWatching(
          (snap) => {
            if (snap.loaded) resolve();
          },
          () => {},
        );
      });
      await new Promise((r) => setTimeout(r, 40));

      const seenMemories = new Set<string>();
      const seenSkillDescs = new Set<string>();
      for (const tag of ["zh-CN", "ja-JP", "ko-KR", "de-DE", "en-US"]) {
        selectLanguage([tag]);
        const expectedWorkspace = L("Demo Workspace");
        const st = await demoEng.client.getStatus();
        assert.equal(st.account, expectedWorkspace);
        const mem = await demoEng.her.loadMemory();
        assert.ok(mem.text.length > 10);
        seenMemories.add(mem.text);
        const skills = await demoEng.her.loadSkills();
        assert.ok(skills.userSkills.length >= 2 && skills.userSkills[0]!.description.length > 5);
        seenSkillDescs.add(skills.userSkills[0]!.description);
        const routine = await demoEng.her.loadRoutineDetail("rt-1");
        assert.ok(routine.name.length > 0 && routine.prompt.length > 0);
        const herView = await demoEng.loadHerView("demo-mac");
        assert.ok(herView.messages.length >= 2);
      }
      assert.equal(seenMemories.size, 5, "Expected distinct localized memory across 5 languages");
      assert.equal(seenSkillDescs.size, 5, "Expected distinct localized skill descriptions across 5 languages");
    } finally {
      demoEng.stop();
      useLanguage(["en"]);
    }
  });
});
