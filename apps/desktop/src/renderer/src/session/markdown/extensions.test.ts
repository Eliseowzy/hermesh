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
import { texMath } from "./tex.ts";
import { contentExtensions, anchors, hasSummaryChild, htmlPlugins, resolveExternalImageUrl } from "./plugins.ts";
const render = (text: string) => renderToStaticMarkup(createElement(ReactMarkdown, {
  remarkPlugins: [[math, { singleDollarTextMath: false }], texMath, directive, gfm, contentExtensions],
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
test("math syntax stays literal inside code and escaped backslashes", () => {
  const html = render('`\\(x\\)`\n\n```text\n\\[x\\]\n```\n\n\\\\(literal\\\\)');
  assert.ok(!html.includes('class="katex"'));
  assert.ok(html.includes('\\(x\\)'));
});
test("large formulas fall back to code before KaTeX", () => {
  for (const source of ['$$\n' + 'x'.repeat(5001) + '\n$$', '```math\n' + 'x'.repeat(5001) + '\n```']) assert.ok(!render(source).includes('class="katex"'));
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
