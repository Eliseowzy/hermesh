import { useEffect, useState } from "react";
import { useTranslation } from "react-i18next";
import type { LidSleep, LoginItem, Preferences } from "../../../shared/bridge";
import { useStore } from "../store";
import { SRow, Switch } from "./common";

/**
 * Stay online (docs/settings-environments.md §5.4): this computer reachable while Hermesh's
 * window is closed or the app quit, and after a restart; on a MacBook, also whether closing
 * the lid keeps the background service running. Turning Stay Online off asks first.
 */
export function StayOnline() {
  const { t } = useTranslation("settings");
  const st = useStore();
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
  const on = prefs?.stayOnline ?? false;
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
  const apply = async (v: boolean) => {
    const p = await window.hermesh?.setPreferences({ stayOnline: v });
    if (p) setPrefs(p);
    setLogin(await window.hermesh?.loginItem());
  };
  const set = (v: boolean) =>
    v
      ? void apply(true)
      : st.set({
          sheet: { kind: "confirm", title: t("stayOnline.offTitle"), message: t("stayOnline.offMessage"), button: t("stayOnline.offButton"), safe: true, run: () => apply(false) },
        });
  const setLidSwitch = async (v: boolean) => {
    const p = await window.hermesh?.setPreferences({ keepAwakeLidClosed: v });
    if (p) setPrefs(p);
    setLid(await window.hermesh?.lidSleep());
  };
  return (
    <div>
      <div className="fgroup">
        <SRow title={t("stayOnline.title")}>
          <Switch on={on} label={t("stayOnline.title")} disabled={!prefs} set={set} />
        </SRow>
        {lid?.supported && (
          <SRow
            title={t("stayOnline.lidTitle")}
            desc={
              <>
                {t("stayOnline.lidDesc")}
                {lidOn && lid.needsApproval && (
                  <>
                    {" "}
                    <span className="warn">{t("general.loginItemsApproval")}</span>{" "}
                    <button className="link" onClick={() => window.hermesh?.openLoginItems()}>{t("general.openSystemSettings")}</button>
                  </>
                )}
              </>
            }
          >
            <Switch on={lidOn} label={t("stayOnline.lidTitle")} disabled={!prefs} set={(v) => void setLidSwitch(v)} />
          </SRow>
        )}
      </div>
      <p className="set-foot">
        {t(on ? "stayOnline.onDesc" : "stayOnline.offDesc")}
        {on && login?.needsApproval && (
          <>
            {" "}
            <span className="warn">{t("general.loginItemsApproval")}</span>{" "}
            <button className="link" onClick={() => window.hermesh?.openLoginItems()}>{t("general.openSystemSettings")}</button>
          </>
        )}
      </p>
    </div>
  );
}
