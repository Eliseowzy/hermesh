import { Code, ConnectError } from "@connectrpc/connect";

export type JoinWaitResult = {
  done: boolean;
  matchRequired: boolean;
  approvedBy: string;
  expired: boolean;
};

/**
 * Polls LocalService.WaitJoin until approved or expired, riding through brief
 * Code.Unavailable errors (such as a hermeshd restart or transient relay blip)
 * instead of aborting the join flow.
 */
export async function waitForJoinApproval(
  waitJoin: (req: { code: string }, opt: { signal: AbortSignal }) => Promise<JoinWaitResult>,
  code: string,
  signal: AbortSignal,
  expiredMessage: string,
  opts: { retryDelayMs?: number; maxUnavailableMs?: number; now?: () => number } = {},
): Promise<JoinWaitResult> {
  const retryDelayMs = opts.retryDelayMs ?? 1_000;
  const maxUnavailableMs = opts.maxUnavailableMs ?? 30_000;
  const now = opts.now ?? Date.now;
  let unavailableSince: number | null = null;
  for (;;) {
    try {
      const w = await waitJoin({ code }, { signal });
      unavailableSince = null;
      if (w.done) return w;
      if (w.expired) throw new Error(expiredMessage);
    } catch (e) {
      if (signal.aborted) throw e;
      if (e instanceof ConnectError && e.code === Code.Unavailable) {
        const t = now();
        unavailableSince ??= t;
        if (t - unavailableSince < maxUnavailableMs) {
          await abortableDelay(retryDelayMs, signal);
          if (signal.aborted) throw e;
          continue;
        }
      }
      throw e;
    }
  }
}

/** True when ConfirmJoin failed because the pending join is gone or exhausted its tries. */
export function isTerminalConfirmJoinError(e: unknown): boolean {
  return e instanceof ConnectError && (e.code === Code.NotFound || e.code === Code.PermissionDenied);
}

function abortableDelay(ms: number, signal: AbortSignal): Promise<void> {
  return new Promise((resolve) => {
    if (signal.aborted) return resolve();
    const onAbort = () => {
      clearTimeout(timer);
      resolve();
    };
    const timer = setTimeout(() => {
      signal.removeEventListener("abort", onAbort);
      resolve();
    }, ms);
    signal.addEventListener("abort", onAbort, { once: true });
  });
}
