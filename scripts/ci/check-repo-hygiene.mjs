// Whole-repository hygiene and shell portability checks (`make lint-hygiene` and CI):
// 1. No committed secrets (including modern sk-sp- / sk-ant- / sk-proj- / github_pat_ tokens) or machine-local home paths.
// 2. No reintroduced internal/competitor codenames cleaned in 1d286b61.
// 3. Every tracked *.sh script parses cleanly and avoids Bash 4+ builtins or unguarded "${arr[@]}" under `set -u`
//    that crash macOS /bin/bash 3.2 when `arr=()` is empty (fa43d6fd, 36bf2cbc).
import { execFileSync } from "node:child_process";
import fs from "node:fs";
import path from "node:path";
import { fileURLToPath, pathToFileURL } from "node:url";

const repoRoot = path.resolve(path.dirname(fileURLToPath(import.meta.url)), "../..");

const TOKEN_SECRET_RE =
  /\b(?:sk-(?:sp|ant|proj|live|test)-[A-Za-z0-9._-]{20,}|sk-[A-Za-z0-9]{32,}|AKIA[0-9A-Z]{16}|gh[pousr]_[A-Za-z0-9]{36,}|github_pat_[A-Za-z0-9_]{30,})\b/g;
const SYNTHETIC_TOKEN_PLACEHOLDER_RE = /1234567890abcdef|abcdefghijklmnop/;
const PEM_PRIVATE_KEY_HEADER_RE = /-----BEGIN (?!TEST\b|EXAMPLE\b)[A-Z ]*PRIVATE KEY-----/;
const PEM_BASE64_BODY_LINE_RE = /^\s*[A-Za-z0-9+/]{32,}={0,2}\s*$/;
const HOME_PATH_RE = /\/(?:Users|home)\/([a-z][a-z0-9_-]*)\//g;
const SAFE_HOME_NAMES = new Set([
  "me", "you", "user", "runner", "alice", "alex", "bob", "someone", "name",
  "example", "test", "tester", "work", "dev", "ci", "demo", "owner",
  "a", "etc", "u", "shiyi",
]);
const RETIRED_REF_RE = /\b(?:finxwork|t3code)\b/i;
const BASH4_RE = /\b(?:declare\s+-A|mapfile|readarray)\b|\$\{[A-Za-z_][A-Za-z0-9_]*,,\}|\$\{[A-Za-z_][A-Za-z0-9_]*\^\^\}|\|&/;

const SKIP_TEXT_SCAN = new Set([
  "pnpm-lock.yaml",
  "go.sum",
  "her/Cargo.lock",
  "her/tools/check-public.sh",
  "scripts/ci/check-repo-hygiene.mjs",
  "scripts/ci/eslint-rules.test.mjs",
]);

export function checkShellPortability(rel, content) {
  const errors = [];
  const hasNounset = /\bset\s+-[a-zA-Z]*u[a-zA-Z]*\b|\bset\s+-o\s+nounset\b/.test(content);
  const emptyArrays = new Set([...content.matchAll(/\b([A-Za-z_][A-Za-z0-9_]*)=\(\s*\)/g)].map((m) => m[1]));
  const lines = content.split("\n");
  for (let i = 0; i < lines.length; i++) {
    const trimmed = lines[i].trim();
    if (trimmed.startsWith("#")) continue;
    const b4 = trimmed.match(BASH4_RE);
    if (b4) {
      errors.push(`${rel}:${i + 1}: Bash 4+ syntax \`${b4[0]}\` breaks macOS /bin/bash 3.2.`);
    }
    if (hasNounset) {
      for (const arr of emptyArrays) {
        const bare = `"$\{${arr}[@]}"`;
        const safe = `$\{${arr}[@]+"$\{${arr}[@]}"}`;
        if (trimmed.includes(bare) && !trimmed.includes(safe)) {
          errors.push(`${rel}:${i + 1}: unguarded ${bare} under \`set -u\` crashes macOS /bin/bash 3.2 when \`${arr}=()\` is empty; use ${safe}.`);
        }
      }
    }
  }
  return errors;
}

export function checkTextHygiene(rel, content) {
  const errors = [];
  const lines = content.split("\n");
  for (let i = 0; i < lines.length; i++) {
    const line = lines[i];
    const hasTokenSecret = [...line.matchAll(TOKEN_SECRET_RE)].some((m) => !SYNTHETIC_TOKEN_PLACEHOLDER_RE.test(m[0]));
    const hasPemKey = PEM_PRIVATE_KEY_HEADER_RE.test(line) && PEM_BASE64_BODY_LINE_RE.test(lines[i + 1] ?? "");
    if (hasTokenSecret || hasPemKey) {
      errors.push(`${rel}:${i + 1}: line contains a credential-shaped secret literal.`);
    }
    for (const m of line.matchAll(HOME_PATH_RE)) {
      if (!SAFE_HOME_NAMES.has(m[1])) {
        errors.push(`${rel}:${i + 1}: line contains machine-specific home directory "/${m[0].slice(1)}".`);
      }
    }
    // IronCalc patch URL in her/Cargo.toml legitimately points to branch finx/0.9.1, not "finxwork".
    if (!rel.startsWith("docs/governance/") && RETIRED_REF_RE.test(line)) {
      errors.push(`${rel}:${i + 1}: line references retired internal/external project name (1d286b61).`);
    }
  }
  return errors;
}

export function checkRepoHygiene(root = repoRoot) {
  const raw = execFileSync("git", ["ls-files", "-z"], { cwd: root, encoding: "utf8" });
  const files = raw.split("\0").filter(Boolean);
  const errors = [];
  const hasBash = process.platform !== "win32" && fs.existsSync("/bin/bash");

  for (const rel of files) {
    if (SKIP_TEXT_SCAN.has(rel) || rel.endsWith(".lock") || rel.startsWith("her/crates/her-llm/catalog/")) continue;
    const full = path.join(root, rel);
    let buf;
    try {
      buf = fs.readFileSync(full);
    } catch {
      continue;
    }
    // Skip binary assets (NUL byte in first 8 KiB)
    if (buf.subarray(0, 8192).includes(0)) continue;
    const text = buf.toString("utf8");
    errors.push(...checkTextHygiene(rel, text));

    if (rel.endsWith(".sh")) {
      errors.push(...checkShellPortability(rel, text));
      if (hasBash) {
        try {
          execFileSync("/bin/bash", ["-n", full], { stdio: ["ignore", "pipe", "pipe"] });
        } catch (e) {
          errors.push(`${rel}: /bin/bash -n syntax error: ${String(e.stderr || e.message).trim()}`);
        }
      }
    }
  }
  return errors;
}

if (process.argv[1] && import.meta.url === pathToFileURL(fs.realpathSync(process.argv[1])).href) {
  const errors = checkRepoHygiene();
  if (errors.length > 0) {
    for (const err of errors) console.error(err);
    process.exit(1);
  }
  console.log("repo-hygiene: ok");
}
