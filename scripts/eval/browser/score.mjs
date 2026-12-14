import { weights } from "./topics.mjs";

export const sum = xs => xs.reduce((a, b) => a + b, 0);
export const mean = xs => xs.length ? sum(xs) / xs.length : null;
export function median(xs) {
  const sorted = [...xs].sort((a, b) => a - b);
  const middle = Math.floor(xs.length / 2);
  return xs.length ? (sorted[middle] + sorted[Math.floor((xs.length - 1) / 2)]) / 2 : null;
}

export function links(answers) {
  const urls = new Set();
  // A closing Markdown delimiter can be immediately followed by prose.
  const text = answers.join("\n").replace(/[,;](?=https?:\/\/)/g, " ");
  for (const match of text.matchAll(/https?:\/\/(?:[^\s<>"'\x60，。；：！？、（）【】《》“”‘’\[\]|()]|\([^\s()]*\))+/gu)) {
    const s = match[0].replace(/[.,;!?*]+$/, "");
    try { urls.add(new URL(s).href); } catch { urls.add(s); }
  }
  return [...urls];
}

function issue(text) {
  if (/invalid arguments|unknown tool|unknown argument|invalid type|mcp error|call_tool needs|not valid json|expected (a |an )?(string|number|bool)/i.test(text)) return "工具参数或发现";
  if (/timeout|timed out|超时|deadline/i.test(text)) return "加载超时";
  if (/read request|ERR_|network|connection|fetch failed/i.test(text)) return "网页请求或解码";
  if (/permission|approv|denied|refused/i.test(text)) return "权限或确认";
  if (/element|ref=|selector|not visible|stale/i.test(text)) return "页面定位";
  return "其他工具异常";
}

export function metrics(events, results, arm) {
  const calls = new Map(), problems = [], pending = new Set(), urls = [];
  const usages = [];
  let msModel = 0, msTools = 0, msSearch = 0, approvals = 0, wrongTool = false, read = false;
  const prefix = arm === "hermesh" ? "browser_" : "mcp__research__agent_browser_";
  for (const e of events) {
    if (e.type === "message_completed" && e.message.role === "assistant") {
      msModel += e.message.duration_ms || 0;
      if (e.message.usage) usages.push(e.message.usage);
    }
    if (e.type === "approval_requested") approvals++;
    if (e.type === "tool_started") {
      const name = e.name === "call_tool" ? e.args?.name || e.name : e.name;
      const args = e.name === "call_tool" ? e.args?.arguments : e.args;
      if (typeof args?.url === "string") urls.push(args.url);
      calls.set(e.call_id, { name, seq: e.seq });
    }
    if (e.type !== "tool_completed") continue;
    const r = e.result, { name, seq } = calls.get(r.call_id) || { name: r.tool_name, seq: e.seq };
    const duration = r.duration_ms || 0;
    if (name === "tool_search") msSearch += duration;
    else msTools += duration;
    if (r.is_error) {
      const error = r.content?.[0]?.text || "";
      pending.add(name);
      problems.push({ seq, name, type: issue(error), ms: duration });
    } else {
      pending.delete(name);
      if (name !== "tool_search" && !name.startsWith(prefix)) wrongTool = true;
      if (name.startsWith(prefix) && /_(open|read|navigate|batch)$/.test(name)) read = true;
    }
  }
  const tokens = Object.fromEntries(["input", "output", "reasoning", "cache_read", "cache_write"].map(k => [k, sum(usages.map(u => u[k] || 0))]));
  const attempted = new Set(problems.map(p => p.name));
  const cost = usages.length && usages.every(u => u.cost?.total > 0 && u.cost.currency === usages[0].cost.currency)
    ? { currency: usages[0].cost.currency, total: sum(usages.map(u => u.cost.total)) } : null;
  return { ms: sum(results.map(r => r.ms)), msModel, msTools, msSearch, tokens, cost, approvals, calls: calls.size,
    errors: problems, failures: attempted.size, recovered: attempted.size - pending.size,
    repeatedUrls: urls.length - new Set(urls).size, read, wrongTool,
    finished: results.length === 2 && results.every(r => r.status === "done" && r.text.trim().length) };
}

// Fractions in the review are constrained to none / partial / complete.
// A missing report is an observed failure, never an ungraded success.
export function validate(review, urls) {
  const r = review;
  if (!Array.isArray(r.checks) || r.checks.length !== weights.length || !r.checks.every(x => [0, .5, 1].includes(x)) ||
      ![r.followup, r.critical, r.unsupported, r.rework, r.conflict].every(x => typeof x === "boolean") ||
      ![r.facts, r.correct, r.interventions].every(x => Number.isInteger(x) && x >= 0) || r.correct > r.facts ||
      !r.note?.trim() || !Array.isArray(r.citations) || r.citations.length !== urls.length ||
      !r.citations.every((c, i) => c.url === urls[i] && ["supports","contradicts","unknown"].includes(c.status) && c.reason?.trim())) {
    throw Error("盲评字段不完整或引用顺序不一致");
  }
  return r;
}

export function score(m, r) {
  const coverage = sum(weights.slice(0, 5).map((w, i) => w * r.checks[i])) / 80;
  const precision = r.facts ? r.correct / r.facts : 0;
  const supported = r.citations.filter(c => c.status === "supports").length;
  const validity = r.citations.length ? supported / r.citations.length : 0;
  const complete = Boolean(m.finished && m.read && !m.wrongTool && r.followup);
  const independent = complete && r.interventions === 0;
  const pass = independent && coverage >= .85 && !r.critical && !r.unsupported && !r.rework && supported > 0 && r.correct > 0;
  const depth = sum(weights.map((w, i) => w * r.checks[i]));
  const accuracy = 50 * precision + 35 * validity + 15 * Number(r.conflict);
  const autonomy = 70 * Number(independent) + 30 * (m.failures ? m.recovered / m.failures : Number(complete));
  return { pass, independent, coverage, precision, validity, supported, depth, accuracy, autonomy };
}

export function totals(rows) {
  const passed = rows.filter(x => x.s.pass);
  const avg = fn => mean(rows.map(fn));
  const total = fn => sum(rows.map(fn));
  const tokens = key => total(x => x.m.tokens[key]);
  const input = tokens("input") + tokens("cache_read") + tokens("cache_write");
  const currency = rows[0]?.m.cost?.currency;
  const usableCost = currency && rows.every(x => x.m.cost?.currency === currency);
  const spent = usableCost ? total(x => x.m.cost.total) : null;
  const failures = total(x => x.m.failures);
  return {
    n: rows.length, finished: rows.filter(x => x.m.finished).length, qualified: passed.length, rate: avg(x => +x.s.pass),
    coverage: avg(x => x.s.coverage), primary: avg(x => x.r.checks[0]), counter: avg(x => x.r.checks[4]),
    precision: avg(x => x.s.precision), validity: avg(x => x.s.validity), conflict: avg(x => +x.r.conflict),
    independent: avg(x => +x.s.independent), interventions: avg(x => x.r.interventions),
    approvals: total(x => x.m.approvals), recovery: failures ? total(x => x.m.recovered) / failures : null,
    medianMs: median(rows.map(x => x.m.ms)), medianPassMs: median(passed.map(x => x.m.ms)),
    modelMs: avg(x => x.m.msModel), toolMs: avg(x => x.m.msTools), discoveryMs: avg(x => x.m.msSearch),
    input, output: tokens("output"), cacheHit: input ? tokens("cache_read") / input : null,
    costPerPass: passed.length && spent !== null ? spent / passed.length : null, currency, spent,
    depth: avg(x => x.s.depth), accuracy: avg(x => x.s.accuracy), autonomy: avg(x => x.s.autonomy),
    efficiency: avg(x => x.s.efficiency), overall: avg(x => x.s.overall),
  };
}

// Efficiency compares qualified pairs only. Do not reward abandonment or a cheap failure.
export function compare(rows) {
  const keys = new Map();
  for (const x of rows) {
    const key = [x.job.mode, x.job.topic, x.job.round].join("/");
    if (!keys.has(key)) keys.set(key, []);
    keys.get(key).push(x);
  }
  for (const pair of keys.values()) {
    const qualified = pair.filter(x => x.s.pass);
    const priced = qualified.every(x => x.m.cost && x.m.cost.currency === qualified[0].m.cost.currency);
    for (const { m, s } of pair) {
      s.efficiency = 0;
      if (s.pass) {
        const speed = Math.min(...qualified.map(x => x.m.ms)) / m.ms;
        const economy = priced ? Math.min(...qualified.map(x => x.m.cost.total)) / m.cost.total : speed;
        s.efficiency = 100 * (speed + economy) / 2;
      }
      s.overall = .30 * s.depth + .35 * s.accuracy + .20 * s.autonomy + .15 * s.efficiency;
    }
  }
  return [...keys.values()].filter(pair => pair.length === 2).flat();
}
