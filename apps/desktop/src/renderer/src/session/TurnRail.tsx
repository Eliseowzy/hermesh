import { useContext, useEffect, useLayoutEffect, useMemo, useRef, useState, type ReactNode } from "react";
import { useTranslation } from "react-i18next";
import type { Client } from "@hermesh/proto/local";
import type { Failure } from "@hermesh/proto/session";
import { failureTitle, isInterruption, stepSummary, turnTimeLine } from "@hermesh/core";
import { AgentSenderAvatar } from "../components";
import { PersonAvatar } from "../share/Share";
import { isImageAttachment } from "./attachments";
import { People, type ChatRow } from "./Chat";
import { nearestTick, railShown, railTurns, tickPlaces, type RailTurn } from "./railModel";
import { resolveUserSender } from "./senderModel";
import type { VirtualRows } from "./useVirtualRows";

/** Room above the first tick and below the last. */
const PAD = 12;

/** What the rail needs of a turn: its first row, its message's row, and whether it failed. */
export type RailMark = { key: string; promptKey?: string; failed: boolean };

/**
 * Down a long conversation's left edge, one tick per turn: the turns in sight longer and brighter, a failed one red.
 * Hovered, the tick under the pointer grows and a card says what its turn was (`card`: what is in it); clicked, the
 * turn comes into view and its message is washed, as a clicked quote's is. The conversation itself stays the way to
 * read it, so the rail is for the pointer only. A coding session's (SessionTurnRail) and Her's (her/HerTurnRail.tsx).
 */
export function TurnRail<T extends RailMark>({ scroller, turns, turnOf, live, reveal, dock, wheel, card }: {
  scroller: HTMLElement | null;
  turns: readonly T[];
  /** Each row's turn, by the row's key. */
  turnOf: ReadonlyMap<string, number>;
  /** The last turn goes on. */
  live: boolean;
  reveal: VirtualRows["scrollToKey"];
  dock: number;
  /** Scrolls the conversation: the rail lies over its margin, where a wheel scrolls it. */
  wheel: (dy: number) => void;
  card: (t: T, live: boolean) => ReactNode;
}) {
  const rail = useRef<HTMLDivElement>(null);
  const [height, setHeight] = useState(0);
  const [shown, setShown] = useState(false);
  const [seen, setSeen] = useState<readonly [number, number]>([-1, -1]);
  const [hot, setHot] = useState(-1);
  const [awake, setAwake] = useState(false);
  const latest = useRef({ turns, turnOf, dock });
  latest.current = { turns, turnOf, dock };
  const look = useRef<() => void>(() => {});

  useLayoutEffect(() => {
    const el = rail.current;
    if (!el) return;
    const ro = new ResizeObserver(() => setHeight(el.clientHeight));
    ro.observe(el);
    setHeight(el.clientHeight);
    return () => ro.disconnect();
  }, []);

  // Which turns are in sight: those of the rows drawn between the bar over the top and the control over the bottom.
  useEffect(() => {
    if (!scroller) return;
    let frame = 0;
    let sleep: ReturnType<typeof setTimeout> | undefined;
    const measure = () => {
      frame = 0;
      const { turns, turnOf, dock } = latest.current;
      setShown(railShown(turns.length, scroller.scrollHeight, scroller.clientHeight));
      const box = scroller.getBoundingClientRect();
      const top = box.top + (parseFloat(getComputedStyle(scroller).scrollPaddingTop) || 0);
      const bottom = box.bottom - dock;
      let a = -1;
      let b = -1;
      for (const el of scroller.querySelectorAll<HTMLElement>("[role=log] > .vrow")) {
        const r = el.getBoundingClientRect();
        if (r.height === 0 || r.bottom <= top || r.top >= bottom) continue;
        const i = turnOf.get(el.dataset.stepKey ?? "");
        if (i === undefined) continue;
        if (a < 0 || i < a) a = i;
        if (i > b) b = i;
      }
      setSeen((s) => (s[0] === a && s[1] === b ? s : [a, b]));
    };
    const schedule = () => {
      if (!frame) frame = requestAnimationFrame(measure);
    };
    look.current = schedule;
    const onScroll = () => {
      schedule();
      setAwake(true);
      clearTimeout(sleep);
      sleep = setTimeout(() => setAwake(false), 1200);
    };
    scroller.addEventListener("scroll", onScroll, { passive: true });
    const ro = new ResizeObserver(schedule);
    ro.observe(scroller);
    if (scroller.firstElementChild) ro.observe(scroller.firstElementChild);
    schedule();
    return () => {
      scroller.removeEventListener("scroll", onScroll);
      ro.disconnect();
      cancelAnimationFrame(frame);
      clearTimeout(sleep);
      look.current = () => {};
    };
  }, [scroller]);
  useEffect(() => look.current(), [turns, turnOf, dock]);

  const { ys } = tickPlaces(turns.length, height - 2 * PAD);
  const last = turns.length - 1;
  const at = (y: number) => nearestTick(ys, y - PAD);

  const jump = (i: number) => {
    const t = turns[i];
    reveal(t.key, {
      block: "start",
      then: () => {
        if (!t.promptKey || !scroller) return;
        const el = scroller.querySelector<HTMLElement>(`[role=log] > [data-step-key="${CSS.escape(t.promptKey)}"]`);
        if (!el) return;
        el.classList.add("rtn-flash");
        setTimeout(() => el.classList.remove("rtn-flash"), 1500);
      },
    });
  };

  // The card fades out showing the turn it showed.
  const lastHot = useRef(-1);
  if (hot >= 0) lastHot.current = hot;
  const shows = shown && hot >= 0 ? hot : lastHot.current < turns.length ? lastHot.current : -1;

  return (
    <div
      ref={rail}
      className={`trail ${shown ? "on" : ""} ${awake ? "awake" : ""}`}
      style={{ bottom: dock + 8 }}
      aria-hidden="true"
      data-testid="turn-rail"
      onMouseMove={(e) => setHot(shown ? at(e.clientY - e.currentTarget.getBoundingClientRect().top) : -1)}
      onMouseLeave={() => setHot(-1)}
      onClick={() => hot >= 0 && jump(hot)}
      onWheel={(e) => wheel(e.deltaMode === 1 ? e.deltaY * 16 : e.deltaMode === 2 ? e.deltaY * (scroller?.clientHeight ?? 0) : e.deltaY)}
    >
      {shown &&
        turns.map((t, i) => (
          <i
            key={t.key}
            className={`trail-tick${i >= seen[0] && i <= seen[1] ? " in" : ""}${i === hot ? " hot" : ""}${t.failed ? " err" : ""}`}
            style={{ top: PAD + ys[i] }}
          />
        ))}
      {shows >= 0 && turns[shows] && (
        <RailCard at={shows} y={PAD + ys[shows]} room={height} on={shown && hot >= 0}>
          {card(turns[shows], live && shows === last)}
        </RailCard>
      )}
    </div>
  );
}

/** The card beside the rail: centred on its tick, kept inside the rail; moving from tick to tick it glides, as the sidebar's card does. */
function RailCard({ at, y, room, on, children }: { at: number; y: number; room: number; on: boolean; children: ReactNode }) {
  const el = useRef<HTMLDivElement>(null);
  const [top, setTop] = useState(0);
  const [glide, setGlide] = useState(false);
  useLayoutEffect(() => {
    const h = el.current?.offsetHeight ?? 0;
    setTop(Math.max(0, Math.min(room - h, y - h / 2)));
  }, [at, y, room]);
  useEffect(() => setGlide(on), [on]);
  return (
    <div ref={el} className={`trail-card${on ? " on" : ""}${glide && on ? " glide" : ""}`} style={{ top }} data-testid="turn-card">
      {children}
    </div>
  );
}

/** A coding session's rail: its turns from its rows (railModel.ts). */
export function SessionTurnRail({ rows, failure, running, clients, starter, ...rail }: {
  scroller: HTMLElement | null;
  rows: readonly ChatRow[];
  failure: Failure | undefined;
  running: boolean;
  reveal: VirtualRows["scrollToKey"];
  dock: number;
  wheel: (dy: number) => void;
  clients: Client[];
  starter: string;
}) {
  // While a turn goes on, an earlier failure the session still carries isn't its.
  const { turns, turnOf } = useMemo(() => railTurns(rows, running ? undefined : failure, isInterruption), [rows, failure, running]);
  return <TurnRail {...rail} turns={turns} turnOf={turnOf} live={running} card={(t, live) => <SessionTurn t={t} live={live} clients={clients} starter={starter} />} />;
}

/** What a coding session's turn was: its number and time, who asked and what, how the agent's last words began, and what it did. */
function SessionTurn({ t, live, clients, starter }: { t: RailTurn; live: boolean; clients: Client[]; starter: string }) {
  const { t: tr } = useTranslation("session");
  const people = useContext(People);
  const sender =
    t.promptKey !== undefined
      ? resolveUserSender(t, starter, clients, people, tr("sidebar.disconnectedGrant", { ns: "common" }))
      : { kind: "self" as const };
  const person = sender.kind === "human" ? people.person?.(sender.id, sender.name) : undefined;
  const images = t.attachments.filter(isImageAttachment).length;
  const files = t.attachments.length - images;
  const when = t.at ? turnTimeLine(t.at, undefined, new Date()) : null;
  const ask = t.wake ? tr("chat.taskFinished", { title: t.wake }) : t.prompt;
  const steps = t.calls.length > 0 ? stepSummary(t.calls) : "";
  return (
    <>
      <div className="trail-h">
        <span className="trail-n">{tr("chat.railTurn", { turn: t.turn })}</span>
        {when && (
          <>
            <span>·</span>
            <span>{when}</span>
          </>
        )}
        {sender.kind === "human" && (
          <span className="trail-by">
            {person && <PersonAvatar person={person} size="xs" />}
            {sender.name}
          </span>
        )}
        {sender.kind === "agent" && (
          <span className="trail-by">
            <AgentSenderAvatar client={sender.client} isHer={sender.isHer} />
            {tr("chat.sentBy", { name: sender.name })}
          </span>
        )}
      </div>
      {ask !== "" && <div className="trail-q">{ask}</div>}
      {(images > 0 || files > 0) && (
        <div className="trail-att">
          {[images > 0 && tr("chat.railImages", { count: images }), files > 0 && tr("chat.railFiles", { count: files })].filter(Boolean).join(" · ")}
        </div>
      )}
      {live ? (
        <div className="trail-a"><span className="shimmer">{tr("chat.inProgress")}</span></div>
      ) : t.failed ? (
        <div className="trail-a err">{tr("chat.turnFailed", { turn: t.turn, title: failureTitle(t.failure?.kind ?? 0, t.failure) })}</div>
      ) : (
        t.reply !== "" && <div className="trail-a">{t.reply}</div>
      )}
      {steps !== "" && <div className="trail-f">{steps}</div>}
    </>
  );
}
