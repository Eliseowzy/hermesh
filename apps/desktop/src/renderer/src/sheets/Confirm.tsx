import { useState } from "react";
import { useTranslation } from "react-i18next";
import { useStore, type Sheet } from "../store";
import { EraseHerData } from "./HerOff";

/**
 * An action asked for by another screen, destructive unless safe: its title, what happens, and the button that does it;
 * removing a machine with Her's data, the choice to erase it too, or why it stays (docs/her-server.md §5.6).
 */
export function ConfirmSheet({ sheet }: { sheet: Extract<Sheet, { kind: "confirm" }> }) {
  const { t } = useTranslation("sheets");
  const st = useStore();
  const [busy, setBusy] = useState(false);
  const [erase, setErase] = useState(false);
  const her = sheet.herData;
  const go = async () => {
    setBusy(true);
    if (await st.run(() => sheet.run(erase), sheet.done)) st.set({ sheet: null });
    setBusy(false);
  };
  const goSecondary = async () => {
    if (!sheet.secondary) return;
    setBusy(true);
    if (await st.run(() => sheet.secondary!.run(), sheet.secondary.done)) st.set({ sheet: null });
    setBusy(false);
  };
  return (
    <>
      <h3 id="sheet-title">{sheet.title}</h3>
      <p className="sub">{sheet.message}</p>
      {her && (her.offline ? <p className="sub">{t("herOff.offline", { name: her.name })}</p> : <EraseHerData name={her.name} on={erase} set={setErase} disabled={busy} />)}
      <div className="sheet-foot">
        <button className="btn" disabled={busy} onClick={() => st.set({ sheet: null })}>{t("cancel")}</button>
        {sheet.secondary && (
          <button className={`btn ${sheet.secondary.safe ? "" : "destructive"}`} disabled={busy} onClick={goSecondary}>
            {sheet.secondary.button}
          </button>
        )}
        <button className={`btn primary ${sheet.safe ? "" : "destructive"}`} disabled={busy} onClick={go}>{sheet.button}</button>
      </div>
    </>
  );
}
