import { useEffect, useState } from "react";
import { useTranslation } from "react-i18next";
import type { Machine } from "@hermesh/proto/local";
import { local } from "../api";
import { Icon } from "../icons";
import { macosScreenPermissions, screenState } from "../screenModel";
import { useStore } from "../store";
import { SRow, Switch } from "./common";
import "../her-computer/computer.css";

/**
 * Environment › Remote Desktop (#settings/env/<id>/screen): environment-level switch,
 * active controller notice, macOS Screen Recording & Accessibility permissions (queried
 * directly from hermeshd without Her), and opening a session on a remote environment.
 * This computer's is part of Remote Control (RemoteControl.tsx): there its switch waits for
 * remote control (off).
 */
export function RemoteDesktop({ m, onOpenScreen, off }: { m: Machine; onOpenScreen?: (machineId: string) => void; off?: boolean }) {
  const { t } = useTranslation("settings");
  const tc = useTranslation("computer").t;
  const st = useStore();
  const state = screenState(m);
  const live = m.online || m.local;
  const [pending, setPending] = useState<boolean | null>(null);
  const enabled = pending ?? state.kind !== "off";
  const viewer = m.status?.screen?.viewer ?? "";
  const isLocalMac = m.local && window.hermesh?.platform === "darwin";
  const canViewRemote = !m.local && Boolean(st.status?.initialized) && !st.status?.machineOnly;

  useEffect(() => {
    if (!isLocalMac) return;
    const refresh = () => {
      void local.promptScreenPermission({ kind: "refresh" }).catch(() => {});
    };
    refresh();
    window.addEventListener("focus", refresh);
    return () => window.removeEventListener("focus", refresh);
  }, [isLocalMac, m.machineId]);

  const toggle = async (next: boolean) => {
    setPending(next);
    await st.run(() => local.setScreenPolicy({ machineId: m.machineId, enabled: next }));
    setPending(null);
  };

  const stopViewer = () => {
    if (m.local) {
      void st.run(() => local.stopScreen({}));
    } else {
      void st.run(async () => {
        await local.setScreenPolicy({ machineId: m.machineId, enabled: false });
        await local.setScreenPolicy({ machineId: m.machineId, enabled: true });
      });
    }
  };

  const openPermission = async (kind: "screen" | "accessibility") => {
    await local.promptScreenPermission({ kind }).catch(() => {});
    window.hermesh?.openComputerPermission(kind);
  };

  const rows = isLocalMac ? macosScreenPermissions(m.status?.screen, window.hermesh?.macos ?? 0) : [];

  return (
    <>
      {viewer && (
        <div className="set-banner" role="status">
          <Icon name="display" />
          <div className="ft">
            <div>{t("screen.inControl", { viewer })}</div>
            <div className="fdesc">{t("screen.inControlDesc")}</div>
          </div>
          <button className="btn" onClick={stopViewer}>{t("screen.stop")}</button>
        </div>
      )}

      <div>
        <div className="fgroup">
          <SRow title={t("screen.allow")} desc={t("screen.allowDesc")}>
            <Switch
              on={enabled}
              label={t("screen.allow")}
              set={toggle}
              disabled={pending !== null || !live || off}
            />
          </SRow>
        </div>
      </div>

      {isLocalMac && (
        <section className="cu">
          <div className="fhead">{t("screen.permissions")}</div>
          <div className="fgroup">
            {rows.map((r) => (
              <div className="frow" key={r.kind}>
                <div className="cu-text">
                  <div>{tc(r.list)}</div>
                  <div className="fdesc">{t(r.kind === "screen" ? "screen.permScreenDesc" : "screen.permAccessDesc")}</div>
                </div>
                {r.granted ? (
                  <span className="cu-state">{tc("granted")}</span>
                ) : (
                  <button className="btn" onClick={() => void openPermission(r.kind)}>
                    {tc("open")}
                  </button>
                )}
              </div>
            ))}
          </div>
          <p className="cu-note">{rows.some((r) => !r.granted) ? tc("note") : t("screen.permNote")}</p>
        </section>
      )}

      {!m.local && state.kind === "permission" && (
        <p className="set-foot">{t("screen.remotePermissionNote", { name: m.machineName })}</p>
      )}
      {!m.local && state.kind === "locked" && (
        <p className="set-foot">{t("screen.remoteLockedNote", { name: m.machineName })}</p>
      )}

      {canViewRemote && onOpenScreen && (
        <div className="set-acts">
          <button
            className="btn primary"
            disabled={!m.online || !enabled || state.kind === "none"}
            onClick={() => onOpenScreen(m.machineId)}
          >
            <Icon name="display" />
            {t("screen.connect", { name: m.machineName })}
          </button>
        </div>
      )}
    </>
  );
}
