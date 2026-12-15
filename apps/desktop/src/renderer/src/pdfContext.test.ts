import { test } from "node:test";
import assert from "node:assert/strict";
import { bands, citation, keepOriginal, paragraphs, pdfKey, splitPdf, translations, withPdf, type PdfPart } from "./pdfContext.ts";

const source = { path: "files/a.pdf", snapshot: "/sent/hash/a.pdf", doc_id: "0123456789abcdef", page: 2 };
const part: PdfPart = { quote: { ...source, text: "a\nb", comment: "explain", to_page: 3, anchors: [{ kind: "page", page: 2 }, { kind: "page", page: 3 }] } };

test("mixed PDF quotes preserve page spans, notes and exact snapshot, and image indexes skip regular pictures", () => {
  const viewing = { ...source, pages: 8 };
  const message = withPdf("compare", [part, { ...part, png: "png" }, { ...part, png: "png2" }], viewing, 1);
  const result = splitPdf(message);
  assert.equal(result.text, "compare");
  assert.equal(message.includes("png2"), false);
  assert.deepEqual(result.quotes[0], part.quote);
  assert.deepEqual(result.quotes.map(q => q.image), [undefined, 2, 3]);
  assert.deepEqual(result.viewing, viewing);
  assert.notEqual(pdfKey(source), pdfKey({ ...source, snapshot: "/sent/other/a.pdf" }));
  assert.notEqual(pdfKey(source), pdfKey({ ...source, run: "old" }));
});

test("only the PDF record is hidden, also when sending a quote alone", () => {
  assert.equal(withPdf("text", []), "text");
  assert.equal(splitPdf(withPdf("", [part])).text, "");
  const cut = withPdf("text", [part]).slice(0, -4);
  assert.equal(splitPdf(cut).text, cut);
  const invalid = withPdf("text", [part]).replace('"page":2', '"page":null');
  assert.equal(splitPdf(invalid).text, invalid);
  for (const broken of [{ comment: {} }, { anchors: [] }, { to_page: -2 }, { image: -1 }]) {
    const record = withPdf("text", [{ quote: { ...part.quote, ...broken } as PdfPart["quote"] }]);
    assert.equal(splitPdf(record).text, record);
  }
});

test("PDF citations are internal references, not file paths or URL redirects", () => {
  assert.deepEqual(citation("herdoc:0123456789abcdef#p12.b0"), { id: source.doc_id, target: "p12.b0" });
  assert.equal(citation("herdoc:0123456789abcdef#p1")?.target, "p1");
  for (const bad of ["herdoc:/tmp/a.pdf#p1", "herdoc:0123456789abcdef#p0", "herdoc:0123456789abcdef#p3.b4?x", "https://example.org"]) assert.equal(citation(bad), null);
});

test("paragraphs follow the text layer, group wrapped lines and separate distant columns", () => {
  const item = (str: string, x: number, y: number) => ({ str, transform: [10, 0, 0, 10, x, y], width: 30, height: 10 });
  const parts = paragraphs([item("first", 30, 200), item("line", 64, 200), item("wraps", 30, 188), item("next", 300, 188)]);
  assert.deepEqual(parts.map(p => p.text), ["first line wraps", "next"]);
  assert.equal(bands(parts[0]!.rects).length, 2);
  assert.equal(bands(parts.flatMap(p => p.rects)).length, 3);
  assert.deepEqual(paragraphs([]), []);
});

test("numbers and existing target text survive translation in their original positions", () => {
  assert.equal(keepOriginal("42.5%", "de"), true);
  assert.equal(keepOriginal("收入增长 10%", "zh-CN"), true);
  assert.equal(keepOriginal("売上の変化", "zh-CN"), false);
  assert.equal(keepOriginal("売上の変化", "ja"), true);
  assert.equal(keepOriginal("매출", "ko"), true);
  assert.equal(keepOriginal("Wachstum", "en"), false);
});

test("translations must map one nonempty string to each paragraph", () => {
  assert.deepEqual(translations('```json\n["甲","乙"]\n```', 2), ["甲", "乙"]);
  assert.equal(translations('["甲"]', 2), null);
  assert.equal(translations('["甲",null]', 2), null);
  assert.equal(translations("no", 1), null);
});
