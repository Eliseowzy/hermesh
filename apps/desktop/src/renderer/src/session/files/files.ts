import { createContext, useCallback, useContext, useEffect, useRef, useSyncExternalStore } from "react";
import { FileRefKind, type ResolvedFile } from "@hermesh/proto/session";
import { sessions } from "../../api";
import { createKeyedEntityStore } from "../entityStore";

// A session's files as its replies point at them (docs/session-files.md §3, §6): which of the
// paths a reply writes are files, asked of the session's machine once per reply, a frame's
// worth at a time, and kept in a bounded keyed store with O(1) per-key notifications.

/** The session a conversation shows: whose machine its files are on, and whether that is this Mac. */
export type FilesHome = {
  session: string;
  machine: string;
  local: boolean;
  /** Its machine runs Windows, whose paths begin with a drive. */
  windows: boolean;
  /** On this computer, whose hermeshd says a path outside the folder is outside only when something is there. */
  outsideChecked: boolean;
  online?: boolean;
  machineName?: string;
  /** Another owner's, shared with this one: only the files its conversation shows open (docs/collaboration.md §4.4.6). */
  shared?: boolean;
  /** Its turn runs: pictures outside the folder are kept, and then open to who it is shared with, as it ends. */
  running?: boolean;
};
export const FilesHomeContext = createContext<FilesHome | null>(null);
/** The turn a reply belongs to: its links open the files as that turn left them. */
export const FilesRunContext = createContext("");

/** A file of a session, at a turn ("" for as it is now). */
export type SessionFile = {
  session: string;
  run: string;
  path: string;
  /** A file the owner sent with a prompt, read from its blob on the machine; `path` is its name. */
  blob?: { machine: string; sha: string };
};

/** What the machine said a path is; null while it is asked. */
export type FileInfo = { kind: FileRefKind; path: string; size: bigint; turn: number; folder: string; title: string };

/** A path read as it is now (its turn had no checkpoint yet) is asked again after this long. */
const NOW_FOR = 10_000;

const keyOf = (session: string, run: string, path: string) => `${session}\0${run}\0${path}`;

const fileStore = createKeyedEntityStore<string, FileInfo>({
  maxEntries: 4000,
  ttlMs: (v) => (v.turn === 0 ? NOW_FOR : Infinity),
  retryCooldownMs: NOW_FOR,
  async fetchBatch(group, batch) {
    const [session, run] = group.split("\0") as [string, string];
    const entries = [...batch.entries()];
    const paths = entries.map(([, p]) => p);
    const res = await sessions.resolveFiles({ sessionId: session, runId: run, paths });
    const out = new Map<string, FileInfo>();
    res.files.forEach((f: ResolvedFile, i: number) => {
      const entry = entries[i];
      if (!entry) return;
      out.set(entry[0], {
        kind: f.kind,
        path: f.path,
        size: f.size,
        turn: f.turn,
        folder: res.folder,
        title: f.title ?? "",
      });
    });
    return out;
  },
  onErrorFallback: (_key, path) => ({
    kind: FileRefKind.UNSPECIFIED,
    path,
    size: 0n,
    turn: 0,
    folder: "",
    title: "",
  }),
});

/** What `path` (as a reply wrote it) is in this reply's session and turn; undefined while asked, or outside a session. */
export function useFileInfo(path: string | null): FileInfo | undefined {
  const home = useContext(FilesHomeContext);
  const run = useContext(FilesRunContext);
  const session = home?.session ?? "";
  const key = session && path ? keyOf(session, run, path) : "";
  const waiting = Boolean(home?.shared && home.running);
  const waited = useRef(waiting);
  useEffect(() => {
    // Refused while a shared session's turn ran: asked again now that it ended.
    const had = waited.current && !waiting ? fileStore.get(key) : undefined;
    waited.current = waiting;
    if (had?.kind === FileRefKind.OUTSIDE) fileStore.set(key, had, 0);
    if (session && path) {
      fileStore.request(key, `${session}\0${run}`, path);
    }
  }, [key, session, run, path, waiting]);
  const subscribe = useCallback((l: () => void) => (key ? fileStore.subscribe(key, l) : () => {}), [key]);
  const snapshot = useCallback(() => (key ? fileStore.get(key) : undefined), [key]);
  return useSyncExternalStore(subscribe, snapshot);
}

/** Whether a path that was found is something to open. */
export const opens = (info: FileInfo | undefined) =>
  !info || info.kind === FileRefKind.FILE || info.kind === FileRefKind.FOLDER || info.kind === FileRefKind.UNSPECIFIED;

/** Why a file there does not open: the text's key. */
export const outsideText = (home: FilesHome | null) => (home?.shared ? ("files.notShared" as const) : ("files.outside" as const));

/** The file's name. */
export const baseName = (path: string) => path.replace(/[\\/]+$/, "").split(/[\\/]/).pop() ?? path;

/** Bytes as people read them. */
export function sizeText(n: bigint | number): string {
  const b = Number(n);
  if (b < 1024) return `${b} B`;
  const units = ["KB", "MB", "GB"];
  let v = b / 1024;
  let u = 0;
  while (v >= 1024 && u < units.length - 1) {
    v /= 1024;
    u++;
  }
  return `${v < 10 ? v.toFixed(1) : Math.round(v)} ${units[u]}`;
}

/** A whole file's bytes, a part at a time. */
export async function readAll(f: SessionFile): Promise<{ data: Uint8Array; mime: string; turn: number }> {
  const parts: Uint8Array[] = [];
  let offset = 0n;
  let size = -1n;
  let mime = "";
  let turn = 0;
  while (size < 0n || offset < size) {
    const r = await sessions.readFileBytes({ sessionId: f.session, runId: f.run, path: f.path, offset });
    size = r.size;
    mime ||= r.mimeType;
    turn = r.turn;
    if (r.data.length === 0) break;
    parts.push(r.data);
    offset += BigInt(r.data.length);
  }
  const data = new Uint8Array(parts.reduce((n, p) => n + p.length, 0));
  let at = 0;
  for (const p of parts) {
    data.set(p, at);
    at += p.length;
  }
  return { data, mime, turn };
}
