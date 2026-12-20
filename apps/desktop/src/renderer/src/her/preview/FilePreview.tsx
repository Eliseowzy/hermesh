import { OfficeClose } from "../../OfficeChat";
import { herAnswers } from "../../skew";
import { OfficeView, offlineTransport, WorkbookRecovery } from "../../OfficeView";
import { officeFormat } from "../../../../shared/office.ts";
import { useEffect, useLayoutEffect, useRef, useState, type Ref } from "react";
import { createPortal } from "react-dom";
import { useTranslation } from "react-i18next";
import { readSent } from "@hermesh/her-client";
import type { FilesReadResult } from "@hermesh/her-protocol";
import { Icon } from "../../icons";
import { Markdown } from "../../session/Markdown";
import { Dialog } from "../../session/markdown/Dialog";
import { errorText } from "../../store";
import { useHer } from "../context";
import { sizeText } from "../format";
import type { FileScope } from "../Messages";
import { PdfView } from "./PdfView";
import "./preview.css";

// A file of the conversation to read, over the window: a PDF as its pages, Markdown as it reads
// (or as its source), plain text (the words pasted into a message, say) as it is. The file stays on the assistant's machine; Save puts a copy in Downloads.
// A sent file is read from the copy her kept of it (`snapshot`), as it was when sent.

/** The files a tile opens here rather than saving them to Downloads. */
export const previews = (name: string) => !!officeFormat(name) || isPdf(name) || isMarkdown(name) || isText(name);
export const isPdf = (name: string) => /\.pdf$/i.test(name);
export const isMarkdown = (name: string) => /\.(md|markdown)$/i.test(name);
export const isText = (name: string) => /\.txt$/i.test(name);
/** The files that read beside the conversation (her/preview/ReadingPanel.tsx), not over the window. */
export const readsBeside = (name: string) => isPdf(name) || isMarkdown(name) || isText(name);

export function FilePreview({ scope, path, snapshot, name, onSave, onClose }: { scope: FileScope; path: string; snapshot?: string; name: string; onSave: () => void; onClose: () => void }) {
  const { t } = useTranslation("her");
  const [source, setSource] = useState(false);
  // Over the page, not inside the bubble it came from; its keys stay its own (an approval waiting under it answers to Enter).
  return createPortal(
    <OfficeClose.Provider value={onClose}>
    <Dialog label={name} width={officeFormat(name) ? "94vw" : "min(var(--md-rich-width), calc(100vw - 96px))"} className="fpv" onClose={onClose}>
      <div className="fpv-in" onKeyDown={(e) => e.key !== "Escape" && e.stopPropagation()}>
        <div className="fpv-head">
          <span className="fpv-name" title={name}>
            {name}
          </span>
          {isMarkdown(name) && (
            <button className={`tb ${source ? "on" : ""}`} aria-label={t("preview.source")} title={source ? t("preview.rendered") : t("preview.source")} aria-pressed={source} onClick={() => setSource(!source)}>
              <Icon name="code" />
            </button>
          )}
          <button className="tb" aria-label={t("preview.save")} title={t("preview.save")} onClick={onSave}>
            <Icon name="arrowD" />
          </button>
          <button className="tb" aria-label={t("preview.close")} title={t("preview.close")} onClick={onClose}>
            <Icon name="x" />
          </button>
        </div>
        {/* The first thing with the keys, so the arrows and Page Down read on from the start. */}
        <div className="fpv-body" tabIndex={-1} ref={(el) => el?.setAttribute("autofocus", "")}>
          {officeFormat(name) || isPdf(name) ? <BinaryBody key={JSON.stringify([scope.bot, path, snapshot])} scope={scope} path={path} snapshot={snapshot} name={name} /> : <TextBody scope={scope} path={path} snapshot={snapshot} name={name} source={source || isText(name)} />}
        </div>
      </div>
    </Dialog>
    </OfficeClose.Provider>,
    document.body,
  );
}

/** Fetch a PDF or Office package from the assistant or its immutable snapshot. */
function BinaryBody({ scope, path, snapshot, name }: { scope: FileScope; path: string; snapshot?: string; name: string }) {
  const { t } = useTranslation("her");
  const her = useHer();
  const { bot, rpc, session } = scope;
  const [read, setRead] = useState<Uint8Array | { error: string } | null>(null);
  useEffect(() => {
    let live = true;
    const reading = readSent({ path, snapshot }, (from) => window.hermesh?.readHerFile(her.machine.machineId, bot, from) ?? Promise.reject(new Error("no app")));
    reading.then(
      (bytes) => live && setRead(bytes),
      (e) => live && setRead({ error: errorText(e) }),
    );
    return () => {
      live = false;
    };
  }, [her.machine.machineId, bot, path, snapshot]);
  if (!read) return <Loading />;
  const identity = JSON.stringify(["her", her.machine.machineId, bot, path, snapshot]);
  const host = session && herAnswers(her.machine, officeFormat(name) === "xlsx" ? "xlsx/open" : "office/open") !== false ? { rpc: rpc ?? offlineTransport, session, path } : undefined;
  if ("error" in read) {
    const error = t("preview.failed", { name, error: read.error });
    if (host && officeFormat(name) === "xlsx") return <WorkbookRecovery scope={identity} host={host} error={error} />;
    return <div className="fpv-msg">{error}</div>;
  }
  if (officeFormat(name)) return <OfficeView host={host} scope={identity} bytes={read} name={name} />;
  return <PdfView bytes={read} name={name} />;
}

/**
 * Markdown or plain text, read through the assistant's connection: as it reads, or its source. `scroller` is what
 * scrolls it, and `onShown` is told once its words are laid out.
 */
export function TextBody({ scope, path, snapshot, name, source, scroller, onShown }: { scope: FileScope; path: string; snapshot?: string; name: string; source: boolean; scroller?: Ref<HTMLDivElement>; onShown?: () => void }) {
  const { t } = useTranslation("her");
  const [read, setRead] = useState<FilesReadResult | { error: string } | null>(null);
  useEffect(() => {
    const rpc = scope.rpc;
    if (!rpc) return;
    let live = true;
    readSent({ path, snapshot }, (from) => rpc.request("files/read", { session_id: scope.session, path: from })).then(
      (r) => live && setRead(r),
      (e) => live && setRead({ error: errorText(e) }),
    );
    return () => {
      live = false;
    };
  }, [scope.rpc, scope.session, path, snapshot]);
  const shown = !!read && !("error" in read) && read.kind !== "too_large";
  const told = useRef(onShown);
  told.current = onShown;
  useLayoutEffect(() => {
    if (shown) told.current?.();
  }, [shown]);
  if (!read) return <Loading />;
  if ("error" in read) return <div className="fpv-msg">{t("preview.failed", { name, error: read.error })}</div>;
  if (read.kind === "too_large") return <div className="fpv-msg">{t("preview.tooLarge", { size: sizeText(read.size) })}</div>;
  const text = read.text ?? "";
  return (
    <div className="fpv-read" ref={scroller}>
      <div className="fpv-col">{source ? <pre className="fpv-text sel-text">{text}</pre> : <Markdown text={text} mode="document" />}</div>
    </div>
  );
}

function Loading() {
  return (
    <div className="fpv-msg">
      <span className="mini-spin" />
    </div>
  );
}
