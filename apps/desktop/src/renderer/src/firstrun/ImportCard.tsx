import { useEffect, useState } from "react";
import { useTranslation } from "react-i18next";
import { ImportWindow, type ImportableSession } from "@hermesh/proto/session";
import type { Machine } from "@hermesh/proto/local";
import { AgentLogo } from "@hermesh/ui";
import { sessions as sessionApi } from "../api";
import { shortTime } from "../her/format";
import { Icon } from "../icons";
import { AgentCluster } from "../AgentCluster";
import { folderState, isPicked, itemsOf, left, pickWorkFolders, summary, toggleFolder, toggleSession, type ImportFolder, type Picks } from "../importModel";
import { agentOf, dismissImport, folderOf, importAgent, prompted, setPrompted, startImports, summaryOf, useImportables, useImporters, useImportJob, waiting, type Importable, type ImportStep } from "../importJobs";
import { errorText, type ImportAgent } from "../store";

/** Up to this many conversations the first run lists them one by one; past it, folder by folder. */
const ONE_BY_ONE = 30;

/** An agent with what it has to import: what the first run offers. */
type Offer = { agent: ImportAgent; importable: Importable };

/**
 * The first run's offer to import the agents' own conversations (docs/session-import.md §2.1), under
 * the agents found: one card for all of them, a sheet to choose, then the import going on, agent after
 * agent, while the owner goes on.
 */
export function ImportCards({ m }: { m: Machine }) {
  const { t } = useTranslation("firstrun");
  const importers = useImporters(m.local ? m.machineId : undefined) ?? [];
  const signedIn = importers.filter((p) => m.status?.agents.some((a) => a.name === agentOf(p) && a.loggedIn && !a.disabled));
  const tracked = useImportJob();
  const [mine, setMine] = useState<ImportStep[]>();
  // Offered once (docs/session-import.md §2.1): not again once imported here or reminded of in the sidebar.
  const importables = useImportables(m.machineId, signedIn.map((p) => p.instanceId), !!mine || !prompted(m.machineId));
  const [ended, setEnded] = useState<ReturnType<typeof summaryOf>>();
  const [sheet, setSheet] = useState(false);
  const ours = tracked && tracked.steps === mine ? summaryOf(tracked) : undefined;

  // Once it ends, this card says how it went and the sidebar needs not: but for failures, retried there.
  useEffect(() => {
    if (!ours || ours.running) return;
    setEnded(ours);
    if (!ours.failed) dismissImport();
  }, [ours?.running]);

  const offers: Offer[] = signedIn.flatMap((p) => {
    const importable = importables?.get(p.instanceId);
    return importable && waiting(importable) > 0 ? [{ agent: importAgent(p), importable }] : [];
  });
  const total = offers.reduce((n, o) => n + waiting(o.importable), 0);
  if (!importables || (!total && !mine)) return null;

  const drivers = (mine ?? offers.map((o) => o.agent)).map((a) => a.driver);
  const tile = drivers.length > 1 ? <AgentCluster agents={drivers} size={30} /> : <AgentLogo agent={drivers[0]} size={30} />;
  const shown = ours ?? ended;
  if (shown?.running) {
    return (
      <div className="fr-imp" data-testid="fr-import-card">
        {tile}
        <div className="t">
          <b>{t("import.importing", { done: shown.done + shown.failed, total: shown.total })}</b>
          <small>{shown.steps > 1 ? t("import.importingStep", { agent: shown.agent, step: shown.step, steps: shown.steps }) : t("import.importingSub")}</small>
        </div>
        <span className="fr-imp-spin" />
        <span className="fr-imp-bar" style={{ width: `${((shown.done + shown.failed) / Math.max(1, shown.total)) * 100}%` }} />
      </div>
    );
  }
  if (shown) {
    return (
      <div className="fr-imp" data-testid="fr-import-card">
        {tile}
        <div className="t">
          {shown.failed ? (
            <b>{t("import.failed", { done: shown.done, failed: shown.failed })}</b>
          ) : (
            <b><span className="ok"><Icon name="check" /></span>{t("import.done", { count: shown.done })}</b>
          )}
          <small>{shown.failed ? t("import.failedSub") : t("import.doneSub")}</small>
        </div>
      </div>
    );
  }
  const names = offers.map((o) => o.agent.name);
  const agents = names.length > 1 ? t("import.and", { rest: names.slice(0, -1).join(t("import.sep")), last: names[names.length - 1] }) : names[0];
  const work = [...new Set(offers.flatMap((o) => o.importable.folders.filter((f) => !f.temporary && f.count > f.imported).map((f) => f.name)))];
  const where = work.slice(0, 3).join("、");
  return (
    <>
      <div className="fr-imp in" data-testid="fr-import-card">
        {tile}
        <div className="t">
          <b>{t("import.title", { agent: agents, count: total })}</b>
          <small>{work.length > 3 ? t("import.whereMore", { folders: where, n: work.length }) : t("import.where", { folders: where })}</small>
        </div>
        <button type="button" className="btn" data-testid="fr-import-choose" disabled={!!tracked && !!summaryOf(tracked).running} onClick={() => setSheet(true)}>
          {t("import.choose")}
        </button>
      </div>
      {sheet && (
        <ImportSheet
          m={m}
          offers={offers}
          total={total}
          close={() => setSheet(false)}
          started={(steps) => {
            setPrompted(m.machineId);
            setMine(steps);
            setSheet(false);
          }}
        />
      )}
    </>
  );
}

function ImportSheet({ m, offers, total, close, started }: {
  m: Machine;
  offers: Offer[];
  total: number;
  close: () => void;
  started: (steps: ImportStep[]) => void;
}) {
  const { t } = useTranslation("firstrun");
  const many = offers.length > 1;
  const groups = offers.map((o) => ({ ...o, folders: o.importable.folders.map(folderOf) }));
  const oneByOne = !many && total <= ONE_BY_ONE;
  const [picks, setPicks] = useState<Map<string, Picks>>();
  const [lists, setLists] = useState<Map<string, ImportableSession[]>>();
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");

  useEffect(() => {
    setPicks(new Map(groups.map((g) => [g.agent.instanceId, pickWorkFolders(g.folders)])));
  }, []);
  // One by one (one agent, a few): each folder's conversations, all of them (a folder lists its first few otherwise).
  useEffect(() => {
    if (!oneByOne) return;
    const { agent, importable } = offers[0];
    const work = importable.folders.filter((f) => !f.temporary);
    Promise.all(work.map((f) => sessionApi.listImportableSessions({ machineId: m.machineId, instanceId: agent.instanceId, folder: f.path, limit: ONE_BY_ONE }).then((r) => [f.path, r.sessions] as const)))
      .then((pairs) => setLists(new Map(pairs)))
      .catch((e) => setError(errorText(e)));
  }, []);

  const pickOf = (id: string): Picks => picks?.get(id) ?? new Map();
  const setPick = (id: string, p: Picks) => setPicks(new Map(picks).set(id, p));
  const sums = groups.map((g) => summary(pickOf(g.agent.instanceId), g.folders));
  const sum = { sessions: sums.reduce((n, x) => n + x.sessions, 0), folders: sums.reduce((n, x) => n + x.folders, 0), newProjects: sums.reduce((n, x) => n + x.newProjects, 0) };
  const go = async () => {
    setBusy(true);
    try {
      const steps: ImportStep[] = groups
        .map((g, i) => ({ ...g.agent, items: itemsOf(pickOf(g.agent.instanceId), g.folders), expected: sums[i].sessions }))
        .filter((s) => s.expected > 0);
      await startImports(m.machineId, ImportWindow.IMPORT_WINDOW_30_DAYS, steps);
      started(steps);
    } catch (e) {
      setError(errorText(e));
      setBusy(false);
    }
  };
  const rd = (on: boolean) => <span className={`fr-imp-rd ${on ? "on" : ""}`}>{on && <Icon name="check" />}</span>;
  const folderRow = (id: string, f: ImportFolder) => {
    const p = pickOf(id);
    const on = folderState(f, p.get(f.path)) === "on";
    return (
      <button key={f.path} type="button" className="fr-imp-row" role="checkbox" aria-checked={on} data-testid={`fr-import-folder-${f.name}`} onClick={() => setPick(id, toggleFolder(p, f))}>
        {rd(on)}
        <span className="n">
          {f.name}
          <small>{f.path}</small>
        </span>
        <span className="w">{t("import.count", { count: left(f) })}</span>
      </button>
    );
  };

  let body;
  if (!picks || (oneByOne && !lists && !error)) {
    body = <div className="fr-imp-wait"><span className="fr-imp-spin" /></div>;
  } else if (oneByOne && lists) {
    const id = groups[0].agent.instanceId;
    const p = pickOf(id);
    body = groups[0].folders.filter((f) => !f.temporary && left(f) > 0).map((f) => (
      <div key={f.path}>
        <div className="fr-imp-gh">
          <Icon name="folder" />
          <b>{f.name}</b>
          <span className="path">{f.path}</span>
          {!f.projectId && <span className="newp">{t("import.newProject")}</span>}
        </div>
        <div className="fr-grp">
          {(lists.get(f.path) ?? [])
            .filter((s) => !s.sessionId)
            .map((s) => {
              const on = isPicked(p.get(f.path), s.nativeId);
              return (
                <button key={s.nativeId} type="button" className="fr-imp-row" role="checkbox" aria-checked={on} data-testid={`fr-import-session-${s.nativeId}`} onClick={() => setPick(id, toggleSession(p, f, s.nativeId))}>
                  {rd(on)}
                  <span className="n">{s.title || s.preview}</span>
                  <span className="w">{s.updatedAt ? shortTime(new Date(Number(s.updatedAt.seconds) * 1000), new Date()) : ""}</span>
                </button>
              );
            })}
        </div>
      </div>
    ));
  } else {
    body = groups.map((g) => {
      const id = g.agent.instanceId;
      const work = g.folders.filter((f) => !f.temporary && left(f) > 0);
      const temporary = g.folders.filter((f) => f.temporary && !f.missing && left(f) > 0);
      return (
        <div key={id} data-testid={`fr-import-group-${g.agent.driver}`}>
          {many && (
            <div className="fr-imp-gh">
              <AgentLogo agent={g.agent.driver} size={15} />
              <b>{g.agent.name}</b>
              <span className="path">{t("import.count", { count: waiting(g.importable) })}</span>
            </div>
          )}
          <div className="fr-grp">
            {work.map((f) => folderRow(id, f))}
            {many && temporary.map((f) => folderRow(id, f))}
          </div>
          {!many && temporary.length > 0 && (
            <>
              <p className="fr-imp-cap">{t("import.temporary")}</p>
              <div className="fr-grp">{temporary.map((f) => folderRow(id, f))}</div>
            </>
          )}
        </div>
      );
    });
  }

  const agent = offers[0].agent.name;
  const work = groups.flatMap((g) => g.folders.filter((f) => !f.temporary && left(f) > 0));
  const title = many ? t("import.sheetTitleMany") : t("import.sheetTitle", { agent });
  return (
    <div className="fr-scrim" onMouseDown={(e) => e.target === e.currentTarget && close()}>
      <div className="fr-sheet fr-imp-sheet" role="dialog" aria-label={title} data-testid="fr-import-sheet">
        <div className="sh">
          <b>{title}</b>
          <span>
            {many
              ? t("import.sheetBodyMany", { count: total, agents: offers.length })
              : oneByOne
                ? t("import.sheetBody", { agent })
                : t("import.sheetBodyFolders", { count: total, folders: work.length })}
          </span>
        </div>
        <div className="sb">{body}</div>
        {error && <p className="fr-imp-err">{error}</p>}
        <p className="fr-imp-note"><Icon name="clock" />{many ? t("import.noteMany") : t("import.note")}</p>
        <div className="sf">
          <span className="fr-imp-left">
            {!sum.sessions
              ? t("import.none")
              : oneByOne
                ? t("import.picked", { count: sum.sessions }) + (sum.newProjects ? t("import.newProjects", { count: sum.newProjects }) : "")
                : t("import.pickedFolders", { count: sum.sessions, folders: sum.folders })}
          </span>
          <button type="button" className="btn md" onClick={close}>
            {t("import.cancel")}
          </button>
          <button type="button" className="btn primary md" data-testid="fr-import-go" disabled={!sum.sessions || busy} onClick={() => void go()}>
            {t("import.go", { count: sum.sessions })}
          </button>
        </div>
      </div>
    </div>
  );
}
