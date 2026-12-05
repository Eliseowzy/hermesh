import { useEffect, useMemo, useRef, useState, type KeyboardEvent as ReactKeyboardEvent, type RefObject } from "react";
import { useTranslation } from "react-i18next";
import { herStatus, type SessionView } from "@hermesh/her-client";
import { SessionStatus, type Session } from "@hermesh/proto/session";
import {
  agoText, clockText, codingAgentTitle, conversationTasks, createdDate, dateOf, displayTitle, elapsedSeconds, isActive, isFailed, listTime, updatedDate,
  type ConversationTasks, type TeamState,
} from "@hermesh/core";
import { AgentLogo } from "@hermesh/ui";
import { EnvironmentBadge, Icon } from "../icons";
import { keys } from "../platform";
import { TitleShine } from "../runningMotion";
import { useNow, useStore } from "../store";
import { chatOf, showCard } from "./Conversation";
import { useHer } from "./context";
import { envState } from "./environments";
import { menuKeys } from "./menus";

// The capsule under Her's avatar (docs/her-team.md §17, docs/her-task-capsule-demo.html): one thing at a time, the
// first that holds. Her's machine offline; Her's own status while she types, compacts or retries; the most urgent
// state of the tasks this conversation holds a card of; her name while nothing goes on. Only a state of the tasks is
// pressed: the state goes to the most urgent card (each click within 5 seconds to the next), ⌄ lists them all.

/** How long a click on the capsule counts as the one before's next. */
const CYCLE_MS = 5000;
/** How long the pointer rests on the state before it says where a click goes. */
const TIP_MS = 450;
/** How long "1 / 3 · title" shows after a click. */
const CHIP_MS = 2000;

/** The tasks of the conversation on screen: those it holds a card of. */
function useConversationTasks(view: SessionView | null | undefined, now: Date): ConversationTasks {
  const st = useStore();
  const ids = useMemo(() => (view ? chatOf(view).flatMap((i) => (i.kind === "session" ? [i.started.session_id] : [])) : []), [view]);
  return useMemo(() => conversationTasks(st.sessions, ids, now), [st.sessions, ids, now]);
}

export function Capsule({ view, name }: { view?: SessionView | null; name: string }) {
  const { t } = useTranslation(["her", "common"]);
  const her = useHer();
  const now = useNow(view?.live?.retry ? 1000 : 30_000);
  const state = envState(her.machine);
  const status = view ? herStatus(view, now.getTime()) : null;
  const tasks = useConversationTasks(view, now);
  const [open, setOpen] = useState<false | "mouse" | "key">(false);
  const [tip, setTip] = useState(false);
  const [chip, setChip] = useState<{ at: string; s: Session } | null>(null);
  const cursor = useRef<{ id: string; at: number } | null>(null);
  const tipTimer = useRef<ReturnType<typeof setTimeout>>(undefined);
  const chipTimer = useRef<ReturnType<typeof setTimeout>>(undefined);
  const chev = useRef<HTMLButtonElement>(null);
  useEffect(() => () => (clearTimeout(tipTimer.current), clearTimeout(chipTimer.current)), []);

  // Offline, before anything: the machine's own icon, faded as the session list fades it, and when it was last seen.
  if (state.kind === "offline") {
    return (
      <div className="her-cap still off" role="status" data-testid="her-cap">
        <EnvironmentBadge machine={her.machine} state="offline" size="sm" showDot={false} className="her-cap-dev" />
        <span className="her-cap-t">{state.seen ? t("her:cap.offlineSeen", { ago: agoText(state.seen, now) }) : t("her:cap.offline")}</span>
      </div>
    );
  }
  // Her's own status, short-lived, alone: no state of the tasks, no ⌄, nothing to press.
  if (status) {
    const text = t(`her:line.${status}`);
    return (
      <div className="her-cap still" data-testid="her-cap">
        <span className="her-id-n her-id-st stitle run" title={text}>
          {text}
          <TitleShine text={text} />
        </span>
      </div>
    );
  }
  if (tasks.team.tag.kind === "quiet") {
    return (
      <div className="her-cap still" data-testid="her-cap">
        <span className="her-id-n">{name}</span>
      </div>
    );
  }

  const next = (): { i: number; s: Session } | null => {
    const list = tasks.active;
    if (list.length === 0) return null;
    const c = cursor.current;
    const was = c && Date.now() - c.at < CYCLE_MS ? list.findIndex((s) => s.sessionId === c.id) : -1;
    const i = was < 0 ? 0 : (was + 1) % list.length;
    return { i, s: list[i] };
  };
  const jump = () => {
    const n = next();
    if (!n) return;
    cursor.current = { id: n.s.sessionId, at: Date.now() };
    clearTimeout(tipTimer.current);
    setTip(false);
    showCard(her.key, n.s.sessionId);
    setChip({ at: `${n.i + 1} / ${tasks.active.length}`, s: n.s });
    clearTimeout(chipTimer.current);
    chipTimer.current = setTimeout(() => setChip(null), CHIP_MS);
  };
  const toCard = (s: Session) => {
    setOpen(false);
    cursor.current = { id: s.sessionId, at: Date.now() };
    showCard(her.key, s.sessionId);
  };
  const target = tip ? next() : null;
  return (
    <div className="her-cap-w">
      <div className="her-cap seg" data-testid="her-cap">
        <button
          className="her-cap-go"
          aria-label={t("common:team.goMost")}
          data-testid="her-cap-go"
          onClick={jump}
          onMouseEnter={() => {
            clearTimeout(tipTimer.current);
            tipTimer.current = setTimeout(() => setTip(true), TIP_MS);
          }}
          onMouseLeave={() => {
            clearTimeout(tipTimer.current);
            setTip(false);
          }}
        >
          <Words team={tasks.team} />
        </button>
        <button
          ref={chev}
          className={`her-cap-chev ${open ? "on" : ""}`}
          aria-haspopup="menu"
          aria-expanded={!!open}
          aria-label={t("common:team.listTitle")}
          title={t("common:team.listTitle")}
          data-testid="her-cap-list"
          onClick={(e) => setOpen(open ? false : e.detail ? "mouse" : "key")}
        >
          <Icon name="chevD" className="sm" />
        </button>
      </div>
      {target && !open && !chip && (
        <div className="her-cap-tip" role="tooltip">
          {t("common:team.jumpTo", { title: displayTitle(target.s) })}
        </div>
      )}
      {chip && !open && (
        <div className="her-cap-chip" role="status" data-testid="her-cap-chip">
          <Mark s={chip.s} />
          <span className="n">{chip.at}</span>
          <b>{displayTitle(chip.s)}</b>
        </div>
      )}
      {open && <TaskList tasks={tasks} by={open} current={cursor.current} onCard={toCard} onClose={(focus) => (setOpen(false), focus && chev.current?.focus())} anchor={chev} />}
    </div>
  );
}

/** The state of the tasks, the most urgent alone: what waits, what failed, or what runs. */
function Words({ team }: { team: TeamState }) {
  const { t } = useTranslation("common");
  const tag = team.tag;
  if (tag.kind === "quiet") return null;
  if (tag.kind === "waiting" || tag.kind === "needYou") {
    return (
      <span className="tag-w">
        <i className="dot-w" aria-hidden="true" />
        {tag.kind === "waiting" ? (
          <span className="tag-wait tag-t">
            <span className="vf">{t("team.waiting", { agent: codingAgentTitle(tag.agent) })}</span>
            <span className="vs">{t("team.waitingShort")}</span>
          </span>
        ) : (
          <span className="tag-wait tag-t">{t("team.needYou", { count: tag.count })}</span>
        )}
      </span>
    );
  }
  if (tag.kind === "failed") {
    return (
      <span className="tag-w">
        <i className="dot-f" aria-hidden="true" />
        <span className="tag-t">{t("team.failed", { count: tag.count })}</span>
      </span>
    );
  }
  const text = t("team.working", { count: tag.count });
  return (
    <span className="tag-w">
      <span className="tag-logos" aria-hidden="true">
        {team.runningAgents.slice(0, 3).map((a) => (
          <AgentLogo key={a} agent={a} size={14} />
        ))}
      </span>
      <span className="tag-t stitle run">
        {text}
        <TitleShine text={text} />
      </span>
    </span>
  );
}

/** A task's mark, as its card has it. */
function Mark({ s }: { s: Session }) {
  if (s.status === SessionStatus.WAITING_INPUT) return <i className="dot-w" aria-hidden="true" />;
  if (isFailed(s)) return <i className="dot-f" aria-hidden="true" />;
  if (isActive(s)) return <AgentLogo agent={s.agent} size={15} />;
  return <Icon name="check" className="sm tm-ok" />;
}

/**
 * ⌄: the conversation's tasks, one row each, grown from the capsule, not modal: what waits or failed, what runs, what
 * finished in the last day, between hairlines. A row goes to its card; "Open ↗" (on hover), or ⌘↩, opens the task.
 * ↑↓ move, Esc or a click elsewhere closes it.
 */
function TaskList({ tasks, by, current, onCard, onClose, anchor }: {
  tasks: ConversationTasks;
  by: "mouse" | "key";
  current: { id: string; at: number } | null;
  onCard: (s: Session) => void;
  onClose: (focus: boolean) => void;
  anchor: RefObject<HTMLButtonElement | null>;
}) {
  const { t } = useTranslation("common");
  const st = useStore();
  const now = useNow(1000);
  const box = useRef<HTMLDivElement>(null);
  useEffect(() => {
    (by === "key" ? box.current?.querySelector<HTMLElement>("[role=menuitem]") : box.current)?.focus();
    const outside = (e: MouseEvent) => ![box, anchor].some((r) => r.current?.contains(e.target as Node)) && onClose(false);
    const blur = () => onClose(false);
    document.addEventListener("mousedown", outside);
    window.addEventListener("blur", blur);
    return () => {
      document.removeEventListener("mousedown", outside);
      window.removeEventListener("blur", blur);
    };
  }, []);
  const open = (s: Session) => (onClose(false), st.select(s.sessionId));
  const group = (s: Session) => (s.status === SessionStatus.WAITING_INPUT || isFailed(s) ? 0 : isActive(s) ? 1 : 2);
  const recent = current && Date.now() - current.at < CYCLE_MS ? current.id : null;
  const onKeys = (e: ReactKeyboardEvent) => {
    if (e.key === "Enter" && (e.metaKey || e.ctrlKey)) {
      const id = (document.activeElement as HTMLElement | null)?.dataset.session;
      const s = id && tasks.list.find((x) => x.sessionId === id);
      if (s) {
        e.preventDefault();
        e.stopPropagation();
        open(s);
      }
      return;
    }
    menuKeys(e, box.current, () => onClose(true));
  };
  return (
    <div className="her-tasks" role="menu" aria-label={t("team.listTitle")} tabIndex={-1} ref={box} onKeyDown={onKeys} data-testid="her-tasks">
      <div className="her-tasks-h">
        <b>{t("team.listTitle")}</b>
        <span>{tasks.list.length}</span>
      </div>
      <div className="her-tasks-b">
        {tasks.list.map((s, i) => {
          const title = displayTitle(s);
          const state =
            s.status === SessionStatus.WAITING_INPUT ? <span className="s w">{t("team.statusWaiting")}</span>
            : isFailed(s) ? <span className="s f">{t("team.statusFailed")}</span>
            : isActive(s) ? <span className="s">{clockText(elapsedSeconds(dateOf(s.progress?.turnStartedAt) ?? createdDate(s), now))}</span>
            : (
                <span className="s">
                  {st.unreadSessions.has(s.sessionId) && <i className="dot-u" aria-hidden="true" />}
                  {listTime(updatedDate(s), now)}
                </span>
              );
          const more = isActive(s) && s.progress?.currentTool ? `\n${s.progress.currentTool}` : isFailed(s) && s.progress?.lastFailure?.message ? `\n${s.progress.lastFailure.message}` : "";
          return (
            <div key={s.sessionId} className="her-tasks-g">
              {i > 0 && group(tasks.list[i - 1]) !== group(s) && <div className="her-tasks-sep" role="separator" />}
              <button
                className={`her-tasks-r ${recent === s.sessionId ? "cur" : ""}`}
                role="menuitem"
                tabIndex={-1}
                data-session={s.sessionId}
                title={title + more}
                onMouseMove={(e) => e.currentTarget.focus()}
                onClick={() => onCard(s)}
              >
                <span className="mk">
                  <Mark s={s} />
                </span>
                <b>{title}</b>
                <span className="rt">
                  {state}
                  <span
                    className="op"
                    data-testid="her-tasks-open"
                    onClick={(e) => {
                      e.stopPropagation();
                      open(s);
                    }}
                  >
                    {t("team.open")}
                    <Icon name="ext" className="sm" />
                  </span>
                </span>
              </button>
            </div>
          );
        })}
      </div>
      <div className="her-tasks-f" aria-hidden="true">
        <span><kbd>↑</kbd><kbd>↓</kbd> {t("team.keySelect")}</span>
        <span><kbd>↩</kbd> {t("team.keyCard")}</span>
        <span><kbd>{keys("CmdOrCtrl+↩")}</kbd> {t("team.keyOpen")}</span>
      </div>
    </div>
  );
}
