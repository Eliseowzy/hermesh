// Code in the desktop app's colours for the iPhone app: its Shiki and its
// theme, run in JavaScriptCore (Code.swift). Each language is read the first
// time it is shown, through readLanguage, which Swift provides.
import { createHighlighterCoreSync } from "shiki/core";
import { createJavaScriptRegexEngine } from "shiki/engine/javascript";
import { themes } from "../../../desktop/src/renderer/src/session/markdown/theme.ts";

const light = themes.find((t) => t.type === "light");
const dark = themes.find((t) => t.type === "dark");

// The regex target is fixed: left to the engine, Shiki picks by what the
// engine supports, and the same code then colours differently from one
// engine or engine version to the next.
const highlighter = createHighlighterCoreSync({ themes: [light, dark], langs: [], engine: createJavaScriptRegexEngine({ forgiving: true, target: "ES2024" }) });
/** Each language's id by its id and aliases. */
let names;
const loaded = new Set();

function load(name) {
  names ??= JSON.parse(globalThis.readLanguage("index"));
  const id = names[name.toLowerCase()];
  if (id) loadGrammar(id);
  return id;
}

/**
 * Loads a grammar after the ones it embeds: languages, or grammars a
 * language keeps for itself (cpp-macro), which the index doesn't name.
 */
function loadGrammar(id) {
  if (loaded.has(id)) return;
  const grammar = JSON.parse(globalThis.readLanguage(id));
  loaded.add(id);
  for (const dep of grammar.embeddedLangs ?? []) loadGrammar(names[dep.toLowerCase()] ?? dep);
  highlighter.loadLanguageSync(grammar);
}

/**
 * The code's lines as tokens, [text, light colour, dark colour, font style]
 * each, as JSON; null for a language Shiki doesn't know.
 */
export function highlight(code, lang) {
  const id = load(lang);
  if (!id) return null;
  // No time limit, as on the desktop: with one, a slow engine stops part way
  // through a line and the rest of the code is coloured wrongly. Code.swift
  // keeps over-long code plain instead.
  const { tokens } = highlighter.codeToTokens(code, { lang: id, themes: { light: light.name, dark: dark.name }, defaultColor: false, tokenizeTimeLimit: 0 });
  return JSON.stringify(tokens.map((line) => line.map((t) => [t.content, t.htmlStyle?.["--shiki-light"] ?? "", t.htmlStyle?.["--shiki-dark"] ?? "", t.fontStyle ?? 0])));
}
