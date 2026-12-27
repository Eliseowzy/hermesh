import { useEffect, useLayoutEffect, useRef, useState, type CSSProperties, type MouseEvent as ReactMouseEvent } from "react";
import { createPortal } from "react-dom";
import { useTranslation } from "react-i18next";
import { hasGitDeliveryBox, hasUntrackedPushedBranch, primarySessionPullRequest, sessionPullRequests } from "@hermesh/core";
import { GitState, PullRequestState, type Session } from "@hermesh/proto/session";
import { GitDeliveryBox } from "../GitDeliveryBox";
import { resolveGitLinks, splitMiddleEllipsis, type GitDeliveryKind, type PullRequestKind } from "../gitLinks";
import { Icon, type IconName } from "../icons";
import { useStore } from "../store";
import { gitActionChoices, primaryGitAction, rememberGitAction, type GitAction, type GitActionChoices } from "./gitActions";
import { useBranch } from "./Inspector";
import { openChanges, panelOf, setOpen as setPanelOpen, useIsChangesPanelActive } from "./files/panel";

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
    case GitState.CLEAN:
    case GitState.UNSPECIFIED:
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
    case PullRequestState.OPEN:
    case PullRequestState.UNSPECIFIED:
      return "open";
  }
}

function BranchMiddleText({ text }: { text: string }) {
  const parts = splitMiddleEllipsis(text);
  if (!parts) return <span className="gc-br-t">{text}</span>;
  return (
    <span className="gc-br-mid">
      <span className="gc-br-head">{parts.head}</span>
      <span className="gc-br-tail">{parts.tail}</span>
    </span>
  );
}

const actionIcon: Record<GitAction, IconName> = {
  commitPushPr: "gitPushed",
  commitPushDraft: "gitPushed",
  commitPush: "gitUnpushed",
  commitOnly: "gitCommit",
  pushPr: "gitPushed",
  pushDraft: "gitPushed",
  push: "gitUnpushed",
  createPr: "gitPushed",
  createDraft: "gitPushed",
};

/**
 * The delivery button at the bottom of the popover's state box: the primary action (by default the one that goes all
 * the way to a pull request) and a menu of the rest; a pick from the menu runs and becomes the state's primary.
 */
function GitQuickActions({
  choices,
  compareUrl,
  onRun,
  onOpenUrl,
}: {
  choices: GitActionChoices;
  compareUrl?: string;
  onRun: (action: GitAction) => void;
  onOpenUrl: (url: string) => void;
}) {
  const { t } = useTranslation("common");
  const [menuOpen, setMenuOpen] = useState(false);
  const primary = primaryGitAction(choices);
  return (
    <div className="gc-ga" data-testid="session-git-actions">
      <button
        type="button"
        className="gc-ga-main"
        data-testid="session-git-action-primary"
        title={t(`git.ask.${primary}`)}
        onClick={() => onRun(primary)}
      >
        <Icon name={actionIcon[primary]} />
        <span>{t(`git.action.${primary}`)}</span>
      </button>
      <button
        type="button"
        className={`gc-ga-more ${menuOpen ? "on" : ""}`}
        data-testid="session-git-action-more"
        aria-label={t("git.moreActions")}
        aria-haspopup="menu"
        aria-expanded={menuOpen}
        onClick={() => setMenuOpen((v) => !v)}
      >
        <Icon name="chevD" />
      </button>
      {menuOpen && (
        <div className="gc-ga-menu" role="menu" data-testid="session-git-action-menu">
          {choices.actions.map((a) => (
            <button
              key={a}
              type="button"
              role="menuitemradio"
              aria-checked={a === primary}
              className="mi"
              data-testid={`session-git-action-${a}`}
              onClick={() => {
                rememberGitAction(choices.slot, a);
                onRun(a);
              }}
            >
              <Icon name={actionIcon[a]} />
              <span>{t(`git.action.${a}`)}</span>
              {a === primary && <Icon name="check" className="gc-ga-check" />}
            </button>
          ))}
          {compareUrl && (
            <button type="button" role="menuitem" className="mi" onClick={() => onOpenUrl(compareUrl)}>
              <Icon name="ext" />
              <span>{t("git.createPrOnGitHub")}</span>
            </button>
          )}
        </div>
      )}
    </div>
  );
}

/**
 * Canvas-integrated workspace footer pill at the tail of settled coding conversations:
 * `[ branch / #PR | +insertions −deletions ]`.
 * Left opens the viewport-anchored Branch & Git Delivery popover (with delivery actions
 * sent to the agent through `onAsk`, and local folder/terminal openers);
 * right toggles the cumulative `改动` side panel.
 */
export function SessionGitCapsule({
  s,
  projectPath = "",
  machineLocal = false,
  onAsk,
}: {
  s: Session;
  projectPath?: string;
  machineLocal?: boolean;
  onAsk?: (text: string) => void;
}) {
  const ts = useTranslation("session").t;
  const tc = useTranslation("common").t;
  const st = useStore();
  const [popoverOpen, setPopoverOpen] = useState(false);
  const [popPos, setPopPos] = useState<{ style: CSSProperties; side: "top" | "bottom" } | null>(null);
  const wrapRef = useRef<HTMLDivElement>(null);
  const branchBtnRef = useRef<HTMLButtonElement>(null);
  const popRef = useRef<HTMLDivElement>(null);

  const branch = useBranch(s, projectPath) ?? "";
  const changesActive = useIsChangesPanelActive(s.sessionId);

  const gs = s.gitStatus;
  const gitState = gs?.state ?? GitState.UNSPECIFIED;
  const prs = sessionPullRequests(gs);
  const untrackedPushed = hasUntrackedPushedBranch(gs, prs);
  const primaryPr = !untrackedPushed ? primarySessionPullRequest(prs) : undefined;
  const prNum = primaryPr?.number ?? 0;
  const prState = primaryPr?.state ?? PullRequestState.UNSPECIFIED;
  const prCount = prs.filter((p) => p.number > 0).length;

  const diff = s.progress?.diffStat;
  const filesChanged = diff?.filesChanged ?? 0;
  const ins = diff?.insertions ?? 0;
  const del = diff?.deletions ?? 0;
  const hasChanges = filesChanged > 0 || ins > 0 || del > 0;

  useEffect(() => {
    setPopoverOpen(false);
  }, [s.sessionId]);

  useLayoutEffect(() => {
    if (!popoverOpen) {
      setPopPos(null);
      return;
    }
    const anchor = branchBtnRef.current ?? wrapRef.current;
    if (!anchor) return;
    const rect = anchor.getBoundingClientRect();
    const popW = Math.min(316, window.innerWidth - 24);
    const popH = popRef.current?.offsetHeight || 150;
    const left = Math.max(12, Math.min(rect.left, window.innerWidth - popW - 12));
    const spaceAbove = rect.top - 52;
    const spaceBelow = window.innerHeight - rect.bottom - 12;
    if (spaceAbove >= popH + 7 || spaceAbove >= spaceBelow) {
      setPopPos({
        side: "top",
        style: { left, bottom: Math.max(12, window.innerHeight - rect.top + 7) },
      });
    } else {
      setPopPos({
        side: "bottom",
        style: { left, top: Math.max(52, rect.bottom + 7) },
      });
    }
  }, [popoverOpen]);

  useEffect(() => {
    if (!popoverOpen) return;
    st.inspectSessionsGit(s.sessionId);
    const onDown = (e: MouseEvent) => {
      const target = e.target as Node;
      if (!wrapRef.current?.contains(target) && !popRef.current?.contains(target)) {
        setPopoverOpen(false);
      }
    };
    const onKey = (e: KeyboardEvent) => {
      if (e.key === "Escape") {
        e.stopPropagation();
        setPopoverOpen(false);
      }
    };
    const onScroll = (e: Event) => {
      const target = e.target as Element;
      // Another pane scrolls by itself while its session writes.
      const pane = wrapRef.current?.closest(".pane");
      if (popRef.current?.contains(target) || (pane && !pane.contains(target) && !target.contains(pane))) return;
      setPopoverOpen(false);
    };
    const onResize = () => setPopoverOpen(false);
    window.addEventListener("mousedown", onDown, true);
    window.addEventListener("keydown", onKey, true);
    window.addEventListener("scroll", onScroll, true);
    window.addEventListener("resize", onResize);
    return () => {
      window.removeEventListener("mousedown", onDown, true);
      window.removeEventListener("keydown", onKey, true);
      window.removeEventListener("scroll", onScroll, true);
      window.removeEventListener("resize", onResize);
    };
  }, [popoverOpen, s.sessionId, st]);

  if (!branch && prCount <= 0 && !hasChanges) return null;

  const links = resolveGitLinks({
    kind: deliveryKind(gitState),
    prKind: pullRequestKind(prNum, prState),
    branch: branch || gs?.branch,
    targetRef: gs?.targetRef,
    headCommit: gs?.headCommit,
    prUrl: primaryPr?.url || (untrackedPushed ? undefined : gs?.prUrl),
    repoUrl: gs?.repoUrl,
  });
  const primaryGitUrl = links.prUrl || links.compareUrl || links.branchUrl || links.repoUrl;

  let leftIcon: IconName = "branch";
  let leftTone = "";
  if (prNum > 0) {
    if (prState === PullRequestState.MERGED || (prCount <= 1 && gitState === GitState.MERGED)) {
      leftIcon = "gitMerged";
      leftTone = "merged";
    } else if (prState === PullRequestState.DRAFT || prState === PullRequestState.CLOSED) {
      leftIcon = "gitPushed";
      leftTone = "muted";
    } else {
      leftIcon = "gitPushed";
      leftTone = "pushed";
    }
  } else if (!branch) {
    leftIcon = "folder";
  } else if (gitState === GitState.MERGED) {
    leftTone = "merged";
  } else if (gitState === GitState.PUSHED) {
    leftTone = "pushed";
  } else if (gitState === GitState.UNPUSHED) {
    leftTone = "unpushed";
  } else if (gitState === GitState.DIRTY) {
    leftTone = "dirty";
  }

  const localAheadDot =
    prNum > 0 && (gitState === GitState.DIRTY || gitState === GitState.UNPUSHED)
      ? gitState === GitState.DIRTY
        ? "dirty"
        : "unpushed"
      : "";

  const worktreePath = s.workspaceStrategy?.worktreePath ?? "";
  const folderPath = worktreePath || projectPath;

  const openWorkspaceFolder = (to: "files" | "terminal") => {
    setPopoverOpen(false);
    if (window.hermesh?.openSessionFolder) void window.hermesh.openSessionFolder(s.sessionId, to);
    else if (folderPath) window.hermesh?.openFolder(folderPath, to);
  };

  const handleLeftClick = (e: ReactMouseEvent<HTMLButtonElement>) => {
    if ((e.metaKey || e.ctrlKey) && primaryGitUrl) {
      e.preventDefault();
      window.hermesh?.openExternal(primaryGitUrl);
      return;
    }
    setPopoverOpen((v) => !v);
  };

  const handleLeftAuxClick = (e: ReactMouseEvent<HTMLButtonElement>) => {
    if (e.button === 1 && primaryGitUrl) {
      e.preventDefault();
      window.hermesh?.openExternal(primaryGitUrl);
    }
  };

  const handleChangesClick = () => {
    setPopoverOpen(false);
    const p = panelOf(s.sessionId);
    if (changesActive) {
      setPanelOpen(p, false);
      return;
    }
    openChanges(p);
  };

  const showDeliveryCard = hasGitDeliveryBox(s);
  const choices =
    onAsk && !gs?.members.length ? gitActionChoices(deliveryKind(gitState), pullRequestKind(prNum, prState), Boolean(branch)) : null;
  const runAction = (a: GitAction) => {
    setPopoverOpen(false);
    onAsk?.(tc(`git.ask.${a}`));
  };
  const showFolderActs = machineLocal && Boolean(folderPath);
  const finderKey =
    window.hermesh?.platform === "win32"
      ? "inspector.openInExplorer"
      : window.hermesh?.platform === "linux"
        ? "inspector.openInFinder_linux"
        : "inspector.openInFinder";
  const folderTools = showFolderActs ? (
    <span className="gc-pop-tools">
      <button
        type="button"
        className="gc-tbtn"
        data-testid="session-git-open-finder"
        title={ts(finderKey)}
        aria-label={ts(finderKey)}
        onClick={() => openWorkspaceFolder("files")}
      >
        <Icon name="folder" />
      </button>
      <button
        type="button"
        className="gc-tbtn"
        data-testid="session-git-open-terminal"
        title={ts("inspector.openInTerminal")}
        aria-label={ts("inspector.openInTerminal")}
        onClick={() => openWorkspaceFolder("terminal")}
      >
        <Icon name="terminal" />
      </button>
    </span>
  ) : null;

  const prListSummary = prs
    .filter((p) => p.number > 0)
    .map((p) => `#${p.number}`)
    .join(", ");
  const capsuleTitle =
    prNum > 0
      ? branch
        ? `${prListSummary || `#${prNum}`} · ${branch}`
        : prListSummary || `#${prNum}`
      : branch || ts("files.tree");

  return (
    <div className="gc-row" ref={wrapRef} data-testid="session-git-capsule">
      <div className="gc-track">
        <button
          ref={branchBtnRef}
          type="button"
          className={`gc-seg gc-left ${popoverOpen ? "on" : ""}`}
          data-testid="session-git-capsule-branch"
          aria-haspopup="dialog"
          aria-expanded={popoverOpen}
          title={capsuleTitle}
          onClick={handleLeftClick}
          onAuxClick={handleLeftAuxClick}
        >
          <Icon name={leftIcon} className={`gc-ic ${leftTone}`} />
          {prNum > 0 ? (
            <>
              <span className="gc-pr">#{prNum}</span>
              {prCount > 1 && <span className="gc-pr-more">+{prCount - 1}</span>}
            </>
          ) : branch ? (
            <BranchMiddleText text={branch} />
          ) : (
            <span className="gc-folder">{ts("files.tree")}</span>
          )}
          {localAheadDot && <span className={`gc-dot ${localAheadDot}`} aria-hidden="true" />}
        </button>
        {hasChanges && (
          <>
            <span className="gc-sep" aria-hidden="true" />
            <button
              type="button"
              className={`gc-seg gc-right ${changesActive ? "on" : ""}`}
              data-testid="session-git-capsule-changes"
              aria-pressed={changesActive}
              title={filesChanged > 0 ? ts("files.changesCount", { count: filesChanged }) : ts("files.changes")}
              onClick={handleChangesClick}
            >
              {ins > 0 || del > 0 ? (
                <>
                  {(ins > 0 || del === 0) && <span className="gc-add">+{ins.toLocaleString()}</span>}
                  {del > 0 && <span className="gc-del">−{del.toLocaleString()}</span>}
                </>
              ) : (
                <span className="gc-files">{ts("files.changesCount", { count: filesChanged })}</span>
              )}
            </button>
          </>
        )}
      </div>

      {popoverOpen &&
        createPortal(
          <div
            ref={popRef}
            className="gc-pop"
            role="dialog"
            aria-label={ts("inspector.branchMenu")}
            data-testid="session-git-popover"
            data-side={popPos?.side ?? "top"}
            style={popPos?.style ?? { visibility: "hidden" }}
          >
            {showDeliveryCard ? (
              <GitDeliveryBox
                s={s}
                showHint={false}
                showDiff={false}
                showCreatePr={false}
                headerActions={folderTools}
                actions={
                  choices && (
                    <GitQuickActions
                      choices={choices}
                      compareUrl={links.compareUrl}
                      onRun={runAction}
                      onOpenUrl={(url) => {
                        setPopoverOpen(false);
                        window.hermesh?.openExternal(url);
                      }}
                    />
                  )
                }
              />
            ) : (
              <div className="shover-git clean">
                <div className="shover-git-top">
                  <Icon name={branch ? "check" : "folder"} />
                  <span className="shover-state">{branch ? tc("git.hoverClean") : ts("inspector.notRepo")}</span>
                  {folderTools}
                </div>
                {branch && (
                  <div className="shover-row shover-row-branch">
                    <Icon name="branch" className="sm" />
                    <code className="shover-ref" title={branch}>
                      <BranchMiddleText text={branch} />
                    </code>
                  </div>
                )}
              </div>
            )}
          </div>,
          document.body,
        )}
    </div>
  );
}
