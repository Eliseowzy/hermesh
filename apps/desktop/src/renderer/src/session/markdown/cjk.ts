import type { Processor } from "unified";
import type { Code, Construct, State } from "micromark-util-types";

declare module "micromark-util-types" {
  interface TokenTypeMap {
    strikethroughSequenceTemporary: "strikethroughSequenceTemporary";
  }
}

const unicodePunct = /\p{P}|\p{S}/u;
const unicodeSpace = /\s/;

/** 1 = whitespace/EOF, 2 = Unicode punctuation/symbol, 0 = other (matches micromark-util-classify-character). */
function classify(code: Code): 0 | 1 | 2 {
  if (code === null || code < 0 || code === 32) return 1;
  const ch = String.fromCharCode(code);
  if (unicodeSpace.test(ch)) return 1;
  if (unicodePunct.test(ch)) return 2;
  return 0;
}

/** CJK ideographs, kana, hangul, and radicals (scripts without word-separating spaces). */
function isCjk(code: Code): boolean {
  if (code === null || code < 0x1100) return false;
  return (
    (code >= 0x1100 && code <= 0x11ff) ||
    (code >= 0x2e80 && code <= 0x2fdf) ||
    (code >= 0x3040 && code <= 0x31ff) ||
    (code >= 0x3400 && code <= 0x9fff) ||
    (code >= 0xac00 && code <= 0xd7af) ||
    (code >= 0xf900 && code <= 0xfaff) ||
    (code >= 0xff65 && code <= 0xff9f)
  );
}

/** CJK/fullwidth punctuation and curly quotes commonly used inside Chinese/Japanese/Korean prose. */
function isCjkPunct(code: Code): boolean {
  if (code === null || code < 0x2014) return false;
  return (
    code === 0x2014 ||
    code === 0x2026 ||
    (code >= 0x2018 && code <= 0x201f) ||
    (code >= 0x3000 && code <= 0x303f) ||
    (code >= 0xfe10 && code <= 0xfe1f) ||
    (code >= 0xfe30 && code <= 0xfe6f) ||
    (code >= 0xff01 && code <= 0xff64) ||
    (code >= 0xffe0 && code <= 0xffe6)
  );
}

function canOpen(previous: Code, before: 0 | 1 | 2, code: Code, after: 0 | 1 | 2): boolean {
  return !after || (after === 2 && (Boolean(before) || isCjk(previous) || isCjkPunct(code)));
}

function canClose(previous: Code, before: 0 | 1 | 2, code: Code, after: 0 | 1 | 2): boolean {
  return !before || (before === 2 && (Boolean(after) || isCjk(code) || isCjkPunct(previous)));
}

/**
 * CJK-friendly `*` emphasis/strong tokenizer: fixes CommonMark §6.2 rejecting `的**“...”**`
 * and `**“...”**的` because CJK characters are neither whitespace nor punctuation.
 * Underscore `_` stays on CommonMark's strict rule so `foo_bar_baz` never italicizes.
 */
const cjkAttention: Construct = {
  name: "cjkAttention",
  resolveAll(events, context) {
    const base = context.parser.constructs.insideSpan.null?.find((c) => (c as Construct).name === "attention");
    return base?.resolveAll ? base.resolveAll(events, context) : events;
  },
  tokenize(effects, ok) {
    const attentionMarkers = this.parser.constructs.attentionMarkers.null ?? [];
    const previous = this.previous;
    const before = classify(previous);
    const start: State = (code) => {
      effects.enter("attentionSequence");
      return inside(code);
    };
    const inside: State = (code) => {
      if (code === 42) {
        effects.consume(code);
        return inside;
      }
      const token = effects.exit("attentionSequence");
      const after = classify(code);
      token._open =
        canOpen(previous, before, code, after) ||
        (code !== null && attentionMarkers.includes(code) && code !== 42 && code !== 95);
      token._close =
        canClose(previous, before, code, after) ||
        (previous !== null && attentionMarkers.includes(previous) && previous !== 42 && previous !== 95);
      return ok(code);
    };
    return start;
  },
};

/** CJK-friendly `~~` GFM strikethrough tokenizer (matches `{ singleTilde: false }`). */
const cjkStrikethrough: Construct = {
  name: "cjkStrikethrough",
  resolveAll(events, context) {
    const base = context.parser.constructs.insideSpan.null?.find((c) => (c as Construct).name === "strikethrough");
    return base?.resolveAll ? base.resolveAll(events, context) : events;
  },
  tokenize(effects, ok, nok) {
    const previous = this.previous;
    const events = this.events;
    let size = 0;
    const start: State = (code) => {
      if (previous === 126 && events[events.length - 1]?.[1].type !== "characterEscape") return nok(code);
      effects.enter("strikethroughSequenceTemporary");
      return more(code);
    };
    const more: State = (code) => {
      if (code === 126) {
        if (size > 1) return nok(code);
        effects.consume(code);
        size++;
        return more;
      }
      if (size < 2) return nok(code);
      const token = effects.exit("strikethroughSequenceTemporary");
      const before = classify(previous);
      const after = classify(code);
      token._open = canOpen(previous, before, code, after);
      token._close = canClose(previous, before, code, after);
      return ok(code);
    };
    return start;
  },
};

export function cjkFriendly(this: Processor) {
  const data = this.data();
  (data.micromarkExtensions ??= []).push({ text: { 42: cjkAttention, 126: cjkStrikethrough } });
}
