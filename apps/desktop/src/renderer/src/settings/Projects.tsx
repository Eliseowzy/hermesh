import { useEffect, useRef, useState } from "react";
import { createPortal } from "react-dom";
import { useTranslation } from "react-i18next";
import { Workspace } from "@hermesh/proto/identity";
import type { Machine, Project } from "@hermesh/proto/local";
import type { Repo } from "@hermesh/proto/machine";
import { folderName, grantsReaching, groupsWith, isProjectGroup, machineCan, namesInAnyScript, projectIdFromFolder } from "@hermesh/core";
import { agentName } from "@hermesh/ui";
import { local } from "../api";
import { PopMenu } from "../components";
import { Icon } from "../icons";
import { forgetProjectChoices, forgetWorktree } from "../session/choices";
import { useStore } from "../store";
import { useDismiss } from "./common";

// An environment's projects (docs/settings-environments.md §5.6): the folders agents work in,
// for every agent provider there. When empty, a drop target and discovered local repositories
// show what a project is without prose; once populated, a compact Login-Items table manages them.

/** Adds the project again, as it is, working another way (adding again changes it). */
const rework = async (p: Project, workspace: Workspace) => {
  await local.addProject({ machineId: p.machineId, projectId: p.projectId, path: p.path, workspace, defaultBaseRef: workspace === Workspace.IN_PLACE ? "" : p.defaultBaseRef, description: p.description });
  forgetWorktree(p.machineId, p.projectId);
};

/** The ? button in the Projects title bar: a miniature composer and three short points. */
export function ProjectsHelp() {
  const { t } = useTranslation("settings");
  const [open, setOpen] = useState(false);
  const wrap = useRef<HTMLSpanElement>(null);
  useDismiss(open, wrap, () => setOpen(false));
  return (
    <span className="proj-help-wrap no-drag" ref={wrap}>
      <button
        type="button"
        className={`proj-qbtn ${open ? "on" : ""}`}
        aria-label={t("projects.helpLabel")}
        aria-expanded={open}
        title={t("projects.helpLabel")}
        onClick={() => setOpen((v) => !v)}
      >
        <Icon name="q" />
      </button>
      {open && (
        <div className="proj-pop p-help" role="dialog" aria-label={t("projects.helpLabel")}>
          <div className="proj-help-mock" aria-hidden="true">
            <span>{t("projects.previewAskBefore")}</span>
            <span className="proj-chip">
              <Icon name="folder" />
              my-app ▾
            </span>
            <span>{t("projects.previewAskAfter")}</span>
          </div>
          <div className="proj-plist">
            <div>
              <b>{t("projects.helpQuickTitle")}</b>
              <span>{t("projects.helpQuickDesc")}</span>
            </div>
            <div>
              <b>{t("projects.helpBranchTitle")}</b>
              <span>{t("projects.helpBranchDesc")}</span>
            </div>
            <div>
              <b>{t("projects.helpScopeTitle")}</b>
              <span>{t("projects.helpScopeDesc")}</span>
            </div>
          </div>
        </div>
      )}
    </span>
  );
}

export function Projects({ m, openGrants }: { m: Machine; openGrants?: () => void }) {
  const { t } = useTranslation("settings");
  const st = useStore();
  const projects = st.projects.filter((p) => p.machineId === m.machineId).sort((a, b) => a.projectId.localeCompare(b.projectId));
  const [selected, setSelected] = useState("");
  const [repos, setRepos] = useState<Repo[]>([]);
  const [drag, setDrag] = useState(false);
  const [nudgeId, setNudgeId] = useState("");
  const [pop, setPop] = useState<"mode" | "access" | null>(null);
  const [preview, setPreview] = useState(false);
  const [plusMenu, setPlusMenu] = useState<{ anchor: HTMLElement; keyboard: boolean } | null>(null);
  const groups = machineCan(m, "project_groups");
  const modeRef = useRef<HTMLSpanElement>(null);
  const accessRef = useRef<HTMLSpanElement>(null);
  const previewRef = useRef<HTMLDivElement>(null);
  useDismiss(pop === "mode", modeRef, () => setPop(null));
  useDismiss(pop === "access", accessRef, () => setPop(null));
  useDismiss(preview, previewRef, () => setPreview(false));

  const live = m.online || m.local;
  const sel = projects.find((p) => p.projectId === selected);
  const nudged = projects.find((p) => p.projectId === nudgeId);

  useEffect(() => {
    if (!live) {
      setRepos([]);
      return;
    }
    let gone = false;
    local.listMachineRepos({ machineId: m.machineId }).then(
      (r) => !gone && setRepos(r.repos),
      () => !gone && setRepos([]),
    );
    return () => {
      gone = true;
    };
  }, [m.machineId, live]);

  // A project group, on the Add Project sheet: a new one (from root), or an in-place project made one (§4.7).
  const addGroup = (group: { root?: string; id?: string }) =>
    st.set({ sheet: { kind: "addProject", machineId: m.machineId, group, then: (pid) => setSelected(pid) } });

  const addFolder = async (rawPath: string) => {
    const path = rawPath.trim();
    if (!path || projects.some((p) => p.path === path)) return;
    const wasEmpty = projects.length === 0;
    // A folder that is no repository and has two or more: the form, as a group with it as the root (§3.2).
    if (groups && machineCan(m, "project_group_root")) {
      const several = await local
        .listMachineFolders({ machineId: m.machineId, path })
        .then((f) => (f.repo ? false : local.listMachineRepos({ machineId: m.machineId, under: path }).then((r) => r.repos.length >= 2)))
        .catch(() => false);
      if (several) return addGroup({ root: path });
    }
    const leaf = folderName(path) || (path.split(/[\\/]/).filter(Boolean).pop() ?? "");
    const projectId = projectIdFromFolder(leaf, new Set(projects.map((x) => x.projectId)), namesInAnyScript(m));
    const ok = await st.run(() => local.addProject({ machineId: m.machineId, projectId, path }));
    if (!ok) return;
    setSelected(projectId);
    if (wasEmpty) setNudgeId(projectId);
  };

  // This Mac's folder is picked; another machine's is typed in (or browsed) on a sheet.
  const add = async () => {
    const wasEmpty = projects.length === 0;
    if (!m.local) {
      return st.set({
        sheet: {
          kind: "addProject",
          machineId: m.machineId,
          then: (pid) => {
            setSelected(pid);
            if (wasEmpty) setNudgeId(pid);
          },
        },
      });
    }
    const path = await window.hermesh?.pickDirectory();
    if (path) await addFolder(path);
  };

  const remove = (p: Project) => {
    const inGroups = groupsWith(st.projects, m.machineId, p.projectId);
    if (inGroups.length) return st.show(t("projects.inGroup", { name: p.projectId, groups: inGroups.map((g) => g.projectId).join(t("listSeparator")) }));
    const group = isProjectGroup(p);
    st.set({
      sheet: {
        kind: "confirm",
        title: t(group ? "projects.removeGroupTitle" : "projects.removeTitle", { name: p.projectId }),
        message: t(group ? "projects.removeGroupMessage" : "projects.removeMessage"),
        button: t("projects.removeButton"),
        run: async () => {
          await local.removeProject({ machineId: m.machineId, projectId: p.projectId });
          forgetProjectChoices(m.machineId, p.projectId);
          setSelected("");
          if (nudgeId === p.projectId) setNudgeId("");
        },
        done: t("projects.removed", { name: p.projectId }),
      },
    });
  };

  const addedPaths = new Set(projects.map((p) => p.path));
  const discovered = repos.filter((r) => !addedPaths.has(r.path)).slice(0, 5);
  const extNames = [
    ...new Set(
      projects
        .flatMap((p) => grantsReaching(st.clients, m.machineId, p.projectId))
        .map((g) => g.client)
        .filter((c) => !c.herMachineId)
        .map((c) => agentName(c.label)),
    ),
  ];
  const previewProject = nudged ?? projects[0];

  if (projects.length === 0) {
    return (
      <div className="form proj-pane">
        <div
          className={`proj-empty ${drag ? "drag" : ""}`}
          data-testid="projects-empty"
          onDragOver={(e) => {
            if (!m.local || !live) return;
            e.preventDefault();
            setDrag(true);
          }}
          onDragLeave={(e) => {
            if (!e.currentTarget.contains(e.relatedTarget as Node)) setDrag(false);
          }}
          onDrop={(e) => {
            if (!m.local || !live) return;
            e.preventDefault();
            setDrag(false);
            const f = e.dataTransfer.files?.[0];
            const p = f ? window.hermesh?.pathForFile(f) : "";
            if (p) void addFolder(p);
          }}
        >
          <span className="proj-empty-ic" aria-hidden="true">
            <Icon name="folder" />
          </span>
          <b>{t("projects.emptyTitle")}</b>
          <span className="proj-empty-sub">{t(m.local ? "projects.emptySub" : "projects.emptySubRemote")}</span>
          <button className="btn primary" disabled={!live} onClick={() => void add()}>
            {t(m.local ? "projects.chooseFolder" : "projects.add")}
          </button>
        </div>
        {live && discovered.length > 0 && (
          <div>
            <div className="proj-sec">{m.local ? t("projects.discoveredLocal") : t("projects.discoveredOn", { name: m.machineName })}</div>
            <div className="fgroup" role="list" aria-label={m.local ? t("projects.discoveredLocal") : t("projects.discoveredOn", { name: m.machineName })}>
              {discovered.map((r) => {
                const name = folderName(r.path) || r.path;
                return (
                  <div key={r.path} className="frow" role="listitem">
                    <span className="set-tile">
                      <Icon name="folder" />
                    </span>
                    <div className="ft">
                      <div className="fn proj-fn">
                        <span>{name}</span>
                        {r.branch && <span className="proj-btag">{r.branch}</span>}
                      </div>
                      <div className="fdesc mono" title={r.path}>
                        {r.path}
                      </div>
                    </div>
                    <button className="btn sm" disabled={!live} onClick={() => void addFolder(r.path)}>
                      {t("projects.addRepo")}
                    </button>
                  </div>
                );
              })}
            </div>
          </div>
        )}
      </div>
    );
  }

  return (
    <div className="form proj-pane">
      <div>
        <div className="fgroup set-table" role="listbox" aria-label={t("env.projects")}>
          {projects.map((p) => (
            <div
              key={p.projectId}
              className={`frow ${p.projectId === selected ? "sel" : ""}`}
              role="option"
              aria-selected={p.projectId === selected}
              aria-label={p.projectId}
              tabIndex={0}
              onClick={() => setSelected(p.projectId === selected ? "" : p.projectId)}
              onKeyDown={(e) => (e.key === "Backspace" || e.key === "Delete") && live && remove(p)}
            >
              <span className="set-tile">
                <Icon name={isProjectGroup(p) ? "layers" : "folder"} />
              </span>
              <div className="ft">
                <div className="fn">{p.projectId}</div>
                <div className="fdesc mono" title={p.path}>
                  {isProjectGroup(p) ? p.path || p.members.map((x) => x.projectId).join(", ") : p.path}
                </div>
              </div>
              {isProjectGroup(p) ? (
                <button
                  type="button"
                  className="btn sm"
                  aria-label={t("projects.editGroup", { name: p.projectId })}
                  data-testid={`project-group-${p.projectId}`}
                  onClick={(e) => (e.stopPropagation(), st.set({ sheet: { kind: "projectGroup", machineId: m.machineId, projectId: p.projectId } }))}
                >
                  {t("projects.groupOf", { count: p.members.length })}
                  <Icon name="chevR" className="sm" />
                </button>
              ) : (
              <select
                className="psel"
                aria-label={t("projects.how", { name: p.projectId })}
                value={p.workspace === Workspace.IN_PLACE ? "inPlace" : "worktree"}
                disabled={!live}
                onClick={(e) => e.stopPropagation()}
                onChange={(e) =>
                  e.target.value === "group"
                    ? addGroup({ root: p.path, id: p.projectId })
                    : void st.run(() => rework(p, e.target.value === "inPlace" ? Workspace.IN_PLACE : Workspace.WORKTREE))
                }
              >
                <option value="worktree">{t("projects.worktree")}</option>
                <option value="inPlace">{t("projects.inPlace")}</option>
                {/* An in-place project of a plain folder can become a project group of the repositories in it (§4.7). */}
                {!p.repo && p.workspace === Workspace.IN_PLACE && machineCan(m, "project_group_in_place") && <option value="group">{t("projects.makeGroup")}</option>}
              </select>
              )}
            </div>
          ))}
          <div className="set-pm">
            <button
              aria-label={t("projects.add")}
              title={t("projects.add")}
              aria-haspopup={groups ? "menu" : undefined}
              disabled={!live}
              data-testid="projects-plus"
              onClick={(e) => (groups ? setPlusMenu({ anchor: e.currentTarget, keyboard: e.detail === 0 }) : void add())}
            >
              <Icon name="plus" />
            </button>
            <button aria-label={t("projects.remove")} title={t("projects.remove")} disabled={!sel || !live} onClick={() => sel && remove(sel)}>
              <Icon name="minus" />
            </button>
          </div>
        </div>
        {plusMenu && (
          <PopMenu
            label={t("projects.add")}
            anchor={plusMenu.anchor}
            keyboard={plusMenu.keyboard}
            onClose={() => setPlusMenu(null)}
            items={[
              { id: "project", label: t("projects.add"), icon: "folder", run: () => void add() },
              { id: "group", label: t("projects.newGroup"), icon: "layers", run: () => addGroup({}) },
            ]}
          />
        )}
        {nudged && (
          <div className="proj-nudge" role="status">
            <span className="proj-nudge-txt">
              {t(nudged.workspace === Workspace.IN_PLACE ? "projects.nudgeInPlace" : "projects.nudgeWorktree", { name: nudged.projectId })}
            </span>
            <button type="button" className="link" onClick={() => setPreview(true)}>
              {t("projects.preview")}
            </button>
            <button type="button" className="proj-nudge-x" aria-label={t("cancel")} onClick={() => setNudgeId("")}>
              <Icon name="x" />
            </button>
          </div>
        )}
        <div className="proj-foot">
          <span>{t("projects.footShort")}</span>
          <span className="proj-dot" aria-hidden="true">·</span>
          <span className="proj-pop-wrap" ref={modeRef}>
            <button
              type="button"
              className="link"
              aria-expanded={pop === "mode"}
              onClick={() => setPop((v) => (v === "mode" ? null : "mode"))}
            >
              {t("projects.compareModes")}
            </button>
            {pop === "mode" && (
              <div className="proj-pop p-mode" role="dialog" aria-label={t("projects.compareModes")}>
                <div className="proj-mcmp">
                  <div className="proj-mbox on">
                    <b>{t("projects.worktree")}</b>
                    <svg viewBox="0 0 120 30" fill="none" aria-hidden="true">
                      <line x1="8" y1="23" x2="112" y2="23" stroke="currentColor" strokeOpacity=".3" strokeWidth="2" strokeLinecap="round" />
                      <path d="M28 23 C40 23,42 8,56 8 L104 8" stroke="var(--accent)" strokeWidth="2" strokeLinecap="round" />
                      <circle cx="28" cy="23" r="3" fill="currentColor" fillOpacity=".45" />
                      <circle cx="80" cy="8" r="3" fill="var(--accent)" />
                    </svg>
                    <p>{t("projects.modeWorktreeDesc")}</p>
                  </div>
                  <div className="proj-mbox">
                    <b>{t("projects.inPlace")}</b>
                    <svg viewBox="0 0 120 30" fill="none" aria-hidden="true">
                      <rect x="20" y="6" width="80" height="18" rx="4" stroke="currentColor" strokeOpacity=".35" strokeWidth="1.6" />
                      <circle cx="36" cy="15" r="3" fill="var(--orange)" />
                      <line x1="46" y1="15" x2="86" y2="15" stroke="currentColor" strokeOpacity=".4" strokeWidth="2" strokeLinecap="round" />
                    </svg>
                    <p>{t("projects.modeInPlaceDesc")}</p>
                  </div>
                </div>
              </div>
            )}
          </span>
          {openGrants && !st.status?.machineOnly && (
            <>
              <span className="proj-dot" aria-hidden="true">·</span>
              <span className="proj-pop-wrap" ref={accessRef}>
                <button
                  type="button"
                  className="link"
                  aria-expanded={pop === "access"}
                  onClick={() => setPop((v) => (v === "access" ? null : "access"))}
                >
                  {t("projects.accessScope")}
                </button>
                {pop === "access" && (
                  <div className="proj-pop p-access" role="dialog" aria-label={t("projects.accessScope")}>
                    <p className="proj-access-p">
                      {t("projects.accessProviders")}
                      <br />
                      {extNames.length > 0
                        ? t("projects.accessGrants", { names: extNames.join(t("listSeparator")) })
                        : t("projects.accessNoGrants")}
                    </p>
                    <div className="proj-access-act">
                      <button
                        type="button"
                        className="link"
                        onClick={() => {
                          setPop(null);
                          openGrants();
                        }}
                      >
                        {t("projects.goGrants")}
                      </button>
                    </div>
                  </div>
                )}
              </span>
            </>
          )}
        </div>
      </div>
      {preview &&
        previewProject &&
        createPortal(
          <div className="proj-scrim no-drag">
            <div className="proj-pmodal" ref={previewRef} role="dialog" aria-modal="true" aria-label={t("projects.previewTitle")}>
              <div className="proj-pm-title">{t("projects.previewTitle")}</div>
              <div className="proj-pm-mock">
                <div className="proj-pm-ask">
                  <span>{t("projects.previewAskBefore")}</span>
                  <span className="proj-chip lg">
                    <Icon name="folder" />
                    {previewProject.projectId} ▾
                  </span>
                  <span>{t("projects.previewAskAfter")}</span>
                </div>
                <div className="proj-pm-sub">
                  {m.machineName} · {t(previewProject.workspace === Workspace.IN_PLACE ? "projects.inPlace" : "projects.worktree")}
                </div>
              </div>
              <button type="button" className="btn primary" onClick={() => setPreview(false)}>
                {t("ok")}
              </button>
            </div>
          </div>,
          document.body,
        )}
    </div>
  );
}
