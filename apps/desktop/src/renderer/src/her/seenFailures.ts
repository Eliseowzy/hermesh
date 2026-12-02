import { useSyncExternalStore } from "react";
import type { RoutineSeenFailures } from "@hermesh/her-client";

const STORAGE_KEY = "her-seen-routine-failures";
const EMPTY: RoutineSeenFailures = Object.freeze({});

type StoreMap = Record<string, Record<string, string>>;

let loaded = false;
let data: StoreMap = {};
const listeners = new Set<() => void>();

function scopeKey(machineId: string, botId: string): string {
  return `${machineId}:${botId}`;
}

function defaultStorage(): Storage | null {
  try {
    return typeof localStorage === "undefined" ? null : localStorage;
  } catch {
    return null;
  }
}

function ensureLoaded(storage: Storage | null = defaultStorage()): void {
  if (loaded) return;
  loaded = true;
  if (!storage) return;
  try {
    const raw = storage.getItem(STORAGE_KEY);
    if (!raw) return;
    const parsed = JSON.parse(raw) as unknown;
    if (!parsed || typeof parsed !== "object" || Array.isArray(parsed)) return;
    const next: StoreMap = {};
    for (const [k, v] of Object.entries(parsed as Record<string, unknown>)) {
      if (!v || typeof v !== "object" || Array.isArray(v)) continue;
      const entries: Record<string, string> = {};
      for (const [rk, rv] of Object.entries(v as Record<string, unknown>)) {
        if (typeof rv === "string") entries[rk] = rv;
      }
      if (Object.keys(entries).length > 0) next[k] = entries;
    }
    data = next;
  } catch {
    data = {};
  }
}

function persist(storage: Storage | null = defaultStorage()): void {
  if (!storage) return;
  try {
    storage.setItem(STORAGE_KEY, JSON.stringify(data));
  } catch {
    // Best-effort persistence: in-memory state still clears the dot for this session.
  }
}

function subscribe(listener: () => void): () => void {
  listeners.add(listener);
  return () => listeners.delete(listener);
}

/** Snapshot of seen failed runs (`routineId -> last_run.started`) for one assistant. */
export function getSeenRoutineFailures(machineId: string, botId: string, storage?: Storage | null): RoutineSeenFailures {
  ensureLoaded(storage);
  return data[scopeKey(machineId, botId)] ?? EMPTY;
}

/** Marks a routine's failed run as seen by the owner, clearing its unread warning indicator. */
export function markRoutineFailureSeen(machineId: string, botId: string, routineId: string, started: string, storage?: Storage | null): void {
  if (!machineId || !botId || !routineId || !started) return;
  ensureLoaded(storage);
  const key = scopeKey(machineId, botId);
  const current = data[key];
  if (current?.[routineId] === started) return;
  data = { ...data, [key]: { ...(current ?? {}), [routineId]: started } };
  persist(storage);
  for (const listener of listeners) listener();
}

/** Subscribes a component to seen routine failures for one assistant. */
export function useSeenRoutineFailures(machineId: string, botId: string): RoutineSeenFailures {
  return useSyncExternalStore(
    subscribe,
    () => getSeenRoutineFailures(machineId, botId),
    () => EMPTY,
  );
}

/** Resets the in-memory cache; intended for tests. */
export function resetSeenRoutineFailuresForTest(): void {
  loaded = false;
  data = {};
}
