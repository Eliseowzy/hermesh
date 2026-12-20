// Prints the new-session streaming benchmark's results (stream.spec.ts) side by side:
//   node perf/streamCompare.mjs <label>                 every scenario of one run, as columns
//   node perf/streamCompare.mjs <scenario> <label>...   one scenario across runs
// A column given as a=b,c,d is the median of runs b, c and d.
import fs from "node:fs";
import path from "node:path";

const read = (l) => JSON.parse(fs.readFileSync(path.join(import.meta.dirname, "results", `stream-${l}.json`), "utf8")).results;
const median = (xs) => [...xs].sort((a, b) => a - b)[Math.floor(xs.length / 2)];
const args = process.argv.slice(2);
let cols;
if (args.length === 1) {
  const r = read(args[0]);
  cols = Object.keys(r).map((name) => ({ name, r: r[name] }));
} else {
  const [scenario, ...labels] = args;
  cols = labels.map((arg) => {
    const [name, list] = arg.includes("=") ? arg.split("=") : [arg, arg];
    const runs = list.split(",").map((l) => read(l)[scenario] ?? {});
    const keys = [...new Set(runs.flatMap((r) => Object.keys(r)))];
    return { name, r: Object.fromEntries(keys.map((k) => [k, median(runs.map((r) => r[k]).filter((v) => v !== undefined && v !== null))])) };
  });
}
const keys = [...new Set(cols.flatMap((c) => Object.keys(c.r)))];
const width = Math.max(12, ...cols.map((c) => c.name.length + 2));
console.log(["metric".padEnd(28), ...cols.map((c) => c.name.padStart(width))].join(""));
for (const k of keys) console.log([k.padEnd(28), ...cols.map((c) => String(c.r[k] ?? "").padStart(width))].join(""));
