import { useEffect, useState } from "react";
import { useTranslation } from "react-i18next";
import type { LidSleep, LoginItem, Preferences } from "../../../shared/bridge";
import { SRow, Switch } from "./common";

/**
 * Opening at login (docs/settings-environments.md §5.4): Hermesh and its background service start
 * when the person logs in. The service always goes on running, with its tasks and Her, once the
 * window is closed or the app quit; the menus stop it. On a MacBook, also whether closing the lid
 * keeps it running. In General, as a login item is.
 */
export function StayOnline({ children }: { children?: React.ReactNode }) {
  const { t } = useTranslation("settings");
  const [prefs, setPrefs] = useState<Preferences>();
  const [login, setLogin] = useState<LoginItem>();
  const [lid, setLid] = useState<LidSleep>();
  useEffect(() => {
    const refresh = () => {
      window.hermesh?.loginItem().then(setLogin);
      window.hermesh?.lidSleep().then(setLid);
    };
    window.hermesh?.getPreferences().then(setPrefs);
    refresh();
    const offPrefs = window.hermesh?.onPreferences((p) => {
      setPrefs(p);
      refresh();
    });
    const offFocus = window.hermesh?.onWindowFocus((focused) => focused && refresh());
    return () => {
      offPrefs?.();
      offFocus?.();
    };
  }, []);
  const on = prefs?.launchAtLogin ?? false;
  const lidOn = prefs?.keepAwakeLidClosed ?? false;
  const waitingApproval = (on && Boolean(login?.needsApproval)) || (lidOn && Boolean(lid?.needsApproval));
  useEffect(() => {
    if (!waitingApproval) return;
    const timer = setInterval(() => {
      window.hermesh?.loginItem().then(setLogin);
      window.hermesh?.lidSleep().then(setLid);
    }, 1_000);
    return () => clearInterval(timer);
  }, [waitingApproval]);
  const set = async (v: boolean) => {
    const p = await window.hermesh?.setPreferences({ launchAtLogin: v });
    if (p) setPrefs(p);
    setLogin(await window.hermesh?.loginItem());
  };
  const setLidSwitch = async (v: boolean) => {
    const p = await window.hermesh?.setPreferences({ keepAwakeLidClosed: v });
    if (p) setPrefs(p);
    setLid(await window.hermesh?.lidSleep());
  };
  const approval = (
    <>
      {" "}
      <span className="warn">{t("general.loginItemsApproval")}</span>{" "}
      <button className="link" onClick={() => window.hermesh?.openLoginItems()}>{t("general.openSystemSettings")}</button>
    </>
  );
  return (
    <div className="fgroup">
      <SRow title={t("stayOnline.title")} desc={<>{t("stayOnline.desc")}{on && login?.needsApproval && approval}</>}>
        <Switch on={on} label={t("stayOnline.title")} disabled={!prefs} set={(v) => void set(v)} />
      </SRow>
      {lid?.supported && (
        <SRow title={t("stayOnline.lidTitle")} desc={<>{t("stayOnline.lidDesc")}{lidOn && lid.needsApproval && approval}</>}>
          <Switch on={lidOn} label={t("stayOnline.lidTitle")} disabled={!prefs} set={(v) => void setLidSwitch(v)} />
        </SRow>
      )}
      {children}
    </div>
  );
}
