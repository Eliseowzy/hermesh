// Scratch copy of the grammar set with every grammar of each module written out
// (the fix for the missing helper grammars), built from the desktop app's Shiki.
import { mkdir, readFile, writeFile } from "node:fs/promises";
import { realpathSync } from "node:fs";
import { join } from "node:path";
import { pathToFileURL } from "node:url";
const desktop = "~/CodeSpace/hermesh/apps/desktop";
const shiki = realpathSync(join(desktop, "node_modules/shiki"));
const { bundledLanguagesInfo } = await import(pathToFileURL(join(shiki, JSON.parse(await readFile(join(shiki, "package.json"), "utf8")).exports["./langs"])).href);
const out = process.argv[2]; await mkdir(join(out, "langs"), { recursive: true });
const index = {}; let n = 0; const seen = new Set();
for (const info of bundledLanguagesInfo) {
  const regs = (await info.import()).default;
  for (const g of regs) { if (seen.has(g.name)) continue; seen.add(g.name); n++; await writeFile(join(out, "langs", `${g.name}.json`), JSON.stringify(g)); index[g.name.toLowerCase()] ??= g.name; }
  for (const name of [info.id, ...(info.aliases ?? [])]) index[name.toLowerCase()] = info.id;
}
await writeFile(join(out, "langs", "index.json"), JSON.stringify(index));
await writeFile(join(out, "ids.json"), JSON.stringify(bundledLanguagesInfo.map(i => i.id)));
console.log("languages", bundledLanguagesInfo.length, "grammar files", n);
