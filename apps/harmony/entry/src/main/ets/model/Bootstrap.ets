// Runtime bootstrap shared by EntryAbility and RemoteNotificationExtAbility:
//   1. Installs ArkJS Web-standard globals (TextEncoder, TextDecoder, URL, AbortController)
//   2. Loads all 5-language x 5-bundle string tables from rawfile/strings/<bundle>/<lang>.json
//   3. Selects the active system language via @kit.LocalizationKit
//   4. Initializes the C++ FreeType + AndroidMath engine with rawfile/fonts/latinmodern-math.otf

import { util, url } from '@kit.ArkTS';
import { i18n, resourceManager } from '@kit.LocalizationKit';
import * as napi from 'libhermesh_napi.so';
import {
  ArkJsHostConstructors,
  installArkJsPolyfills,
  registerStringTable,
  useLanguage,
} from '../gen/hermesh_sdk';

const BUNDLES: string[] = ['app', 'notifications', 'HermeshKit', 'HermeshSessions', 'HermeshHer'];
const LANGS: string[] = ['en', 'de', 'ja', 'ko', 'zh-Hans'];

let stringsLoaded: boolean = false;
let mathFontLoaded: boolean = false;

export function bootstrapRuntime(resMgr: resourceManager.ResourceManager, initMath: boolean = true): string {
  const host: ArkJsHostConstructors = {
    TextEncoder: util.TextEncoder,
    TextDecoder: util.TextDecoder,
    URL: url.URL,
  };
  installArkJsPolyfills(host);

  if (!stringsLoaded) {
    const decoder = new util.TextDecoder('utf-8');
    for (let bIdx = 0; bIdx < BUNDLES.length; bIdx++) {
      const bundle = BUNDLES[bIdx];
      for (let lIdx = 0; lIdx < LANGS.length; lIdx++) {
        const lang = LANGS[lIdx];
        try {
          const raw = resMgr.getRawFileContentSync(`strings/${bundle}/${lang}.json`);
          const jsonText = decoder.decodeToString(raw);
          const parsed = JSON.parse(jsonText) as Record<string, Object | string>;
          registerStringTable(bundle, lang, parsed);
        } catch {
          // Missing optional table falls back to English key
        }
      }
    }
    stringsLoaded = true;
  }

  let sysLang = 'en';
  try {
    sysLang = i18n.System.getSystemLanguage();
  } catch {
    sysLang = 'en';
  }
  const chosen = useLanguage([sysLang]);

  if (initMath && !mathFontLoaded) {
    try {
      const fontBytes = resMgr.getRawFileContentSync('fonts/latinmodern-math.otf');
      mathFontLoaded = napi.mathInitFont(fontBytes);
    } catch {
      mathFontLoaded = false;
    }
  }
  return chosen;
}
