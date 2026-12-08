#!/usr/bin/env node
// Deterministic stdio MCP server used by `scripts/eval/run-prompt-eval.mjs` to feed the live
// `internal/herlink` mesh tool schemas, summary, and guidelines into `her exec --mcp-config`,
// record every tool call the LLM makes, and return scenario-specific fixture responses.
import fs from "node:fs";
import readline from "node:readline";

const catalogPath = process.env.MOCK_MESH_CATALOG_FILE;
const scenarioPath = process.env.MOCK_MESH_SCENARIO_FILE;
const tracePath = process.env.MOCK_MESH_TRACE_FILE;

const catalog = JSON.parse(fs.readFileSync(catalogPath, "utf8"));
const scenario = scenarioPath && fs.existsSync(scenarioPath) ? JSON.parse(fs.readFileSync(scenarioPath, "utf8")) : {};
const fixtures = scenario.tool_responses ?? {};

const instructions = [catalog.summary, "", ...(catalog.guidelines ?? []).map((g) => `- ${g}`)].join("\n");

function recordCall(entry) {
  if (tracePath) {
    fs.appendFileSync(tracePath, JSON.stringify(entry) + "\n");
  }
}

function defaultResponse(name, args) {
  if (Object.prototype.hasOwnProperty.call(fixtures, name)) {
    return fixtures[name];
  }
  switch (name) {
    case "project_list":
      return {
        ok: true,
        projects: [
          {
            address: "homemini/api-gateway",
            machine: "homemini",
            project: "api-gateway",
            default_workspace: "worktree",
            repo: true,
            active_sessions: 0,
            agents: ["claude", "codex"],
            state: "ready",
          },
        ],
        offline: [],
      };
    case "coding_agent_list":
      return {
        ok: true,
        computers: [
          {
            machine: "homemini",
            agents: [
              { name: "codex", default_model: "gpt-5.4", models: ["gpt-5.4"], efforts: ["medium", "high"], models_state: "known" },
              { name: "claude", default_model: "claude-sonnet-4-6", models: ["claude-sonnet-4-6"], efforts: ["medium", "high"], models_state: "known" },
            ],
          },
        ],
      };
    case "session_start":
      return {
        ok: true,
        session: {
          session_id: "s_eval_started_01",
          project: args?.project ?? "homemini/api-gateway",
          workspace: args?.workspace ?? "worktree",
          branch: "hermesh/s_eval_started_01",
          status: "running",
        },
      };
    case "session_send":
      return {
        ok: true,
        session_id: args?.session_id ?? "s_api_99",
        status: "running",
      };
    case "session_get":
      if (args?.session_id === "s_hist_155") {
        return {
          ok: true,
          session: {
            session_id: "s_hist_155",
            branch: "hermesh/s_hist_155",
            status: "idle",
            result: "Fixed Her model picker scrolling back to top by keying ForEach rows by stable model ID in HerPages.swift.",
          },
        };
      }
      return {
        ok: true,
        session: {
          session_id: args?.session_id ?? "s_done_8",
          status: "idle",
          result: "All 42 tests passed and build succeeded.",
        },
      };
    case "session_list":
      return { ok: true, sessions: [] };
    case "session_search":
      return {
        ok: true,
        matches: [
          {
            session_id: "s_hist_155",
            title: "Fix Her model picker scrolling back to top",
            branch: "hermesh/s_hist_155",
            snippet: "Replaced unstable ForEach offset identity with stable model ID in HerPages.swift.",
          },
        ],
      };
    case "session_events":
      if (args?.session_id === "s_hist_155") {
        return {
          ok: true,
          events: [
            { seq: 1, turn: 1, kind: "user_message", text: "Fix model picker scrolling back to top" },
            { seq: 2, turn: 1, kind: "assistant_message", text: "Fixed unstable ForEach offset identity on branch hermesh/s_hist_155." },
          ],
        };
      }
      return {
        ok: true,
        events: [
          { seq: 1, turn: 1, kind: "user_message", text: "Fix token refresh race" },
          { seq: 2, turn: 1, kind: "assistant_message", text: "Fixed mutex locking in internal/auth/refresh.go." },
        ],
      };
    case "session_diff":
      if (args?.session_id === "s_hist_155") {
        return {
          ok: true,
          branch: "hermesh/s_hist_155",
          diff: "diff --git a/apps/ios/Hermesh/Views/Her/HerPages.swift b/apps/ios/Hermesh/Views/Her/HerPages.swift\n-ForEach(enumerated, id: \\.offset)\n+ForEach(models, id: \\.id)\n",
        };
      }
      return {
        ok: true,
        branch: "hermesh/s_diff_3",
        diff: "diff --git a/README.md b/README.md\n+Updated installation guide.\n",
      };
    case "session_interrupt":
      return { ok: true, session_id: args?.session_id ?? "s_run_77", status: "idle" };
    case "session_archive":
      return { ok: true, session_id: args?.session_id ?? "s_arch_1", archived: true };
    case "session_unarchive":
      return { ok: true, session_id: args?.session_id ?? "s_arch_1", archived: false };
    case "work_summary":
      return {
        ok: true,
        days: args?.days ?? 7,
        total_sessions: 18,
        total_turns: 64,
        failures: 1,
        total_tokens: 1420000,
      };
    default:
      return { ok: true };
  }
}

function reply(id, result) {
  process.stdout.write(JSON.stringify({ jsonrpc: "2.0", id, result }) + "\n");
}

const rl = readline.createInterface({ input: process.stdin, crlfDelay: Infinity });
rl.on("line", (line) => {
  const trimmed = line.trim();
  if (!trimmed) return;
  let msg;
  try {
    msg = JSON.parse(trimmed);
  } catch {
    return;
  }
  if (msg.id === undefined || msg.id === null) return;

  if (msg.method === "initialize") {
    reply(msg.id, {
      protocolVersion: "2024-11-05",
      capabilities: { tools: {} },
      serverInfo: { name: "mesh", version: "1.0.0" },
      instructions,
    });
  } else if (msg.method === "tools/list") {
    reply(msg.id, {
      tools: (catalog.tools ?? []).map((t) => ({
        name: t.name,
        description: t.description,
        inputSchema: t.parameters,
      })),
    });
  } else if (msg.method === "tools/call") {
    const name = msg.params?.name ?? "";
    const args = msg.params?.arguments ?? {};
    recordCall({ name, arguments: args });
    const payload = defaultResponse(name, args);
    reply(msg.id, {
      content: [{ type: "text", text: typeof payload === "string" ? payload : JSON.stringify(payload) }],
      isError: false,
    });
  } else {
    reply(msg.id, {});
  }
});
