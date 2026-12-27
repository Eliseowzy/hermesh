// Rich nominal Her Assistant & Office/Workbook controller for HarmonyOS ArkTS.
// Wraps HarmonyClient + @hermesh/her-client + @hermesh/core/team with offline hydrate,
// dual HerOpen streams (env + conv with resume_epoch & after_seq), exponential backoff,
// secure cards, approvals, abilities/settings, and Office/Workbook NAPI preview coordination.

import { create } from "@bufbuild/protobuf";
import {
  CallRequestSchema as HerProtoCallRequestSchema,
  CallResponseSchema as HerProtoCallResponseSchema,
  RequestSchema as HerRequestSchema,
  type Response as HerProtoResponse,
} from "@hermesh/proto/her";
import {
  DeleteHerWaitingRequestSchema,
  DeleteHerWaitingResponseSchema,
  HerCallRequestSchema,
  HerPictureSchema,
  HerReplySchema,
  type HerWaiting,
  type Machine,
} from "@hermesh/proto/local";
import { SessionStatus, type Session } from "@hermesh/proto/session";
import { displayTitle, isActive, isFailed, updatedDate } from "@hermesh/core/sessions";
import { conversationTasks } from "@hermesh/core/team";
import type {
  ApprovalDecision,
  BotSummary,
  BrowserLiveFrame,
  DeliveredFile,
  DeliveriesListResult,
  DeliverySourceCount,
  DeliverySourceFilter,
  Event,
  ModelsListResult,
  Op,
  PermissionMode,
  RoutineRunInfo,
  RoutineSummary,
  SessionInfo,
  SessionSnapshot,
  ThinkingLevel,
  TranscriptItem,
  TranscriptPage,
} from "@hermesh/her-protocol";
import {
  agentCalls,
  agentElapsed,
  agentHistoryCursor,
  agentPost,
  agentState,
  agentTitles,
  agentTokens,
  applyEvent,
  applyEvents,
  approvalPreview,
  argsOf,
  baseName,
  botChat,
  busyBubble,
  callTarget,
  conversation,
  deliveryQuote,
  findAgentTask,
  fromSnapshot,
  groupDeliveries,
  herStatus,
  isNewDelivery,
  joinDeliveries,
  mergeBots,
  modelGroups,
  onlyDeliveries,
  pendingApproval,
  progressGroups,
  routineDot,
  routineErrorHint,
  routineGroups,
  routineLine,
  RpcClient,
  runLate,
  runRows,
  runTime,
  runTook,
  segments,
  sourceGroups,
  tokensText,
  toolInput,
  toolObject,
  toolOutput,
  viewOfRun,
  withAgentHistory,
  withHistory,
  workSummary,
  agentsToRead,
  type BotFile,
  type BotItem,
  type CallResult,
  type SessionView,
  type Step,
} from "@hermesh/her-client";
import type { HarmonyClient } from "./localApi.ts";
import { base64Decode, base64Encode, concatBytes, utf8Bytes } from "./sha256.ts";
import { codingAgentTitle } from "./signingPreview.ts";
import {
  L,
  currentBcp47Locale,
  currentLanguage,
  formatDateTime,
  herL,
} from "./strings.ts";

// --- Nominal DTOs for ArkTS ---

export type HerStatusPhase = "ready" | "starting" | "offline" | "failed" | "noModel" | "firstRun";

export interface HerMachineOptionDto {
  machineId: string;
  machineName: string;
  online: boolean;
  herEnabled: boolean;
  herRunning: boolean;
  modelReady: boolean;
  unreadCount: number;
  canEnable: boolean;
  unavailableReason: string;
}

export interface HerSkillSegmentDto {
  text: string;
  skill: string;
}

export interface HerInlineImageDto {
  mimeType: string;
  base64Data: string;
}

export interface HerReplyQuoteDto {
  ref: string;
  own: boolean;
  text: string;
  partial: boolean;
  note: string;
  mark: boolean;
}

export interface HerAttachmentFileDto {
  path: string;
  name: string;
  sizeBytes: number;
  isImage: boolean;
  width: number;
  height: number;
  snapshotPath: string;
  sha256: string;
  verification: string;
  isLiveOfficeDoc: boolean;
  isDocx: boolean;
  isPptx: boolean;
  isLiveWorkbook: boolean;
  officeSessionId: string;
}

export interface HerSecureCardFieldDto {
  id: string;
  label: string;
  kind: string;
  secret: boolean;
}

export interface HerSecureCardDto {
  cardId: string;
  kind: "connect" | "site_login";
  askedByOwner: boolean;
  phase: "form" | "busy" | "signIn" | "ended";
  endedOutcome: string;
  endedSummary: string;
  note: string;
  headerLabel: string;
  title: string;
  target: string;
  url: string;
  description: string;
  primaryButtonLabel: string;
  secondaryButtonLabel: string;
  connectorName: string;
  isCommand: boolean;
  isKeyRotate: boolean;
  reconnect: boolean;
  isChromeTakeover: boolean;
  isAppFill: boolean;
  isVerifyOnly: boolean;
  isHttps: boolean;
  fields: HerSecureCardFieldDto[];
}

export interface HerDelegatedSessionCardDto {
  sessionId: string;
  title: string;
  agent: string;
  agentTitle: string;
  machine: string;
  status: string;
  timeText: string;
}

export interface HerTeamWorkCardDto {
  days: number;
  sessions: number;
  done: number;
  turns: number;
  failedTurns: number;
  tokens: number;
  tokensLabel: string;
  buckets: number[];
  topAgents: string[];
  topSenders: string[];
}

export interface HerRoutineEventDto {
  action: string;
  routineId: string;
  name: string;
  when: string;
  nextRun: string;
}

export interface HerRoutineSourceDto {
  routineId: string;
  runId: string;
  name: string;
  atMs: number;
}

export type HerConversationRowKind =
  | "user"
  | "bot"
  | "waiting"
  | "sending"
  | "attachment"
  | "question"
  | "card"
  | "session"
  | "work"
  | "routine"
  | "failure";

export interface HerConversationRowDto {
  key: string;
  kind: HerConversationRowKind;
  ts: number;
  timeText: string;
  text: string;
  segments: HerSkillSegmentDto[];
  queued: boolean;
  deliveryError: string;
  files: HerAttachmentFileDto[];
  images: HerInlineImageDto[];
  replies: HerReplyQuoteDto[];
  questionOptions: string[];
  questionOpen: boolean;
  secureCard: HerSecureCardDto | null;
  delegatedSession: HerDelegatedSessionCardDto | null;
  workSummaryCard: HerTeamWorkCardDto | null;
  routineEvent: HerRoutineEventDto | null;
  routineSource: HerRoutineSourceDto | null;
  failureMessage: string;
  failureCanRetry: boolean;
}

export interface HerApprovalDiffLineDto {
  sign: "+" | "-";
  text: string;
}

export interface HerApprovalCardDto {
  callId: string;
  agentId: string;
  agentName: string;
  toolName: string;
  question: string;
  reason: string;
  previewKind: "command" | "diff" | "content" | "args";
  previewText: string;
  diffLines: HerApprovalDiffLineDto[];
  moreLines: number;
  canAlwaysAllow: boolean;
  alwaysAllowNote: string;
  canFullAccess: boolean;
  canOpenLiveBrowser: boolean;
  liveBrowserTab: string;
}

export interface HerLiveBrowserFrameDto {
  sessionId: string;
  tab: string;
  jpegBase64: string;
  width: number;
  height: number;
  url: string;
  title: string;
}

export interface HerDelegatedTaskRowDto {
  sessionId: string;
  title: string;
  agent: string;
  agentTitle: string;
  status: "waiting" | "failed" | "running" | "done";
  timeText: string;
}

export interface HerMainStateDto {
  machineId: string;
  machineName: string;
  availableMachines: HerMachineOptionDto[];
  hasHerMachine: boolean;
  statusPhase: HerStatusPhase;
  statusDetail: string;
  botId: string;
  botName: string;
  muted: boolean;
  capsuleText: string;
  capsuleKind: "offline" | "status" | "waiting" | "needYou" | "failed" | "working" | "quiet";
  capsuleTasks: HerDelegatedTaskRowDto[];
  busyText: string;
  busyAgentIds: string[];
  rows: HerConversationRowDto[];
  pendingApproval: HerApprovalCardDto | null;
  onboardingNeeded: boolean;
  hasMoreHistory: boolean;
  loadingHistory: boolean;
  currentModel: string;
  currentThinking: string;
  permissionMode: string;
  newDeliveriesCount: number;
  routinesDot: "" | "failed" | "running";
  liveBrowserFrame: HerLiveBrowserFrameDto | null;
}

// --- Sub-page DTOs ---

export interface HerProgressPostDto {
  id: string;
  agentId: string;
  groupKey: string;
  bucket: "needsYou" | "now" | "earlier";
  state: "starting" | "running" | "waiting" | "done" | "failed" | "stopped";
  stateLabel: string;
  title: string;
  summaryLine: string;
  currentToolVerb: string;
  currentToolTarget: string;
  callsCount: number;
  editedFiles: string[];
  tokensCount: number;
  tokensLabel: string;
  elapsedMs: number;
  originKind: "user" | "routine" | "earlier";
  originLabel: string;
  originSaid: string;
  canOpen: boolean;
}

export interface HerStepRowDto {
  key: string;
  kind: "text" | "thinking" | "tool" | "workSummary" | "end";
  title: string;
  detail: string;
  inputText: string;
  outputText: string;
  state: string;
  live: boolean;
}

export interface HerProgressAgentDetailDto {
  agentId: string;
  callId: string;
  title: string;
  state: "starting" | "running" | "waiting" | "done" | "failed" | "stopped";
  stateLabel: string;
  brief: string;
  callsCount: number;
  tokensCount: number;
  tokensLabel: string;
  elapsedMs: number;
  originLabel: string;
  hasEarlierSteps: boolean;
  loadingEarlierSteps: boolean;
  canStop: boolean;
  errorMessage: string;
  steps: HerStepRowDto[];
}

export interface HerRoutineItemDto {
  id: string;
  name: string;
  state: "active" | "paused" | "finished";
  enabled: boolean;
  running: boolean;
  when: string;
  nextRun: string;
  subtitleKind: "running" | "failed" | "next" | "when";
  subtitle: string;
  hasUnseenFailure: boolean;
}

export interface HerRoutineGroupDto {
  active: HerRoutineItemDto[];
  paused: HerRoutineItemDto[];
  finished: HerRoutineItemDto[];
  dot: "" | "failed" | "running";
  routinesError: string;
}

export interface HerRoutineRunRowDto {
  key: string;
  isQuietFold: boolean;
  quietCount: number;
  runId: string;
  atText: string;
  outcome: string;
  statusLabel: string;
  isWarning: boolean;
  subtitle: string;
  canOpen: boolean;
}

export interface HerRoutineDetailDto {
  id: string;
  name: string;
  state: string;
  enabled: boolean;
  running: boolean;
  when: string;
  prompt: string;
  upcomingRunsText: string;
  runs: HerRoutineRunRowDto[];
  hasMoreRuns: boolean;
  lastRunId: string;
}

export interface HerRoutineRunDetailDto {
  routineId: string;
  routineName: string;
  routineDeleted: boolean;
  runId: string;
  outcome: string;
  statusLabel: string;
  isWarning: boolean;
  startedText: string;
  scheduledText: string;
  durationMs: number;
  lateMs: number;
  tokensCount: number;
  tokensLabel: string;
  note: string;
  report: string;
  errorHintKind: string;
  errorHintText: string;
  deliveredInChat: boolean;
  steps: HerStepRowDto[];
}

export interface HerDeliveryVersionDto {
  seq: number;
  callId: string;
  sessionId: string;
  sentAt: string;
  sentAtText: string;
  sizeBytes: number;
  text: string;
  snapshotPath: string;
  sha256: string;
  sourceKind: string;
  sourceName: string;
  replyQuote: HerReplyQuoteDto;
}

export interface HerDeliverableItemDto {
  path: string;
  name: string;
  kind: string;
  isMedia: boolean;
  isNew: boolean;
  isLiveOfficeDoc: boolean;
  isDocx: boolean;
  isPptx: boolean;
  isLiveWorkbook: boolean;
  latestSentAtText: string;
  latestText: string;
  latestSizeBytes: number;
  versionsCount: number;
  versions: HerDeliveryVersionDto[];
}

export interface HerDeliverableDayGroupDto {
  dayKey: "today" | "yesterday" | "week" | "earlier";
  dayTitle: string;
  files: HerDeliverableItemDto[];
}

export interface HerDeliverySourceOptionDto {
  sourceKey: string;
  kind: "conversation" | "routine" | "session";
  name: string;
  count: number;
  deleted: boolean;
}

export interface HerDeliverablesViewDto {
  groups: HerDeliverableDayGroupDto[];
  seenSeq: number;
  latestSeq: number;
  nextCursor: number | null;
  isOfflineCached: boolean;
  conversationSource: HerDeliverySourceOptionDto | null;
  routineSources: HerDeliverySourceOptionDto[];
  sessionSources: HerDeliverySourceOptionDto[];
  silentRoutinesCount: number;
}

export interface HerModelItemDto {
  id: string;
  name: string;
  providerId: string;
  providerName: string;
  available: boolean;
  shown: boolean;
  thinkingLevels: string[];
  defaultThinking: string;
}

export interface HerModelGroupDto {
  providerId: string;
  providerName: string;
  models: HerModelItemDto[];
}

export interface HerProviderRowDto {
  id: string;
  name: string;
  auth: string;
  credential: string;
  credentialSource: string;
  isPlan: boolean;
  keyUrl: string;
  modelsCount: number;
  shownCount: number;
  refreshing: boolean;
  listingError: string;
  dynamicModels: boolean;
  customHost: string;
  removable: boolean;
}

export interface HerSubscriptionStatusDto {
  kind: "chatgpt" | "opencode";
  state: string;
  ready: boolean;
  expired: boolean;
  pending: boolean;
  account: string;
  authorizeUrl: string;
  userCode: string;
  loginId: string;
  message: string;
}

export interface HerModelsSettingsDto {
  currentModel: string;
  currentThinking: string;
  defaultModel: string;
  menuGroups: HerModelGroupDto[];
  chatGpt: HerSubscriptionStatusDto;
  openCode: HerSubscriptionStatusDto;
  addedPlans: HerProviderRowDto[];
  availablePlans: HerProviderRowDto[];
  configuredProviders: HerProviderRowDto[];
  availableKeyProviders: HerProviderRowDto[];
}

export interface HerMemoryPageDto {
  name: string;
  path: string;
  modifiedAt: string;
}

export interface HerMemoryDto {
  text: string;
  isEmpty: boolean;
  pages: HerMemoryPageDto[];
}

export interface HerSkillItemDto {
  name: string;
  description: string;
  path: string;
  dir: string;
  command: string;
  group: "user" | "extra" | "system";
  source: string;
  enabled: boolean;
  removable: boolean;
  modelInvocable: boolean;
  argumentHint: string;
  problem: string;
}

export interface HerSkillsViewDto {
  enabled: boolean;
  activeCount: number;
  userSkills: HerSkillItemDto[];
  extraSkills: HerSkillItemDto[];
  systemSkills: HerSkillItemDto[];
  brokenSkills: HerSkillItemDto[];
}

export interface HerSkillFileEntryDto {
  path: string;
  isDir: boolean;
  sizeBytes: number;
}

export interface HerSkillDetailDto {
  dir: string;
  selectedFile: string;
  isBinary: boolean;
  contentText: string;
  files: HerSkillFileEntryDto[];
}

export interface HerSkillInstallResultDto {
  skill: HerSkillItemDto | null;
  targetDir: string;
  conflict: string;
}

export interface HerCatalogConnectorDto {
  id: string;
  name: string;
  groupId: "development" | "work" | "reference";
  groupTitle: string;
  url: string;
  about: string;
  openNoAuth: boolean;
  fillsTile: boolean;
  tokenPageUrl: string;
  connected: boolean;
}

export interface HerConnectorItemDto {
  name: string;
  title: string;
  curatedId: string;
  editable: boolean;
  enabled: boolean;
  disabledBy: string;
  isCommand: boolean;
  summary: string;
  about: string;
  authKind: "none" | "credential" | "oauth";
  signedIn: boolean;
  account: string;
  statusLook: "off" | "checking" | "ok" | "failed" | "needsLogin" | "unknown";
  statusLabel: string;
  needsOwnerAction: boolean;
  toolsCount: number;
  errorMessage: string;
  checkedAt: string;
  iconDataUri: string;
}

export interface HerConnectorToolDto {
  name: string;
  description: string;
}

export interface HerConnectorsViewDto {
  connected: HerConnectorItemDto[];
  catalog: HerCatalogConnectorDto[];
}

export interface HerConnectorDetailDto {
  connector: HerConnectorItemDto | null;
  tools: HerConnectorToolDto[];
  checkedAt: string;
}

export interface HerConnectorProbeSaveResultDto {
  saved: boolean;
  suggestedName: string;
  connectWay: "open" | "account" | "token";
  tokenReason: "" | "noAccountSignIn" | "registeredAppsOnly";
  requiresAuth: boolean;
  tools: HerConnectorToolDto[];
  errorMessage: string;
}

export interface HerChannelAccountDto {
  id: string;
  kind: "feishu" | "lark" | "telegram" | "weixin";
  name: string;
  ownerName: string;
  state: string;
  look: "claim" | "unauthorized" | "failed" | "connected" | "connecting";
  warns: boolean;
  reason: string;
  placesCount: number;
  claimed: boolean;
  problem: string;
  groupPrivacy: boolean;
  username: string;
}

export interface HerChannelsViewDto {
  accounts: HerChannelAccountDto[];
  supportedKinds: string[];
  manualScopesJson: string;
  manualEventsText: string;
  attentionCount: number;
}

export interface HerChannelRegistrationDto {
  state: string;
  accountId: string;
  errorMessage: string;
  qrUrl: string;
}

export interface HerChannelConnectedDto {
  accountId: string;
  name: string;
  claimCode: string;
}

export interface HerChannelPersonDto {
  id: string;
  name: string;
  blocked: boolean;
  isOwner: boolean;
  lastActiveText: string;
}

export interface HerChannelPlaceDto {
  id: string;
  name: string;
  isGroup: boolean;
  isMain: boolean;
  conversationId: string;
  paused: boolean;
  gone: boolean;
  updatedText: string;
  people: HerChannelPersonDto[];
}

export interface HerChannelAccountDetailDto {
  account: HerChannelAccountDto | null;
  claimCode: string;
  places: HerChannelPlaceDto[];
}

export interface HerWebSearchSourceDto {
  id: string;
  name: string;
  configured: boolean;
  enabled: boolean;
  needs: "key" | "nothing" | "account";
  keyOrigin: string;
  keyEnv: string;
  keyPageUrl: string;
  failureKind: string;
  failureAtMs: number;
}

export interface HerWebSearchDto {
  enabled: boolean;
  currentSourceId: string;
  noneEnabled: boolean;
  sources: HerWebSearchSourceDto[];
}

export interface HerWebSearchTestDto {
  saved: boolean;
  ok: boolean;
  resultCount: number;
  elapsedSeconds: number;
  errorMessage: string;
}

export interface HerBrowserSiteExceptionDto {
  origin: string;
  level: "act" | "navigate" | "ask" | "deny";
}

export interface HerBrowserSettingsDto {
  controlling: boolean;
  explicitControl: boolean | null;
  prefersYours: boolean;
  extensionUsed: boolean;
  legacyBackend: boolean;
  embedded: boolean;
  showWindow: boolean;
  os: string;
  arch: string;
  canInstallBuiltin: boolean;
  builtinProgram: string;
  systemProgram: string;
  installReceivedBytes: number;
  installTotalBytes: number;
  connectedChromeName: string;
  yoursState: "off" | "ready" | "on" | "lost" | "outdated";
  allSitesLevel: "act" | "navigate" | "ask" | "deny";
  siteExceptions: HerBrowserSiteExceptionDto[];
}

export interface HerLiveBrowserInputDto {
  sessionId: string;
  tab?: string;
  payload: Record<string, unknown>;
}

export interface HerStoragePartDto {
  kind: string;
  bytes: number;
  sharePercent: number;
}

export interface HerStorageUsageDto {
  homePath: string;
  isCustomHome: boolean;
  totalBytes: number;
  parts: HerStoragePartDto[];
}

export interface HerConsoleHttpResponseDto {
  status: number;
  body: string;
}

export interface HerConsoleLoopbackFetcher {
  request(
    url: string,
    method: "GET" | "POST",
    body?: string,
    headers?: Record<string, string>,
  ): Promise<HerConsoleHttpResponseDto>;
  openExternalUrl(url: string): Promise<void> | void;
}

export interface HerOAuthResultDto {
  state: "connected" | "pending" | "cancelled" | "failed";
  account: string;
  authorizeUrl: string;
  userCode: string;
  loginId: string;
  errorMessage: string;
}

// --- Office & Workbook DTOs ---

export type OfficePreviewFn = (docBytes: Uint8Array, requestJsonBytes: Uint8Array) => Promise<string>;

export interface OfficeDocumentPageDto {
  page: number;
  totalPages: number;
  revision: number;
  pngBase64: string;
  dirty: boolean;
  conflict: boolean;
  hasPendingOfflineUpdate: boolean;
  epoch: string;
  openedStateJson: string;
  usedFallbackRpc: boolean;
}

export interface OfficeReviewChangeLineDto {
  author: string;
  paragraph: string;
  date: string;
  kind: string;
  sign: string;
  text: string;
  delText: string;
  insText: string;
}

export interface OfficeReviewGroupDto {
  id: string;
  numericId: number | null;
  canDecide: boolean;
  changes: OfficeReviewChangeLineDto[];
}

export interface OfficeReviewActivityDto {
  revision: number;
  author: string;
  headerText: string;
  actionLabel: string;
  note: string;
  targetsText: string;
}

export interface OfficeReviewDto {
  revision: number;
  lastUndoEdit: number | null;
  groups: OfficeReviewGroupDto[];
  activity: OfficeReviewActivityDto[];
}

export interface WorkbookCellDto {
  address: string;
  row: number;
  col: number;
  text: string;
  formula: string;
}

export interface WorkbookTileDto {
  sheet: string;
  sheets: string[];
  row: number;
  lastRow: number;
  col: number;
  lastCol: number;
  colHeaders: string[];
  range: string;
  canEdit: boolean;
  sheetProtected: boolean;
  dirty: boolean;
  hasOfflineBase: boolean;
  offlineEditCount: number;
  revision: number;
  epoch: string;
  stateJson: string;
  versionJson: string;
  cells: WorkbookCellDto[];
}

// --- 25 Curated MCP Connectors Catalog (Development: 6, Work: 8, Search & Reference: 11) ---

interface CuratedCatalogSpec {
  readonly id: string;
  readonly name: string;
  readonly groupId: "development" | "work" | "reference";
  readonly groupTitle: string;
  readonly url: string;
  readonly about: string;
  readonly openNoAuth?: boolean;
  readonly fillsTile?: boolean;
  readonly tokenPageUrl?: string;
}

export const HER_CURATED_CONNECTOR_CATALOG: readonly CuratedCatalogSpec[] = [
  // Development (6)
  {
    id: "github",
    name: "GitHub",
    groupId: "development",
    groupTitle: "Development",
    url: "https://api.githubcopilot.com/mcp/",
    about: "Repositories, issues, pull requests and code search",
    fillsTile: true,
    tokenPageUrl: "https://github.com/settings/personal-access-tokens/new",
  },
  {
    id: "sentry",
    name: "Sentry",
    groupId: "development",
    groupTitle: "Development",
    url: "https://mcp.sentry.dev/mcp",
    about: "Errors, performance issues and releases",
    fillsTile: true,
  },
  {
    id: "vercel",
    name: "Vercel",
    groupId: "development",
    groupTitle: "Development",
    url: "https://mcp.vercel.com",
    about: "Projects, deployments and logs",
    fillsTile: true,
  },
  {
    id: "neon",
    name: "Neon",
    groupId: "development",
    groupTitle: "Development",
    url: "https://mcp.neon.tech/mcp",
    about: "Postgres databases and branches",
    fillsTile: true,
  },
  {
    id: "posthog",
    name: "PostHog",
    groupId: "development",
    groupTitle: "Development",
    url: "https://mcp.posthog.com/mcp",
    about: "Product analytics, dashboards and feature flags",
    fillsTile: true,
  },
  {
    id: "amplitude",
    name: "Amplitude",
    groupId: "development",
    groupTitle: "Development",
    url: "https://mcp.amplitude.com/mcp",
    about: "Product analytics, charts and cohorts",
  },
  // Work (8)
  {
    id: "notion",
    name: "Notion",
    groupId: "work",
    groupTitle: "Work",
    url: "https://mcp.notion.com/mcp",
    about: "Pages, databases and comments",
  },
  {
    id: "linear",
    name: "Linear",
    groupId: "work",
    groupTitle: "Work",
    url: "https://mcp.linear.app/mcp",
    about: "Issues, projects and cycles",
    fillsTile: true,
  },
  {
    id: "airtable",
    name: "Airtable",
    groupId: "work",
    groupTitle: "Work",
    url: "https://mcp.airtable.com/mcp",
    about: "Bases, tables and records",
  },
  {
    id: "canva",
    name: "Canva",
    groupId: "work",
    groupTitle: "Work",
    url: "https://mcp.canva.com/mcp",
    about: "Designs, templates and exports",
  },
  {
    id: "monday",
    name: "monday.com",
    groupId: "work",
    groupTitle: "Work",
    url: "https://mcp.monday.com/mcp",
    about: "Boards, items and updates",
  },
  {
    id: "todoist",
    name: "Todoist",
    groupId: "work",
    groupTitle: "Work",
    url: "https://ai.todoist.net/mcp",
    about: "Tasks, projects and due dates",
  },
  {
    id: "granola",
    name: "Granola",
    groupId: "work",
    groupTitle: "Work",
    url: "https://mcp.granola.ai/mcp",
    about: "Meeting notes and transcripts",
    fillsTile: true,
  },
  {
    id: "fireflies",
    name: "Fireflies",
    groupId: "work",
    groupTitle: "Work",
    url: "https://api.fireflies.ai/mcp",
    about: "Meeting transcripts and summaries",
  },
  // Search & Reference (11)
  {
    id: "context7",
    name: "Context7",
    groupId: "reference",
    groupTitle: "Search & Reference",
    url: "https://mcp.context7.com/mcp",
    about: "Up-to-date library documentation for writing code",
    openNoAuth: true,
    fillsTile: true,
  },
  {
    id: "deepwiki",
    name: "DeepWiki",
    groupId: "reference",
    groupTitle: "Search & Reference",
    url: "https://mcp.deepwiki.com/mcp",
    about: "Documentation and answers for public repositories",
    openNoAuth: true,
    fillsTile: true,
  },
  {
    id: "gitmcp",
    name: "GitMCP",
    groupId: "reference",
    groupTitle: "Search & Reference",
    url: "https://gitmcp.io/docs",
    about: "Documentation of any GitHub repository",
    openNoAuth: true,
  },
  {
    id: "exa",
    name: "Exa",
    groupId: "reference",
    groupTitle: "Search & Reference",
    url: "https://mcp.exa.ai/mcp",
    about: "Web search built for AI",
    openNoAuth: true,
    fillsTile: true,
  },
  {
    id: "tavily",
    name: "Tavily",
    groupId: "reference",
    groupTitle: "Search & Reference",
    url: "https://mcp.tavily.com/mcp",
    about: "Web search and page extraction",
    fillsTile: true,
  },
  {
    id: "jina",
    name: "Jina",
    groupId: "reference",
    groupTitle: "Search & Reference",
    url: "https://mcp.jina.ai/v1",
    about: "Read web pages and search the web",
    openNoAuth: true,
  },
  {
    id: "apify",
    name: "Apify",
    groupId: "reference",
    groupTitle: "Search & Reference",
    url: "https://mcp.apify.com",
    about: "Web scrapers and crawlers",
  },
  {
    id: "huggingface",
    name: "Hugging Face",
    groupId: "reference",
    groupTitle: "Search & Reference",
    url: "https://huggingface.co/mcp",
    about: "Models, datasets and papers",
    openNoAuth: true,
  },
  {
    id: "microsoft-learn",
    name: "Microsoft Learn",
    groupId: "reference",
    groupTitle: "Search & Reference",
    url: "https://learn.microsoft.com/api/mcp",
    about: "Microsoft’s official documentation",
    openNoAuth: true,
  },
  {
    id: "aws-knowledge",
    name: "AWS Knowledge",
    groupId: "reference",
    groupTitle: "Search & Reference",
    url: "https://knowledge-mcp.global.api.aws",
    about: "AWS documentation and guidance",
    openNoAuth: true,
    fillsTile: true,
  },
  {
    id: "cloudflare-docs",
    name: "Cloudflare Docs",
    groupId: "reference",
    groupTitle: "Search & Reference",
    url: "https://docs.mcp.cloudflare.com/mcp",
    about: "Cloudflare’s developer documentation",
    openNoAuth: true,
  },
] as const;

const HER_PLAN_ORDER = [
  "bailian-token-plan",
  "tencent-token-plan",
  "volcengine-agent-plan",
  "volcengine-coding-plan",
  "zai-coding-plan",
  "zhipu-coding-plan",
  "opencode-go",
] as const;

const INITIAL_HISTORY_LIMIT = 40;
const MAX_OFFICE_SOURCE_CHARS = 22_369_624;
const MAX_WORKBOOK_RESET_BYTES = 16_777_216;
const EXCEL_NUMERIC_RE = /^-?(0|[1-9][0-9]*)(\.[0-9]+)?$/;

// --- Internal JSON & Protocol Helpers ---

type JsonRecord = Record<string, unknown>;

function asRecord(v: unknown): JsonRecord | null {
  return v !== null && typeof v === "object" && !Array.isArray(v) ? (v as JsonRecord) : null;
}

function asArray(v: unknown): unknown[] {
  return Array.isArray(v) ? v : [];
}

function asString(v: unknown, fallback: string = ""): string {
  return typeof v === "string" ? v : fallback;
}

function asNumber(v: unknown, fallback: number = 0): number {
  return typeof v === "number" && Number.isFinite(v) ? v : fallback;
}

function asBool(v: unknown, fallback: boolean = false): boolean {
  return typeof v === "boolean" ? v : fallback;
}

function randomHexId(prefix: string): string {
  let out = prefix;
  for (let i = 0; i < 4; i++) {
    out += Math.floor(Math.random() * 0x100000000)
      .toString(16)
      .padStart(8, "0");
  }
  return out;
}

function delayMs(ms: number): Promise<void> {
  return new Promise((resolve) => {
    setTimeout(resolve, ms);
  });
}

class HerRpcCallError extends Error {
  readonly code: number;
  readonly kind: string;

  constructor(code: number, message: string, data?: unknown) {
    const rec = asRecord(data);
    const kind = asString(rec?.kind, "internal_error");
    super(
      kind === "method_not_found"
        ? herL("Hermesh on that computer is older and doesn’t have this yet. Update Hermesh there, then try again.")
        : message,
    );
    this.code = code;
    this.kind = kind;
  }
}

function decodeProtoHerResponse(resp: HerProtoResponse | undefined): unknown {
  if (!resp) return {};
  if (resp.error) {
    let data: unknown = undefined;
    if (resp.error.data.length > 0) {
      try {
        data = JSON.parse(new TextDecoder().decode(resp.error.data));
      } catch {
        // Leave non-JSON error data undefined
      }
    }
    throw new HerRpcCallError(resp.error.code, resp.error.message, data);
  }
  if (resp.result.length === 0) return {};
  return JSON.parse(new TextDecoder().decode(resp.result)) as unknown;
}

function excelColName(index: number): string {
  let n = index;
  let result = "";
  while (n > 0) {
    n -= 1;
    result = String.fromCharCode(65 + (n % 26)) + result;
    n = Math.trunc(n / 26);
  }
  return result;
}

function parseCellCoords(addr: string): { row: number; col: number } {
  const m = /^([A-Z]+)(\d+)$/i.exec(addr.trim());
  if (!m) return { row: 0, col: 0 };
  const letters = (m[1] ?? "").toUpperCase();
  let col = 0;
  for (let i = 0; i < letters.length; i++) {
    col = col * 26 + (letters.charCodeAt(i) - 64);
  }
  return { row: Number.parseInt(m[2] ?? "0", 10), col };
}

function classifyOfficeExtension(pathOrName: string): {
  isDocx: boolean;
  isPptx: boolean;
  isLiveOfficeDoc: boolean;
  isLiveWorkbook: boolean;
} {
  const lower = pathOrName.toLowerCase();
  const isDocx = lower.endsWith(".docx");
  const isPptx = lower.endsWith(".pptx");
  const isLiveWorkbook = lower.endsWith(".xlsx") || lower.endsWith(".xlsm");
  return {
    isDocx,
    isPptx,
    isLiveOfficeDoc: isDocx || isPptx,
    isLiveWorkbook,
  };
}

function fillCardOps(ops: unknown, values: Readonly<Record<string, string>>): unknown {
  if (typeof ops === "string") {
    if (ops.startsWith("<value:") && ops.endsWith(">") && ops.length >= 8) {
      const fieldId = ops.slice(7, -1);
      if (fieldId in values) {
        return values[fieldId];
      }
    }
    return ops;
  }
  if (Array.isArray(ops)) {
    return ops.map((item) => fillCardOps(item, values));
  }
  const rec = asRecord(ops);
  if (rec) {
    const out: JsonRecord = {};
    for (const [k, v] of Object.entries(rec)) {
      out[k] = fillCardOps(v, values);
    }
    return out;
  }
  return ops;
}

interface ParsedSecureCard {
  id: string;
  kind: "connect" | "site_login";
  askedBy: string;
  expiresAtMs: number | null;
  ops: unknown;
  connect: {
    name: string;
    url: string;
    host: string;
    command: string | null;
    args: string[];
    env: Record<string, string>;
    reconnect: boolean;
    signIn: string;
    fields: Array<{ id: string; label: string }>;
  } | null;
  siteLogin: {
    mode: string;
    origin: string;
    host: string;
    title: string;
    browser: string;
    tab: string;
    fields: Array<{ id: string; label: string; kind: string; secret: boolean }>;
  } | null;
}

function parseRawSecureCard(raw: unknown): ParsedSecureCard | null {
  const c = asRecord(raw);
  if (!c) return null;
  const id = asString(c.id);
  const kind = asString(c.kind);
  const expiresStr = asString(c.expires_at);
  const body = asRecord(c.body);
  if (!id || (kind !== "connect" && kind !== "site_login") || !expiresStr || !Array.isArray(c.ops) || !body) {
    return null;
  }
  const expMs = Date.parse(expiresStr);
  const expiresAtMs = Number.isFinite(expMs) ? expMs : null;
  const askedBy = asString(c.asked_by, "owner");

  if (kind === "connect") {
    const name = asString(body.name);
    const host = asString(body.host);
    const cmd = asString(body.command) || null;
    if (!name || !Array.isArray(body.fields) || (!host && !cmd)) return null;
    const envObj = asRecord(body.env) ?? {};
    const env: Record<string, string> = {};
    for (const [k, v] of Object.entries(envObj)) {
      if (typeof v === "string") env[k] = v;
    }
    const fields: Array<{ id: string; label: string }> = [];
    for (const f of asArray(body.fields)) {
      const fr = asRecord(f);
      const fid = asString(fr?.id);
      if (fid) fields.push({ id: fid, label: asString(fr?.label, fid) });
    }
    return {
      id,
      kind: "connect",
      askedBy,
      expiresAtMs,
      ops: c.ops,
      connect: {
        name,
        url: asString(body.url),
        host,
        command: cmd,
        args: asArray(body.args).filter((x): x is string => typeof x === "string"),
        env,
        reconnect: asBool(body.reconnect),
        signIn: asString(body.sign_in, "none"),
        fields,
      },
      siteLogin: null,
    };
  }

  const origin = asString(body.origin);
  const host = asString(body.host);
  if (!origin || !host) return null;
  const mode = asString(body.mode, "fill");
  const tab = asString(body.tab);
  const fields: Array<{ id: string; label: string; kind: string; secret: boolean }> = [];
  if (mode === "chrome_takeover") {
    if (!tab) return null;
  } else {
    for (const f of asArray(body.fields)) {
      const fr = asRecord(f);
      const fid = asString(fr?.id);
      if (fid) {
        fields.push({
          id: fid,
          label: asString(fr?.label, fid),
          kind: asString(fr?.kind, "password"),
          secret: asBool(fr?.secret, true),
        });
      }
    }
    if (fields.length === 0) return null;
  }
  return {
    id,
    kind: "site_login",
    askedBy,
    expiresAtMs,
    ops: c.ops,
    connect: null,
    siteLogin: {
      mode,
      origin,
      host,
      title: asString(body.title),
      browser: asString(body.browser),
      tab,
      fields,
    },
  };
}

function capitalizeFirst(s: string): string {
  if (!s) return "";
  return `${s.slice(0, 1).toUpperCase()}${s.slice(1)}`;
}

function connectorKeySegment(name: string): string {
  return /^[A-Za-z0-9_-]+$/.test(name) ? name : JSON.stringify(name);
}

function suggestConnectorName(rawUrl: string, taken: ReadonlySet<string>): string {
  let base = "";
  try {
    const u = new URL(rawUrl.trim());
    if ((u.protocol === "https:" || u.protocol === "http:") && u.hostname && /[A-Za-z]/.test(u.hostname)) {
      const ignored = new Set(["mcp", "api", "www", "server"]);
      const parts = u.hostname.split(".").filter((p) => p.length > 0 && !ignored.has(p.toLowerCase()));
      const chosen = parts.length > 1 ? (parts[parts.length - 2] ?? u.hostname) : (parts[0] ?? u.hostname);
      base = chosen
        .toLowerCase()
        .replace(/[^a-z0-9_-]+/g, "-")
        .replace(/^-+|-+$/g, "")
        .slice(0, 32);
    }
  } catch {
    base = "";
  }
  const stem = base || "server";
  let candidate = stem;
  let n = 2;
  while (taken.has(candidate)) {
    const suffix = `-${n}`;
    candidate = `${stem.slice(0, 32 - suffix.length)}${suffix}`;
    n += 1;
  }
  return candidate;
}

interface OutgoingMessageDraft {
  id: string;
  text: string;
  files: string[];
  images: HerInlineImageDto[];
  replies: HerReplyQuoteDto[];
  ts: number;
  delivered: boolean;
  error: string;
}

// --- HerController ---

export class HerController {
  readonly client: HarmonyClient;

  private machines: Machine[] = [];
  private worldSessions: Session[] = [];
  private selectedMachineId: string = "";
  private conversationId: string = "";
  private pausedState: boolean = false;
  private stoppedState: boolean = false;

  // Live & offline cached Her state
  private botsList: BotSummary[] = [];
  private modelsResult: ModelsListResult = { models: [], providers: [] };
  private knownSkillNames = new Set<string>();
  private liveView: SessionView | null = null;
  private keptBot: BotSummary | null = null;
  private keptView: SessionView | null = null;
  private keptDeliveries: DeliveriesListResult | null = null;
  private waitingList: HerWaiting[] = [];
  private sendingList: OutgoingMessageDraft[] = [];
  private answeredCards = new Map<string, { state: string; note: string }>();
  private seenRoutineFailures: Record<string, string> = {};
  private unfoldedQuietRuns = new Set<string>();

  // Stream & retry management
  private envHandle: { rpc: RpcClient; close: () => void } | null = null;
  private convHandle: { rpc: RpcClient; close: () => void } | null = null;
  private envConnectionId: string = "";
  private convConnectionId: string = "";
  private openedSessionId: string = "";
  private resumeEpoch: string = "";
  private noModelState: boolean = false;
  private convErrorText: string = "";
  private envTimer: ReturnType<typeof setTimeout> | null = null;
  private convTimer: ReturnType<typeof setTimeout> | null = null;
  private envFailures: number = 0;
  private convFailures: number = 0;
  private streamEpoch: number = 0;

  // Paging & live browser state
  private loadingHistoryState: boolean = false;
  private loadingAgentHistoryIds = new Set<string>();
  private latestLiveFrame: HerLiveBrowserFrameDto | null = null;

  private readonly listeners = new Set<(state: HerMainStateDto) => void>();

  constructor(client: HarmonyClient) {
    this.client = client;
  }

  subscribe(listener: (state: HerMainStateDto) => void): () => void {
    this.listeners.add(listener);
    listener(this.getState());
    return () => {
      this.listeners.delete(listener);
    };
  }

  private emit(): void {
    if (this.listeners.size === 0) return;
    const snap = this.getState();
    for (const listener of this.listeners) {
      listener(snap);
    }
  }

  updateWorld(machines: readonly Machine[], sessions?: readonly Session[]): void {
    this.machines = [...machines];
    if (sessions !== undefined) {
      this.worldSessions = [...sessions];
    }

    const herMachines = this.herEnabledMachines();
    const prevId = this.selectedMachineId;
    if (!prevId || !herMachines.some((m) => m.machineId === prevId)) {
      this.selectedMachineId = herMachines[0]?.machineId ?? "";
    }

    if (this.selectedMachineId !== prevId) {
      this.resetMachineSessionState();
      if (this.selectedMachineId) {
        void this.hydrateOfflineState(this.selectedMachineId);
      }
    }

    this.ensureStreams();
    this.emit();
  }

  selectMachine(machineId: string): void {
    if (machineId === this.selectedMachineId) return;
    this.selectedMachineId = machineId;
    this.resetMachineSessionState();
    if (machineId) {
      void this.hydrateOfflineState(machineId);
    }
    this.ensureStreams();
    this.emit();
  }

  setConversation(conversation?: string): void {
    const next = conversation ?? "";
    if (next === this.conversationId) return;
    this.conversationId = next;
    this.closeConvStream();
    this.liveView = null;
    this.openedSessionId = "";
    this.resumeEpoch = "";
    this.ensureStreams();
    this.emit();
  }

  async enableHerOnMachine(machineId: string): Promise<void> {
    await this.client.setHer({
      machineId,
      enabled: true,
    });
    this.selectMachine(machineId);
  }

  async disableHerOnMachine(machineId: string, erase: boolean = false): Promise<void> {
    await this.client.setHer({
      machineId,
      enabled: false,
      erase,
    });
  }

  pause(): void {
    if (this.pausedState) return;
    this.pausedState = true;
    this.clearTimers();
    this.closeEnvStream();
    this.closeConvStream();
    this.emit();
  }

  resume(): void {
    this.stoppedState = false;
    const wasPaused = this.pausedState;
    this.pausedState = false;
    this.envFailures = 0;
    this.convFailures = 0;
    if (this.selectedMachineId && !this.liveView) {
      void this.hydrateOfflineState(this.selectedMachineId);
    }
    if (wasPaused || !this.envHandle || !this.convHandle) {
      this.ensureStreams();
    }
    this.emit();
  }

  reconnectNow(): void {
    this.stoppedState = false;
    this.pausedState = false;
    this.envFailures = 0;
    this.convFailures = 0;
    this.convErrorText = "";
    this.clearTimers();
    this.closeEnvStream();
    this.closeConvStream();
    this.ensureStreams();
    this.emit();
  }

  stop(): void {
    this.stoppedState = true;
    this.clearTimers();
    this.closeEnvStream();
    this.closeConvStream();
  }

  private resetMachineSessionState(): void {
    this.streamEpoch += 1;
    this.clearTimers();
    this.closeEnvStream();
    this.closeConvStream();
    this.botsList = [];
    this.modelsResult = { models: [], providers: [] };
    this.liveView = null;
    this.keptBot = null;
    this.keptView = null;
    this.keptDeliveries = null;
    this.waitingList = [];
    this.sendingList = [];
    this.answeredCards.clear();
    this.openedSessionId = "";
    this.resumeEpoch = "";
    this.noModelState = false;
    this.convErrorText = "";
    this.envFailures = 0;
    this.convFailures = 0;
    this.latestLiveFrame = null;
  }

  private clearTimers(): void {
    if (this.envTimer !== null) {
      clearTimeout(this.envTimer);
      this.envTimer = null;
    }
    if (this.convTimer !== null) {
      clearTimeout(this.convTimer);
      this.convTimer = null;
    }
  }

  private closeEnvStream(): void {
    const h = this.envHandle;
    this.envHandle = null;
    this.envConnectionId = "";
    if (h) h.close();
  }

  private closeConvStream(): void {
    const h = this.convHandle;
    this.convHandle = null;
    this.convConnectionId = "";
    if (h) h.close();
  }

  private herEnabledMachines(): Machine[] {
    return this.machines
      .filter((m) => m.her?.enabled === true || m.status?.her?.enabled === true)
      .sort((a, b) => a.machineName.localeCompare(b.machineName));
  }

  private activeMachine(): Machine | undefined {
    return this.machines.find((m) => m.machineId === this.selectedMachineId);
  }

  private activeBot(): BotSummary | null {
    const fromEnv = this.botsList.find((b) => b.default === true) ?? this.botsList[0];
    if (fromEnv) return fromEnv;
    return this.conversationId === "" ? this.keptBot : null;
  }

  private activeSessionView(): SessionView | null {
    if (!this.liveView) {
      return this.conversationId === "" ? this.keptView : null;
    }
    if (
      this.conversationId === "" &&
      !this.convConnectionId &&
      this.keptView &&
      this.keptView.info.session_id === this.liveView.info.session_id &&
      this.keptView.lastSeq > this.liveView.lastSeq
    ) {
      return this.keptView;
    }
    return this.liveView;
  }

  private async hydrateOfflineState(machineId: string): Promise<void> {
    const epoch = this.streamEpoch;
    try {
      const [convRes, waitingRes] = await Promise.all([
        this.client.getHerConversation(machineId),
        this.client.listHerWaiting(machineId),
      ]);
      if (epoch !== this.streamEpoch || machineId !== this.selectedMachineId) return;

      const dec = new TextDecoder();
      if (convRes.bot.length > 0) {
        try {
          this.keptBot = JSON.parse(dec.decode(convRes.bot)) as BotSummary;
        } catch {
          this.keptBot = null;
        }
      }
      if (convRes.snapshot.length > 0) {
        try {
          const snap = JSON.parse(dec.decode(convRes.snapshot)) as SessionSnapshot;
          this.keptView = fromSnapshot(snap);
        } catch {
          this.keptView = null;
        }
      }
      if (convRes.deliveries.length > 0) {
        try {
          this.keptDeliveries = JSON.parse(dec.decode(convRes.deliveries)) as DeliveriesListResult;
        } catch {
          this.keptDeliveries = null;
        }
      }
      this.waitingList = [...waitingRes.waiting];
      this.ensureStreams();
      this.emit();
    } catch {
      // Offline cache may be empty on a brand-new install
    }
  }

  private async refreshWaitingList(): Promise<void> {
    const machineId = this.selectedMachineId;
    if (!machineId) return;
    try {
      const res = await this.client.listHerWaiting(machineId);
      if (machineId === this.selectedMachineId) {
        this.waitingList = [...res.waiting];
        this.emit();
      }
    } catch {
      // Keep existing outbox snapshot on transient local query failure
    }
  }

  private ensureStreams(): void {
    if (this.pausedState || this.stoppedState) return;
    const m = this.activeMachine();
    if (!m) {
      this.closeEnvStream();
      this.closeConvStream();
      return;
    }
    const reachable = m.online || m.local;
    const running = m.her?.running === true || m.status?.her?.running === true;
    if (!reachable || !running) {
      this.closeEnvStream();
      this.closeConvStream();
      return;
    }

    if (!this.envHandle && this.envTimer === null) {
      this.openEnvStream(m.machineId);
    }

    const bot = this.activeBot();
    if (bot && !this.convHandle && this.convTimer === null) {
      if (!this.noModelState || m.her?.modelReady === true || m.status?.her?.modelReady === true) {
        this.openConvStream(m.machineId, bot.id);
      }
    }
  }

  private backoffMs(failures: number): number {
    const sec = Math.min(30, 1 << Math.min(5, Math.max(0, failures - 1)));
    return sec * 1000;
  }

  private openEnvStream(machineId: string): void {
    const epoch = this.streamEpoch;
    let didOpen = false;

    const handle = this.client.openHerRpcClient(machineId, {
      setup: [
        { method: "bots/subscribe", params: {} },
        { method: "models/list", params: {} },
      ],
      onOpened: (responses: CallResult[], connectionId: string) => {
        if (epoch !== this.streamEpoch || machineId !== this.selectedMachineId) return;
        const first = responses[0];
        if (!first || "error" in first) {
          return;
        }
        didOpen = true;
        this.envFailures = 0;
        this.envConnectionId = connectionId;
        const botsRes = asRecord(first.result);
        if (botsRes && Array.isArray(botsRes.bots)) {
          this.botsList = botsRes.bots as BotSummary[];
        }
        const second = responses[1];
        if (second && "result" in second && asRecord(second.result)) {
          this.modelsResult = second.result as ModelsListResult;
        }
        void this.refreshKnownSkills();
        this.ensureStreams();
        this.emit();
      },
    });

    this.envHandle = handle;

    handle.rpc.on("bots/changed", (p) => {
      if (epoch !== this.streamEpoch) return;
      const prevBotId = this.activeBot()?.id ?? "";
      this.botsList = mergeBots(this.botsList, p.bots ?? [], p.deleted ?? []);
      const nextBotId = this.activeBot()?.id ?? "";
      if (nextBotId && nextBotId !== prevBotId) {
        this.closeConvStream();
        this.liveView = null;
        this.resumeEpoch = "";
        this.ensureStreams();
      } else if (nextBotId && !this.convHandle) {
        this.ensureStreams();
      }
      this.emit();
    });

    handle.rpc.on("models/changed", () => {
      if (epoch !== this.streamEpoch) return;
      void this.refreshEnvModels();
    });

    handle.rpc.on("skills/changed", () => {
      if (epoch !== this.streamEpoch) return;
      void this.refreshKnownSkills();
    });

    handle.rpc.on("browser/live_frame", (frame: BrowserLiveFrame) => {
      if (epoch !== this.streamEpoch) return;
      this.latestLiveFrame = {
        sessionId: frame.session_id,
        tab: frame.tab,
        jpegBase64: frame.data,
        width: frame.width,
        height: frame.height,
        url: frame.url,
        title: frame.title,
      };
      this.emit();
    });

    handle.rpc.onClose(() => {
      if (this.envHandle !== handle) return;
      this.envHandle = null;
      this.envConnectionId = "";
      if (epoch !== this.streamEpoch || this.pausedState || this.stoppedState) return;
      this.envFailures = didOpen ? 1 : this.envFailures + 1;
      const wait = this.backoffMs(this.envFailures);
      this.envTimer = setTimeout(() => {
        this.envTimer = null;
        this.ensureStreams();
      }, wait);
      this.emit();
    });
  }

  private async refreshEnvModels(): Promise<void> {
    if (!this.envConnectionId || !this.selectedMachineId) return;
    try {
      const raw = await this.callHer(this.envConnectionId, "models/list", {});
      if (asRecord(raw)) {
        this.modelsResult = raw as ModelsListResult;
        if (this.noModelState && this.modelsResult.models.some((m) => m.available)) {
          this.noModelState = false;
          this.ensureStreams();
        }
        this.emit();
      }
    } catch {
      // Next notification or manual load will retry
    }
  }

  private async refreshKnownSkills(): Promise<void> {
    if (!this.envConnectionId || !this.selectedMachineId) return;
    try {
      const raw = asRecord(await this.callHer(this.envConnectionId, "skills/list", {}));
      if (!raw) return;
      const names = new Set<string>();
      for (const s of asArray(raw.skills)) {
        const sr = asRecord(s);
        const name = asString(sr?.name);
        const state = asString(sr?.state, "active");
        if (name && state !== "invalid" && state !== "shadowed") {
          names.add(name);
        }
      }
      this.knownSkillNames = names;
      this.emit();
    } catch {
      // Skills list is optional for mention tag highlighting
    }
  }

  private openConvStream(machineId: string, botId: string): void {
    const epoch = this.streamEpoch;
    let didOpen = false;

    const openParams: JsonRecord = {
      bot_id: botId,
      events: {
        exclude: ["text_delta", "thinking_delta", "tool_call_delta", "tool_progress"],
      },
      history_limit: INITIAL_HISTORY_LIMIT,
    };
    if (this.conversationId) {
      openParams.conversation = this.conversationId;
    }
    if (this.liveView && this.resumeEpoch) {
      openParams.session_id = this.liveView.info.session_id;
      openParams.resume_epoch = this.resumeEpoch;
      openParams.after_seq = this.liveView.lastSeq;
    }

    const handle = this.client.openHerRpcClient(machineId, {
      setup: [{ method: "bots/open", params: openParams }],
      onOpened: (responses: CallResult[], connectionId: string) => {
        if (epoch !== this.streamEpoch || machineId !== this.selectedMachineId) return;
        const first = responses[0];
        if (!first) return;
        if ("error" in first) {
          const errKind = asString(asRecord(first.error.data)?.kind);
          if (errKind === "no_model") {
            this.noModelState = true;
            this.convErrorText = "";
          } else if (errKind !== "bot_not_found") {
            this.convErrorText = first.error.message;
          }
          this.emit();
          return;
        }

        const res = asRecord(first.result);
        if (!res) return;
        didOpen = true;
        this.convFailures = 0;
        this.noModelState = false;
        this.convErrorText = "";
        this.convConnectionId = connectionId;
        this.openedSessionId = asString(res.session_id);
        const nextEpoch = asString(res.resume_epoch);
        if (nextEpoch) {
          this.resumeEpoch = nextEpoch;
        }

        const incremental = asBool(res.incremental) && this.liveView?.info.session_id === this.openedSessionId;
        if (incremental && this.liveView) {
          const evs = asArray(res.events) as Event[];
          let updated = applyEvents(this.liveView, evs);
          const serverSeq = asNumber(res.last_seq, updated.lastSeq);
          if (serverSeq > updated.lastSeq) {
            updated = { ...updated, lastSeq: serverSeq };
          }
          this.liveView = updated;
        } else if (asRecord(res.snapshot)) {
          this.liveView = fromSnapshot(res.snapshot as SessionSnapshot);
        }

        this.settleSendingQueue(true);
        if (this.waitingList.length > 0) {
          void this.refreshWaitingList();
        }
        void this.markBotReadIfNeeded();
        this.emit();
      },
    });

    this.convHandle = handle;

    handle.rpc.on("session/event", (p) => {
      if (epoch !== this.streamEpoch) return;
      if (!this.liveView || p.session_id !== this.openedSessionId) return;
      this.liveView = applyEvent(this.liveView, p.event);
      this.settleSendingQueue(false);
      this.emit();
    });

    handle.rpc.on("session/detached", (p) => {
      if (epoch !== this.streamEpoch) return;
      if (p.session_id === this.openedSessionId) {
        this.closeConvStream();
        this.ensureStreams();
      }
    });

    handle.rpc.onClose(() => {
      if (this.convHandle !== handle) return;
      this.convHandle = null;
      this.convConnectionId = "";
      if (epoch !== this.streamEpoch || this.pausedState || this.stoppedState) return;
      if (this.noModelState) {
        this.emit();
        return;
      }
      this.convFailures = didOpen ? 1 : this.convFailures + 1;
      const wait = this.backoffMs(this.convFailures);
      this.convTimer = setTimeout(() => {
        this.convTimer = null;
        this.ensureStreams();
      }, wait);
      this.emit();
    });
  }

  private async markBotReadIfNeeded(): Promise<void> {
    if (this.conversationId !== "" || !this.envConnectionId) return;
    const bot = this.activeBot();
    if (!bot || (bot.unread ?? 0) <= 0) return;
    try {
      await this.callHer(this.envConnectionId, "bots/read", { bot_id: bot.id });
    } catch {
      // Non-fatal read receipt
    }
  }

  private async callHer(
    connectionId: string,
    method: string,
    params: unknown = {},
    timeoutMs: number = 60000,
  ): Promise<unknown> {
    const machineId = this.selectedMachineId;
    if (!machineId) {
      throw new Error(herL("Her isn’t on"));
    }
    const enc = new TextEncoder();
    const callProto = create(HerProtoCallRequestSchema, {
      connectionId,
      locale: currentBcp47Locale(),
      request: create(HerRequestSchema, {
        method,
        params: params !== undefined ? enc.encode(JSON.stringify(params)) : new Uint8Array(0),
      }),
    });
    const resp = await this.client.call(
      "HerCall",
      HerCallRequestSchema,
      HerProtoCallResponseSchema,
      { machineId, call: callProto },
      timeoutMs,
    );
    return decodeProtoHerResponse(resp.response);
  }

  private callEnvOrAlone(method: string, params: unknown = {}, timeoutMs: number = 60000): Promise<unknown> {
    return this.callHer(this.envConnectionId || "", method, params, timeoutMs);
  }

  private settleSendingQueue(dropDeliveredWithoutEcho: boolean): void {
    if (this.sendingList.length === 0 || !this.liveView) return;
    const items = botChat(this.liveView);
    const seenKeys = new Set(items.map((it) => it.key));
    const userMessages = items
      .filter((it): it is Extract<BotItem, { kind: "user" }> => it.kind === "user")
      .map((it) => ({ text: it.text.trim(), ts: it.ts, used: false }));

    const waitingIds = new Set(this.waitingList.map((w) => w.id));
    this.sendingList = this.sendingList.filter((msg) => {
      if (waitingIds.has(msg.id) || seenKeys.has(msg.id)) return false;
      const trimmed = msg.text.trim();
      const matched = userMessages.find((u) => !u.used && u.text === trimmed && u.ts >= msg.ts - 60_000);
      if (matched) {
        matched.used = true;
        return false;
      }
      if (dropDeliveredWithoutEcho && msg.delivered) return false;
      return true;
    });
  }

  // --- Main State Projection ---

  getState(): HerMainStateDto {
    const herMachines = this.herEnabledMachines();
    const availableMachines: HerMachineOptionDto[] = this.machines.map((m) => {
      const enabled = m.her?.enabled === true || m.status?.her?.enabled === true;
      const running = m.her?.running === true || m.status?.her?.running === true;
      const modelReady = m.her?.modelReady === true || m.status?.her?.modelReady === true;
      const unsupported = m.status?.her?.unsupported || m.her?.unsupported || "";
      const hasHerProto = !m.status || m.status.her !== undefined;
      let unavailableReason = "";
      if (!enabled) {
        if (!hasHerProto) unavailableReason = L("Update Hermesh on this machine first");
        else if (unsupported) unavailableReason = unsupported;
        else if (!m.online && !m.local) unavailableReason = L("Offline");
      }
      return {
        machineId: m.machineId,
        machineName: m.machineName || m.status?.name || m.machineId.slice(0, 12),
        online: m.online || m.local,
        herEnabled: enabled,
        herRunning: running,
        modelReady,
        unreadCount: m.her?.unread ?? 0,
        canEnable: !enabled && unavailableReason === "",
        unavailableReason,
      };
    });

    const activeMachine = this.activeMachine();
    const machineName =
      activeMachine?.machineName || activeMachine?.status?.name || this.selectedMachineId.slice(0, 12);
    const bot = this.activeBot();
    const botId = bot?.id ?? "";
    const botName = bot?.name || "Her";
    const muted = bot?.muted === true;
    const view = this.activeSessionView();

    let statusPhase: HerStatusPhase = "firstRun";
    let statusDetail = "";
    if (herMachines.length === 0 || !activeMachine) {
      statusPhase = "firstRun";
      statusDetail = L("Choose a computer for Her to run on");
    } else if (!activeMachine.online && !activeMachine.local) {
      statusPhase = "offline";
      const lastSeenSec = Number(activeMachine.lastSeen?.seconds ?? 0n);
      statusDetail = lastSeenSec > 0 ? L("Offline · seen %@", formatDateTime(lastSeenSec)) : L("Offline");
    } else if ((activeMachine.her?.error ?? "").length > 0) {
      statusPhase = "failed";
      statusDetail = activeMachine.her?.error ?? "";
    } else if (!(activeMachine.her?.running === true || activeMachine.status?.her?.running === true)) {
      statusPhase = "starting";
      statusDetail = herL("Starting…");
    } else if (
      this.noModelState ||
      (!(activeMachine.her?.modelReady === true || activeMachine.status?.her?.modelReady === true) && !this.liveView)
    ) {
      statusPhase = "noModel";
      statusDetail = herL("Connect an AI model to talk with Her");
    } else {
      statusPhase = "ready";
      statusDetail = this.convErrorText;
    }

    const chatItems = view ? botChat(view) : [];
    const rows = this.projectConversationRows(chatItems, view, botId, machineName);

    // Capsule projection (HerCapsule parity)
    const cardSessionIds = chatItems
      .filter((it): it is Extract<BotItem, { kind: "session" }> => it.kind === "session")
      .map((it) => it.started.session_id);
    const tasks = conversationTasks(this.worldSessions, cardSessionIds, new Date());
    const liveHerStatus = this.liveView ? herStatus(this.liveView) : null;

    let capsuleKind: HerMainStateDto["capsuleKind"] = "quiet";
    let capsuleText = botName;
    if (statusPhase === "offline") {
      capsuleKind = "offline";
      capsuleText = statusDetail || L("Offline");
    } else if (liveHerStatus !== null) {
      capsuleKind = "status";
      capsuleText =
        liveHerStatus === "typing"
          ? herL("Typing…")
          : liveHerStatus === "compacting"
            ? herL("Compacting…")
            : herL("Retrying…");
    } else {
      switch (tasks.team.tag.kind) {
        case "waiting":
          capsuleKind = "waiting";
          capsuleText = L("%@ is waiting", codingAgentTitle(tasks.team.tag.agent));
          break;
        case "needYou":
          capsuleKind = "needYou";
          capsuleText = L("%lld need you", tasks.team.tag.count);
          break;
        case "failed":
          capsuleKind = "failed";
          capsuleText = L("%lld failed", tasks.team.tag.count);
          break;
        case "working":
          capsuleKind = "working";
          capsuleText = L("%lld in progress", tasks.team.tag.count);
          break;
        case "quiet":
          capsuleKind = "quiet";
          capsuleText = botName;
          break;
      }
    }

    const capsuleTasks: HerDelegatedTaskRowDto[] = tasks.list.map((s) => {
      const st: HerDelegatedTaskRowDto["status"] =
        s.status === SessionStatus.WAITING_INPUT
          ? "waiting"
          : isFailed(s)
            ? "failed"
            : isActive(s)
              ? "running"
              : "done";
      const updSec = Math.trunc(updatedDate(s).getTime() / 1000);
      return {
        sessionId: s.sessionId,
        title: displayTitle(s),
        agent: s.agent,
        agentTitle: codingAgentTitle(s.agent),
        status: st,
        timeText: updSec > 0 ? formatDateTime(updSec) : "",
      };
    });

    // Busy bubble projection
    const busy = this.liveView ? busyBubble(this.liveView) : null;
    let busyText = "";
    const busyAgentIds: string[] = [];
    if (busy) {
      const names: string[] = [];
      if (busy.her) names.push(botName);
      for (const a of busy.agents) {
        names.push(a.name);
        busyAgentIds.push(a.id);
      }
      busyText = names.join(" · ");
    }

    const approval = this.liveView ? this.projectPendingApproval(this.liveView) : null;
    const dot = routineDot(bot?.routines, this.seenRoutineFailures);

    return {
      machineId: this.selectedMachineId,
      machineName,
      availableMachines,
      hasHerMachine: herMachines.length > 0,
      statusPhase,
      statusDetail,
      botId,
      botName,
      muted,
      capsuleText,
      capsuleKind,
      capsuleTasks,
      busyText,
      busyAgentIds,
      rows,
      pendingApproval: approval,
      onboardingNeeded: statusPhase === "noModel" || statusPhase === "firstRun",
      hasMoreHistory: Boolean(this.liveView?.before),
      loadingHistory: this.loadingHistoryState,
      currentModel: view?.info.model ?? this.modelsResult.defaults?.model ?? "",
      currentThinking: view?.info.thinking ?? "default",
      permissionMode: view?.info.permission_mode ?? "auto",
      newDeliveriesCount: bot?.new_deliveries ?? 0,
      routinesDot: dot ?? "",
      liveBrowserFrame: this.latestLiveFrame,
    };
  }

  private toSegments(text: string): HerSkillSegmentDto[] {
    if (!text) return [];
    return segments(text, this.knownSkillNames).map((s) => ({
      text: s.text,
      skill: s.skill ?? "",
    }));
  }

  private emptyRow(init: Partial<HerConversationRowDto> & Pick<HerConversationRowDto, "key" | "kind" | "ts">): HerConversationRowDto {
    const sec = Math.trunc(init.ts / 1000);
    return {
      timeText: sec > 0 ? formatDateTime(sec) : "",
      text: "",
      segments: [],
      queued: false,
      deliveryError: "",
      files: [],
      images: [],
      replies: [],
      questionOptions: [],
      questionOpen: false,
      secureCard: null,
      delegatedSession: null,
      workSummaryCard: null,
      routineEvent: null,
      routineSource: null,
      failureMessage: "",
      failureCanRetry: false,
      ...init,
    };
  }

  private mapBotFile(f: BotFile, sessionId: string): HerAttachmentFileDto {
    const office = classifyOfficeExtension(f.name || f.path);
    return {
      path: f.path,
      name: f.name,
      sizeBytes: f.size,
      isImage: f.image,
      width: f.width ?? 0,
      height: f.height ?? 0,
      snapshotPath: f.snapshot ?? "",
      sha256: f.sha256 ?? "",
      verification: f.verification ?? "",
      isLiveOfficeDoc: office.isLiveOfficeDoc,
      isDocx: office.isDocx,
      isPptx: office.isPptx,
      isLiveWorkbook: office.isLiveWorkbook,
      officeSessionId: sessionId,
    };
  }

  private projectSecureCard(rawCard: unknown, view: SessionView, machineName: string): HerSecureCardDto | null {
    const parsed = parseRawSecureCard(rawCard);
    if (!parsed) return null;

    const liveChange = view.cards[parsed.id];
    const localAns = this.answeredCards.get(parsed.id);
    const endedSet = new Set(["done", "declined", "failed", "expired", "replaced"]);
    let rawState = liveChange?.state ?? localAns?.state ?? "open";
    const note = liveChange?.note ?? localAns?.note ?? "";
    if (!endedSet.has(rawState) && parsed.expiresAtMs !== null && parsed.expiresAtMs <= Date.now()) {
      rawState = "expired";
    }

    const answeredHere = localAns !== undefined;
    let phase: HerSecureCardDto["phase"] = "form";
    let endedOutcome = "";
    if (rawState === "open" || rawState === "retry") {
      phase = "form";
    } else if (rawState === "working") {
      if (answeredHere) phase = "busy";
      else {
        phase = "ended";
        endedOutcome = "elsewhere";
      }
    } else if (rawState === "sign_in") {
      if (answeredHere) phase = "signIn";
      else {
        phase = "ended";
        endedOutcome = "elsewhere";
      }
    } else if (rawState === "declined" && liveChange && !answeredHere) {
      phase = "ended";
      endedOutcome = "elsewhere";
    } else {
      phase = "ended";
      endedOutcome = rawState;
    }

    const askedByOwner = parsed.askedBy !== "her";

    if (parsed.connect) {
      const conn = parsed.connect;
      const displayName =
        HER_CURATED_CONNECTOR_CATALOG.find((c) => c.id === conn.name)?.name ?? capitalizeFirst(conn.name);
      const isKeyRotate = conn.reconnect && conn.signIn === "none" && conn.fields.length > 0;
      const isCommand = conn.command !== null;
      const cmdLine = isCommand ? [conn.command, ...conn.args].join(" ") : "";
      const title = isKeyRotate
        ? herL("Update key for %@", displayName)
        : conn.reconnect
          ? herL("Her needs to sign in to %@ again", displayName)
          : herL("Her wants to connect to %@", displayName);
      const description = isCommand
        ? herL(
            "Authorizes Her to run this command on %@ as your user. Secrets go straight to %@’s credential store and are never shown to the AI model.",
            machineName,
            machineName,
          )
        : conn.fields.length === 0
          ? herL("Once connected, Her can use its tools and sends them what they need. Only connect services you trust.")
          : herL(
              "Encrypted in transit to %@’s credential store and never shown to the AI model. Only connect services you trust.",
              machineName,
            );
      const endedSummary =
        endedOutcome === "done"
          ? isKeyRotate
            ? herL("%@ key updated", displayName)
            : herL("%@ connected", displayName)
          : endedOutcome === "failed"
            ? note || herL("Couldn’t connect to %@", displayName)
            : endedOutcome === "declined"
              ? herL("Declined")
              : endedOutcome === "elsewhere"
                ? herL("Answered on another device")
                : endedOutcome === "replaced"
                  ? herL("Replaced by a newer request")
                  : herL("Expired");

      return {
        cardId: parsed.id,
        kind: "connect",
        askedByOwner,
        phase,
        endedOutcome,
        endedSummary,
        note,
        headerLabel: herL("MCP Connection · %@", machineName),
        title,
        target: cmdLine || conn.host,
        url: conn.url,
        description,
        primaryButtonLabel: isKeyRotate
          ? herL("Update Key")
          : conn.reconnect
            ? herL("Sign In Again")
            : herL("Authorize"),
        secondaryButtonLabel: herL("Deny"),
        connectorName: conn.name,
        isCommand,
        isKeyRotate,
        reconnect: conn.reconnect,
        isChromeTakeover: false,
        isAppFill: false,
        isVerifyOnly: false,
        isHttps: conn.url.startsWith("https://"),
        fields: conn.fields.map((f) => ({ id: f.id, label: f.label, kind: "secret", secret: true })),
      };
    }

    if (parsed.siteLogin) {
      const site = parsed.siteLogin;
      const isChromeTakeover = site.mode === "chrome_takeover";
      const isAppFill = site.mode === "app_fill";
      const isVerifyOnly = site.fields.length > 0 && site.fields.every((f) => f.kind === "one_time_code");
      const isHttps = !isAppFill && site.origin.startsWith("https://");
      const endedSummary =
        endedOutcome === "done"
          ? isChromeTakeover
            ? herL("Signed in via Chrome on %@", site.host)
            : isVerifyOnly
              ? herL("Verification submitted on %@", site.host)
              : herL("Sign-in submitted on %@", site.host)
          : endedOutcome === "failed"
            ? note || herL("Couldn’t fill sign-in for %@", site.host)
            : endedOutcome === "declined"
              ? herL("Switched to manual sign-in")
              : endedOutcome === "elsewhere"
                ? herL("Answered on another device")
                : endedOutcome === "replaced"
                  ? herL("Replaced by a newer request")
                  : herL("Expired");

      return {
        cardId: parsed.id,
        kind: "site_login",
        askedByOwner,
        phase,
        endedOutcome,
        endedSummary,
        note,
        headerLabel: isChromeTakeover
          ? herL("Chrome Sign-In · %@", machineName)
          : `${site.browser || herL("Built-in Browser")} · ${machineName}`,
        title: isChromeTakeover ? herL("Confirm Chrome sign-in target") : site.title || site.host,
        target: isChromeTakeover ? site.origin : site.host,
        url: site.origin,
        description: isChromeTakeover
          ? herL("Opens this Chrome tab on %@ so you can sign in directly.", machineName)
          : herL("Filled directly · never saved or seen by AI"),
        primaryButtonLabel: isChromeTakeover
          ? phase === "signIn"
            ? herL("I’m Signed In")
            : herL("Confirm & Open in Chrome")
          : isVerifyOnly
            ? herL("Fill & Verify")
            : isAppFill
              ? herL("Fill & Submit")
              : herL("Fill & Sign In"),
        secondaryButtonLabel: isChromeTakeover
          ? herL("Cancel")
          : isAppFill
            ? herL("Enter Manually")
            : herL("Sign In Manually"),
        connectorName: "",
        isCommand: false,
        isKeyRotate: false,
        reconnect: false,
        isChromeTakeover,
        isAppFill,
        isVerifyOnly,
        isHttps,
        fields: site.fields,
      };
    }

    return null;
  }

  private projectConversationRows(
    items: readonly BotItem[],
    view: SessionView | null,
    botId: string,
    machineName: string,
  ): HerConversationRowDto[] {
    const lang = currentLanguage();
    const sessionId = view?.info.session_id ?? "";
    const out: HerConversationRowDto[] = [];

    for (const item of items) {
      const sourceDto: HerRoutineSourceDto | null =
        "source" in item && item.source
          ? {
              routineId: item.source.routine_id,
              runId: item.source.run_id,
              name: item.source.name,
              atMs: item.source.at,
            }
          : null;

      switch (item.kind) {
        case "user":
          out.push(
            this.emptyRow({
              key: item.key,
              kind: "user",
              ts: item.ts,
              text: item.text,
              segments: this.toSegments(item.text),
              queued: item.queued,
              files: item.files.map((p) =>
                this.mapBotFile({ path: p, name: baseName(p), size: 0, image: false }, sessionId),
              ),
              images: item.images.map((img) => ({ mimeType: img.mime_type, base64Data: img.data })),
              replies: (item.replies ?? []).map((r) => ({
                ref: r.ref,
                own: r.own,
                text: r.text,
                partial: r.partial,
                note: r.note ?? "",
                mark: r.mark === true,
              })),
            }),
          );
          break;
        case "bot":
          out.push(
            this.emptyRow({
              key: item.key,
              kind: "bot",
              ts: item.ts,
              text: item.text,
              segments: this.toSegments(item.text),
              routineSource: sourceDto,
            }),
          );
          break;
        case "attachment":
          out.push(
            this.emptyRow({
              key: item.key,
              kind: "attachment",
              ts: item.ts,
              text: item.text ?? "",
              segments: this.toSegments(item.text ?? ""),
              files: item.files.map((f) => this.mapBotFile(f, sessionId)),
              routineSource: sourceDto,
            }),
          );
          break;
        case "question":
          out.push(
            this.emptyRow({
              key: item.key,
              kind: "question",
              ts: item.ts,
              text: item.text,
              segments: this.toSegments(item.text),
              questionOptions: [...item.options],
              questionOpen: item.open,
              routineSource: sourceDto,
            }),
          );
          break;
        case "card":
          if (view) {
            out.push(
              this.emptyRow({
                key: item.key,
                kind: "card",
                ts: item.ts,
                text: item.text ?? "",
                segments: this.toSegments(item.text ?? ""),
                secureCard: this.projectSecureCard(item.card, view, machineName),
                routineSource: sourceDto,
              }),
            );
          }
          break;
        case "session": {
          const liveSess = this.worldSessions.find((s) => s.sessionId === item.started.session_id);
          const sessStatus = !liveSess
            ? "done"
            : liveSess.status === SessionStatus.WAITING_INPUT
              ? "waiting"
              : isFailed(liveSess)
                ? "failed"
                : isActive(liveSess)
                  ? "running"
                  : "done";
          out.push(
            this.emptyRow({
              key: item.key,
              kind: "session",
              ts: item.ts,
              delegatedSession: {
                sessionId: item.started.session_id,
                title: liveSess ? displayTitle(liveSess) : item.started.title,
                agent: liveSess?.agent || item.started.agent,
                agentTitle: codingAgentTitle(liveSess?.agent || item.started.agent),
                machine: item.started.machine || machineName,
                status: sessStatus,
                timeText: liveSess ? formatDateTime(Math.trunc(updatedDate(liveSess).getTime() / 1000)) : "",
              },
            }),
          );
          break;
        }
        case "work":
          out.push(
            this.emptyRow({
              key: item.key,
              kind: "work",
              ts: item.ts,
              workSummaryCard: {
                days: item.work.days,
                sessions: item.work.sessions,
                done: item.work.done,
                turns: item.work.turns,
                failedTurns: item.work.failed_turns,
                tokens: item.work.tokens,
                tokensLabel: tokensText(item.work.tokens, lang),
                buckets: [...item.work.buckets],
                topAgents: item.work.agents.slice(0, 3).map((a) => codingAgentTitle(a.id)),
                topSenders: item.work.senders.slice(0, 3).map((s) => (s.id === "owner" ? L("You") : s.id)),
              },
            }),
          );
          break;
        case "routine":
          out.push(
            this.emptyRow({
              key: item.key,
              kind: "routine",
              ts: item.ts,
              routineEvent: {
                action: item.action,
                routineId: item.routine_id,
                name: item.name,
                when: item.when,
                nextRun: item.next_run ?? "",
              },
            }),
          );
          break;
        case "failure":
          out.push(
            this.emptyRow({
              key: item.key,
              kind: "failure",
              ts: item.ts,
              failureMessage: item.error.message,
              failureCanRetry: item.last,
            }),
          );
          break;
        case "deck_edit":
          break;
      }
    }

    // Append outbox waiting & sending messages not yet reflected in conversation
    const existingKeys = new Set(out.map((r) => r.key));
    const userWords = out
      .filter((r) => r.kind === "user" && !r.key.startsWith("hw_"))
      .map((r) => ({ text: r.text.trim(), ts: r.ts, matched: false }));

    const alreadyInChat = (id: string, text: string, ts: number): boolean => {
      if (existingKeys.has(id)) return true;
      const trimmed = text.trim();
      const hit = userWords.find((u) => !u.matched && u.text === trimmed && u.ts >= ts - 60_000);
      if (hit) {
        hit.matched = true;
        return true;
      }
      return false;
    };

    const relevantWaiting = this.waitingList
      .filter((w) => (!botId || w.botId === botId) && w.conversation === this.conversationId)
      .sort((a, b) => Number(a.createdAt?.seconds ?? 0n) - Number(b.createdAt?.seconds ?? 0n));

    const waitingIds = new Set<string>();
    for (const w of relevantWaiting) {
      const tsMs = Number(w.createdAt?.seconds ?? 0n) * 1000;
      if (alreadyInChat(w.id, w.text, tsMs)) continue;
      waitingIds.add(w.id);
      const rawQuotes = w.quotes.length > 0 ? w.quotes : w.reply ? [w.reply] : [];
      out.push(
        this.emptyRow({
          key: w.id,
          kind: "waiting",
          ts: tsMs,
          text: w.text,
          segments: this.toSegments(w.text),
          deliveryError: w.error,
          files: w.localPaths.map((p) =>
            this.mapBotFile({ path: p, name: baseName(p), size: 0, image: false }, sessionId),
          ),
          replies: rawQuotes.map((q) => ({
            ref: q.ref,
            own: q.own,
            text: q.text,
            partial: q.partial,
            note: q.note,
            mark: q.mark,
          })),
        }),
      );
    }

    for (const s of [...this.sendingList].sort((a, b) => a.ts - b.ts)) {
      if (waitingIds.has(s.id) || alreadyInChat(s.id, s.text, s.ts)) continue;
      out.push(
        this.emptyRow({
          key: s.id,
          kind: "sending",
          ts: s.ts,
          text: s.text,
          segments: this.toSegments(s.text),
          deliveryError: s.error,
          files: s.files.map((name) =>
            this.mapBotFile({ path: name, name, size: 0, image: false }, sessionId),
          ),
          images: s.images,
          replies: s.replies,
        }),
      );
    }

    return out;
  }

  private projectPendingApproval(view: SessionView): HerApprovalCardDto | null {
    const found = pendingApproval(view);
    if (!found) return null;
    const { approval, agent } = found;
    const args = argsOf(approval.args);
    const target = callTarget(approval.name, approval.args);
    const preview = approvalPreview(approval.name, args, approval.summary);

    const grants = approval.proposed_grants ?? [];
    const siteGrant =
      grants.length > 0 && grants.every((g) => g.authority !== "script" && !g.origin.startsWith("app://"))
        ? grants[0]?.origin.replace(/^https:\/\//, "")
        : undefined;

    let canAlwaysAllow = false;
    let alwaysAllowNote = "";
    if (siteGrant) {
      canAlwaysAllow = true;
      alwaysAllowNote = herL("Browsing and acting on this site won’t ask again; kept in this environment.");
    } else if (grants.length > 0) {
      canAlwaysAllow = true;
      alwaysAllowNote = herL("Won’t ask again for this in this conversation.");
    } else if (approval.proposed_rule !== undefined && approval.proposed_rule !== null) {
      canAlwaysAllow = true;
      alwaysAllowNote = herL("Similar commands won’t ask again in this conversation.");
    } else if (approval.proposed_mode !== undefined && approval.proposed_mode !== null) {
      canAlwaysAllow = true;
      alwaysAllowNote = herL("Calls like this one won’t ask again in this conversation.");
    }

    const question = siteGrant
      ? herL("Allow Her to use %@?", siteGrant)
      : approval.summary || herL("Call %@?", target.name);

    let previewKind: HerApprovalCardDto["previewKind"] = "args";
    let previewText = "";
    let diffLines: HerApprovalDiffLineDto[] = [];
    let moreLines = 0;

    switch (preview.kind) {
      case "command":
        previewKind = "command";
        previewText = preview.text;
        break;
      case "diff":
        previewKind = "diff";
        diffLines = preview.lines;
        moreLines = preview.more;
        break;
      case "content":
        previewKind = "content";
        previewText = preview.lines.join("\n");
        moreLines = preview.more;
        break;
      case "args":
        previewKind = "args";
        previewText = preview.text;
        break;
    }

    return {
      callId: approval.call_id,
      agentId: agent?.id ?? "",
      agentName: agent ? agent.description || agent.name : "",
      toolName: target.name,
      question,
      reason: approval.reason ?? "",
      previewKind,
      previewText,
      diffLines,
      moreLines,
      canAlwaysAllow,
      alwaysAllowNote,
      canFullAccess: view.info.permission_mode !== "bypass-permissions",
      canOpenLiveBrowser: target.name === "browser_wait" && typeof target.args.user === "string",
      liveBrowserTab: asString(target.args.tab),
    };
  }

  // --- Action Methods ---

  async sendMessage(
    text: string,
    options?: {
      localPaths?: readonly string[];
      pictures?: readonly { name: string; data: Uint8Array }[];
      quotes?: readonly HerReplyQuoteDto[];
    },
  ): Promise<boolean> {
    const machineId = this.selectedMachineId;
    const bot = this.activeBot();
    const localPaths = [...(options?.localPaths ?? [])];
    const pictures = options?.pictures ?? [];
    const quotes = [...(options?.quotes ?? [])];
    if (!machineId || !bot) return false;
    if (!text.trim() && localPaths.length === 0 && pictures.length === 0 && quotes.length === 0) {
      return false;
    }

    const msgId = randomHexId("hw_");
    const outgoing: OutgoingMessageDraft = {
      id: msgId,
      text: text.trim(),
      files: localPaths.map(baseName),
      images: pictures.map((p) => ({ mimeType: "image/jpeg", base64Data: base64Encode(p.data) })),
      replies: quotes,
      ts: Date.now(),
      delivered: false,
      error: "",
    };
    this.sendingList = [...this.sendingList, outgoing];
    this.emit();

    const protoQuotes = quotes.map((q) =>
      create(HerReplySchema, {
        ref: q.ref,
        own: q.own,
        text: q.text,
        partial: q.partial,
        note: q.note,
        mark: q.mark,
      }),
    );

    try {
      const res = await this.client.herSend({
        id: msgId,
        machineId,
        botId: bot.id,
        conversation: this.conversationId,
        text,
        locale: currentBcp47Locale(),
        localPaths,
        pictures: pictures.map((p) => create(HerPictureSchema, { name: p.name, data: p.data })),
        quotes: protoQuotes,
        reply: protoQuotes[0],
        connectionId: this.convConnectionId,
        sessionId: this.openedSessionId,
      });

      if (!res.delivered) {
        this.sendingList = this.sendingList.filter((m) => m.id !== msgId);
        await this.refreshWaitingList();
        return false;
      }

      this.sendingList = this.sendingList.map((m) => (m.id === msgId ? { ...m, delivered: true } : m));
      this.settleSendingQueue(false);
      this.emit();
      setTimeout(() => {
        this.settleSendingQueue(true);
        this.emit();
      }, 5000);
      return true;
    } catch (err) {
      await this.refreshWaitingList();
      if (this.waitingList.some((w) => w.id === msgId)) {
        this.sendingList = this.sendingList.filter((m) => m.id !== msgId);
      } else {
        const msg = err instanceof Error ? err.message : String(err);
        this.sendingList = this.sendingList.map((m) => (m.id === msgId ? { ...m, error: msg } : m));
      }
      this.emit();
      return false;
    }
  }

  async discardWaiting(id: string): Promise<void> {
    if (!this.selectedMachineId) return;
    await this.client.call(
      "DeleteHerWaiting",
      DeleteHerWaitingRequestSchema,
      DeleteHerWaitingResponseSchema,
      { machineId: this.selectedMachineId, id },
    );
    this.sendingList = this.sendingList.filter((m) => m.id !== id);
    await this.refreshWaitingList();
  }

  async loadEarlierHistory(agentId?: string): Promise<void> {
    if (!this.convConnectionId || !this.liveView) return;
    const sessionId = this.liveView.info.session_id;

    if (agentId) {
      const targetAgent = this.liveView.agents.find((a) => a.id === agentId);
      const cursor = targetAgent ? agentHistoryCursor(targetAgent) : undefined;
      if (!cursor || this.loadingAgentHistoryIds.has(agentId)) return;
      this.loadingAgentHistoryIds.add(agentId);
      this.emit();
      try {
        const page = (await this.callHer(this.convConnectionId, "session/history", {
          session_id: sessionId,
          before: cursor,
          limit: INITIAL_HISTORY_LIMIT,
        })) as TranscriptPage;
        if (this.liveView && this.liveView.info.session_id === sessionId) {
          this.liveView = withAgentHistory(this.liveView, agentId, page);
        }
      } finally {
        this.loadingAgentHistoryIds.delete(agentId);
        this.emit();
      }
      return;
    }

    const cursor = this.liveView.before;
    if (!cursor || this.loadingHistoryState) return;
    this.loadingHistoryState = true;
    this.emit();
    try {
      const page = (await this.callHer(this.convConnectionId, "session/history", {
        session_id: sessionId,
        before: cursor,
        limit: INITIAL_HISTORY_LIMIT,
      })) as TranscriptPage;
      if (this.liveView && this.liveView.info.session_id === sessionId && this.liveView.before === cursor) {
        this.liveView = withHistory(this.liveView, page);
        for (const subId of agentsToRead(this.liveView)) {
          void this.loadEarlierHistory(subId);
        }
      }
    } finally {
      this.loadingHistoryState = false;
      this.emit();
    }
  }

  private async sendSessionOp(op: Op): Promise<boolean> {
    if (!this.convConnectionId || !this.openedSessionId) return false;
    try {
      await this.callHer(this.convConnectionId, "session/op", {
        session_id: this.openedSessionId,
        op,
      });
      return true;
    } catch (err) {
      if (err instanceof HerRpcCallError && err.kind === "approval_not_pending") {
        return true;
      }
      throw err;
    }
  }

  async answerQuickQuestion(label: string): Promise<boolean> {
    if (this.convConnectionId && this.openedSessionId && this.liveView) {
      const op: Op = this.liveView.live
        ? { type: "prompt", input: [{ type: "text", text: label }], mode: "steer" }
        : { type: "prompt", input: [{ type: "text", text: label }] };
      return this.sendSessionOp(op);
    }
    return this.sendMessage(label);
  }

  async decideApproval(scope: "once" | "always" | "fullAccess" | "deny"): Promise<boolean> {
    if (!this.liveView) return false;
    const found = pendingApproval(this.liveView);
    if (!found) return false;
    const { approval, agent } = found;

    let decision: ApprovalDecision;
    switch (scope) {
      case "deny":
        decision = { type: "deny" };
        break;
      case "once":
        decision = { type: "approve" };
        break;
      case "always": {
        const grants = approval.proposed_grants ?? [];
        const persistableSite =
          grants.length > 0 && grants.every((g) => g.authority !== "script" && !g.origin.startsWith("app://"));
        decision = persistableSite
          ? { type: "approve_for_session", grant: 0, persist: true }
          : grants.length > 0
            ? { type: "approve_for_session", grant: 0 }
            : { type: "approve_for_session" };
        break;
      }
      case "fullAccess": {
        const bot = this.activeBot();
        if (bot && this.selectedMachineId) {
          await this.client.setHerAssistantMode({
            machineId: this.selectedMachineId,
            botId: bot.id,
            permissionMode: "bypass-permissions",
          });
          if (this.liveView) {
            this.liveView = {
              ...this.liveView,
              info: { ...this.liveView.info, permission_mode: "bypass-permissions" as PermissionMode },
            };
            this.emit();
          }
        }
        decision = { type: "approve" };
        break;
      }
    }

    const op: Op = agent
      ? { type: "agent_approval", agent: agent.id, call_id: approval.call_id, decision }
      : { type: "approval", call_id: approval.call_id, decision };
    return this.sendSessionOp(op);
  }

  async answerSecureCard(
    cardId: string,
    decision: string,
    fieldValues?: Readonly<Record<string, string>>,
  ): Promise<void> {
    if (!this.convConnectionId || !this.openedSessionId || !this.liveView) {
      throw new Error(herL("Not connected to conversation"));
    }

    const items = botChat(this.liveView);
    let parsed: ParsedSecureCard | null = null;
    for (const it of items) {
      if (it.kind === "card") {
        const c = parseRawSecureCard(it.card);
        if (c && c.id === cardId) {
          parsed = c;
          break;
        }
      }
    }

    const values = fieldValues ?? {};
    let answerPayload: JsonRecord;

    if (decision === "decline") {
      answerPayload = { decision: "decline" };
    } else if (decision === "takeover_start") {
      answerPayload = { decision: "takeover_start" };
    } else if (decision === "takeover_done") {
      answerPayload = { decision: "takeover_done" };
    } else if (decision === "fill") {
      answerPayload = { decision: "fill", fields: { ...values } };
    } else {
      const conn = parsed?.connect;
      const prevState = this.liveView.cards[cardId]?.state ?? this.answeredCards.get(cardId)?.state ?? "open";
      const isRetrying = prevState === "retry";
      if (conn && conn.command && !conn.reconnect && !isRetrying && this.selectedMachineId) {
        await this.client.setHerCommandConnector({
          machineId: this.selectedMachineId,
          connector: {
            name: conn.name,
            command: conn.command,
            args: conn.args,
            env: conn.env,
          },
        });
      }
      answerPayload = {
        decision: "approve",
        ops: parsed ? fillCardOps(parsed.ops, values) : [],
      };
    }

    const raw = asRecord(
      await this.callHer(this.convConnectionId, "cards/answer", {
        session_id: this.openedSessionId,
        card_id: cardId,
        answer: answerPayload,
      }),
    );
    this.answeredCards.set(cardId, {
      state: asString(raw?.state, "open"),
      note: asString(raw?.note),
    });
    this.emit();
  }

  async setOnboardingApiKey(provider: string, apiKey: string): Promise<{ verified: boolean }> {
    const raw = asRecord(
      await this.callEnvOrAlone("auth/set", {
        provider,
        api_key: apiKey.trim(),
      }),
    );
    const verified = asBool(raw?.verified);
    await this.refreshEnvModels();
    if (this.noModelState) {
      this.noModelState = false;
      this.reconnectNow();
    }
    return { verified };
  }

  async startProviderOAuth(
    kind: string,
    consoleFetcher?: HerConsoleLoopbackFetcher,
  ): Promise<HerOAuthResultDto> {
    if (kind === "opencode") {
      const raw = asRecord(await this.callEnvOrAlone("opencode/login", {}));
      const authorizeUrl = asString(raw?.authorize_url);
      if (authorizeUrl && consoleFetcher) {
        await consoleFetcher.openExternalUrl(authorizeUrl);
      }
      const st = asString(raw?.state, "pending");
      return {
        state: st === "connected" ? "connected" : st === "failed" ? "failed" : "pending",
        account: "",
        authorizeUrl,
        userCode: asString(raw?.user_code),
        loginId: asString(raw?.login_id),
        errorMessage: asString(raw?.message),
      };
    }

    if (!consoleFetcher) {
      throw new Error("OAuth redirect flow requires a HerConsoleLoopbackFetcher");
    }

    const consoleRes = await this.client.getHerConsole(this.selectedMachineId);
    const baseUrl = consoleRes.url.endsWith("/") ? consoleRes.url : `${consoleRes.url}/`;
    const isChatGpt = kind === "chatgpt";
    const connectorName = kind.startsWith("mcp:") ? kind.slice(4) : kind;
    const callbackPath = isChatGpt ? "/auth/callback" : "/callback";

    const startCatcherRes = await consoleFetcher.request(
      `${baseUrl}signin`,
      "POST",
      JSON.stringify({ path: callbackPath }),
      { "Content-Type": "application/json" },
    );
    const catcherJson = startCatcherRes.status === 200 ? asRecord(JSON.parse(startCatcherRes.body)) : null;
    const catcherId = asString(catcherJson?.id);
    const redirectUri = asString(catcherJson?.redirect_uri);
    if (!catcherId || !redirectUri) {
      return {
        state: "failed",
        account: "",
        authorizeUrl: "",
        userCode: "",
        loginId: "",
        errorMessage: asString(catcherJson?.error, `HTTP ${startCatcherRes.status}`),
      };
    }

    const loginRes = asRecord(
      await this.callHer(
        "",
        isChatGpt ? "chatgpt/login" : "mcp/login",
        isChatGpt
          ? { redirect_uri: redirectUri }
          : { name: connectorName, redirect_uri: redirectUri },
      ),
    );
    const authorizeUrl = asString(loginRes?.authorize_url);
    const loginId = asString(loginRes?.login_id);
    if (!authorizeUrl || !loginId) {
      return {
        state: "failed",
        account: "",
        authorizeUrl: "",
        userCode: "",
        loginId: "",
        errorMessage: asString(loginRes?.message, "Failed to start OAuth login"),
      };
    }

    await consoleFetcher.openExternalUrl(authorizeUrl);

    // Poll loopback catcher for redirect code
    let caught: JsonRecord | null = null;
    for (let attempt = 0; attempt < 180; attempt++) {
      const pollRes = await consoleFetcher.request(`${baseUrl}signin/${catcherId}`, "GET");
      if (pollRes.status !== 200) {
        await delayMs(1000);
        continue;
      }
      const parsed = asRecord(JSON.parse(pollRes.body));
      if (parsed && !asBool(parsed.pending)) {
        caught = parsed;
        break;
      }
      await delayMs(1000);
    }

    if (!caught || asString(caught.error)) {
      try {
        await this.callHer(
          "",
          isChatGpt ? "chatgpt/cancel" : "mcp/login_cancel",
          isChatGpt ? { login_id: loginId } : { name: connectorName },
        );
      } catch {
        // Ignore cancellation cleanup failure
      }
      return {
        state: "failed",
        account: "",
        authorizeUrl,
        userCode: "",
        loginId,
        errorMessage: asString(caught?.error_description) || asString(caught?.error, "OAuth sign-in timed out"),
      };
    }

    if (isChatGpt) {
      const done = asRecord(
        await this.callHer("", "chatgpt/complete", {
          login_id: loginId,
          code: caught.code,
          state: caught.state,
          client_id: caught.client_id,
        }),
      );
      await this.refreshEnvModels();
      if (this.noModelState) {
        this.noModelState = false;
        this.reconnectNow();
      }
      const st = asString(done?.state);
      return {
        state: st === "connected" ? "connected" : st === "cancelled" ? "cancelled" : "failed",
        account: asString(done?.account),
        authorizeUrl,
        userCode: "",
        loginId,
        errorMessage: asString(done?.message),
      };
    }

    await this.callHer("", "mcp/login_complete", {
      login_id: loginId,
      code: caught.code,
      state: caught.state,
      iss: caught.iss,
    });
    return {
      state: "connected",
      account: "",
      authorizeUrl,
      userCode: "",
      loginId,
      errorMessage: "",
    };
  }

  async clearConversation(): Promise<void> {
    const bot = this.activeBot();
    if (!bot) return;
    await this.callEnvOrAlone("bots/clear", { bot_id: bot.id });
    this.liveView = null;
    this.keptView = null;
    this.resumeEpoch = "";
    this.openedSessionId = "";
    this.closeConvStream();
    this.ensureStreams();
    this.emit();
  }

  async setMuted(muted: boolean): Promise<void> {
    const bot = this.activeBot();
    if (!bot) return;
    const res = asRecord(await this.callEnvOrAlone("bots/update", { bot_id: bot.id, muted }));
    const updatedBot = asRecord(res?.bot) as BotSummary | null;
    if (updatedBot) {
      this.botsList = mergeBots(this.botsList, [updatedBot], []);
    } else {
      this.botsList = this.botsList.map((b) => (b.id === bot.id ? { ...b, muted } : b));
    }
    if (this.keptBot?.id === bot.id) {
      this.keptBot = { ...this.keptBot, muted };
    }
    this.emit();
  }

  // --- Progress Sub-page ---

  private mapStepsToRows(steps: readonly Step[]): HerStepRowDto[] {
    const rows: HerStepRowDto[] = [];
    for (const s of steps) {
      switch (s.kind) {
        case "text":
          rows.push({
            key: s.key,
            kind: "text",
            title: "",
            detail: s.text,
            inputText: "",
            outputText: "",
            state: s.live ? "running" : "done",
            live: s.live,
          });
          break;
        case "work": {
          const summary = workSummary(s.items)
            .map((w) => `${w.kind} (${w.count})`)
            .join(", ");
          rows.push({
            key: `sum:${s.key}`,
            kind: "workSummary",
            title: summary,
            detail: "",
            inputText: "",
            outputText: "",
            state: s.live ? "running" : "done",
            live: s.live,
          });
          for (const it of s.items) {
            if (it.kind === "thinking") {
              rows.push({
                key: it.key,
                kind: "thinking",
                title: herL("Thinking"),
                detail: it.text,
                inputText: "",
                outputText: "",
                state: it.live ? "running" : "done",
                live: it.live,
              });
            } else {
              rows.push({
                key: it.key,
                kind: "tool",
                title: it.tool.title,
                detail: toolObject(it.tool),
                inputText: toolInput(it.tool),
                outputText: toolOutput(it.tool),
                state: it.tool.state,
                live: ["streaming", "pending", "awaiting_approval", "running"].includes(it.tool.state),
              });
            }
          }
          break;
        }
        case "end":
          rows.push({
            key: s.key,
            kind: "end",
            title: s.end.outcome,
            detail: s.end.error?.message ?? "",
            inputText: "",
            outputText: "",
            state: s.end.outcome,
            live: false,
          });
          break;
        case "user":
        case "agents":
        case "report":
        case "agent_message":
        case "note":
          break;
      }
    }
    return rows;
  }

  private formatAgentStateLabel(st: "starting" | "running" | "waiting" | "done" | "failed" | "stopped"): string {
    switch (st) {
      case "starting":
        return herL("Starting");
      case "running":
        return herL("In progress");
      case "waiting":
        return herL("Needs your approval");
      case "done":
        return herL("Done");
      case "failed":
        return herL("Failed");
      case "stopped":
        return herL("Stopped");
    }
  }

  getProgressPosts(): HerProgressPostDto[] {
    const view = this.activeSessionView();
    if (!view) return [];
    const nowMs = Date.now();
    const lang = currentLanguage();
    const groups = progressGroups(view);
    const posts: Array<HerProgressPostDto & { sortTime: number }> = [];

    for (const g of groups) {
      const titles = agentTitles(g.tasks);
      let originKind: HerProgressPostDto["originKind"] = "earlier";
      let originLabel = herL("Asked earlier");
      let parentTs = 0;
      if (g.parent.kind === "user") {
        originKind = "user";
        originLabel = g.parent.text;
        parentTs = g.parent.ts;
      } else if (g.parent.kind === "routine") {
        originKind = "routine";
        originLabel = g.parent.name;
        parentTs = g.parent.ts;
      }

      for (const task of g.tasks) {
        const launch = task.launch;
        const st = agentState(launch);
        const post = agentPost(launch);
        const agent = launch.agent;
        const tok = agent ? agentTokens(agent) : 0;
        const elapsed = agent ? agentElapsed(agent, nowMs) : 0;
        const bucket: HerProgressPostDto["bucket"] =
          st === "waiting" || st === "failed"
            ? "needsYou"
            : st === "running" || st === "starting"
              ? "now"
              : "earlier";

        posts.push({
          id: task.key,
          agentId: agent?.id ?? "",
          groupKey: g.key,
          bucket,
          state: st,
          stateLabel: this.formatAgentStateLabel(st),
          title: titles.get(launch.call_id) ?? (launch.description || launch.name),
          summaryLine: post.words ?? "",
          currentToolVerb: post.now ? post.now.category : "",
          currentToolTarget: post.now ? toolObject(post.now) : "",
          callsCount: post.calls,
          editedFiles: [...post.files],
          tokensCount: tok,
          tokensLabel: tok > 0 ? tokensText(tok, lang) : "",
          elapsedMs: elapsed,
          originKind,
          originLabel,
          originSaid: g.said ?? "",
          canOpen: agent !== undefined,
          sortTime: agent?.since ?? parentTs,
        });
      }
    }

    const bucketRank = (b: HerProgressPostDto["bucket"]): number =>
      b === "needsYou" ? 0 : b === "now" ? 1 : 2;

    return posts
      .sort((a, b) => bucketRank(a.bucket) - bucketRank(b.bucket) || b.sortTime - a.sortTime)
      .map(({ sortTime: _st, ...dto }) => dto);
  }

  getProgressAgentDetail(agentId: string): HerProgressAgentDetailDto | null {
    const view = this.activeSessionView();
    if (!view) return null;
    const groups = progressGroups(view);
    const found = findAgentTask(groups, agentId);
    if (!found || !found.task.launch.agent) return null;

    const { group, task } = found;
    const launch = task.launch;
    const agent = launch.agent!;
    const titles = agentTitles(group.tasks);
    const st = agentState(launch);
    const tok = agentTokens(agent);
    const lang = currentLanguage();

    if (agent.view.entries.length === 0 && agentHistoryCursor(agent)) {
      void this.loadEarlierHistory(agent.id);
    }

    const originLabel =
      group.parent.kind === "user"
        ? group.parent.text
        : group.parent.kind === "routine"
          ? group.parent.name
          : herL("Asked earlier");

    return {
      agentId: agent.id,
      callId: launch.call_id,
      title: titles.get(launch.call_id) ?? (launch.description || launch.name),
      state: st,
      stateLabel: this.formatAgentStateLabel(st),
      brief: launch.task,
      callsCount: agentCalls(agent),
      tokensCount: tok,
      tokensLabel: tok > 0 ? tokensText(tok, lang) : "",
      elapsedMs: agentElapsed(agent, Date.now()),
      originLabel,
      hasEarlierSteps: agentHistoryCursor(agent) !== undefined,
      loadingEarlierSteps: this.loadingAgentHistoryIds.has(agent.id),
      canStop: agent.status === "running" && Boolean(this.convConnectionId),
      errorMessage: agent.error?.message ?? "",
      steps: this.mapStepsToRows(conversation(agent.view)),
    };
  }

  async stopSubAgent(agentId: string): Promise<boolean> {
    return this.sendSessionOp({ type: "agent_interrupt", agent: agentId });
  }

  // --- Routines Sub-page ---

  private mapRoutineSummary(r: RoutineSummary): HerRoutineItemDto {
    const line = routineLine(r, this.seenRoutineFailures);
    let subtitle = "";
    switch (line.kind) {
      case "running":
        subtitle = line.since
          ? herL("Running · %@", formatDateTime(Math.trunc(line.since.getTime() / 1000)))
          : herL("Running…");
        break;
      case "failed":
        subtitle = herL("Last run failed · %@", formatDateTime(Math.trunc(line.at.getTime() / 1000)));
        break;
      case "next":
        subtitle = herL("Next %@ · %@", formatDateTime(Math.trunc(line.at.getTime() / 1000)), line.when);
        break;
      case "when":
        subtitle = line.when;
        break;
    }
    return {
      id: r.id,
      name: r.name,
      state: r.state,
      enabled: r.state === "active",
      running: r.running === true,
      when: r.when,
      nextRun: r.next_run ?? "",
      subtitleKind: line.kind,
      subtitle,
      hasUnseenFailure: line.kind === "failed",
    };
  }

  getRoutines(): HerRoutineGroupDto {
    const bot = this.activeBot();
    const list = bot?.routines ?? [];
    const grouped = routineGroups(list);
    const dot = routineDot(list, this.seenRoutineFailures);
    return {
      active: grouped.active.map((r) => this.mapRoutineSummary(r)),
      paused: grouped.paused.map((r) => this.mapRoutineSummary(r)),
      finished: grouped.finished.map((r) => this.mapRoutineSummary(r)),
      dot: dot ?? "",
      routinesError: bot?.routines_error ?? "",
    };
  }

  async setRoutineEnabled(routineId: string, enabled: boolean): Promise<void> {
    const bot = this.activeBot();
    if (!bot) return;
    await this.callEnvOrAlone("bots/routine_set_enabled", {
      bot_id: bot.id,
      routine_id: routineId,
      enabled,
    });
  }

  private formatRunOutcome(run: RoutineRunInfo, botTyping: boolean): { label: string; warn: boolean } {
    switch (run.outcome) {
      case "reported":
        if (run.delivered) return { label: herL("Sent to you"), warn: false };
        if (botTyping) return { label: herL("Passing it on"), warn: false };
        return { label: herL("Not delivered"), warn: true };
      case "quiet":
        return { label: herL("Nothing to report"), warn: false };
      case "failed":
        return { label: herL("Failed"), warn: true };
      case "skipped":
        return { label: herL("Skipped"), warn: false };
      case "interrupted":
        return { label: herL("Stopped"), warn: false };
      case null:
      case undefined:
        return { label: herL("Running…"), warn: false };
    }
  }

  async loadRoutineDetail(routineId: string, beforeRunId?: string): Promise<HerRoutineDetailDto> {
    const bot = this.activeBot();
    if (!bot) throw new Error(herL("Her isn’t on"));
    const pageLimit = 20;
    const [detailRaw, runsRaw] = await Promise.all([
      this.callEnvOrAlone("bots/routine", { bot_id: bot.id, routine_id: routineId }),
      this.callEnvOrAlone("bots/routine_runs", {
        bot_id: bot.id,
        routine_id: routineId,
        limit: pageLimit,
        ...(beforeRunId ? { before: beforeRunId } : {}),
      }),
    ]);

    const routineObj = asRecord(asRecord(detailRaw)?.routine);
    const rawRuns = asArray(asRecord(runsRaw)?.runs) as RoutineRunInfo[];
    const folded = runRows(rawRuns, this.unfoldedQuietRuns);
    const now = new Date();
    const typing = bot.typing === true;

    const mappedRuns: HerRoutineRunRowDto[] = folded.map((row, idx) => {
      if (row.kind === "quiet") {
        const firstAt = row.runs.at(-1) ? formatDateTime(Math.trunc(runTime(row.runs.at(-1)!).getTime() / 1000)) : "";
        const lastAt = row.runs[0] ? formatDateTime(Math.trunc(runTime(row.runs[0]).getTime() / 1000)) : "";
        return {
          key: row.key,
          isQuietFold: true,
          quietCount: row.runs.length,
          runId: row.key,
          atText: `${firstAt} – ${lastAt}`,
          outcome: "quiet",
          statusLabel: herL("Nothing to report"),
          isWarning: false,
          subtitle: herL("%lld runs, open to see each", row.runs.length),
          canOpen: true,
        };
      }
      const r = row.run;
      const { label, warn } = this.formatRunOutcome(r, idx === 0 && typing);
      const tookMs = runTook(r, now);
      const lateMs = runLate(r);
      const snippet =
        r.outcome === "failed"
          ? (r.report ?? "").split("\n")[0] ?? ""
          : r.outcome === "skipped"
            ? herL("The run before it was still going")
            : (r.note ?? "").split("\n")[0] ?? "";
      const parts: string[] = [];
      if (tookMs !== null) parts.push(`${Math.max(1, Math.round(tookMs / 1000))}s`);
      if (lateMs !== null) parts.push(herL("%@ late", `${Math.max(1, Math.round(lateMs / 1000))}s`));
      if (snippet) parts.push(snippet);

      return {
        key: r.id,
        isQuietFold: false,
        quietCount: 1,
        runId: r.id,
        atText: formatDateTime(Math.trunc(runTime(r).getTime() / 1000)),
        outcome: r.outcome ?? "",
        statusLabel: label,
        isWarning: warn,
        subtitle: parts.join(" · "),
        canOpen: r.outcome !== "skipped",
      };
    });

    const summary = bot.routines?.find((r) => r.id === routineId);
    const upcoming = asArray(routineObj?.upcoming)
      .filter((x): x is string => typeof x === "string")
      .map((iso) => formatDateTime(Math.trunc(Date.parse(iso) / 1000)))
      .filter((s) => s.length > 0)
      .join(", ");

    return {
      id: routineId,
      name: asString(routineObj?.name, summary?.name ?? ""),
      state: asString(routineObj?.state, summary?.state ?? "active"),
      enabled: asString(routineObj?.state, summary?.state ?? "active") === "active",
      running: summary?.running === true,
      when: asString(routineObj?.when, summary?.when ?? ""),
      prompt: asString(routineObj?.prompt),
      upcomingRunsText: upcoming,
      runs: mappedRuns,
      hasMoreRuns: rawRuns.length === pageLimit,
      lastRunId: rawRuns.at(-1)?.id ?? "",
    };
  }

  unfoldQuietRoutineRuns(foldKey: string): void {
    this.unfoldedQuietRuns.add(foldKey);
  }

  async runRoutineNow(routineId: string): Promise<void> {
    const bot = this.activeBot();
    if (!bot) return;
    await this.callEnvOrAlone("bots/routine_run_now", { bot_id: bot.id, routine_id: routineId });
  }

  async stopRoutine(routineId: string): Promise<void> {
    const bot = this.activeBot();
    if (!bot) return;
    await this.callEnvOrAlone("bots/routine_stop", { bot_id: bot.id, routine_id: routineId });
  }

  async deleteRoutine(routineId: string): Promise<void> {
    const bot = this.activeBot();
    if (!bot) return;
    await this.callEnvOrAlone("bots/routine_delete", { bot_id: bot.id, routine_id: routineId });
  }

  async loadRoutineRunDetail(routineId: string, runId: string): Promise<HerRoutineRunDetailDto> {
    const bot = this.activeBot();
    if (!bot) throw new Error(herL("Her isn’t on"));
    const raw = asRecord(
      await this.callEnvOrAlone("bots/routine_run", {
        bot_id: bot.id,
        routine_id: routineId,
        run_id: runId,
      }),
    );
    const run = (asRecord(raw?.run) ?? { id: runId, scheduled: new Date().toISOString() }) as RoutineRunInfo;
    const transcript = asArray(raw?.transcript) as TranscriptItem[];

    if (run.outcome === "failed" && run.started) {
      this.seenRoutineFailures = { ...this.seenRoutineFailures, [routineId]: run.started };
      this.emit();
    }

    const baseInfo: SessionInfo = this.activeSessionView()?.info ?? {
      session_id: runId,
      session_file: "",
      cwd: "",
      model: "",
      thinking: "default",
      permission_mode: "auto",
      context_window: 0,
      title: null,
      archived: false,
    };
    const runView = viewOfRun(baseInfo, runId, transcript);
    const { label, warn } = this.formatRunOutcome(run, bot.typing === true);
    const hint = run.outcome === "failed" ? routineErrorHint(run.report) : null;
    const hintText =
      hint === "timeout"
        ? herL("The service didn’t respond in time, often due to a brief network issue or the computer going to sleep.")
        : hint === "auth"
          ? herL("Authentication failed. Check the model or service sign-in in Settings.")
          : hint === "rate_limit"
            ? herL("The service rate-limited this request. Running it again in a moment usually works.")
            : hint === "network"
              ? herL("Couldn’t reach the service. Check that the computer is online.")
              : "";

    const tok = asNumber((run as JsonRecord).tokens);
    return {
      routineId,
      routineName: asString(raw?.routine_name),
      routineDeleted: asBool(raw?.routine_deleted),
      runId: run.id,
      outcome: run.outcome ?? "",
      statusLabel: label,
      isWarning: warn,
      startedText: run.started ? formatDateTime(Math.trunc(Date.parse(run.started) / 1000)) : "—",
      scheduledText: run.scheduled ? formatDateTime(Math.trunc(Date.parse(run.scheduled) / 1000)) : "—",
      durationMs: runTook(run, new Date()) ?? 0,
      lateMs: runLate(run) ?? 0,
      tokensCount: tok,
      tokensLabel: tok > 0 ? tokensText(tok, currentLanguage()) : "",
      note: run.note ?? "",
      report: run.report ?? "",
      errorHintKind: hint ?? "",
      errorHintText: hintText,
      deliveredInChat: Boolean(run.delivered),
      steps: this.mapStepsToRows(conversation(runView)),
    };
  }

  // --- Files / Deliverables Sub-page ---

  private parseSourceKeyFilter(sourceKey?: string): DeliverySourceFilter | undefined {
    if (!sourceKey) return undefined;
    if (sourceKey === "conversation") return { kind: "conversation" };
    if (sourceKey.startsWith("routine:")) return { kind: "routine", id: sourceKey.slice(8) };
    if (sourceKey.startsWith("session:")) return { kind: "session", name: sourceKey.slice(8) };
    return undefined;
  }

  private encodeSourceKey(filter: DeliverySourceFilter): string {
    switch (filter.kind) {
      case "conversation":
        return "conversation";
      case "routine":
        return `routine:${filter.id}`;
      case "session":
        return `session:${filter.name}`;
    }
  }

  async loadDeliverables(
    query: string,
    filterKind: "all" | "documents" | "media",
    sourceKey?: string,
    beforeSeq?: number,
    previousPages?: readonly DeliveriesListResult[],
  ): Promise<HerDeliverablesViewDto> {
    const bot = this.activeBot();
    const machine = this.activeMachine();
    const mediaParam = filterKind === "all" ? undefined : filterKind === "media";
    const sourceFilter = this.parseSourceKeyFilter(sourceKey);
    const trimmedQuery = query.trim();

    let page: DeliveriesListResult | null = null;
    let sourcesList: DeliverySourceCount[] = [];
    let silentRoutinesCount = 0;
    let isOfflineCached = false;

    if (bot && machine && (machine.online || machine.local)) {
      const listParams: JsonRecord = { bot_id: bot.id };
      if (trimmedQuery) listParams.query = trimmedQuery;
      if (mediaParam !== undefined) listParams.media = mediaParam;
      if (sourceFilter) listParams.source = sourceFilter;
      if (beforeSeq !== undefined) listParams.before = beforeSeq;

      const [rawList, rawSources] = await Promise.all([
        this.callHer("", "deliveries/list", listParams),
        this.callHer("", "deliveries/sources", { bot_id: bot.id }).catch(() => {
          // Older servers may lack deliveries/sources
          return null;
        }),
      ]);

      const fetched = onlyDeliveries(rawList as DeliveriesListResult, mediaParam);
      page = previousPages && previousPages.length > 0 ? joinDeliveries([...previousPages, fetched]) : fetched;

      const srcRec = asRecord(rawSources);
      if (srcRec) {
        sourcesList = asArray(srcRec.sources) as DeliverySourceCount[];
        silentRoutinesCount = asNumber(srcRec.silent);
      }
    } else if (this.keptDeliveries) {
      isOfflineCached = true;
      const lowerQ = trimmedQuery.toLowerCase();
      const filtered = onlyDeliveries(this.keptDeliveries, mediaParam).files.filter((f) => {
        if (!lowerQ) return true;
        if (f.name.toLowerCase().includes(lowerQ)) return true;
        return f.versions.some((v) => (v.text ?? "").toLowerCase().includes(lowerQ));
      });
      page = { files: filtered, seen: this.keptDeliveries.seen };
    }

    const effective = page ?? { files: [], seen: 0 };
    const nowMs = Date.now();
    const tzOffsetEastMinutes = -new Date(nowMs).getTimezoneOffset();
    const dayGroups = groupDeliveries(effective.files, nowMs, tzOffsetEastMinutes);

    const dayTitleOf = (key: "today" | "yesterday" | "week" | "earlier"): string => {
      switch (key) {
        case "today":
          return L("Today");
        case "yesterday":
          return L("Yesterday");
        case "week":
          return L("Past 7 Days");
        case "earlier":
          return L("Earlier");
      }
    };

    const mapDelivered = (f: DeliveredFile): HerDeliverableItemDto => {
      const office = classifyOfficeExtension(f.name || f.path);
      const latest = f.versions[0];
      const latestSec = latest ? Math.trunc(Date.parse(latest.sent_at) / 1000) : 0;
      return {
        path: f.path,
        name: f.name,
        kind: f.kind,
        isMedia: f.kind === "image" || f.kind === "video" || f.kind === "audio",
        isNew: isNewDelivery(f, effective.seen),
        isLiveOfficeDoc: office.isLiveOfficeDoc,
        isDocx: office.isDocx,
        isPptx: office.isPptx,
        isLiveWorkbook: office.isLiveWorkbook,
        latestSentAtText: latestSec > 0 ? formatDateTime(latestSec) : "",
        latestText: latest?.text ?? "",
        latestSizeBytes: latest?.size ?? 0,
        versionsCount: f.versions.length,
        versions: f.versions.map((v) => {
          const q = deliveryQuote(f, v);
          const vSec = Math.trunc(Date.parse(v.sent_at) / 1000);
          return {
            seq: v.seq,
            callId: v.call_id,
            sessionId: v.session_id,
            sentAt: v.sent_at,
            sentAtText: vSec > 0 ? formatDateTime(vSec) : "",
            sizeBytes: v.size,
            text: v.text ?? "",
            snapshotPath: v.snapshot ?? "",
            sha256: v.sha256 ?? "",
            sourceKind: v.source?.kind ?? "conversation",
            sourceName: v.source?.name ?? "",
            replyQuote: {
              ref: q.ref,
              own: q.own,
              text: q.text,
              partial: q.partial,
              note: q.note ?? "",
              mark: q.mark === true,
            },
          };
        }),
      };
    };

    const groupedSources = sourceGroups(sourcesList, "");
    const mapSourceOpt = (s: DeliverySourceCount): HerDeliverySourceOptionDto => ({
      sourceKey: this.encodeSourceKey(s.filter),
      kind: s.filter.kind,
      name: s.filter.kind === "conversation" ? herL("Asked in the Conversation") : (s.name ?? ""),
      count: mediaParam === undefined ? s.files : mediaParam ? s.media : s.files - s.media,
      deleted: s.gone === true,
    });

    let latestSeq = 0;
    for (const f of effective.files) {
      const seq = f.versions[0]?.seq ?? 0;
      if (seq > latestSeq) latestSeq = seq;
    }

    return {
      groups: dayGroups.map((g) => ({
        dayKey: g.key,
        dayTitle: dayTitleOf(g.key),
        files: g.files.map(mapDelivered),
      })),
      seenSeq: effective.seen,
      latestSeq,
      nextCursor: effective.next ?? null,
      isOfflineCached,
      conversationSource: groupedSources.conversation ? mapSourceOpt(groupedSources.conversation) : null,
      routineSources: groupedSources.routines.map(mapSourceOpt),
      sessionSources: groupedSources.sessions.map(mapSourceOpt),
      silentRoutinesCount,
    };
  }

  async markDeliverablesSeen(seq: number): Promise<void> {
    const bot = this.activeBot();
    if (!bot || seq <= 0) return;
    await this.callHer("", "deliveries/seen", { bot_id: bot.id, seq });
  }

  // --- Settings / Abilities ---

  // 1. Models & Providers
  async loadModelsAndProviders(query: string = ""): Promise<HerModelsSettingsDto> {
    const [modelsRaw, chatGptRaw, openCodeRaw] = await Promise.all([
      this.callEnvOrAlone("models/list", {}),
      this.callEnvOrAlone("chatgpt/status", {}).catch(() => ({})),
      this.callEnvOrAlone("opencode/status", {}).catch(() => ({})),
    ]);

    const modelsDoc = (asRecord(modelsRaw) ?? { models: [], providers: [] }) as ModelsListResult;
    this.modelsResult = modelsDoc;
    const lang = currentLanguage();
    const langBase = lang.split("-")[0] ?? lang;

    const providerNameOf = (p: JsonRecord): string => {
      const names = asRecord(p.names);
      return asString(names?.[lang]) || asString(names?.[langBase]) || asString(p.name, asString(p.id));
    };

    const providerRows: HerProviderRowDto[] = [];
    for (const p of asArray((modelsDoc as JsonRecord).providers)) {
      const pr = asRecord(p);
      const id = asString(pr?.id);
      if (!pr || !id) continue;
      const listing = asRecord(pr.listing);
      const plan = asRecord(pr.plan);
      const custom = asRecord(pr.custom);
      let customHost = "";
      const baseUrl = asString(custom?.base_url);
      if (baseUrl) {
        try {
          customHost = new URL(baseUrl).host || baseUrl;
        } catch {
          customHost = baseUrl;
        }
      }
      const credential = asString(pr.credential, "missing");
      providerRows.push({
        id,
        name: providerNameOf(pr),
        auth: asString(pr.auth),
        credential,
        credentialSource: asString(pr.credential_source),
        isPlan: plan !== null,
        keyUrl: asString(plan?.key_url),
        modelsCount: asNumber(listing?.models),
        shownCount: asNumber(listing?.shown),
        refreshing: asBool(listing?.refreshing),
        listingError: asString(asRecord(listing?.error)?.message),
        dynamicModels: asBool(plan?.dynamic_models),
        customHost,
        removable: credential === "stored" || customHost.length > 0,
      });
    }

    const planRank = (id: string): number => {
      const idx = (HER_PLAN_ORDER as readonly string[]).indexOf(id);
      return idx < 0 ? HER_PLAN_ORDER.length : idx;
    };
    const plans = providerRows
      .filter((p) => p.isPlan)
      .sort((a, b) => planRank(a.id) - planRank(b.id) || a.name.localeCompare(b.name));

    const providerHeaders = providerRows.map((p) => ({ id: p.id, name: p.name }));
    const rawModels = asArray((modelsDoc as JsonRecord).models).flatMap((m) => {
      const mr = asRecord(m);
      const id = asString(mr?.id);
      if (!mr || !id) return [];
      const provId = asString(mr.provider);
      const provName = providerRows.find((x) => x.id === provId)?.name ?? provId;
      return [
        {
          id,
          name: asString(mr.name, id),
          provider: provId,
          providerId: provId,
          providerName: provName,
          available: asBool(mr.available),
          shown: asBool(mr.shown),
          thinkingLevels: asArray(mr.thinking_levels).filter((x): x is string => typeof x === "string"),
          defaultThinking: asString(mr.default_thinking, "default"),
        },
      ];
    });

    const grouped = modelGroups(
      rawModels.filter((m) => m.available && m.shown),
      providerHeaders,
      query,
    );

    const cg = asRecord(chatGptRaw);
    const cgConn = asString(asRecord(cg?.connection)?.state);
    const oc = asRecord(openCodeRaw);
    const ocConn = asString(asRecord(oc?.connection)?.state);

    const view = this.activeSessionView();
    return {
      currentModel: view?.info.model ?? asString(asRecord((modelsDoc as JsonRecord).defaults)?.model),
      currentThinking: view?.info.thinking ?? "default",
      defaultModel: asString(asRecord((modelsDoc as JsonRecord).defaults)?.model),
      menuGroups: grouped.map((g) => ({
        providerId: g.provider,
        providerName: g.name,
        models: g.models.map(({ provider: _p, ...item }) => item),
      })),
      chatGpt: {
        kind: "chatgpt",
        state: asString(cg?.state, "idle"),
        ready: cgConn === "ready",
        expired: cgConn === "needs_login",
        pending: asString(cg?.state) === "pending",
        account: asString(cg?.account),
        authorizeUrl: "",
        userCode: "",
        loginId: "",
        message: asString(cg?.message),
      },
      openCode: {
        kind: "opencode",
        state: asString(oc?.state, "idle"),
        ready: ocConn === "ready",
        expired: ocConn === "needs_login",
        pending: asString(oc?.state) === "pending",
        account: "",
        authorizeUrl: asString(oc?.authorize_url),
        userCode: asString(oc?.user_code),
        loginId: asString(oc?.login_id),
        message: asString(oc?.message),
      },
      addedPlans: plans.filter((p) => p.credential !== "missing"),
      availablePlans: plans.filter((p) => p.credential === "missing"),
      configuredProviders: providerRows.filter(
        (p) => p.customHost.length > 0 || (!p.isPlan && p.auth === "api_key" && p.credential !== "missing"),
      ),
      availableKeyProviders: providerRows.filter(
        (p) =>
          !p.isPlan &&
          p.customHost.length === 0 &&
          p.auth === "api_key" &&
          p.credential === "missing" &&
          p.id !== "deepseek-anthropic",
      ),
    };
  }

  async setModelAndThinking(modelId: string, thinking: string): Promise<void> {
    if (this.convConnectionId && this.openedSessionId) {
      await this.sendSessionOp({
        type: "set_model",
        model: modelId,
        thinking: (thinking || "default") as ThinkingLevel,
      });
    }
    await this.callEnvOrAlone("config/write", {
      layer: "user",
      edits: [
        { key_path: "defaults.model", value: modelId },
        { key_path: "defaults.thinking", value: thinking || "default" },
      ],
    });
  }

  async setModelShown(modelId: string, shown: boolean): Promise<void> {
    await this.callEnvOrAlone("models/show", { model: modelId, shown });
  }

  async refreshProviderModels(providerId: string): Promise<void> {
    await this.callEnvOrAlone("models/refresh", { provider: providerId });
  }

  async removeProviderAuth(providerId: string, customHost: boolean): Promise<void> {
    if (providerId === "chatgpt" || providerId === "chatgpt-api") {
      await this.callEnvOrAlone("connections/remove", { connection_id: "chatgpt-api" });
    } else if (providerId === "opencode" || providerId === "opencode-go") {
      await this.callEnvOrAlone("opencode/logout", {});
    } else if (customHost) {
      await this.callEnvOrAlone("providers/remove", { id: providerId });
    } else {
      await this.callEnvOrAlone("auth/delete", { provider: providerId });
    }
    await this.refreshEnvModels();
  }

  // 2. Memory
  async loadMemory(): Promise<HerMemoryDto> {
    const bot = this.activeBot();
    if (!bot) return { text: "", isEmpty: true, pages: [] };
    const raw = asRecord(await this.callEnvOrAlone("bots/memory", { bot_id: bot.id }));
    const text = asString(raw?.text);
    const pages: HerMemoryPageDto[] = asArray(raw?.pages).flatMap((p) => {
      const pr = asRecord(p);
      const name = asString(pr?.name);
      const path = asString(pr?.path);
      if (!name || !path) return [];
      return [{ name, path, modifiedAt: asString(pr?.modified_at) }];
    });
    return {
      text,
      isEmpty: text.trim().length === 0 && pages.length === 0,
      pages,
    };
  }

  async clearMemory(): Promise<void> {
    const bot = this.activeBot();
    if (!bot) return;
    await this.callEnvOrAlone("bots/memory_clear", { bot_id: bot.id });
  }

  // 3. Skills
  private mapSkillEntry(raw: JsonRecord): HerSkillItemDto | null {
    const name = asString(raw.name);
    const path = asString(raw.path);
    const scope = asString(raw.scope);
    if (!name || !path || !scope) return null;
    const state = asString(raw.state, "active");
    let dir = path;
    for (const suffix of ["/SKILL.md", "\\SKILL.md", "/skill.md"]) {
      if (dir.toLowerCase().endsWith(suffix.toLowerCase())) {
        dir = dir.slice(0, -suffix.length);
        break;
      }
    }
    const group: HerSkillItemDto["group"] =
      scope === "system" ? "system" : scope === "extra" ? "extra" : "user";
    const sourceKind =
      scope === "system"
        ? "system"
        : scope === "extra"
          ? "extra"
          : asString(asRecord(raw.source)?.kind, "local");

    return {
      name,
      description: asString(raw.description),
      path,
      dir,
      command: `/skill:${name}`,
      group,
      source: sourceKind,
      enabled: state !== "disabled",
      removable: asBool(raw.removable),
      modelInvocable: asBool(raw.model_invocable, true),
      argumentHint: asString(raw.argument_hint),
      problem: state === "invalid" ? asString(raw.detail) : "",
    };
  }

  async loadSkills(): Promise<HerSkillsViewDto> {
    const raw = asRecord(await this.callEnvOrAlone("skills/list", {}));
    const enabled = asBool(raw?.enabled, true);
    const allEntries = asArray(raw?.skills)
      .map(asRecord)
      .filter((r): r is JsonRecord => r !== null && asString(r.scope) !== "project");

    const validSkills = allEntries
      .filter((r) => {
        const st = asString(r.state, "active");
        return st !== "invalid" && st !== "shadowed";
      })
      .map((r) => this.mapSkillEntry(r))
      .filter((s): s is HerSkillItemDto => s !== null);

    const brokenSkills = allEntries
      .filter((r) => asString(r.state) === "invalid")
      .map((r) => this.mapSkillEntry(r))
      .filter((s): s is HerSkillItemDto => s !== null);

    this.knownSkillNames = new Set(validSkills.map((s) => s.name));

    return {
      enabled,
      activeCount: validSkills.filter((s) => s.enabled).length,
      userSkills: validSkills.filter((s) => s.group === "user"),
      extraSkills: validSkills.filter((s) => s.group === "extra"),
      systemSkills: validSkills.filter((s) => s.group === "system"),
      brokenSkills,
    };
  }

  async setSkillEnabled(dir: string, enabled: boolean): Promise<void> {
    await this.callEnvOrAlone("skills/set_enabled", { path: dir, enabled });
  }

  async loadSkillDetail(dir: string, file: string = "SKILL.md"): Promise<HerSkillDetailDto> {
    const [filesRaw, readRaw] = await Promise.all([
      this.callEnvOrAlone("skills/files", { path: dir }),
      this.callEnvOrAlone("skills/read", { path: dir, file }).catch(() => ({ binary: false, text: "" })),
    ]);

    const files: HerSkillFileEntryDto[] = asArray(asRecord(filesRaw)?.files).flatMap((f) => {
      const fr = asRecord(f);
      const p = asString(fr?.path);
      if (!p) return [];
      return [{ path: p, isDir: asBool(fr?.dir), sizeBytes: asNumber(fr?.size) }];
    });
    const rr = asRecord(readRaw);
    const isBinary = asBool(rr?.binary);
    return {
      dir,
      selectedFile: file,
      isBinary,
      contentText: isBinary ? "" : asString(rr?.text),
      files,
    };
  }

  async removeSkill(dir: string): Promise<void> {
    await this.callEnvOrAlone("skills/remove", { path: dir });
  }

  async installSkillArchive(
    uploadedPath: string,
    dryRun: boolean,
    replace: boolean,
  ): Promise<HerSkillInstallResultDto> {
    const raw = asRecord(
      await this.callEnvOrAlone("skills/install", {
        from: uploadedPath,
        dry_run: dryRun,
        replace,
      }),
    );
    const skillObj = asRecord(raw?.skill);
    return {
      skill: skillObj ? this.mapSkillEntry(skillObj) : null,
      targetDir: asString(raw?.target),
      conflict: asString(raw?.conflict),
    };
  }

  // 4. Connectors (MCP + 25 Curated Catalog)
  private mapMcpConnector(raw: JsonRecord, machineName: string): HerConnectorItemDto | null {
    const name = asString(raw.name);
    if (!name) return null;
    const curatedId = asString(raw.connector);
    const enabled = asBool(raw.enabled, true);
    const signedIn = asString(raw.auth_state) === "logged_in";
    const status = asRecord(raw.status);
    const rawState = asString(status?.state, "unknown");
    const toolsCount = asNumber(status?.tools);
    const errorMessage = asString(status?.error);
    const isCommand = asString(raw.transport) === "stdio";
    const summary = asString(raw.summary);

    let statusLook: HerConnectorItemDto["statusLook"] = "unknown";
    if (curatedId && !signedIn) statusLook = "needsLogin";
    else if (!enabled) statusLook = "off";
    else if (rawState === "ok") statusLook = "ok";
    else if (rawState === "failed") statusLook = "failed";
    else if (rawState === "needs_login") statusLook = "needsLogin";
    else statusLook = "unknown";

    const statusLabel =
      statusLook === "off"
        ? herL("Turned off")
        : statusLook === "ok"
          ? herL("Available · %lld tools", toolsCount)
          : statusLook === "failed"
            ? herL("Couldn’t connect")
            : statusLook === "needsLogin"
              ? herL("Needs sign-in")
              : herL("Not checked yet");

    const catalogMatch = HER_CURATED_CONNECTOR_CATALOG.find((c) => c.id === name);
    let hostSummary = summary;
    if (!isCommand && summary) {
      try {
        hostSummary = new URL(summary).host || summary;
      } catch {
        hostSummary = summary;
      }
    }
    const about = catalogMatch
      ? herL(catalogMatch.about)
      : curatedId
        ? herL("Built in · managed by Her")
        : isCommand
          ? herL("Runs on %@", machineName)
          : hostSummary;

    const rawAuth = asString(raw.auth, "none");
    const authKind: HerConnectorItemDto["authKind"] =
      rawAuth === "oauth" ? "oauth" : rawAuth === "credential" ? "credential" : "none";

    return {
      name,
      title: catalogMatch?.name ?? name,
      curatedId,
      editable: asBool(raw.editable),
      enabled,
      disabledBy: asString(raw.disabled_by),
      isCommand,
      summary,
      about,
      authKind,
      signedIn,
      account: asString(raw.account),
      statusLook,
      statusLabel,
      needsOwnerAction: enabled && (statusLook === "failed" || statusLook === "needsLogin"),
      toolsCount,
      errorMessage,
      checkedAt: asString(status?.checked_at),
      iconDataUri: asString(raw.icon),
    };
  }

  async loadConnectors(): Promise<HerConnectorsViewDto> {
    const raw = asRecord(await this.callEnvOrAlone("mcp/list", {}));
    const machineName = this.activeMachine()?.machineName ?? "";
    const connected = asArray(raw?.servers)
      .map(asRecord)
      .filter((r): r is JsonRecord => r !== null)
      .map((r) => this.mapMcpConnector(r, machineName))
      .filter((c): c is HerConnectorItemDto => c !== null);

    const connectedIds = new Set(connected.map((c) => c.name));
    const catalog: HerCatalogConnectorDto[] = HER_CURATED_CONNECTOR_CATALOG.map((entry) => ({
      id: entry.id,
      name: entry.name,
      groupId: entry.groupId,
      groupTitle: herL(entry.groupTitle),
      url: entry.url,
      about: herL(entry.about),
      openNoAuth: entry.openNoAuth === true,
      fillsTile: entry.fillsTile === true,
      tokenPageUrl: entry.tokenPageUrl ?? "",
      connected: connectedIds.has(entry.id),
    }));

    return { connected, catalog };
  }

  async probeAndSaveConnector(params: {
    name?: string;
    url: string;
    mode: "probeOnly" | "open" | "token" | "oauth";
    token?: string;
    existingNames?: readonly string[];
    consoleFetcher?: HerConsoleLoopbackFetcher;
  }): Promise<HerConnectorProbeSaveResultDto> {
    const cleanUrl = params.url.trim();
    const taken = new Set(params.existingNames ?? []);
    const catalogHit = HER_CURATED_CONNECTOR_CATALOG.find(
      (c) => c.url.replace(/\/+$/, "").toLowerCase() === cleanUrl.replace(/\/+$/, "").toLowerCase(),
    );
    const resolvedName = (params.name?.trim() || catalogHit?.id || suggestConnectorName(cleanUrl, taken)).slice(0, 32);

    const probeRaw = asRecord(
      await this.callEnvOrAlone("mcp/probe", {
        probe_id: randomHexId("PRB_").toUpperCase(),
        server: { name: resolvedName, url: cleanUrl },
      }),
    );

    const suggestedAuth = asString(asRecord(probeRaw?.suggested)?.auth, "none");
    const ownClient = asString(asRecord(probeRaw?.suggested)?.client) === "own";
    const requiresAuth = asBool(asRecord(probeRaw?.auth)?.required);
    const probeError = asString(probeRaw?.error);
    const probeTools: HerConnectorToolDto[] = asArray(probeRaw?.tools).flatMap((t) => {
      const tr = asRecord(t);
      const tName = asString(tr?.name);
      return tName ? [{ name: tName, description: asString(tr?.title) || asString(tr?.description) }] : [];
    });

    const connectWay: HerConnectorProbeSaveResultDto["connectWay"] =
      suggestedAuth === "none" ? "open" : suggestedAuth === "oauth" && !ownClient ? "account" : "token";
    const tokenReason: HerConnectorProbeSaveResultDto["tokenReason"] =
      suggestedAuth === "oauth" && ownClient
        ? "registeredAppsOnly"
        : suggestedAuth === "token"
          ? "noAccountSignIn"
          : "";

    if (params.mode === "probeOnly" || probeError) {
      return {
        saved: false,
        suggestedName: resolvedName,
        connectWay,
        tokenReason,
        requiresAuth,
        tools: probeTools,
        errorMessage: probeError,
      };
    }

    let serverCfg: JsonRecord = { url: cleanUrl };
    if (params.mode === "token") {
      const credName = `mcp.${resolvedName}`;
      await this.callEnvOrAlone("credentials/set", {
        name: credName,
        value: (params.token ?? "").trim(),
      });
      serverCfg = {
        url: cleanUrl,
        headers: { Authorization: `Bearer \${credential:${credName}}` },
      };
      const verifyProbe = asRecord(
        await this.callEnvOrAlone("mcp/probe", {
          probe_id: randomHexId("PRB_").toUpperCase(),
          server: { ...serverCfg, name: resolvedName },
        }),
      );
      const verifyErr = asString(verifyProbe?.error);
      if (verifyErr) {
        try {
          await this.callEnvOrAlone("credentials/delete", { name: credName });
        } catch {
          // Ignore rollback error
        }
        return {
          saved: false,
          suggestedName: resolvedName,
          connectWay: "token",
          tokenReason,
          requiresAuth: true,
          tools: [],
          errorMessage: verifyErr,
        };
      }
    } else if (params.mode === "oauth") {
      serverCfg = { url: cleanUrl, auth: "oauth" };
    }

    await this.callEnvOrAlone("config/write", {
      layer: "user",
      edits: [
        {
          key_path: `mcp_servers.${connectorKeySegment(resolvedName)}`,
          value: serverCfg,
          merge: "replace",
        },
      ],
    });

    if (params.mode === "oauth" && params.consoleFetcher) {
      const oauthRes = await this.startProviderOAuth(`mcp:${resolvedName}`, params.consoleFetcher);
      if (oauthRes.state !== "connected") {
        return {
          saved: true,
          suggestedName: resolvedName,
          connectWay: "account",
          tokenReason: "",
          requiresAuth: true,
          tools: [],
          errorMessage: oauthRes.errorMessage,
        };
      }
    }

    const checked = await this.checkConnector(resolvedName);
    return {
      saved: true,
      suggestedName: resolvedName,
      connectWay,
      tokenReason,
      requiresAuth,
      tools: checked.tools,
      errorMessage: checked.connector?.errorMessage ?? "",
    };
  }

  async loadConnectorDetail(name: string): Promise<HerConnectorDetailDto> {
    const [all, toolsRaw] = await Promise.all([
      this.loadConnectors(),
      this.callEnvOrAlone("mcp/tools", { name }).catch(() => ({ tools: [] })),
    ]);
    const tr = asRecord(toolsRaw);
    const tools: HerConnectorToolDto[] = asArray(tr?.tools).flatMap((t) => {
      const rec = asRecord(t);
      const tName = asString(rec?.name);
      return tName ? [{ name: tName, description: asString(rec?.title) || asString(rec?.description) }] : [];
    });
    return {
      connector: all.connected.find((c) => c.name === name) ?? null,
      tools,
      checkedAt: asString(tr?.checked_at),
    };
  }

  async checkConnector(name: string): Promise<HerConnectorDetailDto> {
    const raw = asRecord(await this.callEnvOrAlone("mcp/check", { name }));
    const serverRec = asRecord(raw?.server);
    const machineName = this.activeMachine()?.machineName ?? "";
    const tools: HerConnectorToolDto[] = asArray(raw?.tools).flatMap((t) => {
      const rec = asRecord(t);
      const tName = asString(rec?.name);
      return tName ? [{ name: tName, description: asString(rec?.title) || asString(rec?.description) }] : [];
    });
    return {
      connector: serverRec ? this.mapMcpConnector(serverRec, machineName) : null,
      tools,
      checkedAt: new Date().toISOString(),
    };
  }

  async setConnectorEnabled(name: string, enabled: boolean, disabledBy: string = "user"): Promise<void> {
    const value = enabled ? (disabledBy === "user" ? null : true) : false;
    await this.callEnvOrAlone("config/write", {
      layer: "user",
      edits: [
        {
          key_path: `mcp_servers.${connectorKeySegment(name)}.enabled`,
          value,
          merge: "replace",
        },
      ],
    });
  }

  async disconnectConnector(name: string, curated: boolean): Promise<void> {
    if (curated) {
      await this.callEnvOrAlone("mcp/logout", { name });
    }
    await this.callEnvOrAlone("config/write", {
      layer: "user",
      edits: [
        {
          key_path: `mcp_servers.${connectorKeySegment(name)}`,
          value: null,
          merge: "replace",
        },
      ],
    });
  }

  async loadConnectorTools(name: string): Promise<HerConnectorToolDto[]> {
    const raw = asRecord(await this.callEnvOrAlone("mcp/tools", { name }));
    return asArray(raw?.tools).flatMap((t) => {
      const rec = asRecord(t);
      const tName = asString(rec?.name);
      return tName ? [{ name: tName, description: asString(rec?.title) || asString(rec?.description) }] : [];
    });
  }

  // 5. Channels
  private mapChannelAccount(raw: JsonRecord): HerChannelAccountDto | null {
    const id = asString(raw.id);
    const kind = asString(raw.kind);
    if (!id || !["feishu", "lark", "telegram", "weixin"].includes(kind)) return null;
    const status = asRecord(raw.status);
    const state = asString(status?.state, "connecting");
    const reason = asString(status?.reason);
    const problem = asString(raw.problem);
    const look: HerChannelAccountDto["look"] =
      problem === "claim"
        ? "claim"
        : problem === "unauthorized" || state === "unauthorized"
          ? "unauthorized"
          : problem === "failed" || state === "failed"
            ? "failed"
            : state === "connected"
              ? "connected"
              : "connecting";

    return {
      id,
      kind: kind as HerChannelAccountDto["kind"],
      name: asString(raw.name),
      ownerName: asString(asRecord(raw.owner)?.name),
      state,
      look,
      warns: look === "claim" || look === "unauthorized" || look === "failed",
      reason,
      placesCount: asNumber(raw.places),
      claimed: asBool(raw.claimed),
      problem,
      groupPrivacy: asBool(raw.group_privacy),
      username: asString(raw.username),
    };
  }

  async loadChannels(): Promise<HerChannelsViewDto> {
    const raw = asRecord(await this.callEnvOrAlone("channels/list", {}));
    const accounts = asArray(raw?.accounts)
      .map(asRecord)
      .filter((r): r is JsonRecord => r !== null)
      .map((r) => this.mapChannelAccount(r))
      .filter((a): a is HerChannelAccountDto => a !== null);

    const supportedKinds = asArray(raw?.kinds).filter((k): k is string => typeof k === "string");
    const manual = asRecord(raw?.manual);
    const scopesObj = asRecord(manual?.scopes);
    const events = [
      ...asArray(manual?.events).filter((x): x is string => typeof x === "string"),
      ...asArray(manual?.callbacks).filter((x): x is string => typeof x === "string"),
    ];

    return {
      accounts,
      supportedKinds,
      manualScopesJson: scopesObj ? JSON.stringify(scopesObj, null, 2) : "",
      manualEventsText: events.join("\n"),
      attentionCount: accounts.filter((a) => a.problem.length > 0).length,
    };
  }

  async registerChannel(kind: "feishu" | "weixin"): Promise<{ id: string; url: string }> {
    const raw = asRecord(await this.callEnvOrAlone("channels/register", { kind }));
    return {
      id: asString(raw?.id),
      url: asString(raw?.url),
    };
  }

  async pollChannelRegistration(id: string): Promise<HerChannelRegistrationDto> {
    const raw = asRecord(await this.callEnvOrAlone("channels/registration", { id }));
    return {
      state: asString(raw?.state, "waiting"),
      accountId: asString(raw?.account_id),
      errorMessage: asString(raw?.error),
      qrUrl: asString(raw?.url),
    };
  }

  async submitChannelRegistrationCode(id: string, code: string): Promise<void> {
    await this.callEnvOrAlone("channels/register_code", { id, code });
  }

  async cancelChannelRegistration(id: string): Promise<void> {
    await this.callEnvOrAlone("channels/register_cancel", { id });
  }

  async connectChannelManual(
    kind: "telegram" | "lark" | "feishu",
    params: { token?: string; appId?: string; appSecret?: string },
  ): Promise<HerChannelConnectedDto> {
    const payload =
      kind === "telegram"
        ? { kind: "telegram", token: (params.token ?? "").trim() }
        : { kind, app_id: (params.appId ?? "").trim(), app_secret: (params.appSecret ?? "").trim() };
    const raw = asRecord(await this.callEnvOrAlone("channels/connect", payload));
    return {
      accountId: asString(raw?.account_id),
      name: asString(raw?.name),
      claimCode: asString(raw?.code),
    };
  }

  async loadChannelAccount(accountId: string): Promise<HerChannelAccountDetailDto> {
    const [channelsView, placesRaw] = await Promise.all([
      this.loadChannels(),
      this.callEnvOrAlone("channels/places", { account_id: accountId }),
    ]);
    const account = channelsView.accounts.find((a) => a.id === accountId) ?? null;
    let claimCode = "";
    if (account && !account.claimed) {
      try {
        const claimRaw = asRecord(await this.callEnvOrAlone("channels/claim_code", { account_id: accountId }));
        claimCode = asString(claimRaw?.code);
      } catch {
        claimCode = "";
      }
    }

    const places: HerChannelPlaceDto[] = asArray(asRecord(placesRaw)?.places).flatMap((p) => {
      const pr = asRecord(p);
      const id = asString(pr?.key);
      if (!pr || !id) return [];
      const placeInfo = asRecord(pr.place);
      const updIso = asString(pr.updated);
      const updSec = updIso ? Math.trunc(Date.parse(updIso) / 1000) : 0;
      const people: HerChannelPersonDto[] = asArray(pr.askers).flatMap((a) => {
        const ar = asRecord(a);
        const pid = asString(ar?.id);
        if (!ar || !pid) return [];
        const lastIso = asString(ar.last);
        const lastSec = lastIso ? Math.trunc(Date.parse(lastIso) / 1000) : 0;
        return [
          {
            id: pid,
            name: asString(ar.name, pid),
            blocked: asBool(ar.blocked),
            isOwner: asBool(ar.owner),
            lastActiveText: lastSec > 0 ? formatDateTime(lastSec) : "",
          },
        ];
      });

      return [
        {
          id,
          name: asString(placeInfo?.name),
          isGroup: asString(placeInfo?.kind) === "group",
          isMain: asBool(pr.main),
          conversationId: asString(pr.conv),
          paused: asBool(pr.paused),
          gone: asBool(pr.gone),
          updatedText: updSec > 0 ? formatDateTime(updSec) : "",
          people,
        },
      ];
    });

    return { account, claimCode, places };
  }

  async removeChannelAccount(accountId: string): Promise<void> {
    await this.callEnvOrAlone("channels/remove", { account_id: accountId });
  }

  async setChannelPlacePaused(accountId: string, place: string, paused: boolean): Promise<void> {
    await this.callEnvOrAlone("channels/set_paused", { account_id: accountId, place, on: paused });
  }

  async setChannelPersonBlocked(accountId: string, person: string, blocked: boolean): Promise<void> {
    await this.callEnvOrAlone("channels/set_blocked", { account_id: accountId, person, on: blocked });
  }

  async clearChannelPlace(accountId: string, place: string): Promise<void> {
    await this.callEnvOrAlone("channels/clear", { account_id: accountId, place });
  }

  // 6. Web Search
  async loadWebSearchSettings(): Promise<HerWebSearchDto> {
    const raw = asRecord(await this.callEnvOrAlone("web_search/status", {}));
    const sources: HerWebSearchSourceDto[] = asArray(raw?.sources).flatMap((s) => {
      const sr = asRecord(s);
      const id = asString(sr?.id);
      if (!sr || !id) return [];
      const rawNeeds = asString(sr.needs, "nothing");
      const needs: HerWebSearchSourceDto["needs"] =
        rawNeeds === "key" ? "key" : rawNeeds === "account" ? "account" : "nothing";
      const failRec = asRecord(sr.failure);
      return [
        {
          id,
          name: asString(sr.name, id),
          configured: asBool(sr.configured),
          enabled: asBool(sr.enabled, true),
          needs,
          keyOrigin: asString(sr.key),
          keyEnv: asString(sr.key_env),
          keyPageUrl: asString(sr.key_url),
          failureKind: asString(failRec?.kind),
          failureAtMs: asNumber(failRec?.at_ms),
        },
      ];
    });

    return {
      enabled: asBool(raw?.enabled),
      currentSourceId: asString(raw?.current),
      noneEnabled: sources.every((s) => !s.enabled),
      sources,
    };
  }

  async setWebSearchEnabled(enabled: boolean): Promise<void> {
    await this.callEnvOrAlone("config/write", {
      layer: "user",
      edits: [{ key_path: "web_search.enabled", value: enabled }],
    });
  }

  async setSearchSourceEnabled(sourceId: string, enabled: boolean): Promise<void> {
    const [status, cfgRaw] = await Promise.all([
      this.loadWebSearchSettings(),
      this.callEnvOrAlone("config/read", {}).catch((err: unknown) => {
        // Optional fallback for unlisted disabled IDs; web_search/status already supplies source states.
        void err;
        return null;
      }),
    ]);
    const cfgWs = asRecord(asRecord(asRecord(cfgRaw)?.config)?.web_search);
    const existingDisabled = asArray(cfgWs?.disabled).filter((x): x is string => typeof x === "string");
    const offSet = new Set<string>([
      ...existingDisabled,
      ...status.sources.filter((s) => !s.enabled).map((s) => s.id),
    ]);
    if (enabled) {
      offSet.delete(sourceId);
    } else if (sourceId.trim().length > 0) {
      offSet.add(sourceId.trim());
    }
    const knownOrder = status.sources.map((s) => s.id);
    const orderedOff = [
      ...knownOrder.filter((id) => offSet.has(id)),
      ...[...offSet].filter((id) => !knownOrder.includes(id)),
    ];
    await this.callEnvOrAlone("config/write", {
      layer: "user",
      edits: [{ key_path: "web_search.disabled", value: orderedOff }],
    });
  }

  async setWebSearchKey(source: string, key: string): Promise<HerWebSearchTestDto> {
    const raw = asRecord(
      await this.callEnvOrAlone("web_search/set_key", {
        source,
        key: key.trim(),
      }),
    );
    const test = asRecord(raw?.test);
    return {
      saved: asBool(raw?.saved),
      ok: asBool(test?.ok),
      resultCount: asNumber(test?.count),
      elapsedSeconds: asNumber(test?.elapsed_ms) / 1000,
      errorMessage: asString(test?.error),
    };
  }

  async testWebSearch(source: string): Promise<HerWebSearchTestDto> {
    const test = asRecord(await this.callEnvOrAlone("web_search/test", { source }));
    return {
      saved: true,
      ok: asBool(test?.ok),
      resultCount: asNumber(test?.count),
      elapsedSeconds: asNumber(test?.elapsed_ms) / 1000,
      errorMessage: asString(test?.error),
    };
  }

  async removeWebSearchKey(source: string): Promise<void> {
    await this.callEnvOrAlone("credentials/delete", { name: `web-search.${source}` });
  }

  // 7. Browser & Live Headless Browser
  async loadBrowserSettings(): Promise<HerBrowserSettingsDto> {
    const [statusRaw, configRaw] = await Promise.all([
      this.callEnvOrAlone("browser/status", {}),
      this.callEnvOrAlone("config/read", {}),
    ]);
    const st = asRecord(statusRaw);
    const cfgBrowser = asRecord(asRecord(asRecord(configRaw)?.config)?.browser);

    const legacyBackend = asString(cfgBrowser?.backend) === "extension";
    const explicitControl = typeof cfgBrowser?.enabled === "boolean" ? cfgBrowser.enabled : null;
    const extensionUsed =
      typeof cfgBrowser?.extension === "boolean" ? cfgBrowser.extension : legacyBackend;
    const embedded = asBool(st?.embedded);
    const ext = asRecord(st?.extension);
    const extProblem = asString(ext?.problem).length > 0;
    const extConnected = ext !== null && !extProblem;
    const yoursState: HerBrowserSettingsDto["yoursState"] = extProblem
      ? "outdated"
      : extConnected
        ? extensionUsed
          ? "on"
          : "ready"
        : extensionUsed
          ? "lost"
          : "off";

    const sitesRec = asRecord(cfgBrowser?.sites) ?? {};
    const parseLevel = (v: unknown): "act" | "navigate" | "ask" | "deny" | null => {
      const s = asString(v);
      return s === "act" || s === "navigate" || s === "ask" || s === "deny" ? s : null;
    };
    const starLevel = parseLevel(sitesRec["*"]);
    const allSitesLevel: "act" | "navigate" | "ask" | "deny" =
      starLevel === "navigate" || starLevel === "act" ? starLevel : "ask";

    const siteExceptions: HerBrowserSiteExceptionDto[] = Object.entries(sitesRec)
      .filter(([k]) => k !== "*")
      .sort(([a], [b]) => a.localeCompare(b))
      .flatMap(([origin, val]) => {
        const lvl = parseLevel(val);
        return lvl ? [{ origin, level: lvl }] : [];
      });

    const install = asRecord(st?.install);

    return {
      controlling: explicitControl ?? (embedded || extensionUsed),
      explicitControl,
      prefersYours: asString(cfgBrowser?.default) === "yours",
      extensionUsed,
      legacyBackend,
      embedded,
      showWindow: asBool(st?.window),
      os: asString(st?.os) === "linux" ? "linux" : "macos",
      arch: asString(st?.arch),
      canInstallBuiltin: asBool(st?.can_install, true),
      builtinProgram: asString(st?.program),
      systemProgram: asString(st?.system_program),
      installReceivedBytes: asNumber(install?.received),
      installTotalBytes: asNumber(install?.total),
      connectedChromeName: extConnected ? asString(ext?.browser) : "",
      yoursState,
      allSitesLevel,
      siteExceptions,
    };
  }

  async updateBrowserConfig(
    edits: readonly { keyPath: string; value: boolean | string | null }[],
  ): Promise<void> {
    const remaining: Array<{ key_path: string; value: boolean | string | null }> = [];
    for (const e of edits) {
      const m = /^web_search\.sources\.([^.]+)\.enabled$/.exec(e.keyPath);
      if (m && m[1] && typeof e.value === "boolean") {
        await this.setSearchSourceEnabled(m[1], e.value);
      } else {
        remaining.push({ key_path: e.keyPath, value: e.value });
      }
    }
    if (remaining.length > 0) {
      await this.callEnvOrAlone("config/write", {
        layer: "user",
        edits: remaining,
      });
    }
  }

  async installBuiltinBrowser(): Promise<void> {
    await this.callEnvOrAlone("browser/install", {}, 120000);
  }

  async startLiveBrowser(sessionId: string, tab?: string): Promise<{ tab: string; url: string }> {
    if (!this.envConnectionId) {
      throw new Error(herL("Not connected to environment"));
    }
    this.latestLiveFrame = null;
    this.emit();
    const raw = asRecord(
      await this.callHer(this.envConnectionId, "browser/live_start", {
        session_id: sessionId,
        max_width: 960,
        max_height: 1280,
        quality: 70,
        ...(tab ? { tab } : {}),
      }),
    );
    return {
      tab: asString(raw?.tab, tab ?? "1"),
      url: asString(raw?.url),
    };
  }

  async sendLiveBrowserInput(event: HerLiveBrowserInputDto): Promise<void> {
    if (!this.envConnectionId) return;
    await this.callHer(this.envConnectionId, "browser/live_input", {
      session_id: event.sessionId,
      ...(event.tab ? { tab: event.tab } : {}),
      event: event.payload,
    });
  }

  async stopLiveBrowser(sessionId: string, tab?: string): Promise<void> {
    if (this.envConnectionId) {
      try {
        await this.callHer(this.envConnectionId, "browser/live_stop", {
          session_id: sessionId,
          ...(tab ? { tab } : {}),
        });
      } catch {
        // Ignore teardown race if live browser already stopped
      }
    }
    this.latestLiveFrame = null;
    this.emit();
  }

  // 8. Storage Usage
  async loadStorageUsage(): Promise<HerStorageUsageDto> {
    const raw = asRecord(await this.callEnvOrAlone("storage/usage", {}));
    const totalBytes = asNumber(raw?.total);
    const parts: HerStoragePartDto[] = asArray(raw?.parts)
      .flatMap((p) => {
        const pr = asRecord(p);
        const kind = asString(pr?.kind);
        if (!kind) return [];
        const bytes = asNumber(pr?.bytes);
        return [
          {
            kind,
            bytes,
            sharePercent: totalBytes > 0 ? Math.round((bytes / totalBytes) * 100) : 0,
          },
        ];
      })
      .sort((a, b) => b.bytes - a.bytes);

    return {
      homePath: asString(raw?.home),
      isCustomHome: asBool(raw?.custom),
      totalBytes,
      parts,
    };
  }

  // --- Office & Workbook RPC + NAPI Preview Coordinator ---

  private async invokeOfficePreview(
    sourceBase64: string,
    requestObj: JsonRecord,
    previewFn: OfficePreviewFn,
  ): Promise<JsonRecord> {
    const docBytes = base64Decode(sourceBase64);
    const reqBytes = utf8Bytes(JSON.stringify(requestObj));
    const outStr = await previewFn(docBytes, reqBytes);
    const parsed = asRecord(JSON.parse(outStr));
    if (!parsed) {
      throw new Error("Invalid officePreview response");
    }
    const errMsg = asString(parsed.error);
    if (errMsg) {
      throw new Error(errMsg);
    }
    return parsed;
  }

  async openOfficeDocument(
    sessionId: string,
    path: string,
    docx: boolean,
    page: number,
    previewFn?: OfficePreviewFn,
    draftStateJson?: string,
  ): Promise<OfficeDocumentPageDto> {
    const requestedPage = Math.max(1, Math.trunc(page));
    let opened: JsonRecord | null = draftStateJson ? asRecord(JSON.parse(draftStateJson)) : null;

    if (previewFn) {
      try {
        if (!opened) {
          opened = asRecord(
            await this.callEnvOrAlone("office/open", {
              session_id: sessionId,
              path,
            }),
          );
        }
        const sourceStr = asString(opened?.source);
        if (!opened || !sourceStr || sourceStr.length > MAX_OFFICE_SOURCE_CHARS) {
          throw new Error("Office source unavailable for local preview");
        }
        const rendered = await this.invokeOfficePreview(
          sourceStr,
          {
            format: docx ? "docx" : "pptx",
            page: requestedPage,
            state: opened.state,
          },
          previewFn,
        );
        const status = asRecord(opened.status);
        return {
          page: requestedPage,
          totalPages: asNumber(rendered.total, requestedPage),
          revision: asNumber(status?.revision),
          pngBase64: asString(rendered.png),
          dirty: asBool(status?.dirty),
          conflict: asBool(status?.conflict),
          hasPendingOfflineUpdate: asString(opened.update).length > 0,
          epoch: asString(opened.epoch),
          openedStateJson: JSON.stringify(opened),
          usedFallbackRpc: false,
        };
      } catch (err) {
        if (opened && asString(opened.update).length > 0) {
          throw err;
        }
      }
    }

    // Fallback to server-rendered `office/page`
    const fallback = asRecord(
      await this.callEnvOrAlone("office/page", {
        session_id: sessionId,
        path,
        page: requestedPage,
      }),
    );
    return {
      page: requestedPage,
      totalPages: asNumber(fallback?.total, requestedPage),
      revision: asNumber(fallback?.revision),
      pngBase64: asString(fallback?.png),
      dirty: false,
      conflict: false,
      hasPendingOfflineUpdate: false,
      epoch: "",
      openedStateJson: "",
      usedFallbackRpc: true,
    };
  }

  async replaceOfficeDocumentText(
    openedStateJson: string,
    docx: boolean,
    find: string,
    replacement: string,
    previewFn: OfficePreviewFn,
  ): Promise<string> {
    const opened = asRecord(JSON.parse(openedStateJson));
    const sourceStr = asString(opened?.source);
    if (!opened || !sourceStr) {
      throw new Error("Missing opened Office document state");
    }
    const clientSeed = Math.floor(Math.random() * 0x1fffffff) + 2;
    const result = await this.invokeOfficePreview(
      sourceStr,
      {
        format: "replace",
        docx,
        client: clientSeed,
        state: opened.state,
        base: opened.base,
        find,
        text: replacement,
      },
      previewFn,
    );
    return JSON.stringify({ ...opened, ...result });
  }

  async syncOfficeDocument(sessionId: string, path: string, draftStateJson: string): Promise<void> {
    const copy = asRecord(JSON.parse(draftStateJson));
    if (!copy) throw new Error("Invalid Office draft state");
    const opened = asRecord(
      await this.callEnvOrAlone("office/open", {
        session_id: sessionId,
        path,
      }),
    );
    if (!opened || opened.epoch !== copy.epoch || opened.engine !== copy.engine) {
      throw new Error("Document baseline changed");
    }
    await this.callEnvOrAlone("office/sync", {
      target: { session_id: sessionId, path, epoch: copy.epoch },
      state_vector: copy.state_vector,
      update: copy.update,
    });
  }

  async exportOfficeDocument(
    openedStateJson: string,
    docx: boolean,
    previewFn: OfficePreviewFn,
  ): Promise<Uint8Array> {
    const copy = asRecord(JSON.parse(openedStateJson));
    const sourceStr = asString(copy?.source);
    if (!copy || !sourceStr) {
      throw new Error("Missing Office document state for export");
    }
    const rendered = await this.invokeOfficePreview(
      sourceStr,
      {
        format: "export_document",
        docx,
        state: copy.state,
      },
      previewFn,
    );
    const b64 = asString(rendered.document);
    if (!b64) {
      throw new Error("Office export produced empty document");
    }
    return base64Decode(b64);
  }

  async loadOfficeReviewHistory(sessionId: string, path: string, epoch: string): Promise<OfficeReviewDto> {
    const raw = asRecord(
      await this.callEnvOrAlone("office/history", {
        session_id: sessionId,
        path,
        epoch,
      }),
    );
    const edits = asArray(raw?.edits).filter((x): x is number => typeof x === "number");
    const lastUndoEdit = edits.length > 0 ? (edits.at(-1) ?? null) : null;

    const groupedMap = new Map<string, OfficeReviewChangeLineDto[]>();
    for (const c of asArray(raw?.changes)) {
      const cr = asRecord(c);
      if (!cr) continue;
      const id = asString(cr.id);
      const kind = asString(cr.kind);
      const isDel = kind === "deletion" || kind === "delete";
      const isIns = kind === "insertion" || kind === "insert";
      const sign = isDel ? "− " : isIns ? "+ " : "";
      const rawText = asString(cr.text);
      const cleanText = rawText.replace(/^(?:\+\s|−\s|-\s)/, "");
      const list = groupedMap.get(id) ?? [];
      list.push({
        author: asString(cr.author),
        paragraph: asString(cr.paragraph),
        date: asString(cr.date),
        kind,
        sign,
        text: cleanText,
        delText: isDel ? cleanText : "",
        insText: isIns ? cleanText : "",
      });
      groupedMap.set(id, list);
    }

    const groups: OfficeReviewGroupDto[] = [];
    const sortedGroupIds = [...groupedMap.keys()].sort((a, b) => (a < b ? -1 : a > b ? 1 : 0));
    for (const id of sortedGroupIds) {
      const changes = groupedMap.get(id) ?? [];
      const parsedNum = /^\d+$/.test(id) ? Number.parseInt(id, 10) : NaN;
      const canDecide = Number.isSafeInteger(parsedNum) && parsedNum >= 0;
      groups.push({
        id,
        numericId: canDecide ? parsedNum : null,
        canDecide,
        changes,
      });
    }

    const activity: OfficeReviewActivityDto[] = asArray(raw?.activity).flatMap((item) => {
      const ir = asRecord(item);
      if (!ir) return [];
      const rev = asNumber(ir.revision);
      const author = asString(ir.author);
      const act = asString(ir.action);
      const actionVerb =
        act === "peer" || act === "edit"
          ? herL("Edited")
          : act === "accept"
            ? herL("Accept")
            : act === "reject"
              ? herL("Reject")
              : act === "undo"
                ? herL("Undo")
                : "";
      const actionLabel =
        author.length > 0 && actionVerb.length > 0
          ? `${author} · ${actionVerb}`
          : author.length > 0
            ? author
            : actionVerb;
      const headerText = author.length > 0 ? `v${rev} · ${author}` : `v${rev}`;
      const targets = asArray(ir.targets)
        .filter((x): x is string => typeof x === "string")
        .join(" · ");
      return [
        {
          revision: rev,
          author,
          headerText,
          actionLabel,
          note: asString(ir.note),
          targetsText: targets,
        },
      ];
    });

    return {
      revision: asNumber(raw?.revision),
      lastUndoEdit,
      groups,
      activity,
    };
  }

  async commitOfficeReviewAction(method: string, params: Record<string, unknown>): Promise<void> {
    await this.callEnvOrAlone(method, params);
  }

  async openWorkbookTile(
    sessionId: string,
    path: string,
    sheet: string,
    row: number,
    col: number,
    offlineDraftJson: string,
    previewFn?: OfficePreviewFn,
  ): Promise<WorkbookTileDto> {
    const startRow = Math.max(1, Math.min(1048576, Math.trunc(row || 1)));
    const lastRow = Math.min(startRow + 99, 1048576);
    const startCol = Math.max(1, Math.min(16384, Math.trunc(col || 1)));
    const lastCol = Math.min(startCol + 31, 16384);
    const range = `${excelColName(startCol)}${startRow}:${excelColName(lastCol)}${lastRow}`;

    const saved = offlineDraftJson ? asRecord(JSON.parse(offlineDraftJson)) : null;
    const state =
      saved && asRecord(saved.state)
        ? (saved.state as JsonRecord)
        : (asRecord(await this.callEnvOrAlone("xlsx/open", { session_id: sessionId, path })) ?? {});

    const info = asRecord(state.info);
    const rawSheets = asArray(info?.sheets)
      .map(asRecord)
      .filter((s): s is JsonRecord => s !== null && s.hidden !== true && s.chart !== true);
    const sheets = rawSheets.map((s) => asString(s.name)).filter((n) => n.length > 0);
    const activeSheet = sheet && sheets.includes(sheet) ? sheet : (sheets[0] ?? sheet);
    const sheetRec = rawSheets.find((s) => asString(s.name) === activeSheet);

    const revision = asNumber(info?.revision);
    const epoch = asString(state.epoch);
    const versionObj: JsonRecord = {
      session_id: sessionId,
      path,
      epoch,
      base_revision: revision,
    };

    let cellsResult: JsonRecord | null = null;
    const offlineEdits = asArray(asRecord(saved?.branch)?.edits);
    if (saved && previewFn) {
      cellsResult = await this.invokeOfficePreview(
        asString(saved.source),
        {
          format: "xlsx",
          sheet: activeSheet,
          range,
          edits: offlineEdits,
        },
        previewFn,
      );
    } else {
      cellsResult = asRecord(
        await this.callEnvOrAlone("xlsx/cells", {
          version: versionObj,
          sheet: activeSheet,
          range,
        }),
      );
    }

    const cells: WorkbookCellDto[] = asArray(cellsResult?.cells).flatMap((c) => {
      const cr = asRecord(c);
      const addr = asString(cr?.cell);
      if (!cr || !addr) return [];
      const coords = parseCellCoords(addr);
      return [
        {
          address: addr,
          row: coords.row,
          col: coords.col,
          text: asString(cr.text),
          formula: asString(cr.formula),
        },
      ];
    });

    const colHeaders: string[] = [];
    for (let cIdx = startCol; cIdx <= lastCol; cIdx++) {
      colHeaders.push(excelColName(cIdx));
    }

    return {
      sheet: activeSheet,
      sheets,
      row: startRow,
      lastRow,
      col: startCol,
      lastCol,
      colHeaders,
      range,
      canEdit: asBool(state.can_edit) && (!saved || !asBool(saved.sealed)),
      sheetProtected: asBool(sheetRec?.protected),
      dirty: asBool(info?.dirty),
      hasOfflineBase: state.offline_base !== undefined && state.offline_base !== null,
      offlineEditCount: offlineEdits.length,
      revision,
      epoch,
      stateJson: JSON.stringify(state),
      versionJson: JSON.stringify(versionObj),
      cells,
    };
  }

  private buildCellEditOp(sheet: string, cell: string, rawInput: string): JsonRecord {
    if (rawInput.startsWith("=")) {
      return { op: "set_formula", sheet, cell, formula: rawInput };
    }
    const digitCount = rawInput.replace(/[^0-9]/g, "").length;
    if (EXCEL_NUMERIC_RE.test(rawInput) && digitCount <= 15) {
      const num = Number(rawInput);
      if (Number.isFinite(num)) {
        return { op: "set_value", sheet, cell, value: num };
      }
    }
    return {
      op: "set_value",
      sheet,
      cell,
      value: rawInput.startsWith("'") ? rawInput.slice(1) : rawInput,
    };
  }

  async editWorkbookCell(
    sessionId: string,
    path: string,
    versionJson: string,
    sheet: string,
    cell: string,
    rawInput: string,
  ): Promise<void> {
    const parsedVer = asRecord(JSON.parse(versionJson)) ?? {};
    const version = { session_id: sessionId, path, ...parsedVer };
    const op = this.buildCellEditOp(sheet, cell, rawInput);
    await this.callEnvOrAlone("xlsx/sync", {
      version,
      ops: [op],
    });
  }

  async changeWorkbookStructure(
    sessionId: string,
    path: string,
    versionJson: string,
    sheet: string,
    kind: string,
    at: number,
  ): Promise<void> {
    const parsedVer = asRecord(JSON.parse(versionJson)) ?? {};
    const version = { session_id: sessionId, path, ...parsedVer };
    await this.callEnvOrAlone("xlsx/structure", {
      version,
      change: { sheet, kind, at, count: 1 },
    });
  }

  async saveWorkbookOriginal(versionJson: string): Promise<void> {
    const version = asRecord(JSON.parse(versionJson));
    if (!version) throw new Error("Invalid workbook version JSON");
    await this.callEnvOrAlone("xlsx/save", version);
  }

  async downloadOfflineWorkbook(
    sessionId: string,
    path: string,
    stateJson: string,
    versionJson: string,
  ): Promise<string> {
    const state = asRecord(JSON.parse(stateJson)) ?? {};
    const parsedVer = asRecord(JSON.parse(versionJson)) ?? {};
    const version: JsonRecord = { session_id: sessionId, path, ...parsedVer };

    const chunks: Uint8Array[] = [];
    let received = 0;
    let total = 0;

    do {
      const part = asRecord(
        await this.callEnvOrAlone("xlsx/reset", {
          version,
          offset: received,
        }),
      );
      const size = asNumber(part?.size);
      if (size < 1 || size > MAX_WORKBOOK_RESET_BYTES || (total !== 0 && total !== size)) {
        throw new Error("Invalid workbook download size");
      }
      total = size;
      const chunkBytes = base64Decode(asString(part?.data_base64));
      if (chunkBytes.length === 0 || received + chunkBytes.length > total) {
        throw new Error("Invalid workbook chunk data");
      }
      chunks.push(chunkBytes);
      received += chunkBytes.length;
    } while (received < total);

    const fullBytes = concatBytes(...chunks);
    const draft = {
      state,
      source: base64Encode(fullBytes),
      branch: {
        offline_base: state.offline_base,
        base_revision: version.base_revision,
        batch_id: randomHexId("wb_"),
        edits: [],
      },
    };
    return JSON.stringify(draft);
  }

  async syncOfflineWorkbook(sessionId: string, path: string, draftJson: string): Promise<void> {
    const copy = asRecord(JSON.parse(draftJson));
    const branch = asRecord(copy?.branch);
    const edits = asArray(branch?.edits);
    if (!copy || !branch || edits.length === 0) {
      return;
    }

    const opened = asRecord(
      await this.callEnvOrAlone("xlsx/open", {
        session_id: sessionId,
        path,
      }),
    );
    if (
      !opened ||
      !asBool(opened.can_edit) ||
      JSON.stringify(opened.offline_base) !== JSON.stringify(branch.offline_base)
    ) {
      throw new Error("Workbook baseline changed");
    }

    const version = {
      session_id: sessionId,
      path,
      epoch: opened.epoch,
      base_revision: asNumber(asRecord(opened.info)?.revision),
    };
    await this.callEnvOrAlone("xlsx/merge", {
      version,
      branch,
    });
  }

  async exportOfflineWorkbook(draftJson: string, previewFn: OfficePreviewFn): Promise<Uint8Array> {
    const copy = asRecord(JSON.parse(draftJson));
    const sourceStr = asString(copy?.source);
    if (!copy || !sourceStr) {
      throw new Error("Missing offline workbook draft");
    }
    const edits = asArray(asRecord(copy.branch)?.edits);
    const rendered = await this.invokeOfficePreview(
      sourceStr,
      {
        format: "export_xlsx",
        edits,
      },
      previewFn,
    );
    const b64 = asString(rendered.xlsx);
    if (!b64) {
      throw new Error("Offline workbook export returned empty bytes");
    }
    return base64Decode(b64);
  }

  async watchWorkbook(
    sessionId: string,
    sinceRevision: number,
    versionJson?: string,
    dirty?: boolean,
  ): Promise<number> {
    const parsedVer = versionJson ? asRecord(JSON.parse(versionJson)) : null;
    const payload: JsonRecord = {
      session_id: sessionId,
      since_revision: sinceRevision,
      ...(parsedVer
        ? {
            version: {
              ...parsedVer,
              session_id: sessionId,
              base_revision: sinceRevision,
            },
            dirty: dirty === true,
          }
        : {}),
    };
    const raw = asRecord(await this.callEnvOrAlone("xlsx/watch", payload, 65000));
    if (typeof raw?.revision === "number" && Number.isFinite(raw.revision)) {
      return raw.revision;
    }
    if (asBool(raw?.changed)) {
      return sinceRevision + 1;
    }
    return sinceRevision;
  }
}
