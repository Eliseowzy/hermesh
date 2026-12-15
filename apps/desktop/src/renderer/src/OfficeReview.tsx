import { useEffect, useState } from "react";
import { useTranslation } from "react-i18next";
import type { OfficeHistory, OfficeTarget } from "@hermesh/her-protocol";
import type { WorkbookSource } from "./workbookRpc";
import type { SyncState } from "./officeReplica";

type Props = {
  rpc: WorkbookSource["rpc"];
  target: OfficeTarget;
  state: SyncState;
  refresh: () => void;
};

export function OfficeReview({ rpc, target, state, refresh }: Props) {
  const { t } = useTranslation("session");
  const [open, setOpen] = useState(false);
  const [history, setHistory] = useState<OfficeHistory>();
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const revision = state.status.revision;
  useEffect(() => {
    if (!open) return;
    let active = true;
    setError("");
    rpc.request("office/history", target).then(
      value => { if (active) setHistory(value); },
      e => { if (active) setError(String(e)); },
    );
    return () => { active = false; };
  }, [open, revision, rpc, target]);
  const blocked = busy || state.pending || state.writing || !!state.error || history?.revision !== revision;
  async function commit(action: "accept" | "reject" | "undo", id: number) {
    if (blocked || !Number.isSafeInteger(id)) return;
    setBusy(true);
    setError("");
    try {
      if (action === "undo") await rpc.request("office/undo", { target, edit: id });
      else await rpc.request("office/review", { target, action, ids: [id] });
      setHistory(undefined);
      refresh();
    } catch (e) {
      setError(String(e));
    } finally {
      setBusy(false);
    }
  }

  // Word replacements share one id across the removed and inserted runs.
  const groups = new Map<string, OfficeHistory["changes"]>();
  for (const change of history?.changes ?? []) {
    const group = groups.get(change.id) ?? [];
    group.push(change);
    groups.set(change.id, group);
  }
  const last = history?.edits.at(-1);
  return <details onToggle={e => setOpen(e.currentTarget.open)} style={{ maxHeight: "35%", overflowY: "auto", paddingInline: 12 }}>
    <summary>{t("files.reviewHistory")}</summary>
    {error && <div role="alert">{error}</div>}
    {history && !groups.size && !history.edits.length && !history.activity?.length && <div>{t("files.noChanges")}</div>}
    {history && last !== undefined && <div>
      {history.edits.map(v => <code key={v}>v{v} </code>)}
      <button disabled={blocked} onClick={() => void commit("undo", last)}>{t("files.rollbackEdit")} v{last}</button>
    </div>}
    {history?.activity?.map(item => <div key={item.revision} style={{ overflowWrap: "anywhere" }}>
      <strong>v{item.revision} · {item.author || t(item.action === "peer" ? "files.peerEdit" : item.action === "accept" ? "files.acceptChange" : item.action === "reject" ? "files.rejectChange" : "files.hostUndo")}</strong>
      {" "}{item.note}
      {item.targets.map((id, index) => <code key={index}> {target.path} · {id} · v{item.revision}</code>)}
    </div>)}
    {[...groups].map(([id, changes]) => <div key={id}>
      {changes.map((change, i) => <div key={i}>
        <strong>{change.author}</strong> · {change.date} · {change.paragraph} · {t(change.kind === "insertion" ? "files.insertion" : change.kind === "deletion" ? "files.deletion" : change.kind === "format" ? "files.format" : "files.reviewStructure")}
        <div>{change.kind === "deletion" ? <del>{change.text}</del> : change.kind === "insertion" ? <ins>{change.text}</ins> : change.text}</div>
      </div>)}
      <button disabled={blocked || !Number.isSafeInteger(Number(id))} onClick={() => void commit("accept", Number(id))}>{t("files.acceptChange")}</button>
      <button disabled={blocked || !Number.isSafeInteger(Number(id))} onClick={() => void commit("reject", Number(id))}>{t("files.rejectChange")}</button>
    </div>)}
  </details>;
}
