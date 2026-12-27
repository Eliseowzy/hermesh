import { useEffect, useState } from "react";
import { useTranslation } from "react-i18next";
import type { Machine } from "@hermesh/proto/local";
import { AgentProblem } from "@hermesh/proto/machine";
import { codingAgentTitle, hasProviderUpdate } from "@hermesh/core";
import { AgentLogo, AgentTile, Mark } from "@hermesh/ui";
import { BrokenState, Defaults, broken, installUrls, logins, sortAgents, whyBroken } from "../AgentList";
import { noteLoginStarted, useCheckAgents, useLoginPending, useLookUpReleases } from "../agents";
import { local, sessions as sessionApi } from "../api";
import { agentOf, dismissImport, importAgent, resumeImport, stopImport, summaryOf, useImportable, useImportables, useImporters, useImportJob, waiting } from "../importJobs";
import { Cat } from "../her/Cat";
import { packageSpec, ProviderMaintenance, providerActive, providerPhaseKey, useHerProviderInstall, useProviderOperationRunner } from "./ProviderMaintenance";
import { ProviderNetworkSection } from "./Network";
import { networkEntrySummary, providerOverrideBadge } from "./networkModel";
import { machineAnswers } from "../skew";
import { SRow, Switch } from "./common";
import { Icon } from "../icons";
import { errorText, useStore } from "../store";

// An environment's agent providers (docs/settings-environments.md §5.5): each installed one
// opening its page, the ones not installed after them (managed one-click installs first, external guides after).

export function Providers({ m, open, openNetwork }: { m: Machine; open: (agent: string) => void; openNetwork: () => void }) {
  const { t } = useTranslation("settings");
  const { t: f } = useTranslation("firstrun");
  const st = useStore();
  const { sending, run } = useProviderOperationRunner();
  const herInstall = useHerProviderInstall(m);
  const [pendingEnabled, setPendingEnabled] = useState<Record<string, boolean>>({});
  const live = m.online || m.local;
  const agents = sortAgents(m.status?.agents);
  const { installed, troubled, checking, missing, moreMissing, known } = agents;
  // How many of each agent's own conversations wait to be imported: said quietly on its row (docs/session-import.md §2.1).
  const importers = useImporters(live ? m.machineId : undefined);
  const importables = useImportables(m.machineId, (importers ?? []).map((p) => p.instanceId), !!importers?.length);
  const importableOf = (name: string) => {
    const p = importers?.find((x) => agentOf(x) === name);
    return p ? waiting(importables?.get(p.instanceId)) : 0;
  };
  const rootAccount = !!m.status?.providerMaintenance.length &&
    m.status.providerMaintenance.some((c) => c.account === "root") &&
    m.status.providerMaintenance.every((c) => !c.package);
  useCheckAgents(m.local || m.online, m.local ? undefined : m.machineId, m.local || !known);
  useLookUpReleases(live, m);

  const capOf = (name: string) => m.status?.providerMaintenance.find((c) => c.provider === name);
  const latestOf = (name: string) => m.status?.providerOperations.findLast((j) => j.request?.provider === name);
  const openInstall = (agent: string) => st.set({ sheet: { kind: "installProvider", machineId: m.machineId, agent } });
  const toggleEnabled = async (agent: string, enabled: boolean) => {
    setPendingEnabled((prev) => ({ ...prev, [agent]: enabled }));
    try {
      await st.run(() => local.setAgentEnabled({ machineId: m.machineId, agent, enabled }));
    } finally {
      setPendingEnabled((prev) => {
        const next = { ...prev };
        delete next[agent];
        return next;
      });
    }
  };

  const row = (name: string, value: React.ReactNode, sub?: React.ReactNode, go = true) => (
    <button key={name} className="frow go" role="listitem" aria-label={codingAgentTitle(name)} disabled={!go} onClick={() => open(name)}>
      <AgentTile agent={name} size={26} />
      <div className="ft">
        <div className="fn">{codingAgentTitle(name)}</div>
        {sub && <div className="fdesc">{sub}</div>}
      </div>
      <span className="fv-side">{value}</span>
      {go && <Icon name="chevR" className="sm chev" />}
    </button>
  );

  // Managed one-click installable providers appear ahead of external-only providers.
  const orderedMissing = [...missing].sort((a, b) => Number(moreMissing.includes(a)) - Number(moreMissing.includes(b)) || Number(!!capOf(b)?.package) - Number(!!capOf(a)?.package));
  // Folded under its count, until there is something in it to act on or follow: an install, or nothing installed at all.
  const [missingOpen, setMissingOpen] = useState(false);
  const missingMatters = known && ((installed.length === 0 && troubled.length === 0) || missing.some((name) => {
    const phase = latestOf(name)?.phase;
    return providerActive(phase) || phase === "failed" || phase === "interrupted" || herInstall.startingAgent === name || !!herInstall.linkedOf(name);
  }));
  useEffect(() => {
    if (missingMatters) setMissingOpen(true);
  }, [missingMatters]);
  const hasHistory = (m.status?.providerOperations.length ?? 0) > 0;

  return (
    <div className="form">
      <div>
        <div className="fgroup" role="list" aria-label={t("env.providers")}>
          {!known && (
            <div className="frow muted">
              {(m.online || m.local) && <Mark size={14} variant="seq" />}
              {m.online || m.local ? f("prepare.checking") : t("providers.offline")}
            </div>
          )}
          {installed.map((a) => {
            const cap = capOf(a.name);
            const latest = latestOf(a.name);
            const active = providerActive(latest?.phase);
            const linked = herInstall.linkedOf(a.name);
            const isEnabled = a.name in pendingEnabled ? pendingEnabled[a.name] : !a.disabled;
            const upd = isEnabled && hasProviderUpdate(cap?.managedVersion, cap?.targetVersion);
            const waitingHere = isEnabled && a.loggedIn ? importableOf(a.name) : 0;
            const routeBadge = providerOverrideBadge(t, a.networkProxy);
            const baseSub = active
              ? <>{a.version && <span className="mono">{a.version} · </span>}{m.online ? t(`maintenance.${providerPhaseKey(latest?.phase)}`) : t("maintenance.offline")}</>
              : upd
                ? <>{a.version && <span className="mono">{a.version} · </span>}{t("maintenance.canUpdate", { version: cap!.targetVersion })}</>
                : waitingHere
                  ? <>{a.version && <span className="mono">{a.version} · </span>}<span data-testid={`provider-importable-${a.name}`}>{t("providers.importableCount", { count: waitingHere })}</span></>
                  : a.version && <span className="mono">{a.version}</span>;
            const sub = baseSub && routeBadge
              ? <>{baseSub}<span className="mono"> · {routeBadge}</span></>
              : baseSub || (routeBadge ? <span className="mono">{routeBadge}</span> : undefined);
            const status = !isEnabled
              ? <span>{t("providers.disabled")}</span>
              : active && m.online
                ? <span className="set-checking"><Mark size={11} variant="seq" />{t(`maintenance.${providerPhaseKey(latest?.phase)}`)}</span>
                : <span className={a.loggedIn ? "" : "warn"}>{f(a.loggedIn ? "prepare.signedIn" : "prepare.notSignedIn")}</span>;
            const title = codingAgentTitle(a.name);
            return (
              <div key={a.name} className={`frow frow-prov ${isEnabled ? "" : "dim"}`} role="listitem" aria-label={title}>
                <button type="button" className="frow-main" onClick={() => open(a.name)}>
                  <span className={isEnabled ? undefined : "set-gray-tile"}><AgentTile agent={a.name} size={26} /></span>
                  <div className="ft">
                    <div className="fn">{title}</div>
                    {sub && <div className="fdesc">{sub}</div>}
                  </div>
                  <span className="fv-side">{status}</span>
                  <Icon name="chevR" className="sm chev" />
                </button>
                {linked && (
                  <button
                    type="button"
                    className="set-her-chatlink"
                    style={{ marginRight: 10, fontSize: 12 }}
                    onClick={() => herInstall.openSession(linked.sessionId)}
                  >
                    {t("maintenance.installChat")} <Icon name="ext" className="xs" />
                  </button>
                )}
                <span className="frow-sep" aria-hidden="true" />
                <Switch
                  on={isEnabled}
                  label={t("providers.toggleLabel", { agent: title })}
                  disabled={!live || a.name in pendingEnabled}
                  set={(on) => void toggleEnabled(a.name, on)}
                />
              </div>
            );
          })}
          {troubled.map((a) => {
            const latest = latestOf(a.name);
            const active = providerActive(latest?.phase);
            const linked = herInstall.linkedOf(a.name);
            const herActive = linked?.phase === "running" || linked?.phase === "attention";
            return row(
              a.name,
              active && m.online
                ? <span className="set-checking"><Mark size={11} variant="seq" />{t(`maintenance.${providerPhaseKey(latest?.phase)}`)}</span>
                : herActive
                  ? linked.phase === "attention"
                    ? <span className="warn">{t("maintenance.confirmInChat")}</span>
                    : <span className="set-checking"><Mark size={11} variant="seq" />{t("maintenance.herRunningShort")}</span>
                  : <BrokenState a={a} />,
              active
                ? (m.online ? t(`maintenance.${providerPhaseKey(latest?.phase)}`) : t("maintenance.offline"))
                : herActive
                  ? t(linked.phase === "attention" ? "maintenance.herAttention" : "maintenance.herRunning")
                  : whyBroken(a, f),
            );
          })}
          {checking.map((a) => row(a.name, <span className="set-checking"><Mark size={11} variant="seq" />{f("prepare.checking")}</span>, undefined, false))}
        </div>
        <p className="set-foot">{t("providers.note")}</p>
      </div>
      {/* What every provider here goes by: how it reaches the network. */}
      <div className="fgroup">
        <button className="frow go" aria-label={t("env.network")} disabled={!live} onClick={openNetwork}>
          <div className="ft">
            <div className="fn">{t("env.network")}</div>
          </div>
          <span className="fv-side">{!live ? "—" : machineAnswers(m, "TestNetworkProxy") === false ? t("env.needsUpdate") : networkEntrySummary(t, m)}</span>
          <Icon name="chevR" className="sm chev" />
        </button>
      </div>
      {known && missing.length > 0 && (
        <div>
          <button type="button" className="ag-add ag-more" aria-expanded={missingOpen} onClick={() => setMissingOpen(!missingOpen)}>
            <Icon name={missingOpen ? "chevD" : "chevR"} />
            {t("providers.notInstalledCount", { count: missing.length })}
          </button>
          {missingOpen && <div className="fgroup" role="list" aria-label={t("providers.notInstalled")}>
            {orderedMissing.map((name) => {
              const cap = capOf(name);
              const canManage = !!cap?.package;
              const job = latestOf(name);
              const active = providerActive(job?.phase);
              const failed = job?.phase === "failed" || job?.phase === "interrupted";
              const url = installUrls[name];
              const linked = herInstall.linkedOf(name);
              const starting = herInstall.startingAgent === name;
              const herActive = starting || linked?.phase === "running" || linked?.phase === "attention";
              const canAskHerExternal = !canManage && !!url && herInstall.herReady;
              const bright = canManage || active || failed || herActive || canAskHerExternal;
              const startHerExternal = () =>
                void herInstall.askHer(name, { kind: "install", docUrl: url, loginCmd: logins[name]?.text });
              const startHerFixManaged = () =>
                void herInstall.askHer(name, {
                  kind: "fix_managed",
                  packageSpec: cap?.package ? packageSpec(cap) : undefined,
                  failureDetail: job?.detail,
                  docUrl: url,
                  loginCmd: logins[name]?.text,
                });

              let desc: React.ReactNode;
              if (active) {
                desc = m.online ? [t(`maintenance.${providerPhaseKey(job?.phase)}`), job?.detail].filter(Boolean).join(" · ") : t("maintenance.offline");
              } else if (starting) {
                desc = t("maintenance.herStarting");
              } else if (linked?.phase === "attention") {
                desc = <span className="warn">{t("maintenance.herAttention")}</span>;
              } else if (linked?.phase === "running") {
                desc = t("maintenance.herRunning");
              } else if (failed) {
                desc = <span className="warn">{job?.detail || t(`maintenance.${providerPhaseKey(job?.phase)}`)}</span>;
              } else if (linked?.phase === "failed") {
                desc = <span className="warn">{t("maintenance.herFailed")}</span>;
              } else if (linked?.phase === "done") {
                desc = t("maintenance.herDoneMissing");
              } else if (canManage) {
                desc = t("maintenance.installableRow", { pkg: packageSpec(cap) });
              } else if (canAskHerExternal) {
                desc = t("maintenance.askHerRow");
              } else {
                desc = t("maintenance.externalRow", { machine: m.machineName });
              }

              return (
                <div key={name} className={`frow ${bright ? "" : "muted"}`} role="listitem" aria-label={codingAgentTitle(name)}>
                  {bright && !(failed && !canManage) ? <AgentTile agent={name} size={26} /> : <span className="set-gray"><AgentLogo agent={name} size={16} /></span>}
                  <div className="ft">
                    <div className="fn">{codingAgentTitle(name)}</div>
                    <div className="fdesc">{desc}</div>
                  </div>
                  {active ? (
                    <>
                      <span className="fv-side set-checking">
                        {m.online && <Mark size={11} variant="seq" />}
                        {t(`maintenance.${providerPhaseKey(job?.phase)}`)}
                      </span>
                      {m.online && (job?.phase === "preflight" || job?.phase === "waiting") && (
                        <button type="button" className="btn" disabled={sending} onClick={() => void run(m, name, "cancel", cap?.managedVersion ?? "", cap?.targetVersion ?? "", job)}>
                          {t("maintenance.cancel")}
                        </button>
                      )}
                    </>
                  ) : starting ? (
                    <span className="fv-side set-checking">
                      <Mark size={11} variant="seq" />
                      {t("maintenance.herRunningShort")}
                    </span>
                  ) : linked?.phase === "attention" ? (
                    <button type="button" className="btn set-her-attn" onClick={() => herInstall.openSession(linked.sessionId)}>
                      <span className="set-her-dot" aria-hidden="true" />
                      {t("maintenance.confirmInChat")} <Icon name="ext" className="xs" />
                    </button>
                  ) : linked?.phase === "running" ? (
                    <>
                      <span className="fv-side set-checking">
                        <Mark size={11} variant="seq" />
                        {t("maintenance.herRunningShort")}
                      </span>
                      <button type="button" className="btn" onClick={() => herInstall.openSession(linked.sessionId)}>
                        {t("maintenance.openChat")} <Icon name="ext" className="xs" />
                      </button>
                    </>
                  ) : job?.phase === "interrupted" ? (
                    <button type="button" className="btn" disabled={!m.online || sending} onClick={() => void run(m, name, "verify", "", "", job)}>
                      {t("maintenance.reverify")}
                    </button>
                  ) : canManage ? (
                    <>
                      {linked && (
                        <button type="button" className="btn" onClick={() => herInstall.openSession(linked.sessionId)}>
                          {t("maintenance.openChat")} <Icon name="ext" className="xs" />
                        </button>
                      )}
                      {failed && herInstall.herReady && (
                        <button type="button" className="btn set-her-btn" disabled={herInstall.startingAgent !== null} onClick={startHerFixManaged}>
                          <span className="set-her-cat"><Cat small /></span>
                          {t("maintenance.askHerFix")}
                        </button>
                      )}
                      <button type="button" className="btn" disabled={!m.online} onClick={() => openInstall(name)}>
                        {t(failed ? "maintenance.retry" : "maintenance.installPrompt")}
                      </button>
                    </>
                  ) : canAskHerExternal ? (
                    <>
                      {linked ? (
                        <button type="button" className="btn" onClick={() => herInstall.openSession(linked.sessionId)}>
                          {t("maintenance.openChat")} <Icon name="ext" className="xs" />
                        </button>
                      ) : (
                        <button
                          type="button"
                          className="set-her-doc"
                          aria-label={t("maintenance.howToInstall")}
                          title={t("maintenance.howToInstall")}
                          onClick={() => window.hermesh?.openExternal(url)}
                        >
                          <Icon name="ext" className="xs" />
                        </button>
                      )}
                      <button type="button" className="btn set-her-btn" disabled={herInstall.startingAgent !== null} onClick={startHerExternal}>
                        <span className="set-her-cat"><Cat small /></span>
                        {t("maintenance.askHerInstall")}
                      </button>
                    </>
                  ) : url ? (
                    <button type="button" className="link fv-side" onClick={() => window.hermesh?.openExternal(url)}>
                      {t("maintenance.howToInstall")} <Icon name="ext" className="xs" />
                    </button>
                  ) : null}
                </div>
              );
            })}
          </div>}
          {missingOpen && rootAccount && <p className="set-foot">{t("maintenance.rootAccount")}</p>}
        </div>
      )}
      {(hasHistory || m.local || m.online) && (
        <div className="set-acts">
          {hasHistory && <button type="button" className="btn" onClick={() => open("history")}>{t("maintenance.history")}</button>}
          {(m.local || m.online) && (
            <button type="button" className="btn push" onClick={() => void local.checkAgents({ machineId: m.machineId }).catch(() => {})}>
              {t("providers.recheck")}
            </button>
          )}
        </div>
      )}
    </div>
  );
}

/** A provider's page: who it is and whether it is signed in, signing in, its sessions' default model, and its CLI maintenance/test. */
export function Provider({ m, agent }: { m: Machine; agent: string }) {
  const { t } = useTranslation("settings");
  const { t: f } = useTranslation("firstrun");
  const st = useStore();
  const herInstall = useHerProviderInstall(m);
  const a = m.status?.agents.find((x) => x.name === agent);
  const cap = m.status?.providerMaintenance.find((c) => c.provider === agent);
  const latest = m.status?.providerOperations.findLast((j) => j.request?.provider === agent);
  const active = providerActive(latest?.phase);
  const linked = herInstall.linkedOf(agent);
  const startingHer = herInstall.startingAgent === agent;
  const [rechecking, setRechecking] = useState(false);
  const [pendingEnabled, setPendingEnabled] = useState<boolean | null>(null);
  const live = m.online || m.local;
  const isEnabled = pendingEnabled ?? !a?.disabled;
  const waitingLogin = useLoginPending(m.local ? agent : "") && !a?.loggedIn;
  useCheckAgents(m.local || m.online, m.local ? undefined : m.machineId, m.local);
  useLookUpReleases(live, m);
  const recheck = async () => {
    setRechecking(true);
    try {
      await local.checkAgents({ machineId: m.machineId }).catch(() => {});
    } finally {
      setRechecking(false);
    }
  };
  const toggleEnabled = async (enabled: boolean) => {
    setPendingEnabled(enabled);
    try {
      await st.run(() => local.setAgentEnabled({ machineId: m.machineId, agent, enabled }));
    } finally {
      setPendingEnabled(null);
    }
  };
  const title = codingAgentTitle(agent);
  // Logging in runs in this Mac's Terminal: another machine's agent is logged in there.
  const login = m.local ? logins[agent] : undefined;
  const canInstallCli = !!(cap?.package && !cap.managedVersion && a?.problem === AgentProblem.APP_WITHOUT_CLI);
  const guideUrl = installUrls[agent];

  return (
    <div className="form set-env" role="region" aria-label={title}>
      <div className="set-hero">
        <span className={isEnabled ? undefined : "set-gray-tile"}><AgentTile agent={agent} size={64} /></span>
        <b>{title}</b>
        <span className="sub">
          {m.machineName}
          {a?.version && (
            <>
              {" · "}
              <span className="mono">{a.version}</span>
            </>
          )}
        </span>
        {a && (a.available || broken(a)) && (
          !isEnabled ? (
            <span className="set-pill">
              <i />
              {t("providers.disabled")}
            </span>
          ) : broken(a) ? <span className="set-pill"><BrokenState a={a} /></span> : (
            <span className={`set-pill ${a.loggedIn ? "on" : "warn"}`}>
              <i />
              {f(a.loggedIn ? "prepare.signedIn" : "prepare.notSignedIn")}
            </span>
          )
        )}
      </div>
      {a && (a.available || a.disabled) && (
        <div>
          <div className="fgroup">
            <SRow
              title={t("providers.enableTitle", { agent: title })}
              desc={t("providers.enableDesc", { machine: m.machineName })}
            >
              <Switch
                on={isEnabled}
                label={t("providers.enableTitle", { agent: title })}
                disabled={!live || pendingEnabled !== null}
                set={(on) => void toggleEnabled(on)}
              />
            </SRow>
          </div>
        </div>
      )}
      {isEnabled && a && broken(a) && (
        <div className="set-banner" role="status">
          <div className="ft">
            <div>
              {active
                ? (m.online ? t(`maintenance.${providerPhaseKey(latest?.phase)}`) : t("maintenance.offline"))
                : startingHer
                  ? t("maintenance.herStarting")
                  : linked?.phase === "attention"
                    ? t("maintenance.herAttention")
                    : linked?.phase === "running"
                      ? t("maintenance.herRunning")
                      : whyBroken(a, f)}
            </div>
          </div>
          {active && m.online ? (
            <span className="fv-side set-checking"><Mark size={11} variant="seq" />{t(`maintenance.${providerPhaseKey(latest?.phase)}`)}</span>
          ) : startingHer ? (
            <span className="fv-side set-checking"><Mark size={11} variant="seq" />{t("maintenance.herRunningShort")}</span>
          ) : linked?.phase === "attention" ? (
            <button type="button" className="btn set-her-attn" onClick={() => herInstall.openSession(linked.sessionId)}>
              <span className="set-her-dot" aria-hidden="true" />
              {t("maintenance.confirmInChat")} <Icon name="ext" className="xs" />
            </button>
          ) : linked?.phase === "running" ? (
            <>
              <span className="fv-side set-checking"><Mark size={11} variant="seq" />{t("maintenance.herRunningShort")}</span>
              <button type="button" className="btn" onClick={() => herInstall.openSession(linked.sessionId)}>
                {t("maintenance.openChat")} <Icon name="ext" className="xs" />
              </button>
            </>
          ) : (
            <>
              {canInstallCli && (
                <button type="button" className="btn primary" disabled={!m.online} onClick={() => st.set({ sheet: { kind: "installProvider", machineId: m.machineId, agent } })}>
                  {t("maintenance.installCliPrompt")}
                </button>
              )}
              {!canInstallCli && herInstall.herReady && (
                <button
                  type="button"
                  className="btn set-her-btn"
                  disabled={herInstall.startingAgent !== null}
                  onClick={() =>
                    void herInstall.askHer(agent, {
                      kind: "fix_broken",
                      docUrl: guideUrl,
                      failureDetail: whyBroken(a, f),
                      loginCmd: logins[agent]?.text,
                    })
                  }
                >
                  <span className="set-her-cat"><Cat small /></span>
                  {t("maintenance.askHerFix")}
                </button>
              )}
              {linked && (
                <button type="button" className="btn" onClick={() => herInstall.openSession(linked.sessionId)}>
                  {t("maintenance.openChat")} <Icon name="ext" className="xs" />
                </button>
              )}
              {!canInstallCli && guideUrl && (
                <button type="button" className="btn" onClick={() => window.hermesh?.openExternal(guideUrl)}>
                  {t("maintenance.howToInstall")}
                </button>
              )}
              <button type="button" className="btn" disabled={!m.online && !m.local} onClick={() => void local.checkAgents({ machineId: m.machineId }).catch(() => {})}>
                {t("providers.recheck")}
              </button>
            </>
          )}
        </div>
      )}
      {isEnabled && a && a.available && !a.loggedIn && (
        <div className="set-banner" role="status">
          {waitingLogin ? (
            <>
              <Mark size={12} variant="seq" />
              <div className="ft">{f("prepare.waitingLogin")}</div>
            </>
          ) : (
            <div className="ft">
              <div>{f("prepare.loginFirst", { agent: title })}</div>
              {login && <div className="fdesc mono">{login.text}</div>}
            </div>
          )}
          {!waitingLogin && login && (
            <button className="btn" onClick={() => (window.hermesh?.runInTerminal(login.key), noteLoginStarted(agent))}>
              <Icon name="terminal" />
              {f("prepare.runInTerminal")}
            </button>
          )}
          <button type="button" className="btn" disabled={(!m.online && !m.local) || rechecking || a.checking} onClick={() => void recheck()}>
            {t("providers.recheck")}
          </button>
        </div>
      )}
      {isEnabled && a && a.models.length > 0 && <Defaults a={a} m={m} />}
      {isEnabled && a && a.models.length === 0 && a.loggedIn && (a.modelsState === "known" || a.modelsState === "error") && (
        <section aria-label={f("prepare.defaultsHead")}>
          <div className="fhead">{f("prepare.defaultsHead")}</div>
          <div className="fgroup">
            <SRow
              title={<span className={a.modelsState === "known" ? "warn" : undefined}>{f(`prepare.models.${a.modelsState === "known" ? "emptyTitle" : "errorTitle"}`)}</span>}
              desc={f(`prepare.models.${a.modelsState === "known" ? "empty" : "error"}`, { agent: title })}
            >
              <button type="button" className="btn" disabled={(!m.online && !m.local) || rechecking || a.checking} onClick={() => void recheck()}>
                {t("providers.recheck")}
              </button>
            </SRow>
          </div>
        </section>
      )}
      {isEnabled && a && a.models.length === 0 && a.loggedIn && a.modelsState === "unsupported" && (
        <section aria-label={f("prepare.defaultsHead")}>
          <div className="fhead">{f("prepare.defaultsHead")}</div>
          <p className="set-foot">{f("prepare.models.unsupported", { agent: title })}</p>
        </section>
      )}
      {isEnabled && a?.loggedIn && <SessionImport m={m} agent={agent} />}
      {isEnabled && <ProviderNetworkSection m={m} a={a} />}
      {isEnabled && <ProviderMaintenance machine={m} agent={agent} />}
    </div>
  );
}

/**
 * Importing an agent's own conversations, after the one reminder (docs/session-import.md §2.4, §2.5):
 * how many are left, the import sheet, and importing new ones as they come.
 */
function SessionImport({ m, agent: driver }: { m: Machine; agent: string }) {
  const { t } = useTranslation("settings");
  const { t: ts } = useTranslation("sheets");
  const st = useStore();
  const live = m.online || m.local;
  const importers = useImporters(live ? m.machineId : undefined);
  const inst = importers?.find((p) => agentOf(p) === driver);
  // A job going on (begun here, in the main window or elsewhere): this window has no sidebar to show it.
  const tracked = useImportJob();
  const job = tracked?.machineId === m.machineId ? summaryOf(tracked) : undefined;
  useEffect(() => {
    if (inst) resumeImport(m.machineId);
  }, [inst, m.machineId]);
  useEffect(() => {
    if (!job || job.running || st.sheet?.kind === "importSessions") return;
    dismissImport();
    if (job.failed) st.show(ts("importSessions.failedCard", { done: job.done, failed: job.failed }), undefined, true);
    else if (job.stopped) st.show(ts("importSessions.stoppedToast", { done: job.done, left: job.left }));
    else st.show(ts("importSessions.doneToast", { count: job.done }));
  }, [tracked?.job.jobId, job?.running]);
  const importable = useImportable(m.machineId, inst?.instanceId ?? "", !!inst);
  const [auto, setAuto] = useState<boolean>();
  const agent = inst?.displayName || codingAgentTitle(driver);
  const on = auto ?? importable?.autoImport ?? false;
  const work = importable?.folders.filter((f) => !f.temporary) ?? [];
  const left = waiting(importable);
  const done = importable?.folders.reduce((n, f) => n + f.imported, 0) ?? 0;
  const desc = !live
    ? t("providers.importOffline")
    : !importable
      ? t("providers.importReading", { agent })
      : (left ? t("providers.importLeft", { count: left, folders: work.filter((f) => f.count > f.imported).length, machine: m.machineName }) : t("providers.importNone")) +
        t("providers.importDone", { count: done });
  const setAutoImport = async (enabled: boolean) => {
    if (!inst) return;
    setAuto(enabled);
    const ok = await st.run(() => sessionApi.setAutoImport({ commandId: crypto.randomUUID(), machineId: m.machineId, instanceId: inst.instanceId, enabled }));
    if (!ok) setAuto(!enabled);
  };
  // Not an agent imported from, or one that cannot be (it does not list its sessions).
  if ((importers && !inst) || importable === null) return null;
  return (
    <section aria-label={t("providers.importHead")} data-testid="session-import-settings">
      <div className="fhead">{t("providers.importHead")}</div>
      <div className="fgroup">
        <SRow
          title={t("providers.importTitle", { agent })}
          desc={
            job?.running
              ? `${ts("importSessions.progress", { done: job.done + job.failed, total: job.total })} · ${job.steps > 1 ? ts("importSessions.progressStep", { agent: job.agent, step: job.step, steps: job.steps }) : ts("importSessions.progressSub")}`
              : desc
          }
        >
          {job?.running ? (
            <button type="button" className="btn" data-testid="session-import-stop" onClick={() => void stopImport().catch((e) => st.show(errorText(e), undefined, true))}>
              {ts("importSessions.stop")}
            </button>
          ) : (
            <button
              type="button"
              className="btn"
              data-testid="session-import-open"
              disabled={!inst}
              onClick={() => inst && st.set({ sheet: { kind: "importSessions", machineId: m.machineId, agents: [importAgent(inst)] } })}
            >
              {t("providers.importGo")}
            </button>
          )}
        </SRow>
        <SRow title={t("providers.autoTitle")} desc={t("providers.autoDesc", { agent })}>
          <Switch on={on} label={t("providers.autoTitle")} disabled={!inst || !importable} set={(v) => void setAutoImport(v)} />
        </SRow>
      </div>
    </section>
  );
}
