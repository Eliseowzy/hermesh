// Pure eligibility and guardrail model for the in-app GitHub star prompt.
// Structurally typed so `node --test` runs directly without bundling @hermesh/proto.

export const STAR_DISMISSED_KEY = "hermesh.github-star.dismissed";
export const REGULAR_COMPLETED_SESSIONS_THRESHOLD = 3;
export const REGULAR_COMPLETED_TURNS_THRESHOLD = 5;
export const DEFAULT_STAR_IDLE_MS = 15_000;
export const ARCHIVE_STAR_IDLE_MS = 2_000;
export const THANKS_VISIBLE_MS = 4_000;

// Matches SessionStatus in @hermesh/proto/session.
const STATUS_QUEUED = 1;
const STATUS_PREPARING = 2;
const STATUS_RUNNING = 3;
const STATUS_IDLE = 4;
const STATUS_ARCHIVED = 5;
const STATUS_CRASHED = 8;
const STATUS_WAITING_INPUT = 9;

export interface StarSessionLike {
  sessionId: string;
  machineId: string;
  agent: string;
  createdBy: string;
  status: number;
  queueHeld?: boolean;
  activeBackgroundCount?: number;
  updatedAt?: { seconds: bigint; nanos?: number };
  modelSelection?: { instanceId?: string };
  lineage?: { parentSessionId?: string; relationship?: string };
  progress?: {
    turnCount?: number;
    lastFailure?: { kind?: number; message?: string };
  };
}

export interface StarClientLike {
  clientId: string;
  herMachineId: string;
}

export interface StarMachineLike {
  machineId: string;
  local: boolean;
}

export interface StarStatusLike {
  initialized?: boolean;
  signedOut?: boolean;
  machineOnly?: boolean;
  localMachineId?: string;
}

export type KeyValueStorage = Pick<Storage, "getItem" | "setItem">;

/** Returns true when already dismissed or when storage cannot read/persist a dismissal. */
export function isStarDismissed(storage: KeyValueStorage | undefined): boolean {
  if (!storage) return true;
  try {
    return storage.getItem(STAR_DISMISSED_KEY) === "1";
  } catch {
    return true;
  }
}

/** Saves the permanent dismissal; returns false if storage refused the write. */
export function dismissStarPrompt(storage: KeyValueStorage | undefined): boolean {
  if (!storage) return false;
  try {
    storage.setItem(STAR_DISMISSED_KEY, "1");
    return storage.getItem(STAR_DISMISSED_KEY) === "1";
  } catch {
    return false;
  }
}

/** Ensures storage can actually persist a dismissal before we ever ask. */
export function canPersistStarDismissal(storage: KeyValueStorage | undefined): boolean {
  if (!storage) return false;
  const probe = `${STAR_DISMISSED_KEY}.probe`;
  try {
    storage.setItem(probe, "1");
    if ("removeItem" in storage && typeof (storage as Storage).removeItem === "function") {
      (storage as Storage).removeItem(probe);
    }
    return true;
  } catch {
    return false;
  }
}

function isHerSession(s: StarSessionLike): boolean {
  return s.agent === "her" || s.modelSelection?.instanceId === "her";
}

function herParent(s: StarSessionLike): string | undefined {
  return s.lineage?.relationship === "her" && s.lineage.parentSessionId ? s.lineage.parentSessionId : undefined;
}

function isRunning(s: StarSessionLike): boolean {
  return (
    s.status === STATUS_QUEUED ||
    s.status === STATUS_PREPARING ||
    s.status === STATUS_RUNNING ||
    (s.status === STATUS_IDLE && (s.activeBackgroundCount ?? 0) > 0)
  );
}

function hasUnsuccessfulEnd(s: StarSessionLike): boolean {
  return s.status === STATUS_CRASHED || s.status === STATUS_WAITING_INPUT || s.progress?.lastFailure !== undefined;
}

function updatedMs(s: StarSessionLike): number {
  const ts = s.updatedAt;
  if (!ts || ts.seconds <= 0n) return 0;
  return Number(ts.seconds) * 1000 + Math.floor((ts.nanos ?? 0) / 1_000_000);
}

/** A session that finished at least one turn cleanly, without failing or being interrupted. */
export function isCleanlyCompletedSession(s: StarSessionLike): boolean {
  if (s.status !== STATUS_IDLE && s.status !== STATUS_ARCHIVED) return false;
  if (isRunning(s) || hasUnsuccessfulEnd(s)) return false;
  return (s.progress?.turnCount ?? 0) >= 1;
}

export interface StarQualificationInput {
  sessions: readonly StarSessionLike[];
  clients: readonly StarClientLike[];
  machines: readonly StarMachineLike[];
  localMachineId?: string;
}

/**
 * Whether the person has experienced enough value to be asked once for a GitHub star:
 * 1. Her successfully dispatched at least 1 coding-agent task on this computer that finished cleanly; OR
 * 2. Regular depth: at least 3 cleanly completed sessions (or 5 completed turns across clean sessions).
 */
export function qualifiesForStarPrompt({ sessions, clients, machines, localMachineId }: StarQualificationInput): boolean {
  const herClientIds = new Set(clients.filter((c) => c.herMachineId !== "").map((c) => c.clientId));
  const localMachineIds = new Set(machines.filter((m) => m.local).map((m) => m.machineId));
  if (localMachineId) localMachineIds.add(localMachineId);

  const unsettledParents = new Set<string>();
  for (const s of sessions) {
    const parent = herParent(s);
    if (parent && s.status !== STATUS_ARCHIVED && (isRunning(s) || hasUnsuccessfulEnd(s))) {
      unsettledParents.add(parent);
    }
  }

  let completedSessions = 0;
  let completedTurns = 0;

  for (const s of sessions) {
    if (!isCleanlyCompletedSession(s)) continue;
    if (!isHerSession(s) && localMachineIds.has(s.machineId) && (herClientIds.has(s.createdBy) || Boolean(herParent(s)))) {
      return true;
    }
    if (isHerSession(s) && unsettledParents.has(s.sessionId)) continue;
    completedSessions++;
    completedTurns += s.progress?.turnCount ?? 0;
  }

  return completedSessions >= REGULAR_COMPLETED_SESSIONS_THRESHOLD || completedTurns >= REGULAR_COMPLETED_TURNS_THRESHOLD;
}

export interface StarGuardInput {
  status: StarStatusLike | null | undefined;
  sessions: readonly StarSessionLike[];
  pairingsCount: number;
  hasSheet: boolean;
  searching: boolean;
  hasScreenPanel: boolean;
  herWaits: number;
}

/**
 * Guardrails for showing the star card: only on an initialized, signed-in trusted desktop with no
 * dialogs, pairing requests, pending agent questions, or fresh failure/interruption.
 */
export function canShowStarPromptNow({
  status,
  sessions,
  pairingsCount,
  hasSheet,
  searching,
  hasScreenPanel,
  herWaits,
}: StarGuardInput): boolean {
  if (!status?.initialized || status.signedOut || status.machineOnly) return false;
  if (hasSheet || searching || hasScreenPanel || pairingsCount > 0 || herWaits > 0) return false;

  const visible = sessions.filter((s) => s.status !== STATUS_ARCHIVED);
  if (visible.some((s) => s.status === STATUS_WAITING_INPUT || (s.status === STATUS_QUEUED && Boolean(s.queueHeld)))) return false;

  let latest: StarSessionLike | undefined;
  let latestMs = -Infinity;
  for (const s of visible) {
    const ms = updatedMs(s);
    if (ms > latestMs) {
      latestMs = ms;
      latest = s;
    }
  }
  if (latest && hasUnsuccessfulEnd(latest)) return false;
  return true;
}

let archiveSignaled = false;
const archiveListeners = new Set<() => void>();

export function noteStarArchive() {
  archiveSignaled = true;
  archiveListeners.forEach((fn) => fn());
}

export function clearStarArchive() {
  archiveSignaled = false;
  archiveListeners.forEach((fn) => fn());
}

export function hasStarArchiveSignal(): boolean {
  return archiveSignaled;
}

export function onStarArchiveChange(fn: () => void): () => void {
  archiveListeners.add(fn);
  return () => {
    archiveListeners.delete(fn);
  };
}
