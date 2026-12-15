import type { Machine, Project } from "@hermesh/proto/local";
import { folderName } from "./machines";
import { projectIdFromFolder } from "./signin";

// Project groups (docs/project-groups.md): a project whose members are other Git
// projects of its machine, worked on together in one session.

/** What a machine says it can do with groups (MachineStatus.abilities, §4.1.2). */
export type GroupAbility = "project_groups" | "project_group_root" | "project_group_subset" | "project_group_in_place";

export function machineCan(m: Machine | undefined, ability: GroupAbility): boolean {
  return m?.status?.abilities.includes(ability) === true;
}

/**
 * Whether a machine's project ids may have letters of any script; one from before takes a-z only. One whose status is
 * not here now (it is read again after a failed command) is taken to be no older: its name would be lost without a word.
 */
export function namesInAnyScript(m: Machine | undefined): boolean {
  return !m?.status || m.status.abilities.includes("unicode_project_names");
}

/** Whether a project is a project group: one with members. */
export function isProjectGroup(p: Pick<Project, "members"> | undefined): boolean {
  return (p?.members.length ?? 0) > 0;
}

/** The members a new session of the group works in unless asked otherwise (§3.3): those not off by default. */
export function groupDefaultMembers(p: Pick<Project, "members">): string[] {
  return p.members.filter((m) => !m.offByDefault).map((m) => m.projectId);
}

/** The groups of these projects that have this one as a member. */
export function groupsWith(projects: readonly Project[], machineId: string, projectId: string): Project[] {
  return projects.filter((g) => g.machineId === machineId && g.members.some((m) => m.projectId === projectId));
}

/**
 * The name a repository found in a group's root folder is added under (§3.2): the root folder's name, a dash
 * and the repository's folder name ("~/code/shop/api" → "shop-api"), made unique as a project's name is.
 */
export function memberProjectId(rootPath: string, repoPath: string, taken: ReadonlySet<string>, anyScript: boolean): string {
  const root = folderName(rootPath);
  const leaf = folderName(repoPath);
  return projectIdFromFolder(root ? `${root}-${leaf}` : leaf, taken, anyScript);
}

/** A branch offered to a group session: its name and the members that have it, in the order asked. */
export interface GroupBranch {
  name: string;
  has: string[];
}

/**
 * The branches a group session can start from (§3.4): every branch any of its members has, those every
 * member has first, each with the members that have it. Hermesh's own session branches are left out.
 */
export function groupBranches(members: readonly { projectId: string; branches: readonly string[] }[]): GroupBranch[] {
  const by = new Map<string, string[]>();
  for (const m of members)
    for (const b of new Set(m.branches))
      if (b && !b.startsWith("hermesh/")) by.set(b, [...(by.get(b) ?? []), m.projectId]);
  return [...by]
    .map(([name, has]) => ({ name, has }))
    .sort((a, b) => b.has.length - a.has.length || a.name.localeCompare(b.name));
}
