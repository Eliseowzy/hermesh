import type { ReactNode } from "react";
import { useTranslation } from "react-i18next";
import { SessionStatus, type Session } from "@hermesh/proto/session";
import { clockText, createdDate, dateOf, displayTitle, elapsedSeconds, isActive, needsAttention } from "@hermesh/core";
import { AgentLogo, agentName, grantColor, Mark, type GrantLook } from "@hermesh/ui";
import { i18n } from "../../../shared/i18n";
import { grantFace } from "../components";
import { DeviceIcon, Icon } from "../icons";
import { remoteDesktopItem } from "../machineMenu";
import { openRemoteDesktop } from "../screen/ScreenPanel";
import { machineName, placeLine } from "../Sidebar";
import { useNow, useStore, type Store } from "../store";
import { FinishedRow, RunningRow, useTeam } from "../team";
import { OWNER_ID, sessionKeys } from "./Map";

/** "In Progress": a tile per session at work (those that wait for the owner or failed are under Needs You). */
export function Working() {
  const team = useTeam();
  return (
    <section aria-label={i18n.t("common:team.inProgress")}>
      <div className="sec-h">
        {i18n.t("common:team.inProgress")}
        {team.running.length > 0 && <span className="n">{team.running.length}</span>}
      </div>
      {team.running.length > 0 ? (
        <div className="wtiles" role="list">
          {team.running.map((s) => <div key={s.sessionId} role="listitem"><Tile s={s} /></div>)}
        </div>
      ) : (
        <Idle />
      )}
    </section>
  );
}

/** A session at work, as on the iPhone: its agent and how long, its title, where it is, the tool in use, and a bar that moves. */
function Tile({ s }: { s: Session }) {
  const st = useStore();
  const now = useNow(1000);
  const since = dateOf(s.progress?.turnStartedAt) ?? createdDate(s);
  return (
    <button className="card wtile" onClick={() => st.select(s.sessionId)}>
      <span className="wtile-h">
        <AgentLogo agent={s.agent} size={22} />
        <span className="tm-when">{clockText(elapsedSeconds(since, now))}</span>
      </span>
      <b>{displayTitle(s)}</b>
      <small>{placeLine(st, s)}</small>
      <code>{s.progress?.currentTool}</code>
      <span className="wtile-bar" aria-hidden="true"><i /></span>
    </button>
  );
}

/**
 * The sessions through a node picked on the map, whatever their state: those that need the owner, those at work, then
 * the last three that finished; the heading names the node.
 */
export function Through({ pick, onClear }: { pick: string; onClear: () => void }) {
  const { t } = useTranslation("overview");
  const st = useStore();
  const team = useTeam();
  const through = (list: Session[]) => list.filter((s) => sessionKeys(s).includes(pick));
  const rows = [...through(team.waiting), ...through(team.failed), ...through(team.running), ...through(team.finished).slice(0, 3)];
  return (
    <section aria-label={describe(st, pick).text}>
      <div className="sec-h"><Condition pick={pick} count={rows.length} onClear={onClear} /></div>
      {rows.length > 0 ? (
        <div className="card wk-list" role="list">
          {rows.map((s) => <div key={s.sessionId} role="listitem">{isActive(s) ? <RunningRow s={s} /> : needsAttention(s) ? <NeedRow s={s} /> : <FinishedRow s={s} />}</div>)}
        </div>
      ) : (
        <div className="card wnone">{t("working.noneThrough")}</div>
      )}
    </section>
  );
}

/** A session that waits for the owner or failed, among those through a node: which, from whom, and how it stands. */
function NeedRow({ s }: { s: Session }) {
  const { t } = useTranslation("overview");
  const st = useStore();
  const waits = s.status === SessionStatus.WAITING_INPUT;
  return (
    <button className="tm-row" onClick={() => st.select(s.sessionId)}>
      <i className={waits ? "dot-w" : "dot-f"} aria-hidden="true" />
      <span className="tm-main">
        <b>{displayTitle(s)}</b>
        <span>{placeLine(st, s)}</span>
      </span>
      <span className="tm-when">{waits ? t("working.waiting") : s.status === SessionStatus.CRASHED ? t("working.crashed") : t("working.failed")}</span>
    </button>
  );
}

/** What the rows are narrowed to, in words, with the way back. */
function Condition({ pick, count, onClear }: { pick: string; count: number; onClear: () => void }) {
  const { t } = useTranslation("overview");
  const st = useStore();
  const { icon, text } = describe(st, pick);
  // A machine picked can also be opened, which a click on it (these rows) does not say.
  const m = pick.startsWith("m:") ? st.machines.find((x) => x.machineId === pick.slice(2)) : undefined;
  const remote = m ? remoteDesktopItem(st, m) : null;
  return (
    <span className="wcond" role="status">
      {icon}
      <span>{text}</span>
      <span className="n">{t("working.matches", { count })}</span>
      {m && remote && (
        <button disabled={remote.enabled === false} title={remote.detail} onClick={() => openRemoteDesktop(st, m.machineId)}>
          {remote.label}
        </button>
      )}
      <button onClick={onClear}>{t("working.showAll")}</button>
    </span>
  );
}

function describe(st: Store, pick: string): { icon: ReactNode; text: string } {
  const id = pick.slice(2);
  if (pick.startsWith("g:")) {
    if (id === OWNER_ID) {
      return {
        icon: (
          <span className="av you" style={{ width: 16, height: 16 }} aria-hidden="true">
            <Icon name="person" />
          </span>
        ),
        text: i18n.t("overview:working.byYou"),
      };
    }
    const c = st.clients.find((x) => x.clientId === id);
    const label = c ? agentName(c.label) : i18n.t("overview:working.disconnected");
    return { icon: <GrantIcon c={c ?? { label }} size={16} />, text: i18n.t("overview:working.byGrant", { label }) };
  }
  if (pick.startsWith("m:")) {
    const m = st.machines.find((x) => x.machineId === id);
    return { icon: <DeviceIcon machine={m} className="sm" />, text: i18n.t("overview:working.onMachine", { machine: m?.local ? i18n.t("overview:thisMac") : machineName(st, id) }) };
  }
  return { icon: <Icon name="folder" className="sm" />, text: i18n.t("overview:working.inProject", { project: id.split("/").slice(1).join("/") }) };
}

function GrantIcon({ c, size }: { c: GrantLook; size: number }) {
  const label = c.label;
  const face = grantFace(c, size);
  if (face) return face;
  return (
    <span className="av" style={{ width: size, height: size, fontSize: size * 0.55, background: grantColor(label) }} aria-hidden="true">
      {label.slice(0, 1).toUpperCase()}
    </span>
  );
}

/** Nothing at work: a line that says so, and what will show here. */
function Idle() {
  const { t } = useTranslation("overview");
  return (
    <div className="card wrest" role="status">
      <Mark size={24} />
      <b>{t("working.nothingRuns")}</b>
      <span>{t("working.nothingRunsHint")}</span>
    </div>
  );
}
