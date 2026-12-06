import type { Machine, Project } from "@hermesh/proto/local";
import type { Session } from "@hermesh/proto/session";
import { evaluateMigrationTarget, type MigrationPreflight } from "@hermesh/core";
import { i18n } from "../../shared/i18n";

export {
  abandonableMigrationId,
  computeOversizeRemaining,
  formatMigrationBytes,
  isMigrationActivePhase,
  type MigrationJob,
  type MigrationJobPhase,
  type OversizeDecisionLike,
} from "./migrationModel";

export function preflightForDesktop(
  session: Session,
  targetMachineId: string,
  machines: Machine[],
  projects: Project[],
): MigrationPreflight {
  const sourceMachine = machines.find((m) => m.machineId === session.machineId);
  const targetMachine = machines.find((m) => m.machineId === targetMachineId);
  return evaluateMigrationTarget(session, targetMachine, sourceMachine, projects);
}

export function migrationDropBadgeText(result: MigrationPreflight, targetName: string): string {
  if (result.level === "ready") return i18n.t("common:migration.dropReady", { name: targetName });
  if (result.level === "resolve") return i18n.t("common:migration.dropResolve", { name: targetName });
  if (result.level !== "blocked") return "";
  switch (result.reason) {
    case "target_offline":
    case "source_offline":
    case "target_paused":
      return i18n.t("common:migration.dropBlockedOffline", { name: targetName });
    case "project_missing":
      return i18n.t("common:migration.dropBlockedNoProject", { name: targetName });
    case "no_ready_agent":
      return i18n.t("common:migration.dropBlockedNoAgent", { name: targetName });
    case "her_unsupported":
      return i18n.t("common:migration.dropBlockedHer");
    case "scratch_unsupported":
      return i18n.t("common:migration.dropBlockedScratch");
    case "source_archived":
      return i18n.t("common:migration.dropBlockedArchived");
    case "target_outdated":
    case "target_no_git":
      return i18n.t("common:migration.dropBlockedUnsupported", { name: targetName });
    case "target_disk_low":
      return i18n.t("common:migration.dropBlockedDisk", { name: targetName });
  }
}
