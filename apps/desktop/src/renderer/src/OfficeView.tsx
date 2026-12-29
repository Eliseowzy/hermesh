import { useContext } from "react";
import type { PptxPluginSnapshot } from "@betteroffice/pptx-react";
import { OfficeJump, useOfficeChat } from "./OfficeChat";
import { OfficeActions, type Question } from "./OfficeActions";
import { commentQuestion, type OfficeEdit } from "./officeAgent";
import { lazy, Suspense, useCallback, useEffect, useRef, useState } from "react";
import { useTranslation } from "react-i18next";
import { officeFormat } from "../../shared/office";
import type { WorkbookSource } from "./workbookRpc";
import { openReplica, type SyncState } from "./officeReplica";
import { OfficeReview } from "./OfficeReview";
import { legacyDraft } from "./officeDraft";
import { AgentDocument, type FileSync } from "./AgentDocument";
import { Word, Slides, type Exporter } from "./officeEditors";

const HostWorkbook = lazy(() => import("./HostWorkbook"));

// Keep the loaded editor mounted while the machine reconnects. Only transport
// loss may fall back to a device copy. Permission refusals stay visible.
export const offlineTransport: WorkbookSource["rpc"] = {
  request: () => Promise.reject(Object.assign(new Error("Host offline"), { kind: "disconnected" })),
};

type OfficeViewProps = { bytes: Uint8Array; name: string; scope: string; host?: WorkbookSource; sync?: FileSync };

export function OfficeView({ bytes, name, scope, host, sync }: OfficeViewProps) {
  const { t } = useTranslation("session");
  const [legacy, setLegacy] = useState<Uint8Array>();
  useEffect(() => {
    let live = true;
    setLegacy(undefined);
    void legacyDraft(scope, bytes).then(d => { if (live) setLegacy(d); }).catch(console.error);
    return () => { live = false; };
  }, [scope, bytes]);
  return <>
    {legacy && <button className="btn" onClick={() => void window.hermesh?.saveOfficeCopy(name, legacy)}>{t("files.exportLegacy")}</button>}
    {!host ? <AgentDocument key={scope} name={name} scope={scope} bytes={bytes} sync={sync} />
      : officeFormat(name) === "xlsx" ? <Suspense fallback="…"><HostWorkbook key={JSON.stringify([scope, host.session, host.path])} name={name} scope={scope} source={host} /></Suspense>
      : <SharedDocument key={JSON.stringify([scope, host.session, host.path])} source={host} scope={scope} name={name} />}
  </>;
}

type Room = Awaited<ReturnType<typeof openReplica>>;

function SharedDocument({ source, scope, name }: { source: WorkbookSource; scope: string; name: string }) {
  const { t } = useTranslation("session");
  const [room, setRoom] = useState<Room>();
  const [editor, setEditor] = useState<Exporter>();
  const onReady = useCallback((value: Exporter) => setEditor(value), []);
  async function exportCopy() {
    try {
      const bytes = await editor?.save();
      if (!bytes || !window.hermesh) throw new Error("Office export failed");
      await window.hermesh.saveOfficeCopy(name, new Uint8Array(bytes));
      setError("");
    } catch (e) {
      setError(String(e));
    }
  }
  const [state, setState] = useState<SyncState>();
  const [error, setError] = useState("");
  const { rpc, session, path } = source;
  const [retry, setRetry] = useState(0);
  const initial = useRef(rpc);
  initial.current = rpc;
  useEffect(() => { room?.setTransport(rpc); }, [room, rpc]);
  useEffect(() => {
    let active = true;
    setError("");
    let current: Room | undefined;
    openReplica({ rpc: initial.current, session, path }, scope, setState).then(value => {
      if (!active) return value.close();
      current = value;
      setRoom(value);
    }, e => active && setError(String(e)));
    return () => { active = false; current?.close(); };
  }, [session, path, scope, retry]);
  const slides = officeFormat(name) === "pptx";
  const Editor = slides ? Slides : Word;
  const chat = useOfficeChat(session);
  const jump = useContext(OfficeJump);
  const [slide, setSlide] = useState<PptxPluginSnapshot["selection"]>(null);
  const [word, setWord] = useState<{ paragraph?: string; text: string }>();
  const [questions, setQuestions] = useState<Question[]>([]);
  const revision = state?.status.revision ?? 0;
  const edits = chat?.edits.filter(e => e.epoch === room?.target.epoch && e.revision <= revision) ?? [];
  const edit = jump && jump.epoch === room?.target.epoch ? jump : edits.at(-1);
  useEffect(() => {
    if (!editor?.readSelectionInfo) return;
    let ticket = 0;
    const read = () => {
      const id = ++ticket;
      void editor.readSelectionInfo?.().then(info => {
        if (id === ticket) setWord(info ? { paragraph: info.paraId ?? undefined, text: info.selectedText } : undefined);
      }).catch(() => { if (id === ticket) setWord(undefined); });
    };
    read();
    const off = editor.onSelectionChange?.(read);
    return () => { ticket++; off?.(); };
  }, [editor]);
  const locate = useCallback(async (item: OfficeEdit) => {
    if (!editor || !room) return;
    try {
      if (item.epoch !== room.target.epoch || (item.slides.length && item.revision !== revision)) throw new Error(t("officeAi.stale"));
      if (item.ids.length && await editor.scrollToChange?.(item.ids[0])) return;
      if (item.paragraphs.length && await editor.scrollToParagraph?.(item.paragraphs[0])) return;
      if (item.slides.length && await editor.goToSlide?.(item.slides[0])) return;
      setError(t("officeAi.stale"));
    } catch (e) { setError(String(e)); }
  }, [editor, room, t, revision]);
  const jumped = useRef(false);
  useEffect(() => {
    if (jump && editor && state?.ready && !jumped.current) {
      jumped.current = true;
      void locate(jump);
    }
  }, [jump, editor, state?.ready, locate]);
  return <div className="office-view" onKeyDown={e => e.stopPropagation()}>
    <div className="sfv-bar">
      <button disabled={!state?.ready || state.pending || state.writing || !!state.error || !state.status.dirty || state.status.conflict} onClick={room?.save}>{t("files.saveOriginal")}</button>
      <button disabled={!editor || !state?.ready} onClick={() => void exportCopy()}>{t("files.exportCurrent")}</button>
      {state && !state.error && <span role="status">v{state.status.revision} · {t(state.writing ? "files.savingDraft" : state.pending ? "files.draftSaved" : state.status.dirty ? "files.hostDraft" : "files.hostSaved")}</span>}
      {state?.status.conflict && <span role="alert">{t("files.officeConflict")}</span>}
      {!room && error && <button onClick={() => setRetry(n => n + 1)}>{t("files.retry")}</button>}
      {(error || state?.error) && <span role="alert">{error || state?.error}</span>}
    </div>
    {room && state?.ready && editor && <OfficeActions session={session}
      selected={{ path, revision, ...word, ...(slide && { slide: slide.slide, target: slide.target }) }}
      blocked={state.pending || state.writing || !!state.error || state.status.conflict}
      question={questions[0]} answered={() => setQuestions(q => q.slice(1))}
      edit={edit} locate={edit && (() => void locate(edit))} />}
    {room && state?.ready && <OfficeReview edits={edits} locate={locate} rpc={rpc} target={room.target} state={state} refresh={room.refresh} />}
    <div className="office-canvas" style={{ flex: 1, minHeight: 0, overflow: "hidden" }} onKeyDownCapture={room?.flushInput} onInputCapture={room?.flushInput}>
      <Suspense fallback="…">
        {room && <Editor file={room.file} fileName={name} readOnly={false} downloadOnSave={false} onSaveRequest={room.save} onSaveAsRequest={async () => { await exportCopy(); return false as const; }} onReady={onReady} collaboration={room.collaboration}
          {...(slides ? { onSlide: setSlide } : { onCommentAdd: comment => {
            const text = commentQuestion(comment.content);
            if (!text) return;
            room.flushInput();
            setQuestions(q => [...q, { id: comment.id, text, paragraph: comment.anchorRange?.startBlockId?.toString() }]);
          } })} />}
      </Suspense>
    </div>
  </div>;
}
