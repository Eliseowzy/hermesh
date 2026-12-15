import { useEffect, useState, type FormEvent, type KeyboardEvent as ReactKeyboardEvent, type ReactNode } from "react";
import { useTranslation } from "react-i18next";
import { Workspace } from "@hermesh/proto/identity";
import type { Machine } from "@hermesh/proto/local";
import type { ListFoldersResponse, Repo } from "@hermesh/proto/machine";
import { folderCrumbs, folderName, grantsReaching, isAbsolutePath, isUnchoosableFolderRoot, machineCan, namesInAnyScript, normalizeBrowserPath, projectIdFromFolder } from "@hermesh/core";
import { local } from "../api";
import { PopMenu } from "../components";
import { EnvironmentBadge, Icon } from "../icons";
import { i18n } from "../../../shared/i18n";
import { forgetWorktree } from "../session/choices";
import { errorText, useStore } from "../store";
import { FolderBrowser } from "./Add";
import { GroupRepoList, saveGroup, useGroupRepos } from "./AddGroup";
import { ErrorLine, useAction } from "./common";

type Then = (projectId: string, worktree: boolean) => void;

/** Where the sheet is: picking a folder, browsing for one, what a folder chosen becomes, or a new group. */
type Step = { at: "pick" } | { at: "browse" } | { at: "place"; path: string; listing?: ListFoldersResponse } | { at: "group" };

/**
 * A project: a directory on an online machine where agents may work (docs/thread-composer.md §3.2), added in two
 * steps. First the folder: one of the machine's recent repositories, one browsed to or picked, or a path typed in.
 * Then what it becomes, by what it is: a git repository works in worktrees or in place; a folder holding several
 * repositories is a project group of them or works in place (docs/project-groups.md §3.2); any other folder works in
 * place. Before adding, it says which agents' access would reach it at once. With group, a new project group, its root
 * optional; with groupId, that in-place project of the root made a group (§4.7). then: told the project once added.
 */
export function AddProjectSheet({
  machineId,
  agent,
  then,
  kind = "project",
  root,
  groupId,
}: {
  machineId?: string;
  agent?: string;
  then?: Then;
  kind?: "project" | "group";
  root?: string;
  groupId?: string;
}) {
  const st = useStore();
  // This Mac adds to itself in process, online or not.
  const online = st.machines.filter((m) => m.online || m.local);
  const [chosen, setMid] = useState(machineId);
  // The one asked for or chosen, else this Mac, else any (also once the list arrives).
  const machine = online.find((m) => m.machineId === chosen) ?? online.find((m) => m.local) ?? online[0];
  const [step, setStep] = useState<Step>(() => (root ? { at: "place", path: root } : kind === "group" ? { at: "group" } : { at: "pick" }));
  // What was typed into the first step: still there when coming back to it.
  const [find, setFind] = useState("");
  const back = () => setStep({ at: "pick" });

  if (step.at === "browse" && machine)
    return (
      <FolderBrowser
        machine={machine.machineId}
        machineName={machine.machineName}
        start="~"
        onBack={back}
        onChoose={(path, _repo, listing) => setStep({ at: "place", path, listing })}
      />
    );
  if (step.at === "pick" || !machine)
    return (
      <PickStep
        machine={machine}
        online={online}
        find={find}
        setFind={setFind}
        onMachine={setMid}
        onPlace={(path) => setStep({ at: "place", path })}
        onBrowse={() => setStep({ at: "browse" })}
        onGroup={() => setStep({ at: "group" })}
      />
    );
  return (
    <PlaceStep
      key={`${machine.machineId}:${step.at === "place" ? step.path : ""}`}
      machine={machine}
      several={online.length > 1}
      path={step.at === "place" ? step.path : ""}
      listing={step.at === "place" ? step.listing : undefined}
      group={step.at === "group"}
      upgrade={groupId}
      agent={agent}
      then={then}
      onBack={groupId ? undefined : back}
      onPlace={(path) => setStep({ at: "place", path })}
    />
  );
}

/** The first step: the machine (when there are several), and the folder. */
function PickStep({ machine, online, find, setFind, onMachine, onPlace, onBrowse, onGroup }: {
  machine?: Machine;
  online: Machine[];
  find: string;
  setFind: (s: string) => void;
  onMachine: (machineId: string) => void;
  onPlace: (path: string) => void;
  onBrowse: () => void;
  onGroup: () => void;
}) {
  const { t } = useTranslation("sheets");
  const st = useStore();
  const mid = machine?.machineId ?? "";
  const platform = machine?.status?.platform ?? "";
  const [menu, setMenu] = useState<{ anchor: HTMLElement; keyboard: boolean } | null>(null);
  // The machine's recent repositories, read when the step opens on it (not those already projects).
  const [repos, setRepos] = useState<Repo[] | null>(null);
  useEffect(() => {
    if (!mid) return;
    let gone = false;
    setRepos(null);
    local.listMachineRepos({ machineId: mid }).then((r) => !gone && setRepos(r.repos), () => !gone && setRepos([]));
    return () => {
      gone = true;
    };
  }, [mid]);
  const added = new Set(st.projects.filter((p) => p.machineId === mid).map((p) => p.path));
  const text = find.trim();
  // A path typed in is gone to; anything else narrows the recent repositories.
  const typed = text !== "" && isAbsolutePath(text, platform);
  const needle = text.toLowerCase();
  const shown = (repos ?? []).filter((r) => !added.has(r.path) && (!needle || r.path.toLowerCase().includes(needle))).slice(0, 5);
  const pick = async () => {
    const p = await window.hermesh?.pickDirectory();
    if (p) onPlace(p);
  };

  // Up and down move along the rows, up from the first back to the search.
  const arrows = (e: ReactKeyboardEvent<HTMLDivElement>) => {
    const row = (e.target as HTMLElement).closest<HTMLElement>(".pj-row");
    if (!row || (e.key !== "ArrowDown" && e.key !== "ArrowUp")) return;
    e.preventDefault();
    const rows = [...e.currentTarget.querySelectorAll<HTMLElement>("button.pj-row")];
    const i = rows.indexOf(row) + (e.key === "ArrowDown" ? 1 : -1);
    (i < 0 ? e.currentTarget.querySelector<HTMLElement>(".pj-find input") : rows[Math.min(i, rows.length - 1)])?.focus();
  };

  return (
    <div className="pj-step" onKeyDown={arrows}>
      <div className="pj-head">
        <div className="tt">
          <h3 id="sheet-title">{t("addProject.title")}</h3>
          <p className="sub">{t("addProject.sub")}</p>
        </div>
        {online.length > 1 && machine && (
          <button
            type="button"
            className="pj-env"
            aria-haspopup="menu"
            aria-label={`${t("addProject.machine")}: ${machine.machineName}`}
            data-testid="add-project-machine"
            onClick={(e) => setMenu(menu ? null : { anchor: e.currentTarget, keyboard: e.detail === 0 })}
          >
            <EnvironmentBadge machine={machine} size="sm" />
            <span>{machine.machineName}</span>
            <Icon name="chevD" className="sm" />
          </button>
        )}
      </div>
      {menu && (
        <PopMenu
          label={t("addProject.machine")}
          anchor={menu.anchor}
          keyboard={menu.keyboard}
          align="right"
          onClose={() => setMenu(null)}
          items={online.map((m) => ({ id: m.machineId, label: m.machineName, icon: m.machineId === mid ? "check" : "blank", run: () => onMachine(m.machineId) }))}
        />
      )}
      {!machine ? (
        <div className="pj-box">
          <div className="pj-empty">{t("addProject.noMachines")}</div>
        </div>
      ) : (
        <>
          <div className="pj-find">
            <Icon name="search" />
            <input
              autoFocus
              aria-label={t("addProject.find")}
              placeholder={t("addProject.find")}
              spellCheck={false}
              autoComplete="off"
              value={find}
              onChange={(e) => setFind(e.target.value)}
              onKeyDown={(e) => {
                // Down goes on into the list below.
                if (e.key === "ArrowDown") {
                  e.preventDefault();
                  e.currentTarget.closest(".pj-step")?.querySelector<HTMLElement>("button.pj-row")?.focus();
                  return;
                }
                if (e.key !== "Enter") return;
                e.preventDefault();
                if (typed) onPlace(normalizeBrowserPath(text));
                else if (shown[0]) onPlace(shown[0].path);
              }}
            />
            {machine.local && <button type="button" className="btn sm" onClick={() => void pick()}>{t("addProject.choose")}</button>}
          </div>
          {typed ? (
            <div className="pj-box pj-gap">
              <button type="button" className="pj-row" data-testid="add-project-typed" onClick={() => onPlace(normalizeBrowserPath(text))}>
                <Icon name="folder" />
                <span className="pj-path">{text}</span>
                <span className="pj-val"><kbd className="pj-key">↵</kbd></span>
              </button>
            </div>
          ) : (
            (repos === null || shown.length > 0 || needle !== "") && (
              <>
                <div className="pj-sec">{t("addProject.recent")}</div>
                <div className="pj-box" data-testid="add-project-recent">
                  {repos === null ? (
                    <div className="pj-empty">{t("addProject.finding")}</div>
                  ) : shown.length === 0 ? (
                    <div className="pj-empty">{t("addProject.noMatch")}</div>
                  ) : (
                    shown.map((r) => (
                      <button key={r.path} type="button" className="pj-row pj-repo" onClick={() => onPlace(r.path)}>
                        <Icon name="folder" />
                        <span className="pj-what">
                          <span>{folderName(r.path)}</span>
                          <span className="pj-path">{r.path}</span>
                        </span>
                        {r.branch && (
                          <span className="pj-val">
                            <Icon name="branch" className="sm" />
                            {r.branch}
                          </span>
                        )}
                      </button>
                    ))
                  )}
                </div>
              </>
            )
          )}
          <div className="pj-box pj-gap">
            <button type="button" className="pj-row" onClick={onBrowse}>
              <Icon name="folderOpen" />
              <span>{t("addProject.browseOther")}</span>
              <span className="pj-val"><Icon name="chevR" className="sm" /></span>
            </button>
            {machineCan(machine, "project_groups") && (
              <button type="button" className="pj-row" data-testid="add-project-new-group" onClick={onGroup}>
                <Icon name="layers" />
                <span>{t("addProject.newGroup")}</span>
                <span className="pj-val"><Icon name="chevR" className="sm" /></span>
              </button>
            )}
          </div>
        </>
      )}
      <div className="sheet-foot">
        <button type="button" className="btn" onClick={() => st.set({ sheet: null })}>{t("cancel")}</button>
      </div>
    </div>
  );
}

type Mode = "worktree" | "inPlace" | "group";

/**
 * The second step: the folder chosen, its name, and how agents work in it, offered by what it is. group: a new project
 * group, its root chosen here or none; upgrade: the in-place project of this folder made a group under its name.
 */
function PlaceStep({ machine, several, path, listing: given, group, upgrade, agent, then, onBack, onPlace }: {
  machine: Machine;
  several: boolean;
  path: string;
  listing?: ListFoldersResponse;
  group: boolean;
  upgrade?: string;
  agent?: string;
  then?: Then;
  onBack?: () => void;
  onPlace: (path: string) => void;
}) {
  const { t } = useTranslation("sheets");
  const st = useStore();
  const act = useAction();
  const mid = machine.machineId;
  const here = machine.local;
  const mine = st.projects.filter((p) => p.machineId === mid);
  const taken = new Set(mine.map((p) => p.projectId));
  const anyScript = namesInAnyScript(machine);
  const onlyGroup = group || !!upgrade;
  const [root, setRoot] = useState(path);
  const [id, setId] = useState(upgrade ?? (path ? projectIdFromFolder(folderName(path), taken, anyScript) : ""));
  const [named, setNamed] = useState(false);
  const [mode, setMode] = useState<Mode | null>(null);
  const [base, setBase] = useState("");
  const [browsing, setBrowsing] = useState<"root" | "extra" | null>(null);

  // The folder, as its machine tells it (asked, unless the folder browser just read it).
  const [listing, setListing] = useState<ListFoldersResponse | null>(given ?? null);
  const [readError, setReadError] = useState("");
  useEffect(() => {
    if (onlyGroup || given) return;
    let gone = false;
    local.listMachineFolders({ machineId: mid, path }).then(
      (r) => !gone && setListing(r),
      (e) => !gone && setReadError(errorText(e)),
    );
    return () => {
      gone = true;
    };
  }, [mid, path, given, onlyGroup]);

  // The repositories in it, when it is no repository itself and could be a group's root.
  const canRoot = machineCan(machine, "project_groups") && machineCan(machine, "project_group_root");
  const searching = onlyGroup || (canRoot && !!listing && !listing.repo);
  const repos = useGroupRepos(machine, root, id.trim(), searching);
  const kind = onlyGroup ? "group" : !listing ? null : listing.repo ? "repo" : searching && repos.found === null ? null : (repos.found?.length ?? 0) >= 2 ? "several" : "folder";
  const how: Mode = onlyGroup ? "group" : (mode ?? (kind === "repo" ? "worktree" : kind === "several" ? "group" : "inPlace"));
  const existing = !onlyGroup && listing ? mine.find((p) => p.path === listing.fullPath || p.path === path) : undefined;

  // A folder inside a repository: its top is offered, where each session can have a worktree. Read up from the folder.
  const [inside, setInside] = useState("");
  useEffect(() => {
    if (kind !== "folder" || !listing) return;
    let gone = false;
    const up = folderCrumbs(listing.path).slice(0, -1).reverse().filter((c) => !isUnchoosableFolderRoot(c.path)).slice(0, 8);
    void (async () => {
      for (const c of up) {
        let r: ListFoldersResponse;
        try {
          r = await local.listMachineFolders({ machineId: mid, path: c.path });
        } catch {
          // A folder above it that can't be read ends the search: the note is a suggestion, nothing waits on it.
          return;
        }
        if (gone) return;
        if (r.repo) return setInside(r.path);
      }
    })();
    return () => {
      gone = true;
    };
  }, [kind, listing, mid]);

  const name = (s: string) => {
    setId(s);
    setNamed(true);
  };
  const chooseRoot = (p: string) => {
    setRoot(p);
    if (!named) setId(projectIdFromFolder(folderName(p), taken, anyScript));
  };
  const pickRoot = async () => {
    if (!here) return setBrowsing("root");
    const p = await window.hermesh?.pickDirectory();
    if (p) chooseRoot(p);
  };
  const pickOther = async () => {
    if (!here) return setBrowsing("extra");
    const p = await window.hermesh?.pickDirectory();
    if (p) repos.addOther(p);
  };

  const done = (projectId: string, worktree: boolean, toast: string) => {
    forgetWorktree(mid, projectId);
    st.set({ sheet: null });
    st.show(toast);
    void st.refresh();
    then?.(projectId, worktree);
  };
  const add = async (e: FormEvent) => {
    e.preventDefault();
    const projectId = id.trim().normalize("NFC"); // a name pasted from a macOS folder may not be
    // Already a project: a new session takes it as it is.
    if (existing) return then && (st.set({ sheet: null }), then(existing.projectId, existing.workspace !== Workspace.IN_PLACE));
    if (how === "group") {
      const ok = await act.go(() => saveGroup(mid, projectId, root, repos.picked));
      if (ok) done(projectId, true, t("addGroup.added", { name: projectId }));
      else void st.refresh();
      return;
    }
    const worktree = how === "worktree";
    const ok = await act.go(() =>
      local.addProject({
        machineId: mid,
        projectId,
        path,
        workspace: worktree ? Workspace.WORKTREE : Workspace.IN_PLACE,
        defaultBaseRef: worktree ? base : "",
        agents: agent ? [agent] : [],
      }),
    );
    if (ok) done(projectId, worktree, t("addProject.added", { name: projectId }));
  };

  if (browsing)
    return (
      <FolderBrowser
        machine={mid}
        machineName={machine.machineName}
        start={root || "~"}
        onBack={() => setBrowsing(null)}
        onChoose={(p) => {
          setBrowsing(null);
          if (browsing === "root") chooseRoot(p);
          else repos.addOther(p);
        }}
      />
    );

  const reaching = existing ? [] : grantsReaching(st.clients, mid, id.trim());
  const count = repos.found?.length ?? 0;
  const ready = existing ? !!then : id.trim() !== "" && (how === "group" ? repos.picked.length >= 2 : !!listing && kind !== null);
  const list = <GroupRepoList repos={repos} root={root} onAddOther={() => void pickOther()} />;
  const option = (value: Mode, title: string, desc: string, children?: ReactNode) => (
    <Choice key={value} on={how === value} title={title} desc={desc} testId={`add-how-${value}`} onPick={() => setMode(value)}>
      {children}
    </Choice>
  );

  return (
    <form className="pj-step" onSubmit={(e) => void add(e)}>
      <div className={`pj-head ${upgrade ? "" : "one"}`}>
        {onBack && (
          <button type="button" className="pj-back" aria-label={t("addProject.back")} title={t("addProject.back")} onClick={onBack}>
            <Icon name="chevL" />
          </button>
        )}
        <div className="tt">
          <h3 id="sheet-title">{t(upgrade ? "addGroup.upgradeTitle" : "addProject.title")}</h3>
          {upgrade && <p className="sub">{t("addGroup.upgradeSub")}</p>}
        </div>
        {several && (
          <span className="pj-env ro" aria-label={`${t("addProject.machine")}: ${machine.machineName}`}>
            <EnvironmentBadge machine={machine} size="sm" />
            <span>{machine.machineName}</span>
          </span>
        )}
      </div>

      <div className="fgroup">
        <div className="pj-place" data-testid="add-project-place">
          <span className={`pj-tile ${kind ?? ""}`}>
            <Icon name={kind === "group" || kind === "several" ? "layers" : "folder"} />
          </span>
          <span className="pj-what">
            <span className="pj-name">
              {group ? t("addGroup.root") : folderName(path) || path}
              {kind === "repo" && listing?.branch && (
                <span className="pj-tag">
                  <Icon name="branch" className="sm" />
                  {listing.branch}
                </span>
              )}
              {(kind === "several" || (kind === "group" && root)) && repos.found && <span className="pj-tag">{t("addGroup.reposIn", { count })}</span>}
            </span>
            <span className={`pj-path ${group && !root ? "none" : ""}`} title={group ? root : path}>
              {group ? root || t("addGroup.rootHint") : path}
            </span>
          </span>
          {group ? (
            <button type="button" className="btn sm" onClick={() => void pickRoot()}>{t(root ? "addProject.change" : here ? "addProject.choose" : "addProject.browse")}</button>
          ) : (
            onBack && <button type="button" className="link pj-change" onClick={onBack}>{t("addProject.change")}</button>
          )}
        </div>
        <div className="frow">
          <label className="fl" htmlFor="pj-id">{t("addProject.name")}</label>
          <span className="fv">
            <input id="pj-id" className="field mono" style={{ width: 240 }} autoFocus value={existing?.projectId ?? id} disabled={!!upgrade || !!existing} onChange={(e) => name(e.target.value)} />
          </span>
        </div>
      </div>

      {readError ? (
        <p className="pj-note err" data-testid="add-project-error">{readError}</p>
      ) : existing ? (
        <p className="pj-note" data-testid="add-project-existing">{t(then ? "addProject.existsUse" : "addProject.exists", { name: existing.projectId })}</p>
      ) : onlyGroup ? (
        <>
          <p className="pj-note">{t("addGroup.hint")}</p>
          {list}
        </>
      ) : kind === null ? (
        <p className="pj-note">{t("addProject.reading", { machine: machine.machineName })}</p>
      ) : (
        <>
          <div className="pj-sec">{t("addProject.workspace")}</div>
          {kind === "folder" ? (
            <div className="pj-opt only" data-testid="add-how-inPlace">
              <div className="pj-opt-h">
                <span className="pj-opt-t">
                  <b>{t("addProject.inPlace")}</b>
                  <span>{t("addProject.notRepo")}</span>
                </span>
              </div>
            </div>
          ) : (
            <div className="pj-opts" role="radiogroup" aria-label={t("addProject.workspace")}>
              {kind === "repo"
                ? option(
                    "worktree",
                    t("addProject.worktree"),
                    t("addProject.worktreeHint"),
                    listing && (
                      <label className="pj-base">
                        <span>{t("addProject.baseRef")}</span>
                        <select className="psel" value={base} onChange={(e) => setBase(e.target.value)}>
                          <option value="">{t("addProject.currentBranch", { branch: listing.branch || "HEAD" })}</option>
                          {listing.branches.map((b) => (
                            <option key={b} value={b}>{b}</option>
                          ))}
                        </select>
                      </label>
                    ),
                  )
                : option("group", t("addGroup.group"), t("addGroup.hint"), list)}
              {option("inPlace", t("addProject.inPlace"), t("addProject.inPlaceHint"))}
            </div>
          )}
          {inside && (
            <p className="pj-note" data-testid="add-project-inside-repo">
              {t("addProject.insideRepo", { root: inside })}{" "}
              <button type="button" className="link" onClick={() => onPlace(inside)}>{t("addProject.useRoot")}</button>
            </p>
          )}
        </>
      )}

      {id.trim() !== "" && reaching.length > 0 && (
        <p className="pj-reach" data-testid="add-project-reach">
          <Icon name="info" className="sm" />
          <span>
            {[
              reaching.some((g) => g.all) && t("addProject.reachAll", { names: names(reaching.filter((g) => g.all).map((g) => g.client)) }),
              reaching.some((g) => !g.all) && t("addProject.reachNamed", { names: names(reaching.filter((g) => !g.all).map((g) => g.client)), project: id.trim() }),
            ]
              .filter(Boolean)
              .join(" ")}
          </span>
        </p>
      )}
      <ErrorLine text={repos.extraError || act.error} />
      <div className="sheet-foot">
        <button type="button" className="btn" onClick={() => st.set({ sheet: null })}>{t("cancel")}</button>
        <button type="submit" className="btn primary" disabled={act.busy || !ready}>
          {act.busy ? t("addProject.adding") : t("addProject.add")}
        </button>
      </div>
    </form>
  );
}

/** One way of working, as a card: picked, it shows what goes with it (a base branch, the repositories). */
function Choice({ on, title, desc, testId, onPick, children }: { on: boolean; title: string; desc: string; testId: string; onPick: () => void; children?: ReactNode }) {
  return (
    <div className={`pj-opt ${on ? "on" : ""}`}>
      <button type="button" role="radio" aria-checked={on} className="pj-opt-h" data-testid={testId} onClick={onPick}>
        <span className="pj-radio" />
        <span className="pj-opt-t">
          <b>{title}</b>
          <span>{desc}</span>
        </span>
      </button>
      {on && children && <div className="pj-opt-x">{children}</div>}
    </div>
  );
}

/** Agents by name, as the lists name them (Her by hers). */
function names(clients: { label: string; herMachineId: string }[]): string {
  const sep = i18n.language.startsWith("zh") || i18n.language.startsWith("ja") ? "、" : ", ";
  return [...new Set(clients.map((c) => (c.herMachineId ? "Her" : c.label)))].join(sep);
}
