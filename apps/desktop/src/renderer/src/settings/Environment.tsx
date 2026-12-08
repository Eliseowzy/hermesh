import { useEffect, useRef, useState } from "react";
import type { TFunction } from "i18next";
import { useTranslation } from "react-i18next";
import { RuntimeMode } from "@hermesh/proto/identity";
import type { Machine } from "@hermesh/proto/local";
import { SessionStatus } from "@hermesh/proto/session";
import { agoText, codingAgentTitle, dateOf, formatBytes, isActive, newerVersion, platformTitle } from "@hermesh/core";
import type { DaemonInfo } from "../../../shared/daemon";
import { i18n } from "../../../shared/i18n";
import { sortAgents } from "../AgentList";
import { useCheckAgents } from "../agents";
import { local } from "../api";
import { Problems } from "../health";
import { herDataKept } from "../her/environments";
import { EnvironmentBadge, Icon } from "../icons";
import { machineAnswers } from "../skew";
import { useNow, useStore, type Store } from "../store";
import { EnvHer } from "./EnvHer";
import { Network } from "./Network";
import { networkEntrySummary } from "./networkModel";
import { Projects } from "./Projects";
import { ProviderHistory } from "./ProviderMaintenance";
import { Providers, Provider } from "./Providers";
import { RemoteDesktop } from "./RemoteDesktop";
import { StayOnline } from "./StayOnline";
import { Storage, useWorkspaces } from "./Storage";
import { SRow } from "./common";
import { validateMachineName } from "./machineName";
import { screenState } from "../screenModel";

// An environment's page and what opens from it (docs/settings-environments.md §5.3): a machine
// of the owner's, or this Mac, which may not be one.

/** "这台 Mac" for this Mac (one or not), else the machine's name. */
export function envTitle(t: TFunction<"settings">, m?: Machine): string {
  return !m || m.local ? t("thisMac") : m.machineName;
}

/** What the title bar says for an environment's item ("<id>/providers/codex": Codex). */
export function envItemTitle(t: TFunction<"settings">, item: string, m?: Machine): string {
  const [, sub, x] = item.split("/");
  if (sub === "providers" && x === "history") return t("maintenance.history");
  if (sub === "providers") return x ? codingAgentTitle(x) : t("env.providers");
  if (sub === "network") return t("env.network");
  if (sub === "projects") return t("env.projects");
  if (sub === "her") return t("env.her");
  if (sub === "screen") return t("env.screen");
  if (sub === "storage") return t("env.storage");
  return envTitle(t, m);
}

/** The tasks running or waiting for an answer there. */
export function runningOn(st: Store, machineId: string): number {
  return st.sessions.filter((x) => x.machineId === machineId && (isActive(x) || x.status === SessionStatus.WAITING_INPUT)).length;
}

/** Whether this Mac's background service runs, as the app manages it. */
export function useDaemon(): DaemonInfo | null {
  const [d, setD] = useState<DaemonInfo | null>(null);
  useEffect(() => {
    window.hermesh?.daemonState().then(setD);
    return window.hermesh?.onDaemonState(setD);
  }, []);
  return d;
}

/** + beside Environments: this Mac, while it isn't one, and another computer or server. */
export async function addEnvironmentMenu(st: Store, t: TFunction<"settings">) {
  const thisOne = !st.status?.localMachineEnabled;
  const id = await window.hermesh?.popupMenu([...(thisOne ? [{ id: "this", label: t("env.addThis") }] : []), { id: "other", label: t("env.addOther") }]);
  if (id === "this") await addThisMac(st);
  if (id === "other") st.set({ sheet: { kind: "addMachine" } });
}

/** Makes this Mac an environment (Touch ID: its machine is signed by the root key). */
export const addThisMac = (st: Store) => st.run(() => local.setLocalMachine({ enabled: true, machineName: st.status?.localMachineName ?? "" }));

export { validateMachineName };

/**
 * The environment page, or what opens from it: item is "<machine id>[/providers[/<agent>] |
 * /projects | /her | /storage]"; "this" while this Mac is not an environment.
 */
export function Environment({ item, go, openGrants }: { item: string; go: (item: string) => void; openGrants?: () => void }) {
  const st = useStore();
  const [id, sub, x] = item.split("/");
  const m = st.machines.find((y) => y.machineId === id);
  if (!m) return <NotEnvironment />;
  if (sub === "providers" && x === "history") return <ProviderHistory m={m} />;
  if (sub === "providers" && x) return <Provider key={m.machineId + x} m={m} agent={x} />;
  if (sub === "providers") return <Providers m={m} open={(a) => go(`${id}/providers/${a}`)} />;
  if (sub === "network") return <Network m={m} />;
  if (sub === "projects") return <Projects m={m} openGrants={openGrants} />;
  if (sub === "her") return <EnvHer m={m} go={(s) => go(`${id}/${s}`)} />;
  if (sub === "screen") return <RemoteDesktop m={m} onOpenScreen={(mid) => window.hermesh?.openRemoteDesktop?.(mid)} />;
  if (sub === "storage") return <Storage m={m} />;
  return <EnvironmentPage m={m} go={(s) => go(`${id}/${s}`)} />;
}

/** The pill under the name: online and what runs, offline since when, or this Mac's service stopped. */
function StatePill({ m, updating }: { m: Machine; updating?: boolean }) {
  const { t } = useTranslation("settings");
  const st = useStore();
  const now = useNow(30_000);
  const daemon = useDaemon();
  const n = runningOn(st, m.machineId);
  const seen = dateOf(m.lastSeen);
  if (m.local && daemon?.manageable && daemon.state !== "running") {
    return (
      <span className="set-pill">
        <i />
        {t("env.stopped")} ·{" "}
        <button className="link" disabled={daemon.state !== "stopped" && daemon.state !== "unavailable"} onClick={() => void window.hermesh?.startDaemon()}>{t("env.start")}</button>
      </span>
    );
  }
  if (!m.online && !m.local) {
    if (updating) {
      return (
        <span className="set-pill">
          <i />
          {t("machines.updating")}
        </span>
      );
    }
    return (
      <span className="set-pill">
        <i />
        {t("env.offlineSince", { ago: seen ? agoText(seen, now) : "—" })}
      </span>
    );
  }
  if (m.status?.paused) {
    return (
      <span className="set-pill warn">
        <i />
        {t("env.paused")}
      </span>
    );
  }
  return (
    <span className="set-pill on">
      <i />
      {t("env.online")}
      {n > 0 && (
        <>
          {" · "}
          <button className="link" onClick={() => { window.hermesh?.showInMain({ machine: m.machineId }); setTimeout(() => window.close(), 0); }}>{t("env.running", { count: n })}</button>
        </>
      )}
    </span>
  );
}

const pendingRemoteUpdates = new Map<
  string,
  { fromVersion: string; phase: "waiting" | "updating"; startedAt: number; settledAt?: number; ignoredFailedReqId?: string }
>();

function EnvironmentPage({ m, go }: { m: Machine; go: (sub: string) => void }) {
  const { t } = useTranslation("settings");
  const st = useStore();
  const now = useNow(5_000);
  const [, bump] = useState(0);
  const live = m.online || m.local;
  const paused = m.status?.paused ?? false;
  const version = m.status?.version || m.version;
  const upd = m.status?.update;
  const serverPhase = m.online && (upd?.phase === "waiting" || upd?.phase === "updating") ? upd.phase : undefined;
  const tracked = pendingRemoteUpdates.get(m.machineId);
  const activeTracked = tracked && now.getTime() - tracked.startedAt < 180_000 ? tracked : undefined;
  const updPhase = serverPhase ?? activeTracked?.phase;
  const canRemoteUpdate = Boolean(!m.local && m.status?.abilities?.includes("machine_update") && upd?.supported);
  const availVer = upd?.availableVersion || "";
  const hasUpdate = Boolean(!m.local && version && availVer && newerVersion(availVer, version));

  useEffect(() => {
    const nowMs = Date.now();
    if (serverPhase) {
      const prev = pendingRemoteUpdates.get(m.machineId);
      pendingRemoteUpdates.set(m.machineId, {
        fromVersion: prev?.fromVersion || version,
        phase: serverPhase,
        startedAt: nowMs,
      });
      return;
    }
    const prev = pendingRemoteUpdates.get(m.machineId);
    if (!prev) return;
    if (m.online && upd?.phase === "failed" && upd.requestId !== prev.ignoredFailedReqId) {
      pendingRemoteUpdates.delete(m.machineId);
      if (upd.error) st.show(upd.error, undefined, true);
      bump((x) => x + 1);
      return;
    }
    const statusVer = m.status?.version || "";
    if (m.online && version && prev.fromVersion && newerVersion(version, prev.fromVersion)) {
      pendingRemoteUpdates.delete(m.machineId);
      st.show(t("machines.updatedToast", { name: m.machineName, version }));
      bump((x) => x + 1);
    } else if (!m.online || !statusVer) {
      if (prev.settledAt) pendingRemoteUpdates.set(m.machineId, { ...prev, settledAt: undefined });
    } else if (!upd?.phase) {
      const settledAt = prev.settledAt ?? nowMs;
      if (nowMs - settledAt > 8_000) {
        pendingRemoteUpdates.delete(m.machineId);
        bump((x) => x + 1);
      } else if (!prev.settledAt) {
        pendingRemoteUpdates.set(m.machineId, { ...prev, settledAt });
      }
    }
  }, [m.machineId, m.machineName, m.online, m.status?.version, serverPhase, upd?.phase, upd?.error, version, st, t]);

  const startRemoteUpdate = async (whenIdle: boolean) => {
    const initial: "waiting" | "updating" = whenIdle && Math.max(runningOn(st, m.machineId), m.status?.runningSessions ?? 0) > 0 ? "waiting" : "updating";
    const ignoredFailedReqId = upd?.phase === "failed" ? upd.requestId : undefined;
    pendingRemoteUpdates.set(m.machineId, { fromVersion: version, phase: initial, startedAt: Date.now(), ignoredFailedReqId });
    bump((x) => x + 1);
    try {
      await local.updateMachine({ machineId: m.machineId, whenIdle });
    } catch (e) {
      pendingRemoteUpdates.delete(m.machineId);
      bump((x) => x + 1);
      throw e;
    }
  };

  const promptUpdate = () => {
    const running = Math.max(runningOn(st, m.machineId), m.status?.runningSessions ?? 0);
    if (running > 0) {
      st.set({
        sheet: {
          kind: "confirm",
          title: t("machines.updateBusyTitle", { name: m.machineName, count: running }),
          message: t("machines.updateBusyMessage"),
          button: t("machines.updateWhenIdle"),
          safe: true,
          run: () => startRemoteUpdate(true),
          secondary: {
            button: t("machines.updateInterruptNow"),
            safe: false,
            run: () => startRemoteUpdate(false),
          },
        },
      });
      return;
    }
    st.set({
      sheet: {
        kind: "confirm",
        title: t("machines.updateConfirmTitle", { name: m.machineName }),
        message: availVer
          ? t("machines.updateConfirmMessage", { name: m.machineName, version: availVer })
          : t("machines.updateConfirmLatestMessage", { name: m.machineName }),
        button: t("machines.updateButton"),
        safe: true,
        run: () => startRemoteUpdate(false),
      },
    });
  };
  const agents = sortAgents(m.status?.agents);
  const enabledInstalled = agents.installed.filter((a) => !a.disabled);
  const ready = enabledInstalled.filter((a) => a.loggedIn).length;
  const unsigned = enabledInstalled.length - ready;
  const disabledCount = agents.installed.length - enabledInstalled.length;
  const projects = st.projects.filter((p) => p.machineId === m.machineId).length;
  const device = m.local ? undefined : st.devices.find((d) => d.machineId === m.machineId && !d.thisDevice);
  const storage = machineAnswers(m, "ListWorkspaces");
  const ws = useWorkspaces(m, true, live && storage !== false);
  useCheckAgents(m.local);

  const setPaused = (on: boolean) =>
    st.run(() => local.setMachinePaused({ machineId: m.machineId, paused: on }), t(on ? "machines.pausedToast" : "machines.resumedToast", { name: m.machineName }));
  const copyDiagnostics = () =>
    st.run(async () => {
      const { text } = await local.getDiagnostics({});
      await navigator.clipboard.writeText(text);
    }, t("machines.diagnosticsCopied"));
  const disable = () =>
    st.set({
      sheet: {
        kind: "confirm",
        title: t("env.disableTitle"),
        message: t("env.disableMessage"),
        button: t("env.disableButton"),
        run: () => local.setLocalMachine({ enabled: false, machineName: st.status?.localMachineName ?? "" }),
        done: t("env.disabled"),
      },
    });
  // A trusted device's own machine goes with the device (docs/settings-environments.md, D13).
  const remove = () =>
    st.set({
      sheet: {
        kind: "confirm",
        title: device ? t("removeDeviceTitle", { name: device.label }) : t("removeMachineTitle", { name: m.machineName }),
        message: device ? t("account.removeDeviceMessage") : t("env.removeMessage"),
        button: t("removeButton"),
        run: (eraseHer) => (device ? local.removeDevice({ keyId: device.keyId, eraseHer }) : local.removeMachine({ machineId: m.machineId, eraseHer })),
        done: t("removed", { name: device?.label ?? m.machineName }),
        herData: m.her?.enabled || herDataKept(m) ? { name: m.machineName, offline: !m.online } : undefined,
      },
    });
  const storageValue = !live
    ? "—"
    : storage === false
      ? t("env.needsUpdate")
      : ws.res
        ? formatSize(ws.res.workspaces.reduce((n, w) => n + Number(w.sizeBytes), 0) + Number(ws.res.data?.totalBytes ?? 0n))
        : "";
  const sc = screenState(m);
  const showScreenRow = sc.kind !== "none" || (m.local && window.hermesh?.platform === "darwin");
  const screenValue = !live
    ? "—"
    : sc.kind === "off"
      ? t("env.herOff")
      : sc.kind === "permission" || sc.kind === "watchOnly"
        ? <span className="warn">{t("screen.needsPermShort")}</span>
        : sc.kind === "locked"
          ? t("screen.lockedShort")
          : sc.kind === "ready" && sc.viewer
            ? sc.viewer
            : t("env.herOn");

  return (
    <div className="form set-env">
      <div className="set-hero">
        <EnvironmentBadge machine={m} size="xl" tiled showDot={false} />
        <b>{m.machineName}</b>
        <span className="sub">
          {[m.local ? t("thisMac") : device ? t("machines.trustedDevice") : "", platformTitle(m.status?.platform ?? ""), version ? `Hermesh ${version}` : ""].filter(Boolean).join(" · ")}
          {!m.local && updPhase && (
            <>
              {" · "}
              <span data-testid="machine-updating">{t(updPhase === "waiting" ? "machines.updateWaiting" : "machines.updating")}</span>
            </>
          )}
          {!m.local && !updPhase && m.online && canRemoteUpdate && hasUpdate && (
            <>
              {" · "}
              <button type="button" className="link" data-testid="machine-update" onClick={promptUpdate}>
                {t("machines.updateButton")}
              </button>
            </>
          )}
        </span>
        <StatePill m={m} updating={Boolean(updPhase)} />
      </div>
      <Problems m={m} />
      {paused && live && (
        <div className="set-banner" role="status">
          <Icon name="pause" />
          <div className="ft">
            <div>{t("env.pausedBanner")}</div>
            <div className="fdesc">{t("env.pausedDesc")}</div>
          </div>
          <button className="btn" onClick={() => setPaused(false)}>{t("env.resume")}</button>
        </div>
      )}
      <IdentityGroup m={m} />
      {m.local && <StayOnline />}
      <div className="fgroup" role="list" aria-label={m.machineName}>
        <EntryRow icon="code" tone="slate" title={t("env.providers")} off={!live} onClick={() => go("providers")}
          value={!live ? "—" : <>{t("env.available", { count: ready })}{unsigned > 0 && <span className="warn"> · {t("env.notSignedIn", { count: unsigned })}</span>}{disabledCount > 0 && <> · {t("env.disabledCount", { count: disabledCount })}</>}</>} />
        <EntryRow
          icon="web"
          tone="teal"
          title={t("env.network")}
          off={!live}
          value={!live ? "—" : machineAnswers(m, "TestNetworkProxy") === false ? t("env.needsUpdate") : networkEntrySummary(t, m)}
          onClick={() => go("network")}
        />
        <EntryRow
          icon="folder"
          tone="sage"
          title={t("env.projects")}
          off={!live}
          value={!live ? "—" : projects > 0 ? String(projects) : <span className="set-link-val">{t("projects.entryAdd")}</span>}
          onClick={() => go("projects")}
        />
        {!st.status?.machineOnly && <EntryRow icon="her" tone="plum" title={t("env.her")} value={m.her?.enabled ? t("env.herOn") : t("env.herOff")} onClick={() => go("her")} />}
        {showScreenRow && <EntryRow icon="display" tone="blue" title={t("env.screen")} off={!live} value={screenValue} onClick={() => go("screen")} />}
        <EntryRow icon="disk" tone="sand" title={t("env.storage")} off={!live} value={storageValue} onClick={() => go("storage")} />
      </div>
      <div className="set-acts set-env-acts">
        {m.local ? (
          !st.status?.machineOnly && <button className="btn" onClick={disable}>{t("env.disable")}</button>
        ) : (
          <button className="btn" onClick={remove}>{t("env.remove")}</button>
        )}
        <span className="push" />
        {m.local && <button className="btn" onClick={copyDiagnostics}>{t("env.copyDiagnostics")}</button>}
        <button className="btn" disabled={!live} onClick={() => setPaused(!paused)}>{t(paused ? "env.resumeTasks" : "env.pause")}</button>
      </div>
    </div>
  );
}

/** A size as this computer's file manager counts it: it is read here. */
export const formatSize = (bytes: number | bigint) => formatBytes(bytes, window.hermesh?.platform ?? "darwin");

/** One way into what an environment has: its tile, name, a value and ›. */
function EntryRow({ icon, tone, title, value, off, onClick }: { icon: string; tone: string; title: string; value: React.ReactNode; off?: boolean; onClick: () => void }) {
  return (
    <button className="frow go" role="listitem" aria-label={title} disabled={off} onClick={onClick}>
      <span className={`set-tile ${tone}`}><Icon name={icon} /></span>
      <div className="ft">
        <div className="fn">{title}</div>
      </div>
      <span className="fv-side">{value}</span>
      <Icon name="chevR" className="sm chev" />
    </button>
  );
}

/** The name, changed in place: saved on Enter or leaving the field, as hermeshd keeps it. */
function IdentityGroup({ m }: { m: Machine }) {
  const { t } = useTranslation("settings");
  const st = useStore();
  const [value, setValue] = useState(m.machineName);
  const canceling = useRef(false);
  useEffect(() => setValue(m.machineName), [m.machineName]);
  const { name, error } = validateMachineName(value);
  const hint = error === "slash" ? t("machines.nameNoSlash") : error === "tooLong" ? t("machines.nameTooLong") : "";
  const save = () => {
    if (canceling.current) {
      canceling.current = false;
      return;
    }
    if (!name || name === m.machineName) return setValue(m.machineName);
    void st.run(() => local.renameMachine({ machineId: m.machineId, machineName: name })).then((ok) => ok || setValue(m.machineName));
  };
  return (
    <div>
      <div className="fgroup">
        <div className="frow">
          <label className="ft" htmlFor="env-name">{t("env.name")}</label>
          <input
            id="env-name"
            className="field set-name"
            value={value}
            spellCheck={false}
            disabled={!m.online && !m.local}
            onChange={(e) => setValue(e.target.value)}
            onBlur={save}
            onKeyDown={(e) => {
              if (e.nativeEvent.isComposing) return;
              if (e.key === "Enter") (e.target as HTMLInputElement).blur();
              if (e.key === "Escape") {
                e.preventDefault();
                canceling.current = true;
                setValue(m.machineName);
                (e.target as HTMLInputElement).blur();
              }
            }}
          />
        </div>
        <MaxModeRow m={m} />
      </div>
      <p className={`set-foot ${error ? "warn" : ""}`}>{hint || t("env.nameNote")}</p>
    </div>
  );
}

/** The machine's own limit on what its sessions may do (SetMaxRuntimeMode, docs/thread-composer.md §5.4). */
const maxModes = [
  [RuntimeMode.UNSPECIFIED, "settings:machines.maxModeNone"],
  [RuntimeMode.SUPERVISED, "thread:mode.supervised"],
  [RuntimeMode.AUTO_EDITS, "thread:mode.autoEdits"],
  [RuntimeMode.AUTO, "thread:mode.auto"],
  [RuntimeMode.FULL_ACCESS, "thread:mode.fullAccess"],
] as const;

function MaxModeRow({ m }: { m: Machine }) {
  const st = useStore();
  const { t } = useTranslation("settings");
  const now = m.status?.maxRuntimeMode ?? RuntimeMode.UNSPECIFIED;
  const title = (mode: RuntimeMode): string => i18n.t(maxModes.find(([x]) => x === mode)?.[1] ?? "settings:machines.maxModeNone");
  const pick = async () => {
    const id = await window.hermesh?.popupMenu(maxModes.map(([mode, key]) => ({ id: String(mode), label: i18n.t(key), checked: mode === now })));
    if (id == null || Number(id) === now) return;
    const mode = Number(id) as RuntimeMode;
    void st.run(() => local.setMachineMaxRuntimeMode({ machineId: m.machineId, mode }), t("machines.maxModeSet", { name: m.machineName, mode: title(mode) }));
  };
  return (
    <SRow title={t("machines.maxMode")} desc={t("machines.maxModeDesc")}>
      <button className="btn sm" data-testid="machine-max-mode" disabled={!m.online && !m.local} onClick={pick}>
        {title(now)}
      </button>
    </SRow>
  );
}

/** This Mac while it is not an environment: becoming one, and staying online all the same. */
function NotEnvironment() {
  const { t } = useTranslation("settings");
  const st = useStore();
  return (
    <div className="form set-env">
      <div className="set-hero">
        <span className="set-tile blue xl"><Icon name="laptop" /></span>
        <b>{t("env.notEnv")}</b>
        <span className="sub set-hero-desc">{t("env.notEnvDesc")}</span>
        <button className="btn primary set-hero-btn" onClick={() => void addThisMac(st)}>{t("env.addThisButton")}</button>
      </div>
      <StayOnline />
    </div>
  );
}
