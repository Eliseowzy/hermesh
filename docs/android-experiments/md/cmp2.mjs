import { readFileSync } from "node:fs";
const { meta, docs } = JSON.parse(readFileSync("corpus.json", "utf8"));
const norm = (s) => { let p; s = s.replace(/,text\[""\]/g, "").replace(/\(text\[""\],/g, "(").replace(/\(text\[""\]\)/g, ""); do { p = s; s = s.replace(/"\],text\["/g, ""); } while (p !== s); return s; };
const rd = (n) => { const a = readFileSync(`out.${n}.txt`, "utf8").split("\n"); a.pop(); return a.map(norm); };
const [bn, cn, show = "0"] = process.argv.slice(2); const base = rd(bn), o = rd(cn);
let diff = 0, full = 0; const perDoc = docs.map(() => 0); const shown = new Set(); let printed = 0;
for (let i = 0; i < base.length; i++) if (base[i] !== o[i]) {
  diff++; perDoc[meta[i][0]]++; const complete = meta[i][1] === Array.from(docs[meta[i][0]]).length; if (complete) full++;
  if (printed < +show) { let a = base[i], b = o[i]; let k = 0; while (k < a.length && a[k] === b[k]) k++; const key = meta[i][0] + ":" + a.slice(Math.max(0, k - 12), k + 6) + "|" + b.slice(k, k + 6); if (!shown.has(key) && (printed === 0 || diff % (+process.argv[5] || 7) === 0 || complete)) { shown.add(key); printed++; console.log(`  doc ${meta[i][0]} prefix ${meta[i][1]}${complete ? " (complete)" : ""}\n    ${bn}: …${a.slice(Math.max(0, k - 50), k + 110)}\n    ${cn}: …${b.slice(Math.max(0, k - 50), k + 110)}`); } }
}
console.log(`${cn} vs ${bn}: identical ${(100 * (base.length - diff) / base.length).toFixed(1)}%  different ${diff}/${base.length}  complete documents different ${full}/${docs.length}  per document [${perDoc.join(" ")}]`);
