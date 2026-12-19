import { useEffect, useRef, useState, type MouseEvent as ReactMouseEvent, type ReactNode } from "react";
import type { TFunction } from "i18next";
import { useTranslation } from "react-i18next";
import {
  diffBarBlocks,
  hasGitDeliveryBox,
  hasUntrackedPushedBranch,
  primarySessionPullRequest,
  sessionPullRequests,
  type TrackedPullRequest,
} from "@hermesh/core";
import { GitState, PullRequestState, type GitStatus, type Session } from "@hermesh/proto/session";
import { Icon, type IconName } from "./icons";
import {
  parseGitRepoUrl,
  resolveGitDisplay,
  resolveGitLinks,
  sanitizeHttpsUrl,
  splitMiddleEllipsis,
  type GitDeliveryKind,
  type PullRequestKind,
} from "./gitLinks";

function RefLabel({ text, render }: { text: string; render?: (s: string) => ReactNode }) {
  if (render) return <span className="shover-ref-t">{render(text)}</span>;
  const parts = splitMiddleEllipsis(text);
  if (!parts) return <span className="shover-ref-t">{text}</span>;
  return (
    <span className="shover-ref-mid">
      <span className="shover-ref-head">{parts.head}</span>
      <span className="shover-ref-tail">{parts.tail}</span>
    </span>
  );
}

function deliveryKind(state: GitState): GitDeliveryKind {
  switch (state) {
    case GitState.DIRTY:
      return "dirty";
    case GitState.UNPUSHED:
      return "unpushed";
    case GitState.PUSHED:
      return "pushed";
    case GitState.MERGED:
      return "merged";
    default:
      return "clean";
  }
}

function pullRequestKind(prNum: number, prState: PullRequestState): PullRequestKind {
  if (prNum <= 0) return "none";
  switch (prState) {
    case PullRequestState.DRAFT:
      return "draft";
    case PullRequestState.MERGED:
      return "merged";
    case PullRequestState.CLOSED:
      return "closed";
    default:
      return "open";
  }
}

type PrRowPresentation = {
  key: string;
  number: number;
  tone: "pushed" | "merged" | "clean";
  icon: IconName;
  label: string;
  url?: string;
  tooltip: string;
  crossRepo: boolean;
  repoSlug?: string;
};

function describeTrackedPr(
  pr: TrackedPullRequest,
  fallbackTarget: string | undefined,
  localRepoUrl: string | undefined,
  projectId: string,
  t: TFunction<"common">,
): PrRowPresentation {
  const target = pr.baseRef || fallbackTarget || "main";
  let tone: "pushed" | "merged" | "clean" = "pushed";
  let icon: IconName = "gitPushed";
  let label = "";
  if (pr.state === PullRequestState.CLOSED) {
    tone = "clean";
    label = t("git.prClosed", { number: pr.number });
  } else if (pr.state === PullRequestState.MERGED) {
    tone = "merged";
    icon = "gitMerged";
    label = t("git.prMerged", { number: pr.number, target });
  } else if (pr.state === PullRequestState.DRAFT) {
    tone = "clean";
    label = t("git.prDraft", { number: pr.number });
  } else {
    tone = "pushed";
    label = t("git.prOpen", { number: pr.number });
  }

  const url = sanitizeHttpsUrl(pr.url);
  const prRepo = parseGitRepoUrl(url);
  const localRepo = parseGitRepoUrl(localRepoUrl);
  const project = projectId.trim().toLowerCase();
  const crossRepo = Boolean(
    prRepo &&
      (localRepo
        ? localRepo.canonicalUrl.toLowerCase() !== prRepo.canonicalUrl.toLowerCase()
        : project && prRepo.repo.toLowerCase() !== project),
  );

  const tipParts: string[] = [];
  if (pr.number > 0) tipParts.push(t("git.openPrOnGitHub", { number: pr.number }));
  if (pr.title) tipParts.push(pr.title);
  if (pr.headRef && pr.baseRef) tipParts.push(`${pr.headRef} → ${pr.baseRef}`);
  else if (pr.headRef) tipParts.push(pr.headRef);

  return {
    key: url || `#${pr.number}`,
    number: pr.number,
    tone,
    icon,
    label,
    ...(url ? { url } : {}),
    tooltip: tipParts.join(" · ") || url || label,
    crossRepo,
    ...(prRepo ? { repoSlug: prRepo.slug } : {}),
  };
}

/**
 * Shared Git delivery summary box used by the sidebar hover card, the
 * search preview pane and the composer's branch popover: status + diff bar,
 * clickable GitHub PR/branch/commit links, one-click branch copy, and wrapped
 * delivery hint. The popover leaves out what its capsule already shows and
 * puts its delivery actions at the bottom.
 */
export function GitDeliveryBox({
  s,
  showHint = true,
  showDiff = true,
  showCreatePr = true,
  headerActions,
  actions,
  renderBranch,
}: {
  s: Session;
  showHint?: boolean;
  showDiff?: boolean;
  showCreatePr?: boolean;
  headerActions?: ReactNode;
  actions?: ReactNode;
  renderBranch?: (branch: string) => ReactNode;
}) {
  const { t } = useTranslation("common");
  const [copied, setCopied] = useState(false);
  const copyTimer = useRef<ReturnType<typeof setTimeout> | null>(null);
  const gs = s.gitStatus;

  useEffect(() => {
    setCopied(false);
    return () => {
      if (copyTimer.current) clearTimeout(copyTimer.current);
    };
  }, [s.sessionId, gs?.branch]);

  if (!hasGitDeliveryBox(s)) return null;
  if ((gs?.members.length ?? 0) > 0) return <GroupGitBox s={s} headerActions={headerActions} />;

  const gitState = gs?.state ?? GitState.UNSPECIFIED;
  const prs = sessionPullRequests(gs);
  const untrackedPushed = hasUntrackedPushedBranch(gs, prs);
  const primaryPr = !untrackedPushed ? primarySessionPullRequest(prs) : undefined;
  const prNum = primaryPr?.number ?? 0;
  const prState = primaryPr?.state ?? PullRequestState.UNSPECIFIED;
  const prUrl = primaryPr?.url ?? "";
  const diff = s.progress?.diffStat;
  const ins = diff?.insertions ?? 0;
  const del = diff?.deletions ?? 0;
  const blocks = showDiff && (ins > 0 || del > 0) ? diffBarBlocks(ins, del) : null;

  const linkInput = {
    kind: deliveryKind(gitState),
    prKind: pullRequestKind(prNum, prState),
    branch: gs?.branch,
    targetRef: gs?.targetRef,
    headCommit: gs?.headCommit,
    prUrl,
    repoUrl: gs?.repoUrl,
  };
  const refDisplay = resolveGitDisplay(linkInput);
  const links = resolveGitLinks(linkInput);

  const prRows = prs
    .filter((p) => p.number > 0)
    .map((p) => describeTrackedPr(p, gs?.targetRef, gs?.repoUrl, s.projectId, t));
  const workspaceOverridesPr =
    gitState === GitState.DIRTY || gitState === GitState.UNPUSHED || untrackedPushed;
  const settledMultiPr = !workspaceOverridesPr && prRows.length > 1;
  const secondaryPrRows = workspaceOverridesPr ? prRows : [];

  let gitTone = "clean";
  let gitIcon: IconName = "check";
  let gitLabel = "";
  let gitHint = "";
  if (gitState === GitState.DIRTY) {
    gitTone = "dirty";
    gitIcon = "gitDirty";
    gitLabel = t("git.hoverDirty", { count: Math.max(1, gs?.dirtyFiles ?? diff?.filesChanged ?? 1) });
    gitHint = t("git.hintDirty");
  } else if (gitState === GitState.UNPUSHED) {
    gitTone = "unpushed";
    gitIcon = "gitUnpushed";
    gitLabel = t("git.hoverUnpushed", { count: Math.max(1, gs?.commitsAhead ?? 1) });
    gitHint = t("git.hintUnpushed");
  } else if (untrackedPushed) {
    gitTone = "pushed";
    gitIcon = "gitPushed";
    gitLabel = t("git.hoverPushed");
    gitHint = t("git.hintPushed", { target: refDisplay.hintTarget });
  } else if (prNum > 0 && prState === PullRequestState.CLOSED) {
    gitTone = "clean";
    gitIcon = "gitPushed";
    gitLabel = t("git.prClosed", { number: prNum });
    gitHint = t("git.hintPrClosed");
  } else if (gitState === GitState.MERGED || prState === PullRequestState.MERGED) {
    gitTone = "merged";
    gitIcon = "gitMerged";
    const target = primaryPr?.baseRef || gs?.targetRef || "main";
    gitLabel = prNum > 0 ? t("git.prMerged", { number: prNum, target }) : t("git.hoverMerged", { target });
    gitHint = t("git.hintMerged", { target });
  } else if (prNum > 0 && prState === PullRequestState.DRAFT) {
    gitTone = "clean";
    gitIcon = "gitPushed";
    gitLabel = t("git.prDraft", { number: prNum });
    gitHint = t("git.hintPrOpen");
  } else if (prNum > 0) {
    gitTone = "pushed";
    gitIcon = "gitPushed";
    gitLabel = t("git.prOpen", { number: prNum });
    gitHint = t("git.hintPrOpen");
  } else if (gitState === GitState.PUSHED) {
    gitTone = "pushed";
    gitIcon = "gitPushed";
    gitLabel = t("git.hoverPushed");
    gitHint = t("git.hintPushed", { target: refDisplay.hintTarget });
  }

  if (!gitLabel && !settledMultiPr) return null;

  const mixedMultiTones = settledMultiPr && new Set(prRows.map((r) => r.tone)).size > 1;

  const openExternal = (e: ReactMouseEvent<HTMLAnchorElement>, url: string) => {
    e.preventDefault();
    e.stopPropagation();
    window.hermesh?.openExternal(url);
  };

  const copyBranch = (e: ReactMouseEvent<HTMLButtonElement>) => {
    e.stopPropagation();
    if (!refDisplay.branchLabel) return;
    void navigator.clipboard?.writeText(refDisplay.branchLabel).catch(() => {});
    setCopied(true);
    if (copyTimer.current) clearTimeout(copyTimer.current);
    copyTimer.current = setTimeout(() => setCopied(false), 1500);
  };

  const filesChanged = diff?.filesChanged ?? 0;
  const diffNode = blocks && (
    <span className="shover-diff" title={filesChanged > 0 ? t("git.diffFiles", { count: filesChanged }) : undefined}>
      <span className="shover-add">+{ins}</span>
      <span className="shover-del">−{del}</span>
      <span className="shover-dbar" aria-hidden="true">
        {blocks.map((b, i) => <i key={i} className={`shover-sq ${b === "empty" ? "" : b}`} />)}
      </span>
    </span>
  );

  return (
    <div className={`shover-git ${gitTone}${mixedMultiTones ? " shover-multi-pr" : ""}`}>
      {settledMultiPr ? (
        prRows.map((row, idx) => (
          <div key={row.key} className={`shover-git-top shover-pr-head ${row.tone}`}>
            <Icon name={row.icon} />
            {row.url ? (
              <a
                className="shover-state shover-state-link"
                href={row.url}
                target="_blank"
                rel="noreferrer"
                title={row.tooltip}
                onClick={(e) => openExternal(e, row.url!)}
              >
                <span className="shover-state-t">{row.label}</span>
                {row.crossRepo && row.repoSlug && <code className="shover-pr-repo">{row.repoSlug}</code>}
                <Icon name="ext" className="shover-ext" />
              </a>
            ) : (
              <span className="shover-state" title={row.tooltip}>{row.label}</span>
            )}
            {idx === 0 && diffNode}
            {idx === 0 && headerActions}
          </div>
        ))
      ) : (
        <div className="shover-git-top">
          <Icon name={gitIcon} />
          {links.prUrl && secondaryPrRows.length === 0 ? (
            <a
              className="shover-state shover-state-link"
              href={links.prUrl}
              target="_blank"
              rel="noreferrer"
              title={prRows[0]?.tooltip ?? (prNum > 0 ? t("git.openPrOnGitHub", { number: prNum }) : links.prUrl)}
              onClick={(e) => openExternal(e, links.prUrl!)}
            >
              <span className="shover-state-t">{gitLabel}</span>
              <Icon name="ext" className="shover-ext" />
            </a>
          ) : (
            <span className="shover-state">{gitLabel}</span>
          )}
          {diffNode}
          {headerActions}
        </div>
      )}
      {secondaryPrRows.map((row) => (
        <div key={row.key} className={`shover-row shover-row-pr ${row.tone}`}>
          <Icon name={row.icon} className="sm" />
          {row.url ? (
            <a
              className="shover-pr-link"
              href={row.url}
              target="_blank"
              rel="noreferrer"
              title={row.tooltip}
              onClick={(e) => openExternal(e, row.url!)}
            >
              <span className="shover-pr-label">{row.label}</span>
              {row.crossRepo && row.repoSlug && <code className="shover-pr-repo">{row.repoSlug}</code>}
              <Icon name="ext" className="shover-ext" />
            </a>
          ) : (
            <span className="shover-pr-label" title={row.tooltip}>{row.label}</span>
          )}
        </div>
      ))}
      {refDisplay.branchLabel && (
        <div className="shover-row shover-row-branch">
          <Icon name="branch" className="sm" />
          {links.branchUrl ? (
            <a
              className="shover-ref is-link"
              href={links.branchUrl}
              target="_blank"
              rel="noreferrer"
              title={`${refDisplay.branchLabel} · ${t("git.openBranchOnGitHub")}`}
              onClick={(e) => openExternal(e, links.branchUrl!)}
            >
              <RefLabel text={refDisplay.branchLabel} render={renderBranch} />
              <Icon name="ext" className="shover-ext" />
            </a>
          ) : (
            <code className="shover-ref" title={refDisplay.branchLabel}>
              <RefLabel text={refDisplay.branchLabel} render={renderBranch} />
            </code>
          )}
          {refDisplay.targetLabel && (
            <>
              <span className="shover-arr" aria-hidden="true">→</span>
              {refDisplay.targetIsSameBranchRemote ? (
                <span className="shover-remote" title={refDisplay.targetTitle}>
                  {refDisplay.targetLabel}
                </span>
              ) : links.targetUrl ? (
                <a
                  className="shover-ref shover-ref-target is-link"
                  href={links.targetUrl}
                  target="_blank"
                  rel="noreferrer"
                  title={`${refDisplay.targetTitle ?? refDisplay.targetLabel} · ${t("git.openBranchOnGitHub")}`}
                  onClick={(e) => openExternal(e, links.targetUrl!)}
                >
                  <RefLabel text={refDisplay.targetLabel} />
                  <Icon name="ext" className="shover-ext" />
                </a>
              ) : (
                <code className="shover-ref shover-ref-target" title={refDisplay.targetTitle ?? refDisplay.targetLabel}>
                  <RefLabel text={refDisplay.targetLabel} />
                </code>
              )}
            </>
          )}
          <button
            type="button"
            className={`shover-copy ${copied ? "copied" : ""}`}
            title={t(copied ? "git.copiedBranch" : "git.copyBranch")}
            aria-label={t(copied ? "git.copiedBranch" : "git.copyBranch")}
            onClick={copyBranch}
          >
            <Icon name={copied ? "check" : "copy"} />
          </button>
        </div>
      )}
      {gs?.headCommit && (
        <div className="shover-row shover-row-commit">
          <Icon name="gitCommit" className="sm" />
          {links.commitUrl ? (
            <a
              className="shover-sha is-link"
              href={links.commitUrl}
              target="_blank"
              rel="noreferrer"
              title={`${gs.headCommit} · ${t("git.openCommitOnGitHub")}`}
              onClick={(e) => openExternal(e, links.commitUrl!)}
            >
              <span>{gs.headCommit}</span>
              <Icon name="ext" className="shover-ext" />
            </a>
          ) : (
            <code className="shover-sha">{gs.headCommit}</code>
          )}
          {gs.headSubject && <span className="shover-subj" title={gs.headSubject}>{gs.headSubject}</span>}
        </div>
      )}
      {((showHint && gitHint) || (showCreatePr && links.compareUrl)) && (
        <div className="shover-foot">
          {showHint && gitHint && <div className="shover-hint" title={gitHint}>{gitHint}</div>}
          {showCreatePr && links.compareUrl && (
            <a
              className="shover-action-link"
              href={links.compareUrl}
              target="_blank"
              rel="noreferrer"
              title={t("git.createPrOnGitHub")}
              onClick={(e) => openExternal(e, links.compareUrl!)}
            >
              <span>{t("git.createPr")}</span>
              <Icon name="ext" className="shover-ext" />
            </a>
          )}
        </div>
      )}
      {actions}
    </div>
  );
}

/** A repository's state lines: each tracked pull request when multiple exist, else its single delivery line. */
function memberStates(
  gs: GitStatus | undefined,
  projectId: string,
  t: TFunction<"common">,
): Array<{ key: string; tone: string; icon: IconName; label: string; url?: string }> {
  const state = gs?.state ?? GitState.UNSPECIFIED;
  const prs = sessionPullRequests(gs);
  const untrackedPushed = hasUntrackedPushedBranch(gs, prs);
  const prRows = prs
    .filter((p) => p.number > 0)
    .map((p) => {
      const d = describeTrackedPr(p, gs?.targetRef, gs?.repoUrl, projectId, t);
      return { key: d.key, tone: d.tone, icon: d.icon, label: d.label, ...(d.url ? { url: d.url } : {}) };
    });

  if (state === GitState.DIRTY) {
    return [
      { key: "dirty", tone: "dirty", icon: "gitDirty", label: t("git.hoverDirty", { count: Math.max(1, gs?.dirtyFiles ?? 1) }) },
      ...prRows,
    ];
  }
  if (state === GitState.UNPUSHED) {
    return [
      { key: "unpushed", tone: "unpushed", icon: "gitUnpushed", label: t("git.hoverUnpushed", { count: Math.max(1, gs?.commitsAhead ?? 1) }) },
      ...prRows,
    ];
  }
  if (untrackedPushed) {
    return [{ key: "pushed", tone: "pushed", icon: "gitPushed", label: t("git.hoverPushed") }, ...prRows];
  }
  if (prRows.length > 0) return prRows;
  if (state === GitState.MERGED) {
    const target = gs?.targetRef || "main";
    return [{ key: "merged", tone: "merged", icon: "gitMerged", label: t("git.hoverMerged", { target }) }];
  }
  if (state === GitState.PUSHED) {
    return [{ key: "pushed", tone: "pushed", icon: "gitPushed", label: t("git.hoverPushed") }];
  }
  return [{ key: "none", tone: "none", icon: "check", label: t("git.noChanges") }];
}

/**
 * A project group session's box (docs/project-groups.md §3.6): each repository it took, on a plain ground, its
 * state (or pull requests) coloured per line; the one branch they share under the list, once.
 */
function GroupGitBox({ s, headerActions }: { s: Session; headerActions?: ReactNode }) {
  const { t } = useTranslation("common");
  const [copied, setCopied] = useState(false);
  const gs = s.gitStatus!;
  const open = (e: ReactMouseEvent<HTMLAnchorElement>, url: string) => {
    e.preventDefault();
    e.stopPropagation();
    window.hermesh?.openExternal(url);
  };
  return (
    <div className="shover-git shover-group" data-testid="hover-group-git">
      <ul className="shover-repos">
        {gs.members.map((m) => {
          const states = memberStates(m.status, m.projectId, t);
          return (
            <li key={m.projectId} className="shover-repo">
              <span className="shover-repo-name">{m.projectId}</span>
              {states.map((st) => (
                <span key={st.key} className={`shover-repo-state ${st.tone}`}>
                  <Icon name={st.icon} className="sm" />
                  {st.url ? (
                    <a href={st.url} target="_blank" rel="noreferrer" onClick={(e) => open(e, st.url!)}>
                      {st.label}
                      <Icon name="ext" className="shover-ext" />
                    </a>
                  ) : (
                    <span>{st.label}</span>
                  )}
                </span>
              ))}
            </li>
          );
        })}
      </ul>
      {gs.branch ? (
        <div className="shover-row shover-row-branch">
          <Icon name="branch" className="sm" />
          <code className="shover-ref" title={gs.branch}>
            <RefLabel text={gs.branch} />
          </code>
          {headerActions}
          <button
            type="button"
            className={`shover-copy ${copied ? "copied" : ""}`}
            title={t(copied ? "git.copiedBranch" : "git.copyBranch")}
            aria-label={t(copied ? "git.copiedBranch" : "git.copyBranch")}
            onClick={(e) => {
              e.stopPropagation();
              void navigator.clipboard?.writeText(gs.branch).catch(() => {
                // The check shows either way: a refused clipboard has nothing to tell.
              });
              setCopied(true);
              setTimeout(() => setCopied(false), 1500);
            }}
          >
            <Icon name={copied ? "check" : "copy"} />
          </button>
        </div>
      ) : headerActions ? (
        <div className="shover-row shover-row-branch">{headerActions}</div>
      ) : null}
    </div>
  );
}
