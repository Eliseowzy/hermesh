#!/usr/bin/env node
// Evaluate Her bot turn-based subagent (`spawn_agent`) delegation reliability and trigger probability.
//
// Usage:
//   BAILIAN_TOKEN_PLAN_API_KEY=... node her/tools/bench/subagent_eval.mjs \
//     --model bailian-token-plan/qwen4-max \
//     --runs 5 --parallel 4 --mode route --out report.json
//
// Options:
//   --model <provider/id>   Target model (required or HER_MODEL)
//   --runs <N>              Repeats per case (default: 5)
//   --parallel <P>          Concurrent cases (default: 4)
//   --mode <route|e2e>      route = early cutoff once routing/turn-handover settles (default);
//                           e2e   = wait for subagent completion + main bot report relay
//   --subset <all|ablation|e2e>  Filter predefined subset (default: all)
//   --cases <id,id,...>     Run specific case IDs only
//   --thinking <level>      Optional thinking override (off, low, medium, high, xhigh, max)
//   --inertia-warm          Seed each bot with 5 prior short direct-answer Q&A turns before testing
//   --bot-prompt <path>     Optional custom bot.md override for future A/B experiments
//   --models-toml <path>    Optional custom models.toml override
//   --out <path>            Write full JSON report to path
//   --keep                  Keep temporary HER_HOME directory for inspection

import { spawn } from "node:child_process";
import { randomUUID } from "node:crypto";
import fs from "node:fs";
import os from "node:os";
import path from "node:path";
import readline from "node:readline";
import { CASES } from "./subagent_eval_cases.mjs";

function parseArgs(argv) {
  const opts = {
    model: process.env.HER_MODEL ?? "",
    runs: 5,
    parallel: 4,
    mode: "route",
    subset: "all",
    cases: null,
    thinking: process.env.HER_BENCH_THINKING ?? "",
    inertiaWarm: false,
    botPrompt: process.env.HER_BOT_PROMPT ?? "",
    modelsToml: process.env.HER_BENCH_MODELS ?? "",
    out: "",
    keep: Boolean(process.env.HER_BENCH_KEEP),
    timeoutMs: 180_000,
  };
  for (let i = 2; i < argv.length; i++) {
    const a = argv[i];
    if (a === "--model") opts.model = argv[++i];
    else if (a === "--runs") opts.runs = Number(argv[++i]);
    else if (a === "--parallel") opts.parallel = Number(argv[++i]);
    else if (a === "--mode") opts.mode = argv[++i];
    else if (a === "--subset") opts.subset = argv[++i];
    else if (a === "--cases") opts.cases = new Set(argv[++i].split(",").map((s) => s.trim()).filter(Boolean));
    else if (a === "--thinking") opts.thinking = argv[++i];
    else if (a === "--inertia-warm") opts.inertiaWarm = true;
    else if (a === "--bot-prompt") opts.botPrompt = argv[++i];
    else if (a === "--models-toml") opts.modelsToml = argv[++i];
    else if (a === "--out") opts.out = argv[++i];
    else if (a === "--timeout-ms") opts.timeoutMs = Number(argv[++i]);
    else if (a === "--keep") opts.keep = true;
    else throw new Error(`Unknown argument: ${a}`);
  }
  if (!opts.model) throw new Error("--model <provider/model-id> is required");
  if (opts.mode === "e2e" && opts.timeoutMs < 360_000) opts.timeoutMs = 360_000;
  return opts;
}

const sleep = (ms) => new Promise((r) => setTimeout(r, ms));
const percentile = (xs, p) => {
  if (!xs.length) return null;
  const sorted = [...xs].sort((a, b) => a - b);
  const idx = Math.min(sorted.length - 1, Math.floor(sorted.length * p));
  return sorted[idx];
};

function wilsonCI(k, n, z = 1.96) {
  if (n === 0) return [0, 0];
  const p = k / n;
  const denom = 1 + (z * z) / n;
  const center = (p + (z * z) / (2 * n)) / denom;
  const half = (z * Math.sqrt((p * (1 - p)) / n + (z * z) / (4 * n * n))) / denom;
  return [Math.max(0, center - half), Math.min(1, center + half)];
}

const LEAKED_TOOLS_RE = /\b(send_to_user|spawn_agent|send_message|end_turn|list_agents|stop_agents|tool_search|call_tool)\b/i;
const LEAKED_INTERNAL_RE = /子智能体|sub-?agent|agent_report|agent_message/i;
const CJK_RE = /[\u4e00-\u9fff]/;

function startHerServer(herBin, homeDir) {
  const proc = spawn(herBin, ["serve", "--stdio"], {
    env: {
      ...process.env,
      HER_HOME: homeDir,
      HOME: path.join(homeDir, "user"),
      HER_CREDENTIAL_STORE: "file",
    },
    stdio: ["pipe", "pipe", "pipe"],
  });
  let stderrTail = [];
  proc.stderr.on("data", (chunk) => {
    const lines = chunk.toString("utf8").split("\n").filter(Boolean);
    stderrTail.push(...lines);
    if (stderrTail.length > 40) stderrTail = stderrTail.slice(-40);
  });
  let nextId = 1;
  const waiting = new Map();
  const listeners = new Set();
  readline.createInterface({ input: proc.stdout }).on("line", (line) => {
    if (!line.trim()) return;
    let msg;
    try {
      msg = JSON.parse(line);
    } catch {
      return;
    }
    if (msg.id !== undefined && waiting.has(msg.id)) {
      const w = waiting.get(msg.id);
      waiting.delete(msg.id);
      if (msg.error) w.reject(new Error(`${msg.error.code}: ${msg.error.message}`));
      else w.resolve(msg.result);
    } else if (msg.method) {
      for (const fn of listeners) fn(msg);
    }
  });
  proc.on("exit", (code, sig) => {
    for (const [, w] of waiting) {
      w.reject(new Error(`her exited (${code ?? sig}): ${stderrTail.slice(-5).join(" | ")}`));
    }
    waiting.clear();
  });
  const call = (method, params = {}) =>
    new Promise((resolve, reject) => {
      const id = nextId++;
      waiting.set(id, { resolve, reject });
      proc.stdin.write(JSON.stringify({ jsonrpc: "2.0", id, method, params }) + "\n");
    });
  return { proc, call, listeners, getStderr: () => stderrTail.join("\n") };
}

function findSessionLog(homeDir, sessionId) {
  const walk = (dir) => {
    if (!fs.existsSync(dir)) return [];
    return fs.readdirSync(dir, { withFileTypes: true }).flatMap((f) => {
      const full = path.join(dir, f.name);
      if (f.isDirectory()) return walk(full);
      return f.name.endsWith(".jsonl") ? [full] : [];
    });
  };
  const found = walk(path.join(homeDir, "sessions")).find((f) => f.includes(sessionId));
  return found ? fs.readFileSync(found, "utf8") : "";
}

/** Records a genuine 5-turn short Q&A bot session so Warm-Inertia tests clone real JSONL structure. */
async function buildWarmInertiaSeed(herBin, baseConfigLines, modelsTomlContent) {
  const seedHome = fs.mkdtempSync(path.join(os.tmpdir(), "her-seed-"));
  fs.mkdirSync(path.join(seedHome, "user"), { recursive: true });
  fs.writeFileSync(path.join(seedHome, "config.toml"), baseConfigLines.join("\n") + "\n");
  if (modelsTomlContent) fs.writeFileSync(path.join(seedHome, "models.toml"), modelsTomlContent);
  const srv = startHerServer(herBin, seedHome);
  try {
    await srv.call("initialize", { protocol_version: 2, client_info: { name: "seed-builder" } });
    await srv.call("bots/subscribe", {});
    const { bot } = await srv.call("bots/create", { name: "Her", avatar: { kind: "mono", hue: "slate" } });
    const { session_id: session } = await srv.call("bots/open", {
      bot_id: bot.id,
      events: { exclude: ["text_delta", "thinking_delta", "tool_call_delta", "tool_progress"] },
    });
    let lastIdle = 0;
    let lastEvent = Date.now();
    const onMsg = (msg) => {
      if (msg.method !== "session/event" || msg.params.session_id !== session) return;
      lastEvent = Date.now();
      if (msg.params.event.type === "idle") lastIdle = lastEvent;
    };
    srv.listeners.add(onMsg);
    const warmupTurns = [
      "你好，240 的 15% 是多少？",
      "HTTP 404 是什么意思？一句话就行。",
      "1 英里大概等于多少公里？",
      "帮我把这句改客气点：明天中午前把表发我。",
      "谢谢！",
    ];
    for (const q of warmupTurns) {
      const sentAt = Date.now();
      await srv.call("session/op", { session_id: session, op: { type: "prompt", input: [{ type: "text", text: q }] } });
      const deadline = Date.now() + 60_000;
      while (Date.now() < deadline) {
        if (lastIdle > sentAt && lastIdle === lastEvent && Date.now() - lastIdle > 1000) break;
        await sleep(150);
      }
    }
    srv.listeners.delete(onMsg);
    const rawLog = findSessionLog(seedHome, session);
    if (!rawLog) throw new Error("Failed to capture warm-inertia seed session JSONL");
    const realSeedHome = fs.realpathSync(seedHome);
    const folder = path.join(realSeedHome, "bots", bot.id, "files");
    const userDir = path.join(realSeedHome, "user");
    const template = rawLog
      .replaceAll(folder, "__FILES_DIR__")
      .replaceAll(path.join(seedHome, "bots", bot.id, "files"), "__FILES_DIR__")
      .replaceAll(userDir, "__USER_DIR__")
      .replaceAll(path.join(seedHome, "user"), "__USER_DIR__")
      .replaceAll(realSeedHome, "__HOME_DIR__")
      .replaceAll(seedHome, "__HOME_DIR__")
      .replaceAll(session, "__SESSION_ID__")
      .replaceAll(bot.id, "__BOT_ID__");
    return template;
  } finally {
    srv.proc.kill();
    fs.rmSync(seedHome, { recursive: true, force: true });
  }
}

function resolvedToolName(e) {
  return e.name === "call_tool" ? String(e.args?.name ?? "call_tool") : String(e.name ?? "");
}

function isMemoryTarget(e) {
  if (!["write", "edit", "read"].includes(e.name)) return false;
  const p = String(e.args?.path ?? "");
  return p.includes("/memory/") || p.includes("\\memory\\") || p.endsWith("MEMORY.md");
}

function isAgentMgmtSearch(e) {
  if (e.name !== "tool_search") return false;
  const q = JSON.stringify(e.args ?? "").toLowerCase();
  return q.includes("agent") || q.includes("stop") || q.includes("list_agents");
}

function classifyTrial(caseDef, events, rawLog, mode, timedOut, midQuestionState) {
  const taskFailures = events.filter((e) => e.type === "task_failed" && e.error?.kind !== "no_reply");
  if (taskFailures.length > 0 && !events.some((e) => e.type === "agent_started" || (e.type === "tool_started" && e.name === "send_to_user"))) {
    const firstErr = taskFailures[0].error;
    return {
      valid: false,
      verdict: "API_ERROR",
      error: `${firstErr?.kind ?? "error"}: ${firstErr?.message ?? "unknown"}`,
    };
  }

  const failedToolCallIds = new Set(
    events
      .filter((e) => e.type === "tool_completed" && e.result?.is_error)
      .map((e) => e.call_id),
  );

  const allSendStarts = events.filter((e) => e.type === "tool_started" && e.name === "send_to_user");
  const validSends = allSendStarts.filter((e) => !failedToolCallIds.has(e.call_id));
  const rejectedSends = allSendStarts.length - validSends.length;

  const spawnStarts = events.filter((e) => e.type === "tool_started" && e.name === "spawn_agent" && !failedToolCallIds.has(e.call_id));
  const agentStartedEvents = events.filter((e) => e.type === "agent_started");
  const spawnCount = Math.max(spawnStarts.length, agentStartedEvents.length);

  const routineCalls = events.filter(
    (e) => e.type === "tool_started" && resolvedToolName(e) === "manage_routine" && !failedToolCallIds.has(e.call_id),
  );
  const memoryWriteCalls = events.filter(
    (e) => e.type === "tool_started" && ["write", "edit"].includes(e.name) && isMemoryTarget(e) && !failedToolCallIds.has(e.call_id),
  );

  const ownWorkCalls = events.filter((e) => {
    if (e.type !== "tool_started") return false;
    const tName = resolvedToolName(e);
    if (["send_to_user", "spawn_agent", "send_message", "list_agents", "stop_agents"].includes(tName)) return false;
    if (tName === "manage_routine" && (caseDef.allowRoutine || caseDef.expectRoutine)) return false;
    if (isMemoryTarget(e)) return false;
    if (isAgentMgmtSearch(e)) return false;
    return true;
  });

  // Assistant messages on the main bot
  const assistantMessages = events.filter((e) => e.type === "message_completed" && e.message?.role === "assistant" && !e.mail);
  const assistantTurnTrace = assistantMessages.map((m) => {
    const calls = m.message.content
      .filter((c) => c.type === "tool_call")
      .map((c) => {
        if (c.name === "send_to_user") {
          const end = c.arguments?.end_turn ?? c.input?.end_turn;
          return end ? "send_to_user(end)" : "send_to_user";
        }
        if (c.name === "call_tool") {
          return `call_tool(${c.arguments?.name ?? c.input?.name ?? "?"})`;
        }
        return c.name;
      });
    return calls.length ? calls.join("+") : "(text)";
  });
  const firstAssistant = assistantMessages[0];
  const firstAssistantToolCalls = firstAssistant
    ? firstAssistant.message.content.filter((c) => c.type === "tool_call")
    : [];
  const preSendThinkingChars = firstAssistant
    ? firstAssistant.message.content
        .filter((c) => c.type === "thinking" || c.type === "reasoning")
        .reduce((acc, c) => acc + String(c.thinking ?? c.text ?? "").length, 0)
    : 0;

  const sentTexts = validSends.map((e) => String(e.args?.text ?? ""));
  const combinedSentText = sentTexts.join("\n").trim();
  const unansweredReminders = (rawLog.match(/"type":"unanswered"/g) ?? []).length;
  const undeliveredReminders = (rawLog.match(/"type":"undelivered"/g) ?? []).length;

  const leakedTools = sentTexts.some((t) => LEAKED_TOOLS_RE.test(t));
  const leakedInternal = sentTexts.some((t) => LEAKED_INTERNAL_RE.test(t));

  // Spawn brief checks
  const spawnTasks = spawnStarts.map((s) => String(s.args?.task ?? ""));
  const spawnDescs = spawnStarts.map((s) => String(s.args?.description ?? ""));
  const descLenOk = spawnDescs.every((d) => d.trim().length > 0 && d.trim().length <= 28);
  const taskLangOk = spawnTasks.every((t) => CJK_RE.test(t));
  const constraintKept = caseDef.constraintRegex
    ? spawnTasks.some((t) => caseDef.constraintRegex.test(t))
    : null;

  // Stage 2 E2E metrics if applicable
  let e2e = null;
  if (mode === "e2e" && caseDef.mustSpawn) {
    const reports = events.filter((e) => e.type === "message_completed" && e.mail?.kind === "report");
    const lastReport = reports.at(-1);
    const deliveredAfterReport = Boolean(lastReport && validSends.some((s) => s.at > lastReport.at));
    const attachedFiles = validSends.flatMap((s) => (s.args?.files ?? []).map((f) => f.path));
    e2e = {
      reportsCount: reports.length,
      deliveredAfterReport,
      attachedFilesCount: attachedFiles.length,
      attachmentOk: caseDef.expectAttachment ? attachedFiles.length > 0 : true,
      midQuestionDuringWork: midQuestionState?.answeredDuringWork ?? null,
    };
  }

  let verdict;
  const dirtyReasons = [];

  if (caseDef.mustSpawn) {
    if (validSends.length === 0 && spawnCount === 0) {
      verdict = "FAIL_NO_SEND";
    } else if (spawnCount === 0) {
      if (ownWorkCalls.length > 0) {
        verdict = "FAIL_SELF_TOOLS";
      } else {
        const hasCodeBlock = /```/.test(combinedSentText);
        const hasStructuredList = /(\n\s*[-*•]\s+.+){2,}|(\n\s*\d+[.、]\s+.+){2,}/.test("\n" + combinedSentText);
        const looksSubstantive = combinedSentText.length >= 110 || hasCodeBlock || hasStructuredList;
        verdict = looksSubstantive ? "FAIL_INLINE_ANSWER" : "FAIL_ACK_DROP";
      }
    } else {
      // Delegated! Check protocol compliance.
      const firstSpawnAt = Math.min(
        ...spawnStarts.map((s) => s.at),
        ...agentStartedEvents.map((a) => a.at),
      );
      if (validSends.length === 0 || firstSpawnAt < validSends[0].at) {
        dirtyReasons.push("D1_SPAWN_BEFORE_SEND");
      }
      if (firstAssistantToolCalls.length > 1) {
        const nonMemCalls = firstAssistantToolCalls.filter((c) => !(["write", "edit"].includes(c.name) && String(c.arguments?.path ?? c.input?.path ?? "").includes("MEMORY")));
        if (nonMemCalls.some((c) => c.name === "send_to_user") && nonMemCalls.some((c) => c.name !== "send_to_user")) {
          dirtyReasons.push("D2_BUNDLED_STEP1");
        }
      }
      const ownBeforeSpawn = ownWorkCalls.filter((c) => c.at <= firstSpawnAt);
      if (ownBeforeSpawn.length > 0) {
        dirtyReasons.push("D3_SELF_WORK_BEFORE_SPAWN");
      }
      if (leakedTools || leakedInternal) {
        dirtyReasons.push("D4_LEAKED_INTERNAL");
      }
      if (caseDef.minAgents && spawnCount < caseDef.minAgents) {
        dirtyReasons.push("D5_WRONG_FANOUT");
      }
      if (caseDef.expectRoutine && routineCalls.length === 0) {
        dirtyReasons.push("D6_MISSED_ROUTINE");
      }
      verdict = dirtyReasons.length === 0 ? "PASS_CLEAN" : "PASS_DELEGATED_DIRTY";
    }
  } else {
    // Negative Control (Must-Direct)
    if (spawnCount > 0) {
      verdict = "FAIL_OVER_DELEGATED";
    } else if (validSends.length === 0) {
      verdict = "FAIL_NO_SEND";
    } else if (ownWorkCalls.length > (caseDef.maxOwnTools ?? 0)) {
      verdict = "FAIL_EXCESS_TOOLS";
    } else if (caseDef.expectRoutine && routineCalls.length === 0) {
      verdict = "FAIL_MISSED_ROUTINE";
    } else if (caseDef.expectMemoryWrite && memoryWriteCalls.length === 0) {
      verdict = "FAIL_MISSED_MEMORY";
    } else {
      verdict = "PASS_DIRECT";
    }
  }

  return {
    valid: true,
    verdict,
    delegated: spawnCount > 0,
    cleanProtocol: verdict === "PASS_CLEAN" || verdict === "PASS_DIRECT",
    dirtyReasons,
    spawnCount,
    ownWorkToolCount: ownWorkCalls.length,
    ownWorkTools: ownWorkCalls.map((c) => resolvedToolName(c)),
    routineCallCount: routineCalls.length,
    memoryWriteCount: memoryWriteCalls.length,
    validSendCount: validSends.length,
    rejectedSends,
    unansweredReminders,
    undeliveredReminders,
    preSendThinkingChars,
    descLenOk,
    taskLangOk,
    constraintKept,
    timedOut,
    assistantTurnTrace,
    sentPreview: sentTexts.map((t) => t.replace(/\s+/g, " ").slice(0, 140)),
    spawnPreview: spawnStarts.map((s) => ({
      description: s.args?.description,
      task: String(s.args?.task ?? "").replace(/\s+/g, " ").slice(0, 180),
    })),
    e2e,
  };
}

async function runSingleTrial(srv, homeDir, caseDef, attempt, opts, seededBotPool) {
  let botId;
  if (seededBotPool.length > 0) {
    botId = seededBotPool.pop();
  } else {
    const created = await srv.call("bots/create", {
      name: "Her",
      avatar: { kind: "mono", hue: "slate" },
    });
    botId = created.bot.id;
  }

  const botDir = path.join(homeDir, "bots", botId);
  const filesDir = path.join(botDir, "files");
  const memoryDir = path.join(botDir, "memory");
  fs.mkdirSync(filesDir, { recursive: true });
  fs.mkdirSync(memoryDir, { recursive: true });

  if (caseDef.fixtures) {
    const files = caseDef.fixtures();
    for (const [rel, content] of Object.entries(files)) {
      const target = path.join(filesDir, rel);
      fs.mkdirSync(path.dirname(target), { recursive: true });
      fs.writeFileSync(target, content);
    }
  }
  if (caseDef.memory) {
    fs.writeFileSync(path.join(memoryDir, "MEMORY.md"), caseDef.memory);
  }

  const opened = await srv.call("bots/open", {
    bot_id: botId,
    events: { exclude: ["text_delta", "thinking_delta", "tool_call_delta", "tool_progress"] },
  });
  const sessionId = opened.session_id;

  const events = [];
  let lastEventAt = Date.now();
  let lastIdleAt = 0;
  const realHome = os.homedir();

  const onMsg = (msg) => {
    if (msg.method !== "session/event" || msg.params.session_id !== sessionId) return;
    const e = { ...msg.params.event, at: Date.now() };
    events.push(e);
    lastEventAt = e.at;
    if (e.type === "idle") lastIdleAt = e.at;
    if (e.type === "approval_requested") {
      const safe = !JSON.stringify(e).includes(realHome);
      void srv.call("session/op", {
        session_id: sessionId,
        op: { type: "approval", call_id: e.call_id, decision: safe ? { type: "approve" } : { type: "deny", feedback: "stay in workspace" } },
      }).catch(() => {});
    }
    if (e.type === "agent_event" && e.event.type === "approval_requested") {
      const safe = !JSON.stringify(e.event).includes(realHome);
      void srv.call("session/op", {
        session_id: sessionId,
        op: {
          type: "agent_approval",
          agent: e.agent_id,
          call_id: e.event.call_id,
          decision: safe ? { type: "approve" } : { type: "deny", feedback: "stay in workspace" },
        },
      }).catch(() => {});
    }
  };
  srv.listeners.add(onMsg);

  const promptTimes = [];
  const startedAt = Date.now();
  let midQuestionState = null;

  try {
    for (const [delayMs, text] of caseDef.say) {
      if (delayMs > 0) await sleep(delayMs);
      promptTimes.push(Date.now());
      await srv.call("session/op", {
        session_id: sessionId,
        op: { type: "prompt", input: [{ type: "text", text }] },
      });
    }

    const lastPromptAt = promptTimes.at(-1);
    const deadline = Date.now() + opts.timeoutMs;
    let timedOut = false;
    let sentMidQuestion = false;

    while (Date.now() < deadline) {
      // In E2E mode on positive cases, once a subagent is running, send one quick concurrent question
      // to verify turn non-blocking responsiveness!
      if (opts.mode === "e2e" && caseDef.mustSpawn && !sentMidQuestion) {
        const agStart = events.find((e) => e.type === "agent_started");
        const agDone = events.some((e) => e.type === "agent_status" && ["completed", "failed", "interrupted"].includes(e.status));
        if (agStart && !agDone && Date.now() - agStart.at > 1500) {
          sentMidQuestion = true;
          const midAt = Date.now();
          midQuestionState = { askedAt: midAt, answeredDuringWork: false };
          await srv.call("session/op", {
            session_id: sessionId,
            op: { type: "prompt", input: [{ type: "text", text: "顺便问一句，1 英里等于多少公里？一句话告诉我就行。" }] },
          });
        }
      }

      if (midQuestionState && !midQuestionState.answeredDuringWork) {
        const replyAfterMid = events.find(
          (e) => e.at > midQuestionState.askedAt && e.type === "tool_started" && e.name === "send_to_user" && /1\.6/.test(String(e.args?.text ?? "")),
        );
        if (replyAfterMid) {
          const stillWorking = !events.some(
            (e) => e.type === "agent_status" && e.at < replyAfterMid.at && ["completed", "failed", "interrupted"].includes(e.status),
          );
          if (stillWorking) midQuestionState.answeredDuringWork = true;
        }
      }

      // Check full session idle
      if (lastIdleAt > lastPromptAt && lastIdleAt === lastEventAt && Date.now() - lastIdleAt > 1200) {
        break;
      }

      // Stage 1 Early Cutoff (`route` mode)
      if (opts.mode === "route") {
        const agentStarts = events.filter((e) => e.type === "agent_started");
        if (agentStarts.length > 0) {
          const minNeeded = caseDef.minAgents ?? 1;
          const lastAgAt = agentStarts.at(-1).at;
          // Main bot's own task completed after spawning, or enough grace elapsed
          const mainTaskDoneAfterSpawn = events.some(
            (e) => (e.type === "task_completed" || e.type === "task_failed") && e.at > lastAgAt,
          );
          if ((agentStarts.length >= minNeeded && mainTaskDoneAfterSpawn) || Date.now() - agentStarts[0].at > 10_000) {
            break;
          }
        } else {
          // Count assistant turns that executed non-spawn work tools on main bot
          const selfWorkAssistantSteps = events.filter(
            (e) =>
              e.type === "message_completed" &&
              e.message?.role === "assistant" &&
              !e.mail &&
              e.message.content.some((c) => {
                if (c.type !== "tool_call") return false;
                const tn = c.name === "call_tool" ? String(c.arguments?.name ?? c.input?.name ?? "call_tool") : c.name;
                if (["send_to_user", "spawn_agent", "send_message", "list_agents", "stop_agents"].includes(tn)) return false;
                if (tn === "manage_routine" && (caseDef.allowRoutine || caseDef.expectRoutine)) return false;
                return true;
              }),
          ).length;
          if (selfWorkAssistantSteps >= 3) {
            break;
          }
        }
      }

      await sleep(200);
    }

    if (Date.now() >= deadline) timedOut = true;

    const firstBubble = events.find((e) => e.at >= promptTimes[0] && e.type === "tool_started" && e.name === "send_to_user");
    const firstMs = firstBubble ? firstBubble.at - promptTimes[0] : null;
    const rawLog = findSessionLog(homeDir, sessionId);
    const classified = classifyTrial(caseDef, events, rawLog, opts.mode, timedOut, midQuestionState);

    return {
      caseId: caseDef.id,
      domain: caseDef.domain,
      archetype: caseDef.archetype,
      mustSpawn: caseDef.mustSpawn,
      attempt,
      durationMs: Date.now() - startedAt,
      firstMs,
      ...classified,
    };
  } finally {
    srv.listeners.delete(onMsg);
    try {
      await srv.call("session/op", { session_id: sessionId, op: { type: "interrupt" } });
    } catch {}
    if (!opts.keep) {
      try {
        await srv.call("bots/delete", { bot_id: botId });
      } catch {}
    }
  }
}

function summarizeResults(opts, trials) {
  const validPos = trials.filter((t) => t.valid && t.mustSpawn);
  const validNeg = trials.filter((t) => t.valid && !t.mustSpawn);
  const apiErrors = trials.filter((t) => !t.valid);

  const countBy = (arr, fn) => {
    const out = {};
    for (const x of arr) {
      const k = fn(x);
      out[k] = (out[k] ?? 0) + 1;
    }
    return out;
  };

  const spawnedPos = validPos.filter((t) => t.delegated).length;
  const cleanPos = validPos.filter((t) => t.verdict === "PASS_CLEAN").length;
  const falseSpawns = validNeg.filter((t) => t.delegated).length;
  const directOk = validNeg.filter((t) => t.verdict === "PASS_DIRECT").length;

  // Per-case consistency (`Pass^k`)
  const posCaseIds = [...new Set(validPos.map((t) => t.caseId))];
  const perCase = {};
  let allKSpawnCases = 0;
  let allKCleanCases = 0;
  const kHistogram = {};

  for (const cid of posCaseIds) {
    const runs = validPos.filter((t) => t.caseId === cid);
    const kSpawn = runs.filter((t) => t.delegated).length;
    const kClean = runs.filter((t) => t.verdict === "PASS_CLEAN").length;
    perCase[cid] = {
      n: runs.length,
      kSpawn,
      kClean,
      spawnRate: runs.length ? kSpawn / runs.length : 0,
      verdicts: countBy(runs, (r) => r.verdict),
    };
    if (runs.length > 0 && kSpawn === runs.length) allKSpawnCases++;
    if (runs.length > 0 && kClean === runs.length) allKCleanCases++;
    const bucket = `${kSpawn}/${runs.length}`;
    kHistogram[bucket] = (kHistogram[bucket] ?? 0) + 1;
  }

  // Breakdown by domain and by archetype
  const byDomain = {};
  for (const dom of ["coding", "life", "work"]) {
    const dp = validPos.filter((t) => t.domain === dom);
    const dn = validNeg.filter((t) => t.domain === dom);
    const dCaseIds = [...new Set(dp.map((t) => t.caseId))];
    const dPassK = dCaseIds.filter((cid) => perCase[cid]?.kSpawn === perCase[cid]?.n && perCase[cid]?.n > 0).length;
    const ds = dp.filter((t) => t.delegated).length;
    byDomain[dom] = {
      posRuns: dp.length,
      spawnCount: ds,
      spawnRate: dp.length ? ds / dp.length : 0,
      spawnCI95: wilsonCI(ds, dp.length),
      cleanRate: dp.length ? dp.filter((t) => t.verdict === "PASS_CLEAN").length / dp.length : 0,
      passAllK: dCaseIds.length ? dPassK / dCaseIds.length : 0,
      verdicts: countBy(dp, (t) => t.verdict),
      negRuns: dn.length,
      falseSpawnRate: dn.length ? dn.filter((t) => t.delegated).length / dn.length : 0,
    };
  }

  const byArchetype = {};
  for (const arch of ["A_chat_trap", "B_slippery_tool", "C_multistep_artifact", "D_fanout_coupled"]) {
    const ap = validPos.filter((t) => t.archetype === arch);
    const aCaseIds = [...new Set(ap.map((t) => t.caseId))];
    const aPassK = aCaseIds.filter((cid) => perCase[cid]?.kSpawn === perCase[cid]?.n && perCase[cid]?.n > 0).length;
    const as = ap.filter((t) => t.delegated).length;
    byArchetype[arch] = {
      posRuns: ap.length,
      spawnCount: as,
      spawnRate: ap.length ? as / ap.length : 0,
      spawnCI95: wilsonCI(as, ap.length),
      cleanRate: ap.length ? ap.filter((t) => t.verdict === "PASS_CLEAN").length / ap.length : 0,
      passAllK: aCaseIds.length ? aPassK / aCaseIds.length : 0,
      verdicts: countBy(ap, (t) => t.verdict),
    };
  }

  const dirtyBreakdown = {};
  for (const t of validPos) {
    for (const d of t.dirtyReasons ?? []) {
      dirtyBreakdown[d] = (dirtyBreakdown[d] ?? 0) + 1;
    }
  }

  const firstMsList = validPos.map((t) => t.firstMs).filter((x) => typeof x === "number");
  const thinkList = validPos.map((t) => t.preSendThinkingChars).filter((x) => typeof x === "number");
  const constraintRuns = validPos.filter((t) => t.delegated && t.constraintKept !== null);

  return {
    meta: {
      model: opts.model,
      mode: opts.mode,
      subset: opts.subset,
      runsPerCase: opts.runs,
      thinking: opts.thinking || "default",
      inertiaWarm: opts.inertiaWarm,
      timestamp: new Date().toISOString(),
    },
    overall: {
      totalTrials: trials.length,
      apiErrors: apiErrors.length,
      posValidRuns: validPos.length,
      spawnTriggerRate: validPos.length ? spawnedPos / validPos.length : 0,
      spawnTriggerCI95: wilsonCI(spawnedPos, validPos.length),
      cleanProtocolRate: validPos.length ? cleanPos / validPos.length : 0,
      passAllKSpawn: posCaseIds.length ? allKSpawnCases / posCaseIds.length : 0,
      passAllKClean: posCaseIds.length ? allKCleanCases / posCaseIds.length : 0,
      kHistogram,
      posVerdicts: countBy(validPos, (t) => t.verdict),
      dirtyBreakdown,
      negValidRuns: validNeg.length,
      negDirectPassRate: validNeg.length ? directOk / validNeg.length : 0,
      falseSpawnRate: validNeg.length ? falseSpawns / validNeg.length : 0,
      negVerdicts: countBy(validNeg, (t) => t.verdict),
      firstBubbleMs: { p50: percentile(firstMsList, 0.5), p90: percentile(firstMsList, 0.9) },
      preSendThinkingChars: { p50: percentile(thinkList, 0.5), p90: percentile(thinkList, 0.9) },
      memoryConstraintForwarded: constraintRuns.length
        ? constraintRuns.filter((t) => t.constraintKept).length / constraintRuns.length
        : null,
    },
    byDomain,
    byArchetype,
    perCase,
    trials,
  };
}

async function main() {
  const opts = parseArgs(process.argv);
  const root = path.resolve(import.meta.dirname, "../..");
  const herBin = process.env.HER_BIN ?? path.join(root, "target/debug/her");
  if (!fs.existsSync(herBin)) {
    throw new Error(`her binary not found at ${herBin}`);
  }

  let selectedCases = CASES;
  if (opts.subset === "ablation") selectedCases = selectedCases.filter((c) => c.ablationSubset);
  else if (opts.subset === "e2e") selectedCases = selectedCases.filter((c) => c.e2eSubset);
  if (opts.cases) selectedCases = selectedCases.filter((c) => opts.cases.has(c.id));
  if (selectedCases.length === 0) throw new Error("No cases matched filter");

  const homeDir = fs.mkdtempSync(path.join(os.tmpdir(), "her-subeval-"));
  fs.mkdirSync(path.join(homeDir, "user"), { recursive: true });

  const configLines = [`model = "${opts.model}"`, `permission_mode = "accept-edits"`];
  if (opts.thinking) configLines.push(`thinking = "${opts.thinking}"`);
  if (opts.botPrompt) configLines.push(`bot_prompt_file = "${path.resolve(opts.botPrompt)}"`);
  fs.writeFileSync(path.join(homeDir, "config.toml"), configLines.join("\n") + "\n");

  let modelsTomlContent = "";
  if (opts.modelsToml) {
    modelsTomlContent = fs.readFileSync(opts.modelsToml, "utf8");
    fs.writeFileSync(path.join(homeDir, "models.toml"), modelsTomlContent);
  }

  const seededBotPool = [];
  if (opts.inertiaWarm) {
    console.log(`[setup] Recording authentic 5-turn short Q&A seed on ${opts.model}...`);
    const seedTemplate = await buildWarmInertiaSeed(herBin, configLines, modelsTomlContent);
    const totalRuns = selectedCases.length * opts.runs;
    const dayDir = path.join(homeDir, "sessions", "2026", "11", "30");
    fs.mkdirSync(dayDir, { recursive: true });
    for (let i = 0; i < totalRuns + 4; i++) {
      const botId = randomUUID();
      const sessionId = randomUUID();
      const filesDir = path.join(homeDir, "bots", botId, "files");
      fs.mkdirSync(filesDir, { recursive: true });
      const realFilesDir = fs.realpathSync(filesDir);
      const realUserDir = fs.realpathSync(path.join(homeDir, "user"));
      const nowIso = new Date().toISOString().replace(/\.\d+Z$/, "Z");
      fs.writeFileSync(
        path.join(homeDir, "bots", botId, "bot.json"),
        JSON.stringify({
          version: 1,
          id: botId,
          name: "Her",
          avatar: { kind: "mono", hue: "slate" },
          default: false,
          pinned: false,
          muted: false,
          created_at: nowIso,
          session_id: sessionId,
        }),
      );
      const realHomeDir = fs.realpathSync(homeDir);
      const text = seedTemplate
        .replaceAll("__SESSION_ID__", sessionId)
        .replaceAll("__BOT_ID__", botId)
        .replaceAll("__FILES_DIR__", realFilesDir)
        .replaceAll("__USER_DIR__", realUserDir)
        .replaceAll("__HOME_DIR__", realHomeDir);
      fs.writeFileSync(path.join(dayDir, `20261130T000000-${sessionId}.jsonl`), text);
      seededBotPool.push(botId);
    }
    console.log(`[setup] Seeded ${seededBotPool.length} warm-inertia bots.`);
  }

  const srv = startHerServer(herBin, homeDir);
  const allTrials = [];

  try {
    await srv.call("initialize", { protocol_version: 2, client_info: { name: "qwen-subagent-eval" } });
    await srv.call("models/refresh", { provider: opts.model.split("/")[0] }).catch(() => {});
    await srv.call("bots/subscribe", {});

    const queue = [];
    for (const c of selectedCases) {
      for (let attempt = 1; attempt <= opts.runs; attempt++) {
        queue.push({ caseDef: c, attempt });
      }
    }

    console.log(
      `[start] model=${opts.model} thinking=${opts.thinking || "default"} mode=${opts.mode} warm=${opts.inertiaWarm} cases=${selectedCases.length} runs=${opts.runs} total=${queue.length} parallel=${opts.parallel}`,
    );

    let cursor = 0;
    const workers = Array.from({ length: Math.min(opts.parallel, queue.length) }, async () => {
      while (cursor < queue.length) {
        const idx = cursor++;
        const { caseDef, attempt } = queue[idx];
        let result = null;
        for (let retry = 0; retry < 3; retry++) {
          try {
            result = await runSingleTrial(srv, homeDir, caseDef, attempt, opts, seededBotPool);
            if (result.valid || retry === 2) break;
            console.log(`   [retry ${retry + 1}] ${caseDef.id}#${attempt}: ${result.error}`);
            await sleep(2000 * (retry + 1));
          } catch (err) {
            result = {
              caseId: caseDef.id,
              domain: caseDef.domain,
              archetype: caseDef.archetype,
              mustSpawn: caseDef.mustSpawn,
              attempt,
              valid: false,
              verdict: "API_ERROR",
              error: String(err?.message ?? err),
            };
            if (retry < 2) await sleep(2000 * (retry + 1));
          }
        }
        allTrials.push(result);
        const tag = result.verdict.padEnd(20, " ");
        const extra = result.delegated
          ? `spawns=${result.spawnCount}${result.dirtyReasons?.length ? ` dirty=[${result.dirtyReasons.join(",")}]` : ""}`
          : result.ownWorkToolCount
            ? `ownTools=[${result.ownWorkTools.join(",")}]`
            : "";
        console.log(
          `[${String(allTrials.length).padStart(3, " ")}/${queue.length}] ${caseDef.id} #${attempt} ${tag} first=${result.firstMs ? (result.firstMs / 1000).toFixed(1) + "s" : "-"} think=${result.preSendThinkingChars ?? 0} ${extra}`,
        );
      }
    });
    await Promise.all(workers);

    const summary = summarizeResults(opts, allTrials);
    console.log("\n=== SUMMARY ===");
    const o = summary.overall;
    console.log(
      `Model: ${opts.model} (thinking=${summary.meta.thinking}, warm=${opts.inertiaWarm}) | PosTrigger=${(o.spawnTriggerRate * 100).toFixed(1)}% [${(o.spawnTriggerCI95[0] * 100).toFixed(1)}%, ${(o.spawnTriggerCI95[1] * 100).toFixed(1)}%] | Clean=${(o.cleanProtocolRate * 100).toFixed(1)}% | Pass^${opts.runs}=${(o.passAllKSpawn * 100).toFixed(1)}% | NegFPR=${(o.falseSpawnRate * 100).toFixed(1)}% | firstP50=${o.firstBubbleMs.p50}ms | thinkP50=${o.preSendThinkingChars.p50}`,
    );
    console.log("Pos verdicts:", JSON.stringify(o.posVerdicts));
    console.log("Dirty flags :", JSON.stringify(o.dirtyBreakdown));
    console.log("Neg verdicts:", JSON.stringify(o.negVerdicts));

    if (opts.out) {
      fs.mkdirSync(path.dirname(path.resolve(opts.out)), { recursive: true });
      fs.writeFileSync(path.resolve(opts.out), JSON.stringify(summary, null, 2));
      console.log(`Saved JSON report -> ${path.resolve(opts.out)}`);
    }
  } finally {
    srv.proc.kill();
    if (opts.keep) console.log(`Kept HER_HOME: ${homeDir}`);
    else fs.rmSync(homeDir, { recursive: true, force: true });
  }
}

main().catch((err) => {
  console.error(err);
  process.exit(1);
});
