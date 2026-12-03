// Keyed external entity cache with O(1) per-key subscriptions, rAF frame batching,
// singleflight deduplication, tiered TTLs, and bounded LRU eviction.

export type EntityCacheOptions<Item, Value> = {
  /** Maximum cached entries before evicting least-recently-used keys. */
  maxEntries?: number;
  /** How long an entry stays fresh (ms); Infinity keeps terminal entries until LRU eviction. */
  ttlMs: (value: Value) => number;
  /** Minimum cooldown before re-asking an in-flight or failed key (ms). */
  retryCooldownMs?: number;
  /** Executes one coalesced batch for a group and returns resolved values by key. */
  fetchBatch: (group: string, batch: ReadonlyMap<string, Item>) => Promise<ReadonlyMap<string, Value>>;
  /** Fallback value stored when `fetchBatch` rejects and no previous value exists. */
  onErrorFallback?: (key: string, item: Item) => Value | undefined;
};

type CacheRecord<V> = {
  value: V;
  expiresAt: number;
};

const scheduleFrame: (cb: () => void) => void =
  typeof requestAnimationFrame === "function"
    ? (cb) => {
        requestAnimationFrame(cb);
      }
    : (cb) => {
        queueMicrotask(cb);
      };

export type KeyedEntityStore<Item, Value> = {
  get: (key: string) => Value | undefined;
  set: (key: string, value: Value, customTtlMs?: number) => void;
  subscribe: (key: string, listener: () => void) => () => void;
  request: (key: string, group: string, item: Item) => void;
  flushNow: () => void;
  clear: () => void;
  size: () => number;
  /** Exposed for benchmarks/tests: total listener invocations since creation or reset. */
  stats: () => { notifications: number; batches: number; keysFetched: number };
};

export function createKeyedEntityStore<Item, Value>(opts: EntityCacheOptions<Item, Value>): KeyedEntityStore<Item, Value> {
  const maxEntries = opts.maxEntries ?? 2500;
  const retryCooldownMs = opts.retryCooldownMs ?? 10_000;

  const cache = new Map<string, CacheRecord<Value>>();
  const listenersByKey = new Map<string, Set<() => void>>();
  const queuedByGroup = new Map<string, Map<string, Item>>();
  const inFlightKeys = new Set<string>();
  const askedAt = new Map<string, number>();

  let frameScheduled = false;
  let notifications = 0;
  let batches = 0;
  let keysFetched = 0;

  function notifyKey(key: string) {
    const subs = listenersByKey.get(key);
    if (!subs || subs.size === 0) return;
    for (const fn of subs) {
      notifications++;
      fn();
    }
  }

  function notifyKeys(keys: Iterable<string>) {
    const unique = new Set(keys);
    for (const k of unique) notifyKey(k);
  }

  function putRecord(key: string, value: Value, customTtlMs?: number): boolean {
    const prev = cache.get(key);
    const ttl = customTtlMs ?? opts.ttlMs(value);
    const expiresAt = ttl === Infinity ? Infinity : Date.now() + Math.max(0, ttl);
    // Refresh LRU order.
    if (prev !== undefined) cache.delete(key);
    cache.set(key, { value, expiresAt });
    while (cache.size > maxEntries) {
      const oldest = cache.keys().next().value;
      if (oldest === undefined) break;
      cache.delete(oldest);
      askedAt.delete(oldest);
    }
    return prev === undefined || !Object.is(prev.value, value);
  }

  async function runGroup(group: string, batch: Map<string, Item>) {
    batches++;
    keysFetched += batch.size;
    const changedKeys: string[] = [];
    try {
      const resolved = await opts.fetchBatch(group, batch);
      for (const [k, v] of resolved) {
        if (putRecord(k, v)) changedKeys.push(k);
      }
    } catch {
      if (opts.onErrorFallback) {
        for (const [k, item] of batch) {
          if (!cache.has(k)) {
            const fb = opts.onErrorFallback(k, item);
            if (fb !== undefined && putRecord(k, fb, retryCooldownMs)) changedKeys.push(k);
          }
        }
      }
    } finally {
      for (const k of batch.keys()) inFlightKeys.delete(k);
    }
    if (changedKeys.length > 0) notifyKeys(changedKeys);
  }

  function flushNow() {
    frameScheduled = false;
    if (queuedByGroup.size === 0) return;
    const snapshot = [...queuedByGroup.entries()];
    queuedByGroup.clear();
    for (const [group, batch] of snapshot) {
      for (const k of batch.keys()) inFlightKeys.add(k);
      void runGroup(group, batch);
    }
  }

  return {
    get(key: string): Value | undefined {
      if (!key) return undefined;
      const rec = cache.get(key);
      return rec?.value;
    },

    set(key: string, value: Value, customTtlMs?: number) {
      if (!key) return;
      if (putRecord(key, value, customTtlMs)) notifyKey(key);
    },

    subscribe(key: string, listener: () => void): () => void {
      if (!key) return () => {};
      let set = listenersByKey.get(key);
      if (!set) {
        set = new Set();
        listenersByKey.set(key, set);
      }
      set.add(listener);
      return () => {
        const cur = listenersByKey.get(key);
        if (!cur) return;
        cur.delete(listener);
        if (cur.size === 0) listenersByKey.delete(key);
      };
    },

    request(key: string, group: string, item: Item) {
      if (!key || inFlightKeys.has(key)) return;
      const now = Date.now();
      const rec = cache.get(key);
      if (rec && now < rec.expiresAt) return;
      if (!rec) {
        const lastAsk = askedAt.get(key);
        if (lastAsk !== undefined && now - lastAsk < retryCooldownMs) return;
      }
      askedAt.set(key, now);
      let g = queuedByGroup.get(group);
      if (!g) {
        g = new Map();
        queuedByGroup.set(group, g);
      }
      if (g.has(key)) return;
      g.set(key, item);
      if (!frameScheduled) {
        frameScheduled = true;
        scheduleFrame(flushNow);
      }
    },

    flushNow,

    clear() {
      cache.clear();
      queuedByGroup.clear();
      inFlightKeys.clear();
      askedAt.clear();
    },

    size: () => cache.size,
    stats: () => ({ notifications, batches, keysFetched }),
  };
}
