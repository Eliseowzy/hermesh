import { useEffect, useState } from "react";
import { useTranslation } from "react-i18next";
import { local } from "../../api";
import { callResult, jsonBytes } from "../adapter";
import { usePdf } from "../../PdfChat";
import { errorText } from "../../store";
import { keepOriginal, paragraphs, translations, type Paragraph } from "../../pdfContext";
import type { pdfjs } from "./pdf";

export async function readParagraphs(pdf: pdfjs.PDFDocumentProxy, page: number) {
  const content = await (await pdf.getPage(page)).getTextContent();
  return paragraphs(content.items.filter(x => "str" in x));
}

type Translated = { original: Paragraph; text: string };
export function PdfTranslation({ pdf, page, split, toggle, focus, go }: {
  pdf: pdfjs.PDFDocumentProxy; page: number; split: boolean; toggle: () => void;
  focus: (part: Paragraph) => void; go: (page: number) => void;
}) {
  const { t } = useTranslation("her");
  const [cache] = useState(() => new Map<string, Translated[]>());
  return <div className="pdf-translation">
    <header>
      <button type="button" disabled={page <= 1} onClick={() => go(page - 1)} aria-label={t("pdf.prev")}>‹</button>
      <span>{t("pdf.at", { page })}</span>
      <button type="button" disabled={page >= pdf.numPages} onClick={() => go(page + 1)} aria-label={t("pdf.next")}>›</button>
      <button type="button" onClick={toggle}>{split ? t("pdf.translated") : t("pdf.split")}</button>
    </header>
    {[page, page + 1, page - 1].filter(n => n > 0 && n <= pdf.numPages).map(n =>
      <Page key={n} pdf={pdf} page={n} cache={cache} active={n === page} focus={focus} />
    )}
  </div>;
}

// Keep an in-flight adjacent page when the reader turns to it. Leaving this
// three-page window cancels unfinished requests. Only the active page renders.
function Page({ pdf, page, cache, active, focus }: {
  pdf: pdfjs.PDFDocumentProxy; page: number; cache: Map<string, Translated[]>;
  active: boolean; focus: (part: Paragraph) => void;
}) {
  const chat = usePdf()!;
  const { t, i18n } = useTranslation("her");
  const language = i18n.language;
  const [delay] = useState(active ? 350 : 900);
  const [items, setItems] = useState<Translated[]>([]);
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const [retry, setRetry] = useState(0);
  useEffect(() => {
    const key = language + page;
    const old = cache.get(key);
    setItems(old ?? []);
    setError("");
    setBusy(!old);
    if (old) return;
    const abort = new AbortController();
    const translate = async () => {
      const parts = await readParagraphs(pdf, page);
      const done: Translated[] = [];
      while (parts.length && !abort.signal.aborted) {
        const batch = [parts.shift()!];
        let n = batch[0]!.text.length;
        while (batch.length < 12 && parts.length && n + parts[0]!.text.length < 2400) {
          n += parts[0]!.text.length;
          batch.push(parts.shift()!);
        }
        const pending = batch.filter(p => !keepOriginal(p.text, language));
        if (!pending.length) {
          done.push(...batch.map(original => ({ original, text: original.text })));
          setItems([...done]);
          continue;
        }
        const params = { language, paragraphs: pending.map(p => p.text) };
        const response = await local.herCall({ machineId: chat.machine, call: { request: { method: "pdf/translate", params: jsonBytes(params) } } }, { signal: abort.signal });
        if (abort.signal.aborted) return;
        const result = callResult(response.response);
        if ("error" in result) throw new Error(result.error.message);
        const texts = translations((result.result as { text: string }).text, pending.length);
        if (!texts) throw new Error(t("pdf.badTranslation"));
        const translated = new Map(pending.map((part, i) => [part, texts[i]!]));
        done.push(...batch.map(original => ({ original, text: translated.get(original) ?? original.text })));
        setItems([...done]);
      }
      if (!abort.signal.aborted) cache.set(key, done);
    };
    const timer = setTimeout(() => {
      void translate().catch((e: unknown) => {
        if (!abort.signal.aborted) setError(errorText(e));
      }).finally(() => { if (!abort.signal.aborted) setBusy(false); });
    }, delay);
    return () => { clearTimeout(timer); abort.abort(); };
  }, [pdf, page, language, retry, chat.machine, cache, t, delay]);
  if (!active) return null;
  return <div className="pdf-paragraphs" key={page}>
    {items.map((p, i) => <button type="button" key={i} title={p.original.text} onClick={() => focus(p.original)}>{p.text}</button>)}
    {busy && <span role="status">{t("pdf.translating")}</span>}
    {error && <div role="alert">{error} <button className="link" onClick={() => setRetry(n => n + 1)}>{t("pdf.retry")}</button></div>}
    {!busy && !error && !items.length && <span>{t("pdf.scanned")}</span>}
  </div>;
}
