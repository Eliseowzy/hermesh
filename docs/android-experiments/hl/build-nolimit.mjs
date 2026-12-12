import { mkdir, writeFile, cp } from "node:fs/promises";
import { createRequire } from "node:module";
import { join } from "node:path";
const here = process.cwd();
const desktop = "~/CodeSpace/hermesh/apps/desktop";
const { build } = createRequire(join(desktop, "package.json"))("vite");
const src = (await (await import("node:fs/promises")).readFile("~/CodeSpace/hermesh/apps/ios/scripts/highlighter/entry.js", "utf8"));
for (const target of ["ES2024"]) { const NOLIMIT = true;
  const dir = join(here, "variant-" + target + "-nolimit"); await mkdir(join(here, "entries"), { recursive: true }); await mkdir(dir, { recursive: true });
  const entry = join(here, "entries", `entry-${target}.js`);
  await writeFile(entry, src.replace('"../../../desktop/src/renderer/src/session/markdown/theme.ts"', JSON.stringify(join(desktop, "src/renderer/src/session/markdown/theme.ts"))).replace("createJavaScriptRegexEngine({ forgiving: true })", `createJavaScriptRegexEngine({ forgiving: true, target: "${target}" })`).replace("defaultColor: false }", "defaultColor: false, tokenizeTimeLimit: 0 }"));
  await build({ configFile: false, logLevel: "warn",
    plugins: [{ name: "desktop-shiki", resolveId(id, importer) { return importer?.startsWith(here) && id.startsWith("shiki") ? this.resolve(id, join(desktop, "index.js"), { skipSelf: true }) : null; } }],
    build: { outDir: dir, emptyOutDir: false, minify: true, target: "es2022", lib: { entry, formats: ["iife"], name: "Highlighter", fileName: () => "highlighter.js" } } });
  for (const f of ["langs", "samples.json", "ids.json"]) await cp(join(here, "fixed", f), join(dir, f), { recursive: true });
  console.log("built", target);
}
