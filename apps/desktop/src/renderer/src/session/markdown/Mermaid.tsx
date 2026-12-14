import { useContext, useEffect, useRef, useState } from "react";
import { useTranslation } from "react-i18next";
import { Icon } from "../../icons";
import { useStoreRef } from "../../store";
import { CodeBlock } from "../content";
import { openDiagramLightbox } from "../files/ImageLightbox";
import { DraftContext, useContentSession } from "../scope";
import { useRowState } from "../useRowState";
import { DIAGRAM_NODE_CSS } from "./diagramStyle";

function Svg({ svg, onOpen }: { svg: string; onOpen: () => void }) {
  const ref = useRef<HTMLDivElement>(null);
  useEffect(() => {
    const el = ref.current;
    if (!el) return;
    const root = el.shadowRoot ?? el.attachShadow({ mode: "open" });
    // SVG was produced by Mermaid strict mode from bounded, config-free input.
    root.innerHTML = `<style>:host{display:block}svg{display:block;max-width:100%;height:auto;margin:auto}${DIAGRAM_NODE_CSS}</style>${svg}`;
  }, [svg]);
  // A click shows it large (as a reply's picture opens), where it zooms and pans.
  return <div ref={ref} className="md-diagram-svg" onClick={onOpen} />;
}

function currentDiagramTheme(): "light" | "soft" | "dark" | "black" {
  if (!matchMedia("(prefers-color-scheme: dark)").matches) {
    return document.documentElement.dataset.lightStyle === "soft" ? "soft" : "light";
  }
  return document.documentElement.dataset.darkStyle === "black" ? "black" : "dark";
}

export default function MermaidBlock({ text }: { text: string }) {
  const { t } = useTranslation("session");
  const stRef = useStoreRef();
  const draft = useContext(DraftContext);
  // In a conversation, whether it shows its source outlives its row not being drawn (useRowState).
  const scoped = useContentSession() !== "";
  const [theme, setTheme] = useState(currentDiagramTheme);
  const [result, setResult] = useState<{ text: string; theme: string; svg?: string; error?: boolean }>();
  const [source, setSource] = useRowState(scoped ? `mermaid:${hashText(text)}` : undefined, false);
  const [copied, setCopied] = useState(false);
  useEffect(() => {
    const media = matchMedia("(prefers-color-scheme: dark)");
    const update = () => setTheme(currentDiagramTheme());
    media.addEventListener("change", update);
    const mo = new MutationObserver(update);
    mo.observe(document.documentElement, { attributes: true, attributeFilter: ["data-light-style", "data-dark-style"] });
    return () => {
      media.removeEventListener("change", update);
      mo.disconnect();
    };
  }, []);
  useEffect(() => {
    if (draft) return;
    let live = true;
    import("./mermaid-render").then(({ renderDiagram }) => renderDiagram(text, theme))
      .then((svg) => { if (live) setResult({ text, theme, svg }); })
      .catch(() => { if (live) setResult({ text, theme, error: true }); });
    return () => { live = false; };
  }, [text, theme, draft]);
  const current = result?.text === text && result.theme === theme ? result : undefined;
  const copy = () =>
    navigator.clipboard.writeText(text).then(
      () => {
        setCopied(true);
        setTimeout(() => setCopied(false), 1500);
      },
      () => stRef.current.show(t("markdown.copyFailed")),
    );
  const save = () => {
    if (!current?.svg) return;
    const url = URL.createObjectURL(new Blob([current.svg], { type: "image/svg+xml" }));
    const a = document.createElement("a"); a.href = url; a.download = "hermesh-diagram.svg"; a.click();
    setTimeout(() => URL.revokeObjectURL(url), 1000);
  };
  const open = () => {
    if (current?.svg) openDiagramLightbox({ svg: current.svg, name: t("markdown.diagramTitle"), save, copySource: () => void copy() });
  };
  // The tools show under the pointer, as a table's do (docs/image-viewer.md §11).
  const tool = (label: string, icon: string, onClick: () => void, pressed?: boolean) => (
    <button title={label} aria-label={label} aria-pressed={pressed} onClick={onClick}>
      <Icon name={icon} />
    </button>
  );
  return <div className="md-diagram md-wide">
    <div className="md-tools md-diagram-tools"><span>Mermaid</span>
      <span className="md-diagram-acts">
        {tool(t(source ? "markdown.diagram" : "markdown.source"), source ? "eye" : "code", () => setSource(!source), source)}
        {!draft && tool(t("content.copy"), copied ? "check" : "copy", () => void copy())}
        {current?.svg && <>{tool(t("markdown.expand"), "expand", open)}{tool(t("markdown.exportSvg"), "disk", save)}</>}
      </span>
    </div>
    {draft || source || current?.error ? <><CodeBlock lang="mermaid" text={text} />{current?.error && <p className="md-render-note" role="status">{t("markdown.diagramFailed")}</p>}</> : current?.svg ? <Svg svg={current.svg} onOpen={open} /> : <div className="md-diagram-loading" role="status">{t("markdown.rendering")}</div>}
  </div>;
}

/** A short name for a diagram's source (FNV-1a), to keep its state under. */
function hashText(text: string): string {
  let h = 0x811c9dc5;
  for (let i = 0; i < text.length; i++) h = Math.imul(h ^ text.charCodeAt(i), 0x01000193);
  return (h >>> 0).toString(36);
}
