import type { Machine, Project } from "@hermesh/proto/local";
import type { Session } from "@hermesh/proto/session";
import { evaluateContinueOnMenu, evaluateMigrationTarget, type MigrationPreflight } from "@hermesh/core";
import type { MenuItem } from "../../shared/bridge";
import { i18n } from "../../shared/i18n";
import type { MenuEntry } from "./components";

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

export function migrationShortReasonText(result: MigrationPreflight): string | undefined {
  if (result.level !== "blocked") return undefined;
  switch (result.reason) {
    case "project_missing":
      return i18n.t("common:migration.reasonNoProject");
    case "no_ready_agent":
      return i18n.t("common:migration.reasonNoAgent");
    case "target_disk_low":
      return i18n.t("common:migration.reasonDiskLow");
    case "target_outdated":
    case "target_no_git":
      return i18n.t("common:migration.reasonOutdated");
    case "target_paused":
      return i18n.t("common:migration.reasonPaused");
    case "scratch_unsupported":
      return i18n.t("common:migration.reasonNoScratch");
    case "source_offline":
    case "target_offline":
      return i18n.t("common:migration.reasonSourceOffline");
    default:
      return undefined;
  }
}

function disabledParentReason(reason: "scratch_unsupported" | "source_offline" | "no_online_env"): { hint: string; title: string } {
  switch (reason) {
    case "scratch_unsupported":
      return {
        hint: i18n.t("common:migration.reasonNoScratch"),
        title: i18n.t("common:migration.dropBlockedScratch"),
      };
    case "source_offline":
      return {
        hint: i18n.t("common:migration.reasonSourceOffline"),
        title: i18n.t("common:migration.reasonSourceOffline"),
      };
    case "no_online_env":
      return {
        hint: i18n.t("common:migration.noOnlineEnv"),
        title: i18n.t("common:migration.noOnlineEnv"),
      };
  }
}

export function continueOnMenuEntry(
  session: Session,
  machines: Machine[],
  projects: Project[],
  onSelect: (targetMachineId: string) => void,
): MenuEntry | null {
  const state = evaluateContinueOnMenu(session, machines, projects);
  if (state.kind === "hidden") return null;
  const label = i18n.t("common:migration.continueOn");
  if (state.kind === "disabled") {
    const { hint, title } = disabledParentReason(state.reason);
    return { id: "continueOn", label, icon: "swap", disabled: true, hint, title };
  }
  return {
    id: "continueOn",
    label,
    icon: "swap",
    submenu: state.targets.map(({ machine, preflight }) => {
      const name = machine.machineName || machine.machineId;
      const blocked = preflight.level === "blocked";
      return {
        id: `migrate:${machine.machineId}`,
        label: preflight.level === "resolve" ? `${name}…` : name,
        icon: machine.local ? "laptop" : "server",
        disabled: blocked,
        hint: blocked ? migrationShortReasonText(preflight) : undefined,
        title: blocked ? migrationDropBadgeText(preflight, name) : undefined,
        run: () => onSelect(machine.machineId),
      };
    }),
  };
}

export function continueOnNativeMenuItem(
  session: Session,
  machines: Machine[],
  projects: Project[],
): MenuItem | null {
  const state = evaluateContinueOnMenu(session, machines, projects);
  if (state.kind === "hidden") return null;
  const label = i18n.t("common:migration.continueOn");
  if (state.kind === "disabled") {
    const { hint } = disabledParentReason(state.reason);
    return { id: "continueOn", label, enabled: false, detail: hint };
  }
  return {
    id: "continueOn",
    label,
    submenu: state.targets.map(({ machine, preflight }) => {
      const name = machine.machineName || machine.machineId;
      const blocked = preflight.level === "blocked";
      return {
        id: `migrate:${machine.machineId}`,
        label: preflight.level === "resolve" ? `${name}…` : name,
        enabled: !blocked,
        detail: blocked ? migrationShortReasonText(preflight) : undefined,
      };
    }),
  };
}
