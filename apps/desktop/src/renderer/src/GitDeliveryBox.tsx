import { useEffect, useRef, useState, type MouseEvent as ReactMouseEvent, type ReactNode } from "react";
import type { TFunction } from "i18next";
import { useTranslation } from "react-i18next";
import { diffBarBlocks, hasGitDeliveryBox } from "@hermesh/core";
import { GitState, PullRequestState, type GitStatus, type Session } from "@hermesh/proto/session";
import { Icon, type IconName } from "./icons";
import { resolveGitDisplay, resolveGitLinks, resolvePendingLinkedPr, splitMiddleEllipsis, type GitDeliveryKind, type PullRequestKind } from "./gitLinks";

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
  const prNum = gs?.prNumber ?? 0;
  const prState = gs?.prState ?? PullRequestState.UNSPECIFIED;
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
    prUrl: gs?.prUrl,
    repoUrl: gs?.repoUrl,
  };
  const refDisplay = resolveGitDisplay(linkInput);
  const links = resolveGitLinks(linkInput);
  const linkedPr = resolvePendingLinkedPr({
    kind: linkInput.kind,
    prNumber: prNum,
    prKind: linkInput.prKind,
    prUrl: gs?.prUrl,
    repoUrl: gs?.repoUrl,
    projectId: s.projectId,
  });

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
  } else if (prNum > 0 && prState === PullRequestState.CLOSED) {
    gitTone = "clean";
    gitIcon = "gitPushed";
    gitLabel = t("git.prClosed", { number: prNum });
    gitHint = t("git.hintPrClosed");
  } else if (gitState === GitState.MERGED || prState === PullRequestState.MERGED) {
    gitTone = "merged";
    gitIcon = "gitMerged";
    const target = gs?.targetRef || "main";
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

  if (!gitLabel) return null;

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

  const linkedPrLabel = linkedPr
    ? linkedPr.kind === "closed"
      ? t("git.prClosed", { number: linkedPr.number })
      : linkedPr.kind === "merged"
        ? t("git.prMerged", { number: linkedPr.number, target: gs?.targetRef || "main" })
        : linkedPr.kind === "draft"
          ? t("git.prDraft", { number: linkedPr.number })
          : t("git.prOpen", { number: linkedPr.number })
    : "";

  return (
    <div className={`shover-git ${gitTone}`}>
      <div className="shover-git-top">
        <Icon name={gitIcon} />
        {links.prUrl && !linkedPr ? (
          <a
            className="shover-state shover-state-link"
            href={links.prUrl}
            target="_blank"
            rel="noreferrer"
            title={prNum > 0 ? t("git.openPrOnGitHub", { number: prNum }) : links.prUrl}
            onClick={(e) => openExternal(e, links.prUrl!)}
          >
            <span className="shover-state-t">{gitLabel}</span>
            <Icon name="ext" className="shover-ext" />
          </a>
        ) : (
          <span className="shover-state">{gitLabel}</span>
        )}
        {blocks && (
          <span className="shover-diff" title={filesChanged > 0 ? t("git.diffFiles", { count: filesChanged }) : undefined}>
            <span className="shover-add">+{ins}</span>
            <span className="shover-del">−{del}</span>
            <span className="shover-dbar" aria-hidden="true">
              {blocks.map((b, i) => <i key={i} className={`shover-sq ${b === "empty" ? "" : b}`} />)}
            </span>
          </span>
        )}
        {headerActions}
      </div>
      {linkedPr && (
        <div className="shover-row shover-row-pr">
          <Icon name={linkedPr.kind === "merged" ? "gitMerged" : "gitPushed"} className="sm" />
          {linkedPr.url ? (
            <a
              className="shover-pr-link"
              href={linkedPr.url}
              target="_blank"
              rel="noreferrer"
              title={t("git.openPrOnGitHub", { number: linkedPr.number })}
              onClick={(e) => openExternal(e, linkedPr.url!)}
            >
              <span className="shover-pr-label">{linkedPrLabel}</span>
              {linkedPr.crossRepo && linkedPr.repoSlug && <code className="shover-pr-repo">{linkedPr.repoSlug}</code>}
              <Icon name="ext" className="shover-ext" />
            </a>
          ) : (
            <span className="shover-pr-label">{linkedPrLabel}</span>
          )}
        </div>
      )}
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

/** A repository's state in one line, as the single box's head says it, or that it has no changes. */
function memberState(gs: GitStatus | undefined, t: TFunction<"common">): { tone: string; icon: IconName; label: string } {
  const state = gs?.state ?? GitState.UNSPECIFIED;
  const pr = gs?.prNumber ?? 0;
  const prState = gs?.prState ?? PullRequestState.UNSPECIFIED;
  if (state === GitState.DIRTY) return { tone: "dirty", icon: "gitDirty", label: t("git.hoverDirty", { count: Math.max(1, gs?.dirtyFiles ?? 1) }) };
  if (state === GitState.UNPUSHED) return { tone: "unpushed", icon: "gitUnpushed", label: t("git.hoverUnpushed", { count: Math.max(1, gs?.commitsAhead ?? 1) }) };
  if (pr > 0 && prState === PullRequestState.CLOSED) return { tone: "clean", icon: "gitPushed", label: t("git.prClosed", { number: pr }) };
  if (state === GitState.MERGED || prState === PullRequestState.MERGED) {
    const target = gs?.targetRef || "main";
    return { tone: "merged", icon: "gitMerged", label: pr > 0 ? t("git.prMerged", { number: pr, target }) : t("git.hoverMerged", { target }) };
  }
  if (pr > 0) return { tone: prState === PullRequestState.DRAFT ? "clean" : "pushed", icon: "gitPushed", label: t(prState === PullRequestState.DRAFT ? "git.prDraft" : "git.prOpen", { number: pr }) };
  if (state === GitState.PUSHED) return { tone: "pushed", icon: "gitPushed", label: t("git.hoverPushed") };
  return { tone: "none", icon: "check", label: t("git.noChanges") };
}

/**
 * A project group session's box (docs/project-groups.md §3.6): each repository it took, on a plain ground, its
 * state (or pull request) the only coloured line; the one branch they share under the list, once.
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
          const st = memberState(m.status, t);
          const url = m.status?.prUrl;
          return (
            <li key={m.projectId} className={`shover-repo ${st.tone}`}>
              <span className="shover-repo-name">{m.projectId}</span>
              <span className="shover-repo-state">
                <Icon name={st.icon} className="sm" />
                {url ? (
                  <a href={url} target="_blank" rel="noreferrer" onClick={(e) => open(e, url)}>
                    {st.label}
                    <Icon name="ext" className="shover-ext" />
                  </a>
                ) : (
                  <span>{st.label}</span>
                )}
              </span>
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
