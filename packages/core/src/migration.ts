import type { Machine, Project } from "@hermesh/proto/local";
import { SessionStatus, type Session } from "@hermesh/proto/session";
import { isHerConversation } from "./sessions";
import { SCRATCH_PROJECT } from "./composer";

export type MigrationBlockReason =
  | "her_unsupported"
  | "scratch_unsupported"
  | "source_archived"
  | "source_offline"
  | "target_offline"
  | "target_paused"
  | "target_outdated"
  | "target_no_git"
  | "project_missing"
  | "no_ready_agent"
  | "target_disk_low";

export type MigrationPreflight =
  | { level: "same" }
  | { level: "blocked"; reason: MigrationBlockReason; projectId?: string }
  | {
      level: "resolve";
      targetProjectId: string;
      needsAgentSwitch: boolean;
      fallbackAgents: string[];
      isRunning: boolean;
      isWaitingInput: boolean;
    }
  | { level: "ready"; targetProjectId: string };

/** Minimum free disk bytes (1 GiB) below which hover preflight already flags a machine as low-disk. */
export const MIGRATION_MIN_FREE_BYTES = 1024n * 1024n * 1024n;

/**
 * Matches a source session's project to a registered project on targetMachineId.
 *
 * Matching priority (docs/session-migration.md D6):
 * 1. Scratch session ("__scratch__") -> always maps to "__scratch__".
 * 2. Normalized Git origin URL (canonicalRemote) match; if multiple, prefers same projectId.
 * 3. Git initial root commit (rootCommit) match; if multiple, prefers same projectId.
 * 4. For legacy machines without repoIdentity yet, falls back to same projectId only if both are git repos.
 */
export function matchTargetProject(
  session: Pick<Session, "machineId" | "projectId">,
  targetMachineId: string,
  projects: readonly Project[],
): Project | undefined {
  if (session.projectId === SCRATCH_PROJECT) {
    return undefined;
  }
  const srcProj = projects.find((p) => p.machineId === session.machineId && p.projectId === session.projectId);
  const candidates = projects.filter((p) => p.machineId === targetMachineId);
  if (candidates.length === 0) return undefined;

  const pickBest = (list: Project[]): Project | undefined => {
    if (list.length === 0) return undefined;
    return list.find((p) => p.projectId === session.projectId) ?? list[0];
  };

  const srcRemote = srcProj?.repoIdentity?.canonicalRemote?.trim() ?? "";
  if (srcRemote) {
    const matched = candidates.filter((p) => (p.repoIdentity?.canonicalRemote?.trim() ?? "") === srcRemote);
    if (matched.length > 0) return pickBest(matched);
  }

  const srcRoot = srcProj?.repoIdentity?.rootCommit?.trim() ?? "";
  if (srcRoot) {
    const matched = candidates.filter((p) => (p.repoIdentity?.rootCommit?.trim() ?? "") === srcRoot);
    if (matched.length > 0) return pickBest(matched);
  }

  // Fallback when source or target machine is older and does not yet report repoIdentity:
  // allow exact projectId match only when neither side contradicts with a different repoIdentity.
  const sameName = candidates.find((p) => p.projectId === session.projectId);
  if (sameName && srcProj?.repo && sameName.repo) {
    const dstRemote = sameName.repoIdentity?.canonicalRemote?.trim() ?? "";
    const dstRoot = sameName.repoIdentity?.rootCommit?.trim() ?? "";
    if ((srcRemote && dstRemote && srcRemote !== dstRemote) || (srcRoot && dstRoot && srcRoot !== dstRoot)) {
      return undefined;
    }
    return sameName;
  }
  return undefined;
}

/** Ready (installed, signed-in, enabled) coding agents on a machine, in display order. */
export function readyMigrationAgents(machine: Machine | undefined): string[] {
  const agents = machine?.status?.agents ?? [];
  return agents
    .filter((a) => a.available && a.loggedIn && !a.disabled && a.name !== "" && a.name !== "her")
    .map((a) => a.name);
}

/**
 * Pure 0ms preflight check used during sidebar drag hover, context menus, and iPhone action sheets
 * (docs/session-migration.md §3.4).
 */
export function evaluateMigrationTarget(
  session: Session,
  targetMachine: Machine | undefined,
  sourceMachine: Machine | undefined,
  projects: readonly Project[],
): MigrationPreflight {
  if (!targetMachine) return { level: "blocked", reason: "target_offline" };
  if (session.machineId === targetMachine.machineId) return { level: "same" };

  // V1 scope: Her conversations stay out of scope with an explicit extension point (docs/session-migration.md §4.9).
  if (isHerConversation(session)) {
    return { level: "blocked", reason: "her_unsupported" };
  }
  // Sessions without a project share one folder per machine and cannot be separated safely yet.
  if (session.projectId === SCRATCH_PROJECT) {
    return { level: "blocked", reason: "scratch_unsupported" };
  }
  // An archived session may have no files left on its machine; it is unarchived first.
  if (session.status === SessionStatus.ARCHIVED) {
    return { level: "blocked", reason: "source_archived" };
  }

  if (sourceMachine && !sourceMachine.online && !sourceMachine.local) {
    return { level: "blocked", reason: "source_offline" };
  }
  if (!targetMachine.online && !targetMachine.local) {
    return { level: "blocked", reason: "target_offline" };
  }
  if (targetMachine.status?.paused) {
    return { level: "blocked", reason: "target_paused" };
  }

  const targetAbilities = targetMachine.status?.abilities ?? [];
  if (targetAbilities.length > 0 && !targetAbilities.includes("session_migration")) {
    return { level: "blocked", reason: "target_outdated" };
  }
  const sourceAbilities = sourceMachine?.status?.abilities ?? [];
  if (sourceAbilities.length > 0 && !sourceAbilities.includes("session_migration")) {
    return { level: "blocked", reason: "target_outdated" };
  }

  if (targetAbilities.length > 0 && !targetAbilities.includes("git")) {
    return { level: "blocked", reason: "target_no_git" };
  }

  const targetProject = matchTargetProject(session, targetMachine.machineId, projects);
  if (!targetProject) {
    return { level: "blocked", reason: "project_missing", projectId: session.projectId };
  }

  const freeBytes = targetMachine.status?.diskFreeBytes ?? 0n;
  if (freeBytes > 0n && freeBytes < MIGRATION_MIN_FREE_BYTES) {
    return { level: "blocked", reason: "target_disk_low" };
  }

  const readyAgents = readyMigrationAgents(targetMachine);
  if (readyAgents.length === 0) {
    return { level: "blocked", reason: "no_ready_agent" };
  }

  const sourceAgent = session.agent || session.modelSelection?.instanceId || "";
  const needsAgentSwitch = !sourceAgent || !readyAgents.includes(sourceAgent);
  const isRunning =
    session.status === SessionStatus.RUNNING ||
    session.status === SessionStatus.PREPARING ||
    session.status === SessionStatus.QUEUED;
  const isWaitingInput = session.status === SessionStatus.WAITING_INPUT;
  const targetProjectId = targetProject.projectId;

  if (needsAgentSwitch || isRunning || isWaitingInput) {
    return {
      level: "resolve",
      targetProjectId,
      needsAgentSwitch,
      fallbackAgents: readyAgents,
      isRunning,
      isWaitingInput,
    };
  }

  return { level: "ready", targetProjectId };
}

export type ContinueOnMenuTarget = {
  machine: Machine;
  preflight: Exclude<MigrationPreflight, { level: "same" }>;
};

export type ContinueOnMenuState =
  | { kind: "hidden" }
  | { kind: "disabled"; reason: "scratch_unsupported" | "source_offline" | "no_online_env" }
  | { kind: "submenu"; targets: ContinueOnMenuTarget[] };

/**
 * Computes the "Continue On" submenu state for a session:
 * - hidden for archived sessions, Her conversations, or single-machine workspaces;
 * - disabled at parent level when the session itself cannot move (scratch / source offline)
 *   or when no other paired environment is currently online;
 * - submenu of online target environments (local first, then alphabetical), with any
 *   target-specific preflight block carried on each target so the UI can disable and explain it.
 */
export function evaluateContinueOnMenu(
  session: Session,
  machines: readonly Machine[],
  projects: readonly Project[],
): ContinueOnMenuState {
  if (session.status === SessionStatus.ARCHIVED || isHerConversation(session)) {
    return { kind: "hidden" };
  }
  const others = machines
    .filter((m) => m.machineId !== session.machineId)
    .sort((a, b) => Number(b.local) - Number(a.local) || a.machineName.localeCompare(b.machineName));
  if (others.length === 0) {
    return { kind: "hidden" };
  }
  if (session.projectId === SCRATCH_PROJECT) {
    return { kind: "disabled", reason: "scratch_unsupported" };
  }
  const sourceMachine = machines.find((m) => m.machineId === session.machineId);
  if (sourceMachine && !sourceMachine.online && !sourceMachine.local) {
    return { kind: "disabled", reason: "source_offline" };
  }
  const onlineOthers = others.filter((m) => m.online || m.local);
  if (onlineOthers.length === 0) {
    return { kind: "disabled", reason: "no_online_env" };
  }
  const targets: ContinueOnMenuTarget[] = [];
  for (const tm of onlineOthers) {
    const pre = evaluateMigrationTarget(session, tm, sourceMachine, projects);
    if (pre.level !== "same") {
      targets.push({ machine: tm, preflight: pre });
    }
  }
  return targets.length > 0 ? { kind: "submenu", targets } : { kind: "disabled", reason: "no_online_env" };
}
