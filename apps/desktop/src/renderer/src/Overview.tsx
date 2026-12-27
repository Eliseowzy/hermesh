import { useState } from "react";
import { Trans, useTranslation } from "react-i18next";
import { agoText, dateOf } from "@hermesh/core";
import { Icon } from "./icons";
import { Attention } from "./overview/Attention";
import { LinkMap } from "./overview/Map";
import { dayText } from "./overview/Usage";
import { Through, Working } from "./overview/Working";
import { layoutOf, setSidebar } from "./layout";
import { useNow, useStore } from "./store";
import { notNow } from "./start";
import { FinishedRow, useTeam } from "./team";
import "./overview/overview.css";

// The overview (docs/overview-usage.md) is what goes on now, and asks for no counts: what needs the owner beyond the
// session list, what runs, the link map of grants, machines and projects, and what finished last. What was used and
// what is left are in the account menu (overview/UsageLimits.tsx).
// On a machine only, the same for this Mac: nothing waits on it, and the map is its own.
export function Overview() {
  const { t } = useTranslation("overview");
  const st = useStore();
  const now = useNow(30_000);
  // A node picked on the map (a grant, machine or project) shows the sessions through it under the map.
  const [pick, setPick] = useState("");
  return (
    <>
      <div className="ctool drag">
        <div className="ctitle" />
      </div>
      <div className="cscroll">
        <div className="ov">
          <div className="ov-h">
            <div className="ov-t">
              <h1>{t("title")}</h1>
              <span>{dayText(now)}</span>
            </div>
          </div>
          <HerNotOn />
          {st.sessionsUnreachable.length > 0 && <Unreachable now={now} />}
          <Attention now={now} />
          <Working />
          <section aria-label={t("map.title")}>
            <div className="sec-h">
              {t("map.title")}
              {/* A machine only has no grants to manage. */}
              {!st.status?.machineOnly && <button className="link" onClick={() => window.hermesh?.openSettings("grants")}>{t("working.manageAccess")}</button>}
            </div>
            <LinkMap pick={pick} onPick={setPick} now={now} />
          </section>
          {pick ? <Through pick={pick} onClear={() => setPick("")} /> : <RecentlyFinished />}
        </div>
      </div>
    </>
  );
}

/** Machines whose sessions can't be listed now: offline, or not answering (as the iPhone says it). */
function Unreachable({ now }: { now: Date }) {
  const { t } = useTranslation("overview");
  const st = useStore();
  const gone = st.sessionsUnreachable.map((u) => {
    const m = st.machines.find((x) => x.machineId === u.machineId);
    return { name: u.machineName, online: m?.online ?? false, seen: dateOf(m?.lastSeen) };
  });
  const g = gone[0];
  const many = gone.length > 1;
  const key = many ? "unreachable.many" : g.online ? "unreachable.notResponding" : "unreachable.offline";
  const more = many
    ? gone.map((x) => x.name).join(t("listSeparator"))
    : g.online
      ? t("unreachable.retrying")
      : g.seen
        ? t("unreachable.lastOnline", { ago: agoText(g.seen, now) })
        : t("unreachable.reconnect");
  return (
    <div className="ov-warn" role="status">
      <Icon name="wifi" />
      <span>
        <Trans t={t} i18nKey={key} values={{ name: g.name, count: gone.length }} components={{ b: <b /> }} />
        {" · "}
        {more}
      </span>
    </div>
  );
}

/**
 * The three sessions that finished last (docs/her-team.md §14.4). Every session is the sidebar's list: See All
 * shows it while the sidebar is hidden.
 */
function RecentlyFinished() {
  const { t } = useTranslation("common");
  const st = useStore();
  const team = useTeam();
  if (team.finished.length === 0) return null;
  return (
    <section aria-label={t("team.recentlyFinished")}>
      <div className="sec-h">
        {t("team.recentlyFinished")}
        {layoutOf(st).sidebar === "hidden" && <button className="link" onClick={() => setSidebar(st, true)}>{t("team.seeAll")}</button>}
      </div>
      <div className="card wk-list">
        {team.finished.slice(0, 3).map((s) => <FinishedRow key={s.sessionId} s={s} />)}
      </div>
    </section>
  );
}

/** After Not Now, while Her runs nowhere (docs/her-team.md §4.6): a line that brings her first run back. */
function HerNotOn() {
  const { t } = useTranslation("common");
  const st = useStore();
  if (st.status?.machineOnly || st.machines.length === 0 || st.machines.some((m) => m.her?.enabled) || !notNow()) return null;
  return (
    <div className="ov-warn her-off" role="status">
      <Icon name="her" />
      <span>{t("team.herOff")}</span>
      <button className="link" onClick={() => st.set({ selection: { kind: "her" } })}>{t("team.turnHerOn")}</button>
    </div>
  );
}
