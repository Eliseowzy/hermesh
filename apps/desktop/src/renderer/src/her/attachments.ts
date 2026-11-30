
// What the composer attaches to a message (docs/her-server.md §9.1, Files):
// pictures go in the message itself; other files are uploaded by hermeshd
// into the assistant's folder on its machine first (HerSend), and the message
// names where they landed ("Attached files:"). Both are read here by their
// paths on this Mac, which the preload tells (webUtils).

export type Attachment =
  /** `local`: the picture's file on this Mac, when it came from one (a paste has none). */
  | { kind: "image"; path: string; name: string; mime_type: string; data: string; local?: string }
  /** `path`: the file on this Mac. */
  | { kind: "file"; path: string; name: string }
  /** Words pasted that go as a file of their own (pastedText); `path` tells one from another here, it is no file on this Mac. */
  | { kind: "text"; path: string; name: string; text: string };

/** Words pasted longer than this go as a file, not into the box. */
export const PASTE_FILE_OVER = 5000;
/** A file of pasted words no longer than this can be put back into the box as words. */
export const PASTE_TEXT_MAX = 20000;
/** What a file of pasted words is called. */
export const PASTED_NAME = "pasted-text.txt";

/** What a picture may be to go in a message: what models read, and not larger than this. */
const pictures = new Set(["image/png", "image/jpeg", "image/gif", "image/webp"]);
const PICTURE_MAX = 10 * 1024 * 1024;

async function base64(f: Blob): Promise<string> {
  const bytes = new Uint8Array(await f.arrayBuffer());
  let s = "";
  for (let i = 0; i < bytes.length; i += 0x8000) s += String.fromCharCode(...bytes.subarray(i, i + 0x8000));
  return btoa(s);
}

/** Files from a picker, a drop or a paste: pictures read, other files by their path on this Mac (one without a path is left out). */
export async function fromFiles(files: File[]): Promise<Attachment[]> {
  const out: Attachment[] = [];
  for (const f of files) {
    const local = window.hermesh?.pathForFile(f) || undefined;
    if (pictures.has(f.type) && f.size <= PICTURE_MAX) out.push({ kind: "image", path: local ?? `${f.name}:${f.size}:${f.lastModified}`, name: f.name, mime_type: f.type, data: await base64(f), local });
    else if (local) out.push({ kind: "file", path: local, name: f.name });
  }
  return out;
}

/** Files from the system's dialog. */
export function pickFiles(): Promise<Attachment[]> {
  return new Promise((resolve) => {
    const input = document.createElement("input");
    input.type = "file";
    input.multiple = true;
    input.onchange = () => void fromFiles([...(input.files ?? [])]).then(resolve);
    input.click();
  });
}

/**
 * The files a paste carries: a screenshot or a picture copied, or files copied in Finder. None when it pastes as
 * text: an app that copies words (a spreadsheet's cells, a slide's text) adds a picture of them too, which has no
 * file of its own on this Mac.
 */
export function pastedFiles(data: DataTransfer): File[] {
  const files = [...data.files];
  if (data.getData("text/plain").trim() && !files.some((f) => window.hermesh?.pathForFile(f))) return [];
  return files;
}

/** Words pasted that are too long for the box, as a file of them; null for words that paste as words. The same words pasted twice are one file. */
export function pastedText(text: string): Attachment | null {
  if (text.length <= PASTE_FILE_OVER) return null;
  return { kind: "text", path: `pasted:${text.length}:${text.slice(0, 64)}:${text.slice(-64)}`, name: PASTED_NAME, text };
}

/** What a paste attaches, or null when it is only text short enough to paste as text. */
export function pastedAttachments(data: DataTransfer): Promise<Attachment[]> | null {
  const files = pastedFiles(data);
  if (files.length > 0) return fromFiles(files);
  const text = pastedText(data.getData("text/plain"));
  return text ? Promise.resolve([text]) : null;
}

/** The box's words with a file of pasted words put back after them. */
export function withPasted(value: string, text: string): string {
  return value && !value.endsWith("\n") ? `${value}\n${text}` : value + text;
}

/** The list with more added; one already there (the same path) is not added twice. */
export function addAttachments(list: Attachment[], more: Attachment[]): Attachment[] {
  const have = new Set(list.map((a) => a.path));
  return [...list, ...more.filter((a) => !have.has(a.path))];
}
