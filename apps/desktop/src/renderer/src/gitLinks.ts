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
