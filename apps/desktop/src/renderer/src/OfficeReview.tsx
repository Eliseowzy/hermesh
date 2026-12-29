import type { OfficeEdit } from "./officeAgent";
import { useEffect, useState } from "react";
import { useTranslation } from "react-i18next";
import type { OfficeHistory, OfficeStatus, OfficeTarget } from "@hermesh/her-protocol";
import type { WorkbookSource } from "./workbookRpc";
import type { SyncState } from "./officeReplica";

type Props = {
  edits: OfficeEdit[];
  locate: (edit: OfficeEdit) => Promise<void>;
  rpc: WorkbookSource["rpc"];
  target: OfficeTarget;
  state: SyncState;
  refresh: (status: OfficeStatus) => void;
};

export function OfficeReview({ edits, locate, rpc, target, state, refresh }: Props) {
  const { t } = useTranslation("session");
  const [open, setOpen] = useState(false);
  const [history, setHistory] = useState<OfficeHistory>();
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const revision = state.status.revision;
  const hasSuggestions = edits.some(e => e.ids.length);
  useEffect(() => {
    if (!open && !hasSuggestions) return;
    let active = true;
    setError("");
    rpc.request("office/history", target).then(
      value => { if (active) setHistory(value); },
      e => { if (active) setError(String(e)); },
    );
    return () => { active = false; };
  }, [open, revision, rpc, target, hasSuggestions]);
  const blocked = busy || state.pending || state.writing || !!state.error || history?.revision !== revision;
  async function commit(action: "accept" | "reject" | "undo", ...ids: number[]) {
    if (blocked || !ids.length || !ids.every(Number.isSafeInteger)) return;
    setBusy(true);
    setError("");
    try {
      const status = action === "undo" ? await rpc.request("office/undo", { target, edit: ids[0] })
        : await rpc.request("office/review", { target, action, ids });
      setHistory(undefined);
      refresh(status);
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
  const requests = new Map<string, Set<number>>();
  for (const edit of edits) {
    for (const id of edit.ids) {
      if (!groups.has(String(id))) continue;
      const ids = requests.get(edit.request) ?? new Set<number>();
      ids.add(id);
      requests.set(edit.request, ids);
    }
  }
  return <>
    <div style={{ maxHeight: "15%", overflowY: "auto" }}>
      {[...requests].reverse().map(([request, ids]) => {
        const edit = edits.find(e => e.request === request && e.ids.some(id => ids.has(id)))!;
        return <div key={request} className="office-ai">
          <button onClick={() => void locate(edit)}>✦ v{edit.revision} · {t("officeAi.show")} ({ids.size})</button>
          <button disabled={blocked} onClick={() => void commit("accept", ...ids)}>{t("officeAi.accept")}</button>
          <button disabled={blocked} onClick={() => void commit("reject", ...ids)}>{t("officeAi.reject")}</button>
        </div>;
      })}
      {error && <div role="alert">{error}</div>}
    </div>
    <details onToggle={e => setOpen(e.currentTarget.open)} style={{ maxHeight: "35%", overflowY: "auto", paddingInline: 12 }}>
      <summary>{t("files.reviewHistory")}</summary>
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
    </details>
  </>;
}
