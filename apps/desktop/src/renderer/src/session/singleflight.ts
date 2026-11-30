/**
 * Coalesces concurrent async operations sharing the same key so only one
 * in-flight call runs per key at a time; once settled, later calls run fresh.
 */
export function createKeyedSingleflight<T = void>() {
  const inflight = new Map<string, Promise<T>>();
  return {
    run(key: string, fn: () => Promise<T>): Promise<T> {
      const existing = inflight.get(key);
      if (existing) return existing;
      const p = fn().finally(() => {
        if (inflight.get(key) === p) inflight.delete(key);
      });
      inflight.set(key, p);
      return p;
    },
    has(key: string): boolean {
      return inflight.has(key);
    },
  };
}
