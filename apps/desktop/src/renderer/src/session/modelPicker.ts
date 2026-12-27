/** Minimal provider shape needed by the inline agent switcher helpers. */
export interface SwitcherProvider {
  readonly instanceId: string;
}

/** Pick the provider whose models are currently shown in the non-search view. */
export function resolveActiveProvider<T extends SwitcherProvider>(
  usable: readonly T[],
  selectedId: string,
  sessionInstanceId: string,
): T | undefined {
  return (
    usable.find((p) => p.instanceId === selectedId) ??
    usable.find((p) => p.instanceId === sessionInstanceId) ??
    usable[0]
  );
}

/** Up to `limit` other providers previewed as stacked mini-logos in the collapsed agent switcher row. */
export function otherProvidersPreview<T extends SwitcherProvider>(
  usable: readonly T[],
  activeId: string | undefined,
  limit = 3,
): T[] {
  return usable.filter((p) => p.instanceId !== activeId).slice(0, limit);
}

/** Vertical keyboard navigation index for the expanded inline agent list. */
export function stepAgentOptionIndex(currentIndex: number, total: number, key: string): number {
  if (total <= 0) return -1;
  const clamped = Math.min(total - 1, Math.max(0, currentIndex));
  if (key === "ArrowDown") return (clamped + 1) % total;
  if (key === "ArrowUp") return (clamped - 1 + total) % total;
  if (key === "Home") return 0;
  if (key === "End") return total - 1;
  return -1;
}

/** Whether the single-row agent switcher should be shown (hidden for single agent or active search). */
export function showAgentSwitcher(usableCount: number, query: string): boolean {
  return usableCount > 1 && query.trim() === "";
}
