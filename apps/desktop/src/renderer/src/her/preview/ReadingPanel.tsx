import { useEffect, useRef, useState, type ReactNode } from "react";
import { useTranslation } from "react-i18next";
import { usePanelWidth } from "../../session/files/panelWidth";
import { useHer } from "../context";
import { Icon } from "../../icons";
import { usePdf } from "../../PdfChat";
import { pdfKey, pdfName, type PdfSource } from "../../pdfContext";
import { errorText, useStore } from "../../store";
import { useReading, scrolledAt, END } from "../reading";
import { OfficeClose, OfficeJump } from "../../OfficeChat";
import { officeFormat } from "../../../../shared/office";
import { BinaryBody, isMarkdown, isPdf, isText, TextBody } from "./FilePreview";
import { PdfView } from "./PdfView";

/** The widths of reading beside Her's conversation: what the conversation keeps, the panel's own (a line of prose and its margins), and the least it narrows to before it takes the window. */
export const readingRoom = { conversation: 400, panel: 720, least: 480 };

export type PanelSize = { max: boolean; takesPage: boolean; onMax: (max: boolean) => void; };

export function PanelSizeButton({ max, takesPage, onMax }: PanelSize) {
  const { t } = useTranslation("her");
  if (takesPage && !max) return null;
  const label = max ? t("preview.restore") : t("preview.enlarge");
  return (
    <button className="tb no-drag" aria-label={label} title={label} onClick={() => onMax(!max)}>
      <Icon name={max ? "shrink" : "expand"} />
    </button>
  );
}

// The files Her's conversation opens beside it (docs/her-reading.md §2): Office, PDFs, Markdown and text, a tab each. It is
// put away and brought back as it was (the top bar's panel button); Enlarge leaves the window to the file alone.
// Share is macOS's share menu, with Save to Downloads beside it; elsewhere Save alone.

export function FilePanel({ name, max, takesPage, onMax, close, children }: PanelSize & { name: string; close: () => void; children: ReactNode }) {
  const { t } = useTranslation("her");
  const whole = max || takesPage;
  const { panel, style, grip, resizing } = usePanelWidth("hermesh.herReadingWidth", () => readingRoom.conversation, readingRoom.least);
  return (
    <aside
      ref={panel}
      style={style(whole)}
      className={`her-panel pdf-panel${resizing ? " resizing" : ""}`}
      aria-label={name}
      data-testid="her-reading"
      onKeyDown={(e) => {
        if (e.key !== "Escape" || e.defaultPrevented) return;
        if (max) onMax(false);
        else close();
      }}
    >
      {!whole && <div className="sfp-grip no-drag" role="separator" aria-orientation="vertical" aria-label={t("files.resize", { ns: "session" })} tabIndex={0} {...grip} />}
      <OfficeClose.Provider value={takesPage ? close : max ? () => onMax(false) : undefined}>{children}</OfficeClose.Provider>
    </aside>
  );
}

export function ReadingPanel({ bot, max, takesPage, onMax, close }: PanelSize & { bot: string; close: () => void }) {
  const chat = usePdf()!;
  const { machine, tabs, front, setFront, setTabs } = chat;
  const source = tabs.find((t) => pdfKey(t) === front) ?? tabs[0];
  const { t } = useTranslation("her");
  const st = useStore();
  const [code, setCode] = useState(false);
  const shareButton = useRef<HTMLButtonElement>(null);
  useEffect(() => setCode(false), [front]);
  if (!source) return null;
  const name = pdfName(source.path);
  const jump = chat.officeJump?.path === source.path && !source.snapshot ? chat.officeJump : undefined;
  const from = source.snapshot ?? source.path;
  const save = async () => {
    try {
      await window.hermesh!.saveHerFile(machine, bot, from, source.sha256);
      st.show(t("files.saved", { name }));
    } catch (e) {
      st.show(errorText(e));
    }
  };
  const share = async () => {
    const r = shareButton.current?.getBoundingClientRect();
    const at = r ? { x: Math.round(r.left), y: Math.round(r.bottom + 4) } : undefined;
    const chosen = await window.hermesh?.popupMenu(
      [
        { id: "share", label: t("preview.shareTo") },
        { id: "save", label: t("preview.save") },
      ],
      at,
    );
    if (chosen === "save") return save();
    if (chosen === "share") await window.hermesh!.shareHerFile(machine, bot, from, source.sha256, at).catch((e: unknown) => st.show(errorText(e)));
  };
  const mac = document.documentElement.dataset.platform === "mac";
  return (
    <FilePanel name={name} max={max} takesPage={takesPage} onMax={onMax} close={close}>
      <div className="fpv-head drag">
        <div role="tablist" className="pdf-tabs no-drag">
          {tabs.map((tab, i) => {
            const key = pdfKey(tab);
            return (
              <div key={key} className={source === tab ? "selected" : ""}>
                <button type="button" role="tab" aria-selected={source === tab} title={tab.snapshot ?? tab.path} onClick={() => chat.open(tab)}>
                  {pdfName(tab.path)}
                </button>
                <button
                  type="button"
                  aria-label={t("pdf.closeTab", { name: pdfName(tab.path) })}
                  onClick={() => {
                    const rest = tabs.filter((x) => x !== tab);
                    setTabs(rest);
                    if (!rest.length) close();
                    else if (source === tab) setFront(pdfKey(rest[Math.min(i, rest.length - 1)]!));
                  }}
                >
                  <Icon name="x" />
                </button>
              </div>
            );
          })}
        </div>
        {isMarkdown(name) && (
          <button className={`tb no-drag ${code ? "on" : ""}`} aria-label={t("preview.source")} title={code ? t("preview.rendered") : t("preview.source")} aria-pressed={code} onClick={() => setCode(!code)}>
            <Icon name="code" />
          </button>
        )}
        {mac ? (
          <button ref={shareButton} className="tb no-drag" aria-label={t("preview.share")} title={t("preview.share")} onClick={() => void share()}>
            <Icon name="share" />
          </button>
        ) : (
          <button className="tb no-drag" aria-label={t("preview.save")} title={t("preview.save")} onClick={() => void save()}>
            <Icon name="arrowD" />
          </button>
        )}
        <PanelSizeButton max={max} takesPage={takesPage} onMax={onMax} />
        <button className="tb on no-drag" aria-label={t("preview.hidePanel")} title={t("preview.hidePanel")} aria-pressed onClick={close}>
          <Icon name="panelRight" />
        </button>
      </div>
      {officeFormat(name) ? (
        <div className="fpv-body">
          <OfficeJump.Provider value={jump}>
            <BinaryBody key={JSON.stringify([pdfKey(source), jump?.request, jump?.revision])}
              scope={{ bot, rpc: chat.host?.rpc ?? null, session: chat.host?.session ?? "" }}
              path={source.path} snapshot={source.snapshot} name={name} />
          </OfficeJump.Provider>
        </div>
      ) : isPdf(name) ? <PdfFile key={pdfKey(source)} source={source} bot={bot} /> : <TextFile key={pdfKey(source)} source={source} bot={bot} code={code || isText(name)} />}
    </FilePanel>
  );
}

function PdfFile({ source, bot }: { source: PdfSource; bot: string }) {
  const { machine } = useHer();
  const [read, setRead] = useState<Uint8Array | string>();
  useEffect(() => {
    let live = true;
    window.hermesh?.readHerFile(machine.machineId, bot, source.snapshot ?? source.path, source.sha256).then(
      (data) => live && setRead(data),
      (e: unknown) => live && setRead(errorText(e)),
    );
    return () => {
      live = false;
    };
  }, [machine.machineId, bot, source]);
  if (typeof read === "string") return <div className="fpv-msg">{read}</div>;
  if (!read) return <div className="fpv-msg"><span className="mini-spin" /></div>;
  return <PdfView source={source} bytes={read} name={pdfName(source.path)} />;
}

/**
 * Markdown or text, opened where it was last left (on any device) and, as it reads, never moved by another; leaving
 * it (another tab, the panel put away) keeps where it is, unless it was not scrolled at all. Its source, shown
 * instead, keeps nothing.
 */
function TextFile({ source, bot, code }: { source: PdfSource; bot: string; code: boolean }) {
  const chat = usePdf()!;
  const reading = useReading();
  const scroller = useRef<HTMLDivElement>(null);
  const seen = useRef<{ opened: number; top: number; at: number } | null>(null);
  const keep = useRef(() => {});
  keep.current = () => {
    const s = seen.current;
    if (s && Math.abs(s.top - s.opened) >= 2) reading?.leave(source, { at: s.at });
    seen.current = null;
  };
  useEffect(() => () => keep.current(), []);
  // The source, and back: what was read keeps, and the source's own scrolling does not count.
  useEffect(() => {
    if (code) keep.current();
  }, [code]);
  const shown = () => {
    const el = scroller.current;
    if (!el || code) return;
    const place = reading?.placeOf(source);
    el.scrollTop = ((place?.at ?? 0) / END) * (el.scrollHeight - el.clientHeight);
    seen.current = { opened: el.scrollTop, top: el.scrollTop, at: scrolledAt(el) };
    el.onscroll = () => {
      if (seen.current) seen.current = { ...seen.current, top: el.scrollTop, at: scrolledAt(el) };
    };
  };
  const scope = { rpc: chat.host?.rpc ?? null, session: chat.host?.session ?? "", bot };
  return (
    <div className="fpv-body" tabIndex={-1}>
      <TextBody key={String(code)} scope={scope} path={source.path} snapshot={source.snapshot} name={pdfName(source.path)} source={code} scroller={scroller} onShown={shown} />
    </div>
  );
}
