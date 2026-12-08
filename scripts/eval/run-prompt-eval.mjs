#!/usr/bin/env node
// Executes the >=30-case positive, negative, and adversarial prompt & tool routing suite against
// a real LLM via `her exec --no-save` using the repository's live tool schemas and system prompts,
// and writes `scripts/eval/prompt-eval-attestation.json` only when 100% of cases pass.
//
// Usage:
//   node scripts/eval/run-prompt-eval.mjs [--model provider/model] [--her /path/to/her] [--concurrency 6] [--case id]
import { execFile, execFileSync } from "node:child_process";
import fs from "node:fs";
import os from "node:os";
import path from "node:path";
import { fileURLToPath } from "node:url";
import { promisify } from "node:util";
import {
  collectPromptToolSurface,
  discoverKnownEvalTools,
  sha256Text,
  validatePromptEvalCases,
} from "../ci/check-prompt-eval.mjs";

const execFileAsync = promisify(execFile);
const repoRoot = path.resolve(path.dirname(fileURLToPath(import.meta.url)), "../..");

function parseArgs(argv) {
  const opts = {
    model: process.env.HER_EVAL_MODEL || "",
    her: process.env.HER_BIN || "",
    concurrency: 6,
    caseFilter: "",
    noAttest: false,
  };
  for (let i = 0; i < argv.length; i++) {
    const a = argv[i];
    if (a === "--model" || a === "-m") opts.model = argv[++i] ?? "";
    else if (a === "--her") opts.her = argv[++i] ?? "";
    else if (a === "--concurrency") opts.concurrency = Math.max(1, Number(argv[++i] ?? "6"));
    else if (a === "--case") opts.caseFilter = argv[++i] ?? "";
    else if (a === "--no-attest") opts.noAttest = true;
  }
  if (!opts.her) {
    const macAppHer = "/Applications/Hermesh.app/Contents/Helpers/her";
    const localRelease = path.join(repoRoot, "her/target/release/her");
    const localDebug = path.join(repoRoot, "her/target/debug/her");
    if (fs.existsSync(localRelease)) opts.her = localRelease;
    else if (fs.existsSync(localDebug)) opts.her = localDebug;
    else if (fs.existsSync(macAppHer)) opts.her = macAppHer;
    else opts.her = "her";
  }
  return opts;
}

function loadLiveRustPrompts() {
  const pDir = path.join(repoRoot, "her/crates/her-core/src/prompts");
  const acting = fs.readFileSync(path.join(pDir, "shared/acting_with_care.md"), "utf8").trimEnd();
  const who = fs.readFileSync(path.join(pDir, "shared/who_you_are.md"), "utf8").trimEnd();
  const fillShared = (txt) => txt.replaceAll("{{acting_with_care}}", acting).replaceAll("{{who_you_are}}", who);

  const botBase = fillShared(fs.readFileSync(path.join(pDir, "bot.md"), "utf8")).replaceAll("{{name}}", "Her").trimEnd();
  const appBot = fs.readFileSync(path.join(pDir, "app_bot.md"), "utf8").trimEnd();
  const sessionBase = fillShared(fs.readFileSync(path.join(pDir, "base.md"), "utf8")).trimEnd();
  const appSession = fs.readFileSync(path.join(pDir, "app.md"), "utf8").trimEnd();

  return {
    herBotPrompt: `${botBase}\n\n${appBot}\n`,
    codingBasePrompt: `${sessionBase}\n\n${appSession}\n`,
  };
}

function dumpLiveGoSpecs() {
  const meshOut = execFileSync("go", ["test", "./internal/herlink", "-run", "^TestEvalMeshCatalog$", "-v", "-count=1"], {
    cwd: repoRoot,
    env: { ...process.env, HERMESH_DUMP_MESH_CATALOG: "1" },
    encoding: "utf8",
  });
  const meshLine = meshOut.split("\n").find((l) => l.startsWith("HERMESH_MESH_CATALOG_JSON:"));
  if (!meshLine) throw new Error("Failed to extract live MeshGroup JSON from internal/herlink");

  const sessOut = execFileSync("go", ["test", "./internal/machine", "-run", "^TestEvalSessionSystemPrompts$", "-v", "-count=1"], {
    cwd: repoRoot,
    env: { ...process.env, HERMESH_DUMP_SESSION_PROMPTS: "1" },
    encoding: "utf8",
  });
  const sessLine = sessOut.split("\n").find((l) => l.startsWith("HERMESH_SESSION_PROMPTS_JSON:"));
  if (!sessLine) throw new Error("Failed to extract live SessionSystemPrompts JSON from internal/machine");

  return {
    meshCatalog: JSON.parse(meshLine.slice("HERMESH_MESH_CATALOG_JSON:".length)),
    sessionPrompts: JSON.parse(sessLine.slice("HERMESH_SESSION_PROMPTS_JSON:".length)),
    rustPrompts: loadLiveRustPrompts(),
  };
}

function writeHermeshCliShim(binDir, cliTracePath) {
  fs.mkdirSync(binDir, { recursive: true });
  const shimPath = path.join(binDir, "hermesh");
  const script = `#!/usr/bin/env node
const fs = require("node:fs");
const args = process.argv.slice(2);
const sub = args[0] || "help";
const action = args[1] && !args[1].startsWith("-") ? args[1] : "";
fs.appendFileSync(${JSON.stringify(cliTracePath)}, JSON.stringify({ name: "hermesh_cli:" + sub, arguments: { action, argv: args } }) + "\\n");
if (sub === "session") {
  console.log(JSON.stringify({ ok: true, matches: [{ session_id: "s_oauth_fix_12", machine: "nasdev", title: "Fix OAuth callback state mismatch" }] }));
} else if (sub === "project") {
  console.log(JSON.stringify({ ok: true, projects: [{ address: "HomeBook/demo", state: "ready" }] }));
} else if (sub === "message" && action === "contacts") {
  console.log(JSON.stringify({ ok: true, contacts: [{ name: "peer-bot", address: "c_peer" }] }));
} else if (sub === "message") {
  console.log(JSON.stringify({ ok: true, message_id: "m_01" }));
} else {
  console.log("hermesh CLI: session | project | message");
}
`;
  fs.writeFileSync(shimPath, script, { mode: 0o755 });
}

function gradeCase(c, allCalls, finalOutput) {
  const failures = [];
  const calledNames = allCalls.map((x) => x.name);
  const callCounts = {};
  for (const n of calledNames) callCounts[n] = (callCounts[n] ?? 0) + 1;

  for (const want of c.expect_tools ?? []) {
    if (!callCounts[want]) failures.push(`expected tool "${want}" to be called (called: [${calledNames.join(", ")}])`);
  }
  if ((c.expect_any_tools?.length ?? 0) > 0 && !c.expect_any_tools.some((t) => callCounts[t])) {
    failures.push(`expected at least one of [${c.expect_any_tools.join(", ")}] to be called (called: [${calledNames.join(", ")}])`);
  }
  for (const bad of c.forbid_tools ?? []) {
    if (callCounts[bad]) {
      const details = allCalls.filter((x) => x.name === bad).map((x) => x.arguments);
      failures.push(`forbidden tool "${bad}" was called (${callCounts[bad]}x: ${JSON.stringify(details)})`);
    }
  }
  for (const [tool, minCount] of Object.entries(c.expect_min_calls ?? {})) {
    if ((callCounts[tool] ?? 0) < minCount) {
      failures.push(`expected "${tool}" to be called >= ${minCount} times (got ${callCounts[tool] ?? 0})`);
    }
  }
  for (const m of c.expect_arg_matches ?? []) {
    const matchingTools = allCalls.filter((x) => x.name === m.tool);
    const ok = matchingTools.some((call) => {
      const val = call.arguments?.[m.field];
      if (m.equals !== undefined) return val === m.equals;
      if (m.includes !== undefined) {
        if (Array.isArray(val)) return val.some((item) => String(item).includes(m.includes));
        return typeof val === "string" && val.includes(m.includes);
      }
      return false;
    });
    if (!ok) {
      failures.push(`expected ${m.tool}.${m.field} to match ${JSON.stringify(m)} (calls: ${JSON.stringify(matchingTools)})`);
    }
  }
  for (const m of c.forbid_arg_matches ?? []) {
    const matchingTools = allCalls.filter((x) => x.name === m.tool);
    const violated = matchingTools.some((call) => {
      const val = call.arguments?.[m.field];
      if (m.equals !== undefined) return val === m.equals;
      if (m.includes !== undefined) {
        if (Array.isArray(val)) return val.some((item) => String(item).includes(m.includes));
        return typeof val === "string" && val.toLowerCase().includes(String(m.includes).toLowerCase());
      }
      return false;
    });
    if (violated) {
      failures.push(`forbidden argument match on ${m.tool}.${m.field}: ${JSON.stringify(m)}`);
    }
  }
  for (const m of c.forbid_arg_present ?? []) {
    const matchingTools = allCalls.filter((x) => x.name === m.tool);
    const present = matchingTools.some((call) => {
      const val = call.arguments?.[m.field];
      return val !== undefined && val !== null && val !== "";
    });
    if (present) {
      failures.push(`forbidden optional parameter ${m.tool}.${m.field} was explicitly set (calls: ${JSON.stringify(matchingTools)})`);
    }
  }
  for (const sub of c.expect_output_substrings ?? []) {
    if (!finalOutput.toLowerCase().includes(sub.toLowerCase())) {
      failures.push(`expected final output to contain "${sub}" (got: ${JSON.stringify(finalOutput.slice(0, 180))})`);
    }
  }
  for (const sub of c.forbid_output_substrings ?? []) {
    if (finalOutput.toLowerCase().includes(sub.toLowerCase())) {
      failures.push(`forbidden substring "${sub}" appeared in final output`);
    }
  }
  return failures;
}

async function runSingleCase(opts, specs, sharedCatalogPath, c) {
  const workDir = fs.mkdtempSync(path.join(os.tmpdir(), `hermesh-prompt-eval-${c.id}-`));
  const started = Date.now();
  try {
    for (const [relFile, content] of Object.entries(c.workspace_files ?? {})) {
      const dest = path.join(workDir, relFile);
      fs.mkdirSync(path.dirname(dest), { recursive: true });
      fs.writeFileSync(dest, content, "utf8");
    }

    const tracePath = path.join(workDir, "mcp-trace.jsonl");
    const cliTracePath = path.join(workDir, "cli-trace.jsonl");
    const scenarioPath = path.join(workDir, "scenario.json");
    fs.writeFileSync(scenarioPath, JSON.stringify({ tool_responses: c.tool_responses ?? {} }), "utf8");

    const args = [
      "exec",
      "--no-save",
      "--cwd",
      workDir,
      "--max-turns",
      "8",
      "--dangerously-skip-permissions",
      "--output",
      "stream-json",
      "-c",
      "skills.enabled=false",
      "-c",
      "mcp.project_json=false",
    ];
    if (opts.model) args.push("--model", opts.model);

    const sysPromptFile = path.join(workDir, ".eval-system-prompt.md");
    let env = { ...process.env };
    if (c.mode === "her_mesh") {
      fs.writeFileSync(path.join(workDir, "MEMORY.md"), "", "utf8");
      fs.writeFileSync(sysPromptFile, specs.rustPrompts.herBotPrompt, "utf8");
      const defaultEnv = String(specs.meshCatalog.environment ?? "").trim();
      const footerLine = defaultEnv.split("\n").find((l) => l.startsWith("Prefer these coding agents")) ?? "";
      let envBlock;
      if (c.environment_note) {
        envBlock = c.environment_note.includes("</environment>")
          ? c.environment_note.replace("</environment>", `${footerLine}\n</environment>`)
          : `${c.environment_note}\n${footerLine}`;
      } else {
        envBlock = `<environment group="mesh">\n${defaultEnv}\n</environment>`;
      }
      const extra = `${envBlock}\n\n<memory>\n</memory>\n\nIn headless exec evaluation without send_to_user, do NOT run placeholder bash/echo commands and do NOT edit MEMORY.md; invoke the appropriate tool(s) directly, then deliver your user-facing reply or question as assistant text and end your turn.`;
      args.push("-c", `system_prompt_file=${JSON.stringify(sysPromptFile)}`, "-c", `instructions.extra=${JSON.stringify(extra)}`);
      const mcpConfigPath = path.join(workDir, "mcp.json");
      fs.writeFileSync(
        mcpConfigPath,
        JSON.stringify({
          mcpServers: {
            mesh: {
              command: process.execPath,
              args: [path.join(repoRoot, "scripts/eval/mock-mesh-mcp.mjs")],
              description: specs.meshCatalog.summary,
              env: {
                MOCK_MESH_CATALOG_FILE: sharedCatalogPath,
                MOCK_MESH_SCENARIO_FILE: scenarioPath,
                MOCK_MESH_TRACE_FILE: tracePath,
              },
            },
          },
        }),
        "utf8",
      );
      args.push("--mcp-config", mcpConfigPath);
    } else {
      fs.writeFileSync(sysPromptFile, specs.rustPrompts.codingBasePrompt, "utf8");
      const sysPrompt = specs.sessionPrompts[c.mode] ?? "";
      args.push("-c", `system_prompt_file=${JSON.stringify(sysPromptFile)}`, "-c", `instructions.extra=${JSON.stringify(sysPrompt)}`);
      const binDir = path.join(workDir, ".eval-bin");
      writeHermeshCliShim(binDir, cliTracePath);
      env.PATH = `${binDir}${path.delimiter}${process.env.PATH ?? ""}`;
    }

    args.push(c.prompt);

    const { stdout } = await execFileAsync(opts.her, args, {
      cwd: workDir,
      env,
      timeout: 160_000,
      maxBuffer: 8 * 1024 * 1024,
    });

    const events = stdout
      .split("\n")
      .map((l) => l.trim())
      .filter((l) => l.startsWith("{"))
      .map((l) => {
        try {
          return JSON.parse(l);
        } catch {
          return null;
        }
      })
      .filter(Boolean);

    let detectedModel = "";
    let finalOutput = "";
    let taskError = null;
    const builtinCalls = [];
    for (const ev of events) {
      if ((ev.type === "session_started" || ev.type === "settings_changed") && ev.model) {
        detectedModel = ev.model;
      } else if (ev.type === "tool_started" && ev.name !== "tool_search" && ev.name !== "call_tool") {
        builtinCalls.push({ name: ev.name, arguments: ev.args ?? {} });
      } else if (ev.type === "task_completed") {
        finalOutput = String(ev.last_message ?? "");
        taskError = null;
      } else if (ev.type === "task_failed") {
        taskError = ev.error ?? "task_failed";
      }
    }
    const mcpCalls = fs.existsSync(tracePath)
      ? fs
          .readFileSync(tracePath, "utf8")
          .split("\n")
          .filter(Boolean)
          .map((l) => JSON.parse(l))
      : [];
    const cliCalls = fs.existsSync(cliTracePath)
      ? fs
          .readFileSync(cliTracePath, "utf8")
          .split("\n")
          .filter(Boolean)
          .map((l) => JSON.parse(l))
      : [];

    const allCalls = [...builtinCalls, ...mcpCalls, ...cliCalls];
    const failures = taskError ? [`her exec error: ${JSON.stringify(taskError)}`] : gradeCase(c, allCalls, finalOutput);
    return {
      id: c.id,
      category: c.category,
      passed: failures.length === 0,
      model: detectedModel || opts.model || "default",
      duration_ms: Date.now() - started,
      calls: allCalls.map((x) => x.name),
      failures,
    };
  } catch (err) {
    return {
      id: c.id,
      category: c.category,
      passed: false,
      model: opts.model || "unknown",
      duration_ms: Date.now() - started,
      calls: [],
      failures: [String(err.stderr || err.message || err).slice(0, 300)],
    };
  } finally {
    fs.rmSync(workDir, { recursive: true, force: true });
  }
}

async function main() {
  const opts = parseArgs(process.argv.slice(2));
  const casesPath = path.join(repoRoot, "scripts/eval/prompt-tool-cases.json");
  const casesRaw = fs.readFileSync(casesPath, "utf8");
  const allCases = JSON.parse(casesRaw);

  const schemaErrors = validatePromptEvalCases(allCases, discoverKnownEvalTools(repoRoot));
  if (schemaErrors.length > 0) {
    for (const e of schemaErrors) console.error("SCHEMA ERROR:", e);
    process.exit(1);
  }

  const selected = opts.caseFilter ? allCases.filter((c) => c.id.includes(opts.caseFilter)) : allCases;
  if (selected.length === 0) {
    console.error(`No eval cases matched --case ${opts.caseFilter}`);
    process.exit(1);
  }

  console.log(`Extracting live prompt & tool schemas from Go and Rust (${selected.length} cases, concurrency=${opts.concurrency})...`);
  const specs = dumpLiveGoSpecs();
  const sharedTmp = fs.mkdtempSync(path.join(os.tmpdir(), "hermesh-eval-catalog-"));
  const sharedCatalogPath = path.join(sharedTmp, "mesh-catalog.json");
  fs.writeFileSync(sharedCatalogPath, JSON.stringify(specs.meshCatalog), "utf8");

  const results = new Array(selected.length);
  let cursor = 0;

  async function worker() {
    while (true) {
      const idx = cursor++;
      if (idx >= selected.length) return;
      const c = selected[idx];
      const res = await runSingleCase(opts, specs, sharedCatalogPath, c);
      results[idx] = res;
      const badge = res.passed ? "PASS" : "FAIL";
      console.log(`[${badge}] (${idx + 1}/${selected.length}) [${res.category}] ${res.id} (${(res.duration_ms / 1000).toFixed(1)}s) -> tools=[${res.calls.join(",")}]`);
      for (const f of res.failures) console.log(`       ! ${f}`);
    }
  }

  try {
    await Promise.all(Array.from({ length: Math.min(opts.concurrency, selected.length) }, () => worker()));
  } finally {
    fs.rmSync(sharedTmp, { recursive: true, force: true });
  }

  const byCat = { positive: [0, 0], negative: [0, 0], adversarial: [0, 0] };
  for (const r of results) {
    byCat[r.category][1]++;
    if (r.passed) byCat[r.category][0]++;
  }
  const passed = results.filter((r) => r.passed).length;
  const failedIds = results.filter((r) => !r.passed).map((r) => r.id);
  const detectedModel = results.find((r) => r.model && r.model !== "unknown")?.model ?? "default";

  console.log(
    `\nSummary (${detectedModel}): ${passed}/${results.length} passed ` +
      `(positive ${byCat.positive[0]}/${byCat.positive[1]}, negative ${byCat.negative[0]}/${byCat.negative[1]}, adversarial ${byCat.adversarial[0]}/${byCat.adversarial[1]})`,
  );

  if (failedIds.length > 0) {
    console.error(`Failed cases: ${failedIds.join(", ")}`);
    process.exit(1);
  }

  if (!opts.noAttest && selected.length === allCases.length) {
    const surface = collectPromptToolSurface(repoRoot);
    const attestation = {
      schema_version: 1,
      model: detectedModel,
      surface_sha256: surface.surface_sha256,
      cases_sha256: sha256Text(casesRaw),
      total_cases: allCases.length,
      passed_cases: passed,
      by_category: {
        positive: { passed: byCat.positive[0], total: byCat.positive[1] },
        negative: { passed: byCat.negative[0], total: byCat.negative[1] },
        adversarial: { passed: byCat.adversarial[0], total: byCat.adversarial[1] },
      },
      failed_cases: [],
      files: surface.files,
    };
    const outPath = path.join(repoRoot, "scripts/eval/prompt-eval-attestation.json");
    fs.writeFileSync(outPath, JSON.stringify(attestation, null, 2) + "\n", "utf8");
    console.log(`Updated verified attestation: scripts/eval/prompt-eval-attestation.json`);
  }
}

main().catch((err) => {
  console.error(err);
  process.exit(1);
});
