import { useRef, useState } from "react";
import type { TFunction } from "i18next";
import { useTranslation } from "react-i18next";
import type { Client } from "@hermesh/proto/local";
import { agoText, dateOf, monthDay, sameDay, updatedDate } from "@hermesh/core";
import { AgentTile, agentName } from "@hermesh/ui";
import { i18n } from "../../../shared/i18n";
import { local } from "../api";
import { AgentName, GrantAvatar } from "../components";
import { Icon } from "../icons";
import { mcpServer, mcpState } from "../personal";
import { hostOf } from "../sheets/Pairing";
import { machineName } from "../Sidebar";
import { useNow, useStore, type Store } from "../store";
import { GoRow, More, Row, SRow, Switch, useDismiss } from "./common";
import { LookSheet } from "./LookSheet";
import { Wakes } from "./Wakes";

/** Whole days until the grant ends (0 once it has). */
function daysLeft(c: Client, now: Date): number {
  const d = dateOf(c.expiresAt);
  return d ? Math.max(0, Math.ceil((d.getTime() - now.getTime()) / 86_400_000)) : 0;
}

/** "30 days left", or, in the last week, "Expires in 4 days" in a soft orange pill; Her's grant has no end (docs/her-mesh.md §3.6). */
function Left({ c, now, plain }: { c: Client; now: Date; plain?: boolean }) {
  const { t } = useTranslation("settings");
  if (c.herMachineId) return <span>{t("grants.her")}</span>;
  const days = daysLeft(c, now);
  if (days <= 7) {
    return <span className={plain ? "" : "grant-exp-pill"}>{t("grants.expiresIn", { count: days })}</span>;
  }
  return <span>{t("grants.daysLeft", { count: days })}</span>;
}

/** Names as a list ("a, b"). */
const listNames = (names: string[]) => list(names);

/** Names as a list ("a, b"). */
function list(names: string[]): string {
  return names.join(i18n.t("settings:listSeparator"));
}

/** Short project scope summary for a grant row ("全部项目", "仅 hermesh", "2 个项目"). */
function scopeShort(t: TFunction<"settings">, c: Client): string {
  if (c.herMachineId) return "";
  const raw = c.spec?.projectIds ?? [];
  if (raw.includes("*")) return t("grants.scopeAll");
  const ps = raw.filter(Boolean);
  if (ps.length === 1) return t("grants.scopeOne", { name: ps[0] });
  if (ps.length > 1) return t("grants.scopeCount", { count: ps.length });
  return "";
}

/**
 * Who used a grant last, and when, which tells grants apart: "hermesh 在用 ·
 * 2 分钟前", "3 天前用过". The names are those a hosted app's bots go by; an
 * agent on a computer names its conversations instead.
 */
function usedText(st: Store, c: Client, now: Date): string {
  const mine = st.sessions.filter((s) => s.createdBy === c.clientId).sort((a, b) => (dateOf(b.createdAt)?.getTime() ?? 0) - (dateOf(a.createdAt)?.getTime() ?? 0));
  const seen = dateOf(c.lastSeen);
  const started = dateOf(mine[0]?.createdAt);
  const last = !seen || (started && started > seen) ? started : seen;
  if (!last) return i18n.t("settings:grants.notUsed");
  const names = c.custodian ? [...new Set(mine.map((s) => s.createdAs).filter((n) => n))].slice(0, 2) : [];
  const ago = agoText(last, now);
  return names.length ? i18n.t("settings:grants.usedBy", { names: list(names), ago }) : i18n.t("settings:grants.usedAgo", { ago });
}

/** The ? button in the Access title bar: a personal-assistant flow badge and three short points. */
export function GrantsHelp() {
  const { t } = useTranslation("settings");
  const [open, setOpen] = useState(false);
  const wrap = useRef<HTMLSpanElement>(null);
  useDismiss(open, wrap, () => setOpen(false));
  return (
    <span className="proj-help-wrap no-drag" ref={wrap}>
      <button
        type="button"
        className={`proj-qbtn ${open ? "on" : ""}`}
        aria-label={t("grants.helpLabel")}
        aria-expanded={open}
        title={t("grants.helpLabel")}
        onClick={() => setOpen((v) => !v)}
      >
        <Icon name="q" />
      </button>
      {open && (
        <div className="proj-pop p-help grant-help-pop" role="dialog" aria-label={t("grants.helpLabel")}>
          <div className="proj-help-mock" aria-hidden="true">
            <span className="grant-ftag">{t("grants.helpFrom")}</span>
            <span>⟶</span>
            <span className="grant-ftag">{t("grants.helpTo")}</span>
          </div>
          <div className="proj-plist">
            <div>
              <b>{t("grants.helpLocalTitle")}</b>
              <span>{t("grants.helpLocalDesc")}</span>
            </div>
            <div>
              <b>{t("grants.helpScopeTitle")}</b>
              <span>{t("grants.helpScopeDesc")}</span>
            </div>
            <div>
              <b>{t("grants.helpRevokeTitle")}</b>
              <span>{t("grants.helpRevokeDesc")}</span>
            </div>
          </div>
        </div>
      )}
    </span>
  );
}

/** Connect Agent…, in the Access title bar once there is an agent (the empty page has its own). */
export function GrantsConnect() {
  const { t } = useTranslation("settings");
  const st = useStore();
  if (!st.clients.some((c) => !c.revoked)) return null;
  return (
    <button className="btn no-drag grant-connect" onClick={() => st.set({ sheet: { kind: "newGrant" } })}>
      <Icon name="plus" />
      {t("grants.connect")}
    </button>
  );
}

// The line about connections from before the switch, once read (per device).
const inheritedSeen = "hermesh.mcpInheritedSeen";

/**
 * MCP connections (docs/connect-methods.md): the owner's switch, then the
 * connections themselves. Turning it on opens its sheet; turning it off asks
 * first, naming what it disconnects. An owner from before the switch who has
 * such connections keeps it on, and is told once.
 */
function McpSection({ list, row }: { list: Client[]; row: (c: Client) => React.ReactNode }) {
  const { t } = useTranslation("settings");
  const st = useStore();
  const mcp = mcpState(st.status);
  const server = mcpServer(st.status);
  const [seen, setSeen] = useState(() => localStorage.getItem(inheritedSeen) === "1");
  // Without an account there is no owner whose choice it would be.
  if (!st.status?.initialized || st.status.signedOut) return null;
  if (!mcp.switchable) {
    // A core from before the switch: its MCP connections, as they are.
    return list.length ? (
      <div>
        <div className="fhead grant-head">{t("grants.mcpHead")}<span className="grant-tag warn">{t("grants.mcpTag", { server })}</span></div>
        <div className="fgroup" role="list" aria-label={t("grants.mcpHead")}>{list.map(row)}</div>
      </div>
    ) : null;
  }
  const turnOff = () =>
    st.set({
      sheet: {
        kind: "confirm",
        title: t("grants.mcpOffTitle"),
        message: list.length ? t("grants.mcpOffMessage", { count: list.length, names: listNames(list.map((c) => agentName(c.label))) }) : t("grants.mcpOffMessageNone"),
        button: t(list.length ? "grants.mcpOffButton" : "grants.mcpOffButtonNone"),
        run: async () => {
          const r = await local.setMCPAllowed({ allowed: false });
          await st.refresh();
          st.show(r.disconnected ? t("grants.mcpOffDone", { count: r.disconnected }) : t("grants.mcpOffDoneNone"));
        },
      },
    });
  return (
    <div data-testid="mcp-section">
      <div className="fhead grant-head">
        {t("grants.mcpHead")}
        <span className={`grant-tag ${mcp.on ? "warn" : ""}`}>
          {mcp.on && <Icon name="warn" />}
          {t("grants.mcpTag", { server })}
        </span>
      </div>
      {mcp.inherited && !seen && (
        <div className="set-banner grant-inherited" role="status">
          <div className="ft">{t("grants.mcpInherited", { count: list.length })}</div>
          <button className="btn" onClick={() => (localStorage.setItem(inheritedSeen, "1"), setSeen(true))}>{t("grants.mcpInheritedOk")}</button>
        </div>
      )}
      <div className="fgroup" role="list" aria-label={t("grants.mcpHead")}>
        <SRow title={t("grants.mcpAllow")} desc={mcp.on ? t("grants.mcpAllowOn", { server }) : t("grants.mcpAllowOff")}>
          <Switch on={mcp.on} label={t("grants.mcpAllow")} set={(on) => (on ? st.set({ sheet: { kind: "mcpOn" } }) : turnOff())} />
        </SRow>
        {list.map(row)}
      </div>
      <p className="set-note">{t("grants.mcpNote")}</p>
    </div>
  );
}

/** Access: the grants by the way they connect, each opening what it may use and changing or ending it. */
export function Grants({ open, select }: { open: string; select: (id: string) => void }) {
  const { t } = useTranslation("settings");
  const st = useStore();
  const now = useNow(60_000);
  const clients = st.clients.filter((c) => !c.revoked);
  const c = clients.find((x) => x.grantId === open);
  const connect = () => st.set({ sheet: { kind: "newGrant" } });
  if (c) return <GrantDetail c={c} />;
  const row = (x: Client) => {
    const scope = scopeShort(t, x);
    const used = usedText(st, x, now);
    return (
      <GoRow key={x.grantId} icon={<GrantAvatar c={x} size="md" />} title={agentName(x.label)} sub={scope ? `${scope} · ${used}` : used} onClick={() => select(x.grantId)}>
        <span className="fv-side">
          <Left c={x} now={now} />
        </span>
      </GoRow>
    );
  };
  // An MCP connection's key is held by a server; every other agent holds its own.
  const own = clients.filter((x) => !x.custodian);
  const held = clients.filter((x) => x.custodian);

  if (clients.length === 0) {
    return (
      <div className="form">
        <div className="grant-empty" data-testid="grants-empty">
          <div className="grant-cluster" aria-hidden="true">
            <span><AgentTile agent="grokbot" size={34} /></span>
            <span><AgentTile agent="muse" size={34} /></span>
            <span><AgentTile agent="xiaodou" size={34} /></span>
          </div>
          <b>{t("grants.emptyTitle")}</b>
          <span className="grant-empty-sub">{t("grants.emptySub")}</span>
          <button className="btn primary" onClick={connect}>{t("grants.connect")}</button>
          <span className="grant-empty-foot">{t("grants.emptyFoot")}</span>
        </div>
        <McpSection list={held} row={row} />
      </div>
    );
  }

  return (
    <div className="form">
      <div data-testid="cli-section">
        <div className="fhead grant-head">
          {t("grants.cliHead")}
          <span className="grant-tag ok">
            <Icon name="shield" />
            {t("grants.cliTag")}
          </span>
        </div>
        {own.length > 0 && (
          <div className="fgroup" role="list" aria-label={t("grants.cliHead")}>
            {own.map(row)}
          </div>
        )}
        <p className="set-note">{t("grants.cliNote")}</p>
      </div>
      <McpSection list={held} row={row} />
      <p className="set-note grant-hint">{t("grants.listHint")}</p>
    </div>
  );
}

function GrantDetail({ c }: { c: Client }) {
  const { t } = useTranslation("settings");
  const st = useStore();
  const now = useNow(30_000);
  const all = st.sessions.filter((s) => s.createdBy === c.clientId);
  const today = all.filter((s) => sameDay(updatedDate(s), now)).length;
  const expires = dateOf(c.expiresAt);
  const seen = dateOf(c.lastSeen);
  const agents = (c.spec?.agents ?? []).filter((a) => a !== "*");
  const projects = (c.spec?.projectIds ?? []).filter((p) => p !== "*");
  const machines = (c.spec?.machineIds ?? []).filter((m) => m !== "*");
  const name = agentName(c.label);
  const warn = !c.herMachineId && daysLeft(c, now) <= 7;
  const [editing, setEditing] = useState(false);
  const scope = (renew: boolean) => st.set({ sheet: { kind: "scope", clientId: c.clientId, renew } });
  const rename = () => setEditing(true);
  const revoke = () =>
    st.set({
      sheet: {
        kind: "confirm",
        title: t("grants.disconnectTitle", { name }),
        message: t("grants.disconnectMessage"),
        button: t("grants.disconnectButton"),
        run: async () => {
          const r = await local.revokeClient({ grantId: c.grantId });
          const offline = r.acks.filter((a) => !a.ok).map((a) => a.machineName);
          st.show(offline.length ? t("grants.disconnectedOffline", { name, machines: list(offline) }) : t("grants.disconnected", { name }));
        },
      },
    });
  return (
    <div className="form">
      <div className="set-hero dhero">
        <button className="dhero-av" aria-label={t("grants.renameTitle")} title={t("grants.renameTitle")} onClick={rename}>
          <GrantAvatar c={c} size="xl" />
        </button>
        <b>{name}</b>
        {!c.herMachineId && <span className="sub">{t("grants.validUntil", { date: expires ? monthDay(expires) : "—" })}</span>}
        <span className={`set-pill ${warn ? "warn" : "on"}`}>
          <i />
          <Left c={c} now={now} plain />
        </span>
      </div>
      <div>
        <div className="grant-sec-h">
          <div className="fhead">{t("grants.canUse")}</div>
          {/* Her's grant has no scope or expiry to change (UpdateClient refuses it). */}
          {!c.herMachineId && (
            <button type="button" className="link" onClick={() => scope(false)}>
              {t("grants.changeScope")}
            </button>
          )}
        </div>
        <div className="fgroup">
          <Row k={t("grants.projects")}>{projects.length ? list(projects) : t("grants.allProjectsLater")}</Row>
          <Row k={t("grants.machines")}>{machines.length ? list(machines.map((id) => machineName(st, id))) : t("grants.allMachinesLater")}</Row>
          <Row k={t("grants.codingAgents")}>{agents.length ? agents.map((a) => <AgentName key={a} agent={a} full />) : t("grants.allCodingAgents")}</Row>
          {c.custodian && <Row k={t("grants.through")}>{t("grants.throughValue", { server: hostOf(c.custodian) })}</Row>}
        </div>
      </div>
      <div className="set-acts">
        <button className="btn danger" onClick={revoke}>{t("grants.disconnect")}</button>
        <span className="push" />
        <button className="btn" onClick={rename}>{t("grants.rename")}</button>
        {!c.herMachineId && (
          <button className={`btn ${warn ? "primary" : ""}`} onClick={() => scope(true)}>
            {t("grants.renew")}
          </button>
        )}
      </div>
      <Wakes c={c} />
      {editing && <LookSheet c={c} st={st} close={() => setEditing(false)} />}
      <More>
        <div className="fgroup">
          <div className="frow">
            <span className="fl">{t("grants.sessions")}</span>
            <span className="fv">
              {t("grants.sessionCount", { today, total: all.length })}
              <button className="btn sm" disabled={all.length === 0} onClick={() => { window.hermesh?.showInMain({ grant: c.clientId }); setTimeout(() => window.close(), 0); }}>
                {t("showInMain")}
              </button>
            </span>
          </div>
          {(c.online || seen) && <Row k={t("grants.lastOnline")}>{c.online ? t("grants.now") : agoText(seen!, now)}</Row>}
          <Row k={t("grants.fingerprint")}>
            <span className="mono sel-text">{c.fingerprint}</span>
          </Row>
        </div>
      </More>
    </div>
  );
}
