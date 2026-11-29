export interface ReleaseTarget {
  sessionId: string;
  title?: string;
  sizeBytes: bigint | number;
  sizeError?: string;
}

export interface ReleaseOneResult {
  released: boolean;
  error?: string;
}

export interface ReleaseProgress<T extends ReleaseTarget = ReleaseTarget> {
  total: number;
  completed: number;
  releasedCount: number;
  keptCount: number;
  failedCount: number;
  freedBytes: number;
  totalBytes: number;
  current: T | null;
  stopping: boolean;
  force: boolean;
}

export interface ReleaseSummary {
  releasedIds: string[];
  releasedCount: number;
  keptCount: number;
  failedCount: number;
  freedBytes: number;
  stopped: boolean;
  firstError?: string;
}

export async function releaseWorkspacesWithProgress<T extends ReleaseTarget>(opts: {
  targets: T[];
  force: boolean;
  releaseOne: (target: T, force: boolean) => Promise<ReleaseOneResult>;
  onProgress: (progress: ReleaseProgress<T>) => void;
  onReleased?: (target: T) => void;
  shouldStop: () => boolean;
  formatError: (err: unknown) => string;
}): Promise<ReleaseSummary> {
  const { targets, force, releaseOne, onProgress, onReleased, shouldStop, formatError } = opts;
  const totalBytes = targets.reduce((n, w) => n + Number(w.sizeBytes), 0);
  const releasedIds: string[] = [];
  let completed = 0;
  let releasedCount = 0;
  let keptCount = 0;
  let failedCount = 0;
  let freedBytes = 0;
  let stopped = false;
  let firstError: string | undefined;

  const emit = (current: T | null) => {
    onProgress({
      total: targets.length,
      completed,
      releasedCount,
      keptCount,
      failedCount,
      freedBytes,
      totalBytes,
      current,
      stopping: shouldStop(),
      force,
    });
  };

  for (const target of targets) {
    if (shouldStop()) {
      stopped = true;
      break;
    }
    emit(target);
    try {
      const res = await releaseOne(target, force);
      if (res.released) {
        releasedCount++;
        freedBytes += Number(target.sizeBytes);
        releasedIds.push(target.sessionId);
        onReleased?.(target);
      } else if (res.error) {
        failedCount++;
        firstError ??= res.error;
      } else {
        keptCount++;
      }
      completed++;
      emit(null);
    } catch (err) {
      failedCount++;
      firstError ??= formatError(err);
      completed++;
      emit(null);
      break;
    }
  }

  return {
    releasedIds,
    releasedCount,
    keptCount,
    failedCount,
    freedBytes,
    stopped,
    firstError,
  };
}
