import { useEffect, useLayoutEffect, useRef, useState, type KeyboardEvent } from "react";
import { createPortal } from "react-dom";
import { useTranslation } from "react-i18next";
import type { ReplyQuote } from "@hermesh/her-client";
import { Icon } from "./icons";
import { quoteOf, quoteText } from "./her/reply";
import "./styles/quoting.css";

// Words selected in a message, replied to or marked with what the owner wants to say about them, and sent with the
// next message (docs/message-select-reply.md), as on the iPhone. Her's conversation and a coding session's page share
// it: selecting with the mouse brings Reply and 标记 over the words; the composer gathers them above its box; words
// marked show marked in their message until the message goes.

/** `side`: of the session's side chat, taken back from it (docs/side-chat.md). */
export type Quote = ReplyQuote & { side?: boolean };

/** The most quotes one message carries (the core's quotesMax). */
export const QUOTES_MAX = 20;

/** One reply with nothing written about it shows as a reply; anything more is a list of marks. */
export const quotesAreMarks = (list: Quote[]) => list.length > 1 || list.some((q) => q.mark || q.note);

/** A message of marks alone may go with no words of the owner's own; a lone reply may not. */
export const sendsAlone = (list: Quote[]) => list.some((q) => q.mark);

/** The list with one more: the same words of the same message are kept once (a reply marked after becomes a mark). */
export function addQuote(list: Quote[], q: Quote): Quote[] {
  const key = (x: Quote) => x.text.split(/\s+/).join(" ");
  const at = list.findIndex((x) => x.ref === q.ref && key(x) === key(q));
  if (at >= 0) return q.mark ? list.map((x, i) => (i === at ? { ...x, mark: true, ...(q.note ? { note: q.note } : { note: undefined }) } : x)) : list;
  return list.length >= QUOTES_MAX ? list : [...list, q];
}

/** A message's own words: its bubble, or a reply's Markdown (`[data-quote-words]`); not what it quotes, nor its buttons. */
const WORDS = ".bub-t, .bbub, .bub, [data-quote-words]";
const NOT_WORDS = ".rq, .mq, .msg-act, .reply-foot, .att-stack, .bq-opts, .copy, .bub-fold";

/** What is selected, when it is words of one message of `root` (`[data-reply-key]`), and where. */
function selected(root: HTMLElement): { quote: Quote; range: Range; x: number; top: number; bottom: number } | null {
  const sel = getSelection();
  if (!sel || sel.isCollapsed || sel.rangeCount === 0) return null;
  const within = (n: Node | null) => (n instanceof Element ? n : n?.parentElement) ?? null;
  const from = within(sel.anchorNode), to = within(sel.focusNode);
  const message = from?.closest<HTMLElement>("[data-reply-key]");
  const words = (el: Element | null) => el?.closest<HTMLElement>(WORDS) ?? null;
  if (!message || !root.contains(message) || message !== to?.closest("[data-reply-key]") || !words(from) || !words(to)) return null;
  if ([from, to].some((el) => el?.closest(NOT_WORDS))) return null;
  const text = sel.toString().trim();
  const range = sel.getRangeAt(0);
  const box = range.getBoundingClientRect(), seen = root.getBoundingClientRect();
  if (!text || box.bottom < seen.top || box.top > seen.bottom) return null;
  const quote = quoteOf(message.dataset.replyKey!, message.dataset.replyOwn !== undefined, words(from)!.innerText, text);
  return { quote, range: range.cloneRange(), x: Math.min(Math.max(box.left + box.width / 2, 60), innerWidth - 60), top: Math.max(box.top, seen.top), bottom: Math.min(box.bottom, seen.bottom) };
}

/** Words kept highlighted while 标记's card is open over them: the document's selection moves into the card's field. */
function holdRange(range: Range | null) {
  if (typeof CSS === "undefined" || !CSS.highlights) return;
  if (range) CSS.highlights.set("hm-pending", new Highlight(range));
  else CSS.highlights.delete("hm-pending");
}

/**
 * Reply and 标记, over words selected in one message of `root` (the conversation's scroller): they show once the
 * selection settles, and go when the selection does, on a scroll, and on a press elsewhere. 标记 opens its card under
 * the words. `canMark` false (a machine that takes no quotes yet): Reply alone.
 */
export function SelectionPill({ root, canMark, onQuote, blocked, onSide, testId = "her-reply-pill" }: {
  root: HTMLElement | null;
  canMark: boolean;
  onQuote: (q: Quote) => void;
  /** Where quotes can't go yet (a machine from before them): Reply and 标记 say why instead. */
  blocked?: () => void;
  /** Asks about the words in the session's side chat, where it can have one. */
  onSide?: (q: Quote) => void;
  testId?: string;
}) {
  const { t } = useTranslation("common");
  const [at, setAt] = useState<ReturnType<typeof selected>>(null);
  const [marking, setMarking] = useState<{ quote: Quote; x: number; y: number } | null>(null);
  const pressed = useRef(false);
  useEffect(() => {
    if (!root) return;
    let frame = 0;
    const look = () => {
      cancelAnimationFrame(frame);
      frame = requestAnimationFrame(() => setAt(pressed.current ? null : selected(root)));
    };
    const down = (e: MouseEvent) => {
      if (e.target instanceof Element && e.target.closest(".reply-pill, .qpop")) return;
      pressed.current = true;
      setAt(null);
    };
    const up = () => {
      pressed.current = false;
      look();
    };
    const hide = () => setAt(null);
    document.addEventListener("mousedown", down, true);
    document.addEventListener("mouseup", up, true);
    document.addEventListener("selectionchange", look);
    root.addEventListener("scroll", hide, { passive: true });
    return () => {
      cancelAnimationFrame(frame);
      document.removeEventListener("mousedown", down, true);
      document.removeEventListener("mouseup", up, true);
      document.removeEventListener("selectionchange", look);
      root.removeEventListener("scroll", hide);
    };
  }, [root]);
  const endMarking = () => {
    holdRange(null);
    setMarking(null);
  };
  return (
    <>
      {at &&
        !marking &&
        createPortal(
          <div className="reply-pill qpill" data-testid={testId} style={{ left: at.x, top: Math.max(at.top - 38, 6) }} onMouseDown={(e) => e.preventDefault()}>
            <button
              data-testid="quote-reply"
              onClick={() => {
                getSelection()?.removeAllRanges();
                setAt(null);
                if (blocked) blocked();
                else onQuote(at.quote);
              }}
            >
              <Icon name="reply" />
              {t("quoting.reply")}
            </button>
            {canMark && (
              <>
                <span className="qpill-sep" aria-hidden="true" />
                <button
                  data-testid="quote-mark"
                  onClick={() => {
                    if (blocked) {
                      getSelection()?.removeAllRanges();
                      setAt(null);
                      return blocked();
                    }
                    holdRange(at.range);
                    getSelection()?.removeAllRanges();
                    setMarking({ quote: at.quote, x: at.x, y: at.bottom + 8 });
                    setAt(null);
                  }}
                >
                  <Icon name="mark" className="qmark-i" />
                  {t("quoting.mark")}
                </button>
              </>
            )}
            {onSide && (
              <>
                <span className="qpill-sep" aria-hidden="true" />
                <button
                  data-testid="quote-side"
                  onClick={() => {
                    getSelection()?.removeAllRanges();
                    setAt(null);
                    onSide(at.quote);
                  }}
                >
                  <Icon name="chat" />
                  {t("quoting.side")}
                </button>
              </>
            )}
          </div>,
          document.body,
        )}
      {marking && (
        <MarkCard
          quote={marking.quote}
          x={marking.x}
          y={marking.y}
          onDone={(note) => {
            endMarking();
            onQuote({ ...marking.quote, mark: true, ...(note && { note }) });
          }}
          onCancel={endMarking}
        />
      )}
    </>
  );
}

/**
 * 标记's card: the words, and a field for what the owner wants to say about them, if anything. Return keeps it
 * (Shift-Return is a new line), Esc and a press elsewhere put it away.
 */
export function MarkCard({ quote, x, y, onDone, onCancel }: { quote: Quote; x: number; y: number; onDone: (note: string) => void; onCancel: () => void }) {
  const { t } = useTranslation("common");
  const [note, setNote] = useState(quote.note ?? "");
  const card = useRef<HTMLDivElement>(null);
  const field = useRef<HTMLTextAreaElement>(null);
  const [place, setPlace] = useState({ left: x, top: y });
  useLayoutEffect(() => {
    const el = card.current;
    if (!el) return;
    // Within the window: under the words when it fits, else over them.
    const r = el.getBoundingClientRect();
    const left = Math.min(Math.max(x - r.width / 2, 12), innerWidth - r.width - 12);
    const top = y + r.height > innerHeight - 12 ? Math.max(12, y - r.height - 52) : y;
    setPlace({ left, top });
  }, [x, y]);
  useEffect(() => {
    field.current?.focus();
    const el = card.current;
    if (!el) return;
    const outside = (e: MouseEvent) => !el.contains(e.target as Node) && onCancel();
    document.addEventListener("mousedown", outside, true);
    return () => document.removeEventListener("mousedown", outside, true);
  }, []);
  const key = (e: KeyboardEvent) => {
    if (e.key === "Escape") return (e.preventDefault(), onCancel());
    if (e.key === "Enter" && !e.shiftKey && !e.nativeEvent.isComposing) return (e.preventDefault(), onDone(note.trim()));
  };
  return createPortal(
    <div className="qpop" ref={card} role="dialog" aria-label={t("quoting.mark")} data-testid="mark-card" style={place}>
      <div className="qpop-words">{quoteText(quote.text)}</div>
      <textarea
        ref={field}
        rows={2}
        value={note}
        placeholder={t("quoting.notePlaceholder")}
        aria-label={t("quoting.notePlaceholder")}
        data-testid="mark-note"
        onChange={(e) => setNote(e.target.value)}
        onKeyDown={key}
      />
      <div className="qpop-act">
        <button className="btn" onClick={onCancel}>
          {t("quoting.cancel")}
        </button>
        <button className="btn primary" data-testid="mark-done" onClick={() => onDone(note.trim())}>
          {t("quoting.done")}
        </button>
      </div>
    </div>,
    document.body,
  );
}

/**
 * What the next message quotes, above the composer's box (docs/message-select-reply.md §4): one reply as the reply
 * bar; marks, or more than one, as a line that opens into their list, each changed by a click or taken away.
 * `replyLabel` heads a lone reply; `who` names whose words each quote has.
 */
export function QuotesTray({ quotes, onChange, replyLabel, who, onFocus }: { quotes: Quote[]; onChange: (q: Quote[]) => void; replyLabel: string; who: (q: Quote) => string; onFocus?: () => void }) {
  const { t } = useTranslation("common");
  const [open, setOpen] = useState(false);
  const [editing, setEditing] = useState<{ i: number; x: number; y: number } | null>(null);
  useEffect(() => {
    if (!quotesAreMarks(quotes)) setOpen(false);
  }, [quotes]);
  if (quotes.length === 0) return null;
  if (!quotesAreMarks(quotes)) {
    const q = quotes[0]!;
    return (
      <div className="cmp-q" data-testid="her-reply-bar">
        <span className="cmp-q-t">
          <b>{replyLabel}</b>
          <span>{quoteText(q.text)}</span>
        </span>
        <button className="cmp-q-x" aria-label={t("quoting.cancelReply")} title={t("quoting.cancelReply")} onClick={() => (onChange([]), onFocus?.())}>
          <Icon name="x" />
        </button>
      </div>
    );
  }
  const last = quotes[quotes.length - 1]!;
  const edit = (i: number, el: HTMLElement) => {
    const r = el.getBoundingClientRect();
    setEditing({ i, x: r.left + r.width / 2, y: r.top - 8 });
  };
  return (
    <>
      {!open ? (
        <button className="qtray-line" data-testid="quote-tray" onClick={() => setOpen(true)}>
          <span className="qtray-t">
            <b>
              <Icon name="mark" className="qmark-i" />
              {t("quoting.count", { count: quotes.length })}
            </b>
            <span>{last.note || `“${quoteText(last.text).replace(/\n/g, " ")}”`}</span>
          </span>
          <Icon name="chevD" className="qtray-up" />
        </button>
      ) : (
        <div className="qtray" data-testid="quote-tray-list">
          <div className="qtray-h">
            <span>{t("quoting.listTitle", { count: quotes.length })}</span>
            <button onClick={() => (setOpen(false), onFocus?.())}>{t("quoting.collapse")}</button>
          </div>
          {quotes.map((q, i) => (
            <div key={`${q.ref}\0${q.text}`} className={`qtray-i ${q.mark ? "mark" : ""}`} data-testid="quote-tray-item">
              <button className="qtray-b" onClick={(e) => edit(i, e.currentTarget)}>
                <span className="qtray-who">{who(q)}</span>
                <span className="qtray-w">“{quoteText(q.text)}”</span>
                {q.note ? <span className="qtray-n">{q.note}</span> : <span className="qtray-add">{t("quoting.addLine")}</span>}
              </button>
              <button className="cmp-q-x" aria-label={t("quoting.remove")} title={t("quoting.remove")} data-testid="quote-remove" onClick={() => onChange(quotes.filter((_, j) => j !== i))}>
                <Icon name="x" />
              </button>
            </div>
          ))}
        </div>
      )}
      {editing && quotes[editing.i] && (
        <MarkCard
          quote={quotes[editing.i]!}
          x={editing.x}
          y={editing.y}
          onDone={(note) => {
            onChange(quotes.map((q, j) => (j === editing.i ? { ...q, mark: true, note: note || undefined } : q)));
            setEditing(null);
          }}
          onCancel={() => setEditing(null)}
        />
      )}
    </>
  );
}

/** Where the words of one message are, as ranges of its text (each line of `words` found once). */
function rangesOf(el: Element, words: string): Range[] {
  const nodes: Text[] = [];
  const walk = document.createTreeWalker(el, NodeFilter.SHOW_TEXT, {
    acceptNode: (n) => (n.parentElement?.closest(NOT_WORDS) || !n.parentElement?.closest(WORDS) ? NodeFilter.FILTER_REJECT : NodeFilter.FILTER_ACCEPT),
  });
  for (let n = walk.nextNode(); n; n = walk.nextNode()) nodes.push(n as Text);
  const starts: number[] = [];
  let all = "";
  for (const n of nodes) {
    starts.push(all.length);
    all += n.data;
  }
  const at = (pos: number): [Text, number] | null => {
    for (let i = nodes.length - 1; i >= 0; i--) if (starts[i]! <= pos) return [nodes[i]!, pos - starts[i]!];
    return null;
  };
  const out: Range[] = [];
  for (const line of words.split("\n").map((l) => l.trim()).filter(Boolean)) {
    const i = all.indexOf(line);
    const a = i >= 0 ? at(i) : null, b = i >= 0 ? at(i + line.length) : null;
    if (!a || !b) continue;
    const r = document.createRange();
    r.setStart(a[0], Math.min(a[1], a[0].length));
    r.setEnd(b[0], Math.min(b[1], b[0].length));
    out.push(r);
  }
  return out;
}

const messageOf = (root: ParentNode, ref: string) => root.querySelector(`[data-reply-key="${CSS.escape(ref)}"]`);

/** One conversation's marked words in the page's one highlight of them: panes beside each other have their own. */
function markWords(was: Range[], now: Range[]): Range[] {
  const all = CSS.highlights.get("hm-mark") ?? new Highlight();
  for (const r of was) all.delete(r);
  for (const r of now) all.add(r);
  if (all.size) CSS.highlights.set("hm-mark", all);
  else CSS.highlights.delete("hm-mark");
  return now;
}

/** Words marked for the next message, underlined in their messages (`root`) while they wait to be sent. */
export function useMarkedWords(root: HTMLElement | null, quotes: Quote[]) {
  const marks = quotes.filter((q) => q.mark);
  const key = marks.map((q) => `${q.ref}\0${q.text}`).join("\n");
  useEffect(() => {
    if (typeof CSS === "undefined" || !CSS.highlights) return;
    if (!root || marks.length === 0) return;
    let frame = 0;
    let painted: Range[] = [];
    const paint = () => {
      const ranges = marks.flatMap((q) => {
        const el = messageOf(root, q.ref);
        return el ? rangesOf(el, q.text) : [];
      });
      painted = markWords(painted, ranges);
    };
    paint();
    // Messages laid out again (streamed, read earlier, scrolled into a list's window): painted again.
    const seen = new MutationObserver(() => {
      cancelAnimationFrame(frame);
      frame = requestAnimationFrame(paint);
    });
    seen.observe(root, { subtree: true, childList: true, characterData: true });
    return () => {
      seen.disconnect();
      cancelAnimationFrame(frame);
      markWords(painted, []);
    };
  }, [root, key]);
}

/** useMarkedWords as an element, for a frame that hands its scroller out (ChatFrame's overlay). */
export function MarkedWords({ root, quotes }: { root: HTMLElement | null; quotes: Quote[] }) {
  useMarkedWords(root, quotes);
  return null;
}

/**
 * The message a sent quote quotes, brought into view in `root`: words selected from it washed a moment, a whole one
 * flashed. False when it is not among the messages read here.
 */
export function showQuoted(root: ParentNode | null, q: Quote): boolean {
  const el = root && messageOf(root, q.ref);
  if (!(el instanceof HTMLElement)) return false;
  if (q.partial) {
    const toggle = el.querySelector<HTMLButtonElement>('.bub-fold[aria-expanded="false"]');
    const body = el.querySelector<HTMLElement>(".bub-t.clamped");
    if (toggle && body) {
      const hidden = rangesOf(el, q.text).some((r) => r.getBoundingClientRect().bottom > body.getBoundingClientRect().bottom + 1);
      if (hidden) toggle.click();
    }
  }
  el.scrollIntoView({ block: "center", behavior: "smooth" });
  if (!q.partial || !flashWords(el, q.text)) {
    el.classList.add("rtn-flash");
    setTimeout(() => el.classList.remove("rtn-flash"), 1500);
  }
  return true;
}

/** Words of a message (`el`) washed a moment, where they are; false when they are not found there. */
export function flashWords(el: Element, words: string): boolean {
  const ranges = typeof CSS !== "undefined" && CSS.highlights ? rangesOf(el, words) : [];
  if (ranges.length === 0) return false;
  CSS.highlights.set("hm-flash", new Highlight(...ranges));
  setTimeout(() => CSS.highlights.delete("hm-flash"), 1600);
  return true;
}
