import { useCallback, useEffect, useSyncExternalStore } from "react";
import type { Session } from "@hermesh/proto/session";
import { sessions } from "../api";
import {
  createPrRegistry,
  prEntityKey,
  type PrEntityInfo,
  type PrRequestItem,
  type SessionGitStatusLike,
} from "./githubRefsCore";

export { prEntityKey, type PrEntityInfo, type PrRequestItem, type PrStatusTone } from "./githubRefsCore";

const prRegistry = createPrRegistry((req) => sessions.resolvePullRequests(req));

export const knownGitHubHosts = () => prRegistry.knownHosts();
export const getCachedPrSync = (key: string) => prRegistry.getSync(key);
export const seedSessionGitStatus = (gs: SessionGitStatusLike | undefined) => prRegistry.seedGitStatusSilently(gs);
export const syncKnownPrsFromSessions = (list: readonly Session[]) => prRegistry.syncSessions(list);

/**
 * Subscribes to a single pull request's status and title by canonical `host/owner/repo#number` key.
 * Coalesces uncached lookups across the current animation frame into a single `ResolvePullRequests` batch RPC.
 */
export function usePullRequestInfo(
  item: PrRequestItem | null,
  sessionId: string,
  machineId: string,
): PrEntityInfo | undefined {
  const key = item ? prEntityKey(item.host, item.owner, item.repo, item.number) : "";
  useEffect(() => {
    if (key && item) {
      prRegistry.requestPr(key, sessionId, machineId, item);
    }
  }, [key, sessionId, machineId, item?.host, item?.owner, item?.repo, item?.number]);

  const subscribe = useCallback(
    (listener: () => void) => (key ? prRegistry.store.subscribe(key, listener) : () => {}),
    [key],
  );
  const snapshot = useCallback(() => (key ? prRegistry.getSync(key) : undefined), [key]);
  return useSyncExternalStore(subscribe, snapshot);
}
