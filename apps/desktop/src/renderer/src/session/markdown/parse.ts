import { unified } from "unified";
import remarkParse from "remark-parse";
import remarkGfm from "remark-gfm";
import remarkMath from "remark-math";
import remarkDirective from "remark-directive";
import { resolveDocPath, sameImagePath, sessionImageRef } from "@hermesh/her-client";
import { texMath } from "./tex.ts";

export type ReplyImageItem = { path: string; caption: string };
export type ReplyImages = { explicit: string[]; gallery: ReplyImageItem[] };

export const FEAT_MATH = 1 << 0;
export const FEAT_DIRECTIVE = 1 << 1;
export const FEAT_CALLOUT = 1 << 2;
export const FEAT_IMAGE_OR_LINK = 1 << 3;
export const FEAT_GIT_CANDIDATE = 1 << 4;
export const FEAT_HTML = 1 << 5;

/** Fast O(N) C++ substring gate so plain prose skips unused tokenizers, AST walks, and regex scans. */
export function sliceFeatures(text: string): number {
  let mask = 0;
  if (
    text.includes("$$") ||
    text.includes("\\(") ||
    text.includes("\\[") ||
    ((text.includes("```") || text.includes("~~~")) && /(?:`{3,}|~{3,})\s*math\b/.test(text))
  ) {
    mask |= FEAT_MATH;
  }
  if (text.includes(":::")) mask |= FEAT_DIRECTIVE;
  if (text.includes("[!")) mask |= FEAT_CALLOUT;
  if (text.includes("](")) mask |= FEAT_IMAGE_OR_LINK;
  if (
    text.includes("#") ||
    text.includes("/pull/") ||
    text.includes("/tree/") ||
    text.includes("/commit/") ||
    text.includes("/compare/")
  ) {
    mask |= FEAT_GIT_CANDIDATE;
  }
  if (text.includes("<") && /<!--|<\/?[A-Za-z]/.test(text)) mask |= FEAT_HTML;
  return mask;
}

// Fast GFM-only parser for the ~98% of blocks without math or container directives;
// full grammar parser when math or `:::` directives appear.
const plainParser = unified().use(remarkParse).use(remarkGfm, { singleTilde: false });
const richParser = unified()
  .use(remarkParse)
  .use(remarkGfm, { singleTilde: false })
  .use(remarkMath, { singleDollarTextMath: false })
  .use(remarkDirective)
  .use(texMath);

const pickParser = (text: string) =>
  (sliceFeatures(text) & (FEAT_MATH | FEAT_DIRECTIVE)) !== 0 ? richParser : plainParser;

export type MarkdownSlice = { id: number; text: string; pending: boolean };

export type SliceMeta = {
  basePath: string;
  features: number;
  pureImage: { items: ReplyImageItem[]; fromList: boolean } | null;
  images: ReplyImages;
};

const EMPTY_IMAGES: ReplyImages = { explicit: [], gallery: [] };
const sliceMetaMap = new WeakMap<MarkdownSlice, SliceMeta>();

export function getSliceMeta(slice: MarkdownSlice, basePath = ""): SliceMeta {
  if (!slice.pending) {
    const cached = sliceMetaMap.get(slice);
    if (cached && cached.basePath === basePath) return cached;
  }
  const features = sliceFeatures(slice.text);
  const hasLinksOrImages = (features & FEAT_IMAGE_OR_LINK) !== 0;
  const meta: SliceMeta = {
    basePath,
    features,
    pureImage: !slice.pending && hasLinksOrImages ? extractPureImageSlice(slice.text, basePath) : null,
    images: hasLinksOrImages ? scanReplyImages(slice.text, basePath) : EMPTY_IMAGES,
  };
  if (!slice.pending) sliceMetaMap.set(slice, meta);
  return meta;
}

export type PreparedSessionBlocks = {
  replyImages: ReplyImages | null;
  explicitKey: string;
  blockAllowedLinks: string[];
  entries: (
    | { kind: "block"; block: MarkdownSlice; idx: number; features: number }
    | { kind: "images"; id: number; raw: string }
  )[];
};

/**
 * Aggregates image gallery claims and pure-image carousels from cached per-slice metadata,
 * keeping per-wave streaming work O(blocks) instead of re-running regexes over the whole reply.
 */
export function prepareSessionBlocks(
  blocks: readonly MarkdownSlice[],
  inSession: boolean,
  basePath = "",
): PreparedSessionBlocks {
  if (!inSession) {
    return {
      replyImages: null,
      explicitKey: "",
      blockAllowedLinks: blocks.map(() => ""),
      entries: blocks.map((block, idx) => ({
        kind: "block" as const,
        block,
        idx,
        features: getSliceMeta(block, basePath).features,
      })),
    };
  }

  const metas = blocks.map((b) => getSliceMeta(b, basePath));
  const explicit: string[] = [];
  const gallery: ReplyImageItem[] = [];

  for (const m of metas) {
    for (const e of m.images.explicit) {
      if (!explicit.some((p) => sameImagePath(p, e))) explicit.push(e);
    }
  }
  for (const m of metas) {
    for (const g of m.images.gallery) {
      const isExplicit = m.images.explicit.some((p) => sameImagePath(p, g.path));
      if (!isExplicit && explicit.some((p) => sameImagePath(p, g.path))) continue;
      if (gallery.some((x) => sameImagePath(x.path, g.path))) continue;
      gallery.push(g);
    }
  }

  const claimed = [...explicit];
  const blockAllowedLinks = blocks.map((b, idx) => {
    if (b.pending) return "";
    const local = metas[idx]!.images;
    if (local.gallery.length === 0) return "";
    const allowed: string[] = [];
    for (const g of local.gallery) {
      if (local.explicit.some((e) => sameImagePath(e, g.path))) continue;
      if (claimed.some((c) => sameImagePath(c, g.path))) continue;
      claimed.push(g.path);
      allowed.push(g.path);
    }
    return allowed.join("\0");
  });

  const entries: PreparedSessionBlocks["entries"] = [];
  let i = 0;
  while (i < blocks.length) {
    const cur = blocks[i]!;
    const curMeta = metas[i]!;
    const firstPure = !cur.pending ? curMeta.pureImage : null;
    if (!firstPure) {
      entries.push({ kind: "block", block: cur, idx: i, features: curMeta.features });
      i++;
      continue;
    }
    const merged: ReplyImageItem[] = [...firstPure.items];
    let j = i + 1;
    while (j < blocks.length && !blocks[j]!.pending) {
      const nextPure = metas[j]!.pureImage;
      if (!nextPure) break;
      for (const it of nextPure.items) {
        if (!merged.some((x) => sameImagePath(x.path, it.path))) merged.push(it);
      }
      j++;
    }
    const span = j - i;
    if (span >= 2 || (firstPure.fromList && merged.length >= 2)) {
      entries.push({ kind: "images", id: cur.id, raw: JSON.stringify({ items: merged, fromLinks: false }) });
    } else {
      entries.push({ kind: "block", block: cur, idx: i, features: curMeta.features });
    }
    i = j;
  }

  return {
    replyImages: { explicit, gallery },
    explicitKey: explicit.join("\0"),
    blockAllowedLinks,
    entries,
  };
}

// A definition, not a use, is what ties blocks together: `[a]` or `arr[0]` means
// nothing across blocks until `[a]: url` or `[^a]: note` exists. Every finished block
// is then parsed again together, however far above the definition it sits.
const definition = /^[\s>]*(?:(?:[-+*]|\d+[.)])\s+)?\[[^\]\n]+\]:/;
const fenceLine = /^ {0,3}(`{3,}|~{3,})(.*)$/;
const BLOCK_HTML_CONTAINERS = new Set(["details", "table", "blockquote", "div", "ul", "ol", "dl", "section"]);
const htmlContainerTagRE = /<!--[\s\S]*?-->|<(\/?)([A-Za-z][A-Za-z0-9:-]*)\b[^<>]*?(\/?)>/g;

type ParsedChild = ReturnType<typeof plainParser.parse>["children"][number];

function updateHtmlContainerStack(node: { type: string; value?: string; children?: unknown[] }, stack: string[]) {
  if (node.type === "code" || node.type === "inlineCode") return;
  if (node.type === "html" && typeof node.value === "string") {
    htmlContainerTagRE.lastIndex = 0;
    let m: RegExpExecArray | null;
    while ((m = htmlContainerTagRE.exec(node.value)) !== null) {
      const name = m[2]?.toLowerCase();
      if (!name || !BLOCK_HTML_CONTAINERS.has(name) || m[3] === "/") continue;
      if (m[1] === "/") {
        const idx = stack.lastIndexOf(name);
        if (idx >= 0) stack.splice(idx, 1);
      } else {
        stack.push(name);
      }
    }
    return;
  }
  if (Array.isArray(node.children)) {
    for (const child of node.children) {
      updateHtmlContainerStack(child as { type: string; value?: string; children?: unknown[] }, stack);
    }
  }
}

/** Keeps multi-block HTML containers (e.g. `<details>...\n\nprose\n\n</details>`) inside one slice. */
function groupSliceNodes(nodes: ParsedChild[]): { start: number }[] {
  if (nodes.length <= 1) return nodes.map((n) => ({ start: n.position!.start.offset! }));
  const groups: { start: number }[] = [];
  const stack: string[] = [];
  for (const node of nodes) {
    if (stack.length === 0) groups.push({ start: node.position!.start.offset! });
    updateHtmlContainerStack(node as unknown as { type: string; value?: string; children?: unknown[] }, stack);
  }
  return groups;
}

export function createMarkdownSlices() {
  let previous = "";
  let prefix: MarkdownSlice[] = [];
  let offset = 0;
  // Incremental line-by-line definition scanner state across streaming prefixes.
  let defFound = false;
  let defCommittedTo = 0;
  let defFence = "";

  function checkDefinitionsIncremental(text: string): boolean {
    if (defFound) return true;
    if (!text.includes("]:", defCommittedTo)) {
      // Advance committed line cursor up to the last complete newline if no fences changed?
      // Wait: fences CAN open/close on lines without "]:", so advance line-by-line cleanly!
    }
    let pos = defCommittedTo;
    let fence = defFence;
    while (pos < text.length) {
      const nl = text.indexOf("\n", pos);
      const complete = nl >= 0;
      const lineEnd = complete ? nl : text.length;
      const line = text.slice(pos, lineEnd);
      const marker = fenceLine.exec(line);
      if (marker && !fence && !(marker[1]![0] === "`" && marker[2]!.includes("`"))) {
        fence = marker[1]!;
      } else if (fence) {
        if (marker && marker[1]![0] === fence[0] && marker[1]!.length >= fence.length && !marker[2]!.trim()) {
          fence = "";
        }
      } else if (line.includes("]:") && definition.test(line)) {
        if (complete) defFound = true;
        return true;
      }
      if (!complete) break;
      pos = nl + 1;
      defCommittedTo = pos;
      defFence = fence;
    }
    return false;
  }

  return (text: string, streaming: boolean): MarkdownSlice[] => {
    if (!text.startsWith(previous)) {
      prefix = [];
      offset = 0;
      defFound = false;
      defCommittedTo = 0;
      defFence = "";
    }
    previous = text;
    if (checkDefinitionsIncremental(text)) {
      prefix = [];
      offset = 0;
      return [{ id: 0, text, pending: streaming }];
    }
    const tail = text.slice(offset);
    const groups = groupSliceNodes(pickParser(tail).parse(tail).children);
    // Retain two AST groups for lookbehind: an arriving "2" is initially a
    // paragraph, but "2. next" can still join the preceding loose list.
    const keepFrom = Math.max(0, groups.length - 2);
    const boundary = keepFrom ? groups[keepFrom]!.start : 0;
    const slices = groups.map((group, i) => {
      const start = i === 0 ? 0 : group.start;
      const end = groups[i + 1]?.start ?? tail.length;
      return { id: offset + start, text: tail.slice(start, end), pending: streaming && i === groups.length - 1 };
    });
    prefix = [...prefix, ...slices.slice(0, keepFrom).map((slice) => ({ ...slice, pending: false }))];
    offset += boundary;
    return [...prefix, ...slices.slice(keepFrom)];
  };
}

/** Only suppress a provisional table outside a fenced block. Escaped pipes and
 * pipes in inline code belong to a cell, not to the column count. Until its
 * delimiter row is whole a table is a paragraph's last lines, its header and the
 * part of that row written: those lines, each starting with a pipe, wait. */
export function pendingText(text: string): string {
  if (!text.includes("|")) return text;
  const nodes = pickParser(text).parse(text).children;
  const last = nodes.at(-1);
  if (last?.type !== "paragraph") return text;
  const start = last.position!.start.offset!;
  const lines = text.slice(start).split("\n");
  const end = lines.at(-1) === "" ? lines.length - 1 : lines.length;
  let cut = end;
  while (cut > 0 && /^\s*\|/.test(lines[cut - 1])) cut--;
  if (cut === end) return text;
  const cutLines = lines.slice(0, cut);
  return cut === 0 ? text.slice(0, start) : text.slice(0, start) + cutLines.join("\n");
}

const standaloneImage = /^!\[(?:[^\[\]\n]|\[[^\[\]\n]*\])*\]\((?:<[^>\n]+>|(?:[^()\n]|\([^()\n]*\))+)\)$/;
const localDestPrefix = /^(?:\/|~\/|\.\.?\/|file:\/\/|[A-Za-z]:[\\/])/i;
const spacedLocalDestHint = /\][(]\s*(?:\/|~\/|\.\.?\/|file:\/\/|[A-Za-z]:[\\/])[^)\n]* /i;

function findClosingParen(line: string, start: number): number {
  let depth = 1;
  for (let j = start; j < line.length; j++) {
    if (line[j] === "(") depth++;
    else if (line[j] === ")") {
      depth--;
      if (depth === 0) return j;
    }
  }
  return -1;
}

function encodeLocalLinkSpaces(line: string): string {
  if (!line.includes("](") || !line.includes(" ")) return line;
  let out = "";
  let i = 0;
  while (i < line.length) {
    if (line[i] === "`") {
      let ticks = 1;
      while (i + ticks < line.length && line[i + ticks] === "`") ticks++;
      const fence = line.slice(i, i + ticks);
      const close = line.indexOf(fence, i + ticks);
      if (close >= 0) {
        out += line.slice(i, close + ticks);
        i = close + ticks;
        continue;
      }
    }
    if (line[i] === "]" && line[i + 1] === "(") {
      const close = findClosingParen(line, i + 2);
      if (close > i + 2) {
        const dest = line.slice(i + 2, close);
        const trimmed = dest.trim();
        if (trimmed.includes(" ") && !trimmed.startsWith("<") && localDestPrefix.test(trimmed) && !/\s+["']/.test(trimmed)) {
          out += `](${trimmed.replace(/ /g, "%20")})`;
          i = close + 1;
          continue;
        }
      }
    }
    out += line[i]!;
    i++;
  }
  return out;
}

function splitCarouselSlides(lines: string[]): string[] {
  const slides: string[][] = [[]];
  let inner = "";
  for (const line of lines) {
    const m = fenceLine.exec(line);
    if (m && !inner && !(m[1]![0] === "`" && m[2]!.includes("`"))) {
      inner = m[1]!;
      slides[slides.length - 1]!.push(line);
      continue;
    }
    if (inner) {
      if (m && m[1]![0] === inner[0] && m[1]!.length >= inner.length && !m[2]!.trim()) inner = "";
      slides[slides.length - 1]!.push(line);
      continue;
    }
    const parts = line.split(/<!--\s*slide\s*-->/i);
    if (parts.length > 1) {
      slides[slides.length - 1]!.push(encodeLocalLinkSpaces(parts[0]!));
      for (let i = 1; i < parts.length; i++) slides.push([encodeLocalLinkSpaces(parts[i]!)]);
      continue;
    }
    slides[slides.length - 1]!.push(encodeLocalLinkSpaces(line));
  }
  return slides.map((s) => s.join("\n").trim()).filter(Boolean);
}

/**
 * Unwraps Antigravity ````carousel ... <!-- slide --> ... ```` blocks into standard Markdown
 * and percent-encodes unescaped spaces in local file/image destinations (e.g. `Application Support`):
 * pure-image slides merge into one paragraph so Hermesh renders them as an inline horizontal
 * carousel strip + Lightbox; mixed code/prose slides separate with horizontal rules.
 */
export function unwrapCarousels(text: string): string {
  if (!/carousel/i.test(text) && !spacedLocalDestHint.test(text)) return text;
  const lines = text.split("\n");
  const out: string[] = [];
  let outer = "";
  let carouselFence = "";
  let buf: string[] = [];

  const flushCarousel = () => {
    const slides = splitCarouselSlides(buf);
    buf = [];
    if (slides.length === 0) return;
    const allImages = slides.every((s) =>
      s.split("\n").map((l) => l.trim()).filter(Boolean).every((l) => standaloneImage.test(l)),
    );
    if (allImages) {
      const imgs = slides.flatMap((s) => s.split("\n").map((l) => l.trim()).filter(Boolean));
      out.push(imgs.join("\n"));
    } else {
      out.push(slides.join("\n\n---\n\n"));
    }
  };

  for (const line of lines) {
    const m = fenceLine.exec(line);
    if (carouselFence) {
      if (m && m[1]![0] === carouselFence[0] && m[1]!.length >= carouselFence.length && !m[2]!.trim()) {
        carouselFence = "";
        flushCarousel();
      } else {
        buf.push(line);
      }
      continue;
    }
    if (outer) {
      if (m && m[1]![0] === outer[0] && m[1]!.length >= outer.length && !m[2]!.trim()) outer = "";
      out.push(line);
      continue;
    }
    if (m && !(m[1]![0] === "`" && m[2]!.includes("`"))) {
      if (m[2]!.trim().toLowerCase() === "carousel") {
        carouselFence = m[1]!;
        buf = [];
        continue;
      }
      outer = m[1]!;
      out.push(line);
      continue;
    }
    out.push(encodeLocalLinkSpaces(line));
  }
  if (carouselFence) flushCarousel();
  return out.join("\n");
}

function cleanImageDest(dest: string): string {
  let raw = dest.trim();
  if (raw.startsWith("<") && raw.includes(">")) raw = raw.slice(1, raw.indexOf(">"));
  else {
    const titleIdx = raw.search(/\s+["']/);
    if (titleIdx > 0) raw = raw.slice(0, titleIdx);
  }
  return raw;
}

const inlineLinkOrImg = /(!?)\[((?:[^\[\]\n]|\[[^\[\]\n]*\])*)\]\((<[^>\n]+>|(?:[^()\n]|\([^()\n]*\))+)\)/g;
const standaloneBangImg = /^!\[((?:[^\[\]\n]|\[[^\[\]\n]*\])*)\]\((<[^>\n]+>|(?:[^()\n]|\([^()\n]*\))+)\)$/;
const plainListItem = /^ {0,3}(?:[-+*]|\d+[.)])\s+(?!\[[ xX]\]\s)(.+)$/;

/**
 * Recognizes a settled Markdown slice consisting solely of standalone local session images
 * (either image-only lines or a plain bullet/numbered list of standalone session images)
 * so consecutive blank-line-separated image blocks merge cleanly with zero false positives.
 */
export function extractPureImageSlice(text: string, basePath = ""): { items: ReplyImageItem[]; fromList: boolean } | null {
  if (!text.includes("![")) return null;
  const nonEmpty = text.split("\n").filter((l) => l.trim() !== "");
  if (nonEmpty.length === 0) return null;
  let fromList: boolean | null = null;
  const items: ReplyImageItem[] = [];
  for (const line of nonEmpty) {
    if (/^(?: {4,}|\t)/.test(line)) return null;
    const listMatch = plainListItem.exec(line);
    const isList = listMatch !== null;
    if (fromList !== null && fromList !== isList) return null;
    fromList = isList;
    const candidate = (listMatch ? listMatch[1]! : line).trim();
    const imgMatch = standaloneBangImg.exec(candidate);
    if (!imgMatch) return null;
    const rawPath = sessionImageRef(cleanImageDest(imgMatch[2]!));
    if (!rawPath) return null;
    const path = resolveDocPath(basePath, rawPath);
    if (!items.some((x) => sameImagePath(x.path, path))) {
      items.push({ path, caption: imgMatch[1]!.trim() });
    }
  }
  return items.length > 0 && fromList !== null ? { items, fromList } : null;
}

export const TALL_STAGE_RATIO = 1.05;
export const ULTRA_LONG_RATIO = 0.38;

/**
 * True when a decoded image is portrait, tall, or near-square (`width / height <= 1.05`),
 * so 3+ multi-image groups switch from a single-slide wide stage to an equal-height multi-card strip.
 */
export function isTallStageImage(width: number, height: number): boolean {
  return width > 0 && height > 0 && width / height <= TALL_STAGE_RATIO;
}

/**
 * True when a decoded image is an ultra-long scroll capture (`width / height < 0.38`),
 * warranting a readable width floor, top-aligned first-screen crop, and subtle badge inline.
 */
export function isUltraLongImage(width: number, height: number): boolean {
  return width > 0 && height > 0 && width / height < ULTRA_LONG_RATIO;
}

/**
 * Extracts a concise 2–12 char editorial label from an image caption for typographic index chips
 * (e.g. `"0 · 现状对照：桌面端..."` → `"现状对照"`, `"方案 A（默认收起）：..."` → `"方案 A"`),
 * returning `""` when the caption carries no distinct title beyond the filename.
 */
export function shortImageTag(caption: string, fileName: string): string {
  const trimmed = caption.trim();
  if (!trimmed || trimmed.toLowerCase() === fileName.trim().toLowerCase()) return "";
  let head = trimmed.split(/\s*(?:[：:—–]| - )\s*/)[0]!.trim();
  head = head.replace(/^(?:第\s*\d+\s*[张页步帧]?|0?\d+\s*[.、·\-:])\s*/u, "").trim();
  if (head.length > 11) {
    const stripped = head.replace(/\s*(?:（[^）]*）|\([^)]*\)|\[[^\]]*\])\s*$/g, "").trim();
    if (stripped.length >= 2) head = stripped;
  }
  if (head.length > 12) return `${head.slice(0, 11).trimEnd()}…`;
  return head;
}

/**
 * Scans settled Markdown text (skipping fenced and inline code) to find `![alt](src)` explicit
 * images and ordered unique gallery items so `[label](path)` never duplicates `![alt](path)`.
 */
export function scanReplyImages(text: string, basePath = ""): ReplyImages {
  if (!text.includes("](")) return EMPTY_IMAGES;
  const stripped = text
    .replace(/^(?:`{3,}|~{3,})[\s\S]*?^(?:`{3,}|~{3,})/gm, "")
    .replace(/`[^`\n]+`/g, "");
  const found: { bang: boolean; label: string; path: string }[] = [];
  const re = new RegExp(inlineLinkOrImg.source, "g");
  let m: RegExpExecArray | null;
  while ((m = re.exec(stripped)) !== null) {
    const raw = cleanImageDest(m[3]!);
    const rawPath = sessionImageRef(raw);
    const path = rawPath ? resolveDocPath(basePath, rawPath) : null;
    if (path) found.push({ bang: m[1] === "!", label: m[2]!.trim(), path });
  }
  if (found.length === 0) return EMPTY_IMAGES;
  const explicit: string[] = [];
  for (const f of found) {
    if (f.bang && !explicit.some((p) => sameImagePath(p, f.path))) explicit.push(f.path);
  }
  const gallery: ReplyImageItem[] = [];
  for (const f of found) {
    if (!f.bang && explicit.some((p) => sameImagePath(p, f.path))) continue;
    if (gallery.some((g) => sameImagePath(g.path, f.path))) continue;
    gallery.push({ path: f.path, caption: f.label });
  }
  return { explicit, gallery };
}
