import type { ImportJob, ImportState, ImportStatus, ImportWindow } from "@hermesh/proto/session";
import type { ImportAgent } from "./store";

// Choosing an agent's own conversations to import (docs/session-import.md §2.2): what is ticked,
// folder by folder, and the request it makes. A folder may be ticked whole, its conversations not
// loaded yet included, but those unticked one by one.

/** A folder as ListImportableSessions gives it, with what of it is in view. */
export type ImportFolder = { path: string; name: string; projectId: string; temporary: boolean; count: number; imported: number; missing?: boolean };

/** What of a folder is ticked: all its conversations not imported (but except), or those named in ids. */
export type Pick = { all: boolean; ids: Set<string> };
export type Picks = Map<string, Pick>;

/** Past this many conversations the folders start folded; past this many a job goes on in the sidebar. */
export const FOLD_OVER = 50;
export const IN_SHEET_UP_TO = 20;
/** Conversations a folder shows unfolded, and loads at a time after. */
export const FIRST = 5;
export const PAGE = 20;

export const left = (f: ImportFolder) => Math.max(0, f.count - f.imported);

export function pickedOf(f: ImportFolder, p: Pick | undefined): number {
  if (!p) return 0;
  return p.all ? Math.max(0, left(f) - p.ids.size) : p.ids.size;
}

/** The folder's box: every conversation of it ticked, some, or none. */
export function folderState(f: ImportFolder, p: Pick | undefined): "on" | "mixed" | "off" {
  const n = pickedOf(f, p);
  return n === 0 ? "off" : n >= left(f) ? "on" : "mixed";
}

export const isPicked = (p: Pick | undefined, id: string) => !!p && (p.all ? !p.ids.has(id) : p.ids.has(id));

/** Ticks a folder whole, or unticks it when it was whole. */
export function toggleFolder(picks: Picks, f: ImportFolder): Picks {
  const next = new Map(picks);
  if (folderState(f, picks.get(f.path)) === "on") next.delete(f.path);
  else next.set(f.path, { all: true, ids: new Set() });
  return next;
}

/** Ticks or unticks one conversation of a folder. */
export function toggleSession(picks: Picks, f: ImportFolder, id: string): Picks {
  const next = new Map(picks);
  const p = picks.get(f.path) ?? { all: false, ids: new Set<string>() };
  const ids = new Set(p.ids);
  if (ids.has(id)) ids.delete(id);
  else ids.add(id);
  const q = { all: p.all, ids };
  // Ticked one by one, all of them stay named: one alone is then still imported at once (onlyOne).
  if (pickedOf(f, q) === 0) next.delete(f.path);
  else next.set(f.path, q);
  return next;
}

/** Every folder ticked whole but the temporary ones: what the first run offers. */
export function pickWorkFolders(folders: ImportFolder[]): Picks {
  return new Map(folders.filter((f) => !f.temporary && left(f) > 0).map((f) => [f.path, { all: true, ids: new Set<string>() }]));
}

export type Summary = { sessions: number; folders: number; newProjects: number };

export function summary(picks: Picks, folders: ImportFolder[]): Summary {
  let sessions = 0, count = 0, newProjects = 0;
  for (const f of folders) {
    const n = pickedOf(f, picks.get(f.path));
    if (!n) continue;
    sessions += n;
    count++;
    if (!f.projectId) newProjects++;
  }
  return { sessions, folders: count, newProjects };
}

export type Item = { folder: string; projectId: string; wholeFolder: boolean; nativeIds: string[]; exceptNativeIds: string[] };

/** The request's items, one per folder ticked. */
export function itemsOf(picks: Picks, folders: ImportFolder[]): Item[] {
  return folders.flatMap((f) => {
    const p = picks.get(f.path);
    if (!p || !pickedOf(f, p)) return [];
    return [{ folder: f.path, projectId: f.projectId, wholeFolder: p.all, nativeIds: p.all ? [] : [...p.ids], exceptNativeIds: p.all ? [...p.ids] : [] }];
  });
}

/** The one conversation ticked, when it is just one named: imported and opened at once. */
export function onlyOne(picks: Picks, folders: ImportFolder[]): { folder: ImportFolder; nativeId: string } | undefined {
  const items = itemsOf(picks, folders);
  if (items.length !== 1 || items[0].wholeFolder || items[0].nativeIds.length !== 1) return undefined;
  const folder = folders.find((f) => f.path === items[0].folder);
  return folder && { folder, nativeId: items[0].nativeIds[0] };
}

// An import followed (importJobs.ts): one agent's job at a time, the agents ticked one after another.

/** One agent's part of an import: its instance and what of it is ticked (expected: how many). */
export type ImportStep = ImportAgent & { items: Item[]; expected: number };

/** What ended steps did, and what of them failed (to retry, by instance). */
export type Before = { done: number; failed: number; total: number; failures: { instanceId: string; status: ImportStatus }[] };

export type Tracked = {
  machineId: string;
  instanceId: string;
  job: ImportJob;
  window: ImportWindow;
  /** The steps, this one's place among them, and what the ones before it did. */
  steps: ImportStep[];
  at: number;
  before: Before;
  stopped: boolean;
};

/** ImportState.FAILED: the enum itself is not loaded here, so the model stays type-only (and testable). */
const FAILED = 4 as ImportState;

export const NONE: Before = { done: 0, failed: 0, total: 0, failures: [] };

/** The whole import, every step together: how far, whether it goes on, and what failed. */
export function summaryOf(t: Tracked) {
  const { job, before, steps, at } = t;
  const later = steps.slice(at + 1).reduce((n, s) => n + s.expected, 0);
  const failures = [...before.failures, ...job.items.filter((s) => s.state === FAILED).map((status) => ({ instanceId: t.instanceId, status }))];
  const done = before.done + job.done, failed = before.failed + job.failed, total = before.total + job.total + later;
  return {
    done,
    failed,
    total,
    running: job.running || (!t.stopped && at < steps.length - 1),
    stopped: t.stopped || job.stopped,
    /** Not imported: once stopped, this agent's left and the agents' after it. */
    left: Math.max(0, total - done - failed),
    /** The step under way (1-based) of how many, and its agent. */
    step: at + 1,
    steps: Math.max(1, steps.length),
    agent: steps[at]?.name ?? "",
    driver: steps[at]?.driver ?? "",
    failures,
  };
}
