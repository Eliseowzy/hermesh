import { spawn, spawnSync } from "node:child_process";
import { createInterface } from "node:readline";
import { appendFileSync, copyFileSync, existsSync, mkdirSync, mkdtempSync, rmSync, writeFileSync } from "node:fs";
import { homedir } from "node:os";
import { join, resolve } from "node:path";
import { fileURLToPath } from "node:url";
import { once } from "node:events";
import { setTimeout as sleep } from "node:timers/promises";

const root = fileURLToPath(new URL("../../../", import.meta.url));
export const her = resolve(process.env.HER_BIN || join(root, "her/target/debug/her"));
export const ab = resolve(process.env.AGENT_BROWSER_BIN || join(root, "../agent-browser/cli/target/debug/agent-browser"));
export const chrome = resolve(process.env.CHROME_BIN || "/Applications/Google Chrome.app/Contents/MacOS/Google Chrome");
export const model = "bailian-token-plan/glm-5.3";
export const limits = [900000, 300000];
export function serviceFailure(results) {
  return results.find(r => r.status === "task_failed" &&
    (/quota|rate.limit|429|余额|额度|authentication|invalid.api.key/i.test(JSON.stringify(r.error))))?.error;
}
const mcpTools = ("open read snapshot batch back forward reload click dblclick fill type press hover focus check uncheck select scroll " +
  "wait_ms wait_for_selector wait_for_text wait_for_url wait_for_load dialog_status dialog_accept dialog_dismiss screenshot " +
  "get_text get_value get_attr get_count get_url get_title find tab_new tab_list tab_switch tab_close frame_switch frame_main eval close")
  .split(" ").map(name => "agent_browser_" + name);

function configure(dir, arm, fixed) {
  const home = join(dir, "home");
  const cwd = join(dir, "empty");
  mkdirSync(cwd);
  mkdirSync(join(home, "models/lists"), { recursive: true });
  const list = "models/lists/bailian-token-plan.json";
  const catalog = join(process.env.HER_HOME || join(homedir(), ".her"), list);
  if (existsSync(catalog)) copyFileSync(catalog, join(home, list));
  const env = { ...process.env, HER_HOME: home };
  delete env.HER_MODEL;
  delete env.HER_PERMISSION_MODE;
  const mcpEnv = {
    HOME: dir, AGENT_BROWSER_SOCKET_DIR: join(dir, "ab"), AGENT_BROWSER_SESSION: "research",
    AGENT_BROWSER_EXECUTABLE_PATH: chrome,
    ...(fixed ? { AGENT_BROWSER_ALLOWED_DOMAINS: "127.0.0.1" } : {}),
  };
  const config = `
[models]
network = false
[tools]
enabled = []
[agents]
enabled = false
[skills]
enabled = false
[web_search]
enabled = false
[desktop]
enabled = false
[browser]
enabled = ${arm === "hermesh"}
extension = false
backend = "managed"
executable = ${JSON.stringify(chrome)}
headless = true
${fixed ? 'allowed_domains = ["127.0.0.1"]' : ""}
[browser.sites]
"*" = "act"
`;
  const mcp = `
[mcp_servers.research]
command = ${JSON.stringify(ab)}
args = ["mcp", "--tools", "all"]
description = "Browser navigation, snapshot, read, interactions, tabs, waits and batch."
enabled_tools = ${JSON.stringify(mcpTools)}
required = true
approval = "never"
exposure = "deferred"
[mcp_servers.research.env]
${Object.entries(mcpEnv).map(([k, v]) => k + " = " + JSON.stringify(v)).join("\n")}
`;
  writeFileSync(join(home, "config.toml"), config + (arm === "agent-browser" ? mcp : ""));
  return { cwd, env, mcpEnv };
}

export function checkSession(session, names, arm) {
  if (session.model !== model || session.thinking !== "high") {
    throw Error("需要已登录的百炼 GLM-5.3 High。请先运行 her models --refresh --provider bailian-token-plan。实际 " +
      session.model + " / " + session.thinking);
  }
  const native = names.includes("browser_navigate") && names.includes("browser_batch");
  const mcp = names.includes("mcp__research__agent_browser_open") && names.includes("mcp__research__agent_browser_batch");
  if (native !== (arm === "hermesh") || mcp !== (arm === "agent-browser") ||
      names.some(name => ["web_search", "bash", "read", "write", "edit", "spawn_agent"].includes(name) ||
        (name.startsWith("mcp__") && (arm !== "agent-browser" || !name.startsWith("mcp__research__"))) ||
        (name.startsWith("browser_") && arm !== "hermesh"))) {
    throw Error("工具隔离或发现失败 " + names.join(", "));
  }
}

// A single Her process and session across both prompts keeps tabs, history and tool discovery.
export async function session({ arm, mode, prompts, trace, budgets = limits }) {
  const dir = mkdtempSync("/tmp/her-study-");
  const { cwd, env, mcpEnv } = configure(dir, arm, mode === "fixed");
  const child = spawn(her, ["serve", "--stdio"], { cwd, env, stdio: ["pipe", "pipe", "pipe"] });
  // A dead child closes both directions. Let the read loop report that failure
  // to this worker rather than aborting unrelated trials with an unhandled EPIPE.
  child.stdin.on("error", () => child.kill());
  const exited = once(child, "close");
  const lines = createInterface({ input: child.stdout })[Symbol.asyncIterator]();
  let stderr = "", id = 0, sessionId, timer, phase, ended, expired;
  child.stderr.on("data", chunk => { stderr = (stderr + chunk).slice(-1500); });
  const log = record => appendFileSync(trace, JSON.stringify(record) + "\n");
  const send = (method, params) => {
    child.stdin.write(JSON.stringify({ jsonrpc: "2.0", id: ++id, method, params }) + "\n");
    return id;
  };
  const op = input => send("session/op", { session_id: sessionId, op: input });
  async function next() {
    const { value, done } = await lines.next();
    if (done) throw Error("Her 进程提前退出 " + stderr);
    const msg = JSON.parse(value);
    if (msg.error) throw Error(msg.error.message);
    if (msg.method === "session/event") {
      const e = msg.params.event;
      if (e.type === "message_completed" && e.message.role === "assistant") {
        e.message.content = e.message.content.filter(part => part.type !== "thinking");
      }
      if (e.type !== "message_delta") log({ phase, ...e });
      if (e.type === "approval_requested") op({ type: "approval", call_id: e.call_id, decision: { type: "deny" } });
      if (["task_failed", "task_completed", "task_interrupted"].includes(e.type)) ended = e;
    }
    return msg;
  }
  async function call(method, params) {
    const request = send(method, params);
    for (;;) {
      const msg = await next();
      if (msg.id === request) return msg.result;
    }
  }
  const outputs = [];
  try {
    timer = setTimeout(() => child.kill("SIGKILL"), 60000);
    await call("initialize", { protocol_version: 2, client_info: { name: "browser-study" } });
    const created = await call("session/new", { cwd, model, thinking: "high", permission_mode: "auto" });
    sessionId = created.session_id;
    const params = { session_id: sessionId };
    let names;
    for (let i = 0; i < 50; i++) {
      names = (await call("tools/list", params)).tools.filter(t => t.available).map(t => t.name);
      if (arm !== "agent-browser" || names.some(n => n.startsWith("mcp__research__"))) break;
      await sleep(100);
    }
    checkSession(created.snapshot.session, names, arm);
    log({ type: "preflight", session: created.snapshot.session, names });
    clearTimeout(timer);
    for (const [index, text] of prompts.entries()) {
      phase = index;
      ended = null;
      expired = false;
      const start = performance.now();
      timer = setTimeout(() => {
        expired = true;
        op({ type: "interrupt" });
        timer = setTimeout(() => child.kill("SIGKILL"), 10000);
      }, budgets[index]);
      op({ type: "prompt", input: [{ type: "text", text }],
        ...(arm === "judge" ? {} : { time_budget_ms: budgets[index] }) });
      try {
        for (;;) {
          const message = await next();
          if (ended && (message.params?.event?.type === "idle" || ended.type !== "task_completed")) break;
        }
      } catch (error) {
        if (!expired) throw error;
      } finally {
        clearTimeout(timer);
      }
      const status = expired ? "timeout" : ended?.reason || ended?.type;
      outputs.push({ status, text: ended?.last_message || "", ms: Math.round(performance.now() - start), error: ended?.error });
      if (status !== "done") break;
    }
    if (child.exitCode === null && !child.killed) send("session/close", params);
    return outputs;
  } finally {
    clearTimeout(timer);
    child.stdin.end();
    const kill = setTimeout(() => child.kill("SIGKILL"), 5000);
    await exited;
    clearTimeout(kill);
    if (arm === "agent-browser" && existsSync(mcpEnv.AGENT_BROWSER_SOCKET_DIR)) {
      const closed = spawnSync(ab, ["close", "--all"], { cwd, env: { ...mcpEnv, PATH: env.PATH }, timeout: 60000 });
      if (closed.status !== 0) {
        console.error("浏览器会话未正常退出，请核对", mcpEnv.AGENT_BROWSER_SOCKET_DIR);
        // Keep the sockets reachable so a later close can still reach this run's daemons.
      } else rmSync(dir, { recursive: true, force: true });
    } else {
      rmSync(dir, { recursive: true, force: true });
    }
  }
}
