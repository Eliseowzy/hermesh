import type { XlsxBranch, XlsxEdit } from "@hermesh/her-protocol";
import { openRecord } from "./officeDraft";
import type { WorkbookSource, WorkbookView } from "./workbookRpc";

export type LocalWorkbook = {
  view: WorkbookView;
  branch?: XlsxBranch;
  submitted?: boolean;
};

export function openWorkbookCache(scope: string, { session, path }: WorkbookSource) {
  return openRecord<LocalWorkbook>(["workbook-v1", scope, session, path]);
}

export async function previewChange(current: LocalWorkbook, sheet: number, edit: XlsxEdit, signal: AbortSignal): Promise<LocalWorkbook> {
  const { view, branch } = current;
  const base = view.state.offline_base;
  if (!base || current.submitted) throw new Error("Workbook pending synchronization");
  signal.throwIfAborted();
  const worker = new Worker(new URL("./workbookBranch.worker.ts", import.meta.url), { type: "module" });
  try {
    const bytes = await new Promise<Uint8Array>((resolve, reject) => {
      signal.addEventListener("abort", () => reject(signal.reason), { once: true });
      worker.onerror = e => reject(new Error(e.message));
      worker.onmessage = ({ data }) => data.error ? reject(new Error(data.error)) : resolve(data.bytes);
      worker.postMessage({ bytes: view.bytes, sheet, edit });
    });
    const sheets = view.state.info.sheets?.slice() ?? [];
    if (edit.op === "add_sheet") sheets.splice(edit.at, 0, { name: edit.name, default_width: 64, default_height: 20 });
    if (edit.op === "rename_sheet") sheets[sheet] = { ...sheets[sheet]!, name: edit.name };
    if (edit.op === "delete_sheet") sheets.splice(sheet, 1);
    if (edit.op === "move_sheet") sheets.splice(edit.to, 0, sheets.splice(sheet, 1)[0]!);
    return {
      view: { ...view, state: { ...view.state, info: { ...view.state.info, sheets } }, bytes },
      branch: {
        offline_base: base, base_revision: view.version.base_revision,
        batch_id: branch?.batch_id ?? crypto.randomUUID(),
        edits: [...(branch?.edits ?? []), edit],
      },
    };
  } finally {
    worker.terminate();
  }
}
