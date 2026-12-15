import { openStructureReplica } from "@betteroffice/xlsx/structure";
import type { XlsxEdit } from "@hermesh/her-protocol";

interface Preview {
  bytes: Uint8Array;
  sheet: number;
  edit: XlsxEdit;
}

self.onmessage = async ({ data }: MessageEvent<Preview>) => {
  const { bytes, sheet, edit } = data;
  try {
    // This replica only renders a preview. The Host assigns identities from the durable branch.
    const replica = await openStructureReplica(bytes, 1n);
    try {
      if (edit.op === "structure") {
        const { kind, at, count } = edit.change;
        const axis = kind.endsWith("rows") ? "Row" as const : "Column" as const;
        const tracks = { axis, at: at - 1, count };
        replica.edit(sheet, kind.startsWith("insert") ? { Insert: tracks } : { Delete: tracks });
      } else if (edit.op === "add_sheet") {
        replica.edit(edit.at, { AddSheet: { name: edit.name } });
      } else if (edit.op === "rename_sheet") {
        replica.edit(sheet, { RenameSheet: { name: edit.name } });
      } else if (edit.op === "delete_sheet") {
        replica.edit(sheet, "DeleteSheet");
      } else if (edit.op === "move_sheet") {
        replica.edit(sheet, { MoveSheet: { to: edit.to } });
      } else {
        const match = /^([A-Z]+)([1-9]\d*)$/.exec(edit.cell);
        if (!match) throw new Error("Invalid cell");
        const col = [...match[1]!].reduce((n, ch) => n * 26 + ch.charCodeAt(0) - 64, 0) - 1;
        const row = Number(match[2]) - 1;
        replica.edit(sheet, { Input: { at: { row, col }, input: edit.input } });
      }
      const saved = replica.save();
      self.postMessage({ bytes: saved }, { transfer: [saved.buffer] });
    } finally {
      replica.dispose();
    }
  } catch (error) {
    self.postMessage({ error: String(error) });
  }
};
