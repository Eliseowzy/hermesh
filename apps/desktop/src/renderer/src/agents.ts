import { useEffect, useRef, useSyncExternalStore } from "react";
import type { Machine } from "@hermesh/proto/local";
import { local } from "./api";

// This Mac's coding agents are checked (each CLI run) only when something
// needs to know, never in the background: a page showing them asks, or the
// window regains focus while an agent is still waiting on sign-in or models.

const FOCUS_COOLDOWN_MS = 1500;
const LOGIN_WAIT_TTL_MS = 10 * 60_000;
const PENDING_LOGINS_KEY = "hermesh.pendingLogins";

const lastCheckedAt = new Map<string, number>();

export function checkAgentsNow(machineId?: string, minIntervalMs = 0) {
  const key = machineId ?? "";
  const now = Date.now();
  if (minIntervalMs > 0 && now - (lastCheckedAt.get(key) ?? 0) < minIntervalMs) return;
  lastCheckedAt.set(key, now);
  void local.checkAgents(machineId ? { machineId } : {}).catch(() => {});
}

let focusInit = false;
let windowActive = typeof document !== "undefined" ? document.hasFocus() && document.visibilityState === "visible" : true;
const focusListeners = new Set<() => void>();

function initFocusTracking() {
  if (focusInit || typeof window === "undefined") return;
  focusInit = true;
  const activate = () => {
    if (document.visibilityState === "hidden") return;
    const wasActive = windowActive;
    windowActive = true;
    if (!wasActive) focusListeners.forEach((fn) => fn());
  };
  const deactivate = () => {
    windowActive = false;
  };
  window.hermesh?.onWindowFocus?.((focused) => {
    if (focused) activate();
    else deactivate();
  });
  window.addEventListener("focus", activate);
  window.addEventListener("blur", deactivate);
  document.addEventListener("visibilitychange", () => {
    if (document.visibilityState === "visible") activate();
    else deactivate();
  });
}

function onWindowRegainFocus(fn: () => void): () => void {
  initFocusTracking();
  focusListeners.add(fn);
  return () => {
    focusListeners.delete(fn);
  };
}

const loginListeners = new Set<() => void>();
let loginStorageInit = false;
let cachedLoginsRaw = "";
let cachedLogins: Record<string, number> = {};

function readPendingLogins(): Record<string, number> {
  if (typeof localStorage === "undefined") return cachedLogins;
  if (!loginStorageInit) {
    loginStorageInit = true;
    if (typeof window !== "undefined") {
      window.addEventListener("storage", (e) => {
        if (e.key === PENDING_LOGINS_KEY || e.key === null) loginListeners.forEach((fn) => fn());
      });
    }
  }
  try {
    const raw = localStorage.getItem(PENDING_LOGINS_KEY) ?? "";
    if (raw === cachedLoginsRaw) return cachedLogins;
    cachedLoginsRaw = raw;
    const parsed = raw ? (JSON.parse(raw) as Record<string, unknown>) : {};
    const now = Date.now();
    const out: Record<string, number> = {};
    for (const [k, v] of Object.entries(parsed)) {
      if (typeof v === "number" && now - v < LOGIN_WAIT_TTL_MS) out[k] = v;
    }
    cachedLogins = out;
    return out;
  } catch {
    return cachedLogins;
  }
}

function writePendingLogins(next: Record<string, number>) {
  cachedLogins = next;
  try {
    if (Object.keys(next).length === 0) {
      cachedLoginsRaw = "";
      localStorage.removeItem(PENDING_LOGINS_KEY);
    } else {
      cachedLoginsRaw = JSON.stringify(next);
      localStorage.setItem(PENDING_LOGINS_KEY, cachedLoginsRaw);
    }
  } catch {
    // Storage may be unavailable in restricted contexts; in-memory state still works.
  }
  loginListeners.forEach((fn) => fn());
}

export function noteLoginStarted(agent: string) {
  if (!agent) return;
  const cur = readPendingLogins();
  writePendingLogins({ ...cur, [agent]: Date.now() });
}

export function clearLoginStarted(agent: string) {
  const cur = readPendingLogins();
  if (!(agent in cur)) return;
  const next = { ...cur };
  delete next[agent];
  writePendingLogins(next);
}

function subscribeLogins(fn: () => void) {
  loginListeners.add(fn);
  return () => {
    loginListeners.delete(fn);
  };
}

export function useLoginPending(agent: string): boolean {
  return useSyncExternalStore(
    subscribeLogins,
    () => Boolean(agent && readPendingLogins()[agent]),
    () => false,
  );
}

/**
 * Checks coding agents once a page showing them opens, and again when the
 * window regains focus (e.g. returning from Terminal or the browser).
 */
export function useCheckAgents(on = true, machineId?: string, checkOnMount = true) {
  useEffect(() => {
    if (!on) return;
    if (checkOnMount) checkAgentsNow(machineId);
    return onWindowRegainFocus(() => checkAgentsNow(machineId, FOCUS_COOLDOWN_MS));
  }, [on, machineId, checkOnMount]);
}

/**
 * Has the machine look up its providers' latest releases once a page showing updates opens, and again when it
 * knows none (it restarted while the page is open): never in the background.
 */
export function useLookUpReleases(on: boolean, m: Machine) {
  const machineId = m.machineId;
  const known = !!m.status?.providerMaintenance.some((c) => c.targetVersion);
  useEffect(() => {
    if (on) void local.checkAgents({ machineId, updates: true }).catch(() => { /* Only a hint: the page shows no update until a lookup succeeds. */ });
  }, [on, machineId, known]);
}

/**
 * Keeps rechecking in the active window while a Terminal sign-in launched from
 * Hermesh is still pending, and rechecks on window focus whenever this Mac has
 * an installed agent still waiting on sign-in or model discovery.
 */
export function useWatchPendingAgents(localMachine: Machine | undefined) {
  const agents = localMachine?.status?.agents;
  const pendingMap = useSyncExternalStore(subscribeLogins, readPendingLogins, () => cachedLogins);
  const pendingNames = Object.keys(pendingMap);

  useEffect(() => {
    if (!agents) return;
    for (const a of agents) {
      if (a.available && a.loggedIn && pendingMap[a.name]) clearLoginStarted(a.name);
    }
  }, [agents, pendingMap]);

  const waitingTerminal = Boolean(
    localMachine &&
      pendingNames.some((name) => {
        const a = agents?.find((x) => x.name === name);
        return !a || !a.loggedIn;
      }),
  );
  useRecheckAgents(waitingTerminal);

  const ref = useRef(localMachine);
  ref.current = localMachine;
  useEffect(() => {
    return onWindowRegainFocus(() => {
      const m = ref.current;
      const list = m?.status?.agents;
      if (!m || !list) return;
      const needsRecheck =
        Object.keys(readPendingLogins()).length > 0 ||
        !list.some((a) => a.available && !a.disabled) ||
        list.some((a) => a.available && !a.disabled && (!a.loggedIn || (a.models.length === 0 && a.modelsState !== "unsupported")));
      if (needsRecheck) checkAgentsNow(undefined, FOCUS_COOLDOWN_MS);
    });
  }, []);
}

/**
 * Refreshes account rate limits once when Limits opens, for this Mac and any
 * online remote machines. Each machine is asked at most once per mount; stale
 * cached limits stay visible while fresh ones load.
 */
export function useCheckLimits(machines: readonly Machine[]) {
  const asked = useRef(new Set<string>());
  useEffect(() => {
    for (const m of machines) {
      const key = m.local ? "" : m.machineId;
      if ((!m.local && !m.online) || asked.current.has(key)) continue;
      asked.current.add(key);
      void local.checkAgents(m.local ? { limits: true } : { machineId: m.machineId, limits: true }).catch(() => {});
    }
  }, [machines]);
}

/** Checks them again every few seconds while on: waiting for a sign-in in Terminal. */
export function useRecheckAgents(on: boolean) {
  useEffect(() => {
    if (!on) return;
    const id = setInterval(() => checkAgentsNow(undefined, 2000), 3000);
    return () => clearInterval(id);
  }, [on]);
}
