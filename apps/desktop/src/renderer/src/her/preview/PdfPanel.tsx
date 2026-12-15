import { useEffect, useState } from "react";
import { useTranslation } from "react-i18next";
import { useHer } from "../context";
import { Icon } from "../../icons";
import { usePdf } from "../../PdfChat";
import { pdfKey, pdfName, type PdfSource } from "../../pdfContext";
import { errorText, useStore } from "../../store";
import { PdfView } from "./PdfView";

export function PdfPanel({ bot, close }: { bot: string; close: () => void }) {
  const chat = usePdf()!;
  const { machine, tabs, front, setFront, setTabs } = chat;
  const source = tabs.find(t => pdfKey(t) === front) ?? tabs[0];
  const { t } = useTranslation("her");
  const st = useStore();
  if (!source) return null;
  const name = pdfName(source.path);
  const save = async () => {
    try {
      await window.hermesh!.saveHerFile(machine, bot, source.snapshot ?? source.path, source.sha256);
      st.show(t("files.saved", { name }));
    } catch (e) { st.show(errorText(e)); }
  };
  return <aside className="her-panel pdf-panel" aria-label={name} onKeyDown={e => {
    if (e.key === "Escape" && !e.defaultPrevented) close();
  }}>
    <div className="fpv-head drag">
      <div role="tablist" className="pdf-tabs no-drag">
        {tabs.map((tab, i) => {
          const key = pdfKey(tab);
          return <div key={key} className={source === tab ? "selected" : ""}>
            <button type="button" role="tab" aria-selected={source === tab} title={tab.snapshot ?? tab.path} onClick={() => chat.open(tab)}>{pdfName(tab.path)}</button>
            <button type="button" aria-label={t("pdf.closeTab", { name: pdfName(tab.path) })} onClick={() => {
              const rest = tabs.filter(x => x !== tab);
              setTabs(rest);
              if (!rest.length) close();
              else if (source === tab) setFront(pdfKey(rest[Math.min(i, rest.length - 1)]!));
            }}><Icon name="x" /></button>
          </div>;
        })}
      </div>
      <button className="tb no-drag" aria-label={t("preview.save")} title={t("preview.save")} onClick={() => void save()}><Icon name="arrowD" /></button>
      <button className="tb no-drag" aria-label={t("preview.close")} title={t("preview.close")} onClick={close}><Icon name="x" /></button>
    </div>
    <PdfFile key={pdfKey(source)} source={source} bot={bot} />
  </aside>;
}

function PdfFile({ source, bot }: { source: PdfSource; bot: string }) {
  const { machine } = useHer();
  const [read, setRead] = useState<Uint8Array | string>();
  useEffect(() => {
    let live = true;
    window.hermesh?.readHerFile(machine.machineId, bot, source.snapshot ?? source.path, source.sha256)
      .then(data => live && setRead(data), (e: unknown) => live && setRead(errorText(e)));
    return () => { live = false; };
  }, [machine.machineId, bot, source]);
  if (typeof read === "string") return <div className="fpv-msg">{read}</div>;
  if (!read) return <div className="fpv-msg"><span className="mini-spin" /></div>;
  return <PdfView source={source} bytes={read} name={pdfName(source.path)} />;
}
