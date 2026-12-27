// 5-language localization runtime (en, de, ja, ko, zh-Hans) matching apps/android/kit/.../Strings.kt
// and iOS String(localized:). Tables are loaded from rawfile/strings/<bundle>/<lang>.json.

import { i18n, pickLanguage } from "@hermesh/core/i18n";

export type StringEntry = string | Record<string, string>;
export type StringTable = Record<string, StringEntry>;

export const SUPPORTED_LANGUAGES = ["en", "de", "ja", "ko", "zh-Hans"] as const;
export type SupportedLanguage = (typeof SUPPORTED_LANGUAGES)[number];

export const STRING_BUNDLES = {
  APP: "app",
  NOTIFICATIONS: "notifications",
  KIT: "HermeshKit",
  SESSIONS: "HermeshSessions",
  HER: "HermeshHer",
} as const;

let currentLang: SupportedLanguage = "en";
const loadedTables = new Map<string, StringTable>();
let tableLoader: ((bundle: string, lang: string) => StringTable | null) | null = null;

export function setStringTableLoader(loader: (bundle: string, lang: string) => StringTable | null): void {
  tableLoader = loader;
  loadedTables.clear();
}

export function registerStringTable(bundle: string, lang: string, table: StringTable): void {
  loadedTables.set(`${bundle}/${lang}`, table);
}

export function chooseLanguage(preferredTags: readonly string[]): SupportedLanguage {
  for (const raw of preferredTags) {
    const tag = raw.trim().replace(/_/g, "-");
    const parts = tag.split("-");
    const primary = (parts[0] ?? "").toLowerCase();
    if (primary === "en") return "en";
    if (primary === "de") return "de";
    if (primary === "ja") return "ja";
    if (primary === "ko") return "ko";
    if (primary === "zh") {
      const upper = parts.slice(1).map((p) => p.toUpperCase());
      const isTrad =
        upper.includes("HANT") || upper.includes("TW") || upper.includes("HK") || upper.includes("MO");
      if (upper.includes("HANS") || !isTrad) {
        return "zh-Hans";
      }
    }
  }
  return "en";
}

export function useLanguage(preferredTags: readonly string[]): SupportedLanguage {
  currentLang = chooseLanguage(preferredTags);
  void i18n.changeLanguage(pickLanguage([currentBcp47Locale()]));
  return currentLang;
}

export function currentLanguage(): SupportedLanguage {
  return currentLang;
}

export function currentBcp47Locale(): string {
  return currentLang === "zh-Hans" ? "zh-CN" : currentLang;
}

function getTable(bundle: string, lang: string): StringTable {
  const k = `${bundle}/${lang}`;
  const hit = loadedTables.get(k);
  if (hit) return hit;
  const loaded = tableLoader ? (tableLoader(bundle, lang) ?? {}) : {};
  loadedTables.set(k, loaded);
  return loaded;
}

const SPEC_RE = /%(\d+\$)?([-+ 0#]*)(\d*)(\.\d+)?(ll|l|hh|h|q|z|t|j)?([@dDiuUxXoOfFeEgGcCsSaAp%])/g;

export function formatSwiftString(pattern: string, args: readonly (string | number | bigint | boolean | null | undefined)[]): string {
  let autoIdx = 0;
  return pattern.replace(SPEC_RE, (_full, posGroup: string | undefined, _flags: string, _width: string, precGroup: string | undefined, _len: string | undefined, conv: string) => {
    if (conv === "%") return "%";
    const idx = posGroup ? Number.parseInt(posGroup.slice(0, -1), 10) - 1 : autoIdx++;
    const val = args[idx];
    if (val === undefined || val === null) return "";
    if (conv === "f" || conv === "F") {
      const num = typeof val === "number" ? val : Number(val);
      if (precGroup && precGroup.startsWith(".")) {
        const digits = Number.parseInt(precGroup.slice(1), 10);
        return Number.isFinite(num) ? num.toFixed(digits) : String(val);
      }
      return String(num);
    }
    if (conv === "d" || conv === "D" || conv === "i" || conv === "u" || conv === "U") {
      if (typeof val === "bigint") return val.toString();
      const num = typeof val === "number" ? Math.trunc(val) : Number.parseInt(String(val), 10);
      return Number.isFinite(num) ? String(num) : String(val);
    }
    return String(val);
  });
}

const FALLBACK_BUNDLES = [
  STRING_BUNDLES.APP,
  STRING_BUNDLES.SESSIONS,
  STRING_BUNDLES.KIT,
  STRING_BUNDLES.HER,
  STRING_BUNDLES.NOTIFICATIONS,
] as const;

function lookupInLanguage(primaryBundle: string, lang: string, key: string): StringEntry | undefined {
  const primaryHit = getTable(primaryBundle, lang)[key];
  if (primaryHit !== undefined) return primaryHit;
  for (const secondary of FALLBACK_BUNDLES) {
    if (secondary === primaryBundle) continue;
    const hit = getTable(secondary, lang)[key];
    if (hit !== undefined) return hit;
  }
  return undefined;
}

export function translate(
  bundle: string,
  key: string,
  ...args: (string | number | bigint | boolean | null | undefined)[]
): string {
  const entry =
    lookupInLanguage(bundle, currentLang, key) ??
    (currentLang !== "en" ? lookupInLanguage(bundle, "en", key) : undefined) ??
    key;
  let template: string;
  if (typeof entry === "string") {
    template = entry;
  } else {
    const firstNum = args.find((a) => typeof a === "number" || typeof a === "bigint");
    const isOne = firstNum !== undefined && Number(firstNum) === 1;
    template = (isOne ? entry.one : undefined) ?? entry.other ?? key;
  }
  return args.length === 0 ? template : formatSwiftString(template, args);
}

export function L(key: string, ...args: (string | number | bigint | boolean | null | undefined)[]): string {
  return translate(STRING_BUNDLES.APP, key, ...args);
}

export function kitL(key: string, ...args: (string | number | bigint | boolean | null | undefined)[]): string {
  return translate(STRING_BUNDLES.KIT, key, ...args);
}

export function sessionsL(key: string, ...args: (string | number | bigint | boolean | null | undefined)[]): string {
  return translate(STRING_BUNDLES.SESSIONS, key, ...args);
}

export function herL(key: string, ...args: (string | number | bigint | boolean | null | undefined)[]): string {
  return translate(STRING_BUNDLES.HER, key, ...args);
}

export function joinSentences(parts: readonly string[]): string {
  const sep = currentLang === "zh-Hans" || currentLang === "ja" ? "" : " ";
  return parts.filter((p) => p.length > 0).join(sep);
}

export function formatDateTime(unixSeconds: bigint | number): string {
  const ms = Number(unixSeconds) * 1000;
  if (!Number.isFinite(ms) || ms <= 0) return "";
  try {
    return new Intl.DateTimeFormat(currentBcp47Locale(), {
      year: "numeric",
      month: "short",
      day: "numeric",
      hour: "2-digit",
      minute: "2-digit",
    }).format(new Date(ms));
  } catch {
    return new Date(ms).toISOString();
  }
}

export function formatDateOnly(unixSeconds: bigint | number): string {
  const ms = Number(unixSeconds) * 1000;
  if (!Number.isFinite(ms) || ms <= 0) return "";
  try {
    return new Intl.DateTimeFormat(currentBcp47Locale(), {
      year: "numeric",
      month: "short",
      day: "numeric",
    }).format(new Date(ms));
  } catch {
    return new Date(ms).toISOString().slice(0, 10);
  }
}
