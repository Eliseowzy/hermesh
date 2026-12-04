import { useEffect, useState, useSyncExternalStore } from "react";
import { codingAgentTitle, providerUnusable } from "@hermesh/core";
import { ImportWindow, type ImportableFolder, type ImportJob, type ProviderInstance } from "@hermesh/proto/session";
import { Code, ConnectError } from "@connectrpc/connect";
import { sessions as sessionApi } from "./api";
import { NONE, summaryOf, type Before, type ImportFolder, type ImportStep, type Tracked } from "./importModel";

import type { ImportAgent } from "./store";

export { summaryOf, type ImportStep, type Tracked };

// The machine's import (docs/session-import.md §2.3): started by the import sheet or the first run,
// followed by the sidebar's card; found again after the app restarts. A machine runs one job at
// a time, so several agents' conversations are imported one agent after another: a step each.

let tracked: Tracked | null = null;
const listeners = new Set<() => void>();
const set = (t: Tracked | null) => {
  tracked = t;
  listeners.forEach((l) => l());
};

export function useImportJob(): Tracked | null {
  return useSyncExternalStore(
    (l) => (listeners.add(l), () => listeners.delete(l)),
    () => tracked,
  );
}

async function begin(machineId: string, window: ImportWindow, steps: ImportStep[], at: number, before: Before): Promise<ImportJob> {
  const step = steps[at];
  const res = await sessionApi.importSessions({ commandId: crypto.randomUUID(), machineId, instanceId: step.instanceId, window, items: step.items });
  const job = res.job!;
  follow({ machineId, instanceId: step.instanceId, job, window, steps, at, before, stopped: false });
  return job;
}

function follow(t: Tracked) {
  set(t);
  if (!t.job.running) {
    // This agent's done: the next one's turn, unless stopped.
    if (t.stopped || t.at >= t.steps.length - 1) return;
    const s = summaryOf(t);
    const before: Before = { done: s.done, failed: s.failed, total: t.before.total + t.job.total, failures: s.failures };
    begin(t.machineId, t.window, t.steps, t.at + 1, before).catch(() => {
      // Not started (the agent went away): counted as failed, and on to the next.
      const step = t.steps[t.at + 1];
      follow({ ...t, at: t.at + 1, before: { ...before, failed: before.failed + step.expected, total: before.total + step.expected }, job: { ...t.job, jobId: "", total: 0, done: 0, failed: 0, items: [], running: false } });
    });
    return;
  }
  setTimeout(() => {
    sessionApi
      .getImportJob({ machineId: t.machineId, jobId: t.job.jobId })
      .then((next) => tracked?.job.jobId === t.job.jobId && follow({ ...tracked, job: next }))
      .catch(() => tracked?.job.jobId === t.job.jobId && follow(tracked));
  }, 1000);
}

/** Starts importing the agents' items, one agent after another; followed until all ended. */
export function startImports(machineId: string, window: ImportWindow, steps: ImportStep[]): Promise<ImportJob> {
  return begin(machineId, window, steps, 0, NONE);
}

/** Stops the import: what has not started is left, the agents after this one too. */
export async function stopImport() {
  const t = tracked;
  if (!t) return;
  set({ ...t, stopped: true });
  const job = await sessionApi.stopImportJob({ commandId: crypto.randomUUID(), machineId: t.machineId, jobId: t.job.jobId });
  if (tracked?.job.jobId === t.job.jobId) follow({ ...tracked, job });
}

/** Imports again what of an ended import failed, agent by agent and project by project. */
export function retryFailed(t: Tracked, window = ImportWindow.IMPORT_WINDOW_ALL): Promise<ImportJob> {
  const byAgent = new Map<string, Map<string, string[]>>();
  for (const { instanceId, status } of summaryOf(t).failures) {
    const byProject = byAgent.get(instanceId) ?? new Map<string, string[]>();
    byProject.set(status.projectId, [...(byProject.get(status.projectId) ?? []), status.nativeId]);
    byAgent.set(instanceId, byProject);
  }
  const named = new Map(t.steps.map((s) => [s.instanceId, s]));
  const steps: ImportStep[] = [...byAgent].map(([instanceId, byProject]) => ({
    instanceId,
    driver: named.get(instanceId)?.driver ?? "",
    name: named.get(instanceId)?.name ?? "",
    items: [...byProject].map(([projectId, nativeIds]) => ({ folder: "", projectId, wholeFolder: false, nativeIds, exceptNativeIds: [] })),
    expected: [...byProject.values()].reduce((n, ids) => n + ids.length, 0),
  }));
  return startImports(t.machineId, window, steps);
}

/** Puts an ended import away (its card dismissed). */
export const dismissImport = () => set(null);

/** Follows a job the machine is still running (begun elsewhere, or before the app restarted). */
export function resumeImport(machineId: string) {
  if (tracked) return;
  sessionApi
    .getImportJob({ machineId })
    .then((job) => job.running && !tracked && follow({ machineId, instanceId: job.instanceId, job, window: ImportWindow.IMPORT_WINDOW_30_DAYS, steps: [], at: 0, before: NONE, stopped: false }))
    .catch(() => {});
}

/** Whether the import followed has ended, every agent's part of it. */
function useImportEnded() {
  const t = useImportJob();
  return !!t && !summaryOf(t).running;
}

export function folderOf(f: ImportableFolder): ImportFolder {
  return { path: f.path, name: f.name, projectId: f.projectId, temporary: f.temporary, count: f.count, imported: f.imported, missing: f.missing };
}

export type Importable = { folders: ImportableFolder[]; total: number; autoImport: boolean };

/**
 * What an agent keeps on a machine that can be imported (the last 30 days), read when asked and
 * again once a job ends; undefined while unread or when it can't be read; null when the agent
 * cannot be imported from at all (an ACP agent that does not list its sessions).
 */
export function useImportable(machineId: string | undefined, instanceId: string, ready: boolean, projectId = ""): Importable | null | undefined {
  const [state, setState] = useState<Importable | null>();
  const ended = useImportEnded();
  useEffect(() => {
    setState(undefined);
    if (!machineId || !ready) return;
    let gone = false;
    sessionApi
      .listImportableSessions({ machineId, instanceId, projectId }, { timeoutMs: 30_000 })
      .then((res) => !gone && setState({ folders: res.folders, total: res.total, autoImport: res.autoImport }))
      .catch((e) => !gone && ConnectError.from(e).code === Code.Unimplemented && setState(null));
    return () => {
      gone = true;
    };
  }, [machineId, instanceId, ready, projectId, ended]);
  return state;
}

/**
 * The agents whose own conversations may be imported (docs/session-import.md): Codex, Claude Code and
 * every ACP agent, those tried and found to work first, in this order. An ACP agent that does not
 * list its sessions answers that it cannot be imported from (useImportable: null), and is not offered.
 */
const TRIED = ["codex", "claude", "antigravity", "qoder", "qoder-cn", "minimax"];
export const importsFrom = (p: ProviderInstance) => p.driver === "codex" || p.driver === "claude" || p.driver === "acp";
const rank = (p: ProviderInstance) => (TRIED.indexOf(agentOf(p)) + TRIED.length + 1) % (TRIED.length + 1);

/** The agent an instance runs: for an ACP instance, its flavor (Qoder), not "acp". */
export const agentOf = (p: ProviderInstance) => (p.driver === "acp" ? p.acpFlavor || p.instanceId : p.driver);

/** An instance as the import sheet names it. */
export const importAgent = (p: ProviderInstance): ImportAgent => ({ instanceId: p.instanceId, driver: agentOf(p), name: p.displayName || codingAgentTitle(agentOf(p)) });

/** A machine's agents whose own conversations can be imported, set up and signed in. */
export function useImporters(machineId: string | undefined): ProviderInstance[] | undefined {
  const [found, setFound] = useState<ProviderInstance[]>();
  useEffect(() => {
    setFound(undefined);
    if (!machineId) return;
    let gone = false;
    sessionApi
      .listProviders({ machineId, projectId: "" })
      .then((res) => {
        if (gone) return;
        const usable = res.providers.filter((p) => importsFrom(p) && providerUnusable(p, []) === "");
        setFound(usable.sort((a, b) => rank(a) - rank(b)));
      })
      .catch(() => {});
    return () => {
      gone = true;
    };
  }, [machineId]);
  return found;
}

/** What each of the agents keeps that can be imported (the last 30 days), by instance; read when asked and once a job ends. */
export function useImportables(machineId: string | undefined, instanceIds: string[], ready: boolean, projectId = ""): Map<string, Importable> | undefined {
  const [state, setState] = useState<Map<string, Importable>>();
  const ended = useImportEnded();
  const key = instanceIds.join(",");
  useEffect(() => {
    setState(undefined);
    if (!machineId || !ready || !key) return;
    let gone = false;
    Promise.all(
      key.split(",").map((instanceId) =>
        sessionApi
          .listImportableSessions({ machineId, instanceId, projectId }, { timeoutMs: 30_000 })
          .then((res) => [instanceId, { folders: res.folders, total: res.total, autoImport: res.autoImport }] as const)
          .catch(() => undefined),
      ),
    ).then((all) => !gone && setState(new Map(all.filter((x) => x !== undefined))));
    return () => {
      gone = true;
    };
  }, [machineId, key, ready, projectId, ended]);
  return state;
}

/** Conversations not imported yet, in folders of work (temporary ones left out). */
export const waiting = (i: Importable | null | undefined) => (i ? i.folders.filter((f) => !f.temporary).reduce((n, f) => n + f.count - f.imported, 0) : 0);

// Whether the sidebar reminded the owner once already of the agents' conversations on a machine
// (docs/session-import.md §2.1), every agent together: this device remembers.
const promptedKey = (machineId: string) => `hermesh.importPrompted.${machineId}`;
export function prompted(machineId: string): boolean {
  try {
    return localStorage.getItem(promptedKey(machineId)) === "1";
  } catch {
    return false;
  }
}
export function setPrompted(machineId: string) {
  try {
    localStorage.setItem(promptedKey(machineId), "1");
  } catch {
    // Not remembered: reminded again next time.
  }
}
