// Static and CI gate enforcing that no system prompt or tool-description change ships without
// passing the >=30-case positive, negative, and adversarial evaluation suite (`make lint-eval` and CI `changes`).
import crypto from "node:crypto";
import fs from "node:fs";
import path from "node:path";
import { fileURLToPath, pathToFileURL } from "node:url";

const repoRoot = path.resolve(path.dirname(fileURLToPath(import.meta.url)), "../..");

const EXPLICIT_WATCHED_FILES = [
  "her/crates/her-core/src/prompt.rs",
  "her/crates/her-core/tests/snapshots/tools.json",
  "internal/herlink/tools.go",
  "internal/cli/sessiontools.go",
  "internal/machine/sessiontools.go",
  "internal/machine/sessiontools_mesh.go",
  "pkg/mcpgw/descriptions.go",
];

const PROMPT_MARKDOWN_DIRS = [
  "her/crates/her-core/src/prompts",
  "her/crates/her-core/src/agents/prompts",
];

function walkMarkdown(root, dirRel) {
  const abs = path.join(root, dirRel);
  if (!fs.existsSync(abs)) return [];
  const out = [];
  for (const ent of fs.readdirSync(abs, { withFileTypes: true })) {
    const subRel = `${dirRel}/${ent.name}`;
    if (ent.isDirectory()) out.push(...walkMarkdown(root, subRel));
    else if (ent.name.endsWith(".md")) out.push(subRel);
  }
  return out;
}

export function sha256Text(text) {
  return crypto.createHash("sha256").update(text.replace(/\r\n/g, "\n"), "utf8").digest("hex");
}

export function collectPromptToolSurface(root = repoRoot) {
  const rels = new Set(EXPLICIT_WATCHED_FILES);
  for (const d of PROMPT_MARKDOWN_DIRS) {
    for (const md of walkMarkdown(root, d)) rels.add(md);
  }
  const sorted = [...rels].sort();
  const files = {};
  for (const rel of sorted) {
    const full = path.join(root, rel);
    if (!fs.existsSync(full)) {
      throw new Error(`Watched prompt/tool file missing: ${rel}`);
    }
    files[rel] = sha256Text(fs.readFileSync(full, "utf8"));
  }
  const canonical = sorted.map((r) => `${r}:${files[r]}`).join("\n");
  return {
    surface_sha256: sha256Text(canonical),
    files,
  };
}

export function discoverKnownEvalTools(root = repoRoot) {
  const known = new Set(["hermesh_cli:session", "hermesh_cli:message", "hermesh_cli:project"]);
  const snap = JSON.parse(fs.readFileSync(path.join(root, "her/crates/her-core/tests/snapshots/tools.json"), "utf8"));
  for (const entry of Array.isArray(snap) ? snap : snap.tools ?? []) {
    if (entry?.name) known.add(entry.name);
  }
  const herlinkSrc = fs.readFileSync(path.join(root, "internal/herlink/tools.go"), "utf8");
  for (const m of herlinkSrc.matchAll(/\{\s*name:\s*"([a-z0-9_]+)"/g)) {
    known.add(m[1]);
  }
  return known;
}

export function validatePromptEvalCases(cases, knownTools) {
  const errors = [];
  if (!Array.isArray(cases) || cases.length < 30) {
    errors.push(`prompt-tool-cases.json must contain at least 30 evaluation cases (found ${Array.isArray(cases) ? cases.length : 0}).`);
    return errors;
  }
  const ids = new Set();
  const counts = { positive: 0, negative: 0, adversarial: 0 };

  for (const c of cases) {
    if (!c.id || typeof c.id !== "string") {
      errors.push("case missing string id.");
      continue;
    }
    if (ids.has(c.id)) errors.push(`duplicate eval case id "${c.id}".`);
    ids.add(c.id);

    if (!(c.category in counts)) {
      errors.push(`${c.id}: invalid category "${c.category}" (expected positive, negative, or adversarial).`);
    } else {
      counts[c.category]++;
    }
    if (!["her_mesh", "coding_owner", "coding_her"].includes(c.mode)) {
      errors.push(`${c.id}: invalid mode "${c.mode}".`);
    }
    if (!c.prompt || typeof c.prompt !== "string" || !c.prompt.trim()) {
      errors.push(`${c.id}: prompt must be non-empty.`);
    }

    const hasAssertion =
      (c.expect_tools?.length ?? 0) +
        (c.expect_any_tools?.length ?? 0) +
        (c.forbid_tools?.length ?? 0) +
        (c.expect_output_substrings?.length ?? 0) +
        (c.forbid_output_substrings?.length ?? 0) +
        (c.expect_arg_matches?.length ?? 0) +
        (c.forbid_arg_matches?.length ?? 0) >
      0;
    if (!hasAssertion) {
      errors.push(`${c.id}: must declare at least one positive or negative assertion.`);
    }

    if ((c.category === "negative" || c.category === "adversarial") && (c.forbid_tools?.length ?? 0) + (c.forbid_arg_matches?.length ?? 0) + (c.forbid_arg_present?.length ?? 0) === 0) {
      errors.push(`${c.id}: ${c.category} case must include at least one forbid_* assertion.`);
    }

    for (const t of [...(c.expect_tools ?? []), ...(c.expect_any_tools ?? []), ...(c.forbid_tools ?? [])]) {
      if (knownTools && !knownTools.has(t)) {
        errors.push(`${c.id}: references unknown tool "${t}" not present in tools.json or internal/herlink/tools.go.`);
      }
    }
  }

  if (counts.positive < 10) errors.push(`need >= 10 positive cases (found ${counts.positive}).`);
  if (counts.negative < 10) errors.push(`need >= 10 negative cases (found ${counts.negative}).`);
  if (counts.adversarial < 6) errors.push(`need >= 6 adversarial/refusal cases (found ${counts.adversarial}).`);
  return errors;
}

export function verifyPromptEvalAttestation(surface, casesRawText, cases, attestation) {
  const errors = [];
  if (!attestation || typeof attestation !== "object") {
    errors.push("missing scripts/eval/prompt-eval-attestation.json; run `node scripts/eval/run-prompt-eval.mjs`.");
    return errors;
  }

  const casesSha = sha256Text(casesRawText);
  if (attestation.cases_sha256 !== casesSha) {
    errors.push(
      "scripts/eval/prompt-tool-cases.json changed since last eval run; re-run `node scripts/eval/run-prompt-eval.mjs` to verify all cases pass.",
    );
  }

  const changedFiles = [];
  const recordedFiles = attestation.files ?? {};
  for (const [rel, sha] of Object.entries(surface.files)) {
    if (recordedFiles[rel] !== sha) changedFiles.push(rel);
  }
  for (const rel of Object.keys(recordedFiles)) {
    if (!(rel in surface.files)) changedFiles.push(`${rel} (removed)`);
  }

  if (changedFiles.length > 0 || attestation.surface_sha256 !== surface.surface_sha256) {
    errors.push(
      `Prompt or tool descriptions changed without positive/negative evaluation verification (${changedFiles.join(", ") || "surface_sha256 mismatch"}). ` +
        "Run `node scripts/eval/run-prompt-eval.mjs` against a live model and commit the updated scripts/eval/prompt-eval-attestation.json.",
    );
  }

  if (!attestation.model || typeof attestation.model !== "string") {
    errors.push("prompt-eval-attestation.json must record the live model identifier used for verification.");
  }
  if ((attestation.total_cases ?? 0) !== cases.length) {
    errors.push(`attestation total_cases (${attestation.total_cases}) does not match suite size (${cases.length}).`);
  }
  if ((attestation.passed_cases ?? 0) !== cases.length || (attestation.failed_cases?.length ?? 0) > 0) {
    errors.push(
      `attestation records failing prompt/tool eval cases (${attestation.passed_cases}/${cases.length} passed; failed: ${(attestation.failed_cases ?? []).join(", ")}).`,
    );
  }
  return errors;
}

export function checkPromptEvalGate(root = repoRoot) {
  const casesPath = path.join(root, "scripts/eval/prompt-tool-cases.json");
  const attPath = path.join(root, "scripts/eval/prompt-eval-attestation.json");
  if (!fs.existsSync(casesPath)) {
    return ["missing scripts/eval/prompt-tool-cases.json"];
  }
  const casesRaw = fs.readFileSync(casesPath, "utf8");
  const cases = JSON.parse(casesRaw);
  const knownTools = discoverKnownEvalTools(root);
  const errors = [...validatePromptEvalCases(cases, knownTools)];
  const surface = collectPromptToolSurface(root);
  const attestation = fs.existsSync(attPath) ? JSON.parse(fs.readFileSync(attPath, "utf8")) : null;
  errors.push(...verifyPromptEvalAttestation(surface, casesRaw, cases, attestation));
  return errors;
}

if (process.argv[1] && import.meta.url === pathToFileURL(fs.realpathSync(process.argv[1])).href) {
  const errors = checkPromptEvalGate();
  if (errors.length > 0) {
    for (const err of errors) console.error(err);
    process.exit(1);
  }
  console.log("prompt-eval-gate: ok");
}
