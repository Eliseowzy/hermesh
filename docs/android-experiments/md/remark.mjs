// The desktop app's parser family (remark = micromark + mdast), with GFM, printed in the same tree format.
import { readFileSync, writeFileSync } from "node:fs";
import { createRequire } from "node:module";
import { pathToFileURL } from "node:url";
const desktop = "~/CodeSpace/hermesh/apps/desktop/index.js";
const r1 = createRequire(desktop); const imp = (req, id) => import(pathToFileURL(req.resolve(id)).href);
const rm = createRequire(r1.resolve("react-markdown"));
const { unified } = await imp(rm, "unified"); const remarkParse = (await imp(r1, "remark-parse")).default; const remarkGfm = (await imp(r1, "remark-gfm")).default;
const proc = unified().use(remarkParse).use(remarkGfm);
const esc = (s) => '"' + String(s ?? "").replace(/[\\"]/g, (c) => "\\" + c).replace(/\n/g, "\\n").replace(/\r/g, "\\r").replace(/\t/g, "\\t").replace(/[\x00-\x1f]/g, (c) => "\\u" + c.charCodeAt(0).toString(16).padStart(4, "0")) + '"';
const FLOW = new Set(["root", "blockquote", "listItem", "footnoteDefinition"]);
function kids(n, list) { const c = list ?? n.children; return c && c.length ? "(" + c.map((x) => dump(x, n)).filter(Boolean).join(",") + ")" : ""; }
function dump(n, parent) {
  switch (n.type) {
    case "root": return "document" + kids(n);
    case "heading": return `heading[${n.depth}]` + kids(n);
    case "paragraph": return "paragraph" + kids(n);
    case "blockquote": return "block_quote" + kids(n);
    case "list": return (n.ordered ? `list[o,${n.start ?? 1}]` : "list[b]") + kids(n);
    case "listItem": return (n.checked === true || n.checked === false ? `tasklist[${n.checked ? 1 : 0}]` : "item") + kids(n);
    case "code": return `code_block[${esc((n.lang ?? ""))},${esc(n.value === "" ? "" : n.value + "\n")}]`;
    case "html": return (FLOW.has(parent.type) ? "html_block" : "html_inline") + `[${esc(n.value + (FLOW.has(parent.type) ? "\n" : ""))}]`;
    case "thematicBreak": return "thematic_break";
    case "text": return n.value.split("\n").map((t) => (t === "" ? "" : `text[${esc(t)}]`)).join(",softbreak,").replace(/^,|,$/g, "").replace(/,,/g, ",");
    case "break": return "linebreak";
    case "inlineCode": return `code[${esc(n.value)}]`;
    case "emphasis": return "emph" + kids(n);
    case "strong": return "strong" + kids(n);
    case "delete": return "strikethrough" + kids(n);
    case "link": return `link[${esc(n.url)}]` + kids(n);
    case "image": return `image[${esc(n.url)}]` + (n.alt ? `(text[${esc(n.alt)}])` : "");
    case "table": { const w = n.children[0].children.length; return `table[${(n.align ?? []).map((a) => (a ? a[0] : "-")).join("")}](` + n.children.map((r, i) => (i ? "table_row" : "table_header") + "(" + [...r.children.slice(0, w).map((c) => dump(c, r)), ...Array(Math.max(0, w - r.children.length)).fill("table_cell")].join(",") + ")").join(",") + ")"; }
    case "tableCell": return "table_cell" + kids(n);
    case "footnoteReference": return "footnote_reference";
    case "footnoteDefinition": return "footnote_definition" + kids(n);
    case "definition": return "";
    case "linkReference": { const d = defs.get(n.identifier); return d === undefined ? `?linkReference` + kids(n) : `link[${esc(d)}]` + kids(n); }
    case "imageReference": { const d = defs.get(n.identifier); return d === undefined ? `?imageReference` : `image[${esc(d)}]`; }
    default: return `?${n.type}` + kids(n);
  }
}
let defs = new Map();
function collect(n) { if (n.type === "definition" && !defs.has(n.identifier)) defs.set(n.identifier, n.url); for (const c of n.children ?? []) collect(c); }
const buf = readFileSync("corpus.in"); let p = 0; const out = [];
while (p < buf.length) { let q = buf.indexOf(10, p); const n = parseInt(buf.subarray(p + 4, q).toString(), 10); const s = buf.subarray(q + 1, q + 1 + n).toString("utf8"); p = q + 1 + n + 1; const tree = proc.parse(s); defs = new Map(); collect(tree); out.push(dump(tree)); }
writeFileSync("out.remark.txt", out.join("\n") + "\n"); console.log("remark", out.length);
