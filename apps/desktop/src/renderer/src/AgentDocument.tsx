import { Suspense, useCallback, useEffect, useRef, useState } from "react";
import { Code, ConnectError } from "@connectrpc/connect";
import { useTranslation } from "react-i18next";
import { officeFormat } from "../../shared/office";
import { openRecord } from "./officeDraft";
import { Word, Slides, Sheet, type Exporter } from "./officeEditors";

export type FileSync = (revision: string, data?: Uint8Array) => Promise<{ revision: string; data: Uint8Array }>;
type Pending = { base: string; bytes: Uint8Array };

// Command-line agents replace whole files. Keep only unacknowledged edits,
// and never apply them over a different revision (including after restart).
export function AgentDocument({ name, scope, bytes, sync }: { name: string; scope: string; bytes: Uint8Array; sync?: FileSync }) {
  const { t } = useTranslation("session");
  const [source, setSource] = useState<Uint8Array>();
  const [error, setError] = useState("");
  const [status, setStatus] = useState<"officeReadonly" | "savingDraft" | "draftSaved" | "hostDraft" | "hostSaved">("officeReadonly");
  const [editable, setEditable] = useState(false);
  const [conflict, setConflict] = useState(false);
  const editor = useRef<Exporter | null>(null);
  const save = useRef<() => Promise<boolean>>(async () => false);
  const discard = useRef<() => void>(() => {});
  const onReady = useCallback((api: Exporter) => { editor.current = api; }, []);
  const changed = useCallback(() => { void save.current(); }, []);
  const manual = useCallback(async () => await save.current() ? { fileName: name } : false as const, [name]);
  const exportCopy = useCallback(async () => {
    try {
      const data = await editor.current?.save();
      if (data) await window.hermesh?.saveOfficeCopy(name, new Uint8Array(data));
    } catch (e) { setError(String(e)); }
    return false as const;
  }, [name]);

  useEffect(() => {
    if (!sync) { setSource(bytes); return; }
    const request = sync;
    let closed = false;
    let timer: number;
    let generation = 0;
    let base = "";
    let pending: Pending | undefined;
    let queue = Promise.resolve();
    let blocked = false;
    const start = async () => {
      const record = await openRecord<Pending>(["office-working-v1", scope]);
      if (closed) return;
      pending = record.saved;
      if (pending) {
        base = pending.base;
        setSource(pending.bytes);
        setEditable(true);
        setStatus("draftSaved");
      }
      async function exchange() {
        const ticket = generation;
        try {
          const result = await request(base, pending?.bytes);
          if (pending) {
            base = result.revision;
            await record.write(null);
            pending = undefined;
          } else if (ticket === generation && result.data.length) {
            base = result.revision;
            editor.current = null;
            setSource(result.data);
          }
          if (closed || ticket !== generation) return;
          setEditable(!!base);
          setError("");
          setStatus("hostSaved");
        } catch (e) {
          if (closed) return;
          const code = ConnectError.from(e).code;
          if (code === Code.Aborted && pending) {
            blocked = true;
            setConflict(true);
          } else {
            if (!base) setSource(bytes);
            setStatus(pending ? "draftSaved" : base ? "hostDraft" : "officeReadonly");
            setError(String(e));
            blocked = code === Code.PermissionDenied || code === Code.Unimplemented;
            if (blocked) setEditable(false);
          }
        }
      }
      function poll() {
        if (closed || blocked) return;
        queue = queue.then(() => { if (!blocked && !closed) return exchange(); }).then(() => {
          if (!closed && !blocked) timer = window.setTimeout(poll, 1500);
        });
      }
      discard.current = () => {
        queue = queue.then(async () => {
          await record.write(null);
          pending = undefined;
          blocked = false;
          base = "";
          setConflict(false);
          setEditable(false);
          poll();
        }).catch(e => setError(String(e)));
      };
      save.current = async () => {
        const api = editor.current;
        if (!api || !base || blocked) return false;
        const ticket = ++generation;
        setStatus("savingDraft");
        queue = queue.then(async () => {
          if (ticket !== generation) return;
          const data = await api.save();
          if (!data) throw new Error("Office export failed");
          pending = { base, bytes: new Uint8Array(data) };
          await record.write(pending);
          if (!closed) setStatus("draftSaved");
          if (!blocked) await exchange();
        }).catch(e => {
          blocked = true;
          setError(String(e));
          setEditable(false);
          setStatus("officeReadonly");
        });
        await queue;
        return !pending && !blocked;
      };
      poll();
    };
    void start().catch(e => { if (!closed) setError(String(e)); });
    return () => { closed = true; window.clearTimeout(timer); };
  }, [scope, bytes, sync]);

  const Editor = officeFormat(name) === "xlsx" ? Sheet : officeFormat(name) === "pptx" ? Slides : Word;
  return <div className="office-view" onKeyDown={e => e.stopPropagation()}>
    <div className="sfv-bar">
      {source && <span role="status">{t(`files.${status}`)}</span>}
      {error && <span role="alert">{error}</span>}
      {conflict && <span role="alert">{t("files.officeConflict")}</span>}
      {source && <button onClick={() => void exportCopy()}>{t("files.exportCurrent")}</button>}
      {conflict && <button onClick={() => discard.current()}>{t("files.officeDiscard")}</button>}
    </div>
    <div style={{ flex: 1, minHeight: 0, overflow: "hidden" }}>
      <Suspense fallback="…">
        {source && <Editor file={source} fileName={name} readOnly={!editable || conflict} downloadOnSave={false}
          onReady={onReady} onDocumentChange={editable ? changed : undefined} onSaveRequest={manual} onSaveAsRequest={exportCopy} />}
      </Suspense>
    </div>
  </div>;
}
