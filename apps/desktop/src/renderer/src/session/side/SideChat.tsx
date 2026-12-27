import { useCallback, useEffect, useMemo, useRef, useState, useSyncExternalStore, type ReactNode } from "react";
import { useTranslation } from "react-i18next";
import { create } from "@bufbuild/protobuf";
import { Code, ConnectError } from "@connectrpc/connect";
import type { Machine } from "@hermesh/proto/local";
import { AttachmentRefSchema, SessionStatus, type AttachmentRef, type ModelSelection, type ProviderInstance, type Session, type SessionEvent, type SessionProjection } from "@hermesh/proto/session";
import {
  applySessionEvent,
  codingAgentTitle,
  failureAdvice,
  failureHeadline,
  findProviderInstance,
  groupSteps,
  isSessionRunningOrWaiting,
  language,
  mergeSessionProjectionPage,
  queuedRunText,
  queuedRunsOf,
  sessionFailure,
  sessionLiveReplies,
  sessionTranscript,
  turnReplies,
} from "@hermesh/core";
import { sessions } from "../../api";
import { menuGroups, PopMenu, type MenuEntry } from "../../components";
import { ConnectionLine } from "../../ConnectionCapsule";
import { Icon } from "../../icons";
import { QuotesTray } from "../../quoting";
import { errorText, useStore } from "../../store";
import { useReportSeen } from "../../useReportSeen";
import { ChatFrame, FailCard, Row, UserBubble, rowHeights, rowsOf, type ChatRow } from "../Chat";
import { ModelButtons, ThreadComposer } from "../Composer";
import { clearDraft, readDraft, removeDraftAttachment, restoreDraft, setDraftText, subscribeDrafts } from "../draftMemory";
import { usePanel } from "../files/panel";
import { ContentScope } from "../scope";
import { workLine } from "../workLine";
import { BringBack } from "./bringBack";
import { askSide, focusSide, forgetSide, setSideModel, setSideQuotes, settleSent, sideDraftKey, sideTold, useSideState } from "./state";
import "./side.css";

// A session's side chat (docs/side-chat.md §10), in the side panel: questions asked beside the session, answered by an
// agent that knows how far it is and only reads. Drawn with the conversation's own rows and box.

const PAGE_ITEM_LIMIT = 80;
const DELTA_BATCH_MS = 32;

/** The side chats read last, so one shown again is there at once. */
const kept = new Map<string, SessionProjection>();
function keep(id: string, p: SessionProjection) {
  kept.delete(id);
  kept.set(id, p);
  if (kept.size > 5) kept.delete(kept.keys().next().value!);
}

/** The side chat's conversation, followed while it is shown. */
function useConversation(id: string) {
  const [projection, setProjection] = useState<SessionProjection | null>(() => kept.get(id) ?? null);
  const [following, setFollowing] = useState(false);
  const now = useRef(projection);
  const put = useCallback(
    (p: SessionProjection) => {
      now.current = p;
      keep(id, p);
      setProjection(p);
    },
    [id],
  );
  useEffect(() => {
    now.current = kept.get(id) ?? null;
    setProjection(now.current);
    if (!id) return;
    const ctl = new AbortController();
    void (async () => {
      for (let failures = 0; !ctl.signal.aborted; failures++) {
        let batch: SessionEvent[] = [];
        let timer: ReturnType<typeof setTimeout> | undefined;
        const flush = () => {
          clearTimeout(timer);
          timer = undefined;
          const evs = batch;
          batch = [];
          const next = evs.reduce<SessionProjection | null>(applySessionEvent, now.current);
          if (evs.length > 0 && next && !ctl.signal.aborted) put(next);
        };
        try {
          const res = await sessions.getSession({ sessionId: id, compact: true, itemLimit: PAGE_ITEM_LIMIT }, { signal: ctl.signal });
          if (ctl.signal.aborted) return;
          if (res.projection) put(mergeSessionProjectionPage(now.current, res.hasEarlierItems ? { ...res.projection, hasEarlierItems: true } : res.projection, 0n).projection);
          setFollowing(true);
          for await (const ev of sessions.subscribeSession({ sessionId: id, afterSeq: now.current?.session?.progress?.lastEventSeq ?? 0n }, { signal: ctl.signal })) {
            failures = 0;
            batch.push(ev);
            if (ev.type === "item.delta") timer ??= setTimeout(flush, DELTA_BATCH_MS);
            else flush();
          }
        } catch (e) {
          // Cleared, here or on another device.
          if (e instanceof ConnectError && e.code === Code.NotFound) return;
        } finally {
          flush();
        }
        if (ctl.signal.aborted) return;
        setFollowing(false);
        await new Promise((r) => setTimeout(r, Math.min(30_000, 1000 * 2 ** Math.min(5, failures))));
      }
    })();
    return () => {
      ctl.abort();
      setFollowing(false);
    };
  }, [id, put]);
  const loading = useRef(false);
  const earlier = useCallback(() => {
    const first = now.current?.items[0]?.seq ?? 0n;
    if (loading.current || !now.current?.hasEarlierItems || first <= 0n) return;
    loading.current = true;
    void sessions
      .getSession({ sessionId: id, compact: true, itemLimit: PAGE_ITEM_LIMIT, beforeItemSeq: first })
      .then((res) => res.projection && now.current && put(mergeSessionProjectionPage(now.current, res.hasEarlierItems ? { ...res.projection, hasEarlierItems: true } : res.projection, first).projection))
      .catch(() => {
        // Scrolling up again asks again.
      })
      .finally(() => (loading.current = false));
  }, [id, put]);
  return { projection: id ? projection : null, following, earlier };
}

export function SideChat({ main, machine, providers, projectAgents, reachable, archived, onAttach, onBring, onMain }: {
  /** The session it is beside. */
  main: Session;
  machine: Machine | undefined;
  providers: ProviderInstance[];
  projectAgents: string[];
  reachable: boolean;
  archived: boolean;
  onAttach: (files: File[], draftKey: string) => void;
  /** An answer, or a question, for the main conversation's next message. */
  onBring: (m: { itemId: string; own: boolean; text: string }) => void;
  onMain: () => void;
}) {
  const { t } = useTranslation("session");
  const th = useTranslation("thread").t;
  const st = useStore();
  const mainId = main.sessionId;
  const side = useSideState(mainId);
  // Enlarged, the panel hides the session it is beside: what that waits for is said here.
  const { max } = usePanel(mainId);
  const told = main.sideChat?.sessionId;
  const id = told || side.id;
  useEffect(() => void (told && sideTold(mainId)), [told, side.id, mainId]);
  const { projection, following, earlier } = useConversation(id);
  const session = projection?.session;
  useReportSeen(st.foreground ? session : undefined);

  const key = sideDraftKey(mainId);
  const draft = useSyncExternalStore(subscribeDrafts, () => readDraft(key));
  const attachments = useMemo(() => draft.attachments.map((a) => create(AttachmentRefSchema, a)), [draft.attachments]);
  const box = useRef<HTMLDivElement>(null);
  useEffect(() => {
    if (!side.focus) return;
    // After the conversation's box is emptied of a /btw sent from it, which would take the keyboard back.
    const frame = requestAnimationFrame(() => box.current?.querySelector<HTMLElement>('[data-testid="side-composer-input"]')?.focus());
    return () => cancelAnimationFrame(frame);
  }, [side.focus]);

  const runs = useMemo(() => new Set(projection?.runs.map((r) => r.runId)), [projection?.runs]);
  useEffect(() => settleSent(mainId, runs), [mainId, runs, side.sent]);
  const running = isSessionRunningOrWaiting(session);
  const steps = useMemo(() => groupSteps(sessionTranscript(projection)), [projection]);
  const ends = useMemo(() => turnReplies(steps, running), [steps, running]);
  const writing = useMemo(() => sessionLiveReplies(projection), [projection]);
  const failure = useMemo(() => sessionFailure(session), [session]);
  const rows = useMemo(() => {
    const said: ChatRow[] = rowsOf(steps, ends, failure).map((r) => ({
      ...r,
      live: r.live || writing.has(r.it.seq),
      // Its files are the session's, as they are now: a side chat changes none, and has no versions of its own.
      it: r.it.kind === "agent" ? { ...r.it, runId: "" } : r.it,
    }));
    const waits = (rowKey: string, text: string, files: AttachmentRef[]): ChatRow =>
      ({ key: rowKey, kind: "user", it: { kind: "user", seq: 0n, text, attachments: files, at: undefined, asker: "owner" }, end: false, live: false, previous: undefined });
    return [
      ...said,
      ...queuedRunsOf(projection).map((r) => waits(`waits:${r.runId}`, queuedRunText(projection, r), r.attachments)),
      ...side.sent.filter((q) => !q.run || !runs.has(q.run)).map((q) => waits(`waits:${q.id}`, q.text, q.attachments)),
    ];
  }, [steps, ends, failure, writing, projection, side.sent, runs]);
  const [spoken, setSpoken] = useState(0);

  const sel = side.sel ?? session?.modelSelection ?? main.modelSelection;
  const agents = providers.filter((p) => p.capabilities?.sideChat);
  const pick = (next: ModelSelection, afterApply?: () => void) => {
    setSideModel(mainId, next);
    afterApply?.();
    // Another agent has no memory of the conversation of its own.
    if (sel?.instanceId !== next.instanceId && next.instanceId !== main.modelSelection?.instanceId) {
      st.show(t("side.switched", { agent: findProviderInstance(providers, next.instanceId)?.displayName || codingAgentTitle(next.instanceId) }));
    }
  };

  const ask = (text: string) => {
    if (!text && attachments.length === 0 && side.quotes.length === 0) return;
    const q = { text: text || t("side.explain"), attachments, quotes: side.quotes };
    clearDraft(key);
    setSideQuotes(mainId, []);
    setSpoken((n) => n + 1);
    askSide(mainId, id, q).catch((e) => {
      st.show(errorText(e));
      restoreDraft(key, { text, attachments: q.attachments });
      setSideQuotes(mainId, q.quotes);
    });
  };
  const [stopping, setStopping] = useState("");
  const stop = () => {
    const run = session?.activeRunId ?? "";
    setStopping(run);
    void st.run(() => sessions.interruptSession({ sessionId: id, force: run !== "" && stopping === run }));
  };

  const waiting = main.status === SessionStatus.WAITING_INPUT && main.pendingRequestId !== "";
  const work = workLine(projection, session, th) ?? (side.sent.length > 0 ? { text: th("work.starting") } : undefined);
  const machineName = machine?.machineName || main.machineId;
  return (
    <div className="dwrap th side-chat" data-testid="side-chat" ref={box}>
      <div className="dmain">
        {max && waiting && (
          <button className="side-waits" data-testid="side-main-waits" onClick={onMain}>
            <Icon name="warn" />
            <span>{t("side.mainWaits")}</span>
            <Icon name="chevR" />
          </button>
        )}
        <ContentScope value={id || `side:${mainId}`}>
          <BringBack.Provider value={archived ? null : onBring}>
            <ChatFrame
              rows={rows}
              initial={rowHeights}
              label={t("side.title")}
              follow={session?.status}
              spoken={spoken}
              onReachTop={earlier}
              unread={
                rows.length > 0 ? undefined : (
                  <Blank waiting={(main.sideChat?.turnCount ?? 0) > 0}>
                    {!archived && side.quotes.length === 0 && ([t("side.askProgress"), t("side.askChanges"), t("side.askRisks")] as const).map((q) => (
                      <button key={q} disabled={!reachable} onClick={() => ask(q)}>{q}</button>
                    ))}
                  </Blank>
                )
              }
              row={(r) =>
                r.key.startsWith("waits:") && r.it.kind === "user" ? (
                  <UserBubble text={r.it.text} attachments={r.it.attachments} sessionId={id} machineId={main.machineId} waiting note={<></>} />
                ) : (
                  <Row it={r.it} rowKey={r.key} end={r.end} copyText={r.copyText} live={r.live} sessionId={id} machineId={main.machineId} providers={providers} clients={st.clients} starter="owner" previous={r.previous} checkpoint={undefined} />
                )
              }
              foot={
                <>
                  <ConnectionLine machine={machine} linkUp={reachable && (following || !id)} work={work} />
                  {failure && session && (
                    <FailCard headline={failureHeadline(failure.kind, codingAgentTitle(session.agent), failure)} hints={[failureAdvice(failure)].filter(Boolean)} message={failure.message} />
                  )}
                </>
              }
              control={archived ? undefined : (onHeight) => (
                <Dock onHeight={onHeight}>
                  <ThreadComposer
                    side
                    value={draft.text}
                    onChange={(v) => setDraftText(key, v)}
                    onSend={() => ask(draft.text.trim())}
                    onStop={stop}
                    running={running}
                    liveSteer
                    sending={false}
                    placeholder={!reachable ? t("side.offline", { name: machineName }) : side.quotes.length > 0 ? t("side.askQuote") : rows.length > 0 ? t("side.askMore") : t("side.ask")}
                    attachments={attachments}
                    onAttach={(files) => onAttach(files, key)}
                    onRemove={(sha) => removeDraftAttachment(key, sha)}
                    offline={false}
                    blocked={!reachable}
                    model={sel && (
                      <ModelButtons
                        providers={agents}
                        sel={sel}
                        machineName={machineName}
                        projectAgents={projectAgents}
                        onModel={pick}
                        onNotice={(text) => st.show(text)}
                      />
                    )}
                    quoted={
                      <QuotesTray
                        quotes={side.quotes}
                        onChange={(q) => setSideQuotes(mainId, q)}
                        replyLabel={t("side.quoting")}
                        who={() => t("side.quoting")}
                        onFocus={() => focusSide(mainId)}
                      />
                    }
                    sendsAlone={side.quotes.length > 0}
                  />
                </Dock>
              )}
            />
          </BringBack.Provider>
        </ContentScope>
      </div>
    </div>
  );
}

/** Before the first question: what a side chat is, and what may be asked. */
function Blank({ waiting, children }: { waiting: boolean; children: ReactNode }) {
  const { t } = useTranslation("session");
  if (waiting) return <div className="side-blank" aria-busy="true" />;
  return (
    <div className="side-blank" data-testid="side-blank">
      <b>{t("side.blankTitle")}</b>
      <p>{t("side.blankBody")}</p>
      {children}
    </div>
  );
}

function Dock({ onHeight, children }: { onHeight: (h: number) => void; children: ReactNode }) {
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
    <div className="cmp-zone" ref={ref}>
      <div className="cmp-col">{children}</div>
    </div>
  );
}

/** The side chat's bar in the panel: that it only reads, and what may be done with the whole of it. */
export function SideBar({ main, archived }: { main: Session; archived: boolean }) {
  const { t } = useTranslation("session");
  const st = useStore();
  const [menu, setMenu] = useState<{ anchor: HTMLElement; keyboard: boolean } | null>(null);
  const id = main.sideChat?.sessionId ?? "";
  const asked = (main.sideChat?.turnCount ?? 0) > 0;
  const promote = () =>
    void st.run(async () => {
      const res = await sessions.forkSession({ commandId: crypto.randomUUID(), sourceSessionId: id, locale: language() });
      if (res.session) st.openMade(main.sessionId, res.session.sessionId);
    }, t("side.promoted"));
  const clear = () =>
    st.set({
      sheet: {
        kind: "confirm",
        title: t("side.clearTitle"),
        message: t("side.clearBody"),
        button: t("side.clear"),
        done: t("side.cleared"),
        run: async () => {
          await sessions.deleteSession({ sessionId: id });
          kept.delete(id);
          forgetSide(main.sessionId);
        },
      },
    });
  return (
    <div className="sfp-bar">
      <span className="side-only" title={t("side.readOnlyHint")}>
        <Icon name="eye" />
        {t("side.readOnly")}
      </span>
      <button
        className={`tb ${menu ? "on" : ""}`}
        aria-label={t("side.more")}
        title={t("side.more")}
        aria-haspopup="menu"
        aria-expanded={Boolean(menu)}
        disabled={!asked}
        data-testid="side-more"
        onClick={(e) => setMenu(menu ? null : { anchor: e.currentTarget, keyboard: e.detail === 0 })}
      >
        <Icon name="more" />
      </button>
      {menu && (
        <PopMenu
          label={t("side.more")}
          items={menuGroups<MenuEntry | null>([[!archived && { id: "promote", label: t("side.promote"), icon: "ext", run: promote }], [{ id: "clear", label: t("side.clear"), icon: "trash", danger: true, run: clear }]], null)}
          anchor={menu.anchor}
          keyboard={menu.keyboard}
          align="right"
          onClose={() => setMenu(null)}
        />
      )}
    </div>
  );
}
