import { useContext, useEffect, useRef, useState } from "react";
import { useTranslation } from "react-i18next";
import { officeSelectionBlock, wordRequestBlock } from "@hermesh/her-client";
import { OfficeClose, useOfficeChat } from "./OfficeChat";
import { selectionContext, type OfficeSelection, type OfficeEdit } from "./officeAgent";
import "./officeActions.css";

const actions = ["polish", "shorten", "formal", "expand", "continue", "zh", "en", "proofread", "summary"] as const;
export type Question = { id: number; text: string; paragraph?: string };

export function OfficeActions({ session, selected, blocked, question, answered, edit, locate }: {
  session: string; selected: OfficeSelection; blocked: boolean;
  question?: Question; answered?: () => void; edit?: OfficeEdit; locate?: () => void;
}) {
  const chat = useOfficeChat(session);
  const close = useContext(OfficeClose);
  const { t } = useTranslation("session");
  const word = /\.docx$/i.test(selected.path);
  const [open, setOpen] = useState(false);
  const [input, setInput] = useState("");
  const [sending, setSending] = useState(false);
  const [failed, setFailed] = useState(false);
  const bar = useRef<HTMLDivElement>(null);
  const box = useRef<HTMLInputElement>(null);
  const [point, setPoint] = useState<{ left: number; top: number }>();
  const selection = chat?.selection;
  const enabled = chat !== null;
  useEffect(() => {
    if (!selection || blocked) return;
    selection.current = selected;
    return () => { if (selection.current === selected) selection.current = null; };
  }, [selection, selected, blocked]);

  useEffect(() => {
    const root = bar.current?.closest<HTMLElement>(".office-view");
    if (!root) return;
    const key = (e: KeyboardEvent) => {
      if ((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === "j") {
        e.preventDefault();
        e.stopPropagation();
        setOpen(true);
        requestAnimationFrame(() => box.current?.focus());
      }
    };
    const move = (e: PointerEvent) => {
      if (bar.current?.contains(e.target as Node)) return;
      setOpen(false);
      if (!(e.target instanceof Element && e.target.closest(".office-canvas"))) {
        setPoint(undefined);
        return;
      }
      const rect = root.getBoundingClientRect();
      setPoint({ left: Math.min(rect.width - 48, e.clientX - rect.left + 8), top: Math.max(0, e.clientY - rect.top - 38) });
    };
    const clear = () => setPoint(undefined);
    root.addEventListener("keydown", key, true);
    root.addEventListener("pointerup", move, true);
    root.addEventListener("scroll", clear, true);
    return () => {
      root.removeEventListener("keydown", key, true);
      root.removeEventListener("pointerup", move, true);
      root.removeEventListener("scroll", clear, true);
    };
  }, [enabled]);

  const disabled = blocked || !chat?.available || chat.live || sending;
  const submitting = useRef(false);
  async function ask(text: string, action?: typeof actions[number], comment?: Question) {
    if (!chat || disabled || submitting.current || !text.trim()) return;
    submitting.current = true;
    setSending(true);
    setFailed(false);
    const context = selectionContext(comment ? { path: selected.path, revision: selected.revision, paragraph: comment.paragraph, comment: comment.id } : selected);
    const instructions = comment ? "Reply in the original thread with reply_comment. Suggest any necessary changes only in the commented paragraphs."
      : action === "summary" ? "Use add_comment for the summary. Leave the body unchanged."
      : action === "continue" ? "Suggest inserting new paragraphs after the selection. Leave existing text unchanged."
      : "Suggest changes only to the selection, or the current paragraph if collapsed.";
    const message = { type: "text" as const, text: selected.path.split(/[\\/]/).pop() + " · " + text.trim() };
    const ok = await chat.op({ type: "prompt", commands: false, id: crypto.randomUUID(), input: word
      ? [message, wordRequestBlock(context + "\nUse docx_edit in suggest mode. Never accept your revisions. " + instructions)]
      : [message, officeSelectionBlock(context + "\nLimit edits to the requested target. Leave the original file unsaved.")] });
    submitting.current = false;
    setSending(false);
    setFailed(!ok);
    if (ok) { setOpen(false); setInput(""); setPoint(undefined); }
  }

  useEffect(() => {
    if (!question || disabled || submitting.current) return;
    answered?.();
    void ask(question.text, undefined, question);
  });

  if (!chat) return null;
  const go = (request?: string) => {
    close?.();
    if (request) chat.reveal.current?.(request);
  };
  const quote = () => {
    const shape = selected.target && selected.target.kind !== "slide" ? selected.target.shapeId : "";
    const offsets = selected.target?.kind === "text" ? [selected.target.storyId, selected.target.anchor, selected.target.focus].join(":") : "";
    const location = selected.sheet ? [selected.sheet, selected.range].filter(Boolean).join("!")
      : selected.slide ? ["#" + selected.slide, shape, offsets].filter(Boolean).join(" · ") : selected.paragraph;
    chat.quote([selected.path, "v" + selected.revision, location, selected.text?.slice(0, 4000)].filter(Boolean).join(" · "));
    go();
  };
  return <div className="office-ai" ref={bar} onKeyDown={e => {
    e.stopPropagation();
    if (e.key === "Escape") { setOpen(false); setPoint(undefined); }
  }}>
    <button type="button" aria-expanded={open} onClick={() => setOpen(!open)}>✦ AI · ⌘J</button>
    <button disabled={blocked} onClick={quote}>{t("officeAi.quote")}</button>
    {edit && <>
      <button onClick={() => go(edit.request)}>{t("officeAi.chat")}</button>
      {locate && <button onClick={locate}>{t("officeAi.show")} · v{edit.revision}</button>}
    </>}
    {chat.approval && <button onClick={() => go()}>{t("officeAi.approval")}</button>}
    {(sending || chat.live) && <span role="status" className="shimmer">{t("officeAi.working")}</span>}
    {chat.live && <button onClick={() => void chat.op({ type: "interrupt" })}>{t("officeAi.stop")}</button>}
    {failed && <span role="alert">{t("officeAi.failed")}</span>}
    {point && !open && (word ? !!selected.text : !!selected.target && selected.target.kind !== "slide") &&
      <button className="office-spark" style={point} aria-label={t("officeAi.ask")} onPointerDown={e => e.preventDefault()} onClick={() => setOpen(true)}>✦</button>}
    {open && <form className={point ? "office-floating" : undefined} style={point ? {
      left: `clamp(0px, ${point.left}px, 100% - min(380px, 96%))`, top: `min(${point.top}px, 50%)`,
    } : undefined} onSubmit={e => { e.preventDefault(); void ask(input); }}>
      {word && actions.map(action => <button type="button" key={action} disabled={disabled} onClick={() => void ask(t(`officeAi.${action}`), action)}>{t(`officeAi.${action}`)}</button>)}
      <input ref={box} autoFocus value={input} onChange={e => setInput(e.target.value)} placeholder={t("officeAi.ask")} aria-label={t("officeAi.ask")} />
      <button disabled={disabled || !input.trim()}>{t("officeAi.send")}</button>
    </form>}
  </div>;
}
