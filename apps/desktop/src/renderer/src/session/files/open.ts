import { officeFormat } from "../../../../shared/office.ts";
import { fileOpens, isSessionImage } from "@hermesh/her-client";
import type { MenuItem } from "../../../../shared/bridge";
import { i18n } from "../../../../shared/i18n";
import type { Store } from "../../store";
import { baseName, type FilesHome, type SessionFile } from "./files";
import { openFileInLightbox } from "./ImageLightbox";
import type { ReplyImageItem } from "./images";
import { openInPanel, showFolder } from "./panel";
import { fullPath, isAbsPath } from "./paths";
import { openPlace, placeItems } from "./place";

// Where a session's file opens when clicked (docs/session-files.md §3.2): a picture in the Lightbox,
// what the app does not show in Quick Look, the rest in a tab of the side panel.

const t = i18n.getFixedT(null, "session");

/** Whether a click opens the file in a tab of the side panel. */
const opensInPanel = (path: string, line?: number) => !isSessionImage(path, line) && (Boolean(officeFormat(path)) || fileOpens(path, line) !== "quicklook");

/** Opens a session's file the way its kind and lines say. */
export function openSessionFile(
  st: Store,
  home: FilesHome,
  file: SessionFile,
  at?: { line?: number; endLine?: number; pageTitle?: string; gallery?: ReplyImageItem[] | null },
) {
  if (isSessionImage(file.path, at?.line)) {
    openFileInLightbox(home, file, at?.gallery);
    return;
  }
  if (!opensInPanel(file.path, at?.line)) {
    void window.hermesh?.quickLookSessionFile(file, baseName(file.path)).catch((e: unknown) => st.show(failure(e)));
    return;
  }
  // Office links open the live document. Keep the turn available via the version bar.
  openInPanel(file, at, !home.shared && !!officeFormat(file.path));
}

/** A folder a reply points at: 项目文件, its tree opened to it. */
export function openSessionFolder(home: FilesHome, path: string) {
  showFolder(home.session, path);
}

function failure(e: unknown): string {
  return t("files.failed", { message: e instanceof Error ? e.message : String(e) });
}

/**
 * A file's menu, on a tag and on a tab: open it, find it on this computer, copy where it is, keep a copy.
 * `only`: a folder, or a file that does not open here (outside the session's folder, or not there): no copy to keep.
 */
export async function fileMenu(
  st: Store,
  home: FilesHome,
  file: SessionFile,
  folder: string,
  opts: { open?: () => void; line?: number; only?: "folder" | "outside" | "missing" } = {},
) {
  const full = fullPath(folder, file.path);
  const groups: MenuItem[][] = [
    opts.open ? [{ id: "open", label: t(opts.only === "folder" || opensInPanel(file.path, opts.line) ? "files.openPanel" : "files.open") }] : [],
    opts.only === "missing" ? [] : placeItems(home),
    [{ id: "copyPath", label: t("files.copyPath") }, ...(!isAbsPath(file.path) ? [{ id: "copyRel", label: t("files.copyRelPath") }] : [])],
    opts.only ? [] : [{ id: "save", label: t("files.save") }],
  ];
  const items = groups.filter((g) => g.length > 0).flatMap((g, i) => (i > 0 ? [{ separator: true } as const, ...g] : g));
  const id = await window.hermesh?.popupMenu(items);
  const copy = (text: string) => void navigator.clipboard.writeText(text).then(() => st.show(t("content.copied")));
  if (id === "open") opts.open?.();
  else if (id === "copyPath") copy(opts.line ? `${full}:${opts.line}` : full);
  else if (id === "copyRel") copy(opts.line ? `${file.path}:${opts.line}` : file.path);
  else if (id === "save") saveFile(st, file);
  else openPlace(st, id, file);
}

/** A file sent with a prompt: it is a copy on the machine, at no path of the person's. */
export async function attachmentMenu(st: Store, file: SessionFile, open: () => void, inPanel: boolean) {
  const id = await window.hermesh?.popupMenu([{ id: "open", label: t(inPanel ? "files.openPanel" : "files.open") }, { separator: true }, { id: "save", label: t("files.save") }]);
  if (id === "open") open();
  else if (id === "save") saveFile(st, file);
}

function saveFile(st: Store, file: SessionFile) {
  void window.hermesh?.saveSessionFile(file, baseName(file.path)).then(() => st.show(t("files.saved")), (e: unknown) => st.show(failure(e)));
}
