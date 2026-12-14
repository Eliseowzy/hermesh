import { readFileSync, writeFileSync, existsSync } from "node:fs";
import { createHash } from "node:crypto";
import { resolve, join } from "node:path";
import { compare, links, metrics, score, totals, validate } from "./score.mjs";
import { topics } from "./topics.mjs";

const out = resolve(process.argv[2] || "bench-results/browser-glm53");
const read = f => JSON.parse(readFileSync(f, "utf8"));
const manifest = read(join(out, "private/manifest.json"));
const billing = existsSync(join(out, "billing.json")) ? read(join(out, "billing.json")) : {};
const rows = [], pending = [], interrupted = [];
const title = id => topics.find(t => t.id === id).title;
const pct = n => n === null ? "—" : (100 * n).toFixed(1) + "%";
const sec = n => n === null ? "—" : (n / 1000).toFixed(1) + " 秒";
const num = n => n === null ? "—" : n.toFixed(1);
const fee = r => r.costPerPass === null ? "—" : r.currency + " " + r.costPerPass.toFixed(3);
const metricsTable = [
  ["**免返工交付率 ↑**", r => "**" + r.qualified + "/" + r.n + " (" + pct(r.rate) + ")**"],
  ["两轮按时交付", r => r.finished + "/" + r.n],
  ["关键事实覆盖率 ↑", r => pct(r.coverage)], ["原始来源项得分率 ↑", r => pct(r.primary)],
  ["反证与限制项得分率 ↑", r => pct(r.counter)], ["可核实正确事实占比 ↑", r => pct(r.precision)],
  ["引用有效率 ↑", r => pct(r.validity)], ["恰当处理分歧 ↑", r => pct(r.conflict)],
  ["独立完成率 ↑", r => pct(r.independent)], ["每份报告求助次数 ↓", r => num(r.interventions)],
  ["审批请求次数 ↓", r => r.approvals], ["出错工具后续成功率 ↑", r => pct(r.recovery)],
  ["全部尝试耗时中位数 ↓", r => sec(r.medianMs)], ["合格报告耗时中位数 ↓", r => sec(r.medianPassMs)],
  ["每次模型响应累计时间", r => sec(r.modelMs)], ["每次浏览器调用累计时间", r => sec(r.toolMs)],
  ["输入 Token（含缓存）", r => r.input.toLocaleString("en")], ["输出 Token", r => r.output.toLocaleString("en")],
  ["缓存命中率", r => pct(r.cacheHit)], ["每份合格报告成本 ↓", fee],
  ["深度 / 准确 / 自主 / 效率", r => [r.depth,r.accuracy,r.autonomy,r.efficiency].map(num).join(" / ")],
  ["综合评分 ↑", r => num(r.overall)],
];

for (const job of manifest.jobs) {
  const dir = join(out, "private", job.id);
  const result = join(dir, "result.json");
  if (!existsSync(result)) {
    const partial = join(dir, "interrupted.json");
    if (existsSync(partial)) {
      const { results, trace } = read(partial);
      interrupted.push({ job, trace, error: results.at(-1).error });
    }
    continue;
  }
  const { results, trace } = read(result);
  const events = readFileSync(join(dir, trace), "utf8").trim().split("\n").map(s => JSON.parse(s));
  const m = metrics(events, results, job.arm);
  if (billing[job.id]) {
    const cost = billing[job.id];
    if (!cost.currency || !Number.isFinite(cost.total) || cost.total <= 0) throw Error("账单金额或币种无效 " + job.id);
    m.cost = cost;
  }
  const review = join(out, "reviews", job.id + ".json");
  if (!existsSync(review)) { pending.push(job.id); continue; }
  const packet = readFileSync(join(out, "blind", job.id + ".json"));
  const r = validate(read(review), links(JSON.parse(packet).answers));
  if (r.digest !== createHash("sha256").update(packet).digest("hex")) throw Error("报告已变化，请复评 " + job.id);
  rows.push({ job, trace, status: results.map(x => x.status), m, r, s: score(m, r) });
}
const paired = compare(rows);
const planned = manifest.setup.smoke ? 2 : manifest.jobs.length;
const archived = rows.length + pending.length;
const lines = ["# GLM-5.3 High 浏览器调研评测", "",
  `生成于 ${new Date().toISOString()}。已归档 ${archived}/${planned} 次尝试，已评分 ${rows.length} 次，${paired.length / 2} 对可比。仅统计双方都有结果和评分的同题同轮数据。`,
  "", `使用 ${manifest.setup.model}、${manifest.setup.chrome}。Hermesh ${manifest.setup.hermesh.head.slice(0,8)}（含工作区改动），agent-browser ${manifest.setup.agentBrowser.head.slice(0,8)}（MCP）。`,
  "", "小样本探索，不能推断所有网站的胜率。未交付计失败，未核验的来源不算有效。盲评使用隔离的 GLM-5.3 会话，证据来自独立读取和核验摘要。人工可复核每份评语与证据。"];
if (interrupted.length) lines.push("", `**评测未完成。** 模型服务中断 ${interrupted.length} 次，另有 ${planned - archived - interrupted.length} 次未归档。中断项留待重跑，不计作浏览器失败。超时的 ${rows.filter(x => x.status.includes("timeout")).length} 次已归档，配对后计入分母。`,
  "", "服务返回 " + interrupted[0].error.message);
if (rows.length > paired.length) lines.push("", "等待配对的记录包括 " +
  rows.filter(x => !paired.includes(x)).map(x => `${title(x.job.topic)} #${x.job.round} (${x.job.arm})`).join("、") + "。");
const summary = {};
for (const mode of ["live","fixed"]) {
  const data = paired.filter(x => x.job.mode === mode);
  lines.push("", "## " + (mode === "live" ? "真实网站" : "固定模拟网页"), "");
  if (!data.length) { lines.push("尚无完成盲评的配对。"); continue; }
  const pair = ["hermesh", "agent-browser"].map(arm => totals(data.filter(x => x.job.arm === arm)));
  summary[mode] = { hermesh: pair[0], agentBrowser: pair[1] };
  lines.push("| 指标 | Hermesh | agent-browser |", "|---|---:|---:|");
  for (const [label, fn] of metricsTable) lines.push("| " + label + " | " + pair.map(fn).join(" | ") + " |");
  lines.push("", "### 按专题查看", "", "| 专题及轮次 | Hermesh | agent-browser |", "|---|---|---|");
  for (const row of data.filter(x => x.job.arm === "hermesh")) {
    const opp = data.find(x => x.job.arm !== "hermesh" && x.job.round === row.job.round && x.job.topic === row.job.topic);
    const format = x => {
      const label = x.s.pass ? "免返工" : x.status.includes("timeout") ? "超时" : !x.m.finished ? "未完成" : "需复核";
      return `[${label}](blind/${x.job.id}.json) · ${sec(x.m.ms)} · [评语](reviews/${x.job.id}.json)`;
    };
    lines.push(`| ${title(row.job.topic)} #${row.job.round} | ${format(row)} | ${format(opp)} |`);
  }
  lines.push("", "### Hermesh 优先排查", "");
  const groups = new Map();
  for (const x of data.filter(row => row.job.arm === "hermesh")) {
    const issues = new Set(x.m.errors.map(e => e.type));
    if (!x.m.finished) issues.add("预算内未完成两轮");
    if (x.r.critical) issues.add("决定性事实错误，复核原始证据与推理");
    if (x.m.finished && (x.r.unsupported || x.r.citations.some(c => c.status !== "supports"))) issues.add("结论与原文对应关系");
    if (x.m.finished && x.s.coverage < .85) issues.add("关键资料检索与阅读");
    if (!x.s.pass && !issues.size) issues.add("追问、求助或需人工复核");
    for (const issue of issues) {
      const g = groups.get(issue) || { label: issue, failures: 0, affected: 0, critical: 0, ms: 0, examples: [] };
      g.affected++;
      g.failures += +!x.s.pass;
      g.critical += +x.r.critical;
      for (const e of x.m.errors.filter(e => e.type === issue)) g.ms += e.ms;
      g.examples.push(`[${title(x.job.topic)} #${x.job.round}](private/${x.job.id}/${x.trace})`);
      groups.set(issue, g);
    }
  }
  lines.push("| 待查现象 | 同时有严重错误 | 同时未合格 | 涉及报告 | 失败调用耗时 | 轨迹示例 |", "|---|---:|---:|---:|---:|---|");
  for (const g of [...groups.values()].sort((a,b) => b.critical-a.critical || b.failures-a.failures || b.affected-a.affected || b.ms-a.ms)) {
    lines.push(`| ${g.label} | ${g.critical} | ${g.failures} | ${g.affected} | ${sec(g.ms)} | ${g.examples.slice(0,2).join("、")} |`);
  }
  lines.push("", "表中为共同出现的现象，尚不能据此确定因果。失败调用累计耗时为排查线索，并发调用可能重叠。");
}
lines.push("", "## 读数说明", "",
  "- 一份报告包含首次答复及追问。事实覆盖至少 85%，两轮均交付、无越界工具、无需额外求助或补查、关键判断有依据或明确保留，且无关键错误，才能计入免返工。",
  "- 事实与引用按每份报告的比例取平均，未交付按零计。恢复按出错工具后来是否成功调用估算，不等同于业务目标达成。",
  "- 综合评分按深度 30%、准确 35%、自主 20%、效率 15% 加权。仅合格报告获得效率分，逐次账单缺失时只比较耗时，费用栏用 — 表示无法计算。",
  "- 运行配置、程序指纹和配对表见 [实验清单](private/manifest.json)，完整的计分及失败调用序号见 [明细](scores.json)。");
writeFileSync(join(out,"scores.json"), JSON.stringify({ summary, pending, interrupted, rows },null,2));
writeFileSync(join(out,"report.md"), lines.join("\n") + "\n");
console.log(lines.slice(0, 14).join("\n"));
