// Streaming Markdown sanitizer, LaTeX math placeholder lifter, and swift-cmark binary AST decoder
// producing nominal MdBlock / MdInlineRun structures for ArkUI MarkdownView.ets.

import {
  fileOfCode,
  fileOfLink,
  resolveDocPath,
  sameImagePath,
  sessionImageRef,
} from "./fileRefs.ts";

export interface MathSpan {
  tex: string;
  display: boolean;
}

export interface FileRefMark {
  path: string;
  line: number | null;
  endLine: number | null;
  code: boolean;
}

export interface MdInlineStyle {
  emph: boolean;
  strong: boolean;
  strike: boolean;
  code: boolean;
  mark: boolean;
  link: string | null;
  file: FileRefMark | null;
  math: MathSpan | null;
}

export interface MdInlineRun {
  text: string;
  style: MdInlineStyle;
}

export type MdCalloutKind = "Note" | "Tip" | "Important" | "Warning" | "Caution";

export interface MdImageItem {
  path: string;
  caption: string;
}

export interface MdListItem {
  checked: boolean | null;
  blocks: MdBlock[];
}

export type MdBlockKind =
  | "paragraph"
  | "heading"
  | "code"
  | "diagram"
  | "math"
  | "quote"
  | "callout"
  | "list"
  | "table"
  | "rule"
  | "details"
  | "images";

export interface MdBlock {
  kind: MdBlockKind;
  level: number;
  lang: string;
  text: string;
  runs: MdInlineRun[];
  ordered: boolean;
  start: number;
  items: MdListItem[];
  blocks: MdBlock[];
  callout: MdCalloutKind | null;
  head: MdInlineRun[][];
  rows: MdInlineRun[][][];
  align: Array<"l" | "c" | "r" | null>;
  open: boolean;
  summary: MdInlineRun[];
  images: MdImageItem[];
}

function emptyStyle(): MdInlineStyle {
  return {
    emph: false,
    strong: false,
    strike: false,
    code: false,
    mark: false,
    link: null,
    file: null,
    math: null,
  };
}

function baseBlock(kind: MdBlockKind): MdBlock {
  return {
    kind,
    level: 1,
    lang: "",
    text: "",
    runs: [],
    ordered: false,
    start: 1,
    items: [],
    blocks: [],
    callout: null,
    head: [],
    rows: [],
    align: [],
    open: false,
    summary: [],
    images: [],
  };
}

const MATH_TOKEN_PREFIX = "\ue000M";
const MATH_TOKEN_SUFFIX = "\ue001";
const MAX_MATH_LEN = 4096;

export interface LiftedMath {
  text: string;
  spans: MathSpan[];
}

/** Unwraps ````carousel ... <!-- slide --> ... ```` blocks so inner Markdown renders cleanly. */
export function unwrapCarousels(text: string): string {
  return text.replace(
    /^(`{4,})carousel[ \t]*\r?\n([\s\S]*?)^\1[ \t]*$/gm,
    (_m, _ticks: string, body: string) => body.replace(/^\s*<!--\s*slide\s*-->\s*$/gm, "\n---\n"),
  );
}

/** Sanitizes an in-flight streaming Markdown string: hides trailing incomplete GFM table rows and closes open fences. */
export function sanitizeStreamingMarkdown(raw: string, streaming: boolean): string {
  const text = unwrapCarousels(raw);
  if (!streaming) return text;
  const lines = text.split("\n");
  let inFence = false;
  let fenceMarker = "```";
  for (const line of lines) {
    const m = /^(\s*)(`{3,}|~{3,})/.exec(line);
    if (m) {
      if (!inFence) {
        inFence = true;
        fenceMarker = m[2];
      } else if (line.trimStart().startsWith(fenceMarker[0].repeat(fenceMarker.length))) {
        inFence = false;
      }
    }
  }
  if (inFence) {
    return `${text}\n${fenceMarker}`;
  }
  // Drop a trailing incomplete GFM table header/row line until newline completes it.
  const last = lines[lines.length - 1] ?? "";
  if (last.trimStart().startsWith("|") && !last.trimEnd().endsWith("|")) {
    return lines.slice(0, -1).join("\n");
  }
  return text;
}

/** Lifts `$$...$$`, `\[...\]`, `\(...\)`, and `$...$` outside code fences and inline code spans into PUA tokens. */
export function liftMath(src: string): LiftedMath {
  const spans: MathSpan[] = [];
  const put = (tex: string, display: boolean): string => {
    const trimmed = tex.trim();
    if (trimmed.length === 0 || trimmed.length > MAX_MATH_LEN) {
      return display ? `$$${tex}$$` : `$${tex}$`;
    }
    const idx = spans.length;
    spans.push({ tex: trimmed, display });
    const tok = `${MATH_TOKEN_PREFIX}${idx}${MATH_TOKEN_SUFFIX}`;
    return display ? `\n\n${tok}\n\n` : tok;
  };

  let out = "";
  let i = 0;
  let atLineStart = true;
  while (i < src.length) {
    // Fenced code blocks (` ``` ` or ` ~~~ `) at line start
    if (atLineStart) {
      const rest = src.slice(i);
      const fm = /^[ ]{0,3}(`{3,}|~{3,})[^\n]*\n/.exec(rest);
      if (fm) {
        const fence = fm[1];
        const closeRe = new RegExp(`\\n[ ]{0,3}${fence[0]}{${fence.length},}[ \\t]*(?:\\n|$)`);
        const afterOpen = i + fm[0].length;
        const cm = closeRe.exec(src.slice(afterOpen));
        const end = cm ? afterOpen + cm.index + cm[0].length : src.length;
        out += src.slice(i, end);
        i = end;
        atLineStart = true;
        continue;
      }
    }

    const ch = src[i];

    // Inline code spans (`...`)
    if (ch === "`") {
      let ticks = 1;
      while (i + ticks < src.length && src[i + ticks] === "`") ticks++;
      const delim = "`".repeat(ticks);
      const closeIdx = src.indexOf(delim, i + ticks);
      if (closeIdx >= 0) {
        const end = closeIdx + ticks;
        out += src.slice(i, end);
        atLineStart = src[end - 1] === "\n";
        i = end;
        continue;
      }
      out += delim;
      i += ticks;
      atLineStart = false;
      continue;
    }

    // Escaped character
    if (ch === "\\" && i + 1 < src.length) {
      const next = src[i + 1];
      if (next === "[") {
        const close = src.indexOf("\\]", i + 2);
        if (close >= 0) {
          out += put(src.slice(i + 2, close), true);
          i = close + 2;
          atLineStart = false;
          continue;
        }
      } else if (next === "(") {
        const close = src.indexOf("\\)", i + 2);
        if (close >= 0 && !src.slice(i + 2, close).includes("\n\n")) {
          out += put(src.slice(i + 2, close), false);
          i = close + 2;
          atLineStart = false;
          continue;
        }
      } else if (next === "$") {
        out += "\\$";
        i += 2;
        atLineStart = false;
        continue;
      }
    }

    // Display $$...$$ or inline $...$
    if (ch === "$") {
      if (i + 1 < src.length && src[i + 1] === "$") {
        const close = src.indexOf("$$", i + 2);
        if (close >= 0) {
          out += put(src.slice(i + 2, close), true);
          i = close + 2;
          atLineStart = false;
          continue;
        }
      } else {
        // Pandoc / GitHub inline math rule: opening $ not followed by space or standalone currency ($10, $19.99)
        const after = src[i + 1] ?? "";
        const isCurrencyPrefix = /^[0-9][0-9,.]*(?:\s|[.,;:!?)}\]]|$)/.test(src.slice(i + 1));
        if (!isCurrencyPrefix && after !== "" && after !== " " && after !== "\t" && after !== "\n" && after !== "\r") {
          let j = i + 1;
          let found = -1;
          while (j < src.length) {
            if (src[j] === "\n") break;
            if (src[j] === "\\" && j + 1 < src.length) {
              j += 2;
              continue;
            }
            if (src[j] === "$") {
              const prev = src[j - 1] ?? "";
              const follow = src[j + 1] ?? "";
              if (prev !== " " && prev !== "\t" && !/[0-9]/.test(follow)) {
                found = j;
              }
              break;
            }
            j++;
          }
          if (found > i + 1) {
            out += put(src.slice(i + 1, found), false);
            i = found + 1;
            atLineStart = false;
            continue;
          }
        }
      }
    }

    out += ch;
    atLineStart = ch === "\n";
    i++;
  }
  return { text: out, spans };
}

// Node kind constants matching apps/harmony/entry/src/main/cpp/markdown_napi.cpp
const K_BLOCK_QUOTE = 1;
const K_LIST = 2;
const K_CODE_BLOCK = 4;
const K_HTML_BLOCK = 5;
const K_PARAGRAPH = 6;
const K_HEADING = 7;
const K_THEMATIC_BREAK = 8;
const K_TEXT = 9;
const K_SOFTBREAK = 10;
const K_LINEBREAK = 11;
const K_CODE = 12;
const K_HTML_INLINE = 13;
const K_EMPH = 14;
const K_STRONG = 15;
const K_LINK = 16;
const K_IMAGE = 17;
const K_TABLE = 18;
const K_TABLE_HEADER = 19;
const K_TABLE_ROW = 20;
const K_STRIKETHROUGH = 22;

export interface RawCMarkNode {
  kind: number;
  a: number;
  b: number;
  literal: string | null;
  extra: string | null;
  extraBytes: Uint8Array | null;
  children: RawCMarkNode[];
}

export function decodeCMarkTree(ab: ArrayBuffer): RawCMarkNode | null {
  if (ab.byteLength < 24) return null;
  const dv = new DataView(ab);
  const bytes = new Uint8Array(ab);
  const dec = new TextDecoder("utf-8");
  let pos = 0;

  const read32 = (): number => {
    const v = dv.getInt32(pos, true);
    pos += 4;
    return v;
  };
  const readBytes = (): Uint8Array | null => {
    const n = read32();
    if (n < 0) return null;
    const slice = bytes.subarray(pos, pos + n);
    pos += n;
    return slice;
  };

  const readNode = (): RawCMarkNode => {
    const kind = read32();
    const a = read32();
    const b = read32();
    const litBytes = readBytes();
    const extBytes = readBytes();
    const kidsCount = read32();
    const children: RawCMarkNode[] = [];
    for (let i = 0; i < kidsCount; i++) {
      children.push(readNode());
    }
    return {
      kind,
      a,
      b,
      literal: litBytes ? dec.decode(litBytes) : null,
      extra: extBytes && kind !== K_TABLE ? dec.decode(extBytes) : null,
      extraBytes: kind === K_TABLE ? extBytes : null,
      children,
    };
  };

  return readNode();
}

const TOKEN_RE = /\ue000M(\d+)\ue001/g;

function expandMathInRuns(runs: readonly MdInlineRun[], spans: readonly MathSpan[]): MdInlineRun[] {
  if (spans.length === 0) return [...runs];
  const out: MdInlineRun[] = [];
  for (const run of runs) {
    if (!run.text.includes(MATH_TOKEN_PREFIX)) {
      out.push(run);
      continue;
    }
    const re = new RegExp(TOKEN_RE.source, "g");
    let pos = 0;
    let m: RegExpExecArray | null;
    while ((m = re.exec(run.text)) !== null) {
      if (m.index > pos) {
        out.push({ text: run.text.slice(pos, m.index), style: run.style });
      }
      const idx = Number.parseInt(m[1], 10);
      const span = spans[idx];
      if (span) {
        out.push({
          text: span.tex,
          style: { ...run.style, math: span },
        });
      }
      pos = m.index + m[0].length;
    }
    if (pos < run.text.length) {
      out.push({ text: run.text.slice(pos), style: run.style });
    }
  }
  return out;
}

function runsText(runs: readonly MdInlineRun[]): string {
  return runs.map((r) => r.text).join("");
}

function trimRuns(runs: readonly MdInlineRun[]): MdInlineRun[] {
  if (runs.length === 0) return [];
  const copy = runs.map((r) => ({ text: r.text, style: r.style }));
  while (copy.length > 0 && copy[0].style.math === null) {
    copy[0].text = copy[0].text.replace(/^\s+/, "");
    if (copy[0].text.length === 0) copy.shift();
    else break;
  }
  while (copy.length > 0 && copy[copy.length - 1].style.math === null) {
    const last = copy[copy.length - 1];
    last.text = last.text.replace(/\s+$/, "");
    if (last.text.length === 0) copy.pop();
    else break;
  }
  return copy;
}

const CALLOUT_HEAD = /^\[!(NOTE|TIP|IMPORTANT|WARNING|CAUTION)\](?:[ \t]+|\n|$)/i;

function toCalloutKind(raw: string): MdCalloutKind {
  switch (raw.toUpperCase()) {
    case "TIP":
      return "Tip";
    case "IMPORTANT":
      return "Important";
    case "WARNING":
      return "Warning";
    case "CAUTION":
      return "Caution";
    default:
      return "Note";
  }
}

export function buildMarkdownBlocks(
  rawText: string,
  parseFn: (utf8: Uint8Array) => ArrayBuffer,
  options: { streaming?: boolean; basePath?: string } = {},
): MdBlock[] {
  const sanitized = sanitizeStreamingMarkdown(rawText, options.streaming === true);
  const lifted = liftMath(sanitized);
  const utf8 = new TextEncoder().encode(lifted.text);
  const tree = decodeCMarkTree(parseFn(utf8));
  if (!tree) return [];
  const basePath = options.basePath ?? "";

  const collectInlines = (node: RawCMarkNode, style: MdInlineStyle, imagesOut: MdImageItem[]): MdInlineRun[] => {
    const out: MdInlineRun[] = [];
    for (const child of node.children) {
      switch (child.kind) {
        case K_TEXT:
          if (child.literal && child.literal.length > 0) {
            out.push({ text: child.literal, style });
          }
          break;
        case K_SOFTBREAK:
        case K_LINEBREAK:
          out.push({ text: "\n", style });
          break;
        case K_CODE: {
          const lit = child.literal ?? "";
          const fRef = fileOfCode(lit);
          const file: FileRefMark | null = fRef
            ? {
                path: resolveDocPath(basePath, fRef.path),
                line: fRef.line ?? null,
                endLine: fRef.endLine ?? null,
                code: true,
              }
            : null;
          out.push({ text: lit, style: { ...style, code: true, file } });
          break;
        }
        case K_EMPH:
          out.push(...collectInlines(child, { ...style, emph: true }, imagesOut));
          break;
        case K_STRONG:
          out.push(...collectInlines(child, { ...style, strong: true }, imagesOut));
          break;
        case K_STRIKETHROUGH:
          out.push(...collectInlines(child, { ...style, strike: true }, imagesOut));
          break;
        case K_LINK: {
          const href = child.extra ?? "";
          const fRef = fileOfLink(href, true);
          const file: FileRefMark | null = fRef
            ? {
                path: resolveDocPath(basePath, fRef.path),
                line: fRef.line ?? null,
                endLine: fRef.endLine ?? null,
                code: false,
              }
            : null;
          const webLink = /^https?:\/\//i.test(href) ? href : null;
          out.push(...collectInlines(child, { ...style, link: webLink, file }, imagesOut));
          break;
        }
        case K_IMAGE: {
          const src = child.extra ?? "";
          const imgPath = sessionImageRef(src);
          const caption = runsText(collectInlines(child, style, imagesOut)).trim();
          if (imgPath) {
            const resolved = resolveDocPath(basePath, imgPath);
            if (!imagesOut.some((it) => sameImagePath(it.path, resolved))) {
              imagesOut.push({ path: resolved, caption });
            }
          } else if (src.length > 0) {
            imagesOut.push({ path: src, caption });
          }
          break;
        }
        case K_HTML_INLINE: {
          const tag = (child.literal ?? "").trim().toLowerCase();
          if (tag === "<br>" || tag === "<br/>" || tag === "<br />") {
            out.push({ text: "\n", style });
          }
          break;
        }
        default:
          out.push(...collectInlines(child, style, imagesOut));
          break;
      }
    }
    return expandMathInRuns(out, lifted.spans);
  };

  const convertChildren = (nodes: readonly RawCMarkNode[]): MdBlock[] => {
    const blocks: MdBlock[] = [];
    for (const n of nodes) {
      switch (n.kind) {
        case K_PARAGRAPH: {
          const imgs: MdImageItem[] = [];
          const runs = trimRuns(collectInlines(n, emptyStyle(), imgs));
          // Pure display-math paragraph becomes a dedicated math block
          if (runs.length === 1 && runs[0].style.math?.display === true) {
            const b = baseBlock("math");
            b.text = runs[0].style.math.tex;
            blocks.push(b);
          } else if (runs.length > 0) {
            // Split paragraph if display math tokens landed inside a multi-line paragraph
            let cur: MdInlineRun[] = [];
            const flushPara = () => {
              const tr = trimRuns(cur);
              if (tr.length > 0) {
                const pb = baseBlock("paragraph");
                pb.runs = tr;
                pb.text = runsText(tr);
                blocks.push(pb);
              }
              cur = [];
            };
            for (const r of runs) {
              if (r.style.math?.display === true) {
                flushPara();
                const mb = baseBlock("math");
                mb.text = r.style.math.tex;
                blocks.push(mb);
              } else {
                cur.push(r);
              }
            }
            flushPara();
          }
          if (imgs.length > 0) {
            const ib = baseBlock("images");
            ib.images = imgs;
            blocks.push(ib);
          }
          break;
        }
        case K_HEADING: {
          const imgs: MdImageItem[] = [];
          const runs = trimRuns(collectInlines(n, emptyStyle(), imgs));
          const b = baseBlock("heading");
          b.level = Math.max(1, Math.min(6, n.a));
          b.runs = runs;
          b.text = runsText(runs);
          blocks.push(b);
          break;
        }
        case K_CODE_BLOCK: {
          const fence = (n.extra ?? "").trim();
          const lang = (fence.split(/\s+/)[0] ?? "").trim();
          const code = (n.literal ?? "").replace(/\n$/, "");
          if (lang.toLowerCase() === "mermaid") {
            const db = baseBlock("diagram");
            db.lang = "mermaid";
            db.text = code;
            blocks.push(db);
          } else {
            const cb = baseBlock("code");
            cb.lang = lang;
            cb.text = code;
            blocks.push(cb);
          }
          break;
        }
        case K_BLOCK_QUOTE: {
          const inner = convertChildren(n.children);
          const first = inner[0];
          const m = first && first.kind === "paragraph" ? CALLOUT_HEAD.exec(first.text) : null;
          if (m && first) {
            const kind = toCalloutKind(m[1]);
            let dropLen = m[0].length;
            const slicedRuns: MdInlineRun[] = [];
            for (const run of first.runs) {
              if (dropLen >= run.text.length && run.style.math === null) {
                dropLen -= run.text.length;
                continue;
              }
              if (dropLen > 0 && run.style.math === null) {
                slicedRuns.push({ text: run.text.slice(dropLen), style: run.style });
                dropLen = 0;
              } else {
                slicedRuns.push(run);
              }
            }
            const trimmedRuns = trimRuns(slicedRuns);
            const restBlocks = inner.slice(1);
            if (trimmedRuns.length > 0) {
              const p = baseBlock("paragraph");
              p.runs = trimmedRuns;
              p.text = runsText(trimmedRuns);
              restBlocks.unshift(p);
            }
            const call = baseBlock("callout");
            call.callout = kind;
            call.blocks = restBlocks;
            blocks.push(call);
          } else {
            const qb = baseBlock("quote");
            qb.blocks = inner;
            blocks.push(qb);
          }
          break;
        }
        case K_LIST: {
          const lb = baseBlock("list");
          lb.ordered = n.a === 1;
          lb.start = n.a === 1 && n.b > 0 ? n.b : 1;
          lb.items = n.children.map((itemNode) => ({
            checked: itemNode.a < 0 ? null : itemNode.a === 1,
            blocks: convertChildren(itemNode.children),
          }));
          blocks.push(lb);
          break;
        }
        case K_TABLE: {
          const headNode = n.children.find((c) => c.kind === K_TABLE_HEADER);
          const head: MdInlineRun[][] = (headNode?.children ?? []).map((cell) =>
            trimRuns(collectInlines(cell, emptyStyle(), [])),
          );
          const cols = head.length;
          const rows: MdInlineRun[][][] = n.children
            .filter((c) => c.kind === K_TABLE_ROW)
            .map((rowNode) => {
              const cells = rowNode.children.map((cell) => trimRuns(collectInlines(cell, emptyStyle(), [])));
              while (cells.length < cols) cells.push([]);
              return cells.slice(0, cols);
            });
          const align: Array<"l" | "c" | "r" | null> = [];
          for (let i = 0; i < cols; i++) {
            const ch = n.extraBytes && i < n.extraBytes.length ? String.fromCharCode(n.extraBytes[i]) : "";
            align.push(ch === "l" || ch === "c" || ch === "r" ? ch : null);
          }
          const tb = baseBlock("table");
          tb.head = head;
          tb.rows = rows;
          tb.align = align;
          blocks.push(tb);
          break;
        }
        case K_THEMATIC_BREAK:
          blocks.push(baseBlock("rule"));
          break;
        case K_HTML_BLOCK: {
          const raw = (n.literal ?? "").trim();
          if (/^<hr\b[^>]*\/?>$/i.test(raw)) {
            blocks.push(baseBlock("rule"));
          } else if (raw.length > 0 && !/^<!--[\s\S]*-->$/.test(raw)) {
            const stripped = raw.replace(/<[^>]+>/g, "").trim();
            if (stripped.length > 0) {
              const pb = baseBlock("paragraph");
              pb.text = stripped;
              pb.runs = [{ text: stripped, style: emptyStyle() }];
              blocks.push(pb);
            }
          }
          break;
        }
        default:
          break;
      }
    }
    return blocks;
  };

  return convertChildren(tree.children);
}
