import { useEffect, useState } from "react";
import { useTranslation } from "react-i18next";
import { ImportState } from "@hermesh/proto/session";
import { AgentTile } from "@hermesh/ui";
import { Icon } from "./icons";
import { AgentCluster } from "./AgentCluster";
import { agentOf, dismissImport, importAgent, prompted, resumeImport, retryFailed, setPrompted, stopImport, summaryOf, useImportables, useImporters, useImportJob, waiting } from "./importJobs";
import { errorText, useStore } from "./store";
import "./importReminder.css";

/**
 * The sidebar's reminder slot for importing agents' conversations (docs/session-import.md §2.1,
 * §2.3), under an update's: once, the conversations found, every agent's on one card; then the
 * import going on in the background, agent after agent, and what of it failed.
 */
export function ImportReminder() {
  const st = useStore();
  const { t } = useTranslation("sheets");
  const tracked = useImportJob();
  const machineId = st.machines.find((m) => m.local && m.online)?.machineId;
  const importers = useImporters(machineId);
  const [dismissed, setDismissed] = useState(false);
  // Reminded once (docs/session-import.md §2.1), every agent together: what each has, read at once.
  const fresh = !!machineId && !dismissed && !prompted(machineId) && !!importers?.length;
  const importables = useImportables(machineId, (importers ?? []).map((p) => p.instanceId), fresh);
  const list = fresh ? (importers ?? []).filter((p) => waiting(importables?.get(p.instanceId)) > 0) : [];
  const sheetOpen = st.sheet?.kind === "importSessions";
  const sum = tracked ? summaryOf(tracked) : undefined;
  const jobInst = (importers ?? []).find((p) => p.instanceId === tracked?.instanceId);
  const jobDriver = sum?.driver || (jobInst ? agentOf(jobInst) : (tracked?.instanceId ?? ""));

  // A job the machine still runs (begun in Settings, on another device, or before the app restarted) is
  // followed here: looked for once, and again as the window comes to the front; an idle window asks nothing.
  useEffect(() => {
    if (!machineId || !importers?.length) return;
    const resume = () => resumeImport(machineId);
    resume();
    window.addEventListener("focus", resume);
    return () => window.removeEventListener("focus", resume);
  }, [machineId, importers?.length]);

  // An import in the background that ended, every agent's part: told in a toast; its failures stay on the card.
  useEffect(() => {
    if (!tracked || !sum || sum.running || sheetOpen || sum.failed) return;
    dismissImport();
    const first = tracked.job.items.find((s) => s.state === ImportState.DONE)?.sessionId;
    const open = first ? { label: t("importSessions.open"), run: () => st.select(first) } : undefined;
    if (sum.stopped) st.show(t("importSessions.stoppedToast", { done: sum.done, left: sum.left }), undefined, false, open);
    else st.show(t("importSessions.doneToast", { count: sum.done }), undefined, false, open);
  }, [tracked?.job.jobId, sum?.running, sheetOpen]);

  if (tracked && sum && !sheetOpen) {
    if (sum.running) {
      return (
        <div className="imr running" data-testid="import-progress">
          <span className="imr-ic"><AgentTile agent={jobDriver} size={22} /></span>
          <span className="imr-txt">
            <b>{t("importSessions.progress", { done: sum.done + sum.failed, total: sum.total })}</b>
            <small>{sum.steps > 1 ? t("importSessions.progressStep", { agent: sum.agent, step: sum.step, steps: sum.steps }) : t("importSessions.progressSub")}</small>
          </span>
          <button type="button" className="imr-go stop" onClick={() => void stopImport().catch((e) => st.show(errorText(e), undefined, true))}>
            {t("importSessions.stop")}
          </button>
          <span className="imr-bar"><i style={{ width: `${((sum.done + sum.failed) / Math.max(1, sum.total)) * 100}%` }} /></span>
        </div>
      );
    }
    if (sum.failed) {
      const retry = () => void retryFailed(tracked).catch((e) => st.show(errorText(e), undefined, true));
      return (
        <div className="imr" data-testid="import-failed">
          <span className="imr-ic"><AgentTile agent={jobDriver} size={22} /></span>
          <span className="imr-txt">
            <b>{t("importSessions.failedCard", { done: sum.done, failed: sum.failed })}</b>
            <small>{sum.failures[0]?.status.message || t("importSessions.failedCardSub")}</small>
          </span>
          <button type="button" className="imr-go" onClick={retry}>
            {t("importSessions.retry")}
          </button>
          <button type="button" className="imr-x" aria-label={t("close")} onClick={dismissImport}>
            <Icon name="x" className="sm" />
          </button>
        </div>
      );
    }
  }

  if (!machineId || !list.length || sheetOpen) return null;
  const count = list.reduce((n, p) => n + waiting(importables?.get(p.instanceId)), 0);
  const one = list.length === 1 ? importAgent(list[0]) : undefined;
  const names = one
    ? (importables?.get(one.instanceId)?.folders ?? [])
        .filter((f) => !f.temporary)
        .flatMap((f) => f.sessions.filter((s) => !s.sessionId).map((s) => s.title || s.preview))
        .slice(0, 3)
        .join("、")
    : t("importSessions.reminderAgents", { count: list.length });
  const open = () => st.set({ sheet: { kind: "importSessions", machineId, agents: list.map(importAgent) } });
  const dismiss = () => {
    setPrompted(machineId);
    setDismissed(true);
    st.show(one ? t("importSessions.dismissedToast", { agent: one.name }) : t("importSessions.dismissedToastMany"), undefined, false, {
      label: t("importSessions.goSee"),
      run: () => window.hermesh?.openSettings(one ? `env/${machineId}/providers/${one.driver}` : `env/${machineId}/providers`),
    });
  };
  return (
    <div className="imr" role="button" tabIndex={0} data-testid="import-reminder" onClick={open} onKeyDown={(e) => (e.key === "Enter" || e.key === " ") && (e.preventDefault(), open())}>
      <span className="imr-ic">
        {one ? <AgentTile agent={one.driver} size={22} /> : <AgentCluster agents={list.map(agentOf)} size={30} />}
        {one && <em>{count > 99 ? "99+" : count}</em>}
      </span>
      <span className="imr-txt">
        <b>{one ? t("importSessions.reminderTitle", { agent: one.name }) : t("importSessions.reminderMany", { count })}</b>
        <small>{names}</small>
      </span>
      <span className="imr-go">{t("importSessions.reminderGo")}</span>
      <button type="button" className="imr-x" aria-label={t("importSessions.reminderDismiss")} title={t("importSessions.reminderDismiss")} data-testid="import-reminder-dismiss" onClick={(e) => (e.stopPropagation(), dismiss())}>
        <Icon name="x" className="sm" />
      </button>
    </div>
  );
}
