export type ExternalSignerStatus = {
  initialized?: boolean;
  signedOut?: boolean;
  removed?: boolean;
  signer?: {
    connected?: boolean;
    busy?: boolean;
  };
} | null;

export type TimerHandle = ReturnType<typeof setTimeout>;

export function followExternalSigner(opts: {
  token: "win" | "linux";
  getStatus: () => ExternalSignerStatus;
  setBusy: (busy: boolean) => void;
  readyLinuxSigner: () => void;
  startWindowsSigner: () => void;
  initialDelayMs?: number;
  maxDelayMs?: number;
  setTimer?: (fn: () => void, ms: number) => TimerHandle;
  clearTimer?: (id: TimerHandle) => void;
}): { update: () => void; wake: () => void; stop: () => void } {
  const initialDelay = opts.initialDelayMs ?? 2_000;
  const maxDelay = opts.maxDelayMs ?? 60_000;
  const setTimer = opts.setTimer ?? setTimeout;
  const clearTimer = opts.clearTimer ?? clearTimeout;

  let told = false;
  let stopped = false;
  let retry: TimerHandle | undefined;
  let delay = initialDelay;

  const cancelRetry = () => {
    if (retry !== undefined) {
      clearTimer(retry);
      retry = undefined;
    }
  };

  const needsWindowsStart = (st: ExternalSignerStatus): boolean =>
    opts.token === "win" && !!st?.initialized && !st.signedOut && !st.removed && !st.signer?.connected;

  const arm = () => {
    if (stopped || retry !== undefined) return;
    retry = setTimer(() => {
      retry = undefined;
      if (stopped) return;
      if (!needsWindowsStart(opts.getStatus())) {
        delay = initialDelay;
        return;
      }
      opts.startWindowsSigner();
      delay = Math.min(delay * 2, maxDelay);
      arm();
    }, delay);
  };

  const update = () => {
    if (stopped) return;
    const st = opts.getStatus();
    opts.setBusy(!!st?.signer?.busy);
    if (opts.token === "linux" && !told && st?.initialized) {
      told = true;
      opts.readyLinuxSigner();
    }
    if (opts.token === "win") {
      if (needsWindowsStart(st)) {
        arm();
      } else {
        cancelRetry();
        delay = initialDelay;
      }
    }
  };

  const wake = () => {
    if (stopped || !needsWindowsStart(opts.getStatus())) return;
    cancelRetry();
    delay = initialDelay;
    opts.startWindowsSigner();
    delay = Math.min(delay * 2, maxDelay);
    arm();
  };

  const stop = () => {
    stopped = true;
    cancelRetry();
  };

  return { update, wake, stop };
}
