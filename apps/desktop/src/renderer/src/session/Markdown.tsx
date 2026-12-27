import { PdfCitation } from "../PdfChat";
import { citation } from "../pdfContext";
import { Component, createContext, lazy, memo, Suspense, useContext, useEffect, useId, useMemo, useRef, useState, type ReactNode } from "react";
import { useTranslation } from "react-i18next";
import ReactMarkdown, { type Components } from "react-markdown";
import remend from "remend";
import type { PluggableList } from "unified";
import type { Root as HtmlRoot, Element as HtmlElement, RootContent as HtmlContent } from "hast";
import { fileOfLink, fileView, isSessionImage, resolveDocPath, sameImagePath, sessionImageRef } from "@hermesh/her-client";
import { FileContentKind } from "@hermesh/proto/session";
import { sessions } from "../api";
import {
  createMarkdownSlices,
  FEAT_HTML,
  FEAT_IMAGE_OR_LINK,
  FEAT_MATH,
  pendingText,
  prepareSessionBlocks,
  unwrapCarousels,
} from "./markdown/parse";
import { selectRemarkPlugins, type GitAutolinkContext } from "./markdown/entities";
import { anchors, hasSummaryChild, htmlPlugins, resolveExternalImageUrl } from "./markdown/plugins";
import { silkWipe, useStreamText, type SilkWipeState } from "./markdown/stream";
import { MarkdownTable } from "./markdown/Table";
import { CodeBlock, InlineCode, Link } from "./content";
import { FilesHomeContext, FilesRunContext } from "./files/files";
import { ReplyImagesContext, useSessionImage, type ReplyImageItem } from "./files/images";
import { SessionImageSlot } from "./files/InlineImages";
import { knownGitHubHosts } from "./githubRefs";
import { DraftContext, GitMarkdownContext, StreamContext } from "./scope";

export { GitMarkdownContext };

const MermaidBlock = lazy(() => import("./markdown/Mermaid"));
const SourceContext = createContext("");
const BasePathContext = createContext("");
const ModeContext = createContext<"chat" | "document" | "compact">("chat");

type MarkdownProps = { text: string; streaming?: boolean; mode?: "chat" | "document" | "compact"; basePath?: string };

/**
 * An agent's reply or document as GitHub Flavored Markdown with safe GFM HTML, formulas, diagrams,
 * callouts and footnotes, rendered as React elements (non-HTML `<Type>` stays text, external images
 * load in document preview while replies keep them as alt text).
 * One component tree throughout streaming and completion: AST-aware slices keep settled blocks
 * memoized, and the block still being written is closed (remend) so nothing shows as raw Markdown
 * on its way (docs/reply-streaming.md); document-scoped references take the whole-document path.
 */
export function Markdown({ text, streaming = false, mode = "chat", basePath = "" }: MarkdownProps) {
  // Splitting into blocks parses too, outside every block's own boundary: failing there must not take the window down.
  return (
    <div className="md sel-text" data-mode={mode}>
      <RenderBoundary source={text}>
        <MarkdownBlocks text={text} streaming={streaming} mode={mode} basePath={basePath} />
      </RenderBoundary>
    </div>
  );
}

function MarkdownBlocks({ text, streaming, mode, basePath }: Required<MarkdownProps>) {
  const { t } = useTranslation("session");
  const footnoteLabel = t("markdown.footnotes");
  const footnoteBackLabel = t("markdown.backToReference");
  const prefix = useId();
  const home = useContext(FilesHomeContext);
  const gitCtx = useContext(GitMarkdownContext);
  const fallbackLearnedRef = useRef<Map<number, string> | null>(null);
  const effectiveGitCtx = useMemo<GitAutolinkContext | null>(() => {
    if (gitCtx) return gitCtx;
    if (mode !== "chat") return null;
    if (!fallbackLearnedRef.current) fallbackLearnedRef.current = new Map();
    return {
      host: "github.com",
      knownHosts: knownGitHubHosts(),
      learnedPrs: fallbackLearnedRef.current,
    };
  }, [gitCtx, mode]);
  const inSession = Boolean(home) && (mode === "chat" || mode === "document");
  const normalized = useMemo(() => unwrapCarousels(text), [text]);
  const { shown, animate } = useStreamText(normalized, streaming);
  const split = useRef(createMarkdownSlices());
  const blocks = useMemo(() => split.current(shown, streaming), [shown, streaming]);
  const prepared = useMemo(
    () => prepareSessionBlocks(blocks, inSession, basePath),
    [blocks, inSession, basePath],
  );

  return (
    <StreamContext.Provider value={animate}>
      <ModeContext.Provider value={mode}>
        <BasePathContext.Provider value={basePath}>
          <ReplyImagesContext.Provider value={prepared.replyImages}>
            {prepared.entries.map((entry) =>
              entry.kind === "images" ? (
                <SessionImageSlot key={`imgs:${entry.id}`} raw={entry.raw} />
              ) : (
                <Block
                  key={entry.block.id}
                  text={entry.block.text}
                  pending={entry.block.pending}
                  features={entry.features}
                  animate={animate}
                  prefix={prefix}
                  offset={entry.block.id}
                  mode={mode}
                  inSession={inSession}
                  basePath={basePath}
                  explicitKey={prepared.explicitKey}
                  allowedLinksKey={prepared.blockAllowedLinks[entry.idx] ?? ""}
                  gitCtx={effectiveGitCtx}
                  footnoteLabel={footnoteLabel}
                  footnoteBackLabel={footnoteBackLabel}
                />
              ),
            )}
          </ReplyImagesContext.Provider>
        </BasePathContext.Provider>
      </ModeContext.Provider>
    </StreamContext.Provider>
  );
}

export function DraftMarkdown({ text }: { text: string }) {
  return <Markdown text={text} streaming />;
}

const Block = memo(function Block({
  text,
  pending,
  features,
  animate,
  prefix,
  offset,
  mode,
  inSession,
  basePath,
  explicitKey,
  allowedLinksKey,
  gitCtx,
  footnoteLabel,
  footnoteBackLabel,
}: {
  text: string;
  pending: boolean;
  features: number;
  animate: boolean;
  prefix: string;
  offset: number;
  mode: string;
  inSession: boolean;
  basePath: string;
  explicitKey: string;
  allowedLinksKey: string;
  gitCtx: GitAutolinkContext | null;
  footnoteLabel: string;
  footnoteBackLabel: string;
}) {
  const [mathPlugin, setMathPlugin] = useState<PluggableList>([]);
  const [, setSettled] = useState(0);
  const wipeState = useRef<SilkWipeState>({ seen: animate ? 0 : Infinity, waves: [] });
  if (!animate && wipeState.current.waves.length === 0) {
    wipeState.current.seen = Infinity;
  }
  const hasMath = (features & FEAT_MATH) !== 0;
  useEffect(() => {
    if (!hasMath) return;
    let live = true;
    Promise.all([import("rehype-katex"), import("katex/dist/katex.min.css")])
      .then(([module]) => {
        if (live) setMathPlugin([[module.default, { output: "htmlAndMathml", throwOnError: false, strict: "ignore", trust: false, maxExpand: 1000, maxSize: 20, errorColor: "inherit" }]]);
      })
      .catch(() => {});
    return () => {
      live = false;
    };
  }, [hasMath]);
  const shown = pending ? remend(pendingText(text), { linkMode: "text-only", katex: hasMath }) : text;
  const remarkPlugins = useMemo(
    () => selectRemarkPlugins(mode, features, pending, gitCtx),
    [mode, features, pending, gitCtx],
  );
  const hasHtml = (features & FEAT_HTML) !== 0;
  const rehypePlugins: PluggableList = [
    ...(hasHtml ? htmlPlugins : []),
    ...mathPlugin,
    [anchors, { prefix, block: offset }],
  ];
  if (inSession && (features & (FEAT_IMAGE_OR_LINK | FEAT_HTML)) !== 0) {
    rehypePlugins.push([rehypeSessionImages, { pending, explicitKey, allowedLinksKey, basePath }]);
  }
  if (animate || wipeState.current.waves.length > 0) rehypePlugins.push([silkWipe, { state: wipeState.current }]);
  useEffect(() => {
    const waves = wipeState.current.waves;
    if (waves.length === 0) return;
    const latest = waves[waves.length - 1]!.until;
    const wait = Math.max(16, latest - performance.now() + 24);
    const timer = setTimeout(() => {
      wipeState.current.waves = [];
      setSettled((n) => n + 1);
    }, wait);
    return () => clearTimeout(timer);
  }, [shown, animate]);
  return (
    <DraftContext.Provider value={pending}>
      <SourceContext.Provider value={text}>
        <RenderBoundary source={text}>
          <ReactMarkdown
            remarkPlugins={remarkPlugins}
            rehypePlugins={rehypePlugins}
            components={components}
            urlTransform={asWritten}
            remarkRehypeOptions={{ footnoteLabel, footnoteBackLabel }}
          >
            {shown}
          </ReactMarkdown>
        </RenderBoundary>
      </SourceContext.Provider>
    </DraftContext.Provider>
  );
});

/** A block that fails to render shows its source instead, until its source changes. */
class RenderBoundary extends Component<{ source: string; children: ReactNode }, { failed: boolean }> {
  override state = { failed: false };
  static getDerivedStateFromError() {
    return { failed: true };
  }
  override componentDidUpdate(previous: { source: string }) {
    if (this.state.failed && previous.source !== this.props.source) this.setState({ failed: false });
  }
  override render() {
    return this.state.failed ? <pre>{this.props.source}</pre> : this.props.children;
  }
}

const web = /^https?:\/\//i;

/** Targets as written: non-http targets stay intact for Link to inspect; only http and https ever become real links. */
const asWritten = (url: string) => url;

type HNode = { type: string; tagName?: string; value?: string; properties?: Record<string, unknown>; children?: HNode[] };
const textOf = (n: HNode): string => (n.type === "text" ? (n.value ?? "") : (n.children ?? []).map(textOf).join(""));

/** A `pre`'s code: its language (from `language-*`) and text. */
function codeOf(pre: HNode | undefined): { lang: string; text: string } | null {
  const code = pre?.children?.find((c) => c.type === "element" && c.tagName === "code");
  if (!code) return null;
  const names = code.properties?.className;
  const lang = (Array.isArray(names) ? names : [names]).map((c) => /^language-(\S+)/.exec(String(c ?? ""))?.[1]).find(Boolean) ?? "";
  return { lang, text: textOf(code).replace(/\n$/, "") };
}

const components: Components = {
  a: ({ href, children, node, ...props }) => {
    const cite = citation(href);
    if (cite) return <PdfCitation {...cite}>{children}</PdfCitation>;
    if (href?.startsWith("#")) return <Anchor href={href} {...props}>{children}</Anchor>;
    return <DocAwareLink href={href}>{children}</DocAwareLink>;
  },
  img: ({ src, alt, width, height }) => <MarkdownImage src={src} alt={alt} width={width} height={height} />,
  source: ({ srcSet, media }) => <MarkdownSource srcSet={srcSet} media={media} />,
  div: ({ node, children, ...props }) => {
    const raw = (node?.properties as Record<string, unknown> | undefined)?.["data-simg"] ?? (props as Record<string, unknown>)["data-simg"];
    if (typeof raw === "string") return <SessionImageSlot raw={raw} />;
    return <div {...props}>{children}</div>;
  },
  // Inline code only: a block's is drawn by its `pre`, coloured when it names its language.
  code: ({ children }) => <InlineCode>{children}</InlineCode>,
  pre: ({ node, children }) => {
    const code = codeOf(node as HNode | undefined);
    if (code?.lang.toLowerCase() === "mermaid") return <Suspense fallback={<CodeBlock lang="mermaid" text={code.text} />}><MermaidBlock text={code.text} /></Suspense>;
    return code ? <CodeBlock lang={code.lang} text={code.text} /> : <pre>{children}</pre>;
  },
  table: ({ children, node }) => <Table sourceStart={node?.position?.start.offset} sourceEnd={node?.position?.end.offset}>{children}</Table>,
  details: ({ children, node, open }) => {
    const hasSummary = hasSummaryChild(node as HNode | undefined);
    const title = String(node?.properties?.dataTitle ?? node?.properties?.["data-title"] ?? "");
    return <Disclosure title={title} hasSummary={hasSummary} open={Boolean(open)}>{children}</Disclosure>;
  },
};

// Legacy chatText + documentPlugins/plugins replaced by single-pass selectRemarkPlugins in ./markdown/entities.ts.

function makeImageSlot(items: ReplyImageItem[], fromLinks: boolean): HtmlElement {
  return {
    type: "element",
    tagName: "div",
    properties: { "data-simg": JSON.stringify({ items, fromLinks }) },
    children: [],
  };
}

function isIgnorableInline(n: HtmlContent): boolean {
  if (n.type === "text") return n.value.trim() === "";
  return n.type === "element" && n.tagName === "br";
}

function trimBr(nodes: HtmlContent[]): HtmlContent[] {
  let start = 0;
  let end = nodes.length;
  while (start < end && isIgnorableInline(nodes[start]!)) start++;
  while (end > start && isIgnorableInline(nodes[end - 1]!)) end--;
  return nodes.slice(start, end);
}

function DocAwareLink({ href, children }: { href?: string; children?: ReactNode }) {
  const basePath = useContext(BasePathContext);
  const resolved = href && basePath && !web.test(href) && !href.startsWith("#") && !/^[A-Za-z][A-Za-z0-9+.-]*:/.test(href)
    ? resolveDocPath(basePath, href)
    : href;
  return <Link href={resolved}>{children}</Link>;
}

function parseExplicitSlot(node: HtmlContent | undefined): ReplyImageItem[] | null {
  if (!node || node.type !== "element" || node.tagName !== "div") return null;
  const raw = node.properties?.["data-simg"];
  if (typeof raw !== "string") return null;
  try {
    const parsed = JSON.parse(raw) as { items?: ReplyImageItem[]; fromLinks?: boolean };
    if (parsed.fromLinks || !Array.isArray(parsed.items) || parsed.items.length === 0) return null;
    return parsed.items;
  } catch {
    return null;
  }
}

function pushOrMergeSlot(list: HtmlContent[], items: ReplyImageItem[], fromLinks: boolean) {
  if (!fromLinks) {
    const prev = parseExplicitSlot(list.at(-1));
    if (prev) {
      const merged = [...prev];
      for (const it of items) {
        if (!merged.some((x) => sameImagePath(x.path, it.path))) merged.push(it);
      }
      list[list.length - 1] = makeImageSlot(merged, false);
      return;
    }
  }
  list.push(makeImageSlot(items, fromLinks));
}

function extractPureListSlotItems(listEl: HtmlElement): ReplyImageItem[] | null {
  const items: ReplyImageItem[] = [];
  for (const child of listEl.children as HtmlContent[]) {
    if (child.type === "text" && child.value.trim() === "") continue;
    if (child.type !== "element" || child.tagName !== "li") return null;
    const cls = child.properties?.className;
    const clsList = Array.isArray(cls) ? cls.map(String) : cls ? [String(cls)] : [];
    if (clsList.includes("task-list-item")) return null;
    const nonEmpty = trimBr(child.children as HtmlContent[]);
    if (nonEmpty.length !== 1) return null;
    const slotItems = parseExplicitSlot(nonEmpty[0]);
    if (!slotItems) return null;
    for (const it of slotItems) {
      if (!items.some((x) => sameImagePath(x.path, it.path))) items.push(it);
    }
  }
  return items.length >= 2 ? items : null;
}

/**
 * Lifts session `![alt](path)` images out of `<p>` into block-level `<SessionImageSlot>` cards,
 * merges consecutive standalone image blocks / pure-image lists, and attaches deduplicated
 * `[label](path.png)` image strips below their enclosing block.
 */
function rehypeSessionImages(opts: { pending: boolean; explicitKey: string; allowedLinksKey: string; basePath: string }) {
  const explicit = opts.explicitKey ? opts.explicitKey.split("\0") : [];
  const allowedLinks = opts.allowedLinksKey ? opts.allowedLinksKey.split("\0") : [];
  return (tree: HtmlRoot) => {
    const claimed = [...explicit];
    const transformChildren = (parent: HtmlRoot | HtmlElement, topLevel: boolean) => {
      const next: HtmlContent[] = [];
      for (const child of parent.children as HtmlContent[]) {
        if (child.type === "text" && child.value.trim() === "" && parseExplicitSlot(next.at(-1))) {
          continue;
        }
        if (child.type !== "element") {
          next.push(child);
          continue;
        }
        if (child.tagName === "p") {
          const parts: HtmlContent[] = [];
          let proseBuf: HtmlContent[] = [];
          let imgBuf: ReplyImageItem[] = [];
          const flushProse = () => {
            const trimmed = trimBr(proseBuf);
            proseBuf = [];
            if (trimmed.length > 0) parts.push({ ...child, children: trimmed as HtmlElement["children"] });
          };
          const flushImgs = () => {
            if (imgBuf.length > 0) {
              parts.push(makeImageSlot(imgBuf, false));
              imgBuf = [];
            }
          };
          for (const inl of child.children as HtmlContent[]) {
            if (
              inl.type === "element" &&
              inl.tagName === "img" &&
              inl.properties?.width === undefined &&
              inl.properties?.height === undefined
            ) {
              const src = String(inl.properties?.src ?? "");
              const alt = String(inl.properties?.alt ?? "").trim();
              const rawPath = sessionImageRef(src);
              const path = rawPath ? resolveDocPath(opts.basePath, rawPath) : null;
              if (path) {
                flushProse();
                if (!imgBuf.some((x) => sameImagePath(x.path, path))) imgBuf.push({ path, caption: alt });
                continue;
              }
            }
            if (imgBuf.length > 0 && isIgnorableInline(inl)) continue;
            flushImgs();
            proseBuf.push(inl);
          }
          flushImgs();
          flushProse();
          for (const part of parts) {
            const slotItems = !opts.pending ? parseExplicitSlot(part) : null;
            if (slotItems) pushOrMergeSlot(next, slotItems, false);
            else next.push(part);
          }
          if (topLevel && !opts.pending && allowedLinks.length > 0) {
            const linked = collectLinkedImages(child, allowedLinks, claimed, opts.basePath);
            if (linked.length > 0) next.push(makeImageSlot(linked, true));
          }
          continue;
        }
        if (child.tagName === "ul" || child.tagName === "ol" || child.tagName === "blockquote") {
          const linked = topLevel && !opts.pending && allowedLinks.length > 0 ? collectLinkedImages(child, allowedLinks, claimed, opts.basePath) : [];
          transformChildren(child, false);
          const pureListItems = !opts.pending && (child.tagName === "ul" || child.tagName === "ol") && linked.length === 0
            ? extractPureListSlotItems(child)
            : null;
          if (pureListItems) {
            pushOrMergeSlot(next, pureListItems, false);
          } else {
            next.push(child);
          }
          if (linked.length > 0) next.push(makeImageSlot(linked, true));
          continue;
        }
        next.push(child);
      }
      parent.children = next as typeof parent.children;
    };
    transformChildren(tree, true);
  };
}

function collectLinkedImages(node: HtmlElement, allowedLinks: string[], claimed: string[], basePath: string): ReplyImageItem[] {
  const out: ReplyImageItem[] = [];
  const walk = (el: HtmlContent) => {
    if (el.type !== "element" || el.tagName === "code" || el.tagName === "pre") return;
    if (el.tagName === "a") {
      const href = String(el.properties?.href ?? "");
      const rawPath = sessionImageRef(href);
      const path = rawPath ? resolveDocPath(basePath, rawPath) : null;
      if (
        path &&
        allowedLinks.some((a) => sameImagePath(a, path)) &&
        !claimed.some((c) => sameImagePath(c, path)) &&
        !out.some((o) => sameImagePath(o.path, path))
      ) {
        claimed.push(path);
        out.push({ path, caption: textOf(el as unknown as HNode).trim() });
      }
      return;
    }
    for (const c of el.children as HtmlContent[]) walk(c);
  };
  walk(node);
  return out;
}

const httpsURL = /^https:\/\//i;
const svgBlobCache = new Map<string, string>();

function useResolvedAssetUrl(rawTarget: string | undefined): string | null {
  const mode = useContext(ModeContext);
  const basePath = useContext(BasePathContext);
  const home = useContext(FilesHomeContext);
  const run = useContext(FilesRunContext);
  const draft = useContext(DraftContext);
  const target = (rawTarget ?? "").trim().split(/\s+/)[0] ?? "";
  const externalHttps = resolveExternalImageUrl(target, mode);
  const isHttps = httpsURL.test(target);
  const ref = !isHttps && target ? fileOfLink(target, true) : null;
  const view = ref ? fileView(ref.path) : null;
  const fullPath = ref && (view === "image" || view === "svg") ? resolveDocPath(basePath, ref.path) : "";
  const isRaster = Boolean(fullPath && home && !draft && view === "image" && isSessionImage(fullPath));
  const rasterState = useSessionImage(
    isRaster && home ? { session: home.session, run, path: fullPath } : null,
    isRaster,
    home?.online !== false,
  );
  const svgKey = !isRaster && fullPath && home && !draft ? `${home.session}\0${run}\0${fullPath}` : "";
  const [svgUrl, setSvgUrl] = useState<string | null>(() => (svgKey ? (svgBlobCache.get(svgKey) ?? null) : null));

  useEffect(() => {
    if (!svgKey || !home) {
      setSvgUrl(null);
      return;
    }
    const cached = svgBlobCache.get(svgKey);
    if (cached) {
      setSvgUrl(cached);
      return;
    }
    let live = true;
    sessions
      .readFile({ sessionId: home.session, runId: run, path: fullPath })
      .then((res) => {
        let blob: Blob | null = null;
        if (res.kind === FileContentKind.IMAGE && res.image.length > 0) {
          blob = new Blob([res.image as BlobPart], { type: res.mimeType || "image/png" });
        } else if (view === "svg" && res.text) {
          blob = new Blob([res.text], { type: "image/svg+xml" });
        }
        if (!blob) return;
        const url = URL.createObjectURL(blob);
        if (svgBlobCache.size >= 64) {
          const oldest = svgBlobCache.keys().next().value;
          if (oldest !== undefined) {
            const oldUrl = svgBlobCache.get(oldest);
            svgBlobCache.delete(oldest);
            if (oldUrl) URL.revokeObjectURL(oldUrl);
          }
        }
        svgBlobCache.set(svgKey, url);
        if (live) setSvgUrl(url);
      })
      .catch(() => {});
    return () => {
      live = false;
    };
  }, [svgKey, home, run, fullPath, view]);

  if (isHttps) return externalHttps;
  if (isRaster) return rasterState?.status === "ready" ? rasterState.url : null;
  if (svgKey) return svgUrl;
  return null;
}

function MarkdownImage({
  src,
  alt,
  width,
  height,
}: {
  src?: string;
  alt?: string;
  width?: string | number;
  height?: string | number;
}) {
  const resolved = useResolvedAssetUrl(src);
  if (!resolved) return <span>{alt}</span>;
  return <img src={resolved} alt={alt ?? ""} width={width} height={height} loading="lazy" referrerPolicy="no-referrer" draggable={false} />;
}

function MarkdownSource({ srcSet, media }: { srcSet?: string; media?: string }) {
  const resolved = useResolvedAssetUrl(srcSet);
  if (!resolved) return null;
  return <source srcSet={resolved} media={media} />;
}

function Table({ children, sourceStart, sourceEnd }: { children: ReactNode; sourceStart?: number; sourceEnd?: number }) {
  const source = useContext(SourceContext);
  const mode = useContext(ModeContext);
  return <MarkdownTable source={source.slice(sourceStart, sourceEnd)} clip={mode === "chat"}>{children}</MarkdownTable>;
}

function Disclosure({ title, hasSummary, open, children }: { title: string; hasSummary: boolean; open: boolean; children: ReactNode }) {
  const { t } = useTranslation("session");
  return (
    <details className="md-details" open={open || undefined}>
      {!hasSummary && <summary>{title || t("markdown.details")}</summary>}
      {children}
    </details>
  );
}

/** A link within the reply (a footnote, a heading): it scrolls there, opening what folds it. */
function Anchor({ href, children, ...props }: { href: string; children?: ReactNode } & React.AnchorHTMLAttributes<HTMLAnchorElement>) {
  const draft = useContext(DraftContext);
  return (
    <a
      {...props}
      href={draft ? undefined : href}
      onClick={(e) => {
        e.preventDefault();
        if (draft) return;
        const root = e.currentTarget.closest(".md");
        let id = href.slice(1);
        try {
          id = decodeURIComponent(id);
        } catch {
          /* literal fragment */
        }
        const target = root?.querySelector<HTMLElement>(`[id="${CSS.escape(id)}"], [data-heading="${CSS.escape(id)}"]`);
        if (!target) return;
        for (let parent = target.parentElement; parent && parent !== root; parent = parent.parentElement) if (parent instanceof HTMLDetailsElement) parent.open = true;
        target.scrollIntoView({ block: "center", behavior: matchMedia("(prefers-reduced-motion: reduce)").matches ? "instant" : "smooth" });
        target.tabIndex = -1;
        target.focus({ preventScroll: true });
      }}
    >
      {children}
    </a>
  );
}
