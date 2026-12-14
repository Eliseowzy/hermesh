import type { RuntimeMode } from "@hermesh/proto/identity";
import type { ModelSelection } from "@hermesh/proto/session";

// Kept free of runtime proto enum imports so Node's strip-only test runner runs choice tests directly.

const scratchProject = "scratch";

export type SavedModelSelection = Pick<ModelSelection, "instanceId" | "model" | "options">;

export interface ProjectBranchChoice {
  base?: string;
  fromRemote?: boolean;
}

export interface ProjectChoice {
  worktree?: boolean;
  base?: string;
  fromRemote?: boolean;
  sel?: SavedModelSelection;
  mode?: RuntimeMode;
}

export interface MachineChoice {
  projectId?: string;
  sel?: SavedModelSelection;
  /** Last explicit model/effort chosen for Her on this machine, kept separate from coding agents' `sel`. */
  herSel?: SavedModelSelection;
  mode?: RuntimeMode;
  /** Per-project working copy choice on this machine: true = separate worktree, false = current checkout. */
  worktrees?: Record<string, boolean>;
  /** Per-project remembered settings on this machine (working copy, worktree base/remote, model, permission mode). */
  projects?: Record<string, ProjectChoice>;
}

export interface Remembered {
  machineId?: string;
  /** Preferred machine for each named project, keeping the machine consistent while the project has not changed. */
  byProject?: Record<string, string>;
  /** Last explicitly chosen reasoning effort level across coding models. */
  effort?: string;
  byMachine: Record<string, MachineChoice>;
}

const key = "session-composer";

export interface ChoiceStore {
  getItem(k: string): string | null;
  setItem(k: string, v: string): void;
}

const defaultStore = (): ChoiceStore | undefined => (typeof localStorage === "undefined" ? undefined : localStorage);

/** Unsent in-place checkout branch selections (`on`) for the current New Session draft, cleared once started. */
const pendingCheckoutBranches = new Map<string, string>();

const projectSlotKey = (machineId: string, projectId: string) => `${machineId}\0${projectId}`;

export function pendingCheckoutBranch(machineId: string, projectId: string): string {
  if (!machineId || !projectId || projectId === scratchProject) return "";
  return pendingCheckoutBranches.get(projectSlotKey(machineId, projectId)) ?? "";
}

export function setPendingCheckoutBranch(machineId: string, projectId: string, branch: string) {
  if (!machineId || !projectId || projectId === scratchProject) return;
  const k = projectSlotKey(machineId, projectId);
  if (branch) pendingCheckoutBranches.set(k, branch);
  else pendingCheckoutBranches.delete(k);
}

export function clearPendingCheckoutBranch(machineId: string, projectId: string) {
  if (!machineId || !projectId) return;
  pendingCheckoutBranches.delete(projectSlotKey(machineId, projectId));
}

function cleanSelection(sel?: SavedModelSelection): SavedModelSelection | undefined {
  if (!sel || !sel.instanceId) return undefined;
  return { instanceId: sel.instanceId, model: sel.model, options: sel.options };
}

function pruneProjectChoice(pc: ProjectChoice): ProjectChoice | undefined {
  const next: ProjectChoice = {};
  if (typeof pc.worktree === "boolean") next.worktree = pc.worktree;
  if (pc.base) next.base = pc.base;
  if (typeof pc.fromRemote === "boolean") next.fromRemote = pc.fromRemote;
  if (pc.sel?.instanceId) next.sel = cleanSelection(pc.sel);
  if (pc.mode !== undefined) next.mode = pc.mode;
  return Object.keys(next).length > 0 ? next : undefined;
}

function updateProjectChoice(
  prev: MachineChoice | undefined,
  projectId: string,
  patch: (cur: ProjectChoice) => ProjectChoice,
): Record<string, ProjectChoice> | undefined {
  const projects = { ...prev?.projects };
  const next = pruneProjectChoice(patch(projects[projectId] ?? {}));
  if (next) projects[projectId] = next;
  else delete projects[projectId];
  return Object.keys(projects).length > 0 ? projects : undefined;
}

function withTarget(r: Remembered, machineId: string, projectId?: string) {
  r.machineId = machineId;
  const prev = r.byMachine[machineId];
  if (projectId) {
    r.byMachine[machineId] = { ...prev, projectId };
    if (projectId !== scratchProject) {
      r.byProject = { ...r.byProject, [projectId]: machineId };
    }
  }
}

function writeRemembered(r: Remembered, store = defaultStore()) {
  try {
    store?.setItem(key, JSON.stringify(r, (_, v) => (typeof v === "bigint" ? v.toString() : v)));
  } catch {
    // A convenience: without storage it just doesn't stick.
  }
}

export function remembered(store = defaultStore()): Remembered {
  try {
    const raw = store?.getItem(key) ?? store?.getItem("thread-composer") ?? "{}";
    const v = JSON.parse(raw) as Partial<Remembered>;
    return {
      machineId: v.machineId,
      byProject: v.byProject,
      effort: v.effort,
      byMachine: v.byMachine ?? {},
    };
  } catch {
    return { byMachine: {} };
  }
}

export function rememberedProjectMachine(projectId: string, store = defaultStore()): string | undefined {
  if (!projectId || projectId === scratchProject) return undefined;
  return remembered(store).byProject?.[projectId] || undefined;
}

/** Immediately remembers the chosen machine and project for New Session (only the machine, given no project). */
export function rememberTarget(machineId: string, projectId: string, store = defaultStore()) {
  if (!machineId) return;
  const r = remembered(store);
  withTarget(r, machineId, projectId || undefined);
  writeRemembered(r, store);
}

export function rememberedWorktree(machineId: string, projectId: string, store = defaultStore()): boolean | undefined {
  if (!machineId || !projectId || projectId === scratchProject) return undefined;
  const m = remembered(store).byMachine[machineId];
  const v = m?.projects?.[projectId]?.worktree ?? m?.worktrees?.[projectId];
  return typeof v === "boolean" ? v : undefined;
}

export function rememberWorktree(machineId: string, projectId: string, worktree: boolean, store = defaultStore()) {
  if (!machineId || !projectId || projectId === scratchProject) return;
  const r = remembered(store);
  withTarget(r, machineId, projectId);
  const prev = r.byMachine[machineId];
  r.byMachine[machineId] = {
    ...prev,
    worktrees: { ...prev?.worktrees, [projectId]: worktree },
    projects: updateProjectChoice(prev, projectId, (cur) => ({ ...cur, worktree })),
  };
  writeRemembered(r, store);
}

export function forgetWorktree(machineId: string, projectId: string, store = defaultStore()) {
  if (!machineId || !projectId) return;
  const r = remembered(store);
  const prev = r.byMachine[machineId];
  if (!prev) return;
  const hadLegacy = Boolean(prev.worktrees && projectId in prev.worktrees);
  const hadProject = prev.projects?.[projectId]?.worktree !== undefined;
  if (!hadLegacy && !hadProject) return;
  const worktrees = { ...prev.worktrees };
  delete worktrees[projectId];
  r.byMachine[machineId] = {
    ...prev,
    worktrees: Object.keys(worktrees).length > 0 ? worktrees : undefined,
    projects: updateProjectChoice(prev, projectId, ({ worktree: _w, ...rest }) => rest),
  };
  writeRemembered(r, store);
}

export function rememberedBranch(machineId: string, projectId: string, store = defaultStore()): ProjectBranchChoice {
  if (!machineId || !projectId || projectId === scratchProject) return { base: undefined, fromRemote: undefined };
  const pc = remembered(store).byMachine[machineId]?.projects?.[projectId];
  return {
    base: pc?.base || undefined,
    fromRemote: typeof pc?.fromRemote === "boolean" ? pc.fromRemote : undefined,
  };
}

export function rememberBranch(machineId: string, projectId: string, branch: ProjectBranchChoice, store = defaultStore()) {
  if (!machineId || !projectId || projectId === scratchProject) return;
  const r = remembered(store);
  withTarget(r, machineId, projectId);
  const prev = r.byMachine[machineId];
  r.byMachine[machineId] = {
    ...prev,
    projects: updateProjectChoice(prev, projectId, (cur) => ({
      ...cur,
      base: branch.base !== undefined ? branch.base || undefined : cur.base,
      fromRemote: branch.fromRemote !== undefined ? branch.fromRemote : cur.fromRemote,
    })),
  };
  writeRemembered(r, store);
}

export function clearBranchBase(machineId: string, projectId: string, store = defaultStore()) {
  if (!machineId || !projectId || projectId === scratchProject) return;
  const r = remembered(store);
  const prev = r.byMachine[machineId];
  if (!prev?.projects?.[projectId]?.base) return;
  r.byMachine[machineId] = {
    ...prev,
    projects: updateProjectChoice(prev, projectId, ({ base: _b, ...rest }) => rest),
  };
  writeRemembered(r, store);
}

export function rememberedSelection(machineId: string, projectId?: string, store = defaultStore()): SavedModelSelection | undefined {
  if (!machineId) return undefined;
  const m = remembered(store).byMachine[machineId];
  if (projectId && m?.projects?.[projectId]?.sel?.instanceId) {
    return m.projects[projectId]!.sel;
  }
  return m?.sel;
}

export function rememberSelection(
  machineId: string,
  projectId: string,
  sel: SavedModelSelection,
  effort?: string,
  store = defaultStore(),
) {
  const cleaned = cleanSelection(sel);
  if (!machineId || !cleaned) return;
  const r = remembered(store);
  withTarget(r, machineId, projectId || undefined);
  if (effort) r.effort = effort;
  const prev = r.byMachine[machineId];
  r.byMachine[machineId] = {
    ...prev,
    sel: cleaned,
    projects: projectId ? updateProjectChoice(prev, projectId, (cur) => ({ ...cur, sel: cleaned })) : prev?.projects,
  };
  writeRemembered(r, store);
}

export function rememberedEffort(store = defaultStore()): string | undefined {
  return remembered(store).effort || undefined;
}

export function rememberEffort(effort: string, store = defaultStore()) {
  if (!effort) return;
  const r = remembered(store);
  if (r.effort === effort) return;
  r.effort = effort;
  writeRemembered(r, store);
}

export function rememberedMode(machineId: string, projectId?: string, store = defaultStore()): RuntimeMode | undefined {
  if (!machineId) return undefined;
  const m = remembered(store).byMachine[machineId];
  return (projectId ? m?.projects?.[projectId]?.mode : undefined) ?? m?.mode;
}

export function rememberMode(
  machineId: string,
  projectId: string,
  mode: RuntimeMode,
  store = defaultStore(),
  updateTarget = true,
) {
  if (!machineId) return;
  const r = remembered(store);
  if (updateTarget) withTarget(r, machineId, projectId || undefined);
  const prev = r.byMachine[machineId];
  r.byMachine[machineId] = {
    ...prev,
    mode,
    projects: projectId ? updateProjectChoice(prev, projectId, (cur) => ({ ...cur, mode })) : prev?.projects,
  };
  writeRemembered(r, store);
}

export function forgetProjectChoices(machineId: string, projectId: string, store = defaultStore()) {
  if (!machineId || !projectId) return;
  clearPendingCheckoutBranch(machineId, projectId);
  const r = remembered(store);
  const prev = r.byMachine[machineId];
  let changed = false;
  if (prev) {
    const worktrees = { ...prev.worktrees };
    if (projectId in worktrees) {
      delete worktrees[projectId];
      changed = true;
    }
    const projects = { ...prev.projects };
    if (projectId in projects) {
      delete projects[projectId];
      changed = true;
    }
    if (changed) {
      r.byMachine[machineId] = {
        ...prev,
        worktrees: Object.keys(worktrees).length > 0 ? worktrees : undefined,
        projects: Object.keys(projects).length > 0 ? projects : undefined,
      };
    }
  }
  if (r.byProject?.[projectId] === machineId) {
    const byProject = { ...r.byProject };
    delete byProject[projectId];
    r.byProject = Object.keys(byProject).length > 0 ? byProject : undefined;
    changed = true;
  }
  if (changed) writeRemembered(r, store);
}

export function remember(
  machineId: string,
  choice: Omit<MachineChoice, "worktrees" | "projects"> & {
    worktree?: boolean;
    base?: string;
    fromRemote?: boolean;
    effort?: string;
  },
  store = defaultStore(),
) {
  if (!machineId) return;
  const r = remembered(store);
  withTarget(r, machineId, choice.projectId);
  if (choice.effort) r.effort = choice.effort;
  const prev = r.byMachine[machineId];
  const sel = cleanSelection(choice.sel);
  const worktrees = { ...prev?.worktrees };
  if (choice.projectId && choice.projectId !== scratchProject && choice.worktree !== undefined) {
    worktrees[choice.projectId] = choice.worktree;
  }
  const pid = choice.projectId;
  const projects = pid
    ? updateProjectChoice(prev, pid, (cur) => ({
        ...cur,
        ...(pid !== scratchProject && choice.worktree !== undefined ? { worktree: choice.worktree } : {}),
        ...(pid !== scratchProject && choice.base !== undefined ? { base: choice.base || undefined } : {}),
        ...(pid !== scratchProject && choice.fromRemote !== undefined ? { fromRemote: choice.fromRemote } : {}),
        ...(sel ? { sel } : {}),
        ...(choice.mode !== undefined ? { mode: choice.mode } : {}),
      }))
    : prev?.projects;
  r.byMachine[machineId] = {
    ...prev,
    projectId: choice.projectId ?? prev?.projectId,
    sel: sel ?? prev?.sel,
    mode: choice.mode ?? prev?.mode,
    worktrees: Object.keys(worktrees).length > 0 ? worktrees : undefined,
    projects,
  };
  writeRemembered(r, store);
}

export function rememberedHer(machineId: string, store = defaultStore()): MachineChoice["herSel"] {
  if (!machineId) return undefined;
  return remembered(store).byMachine[machineId]?.herSel;
}

export function rememberHer(machineId: string, sel: SavedModelSelection, store = defaultStore()) {
  if (!machineId || !sel.model) return;
  const r = remembered(store);
  const prev = r.byMachine[machineId];
  r.byMachine[machineId] = { ...prev, herSel: { instanceId: sel.instanceId, model: sel.model, options: sel.options } };
  writeRemembered(r, store);
}

export function forgetHer(machineId: string, store = defaultStore()) {
  if (!machineId) return;
  const r = remembered(store);
  const prev = r.byMachine[machineId];
  if (!prev?.herSel) return;
  const next = { ...prev };
  delete next.herSel;
  r.byMachine[machineId] = next;
  writeRemembered(r, store);
}
