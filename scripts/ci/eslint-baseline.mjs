// Fails when eslint-suppressions.json holds more findings of an already-enabled rule
// than it did at the given commit: frozen findings may only go down, never be added to
// by --suppress-all. A brand-new rule added to eslint.config.mjs after <commit> may
// record its initial frozen baseline in the commit that introduces the rule.
// Usage: node scripts/ci/eslint-baseline.mjs <commit>
import { execFileSync } from "node:child_process";
import { readFileSync, realpathSync } from "node:fs";
import { pathToFileURL } from "node:url";

const FILE = "eslint-suppressions.json";
const CONFIG = "eslint.config.mjs";

export function totals(json) {
  const byRule = new Map();
  for (const rules of Object.values(JSON.parse(json))) {
    for (const [rule, { count }] of Object.entries(rules)) byRule.set(rule, (byRule.get(rule) ?? 0) + count);
  }
  return byRule;
}

export function compareBaselines(beforeJson, afterJson, beforeConfigText = "") {
  const was = totals(beforeJson);
  const now = totals(afterJson);
  const errors = [];
  for (const [rule, count] of now) {
    const existedAtBase = was.has(rule) || beforeConfigText.includes(`"${rule}"`);
    if (!existedAtBase) continue;
    const old = was.get(rule) ?? 0;
    if (count > old) {
      errors.push(`${rule}: ${old} → ${count} frozen findings. Fix the new ones instead of adding them to ${FILE}.`);
    }
  }
  return errors;
}

if (process.argv[1] && import.meta.url === pathToFileURL(realpathSync(process.argv[1])).href) {
  const ref = process.argv[2];
  let before;
  try {
    before = execFileSync("git", ["show", `${ref}:${FILE}`], { encoding: "utf8", stdio: ["ignore", "pipe", "ignore"] });
  } catch {
    console.log(`${FILE} is not at ${ref}: nothing to compare.`);
    process.exit(0);
  }
  let beforeConfig = "";
  try {
    beforeConfig = execFileSync("git", ["show", `${ref}:${CONFIG}`], { encoding: "utf8", stdio: ["ignore", "pipe", "ignore"] });
  } catch {
    beforeConfig = "";
  }
  const errors = compareBaselines(before, readFileSync(FILE, "utf8"), beforeConfig);
  if (errors.length > 0) {
    for (const err of errors) console.error(err);
    process.exit(1);
  }
  console.log(`${FILE}: no rule has more frozen findings than at ${ref}.`);
}
