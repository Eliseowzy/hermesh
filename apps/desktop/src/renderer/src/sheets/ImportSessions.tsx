import { useEffect, useMemo, useRef, useState } from "react";
import { useTranslation } from "react-i18next";
import { Code, ConnectError } from "@connectrpc/connect";
import { ImportState, ImportWindow, type ImportableFolder, type ImportableSession } from "@hermesh/proto/session";
import { AgentLogo, AgentTile } from "@hermesh/ui";
import { AgentCluster } from "../AgentCluster";
import { sessions as sessionApi } from "../api";
import { shortTime } from "../her/format";
import { Icon } from "../icons";
import { FOLD_OVER, IN_SHEET_UP_TO, PAGE, folderState, isPicked, itemsOf, onlyOne, pickedOf, summary, toggleFolder, toggleSession, type ImportFolder, type Picks } from "../importModel";
import { dismissImport, folderOf, retryFailed, setPrompted, startImports, useImportJob, type ImportStep } from "../importJobs";
import { errorText, useStore, type Sheet } from "../store";

type ImportSheet = Extract<Sheet, { kind: "importSessions" }>;
type Loaded = { folders: ImportableFolder[]; total: number };
/** What the sheet has of one agent: its folders as read, and what of them is ticked, open, paged in. */
type Shelf = { loaded?: Loaded; failure?: { timeout: boolean; text: string }; slow: boolean; picks: Picks; open: Set<string>; pages: Map<string, ImportableSession[]> };
const EMPTY: Shelf = { slow: false, picks: new Map(), open: new Set(), pages: new Map() };

const windows = [ImportWindow.IMPORT_WINDOW_30_DAYS, ImportWindow.IMPORT_WINDOW_90_DAYS, ImportWindow.IMPORT_WINDOW_ALL] as const;
const time = (s: ImportableSession) => (s.updatedAt ? shortTime(new Date(Number(s.updatedAt.seconds) * 1000), new Date()) : "");

/** Opens a session from wherever the sheet is: the main window, or Settings (then the main window). */
function useOpenSession() {
  const st = useStore();
  return (sessionId: string) => {
    st.set({ sheet: null });
    if (location.hash.startsWith("#settings")) window.hermesh?.showInMain({ session: sessionId });
    else st.select(sessionId);
  };
}

/**
 * Agents' own conversations on a machine, to import (docs/session-import.md §2.2): each agent a tab,
 * folder by folder, the last 30 days unless asked further; searched across the agent shown;
 * imported one at once, one agent's up to 20 here, more (or several agents') in the background.
 */
export function ImportSessionsSheet({ sheet }: { sheet: ImportSheet }) {
  const { t } = useTranslation("sheets");
  const st = useStore();
  const openSession = useOpenSession();
  const { machineId, agents } = sheet;
  const many = agents.length > 1;
  const machine = st.machines.find((m) => m.machineId === machineId);
  const [projectId, setProjectId] = useState(sheet.projectId ?? "");
  const [win, setWin] = useState<ImportWindow>(ImportWindow.IMPORT_WINDOW_30_DAYS);
  const [tab, setTab] = useState(sheet.instanceId ?? agents[0]?.instanceId ?? "");
  const [shelves, setShelves] = useState<Map<string, Shelf>>(new Map());
  const [query, setQuery] = useState("");
  const [found, setFound] = useState<ImportableSession[]>();
  const [jobId, setJobId] = useState("");
  const [busy, setBusy] = useState(false);
  const searchRef = useRef<HTMLInputElement>(null);
  const reads = useRef(new Map<string, number>());
  const tracked = useImportJob();
  const job = tracked && tracked.job.jobId === jobId ? tracked.job : undefined;

  const cur = agents.find((a) => a.instanceId === tab) ?? agents[0];
  const { instanceId, name: agent } = cur;
  const shelf = shelves.get(instanceId) ?? EMPTY;
  const { loaded, failure, slow, picks, open, pages } = shelf;
  const put = (id: string, f: (s: Shelf) => Shelf) => setShelves((all) => new Map(all).set(id, f(all.get(id) ?? EMPTY)));
  const setPicks = (p: Picks) => put(instanceId, (s) => ({ ...s, picks: p }));
  const setOpen = (o: Set<string>) => put(instanceId, (s) => ({ ...s, open: o }));
  const setPages = (p: Map<string, ImportableSession[]>) => put(instanceId, (s) => ({ ...s, pages: p }));

  // An agent's folders, read anew (another window or project, Try Again); a read overtaken is dropped.
  const read = (id: string) => {
    const n = (reads.current.get(id) ?? 0) + 1;
    reads.current.set(id, n);
    const live = () => reads.current.get(id) === n;
    put(id, () => EMPTY);
    const slowTimer = setTimeout(() => live() && put(id, (s) => ({ ...s, slow: true })), 8000);
    sessionApi
      .listImportableSessions({ machineId, instanceId: id, projectId, window: win }, { timeoutMs: 30_000 })
      .then((res) => live() && put(id, (s) => ({ ...s, loaded: { folders: res.folders, total: res.total }, open: res.total > FOLD_OVER ? new Set() : new Set(res.folders.map((f) => f.path)) })))
      .catch((e) => live() && put(id, (s) => ({ ...s, failure: { timeout: ConnectError.from(e).code === Code.DeadlineExceeded, text: errorText(e) } })))
      .finally(() => clearTimeout(slowTimer));
  };
  useEffect(() => {
    agents.forEach((a) => read(a.instanceId));
    return () => agents.forEach((a) => reads.current.set(a.instanceId, (reads.current.get(a.instanceId) ?? 0) + 1));
  }, [machineId, projectId, win]);

  // A search, across every folder, a moment after the last key.
  useEffect(() => {
    const q = query.trim();
    if (!q) return setFound(undefined);
    let gone = false;
    const timer = setTimeout(() => {
      sessionApi
        .listImportableSessions({ machineId, instanceId, projectId, window: win, query: q })
        .then((res) => !gone && setFound(res.sessions))
        .catch(() => !gone && setFound([]));
    }, 250);
    return () => {
      gone = true;
      clearTimeout(timer);
    };
  }, [query, machineId, instanceId, projectId, win]);

  // ⌘F searches.
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if ((e.metaKey || e.ctrlKey) && e.key === "f") (e.preventDefault(), searchRef.current?.focus());
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, []);

  // A job followed here (up to 20): closed once all came in; failures stay to be retried.
  useEffect(() => {
    if (!job || job.running) return;
    if (job.failed === 0 && !job.stopped) {
      const first = job.items.find((s) => s.state === ImportState.DONE)?.sessionId;
      dismissImport();
      st.set({ sheet: null });
      st.show(t("importSessions.doneToast", { count: job.done }), undefined, false, first ? { label: t("importSessions.open"), run: () => openSession(first) } : undefined);
    }
  }, [job?.running]);

  const folders = useMemo(() => (loaded?.folders ?? []).map(folderOf), [loaded]);
  const byPath = useMemo(() => new Map(folders.map((f) => [f.path, f])), [folders]);
  const running = !!job?.running;
  const statuses = new Map((tracked?.instanceId === instanceId ? (job?.items ?? []) : []).map((s) => [s.nativeId, s]));
  // What is ticked, every agent's: imported one agent after another.
  const parts = agents
    .map((a) => {
      const sh = shelves.get(a.instanceId) ?? EMPTY;
      const fs = (sh.loaded?.folders ?? []).map(folderOf);
      return { a, folders: fs, picks: sh.picks, sum: summary(sh.picks, fs) };
    })
    .filter((x) => x.sum.sessions > 0);
  const sum = { sessions: parts.reduce((n, x) => n + x.sum.sessions, 0), folders: parts.reduce((n, x) => n + x.sum.folders, 0) };
  const newProjects = new Set(parts.flatMap((x) => x.folders.filter((f) => !f.projectId && pickedOf(f, x.picks.get(f.path)) > 0).map((f) => f.path))).size;

  const begin = async () => {
    if (!sum.sessions || busy || running) return;
    setPrompted(machineId);
    const one = parts.length === 1 && onlyOne(parts[0].picks, parts[0].folders);
    setBusy(true);
    try {
      if (one) {
        const res = await sessionApi.importSession({ commandId: crypto.randomUUID(), machineId, instanceId: parts[0].a.instanceId, nativeId: one.nativeId, projectId: one.folder.projectId, folder: one.folder.path });
        if (res.session) openSession(res.session.sessionId);
        return;
      }
      const steps: ImportStep[] = parts.map((x) => ({ ...x.a, items: itemsOf(x.picks, x.folders), expected: x.sum.sessions }));
      const started = await startImports(machineId, win, steps);
      if (parts.length > 1 || sum.sessions > IN_SHEET_UP_TO) st.set({ sheet: null });
      else (setTab(parts[0].a.instanceId), setJobId(started.jobId));
    } catch (e) {
      st.show(errorText(e), undefined, true);
    } finally {
      setBusy(false);
    }
  };

  const retry = async () => {
    try {
      const started = await retryFailed(tracked!, win);
      setJobId(started.jobId);
    } catch (e) {
      st.show(errorText(e), undefined, true);
    }
  };

  const fail = (s: { code: string; message: string }) =>
    s.code === "unavailable" || s.code === "deadline_exceeded" ? t("importSessions.failUnavailable", { agent }) : s.code === "failed_precondition" ? t("importSessions.failMoved") : t("importSessions.failOther", { error: s.message });

  const row = (f: ImportFolder | undefined, s: ImportableSession, where: boolean) => {
    const status = statuses.get(s.nativeId);
    const imported = !!s.sessionId && !status;
    const on = !imported && !!f && isPicked(picks.get(f.path), s.nativeId);
    const locked = running || !!job || !!f?.missing;
    let end = (
      <>
        {where && f && <span className="im-where">{f.name}</span>}
        {time(s)}
      </>
    );
    if (imported) end = <>{t("importSessions.imported")} <Icon name="chevR" className="sm" /></>;
    else if (status?.state === ImportState.WAITING) end = <>{t("importSessions.waiting")}</>;
    else if (status?.state === ImportState.RUNNING) end = <><span className="im-spin" />{t("importSessions.importing")}</>;
    else if (status?.state === ImportState.DONE) end = <span className="im-ok">{t("importSessions.done")}</span>;
    else if (status?.state === ImportState.FAILED) end = <span className="im-bad"><Icon name="alert" className="sm" /></span>;
    const act = () => {
      if (imported) openSession(s.sessionId);
      else if (status?.state === ImportState.DONE) openSession(status!.sessionId);
      else if (!locked && f) setPicks(toggleSession(picks, f, s.nativeId));
    };
    return (
      <div key={s.nativeId} role="checkbox" aria-checked={on} tabIndex={0} className={`im-row ${imported ? "imp" : ""} ${locked ? "locked" : ""}`} data-testid={`import-session-${s.nativeId}`} onClick={act} onKeyDown={(e) => e.key === " " && (e.preventDefault(), act())}>
        <span className={`im-rd ${on ? "on" : ""} ${imported || status?.state === ImportState.DONE ? "gone" : ""}`}>{on ? <Icon name="check" /> : imported || status?.state === ImportState.DONE ? <Icon name="check" /> : null}</span>
        <span className="im-t">{s.title || s.preview}</span>
        {status?.state === ImportState.FAILED && <span className="im-err">{fail(status!)}</span>}
        <span className="im-m">{end}</span>
      </div>
    );
  };

  const folderBlock = (raw: ImportableFolder) => {
    const f = byPath.get(raw.path)!;
    const p = picks.get(f.path);
    const state = folderState(f, p);
    const n = pickedOf(f, p);
    const isOpen = open.has(f.path);
    const sessions = [...raw.sessions, ...(pages.get(f.path) ?? [])];
    const more = Math.max(0, f.count - sessions.length);
    const loadMore = () =>
      sessionApi
        .listImportableSessions({ machineId, instanceId, projectId, window: win, folder: f.path, offset: sessions.length, limit: PAGE })
        .then((res) => setPages(new Map(pages).set(f.path, [...(pages.get(f.path) ?? []), ...res.sessions])))
        .catch((e) => st.show(errorText(e), undefined, true));
    return (
      <div key={f.path} className={`im-fold ${isOpen ? "open" : ""}`} data-testid={`import-folder-${f.name}`}>
        <div className="im-fold-h" onClick={() => setOpen(new Set(isOpen ? [...open].filter((x) => x !== f.path) : [...open, f.path]))}>
          <button type="button" role="checkbox" aria-checked={state === "on" ? true : state === "mixed" ? "mixed" : false} aria-label={f.name} className={`im-rd ${state}`} disabled={running || !!job || f.count === f.imported || !!f.missing} onClick={(e) => (e.stopPropagation(), setPicks(toggleFolder(picks, f)))}>
            {state === "on" ? <Icon name="check" /> : state === "mixed" ? <Icon name="minus" /> : null}
          </button>
          <Icon name="chevR" className="sm im-chev" />
          <span className="im-nm">
            <b>{f.name}</b>
            <span className="im-path">{f.path}</span>
            {f.missing ? (
              <span className="im-tag">{t("importSessions.missing")}</span>
            ) : (
              !f.projectId && (!f.temporary || n > 0) && <span className="im-tag">{t("importSessions.toProject")}</span>
            )}
          </span>
          <span className="im-cnt">
            {n > 0 && n < f.count - f.imported && <b>{n}/</b>}
            {t("importSessions.sessions", { count: f.count })}
            {raw.sessions[0] && <> · {time(raw.sessions[0])}</>}
          </span>
        </div>
        {isOpen && (
          <div className="im-items">
            {sessions.map((s) => row(f, s, false))}
            {more > 0 && (
              <button type="button" className="im-more" onClick={() => void loadMore()}>
                {t("importSessions.more")}
                <span>{t("importSessions.moreLeft", { count: more })}</span>
              </button>
            )}
          </div>
        )}
      </div>
    );
  };

  const work = (loaded?.folders ?? []).filter((f) => !f.temporary);
  const everyTotal = agents.reduce((n, a) => n + (shelves.get(a.instanceId)?.loaded?.total ?? 0), 0);
  const temporary = (loaded?.folders ?? []).filter((f) => f.temporary);
  const failedCount = (job?.items ?? []).filter((s) => s.state === ImportState.FAILED).length;

  let body;
  if (failure) {
    body = (
      <div className="im-state">
        <span className={`im-ico ${failure.timeout ? "warn" : ""}`}><Icon name={failure.timeout ? "clock" : "alert"} /></span>
        <b>{failure.timeout ? t("importSessions.timeoutTitle", { agent }) : t("importSessions.errorTitle", { agent })}</b>
        {failure.timeout && <p>{t("importSessions.timeoutBody", { agent })}</p>}
        <button type="button" className="btn primary" onClick={() => read(instanceId)}>
          <Icon name="retry" className="sm" />
          {t("importSessions.retry")}
        </button>
        <details className="im-raw">
          <summary>{t("importSessions.details")}</summary>
          <pre>{failure.text}</pre>
        </details>
      </div>
    );
  } else if (!loaded) {
    body = (
      <div aria-busy="true">
        {[34, 46, 28].map((w) => (
          <div key={w} className="im-skel">
            <i style={{ width: 18, height: 18, borderRadius: "50%" }} />
            <i style={{ width: `${w}%`, height: 11 }} />
          </div>
        ))}
        {slow && (
          <p className="im-slow">
            <span className="im-spin" />
            {many ? t("importSessions.slowOthers", { agent }) : t("importSessions.slow", { agent })}
          </p>
        )}
      </div>
    );
  } else if (found) {
    body = (
      <>
        <p className="im-found">{found.length ? t("importSessions.found", { count: found.length, total: loaded.total }) : t("importSessions.notFound", { q: query.trim() })}</p>
        {found.map((s) => row(byPath.get(s.folder) ?? folders.find((f) => f.path === s.folder), s, true))}
      </>
    );
  } else if (!loaded.folders.length) {
    body = (
      <div className="im-state">
        <span className="im-ico"><Icon name="tray" /></span>
        <b>{win === ImportWindow.IMPORT_WINDOW_ALL ? t("importSessions.emptyAll", { agent }) : win === ImportWindow.IMPORT_WINDOW_90_DAYS ? t("importSessions.empty90", { agent }) : t("importSessions.empty30", { agent })}</b>
        <p>{t("importSessions.emptyBody")}</p>
      </div>
    );
  } else {
    body = (
      <>
        {work.map(folderBlock)}
        {temporary.length > 0 && (
          <>
            <p className="im-cap">
              <b>{t("importSessions.others")}</b> {t("importSessions.othersNote")}
            </p>
            {temporary.map(folderBlock)}
          </>
        )}
      </>
    );
  }

  let foot;
  if (job && (running || failedCount)) {
    foot = running ? (
      <>
        <span className="im-prog" style={{ width: `${((job.done + job.failed) / Math.max(1, job.total)) * 100}%` }} />
        <span className="im-left">{t("importSessions.progress", { done: Math.min(job.done + job.failed + 1, job.total), total: job.total })}</span>
        <button type="button" className="btn" onClick={() => st.set({ sheet: null })}>
          {t("importSessions.background")}
        </button>
      </>
    ) : (
      <>
        <span className="im-left">{t("importSessions.someFailed", { done: job.done, failed: job.failed })}</span>
        <button type="button" className="btn" onClick={() => st.set({ sheet: null })}>
          {t("close")}
        </button>
        <button type="button" className="btn primary" onClick={() => void retry()}>
          {t("importSessions.retryFailed", { count: failedCount })}
        </button>
      </>
    );
  } else {
    foot = (
      <>
        <span className="im-left">
          {sum.sessions
            ? [
                t("importSessions.picked", { count: sum.sessions }),
                many ? parts.map((x) => `${x.a.name} ${x.sum.sessions}`).join(t("importSessions.listSep")) : t("importSessions.pickedFolders", { count: sum.folders }),
                newProjects ? t("importSessions.newProjects", { count: newProjects }) : "",
              ].filter(Boolean).join(" · ")
            : many
              ? t("importSessions.hintMany")
              : loaded?.folders.length
                ? t("importSessions.hint")
                : ""}
        </span>
        <button type="button" className="btn" onClick={() => st.set({ sheet: null })}>
          {t("cancel")}
        </button>
        <button type="button" className="btn primary" data-testid="import-sessions-go" disabled={!sum.sessions || busy} onClick={() => void begin()}>
          {sum.sessions ? t("importSessions.import", { count: sum.sessions }) : t("importSessions.importNone")}
        </button>
      </>
    );
  }

  return (
    <div className="im-sheet" data-testid="import-sessions-sheet" onKeyDown={(e) => e.key === "Enter" && e.target === e.currentTarget && void begin()} tabIndex={-1}>
      <div className="im-head">
        {many ? <AgentCluster agents={agents.map((a) => a.driver)} size={38} /> : <AgentTile agent={cur.driver} size={38} />}
        <div className="im-title">
          <h3 id="sheet-title">{many ? t("importSessions.titleMany") : t("importSessions.title", { agent })}</h3>
          <p>
            {(many
              ? [machine?.machineName ?? machineId, t("importSessions.sessions", { count: everyTotal }), t("importSessions.agents", { count: agents.length })]
              : [machine?.machineName ?? machineId, loaded ? t("importSessions.sessions", { count: loaded.total }) : "", loaded ? t("importSessions.folders", { count: work.length }) : ""]
            )
              .filter(Boolean)
              .join(" / ")}
          </p>
        </div>
        <div className="im-seg" role="radiogroup" aria-label={t("importSessions.windowLabel")}>
          {windows.map((w) => (
            <button key={w} type="button" role="radio" aria-checked={win === w} className={win === w ? "on" : ""} disabled={running} onClick={() => setWin(w)}>
              {w === ImportWindow.IMPORT_WINDOW_30_DAYS ? t("importSessions.window30") : w === ImportWindow.IMPORT_WINDOW_90_DAYS ? t("importSessions.window90") : t("importSessions.windowAll")}
            </button>
          ))}
        </div>
        <label className="im-search">
          <Icon name="search" className="sm" />
          <input ref={searchRef} placeholder={many ? t("importSessions.searchShort") : t("importSessions.search")} value={query} disabled={running} onChange={(e) => setQuery(e.target.value)} />
        </label>
      </div>
      {many && (
        <div className="im-tabs" role="tablist">
          {agents.map((a) => {
            const sh = shelves.get(a.instanceId) ?? EMPTY;
            const picked = parts.find((x) => x.a.instanceId === a.instanceId)?.sum.sessions ?? 0;
            return (
              <button key={a.instanceId} type="button" role="tab" aria-selected={a === cur} className={a === cur ? "on" : ""} data-testid={`import-tab-${a.driver}`} onClick={() => setTab(a.instanceId)}>
                <AgentLogo agent={a.driver} size={15} />
                <span>{a.name}</span>
                {sh.failure ? (
                  <Icon name="alert" className="sm im-tab-bad" />
                ) : !sh.loaded ? (
                  <span className="im-spin" />
                ) : (
                  <span className="n">
                    {picked > 0 && <b>{picked}/</b>}
                    {sh.loaded.total}
                  </span>
                )}
              </button>
            );
          })}
        </div>
      )}
      {projectId && (
        <div className="im-scope">
          <span className="im-chip">
            <Icon name="folder" className="sm" />
            {projectId}
          </span>
          <button type="button" className="link" onClick={() => setProjectId("")}>
            {t("importSessions.scopeAll")}
          </button>
        </div>
      )}
      <div className="im-body">{body}</div>
      <div className="im-foot">{foot}</div>
    </div>
  );
}
