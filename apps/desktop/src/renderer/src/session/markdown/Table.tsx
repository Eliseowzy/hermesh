import { useContext, useEffect, useLayoutEffect, useRef, useState, type ReactNode } from "react";
import { createPortal } from "react-dom";
import { useTranslation } from "react-i18next";
import { Icon } from "../../icons";
import { useStoreRef } from "../../store";
import { tableMenu } from "../content";
import { DraftContext } from "../scope";

const tsvCell = (value: string) => /[\t\n"]/.test(value) ? `"${value.replaceAll('"', '""')}"` : value;

/** In a conversation a table shows this many rows; the rest are in its own view, so nothing scrolls inside the reply (markdown.css's .md-table-clip too). */
const CLIP_ROWS = 12;
const isMac = /Mac/.test(navigator.platform);

/**
 * A table as wide as its content, from the prose's left edge: columns only grow while it is being written, so finishing moves nothing.
 * In a conversation (`clip`) a long one shows its first rows and a way to all of them; a wide one fades at the side with more.
 */
export function MarkdownTable({ children, source, clip }: { children: ReactNode; source: string; clip: boolean }) {
  const { t } = useTranslation("session");
  const stRef = useStoreRef();
  const draft = useContext(DraftContext);
  const scroll = useRef<HTMLDivElement>(null);
  const widths = useRef<number[]>([]);
  const [expanded, setExpanded] = useState(false);
  const expandButton = useRef<HTMLButtonElement>(null);
  const wasExpanded = useRef(false);
  useEffect(() => {
    if (wasExpanded.current && !expanded) expandButton.current?.focus();
    wasExpanded.current = expanded;
  }, [expanded]);
  const [overflow, setOverflow] = useState(false);
  const [edges, setEdges] = useState({ left: false, right: false });
  const [size, setSize] = useState({ rows: 0, cols: 0 });
  const [copied, setCopied] = useState(false);
  useLayoutEffect(() => {
    const el = scroll.current;
    if (!el) return;
    const head = [...el.querySelectorAll<HTMLTableCellElement>("th")];
    if (draft) {
      if (widths.current.length !== head.length) widths.current = [];
      head.forEach((cell, i) => {
        widths.current[i] = Math.max(widths.current[i] ?? 0, Math.ceil(cell.getBoundingClientRect().width));
        cell.style.minWidth = `${widths.current[i]}px`;
      });
    }
    const measure = () => {
      // The widths a finished table kept only stay while they fit; narrowing the window lets it wrap again.
      if (!draft && el.scrollWidth > el.clientWidth + 1) head.forEach((cell) => { cell.style.minWidth = ""; });
      setOverflow(el.scrollWidth > el.clientWidth + 1);
      setEdges(edgesOf(el));
      const t = el.querySelector("table");
      setSize({ rows: t?.tBodies[0]?.rows.length ?? 0, cols: t?.rows[0]?.cells.length ?? 0 });
    };
    measure();
    const observer = new ResizeObserver(measure);
    observer.observe(el);
    if (el.firstElementChild) observer.observe(el.firstElementChild);
    return () => observer.disconnect();
  }, [children, draft, expanded]);
  /** Tab-separated for Excel and plain text, a table for whatever takes rich text: the paste picks. */
  const copy = async () => {
    const table = scroll.current?.querySelector("table");
    if (!table) return;
    const tsv = [...table.rows].map((row) => [...row.cells].map((cell) => tsvCell(cell.innerText)).join("\t")).join("\n");
    const rich = table.cloneNode(true) as HTMLTableElement;
    rich.querySelectorAll("th").forEach((cell) => { cell.style.minWidth = ""; });
    try {
      await navigator.clipboard.write([new ClipboardItem({ "text/plain": new Blob([tsv], { type: "text/plain" }), "text/html": new Blob([rich.outerHTML], { type: "text/html" }) })]);
      setCopied(true);
      setTimeout(() => setCopied(false), 1500);
    } catch { stRef.current.show(t("markdown.copyFailed")); }
  };
  const clipped = clip && size.rows > CLIP_ROWS + 3;
  const table = <div ref={scroll} className={`md-table-scroll${clipped && !expanded ? " md-table-clip" : ""}`} role={overflow ? "region" : undefined} aria-label={overflow ? t("markdown.table") : undefined} tabIndex={overflow ? 0 : undefined} onScroll={(e) => setEdges(edgesOf(e.currentTarget))}><table>{children}</table></div>;
  const controls = <div className="md-tools md-table-tools">
    {!draft && <button onClick={() => void copy()} title={t("markdown.copyTable")} aria-label={t("markdown.copyTable")}><Icon name={copied ? "check" : "copy"} /></button>}
    <button ref={expandButton} onClick={() => setExpanded(!expanded)} title={t(expanded ? "markdown.close" : "markdown.expand")} aria-label={t(expanded ? "markdown.close" : "markdown.expand")}><Icon name={expanded ? "x" : "expand"} /></button>
  </div>;
  return <div
    className="md-table md-wide"
    onContextMenu={(e) => {
      if (draft) return;
      e.preventDefault();
      e.stopPropagation();
      void tableMenu(stRef.current, () => void copy(), source);
    }}
  >
    {expanded
      ? <><button className="md-table-return" onClick={() => setExpanded(false)}>{t("markdown.tableOpen")}</button><TableView size={size} copied={copied} onCopy={() => void copy()} onClose={() => setExpanded(false)}>{table}</TableView></>
      : <>
        <div className="md-table-box" data-fade-left={edges.left || undefined} data-fade-right={edges.right || undefined}>{controls}{table}</div>
        {clipped && <button className="md-table-more" data-testid="table-more" onClick={() => setExpanded(true)}>{t("markdown.tableMore", { count: size.rows })}</button>}
      </>}
  </div>;
}

/** Whether a scrolled table has more to either side. */
function edgesOf(el: HTMLElement) {
  return { left: el.scrollLeft > 1, right: el.scrollLeft + el.clientWidth < el.scrollWidth - 1 };
}

/**
 * A table over the whole window, as the Lightbox shows a picture (docs/image-viewer.md §12): its size in the top bar,
 * its header and first column held while it scrolls. Escape closes it; ⌘C copies it unless words are selected.
 */
function TableView({ size, copied, onCopy, onClose, children }: { size: { rows: number; cols: number }; copied: boolean; onCopy: () => void; onClose: () => void; children: ReactNode }) {
  const { t } = useTranslation("session");
  const ref = useRef<HTMLDivElement>(null);
  useEffect(() => ref.current?.focus({ preventScroll: true }), []);
  useEffect(() => {
    const on = (e: KeyboardEvent) => {
      const mod = isMac ? e.metaKey : e.ctrlKey;
      if (e.key === "Escape") onClose();
      else if (mod && !e.shiftKey && !e.altKey && e.key.toLowerCase() === "c" && (window.getSelection()?.isCollapsed ?? true)) onCopy();
      else return;
      e.preventDefault();
      e.stopPropagation();
    };
    window.addEventListener("keydown", on, true);
    return () => window.removeEventListener("keydown", on, true);
  }, [onClose, onCopy]);
  return createPortal(
    <div ref={ref} className="mdv" role="dialog" aria-modal="true" aria-label={t("markdown.table")} tabIndex={-1} data-testid="table-view">
      <div className="mdv-top">
        <div aria-hidden="true" />
        <div className="mdv-center">
          <div className="mdv-title">{t("markdown.table")}</div>
          <div className="mdv-meta" data-testid="table-view-meta">{t("markdown.tableSize", { rows: size.rows, cols: size.cols })}</div>
        </div>
        <div className="mdv-actions">
          <button className="mdv-btn" title={t("markdown.copyTable")} aria-label={t("markdown.copyTable")} onClick={onCopy}><Icon name={copied ? "check" : "copy"} /></button>
          <button className="mdv-btn" title={t("markdown.close")} aria-label={t("markdown.close")} data-testid="table-view-close" onClick={onClose}><Icon name="x" /></button>
        </div>
      </div>
      <div className="mdv-body">
        <div className="md mdv-sheet">{children}</div>
      </div>
    </div>,
    document.body,
  );
}
