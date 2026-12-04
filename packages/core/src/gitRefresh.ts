import { GitState, PullRequestState, SessionStatus, type Session } from "@hermesh/proto/session";
import { isActive, isHerConversation, needsAttention, updatedDate } from "./sessions";

export const GIT_REFRESH_BUDGET = 20;
export const GIT_REFRESH_INSPECT_COOLDOWN_MS = 5_000;
export const GIT_REFRESH_SWEEP_THROTTLE_MS = 1_500;
export const GIT_REFRESH_COALESCE_MS = 80;
export const GIT_REFRESH_REMOTE_RECENCY_MS = 7 * 24 * 60 * 60 * 1000;
export const GIT_REFRESH_LOCAL_RECENCY_MS = 48 * 60 * 60 * 1000;

/**
 * Whether a settled session is in a non-terminal Git/PR state whose delivery status
 * can still advance externally. Her conversations, projectless non-PR sessions,
 * clean Q&A sessions, and merged/closed PR sessions are terminal and excluded.
 */
export function needsGitRefresh(s: Session): boolean {
  if (isHerConversation(s)) return false;
  if (
    isActive(s) ||
    s.status === SessionStatus.WAITING_INPUT ||
    s.status === SessionStatus.ARCHIVED ||
    s.status === SessionStatus.UNSPECIFIED
  ) {
    return false;
  }
  const gs = s.gitStatus;
  const prNum = gs?.prNumber ?? 0;
  const hasPR = prNum > 0 || Boolean(gs?.prUrl);
  if (!s.projectId && !hasPR) return false;

  const st = gs?.state ?? GitState.UNSPECIFIED;
  if (st === GitState.DIRTY || st === GitState.UNPUSHED) return true;

  const prState = gs?.prState ?? PullRequestState.UNSPECIFIED;
  if (prState === PullRequestState.MERGED || prState === PullRequestState.CLOSED) return false;
  if (prState === PullRequestState.OPEN || prState === PullRequestState.DRAFT || hasPR) return true;

  return st === GitState.UNSPECIFIED || st === GitState.PUSHED;
}

/**
 * Whether a session's next expected transition can happen on a remote host
 * (pushed branch awaiting PR creation/merge, or an open/draft PR).
 */
export function isRemotePendingGit(s: Session): boolean {
  const gs = s.gitStatus;
  const st = gs?.state ?? GitState.UNSPECIFIED;
  if (st === GitState.DIRTY || st === GitState.UNPUSHED) return false;
  const prState = gs?.prState ?? PullRequestState.UNSPECIFIED;
  if (prState === PullRequestState.MERGED || prState === PullRequestState.CLOSED) return false;
  return (
    prState === PullRequestState.OPEN ||
    prState === PullRequestState.DRAFT ||
    (gs?.prNumber ?? 0) > 0 ||
    Boolean(gs?.prUrl) ||
    st === GitState.PUSHED
  );
}

export type GitRefreshSelectionOptions = {
  selectedId?: string | null;
  focusedIds?: Iterable<string>;
  visibleIds?: Iterable<string>;
  unreachable?: ReadonlySet<string>;
  machineIds?: ReadonlySet<string> | null;
  refreshedAt?: ReadonlyMap<string, number>;
  cooldownMs?: number;
  now?: Date;
  applyRecency?: boolean;
  force?: boolean;
  limit?: number;
};

/**
 * Selects up to `limit` non-terminal sessions for Git/PR refresh using strict
 * attention + recency priority tiers:
 *   Tier 0: Actively focused/inspected sessions (`selectedId` + `focusedIds`), unbounded age
 *   Tier 1: Viewport-visible sessions with open/draft PR or pushed branch, unbounded age
 *   Tier 2: Viewport-visible sessions with local dirty/unpushed/unspecified state (<= 7d when recency applies)
 *   Tier 3: Off-screen recently active (<= 7d) open/draft PR or pushed sessions
 *   Tier 4: Off-screen recently modified (<= 48h) dirty/unpushed/unspecified sessions
 * Within each tier, sessions are ordered newest `updatedAt` first.
 */
export function selectGitRefreshBatch(
  sessions: readonly Session[],
  opts: GitRefreshSelectionOptions = {},
): string[] {
  const limit = opts.limit ?? GIT_REFRESH_BUDGET;
  if (limit <= 0 || sessions.length === 0) return [];

  const focused = new Set<string>();
  if (opts.selectedId) focused.add(opts.selectedId);
  if (opts.focusedIds) {
    for (const id of opts.focusedIds) {
      if (id) focused.add(id);
    }
  }
  const visible = new Set<string>();
  if (opts.visibleIds) {
    for (const id of opts.visibleIds) {
      if (id) visible.add(id);
    }
  }

  const nowMs = (opts.now ?? new Date()).getTime();
  const applyRecency = opts.applyRecency ?? false;
  const cooldownMs = opts.cooldownMs ?? GIT_REFRESH_INSPECT_COOLDOWN_MS;

  type Candidate = {
    id: string;
    tier: number;
    isPrimarySelected: boolean;
    updatedMs: number;
    index: number;
  };
  const candidates: Candidate[] = [];
  const seen = new Set<string>();

  for (let i = 0; i < sessions.length; i++) {
    const s = sessions[i];
    if (!s.sessionId || seen.has(s.sessionId)) continue;
    seen.add(s.sessionId);

    if (opts.unreachable?.has(s.machineId)) continue;
    if (opts.machineIds && opts.machineIds.size > 0 && !opts.machineIds.has(s.machineId)) continue;
    if (!needsGitRefresh(s)) continue;

    if (!opts.force && opts.refreshedAt) {
      const last = opts.refreshedAt.get(s.sessionId);
      if (last !== undefined && nowMs - last < cooldownMs) continue;
    }

    const updatedMs = updatedDate(s).getTime();
    const ageMs = Math.max(0, nowMs - updatedMs);
    const isFocused = focused.has(s.sessionId);
    if (!isFocused && needsAttention(s)) continue;
    const isVisible = visible.has(s.sessionId);
    const remotePending = isRemotePendingGit(s);

    let tier: number;
    if (isFocused) {
      tier = 0;
    } else if (isVisible && remotePending) {
      tier = 1;
    } else if (isVisible) {
      if (applyRecency && ageMs > GIT_REFRESH_REMOTE_RECENCY_MS) continue;
      tier = 2;
    } else if (remotePending) {
      if (applyRecency && ageMs > GIT_REFRESH_REMOTE_RECENCY_MS) continue;
      tier = 3;
    } else {
      if (applyRecency && ageMs > GIT_REFRESH_LOCAL_RECENCY_MS) continue;
      tier = 4;
    }

    candidates.push({
      id: s.sessionId,
      tier,
      isPrimarySelected: s.sessionId === opts.selectedId,
      updatedMs,
      index: i,
    });
  }

  candidates.sort((a, b) => {
    if (a.tier !== b.tier) return a.tier - b.tier;
    if (a.isPrimarySelected !== b.isPrimarySelected) return a.isPrimarySelected ? -1 : 1;
    if (a.updatedMs !== b.updatedMs) return b.updatedMs - a.updatedMs;
    return a.index - b.index;
  });

  return candidates.slice(0, limit).map((c) => c.id);
}

/**
 * Convenience wrapper compatible with existing call sites; prioritizes selected
 * session and remote-pending PR/pushed sessions ordered newest-first.
 */
export function sessionsNeedingGitRefresh(
  sessions: readonly Session[],
  selectedId?: string | null,
  limit = GIT_REFRESH_BUDGET,
): string[] {
  return selectGitRefreshBatch(sessions, { selectedId, limit });
}

export type GitRefreshSnapshot = {
  ready: boolean;
  sessions: readonly Session[];
  selectedId?: string | null;
  visibleIds?: ReadonlySet<string>;
  unreachable?: ReadonlySet<string>;
};

export type GitRefreshRpcParams = {
  sessionIds: string[];
  syncRemote: boolean;
  force: boolean;
};

export type GitRefreshSchedulerOptions = {
  getSnapshot: () => GitRefreshSnapshot;
  runRpc: (params: GitRefreshRpcParams) => Promise<readonly string[] | void>;
  nowFn?: () => number;
  budget?: number;
  inspectCooldownMs?: number;
  sweepThrottleMs?: number;
  coalesceMs?: number;
};

export type GitRefreshScheduler = {
  /** High-priority on-demand refresh for actively inspected session(s) (hover, click, preview, search). */
  inspect: (ids: string | Iterable<string>, opts?: { force?: boolean }) => Promise<void>;
  /** Budgeted priority sweep on focus, foreground, view open, or machine reconnect. */
  sweep: (opts?: { machineId?: string; force?: boolean; resetCooldown?: boolean }) => Promise<void>;
  /** Cancels any pending timer on teardown. */
  dispose: () => void;
};

/**
 * Unified priority + budget scheduler shared across surfaces:
 * - Micro-batches bursts within `coalesceMs` (80ms)
 * - Never drops requests arriving while an RPC is in flight (queues & drains immediately after)
 * - Dispatches P0 `inspect` batches with `syncRemote: true` ahead of ambient sweeps
 * - Only records per-session cooldown for IDs that actually succeeded (rolls back on error or offline skip)
 */
export function createGitRefreshScheduler(options: GitRefreshSchedulerOptions): GitRefreshScheduler {
  const nowFn = options.nowFn ?? Date.now;
  const budget = options.budget ?? GIT_REFRESH_BUDGET;
  const inspectCooldownMs = options.inspectCooldownMs ?? GIT_REFRESH_INSPECT_COOLDOWN_MS;
  const sweepThrottleMs = options.sweepThrottleMs ?? GIT_REFRESH_SWEEP_THROTTLE_MS;
  const coalesceMs = options.coalesceMs ?? GIT_REFRESH_COALESCE_MS;

  const refreshedAt = new Map<string, number>();
  const pendingInspect = new Set<string>();
  const pendingMachines = new Set<string>();
  let pendingFullSweep = false;
  let pendingForce = false;
  let pendingResetCooldown = false;
  let lastFocusSweepMs = 0;

  let timer: ReturnType<typeof setTimeout> | null = null;
  let inFlight = false;
  let disposed = false;
  let drainResolvers: Array<() => void> = [];

  const resolveIdle = () => {
    if (inFlight || timer !== null || hasPendingWork()) return;
    const waiters = drainResolvers;
    drainResolvers = [];
    for (const r of waiters) r();
  };

  const hasPendingWork = () =>
    pendingInspect.size > 0 || pendingFullSweep || pendingMachines.size > 0;

  const waitForDrain = (): Promise<void> =>
    new Promise<void>((resolve) => {
      if (disposed || (!inFlight && timer === null && !hasPendingWork())) {
        resolve();
        return;
      }
      drainResolvers.push(resolve);
    });

  const scheduleFlush = (immediate: boolean) => {
    if (disposed || inFlight) return;
    if (immediate) {
      if (timer !== null) {
        clearTimeout(timer);
        timer = null;
      }
      void flush();
      return;
    }
    if (timer !== null) return;
    timer = setTimeout(() => {
      timer = null;
      void flush();
    }, coalesceMs);
  };

  const flush = async (): Promise<void> => {
    if (disposed || inFlight) return;
    const snap = options.getSnapshot();
    if (!snap.ready) {
      // Keep pending flags intact so the next sweep/inspect after ready drains them.
      const waiters = drainResolvers;
      drainResolvers = [];
      for (const r of waiters) r();
      return;
    }

    const nowMs = nowFn();
    if (pendingResetCooldown) {
      pendingResetCooldown = false;
      refreshedAt.clear();
    }

    // 1. Drain P0 direct-attention inspections first with `syncRemote: true` unless `force` merges everything.
    if (pendingInspect.size > 0 && !pendingForce) {
      const requested = Array.from(pendingInspect);
      pendingInspect.clear();
      const byId = new Map(snap.sessions.map((s) => [s.sessionId, s]));
      const ids: string[] = [];
      for (const id of requested) {
        const s = byId.get(id);
        if (!s) continue;
        if (snap.unreachable?.has(s.machineId)) continue;
        if (!needsGitRefresh(s)) continue;
        const last = refreshedAt.get(id);
        if (last !== undefined && nowMs - last < inspectCooldownMs) continue;
        ids.push(id);
        if (ids.length >= budget) break;
      }
      if (ids.length > 0) {
        await executeRpc(ids, true, false, nowMs);
        if (!disposed && hasPendingWork()) {
          scheduleFlush(true);
        } else {
          resolveIdle();
        }
        return;
      }
    }

    // 2. Drain pending sweep (and any force-combined inspect IDs).
    if (!pendingFullSweep && pendingMachines.size === 0 && pendingInspect.size === 0) {
      resolveIdle();
      return;
    }

    const force = pendingForce;
    const fullSweep = pendingFullSweep;
    const machineFilter = fullSweep || pendingMachines.size === 0 ? null : new Set(pendingMachines);
    const focusedIds = Array.from(pendingInspect);

    pendingInspect.clear();
    pendingMachines.clear();
    pendingFullSweep = false;
    pendingForce = false;

    const ids = selectGitRefreshBatch(snap.sessions, {
      selectedId: snap.selectedId,
      focusedIds,
      visibleIds: snap.visibleIds,
      unreachable: snap.unreachable,
      machineIds: machineFilter,
      refreshedAt,
      cooldownMs: inspectCooldownMs,
      now: new Date(nowMs),
      applyRecency: true,
      force,
      limit: budget,
    });

    if (ids.length > 0) {
      await executeRpc(ids, force, force, nowMs);
    }

    if (!disposed && hasPendingWork()) {
      scheduleFlush(true);
    } else {
      resolveIdle();
    }
  };

  const executeRpc = async (ids: string[], syncRemote: boolean, force: boolean, startMs: number) => {
    inFlight = true;
    const prevStamps = new Map<string, number | undefined>();
    for (const id of ids) {
      prevStamps.set(id, refreshedAt.get(id));
      refreshedAt.set(id, startMs);
    }
    try {
      const returnedIds = await options.runRpc({ sessionIds: ids, syncRemote, force });
      if (Array.isArray(returnedIds)) {
        const returnedSet = new Set(returnedIds);
        for (const id of ids) {
          if (!returnedSet.has(id)) {
            const prev = prevStamps.get(id);
            if (prev === undefined) refreshedAt.delete(id);
            else refreshedAt.set(id, prev);
          }
        }
      }
    } catch {
      for (const [id, prev] of prevStamps) {
        if (prev === undefined) refreshedAt.delete(id);
        else refreshedAt.set(id, prev);
      }
    } finally {
      inFlight = false;
    }
  };

  return {
    inspect(ids, opts) {
      if (disposed) return Promise.resolve();
      const list = typeof ids === "string" ? [ids] : Array.from(ids);
      let added = false;
      for (const id of list) {
        if (id) {
          pendingInspect.add(id);
          added = true;
        }
      }
      if (!added) return Promise.resolve();
      if (opts?.force) pendingForce = true;
      const p = waitForDrain();
      scheduleFlush(Boolean(opts?.force));
      return p;
    },

    sweep(opts) {
      if (disposed) return Promise.resolve();
      const nowMs = nowFn();
      const force = Boolean(opts?.force);
      if (opts?.resetCooldown && !force) {
        if (nowMs - lastFocusSweepMs < sweepThrottleMs) {
          return waitForDrain();
        }
        lastFocusSweepMs = nowMs;
      }
      if (opts?.resetCooldown || force) {
        pendingResetCooldown = true;
      }
      if (force) {
        pendingForce = true;
      }
      if (opts?.machineId) {
        pendingMachines.add(opts.machineId);
      } else {
        pendingFullSweep = true;
      }
      const p = waitForDrain();
      scheduleFlush(force);
      return p;
    },

    dispose() {
      disposed = true;
      if (timer !== null) {
        clearTimeout(timer);
        timer = null;
      }
      pendingInspect.clear();
      pendingMachines.clear();
      pendingFullSweep = false;
      const waiters = drainResolvers;
      drainResolvers = [];
      for (const r of waiters) r();
    },
  };
}
