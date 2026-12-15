import { useEffect, useState } from "react";
import { useTranslation } from "react-i18next";
import { Workspace } from "@hermesh/proto/identity";
import type { Machine } from "@hermesh/proto/local";
import { folderName, isProjectGroup, memberProjectId, namesInAnyScript, projectIdFromFolder } from "@hermesh/core";
import { local } from "../api";
import { Icon } from "../icons";
import { forgetWorktree } from "../session/choices";
import { errorText, useStore } from "../store";

/** A repository the group can have: a project of the machine already, or one added with the group. */
export interface Candidate {
  path: string;
  projectId: string;
  existing: boolean;
  branch: string;
  on: boolean;
}

/** Whether path is in folder (or is it), on either kind of separator. */
export function inFolder(path: string, folder: string): boolean {
  const norm = (p: string) => p.replace(/[\\/]+$/, "");
  const f = norm(folder);
  return f !== "" && (norm(path) === f || path.startsWith(f + "/") || path.startsWith(f + "\\"));
}

/**
 * The repositories a project group can have (docs/project-groups.md §3.2): with a root, those found in it, all ticked;
 * without one, the machine's Git projects, none ticked; and others added by hand, in the root when there is one.
 * Repositories that aren't projects yet are named after the root and their folder. Read only while active.
 */
export function useGroupRepos(machine: Machine | undefined, root: string, groupId: string, active: boolean) {
  const { t } = useTranslation("sheets");
  const st = useStore();
  const mid = machine?.machineId ?? "";
  const [found, setFound] = useState<Candidate[] | null>(null);
  const [findError, setFindError] = useState("");
  const [extra, setExtra] = useState<Candidate[]>([]);
  const [extraError, setExtraError] = useState("");
  const mine = st.projects.filter((p) => p.machineId === mid);
  const anyScript = namesInAnyScript(machine);

  useEffect(() => {
    let gone = false;
    setFindError("");
    if (!mid || !active) return;
    if (!root) {
      setFound(
        st.projects
          .filter((p) => p.machineId === mid && p.repo && !isProjectGroup(p))
          .map((p) => ({ path: p.path, projectId: p.projectId, existing: true, branch: p.defaultBaseRef === "HEAD" ? "" : p.defaultBaseRef, on: false })),
      );
      return;
    }
    setFound(null);
    local.listMachineRepos({ machineId: mid, under: root }).then(
      (r) => {
        if (gone) return;
        const taken = new Set([...st.projects.filter((p) => p.machineId === mid).map((p) => p.projectId), groupId]);
        setFound(
          r.repos.map((repo) => {
            const known = st.projects.find((p) => p.machineId === mid && p.path === repo.path && !isProjectGroup(p));
            const projectId = known?.projectId ?? memberProjectId(root, repo.path, taken, anyScript);
            taken.add(projectId);
            return { path: repo.path, projectId, existing: !!known, branch: repo.branch, on: true };
          }),
        );
      },
      (e) => !gone && (setFound([]), setFindError(errorText(e))),
    );
    return () => {
      gone = true;
    };
    // eslint-disable-next-line react-hooks/exhaustive-deps -- the projects and the name are read when the root changes, not followed
  }, [mid, root, active]);

  const list = [...(found ?? []), ...extra.filter((x) => !found?.some((f) => f.path === x.path))];
  const picked = list.filter((c) => c.on);
  const toggle = (path: string) => {
    setFound((f) => f?.map((c) => (c.path === path ? { ...c, on: !c.on } : c)) ?? f);
    setExtra((x) => x.map((c) => (c.path === path ? { ...c, on: !c.on } : c)));
  };
  // Another repository, wherever it is (in the root, when there is one).
  const addOther = (p: string) => {
    setExtraError("");
    if (root && !inFolder(p, root)) return setExtraError(t("addGroup.outsideRoot", { root }));
    if (list.some((c) => c.path === p)) {
      setFound((f) => f?.map((c) => (c.path === p ? { ...c, on: true } : c)) ?? f);
      setExtra((x) => x.map((c) => (c.path === p ? { ...c, on: true } : c)));
      return;
    }
    const known = mine.find((x) => x.path === p && !isProjectGroup(x));
    const taken = new Set([...mine.map((x) => x.projectId), ...list.map((c) => c.projectId), groupId]);
    const projectId = known?.projectId ?? (root ? memberProjectId(root, p, taken, anyScript) : projectIdFromFolder(folderName(p), taken, anyScript));
    setExtra((x) => [...x, { path: p, projectId, existing: !!known, branch: known && known.defaultBaseRef !== "HEAD" ? known.defaultBaseRef : "", on: true }]);
  };
  return { found, findError, extraError, list, picked, toggle, addOther };
}

export type GroupRepos = ReturnType<typeof useGroupRepos>;

/** The group's repositories, each ticked or not, and a way to add another. */
export function GroupRepoList({ repos, root, onAddOther }: { repos: GroupRepos; root: string; onAddOther: () => void }) {
  const { t } = useTranslation("sheets");
  const { found, findError, list, picked, toggle } = repos;
  // Under the root, a repository is named by where it is in it.
  const where = (p: string) => (root && inFolder(p, root) && p.length > root.length ? p.slice(root.replace(/[\\/]+$/, "").length + 1) : p);
  return (
    <>
      <div className="pj-sec pj-split">
        <span>{t("addGroup.repos")}</span>
        {list.length > 0 && <span>{t("addGroup.picked", { n: picked.length, total: list.length })}</span>}
      </div>
      <div className="pj-box pg-list" data-testid="add-group-repos">
        {found === null ? (
          <div className="pj-empty">{t("addProject.finding")}</div>
        ) : list.length === 0 ? (
          <div className="pj-empty">{findError || t(root ? "addGroup.noneInRoot" : "addGroup.noProjects")}</div>
        ) : (
          list.map((c) => (
            <label key={c.path} className="pj-row pg-row pg-one" data-testid={`add-group-repo-${c.projectId}`}>
              <input type="checkbox" checked={c.on} onChange={() => toggle(c.path)} />
              <span className="pg-id">{c.projectId}</span>
              <span className="pj-path pg-where" title={c.path}>{where(c.path)}</span>
              <span className="pj-val">
                {!c.existing && <span className="pg-new">{t("addGroup.new")}</span>}
                {c.branch && (
                  <>
                    <Icon name="branch" className="sm" />
                    {c.branch}
                  </>
                )}
              </span>
            </label>
          ))
        )}
        <button type="button" className="pj-row" onClick={onAddOther}>
          <Icon name="plus" />
          <span>{t("addGroup.addOther")}</span>
        </button>
      </div>
      {picked.some((c) => !c.existing) && <p className="pj-note">{t("addGroup.hintNew")}</p>}
    </>
  );
}

/** Adds the repositories that aren't projects yet as worktree projects, then makes (or updates) the group of them. */
export async function saveGroup(machineId: string, groupId: string, root: string, picked: Candidate[]) {
  for (const c of picked.filter((c) => !c.existing)) {
    await local.addProject({ machineId, projectId: c.projectId, path: c.path, workspace: Workspace.WORKTREE });
    forgetWorktree(machineId, c.projectId);
  }
  await local.setProjectGroup({ machineId, group: { projectId: groupId, rootPath: root, members: picked.map((c) => ({ projectId: c.projectId })) } });
}
