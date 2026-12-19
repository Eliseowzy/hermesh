import { parseGitRepoUrl } from "../gitLinks.ts";
import { createKeyedEntityStore, type KeyedEntityStore } from "./entityStore.ts";

// Two-tier client pull-request state & title registry:
// - Tier 1 (`l1Seeds`): synchronously populated from `Session.gitStatus` across all loaded sessions,
//   so known session PRs paint their exact status icon & title on frame 0 with zero RPCs.
// - Tier 2 (`store`): `KeyedEntityStore` with O(1) per-key listener buckets, single-rAF batching
//   (chunked at 32 refs/RPC), bounded LRU (2000 entries), and state-tiered TTLs.

export type PrStatusTone = "open" | "draft" | "merged" | "closed" | "unknown";

export type PrEntityInfo = {
  found: boolean;
  state: PrStatusTone;
  title: string;
  url: string;
  baseRef?: string;
  headRef?: string;
};

export type PrRequestItem = {
  host: string;
  owner: string;
  repo: string;
  number: number;
};

export type SessionTrackedPrLike = {
  number?: number;
  url?: string;
  state?: number;
  title?: string;
  baseRef?: string;
  headRef?: string;
  repoUrl?: string;
};

export type SessionGitStatusLike = {
  state?: number;
  branch?: string;
  targetRef?: string;
  repoUrl?: string;
  prNumber?: number;
  prUrl?: string;
  prState?: number;
  prTitle?: string;
  pullRequests?: readonly SessionTrackedPrLike[];
  members?: ReadonlyArray<{ status?: SessionGitStatusLike }>;
};

export type SessionLike = {
  gitStatus?: SessionGitStatusLike;
};

export type RpcResolvedPr = {
  host: string;
  owner: string;
  repo: string;
  number: number;
  url: string;
  state: number;
  title: string;
  baseRef: string;
  headRef: string;
  found: boolean;
};

export type ResolvePullRequestsFn = (req: {
  sessionId: string;
  machineId: string;
  refs: PrRequestItem[];
}) => Promise<{
  pullRequests: readonly RpcResolvedPr[];
  knownHosts?: readonly string[];
}>;

const TTL_OPEN_MS = 60_000;
const TTL_CLOSED_MS = 5 * 60_000;
const TTL_MERGED_MS = 15 * 60_000;
const RETRY_COOLDOWN_MS = 30_000;
const MAX_PR_RPC_BATCH = 32;

// Wire values from hermesh.session.v1.GitState and PullRequestState.
const GIT_STATE_MERGED = 5;
const PR_STATE_OPEN = 1;
const PR_STATE_DRAFT = 2;
const PR_STATE_MERGED = 3;
const PR_STATE_CLOSED = 4;

export function prEntityKey(host: string, owner: string, repo: string, number: number): string {
  const h = (host.trim() || "github.com").toLowerCase();
  const o = owner.trim().toLowerCase();
  const r = repo.trim().replace(/\.git$/i, "").toLowerCase();
  return `${h}/${o}/${r}#${number}`;
}

export function mapProtoPrState(prState: number | undefined, gitState?: number): PrStatusTone {
  switch (prState) {
    case PR_STATE_OPEN:
      return "open";
    case PR_STATE_DRAFT:
      return "draft";
    case PR_STATE_MERGED:
      return "merged";
    case PR_STATE_CLOSED:
      return "closed";
    default:
      return gitState === GIT_STATE_MERGED ? "merged" : "open";
  }
}

export function prTtlMs(v: PrEntityInfo): number {
  if (!v.found) return TTL_OPEN_MS;
  switch (v.state) {
    case "merged":
      return TTL_MERGED_MS;
    case "closed":
      return TTL_CLOSED_MS;
    default:
      return TTL_OPEN_MS;
  }
}

export type PrRegistry = {
  store: KeyedEntityStore<PrRequestItem, PrEntityInfo>;
  knownHosts: () => ReadonlySet<string>;
  getSync: (key: string) => PrEntityInfo | undefined;
  seedGitStatusSilently: (gs: SessionGitStatusLike | undefined) => void;
  syncSessions: (sessions: readonly SessionLike[]) => void;
  requestPr: (key: string, sessionId: string, machineId: string, item: PrRequestItem) => void;
};

export function createPrRegistry(resolveRpc: ResolvePullRequestsFn): PrRegistry {
  const hosts = new Set<string>(["github.com"]);
  const l1Seeds = new Map<string, PrEntityInfo>();
  let seenSessions = new WeakSet<object>();

  function extractSeeds(gs: SessionGitStatusLike | undefined): Array<{ key: string; info: PrEntityInfo }> {
    if (!gs) return [];
    const out: Array<{ key: string; info: PrEntityInfo }> = [];
    if (gs.repoUrl) {
      const repoParsed = parseGitRepoUrl(gs.repoUrl);
      if (repoParsed) hosts.add(repoParsed.host);
    }
    if (gs.members && gs.members.length > 0) {
      for (const m of gs.members) {
        out.push(...extractSeeds(m.status));
      }
    }
    const pushSeed = (
      num: number,
      url: string | undefined,
      rawState: number | undefined,
      fallbackGitState: number | undefined,
      rawTitle: string | undefined,
      baseRef: string | undefined,
      headRef: string | undefined,
    ) => {
      if (num <= 0 || !url) return;
      const prRepo = parseGitRepoUrl(url);
      if (!prRepo) return;
      hosts.add(prRepo.host);
      const key = prEntityKey(prRepo.host, prRepo.owner, prRepo.repo, num);
      const state = mapProtoPrState(rawState, fallbackGitState);
      const prev = store.get(key) ?? l1Seeds.get(key);
      const title = rawTitle?.trim() || prev?.title || "";
      const info: PrEntityInfo = {
        found: true,
        state,
        title,
        url,
        ...(baseRef ? { baseRef } : prev?.baseRef ? { baseRef: prev.baseRef } : {}),
        ...(headRef ? { headRef } : prev?.headRef ? { headRef: prev.headRef } : {}),
      };
      out.push({ key, info });
    };

    if (gs.pullRequests && gs.pullRequests.length > 0) {
      const singleFallbackState = gs.pullRequests.length === 1 ? gs.state : undefined;
      for (const pr of gs.pullRequests) {
        pushSeed(
          pr.number ?? 0,
          pr.url,
          pr.state,
          singleFallbackState,
          pr.title,
          pr.baseRef || undefined,
          pr.headRef || undefined,
        );
      }
      return out;
    }

    pushSeed(gs.prNumber ?? 0, gs.prUrl, gs.prState, gs.state, gs.prTitle, gs.targetRef, gs.branch);
    return out;
  }

  const store = createKeyedEntityStore<PrRequestItem, PrEntityInfo>({
    maxEntries: 2000,
    ttlMs: prTtlMs,
    retryCooldownMs: RETRY_COOLDOWN_MS,
    async fetchBatch(group, batch) {
      const [sessionId = "", machineId = ""] = group.split("\0");
      const entries = [...batch.entries()];
      const out = new Map<string, PrEntityInfo>();

      const chunks: Array<Array<[string, PrRequestItem]>> = [];
      for (let i = 0; i < entries.length; i += MAX_PR_RPC_BATCH) {
        chunks.push(entries.slice(i, i + MAX_PR_RPC_BATCH));
      }

      await Promise.all(
        chunks.map(async (chunk) => {
          const refs = chunk.map(([, item]) => item);
          const res = await resolveRpc({ sessionId, machineId, refs });
          if (res.knownHosts) {
            for (const h of res.knownHosts) {
              if (h) hosts.add(h.toLowerCase());
            }
          }
          const byKey = new Map<string, RpcResolvedPr>();
          for (const pr of res.pullRequests) {
            byKey.set(prEntityKey(pr.host, pr.owner, pr.repo, pr.number), pr);
          }
          for (const [k, item] of chunk) {
            const hit = byKey.get(k);
            const prevSeed = l1Seeds.get(k);
            if (hit && hit.found) {
              const info: PrEntityInfo = {
                found: true,
                state: mapProtoPrState(hit.state),
                title: hit.title?.trim() || prevSeed?.title || "",
                url: hit.url || `https://${item.host}/${item.owner}/${item.repo}/pull/${item.number}`,
                ...(hit.baseRef ? { baseRef: hit.baseRef } : {}),
                ...(hit.headRef ? { headRef: hit.headRef } : {}),
              };
              l1Seeds.set(k, info);
              out.set(k, info);
            } else if (prevSeed?.found) {
              out.set(k, prevSeed);
            } else {
              out.set(k, {
                found: false,
                state: "unknown",
                title: "",
                url: `https://${item.host}/${item.owner}/${item.repo}/pull/${item.number}`,
              });
            }
          }
        }),
      );

      return out;
    },
    onErrorFallback: (key, item) =>
      l1Seeds.get(key) ?? {
        found: false,
        state: "unknown",
        title: "",
        url: `https://${item.host}/${item.owner}/${item.repo}/pull/${item.number}`,
      },
  });

  return {
    store,
    knownHosts: () => hosts,

    getSync(key: string): PrEntityInfo | undefined {
      if (!key) return undefined;
      return store.get(key) ?? l1Seeds.get(key);
    },

    seedGitStatusSilently(gs: SessionGitStatusLike | undefined) {
      for (const seeded of extractSeeds(gs)) {
        const prev = l1Seeds.get(seeded.key);
        if (
          prev &&
          prev.state === seeded.info.state &&
          prev.title === seeded.info.title &&
          prev.url === seeded.info.url
        ) {
          continue;
        }
        l1Seeds.set(seeded.key, seeded.info);
      }
    },

    syncSessions(sessions: readonly SessionLike[]) {
      for (const s of sessions) {
        if (seenSessions.has(s)) continue;
        seenSessions.add(s);
        for (const seeded of extractSeeds(s.gitStatus)) {
          const prevL1 = l1Seeds.get(seeded.key);
          const prevStore = store.get(seeded.key);
          const current = prevStore ?? prevL1;
          if (
            current &&
            current.state === seeded.info.state &&
            current.title === seeded.info.title &&
            current.url === seeded.info.url
          ) {
            continue;
          }
          l1Seeds.set(seeded.key, seeded.info);
          store.set(seeded.key, seeded.info, seeded.info.title ? undefined : 0);
        }
      }
      if (l1Seeds.size > 4000) {
        const dropCount = l1Seeds.size - 3000;
        let i = 0;
        for (const k of l1Seeds.keys()) {
          l1Seeds.delete(k);
          if (++i >= dropCount) break;
        }
        seenSessions = new WeakSet<object>();
      }
    },

    requestPr(key: string, sessionId: string, machineId: string, item: PrRequestItem) {
      if (!key) return;
      const seed = l1Seeds.get(key);
      if (seed && seed.found && seed.title && !store.get(key)) {
        store.set(key, seed);
        return;
      }
      store.request(key, `${sessionId}\0${machineId}`, item);
    },
  };
}
