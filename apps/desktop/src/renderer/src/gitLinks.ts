// Pure GitHub URL and branch-display helpers (kept free of runtime proto enum
// imports so Node's strip-only test runner executes them directly).

export type GitDeliveryKind = "clean" | "dirty" | "unpushed" | "pushed" | "merged";
export type PullRequestKind = "none" | "open" | "draft" | "merged" | "closed";

export type GitLinkInput = {
  kind: GitDeliveryKind;
  prKind: PullRequestKind;
  branch?: string;
  targetRef?: string;
  headCommit?: string;
  prUrl?: string;
  repoUrl?: string;
};

export type GitRefDisplay = {
  /** Primary branch text shown in the left pill. */
  branchLabel: string;
  /** Target ref text shown on the right when distinct from the local branch. */
  targetLabel?: string;
  /** True when targetLabel is a compact remote name (e.g. "origin" for "origin/<branch>"). */
  targetIsSameBranchRemote: boolean;
  /** Full target ref for tooltips. */
  targetTitle?: string;
  /** Target text interpolated into git.hintPushed. */
  hintTarget: string;
};

export type GitLinks = {
  repoUrl?: string;
  prUrl?: string;
  branchUrl?: string;
  targetUrl?: string;
  commitUrl?: string;
  compareUrl?: string;
};

export type PendingLinkedPr = {
  number: number;
  kind: Exclude<PullRequestKind, "none">;
  url?: string;
  repoSlug?: string;
  crossRepo: boolean;
};

const PR_REPO_RE = /^(https:\/\/[^/\s]+\/([^/\s]+)\/([^/\s]+))\/pull\/[1-9]\d*(?:\/.*)?$/;
const COMMIT_SHA_RE = /^[0-9a-f]{7,40}$/i;
const DEFAULT_BRANCHES = new Set(["main", "master"]);

/**
 * Splits long branch/ref names into `[head, tail]` so CSS can ellipsize the
 * middle while keeping the unique suffix visible (e.g. `hermesh/s_cim…yw9h5w`).
 * Short refs stay unsplit.
 */
export function splitMiddleEllipsis(text: string, tailChars = 6): { head: string; tail: string } | null {
  const chars = Array.from(text);
  if (chars.length < Math.max(16, tailChars + 8)) return null;
  return {
    head: chars.slice(0, -tailChars).join(""),
    tail: chars.slice(-tailChars).join(""),
  };
}

export function sanitizeHttpsUrl(raw?: string): string | undefined {
  const s = raw?.trim();
  if (!s || !s.startsWith("https://")) return undefined;
  try {
    const u = new URL(s);
    if (u.protocol !== "https:" || !u.hostname) return undefined;
    return u.toString();
  } catch {
    return undefined;
  }
}

function normalizeRepoUrl(raw?: string): string | undefined {
  const safe = sanitizeHttpsUrl(raw);
  return safe ? safe.replace(/\/+$/, "") : undefined;
}

export function deriveRepoUrlFromPrUrl(prUrl?: string): string | undefined {
  const safe = sanitizeHttpsUrl(prUrl);
  if (!safe) return undefined;
  const m = PR_REPO_RE.exec(safe);
  return m ? m[1] : undefined;
}

export function encodeGitRefPath(ref: string): string {
  return ref
    .split("/")
    .map((seg) => encodeURIComponent(seg))
    .join("/");
}

function sameBranchRemoteName(branch: string, targetRef: string): string | undefined {
  if (!branch || !targetRef) return undefined;
  const suffix = `/${branch}`;
  if (!targetRef.endsWith(suffix)) return undefined;
  const remote = targetRef.slice(0, -suffix.length);
  if (!remote || remote.includes("/")) return undefined;
  return remote;
}

function extractRemoteBranch(
  targetRef: string,
  branch: string,
  kind: GitDeliveryKind,
  prKind: PullRequestKind,
): string | undefined {
  const t = targetRef.trim();
  if (!t || t === "origin") return undefined;
  if (sameBranchRemoteName(branch, t)) return branch;
  if (t.startsWith("origin/")) return t.slice("origin/".length) || undefined;
  if (t.startsWith("upstream/")) return t.slice("upstream/".length) || undefined;
  if (kind === "pushed" && prKind === "none" && t.includes("/")) {
    const slash = t.indexOf("/");
    return t.slice(slash + 1) || undefined;
  }
  return t;
}

export function resolveGitDisplay(input: GitLinkInput): GitRefDisplay {
  const branch = input.branch?.trim() ?? "";
  const targetRef = input.targetRef?.trim() ?? "";
  const remote = sameBranchRemoteName(branch, targetRef);
  if (remote) {
    return {
      branchLabel: branch,
      targetLabel: remote,
      targetIsSameBranchRemote: true,
      targetTitle: targetRef,
      hintTarget: remote,
    };
  }
  const showTarget = Boolean(targetRef && targetRef !== branch);
  return {
    branchLabel: branch,
    targetLabel: showTarget ? targetRef : undefined,
    targetIsSameBranchRemote: false,
    targetTitle: showTarget ? targetRef : undefined,
    hintTarget: targetRef || "origin",
  };
}

export function resolveGitLinks(input: GitLinkInput): GitLinks {
  const branch = input.branch?.trim() ?? "";
  const targetRef = input.targetRef?.trim() ?? "";
  const headCommit = input.headCommit?.trim() ?? "";
  const prUrl = sanitizeHttpsUrl(input.prUrl);
  const localRepoUrl = normalizeRepoUrl(input.repoUrl);
  const prRepoUrl = deriveRepoUrlFromPrUrl(prUrl);
  const isCrossRepoPr = Boolean(
    localRepoUrl && prRepoUrl && localRepoUrl.toLowerCase() !== prRepoUrl.toLowerCase(),
  );
  const repoUrl = localRepoUrl ?? prRepoUrl;

  if (!repoUrl) {
    return prUrl ? { prUrl } : {};
  }

  const sameRemote = sameBranchRemoteName(branch, targetRef);
  const targetBranch = extractRemoteBranch(targetRef, branch, input.kind, input.prKind);

  const branchOnRemote =
    input.kind === "pushed" ||
    (!isCrossRepoPr && Boolean(localRepoUrl) && (input.prKind === "open" || input.prKind === "draft"));
  let remoteBranch: string | undefined;
  let branchUrl: string | undefined;
  if (branch && branchOnRemote) {
    remoteBranch =
      sameRemote || input.prKind !== "none"
        ? branch
        : input.kind === "pushed" && targetBranch
          ? targetBranch
          : branch;
    branchUrl = `${repoUrl}/tree/${encodeGitRefPath(remoteBranch)}`;
  }

  // When targetRef is just "<remote>/<branch>", the branch pill already opens that
  // exact remote branch URL, so avoid duplicating the link on the compact remote badge.
  let targetUrl: string | undefined;
  if (targetBranch && !sameRemote && targetRef !== branch) {
    targetUrl = `${repoUrl}/tree/${encodeGitRefPath(targetBranch)}`;
  }

  let commitUrl: string | undefined;
  if (input.kind === "pushed" && COMMIT_SHA_RE.test(headCommit)) {
    commitUrl = `${repoUrl}/commit/${headCommit}`;
  }

  let compareUrl: string | undefined;
  if (
    input.kind === "pushed" &&
    input.prKind === "none" &&
    !prUrl &&
    remoteBranch &&
    !DEFAULT_BRANCHES.has(remoteBranch)
  ) {
    compareUrl = `${repoUrl}/compare/${encodeGitRefPath(remoteBranch)}?expand=1`;
  }

  return {
    repoUrl,
    ...(prUrl ? { prUrl } : {}),
    ...(branchUrl ? { branchUrl } : {}),
    ...(targetUrl ? { targetUrl } : {}),
    ...(commitUrl ? { commitUrl } : {}),
    ...(compareUrl ? { compareUrl } : {}),
  };
}

/**
 * Secondary PR metadata surfaced on DIRTY/UNPUSHED cards so the primary local
 * warning stays visible without hiding an already-linked pull request.
 */
export function resolvePendingLinkedPr(input: {
  kind: GitDeliveryKind;
  prNumber?: number;
  prKind: PullRequestKind;
  prUrl?: string;
  repoUrl?: string;
  projectId?: string;
}): PendingLinkedPr | null {
  if (input.kind !== "dirty" && input.kind !== "unpushed") return null;
  const num = input.prNumber ?? 0;
  if (num <= 0) return null;
  const kind: Exclude<PullRequestKind, "none"> = input.prKind === "none" ? "open" : input.prKind;
  const url = sanitizeHttpsUrl(input.prUrl);
  const localRepoUrl = normalizeRepoUrl(input.repoUrl);
  const m = url ? PR_REPO_RE.exec(url) : null;
  const prRepoUrl = m ? m[1] : undefined;
  const repoName = m ? m[3].replace(/\.git$/i, "") : undefined;
  const repoSlug = m && repoName ? `${m[2]}/${repoName}` : undefined;
  const project = input.projectId?.trim().toLowerCase();
  const crossRepo =
    localRepoUrl && prRepoUrl
      ? localRepoUrl.toLowerCase() !== prRepoUrl.toLowerCase()
      : Boolean(repoSlug && project && repoName && repoName.toLowerCase() !== project);
  return {
    number: num,
    kind,
    ...(url ? { url } : {}),
    ...(repoSlug ? { repoSlug } : {}),
    crossRepo,
  };
}

export type ParsedGitRepo = {
  host: string;
  owner: string;
  repo: string;
  slug: string;
  canonicalUrl: string;
};

export type GitHubPrSubview = "files" | "commits" | "checks" | "comment" | "review";

export type ParsedGitHubRef =
  | {
      kind: "pr";
      host: string;
      owner: string;
      repo: string;
      slug: string;
      number: number;
      canonicalPrUrl: string;
      href: string;
      subview?: GitHubPrSubview;
    }
  | {
      kind: "branch";
      host: string;
      owner: string;
      repo: string;
      slug: string;
      branch: string;
      href: string;
    }
  | {
      kind: "compare";
      host: string;
      owner: string;
      repo: string;
      slug: string;
      spec: string;
      href: string;
    }
  | {
      kind: "commit";
      host: string;
      owner: string;
      repo: string;
      slug: string;
      sha: string;
      shortSha: string;
      href: string;
    };

export type FormattedGitHubLink = {
  /** Compact replacement text, or `null` to preserve custom Markdown children. */
  text: string | null;
  /** Whether the compact text should render in monospace (e.g. commit SHA). */
  mono: boolean;
  /** Value copied by the secondary context-menu action (`#95`, branch name, or SHA). */
  copyRef: string;
};

const REPO_SEG_RE = /^[A-Za-z0-9_.-]+$/;
const PR_NUM_RE = /^[1-9]\d{0,8}$/;
const QUALIFIED_PR_LABEL_RE = /^([A-Za-z0-9_.-]+)\/([A-Za-z0-9_.-]+)#([1-9]\d{0,8})$/;
const SHORT_PR_LABEL_RE = /^#([1-9]\d{0,8})$/;
const HTTPS_URL_PARTS_RE = /^https:\/\/([A-Za-z0-9.-]+)(?::443)?(\/[^\s?#]*)(?:\?[^\s#]*)?(#[^\s]*)?$/i;

export function isAllowedGitHost(
  host: string,
  knownHosts?: ReadonlySet<string>,
  sessionHost?: string,
): boolean {
  const h = host.trim().toLowerCase();
  if (!h) return false;
  if (h === "github.com" || h.startsWith("github.") || h.includes(".github.")) return true;
  if (sessionHost && h === sessionHost.toLowerCase()) return true;
  return Boolean(knownHosts?.has(h));
}

export function parseGitRepoUrl(raw?: string): ParsedGitRepo | null {
  const trimmed = raw?.trim();
  if (!trimmed || !trimmed.startsWith("https://")) return null;
  const m = HTTPS_URL_PARTS_RE.exec(trimmed);
  if (!m) return null;
  const host = m[1]!.toLowerCase();
  const parts = m[2]!.split("/").filter(Boolean);
  if (parts.length < 2) return null;
  const owner = parts[0]!;
  const repo = parts[1]!.replace(/\.git$/i, "");
  if (!REPO_SEG_RE.test(owner) || !REPO_SEG_RE.test(repo)) return null;
  return {
    host,
    owner,
    repo,
    slug: `${owner}/${repo}`,
    canonicalUrl: `https://${host}/${owner}/${repo}`,
  };
}

function decodePathSegments(segments: readonly string[]): string | null {
  const joined = segments.join("/");
  if (!joined) return null;
  if (!joined.includes("%")) return joined;
  try {
    return segments.map((s) => decodeURIComponent(s)).join("/") || null;
  } catch {
    return joined;
  }
}

export function parseGitHubConversationUrl(
  rawHref: string,
  knownHosts?: ReadonlySet<string>,
  sessionHost?: string,
): ParsedGitHubRef | null {
  const safe = rawHref.trim();
  if (!safe.startsWith("https://")) return null;
  const m = HTTPS_URL_PARTS_RE.exec(safe);
  if (!m) return null;
  const host = m[1]!.toLowerCase();
  if (!isAllowedGitHost(host, knownHosts, sessionHost)) return null;

  const segs = m[2]!.split("/").filter(Boolean);
  if (segs.length < 4) return null;
  const owner = segs[0]!;
  const repo = segs[1]!.replace(/\.git$/i, "");
  const route = segs[2]!;
  if (!REPO_SEG_RE.test(owner) || !REPO_SEG_RE.test(repo)) return null;
  const slug = `${owner}/${repo}`;

  if (route === "pull") {
    const numStr = segs[3]!;
    if (!PR_NUM_RE.test(numStr)) return null;
    const number = Number(numStr);
    const sub = segs[4]?.toLowerCase();
    const hash = (m[3] ?? "").toLowerCase();
    let subview: GitHubPrSubview | undefined;
    if (sub === "files" || sub === "changes") subview = "files";
    else if (sub === "commits" && segs.length === 5) subview = "commits";
    else if (sub === "commits" && segs[5] && COMMIT_SHA_RE.test(segs[5])) {
      const sha = segs[5];
      return {
        kind: "commit",
        host,
        owner,
        repo,
        slug,
        sha,
        shortSha: sha.slice(0, 7),
        href: safe,
      };
    } else if (sub === "checks") subview = "checks";
    else if (hash.startsWith("#issuecomment-")) subview = "comment";
    else if (hash.startsWith("#discussion_r") || hash.startsWith("#pullrequestreview-")) subview = "review";

    return {
      kind: "pr",
      host,
      owner,
      repo,
      slug,
      number,
      canonicalPrUrl: `https://${host}/${owner}/${repo}/pull/${number}`,
      href: safe,
      ...(subview ? { subview } : {}),
    };
  }

  if (route === "commit" && segs.length === 4 && COMMIT_SHA_RE.test(segs[3]!)) {
    const sha = segs[3]!;
    return {
      kind: "commit",
      host,
      owner,
      repo,
      slug,
      sha,
      shortSha: sha.slice(0, 7),
      href: safe,
    };
  }

  if (route === "tree") {
    const branch = decodePathSegments(segs.slice(3));
    if (!branch) return null;
    return {
      kind: "branch",
      host,
      owner,
      repo,
      slug,
      branch,
      href: safe,
    };
  }

  if (route === "compare") {
    const spec = decodePathSegments(segs.slice(3));
    if (!spec) return null;
    return {
      kind: "compare",
      host,
      owner,
      repo,
      slug,
      spec,
      href: safe,
    };
  }

  return null;
}

export function truncatePrTitle(title: string, maxChars = 34): string {
  const clean = title.replace(/\s+/g, " ").trim();
  if (!clean) return "";
  const chars = Array.from(clean);
  if (chars.length <= maxChars) return clean;
  const slice = chars.slice(0, maxChars - 1).join("");
  const minWordBreak = Math.floor((maxChars - 1) * 0.6);
  const lastSpace = slice.lastIndexOf(" ");
  const cut = lastSpace >= minWordBreak ? slice.slice(0, lastSpace).trimEnd() : slice.trimEnd();
  return `${cut}…`;
}

function stripQueryHashAndSlash(s: string): string {
  const q = s.indexOf("?");
  const h = s.indexOf("#");
  const cut = q >= 0 && h >= 0 ? Math.min(q, h) : q >= 0 ? q : h;
  const base = cut >= 0 ? s.slice(0, cut) : s;
  return base.replace(/\/+$/, "");
}

function isUrlMatchingRef(label: string, href: string, canonical?: string): boolean {
  const norm = label.trim();
  if (!norm.startsWith("https://") && !norm.startsWith("http://")) return false;
  const normClean = stripQueryHashAndSlash(norm).toLowerCase();
  if (normClean === stripQueryHashAndSlash(href).toLowerCase()) return true;
  return Boolean(canonical && normClean === stripQueryHashAndSlash(canonical).toLowerCase());
}

export function formatGitHubLinkLabel(
  ref: ParsedGitHubRef,
  rawLabelText: string | null,
  opts?: { sessionRepoSlug?: string; latchedTitle?: string },
): FormattedGitHubLink | null {
  const trimmed = rawLabelText?.trim() ?? null;
  const sameRepo = Boolean(
    opts?.sessionRepoSlug && opts.sessionRepoSlug.toLowerCase() === ref.slug.toLowerCase(),
  );

  if (ref.kind === "pr") {
    const copyRef = sameRepo ? `#${ref.number}` : `${ref.slug}#${ref.number}`;
    if (trimmed !== null) {
      if (isUrlMatchingRef(trimmed, ref.href, ref.canonicalPrUrl)) {
        const base = sameRepo ? `#${ref.number}` : `${ref.slug}#${ref.number}`;
        if (ref.subview) {
          return { text: `${base} (${ref.subview})`, mono: false, copyRef };
        }
        const title = opts?.latchedTitle ? truncatePrTitle(opts.latchedTitle) : "";
        return { text: title ? `${base} · ${title}` : base, mono: false, copyRef };
      }
      const shortMatch = SHORT_PR_LABEL_RE.exec(trimmed);
      if (shortMatch && Number(shortMatch[1]) === ref.number) {
        return { text: `#${ref.number}`, mono: false, copyRef: `#${ref.number}` };
      }
      const qualMatch = QUALIFIED_PR_LABEL_RE.exec(trimmed);
      if (
        qualMatch &&
        Number(qualMatch[3]) === ref.number &&
        `${qualMatch[1]}/${qualMatch[2]!.replace(/\.git$/i, "")}`.toLowerCase() === ref.slug.toLowerCase()
      ) {
        const base = `${ref.slug}#${ref.number}`;
        const title = !ref.subview && opts?.latchedTitle ? truncatePrTitle(opts.latchedTitle) : "";
        return { text: title ? `${base} · ${title}` : base, mono: false, copyRef: base };
      }
    }
    return { text: null, mono: false, copyRef };
  }

  if (ref.kind === "branch") {
    if (trimmed !== null) {
      if (isUrlMatchingRef(trimmed, ref.href)) {
        const text = sameRepo || !opts?.sessionRepoSlug ? ref.branch : `${ref.slug}@${ref.branch}`;
        return { text, mono: false, copyRef: ref.branch };
      }
      if (
        trimmed === ref.branch ||
        trimmed === `origin/${ref.branch}` ||
        trimmed.toLowerCase() === `${ref.slug}@${ref.branch}`.toLowerCase()
      ) {
        return { text: trimmed, mono: false, copyRef: ref.branch };
      }
    }
    // Custom prose pointing to `/tree/...` (e.g. `[docs folder](.../tree/main/docs)`) stays a plain web link.
    return null;
  }

  if (ref.kind === "compare") {
    if (trimmed !== null && isUrlMatchingRef(trimmed, ref.href)) {
      const text = sameRepo || !opts?.sessionRepoSlug ? ref.spec : `${ref.slug}@${ref.spec}`;
      return { text, mono: false, copyRef: ref.spec };
    }
    return { text: null, mono: false, copyRef: ref.spec };
  }

  // Commit link
  if (trimmed !== null) {
    if (isUrlMatchingRef(trimmed, ref.href)) {
      const text = sameRepo || !opts?.sessionRepoSlug ? ref.shortSha : `${ref.slug}@${ref.shortSha}`;
      return { text, mono: true, copyRef: ref.sha };
    }
    if (COMMIT_SHA_RE.test(trimmed) && ref.sha.toLowerCase().startsWith(trimmed.toLowerCase())) {
      return { text: trimmed.slice(0, Math.max(7, Math.min(8, trimmed.length))), mono: true, copyRef: ref.sha };
    }
  }
  return { text: null, mono: false, copyRef: ref.sha };
}
