import { useEffect, useState } from "react";
import { useTranslation } from "react-i18next";
import type { Device } from "@hermesh/proto/local";
import { local } from "../api";
import { useComputerName } from "../computer";
import { herDataKept } from "../her/environments";
import { Icon } from "../icons";
import { useStore } from "../store";

/**
 * Devices (#settings/devices): this Mac first, then the owner's other trusted devices (each can
 * approve), removing one, and adding another.
 */
export function Devices() {
  const { t } = useTranslation("settings");
  const st = useStore();
  const s = st.status;
  const silent = useElevatesSilently();
  const name = useComputerName();
  const signedIn = !!s?.initialized && !s.signedOut;
  const others = signedIn ? st.devices.filter((d) => !d.thisDevice) : [];
  const removeDevice = (d: Device) => {
    // Its own machine goes with it, and Her's data there can go too (docs/her-server.md §5.6).
    const m = st.machines.find((x) => x.machineId === d.machineId);
    st.set({
      sheet: {
        kind: "confirm",
        title: t("removeDeviceTitle", { name: d.label }),
        message: t("account.removeDeviceMessage"),
        button: t("removeButton"),
        run: (eraseHer) => local.removeDevice({ keyId: d.keyId, eraseHer }),
        done: t("removed", { name: d.label }),
        herData: m && (m.her?.enabled || herDataKept(m)) ? { name: m.machineName, offline: !m.online } : undefined,
      },
    });
  };
  // Whether it also runs tasks, as its machine does: by name when the device's own says something else.
  const what = (d: Device) => {
    const m = st.machines.find((x) => x.machineId === d.machineId);
    if (!m) return t("account.deviceApproves");
    return [m.machineName === d.label ? "" : m.machineName, t("account.deviceRuns"), t(m.online ? "env.online" : "env.offline")].filter(Boolean).join(" · ");
  };
  return (
    <div className="form">
      <div>
        <div className="fgroup" role="list" aria-label={t("pages.devices")}>
          <div className="frow" role="listitem">
            <span className="acct-tile"><Icon name="laptop" /></span>
            <div className="ft">
              <div className="fn">{name}</div>
              <div className="fdesc">{t("thisMac")}</div>
            </div>
          </div>
          {others.map((d) => (
            <div className="frow" role="listitem" key={d.keyId}>
              <span className="acct-tile"><Icon name={d.platform === "ios" ? "phone" : "laptop"} /></span>
              <div className="ft">
                <div className="fn">{d.label}</div>
                <div className="fdesc">{what(d)}</div>
              </div>
              <button className="btn sm" onClick={() => removeDevice(d)}>{t("account.removeDevice")}</button>
            </div>
          ))}
        </div>
        <p className="set-note">{t("account.devicesNote")}</p>
        {silent && (
          <p className="set-note">
            <span className="warn">{t("account.elevatesSilently")}</span>{" "}
            <button className="link" onClick={() => window.hermesh?.openElevationSettings()}>{t("account.elevationSettings")}</button>
          </p>
        )}
        <div className="set-acts">
          <button className="btn push" onClick={() => st.set({ sheet: { kind: "addDevice" } })}>{t("account.addDevice")}</button>
        </div>
      </div>
    </div>
  );
}

/** Whether programs become administrator here without asking, with the signer set up (Windows). */
function useElevatesSilently(): boolean {
  const [silent, setSilent] = useState(false);
  useEffect(() => {
    window.hermesh?.elevatesSilently().then(setSilent, () => {});
  }, []);
  return silent;
}
