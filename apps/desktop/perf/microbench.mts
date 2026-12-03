import fs from "node:fs";
import path from "node:path";
import { performance } from "node:perf_hooks";
import { createElement } from "react";
import { renderToStaticMarkup } from "react-dom/server";
import ReactMarkdown from "react-markdown";
import remarkDirective from "remark-directive";
import remarkGfm from "remark-gfm";
import remarkMath from "remark-math";
import remend from "remend";
import { sameImagePath } from "@hermesh/her-client";
import {
  createMarkdownSlices,
  FEAT_MATH,
  pendingText,
  prepareSessionBlocks,
  unwrapCarousels,
} from "../src/renderer/src/session/markdown/parse.ts";
import { selectRemarkPlugins } from "../src/renderer/src/session/markdown/entities.ts";
import { anchors } from "../src/renderer/src/session/markdown/plugins.ts";
import { silkWipe, type SilkWipeState } from "../src/renderer/src/session/markdown/stream.ts";
import { texMath } from "../src/renderer/src/session/markdown/tex.ts";

// Deterministic microbenchmark for the Markdown slice, image scan, and AST/HAST pipeline.
// Usage: node perf/microbench.mts <label>

const label = process.argv[2] ?? "baseline";

function rng(seed: number) {
  return () => {
    seed |= 0;
    seed = (seed + 0x6d2b79f5) | 0;
    let t = Math.imul(seed ^ (seed >>> 15), 1 | seed);
    t = (t + Math.imul(t ^ (t >>> 7), 61 | t)) ^ t;
    return ((t ^ (t >>> 14)) >>> 0) / 4294967296;
  };
}

function buildRichSection(r: () => number, idx: number): string {
  const prA = 100 + (idx % 24);
  const prB = 200 + (idx % 12);
  const sha = `${(0x10000000 + Math.floor(r() * 0x7fffffff)).toString(16)}9b8e707cca9d8ea91ceab200000000`.slice(0, 40);
  const parts = [
    `### 阶段 ${idx} 核对报告`,
    "",
    `主路径位于 [SessionPage.tsx:412](apps/desktop/src/renderer/src/SessionPage.tsx#L412-L438) 与 [engine.go:1280](internal/kernel/engine.go#L1280)，涉及 \`apps/desktop/src/renderer/src/session/Markdown.tsx\`、\`internal/kernel/vcs/github.go\`、色板 \`#45CF8E\` 与 \`#B589F2\`。`,
    "",
    `- 关联 PR：https://github.com/acme-corp/orbit-engine/pull/95 与 https://github.com/acme-corp/orbit-engine/pull/${prA} ，再次确认 #95 和 PR #${prA} 。`,
    `- 跨仓与分支：[acme-corp/cloud-gateway#${prB}](https://github.com/acme-corp/cloud-gateway/pull/${prB})，分支 https://github.com/acme-corp/orbit-engine/tree/feat/sec-${idx} ，提交 https://github.com/acme-corp/orbit-engine/commit/${sha} 。`,
    "",
    "> [!NOTE] 复杂度约束",
    `> 第 ${idx} 批校验满足帧级攒批条件，延迟预算稳定。`,
    "",
    "| 模块 | 引用 | 行数 | 结果 |",
    "|---|---|---:|---|",
    `| \`gitLinks.ts\` | #95 | +128 / -14 | PASS |`,
    `| \`gitstatus.go\` | PR #${prA} | +86 / -22 | PASS |`,
    "",
    "```ts",
    `export const batch_${idx} = (xs: string[]) => xs.slice(0, 24);`,
    "```",
  ];
  if (idx % 3 === 0) {
    parts.push("", `![对比图 ${idx}](/tmp/bench-shot-${(idx % 4) + 1}.png)`);
  }
  return parts.join("\n");
}

function percentile(sorted: number[], p: number): number {
  if (sorted.length === 0) return 0;
  const idx = Math.min(sorted.length - 1, Math.floor(sorted.length * p));
  return sorted[idx]!;
}

const round = (n: number) => Math.round(n * 100) / 100;

// 1. Streaming 14 KB / ~80-block document over ~190 chunks: measures per-chunk preparation + tail render.
function benchStreaming(sectionsCount = 12, chunkSize = 72) {
  const r = rng(42);
  const fullText = Array.from({ length: sectionsCount }, (_, i) => buildRichSection(r, i + 1)).join("\n\n");
  const chunks: number[] = [];
  for (let pos = chunkSize; pos < fullText.length; pos += chunkSize) chunks.push(pos);
  chunks.push(fullText.length);

  // Warmup
  for (let w = 0; w < 2; w++) {
    const split = createMarkdownSlices();
    for (const end of chunks.slice(0, 20)) {
      const normalized = unwrapCarousels(fullText.slice(0, end));
      split(normalized, true);
    }
  }

  const runs = 7;
  const totalTimes: number[] = [];
  const allChunkTimes: number[] = [];
  const tailChunkTimes: number[] = [];

  for (let rep = 0; rep < runs; rep++) {
    const split = createMarkdownSlices();
    const settledHtml = new Map<number, string>();
    const wipeState: SilkWipeState = { seen: 0, waves: [] };
    const gitCtx = {
      repoUrl: "https://github.com/acme-corp/orbit-engine",
      repoSlug: "acme-corp/orbit-engine",
      host: "github.com",
      knownHosts: new Set(["github.com"]),
      learnedPrs: new Map<number, string>([[95, "https://github.com/acme-corp/orbit-engine/pull/95"]]),
    };
    const tStart = performance.now();

    chunks.forEach((end, cIdx) => {
      const streaming = end < fullText.length;
      const c0 = performance.now();

      const shown = unwrapCarousels(fullText.slice(0, end));
      const blocks = split(shown, streaming);
      const prepared = prepareSessionBlocks(blocks, true, "");

      // Render only uncached settled blocks + the active pending tail block (simulating memoized <Block>).
      for (const entry of prepared.entries) {
        if (entry.kind !== "block") continue;
        const b = entry.block;
        if (!b.pending && settledHtml.has(b.id)) continue;
        const hasMath = (entry.features & FEAT_MATH) !== 0;
        const blockShown = b.pending ? remend(pendingText(b.text), { linkMode: "text-only", katex: hasMath }) : b.text;
        const html = renderToStaticMarkup(
          createElement(ReactMarkdown, {
            remarkPlugins: selectRemarkPlugins("chat", entry.features, b.pending, gitCtx),
            rehypePlugins: [[anchors, { prefix: "m1", block: b.id }], [silkWipe, { state: wipeState }]] as any,
            children: blockShown,
          }),
        );
        if (!b.pending) settledHtml.set(b.id, html);
      }

      const dt = performance.now() - c0;
      allChunkTimes.push(dt);
      if (cIdx >= Math.floor(chunks.length * 0.75)) {
        tailChunkTimes.push(dt);
      }
    });

    totalTimes.push(performance.now() - tStart);
  }

  totalTimes.sort((a, b) => a - b);
  allChunkTimes.sort((a, b) => a - b);
  tailChunkTimes.sort((a, b) => a - b);

  return {
    docBytes: Buffer.byteLength(fullText, "utf8"),
    chunks: chunks.length,
    "micro.stream.total.p50.ms": round(percentile(totalTimes, 0.5)),
    "micro.stream.chunk.p50.ms": round(percentile(allChunkTimes, 0.5)),
    "micro.stream.chunk.p95.ms": round(percentile(allChunkTimes, 0.95)),
    "micro.stream.chunk.p99.ms": round(percentile(allChunkTimes, 0.99)),
    "micro.stream.tail25%.p99.ms": round(percentile(tailChunkTimes, 0.99)),
  };
}

// 2. Cold whole-turn render latency across 60 rich turns (p50 / p95 / p99).
function benchColdTurns(turns = 60) {
  const r = rng(108);
  const docs = Array.from({ length: turns }, (_, i) => buildRichSection(r, i + 1));

  // Warmup
  for (let i = 0; i < 5; i++) {
    renderToStaticMarkup(createElement(ReactMarkdown, { remarkPlugins: selectRemarkPlugins("chat", 0, false, null), children: docs[i]! }));
  }

  const times: number[] = [];
  for (let rep = 0; rep < 3; rep++) {
    const gitCtx = {
      repoUrl: "https://github.com/acme-corp/orbit-engine",
      repoSlug: "acme-corp/orbit-engine",
      host: "github.com",
      knownHosts: new Set(["github.com"]),
      learnedPrs: new Map<number, string>([[95, "https://github.com/acme-corp/orbit-engine/pull/95"]]),
    };
    for (const d of docs) {
      const t0 = performance.now();
      const split = createMarkdownSlices();
      const blocks = split(unwrapCarousels(d), false);
      const prepared = prepareSessionBlocks(blocks, true, "");
      for (const entry of prepared.entries) {
        if (entry.kind !== "block") continue;
        renderToStaticMarkup(
          createElement(ReactMarkdown, {
            remarkPlugins: selectRemarkPlugins("chat", entry.features, false, gitCtx),
            rehypePlugins: [[anchors, { prefix: "m2", block: entry.block.id }]] as any,
            children: entry.block.text,
          }),
        );
      }
      times.push(performance.now() - t0);
    }
  }
  times.sort((a, b) => a - b);
  return {
    "micro.coldTurn.p50.ms": round(percentile(times, 0.5)),
    "micro.coldTurn.p95.ms": round(percentile(times, 0.95)),
    "micro.coldTurn.p99.ms": round(percentile(times, 0.99)),
  };
}

const streamRes = benchStreaming(12, 72);
const streamLargeRaw = benchStreaming(32, 96);
const streamLargeRes = {
  "micro.stream34k.bytes": streamLargeRaw.docBytes,
  "micro.stream34k.total.p50.ms": streamLargeRaw["micro.stream.total.p50.ms"],
  "micro.stream34k.tail25%.p99.ms": streamLargeRaw["micro.stream.tail25%.p99.ms"],
};
const coldRes = benchColdTurns();
const combined = { ...streamRes, ...streamLargeRes, ...coldRes };

console.log(`\n=== Microbenchmark [${label}] ===`);
for (const [k, v] of Object.entries(combined)) {
  console.log(`${k.padEnd(34)} ${v}`);
}

const outDir = path.join(import.meta.dirname, "results");
fs.mkdirSync(outDir, { recursive: true });
fs.writeFileSync(
  path.join(outDir, `micro-${label}.json`),
  JSON.stringify({ label, at: new Date().toISOString(), results: combined }, null, 2),
);
