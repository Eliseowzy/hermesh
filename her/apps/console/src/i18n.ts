import i18next from "i18next";
import { initReactI18next } from "react-i18next";
import enConsole from "./locales/en/console.json" with { type: "json" };
import enCustomize from "./locales/en/customize.json" with { type: "json" };
import enSettings from "./locales/en/settings.json" with { type: "json" };
import enYours from "./locales/en/yours.json" with { type: "json" };
import zhConsole from "./locales/zh-CN/console.json" with { type: "json" };
import zhCustomize from "./locales/zh-CN/customize.json" with { type: "json" };
import zhSettings from "./locales/zh-CN/settings.json" with { type: "json" };
import zhYours from "./locales/zh-CN/yours.json" with { type: "json" };
import jaConsole from "./locales/ja/console.json" with { type: "json" };
import jaCustomize from "./locales/ja/customize.json" with { type: "json" };
import jaSettings from "./locales/ja/settings.json" with { type: "json" };
import jaYours from "./locales/ja/yours.json" with { type: "json" };
import koConsole from "./locales/ko/console.json" with { type: "json" };
import koCustomize from "./locales/ko/customize.json" with { type: "json" };
import koSettings from "./locales/ko/settings.json" with { type: "json" };
import koYours from "./locales/ko/yours.json" with { type: "json" };
import deConsole from "./locales/de/console.json" with { type: "json" };
import deCustomize from "./locales/de/customize.json" with { type: "json" };
import deSettings from "./locales/de/settings.json" with { type: "json" };
import deYours from "./locales/de/yours.json" with { type: "json" };

// The console's text, by namespace: console (the frame, Browser), customize (Connectors and
// Skills), settings (Models, Web search and Storage) and yours (the owner's Chrome, on the Browser page).
// English holds every key; the other locales translate them (locales.test.ts). The host app supplies its language when embedded, otherwise the browser chooses.

export const languages = ["zh-CN", "en", "ja", "ko", "de"] as const;
export type Language = (typeof languages)[number];

export const resources = {
  en: { console: enConsole, customize: enCustomize, settings: enSettings, yours: enYours },
  "zh-CN": { console: zhConsole, customize: zhCustomize, settings: zhSettings, yours: zhYours },
  ja: { console: jaConsole, customize: jaCustomize, settings: jaSettings, yours: jaYours },
  ko: { console: koConsole, customize: koCustomize, settings: koSettings, yours: koYours },
  de: { console: deConsole, customize: deCustomize, settings: deSettings, yours: deYours },
} satisfies Record<Language, Record<string, object>>;

declare module "i18next" {
  interface CustomTypeOptions {
    defaultNS: "console";
    resources: (typeof resources)["en"];
  }
}

/**
 * The language for the person's preferred languages, most preferred first (BCP 47 tags as
 * the browser reports them: "zh-Hans-CN", "en-GB"): the first one the console has, else
 * English. Traditional Chinese doesn't take Simplified Chinese. (The Mac app's own rule,
 * packages/core/src/i18n.ts.)
 */
export function pickLanguage(preferred: readonly string[]): Language {
  for (const tag of preferred) {
    const [lang, ...rest] = tag.toLowerCase().replace(/_/g, "-").split("-");
    if (lang === "en") return "en";
    if (lang === "ja") return "ja";
    if (lang === "ko") return "ko";
    if (lang === "de") return "de";
    if (lang === "zh") {
      const script = rest.find((s) => s === "hans" || s === "hant");
      if (script === "hans" || (!script && !rest.some((r) => ["tw", "hk", "mo"].includes(r)))) return "zh-CN";
    }
  }
  return "en";
}

const hostLanguage = new URLSearchParams(globalThis.location?.search).get("lang");
export const i18n = i18next.createInstance();
i18n.use(initReactI18next).init({
  lng: languages.find((lng) => lng === hostLanguage) ?? pickLanguage(navigator.languages),
  fallbackLng: "en",
  supportedLngs: languages,
  resources,
  ns: ["console", "customize", "settings", "yours"],
  defaultNS: "console",
  initAsync: false,
  interpolation: { escapeValue: false },
});
