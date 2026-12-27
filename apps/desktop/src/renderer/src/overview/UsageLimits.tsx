import { useState } from "react";
import { useTranslation } from "react-i18next";
import { Icon } from "../icons";
import { useNow, useStore } from "../store";
import { Limits } from "./Limits";
import { Usage, usageStart } from "./Usage";
import "./overview.css";

const views = ["limits", "usage"] as const;

/** "Usage and Limits", from the account menu: what is left of each agent's account, and what was used. */
export function UsageLimitsSheet() {
  const { t } = useTranslation("overview");
  const { t: tc } = useTranslation("common");
  const { t: ts } = useTranslation("sheets");
  const st = useStore();
  const now = useNow(30_000);
  const [view, setView] = useState<(typeof views)[number]>("limits");
  const [usage, setUsage] = useState(usageStart);
  return (
    <>
      <div className="ul-h">
        <h3 id="sheet-title">{tc("accountMenu.usage")}</h3>
        <div className="seg" role="tablist" aria-label={t("views.label")}>
          {views.map((v) => (
            <button key={v} role="tab" aria-selected={view === v} className={view === v ? "on" : ""} onClick={() => setView(v)}>
              {t(`views.${v}`)}
            </button>
          ))}
        </div>
        <button type="button" className="tb" aria-label={ts("close")} title={ts("close")} onClick={() => st.set({ sheet: null })}>
          <Icon name="x" />
        </button>
      </div>
      <div className="ul-b" key={view}>
        {view === "limits" ? <Limits now={now} /> : <Usage now={now} state={usage} onChange={setUsage} />}
      </div>
    </>
  );
}
