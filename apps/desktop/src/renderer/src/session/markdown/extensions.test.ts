import { test } from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { createRequire } from "node:module";
import { join } from "node:path";
import { createElement } from "react";
import { renderToStaticMarkup } from "react-dom/server";
import ReactMarkdown from "react-markdown";
import math from "remark-math";
import katex from "rehype-katex";
import directive from "remark-directive";
import gfm from "remark-gfm";
import { selectRemarkPlugins } from "./entities.ts";
import { createMarkdownSlices, FEAT_HTML, sliceFeatures } from "./parse.ts";
import { hasMathSyntax, texMath } from "./tex.ts";
import { cjkFriendly } from "./cjk.ts";
import { contentExtensions, anchors, hasSummaryChild, htmlPlugins, resolveExternalImageUrl } from "./plugins.ts";
const render = (text: string) => renderToStaticMarkup(createElement(ReactMarkdown, {
  remarkPlugins: [[gfm, { singleTilde: false }], [math, { singleDollarTextMath: false }], directive, texMath, cjkFriendly, contentExtensions],
  rehypePlugins: [...htmlPlugins, [katex, { trust: false, throwOnError: false }], [anchors, { prefix: "msg1", block: 0 }]], children: text,
}));
// The page's stylesheet and the plugin's own KaTeX can be different versions, whose class
// names differ: every subscript and fraction then draws at full size, with no error anywhere.
test("KaTeX's stylesheet styles the classes the plugin renders", () => {
  const css = readFileSync(createRequire(import.meta.url).resolve("katex/dist/katex.min.css"), "utf8");
  const sized = /class="(\S+) (reset-size\d+) (size\d+)/.exec(render(String.raw`\(x_i\)`));
  assert.ok(sized, "a subscript renders with sizing classes");
  assert.ok(css.includes(`.${sized[1]}.${sized[2]}.${sized[3]}`), `no rule for .${sized[1]}.${sized[2]}.${sized[3]}`);
});
test("TeX delimiters and display math work without treating prices as formulas", () => {
  const html = render('Price $100 and $200. Inline \\(x^2\\).\n\n\\[x + y\\]\n\n$$\nx^2\n$$');
  assert.equal((html.match(/class="katex"/g) ?? []).length, 3);
  assert.ok(html.includes("$100 and $200"));
  assert.ok(html.includes("<math"));
});
test("a \\[ … \\] formula across lines renders as one display formula, wherever its delimiters sit", () => {
  const display = (text: string) => (render(text).match(/class="katex-display"/g) ?? []).length;
  for (const source of [
    "\\[\n\\rho = \\frac{m}{V}\n\\]",
    "\\[\r\nx\r\n\\]",
    "\\[\nx\\]",
    "\\[x\n\\]",
    "\\[x\n= y\\]",
    "see \\[\nx\n\\] end",
    "where\n\\[\nx\n\\]\nholds",
    "- a\n\n  \\[\n  x\n  \\]\n- b",
    "> \\[\n> x\n> \\]",
    "\\[\na\n\nb\n\\]",
    "\\[\na\n- b\n+ c\n\\]",
    "\\[\na\n=\nb\n\\]",
    "\\[\na \\\\[2pt]\nb \\\\\n\\]",
  ]) assert.equal(display(source), 1, source);
  assert.ok(!render("\\[\n\\]").includes("katex-error"));
});
test("a block formula ends at its \\], and the text after it stays Markdown", () => {
  const html = render("\\[\nx\n\\], where **y** holds\n\nNext *one*");
  assert.equal((html.match(/class="katex-display"/g) ?? []).length, 1);
  assert.ok(html.includes("<p>, where <strong>y</strong> holds</p>"), html);
  assert.ok(html.includes("<p>Next <em>one</em></p>"), html);
  const quoted = render("> \\[\n> x\n\nAfter the quote");
  assert.ok(quoted.includes("<p>After the quote</p>"), quoted);
  assert.ok(!render("\\[ unclosed\nline").includes("katex"));
});
test("math syntax stays literal inside code and escaped backslashes", () => {
  const html = render('`\\(x\\)`\n\n```text\n\\[x\\]\n```\n\n\\\\(literal\\\\)');
  assert.ok(!html.includes('class="katex"'));
  assert.ok(html.includes('\\(x\\)'));
});
test("large formulas fall back to code before KaTeX", () => {
  for (const source of ['$$\n' + 'x'.repeat(5001) + '\n$$', '\\[\n' + 'x'.repeat(5001) + '\n\\]', '```math\n' + 'x'.repeat(5001) + '\n```']) assert.ok(!render(source).includes('class="katex"'));
});
test("callouts and fixed disclosure directives preserve content", () => {
  const html = render('> [!WARNING]\n> Check inputs.\n\n> [!NOTE] Inline callout body.\n\n:::details{title="More"}\nDetails\n:::');
  assert.ok(html.includes('data-kind="warning"'));
  assert.ok(html.includes('data-kind="note"'));
  assert.ok(html.includes('Inline callout body.'));
  assert.ok(!html.includes('[!NOTE]'));
  assert.ok(html.includes('<details data-title="More">'));
  assert.ok(html.includes('Details'));
});
test("text that only looks like a directive stays as written", () => {
  const html = render("Next runs at 19:56. Meet at 10:30am, ratio 3:2, a:b[c]{d=e}\n\n::leaf\n\nand **bold:x**.");
  for (const kept of ["19:56.", "10:30am", "3:2", "a:b[c]{d=e}", "::leaf", "bold:x"]) assert.ok(html.includes(kept), `${kept} in ${html}`);
});
test("footnotes and backreferences use a message namespace", () => {
  const html = render('A[^1] and [jump](#footnote-1)\n\n<a id="footnote-1"></a>Target\n\n[^1]: source');
  assert.ok(html.includes('href="#msg1-user-content-fn-1"'));
  assert.ok(html.includes('id="msg1-user-content-fn-1"'));
  assert.ok(html.includes('href="#msg1-user-content-fnref-1"'));
  assert.ok(html.includes('id="msg1-footnote-1" data-heading="footnote-1"'), html);
});

test("GFM safe HTML renders <br> in tables, inline semantics, <details>, and HTML tables while stripping comments and XSS", () => {
  const tableHtml = render("| 方法 | 优势 |\n|---|---|\n| 字符串匹配<br>· 二元测试 | 速度快<br/>· 成本低<br />· 客观公正 |");
  assert.ok(tableHtml.includes("<td>字符串匹配<br/>· 二元测试</td>"), tableHtml);
  assert.ok(tableHtml.includes("<td>速度快<br/>· 成本低<br/>· 客观公正</td>"), tableHtml);
  assert.ok(!tableHtml.includes("&lt;br"), tableHtml);

  const inlineHtml = render("Press <kbd>Cmd</kbd> + <kbd>K</kbd>, H<sub>2</sub>O, x<sup>2</sup>, <mark>重点</mark>, <u>下划线</u><!-- hidden -->.");
  assert.ok(inlineHtml.includes("<kbd>Cmd</kbd>"), inlineHtml);
  assert.ok(inlineHtml.includes("<sub>2</sub>"), inlineHtml);
  assert.ok(inlineHtml.includes("<sup>2</sup>"), inlineHtml);
  assert.ok(inlineHtml.includes("<mark>重点</mark>"), inlineHtml);
  assert.ok(inlineHtml.includes("<u>下划线</u>"), inlineHtml);
  assert.ok(!inlineHtml.includes("hidden"), inlineHtml);

  const sanitized = render('<script>alert(1)</script><iframe src="https://evil.example"></iframe><a href="javascript:alert(1)" onclick="evil()">click</a>');
  assert.ok(!sanitized.includes("<script"), sanitized);
  assert.ok(!sanitized.includes("<iframe"), sanitized);
  assert.ok(!sanitized.includes("javascript:"), sanitized);
  assert.ok(!sanitized.includes("onclick"), sanitized);
  assert.ok(sanitized.includes(">click</a>"), sanitized);
});

test("non-HTML generics, placeholders, and prompt tags stay literal text without being swallowed", () => {
  const codeProse = render("Use Vec<User> and Result<Order, MyError>, or run git checkout <branch-name>.\n\n<task>\nKeep prompt wrapper\n</task>");
  assert.ok(codeProse.includes("Vec&lt;User&gt;"), codeProse);
  assert.ok(codeProse.includes("Result&lt;Order, MyError&gt;"), codeProse);
  assert.ok(codeProse.includes("&lt;branch-name&gt;"), codeProse);
  assert.ok(codeProse.includes("&lt;task&gt;"), codeProse);
  assert.ok(codeProse.includes("&lt;/task&gt;"), codeProse);
});

test("sliced pipeline renders multi-block <details>, gates external https images by mode, and renders repository README cleanly", () => {
  const renderSliced = (text: string, mode: "chat" | "document") => {
    const split = createMarkdownSlices();
    return split(text, false)
      .map((slice, idx) => {
        const features = sliceFeatures(slice.text);
        return renderToStaticMarkup(
          createElement(ReactMarkdown, {
            remarkPlugins: selectRemarkPlugins(mode, features, false, null),
            rehypePlugins: [
              ...((features & FEAT_HTML) !== 0 ? htmlPlugins : []),
              [anchors, { prefix: "doc", block: idx }],
            ],
            components: {
              img: ({ src, alt }) => {
                const resolved = resolveExternalImageUrl(src, mode);
                return resolved ? createElement("img", { src: resolved, alt: alt ?? "" }) : createElement("span", null, alt);
              },
              details: ({ children, node, open }) =>
                createElement(
                  "details",
                  { className: "md-details", open: Boolean(open) || undefined },
                  !hasSummaryChild(node as { children?: { type?: string; tagName?: string }[] })
                    ? createElement("summary", null, String(node?.properties?.dataTitle ?? "Details"))
                    : null,
                  children,
                ),
            },
            children: slice.text,
          }),
        );
      })
      .join("");
  };

  const detailsMd = "<details open>\n<summary><b>我必须有一台 Mac 才能用吗？</b></summary>\n\n不需要。\n\n- iPhone\n- Linux\n\n</details>\n\n下一段";
  const detailsHtml = renderSliced(detailsMd, "document");
  assert.equal((detailsHtml.match(/<summary>/g) ?? []).length, 1, "native <summary> must not duplicate fallback summary");
  assert.ok(detailsHtml.includes('class="md-details" open=""'), detailsHtml);
  assert.ok(detailsHtml.includes("<b>我必须有一台 Mac 才能用吗？</b>"), detailsHtml);
  assert.ok(detailsHtml.includes("<li>Linux</li>"), detailsHtml);

  const badgeMd = '![Release](https://img.shields.io/badge/release-v1-blue)';
  const chatImgHtml = renderSliced(badgeMd, "chat");
  const docImgHtml = renderSliced(badgeMd, "document");
  assert.ok(!chatImgHtml.includes("<img"), "chat mode never auto-fetches external images");
  assert.ok(chatImgHtml.includes("<span>Release</span>"), chatImgHtml);
  assert.ok(docImgHtml.includes('<img src="https://img.shields.io/badge/release-v1-blue"'), docImgHtml);

  const readmePath = join(import.meta.dirname, "../../../../../../../README.zh-CN.md");
  const readmeHtml = renderSliced(readFileSync(readmePath, "utf8"), "document");
  assert.ok(!readmeHtml.includes("&lt;details&gt;"), "README <details> should render as disclosure elements");
  assert.ok(!readmeHtml.includes("&lt;br&gt;"), "README <br> should render as line breaks");
  assert.ok(!readmeHtml.includes("&lt;p align="), "README <p align> should render as aligned paragraphs");
});
test("single-dollar inline math renders in prose and tables without breaking prices or shell vars", () => {
  const prose = render("假设单次运行真实通过概率为 $p$（例如 $p = 0.8$），同一道题独立跑 $k$ 次（例如 $k = 3$）：");
  assert.equal((prose.match(/class="katex"/g) ?? []).length, 4);
  assert.ok(!prose.includes("$p$"));
  assert.ok(!prose.includes("katex-error"));

  const table = render([
    "| 指标 | 数学含义 | 随 $k$ 增大怎么变 | $p=0.8, k=3$ 时的值 |",
    "|---|---|---|---|",
    "| `pass@k` | $k$ 次里至少成功 1 次的概率（约 $1 - (1-p)^k$） | 越来越高 | $1 - 0.2^3 = \\mathbf{99.2\\%}$ |",
    "| `pass^k` | 连续 $k$ 次 | 指数级暴跌 | $0.8^3 = \\mathbf{51.2%}$ |",
  ].join("\n"));
  assert.equal((table.match(/class="katex"/g) ?? []).length, 7);
  assert.ok(!table.includes("katex-error"), table);
  assert.ok(table.includes('<span class="mord mathbf">99.2%</span>'), table);
  assert.ok(table.includes('<span class="mord mathbf">51.2%</span>'), table);

  const mixed = render("Price $100 and $200, range $5-$10, ($10/$20), path $HOME/$USER, formula $x^2$, cash $\\$5$, escaped \\$p$, code `$q$`.");
  assert.equal((mixed.match(/class="katex"/g) ?? []).length, 2, mixed);
  for (const kept of ["$100 and $200", "$5-$10", "($10/$20)", "$HOME/$USER", "$p$", "<code>$q$</code>"]) {
    assert.ok(mixed.includes(kept), `${kept} in ${mixed}`);
  }

  assert.equal(hasMathSyntax("概率为 $p$（例如 $p = 0.8$）"), true);
  assert.equal(hasMathSyntax("$1 - 0.2^3 = \\mathbf{99.2\\%}$"), true);
  assert.equal(hasMathSyntax("Price $100 and $200, range $5-$10, path $HOME/$USER."), false);
  assert.equal(hasMathSyntax("plain text"), false);
});
test("CJK bold, italic, and strikethrough work adjacent to punctuation without relaxing underscores", () => {
  const shot = render("指出你在点金构建的**“独立冻结回放环境 + 确定性代码 Grader（`numeric_grounding`、`tool_protocol`、`side_effect_state`）”本质上就是一个生产级 Verifiable Reward RL 环境（Gym）**!");
  assert.ok(shot.includes("<strong>“独立冻结回放环境"), shot);
  assert.ok(shot.includes("环境（Gym）</strong>!"), shot);
  assert.ok(!shot.includes("**"), shot);
  assert.ok(!shot.includes("<em>"), shot);

  const cases = render("的**（括号）**和**「引号」**结束，v2**（推荐）**版本，的**`code`**的，的**$p=0.8$**的，的*“斜体”*的，的***“粗斜”***的，的~~“删除”~~的，约 ~100~ 保持原文。");
  assert.ok(cases.includes("的<strong>（括号）</strong>和<strong>「引号」</strong>结束"), cases);
  assert.ok(cases.includes("v2<strong>（推荐）</strong>版本"), cases);
  assert.ok(cases.includes("的<strong><code>code</code></strong>的"), cases);
  assert.ok(cases.includes('的<strong><span class="katex">'), cases);
  assert.ok(cases.includes("的<em>“斜体”</em>的"), cases);
  assert.ok(cases.includes("的<em><strong>“粗斜”</strong></em>的") || cases.includes("的<strong><em>“粗斜”</em></strong>的"), cases);
  assert.ok(cases.includes("的<del>“删除”</del>的"), cases);
  assert.ok(cases.includes("~100~"), cases);
  assert.ok(!cases.includes("**"), cases);

  const ascii = render('foo_bar_baz and a*"b"* and ** spaced **');
  assert.ok(!ascii.includes("<em>"), ascii);
  assert.ok(!ascii.includes("<strong>"), ascii);
});
