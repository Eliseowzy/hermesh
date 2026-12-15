import { useContext } from "react";
import type { PptxPluginSnapshot } from "@betteroffice/pptx-react";
import { OfficeJump, useOfficeChat } from "./OfficeChat";
import { OfficeActions, type Question } from "./OfficeActions";
import { commentQuestion, type OfficeEdit } from "./officeAgent";
import { lazy, Suspense, useCallback, useEffect, useMemo, useRef, useState } from "react";
import { useTranslation } from "react-i18next";
import { officeFormat } from "../../shared/office";
import type { WorkbookSource } from "./workbookRpc";
import { openReplica, type SyncState } from "./officeReplica";
import { OfficeReview } from "./OfficeReview";
import { openDraft } from "./officeDraft";
import { Word, Slides, Sheet, type EditorProps, type Exporter } from "./officeEditors";

type Draft = Awaited<ReturnType<typeof openDraft>>;
const HostWorkbook = lazy(() => import("./HostWorkbook"));

// Keep the loaded editor mounted while the machine reconnects. Only transport
// loss may fall back to a device copy. Permission refusals stay visible.
export const offlineTransport: WorkbookSource["rpc"] = {
  request: () => Promise.reject(Object.assign(new Error("Host offline"), { kind: "disconnected" })),
};

export function WorkbookRecovery({ host, scope, error }: { host: WorkbookSource; scope: string; error: string }) {
  const [live, setLive] = useState(false);
  const { t } = useTranslation("session");
  if (live) return <Suspense fallback="…"><HostWorkbook scope={scope} source={host} back={() => setLive(false)} /></Suspense>;
  return <div className="fpv-msg">{error} <button onClick={() => setLive(true)}>{t("files.hostOpen")}</button></div>;
}

type OfficeViewProps = { bytes: Uint8Array; name: string; scope: string; host?: WorkbookSource };

export function OfficeView(props: OfficeViewProps) {
  const { name, scope, host } = props;
  const [live, setLive] = useState(!!useContext(OfficeJump));
  if (live && host && officeFormat(name) !== "xlsx") return <SharedDocument key={JSON.stringify([scope, host.session, host.path])} source={host} scope={scope} name={name} back={() => setLive(false)} />;
  if (live && host) return <Suspense fallback="…"><HostWorkbook key={JSON.stringify([scope, host.session, host.path])} scope={scope} source={host} back={() => setLive(false)} /></Suspense>;
  return <LocalFiles key={scope} {...props} openShared={() => setLive(true)} />;
}

type LocalProps = OfficeViewProps & { openShared: () => void };

function LocalFiles(props: LocalProps) {
  const [opened, setOpened] = useState<OfficeViewProps & { id: string }>();
  async function open(file: File) {
    const scope = JSON.stringify(["opened", window.hermesh?.pathForFile(file) || file.name]);
    setOpened({ id: crypto.randomUUID(), name: file.name, bytes: new Uint8Array(await file.arrayBuffer()), scope });
  }
  return <LocalDocument key={opened?.id} {...(opened ?? props)} openShared={props.openShared} open={open} />;
}

function LocalDocument({ bytes, name, scope, host, openShared, open }: LocalProps & { open: (file: File) => Promise<void> }) {
  const { t } = useTranslation("session");
  const [draft, setDraft] = useState<Draft>();
  const edit = !!window.hermesh && !!draft;
  const [error, setError] = useState("");
  const [status, setStatus] = useState<"pending" | "draft">();
  const [editor, setEditor] = useState<Exporter>();
  const format = officeFormat(name);
  const source = edit && draft?.bytes ? draft.bytes : bytes;
  const file = useMemo(() => source.slice(), [source]);
  const queue = useRef<Promise<unknown>>(Promise.resolve());
  const change = useRef(0);
  const [id] = useState(() => crypto.randomUUID());

  useEffect(() => () => {
    void queue.current.then(() => window.hermesh?.closeOfficeCopy(id));
  }, [id]);

  useEffect(() => {
    let live = true;
    openDraft(scope, bytes).then(
      d => live && setDraft(d),
      e => live && setError(String(e)),
    );
    return () => { live = false; };
  }, [scope, bytes]);

  const onReady = useCallback((api: Exporter) => setEditor(api), []);
  const save = useCallback((mode: "draft" | "save" | "as") => {
    if (!editor || !draft || !edit) return false;
    const version = ++change.current;
    if (mode === "draft") setStatus("pending");
    setError("");
    const result = queue.current.then(async () => {
      if (mode === "draft" && version !== change.current) return;
      const data = await editor.save();
      if (!data) throw new Error("Office export failed");
      const copy = new Uint8Array(data);
      const saved = mode !== "draft" && await window.hermesh?.saveOfficeCopy(name, copy, id, mode === "as");
      await draft.write(copy);
      if (version === change.current) setStatus(saved ? undefined : "draft");
      if (saved) return { fileName: saved };
    }).catch((e: unknown) => {
      setStatus(undefined);
      setError(String(e));
    });
    queue.current = result;
    return result;
  }, [draft, edit, editor, name, id]);
  const onDocumentChange = useCallback(() => { void save("draft"); }, [save]);
  const onSaveRequest = useCallback(() => save("save"), [save]);
  const onSaveAsRequest = useCallback(() => save("as"), [save]);
  const props: EditorProps = {
    file, fileName: name, readOnly: !edit, downloadOnSave: false, onOpen: open, onSaveRequest, onSaveAsRequest,
    onReady: edit ? onReady : undefined, onDocumentChange: edit ? onDocumentChange : undefined,
  };
  if (window.hermesh && !draft && !error) return <>…</>;
  return (
    <div className="office-view" onKeyDown={e => e.stopPropagation()}>
      <div className="sfv-bar">
        {edit && <span role="status">{status === "draft" ? t("files.draftSaved") : status === "pending" ? t("files.savingDraft") : t("files.officeCopyHint")}</span>}
        {host && <button type="button" onClick={openShared}>{t(format === "xlsx" ? "files.hostOpen" : "files.officeOpen")}</button>}
        {error && <span role="alert">{error}</span>}
      </div>
      <div style={{ flex: 1, minHeight: 0, overflow: "hidden" }}>
        <Suspense fallback="…">
          {format === "xlsx" ? <Sheet {...props} /> : format === "pptx" ? <Slides {...props} /> : <Word {...props} />}
        </Suspense>
      </div>
    </div>
  );
}

type Room = Awaited<ReturnType<typeof openReplica>>;

function SharedDocument({ source, scope, name, back }: { source: WorkbookSource; scope: string; name: string; back: () => void }) {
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
  const initial = useRef(rpc);
  useEffect(() => { room?.setTransport(rpc); }, [room, rpc]);
  useEffect(() => {
    let active = true;
    let current: Room | undefined;
    openReplica({ rpc: initial.current, session, path }, scope, setState).then(value => {
      if (!active) return value.close();
      current = value;
      setRoom(value);
    }, e => active && setError(String(e)));
    return () => { active = false; current?.close(); };
  }, [session, path, scope]);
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
      <button disabled={state?.writing} onClick={back}>{t("files.backToPreview")}</button>
      <button disabled={!state?.ready || state.pending || state.writing || !!state.error || !state.status.dirty || state.status.conflict} onClick={room?.save}>{t("files.saveOriginal")}</button>
      <button disabled={!editor || !state?.ready} onClick={() => void exportCopy()}>{t("files.exportCurrent")}</button>
      {state && !state.error && <span role="status">v{state.status.revision} · {t(state.writing ? "files.savingDraft" : state.pending ? "files.draftSaved" : state.status.dirty ? "files.hostDraft" : "files.hostSaved")}</span>}
      {state?.status.conflict && <span role="alert">{t("files.officeConflict")}</span>}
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
        {room && <Editor file={room.file} fileName={name} readOnly={false} downloadOnSave={false} onSaveRequest={room.save} onReady={onReady} collaboration={room.collaboration}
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
