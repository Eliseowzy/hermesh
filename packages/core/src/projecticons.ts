import { timestampMs } from "@bufbuild/protobuf/wkt";
import type { Machine, Project } from "@hermesh/proto/local";
import type { ProjectIcon } from "@hermesh/proto/machine";

// Projects' icons (docs/project-icons.md). The list groups sessions by project
// name, so projects of one name on several machines show one icon.

/** The colour blocks' colours, by ProjectIcon.color. */
export const PROJECT_COLORS = ["#8a6f6a", "#8a7a5c", "#6f8264", "#5f8580", "#647d94", "#73719a", "#8c6b8c", "#7a7a80"] as const;

/** The colour of a project whose machine is from before icons: the same one everywhere (FNV-1a of its name). */
export function projectColor(name: string): number {
  let h = 0x811c9dc5;
  for (const b of new TextEncoder().encode(name)) h = Math.imul(h ^ b, 0x01000193);
  return (h >>> 0) % PROJECT_COLORS.length;
}

export interface ShownIcon {
  icon: Pick<ProjectIcon, "picture" | "color" | "noLetter" | "chosenAt">;
  /** The machine it is read from. */
  machineId: string;
  /**
   * The machine a change is written to, one only: this device's own, else the first online. Unset: none can be
   * changed now; `from` is then the first that could, offline.
   */
  writeTo?: string;
  from?: string;
}

/**
 * What to show for the projects of one name: what the owner chose last; else this device's own machine's picture, else
 * the first machine's that has one; else a colour, by the same order.
 */
export function projectIcon(name: string, projects: readonly Project[], machines: readonly Machine[]): ShownIcon {
  const here = machines
    .flatMap((m) => projects.filter((p) => p.projectId === name && p.machineId === m.machineId && p.icon).map((p) => ({ m, icon: p.icon! })))
    .sort((a, b) => Number(b.m.local) - Number(a.m.local) || a.m.machineName.localeCompare(b.m.machineName));
  const at = (i: ProjectIcon) => (i.chosenAt ? timestampMs(i.chosenAt) : 0);
  const chosen = here.filter((x) => x.icon.chosenAt).sort((a, b) => at(b.icon) - at(a.icon))[0];
  const shown = chosen ?? here.find((x) => x.icon.picture) ?? here[0];
  return {
    icon: shown?.icon ?? { picture: "", color: projectColor(name), noLetter: false },
    machineId: shown?.m.machineId ?? "",
    writeTo: here.find((x) => x.m.local || x.m.online)?.m.machineId,
    from: here[0]?.m.machineId,
  };
}

/** The machines to let go of what the owner chose for the projects of one name: each that holds a choice and can be told. */
export function chosenOn(name: string, projects: readonly Project[], machines: readonly Machine[]): string[] {
  return machines.filter((m) => (m.local || m.online) && projects.some((p) => p.projectId === name && p.machineId === m.machineId && p.icon?.chosenAt)).map((m) => m.machineId);
}
