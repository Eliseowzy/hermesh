import { execFileSync } from "node:child_process";
import { createHash, randomUUID } from "node:crypto";
import { existsSync, mkdirSync, readFileSync, writeFileSync, renameSync, readdirSync, copyFileSync, constants } from "node:fs";
import { join, dirname, resolve } from "node:path";
import { fileURLToPath } from "node:url";
import { parseArgs } from "node:util";
import { setTimeout as sleep } from "node:timers/promises";

import { prompts, schedule, topics } from "./topics.mjs";

const { values } = parseArgs({ options: {
  out: { type: "string", default: "bench-results/browser-glm53" },
  mode: { type: "string", default: "all" },
  jobs: { type: "string", default: "2" },
  topic: { type: "string" },
  smoke: { type: "boolean" },
} });
const out = resolve(values.out);
const here = dirname(fileURLToPath(import.meta.url));
const concurrency = Number(values.jobs);
if (!["all","live","fixed"].includes(values.mode) || !Number.isInteger(concurrency) || concurrency < 1 ||
    (values.topic && !topics.some(t => t.id === values.topic))) throw Error("检查 --mode、--topic 和 --jobs");
const privateDir = join(out, "private");
const blindDir = join(out, "blind");
process.umask(0o077);
for (const dir of [privateDir, blindDir]) mkdirSync(dir, { recursive: true });
const json = file => JSON.parse(readFileSync(file, "utf8"));
function save(file, data) {
  writeFileSync(file + ".tmp", JSON.stringify(data, null, 2) + "\n");
  renameSync(file + ".tmp", file);
}
const sha = path => createHash("sha256").update(readFileSync(path)).digest("hex");
const command = (cmd, args, cwd) => execFileSync(cmd, args, { cwd, encoding: "utf8", maxBuffer: 64 << 20 });
function version(binary, repo, paths) {
  const git = (...args) => command("git", args, repo);
  const files = git("ls-files", "-z", "--others", "--exclude-standard", "--", ...paths).split("\0").filter(Boolean);
  const diff = git("diff", "--binary", "HEAD", "--", ...paths);
  return { head: git("rev-parse", "HEAD").trim(), trackedDiff: createHash("sha256").update(diff).digest("hex"),
    untracked: Object.fromEntries(files.map(f => [f, sha(join(repo, f))])), binary: sha(binary) };
}
const manifestFile = join(privateDir, "manifest.json");
const previous = existsSync(manifestFile) && json(manifestFile);
// A concurrent build may replace target/debug in the middle of a long suite.
const bin = join(privateDir, "bin");
mkdirSync(bin, { recursive: true });
for (const [variable, name, source] of [
  ["HER_BIN", "her", "../../../her/target/debug/her"],
  ["AGENT_BROWSER_BIN", "agent-browser", "../../../../agent-browser/cli/target/debug/agent-browser"],
]) {
  const dest = join(bin, name);
  if (!previous) copyFileSync(process.env[variable] || join(here, source), dest, constants.COPYFILE_FICLONE);
  process.env[variable] = dest;
}
const { ab, chrome, her, limits, model, session, serviceFailure } = await import("./session.mjs");
const setup = {
  model, thinking: "high", chrome: command(chrome, ["--version"]).trim(), limits,
  hermesh: previous ? { ...previous.setup.hermesh, binary: sha(her) } : version(her, join(here, "../../../"), ["her"]),
  agentBrowser: previous ? { ...previous.setup.agentBrowser, binary: sha(ab) } : version(ab, process.env.AGENT_BROWSER_REPO || join(here, "../../../../agent-browser"), ["cli"]),
  scripts: Object.fromEntries(["session.mjs","topics.mjs","run.mjs","fixtures.mjs"].map(p => [p, sha(join(here, p))])),
  search: "https://www.bing.com/", concurrency, smoke: !!values.smoke,
};
if (previous && JSON.stringify(previous.setup) !== JSON.stringify(setup)) throw Error("版本或实验配置有变，请使用新 --out");
const manifest = previous || { setup, created: new Date().toISOString(), jobs: schedule().map(j => ({ ...j, id: randomUUID() })) };
if (!previous) save(manifestFile, manifest);
const queue = manifest.jobs.filter(j => (!values.smoke || j.round === 1 && j.topic === (values.topic || "week") && j.mode === "fixed") &&
  (values.mode === "all" || j.mode === values.mode) && (!values.topic || j.topic === values.topic));
if (!queue.length) throw Error("没有符合条件的任务");
const { serve } = await import("./fixtures.mjs");
const fixed = queue.some(j => j.mode === "fixed") ? await serve(manifest.port) : null;
if (fixed && !manifest.port) {
  manifest.port = fixed.port;
  save(manifestFile, manifest);
}
const blind = s => s.replace(/mcp__research__agent_browser_\w+|\bbrowser_\w+|\b(hermesh|agent[-_ ]browser|mcp)\b/gi, "浏览器");
async function run(job) {
  const dir = join(privateDir, job.id);
  mkdirSync(dir, { recursive: true });
  const resultFile = join(dir, "result.json");
  const topic = topics.find(t => t.id === job.topic);
  const local = job.mode === "fixed";
  const start = local ? fixed.url + "/" + job.topic + "/" : setup.search;
  const questions = prompts(topic, start, local);
  if (!existsSync(resultFile)) {
    const trace = "trace-" + Date.now() + ".jsonl";
    const began = new Date().toISOString();
    console.log(began, "开始", job.mode, job.topic, job.round, job.arm);
    const results = await session({ ...job, prompts: questions, trace: join(dir, trace) });
    const error = serviceFailure(results);
    if (error) {
      save(join(dir, "interrupted.json"), { trace, began, results, questions });
      throw Error("模型服务拒绝了请求，保留轨迹，稍后以同一命令续跑 " + JSON.stringify(error));
    }
    save(resultFile, { trace, began, results, questions });
    console.log(new Date().toISOString(), "完成", job.mode, job.topic, job.round, job.arm, results.map(r => [r.status, r.ms]));
  }
  const { results } = json(resultFile);
  save(join(blindDir, job.id + ".json"), { id: job.id, mode: job.mode, topic: topic.id, questions, answers: results.map(r => blind(r.text)) });
}
let stopped = false;
async function worker() {
  while (!stopped && queue.length) {
    try { await run(queue.shift()); } catch (e) { stopped = true; console.error(e); process.exitCode = 1; }
  }
}
try {
  const pool = [];
  for (let i = 0; i < concurrency && queue.length && !stopped; i++) {
    pool.push(worker());
    if (i + 1 < concurrency) await sleep(500);
  }
  await Promise.all(pool);
} finally {
  fixed?.close();
}
console.log("已归档", readdirSync(blindDir).length, "份", out);
