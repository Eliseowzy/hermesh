import { useState } from "react";
import { useTranslation } from "react-i18next";
import { SRow, Switch } from "../settings/common";
import { useStore, type Sheet } from "../store";

/** How many of the files are listed before the rest are asked for. */
const LISTED = 3;

/**
 * Archiving a session with something in its worktree to know about: changes not committed, which archiving saves, and
 * files that may not be temporary, which stay with the worktree unless the owner has them deleted too.
 */
export function ArchiveSheet({ sheet }: { sheet: Extract<Sheet, { kind: "archive" }> }) {
  const { t } = useTranslation("sheets");
  const st = useStore();
  const [all, setAll] = useState(false);
  const [remove, setRemove] = useState(false);
  const { files, uncommitted } = sheet;
  const listed = all ? files : files.slice(0, LISTED);
  return (
    <>
      <h3 id="sheet-title">{t("archive.title", { title: sheet.title })}</h3>
      {uncommitted > 0 && <p className="sub">{t("archive.uncommitted", { count: uncommitted })}</p>}
      {files.length > 0 && (
        <div className="fgroup" style={uncommitted > 0 ? undefined : { marginTop: 12 }}>
          <div className="arch-files">
            <div>{t("archive.files", { count: files.length })}</div>
            <ul>{listed.map((f) => <li key={f} title={f}>{f}</li>)}</ul>
            {listed.length < files.length && <button className="link" onClick={() => setAll(true)}>{t("archive.more", { count: files.length - listed.length })}</button>}
          </div>
          <SRow title={t("archive.delete")} desc={t("archive.deleteDesc")}>
            <Switch on={remove} label={t("archive.delete")} set={setRemove} />
          </SRow>
        </div>
      )}
      <div className="sheet-foot">
        <button className="btn" onClick={() => st.set({ sheet: null })}>{t("cancel")}</button>
        <button
          className={`btn primary${remove ? " destructive" : ""}`}
          onClick={() => {
            st.set({ sheet: null });
            sheet.run(remove);
          }}
        >
          {t(remove ? "archive.buttonDelete" : "archive.button")}
        </button>
      </div>
    </>
  );
}
