import { useEffect, useMemo, useState, useSyncExternalStore } from "react";
import type { TFunction } from "i18next";
import { useTranslation } from "react-i18next";
import type { Machine } from "@hermesh/proto/local";
import { WorkspaceBlock, type ListWorkspacesResponse, type Workspace } from "@hermesh/proto/machine";
import { agoText, dateOf } from "@hermesh/core";
import { Mark } from "@hermesh/ui";
import { local } from "../api";
import { Icon } from "../icons";
import { machineAnswers, needsUpdate } from "../skew";
import { errorText, useNow, useStore, type Store } from "../store";
import { SRow, Switch } from "./common";
import { envTitle, formatSize } from "./Environment";

// An environment's storage (docs/settings-environments.md §5.7): minimal summary card with
// one Clean Up sheet + native auto-release switch, and an integrated sortable/filterable
// worktrees table backed by cache-first stale-while-revalidate loading.

const STALE_AFTER_MS = 60_000;

export const sum = (ws: Workspace[]) => ws.reduce((n, w) => n + Number(w.sizeBytes), 0);
export const isSafe = (w: Workspace) => w.block === WorkspaceBlock.UNSPECIFIED;
export const isReview = (w: Workspace) => w.block === WorkspaceBlock.CHANGES || w.block === WorkspaceBlock.LOCAL_FILES;
export const canSelect = (w: Workspace) => isSafe(w) || isReview(w);

interface MachineStorageSlot {
  res?: ListWorkspacesResponse;
  error?: unknown;
  loading: boolean;
  refreshing: boolean;
  inflight?: { fresh: boolean; ctrl: AbortController; promise: Promise<void> };
}

const slots = new Map<string, MachineStorageSlot>();
const listeners = new Set<() => void>();
const emptySlot: MachineStorageSlot = { loading: false, refreshing: false };

function emit() {
  for (const fn of listeners) fn();
}

function subscribe(fn: () => void) {
  listeners.add(fn);
  return () => listeners.delete(fn);
}

function getSlot(machineId: string): MachineStorageSlot {
  return slots.get(machineId) ?? emptySlot;
}

function updateSlot(machineId: string, patch: Partial<MachineStorageSlot>) {
  const cur = slots.get(machineId) ?? { loading: false, refreshing: false };
  slots.set(machineId, { ...cur, ...patch });
  emit();
}

export function loadMachineWorkspaces(machineId: string, fresh: boolean, signal?: AbortSignal): Promise<void> {
  const cur = slots.get(machineId);
  if (cur?.inflight) {
    if (cur.inflight.fresh || !fresh) return cur.inflight.promise;
    cur.inflight.ctrl.abort();
  }
  const ctrl = new AbortController();
  const onAbort = () => ctrl.abort();
  signal?.addEventListener("abort", onAbort, { once: true });

  const hasRes = !!cur?.res;
  updateSlot(machineId, {
    loading: !hasRes,
    refreshing: hasRes && fresh,
  });

  const promise = (async () => {
    try {
      const res = await local.listWorkspaces({ machineId, cached: !fresh }, { signal: ctrl.signal });
      updateSlot(machineId, { res, error: undefined });
    } catch (e) {
      if (!ctrl.signal.aborted) {
        updateSlot(machineId, { error: e });
      }
    } finally {
      signal?.removeEventListener("abort", onAbort);
      const latest = slots.get(machineId);
      if (latest?.inflight?.ctrl === ctrl) {
        updateSlot(machineId, { loading: false, refreshing: false, inflight: undefined });
      }
    }
  })();

  updateSlot(machineId, { inflight: { fresh, ctrl, promise } });
  return promise;
}

/**
 * Cache-first workspaces hook:
 * - cached=true (Environment overview): reads persisted cache without forcing a disk scan.
 * - cached=false (Storage page): renders cached data immediately, then revalidates in the
 *   background only when the snapshot is older than 60s; manual reload(true) forces a fresh check.
 */
export function useWorkspaces(m: Machine, cached: boolean, enabled = true) {
  const slot = useSyncExternalStore(subscribe, () => getSlot(m.machineId));

  useEffect(() => {
    if (!enabled) return;
    const ctrl = new AbortController();
    void (async () => {
      const existing = slots.get(m.machineId)?.res;
      if (!existing) {
        await loadMachineWorkspaces(m.machineId, false, ctrl.signal);
      }
      if (ctrl.signal.aborted || cached) return;
      const afterCache = slots.get(m.machineId)?.res;
      const scannedDate = dateOf(afterCache?.scannedAt);
      const age = scannedDate ? Date.now() - scannedDate.getTime() : Infinity;
      if (!afterCache || age > STALE_AFTER_MS) {
        await loadMachineWorkspaces(m.machineId, true, ctrl.signal);
      }
    })();
    return () => ctrl.abort();
  }, [m.machineId, cached, enabled]);

  const reload = (fresh: boolean) => loadMachineWorkspaces(m.machineId, fresh);
  return { res: slot.res, error: slot.error, loading: slot.loading, refreshing: slot.refreshing, reload };
}

/** Quiet refresh button in the Settings title bar when viewing Storage. */
export function StorageRefresh({ machineId }: { machineId: string }) {
  const { t } = useTranslation("settings");
  const st = useStore();
  const m = st.machines.find((x) => x.machineId === machineId);
  const slot = useSyncExternalStore(subscribe, () => getSlot(machineId));
  if (!m || (!m.online && !m.local) || machineAnswers(m, "ListWorkspaces") === false) return null;
  const spinning = slot.loading || slot.refreshing;
  return (
    <div className="st-top-bar">
      {slot.refreshing && <span>{t("storage.updating")}</span>}
      <button
        className={`set-nb st-refresh ${spinning ? "spin" : ""}`}
        aria-label={t("storage.refresh")}
        title={t("storage.refresh")}
        disabled={spinning}
        onClick={() => void loadMachineWorkspaces(machineId, true)}
      >
        <Icon name="retry" />
      </button>
    </div>
  );
}

/** Why a worktree cannot be safely restored from its branch alone. */
export function blockText(t: TFunction<"settings">, w: Workspace): string {
  switch (w.block) {
    case WorkspaceBlock.BUSY:
      return t("storage.busy");
    case WorkspaceBlock.CHANGES:
      return w.blockPath ? t("storage.changesPath", { path: w.blockPath }) : t("storage.changes");
    case WorkspaceBlock.LOCAL_FILES:
      return t("storage.localFiles", { path: w.blockPath });
    default:
      return t("storage.unverified");
  }
}

async function release(st: Store, t: TFunction<"settings">, m: Machine, ws: Workspace[], force: boolean) {
  try {
    const res = await local.releaseWorkspaces({
      machineId: m.machineId,
      sessionIds: ws.map((w) => w.sessionId),
      force,
    });
    const done = res.results.filter((r) => r.released).length;
    const kept = res.results.length - done;
    if (done === 1 && ws.length === 1) st.show(t("storage.releasedOne", { title: ws[0].title || ws[0].sessionId }));
    else if (done > 0) st.show(t("storage.released", { count: done }));
    if (kept > 0) st.show(t("storage.keptSome", { count: kept }));
  } catch (e) {
    st.show(errorText(e));
  }
  await loadMachineWorkspaces(m.machineId, false);
}

type FilterKind = "all" | "safe" | "review";
type SortKind = "size" | "recent";
type ModalState = { kind: "clean"; choice: "safe" | "all" } | { kind: "selected" } | null;

export function Storage({ m }: { m: Machine }) {
  const { t } = useTranslation("settings");
  const st = useStore();
  const now = useNow(60_000);
  const answers = machineAnswers(m, "ListWorkspaces");
  const { res, error, loading } = useWorkspaces(m, false, answers !== false);

  const [filter, setFilter] = useState<FilterKind>("all");
  const [project, setProject] = useState("all");
  const [sort, setSort] = useState<SortKind>("size");
  const [picked, setPicked] = useState<string[]>([]);
  const [modal, setModal] = useState<ModalState>(null);
  const [busyAction, setBusyAction] = useState(false);

  const ws = res?.workspaces ?? [];
  const safeList = useMemo(() => ws.filter(isSafe), [ws]);
  const reviewList = useMemo(() => ws.filter(isReview), [ws]);
  const idleAll = useMemo(() => ws.filter(canSelect), [ws]);
  const busyCount = useMemo(() => ws.filter((w) => w.block === WorkspaceBlock.BUSY).length, [ws]);

  useEffect(() => {
    if (filter === "review" && reviewList.length === 0) setFilter("all");
  }, [filter, reviewList.length]);

  useEffect(() => {
    const valid = new Set(idleAll.map((w) => w.sessionId));
    setPicked((prev) => {
      const next = prev.filter((id) => valid.has(id));
      return next.length === prev.length ? prev : next;
    });
  }, [idleAll]);

  useEffect(() => {
    if (!modal) return;
    const onKey = (e: KeyboardEvent) => {
      if (e.key !== "Escape") return;
      e.preventDefault();
      e.stopPropagation();
      setModal(null);
    };
    window.addEventListener("keydown", onKey, true);
    return () => window.removeEventListener("keydown", onKey, true);
  }, [modal]);

  if (answers === false || (error && needsUpdate(error))) {
    return (
      <div className="form">
        <div className="set-banner" role="status">
          <Icon name="info" />
          <div className="ft">{t("storage.needsUpdate", { name: m.machineName })}</div>
        </div>
      </div>
    );
  }

  if (!res) {
    return (
      <div className="form">
        <div className="fgroup">
          <div className="frow muted" role="status">
            {loading && <Mark size={14} variant="seq" />}
            {error ? errorText(error) : t("storage.scanning")}
          </div>
        </div>
      </div>
    );
  }

  const projects = [...new Set(ws.map((w) => w.projectId))].sort(
    (a, b) => sum(ws.filter((w) => w.projectId === b)) - sum(ws.filter((w) => w.projectId === a)),
  );
  const activeProject = project !== "all" && !projects.includes(project) ? "all" : project;

  const rows = ws
    .filter((w) => {
      if (activeProject !== "all" && w.projectId !== activeProject) return false;
      if (filter === "safe") return isSafe(w);
      if (filter === "review") return isReview(w);
      return true;
    })
    .sort((a, b) => {
      if (sort === "recent") {
        const ta = dateOf(a.lastActive)?.getTime() ?? 0;
        const tb = dateOf(b.lastActive)?.getTime() ?? 0;
        if (tb !== ta) return tb - ta;
      }
      return Number(b.sizeBytes) - Number(a.sizeBytes);
    });

  const selectableRows = rows.filter(canSelect);
  const pickedSet = new Set(picked);
  const selectedVisibleCount = selectableRows.filter((w) => pickedSet.has(w.sessionId)).length;
  const allVisibleSelected = selectableRows.length > 0 && selectedVisibleCount === selectableRows.length;
  const someVisibleSelected = selectedVisibleCount > 0 && !allVisibleSelected;

  const selAll = idleAll.filter((w) => pickedSet.has(w.sessionId));
  const selForce = selAll.some(isReview);
  const total = sum(ws);
  const hasFreeDisk = res.diskFreeBytes > 0n;
  const revealPath = selAll[0]?.path ?? rows[0]?.path ?? ws[0]?.path ?? "";

  const toggleAuto = (on: boolean) =>
    void st.run(async () => {
      await local.setWorkspacePolicy({ machineId: m.machineId, autoRelease: on });
      await loadMachineWorkspaces(m.machineId, false);
    });

  const toggleAllVisible = () => {
    if (selectableRows.length === 0) return;
    if (allVisibleSelected) {
      const vis = new Set(selectableRows.map((w) => w.sessionId));
      setPicked(picked.filter((id) => !vis.has(id)));
    } else {
      const next = new Set(picked);
      for (const w of selectableRows) next.add(w.sessionId);
      setPicked([...next]);
    }
  };

  const toggleRow = (w: Workspace) => {
    if (!canSelect(w)) return;
    setPicked(pickedSet.has(w.sessionId) ? picked.filter((id) => id !== w.sessionId) : [...picked, w.sessionId]);
  };

  const runRelease = async (targets: Workspace[], force: boolean) => {
    if (busyAction || targets.length === 0) return;
    setBusyAction(true);
    try {
      await release(st, t, m, targets, force);
      const removed = new Set(targets.map((w) => w.sessionId));
      setPicked((prev) => prev.filter((id) => !removed.has(id)));
      setModal(null);
    } finally {
      setBusyAction(false);
    }
  };

  return (
    <div className="form st-pane">
      <div className="fgroup" aria-label={t("storage.title")}>
        <div className="st-sum">
          <div>
            <div className="st-num">{formatSize(total)}</div>
            <div className="st-sub">
              {hasFreeDisk
                ? t(m.local ? "storage.summaryLocal" : "storage.summaryRemote", {
                    count: ws.length,
                    free: formatSize(res.diskFreeBytes),
                  })
                : t("storage.dirs", { count: ws.length })}
            </div>
          </div>
          <button
            className="btn"
            disabled={idleAll.length === 0}
            onClick={() => setModal({ kind: "clean", choice: safeList.length > 0 ? "safe" : "all" })}
          >
            {t("storage.cleanButton")}
          </button>
        </div>
        <SRow title={t("storage.autoTitle")} desc={t("storage.autoDesc")}>
          <Switch on={res.autoRelease} label={t("storage.autoTitle")} set={toggleAuto} />
        </SRow>
      </div>

      <div>
        <div className="fgroup st-card">
          <div className="st-top">
            <div className="st-tabs" role="tablist" aria-label={t("storage.title")}>
              <button
                className={`st-tab ${filter === "all" ? "on" : ""}`}
                role="tab"
                aria-selected={filter === "all"}
                onClick={() => setFilter("all")}
              >
                {t("storage.filterAll", { count: ws.length })}
              </button>
              <button
                className={`st-tab ${filter === "safe" ? "on" : ""}`}
                role="tab"
                aria-selected={filter === "safe"}
                onClick={() => setFilter("safe")}
              >
                {t("storage.filterSafe", { count: safeList.length })}
              </button>
              {reviewList.length > 0 && (
                <button
                  className={`st-tab ${filter === "review" ? "on" : ""}`}
                  role="tab"
                  aria-selected={filter === "review"}
                  onClick={() => setFilter("review")}
                >
                  {t("storage.filterReview", { count: reviewList.length })}
                </button>
              )}
            </div>
            {projects.length > 1 && (
              <select
                className="st-proj"
                aria-label={t("env.projects")}
                value={activeProject}
                onChange={(e) => setProject(e.target.value)}
              >
                <option value="all">{t("storage.allProjects")}</option>
                {projects.map((p) => (
                  <option key={p} value={p}>
                    {p}
                  </option>
                ))}
              </select>
            )}
          </div>

          {rows.length === 0 ? (
            <div className="st-empty">{ws.length === 0 ? t("storage.empty") : t("storage.emptyFilter")}</div>
          ) : (
            <>
              <div className="st-th">
                <button
                  className={`st-chk ${allVisibleSelected ? "all" : someVisibleSelected ? "some" : ""}`}
                  aria-label={t("storage.selectAll")}
                  disabled={selectableRows.length === 0}
                  onClick={toggleAllVisible}
                >
                  {allVisibleSelected ? <Icon name="check" /> : someVisibleSelected ? <Icon name="minus" /> : null}
                </button>
                <span className="st-c1">{t("storage.colTask")}</span>
                <button className={`st-sort st-c2 ${sort === "recent" ? "on" : ""}`} onClick={() => setSort("recent")}>
                  {t("storage.colActive")}
                  {sort === "recent" ? " ↓" : ""}
                </button>
                <button className={`st-sort st-c3 ${sort === "size" ? "on" : ""}`} onClick={() => setSort("size")}>
                  {t("storage.colSize")}
                  {sort === "size" ? " ↓" : ""}
                </button>
              </div>

              <div className="st-list" role="listbox" aria-multiselectable="true" aria-label={t("storage.title")}>
                {rows.map((w) => {
                  const can = canSelect(w);
                  const sel = pickedSet.has(w.sessionId);
                  const at = dateOf(w.lastActive);
                  const warn = isReview(w);
                  return (
                    <div
                      key={w.sessionId}
                      className={`st-row ${sel ? "sel" : ""} ${can ? "" : "busy"}`}
                      role="option"
                      aria-selected={sel}
                      aria-disabled={!can}
                      aria-label={w.title || w.sessionId}
                      tabIndex={can ? 0 : -1}
                      onClick={() => toggleRow(w)}
                      onKeyDown={(e) => (e.key === " " || e.key === "Enter") && (e.preventDefault(), toggleRow(w))}
                    >
                      <span className="st-chk" aria-hidden="true">
                        {sel && <Icon name="check" />}
                      </span>
                      <div className="st-info">
                        <div className="st-line1">
                          <span className="st-name">{w.title || w.sessionId}</span>
                          {projects.length > 1 && <span className="st-ptag">{w.projectId}</span>}
                        </div>
                        {!isSafe(w) && <div className={`st-note ${warn ? "warn" : ""}`}>{blockText(t, w)}</div>}
                      </div>
                      <span className="st-c2">{w.block === WorkspaceBlock.BUSY ? t("storage.running") : at ? agoText(at, now) : "—"}</span>
                      <span className="st-c3">{w.sizeError ? "—" : formatSize(w.sizeBytes)}</span>
                    </div>
                  );
                })}
              </div>

              <div className="st-foot">
                <div className="st-foot-l">
                  {m.local && revealPath && (
                    <button className="st-finder" onClick={() => window.hermesh?.openFolder(revealPath, "files")}>
                      <Icon name="folder" />
                      {t("storage.showInFinder")}
                    </button>
                  )}
                </div>
                {selAll.length > 0 ? (
                  <div className="st-foot-r">
                    <span>{t("storage.selectedCount", { count: selAll.length })}</span>
                    <button className={`btn sm ${selForce ? "st-danger-solid" : "primary"}`} onClick={() => setModal({ kind: "selected" })}>
                      {selForce ? t("storage.forceReleaseSel", { size: formatSize(sum(selAll)) }) : t("storage.releaseSel", { size: formatSize(sum(selAll)) })}
                    </button>
                  </div>
                ) : (
                  <span className="faint">{t("storage.pickHint")}</span>
                )}
              </div>
            </>
          )}
        </div>
        <p className="set-foot">{t("storage.note", { name: envTitle(t, m) })}</p>
      </div>

      {modal && (
        <CleanupDialog
          modal={modal}
          safeList={safeList}
          reviewList={reviewList}
          idleAll={idleAll}
          busyCount={busyCount}
          selAll={selAll}
          busy={busyAction}
          setChoice={(choice) => setModal({ kind: "clean", choice })}
          close={() => !busyAction && setModal(null)}
          confirm={(targets, force) => void runRelease(targets, force)}
        />
      )}
    </div>
  );
}

function CleanupDialog({
  modal,
  safeList,
  reviewList,
  idleAll,
  busyCount,
  selAll,
  busy,
  setChoice,
  close,
  confirm,
}: {
  modal: Exclude<ModalState, null>;
  safeList: Workspace[];
  reviewList: Workspace[];
  idleAll: Workspace[];
  busyCount: number;
  selAll: Workspace[];
  busy: boolean;
  setChoice: (c: "safe" | "all") => void;
  close: () => void;
  confirm: (targets: Workspace[], force: boolean) => void;
}) {
  const { t } = useTranslation("settings");

  if (modal.kind === "clean") {
    const hasSafe = safeList.length > 0;
    const hasReview = reviewList.length > 0;
    const choice = !hasSafe ? "all" : !hasReview ? "safe" : modal.choice;
    const targets = choice === "safe" ? safeList : idleAll;
    const targetBytes = sum(targets);
    const isForce = choice === "all" && hasReview;

    return (
      <>
        <div className="sheet-scrim" onClick={close} />
        <div className="sheet st-dialog" role="dialog" aria-modal="true" aria-label={t("storage.cleanTitle")}>
          <h3>{t("storage.cleanTitle")}</h3>
          {hasSafe && hasReview ? (
            <>
              <p className="st-dialog-p">
                {busyCount > 0 ? t("storage.cleanSkipBusy", { count: busyCount }) : t("storage.cleanScope")}
              </p>
              <div className="st-opts">
                <button className={`st-opt ${choice === "safe" ? "sel" : ""}`} onClick={() => setChoice("safe")}>
                  <span className="st-radio" aria-hidden="true" />
                  <div className="st-opt-body">
                    <div className="st-opt-head">
                      <b>{t("storage.cleanSafeLabel")}</b>
                      <span>{formatSize(sum(safeList))}</span>
                    </div>
                    <div className="st-opt-desc">{t("storage.cleanSafeCount", { count: safeList.length })}</div>
                  </div>
                </button>
                <button className={`st-opt ${choice === "all" ? "sel warn-sel" : ""}`} onClick={() => setChoice("all")}>
                  <span className="st-radio" aria-hidden="true" />
                  <div className="st-opt-body">
                    <div className="st-opt-head">
                      <b>{t("storage.cleanAllLabel")}</b>
                      <span>{formatSize(sum(idleAll))}</span>
                    </div>
                    <div className="st-opt-desc">
                      {t("storage.cleanAllCount", { count: idleAll.length, review: reviewList.length })}
                    </div>
                  </div>
                </button>
              </div>
            </>
          ) : (
            <p className="st-dialog-p">
              {isForce
                ? t("storage.cleanOnlyForce", { count: targets.length, size: formatSize(targetBytes) })
                : t("storage.cleanOnlySafe", { count: targets.length, size: formatSize(targetBytes) })}
            </p>
          )}
          <div className="st-dialog-acts">
            <button className="btn" disabled={busy} onClick={close}>
              {t("maintenance.cancel")}
            </button>
            <button
              className={`btn ${isForce ? "st-danger-solid" : "primary"}`}
              disabled={busy || targets.length === 0}
              onClick={() => confirm(targets, isForce)}
            >
              {isForce
                ? t("storage.forceReleaseConfirm", { size: formatSize(targetBytes) })
                : t("storage.releaseConfirm", { size: formatSize(targetBytes) })}
            </button>
          </div>
        </div>
      </>
    );
  }

  const selReviewCount = selAll.filter(isReview).length;
  const isForce = selReviewCount > 0;
  const totalSel = sum(selAll);
  const dialogTitle = t("storage.selAskTitle", { count: selAll.length });
  return (
    <>
      <div className="sheet-scrim" onClick={close} />
      <div className="sheet st-dialog" role="dialog" aria-modal="true" aria-label={dialogTitle}>
        <h3>{dialogTitle}</h3>
        <p className="st-dialog-p">
          {isForce
            ? t("storage.selAskForce", { count: selReviewCount })
            : t("storage.selAskMessage", { size: formatSize(totalSel) })}
        </p>
        <div className="st-dialog-acts">
          <button className="btn" disabled={busy} onClick={close}>
            {t("maintenance.cancel")}
          </button>
          <button
            className={`btn ${isForce ? "st-danger-solid" : "primary"}`}
            disabled={busy || selAll.length === 0}
            onClick={() => confirm(selAll, isForce)}
          >
            {isForce
              ? t("storage.forceReleaseConfirm", { size: formatSize(totalSel) })
              : t("storage.releaseConfirm", { size: formatSize(totalSel) })}
          </button>
        </div>
      </div>
    </>
  );
}
