import type { Event } from "@hermesh/her-protocol";
import assert from "node:assert/strict";
import { test } from "node:test";
import { applyEvents, fromSnapshot } from "@hermesh/her-client";
import { cellMark, commentQuestion, officeEdit, officeEdits, selectionContext } from "./officeAgent.ts";

const details = { epoch: "one", path: "/w/a.docx", revision: 1, edit: 1, revisions: [10], paragraphs: ["12345678"] };

test("Word suggestions stay with their request across multiple calls, failures and later requests", () => {
  const session = { session_id: "s", cwd: "/w", session_file: "/s", model: "p/m", thinking: "off", permission_mode: "manual", context_window: 4096, archived: false } as const;
  const view = fromSnapshot({ session, last_seq: 0, transcript: { items: [] }, usage: { per_model: {} } });
  const events = ["first", 10, 11, "second", 12, 13].map<Event>((v, i) => typeof v === "string"
    ? { seq: i + 1, ts: i, type: "message_completed", message_id: v, message: { role: "user", content: [{ type: "text", text: v }], ts: i } }
    : { seq: i + 1, ts: i, type: "tool_completed", call_id: String(v), result: { call_id: String(v), tool_name: "docx_edit", is_error: v === 12, content: [], ts: i, details: { ...details, revisions: [v] } } });
  const edits = officeEdits(applyEvents(view, events));
  assert.deepEqual(edits.map(e => [e.request, e.ids]), [["first", [10]], ["first", [11]], ["second", [13]]]);
  assert.equal(officeEdit("first", "docx_review", details), undefined);
  assert.equal(officeEdit("first", "docx_edit", { ...details, edit: null }), undefined);
  assert.equal(officeEdit("first", "docx_edit", { ...details, epoch: undefined }), undefined);
});

test("only explicit @AI comments become questions, including formatted runs", () => {
  const content = [{ content: [{ type: "text", text: "＠Ai" }, { type: "text", text: "：核对数据" }] }];
  assert.equal(commentQuestion(content), "核对数据");
  assert.equal(commentQuestion([{ text: "Please @AI" }]), undefined);
  assert.equal(commentQuestion([{ text: "@Aiden" }]), undefined);
  assert.equal(commentQuestion([{ text: "@AI" }]), undefined);
});

test("only edited cells are marked, with bounded addresses and one-based slides", () => {
  const edited = [{ sheet: "FY", cell: "AA42" }];
  const sheet = officeEdit("r", "doc_edit", { ...details, impact: { edited, key_outputs: [{ sheet: "FY", cell: "B1" }] } });
  assert.deepEqual(sheet?.cells, [{ sheet: "FY", cell: "AA42", col: 26, row: 41 }]);
  assert.equal(cellMark("FY", "XFE2"), undefined);
  assert.equal(cellMark("FY", "A0"), undefined);
  assert.deepEqual(officeEdit("r", "deck_edit", { ...details, slides: [{ index: 2 }, { index: 4, status: "deleted" }] })?.slides, [3]);
  const text = selectionContext({ path: "x", revision: 2, text: "a".repeat(5000) });
  assert.equal(JSON.parse(text.split("\n")[1]).text.length, 4000);
});
