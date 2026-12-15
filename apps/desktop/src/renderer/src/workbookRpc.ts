import type { RpcClient } from "@hermesh/her-client";
import type { SheetOp, XlsxState, XlsxVersion } from "@hermesh/her-protocol";

export type WorkbookSource = { rpc: Pick<RpcClient, "request">; session: string; path: string };
export type WorkbookView = { bytes: Uint8Array; version: XlsxVersion; state: XlsxState };

/** Read one revision. A stale chunk rejects the entire candidate. */
export async function readWorkbook({ rpc, session, path }: WorkbookSource, signal: AbortSignal, previous?: WorkbookView): Promise<WorkbookView> {
  signal.throwIfAborted();
  const state = await rpc.request("xlsx/open", { session_id: session, path });
  const version = { session_id: session, path, epoch: state.epoch, base_revision: state.info.revision };
  signal.throwIfAborted();
  const old = previous?.version;
  if (previous && old && old.session_id === session && old.path === path && old.epoch === version.epoch && old.base_revision === version.base_revision) {
    return { version, state, bytes: previous.bytes };
  }
  if (!Number.isSafeInteger(state.chunk_bytes) || state.chunk_bytes <= 0) throw new Error("Invalid workbook chunk size");
  let bytes: Uint8Array | undefined;
  let offset = 0;
  do {
    signal.throwIfAborted();
    const chunk = await rpc.request("xlsx/reset", { version, offset });
    signal.throwIfAborted();
    if (!Number.isSafeInteger(chunk.size) || chunk.size <= 0 || chunk.size > 1024 ** 3 || (bytes && bytes.length !== chunk.size)) throw new Error("Invalid workbook size");
    const data = atob(chunk.data_base64);
    if (!data.length || data.length > state.chunk_bytes || offset + data.length > chunk.size) throw new Error("Invalid workbook chunk");
    bytes ??= new Uint8Array(chunk.size);
    for (let i = 0; i < data.length; i++) bytes[offset++] = data.charCodeAt(i);
  } while (offset < bytes.length);
  return { bytes, version, state };
}

export function address(row: number, col: number) {
  let letters = "";
  for (let i = col + 1; i > 0; i = Math.floor((i - 1) / 26)) letters = String.fromCharCode(65 + (i - 1) % 26) + letters;
  return letters + (row + 1);
}

export function cellOperation(sheet: string, cell: string, text: string): SheetOp {
  if (text.startsWith("=")) return { op: "set_formula", sheet, cell, formula: text };
  const numeric = /^-?(0|[1-9]\d*)(\.\d+)?$/.test(text) && text.replace(/\D/g, "").length <= 15;
  return { op: "set_value", sheet, cell, value: numeric ? Number(text) : text.startsWith("'") ? text.slice(1) : text };
}
