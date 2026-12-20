import { useEffect, useMemo, useRef, useState } from "react";
import { END, useReading } from "../reading";
import type { Anchor, PdfSelection } from "@hermesh/her-protocol";
import { usePdf } from "../../PdfChat";
import { bands, overlaps, pdfKey, type PdfPage, type PdfPart, type PdfSource } from "../../pdfContext";
import { readParagraphs } from "./PdfTranslation";
import type { pdfjs } from "./pdf";

type Identity = { doc_id: string; sha256: string; remote: boolean };

// Only the PDF bytes already authorized for the viewer can identify a quotation.
// Generic sessions and older machines can still quote the locally rendered copy.
export function usePdfReading(file: PdfSource, bytes: Uint8Array, pdf: pdfjs.PDFDocumentProxy | null, page: number, password?: string) {
  const chat = usePdf();
  const state = chat?.state;
  const { path, snapshot, run, sha256: expected, blob } = file;
  const source = useMemo(() => ({ path, snapshot, run, sha256: expected, blob }), [path, snapshot, run, expected, blob]);
  const key = pdfKey(source);
  const rpc = chat?.host?.rpc;
  const session = chat?.host?.session;
  const [identity, setIdentity] = useState<Identity>();
  const identifying = useRef<Promise<Identity | void> | null>(null);
  const [stale, setStale] = useState(false);
  useEffect(() => {
    if (!pdf || !state) return;
    let live = true;
    const identify = async () => {
      const hash = await crypto.subtle.digest("SHA-256", bytes as Uint8Array<ArrayBuffer>);
      const sha256 = Array.from(new Uint8Array(hash), b => b.toString(16).padStart(2, "0")).join("");
      if (!live) return;
      if (source.sha256 && source.sha256 !== sha256) return setStale(true);
      let id = sha256.slice(0, 16);
      let remote = false;
      if (rpc && session) {
        try {
          const r = await rpc.request("pdf/read", { session_id: session, path: source.snapshot ?? source.path, password, sha256 });
          id = r.doc_id;
          remote = true;
        } catch (e) {
          if (live && (e as { kind?: string }).kind === "doc_stale") return setStale(true);
        }
      }
      if (!live) return;
      const old = state.known.get(id);
      if (old?.source.sha256 !== sha256) state.known.set(id, { source: { ...source, sha256 }, blocks: new Map() });
      const result = { doc_id: id, sha256, remote };
      setIdentity(result);
      return result;
    };
    identifying.current = identify();
    return () => { live = false; identifying.current = null; };
  }, [bytes, pdf, source, password, state, rpc, session]);

  useEffect(() => {
    if (!pdf || !state || !identity) return;
    const { doc_id, sha256, remote } = identity;
    const known = state.known.get(doc_id)!;
    state.pages.set(key, page);
    const current: PdfPage = { ...source, doc_id, sha256, page, pages: pdf.numPages };
    state.current = current;
    known.blocks.set("p" + page, { kind: "page", page });
    const timer = setTimeout(() => {
      if (remote && rpc && session) {
        void rpc.request("pdf/read", { session_id: session, doc_id, sha256, page }).catch(() => { /* The outgoing prompt still includes the page even when offline. */ });
      } else {
        void readParagraphs(pdf, page).then(parts => {
          if (state.current !== current) return;
          const lines: string[] = [];
          parts.forEach((part, i) => {
            const block = "p" + page + ".b" + (i + 1);
            known.blocks.set(block, { kind: "text", page, text: part.text, quads: bands(part.rects), block });
            lines.push("[" + block + "] " + part.text);
          });
          current.excerpt = lines.join("\n").slice(0, 12000);
        }).catch(() => { /* An unreadable text layer can still be quoted as an image. */ });
      }
    }, remote ? 400 : 0);
    return () => {
      clearTimeout(timer);
      if (state.current === current) state.current = null;
    };
  }, [page, identity, pdf, state, source, key, rpc, session]);

  const resolve = async (selection: PdfSelection, preview: string, comment: string, png?: string): Promise<PdfPart> => {
    // The text layer can be ready before Her has verified the snapshot.
    const verified = identity ?? await identifying.current;
    if (!verified || !pdf || !state || stale) throw new Error("PDF unavailable");
    const { doc_id, sha256, remote } = verified;
    const known = state.known.get(doc_id)!;
    const { page, rect, quads, more } = selection;
    let anchors: Anchor[] = rect ? [{ kind: "region", rect, page }] :
      [{ page, quads: quads ?? [] }, ...(more ?? [])].map(p => ({ kind: "text", page: p.page, text: "", quads: bands(p.quads) }));
    let text = preview;
    let block: string | undefined;
    if (remote && rpc && session) {
      const { resolved } = await rpc.request("pdf/read", { session_id: session, doc_id, sha256, selection });
      if (!resolved) throw new Error("PDF unavailable");
      block = resolved.block ?? undefined;
      if (resolved.text || rect) {
        text = resolved.text;
        anchors = [resolved.anchor, ...(resolved.more ?? []).map(p => p.anchor)];
      }
    } else {
      const parts = await readParagraphs(pdf, page);
      const selected = parts.filter(p => p.rects.some(r => (rect ? [rect] : quads ?? []).some(q => overlaps(q, r))));
      if (rect) text = selected.map(p => p.text).join("\n");
      if (selected.length) block = "p" + page + ".b" + (parts.indexOf(selected[0]!) + 1);
    }
    if (!remote && block && !known.blocks.has(block)) known.blocks.set(block, anchors[0]!);
    return { quote: { ...source, doc_id, sha256, page, text, block, anchors, to_page: more?.at(-1)?.page, region: !!rect, comment: comment.trim() || undefined }, png };
  };
  // Where it was left, on this Mac while it is open here, else on any device; leaving it on another page keeps that one.
  const shared = useReading();
  const [initial] = useState(() => state?.pages.get(key) ?? shared?.placeOf(source)?.page ?? 1);
  const last = useRef<{ page: number; pages: number } | null>(null);
  useEffect(() => {
    if (pdf) last.current = { page, pages: pdf.numPages };
  }, [pdf, page]);
  const leave = useRef(() => {});
  leave.current = () => {
    const l = last.current;
    if (l && l.page !== initial) shared?.leave(source, { at: l.pages > 1 ? ((l.page - 1) / (l.pages - 1)) * END : END, page: l.page });
  };
  useEffect(() => () => leave.current(), []);
  const jump = chat?.jump && pdfKey(chat.jump.source) === key ? chat.jump : undefined;
  return { chat, resolve, stale, jump, sha256: identity?.sha256, initial };
}
