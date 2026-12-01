import { createContext, useContext } from "react";
import { useTranslation } from "react-i18next";
import { plain, type ReplyQuote } from "@hermesh/her-client";
import { Icon } from "../icons";

// Replying to a message of the conversation, or to a part of one (docs/her-reply.md): from a message's buttons, or
// from words selected in it. The composer shows what the next message replies to; a message that replied shows it
// at the top of its bubble, and a click there brings the message replied to into view.

/** How much of a message a reply quotes, in characters (the core cuts at the same length). */
const MAX = 2000;

/** The reply to the message `ref`: the words `selected` in it, or all of `whole`. */
export function quoteOf(ref: string, own: boolean, whole: string, selected?: string): ReplyQuote {
  const full = whole.trim();
  let text = (selected ?? full).trim();
  let partial = text !== full;
  const chars = Array.from(text);
  if (chars.length > MAX) {
    text = `${chars.slice(0, MAX).join("").trimEnd()}…`;
    partial = true;
  }
  return { ref, own, text, partial };
}

/** A quote's words as a card shows them: without the marks of the Markdown a whole message is quoted in. */
export const quoteText = (text: string) => text.split("\n").map(plain).filter(Boolean).join("\n");

/**
 * What the conversation on screen does for a reply: `start` puts one in the composer, `show` brings the message
 * replied to into view; `name` is the assistant's.
 */
export const Replying = createContext<{ start: (q: ReplyQuote) => void; show: (ref: string, words?: string) => void; name: string } | null>(null);

/** Among a message's buttons: reply to all of it. */
export function ReplyButton({ quote }: { quote: () => ReplyQuote }) {
  const { t } = useTranslation("her");
  const replying = useContext(Replying);
  if (!replying) return null;
  return (
    <button className="tb" aria-label={t("reply.reply")} title={t("reply.reply")} onClick={() => replying.start(quote())}>
      <Icon name="reply" className="sm" />
    </button>
  );
}

/** What a message replies to, at the top of its bubble: who said it and the words. A click brings that message into view. */
export function QuoteCard({ reply }: { reply: ReplyQuote }) {
  const { t } = useTranslation("her");
  const replying = useContext(Replying);
  const who = reply.own ? t("reply.you") : (replying?.name ?? "");
  return (
    <button className="rq" data-testid="her-quote" aria-label={`${who}: ${reply.text}`} onClick={() => replying?.show(reply.ref, reply.partial ? reply.text : undefined)}>
      <span className="rq-t">
        <b>{who}</b>
        <span>{quoteText(reply.text)}</span>
        {reply.note && <span className="rq-n">{reply.note}</span>}
      </span>
    </button>
  );
}
