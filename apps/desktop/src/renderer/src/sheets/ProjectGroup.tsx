import { useState } from "react";
import { useTranslation } from "react-i18next";
import { isProjectGroup, machineCan } from "@hermesh/core";
import { local } from "../api";
import { Icon } from "../icons";
import { forgetProjectChoices } from "../session/choices";
import { Switch } from "../settings/common";
import { useStore } from "../store";
import { inFolder } from "./AddGroup";
import { ErrorLine, useAction } from "./common";

/**
 * A project group's settings (docs/project-groups.md §3.3): its description, its root folder (read only), its
 * repositories, each with whether new sessions take it, and removing it. Each change is saved as it is made
 * (SetProjectGroup) and only changes sessions started after it.
 */
export function ProjectGroupSheet({ machineId, projectId }: { machineId: string; projectId: string }) {
  const { t } = useTranslation("sheets");
  const st = useStore();
  const g = st.projects.find((p) => p.machineId === machineId && p.projectId === projectId);
  const machine = st.machines.find((m) => m.machineId === machineId);
  const live = !!machine && (machine.online || machine.local);
  const subset = machineCan(machine, "project_group_subset");
  const [members, setMembers] = useState<{ projectId: string; offByDefault: boolean }[]>(() => g?.members.map((m) => ({ projectId: m.projectId, offByDefault: m.offByDefault })) ?? []);
  const [description, setDescription] = useState(g?.description ?? "");
  const [adding, setAdding] = useState(false);
  const act = useAction();
  if (!g) return null;
  const root = g.path;
  const projectOf = (id: string) => st.projects.find((p) => p.machineId === machineId && p.projectId === id);
  const others = st.projects.filter(
    (p) => p.machineId === machineId && p.repo && !isProjectGroup(p) && !members.some((m) => m.projectId === p.projectId) && (!root || inFolder(p.path, root)),
  );
  const on = members.filter((m) => !m.offByDefault).length;

  const save = async (next: typeof members, desc = description) => {
    const before = members;
    setMembers(next);
    const ok = await act.go(() =>
      local.setProjectGroup({
        machineId,
        group: { projectId, rootPath: root, description: desc.trim(), members: next.map((m) => ({ projectId: m.projectId, offByDefault: m.offByDefault })) },
      }),
    );
    if (!ok) setMembers(before);
    void st.refresh();
  };
  const remove = () =>
    st.set({
      sheet: {
        kind: "confirm",
        title: t("group.removeTitle", { name: projectId }),
        message: t("group.removeMessage"),
        button: t("group.removeButton"),
        run: async () => {
          await local.removeProject({ machineId, projectId });
          forgetProjectChoices(machineId, projectId);
        },
        done: t("group.removed", { name: projectId }),
      },
    });

  return (
    <>
      <h3 id="sheet-title">{projectId}</h3>
      <p className="sub">{t("group.sub", { count: members.length })}</p>
      <div className="fgroup">
        <div className="frow">
          <label className="fl" htmlFor="pg-desc">{t("group.description")}</label>
          <span className="fv">
            <input
              id="pg-desc"
              className="field"
              style={{ width: 300 }}
              value={description}
              disabled={!live}
              onChange={(e) => setDescription(e.target.value)}
              onBlur={() => description.trim() !== g.description && void save(members, description)}
            />
          </span>
        </div>
        <div className="frow">
          <span className="fl">{t("addGroup.root")}</span>
          <span className="fv mono pg-root" title={root}>{root || t("group.noRoot")}</span>
        </div>
      </div>
      <div className="pj-sec pj-split">
        <span>{t("addGroup.repos")}</span>
        {subset && <span>{t("group.takeByDefault")}</span>}
      </div>
      <div className="pj-box pg-list" data-testid="group-members">
        {members.map((m) => {
          const p = projectOf(m.projectId);
          return (
            <div key={m.projectId} className="pj-row pg-row" data-testid={`group-member-${m.projectId}`}>
              <span className="pg-name">
                <span>
                  {m.projectId}
                  {/* HEAD is "the branch checked out", shown by no name rather than a raw ref. */}
                  {p?.defaultBaseRef && p.defaultBaseRef !== "HEAD" && (
                    <span className="pg-base">
                      <Icon name="branch" className="sm" />
                      {p.defaultBaseRef}
                    </span>
                  )}
                </span>
                <span className="pj-path" title={p?.path}>{p?.path}</span>
              </span>
              <span className="pj-val">
                {subset && (
                  <Switch
                    on={!m.offByDefault}
                    label={t("group.takeLabel", { name: m.projectId })}
                    disabled={!live || act.busy || (!m.offByDefault && on <= 1)}
                    set={(v) => void save(members.map((x) => (x.projectId === m.projectId ? { ...x, offByDefault: !v } : x)))}
                  />
                )}
                <button
                  type="button"
                  className="btn sm"
                  disabled={!live || act.busy || members.length <= 2 || (!m.offByDefault && on <= 1)}
                  title={members.length <= 2 ? t("group.atLeastTwo") : undefined}
                  onClick={() => void save(members.filter((x) => x.projectId !== m.projectId))}
                >
                  {t("group.takeOut")}
                </button>
              </span>
            </div>
          );
        })}
        <button type="button" className="pj-row" disabled={!live || others.length === 0} aria-expanded={adding} onClick={() => setAdding((v) => !v)}>
          <Icon name="plus" />
          <span>{t("group.addRepo")}</span>
          {others.length === 0 && <span className="pj-val">{t(root ? "group.noneLeftInRoot" : "group.noneLeft")}</span>}
        </button>
        {adding &&
          others.map((p) => (
            <button
              key={p.projectId}
              type="button"
              className="pj-row pg-pick"
              data-testid={`group-add-${p.projectId}`}
              onClick={() => (setAdding(false), void save([...members, { projectId: p.projectId, offByDefault: false }]))}
            >
              <span className="pg-name">
                <span>{p.projectId}</span>
                <span className="pj-path">{p.path}</span>
              </span>
            </button>
          ))}
      </div>
      <p className="sheet-note">{t("group.onlyNew")}</p>
      <ErrorLine text={act.error} />
      <div className="sheet-foot">
        <button type="button" className="btn left" disabled={!live} onClick={remove}>{t("group.remove")}</button>
        <button type="button" className="btn primary" onClick={() => st.set({ sheet: null })}>{t("done")}</button>
      </div>
    </>
  );
}
