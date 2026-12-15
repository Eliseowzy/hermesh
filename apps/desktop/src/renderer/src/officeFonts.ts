import { configureFontCdn, createFontProvider, type FontProvider } from "@betteroffice/fonts";
import type { Bridge } from "../../shared/bridge";

// BetterOffice puts embedded faces ahead of this provider in its font chains.
export function officeFonts(read?: Bridge["officeFont"], office: "word" | "powerpoint" = "word"): FontProvider {
  configureFontCdn({ baseUrl: false });
  const bundled = createFontProvider();
  return {
    ...bundled,
    resolve(family, bold, italic) {
      const compatible = bundled.resolve(family, bold, italic) ?? bundled.resolveFamily(family, bold, italic);
      if (!read) return compatible;
      return async () => {
        const bytes = await read(family, bold, italic).catch(() => {
          // A disconnected desktop bridge should still allow offline font fallback.
          return null;
        });
        if (bytes?.length) return new Uint8Array(bytes).buffer;
        return (compatible ?? bundled.resolveLastResort(family, bold, italic, office))();
      };
    },
  };
}
