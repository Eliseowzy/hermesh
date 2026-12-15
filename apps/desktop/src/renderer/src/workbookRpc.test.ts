import assert from "node:assert/strict";
import { test } from "node:test";
import { address, cellOperation, readWorkbook, type WorkbookSource } from "./workbookRpc.ts";

function source(...responses: unknown[]): WorkbookSource {
  const rpc = {
    async request(method: string, params: { offset?: number }) {
      assert.equal(method, params.offset === undefined ? "xlsx/open" : "xlsx/reset");
      const response = responses.shift();
      if (response instanceof Error) throw response;
      assert.ok(response, "unexpected RPC");
      return response;
    },
  };
  return { rpc: rpc as WorkbookSource["rpc"], session: "session", path: "file.xlsx" };
}

const open = { epoch: "e", chunk_bytes: 2, info: { revision: 3, dirty: true } };
const first = { size: 3, data_base64: btoa("PK") };
const last = { size: 3, data_base64: btoa("!") };
const signal = new AbortController().signal;

test("a save without edits reuses the bytes but updates the dirty flag", async () => {
  const original = await readWorkbook(source(open, first, last), signal);
  assert.deepEqual(original.bytes, new Uint8Array([80, 75, 33]));
  const saved = await readWorkbook(source({ ...open, info: { revision: 3, dirty: false } }), signal, original);
  assert.equal(saved.bytes, original.bytes);
  assert.equal(saved.state.info.dirty, false);
});

test("changing epoch or revision must stage a complete new workbook", async () => {
  const original = await readWorkbook(source(open, first, last), signal);
  const next = { ...open, info: { revision: 4 } };
  await assert.rejects(readWorkbook(source(next, first, new Error("stale")), signal, original), /stale/);
  await assert.rejects(readWorkbook(source({ ...open, epoch: "other" }, first, { ...last, size: 4 }), signal, original), /size/);
  await assert.rejects(readWorkbook(source(next, first, first), signal, original), /chunk/);
  await assert.rejects(readWorkbook(source(next, { ...first, data_base64: "" }), signal, original), /chunk/);
  await assert.rejects(readWorkbook(source(), AbortSignal.abort(), original), { name: "AbortError" });
  assert.deepEqual(original.bytes, new Uint8Array([80, 75, 33]));
  assert.equal(original.version.base_revision, 3);
});

test("addresses and cell inputs preserve identifiers and quoted formulas", () => {
  assert.equal(address(2, 1), "B3");
  assert.equal(address(1048575, 16383), "XFD1048576");
  for (const [input, value] of [["0012", "0012"], ["1234567890123456", "1234567890123456"], ["'=A1", "=A1"], ["-2.5", -2.5]] as const) {
    assert.deepEqual(cellOperation("Model", "A1", input), { op: "set_value", sheet: "Model", cell: "A1", value });
  }
  assert.deepEqual(cellOperation("Model", "A1", "=B2"), { op: "set_formula", sheet: "Model", cell: "A1", formula: "=B2" });
});
