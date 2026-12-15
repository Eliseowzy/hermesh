import { useState } from "react";
import { useTranslation } from "react-i18next";
import { local } from "../api";
import { useStore } from "../store";
import { NoLocalMachine } from "./Environment";
import { MaxModeRow } from "./MaxMode";
import { RemoteDesktop } from "./RemoteDesktop";
import { SRow, Switch } from "./common";

/**
 * Remote Control (#settings/remote): whether the owner's other devices and agents may use this
 * computer (SetLocalMachine), as Claude Code's Remote Control and Codex's "Control this Mac" are.
 * Off, this computer still works for itself. Then Remote Desktop (only while others may connect),
 * and the most any session here may do, whoever starts it.
 */
export function RemoteControl() {
  const { t } = useTranslation("settings");
  const st = useStore();
  const m = st.machines.find((x) => x.local);
  const s = st.status;
  const only = s?.machineOnly === true;
  const account = Boolean(s?.initialized) && !s?.signedOut;
  const on = only || Boolean(s?.remoteControl);
  const [pending, setPending] = useState<boolean | null>(null);
  if (!m) return <NoLocalMachine />;
  const shown = account && (pending ?? on);
  const toggle = async (next: boolean) => {
    setPending(next);
    await st.run(() => local.setLocalMachine({ enabled: next, machineName: s?.localMachineName ?? "" }));
    setPending(null);
  };
  const foot = only || shown ? "" : t(account ? "remote.offNote" : "remote.signIn");
  return (
    <div className="form">
      <div>
        <h2 className="fhead set-this-head">
          <span>{m.machineName}</span>
          <small>{t("thisMac")}</small>
          {shown && <span className={`set-pill ${m.online ? "on" : ""}`}><i />{t(m.online ? "env.online" : "env.offline")}</span>}
        </h2>
        {!only && (
          <div className="fgroup">
            <SRow title={t("remote.allow")} desc={t("remote.allowDesc")}>
              <Switch on={shown} label={t("remote.allow")} disabled={!account || pending !== null} set={(v) => void toggle(v)} />
            </SRow>
          </div>
        )}
        {foot && <p className="set-foot">{foot}</p>}
      </div>
      <RemoteDesktop m={m} off={!shown && !only} />
      <div className="fgroup">
        <MaxModeRow m={m} />
      </div>
    </div>
  );
}
