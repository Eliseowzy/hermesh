import { readFileSync } from "node:fs";
const { meta, docs } = JSON.parse(readFileSync("corpus.json", "utf8"));
const base = readFileSync("out.swift.txt", "utf8").split("\n"); base.pop();
for (const name of process.argv.slice(2)) {
  const o = readFileSync(`out.${name}.txt`, "utf8").split("\n"); o.pop();
  let diff = 0, full = 0; const perDoc = docs.map(() => 0); let first = null;
  for (let i = 0; i < base.length; i++) if (base[i] !== o[i]) { diff++; perDoc[meta[i][0]]++; first ??= i; if (meta[i][1] === Array.from(docs[meta[i][0]]).length) full++; }
  console.log(`${name.padEnd(16)} lines ${o.length}  identical ${(100 * (base.length - diff) / base.length).toFixed(2)}%  different ${diff}/${base.length}  complete documents different ${full}/${docs.length}  per document [${perDoc.join(" ")}]`);
  if (first !== null && process.env.SHOW) { let a = base[first], b = o[first] ?? ""; let k = 0; while (k < a.length && a[k] === b[k]) k++; console.log(`   first diff: doc ${meta[first][0]} prefix ${meta[first][1]}\n   ios : …${a.slice(Math.max(0, k - 60), k + 140)}\n   this: …${b.slice(Math.max(0, k - 60), k + 140)}`); }
}
