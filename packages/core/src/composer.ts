import { create } from "@bufbuild/protobuf";
import { Workspace } from "@hermesh/proto/identity";
import type { Client, Machine, Project } from "@hermesh/proto/local";
import type { AgentStatus } from "@hermesh/proto/machine";
import {
  ModelSelectionSchema,
  OptionDescriptorType,
  OptionValueSchema,
  RunStatus,
  SessionStatus,
  type ModelCatalogEntry,
  type ModelSelection,
  type OptionChoice,
  type ProviderInstance,
  type Session,
  type SessionProjection,
} from "@hermesh/proto/session";
import { codingAgentIds } from "./agents";
import { activeOptionDescriptors, findModelEntry, findProviderInstance } from "./threads";

// The session composer: where a session runs (machine, project), with what
// (provider, model, reasoning effort) and how it may act (permission mode).

/** The workspace each machine's session kernel makes for sessions that name no project. */
export const SCRATCH_PROJECT = "scratch";

/** How hard the selected model thinks: its "reasoning" option, the levels it offers and the one chosen. */
export interface Reasoning {
  id: string;
  choices: OptionChoice[];
  value: string;
}

export function reasoningOf(providers: readonly ProviderInstance[], sel: ModelSelection): Reasoning | undefined {
  const d = activeOptionDescriptors(providers, sel).find((x) => x.role === "reasoning" && x.type === OptionDescriptorType.SELECT && x.choices.length > 0);
  if (!d) return undefined;
  const chosen = sel.options[d.id]?.kind;
  const value =
    chosen?.case === "stringValue" ? chosen.value
    : d.currentValue?.kind.case === "stringValue" ? d.currentValue.kind.value
    : (d.choices.find((c) => c.isDefault) ?? d.choices[0]).id;
  return { id: d.id, choices: d.choices, value };
}

export function withReasoning(sel: ModelSelection, id: string, value: string): ModelSelection {
  return create(ModelSelectionSchema, {
    instanceId: sel.instanceId,
    model: sel.model,
    options: { ...sel.options, [id]: create(OptionValueSchema, { kind: { case: "stringValue", value } }) },
  });
}

/**
 * Another model: its own default options, with how hard it thinks kept when
 * it offers that level (as Her switches models). changed names the level
 * that could not be kept and the one it became.
 */
export function selectModel(
  providers: readonly ProviderInstance[],
  prev: ModelSelection,
  instanceId: string,
  slug: string,
  preferredEffort?: string,
): { sel: ModelSelection; changed?: { from: string; to: string } } {
  const inst = findProviderInstance(providers, instanceId);
  const entry = inst?.models.find((m) => m.slug === slug);
  if (!inst || !entry) return { sel: prev };
  const options: ModelSelection["options"] = {};
  for (const d of entry.optionDescriptors) if (d.currentValue) options[d.id] = d.currentValue;
  const sel = create(ModelSelectionSchema, { instanceId: inst.instanceId, model: entry.slug, options });
  const before = reasoningOf(providers, prev);
  const wanted = before?.value || preferredEffort || "";
  const after = reasoningOf(providers, sel);
  if (!wanted || !after || wanted === after.value) return { sel };
  if (after.choices.some((c) => c.id === wanted)) return { sel: withReasoning(sel, after.id, wanted) };
  return { sel, changed: before ? { from: before.value, to: after.value } : undefined };
}

/** The model's name as the composer shows it. */
export function selectionTitle(providers: readonly ProviderInstance[], sel: ModelSelection): string {
  const m = findModelEntry(providers, sel);
  return m?.shortName || m?.name || sel.model || "";
}

/**
 * When picking nextSel on an existing session will summarize prior conversation
 * across providers on the next message, returns the bound provider's instanceId
 * being switched away from; otherwise undefined (new session, same provider, or
 * switching back to the still-bound provider before sending).
 */
export function crossProviderSwitchFrom(
  proj: SessionProjection | null | undefined,
  currentSel: ModelSelection,
  nextSel: ModelSelection,
): string | undefined {
  const s = proj?.session;
  if (!s || !nextSel.instanceId || nextSel.instanceId === currentSel.instanceId) return undefined;
  const hasHistory = s.activeProviderSessionId !== "" || (s.progress?.turnCount ?? 0) > 0;
  if (!hasHistory) return undefined;
  let bound = "";
  for (let i = proj.runs.length - 1; i >= 0; i--) {
    const r = proj.runs[i];
    if (r.status !== RunStatus.QUEUED && r.status !== RunStatus.ROLLED_BACK && r.modelSelection?.instanceId) {
      bound = r.modelSelection.instanceId;
      break;
    }
  }
  if (!bound) bound = currentSel.instanceId || s.modelSelection?.instanceId || s.agent;
  if (!bound || nextSel.instanceId === bound) return undefined;
  return bound;
}

/** Why a provider can't be chosen here, or "" when it can. */
export function providerUnusable(inst: ProviderInstance, projectAgents: readonly string[]): "notInstalled" | "signedOut" | "notForProject" | "off" | "" {
  if (!inst.enabled) return "off";
  if (!inst.installed) return "notInstalled";
  if (projectAgents.length > 0 && ![inst.instanceId, inst.driver, inst.acpFlavor].some((x) => x !== "" && projectAgents.includes(x))) return "notForProject";
  if (!inst.authenticated) return "signedOut";
  return "";
}

/** The providers the model picker offers for the active role: only Her when talking to Her, else only coding agents. */
export function providersForRole(providers: readonly ProviderInstance[], forHer: boolean): ProviderInstance[] {
  return providers.filter((p) => (p.instanceId === "her") === forHer);
}

/** Coding agent presence on a machine: ready providers (active first), signed-out ones, and whether the check has settled. */
export interface AgentPresence {
  ready: string[];
  signedOut: string[];
  known: boolean;
}

function canonicalSortAgents(ids: readonly string[]): string[] {
  const seen = new Set<string>();
  const unique: string[] = [];
  for (const id of ids) {
    if (!id || id === "her" || seen.has(id)) continue;
    seen.add(id);
    unique.push(id);
  }
  const rank = (id: string) => {
    const idx = codingAgentIds.indexOf(id);
    return idx === -1 ? Number.MAX_SAFE_INTEGER : idx;
  };
  return unique.sort((a, b) => rank(a) - rank(b));
}

function withActiveFirst(ids: string[], activeProviderId?: string): string[] {
  if (!activeProviderId || activeProviderId === "her") return ids;
  const idx = ids.indexOf(activeProviderId);
  if (idx <= 0) return ids;
  return [activeProviderId, ...ids.slice(0, idx), ...ids.slice(idx + 1)];
}

/** Ready coding agent IDs reported on a machine's status (Watch snapshot). */
export function machineReadyAgents(machine?: Pick<Machine, "status">): string[] {
  const agents = machine?.status?.agents ?? [];
  return canonicalSortAgents(agents.filter((a) => a.name !== "her" && !a.disabled && a.available && a.loggedIn).map((a) => a.name));
}

/** Whether a machine's coding agent check has settled enough to distinguish empty from still-checking. */
export function machineAgentsKnown(machine?: Pick<Machine, "status">): boolean {
  const agents = (machine?.status?.agents ?? []).filter((a) => a.name !== "her");
  if (agents.length === 0) return false;
  return agents.some((a) => a.available && !a.disabled) || !agents.some((a) => a.checking);
}

/**
 * Coding agent providers to display in the new-session Agent presence emblem:
 * prefers live ListProviders for the target machine when loaded, else falls back
 * to Machine.status.agents so switching roles or cold-opening does not flicker.
 */
export function agentPresenceOf(opts: {
  providers: readonly ProviderInstance[];
  providersKnown: boolean;
  machineAgents?: readonly AgentStatus[];
  activeProviderId?: string;
}): AgentPresence {
  if (opts.providersKnown) {
    const coding = opts.providers.filter((p) => p.instanceId !== "her");
    const ready = withActiveFirst(
      canonicalSortAgents(coding.filter((p) => providerUnusable(p, []) === "").map((p) => p.instanceId)),
      opts.activeProviderId,
    );
    const signedOut = canonicalSortAgents(coding.filter((p) => providerUnusable(p, []) === "signedOut").map((p) => p.instanceId));
    return { ready, signedOut, known: true };
  }
  const coding = (opts.machineAgents ?? []).filter((a) => a.name !== "her");
  if (coding.length === 0) {
    return { ready: [], signedOut: [], known: false };
  }
  const ready = withActiveFirst(
    canonicalSortAgents(coding.filter((a) => !a.disabled && a.available && a.loggedIn).map((a) => a.name)),
    opts.activeProviderId,
  );
  const signedOut = canonicalSortAgents(coding.filter((a) => !a.disabled && a.available && !a.loggedIn).map((a) => a.name));
  const known = ready.length > 0 || signedOut.length > 0 || !coding.some((a) => a.checking);
  return { ready, signedOut, known };
}

/**
 * Picks the initial machine for a new coding-agent session:
 * respects an explicit askedMachineId; when askedAgentId is given, prefers a machine where that
 * agent is ready (preferredMachineId first, then last/local/online/any); otherwise keeps
 * preferredMachineId or lastMachineId whenever that machine is still paired (even while offline
 * or signed out), falling back to a machine with ready agents only when nothing was remembered.
 */
export function pickAgentMachine<M extends Pick<Machine, "machineId" | "local" | "online" | "status">>(
  machines: readonly M[],
  opts: { askedMachineId?: string; preferredMachineId?: string; askedAgentId?: string; lastMachineId?: string },
): M | undefined {
  if (machines.length === 0) return undefined;
  const byId = (id?: string) => (id ? machines.find((m) => m.machineId === id) : undefined);
  const asked = byId(opts.askedMachineId);
  if (asked) return asked;

  const wantAgent = opts.askedAgentId && opts.askedAgentId !== "her" ? opts.askedAgentId : undefined;
  if (wantAgent) {
    const hasAsked = (m: M) => machineReadyAgents(m).includes(wantAgent);
    const canTryAsked = (m: M) => hasAsked(m) || !machineAgentsKnown(m);
    const pref = byId(opts.preferredMachineId);
    if (pref && canTryAsked(pref)) return pref;
    const last = byId(opts.lastMachineId);
    if (last && canTryAsked(last)) return last;
    const local = machines.find((m) => m.local && hasAsked(m));
    if (local) return local;
    const online = machines.find((m) => (m.local || m.online) && hasAsked(m));
    if (online) return online;
    const any = machines.find(hasAsked);
    if (any) return any;
    if (pref) return pref;
  }

  const pref = byId(opts.preferredMachineId);
  if (pref) return pref;

  const last = byId(opts.lastMachineId);
  if (last) return last;

  const local = machines.find((m) => m.local);
  if (local && machineReadyAgents(local).length > 0) return local;

  const onlineWithAgent = machines.find((m) => (m.local || m.online) && machineReadyAgents(m).length > 0);
  if (onlineWithAgent) return onlineWithAgent;

  const anyWithAgent = machines.find((m) => machineReadyAgents(m).length > 0);
  if (anyWithAgent) return anyWithAgent;

  return local ?? machines[0];
}

/** Whether any machine in the workspace has at least one ready coding agent. */
export function hasAnyReadyAgent<M extends Pick<Machine, "machineId" | "local" | "online" | "status">>(
  machines: readonly M[],
  currentMachineId: string,
  currentPresence: AgentPresence,
): boolean {
  if (currentPresence.ready.length > 0) return true;
  return machines.some((m) => m.machineId !== currentMachineId && machineReadyAgents(m).length > 0);
}

/** Whether agent availability across reachable machines is known enough to auto-fallback to Her or show empty state. */
export function allReachableAgentsKnown<M extends Pick<Machine, "machineId" | "local" | "online" | "status">>(
  machines: readonly M[],
  currentMachineId: string,
  currentPresence: AgentPresence,
): boolean {
  if (!currentPresence.known) return false;
  return machines
    .filter((m) => m.machineId !== currentMachineId && (m.local || m.online))
    .every((m) => machineAgentsKnown(m));
}

/** What the search finds, by provider: a model matches by its name, short name or its provider's name. */
export function findModels(providers: readonly ProviderInstance[], query: string): { inst: ProviderInstance; models: ModelCatalogEntry[] }[] {
  const q = query.trim().toLowerCase();
  if (!q) return [];
  return providers
    .map((inst) => ({
      inst,
      models: inst.models.filter((m) => [m.name, m.shortName, m.slug, inst.displayName].some((s) => s.toLowerCase().includes(q))),
    }))
    .filter((g) => g.models.length > 0);
}

/**
 * The project a new session takes on a machine: the current one when that
 * machine has a project of its name, else the one last used there, else an
 * optional section fallback, else the temporary workspace. When `agentId` is
 * given, skips projects whose configured `agents` whitelist excludes it.
 */
export function projectOnMachine(
  projects: readonly (Pick<Project, "machineId" | "projectId"> & Partial<Pick<Project, "agents">>)[],
  machineId: string,
  current: string,
  lastUsed?: string,
  opts?: { fallback?: string; agentId?: string },
): string {
  const find = (id?: string) => (id ? projects.find((p) => p.machineId === machineId && p.projectId === id) : undefined);
  const allows = (p: Partial<Pick<Project, "agents">>) =>
    !opts?.agentId || opts.agentId === "her" || !p.agents || p.agents.length === 0 || p.agents.includes(opts.agentId);
  const usable = (id?: string) => {
    if (!id) return false;
    if (id === SCRATCH_PROJECT) return true;
    const p = find(id);
    return !!p && allows(p);
  };
  const cur = current ? find(current) : undefined;
  if (cur && allows(cur)) return current;
  if (usable(lastUsed)) return lastUsed!;
  if (usable(opts?.fallback)) return opts!.fallback!;
  return SCRATCH_PROJECT;
}

/**
 * Whether a new session in a project uses its own worktree: never when the
 * project cannot use worktrees (or is the temporary workspace); otherwise what
 * the owner last chose for this project, falling back to the project's setting.
 */
export function projectWorktree(project: Pick<Project, "repo" | "workspace"> | undefined, remembered?: boolean): boolean {
  if (!project || (!project.repo && project.workspace !== Workspace.WORKTREE)) return false;
  return remembered ?? project.workspace === Workspace.WORKTREE;
}

/**
 * Returns the first active in-place session occupying the given machine and
 * project folder (matching the kernel's busyInPlaceSession check), or undefined
 * when no in-place session is working or waiting there.
 */
export function busyInPlaceSession<
  S extends Pick<Session, "machineId" | "projectId" | "workspace" | "workspaceStrategy" | "status" | "queueHeld" | "activeRunId" | "title">,
>(sessions: readonly S[], machineId: string, projectId: string): S | undefined {
  if (!machineId || !projectId || projectId === SCRATCH_PROJECT) return undefined;
  return sessions.find((s) => {
    if (s.machineId !== machineId || s.projectId !== projectId) return false;
    const mode = s.workspaceStrategy?.mode || s.workspace;
    if (mode !== Workspace.IN_PLACE) return false;
    switch (s.status) {
      case SessionStatus.QUEUED:
        return !(s.queueHeld && !s.activeRunId);
      case SessionStatus.PREPARING:
      case SessionStatus.RUNNING:
      case SessionStatus.WAITING_INPUT:
        return true;
      case SessionStatus.UNSPECIFIED:
      case SessionStatus.IDLE:
      case SessionStatus.CRASHED:
      case SessionStatus.ARCHIVED:
        return false;
    }
  });
}

/**
 * The grants a new project on a machine would reach at once, without anyone
 * signing anything: those whose machines include it and whose projects are
 * all ("*") or name it. all: by "*".
 */
export function grantsReaching(clients: readonly Client[], machineId: string, projectId: string): { client: Client; all: boolean }[] {
  return clients
    .filter((c) => !c.revoked && c.spec)
    .filter((c) => c.spec!.machineIds.includes("*") || c.spec!.machineIds.includes(machineId))
    .filter((c) => c.spec!.projectIds.includes("*") || (projectId !== "" && c.spec!.projectIds.includes(projectId)))
    .map((c) => ({ client: c, all: c.spec!.projectIds.includes("*") }));
}
