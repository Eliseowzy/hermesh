import { Fragment, useEffect, useMemo, useState } from "react";
import { useTranslation } from "react-i18next";
import { groupChangedFiles, groupChangesByRepo, parseUnifiedDiff, type ChangedDirGroup, type ChangedFileEntry, type ChangedRepoGroup, type DiffFile } from "@hermesh/core";
import { fileAppearance, fileView, splitFileName } from "@hermesh/her-client";
import type { Checkpoint, CheckpointFile } from "@hermesh/proto/session";
import { sessions } from "../../api";
import { FileIcon, Icon } from "../../icons";
import { useStore } from "../../store";
import { baseName, type FilesHome } from "./files";
import { Loading } from "./FileView";
import { fileMenu, openSessionFile } from "./open";
import { refreshTab, setChangesPath, setChangesScope, setTree, type Panel, type Tab } from "./panel";

type SummaryState = {
  loading: boolean;
  failed: boolean;
  files: ChangedFileEntry[];
};

function toEntries(files: readonly CheckpointFile[] | undefined): ChangedFileEntry[] {
  if (!files) return [];
  return files.map((f) => ({
    path: f.path,
    status: f.status || "M",
    additions: f.additions,
    deletions: f.deletions,
    projectId: f.projectId || undefined,
  }));
}

function sumEntries(files: readonly ChangedFileEntry[]): { add: number; del: number } {
  let add = 0;
  let del = 0;
  for (const f of files) {
    add += f.additions;
    del += f.deletions;
  }
  return { add, del };
}

export function useChangesState(
  home: FilesHome,
  tab: Tab,
  checkpoints?: readonly Checkpoint[],
) {
  const latestTurn = useMemo(() => {
    let maxOrd = 0;
    for (const cp of checkpoints ?? []) {
      if (cp.runOrdinal > maxOrd) maxOrd = cp.runOrdinal;
    }
    return maxOrd;
  }, [checkpoints]);

  const effectiveTurn = tab.changesTurn && tab.changesTurn > 0 ? tab.changesTurn : latestTurn;
  const scope: "turn" | "all" = tab.changesScope === "turn" && effectiveTurn > 0 ? "turn" : "all";
  const turnCp = useMemo(
    () => checkpoints?.find((c) => c.runOrdinal === effectiveTurn),
    [checkpoints, effectiveTurn],
  );

  const [allSummary, setAllSummary] = useState<SummaryState>({ loading: true, failed: false, files: [] });
  const [turnSummary, setTurnSummary] = useState<SummaryState | null>(null);

  useEffect(() => {
    let cancelled = false;
    setAllSummary((prev) => ({ ...prev, loading: true, failed: false }));
    sessions
      .getDiff({ sessionId: home.session, machineId: home.machine, statOnly: true })
      .then((res) => {
        if (cancelled) return;
        setAllSummary({ loading: false, failed: false, files: toEntries(res.files) });
      })
      .catch(() => {
        if (cancelled) return;
        setAllSummary({ loading: false, failed: true, files: [] });
      });
    return () => {
      cancelled = true;
    };
  }, [home.session, home.machine, tab.reload, checkpoints?.length]);

  useEffect(() => {
    if (effectiveTurn <= 0) {
      setTurnSummary(null);
      return;
    }
    let cancelled = false;
    setTurnSummary({
      loading: true,
      failed: false,
      files: toEntries(turnCp?.files),
    });
    sessions
      .getDiff({ sessionId: home.session, machineId: home.machine, turn: effectiveTurn, statOnly: true })
      .then((res) => {
        if (cancelled) return;
        setTurnSummary({ loading: false, failed: false, files: toEntries(res.files) });
      })
      .catch(() => {
        if (cancelled) return;
        setTurnSummary({
          loading: false,
          failed: !turnCp,
          files: toEntries(turnCp?.files),
        });
      });
    return () => {
      cancelled = true;
    };
  }, [home.session, home.machine, effectiveTurn, tab.reload, turnCp]);

  const activeSummary = scope === "turn" && turnSummary ? turnSummary : allSummary;
  const turnCount = turnSummary ? turnSummary.files.length : (turnCp?.files.length ?? 0);
  const allCount = allSummary.files.length;

  return {
    scope,
    effectiveTurn,
    turnRunId: turnCp?.runId ?? "",
    activeSummary,
    turnCount,
    allCount,
  };
}

export function ChangesBar({
  home,
  p,
  tab,
  state,
}: {
  home: FilesHome;
  p: Panel;
  tab: Tab;
  state: ReturnType<typeof useChangesState>;
}) {
  const { t } = useTranslation("session");
  const st = useStore();
  const path = tab.changesPath ?? "";

  if (path) {
    const fileEntry = state.activeSummary.files.find((f) => f.path === path);
    const name = baseName(path);
    const run = state.scope === "turn" ? state.turnRunId : "";
    const file = { session: home.session, run, path };
    return (
      <div className="sfp-bar chg-bar">
        <button
          type="button"
          className="sfp-back"
          data-testid="changes-back-btn"
          onClick={() => setChangesPath(p, tab, "")}
        >
          ← {t("files.changesList")}
        </button>
        <span className="sfp-path" title={path}>
          <span dir="ltr">
            {path.slice(0, path.lastIndexOf("/") + 1)}
            <b>{name}</b>
          </span>
        </span>
        {fileEntry && (
          <span className="chg-bar-stat">
            <span className="add">+{fileEntry.additions}</span>
            {fileEntry.deletions > 0 && <span className="del">−{fileEntry.deletions}</span>}
          </span>
        )}
        <button
          type="button"
          className="tb"
          aria-label={t("files.open")}
          title={t("files.open")}
          onClick={() => openSessionFile(st, home, file)}
        >
          <Icon name={fileView(path) === "page" ? "web" : "ext"} />
        </button>
        <button
          type="button"
          className={`tb ${tab.tree ? "on" : ""}`}
          aria-label={t("files.toggleTree")}
          title={t("files.toggleTree")}
          aria-pressed={tab.tree}
          onClick={() => setTree(p, tab, !tab.tree)}
        >
          <Icon name="tree" />
        </button>
        <button
          type="button"
          className="tb"
          aria-label={t("files.more")}
          title={t("files.more")}
          onClick={() => void fileMenu(st, home, file, "", { open: () => openSessionFile(st, home, file) })}
        >
          <Icon name="more" />
        </button>
      </div>
    );
  }

  const totals = sumEntries(state.activeSummary.files);
  return (
    <div className="sfp-bar chg-bar">
      {state.effectiveTurn > 0 ? (
        <div className="chg-seg" role="group" aria-label={t("files.changes")}>
          <button
            type="button"
            className={state.scope === "turn" ? "on" : ""}
            aria-pressed={state.scope === "turn"}
            data-testid="changes-scope-turn"
            onClick={() => setChangesScope(p, tab, "turn", state.effectiveTurn)}
          >
            {t("files.changesTurn", { count: state.turnCount })}
          </button>
          <button
            type="button"
            className={state.scope === "all" ? "on" : ""}
            aria-pressed={state.scope === "all"}
            data-testid="changes-scope-all"
            onClick={() => setChangesScope(p, tab, "all", state.effectiveTurn)}
          >
            {t("files.changesAll", { count: state.allCount })}
          </button>
        </div>
      ) : (
        <span className="sfp-path">
          <b>{t("files.changesAll", { count: state.allCount })}</b>
        </span>
      )}
      <span className="sfp-fill" />
      {state.activeSummary.files.length > 0 && (
        <span className="chg-bar-stat">
          <span className="add">+{totals.add}</span>
          {totals.del > 0 && <span className="del">−{totals.del}</span>}
        </span>
      )}
      <button
        type="button"
        className="tb"
        aria-label={t("files.refresh")}
        title={t("files.refresh")}
        onClick={() => refreshTab(p, tab)}
      >
        <Icon name="retry" />
      </button>
    </div>
  );
}

export function ChangesBody({
  home,
  p,
  tab,
  state,
}: {
  home: FilesHome;
  p: Panel;
  tab: Tab;
  state: ReturnType<typeof useChangesState>;
}) {
  const { t } = useTranslation("session");
  const st = useStore();
  const [query, setQuery] = useState("");
  const [closedDirs, setClosedDirs] = useState<Record<string, boolean>>({});
  const selectedPath = tab.changesPath ?? "";

  // A project group session's changes under each repository first (docs/project-groups.md §3.5).
  const sections = useMemo((): { repo?: ChangedRepoGroup; groups: ChangedDirGroup[] }[] => {
    const q = selectedPath ? "" : query;
    const repos = groupChangesByRepo(state.activeSummary.files);
    if (!repos) return [{ groups: groupChangedFiles(state.activeSummary.files, q) }];
    return repos.map((repo) => ({ repo, groups: groupChangedFiles(repo.files, q) })).filter((x) => x.groups.length > 0);
  }, [state.activeSummary.files, selectedPath, query]);

  const toggleGroup = (dir: string) => {
    setClosedDirs((prev) => ({ ...prev, [dir]: !prev[dir] }));
  };

  const renderGroups = (compact: boolean) => {
    if (state.activeSummary.loading && state.activeSummary.files.length === 0) {
      return <Loading />;
    }
    if (state.activeSummary.failed && state.activeSummary.files.length === 0) {
      return <div className="sfp-empty">{t("files.changesFailed")}</div>;
    }
    if (state.activeSummary.files.length === 0) {
      return <div className="sfp-empty">{t("files.changesEmpty")}</div>;
    }
    if (sections.every((x) => x.groups.length === 0)) {
      return <div className="sfp-empty">{t("files.changesNoMatch")}</div>;
    }
    const run = state.scope === "turn" ? state.turnRunId : "";
    return sections.map((sec) => (
      <Fragment key={sec.repo?.projectId ?? ""}>
        {sec.repo && (
          <div className="chg-repo" data-testid="changes-repo" title={sec.repo.projectId}>
            <Icon name="layers" />
            <span className="chg-repo-name">{sec.repo.projectId}</span>
            {!compact && (
              <span className="chg-f-stat">
                <span className="add">+{sec.repo.additions}</span>
                {sec.repo.deletions > 0 && <span className="del">−{sec.repo.deletions}</span>}
              </span>
            )}
          </div>
        )}
        {renderDirs(sec.groups, compact, run)}
      </Fragment>
    ));
  };

  const renderDirs = (groups: ChangedDirGroup[], compact: boolean, run: string) => {
    return groups.map((g) => {
      const closed = Boolean(closedDirs[g.dir]) && (compact || !query.trim());
      const dirTitle = g.dir === "." ? t("files.changesRoot") : compact ? baseName(g.dir) : g.dir;
      return (
        <div key={g.dir} className={`chg-group ${closed ? "closed" : ""}`}>
          <button
            type="button"
            className="chg-dir"
            title={g.dir === "." ? t("files.changesRoot") : g.dir}
            onClick={() => toggleGroup(g.dir)}
          >
            <Icon name="chevD" className="chg-dir-chev" />
            {!compact && <FileIcon name={g.dir === "." ? "src" : g.dir} dir open={!closed} />}
            <span className="chg-dir-path">{dirTitle}</span>
            <span className="chg-dir-cnt">{g.files.length}</span>
          </button>
          {!closed &&
            g.files.map((f) => {
              const fname = baseName(f.path);
              const parts = splitFileName(fname, false);
              const app = fileAppearance(fname, false);
              const active = selectedPath === f.path;
              return (
                <button
                  key={f.path}
                  type="button"
                  className={`chg-row ${active ? "on" : ""} ${app.dimmed ? "dim" : ""} ${compact ? "compact" : ""}`}
                  title={f.path}
                  data-path={f.path}
                  data-testid="changes-file-row"
                  onClick={() => setChangesPath(p, tab, f.path)}
                  onContextMenu={(e) => {
                    e.preventDefault();
                    e.stopPropagation();
                    const file = { session: home.session, run, path: f.path };
                    void fileMenu(st, home, file, "", { open: () => openSessionFile(st, home, file) });
                  }}
                >
                  <FileIcon name={fname} />
                  <span className="chg-f-name">
                    <span className="chg-f-stem">{parts.stem}</span>
                    {parts.sub && <span className="chg-f-sub">{parts.sub}</span>}
                    {parts.ext && <span className="chg-f-ext">{parts.ext}</span>}
                  </span>
                  {!compact && (
                    <span className="chg-f-stat">
                      <span className="add">+{f.additions}</span>
                      {f.deletions > 0 && <span className="del">−{f.deletions}</span>}
                    </span>
                  )}
                </button>
              );
            })}
        </div>
      );
    });
  };

  if (!selectedPath) {
    return (
      <div className="sfp-main chg-list-wrap" data-testid="changes-list">
        {state.activeSummary.files.length > 0 && (
          <div className="chg-search">
            <Icon name="search" />
            <input
              value={query}
              placeholder={t("files.changesFilter")}
              aria-label={t("files.changesFilter")}
              onChange={(e) => setQuery(e.target.value)}
            />
            {query && (
              <button type="button" className="chg-search-clear" aria-label={t("markdown.close")} onClick={() => setQuery("")}>
                <Icon name="x" />
              </button>
            )}
          </div>
        )}
        <div className="chg-groups">{renderGroups(false)}</div>
      </div>
    );
  }

  return (
    <>
      <div className="sfp-main">
        <SingleFileDiff
          home={home}
          turn={state.scope === "turn" ? state.effectiveTurn : 0}
          path={selectedPath}
          reload={tab.reload}
        />
      </div>
      {tab.tree && (
        <div className="sft chg-rail" data-testid="changes-rail">
          {renderGroups(true)}
        </div>
      )}
    </>
  );
}

function SingleFileDiff({
  home,
  turn,
  path,
  reload,
}: {
  home: FilesHome;
  turn: number;
  path: string;
  reload: number;
}) {
  const { t } = useTranslation("session");
  const [state, setState] = useState<{ loading: boolean; failed: boolean; file: DiffFile | null }>({
    loading: true,
    failed: false,
    file: null,
  });

  useEffect(() => {
    let cancelled = false;
    setState({ loading: true, failed: false, file: null });
    sessions
      .getDiff({
        sessionId: home.session,
        machineId: home.machine,
        turn,
        path,
      })
      .then((res) => {
        if (cancelled) return;
        const parsed = parseUnifiedDiff(res.diff);
        const match = parsed.find((f) => f.path === path) ?? parsed[0] ?? null;
        setState({ loading: false, failed: false, file: match });
      })
      .catch(() => {
        if (cancelled) return;
        setState({ loading: false, failed: true, file: null });
      });
    return () => {
      cancelled = true;
    };
  }, [home.session, home.machine, turn, path, reload]);

  if (state.loading) return <Loading />;
  if (state.failed) return <div className="sfp-empty">{t("files.changesFailed")}</div>;
  if (!state.file) return <div className="sfp-empty">{t("files.changesEmpty")}</div>;
  if (state.file.binary) return <div className="sfp-empty">{t("files.binary")}</div>;

  return (
    <div className="chg-diff sel-text" data-testid="changes-diff">
      {state.file.hunks.map((hunk, hi) => (
        <div key={hi} className="chg-hunk">
          <div className="chg-hunk-hdr">{hunk.header}</div>
          {hunk.lines.map((line, li) => (
            <div key={li} className={`chg-dl ${line.kind}`}>
              <span className="chg-ln">{line.new ?? line.old ?? ""}</span>
              <span className="chg-tx">
                {line.kind === "added" ? "+" : line.kind === "removed" ? "-" : line.kind === "context" ? " " : ""}
                {line.text}
              </span>
            </div>
          ))}
        </div>
      ))}
    </div>
  );
}
