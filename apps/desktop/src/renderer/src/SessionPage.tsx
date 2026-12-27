import { PdfContext, PdfDraft, usePdfWorkspace } from "./PdfChat";
import { withPdf, type PdfPart } from "./pdfContext";
import { useNoticeTarget } from "./useNoticeTarget";
import { useCallback, useEffect, useMemo, useRef, useState, useSyncExternalStore, type ReactNode } from "react";
import { useTranslation } from "react-i18next";
import type { TFunction } from "i18next";
import { clone, create, equals, type MessageInitShape } from "@bufbuild/protobuf";
import { Code, ConnectError } from "@connectrpc/connect";
import { RuntimeMode, ShareRole, Workspace } from "@hermesh/proto/identity";
import type { Project } from "@hermesh/proto/local";
import {
  AttachmentRefSchema,
  DispatchIntent,
  FailureKind,
  InteractionMode,
  ModelSelectionSchema,
  ProposalStatus,
  ProviderInstanceSchema,
  QueueOperation,
  RewindMode,
  RunStatus,
  RuntimeRequestKind,
  SessionProjectionSchema,
  SessionSchema,
  SessionStatus,
  TurnItemKind,
  WorkspaceStrategySchema,
  type AttachmentRef,
  type MessageProposal,
  type ModelSelection,
  type ProviderInstance,
  type Session,
  type SessionEvent,
  type SessionProjection,
  StartSessionRequestSchema,
  type StartSessionResponse,
} from "@hermesh/proto/session";
import {
  HER_SECTION,
  SCRATCH_PROJECT,
  activeBackgroundTasksOf,
  activeTodoSteps,
  agentPresenceOf,
  allReachableAgentsKnown,
  applySessionEvent,
  backgroundTasksOf,
  busyInPlaceSession,
  clampRuntimeMode,
  codingAgentTitle,
  crossProviderSwitchFrom,
  cycleReasoningSelection,
  dateOf,
  defaultModelSelectionFor,
  displayTitle,
  failedWorkspaceSwitch,
  findProviderInstance,
  groupBranches,
  groupDefaultMembers,
  groupSteps,
  hasAnyReadyAgent,
  isArchivable,
  isProjectGroup,
  isSessionRunningOrWaiting,
  language,
  mergeSessionProjectionPage,
  pendingRequestOf,
  pickAgentMachine,
  sessionPullRequests,
  projectOnMachine,
  projectWorktree,
  providersForRole,
  providerUnusable,
  queuedRunSender,
  queuedRunsOf,
  queuedRunText,
  reasoningOf,
  sessionFailure,
  sessionLiveReplies,
  machineCan,
  sessionTranscript,
  sideChatUnread,
  sideCommand,
  turnReplies,
  updatedDate,
  windowTodoSteps,
  type GroupBranch,
  type IndexedTodoStep,
  type TodoStepStatus,
  type TodoSpineWindow,
  canPublish,
  pageOf,
} from "@hermesh/core";
import { local, sessions as sessionApi } from "./api";
import { menuGroups, PopMenu, type MenuEntry } from "./components";
import { ConnectionLine } from "./ConnectionCapsule";
import { GlassBar } from "./glass";
import { Icon } from "./icons";
import { layoutOf, setCard } from "./layout";
import { keys, ownKeys } from "./platform";
import { openRemoteDesktop } from "./screen/ScreenPanel";
import { Beside, ClosePane, PaneState, useFloatingCard, useOtherWindows, usePane, usePaneActive, useTitleDrag } from "./split/pane";
import { canShowRemoteDesktopInMenu } from "./screenModel";
import { TitleInput, archive, archiveMenuLabel, canArchive, confirmDelete, grantLabel, togglePin, unarchive } from "./Sidebar";
import { abandonableMigrationId, continueOnMenuEntry, isMigrationActivePhase } from "./migration";
import { errorText, useStore, type RewindTurnChoice } from "./store";
import { importAgent, importsFrom, useImportables, waiting } from "./importJobs";
import { Background, BackgroundLine, openBackground } from "./session/Background";
import { ChatFrame, Failed, People, PromptNote, QuoteShow, Row, Stale, Unread, UserBubble, rowHeights, rowsOf, type ChatRow } from "./session/Chat";
import { SessionTurnRail } from "./session/TurnRail";
import { MigrationBanner, PendingMigrationBanner } from "./session/MigrationBanner";
import { quoteOf } from "./her/reply";
import { addQuote, flashWords, MarkedWords, QuotesTray, SelectionPill, sendsAlone, type Quote } from "./quoting";
import type { VirtualRows } from "./session/useVirtualRows";
import { isImageAttachment, keepAttachmentBlob } from "./session/attachments";
import {
  NEW_SESSION_DRAFT,
  addDraftAttachment,
  clearDraft,
  forgetSessionDraft,
  isDraftEmpty,
  moveDraft,
  readDraft,
  removeDraftAttachment,
  restoreDraft,
  saveDraft,
  sessionDraftKey,
  setDraftText,
  subscribeDrafts,
} from "./session/draftMemory";
import { ComposerPlace, GroupPlace, LaunchAsk, MachinePicker, ModelButtons, ThreadComposer, type Branches, type Place } from "./session/Composer";
import { workLine } from "./session/workLine";
import { SessionGitCapsule } from "./session/GitCapsule";
import { Inspector } from "./session/Inspector";
import { SessionRequest } from "./session/Request";
import {
  clearBranchBase,
  clearPendingCheckoutBranch,
  forgetHer,
  keepProviders,
  lastProjects,
  lastProviders,
  pendingCheckoutBranch,
  remember,
  rememberBranch,
  rememberHer,
  rememberMode,
  rememberSelection,
  rememberTarget,
  rememberWorktree,
  remembered,
  rememberedBranch,
  rememberedEffort,
  rememberedHer,
  rememberedMode,
  rememberedProjectMachine,
  rememberedSelection,
  rememberedWorktree,
  setPendingCheckoutBranch,
} from "./session/choices";
import { parseGitRepoUrl } from "./gitLinks";
import { knownGitHubHosts, seedSessionGitStatus } from "./session/githubRefs";
import type { GitAutolinkContext } from "./session/markdown/entities";
import { ContentScope, GitMarkdownContext, SessionRunContext, type SessionCodeActions } from "./session/scope";
import { stripTerminalEscapes } from "./session/terminalText";
import { FilesHomeContext, type FilesHome } from "./session/files/files";
import { preloadCodeView } from "./session/files/FileView";
import { SidePanel } from "./session/files/SidePanel";
import { closeSideTab, openSideTab, panelOf, setMax as setPanelMax, setOpen as setPanelOpen, usePanelOpen, useSideShown } from "./session/files/panel";
import { SideBar, SideChat } from "./session/side/SideChat";
import { askSide, focusSide, setSideQuotes, sideDraftKey } from "./session/side/state";
import { offersShare, personName, sharedSession } from "./share/model";
import { PublishedChip } from "./share/Publish";
import { collaborates, personById, roleKey } from "./share/roles";
import { Faces, modeName, ObserverBar, SharedGone, useFaces } from "./share/Share";
import { ProposalCards } from "./session/Proposals";
import type { PermissionMode } from "@hermesh/her-protocol";
import { environments } from "./her/environments";
import { SessionLogo } from "./her/ChannelMark";
import { noteHerMode, peekHerMode } from "./her/connection";
import { keptFrom } from "./her/kept";
import { AgentEmptyAsk, Aurora, BothEmptyAsk, hasRememberedWho, HerAsk, herMachine, nextWhoForKey, Presence, rememberedWho, rememberHerMachine, rememberWho, type Who } from "./session/Presence";
import { markHerSwitchHintSeen, recordHerSwitchHintIgnoredSend, recordHerSwitchHintShown, shouldShowHerSwitchHint } from "./session/herSwitchHint";
import "./session/composer.css";

/**
 * The workspace a new session asks for (docs/thread-composer.md §16): a worktree from its base (the default branch
 * unless another was chosen; from origin when asked), or the project's own folder, switched first when another branch
 * was chosen there. The temporary workspace has none to choose.
 */
const HER = "her";

/** A new conversation with Her: the model chosen on this page, else the last Her model chosen on this machine, else Her's configured default; none known yet, hers to pick. */
function herSelection(providers: ProviderInstance[] = [], machineId = "", prev?: ModelSelection): ModelSelection {
  const her = providers.find((p) => p.instanceId === HER && providerUnusable(p, []) === "");
  if (prev?.instanceId === HER && prev.model && her?.models.some((m) => m.slug === prev.model)) return prev;
  const last = machineId ? rememberedHer(machineId) : undefined;
  if (last?.model && her?.models.some((m) => m.slug === last.model)) return create(ModelSelectionSchema, last);
  return her ? defaultModelSelectionFor(her) : create(ModelSelectionSchema, { instanceId: HER, model: "", options: {} });
}

function isDefaultHerSelection(her: ProviderInstance, sel: ModelSelection): boolean {
  const def = defaultModelSelectionFor(her);
  return sel.model === def.model && (reasoningOf([her], sel)?.value ?? "") === (reasoningOf([her], def)?.value ?? "");
}

function runtimeModeFromHerPermission(mode?: string): RuntimeMode | undefined {
  switch (mode) {
    case "manual":
      return RuntimeMode.SUPERVISED;
    case "accept-edits":
      return RuntimeMode.AUTO_EDITS;
    case "auto":
      return RuntimeMode.AUTO;
    case "bypass-permissions":
      return RuntimeMode.FULL_ACCESS;
    default:
      return undefined;
  }
}

function herPermissionFromRuntimeMode(rm: RuntimeMode): PermissionMode | undefined {
  switch (rm) {
    case RuntimeMode.SUPERVISED:
      return "manual";
    case RuntimeMode.AUTO_EDITS:
      return "accept-edits";
    case RuntimeMode.AUTO:
      return "auto";
    case RuntimeMode.FULL_ACCESS:
      return "bypass-permissions";
    default:
      return undefined;
  }
}

function herProviderPermissionMode(providers: ProviderInstance[]): RuntimeMode | undefined {
  const her = providers.find((p) => p.instanceId === HER);
  const opt = her?.workspaceOptions.find((o) => o.id === "permission_mode");
  const val = opt?.currentValue?.kind.case === "stringValue" ? opt.currentValue.kind.value : undefined;
  return runtimeModeFromHerPermission(val);
}

function herInitialMode(machineId: string, providers: ProviderInstance[] = []): RuntimeMode {
  return runtimeModeFromHerPermission(peekHerMode(machineId).mode) ?? herProviderPermissionMode(providers) ?? RuntimeMode.AUTO;
}

/** An agent for a new session on the machine: an explicitly asked provider first, else as last time in this project or on this machine, else the one already chosen, else Claude, Codex, Gemini, or the first that works. */
function agentSelection(
  providers: ProviderInstance[],
  machineId: string,
  projectId: string,
  projectAgents: readonly string[] = [],
  prev?: ModelSelection,
  askedAgent?: string,
): ModelSelection | undefined {
  const nonHer = providers.filter((p) => p.instanceId !== HER);
  const usable = nonHer.filter((p) => providerUnusable(p, projectAgents) === "");
  const projLast = rememberedSelection(machineId, projectId);
  const machLast = rememberedSelection(machineId);
  if (askedAgent && askedAgent !== HER) {
    for (const cand of [projLast, machLast]) {
      if (cand?.instanceId === askedAgent) {
        const lastInst = usable.find((p) => p.instanceId === askedAgent);
        if (lastInst && lastInst.models.some((m) => m.slug === cand.model)) return create(ModelSelectionSchema, cand);
      }
    }
    if (prev?.instanceId === askedAgent && prev.model) {
      const prevInst = usable.find((p) => p.instanceId === askedAgent);
      if (prevInst && (prevInst.models.length === 0 || prevInst.models.some((m) => m.slug === prev.model))) return prev;
    }
    const askedInst = usable.find((p) => p.instanceId === askedAgent);
    if (askedInst) return defaultModelSelectionFor(askedInst);
  }
  for (const cand of [projLast, machLast]) {
    const lastInst = cand && cand.instanceId !== HER && usable.find((p) => p.instanceId === cand.instanceId);
    if (lastInst && lastInst.models.some((m) => m.slug === cand.model)) return create(ModelSelectionSchema, cand);
  }
  const prevInst = prev?.instanceId && prev.instanceId !== HER ? usable.find((p) => p.instanceId === prev.instanceId) : undefined;
  if (prevInst) {
    return prevInst.models.length === 0 || prevInst.models.some((m) => m.slug === prev!.model) ? prev : defaultModelSelectionFor(prevInst);
  }
  const first =
    ["claude", "codex", "gemini"].map((id) => usable.find((p) => p.instanceId === id)).find(Boolean) ??
    usable[0] ??
    findProviderInstance(nonHer.filter((p) => p.enabled && providerUnusable(p, projectAgents) !== "notForProject"));
  return first ? defaultModelSelectionFor(first) : undefined;
}

function workspaceFor(place: Place | undefined, branches: Branches | undefined, switchLocked?: boolean) {
  if (!place) return { mode: Workspace.IN_PLACE };
  if (place.worktree) return { mode: Workspace.WORKTREE, baseRef: place.base || branches?.default || "", fromRemote: place.fromRemote };
  return { mode: Workspace.IN_PLACE, branch: !switchLocked && place.on && place.on !== branches?.current ? place.on : "" };
}

/**
 * The projections opened last, newest last: going back to a conversation shows it
 * at once (also while its machine cannot be reached).
 */
const keptProjections = new Map<string, SessionProjection>();
const keepAtMost = 20;
const PAGE_ITEM_LIMIT = 80;
// Streamed text is put into the page this often at most: one render for the deltas of a window, not one per delta.
const DELTA_BATCH_MS = 32;
const purgedSessions = new Set<(id: string) => void>();

export function forgetKeptProjection(id: string) {
  if (!id) return;
  keptProjections.delete(id);
  setPanelOpen(panelOf(id), false, false);
  for (const cb of purgedSessions) cb(id);
}

/** A new session's first message, from Send until its machine answers: what was asked, when, and why it was refused. */
type Starting = { req: MessageInitShape<typeof StartSessionRequestSchema>; files: AttachmentRef[]; at: Date; refused?: string };

/** What a session's page shows until it reads the session: the session, its first run, and the message in it. */
function startedProjection(res: StartSessionResponse, st: Starting): SessionProjection {
  const runId = res.initialRun?.runId ?? "";
  return create(SessionProjectionSchema, {
    session: res.session,
    runs: res.initialRun ? [res.initialRun] : [],
    items: [{ itemId: "starting", sessionId: res.session?.sessionId, runId, seq: 1n, kind: TurnItemKind.USER_MESSAGE, status: "completed", text: st.req.initialPrompt, attachments: st.req.attachments }],
  });
}

const firstLine = (text: string) => text.split("\n").map((l) => l.trim()).find((l) => l) ?? "";

export function hasKeptProjection(id: string): boolean {
  return keptProjections.has(id);
}

export function rememberProjection(id: string, proj: SessionProjection) {
  if (!id || proj.items.length === 0) return;
  keptProjections.delete(id);
  keptProjections.set(id, proj);
  if (keptProjections.size > keepAtMost) keptProjections.delete(keptProjections.keys().next().value!);
}

// Unified session page for every coding agent session (Owner, Her, External Grant, or CLI):
// the conversation, its info cards, runtime request / queue controls, and composer;
// or, for a new session, the project & environment picker and composer in the middle of the page.
export function SessionPage() {
  const { t } = useTranslation("thread");
  const ts = useTranslation("session").t;
  const tc = useTranslation("common").t;
  const tsh = useTranslation("share").t;
  const st = useStore();
  const sel = st.selection;
  const activeSessionId = sel.kind === "session" ? sel.id : undefined;
  const pane = usePane();
  const paneActive = usePaneActive();
  const dragTitle = useTitleDrag(activeSessionId);
  const { ownWindow, mainWindow } = useOtherWindows(activeSessionId ?? "");
  useNoticeTarget(activeSessionId && !pane.away && !st.sheet && !st.searching && !st.peek ? `session:${activeSessionId}` : undefined);
  // A session another owner shares with this one (docs/collaboration.md §3.2): watched only, and as the sharing state last read it.
  const shared = sharedSession(st.sharing, activeSessionId);
  // Shared with this owner: everything that is its owner's stays theirs; a collaborator also writes (docs/collaboration-collaborator.md §3.3).
  const observing = Boolean(shared);
  const collab = collaborates(shared?.role);
  const review = shared?.role === ShareRole.COLLABORATOR;
  const me = st.status?.ownerId ?? "";
  // The owner changed this person's role while the session is open: said once, and the composer changes at once (§3.3).
  const seenRole = useRef<{ id: string; role: ShareRole } | null>(null);
  useEffect(() => {
    const was = seenRole.current;
    seenRole.current = shared && activeSessionId ? { id: activeSessionId, role: shared.role } : null;
    if (shared && was && was.id === activeSessionId && was.role !== shared.role) st.show(tsh(`collab.changed.${roleKey(shared.role)}`, { name: personName(shared.sharer) }));
  }, [shared, activeSessionId, st, tsh]);
  const sharerName = personName(shared?.sharer);
  const listedSession = activeSessionId ? st.sessions.find((x) => x.sessionId === activeSessionId) ?? shared?.session : undefined;
  const faces = useFaces(activeSessionId);
  // Shared while open, then no longer: its owner stopped sharing it, or this device removed it.
  const [goneShare, setGoneShare] = useState<{ id: string; name: string } | null>(null);
  const openShared = useRef<{ id: string; name: string } | null>(null);
  /** The share this device is removing itself: not news to show. */
  const dropping = useRef("");
  useEffect(() => {
    const was = openShared.current;
    if (shared && activeSessionId) openShared.current = { id: activeSessionId, name: sharerName };
    else if (was && was.id === activeSessionId && st.sharing && dropping.current !== was.id) {
      openShared.current = null;
      forgetKeptProjection(was.id);
      forgetSessionDraft(was.id);
      setGoneShare(was);
    } else openShared.current = null;
  }, [shared, activeSessionId, sharerName, st.sharing]);
  const gone = goneShare && goneShare.id === activeSessionId ? goneShare : null;

  const [projection, setProjection] = useState<SessionProjection | null>(() =>
    activeSessionId ? keptProjections.get(activeSessionId) ?? null : null,
  );
  useEffect(() => {
    const onPurge = (id: string) => {
      if (projectionRef.current?.session?.sessionId === id || activeSessionId === id) {
        projectionRef.current = null;
        setProjection((cur) => (!cur || !cur.session || cur.session.sessionId === id ? null : cur));
      }
      setQuotesBy((m) => {
        if (!(id in m)) return m;
        const next = { ...m };
        delete next[id];
        return next;
      });
    };
    purgedSessions.add(onPurge);
    return () => {
      purgedSessions.delete(onPurge);
    };
  }, [activeSessionId]);
  /** The session's events are followed: its subscription has been open a moment (the effect that follows it). */
  const [following, setFollowing] = useState(false);
  const [providers, setProviders] = useState<ProviderInstance[]>([]);
  const [providersMachineId, setProvidersMachineId] = useState<string>("");
  /** The providers shown are those last read on the machine, which is offline (choices.ts). */
  const [providersStale, setProvidersStale] = useState(false);
  const [maxCeiling, setMaxCeiling] = useState<RuntimeMode>(RuntimeMode.FULL_ACCESS);

  const projectsOn = (mid: string): { list: Project[]; stale: boolean } => {
    const live = st.projects.filter((p) => p.machineId === mid);
    const m = st.machines.find((x) => x.machineId === mid);
    if (!m || m.online || m.local) return { list: live, stale: false };
    const list = live.length > 0 ? live : lastProjects(mid);
    return { list, stale: list.length > 0 };
  };

  // A new session's where: as the entry asked (a project group's ＋), else as last time (choices.ts).
  const [machineId, setMachineId] = useState<string>("");
  const [projectId, setProjectId] = useState<string>(SCRATCH_PROJECT);
  // Working copy and worktree base/remote are remembered per (machine, project); checkout branch applies to the current unsent draft.
  const [place, setPlace] = useState<Place>({ worktree: true, base: "", on: "", fromRemote: false });
  const [branches, setBranches] = useState<Branches | undefined>();

  // Composer controls
  const [modelSel, setModelSel] = useState<ModelSelection>(() =>
    create(ModelSelectionSchema, { instanceId: "", model: "", options: {} }),
  );
  const [runtimeMode, setRuntimeMode] = useState<RuntimeMode>(RuntimeMode.AUTO);
  const [interactionMode, setInteractionMode] = useState<InteractionMode>(InteractionMode.CODE);
  const [slashOpenKey, setSlashOpenKey] = useState<string | null>(null);
  const [busySend, setBusySend] = useState<boolean>(false);
  const [dispatching, setDispatching] = useState<number>(0);
  const [starting, setStarting] = useState<Starting | null>(null);
  const [stopRequestedRun, setStopRequestedRun] = useState<string>("");
  const [spoken, setSpoken] = useState<number>(0);
  // What the next message to each session quotes or marks (docs/message-select-reply.md), by session.
  const [quotesBy, setQuotesBy] = useState<Record<string, Quote[]>>({});
  // How the conversation brings a row into view, from its frame (ChatFrame's overlay).
  const reveal = useRef<VirtualRows["scrollToKey"] | null>(null);
  const [underState, setUnderState] = useState<{ id: string | undefined; under: boolean }>({ id: undefined, under: false });
  const underBar = Boolean(activeSessionId && underState.id === activeSessionId && underState.under);
  const handleUnderTop = useCallback(
    (under: boolean) => setUnderState((prev) => (prev.id === activeSessionId && prev.under === under ? prev : { id: activeSessionId, under })),
    [activeSessionId],
  );

  const draftKey = activeSessionId
    ? sessionDraftKey(activeSessionId)
    : starting
      ? `starting:${starting.req.commandId}`
      : NEW_SESSION_DRAFT;
  const draft = useSyncExternalStore(subscribeDrafts, () => readDraft(draftKey));
  const prompt = draft.text;
  const attachments = useMemo(
    () => draft.attachments.map((a) => create(AttachmentRefSchema, a)),
    [draft.attachments],
  );
  const slashOpen = slashOpenKey === draftKey;

  // Queue edit & in-flight action state
  const [editingRunId, setEditingRunId] = useState<string>("");
  // A collaborator's waiting message, back in the composer to be changed (§3.3), and the one being sent, declined or changed now.
  const [editingProposal, setEditingProposal] = useState<MessageProposal | null>(null);
  const [proposalBusy, setProposalBusy] = useState("");
  const [editingText, setEditingText] = useState<string>("");
  const [managingRunId, setManagingRunId] = useState<string>("");
  const [retryingTurn, setRetryingTurn] = useState<boolean>(false);
  const [moreMenu, setMoreMenu] = useState<{ anchor: HTMLElement; keyboard: boolean } | null>(null);
  const [abandoningMove, setAbandoningMove] = useState(false);
  useEffect(() => {
    setEditingRunId("");
    setEditingText("");
    setStopRequestedRun("");
    setRetryingTurn(false);
    setMoreMenu(null);
  }, [activeSessionId]);
  // Top-bar session title inline rename state
  const [renamingSessionId, setRenamingSessionId] = useState<string | null>(null);
  const [pendingTitle, setPendingTitle] = useState<{ id: string; title: string } | null>(null);

  // Each time a new session opens (and once the machines are known): the machine, project and agent its entry
  // named, else those used last; a machine that is gone falls back to a ready one or this Mac.
  const askedMachine = sel.kind === "newSession" ? sel.machineId : undefined;
  const preferredMachine = sel.kind === "newSession" ? sel.preferredMachineId : undefined;
  const askedProject = sel.kind === "newSession" ? sel.projectId : undefined;
  const fallbackProject = sel.kind === "newSession" ? sel.fallbackProjectId : undefined;
  const askedAgent = sel.kind === "newSession" ? sel.agentId : undefined;
  const machinesKnown = st.machines.length > 0;
  // Tracks whether the owner manually chose role/environment/model on this new-session visit so auto-Her fallback or initial agent lock does not fight them.
  const userPickedWhoRef = useRef(false);
  const pendingAgentRef = useRef<string | undefined>(undefined);
  const [herTipVisible, setHerTipVisible] = useState(false);
  const herTipShownVisitRef = useRef(false);
  const userPickedHerModeRef = useRef(false);
  const herModeSyncRef = useRef<Promise<unknown>>(Promise.resolve());
  useEffect(() => {
    herTipShownVisitRef.current = false;
    setHerTipVisible(false);
  }, [sel.kind, askedMachine, askedProject, askedAgent]);
  /** A project, and its remembered working copy, worktree base/remote, model, and permission mode. */
  const findProject = (mid: string, pid: string) =>
    projectsOn(mid).list.find((p) => p.projectId === pid) ?? lastProjects(mid).find((p) => p.projectId === pid);
  const applyProject = (mid: string, pid: string, knownProviders: ProviderInstance[], askedAgentId?: string) => {
    setProjectId(pid);
    const pr = findProject(mid, pid);
    const br = rememberedBranch(mid, pid);
    setPlace({
      worktree: projectWorktree(pr, rememberedWorktree(mid, pid)),
      base: br.base ?? "",
      on: pendingCheckoutBranch(mid, pid),
      fromRemote: br.fromRemote ?? false,
    });
    setRuntimeMode(rememberedMode(mid, pid) ?? RuntimeMode.AUTO);
    setModelSel(
      agentSelection(knownProviders, mid, pid, pr?.agents ?? [], undefined, askedAgentId) ??
        create(ModelSelectionSchema, { instanceId: askedAgentId ?? "", model: "", options: {} }),
    );
  };
  useEffect(() => {
    if (sel.kind !== "newSession" || !machinesKnown) return;
    userPickedWhoRef.current = false;
    pendingAgentRef.current = askedAgent && askedAgent !== HER ? askedAgent : undefined;
    setStarting(null);
    const last = remembered();
    const projectMid =
      !askedMachine && askedProject && askedProject !== HER_SECTION ? rememberedProjectMachine(askedProject) : undefined;
    const validProjectMid =
      projectMid &&
      st.machines.some((m) => m.machineId === projectMid) &&
      (askedProject === SCRATCH_PROJECT || projectsOn(projectMid).list.some((p) => p.projectId === askedProject))
        ? projectMid
        : undefined;
    const mid =
      pickAgentMachine(st.machines, {
        askedMachineId: askedMachine ?? validProjectMid,
        preferredMachineId: preferredMachine,
        askedAgentId: askedAgent,
        lastMachineId: last.machineId,
      })?.machineId ?? st.machines[0]!.machineId;
    const pid =
      askedProject && askedProject !== HER_SECTION
        ? askedProject
        : projectOnMachine(projectsOn(mid).list, mid, "", last.byMachine[mid]?.projectId, {
            fallback: fallbackProject,
            agentId: askedAgent,
          });
    const explicitHer = askedProject === HER_SECTION || askedAgent === HER;
    const hasExplicitAgentTarget = Boolean(
      askedMachine || preferredMachine || (askedProject && askedProject !== HER_SECTION) || (askedAgent && askedAgent !== HER),
    );
    const wantsHer = explicitHer || (!hasExplicitAgentTarget && rememberedWho() === "her");
    const herPref = preferredMachine ? st.machines.find((m) => m.machineId === preferredMachine && m.her?.enabled) : undefined;
    const her = wantsHer ? (herPref ?? herMachine(st.machines)) : undefined;
    const targetMid = her?.machineId ?? mid;
    setMachineId(targetMid);
    const knownProviders = targetMid === providersMachineId && providers.length > 0 ? providers : (lastProviders(targetMid)?.providers ?? []);
    if (her) {
      if (explicitHer) rememberWho("her");
      userPickedHerModeRef.current = false;
      setProjectId(SCRATCH_PROJECT);
      setPlace({ worktree: false, base: "", on: "", fromRemote: false });
      setRuntimeMode(herInitialMode(her.machineId, knownProviders));
      setModelSel(herSelection(knownProviders, her.machineId));
    } else {
      if (hasExplicitAgentTarget) {
        rememberWho("agent");
        rememberTarget(targetMid, pid);
      }
      applyProject(targetMid, pid, knownProviders, pendingAgentRef.current);
    }
    setInteractionMode(InteractionMode.CODE);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [sel, machinesKnown]);

  const selectProject = (mid: string, pid: string) => {
    userPickedWhoRef.current = true;
    pendingAgentRef.current = undefined;
    rememberWho("agent");
    rememberTarget(mid, pid);
    const knownProviders = mid === providersMachineId && providers.length > 0 ? providers : (lastProviders(mid)?.providers ?? []);
    applyProject(mid, pid, knownProviders);
  };
  const pickMachine = (mid: string) => {
    userPickedWhoRef.current = true;
    pendingAgentRef.current = undefined;
    rememberWho("agent");
    const last = remembered().byMachine[mid]?.projectId;
    const pid = projectOnMachine(projectsOn(mid).list, mid, projectId, last);
    // The machine is what was picked. The project it lands on is remembered when it was carried over or chosen
    // before, not when it is only the temporary workspace it falls back to: that would hide the project its
    // sessions use (sectionNewTarget's fallback) from the next New Session on it.
    rememberTarget(mid, pid === SCRATCH_PROJECT && last !== SCRATCH_PROJECT ? "" : pid);
    setMachineId(mid);
    const knownProviders = mid === providersMachineId && providers.length > 0 ? providers : (lastProviders(mid)?.providers ?? []);
    applyProject(mid, pid, knownProviders);
  };
  const pickHerMachine = (mid: string) => {
    userPickedWhoRef.current = true;
    rememberHerMachine(mid);
    if (mid === effectiveMachineId) return;
    userPickedHerModeRef.current = false;
    setMachineId(mid);
    setProjectId(SCRATCH_PROJECT);
    setPlace({ worktree: false, base: "", on: "", fromRemote: false });
    const knownProviders = lastProviders(mid)?.providers ?? [];
    setRuntimeMode(herInitialMode(mid, knownProviders));
    setModelSel(herSelection(knownProviders, mid));
  };

  // Who a new session goes to (docs/her-conversations.md §3.1): Her while her model is chosen, else an agent. Her is
  // there to choose while she is on somewhere.
  const herEnvs = environments(st.machines);
  const herAt = herMachine(st.machines);
  const who: Who = !activeSessionId && modelSel.instanceId === HER && !!herAt ? "her" : "agent";
  const hasSelectedHerEnv = herEnvs.some((m) => m.machineId === machineId);
  useEffect(() => {
    if (activeSessionId || who !== "her" || !herAt || hasSelectedHerEnv) return;
    userPickedHerModeRef.current = false;
    setMachineId(herAt.machineId);
    setProjectId(SCRATCH_PROJECT);
    setPlace({ worktree: false, base: "", on: "", fromRemote: false });
    const knownProviders = lastProviders(herAt.machineId)?.providers ?? [];
    setRuntimeMode(herInitialMode(herAt.machineId, knownProviders));
    setModelSel(herSelection(knownProviders, herAt.machineId));
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [activeSessionId, who, herAt?.machineId, hasSelectedHerEnv]);
  // The headline rises once the owner switched, not as the page opens.
  const [rise, setRise] = useState(false);
  const chooseWho = (next: Who) => {
    if (activeSessionId || next === who || (next === "her" && !herAt)) return;
    userPickedWhoRef.current = true;
    pendingAgentRef.current = undefined;
    rememberWho(next);
    setRise(true);
    if (next === "her") {
      markHerSwitchHintSeen();
      setHerTipVisible(false);
      userPickedHerModeRef.current = false;
      const knownProviders = herAt!.machineId === effectiveMachineId ? providers : (lastProviders(herAt!.machineId)?.providers ?? []);
      setMachineId(herAt!.machineId);
      setProjectId(SCRATCH_PROJECT);
      setPlace({ worktree: false, base: "", on: "", fromRemote: false });
      setRuntimeMode(herInitialMode(herAt!.machineId, knownProviders));
      setModelSel(herSelection(knownProviders, herAt!.machineId));
      return;
    }
    const last = remembered();
    const mid = pickAgentMachine(st.machines, { lastMachineId: last.machineId })?.machineId ?? st.machines[0]!.machineId;
    const pid = projectOnMachine(projectsOn(mid).list, mid, "", last.byMachine[mid]?.projectId);
    setMachineId(mid);
    const knownProviders = mid === effectiveMachineId && providers.length > 0 ? providers : (lastProviders(mid)?.providers ?? []);
    applyProject(mid, pid, knownProviders);
  };
  const whoNow = useRef(chooseWho);
  whoNow.current = chooseWho;
  const stateNow = useRef({ who, prompt, searching: st.searching, sheet: st.sheet });
  stateNow.current = { who, prompt, searching: st.searching, sheet: st.sheet };
  // On the new session's page: Tab and ←/→ switch while the box is empty; ⇧Tab and ⌘N switch anytime.
  const canSwitch = !activeSessionId && !starting && !!herAt;
  useEffect(() => {
    if (!canSwitch) return;
    const onKey = (e: KeyboardEvent) => {
      if (!paneActive.current) return;
      const el = document.activeElement instanceof HTMLElement ? document.activeElement : null;
      const inComposer = !!el && el.matches(".cmp-in");
      const inOtherEditable =
        !!el && !inComposer && (el.matches("input,textarea,select,[contenteditable]") || !!el.closest("input,textarea,select,[contenteditable]"));
      const cur = stateNow.current;
      const overlayOpen = cur.searching || !!cur.sheet || !!document.querySelector("[role=menu],[role=dialog]");
      const next = nextWhoForKey(e, {
        who: cur.who,
        promptEmpty: cur.prompt === "",
        inComposer,
        inOtherEditable,
        overlayOpen,
      });
      if (!next) return;
      e.preventDefault();
      e.stopPropagation();
      whoNow.current(next);
    };
    window.addEventListener("keydown", onKey, true);
    return () => window.removeEventListener("keydown", onKey, true);
  }, [canSwitch, paneActive]);

  const projSession = activeSessionId && projection?.session?.sessionId === activeSessionId ? projection.session : undefined;
  const listedAhead =
    projSession &&
    listedSession &&
    ((listedSession.progress?.lastEventSeq ?? 0n) > (projSession.progress?.lastEventSeq ?? 0n) ||
      ((listedSession.progress?.lastEventSeq ?? 0n) === (projSession.progress?.lastEventSeq ?? 0n) &&
        updatedDate(listedSession) > updatedDate(projSession)));
  const currentSession = projSession ? (listedAhead ? listedSession : projSession) : listedSession;
  const publishedPage = pageOf(st.published, currentSession?.sessionId);
  const isHerSession =
    currentSession?.agent === HER || currentSession?.modelSelection?.instanceId === HER;
  const effectiveMachineId = activeSessionId ? currentSession?.machineId ?? machineId : machineId;
  const effectiveProjectId = activeSessionId ? currentSession?.projectId ?? projectId : projectId;
  const targetMachine = st.machines.find((m) => m.machineId === effectiveMachineId);
  const machineOnline = shared ? shared.online : targetMachine ? targetMachine.online || targetMachine.local : true;

  // A new session's project's branches, read from its folder on the machine (only the owner's devices can): read
  // again as the page opens, the project changes, or the branch menu opens, since changes made outside Hermesh aren't pushed.
  const projectPath = !activeSessionId ? projectsOn(effectiveMachineId).list.find((p) => p.projectId === effectiveProjectId && p.repo && !isProjectGroup(p))?.path : undefined;
  const busyInPlace = useMemo(
    () => (!activeSessionId ? busyInPlaceSession(st.sessions, effectiveMachineId, effectiveProjectId) : undefined),
    [activeSessionId, st.sessions, effectiveMachineId, effectiveProjectId],
  );
  const sessionsRef = useRef(st.sessions);
  sessionsRef.current = st.sessions;
  const branchReqSeq = useRef(0);
  const loadProjectBranches = useCallback(
    (clearFirst: boolean) => {
      const seq = ++branchReqSeq.current;
      if (clearFirst) setBranches(undefined);
      if (!projectPath || !machineOnline) return undefined;
      let cancelled = false;
      const mid = effectiveMachineId;
      const pid = effectiveProjectId;
      local
        .listMachineFolders({ machineId: mid, path: projectPath })
        .then((res) => {
          if (cancelled || seq !== branchReqSeq.current || !res.repo) return;
          const known = new Set([res.branch, res.defaultBranch, ...res.branches].filter(Boolean));
          const locked = res.dirty || Boolean(busyInPlaceSession(sessionsRef.current, mid, pid));
          setBranches({
            current: res.branch,
            default: res.defaultBranch,
            all: res.branches,
            inWorktrees: res.worktreeBranches,
            dirty: res.dirty,
          });
          setPlace((prev) => {
            let nextBase = prev.base;
            let nextOn = prev.on;
            if (nextBase && !known.has(nextBase)) {
              nextBase = "";
              clearBranchBase(mid, pid);
            }
            if (nextOn && (!known.has(nextOn) || ((locked || res.worktreeBranches.includes(nextOn)) && nextOn !== res.branch))) {
              nextOn = "";
              setPendingCheckoutBranch(mid, pid, "");
            }
            return nextBase === prev.base && nextOn === prev.on ? prev : { ...prev, base: nextBase, on: nextOn };
          });
        })
        .catch(() => {});
      return () => {
        cancelled = true;
      };
    },
    [effectiveMachineId, effectiveProjectId, projectPath, machineOnline],
  );
  useEffect(() => loadProjectBranches(true), [loadProjectBranches, sel.kind]);
  useEffect(() => {
    if (activeSessionId || !place.on) return;
    if ((busyInPlace || branches?.dirty) && (!branches || place.on !== branches.current)) {
      setPlace((prev) => (prev.on ? { ...prev, on: "" } : prev));
      setPendingCheckoutBranch(effectiveMachineId, effectiveProjectId, "");
    }
  }, [activeSessionId, busyInPlace, branches, place.on, effectiveMachineId, effectiveProjectId]);

  // The page's machine can be reached now: this Mac reaches the relay, and the machine is online and answers.
  const reachable = !targetMachine || targetMachine.local || (st.status?.relayConnected === true && targetMachine.online && !targetMachine.unreachable);

  // Load providers for target machine & project. For an existing remote session whose tunnel is still cold,
  // show remembered providers immediately and yield the first tunnel RTT / Yamux window to GetSession + SubscribeSession.
  const isNewSession = !activeSessionId;
  const remoteExistingSession = Boolean(activeSessionId && targetMachine && !targetMachine.local);
  const providerProjectId = effectiveProjectId === SCRATCH_PROJECT ? "" : effectiveProjectId;
  const agentsStamp = useMemo(
    () =>
      (targetMachine?.status?.agents ?? [])
        .map(
          (a) =>
            `${a.name}:${a.available ? 1 : 0}:${a.loggedIn ? 1 : 0}:${a.disabled ? 1 : 0}:${a.version}:${a.modelsState}:${a.defaults?.model ?? ""}:${a.defaults?.effort ?? ""}:${a.own?.model ?? ""}:${a.own?.effort ?? ""}:${a.models.map((m) => `${m.id}=${m.efforts.join("/")}`).join(",")}`,
        )
        .join("|"),
    [targetMachine?.status?.agents],
  );
  const providerKey = `${effectiveMachineId}\0${providerProjectId}\0${agentsStamp}`;
  const providerFetchRef = useRef<{ key: string; at: number }>({ key: "", at: 0 });
  useEffect(() => {
    // Another owner's machine lists its agents only to a collaborator, by session (below).
    if (!effectiveMachineId || observing) return;
    if (!isNewSession && providers.length > 0 && !providersStale && providerFetchRef.current.key === providerKey && Date.now() - providerFetchRef.current.at < 30_000) {
      return;
    }
    let cancelled = false;
    let timer: ReturnType<typeof setTimeout> | undefined;
    const applyProviders = (res: ReturnType<typeof lastProviders>, stale: boolean) => {
      if (cancelled || !res) return;
      setProvidersStale(stale);
      setProvidersMachineId(effectiveMachineId);
      setProviders(res.providers);
      if (res.maxRuntimeMode !== RuntimeMode.UNSPECIFIED) {
        setMaxCeiling(res.maxRuntimeMode);
      }
      if (activeSessionId) return; // an existing session keeps its own (from GetSession)
      const herMode = herProviderPermissionMode(res.providers);
      if (!userPickedHerModeRef.current && herMode !== undefined) {
        setModelSel((curSel) => {
          if (curSel.instanceId === HER) setRuntimeMode(herMode);
          return curSel;
        });
      }
      // To Her: the model chosen on this page, else the last Her model chosen on this machine, else Her's default.
      const pr = findProject(effectiveMachineId, effectiveProjectId);
      setModelSel((prev) =>
        prev.instanceId === HER
          ? herSelection(res.providers, effectiveMachineId, prev)
          : agentSelection(res.providers, effectiveMachineId, effectiveProjectId, pr?.agents ?? [], prev, pendingAgentRef.current) ??
            create(ModelSelectionSchema, { instanceId: "", model: "", options: {} }),
      );
    };
    const fetchNow = () => {
      sessionApi
        .listProviders({ machineId: effectiveMachineId, projectId: providerProjectId })
        .then((res) => {
          if (cancelled) return;
          providerFetchRef.current = { key: providerKey, at: Date.now() };
          keepProviders(effectiveMachineId, res);
          applyProviders(res, false);
        })
        .catch(() => {
          if (cancelled) return;
          providerFetchRef.current = { key: "", at: 0 };
          const last = lastProviders(effectiveMachineId);
          if (last) applyProviders(last, true);
        });
    };
    if (remoteExistingSession && !following) {
      const last = lastProviders(effectiveMachineId);
      if (last && providerFetchRef.current.key !== providerKey) {
        applyProviders(last, true);
      }
      if (reachable) {
        timer = setTimeout(fetchNow, 1500);
      }
    } else {
      fetchNow();
    }
    return () => {
      cancelled = true;
      clearTimeout(timer);
    };
  }, [effectiveMachineId, effectiveProjectId, activeSessionId, isNewSession, remoteExistingSession, following, reachable, agentsStamp, observing]);
  // A collaborator picks from the agents and models the session's machine allows it, without its accounts or settings (§3.3).
  const sharedOnline = shared?.online === true;
  useEffect(() => {
    if (!collab || !activeSessionId || !sharedOnline) return;
    let live = true;
    local.listSessionModels({ sessionId: activeSessionId }).then(
      (r) =>
        live &&
        setProviders(
          r.agents.map((a) =>
            create(ProviderInstanceSchema, { instanceId: a.instanceId, driver: a.driver, acpFlavor: a.acpFlavor, displayName: a.displayName, models: a.models, enabled: true, installed: true }),
          ),
        ),
      () => {},
    );
    return () => {
      live = false;
    };
  }, [collab, activeSessionId, sharedOnline]);

  useEffect(() => {
    if (activeSessionId || who !== "her" || !effectiveMachineId) return;
    const live = peekHerMode(effectiveMachineId).mode;
    if (live) {
      const m = runtimeModeFromHerPermission(live);
      if (m !== undefined && !userPickedHerModeRef.current) setRuntimeMode(m);
      return;
    }
    const probed = herProviderPermissionMode(providers);
    if (probed !== undefined) {
      if (!userPickedHerModeRef.current) setRuntimeMode(probed);
      return;
    }
    let cancelled = false;
    local
      .getHerConversation({ machineId: effectiveMachineId })
      .then((r) => {
        if (cancelled || userPickedHerModeRef.current) return;
        const m = runtimeModeFromHerPermission(keptFrom(r)?.view?.info.permission_mode);
        if (m !== undefined) setRuntimeMode(m);
      })
      .catch(() => {});
    return () => {
      cancelled = true;
    };
  }, [activeSessionId, who, effectiveMachineId, providers]);

  const projectionRef = useRef<SessionProjection | null>(projection);
  projectionRef.current = projection?.session?.sessionId === activeSessionId ? projection : (activeSessionId ? keptProjections.get(activeSessionId) ?? null : null);
  const listedSeqRef = useRef<bigint>(0n);
  listedSeqRef.current = listedSession?.progress?.lastEventSeq ?? 0n;
  const worldCurrentRef = useRef(false);
  worldCurrentRef.current = Boolean(st.sessionsLoaded && reachable);
  const reachableRef = useRef(reachable);
  reachableRef.current = reachable;
  const wakeRetryRef = useRef<(() => void) | null>(null);
  const loadingEarlierRef = useRef(false);
  const earlierBlockedOfflineRef = useRef(false);

  useEffect(() => {
    if (reachable) {
      earlierBlockedOfflineRef.current = false;
      wakeRetryRef.current?.();
    }
  }, [reachable]);

  // Two-phase session loading aligned with iOS SessionPage.followSession:
  //   1. Render local SQLite cache in ~0ms via GetSession(cachedOnly, compact, itemLimit).
  //   2. Skip remote GetSession when local state already matches listedSession.lastEventSeq;
  //      otherwise fetch only the compacted tail page, merge it, and subscribe incrementally.
  useEffect(() => {
    loadingEarlierRef.current = false;
    earlierBlockedOfflineRef.current = false;
    const initial = activeSessionId ? keptProjections.get(activeSessionId) ?? null : null;
    projectionRef.current = initial;
    setProjection(initial);
    if (!activeSessionId) {
      return;
    }
    const applySessionConfig = (s: SessionProjection["session"]) => {
      if (!s) return;
      if (s.modelSelection) setModelSel(s.modelSelection);
      if (s.runtimeMode) setRuntimeMode(s.runtimeMode);
      if (s.interactionMode) setInteractionMode(s.interactionMode);
      if (s.maxRuntimeMode) setMaxCeiling(s.maxRuntimeMode);
    };
    let applied = false;
    if (initial?.session) {
      applied = true;
      applySessionConfig(initial.session);
    }
    let seeded = initial?.items.some((it) => it.itemId === "starting") ?? false;
    const ctl = new AbortController();
    const waitRetry = (ms: number) =>
      new Promise<void>((resolve) => {
        const done = () => {
          clearTimeout(timer);
          if (wakeRetryRef.current === done) wakeRetryRef.current = null;
          resolve();
        };
        const timer = setTimeout(done, ms);
        wakeRetryRef.current = done;
        ctl.signal.addEventListener("abort", done, { once: true });
      });

    (async () => {
      if (!initial) {
        try {
          const cached = await sessionApi.getSession(
            { sessionId: activeSessionId, cachedOnly: true, compact: true, itemLimit: PAGE_ITEM_LIMIT },
            { signal: ctl.signal },
          );
          if (!ctl.signal.aborted && cached.projection && (cached.projection.session || cached.projection.items.length > 0)) {
            const shaped = cached.hasEarlierItems && !cached.projection.hasEarlierItems
              ? create(SessionProjectionSchema, { ...cached.projection, hasEarlierItems: true })
              : cached.projection;
            if (!applied && shaped.session) {
              applied = true;
              applySessionConfig(shaped.session);
            }
            projectionRef.current = shaped;
            rememberProjection(activeSessionId, shaped);
            setProjection(shaped);
          }
        } catch {
          // Local cache miss or aborted; Phase 2 handles live fetch.
        }
      }

      let failures = 0;
      while (!ctl.signal.aborted) {
        let opened: ReturnType<typeof setTimeout> | undefined;
        let open = false;
        try {
          const curProj = projectionRef.current;
          const curSeq = curProj?.session?.progress?.lastEventSeq ?? 0n;
          const targetSeq = listedSeqRef.current;
          const hasStaleStream = curProj?.items.some((it) => it.streaming) ?? false;
          const needsSnapshot =
            !curProj ||
            curProj.items.length === 0 ||
            failures > 0 ||
            seeded ||
            !worldCurrentRef.current ||
            targetSeq > curSeq ||
            hasStaleStream;

          if (needsSnapshot) {
            const init = await sessionApi.getSession(
              { sessionId: activeSessionId, compact: true, itemLimit: PAGE_ITEM_LIMIT },
              { signal: ctl.signal },
            );
            const incoming = init.projection
              ? (init.hasEarlierItems && !init.projection.hasEarlierItems
                  ? create(SessionProjectionSchema, { ...init.projection, hasEarlierItems: true })
                  : init.projection)
              : undefined;
            if (!applied && incoming?.session) {
              applied = true;
              applySessionConfig(incoming.session);
            }
            if (!init.fromCache && incoming) {
              const latestCur = projectionRef.current;
              let nextProj: SessionProjection;
              if (incoming.items.length === 0 && latestCur && latestCur.items.length > 0) {
                nextProj = create(SessionProjectionSchema, {
                  ...latestCur,
                  session: incoming.session ?? latestCur.session,
                  proposals: incoming.proposals,
                });
              } else {
                seeded = false;
                nextProj = mergeSessionProjectionPage(latestCur, incoming, 0n).projection;
              }
              projectionRef.current = nextProj;
              rememberProjection(activeSessionId, nextProj);
              setProjection(nextProj);
              setFollowing(true);
              failures = 0;
            } else {
              if (incoming && (!projectionRef.current || (projectionRef.current.items.length === 0 && incoming.items.length > 0))) {
                projectionRef.current = incoming;
                rememberProjection(activeSessionId, incoming);
                setProjection(incoming);
              }
              throw new Error("cached");
            }
          }
          if (seeded) {
            throw new Error("seeded");
          }
          const afterProj = projectionRef.current;
          const afterSeq = afterProj?.items.length ? (afterProj.session?.progress?.lastEventSeq ?? 0n) : 0n;
          opened = setTimeout(() => {
            open = true;
          }, 1000);
          // Deltas wait for their window; any other event goes in at once, with the deltas before it.
          let batch: SessionEvent[] = [];
          let flushTimer: ReturnType<typeof setTimeout> | undefined;
          const flush = () => {
            clearTimeout(flushTimer);
            flushTimer = undefined;
            const evs = batch;
            batch = [];
            if (evs.length === 0 || ctl.signal.aborted) return;
            setProjection((prev) => {
              const next = evs.reduce<SessionProjection | null>(applySessionEvent, prev);
              projectionRef.current = next;
              if (next) rememberProjection(activeSessionId, next);
              return next;
            });
          };
          try {
            for await (const ev of sessionApi.subscribeSession(
              { sessionId: activeSessionId, afterSeq },
              { signal: ctl.signal },
            )) {
              setFollowing(true);
              open = true;
              batch.push(ev);
              if (ev.type === "item.delta") flushTimer ??= setTimeout(flush, DELTA_BATCH_MS);
              else flush();
              if (ev.session?.interactionMode) setInteractionMode(ev.session.interactionMode);
            }
          } finally {
            // What had arrived before the stream ended is the page's, before the next snapshot is read.
            flush();
          }
        } catch (e) {
          if (e instanceof ConnectError && e.code === Code.NotFound) {
            forgetSessionDraft(activeSessionId);
            if (!ctl.signal.aborted) st.leaveSession(activeSessionId);
            return;
          }
          // Ended, or the machine can't be reached: tried again below.
        }
        clearTimeout(opened);
        setFollowing(false);
        if (open) failures = 0;
        if (ctl.signal.aborted) return;
        failures++;
        await waitRetry(Math.min(30_000, 1000 * 2 ** Math.min(5, failures - 1)));
      }
    })();
    return () => {
      wakeRetryRef.current = null;
      ctl.abort();
      setFollowing(false);
    };
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [activeSessionId]);

  const handleReachTop = useCallback(() => {
    if (!activeSessionId || loadingEarlierRef.current || earlierBlockedOfflineRef.current) return;
    const cur = projectionRef.current;
    if (!cur || cur.session?.sessionId !== activeSessionId || !cur.hasEarlierItems) return;
    const firstSeq = cur.items[0]?.seq ?? 0n;
    if (firstSeq <= 0n) return;
    const targetSessionId = activeSessionId;
    loadingEarlierRef.current = true;
    sessionApi
      .getSession({ sessionId: targetSessionId, compact: true, itemLimit: PAGE_ITEM_LIMIT, beforeItemSeq: firstSeq })
      .then((res) => {
        if (projectionRef.current?.session?.sessionId !== targetSessionId) return;
        const incoming = res.projection
          ? (res.hasEarlierItems && !res.projection.hasEarlierItems
              ? create(SessionProjectionSchema, { ...res.projection, hasEarlierItems: true })
              : res.projection)
          : undefined;
        if (!incoming || (res.fromCache && incoming.items.length === 0)) {
          earlierBlockedOfflineRef.current = true;
          return;
        }
        setProjection((prev) => {
          const base = prev?.session?.sessionId === targetSessionId ? prev : projectionRef.current;
          if (!base) return prev;
          const merged = mergeSessionProjectionPage(base, incoming, firstSeq).projection;
          projectionRef.current = merged;
          rememberProjection(targetSessionId, merged);
          return merged;
        });
      })
      .catch(() => {
        if (!reachableRef.current) {
          earlierBlockedOfflineRef.current = true;
        }
      })
      .finally(() => {
        loadingEarlierRef.current = false;
      });
  }, [activeSessionId]);

  const activeProjection = activeSessionId
    ? (projection?.session?.sessionId === activeSessionId ? projection : keptProjections.get(activeSessionId) ?? null)
    : null;
  // A message being edited that no longer waits (sent, declined or withdrawn elsewhere), or another session: no longer edited.
  const editedWaits = Boolean(editingProposal && activeProjection?.proposals.some((p) => p.proposalId === editingProposal.proposalId && p.status === ProposalStatus.PENDING));
  useEffect(() => {
    if (editingProposal && (!editedWaits || editingProposal.sessionId !== activeSessionId)) setEditingProposal(null);
  }, [editingProposal, editedWaits, activeSessionId]);
  const activeInst = findProviderInstance(providers, modelSel.instanceId);
  // Agents keeping conversations of their own on the machine, whichever is chosen: importing them (docs/session-import.md §2.4).
  const importers = providers.filter((p) => importsFrom(p) && providerUnusable(p, []) === "");
  const importsHere = importers.length > 0 && effectiveProjectId !== SCRATCH_PROJECT;
  const importables = useImportables(effectiveMachineId, importers.map((p) => p.instanceId), isNewSession && importsHere, effectiveProjectId);
  const clampedMode = clampRuntimeMode(runtimeMode, maxCeiling);
  const queuedRuns = useMemo(() => queuedRunsOf(activeProjection), [activeProjection]);
  const pendingReq = useMemo(() => pendingRequestOf(activeProjection), [activeProjection]);
  const allBgTasks = useMemo(() => backgroundTasksOf(activeProjection), [activeProjection]);
  const activeBgTasks = useMemo(() => activeBackgroundTasksOf(activeProjection), [activeProjection]);
  const running =
    isSessionRunningOrWaiting(currentSession) &&
    (currentSession?.status !== SessionStatus.WAITING_INPUT || currentSession.activeRunId !== "");
  const waitingInput = currentSession?.status === SessionStatus.WAITING_INPUT;
  const activeRun = activeProjection?.runs.find((r) => r.runId === currentSession?.activeRunId);
  const runningSelection = activeRun?.modelSelection ?? currentSession?.modelSelection;
  const canLiveSteer = Boolean(
    currentSession?.status === SessionStatus.RUNNING &&
      !currentSession.pendingRequestId &&
      activeInst?.capabilities?.midTurnSteer &&
      (!runningSelection?.instanceId || equals(ModelSelectionSchema, modelSel, runningSelection)),
  );

  // Shift+Cmd/Ctrl+E cycles how hard it thinks.
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (paneActive.current && (e.metaKey || e.ctrlKey) && e.shiftKey && e.key.toLowerCase() === "e") {
        e.preventDefault();
        setModelSel((prev) => {
          const next = cycleReasoningSelection(providers, prev);
          if (activeSessionId) {
            sessionApi.updateSession({ sessionId: activeSessionId, modelSelection: next }).catch(() => {});
          } else if (effectiveMachineId) {
            const level = reasoningOf(providers, next)?.value;
            if (next.instanceId === HER) {
              const her = providers.find((p) => p.instanceId === HER);
              if (her && isDefaultHerSelection(her, next)) forgetHer(effectiveMachineId);
              else rememberHer(effectiveMachineId, next);
            } else if (next.instanceId) {
              rememberSelection(effectiveMachineId, effectiveProjectId, next, level);
            }
          }
          return next;
        });
      }
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, [providers, activeSessionId, effectiveMachineId, effectiveProjectId, paneActive]);

  const liveConfigRef = useRef({
    activeSessionId,
    modelSel,
    runtimeMode,
    interactionMode,
    spoken,
    turnCount: activeProjection?.session?.progress?.turnCount ?? 0,
    runCount: activeProjection?.runs.length ?? 0,
  });
  liveConfigRef.current = {
    activeSessionId,
    modelSel,
    runtimeMode,
    interactionMode,
    spoken,
    turnCount: activeProjection?.session?.progress?.turnCount ?? 0,
    runCount: activeProjection?.runs.length ?? 0,
  };

  const applyConfigUpdate = async (patch: {
    sel?: ModelSelection;
    rm?: RuntimeMode;
    im?: InteractionMode;
    explicitEffort?: string;
  }): Promise<boolean> => {
    const prevSel = modelSel;
    const prevRm = runtimeMode;
    const prevIm = interactionMode;
    const nextSel = patch.sel ?? modelSel;
    const nextRm = patch.rm ?? runtimeMode;
    const nextIm = patch.im ?? interactionMode;
    if (patch.sel) {
      if (!activeSessionId) pendingAgentRef.current = patch.sel.instanceId !== HER ? patch.sel.instanceId : undefined;
      setModelSel(patch.sel);
      if (!activeSessionId && patch.sel.instanceId === HER) {
        userPickedWhoRef.current = true;
        rememberWho("her");
        markHerSwitchHintSeen();
        setHerTipVisible(false);
        if (effectiveMachineId) {
          const her = providers.find((p) => p.instanceId === HER);
          if (her && isDefaultHerSelection(her, patch.sel)) forgetHer(effectiveMachineId);
          else rememberHer(effectiveMachineId, patch.sel);
        }
      } else if (!activeSessionId && patch.sel.instanceId && effectiveMachineId) {
        userPickedWhoRef.current = true;
        rememberWho("agent");
        rememberSelection(effectiveMachineId, effectiveProjectId, patch.sel, patch.explicitEffort);
      }
    }
    if (patch.rm !== undefined) {
      setRuntimeMode(patch.rm);
      if (!activeSessionId && who === "her" && effectiveMachineId) {
        userPickedHerModeRef.current = true;
        const herMode = herPermissionFromRuntimeMode(patch.rm);
        if (herMode) {
          noteHerMode(effectiveMachineId, herMode);
          const mid = effectiveMachineId;
          const botId = peekHerMode(mid).botId ?? "";
          const job = herModeSyncRef.current
            .catch(() => {})
            .then(() => local.setHerAssistantMode({ machineId: mid, botId, permissionMode: herMode }));
          herModeSyncRef.current = job.catch(() => {});
          job.catch((e) => st.show(errorText(e)));
        }
      } else if (effectiveMachineId && (!activeSessionId || !isHerSession)) {
        rememberMode(effectiveMachineId, effectiveProjectId, patch.rm, undefined, !activeSessionId);
      } else if (activeSessionId && isHerSession && effectiveMachineId) {
        const herMode = herPermissionFromRuntimeMode(patch.rm);
        if (herMode) noteHerMode(effectiveMachineId, herMode);
      }
    }
    if (patch.im) setInteractionMode(patch.im);
    if (activeSessionId) {
      const targetSessionId = activeSessionId;
      try {
        const res = await sessionApi.updateSession({
          sessionId: targetSessionId,
          modelSelection: nextSel,
          runtimeMode: nextRm,
          interactionMode: nextIm,
        });
        if (res.session && liveConfigRef.current.activeSessionId === targetSessionId) {
          setProjection((p) => (p ? { ...p, session: res.session } : p));
        }
        return true;
      } catch (e) {
        if (liveConfigRef.current.activeSessionId === targetSessionId) {
          if (patch.sel && equals(ModelSelectionSchema, liveConfigRef.current.modelSel, patch.sel)) setModelSel(prevSel);
          if (patch.rm !== undefined && liveConfigRef.current.runtimeMode === patch.rm) setRuntimeMode(prevRm);
          if (patch.im && liveConfigRef.current.interactionMode === patch.im) setInteractionMode(prevIm);
        }
        st.show(errorText(e));
        return false;
      }
    }
    return true;
  };
  const applyConfigUpdateRef = useRef(applyConfigUpdate);
  applyConfigUpdateRef.current = applyConfigUpdate;

  // Messages to a session go out one after another, in the order sent: the box is free at once, and an
  // Enter while the last one is still on its way to the machine is not lost.
  const pdf = usePdfWorkspace(activeSessionId ?? "", effectiveMachineId);
  const sends = useRef<Promise<unknown>>(Promise.resolve());
  const withRegions = async (sent: typeof attachments, parts: PdfPart[]) => {
    const files = [...sent];
    for (const part of parts) {
      if (!part.png) continue;
      const data = Uint8Array.from(atob(part.png), c => c.charCodeAt(0));
      const { attachment } = await sessionApi.uploadBlob({ machineId: effectiveMachineId, name: "pdf-region-" + files.length + ".png", mimeType: "image/png", data });
      if (!attachment) throw new Error("PDF image upload failed");
      keepAttachmentBlob(attachment.blobSha256, data, attachment.mimeType, attachment.name);
      files.push(attachment);
    }
    return files;
  };
  // Sends one message into a running session, after any still on its way; a failure is thrown for the caller to report.
  const dispatchToSession = async (
    targetSessionId: string,
    text: string,
    sent: typeof attachments,
    sentQuotes: Quote[],
    explicitIntent?: DispatchIntent,
    parts: PdfPart[] = [],
  ) => {
    setSpoken((n) => n + 1);
    // AUTO tries live steering on the machine and queues if the active provider cannot accept it.
    const defaultIntent = !machineOnline || (running && !waitingInput && !canLiveSteer)
      ? DispatchIntent.QUEUE
      : DispatchIntent.AUTO;
    const req = {
      sessionId: targetSessionId,
      text,
      attachments: sent,
      quotes: sentQuotes.map((q) => ({ itemId: q.ref, own: q.own, text: q.text, partial: q.partial, note: q.note ?? "", mark: q.mark === true })),
      intent: explicitIntent ?? defaultIntent,
      modelSelection: modelSel.instanceId ? modelSel : undefined,
      // The permission mode is the owner's: a collaborator's message runs with the session's.
      runtimeMode: collab ? RuntimeMode.UNSPECIFIED : clampedMode,
      interactionMode,
      locale: language(),
    };
    const job = sends.current.then(async () => {
      const attachments = await withRegions(sent, parts);
      return sessionApi.dispatchMessage({ ...req, attachments });
    });
    sends.current = job.catch(() => {});
    setDispatching((n) => n + 1);
    try {
      const res = await job;
      if (res.queuedOffline) {
        setProjection((prev) => {
          const base = prev ?? create(SessionProjectionSchema, {});
          const runs = res.run && !base.runs.some((r) => r.runId === res.run!.runId) ? [...base.runs, res.run] : base.runs;
          const next = create(SessionProjectionSchema, { ...base, session: res.session ?? base.session, runs });
          rememberProjection(targetSessionId, next);
          return next;
        });
      }
    } finally {
      setDispatching((n) => Math.max(0, n - 1));
    }
  };

  // The branch popover's delivery actions: the agent gets the text as an ordinary message; the draft stays as it is.
  const askAgent = (text: string) => {
    if (!activeSessionId) return;
    const targetSessionId = activeSessionId;
    if (isMigrationActivePhase(st.migrations[targetSessionId]?.phase)) {
      st.queueMigrationPrompt(targetSessionId, text);
      return;
    }
    dispatchToSession(targetSessionId, text, [], []).catch((e) => st.show(errorText(e)));
  };

  const submitMessage = async (explicitIntent?: DispatchIntent) => {
    const text = prompt.trim();
    const sentQuotes = activeSessionId ? (quotesBy[activeSessionId] ?? []) : [];
    if (!text && attachments.length === 0 && !pdf.parts.length && !sendsAlone(sentQuotes)) return;
    if (activeSessionId && editingProposal) {
      // Saved as the next version of the same waiting message, where it was (§3.3).
      const p = editingProposal;
      const key = sessionDraftKey(activeSessionId);
      setProposalBusy(p.proposalId);
      try {
        await sessionApi.updateProposal({
          sessionId: activeSessionId,
          proposalId: p.proposalId,
          revision: p.revision,
          change: {
            case: "edit",
            value: {
              text: withPdf(text, pdf.parts, undefined, attachments.filter(isImageAttachment).length),
              attachments: await withRegions(attachments, pdf.parts),
              quotes: sentQuotes.map((q) => ({ itemId: q.ref, own: q.own, text: q.text, partial: q.partial, note: q.note ?? "", mark: q.mark === true })),
            },
          },
        });
        pdf.update([]);
        clearDraft(key);
        setQuotesBy((m) => ({ ...m, [activeSessionId]: [] }));
        setEditingProposal(null);
      } catch (e) {
        st.show(errorText(e));
      } finally {
        setProposalBusy("");
      }
      return;
    }
    // A side question goes at once, whatever the session is doing.
    const aside = activeSessionId && hasSide ? sideCommand(text) : null;
    if (activeSessionId && aside !== null) {
      if (!openSide()) return;
      const key = sessionDraftKey(activeSessionId);
      const q = { text: aside, attachments, quotes: sentQuotes.filter((x) => !x.side) };
      setSlashOpenKey(null);
      clearDraft(key);
      setQuotesBy((m) => ({ ...m, [activeSessionId]: [] }));
      if (!aside && attachments.length === 0) return setSideQuotes(activeSessionId, q.quotes);
      askSide(activeSessionId, currentSession?.sideChat?.sessionId ?? "", { ...q, text: aside || ts("side.explain") }).catch((e) => {
        st.show(errorText(e));
        restoreDraft(sideDraftKey(activeSessionId), { text: aside, attachments: q.attachments });
        setSideQuotes(activeSessionId, q.quotes);
      });
      return;
    }
    if (activeSessionId) {
      const liveMig = st.migrations[activeSessionId];
      if (isMigrationActivePhase(liveMig?.phase) && text) {
        clearDraft(sessionDraftKey(activeSessionId));
        setSlashOpenKey(null);
        st.queueMigrationPrompt(activeSessionId, text);
        return;
      }
      if (text === "/rewind" && attachments.length === 0 && canRewindOrFork && rewindTurnChoices.length > 0) {
        clearDraft(sessionDraftKey(activeSessionId));
        setSlashOpenKey(null);
        const latest = rewindTurnChoices[0]!;
        openRewindSheet(latest.turn, latest.text, latest.attachments, rewindTurnChoices);
        return;
      }
      const targetSessionId = activeSessionId;
      const targetKey = sessionDraftKey(targetSessionId);
      const sent = attachments;
      const parts = pdf.parts;
      const viewing = /^[!/]/.test(text) ? undefined : pdf.viewing();
      pdf.update([]);
      clearDraft(targetKey);
      setQuotesBy((m) => ({ ...m, [targetSessionId]: [] }));
      setSlashOpenKey(null);
      try {
        const message = withPdf(text, parts, viewing, sent.filter(isImageAttachment).length);
        await dispatchToSession(targetSessionId, message, sent, sentQuotes, explicitIntent, parts);
      } catch (e) {
        st.show(errorText(e));
        restoreDraft(targetKey, { text, attachments: sent });
        parts.forEach(pdf.add);
        setQuotesBy((m) => ({ ...m, [targetSessionId]: (m[targetSessionId] ?? []).reduce(addQuote, sentQuotes) }));
      }
      return;
    }
    const sent = attachments;
    const req = {
      machineId: effectiveMachineId,
      projectId,
      modelSelection: modelSel.instanceId ? modelSel : undefined,
      runtimeMode: clampedMode,
      interactionMode,
      workspace: create(
        WorkspaceStrategySchema,
        groupProject
          ? place.worktree
            ? { mode: Workspace.WORKTREE, baseRef: place.base, fromRemote: place.fromRemote }
            : { mode: Workspace.IN_PLACE }
          : workspaceFor(projectId === SCRATCH_PROJECT ? undefined : place, branches, Boolean(busyInPlace || branches?.dirty)),
      ),
      memberProjectIds: groupProject && groupCanPick ? groupRepos : [],
      initialPrompt: text,
      attachments: sent,
      commandId: crypto.randomUUID(),
      locale: language(),
    };
    clearDraft(NEW_SESSION_DRAFT);
    setSlashOpenKey(null);
    void begin({ req, files: sent, at: new Date() });
  };

  // Starts the session: once its machine answers (or the core keeps it for a machine offline), its page opens with the
  // message already in it; refused, the message stays with why. The same command id each time, so a retry after an
  // answer lost on the way makes no second session.
  const begin = async (start: Starting) => {
    setStarting(start);
    setBusySend(true);
    const began = Date.now();
    try {
      if (start.req.modelSelection?.instanceId === HER) {
        await herModeSyncRef.current;
      }
      const res = await sessionApi.startSession(start.req);
      // An agent's choices are kept for the next session; Her's stay hers (rememberWho).
      if (start.req.modelSelection?.instanceId === HER) {
        rememberWho("her");
        markHerSwitchHintSeen();
      } else {
        if (herTipShownVisitRef.current) recordHerSwitchHintIgnoredSend();
        const mid = start.req.machineId ?? "";
        const pid = start.req.projectId ?? "";
        const pr = findProject(mid, pid);
        const canWorktree = Boolean(pr?.repo || pr?.workspace === Workspace.WORKTREE);
        const isWt = start.req.workspace?.mode === Workspace.WORKTREE;
        clearPendingCheckoutBranch(mid, pid);
        rememberWho("agent");
        remember(mid, {
          projectId: pid,
          sel: modelSel,
          mode: clampedMode,
          worktree: canWorktree ? isWt : undefined,
          base: canWorktree && isWt ? place.base : undefined,
          fromRemote: canWorktree && isWt ? place.fromRemote : undefined,
        });
      }
      // "Sending…", once shown (at 400 ms), stays half a second.
      const took = Date.now() - began;
      if (took > 400 && took < 900) await new Promise((r) => setTimeout(r, 900 - took));
      if (res.session) {
        rememberProjection(res.session.sessionId, startedProjection(res, start));
        if (start.req.commandId) {
          moveDraft(`starting:${start.req.commandId}`, sessionDraftKey(res.session.sessionId));
        }
        st.openMade(null, res.session.sessionId);
      }
      setStarting(null);
    } catch (e) {
      setStarting((cur) => (cur?.req.commandId === start.req.commandId ? { ...start, refused: errorText(e) } : cur));
    } finally {
      setBusySend(false);
    }
  };
  const editStart = () => {
    if (!starting) return;
    restoreDraft(NEW_SESSION_DRAFT, { text: starting.req.initialPrompt ?? "", attachments: starting.files });
    if (starting.req.commandId) {
      moveDraft(`starting:${starting.req.commandId}`, NEW_SESSION_DRAFT);
    }
    setStarting(null);
  };

  const handleStop = async () => {
    if (!activeSessionId || !currentSession) return;
    const force = stopRequestedRun === currentSession.activeRunId && currentSession.activeRunId !== "";
    setStopRequestedRun(currentSession.activeRunId);
    await st.run(
      () => sessionApi.interruptSession({ sessionId: activeSessionId, force }),
      ts("actions.interrupted", { title: displayTitle(currentSession) }),
    );
  };

  const handleStopBackgroundTask = async (taskId = "") => {
    if (!activeSessionId) return;
    try {
      const res = await sessionApi.stopBackgroundTask({ sessionId: activeSessionId, taskId });
      setProjection((prev) => {
        if (!prev) return prev;
        const stoppedById = new Map(res.stoppedTasks.map((t) => [t.taskId, t]));
        const stoppedItems = new Set(res.stoppedTasks.map((t) => t.itemId).filter(Boolean));
        const mergedTasks = prev.backgroundTasks.map((t) => {
          const hit = stoppedById.get(t.taskId);
          if (hit) {
            stoppedById.delete(t.taskId);
            return hit;
          }
          return t;
        });
        for (const t of stoppedById.values()) mergedTasks.push(t);
        const mergedItems = stoppedItems.size > 0
          ? prev.items.map((it) => (stoppedItems.has(it.itemId) && it.status === "running" ? { ...it, streaming: false, status: "interrupted" } : it))
          : prev.items;
        const next = create(SessionProjectionSchema, {
          ...prev,
          session: res.session ?? prev.session,
          backgroundTasks: mergedTasks,
          items: mergedItems,
        });
        rememberProjection(activeSessionId, next);
        return next;
      });
    } catch (e) {
      st.show(errorText(e));
    }
  };

  const handleAttachFiles = async (files: File[], targetKey = draftKey) => {
    const targetMachineId = effectiveMachineId;
    for (const f of files) {
      try {
        const buf = new Uint8Array(await f.arrayBuffer());
        const up = await sessionApi.uploadBlob({
          machineId: targetMachineId,
          name: f.name,
          mimeType: f.type || "application/octet-stream",
          data: buf,
        });
        // The same file twice (pasted again, say) is attached once.
        const att = up.attachment;
        if (att) {
          keepAttachmentBlob(att.blobSha256, buf, f.type || att.mimeType, att.name || f.name);
          addDraftAttachment(targetKey, att);
        }
      } catch (e) {
        st.show(errorText(e));
      }
    }
  };

  // What runs where and with what (Composer.tsx): the model and how hard it thinks in the box; a new session's
  // working copy and branch over it (for a repository).
  const projectsHere = [...st.projects.filter((p) => p.machineId !== effectiveMachineId), ...projectsOn(effectiveMachineId).list];
  const project = projectsHere.find((p) => p.machineId === effectiveMachineId && p.projectId === effectiveProjectId);
  // A new project group session (docs/project-groups.md §3.4): the repositories it takes (the group's default ones
  // until changed, for this session only), and the branches any of them has. In its root only where it has one.
  const groupProject = !activeSessionId && isProjectGroup(project) ? project : undefined;
  const groupCanInPlace = !!groupProject?.path && machineCan(targetMachine, "project_group_in_place");
  const groupCanPick = !!groupProject && machineCan(targetMachine, "project_group_subset");
  const groupKey = groupProject ? `${effectiveMachineId}/${groupProject.projectId}/${groupProject.members.map((m) => m.projectId + (m.offByDefault ? "-" : "")).join(",")}` : "";
  const [groupRepos, setGroupRepos] = useState<string[]>([]);
  const [groupBranchList, setGroupBranchList] = useState<GroupBranch[]>();
  useEffect(() => setGroupRepos(groupProject ? groupDefaultMembers(groupProject) : []), [groupKey]); // eslint-disable-line react-hooks/exhaustive-deps -- reset only when the group (or its defaults) changes
  const groupTaken = groupCanPick ? groupRepos : groupProject ? groupDefaultMembers(groupProject) : [];
  const loadGroupBranches = useCallback(() => {
    if (!groupProject || !machineOnline || groupTaken.length === 0) return setGroupBranchList(undefined);
    let gone = false;
    const mid = effectiveMachineId;
    void Promise.all(
      groupTaken.map((id) => {
        const path = projectsHere.find((p) => p.machineId === mid && p.projectId === id)?.path;
        if (!path) return { projectId: id, branches: [] as string[] };
        return local.listMachineFolders({ machineId: mid, path }).then(
          (r) => ({ projectId: id, branches: r.repo ? [r.branch, r.defaultBranch, ...r.branches].filter(Boolean) : [] }),
          () => ({ projectId: id, branches: [] as string[] }),
        );
      }),
    ).then((list) => !gone && setGroupBranchList(groupBranches(list)));
    return () => {
      gone = true;
    };
  }, [groupKey, groupTaken.join(","), machineOnline]); // eslint-disable-line react-hooks/exhaustive-deps -- the group and the repositories taken, by value
  useEffect(() => loadGroupBranches(), [loadGroupBranches]);
  useEffect(() => {
    if (activeSessionId || !project) return;
    const want = isProjectGroup(project) && !(project.path && machineCan(targetMachine, "project_group_in_place")) ? true : projectWorktree(project, rememberedWorktree(effectiveMachineId, effectiveProjectId));
    setPlace((prev) => (prev.worktree === want ? prev : { ...prev, worktree: want }));
  }, [activeSessionId, effectiveMachineId, effectiveProjectId, project?.repo, project?.workspace]);
  const handlePlace = (next: Place) => {
    if (next.worktree !== place.worktree) {
      rememberWorktree(effectiveMachineId, effectiveProjectId, next.worktree);
    }
    if (next.base !== place.base || next.fromRemote !== place.fromRemote) {
      rememberBranch(effectiveMachineId, effectiveProjectId, { base: next.base, fromRemote: next.fromRemote });
    }
    if (next.on !== place.on) {
      setPendingCheckoutBranch(effectiveMachineId, effectiveProjectId, next.on);
    }
    setPlace(next);
  };
  const handlePickModel = (next: ModelSelection, afterApply?: () => void, explicitEffort?: string) => {
    const fromId = activeSessionId ? crossProviderSwitchFrom(activeProjection, modelSel, next) : undefined;
    if (fromId) {
      const fromName = findProviderInstance(providers, fromId)?.displayName || fromId;
      const toName = findProviderInstance(providers, next.instanceId)?.displayName || next.instanceId;
      // Switching provider in a conversation hands its history to the other agent at the next message. Running
      // background tasks make that worth stopping for; otherwise switch at once and offer to go back.
      if (activeBgTasks.length > 0) {
        st.set({
          sheet: {
            kind: "confirm",
            safe: true,
            title: t("picker.switchProviderTitle", { to: toName }),
            message: t("picker.switchProviderBgMessage", { from: fromName, to: toName }),
            button: t("picker.switchProviderConfirm", { to: toName }),
            run: async () => {
              if (await applyConfigUpdateRef.current({ sel: next, explicitEffort })) afterApply?.();
            },
          },
        });
        return;
      }
      const switchSessionId = activeSessionId;
      const prev = modelSel;
      const switchSpoken = liveConfigRef.current.spoken;
      const switchRunCount = liveConfigRef.current.runCount;
      const switchTurnCount = liveConfigRef.current.turnCount;
      void applyConfigUpdate({ sel: next, explicitEffort }).then((ok) => {
        if (!ok || liveConfigRef.current.activeSessionId !== switchSessionId) return;
        afterApply?.();
        st.show(t("picker.switchedProvider", { from: fromName, to: toName }), () => {
          const cur = liveConfigRef.current;
          if (
            cur.activeSessionId !== switchSessionId ||
            cur.spoken !== switchSpoken ||
            cur.runCount !== switchRunCount ||
            cur.turnCount !== switchTurnCount ||
            !equals(ModelSelectionSchema, cur.modelSel, next)
          ) {
            return;
          }
          void applyConfigUpdateRef.current({ sel: prev });
        });
      });
      return;
    }
    void applyConfigUpdate({ sel: next, explicitEffort }).then((ok) => {
      if (ok) afterApply?.();
    });
  };
  const choice = { machineId: effectiveMachineId, projectId: effectiveProjectId, worktree: place.worktree, sel: modelSel, mode: clampedMode, plan: false };
  const forHer = !activeSessionId && !!herAt && who === "her";
  // Which machine the Agent presence reflects: the chosen one on Agent, else the agent machine we'd switch back to while on Her.
  const agentPreviewMachine = useMemo(
    () => (who === "agent" ? targetMachine : pickAgentMachine(st.machines, { lastMachineId: remembered().machineId })),
    [who, targetMachine, st.machines],
  );
  const agentPresence = useMemo(
    () =>
      agentPresenceOf({
        providers,
        providersKnown: Boolean(agentPreviewMachine?.machineId && providersMachineId === agentPreviewMachine.machineId),
        machineAgents: agentPreviewMachine?.status?.agents,
        activeProviderId: who === "agent" ? modelSel.instanceId : undefined,
      }),
    [providers, providersMachineId, agentPreviewMachine, who, modelSel.instanceId],
  );
  // If no machine has a ready coding agent and Her is available, auto-select Her without overwriting new-session-who.
  const hasExplicitAgentIntent = Boolean(askedProject && askedProject !== HER_SECTION) || Boolean(askedAgent && askedAgent !== HER);
  useEffect(() => {
    if (activeSessionId || starting || !machinesKnown || !herAt || who !== "agent") return;
    if (hasExplicitAgentIntent || userPickedWhoRef.current || hasRememberedWho() || Boolean(remembered().machineId)) return;
    if (askedMachine) {
      if (herAt.machineId !== askedMachine || effectiveMachineId !== askedMachine) return;
      if (!agentPresence.known || agentPresence.ready.length > 0 || agentPresence.signedOut.length > 0) return;
    } else {
      if (!allReachableAgentsKnown(st.machines, effectiveMachineId, agentPresence)) return;
      if (hasAnyReadyAgent(st.machines, effectiveMachineId, agentPresence)) return;
    }
    setMachineId(herAt.machineId);
    setProjectId(SCRATCH_PROJECT);
    setPlace({ worktree: false, base: "", on: "", fromRemote: false });
    setModelSel(herSelection(herAt.machineId === effectiveMachineId ? providers : [], herAt.machineId));
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [activeSessionId, starting, machinesKnown, herAt?.machineId, who, askedMachine, hasExplicitAgentIntent, effectiveMachineId, agentPresence, st.machines, providers]);

  const bothEmpty = !activeSessionId && !herAt && agentPresence.known && agentPresence.ready.length === 0 && agentPresence.signedOut.length === 0;
  const agentEmpty = !activeSessionId && who === "agent" && agentPresence.known && agentPresence.ready.length === 0;
  const signedOutAgentId = agentEmpty ? agentPresence.signedOut[0] : undefined;
  const newSessionMood = bothEmpty ? "empty" : who === "her" && herAt ? "her" : agentEmpty ? (signedOutAgentId ? "signedOut" : "empty") : "agent";

  // First-time Scheme B tip introducing Her switching on New Session (shows once per eligible visit, up to 3 visits or 2 ignored sends).
  useEffect(() => {
    if (activeSessionId || starting || bothEmpty || !herAt || who !== "agent" || agentEmpty) {
      setHerTipVisible(false);
      return;
    }
    if (!agentPresence.known || herTipShownVisitRef.current) return;
    if (
      !shouldShowHerSwitchHint({
        hasHer: true,
        who,
        agentKnown: agentPresence.known,
        agentEmpty,
        rememberedWho: rememberedWho(),
      })
    ) {
      return;
    }
    const timer = setTimeout(() => {
      if (herTipShownVisitRef.current) return;
      herTipShownVisitRef.current = true;
      recordHerSwitchHintShown();
      setHerTipVisible(true);
    }, 220);
    return () => clearTimeout(timer);
  }, [activeSessionId, starting, bothEmpty, herAt, who, agentEmpty, agentPresence.known]);

  const dismissHerTip = () => {
    markHerSwitchHintSeen();
    setHerTipVisible(false);
  };

  const openAgentSetup = () => window.hermesh?.openSettings(effectiveMachineId ? `env/${effectiveMachineId}/providers` : "env");
  const openAgentLogin = (agentId: string) => window.hermesh?.openSettings(effectiveMachineId ? `env/${effectiveMachineId}/providers/${agentId}` : "env");
  const openHerSetup = () => st.set({ selection: { kind: "her" } });

  const modelButtons = agentEmpty ? (
    signedOutAgentId ? (
      <button
        type="button"
        className="mb th-pickbtn pr-warn-chip"
        data-testid="launch-model-signin-chip"
        onClick={() => openAgentLogin(signedOutAgentId)}
      >
        <span className="lbl">{t("launch.signInProviderChip", { agent: codingAgentTitle(signedOutAgentId) })}</span>
        <Icon name="chevR" />
      </button>
    ) : (
      <button
        type="button"
        className="mb th-pickbtn pr-setup-chip"
        data-testid="launch-model-setup-chip"
        onClick={openAgentSetup}
      >
        <span className="lbl">{t("launch.configureProviderChip")}</span>
        <Icon name="chevR" />
      </button>
    )
  ) : (
    <ModelButtons
      providers={providersForRole(providers, forHer)}
      sel={modelSel}
      stale={providersStale}
      preferredEffort={!activeSessionId && !forHer ? rememberedEffort() : undefined}
      machineName={targetMachine?.machineName ?? effectiveMachineId}
      projectAgents={forHer ? [] : project?.agents ?? []}
      onModel={handlePickModel}
      onNotice={(text) => st.show(text)}
    />
  );
  const composerProps = {
    mode: clampedMode,
    maxCeiling,
    onMode: (rm: RuntimeMode) => applyConfigUpdate({ rm }),
    model: modelButtons,
  };
  const placeRow = !activeSessionId && who === "agent" && !agentEmpty && groupProject ? (
    <GroupPlace
      members={groupProject.members.map((m) => m.projectId)}
      repos={groupCanPick ? groupRepos : undefined}
      onRepos={setGroupRepos}
      canInPlace={groupCanInPlace}
      place={place}
      branches={groupBranchList}
      onPlace={handlePlace}
      onOpenBranches={() => loadGroupBranches()}
    />
  ) : !activeSessionId && who === "agent" && !agentEmpty && (project?.repo || project?.workspace === Workspace.WORKTREE) && (
    <ComposerPlace
      place={place}
      branches={branches}
      busySession={busyInPlace ? { title: busyInPlace.title } : undefined}
      onPlace={handlePlace}
      onOpenBranches={() => loadProjectBranches(false)}
    />
  );
  const presence = !activeSessionId && !bothEmpty ? (
    <Presence
      who={who}
      onWho={chooseWho}
      presence={agentPresence}
      hasHer={Boolean(herAt)}
      showHerTip={herTipVisible && who === "agent" && !agentEmpty && !starting}
      herTipMuted={prompt.trim().length > 0}
      onDismissHerTip={dismissHerTip}
    />
  ) : undefined;
  const machinePickerNode = <MachinePicker machines={st.machines} machineId={effectiveMachineId} rise={rise} onMachine={pickMachine} />;
  const ask = bothEmpty ? (
    <BothEmptyAsk machinePicker={machinePickerNode} onSetupAgent={openAgentSetup} onEnableHer={openHerSetup} />
  ) : who === "her" && herAt ? (
    <HerAsk
      top={presence}
      machine={herEnvs.find((m) => m.machineId === effectiveMachineId) ?? herAt}
      envs={herEnvs}
      rise={rise}
      onMachine={pickHerMachine}
    />
  ) : agentEmpty ? (
    <AgentEmptyAsk
      top={presence}
      presence={agentPresence}
      machineName={targetMachine?.machineName ?? effectiveMachineId}
      machinePicker={machinePickerNode}
      hasHer={Boolean(herAt)}
      rise={rise}
      onSetupAgent={openAgentSetup}
      onLoginAgent={openAgentLogin}
      onTryHer={() => chooseWho("her")}
      onEnableHer={openHerSetup}
    />
  ) : (
    <LaunchAsk
      top={presence}
      rise={rise}
      machines={st.machines}
      projects={projectsHere}
      projectsStale={projectsOn(effectiveMachineId).stale}
      choice={choice}
      onMachine={pickMachine}
      onProject={(pid) => selectProject(machineId, pid)}
      importFrom={
        importsHere && importables?.size
          ? (() => {
              // One entry for every agent: the sheet shows those with conversations here, or all to say none.
              const answered = importers.filter((p) => importables.has(p.instanceId));
              const some = answered.filter((p) => importables.get(p.instanceId)!.total > 0);
              return {
                count: answered.reduce((n, p) => n + waiting(importables.get(p.instanceId)), 0),
                open: () => st.set({ sheet: { kind: "importSessions", machineId: effectiveMachineId, projectId: effectiveProjectId, agents: (some.length ? some : answered).map(importAgent) } }),
              };
            })()
          : undefined
      }
      after={<ConnectionLine machine={targetMachine} linkUp={reachable} work={busySend ? { text: t("work.starting") } : undefined} delayWork />}
      onAddProject={() =>
        st.set({
          sheet: {
            kind: "addProject",
            machineId,
            then: (pid, wt) => {
              userPickedWhoRef.current = true;
              pendingAgentRef.current = undefined;
              rememberWho("agent");
              rememberTarget(machineId, pid);
              setProjectId(pid);
              setPlace({ worktree: wt, base: "", on: "", fromRemote: false });
              setRuntimeMode(rememberedMode(machineId, pid) ?? RuntimeMode.AUTO);
              const knownProviders = machineId === providersMachineId && providers.length > 0 ? providers : (lastProviders(machineId)?.providers ?? []);
              setModelSel(
                agentSelection(knownProviders, machineId, pid, []) ??
                  create(ModelSelectionSchema, { instanceId: "", model: "", options: {} }),
              );
            },
          },
        })
      }
    />
  );

  const session = useMemo(() => {
    if (!currentSession) return undefined;
    const s = clone(SessionSchema, currentSession);
    s.branch = currentSession.branch || currentSession.workspaceStrategy?.branch || "";
    return s;
  }, [currentSession]);
  // While split, the place at the right is the window's, and the one that has it is chosen there (split/useSide.ts).
  const background = st.background && allBgTasks.length > 0 && (!pane.split || pane.side === "background");
  // No tasks to show (left open from another session): it does not keep the place.
  const noTasks = pane.split && st.background && Boolean(activeProjection) && allBgTasks.length === 0;
  const { set } = st;
  useEffect(() => {
    if (noTasks) set({ background: false, bgTask: null });
  }, [noTasks, set]);
  const { card } = layoutOf(st);
  // The side panel or the background tasks take the session's right, one at a time:
  // the info card steps aside while one is open and cannot be shown until it is put away.
  const filesOpen = usePanelOpen(activeSessionId ?? "");
  const sideInView = useSideShown(activeSessionId ?? "") && !pane.away;
  // The side panel opening (a reply's file, the toolbar) puts the background tasks away.
  useEffect(() => {
    if (!pane.split && filesOpen && st.background) st.set({ background: false, bgTask: null });
  }, [filesOpen]);
  useEffect(() => {
    if (!activeSessionId) return;
    const id = setTimeout(preloadCodeView, 120);
    return () => clearTimeout(id);
  }, [activeSessionId]);
  const wasRunningRef = useRef(false);
  useEffect(() => {
    const prev = wasRunningRef.current;
    wasRunningRef.current = running;
    if (prev && !running && activeSessionId && !isHerSession) {
      st.inspectSessionsGit(activeSessionId, { force: true });
    }
  }, [running, activeSessionId, isHerSession, st]);
  const info = card !== "hidden" && (pane.split || (!background && !filesOpen));
  useFloatingCard(pane.split && info, () => setCard(st, false));
  const dock = info && card === "docked";

  const runQueueOp = async (req: Parameters<typeof sessionApi.manageQueue>[0]): Promise<boolean> => {
    const busyKey = req.runId || "resume";
    setManagingRunId(busyKey);
    try {
      const res = await sessionApi.manageQueue(req);
      setProjection((prev) => {
        if (!prev) return prev;
        const prevSeq = prev.session?.progress?.lastEventSeq ?? 0n;
        const resSeq = res.session?.progress?.lastEventSeq ?? 0n;
        if (resSeq > 0n && prevSeq >= resSeq && !res.session?.offlineQueued && !prev.session?.offlineQueued) {
          return prev;
        }
        const stillQueued = new Map(res.queuedRuns.map((r) => [r.runId, r]));
        const shown = new Set(prev.items.filter((it) => it.kind === TurnItemKind.USER_MESSAGE).map((it) => it.runId));
        const activeId = res.session?.activeRunId ?? prev.session?.activeRunId ?? "";
        const mergedRuns = prev.runs.map((r) => {
          const q = stillQueued.get(r.runId);
          if (q) {
            stillQueued.delete(r.runId);
            return q;
          }
          if (r.status === RunStatus.QUEUED && !shown.has(r.runId) && r.runId !== activeId) {
            return { ...r, status: RunStatus.CANCELLED };
          }
          return r;
        });
        for (const q of stillQueued.values()) mergedRuns.push(q);
        const next = create(SessionProjectionSchema, {
          ...prev,
          session: res.session ?? prev.session,
          runs: mergedRuns,
        });
        if (req.sessionId) rememberProjection(req.sessionId, next);
        return next;
      });
      return true;
    } catch (e) {
      st.show(errorText(e));
      return false;
    } finally {
      setManagingRunId((cur) => (cur === busyKey ? "" : cur));
    }
  };

  const isPlanReview = pendingReq?.kind === RuntimeRequestKind.PLAN_REVIEW;
  const requestCard = activeSessionId && session && pendingReq && (
    <SessionRequest
      key={pendingReq.requestId}
      s={session}
      req={pendingReq}
      onResponded={() => setSpoken((n) => n + 1)}
      onStop={running && !isPlanReview ? handleStop : undefined}
    />
  );
  // Who wrote what, for the conversation's names (§3.4).
  const people = useMemo(
    () => ({ me, owner: shared ? sharerName : undefined, person: (id: string, label: string) => personById(st.sharing, id, label) }),
    [me, shared, sharerName, st.sharing],
  );
  // Messages that wait for the owner (§3.2): everyone in the session sees them.
  const proposals = activeProjection?.proposals ?? [];
  const onProposal = (p: MessageProposal, call: () => Promise<unknown>) => {
    setProposalBusy(p.proposalId);
    call()
      .catch((e) => st.show(errorText(e)))
      .finally(() => setProposalBusy(""));
  };
  const proposalCard = activeSessionId && proposals.length > 0 && (
    <ProposalCards
      proposals={proposals}
      me={me}
      isOwner={!shared}
      ownerName={sharerName}
      mode={modeName(currentSession?.effectiveRuntimeMode)}
      model={currentSession?.modelSelection}
      agent={currentSession?.agent}
      interactionMode={currentSession?.interactionMode === InteractionMode.PLAN ? InteractionMode.PLAN : InteractionMode.CODE}
      sessionId={activeSessionId}
      machineId={currentSession?.machineId}
      person={(id, label) => personById(st.sharing, id, label)}
      busy={proposalBusy}
      act={{
        send: (p) => onProposal(p, () => sessionApi.resolveProposal({ sessionId: activeSessionId, proposalId: p.proposalId, revision: p.revision, send: true })),
        decline: (p) => onProposal(p, () => sessionApi.resolveProposal({ sessionId: activeSessionId, proposalId: p.proposalId, revision: p.revision, send: false })),
        edit: (p) => {
          restoreDraft(sessionDraftKey(activeSessionId), { text: p.text, attachments: p.attachments });
          setQuotes(
            p.quotes.map((q) => ({
              ref: q.itemId,
              own: q.own,
              text: q.text,
              partial: q.partial,
              ...(q.note ? { note: q.note } : {}),
              ...(q.mark ? { mark: true } : {}),
            })),
          );
          setEditingProposal(p);
        },
        withdraw: (p) =>
          onProposal(p, () => sessionApi.updateProposal({ sessionId: activeSessionId, proposalId: p.proposalId, revision: p.revision, change: { case: "withdraw", value: true } })),
        acknowledge: (p) =>
          onProposal(p, () => sessionApi.updateProposal({ sessionId: activeSessionId, proposalId: p.proposalId, revision: p.revision, change: { case: "acknowledge", value: true } })),
      }}
    />
  );
  // A collaborator answers the agent's questions and plans; every other request is the owner's, shown, not answered (§3.3).
  const myAnswerWaits = Boolean(pendingReq && proposals.some((p) => p.status === ProposalStatus.PENDING && p.requestId === pendingReq.requestId && p.author?.id === me));
  const collabAnswers = pendingReq?.kind === RuntimeRequestKind.USER_INPUT || isPlanReview;
  const collabRequest = collab && requestCard && (!collabAnswers || myAnswerWaits) ? (
    <div className="share-req" data-testid="collab-request">
      <div className="share-req-lab">{tsh("observer.waitsFor", { name: sharerName })}</div>
      <fieldset disabled className="share-ro">{requestCard}</fieldset>
      <div className="share-req-note">{myAnswerWaits ? tsh("proposal.answerWaits", { name: sharerName }) : tsh("observer.onlyOwner", { name: sharerName })}</div>
    </div>
  ) : requestCard;
  const queueCard = activeSessionId && queuedRuns.length > 0 && (
    <div className="knote" data-testid="queued-runs-strip">
      <div className="knote-h">
        <Icon name="clock" className="knote-i" />
        <b>{t("queue.heading", { count: queuedRuns.length })}</b>
        {currentSession?.queueHeld && (
          <>
            <span className="qx-tag">{t("queue.held")}</span>
            <span className="appr-sp" />
            <button
              className="btn th-qbtn"
              data-testid="queue-resume-btn"
              disabled={managingRunId === "resume"}
              onClick={() => void runQueueOp({ sessionId: activeSessionId, operation: QueueOperation.RESUME_QUEUE })}
            >
              {t("queue.resume")}
            </button>
          </>
        )}
      </div>
      {queuedRuns.map((qr, idx) => {
        const rowBusy = managingRunId === qr.runId;
        const steerRequested = running && !waitingInput && qr.intent === DispatchIntent.STEER && !currentSession?.queueHeld;
        // A collaborator changes or removes only their own; the order is the owner's (§3.3).
        const ownRun = Boolean(shared) && qr.author?.id === me;
        const sender = ownRun ? undefined : queuedRunSender(activeProjection, qr);
        const promptText = queuedRunText(activeProjection, qr);
        const summary = promptText || qr.attachments.map((a) => a.name).join(", ");
        return (
          <div key={qr.runId} className="th-qrow" data-testid={`queued-run-${idx}`}>
            {editingRunId === qr.runId ? (
              <>
                <input className="field" value={editingText} onChange={(e) => setEditingText(e.target.value)} data-testid="queue-edit-input" />
                <button
                  className="btn primary th-qbtn"
                  data-testid="queue-edit-save"
                  disabled={rowBusy}
                  onClick={async () => {
                    if (await runQueueOp({ sessionId: activeSessionId, operation: QueueOperation.EDIT, runId: qr.runId, text: editingText })) {
                      setEditingRunId("");
                    }
                  }}
                >
                  {t("queue.save")}
                </button>
              </>
            ) : (
              <>
                <span className="th-qtext sel-text" title={summary}>
                  {sender ? `${ts("chat.messageFrom", { name: sender })} · ${summary}` : summary}
                </span>
                {!shared && <button
                  className="btn th-qbtn"
                  data-testid={`queue-promote-${idx}`}
                  disabled={rowBusy}
                  onClick={async () => {
                    if (await runQueueOp({ sessionId: activeSessionId, operation: QueueOperation.PROMOTE_TO_STEER, runId: qr.runId })) {
                      setSpoken((n) => n + 1);
                    }
                  }}
                >
                  {t(steerRequested ? "queue.retrySteer" : "queue.steerNow")}
                </button>}
                {idx > 0 && !shared && (
                  <button
                    className="btn th-qbtn"
                    disabled={rowBusy}
                    onClick={() => void runQueueOp({ sessionId: activeSessionId, operation: QueueOperation.REORDER, runId: qr.runId, beforeRunId: queuedRuns[idx - 1]!.runId })}
                  >
                    {t("queue.moveUp")}
                  </button>
                )}
                {!sender && (!shared || ownRun) && (
                  <button
                    className="btn th-qbtn"
                    data-testid={`queue-edit-${idx}`}
                    disabled={rowBusy}
                    onClick={() => {
                      setEditingRunId(qr.runId);
                      setEditingText(promptText);
                    }}
                  >
                    {t("queue.edit")}
                  </button>
                )}
                {(!shared || ownRun) && (
                  <button
                    className="btn th-qbtn"
                    data-testid={`queue-cancel-${idx}`}
                    disabled={rowBusy}
                    onClick={() => void runQueueOp({ sessionId: activeSessionId, operation: QueueOperation.CANCEL, runId: qr.runId })}
                  >
                    {t("queue.cancel")}
                  </button>
                )}
              </>
            )}
          </div>
        );
      })}
    </div>
  );

  // The conversation, reduced from SessionProjection (core transcript.ts) and drawn with unified conversation rows.
  const steps = useMemo(() => groupSteps(sessionTranscript(activeProjection)), [activeProjection]);
  const todoSteps = useMemo(() => activeTodoSteps(activeProjection), [activeProjection]);
  const ends = useMemo(() => turnReplies(steps, running), [steps, running]);
  const failure = sessionFailure(currentSession);
  const failedRun = failure
    ? activeProjection?.runs.findLast((r) => r.status !== RunStatus.QUEUED && r.status !== RunStatus.ROLLED_BACK && (r.status === RunStatus.FAILED || r.errorMessage !== ""))
      ?? activeProjection?.runs.findLast((r) => r.status !== RunStatus.QUEUED && r.status !== RunStatus.ROLLED_BACK)
    : undefined;
  const quotaRun = failure?.kind === FailureKind.QUOTA
    ? activeProjection?.runs.findLast((r) => r.failure?.kind === FailureKind.QUOTA && r.failure.message === failure.message)
    : undefined;
  const quotaProvider = quotaRun?.modelSelection?.instanceId;
  const failedSel = (quotaRun ?? failedRun)?.modelSelection ?? currentSession?.modelSelection;
  const failedProvider = failedSel?.instanceId || currentSession?.agent || "";
  const failedInst = findProviderInstance(providers, failedProvider);
  const failedModel = failedSel?.model || failedInst?.models.find((m) => m.isDefault)?.slug || failedInst?.models[0]?.slug || "";
  const effectiveFailedSel = failedSel?.instanceId
    ? failedSel
    : create(ModelSelectionSchema, { instanceId: failedProvider, model: failedModel, options: {} });
  const sessionSettled = currentSession?.status === SessionStatus.IDLE || currentSession?.status === SessionStatus.CRASHED;
  // Recovering a failed turn is its owner's to do; a collaborator can still write (docs/collaboration-collaborator.md §3.3).
  const canRecoverHere = Boolean(
    !observing &&
    failure &&
    activeSessionId &&
    sessionSettled &&
    !queuedRuns.length &&
    machineOnline &&
    reachable,
  );
  const configuredAgents = canRecoverHere && failedProvider && providerFetchRef.current.key === providerKey && !providersStale
    ? providersForRole(providers, false).filter((p) => p.models.length && !providerUnusable(p, project?.agents ?? []))
    : [];
  const modelSwitchKinds = new Set([
    FailureKind.NETWORK,
    FailureKind.RATE_LIMIT,
    FailureKind.PROVIDER_ERROR,
    FailureKind.TIMEOUT,
    FailureKind.STALLED,
    FailureKind.MODEL_UNAVAILABLE,
    FailureKind.CONTEXT_OVERFLOW,
  ]);
  const recoveryProviders = failure?.kind === FailureKind.QUOTA
    ? (quotaRun && configuredAgents.length > 1 ? configuredAgents.filter((p) => p.instanceId !== failedProvider) : [])
    : failure && modelSwitchKinds.has(failure.kind)
      ? configuredAgents
          .map((p) => (p.instanceId === failedProvider ? { ...p, models: p.models.filter((m) => m.slug !== failedModel) } : p))
          .filter((p) => p.models.length > 0)
      : [];
  const resetDate = dateOf(quotaRun?.completedAt);
  const resetAt = resetDate && failure?.retryAfterSeconds
    ? new Date(resetDate.getTime() + failure.retryAfterSeconds * 1000).toLocaleString(language(), { dateStyle: "medium", timeStyle: "short" })
    : undefined;
  const selectionChangedSinceFailure = Boolean(
    effectiveFailedSel.instanceId &&
    modelSel.instanceId &&
    !equals(ModelSelectionSchema, modelSel, effectiveFailedSel),
  );
  const nonRetryableSameSelection =
    failure?.kind === FailureKind.QUOTA ||
    failure?.kind === FailureKind.MODEL_UNAVAILABLE ||
    failure?.kind === FailureKind.INVALID_REQUEST ||
    failure?.kind === FailureKind.REFUSED;
  const canRetryFailure = Boolean(
    canRecoverHere &&
    (!nonRetryableSameSelection || (selectionChangedSinceFailure && (failure?.kind !== FailureKind.QUOTA || modelSel.instanceId !== failedProvider))),
  );
  const switchFail = failure ? failedWorkspaceSwitch(activeProjection, failedRun?.runId) : undefined;
  const continueFailedTurn = async (next?: ModelSelection, stayOnBranch?: string) => {
    if (!activeSessionId || retryingTurn) return;
    const chosen = next ?? (modelSel.instanceId ? modelSel : undefined);
    const runTag = (quotaRun ?? failedRun)?.runId || String(currentSession?.progress?.lastEventSeq ?? 0n);
    const commandId = next && failure?.kind === FailureKind.QUOTA && quotaRun
      ? `continue-quota-${quotaRun.runId}`
      : stayOnBranch
        ? `retry-branch-${runTag}-${stayOnBranch}`
        : `retry-${runTag}-${chosen?.instanceId ?? ""}-${chosen?.model ?? ""}`;
    setRetryingTurn(true);
    try {
      if (stayOnBranch) {
        await sessionApi.updateSession({
          commandId: `stay-branch-${runTag}-${stayOnBranch}`,
          sessionId: activeSessionId,
          workspaceBranch: stayOnBranch,
        });
      }
      const res = await sessionApi.dispatchMessage({
        commandId,
        sessionId: activeSessionId,
        text: t("picker.continueTask"),
        attachments: !next && failedRun && !failedRun.providerSessionId ? failedRun.attachments : [],
        intent: DispatchIntent.AUTO,
        modelSelection: chosen,
        runtimeMode: clampedMode,
        interactionMode,
        locale: language(),
      });
      if (res.run?.modelSelection) setModelSel(res.run.modelSelection);
      else if (next) setModelSel(next);
      setSpoken((n) => n + 1);
    } catch (e) {
      st.show(errorText(e));
    } finally {
      setRetryingTurn(false);
    }
  };
  const recovery = recoveryProviders.length > 0 && effectiveFailedSel.instanceId !== "" && (
    <ModelButtons providers={recoveryProviders} sel={effectiveFailedSel} projectAgents={project?.agents ?? []}
      machineName={effectiveMachineId} label={t(failure?.kind === FailureKind.QUOTA ? "picker.continueElsewhere" : "picker.tryAnotherModel")} onNotice={st.show}
      onModel={(next) => {
        if (next.instanceId === failedProvider) {
          void continueFailedTurn(next);
          return;
        }
        const to = findProviderInstance(providers, next.instanceId)?.displayName || next.instanceId;
        const from = providers.find((p) => p.instanceId === failedProvider)?.displayName || failedProvider;
        st.set({ sheet: {
          kind: "confirm", safe: true, title: t("picker.switchProviderTitle", { to }),
          message: [t("picker.continueSummary", { to }), activeBgTasks.length ? t("picker.continueBackground", { from }) : ""].filter(Boolean).join(" "),
          button: t("picker.continueWith", { to }),
          run: () => continueFailedTurn(next),
        } });
      }}
    />
  );
  const work = useMemo(() => workLine(activeProjection, currentSession, t), [activeProjection, currentSession, t]);
  const todoWin = useMemo(() => windowTodoSteps(todoSteps, work?.text), [todoSteps, work?.text]);
  const writing = useMemo(() => sessionLiveReplies(activeProjection), [activeProjection]);
  // Whose files the replies' links are (docs/session-files.md §3): the session's machine, this Mac or another.
  const sessionMachine = currentSession?.machineId ?? "";
  const sessionMachineObj = st.machines.find((m) => m.machineId === sessionMachine);
  const sessionMachineLocal = Boolean(sessionMachineObj?.local);
  const sessionMachineOnline = sessionMachineLocal || (st.status?.relayConnected !== false && Boolean(sessionMachineObj?.online));
  const sessionMachineLabel = sessionMachineObj?.machineName || sessionMachine;
  const sessionMachineWindows = (sessionMachineObj?.status?.platform ?? "").startsWith("windows");
  const sessionOutsideChecked = sessionMachineLocal && !observing && Boolean(sessionMachineObj?.status?.abilities.includes("outside_files_checked"));
  const filesHome = useMemo<FilesHome | null>(
    () =>
      activeSessionId
        ? {
            session: activeSessionId,
            machine: sessionMachine,
            local: sessionMachineLocal,
            windows: sessionMachineWindows,
            outsideChecked: sessionOutsideChecked,
            online: sessionMachineOnline,
            machineName: sessionMachineLabel,
            shared: observing,
            running: observing && running,
          }
        : null,
    [activeSessionId, sessionMachine, sessionMachineLocal, sessionMachineWindows, sessionOutsideChecked, sessionMachineOnline, sessionMachineLabel, observing, running],
  );
  seedSessionGitStatus(currentSession?.gitStatus);
  const currentGitStatus = currentSession?.gitStatus;
  const sessionRepoUrl = currentGitStatus?.repoUrl ?? "";
  const sessionPrUrl = currentGitStatus?.prUrl ?? "";
  const learnedPrsBySession = useRef(new Map<string, Map<number, string>>());
  const gitMarkdownCtx = useMemo<GitAutolinkContext | null>(() => {
    if (!activeSessionId) return null;
    let learned = learnedPrsBySession.current.get(activeSessionId);
    if (!learned) {
      learned = new Map<number, string>();
      if (learnedPrsBySession.current.size >= 64) {
        const oldest = learnedPrsBySession.current.keys().next().value;
        if (oldest !== undefined) learnedPrsBySession.current.delete(oldest);
      }
      learnedPrsBySession.current.set(activeSessionId, learned);
    }
    const repoInfo = parseGitRepoUrl(sessionRepoUrl) ?? parseGitRepoUrl(sessionPrUrl);
    for (const pr of sessionPullRequests(currentGitStatus)) {
      if (pr.number > 0 && pr.url) {
        const prRepo = parseGitRepoUrl(pr.url);
        if (prRepo) {
          learned.set(pr.number, `https://${prRepo.host}/${prRepo.slug}/pull/${pr.number}`);
        }
      }
    }
    return {
      repoUrl: repoInfo?.canonicalUrl,
      repoSlug: repoInfo?.slug,
      host: repoInfo?.host ?? "github.com",
      knownHosts: knownGitHubHosts(),
      learnedPrs: learned,
    };
  }, [activeSessionId, currentGitStatus, sessionRepoUrl, sessionPrUrl]);
  const rows = useMemo(
    () => rowsOf(steps, ends, failure).map((r) => (writing.has(r.it.seq) ? { ...r, live: true } : r)),
    [steps, ends, failure?.message, writing],
  );
  const liveRefs = useRef({ st, allBgTasks, rows, openSide: (): unknown => false });
  liveRefs.current = { ...liveRefs.current, st, allBgTasks, rows };
  const handleOpenWakeTask = useCallback((reason: string) => {
    const { allBgTasks: tasks, st: curSt } = liveRefs.current;
    const matched = tasks.find((bt) => bt.title === reason || bt.command === reason);
    openBackground(curSt, matched?.taskId ?? null);
  }, []);
  const grant = session ? grantLabel(st, session) : "";
  // Discarding a session kept here for its offline machine deletes it, as Her's waiting messages are.
  const discardOffline = () => {
    if (!activeSessionId) return;
    const sid = activeSessionId;
    void st.run(async () => {
      await sessionApi.deleteSession({ sessionId: sid });
      forgetSessionDraft(sid);
      st.leaveSession(sid);
    });
  };
  const archived = currentSession?.status === SessionStatus.ARCHIVED;
  const canRewindOrFork = Boolean(
    activeSessionId &&
      currentSession &&
      !isHerSession &&
      !archived &&
      !currentSession.offlineQueued &&
      machineOnline,
  );

  // Quoting (docs/message-select-reply.md): Reply and 标记 over words selected in the conversation, where the session's
  // machine takes quotes and the session can be written to; what the next message quotes waits above its box.
  const canQuote = !!activeSessionId && !archived && targetMachine?.status?.abilities.includes("session_quotes") === true;
  const quotes = activeSessionId ? (quotesBy[activeSessionId] ?? []) : [];
  const setQuotes = (q: Quote[]) => activeSessionId && setQuotesBy((m) => ({ ...m, [activeSessionId]: q }));
  const addQuoted = (q: Quote) => {
    if (!activeSessionId) return;
    setQuotesBy((m) => ({ ...m, [activeSessionId]: addQuote(m[activeSessionId] ?? [], q) }));
    // A reply takes the keyboard; a mark leaves the owner reading on.
    if (!q.mark) requestAnimationFrame(() => (pane.root.current ?? document).querySelector<HTMLElement>('[data-testid="thread-composer-input"]')?.focus());
  };
  const agentLabel = codingAgentTitle(currentSession?.agent ?? "");
  // The session's side chat (docs/side-chat.md): the owner's only, beside an agent that can answer in one. A machine from
  // before side chats says it needs an update.
  const sideReady = targetMachine?.status?.abilities.includes("side_chat") === true;
  const mainAgent = findProviderInstance(providers, currentSession?.modelSelection?.instanceId || currentSession?.agent || "");
  // Until the machine's agents are read, it is taken to be one that can.
  const hasSide = Boolean(activeSessionId && currentSession && !shared && !isHerSession && !currentSession.offlineQueued) &&
    (archived ? (currentSession?.sideChat?.turnCount ?? 0) > 0 : !sideReady || !mainAgent || mainAgent.capabilities?.sideChat === true);
  useEffect(() => {
    if (activeSessionId && currentSession && !hasSide) closeSideTab(panelOf(activeSessionId));
  }, [activeSessionId, currentSession, hasSide]);
  const openSide = (q?: Quote) => {
    if (!activeSessionId) return false;
    if (!sideReady) {
      st.show(ts("side.needsUpdate", { name: targetMachine?.machineName ?? "" }));
      return false;
    }
    if (q) setSideQuotes(activeSessionId, [q]);
    openSideTab(panelOf(activeSessionId));
    focusSide(activeSessionId);
    return true;
  };
  liveRefs.current.openSide = () => openSide();
  const focusMain = () => requestAnimationFrame(() => (pane.root.current ?? document).querySelector<HTMLElement>('[data-testid="thread-composer-input"]')?.focus());
  const toMain = () => {
    if (activeSessionId) setPanelMax(panelOf(activeSessionId), false);
    focusMain();
  };
  // An answer goes back as a quote the owner adds to; a question of their own, as words to send.
  const bringBack = (m: { itemId: string; own: boolean; text: string }) => {
    if (!activeSessionId) return;
    if (m.own) restoreDraft(sessionDraftKey(activeSessionId), { text: m.text, attachments: [] });
    else addQuoted({ ...quoteOf(m.itemId, false, m.text), side: true });
    toMain();
  };
  const sideUnread = sideChatUnread(currentSession?.sideChat) && !sideInView;
  // ⌘; opens the side chat, and puts it away again.
  const sideKey = useRef<() => void>(() => {});
  sideKey.current = () => {
    if (!hasSide || !activeSessionId) return;
    if (!sideInView) return void openSide();
    setPanelOpen(panelOf(activeSessionId), false);
    focusMain();
  };
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (!paneActive.current || !(e.metaKey || e.ctrlKey) || e.shiftKey || e.altKey || e.key !== ";") return;
      e.preventDefault();
      sideKey.current();
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, [paneActive]);
  // A sent quote, clicked: its message brought into view, the words quoted from it washed a moment.
  const showQuote = useCallback((q: Quote) => {
    const { rows: curRows, st: curSt, openSide: side } = liveRefs.current;
    if (q.side) return void side();
    const r = curRows.find((x) => (x.it.kind === "user" || x.it.kind === "agent") && x.it.itemId === q.ref);
    const shown = r && reveal.current?.(r.key, {
      then: (el) => {
        if (q.partial && flashWords(el, q.text)) return;
        el.classList.add("rtn-flash");
        setTimeout(() => el.classList.remove("rtn-flash"), 1500);
      },
    });
    if (!shown) curSt.show(tc("quoting.gone"));
  }, [tc]);
  const checkpointsByRun = useMemo(() => {
    const map = new Map<string, NonNullable<SessionProjection["checkpoints"]>[number]>();
    for (const cp of activeProjection?.checkpoints ?? []) {
      if (cp.runId) map.set(cp.runId, cp);
    }
    return map;
  }, [activeProjection?.checkpoints]);
  const checkpointBeforeTurn = useCallback(
    (turn: number) => {
      const maxOrd = Math.max(0, turn - 1);
      let best = undefined as NonNullable<SessionProjection["checkpoints"]>[number] | undefined;
      for (const cp of activeProjection?.checkpoints ?? []) {
        if (cp.runOrdinal <= maxOrd && (!best || cp.runOrdinal >= best.runOrdinal)) {
          best = cp;
        }
      }
      return best;
    },
    [activeProjection?.checkpoints],
  );
  const rewindTurnChoices = useMemo<RewindTurnChoice[]>(() => {
    const list: RewindTurnChoice[] = [];
    for (const s of steps) {
      if (s.kind === "user" && s.turn && s.turn > 0) {
        const cp = checkpointBeforeTurn(s.turn);
        list.push({
          turn: s.turn,
          text: s.text,
          attachments: s.attachments ?? [],
          checkpointId: cp?.checkpointId,
          hasGitCheckpoint: Boolean(cp),
        });
      }
    }
    list.reverse();
    return list;
  }, [steps, checkpointBeforeTurn]);

  const rewindStateRef = useRef({ currentSession, checkpointBeforeTurn, activeBgCount: activeBgTasks.length, running });
  rewindStateRef.current = { currentSession, checkpointBeforeTurn, activeBgCount: activeBgTasks.length, running };

  const openRewindSheet = useCallback(
    (turn: number, text: string, atts: AttachmentRef[], turns?: RewindTurnChoice[]) => {
      const { currentSession: curSess, checkpointBeforeTurn: cpFn, activeBgCount, running: isRunning } = rewindStateRef.current;
      const curSt = liveRefs.current.st;
      if (!activeSessionId || !curSess) return;
      const sid = activeSessionId;
      const cp = cpFn(turn);
      curSt.set({
        sheet: {
          kind: "rewind",
          sessionId: sid,
          machineId: curSess.machineId,
          turn,
          turns,
          promptText: text,
          attachments: atts,
          checkpointId: cp?.checkpointId,
          hasGitCheckpoint: Boolean(cp),
          activeBgCount,
          running: isRunning,
          hasDraft: !isDraftEmpty(readDraft(sessionDraftKey(sid))),
          onDone: (mode, chosen) => {
            sessionApi
              .getSession({ sessionId: sid, compact: true, itemLimit: PAGE_ITEM_LIMIT })
              .then((res) => {
                if (res.projection) {
                  const shaped = res.hasEarlierItems && !res.projection.hasEarlierItems
                    ? create(SessionProjectionSchema, { ...res.projection, hasEarlierItems: true })
                    : res.projection;
                  projectionRef.current = shaped;
                  rememberProjection(sid, shaped);
                  setProjection((cur) => (cur?.session?.sessionId === sid ? shaped : cur));
                }
              })
              .catch(() => {});
            if (mode !== RewindMode.CODE_ONLY) {
              saveDraft(sessionDraftKey(sid), { text: chosen.text, attachments: chosen.attachments });
              requestAnimationFrame(() => (pane.root.current ?? document).querySelector<HTMLElement>(".cmp-in")?.focus());
            }
          },
        },
      });
    },
    [activeSessionId, pane.root],
  );

  const handleRewindTurn = useCallback(
    (turn: number, text: string, atts: AttachmentRef[]) => openRewindSheet(turn, text, atts),
    [openRewindSheet],
  );

  const handleForkTurn = useCallback(
    (turn: number, text: string, atts: AttachmentRef[]) => {
      if (!activeSessionId) return;
      const sid = activeSessionId;
      const curSt = liveRefs.current.st;
      void curSt.run(async () => {
        const res = await sessionApi.forkSession({
          commandId: crypto.randomUUID(),
          sourceSessionId: sid,
          beforeRunOrdinal: turn,
          locale: language(),
        });
        if (res.session) {
          saveDraft(sessionDraftKey(res.session.sessionId), { text, attachments: atts });
          curSt.openMade(sid, res.session.sessionId);
          if (paneActive.current) requestAnimationFrame(() => (pane.root.current ?? document).querySelector<HTMLElement>(".cmp-in")?.focus());
        }
      }, ts("actions.forked"));
    },
    [activeSessionId, ts, pane.root, paneActive],
  );

  const handleForkSession = useCallback(() => {
    if (!activeSessionId) return;
    const sid = activeSessionId;
    void st.run(async () => {
      const res = await sessionApi.forkSession({
        commandId: crypto.randomUUID(),
        sourceSessionId: sid,
        locale: language(),
      });
      if (res.session) {
        st.openMade(sid, res.session.sessionId);
        if (paneActive.current) requestAnimationFrame(() => (pane.root.current ?? document).querySelector<HTMLElement>(".cmp-in")?.focus());
      }
    }, ts("actions.forked"));
  }, [activeSessionId, st, ts, pane.root, paneActive]);

  const canAskSide = hasSide && !archived;
  const slashSuggestions = useMemo(() => {
    if (!slashOpen) return [];
    const q = prompt.startsWith("/") ? prompt.slice(1).toLowerCase() : "";
    const builtins =
      canRewindOrFork && rewindTurnChoices.length > 0
        ? [{ label: "/rewind", desc: t("rewind.slashDesc", { ns: "sheets" }), builtin: "rewind" as const }]
        : [];
    const side = canAskSide ? [{ label: "/btw", desc: ts("side.title"), builtin: undefined }] : [];
    // The side chat's are Hermesh's, whatever the agent calls so.
    const cmds = (activeInst?.slashCommands ?? []).filter((c) => !canAskSide || sideCommand(c.name) === null).map((c) => ({ label: c.name, desc: c.description, builtin: undefined }));
    const skills = (activeInst?.skills ?? []).map((s) => ({ label: `/${s.name}`, desc: s.description || s.path, builtin: undefined }));
    return [...builtins, ...side, ...cmds, ...skills].filter((x) => x.label.toLowerCase().includes(q));
  }, [slashOpen, prompt, activeInst, canRewindOrFork, rewindTurnChoices.length, canAskSide, t, ts]);

  const slashRow = slashSuggestions.length > 0 && (
    <div className="th-slash">
      {slashSuggestions.slice(0, 6).map((x) => (
        <button
          key={x.label}
          type="button"
          className="btn"
          onClick={() => {
            if (x.builtin === "rewind" && rewindTurnChoices.length > 0) {
              clearDraft(draftKey);
              setSlashOpenKey(null);
              const latest = rewindTurnChoices[0]!;
              openRewindSheet(latest.turn, latest.text, latest.attachments, rewindTurnChoices);
              return;
            }
            setDraftText(draftKey, x.label + " ");
            setSlashOpenKey(null);
            if (x.label === "/btw") focusMain();
          }}
        >
          {x.label}
        </button>
      ))}
    </div>
  );
  const sendOutputToChat = (command: string, exitCode: number, output: string, stopped = false) => {
    if (!activeSessionId || archived) return;
    const cleanOut = stripTerminalEscapes(output).trim();
    const capped =
      cleanOut.length > 12_000
        ? `${cleanOut.slice(0, 6_000)}\n...[truncated]...\n${cleanOut.slice(-6_000)}`
        : cleanOut;
    const header = stopped
      ? ts("content.sentStoppedHeader")
      : ts("content.sentResultHeader", { code: exitCode });
    const text = capped
      ? `${header}\n\`\`\`bash\n${command}\n\`\`\`\n\`\`\`text\n${capped}\n\`\`\``
      : `${header}\n\`\`\`bash\n${command}\n\`\`\`\n${ts("content.noOutput")}`;
    setSpoken((n) => n + 1);
    const req = {
      sessionId: activeSessionId,
      text,
      attachments: [],
      intent: DispatchIntent.QUEUE,
      modelSelection: modelSel.instanceId ? modelSel : undefined,
      runtimeMode: clampedMode,
      interactionMode,
      locale: language(),
    };
    const job = sends.current.then(() => sessionApi.dispatchMessage(req));
    sends.current = job.catch(() => {});
    void job.catch((e) => st.show(errorText(e)));
  };
  const codeActions = useMemo<SessionCodeActions | null>(
    () => (activeSessionId && !archived ? { sessionId: activeSessionId, sendOutputToChat } : null),
    // eslint-disable-next-line react-hooks/exhaustive-deps
    [activeSessionId, archived, modelSel, clampedMode, interactionMode],
  );
  const behind = (activeProjection?.session?.progress?.lastEventSeq ?? 0n) < (listedSession?.progress?.lastEventSeq ?? 0n);
  // Read and caught up with nothing to show (only a message waiting for the owner, §3.2): empty, not still loading.
  const unread = steps.length === 0 && (currentSession?.progress?.lastEventSeq ?? 0n) > 0n && !currentSession?.offlineQueued && (!activeProjection || behind);
  const shownSessionTitle =
    currentSession
      ? (pendingTitle?.id === currentSession.sessionId ? pendingTitle.title : displayTitle(currentSession))
      : "…";
  const renamingHeaderTitle = Boolean(activeSessionId && currentSession && renamingSessionId === currentSession.sessionId);

  // Where else it opens; then what a narrow pane's bar has no room for.
  const windowItems: (MenuEntry | false)[] = [
    ownWindow !== undefined && { id: "openInWindow", label: tc("sessionMenu.openInWindow"), icon: "ext", run: ownWindow },
    mainWindow !== undefined && { id: "openInMain", label: tc("sessionMenu.openInMain"), icon: "ext", run: mainWindow },
  ];
  const narrowItems: (MenuEntry | false)[] = [
    pane.narrow && { id: "info", label: ts("page.info"), icon: "info", run: () => setCard(st, true) },
    pane.narrow && allBgTasks.length > 0 && !background && { id: "background", label: t("background.title"), icon: "layers", run: () => openBackground(st) },
  ];

  const header = (
    <>
      <div className="ctitle" onPointerDown={dragTitle}>
        {activeSessionId && currentSession && (currentSession.herSource || currentSession.agent) && (
          <span
            className="ctitle-logo no-drag"
            data-testid="session-agent-logo"
            title={agentLabel || undefined}
          >
            <SessionLogo s={currentSession} size={16} />
          </span>
        )}
        {renamingHeaderTitle && currentSession ? (
          <TitleInput
            key={currentSession.sessionId}
            initial={shownSessionTitle}
            className="crename"
            testId="thread-title-input"
            onDone={(title) => {
              const sid = currentSession.sessionId;
              setRenamingSessionId((cur) => (cur === sid ? null : cur));
              if (!title) return;
              setPendingTitle({ id: sid, title });
              void st
                .run(async () => {
                  const res = await sessionApi.updateSession({ sessionId: sid, title });
                  if (res.session) {
                    setProjection((prev) => {
                      if (!prev || prev.session?.sessionId !== sid) return prev;
                      const next = { ...prev, session: res.session };
                      rememberProjection(sid, next);
                      return next;
                    });
                  }
                })
                .finally(() => setPendingTitle((cur) => (cur?.id === sid ? null : cur)));
            }}
          />
        ) : activeSessionId && currentSession ? (
          <h2
            className="no-drag"
            data-testid="thread-title"
            title={shownSessionTitle}
            onDoubleClick={() => !observing && setRenamingSessionId(currentSession.sessionId)}
          >
            {shownSessionTitle}
          </h2>
        ) : (
          <h2 data-testid="thread-title">
            {activeSessionId ? "…" : starting ? (firstLine(starting.req.initialPrompt ?? "") || t("launch.title")) : t("launch.title")}
          </h2>
        )}
        {activeSessionId && currentSession && <PaneState s={currentSession} running={running} />}
        {activeSessionId && currentSession && !pane.narrow && (
          <span className="th-where" data-testid="session-where">
            <Icon name={shared ? "persons" : targetMachine?.local ? "laptop" : "server"} />
            {shared && `${sharerName} · `}
            {shared ? shared.machineName || currentSession.machineId : targetMachine?.machineName ?? currentSession.machineId}
            {" · "}
            {currentSession.projectId === SCRATCH_PROJECT ? t("launch.scratch") : currentSession.projectId}
          </span>
        )}
      </div>
      {activeSessionId && !pane.narrow && (
        <Faces
          key={activeSessionId}
          faces={faces}
          sessionId={activeSessionId}
          onManage={shared ? undefined : () => st.set({ sheet: { kind: "share", machineId: currentSession?.machineId ?? "", sessionId: activeSessionId, title: shownSessionTitle } })}
        />
      )}
      {publishedPage && currentSession && !pane.narrow && (
        <PublishedChip page={publishedPage} onOpen={() => st.set({ sheet: { kind: "publish", sessionId: currentSession.sessionId, title: shownSessionTitle } })} />
      )}
      {observing && !pane.narrow && <span className="share-chip" data-testid="observer-chip">{tsh(collab ? "collab.chip" : "observer.chip")}</span>}
      {activeSessionId && allBgTasks.length > 0 && !background && !pane.narrow && (
        <button
          type="button"
          className="tb"
          title={t("background.title")}
          aria-label={t("background.title")}
          aria-pressed={false}
          data-testid="toolbar-background-btn"
          onClick={() => openBackground(st)}
        >
          <Icon name="layers" />
          {activeBgTasks.length > 0 && <span className="tb-badge" data-testid="toolbar-background-badge">{activeBgTasks.length}</span>}
        </button>
      )}
      {activeSessionId && !pane.narrow && (
        <button
          className={`tb ${info ? "on" : ""}`}
          title={ts(info ? "page.hideInfo" : "page.showInfo", { keys: keys(ownKeys.toggleInspector) })}
          aria-label={ts("page.info")}
          aria-pressed={info}
          disabled={!pane.split && (filesOpen || background)}
          data-testid="toolbar-info-btn"
          onClick={() => setCard(st, !info)}
        >
          <Icon name="info" />
        </button>
      )}
      {activeSessionId && currentSession && (
        <button
          type="button"
          className={`tb ${moreMenu ? "on" : ""}`}
          title={t("sessionMenu.more", { ns: "common" })}
          aria-label={t("sessionMenu.more", { ns: "common" })}
          aria-haspopup="menu"
          aria-expanded={Boolean(moreMenu)}
          data-testid="toolbar-more-btn"
          onClick={(e) => setMoreMenu(moreMenu ? null : { anchor: e.currentTarget, keyboard: e.detail === 0 })}
        >
          <Icon name="more" />
        </button>
      )}
      {/* While split the panel is not at this bar's end, and its button stays to put it away. */}
      {activeSessionId && (!filesOpen || pane.split) && (
        <button
          className={`tb ${filesOpen ? "on" : ""}`}
          title={ts(filesOpen ? "page.hidePanel" : "page.showPanel")}
          aria-label={ts("panel.title")}
          aria-pressed={filesOpen}
          data-testid="toolbar-panel-btn"
          onClick={() => {
            if (filesOpen) return setPanelOpen(panelOf(activeSessionId), false);
            if (sideUnread) return void openSide();
            const hasChanges = observing || (currentSession?.progress?.diffStat?.filesChanged ?? 0) > 0;
            setPanelOpen(panelOf(activeSessionId), true, hasChanges);
          }}
        >
          <Icon name="panelRight" />
          {!filesOpen && sideUnread && <span className="dot-u tb-dot" role="img" aria-label={ts("side.unread")} data-testid="panel-side-unread" />}
        </button>
      )}
      <ClosePane />
      {moreMenu && activeSessionId && currentSession && shared && (
        <PopMenu
          label={t("sessionMenu.more", { ns: "common" })}
          items={menuGroups<MenuEntry | null>([windowItems, narrowItems, [{
              id: "removeShare",
              label: tsh("menu.remove"),
              danger: true,
              run: () =>
                st.set({
                  sheet: {
                    kind: "confirm",
                    title: tsh("remove.title"),
                    message: tsh("remove.body", { name: sharerName }),
                    button: tsh("remove.button"),
                    done: tsh("remove.done"),
                    run: async () => {
                      dropping.current = activeSessionId;
                      try {
                        await local.dropShare({ shareId: shared.shareId });
                      } catch (e) {
                        dropping.current = "";
                        throw e;
                      }
                      forgetKeptProjection(activeSessionId);
                      forgetSessionDraft(activeSessionId);
                      st.leaveSession(activeSessionId);
                    },
                  },
                }),
            }]], null)}
          anchor={moreMenu.anchor}
          keyboard={moreMenu.keyboard}
          align="right"
          onClose={() => setMoreMenu(null)}
        />
      )}
      {moreMenu && activeSessionId && currentSession && !shared && (() => {
        const trustedDevice = Boolean(st.status?.initialized) && !st.status?.machineOnly;
        const canRemote = canShowRemoteDesktopInMenu(targetMachine, trustedDevice);
        const waits = !archived && isArchivable(currentSession) && !canArchive(st, currentSession);
        const continueOn = !archived
          ? continueOnMenuEntry(currentSession, st.machines, st.projects, (targetId) => st.requestMigrateSession(currentSession, targetId))
          : null;
        // A project group session's: another of the group's repositories, while it is idle (docs/project-groups.md §4.3.7).
        const addRepo = ((): MenuEntry | null => {
          const have = currentSession.workspaceStrategy?.members ?? [];
          const group = have.length > 0 ? st.projects.find((p) => p.machineId === currentSession.machineId && p.projectId === currentSession.projectId) : undefined;
          const addable = !archived && group && machineCan(targetMachine, "project_group_subset") ? group.members.map((m) => m.projectId).filter((id) => !have.some((x) => x.projectId === id)) : [];
          if (addable.length === 0) return null;
          const busy = isSessionRunningOrWaiting(currentSession);
          return {
            id: "addRepo",
            label: t("sessionMenu.addRepo", { ns: "common" }),
            icon: "layers",
            disabled: !machineOnline || busy,
            title: busy ? t("sessionMenu.addRepoIdle", { ns: "common" }) : undefined,
            submenu: addable.map((id) => ({
              id: `addRepo:${id}`,
              label: id,
              run: () =>
                void st.run(async () => {
                  await sessionApi.updateSession({ commandId: crypto.randomUUID(), machineId: currentSession.machineId, sessionId: currentSession.sessionId, addMemberProjectIds: [id] });
                  st.show(t("sessionMenu.addedRepo", { ns: "common", name: id }));
                }),
            })),
          };
        })();
        // What moves the session on, then what tidies the list, then delete (the same order in the sidebar's menus).
        const moreItems = menuGroups<MenuEntry | null>(
          [
            windowItems,
            narrowItems,
            [
              // Another person may observe it (docs/collaboration.md §3.1); not Her's conversations.
              !isHerSession && offersShare(st.sharing, st.status) && {
                id: "share",
                label: tsh("menu.share"),
                icon: "persons",
                run: () => st.set({ sheet: { kind: "share", machineId: currentSession.machineId, sessionId: currentSession.sessionId, title: shownSessionTitle } }),
              },
              // On the web, for others to read (docs/session-web-share.md).
              canPublish(st.published, currentSession, st.status?.selfHosted) && {
                id: "publish",
                label: tsh("web.menu"),
                icon: "globe",
                run: () => st.set({ sheet: { kind: "publish", sessionId: currentSession.sessionId, title: shownSessionTitle } }),
              },
              !isHerSession && (currentSession.progress?.turnCount ?? 0) > 0 && {
                id: "fork",
                label: t("sessionMenu.fork", { ns: "common" }),
                icon: "branch",
                disabled: !machineOnline,
                run: handleForkSession,
              },
              continueOn,
              addRepo,
              canRemote && targetMachine && {
                id: "remoteDesktop",
                label: t("sessionMenu.remoteDesktop", { ns: "common" }),
                icon: "display",
                run: () => openRemoteDesktop(st, targetMachine.machineId),
              },
            ],
            [
              !archived && {
                id: currentSession.pinned ? "unpin" : "pin",
                label: t(currentSession.pinned ? "sessionMenu.unpin" : "sessionMenu.pin", { ns: "common" }),
                icon: "pin",
                run: () => togglePin(st, currentSession),
              },
              {
                id: "rename",
                label: t("sessionMenu.rename", { ns: "common" }),
                icon: "edit",
                run: () => setRenamingSessionId(currentSession.sessionId),
              },
              archived
                ? {
                    id: "unarchive",
                    label: t("sessionMenu.unarchive", { ns: "common" }),
                    icon: "unarchive",
                    run: () => void unarchive(st, currentSession),
                  }
                : {
                    id: "archive",
                    label: archiveMenuLabel(st, currentSession),
                    icon: "archive",
                    disabled: !canArchive(st, currentSession),
                    title: waits ? t("sessionMenu.stillRunning", { ns: "common" }) : undefined,
                    run: () => archive(st, currentSession),
                  },
            ],
            [
              {
                id: "delete",
                label: t("sessionMenu.delete", { ns: "common" }),
                icon: "trash",
                danger: true,
                run: () => confirmDelete(st, currentSession),
              },
            ],
          ],
          null,
        );
        return (
          <PopMenu
            label={t("sessionMenu.more", { ns: "common" })}
            items={moreItems}
            anchor={moreMenu.anchor}
            keyboard={moreMenu.keyboard}
            align="right"
            onClose={() => setMoreMenu(null)}
          />
        );
      })()}
    </>
  );

  if (!activeSessionId && !starting) {
    const newPlaceholder = who === "her"
      ? t("chat.placeholder", { ns: "her", name: "Her" })
      : signedOutAgentId
        ? t("launch.signedOutPlaceholder", { agent: codingAgentTitle(signedOutAgentId) })
        : agentEmpty
          ? t("launch.emptyAgentPlaceholder")
          : t("launch.promptPlaceholder");
    return (
      <>
        <div className="ctool drag">{header}</div>
        <div className="dwrap th th-new" data-who={who} data-mood={newSessionMood} data-testid="thread-page">
          <Aurora />
          <div className="dmain" data-testid="thread-launch-card">
            {ask}
            {!bothEmpty && (
              <div className="cmp-zone">
                <div className="cmp-col">
                  {slashRow}
                  {placeRow}
                  <ThreadComposer
                    {...composerProps}
                    value={prompt}
                    onChange={(v) => {
                      setDraftText(draftKey, v);
                      setSlashOpenKey(v.startsWith("/") && !v.includes(" ") ? draftKey : null);
                    }}
                    onSend={() => submitMessage()}
                    running={false}
                    sending={busySend}
                    blocked={agentEmpty}
                    placeholder={newPlaceholder}
                    attachments={attachments}
                    onAttach={handleAttachFiles}
                    onRemove={(sha) => removeDraftAttachment(draftKey, sha)}
                    offline={!machineOnline}
                  />
                </div>
              </div>
            )}
          </div>
        </div>
      </>
    );
  }

  const sidePage = activeSessionId && currentSession && hasSide ? {
    open: () => void openSide(),
    asked: currentSession.sideChat?.turnCount ?? 0,
    unread: sideUnread,
    page: (
      <QuoteShow.Provider value={(q) => (setPanelMax(panelOf(activeSessionId), false), showQuote(q))}>
        <GitMarkdownContext.Provider value={gitMarkdownCtx}>
          <People.Provider value={people}>
            <SideBar main={currentSession} archived={archived} />
            <div className="sfp-body">
              <SideChat
                main={currentSession}
                machine={targetMachine}
                providers={providers}
                projectAgents={project?.agents ?? []}
                reachable={reachable && machineOnline}
                archived={archived}
                onAttach={(files, key) => void handleAttachFiles(files, key)}
                onBring={bringBack}
                onMain={toMain}
              />
            </div>
          </People.Provider>
        </GitMarkdownContext.Provider>
      </QuoteShow.Provider>
    ),
  } : undefined;

  const activeMigration = activeSessionId ? st.migrations[activeSessionId] : undefined;
  const isMigratingNow = isMigrationActivePhase(activeMigration?.phase);
  const pendingMigId = abandonableMigrationId(currentSession?.lineage, !!activeMigration);
  const pendingMigTargetId = currentSession?.lineage?.pendingMigrationTargetMachineId || "";
  const pendingMigTargetName =
    st.machines.find((m) => m.machineId === pendingMigTargetId)?.machineName ||
    pendingMigTargetId;

  if (gone && !shared) {
    return (
      <div className="spage">
        <div className="scol">
          <GlassBar className="ctool drag" flat>{header}</GlassBar>
          <SharedGone
            name={gone.name}
            onOk={() => {
              setGoneShare(null);
              if (activeSessionId) st.leaveSession(activeSessionId);
            }}
          />
        </div>
      </div>
    );
  }

  return (
    <PdfContext.Provider value={pdf}>
    <div className={`spage ${!pane.split && (filesOpen || background) ? "bgopen" : ""}`}>
      <div className="scol">
        <GlassBar className="ctool drag" flat={!activeSessionId || !underBar}>{header}</GlassBar>
        {activeMigration && (
          <MigrationBanner
            job={activeMigration}
            onCancel={() => void st.cancelMigration(activeMigration.migrationId)}
            onRetry={() => {
              if (!currentSession) return;
              st.startMigration({
                session: currentSession,
                targetMachineId: activeMigration.targetMachineId,
                targetProjectId: activeMigration.targetProjectId,
                targetModel: activeMigration.targetModel,
                runningPolicy: activeMigration.runningPolicy,
                excludePaths: activeMigration.excludePaths,
                allowLargeTransfer: activeMigration.allowLargeTransfer,
                queuedPrompt: activeMigration.queuedPrompt,
              });
            }}
            onDismiss={() => st.dismissMigration(activeSessionId!)}
          />
        )}
        {pendingMigId && currentSession && (
          <PendingMigrationBanner
            targetMachineName={pendingMigTargetName}
            busy={abandoningMove}
            onAbandon={() => {
              setAbandoningMove(true);
              void st.abortPendingMigration(currentSession.sessionId, pendingMigId)
                .catch((e) => st.show(errorText(e)))
                .finally(() => setAbandoningMove(false));
            }}
          />
        )}
        {!activeSessionId && starting ? (
          // From Send until the machine answers, as the session's page will be: the owner's message, faded, with where it
          // is under it ("Sending…" once that takes 400 ms), or why it was not sent, with Try Again and Edit.
          <div className="dwrap th" data-testid="thread-page">
            <div className="dmain" data-testid="session-starting">
              <ChatFrame
                key="starting"
                rows={[startingRow(starting)]}
                initial={rowHeights}
                label={ts("chat.log")}
                follow={undefined}
                row={() => (
                  <UserBubble
                    text={starting.req.initialPrompt ?? ""}
                    attachments={starting.files}
                    machineId={starting.req.machineId}
                    at={starting.at}
                    waiting={!starting.refused}
                    note={starting.refused
                      ? <PromptNote kind="refused" why={starting.refused} onRetry={() => void begin({ ...starting, refused: undefined })} onEdit={editStart} />
                      : <PromptNote kind="sending" />}
                  />
                )}
                foot={<ConnectionLine machine={targetMachine} linkUp={reachable} />}
                control={(onHeight) => (
                  <ComposerZone onHeight={onHeight}>
                    <ThreadComposer
                      {...composerProps}
                      value={prompt}
                      onChange={(v) => setDraftText(draftKey, v)}
                      onSend={() => {}}
                      running={false}
                      sending
                      placeholder={t("composer.placeholderIdle")}
                      attachments={attachments}
                      onAttach={handleAttachFiles}
                      onRemove={(sha) => removeDraftAttachment(draftKey, sha)}
                      offline={!machineOnline}
                    />
                  </ComposerZone>
                )}
              />
            </div>
          </div>
        ) : (
          <div className={`dwrap th ${dock ? "dock" : ""}`} data-testid="thread-page">
            <div className="dmain">
              <ContentScope value={activeSessionId!}>
                <SessionRunContext.Provider value={codeActions}>
                <FilesHomeContext.Provider value={filesHome}>
                <GitMarkdownContext.Provider value={gitMarkdownCtx}>
                <QuoteShow.Provider value={showQuote}>
                <People.Provider value={people}>
                <ChatFrame
                  key={activeSessionId}
                  overlay={(root, rowInView, under, wheel) => {
                    reveal.current = rowInView;
                    return (
                      <>
                        <SessionTurnRail scroller={root} rows={rows} failure={failure} running={running} reveal={rowInView} dock={under} wheel={wheel} clients={st.clients} starter={session?.createdBy ?? "owner"} />
                        {/* On a machine from before quotes, Reply and 标记 say it needs an update, rather than not being there. */}
                        {activeSessionId && !archived && (
                          <SelectionPill
                            root={root}
                            canMark
                            onQuote={addQuoted}
                            onSide={canAskSide ? openSide : undefined}
                            blocked={canQuote ? undefined : () => st.show(tc("quoting.needsUpdate", { name: targetMachine?.machineName ?? "" }))}
                            testId="quote-pill"
                          />
                        )}
                        <MarkedWords root={root} quotes={quotes} />
                      </>
                    );
                  }}
                  rows={rows}
                  initial={rowHeights}
                  label={ts("chat.log")}
                  follow={currentSession?.status}
                  spoken={spoken}
                  onUnderTop={handleUnderTop}
                  onReachTop={handleReachTop}
                  unread={unread && session ? <Unread s={session} /> : undefined}
                  row={(r) =>
                    currentSession?.offlineQueued && r.it.kind === "user" ? (
                      // Queued here while its machine is offline: faded, and said under it, with Discard.
                      <UserBubble
                        text={r.it.text}
                        attachments={r.it.attachments}
                        sessionId={activeSessionId}
                        machineId={currentSession.machineId}
                        at={r.it.at}
                        waiting
                        note={<PromptNote kind="waiting" machine={targetMachine?.machineName ?? currentSession.machineId} onDiscard={discardOffline} />}
                      />
                    ) : (
                      <Row it={r.it} rowKey={r.key} end={r.end} copyText={r.copyText} live={r.live} sessionId={activeSessionId!} machineId={currentSession?.machineId} providers={providers} clients={st.clients} starter={session?.createdBy ?? "owner"} previous={r.previous} checkpoint={r.it.kind === "agent" && r.end && r.it.runId ? checkpointsByRun.get(r.it.runId) : undefined} onOpenWakeTask={handleOpenWakeTask} onRewindTurn={canRewindOrFork ? handleRewindTurn : undefined} onForkTurn={canRewindOrFork ? handleForkTurn : undefined} />
                    )
                  }
                  head={
                    <>
                      {shared && !shared.online && (
                        <div className="share-stale" data-testid="observer-offline">
                          {tsh("observer.offline", { name: sharerName, machine: shared.machineName || shared.machineId })}
                        </div>
                      )}
                      {archived && session && (
                        <div className="anote" data-testid="archived-note">
                          <Icon name="archive" className="sm" />
                          {observing ? tsh("observer.archived", { name: sharerName }) : archivedNote(session, ts)}
                          {!observing && <button className="link" onClick={() => unarchive(st, session)}>{ts("chat.unarchive")}</button>}
                        </div>
                      )}
                      {session?.importedFrom && (
                        <div className="tnote" data-testid="imported-from">
                          {ts("chat.importedFrom", { agent: codingAgentTitle(session.importedFrom.driver) })}
                          {session.importedFrom.earlierOmitted && <> · {ts("chat.earlierOmitted", { agent: codingAgentTitle(session.importedFrom.driver) })}</>}
                        </div>
                      )}
                    </>
                  }
                  foot={
                    session && (
                      <>
                        {todoWin && <TodoSpine win={todoWin} />}
                        {/* Words that only repeat a step of the checklist say nothing new: the plain word for working instead. */}
                        <ConnectionLine machine={targetMachine} linkUp={archived || (following && reachable)} work={work && todoWin && !todoWin.subFocus ? { ...work, text: t("work.working") } : work} />
                        <BackgroundLine tasks={activeBgTasks} />
                        <Stale s={session} behind={behind} />
                        {failure && (
                          <Failed
                            s={session}
                            failure={failure}
                            grant={grant}
                            onRetry={canRetryFailure ? () => void continueFailedTurn() : undefined}
                            retrying={retryingTurn}
                            recovery={recovery}
                            resetAt={resetAt}
                            agent={quotaProvider || failedProvider || undefined}
                            switchFail={switchFail}
                            onStayOnBranch={switchFail && !switchFail.busy && canRecoverHere ? () => void continueFailedTurn(undefined, switchFail.currentBranch) : undefined}
                          />
                        )}
                        {!observing && !isHerSession && !running && !busySend && dispatching === 0 && (!requestCard || isPlanReview) && rows.length > 0 && (
                          <SessionGitCapsule
                            s={session}
                            projectPath={project?.path ?? ""}
                            machineLocal={Boolean(targetMachine?.local)}
                            onAsk={archived ? undefined : askAgent}
                          />
                        )}
                      </>
                    )
                  }
                  control={observing && !collab ? (onHeight) => (
                    <ComposerZone onHeight={onHeight}>
                      {proposalCard}
                      {pendingReq && session && (
                        <div className="share-req" data-testid="observer-request">
                          <div className="share-req-lab">{tsh("observer.waitsFor", { name: sharerName })}</div>
                          <fieldset disabled className="share-ro">{requestCard}</fieldset>
                          <div className="share-req-note">{tsh("observer.onlyOwner", { name: sharerName })}</div>
                        </div>
                      )}
                      <ObserverBar name={sharerName} />
                    </ComposerZone>
                  ) : archived ? undefined : (onHeight) => {
                    // A collaborator's composer stays while a request waits for the owner (§3.3).
                    const showComposer = collab || !requestCard || isPlanReview;
                    const floatingAbove = showComposer ? (
                      <>
                        {proposalCard}
                        {queueCard}
                        {collabRequest}
                        {slashRow}
                      </>
                    ) : undefined;
                    const collabOffline = collab && !machineOnline;
                    return (
                      <ComposerZone onHeight={onHeight} above={floatingAbove}>
                        {!showComposer && proposalCard}
                        {!showComposer && queueCard}
                        {!showComposer && requestCard}
                        {showComposer && (
                          <ThreadComposer
                            {...composerProps}
                            value={prompt}
                            onChange={(v) => {
                              setDraftText(draftKey, v);
                              setSlashOpenKey(v.startsWith("/") && !v.includes(" ") ? draftKey : null);
                            }}
                            onSend={() => submitMessage()}
                            onSteer={() => submitMessage(DispatchIntent.STEER)}
                            onQueue={() => submitMessage(DispatchIntent.QUEUE)}
                            onStop={handleStop}
                            running={running}
                            liveSteer={canLiveSteer}
                            waitingInput={waitingInput}
                            sending={busySend || proposalBusy !== ""}
                            placeholder={
                              collabOffline
                                ? tsh("collab.offline", { name: sharerName, machine: shared?.machineName || shared?.machineId })
                                : isMigratingNow && activeMigration
                                ? ts("migration.composerPlaceholder", { name: activeMigration.targetMachineName })
                                : running
                                  ? (canLiveSteer ? t("composer.placeholderSteer") : t("composer.placeholderRunning"))
                                  : t("composer.placeholderIdle")
                            }
                            attachments={attachments}
                            onAttach={handleAttachFiles}
                            onRemove={(sha) => removeDraftAttachment(draftKey, sha)}
                            offline={!collab && !machineOnline}
                            blocked={collabOffline}
                            modeNote={collab ? tsh("collab.modeNote", { name: sharerName }) : undefined}
                            submitText={editingProposal ? tsh("proposal.save") : review ? tsh("proposal.submit") : undefined}
                            note={editingProposal ? tsh("proposal.editing") : review ? tsh("proposal.waitsFor", { name: sharerName }) : canAskSide && sideCommand(prompt) !== null ? ts("side.goesThere") : undefined}
                            quoted={<>
                              <PdfDraft />
                              <QuotesTray
                                quotes={quotes}
                                onChange={setQuotes}
                                replyLabel={quotes[0]?.side ? ts("side.fromSide") : quotes[0]?.own ? tc("quoting.quotingYours") : tc("quoting.quotingTheirs", { name: agentLabel })}
                                who={(q) => (q.side ? ts("side.fromSide") : q.own ? tc("quoting.yours") : tc("quoting.theirs", { name: agentLabel }))}
                                onFocus={() => (pane.root.current ?? document).querySelector<HTMLElement>('[data-testid="thread-composer-input"]')?.focus()}
                              />
                            </>}
                            sendsAlone={pdf.parts.length > 0 || sendsAlone(quotes)}
                          />
                        )}
                      </ComposerZone>
                    );
                  }}
                />
                </People.Provider>
                </QuoteShow.Provider>
                </GitMarkdownContext.Provider>
                </FilesHomeContext.Provider>
                </SessionRunContext.Provider>
              </ContentScope>
            </div>
            {info && session && <Inspector s={session} providers={providers} />}
          </div>
        )}
      </div>
      {activeSessionId && background && !filesOpen && <Beside><Background tasks={allBgTasks} onStop={observing ? undefined : handleStopBackgroundTask} /></Beside>}
      {activeSessionId && filesHome && <Beside><SidePanel key={activeSessionId} home={filesHome} running={running} ready={!filesHome.machine || filesHome.local || following} checkpoints={activeProjection?.checkpoints} changesOnly={observing} side={sidePage} /></Beside>}
    </div>
    </PdfContext.Provider>
  );
}

/** An archived session's line: what was not committed, and whether its worktree stays, once the cleanup has told. */
function archivedNote(s: Session, t: TFunction<"session">): string {
  const ws = s.workspaceStrategy;
  if (!ws || ws.mode !== Workspace.WORKTREE || ws.archiveCleanupPending) return t("chat.archived");
  const uncommitted = ws.archivedUncommittedFiles > 0 ? t("chat.archivedUncommitted", { count: ws.archivedUncommittedFiles }) : "";
  return t("chat.archived") + uncommitted + (ws.worktreeKept ? t("chat.archivedKept") : uncommitted ? "" : t("chat.archivedOnBranch"));
}

/** The one row of a session starting: the owner's message. */
function startingRow(st: Starting): ChatRow {
  const it = { kind: "user" as const, seq: 1n, text: st.req.initialPrompt ?? "", attachments: st.files, at: st.at, asker: "owner" };
  return { key: "starting", kind: "user", it, end: false, live: false, previous: undefined };
}

const STEP_TOKEN_RE = /`([^`]+)`|(\b[a-zA-Z0-9_.-]+\/[a-zA-Z0-9_./-]+|\b[a-zA-Z0-9_-]+\.(?:swift|tsx?|jsx?|go|rs|py|css|html|md|json|ya?ml|sql|db|app)\b)/g;

function withSlashBreaks(raw: string): ReactNode[] {
  const parts = raw.split("/");
  const out: ReactNode[] = [];
  for (let i = 0; i < parts.length; i++) {
    if (i > 0) out.push("/", <wbr key={`w:${i}`} />);
    if (parts[i]) out.push(parts[i]);
  }
  return out;
}

function renderStepText(text: string): ReactNode {
  const nodes: ReactNode[] = [];
  let last = 0;
  for (const m of text.matchAll(STEP_TOKEN_RE)) {
    const at = m.index ?? 0;
    if (at > last) nodes.push(text.slice(last, at));
    const token = m[1] ?? m[2] ?? m[0];
    nodes.push(
      <code key={`c:${at}`} className="th-todo-code">
        {withSlashBreaks(token)}
      </code>,
    );
    last = at + m[0].length;
  }
  if (last === 0) return text;
  if (last < text.length) nodes.push(text.slice(last));
  return nodes;
}

function TodoStepGlyph({ status }: { status: TodoStepStatus }) {
  switch (status) {
    case "in_progress":
      return <span className="th-todo-run" aria-hidden="true" />;
    case "completed":
      return <Icon name="check" className="th-todo-ic" />;
    case "skipped":
      return <Icon name="minus" className="th-todo-ic" />;
    case "failed":
      return <Icon name="x" className="th-todo-ic" />;
    default:
      return (
        <svg width="12" height="12" viewBox="0 0 14 14" fill="none" aria-hidden="true">
          <circle cx="7" cy="7" r="4.6" stroke="var(--l4)" strokeWidth="1.35" />
        </svg>
      );
  }
}

/**
 * The checklist of a session at work: the plan, and where it stands. What the session does this moment, for how long
 * and what it thinks are the working line's, under it (ConnectionLine).
 */
function TodoSpine({ win }: { win: TodoSpineWindow }) {
  const { t } = useTranslation("thread");
  const active = new Set(win.active.map((a) => a.index));
  const firstActiveIdx = win.active[0]?.index ?? 0;
  const lastActiveIdx = win.active[win.active.length - 1]?.index ?? 0;

  const segClassFor = (step: IndexedTodoStep) => {
    if (step.index < firstActiveIdx && (step.status === "completed" || step.status === "skipped")) return "traversed";
    if (step.index >= lastActiveIdx) return "future-seg";
    return "";
  };
  // Steps that run together share a rail (composer.css .par); the step before it ends its line at the rail.
  const railClassFor = (step: IndexedTodoStep) =>
    step.rail ? `par par-${step.rail}` : win.all[step.index + 1]?.rail === "first" ? "to-par" : "";

  const renderActiveNode = (step: IndexedTodoStep) => (
    <div
      key={`${step.index}:${step.text}`}
      className={`th-todo-node active ${step.status} ${segClassFor(step)} ${railClassFor(step)}`}
      data-status={step.status}
      data-testid={`thread-todo-step-${step.index}`}
      title={step.rail ? t("todo.parallel") : undefined}
    >
      <span className="th-todo-g">
        <TodoStepGlyph status={step.status} />
      </span>
      <div className="th-todo-main">
        {renderStepText(step.text)}
        {step.status !== "failed" && <span className="th-todo-meta">{`${step.index + 1}/${win.total}`}</span>}
      </div>
    </div>
  );

  const renderPassiveNode = (step: IndexedTodoStep) => (
    <div
      key={`${step.index}:${step.text}`}
      className={`th-todo-node ${step.status} ${segClassFor(step)} ${railClassFor(step)}`}
      data-status={step.status}
      data-testid={`thread-todo-step-${step.index}`}
    >
      <span className="th-todo-g">
        <TodoStepGlyph status={step.status} />
      </span>
      <div className="th-todo-row-txt">
        {renderStepText(step.text)}
        {step.status === "skipped" && <span className="th-todo-chip skip">{t("todo.skipped")}</span>}
      </div>
    </div>
  );

  return (
    <div className="th-todo" role="region" aria-label={t("todo.label")} data-testid="thread-todo-card">
      {win.all.map((step) => (active.has(step.index) ? renderActiveNode(step) : renderPassiveNode(step)))}
    </div>
  );
}

/** The box at the bottom of the conversation, as Her's (her.css .cmp-zone), telling the conversation how much of it it covers. */
function ComposerZone({ onHeight, above, children }: { onHeight: (h: number) => void; above?: ReactNode; children: ReactNode }) {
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
    <div className="cmp-zone cmp-split" ref={ref}>
      <div className="cmp-float"><div className="cmp-col">{above}</div></div>
      <div className="cmp-dock"><div className="cmp-col">{children}</div></div>
    </div>
  );
}
