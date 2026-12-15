import { randomUUID } from "node:crypto";
import fs from "node:fs/promises";
import path from "node:path";
import { officeFormat } from "../shared/office.ts";

type PickFile = (suggestion: string, extension: string) => Promise<string | null>;

// Only the native picker can grant a destination. The page identifies an open editor, never a path.
export async function saveOfficeCopy(targets: Map<string, string>, pick: PickFile, name: unknown, bytes: unknown, id?: unknown, saveAs?: unknown) {
  const format = typeof name === "string" && officeFormat(name);
  if (!format || typeof name !== "string" || !(bytes instanceof Uint8Array) || (id !== undefined && typeof id !== "string")) {
    throw new Error("Invalid Office copy");
  }
  const previous = id ? targets.get(id) : undefined;
  const suggested = previous ?? path.basename(name).replace(/[\\/:*?"<>|]/g, "_");
  const file = previous && !saveAs ? previous : await pick(suggested, format);
  if (!file) return null;
  if (officeFormat(file) !== format) throw new Error(`Expected .${format}`);

  // Finish writing before replacing a user's existing document.
  const temp = path.join(path.dirname(file), `.${randomUUID()}.tmp`);
  try {
    await fs.writeFile(temp, bytes, { flag: "wx", mode: 0o600 });
    await fs.rename(temp, file);
  } catch (error) {
    await fs.rm(temp, { force: true });
    throw error;
  }
  if (id) targets.set(id, file);
  return path.basename(file);
}
