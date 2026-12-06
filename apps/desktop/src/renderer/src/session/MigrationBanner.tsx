import { useTranslation } from "react-i18next";
import type { MigrationJob } from "../migration";

/**
 * Top in-place migration status banner below the session toolbar.
 * All lifecycle states (waiting -> progress -> green settled -> persistent red error / cancelled)
 * morph in-place inside this exact slot so the user's gaze never jumps across the screen.
 */
export function MigrationBanner({
  job,
  onCancel,
  onRetry,
  onDismiss,
}: {
  job: MigrationJob;
  onCancel: () => void;
  onRetry: () => void;
  onDismiss: () => void;
}) {
  const { t } = useTranslation("session");
  const name = job.targetMachineName;

  if (job.phase === "completed") {
    return (
      <div className="mig-banner done" role="status" data-testid="migration-banner">
        <span className="mig-icon" aria-hidden="true">✓</span>
        <span className="mig-msg">{t("migration.doneTitle", { name })}</span>
      </div>
    );
  }

  if (job.phase === "cancelled") {
    return (
      <div className="mig-banner cancelled" role="status" data-testid="migration-banner">
        <span className="mig-msg">{t("migration.cancelledTitle")}</span>
      </div>
    );
  }

  if (job.phase === "failed") {
    return (
      <div className="mig-banner failed" role="alert" data-testid="migration-banner">
        <span className="mig-dot" aria-hidden="true" />
        <span className="mig-msg">{t("migration.failedTitle", { name, reason: job.error || "" })}</span>
        <span className="mig-acts">
          <button type="button" className="btn sm" onClick={onRetry}>{t("migration.retry")}</button>
          <button type="button" className="btn sm ghost" onClick={onDismiss} aria-label={t("migration.close")}>×</button>
        </span>
      </div>
    );
  }

  const pct =
    job.phase === "waiting"
      ? 0
      : job.phase === "preparing"
        ? 12
        : job.phase === "transferring"
          ? Math.min(82, 15 + Math.round((job.bytesTransferred / Math.max(job.bytesTotal, 1)) * 67))
          : job.phase === "restoring"
            ? 90
            : 96;

  const stepIdx =
    job.phase === "waiting" || job.phase === "preparing"
      ? 0
      : job.phase === "transferring"
        ? 1
        : 2;

  return (
    <div className="mig-banner active" role="status" data-testid="migration-banner">
      <div className="mig-top">
        <span className="mig-spin" aria-hidden="true" />
        <span className="mig-title">
          {job.phase === "waiting"
            ? t("migration.waitingTitle", { name })
            : `${t("migration.movingTitle", { name })} · ${pct}%`}
        </span>
        {job.phase !== "finalizing" && (
          <button type="button" className="btn sm" onClick={onCancel}>{t("migration.cancel")}</button>
        )}
      </div>
      {job.phase !== "waiting" && (
        <>
          <div className="mig-bar" aria-hidden="true">
            <div className="mig-bar-fill" style={{ width: `${pct}%` }} />
          </div>
          <div className="mig-steps">
            <span className={stepIdx > 0 ? "done" : stepIdx === 0 ? "cur" : ""}>{t("migration.stepPrepare")}</span>
            <span className={stepIdx > 1 ? "done" : stepIdx === 1 ? "cur" : ""}>{t("migration.stepTransfer", { name })}</span>
            <span className={stepIdx === 2 ? "cur" : ""}>{t("migration.stepRestore")}</span>
          </div>
        </>
      )}
      {job.queuedPrompt && (
        <div className="mig-queued">{t("migration.queuedHint")}</div>
      )}
    </div>
  );
}

/**
 * Shown on a session whose migration was left pending or outcome-unknown (for example,
 * when the device that started the move vanished or the target disconnected during commit),
 * giving the user a direct escape hatch to reconcile or abandon the move.
 */
export function PendingMigrationBanner({
  targetMachineName,
  busy,
  onAbandon,
}: {
  targetMachineName: string;
  busy: boolean;
  onAbandon: () => void;
}) {
  const { t } = useTranslation("session");
  const name = targetMachineName || t("migration.otherEnv");
  return (
    <div className="mig-banner failed" role="status" data-testid="pending-migration-banner">
      <span className="mig-dot" aria-hidden="true" />
      <span className="mig-msg">{t("migration.pendingTitle", { name })}</span>
      <span className="mig-acts">
        <button type="button" className="btn sm" disabled={busy} onClick={onAbandon}>
          {t("migration.abandon")}
        </button>
      </span>
    </div>
  );
}
