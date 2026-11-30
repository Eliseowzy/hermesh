import { useEffect, useLayoutEffect, useMemo, useRef, useState, type CSSProperties, type ReactNode, type Ref } from "react";
import { useTranslation } from "react-i18next";
import type { Client, Machine } from "@hermesh/proto/local";
import { SessionStatus, type Session } from "@hermesh/proto/session";
import { agoText, codingAgentTitle, createdDate, dateOf, isActive, isFailed, monthDay, sameDay } from "@hermesh/core";
import { AgentLogo, agentName, grantColor, Mark, type GrantLook } from "@hermesh/ui";
import { i18n } from "../../../shared/i18n";
import { grantFace } from "../components";
import { problemShort, problemsOf, severe } from "../health";
import { Icon } from "../icons";
import { hostOf } from "../sheets/Pairing";
import { useStore } from "../store";
import { isWindowHidden, onWindowHiddenChange } from "../visibility";
import {
  flowStrokeWidth,
  grantKey,
  HUB,
  layout,
  OWNER_ID,
  sessionKeys,
  W,
  type Spot,
} from "./mapLayout";

export { OWNER_ID, sessionKeys };

/** A session the map shows: a turn in progress, a question open, or a failure. */
export function liveOnMap(s: Session): boolean {
  return s.status !== SessionStatus.ARCHIVED && (isActive(s) || s.status === SessionStatus.WAITING_INPUT || isFailed(s));
}

// "Connections": who may use this computer (grants: a personal agent connects only
// while it runs a command, so they are never drawn offline, plus "You" while a
// session the owner started has not finished), Hermesh in the middle, the
// machines, and their projects; sessions along the same sender → machine → project
// route merge into one weighted path (thicker with more unsettled sessions), with
// moving dots while any session on that route is at work. On a machine only it is
// this Mac's: the grants that cover it, this Mac in the middle, its projects; one
// that never came is drawn faint, and a grant clicked opens a card of what it may
// do here. Drawn on a fixed stage that is scaled to the width, so the lines (SVG)
// and the nodes (HTML) stay together.

/**
 * The map; pick is the node the owner clicked (its links stay lit and
 * In Progress turns into the sessions through it), onPick toggles it ("" for
 * none).
 */
export function LinkMap({ pick, onPick, now }: { pick: string; onPick: (key: string) => void; now: Date }) {
  const { t } = useTranslation("overview");
  const st = useStore();
  const live = useMemo(() => st.sessions.filter(liveOnMap), [st.sessions]);
  const L = useMemo(
    () => layout(st, live, { pick, isWorking: isActive, moreLabel: (more, count) => i18n.t(`overview:map.${more}`, { count }) }),
    [st, live, pick],
  );
  const running = live.some(isActive);
  const offline = st.machines.some((m) => !m.online);
  const only = st.status?.machineOnly === true;
  // A machine only: grants that never came here, and the card of the one picked.
  const unseen = only && L.grants.some((n) => Boolean(n.client && !n.client.lastSeen));

  // Scale the stage to the card's width.
  const box = useRef<HTMLDivElement>(null);
  const [scale, setScale] = useState(1);
  useLayoutEffect(() => {
    const el = box.current;
    if (!el) return;
    const ro = new ResizeObserver(() => setScale(Math.min(1.15, el.clientWidth / W)));
    ro.observe(el);
    return () => ro.disconnect();
  }, []);

  // Hovering a node lights what it is linked to; without a hover, the picked node does.
  const [hover, setHover] = useState<string | null>(null);
  const focus = hover ?? (pick || null);
  const toggle = (key: string) => onPick(pick === key ? "" : key);
  // A machine only: a grant's card shows while the pointer rests on it (or
  // on the card), and stays while the grant is picked.
  const [peek, setPeek] = useState<string | null>(null);
  const overCard = useRef(false);
  useEffect(() => {
    if (!only) return;
    if (hover?.startsWith("g:") && hover !== grantKey(OWNER_ID)) {
      const t = setTimeout(() => setPeek(hover), 350);
      return () => clearTimeout(t);
    }
    // A moment to move onto the card.
    const t = setTimeout(() => !overCard.current && setPeek(null), 150);
    return () => clearTimeout(t);
  }, [hover, only]);
  const card = only ? L.grants.find((n) => n.client && n.key === (peek ?? pick)) : undefined;
  const cardRef = useRef<HTMLDivElement>(null);
  // Esc, or a click anywhere but the card and the grants, unpicks a grant.
  useEffect(() => {
    if (!pick.startsWith("g:") || pick === grantKey(OWNER_ID) || !only) return;
    const esc = (e: KeyboardEvent) => e.key === "Escape" && onPick("");
    const away = (e: MouseEvent) => {
      const el = e.target as Element;
      if (!cardRef.current?.contains(el) && !el.closest?.(".lm-node.g")) onPick("");
    };
    document.addEventListener("keydown", esc);
    document.addEventListener("mousedown", away);
    return () => {
      document.removeEventListener("keydown", esc);
      document.removeEventListener("mousedown", away);
    };
  }, [pick, only, onPick]);
  // A grant in focus also shows where it may work: the machines and projects its grant allows.
  const reach = useMemo(() => {
    const c = focus?.startsWith("g:") ? st.clients.find((x) => grantKey(x.clientId) === focus) : undefined;
    if (!c) return null;
    const allows = (scope: string[] | undefined, v: string) => !!scope && (scope.includes("*") || scope.includes(v));
    const keys = new Set<string>();
    for (const n of L.machines) if (allows(c.spec?.machineIds, n.machine.machineId)) keys.add(n.key);
    for (const n of L.projects) if (allows(c.spec?.machineIds, n.machineId) && allows(c.spec?.projectIds, n.projectId)) keys.add(n.key);
    return keys;
  }, [focus, L, st.clients]);
  const lit = useMemo(() => {
    if (!focus) return null;
    const keys = new Set([focus]);
    for (const p of L.paths) if (p.keys.includes(focus)) p.keys.forEach((k) => keys.add(k));
    for (const e of L.edges) if (e.keys.includes(focus)) e.keys.forEach((k) => keys.add(k));
    reach?.forEach((k) => keys.add(k));
    return keys;
  }, [focus, L, reach]);
  const on = (keys: string[]) => (lit && (keys.includes(focus ?? "") || (lit.size > 1 && keys.every((k) => lit.has(k)))) ? "on" : "");
  const inScope = (keys: string[]) => (reach && keys.every((k) => reach.has(k)) ? "scope" : "");
  const lightNode = (key: string) => (lit?.has(key) ? "on" : "");
  const onPath = (keys: string[]) => (lit && keys.includes(focus ?? "") ? "on" : "");

  // Comets: a dot and its fading tail along each running route's path. At
  // u (0–1, from the document's time) a comet's dots sit at u, u − 0.011, …
  // along it, faded in and out at its ends. Each path is sampled once and
  // each dot gets a track of it, so the compositor moves them, not the page.
  // Made after the map is drawn; the dots stay hidden until then.
  const comets = useRef<HTMLDivElement>(null);
  const flights = L.paths.map((p, i) => (p.atWork ? `${i}:${p.d}` : "")).join("|");
  useEffect(() => {
    if (!comets.current) return;
    const still = matchMedia("(prefers-reduced-motion: reduce)").matches;
    const anims: { a: Animation; offsetMs: number }[] = [];
    const now = new Map<string, Track>();
    comets.current.querySelectorAll<HTMLElement>("[data-i]").forEach((g) => {
      const d = L.paths[Number(g.dataset.i)].d;
      const t = now.get(d) ?? tracks.get(d) ?? track(d);
      now.set(d, t);
      const { at, keep, n } = t;
      const dur = Number(g.dataset.dur);
      const o = Number(g.dataset.o);
      g.querySelectorAll<HTMLElement>("i").forEach((c) => {
        const lag = Number(c.dataset.t) * 0.011;
        const base = Number(c.dataset.a);
        if (still) {
          c.style.transform = at(0.62 - o * 0.3 - lag);
          c.style.opacity = String(base);
          return;
        }
        // Where the head is at u, the dot is at u − lag (held at the start before), its opacity the comet's.
        const frames: Keyframe[] = [{ offset: 0, transform: at(0), opacity: 0 }];
        for (const k of keep) if (k / n <= 1 - lag) frames.push({ offset: lag + k / n, transform: at(k / n) });
        frames.push({ offset: 1, transform: at(1 - lag), opacity: 0 });
        for (const [offset, opacity] of [[0.1, base], [0.9, base]]) frames.splice(frames.findIndex((f) => (f.offset as number) > offset), 0, { offset, opacity });
        const a = c.animate(frames, { duration: dur, iterations: Infinity });
        const offsetMs = -o * dur;
        a.startTime = offsetMs; // u = (t / dur + o) % 1
        if (isWindowHidden()) a.pause();
        anims.push({ a, offsetMs });
      });
    });
    tracks = now;
    const offVis = onWindowHiddenChange((hidden) => {
      if (hidden) {
        anims.forEach(({ a }) => a.pause());
      } else {
        anims.forEach(({ a, offsetMs }) => {
          a.play();
          a.startTime = offsetMs;
        });
      }
    });
    return () => {
      offVis();
      anims.forEach(({ a }) => a.cancel());
    };
  }, [flights]);

  // The card floats over the map and what follows it, under its grant (the
  // stage is scaled about its top centre), so the map keeps its height.
  const b = box.current;
  const cardAt = card && b ? { left: b.offsetLeft + b.clientWidth / 2 + (card.x - W / 2) * scale, top: b.offsetTop + (card.y + card.h / 2 + 8) * scale } : null;
  const youLabel = i18n.t("common:sidebar.you");
  return (
    <div className="lmap-wrap">
    <div className={`lmap ${lit ? "focus" : ""}`}>
      <div className="lmap-top">
        <b>{t("map.title")}</b>
      </div>
      <div className="lmap-box" ref={box} style={{ height: L.H * scale }}>
        <div className="lmap-stage" style={{ width: W, height: L.H, transform: `scale(${scale})` }}>
          <div
            className={`lmap-aura ${running ? "on" : ""}`}
            style={{ left: L.hub.x - HUB.s - 22, top: L.hub.y - HUB.s - 16, width: (HUB.s + 22) * 2, height: (HUB.s + 16) * 2 }}
            aria-hidden="true"
          />
          <svg className="lmap-back" viewBox={`0 0 ${W} ${L.H}`} width={W} height={L.H} aria-hidden="true">
            {L.edges.map((e, i) => (
              <path key={i} className={`lm-edge ${e.off ? "off" : ""} ${on(e.keys)} ${inScope(e.keys)}`} d={e.d} />
            ))}
            {L.paths.map((p) => (
              <path key={p.id} className={`lm-flow ${onPath(p.keys)}`} d={p.d} style={{ strokeWidth: flowStrokeWidth(p.count) }} />
            ))}
          </svg>
          <div className="lmap-comets" ref={comets} aria-hidden="true">
            {L.paths.map((p, i) =>
              !p.atWork
                ? null
                : [0, 1].map((j) => (
                    <div key={`${p.id}-${j}`} className="lm-comet" data-i={i} data-o={j / 2} data-dur={4200 + i * 600}>
                      {[5, 4, 3, 2, 1, 0].map((t) => (
                        <i key={t} data-t={t} data-a={t ? 0.4 - t * 0.07 : 1} style={dot(t)} />
                      ))}
                    </div>
                  )),
            )}
          </div>

          <div
            className={`lmap-hub ${pick ? "back" : ""}`}
            style={{ left: L.hub.x - HUB.s, top: L.hub.y - HUB.s, width: HUB.s * 2 }}
            title={pick ? t("map.backToAll") : undefined}
            onClick={() => pick && onPick("")}
          >
            {only ? (
              <ThisMacHub />
            ) : (
              <>
                <div className="lmap-icon" style={{ width: HUB.s * 2, height: HUB.s * 2 }}>
                  <Mark size={46} />
                </div>
                <b>Hermesh</b>
                <span>
                  <Icon name="lock" className="sm" />
                  {t("map.encrypted")}
                </span>
              </>
            )}
          </div>

          {L.grants.map((n) => {
            const c = n.client;
            const label = c ? c.label : youLabel;
            return (
              <Node
                key={n.key}
                n={n}
                className={`g ${only && c && !c.lastSeen ? "off" : ""} ${lightNode(n.key)}`}
                pinned={pick === n.key}
                label={label}
                onFocus={setHover}
                onClick={() => toggle(n.key)}
              >
                {c ? <GrantIcon c={c} /> : <OwnerIcon />}
                <span className="lm-t">
                  <b>{c ? agentName(c.label) : youLabel}</b>
                  {c && (only && !c.lastSeen ? <small>{t("map.notYet")}</small> : <Expiry c={c} now={now} />)}
                </span>
              </Node>
            );
          })}
          {L.machines.map((n) => (
            <Node
              key={n.key}
              n={n}
              className={`m ${n.machine.online ? "" : "off"} ${lightNode(n.key)}`}
              label={n.machine.local ? t("thisMac") : n.machine.machineName}
              pinned={pick === n.key}
              onFocus={setHover}
              onClick={() => toggle(n.key)}
              onMenu={() => machineMenu(n.machine)}
            >
              <span className="lm-ic"><Icon name={machineIcon(n.machine)} /></span>
              <span className="lm-t">
                <b>{n.machine.local ? t("thisMac") : n.machine.machineName}</b>
                <span className="lm-agents">
                  {(n.machine.status?.agents ?? []).filter((a) => a.available && !a.disabled).map((a) => (
                    <span key={a.name} className={a.loggedIn ? "" : "out"} title={a.loggedIn ? undefined : t("map.notSignedIn")}>
                      <AgentLogo agent={a.name} size={13} />
                    </span>
                  ))}
                </span>
              </span>
              <MachineMeta m={n.machine} />
            </Node>
          ))}
          {L.projects.map((n) => (
            <Node
              key={n.key}
              n={n}
              className={`p ${n.online ? "" : "off"} ${lightNode(n.key)}`}
              label={n.projectId}
              pinned={pick === n.key}
              onFocus={setHover}
              onClick={() => toggle(n.key)}
            >
              <span className="lm-ic"><Icon name="folder" /></span>
              <span className="lm-t"><b>{n.projectId}</b></span>
              {!n.online && <small className="lm-meta">{t("map.offline")}</small>}
            </Node>
          ))}
          {L.extras.map((n) => <div key={n.key} className="lm-node more" style={pos(n)}>{n.label}</div>)}

        </div>
      </div>
      <div className="lmap-foot">
        {offline && <span><i className="off" />{t("map.offline")}</span>}
        {unseen && <span><i className="off" />{t("map.notYet")}</span>}
      </div>
    </div>
    {card?.client && cardAt && (
      <ClientCard
        ref={cardRef}
        c={card.client}
        now={now}
        style={cardAt}
        onMouseEnter={() => (overCard.current = true)}
        onMouseLeave={() => {
          overCard.current = false;
          setPeek(null);
        }}
      />
    )}
    </div>
  );
}

function Node({ n, className, pinned, label, onFocus, onClick, onMenu, children }: {
  n: Spot; className: string; pinned: boolean; label: string; onFocus: (k: string | null) => void; onClick: () => void; onMenu?: () => void; children: ReactNode;
}) {
  return (
    <button
      className={`lm-node ${className} ${pinned ? "pin" : ""}`}
      style={pos(n)}
      aria-label={label}
      aria-pressed={pinned}
      onContextMenu={onMenu && ((e) => (e.preventDefault(), onMenu()))}
      onMouseEnter={() => onFocus(n.key)}
      onMouseLeave={() => onFocus(null)}
      onFocus={() => onFocus(n.key)}
      onBlur={() => onFocus(null)}
      onClick={onClick}
    >
      {children}
    </button>
  );
}

/** A grant's second line: Personal agent, or how soon it expires once that is within a week. */
function Expiry({ c, now }: { c: Client; now: Date }) {
  const { t } = useTranslation("overview");
  const until = dateOf(c.expiresAt);
  const days = until ? Math.ceil((until.getTime() - now.getTime()) / 86_400_000) : Infinity;
  if (days > 7) return <small>{t("map.personalAgent")}</small>;
  return <small className="soon">{days <= 0 ? t("map.expiresToday") : t("map.expiresIn", { count: days })}</small>;
}

/** A machine only's hub: this Mac, whether it is online and takes new sessions. */
function ThisMacHub() {
  const { t } = useTranslation("overview");
  const st = useStore();
  const m = st.machines.find((x) => x.local);
  const online = st.status?.relayConnected === true;
  const paused = m?.status?.paused === true;
  // What keeps it from working says so first.
  const p = m ? problemsOf(m)[0] : undefined;
  return (
    <>
      <div className="lmap-icon mac" style={{ width: HUB.s * 2, height: HUB.s * 2 }} onContextMenu={(e) => (e.preventDefault(), m && machineMenu(m))}>
        <Icon name="laptop" />
      </div>
      <b>{t("thisMac")}</b>
      {p ? (
        <span className={severe(p) ? "bad" : "warn"}>
          <i className={`dotc ${severe(p) ? "bad" : "warn"}`} />
          {problemShort(p)}
        </span>
      ) : (
        <span>
          <i className={`dotc ${online && !paused ? "on" : paused ? "warn" : ""}`} />
          {!online ? t("map.offline") : paused ? t("map.paused") : t("map.accepting")}
        </span>
      )}
    </>
  );
}

/** A machine node's last word: what keeps it from working, paused, or offline. */
function MachineMeta({ m }: { m: Machine }) {
  const { t } = useTranslation("overview");
  const p = problemsOf(m)[0];
  if (p && m.online) return <small className={`lm-meta ${severe(p) ? "bad" : "warn"}`}>{problemShort(p)}</small>;
  if (m.status?.paused) return <small className="lm-meta">{t("map.paused")}</small>;
  return m.online ? null : <small className="lm-meta">{t("map.offline")}</small>;
}

/**
 * What a grant lets its agent do on this Mac (a machine only), under its
 * node: how much it is trusted, the projects and coding agents it may use
 * here, how long, and what it did here.
 */
function ClientCard({ c, now, style, ref, onMouseEnter, onMouseLeave }: {
  c: Client; now: Date; style: CSSProperties; ref: Ref<HTMLDivElement>; onMouseEnter: () => void; onMouseLeave: () => void;
}) {
  const { t } = useTranslation("overview");
  const st = useStore();
  const until = dateOf(c.expiresAt);
  const seen = dateOf(c.lastSeen);
  const today = st.sessions.filter((s) => s.createdBy === c.clientId && sameDay(createdDate(s), now)).length;
  const projects = c.spec?.projectIds ?? [];
  const agents = c.spec?.agents ?? [];
  const chips = (all: boolean, items: string[], allText: string) =>
    all || items.length === 0 ? <span>{allText}</span> : <span className="lm-chips">{items.map((x) => <em key={x}>{x}</em>)}</span>;
  return (
    <div className="lm-card" ref={ref} style={style} role="dialog" aria-label={agentName(c.label)} onMouseEnter={onMouseEnter} onMouseLeave={onMouseLeave}>
      <div className="lm-card-h">
        <GrantIcon c={c} />
        <b>{agentName(c.label)}</b>
      </div>
      <p className="lm-card-sub">{c.custodian ? t("card.custodian", { host: hostOf(c.custodian) }) : t("card.ownKey")}</p>
      <div className="lm-card-full">
        <Icon name="shield" />
        <span>{t("card.fullAccess")}</span>
      </div>
      <dl className="lm-card-kv">
        <dt>{t("card.projects")}</dt>
        <dd>{chips(projects.includes("*"), projects, t("card.allProjects"))}</dd>
        <dt>{t("card.agents")}</dt>
        <dd>{chips(agents.includes("*"), agents.map(codingAgentTitle), t("card.allAgents"))}</dd>
        <dt>{t("card.expiry")}</dt>
        <dd>{c.herMachineId ? t("card.noExpiry") : until ? t("card.daysLeft", { count: Math.max(0, Math.ceil((until.getTime() - now.getTime()) / 86_400_000)), date: monthDay(until) }) : "—"}</dd>
        <dt>{t("card.here")}</dt>
        <dd>{seen ? t("card.seen", { count: today, ago: agoText(seen, now) }) : t("map.notYet")}</dd>
      </dl>
      <p className="lm-card-note">{t("card.revokeElsewhere")}</p>
    </div>
  );
}

/** A machine node's context menu: its settings (a click on it drills down). */
async function machineMenu(m: Machine) {
  const id = await window.hermesh?.popupMenu([{ id: "settings", label: i18n.t("overview:map.machineSettings") }]);
  if (id === "settings") window.hermesh?.openSettings(`env/${m.machineId}`);
}

function GrantIcon({ c }: { c: GrantLook }) {
  const label = c.label;
  const face = grantFace(c, 26);
  if (face) return face;
  return (
    <span className="av" style={{ width: 26, height: 26, background: grantColor(label) }} aria-hidden="true">
      {label.slice(0, 1).toUpperCase()}
    </span>
  );
}

function OwnerIcon() {
  return (
    <span className="av you" style={{ width: 26, height: 26 }} aria-hidden="true">
      <Icon name="person" />
    </span>
  );
}

const pos = (n: Spot) => ({ left: n.x, top: n.y - n.h / 2, width: n.w, height: n.h });

/**
 * A dot's way along a path of the map's (M, L and C commands) at even speed:
 * at(u) is where it is when it has gone u (0–1) of the length, and keep the
 * steps (of n) where its track must turn for a straight move between them to
 * stay within 0.05 px of the curve.
 */
type Track = { at: (u: number) => string; keep: number[]; n: number };
/** The tracks of the comets on the map now, kept for when it is drawn again. */
let tracks = new Map<string, Track>();

function track(d: string): Track {
  const line: [number, number][] = [];
  for (const [, cmd, args] of d.matchAll(/([MLC])([^MLC]*)/g)) {
    const v = args.trim().split(/\s+/).map(Number);
    if (cmd !== "C") {
      line.push([v[0], v[1]]);
      continue;
    }
    const [x0, y0] = line.at(-1)!;
    for (let j = 1; j <= 48; j++) {
      const t = j / 48;
      const u = 1 - t;
      const b = [u * u * u, 3 * u * u * t, 3 * u * t * t, t * t * t];
      line.push([b[0] * x0 + b[1] * v[0] + b[2] * v[2] + b[3] * v[4], b[0] * y0 + b[1] * v[1] + b[2] * v[3] + b[3] * v[5]]);
    }
  }
  const at0 = [0];
  for (let j = 1; j < line.length; j++) at0.push(at0[j - 1] + Math.hypot(line[j][0] - line[j - 1][0], line[j][1] - line[j - 1][1]));
  const len = at0.at(-1)!;
  // Points 1 px apart by length.
  const n = Math.max(24, Math.ceil(len));
  const pts: [number, number][] = [];
  for (let k = 0, j = 1; k <= n; k++) {
    const want = (k / n) * len;
    while (j < line.length - 1 && at0[j] < want) j++;
    const f = at0[j] === at0[j - 1] ? 0 : (want - at0[j - 1]) / (at0[j] - at0[j - 1]);
    pts.push([line[j - 1][0] + (line[j][0] - line[j - 1][0]) * f, line[j - 1][1] + (line[j][1] - line[j - 1][1]) * f]);
  }
  const keep = new Set([0, n]);
  const simplify = (a: number, b: number) => {
    let worst = 0;
    let at = -1;
    for (let k = a + 1; k < b; k++) {
      const f = (k - a) / (b - a);
      const e = Math.hypot(pts[a][0] + (pts[b][0] - pts[a][0]) * f - pts[k][0], pts[a][1] + (pts[b][1] - pts[a][1]) * f - pts[k][1]);
      if (e > worst) [worst, at] = [e, k];
    }
    if (worst <= 0.05) return;
    keep.add(at);
    simplify(a, at);
    simplify(at, b);
  };
  simplify(0, n);
  const at = (u: number) => {
    const f = Math.min(1, Math.max(0, u)) * n;
    const k = Math.min(n - 1, Math.floor(f));
    const x = pts[k][0] + (pts[k + 1][0] - pts[k][0]) * (f - k);
    const y = pts[k][1] + (pts[k + 1][1] - pts[k][1]) * (f - k);
    return `translate(${x.toFixed(2)}px,${y.toFixed(2)}px)`;
  };
  return { at, keep: [...keep].sort((a, b) => a - b), n };
}

/** A comet's dot t (0 its head, 1–5 its tail, smaller; data-a, fainter), centred on where its track puts it. */
const dot = (t: number) => {
  const r = t ? 2.2 - t * 0.3 : 2.6;
  return { left: -r, top: -r, width: r * 2, height: r * 2 };
};

function machineIcon(m: Machine): string {
  if (m.local) return "laptop";
  const p = (m.status?.platform ?? "").toLowerCase();
  return p.includes("darwin") || p.includes("mac") ? "mini" : "server";
}
