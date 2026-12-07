import assert from "node:assert/strict";
import { describe, it } from "node:test";
import remarkGfm from "remark-gfm";
import remarkParse from "remark-parse";
import { unified } from "unified";
import { remarkEntityRouter, type GitAutolinkContext } from "./entities.ts";
import { sliceFeatures } from "./parse.ts";

function extractLinks(markdown: string, git: GitAutolinkContext | null, pending = false): Array<{ url: string; text: string }> {
  const features = sliceFeatures(markdown);
  const proc = unified().use(remarkParse).use(remarkGfm, { singleTilde: false });
  const tree = proc.runSync(proc.parse(markdown));
  remarkEntityRouter({ chatMode: true, features, pending, git })(tree as Parameters<ReturnType<typeof remarkEntityRouter>>[0], { value: markdown });

  type AstNode = { type?: string; url?: string; value?: string; children?: AstNode[] };
  const links: Array<{ url: string; text: string }> = [];
  const walk = (n: AstNode) => {
    if (n.type === "link") {
      const text = (n.children ?? []).map((c) => c.value ?? "").join("");
      links.push({ url: n.url ?? "", text });
      return;
    }
    for (const c of n.children ?? []) walk(c);
  };
  walk(tree as unknown as AstNode);
  return links;
}

describe("remarkEntityRouter GitHub autolinking", () => {
  it("learns PR numbers from full URLs and owner/repo#num refs to autolink subsequent #num mentions", () => {
    const learnedPrs = new Map<number, string>();
    const git: GitAutolinkContext = {
      repoUrl: "https://github.com/acme-corp/orbit-engine",
      repoSlug: "acme-corp/orbit-engine",
      host: "github.com",
      knownHosts: new Set(["github.com"]),
      learnedPrs,
    };

    const md = [
      "- acme-corp/capsule#96（胶囊和环境切换）：本地最新提交和远端一致。#96",
      "- https://github.com/acme-corp/orbit-engine/pull/97（侧栏箭头测试修复）：临时目录已删除。#97",
      "- 见中文无空格关联PR #95，而代码块 `#95` 与普通数字 #1 不误触。",
      "## Step #2 Heading",
    ].join("\n");

    const links = extractLinks(md, git, false);
    assert.deepEqual(links, [
      { url: "https://github.com/acme-corp/capsule/pull/96", text: "acme-corp/capsule#96" },
      { url: "https://github.com/acme-corp/capsule/pull/96", text: "#96" },
      { url: "https://github.com/acme-corp/orbit-engine/pull/97", text: "https://github.com/acme-corp/orbit-engine/pull/97" },
      { url: "https://github.com/acme-corp/orbit-engine/pull/97", text: "#97" },
      { url: "https://github.com/acme-corp/orbit-engine/pull/95", text: "#95" },
    ]);
  });

  it("suppresses GitHub autolinking on pending streaming blocks", () => {
    const git: GitAutolinkContext = {
      repoSlug: "acme-corp/orbit-engine",
      host: "github.com",
      learnedPrs: new Map([[95, "https://github.com/acme-corp/orbit-engine/pull/95"]]),
    };
    const links = extractLinks("Streaming acme-corp/orbit-engine#95 and #95", git, true);
    assert.deepEqual(links, []);
  });

  it("stops bare URLs before Chinese, Japanese kana, and Korean Hangul particles and autolinks PRs in ja/ko prose", () => {
    const git: GitAutolinkContext = {
      repoSlug: "acme-corp/orbit-engine",
      host: "github.com",
      knownHosts: new Set(["github.com"]),
      learnedPrs: new Map(),
    };
    const md = [
      "见 https://x.io，然后",
      "https://github.com/acme-corp/orbit-engine/pull/98を見てから #98 を確認",
      "https://x.ioデータの確認",
      "https://x.io를 확인하고 PR #99도 검토하세요",
    ].join("\n");
    assert.deepEqual(extractLinks(md, git, false), [
      { url: "https://x.io", text: "https://x.io" },
      { url: "https://github.com/acme-corp/orbit-engine/pull/98", text: "https://github.com/acme-corp/orbit-engine/pull/98" },
      { url: "https://github.com/acme-corp/orbit-engine/pull/98", text: "#98" },
      { url: "https://x.io", text: "https://x.io" },
      { url: "https://x.io", text: "https://x.io" },
      { url: "https://github.com/acme-corp/orbit-engine/pull/99", text: "#99" },
    ]);
  });
});
