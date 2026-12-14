import { test } from "node:test";
import assert from "node:assert/strict";
import { createRequire } from "node:module";
import { topics, weights, schedule, prompts } from "./topics.mjs";
import { sources, serve } from "./fixtures.mjs";
import { checkSession, model, chrome, limits, serviceFailure } from "./session.mjs";
import { allowed, fixedEvidence } from "./evidence.mjs";
import { links, metrics, validate, score, compare, totals } from "./score.mjs";

test("the 48 attempts are balanced pairs with one blind follow-up", () => {
  const jobs = schedule();
  assert.equal(jobs.length, 48);
  assert.equal(jobs.filter(j => j.mode === "live").length, 36);
  assert.equal(new Set(jobs.map(j => JSON.stringify(j))).size, 48);
  assert.deepEqual(limits, [900000, 300000]);
  for (const t of topics) {
    const group = jobs.filter(j => j.topic === t.id);
    assert.equal(group.length, 8);
    assert.equal(group[0].arm, group[3].arm);
    assert.equal(group[0].mode, "live");
    assert.notEqual(group[0].arm, group[1].arm);
    assert.equal(t.checks.length, weights.length);
    const messages = prompts(t, "https://www.bing.com/", false);
    assert.equal(messages.length, 2);
    for (const check of t.checks) assert(!messages.join("").includes(check));
  }
});

test("reject fallback reasoning, extra search tools or a missing batch tool", () => {
  const s = { model, thinking: "high" };
  const names = ["browser_navigate","browser_batch"];
  checkSession(s, names, "hermesh");
  checkSession(s, ["mcp__research__agent_browser_open","mcp__research__agent_browser_batch"], "agent-browser");
  assert.throws(() => checkSession({ ...s, thinking: "default" }, names, "hermesh"));
  assert.throws(() => checkSession(s, [...names, "web_search"], "hermesh"));
  assert.throws(() => checkSession(s, ["browser_navigate"], "hermesh"));
  assert.throws(() => checkSession(s, names, "agent-browser"));
});

test("a quota failure in either phase leaves the whole pair member resumable", () => {
  const failure = { status:"task_failed", error:{ kind:"quota_exceeded",status:429 } };
  assert.equal(serviceFailure([failure]), failure.error);
  assert.equal(serviceFailure([{status:"done"}, failure]), failure.error);
  assert.equal(serviceFailure([{status:"timeout"}]), undefined);
});

test("extract links once and never fetch model supplied private, non-HTTPS or unrelated hosts", () => {
  assert.deepEqual(links(["[A](https://x.org/p)。见 https://x.org/p，和 http://y.cn/。"]), ["https://x.org/p","http://y.cn/"]);
  assert.deepEqual(links(["[官方文档](https://x.org/p)给出列表，[原文](https://x.org/a_(b))说明原因。"]),
    ["https://x.org/p", "https://x.org/a_(b)"]);
  assert.deepEqual(links(["(https://x.org/p;https://x.org/q)"]), ["https://x.org/p", "https://x.org/q"]);
  assert(allowed("https://support.atlassian.com/p"));
  for (const s of ["http://127.0.0.1:8080","https://localhost","https://github.com@example.org","https://notgithub.com",
    "https://iea.org.example.org/","file:///tmp/page","http://github.com","https://github.com:4434"]) assert(!allowed(s));
});

const valid = {
  checks: [1,1,1,1,1,1,1], facts: 6, correct: 6, citations: [{url:"https://example.com/",status:"supports",reason:"原始统计"}],
  interventions: 0, followup: true, critical: false, unsupported: false, rework: false, conflict: true, note: "核对了来源",
};
const run = { ms: 120, finished: true, read: true, wrongTool: false, failures: 0, recovered: 0, cost: { total: 2, currency: "CNY" },
  msModel: 90, msTools: 30, msSearch: 0, approvals: 0, tokens: { input: 2, output: 3, cache_read: 8, cache_write: 0 } };
test("qualification gates are independent of the composite score", () => {
  validate(valid, ["https://example.com/"]);
  assert.throws(() => validate({ ...valid, checks: [1,1,1] }, ["https://example.com/"]));
  assert.throws(() => validate(valid, ["https://wrong.com/"]));
  assert(score(run,valid).pass);
  assert(score(run,{ ...valid, checks: [0.5,1,1,1,1,1,1] }).pass);
  for (const edit of [{ critical:true },{ rework:true },{ unsupported:true },{ interventions:1 },{ followup:false },
    { checks:[1,0,1,1,1,1,1] },{ citations:[] }]) assert(!score(run,{...valid,...edit}).pass);
  for (const edit of [{finished:false},{wrongTool:true},{read:false}]) assert(!score({...run,...edit},valid).pass);
});

test("all attempts count toward cost, unmatched records stay out and missing bills stay unknown", () => {
  const row = (arm, round, r, m = run) => ({ job: { arm, mode:"live", topic:"ev", round }, m, r, s:score(m,r) });
  const pair = [row("hermesh",1,valid),row("agent-browser",1,valid),row("hermesh",2,{ ...valid, critical:true }),
    row("agent-browser",2,valid),row("hermesh",3,valid)];
  const complete = compare(pair);
  assert.equal(complete.length,4);
  assert.equal(complete[0].s.overall,100);
  assert.equal(complete[2].s.efficiency,0);
  const t = totals(complete.filter(x => x.job.arm === "hermesh"));
  assert.equal(t.costPerPass,4);
  assert.equal(t.rate,.5);
  assert.equal(t.cacheHit,.8);
  assert.equal(totals([complete[2]]).costPerPass,null);
  assert.equal(totals([{ ...complete[0], m:{ ...run, cost:null } }]).costPerPass,null);
});

test("real event shapes count nested and direct browser calls but never count turn usage twice", () => {
  const events = [
    {type:"message_completed",message:{role:"assistant",duration_ms:60,usage:{input:14,output:4,cache_read:8,cost:{total:0}}}},
    {type:"turn_completed",usage:{input:14}},
    {type:"tool_started",call_id:"a",name:"call_tool",args:{name:"browser_navigate"}},
    {type:"tool_completed",result:{call_id:"a",is_error:true,duration_ms:50,content:[{text:"invalid arguments"}]}},
    {type:"tool_started",call_id:"b",name:"browser_navigate"},
    {type:"tool_completed",result:{call_id:"b",is_error:false,duration_ms:3}},
  ];
  const m = metrics(events,[{status:"timeout",ms:900000}], "hermesh");
  assert.equal(m.recovered,1);
  assert.equal(m.msTools,53);
  assert.equal(m.tokens.input,14);
  assert.equal(m.cost,null);
  assert.equal(m.finished,false);
  assert.equal(metrics(events,[], "agent-browser").wrongTool,true);
});

test("real Chrome can reveal delayed rows, navigate the second page and expand the long appendix", async () => {
  const { chromium } = createRequire(new URL("../../../apps/desktop/package.json", import.meta.url))("@playwright/test");
  const site = await serve();
  const browser = await chromium.launch({ executablePath: chrome, headless: true });
  try {
    const page = await browser.newPage();
    for (const t of topics) {
      const start = site.url + "/" + t.id + "/";
      const docs = fixedEvidence({ questions: [start], topic:t.id });
      await page.goto(start);
      await page.getByText("知道了").click();
      await page.getByText(sources[t.id][1][0]).click();
      assert.equal(page.url(),docs[1].url);
      assert.equal(await page.locator("td").innerText(),"明细尚未加载");
      await page.getByText("加载数据表").click();
      await page.getByText(sources[t.id][1][2]).waitFor({ timeout:5000 });
      await page.getByText("返回资料入口").click();
      await page.getByText("知道了").click();
      await page.getByText("下一页").click();
      await page.getByText(sources[t.id][2][0]).click();
      assert.equal(page.url(),docs[2].url);
      const note = page.getByText(sources[t.id][2][2]);
      assert.equal(await note.isVisible(),false);
      await page.getByText("文末说明和补充数据").click();
      assert(await note.isVisible());
    }
  } finally { await browser.close(); site.close(); }
});
