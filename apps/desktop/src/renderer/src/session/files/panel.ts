import { useSyncExternalStore } from "react";
import { fileView } from "@hermesh/her-client";
import type { ListFilesResponse, ReadFileResponse } from "@hermesh/proto/session";
import { sessions } from "../../api";
import { createKeyedSingleflight } from "../singleflight";
import { baseName, type SessionFile } from "./files";

// The side panel's tabs (docs/session-files.md §3.4), by session: each
// tab a kind, and the folders of the tree, the folder as it is now. Kept outside the components, so a
// panel that is closed, or a session left for another, finds them as they were.

/** Lines to bring into view and mark; `seq` grows each time, so the same lines again still move there. */
export type Target = { line: number; endLine?: number; seq: number };

/**
 * What a tab shows. "files": a file at a turn ("" for as it is now), the tree beside it or not; with no
 * path, the tree alone (项目文件). "page": a .html running. "changes": workspace / per-turn file changes.
 * "side": the session's side chat (docs/side-chat.md).
 */
export type TabKind = "files" | "page" | "attachment" | "changes" | "side";
export type ChangesScope = "turn" | "all";

export type Tab = {
  /** Its own, for as long as it is open: a files tab goes from file to file. */
  key: string;
  kind: TabKind;
  file: SessionFile;
  name: string;
  /** The running HTML page's document `<title>`, once reported; empty falls back to `name` without `.html`. */
  pageTitle: string;
  /** How it read, once it did; or why it did not. */
  read: { res: ReadFileResponse } | { error: unknown } | null;
  target: Target | null;
  /** Markdown and SVG: as they look, not their source. */
  preview: boolean;
  /** The turn of the reply it was opened from ("" from the tree): where "Show Version at Reply" goes back to. */
  replyRun: string;
  /** The tree beside the file (a files tab or a changes single-file diff tab). */
  tree: boolean;
  /** Bumped on manual refresh so in-flight reads don't overwrite newer ones and views remount cleanly. */
  reload: number;
  /** An attachment's size, as sent. */
  size?: bigint;
  /** For `kind === "changes"`: whether viewing a single turn's changes or cumulative workspace changes. */
  changesScope?: ChangesScope;
  /** For `kind === "changes"`: the selected turn ordinal (`runOrdinal`). */
  changesTurn?: number;
  /** For `kind === "changes"`: empty shows the grouped directory list; non-empty shows that file's diff. */
  changesPath?: string;
};

/** A folder of the tree: its entries once read. */
export type Dir = { list: ListFilesResponse | null; error: unknown };

export type Panel = {
  session: string;
  open: boolean;
  /** Taking the window but the side bar. */
  max: boolean;
  tabs: Tab[];
  active: string | null;
  expanded: Set<string>;
  dirs: Map<string, Dir>;
  /** True when folders changed or focus returned while the panel was hidden, so reopening refreshes lazily. */
  staleTree?: boolean;
  rev: number;
};

const panels = new Map<string, Panel>();
const listeners = new Set<() => void>();
let seq = 0;
let tabs = 0;

const same = (a: SessionFile, b: SessionFile) => a.run === b.run && a.path === b.path;
const kindOf = (path: string): TabKind => (fileView(path) === "page" ? "page" : "files");

function changed(p: Panel) {
  p.rev++;
  for (const l of listeners) l();
}

export function panelOf(session: string): Panel {
  let p = panels.get(session);
  if (!p) {
    p = { session, open: false, max: false, tabs: [], active: null, expanded: new Set(), dirs: new Map(), rev: 0 };
    panels.set(session, p);
  }
  return p;
}

export function usePanel(session: string): Panel {
  const p = panelOf(session);
  useSyncExternalStore(
    (l) => (listeners.add(l), () => listeners.delete(l)),
    () => p.rev,
  );
  return p;
}

/** Subscribes only to whether a session's side panel is open, keeping SessionPage quiet while tabs or folders change. */
export function usePanelOpen(session: string): boolean {
  return useSyncExternalStore(
    (l) => (listeners.add(l), () => listeners.delete(l)),
    () => (session ? panelOf(session).open : false),
  );
}

/** Which of these sessions have their side panel open, and which of those enlarged; for the window's one place at the right (split/useSide.ts). */
export function useOpenPanels(sessions: readonly string[]): { open: string[]; max: string[] } {
  const now = useSyncExternalStore(
    (l) => (listeners.add(l), () => listeners.delete(l)),
    () => sessions.map((s) => (panelOf(s).open ? (panelOf(s).max ? "2" : "1") : "0")).join(""),
  );
  return { open: sessions.filter((_, i) => now[i] !== "0"), max: sessions.filter((_, i) => now[i] === "2") };
}

/** Subscribes to the active file path shown in the side panel (empty when closed or on tree/changes list). */
export function useActivePanelPath(session: string): string {
  return useSyncExternalStore(
    (l) => (listeners.add(l), () => listeners.delete(l)),
    () => {
      if (!session) return "";
      const p = panelOf(session);
      if (!p.open) return "";
      const t = p.tabs.find((x) => x.key === p.active);
      return t?.file.path ?? "";
    },
  );
}

/** Subscribes to the turn ordinal actively selected in the `改动` tab (`null` unless open in `"turn"` scope). */
export function useActiveChangesTurn(session: string): number | null {
  return useSyncExternalStore(
    (l) => (listeners.add(l), () => listeners.delete(l)),
    () => {
      if (!session) return null;
      const p = panelOf(session);
      if (!p.open) return null;
      const t = p.tabs.find((x) => x.key === p.active);
      if (t?.kind !== "changes" || t.changesScope !== "turn") return null;
      return t.changesTurn ?? null;
    },
  );
}

/** Subscribes to whether the session's side panel is open with the `改动` tab in front. */
export function useIsChangesPanelActive(session: string): boolean {
  return useSyncExternalStore(
    (l) => (listeners.add(l), () => listeners.delete(l)),
    () => {
      if (!session) return false;
      const p = panelOf(session);
      if (!p.open) return false;
      const t = p.tabs.find((x) => x.key === p.active);
      return t?.kind === "changes";
    },
  );
}

function flushStaleTree(p: Panel) {
  if (!p.staleTree) return;
  p.staleTree = false;
  refreshTree(p);
}

/** Opened with nothing in it, it starts with 改动 when the session has net changes, else 项目文件. */
export function setOpen(p: Panel, open: boolean, preferChanges = false) {
  if (open && p.tabs.length === 0) {
    return preferChanges ? openChanges(p) : openProject(p);
  }
  p.open = open;
  if (!open) p.max = false;
  else flushStaleTree(p);
  changed(p);
}

export function setMax(p: Panel, max: boolean) {
  p.max = max;
  changed(p);
}

export function setTree(p: Panel, tab: Tab, on: boolean) {
  tab.tree = on;
  changed(p);
}

export function setPreview(p: Panel, tab: Tab, on: boolean) {
  tab.preview = on;
  changed(p);
}

export function setPageTitle(p: Panel, tab: Tab, title: string) {
  if (tab.pageTitle === title) return;
  tab.pageTitle = title;
  changed(p);
}

async function read(p: Panel, tab: Tab) {
  const file = tab.file;
  const reload = tab.reload;
  let got: Tab["read"];
  try {
    got = { res: await sessions.readFile({ sessionId: file.session, runId: file.run, path: file.path }) };
  } catch (error) {
    got = { error };
  }
  // The tab may have gone on to another file or been refreshed meanwhile.
  if (tab.file !== file || tab.reload !== reload) return;
  tab.read = got;
  changed(p);
}

/** A new tab, after the one in front. */
function add(p: Panel, kind: TabKind, file: SessionFile, tree: boolean): Tab {
  const tab: Tab = { key: `t${++tabs}`, kind, file, name: baseName(file.path), pageTitle: "", read: null, target: null, preview: true, replyRun: file.run, tree, reload: 0 };
  const at = p.tabs.findIndex((t) => t.key === p.active);
  p.tabs.splice(at < 0 ? p.tabs.length : at + 1, 0, tab);
  if (file.path && kind !== "attachment") void read(p, tab);
  return tab;
}

/** Opens a file a reply names in a tab of its own, at its lines; the tab it already has comes forward. */
export function openInPanel(file: SessionFile, at?: { line?: number; endLine?: number; pageTitle?: string }, current = false) {
  const turn = file.run;
  if (current && turn) file = { ...file, run: "" };
  const p = panelOf(file.session);
  const kind = kindOf(file.path);
  const tab = p.tabs.find((t) => t.kind === kind && same(t.file, file)) ?? add(p, kind, file, false);
  if (current && turn) tab.replyRun = turn;
  if (at?.line !== undefined) tab.target = { line: at.line, endLine: at.endLine, seq: ++seq };
  if (at?.pageTitle && !tab.pageTitle) tab.pageTitle = at.pageTitle;
  p.active = tab.key;
  p.open = true;
  flushStaleTree(p);
  revealInTree(p, file.path);
  changed(p);
}

/** A file picked in the tree: in the tab the tree is in, as a browser goes to a page; a .html is a page, a tab of its own. */
export function openFromTree(p: Panel, path: string) {
  const file = { session: p.session, run: "", path };
  const tab = p.tabs.find((t) => t.key === p.active);
  if (kindOf(path) === "page" || fileView(path) === "pdf" || (tab && fileView(tab.file.path) === "pdf") || !tab || tab.kind !== "files") return openInPanel(file);
  go(p, tab, file);
  tab.replyRun = "";
  changed(p);
}

/** The tab shows another file (or another turn of it). */
function go(p: Panel, tab: Tab, file: SessionFile) {
  Object.assign(tab, { file, name: baseName(file.path), pageTitle: "", read: null, target: null, preview: true });
  void read(p, tab);
}

/** A file the owner sent with a prompt (`file.blob`), in a tab of its own; the tab it already has comes forward. */
export function openAttachment(file: SessionFile, size: bigint) {
  const p = panelOf(file.session);
  const tab = p.tabs.find((t) => t.kind === "attachment" && t.file.blob?.sha === file.blob?.sha) ?? add(p, "attachment", file, false);
  tab.size = size;
  p.active = tab.key;
  p.open = true;
  flushStaleTree(p);
  changed(p);
}

/** 项目文件: the tree alone, a tab of the files kind with no file yet. */
export function openProject(p: Panel) {
  const tab = p.tabs.find((t) => t.kind === "files" && !t.file.path) ?? add(p, "files", { session: p.session, run: "", path: "" }, true);
  p.active = tab.key;
  p.open = true;
  flushStaleTree(p);
  changed(p);
}

/** 改动: per-turn or cumulative workspace changes, as a grouped directory list or single-file unified diff. */
export function openChanges(p: Panel, turn?: number) {
  let tab = p.tabs.find((t) => t.kind === "changes");
  if (!tab) {
    tab = add(p, "changes", { session: p.session, run: "", path: "" }, true);
  }
  tab.changesScope = turn && turn > 0 ? "turn" : "all";
  if (turn && turn > 0) tab.changesTurn = turn;
  tab.changesPath = "";
  p.active = tab.key;
  p.open = true;
  changed(p);
}

/** 旁聊: the session's side chat, one tab of it at most. */
export function openSideTab(p: Panel) {
  const tab = p.tabs.find((t) => t.kind === "side") ?? add(p, "side", { session: p.session, run: "", path: "" }, false);
  p.active = tab.key;
  p.open = true;
  changed(p);
}

/** Whether the session's side chat is what its side panel shows. */
export function useSideShown(session: string): boolean {
  return useSyncExternalStore(
    (l) => (listeners.add(l), () => listeners.delete(l)),
    () => session !== "" && sideShown(panelOf(session)),
  );
}
const sideShown = (p: Panel) => p.open && p.tabs.some((t) => t.key === p.active && t.kind === "side");

export function setChangesScope(p: Panel, tab: Tab, scope: ChangesScope, turn?: number) {
  tab.changesScope = scope;
  if (turn !== undefined) tab.changesTurn = turn;
  tab.changesPath = "";
  changed(p);
}

export function setChangesPath(p: Panel, tab: Tab, path: string) {
  tab.changesPath = path;
  changed(p);
}

/** The tab's file read again: as it is now, or at another turn. */
export function switchRun(p: Panel, tab: Tab, run: string) {
  const file = { ...tab.file, run };
  const existing = p.tabs.find((t) => t !== tab && t.kind === tab.kind && same(t.file, file));
  if (existing) p.active = existing.key;
  else go(p, tab, file);
  changed(p);
}

/** Reads the tab's file again from the session's machine (and its tree if shown). */
export function refreshTab(p: Panel, tab: Tab) {
  if (tab.kind === "changes") {
    tab.reload++;
    changed(p);
    return;
  }
  if (!tab.file.path) return refreshTree(p);
  if (tab.kind === "attachment") return;
  tab.reload++;
  tab.pageTitle = "";
  tab.read = null;
  if (tab.tree) refreshTree(p);
  changed(p);
  void read(p, tab);
}

export function activate(p: Panel, key: string) {
  p.active = key;
  const tab = p.tabs.find((t) => t.key === key);
  if (tab?.file.path) revealInTree(p, tab.file.path);
  changed(p);
}

/** The session's agent can't have a side chat after all: its tab goes. */
export function closeSideTab(p: Panel) {
  const tab = p.tabs.find((t) => t.kind === "side");
  if (tab) closeTab(p, tab.key);
}
export function closeTab(p: Panel, key: string) {
  const i = p.tabs.findIndex((t) => t.key === key);
  if (i < 0) return;
  p.tabs.splice(i, 1);
  if (p.active === key) p.active = p.tabs[Math.min(i, p.tabs.length - 1)]?.key ?? null;
  // The last one closed, the panel goes.
  if (p.tabs.length === 0) (p.open = false), (p.max = false);
  changed(p);
}

/** The folders above a path, from the session's folder down. */
function parents(path: string): string[] {
  const parts = path.split("/").slice(0, -1);
  return parts.map((_, i) => parts.slice(0, i + 1).join("/"));
}

/** The tree opened down to a file or folder. */
function revealInTree(p: Panel, path: string) {
  for (const d of parents(path)) {
    p.expanded.add(d);
    if (!p.dirs.has(d)) void listDir(p, d);
  }
}

/** Opens 项目文件 with the tree opened to a folder (a folder tag in a reply). */
export function showFolder(session: string, dir: string) {
  const p = panelOf(session);
  revealInTree(p, `${dir.replace(/\/+$/, "")}/x`);
  openProject(p);
}

const dirSingleflight = createKeyedSingleflight();

/** Reads a folder's entries (again), coalescing concurrent requests for the same session and folder. */
export async function listDir(p: Panel, dir: string) {
  return dirSingleflight.run(`${p.session}\0${dir}`, async () => {
    if (!p.dirs.has(dir)) p.dirs.set(dir, { list: null, error: null });
    try {
      p.dirs.set(dir, { list: await sessions.listFiles({ sessionId: p.session, dir }), error: null });
    } catch (error) {
      p.dirs.set(dir, { list: p.dirs.get(dir)?.list ?? null, error });
    }
    changed(p);
  });
}

export function toggleDir(p: Panel, dir: string) {
  if (p.expanded.has(dir)) p.expanded.delete(dir);
  else {
    p.expanded.add(dir);
    if (!p.dirs.has(dir)) void listDir(p, dir);
  }
  changed(p);
}

/** The folders shown read again (a turn ended, the window came back). */
export function refreshTree(p: Panel) {
  for (const d of ["", ...p.expanded]) if (p.dirs.has(d)) void listDir(p, d);
}

/** Refreshes open folders immediately when the panel is visible; marks them stale without RPCs while hidden. */
export function markOrRefreshTree(p: Panel) {
  if (p.open) refreshTree(p);
  else if (p.dirs.size > 0) p.staleTree = true;
}
