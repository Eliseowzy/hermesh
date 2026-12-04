import { useMemo, useState } from "react";
import { useTranslation } from "react-i18next";
import { create } from "@bufbuild/protobuf";
import { MigrationDecisionKind, MigrationRunningPolicy } from "@hermesh/proto/local";
import { ModelSelectionSchema } from "@hermesh/proto/session";
import { agentName } from "@hermesh/ui";
import { computeOversizeRemaining, formatMigrationBytes, preflightForDesktop } from "../migration";
import { useStore, type Sheet } from "../store";

export function MigrateSheet({ sheet }: { sheet: Extract<Sheet, { kind: "migrate" }> }) {
  const { t } = useTranslation("sheets");
  const st = useStore();
  const sess = st.sessions.find((s) => s.sessionId === sheet.sessionId);
  const targetMachine = st.machines.find((m) => m.machineId === sheet.targetMachineId);
  const targetName = targetMachine?.machineName || sheet.targetMachineId;

  const preflight = useMemo(
    () => (sess ? preflightForDesktop(sess, sheet.targetMachineId, st.machines, st.projects) : null),
    [sess, sheet.targetMachineId, st.machines, st.projects],
  );

  const [runningPolicy, setRunningPolicy] = useState<MigrationRunningPolicy>(
    sheet.runningPolicy ?? MigrationRunningPolicy.WAIT_TURN_END,
  );
  const availableAgents = preflight?.level === "resolve" ? preflight.fallbackAgents : [];
  const targetProjectId = preflight && (preflight.level === "ready" || preflight.level === "resolve") ? preflight.targetProjectId : undefined;
  const [chosenAgent, setChosenAgent] = useState<string>(
    sheet.targetModel?.instanceId || availableAgents[0] || "",
  );
  const [skippedPaths, setSkippedPaths] = useState<Set<string>>(() => new Set(sheet.excludePaths ?? []));

  const close = () => st.set({ sheet: null });

  if (!sess) {
    return (
      <>
        <h3 id="sheet-title">{t("migrate.title", { machine: targetName })}</h3>
        <div className="sheet-foot">
          <button className="btn" onClick={close}>{t("cancel")}</button>
        </div>
      </>
    );
  }

  const decision = sheet.initialDecision;

  // 1. Target disk full: strictly cancel-only (never offer to delete user files).
  if (decision?.kind === MigrationDecisionKind.DISK_FULL) {
    const needed = Math.max(Number(decision.diskRequiredBytes) - Number(decision.diskFreeBytes), Number(decision.diskRequiredBytes));
    const machineLabel = decision.diskMachineName || targetName;
    return (
      <>
        <h3 id="sheet-title">{t("migrate.diskTitle", { machine: machineLabel })}</h3>
        <p className="sub">{t("migrate.diskSub", { needed: formatMigrationBytes(needed) })}</p>
        <div className="sheet-foot">
          <button className="btn primary" onClick={close}>{t("cancel")}</button>
        </div>
      </>
    );
  }

  // 2. Oversize files: interactive per-file skip with live recalculation against effectiveLimit.
  if (decision?.kind === MigrationDecisionKind.OVERSIZE_FILES) {
    const { remainingBytes, effectiveLimit, fits } = computeOversizeRemaining(decision, skippedPaths);
    const allPaths = decision.oversizeFiles.map((f) => f.path);
    const togglePath = (p: string) => {
      setSkippedPaths((prev) => {
        const next = new Set(prev);
        if (next.has(p)) next.delete(p);
        else next.add(p);
        return next;
      });
    };
    const launchWithExcludes = (paths: string[]) => {
      st.set({ sheet: null });
      st.startMigration({
        session: sess,
        targetMachineId: sheet.targetMachineId,
        targetProjectId,
        targetModel: sheet.targetModel,
        runningPolicy: sheet.runningPolicy,
        excludePaths: paths,
        allowLargeTransfer: true,
        queuedPrompt: sheet.queuedPrompt,
      });
    };
    return (
      <>
        <h3 id="sheet-title">{t("migrate.oversizeTitle")}</h3>
        <p className="sub">
          {t("migrate.oversizeSub", {
            machine: targetName,
            limit: formatMigrationBytes(effectiveLimit),
          })}
        </p>
        <div className="mig-files">
          {decision.oversizeFiles.map((f) => {
            const skipped = skippedPaths.has(f.path);
            return (
              <div key={f.path} className={`mig-file-row ${skipped ? "skipped" : ""}`}>
                <span className="mig-file-path" title={f.path}>{f.path}</span>
                <span className="mig-file-size">{formatMigrationBytes(f.sizeBytes)}</span>
                <button
                  type="button"
                  className="btn sm"
                  onClick={() => togglePath(f.path)}
                >
                  {skipped ? t("migrate.keepFile") : t("migrate.skipFile")}
                </button>
              </div>
            );
          })}
        </div>
        <p className="sub mig-remaining">
          {t("migrate.remainingSummary", {
            remaining: formatMigrationBytes(remainingBytes),
            limit: formatMigrationBytes(effectiveLimit),
          })}
        </p>
        <div className="sheet-foot">
          <button className="btn" onClick={close}>{t("cancel")}</button>
          {fits ? (
            <button className="btn primary" onClick={() => launchWithExcludes([...skippedPaths])}>
              {t("migrate.moveRemaining", { size: formatMigrationBytes(remainingBytes) })}
            </button>
          ) : (
            <button className="btn primary" onClick={() => launchWithExcludes(allPaths)}>
              {t("migrate.skipAllAndMove", { count: allPaths.length })}
            </button>
          )}
        </div>
      </>
    );
  }

  // 3. Large transfer (>50 MB) soft confirmation.
  if (decision?.kind === MigrationDecisionKind.LARGE_TRANSFER) {
    const startConfirmed = () => {
      st.set({ sheet: null });
      st.startMigration({
        session: sess,
        targetMachineId: sheet.targetMachineId,
        targetProjectId,
        targetModel: sheet.targetModel,
        runningPolicy: sheet.runningPolicy,
        excludePaths: sheet.excludePaths ?? [],
        allowLargeTransfer: true,
        queuedPrompt: sheet.queuedPrompt,
      });
    };
    return (
      <>
        <h3 id="sheet-title">{t("migrate.largeTitle", { machine: targetName })}</h3>
        <p className="sub">
          {t("migrate.largeSub", { size: formatMigrationBytes(decision.totalTransferBytes) })}
        </p>
        <div className="sheet-foot">
          <button className="btn" onClick={close}>{t("cancel")}</button>
          <button className="btn primary" onClick={startConfirmed}>{t("migrate.continueBtn")}</button>
        </div>
      </>
    );
  }

  // 4. Preflight resolve: running session policy and/or cross-agent switch.
  const needsRunningChoice = preflight?.level === "resolve" && (preflight.isRunning || preflight.isWaitingInput);
  const needsAgentSwitch = preflight?.level === "resolve" && preflight.needsAgentSwitch;
  const fromAgentLabel = agentName(sess.agent || sess.modelSelection?.instanceId || "");

  const startResolved = () => {
    st.set({ sheet: null });
    const targetModel =
      needsAgentSwitch && chosenAgent
        ? create(ModelSelectionSchema, { instanceId: chosenAgent, model: "" })
        : sheet.targetModel;
    st.startMigration({
      session: sess,
      targetMachineId: sheet.targetMachineId,
      targetProjectId,
      targetModel,
      runningPolicy: needsRunningChoice ? runningPolicy : MigrationRunningPolicy.UNSPECIFIED,
      excludePaths: sheet.excludePaths ?? [],
      allowLargeTransfer: false,
      queuedPrompt: sheet.queuedPrompt,
    });
  };

  return (
    <>
      <h3 id="sheet-title">{t("migrate.title", { machine: targetName })}</h3>
      {needsRunningChoice && (
        <div className="mig-sec">
          <p className="sub">{t("migrate.runningSub")}</p>
          <label className={`mig-opt ${runningPolicy === MigrationRunningPolicy.WAIT_TURN_END ? "sel" : ""}`}>
            <input
              type="radio"
              name="mig-run-policy"
              checked={runningPolicy === MigrationRunningPolicy.WAIT_TURN_END}
              onChange={() => setRunningPolicy(MigrationRunningPolicy.WAIT_TURN_END)}
            />
            <span>
              <b>{t("migrate.waitTurn")}</b>
              <small>{t("migrate.waitTurnDesc")}</small>
            </span>
          </label>
          <label className={`mig-opt ${runningPolicy === MigrationRunningPolicy.INTERRUPT_NOW ? "sel" : ""}`}>
            <input
              type="radio"
              name="mig-run-policy"
              checked={runningPolicy === MigrationRunningPolicy.INTERRUPT_NOW}
              onChange={() => setRunningPolicy(MigrationRunningPolicy.INTERRUPT_NOW)}
            />
            <span>
              <b>{t("migrate.interruptNow")}</b>
              <small>{t("migrate.interruptNowDesc")}</small>
            </span>
          </label>
        </div>
      )}
      {needsAgentSwitch && availableAgents.length > 0 && (
        <div className="mig-sec">
          <p className="sub">{t("migrate.agentSub", { machine: targetName, fromAgent: fromAgentLabel })}</p>
          {availableAgents.map((a) => (
            <label key={a} className={`mig-opt ${chosenAgent === a ? "sel" : ""}`}>
              <input
                type="radio"
                name="mig-agent"
                checked={chosenAgent === a}
                onChange={() => setChosenAgent(a)}
              />
              <span><b>{agentName(a)}</b></span>
            </label>
          ))}
        </div>
      )}
      <div className="sheet-foot">
        <button className="btn" onClick={close}>{t("cancel")}</button>
        <button
          className="btn primary"
          disabled={needsAgentSwitch && !chosenAgent}
          onClick={startResolved}
        >
          {t("migrate.moveBtn", { machine: targetName })}
        </button>
      </div>
    </>
  );
}
