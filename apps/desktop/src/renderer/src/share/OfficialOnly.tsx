import { useTranslation } from "react-i18next";
import { useStore } from "../store";

/** The share and collaboration panels on a server of the owner's own, which has neither: what has them, and what that takes. */
export function OfficialOnly({ what }: { what: "share" | "publish" }) {
  const { t } = useTranslation("share");
  const st = useStore();
  return (
    <div className="share-panel" data-testid="official-only">
      <h3 id="sheet-title">{t(`official.${what}Title`)}</h3>
      <p className="sub">{t(`official.${what}Body`)}</p>
      <p className="sub">{t("official.separate")}</p>
      <div className="sheet-foot">
        <button className="btn" data-testid="official-learn" onClick={() => window.hermesh?.openExternal("https://hermesh.io/")}>{t("official.learn")}</button>
        <button className="btn primary" onClick={() => st.set({ sheet: null })}>{t("official.ok")}</button>
      </div>
    </div>
  );
}
