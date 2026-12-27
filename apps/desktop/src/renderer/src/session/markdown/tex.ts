import type { Processor } from "unified";
import type { Code, Construct, State } from "micromark-util-types";
import type { Extension } from "mdast-util-from-markdown";

declare module "micromark-util-types" {
  interface TokenTypeMap {
    texMath: "texMath";
    texMathData: "texMathData";
    texBlock: "texBlock";
    texBlockData: "texBlockData";
    dollarMath: "dollarMath";
  }
}

const isAsciiAlnum = (code: Code) =>
  code !== null && ((code >= 48 && code <= 57) || (code >= 65 && code <= 90) || (code >= 97 && code <= 122));

const isSpace = (code: Code) =>
  code !== null && (code === -2 || code === -1 || code === 32 || (code > 32 && /\s/.test(String.fromCharCode(code))));

/** Single-line inline math has no TeX comments; escape bare `%` so `\mathbf{99.2%}` renders instead of truncating `}`. */
function escapeUnescapedPercent(tex: string): string {
  if (!tex.includes("%")) return tex;
  return tex.replace(/(\\*)%/g, (_, slashes: string) => (slashes.length % 2 === 0 ? `${slashes}\\%` : `${slashes}%`));
}

/** TeX delimiters `\(…\)` and `\[…\]`, recognized by the Markdown tokenizer so code spans,
 * escaped backslashes and link destinations are never rewritten. */
const texConstruct: Construct = {
  name: "texMath",
  tokenize(effects, ok, nok) {
    let close = 0;
    let size = 0;
    function start(code: Code): ReturnType<State> {
      effects.enter("texMath");
      effects.enter("texMathData");
      effects.consume(code);
      return opening;
    }
    const opening: State = (code) => {
      if (code !== 40 && code !== 91) return nok(code);
      close = code === 40 ? 41 : 93;
      effects.consume(code);
      return content;
    };
    const content: State = (code) => {
      if (code === null || ++size > 5000 || (close === 41 && code < -2)) return nok(code);
      if (code < -2) {
        // micromark needs every line ending in a token of its own: inside a longer one it throws or never returns.
        effects.exit("texMathData");
        effects.enter("lineEnding");
        effects.consume(code);
        effects.exit("lineEnding");
        effects.enter("texMathData");
        return content;
      }
      if (code === 92) {
        effects.consume(code);
        return escape;
      }
      effects.consume(code);
      return content;
    };
    const escape: State = (code) => {
      if (code === close) {
        effects.consume(code);
        effects.exit("texMathData");
        effects.exit("texMath");
        return ok;
      }
      return content(code);
    };
    return start;
  },
};

/** The next line of the same container, as fenced code continues: a lazy line after a quote or list ends the block. */
const nextLine: Construct = {
  partial: true,
  tokenize(effects, ok, nok) {
    return (code) => {
      if (code === null) return nok(code);
      effects.enter("lineEnding");
      effects.consume(code);
      effects.exit("lineEnding");
      return (next) => (this.parser.lazy[this.now().line] ? nok(next) : ok(next));
    };
  },
};

/** `\[` alone on its line opens a block, as `$$` does, so blank lines, `- b` or `=` inside are never read as
 * Markdown. It runs to `\]`, or while that is still being written to the end; text after `\]` is a paragraph. */
const texBlockConstruct: Construct = {
  name: "texBlock",
  concrete: true,
  tokenize(effects, ok, nok) {
    const { interrupt } = this;
    const start: State = (code) => {
      effects.enter("texBlock");
      effects.enter("texBlockData");
      effects.consume(code);
      return opening;
    };
    const opening: State = (code) => {
      if (code !== 91) return nok(code);
      effects.consume(code);
      return openingEnd;
    };
    const openingEnd: State = (code) => {
      if (code === null || code < -2) return interrupt ? ok(code) : content(code);
      if (!isSpace(code)) return nok(code);
      effects.consume(code);
      return openingEnd;
    };
    const content: State = (code) => {
      if (code === null || code < -2) {
        effects.exit("texBlockData");
        return effects.attempt(nextLine, lineStart, end)(code);
      }
      effects.consume(code);
      return code === 92 ? escape : content;
    };
    const lineStart: State = (code) => {
      effects.enter("texBlockData");
      return content(code);
    };
    const escape: State = (code) => {
      if (code === 93) {
        effects.consume(code);
        effects.exit("texBlockData");
        return end;
      }
      if (code !== 92) return content(code);
      effects.consume(code);
      return content;
    };
    const end: State = (code) => {
      effects.exit("texBlock");
      return after(code);
    };
    const after: State = (code) => {
      if (code === null || code < -2) return ok(code);
      if (isSpace(code)) {
        effects.enter("whitespace");
        return space(code);
      }
      effects.enter("paragraph");
      effects.enter("chunkText", { contentType: "text" });
      return rest(code);
    };
    const space: State = (code) => {
      if (isSpace(code)) {
        effects.consume(code);
        return space;
      }
      effects.exit("whitespace");
      return after(code);
    };
    const rest: State = (code) => {
      if (code === null || code < -2) {
        effects.exit("chunkText");
        effects.exit("paragraph");
        return ok(code);
      }
      effects.consume(code);
      return rest;
    };
    return start;
  },
};

/**
 * Pandoc/GitHub-style single-dollar inline math (`$p$`, `$p = 0.8$`, `$1 - (1-p)^k$`):
 * opening `$` cannot follow ASCII alnum or precede space/`$`; closing `$` stays on the same
 * line, cannot follow space, and cannot precede `$` or ASCII alnum — so prices (`$100 and $200`,
 * `$5-$10`) and shell paths (`$HOME/$USER`) stay plain text.
 */
const dollarConstruct: Construct = {
  name: "dollarMath",
  previous(code) {
    if (code === 36) return this.events[this.events.length - 1]?.[1].type === "characterEscape";
    return !isAsciiAlnum(code);
  },
  tokenize(effects, ok, nok) {
    let size = 0;
    let lastSpace = false;
    function start(code: Code): ReturnType<State> {
      effects.enter("dollarMath");
      effects.consume(code);
      return first;
    }
    const first: State = (code) => {
      if (code === null || code < -2 || code === 36 || isSpace(code)) return nok(code);
      if (code === 92) {
        size++;
        effects.consume(code);
        return escape;
      }
      size++;
      effects.consume(code);
      return content;
    };
    const content: State = (code) => {
      if (code === null || code < -2 || ++size > 5000) return nok(code);
      if (code === 92) {
        lastSpace = false;
        effects.consume(code);
        return escape;
      }
      if (code === 36) {
        if (lastSpace) return nok(code);
        effects.consume(code);
        return afterClose;
      }
      lastSpace = isSpace(code);
      effects.consume(code);
      return content;
    };
    const escape: State = (code) => {
      if (code === null || code < -2 || ++size > 5000) return nok(code);
      lastSpace = isSpace(code);
      effects.consume(code);
      return content;
    };
    const afterClose: State = (code) => {
      if (code === 36 || isAsciiAlnum(code)) return nok(code);
      effects.exit("dollarMath");
      return ok(code);
    };
    return start;
  },
};

const extension: Extension = {
  enter: {
    texBlock(token) {
      this.enter({ type: "math", value: "" }, token);
    },
    texMath(token) {
      this.enter({ type: "inlineMath", value: "" }, token);
    },
    dollarMath(token) {
      this.enter({ type: "inlineMath", value: "" }, token);
    },
  },
  exit: {
    texBlock(token) {
      const value = this.sliceSerialize(token).slice(2).replace(/\\\]$/, "").trim();
      const node = this.stack.at(-1);
      if (node?.type === "math") {
        node.value = value;
        node.data = {
          hName: "pre",
          hChildren: [
            {
              type: "element",
              tagName: "code",
              properties: { className: ["language-math", "math-display"] },
              children: [{ type: "text", value }],
            },
          ],
        };
      }
      this.exit(token);
    },
    texMath(token) {
      const raw = this.sliceSerialize(token);
      const display = raw.startsWith("\\[");
      const trimmed = raw.slice(2, -2).trim();
      const value = display ? trimmed : escapeUnescapedPercent(trimmed);
      const node = this.stack.at(-1);
      if (node?.type === "inlineMath") {
        node.value = value;
        node.data = {
          hName: "code",
          hProperties: { className: ["language-math", display ? "math-display" : "math-inline"] },
          hChildren: [{ type: "text", value }],
        };
      }
      this.exit(token);
    },
    dollarMath(token) {
      const raw = this.sliceSerialize(token);
      const value = escapeUnescapedPercent(raw.slice(1, -1));
      const node = this.stack.at(-1);
      if (node?.type === "inlineMath") {
        node.value = value;
        node.data = {
          hName: "code",
          hProperties: { className: ["language-math", "math-inline"] },
          hChildren: [{ type: "text", value }],
        };
      }
      this.exit(token);
    },
  },
};

/** Fast check for lazy-loading KaTeX when a block may contain formulas (without false-loading on `$100 and $200`). */
export function hasMathSyntax(text: string): boolean {
  if (text.includes("$$") || text.includes("\\(") || text.includes("\\[")) return true;
  if ((text.includes("```") || text.includes("~~~")) && /(?:`{3,}|~{3,})\s*math\b/.test(text)) return true;
  if (!text.includes("$")) return false;
  return /\$(?![\s$])(?:\\.|[^$\\\n])+\$(?![A-Za-z0-9$])/.test(text);
}

export function texMath(this: Processor) {
  const data = this.data();
  (data.micromarkExtensions ??= []).push({
    flow: { 92: texBlockConstruct },
    text: { 36: dollarConstruct, 92: texConstruct },
  });
  (data.fromMarkdownExtensions ??= []).push(extension);
}
