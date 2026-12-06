import type { MigrationRunningPolicy } from "@hermesh/proto/local";
import type { ModelSelection } from "@hermesh/proto/session";

export type MigrationJobPhase =
  | "waiting"
  | "preparing"
  | "transferring"
  | "restoring"
  | "finalizing"
  | "completed"
  | "cancelled"
  | "failed";

export interface MigrationJob {
  migrationId: string;
  sourceSessionId: string;
  targetMachineId: string;
  targetMachineName: string;
  targetProjectId?: string;
  targetModel?: ModelSelection;
  runningPolicy?: MigrationRunningPolicy;
  excludePaths: string[];
  allowLargeTransfer: boolean;
  queuedPrompt: string;
  /** Whether queuedPrompt was already sent in the MigrateSessionRequest itself. */
  queuedPromptDispatchedByServer: boolean;
  phase: MigrationJobPhase;
  bytesTransferred: number;
  bytesTotal: number;
  newSessionId?: string;
  error?: string;
  skippedIgnoredFiles?: string[];
  updatedAt: number;
}

export interface OversizeDecisionLike {
  effectiveLimitBytes: bigint | number;
  baseChangesBytes: bigint | number;
  oversizeFiles: ReadonlyArray<{ path: string; sizeBytes: bigint | number }>;
}

export function isMigrationActivePhase(phase: MigrationJobPhase | undefined): boolean {
  return phase === "waiting" || phase === "preparing" || phase === "transferring" || phase === "restoring" || phase === "finalizing";
}

/**
 * The move "Abandon move" is offered for: one that pauses the session and that this window is
 * not driving (drivenHere: it shows that move's own banner). Its outcome need not be unknown
 * yet: when the device that started it quit, the machine keeps the session paused for 30
 * minutes or more before it gives up, and until then abandoning is the only way out.
 */
export function abandonableMigrationId(lineage: { pendingMigrationId?: string } | undefined, drivenHere: boolean): string {
  return drivenHere ? "" : lineage?.pendingMigrationId || "";
}

export function formatMigrationBytes(bytes: number | bigint): string {
  const n = typeof bytes === "bigint" ? Number(bytes) : bytes;
  if (!Number.isFinite(n) || n <= 0) return "0 B";
  const units = ["B", "KB", "MB", "GB"];
  let v = n;
  let i = 0;
  while (v >= 1024 && i < units.length - 1) {
    v /= 1024;
    i++;
  }
  return v >= 10 || i === 0 ? `${Math.round(v)} ${units[i]}` : `${v.toFixed(1)} ${units[i]}`;
}

export function computeOversizeRemaining(
  decision: OversizeDecisionLike,
  skippedPaths: ReadonlySet<string>,
): { remainingBytes: number; effectiveLimit: number; fits: boolean; unskippedOversize: string[] } {
  const effectiveLimit = Number(decision.effectiveLimitBytes);
  const singleCap = 100 * 1024 * 1024;
  let remainingBytes = Number(decision.baseChangesBytes);
  const unskippedOversize: string[] = [];
  for (const f of decision.oversizeFiles) {
    const sz = Number(f.sizeBytes);
    if (!skippedPaths.has(f.path)) {
      remainingBytes += sz;
      if (sz > singleCap || (effectiveLimit > 0 && sz > effectiveLimit)) {
        unskippedOversize.push(f.path);
      }
    }
  }
  const fits = effectiveLimit > 0 && remainingBytes <= effectiveLimit && unskippedOversize.length === 0;
  return { remainingBytes, effectiveLimit, fits, unskippedOversize };
}
