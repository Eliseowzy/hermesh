import { createContext, useContext } from "react";
import type { XlsxPluginGeometry } from "@betteroffice/xlsx-react";
import { OfficeActions } from "./OfficeActions";
import { OfficeJump, useOfficeChat } from "./OfficeChat";
import type { CellMark } from "./officeAgent";
import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { useTranslation } from "react-i18next";
import { Sheet } from "./officeEditors";
import { defineXlsxPlugin, type XlsxPluginContext, type XlsxPluginSnapshot } from "@betteroffice/xlsx-react";
import type { StructureKind, XlsxEdit } from "@hermesh/her-protocol";
import { openCellDraft, type CellDraft } from "./officeDraft";
import { openWorkbookCache, previewChange, type LocalWorkbook } from "./workbookBranch";
import { address, cellOperation, readWorkbook, type WorkbookSource, type WorkbookView } from "./workbookRpc";

function isDisconnected(error: unknown) {
  return !navigator.onLine || (typeof error === "object" && error !== null && "kind" in error && error.kind === "disconnected");
}

type Selection = XlsxPluginSnapshot["selection"];

const Marks = createContext<{ cells: CellMark[]; sheets: string[] }>({ cells: [], sheets: [] });
function Highlights({ geometry, context }: { geometry: XlsxPluginGeometry; context: XlsxPluginContext<null> }) {
  const { cells, sheets } = useContext(Marks);
  const selection = context.snapshot.selection;
  if (!selection) return null;
  return <>{cells.map(mark => {
    if (mark.sheet !== sheets[selection.sheetIndex]) return null;
    const rect = geometry.getCellRect({ sheetId: selection.sheetId, row: mark.row, col: mark.col });
    return rect && <span key={mark.cell} data-office-cell={mark.cell} style={{ pointerEvents: "none", position: "absolute",
      left: rect.x, top: rect.y, width: rect.width, height: rect.height, background: "var(--green-bg)", boxShadow: "inset 0 0 0 2px var(--ok)" }} />;
  })}</>;
}

const kinds: StructureKind[] = ["insert_rows", "insert_columns", "delete_rows", "delete_columns"];

export default function HostWorkbook({ source, scope, name }: { source: WorkbookSource; scope: string; name: string }) {
  const { t } = useTranslation("session");
  const [view, setView] = useState<WorkbookView>();
  const [busy, setBusy] = useState(true);
  const [error, setError] = useState("");
  const previous = useRef<WorkbookView | undefined>(undefined);
  const cache = useRef<Awaited<ReturnType<typeof openWorkbookCache>> | undefined>(undefined);
  const local = useRef<LocalWorkbook | undefined>(undefined);
  const [offline, setOffline] = useState(false);
  const [count, setCount] = useState(0);
  const [retired, setRetired] = useState(false);
  const [submitted, setSubmitted] = useState(false);
  const bytes = view?.bytes;
  const show = useCallback((value: LocalWorkbook, disconnected: boolean) => {
    previous.current = value.view;
    local.current = value;
    setView(value.view);
    setCount(value.branch?.edits.length ?? 0);
    setOffline(disconnected);
    setSubmitted(!!value.submitted);
  }, []);
  const [focus, setFocus] = useState<{ bytes: Uint8Array; selection: XlsxPluginSnapshot["selection"] }>();
  const selection = focus?.bytes === bytes ? focus?.selection : null;
  const [draft, setDraft] = useState<Awaited<ReturnType<typeof openCellDraft>>>();
  const [pending, setPending] = useState<CellDraft | null>(null);
  const input = pending?.text ?? "";
  const [writing, setWriting] = useState(false);
  const [draftError, setDraftError] = useState("");
  const queue = useRef(Promise.resolve());
  const [tabAction, setTabAction] = useState("");
  const [tabName, setTabName] = useState("");
  const [kind, setKind] = useState<StructureKind>("insert_rows");
  const request = useRef<AbortController | null>(null);
  const restore = useRef<Selection>(null);
  const chat = useOfficeChat(source.session);
  const jump = useContext(OfficeJump);
  const grid = useRef<XlsxPluginContext<null> | null>(null);
  const edit = chat?.edits.findLast(e => e.epoch === view?.version.epoch && e.revision === view?.version.base_revision);
  const [missing, setMissing] = useState(false);
  const locate = useCallback(async (mark: CellMark) => {
    const ctx = grid.current;
    if (!ctx) return;
    try {
      const result = await ctx.read.readCells({ ranges: [] });
      const sheetId = result.ok && result.sheets.find(s => s.name === mark.sheet)?.sheetId;
      if (ctx.lifetimeSignal.aborted) return;
      if (!sheetId) return setMissing(true);
      const at = { row: mark.row, col: mark.col };
      const nav = await ctx.navigation.selectCells({ sheetId, selection: { anchor: at, focus: at } }, { expectVersion: ctx.snapshot.version });
      setMissing(!nav.ok);
    } catch { setMissing(true); }
  }, []);
  const jumped = useRef(false);
  const plugins = useMemo(() => {
    const select = async (ctx: XlsxPluginContext<null>) => {
      const { snapshot, navigation } = ctx;
      if (!bytes || bytes !== previous.current?.bytes) return;
      grid.current = ctx;
      if (jump && !jumped.current && snapshot.layout) {
        jumped.current = true;
        const v = previous.current.version;
        if (jump.epoch === v.epoch && jump.revision === v.base_revision && jump.cells.length) void locate(jump.cells[0]);
        else setMissing(true);
      }
      const target = restore.current;
      if (target?.cells) {
        if (!snapshot.layout) return;
        restore.current = null;
        const result = await navigation.selectCells(
          { sheetId: target.sheetId, selection: target.cells },
          { expectVersion: snapshot.version },
        );
        if (result.ok || bytes !== previous.current?.bytes) return;
      }
      setFocus({ bytes, selection: snapshot.selection });
    };
    return [defineXlsxPlugin({ id: "hermesh.selection", createState: () => null, initialize: select, onEvent: select, overlay: Highlights })];
  }, [bytes, jump, locate]);

  const { rpc, session, path } = source;
  useEffect(() => {
    let active = true;
    openCellDraft(scope, session, path).then(record => {
      if (!active) return;
      setPending(record.saved ?? null);
      setDraft(record);
    }, e => active && setDraftError(String(e)));
    return () => { active = false; };
  }, [scope, session, path]);

  function stage(next: CellDraft | null) {
    if (!draft) return;
    setPending(next);
    setWriting(true);
    const write = queue.current.then(() => draft.write(next)).then(
      () => setDraftError(""),
      e => setDraftError(String(e)),
    );
    queue.current = write;
    void write.then(() => {
      if (queue.current === write) setWriting(false);
    });
  }
  const refresh = useCallback(async (commit?: () => Promise<{ revision: number }>, target?: Selection) => {
    request.current?.abort();
    const controller = new AbortController();
    request.current = controller;
    setBusy(true);
    setError("");
    setRetired(false);
    try {
      const record = cache.current ?? await openWorkbookCache(scope, { rpc, session, path });
      controller.signal.throwIfAborted();
      cache.current = record;
      const saved = local.current ?? record.saved;
      if (saved && (!navigator.onLine || saved.branch)) show(saved, true);
      if (!navigator.onLine && saved) return;
      const result = await commit?.();
      if (saved?.branch) {
        const state = await rpc.request("xlsx/open", { session_id: session, path });
        controller.signal.throwIfAborted();
        if (!state.can_edit || state.offline_base !== saved.branch.offline_base) {
          setRetired(state.can_edit);
          throw new Error(t("files.retiredBranch"));
        }
        // A lost acknowledgment must retry exactly the same batch.
        const sealed = { ...saved, submitted: true };
        if (!saved.submitted) await record.write(sealed);
        controller.signal.throwIfAborted();
        show(sealed, true);
        await rpc.request("xlsx/merge", {
          version: { session_id: session, path, epoch: state.epoch, base_revision: state.info.revision },
          branch: saved.branch,
        });
      }
      controller.signal.throwIfAborted();
      const next = await readWorkbook({ rpc, session, path }, controller.signal, saved?.branch ? undefined : previous.current);
      controller.signal.throwIfAborted();
      if (next.state.can_edit && next.state.info.dirty) {
        await rpc.request("xlsx/save", next.version);
        controller.signal.throwIfAborted();
        next.state.info.dirty = false;
      }
      if (next.state.offline_base && next.state.can_edit) {
        await record.write({ view: next });
      } else if (record.saved && !saved?.branch) {
        await record.write(null);
      }
      controller.signal.throwIfAborted();
      restore.current = target && result?.revision === next.version.base_revision &&
        previous.current?.version.epoch === next.version.epoch && previous.current.bytes !== next.bytes ? target : null;
      show({ view: next }, false);
    } catch (e) {
      if (controller.signal.aborted) return;
      const retained = local.current ?? cache.current?.saved;
      if (retained && isDisconnected(e)) show(retained, true);
      else setError(String(e));
    } finally {
      if (!controller.signal.aborted) setBusy(false);
    }
  }, [rpc, session, path, scope, show, t]);
  useEffect(() => {
    void refresh();
    return () => request.current?.abort();
  }, [refresh]);

  useEffect(() => {
    if (!view || busy) return;
    const active = request.current;
    const online = () => { if (offline && active === request.current) void refresh(); };
    const lost = () => { if (view.state.offline_base && active === request.current) setOffline(true); };
    window.addEventListener("online", online);
    window.addEventListener("offline", lost);
    let closed = false;
    async function follow(current: WorkbookView) {
      while (!closed && active === request.current) {
        const { changed } = await rpc.request("xlsx/watch", { version: current.version, dirty: current.state.info.dirty });
        if (changed) {
          if (!closed && active === request.current) await refresh();
          return;
        }
      }
    }
    if (!navigator.onLine) lost();
    else if (!offline && !error) void follow(view).catch(e => {
      if (!closed && active === request.current) {
        if (isDisconnected(e) && view.state.offline_base) lost();
        else setError(String(e));
      }
    });
    return () => {
      closed = true;
      window.removeEventListener("online", online);
      window.removeEventListener("offline", lost);
    };
  }, [view, rpc, refresh, busy, error, offline]);

  async function exportAndRejoin() {
    const current = local.current;
    const record = cache.current;
    if (!current?.branch || !record || !window.hermesh || busy) return;
    const controller = new AbortController();
    request.current?.abort();
    request.current = controller;
    setBusy(true);
    try {
      if (!await window.hermesh.saveOfficeCopy("offline.xlsx", current.view.bytes)) return;
      const next = await readWorkbook(source, controller.signal);
      controller.signal.throwIfAborted();
      if (!next.state.can_edit) throw new Error(t("files.retiredBranch"));
      // Replace the draft only after a successful export and a complete read.
      await record.write({ view: next });
      controller.signal.throwIfAborted();
      setError("");
      setRetired(false);
      show({ view: next }, false);
    } catch (e) {
      if (!controller.signal.aborted) setError(String(e));
    } finally {
      if (!controller.signal.aborted) setBusy(false);
    }
  }

  async function append(edit: XlsxEdit, target: Selection) {
    const current = local.current;
    if (!current || !selection || !cache.current) return;
    const controller = new AbortController();
    request.current?.abort();
    request.current = controller;
    setBusy(true);
    try {
      const next = await previewChange(current, selection.sheetIndex, edit, controller.signal);
      controller.signal.throwIfAborted();
      await cache.current.write(next);
      controller.signal.throwIfAborted();
      restore.current = target;
      show(next, true);
      if (edit.op === "input") stage(null);
      if (edit.op !== "input" && edit.op !== "structure") {
        setTabAction("");
        setTabName("");
        if (!offline) await refresh();
      }
    } catch (e) {
      if (!controller.signal.aborted) setError(String(e));
    } finally {
      if (!controller.signal.aborted) setBusy(false);
    }
  }

  const sheet = selection && view?.state.info.sheets?.[selection.sheetIndex];
  const tabs = view?.state.info.sheets ?? [];
  const needsName = tabAction === "add_sheet" || tabAction === "rename_sheet";
  const nameTaken = tabs.some((tab, i) => (tabAction !== "rename_sheet" || i !== selection?.sheetIndex)
    && tab.name.toLowerCase() === tabName.trim().toLowerCase());
  function changeTab() {
    if (!selection || !sheet || !editable) return;
    const index = selection.sheetIndex;
    const name = tabName.trim();
    switch (tabAction) {
      case "add_sheet": return append({ op: tabAction, at: index + 1, name }, null);
      case "rename_sheet": return append({ op: tabAction, sheet: sheet.name, name }, selection);
      case "delete_sheet": return append({ op: tabAction, sheet: sheet.name }, null);
      case "tabLeft":
      case "tabRight": return append({ op: "move_sheet", sheet: sheet.name, to: index + (tabAction === "tabLeft" ? -1 : 1) }, null);
    }
  }
  const at = selection?.cells?.focus;
  const cell = at && address(at.row, at.col);
  const version = view?.version;
  const anchor = selection?.cells?.anchor;
  const first = anchor && at && address(Math.min(anchor.row, at.row), Math.min(anchor.col, at.col));
  const last = anchor && at && address(Math.max(anchor.row, at.row), Math.max(anchor.col, at.col));
  const range = first === last ? first : first + ":" + last;
  const [excerpt, setExcerpt] = useState<{ key: string; text: string }>();
  const excerptKey = JSON.stringify([version, sheet?.name, range]);
  const size = anchor && at ? (Math.abs(anchor.row - at.row) + 1) * (Math.abs(anchor.col - at.col) + 1) : 0;
  const readExcerpt = !!chat && size > 0 && size <= 100;
  useEffect(() => {
    if (!readExcerpt || !version || !sheet || !range || offline) return;
    let active = true;
    const timer = setTimeout(() => {
      void rpc.request("xlsx/cells", { version, sheet: sheet.name, range }).then(data => {
        if (active) setExcerpt({ key: excerptKey, text: data.cells.map(c => c.cell + "=" + (c.formula ?? c.text)).join(" · ").slice(0, 4000) });
      }).catch(() => { /* The address remains usable when a range cannot be read. */ });
    }, 120);
    return () => { active = false; clearTimeout(timer); };
  }, [readExcerpt, version, sheet, range, offline, excerptKey, rpc]);
  const editable = !!draft && !submitted && !busy && !error && view?.state.can_edit && sheet && !sheet.protected && !sheet.chart && at && cell;
  const target = sheet && cell ? sheet.name + "!" + cell : "";
  const location = JSON.stringify([version?.epoch, version?.base_revision, count, target]);
  const moved = !!pending && pending.location !== location;
  const destination = { location, target: `v${version?.base_revision} · ${target}` };
  async function exportWorkbook() {
    if (!view || busy || writing) return false as const;
    try {
      await window.hermesh?.saveOfficeCopy(name, view.bytes);
    } catch (e) { setError(String(e)); }
    return false as const;
  }
  const canSave = !offline && !busy && !error && !input && view?.state.can_edit && view.state.info.dirty;
  async function saveWorkbook() {
    if (canSave && version) await refresh(() => rpc.request("xlsx/save", version));
    return false as const;
  }
  function structure() {
    if (!editable || !sheet || !at || !version) return;
    const change = { kind, sheet: sheet.name, at: (kind.endsWith("rows") ? at.row : at.col) + 1, count: 1 };
    const focus = {
      row: Math.min(1048575, at.row + Number(kind === "insert_rows")),
      col: Math.min(16383, at.col + Number(kind === "insert_columns")),
    };
    const next = selection && { ...selection, cells: { anchor: focus, focus } };
    if (offline) void append({ op: "structure", change }, next);
    else void refresh(() => source.rpc.request("xlsx/structure", { version, change }), next);
  }
  return (
    <div className="office-view" aria-busy={busy} onKeyDown={e => e.stopPropagation()}>
      <div className="sfv-bar">
        <button disabled={!view || busy || writing} onClick={() => void exportWorkbook()}>{t("files.exportCurrent")}</button>
        <button disabled={busy} onClick={() => void refresh()}>{t("files.hostRefresh")}</button>
        {view && <span>v{view.version.base_revision} · {offline ? t("files.offlineBranch", { count }) : view.state.info.dirty ? t("files.hostDraft") : t("files.hostSaved")}</span>}
        {busy && <span className="mini-spin" />}
        <button disabled={offline || busy || !!error || !!input || !view?.state.can_undo} onClick={() => version && void refresh(() => rpc.request("xlsx/undo", version))}>{t("files.hostUndo")}</button>
        <button disabled={offline || busy || !!error || !!input || !view?.state.can_redo} onClick={() => version && void refresh(() => rpc.request("xlsx/redo", version))}>{t("files.hostRedo")}</button>
        <button disabled={!canSave} onClick={() => void saveWorkbook()}>{t("files.saveOriginal")}</button>
      </div>
      {view && (
        <form className="sfv-bar" onSubmit={e => {
          e.preventDefault();
          if (!version || !sheet || !cell || !input || !editable || moved) return;
          const op = cellOperation(sheet.name, cell, input);
          if (offline) {
            const raw = op.op === "set_value" && typeof op.value === "string" ? "'" + op.value : input;
            void append({ op: "input", sheet: sheet.name, cell, input: raw }, selection);
            return;
          }
          const ops = [op];
          void refresh(async () => {
            const result = await source.rpc.request("xlsx/sync", { version, ops });
            stage(null);
            return result;
          }, selection);
        }}>
          <b>{target}</b>
          <input aria-label={t("files.cellInput")} placeholder={t("files.cellInput")} disabled={!editable && !input} readOnly={!editable || !!moved} value={input} onChange={e => stage(e.target.value ? { text: e.target.value, ...destination } : null)} />
          {input && !draftError && <span role="status">{t(writing ? "files.savingDraft" : "files.draftSaved")}</span>}
          {moved && <>
            <span>{pending.target} → {destination.target}</span>
            <button type="button" disabled={!editable} onClick={() => stage({ text: input, ...destination })}>{t("files.retargetInput")}</button>
            <button type="button" disabled={busy} onClick={() => stage(null)}>{t("files.cancelInput")}</button>
          </>}
          <button disabled={!editable || !input || moved}>{t("files.applyCell")}</button>
          <select disabled={!editable} aria-label={t("files.structureOp")} value={kind} onChange={e => setKind(e.target.value as StructureKind)}>
            {kinds.map(k => <option key={k} value={k}>{t(`files.${k}`)}</option>)}
          </select>
          <button type="button" disabled={!editable || !!input} onClick={structure}>{t("files.structureOp")}</button>
          {view.state.offline_base && !tabs.some(s => s.protected || s.chart) && (
            <select aria-label={t("files.sheetActions")} value={tabAction} disabled={!editable || !!input}
              onChange={e => { setTabAction(e.target.value); setTabName(""); }}>
              <option value="">{t("files.sheetActions")}</option>
              <option value="add_sheet">{t("files.add_sheet")}</option>
              <option value="rename_sheet">{t("files.rename_sheet")}</option>
              <option value="tabLeft" disabled={!selection?.sheetIndex}>{t("files.tabLeft")}</option>
              <option value="tabRight" disabled={selection?.sheetIndex === tabs.length - 1}>{t("files.tabRight")}</option>
              <option value="delete_sheet" disabled={tabs.filter(s => !s.hidden).length <= 1}>{t("files.delete_sheet")}</option>
            </select>
          )}
        </form>
      )}
      {tabAction && sheet && <form className="sfv-bar" onSubmit={e => { e.preventDefault(); void changeTab(); }}>
        <b>{sheet.name}</b>
        {needsName && <input required maxLength={31} aria-label={t("files.sheetName")} placeholder={t("files.sheetName")} value={tabName} onChange={e => setTabName(e.target.value)} />}
        <button disabled={!editable || !!input || (needsName && (!tabName.trim() || nameTaken))}>{t(tabAction === "delete_sheet" ? "files.confirmDelete" : "files.applyTab")}</button>
        <button type="button" onClick={() => setTabAction("")}>{t("files.cancelInput")}</button>
      </form>}
      {error && <div role="alert">{error}</div>}
      {offline && count > 0 && view && <button type="button" onClick={() => void window.hermesh?.saveOfficeCopy("offline.xlsx", view.bytes).catch(e => setError(String(e)))}>{t("files.exportBranch")}</button>}
      {retired && <button type="button" disabled={busy || !!input} onClick={() => void exportAndRejoin()}>{t("files.exportRejoin")}</button>}
      {!!view?.state.conflicts?.length && <details>
        <summary>{t("files.mergeConflicts", { count: view.state.conflicts.length })}</summary>
        {view.state.conflicts.map(item => <div key={item.evidence_json}>
          <details>
            <summary><b>{item.sheet}{item.cell && "!" + item.cell}</b> <code>{item.input}</code></summary>
            <code style={{ overflowWrap: "anywhere" }}>{item.evidence_json}</code>
          </details>
          {item.cell && <button disabled={!editable || !!input} onClick={() => stage({ text: item.input, ...destination })}>{t("files.retargetInput")}</button>}
        </div>)}
      </details>}
      {draftError && <div role="alert">{draftError}</div>}
      {version && <OfficeActions session={session} blocked={busy || offline || !!error || !!count}
        selected={{ path, revision: version.base_revision, sheet: sheet?.name, range, text: excerpt?.key === excerptKey ? excerpt.text : undefined }}
        edit={edit} locate={edit?.cells.length ? () => void locate(edit.cells[0]) : undefined} />}
      {missing && <div role="alert">{t("officeAi.stale")}</div>}
      {!!edit?.cells.length && <div className="office-ai">
        {t("officeAi.changed")} ({edit.cells.length})
        {edit.cells.slice(0, 8).map(mark => <button key={mark.sheet + "!" + mark.cell} onClick={() => void locate(mark)}>{mark.sheet}!{mark.cell}</button>)}
      </div>}
      {view && <div style={{ flex: 1, minHeight: 0 }}><Marks.Provider value={{ cells: edit?.cells ?? [], sheets: tabs.map(tab => tab.name) }}><Sheet key={view.version.epoch + ":" + view.version.base_revision + ":" + count} file={view.bytes} fileName={name} readOnly downloadOnSave={false} onSaveRequest={saveWorkbook} onSaveAsRequest={exportWorkbook} plugins={plugins} /></Marks.Provider></div>}
    </div>
  );
}
