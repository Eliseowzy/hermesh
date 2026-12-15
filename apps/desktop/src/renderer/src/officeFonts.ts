import {
  configureFontCdn, createFontProvider, resolveBundledFamilyFace, resolveLightVariantFace, resolveMetricCompatFace,
  type BundledFontLoader, type BundledFontScript, type FontProvider,
} from "@betteroffice/fonts";
import type { Bridge } from "../../shared/bridge";

// Use BetterOffice's script classification for Office names and their localized aliases.
function localFaces(script: BundledFontScript | undefined, bold: boolean, family = ""): string[] {
  if (script === "cjk-sc") {
    const sans = ["PingFang SC", "Microsoft YaHei", "Noto Sans CJK SC", "Noto Sans SC", "SimSun"];
    if (/仿宋|fangsong/i.test(family)) return ["STFangsong", "FangSong", "Songti SC", ...sans];
    if (/楷|kaiti/i.test(family)) return ["Kaiti SC", "KaiTi", "STKaiti", ...sans];
    return /宋|simsun|serif|songti/i.test(family) ? ["Songti SC", "SimSun", "Noto Serif CJK SC", ...sans] : sans;
  }
  if (script === "cjk-tc") {
    const sans = ["PingFang TC", "Microsoft JhengHei", "Noto Sans CJK TC", "Noto Sans TC", "PMingLiU"];
    return /明體|mingliu|serif/i.test(family) ? ["Songti TC", "PMingLiU", "Noto Serif CJK TC", ...sans] : sans;
  }
  if (script === "cjk-jp") {
    // The unqualified family can select W0 (ultralight) on macOS.
    const sans = [bold ? "Hiragino Sans W6" : "Hiragino Sans W4", "Hiragino Kaku Gothic ProN", "Yu Gothic", "Meiryo", "MS Gothic", "Noto Sans CJK JP", "Noto Sans JP"];
    return /明朝|mincho|serif/i.test(family) ? ["Hiragino Mincho ProN", "Yu Mincho", "MS Mincho", "Noto Serif CJK JP", ...sans] : sans;
  }
  if (script === "cjk-kr") {
    const sans = ["Apple SD Gothic Neo", "Malgun Gothic", "Gulim", "Noto Sans CJK KR", "Noto Sans KR"];
    return /바탕|궁서|batang|gungsuh|serif/i.test(family) ? ["AppleMyungjo", "Batang", "Noto Serif CJK KR", ...sans] : sans;
  }
  return [];
}

// BetterOffice puts embedded faces ahead of this provider in its font chains.
export function officeFonts(read?: Bridge["officeFont"], office: "word" | "powerpoint" = "word"): FontProvider {
  configureFontCdn({ baseUrl: false });
  const bundled = createFontProvider();
  if (!read) return bundled;

  const installed = (names: string[], bold: boolean, italic: boolean, fallback: BundledFontLoader) => async () => {
    for (const name of new Set(names)) {
      try {
        const bytes = await read(name, bold, italic);
        if (bytes?.length) return new Uint8Array(bytes).buffer;
      } catch {
        // A disconnected bridge cannot look up the remaining families either.
        break;
      }
    }
    return fallback();
  };

  // Share one coverage face per script and style, even when runs name different fonts.
  const scripts = new Map<string, BundledFontLoader>();
  return {
    ...bundled,
    resolve(family, bold, italic) {
      const name = family.trim().replace(/_GB2312$/i, "");
      const face = resolveMetricCompatFace(name, bold, italic) ?? resolveBundledFamilyFace(name, false, false)
        ?? resolveLightVariantFace(name, bold, italic);
      const substitutes = localFaces(face?.script, bold, name);
      const compatible = bundled.resolve(family, bold, italic) ?? bundled.resolveFamily(family, bold, italic);
      return installed([family, ...substitutes], bold, italic, compatible ?? bundled.resolveLastResort(family, bold, italic, office));
    },
    resolveScriptFallback(script, bold, italic, family) {
      const names = localFaces(script, bold);
      if (!names.length) return bundled.resolveScriptFallback(script, bold, italic, family);
      const key = `${script}-${bold}-${italic}`;
      let loader = scripts.get(key);
      if (!loader) {
        loader = installed(names, bold, italic, bundled.resolve("Arial", bold, italic)!);
        scripts.set(key, loader);
      }
      return loader;
    },
  };
}
