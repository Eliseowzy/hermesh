import remarkDirective from "remark-directive";
import remarkGfm from "remark-gfm";
import remarkMath from "remark-math";
import type { PluggableList } from "unified";
import { FEAT_CALLOUT, FEAT_DIRECTIVE, FEAT_GIT_CANDIDATE, FEAT_MATH } from "./parse.ts";
import { texMath } from "./tex.ts";
import { cjkFriendly } from "./cjk.ts";

// Unified single-pass Remark AST entity & block extension router.
// Uses a flat structural AST node type (matching Markdown.tsx) so TypeScript never
// expands recursive mdast unions against unified's variadic Plugin overloads.

export type GitAutolinkContext = {
  repoUrl?: string;
  repoSlug?: string;
  host?: string;
  knownHosts?: ReadonlySet<string>;
  learnedPrs?: Map<number, string>;
};

export type EntityRouterOptions = {
  chatMode: boolean;
  features: number;
  pending?: boolean;
  git?: GitAutolinkContext | null;
};

type MdNode = {
  type: string;
  value?: string;
  url?: string;
  lang?: string;
  name?: string;
  attributes?: Record<string, string>;
  data?: Record<string, unknown>;
  position?: { start: { offset?: number }; end: { offset?: number } };
  children?: MdNode[];
};

const webScheme = /^https?:\/\//i;
const wideChar = /[\u1100-\u11ff\u3000-\u318f\u3400-\u9fff\uac00-\ud7af\uff00-\uffef]/;
const calloutMark = /^\[!(NOTE|TIP|IMPORTANT|WARNING|CAUTION)\](?:[ \t]+|\n|$)/i;

const prUrlInLinkRE = /^https:\/\/([A-Za-z0-9.-]+)\/([A-Za-z0-9_.-]+)\/([A-Za-z0-9_.-]+)\/pull\/([1-9]\d{0,8})(?:[/?#]|$)/i;
const tokenScanRE = /(?:([A-Za-z0-9_.-]+)\/([A-Za-z0-9_.-]+))?#([1-9]\d{0,8})\b/g;
const explicitPrPrefixRE = /(?:^|[^A-Za-z0-9_])(?:PR|pull[\s-]?request|MR|merge[\s-]?request|fixes|closes|resolves)s?[\s:：-]*$/i;

function isKnownGitHost(host: string, ctx: GitAutolinkContext): boolean {
  const h = host.toLowerCase();
  if (h === "github.com" || h.startsWith("github.") || h.includes(".github.")) return true;
  if (ctx.host && h === ctx.host.toLowerCase()) return true;
  return Boolean(ctx.knownHosts?.has(h));
}

function splitChatNewlines(value: string, out: MdNode[]) {
  if (!value.includes("\n")) {
    if (value) out.push({ type: "text", value });
    return;
  }
  const parts = value.split("\n");
  for (let i = 0; i < parts.length; i++) {
    if (i > 0) out.push({ type: "break" });
    if (parts[i]) out.push({ type: "text", value: parts[i]! });
  }
}

function emitTextWithGitRefs(
  value: string,
  chatMode: boolean,
  inHeadingOrEmphasis: boolean,
  localPrs: Map<number, string>,
  git: GitAutolinkContext | null | undefined,
  out: MdNode[],
) {
  if (!git || !value.includes("#")) {
    if (chatMode) splitChatNewlines(value, out);
    else if (value) out.push({ type: "text", value });
    return;
  }

  const host = (git.host || "github.com").toLowerCase();
  tokenScanRE.lastIndex = 0;
  let cursor = 0;
  let m: RegExpExecArray | null;

  while ((m = tokenScanRE.exec(value)) !== null) {
    const matchStart = m.index;
    const full = m[0]!;
    const owner = m[1];
    const repo = m[2];
    const numStr = m[3]!;
    const num = Number(numStr);

    if (matchStart > 0) {
      const prevCh = value[matchStart - 1]!;
      if (/[A-Za-z0-9_&/`]/.test(prevCh)) continue;
    }

    let resolvedUrl: string | undefined;
    if (owner && repo) {
      const cleanRepo = repo.replace(/\.git$/i, "");
      resolvedUrl = `https://${host}/${owner}/${cleanRepo}/pull/${num}`;
      localPrs.set(num, resolvedUrl);
      git.learnedPrs?.set(num, resolvedUrl);
    } else {
      const before = value.slice(Math.max(0, matchStart - 48), matchStart);
      const hasPrWord = explicitPrPrefixRE.test(before);
      if (inHeadingOrEmphasis && numStr.length < 3 && !hasPrWord) continue;
      resolvedUrl = localPrs.get(num) ?? git.learnedPrs?.get(num);
      if (!resolvedUrl && hasPrWord && git.repoSlug) {
        resolvedUrl = `https://${host}/${git.repoSlug}/pull/${num}`;
      }
    }

    if (!resolvedUrl) continue;

    if (matchStart > cursor) {
      const slice = value.slice(cursor, matchStart);
      if (chatMode) splitChatNewlines(slice, out);
      else out.push({ type: "text", value: slice });
    }
    out.push({
      type: "link",
      url: resolvedUrl,
      children: [{ type: "text", value: full }],
    });
    cursor = matchStart + full.length;
  }

  if (cursor < value.length) {
    const tail = value.slice(cursor);
    if (chatMode) splitChatNewlines(tail, out);
    else out.push({ type: "text", value: tail });
  }
}

export function remarkEntityRouter(options: EntityRouterOptions) {
  const { chatMode, features, pending = false, git } = options;
  const checkDirectives = (features & FEAT_DIRECTIVE) !== 0;
  const checkCallouts = (features & FEAT_CALLOUT) !== 0;
  const checkMath = (features & FEAT_MATH) !== 0;
  const activeGit = !pending && git && (features & FEAT_GIT_CANDIDATE) !== 0 ? git : null;

  return (tree: MdNode, file: { value?: unknown }) => {
    const source = typeof file.value === "string" ? file.value : undefined;
    const localPrs = new Map<number, string>();

    if (activeGit) {
      const scanLinks = (node: MdNode) => {
        if (node.type === "link" && node.url) {
          let candidate = node.url;
          if (chatMode && node.children?.length === 1 && node.children[0]?.type === "text") {
            const label = node.children[0].value ?? "";
            const cut = label.search(wideChar);
            if (cut > 0 && webScheme.test(label)) candidate = label.slice(0, cut);
          }
          const m = prUrlInLinkRE.exec(candidate);
          if (m && isKnownGitHost(m[1]!, activeGit)) {
            const num = Number(m[4]);
            const cleanRepo = m[3]!.replace(/\.git$/i, "");
            const canonical = `https://${m[1]!.toLowerCase()}/${m[2]}/${cleanRepo}/pull/${num}`;
            localPrs.set(num, canonical);
            activeGit.learnedPrs?.set(num, canonical);
          }
          return;
        }
        if (node.children) {
          for (const c of node.children) scanLinks(c);
        }
      };
      scanLinks(tree);
    }

    const walk = (node: MdNode, inHeadingOrEmphasis: boolean) => {
      if (checkCallouts && node.type === "blockquote" && node.children) {
        const first = node.children[0];
        const text = first?.type === "paragraph" ? first.children?.[0] : undefined;
        const mark = text?.type === "text" && text.value ? calloutMark.exec(text.value) : null;
        if (mark && text?.type === "text" && text.value !== undefined) {
          const rest = text.value.slice(mark[0].length);
          if (rest.length > 0 || (first?.type === "paragraph" && (first.children?.length ?? 0) > 1) || node.children.length > 1) {
            text.value = rest;
            node.data = { ...node.data, hProperties: { className: ["md-callout"], "data-kind": mark[1]!.toLowerCase() } };
          }
        }
      }

      if (checkDirectives && node.type === "containerDirective" && node.name === "details") {
        node.data = { hName: "details", hProperties: { "data-title": node.attributes?.title ?? "" } };
      }

      if (checkMath) {
        if ((node.type === "math" || node.type === "inlineMath" || (node.type === "code" && node.lang === "math")) && (node.value?.length ?? 0) > 5000) {
          node.type = node.type === "inlineMath" ? "inlineCode" : "code";
          delete node.data;
          node.lang = "latex";
        }
      }

      if (!node.children) return;
      if (node.type === "code" || node.type === "inlineCode" || node.type === "math" || node.type === "inlineMath") return;

      const childInHeadingOrEm =
        inHeadingOrEmphasis || node.type === "heading" || node.type === "strong" || node.type === "emphasis";

      const out: MdNode[] = [];
      let mutated = false;

      for (let i = 0; i < node.children.length; i++) {
        let child = node.children[i]!;

        if (checkDirectives && source !== undefined && (child.type === "textDirective" || child.type === "leafDirective")) {
          const start = child.position?.start.offset;
          const end = child.position?.end.offset;
          if (start !== undefined && end !== undefined) {
            const lit: MdNode = { type: "text", value: source.slice(start, end) };
            child = child.type === "textDirective" ? lit : { type: "paragraph", children: [lit] };
            mutated = true;
          }
        }

        if (chatMode && child.type === "link" && child.children?.length === 1 && child.children[0]?.type === "text") {
          const label = child.children[0].value ?? "";
          const cut = label.search(wideChar);
          if (cut > 0 && (webScheme.test(label) || label.startsWith("www."))) {
            const shown = label.slice(0, cut);
            const url = webScheme.test(shown) ? shown : `http://${shown}`;
            out.push({ ...child, url, children: [{ type: "text", value: shown }] });
            if (activeGit) {
              const pm = prUrlInLinkRE.exec(url);
              if (pm && isKnownGitHost(pm[1]!, activeGit)) {
                const num = Number(pm[4]);
                const canonical = `https://${pm[1]!.toLowerCase()}/${pm[2]}/${pm[3]!.replace(/\.git$/i, "")}/pull/${num}`;
                localPrs.set(num, canonical);
                activeGit.learnedPrs?.set(num, canonical);
              }
            }
            emitTextWithGitRefs(label.slice(cut), chatMode, childInHeadingOrEm, localPrs, activeGit, out);
            mutated = true;
            continue;
          }
        }

        if (child.type === "text" && node.type !== "link" && node.type !== "linkReference") {
          const val = child.value ?? "";
          const needsSplit = chatMode && val.includes("\n");
          const needsGit = activeGit !== null && val.includes("#");
          if (needsSplit || needsGit) {
            emitTextWithGitRefs(val, chatMode, childInHeadingOrEm, localPrs, activeGit, out);
            mutated = true;
            continue;
          }
          out.push(child);
          continue;
        }

        walk(child, childInHeadingOrEm);
        out.push(child);
      }

      if (mutated) {
        node.children = out;
      }
    };

    walk(tree, false);
  };
}

const PLAIN_CHAT_PLUGINS: PluggableList = [
  [remarkGfm, { singleTilde: false }],
  cjkFriendly,
  [remarkEntityRouter, { chatMode: true, features: 0 }],
];
const PLAIN_DOC_PLUGINS: PluggableList = [[remarkGfm, { singleTilde: false }], cjkFriendly];

export function selectRemarkPlugins(
  mode: string,
  features: number,
  pending = false,
  git?: GitAutolinkContext | null,
): PluggableList {
  const chatMode = mode !== "document";
  const hasGit = !pending && Boolean(git) && (features & FEAT_GIT_CANDIDATE) !== 0;
  if (features === 0 && !hasGit) {
    return chatMode ? PLAIN_CHAT_PLUGINS : PLAIN_DOC_PLUGINS;
  }
  const list: PluggableList = [[remarkGfm, { singleTilde: false }], cjkFriendly];
  if ((features & FEAT_MATH) !== 0) {
    list.push([remarkMath, { singleDollarTextMath: false }], texMath);
  }
  if ((features & FEAT_DIRECTIVE) !== 0) {
    list.push(remarkDirective);
  }
  if (chatMode || (features & (FEAT_CALLOUT | FEAT_DIRECTIVE | FEAT_MATH)) !== 0 || hasGit) {
    list.push([remarkEntityRouter, { chatMode, features, pending, git }]);
  }
  return list;
}
