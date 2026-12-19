import { useEffect, useState } from "react";
import { useTranslation } from "react-i18next";
import { SRow, Switch } from "./common";

export function usePilot() {
  const [enabled, set] = useState(false);
  useEffect(() => {
    const api = window.hermesh;
    if (!api?.pilot) return;
    let alive = true;
    void api.pilot("status").then(on => { if (alive) set(on); });
    const off = api.onPilotEnabled?.(set);
    return () => { alive = false; off?.(); };
  }, []);
  return [enabled, set] as const;
}

export function Explore() {
  const { t } = useTranslation("settings");
  const [on, set] = usePilot();
  const [failed, failure] = useState(false);
  async function change(op: "settings" | "enable" | "disable") {
    const ok = await window.hermesh?.pilot?.(op).catch(() => false);
    failure(!ok);
    if (ok && op !== "settings") set(op === "enable");
  }
  return <div className="form">
    <div className="fgroup">
      <SRow title={t("pilot.name")} desc={t("pilot.description")}>
        <Switch on={on} label={t("pilot.name")} set={value => void change(value ? "enable" : "disable")} />
      </SRow>
      <SRow title={t("pilot.provider")} desc={t("pilot.privacy")}>
        <button className="btn sm" onClick={() => void change("settings")}>{t("pilot.configure")}</button>
      </SRow>
    </div>
    {failed && <p role="alert" className="set-foot">{t("pilot.unavailable")}</p>}
  </div>;
}
