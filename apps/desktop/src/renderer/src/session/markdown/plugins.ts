import rehypeRaw from "rehype-raw";
import rehypeSanitize, { defaultSchema, type Options as SanitizeOptions } from "rehype-sanitize";
import type { PluggableList } from "unified";
import type { Root, RootContent } from "mdast";
import type { Root as HtmlRoot, Element, RootContent as HtmlContent } from "hast";

type Node = Root | RootContent;
function walk(node: Node, fn: (node: Node) => void) {
  fn(node);
  if ("children" in node) for (const child of node.children) walk(child as Node, fn);
}

type Positioned = { type: string; position?: { start: { offset?: number }; end: { offset?: number } } };

/** Fixed components only; directives never enable arbitrary HTML or scripts. */
export function contentExtensions() {
  return (tree: Root, file: { value?: unknown }) => walk(tree, (node) => {
    // Only `:::details` means something here: `:name` and `::name` stay as written, so
    // "19:56" or "3:2" keep what follows the colon.
    if ("children" in node && typeof file.value === "string") {
      const source = file.value;
      node.children = node.children.map((child) => {
        const { type, position } = child as unknown as Positioned;
        const [start, end] = [position?.start.offset, position?.end.offset];
        if ((type !== "textDirective" && type !== "leafDirective") || start === undefined || end === undefined) return child;
        const text = { type: "text", value: source.slice(start, end) };
        return (type === "textDirective" ? text : { type: "paragraph", children: [text] }) as RootContent;
      }) as typeof node.children;
    }
    if (node.type === "blockquote") {
      const first = node.children[0];
      const text = first?.type === "paragraph" ? first.children[0] : undefined;
      const mark = text?.type === "text" ? /^\[!(NOTE|TIP|IMPORTANT|WARNING|CAUTION)\](?:[ \t]+|\n|$)/i.exec(text.value) : null;
      if (mark && text?.type === "text") {
        const rest = text.value.slice(mark[0].length);
        if (rest.length > 0 || (first?.type === "paragraph" && first.children.length > 1) || node.children.length > 1) {
          text.value = rest;
          node.data = { ...node.data, hProperties: { className: ["md-callout"], "data-kind": mark[1]!.toLowerCase() } };
        }
      }
    }
    const directive = node as unknown as { type: string; name: string; attributes?: Record<string, string>; data?: Record<string, unknown> };
    if (directive.type === "containerDirective" && directive.name === "details") {
      directive.data = { hName: "details", hProperties: { "data-title": directive.attributes?.title ?? "" } };
    }
    // KaTeX is bounded before it gets to expand any input.
    const math = node as unknown as { type: string; value?: string; lang?: string; data?: unknown };
    if ((math.type === "math" || math.type === "inlineMath" || (math.type === "code" && math.lang === "math")) && (math.value?.length ?? 0) > 5000) {
      math.type = math.type === "inlineMath" ? "inlineCode" : "code";
      delete math.data;
      math.lang = "latex";
    }
  });
}

const ALLOWED_HTML_TAGS = [...(defaultSchema.tagNames ?? []), "mark", "u", "abbr"];

const KNOWN_HTML_TAGS = new Set([
  ...ALLOWED_HTML_TAGS,
  "script", "style", "iframe", "frame", "frameset", "object", "embed", "applet",
  "form", "button", "select", "option", "optgroup", "textarea", "label", "fieldset", "legend", "datalist", "output",
  "meta", "link", "base", "head", "html", "body", "title", "noscript", "template", "slot", "portal",
  "svg", "math", "canvas", "audio", "video", "track", "map", "area", "dialog", "menu",
  "article", "aside", "footer", "header", "hgroup", "main", "nav", "search", "figure", "figcaption", "address",
  "center", "font", "small", "big", "cite", "dfn", "time", "data", "wbr", "bdi", "bdo",
  "colgroup", "col", "caption", "meter", "progress", "marquee", "blink",
]);

const rawTagRE = /<!--[\s\S]*?-->|<(\/?)([A-Za-z][A-Za-z0-9:-]*)(\s[^<>]*|\s*\/?)>/g;

/**
 * Keeps non-HTML angle-bracket tokens in prose (`Vec<User>`, `git checkout <branch>`, `<task>`)
 * literal as text while letting real HTML tags and comments pass through to `rehype-raw` + `rehype-sanitize`.
 */
export function escapeUnknownRawTags(raw: string): string {
  if (!raw.includes("<")) return raw;
  return raw.replace(rawTagRE, (full, slash: string | undefined, name: string | undefined, rest: string | undefined) => {
    if (!name) return full; // HTML comment `<!-- ... -->`
    if (KNOWN_HTML_TAGS.has(name.toLowerCase())) return full;
    return `&lt;${slash ?? ""}${name}${rest ?? ""}&gt;`;
  });
}

export function rehypeGuardRaw() {
  const visitRaw = (node: HtmlRoot | Element) => {
    for (const child of node.children as HtmlContent[]) {
      if (child.type === "raw" && typeof child.value === "string") {
        child.value = escapeUnknownRawTags(child.value);
      } else if (child.type === "element") {
        visitRaw(child);
      }
    }
  };
  return (tree: HtmlRoot) => visitRaw(tree);
}

export const gfmSanitizeSchema: SanitizeOptions = {
  ...defaultSchema,
  // `anchors` namespaces every element ID per message (`${prefix}-${id}`), preventing DOM clobbering
  // without doubling `remark-rehype`'s own `user-content-` footnote prefix.
  clobberPrefix: "",
  tagNames: ALLOWED_HTML_TAGS,
  attributes: {
    ...defaultSchema.attributes,
    "*": (defaultSchema.attributes?.["*"] ?? []).filter((attr) => attr !== "vAlign"),
    blockquote: [...(defaultSchema.attributes?.blockquote ?? []), ["className", "md-callout"], "dataKind"],
    details: [...(defaultSchema.attributes?.details ?? []), "dataTitle"],
    code: [["className", /^language-|^math-inline$|^math-display$/]],
  },
  protocols: {
    ...defaultSchema.protocols,
    href: [...(defaultSchema.protocols?.href ?? []), "file", "herdoc"],
    src: [...(defaultSchema.protocols?.src ?? []), "file"],
  },
};

export const htmlPlugins: PluggableList = [rehypeGuardRaw, rehypeRaw, [rehypeSanitize, gfmSanitizeSchema]];

const httpsImageRE = /^https:\/\//i;

export function hasSummaryChild(node: { children?: { type?: string; tagName?: string }[] } | undefined): boolean {
  return node?.children?.some((c) => c.type === "element" && c.tagName === "summary") ?? false;
}

export function resolveExternalImageUrl(rawTarget: string | undefined, mode: "chat" | "document" | "compact"): string | null {
  const target = (rawTarget ?? "").trim().split(/\s+/)[0] ?? "";
  return mode === "document" && httpsImageRE.test(target) ? target : null;
}

const textOf = (node: Element | HtmlRoot | { type: string; value?: string }): string =>
  "children" in node ? node.children.map((c) => textOf(c as Element)).join("") : ("value" in node ? node.value ?? "" : "");
export const slug = (text: string) => text.toLowerCase().trim().replace(/[^\p{L}\p{N}\s_-]/gu, "").replace(/\s+/g, "-");

/** Namespace footnotes/heading IDs per message, including every backreference. */
export function anchors(options: { prefix: string; block: number }) {
  return (tree: HtmlRoot) => {
    let heading = 0;
    const visit = (node: HtmlRoot | Element) => {
      if (node.type === "element") {
        const p = node.properties;
        if (typeof p.id === "string") {
          if (!p["data-heading"]) p["data-heading"] = p.id;
          p.id = `${options.prefix}-${p.id}`;
        }
        if (typeof p.href === "string" && p.href.startsWith("#user-content-")) p.href = `#${options.prefix}-${p.href.slice(1)}`;
        if (Array.isArray(p.ariaDescribedBy)) p.ariaDescribedBy = p.ariaDescribedBy.map((id) => `${options.prefix}-${id}`);
        if (/^h[1-6]$/.test(node.tagName) && !p.id) {
          p["data-heading"] = slug(textOf(node));
          p.id = `${options.prefix}-h-${options.block}-${heading++}`;
          p.tabIndex = -1;
        }
      }
      for (const child of node.children) if (child.type === "element") visit(child);
    };
    visit(tree);
  };
}
