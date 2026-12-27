// Rich nominal DTO projections and state controllers wrapping @hermesh/core/* and @hermesh/her-client
// for HarmonyOS ArkTS UI surfaces: incremental World state reducer, grouped/nested session trees,
// unread & 1200ms dwell SeenTracker persistence, New Session composer & project-group catalogs,
// full folded SessionDetail transcript/requests/collaboration/publish/migration projection,
// directory-grouped unified diff changes, and personal agent GrantScope editor helpers.

import { RuntimeMode, ShareRole, Workspace } from "@hermesh/proto/identity";
import type { Client, GrantSpec, Machine, Project, SharePerson } from "@hermesh/proto/local";
import { PublishMode, type PublishedSessionViewer } from "@hermesh/proto/publish";
import {
  ActorKind,
  ApprovalDecision,
  BackgroundTaskKind,
  BackgroundTaskStatus,
  FailureKind,
  OptionDescriptorType,
  ProposalStatus,
  PullRequestState,
  RunStatus,
  RuntimeRequestKind,
  RuntimeRequestStatus,
  SessionStatus,
  TurnItemKind,
  WorkspaceAction,
  type BackgroundTask,
  type Checkpoint,
  type MessageProposal,
  type ProviderInstance,
  type Run,
  type RuntimeRequest,
  type Session,
  type SessionProjection,
} from "@hermesh/proto/session";
import {
  SCRATCH_PROJECT,
  agentPresenceOf,
  busyInPlaceSession,
  crossProviderSwitchFrom,
  pickAgentMachine,
  projectOnMachine,
  projectWorktree,
  providerUnusable,
  providersForRole,
  reasoningOf,
  selectModel,
  selectionTitle,
  withReasoning,
} from "@hermesh/core/composer";
import {
  groupChangedFiles,
  groupChangesByRepo,
  parseUnifiedDiff,
  shouldHideChangeFootnote,
  type ChangedFileEntry,
  type ChangedRepoGroup,
  type DiffFile,
} from "@hermesh/core/diff";
import {
  groupBranches,
  groupDefaultMembers,
  groupsWith,
  isProjectGroup,
  machineCan,
} from "@hermesh/core/groups";
import { modelTitle } from "@hermesh/core/machines";
import {
  evaluateContinueOnMenu,
  evaluateMigrationTarget,
  matchTargetProject,
  type MigrationBlockReason,
} from "@hermesh/core/migration";
import {
  addedTo,
  asksOf,
  canPublish,
  newerTurns,
  pageOf,
} from "@hermesh/core/published";
import {
  defaultScope,
  scopeComplete,
  scopeOfClient,
  scopeSpec,
  ttlChoices,
  type ScopeChoice,
} from "@hermesh/core/scope";
import { SeenTracker } from "@hermesh/core/seen";
import {
  HER_AGENT,
  HER_SECTION,
  SECTION_EXPAND_STEP,
  SECTION_INITIAL_LIMIT,
  bucketTitle,
  childrenOf,
  dateOf,
  diffBarBlocks,
  displayTitle,
  filterMatches,
  hasUntrackedPushedBranch,
  herChildren,
  herParentOf,
  isActive,
  isChannelPlace,
  isFailed,
  isHerConversation,
  isQueuePaused,
  isTreeArchivable,
  needsAttention,
  primarySessionPullRequest,
  searchSessions,
  sectionNewTarget,
  sessionFilter,
  sessionGitMark,
  sessionPullRequests,
  sessionSections,
  sessionView,
  sliceChildren,
  sliceSectionSessions,
  treeMark,
  treeStatus,
  updatedDate,
  type SessionBucket,
  type SessionSection,
  type SessionView,
} from "@hermesh/core/sessions";
import {
  groupSteps,
  replyEnds,
  stepSummary,
  toolObject,
  toolVerb,
  turnReplies,
  turnTimeLine,
} from "@hermesh/core/steps";
import {
  agoText,
  clockText,
  elapsedSeconds,
  failureAdvice,
  failureHeadline,
  failureTitle,
  listTime,
  minutesLeft,
  phaseText,
  statusTitle,
  toolSummary,
} from "@hermesh/core/text";
import {
  ORDERED_RUNTIME_MODES,
  activeBackgroundTasksOf,
  applySessionEvent,
  backgroundTasksOf,
  clampRuntimeMode,
  composerPrimaryAction,
  cycleReasoningSelection,
  defaultModelSelectionFor,
  findModelEntry,
  findProviderInstance,
  isRuntimeModeAllowed,
  isSessionRunningOrWaiting,
  mergeSessionProjectionPage,
  paginateSessionProjection,
  pendingRequestOf,
  queuedRunSender,
  queuedRunText,
  queuedRunsOf,
  shownProposal,
  toggleInteractionMode,
} from "@hermesh/core/threads";
import {
  activeTodoSteps,
  failedWorkspaceSwitch,
  interruptAttribution,
  isInterruption,
  liveReasoningText,
  parseOptionLabel,
  parseTransientRetry,
  resolutionTitle,
  sessionFailure,
  sessionFocusText,
  sessionLiveReplies,
  sessionQuestion,
  sessionTranscript,
  sessionWaitKind,
  sessionWork,
  settledQuestionRows,
  switchEndpointLabel,
  windowTodoSteps,
  workspaceDetails,
  workspaceSwitchFailureCopy,
  workspaceTitle,
  type TodoSpineWindow,
  type TodoStepView,
  type TranscriptActorKind,
} from "@hermesh/core/transcript";
import {
  finishedTurns,
  isCleanlyCompleted,
  parseSessionReadState,
  reconcileSessionReadState,
  unreadCompletedSessionIds,
  type SessionReadState,
} from "@hermesh/core/unread";
import {
  applyWatch,
  emptyWorld,
  removedSharedSessionIds,
  stateKnown,
  unreachableMachines,
  withKnownState,
  type World,
} from "@hermesh/core/world";
import {
  deliverableLabel,
  scanReplyDeliverables,
  type DeliverableKind,
} from "@hermesh/her-client";
import { quickAnswerable } from "./notice.ts";
import { cleanClientDisplayLabel } from "./linksAndStats.ts";
import { codingAgentTitle } from "./signingPreview.ts";
import { L, formatDateTime, sessionsL } from "./strings.ts";

// --- 1. World State Reducer & Unreachable Banner ---

export {
  SCRATCH_PROJECT,
  SECTION_EXPAND_STEP,
  SECTION_INITIAL_LIMIT,
  applySessionEvent,
  applyWatch,
  composerPrimaryAction,
  crossProviderSwitchFrom,
  cycleReasoningSelection,
  emptyWorld,
  evaluateContinueOnMenu,
  mergeSessionProjectionPage,
  paginateSessionProjection,
  phaseText,
  pickAgentMachine,
  projectOnMachine,
  removedSharedSessionIds,
  selectModel,
  stateKnown,
  statusTitle,
  toggleInteractionMode,
  unreachableMachines,
  withKnownState,
  withReasoning,
  type ChangedFileEntry,
  type ChangedRepoGroup,
  type MigrationBlockReason,
  type SessionReadState,
  type TodoSpineWindow,
  type TodoStepView,
  type World,
};

export interface UnreachableMachineItemDto {
  machineId: string;
  machineName: string;
  online: boolean;
  error: string;
  lastSeenSec: number;
}

export interface UnreachableBannerDto {
  count: number;
  headline: string;
  detail: string;
  targetMachineId: string;
  machineNames: string[];
  items: UnreachableMachineItemDto[];
}

function stripBoldMarkdown(text: string): string {
  return text.replace(/\*\*([^*]+)\*\*/g, "$1");
}

function resolveMachineName(world: Pick<World, "machines" | "sharing">, machineId: string): string {
  const hit = world.machines.find((m) => m.machineId === machineId);
  if (hit) {
    return hit.machineName || hit.status?.name || machineId.slice(0, 12);
  }
  const shared = world.sharing?.sharedWithMe.find((s) => s.machineId === machineId && s.machineName !== "");
  if (shared) return shared.machineName;
  return machineId.slice(0, 12);
}

function resolveSenderName(world: Pick<World, "clients" | "sharing">, senderId: string): string {
  if (!senderId || senderId === "owner") return sessionsL("You");
  if (senderId === HER_AGENT) return "Her";
  const client = world.clients.find((c) => c.clientId === senderId);
  if (client) {
    if (client.herMachineId && client.herMachineId.length > 0) return "Her";
    const raw = client.label || client.spec?.label || "";
    return raw ? cleanClientDisplayLabel(raw) : senderId.slice(0, 12);
  }
  const shared = world.sharing?.shares.find((s) => s.person?.ownerId === senderId);
  if (shared?.person?.name) return shared.person.name;
  return senderId.slice(0, 12);
}

export function projectUnreachableBanner(
  machines: readonly Machine[],
  now: Date = new Date(),
): UnreachableBannerDto | null {
  const gone = unreachableMachines([...machines]);
  if (gone.length === 0) return null;

  const items: UnreachableMachineItemDto[] = gone.map((u) => {
    const m = machines.find((x) => x.machineId === u.machineId);
    const seenDate = dateOf(m?.lastSeen);
    return {
      machineId: u.machineId,
      machineName: u.machineName || m?.machineName || m?.status?.name || u.machineId.slice(0, 12),
      online: m?.online === true,
      error: u.error,
      lastSeenSec: seenDate ? Math.floor(seenDate.getTime() / 1000) : 0,
    };
  });

  const names = items.map((it) => it.machineName);
  let headline: string;
  let detail: string;
  if (items.length > 1) {
    headline = stripBoldMarkdown(
      L("**%lld machines can’t be reached**; their sessions can’t be shown for now", items.length),
    );
    detail = names.join(", ");
  } else {
    const first = items[0]!;
    headline = stripBoldMarkdown(
      first.online
        ? L("**%@ isn’t responding**; its sessions may be missing", first.machineName)
        : L("**%@ is offline**; its sessions can’t be shown for now", first.machineName),
    );
    if (first.online) {
      detail = L("Retrying");
    } else if (first.lastSeenSec > 0) {
      detail = L(
        "Last online %@ · they’ll appear once it reconnects",
        agoText(new Date(first.lastSeenSec * 1000), now),
      );
    } else {
      detail = L("They’ll appear once it reconnects");
    }
  }

  return {
    count: items.length,
    headline,
    detail,
    targetMachineId: items.length === 1 ? items[0]!.machineId : "",
    machineNames: names,
    items,
  };
}

// --- 2. Sessions Hub & Drawer Grouping / Trees / Unread / Search ---

export interface SessionListOptionsDto {
  grouping: string;
  sort: string;
  sortMode?: string;
  newestFirst?: boolean;
  nest: boolean;
  showArchived: boolean;
}

export type SessionRowStatusKind = "running" | "waiting" | "idle" | "failed" | "archived" | "unknown";

export interface SessionTreeRowDto {
  sessionId: string;
  machineId: string;
  machineName: string;
  projectId: string;
  title: string;
  subtitle: string;
  timeText: string;
  agent: string;
  agentTitle: string;
  model: string;
  branch: string;
  status: SessionRowStatusKind;
  isHer: boolean;
  isChannelPlace: boolean;
  unread: boolean;
  pinned: boolean;
  needsAttention: boolean;
  isFailed: boolean;
  isActive: boolean;
  isArchivable: boolean;
  pendingProposals: number;
  gitMarkKind: "" | "pr" | "branch";
  gitPrNumber: number;
  gitPrState: string;
  gitPrUrl: string;
  diffBlocks: string[];
  filesChanged: number;
  insertions: number;
  deletions: number;
  indentLevel: 0 | 1;
  childCount: number;
  hiddenChildCount: number;
  parentSessionId: string;
  collapsedMark: "" | "waiting" | "failed" | "unread";
}

export interface SessionSectionDto {
  key: string;
  title: string;
  grouping: string;
  totalCount: number;
  hiddenCount: number;
  urgentMark: string;
  canStartScoped: boolean;
  targetMachineId: string;
  targetProjectId: string;
  targetAgent: string;
  rows: SessionTreeRowDto[];
}

function mapPullRequestState(state: PullRequestState): string {
  switch (state) {
    case PullRequestState.OPEN:
      return "open";
    case PullRequestState.DRAFT:
      return "draft";
    case PullRequestState.MERGED:
      return "merged";
    case PullRequestState.CLOSED:
      return "closed";
    case PullRequestState.UNSPECIFIED:
      return "";
  }
}

function mapRowStatus(s: Session): SessionRowStatusKind {
  if (s.status === SessionStatus.ARCHIVED || s.archivedAt !== undefined) return "archived";
  if (s.status === SessionStatus.UNSPECIFIED) return "unknown";
  if (s.status === SessionStatus.WAITING_INPUT || isQueuePaused(s)) return "waiting";
  if (isFailed(s)) return "failed";
  if (isActive(s)) return "running";
  return "idle";
}

function formatSessionSubtitle(world: World, s: Session): string {
  const machineName = resolveMachineName(world, s.machineId);
  const her = isHerConversation(s);
  let base: string;
  if (her) {
    const placeName = isChannelPlace(s) ? (s.herSource?.placeName ?? "") : "";
    base = placeName.length > 0 ? `${placeName} · ${machineName}` : machineName;
  } else {
    const projectTitle =
      s.projectId === SCRATCH_PROJECT ? L("Temporary Workspace") : s.projectId;
    base = projectTitle.length > 0 ? `${projectTitle} · ${machineName}` : machineName;
  }
  const currentTool = (s.progress?.currentTool ?? "").trim();
  if (isActive(s) && !needsAttention(s) && currentTool.length > 0) {
    return base.length > 0 ? `${currentTool} · ${base}` : currentTool;
  }
  return base;
}

function formatSessionTimeText(s: Session, now: Date): string {
  const started = dateOf(s.progress?.turnStartedAt);
  if (s.status === SessionStatus.RUNNING && started) {
    return clockText(Math.max(0, elapsedSeconds(started, now)));
  }
  return listTime(updatedDate(s), now);
}

function buildSessionTreeRow(
  world: World,
  s: Session,
  opts: {
    indentLevel: 0 | 1;
    allChildren: readonly Session[];
    hiddenChildCount: number;
    unreadIds: ReadonlySet<string>;
    collapsedMark: "" | "waiting" | "failed" | "unread";
    now: Date;
  },
): SessionTreeRowDto {
  const ds = s.progress?.diffStat;
  const filesChanged = ds?.filesChanged ?? 0;
  const insertions = ds?.insertions ?? 0;
  const deletions = ds?.deletions ?? 0;

  const gitMark = sessionGitMark(s);
  const prs = sessionPullRequests(s.gitStatus);
  const primaryPr = primarySessionPullRequest(prs);
  const untrackedBranch = hasUntrackedPushedBranch(s.gitStatus, prs);

  let gitMarkKind: "" | "pr" | "branch" = "";
  if (gitMark !== null) {
    gitMarkKind = primaryPr && !untrackedBranch ? "pr" : "branch";
  }

  const her = isHerConversation(s);
  const modelSlug = s.modelSelection?.model || s.model || "";
  const machine = world.machines.find((m) => m.machineId === s.machineId);
  const agentModels = machine?.status?.agents.find((a) => a.name === (s.modelSelection?.instanceId || s.agent))?.models;

  return {
    sessionId: s.sessionId,
    machineId: s.machineId,
    machineName: resolveMachineName(world, s.machineId),
    projectId: s.projectId,
    title: displayTitle(s),
    subtitle: formatSessionSubtitle(world, s),
    timeText: formatSessionTimeText(s, opts.now),
    agent: s.agent,
    agentTitle: her ? "Her" : codingAgentTitle(s.agent),
    model: modelSlug ? modelTitle(modelSlug, agentModels) : "",
    branch: s.gitStatus?.branch || s.branch || "",
    status: mapRowStatus(s),
    isHer: her,
    isChannelPlace: isChannelPlace(s),
    unread: opts.unreadIds.has(s.sessionId),
    pinned: s.pinned,
    needsAttention: needsAttention(s),
    isFailed: isFailed(s),
    isActive: isActive(s),
    isArchivable: isTreeArchivable(s, opts.allChildren),
    pendingProposals: s.pendingProposals,
    gitMarkKind,
    gitPrNumber: primaryPr && !untrackedBranch ? primaryPr.number : 0,
    gitPrState: primaryPr && !untrackedBranch ? mapPullRequestState(primaryPr.state) : "",
    gitPrUrl: primaryPr && !untrackedBranch ? primaryPr.url : "",
    diffBlocks: [...diffBarBlocks(insertions, deletions)],
    filesChanged,
    insertions,
    deletions,
    indentLevel: opts.indentLevel,
    childCount: opts.indentLevel === 0 ? opts.allChildren.length : 0,
    hiddenChildCount: opts.hiddenChildCount,
    parentSessionId: herParentOf(s) ?? "",
    collapsedMark: opts.collapsedMark,
  };
}

function resolveSectionTitle(world: World, sec: SessionSection): string {
  switch (sec.grouping) {
    case "project":
      if (sec.key === HER_SECTION) return "Her";
      if (sec.key === SCRATCH_PROJECT) return L("Temporary Workspace");
      return sec.key;
    case "agent":
      return sec.key === HER_AGENT ? "Her" : codingAgentTitle(sec.key);
    case "machine":
      return resolveMachineName(world, sec.key);
    case "sender":
      return resolveSenderName(world, sec.key);
    case "pinned":
    case "archived":
    case "status":
    case "date":
      return bucketTitle(sec.key as SessionBucket);
  }
}

function computeSectionUrgentMark(
  sessions: readonly Session[],
  allTrees: ReadonlyMap<string, readonly Session[]>,
  unreadIds: ReadonlySet<string>,
): string {
  let hasFailed = false;
  let hasRunning = false;
  let hasUnread = false;
  for (const s of sessions) {
    const kids = allTrees.get(s.sessionId) ?? [];
    const mark = treeMark(s, kids, unreadIds);
    if (mark === "waiting") return "waiting";
    if (mark === "failed") hasFailed = true;
    if (treeStatus(s, kids) === "active") hasRunning = true;
    if (mark === "unread") hasUnread = true;
  }
  if (hasFailed) return "failed";
  if (hasRunning) return "running";
  if (hasUnread) return "unread";
  return "";
}

export function projectSessionSections(
  world: World,
  opts: SessionListOptionsDto,
  expandedSections: ReadonlySet<string>,
  expandedParents: ReadonlySet<string>,
  unreadIds: ReadonlySet<string>,
  selectedSessionId?: string,
  now?: Date,
): SessionSectionDto[] {
  const currentNow = now ?? new Date();
  const knownSessions = withKnownState(world.sessions, world.machines);
  const rawSort = (opts.sortMode ?? opts.sort ?? "default").trim().toLowerCase();
  const isAsc = opts.newestFirst === false || rawSort.endsWith("_asc");
  const baseSort = rawSort.replace(/_(asc|desc)$/, "");
  const normSort: SessionView["sort"] =
    baseSort === "created"
      ? "created"
      : baseSort === "updated" || baseSort === "active"
        ? "updated"
        : "default";
  const view = sessionView({
    group: opts.grouping as SessionView["group"],
    sort: normSort,
    newestFirst: !isAsc,
    nest: opts.nest,
  });

  const sections = sessionSections(knownSessions, view, {
    archived: opts.showArchived,
    now: currentNow,
    machines: world.machines.map((m) => m.machineId),
    includeEmptyMachines: view.group === "machine",
    alwaysActive: true,
    her: world.clients.filter((c) => c.herMachineId !== "").map((c) => c.clientId),
  });
  const allTrees = herChildren(knownSessions);
  const nestedTrees = childrenOf(knownSessions, view);

  return sections.map((sec) => {
    const compoundKey = `${sec.grouping}:${sec.key}`;
    const isSectionExpanded = expandedSections.has(compoundKey) || expandedSections.has(sec.key);
    const limit = isSectionExpanded ? sec.sessions.length : SECTION_INITIAL_LIMIT;
    const slice = sliceSectionSessions(sec.sessions, sec.grouping, limit, selectedSessionId, allTrees);
    const target = sectionNewTarget(sec, {
      projects: world.projects,
      machines: world.machines,
    });

    const rows: SessionTreeRowDto[] = [];
    for (const s of slice.visible) {
      const nestedKids = nestedTrees.get(s.sessionId) ?? [];
      const allKids = allTrees.get(s.sessionId) ?? [];

      if (nestedKids.length === 0) {
        const flatMark = allKids.length > 0 ? (treeMark(s, allKids, unreadIds) ?? "") : "";
        rows.push(
          buildSessionTreeRow(world, s, {
            indentLevel: 0,
            allChildren: allKids,
            hiddenChildCount: 0,
            unreadIds,
            collapsedMark: flatMark,
            now: currentNow,
          }),
        );
        continue;
      }

      const treeCollapsed = expandedParents.has(`collapsed:${s.sessionId}`);
      if (treeCollapsed) {
        rows.push(
          buildSessionTreeRow(world, s, {
            indentLevel: 0,
            allChildren: nestedKids,
            hiddenChildCount: nestedKids.length,
            unreadIds,
            collapsedMark: treeMark(s, nestedKids, unreadIds) ?? "",
            now: currentNow,
          }),
        );
        continue;
      }

      const childSlice = sliceChildren(
        nestedKids,
        expandedParents.has(s.sessionId),
        selectedSessionId,
      );
      rows.push(
        buildSessionTreeRow(world, s, {
          indentLevel: 0,
          allChildren: nestedKids,
          hiddenChildCount: childSlice.hiddenCount,
          unreadIds,
          collapsedMark: "",
          now: currentNow,
        }),
      );
      for (const child of childSlice.visible) {
        rows.push(
          buildSessionTreeRow(world, child, {
            indentLevel: 1,
            allChildren: [],
            hiddenChildCount: 0,
            unreadIds,
            collapsedMark: "",
            now: currentNow,
          }),
        );
      }
    }

    return {
      key: compoundKey,
      title: resolveSectionTitle(world, sec),
      grouping: sec.grouping,
      totalCount: sec.sessions.length,
      hiddenCount: slice.hiddenCount,
      urgentMark: computeSectionUrgentMark(sec.sessions, allTrees, unreadIds),
      canStartScoped: target !== undefined,
      targetMachineId: target?.machineId ?? target?.preferredMachineId ?? "",
      targetProjectId: target?.projectId ?? target?.fallbackProjectId ?? "",
      targetAgent: target?.agentId ?? "",
      rows,
    };
  });
}

export interface SessionSearchFilterDto {
  status?: string;
  projectId?: string;
  agent?: string;
  machineId?: string;
  includeArchived?: boolean;
}

function matchesStatusFilter(
  s: Session,
  statusFilter: string | undefined,
  includeArchived: boolean = false,
): boolean {
  if (!statusFilter || statusFilter === "" || statusFilter === "all") {
    return includeArchived || s.status !== SessionStatus.ARCHIVED;
  }
  switch (statusFilter) {
    case "attention":
      return needsAttention(s);
    case "waiting":
      return s.status === SessionStatus.WAITING_INPUT || isQueuePaused(s);
    case "active":
    case "running":
      return isActive(s);
    case "failed":
      return isFailed(s);
    case "archived":
      return s.status === SessionStatus.ARCHIVED;
    case "done":
    case "idle":
      return !needsAttention(s) && !isActive(s) && (includeArchived || s.status !== SessionStatus.ARCHIVED);
    default:
      return includeArchived || s.status !== SessionStatus.ARCHIVED;
  }
}

export function countArchivedSearchMatches(
  world: World,
  query: string,
  filter: SessionSearchFilterDto = {},
): number {
  const knownSessions = withKnownState(world.sessions, world.machines);
  const sf = sessionFilter({
    project: filter.projectId ?? "",
    agent: filter.agent ?? "",
    machine: filter.machineId ?? "",
    archived: true,
  });
  const searchableText = (s: Session): string =>
    [
      displayTitle(s),
      s.projectId,
      resolveSenderName(world, s.createdBy),
      resolveMachineName(world, s.machineId),
      isHerConversation(s) ? "Her" : codingAgentTitle(s.agent),
      s.agent,
      s.gitStatus?.branch || s.branch,
      s.progress?.lastMessageExcerpt ?? "",
    ].join(" ");
  return searchSessions(knownSessions, query, sf, searchableText).filter(
    (s) => s.status === SessionStatus.ARCHIVED,
  ).length;
}

export function filterAndSearchSessions(
  world: World,
  query: string,
  filter: SessionSearchFilterDto,
  remoteHits?: readonly { sessionId: string; snippet: string }[],
  unreadIds: ReadonlySet<string> = new Set(),
  now: Date = new Date(),
): Array<SessionTreeRowDto & { snippet: string }> {
  const knownSessions = withKnownState(world.sessions, world.machines);
  const allTrees = herChildren(knownSessions);
  const snippetById = new Map<string, string>();
  for (const hit of remoteHits ?? []) {
    if (hit.sessionId) snippetById.set(hit.sessionId, hit.snippet);
  }

  const includeArchived = filter.status === "archived" || filter.includeArchived === true;
  const sf = sessionFilter({
    project: filter.projectId ?? "",
    agent: filter.agent ?? "",
    machine: filter.machineId ?? "",
    archived: includeArchived,
  });

  const searchableText = (s: Session): string =>
    [
      displayTitle(s),
      s.projectId,
      resolveSenderName(world, s.createdBy),
      resolveMachineName(world, s.machineId),
      isHerConversation(s) ? "Her" : codingAgentTitle(s.agent),
      s.agent,
      s.gitStatus?.branch || s.branch,
      s.progress?.lastMessageExcerpt ?? "",
      snippetById.get(s.sessionId) ?? "",
    ].join(" ");

  const localMatched = searchSessions(knownSessions, query, sf, searchableText);
  const matchedIds = new Set(localMatched.map((s) => s.sessionId));

  // Ensure FTS remote hits that passed entity filters are included even when tokenized differently.
  const combined = [...localMatched];
  if (snippetById.size > 0) {
    for (const s of knownSessions) {
      if (
        !matchedIds.has(s.sessionId) &&
        snippetById.has(s.sessionId) &&
        (sf.archived || s.status !== SessionStatus.ARCHIVED) &&
        filterMatches(sf, s)
      ) {
        combined.push(s);
      }
    }
  }

  return combined
    .filter((s) => matchesStatusFilter(s, filter.status, includeArchived))
    .map((s) => {
      const kids = allTrees.get(s.sessionId) ?? [];
      const row = buildSessionTreeRow(world, s, {
        indentLevel: herParentOf(s) ? 1 : 0,
        allChildren: kids,
        hiddenChildCount: 0,
        unreadIds,
        collapsedMark: kids.length > 0 ? (treeMark(s, kids, unreadIds) ?? "") : "",
        now,
      });
      const snippet = snippetById.get(s.sessionId) || s.progress?.lastMessageExcerpt || "";
      return { ...row, snippet };
    });
}

// --- SessionReadTracker (SeenTracker + Unread Watermark + 1200ms Dwell) ---

export interface MarkSeenTriggerDto {
  machineId: string;
  sessionId: string;
  turns: number;
}

export interface SessionReadTrackerOptions {
  initialJson?: string | null;
  dwellMs?: number;
  onMarkSeen?: (trigger: MarkSeenTriggerDto) => void;
  onPersist?: (serializedJson: string) => void;
}

export class SessionReadTracker {
  static readonly DEFAULT_DWELL_MS = 1200;

  private readState: SessionReadState | null = null;
  private readonly seen = new SeenTracker();
  private readonly dwellMs: number;
  private readonly onMarkSeen?: (trigger: MarkSeenTriggerDto) => void;
  private readonly onPersist?: (serializedJson: string) => void;
  private viewedSession: Session | undefined;
  private foreground = true;
  private dwellTimer: ReturnType<typeof setTimeout> | null = null;

  constructor(opts: SessionReadTrackerOptions = {}) {
    this.dwellMs = opts.dwellMs ?? SessionReadTracker.DEFAULT_DWELL_MS;
    this.onMarkSeen = opts.onMarkSeen;
    this.onPersist = opts.onPersist;
    if (opts.initialJson) {
      this.loadFromJson(opts.initialJson);
    }
  }

  loadFromJson(rawJson: string | null | undefined): boolean {
    if (!rawJson) return false;
    try {
      const parsed: unknown = JSON.parse(rawJson);
      const state = parseSessionReadState(parsed);
      if (state) {
        this.readState = state;
        return true;
      }
    } catch {
      // Corrupt persisted JSON resets cleanly on the next reconcile pass.
    }
    return false;
  }

  toJson(): string {
    return this.readState ? JSON.stringify(this.readState) : "";
  }

  getState(): SessionReadState | null {
    return this.readState;
  }

  isSessionCleanlyCompleted(session: Session, children?: readonly Session[]): boolean {
    return isCleanlyCompleted(session, children);
  }

  finishedTurnsOf(session: Session): number {
    return finishedTurns(session);
  }

  unreadIds(sessions: readonly Session[]): Set<string> {
    return unreadCompletedSessionIds(sessions, this.readState);
  }

  reconcile(
    sessions: readonly Session[],
    opts?: {
      nowMs?: number;
      viewedSessionId?: string | null;
      foreground?: boolean;
      deletedIds?: readonly string[];
    },
  ): { unreadIds: Set<string>; changed: boolean; serializedJson: string } {
    const nowMs = opts?.nowMs ?? Date.now();
    if (opts?.foreground !== undefined) {
      this.foreground = opts.foreground;
    }
    const viewedSessionId =
      opts?.viewedSessionId !== undefined ? opts.viewedSessionId : (this.viewedSession?.sessionId ?? null);

    const res = reconcileSessionReadState(this.readState, sessions, {
      nowMs,
      viewedSessionId,
      foreground: this.foreground,
      deletedIds: opts?.deletedIds,
    });
    this.readState = res.state;
    const serializedJson = this.toJson();
    if (res.changed && this.onPersist) {
      this.onPersist(serializedJson);
    }

    if (this.viewedSession) {
      const updated = sessions.find((s) => s.sessionId === this.viewedSession?.sessionId);
      if (updated) {
        this.viewedSession = updated;
        if (this.foreground) {
          this.evaluateDwell(updated, nowMs);
        }
      }
    }

    return {
      unreadIds: unreadCompletedSessionIds(sessions, this.readState),
      changed: res.changed,
      serializedJson,
    };
  }

  setForeground(foreground: boolean, nowMs: number = Date.now()): void {
    this.foreground = foreground;
    if (!foreground) {
      this.clearDwellTimer();
      return;
    }
    if (this.viewedSession) {
      this.seen.input(nowMs);
      this.evaluateDwell(this.viewedSession, nowMs);
    }
  }

  beginViewing(session: Session | undefined, nowMs: number = Date.now()): void {
    this.clearDwellTimer();
    this.viewedSession = session;
    if (!session) {
      this.seen.view(undefined, nowMs);
      return;
    }
    this.seen.input(nowMs);
    if (this.foreground) {
      this.evaluateDwell(session, nowMs);
    }
  }

  recordInteraction(nowMs: number = Date.now()): void {
    if (!this.foreground || !this.viewedSession) return;
    const hit = this.seen.input(nowMs);
    if (hit) {
      this.scheduleDwellTrigger({
        machineId: this.viewedSession.machineId,
        sessionId: hit.sessionId,
        turns: hit.turns,
      });
    }
  }

  stopViewing(nowMs: number = Date.now()): void {
    this.clearDwellTimer();
    this.viewedSession = undefined;
    this.seen.view(undefined, nowMs);
  }

  dispose(): void {
    this.stopViewing();
  }

  private evaluateDwell(session: Session, nowMs: number): void {
    const hit = this.seen.view(session, nowMs);
    if (hit) {
      this.scheduleDwellTrigger({
        machineId: session.machineId,
        sessionId: hit.sessionId,
        turns: hit.turns,
      });
    }
  }

  private scheduleDwellTrigger(trigger: MarkSeenTriggerDto): void {
    this.clearDwellTimer();
    this.dwellTimer = setTimeout(() => {
      this.dwellTimer = null;
      if (!this.foreground || this.viewedSession?.sessionId !== trigger.sessionId) return;
      if (this.readState) {
        const cur = this.readState.seenTurns[trigger.sessionId] ?? 0;
        if (trigger.turns > cur) {
          this.readState = {
            baselineMs: this.readState.baselineMs,
            seenTurns: { ...this.readState.seenTurns, [trigger.sessionId]: trigger.turns },
          };
          this.onPersist?.(this.toJson());
        }
      }
      this.onMarkSeen?.(trigger);
    }, this.dwellMs);
  }

  private clearDwellTimer(): void {
    if (this.dwellTimer !== null) {
      clearTimeout(this.dwellTimer);
      this.dwellTimer = null;
    }
  }
}

// --- 3. New Session & Project Groups Helpers ---

export interface ComposerReasoningChoiceDto {
  id: string;
  label: string;
  description: string;
  isDefault: boolean;
}

export interface ComposerModelDto {
  slug: string;
  name: string;
  shortName: string;
  badge: string;
  isDefault: boolean;
  isCustom: boolean;
  isLegacy: boolean;
  reasoningOptionId: string;
  defaultReasoning: string;
  reasoningChoices: ComposerReasoningChoiceDto[];
}

export interface ComposerProviderDto {
  instanceId: string;
  displayName: string;
  driver: string;
  enabled: boolean;
  installed: boolean;
  authenticated: boolean;
  unusableReason: "" | "notInstalled" | "signedOut" | "notForProject" | "off";
  version: string;
  supportsImages: boolean;
  supportsFiles: boolean;
  supportsLiveSteer: boolean;
  supportedRuntimeModes: string[];
  defaultModelSlug: string;
  models: ComposerModelDto[];
}

export interface ComposerProjectMemberDto {
  projectId: string;
  offByDefault: boolean;
  defaultIncluded: boolean;
  defaultBranch: string;
  path: string;
}

export interface ComposerBranchDto {
  name: string;
  isDefault: boolean;
  memberProjectIds: string[];
}

export interface ComposerProjectGroupSummaryDto {
  projectId: string;
  description: string;
  memberProjectIds: string[];
  defaultMemberIds: string[];
  containsCurrentProject: boolean;
}

export interface ComposerCatalogDto {
  machineId: string;
  machineName: string;
  machineOnline: boolean;
  projectId: string;
  roleIsHer: boolean;
  selectedProviderId: string;
  selectedModelSlug: string;
  selectedModelTitle: string;
  reasoningOptionId: string;
  selectedReasoningEffort: string;
  reasoningEfforts: ComposerReasoningChoiceDto[];
  maxRuntimeMode: string;
  defaultRuntimeMode: string;
  supportedRuntimeModes: string[];
  supportsImages: boolean;
  supportsFiles: boolean;
  supportsLiveSteer: boolean;
  canUseWorktree: boolean;
  defaultUseWorktree: boolean;
  isProjectGroup: boolean;
  canGroupSubset: boolean;
  canGroupInPlace: boolean;
  projectGroupMembers: ComposerProjectMemberDto[];
  defaultGroupMembers: string[];
  projectGroups: ComposerProjectGroupSummaryDto[];
  branches: ComposerBranchDto[];
  defaultBranch: string;
  busyInPlaceSessionId: string;
  busyInPlaceSessionTitle: string;
  readyAgents: string[];
  signedOutAgents: string[];
  providers: ComposerProviderDto[];
}

function runtimeModeKey(mode: RuntimeMode): string {
  switch (mode) {
    case RuntimeMode.SUPERVISED:
      return "supervised";
    case RuntimeMode.AUTO_EDITS:
      return "auto_edits";
    case RuntimeMode.AUTO:
      return "auto";
    case RuntimeMode.FULL_ACCESS:
      return "full_access";
    case RuntimeMode.UNSPECIFIED:
      return "auto";
  }
}

function collectSingleProjectBranches(
  world: World,
  machineId: string,
  project: Project | undefined,
): string[] {
  const seen = new Set<string>();
  const out: string[] = [];
  const push = (b: string | undefined) => {
    const clean = (b ?? "").trim();
    if (!clean || clean.startsWith("hermesh/") || seen.has(clean)) return;
    seen.add(clean);
    out.push(clean);
  };
  push(project?.defaultBaseRef || (project?.repo ? "main" : ""));
  for (const s of world.sessions) {
    if (s.machineId === machineId && s.projectId === project?.projectId) {
      push(s.gitStatus?.targetRef);
      push(s.gitStatus?.branch || s.branch);
    }
  }
  return out;
}

function isMachineHerEnabled(m: Machine | undefined): boolean {
  return Boolean(m && (m.her?.enabled === true || m.status?.her?.enabled === true));
}

export function pickComposerMachine(
  machines: readonly Machine[],
  askedMachineId: string,
  roleIsHer: boolean,
): Machine | undefined {
  if (roleIsHer) {
    const asked = askedMachineId ? machines.find((m) => m.machineId === askedMachineId) : undefined;
    if (isMachineHerEnabled(asked)) return asked;
    const onlineHer = machines.find((m) => (m.local || m.online) && isMachineHerEnabled(m));
    if (onlineHer) return onlineHer;
    const anyHer = machines.find((m) => isMachineHerEnabled(m));
    if (anyHer) return anyHer;
  }
  return (
    machines.find((m) => m.machineId === askedMachineId) ??
    pickAgentMachine(machines, { askedMachineId })
  );
}

export function projectComposerCatalog(
  world: World,
  machineId: string,
  projectId: string,
  providersResp?: { providers: readonly ProviderInstance[]; maxRuntimeMode: RuntimeMode },
  roleIsHer: boolean = false,
): ComposerCatalogDto {
  const machine = pickComposerMachine(world.machines, machineId, roleIsHer);
  const resolvedMachineId = machine?.machineId ?? machineId;
  const resolvedProjectId = roleIsHer
    ? ""
    : projectOnMachine(world.projects, resolvedMachineId, projectId);
  const project = world.projects.find(
    (p) => p.machineId === resolvedMachineId && p.projectId === resolvedProjectId,
  );
  const projectAgents = project?.agents ?? [];

  const maxCeiling = providersResp?.maxRuntimeMode ?? RuntimeMode.FULL_ACCESS;
  const rawProviders = providersResp?.providers ?? [];
  const presence = agentPresenceOf({
    providers: rawProviders,
    providersKnown: providersResp !== undefined,
    machineAgents: machine?.status?.agents,
  });

  const providerDtos: ComposerProviderDto[] = [];
  let selectedProviderId = "";
  let selectedModelSlug = "";
  let selectedModelTitle = "";
  let reasoningOptionId = "";
  let selectedReasoningEffort = "";
  let reasoningEfforts: ComposerReasoningChoiceDto[] = [];

  if (providersResp) {
    const roleProviders = providersForRole(rawProviders, roleIsHer);
    for (const inst of roleProviders) {
      const unusableReason = roleIsHer ? "" : providerUnusable(inst, projectAgents);
      const rawModes = inst.capabilities?.supportedRuntimeModes ?? [];
      const effectiveModes = (rawModes.length > 0 ? rawModes : ORDERED_RUNTIME_MODES)
        .filter((m) => isRuntimeModeAllowed(m, maxCeiling))
        .map(runtimeModeKey);

      const models: ComposerModelDto[] = inst.models.map((m) => {
        const rDesc = m.optionDescriptors.find(
          (d) => d.role === "reasoning" && d.type === OptionDescriptorType.SELECT && d.choices.length > 0,
        );
        const choices: ComposerReasoningChoiceDto[] = (rDesc?.choices ?? []).map((c) => ({
          id: c.id,
          label: c.label,
          description: c.description,
          isDefault: c.isDefault,
        }));
        const defaultReasoning =
          rDesc?.currentValue?.kind.case === "stringValue"
            ? rDesc.currentValue.kind.value
            : (choices.find((c) => c.isDefault)?.id ?? choices[0]?.id ?? "");
        return {
          slug: m.slug,
          name: m.name,
          shortName: m.shortName,
          badge: m.badge,
          isDefault: m.isDefault,
          isCustom: m.isCustom,
          isLegacy: m.isLegacy,
          reasoningOptionId: rDesc?.id ?? "",
          defaultReasoning,
          reasoningChoices: choices,
        };
      });

      const defaultEntry = findModelEntry([inst]);
      providerDtos.push({
        instanceId: inst.instanceId,
        displayName: inst.displayName || (inst.instanceId === HER_AGENT ? "Her" : codingAgentTitle(inst.instanceId)),
        driver: inst.driver,
        enabled: inst.enabled,
        installed: inst.installed,
        authenticated: inst.authenticated,
        unusableReason,
        version: inst.version,
        supportsImages: inst.capabilities?.supportsImages ?? true,
        supportsFiles: inst.capabilities?.supportsFiles ?? true,
        supportsLiveSteer: inst.capabilities?.midTurnSteer ?? false,
        supportedRuntimeModes: effectiveModes.length > 0 ? effectiveModes : [runtimeModeKey(clampRuntimeMode(RuntimeMode.AUTO, maxCeiling))],
        defaultModelSlug: defaultEntry?.slug ?? models[0]?.slug ?? "",
        models,
      });
    }

    const activeInst =
      findProviderInstance(
        roleProviders.filter((p) => (roleIsHer ? p.enabled : providerUnusable(p, projectAgents) === "")),
      ) ?? findProviderInstance(roleProviders);
    if (activeInst) {
      const sel = defaultModelSelectionFor(activeInst);
      selectedProviderId = sel.instanceId;
      selectedModelSlug = sel.model;
      selectedModelTitle = selectionTitle(roleProviders, sel);
      const r = reasoningOf(roleProviders, sel);
      if (r) {
        reasoningOptionId = r.id;
        selectedReasoningEffort = r.value;
        reasoningEfforts = r.choices.map((c) => ({
          id: c.id,
          label: c.label,
          description: c.description,
          isDefault: c.isDefault,
        }));
      }
    }
  } else if (roleIsHer) {
    selectedProviderId = HER_AGENT;
  } else {
    for (const a of machine?.status?.agents ?? []) {
      if (a.name === HER_AGENT) continue;
      const unusableReason: ComposerProviderDto["unusableReason"] = a.disabled
        ? "off"
        : !a.available
          ? "notInstalled"
          : projectAgents.length > 0 && !projectAgents.includes(a.name)
            ? "notForProject"
            : !a.loggedIn
              ? "signedOut"
              : "";
      const models: ComposerModelDto[] = a.models.map((m, idx) => {
        const choices: ComposerReasoningChoiceDto[] = m.efforts.map((eff, eIdx) => ({
          id: eff,
          label: eff,
          description: "",
          isDefault: eIdx === 0,
        }));
        return {
          slug: m.id,
          name: m.name || modelTitle(m.id, a.models),
          shortName: modelTitle(m.id, a.models),
          badge: "",
          isDefault: idx === 0,
          isCustom: false,
          isLegacy: false,
          reasoningOptionId: choices.length > 0 ? "reasoning_effort" : "",
          defaultReasoning: choices[0]?.id ?? "",
          reasoningChoices: choices,
        };
      });
      providerDtos.push({
        instanceId: a.name,
        displayName: codingAgentTitle(a.name),
        driver: a.name,
        enabled: !a.disabled,
        installed: a.available,
        authenticated: a.loggedIn,
        unusableReason,
        version: a.version,
        supportsImages: true,
        supportsFiles: true,
        supportsLiveSteer: false,
        supportedRuntimeModes: ORDERED_RUNTIME_MODES
          .filter((m) => isRuntimeModeAllowed(m, maxCeiling))
          .map(runtimeModeKey),
        defaultModelSlug: models[0]?.slug ?? "",
        models,
      });
    }
    const firstReady = providerDtos.find((p) => p.unusableReason === "") ?? providerDtos[0];
    if (firstReady) {
      selectedProviderId = firstReady.instanceId;
      const firstModel = firstReady.models[0];
      if (firstModel) {
        selectedModelSlug = firstModel.slug;
        selectedModelTitle = firstModel.shortName || firstModel.name;
        reasoningOptionId = firstModel.reasoningOptionId;
        selectedReasoningEffort = firstModel.defaultReasoning;
        reasoningEfforts = firstModel.reasoningChoices;
      }
    }
  }

  const chosenProvider = providerDtos.find((p) => p.instanceId === selectedProviderId);
  const group = isProjectGroup(project);
  const defaultGroupMembers = project && group ? groupDefaultMembers(project) : [];
  const projectGroupMembers: ComposerProjectMemberDto[] =
    project && group
      ? project.members.map((m) => {
          const mp = world.projects.find(
            (p) => p.machineId === resolvedMachineId && p.projectId === m.projectId,
          );
          return {
            projectId: m.projectId,
            offByDefault: m.offByDefault,
            defaultIncluded: !m.offByDefault,
            defaultBranch: mp?.defaultBaseRef || (mp?.repo ? "main" : ""),
            path: mp?.path ?? "",
          };
        })
      : [];

  const containingGroups = new Set(
    groupsWith(world.projects, resolvedMachineId, resolvedProjectId).map((g) => g.projectId),
  );
  const projectGroups: ComposerProjectGroupSummaryDto[] = world.projects
    .filter((p) => p.machineId === resolvedMachineId && isProjectGroup(p))
    .map((g) => ({
      projectId: g.projectId,
      description: g.description,
      memberProjectIds: g.members.map((m) => m.projectId),
      defaultMemberIds: groupDefaultMembers(g),
      containsCurrentProject: containingGroups.has(g.projectId),
    }));

  let branches: ComposerBranchDto[] = [];
  let defaultBranch = "";
  if (project && group) {
    const memberBranchInputs = project.members.map((m) => {
      const mp = world.projects.find(
        (p) => p.machineId === resolvedMachineId && p.projectId === m.projectId,
      );
      return {
        projectId: m.projectId,
        branches: collectSingleProjectBranches(world, resolvedMachineId, mp),
      };
    });
    const gb = groupBranches(memberBranchInputs);
    defaultBranch = project.defaultBaseRef || gb[0]?.name || "main";
    branches = gb.map((b) => ({
      name: b.name,
      isDefault: b.name === defaultBranch,
      memberProjectIds: b.has,
    }));
  } else if (project) {
    const singleBranches = collectSingleProjectBranches(world, resolvedMachineId, project);
    defaultBranch = project.defaultBaseRef || singleBranches[0] || (project.repo ? "main" : "");
    branches = singleBranches.map((name) => ({
      name,
      isDefault: name === defaultBranch,
      memberProjectIds: [project.projectId],
    }));
  }

  const busy = roleIsHer
    ? undefined
    : busyInPlaceSession(world.sessions, resolvedMachineId, resolvedProjectId);
  const canUseWorktree = !roleIsHer && Boolean(project && (project.repo || project.workspace === Workspace.WORKTREE));
  const defaultUseWorktree = !roleIsHer && projectWorktree(project);
  const clampedDefaultMode = clampRuntimeMode(RuntimeMode.AUTO, maxCeiling);

  return {
    machineId: resolvedMachineId,
    machineName: resolveMachineName(world, resolvedMachineId),
    machineOnline: Boolean(machine?.online || machine?.local),
    projectId: resolvedProjectId,
    roleIsHer,
    selectedProviderId,
    selectedModelSlug,
    selectedModelTitle,
    reasoningOptionId,
    selectedReasoningEffort,
    reasoningEfforts,
    maxRuntimeMode: runtimeModeKey(maxCeiling),
    defaultRuntimeMode: runtimeModeKey(clampedDefaultMode),
    supportedRuntimeModes: chosenProvider?.supportedRuntimeModes ?? [runtimeModeKey(clampedDefaultMode)],
    supportsImages: chosenProvider?.supportsImages ?? true,
    supportsFiles: chosenProvider?.supportsFiles ?? true,
    supportsLiveSteer: chosenProvider?.supportsLiveSteer ?? false,
    canUseWorktree,
    defaultUseWorktree,
    isProjectGroup: group,
    canGroupSubset: machineCan(machine, "project_group_subset"),
    canGroupInPlace: machineCan(machine, "project_group_in_place"),
    projectGroupMembers,
    defaultGroupMembers,
    projectGroups,
    branches,
    defaultBranch,
    busyInPlaceSessionId: busy?.sessionId ?? "",
    busyInPlaceSessionTitle: busy ? displayTitle(busy) : "",
    readyAgents: presence.ready,
    signedOutAgents: presence.signedOut,
    providers: providerDtos,
  };
}

// --- 4. Full SessionDetail Projection (projectRichSessionDetail) ---

export interface MessageQuoteDto {
  itemId: string;
  own: boolean;
  text: string;
  partial: boolean;
  note: string;
  mark: boolean;
}

export interface AttachmentRefDto {
  blobSha256: string;
  name: string;
  mimeType: string;
  sizeBytes: number;
}

export interface DeliverableItemDto {
  path: string;
  kind: DeliverableKind;
  label: string;
  mono: boolean;
}

export interface ToolCallDetailDto {
  callId: string;
  toolName: string;
  toolKind: string;
  running: boolean;
  isError: boolean;
  decision: string;
  toolVerb: string;
  toolObject: string;
  diff: string;
  input: string;
  output: string;
  inputTruncated: boolean;
  inputBlobSha256: string;
  inputSize: number;
  outputTruncated: boolean;
  outputBlobSha256: string;
  outputSize: number;
}

export interface SettledQuestionChoiceDto {
  text: string;
  recommended: boolean;
}

export interface SettledQuestionRowDto {
  prompt: string;
  choices: SettledQuestionChoiceDto[];
  status: "answered" | "skipped" | "declined" | "timedOut" | "withdrawn";
  statusText: string;
}

export interface WorkspaceDetailItemDto {
  label: string;
  value: string;
}

export type RichTranscriptStepKind =
  | "turn"
  | "user"
  | "agent"
  | "tools"
  | "question"
  | "settledPlanReview"
  | "message"
  | "notice"
  | "modelSwitch"
  | "workspace"
  | "migration"
  | "turnEnd"
  | "error";

export interface RichTranscriptStepDto {
  id: string;
  seq: string;
  kind: RichTranscriptStepKind;
  turn: number;
  runId: string;
  itemId: string;
  atSec: number;
  turnTimeLine: string;
  actorKind: TranscriptActorKind | "";
  actorLabel: string;
  isMine: boolean;
  person: string;
  approved: boolean;
  wakeReason: string;
  text: string;
  streaming: boolean;
  isReplyEnd: boolean;
  copyableTurnReply: string;
  quotes: MessageQuoteDto[];
  attachments: AttachmentRefDto[];
  deliverables: DeliverableItemDto[];
  hideChangeFootnote: boolean;
  stepSummary: string;
  runningToolCount: number;
  toolCalls: ToolCallDetailDto[];
  questionResolutionTitle: string;
  settledQuestionRows: SettledQuestionRowDto[];
  settledPlanApproved: boolean;
  settledPlanFeedback: string;
  mailDirection: "" | "in" | "out";
  mailName: string;
  mailAddress: string;
  mailDelivered: string;
  noticeCode: string;
  switchFromInstanceId: string;
  switchFromModel: string;
  switchFromLabel: string;
  switchToInstanceId: string;
  switchToModel: string;
  switchToLabel: string;
  switchCrossProvider: boolean;
  workspaceState: "" | "running" | "done" | "failed";
  workspaceTitleText: string;
  workspaceTitleCode: string;
  workspaceDetails: WorkspaceDetailItemDto[];
  workspaceFailure: string;
  migrationFromMachineId: string;
  migrationFromMachineName: string;
  migrationToMachineId: string;
  migrationToMachineName: string;
  migrationFromAgent: string;
  migrationToAgent: string;
  migrationBranch: string;
  migrationFromSessionId: string;
  skippedIgnoredFiles: string[];
  skippedLargeFiles: string[];
  ignoredFilesSynced: boolean;
  filesChanged: number;
  insertions: number;
  deletions: number;
  commit: string;
  inputTokens: number;
  outputTokens: number;
  costUsd: number;
  failureKind: number;
  failureTitle: string;
  failureHeadline: string;
  failureAdvice: string;
  isInterruption: boolean;
  interruptedByName: string;
}

export interface FailedWorkspaceSwitchDto {
  failedRunId: string;
  prompt: string;
  branch: string;
  currentBranch: string;
  baseRef: string;
  busy: boolean;
  headline: string;
  hint: string;
  stayLabel: string;
}

export interface TransientRetryDto {
  kind: "network" | "rate_limit" | "server" | "generic";
  attempt: number;
  maxAttempts: number;
  retryInSeconds: number;
  reason: string;
}

export interface BackgroundTaskDto {
  taskId: string;
  runId: string;
  itemId: string;
  kind: "command" | "subagent" | "schedule" | "daemon" | "other";
  status: "running" | "completed" | "failed" | "stopped";
  title: string;
  command: string;
  summary: string;
  outputTail: string;
  exitCode: number | null;
  awaited: boolean;
  startedAtSec: number;
  completedAtSec: number;
}

export interface QueuedRunDto {
  runId: string;
  ordinal: number;
  queueOrder: number;
  text: string;
  sender: string;
  attachmentsCount: number;
  quotesCount: number;
  model: string;
  createdAtSec: number;
}

export interface RichQuestionOptionDto {
  id: string;
  rawLabel: string;
  label: string;
  recommended: boolean;
  description: string;
}

export interface RichQuestionStepDto {
  id: string;
  header: string;
  text: string;
  secret: boolean;
  multiSelect: boolean;
  optional: boolean;
  allowOther: boolean;
  options: RichQuestionOptionDto[];
}

export interface ToolApprovalDetailDto {
  toolCategory: string;
  toolName: string;
  command: string;
  targetPath: string;
  diffPreview: string;
  reason: string;
  outsideWorkspace: boolean;
  ruleKey: string;
}

export interface PlanReviewDetailDto {
  planId: string;
  title: string;
  markdown: string;
}

export interface SecretInputDetailDto {
  label: string;
  reason: string;
  placeholder: string;
  delivery: string;
}

export interface RichPendingRequestDto {
  requestId: string;
  runId: string;
  kind: "question" | "tool_approval" | "plan_review" | "secret_input" | "other";
  title: string;
  summary: string;
  quickAnswerable: boolean;
  expiresAtSec: number;
  expiresLeftText: string;
  questionSteps: RichQuestionStepDto[];
  toolApproval: ToolApprovalDetailDto | null;
  planReview: PlanReviewDetailDto | null;
  secretInput: SecretInputDetailDto | null;
}

export interface MessageProposalDto {
  proposalId: string;
  revision: number;
  authorId: string;
  authorName: string;
  text: string;
  status: "pending" | "sent" | "declined" | "withdrawn" | "voided";
  acknowledged: boolean;
  requestId: string;
  approvePlan: boolean;
  attachmentsCount: number;
  quotesCount: number;
  createdAtSec: number;
}

export interface RichCheckpointDto {
  checkpointId: string;
  runId: string;
  turn: number;
  summary: string;
  createdAtSec: number;
  createdText: string;
  filesCount: number;
  additions: number;
  deletions: number;
  headOid: string;
  files: ChangedFileEntry[];
}

export type ShareRoleLabel = "observer" | "collaborator" | "collaborator_direct" | "unspecified";

export interface SessionViewerPresenceDto {
  ownerId: string;
  name: string;
  avatarUrl: string;
  accountHint: string;
  provider: string;
  shareId: string;
  role: ShareRoleLabel;
  online: boolean;
  lastSeenSec: number;
}

export interface SessionShareEntryDto {
  shareId: string;
  ownerId: string;
  name: string;
  avatarUrl: string;
  accountHint: string;
  role: ShareRoleLabel;
  online: boolean;
  createdAtSec: number;
}

export interface SessionShareJoinRequestDto {
  offerId: string;
  ownerId: string;
  name: string;
  avatarUrl: string;
  accountHint: string;
  email: string;
  role: ShareRoleLabel;
  here: boolean;
  expiresAtSec: number;
}

export interface SessionEmailInviteDto {
  offerId: string;
  email: string;
  role: ShareRoleLabel;
  here: boolean;
  expiresAtSec: number;
}

export interface SessionShareInfoDto {
  available: boolean;
  byEmail: boolean;
  accountName: string;
  accountEmail: string;
  machineOutdated: boolean;
  isSharedWithMe: boolean;
  sharedByName: string;
  myRole: "owner" | "collaborator" | "collaborator_direct" | "observer";
  ownerOnline: boolean;
  shares: SessionShareEntryDto[];
  requests: SessionShareJoinRequestDto[];
  emailInvites: SessionEmailInviteDto[];
}

export interface PublishedViewerDto {
  viewerId: string;
  state: "added" | "asked" | "declined" | "unspecified";
  email: string;
  name: string;
  avatarUrl: string;
  accountHint: string;
  provider: string;
  createdAtSec: number;
  lastViewedAtSec: number;
}

export interface SessionPublishInfoDto {
  canPublish: boolean;
  published: boolean;
  url: string;
  publishId: string;
  mode: "" | "people" | "public";
  newerTurns: number | null;
  asks: PublishedViewerDto[];
  viewers: PublishedViewerDto[];
}

export interface MigrationTargetOptionDto {
  machineId: string;
  machineName: string;
  online: boolean;
  local: boolean;
  level: "ready" | "resolve" | "blocked";
  blockReason: MigrationBlockReason | "";
  targetProjectId: string;
  needsAgentSwitch: boolean;
  fallbackAgents: string[];
  isRunning: boolean;
  isWaitingInput: boolean;
}

export interface ResolvedFileMetaDto {
  exists?: boolean;
  title?: string;
  isDir?: boolean;
}

export interface RichSessionFailureBannerDto {
  kind: number;
  title: string;
  headline: string;
  advice: string;
  message: string;
}

export interface RichSessionDetailDto {
  session: SessionTreeRowDto | null;
  hasEarlierItems: boolean;
  earliestItemSeq: string;
  workState: "tool" | "thinking" | "replying" | "waiting" | "working";
  waitKind: "first_response" | "analyzing_results" | "generating_content";
  focusText: string;
  reasoningText: string;
  todos: TodoStepView[];
  todoWindow: TodoSpineWindow | null;
  sessionFailure: RichSessionFailureBannerDto | null;
  steps: RichTranscriptStepDto[];
  failedWorkspaceSwitch: FailedWorkspaceSwitchDto | null;
  transientRetry: TransientRetryDto | null;
  backgroundTasks: BackgroundTaskDto[];
  activeBackgroundCount: number;
  queuedRuns: QueuedRunDto[];
  queuePaused: boolean;
  pendingRequests: RichPendingRequestDto[];
  proposals: MessageProposalDto[];
  checkpoints: RichCheckpointDto[];
  presence: SessionViewerPresenceDto[];
  shareInfo: SessionShareInfoDto;
  publishInfo: SessionPublishInfoDto;
  migrationTargets: MigrationTargetOptionDto[];
}

function emptyRichStep(id: string, seq: bigint, kind: RichTranscriptStepKind): RichTranscriptStepDto {
  return {
    id,
    seq: seq.toString(),
    kind,
    turn: 0,
    runId: "",
    itemId: "",
    atSec: 0,
    turnTimeLine: "",
    actorKind: "",
    actorLabel: "",
    isMine: false,
    person: "",
    approved: false,
    wakeReason: "",
    text: "",
    streaming: false,
    isReplyEnd: false,
    copyableTurnReply: "",
    quotes: [],
    attachments: [],
    deliverables: [],
    hideChangeFootnote: false,
    stepSummary: "",
    runningToolCount: 0,
    toolCalls: [],
    questionResolutionTitle: "",
    settledQuestionRows: [],
    settledPlanApproved: false,
    settledPlanFeedback: "",
    mailDirection: "",
    mailName: "",
    mailAddress: "",
    mailDelivered: "",
    noticeCode: "",
    switchFromInstanceId: "",
    switchFromModel: "",
    switchFromLabel: "",
    switchToInstanceId: "",
    switchToModel: "",
    switchToLabel: "",
    switchCrossProvider: false,
    workspaceState: "",
    workspaceTitleText: "",
    workspaceTitleCode: "",
    workspaceDetails: [],
    workspaceFailure: "",
    migrationFromMachineId: "",
    migrationFromMachineName: "",
    migrationToMachineId: "",
    migrationToMachineName: "",
    migrationFromAgent: "",
    migrationToAgent: "",
    migrationBranch: "",
    migrationFromSessionId: "",
    skippedIgnoredFiles: [],
    skippedLargeFiles: [],
    ignoredFilesSynced: false,
    filesChanged: 0,
    insertions: 0,
    deletions: 0,
    commit: "",
    inputTokens: 0,
    outputTokens: 0,
    costUsd: 0,
    failureKind: 0,
    failureTitle: "",
    failureHeadline: "",
    failureAdvice: "",
    isInterruption: false,
    interruptedByName: "",
  };
}

function mapShareRole(role: ShareRole): ShareRoleLabel {
  switch (role) {
    case ShareRole.OBSERVER:
      return "observer";
    case ShareRole.COLLABORATOR:
      return "collaborator";
    case ShareRole.COLLABORATOR_DIRECT:
      return "collaborator_direct";
    case ShareRole.UNSPECIFIED:
      return "unspecified";
  }
}

function personDisplayName(person: SharePerson | undefined): string {
  if (!person) return sessionsL("Someone");
  return person.name || person.accountHint || person.ownerId.slice(0, 12) || sessionsL("Someone");
}

function mapBackgroundTaskKind(kind: BackgroundTaskKind): BackgroundTaskDto["kind"] {
  switch (kind) {
    case BackgroundTaskKind.COMMAND:
      return "command";
    case BackgroundTaskKind.SUBAGENT:
      return "subagent";
    case BackgroundTaskKind.SCHEDULE:
      return "schedule";
    case BackgroundTaskKind.DAEMON:
      return "daemon";
    case BackgroundTaskKind.UNSPECIFIED:
      return "other";
  }
}

function mapBackgroundTaskStatus(status: BackgroundTaskStatus): BackgroundTaskDto["status"] {
  switch (status) {
    case BackgroundTaskStatus.RUNNING:
      return "running";
    case BackgroundTaskStatus.COMPLETED:
      return "completed";
    case BackgroundTaskStatus.FAILED:
      return "failed";
    case BackgroundTaskStatus.STOPPED:
    case BackgroundTaskStatus.UNSPECIFIED:
      return "stopped";
  }
}

function mapBackgroundTask(bt: BackgroundTask): BackgroundTaskDto {
  return {
    taskId: bt.taskId,
    runId: bt.runId,
    itemId: bt.itemId,
    kind: mapBackgroundTaskKind(bt.kind),
    status: mapBackgroundTaskStatus(bt.status),
    title: bt.title || bt.command,
    command: bt.command,
    summary: bt.summary,
    outputTail: bt.outputTail,
    exitCode: bt.exitCode ?? null,
    awaited: bt.awaited,
    startedAtSec: Number(bt.startedAt?.seconds ?? 0n),
    completedAtSec: Number(bt.completedAt?.seconds ?? 0n),
  };
}

function mapQueuedRun(proj: SessionProjection, run: Run): QueuedRunDto {
  return {
    runId: run.runId,
    ordinal: run.ordinal,
    queueOrder: run.queueOrder,
    text: queuedRunText(proj, run),
    sender: queuedRunSender(proj, run) ?? "",
    attachmentsCount: run.attachments.length,
    quotesCount: run.quotes.length,
    model: run.modelSelection?.model ?? "",
    createdAtSec: Number(run.createdAt?.seconds ?? 0n),
  };
}

function mapRichPendingRequest(req: RuntimeRequest, now: Date): RichPendingRequestDto {
  const expiresDate = dateOf(req.expiresAt);
  const expiresAtSec = expiresDate ? Math.floor(expiresDate.getTime() / 1000) : 0;
  const expiresLeftText =
    expiresDate && expiresDate.getTime() > now.getTime() ? minutesLeft(expiresDate, now) : "";

  switch (req.kind) {
    case RuntimeRequestKind.USER_INPUT: {
      const q = sessionQuestion(req);
      const questionSteps: RichQuestionStepDto[] = (req.userInput?.questions ?? []).map((it) => ({
        id: it.id,
        header: it.header,
        text: it.text,
        secret: it.secret,
        multiSelect: it.multiSelect,
        optional: it.optional,
        allowOther: it.allowOther,
        options: it.options.map((opt) => {
          const parsed = parseOptionLabel(opt.label);
          return {
            id: opt.id,
            rawLabel: opt.label,
            label: parsed.text,
            recommended: parsed.recommended,
            description: opt.description,
          };
        }),
      }));
      return {
        requestId: req.requestId,
        runId: req.runId,
        kind: "question",
        title: sessionsL("Waiting for your answer"),
        summary: questionSteps.map((s) => s.text || s.header).filter(Boolean).join("\n"),
        quickAnswerable: quickAnswerable(q),
        expiresAtSec,
        expiresLeftText,
        questionSteps,
        toolApproval: null,
        planReview: null,
        secretInput: null,
      };
    }
    case RuntimeRequestKind.TOOL_APPROVAL: {
      const ap = req.approval;
      const command = ap?.command ?? "";
      return {
        requestId: req.requestId,
        runId: req.runId,
        kind: "tool_approval",
        title: command.length > 0 ? sessionsL("Wants to run a command") : sessionsL("Needs tool permission"),
        summary: command || ap?.targetPath || ap?.toolName || "",
        quickAnswerable: false,
        expiresAtSec,
        expiresLeftText,
        questionSteps: [],
        toolApproval: {
          toolCategory: ap?.toolCategory ?? "",
          toolName: ap?.toolName ?? "",
          command,
          targetPath: ap?.targetPath ?? "",
          diffPreview: ap?.diffPreview ?? "",
          reason: ap?.reason ?? "",
          outsideWorkspace: ap?.outsideWorkspace === true,
          ruleKey: ap?.ruleKey ?? "",
        },
        planReview: null,
        secretInput: null,
      };
    }
    case RuntimeRequestKind.PLAN_REVIEW: {
      const pr = req.planReview;
      return {
        requestId: req.requestId,
        runId: req.runId,
        kind: "plan_review",
        title: pr?.title || sessionsL("Plan ready for review"),
        summary: pr?.markdown ?? "",
        quickAnswerable: false,
        expiresAtSec,
        expiresLeftText,
        questionSteps: [],
        toolApproval: null,
        planReview: {
          planId: pr?.planId ?? "",
          title: pr?.title ?? "",
          markdown: pr?.markdown ?? "",
        },
        secretInput: null,
      };
    }
    case RuntimeRequestKind.SECRET_INPUT: {
      const sec = req.secretInput;
      return {
        requestId: req.requestId,
        runId: req.runId,
        kind: "secret_input",
        title: sec?.label || sessionsL("Needs a secret"),
        summary: sec?.reason ?? "",
        quickAnswerable: false,
        expiresAtSec,
        expiresLeftText,
        questionSteps: [],
        toolApproval: null,
        planReview: null,
        secretInput: {
          label: sec?.label ?? "",
          reason: sec?.reason ?? "",
          placeholder: sec?.placeholder ?? "",
          delivery: sec?.delivery ?? "",
        },
      };
    }
    case RuntimeRequestKind.UNSPECIFIED:
      return {
        requestId: req.requestId,
        runId: req.runId,
        kind: "other",
        title: sessionsL("Needs your review"),
        summary: "",
        quickAnswerable: false,
        expiresAtSec,
        expiresLeftText,
        questionSteps: [],
        toolApproval: null,
        planReview: null,
        secretInput: null,
      };
  }
}

function mapProposalStatus(st: ProposalStatus): MessageProposalDto["status"] {
  switch (st) {
    case ProposalStatus.PENDING:
      return "pending";
    case ProposalStatus.SENT:
      return "sent";
    case ProposalStatus.DECLINED:
      return "declined";
    case ProposalStatus.WITHDRAWN:
      return "withdrawn";
    case ProposalStatus.VOIDED:
    case ProposalStatus.UNSPECIFIED:
      return "voided";
  }
}

function mapProposal(p: MessageProposal): MessageProposalDto {
  return {
    proposalId: p.proposalId,
    revision: p.revision,
    authorId: p.author?.id ?? "",
    authorName: p.author?.label || p.author?.id.slice(0, 12) || sessionsL("Someone"),
    text: p.text,
    status: mapProposalStatus(p.status),
    acknowledged: p.acknowledged,
    requestId: p.requestId,
    approvePlan: p.approvePlan,
    attachmentsCount: p.attachments.length,
    quotesCount: p.quotes.length,
    createdAtSec: Number(p.createdAt?.seconds ?? 0n),
  };
}

function mapCheckpoint(cp: Checkpoint): RichCheckpointDto {
  let additions = 0;
  let deletions = 0;
  const files: ChangedFileEntry[] = cp.files.map((f) => {
    additions += f.additions;
    deletions += f.deletions;
    return {
      path: f.path,
      status: f.status,
      additions: f.additions,
      deletions: f.deletions,
      ...(f.projectId ? { projectId: f.projectId } : {}),
    };
  });
  const sec = Number(cp.createdAt?.seconds ?? 0n);
  return {
    checkpointId: cp.checkpointId,
    runId: cp.runId,
    turn: cp.runOrdinal,
    summary: `#${cp.runOrdinal}`,
    createdAtSec: sec,
    createdText: sec > 0 ? formatDateTime(sec) : "",
    filesCount: files.length,
    additions,
    deletions,
    headOid: cp.headOid,
    files,
  };
}

function mapPublishedViewer(v: PublishedSessionViewer): PublishedViewerDto {
  let state: PublishedViewerDto["state"] = "unspecified";
  if (v.state === 1) state = "added";
  else if (v.state === 2) state = "asked";
  else if (v.state === 3) state = "declined";
  return {
    viewerId: v.viewerId,
    state,
    email: v.email,
    name: v.name,
    avatarUrl: v.avatarUrl,
    accountHint: v.accountHint,
    provider: v.provider,
    createdAtSec: Number(v.createdAt?.seconds ?? 0n),
    lastViewedAtSec: Number(v.lastViewedAt?.seconds ?? 0n),
  };
}

function resolveFileTitle(
  path: string,
  resolvedFilesMap?: Readonly<Record<string, ResolvedFileMetaDto | string | boolean>>,
): string | undefined {
  if (!resolvedFilesMap) return undefined;
  const entry = resolvedFilesMap[path];
  if (typeof entry === "string") return entry;
  if (entry && typeof entry === "object" && typeof entry.title === "string") return entry.title;
  return undefined;
}

function extractChangedPaths(
  proj: SessionProjection,
  resolvedFilesMap?: Readonly<Record<string, ResolvedFileMetaDto | string | boolean>>,
): string[] {
  const seen = new Set<string>();
  for (const cp of proj.checkpoints) {
    for (const f of cp.files) {
      if (f.path) seen.add(f.path);
    }
  }
  for (const it of proj.items) {
    if (it.kind === TurnItemKind.FILE_CHANGE && it.filePath) {
      seen.add(it.filePath);
    }
  }
  if (resolvedFilesMap) {
    for (const [p, meta] of Object.entries(resolvedFilesMap)) {
      if (meta === true || typeof meta === "string" || (meta && typeof meta === "object" && meta.exists !== false && !meta.isDir)) {
        seen.add(p);
      }
    }
  }
  return [...seen];
}

function extractTransientRetry(proj: SessionProjection): TransientRetryDto | null {
  if (proj.session?.status !== SessionStatus.RUNNING) return null;
  const raw = sessionFocusText(proj) ?? proj.session.progress?.currentTool ?? "";
  const info = parseTransientRetry(raw);
  if (!info) return null;

  const maxMatch = /(?:\b\d+\s*\/\s*(\d+)|\(\d+\s+of\s+(\d+)\))/i.exec(raw);
  const maxParsed = maxMatch ? Number.parseInt(maxMatch[1] ?? maxMatch[2] ?? "0", 10) : 0;
  const secMatch = /\bretry(?:ing)?\s+in\s+(\d+)\s*s/i.exec(raw);
  const secParsed = secMatch?.[1] ? Number.parseInt(secMatch[1], 10) : 0;

  return {
    kind: info.kind,
    attempt: info.attempt ?? 1,
    maxAttempts: Number.isFinite(maxParsed) && maxParsed > 0 ? maxParsed : 0,
    retryInSeconds: Number.isFinite(secParsed) && secParsed > 0 ? secParsed : 0,
    reason: raw,
  };
}

function extractFailedWorkspaceSwitch(proj: SessionProjection): FailedWorkspaceSwitchDto | null {
  const latestRun = proj.runs.findLast(
    (r) => r.status !== RunStatus.QUEUED && r.status !== RunStatus.ROLLED_BACK && r.status !== RunStatus.CANCELLED,
  );
  const sw = failedWorkspaceSwitch(proj, latestRun?.runId);
  if (!sw) return null;

  const wsItem = proj.items.findLast(
    (it) =>
      it.kind === TurnItemKind.WORKSPACE &&
      it.status === "failed" &&
      it.workspace?.action === WorkspaceAction.SWITCH &&
      (!latestRun || it.runId === latestRun.runId),
  );
  const failedRunId = wsItem?.runId || latestRun?.runId || "";
  const run = proj.runs.find((r) => r.runId === failedRunId) ?? latestRun;
  const copy = workspaceSwitchFailureCopy(sw);

  return {
    failedRunId,
    prompt: run?.prompt ?? "",
    branch: sw.targetBranch,
    currentBranch: sw.currentBranch,
    baseRef: wsItem?.workspace?.baseRef || sw.currentBranch,
    busy: sw.busy === true,
    headline: copy.headline,
    hint: copy.hint,
    stayLabel: copy.stayLabel,
  };
}

export function projectRichSessionDetail(
  proj: SessionProjection,
  world: World,
  providers?: readonly ProviderInstance[],
  resolvedFilesMap?: Readonly<Record<string, ResolvedFileMetaDto | string | boolean>>,
  now?: Date,
): RichSessionDetailDto {
  const currentNow = now ?? new Date();
  const sess = proj.session;
  const sessionId = sess?.sessionId ?? "";
  const machine = world.machines.find((m) => m.machineId === sess?.machineId);
  const machineAgents = machine?.status?.agents;
  const agentLabel = sess
    ? (isHerConversation(sess) ? "Her" : codingAgentTitle(sess.agent))
    : "Agent";

  const isRunning =
    isSessionRunningOrWaiting(sess) &&
    (sess?.status !== SessionStatus.WAITING_INPUT || sess.activeRunId !== "");

  const rawTranscript = sessionTranscript(proj);
  const grouped = groupSteps(rawTranscript);
  const repliesByEndSeq = turnReplies(grouped, isRunning);
  const replyEndSeqs = replyEnds(grouped, isRunning);
  const liveReplySeqs = sessionLiveReplies(proj);
  const changedPaths = extractChangedPaths(proj, resolvedFilesMap);
  const sharedEntry = world.sharing?.sharedWithMe.find((s) => s.sessionId === sessionId);
  const isSharedWithMe = sharedEntry !== undefined;

  const steps: RichTranscriptStepDto[] = [];
  let prevTurnAt: Date | undefined;

  grouped.forEach((st, idx) => {
    switch (st.kind) {
      case "turn": {
        const dto = emptyRichStep(`turn-${st.seq}-${idx}`, st.seq, "turn");
        dto.turn = st.turn;
        dto.atSec = st.at ? Math.floor(st.at.getTime() / 1000) : 0;
        dto.turnTimeLine = st.at ? (turnTimeLine(st.at, prevTurnAt, currentNow) ?? "") : "";
        if (st.at) prevTurnAt = st.at;
        dto.actorKind = st.actorKind ?? (st.asker === "owner" ? "owner" : "");
        dto.actorLabel = st.actorLabel || resolveSenderName(world, st.asker);
        dto.isMine = dto.actorKind === "owner" && !isSharedWithMe;
        dto.wakeReason = st.wakeReason ?? "";
        steps.push(dto);
        break;
      }
      case "user": {
        const dto = emptyRichStep(`user-${st.seq}-${idx}`, st.seq, "user");
        dto.turn = st.turn ?? 0;
        dto.runId = st.runId ?? "";
        dto.itemId = st.itemId ?? "";
        dto.atSec = st.at ? Math.floor(st.at.getTime() / 1000) : 0;
        dto.actorKind = st.actorKind ?? (!st.person && st.asker === "owner" ? "owner" : "");
        dto.person = st.person ?? "";
        dto.approved = st.approved === true;
        dto.actorLabel = st.person || st.actorLabel || resolveSenderName(world, st.asker);
        dto.isMine = dto.actorKind === "owner" && !isSharedWithMe;
        dto.text = st.text;
        dto.quotes = (st.quotes ?? []).map((q) => ({
          itemId: q.itemId,
          own: q.own,
          text: q.text,
          partial: q.partial,
          note: q.note,
          mark: q.mark,
        }));
        dto.attachments = (st.attachments ?? []).map((a) => ({
          blobSha256: a.blobSha256,
          name: a.name,
          mimeType: a.mimeType,
          sizeBytes: Number(a.sizeBytes),
        }));
        steps.push(dto);
        break;
      }
      case "agent": {
        const dto = emptyRichStep(`agent-${st.seq}-${idx}`, st.seq, "agent");
        dto.runId = st.runId ?? "";
        dto.itemId = st.itemId ?? "";
        dto.atSec = st.at ? Math.floor(st.at.getTime() / 1000) : 0;
        dto.actorLabel = agentLabel;
        dto.text = st.text;
        dto.streaming = liveReplySeqs.has(st.seq);
        const endsReply = replyEndSeqs.has(st.seq);
        dto.isReplyEnd = endsReply;
        if (endsReply) {
          const fullReply = repliesByEndSeq.get(st.seq) ?? st.text;
          dto.copyableTurnReply = fullReply;
          const scanned = scanReplyDeliverables(fullReply, changedPaths);
          dto.deliverables = scanned.map((d) => {
            const lbl = deliverableLabel(d.path, resolveFileTitle(d.path, resolvedFilesMap));
            return {
              path: d.path,
              kind: d.kind,
              label: lbl.text,
              mono: lbl.mono,
            };
          });
          dto.hideChangeFootnote = shouldHideChangeFootnote(
            changedPaths,
            dto.deliverables.map((d) => d.path),
          );
        }
        steps.push(dto);
        break;
      }
      case "tools": {
        const dto = emptyRichStep(`tools-${st.seq}-${idx}`, st.seq, "tools");
        dto.stepSummary = stepSummary(st.calls);
        let runningCount = 0;
        dto.toolCalls = st.calls.map((c) => {
          if (c.running) runningCount++;
          const obj = toolSummary(toolObject(c.call), sessionId);
          const outText = c.result?.summary ?? "";
          return {
            callId: c.call.callId,
            toolName: c.call.name,
            toolKind: c.call.kind,
            running: c.running,
            isError: c.result?.isError === true,
            decision: c.call.decision,
            toolVerb: toolVerb(c.call, c.running),
            toolObject: obj,
            diff: c.call.kind === "edit" ? outText : "",
            input: c.call.input,
            output: outText,
            inputTruncated: c.call.inputTruncated,
            inputBlobSha256: c.call.inputBlobSha256,
            inputSize: Number(c.call.inputSize),
            outputTruncated: c.result?.truncated === true,
            outputBlobSha256: c.result?.blobSha256 ?? "",
            outputSize: Number(c.result?.size ?? 0n),
          };
        });
        dto.runningToolCount = runningCount;
        steps.push(dto);
        break;
      }
      case "question": {
        const dto = emptyRichStep(`question-${st.seq}-${idx}`, st.seq, "question");
        if (st.resolution) {
          const nameOf = (by: string) => resolveSenderName(world, by);
          dto.questionResolutionTitle = resolutionTitle(st.resolution, nameOf);
          dto.settledQuestionRows = settledQuestionRows(st.question, st.resolution, nameOf).map((r) => ({
            prompt: r.prompt,
            choices: r.choices.map((c) => ({ text: c.text, recommended: c.recommended })),
            status: r.status,
            statusText: r.statusText,
          }));
        }
        steps.push(dto);
        break;
      }
      case "message": {
        const dto = emptyRichStep(`msg-${st.seq}-${idx}`, st.seq, "message");
        dto.mailDirection = st.direction;
        dto.mailName = st.name;
        dto.mailAddress = st.address;
        dto.mailDelivered = st.delivered;
        dto.text = st.text;
        steps.push(dto);
        break;
      }
      case "notice": {
        const dto = emptyRichStep(`notice-${st.seq}-${idx}`, st.seq, "notice");
        dto.noticeCode = st.code;
        steps.push(dto);
        break;
      }
      case "modelSwitch": {
        const dto = emptyRichStep(`switch-${st.seq}-${idx}`, st.seq, "modelSwitch");
        const cross = st.from.instanceId !== st.to.instanceId;
        dto.atSec = st.at ? Math.floor(st.at.getTime() / 1000) : 0;
        dto.switchFromInstanceId = st.from.instanceId;
        dto.switchFromModel = st.from.model;
        dto.switchFromLabel = switchEndpointLabel(st.from, cross, { providers, agents: machineAgents });
        dto.switchToInstanceId = st.to.instanceId;
        dto.switchToModel = st.to.model;
        dto.switchToLabel = switchEndpointLabel(st.to, cross, { providers, agents: machineAgents });
        dto.switchCrossProvider = cross;
        steps.push(dto);
        break;
      }
      case "workspace": {
        const dto = emptyRichStep(`ws-${st.seq}-${idx}`, st.seq, "workspace");
        const title = workspaceTitle(st);
        dto.workspaceState = st.state;
        dto.workspaceTitleText = title.text;
        dto.workspaceTitleCode = title.code;
        dto.workspaceDetails = workspaceDetails(st);
        dto.workspaceFailure = st.failure;
        steps.push(dto);
        break;
      }
      case "migration": {
        const dto = emptyRichStep(`mig-${st.seq}-${idx}`, st.seq, "migration");
        dto.itemId = st.itemId;
        dto.migrationFromMachineId = st.info.fromMachineId;
        dto.migrationFromMachineName =
          st.info.fromMachineName || resolveMachineName(world, st.info.fromMachineId);
        dto.migrationToMachineId = st.info.toMachineId;
        dto.migrationToMachineName =
          st.info.toMachineName || resolveMachineName(world, st.info.toMachineId);
        dto.migrationFromAgent = st.info.fromAgent;
        dto.migrationToAgent = st.info.toAgent;
        dto.migrationBranch = st.info.branch;
        dto.migrationFromSessionId = st.info.fromSessionId;
        dto.skippedIgnoredFiles = [...st.info.skippedIgnoredFiles];
        dto.skippedLargeFiles = [...st.info.skippedLargeFiles];
        dto.ignoredFilesSynced = st.info.ignoredFilesSynced;
        steps.push(dto);
        break;
      }
      case "turnEnd": {
        const dto = emptyRichStep(`end-${st.seq}-${idx}`, st.seq, "turnEnd");
        dto.turn = st.end.turn;
        dto.actorKind = st.actorKind ?? "";
        dto.actorLabel = st.actorLabel ?? "";
        dto.isMine = dto.actorKind === "owner" && !isSharedWithMe;
        dto.filesChanged = st.end.diffStat?.filesChanged ?? 0;
        dto.insertions = st.end.diffStat?.insertions ?? 0;
        dto.deletions = st.end.diffStat?.deletions ?? 0;
        dto.commit = st.end.commit;
        dto.inputTokens = Number(st.end.usage?.inputTokens ?? 0n);
        dto.outputTokens = Number(st.end.usage?.outputTokens ?? 0n);
        dto.costUsd = st.end.usage?.costUsd ?? 0;
        const f = st.end.failure;
        dto.isInterruption = isInterruption(f);
        if (dto.isInterruption) {
          const attr = interruptAttribution({
            failure: f,
            actorKind: st.actorKind,
            actorId: st.actorId,
            actorLabel: st.actorLabel,
            myOwnerId: world.status?.ownerId,
            sharedOwnerName: sharedEntry ? personDisplayName(sharedEntry.sharer) : undefined,
            clientName: (id) => world.clients.find((c) => c.clientId === id)?.label,
          });
          dto.interruptedByName =
            attr.kind === "you" ? sessionsL("You") : attr.kind === "named" ? attr.name : "";
        }
        steps.push(dto);
        break;
      }
      case "error": {
        const dto = emptyRichStep(`err-${st.seq}-${idx}`, st.seq, "error");
        const f = st.error.failure;
        const fk = f?.kind ?? FailureKind.UNSPECIFIED;
        dto.text = st.error.message || f?.message || "";
        dto.failureKind = fk;
        dto.failureTitle = failureTitle(fk, f);
        dto.failureHeadline = failureHeadline(fk, agentLabel, f);
        dto.failureAdvice = f ? failureAdvice(f) : "";
        dto.isInterruption = isInterruption(f);
        steps.push(dto);
        break;
      }
    }
  });

  // Project settled PLAN_REVIEW requests at their transcript sequence position
  const settledPlanReqs = proj.requests.filter(
    (r) => r.kind === RuntimeRequestKind.PLAN_REVIEW && r.status !== RuntimeRequestStatus.PENDING,
  );
  if (settledPlanReqs.length > 0) {
    let maxExistingSeq = 0n;
    for (const st of steps) {
      const sVal = BigInt(st.seq);
      if (sVal > maxExistingSeq) maxExistingSeq = sVal;
    }
    settledPlanReqs.forEach((req, pIdx) => {
      const rtItem = proj.items.find(
        (it) => it.kind === TurnItemKind.RUNTIME_REQUEST && it.requestId === req.requestId,
      );
      let planSeq: bigint;
      if (rtItem) {
        planSeq = rtItem.seq * 4n;
      } else {
        const runItem =
          proj.items.findLast((it) => it.runId === req.runId && it.kind === TurnItemKind.PROPOSED_PLAN) ??
          proj.items.findLast((it) => it.runId === req.runId);
        planSeq = runItem ? runItem.seq * 4n + 1n : maxExistingSeq + BigInt(pIdx + 1);
      }
      const approved =
        req.resolvedDecision === ApprovalDecision.ACCEPT_ONCE ||
        req.resolvedDecision === ApprovalDecision.ACCEPT_FOR_SESSION;
      const byActor = req.resolvedBy;
      const byOwner = !byActor || byActor.kind === ActorKind.UNSPECIFIED || byActor.kind === ActorKind.OWNER;
      const byId = byOwner ? "owner" : byActor.id;
      const byLabel = byOwner ? sessionsL("You") : (byActor.label || resolveSenderName(world, byId));
      const dto = emptyRichStep(`plan-review-${req.requestId}-${pIdx}`, planSeq, "settledPlanReview");
      dto.runId = req.runId;
      dto.itemId = rtItem?.itemId ?? req.requestId;
      dto.atSec = Number(req.resolvedAt?.seconds ?? req.createdAt?.seconds ?? 0n);
      dto.actorKind = byOwner ? "owner" : byActor.kind === ActorKind.PERSON ? "person" : "external_agent";
      dto.actorLabel = byLabel;
      dto.isMine = dto.actorKind === "owner" && !isSharedWithMe;
      dto.text = (req.planReview?.title ?? "").trim();
      dto.settledPlanApproved = approved;
      dto.settledPlanFeedback = req.resolvedFeedback ?? "";
      dto.questionResolutionTitle = approved
        ? (byOwner ? L("Plan approved") : L("%@ approved the plan", byLabel))
        : (byOwner ? L("Plan revision requested") : L("%@ requested plan changes", byLabel));
      steps.push(dto);
    });
    steps.sort((a, b) => {
      const sa = BigInt(a.seq);
      const sb = BigInt(b.seq);
      return sa < sb ? -1 : sa > sb ? 1 : 0;
    });
  }

  const workState = sessionWork(proj);
  const waitKind = sessionWaitKind(proj);
  const focusText = sessionFocusText(proj) ?? "";
  const reasoningText = liveReasoningText(proj) ?? "";
  const todos = activeTodoSteps(proj);
  const todoWindow = windowTodoSteps(todos, focusText) ?? null;

  const topFailure = sessionFailure(sess);
  const sessionFailureBanner: RichSessionFailureBannerDto | null = topFailure
    ? {
        kind: topFailure.kind,
        title: failureTitle(topFailure.kind, topFailure),
        headline: failureHeadline(topFailure.kind, agentLabel, topFailure),
        advice: failureAdvice(topFailure),
        message: topFailure.message,
      }
    : null;

  const backgroundTasks = backgroundTasksOf(proj).map(mapBackgroundTask);
  const activeBackgroundCount = Math.max(
    sess?.activeBackgroundCount ?? 0,
    activeBackgroundTasksOf(proj).length,
  );
  const queuedRuns = queuedRunsOf(proj).map((r) => mapQueuedRun(proj, r));
  const queuePaused = sess ? isQueuePaused(sess) : false;

  const activePending = sess?.status === SessionStatus.ARCHIVED ? undefined : pendingRequestOf(proj);
  const pendingRequests = activePending ? [mapRichPendingRequest(activePending, currentNow)] : [];

  const proposals = (proj.proposals ?? []).filter(shownProposal).map(mapProposal);
  const checkpoints = proj.checkpoints.map(mapCheckpoint);

  // Presence & Sharing
  const sharing = world.sharing;
  const sessionPresence = sharing?.presence.find((p) => p.sessionId === sessionId);
  const presence: SessionViewerPresenceDto[] = (sessionPresence?.viewers ?? [])
    .map((v) => ({
      ownerId: v.person?.ownerId ?? "",
      name: personDisplayName(v.person),
      avatarUrl: v.person?.avatarUrl ?? "",
      accountHint: v.person?.accountHint ?? "",
      provider: v.person?.provider ?? "",
      shareId: v.shareId,
      role: mapShareRole(v.role),
      online: v.online,
      lastSeenSec: Number(v.lastSeen?.seconds ?? 0n),
    }))
    .sort((a, b) => Number(b.online) - Number(a.online) || a.name.localeCompare(b.name));

  const onlineShareIds = new Set(
    (sessionPresence?.viewers ?? []).filter((v) => v.online && v.shareId !== "").map((v) => v.shareId),
  );

  const shareInfo: SessionShareInfoDto = {
    available: sharing?.available === true,
    byEmail: sharing?.byEmail === true,
    accountName: sharing?.accountName ?? "",
    accountEmail: sharing?.accountEmail ?? "",
    machineOutdated: Boolean(sess && sharing?.outdatedMachineIds.includes(sess.machineId)),
    isSharedWithMe: sharedEntry !== undefined,
    sharedByName: sharedEntry ? personDisplayName(sharedEntry.sharer) : "",
    myRole: sharedEntry
      ? sharedEntry.role === ShareRole.COLLABORATOR_DIRECT
        ? "collaborator_direct"
        : sharedEntry.role === ShareRole.COLLABORATOR
          ? "collaborator"
          : "observer"
      : "owner",
    ownerOnline: sessionPresence?.ownerOnline ?? true,
    shares: (sharing?.shares ?? [])
      .filter((s) => s.sessionId === sessionId)
      .map((s) => ({
        shareId: s.shareId,
        ownerId: s.person?.ownerId ?? "",
        name: personDisplayName(s.person),
        avatarUrl: s.person?.avatarUrl ?? "",
        accountHint: s.person?.accountHint ?? "",
        role: mapShareRole(s.role),
        online: onlineShareIds.has(s.shareId),
        createdAtSec: Number(s.createdAt?.seconds ?? 0n),
      })),
    requests: (sharing?.requests ?? [])
      .filter((r) => r.sessionId === sessionId)
      .map((r) => ({
        offerId: r.offerId,
        ownerId: r.requester?.ownerId ?? "",
        name: personDisplayName(r.requester),
        avatarUrl: r.requester?.avatarUrl ?? "",
        accountHint: r.requester?.accountHint ?? "",
        email: r.email,
        role: mapShareRole(r.role),
        here: r.here,
        expiresAtSec: Number(r.expiresAt?.seconds ?? 0n),
      })),
    emailInvites: (sharing?.emailInvites ?? [])
      .filter((inv) => inv.sessionId === sessionId)
      .map((inv) => ({
        offerId: inv.offerId,
        email: inv.email,
        role: mapShareRole(inv.role),
        here: inv.here,
        expiresAtSec: Number(inv.expiresAt?.seconds ?? 0n),
      })),
  };

  // Web Publish Info
  const pubPage = pageOf(world.published, sessionId);
  const publishInfo: SessionPublishInfoDto = {
    canPublish: sess ? canPublish(world.published, sess, world.status?.selfHosted === true) : false,
    published: pubPage !== undefined,
    url: pubPage?.url ?? "",
    publishId: pubPage?.publishId ?? "",
    mode:
      pubPage?.mode === PublishMode.PUBLIC
        ? "public"
        : pubPage?.mode === PublishMode.PEOPLE
          ? "people"
          : "",
    newerTurns: pubPage && sess ? (newerTurns(pubPage, sess) ?? null) : null,
    asks: asksOf(pubPage).map(mapPublishedViewer),
    viewers: pubPage ? addedTo(pubPage).map(mapPublishedViewer) : [],
  };

  // Migration Preflight Targets
  const migrationTargets: MigrationTargetOptionDto[] = [];
  if (sess && sess.status !== SessionStatus.ARCHIVED && !isHerConversation(sess)) {
    const others = world.machines
      .filter((m) => m.machineId !== sess.machineId)
      .sort(
        (a, b) =>
          Number(b.local) - Number(a.local) ||
          Number(b.online) - Number(a.online) ||
          a.machineName.localeCompare(b.machineName),
      );
    for (const tm of others) {
      const pre = evaluateMigrationTarget(sess, tm, machine, world.projects);
      if (pre.level === "same") continue;
      const matchedProj = matchTargetProject(sess, tm.machineId, world.projects);
      if (pre.level === "ready") {
        migrationTargets.push({
          machineId: tm.machineId,
          machineName: resolveMachineName(world, tm.machineId),
          online: tm.online,
          local: tm.local,
          level: "ready",
          blockReason: "",
          targetProjectId: pre.targetProjectId,
          needsAgentSwitch: false,
          fallbackAgents: [],
          isRunning: false,
          isWaitingInput: false,
        });
      } else if (pre.level === "resolve") {
        migrationTargets.push({
          machineId: tm.machineId,
          machineName: resolveMachineName(world, tm.machineId),
          online: tm.online,
          local: tm.local,
          level: "resolve",
          blockReason: "",
          targetProjectId: pre.targetProjectId,
          needsAgentSwitch: pre.needsAgentSwitch,
          fallbackAgents: pre.fallbackAgents,
          isRunning: pre.isRunning,
          isWaitingInput: pre.isWaitingInput,
        });
      } else {
        migrationTargets.push({
          machineId: tm.machineId,
          machineName: resolveMachineName(world, tm.machineId),
          online: tm.online,
          local: tm.local,
          level: "blocked",
          blockReason: pre.reason,
          targetProjectId: matchedProj?.projectId ?? pre.projectId ?? "",
          needsAgentSwitch: false,
          fallbackAgents: [],
          isRunning: false,
          isWaitingInput: false,
        });
      }
    }
  }

  const knownSessions = withKnownState(world.sessions, world.machines);
  const allKids = sess ? (herChildren(knownSessions).get(sess.sessionId) ?? []) : [];
  const sessionRow = sess
    ? buildSessionTreeRow(world, sess, {
        indentLevel: herParentOf(sess) ? 1 : 0,
        allChildren: allKids,
        hiddenChildCount: 0,
        unreadIds: new Set(),
        collapsedMark: "",
        now: currentNow,
      })
    : null;

  return {
    session: sessionRow,
    hasEarlierItems: proj.hasEarlierItems,
    earliestItemSeq: proj.items[0] ? proj.items[0].seq.toString() : "0",
    workState,
    waitKind,
    focusText,
    reasoningText,
    todos,
    todoWindow,
    sessionFailure: sessionFailureBanner,
    steps,
    failedWorkspaceSwitch: extractFailedWorkspaceSwitch(proj),
    transientRetry: extractTransientRetry(proj),
    backgroundTasks,
    activeBackgroundCount,
    queuedRuns,
    queuePaused,
    pendingRequests,
    proposals,
    checkpoints,
    presence,
    shareInfo,
    publishInfo,
    migrationTargets,
  };
}

// --- 5. Changes & Grants Scope Helpers ---

export interface ParsedFileDiff extends DiffFile {
  status: "added" | "deleted" | "modified" | "binary";
  additions: number;
}

export interface GroupedDirDiffDto {
  dir: string;
  files: ParsedFileDiff[];
  additions: number;
  deletions: number;
}

export function projectGroupedChanges(
  rawDiff: string,
  query: string = "",
): { files: ParsedFileDiff[]; byDir: GroupedDirDiffDto[] } {
  if (!rawDiff.trim()) {
    return { files: [], byDir: [] };
  }

  // Detect added/deleted file headers per `diff --git` chunk so status badges stay accurate.
  const statusByPath = new Map<string, "added" | "deleted">();
  let curPath = "";
  let sawOldNull = false;
  let sawNewNull = false;
  const flushHeader = () => {
    if (!curPath) return;
    if (sawOldNull && !sawNewNull) statusByPath.set(curPath, "added");
    else if (sawNewNull && !sawOldNull) statusByPath.set(curPath, "deleted");
  };
  for (const line of rawDiff.split("\n")) {
    if (line.startsWith("diff --git ")) {
      flushHeader();
      curPath = line.split(" b/").at(-1) ?? "";
      sawOldNull = false;
      sawNewNull = false;
    } else if (line.startsWith("new file mode ")) {
      sawOldNull = true;
    } else if (line.startsWith("deleted file mode ")) {
      sawNewNull = true;
    } else if (line.startsWith("--- ")) {
      if (line.slice(4).trim() === "/dev/null") sawOldNull = true;
    } else if (line.startsWith("+++ ")) {
      const p = line.slice(4).trim();
      if (p === "/dev/null") sawNewNull = true;
      else curPath = p.startsWith("b/") ? p.slice(2) : p;
    }
  }
  flushHeader();

  const parsed = parseUnifiedDiff(rawDiff);
  const byPath = new Map<string, ParsedFileDiff>();
  const files: ParsedFileDiff[] = parsed.map((f) => {
    const detected = statusByPath.get(f.path);
    const status: ParsedFileDiff["status"] = f.binary
      ? "binary"
      : (detected ?? "modified");
    const enriched: ParsedFileDiff = {
      ...f,
      status,
      additions: f.insertions,
    };
    byPath.set(f.path, enriched);
    return enriched;
  });

  const grouped = groupChangedFiles(files, query);
  const byDir: GroupedDirDiffDto[] = grouped.map((g) => ({
    dir: g.dir,
    files: g.files
      .map((entry) => byPath.get(entry.path))
      .filter((entry): entry is ParsedFileDiff => entry !== undefined),
    additions: g.additions,
    deletions: g.deletions,
  }));

  return { files, byDir };
}

export { groupChangesByRepo };

export interface GrantScopeEditorDto {
  allProjects: boolean;
  /** Array of "machineId/projectId" strings. */
  projectKeys: string[];
  allAgents: boolean;
  agents: string[];
  ttlDays: number;
  availableTtlDays: number[];
  isComplete: boolean;
}

function toCoreScopeChoice(
  choice: Pick<GrantScopeEditorDto, "allProjects" | "projectKeys" | "allAgents" | "agents" | "ttlDays">,
): ScopeChoice {
  return {
    allProjects: choice.allProjects,
    projects: new Set(choice.projectKeys),
    allAgents: choice.allAgents,
    agents: new Set(choice.agents),
    ttlDays: choice.ttlDays > 0 ? choice.ttlDays : 30,
  };
}

export function defaultGrantScope(): GrantScopeEditorDto {
  const sc = defaultScope();
  return {
    allProjects: sc.allProjects,
    projectKeys: [...sc.projects],
    allAgents: sc.allAgents,
    agents: [...sc.agents],
    ttlDays: sc.ttlDays,
    availableTtlDays: [...ttlChoices],
    isComplete: scopeComplete(sc),
  };
}

export function isGrantScopeComplete(
  choice: Pick<GrantScopeEditorDto, "allProjects" | "projectKeys" | "allAgents" | "agents">,
): boolean {
  return scopeComplete({
    allProjects: choice.allProjects,
    projects: new Set(choice.projectKeys),
    allAgents: choice.allAgents,
    agents: new Set(choice.agents),
    ttlDays: 30,
  });
}

export function projectGrantScope(
  client: Client,
  projects: readonly Project[],
): GrantScopeEditorDto {
  const sc = scopeOfClient(client, [...projects]);
  const ttlDays = client.spec && client.spec.ttlDays > 0 ? client.spec.ttlDays : sc.ttlDays;
  return {
    allProjects: sc.allProjects,
    projectKeys: [...sc.projects].sort(),
    allAgents: sc.allAgents,
    agents: [...sc.agents].sort(),
    ttlDays,
    availableTtlDays: [...ttlChoices],
    isComplete: scopeComplete(sc),
  };
}

export function buildGrantSpecFromScope(
  label: string,
  choice: GrantScopeEditorDto,
  existingClient?: Client,
): GrantSpec {
  const spec = scopeSpec(toCoreScopeChoice(choice));
  spec.label = label.trim() || existingClient?.label || existingClient?.spec?.label || "";
  if (existingClient?.spec) {
    spec.taskVisibility = existingClient.spec.taskVisibility;
    spec.maxConcurrentSessions = existingClient.spec.maxConcurrentSessions;
    spec.maxRuntimeMode = existingClient.spec.maxRuntimeMode;
  }
  return spec;
}
