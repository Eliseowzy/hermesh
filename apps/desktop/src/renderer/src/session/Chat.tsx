import { BringBack } from "./side/bringBack";
import { PdfCards } from "../PdfChat";
import { splitPdf, type PdfQuote } from "../pdfContext";
import { createContext, memo, useCallback, useContext, useEffect, useLayoutEffect, useMemo, useRef, useState, useSyncExternalStore, type CSSProperties, type MouseEvent, type ReactNode } from "react";
import { useTranslation } from "react-i18next";
import type { Client, Machine, SharePerson } from "@hermesh/proto/local";
import { PersonAvatar } from "../share/Share";
import { sharedSession } from "../share/model";
import { FailureKind, FileRefKind, QuestionResolution, type AttachmentRef, type Checkpoint, type Failure, type MessageQuote, type ProviderInstance, type Session, type ToolCall, type ToolResult } from "@hermesh/proto/session";
import {
  agoText, codingAgentTitle, dateOf, failureAdvice, failureHeadline, failureTitle, interruptAttribution, isArchivable,
  isInterruption, settledQuestionRows, stepSummary, switchEndpointLabel, toolObject, toolSummary, toolVerb,
  turnTimeLine, workspaceDetails, workspaceSwitchFailureCopy, workspaceTitle, type FailedWorkspaceSwitch, type MigrationRow, type ModelSwitchRow, type Step, type TranscriptActorKind, type WorkspaceRow,
} from "@hermesh/core";
import { deliverableLabel, sameImagePath, scanReplyDeliverables, type ReplyDeliverable } from "@hermesh/her-client";
import { AgentLogo, Mark, agentName } from "@hermesh/ui";
import { sessions as sessionApi } from "../api";
import { AgentSenderAvatar, PopMenu, type MenuEntry } from "../components";
import { Tile } from "../her/Composer";
import { FileIcon, Icon } from "../icons";
import { HEAVY_ROWS, releaseAfterLeaving } from "../memory";
import { archive, machineName } from "../Sidebar";
import { useNow, useStore, useStoreRef } from "../store";
import { resolveUserSender, type ResolvedUserSender } from "./senderModel";
import { attachmentSnapshot, isImageAttachment, loadAttachmentBlob, opensInApp, subscribeAttachments } from "./attachments";
import { openBackground } from "./Background";
import { openAttachmentLightbox } from "./files/ImageLightbox";
import { openAttachment, useActivePanelPath } from "./files/panel";
import { Code } from "./Code";
import { Markdown } from "./Markdown";
import { TerminalOutput } from "./TerminalOutput";
import { FilesHomeContext, FilesRunContext, sizeText, useFileInfo } from "./files/files";
import { attachmentMenu, fileMenu, openSessionFile } from "./files/open";
import { partialInput, partialOutput, useToolInput, useToolOutput } from "./output";
import { BubbleText } from "./BubbleText";
import { useRowKept, useRowState } from "./useRowState";
import { useVirtualRows, type VirtualRow, type VirtualRows } from "./useVirtualRows";
import type { Quote } from "../quoting";

/** What a click on a sent quote does: the quoted message brought into view (docs/message-select-reply.md §4). */
export const QuoteShow = createContext<((q: Quote) => void) | null>(null);

/**
 * Who reads a session several people write in (docs/collaboration-collaborator.md §3.4): this owner's id, and, on a
 * session shared with them, its owner's name. The owner's own messages carry no name for the owner.
 */
export const People = createContext<{ me: string; owner?: string; person?: (id: string, label: string) => SharePerson }>({ me: "" });

/** Unified header above a non-self prompt bubble (Scheme A): another person or an agent (Her / external grant). */
function SenderHeader({ sender }: { sender: Exclude<ResolvedUserSender, { kind: "self" }> }) {
  const { t } = useTranslation(["session", "common", "thread", "sheets"]);
  const people = useContext(People);
  if (sender.kind === "human") {
    const person = people.person?.(sender.id, sender.name);
    return (
      <span className="u-name" data-testid="message-by">
        {person && <PersonAvatar person={person} size="xs" />}
        <span className="u-label">{sender.name}</span>
      </span>
    );
  }
  const disconnectedLabel = t("common:sidebar.disconnectedGrant");
  return (
    <span
      className="u-name"
      aria-label={t("session:chat.sentBy", { name: sender.name })}
      title={t("session:chat.sentBy", { name: sender.name })}
      data-testid="prompt-sender"
    >
      <AgentSenderAvatar client={sender.client} isHer={sender.isHer} />
      <span className="u-label">{sender.name}</span>
      <span className="u-tag agent">{t("thread:launch.roleAgent")}</span>
      {sender.disconnected && sender.name !== disconnectedLabel && (
        <span className="u-tag disc">{t("sheets:erase.disconnected")}</span>
      )}
    </span>
  );
}

/**
 * A conversation's frame, as a session's page and a sub-agent's record (her/Progress.tsx) have it: its rows, newest
 * at the bottom, only those near what is in sight drawn (useVirtualRows, docs/desktop-performance.md §7), between
 * `head` and `foot`; `unread` in their place while there is nothing to show. It opens at its end and stays there as
 * it grows (or `follow` changes) unless the person scrolled up; scrolled well up, a button takes them back down.
 * `control`, while a turn is live, sits over its bottom edge.
 */
export function ChatFrame<R extends VirtualRow>({ rows, initial, label, row, head, foot, unread, control, follow, spoken = 0, onUnderTop, onReachTop, overlay }: {
  rows: R[];
  initial: Record<string, number>;
  label: string;
  row: (r: R) => ReactNode;
  head?: ReactNode;
  foot?: ReactNode;
  unread?: ReactNode;
  control?: (onHeight: (h: number) => void) => ReactNode;
  follow?: unknown;
  spoken?: number;
  onUnderTop?: (under: boolean) => void;
  onReachTop?: () => void;
  /**
   * Over the conversation, given its scroller, how a row is brought into view, how tall the control over its bottom
   * edge is (0 with none), and how a wheel turned over the overlay scrolls the conversation as if turned over it:
   * quoting's pill and marks, the turn rail.
   */
  overlay?: (scroller: HTMLElement | null, reveal: VirtualRows["scrollToKey"], dock: number, wheel: (dy: number) => void) => ReactNode;
}) {
  const { t } = useTranslation("session");
  const live = control !== undefined;
  const scroll = useRef<HTMLDivElement>(null);
  // The scroller and the list as elements too, for the window (useVirtualRows): set once, by refs that do not change.
  const [scroller, setScroller] = useState<HTMLDivElement | null>(null);
  const [list, setList] = useState<HTMLDivElement | null>(null);
  const scrollRef = useCallback((el: HTMLDivElement | null) => {
    scroll.current = el;
    setScroller(el);
  }, []);
  const [ctlHeight, setCtlHeight] = useState(0);
  const virtual = useVirtualRows({ scroller, list, rows, initial });

  // Follow the conversation: open at its end, and stay there as it grows unless the person scrolled up;
  // scrolled well up, a button takes them back down.
  const atEnd = useRef(true);
  const goingToEnd = useRef(false);
  const lastTop = useRef(0);
  const empty = unread !== undefined;
  const underTop = useRef<boolean | null>(null);
  const onUnderTopRef = useRef(onUnderTop);
  onUnderTopRef.current = onUnderTop;
  const onReachTopRef = useRef(onReachTop);
  onReachTopRef.current = onReachTop;
  const checkNearTop = () => {
    const cb = onReachTopRef.current;
    const el = scroll.current;
    if (!cb || !el || empty || el.clientHeight <= 0) return;
    const shortViewport = atEnd.current && el.scrollHeight <= el.clientHeight + 48;
    const nearTop = !atEnd.current && el.scrollTop < Math.max(400, el.clientHeight * 1.5);
    if (shortViewport || nearTop) cb();
  };
  const syncUnderTop = () => {
    const cb = onUnderTopRef.current;
    if (!cb) return;
    const el = scroll.current;
    // .spage .dbody has 65px top padding over a 44px bar: until scrollTop > 16, only flat --win lies behind the bar.
    const next = !empty && !!el && el.scrollTop > 16;
    if (underTop.current !== next) {
      underTop.current = next;
      cb(next);
    }
  };
  // When the person last acted on the conversation itself. A held pointer (the scrollbar) counts until it lets go.
  const touched = useRef(-Infinity);
  const touch = () => {
    goingToEnd.current = false;
    touched.current = performance.now();
  };
  const hold = () => {
    goingToEnd.current = false;
    touched.current = Infinity;
    window.addEventListener("pointerup", touch, { once: true });
    window.addEventListener("pointercancel", touch, { once: true });
  };
  const [away, setAway] = useState(false);
  useLayoutEffect(() => {
    const el = scroll.current;
    if (el) {
      if (atEnd.current && !goingToEnd.current) {
        el.scrollTop = el.scrollHeight;
      } else if (anchor.current) {
        const anchored = el.querySelector<HTMLElement>(`[data-step-key="${CSS.escape(anchor.current.key)}"]`);
        if (anchored) {
          el.scrollTop += anchored.getBoundingClientRect().top - el.getBoundingClientRect().top - anchor.current.top;
        }
      }
      lastTop.current = el.scrollTop;
    }
    syncUnderTop();
    checkNearTop();
  }, [rows, ctlHeight, follow, empty]);
  // Fonts, formulas, diagrams and tables can resize without a new event. Reading above the end, the row at the top
  // of the view stays where it is; at the end, the end stays in view.
  const anchor = useRef<{ key: string; top: number } | null>(null);
  useLayoutEffect(() => {
    if (!spoken) return;
    const el = scroll.current;
    atEnd.current = true;
    goingToEnd.current = false;
    touched.current = -Infinity;
    anchor.current = null;
    setAway(false);
    if (el) {
      el.scrollTop = el.scrollHeight;
      lastTop.current = el.scrollTop;
    }
    syncUnderTop();
  }, [spoken]);
  const rememberAnchor = () => {
    const el = scroll.current;
    if (!el) return;
    // At the end there is nothing to hold, and finding the row measures every one above it, at each scroll that follows.
    if (atEnd.current) {
      anchor.current = null;
      return;
    }
    const top = el.getBoundingClientRect().top;
    const row = [...el.querySelectorAll<HTMLElement>("[data-step-key]")].find((node) => node.getBoundingClientRect().bottom > top);
    anchor.current = row ? { key: row.dataset.stepKey!, top: row.getBoundingClientRect().top - top } : null;
  };
  useEffect(() => {
    const el = scroll.current;
    const body = el?.firstElementChild;
    if (!el || !body) return;
    let frame = 0;
    const observer = new ResizeObserver(() => {
      // Following the end needs no frame of its own: this runs before the frame it resized is painted.
      if (atEnd.current) {
        if (!goingToEnd.current) {
          el.scrollTop = el.scrollHeight;
          lastTop.current = el.scrollTop;
        }
        syncUnderTop();
        return;
      }
      cancelAnimationFrame(frame);
      frame = requestAnimationFrame(() => {
        if (anchor.current) {
          const row = el.querySelector<HTMLElement>(`[data-step-key="${CSS.escape(anchor.current.key)}"]`);
          if (row) el.scrollTop += row.getBoundingClientRect().top - el.getBoundingClientRect().top - anchor.current.top;
        }
        lastTop.current = el.scrollTop;
        syncUnderTop();
        rememberAnchor();
      });
    });
    observer.observe(body);
    return () => {
      observer.disconnect();
      cancelAnimationFrame(frame);
    };
  }, [empty]);
  const onScroll = () => {
    const el = scroll.current;
    if (!el) return;
    const below = el.scrollHeight - el.scrollTop - el.clientHeight;
    // Only the person going up leaves the end. Rows settle their heights after the scroll that followed them,
    // which moves the position with no one touching anything: that goes back to the end.
    if (below < 80) {
      atEnd.current = true;
      goingToEnd.current = false;
    } else if (el.scrollTop < lastTop.current && performance.now() - touched.current < 1000) {
      atEnd.current = false;
      goingToEnd.current = false;
    } else if (atEnd.current && !goingToEnd.current) {
      el.scrollTop = el.scrollHeight;
    }
    lastTop.current = el.scrollTop;
    syncUnderTop();
    setAway(!atEnd.current && below > 240);
    rememberAnchor();
    checkNearTop();
  };
  const toEnd = () => {
    const el = scroll.current;
    if (!el) return;
    atEnd.current = true;
    touched.current = -Infinity;
    anchor.current = null;
    setAway(false);
    const far = el.scrollHeight - el.scrollTop - el.clientHeight > 3 * el.clientHeight;
    const smooth = !far && !matchMedia("(prefers-reduced-motion: reduce)").matches;
    goingToEnd.current = smooth;
    if (smooth) {
      el.addEventListener("scrollend", () => {
        goingToEnd.current = false;
        if (atEnd.current) {
          el.scrollTop = el.scrollHeight;
          lastTop.current = el.scrollTop;
        }
      }, { once: true });
    }
    el.scrollTo({ top: el.scrollHeight, behavior: smooth ? "smooth" : "auto" });
  };

  // A row brought into view on the person's word (a quote, a turn on the rail) leaves the end: following it would
  // pull the view straight back down as the rows around the row are drawn. Landing at the end follows it again.
  const reveal: VirtualRows["scrollToKey"] = (key, o) => {
    atEnd.current = false;
    goingToEnd.current = false;
    touched.current = performance.now();
    return virtual.scrollToKey(key, o);
  };
  const wheel = (dy: number) => {
    touch();
    scroll.current?.scrollBy({ top: dy });
  };

  // Leaving a conversation read far back: what it held goes back once the next page settles (memory.ts).
  const held = useRef(0);
  held.current = rows.length;
  useEffect(() => () => void (held.current >= HEAVY_ROWS && releaseAfterLeaving()), []);

  return (
    <>
      <div className="cscroll markdown-chat" ref={scrollRef} onScroll={onScroll} onWheel={touch} onTouchMove={touch} onKeyDown={touch} onPointerDown={hold}>
        {empty ? unread : <div className="dbody" style={live ? { paddingBottom: ctlHeight + 40 } : undefined}>
          {head}
          <div className="tr" role="log" aria-label={label} ref={setList} data-rows={rows.length}>
            {/* One flat list of keyed rows and spaces: a row keeps its element (and what is selected in it) however the parts change. */}
            {virtual.parts.flatMap((part) =>
              "space" in part
                ? [<div key={`space:${part.at}`} className="vspace" style={{ height: part.space }} aria-hidden="true" />]
                : rows.slice(part.from, part.to).map((r) => (
                    <div key={r.key} className="vrow" data-step-key={r.key} ref={virtual.measure(r.key)}>
                      {row(r)}
                    </div>
                  )),
            )}
          </div>
          {foot}
        </div>}
      </div>
      <button
        className={`tobottom ${away ? "on" : ""}`}
        style={{ "--dock": `${live ? ctlHeight : 0}px` } as CSSProperties}
        aria-label={t("chat.toBottom")}
        title={t("chat.toBottom")}
        tabIndex={away ? 0 : -1}
        aria-hidden={!away}
        onClick={toEnd}
      >
        <Icon name="arrowDown" />
      </button>
      {control?.(setCtlHeight)}
      {overlay?.(scroller, reveal, live ? ctlHeight : 0, wheel)}
    </>
  );
}

/** Under a conversation whose last turn went well: a quiet line that says so. */
export function DoneLine({ text }: { text: string }) {
  return (
    <div className="livebar" style={{ justifyContent: "center", paddingTop: 18 }}>
      <Icon name="check" className="sm" />
      <span>{text}</span>
    </div>
  );
}

/** How long a conversation may take to come before the page says it can't be read. */
const unreadWait = 15_000;

type Unreadable = { kind: "notConnected" } | { kind: "offline"; machine: Machine } | { kind: "noAnswer" };

/**
 * Why a conversation can't be read now: it is kept on the machine the
 * session runs on, and this Mac isn't connected, or that machine is
 * offline, or (a while after the page opened, still behind) it doesn't
 * answer. The stream keeps trying meanwhile.
 */
function useUnreadable(s: Session, behind: boolean): Unreadable | undefined {
  const st = useStore();
  const now = useNow(1000);
  const [since] = useState(() => Date.now());
  const m = st.machines.find((x) => x.machineId === s.machineId);
  if (m?.local) return undefined;
  if (st.status?.relayConnected === false) return { kind: "notConnected" };
  if (m && !m.online) return { kind: "offline", machine: m };
  return behind && now.getTime() - since >= unreadWait ? { kind: "noAnswer" } : undefined;
}

/** In place of a conversation not read yet: why, or the wait. */
export function Unread({ s }: { s: Session }) {
  const { t } = useTranslation("session");
  const st = useStore();
  const why = useUnreadable(s, true);
  const now = useNow(30_000);
  const name = machineName(st, s.machineId);
  if (!why) return <div className="empty"><Mark size={40} variant="pulse" /></div>;
  let title: string, detail: string;
  if (why.kind === "notConnected") {
    title = t("chat.unread.notConnected");
    detail = t("chat.unread.notConnectedDetail", { name });
  } else if (why.kind === "offline") {
    const seen = dateOf(why.machine.lastSeen);
    title = t("chat.unread.offline", { name });
    detail = seen ? t("chat.unread.offlineSeen", { ago: agoText(seen, now) }) : t("chat.unread.offlineDetail");
  } else {
    title = t("chat.unread.noAnswer", { name });
    detail = t("chat.unread.noAnswerDetail");
  }
  return (
    <div className="empty" role="status">
      <Mark size={40} variant="wait" />
      <b>{title}</b>
      <span>{detail}</span>
    </div>
  );
}

/** Under a conversation kept from before that can't be brought up to date now: a quiet line that says why it may be old. */
export function Stale({ s, behind }: { s: Session; behind: boolean }) {
  const { t } = useTranslation("session");
  const st = useStore();
  const why = useUnreadable(s, behind);
  if (!why) return null;
  return (
    <div className="livebar stale" role="status" style={{ justifyContent: "center", paddingTop: 18 }}>
      <Icon name="wifi" className="sm" />
      <span>{t(`chat.stale.${why.kind}`, { name: machineName(st, s.machineId) })}</span>
    </div>
  );
}

/** When the turn before the one starting at items[i] started (for its time line). */
function previousTurn(items: Step[], i: number): Date | undefined {
  if (items[i].kind !== "turn") return undefined;
  for (let j = i - 1; j >= 0; j--) {
    const it = items[j];
    if (it.kind === "turn") return it.at;
  }
  return undefined;
}

/** A row of the list: its item, whether it ends a turn's reply, whether it is the reply being written, and the turn before it. */
export type ChatRow = VirtualRow & { it: Step; end: boolean; copyText?: string; live: boolean; previous: Date | undefined };

/** Each kind's height until rows of it are measured: only how long the scrollbar is depends on it. */
export const rowHeights: Record<string, number> = { turn: 30, user: 64, agent: 220, tools: 32, question: 80, turnEnd: 36, message: 100, error: 36, workspace: 32, notice: 32, modelSwitch: 30, migration: 40 };

/**
 * The rows the conversation draws, in order: the items but those that draw nothing (a time line within half an hour of
 * the turn before, a question still pending, a turn that went well, the session's current failure, told at the end).
 */
export function rowsOf(items: Step[], ends: Set<bigint> | ReadonlyMap<bigint, string>, current: Failure | undefined): ChatRow[] {
  const out: ChatRow[] = [];
  items.forEach((it, i) => {
    const previous = previousTurn(items, i);
    if (!draws(it, previous, current)) return;
    const end = ends.has(it.seq);
    const copyText = end && "get" in ends ? ends.get(it.seq) : undefined;
    out.push({ key: String(it.seq), kind: it.kind, it, end, ...(copyText !== undefined && { copyText }), live: false, previous });
  });
  return out;
}

/** Whether an item draws anything (RowView returns null for those that don't). */
function draws(it: Step, previous: Date | undefined, current: Failure | undefined): boolean {
  switch (it.kind) {
    case "turn":
      return !!it.wakeReason || (!!it.at && turnTimeLine(it.at, previous, new Date()) !== null);
    case "question":
      return !!it.resolution;
    case "turnEnd":
      return it.end.isError && (isInterruption(it.end.failure) || !sameFailure(current, it.end.failure));
    case "error":
      return isInterruption(it.error.failure) || !sameFailure(current, it.error.failure);
    default:
      return true;
  }
}

/** starter: who started the session (a client id, or "owner"), for a prompt whose turn doesn't say who asked. */
type RowProps = {
  it: Step;
  rowKey: string;
  end: boolean;
  copyText?: string;
  live: boolean;
  sessionId: string;
  machineId?: string;
  providers?: ProviderInstance[];
  clients: Client[];
  starter: string;
  previous: Date | undefined;
  checkpoint?: Checkpoint;
  onOpenWakeTask?: (reason: string) => void;
  onRewindTurn?: (turn: number, text: string, attachments: AttachmentRef[]) => void;
  onForkTurn?: (turn: number, text: string, attachments: AttachmentRef[]) => void;
};

/**
 * A row renders again only when what it shows changed: the conversation's
 * items are made anew from the events each time, but an event never changes
 * (the reply being written only grows).
 */
export const Row = memo(
  RowView,
  (a, b) =>
    sameStep(a.it, b.it) && a.rowKey === b.rowKey && a.end === b.end && a.copyText === b.copyText && a.live === b.live && a.sessionId === b.sessionId &&
    a.machineId === b.machineId && a.providers === b.providers && a.clients === b.clients && a.starter === b.starter &&
    a.previous?.getTime() === b.previous?.getTime() && a.checkpoint === b.checkpoint && a.onOpenWakeTask === b.onOpenWakeTask &&
    a.onRewindTurn === b.onRewindTurn && a.onForkTurn === b.onForkTurn,
);

function sameStep(a: Step, b: Step): boolean {
  if (a.kind !== b.kind || a.seq !== b.seq) return false;
  switch (a.kind) {
    case "turn":
      return a.at?.getTime() === (b as typeof a).at?.getTime() && a.wakeReason === (b as typeof a).wakeReason;
    case "user": {
      const u = b as typeof a;
      const aa = a.attachments ?? [];
      const ba = u.attachments ?? [];
      return a.text === u.text && a.asker === u.asker && a.turn === u.turn && a.person === u.person && a.actorKind === u.actorKind && a.actorLabel === u.actorLabel && aa.length === ba.length && aa.every((x, i) => x.blobSha256 === ba[i]?.blobSha256) && (a.quotes?.length ?? 0) === (u.quotes?.length ?? 0);
    }
    case "agent":
      return a.text === (b as typeof a).text;
    case "tools": {
      const c = (b as typeof a).calls;
      return a.calls.length === c.length && a.calls.every((x, i) => x.call === c[i].call && x.result === c[i].result && x.running === c[i].running);
    }
    case "question":
      return a.resolution === (b as typeof a).resolution;
    case "turnEnd": {
      const e = b as typeof a;
      return a.actorKind === e.actorKind && a.actorId === e.actorId && a.actorLabel === e.actorLabel && a.end.failure?.message === e.end.failure?.message;
    }
    case "workspace":
      return a.state === (b as typeof a).state && a.step === (b as typeof a).step && a.failure === (b as typeof a).failure;
    case "modelSwitch": {
      const s = b as typeof a;
      return a.from.instanceId === s.from.instanceId && a.from.model === s.from.model && a.to.instanceId === s.to.instanceId && a.to.model === s.to.model;
    }
    case "migration": {
      const m = b as typeof a;
      return a.info === m.info || (a.info.ignoredFilesSynced === m.info.ignoredFilesSynced && a.info.skippedIgnoredFiles.length === m.info.skippedIgnoredFiles.length);
    }
    default:
      return true;
  }
}

function RowView({ it, rowKey, end, copyText, live, sessionId, machineId, providers, clients, starter, previous, checkpoint, onOpenWakeTask, onRewindTurn, onForkTurn }: RowProps) {
  const { t } = useTranslation("session");
  const people = useContext(People);
  switch (it.kind) {
    case "turn":
      return (
        <>
          <TimeLine at={it.at} previous={previous} />
          {it.wakeReason && <WakeLine reason={it.wakeReason} onOpen={onOpenWakeTask} />}
        </>
      );
    case "user": {
      // Scheme A: all prompts align on the right. The current viewer speaks in the primary blue bubble with no header;
      // other humans and agents (Her, external grants) speak in a quiet neutral bubble with a unified header above it.
      const sender = resolveUserSender(it, starter, clients, people, t("sidebar.disconnectedGrant", { ns: "common" }));
      const turn = it.turn && it.turn > 0 ? it.turn : undefined;
      return (
        <UserBubble
          byline={sender.kind === "self" ? undefined : <SenderHeader sender={sender} />}
          tone={sender.kind}
          fromName={sender.kind === "self" ? undefined : sender.name}
          text={it.text}
          itemId={it.itemId}
          stateId={rowKey}
          quotes={it.quotes}
          attachments={it.attachments}
          sessionId={sessionId}
          machineId={machineId}
          at={it.at}
          onRewind={turn && onRewindTurn ? () => onRewindTurn(turn, it.text, it.attachments ?? []) : undefined}
          onFork={turn && onForkTurn ? () => onForkTurn(turn, it.text, it.attachments ?? []) : undefined}
        />
      );
    }
    case "agent":
      // A turn's reply is one, however many times it writes: when it is over, its last words say when and Copy.
      return <AgentText text={it.text} copyText={copyText} end={end} at={it.at} live={live} runId={it.runId} itemId={it.itemId} sessionId={sessionId} checkpoint={checkpoint} />;
    case "tools":
      return it.calls.length === 1 ? (
        <ToolRow id={String(it.calls[0].seq)} call={it.calls[0].call} result={it.calls[0].result} resultSeq={it.calls[0].resultSeq} running={it.calls[0].running} sessionId={sessionId} />
      ) : (
        <ToolGroup id={rowKey} calls={it.calls} sessionId={sessionId} />
      );
    case "question": {
      // The pending question is in the control area; a settled one stays in the conversation.
      if (!it.resolution) return null;
      const resolveName = (by: string) => {
        const l = clients.find((c) => c.clientId === by)?.label;
        return l ? agentName(l) : by;
      };
      const rows = settledQuestionRows(it.question, it.resolution, resolveName);
      const byOther = it.resolution.by !== "" && it.resolution.by !== "owner" && it.resolution.resolution === QuestionResolution.ANSWERED
        ? resolveName(it.resolution.by)
        : null;
      return (
        <div className="tq" data-testid="settled-question">
          {byOther && <div className="tq-by">{t("chat.answeredBy", { name: byOther })}</div>}
          {rows.map((row, idx) => (
            <div key={idx} className="tq-item">
              {row.prompt !== "" && <div className="tq-q sel-text">{row.prompt}</div>}
              {row.status === "answered" && row.choices.length > 0 ? (
                <div className="tq-ans">
                  {row.choices.map((c, ci) => (
                    <div key={ci} className="tq-choice">
                      <span className="tq-ck ok" aria-hidden="true">
                        <Icon name="check" />
                      </span>
                      <span className="tq-atxt sel-text">
                        <span className="tq-val">{c.text}</span>
                        {c.recommended && (
                          <>
                            {" "}
                            <span className="tq-rec">{t("question.recommended")}</span>
                          </>
                        )}
                      </span>
                    </div>
                  ))}
                </div>
              ) : row.statusText !== "" ? (
                <div className="tq-ans muted">
                  <div className="tq-choice">
                    <span className="tq-ck skip" aria-hidden="true">—</span>
                    <span className="tq-atxt sel-text">{row.statusText}</span>
                  </div>
                </div>
              ) : null}
            </div>
          ))}
        </div>
      );
    }
    case "turnEnd": {
      const end = it.end;
      if (end.isError && isInterruption(end.failure)) {
        return <InterruptNote failure={end.failure} actorKind={it.actorKind} actorId={it.actorId} actorLabel={it.actorLabel} clients={clients} />;
      }
      // The session's current failure is told once, at the end (rowsOf leaves it out); an earlier one (a later turn went on) in one quiet line.
      if (end.isError) return <FailLine id={rowKey} title={t("chat.turnFailed", { turn: end.turn, title: failureTitle(end.failure?.kind ?? 0, end.failure) })} message={end.failure?.message ?? ""} />;
      // A turn that went well needs no line: the next message shows it went on.
      return null;
    }
    case "message":
      // A message between the session and another of the owner's agents: who, and what became of it.
      return (
        <div className={it.direction === "in" ? "msg in" : "msg out"}>
          <div className="msg-head">
            <Icon name="mail" className="sm" />
            <b>{t(it.direction === "in" ? "chat.messageFrom" : "chat.messageTo", { name: it.name || it.address })}</b>
            {it.delivered === "queued" && <span className="msg-note">{t("chat.messageQueued")}</span>}
          </div>
          <div className="msg-body sel-text"><Markdown text={it.text} /></div>
        </div>
      );
    case "workspace":
      return <WorkspaceLine id={rowKey} row={it} />;
    case "notice":
      return <div className="tnote">{t(it.code === "context_compacted" ? "chat.contextCompacted" : "chat.forkedCopy")}</div>;
    case "modelSwitch":
      return <ModelSwitchLine row={it} machineId={machineId} providers={providers} />;
    case "migration":
      return <MigrationDivider row={it} sessionId={sessionId} />;
    case "error": {
      const e = it.error;
      // Stopped before its turn began (queued or starting): an interruption, not a failure.
      if (isInterruption(e.failure)) return <InterruptNote failure={e.failure} clients={clients} />;
      return <FailLine id={rowKey} title={e.failure ? t("chat.failedWith", { title: failureTitle(e.failure.kind, e.failure) }) : t("chat.failed")} message={e.message} />;
    }
  }
}

function MigrationDivider({ row, sessionId }: { row: MigrationRow; sessionId: string }) {
  const { t } = useTranslation("session");
  const st = useStore();
  const [syncing, setSyncing] = useState(false);
  const [syncedLocal, setSyncedLocal] = useState(false);
  const info = row.info;
  const from = info.fromMachineName || info.fromMachineId;
  const to = info.toMachineName || info.toMachineId;
  const switchedAgent = Boolean(info.fromAgent && info.toAgent && info.fromAgent !== info.toAgent);
  const synced = info.ignoredFilesSynced || syncedLocal;
  const pendingIgnored = synced ? [] : info.skippedIgnoredFiles;
  const ignoredLabel = pendingIgnored.length <= 2 ? pendingIgnored.join("、") : `${pendingIgnored.slice(0, 2).join("、")}…`;

  const syncIgnored = async () => {
    if (syncing || pendingIgnored.length === 0) return;
    setSyncing(true);
    try {
      await sessionApi.syncMigrationIgnoredFiles({
        sessionId,
        fromMachineId: info.fromMachineId,
        fromSessionId: info.fromSessionId,
        paths: pendingIgnored,
      });
      setSyncedLocal(true);
    } catch (e) {
      st.show(e instanceof Error ? e.message : String(e), undefined, true);
    } finally {
      setSyncing(false);
    }
  };

  return (
    <div className="mig-divider" role="status" data-testid="migration-divider">
      <span className="mig-div-line" aria-hidden="true" />
      <span className="mig-div-body">
        <span className="mig-div-ok" aria-hidden="true">✓</span>
        <span>{t("migration.dividerMoved", { from, to })}</span>
        {switchedAgent && <span> · {t("migration.dividerAgent", { agent: agentName(info.toAgent) })}</span>}
        {pendingIgnored.length > 0 && (
          <>
            <span className="mig-div-muted"> · {t("migration.dividerIgnored", { files: ignoredLabel })}</span>
            <button type="button" className="link mig-div-sync" disabled={syncing} onClick={() => void syncIgnored()}>
              {syncing ? t("migration.dividerSyncing") : t("migration.dividerSyncAction")}
            </button>
          </>
        )}
        {synced && info.skippedIgnoredFiles.length === 0 && syncedLocal && (
          <span className="mig-div-muted"> · {t("migration.dividerSynced")}</span>
        )}
      </span>
      <span className="mig-div-line" aria-hidden="true" />
    </div>
  );
}

function UserAttachments({ attachments, sessionId, machineId, pdf }: { pdf: PdfQuote[]; attachments: AttachmentRef[]; sessionId?: string; machineId?: string }) {
  const stRef = useStoreRef();
  const urls = useSyncExternalStore(subscribeAttachments, attachmentSnapshot);
  useEffect(() => {
    for (const a of attachments) {
      if (isImageAttachment(a) && urls[a.blobSha256] === undefined) {
        void loadAttachmentBlob(a, (sha256) =>
          sessionApi.downloadBlob({ sessionId: sessionId ?? "", machineId: machineId ?? "", blobSha256: sha256 }),
        );
      }
    }
  }, [attachments.map((a) => a.blobSha256).join("\0"), sessionId, machineId]);
  const allPictures = attachments.filter(isImageAttachment);
  const region = (a: AttachmentRef) => pdf.some(q => q.image && allPictures[q.image - 1] === a);
  const pictures = allPictures.filter(a => !region(a));
  const files = attachments.filter(a => !region(a));
  // A picture, the Lightbox (one that could not be read too: it says why there, and tries again); a page, Markdown,
  // code or text, a tab of the side panel; the rest, Quick Look.
  const fileOf = (a: AttachmentRef) => ({ session: sessionId ?? "", run: "", path: a.name, blob: { machine: machineId ?? "", sha: a.blobSha256 } });
  const open = (a: AttachmentRef) => {
    if (isImageAttachment(a)) return openAttachmentLightbox(sessionId ?? "", machineId ?? "", pictures, pictures.indexOf(a));
    const file = fileOf(a);
    if (opensInApp(a.name) && sessionId) return openAttachment(file, a.sizeBytes);
    void window.hermesh?.quickLookSessionFile(file, a.name);
  };
  return (
    <>
    <PdfCards parts={pdf.map(quote => {
      const picture = quote.image && allPictures[quote.image - 1];
      return { quote, url: picture ? urls[picture.blobSha256] ?? undefined : undefined };
    })} />
    {files.length > 0 && <div className="um-att" data-testid="user-attachments">
      {files.map((a) => {
        const img = isImageAttachment(a);
        const url = img ? urls[a.blobSha256] : null;
        if (img && url === undefined) {
          return (
            <div key={a.blobSha256} className="tile img" title={a.name}>
              <div className="tile-open" />
            </div>
          );
        }
        return (
          <Tile
            key={a.blobSha256}
            name={a.name}
            src={url ?? undefined}
            meta={!url && a.sizeBytes > 0n ? sizeText(a.sizeBytes) : undefined}
            views
            onOpen={() => open(a)}
            onContextMenu={(e) => {
              e.preventDefault();
              e.stopPropagation();
              void attachmentMenu(stRef.current, fileOf(a), () => open(a), !isImageAttachment(a) && opensInApp(a.name) && Boolean(sessionId));
            }}
          />
        );
      })}
    </div>}
    </>
  );
}

/**
 * What was sent to the agent, on the right. The current viewer speaks in the primary blue bubble with nothing above it;
 * other humans and agents (`tone !== "self"`) speak in a quiet neutral bubble with a unified header (`byline`) above it.
 */
export function UserBubble({ byline, tone = "self", fromName, text, itemId, stateId, quotes, at, attachments, sessionId, machineId, waiting = false, note, onRewind, onFork }: {
  /** Above it: who wrote it (another human or an agent). */
  byline?: ReactNode;
  tone?: "self" | "human" | "agent";
  /** Shown in the hover footer when sent by someone other than the current viewer. */
  fromName?: string;
  text: string;
  /** Its turn item: what words selected in it are quoted by (docs/message-select-reply.md). */
  itemId?: string;
  /** Stable key for remembering whether a long bubble was expanded across virtualized unmounts. */
  stateId?: string;
  /** What it quotes or marks, sent from the iPhone (docs/message-select-reply.md): each at the bubble's top. */
  quotes?: MessageQuote[];
  at?: Date;
  attachments?: AttachmentRef[];
  sessionId?: string;
  machineId?: string;
  waiting?: boolean;
  note?: ReactNode;
  onRewind?: () => void;
  onFork?: () => void;
}) {
  const { t } = useTranslation("session");
  const show = useContext(QuoteShow);
  const bring = useContext(BringBack);
  const pdf = splitPdf(text);
  text = pdf.text;
  const hasAtt = (!!attachments && attachments.length > 0) || pdf.quotes.length > 0;
  const hasText = text !== "" || !hasAtt || !!quotes?.length;
  const toneClass = tone === "self" ? "" : tone === "agent" ? "from from-agent" : "from";
  return (
    <div className={`um ${toneClass} ${waiting ? "waiting" : ""}`} data-reply-key={itemId && text ? itemId : undefined} data-reply-own="">
      {byline}
      {hasAtt && <UserAttachments pdf={pdf.quotes} attachments={attachments ?? []} sessionId={sessionId} machineId={machineId} />}
      {hasText && (
        <div className="bub sel-text">
          {quotes?.map((q, i) => (
            <button key={i} className="mq" data-testid="message-quote" onClick={() => show?.({ ref: q.itemId, own: q.own, text: q.text, partial: q.partial, side: q.side })}>
              <b>{t(bring ? "side.quoting" : q.side ? "side.title" : q.own ? "chat.quoteOwn" : "chat.quoteAgent")}</b>
              <span className="mq-w">“{q.text}”</span>
              {q.note && <span className="mq-n">{q.note}</span>}
            </button>
          ))}
          {text !== "" && <BubbleText text={text} stateId={stateId ?? itemId} />}
        </div>
      )}
      {note}
      {!note && <Copy text={text} at={at} from={fromName} onRewind={onRewind} onFork={onFork} onBring={bring && itemId && text ? () => bring({ itemId, own: true, text }) : undefined} />}
    </div>
  );
}

/**
 * Under the owner's message while it is not in the conversation, in Her's words for hers: on its way (said once that
 * takes 400 ms), waiting for its machine to come back (Discard), or not sent and why (Try Again, Edit).
 */
export function PromptNote({ kind, machine = "", why = "", onRetry, onEdit, onDiscard }: {
  kind: "sending" | "waiting" | "refused";
  machine?: string;
  why?: string;
  onRetry?: () => void;
  onEdit?: () => void;
  onDiscard?: () => void;
}) {
  const { t } = useTranslation("her");
  const shown = useDelayed(kind === "sending");
  if (kind === "sending") return <div className="um-wait" role="status" data-testid="prompt-note">{shown && <span>{t("waiting.sending")}</span>}</div>;
  if (kind === "waiting") {
    return (
      <div className="um-wait" role="status" data-testid="prompt-note">
        <Icon name="clock" className="sm" />
        <span>{t("waiting.until", { name: machine })}</span>
        <button className="link" data-testid="prompt-discard" onClick={onDiscard}>{t("waiting.discard")}</button>
      </div>
    );
  }
  return (
    <div className="um-wait warn" role="status" data-testid="prompt-note">
      <Icon name="alert" className="sm" />
      <span title={why}>{t("waiting.failed", { error: why })}</span>
      <button className="link" data-testid="prompt-retry" onClick={onRetry}>{t("waiting.retry")}</button>
      <button className="link" data-testid="prompt-edit" onClick={onEdit}>{t("waiting.edit")}</button>
    </div>
  );
}

/** True once `active` has held 400 ms: a wait shorter than that shows nothing. */
function useDelayed(active: boolean): boolean {
  const [shown, setShown] = useState(false);
  useEffect(() => {
    if (!active) {
      setShown(false);
      return;
    }
    const timer = setTimeout(() => setShown(true), 400);
    return () => clearTimeout(timer);
  }, [active]);
  return shown;
}

/**
 * Where the session works, set up by its first turn (core WorkspaceRow): a step's line, the branch as its object;
 * opened, how, the branch, its base and the folder, or why it failed. A step under 400 ms shows by its result.
 */
function WorkspaceLine({ id, row }: { id: string; row: WorkspaceRow }) {
  const [open, setOpen] = useRowState(`workspace:${id}`, false);
  const shown = useDelayed(row.state === "running");
  if (row.state === "running" && !shown) return null;
  const { text, code } = workspaceTitle(row);
  const details = row.state === "running" ? "" : workspaceDetails(row).map((d) => `${d.label}  ${d.value}`).join("\n");
  return (
    <div data-testid="thread-workspace" data-state={row.state}>
      <ToolLine verb={text} object={code} title={code} shell={false} running={row.state === "running"} failed={row.state === "failed"}
                output={details} open={open} onToggle={() => setOpen(!open)} />
    </div>
  );
}

/** The agent's words across the page. end: the last of its reply, which says when on hover, and Copy. live: still being written. */
export function AgentText({
  text,
  copyText,
  end,
  at,
  live = false,
  runId = "",
  itemId,
  checkpoint,
}: {
  text: string;
  copyText?: string;
  end: boolean;
  at?: Date;
  live?: boolean;
  runId?: string;
  itemId?: string;
  sessionId?: string;
  checkpoint?: Checkpoint;
}) {
  const home = useContext(FilesHomeContext);
  const bring = useContext(BringBack);
  const settled = end && !live;
  const changedPaths = useMemo(
    () => (settled && checkpoint ? checkpoint.files.filter((f) => f.status !== "D").map((f) => f.path) : null),
    [settled, checkpoint],
  );
  const deliverables = useMemo(
    () => (settled && home ? scanReplyDeliverables(text, changedPaths) : []),
    [settled, Boolean(home), text, changedPaths],
  );
  return (
    <div className={end ? "am end" : "am"} data-reply-key={itemId && !live ? itemId : undefined}>
      {/* Its links open the session's files as its turn left them (docs/session-files.md §6.2). */}
      <FilesRunContext.Provider value={runId}>
        <div data-quote-words="">
          <Markdown text={text} streaming={live} />
        </div>
        {settled && home && deliverables.length > 0 && (
          <ReplyDeliverables items={deliverables} runId={runId} changedPaths={changedPaths} />
        )}
      </FilesRunContext.Provider>
      {end && !live && <Copy text={copyText ?? text} at={at} onBring={bring && itemId ? () => bring({ itemId, own: false, text }) : undefined} />}
    </div>
  );
}

function ReplyDeliverables({
  items,
  runId,
  changedPaths,
}: {
  items: ReplyDeliverable[];
  runId: string;
  changedPaths: readonly string[] | null;
}) {
  const home = useContext(FilesHomeContext);
  const activePath = useActivePanelPath(home?.session ?? "");
  if (!home) return null;
  return (
    <div className="att-stack" data-testid="reply-deliverables">
      {items.map((item) => (
        <DeliverableRow key={item.path} item={item} runId={runId} activePath={activePath} changedPaths={changedPaths} />
      ))}
    </div>
  );
}

function DeliverableRow({
  item,
  runId,
  activePath,
  changedPaths,
}: {
  item: ReplyDeliverable;
  runId: string;
  activePath: string;
  changedPaths: readonly string[] | null;
}) {
  const stRef = useStoreRef();
  const home = useContext(FilesHomeContext);
  const info = useFileInfo(item.path);
  if (!home || !info || info.kind !== FileRefKind.FILE) return null;
  const effectivePath = info.path || item.path;
  if (
    item.kind === "md" &&
    !effectivePath.startsWith("/") &&
    changedPaths !== null &&
    !changedPaths.some((cp) => sameImagePath(cp, effectivePath))
  ) {
    return null;
  }
  const label = deliverableLabel(effectivePath, info?.title);
  const file = { session: home.session, run: runId, path: effectivePath };
  const isOn = activePath !== "" && sameImagePath(activePath, effectivePath);
  const open = () => openSessionFile(stRef.current, home, file, { pageTitle: info?.title || undefined });
  return (
    <button
      type="button"
      className={`att-row ${isOn ? "on" : ""}`}
      data-testid="reply-deliverable"
      data-path={effectivePath}
      onClick={open}
      onContextMenu={(e) => {
        e.preventDefault();
        e.stopPropagation();
        void fileMenu(stRef.current, home, file, info?.folder ?? "", { open });
      }}
    >
      <span className={`att-well ${item.kind}`} aria-hidden="true">
        <FileIcon name={effectivePath} />
      </span>
      <span className={`att-label ${label.mono ? "mono" : ""}`}>{label.text}</span>
      <Icon name="arrowUpRight" className="att-open" />
    </button>
  );
}

/** A turn stopped on purpose: by you, by one of your agents, or by Hermesh. That it can go on, the box under it shows. */
function InterruptNote({
  failure,
  actorKind,
  actorId,
  actorLabel,
  clients,
}: {
  failure: Failure | undefined;
  actorKind?: TranscriptActorKind;
  actorId?: string;
  actorLabel?: string;
  clients: Client[];
}) {
  const { t } = useTranslation("session");
  const people = useContext(People);
  // In a shared session "owner" is the person who shared it, and a person's id/label names them (docs/collaboration-collaborator.md §3.4).
  const attribution = interruptAttribution({
    failure,
    actorKind,
    actorId,
    actorLabel,
    myOwnerId: people.me,
    sharedOwnerName: people.owner,
    clientName: (id) => {
      const label = clients.find((c) => c.clientId === id)?.label;
      return label ? agentName(label) : undefined;
    },
    personName: (id, label) => people.person?.(id, label).name || undefined,
  });
  if (attribution.kind === "you") return <div className="tnote">{t("chat.interruptedByYou")}</div>;
  if (attribution.kind === "named") return <div className="tnote">{t("chat.interruptedBy", { name: attribution.name })}</div>;
  return <div className="tnote">{t("chat.interrupted")}</div>;
}

/** A minimalist hairline divider between records where the session switched models or providers. */
function ModelSwitchLine({ row, machineId, providers }: { row: ModelSwitchRow; machineId?: string; providers?: ProviderInstance[] }) {
  const { t } = useTranslation("session");
  const stRef = useStoreRef();
  const agents = stRef.current.machines.find((x) => x.machineId === machineId)?.status?.agents;
  const cross = row.from.instanceId !== row.to.instanceId;
  const fromLabel = switchEndpointLabel(row.from, cross, { providers, agents });
  const toLabel = switchEndpointLabel(row.to, cross, { providers, agents });
  const fromRaw = cross ? `${row.from.instanceId}/${row.from.model || "default"}` : (row.from.model || "default");
  const toRaw = cross ? `${row.to.instanceId}/${row.to.model || "default"}` : (row.to.model || "default");
  return (
    <div
      className="msw"
      role="separator"
      aria-label={t("chat.modelSwitched", { from: fromLabel, to: toLabel })}
      data-testid="model-switch-line"
    >
      <div className="msw-core" title={`${fromRaw} → ${toRaw}`}>
        <span className="msw-side">
          {row.from.instanceId !== "" && <AgentLogo agent={row.from.instanceId} size={14} />}
          <span className="msw-from">{fromLabel}</span>
        </span>
        <Icon name="arrowR" className="msw-arrow" />
        <span className="msw-side">
          {cross && row.to.instanceId !== "" && <AgentLogo agent={row.to.instanceId} size={14} />}
          <span className="msw-to">{toLabel}</span>
        </span>
      </div>
    </div>
  );
}

/** A time line before a turn, only for the first one and after a pause. */
export function TimeLine({ at, previous }: { at: Date | undefined; previous: Date | undefined }) {
  const now = useNow(60_000);
  const text = at ? turnTimeLine(at, previous, now) : null;
  return text ? <div className="tdiv">{text}</div> : null;
}

/** A background task that finished and woke this continuation turn; clicking opens its background record. */
function WakeLine({ reason, onOpen }: { reason: string; onOpen?: (reason: string) => void }) {
  const { t } = useTranslation("session");
  const stRef = useStoreRef();
  const label = t("chat.taskFinished", { title: reason });
  return (
    <button
      type="button"
      className="tg-h wake-h"
      data-testid="thread-wake-line"
      title={label}
      onClick={() => (onOpen ? onOpen(reason) : openBackground(stRef.current))}
    >
      <span className="wake-t">{label}</span>
      <Icon name="caret" className="chev" />
    </button>
  );
}

/** Under a message on hover: when it was sent, and Copy. */
/** On hover under a message: who sent it (`from`, when it isn't the owner), when, and Copy. */
function Copy({ text, at, from, onRewind, onFork, onBring }: { text: string; at?: Date; from?: string; onRewind?: () => void; onFork?: () => void; onBring?: () => void }) {
  const { t } = useTranslation("session");
  const [done, setDone] = useState(false);
  const [menu, setMenu] = useState<{ anchor: HTMLElement; keyboard: boolean } | null>(null);
  if (text === "" && !at && !from && !onRewind && !onFork) return null;
  const menuItems: MenuEntry[] = [
    ...(onRewind ? [{ id: "rewind", label: t("chat.rewindHereMenu"), icon: "undo", run: onRewind }] : []),
    ...(onFork ? [{ id: "fork", label: t("chat.forkHereMenu"), icon: "branch", run: onFork }] : []),
  ];
  return (
    <div className={`msg-act ${menu ? "open" : ""}`}>
      {from && <span className="msg-time">{at ? t("chat.sentByAt", { name: from }) : t("chat.sentBy", { name: from })}</span>}
      {at && <SentAt at={at} />}
      {onRewind && (
        <button
          type="button"
          className="tb"
          data-testid="message-rewind-btn"
          aria-label={t("chat.rewindHere")}
          title={t("chat.rewindHere")}
          onClick={onRewind}
        >
          <Icon name="undo" className="sm" />
        </button>
      )}
      {text !== "" && (
        <button
          className="tb"
          aria-label={t("chat.copy")}
          title={t("chat.copy")}
          onClick={() => navigator.clipboard.writeText(text).then(() => (setDone(true), setTimeout(() => setDone(false), 1500)))}
        >
          <Icon name={done ? "check" : "copy"} className="sm" />
        </button>
      )}
      {onBring && (
        <button type="button" className="tb side-bring" data-testid="side-bring" onClick={onBring}>
          <Icon name="reply" className="sm" />
          {t("side.bring")}
        </button>
      )}
      {menuItems.length > 0 && (
        <button
          type="button"
          className={`tb ${menu ? "on" : ""}`}
          data-testid="message-more-btn"
          aria-label={t("chat.messageActions")}
          title={t("chat.messageActions")}
          aria-haspopup="menu"
          aria-expanded={Boolean(menu)}
          onClick={(e) => setMenu(menu ? null : { anchor: e.currentTarget, keyboard: e.detail === 0 })}
        >
          <Icon name="more" className="sm" />
        </button>
      )}
      {menu && (
        <PopMenu
          label={t("chat.messageActions")}
          items={menuItems}
          anchor={menu.anchor}
          keyboard={menu.keyboard}
          align="right"
          onClose={() => setMenu(null)}
        />
      )}
    </div>
  );
}

function SentAt({ at }: { at: Date }) {
  const now = useNow(60_000);
  return <span className="msg-time">{agoText(at, now)}</span>;
}

type Calls = Extract<Step, { kind: "tools" }>["calls"];

const callKey = (c: Calls[number]) => c.call.callId || String(c.seq);

/** Tool calls in a row as one grey line ("Read 3 files, ran 1 command"), opened to show each; folded until the owner opens it. */
function ToolGroup({ id, calls, sessionId }: { id: string; calls: Calls; sessionId: string }) {
  return (
    <ToolFold
      id={id}
      summary={stepSummary(calls)}
      running={calls.some((c) => c.running)}
      items={calls}
      keyOf={callKey}
      row={(c) => <ToolRow id={String(c.seq)} call={c.call} result={c.result} resultSeq={c.resultSeq} running={c.running} sessionId={sessionId} />}
    />
  );
}

/** Steps in a row as one grey line (`summary`), opened to show each (`children`); folded until opened, as it stays while its row is not drawn (useRowState). */
export function ToolFold<T>({ id, summary, running, items, keyOf, row }: {
  id: string;
  summary: string;
  running: boolean;
  items: readonly T[];
  /** Each item's key: the same function every time (its rows are made again only when the items change). */
  keyOf: (item: T) => string;
  row: (item: T) => ReactNode;
}) {
  const [open, setOpen] = useRowState(`group:${id}`, false);
  // Where its card is scrolled to, kept while its row is not drawn; opened anew, it is at its newest step.
  const kept = useRowKept(`card:${id}`, () => ({ follow: true, top: 0 }));
  const toggle = () => {
    if (!open) kept.follow = true;
    setOpen(!open);
  };
  return (
    <div className={`tgroup ${open ? "open" : ""}`}>
      <button className={`tg-h ${running ? "shimmer" : ""}`} aria-expanded={open} aria-busy={running || undefined} onClick={toggle}>
        <span>{summary}</span>
        <Icon name="caret" className="chev" />
      </button>
      {open && <StepsCard kept={kept} items={items} keyOf={keyOf} row={row} running={running} />}
    </div>
  );
}

/** A step's height in the card until it is measured: a line of 13px text with its padding and hairline (.tg-s is ten and a half of them high). */
const stepHeights: Record<string, number> = { step: 35 };

/**
 * An opened group's card: a row per step. Past about ten rows it stops growing (CSS, .tg-s) and scrolls inside,
 * drawing only the rows near what is in sight (useVirtualRows, as the conversation does), so a turn of hundreds of
 * steps opens at once. It opens at the newest step and, while the turn runs, stays there as steps come, until the
 * person scrolls up or opens a step; then a small arrow takes them back. Where there is more above or below, that
 * edge fades. Where it was scrolled to is kept while its row is not drawn (useRowKept), as what it has open is.
 */
function StepsCard<T>({ kept, items, keyOf, row, running }: {
  /** Whether it stays at the newest step and, when it does not, where it was left (ToolFold keeps it). */
  kept: { follow: boolean; top: number };
  items: readonly T[];
  keyOf: (item: T) => string;
  row: (item: T) => ReactNode;
  running: boolean;
}) {
  const { t } = useTranslation("session");
  // keyOf is the same function every time (ToolFold), so the rows follow the items alone.
  const rows = useMemo(() => items.map((it) => ({ key: keyOf(it), kind: "step" })), [items]);
  const [scroller, setScroller] = useState<HTMLDivElement | null>(null);
  const [list, setList] = useState<HTMLDivElement | null>(null);
  const card = useRef<HTMLDivElement>(null);
  const virtual = useVirtualRows({ scroller, list, rows, initial: stepHeights });
  // When the person last acted in it (a scroll they made, not one rows made). A held pointer (the scroll bar, a
  // selection dragged past an edge) counts until it lets go, as in the conversation.
  const touched = useRef(-Infinity);
  const touch = () => {
    touched.current = performance.now();
  };
  const hold = () => {
    touched.current = Infinity;
    window.addEventListener("pointerup", touch, { once: true });
    window.addEventListener("pointercancel", touch, { once: true });
  };
  // The edges and the arrow, on the element itself: scrolling draws no rows unless the window moves.
  const mark = () => {
    const el = scroller;
    const c = card.current;
    if (!el || !c) return;
    const below = el.scrollHeight - el.scrollTop - el.clientHeight;
    const away = !kept.follow && running && below > 1;
    c.classList.toggle("more-up", el.scrollTop > 1);
    c.classList.toggle("more-down", below > 1);
    c.classList.toggle("away", away);
    // Hidden, the arrow is out of the tab order and of what a screen reader reads, as the conversation's is.
    const back = c.querySelector<HTMLButtonElement>(".tg-end");
    if (back) {
      back.tabIndex = away ? 0 : -1;
      back.setAttribute("aria-hidden", String(!away));
    }
  };
  // Drawn again after its row was not: back where it was left (its rows above are as high as they were guessed).
  const restored = useRef(false);
  const revealing = useRef(false);
  useLayoutEffect(() => {
    if (!scroller) return;
    if (kept.follow) scroller.scrollTop = scroller.scrollHeight;
    else if (!restored.current) scroller.scrollTop = kept.top;
    restored.current = true;
    mark();
  });
  const onScroll = () => {
    const el = scroller;
    if (!el) return;
    const below = el.scrollHeight - el.scrollTop - el.clientHeight;
    if (revealing.current) revealing.current = false;
    else if (below < 8) kept.follow = true;
    else if (performance.now() - touched.current < 1000) kept.follow = false;
    kept.top = el.scrollTop;
    mark();
  };
  const toEnd = () => {
    const el = scroller;
    if (!el) return;
    kept.follow = true;
    el.scrollTo({ top: el.scrollHeight, behavior: matchMedia("(prefers-reduced-motion: reduce)").matches ? "auto" : "smooth" });
    mark();
  };
  // Opening a step stops following (its output would scroll away), and brings the output into view in the card.
  const onClick = (e: MouseEvent) => {
    const head = (e.target as Element).closest(".th[aria-expanded]");
    if (!head) return;
    kept.follow = false;
    const opening = head.getAttribute("aria-expanded") === "false";
    requestAnimationFrame(() => {
      const el = scroller;
      const rowEl = head.parentElement;
      if (opening && el && rowEl) {
        const er = el.getBoundingClientRect();
        const rr = rowEl.getBoundingClientRect();
        const delta = rr.bottom > er.bottom ? Math.max(0, Math.min(rr.bottom - er.bottom, rr.top - er.top)) : rr.top < er.top ? rr.top - er.top : 0;
        if (delta !== 0) {
          revealing.current = true;
          el.scrollTop += delta;
        }
      }
      mark();
    });
  };
  return (
    <div className="tg-b" ref={card}>
      <div className="tg-s" ref={setScroller} onScroll={onScroll} onWheel={touch} onTouchMove={touch} onKeyDown={touch} onPointerDown={hold} onClick={onClick}>
        <div className="tg-l" ref={setList}>
          {virtual.parts.flatMap((part) =>
            "space" in part
              ? [<div key={`space:${part.at}`} className="vspace" style={{ height: part.space }} aria-hidden="true" />]
              : rows.slice(part.from, part.to).map((r, i) => (
                  <div key={r.key} className="vrow" ref={virtual.measure(r.key)}>
                    {row(items[part.from + i])}
                  </div>
                )),
          )}
        </div>
      </div>
      {running && (
        <button className="tg-end" aria-label={t("chat.toBottom")} title={t("chat.toBottom")} tabIndex={-1} aria-hidden="true" onClick={toEnd}>
          <Icon name="arrowDown" />
        </button>
      )}
    </div>
  );
}

/**
 * One tool call: what it did, and its input and output when opened, read whole
 * then when the conversation holds only their start. Folded until opened,
 * failed ones too; the one running shimmers.
 */
function ToolRow({ id, call, result, resultSeq, running, sessionId }: { id: string; call: ToolCall; result: ToolResult | undefined; resultSeq?: bigint; running: boolean; sessionId: string }) {
  const { t } = useTranslation("session");
  const denied = call.decision === "deny";
  const failed = denied || result?.isError === true;
  const [open, setOpen] = useRowState(`tool:${id}`, false);
  const wholeIn = useToolInput(sessionId, call, open);
  const whole = useToolOutput(sessionId, result, resultSeq, open);
  const deferred = partialInput(call) || (result ? partialOutput(result) : false);
  const inNote = wholeIn.failed ? t("chat.outputUnreadable") : !partialInput(call) && call.inputTruncated ? t("chat.truncated") : "";
  const input = wholeIn.text !== "" ? wholeIn.text + (inNote ? `\n${inNote}` : "") : "";
  // A machine from before whole outputs kept only their start.
  const note = whole.failed ? t("chat.outputUnreadable") : result && !partialOutput(result) && result.truncated ? t("chat.truncated") : "";
  const output = denied ? call.reason : whole.text !== "" ? whole.text + (note ? `\n${note}` : "") : "";
  return (
    <ToolLine
      verb={toolVerb(call, running)}
      object={toolSummary(toolObject(call), sessionId)}
      title={call.summary}
      shell={call.kind === "shell"}
      running={running || wholeIn.reading || whole.reading}
      failed={failed}
      denied={denied}
      input={input}
      output={output}
      hasDeferred={deferred}
      open={open}
      onToggle={() => setOpen(!open)}
    />
  );
}

/**
 * A step on its line: its verb, what it acted on (a command as code; `title`, all of it), and what it took and gave
 * when opened (`input` and `output`; nothing to open without either). The one at work shimmers; a failed one is red.
 * prose: its output is words, not a program's (a thought).
 */
export function ToolLine({ verb, object, title, shell, running, failed, denied = false, input = "", output, hasDeferred = false, open, onToggle, prose = false }: {
  verb: string;
  object: string;
  title: string;
  shell: boolean;
  running: boolean;
  failed: boolean;
  denied?: boolean;
  input?: string;
  output: string;
  hasDeferred?: boolean;
  open: boolean;
  onToggle: () => void;
  prose?: boolean;
}) {
  const { t } = useTranslation("session");
  const expandable = hasDeferred || input !== "" || output !== "";
  return (
    <div className={`tool ${denied ? "denied" : failed ? "err" : ""} ${prose ? "thought" : ""} ${open && expandable ? "open" : ""}`}>
      <button className={`th ${running ? "shimmer" : ""}`} onClick={() => expandable && onToggle()} aria-expanded={expandable ? open : undefined} aria-busy={running || undefined}>
        <span className="vb">{verb}</span>
        {shell ? (
          <code className="sm2 cmd" title={title}>
            <Code text={object} lang="bash" />
          </code>
        ) : (
          <span className="sm2" title={title}>{object}</span>
        )}
        {expandable && <Icon name="caret" className="chev" />}
      </button>
      {open && expandable && (prose ? (
        <div className="out sel-text">{output}</div>
      ) : (
        <TerminalOutput
          text={output}
          input={input}
          inputLabel={t("chat.toolInput")}
          outputLabel={t("chat.toolOutput")}
          emptyOutput={running ? t("content.waitingOutput") : t("content.noOutput")}
          follow={running}
        />
      ))}
    </div>
  );
}

/** Failures whose advice already says to send another message. */
const adviceResumes = new Set([
  FailureKind.RATE_LIMIT,
  FailureKind.PROVIDER_ERROR,
  FailureKind.NETWORK,
  FailureKind.CONTEXT_OVERFLOW,
  FailureKind.RESUME_REJECTED,
  FailureKind.AGENT_CRASHED,
  FailureKind.STALLED,
]);

function sameFailure(a: Failure | undefined, b: Failure | undefined): boolean {
  return !!a && !!b && a.kind === b.kind && a.message === b.message;
}

/**
 * A session that stopped on a failure, where the agent's reply would be: a
 * quiet card telling what happened to the coding agent, what to do when it
 * is the owner's to fix, and that the agent driving the session goes on
 * from here; then Details (the agent's own words, folded) and Archive.
 */
export function Failed({ s, failure, grant, onRetry, retrying = false, recovery, resetAt, agent = s.agent, switchFail, onStayOnBranch }: {
  s: Session;
  failure: Failure | undefined;
  grant: string;
  onRetry?: () => void;
  retrying?: boolean;
  recovery?: ReactNode;
  resetAt?: string;
  agent?: string;
  switchFail?: FailedWorkspaceSwitch;
  onStayOnBranch?: () => void;
}) {
  const { t } = useTranslation("session");
  const st = useStore();
  const message = failure?.message ?? s.error;
  const kind = failure?.kind ?? FailureKind.UNSPECIFIED;
  const advice = failure && !adviceResumes.has(kind) ? failureAdvice(failure) : "";
  const swCopy = switchFail ? workspaceSwitchFailureCopy(switchFail) : undefined;
  return (
    <FailCard
      headline={swCopy ? swCopy.headline : failureHeadline(kind, codingAgentTitle(agent), failure)}
      hints={swCopy
        ? [swCopy.hint]
        : kind === FailureKind.QUOTA
          ? [t("chat.quotaPaused"), resetAt ? t("chat.quotaReset", { time: resetAt }) : ""]
          : [advice, t("chat.resume", { grant: agentName(grant) })]}
      message={message}
      actions={
        <>
          {swCopy && swCopy.stayLabel && onStayOnBranch && (
            <button className="link primary" data-testid="failure-stay-branch-btn" disabled={retrying} onClick={onStayOnBranch}>
              {swCopy.stayLabel}
            </button>
          )}
          {onRetry && (
            <button className={swCopy && swCopy.stayLabel && onStayOnBranch ? "link" : "link primary"} data-testid="failure-retry-btn" disabled={retrying} onClick={onRetry}>
              <Icon name="retry" className="sm" />
              {t("chat.retry")}
            </button>
          )}
          {recovery}
          {isArchivable(s) && !sharedSession(st.sharing, s.sessionId) && <button className="link" onClick={() => archive(st, s)}>{t("chat.archive")}</button>}
        </>
      }
    />
  );
}

/** Where a conversation stopped on a failure: a quiet card with what happened, what to do (`hints`), then Details (`message`, folded) and `actions`. */
export function FailCard({ headline, hints, message, actions }: { headline: string; hints: string[]; message: string; actions?: ReactNode }) {
  const { t } = useTranslation("session");
  const [open, setOpen] = useState(false);
  return (
    <div className="qcard" role="alert">
      <Icon name="alert" className="qf-ic" />
      <div className="qf-main">
        <b className="qf-title">{headline}</b>
        {hints.filter((h) => h !== "").map((h) => <div key={h} className="qf-hint">{h}</div>)}
        <div className="qf-act">
          {message !== "" && (
            <button className="link" aria-expanded={open} onClick={() => setOpen(!open)}>
              {t("chat.details")} <Icon name="chevR" className={`sm chev ${open ? "open" : ""}`} />
            </button>
          )}
          {actions}
        </div>
        {open && <div className="qf-raw sel-text">{message}</div>}
      </div>
    </div>
  );
}

/** An earlier failure in the conversation: one red line, its words folded. */
export function FailLine({ id, title, message }: { id: string; title: string; message: string }) {
  const [open, setOpen] = useRowState(`failure:${id}`, false);
  return (
    <div className="qfail past">
      <button className="qf-line" aria-expanded={message !== "" ? open : undefined} onClick={() => message !== "" && setOpen(!open)}>
        <Icon name="info" className="sm" />
        <span>{title}</span>
        {message !== "" && <Icon name="chevR" className={`sm chev ${open ? "open" : ""}`} />}
      </button>
      {open && <div className="qf-raw sel-text">{message}</div>}
    </div>
  );
}

/** The bottom of a live turn, over the conversation: what is asked (`panel`) above, the row of what runs now and how to stop it below. */
export function ControlBar({ panel, onHeight, children }: { panel?: ReactNode; onHeight: (h: number) => void; children: ReactNode }) {
  const { t } = useTranslation("session");
  const ref = useRef<HTMLDivElement>(null);
  useEffect(() => {
    const el = ref.current;
    if (!el) return;
    const ro = new ResizeObserver(() => onHeight(el.offsetHeight));
    ro.observe(el);
    return () => {
      ro.disconnect();
      onHeight(0);
    };
  }, [onHeight]);
  return (
    <div className={`cbar ${panel ? "q" : ""}`} role="region" aria-label={t("control.label")} ref={ref}>
      {panel}
      <div className="cbar-row">{children}</div>
    </div>
  );
}

