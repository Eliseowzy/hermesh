// Reference: the same Shiki, themes and grammars with the Oniguruma (WASM) engine, which is TextMate's own regex engine.
import { readFileSync } from "node:fs";
import { createRequire } from "node:module";
import { pathToFileURL } from "node:url";
import { join } from "node:path";
import vm from "node:vm";
const desktop = "~/CodeSpace/hermesh/apps/desktop";
const req = createRequire(join(desktop, "index.js"));
const imp = (id) => import(pathToFileURL(req.resolve(id)).href);
const { createHighlighterCore } = await imp("shiki/core");
const { createOnigurumaEngine } = await imp("shiki/engine/oniguruma");
const { themes } = await import(pathToFileURL(join(desktop, "src/renderer/src/session/markdown/theme.ts")).href);
const light = themes.find((t) => t.type === "light"), dark = themes.find((t) => t.type === "dark");
const ROOT = process.argv[2];
const highlighter = await createHighlighterCore({ themes: [light, dark], langs: [], engine: createOnigurumaEngine(imp("shiki/wasm")) });
let names; const loaded = new Set();
function load(name) { names ??= JSON.parse(readFileSync(ROOT + "/langs/index.json", "utf8")); const id = names[name.toLowerCase()]; if (!id || loaded.has(id)) return id; const g = JSON.parse(readFileSync(ROOT + "/langs/" + id + ".json", "utf8")); loaded.add(id); for (const d of g.embeddedLangs ?? []) load(d); highlighter.loadLanguageSync(g); return id; }
const Highlighter = { highlight(code, lang) { const id = load(lang); if (!id) return null; const { tokens } = highlighter.codeToTokens(code, { lang: id, themes: { light: light.name, dark: dark.name }, defaultColor: false, tokenizeTimeLimit: 0 }); return JSON.stringify(tokens.map((line) => line.map((t) => [t.content, t.htmlStyle?.["--shiki-light"] ?? "", t.htmlStyle?.["--shiki-dark"] ?? "", t.fontStyle ?? 0]))); } };
const lines = [];
vm.runInNewContext(readFileSync(process.argv[3], "utf8"), { ROOT, Highlighter, readFile: (p) => readFileSync(p, "utf8"), print: (s) => lines.push(s) });
console.log(lines.join("\n"));
