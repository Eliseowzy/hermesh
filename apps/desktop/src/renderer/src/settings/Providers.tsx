import { useState } from "react";
import { useTranslation } from "react-i18next";
import type { Machine } from "@hermesh/proto/local";
import { AgentProblem } from "@hermesh/proto/machine";
import { codingAgentTitle, hasProviderUpdate } from "@hermesh/core";
import { AgentLogo, AgentTile, Mark } from "@hermesh/ui";
import { BrokenState, Defaults, broken, installUrls, logins, sortAgents, useMissingAgentList, whyBroken } from "../AgentList";
import { noteLoginStarted, useCheckAgents, useLoginPending } from "../agents";
import { local } from "../api";
import { Cat } from "../her/Cat";
import { ProviderMaintenance, providerActive, providerPhaseKey, useHerProviderInstall, useProviderOperationRunner } from "./ProviderMaintenance";
import { SRow, Switch } from "./common";
import { Icon } from "../icons";
import { useStore } from "../store";

// An environment's agent providers (docs/settings-environments.md §5.5): each installed one
// opening its page, the ones not installed after them (managed one-click installs first, external guides after).

export function Providers({ m, open }: { m: Machine; open: (agent: string) => void }) {
  const { t } = useTranslation("settings");
  const { t: f } = useTranslation("firstrun");
  const st = useStore();
  const { sending, run } = useProviderOperationRunner();
  const herInstall = useHerProviderInstall(m);
  const [pendingEnabled, setPendingEnabled] = useState<Record<string, boolean>>({});
  const live = m.online || m.local;
  const agents = sortAgents(m.status?.agents);
  const { installed, troubled, checking, missing, known } = agents;
  const missingList = useMissingAgentList(agents);
  const rootAccount = !!m.status?.providerMaintenance.length &&
    m.status.providerMaintenance.some((c) => c.account === "root") &&
    m.status.providerMaintenance.every((c) => !c.package);
  useCheckAgents(m.local || m.online, m.local ? undefined : m.machineId, m.local || !known);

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
  const orderedMissing = [...missingList.names].sort((a, b) => Number(!!capOf(b)?.package) - Number(!!capOf(a)?.package));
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
            const sub = active
              ? <>{a.version && <span className="mono">{a.version} · </span>}{m.online ? t(`maintenance.${providerPhaseKey(latest?.phase)}`) : t("maintenance.offline")}</>
              : upd
                ? <>{a.version && <span className="mono">{a.version} · </span>}{t("maintenance.canUpdate", { version: cap!.targetVersion })}</>
                : a.version && <span className="mono">{a.version}</span>;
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
      {known && missing.length > 0 && (
        <div>
          <div className="fhead">{t("providers.notInstalled")}</div>
          <div className="fgroup" role="list" aria-label={t("providers.notInstalled")} hidden={!orderedMissing.length}>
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
                  packageSpec: cap?.package ? `${cap.package}@${cap.targetVersion}` : undefined,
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
                desc = t("maintenance.installableRow", { pkg: cap.package, version: cap.targetVersion });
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
          </div>
          {missingList.toggle}
          {rootAccount && <p className="set-foot">{t("maintenance.rootAccount")}</p>}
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
      {isEnabled && <ProviderMaintenance machine={m} agent={agent} />}
    </div>
  );
}
