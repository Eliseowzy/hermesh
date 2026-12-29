import { createContext, useContext, useEffect, useMemo, useRef, useState, useSyncExternalStore, type ReactNode } from "react";
import { useTranslation } from "react-i18next";
import type { RpcClient } from "@hermesh/her-client";
import type { OfficeEdit } from "./officeAgent";
import type { Anchor } from "@hermesh/her-protocol";
import { Icon } from "./icons";
import { errorText, useStore } from "./store";
import { openAttachment, openInPanel, panelOf } from "./session/files/panel";
import { pdfKey, pdfName, type PdfJump, type PdfPage, type PdfPart, type PdfSource } from "./pdfContext";
import { Dialog } from "./session/markdown/Dialog";

type Host = { rpc: RpcClient | null; session: string; show: () => void; visible: boolean };
type RecordOfPdf = { source: PdfSource; blocks: Map<string, Anchor> };
const drafts = new Map<string, PdfPart[]>();
const empty: PdfPart[] = [];
const listeners = new Set<() => void>();
function subscribe(listener: () => void) {
  listeners.add(listener);
  return () => { listeners.delete(listener); };
}

export function usePdfWorkspace(scope: string, machine: string, host?: Host) {
  const state = useMemo(() => ({
    scope, known: new Map<string, RecordOfPdf>(), pages: new Map<string, number>(),
    current: null as PdfPage | null,
  }), [scope]);
  const [tabs, setTabs] = useState<PdfSource[]>([]);
  const [front, setFront] = useState("");
  const [officeJump, setOfficeJump] = useState<OfficeEdit>();
  const [jump, setJump] = useState<PdfJump>();
  const parts = useSyncExternalStore(subscribe, () => drafts.get(scope) ?? empty);
  const update = (next: PdfPart[]) => {
    if (next.length) drafts.set(scope, next);
    else drafts.delete(scope);
    listeners.forEach(l => l());
  };
  const add = (part: PdfPart) => update([...(drafts.get(scope) ?? []), part]);
  const remember = (source: PdfSource) => {
    setTabs(old => old.some(t => pdfKey(t) === pdfKey(source)) ? old : [...old, source]);
  };
  useEffect(() => {
    if (!host?.session) return;
    return host.rpc?.on("session/event", ({ session_id, event }) => {
      if (session_id === host.session && event.type === "doc_opened" && event.info.format === "pdf") {
        remember({ path: event.info.path });
      }
    });
  }, [host?.session, host?.rpc]);

  const open = (s: PdfSource, anchors: Anchor[] = [], edit?: OfficeEdit) => {
    setOfficeJump(edit);
    const source: PdfSource = { path: s.path, run: s.run, snapshot: s.snapshot, blob: s.blob, sha256: s.sha256 };
    setJump(anchors.length ? { source, anchors } : undefined);
    if (host) {
      remember(source);
      setFront(pdfKey(source));
      host.show();
    } else {
      const file = { session: scope, path: source.path, run: source.run ?? "", blob: source.blob && { machine, sha: source.blob.sha } };
      if (file.blob) openAttachment(file, 0n);
      else openInPanel(file);
    }
  };
  const locate = async (id: string, target: string): Promise<PdfJump | null> => {
    const known = state.known.get(id);
    const cached = known?.blocks.get(target);
    if (known && cached) return { source: known.source, anchors: [cached] };
    if (host?.rpc && host.session) {
      const r = await host.rpc.request("pdf/read", { session_id: host.session, doc_id: id, target, sha256: known?.source.sha256 });
      if (r.anchor) return { source: known?.source ?? { path: r.path, sha256: r.sha256 }, anchors: [r.anchor] };
    }
    return null;
  };
  const viewing = () => {
    const current = state.current;
    if (!current || !(host ? host.visible : panelOf(scope).open)) return;
    return current;
  };
  return { machine, host, state, parts, update, add, open, locate, viewing, officeJump, jump, setJump, tabs, setTabs, front, setFront };
}

export const PdfContext = createContext<ReturnType<typeof usePdfWorkspace> | null>(null);
export const usePdf = () => useContext(PdfContext);

type Card = PdfPart & { url?: string };
function image(part: Card) {
  return part.url ?? (part.png ? "data:image/png;base64," + part.png : undefined);
}
export function PdfCards({ parts, remove }: { parts: Card[]; remove?: (index: number) => void }) {
  const { t } = useTranslation("her");
  const chat = usePdf();
  const [detail, setDetail] = useState<Card>();
  const known = chat?.state.known;
  useEffect(() => {
    if (!known) return;
    for (const { quote } of parts) {
      const { doc_id, page, path, snapshot, blob, run, sha256, block, anchors } = quote;
      if (!known.has(doc_id)) known.set(doc_id, { source: { path, snapshot, blob, run, sha256 }, blocks: new Map() });
      const doc = known.get(doc_id)!;
      if (doc.source.sha256 !== sha256) continue;
      doc.blocks.set("p" + page, { kind: "page", page });
      if (!chat?.host && block && anchors[0] && !doc.blocks.has(block)) doc.blocks.set(block, anchors[0]);
    }
  }, [known, parts, chat?.host]);
  if (!parts.length) return null;
  const label = ({ quote: q }: PdfPart) => pdfName(q.path) + " · " + t("pdf.at", { page: q.to_page ? q.page + "–" + q.to_page : q.page });
  return <div className="pdf-cards">
    {parts.map((part, index) => <div className="pdf-card" key={index}>
      <button type="button" onClick={() => setDetail(part)} title={label(part)}>
        {image(part) && <img src={image(part)} alt="" />}
        <span><b>{label(part)}</b>{part.quote.comment || part.quote.text || t("pdf.region")}</span>
      </button>
      {remove && <button type="button" aria-label={t("pdf.remove")} onClick={() => remove(index)}><Icon name="x" /></button>}
    </div>)}
    {detail && <Dialog label={label(detail)} width="min(480px,90vw)" onClose={() => setDetail(undefined)}>
      <div className="pdf-detail">
        <b>{label(detail)}</b>
        {image(detail) && <img src={image(detail)} alt={t("pdf.region")} />}
        <div className="sel-text">{detail.quote.text}</div>
        {detail.quote.comment && <strong>{detail.quote.comment}</strong>}
        <button type="button" className="link" onClick={() => {
          setDetail(undefined);
          chat?.open(detail.quote, detail.quote.anchors);
        }}>{t("pdf.source")}</button>
      </div>
    </Dialog>}
  </div>;
}

export function PdfDraft() {
  const chat = usePdf();
  return chat && <PdfCards parts={chat.parts} remove={i => chat.update(chat.parts.filter((_, j) => j !== i))} />;
}

export function PdfCitation({ id, target, children }: { id: string; target: string; children: ReactNode }) {
  const chat = usePdf();
  const st = useStore();
  const { t } = useTranslation("her");
  const [title, setTitle] = useState("");
  const pending = useRef<Promise<PdfJump | null> | null>(null);
  const look = async () => {
    if (!chat) return;
    const req = pending.current ??= chat.locate(id, target);
    try {
      const result = await req;
      const a = result?.anchors[0];
      setTitle(result && a ? pdfName(result.source.path) + " · " + t("pdf.at", { page: a.page }) +
        (a.kind === "text" ? "\n" + a.text.slice(0, 120) : "") : t("pdf.unavailable"));
      return result;
    } catch (e) {
      setTitle(errorText(e));
      return null;
    } finally { pending.current = null; }
  };
  return <button type="button" className="pdf-cite" title={title} onMouseEnter={() => void look()} onFocus={() => void look()}
    onClick={() => void look().then(result => {
      if (result) chat?.open(result.source, result.anchors);
      else st.show(t("pdf.unavailable"));
    })}>{children}</button>;
}
