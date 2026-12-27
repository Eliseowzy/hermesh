// Disposable offline DemoService implementing FfiTransport in-memory using binary Protobuf,
// matching apps/android/.../DemoService.kt & iOS DemoService.swift so the entire HarmonyOS UI
// (Overview, Sessions, Streaming Markdown/Math/Shiki/Mermaid, Diff, Files, Environments, Grants,
// Pairing, Collaboration, Web Share, Session Migration, Import, and Her + Office/XLSX preview)
// can be explored without sockets or credentials.

import { create, fromBinary, toBinary } from "@bufbuild/protobuf";
import { TimestampSchema } from "@bufbuild/protobuf/wkt";
import {
  CallResponseSchema as HerProtoCallResponseSchema,
  ErrorSchema as HerProtoErrorSchema,
  NotificationSchema as HerNotificationSchema,
  OpenEventSchema,
  OpenedSchema,
  ResponseSchema as HerProtoResponseSchema,
} from "@hermesh/proto/her";
import { PairingKind, ProxyMode, RuntimeMode, ShareRole, Workspace } from "@hermesh/proto/identity";
import {
  AcceptShareInviteRequestSchema,
  AcceptShareInviteResponseSchema,
  ActivitySchema,
  AddProfileResponseSchema,
  AddProjectRequestSchema,
  AddProjectResponseSchema,
  ApproveClientPairingRequestSchema,
  ApproveClientPairingResponseSchema,
  ApproveDevicePairingRequestSchema,
  ApproveDevicePairingResponseSchema,
  ApproveMachinePairingRequestSchema,
  ApproveMachinePairingResponseSchema,
  ApproveShareRequestRequestSchema,
  ApproveShareRequestResponseSchema,
  CancelSessionMigrationRequestSchema,
  CancelSessionMigrationResponseSchema,
  ChangeShareRequestSchema,
  ChangeShareResponseSchema,
  CheckAgentsResponseSchema,
  CheckWakeRequestSchema,
  CheckWakeResponseSchema,
  ClearWakeRequestSchema,
  ClearWakeResponseSchema,
  ClientSchema,
  CompleteSigningRequestResponseSchema,
  ConfirmJoinResponseSchema,
  CreateJoinInviteResponseSchema,
  CreateMachineFolderRequestSchema,
  CreateMachineFolderResponseSchema,
  CreateShareInviteResponseSchema,
  DeclineShareRequestRequestSchema,
  DeclineShareRequestResponseSchema,
  DeleteHerWaitingRequestSchema,
  DeleteHerWaitingResponseSchema,
  DeviceSchema,
  DropShareRequestSchema,
  DropShareResponseSchema,
  EmailInviteSchema,
  EraseEverythingResponseSchema,
  EraseItemSchema,
  EraseStatusResponseSchema,
  ErasedSchema,
  FinishEraseResponseSchema,
  GetDiagnosticsResponseSchema,
  GetHerConsoleRequestSchema,
  GetHerConsoleResponseSchema,
  GetHerConversationResponseSchema,
  GetProjectPictureRequestSchema,
  GetStatusResponseSchema,
  GrantSpecSchema,
  HerCallRequestSchema,
  HerDownloadRequestSchema,
  HerDownloadResponseSchema,
  HerOpenRequestSchema,
  HerSendRequestSchema,
  HerSendResponseSchema,
  HerUploadRequestSchema,
  HerUploadResponseSchema,
  HerWaitingSchema,
  InviteForMeSchema,
  InviteShareByEmailRequestSchema,
  InviteShareByEmailResponseSchema,
  LeaveResponseSchema,
  ListClientsResponseSchema,
  ListDevicesResponseSchema,
  ListHerWaitingRequestSchema,
  ListHerWaitingResponseSchema,
  ListMachineFoldersRequestSchema,
  ListMachineReposRequestSchema,
  ListMachineReposResponseSchema,
  ListMachinesResponseSchema,
  ListPairingRequestsResponseSchema,
  ListProfilesResponseSchema,
  ListProjectPicturesRequestSchema,
  ListProjectsRequestSchema,
  ListProjectsResponseSchema,
  ListSessionsRequestSchema,
  ListSessionsResponseSchema,
  ListWakesRequestSchema,
  ListWakesResponseSchema,
  ListWorkspacesRequestSchema,
  LookupPairingRequestSchema,
  LookupPairingResponseSchema,
  MachineAckSchema,
  MachineSchema,
  MaintainProviderResponseSchema,
  MigrateSessionProgressSchema,
  MigrateSessionRequestSchema,
  MigrationPhase,
  OpenWakeLinkResponseSchema,
  PairingDetailsSchema,
  PendingShareSchema,
  PreviewShareInviteRequestSchema,
  PreviewShareInviteResponseSchema,
  ProfileSchema,
  ProjectSchema,
  PublishSessionRequestSchema,
  PublishSessionResponseSchema,
  PublishedSessionsSchema,
  QueryWorkRequestSchema,
  QueryWorkResponseSchema,
  RegisterPushResponseSchema,
  ReleaseWorkspacesRequestSchema,
  RemoveDeviceRequestSchema,
  RemoveDeviceResponseSchema,
  RemoveMachineRequestSchema,
  RemoveMachineResponseSchema,
  RemoveProjectRequestSchema,
  RemoveProjectResponseSchema,
  RenameClientRequestSchema,
  RenameClientResponseSchema,
  RenameMachineRequestSchema,
  RenameMachineResponseSchema,
  ReportActivityRequestSchema,
  ReportActivityResponseSchema,
  RequestJoinResponseSchema,
  RevokeClientRequestSchema,
  RevokeClientResponseSchema,
  RevokeShareRequestSchema,
  RevokeShareResponseSchema,
  SessionCountSchema,
  SessionPresenceSchema,
  SessionViewerSchema,
  SetAccountNameRequestSchema,
  SetAccountNameResponseSchema,
  SetAgentDefaultsRequestSchema,
  SetAgentDefaultsResponseSchema,
  SetAgentEnabledRequestSchema,
  SetAgentEnabledResponseSchema,
  SetHerAssistantModeResponseSchema,
  SetHerCommandConnectorResponseSchema,
  SetHerRequestSchema,
  SetHerResponseSchema,
  SetMCPAllowedRequestSchema,
  SetMCPAllowedResponseSchema,
  SetMachineMaxRuntimeModeRequestSchema,
  SetMachineMaxRuntimeModeResponseSchema,
  SetMachinePausedRequestSchema,
  SetMachinePausedResponseSchema,
  SetNetworkProxyRequestSchema,
  SetNetworkProxyResponseSchema,
  SetProjectGroupRequestSchema,
  SetProjectGroupResponseSchema,
  SetProjectIconRequestSchema,
  SetScreenPolicyRequestSchema,
  SetScreenPolicyResponseSchema,
  SetWakeRequestSchema,
  SetWakeResponseSchema,
  SetWorkspacePolicyRequestSchema,
  SetWorkspacePolicyResponseSchema,
  SetupRequestSchema,
  SetupResponseSchema,
  SharePersonSchema,
  ShareRequestSchema,
  ShareSchema,
  SharedSessionSchema,
  SharingSchema,
  SignInRequestSchema,
  SignInResponseSchema,
  SignOutResponseSchema,
  SwitchProfileRequestSchema,
  SwitchProfileResponseSchema,
  TestMachineAgentRequestSchema,
  TurnCountSchema,
  UpdateClientRequestSchema,
  UpdateClientResponseSchema,
  UpdateMachineRequestSchema,
  UpdateMachineResponseSchema,
  WaitJoinResponseSchema,
  WakeCheckSchema,
  WakeRingSchema,
  WakeSchema,
  WatchResponseSchema,
  WatchSessionsResponseSchema,
  WorkBucket,
  WorkDimension,
  WorkGroupSchema,
  WorkSourceSchema,
  type Client,
  type Device,
  type GetStatusResponse,
  type HerWaiting,
  type Machine,
  type PairingDetails,
  type Profile,
  type Project,
  type PublishedSessions,
  type Sharing,
  type Wake,
} from "@hermesh/proto/local";
import {
  AgentLimitsSchema,
  AgentModelSchema,
  AgentStatusSchema,
  FolderSchema,
  HerStatusSchema,
  LimitWindowSchema,
  ListFoldersResponseSchema,
  ListProjectPicturesResponseSchema,
  ListSessionModelsResponseSchema,
  ListWorkspacesResponseSchema,
  MachineDataStorageSchema,
  MachineStatusSchema,
  MachineUpdateStatusSchema,
  NetworkProxyStatusSchema,
  ProjectIconSchema,
  ProjectPictureSchema,
  ReleaseWorkspacesResponseSchema,
  RepoIdentitySchema,
  RepoSchema,
  ScreenStatusSchema,
  SessionAgentModelsSchema,
  SetProjectIconResponseSchema,
  StorageCleanupPhase,
  StorageCleanupStatusSchema,
  TestAgentResponseSchema,
  TestNetworkProxyResponseSchema,
  WorkspaceBlock,
  WorkspaceReleaseSchema,
  WorkspaceSchema,
  type StorageCleanupStatus,
  type Workspace as MachineWorkspace,
} from "@hermesh/proto/machine";
import {
  AddPublishedSessionViewerRequestSchema,
  AddPublishedSessionViewerResponseSchema,
  AnswerPublishedSessionRequestRequestSchema,
  AnswerPublishedSessionRequestResponseSchema,
  PublishMode,
  PublishedSessionSchema,
  PublishedSessionViewerSchema,
  PublishedViewerState,
  RemovePublishedSessionViewerRequestSchema,
  RemovePublishedSessionViewerResponseSchema,
  SetPublishedSessionModeRequestSchema,
  SetPublishedSessionModeResponseSchema,
  UnpublishSessionRequestSchema,
  UnpublishSessionResponseSchema,
} from "@hermesh/proto/publish";
import {
  AbortSessionMigrationResponseSchema,
  ActorKind,
  ActorSchema,
  ApprovalDecision,
  ArchiveCheckSchema,
  AttachmentRefSchema,
  BackgroundTaskStatus,
  CheckArchiveRequestSchema,
  CheckArchiveResponseSchema,
  CheckpointFileSchema,
  CheckpointSchema,
  CompatibilityStatus,
  DeleteSessionRequestSchema,
  DeleteSessionResponseSchema,
  DiffStatSchema,
  DispatchIntent,
  DispatchMessageRequestSchema,
  DispatchMessageResponseSchema,
  DownloadBlobRequestSchema,
  DownloadBlobResponseSchema,
  EnvironmentMigrationInfoSchema,
  FileContentKind,
  FileEntrySchema,
  FileNow,
  FileRefKind,
  ForkSessionRequestSchema,
  ForkSessionResponseSchema,
  GetDiffRequestSchema,
  GetDiffResponseSchema,
  GetImportJobRequestSchema,
  GetSessionRequestSchema,
  GetSessionResponseSchema,
  GitState,
  GitStatusSchema,
  ImportJobSchema,
  ImportSessionRequestSchema,
  ImportSessionResponseSchema,
  ImportSessionsRequestSchema,
  ImportSessionsResponseSchema,
  ImportState,
  ImportStatusSchema,
  ImportableFolderSchema,
  ImportableSessionSchema,
  ImportedFromSchema,
  InteractionMode,
  InterruptSessionRequestSchema,
  InterruptSessionResponseSchema,
  ListCheckpointsResponseSchema,
  ListFilesRequestSchema,
  ListFilesResponseSchema,
  ListImportableSessionsRequestSchema,
  ListImportableSessionsResponseSchema,
  ListOutboxResponseSchema,
  ListProvidersRequestSchema,
  ListProvidersResponseSchema,
  ManageQueueRequestSchema,
  ManageQueueResponseSchema,
  MarkSessionsSeenRequestSchema,
  MarkSessionsSeenResponseSchema,
  MessageProposalSchema,
  ModelCatalogEntrySchema,
  ModelSelectionSchema,
  OptionChoiceSchema,
  OptionDescriptorSchema,
  OptionDescriptorType,
  OptionValueSchema,
  PlanReviewPayloadSchema,
  ProposalStatus,
  ProviderCapabilitiesSchema,
  ProviderInstanceSchema,
  PullRequestState,
  QuestionItemSchema,
  QuestionOptionSchema,
  QuestionResolution,
  QuestionSchema,
  QueueOperation,
  ReadFileBytesRequestSchema,
  ReadFileBytesResponseSchema,
  ReadFileRequestSchema,
  ReadFileResponseSchema,
  RefreshGitStatusRequestSchema,
  RefreshGitStatusResponseSchema,
  ResolveFilesRequestSchema,
  ResolveFilesResponseSchema,
  ResolveProposalRequestSchema,
  ResolveProposalResponseSchema,
  ResolvePullRequestsRequestSchema,
  ResolvePullRequestsResponseSchema,
  ResolvedFileSchema,
  ResolvedPullRequestSchema,
  RespondRuntimeRequestRequestSchema,
  RespondRuntimeRequestResponseSchema,
  RollbackCheckpointResponseSchema,
  RunCommandEventSchema,
  RunCommandRequestSchema,
  RunSchema,
  RunStatus,
  RuntimeRequestKind,
  RuntimeRequestSchema,
  RuntimeRequestStatus,
  SearchSessionsRequestSchema,
  SearchSessionsResponseSchema,
  SessionEventSchema,
  SessionLineageSchema,
  SessionProgressSchema,
  SessionProjectionSchema,
  SessionPullRequestSchema,
  SessionSchema,
  SessionSearchHitSchema,
  SessionSearchMatchSchema,
  SessionStatus,
  SetAutoImportRequestSchema,
  SetAutoImportResponseSchema,
  SkillEntrySchema as SessionSkillEntrySchema,
  SlashCommandSchema,
  StartSessionRequestSchema,
  StartSessionResponseSchema,
  StopBackgroundTaskRequestSchema,
  StopBackgroundTaskResponseSchema,
  StopImportJobRequestSchema,
  SubscribeSessionRequestSchema,
  SyncMigrationIgnoredFilesRequestSchema,
  SyncMigrationIgnoredFilesResponseSchema,
  SyncedIgnoredFileSchema,
  TurnItemKind,
  TurnItemSchema,
  UpdateProposalRequestSchema,
  UpdateProposalResponseSchema,
  UpdateSessionRequestSchema,
  UpdateSessionResponseSchema,
  UploadBlobRequestSchema,
  UploadBlobResponseSchema,
  UserInputPayloadSchema,
  type ImportJob,
  type MessageProposal,
  type ProviderInstance,
  type Question,
  type Run,
  type Session,
  type SessionEvent,
  type SessionProjection,
} from "@hermesh/proto/session";
import { SESSION_SERVICE_PREFIX, type FfiTransport } from "./localApi.ts";
import { base64Decode, bytesToHex, sha256 } from "./sha256.ts";
import { L, currentLanguage, type SupportedLanguage } from "./strings.ts";

function ts(unixSec: number) {
  return create(TimestampSchema, { seconds: BigInt(Math.floor(unixSec)), nanos: 0 });
}

function nowSec(): number {
  return Math.floor(Date.now() / 1000);
}

function isoSec(unixSec: number): string {
  return new Date(unixSec * 1000).toISOString();
}

const DEMO_RECLAIMABLE_BYTES = 4_200_000_000n;

// Valid 4-band 160x96 PNG used for Office page previews and project icon pictures.
const DEMO_OFFICE_PNG_BASE64 =
  "iVBORw0KGgoAAAANSUhEUgAAAKAAAABgCAIAAAAVRe7OAAAA+ElEQVR42u3RMQ0AIAwAMJyghOCGhwcVmEEMkoYD3j1N6qClzkjR704Rp+UYK0URLFiwYMGCBQsWLFiwYMGCBQsWLFiwYMGCBQsWLFiwYMGCBQsWLFiwYMGCBQsWLFiwYMGCBQsWLFiwYMGCBQsWLFiwYMGCBQsWLFiwYMGCBQsWLFiwYMGCBQsWLFiwYMGCBQsWLFiwYMGCBQsWLFiwYMGCBQsWLFiwYMGCBQsWLFiwYMGCBQsWLFiwYMGCBQsWLFiwYMGCBQsWLFiwYMGCBQsWLFiwYMGCBQsWLFiwYMGCBQsWLFiwYMGCBQsW/PMAyCy8+2BYNjoAAAAASUVORK5CYII=";

const DEMO_WELCOME_REPLY = `I've updated the welcome page and verified everything passes!

### Summary of Changes

| File | Role | Status |
| :--- | :---: | ---: |
| \`src/welcome.ts\` | Greeting banner & math layout | Updated |
| \`src/welcome.test.ts\` | Unit tests for greeting banner | Passed |

\`\`\`typescript
export function renderGreeting(name: string): string {
  const clean = name.trim() || "HarmonyOS";
  return \`Hello, \${clean}! Welcome to Hermesh.\`;
}
\`\`\`

> [!TIP]
> Gaussian latency distribution remains bounded by $\\sigma \\le 12\\text{ ms}$ across direct P2P links:

$$\\int_{-\\infty}^{\\infty} e^{-x^2} \\, dx = \\sqrt{\\pi}$$

\`\`\`mermaid
flowchart LR
  Phone["HarmonyOS Phone"] -->|"QUIC + Noise E2EE"| Mac["Mac mini"]
  Mac -->|"Worktree"| Agent["Codex / Claude"]
\`\`\`

You can run the test suite directly:

\`\`\`bash
$ npm test
\`\`\`
`;

const DEMO_DIFF = `diff --git a/src/welcome.ts b/src/welcome.ts
index 3b18e51..91f4c2a 100644
--- a/src/welcome.ts
+++ b/src/welcome.ts
@@ -1,4 +1,6 @@
-export function renderGreeting(): string {
-  return "TODO";
+export function renderGreeting(name: string = "HarmonyOS"): string {
+  const clean = name.trim() || "HarmonyOS";
+  return \`Hello, \${clean}! Welcome to Hermesh.\`;
 }
`;

const DEMO_WORKSPACE_FILES: Record<string, string> = {
  "README.md": "# Hello World\n\nSample Hermesh workspace running on **HarmonyOS NEXT**.\n",
  "package.json": '{\n  "name": "hello-world",\n  "version": "1.0.0",\n  "scripts": {\n    "test": "node --test"\n  }\n}\n',
  "src/welcome.ts":
    'export function renderGreeting(name: string = "HarmonyOS"): string {\n  const clean = name.trim() || "HarmonyOS";\n  return `Hello, ${clean}! Welcome to Hermesh.`;\n}\n',
  "src/welcome.test.ts":
    'import assert from "node:assert/strict";\nimport { renderGreeting } from "./welcome.ts";\n\nassert.equal(renderGreeting("HarmonyOS"), "Hello, HarmonyOS! Welcome to Hermesh.");\n',
};

interface DemoLocaleStrings {
  herUserSeed: string;
  herAssistantSeed: string;
  herAutoReply: (prompt: string) => string;
  herMemoryText: string;
  routineMorningName: string;
  routineMorningWhen: string;
  routineMorningPrompt: string;
  routineMorningReport: string;
  routineMorningQuietNote: string;
  routineAuditName: string;
  routineAuditWhen: string;
  routineAuditPrompt: string;
  routineAuditReport: string;
  skillReleaseNotesDesc: string;
  skillXlsxAnalystDesc: string;
  skillCreatorDesc: string;
  demoTaskTitle: string;
  demoTaskPrompt: string;
  demoTaskSummary: string;
}

const DEMO_LOCALE_COPY: Record<SupportedLanguage, DemoLocaleStrings> = {
  en: {
    herUserSeed: "Check my Mac mini build status and prepare today's release notes.",
    herAssistantSeed:
      "All 42 checks on **Mac mini** are green. I drafted `release-notes.md` and `metrics.xlsx` in your deliverables folder.",
    herAutoReply: (prompt) =>
      `Got it — I processed "${prompt}" on **Mac mini** and updated your summary.`,
    herMemoryText:
      "# Project Memory\n\n- Primary mobile target: **HarmonyOS NEXT** (ArkTS + binary Protobuf)\n- Preferred test runner: `node --test`\n",
    routineMorningName: "Morning PR Digest",
    routineMorningWhen: "Weekdays at 09:00",
    routineMorningPrompt: "Summarize open pull requests and failing checks across hello-world.",
    routineMorningReport: "2 PRs ready to merge; all CI suites green on Mac mini.",
    routineMorningQuietNote: "No new pull requests overnight.",
    routineAuditName: "Weekly Dependency Audit",
    routineAuditWhen: "Mondays at 10:00",
    routineAuditPrompt: "Check outdated packages and security advisories.",
    routineAuditReport: "0 vulnerabilities found across workspace packages.",
    skillReleaseNotesDesc: "Turns commits between two tags into structured release notes.",
    skillXlsxAnalystDesc: "Builds and audits formulas, charts, and pivot summaries in .xlsx workbooks.",
    skillCreatorDesc: "Creates and evaluates custom skills using reproducible test cases.",
    demoTaskTitle: "Add dark mode toggle and run unit tests",
    demoTaskPrompt: "Add a dark mode toggle to the welcome banner and run the unit test suite.",
    demoTaskSummary:
      "Added `toggleThemeMode` to `src/welcome.ts` with persistent theme preference and ran `npm test` — all 12 unit tests passed!",
  },
  "zh-Hans": {
    herUserSeed: "检查我 Mac mini 的构建状态，并准备今天的发布说明。",
    herAssistantSeed:
      "**Mac mini** 上的 42 项检查全部通过。我已在交付物文件夹中起草好 `release-notes.md` 和 `metrics.xlsx`。",
    herAutoReply: (prompt) =>
      `收到——我已在 **Mac mini** 上处理了「${prompt}」，并更新了你的摘要。`,
    herMemoryText:
      "# 项目记忆\n\n- 主要移动端目标：**HarmonyOS NEXT**（ArkTS + 二进制 Protobuf）\n- 首选测试运行器：`node --test`\n",
    routineMorningName: "每日早间 PR 摘要",
    routineMorningWhen: "工作日 09:00",
    routineMorningPrompt: "汇总 hello-world 中待合并的 Pull Request 与失败的检查项。",
    routineMorningReport: "2 个 PR 已就绪可合并；Mac mini 上所有 CI 测试全部通过。",
    routineMorningQuietNote: "夜间无新增 Pull Request。",
    routineAuditName: "每周依赖安全巡检",
    routineAuditWhen: "每周一 10:00",
    routineAuditPrompt: "检查过期依赖包与安全公告。",
    routineAuditReport: "工作区所有软件包均未发现安全漏洞（0 个漏洞）。",
    skillReleaseNotesDesc: "将两个标签之间的提交整理为结构化的发布说明。",
    skillXlsxAnalystDesc: "在 .xlsx 工作簿中构建并校验公式、图表与透视汇总。",
    skillCreatorDesc: "使用可复现的测试用例创建并评估自定义技能。",
    demoTaskTitle: "添加深色模式切换并运行单元测试",
    demoTaskPrompt: "为欢迎横幅添加深色模式切换开关，并运行单元测试套件。",
    demoTaskSummary:
      "已在 `src/welcome.ts` 中添加 `toggleThemeMode` 深色模式切换与主题持久化，并运行 `npm test`——全部 12 项断言均已通过！",
  },
  ja: {
    herUserSeed: "Mac mini のビルド状況を確認して、今日のリリースノートを準備して。",
    herAssistantSeed:
      "**Mac mini** の全 42 件のチェックが正常に通過しました。成果物フォルダに `release-notes.md` と `metrics.xlsx` を作成しました。",
    herAutoReply: (prompt) =>
      `了解しました — **Mac mini** で「${prompt}」を処理し、サマリーを更新しました。`,
    herMemoryText:
      "# プロジェクトメモリ\n\n- 主なモバイルターゲット: **HarmonyOS NEXT**（ArkTS + バイナリ Protobuf）\n- 優先テストランナー: `node --test`\n",
    routineMorningName: "朝の PR ダイジェスト",
    routineMorningWhen: "平日 09:00",
    routineMorningPrompt: "hello-world の未マージ PR と失敗しているチェックを要約する。",
    routineMorningReport: "2 件の PR がマージ可能。Mac mini の全 CI スイートがグリーンです。",
    routineMorningQuietNote: "夜間の新規プルリクエストはありませんでした。",
    routineAuditName: "週次依存関係監査",
    routineAuditWhen: "毎週月曜 10:00",
    routineAuditPrompt: "古いパッケージとセキュリティ勧告を確認する。",
    routineAuditReport: "ワークスペースのパッケージに脆弱性は見つかりませんでした（0 件）。",
    skillReleaseNotesDesc: "2 つのタグ間のコミットを構造化されたリリースノートに変換します。",
    skillXlsxAnalystDesc: ".xlsx ブック内の数式、グラフ、ピボット集計を作成・監査します。",
    skillCreatorDesc: "再現可能なテストケースを用いてカスタムスキルを作成・評価します。",
    demoTaskTitle: "ダークモード切替を追加して単体テストを実行",
    demoTaskPrompt: "ウェルカムバナーにダークモード切替トグルを追加し、単体テストを実行してください。",
    demoTaskSummary:
      "`src/welcome.ts` に `toggleThemeMode` を追加し、`npm test` を実行しました — 全 12 件の単体テストに合格しました！",
  },
  ko: {
    herUserSeed: "Mac mini 빌드 상태를 확인하고 오늘 릴리스 노트를 준비해 줘.",
    herAssistantSeed:
      "**Mac mini**의 42개 검사가 모두 통과했습니다. 결과물 폴더에 `release-notes.md`와 `metrics.xlsx` 초안을 작성했습니다.",
    herAutoReply: (prompt) =>
      `알겠습니다 — **Mac mini**에서 "${prompt}" 요청을 처리하고 요약을 업데이트했습니다.`,
    herMemoryText:
      "# 프로젝트 메모리\n\n- 기본 모바일 타겟: **HarmonyOS NEXT** (ArkTS + 바이너리 Protobuf)\n- 기본 테스트 러너: `node --test`\n",
    routineMorningName: "아침 PR 요약",
    routineMorningWhen: "평일 09:00",
    routineMorningPrompt: "hello-world의 열려 있는 PR과 실패한 검사를 요약합니다.",
    routineMorningReport: "병합 준비된 PR 2건, Mac mini의 모든 CI 스위트 정상 통과.",
    routineMorningQuietNote: "밤사이 새로운 풀 리퀘스트가 없습니다.",
    routineAuditName: "주간 의존성 보안 점검",
    routineAuditWhen: "매주 월요일 10:00",
    routineAuditPrompt: "오래된 패키지와 보안 권고 사항을 점검합니다.",
    routineAuditReport: "워크스페이스 패키지에서 발견된 취약점 0건.",
    skillReleaseNotesDesc: "두 태그 사이의 커밋을 구조화된 릴리스 노트로 변환합니다.",
    skillXlsxAnalystDesc: ".xlsx 통합 문서에서 수식, 차트 및 피벗 요약을 작성하고 검수합니다.",
    skillCreatorDesc: "재현 가능한 테스트 케이스로 커스텀 스킬을 만들고 평가합니다.",
    demoTaskTitle: "다크 모드 토글 추가 및 단위 테스트 실행",
    demoTaskPrompt: "환영 배너에 다크 모드 전환 토글을 추가하고 단위 테스트를 실행하세요.",
    demoTaskSummary:
      "`src/welcome.ts`에 `toggleThemeMode`를 추가하고 `npm test`를 실행했습니다 — 12개 단위 테스트 모두 통과했습니다!",
  },
  de: {
    herUserSeed: "Prüfe den Build-Status meines Mac mini und bereite die heutigen Release Notes vor.",
    herAssistantSeed:
      "Alle 42 Prüfungen auf dem **Mac mini** sind grün. Ich habe `release-notes.md` und `metrics.xlsx` in deinem Ergebnisordner erstellt.",
    herAutoReply: (prompt) =>
      `Verstanden — ich habe „${prompt}“ auf dem **Mac mini** verarbeitet und deine Zusammenfassung aktualisiert.`,
    herMemoryText:
      "# Projektspeicher\n\n- Primäres Mobilziel: **HarmonyOS NEXT** (ArkTS + binäres Protobuf)\n- Bevorzugter Test-Runner: `node --test`\n",
    routineMorningName: "Morgendliche PR-Übersicht",
    routineMorningWhen: "Werktags um 09:00",
    routineMorningPrompt: "Offene Pull Requests und fehlgeschlagene Checks in hello-world zusammenfassen.",
    routineMorningReport: "2 PRs bereit zum Mergen; alle CI-Suiten auf dem Mac mini sind grün.",
    routineMorningQuietNote: "Keine neuen Pull Requests über Nacht.",
    routineAuditName: "Wöchentliche Abhängigkeitsprüfung",
    routineAuditWhen: "Montags um 10:00",
    routineAuditPrompt: "Veraltete Pakete und Sicherheitshinweise prüfen.",
    routineAuditReport: "0 Sicherheitslücken in allen Workspace-Paketen gefunden.",
    skillReleaseNotesDesc: "Verwandelt Commits zwischen zwei Tags in strukturierte Release Notes.",
    skillXlsxAnalystDesc: "Erstellt und prüft Formeln, Diagramme und Pivot-Auswertungen in .xlsx-Arbeitsmappen.",
    skillCreatorDesc: "Erstellt und bewertet eigene Skills anhand reproduzierbarer Testfälle.",
    demoTaskTitle: "Dark-Mode-Schalter hinzufügen und Unit-Tests ausführen",
    demoTaskPrompt: "Füge dem Willkommensbanner einen Dark-Mode-Schalter hinzu und führe die Unit-Tests aus.",
    demoTaskSummary:
      "`toggleThemeMode` in `src/welcome.ts` ergänzt und `npm test` ausgeführt — alle 12 Unit-Tests bestanden!",
  },
};

function demoLocale(): DemoLocaleStrings {
  return DEMO_LOCALE_COPY[currentLanguage()] ?? DEMO_LOCALE_COPY.en;
}

function escapeTemplateLiteral(raw: string): string {
  return raw.replace(/\\/g, "\\\\").replace(/`/g, "\\`").replace(/\$\{/g, "\\${");
}

function buildWelcomeFileWithGreeting(greeting: string): string {
  const safe = escapeTemplateLiteral(greeting.trim() || "Hello, world!");
  return `export function renderGreeting(name: string = "HarmonyOS"): string {\n  const clean = name.trim() || "HarmonyOS";\n  return \`${safe} (\${clean})\`;\n}\n`;
}

function buildWelcomeDiffWithGreeting(greeting: string): string {
  const safe = escapeTemplateLiteral(greeting.trim() || "Hello, world!");
  return `diff --git a/src/welcome.ts b/src/welcome.ts
index 3b18e51..91f4c2a 100644
--- a/src/welcome.ts
+++ b/src/welcome.ts
@@ -1,4 +1,6 @@
-export function renderGreeting(): string {
-  return "TODO";
+export function renderGreeting(name: string = "HarmonyOS"): string {
+  const clean = name.trim() || "HarmonyOS";
+  return \`${safe} (\${clean})\`;
 }
`;
}

const DEMO_DARK_MODE_DIFF = `diff --git a/src/welcome.ts b/src/welcome.ts
index 91f4c2a..c84e19b 100644
--- a/src/welcome.ts
+++ b/src/welcome.ts
@@ -1,4 +1,11 @@
+export type ThemeMode = "light" | "dark";
+
+export function toggleThemeMode(current: ThemeMode): ThemeMode {
+  return current === "dark" ? "light" : "dark";
+}
+
 export function renderGreeting(name: string = "HarmonyOS"): string {
   const clean = name.trim() || "HarmonyOS";
   return \`Hello, \${clean}! Welcome to Hermesh.\`;
 }
`;

function makeReasoningDescriptor(choices: readonly string[], defaultChoice: string = "medium") {
  return create(OptionDescriptorSchema, {
    id: "reasoning_effort",
    label: "Reasoning Effort",
    description: "Controls how deeply the model thinks before acting",
    type: OptionDescriptorType.SELECT,
    role: "reasoning",
    currentValue: create(OptionValueSchema, { kind: { case: "stringValue", value: defaultChoice } }),
    choices: choices.map((c) =>
      create(OptionChoiceSchema, {
        id: c,
        label: c.charAt(0).toUpperCase() + c.slice(1),
        isDefault: c === defaultChoice,
      }),
    ),
  });
}

function buildProviderCatalog(withHer: boolean = false): ProviderInstance[] {
  const fullCaps = create(ProviderCapabilitiesSchema, {
    inSessionModelSwitch: true,
    inSessionOptionSwitch: true,
    inSessionModeSwitch: true,
    midTurnSteer: true,
    liveApproval: true,
    liveUserInput: true,
    nativeResume: true,
    nativeFork: true,
    conversationRollback: true,
    supportsImages: true,
    supportsFiles: true,
    reportsContextWindow: true,
    supportedRuntimeModes: [
      RuntimeMode.SUPERVISED,
      RuntimeMode.AUTO_EDITS,
      RuntimeMode.AUTO,
      RuntimeMode.FULL_ACCESS,
    ],
  });

  return [
    create(ProviderInstanceSchema, {
      instanceId: "claude",
      driver: "claude",
      displayName: "Claude Code",
      enabled: true,
      installed: true,
      authenticated: true,
      authLabel: "Claude Max",
      version: "1.0.24",
      compatibility: CompatibilityStatus.SUPPORTED,
      capabilities: fullCaps,
      slashCommands: [
        create(SlashCommandSchema, { name: "compact", description: "Compact conversation context" }),
        create(SlashCommandSchema, { name: "review", description: "Review workspace diff" }),
      ],
      skills: [
        create(SessionSkillEntrySchema, {
          name: "release-notes",
          description: "Draft structured release notes from commits",
          path: "~/.claude/skills/release-notes/SKILL.md",
          userInvocable: true,
        }),
      ],
      models: [
        create(ModelCatalogEntrySchema, {
          slug: "claude-sonnet-4-5",
          name: "Claude Sonnet 4.5",
          shortName: "Sonnet 4.5",
          isDefault: true,
          optionDescriptors: [makeReasoningDescriptor(["low", "medium", "high"], "medium")],
        }),
        create(ModelCatalogEntrySchema, {
          slug: "claude-opus-4-5",
          name: "Claude Opus 4.5",
          shortName: "Opus 4.5",
          badge: "Max",
          optionDescriptors: [makeReasoningDescriptor(["low", "medium", "high", "max"], "high")],
        }),
        create(ModelCatalogEntrySchema, {
          slug: "claude-haiku-4-5",
          name: "Claude Haiku 4.5",
          shortName: "Haiku 4.5",
        }),
      ],
    }),
    create(ProviderInstanceSchema, {
      instanceId: "codex",
      driver: "codex",
      displayName: "Codex",
      enabled: true,
      installed: true,
      authenticated: true,
      authLabel: "ChatGPT Pro",
      version: "0.42.0",
      compatibility: CompatibilityStatus.SUPPORTED,
      capabilities: fullCaps,
      slashCommands: [
        create(SlashCommandSchema, { name: "compact", description: "Summarize conversation context" }),
      ],
      models: [
        create(ModelCatalogEntrySchema, {
          slug: "gpt-5-codex",
          name: "GPT-5 Codex",
          shortName: "GPT-5 Codex",
          isDefault: true,
          optionDescriptors: [makeReasoningDescriptor(["low", "medium", "high", "xhigh"], "medium")],
        }),
        create(ModelCatalogEntrySchema, {
          slug: "gpt-5.4",
          name: "GPT-5.4",
          shortName: "GPT-5.4",
          optionDescriptors: [makeReasoningDescriptor(["low", "medium", "high", "xhigh"], "high")],
        }),
      ],
    }),
    create(ProviderInstanceSchema, {
      instanceId: "antigravity",
      driver: "antigravity",
      displayName: "Antigravity",
      enabled: true,
      installed: true,
      authenticated: true,
      authLabel: "Google AI Pro",
      version: "1.8.0",
      compatibility: CompatibilityStatus.SUPPORTED,
      capabilities: fullCaps,
      models: [
        create(ModelCatalogEntrySchema, {
          slug: "gemini-2.5-pro",
          name: "Gemini 2.5 Pro",
          shortName: "2.5 Pro",
          isDefault: true,
          optionDescriptors: [makeReasoningDescriptor(["low", "medium", "high"], "high")],
        }),
        create(ModelCatalogEntrySchema, {
          slug: "gemini-2.5-flash",
          name: "Gemini 2.5 Flash",
          shortName: "2.5 Flash",
          optionDescriptors: [makeReasoningDescriptor(["low", "medium", "high"], "medium")],
        }),
      ],
    }),
    ...(withHer
      ? [
          create(ProviderInstanceSchema, {
            instanceId: "her",
            driver: "her",
            displayName: "Her",
            enabled: true,
            installed: true,
            authenticated: true,
            authLabel: "Her",
            version: "1.0.0",
            compatibility: CompatibilityStatus.SUPPORTED,
            capabilities: fullCaps,
            models: [
              create(ModelCatalogEntrySchema, {
                slug: "anthropic/claude-sonnet-4-5",
                name: "Claude Sonnet 4.5",
                shortName: "Sonnet 4.5",
                isDefault: true,
                optionDescriptors: [makeReasoningDescriptor(["low", "medium", "high"], "medium")],
              }),
              create(ModelCatalogEntrySchema, {
                slug: "openai/gpt-5.4",
                name: "GPT-5.4",
                shortName: "GPT-5.4",
                optionDescriptors: [makeReasoningDescriptor(["low", "medium", "high", "xhigh"], "high")],
              }),
            ],
          }),
        ]
      : []),
  ];
}

export interface DemoController {
  transport: FfiTransport;
  runDemoTask(): string;
  stop(): void;
}

export function createDemoController(): DemoController {
  let nextStreamId = 1;
  let workVersion = 1n;
  const timers = new Set<ReturnType<typeof setTimeout>>();
  const watchers = new Map<number, (frame: ArrayBuffer) => void>();
  const sessionWatchers = new Map<number, (frame: ArrayBuffer) => void>();
  const sessionFollowers = new Map<number, { sessionId: string; send: (frame: ArrayBuffer) => void }>();
  const herStreams = new Map<number, { connectionId: string; send: (frame: ArrayBuffer) => void }>();
  const cancelledMigrations = new Set<string>();

  const now = nowSec();
  let currentEraseId = "";
  let customAccountName = "";
  const workspaceFiles: Record<string, string> = { ...DEMO_WORKSPACE_FILES };
  const sessionDiffs = new Map<string, string>();
  let activity = create(ActivitySchema, { on: true, inUseElsewhere: false, alerts: true });

  const status: GetStatusResponse = create(GetStatusResponseSchema, {
    initialized: true,
    ownerId: "demo-owner",
    relayUrl: "https://relay.hermesh.io",
    relayConnected: true,
    hosted: true,
    account: L("Demo Workspace"),
    version: "1.0.0",
    deviceKeyId: "demo-harmony",
    mcpAllowed: true,
    abilities: ["session_quotes", "session_migration", "session_publish", "sharing"],
  });

  const profiles: Profile[] = [
    create(ProfileSchema, {
      id: "default",
      ownerId: status.ownerId,
      relayUrl: status.relayUrl,
      account: status.account,
      current: true,
      signedOut: false,
    }),
  ];

  const makeLimits = (agent: string) =>
    create(AgentLimitsSchema, {
      observedAt: ts(now - 120),
      plan: agent === "claude" ? "max" : "pro",
      windows:
        agent === "claude"
          ? [
              create(LimitWindowSchema, { minutes: 300, usedPercent: 82, resetsAt: ts(now + 140 * 60) }),
              create(LimitWindowSchema, { minutes: 10080, usedPercent: 41, resetsAt: ts(now + 3 * 86400) }),
            ]
          : agent === "codex"
            ? [create(LimitWindowSchema, { minutes: 10080, usedPercent: 61, resetsAt: ts(now + 2 * 86400) })]
            : [create(LimitWindowSchema, { minutes: 1440, usedPercent: 28, resetsAt: ts(now + 18 * 3600) })],
    });

  const makeMachine = (id: string, name: string, platform: string, withHer: boolean): Machine =>
    create(MachineSchema, {
      machineId: id,
      machineName: name,
      online: true,
      version: "1.0.0",
      lastSeen: ts(now),
      deviceKind: platform.startsWith("darwin") ? "mac_mini" : "linux",
      deviceModel: name,
      her: withHer
        ? create(HerStatusSchema, {
            enabled: true,
            running: true,
            version: "1.0.0",
            modelReady: true,
            data: true,
            mesh: true,
          })
        : undefined,
      status: create(MachineStatusSchema, {
        name,
        platform,
        version: "1.0.0",
        maxSessions: 4,
        maxRuntimeMode: RuntimeMode.FULL_ACCESS,
        abilities: ["session_quotes", "session_migration", "git"],
        methods: [
          "ListWorkspaces",
          "ReleaseWorkspaces",
          "ListRepos",
          "ListFolders",
          "TestAgent",
          "TestNetworkProxy",
          "ListProjectPictures",
          "GetProjectPicture",
          "SetProjectIcon",
        ],
        diskFreeBytes: BigInt(64) * BigInt(1024 * 1024 * 1024),
        update: create(MachineUpdateStatusSchema, { supported: true }),
        her: withHer
          ? create(HerStatusSchema, {
              enabled: true,
              running: true,
              version: "1.0.0",
              modelReady: true,
              data: true,
              mesh: true,
            })
          : create(HerStatusSchema, {}),
        screen: create(ScreenStatusSchema, {
          available: true,
          way: platform.startsWith("darwin") ? "darwin" : "x11",
          canControl: true,
        }),
        agents: [
          create(AgentStatusSchema, {
            name: "claude",
            available: true,
            loggedIn: true,
            version: "1.0.24",
            models: [
              create(AgentModelSchema, {
                id: "claude-sonnet-4-5",
                name: "Claude Sonnet 4.5",
                efforts: ["low", "medium", "high"],
              }),
              create(AgentModelSchema, {
                id: "claude-opus-4-5",
                name: "Claude Opus 4.5",
                efforts: ["low", "medium", "high", "max"],
              }),
            ],
            limits: id === "demo-mac" ? makeLimits("claude") : undefined,
          }),
          create(AgentStatusSchema, {
            name: "codex",
            available: true,
            loggedIn: true,
            version: "0.42.0",
            models: [
              create(AgentModelSchema, {
                id: "gpt-5-codex",
                name: "GPT-5 Codex",
                efforts: ["low", "medium", "high", "xhigh"],
              }),
              create(AgentModelSchema, {
                id: "gpt-5.4",
                name: "GPT-5.4",
                efforts: ["low", "medium", "high", "xhigh"],
              }),
            ],
            limits: id === "demo-mac" ? makeLimits("codex") : undefined,
          }),
          create(AgentStatusSchema, {
            name: "antigravity",
            available: true,
            loggedIn: true,
            version: "1.8.0",
            models: [
              create(AgentModelSchema, {
                id: "gemini-2.5-pro",
                name: "Gemini 2.5 Pro",
                efforts: ["low", "medium", "high"],
              }),
              create(AgentModelSchema, {
                id: "gemini-2.5-flash",
                name: "Gemini 2.5 Flash",
                efforts: ["low", "medium", "high"],
              }),
            ],
            limits: id === "demo-mac" ? makeLimits("antigravity") : undefined,
          }),
        ],
      }),
    });

  const machines: Machine[] = [
    makeMachine("demo-mac", "Mac mini", "darwin/arm64", true),
    makeMachine("demo-linux", "Linux Studio", "linux/amd64", false),
  ];

  const devices: Device[] = [
    create(DeviceSchema, {
      keyId: "demo-harmony",
      label: "HUAWEI Mate",
      platform: "harmonyos",
      thisDevice: true,
    }),
    create(DeviceSchema, {
      keyId: "demo-mac-owner",
      label: "MacBook Pro",
      platform: "macos",
      thisDevice: false,
      machineId: "demo-mac",
      machineOnline: true,
    }),
  ];

  const projects: Project[] = machines.map((m) =>
    create(ProjectSchema, {
      machineId: m.machineId,
      projectId: "hello-world",
      path: "/Demo/Projects/hello-world",
      repo: true,
      repoIdentity: create(RepoIdentitySchema, { canonicalRemote: "github.com/demo/hello-world" }),
      defaultBaseRef: "main",
      workspace: Workspace.WORKTREE,
      agents: ["claude", "codex", "antigravity"],
      description: L("A sample project for exploring Hermesh"),
    }),
  );

  const customFolders = new Map<string, Array<{ name: string; repo: boolean }>>();

  const clients: Client[] = [
    create(ClientSchema, {
      clientId: "demo-client",
      grantId: "demo-grant",
      label: "ChatGPT",
      online: true,
      grantVersion: 1n,
      expiresAt: ts(now + 30 * 86400),
      spec: create(GrantSpecSchema, {
        label: "ChatGPT",
        machineIds: ["*"],
        projectIds: ["*"],
        agents: ["*"],
        ttlDays: 30,
      }),
    }),
  ];

  const wakes: Wake[] = [
    create(WakeSchema, {
      clientId: "demo-client",
      name: "default",
      url: "https://hooks.example.com/hermesh/wake",
      state: "on",
      lastRingAt: ts(now - 600),
      lastStatus: 200,
      recent: [
        create(WakeRingSchema, {
          at: ts(now - 600),
          check: true,
          status: 200,
        }),
      ],
    }),
  ];

  const pairings: PairingDetails[] = [
    create(PairingDetailsSchema, {
      kind: PairingKind.CLIENT,
      code: "482913",
      verificationCode: "7H4K-9M2P-3X8Q",
      subjectId: "demo-claude-desktop",
      confirmed: true,
      label: "Claude",
      platform: "macos",
      expiresAt: ts(now + 86400),
    }),
  ];

  const sampleQuestion: Question = create(QuestionSchema, {
    questionId: "demo-question",
    turn: 1,
    askedAt: ts(now - 90),
    items: [
      create(QuestionItemSchema, {
        id: "greeting",
        header: L("Greeting"),
        text: L("Which greeting should the sample app show?"),
        options: [
          create(QuestionOptionSchema, { label: "Hello, world!" }),
          create(QuestionOptionSchema, { label: "Welcome aboard!" }),
        ],
        allowOther: true,
      }),
    ],
  });

  const sessions: Session[] = [
    create(SessionSchema, {
      sessionId: "demo-question-session",
      title: L("Choose a greeting"),
      machineId: "demo-mac",
      projectId: "hello-world",
      agent: "codex",
      createdBy: "demo-client",
      status: SessionStatus.WAITING_INPUT,
      pendingRequestId: "demo-question",
      activeRunId: "r1",
      modelSelection: create(ModelSelectionSchema, { instanceId: "codex", model: "gpt-5-codex" }),
      runtimeMode: RuntimeMode.AUTO,
      maxRuntimeMode: RuntimeMode.FULL_ACCESS,
      createdAt: ts(now - 240),
      updatedAt: ts(now - 60),
      branch: "hermesh/welcome",
      workspace: Workspace.WORKTREE,
      progress: create(SessionProgressSchema, {
        turnCount: 0,
        lastEventSeq: 3n,
        pendingQuestion: sampleQuestion,
      }),
    }),
    create(SessionSchema, {
      sessionId: "demo-finished-session",
      title: L("Add a welcome page"),
      machineId: "demo-linux",
      projectId: "hello-world",
      agent: "claude",
      createdBy: "owner",
      status: SessionStatus.IDLE,
      modelSelection: create(ModelSelectionSchema, { instanceId: "claude", model: "claude-sonnet-4-5" }),
      runtimeMode: RuntimeMode.AUTO,
      maxRuntimeMode: RuntimeMode.FULL_ACCESS,
      createdAt: ts(now - 1800),
      updatedAt: ts(now - 300),
      branch: "hermesh/welcome-page",
      workspace: Workspace.WORKTREE,
      gitStatus: create(GitStatusSchema, {
        state: GitState.PUSHED,
        branch: "hermesh/welcome-page",
        targetRef: "origin/hermesh/welcome-page",
        commitsAhead: 1,
        headCommit: "91f4c2a",
        headSubject: "feat: add welcome greeting banner",
        repoUrl: "https://github.com/demo/hello-world",
        prUrl: "https://github.com/demo/hello-world/pull/42",
        prNumber: 42,
        prState: PullRequestState.OPEN,
        prTitle: "feat: add welcome greeting banner",
        pullRequests: [
          create(SessionPullRequestSchema, {
            url: "https://github.com/demo/hello-world/pull/42",
            number: 42,
            state: PullRequestState.OPEN,
            title: "feat: add welcome greeting banner",
            baseRef: "main",
            headRef: "hermesh/welcome-page",
            repoUrl: "https://github.com/demo/hello-world",
          }),
        ],
      }),
      progress: create(SessionProgressSchema, {
        turnCount: 1,
        lastEventSeq: 4n,
        diffStat: create(DiffStatSchema, { filesChanged: 2, insertions: 14, deletions: 2 }),
      }),
    }),
  ];

  const projections = new Map<string, SessionProjection>();

  projections.set(
    "demo-question-session",
    create(SessionProjectionSchema, {
      session: sessions[0],
      runs: [
        create(RunSchema, {
          runId: "r1",
          sessionId: "demo-question-session",
          ordinal: 1,
          status: RunStatus.WAITING_REQUEST,
          author: create(ActorSchema, { kind: ActorKind.EXTERNAL_AGENT, id: "demo-client" }),
          createdAt: ts(now - 180),
          startedAt: ts(now - 180),
        }),
      ],
      items: [
        create(TurnItemSchema, {
          itemId: "it-q-1",
          sessionId: "demo-question-session",
          runId: "r1",
          seq: 1n,
          kind: TurnItemKind.USER_MESSAGE,
          status: "completed",
          actor: create(ActorSchema, { kind: ActorKind.EXTERNAL_AGENT, id: "demo-client" }),
          text: L("Build a welcome page for our sample project. Ask me which greeting to use."),
          createdAt: ts(now - 180),
          updatedAt: ts(now - 180),
        }),
        create(TurnItemSchema, {
          itemId: "it-q-2",
          sessionId: "demo-question-session",
          runId: "r1",
          seq: 2n,
          kind: TurnItemKind.ASSISTANT_MESSAGE,
          status: "completed",
          text: L("I’ve checked the sample project. Choose a greeting below, and I’ll update the page and run its tests."),
          createdAt: ts(now - 120),
          updatedAt: ts(now - 120),
        }),
        create(TurnItemSchema, {
          itemId: "it-q-3",
          sessionId: "demo-question-session",
          runId: "r1",
          seq: 3n,
          kind: TurnItemKind.RUNTIME_REQUEST,
          status: "completed",
          requestId: "demo-question",
          createdAt: ts(now - 90),
          updatedAt: ts(now - 90),
        }),
      ],
      requests: [
        create(RuntimeRequestSchema, {
          requestId: "demo-question",
          sessionId: "demo-question-session",
          runId: "r1",
          kind: RuntimeRequestKind.USER_INPUT,
          status: RuntimeRequestStatus.PENDING,
          createdAt: ts(now - 90),
          userInput: create(UserInputPayloadSchema, { questions: sampleQuestion.items }),
        }),
      ],
    }),
  );

  projections.set(
    "demo-finished-session",
    create(SessionProjectionSchema, {
      session: sessions[1],
      runs: [
        create(RunSchema, {
          runId: "r1",
          sessionId: "demo-finished-session",
          ordinal: 1,
          status: RunStatus.COMPLETED,
          author: create(ActorSchema, { kind: ActorKind.OWNER, id: "owner" }),
          createdAt: ts(now - 600),
          startedAt: ts(now - 600),
          completedAt: ts(now - 300),
        }),
      ],
      items: [
        create(TurnItemSchema, {
          itemId: "it-f-1",
          sessionId: "demo-finished-session",
          runId: "r1",
          seq: 1n,
          kind: TurnItemKind.USER_MESSAGE,
          status: "completed",
          actor: create(ActorSchema, { kind: ActorKind.OWNER, id: "owner" }),
          text: L("Add a welcome page and test it."),
          createdAt: ts(now - 600),
          updatedAt: ts(now - 600),
        }),
        create(TurnItemSchema, {
          itemId: "it-f-2",
          sessionId: "demo-finished-session",
          runId: "r1",
          seq: 2n,
          kind: TurnItemKind.TOOL_CALL,
          status: "completed",
          toolName: "Edit",
          command: "src/welcome.ts",
          input: '{\n  "path": "src/welcome.ts"\n}',
          output: "Updated src/welcome.ts (+3 -2)",
          diff: DEMO_DIFF,
          createdAt: ts(now - 540),
          updatedAt: ts(now - 535),
        }),
        create(TurnItemSchema, {
          itemId: "it-f-3",
          sessionId: "demo-finished-session",
          runId: "r1",
          seq: 3n,
          kind: TurnItemKind.ASSISTANT_MESSAGE,
          status: "completed",
          text: DEMO_WELCOME_REPLY,
          createdAt: ts(now - 310),
          updatedAt: ts(now - 305),
        }),
      ],
      checkpoints: [
        create(CheckpointSchema, {
          checkpointId: "cp-1",
          sessionId: "demo-finished-session",
          runId: "r1",
          runOrdinal: 1,
          createdAt: ts(now - 300),
          files: [
            create(CheckpointFileSchema, { path: "src/welcome.ts", status: "modified", additions: 3, deletions: 2 }),
            create(CheckpointFileSchema, {
              path: "src/welcome.test.ts",
              status: "added",
              additions: 11,
              deletions: 0,
            }),
          ],
        }),
      ],
    }),
  );

  // Collaboration & Web Share demo state (kept out of world.sessions so world.sessions.length === 2 initially)
  const makePerson = (ownerId: string, name: string, accountHint: string = "", provider: string = "") =>
    create(SharePersonSchema, { ownerId, name, accountHint, provider });

  const personLin = makePerson("owner-lin", "Lin Chen", "l***@example.com", "GitHub");
  const personAlex = makePerson("owner-alex", "Alex Kim", "a***@example.com", "GitHub");
  const sharedPeerSession = create(SessionSchema, {
    sessionId: "demo-shared-session",
    title: "Fix login redirect return URL",
    machineId: "demo-alex-mac",
    projectId: "hello-world",
    agent: "claude",
    createdBy: "owner-alex",
    status: SessionStatus.IDLE,
    modelSelection: create(ModelSelectionSchema, { instanceId: "claude", model: "claude-sonnet-4-5" }),
    runtimeMode: RuntimeMode.AUTO,
    maxRuntimeMode: RuntimeMode.FULL_ACCESS,
    createdAt: ts(now - 3600),
    updatedAt: ts(now - 420),
    branch: "hermesh/login-redirect",
    workspace: Workspace.WORKTREE,
    progress: create(SessionProgressSchema, {
      turnCount: 1,
      lastEventSeq: 2n,
      diffStat: create(DiffStatSchema, { filesChanged: 1, insertions: 8, deletions: 2 }),
    }),
  });

  projections.set(
    "demo-shared-session",
    create(SessionProjectionSchema, {
      session: sharedPeerSession,
      runs: [
        create(RunSchema, {
          runId: "r1",
          sessionId: "demo-shared-session",
          ordinal: 1,
          status: RunStatus.COMPLETED,
          author: create(ActorSchema, { kind: ActorKind.OWNER, id: "owner-alex", label: "Alex Kim" }),
          createdAt: ts(now - 3500),
          startedAt: ts(now - 3500),
          completedAt: ts(now - 420),
        }),
      ],
      items: [
        create(TurnItemSchema, {
          itemId: "it-sh-1",
          sessionId: "demo-shared-session",
          runId: "r1",
          seq: 1n,
          kind: TurnItemKind.USER_MESSAGE,
          status: "completed",
          actor: create(ActorSchema, { kind: ActorKind.OWNER, id: "owner-alex", label: "Alex Kim" }),
          text: "Preserve the returnTo query parameter across OAuth sign-in.",
          createdAt: ts(now - 3500),
          updatedAt: ts(now - 3500),
        }),
        create(TurnItemSchema, {
          itemId: "it-sh-2",
          sessionId: "demo-shared-session",
          runId: "r1",
          seq: 2n,
          kind: TurnItemKind.ASSISTANT_MESSAGE,
          status: "completed",
          text: "Preserved `returnTo` in session storage and validated same-origin redirect targets.",
          createdAt: ts(now - 420),
          updatedAt: ts(now - 420),
        }),
      ],
    }),
  );

  const sharing: Sharing = create(SharingSchema, {
    available: true,
    byEmail: true,
    accountName: L("Demo Workspace"),
    accountEmail: "demo@hermesh.io",
    shares: [
      create(ShareSchema, {
        shareId: "share-lin",
        machineId: "demo-linux",
        sessionId: "demo-finished-session",
        person: personLin,
        createdAt: ts(now - 86400),
        role: ShareRole.COLLABORATOR,
        version: 1n,
      }),
    ],
    requests: [
      create(ShareRequestSchema, {
        offerId: "offer-sam",
        requester: makePerson("owner-sam", "Sam Lee", "s***@example.com", "GitHub"),
        here: true,
        machineId: "demo-linux",
        sessionId: "demo-finished-session",
        expiresAt: ts(now + 6 * 86400),
        role: ShareRole.OBSERVER,
      }),
    ],
    emailInvites: [
      create(EmailInviteSchema, {
        offerId: "offer-jo",
        email: "jo@example.com",
        expiresAt: ts(now + 6 * 86400),
        here: true,
        machineId: "demo-linux",
        sessionId: "demo-finished-session",
        role: ShareRole.OBSERVER,
      }),
    ],
    sharedWithMe: [
      create(SharedSessionSchema, {
        shareId: "share-alex",
        sharer: personAlex,
        machineId: "demo-alex-mac",
        machineName: "MacBook Pro",
        online: true,
        sessionId: "demo-shared-session",
        session: sharedPeerSession,
        role: ShareRole.COLLABORATOR,
      }),
    ],
    pending: [
      create(PendingShareSchema, {
        offerId: "offer-rin",
        sharer: makePerson("owner-rin", "Rin Sato"),
        createdAt: ts(now - 1800),
        expiresAt: ts(now + 6 * 86400),
      }),
    ],
    invitesForMe: [
      create(InviteForMeSchema, {
        offerId: "offer-mo",
        sharer: makePerson("owner-mo", "Mo Park"),
        link: "https://hermesh.io/s#relay=wss%3A%2F%2Frelay.hermesh.io&owner=owner-mo&offer=offer-mo&key=AAAAAAAAAAAAAAAAAAAAAA",
        expiresAt: ts(now + 6 * 86400),
      }),
    ],
    presence: [
      create(SessionPresenceSchema, {
        sessionId: "demo-finished-session",
        ownerOnline: true,
        viewers: [
          create(SessionViewerSchema, {
            person: personLin,
            online: true,
            shareId: "share-lin",
            role: ShareRole.COLLABORATOR,
          }),
        ],
      }),
      create(SessionPresenceSchema, {
        sessionId: "demo-shared-session",
        ownerOnline: true,
        viewers: [
          create(SessionViewerSchema, {
            person: makePerson("demo-owner", L("Demo Workspace")),
            online: true,
            shareId: "share-alex",
            role: ShareRole.COLLABORATOR,
          }),
        ],
      }),
    ],
  });

  const publishedSessions: PublishedSessions = create(PublishedSessionsSchema, {
    available: true,
    sessions: [
      create(PublishedSessionSchema, {
        publishId: "pub-demo-01",
        url: "https://hermesh.io/share/pub-demo-01",
        machineId: "demo-linux",
        sessionId: "demo-finished-session",
        mode: PublishMode.PEOPLE,
        lastRunId: "r1",
        capturedAt: ts(now - 300),
        createdAt: ts(now - 600),
        turnCount: 1,
        viewers: [
          create(PublishedSessionViewerSchema, {
            viewerId: "viewer-lin",
            state: PublishedViewerState.ADDED,
            email: "lin@example.com",
            name: "Lin Chen",
            createdAt: ts(now - 500),
            lastViewedAt: ts(now - 120),
          }),
          create(PublishedSessionViewerSchema, {
            viewerId: "viewer-kai",
            state: PublishedViewerState.ASKED,
            name: "Kai Wu",
            accountHint: "k***@example.com",
            provider: "Google",
            createdAt: ts(now - 180),
          }),
        ],
      }),
    ],
  });

  // Workspaces, Blobs & Import state
  const releasedWorkspaces = new Set<string>();
  const autoReleaseByMachine = new Map<string, boolean>();
  const compactedMachines = new Set<string>();
  const cleanupByMachine = new Map<string, StorageCleanupStatus>();
  const blobs = new Map<string, { data: Uint8Array; name: string; mimeType: string }>();
  const autoImportByInstance = new Map<string, boolean>();
  let latestImportJob: ImportJob | null = null;

  const importableCandidates = [
    {
      nativeId: "native-claude-01",
      instanceId: "claude",
      projectId: "hello-world",
      folder: "/Demo/Projects/hello-world",
      title: "Refactor greeting localization",
      preview: "Extract greeting strings into 5-language resource tables and add tests.",
      updatedAt: now - 3600,
      importedSessionId: "",
    },
    {
      nativeId: "native-codex-02",
      instanceId: "codex",
      projectId: "hello-world",
      folder: "/Demo/Projects/hello-world",
      title: "Optimize binary protobuf transport",
      preview: "Benchmark Uint8Array framing and zero-copy slice boundaries.",
      updatedAt: now - 7200,
      importedSessionId: "",
    },
  ];

  // Her + Office + XLSX demo state
  const herWaitingList: HerWaiting[] = [];
  const herMessages: Array<{
    id: string;
    role: "user" | "assistant";
    text: string;
    seedKey?: "herUserSeed" | "herAssistantSeed";
    at: number;
  }> = [
    {
      id: "m-1",
      role: "user",
      text: demoLocale().herUserSeed,
      seedKey: "herUserSeed",
      at: now - 900,
    },
    {
      id: "m-2",
      role: "assistant",
      text: demoLocale().herAssistantSeed,
      seedKey: "herAssistantSeed",
      at: now - 860,
    },
  ];
  const resolveHerMsgText = (m: (typeof herMessages)[number]): string =>
    m.seedKey ? demoLocale()[m.seedKey] : m.text;

  let herSeq = 4;
  let herCurrentModel = "anthropic/claude-sonnet-4-5";
  let herThinking = "default";
  let herPermissionMode = "manual";
  let herDeliveriesSeen = 1;
  let herMemoryCleared = false;
  const getHerMemoryText = (): string => (herMemoryCleared ? "" : demoLocale().herMemoryText);
  let herMemoryPages = [
    {
      name: "release-checklist.md",
      path: "~/.her/bots/her-default/memory/release-checklist.md",
      modified_at: isoSec(now - 1800),
    },
  ];

  const herRoutines: Array<{
    id: string;
    seedKind?: "morning" | "audit";
    name: string;
    when: string;
    schedule: string;
    prompt: string;
    state: "active" | "paused";
    running: boolean;
    created_at: string;
    next_run?: string;
    runs: Array<{
      id: string;
      scheduled: string;
      started: string;
      ended: string;
      outcome: string;
      report?: string;
      note?: string;
      seedReport?: "morning" | "audit";
      seedQuiet?: boolean;
      delivered?: string;
    }>;
  }> = [
    {
      id: "rt-1",
      seedKind: "morning",
      name: demoLocale().routineMorningName,
      when: demoLocale().routineMorningWhen,
      schedule: "0 9 * * 1-5",
      prompt: demoLocale().routineMorningPrompt,
      state: "active" as "active" | "paused",
      running: false,
      created_at: isoSec(now - 7 * 86400),
      next_run: isoSec(now + 12 * 3600),
      runs: [
        {
          id: "run-rt-1",
          scheduled: isoSec(now - 12 * 3600),
          started: isoSec(now - 12 * 3600),
          ended: isoSec(now - 12 * 3600 + 18),
          outcome: "reported",
          report: demoLocale().routineMorningReport,
          seedReport: "morning",
          delivered: isoSec(now - 12 * 3600 + 19),
        },
        {
          id: "run-rt-0",
          scheduled: isoSec(now - 36 * 3600),
          started: isoSec(now - 36 * 3600),
          ended: isoSec(now - 36 * 3600 + 9),
          outcome: "quiet",
          note: demoLocale().routineMorningQuietNote,
          seedQuiet: true,
        },
      ],
    },
    {
      id: "rt-2",
      seedKind: "audit",
      name: demoLocale().routineAuditName,
      when: demoLocale().routineAuditWhen,
      schedule: "0 10 * * 1",
      prompt: demoLocale().routineAuditPrompt,
      state: "paused" as "active" | "paused",
      running: false,
      created_at: isoSec(now - 14 * 86400),
      next_run: undefined as string | undefined,
      runs: [
        {
          id: "run-rt-2",
          scheduled: isoSec(now - 5 * 86400),
          started: isoSec(now - 5 * 86400),
          ended: isoSec(now - 5 * 86400 + 25),
          outcome: "reported",
          report: demoLocale().routineAuditReport,
          seedReport: "audit",
        },
      ],
    },
  ];

  const localizeRoutineView = (r: (typeof herRoutines)[number]) => {
    const loc = demoLocale();
    const name =
      r.seedKind === "morning"
        ? loc.routineMorningName
        : r.seedKind === "audit"
          ? loc.routineAuditName
          : r.name;
    const when =
      r.seedKind === "morning"
        ? loc.routineMorningWhen
        : r.seedKind === "audit"
          ? loc.routineAuditWhen
          : r.when;
    const prompt =
      r.seedKind === "morning"
        ? loc.routineMorningPrompt
        : r.seedKind === "audit"
          ? loc.routineAuditPrompt
          : r.prompt;
    const runs = r.runs.map((run) => ({
      ...run,
      ...(run.seedReport === "morning"
        ? { report: loc.routineMorningReport }
        : run.seedReport === "audit"
          ? { report: loc.routineAuditReport }
          : {}),
      ...(run.seedQuiet ? { note: loc.routineMorningQuietNote } : {}),
    }));
    return { ...r, name, when, prompt, runs };
  };

  const herSkills: Array<{
    name: string;
    seedDescKey?: "skillReleaseNotesDesc" | "skillXlsxAnalystDesc" | "skillCreatorDesc";
    description: string;
    dir: string;
    scope: string;
    on: boolean;
    removable: boolean;
    source?: { kind: string; id?: string; version?: string };
  }> = [
    {
      name: "release-notes",
      seedDescKey: "skillReleaseNotesDesc",
      description: demoLocale().skillReleaseNotesDesc,
      dir: "~/.her/skills/release-notes",
      scope: "user",
      on: true,
      removable: true,
      source: { kind: "catalog", id: "release-notes", version: "1.0.0" },
    },
    {
      name: "xlsx-analyst",
      seedDescKey: "skillXlsxAnalystDesc",
      description: demoLocale().skillXlsxAnalystDesc,
      dir: "~/.her/skills/xlsx-analyst",
      scope: "user",
      on: true,
      removable: true,
      source: { kind: "upload" },
    },
    {
      name: "skill-creator",
      seedDescKey: "skillCreatorDesc",
      description: demoLocale().skillCreatorDesc,
      dir: "~/.her/skills/.system/skill-creator",
      scope: "system",
      on: true,
      removable: false,
    },
  ];
  const resolveSkillDesc = (s: (typeof herSkills)[number]): string =>
    s.seedDescKey ? demoLocale()[s.seedDescKey] : s.description;

  const herMcpServers = [
    {
      name: "github",
      layer: "user",
      file: "~/.her/config.toml",
      editable: true,
      enabled: true,
      transport: "http",
      summary: "https://api.githubcopilot.com/mcp/",
      auth: "credential",
      auth_state: "saved",
      credentials: ["mcp.github.Authorization"],
      identity: "https://api.githubcopilot.com/mcp",
      status: { state: "ok", source: "session", sessions: 1, tools: 3, checked_at: isoSec(now - 300) },
      tools: [
        { name: "get_pull_request", description: "Read pull request title, description, and diff" },
        { name: "create_issue", description: "Create a repository issue" },
        { name: "search_code", description: "Search code across repositories" },
      ],
    },
    {
      name: "playwright",
      layer: "user",
      file: "~/.her/config.toml",
      editable: true,
      enabled: true,
      transport: "stdio",
      summary: "npx @playwright/mcp@latest",
      auth: "none",
      credentials: [] as string[],
      identity: "npx @playwright/mcp@latest",
      status: { state: "ok", source: "cache", tools: 2, checked_at: isoSec(now - 1800) },
      tools: [
        { name: "browser_navigate", description: "Navigate to a URL" },
        { name: "browser_snapshot", description: "Capture accessibility snapshot" },
      ],
    },
  ];

  const herChannels = [
    {
      id: "ch-feishu-1",
      kind: "feishu",
      name: "Her Assistant",
      owner: { name: "Demo Owner" },
      status: { state: "connected" },
      places: 2,
      claimed: true,
      group_privacy: false,
    },
    {
      id: "ch-tg-1",
      kind: "telegram",
      name: "HerDemoBot",
      username: "her_demo_bot",
      owner: { name: "Demo Owner" },
      status: { state: "connected" },
      places: 1,
      claimed: true,
      group_privacy: true,
    },
  ];

  const herChannelPlaces = new Map<
    string,
    Array<{
      key: string;
      place: { name: string; kind: "direct" | "group" };
      main: boolean;
      conv?: string;
      paused: boolean;
      gone: boolean;
      askers: Array<{ id: string; name: string; blocked: boolean; owner: boolean; last: string }>;
      updated: string;
    }>
  >([
    [
      "ch-feishu-1",
      [
        {
          key: "p-direct-owner",
          place: { name: "Demo Owner", kind: "direct" },
          main: true,
          conv: "her-main",
          paused: false,
          gone: false,
          askers: [{ id: "u-owner", name: "Demo Owner", blocked: false, owner: true, last: isoSec(now - 600) }],
          updated: isoSec(now - 600),
        },
        {
          key: "p-group-eng",
          place: { name: "HarmonyOS Engineering", kind: "group" },
          main: false,
          conv: "conv-feishu-eng",
          paused: false,
          gone: false,
          askers: [
            { id: "u-owner", name: "Demo Owner", blocked: false, owner: true, last: isoSec(now - 1200) },
            { id: "u-lin", name: "Lin Chen", blocked: false, owner: false, last: isoSec(now - 900) },
          ],
          updated: isoSec(now - 900),
        },
      ],
    ],
  ]);

  let herConfig: Record<string, Record<string, unknown>> = {
    browser: { enabled: true, default: "builtin", extension: true, sites: { "*": "navigate", "https://github.com": "act" } },
    web_search: { enabled: true, order: ["exa", "deepseek", "tavily", "brave"], disabled: [] as string[] },
  };
  const savedSearchKeys = new Set<string>(["exa", "tavily"]);
  let chatGptConnected = true;
  let openCodeState: "idle" | "pending" | "connected" = "connected";

  let officeRevision = 2;
  let officeDirty = false;
  let xlsxRevision = 3;
  let xlsxDirty = false;
  const xlsxSheets = new Map<
    string,
    Array<{
      cell: string;
      text: string;
      formula?: string;
      value?: { type: "text"; value: string } | { type: "number"; value: number };
      look?: { bold?: boolean; fill?: string };
    }>
  >([
    [
      "Summary",
      [
        { cell: "A1", text: "Metric", value: { type: "text", value: "Metric" }, look: { bold: true, fill: "F3F4F6" } },
        { cell: "B1", text: "Q3", value: { type: "text", value: "Q3" }, look: { bold: true, fill: "F3F4F6" } },
        { cell: "C1", text: "Q4", value: { type: "text", value: "Q4" }, look: { bold: true, fill: "F3F4F6" } },
        { cell: "D1", text: "Delta", value: { type: "text", value: "Delta" }, look: { bold: true, fill: "F3F4F6" } },
        { cell: "A2", text: "P2P Sessions", value: { type: "text", value: "P2P Sessions" } },
        { cell: "B2", text: "1240", value: { type: "number", value: 1240 } },
        { cell: "C2", text: "1890", value: { type: "number", value: 1890 } },
        { cell: "D2", text: "+650", formula: "=C2-B2", value: { type: "number", value: 650 } },
        { cell: "A3", text: "Median RTT (ms)", value: { type: "text", value: "Median RTT (ms)" } },
        { cell: "B3", text: "18.4", value: { type: "number", value: 18.4 } },
        { cell: "C3", text: "11.2", value: { type: "number", value: 11.2 } },
        { cell: "D3", text: "-7.2", formula: "=C3-B3", value: { type: "number", value: -7.2 } },
      ],
    ],
    [
      "Metrics",
      [
        { cell: "A1", text: "Environment", value: { type: "text", value: "Environment" }, look: { bold: true } },
        { cell: "B1", text: "Checks Passed", value: { type: "text", value: "Checks Passed" }, look: { bold: true } },
        { cell: "A2", text: "Mac mini", value: { type: "text", value: "Mac mini" } },
        { cell: "B2", text: "42", value: { type: "number", value: 42 } },
        { cell: "A3", text: "Linux Studio", value: { type: "text", value: "Linux Studio" } },
        { cell: "B3", text: "38", value: { type: "number", value: 38 } },
      ],
    ],
  ]);

  const herProvidersList = [
    {
      id: "anthropic",
      name: "Anthropic",
      names: { "zh-Hans": "Anthropic" },
      auth: "api_key",
      credential: "stored",
      listing: { source: "provider", models: 2, shown: 2, refreshing: false, fetched_at: isoSec(now - 600) },
    },
    {
      id: "openai",
      name: "OpenAI",
      names: { "zh-Hans": "OpenAI" },
      auth: "api_key",
      credential: "stored",
      listing: { source: "provider", models: 2, shown: 2, refreshing: false, fetched_at: isoSec(now - 600) },
    },
    {
      id: "deepseek",
      name: "DeepSeek",
      names: { "zh-Hans": "DeepSeek" },
      auth: "api_key",
      credential: "stored",
      listing: { source: "provider", models: 1, shown: 1, refreshing: false, fetched_at: isoSec(now - 600) },
    },
    {
      id: "bailian-token-plan",
      name: "Bailian Coding Plan",
      names: { "zh-Hans": "百炼 Coding Plan" },
      auth: "api_key",
      credential: "missing",
      plan: {
        api: "openai-chat",
        base_url: "https://coding.dashscope.aliyuncs.com/v1",
        dynamic_models: true,
        key_url: "https://bailian.console.aliyun.com/",
      },
    },
  ];

  const herModelsCatalog = [
    {
      id: "anthropic/claude-sonnet-4-5",
      name: "Claude Sonnet 4.5",
      provider: "anthropic",
      context_window: 200000,
      reasoning: true,
      thinking_levels: ["off", "low", "medium", "high"],
      default_thinking: "default",
      images: true,
      available: true,
      shown: true,
    },
    {
      id: "anthropic/claude-opus-4-5",
      name: "Claude Opus 4.5",
      provider: "anthropic",
      context_window: 200000,
      reasoning: true,
      thinking_levels: ["off", "low", "medium", "high", "max"],
      default_thinking: "high",
      images: true,
      available: true,
      shown: true,
    },
    {
      id: "openai/gpt-5.4",
      name: "GPT-5.4",
      provider: "openai",
      context_window: 400000,
      reasoning: true,
      thinking_levels: ["low", "medium", "high"],
      default_thinking: "medium",
      images: true,
      available: true,
      shown: true,
    },
    {
      id: "deepseek/deepseek-chat",
      name: "DeepSeek V3.2",
      provider: "deepseek",
      context_window: 128000,
      reasoning: true,
      thinking_levels: ["off", "on"],
      default_thinking: "off",
      images: false,
      available: true,
      shown: true,
    },
  ];

  function toAb(bytes: Uint8Array): ArrayBuffer {
    return bytes.buffer.slice(bytes.byteOffset, bytes.byteOffset + bytes.byteLength) as ArrayBuffer;
  }

  function syncLocalizedAccountNames(): void {
    const acct = customAccountName || L("Demo Workspace");
    status.account = acct;
    sharing.accountName = acct;
    if (profiles[0]) profiles[0].account = acct;
  }

  function buildWorldBytes(deletedSessionIds: string[] = []): ArrayBuffer {
    syncLocalizedAccountNames();
    return toAb(
      toBinary(
        WatchResponseSchema,
        create(WatchResponseSchema, {
          reset: true,
          status,
          machines,
          clients,
          devices,
          projects,
          pairings,
          sessions,
          deletedSessionIds,
          workVersion,
          sharing,
          activity,
          publishedSessions,
        }),
      ),
    );
  }

  function broadcastWorld(deletedSessionIds: string[] = []): void {
    workVersion += 1n;
    const ab = buildWorldBytes(deletedSessionIds);
    for (const send of watchers.values()) {
      send(ab);
    }
    const sessAb = toAb(
      toBinary(
        WatchSessionsResponseSchema,
        create(WatchSessionsResponseSchema, {
          machinesChanged: true,
          sessions,
          deletedSessionIds,
        }),
      ),
    );
    for (const send of sessionWatchers.values()) {
      send(sessAb);
    }
  }

  function emitSessionEvent(sessionId: string, ev: SessionEvent): void {
    const ab = toAb(toBinary(SessionEventSchema, ev));
    for (const f of sessionFollowers.values()) {
      if (f.sessionId === sessionId) {
        f.send(ab);
      }
    }
  }

  function emitHerNotification(method: string, params: unknown): void {
    const enc = new TextEncoder();
    const ev = create(OpenEventSchema, {
      kind: {
        case: "notification",
        value: create(HerNotificationSchema, {
          method,
          params: enc.encode(JSON.stringify(params)),
        }),
      },
    });
    const ab = toAb(toBinary(OpenEventSchema, ev));
    for (const s of herStreams.values()) {
      s.send(ab);
    }
  }

  function schedule(ms: number, fn: () => void): void {
    const t = setTimeout(() => {
      timers.delete(t);
      fn();
    }, ms);
    timers.add(t);
  }

  function buildHerBotSummary() {
    const last = herMessages[herMessages.length - 1];
    const routines = herRoutines.map((raw) => {
      const r = localizeRoutineView(raw);
      return {
        id: r.id,
        name: r.name,
        when: r.when,
        state: r.state,
        ...(r.running ? { running: true } : {}),
        ...(r.next_run ? { next_run: r.next_run } : {}),
        ...(r.runs[0]
          ? {
              last_run: {
                started: r.runs[0].started,
                outcome: r.runs[0].outcome,
                ...(r.runs[0].delivered ? { delivered: r.runs[0].delivered } : {}),
              },
            }
          : {}),
      };
    });
    return {
      id: "her-default",
      name: "Her",
      default: true,
      avatar: { kind: "mark" },
      session_id: "her-main",
      busy: false,
      typing: false,
      unread: 0,
      muted: false,
      created_at: isoSec(now - 7 * 86400),
      last: last
        ? {
            from: last.role === "user" ? "user" : "bot",
            text: resolveHerMsgText(last),
            ts: isoSec(last.at),
          }
        : undefined,
      routines,
      new_deliveries: Math.max(0, 4 - herDeliveriesSeen),
      deliveries_latest: 4,
    };
  }

  function buildHerTranscriptItems() {
    const items: Array<Record<string, unknown>> = [];
    for (let i = 0; i < herMessages.length; i++) {
      const m = herMessages[i]!;
      const msgText = resolveHerMsgText(m);
      const tsMs = m.at * 1000;
      if (m.role === "user") {
        items.push({
          type: "message",
          message_id: m.id,
          message: {
            role: "user",
            ts: tsMs,
            content: [{ type: "text", text: msgText }],
          },
        });
      } else {
        const callId = `call-${m.id}`;
        items.push({
          type: "message",
          message_id: m.id,
          message: {
            role: "assistant",
            provider: herCurrentModel.split("/")[0] ?? "anthropic",
            model: herCurrentModel.split("/")[1] ?? herCurrentModel,
            stop_reason: "stop",
            ts: tsMs,
            usage: {
              input: 420,
              output: 128,
              cache_read: 200,
              cache_write: 0,
              cost: { input: 0.0012, output: 0.0019, cache_read: 0.0001, cache_write: 0, total: 0.0032 },
            },
            content: [
              {
                type: "tool_call",
                id: callId,
                name: "send_to_user",
                arguments: { text: msgText, end_turn: true },
              },
            ],
          },
        });
        items.push({
          type: "tool_result",
          call_id: callId,
          result: {
            call_id: callId,
            tool_name: "send_to_user",
            content: [{ type: "text", text: "Sent." }],
            is_error: false,
            ts: tsMs + 20,
          },
        });
        items.push({
          type: "task_end",
          task_id: `task-${i + 1}`,
          outcome: "completed",
          reason: "done",
          ts: tsMs + 40,
        });
      }
    }
    return items;
  }

  function buildHerFullSnapshot(historyLimit?: number) {
    const allItems = buildHerTranscriptItems();
    const limit = historyLimit && historyLimit > 0 ? historyLimit : allItems.length;
    const start = Math.max(0, allItems.length - limit);
    return {
      session: {
        session_id: "her-main",
        cwd: "~/.her/bots/her-default/files",
        session_file: "~/.her/sessions/her-main.jsonl",
        model: herCurrentModel,
        thinking: herThinking,
        permission_mode: herPermissionMode,
        context_window: 200000,
        archived: false,
      },
      last_seq: herSeq,
      transcript: {
        items: allItems.slice(start),
        ...(start > 0 ? { before: String(start) } : {}),
      },
      usage: {
        per_model: {
          [herCurrentModel]: {
            input: 2480,
            output: 640,
            cache_read: 1200,
            cache_write: 0,
            cost: { input: 0.007, output: 0.009, cache_read: 0.0003, cache_write: 0, total: 0.0163 },
          },
        },
      },
      queued: [],
      agents: [],
      // Kept alongside SessionSnapshot fields so GetHerConversation simple readers also work.
      session_id: "her-main",
      messages: herMessages.map((m) => ({
        id: m.id,
        role: m.role,
        content: resolveHerMsgText(m),
        created_at: isoSec(m.at),
      })),
    };
  }

  function buildHerDeliveredFiles(): Array<{
    name: string;
    path: string;
    kind: string;
    versions: Array<{
      seq: number;
      call_id: string;
      session_id: string;
      sent_at: string;
      size: number;
      text?: string;
      source?: { kind: string; id: string; name: string; run: string };
    }>;
  }> {
    return [
      {
        name: "metrics.xlsx",
        path: "deliverables/metrics.xlsx",
        kind: "sheet",
        versions: [
          {
            seq: 4,
            call_id: "call-deliv-4",
            session_id: "her-main",
            sent_at: isoSec(now - 320),
            size: 18432,
            text: "Updated Q4 P2P session & RTT metrics workbook.",
          },
        ],
      },
      {
        name: "quarterly-review.docx",
        path: "deliverables/quarterly-review.docx",
        kind: "doc",
        versions: [
          {
            seq: 3,
            call_id: "call-deliv-3",
            session_id: "her-main",
            sent_at: isoSec(now - 540),
            size: 28672,
            text: "Executive summary document ready for review.",
          },
        ],
      },
      {
        name: "roadmap.pptx",
        path: "deliverables/roadmap.pptx",
        kind: "slide",
        versions: [
          {
            seq: 2,
            call_id: "call-deliv-2",
            session_id: "her-main",
            sent_at: isoSec(now - 720),
            size: 94208,
            source: { kind: "routine", id: "rt-1", name: "Morning PR Digest", run: "run-rt-1" },
          },
        ],
      },
      {
        name: "release-notes.md",
        path: "deliverables/release-notes.md",
        kind: "doc",
        versions: [
          {
            seq: 1,
            call_id: "call-deliv-1",
            session_id: "her-main",
            sent_at: isoSec(now - 850),
            size: 420,
            text: "Draft release notes from green CI build.",
          },
        ],
      },
    ];
  }

  function herConversationSnapshotJson() {
    const enc = new TextEncoder();
    const bot = buildHerBotSummary();
    const snapshot = buildHerFullSnapshot();
    const files = buildHerDeliveredFiles();
    const deliveries = {
      files,
      seen: herDeliveriesSeen,
      items: files.map((f, idx) => ({
        id: `deliv-${idx + 1}`,
        name: f.name,
        path: f.path,
        size: f.versions[0]?.size ?? 0,
        created_at: f.versions[0]?.sent_at ?? isoSec(now),
      })),
    };
    return {
      bot: enc.encode(JSON.stringify(bot)),
      snapshot: enc.encode(JSON.stringify(snapshot)),
      deliveries: enc.encode(JSON.stringify(deliveries)),
    };
  }

  function appendHerTurn(promptText: string, customId?: string): void {
    const t = nowSec();
    const userMsgId = customId || `m-${herMessages.length + 1}`;
    herMessages.push({ id: userMsgId, role: "user", text: promptText, at: t });
    const replyId = `m-${herMessages.length + 1}`;
    const replyText = demoLocale().herAutoReply(promptText);
    herMessages.push({ id: replyId, role: "assistant", text: replyText, at: t + 1 });

    const tsMs = t * 1000;
    const emitSessEv = (payload: Record<string, unknown>) => {
      herSeq += 1;
      emitHerNotification("session/event", {
        session_id: "her-main",
        event: { seq: herSeq, ts: tsMs, ...payload },
      });
    };
    emitSessEv({ type: "task_started", task_id: `task-${herSeq}` });
    emitSessEv({
      type: "message_completed",
      message_id: userMsgId,
      message: { role: "user", ts: tsMs, content: [{ type: "text", text: promptText }] },
    });
    const callId = `call-${replyId}`;
    emitSessEv({
      type: "message_completed",
      message_id: replyId,
      message: {
        role: "assistant",
        provider: herCurrentModel.split("/")[0] ?? "anthropic",
        model: herCurrentModel.split("/")[1] ?? herCurrentModel,
        stop_reason: "stop",
        ts: tsMs + 250,
        content: [{ type: "tool_call", id: callId, name: "send_to_user", arguments: { text: replyText, end_turn: true } }],
      },
    });
    emitSessEv({
      type: "tool_completed",
      call_id: callId,
      result: { call_id: callId, tool_name: "send_to_user", content: [{ type: "text", text: "Sent." }], is_error: false, ts: tsMs + 260 },
    });
    emitSessEv({ type: "task_completed", task_id: `task-${herSeq}`, reason: "done", last_message: replyText });
    emitHerNotification("bots/changed", { bots: [buildHerBotSummary()], deleted: [] });
  }

  function handleHerRpc(method: string, rawParams: Record<string, unknown>): unknown {
    switch (method) {
      case "initialize":
        return {
          protocol_version: 2,
          server_info: { name: "her", version: "1.0.0-demo" },
          capabilities: {
            max_frame_bytes: 134_217_728,
            sessions_subscribe: true,
            bots: true,
            routines: true,
            customize: true,
            workbooks: true,
          },
        };
      case "bots/subscribe":
      case "bots/list":
        return { bots: [buildHerBotSummary()] };
      case "bots/unsubscribe":
      case "bots/read":
      case "bots/unread":
        return {};
      case "bots/open": {
        const limit = typeof rawParams.history_limit === "number" ? rawParams.history_limit : undefined;
        return {
          session_id: "her-main",
          snapshot: buildHerFullSnapshot(limit),
        };
      }
      case "bots/conversations":
        return {
          conversations: [
            { id: "", title: "Main Conversation", updated_at: isoSec(nowSec()) },
          ],
        };
      case "bots/conversation_new":
        return { conversation: `conv-${Date.now()}`, session_id: "her-main", snapshot: buildHerFullSnapshot() };
      case "bots/conversation_delete":
      case "bots/clear":
        return {};
      case "bots/update":
        return { bot: buildHerBotSummary() };
      case "bots/create":
        return {
          bot: {
            ...buildHerBotSummary(),
            id: `bot-${Date.now()}`,
            name: typeof rawParams.name === "string" ? rawParams.name : "Assistant",
            default: false,
          },
        };
      case "bots/delete":
        return {};
      case "bots/memory":
        return {
          path: "~/.her/bots/her-default/memory/MEMORY.md",
          text: getHerMemoryText(),
          pages: herMemoryPages,
        };
      case "bots/memory_clear":
        herMemoryCleared = true;
        herMemoryPages = [];
        return {};
      case "routines/list":
        return {
          routines: herRoutines.map((raw) => {
            const r = localizeRoutineView(raw);
            return {
              id: r.id,
              title: r.name,
              name: r.name,
              when: r.when,
              schedule: r.schedule,
              state: r.state,
              enabled: r.state === "active",
            };
          }),
        };
      case "bots/routine": {
        const rid = typeof rawParams.routine_id === "string" ? rawParams.routine_id : herRoutines[0]!.id;
        const found = localizeRoutineView(herRoutines.find((r) => r.id === rid) ?? herRoutines[0]!);
        return {
          routine: {
            summary: {
              id: found.id,
              name: found.name,
              when: found.when,
              state: found.state,
              ...(found.running ? { running: true } : {}),
              ...(found.next_run ? { next_run: found.next_run } : {}),
            },
            prompt: found.prompt,
            schedule: found.schedule,
            upcoming: found.next_run
              ? [0, 1, 2].map((d) => isoSec(Math.floor(Date.parse(found.next_run!) / 1000) + d * 86400))
              : [],
            created_at: found.created_at,
          },
        };
      }
      case "bots/routine_runs": {
        const rid = typeof rawParams.routine_id === "string" ? rawParams.routine_id : herRoutines[0]!.id;
        const found = localizeRoutineView(herRoutines.find((r) => r.id === rid) ?? herRoutines[0]!);
        return { runs: found.runs };
      }
      case "bots/routine_run": {
        const rid = typeof rawParams.routine_id === "string" ? rawParams.routine_id : herRoutines[0]!.id;
        const found = localizeRoutineView(herRoutines.find((r) => r.id === rid) ?? herRoutines[0]!);
        const runId = typeof rawParams.run_id === "string" ? rawParams.run_id : found.runs[0]?.id;
        const run = found.runs.find((x) => x.id === runId) ?? found.runs[0]!;
        return {
          run,
          routine_name: found.name,
          transcript: buildHerTranscriptItems().slice(0, 2),
        };
      }
      case "bots/routine_set_enabled": {
        const rid = typeof rawParams.routine_id === "string" ? rawParams.routine_id : "";
        const enabled = rawParams.enabled !== false;
        const found = herRoutines.find((r) => r.id === rid);
        if (found) {
          found.state = enabled ? "active" : "paused";
          found.next_run = enabled ? isoSec(nowSec() + 3600) : undefined;
          emitHerNotification("bots/changed", { bots: [buildHerBotSummary()], deleted: [] });
        }
        return {};
      }
      case "bots/routine_run_now": {
        const rid = typeof rawParams.routine_id === "string" ? rawParams.routine_id : "";
        const found = herRoutines.find((r) => r.id === rid) ?? herRoutines[0];
        if (found) {
          const stamp = isoSec(nowSec());
          found.runs.unshift({
            id: `run-${Date.now()}`,
            scheduled: stamp,
            started: stamp,
            ended: stamp,
            outcome: "reported",
            report: "Routine executed cleanly in Demo Mode.",
            delivered: stamp,
          });
          emitHerNotification("bots/changed", { bots: [buildHerBotSummary()], deleted: [] });
        }
        return {};
      }
      case "bots/routine_stop": {
        const rid = typeof rawParams.routine_id === "string" ? rawParams.routine_id : "";
        const found = herRoutines.find((r) => r.id === rid);
        if (found) found.running = false;
        return {};
      }
      case "bots/routine_delete": {
        const rid = typeof rawParams.routine_id === "string" ? rawParams.routine_id : "";
        const idx = herRoutines.findIndex((r) => r.id === rid);
        if (idx >= 0) {
          herRoutines.splice(idx, 1);
          emitHerNotification("bots/changed", { bots: [buildHerBotSummary()], deleted: [] });
        }
        return {};
      }
      case "session/attach":
      case "session/resume":
        return { snapshot: buildHerFullSnapshot() };
      case "session/new":
        return { session_id: "her-main", snapshot: buildHerFullSnapshot() };
      case "session/detach":
      case "session/close":
        return {};
      case "session/history": {
        const allItems = buildHerTranscriptItems();
        const end = rawParams.before ? Math.min(allItems.length, Math.max(0, Number(rawParams.before))) : allItems.length;
        const limit = typeof rawParams.limit === "number" && rawParams.limit > 0 ? rawParams.limit : 50;
        const start = Math.max(0, end - limit);
        return {
          items: allItems.slice(start, end),
          ...(start > 0 ? { before: String(start) } : {}),
        };
      }
      case "session/op": {
        const op = (rawParams.op ?? {}) as Record<string, unknown>;
        const opType = typeof op.type === "string" ? op.type : "";
        if (opType === "prompt") {
          const inputArr = Array.isArray(op.input) ? (op.input as Array<Record<string, unknown>>) : [];
          const text = inputArr
            .map((part) => (typeof part.text === "string" ? part.text : ""))
            .filter(Boolean)
            .join("\n");
          appendHerTurn(text || "Continue", typeof op.id === "string" ? op.id : undefined);
        } else if (opType === "set_model") {
          if (typeof op.model === "string" && op.model.length > 0) herCurrentModel = op.model;
          if (typeof op.thinking === "string") herThinking = op.thinking;
          herSeq += 1;
          emitHerNotification("session/event", {
            session_id: "her-main",
            event: {
              seq: herSeq,
              ts: Date.now(),
              type: "settings_changed",
              model: herCurrentModel,
              thinking: herThinking,
              permission_mode: herPermissionMode,
              context_window: 200000,
            },
          });
        } else if (opType === "set_permission_mode") {
          if (typeof op.mode === "string") herPermissionMode = op.mode;
          herSeq += 1;
          emitHerNotification("session/event", {
            session_id: "her-main",
            event: {
              seq: herSeq,
              ts: Date.now(),
              type: "settings_changed",
              model: herCurrentModel,
              thinking: herThinking,
              permission_mode: herPermissionMode,
              context_window: 200000,
            },
          });
        } else if (opType === "interrupt") {
          herSeq += 1;
          emitHerNotification("session/event", {
            session_id: "her-main",
            event: {
              seq: herSeq,
              ts: Date.now(),
              type: "task_interrupted",
              task_id: "task-active",
              returned_input: [],
              usage: { per_model: {} },
            },
          });
        }
        return {};
      }
      case "deliveries/list": {
        let files = buildHerDeliveredFiles();
        if (typeof rawParams.media === "boolean") {
          const wantMedia = rawParams.media;
          files = files.filter((f) => (f.kind === "image" || f.kind === "video" || f.kind === "audio") === wantMedia);
        }
        if (typeof rawParams.query === "string" && rawParams.query.trim().length > 0) {
          const q = rawParams.query.trim().toLowerCase();
          files = files.filter(
            (f) => f.name.toLowerCase().includes(q) || (f.versions[0]?.text ?? "").toLowerCase().includes(q),
          );
        }
        return {
          files,
          seen: herDeliveriesSeen,
          items: files.map((f, idx) => ({
            id: `deliv-${idx + 1}`,
            name: f.name,
            path: f.path,
            size: f.versions[0]?.size ?? 0,
            created_at: f.versions[0]?.sent_at ?? isoSec(nowSec()),
          })),
        };
      }
      case "deliveries/seen": {
        if (typeof rawParams.seq === "number") {
          herDeliveriesSeen = Math.max(herDeliveriesSeen, rawParams.seq);
        }
        return {};
      }
      case "deliveries/sources":
        return {
          silent: 1,
          sources: [
            { files: 3, media: 0, latest: 4, filter: { kind: "conversation" } },
            { files: 1, media: 0, latest: 2, name: "Morning PR Digest", filter: { kind: "routine", id: "rt-1" } },
          ],
        };
      case "files/read": {
        const p = typeof rawParams.path === "string" ? rawParams.path : "deliverables/release-notes.md";
        if (p.endsWith(".png")) {
          return {
            path: p,
            size: DEMO_OFFICE_PNG_BASE64.length,
            kind: "image",
            image: { mime_type: "image/png", data: DEMO_OFFICE_PNG_BASE64 },
            writable: false,
          };
        }
        const text =
          p.includes("MEMORY.md")
            ? getHerMemoryText()
            : "# Release Notes v1.0.0\n\n- 100% RPC parity across HarmonyOS, Android, and iOS\n- Direct P2P QUIC + Noise E2EE transport\n";
        return {
          path: p,
          size: text.length,
          kind: "text",
          content: text,
          text,
          writable: false,
        };
      }
      case "skills/list":
        return {
          enabled: true,
          warnings: [],
          skills: herSkills.map((s) => ({
            name: s.name,
            description: resolveSkillDesc(s),
            path: `${s.dir}/SKILL.md`,
            scope: s.scope,
            model_invocable: true,
            state: s.on ? "active" : "disabled",
            default_enabled: true,
            ...(s.removable ? { removable: true } : {}),
            ...(s.source ? { source: s.source } : {}),
          })),
          commands: herSkills
            .filter((s) => s.on)
            .map((s) => ({ name: `skill:${s.name}`, description: resolveSkillDesc(s), skill: `${s.dir}/SKILL.md` })),
        };
      case "skills/set_enabled": {
        const p = typeof rawParams.path === "string" ? rawParams.path.replace(/\/SKILL\.md$/i, "") : "";
        const found = herSkills.find((s) => s.dir === p);
        if (found) {
          found.on = rawParams.enabled !== false;
          emitHerNotification("skills/changed", {});
        }
        return { file: "~/.her/config.toml" };
      }
      case "skills/remove": {
        const p = typeof rawParams.path === "string" ? rawParams.path.replace(/\/SKILL\.md$/i, "") : "";
        const idx = herSkills.findIndex((s) => s.dir === p && s.removable);
        if (idx >= 0) {
          herSkills.splice(idx, 1);
          emitHerNotification("skills/changed", {});
        }
        return {};
      }
      case "skills/install": {
        const from = typeof rawParams.from === "string" ? rawParams.from : "custom-skill";
        const name = (from.split("/").pop() ?? "custom-skill").replace(/\.(zip|skill|md)$/i, "").toLowerCase();
        const dir = `~/.her/skills/${name}`;
        const entry = {
          name,
          description: `Installed skill ${name} for automated workflows.`,
          path: `${dir}/SKILL.md`,
          scope: "user",
          model_invocable: true,
          state: "active",
          default_enabled: true,
          removable: true,
        };
        if (!rawParams.dry_run && !herSkills.some((s) => s.dir === dir)) {
          herSkills.push({
            name,
            description: entry.description,
            dir,
            scope: "user",
            on: true,
            removable: true,
            source: { kind: "upload" },
          });
          emitHerNotification("skills/changed", {});
        }
        return { skill: entry, target: dir };
      }
      case "skills/files": {
        const p = typeof rawParams.path === "string" ? rawParams.path : "~/.her/skills/release-notes";
        const name = p.replace(/\/SKILL\.md$/i, "").split("/").pop() ?? "release-notes";
        const md = `---\nname: ${name}\ndescription: Demo skill instructions\n---\n\n# ${name}\n\nFollow the repository release checklist.\n`;
        return {
          skill_md: md,
          truncated: false,
          files: [
            { path: "SKILL.md", size: md.length, dir: false },
            { path: "references", size: 0, dir: true },
            { path: "references/format.md", size: 420, dir: false },
          ],
        };
      }
      case "skills/read": {
        const file = typeof rawParams.file === "string" ? rawParams.file : "SKILL.md";
        return {
          text: `# ${file}\n\nStructured instructions for Demo Mode skill preview.\n`,
          truncated: false,
          binary: false,
        };
      }
      case "mcp/list":
        return {
          servers: herMcpServers.map(({ tools: _tools, ...rest }) => rest),
          warnings: [],
        };
      case "mcp/tools": {
        const name = typeof rawParams.name === "string" ? rawParams.name : "github";
        const found = herMcpServers.find((s) => s.name === name) ?? herMcpServers[0]!;
        return {
          tools: found.tools,
          source: "cache",
          checked_at: isoSec(nowSec()),
        };
      }
      case "mcp/check": {
        const name = typeof rawParams.name === "string" ? rawParams.name : "github";
        const found = herMcpServers.find((s) => s.name === name) ?? herMcpServers[0]!;
        found.status = { state: "ok", source: "cache", tools: found.tools.length, checked_at: isoSec(nowSec()) };
        const { tools, ...serverView } = found;
        return { server: serverView, tools };
      }
      case "mcp/probe":
        return {
          kind: "remote",
          steps: [
            { id: "connect", state: "ok", detail: "connected; 3 tools", http_status: 200 },
            { id: "resource", state: "skipped", detail: "no sign-in needed" },
          ],
          suggested: { auth: "none" },
          tools: [{ name: "search", description: "Search items" }],
        };
      case "mcp/probe_cancel":
      case "mcp/logout":
      case "mcp/login_cancel":
      case "mcp/login_complete":
        return {};
      case "mcp/login":
        return {
          authorize_url: "https://mcp.linear.app/authorize?client_id=her-demo&state=demo",
          login_id: `login-${Date.now()}`,
          client: "registration",
        };
      case "channels/list":
        return {
          accounts: herChannels,
          kinds: ["feishu", "lark", "telegram", "weixin"],
          manual: {
            scopes: { scopes: { tenant: ["im:message", "im:chat:readonly"], user: [] } },
            events: ["im.message.receive_v1"],
            callbacks: ["card.action.trigger"],
          },
        };
      case "channels/places": {
        const accountId = typeof rawParams.account_id === "string" ? rawParams.account_id : "ch-feishu-1";
        return { places: herChannelPlaces.get(accountId) ?? herChannelPlaces.get("ch-feishu-1") ?? [] };
      }
      case "channels/set_paused": {
        const accountId = typeof rawParams.account_id === "string" ? rawParams.account_id : "ch-feishu-1";
        const placeKey = typeof rawParams.place === "string" ? rawParams.place : "";
        const list = herChannelPlaces.get(accountId) ?? [];
        const place = list.find((p) => p.key === placeKey);
        if (place) place.paused = rawParams.on === true;
        return {};
      }
      case "channels/set_blocked": {
        const accountId = typeof rawParams.account_id === "string" ? rawParams.account_id : "ch-feishu-1";
        const personId = typeof rawParams.person === "string" ? rawParams.person : "";
        for (const place of herChannelPlaces.get(accountId) ?? []) {
          for (const asker of place.askers) {
            if (asker.id === personId) asker.blocked = rawParams.on === true;
          }
        }
        return {};
      }
      case "channels/clear":
        return {};
      case "channels/claim_code":
        return { code: "HER-4829" };
      case "channels/remove": {
        const accountId = typeof rawParams.account_id === "string" ? rawParams.account_id : "";
        const idx = herChannels.findIndex((c) => c.id === accountId);
        if (idx >= 0) herChannels.splice(idx, 1);
        return {};
      }
      case "channels/connect": {
        const kind = typeof rawParams.kind === "string" ? rawParams.kind : "telegram";
        const id = `ch-${kind}-${Date.now()}`;
        herChannels.push({
          id,
          kind,
          name: kind === "telegram" ? "ConnectedBot" : "Feishu App",
          owner: { name: "Demo Owner" },
          status: { state: "connected" },
          places: 1,
          claimed: false,
          group_privacy: false,
        });
        return { account_id: id, name: "ConnectedBot", code: "HER-4829" };
      }
      case "channels/register":
        return { id: "reg-demo-1", url: "https://open.feishu.cn/app/demo-setup" };
      case "channels/registration":
        return { state: "connected", account_id: "ch-feishu-1" };
      case "channels/register_cancel":
      case "channels/register_code":
        return {};
      case "web_search/status": {
        const ws = herConfig.web_search ?? {};
        const disabled = Array.isArray(ws.disabled) ? (ws.disabled as string[]) : [];
        const order = Array.isArray(ws.order) ? (ws.order as string[]) : ["exa", "deepseek", "tavily", "brave"];
        const catalog: Array<{ id: string; name: string; needs: "nothing" | "account" | "key"; key_url: string | null }> = [
          { id: "exa", name: "Exa", needs: "nothing", key_url: "https://dashboard.exa.ai/api-keys" },
          { id: "deepseek", name: "DeepSeek", needs: "account", key_url: null },
          { id: "tavily", name: "Tavily", needs: "key", key_url: "https://app.tavily.com/home" },
          { id: "brave", name: "Brave", needs: "key", key_url: "https://api-dashboard.search.brave.com/app/keys" },
        ];
        const sorted = [
          ...order.flatMap((id) => catalog.filter((c) => c.id === id)),
          ...catalog.filter((c) => !order.includes(c.id)),
        ];
        const sources = sorted.map((s) => {
          const hasKey = savedSearchKeys.has(s.id);
          const configured = s.needs !== "key" || hasKey;
          return {
            id: s.id,
            name: s.name,
            needs: s.needs,
            configured,
            enabled: !disabled.includes(s.id),
            key: s.needs === "account" ? "account" : hasKey ? "saved" : null,
            key_url: s.key_url,
          };
        });
        return {
          enabled: ws.enabled !== false,
          current: sources.find((s) => s.configured && s.enabled)?.id ?? null,
          sources,
        };
      }
      case "web_search/test":
        return { ok: true, count: 10, elapsed_ms: 420 };
      case "web_search/set_key": {
        const src = typeof rawParams.source === "string" ? rawParams.source : "tavily";
        const key = typeof rawParams.key === "string" ? rawParams.key : "";
        if (key.includes("bad")) {
          return { saved: false, test: { ok: false, count: 0, elapsed_ms: 210, error: "auth_failed" } };
        }
        savedSearchKeys.add(src);
        return { saved: true, test: { ok: true, count: 10, elapsed_ms: 380 } };
      }
      case "config/read":
        return {
          config: { model: herCurrentModel, ...herConfig },
          origins: { "browser.extension": "user", "web_search.enabled": "user" },
          ...(rawParams.layers
            ? {
                layers: [
                  { layer: "user", file: "~/.her/config.toml", version: "v1", writable: true, exists: true },
                ],
              }
            : {}),
        };
      case "config/write": {
        const edits = Array.isArray(rawParams.edits) ? (rawParams.edits as Array<{ key_path?: string; value?: unknown }>) : [];
        for (const e of edits) {
          const kp = e.key_path ?? "";
          const dot = kp.indexOf(".");
          if (dot > 0) {
            const section = kp.slice(0, dot);
            const rest = kp.slice(dot + 1);
            herConfig[section] = herConfig[section] ?? {};
            if (e.value === null) delete herConfig[section][rest];
            else herConfig[section][rest] = e.value;
          }
        }
        return { status: "ok", version: "v2", file: "~/.her/config.toml" };
      }
      case "credentials/set":
        return {};
      case "credentials/delete": {
        const name = typeof rawParams.name === "string" ? rawParams.name : "";
        if (name.startsWith("web-search.")) {
          savedSearchKeys.delete(name.slice("web-search.".length));
        }
        return {};
      }
      case "browser/status": {
        const extOn = herConfig.browser?.extension !== false;
        return {
          embedded: false,
          window: true,
          os: "macos",
          arch: "aarch64",
          can_install: true,
          program: "Chrome for Testing 141.0.7390.54",
          extension: extOn ? { browser: "Google Chrome 141.0.7390.54", extension_version: "0.1.0" } : null,
        };
      }
      case "browser/paths":
        return { sites: [{ origin: "https://github.com", enabled: true, paths: ["/demo/hello-world"] }] };
      case "browser/site_icon":
      case "browser/install":
      case "browser/use_extension":
      case "browser/open_setup":
      case "browser/allow":
      case "browser/cancel_wait":
      case "browser/live_stop":
      case "browser/live_input":
        return {};
      case "browser/live_start":
        return { session_id: "her-main", tab: "tab-1", width: 1280, height: 800, url: "https://github.com/demo/hello-world", title: "demo/hello-world" };
      case "storage/usage":
        return {
          home: "~/.her",
          custom: false,
          total: 268_435_456,
          parts: [
            { kind: "files", bytes: 104_857_600 },
            { kind: "sent", bytes: 52_428_800 },
            { kind: "conversations", bytes: 41_943_040 },
            { kind: "browser", bytes: 33_554_432 },
            { kind: "cache", bytes: 20_971_520 },
            { kind: "trash", bytes: 6_291_456 },
            { kind: "memory", bytes: 4_194_304 },
            { kind: "other", bytes: 4_194_304 },
          ],
        };
      case "models/list":
        return {
          defaults: { model: herCurrentModel },
          models: herModelsCatalog,
          providers: herProvidersList,
        };
      case "models/refresh":
        emitHerNotification("models/changed", {});
        return { providers: herProvidersList };
      case "models/show": {
        const modelId = typeof rawParams.model === "string" ? rawParams.model : "";
        const found = herModelsCatalog.find((m) => m.id === modelId);
        if (found && typeof rawParams.shown === "boolean") {
          found.shown = rawParams.shown;
          emitHerNotification("models/changed", {});
        }
        return {};
      }
      case "models/catalog":
        return { models: herModelsCatalog };
      case "models/title":
        return { model: herCurrentModel, text: "Release Summary" };
      case "auth/set": {
        const provId = typeof rawParams.provider === "string" ? rawParams.provider : "";
        const p = herProvidersList.find((x) => x.id === provId);
        if (p) p.credential = "stored";
        emitHerNotification("models/changed", {});
        return { verified: true, models: 2 };
      }
      case "auth/delete": {
        const provId = typeof rawParams.provider === "string" ? rawParams.provider : "";
        const p = herProvidersList.find((x) => x.id === provId);
        if (p) p.credential = "missing";
        emitHerNotification("models/changed", {});
        return {};
      }
      case "providers/add":
      case "providers/update": {
        const baseUrl = typeof rawParams.base_url === "string" ? rawParams.base_url : "https://llm.example.com/v1";
        const id = typeof rawParams.id === "string" ? rawParams.id : "custom-endpoint";
        const name = typeof rawParams.name === "string" && rawParams.name ? rawParams.name : "Custom Endpoint";
        const provider = {
          id,
          name,
          names: {},
          auth: "api_key",
          credential: "stored",
          custom: {
            base_url: baseUrl,
            protocols: [{ api: "openai-chat", base_url: baseUrl, auth_header: "bearer" }],
          },
          listing: { source: "provider", models: 1, shown: 1, refreshing: false, fetched_at: isoSec(nowSec()) },
        };
        return {
          provider,
          probe: { base_url: baseUrl, protocols: provider.custom.protocols, models: 1, known: 1 },
        };
      }
      case "providers/remove":
        return {};
      case "chatgpt/status":
        return chatGptConnected
          ? {
              state: "connected",
              account: "demo@hermesh.io",
              connection: { connection_id: "chatgpt-api", provider_id: "chatgpt", state: "ready" },
            }
          : { state: "idle" };
      case "chatgpt/login":
        return {
          state: "pending",
          login_id: "chatgpt-login-1",
          authorize_url: "https://auth.openai.com/authorize?client_id=demo",
        };
      case "chatgpt/complete":
        chatGptConnected = true;
        return {
          state: "connected",
          account: "demo@hermesh.io",
          connection: { connection_id: "chatgpt-api", provider_id: "chatgpt", state: "ready" },
        };
      case "chatgpt/logout":
      case "chatgpt/cancel":
        chatGptConnected = false;
        return { state: "idle" };
      case "connections/remove":
        if (rawParams.connection_id === "chatgpt-api") chatGptConnected = false;
        return { connections: [], revision: 1 };
      case "connections/list":
        return { connections: [], revision: 1 };
      case "opencode/status":
        return openCodeState === "connected"
          ? {
              state: "connected",
              connection: { connection_id: "opencode-go", provider_id: "opencode-go", state: "ready" },
            }
          : openCodeState === "pending"
            ? {
                state: "pending",
                login_id: "opencode-login-1",
                authorize_url: "https://opencode.ai/device",
                user_code: "ABCD-4829",
              }
            : { state: "idle" };
      case "opencode/login":
        openCodeState = "pending";
        return {
          state: "pending",
          login_id: "opencode-login-1",
          authorize_url: "https://opencode.ai/device",
          user_code: "ABCD-4829",
        };
      case "opencode/cancel":
      case "opencode/logout":
        openCodeState = "idle";
        return { state: "idle" };
      case "office/open":
        return {
          engine: "yrs-docx-v1",
          epoch: "office-epoch-1",
          source: DEMO_OFFICE_PNG_BASE64,
          state: "yrs-state-v1",
          status: { conflict: false, dirty: officeDirty, revision: officeRevision },
        };
      case "office/page": {
        const reqPage = typeof rawParams.page === "number" && rawParams.page >= 1 ? rawParams.page : 1;
        return {
          page: Math.min(3, reqPage),
          total: 3,
          revision: officeRevision,
          png: DEMO_OFFICE_PNG_BASE64,
        };
      }
      case "office/history":
        return {
          revision: officeRevision,
          edits: [1, 2],
          activity: [
            {
              revision: 2,
              author: "Her",
              action: "peer",
              note: "Updated Q4 P2P latency summary and conclusions",
              targets: ["p.1"],
            },
            {
              revision: 1,
              author: L("Demo Workspace"),
              action: "create",
              note: "Created quarterly review baseline",
              targets: ["p.1", "p.2", "p.3"],
            },
          ],
          changes: [
            {
              id: "1",
              kind: "deletion",
              author: "Her",
              date: isoSec(now - 360),
              paragraph: "Executive Summary",
              text: "Median P2P RTT stayed at 18.4 ms across relayed endpoints.",
            },
            {
              id: "1",
              kind: "insertion",
              author: "Her",
              date: isoSec(now - 360),
              paragraph: "Executive Summary",
              text: "Median P2P RTT dropped from 18.4 ms to 11.2 ms across QUIC endpoints.",
            },
          ],
        };
      case "office/sync":
        officeRevision += 1;
        officeDirty = true;
        return {
          status: { conflict: false, dirty: officeDirty, revision: officeRevision },
        };
      case "office/review":
      case "office/undo":
        officeRevision += 1;
        return { conflict: false, dirty: officeDirty, revision: officeRevision };
      case "office/save":
        officeDirty = false;
        return { conflict: false, dirty: false, revision: officeRevision };
      case "xlsx/open":
      case "xlsx/capabilities":
      case "xlsx/recover": {
        const filePath = typeof rawParams.path === "string" ? rawParams.path : "deliverables/metrics.xlsx";
        return {
          can_edit: true,
          can_undo: xlsxRevision > 1,
          can_redo: false,
          chunk_bytes: 65536,
          conflicts: [],
          epoch: "xlsx-epoch-1",
          offline_base: "xlsx-base-1",
          info: {
            doc_id: "doc-metrics-xlsx",
            path: filePath,
            format: "xlsx",
            layout: "grid",
            revision: xlsxRevision,
            dirty: xlsxDirty,
            save_in_place: true,
            capabilities: ["read", "edit", "save"],
            sheets: [
              { name: "Summary", default_width: 108, default_height: 24, used: "A1:D3" },
              { name: "Metrics", default_width: 108, default_height: 24, used: "A1:B3" },
            ],
          },
        };
      }
      case "xlsx/cells": {
        const sheetName = typeof rawParams.sheet === "string" ? rawParams.sheet : "Summary";
        return {
          revision: xlsxRevision,
          cells: xlsxSheets.get(sheetName) ?? xlsxSheets.get("Summary") ?? [],
          merges: [],
          rows: [],
        };
      }
      case "xlsx/sync": {
        const ops = Array.isArray(rawParams.ops)
          ? (rawParams.ops as Array<{ op?: string; sheet?: string; cell?: string; value?: unknown; formula?: string; range?: string }>)
          : [];
        const edited: Array<Record<string, unknown>> = [];
        for (const op of ops) {
          const sheetName = op.sheet || "Summary";
          const cells = xlsxSheets.get(sheetName) ?? [];
          if (!xlsxSheets.has(sheetName)) xlsxSheets.set(sheetName, cells);
          if (op.op === "set_value" && op.cell) {
            const idx = cells.findIndex((c) => c.cell === op.cell);
            const beforeText = idx >= 0 ? cells[idx]!.text : "";
            const nextText = String(op.value ?? "");
            const val =
              typeof op.value === "number"
                ? ({ type: "number", value: op.value } as const)
                : ({ type: "text", value: nextText } as const);
            const entry = { cell: op.cell, text: nextText, value: val };
            if (idx >= 0) cells[idx] = entry;
            else cells.push(entry);
            edited.push({ sheet: sheetName, cell: op.cell, before_text: beforeText, after_text: nextText, after: val });
          } else if (op.op === "set_formula" && op.cell && op.formula) {
            const idx = cells.findIndex((c) => c.cell === op.cell);
            const beforeText = idx >= 0 ? cells[idx]!.text : "";
            const entry = { cell: op.cell, text: op.formula, formula: op.formula, value: { type: "text" as const, value: op.formula } };
            if (idx >= 0) cells[idx] = entry;
            else cells.push(entry);
            edited.push({ sheet: sheetName, cell: op.cell, before_text: beforeText, after_text: op.formula });
          } else if (op.op === "clear" && op.range) {
            const idx = cells.findIndex((c) => c.cell === op.range);
            if (idx >= 0) cells.splice(idx, 1);
          }
        }
        xlsxRevision += 1;
        xlsxDirty = true;
        return {
          dirty: xlsxDirty,
          revision: xlsxRevision,
          impact: {
            affected_count: edited.length,
            converged: true,
            edited,
          },
        };
      }
      case "xlsx/structure":
      case "xlsx/undo":
      case "xlsx/redo":
        xlsxRevision += 1;
        xlsxDirty = true;
        return {
          dirty: xlsxDirty,
          revision: xlsxRevision,
          impact: { affected_count: 0, converged: true, edited: [] },
        };
      case "xlsx/watch": {
        const verRec =
          typeof rawParams.version === "object" && rawParams.version !== null
            ? (rawParams.version as Record<string, unknown>)
            : null;
        const since =
          typeof rawParams.since_revision === "number"
            ? rawParams.since_revision
            : typeof verRec?.base_revision === "number"
              ? verRec.base_revision
              : xlsxRevision;
        return { changed: xlsxRevision !== since, revision: xlsxRevision };
      }
      case "xlsx/save":
        xlsxDirty = false;
        return {
          doc_id: "doc-metrics-xlsx",
          path: "deliverables/metrics.xlsx",
          format: "xlsx",
          layout: "grid",
          revision: xlsxRevision,
          dirty: false,
          save_in_place: true,
          capabilities: ["read", "edit", "save"],
          sheets: [
            { name: "Summary", default_width: 108, default_height: 24, used: "A1:D3" },
            { name: "Metrics", default_width: 108, default_height: 24, used: "A1:B3" },
          ],
        };
      case "xlsx/reset": {
        const rawBytes = base64Decode(DEMO_OFFICE_PNG_BASE64);
        return { data_base64: DEMO_OFFICE_PNG_BASE64, size: rawBytes.byteLength };
      }
      case "xlsx/merge":
        xlsxRevision += 1;
        return { conflicts: [], revision: xlsxRevision };
      default:
        return {};
    }
  }

  function nextSessionSeq(proj: SessionProjection, sess?: Session): bigint {
    let maxSeq = sess?.progress?.lastEventSeq ?? 0n;
    for (const it of proj.items) {
      if (it.seq > maxSeq) maxSeq = it.seq;
    }
    return maxSeq + 1n;
  }

  function updateProgress(
    prev: Session["progress"],
    patch: Partial<Omit<NonNullable<Session["progress"]>, "$typeName" | "$unknown">>,
  ) {
    const base = prev ?? create(SessionProgressSchema);
    return create(SessionProgressSchema, {
      ...base,
      ...patch,
    });
  }

  function completeSessionTurn(
    sessionId: string,
    runId: string,
    chosenGreeting: string,
    opts?: { revisePlanFeedback?: string },
  ): void {
    const proj = projections.get(sessionId);
    const sessIdx = sessions.findIndex((s) => s.sessionId === sessionId);
    if (!proj || sessIdx < 0) return;

    const currentSeq = nextSessionSeq(proj, sessions[sessIdx]);
    sessions[sessIdx] = create(SessionSchema, {
      ...sessions[sessIdx],
      status: SessionStatus.RUNNING,
      pendingRequestId: "",
      updatedAt: ts(nowSec()),
      progress: updateProgress(sessions[sessIdx].progress, {
        lastEventSeq: currentSeq,
        pendingQuestion: undefined,
      }),
    });
    proj.session = sessions[sessIdx];
    broadcastWorld();

    if (opts?.revisePlanFeedback !== undefined) {
      const feedbackNote = opts.revisePlanFeedback.trim() || "Refine test coverage and greeting fallback";
      schedule(300, () => {
        const sIdx = sessions.findIndex((s) => s.sessionId === sessionId);
        if (sIdx < 0) return;
        const seqPlan = nextSessionSeq(proj, sessions[sIdx]);
        const planMd = [
          "1. Update `src/welcome.ts` greeting helper with clean fallback handling.",
          `2. Incorporate requested revision: **${feedbackNote}**.`,
          "3. Run `npm test` to verify all greeting assertions pass.",
        ].join("\n");
        const planTitle = `Revised Plan: ${feedbackNote.slice(0, 64)}`;
        const planItem = create(TurnItemSchema, {
          itemId: `it-${sessionId}-${seqPlan}`,
          sessionId,
          runId,
          seq: seqPlan,
          kind: TurnItemKind.PROPOSED_PLAN,
          status: "completed",
          planTitle,
          text: planMd,
          createdAt: ts(nowSec()),
          updatedAt: ts(nowSec()),
        });
        proj.items.push(planItem);

        const nextReqId = `plan-rev-${Date.now()}`;
        const seqReq = seqPlan + 1n;
        const nextReq = create(RuntimeRequestSchema, {
          requestId: nextReqId,
          sessionId,
          runId,
          kind: RuntimeRequestKind.PLAN_REVIEW,
          status: RuntimeRequestStatus.PENDING,
          createdAt: ts(nowSec()),
          planReview: create(PlanReviewPayloadSchema, {
            planId: nextReqId,
            title: planTitle,
            markdown: planMd,
          }),
        });
        proj.requests.push(nextReq);
        const rtItem = create(TurnItemSchema, {
          itemId: `it-${sessionId}-${seqReq}`,
          sessionId,
          runId,
          seq: seqReq,
          kind: TurnItemKind.RUNTIME_REQUEST,
          status: "completed",
          requestId: nextReqId,
          createdAt: ts(nowSec()),
          updatedAt: ts(nowSec()),
        });
        proj.items.push(rtItem);

        sessions[sIdx] = create(SessionSchema, {
          ...sessions[sIdx],
          status: SessionStatus.WAITING_INPUT,
          interactionMode: InteractionMode.PLAN,
          pendingRequestId: nextReqId,
          updatedAt: ts(nowSec()),
          progress: updateProgress(sessions[sIdx].progress, {
            lastEventSeq: seqReq,
          }),
        });
        proj.session = sessions[sIdx];
        const run = proj.runs.find((r) => r.runId === runId);
        if (run) {
          run.status = RunStatus.WAITING_REQUEST;
        }
        emitSessionEvent(
          sessionId,
          create(SessionEventSchema, {
            seq: seqPlan,
            sessionId,
            type: "item.updated",
            session: sessions[sIdx],
            item: planItem,
          }),
        );
        emitSessionEvent(
          sessionId,
          create(SessionEventSchema, {
            seq: seqReq,
            sessionId,
            type: "request.opened",
            session: sessions[sIdx],
            item: rtItem,
            request: nextReq,
          }),
        );
        broadcastWorld();
      });
      return;
    }

    const updatedWelcomeSrc = buildWelcomeFileWithGreeting(chosenGreeting);
    const updatedWelcomeDiff = buildWelcomeDiffWithGreeting(chosenGreeting);
    workspaceFiles["src/welcome.ts"] = updatedWelcomeSrc;
    sessionDiffs.set(sessionId, updatedWelcomeDiff);

    schedule(300, () => {
      const sIdx = sessions.findIndex((s) => s.sessionId === sessionId);
      if (sIdx < 0) return;
      const seqBase = nextSessionSeq(proj, sessions[sIdx]);
      const callItem = create(TurnItemSchema, {
        itemId: `it-${sessionId}-${seqBase}`,
        sessionId,
        runId,
        seq: seqBase,
        kind: TurnItemKind.TOOL_CALL,
        status: "completed",
        toolName: "Edit",
        command: "src/welcome.ts",
        output: "Updated src/welcome.ts (+3 -2)",
        diff: updatedWelcomeDiff,
        createdAt: ts(nowSec()),
        updatedAt: ts(nowSec()),
      });
      proj.items.push(callItem);
      emitSessionEvent(
        sessionId,
        create(SessionEventSchema, {
          seq: seqBase,
          sessionId,
          type: "item.updated",
          session: sessions[sIdx],
          item: callItem,
        }),
      );
    });

    schedule(700, () => {
      const sIdx = sessions.findIndex((s) => s.sessionId === sessionId);
      if (sIdx < 0) return;
      const seqReply = nextSessionSeq(proj, sessions[sIdx]);
      const replyItem = create(TurnItemSchema, {
        itemId: `it-${sessionId}-${seqReply}`,
        sessionId,
        runId,
        seq: seqReply,
        kind: TurnItemKind.ASSISTANT_MESSAGE,
        status: "completed",
        text: `Updated \`src/welcome.ts\` greeting to **"${chosenGreeting}"** and ran \`npm test\` — all 8 assertions passed!\n\n\`\`\`typescript\n${updatedWelcomeSrc.trim()}\n\`\`\`\n`,
        createdAt: ts(nowSec()),
        updatedAt: ts(nowSec()),
      });
      proj.items.push(replyItem);

      sessions[sIdx] = create(SessionSchema, {
        ...sessions[sIdx],
        status: SessionStatus.IDLE,
        activeRunId: "",
        updatedAt: ts(nowSec()),
        progress: create(SessionProgressSchema, {
          turnCount: (sessions[sIdx].progress?.turnCount ?? 0) + 1,
          lastEventSeq: seqReply,
          diffStat: create(DiffStatSchema, { filesChanged: 2, insertions: 14, deletions: 2 }),
        }),
      });
      proj.session = sessions[sIdx];
      const run = proj.runs.find((r) => r.runId === runId);
      if (run) {
        run.status = RunStatus.COMPLETED;
        run.completedAt = ts(nowSec());
      }
      emitSessionEvent(
        sessionId,
        create(SessionEventSchema, {
          seq: seqReply,
          sessionId,
          type: "item.updated",
          session: sessions[sIdx],
          item: replyItem,
        }),
      );
      broadcastWorld();
    });
  }

  let demoTaskSeq = 1;
  function runDemoTask(): string {
    const loc = demoLocale();
    const sessionId = `demo-live-task-${demoTaskSeq++}`;
    const startTs = ts(nowSec());
    const sess = create(SessionSchema, {
      sessionId,
      machineId: "demo-mac",
      projectId: "hello-world",
      title: loc.demoTaskTitle,
      agent: "claude",
      modelSelection: create(ModelSelectionSchema, {
        instanceId: "claude",
        model: "claude-sonnet-4-5",
      }),
      status: SessionStatus.RUNNING,
      createdBy: "owner",
      runtimeMode: RuntimeMode.AUTO,
      maxRuntimeMode: RuntimeMode.FULL_ACCESS,
      createdAt: startTs,
      updatedAt: startTs,
      branch: `hermesh/${sessionId}`,
      workspace: Workspace.WORKTREE,
      activeRunId: "r1",
      progress: create(SessionProgressSchema, {
        turnCount: 0,
        lastEventSeq: 1n,
        turnStartedAt: startTs,
        phase: "reading",
        currentTool: "Read: src/welcome.ts",
      }),
    });
    sessions.unshift(sess);

    const initialRun = create(RunSchema, {
      runId: "r1",
      sessionId,
      ordinal: 1,
      status: RunStatus.RUNNING,
      author: create(ActorSchema, { kind: ActorKind.OWNER, id: "owner" }),
      prompt: loc.demoTaskPrompt,
      createdAt: startTs,
      startedAt: startTs,
    });
    const proj = create(SessionProjectionSchema, {
      session: sess,
      runs: [initialRun],
      items: [
        create(TurnItemSchema, {
          itemId: `it-${sessionId}-1`,
          sessionId,
          runId: "r1",
          seq: 1n,
          kind: TurnItemKind.USER_MESSAGE,
          status: "completed",
          actor: create(ActorSchema, { kind: ActorKind.OWNER, id: "owner" }),
          text: loc.demoTaskPrompt,
          createdAt: startTs,
          updatedAt: startTs,
        }),
      ],
    });
    projections.set(sessionId, proj);
    sessionDiffs.set(sessionId, DEMO_DARK_MODE_DIFF);
    broadcastWorld();

    // Step 1 (~400ms): Read + Edit tool calls
    schedule(400, () => {
      const sIdx = sessions.findIndex((s) => s.sessionId === sessionId);
      if (sIdx < 0 || sessions[sIdx]!.status !== SessionStatus.RUNNING) return;
      const seqRead = nextSessionSeq(proj, sessions[sIdx]);
      const readItem = create(TurnItemSchema, {
        itemId: `it-${sessionId}-${seqRead}`,
        sessionId,
        runId: "r1",
        seq: seqRead,
        kind: TurnItemKind.TOOL_CALL,
        status: "completed",
        toolName: "Read",
        filePath: "src/welcome.ts",
        output: "Read 4 lines from src/welcome.ts",
        createdAt: ts(nowSec()),
        updatedAt: ts(nowSec()),
      });
      const seqEdit = seqRead + 1n;
      const editItem = create(TurnItemSchema, {
        itemId: `it-${sessionId}-${seqEdit}`,
        sessionId,
        runId: "r1",
        seq: seqEdit,
        kind: TurnItemKind.TOOL_CALL,
        status: "completed",
        toolName: "Edit",
        filePath: "src/welcome.ts",
        command: "src/welcome.ts",
        output: "Updated src/welcome.ts (+7 -0)",
        diff: DEMO_DARK_MODE_DIFF,
        createdAt: ts(nowSec()),
        updatedAt: ts(nowSec()),
      });
      proj.items.push(readItem, editItem);
      sessions[sIdx] = create(SessionSchema, {
        ...sessions[sIdx],
        updatedAt: ts(nowSec()),
        progress: updateProgress(sessions[sIdx].progress, {
          lastEventSeq: seqEdit,
          phase: "running_shell",
          currentTool: "Bash: npm test",
          diffStat: create(DiffStatSchema, { filesChanged: 1, insertions: 7, deletions: 0 }),
        }),
      });
      proj.session = sessions[sIdx];
      emitSessionEvent(
        sessionId,
        create(SessionEventSchema, {
          seq: seqRead,
          sessionId,
          type: "item.updated",
          session: sessions[sIdx],
          item: readItem,
        }),
      );
      emitSessionEvent(
        sessionId,
        create(SessionEventSchema, {
          seq: seqEdit,
          sessionId,
          type: "item.updated",
          session: sessions[sIdx],
          item: editItem,
        }),
      );
      broadcastWorld();
    });

    // Step 2 (~950ms): Bash unit test execution
    schedule(950, () => {
      const sIdx = sessions.findIndex((s) => s.sessionId === sessionId);
      if (sIdx < 0 || sessions[sIdx]!.status !== SessionStatus.RUNNING) return;
      const seqBash = nextSessionSeq(proj, sessions[sIdx]);
      const bashItem = create(TurnItemSchema, {
        itemId: `it-${sessionId}-${seqBash}`,
        sessionId,
        runId: "r1",
        seq: seqBash,
        kind: TurnItemKind.COMMAND_EXECUTION,
        status: "completed",
        toolName: "Bash",
        command: "npm test",
        output: "✔ toggleThemeMode switches light <-> dark (1.4ms)\n✔ renderGreeting formats banner (0.8ms)\nℹ tests 12 | pass 12 | fail 0\n",
        exitCode: 0,
        createdAt: ts(nowSec()),
        updatedAt: ts(nowSec()),
      });
      proj.items.push(bashItem);
      sessions[sIdx] = create(SessionSchema, {
        ...sessions[sIdx],
        updatedAt: ts(nowSec()),
        progress: updateProgress(sessions[sIdx].progress, {
          lastEventSeq: seqBash,
          phase: "",
          currentTool: "",
        }),
      });
      proj.session = sessions[sIdx];
      emitSessionEvent(
        sessionId,
        create(SessionEventSchema, {
          seq: seqBash,
          sessionId,
          type: "item.updated",
          session: sessions[sIdx],
          item: bashItem,
        }),
      );
      broadcastWorld();
    });

    // Step 3 (~1500ms): Settle with diff, checkpoint, and summary reply
    schedule(1500, () => {
      const sIdx = sessions.findIndex((s) => s.sessionId === sessionId);
      if (sIdx < 0 || sessions[sIdx]!.status !== SessionStatus.RUNNING) return;
      const seqReply = nextSessionSeq(proj, sessions[sIdx]);
      const replyText = demoLocale().demoTaskSummary;
      const replyItem = create(TurnItemSchema, {
        itemId: `it-${sessionId}-${seqReply}`,
        sessionId,
        runId: "r1",
        seq: seqReply,
        kind: TurnItemKind.ASSISTANT_MESSAGE,
        status: "completed",
        text: replyText,
        createdAt: ts(nowSec()),
        updatedAt: ts(nowSec()),
      });
      proj.items.push(replyItem);
      const cp = create(CheckpointSchema, {
        checkpointId: `cp-${sessionId}-1`,
        sessionId,
        runId: "r1",
        runOrdinal: 1,
        createdAt: ts(nowSec()),
        files: [
          create(CheckpointFileSchema, {
            path: "src/welcome.ts",
            status: "modified",
            additions: 7,
            deletions: 0,
          }),
        ],
      });
      proj.checkpoints.push(cp);
      initialRun.status = RunStatus.COMPLETED;
      initialRun.completedAt = ts(nowSec());

      sessions[sIdx] = create(SessionSchema, {
        ...sessions[sIdx],
        status: SessionStatus.IDLE,
        activeRunId: "",
        updatedAt: ts(nowSec()),
        progress: create(SessionProgressSchema, {
          turnCount: 1,
          lastEventSeq: seqReply,
          lastMessageExcerpt: replyText,
          diffStat: create(DiffStatSchema, { filesChanged: 1, insertions: 7, deletions: 0 }),
        }),
      });
      proj.session = sessions[sIdx];
      emitSessionEvent(
        sessionId,
        create(SessionEventSchema, {
          seq: seqReply,
          sessionId,
          type: "item.updated",
          session: sessions[sIdx],
          item: replyItem,
          checkpoint: cp,
        }),
      );
      broadcastWorld();
    });

    return sessionId;
  }

  function buildDemoWorkspaces(machineId: string): MachineWorkspace[] {
    const out: MachineWorkspace[] = [];
    for (let i = 0; i < sessions.length; i++) {
      const s = sessions[i]!;
      if (s.machineId !== machineId || releasedWorkspaces.has(s.sessionId) || s.status === SessionStatus.ARCHIVED) {
        continue;
      }
      const busy =
        s.status === SessionStatus.RUNNING ||
        s.status === SessionStatus.PREPARING ||
        s.status === SessionStatus.WAITING_INPUT ||
        s.status === SessionStatus.QUEUED;
      let hash = 0;
      for (let k = 0; k < s.sessionId.length; k++) hash += s.sessionId.charCodeAt(k);
      out.push(
        create(WorkspaceSchema, {
          sessionId: s.sessionId,
          projectId: s.projectId || "hello-world",
          title: s.title || s.sessionId,
          path: `~/.hermesh/worktrees/${s.sessionId}`,
          branch: s.branch || `hermesh/${s.sessionId}`,
          sizeBytes: BigInt(((hash % 1800) + 320) * 1_000_000),
          status: s.status,
          lastActive: s.updatedAt ?? ts(nowSec()),
          block: busy ? WorkspaceBlock.BUSY : i === 1 ? WorkspaceBlock.CHANGES : WorkspaceBlock.UNSPECIFIED,
          blockPath: !busy && i === 1 ? "src/welcome.ts" : "",
        }),
      );
    }
    const cleanId = `demo-wt-clean-${machineId}`;
    if (!releasedWorkspaces.has(cleanId)) {
      out.push(
        create(WorkspaceSchema, {
          sessionId: cleanId,
          projectId: "hello-world",
          title: "Refactor QUIC transport framing",
          path: `~/.hermesh/worktrees/${cleanId}`,
          branch: "feat/quic-framing",
          sizeBytes: 1_840_000_000n,
          status: SessionStatus.IDLE,
          lastActive: ts(now - 3 * 86400),
          block: WorkspaceBlock.UNSPECIFIED,
        }),
      );
    }
    const dirtyId = `demo-wt-dirty-${machineId}`;
    if (!releasedWorkspaces.has(dirtyId)) {
      out.push(
        create(WorkspaceSchema, {
          sessionId: dirtyId,
          projectId: "hello-world",
          title: "Local benchmark experiment",
          path: `~/.hermesh/worktrees/${dirtyId}`,
          branch: `hermesh/${dirtyId}`,
          sizeBytes: 920_000_000n,
          status: SessionStatus.IDLE,
          lastActive: ts(now - 86400),
          block: WorkspaceBlock.CHANGES,
          blockPath: "benchmarks/run.ts",
        }),
      );
    }
    return out.sort((a, b) => (b.sizeBytes > a.sizeBytes ? 1 : b.sizeBytes < a.sizeBytes ? -1 : 0));
  }

  function buildQueryWork(r: ReturnType<typeof fromBinary<typeof QueryWorkRequestSchema>>) {
    const days = r.days > 0 ? r.days : 7;
    const todayMidnightUtc = Math.floor(nowSec() / 86400) * 86400;
    let startDaySec = todayMidnightUtc - (days - 1) * 86400;
    if (r.firstDay && /^\d{4}-\d{2}-\d{2}$/.test(r.firstDay)) {
      const parsed = Date.parse(`${r.firstDay}T00:00:00Z`);
      if (!Number.isNaN(parsed)) startDaySec = Math.floor(parsed / 1000);
    }

    interface SyntheticSample {
      dayOffset: number;
      hour: number;
      client: string;
      agent: string;
      machineId: string;
      projectId: string;
      sessions: number;
      done: number;
      turns: number;
      failedTurns: number;
      inputTokens: bigint;
      outputTokens: bigint;
      busySeconds: bigint;
    }

    const samples: SyntheticSample[] = [];
    const agentsCycle = ["claude", "codex", "antigravity"] as const;
    const clientsCycle = ["owner", "demo-client", "her"] as const;
    const machinesCycle = ["demo-mac", "demo-linux"] as const;
    const minOffset = r.previous ? -days : 0;

    // Deterministic rich 18-week+ (and hourly) synthetic workload across machines, agents, and clients
    for (let d = minOffset; d < days; d++) {
      const absDay = Math.floor((startDaySec + d * 86400) / 86400);
      // Skip occasional quiet weekend-like days in longer ranges for natural chart rhythm, except recent 3 days
      if (days > 7 && d < days - 3 && ((absDay + 70000) % 7 === 0)) continue;
      const slots = r.bucket === WorkBucket.HOUR ? [9, 11, 14, 16, 20, 22] : [10, 15];
      for (let sIdx = 0; sIdx < slots.length; sIdx++) {
        const hour = slots[sIdx]!;
        const seed = Math.abs(absDay * 13 + sIdx * 7);
        const agent = agentsCycle[seed % agentsCycle.length]!;
        const client = clientsCycle[(seed + 1) % clientsCycle.length]!;
        const machineId = machinesCycle[seed % machinesCycle.length]!;
        const projectId = "hello-world";
        const sessCount = (seed % 3) + 1;
        const turnCount = sessCount * ((seed % 4) + 2);
        samples.push({
          dayOffset: d,
          hour,
          client,
          agent,
          machineId,
          projectId,
          sessions: sessCount,
          done: sessCount,
          turns: turnCount,
          failedTurns: seed % 11 === 0 ? 1 : 0,
          inputTokens: BigInt(turnCount * (18_500 + (seed % 7) * 4_200)),
          outputTokens: BigInt(turnCount * (3_400 + (seed % 5) * 950)),
          busySeconds: BigInt(turnCount * (32 + (seed % 6) * 11)),
        });
      }
    }

    // Also fold in live sessions in the current workspace
    for (const s of sessions) {
      const createdSec = Number(s.createdAt?.seconds ?? BigInt(nowSec()));
      const d = Math.floor((createdSec - startDaySec) / 86400);
      if (d < minOffset || d >= days) continue;
      const hour = Math.max(0, Math.min(23, Math.floor(((createdSec - startDaySec - d * 86400) % 86400) / 3600)));
      const isDone = s.status === SessionStatus.IDLE || s.status === SessionStatus.ARCHIVED;
      const tc = Math.max(1, s.progress?.turnCount ?? 1);
      samples.push({
        dayOffset: d,
        hour,
        client: s.createdBy || "owner",
        agent: s.agent || "codex",
        machineId: s.machineId || "demo-mac",
        projectId: s.projectId || "hello-world",
        sessions: 1,
        done: isDone ? 1 : 0,
        turns: tc,
        failedTurns: s.status === SessionStatus.CRASHED ? 1 : 0,
        inputTokens: BigInt(tc * 24_000),
        outputTokens: BigInt(tc * 4_800),
        busySeconds: BigInt(tc * 45),
      });
    }

    const f = r.filter;
    const groupDims = new Set(r.groupBy);
    const makeGroup = (s: SyntheticSample) =>
      create(WorkGroupSchema, {
        client: groupDims.has(WorkDimension.CLIENT) ? s.client : "",
        agent: groupDims.has(WorkDimension.AGENT) ? s.agent : "",
        machineId: groupDims.has(WorkDimension.MACHINE) ? s.machineId : "",
        projectId: groupDims.has(WorkDimension.PROJECT) ? s.projectId : "",
      });
    const groupKey = (g: ReturnType<typeof makeGroup>) => `${g.client}|${g.agent}|${g.machineId}|${g.projectId}`;

    const bucketSess = new Map<string, ReturnType<typeof create<typeof SessionCountSchema>>>();
    const rangeSess = new Map<string, ReturnType<typeof create<typeof SessionCountSchema>>>();
    const prevSess = new Map<string, ReturnType<typeof create<typeof SessionCountSchema>>>();
    const bucketTurns = new Map<string, ReturnType<typeof create<typeof TurnCountSchema>>>();
    const rangeTurns = new Map<string, ReturnType<typeof create<typeof TurnCountSchema>>>();
    const prevTurns = new Map<string, ReturnType<typeof create<typeof TurnCountSchema>>>();

    const addSess = (
      map: Map<string, ReturnType<typeof create<typeof SessionCountSchema>>>,
      key: string,
      bucket: number,
      group: ReturnType<typeof makeGroup>,
      s: SyntheticSample,
    ) => {
      const cur = map.get(key);
      if (cur) {
        cur.sessions += s.sessions;
        cur.done += s.done;
      } else {
        map.set(key, create(SessionCountSchema, { bucket, group, sessions: s.sessions, done: s.done }));
      }
    };

    const addTurns = (
      map: Map<string, ReturnType<typeof create<typeof TurnCountSchema>>>,
      key: string,
      bucket: number,
      group: ReturnType<typeof makeGroup>,
      s: SyntheticSample,
    ) => {
      const cur = map.get(key);
      if (cur) {
        cur.turns += s.turns;
        cur.failedTurns += s.failedTurns;
        cur.inputTokens += s.inputTokens;
        cur.outputTokens += s.outputTokens;
        cur.busySeconds += s.busySeconds;
      } else {
        map.set(
          key,
          create(TurnCountSchema, {
            bucket,
            group,
            turns: s.turns,
            failedTurns: s.failedTurns,
            inputTokens: s.inputTokens,
            outputTokens: s.outputTokens,
            busySeconds: s.busySeconds,
          }),
        );
      }
    };

    for (const s of samples) {
      if (f) {
        if (f.client && f.client !== s.client) continue;
        if (f.agent && f.agent !== s.agent) continue;
        if (f.machineId && f.machineId !== s.machineId) continue;
        if (f.projectId && f.projectId !== s.projectId) continue;
      }
      const grp = makeGroup(s);
      const gKey = groupKey(grp);
      if (s.dayOffset < 0) {
        const prevDay = s.dayOffset + days;
        const b = r.bucket === WorkBucket.HOUR ? prevDay * 24 + s.hour : prevDay;
        if (!r.turnsOnly) addSess(prevSess, `${b}:${gKey}`, b, grp, s);
        addTurns(prevTurns, `${b}:${gKey}`, b, grp, s);
      } else {
        const b = r.bucket === WorkBucket.HOUR ? s.dayOffset * 24 + s.hour : s.dayOffset;
        if (!r.turnsOnly) {
          if (r.bucket !== WorkBucket.NONE) addSess(bucketSess, `${b}:${gKey}`, b, grp, s);
          addSess(rangeSess, gKey, 0, grp, s);
        }
        if (r.bucket !== WorkBucket.NONE) addTurns(bucketTurns, `${b}:${gKey}`, b, grp, s);
        addTurns(rangeTurns, gKey, 0, grp, s);
      }
    }

    return create(QueryWorkResponseSchema, {
      sessions: [...bucketSess.values()],
      rangeSessions: [...rangeSess.values()],
      turns: [...bucketTurns.values()],
      rangeTurns: [...rangeTurns.values()],
      previousSessions: [...prevSess.values()],
      previousTurns: [...prevTurns.values()],
      sources: machines.map((m) =>
        create(WorkSourceSchema, {
          machineId: m.machineId,
          live: m.online,
          syncedAt: ts(nowSec()),
        }),
      ),
    });
  }

  function upsertWake(clientId: string, name: string, url?: string): Wake {
    const existingIdx = wakes.findIndex((w) => w.clientId === clientId && w.name === name);
    const ring = create(WakeRingSchema, { at: ts(nowSec()), check: true, status: 200 });
    const prev = existingIdx >= 0 ? wakes[existingIdx]! : undefined;
    const wake = create(WakeSchema, {
      clientId,
      name: name || "default",
      url: url ?? prev?.url ?? "https://hooks.example.com/hermesh/wake",
      state: "on",
      lastRingAt: ts(nowSec()),
      lastStatus: 200,
      recent: [ring, ...(prev?.recent ?? [])].slice(0, 10),
    });
    if (existingIdx >= 0) wakes[existingIdx] = wake;
    else wakes.push(wake);
    return wake;
  }

  function parseTurnItemBlobKey(key: string): { sessionId: string; itemId: string; field: "in" | "out" | "diff" } | null {
    if (!key.startsWith("turnitem:")) return null;
    const rest = key.slice("turnitem:".length);
    const first = rest.indexOf(":");
    const last = rest.lastIndexOf(":");
    if (first <= 0 || last <= first) return null;
    const field = rest.slice(last + 1);
    if (field !== "in" && field !== "out" && field !== "diff") return null;
    return {
      sessionId: rest.slice(0, first),
      itemId: rest.slice(first + 1, last),
      field,
    };
  }

  function migrateSessionOnWorld(req: ReturnType<typeof fromBinary<typeof MigrateSessionRequestSchema>>, migId: string): string | null {
    const srcIdx = sessions.findIndex((s) => s.sessionId === req.sourceSessionId);
    const dstMachine = machines.find((m) => m.machineId === req.targetMachineId);
    if (srcIdx < 0 || !dstMachine) return null;

    const src = sessions[srcIdx]!;
    const srcMachineName = machines.find((m) => m.machineId === src.machineId)?.machineName ?? src.machineId;
    const suffix = Math.floor(Math.random() * 0xffffffff)
      .toString(16)
      .padStart(8, "0");
    const newId = `s_${dstMachine.machineId}_${suffix}`;
    const targetAgent = req.targetModel?.instanceId || src.agent || "claude";
    const stamp = ts(nowSec());

    const migrated = create(SessionSchema, {
      ...src,
      sessionId: newId,
      machineId: dstMachine.machineId,
      projectId: req.targetProjectId || src.projectId,
      agent: targetAgent,
      modelSelection: req.targetModel ?? src.modelSelection,
      status: SessionStatus.IDLE,
      activeRunId: "",
      pendingRequestId: "",
      updatedAt: stamp,
      progress: create(SessionProgressSchema, {
        ...(src.progress ?? create(SessionProgressSchema)),
        pendingQuestion: undefined,
      }),
      lineage: create(SessionLineageSchema, {
        migratedFromSessionId: src.sessionId,
        migratedFromMachineId: src.machineId,
        migratedFromMachineName: srcMachineName,
      }),
    });

    const srcProj = projections.get(src.sessionId);
    const copiedRuns = (srcProj?.runs ?? []).map((r) => create(RunSchema, { ...r, sessionId: newId }));
    const copiedItems = (srcProj?.items ?? []).map((it) => create(TurnItemSchema, { ...it, sessionId: newId }));
    const nextSeq = BigInt(copiedItems.length + 1);
    copiedItems.push(
      create(TurnItemSchema, {
        itemId: `mig-${migId}`,
        sessionId: newId,
        seq: nextSeq,
        kind: TurnItemKind.ENVIRONMENT_MIGRATION,
        status: "completed",
        createdAt: stamp,
        updatedAt: stamp,
        migration: create(EnvironmentMigrationInfoSchema, {
          fromMachineId: src.machineId,
          fromMachineName: srcMachineName,
          toMachineId: dstMachine.machineId,
          toMachineName: dstMachine.machineName,
          fromAgent: src.agent,
          toAgent: targetAgent,
          fromSessionId: src.sessionId,
          branch: src.branch,
        }),
      }),
    );

    const prompt = req.queuedPrompt.trim();
    if (prompt.length > 0) {
      const runId = `r-mig-${migId}`;
      copiedRuns.push(
        create(RunSchema, {
          runId,
          sessionId: newId,
          ordinal: copiedRuns.length + 1,
          status: RunStatus.COMPLETED,
          author: create(ActorSchema, { kind: ActorKind.OWNER, id: "owner" }),
          prompt,
          createdAt: stamp,
          startedAt: stamp,
          completedAt: stamp,
        }),
      );
      copiedItems.push(
        create(TurnItemSchema, {
          itemId: `${runId}-u`,
          sessionId: newId,
          runId,
          seq: nextSeq + 1n,
          kind: TurnItemKind.USER_MESSAGE,
          status: "completed",
          actor: create(ActorSchema, { kind: ActorKind.OWNER, id: "owner" }),
          text: prompt,
          createdAt: stamp,
          updatedAt: stamp,
        }),
        create(TurnItemSchema, {
          itemId: `${runId}-a`,
          sessionId: newId,
          runId,
          seq: nextSeq + 2n,
          kind: TurnItemKind.ASSISTANT_MESSAGE,
          status: "completed",
          text: `Continued on **${dstMachine.machineName}**: ${prompt}`,
          createdAt: stamp,
          updatedAt: stamp,
        }),
      );
      if (migrated.progress) {
        migrated.progress.turnCount += 1;
      }
    }

    sessions[srcIdx] = create(SessionSchema, {
      ...src,
      status: SessionStatus.ARCHIVED,
      pinned: false,
      archivedAt: stamp,
      updatedAt: stamp,
      lineage: create(SessionLineageSchema, {
        ...(src.lineage ?? create(SessionLineageSchema)),
        migratedToSessionId: newId,
        migratedToMachineId: dstMachine.machineId,
      }),
    });
    if (srcProj) srcProj.session = sessions[srcIdx];

    sessions.unshift(migrated);
    projections.set(
      newId,
      create(SessionProjectionSchema, {
        session: migrated,
        runs: copiedRuns,
        items: copiedItems,
        checkpoints: srcProj?.checkpoints ?? [],
      }),
    );
    broadcastWorld();
    return newId;
  }

  const transport: FfiTransport = {
    async unary(rawMethod: string, reqBytes: Uint8Array): Promise<ArrayBuffer> {
      const method = rawMethod.startsWith(SESSION_SERVICE_PREFIX)
        ? rawMethod.slice(SESSION_SERVICE_PREFIX.length)
        : rawMethod.replace(/^\/hermesh\.local\.v1\.LocalService\//, "");

      switch (method) {
        // --- Status, Profiles, Onboarding & Erase ---
        case "GetStatus":
          syncLocalizedAccountNames();
          return toAb(toBinary(GetStatusResponseSchema, status));
        case "ListProfiles":
          return toAb(toBinary(ListProfilesResponseSchema, create(ListProfilesResponseSchema, { profiles })));
        case "SwitchProfile": {
          const r = fromBinary(SwitchProfileRequestSchema, reqBytes);
          for (const p of profiles) {
            p.current = p.id === r.id;
            if (p.current) {
              status.ownerId = p.ownerId;
              status.relayUrl = p.relayUrl;
              status.account = p.account;
              status.signedOut = p.signedOut;
            }
          }
          broadcastWorld();
          return toAb(toBinary(SwitchProfileResponseSchema, create(SwitchProfileResponseSchema)));
        }
        case "AddProfile": {
          const id = `profile-${profiles.length + 1}`;
          profiles.push(
            create(ProfileSchema, {
              id,
              ownerId: `demo-owner-${profiles.length + 1}`,
              relayUrl: status.relayUrl,
              account: `Workspace ${profiles.length + 1}`,
              current: false,
            }),
          );
          return toAb(toBinary(AddProfileResponseSchema, create(AddProfileResponseSchema, { id })));
        }
        case "SignOut":
          status.signedOut = true;
          broadcastWorld();
          return toAb(toBinary(SignOutResponseSchema, create(SignOutResponseSchema)));
        case "SignIn": {
          const r = fromBinary(SignInRequestSchema, reqBytes);
          status.signedOut = false;
          if (r.account) status.account = r.account;
          broadcastWorld();
          return toAb(toBinary(SignInResponseSchema, create(SignInResponseSchema)));
        }
        case "Setup": {
          const r = fromBinary(SetupRequestSchema, reqBytes);
          status.initialized = true;
          if (r.relayUrl) status.relayUrl = r.relayUrl;
          if (r.account) status.account = r.account;
          broadcastWorld();
          return toAb(
            toBinary(
              SetupResponseSchema,
              create(SetupResponseSchema, { ownerId: status.ownerId, connectAddress: status.relayUrl }),
            ),
          );
        }
        case "RequestJoin":
          return toAb(
            toBinary(
              RequestJoinResponseSchema,
              create(RequestJoinResponseSchema, {
                code: "839201",
                verificationCode: "4K9P-2M7X-8Q1W",
                expiresAt: ts(nowSec() + 600),
                pairingLink: "https://hermesh.io/join#code=839201",
              }),
            ),
          );
        case "WaitJoin":
          return toAb(
            toBinary(
              WaitJoinResponseSchema,
              create(WaitJoinResponseSchema, {
                done: true,
                approvedBy: "MacBook Pro",
                devices,
                matchRequired: false,
              }),
            ),
          );
        case "ConfirmJoin":
          return toAb(
            toBinary(
              ConfirmJoinResponseSchema,
              create(ConfirmJoinResponseSchema, { ownerId: status.ownerId, connectAddress: status.relayUrl }),
            ),
          );
        case "CompleteSigningRequest":
          return toAb(toBinary(CompleteSigningRequestResponseSchema, create(CompleteSigningRequestResponseSchema)));
        case "LookupPairing": {
          const r = fromBinary(LookupPairingRequestSchema, reqBytes);
          const found =
            pairings.find((p) => p.code === r.code) ??
            create(PairingDetailsSchema, {
              kind: PairingKind.MACHINE,
              code: r.code,
              verificationCode: "7H4K-9M2P-3X8Q",
              subjectId: `subject-${r.code}`,
              confirmed: true,
              label: "Demo MacBook",
              platform: "macos",
              expiresAt: ts(nowSec() + 86400),
            });
          return toAb(toBinary(LookupPairingResponseSchema, create(LookupPairingResponseSchema, { details: found })));
        }
        case "CreateJoinInvite":
          return toAb(
            toBinary(
              CreateJoinInviteResponseSchema,
              create(CreateJoinInviteResponseSchema, {
                link: "https://hermesh.io/join#invite=demo-join-invite",
                expiresAt: ts(nowSec() + 86400),
              }),
            ),
          );
        case "ListPairingRequests":
          return toAb(
            toBinary(ListPairingRequestsResponseSchema, create(ListPairingRequestsResponseSchema, { pairings })),
          );
        case "ApproveClientPairing": {
          const r = fromBinary(ApproveClientPairingRequestSchema, reqBytes);
          const idx = pairings.findIndex((p) => p.code === r.code);
          const found = idx >= 0 ? pairings.splice(idx, 1)[0] : undefined;
          const newClient = create(ClientSchema, {
            clientId: found?.subjectId || `client-${Date.now()}`,
            grantId: `grant-${Date.now()}`,
            label: r.spec?.label || found?.label || "Claude",
            online: true,
            grantVersion: 1n,
            expiresAt: ts(nowSec() + (r.spec?.ttlDays || 30) * 86400),
            spec:
              r.spec ??
              create(GrantSpecSchema, {
                label: "Claude",
                machineIds: ["*"],
                projectIds: ["*"],
                agents: ["*"],
                ttlDays: 30,
              }),
          });
          clients.push(newClient);
          broadcastWorld();
          return toAb(
            toBinary(
              ApproveClientPairingResponseSchema,
              create(ApproveClientPairingResponseSchema, {
                clientId: newClient.clientId,
                grantId: newClient.grantId,
              }),
            ),
          );
        }
        case "ApproveMachinePairing": {
          const r = fromBinary(ApproveMachinePairingRequestSchema, reqBytes);
          const idx = pairings.findIndex((p) => p.code === r.code);
          if (idx >= 0) pairings.splice(idx, 1);
          const id = `demo-mac-${machines.length + 1}`;
          machines.push(makeMachine(id, r.machineName || "MacBook Pro", "darwin/arm64", false));
          broadcastWorld();
          return toAb(
            toBinary(
              ApproveMachinePairingResponseSchema,
              create(ApproveMachinePairingResponseSchema, { machineId: id, matchCode: "42" }),
            ),
          );
        }
        case "ApproveDevicePairing": {
          const r = fromBinary(ApproveDevicePairingRequestSchema, reqBytes);
          const idx = pairings.findIndex((p) => p.code === r.code);
          const p = idx >= 0 ? pairings.splice(idx, 1)[0] : undefined;
          const keyId = `dev-${Date.now()}`;
          devices.push(
            create(DeviceSchema, {
              keyId,
              label: p?.label || "MatePad Pro",
              platform: "harmonyos",
              thisDevice: false,
            }),
          );
          broadcastWorld();
          return toAb(
            toBinary(
              ApproveDevicePairingResponseSchema,
              create(ApproveDevicePairingResponseSchema, { keyId, matchCode: "42" }),
            ),
          );
        }
        case "ListDevices":
          return toAb(toBinary(ListDevicesResponseSchema, create(ListDevicesResponseSchema, { devices })));
        case "RemoveDevice": {
          const r = fromBinary(RemoveDeviceRequestSchema, reqBytes);
          const idx = devices.findIndex((d) => d.keyId === r.keyId);
          if (idx >= 0) {
            devices.splice(idx, 1);
            broadcastWorld();
          }
          return toAb(
            toBinary(
              RemoveDeviceResponseSchema,
              create(RemoveDeviceResponseSchema, {
                reissuedMachines: machines.length,
                reissuedGrants: clients.length,
              }),
            ),
          );
        }
        case "RegisterPush":
          return toAb(toBinary(RegisterPushResponseSchema, create(RegisterPushResponseSchema)));
        case "ReportActivity": {
          const r = fromBinary(ReportActivityRequestSchema, reqBytes);
          activity = create(ActivitySchema, { on: r.awake, inUseElsewhere: false, alerts: r.alerts });
          return toAb(
            toBinary(ReportActivityResponseSchema, create(ReportActivityResponseSchema, { inUse: r.awake })),
          );
        }
        case "SetAccountName": {
          const r = fromBinary(SetAccountNameRequestSchema, reqBytes);
          customAccountName = r.name;
          status.account = r.name;
          sharing.accountName = r.name;
          broadcastWorld();
          return toAb(
            toBinary(SetAccountNameResponseSchema, create(SetAccountNameResponseSchema, { name: r.name })),
          );
        }
        case "SetMCPAllowed": {
          const r = fromBinary(SetMCPAllowedRequestSchema, reqBytes);
          status.mcpAllowed = r.allowed;
          broadcastWorld();
          return toAb(
            toBinary(
              SetMCPAllowedResponseSchema,
              create(SetMCPAllowedResponseSchema, {
                acks: machines.map((m) =>
                  create(MachineAckSchema, { machineId: m.machineId, machineName: m.machineName, ok: true }),
                ),
              }),
            ),
          );
        }
        case "GetDiagnostics":
          return toAb(
            toBinary(
              GetDiagnosticsResponseSchema,
              create(GetDiagnosticsResponseSchema, {
                text: [
                  "Hermesh 1.0.0 (HarmonyOS NEXT Demo Mode)",
                  "Relay: https://relay.hermesh.io (connected, RTT 11 ms)",
                  "Machines: Mac mini (darwin/arm64, online), Linux Studio (linux/amd64, online)",
                  "Providers: Claude Code 1.0.24, Codex 0.42.0, Antigravity 1.8.0",
                ].join("\n"),
              }),
            ),
          );
        case "Leave":
          return toAb(toBinary(LeaveResponseSchema, create(LeaveResponseSchema)));
        case "EraseEverything": {
          currentEraseId = `erase-demo-${Date.now()}`;
          status.erased = create(ErasedSchema, {
            eraseId: currentEraseId,
            at: ts(nowSec()),
            by: "HUAWEI Mate",
          });
          broadcastWorld();
          return toAb(
            toBinary(
              EraseEverythingResponseSchema,
              create(EraseEverythingResponseSchema, { eraseId: currentEraseId }),
            ),
          );
        }
        case "EraseStatus": {
          const items = [
            ...machines.map((m) =>
              create(EraseItemSchema, {
                kind: "machine",
                name: m.machineName,
                thisDevice: false,
                done: true,
                online: m.online,
              }),
            ),
            ...devices.map((d) =>
              create(EraseItemSchema, {
                kind: "device",
                name: d.label,
                thisDevice: d.thisDevice,
                done: true,
                online: true,
              }),
            ),
          ];
          return toAb(
            toBinary(
              EraseStatusResponseSchema,
              create(EraseStatusResponseSchema, { account: status.account, items }),
            ),
          );
        }
        case "FinishErase":
          currentEraseId = "";
          status.erased = undefined;
          broadcastWorld();
          return toAb(toBinary(FinishEraseResponseSchema, create(FinishEraseResponseSchema)));

        // --- Machines, Providers, Folders, Repos, Workspaces & Projects ---
        case "ListMachines":
          return toAb(toBinary(ListMachinesResponseSchema, create(ListMachinesResponseSchema, { machines })));
        case "RenameMachine": {
          const r = fromBinary(RenameMachineRequestSchema, reqBytes);
          const m = machines.find((x) => x.machineId === r.machineId);
          if (m) {
            m.machineName = r.machineName;
            if (m.status) m.status.name = r.machineName;
            broadcastWorld();
          }
          return toAb(toBinary(RenameMachineResponseSchema, create(RenameMachineResponseSchema)));
        }
        case "SetMachinePaused": {
          const r = fromBinary(SetMachinePausedRequestSchema, reqBytes);
          const m = machines.find((x) => x.machineId === r.machineId);
          if (m?.status) {
            m.status.paused = r.paused;
            broadcastWorld();
          }
          return toAb(toBinary(SetMachinePausedResponseSchema, create(SetMachinePausedResponseSchema)));
        }
        case "UpdateMachine": {
          const r = fromBinary(UpdateMachineRequestSchema, reqBytes);
          const m = machines.find((x) => x.machineId === r.machineId);
          if (m?.status) {
            const phase = r.whenIdle && m.status.runningSessions > 0 ? "waiting" : "updating";
            m.status.update = create(MachineUpdateStatusSchema, {
              supported: true,
              phase,
              immediate: !r.whenIdle,
            });
            broadcastWorld();
          }
          return toAb(toBinary(UpdateMachineResponseSchema, create(UpdateMachineResponseSchema)));
        }
        case "RemoveMachine": {
          const r = fromBinary(RemoveMachineRequestSchema, reqBytes);
          const idx = machines.findIndex((m) => m.machineId === r.machineId);
          if (idx >= 0) {
            machines.splice(idx, 1);
            for (let i = projects.length - 1; i >= 0; i--) {
              if (projects[i]?.machineId === r.machineId) projects.splice(i, 1);
            }
            broadcastWorld();
          }
          return toAb(toBinary(RemoveMachineResponseSchema, create(RemoveMachineResponseSchema)));
        }
        case "SetMachineMaxRuntimeMode": {
          const r = fromBinary(SetMachineMaxRuntimeModeRequestSchema, reqBytes);
          const m = machines.find((x) => x.machineId === r.machineId);
          if (m?.status) {
            m.status.maxRuntimeMode = r.mode;
            broadcastWorld();
          }
          return toAb(
            toBinary(SetMachineMaxRuntimeModeResponseSchema, create(SetMachineMaxRuntimeModeResponseSchema)),
          );
        }
        case "CheckAgents": {
          for (const m of machines) {
            for (const a of m.status?.agents ?? []) {
              if (a.limits) a.limits.observedAt = ts(nowSec());
            }
          }
          broadcastWorld();
          return toAb(toBinary(CheckAgentsResponseSchema, create(CheckAgentsResponseSchema)));
        }
        case "TestMachineAgent": {
          const r = fromBinary(TestMachineAgentRequestSchema, reqBytes);
          return toAb(
            toBinary(
              TestAgentResponseSchema,
              create(TestAgentResponseSchema, {
                ok: true,
                reply: L(`Hello from ${r.agent || "agent"}! Simulated connectivity check passed.`),
                millis: 118,
              }),
            ),
          );
        }
        case "MaintainProvider":
          return toAb(toBinary(MaintainProviderResponseSchema, create(MaintainProviderResponseSchema)));
        case "SetAgentDefaults": {
          const r = fromBinary(SetAgentDefaultsRequestSchema, reqBytes);
          const m = machines.find((x) => x.machineId === r.machineId);
          const agent = m?.status?.agents.find((a) => a.name === r.defaults?.agent);
          if (agent && r.defaults) {
            agent.defaults = r.defaults;
            broadcastWorld();
          }
          return toAb(toBinary(SetAgentDefaultsResponseSchema, create(SetAgentDefaultsResponseSchema)));
        }
        case "SetAgentEnabled": {
          const r = fromBinary(SetAgentEnabledRequestSchema, reqBytes);
          const m = machines.find((x) => x.machineId === r.machineId);
          const agent = m?.status?.agents.find((a) => a.name === r.agent);
          if (agent) {
            agent.disabled = !r.enabled;
            broadcastWorld();
          }
          return toAb(toBinary(SetAgentEnabledResponseSchema, create(SetAgentEnabledResponseSchema)));
        }
        case "SetNetworkProxy": {
          const r = fromBinary(SetNetworkProxyRequestSchema, reqBytes);
          const m = machines.find((x) => x.machineId === r.machineId);
          if (m?.status && r.config) {
            const proxyStatus = create(NetworkProxyStatusSchema, {
              mode: r.config.mode,
              url: r.config.url,
              username: r.config.username,
              hasPassword: r.config.username.length > 0 && (r.config.password.length > 0 || r.config.keepPassword),
              bypassList: [...r.config.bypassList],
            });
            if (!r.agent) {
              m.status.networkProxy = proxyStatus;
            } else {
              const a = m.status.agents.find((ag) => ag.name === r.agent);
              if (a) a.networkProxy = r.config.mode === ProxyMode.UNSPECIFIED ? undefined : proxyStatus;
            }
            broadcastWorld();
          }
          return toAb(toBinary(SetNetworkProxyResponseSchema, create(SetNetworkProxyResponseSchema)));
        }
        case "TestNetworkProxy":
          return toAb(
            toBinary(
              TestNetworkProxyResponseSchema,
              create(TestNetworkProxyResponseSchema, {
                ok: true,
                millis: 64,
                detail: "HTTP/2 TLS 1.3 tunnel verified (simulated)",
              }),
            ),
          );
        case "SetScreenPolicy": {
          const r = fromBinary(SetScreenPolicyRequestSchema, reqBytes);
          const m = machines.find((x) => x.machineId === r.machineId);
          if (m?.status) {
            m.status.screen = create(ScreenStatusSchema, {
              ...(m.status.screen ?? create(ScreenStatusSchema)),
              available: r.enabled,
              off: !r.enabled,
              canControl: r.enabled,
            });
            broadcastWorld();
          }
          return toAb(toBinary(SetScreenPolicyResponseSchema, create(SetScreenPolicyResponseSchema)));
        }
        case "ListMachineRepos": {
          const r = fromBinary(ListMachineReposRequestSchema, reqBytes);
          const allRepos = [
            create(RepoSchema, { path: "~/Projects/hello-world", branch: "main", lastCommit: ts(now - 300) }),
            create(RepoSchema, { path: "~/Projects/harmony-next-ui", branch: "feat/arkui", lastCommit: ts(now - 3600) }),
            create(RepoSchema, { path: "~/Projects/playground", branch: "main", lastCommit: ts(now - 86400) }),
          ];
          const filtered = r.under ? allRepos.filter((repo) => repo.path.startsWith(r.under)) : allRepos;
          return toAb(
            toBinary(ListMachineReposResponseSchema, create(ListMachineReposResponseSchema, { repos: filtered })),
          );
        }
        case "ListMachineFolders": {
          const r = fromBinary(ListMachineFoldersRequestSchema, reqBytes);
          const normPath = r.path.trim() || "~";
          const created = customFolders.get(`${r.machineId}:${normPath}`) ?? [];
          let baseFolders: Array<{ name: string; path: string; repo?: boolean; branch?: string }> = [];
          if (normPath === "/") {
            baseFolders = [{ name: "Demo", path: "~" }];
          } else if (normPath === "~") {
            baseFolders = [
              { name: "Projects", path: "~/Projects" },
              { name: "Documents", path: "~/Documents" },
            ];
            if (r.hidden) {
              baseFolders.push({ name: ".hermesh", path: "~/.hermesh" }, { name: ".config", path: "~/.config" });
            }
          } else if (normPath === "~/Projects" || normPath === "/Demo/Projects") {
            baseFolders = [
              { name: "hello-world", path: "~/Projects/hello-world", repo: true, branch: "main" },
              { name: "harmony-next-ui", path: "~/Projects/harmony-next-ui", repo: true, branch: "feat/arkui" },
              { name: "playground", path: "~/Projects/playground", repo: true, branch: "main" },
            ];
          } else if (normPath.endsWith("hello-world")) {
            baseFolders = [{ name: "src", path: `${normPath}/src` }];
            if (r.hidden) baseFolders.push({ name: ".git", path: `${normPath}/.git` });
          }
          for (const extra of created) {
            baseFolders.push({
              name: extra.name,
              path: `${normPath.replace(/\/+$/, "")}/${extra.name}`,
              repo: extra.repo,
              branch: extra.repo ? "main" : "",
            });
          }
          const isRepo =
            normPath.endsWith("hello-world") ||
            normPath.endsWith("harmony-next-ui") ||
            normPath.endsWith("playground");
          return toAb(
            toBinary(
              ListFoldersResponseSchema,
              create(ListFoldersResponseSchema, {
                path: normPath,
                fullPath: normPath.startsWith("~") ? `/Demo${normPath.slice(1)}` : normPath,
                repo: isRepo,
                branch: isRepo ? "main" : "",
                defaultBranch: isRepo ? "main" : "",
                branches: isRepo ? ["main", "hermesh/welcome-page"] : [],
                folders: baseFolders.map((f) =>
                  create(FolderSchema, {
                    name: f.name,
                    path: f.path,
                    repo: f.repo === true,
                    branch: f.branch ?? "",
                  }),
                ),
              }),
            ),
          );
        }
        case "CreateMachineFolder": {
          const r = fromBinary(CreateMachineFolderRequestSchema, reqBytes);
          const parent = r.parent.trim() || "~/Projects";
          const key = `${r.machineId}:${parent}`;
          const list = customFolders.get(key) ?? [];
          if (!list.some((x) => x.name === r.name)) {
            list.push({ name: r.name, repo: r.gitInit });
            customFolders.set(key, list);
          }
          return toAb(toBinary(CreateMachineFolderResponseSchema, create(CreateMachineFolderResponseSchema)));
        }
        case "ListWorkspaces": {
          const r = fromBinary(ListWorkspacesRequestSchema, reqBytes);
          const mid = r.machineId || "demo-mac";
          const compacted = compactedMachines.has(mid);
          const dbBytes = 620_000_000n;
          const blobsBytes = compacted ? 0n : 3_100_000_000n;
          const logsBytes = compacted ? 0n : 1_100_000_000n;
          const diskFree = 64_000_000_000n + (compacted ? DEMO_RECLAIMABLE_BYTES : 0n);
          return toAb(
            toBinary(
              ListWorkspacesResponseSchema,
              create(ListWorkspacesResponseSchema, {
                workspaces: buildDemoWorkspaces(mid),
                scannedAt: ts(nowSec()),
                autoRelease: autoReleaseByMachine.get(mid) ?? false,
                diskFreeBytes: diskFree,
                diskTotalBytes: 500_000_000_000n,
                data: create(MachineDataStorageSchema, {
                  dataDir: "~/.hermesh/machine",
                  databaseBytes: dbBytes,
                  blobsBytes,
                  backupsAndLogsBytes: logsBytes,
                  totalBytes: dbBytes + blobsBytes + logsBytes,
                  reclaimableBytes: compacted ? 0n : DEMO_RECLAIMABLE_BYTES,
                  diskFreeBytes: diskFree,
                  diskTotalBytes: 500_000_000_000n,
                }),
                cleanup: cleanupByMachine.get(mid),
              }),
            ),
          );
        }
        case "ReleaseWorkspaces": {
          const r = fromBinary(ReleaseWorkspacesRequestSchema, reqBytes);
          const mid = r.machineId || "demo-mac";
          if (r.cancel) {
            const prev = cleanupByMachine.get(mid);
            if (prev) {
              const canceled = create(StorageCleanupStatusSchema, {
                ...prev,
                phase: StorageCleanupPhase.CANCELED,
                updatedUnixMs: BigInt(Date.now()),
              });
              cleanupByMachine.set(mid, canceled);
            }
            return toAb(
              toBinary(
                ReleaseWorkspacesResponseSchema,
                create(ReleaseWorkspacesResponseSchema, { cleanup: cleanupByMachine.get(mid) }),
              ),
            );
          }
          const rows = buildDemoWorkspaces(mid);
          const canRelease = (w: MachineWorkspace) =>
            w.block === WorkspaceBlock.UNSPECIFIED ||
            (r.force && (w.block === WorkspaceBlock.CHANGES || w.block === WorkspaceBlock.LOCAL_FILES)) ||
            (r.allowUnverified && w.block === WorkspaceBlock.UNVERIFIED);

          const results = r.sessionIds.map((sid) => {
            const w = rows.find((x) => x.sessionId === sid);
            const ok = w !== undefined && canRelease(w);
            if (ok) releasedWorkspaces.add(sid);
            return create(WorkspaceReleaseSchema, {
              sessionId: sid,
              released: ok,
              block: w?.block ?? WorkspaceBlock.UNSPECIFIED,
              blockPath: w?.blockPath ?? "",
            });
          });
          let freedDataBytes = 0n;
          if (r.compactData && !compactedMachines.has(mid)) {
            compactedMachines.add(mid);
            freedDataBytes = DEMO_RECLAIMABLE_BYTES;
          }
          const completedCleanup = r.async
            ? create(StorageCleanupStatusSchema, {
                jobId: `clean-${Date.now()}`,
                phase: StorageCleanupPhase.COMPLETED,
                totalWorktrees: r.sessionIds.length,
                completedWorktrees: r.sessionIds.length,
                releasedWorktrees: results.filter((x) => x.released).length,
                keptWorktrees: results.filter((x) => !x.released).length,
                freedBytes: freedDataBytes,
                updatedUnixMs: BigInt(Date.now()),
              })
            : cleanupByMachine.get(mid);
          if (completedCleanup) cleanupByMachine.set(mid, completedCleanup);
          return toAb(
            toBinary(
              ReleaseWorkspacesResponseSchema,
              create(ReleaseWorkspacesResponseSchema, {
                results,
                freedDataBytes,
                cleanup: completedCleanup,
              }),
            ),
          );
        }
        case "SetWorkspacePolicy": {
          const r = fromBinary(SetWorkspacePolicyRequestSchema, reqBytes);
          autoReleaseByMachine.set(r.machineId, r.autoRelease);
          return toAb(toBinary(SetWorkspacePolicyResponseSchema, create(SetWorkspacePolicyResponseSchema)));
        }
        case "ListProjects": {
          const r = fromBinary(ListProjectsRequestSchema, reqBytes);
          const filtered = r.machineId ? projects.filter((p) => p.machineId === r.machineId) : projects;
          return toAb(
            toBinary(ListProjectsResponseSchema, create(ListProjectsResponseSchema, { projects: filtered })),
          );
        }
        case "AddProject": {
          const r = fromBinary(AddProjectRequestSchema, reqBytes);
          const pid = r.projectId || (r.path.split("/").filter(Boolean).pop() ?? "project");
          const existingIdx = projects.findIndex((p) => p.machineId === r.machineId && p.projectId === pid);
          const proj = create(ProjectSchema, {
            machineId: r.machineId || "demo-mac",
            projectId: pid,
            path: r.path,
            defaultBaseRef: r.defaultBaseRef || "main",
            workspace: r.workspace || Workspace.WORKTREE,
            description: r.description,
            agents: r.agents.length > 0 ? [...r.agents] : ["claude", "codex", "antigravity"],
            repo: true,
          });
          if (existingIdx >= 0) projects[existingIdx] = proj;
          else projects.push(proj);
          broadcastWorld();
          return toAb(toBinary(AddProjectResponseSchema, create(AddProjectResponseSchema)));
        }
        case "RemoveProject": {
          const r = fromBinary(RemoveProjectRequestSchema, reqBytes);
          const idx = projects.findIndex((p) => p.machineId === r.machineId && p.projectId === r.projectId);
          if (idx >= 0) {
            projects.splice(idx, 1);
            broadcastWorld();
          }
          return toAb(toBinary(RemoveProjectResponseSchema, create(RemoveProjectResponseSchema)));
        }
        case "SetProjectGroup": {
          const r = fromBinary(SetProjectGroupRequestSchema, reqBytes);
          if (r.group) {
            const existingIdx = projects.findIndex(
              (p) => p.machineId === r.machineId && p.projectId === r.group!.projectId,
            );
            const grpProj = create(ProjectSchema, {
              machineId: r.machineId,
              projectId: r.group.projectId,
              description: r.group.description,
              members: [...r.group.members],
              workspace: Workspace.WORKTREE,
              agents: ["claude", "codex", "antigravity"],
            });
            if (existingIdx >= 0) projects[existingIdx] = grpProj;
            else projects.push(grpProj);
            broadcastWorld();
          }
          return toAb(toBinary(SetProjectGroupResponseSchema, create(SetProjectGroupResponseSchema)));
        }
        case "ListProjectPictures": {
          const _r = fromBinary(ListProjectPicturesRequestSchema, reqBytes);
          void _r;
          const pngBytes = base64Decode(DEMO_OFFICE_PNG_BASE64);
          return toAb(
            toBinary(
              ListProjectPicturesResponseSchema,
              create(ListProjectPicturesResponseSchema, {
                pictures: [
                  create(ProjectPictureSchema, {
                    picture: "logo.png",
                    mediaType: "image/png",
                    data: pngBytes,
                    path: "assets/logo.png",
                  }),
                ],
              }),
            ),
          );
        }
        case "GetProjectPicture": {
          const r = fromBinary(GetProjectPictureRequestSchema, reqBytes);
          return toAb(
            toBinary(
              ProjectPictureSchema,
              create(ProjectPictureSchema, {
                picture: r.picture || "logo.png",
                mediaType: "image/png",
                data: base64Decode(DEMO_OFFICE_PNG_BASE64),
                path: `assets/${r.picture || "logo.png"}`,
              }),
            ),
          );
        }
        case "SetProjectIcon": {
          const r = fromBinary(SetProjectIconRequestSchema, reqBytes);
          const icon = r.icon ?? create(ProjectIconSchema, { color: 1, chosenAt: ts(nowSec()) });
          const proj = projects.find((p) => p.machineId === r.machineId && p.projectId === r.projectId);
          if (proj) {
            proj.icon = icon;
            broadcastWorld();
          }
          return toAb(toBinary(SetProjectIconResponseSchema, create(SetProjectIconResponseSchema, { icon })));
        }

        // --- Clients & Wakes ---
        case "ListClients":
          return toAb(toBinary(ListClientsResponseSchema, create(ListClientsResponseSchema, { clients })));
        case "UpdateClient": {
          const r = fromBinary(UpdateClientRequestSchema, reqBytes);
          const c = clients.find((x) => x.grantId === r.grantId);
          let nextVersion = 2n;
          if (c) {
            if (r.spec) c.spec = r.spec;
            c.grantVersion += 1n;
            nextVersion = c.grantVersion;
            broadcastWorld();
          }
          return toAb(
            toBinary(
              UpdateClientResponseSchema,
              create(UpdateClientResponseSchema, {
                grantVersion: nextVersion,
                acks: machines.map((m) =>
                  create(MachineAckSchema, { machineId: m.machineId, machineName: m.machineName, ok: true }),
                ),
              }),
            ),
          );
        }
        case "RenameClient": {
          const r = fromBinary(RenameClientRequestSchema, reqBytes);
          const c = clients.find((x) => x.grantId === r.grantId);
          let nextVersion = 2n;
          if (c) {
            c.label = r.label;
            if (r.icon !== undefined) c.icon = r.icon;
            if (r.image.byteLength > 0) c.image = r.image;
            c.grantVersion += 1n;
            nextVersion = c.grantVersion;
            broadcastWorld();
          }
          return toAb(
            toBinary(RenameClientResponseSchema, create(RenameClientResponseSchema, { grantVersion: nextVersion })),
          );
        }
        case "RevokeClient": {
          const r = fromBinary(RevokeClientRequestSchema, reqBytes);
          const idx = clients.findIndex((c) => c.grantId === r.grantId);
          if (idx >= 0) {
            clients.splice(idx, 1);
            broadcastWorld();
          }
          return toAb(toBinary(RevokeClientResponseSchema, create(RevokeClientResponseSchema)));
        }
        case "ListWakes": {
          const r = fromBinary(ListWakesRequestSchema, reqBytes);
          const filtered = r.clientId ? wakes.filter((w) => w.clientId === r.clientId) : wakes;
          return toAb(toBinary(ListWakesResponseSchema, create(ListWakesResponseSchema, { wakes: filtered })));
        }
        case "SetWake": {
          const r = fromBinary(SetWakeRequestSchema, reqBytes);
          const wake = upsertWake(r.clientId || "demo-client", r.name || "default", r.url);
          return toAb(
            toBinary(
              SetWakeResponseSchema,
              create(SetWakeResponseSchema, {
                wake,
                check: create(WakeCheckSchema, { ok: true, status: 200 }),
                signingSecret: "whsec_demo_7f8e9a0b1c2d3e4f",
              }),
            ),
          );
        }
        case "CheckWake": {
          const r = fromBinary(CheckWakeRequestSchema, reqBytes);
          const wake = upsertWake(r.clientId || "demo-client", r.name || "default");
          return toAb(
            toBinary(
              CheckWakeResponseSchema,
              create(CheckWakeResponseSchema, {
                wake,
                check: create(WakeCheckSchema, { ok: true, status: 200 }),
              }),
            ),
          );
        }
        case "ClearWake": {
          const r = fromBinary(ClearWakeRequestSchema, reqBytes);
          const idx = wakes.findIndex((w) => w.clientId === r.clientId && w.name === r.name);
          if (idx >= 0) wakes.splice(idx, 1);
          return toAb(toBinary(ClearWakeResponseSchema, create(ClearWakeResponseSchema)));
        }
        case "OpenWakeLink":
          return toAb(
            toBinary(
              OpenWakeLinkResponseSchema,
              create(OpenWakeLinkResponseSchema, {
                clientId: "demo-client",
                name: "default",
                expiresAt: ts(nowSec() + 900),
              }),
            ),
          );

        // --- Analytics ---
        case "QueryWork": {
          const r = fromBinary(QueryWorkRequestSchema, reqBytes);
          return toAb(toBinary(QueryWorkResponseSchema, buildQueryWork(r)));
        }

        // --- Providers, Sessions, Search, Import, Collaboration & Web Share ---
        case "ListProviders": {
          const r = fromBinary(ListProvidersRequestSchema, reqBytes);
          const machine = machines.find((m) => m.machineId === r.machineId);
          const withHer = Boolean(machine?.her?.enabled || machine?.status?.her?.enabled);
          const disabledSet = new Set(
            (machine?.status?.agents ?? []).filter((a) => a.disabled).map((a) => a.name),
          );
          const providers = buildProviderCatalog(withHer).filter((p) => !disabledSet.has(p.instanceId));
          return toAb(
            toBinary(
              ListProvidersResponseSchema,
              create(ListProvidersResponseSchema, {
                providers,
                maxRuntimeMode: machine?.status?.maxRuntimeMode || RuntimeMode.FULL_ACCESS,
              }),
            ),
          );
        }
        case "ListSessionModels": {
          const catalog = buildProviderCatalog();
          return toAb(
            toBinary(
              ListSessionModelsResponseSchema,
              create(ListSessionModelsResponseSchema, {
                agents: catalog.map((p) =>
                  create(SessionAgentModelsSchema, {
                    instanceId: p.instanceId,
                    driver: p.driver,
                    displayName: p.displayName,
                    models: p.models,
                  }),
                ),
              }),
            ),
          );
        }
        case "ListSessions": {
          const r = fromBinary(ListSessionsRequestSchema, reqBytes);
          const filtered = r.machineId ? sessions.filter((s) => s.machineId === r.machineId) : sessions;
          return toAb(
            toBinary(ListSessionsResponseSchema, create(ListSessionsResponseSchema, { sessions: filtered })),
          );
        }
        case "SearchSessions": {
          const r = fromBinary(SearchSessionsRequestSchema, reqBytes);
          const q = r.query.trim().toLowerCase();
          const hits = [];
          for (const s of sessions) {
            if (r.machineId && s.machineId !== r.machineId) continue;
            if (r.projectId && s.projectId !== r.projectId) continue;
            if (!r.includeArchived && s.status === SessionStatus.ARCHIVED) continue;
            const matches = [];
            if (!q || s.title.toLowerCase().includes(q) || s.branch.toLowerCase().includes(q)) {
              matches.push(
                create(SessionSearchMatchSchema, {
                  turn: 0,
                  kind: "title",
                  snippet: s.title,
                }),
              );
            }
            const proj = projections.get(s.sessionId);
            for (const it of proj?.items ?? []) {
              if (it.text && (!q || it.text.toLowerCase().includes(q))) {
                matches.push(
                  create(SessionSearchMatchSchema, {
                    turn: 1,
                    kind: it.kind === TurnItemKind.USER_MESSAGE ? "user" : "assistant",
                    snippet: it.text.slice(0, 140),
                  }),
                );
              }
            }
            if (matches.length > 0) {
              hits.push(create(SessionSearchHitSchema, { session: s, matches: matches.slice(0, 3) }));
            }
          }
          const limited = r.limit > 0 ? hits.slice(0, r.limit) : hits;
          return toAb(
            toBinary(SearchSessionsResponseSchema, create(SearchSessionsResponseSchema, { hits: limited })),
          );
        }
        case "GetSession": {
          const r = fromBinary(GetSessionRequestSchema, reqBytes);
          const shared = sharing.sharedWithMe.find((x) => x.sessionId === r.sessionId)?.session;
          const proj =
            projections.get(r.sessionId) ??
            create(SessionProjectionSchema, {
              session: sessions.find((s) => s.sessionId === r.sessionId) ?? shared,
            });
          return toAb(toBinary(GetSessionResponseSchema, create(GetSessionResponseSchema, { projection: proj })));
        }
        case "StartSession": {
          const r = fromBinary(StartSessionRequestSchema, reqBytes);
          const sessionId = `demo-session-${sessions.length + 1}`;
          const sess = create(SessionSchema, {
            sessionId,
            machineId: r.machineId || "demo-mac",
            projectId: r.projectId || "hello-world",
            title: r.title || "New Task",
            agent: r.modelSelection?.instanceId || "codex",
            modelSelection:
              r.modelSelection ?? create(ModelSelectionSchema, { instanceId: "codex", model: "gpt-5-codex" }),
            status: SessionStatus.RUNNING,
            createdBy: "owner",
            runtimeMode: r.runtimeMode || RuntimeMode.AUTO,
            maxRuntimeMode: RuntimeMode.FULL_ACCESS,
            createdAt: ts(nowSec()),
            updatedAt: ts(nowSec()),
            branch: `hermesh/${sessionId}`,
            workspace: Workspace.WORKTREE,
            activeRunId: "r1",
          });
          sessions.unshift(sess);
          const initialRun = create(RunSchema, {
            runId: "r1",
            sessionId,
            ordinal: 1,
            status: RunStatus.RUNNING,
            author: create(ActorSchema, { kind: ActorKind.OWNER, id: "owner" }),
            createdAt: ts(nowSec()),
            startedAt: ts(nowSec()),
          });
          const proj = create(SessionProjectionSchema, {
            session: sess,
            runs: [initialRun],
            items: [
              create(TurnItemSchema, {
                itemId: `it-${sessionId}-1`,
                sessionId,
                runId: "r1",
                seq: 1n,
                kind: TurnItemKind.USER_MESSAGE,
                status: "completed",
                actor: create(ActorSchema, { kind: ActorKind.OWNER, id: "owner" }),
                text: r.initialPrompt || r.title || "Start task",
                createdAt: ts(nowSec()),
                updatedAt: ts(nowSec()),
              }),
            ],
          });
          projections.set(sessionId, proj);
          broadcastWorld();
          completeSessionTurn(sessionId, "r1", "Hello, HarmonyOS!");
          return toAb(
            toBinary(StartSessionResponseSchema, create(StartSessionResponseSchema, { session: sess, initialRun })),
          );
        }
        case "DispatchMessage": {
          const r = fromBinary(DispatchMessageRequestSchema, reqBytes);
          const proj = projections.get(r.sessionId);
          // Shared session collaboration proposal flow
          if (r.sessionId === "demo-shared-session" && proj) {
            const prop = create(MessageProposalSchema, {
              proposalId: `prop-${Date.now()}`,
              sessionId: r.sessionId,
              revision: 1,
              author: create(ActorSchema, { kind: ActorKind.PERSON, id: status.ownerId, label: status.account }),
              text: r.text,
              status: ProposalStatus.PENDING,
              createdAt: ts(nowSec()),
              updatedAt: ts(nowSec()),
            });
            proj.proposals.push(prop);
            return toAb(
              toBinary(
                DispatchMessageResponseSchema,
                create(DispatchMessageResponseSchema, { session: proj.session, proposal: prop }),
              ),
            );
          }

          let nextRun: Run | undefined = undefined;
          const sessIdx = sessions.findIndex((s) => s.sessionId === r.sessionId);
          if (proj) {
            if (r.intent === DispatchIntent.QUEUE && sessIdx >= 0 && sessions[sessIdx]!.activeRunId.length > 0) {
              nextRun = create(RunSchema, {
                runId: `q-${proj.runs.length + 1}`,
                sessionId: r.sessionId,
                status: RunStatus.QUEUED,
                queueOrder: (proj.runs.length + 1) * 1000,
                author: create(ActorSchema, { kind: ActorKind.OWNER, id: "owner" }),
                prompt: r.text,
                attachments: [...r.attachments],
                createdAt: ts(nowSec()),
              });
              proj.runs.push(nextRun);
              sessions[sessIdx]!.queuedRunCount += 1;
              broadcastWorld();
              return toAb(
                toBinary(
                  DispatchMessageResponseSchema,
                  create(DispatchMessageResponseSchema, { session: sessions[sessIdx], run: nextRun }),
                ),
              );
            }

            const runId = `r${proj.runs.length + 1}`;
            nextRun = create(RunSchema, {
              runId,
              sessionId: r.sessionId,
              ordinal: proj.runs.length + 1,
              status: RunStatus.RUNNING,
              author: create(ActorSchema, { kind: ActorKind.OWNER, id: "owner" }),
              createdAt: ts(nowSec()),
              startedAt: ts(nowSec()),
            });
            proj.runs.push(nextRun);
            const seq = BigInt(proj.items.length + 1);
            proj.items.push(
              create(TurnItemSchema, {
                itemId: `it-${r.sessionId}-${seq}`,
                sessionId: r.sessionId,
                runId,
                seq,
                kind: TurnItemKind.USER_MESSAGE,
                status: "completed",
                actor: create(ActorSchema, { kind: ActorKind.OWNER, id: "owner" }),
                text: r.text,
                createdAt: ts(nowSec()),
                updatedAt: ts(nowSec()),
              }),
            );
            completeSessionTurn(r.sessionId, runId, r.text.slice(0, 40) || "Hello, world!");
          }
          return toAb(
            toBinary(
              DispatchMessageResponseSchema,
              create(DispatchMessageResponseSchema, {
                session: sessIdx >= 0 ? sessions[sessIdx] : undefined,
                run: nextRun,
              }),
            ),
          );
        }
        case "ManageQueue": {
          const r = fromBinary(ManageQueueRequestSchema, reqBytes);
          const proj = projections.get(r.sessionId);
          const sess = sessions.find((s) => s.sessionId === r.sessionId);
          if (proj && sess) {
            if (r.operation === QueueOperation.RESUME_QUEUE) {
              sess.queueHeld = false;
            } else {
              const target = proj.runs.find((x) => x.runId === r.runId && x.status === RunStatus.QUEUED);
              if (target) {
                if (r.operation === QueueOperation.EDIT) {
                  target.prompt = r.text;
                } else if (r.operation === QueueOperation.CANCEL || r.operation === QueueOperation.PROMOTE_TO_STEER) {
                  target.status = RunStatus.CANCELLED;
                  target.completedAt = ts(nowSec());
                } else if (r.operation === QueueOperation.REORDER) {
                  target.queueOrder = 500;
                }
              }
            }
            const queuedRuns = proj.runs
              .filter((x) => x.status === RunStatus.QUEUED)
              .sort((a, b) => a.queueOrder - b.queueOrder);
            sess.queuedRunCount = queuedRuns.length;
            broadcastWorld();
            return toAb(
              toBinary(
                ManageQueueResponseSchema,
                create(ManageQueueResponseSchema, { session: sess, queuedRuns }),
              ),
            );
          }
          return toAb(toBinary(ManageQueueResponseSchema, create(ManageQueueResponseSchema)));
        }
        case "UpdateProposal": {
          const r = fromBinary(UpdateProposalRequestSchema, reqBytes);
          const proj = projections.get(r.sessionId);
          let updated: MessageProposal | undefined = proj?.proposals.find((p) => p.proposalId === r.proposalId);
          if (updated) {
            if (r.change.case === "edit") {
              updated.text = r.change.value.text;
              updated.revision += 1;
            } else if (r.change.case === "withdraw" && r.change.value) {
              updated.status = ProposalStatus.WITHDRAWN;
            } else if (r.change.case === "acknowledge" && r.change.value) {
              updated.acknowledged = true;
            }
            updated.updatedAt = ts(nowSec());
          } else {
            updated = create(MessageProposalSchema, {
              proposalId: r.proposalId,
              sessionId: r.sessionId,
              revision: r.revision + 1,
              status: ProposalStatus.PENDING,
            });
          }
          return toAb(
            toBinary(UpdateProposalResponseSchema, create(UpdateProposalResponseSchema, { proposal: updated })),
          );
        }
        case "ResolveProposal": {
          const r = fromBinary(ResolveProposalRequestSchema, reqBytes);
          const proj = projections.get(r.sessionId);
          const prop = proj?.proposals.find((p) => p.proposalId === r.proposalId);
          let createdRun: Run | undefined = undefined;
          if (prop && proj) {
            prop.status = r.send ? ProposalStatus.SENT : ProposalStatus.DECLINED;
            prop.resolvedBy = create(ActorSchema, { kind: ActorKind.OWNER, id: "owner" });
            prop.resolvedAt = ts(nowSec());
            prop.updatedAt = ts(nowSec());
            if (r.send) {
              const runId = `r-${proj.runs.length + 1}`;
              createdRun = create(RunSchema, {
                runId,
                sessionId: r.sessionId,
                ordinal: proj.runs.length + 1,
                status: RunStatus.COMPLETED,
                author: prop.author,
                approvedBy: prop.resolvedBy,
                prompt: prop.text,
                createdAt: ts(nowSec()),
                startedAt: ts(nowSec()),
                completedAt: ts(nowSec()),
              });
              proj.runs.push(createdRun);
            }
          }
          return toAb(
            toBinary(
              ResolveProposalResponseSchema,
              create(ResolveProposalResponseSchema, {
                session: proj?.session,
                proposal: prop,
                run: createdRun,
              }),
            ),
          );
        }
        case "RespondRuntimeRequest": {
          const r = fromBinary(RespondRuntimeRequestRequestSchema, reqBytes);
          const proj = projections.get(r.sessionId);
          const sessIdx = sessions.findIndex((s) => s.sessionId === r.sessionId);
          let chosen = "Hello, world!";
          const ansEntries = Object.entries(r.answers);
          const pickAnswer = (a: { selectedOptions: string[]; customText: string }) =>
            a.customText.trim() || a.selectedOptions[0] || "";
          const firstAns = r.answers.greeting ?? ansEntries[0]?.[1];
          if (firstAns) {
            chosen = pickAnswer(firstAns) || chosen;
            if (ansEntries.length > 1) {
              const joined = ansEntries
                .map(([, a]) => pickAnswer(a))
                .filter((v) => v.length > 0)
                .join(" / ");
              if (joined.length > 0) chosen = joined;
            }
          }
          if (proj) {
            const reqObj =
              proj.requests.find((q) => q.requestId === r.requestId) ??
              proj.requests.find((q) => q.status === RuntimeRequestStatus.PENDING);
            const runId = reqObj?.runId || sessions[sessIdx]?.activeRunId || "r1";
            let revisePlanFeedback: string | undefined;

            if (reqObj) {
              reqObj.status = RuntimeRequestStatus.RESOLVED;
              reqObj.resolvedAt = ts(nowSec());
              reqObj.resolvedAnswers = { ...r.answers };
              reqObj.resolvedBy = create(ActorSchema, { kind: ActorKind.OWNER, id: "owner" });
              reqObj.resolvedFeedback = r.feedback;

              if (reqObj.kind === RuntimeRequestKind.PLAN_REVIEW) {
                const approved = r.approvePlan === true;
                const declined = r.decline === true || r.decision === ApprovalDecision.DECLINE;
                reqObj.resolvedDecision = approved
                  ? ApprovalDecision.ACCEPT_ONCE
                  : declined
                    ? ApprovalDecision.DECLINE
                    : ApprovalDecision.UNSPECIFIED;
                if (sessIdx >= 0) {
                  sessions[sessIdx] = create(SessionSchema, {
                    ...sessions[sessIdx],
                    interactionMode: approved ? InteractionMode.CODE : InteractionMode.PLAN,
                  });
                }
                if (!approved && !r.decline && !declined) {
                  revisePlanFeedback = r.feedback;
                }
              } else {
                const isDeclined = r.decline || r.decision === ApprovalDecision.DECLINE;
                reqObj.resolvedDecision = isDeclined
                  ? ApprovalDecision.DECLINE
                  : (r.decision || ApprovalDecision.ACCEPT_ONCE);
                reqObj.questionResolution = isDeclined
                  ? QuestionResolution.DECLINED
                  : QuestionResolution.ANSWERED;
              }

              let rtItem = proj.items.find(
                (it) => it.kind === TurnItemKind.RUNTIME_REQUEST && it.requestId === reqObj.requestId,
              );
              if (!rtItem) {
                const seqItem = nextSessionSeq(proj, sessIdx >= 0 ? sessions[sessIdx] : undefined);
                rtItem = create(TurnItemSchema, {
                  itemId: `it-req-${reqObj.requestId}`,
                  sessionId: r.sessionId,
                  runId,
                  seq: seqItem,
                  kind: TurnItemKind.RUNTIME_REQUEST,
                  status: "completed",
                  requestId: reqObj.requestId,
                  createdAt: reqObj.createdAt ?? ts(nowSec()),
                  updatedAt: ts(nowSec()),
                });
                proj.items.push(rtItem);
              }

              const resolvedSeq = nextSessionSeq(proj, sessIdx >= 0 ? sessions[sessIdx] : undefined);
              if (sessIdx >= 0) {
                sessions[sessIdx] = create(SessionSchema, {
                  ...sessions[sessIdx],
                  status: SessionStatus.RUNNING,
                  pendingRequestId: "",
                  updatedAt: ts(nowSec()),
                  progress: updateProgress(sessions[sessIdx].progress, {
                    lastEventSeq: resolvedSeq,
                    pendingQuestion: undefined,
                  }),
                });
                proj.session = sessions[sessIdx];
              }
              emitSessionEvent(
                r.sessionId,
                create(SessionEventSchema, {
                  seq: resolvedSeq,
                  sessionId: r.sessionId,
                  type: "request.resolved",
                  session: sessIdx >= 0 ? sessions[sessIdx] : proj.session,
                  item: rtItem,
                  request: reqObj,
                }),
              );
            }
            completeSessionTurn(
              r.sessionId,
              runId,
              chosen,
              revisePlanFeedback !== undefined ? { revisePlanFeedback } : undefined,
            );
          }
          return toAb(
            toBinary(
              RespondRuntimeRequestResponseSchema,
              create(RespondRuntimeRequestResponseSchema, {
                session: sessIdx >= 0 ? sessions[sessIdx] : undefined,
              }),
            ),
          );
        }
        case "InterruptSession": {
          const r = fromBinary(InterruptSessionRequestSchema, reqBytes);
          const idx = sessions.findIndex((s) => s.sessionId === r.sessionId);
          if (idx >= 0) {
            sessions[idx] = create(SessionSchema, { ...sessions[idx], status: SessionStatus.IDLE, activeRunId: "" });
            broadcastWorld();
          }
          return toAb(
            toBinary(
              InterruptSessionResponseSchema,
              create(InterruptSessionResponseSchema, { session: idx >= 0 ? sessions[idx] : undefined }),
            ),
          );
        }
        case "StopBackgroundTask": {
          const r = fromBinary(StopBackgroundTaskRequestSchema, reqBytes);
          const proj = projections.get(r.sessionId);
          const sess = sessions.find((s) => s.sessionId === r.sessionId);
          const stoppedTasks = [];
          if (proj) {
            for (const t of proj.backgroundTasks) {
              if (t.status === BackgroundTaskStatus.RUNNING && (!r.taskId || t.taskId === r.taskId)) {
                t.status = BackgroundTaskStatus.STOPPED;
                t.completedAt = ts(nowSec());
                stoppedTasks.push(t);
              }
            }
          }
          if (sess) {
            sess.activeBackgroundCount = 0;
            sess.activeDaemonCount = 0;
            broadcastWorld();
          }
          return toAb(
            toBinary(
              StopBackgroundTaskResponseSchema,
              create(StopBackgroundTaskResponseSchema, { session: sess, stoppedTasks }),
            ),
          );
        }
        case "UpdateSession": {
          const r = fromBinary(UpdateSessionRequestSchema, reqBytes);
          const idx = sessions.findIndex((s) => s.sessionId === r.sessionId);
          if (idx >= 0) {
            if (r.title) sessions[idx]!.title = r.title;
            if (r.runtimeMode) sessions[idx]!.runtimeMode = r.runtimeMode;
            if (r.interactionMode) sessions[idx]!.interactionMode = r.interactionMode;
            if (r.modelSelection) sessions[idx]!.modelSelection = r.modelSelection;
            if (r.hasPinned) sessions[idx]!.pinned = r.pinned;
            if (r.hasArchived) {
              sessions[idx]!.status = r.archived ? SessionStatus.ARCHIVED : SessionStatus.IDLE;
            }
            const proj = projections.get(r.sessionId);
            if (proj) proj.session = sessions[idx];
            broadcastWorld();
          }
          return toAb(
            toBinary(UpdateSessionResponseSchema, create(UpdateSessionResponseSchema, { session: sessions[idx] })),
          );
        }
        case "MarkSessionsSeen": {
          const r = fromBinary(MarkSessionsSeenRequestSchema, reqBytes);
          for (const seen of r.sessions) {
            const s = sessions.find((x) => x.sessionId === seen.sessionId);
            if (s) s.seenTurns = Math.max(s.seenTurns, seen.turns);
          }
          return toAb(toBinary(MarkSessionsSeenResponseSchema, create(MarkSessionsSeenResponseSchema)));
        }
        case "DeleteSession": {
          const r = fromBinary(DeleteSessionRequestSchema, reqBytes);
          const idx = sessions.findIndex((s) => s.sessionId === r.sessionId);
          if (idx >= 0) {
            sessions.splice(idx, 1);
            projections.delete(r.sessionId);
            broadcastWorld([r.sessionId]);
          }
          return toAb(toBinary(DeleteSessionResponseSchema, create(DeleteSessionResponseSchema)));
        }
        case "CheckArchive": {
          const r = fromBinary(CheckArchiveRequestSchema, reqBytes);
          const checks = r.sessionIds.map((sid) => {
            const s = sessions.find((x) => x.sessionId === sid);
            const dirtyCount = s?.gitStatus?.state === GitState.DIRTY ? Math.max(1, s.gitStatus.dirtyFiles) : 0;
            return create(ArchiveCheckSchema, {
              sessionId: sid,
              uncommittedFiles: dirtyCount,
              localFiles: dirtyCount > 0 ? [".env.local"] : [],
            });
          });
          return toAb(toBinary(CheckArchiveResponseSchema, create(CheckArchiveResponseSchema, { checks })));
        }
        case "ForkSession": {
          const r = fromBinary(ForkSessionRequestSchema, reqBytes);
          const src = sessions.find((s) => s.sessionId === r.sourceSessionId) ?? sessions[0]!;
          const forkId = `demo-fork-${sessions.length + 1}`;
          const forkedFromOrd =
            r.beforeRunOrdinal > 0
              ? Math.max(0, r.beforeRunOrdinal - 1)
              : r.upToRunOrdinal > 0
                ? r.upToRunOrdinal
                : (src.progress?.turnCount ?? 1);
          const forked = create(SessionSchema, {
            ...src,
            sessionId: forkId,
            machineId: r.machineId || src.machineId,
            title: r.title || `Fork of ${src.title}`,
            status: SessionStatus.IDLE,
            activeRunId: "",
            pendingRequestId: "",
            modelSelection: r.modelSelection ?? src.modelSelection,
            createdAt: ts(nowSec()),
            updatedAt: ts(nowSec()),
            branch: `hermesh/${forkId}`,
            lineage: create(SessionLineageSchema, {
              parentSessionId: src.sessionId,
              forkedFromRunOrdinal: forkedFromOrd,
              relationship: "fork",
            }),
          });
          sessions.unshift(forked);
          const srcProj = projections.get(src.sessionId);
          const keptRuns = (srcProj?.runs ?? []).filter((run) => {
            if (r.beforeRunOrdinal > 0) return run.ordinal < r.beforeRunOrdinal;
            if (r.upToRunOrdinal > 0) return run.ordinal <= r.upToRunOrdinal;
            return true;
          });
          const keptRunIds = new Set(keptRuns.map((run) => run.runId));
          projections.set(
            forkId,
            create(SessionProjectionSchema, {
              session: forked,
              runs: keptRuns.map((run) => create(RunSchema, { ...run, sessionId: forkId })),
              items: (srcProj?.items ?? [])
                .filter((it) => !it.runId || keptRunIds.has(it.runId))
                .map((it) => create(TurnItemSchema, { ...it, sessionId: forkId })),
            }),
          );
          broadcastWorld();
          return toAb(toBinary(ForkSessionResponseSchema, create(ForkSessionResponseSchema, { session: forked })));
        }
        case "RefreshGitStatus": {
          const r = fromBinary(RefreshGitStatusRequestSchema, reqBytes);
          const wanted = new Set(r.sessionIds);
          const matched = sessions.filter(
            (s) => (!r.machineId || s.machineId === r.machineId) && (wanted.size === 0 || wanted.has(s.sessionId)),
          );
          for (const s of matched) {
            if (!s.gitStatus) {
              const branch = s.branch || `hermesh/${s.sessionId}`;
              s.gitStatus = create(GitStatusSchema, {
                state: GitState.PUSHED,
                branch,
                targetRef: `origin/${branch}`,
                headCommit: "91f4c2a",
                headSubject: "feat: update welcome banner",
                repoUrl: "https://github.com/demo/hello-world",
              });
            }
          }
          return toAb(
            toBinary(RefreshGitStatusResponseSchema, create(RefreshGitStatusResponseSchema, { sessions: matched })),
          );
        }
        case "ResolvePullRequests": {
          const r = fromBinary(ResolvePullRequestsRequestSchema, reqBytes);
          const pullRequests = r.refs.map((ref) => {
            const host = ref.host || "github.com";
            const owner = ref.owner || "demo";
            const repo = ref.repo || "hello-world";
            const num = ref.number || 42;
            return create(ResolvedPullRequestSchema, {
              host,
              owner,
              repo,
              number: num,
              url: `https://${host}/${owner}/${repo}/pull/${num}`,
              state: PullRequestState.OPEN,
              title: `PR #${num}: Welcome banner & greeting tests`,
              baseRef: "main",
              headRef: "hermesh/welcome-page",
              found: true,
            });
          });
          return toAb(
            toBinary(
              ResolvePullRequestsResponseSchema,
              create(ResolvePullRequestsResponseSchema, {
                pullRequests,
                knownHosts: ["github.com", "gitlab.com"],
              }),
            ),
          );
        }
        case "ListOutbox":
          return toAb(toBinary(ListOutboxResponseSchema, create(ListOutboxResponseSchema, { entries: [] })));
        case "ListImportableSessions": {
          const r = fromBinary(ListImportableSessionsRequestSchema, reqBytes);
          const q = r.query.trim().toLowerCase();
          const matching = importableCandidates.filter((c) => {
            if (r.instanceId && c.instanceId !== r.instanceId) return false;
            if (r.folder && c.folder !== r.folder) return false;
            if (q && !c.title.toLowerCase().includes(q) && !c.preview.toLowerCase().includes(q)) return false;
            return true;
          });
          const protoSessions = matching.map((c) =>
            create(ImportableSessionSchema, {
              nativeId: c.nativeId,
              title: c.title,
              preview: c.preview,
              updatedAt: ts(c.updatedAt),
              sessionId: c.importedSessionId,
              folder: c.folder,
            }),
          );
          const folder = create(ImportableFolderSchema, {
            path: "/Demo/Projects/hello-world",
            name: "hello-world",
            projectId: "hello-world",
            count: protoSessions.length,
            imported: matching.filter((c) => c.importedSessionId.length > 0).length,
            updatedAt: ts(now - 3600),
            sessions: protoSessions,
          });
          return toAb(
            toBinary(
              ListImportableSessionsResponseSchema,
              create(ListImportableSessionsResponseSchema, {
                sessions: protoSessions,
                folders: protoSessions.length > 0 ? [folder] : [],
                total: protoSessions.length,
                capped: false,
                autoImport: autoImportByInstance.get(r.instanceId || "claude") ?? false,
              }),
            ),
          );
        }
        case "ImportSession": {
          const r = fromBinary(ImportSessionRequestSchema, reqBytes);
          const cand = importableCandidates.find((c) => c.nativeId === r.nativeId) ?? importableCandidates[0]!;
          if (cand.importedSessionId) {
            const existing = sessions.find((s) => s.sessionId === cand.importedSessionId);
            if (existing) {
              return toAb(
                toBinary(
                  ImportSessionResponseSchema,
                  create(ImportSessionResponseSchema, { session: existing, alreadyImported: true }),
                ),
              );
            }
          }
          const newId = `demo-imported-${sessions.length + 1}`;
          cand.importedSessionId = newId;
          const driver = r.instanceId || cand.instanceId || "claude";
          const imported = create(SessionSchema, {
            sessionId: newId,
            machineId: r.machineId || "demo-mac",
            projectId: r.projectId || cand.projectId || "hello-world",
            agent: driver,
            title: cand.title,
            status: SessionStatus.IDLE,
            createdBy: "owner",
            modelSelection: create(ModelSelectionSchema, {
              instanceId: driver,
              model: driver === "codex" ? "gpt-5-codex" : "claude-sonnet-4-5",
            }),
            runtimeMode: RuntimeMode.AUTO,
            maxRuntimeMode: RuntimeMode.FULL_ACCESS,
            createdAt: ts(cand.updatedAt),
            updatedAt: ts(nowSec()),
            workspace: Workspace.WORKTREE,
            importedFrom: create(ImportedFromSchema, { driver, nativeId: cand.nativeId }),
            progress: create(SessionProgressSchema, { turnCount: 1, lastEventSeq: 2n }),
          });
          sessions.unshift(imported);
          projections.set(
            newId,
            create(SessionProjectionSchema, {
              session: imported,
              runs: [
                create(RunSchema, {
                  runId: "r1",
                  sessionId: newId,
                  ordinal: 1,
                  status: RunStatus.COMPLETED,
                  author: create(ActorSchema, { kind: ActorKind.OWNER, id: "owner" }),
                  createdAt: ts(cand.updatedAt),
                  startedAt: ts(cand.updatedAt),
                  completedAt: ts(cand.updatedAt + 30),
                }),
              ],
              items: [
                create(TurnItemSchema, {
                  itemId: `it-${newId}-1`,
                  sessionId: newId,
                  runId: "r1",
                  seq: 1n,
                  kind: TurnItemKind.USER_MESSAGE,
                  status: "completed",
                  actor: create(ActorSchema, { kind: ActorKind.OWNER, id: "owner" }),
                  text: cand.title,
                  createdAt: ts(cand.updatedAt),
                  updatedAt: ts(cand.updatedAt),
                }),
                create(TurnItemSchema, {
                  itemId: `it-${newId}-2`,
                  sessionId: newId,
                  runId: "r1",
                  seq: 2n,
                  kind: TurnItemKind.ASSISTANT_MESSAGE,
                  status: "completed",
                  text: cand.preview,
                  createdAt: ts(cand.updatedAt + 30),
                  updatedAt: ts(cand.updatedAt + 30),
                }),
              ],
            }),
          );
          broadcastWorld();
          return toAb(
            toBinary(
              ImportSessionResponseSchema,
              create(ImportSessionResponseSchema, { session: imported, alreadyImported: false }),
            ),
          );
        }
        case "ImportSessions": {
          const r = fromBinary(ImportSessionsRequestSchema, reqBytes);
          const wantedIds = new Set<string>();
          for (const item of r.items) {
            if (item.wholeFolder) {
              for (const c of importableCandidates) {
                if (!item.exceptNativeIds.includes(c.nativeId)) wantedIds.add(c.nativeId);
              }
            } else {
              for (const nid of item.nativeIds) wantedIds.add(nid);
            }
          }
          if (wantedIds.size === 0) {
            for (const c of importableCandidates) wantedIds.add(c.nativeId);
          }
          const jobItems = [];
          for (const nid of wantedIds) {
            const cand = importableCandidates.find((c) => c.nativeId === nid);
            const title = cand?.title ?? nid;
            let sid = cand?.importedSessionId ?? "";
            if (!sid) {
              sid = `demo-imported-${sessions.length + 1}`;
              if (cand) cand.importedSessionId = sid;
              const driver = r.instanceId || cand?.instanceId || "claude";
              const imported = create(SessionSchema, {
                sessionId: sid,
                machineId: r.machineId || "demo-mac",
                projectId: cand?.projectId || "hello-world",
                agent: driver,
                title,
                status: SessionStatus.IDLE,
                createdBy: "owner",
                runtimeMode: RuntimeMode.AUTO,
                maxRuntimeMode: RuntimeMode.FULL_ACCESS,
                createdAt: ts(nowSec()),
                updatedAt: ts(nowSec()),
                importedFrom: create(ImportedFromSchema, { driver, nativeId: nid }),
              });
              sessions.unshift(imported);
              projections.set(sid, create(SessionProjectionSchema, { session: imported }));
            }
            jobItems.push(
              create(ImportStatusSchema, {
                nativeId: nid,
                title,
                state: ImportState.DONE,
                sessionId: sid,
                projectId: cand?.projectId || "hello-world",
              }),
            );
          }
          latestImportJob = create(ImportJobSchema, {
            jobId: `imp-job-${Date.now()}`,
            instanceId: r.instanceId || "claude",
            total: jobItems.length,
            done: jobItems.length,
            failed: 0,
            running: false,
            stopped: false,
            items: jobItems,
            startedAt: ts(nowSec()),
          });
          broadcastWorld();
          return toAb(
            toBinary(ImportSessionsResponseSchema, create(ImportSessionsResponseSchema, { job: latestImportJob })),
          );
        }
        case "GetImportJob": {
          const r = fromBinary(GetImportJobRequestSchema, reqBytes);
          const job =
            latestImportJob ??
            create(ImportJobSchema, {
              jobId: r.jobId || "imp-job-demo",
              instanceId: "claude",
              total: 0,
              done: 0,
              running: false,
              startedAt: ts(nowSec()),
            });
          return toAb(toBinary(ImportJobSchema, job));
        }
        case "StopImportJob": {
          const r = fromBinary(StopImportJobRequestSchema, reqBytes);
          if (latestImportJob) {
            latestImportJob.running = false;
            latestImportJob.stopped = true;
          } else {
            latestImportJob = create(ImportJobSchema, {
              jobId: r.jobId || "imp-job-demo",
              running: false,
              stopped: true,
            });
          }
          return toAb(toBinary(ImportJobSchema, latestImportJob));
        }
        case "SetAutoImport": {
          const r = fromBinary(SetAutoImportRequestSchema, reqBytes);
          autoImportByInstance.set(r.instanceId || "claude", r.enabled);
          return toAb(toBinary(SetAutoImportResponseSchema, create(SetAutoImportResponseSchema)));
        }
        case "CancelSessionMigration": {
          const r = fromBinary(CancelSessionMigrationRequestSchema, reqBytes);
          if (r.migrationId) cancelledMigrations.add(r.migrationId);
          return toAb(toBinary(CancelSessionMigrationResponseSchema, create(CancelSessionMigrationResponseSchema)));
        }
        case "AbortSessionMigration":
          return toAb(toBinary(AbortSessionMigrationResponseSchema, create(AbortSessionMigrationResponseSchema)));
        case "SyncMigrationIgnoredFiles": {
          const r = fromBinary(SyncMigrationIgnoredFilesRequestSchema, reqBytes);
          const enc = new TextEncoder();
          const synced =
            r.files.length > 0
              ? r.files
              : r.paths.map((p) =>
                  create(SyncedIgnoredFileSchema, {
                    path: p,
                    data: enc.encode("# Demo local environment overrides\n"),
                    mode: 0o644,
                  }),
                );
          return toAb(
            toBinary(
              SyncMigrationIgnoredFilesResponseSchema,
              create(SyncMigrationIgnoredFilesResponseSchema, {
                files: synced,
                syncedCount: synced.length,
              }),
            ),
          );
        }

        // --- Collaboration & Web Share ---
        case "CreateShareInvite":
          return toAb(
            toBinary(
              CreateShareInviteResponseSchema,
              create(CreateShareInviteResponseSchema, {
                link: "https://hermesh.io/s#relay=wss%3A%2F%2Frelay.hermesh.io&owner=demo-owner&offer=offer-new&key=AAAAAAAAAAAAAAAAAAAAAA",
                expiresAt: ts(nowSec() + 7 * 86400),
              }),
            ),
          );
        case "InviteShareByEmail": {
          const r = fromBinary(InviteShareByEmailRequestSchema, reqBytes);
          const already = sharing.emailInvites.some((e) => e.email === r.email && e.sessionId === r.sessionId);
          if (!already) {
            sharing.emailInvites.push(
              create(EmailInviteSchema, {
                offerId: `offer-${Date.now()}`,
                email: r.email,
                expiresAt: ts(nowSec() + 7 * 86400),
                here: true,
                machineId: r.machineId,
                sessionId: r.sessionId,
                role: r.role || ShareRole.OBSERVER,
              }),
            );
            broadcastWorld();
          }
          return toAb(
            toBinary(
              InviteShareByEmailResponseSchema,
              create(InviteShareByEmailResponseSchema, {
                expiresAt: ts(nowSec() + 7 * 86400),
                already,
              }),
            ),
          );
        }
        case "PreviewShareInvite": {
          const _r = fromBinary(PreviewShareInviteRequestSchema, reqBytes);
          void _r;
          return toAb(
            toBinary(
              PreviewShareInviteResponseSchema,
              create(PreviewShareInviteResponseSchema, {
                sharer: makePerson("owner-mo", "Mo Park", "m***@example.com", "GitHub"),
                expiresAt: ts(nowSec() + 6 * 86400),
              }),
            ),
          );
        }
        case "AcceptShareInvite": {
          const r = fromBinary(AcceptShareInviteRequestSchema, reqBytes);
          const invIdx = sharing.invitesForMe.findIndex((i) => i.link === r.link);
          const inv = invIdx >= 0 ? sharing.invitesForMe.splice(invIdx, 1)[0] : undefined;
          const sharer = inv?.sharer ?? makePerson("owner-mo", "Mo Park");
          sharing.pending.push(
            create(PendingShareSchema, {
              offerId: inv?.offerId ?? `offer-${Date.now()}`,
              sharer,
              createdAt: ts(nowSec()),
              expiresAt: ts(nowSec() + 6 * 86400),
            }),
          );
          broadcastWorld();
          return toAb(
            toBinary(AcceptShareInviteResponseSchema, create(AcceptShareInviteResponseSchema, { sharer })),
          );
        }
        case "ApproveShareRequest": {
          const r = fromBinary(ApproveShareRequestRequestSchema, reqBytes);
          const idx = sharing.requests.findIndex((q) => q.offerId === r.offerId);
          const shareId = `share-${r.offerId}`;
          if (idx >= 0) {
            const req = sharing.requests.splice(idx, 1)[0]!;
            sharing.shares.push(
              create(ShareSchema, {
                shareId,
                machineId: req.machineId,
                sessionId: req.sessionId,
                person: req.requester,
                createdAt: ts(nowSec()),
                role: req.role || ShareRole.OBSERVER,
                version: 1n,
              }),
            );
            broadcastWorld();
          }
          return toAb(
            toBinary(ApproveShareRequestResponseSchema, create(ApproveShareRequestResponseSchema, { shareId })),
          );
        }
        case "DeclineShareRequest": {
          const r = fromBinary(DeclineShareRequestRequestSchema, reqBytes);
          const rIdx = sharing.requests.findIndex((q) => q.offerId === r.offerId);
          if (rIdx >= 0) sharing.requests.splice(rIdx, 1);
          const eIdx = sharing.emailInvites.findIndex((e) => e.offerId === r.offerId);
          if (eIdx >= 0) sharing.emailInvites.splice(eIdx, 1);
          broadcastWorld();
          return toAb(toBinary(DeclineShareRequestResponseSchema, create(DeclineShareRequestResponseSchema)));
        }
        case "RevokeShare": {
          const r = fromBinary(RevokeShareRequestSchema, reqBytes);
          const idx = sharing.shares.findIndex((s) => s.shareId === r.shareId);
          if (idx >= 0) {
            sharing.shares.splice(idx, 1);
            broadcastWorld();
          }
          return toAb(toBinary(RevokeShareResponseSchema, create(RevokeShareResponseSchema)));
        }
        case "ChangeShare": {
          const r = fromBinary(ChangeShareRequestSchema, reqBytes);
          const found = sharing.shares.find((s) => s.shareId === r.shareId);
          if (found) {
            found.role = r.role;
            found.version += 1n;
            broadcastWorld();
          }
          return toAb(
            toBinary(ChangeShareResponseSchema, create(ChangeShareResponseSchema, { applied: found !== undefined })),
          );
        }
        case "DropShare": {
          const r = fromBinary(DropShareRequestSchema, reqBytes);
          const idx = sharing.sharedWithMe.findIndex((s) => s.shareId === r.shareId);
          if (idx >= 0) {
            sharing.sharedWithMe.splice(idx, 1);
            broadcastWorld();
          }
          return toAb(toBinary(DropShareResponseSchema, create(DropShareResponseSchema)));
        }
        case "PublishSession": {
          const r = fromBinary(PublishSessionRequestSchema, reqBytes);
          let page = publishedSessions.sessions.find((p) => p.sessionId === r.sessionId);
          const sess = sessions.find((s) => s.sessionId === r.sessionId);
          if (!page) {
            const pubId = `pub-${r.sessionId}`;
            page = create(PublishedSessionSchema, {
              publishId: pubId,
              url: `https://hermesh.io/share/${pubId}`,
              machineId: sess?.machineId || "demo-mac",
              sessionId: r.sessionId,
              mode: r.mode || PublishMode.PEOPLE,
              createdAt: ts(nowSec()),
              capturedAt: ts(nowSec()),
              turnCount: Math.max(1, sess?.progress?.turnCount ?? 1),
            });
            publishedSessions.sessions.push(page);
          } else {
            if (r.mode) page.mode = r.mode;
            page.capturedAt = ts(nowSec());
            page.turnCount = Math.max(1, sess?.progress?.turnCount ?? page.turnCount);
          }
          broadcastWorld();
          return toAb(toBinary(PublishSessionResponseSchema, create(PublishSessionResponseSchema, { session: page })));
        }
        case "UnpublishSession": {
          const r = fromBinary(UnpublishSessionRequestSchema, reqBytes);
          const idx = publishedSessions.sessions.findIndex((p) => p.publishId === r.publishId);
          if (idx >= 0) {
            publishedSessions.sessions.splice(idx, 1);
            broadcastWorld();
          }
          return toAb(toBinary(UnpublishSessionResponseSchema, create(UnpublishSessionResponseSchema)));
        }
        case "SetPublishedSessionMode": {
          const r = fromBinary(SetPublishedSessionModeRequestSchema, reqBytes);
          const page = publishedSessions.sessions.find((p) => p.publishId === r.publishId);
          if (page) {
            page.mode = r.mode;
            broadcastWorld();
          }
          return toAb(toBinary(SetPublishedSessionModeResponseSchema, create(SetPublishedSessionModeResponseSchema)));
        }
        case "AddPublishedSessionViewer": {
          const r = fromBinary(AddPublishedSessionViewerRequestSchema, reqBytes);
          const page = publishedSessions.sessions.find((p) => p.publishId === r.publishId);
          if (page && !page.viewers.some((v) => v.email === r.email)) {
            page.viewers.push(
              create(PublishedSessionViewerSchema, {
                viewerId: `viewer-${r.email}`,
                state: PublishedViewerState.ADDED,
                email: r.email,
                createdAt: ts(nowSec()),
              }),
            );
            broadcastWorld();
          }
          return toAb(
            toBinary(AddPublishedSessionViewerResponseSchema, create(AddPublishedSessionViewerResponseSchema)),
          );
        }
        case "RemovePublishedSessionViewer": {
          const r = fromBinary(RemovePublishedSessionViewerRequestSchema, reqBytes);
          const page = publishedSessions.sessions.find((p) => p.publishId === r.publishId);
          if (page) {
            const idx = page.viewers.findIndex((v) => v.viewerId === r.viewerId);
            if (idx >= 0) {
              page.viewers.splice(idx, 1);
              broadcastWorld();
            }
          }
          return toAb(
            toBinary(RemovePublishedSessionViewerResponseSchema, create(RemovePublishedSessionViewerResponseSchema)),
          );
        }
        case "AnswerPublishedSessionRequest": {
          const r = fromBinary(AnswerPublishedSessionRequestRequestSchema, reqBytes);
          const page = publishedSessions.sessions.find((p) => p.publishId === r.publishId);
          const viewer = page?.viewers.find((v) => v.viewerId === r.viewerId);
          if (viewer) {
            viewer.state = r.allow ? PublishedViewerState.ADDED : PublishedViewerState.DECLINED;
            broadcastWorld();
          }
          return toAb(
            toBinary(
              AnswerPublishedSessionRequestResponseSchema,
              create(AnswerPublishedSessionRequestResponseSchema),
            ),
          );
        }

        // --- Diff, Files, Checkpoints & Blobs ---
        case "GetDiff": {
          const r = fromBinary(GetDiffRequestSchema, reqBytes);
          const activeDiff = sessionDiffs.get(r.sessionId) ?? DEMO_DIFF;
          return toAb(
            toBinary(
              GetDiffResponseSchema,
              create(GetDiffResponseSchema, {
                diff: activeDiff,
                stat: create(DiffStatSchema, { filesChanged: 1, insertions: 3, deletions: 2 }),
                files: [
                  create(CheckpointFileSchema, {
                    path: "src/welcome.ts",
                    status: "modified",
                    additions: 3,
                    deletions: 2,
                  }),
                ],
              }),
            ),
          );
        }
        case "ResolveFiles": {
          const r = fromBinary(ResolveFilesRequestSchema, reqBytes);
          const resolved = r.paths.map((asked) => {
            const clean = asked.replace(/^\.\/+/, "").replace(/\/+$/, "");
            if (clean.startsWith("..") || clean.startsWith("/")) {
              return create(ResolvedFileSchema, { asked, kind: FileRefKind.OUTSIDE, path: clean });
            }
            if (clean === "" || clean === "src") {
              return create(ResolvedFileSchema, { asked, kind: FileRefKind.FOLDER, path: clean || "." });
            }
            const fileText = workspaceFiles[clean];
            if (fileText !== undefined) {
              return create(ResolvedFileSchema, {
                asked,
                kind: FileRefKind.FILE,
                path: clean,
                size: BigInt(fileText.length),
                turn: 1,
                title: clean.split("/").pop() ?? clean,
              });
            }
            return create(ResolvedFileSchema, { asked, kind: FileRefKind.MISSING, path: clean });
          });
          return toAb(
            toBinary(
              ResolveFilesResponseSchema,
              create(ResolveFilesResponseSchema, {
                files: resolved,
                folder: "/Demo/Projects/hello-world",
                folderGone: false,
              }),
            ),
          );
        }
        case "ListFiles": {
          const r = fromBinary(ListFilesRequestSchema, reqBytes);
          const dir = r.dir.replace(/^\/+|\/+$/g, "");
          const entries =
            dir === "src"
              ? [
                  create(FileEntrySchema, {
                    name: "welcome.ts",
                    dir: false,
                    size: BigInt(workspaceFiles["src/welcome.ts"]!.length),
                  }),
                  create(FileEntrySchema, {
                    name: "welcome.test.ts",
                    dir: false,
                    size: BigInt(workspaceFiles["src/welcome.test.ts"]!.length),
                  }),
                ]
              : [
                  create(FileEntrySchema, { name: "src", dir: true }),
                  create(FileEntrySchema, {
                    name: "README.md",
                    dir: false,
                    size: BigInt(workspaceFiles["README.md"]!.length),
                  }),
                  create(FileEntrySchema, {
                    name: "package.json",
                    dir: false,
                    size: BigInt(workspaceFiles["package.json"]!.length),
                  }),
                ];
          return toAb(
            toBinary(
              ListFilesResponseSchema,
              create(ListFilesResponseSchema, {
                dir,
                entries,
                folder: "/Demo/Projects/hello-world",
              }),
            ),
          );
        }
        case "ReadFile": {
          const r = fromBinary(ReadFileRequestSchema, reqBytes);
          const clean = r.path.replace(/^\.\/+/, "");
          const content =
            workspaceFiles[clean] ??
            `export function renderGreeting(name: string = "HarmonyOS"): string {\n  const clean = name.trim() || "HarmonyOS";\n  return \`Hello, \${clean}! Welcome to Hermesh.\`;\n}\n`;
          return toAb(
            toBinary(
              ReadFileResponseSchema,
              create(ReadFileResponseSchema, {
                path: r.path,
                size: BigInt(content.length),
                kind: FileContentKind.TEXT,
                text: content,
                encoding: "utf-8",
                now: FileNow.SAME,
                folder: "/Demo/Projects/hello-world",
              }),
            ),
          );
        }
        case "ReadFileBytes": {
          const r = fromBinary(ReadFileBytesRequestSchema, reqBytes);
          const clean = r.path.replace(/^\.\/+/, "");
          const raw = new TextEncoder().encode(workspaceFiles[clean] ?? "");
          const start = Math.min(raw.byteLength, Number(r.offset));
          const end = r.length > 0 ? Math.min(raw.byteLength, start + r.length) : raw.byteLength;
          return toAb(
            toBinary(
              ReadFileBytesResponseSchema,
              create(ReadFileBytesResponseSchema, {
                data: raw.subarray(start, end),
                size: BigInt(raw.byteLength),
                mimeType: "text/plain; charset=utf-8",
                turn: 1,
              }),
            ),
          );
        }
        case "UploadBlob": {
          const r = fromBinary(UploadBlobRequestSchema, reqBytes);
          const digestHex = bytesToHex(sha256(r.data));
          const mimeType = r.mimeType || "application/octet-stream";
          const name = r.name || "attachment.bin";
          blobs.set(digestHex, { data: new Uint8Array(r.data), name, mimeType });
          return toAb(
            toBinary(
              UploadBlobResponseSchema,
              create(UploadBlobResponseSchema, {
                attachment: create(AttachmentRefSchema, {
                  blobSha256: digestHex,
                  name,
                  mimeType,
                  sizeBytes: BigInt(r.data.byteLength),
                }),
              }),
            ),
          );
        }
        case "DownloadBlob": {
          const r = fromBinary(DownloadBlobRequestSchema, reqBytes);
          const stored = blobs.get(r.blobSha256);
          if (stored) {
            return toAb(
              toBinary(
                DownloadBlobResponseSchema,
                create(DownloadBlobResponseSchema, {
                  data: stored.data,
                  mimeType: stored.mimeType,
                  name: stored.name,
                  sizeBytes: BigInt(stored.data.byteLength),
                }),
              ),
            );
          }
          const key = parseTurnItemBlobKey(r.blobSha256);
          if (key) {
            const item = projections.get(key.sessionId)?.items.find((it) => it.itemId === key.itemId);
            const rawText = key.field === "in" ? (item?.input ?? "") : key.field === "diff" ? (item?.diff ?? DEMO_DIFF) : (item?.output ?? "");
            const bytes = new TextEncoder().encode(rawText);
            return toAb(
              toBinary(
                DownloadBlobResponseSchema,
                create(DownloadBlobResponseSchema, {
                  data: bytes,
                  mimeType: "text/plain; charset=utf-8",
                  name: `tool-${key.field}.txt`,
                  sizeBytes: BigInt(bytes.byteLength),
                }),
              ),
            );
          }
          const fallbackBytes = new TextEncoder().encode("Demo blob payload");
          return toAb(
            toBinary(
              DownloadBlobResponseSchema,
              create(DownloadBlobResponseSchema, {
                data: fallbackBytes,
                mimeType: "text/plain; charset=utf-8",
                name: "blob.txt",
                sizeBytes: BigInt(fallbackBytes.byteLength),
              }),
            ),
          );
        }
        case "ListCheckpoints":
          return toAb(
            toBinary(
              ListCheckpointsResponseSchema,
              create(ListCheckpointsResponseSchema, {
                checkpoints: projections.get("demo-finished-session")?.checkpoints ?? [],
              }),
            ),
          );
        case "RollbackCheckpoint":
          return toAb(toBinary(RollbackCheckpointResponseSchema, create(RollbackCheckpointResponseSchema)));

        // --- Her Assistant ---
        case "SetHer": {
          const r = fromBinary(SetHerRequestSchema, reqBytes);
          const m = machines.find((x) => x.machineId === r.machineId);
          if (m) {
            const dataKept = r.enabled ? true : r.erase ? false : (m.her?.data ?? false);
            m.her = create(HerStatusSchema, {
              enabled: r.enabled,
              running: r.enabled,
              version: "1.0.0",
              modelReady: r.enabled,
              data: dataKept,
              mesh: r.enabled,
            });
            if (m.status) m.status.her = m.her;
            broadcastWorld();
          }
          return toAb(toBinary(SetHerResponseSchema, create(SetHerResponseSchema)));
        }
        case "SetHerAssistantMode":
          return toAb(toBinary(SetHerAssistantModeResponseSchema, create(SetHerAssistantModeResponseSchema)));
        case "SetHerCommandConnector":
          return toAb(toBinary(SetHerCommandConnectorResponseSchema, create(SetHerCommandConnectorResponseSchema)));
        case "GetHerConsole": {
          const r = fromBinary(GetHerConsoleRequestSchema, reqBytes);
          return toAb(
            toBinary(
              GetHerConsoleResponseSchema,
              create(GetHerConsoleResponseSchema, {
                url: `http://127.0.0.1:49200/her/console/${r.machineId || "demo-mac"}/demo-token/`,
              }),
            ),
          );
        }
        case "GetHerConversation":
          return toAb(
            toBinary(
              GetHerConversationResponseSchema,
              create(GetHerConversationResponseSchema, herConversationSnapshotJson()),
            ),
          );
        case "ListHerWaiting": {
          const r = fromBinary(ListHerWaitingRequestSchema, reqBytes);
          const waiting = herWaitingList.filter(
            (w) => (!r.machineId || w.machineId === r.machineId) && (!r.botId || w.botId === r.botId),
          );
          return toAb(toBinary(ListHerWaitingResponseSchema, create(ListHerWaitingResponseSchema, { waiting })));
        }
        case "DeleteHerWaiting": {
          const r = fromBinary(DeleteHerWaitingRequestSchema, reqBytes);
          const idx = herWaitingList.findIndex(
            (w) => w.id === r.id && (!r.machineId || w.machineId === r.machineId),
          );
          if (idx >= 0) herWaitingList.splice(idx, 1);
          return toAb(toBinary(DeleteHerWaitingResponseSchema, create(DeleteHerWaitingResponseSchema)));
        }
        case "HerSend": {
          const r = fromBinary(HerSendRequestSchema, reqBytes);
          const targetMachine = machines.find((m) => m.machineId === (r.machineId || "demo-mac"));
          if (targetMachine && !targetMachine.online) {
            const waiting = create(HerWaitingSchema, {
              id: r.id || `hw-${Date.now()}`,
              machineId: r.machineId,
              botId: r.botId || "her-default",
              text: r.text,
              localPaths: [...r.localPaths],
              createdAt: ts(nowSec()),
              locale: r.locale,
              conversation: r.conversation,
            });
            herWaitingList.push(waiting);
            return toAb(
              toBinary(HerSendResponseSchema, create(HerSendResponseSchema, { delivered: false, waiting })),
            );
          }
          appendHerTurn(r.text, r.id || undefined);
          return toAb(toBinary(HerSendResponseSchema, create(HerSendResponseSchema, { delivered: true })));
        }
        case "HerUpload": {
          const r = fromBinary(HerUploadRequestSchema, reqBytes);
          const fileName = r.localPath.split(/[\\/]/).pop() ?? "upload.bin";
          return toAb(
            toBinary(
              HerUploadResponseSchema,
              create(HerUploadResponseSchema, {
                path: `~/.her/bots/${r.botId || "her-default"}/files/uploads/${fileName}`,
              }),
            ),
          );
        }
        case "HerDownload": {
          const r = fromBinary(HerDownloadRequestSchema, reqBytes);
          const name = r.path.split("/").pop() ?? "release-notes.md";
          return toAb(
            toBinary(
              HerDownloadResponseSchema,
              create(HerDownloadResponseSchema, { localPath: `${r.localDir}/${name}` }),
            ),
          );
        }
        case "HerCall": {
          const r = fromBinary(HerCallRequestSchema, reqBytes);
          const m = r.call?.request?.method ?? "";
          let parsedParams: Record<string, unknown> = {};
          const paramBytes = r.call?.request?.params;
          if (paramBytes && paramBytes.byteLength > 0) {
            try {
              parsedParams = JSON.parse(new TextDecoder().decode(paramBytes)) as Record<string, unknown>;
            } catch {
              parsedParams = {};
            }
          }
          try {
            const resultObj = handleHerRpc(m, parsedParams);
            const jsonBytes = new TextEncoder().encode(JSON.stringify(resultObj));
            return toAb(
              toBinary(
                HerProtoCallResponseSchema,
                create(HerProtoCallResponseSchema, {
                  response: create(HerProtoResponseSchema, { result: jsonBytes }),
                }),
              ),
            );
          } catch (err) {
            return toAb(
              toBinary(
                HerProtoCallResponseSchema,
                create(HerProtoCallResponseSchema, {
                  response: create(HerProtoResponseSchema, {
                    error: create(HerProtoErrorSchema, {
                      code: -32603,
                      message: err instanceof Error ? err.message : String(err),
                    }),
                  }),
                }),
              ),
            );
          }
        }
        default:
          return new ArrayBuffer(0);
      }
    },

    openStream(
      rawMethod: string,
      reqBytes: Uint8Array,
      onFrame: (frame: ArrayBuffer) => void,
      onEnd: (err: string) => void,
    ): number {
      const id = nextStreamId++;
      const method = rawMethod.startsWith(SESSION_SERVICE_PREFIX)
        ? rawMethod.slice(SESSION_SERVICE_PREFIX.length)
        : rawMethod.replace(/^\/hermesh\.local\.v1\.LocalService\//, "");

      if (method === "Watch") {
        watchers.set(id, onFrame);
        schedule(10, () => {
          if (watchers.has(id)) onFrame(buildWorldBytes());
        });
        return id;
      }
      if (method === "WatchSessions") {
        sessionWatchers.set(id, onFrame);
        schedule(10, () => {
          if (!sessionWatchers.has(id)) return;
          const bytes = toBinary(
            WatchSessionsResponseSchema,
            create(WatchSessionsResponseSchema, { machinesChanged: true, sessions }),
          );
          onFrame(toAb(bytes));
        });
        return id;
      }
      if (method === "SubscribeSession") {
        const r = fromBinary(SubscribeSessionRequestSchema, reqBytes);
        sessionFollowers.set(id, { sessionId: r.sessionId, send: onFrame });
        return id;
      }
      if (method === "WatchSigningRequests") {
        return id;
      }
      if (method === "RunCommand") {
        const r = fromBinary(RunCommandRequestSchema, reqBytes);
        const cmd = r.command.trim();
        let active = true;
        sessionFollowers.set(id, {
          sessionId: `__cmd_${id}`,
          send: () => {
            active = false;
          },
        });
        schedule(25, () => {
          if (!active || !sessionFollowers.has(id)) return;
          if (cmd.includes("exit 1")) {
            onFrame(
              toAb(
                toBinary(
                  RunCommandEventSchema,
                  create(RunCommandEventSchema, { outputDelta: "\u001b[31mFAIL\u001b[0m command exited with status 1\n" }),
                ),
              ),
            );
            onFrame(
              toAb(
                toBinary(
                  RunCommandEventSchema,
                  create(RunCommandEventSchema, { done: true, exitCode: 1, durationMs: 42n }),
                ),
              ),
            );
            sessionFollowers.delete(id);
            onEnd("");
            return;
          }
          onFrame(
            toAb(
              toBinary(
                RunCommandEventSchema,
                create(RunCommandEventSchema, { outputDelta: "\u001b[32mPASS\u001b[0m src/welcome.test.ts (8 assertions)\n" }),
              ),
            ),
          );
          schedule(35, () => {
            if (!sessionFollowers.has(id)) return;
            onFrame(
              toAb(
                toBinary(
                  RunCommandEventSchema,
                  create(RunCommandEventSchema, { done: true, exitCode: 0, durationMs: 78n }),
                ),
              ),
            );
            sessionFollowers.delete(id);
            onEnd("");
          });
        });
        return id;
      }
      if (method === "MigrateSession") {
        const r = fromBinary(MigrateSessionRequestSchema, reqBytes);
        const migId = r.migrationId || `demo-mig-${id}`;
        const emitProgress = (init: Parameters<typeof create<typeof MigrateSessionProgressSchema>>[1]) => {
          onFrame(
            toAb(
              toBinary(
                MigrateSessionProgressSchema,
                create(MigrateSessionProgressSchema, { migrationId: migId, ...init }),
              ),
            ),
          );
        };

        const srcExists = sessions.some((s) => s.sessionId === r.sourceSessionId);
        const dstExists = machines.some((m) => m.machineId === r.targetMachineId);
        if (!srcExists || !dstExists) {
          schedule(15, () => {
            emitProgress({
              phase: MigrationPhase.FAILED,
              error: "Source session or target environment not found",
            });
            onEnd("");
          });
          return id;
        }

        const totalBytes = 1_024_000n;
        schedule(15, () => {
          if (cancelledMigrations.has(migId)) {
            emitProgress({ phase: MigrationPhase.CANCELLED });
            onEnd("");
            return;
          }
          emitProgress({ phase: MigrationPhase.PREPARING, bytesTransferred: 0n, bytesTotal: totalBytes });
        });
        schedule(45, () => {
          if (cancelledMigrations.has(migId)) {
            emitProgress({ phase: MigrationPhase.CANCELLED });
            onEnd("");
            return;
          }
          emitProgress({
            phase: MigrationPhase.TRANSFERRING,
            bytesTransferred: 512_000n,
            bytesTotal: totalBytes,
          });
        });
        schedule(75, () => {
          if (cancelledMigrations.has(migId)) {
            emitProgress({ phase: MigrationPhase.CANCELLED });
            onEnd("");
            return;
          }
          emitProgress({
            phase: MigrationPhase.RESTORING,
            bytesTransferred: totalBytes,
            bytesTotal: totalBytes,
          });
        });
        schedule(105, () => {
          if (cancelledMigrations.has(migId)) {
            emitProgress({ phase: MigrationPhase.CANCELLED });
            onEnd("");
            return;
          }
          emitProgress({
            phase: MigrationPhase.FINALIZING,
            bytesTransferred: totalBytes,
            bytesTotal: totalBytes,
          });
          const newSessionId = migrateSessionOnWorld(r, migId);
          if (!newSessionId) {
            emitProgress({ phase: MigrationPhase.FAILED, error: "Migration target unavailable" });
          } else {
            emitProgress({
              phase: MigrationPhase.COMPLETED,
              newSessionId,
              bytesTransferred: totalBytes,
              bytesTotal: totalBytes,
            });
          }
          onEnd("");
        });
        return id;
      }
      if (method === "HerOpen") {
        const r = fromBinary(HerOpenRequestSchema, reqBytes);
        const enc = new TextEncoder();
        const dec = new TextDecoder();
        const connectionId = `demo-her-${id}`;
        herStreams.set(id, { connectionId, send: onFrame });
        const responses = (r.open?.setup ?? []).map((s) => {
          let params: Record<string, unknown> = {};
          if (s.params.byteLength > 0) {
            try {
              params = JSON.parse(dec.decode(s.params)) as Record<string, unknown>;
            } catch {
              params = {};
            }
          }
          const resultObj = handleHerRpc(s.method, params);
          return create(HerProtoResponseSchema, {
            result: enc.encode(JSON.stringify(resultObj)),
          });
        });
        schedule(10, () => {
          if (!herStreams.has(id)) return;
          const ev = create(OpenEventSchema, {
            kind: {
              case: "opened",
              value: create(OpenedSchema, { connectionId, responses }),
            },
          });
          onFrame(toAb(toBinary(OpenEventSchema, ev)));
        });
        return id;
      }

      schedule(10, () => onEnd(""));
      return id;
    },

    closeStream(streamId: number): void {
      watchers.delete(streamId);
      sessionWatchers.delete(streamId);
      sessionFollowers.delete(streamId);
      herStreams.delete(streamId);
    },
  };

  return {
    transport,
    runDemoTask,
    stop() {
      for (const t of timers) clearTimeout(t);
      timers.clear();
      watchers.clear();
      sessionWatchers.clear();
      sessionFollowers.clear();
      herStreams.clear();
      cancelledMigrations.clear();
    },
  };
}
