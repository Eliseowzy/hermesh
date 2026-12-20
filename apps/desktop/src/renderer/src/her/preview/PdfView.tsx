import type { Anchor, PageQuads, PdfSelection, Rect } from "@hermesh/her-protocol";
import { errorText, useStoreRef } from "../../store";
import { bands, rectangles, type PdfSource } from "../../pdfContext";
import { usePdfReading } from "./usePdfReading";
import { PdfTranslation } from "./PdfTranslation";
import { useCallback, useLayoutEffect, useEffect, useRef, useState } from "react";
import { useTranslation } from "react-i18next";
import { Icon } from "../../icons";
import { loadPdf, outlineOf, pdfjs, viewerLib, type OutlineItem } from "./pdf";

type SelectionCard = { selection: PdfSelection; text: string; png?: string; x: number; y: number };

type PdfViewer = InstanceType<Awaited<ReturnType<typeof viewerLib>>["PDFViewer"]>;
type EventBus = InstanceType<Awaited<ReturnType<typeof viewerLib>>["EventBus"]>;

export function PdfView({ bytes, name, source = { path: name }, onAdded }: { bytes: Uint8Array; name: string; source?: PdfSource; onAdded?: () => void }) {
  const { t } = useTranslation("her");
  const scroller = useRef<HTMLDivElement>(null);
  const pagesEl = useRef<HTMLDivElement>(null);
  const viewer = useRef<PdfViewer | null>(null);
  const bus = useRef<EventBus | null>(null);
  const [pdf, setPdf] = useState<pdfjs.PDFDocumentProxy | null>(null);
  const [outline, setOutline] = useState<OutlineItem[]>([]);
  const [error, setError] = useState<string | null>(null);
  // Only used in memory by the viewer and the scoped PDF reader.
  const [password, setPassword] = useState<string | undefined>(undefined);
  const [asking, setAsking] = useState<{ wrong: boolean } | null>(null);
  const [page, setPageNo] = useState(1);
  const [pageDraft, setPageDraft] = useState<string | null>(null);
  const [scale, setScale] = useState(1);
  const [query, setQuery] = useState<string | null>(null);
  const [matches, setMatches] = useState<{ current: number; total: number } | null>(null);
  const [side, setSide] = useState<"outline" | "pages" | null>(null);
  const searchBox = useRef<HTMLInputElement>(null);

  const reading = usePdfReading(source, bytes, pdf, page, password);
  const st = useStoreRef();
  const [region, setRegion] = useState(false);
  const [selection, setSelection] = useState<SelectionCard>();
  const [box, setBox] = useState<DOMRect>();
  const [busy, setBusy] = useState(false);
  const [flash, setFlash] = useState<Anchor[]>([]);
  const [translate, setTranslate] = useState<"split" | "only">();
  const [initialized, setInitialized] = useState(false);
  const place = (page: number) => {
    const view = viewer.current?.getPageView(page - 1);
    if (!view?.div) return;
    const area = (view.div.querySelector(".canvasWrapper") ?? view.div).getBoundingClientRect();
    const coords = (r: DOMRect): Rect => {
      const [x, y] = view.viewport.convertToPdfPoint(r.left - area.left, r.top - area.top);
      const [a, b] = view.viewport.convertToPdfPoint(r.right - area.left, r.bottom - area.top);
      return { x0: Math.min(x, a), x1: Math.max(x, a), y0: Math.min(y, b), y1: Math.max(y, b) };
    };
    return { view, area, coords };
  };
  const [initialPage] = useState(reading.initial);
  const noteBox = useRef<HTMLTextAreaElement>(null);
  useEffect(() => { if (selection) noteBox.current?.focus({ preventScroll: true }); }, [selection]);
  const focus = useCallback((anchors: Anchor[]) => {
    const a = anchors[0];
    if (!a || !pdf || a.page < 1 || a.page > pdf.numPages) return;
    setTranslate(mode => mode === "only" ? "split" : mode);
    setSelection(undefined);
    const top = rectangles(a).reduce((max, r) => Math.max(max, r.y1), -Infinity);
    // Wait for the original to be visible when leaving translation-only mode.
    requestAnimationFrame(() => viewer.current?.scrollPageIntoView({
      pageNumber: a.page, destArray: Number.isFinite(top) ? [null, { name: "XYZ" }, null, top + 36, null] : undefined,
    }));
    setFlash(anchors);
  }, [pdf]);
  const setJump = reading.chat?.setJump;
  useEffect(() => {
    if (!initialized || !reading.jump || !reading.sha256 || !pdf) return;
    setJump?.(undefined);
    const expected = reading.jump.source.sha256;
    if (expected && expected !== reading.sha256) return st.current.show(t("pdf.stale"));
    focus(reading.jump.anchors);
  }, [initialized, reading.jump, reading.sha256, focus, st, t, pdf, setJump]);
  useEffect(() => {
    if (!flash.length) return;
    const timer = setTimeout(() => setFlash([]), 2400);
    return () => clearTimeout(timer);
  }, [flash]);

  // Paint in page coordinates, so zoom and scrolling preserve the source position.
  useLayoutEffect(() => {
    const layers: HTMLElement[] = [];
    const mark = (page: number, rects: Rect[]) => {
      const pos = place(page);
      if (!pos) return;
      const layer = document.createElement("div");
      layer.className = selection ? "pdf-selection" : "pdf-flash";
      for (const r of rects) {
        const [x, y, x2, y2] = pos.view.viewport.convertToViewportRectangle([r.x0, r.y0, r.x1, r.y1]);
        const rect = document.createElement("i");
        Object.assign(rect.style, { left: Math.min(x, x2) + "px", top: Math.min(y, y2) + "px", width: Math.abs(x - x2) + "px", height: Math.abs(y - y2) + "px" });
        layer.append(rect);
      }
      pos.view.div.append(layer);
      layers.push(layer);
    };
    if (selection) {
      const s = selection.selection;
      mark(s.page, s.rect ? [s.rect] : bands(s.quads ?? []));
      s.more?.forEach(p => mark(p.page, bands(p.quads)));
    } else flash.forEach(a => mark(a.page, rectangles(a)));
    return () => layers.forEach(l => l.remove());
  }, [selection, flash, scale]);

  const showCard = (s: PdfSelection, area: DOMRect, text: string, png?: string) => {
    const pane = scroller.current!.getBoundingClientRect();
    setSelection({ selection: s, text, png, x: area.right - pane.left, y: area.bottom - pane.top });
  };
  const selectText = () => {
    if (region || !reading.chat || busy) return;
    const sel = window.getSelection();
    if (!sel?.rangeCount || sel.isCollapsed || !scroller.current?.contains(sel.anchorNode) || !scroller.current.contains(sel.focusNode)) return;
    const range = sel.getRangeAt(0);
    const text = range.toString().trim();
    if (!text) return;
    const rects = [...range.getClientRects()].filter(r => r.width > 0.5 && r.height > 0.5);
    const pages: PageQuads[] = [];
    let end: DOMRect | undefined;
    for (const el of pagesEl.current!.querySelectorAll<HTMLElement>(".page")) {
      if (!range.intersectsNode(el)) continue;
      const n = Number(el.dataset.pageNumber);
      const pos = place(n);
      if (!pos) continue;
      const a = pos.area;
      const inside = rects.filter(r => r.height < a.height / 4 && r.left + r.width / 2 >= a.left && r.left + r.width / 2 <= a.right && r.top >= a.top - 1 && r.bottom <= a.bottom + 1);
      if (!inside.length) continue;
      end = inside.at(-1);
      pages.push({ page: n, quads: inside.map(pos.coords) });
    }
    const first = pages.shift();
    if (first && end) showCard({ ...first, more: pages }, end, text);
  };
  const drag = useRef<{ page: number; x: number; y: number } | null>(null);
  const begin = (e: React.PointerEvent<HTMLDivElement>) => {
    if (busy || e.button !== 0) return;
    setSelection(undefined);
    if (!region) return;
    const el = (e.target as HTMLElement).closest<HTMLElement>(".page");
    if (!el) return;
    e.preventDefault();
    e.currentTarget.setPointerCapture(e.pointerId);
    drag.current = { page: Number(el.dataset.pageNumber), x: e.clientX, y: e.clientY };
  };
  const move = (e: React.PointerEvent, finish: boolean) => {
    const start = drag.current;
    if (!start) return;
    const pos = place(start.page);
    if (!pos) return;
    const { area, view } = pos;
    const x = Math.max(area.left, Math.min(area.right, e.clientX));
    const y = Math.max(area.top, Math.min(area.bottom, e.clientY));
    const r = new DOMRect(Math.min(start.x, x), Math.min(start.y, y), Math.abs(start.x - x), Math.abs(start.y - y));
    const pane = scroller.current!.getBoundingClientRect();
    if (!finish) return setBox(new DOMRect(r.x - pane.left, r.y - pane.top, r.width, r.height));
    drag.current = null;
    setBox(undefined);
    const canvas = view.div.querySelector("canvas");
    if (!canvas || r.width < 6 || r.height < 6) return;
    const c = canvas.getBoundingClientRect();
    const kx = canvas.width / c.width, ky = canvas.height / c.height;
    const out = document.createElement("canvas");
    const fit = Math.min(1, 1600 / Math.max(r.width * kx, r.height * ky));
    out.width = Math.round(r.width * kx * fit);
    out.height = Math.round(r.height * ky * fit);
    out.getContext("2d")!.drawImage(canvas, (r.x - c.left) * kx, (r.y - c.top) * ky, r.width * kx, r.height * ky, 0, 0, out.width, out.height);
    showCard({ page: start.page, rect: pos.coords(r) }, r, "", out.toDataURL("image/png").split(",")[1]);
  };
  const add = async (form: HTMLFormElement) => {
    if (!selection || busy || reading.stale) return;
    setBusy(true);
    try {
      const part = await reading.resolve(selection.selection, selection.text, String(new FormData(form).get("note") ?? ""), selection.png);
      if (!form.isConnected) return;
      reading.chat?.add(part);
      setFlash(part.quote.anchors);
      setSelection(undefined);
      window.getSelection()?.removeAllRanges();
      scroller.current?.focus();
      onAdded?.();
    } catch (e) { st.current.show(errorText(e)); }
    finally { setBusy(false); }
  };

  // The viewer: pdf.js lays out every page, renders those in sight, and keeps a text layer to
  // select and search in. Links go out only as https (the window opens nothing else).
  useEffect(() => {
    let live = true;
    let doc: pdfjs.PDFDocumentProxy | null = null;
    void (async () => {
      try {
        const lib = await viewerLib();
        const eventBus = new lib.EventBus();
        const linkService = new lib.PDFLinkService({ eventBus, externalLinkTarget: lib.LinkTarget.BLANK, externalLinkRel: "noopener noreferrer" });
        const findController = new lib.PDFFindController({ eventBus, linkService });
        const v = new lib.PDFViewer({
          container: scroller.current!,
          viewer: pagesEl.current!,
          eventBus,
          linkService,
          findController,
          textLayerMode: 1,
          annotationMode: pdfjs.AnnotationMode.ENABLE_FORMS,
          removePageBorders: true,
        });
        linkService.setViewer(v);
        doc = await loadPdf(bytes, password);
        if (!live) return void doc.destroy();
        eventBus.on("pagesinit", () => {
          v.currentScaleValue = "page-width";
          if (initialPage > 1) v.currentPageNumber = Math.min(initialPage, doc!.numPages);
          setInitialized(true);
        });
        eventBus.on("pagechanging", (e: { pageNumber: number }) => setPageNo(e.pageNumber));
        eventBus.on("scalechanging", (e: { scale: number }) => setScale(e.scale));
        eventBus.on("updatefindmatchescount", (e: { matchesCount: { current: number; total: number } }) => setMatches(e.matchesCount));
        eventBus.on("updatefindcontrolstate", (e: { matchesCount: { current: number; total: number } }) => setMatches(e.matchesCount));
        v.setDocument(doc);
        linkService.setDocument(doc);
        viewer.current = v;
        bus.current = eventBus;
        setPdf(doc);
        const items = await outlineOf(doc);
        if (live) setOutline(items);
      } catch (e) {
        if (live && e instanceof Error && e.name === "PasswordException") setAsking({ wrong: password !== undefined });
        else if (live) setError(e instanceof Error ? e.message : String(e));
      }
    })();
    return () => {
      live = false;
      viewer.current?.setDocument(null as never);
      viewer.current = null;
      bus.current = null;
      void doc?.destroy();
    };
  }, [bytes, password, initialPage]);

  // Changing columns can otherwise let PDF.js choose the adjacent page after
  // the resize. Keep the same page until the user actually navigates.
  useLayoutEffect(() => {
    const v = viewer.current;
    if (!v?.pdfDocument) return;
    const current = v.currentPageNumber;
    if (v.currentScaleValue === "page-width") v.currentScaleValue = "page-width";
    v.currentPageNumber = current;
  }, [translate]);

  // Fit to width stays fit to width as the window's width changes: once the width settles, so a sidebar sliding away
  // beside it lays the pages out once, not every frame (pdf.js gives up on a page laid out again mid-render).
  useEffect(() => {
    const el = scroller.current;
    if (!el) return;
    let settle: ReturnType<typeof setTimeout> | undefined;
    const observer = new ResizeObserver(() => {
      clearTimeout(settle);
      settle = setTimeout(() => {
        const v = viewer.current;
        if (el.clientWidth && v && v.currentScaleValue === "page-width") v.currentScaleValue = "page-width";
      }, 120);
    });
    observer.observe(el);
    return () => {
      clearTimeout(settle);
      observer.disconnect();
    };
  }, []);

  // Chromium sends trackpad pinch as a control-modified wheel event. Keep the point
  // under the gesture in place as pdf.js relays out the pages at the new scale.
  useEffect(() => {
    const el = scroller.current;
    if (!el) return;
    const pinch = (e: WheelEvent) => {
      const v = viewer.current;
      if (!e.ctrlKey || !v || !v.pdfDocument || !e.deltaY) return;
      e.preventDefault();
      const oldScale = v.currentScale;
      const next = Math.min(5, Math.max(0.1, oldScale * Math.exp(-e.deltaY * 0.01)));
      if (next === oldScale) return;
      const page = [...(pagesEl.current?.querySelectorAll<HTMLElement>(".page") ?? [])].find((p) => {
        const r = p.getBoundingClientRect();
        return e.clientX >= r.left && e.clientX <= r.right && e.clientY >= r.top && e.clientY <= r.bottom;
      });
      const before = page?.getBoundingClientRect();
      v.updateScale({ scaleFactor: next / oldScale, drawingDelay: 150 });
      if (page && before) {
        const after = page.getBoundingClientRect();
        const ratio = v.currentScale / oldScale;
        el.scrollLeft += after.left + (e.clientX - before.left) * ratio - e.clientX;
        el.scrollTop += after.top + (e.clientY - before.top) * ratio - e.clientY;
      }
    };
    el.addEventListener("wheel", pinch, { passive: false });
    return () => el.removeEventListener("wheel", pinch);
  }, []);

  const find = (again: boolean, previous = false) => {
    if (!query) return;
    bus.current?.dispatch("find", { source: null, type: again ? "again" : "", query, caseSensitive: false, entireWord: false, highlightAll: true, findPrevious: previous, matchDiacritics: false });
  };
  const closeSearch = () => {
    setQuery(null);
    setMatches(null);
    bus.current?.dispatch("findbarclose", { source: null });
  };
  const zoom = (k: number | "fit") => {
    const v = viewer.current;
    if (!v) return;
    if (k === "fit") v.currentScaleValue = "page-width";
    else v.currentScale = Math.min(5, Math.max(0.25, v.currentScale * k));
  };
  const goPage = (n: number) => {
    if (viewer.current && pdf) viewer.current.currentPageNumber = Math.min(pdf.numPages, Math.max(1, n));
  };

  // Keys while the view has focus: ⌘F search, ⌘+ ⌘- ⌘0 zoom; Esc closes the search before the preview.
  const onKeyDown = (e: React.KeyboardEvent) => {
    const mod = e.metaKey || e.ctrlKey;
    if (e.key === "Escape" && (selection || region || translate) && query === null) {
      e.preventDefault();
      e.stopPropagation();
      if (selection) setSelection(undefined);
      else if (region) setRegion(false);
      else setTranslate(undefined);
    } else if (mod && e.key === "f") {
      e.preventDefault();
      setQuery((q) => q ?? "");
      setTimeout(() => searchBox.current?.select());
    } else if (mod && (e.key === "=" || e.key === "+")) {
      e.preventDefault();
      zoom(1.2);
    } else if (mod && e.key === "-") {
      e.preventDefault();
      zoom(1 / 1.2);
    } else if (mod && e.key === "0") {
      e.preventDefault();
      zoom("fit");
    } else if (e.key === "Escape" && query !== null) {
      e.preventDefault();
      e.stopPropagation();
      closeSearch();
    }
  };

  const pages = pdf?.numPages ?? 0;
  return (
    <div className="dcp-in" onKeyDown={onKeyDown}>
      {/* Where you are on the left, how big in the middle, the tools on the right. */}
      <div className="dcp-bar">
        <div className="dcp-bar-start">
          <button className={`tb ${side ? "on" : ""}`} title={t("preview.sidebar")} aria-label={t("preview.sidebar")} aria-pressed={side !== null} disabled={!pdf} onClick={() => setSide(side ? null : outline.length ? "outline" : "pages")}>
            <Icon name="sidebar" />
          </button>
          {reading.chat && <>
            <button className="tb" title={t("pdf.region")} aria-label={t("pdf.region")} aria-pressed={region} disabled={!pdf || reading.stale}
              onClick={() => { setRegion(!region); setSelection(undefined); if (translate === "only") setTranslate("split"); scroller.current?.focus(); }}>
              <Icon name="edit" />
            </button>
            <button className="tb" title={t("pdf.translate")} aria-label={t("pdf.translate")} aria-pressed={!!translate} disabled={!pdf}
              onClick={() => { setSelection(undefined); setRegion(false); setTranslate(translate ? undefined : (scroller.current?.clientWidth ?? 0) >= 820 ? "split" : "only"); }}>文/A</button>
          </>}
          <span className="dcp-sep" />
          <form
            className="dcp-page"
            onSubmit={(e) => {
              e.preventDefault();
              if (pageDraft !== null) goPage(Number(pageDraft));
              setPageDraft(null);
            }}
          >
            <input aria-label={t("preview.page")} value={pageDraft ?? String(page)} onChange={(e) => setPageDraft(e.target.value.replace(/\D/g, ""))} onFocus={(e) => e.target.select()} onBlur={() => setPageDraft(null)} />
            <span>/ {pages}</span>
          </form>
        </div>
        <div className="dcp-zoom">
          <button title={t("preview.zoomOut")} aria-label={t("preview.zoomOut")} onClick={() => zoom(1 / 1.2)}>
            <Icon name="minus" />
          </button>
          <button className="dcp-scale" title={t("preview.fit")} onClick={() => zoom("fit")}>
            {Math.round(scale * 100)}%
          </button>
          <button title={t("preview.zoomIn")} aria-label={t("preview.zoomIn")} onClick={() => zoom(1.2)}>
            <Icon name="plus" />
          </button>
        </div>
        <div className="dcp-bar-end">
          <button className={`tb ${query !== null ? "on" : ""}`} title={t("preview.search")} aria-label={t("preview.search")} onClick={() => (query === null ? (setQuery(""), setTimeout(() => searchBox.current?.focus())) : closeSearch())}>
            <Icon name="search" />
          </button>
        </div>
      </div>
      {query !== null && (
        <form className="dcp-find" onSubmit={(e) => e.preventDefault()}>
          <Icon name="search" />
          <input
            ref={searchBox}
            value={query}
            placeholder={t("preview.searchPlaceholder")}
            onChange={(e) => (setQuery(e.target.value), setMatches(null))}
            onKeyDown={(e) => {
              if (e.key !== "Enter") return;
              e.preventDefault();
              if (matches === null) find(false);
              else find(true, e.shiftKey);
            }}
          />
          {matches && <span className="dcp-count">{matches.total ? `${matches.current}/${matches.total}` : t("preview.noMatch")}</span>}
        </form>
      )}
      <div className="dcp-body">
        {side && pdf && <Side side={side} setSide={setSide} outline={outline} pdf={pdf} page={page} go={goPage} />}
        <div className={region ? "dcp-view pdf-region" : "dcp-view"} style={translate === "only" ? { position: "absolute", inset: "0 50% 0 0", visibility: "hidden" } : undefined}>
          <div className="dcp-scroll" ref={scroller} tabIndex={0} onMouseUp={selectText} onPointerDown={begin}
            onPointerMove={e => move(e, false)} onPointerUp={e => move(e, true)} onPointerCancel={() => { drag.current = null; setBox(undefined); }}>
            <div className="pdfViewer" ref={pagesEl} />
          </div>
          {!pdf && !error && !asking && (
            <div className="dcp-wait">
              <span className="mini-spin" />
            </div>
          )}
          {error && <div className="dcp-error">{error}</div>}
          {asking && (
            <div className="dcp-wait">
              <PasswordForm
                name={name}
                wrong={asking.wrong}
                onSubmit={async (p) => {
                  setAsking(null);
                  setPassword(p);
                }}
              />
            </div>
          )}
          {region && !selection && !box && <button className="pdf-hint" onClick={() => setRegion(false)}>{t("pdf.hint")}</button>}
          {box && <div className="pdf-box" style={{ left: box.x, top: box.y, width: box.width, height: box.height }} />}
          {reading.stale && <div className="dcp-error">{t("pdf.stale")}</div>}
          {selection && <form className="pdf-note" role="dialog" aria-label={t("pdf.add")} key={JSON.stringify([selection.x, selection.y])}
            style={{ left: "clamp(6px," + (selection.x - 148) + "px,100% - 302px)", top: "clamp(6px," + (selection.y + 8) + "px,100% - 158px)" }}
            onSubmit={e => { e.preventDefault(); void add(e.currentTarget); }}>
            <header><b>{selection.png ? t("pdf.region") : t("pdf.text")}</b>
              <span>{selection.text || t("pdf.at", { page: selection.selection.page })}</span>
              <button type="button" aria-label={t("pdf.cancel")} onClick={() => setSelection(undefined)}><Icon name="x" /></button>
            </header>
            <textarea ref={noteBox} name="note" rows={2} maxLength={4000} placeholder={t("pdf.note")} onKeyDown={e => {
              if (e.key === "Enter" && !e.shiftKey && !e.nativeEvent.isComposing) {
                e.preventDefault();
                e.currentTarget.form?.requestSubmit();
              }
            }} />
            <button type="submit" disabled={busy || reading.stale}>{t("pdf.add")} ↵</button>
          </form>}
        </div>
        {translate && pdf && <PdfTranslation pdf={pdf} page={page} split={translate === "split"} go={goPage}
          toggle={() => setTranslate(translate === "only" ? "split" : "only")}
          focus={part => focus([{ kind: "text", page, text: part.text, quads: bands(part.rects) }])} />}
      </div>
    </div>
  );
}

function PasswordForm({ name, wrong, onSubmit }: { name: string; wrong: boolean; onSubmit: (password: string) => Promise<void> }) {
  const { t } = useTranslation("her");
  const [password, setPassword] = useState("");
  const [shown, setShown] = useState(false);
  const [busy, setBusy] = useState(false);
  // Each refusal shakes the field again.
  const [tries, setTries] = useState(0);
  const input = useRef<HTMLInputElement>(null);
  useEffect(() => {
    input.current?.focus();
    if (wrong) setTries((n) => n + 1);
  }, [wrong]);
  const submit = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!password || busy) return;
    setBusy(true);
    await onSubmit(password);
    setBusy(false);
    setPassword("");
    input.current?.focus();
  };
  return (
    <form className="dcp-unlock" onSubmit={submit}>
      <span className="dcp-unlock-badge">
        <Icon name="lock" />
      </span>
      <b>{t("preview.lockedTitle")}</b>
      <p title={name}>{t("preview.locked", { name })}</p>
      <div key={tries} className={`dcp-unlock-field ${wrong ? "bad" : ""}`}>
        <input
          ref={input}
          type={shown ? "text" : "password"}
          autoComplete="off"
          spellCheck={false}
          value={password}
          placeholder={t("preview.password")}
          aria-label={t("preview.password")}
          aria-invalid={wrong}
          disabled={busy}
          onChange={(e) => setPassword(e.target.value)}
        />
        {password && (
          <button type="button" className="dcp-unlock-eye" title={t(shown ? "preview.hidePassword" : "preview.showPassword")} aria-label={t(shown ? "preview.hidePassword" : "preview.showPassword")} onClick={() => (setShown(!shown), input.current?.focus())}>
            <Icon name={shown ? "eyeOff" : "eye"} />
          </button>
        )}
        {(password || busy) && (
          <button className="dcp-unlock-go" title={t("preview.unlock")} aria-label={t("preview.unlock")} disabled={busy}>
            {busy ? <span className="mini-spin" /> : <Icon name="arrowR" />}
          </button>
        )}
      </div>
      <span className="dcp-unlock-bad" role="alert">{wrong ? t("preview.wrongPassword") : ""}</span>
    </form>
  );
}

/** The outline and the pages, beside the canvas. */
function Side({ side, setSide, outline, pdf, page, go }: { side: "outline" | "pages"; setSide: (s: "outline" | "pages") => void; outline: OutlineItem[]; pdf: pdfjs.PDFDocumentProxy; page: number; go: (n: number) => void }) {
  const { t } = useTranslation("her");
  return (
    <div className="dcp-side">
      <div className="dcp-side-tabs">
        {outline.length > 0 && (
          <button className={side === "outline" ? "on" : ""} onClick={() => setSide("outline")}>
            {t("preview.outline")}
          </button>
        )}
        <button className={side === "pages" ? "on" : ""} onClick={() => setSide("pages")}>
          {t("preview.pages")}
        </button>
      </div>
      <div className="dcp-side-list">
        {side === "outline" ? <Outline items={outline} go={go} depth={0} /> : Array.from({ length: pdf.numPages }, (_, i) => <Thumb key={i} pdf={pdf} n={i + 1} on={page === i + 1} go={go} />)}
      </div>
    </div>
  );
}

function Outline({ items, go, depth }: { items: OutlineItem[]; go: (n: number) => void; depth: number }) {
  return (
    <>
      {items.map((item, i) => (
        <div key={i}>
          <button className="dcp-ol" style={{ paddingLeft: 10 + depth * 12 }} disabled={!item.page} onClick={() => item.page && go(item.page)}>
            <span>{item.title}</span>
            {item.page && <span className="dcp-ol-p">{item.page}</span>}
          </button>
          {item.children.length > 0 && <Outline items={item.children} go={go} depth={depth + 1} />}
        </div>
      ))}
    </>
  );
}

/** A page's small picture, drawn once it scrolls into sight. */
function Thumb({ pdf, n, on, go }: { pdf: pdfjs.PDFDocumentProxy; n: number; on: boolean; go: (n: number) => void }) {
  const canvas = useRef<HTMLCanvasElement>(null);
  const holder = useRef<HTMLButtonElement>(null);
  useEffect(() => {
    if (on) holder.current?.scrollIntoView({ block: "nearest" });
  }, [on]);
  useEffect(() => {
    const el = holder.current;
    if (!el) return;
    let task: { cancel: () => void } | null = null;
    const observer = new IntersectionObserver(async ([entry]) => {
      if (!entry.isIntersecting || task) return;
      observer.disconnect();
      const p = await pdf.getPage(n);
      const vp = p.getViewport({ scale: 1 });
      const viewport = p.getViewport({ scale: (110 / vp.width) * window.devicePixelRatio });
      const c = canvas.current;
      if (!c) return;
      c.width = viewport.width;
      c.height = viewport.height;
      const render = p.render({ canvas: c, viewport });
      task = render;
      await render.promise.catch(() => {});
    });
    observer.observe(el);
    return () => {
      observer.disconnect();
      task?.cancel();
    };
  }, [pdf, n]);
  return (
    <button ref={holder} className={`dcp-thumb ${on ? "on" : ""}`} onClick={() => go(n)}>
      <canvas ref={canvas} />
      <span>{n}</span>
    </button>
  );
}
