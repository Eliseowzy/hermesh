import { _electron as electron, expect, test, type CDPSession, type ElectronApplication, type Page } from "@playwright/test";
import fs from "node:fs";
import os from "node:os";
import path from "node:path";
import { pieces, reply, startStreamDaemon, type Script, type StreamDaemon, type Timeline } from "./streamDaemon";

// A new session from Send to the end of its first reply, against a scripted daemon (streamDaemon.ts): how soon the
// page answers, how far what is drawn runs behind what was sent, how evenly frames come, and what it costs.
//
//   pnpm exec playwright test -c perf/stream.config.ts
//   STREAM_ONLY=typical,fast  STREAM_LABEL=base  HERMESH_DESKTOP_OUT=<build>

const out = process.env.HERMESH_DESKTOP_OUT || path.join(import.meta.dirname, "..", "out");
const label = process.env.STREAM_LABEL ?? "run";
const only = (process.env.STREAM_ONLY ?? "").split(",").filter(Boolean);
const flags = ["--disable-backgrounding-occluded-windows", "--disable-renderer-backgrounding"];
const sleep = (ms: number) => new Promise((r) => setTimeout(r, ms));

type Ctx = { app: ElectronApplication; page: Page; cdp: CDPSession };

/** Prose only (no Markdown syntax): every character sent is a character drawn, so the page's text length is exact. */
function prose(chars: number): string {
  const s = [
    "先看调用链，会话页在收到首个事件前会先读一次快照，然后才开始订阅增量，这里的两次往返决定了首字时间。",
    "The reducer copies the item list on every delta, so the cost of one delta grows with the number of items on the page, not with the size of the delta itself.",
    "渲染侧只重解析仍在书写的那个块，已经定稿的块保持不变，所以长回复的开销主要来自最后一个块的长度。",
    "Coalescing deltas that arrive within one frame keeps the visible cadence the same while cutting state updates by an order of magnitude.",
  ];
  let text = "";
  for (let i = 0; text.length < chars; i++) text += s[i % s.length] + ((i + 1) % 3 === 0 ? "\n\n" : " ");
  return text.slice(0, chars).trimEnd();
}

type Scenario = { name: string; text: string; exact: boolean; size: number; everyMs: number; startMs: number; firstTokenMs: number; toolsFirst?: number; rttMs?: number };
// A delta is about one token: ~4 characters. slow ≈ 15 tokens/s, typical ≈ 50, fast ≈ 150.
const scenarios: Scenario[] = [
  { name: "slow", text: prose(700), exact: true, size: 3, everyMs: 66, startMs: 120, firstTokenMs: 800 },
  { name: "typical", text: prose(3000), exact: true, size: 4, everyMs: 20, startMs: 120, firstTokenMs: 800 },
  { name: "fast", text: prose(6000), exact: true, size: 4, everyMs: 7, startMs: 120, firstTokenMs: 800 },
  { name: "rich", text: reply(6000).text, exact: false, size: 4, everyMs: 20, startMs: 120, firstTokenMs: 800 },
  { name: "long", text: reply(30000).text, exact: false, size: 4, everyMs: 7, startMs: 120, firstTokenMs: 800 },
  { name: "instant", text: prose(1200), exact: true, size: 4, everyMs: 20, startMs: 5, firstTokenMs: 0 },
  // StartSession answering in 450 ms (a far machine), the agent's first text 100 ms after.
  { name: "start450", text: prose(1200), exact: true, size: 4, everyMs: 20, startMs: 450, firstTokenMs: 100 },
];
// A far machine (a round trip of 300 ms): StartSession answers one round trip and its own 20 ms on.
scenarios.push({ name: "far300", text: prose(1200), exact: true, size: 4, everyMs: 20, startMs: 320, firstTokenMs: 100, rttMs: 300 });
scenarios.push({ name: "far300slowAgent", text: prose(1200), exact: true, size: 4, everyMs: 20, startMs: 320, firstTokenMs: 1500, rttMs: 300 });
// What a long reply's cost grows with, by what it is made of. Only when named in STREAM_ONLY.
const byContent: Scenario[] = [
  { name: "longProse", text: prose(30000), exact: true, size: 4, everyMs: 7, startMs: 120, firstTokenMs: 800 },
  { name: "longNoTable", text: reply(30000, { tables: false }).text, exact: false, size: 4, everyMs: 7, startMs: 120, firstTokenMs: 800 },
  { name: "longNoCode", text: reply(30000, { code: false }).text, exact: false, size: 4, everyMs: 7, startMs: 120, firstTokenMs: 800 },
  { name: "longLists", text: reply(30000, { tables: false, code: false }).text, exact: false, size: 4, everyMs: 7, startMs: 120, firstTokenMs: 800 },
];
scenarios.push(...byContent.filter((sc) => only.includes(sc.name)));
// Scenarios run a second time with a requestAnimationFrame loop in the page, for frame pacing alone: the loop makes
// the page produce every frame, so what the page costs is measured without it.
const framed = new Set(["typical", "fast", "long"]);

async function launch(socket: string, profile: string): Promise<Ctx> {
  const app = await electron.launch({ args: [...flags, path.join(out, "main", "index.js")], env: { ...process.env, HERMESH_SOCKET: socket, HERMESH_USER_DATA: profile } });
  const page = await app.firstWindow();
  const cdp = await page.context().newCDPSession(page);
  await cdp.send("Performance.enable", { timeDomain: "timeTicks" });
  return { app, page, cdp };
}

async function procCpu(c: Ctx) {
  return c.app.evaluate(({ app }) => app.getAppMetrics().map((m) => ({ pid: m.pid, type: m.type, cpu: m.cpu.cumulativeCPUUsage ?? 0 })));
}
async function perf(c: Ctx): Promise<Record<string, number>> {
  const { metrics } = (await c.cdp.send("Performance.getMetrics")) as { metrics: { name: string; value: number }[] };
  return Object.fromEntries(metrics.map((m) => [m.name, m.value]));
}
async function heap(c: Ctx) {
  await c.cdp.send("HeapProfiler.collectGarbage");
  await sleep(300);
  await c.cdp.send("HeapProfiler.collectGarbage");
  const h = (await c.cdp.send("Runtime.getHeapUsage")) as { usedSize: number };
  const dom = (await c.cdp.send("Memory.getDOMCounters")) as { nodes: number };
  return { heapMB: h.usedSize / 2 ** 20, nodes: dom.nodes };
}

/**
 * What the page records: when Send was pressed, when each thing first was in the page, and how much reply text is
 * drawn, noted as the page changes (a MutationObserver: nothing runs while nothing changes). With frames, a
 * requestAnimationFrame loop notes every frame's time too.
 */
async function instrument(page: Page, exact: boolean, frames: boolean) {
  await page.evaluate(({ exact, frames }) => {
    type S = { t0: number; ack: number; page: number; first: number; frames: number[]; text: [number, number][]; loaf: number[]; stop: boolean };
    const s: S = { t0: 0, ack: 0, page: 0, first: 0, frames: [], text: [], loaf: [], stop: false };
    (window as unknown as { __s: S }).__s = s;
    const wall = (t: number) => performance.timeOrigin + t;
    document.addEventListener("keydown", (e) => { if (e.key === "Enter" && !s.t0) s.t0 = wall(e.timeStamp); }, { capture: true });
    const lo = new PerformanceObserver((l) => l.getEntries().forEach((e) => s.loaf.push(e.duration)));
    lo.observe({ type: "long-animation-frame" });
    const count = (str: string) => {
      let n = 0;
      for (let i = 0; i < str.length; i++) {
        const c = str.charCodeAt(i);
        if (c > 32 && c !== 160) n++;
      }
      return n;
    };
    let last = -1;
    const mo = new MutationObserver(() => {
      if (s.stop) {
        mo.disconnect();
        lo.disconnect();
        return;
      }
      if (!s.t0) return;
      const now = wall(performance.now());
      const starting = document.querySelector("[data-testid='session-starting']");
      if (!s.ack && starting) s.ack = now;
      if (!s.page && s.ack && !starting && document.querySelector("[data-testid='thread-page']")) s.page = now;
      const md = document.querySelector(".tr .am .md");
      if (!md) return;
      const text = md.textContent ?? "";
      let n: number;
      if (exact) n = count(text);
      else {
        // The highest sentence mark (§n) drawn.
        const at = text.lastIndexOf("§");
        const m = at >= 0 ? /^§(\d+) /.exec(text.slice(at, at + 12)) : null;
        const prev = m ? null : /§(\d+) [^§]*§[^§]*$/.exec(text.slice(-400));
        n = m ? Number(m[1]) + 1 : prev ? Number(prev[1]) + 1 : Math.max(last, text.trim() ? 0 : -1);
      }
      if (n !== last) {
        last = n;
        s.text.push([now, n]);
        if (!s.first && text.trim() !== "") s.first = now;
      }
    });
    mo.observe(document.body, { subtree: true, childList: true, characterData: true });
    if (frames) {
      const step = (t: number) => {
        if (s.stop) return;
        if (s.t0) s.frames.push(wall(t));
        requestAnimationFrame(step);
      };
      requestAnimationFrame(step);
    }
  }, { exact, frames });
}

const pct = (xs: number[], p: number) => (xs.length ? [...xs].sort((a, b) => a - b)[Math.min(xs.length - 1, Math.floor(xs.length * p))]! : 0);
const r1 = (v: number) => Math.round(v * 10) / 10;

type Slice = { at: number; m: Record<string, number>; p: { pid: number; type: string; cpu: number }[] };

async function runScenario(c: Ctx, daemon: StreamDaemon, sc: Scenario, frames: boolean, results: Record<string, Record<string, number>>, notes?: Record<string, unknown>) {
  const { page } = c;
  const parts = pieces(sc.text, sc.size);
  const script: Script = { startMs: sc.startMs, firstTokenMs: sc.firstTokenMs, everyMs: sc.everyMs, pieces: parts, toolsFirst: sc.toolsFirst, rttMs: sc.rttMs };
  daemon.script(script);
  const name = frames ? `${sc.name}+raf` : sc.name;

  await page.getByTestId("nav-new-thread").click();
  const box = page.getByTestId("thread-launch-card").getByRole("textbox");
  await box.waitFor();
  await sleep(1200);
  const h0 = await heap(c);
  await instrument(page, sc.exact, frames);
  await box.fill(`流式基准 ${sc.name}：解释一下新会话启动到首字的调用链`);
  await sleep(300);
  const tracing = !frames && (process.env.STREAM_TRACE ?? "").split(",").includes(sc.name);
  const profiling = !frames && (process.env.STREAM_PROFILE ?? "").split(",").includes(sc.name);
  type TraceArgs = { name?: string; elementCount?: number; beginData?: { dirtyObjects?: number; totalObjects?: number }; data?: Record<string, unknown> & { nodeName?: string } };
  const events: { name: string; ph: string; dur?: number; tid: number; pid: number; ts: number; id2?: { local?: string }; args?: TraceArgs }[] = [];
  if (tracing) {
    c.cdp.on("Tracing.dataCollected", (e) => events.push(...(e.value as unknown as typeof events)));
    // STREAM_TRACE_WHY: what invalidates style and layout instead of the other threads' work (both together overflow the buffer).
    const categories = process.env.STREAM_TRACE_WHY
      ? ["devtools.timeline", "disabled-by-default-devtools.timeline", "disabled-by-default-devtools.timeline.invalidationTracking"]
      : ["devtools.timeline", "disabled-by-default-devtools.timeline", "blink", "cc", "viz"];
    await c.cdp.send("Tracing.start", { traceConfig: { includedCategories: categories, traceBufferSizeInKb: 1_000_000 }, transferMode: "ReportEvents" });
  }
  if (profiling) {
    await c.cdp.send("Profiler.enable");
    await c.cdp.send("Profiler.setSamplingInterval", { interval: 200 });
    await c.cdp.send("Profiler.start");
  }
  await box.press("Enter");

  // The streaming window: from the first piece sent to the last, read once a second.
  let tl: Timeline | undefined;
  for (;;) {
    tl = daemon.timeline();
    if (tl && tl.sent.length > 0) break;
    await sleep(5);
  }
  const slices: Slice[] = [];
  const read = async () => slices.push({ at: Date.now(), m: await perf(c), p: await procCpu(c) });
  await read();
  let over = false;
  const finished = daemon.done().then(() => (over = true));
  while (!over) {
    await Promise.race([finished, sleep(1000)]);
    await read();
    if (slices.length === 4 && notes) notes[`${name}.animations`] = await animations(page);
  }
  // Until what is drawn stops changing (the last rows, their wipes, the settled message).
  await sleep(2500);
  const dir = path.join(import.meta.dirname, "results");
  fs.mkdirSync(dir, { recursive: true });
  if (profiling) {
    const { profile } = (await c.cdp.send("Profiler.stop")) as { profile: unknown };
    fs.writeFileSync(path.join(dir, `stream-${label}-${sc.name}.cpuprofile`), JSON.stringify(profile));
  }
  if (tracing) {
    const done = new Promise<void>((r) => c.cdp.once("Tracing.tracingComplete", () => r()));
    await c.cdp.send("Tracing.end");
    await done;
    // The renderer's main thread by kind of work (top-level slices only would hide what is inside; these are all
    // complete events, so nested ones are counted in their parents too), and the compositor's and raster threads' totals.
    const threads = new Map<string, string>();
    for (const e of events) if (e.name === "thread_name" && e.args?.name) threads.set(`${e.pid}:${e.tid}`, e.args.name);
    const main = [...threads].find(([, n]) => n === "CrRendererMain")?.[0];
    const by = new Map<string, [number, number]>();
    const perThread = new Map<string, number>();
    for (const e of events) {
      if (e.ph !== "X" || !e.dur) continue;
      const th = `${e.pid}:${e.tid}`;
      if (th === main) {
        const [ms, n] = by.get(e.name) ?? [0, 0];
        by.set(e.name, [ms + e.dur / 1000, n + 1]);
      }
    }
    // Per thread: time in top-level tasks.
    for (const e of events) {
      if (e.ph !== "X" || !e.dur || (e.name !== "RunTask" && e.name !== "ThreadControllerImpl::RunTask")) continue;
      const th = threads.get(`${e.pid}:${e.tid}`) ?? `${e.pid}:${e.tid}`;
      perThread.set(th, (perThread.get(th) ?? 0) + e.dur / 1000);
    }
    const lines = [...by].sort((a, b) => b[1][0] - a[1][0]).slice(0, 45).map(([k, [ms, n]]) => `${ms.toFixed(1).padStart(9)} ms ${String(n).padStart(7)}×  ${k}`);
    const th = [...perThread].sort((a, b) => b[1] - a[1]).slice(0, 12).map(([k, ms]) => `${ms.toFixed(1).padStart(9)} ms  ${k}`);
    // How much of the page each style pass and each layout touches, first quarter against last, and what asks for them.
    const onMain = events.filter((e) => `${e.pid}:${e.tid}` === main);
    const span = (name: string) => onMain.filter((e) => e.name === name && e.ph === "X").sort((x, y) => x.ts - y.ts);
    const quarters = <T,>(xs: T[], f: (x: T) => number) => {
      const q = Math.max(1, Math.floor(xs.length / 4));
      const mean = (ys: T[]) => (ys.length ? ys.reduce((n, y) => n + f(y), 0) / ys.length : 0);
      return `first quarter ${mean(xs.slice(0, q)).toFixed(1)}, last quarter ${mean(xs.slice(-q)).toFixed(1)}`;
    };
    const styles = span("UpdateLayoutTree");
    const layouts = span("Layout");
    const reach = [
      `style passes ${styles.length}: elements per pass, ${quarters(styles, (e) => e.args?.elementCount ?? 0)}; ms per pass, ${quarters(styles, (e) => (e.dur ?? 0) / 1000)}`,
      `layouts ${layouts.length}: dirty objects per layout, ${quarters(layouts, (e) => e.args?.beginData?.dirtyObjects ?? 0)}; of total objects, ${quarters(layouts, (e) => e.args?.beginData?.totalObjects ?? 0)}; ms per layout, ${quarters(layouts, (e) => (e.dur ?? 0) / 1000)}`,
    ];
    const why = new Map<string, number>();
    for (const e of onMain) {
      if (!e.name.endsWith("InvalidationTracking")) continue;
      const { frame: _f, nodeId: _n, stackTrace: _s, nodeName, invalidationList: _l, ...rest } = e.args?.data ?? {};
      const k = `${e.name.replace("InvalidationTracking", "")}  <${nodeName ?? ""}>  ${JSON.stringify(rest)}`;
      why.set(k, (why.get(k) ?? 0) + 1);
    }
    const whyLines = [...why].sort((x, y) => y[1] - x[1]).slice(0, 40).map(([k, n]) => `${String(n).padStart(8)}×  ${k}`);
    // How often the page is painted again, and which animations the compositor could not take over, and why.
    const paints = onMain.filter((e) => e.name === "Paint" && e.ph === "X");
    const timed = onMain.filter((e) => e.ph === "X" && e.ts > 0);
    const traced = (timed.reduce((m, e) => Math.max(m, e.ts), 0) - timed.reduce((m, e) => Math.min(m, e.ts), Infinity)) / 1e6;
    const painted = [`paints ${paints.length} over ${traced.toFixed(1)} s: ${(paints.length / traced).toFixed(1)}/s, ${(paints.reduce((n, e) => n + (e.dur ?? 0), 0) / 1000).toFixed(0)} ms`];
    const started = new Map<string, string>();
    const failed = new Map<string, string>();
    for (const e of events) {
      if (e.name !== "Animation") continue;
      const id = `${e.pid}:${e.id2?.local ?? ""}`;
      const d = e.args?.data ?? {};
      if (e.ph === "b") started.set(id, String(d.displayName ?? d.name ?? ""));
      if (e.ph === "n" && d.compositeFailed !== undefined) failed.set(id, `not on the compositor (${String(d.compositeFailed)}: ${JSON.stringify(d.unsupportedProperties ?? [])})`);
    }
    const anim = new Map<string, number>();
    for (const [id, nameOf] of started) {
      const k = `${nameOf}  ${failed.get(id) ?? "on the compositor"}`;
      anim.set(k, (anim.get(k) ?? 0) + 1);
    }
    const animLines = [...anim].sort((x, y) => y[1] - x[1]).slice(0, 20).map(([k, n]) => `${String(n).padStart(8)}×  ${k}`);
    fs.writeFileSync(path.join(dir, `stream-${label}-${sc.name}.trace.txt`), `# renderer main thread, by event\n${lines.join("\n")}\n\n# RunTask time by thread\n${th.join("\n")}\n\n# reach of style and layout\n${reach.join("\n")}\n\n# painted again\n${painted.join("\n")}\n\n# animations started, by whether the compositor runs them\n${animLines.join("\n")}\n\n# invalidations, by reason and node\n${whyLines.join("\n")}\n`);
  }
  const s = await page.evaluate(() => {
    const w = window as unknown as { __s: { t0: number; ack: number; page: number; first: number; frames: number[]; text: [number, number][]; loaf: number[]; stop: boolean } };
    w.__s.stop = true;
    return w.__s;
  });
  const h1 = await heap(c);
  tl = daemon.timeline()!;
  // STREAM_RAW: every delta's time and every change of the drawn text's length, to look at one run closely.
  if (process.env.STREAM_RAW) fs.writeFileSync(path.join(dir, `stream-${label}-${name}.raw.json`), JSON.stringify({ sent: tl.sent, text: s.text }));
  if (sc.exact) {
    // Prose: what the page ends with is what was sent, character for character (spaces aside: rows wrap).
    const drawn = await page.evaluate(() => document.querySelector(".tr .am .md")?.textContent ?? "");
    const bare = (t: string) => t.replace(/[\s\u00a0]/g, "");
    expect(bare(drawn), `${name}: the reply on the page`).toBe(bare(sc.text));
  }

  const res: Record<string, number> = {};
  const firstSent = tl.sent[0]!.at;
  const lastSent = tl.sent.at(-1)!.at;
  res["deltas"] = tl.sent.length;
  res["deltas/s"] = r1(tl.sent.length / ((lastSent - firstSent) / 1000));
  res["chars/s"] = r1(sc.text.length / ((lastSent - firstSent) / 1000));
  // Start: Send → the message shown as sent → the session's page → first reply text.
  res["ack.ms"] = r1(s.ack - s.t0);
  res["startRpc.ms"] = r1(tl.startAnswered - tl.startCalled);
  res["page.ms"] = r1(s.page - s.t0);
  res["answer→page.ms"] = r1(s.page - tl.startAnswered);
  res["answer→subscribed.ms"] = r1((tl.subscribed[0] ?? NaN) - tl.startAnswered);
  res["getSession.calls"] = tl.getSession.length;
  res["getSession.last.ms"] = r1((tl.getSession.at(-1) ?? NaN) - tl.startAnswered);
  res["subscribe.calls"] = tl.subscribed.length;
  res["firstSent.ms"] = r1(firstSent - s.t0);
  res["firstText.ms"] = r1(s.first - s.t0);
  res["firstText.lag.ms"] = r1(s.first - firstSent);

  const sentAt = (chars: number) => {
    let lo = 0, hi = tl!.sent.length - 1;
    while (lo < hi) {
      const mid = (lo + hi) >> 1;
      if (tl!.sent[mid]!.chars >= chars) hi = mid;
      else lo = mid + 1;
    }
    return tl!.sent[lo]!.at;
  };
  const sentBy = (t: number) => {
    let lo = 0, hi = tl!.sent.length;
    while (lo < hi) {
      const mid = (lo + hi) >> 1;
      if (tl!.sent[mid]!.at <= t) lo = mid + 1;
      else hi = mid;
    }
    return lo ? tl!.sent[lo - 1]!.chars : 0;
  };
  // Source offset of what is drawn: by count of non-space characters (prose), or by the last sentence mark (rich).
  let offsetOf: (drawn: number) => number;
  let whole: number;
  if (sc.exact) {
    const cum: number[] = [];
    let n = 0;
    for (let i = 0; i < sc.text.length; i++) {
      const ch = sc.text.charCodeAt(i);
      if (ch > 32 && ch !== 160) n++;
      cum.push(n);
    }
    whole = n;
    offsetOf = (drawn) => {
      if (drawn <= 0) return 0;
      let lo = 0, hi = cum.length - 1;
      while (lo < hi) {
        const mid = (lo + hi) >> 1;
        if (cum[mid]! >= drawn) hi = mid;
        else lo = mid + 1;
      }
      return lo + 1;
    };
  } else {
    const marks = [...sc.text.matchAll(/§\d+ /g)].map((m) => m.index!);
    whole = marks.length;
    offsetOf = (drawn) => (drawn <= 0 ? 0 : marks[Math.min(drawn, marks.length) - 1]!);
  }
  // Every 10 ms of the streaming window: how far the drawn text is behind the sent text.
  const lagMs: number[] = [];
  const backlog: number[] = [];
  let ti = 0;
  let drawn = 0;
  for (let t = firstSent; t <= lastSent; t += 10) {
    while (ti < s.text.length && s.text[ti]![0] <= t) drawn = s.text[ti++]![1];
    const off = offsetOf(drawn);
    const sent = sentBy(t);
    backlog.push(Math.max(0, sent - off));
    // The oldest character sent and not yet drawn has waited this long.
    lagMs.push(sent > off ? t - sentAt(off + 1) : 0);
  }
  res["lag.p50.ms"] = r1(pct(lagMs, 0.5));
  res["lag.p95.ms"] = r1(pct(lagMs, 0.95));
  res["lag.max.ms"] = r1(Math.max(0, ...lagMs));
  res["backlog.p50.chars"] = pct(backlog, 0.5);
  res["backlog.p95.chars"] = pct(backlog, 0.95);
  // Steps in which the drawn text grew: how often, and by how much.
  const grow = s.text.filter(([t]) => t >= firstSent && t <= lastSent + 500);
  const gaps = grow.slice(1).map(([t], i) => t - grow[i]![0]);
  res["reveal.steps"] = grow.length;
  res["reveal.gap.p50.ms"] = r1(pct(gaps, 0.5));
  res["reveal.gap.p95.ms"] = r1(pct(gaps, 0.95));
  res["reveal.gap.max.ms"] = r1(Math.max(0, ...gaps));
  if (sc.exact) res["reveal.jump.p50.chars"] = pct(grow.slice(1).map(([, v], i) => v - grow[i]![1]).filter((v) => v > 0), 0.5);
  const all = s.text.find(([, v]) => v >= whole);
  res["end.lag.ms"] = r1((all?.[0] ?? NaN) - lastSent);

  if (frames) {
    const fr = s.frames.filter((f) => f >= firstSent && f <= lastSent);
    const iv = fr.slice(1).map((v, i) => v - fr[i]!);
    const vsync = pct(iv, 0.5);
    res["fps"] = r1((iv.length * 1000) / (fr.at(-1)! - fr[0]!));
    res["vsync.ms"] = r1(vsync);
    res["frame.p99.ms"] = r1(pct(iv, 0.99));
    res["frame.max.ms"] = r1(Math.max(0, ...iv));
    res["slowFrames%"] = r1((iv.filter((v) => v > vsync * 1.5).length / Math.max(1, iv.length)) * 100);
    res["frames>50ms"] = iv.filter((v) => v > 50).length;
  }
  res["loaf>50ms"] = s.loaf.length;
  res["loaf.max.ms"] = r1(Math.max(0, ...s.loaf));

  // Cost while streaming: the whole window, then its first and last quarters (a reply that costs more as it grows).
  const cost = (a: Slice, b: Slice, tag: string) => {
    const dt = (b.at - a.at) / 1000;
    const d = (k: string) => (b.m[k] ?? 0) - (a.m[k] ?? 0);
    const by = (type?: string) => b.p.filter((p) => !type || p.type === type).reduce((n, p) => n + p.cpu - (a.p.find((q) => q.pid === p.pid)?.cpu ?? p.cpu), 0);
    res[`${tag}renderer.busy%`] = r1((d("TaskDuration") / dt) * 100);
    res[`${tag}renderer.script%`] = r1((d("ScriptDuration") / dt) * 100);
    res[`${tag}renderer.styleLayout%`] = r1(((d("RecalcStyleDuration") + d("LayoutDuration")) / dt) * 100);
    res[`${tag}cpu.renderer%`] = r1((by("Tab") / dt) * 100);
    res[`${tag}cpu.gpu%`] = r1((by("GPU") / dt) * 100);
    res[`${tag}cpu.main%`] = r1((by("Browser") / dt) * 100);
    res[`${tag}cpu.total%`] = r1((by() / dt) * 100);
    return { dt, d };
  };
  const { dt, d } = cost(slices[0]!, slices.at(-1)!, "");
  res["window.s"] = r1(dt);
  res["layouts/s"] = r1(d("LayoutCount") / dt);
  res["styleRecalcs/s"] = r1(d("RecalcStyleCount") / dt);
  res["busy.ms/delta"] = Math.round((d("TaskDuration") * 1e6) / tl.sent.length) / 1000;
  res["script.ms/delta"] = Math.round((d("ScriptDuration") * 1e6) / tl.sent.length) / 1000;
  if (slices.length >= 9) {
    const q = Math.floor((slices.length - 1) / 4);
    cost(slices[0]!, slices[q]!, "q1.");
    cost(slices[slices.length - 1 - q]!, slices.at(-1)!, "q4.");
  }
  res["heap.before.MB"] = r1(h0.heapMB);
  res["heap.growth.MB"] = r1(h1.heapMB - h0.heapMB);
  res["domNodes.growth"] = h1.nodes - h0.nodes;
  results[name] = res;
  console.log(`\n== ${name} (${sc.text.length} chars, ${parts.length} deltas, one per ${sc.everyMs} ms) ==`);
  for (const [k, v] of Object.entries(res)) console.log(`${k.padEnd(28)} ${v}`);
  if (process.env.STREAM_SHOT) await page.screenshot({ path: path.join(dir, `stream-${label}-${name}.png`) });
}

/** What moves in the page with nothing happening: animations running, and which. */
async function animations(page: Page) {
  return page.evaluate(() =>
    document.getAnimations().filter((a) => a.playState === "running").map((a) => {
      const el = (a.effect as KeyframeEffect | null)?.target as Element | null;
      const name = (a as CSSAnimation).animationName ?? (a as CSSTransition).transitionProperty ?? "script";
      return `${name} on ${el?.tagName.toLowerCase()}.${[...(el?.classList ?? [])].join(".")}`;
    }),
  );
}

async function quiet(c: Ctx, ms: number) {
  const [m0, p0, w0] = [await perf(c), await procCpu(c), Date.now()];
  await sleep(ms);
  const [m1, p1, w1] = [await perf(c), await procCpu(c), Date.now()];
  const dt = (w1 - w0) / 1000;
  const by = (type: string) => p1.filter((p) => p.type === type).reduce((n, p) => n + p.cpu - (p0.find((q) => q.pid === p.pid)?.cpu ?? p.cpu), 0);
  return {
    "renderer.busy%": r1((((m1.TaskDuration ?? 0) - (m0.TaskDuration ?? 0)) / dt) * 100),
    "cpu.renderer%": r1((by("Tab") / dt) * 100),
    "cpu.gpu%": r1((by("GPU") / dt) * 100),
    "cpu.main%": r1((by("Browser") / dt) * 100),
  };
}

test("new session streaming", async () => {
  const socket = path.join("/tmp", `hmstream-${process.pid}.sock`);
  const daemon = await startStreamDaemon(socket);
  const tmp = fs.mkdtempSync(path.join(os.tmpdir(), "hmstream-"));
  const results: Record<string, Record<string, number>> = {};
  const notes: Record<string, unknown> = {};
  try {
    const c = await launch(socket, path.join(tmp, "app"));
    await c.page.getByTestId("nav-new-thread").waitFor();
    // STREAM_CSS: a style sheet added to the page (an animation taken away, to see what it costs);
    // STREAM_REDUCED: the system asking for reduced motion.
    if (process.env.STREAM_CSS) await c.page.addStyleTag({ content: process.env.STREAM_CSS });
    if (process.env.STREAM_REDUCED) await c.page.emulateMedia({ reducedMotion: "reduce" });
    await sleep(2500);
    // The floor: the new session's page with nothing happening, and what moves in it.
    await c.page.getByTestId("nav-new-thread").click();
    await sleep(1500);
    results["idle.newSession"] = await quiet(c, 5000);
    notes["idle.newSession.animations"] = await animations(c.page);
    console.log("== idle, new session page ==", results["idle.newSession"], notes["idle.newSession.animations"]);
    for (const sc of scenarios) {
      if (only.length && !only.includes(sc.name)) continue;
      await runScenario(c, daemon, sc, false, results, notes);
      if (sc.name === "typical") {
        // The same page once its reply is whole: what a finished session's page costs.
        await sleep(1500);
        results["idle.sessionDone"] = await quiet(c, 5000);
        notes["idle.sessionDone.animations"] = await animations(c.page);
        console.log("== idle, finished session page ==", results["idle.sessionDone"], notes["idle.sessionDone.animations"]);
      }
      if (framed.has(sc.name) && !process.env.STREAM_NO_RAF) await runScenario(c, daemon, sc, true, results);
    }
    await c.app.close();
  } finally {
    await daemon.close();
    fs.rmSync(tmp, { recursive: true, force: true });
    const dir = path.join(import.meta.dirname, "results");
    fs.mkdirSync(dir, { recursive: true });
    fs.writeFileSync(path.join(dir, `stream-${label}.json`), JSON.stringify({ label, at: new Date().toISOString(), results, notes }, null, 2));
  }
});
