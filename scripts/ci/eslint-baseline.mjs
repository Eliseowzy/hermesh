// Fails when eslint-suppressions.json holds more findings of a rule than it did at the
// given commit: the frozen findings may only go down, never be added to by --suppress-all.
// Usage: node scripts/ci/eslint-baseline.mjs <commit>
import { execFileSync } from "node:child_process";
import { readFileSync } from "node:fs";

const FILE = "eslint-suppressions.json";

function totals(json) {
  const byRule = new Map();
  for (const rules of Object.values(JSON.parse(json))) {
    for (const [rule, { count }] of Object.entries(rules)) byRule.set(rule, (byRule.get(rule) ?? 0) + count);
  }
  return byRule;
}

let before;
try {
  before = execFileSync("git", ["show", `${process.argv[2]}:${FILE}`], { encoding: "utf8", stdio: ["ignore", "pipe", "ignore"] });
} catch {
  console.log(`${FILE} is not at ${process.argv[2]}: nothing to compare.`);
  process.exit(0);
}
const was = totals(before);
const now = totals(readFileSync(FILE, "utf8"));
let grew = false;
for (const [rule, count] of now) {
  const old = was.get(rule) ?? 0;
  if (count > old) {
    console.error(`${rule}: ${old} → ${count} frozen findings. Fix the new ones instead of adding them to ${FILE}.`);
    grew = true;
  }
}
if (grew) process.exit(1);
console.log(`${FILE}: no rule has more frozen findings than at ${process.argv[2]}.`);
