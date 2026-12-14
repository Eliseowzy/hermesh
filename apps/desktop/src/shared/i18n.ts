import { i18n, languages, pickLanguage, type CoreResources, type Language } from "@hermesh/core";
import deCommon from "../locales/de/common.json" with { type: "json" };
import deComputer from "../locales/de/computer.json" with { type: "json" };
import deFirstrun from "../locales/de/firstrun.json" with { type: "json" };
import deHer from "../locales/de/her.json" with { type: "json" };
import deMain from "../locales/de/main.json" with { type: "json" };
import deOverview from "../locales/de/overview.json" with { type: "json" };
import deSession from "../locales/de/session.json" with { type: "json" };
import deSettings from "../locales/de/settings.json" with { type: "json" };
import deShare from "../locales/de/share.json" with { type: "json" };
import deSheets from "../locales/de/sheets.json" with { type: "json" };
import deThread from "../locales/de/thread.json" with { type: "json" };
import deUpdates from "../locales/de/updates.json" with { type: "json" };
import enCommon from "../locales/en/common.json" with { type: "json" };
import enComputer from "../locales/en/computer.json" with { type: "json" };
import enFirstrun from "../locales/en/firstrun.json" with { type: "json" };
import enHer from "../locales/en/her.json" with { type: "json" };
import enMain from "../locales/en/main.json" with { type: "json" };
import enOverview from "../locales/en/overview.json" with { type: "json" };
import enSession from "../locales/en/session.json" with { type: "json" };
import enSettings from "../locales/en/settings.json" with { type: "json" };
import enShare from "../locales/en/share.json" with { type: "json" };
import enSheets from "../locales/en/sheets.json" with { type: "json" };
import enThread from "../locales/en/thread.json" with { type: "json" };
import enUpdates from "../locales/en/updates.json" with { type: "json" };
import jaCommon from "../locales/ja/common.json" with { type: "json" };
import jaComputer from "../locales/ja/computer.json" with { type: "json" };
import jaFirstrun from "../locales/ja/firstrun.json" with { type: "json" };
import jaHer from "../locales/ja/her.json" with { type: "json" };
import jaMain from "../locales/ja/main.json" with { type: "json" };
import jaOverview from "../locales/ja/overview.json" with { type: "json" };
import jaSession from "../locales/ja/session.json" with { type: "json" };
import jaSettings from "../locales/ja/settings.json" with { type: "json" };
import jaShare from "../locales/ja/share.json" with { type: "json" };
import jaSheets from "../locales/ja/sheets.json" with { type: "json" };
import jaThread from "../locales/ja/thread.json" with { type: "json" };
import jaUpdates from "../locales/ja/updates.json" with { type: "json" };
import koCommon from "../locales/ko/common.json" with { type: "json" };
import koComputer from "../locales/ko/computer.json" with { type: "json" };
import koFirstrun from "../locales/ko/firstrun.json" with { type: "json" };
import koHer from "../locales/ko/her.json" with { type: "json" };
import koMain from "../locales/ko/main.json" with { type: "json" };
import koOverview from "../locales/ko/overview.json" with { type: "json" };
import koSession from "../locales/ko/session.json" with { type: "json" };
import koSettings from "../locales/ko/settings.json" with { type: "json" };
import koShare from "../locales/ko/share.json" with { type: "json" };
import koSheets from "../locales/ko/sheets.json" with { type: "json" };
import koThread from "../locales/ko/thread.json" with { type: "json" };
import koUpdates from "../locales/ko/updates.json" with { type: "json" };
import zhCommon from "../locales/zh-CN/common.json" with { type: "json" };
import zhComputer from "../locales/zh-CN/computer.json" with { type: "json" };
import zhFirstrun from "../locales/zh-CN/firstrun.json" with { type: "json" };
import zhHer from "../locales/zh-CN/her.json" with { type: "json" };
import zhMain from "../locales/zh-CN/main.json" with { type: "json" };
import zhOverview from "../locales/zh-CN/overview.json" with { type: "json" };
import zhSession from "../locales/zh-CN/session.json" with { type: "json" };
import zhSettings from "../locales/zh-CN/settings.json" with { type: "json" };
import zhShare from "../locales/zh-CN/share.json" with { type: "json" };
import zhSheets from "../locales/zh-CN/sheets.json" with { type: "json" };
import zhThread from "../locales/zh-CN/thread.json" with { type: "json" };
import zhUpdates from "../locales/zh-CN/updates.json" with { type: "json" };
import { systemWords } from "./words";

// The desktop app's text, by namespace: main (the main process: menus,
// notifications, dialogs), common (what several pages share), and one per
// part of the app. English holds every key; zh-CN, ja and ko translate them.

export const resources = {
  en: { main: enMain, common: enCommon, firstrun: enFirstrun, her: enHer, overview: enOverview, session: enSession, settings: enSettings, share: enShare, sheets: enSheets, updates: enUpdates, computer: enComputer, thread: enThread },
  "zh-CN": { main: zhMain, common: zhCommon, firstrun: zhFirstrun, her: zhHer, overview: zhOverview, session: zhSession, settings: zhSettings, share: zhShare, sheets: zhSheets, updates: zhUpdates, computer: zhComputer, thread: zhThread },
  ja: { main: jaMain, common: jaCommon, firstrun: jaFirstrun, her: jaHer, overview: jaOverview, session: jaSession, settings: jaSettings, share: jaShare, sheets: jaSheets, updates: jaUpdates, computer: jaComputer, thread: jaThread },
  ko: { main: koMain, common: koCommon, firstrun: koFirstrun, her: koHer, overview: koOverview, session: koSession, settings: koSettings, share: koShare, sheets: koSheets, updates: koUpdates, computer: koComputer, thread: koThread },
  de: { main: deMain, common: deCommon, firstrun: deFirstrun, her: deHer, overview: deOverview, session: deSession, settings: deSettings, share: deShare, sheets: deSheets, updates: deUpdates, computer: deComputer, thread: deThread },
} satisfies Record<Language, Record<string, object>>;

for (const lng of languages) {
  for (const [ns, r] of Object.entries(resources[lng])) i18n.addResourceBundle(lng, ns, r);
}

declare module "i18next" {
  interface CustomTypeOptions {
    defaultNS: "core";
    resources: (typeof resources)["en"] & { core: CoreResources };
  }
}

/** What the owner chose in Settings › General › Language: the system's languages, or one of the app's. */
export type LanguageChoice = "system" | Language;

/** The language for a choice and the system's preferred languages (most preferred first). */
export function resolveLanguage(choice: LanguageChoice | undefined, preferred: readonly string[]): Language {
  return choice && choice !== "system" && languages.includes(choice) ? choice : pickLanguage(preferred);
}

/** Sets the process's language, once, before anything shows text. */
export function setLanguage(lng: Language) {
  i18n.changeLanguage(lng);
}

/**
 * On Windows and on Linux a key's variant for that system takes its place
 * where there is one ("thisMac_win": "This PC", "thisMac_linux": "This
 * Computer"; plural forms as "files_win_one"), in every language and
 * namespace (docs/windows.md §5.3). Once, before anything shows text.
 */
export function applySystemWords(system: "win" | "linux") {
  for (const lng of languages) {
    for (const ns of Object.keys(i18n.store.data[lng] ?? {})) i18n.addResourceBundle(lng, ns, systemWords(i18n.getResourceBundle(lng, ns), system), false, true);
  }
}

export { i18n, languages, type Language };
