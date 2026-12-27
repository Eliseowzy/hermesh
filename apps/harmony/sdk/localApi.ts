// Typed binary-Protobuf LocalService + SessionService + Her + Screen client over in-process FFI
// (or DemoService transport). Uses @bufbuild/protobuf v2, @hermesh/core/transcript, and @hermesh/her-client.

import {
  create,
  fromBinary,
  toBinary,
  type DescMessage,
  type MessageInitShape,
  type MessageShape,
} from "@bufbuild/protobuf";
import {
  CallRequestSchema as HerProtoCallRequestSchema,
  CallResponseSchema as HerProtoCallResponseSchema,
  OpenEventSchema,
  OpenRequestSchema,
  RequestSchema as HerRequestSchema,
  type Response as HerProtoResponse,
} from "@hermesh/proto/her";
import { type RuntimeMode } from "@hermesh/proto/identity";
import {
  AcceptShareInviteRequestSchema,
  AcceptShareInviteResponseSchema,
  AddProfileRequestSchema,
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
  CheckAgentsRequestSchema,
  CheckAgentsResponseSchema,
  CheckWakeRequestSchema,
  CheckWakeResponseSchema,
  ClearWakeRequestSchema,
  ClearWakeResponseSchema,
  CompleteSigningRequestRequestSchema,
  CompleteSigningRequestResponseSchema,
  ConfirmJoinRequestSchema,
  ConfirmJoinResponseSchema,
  CreateJoinInviteRequestSchema,
  CreateJoinInviteResponseSchema,
  CreateMachineFolderRequestSchema,
  CreateMachineFolderResponseSchema,
  CreateShareInviteRequestSchema,
  CreateShareInviteResponseSchema,
  DeclineShareRequestRequestSchema,
  DeclineShareRequestResponseSchema,
  DeleteHerWaitingRequestSchema,
  DeleteHerWaitingResponseSchema,
  DropShareRequestSchema,
  DropShareResponseSchema,
  EraseEverythingRequestSchema,
  EraseEverythingResponseSchema,
  EraseStatusRequestSchema,
  EraseStatusResponseSchema,
  FinishEraseRequestSchema,
  FinishEraseResponseSchema,
  GetDiagnosticsRequestSchema,
  GetDiagnosticsResponseSchema,
  GetHerConsoleRequestSchema,
  GetHerConsoleResponseSchema,
  GetHerConversationRequestSchema,
  GetHerConversationResponseSchema,
  GetProjectPictureRequestSchema,
  GetStatusRequestSchema,
  GetStatusResponseSchema,
  HerCallRequestSchema,
  HerDownloadRequestSchema,
  HerDownloadResponseSchema,
  HerOpenRequestSchema,
  HerSendRequestSchema,
  HerSendResponseSchema,
  HerUploadRequestSchema,
  HerUploadResponseSchema,
  InviteShareByEmailRequestSchema,
  InviteShareByEmailResponseSchema,
  LeaveRequestSchema,
  LeaveResponseSchema,
  ListClientsRequestSchema,
  ListClientsResponseSchema,
  ListDevicesRequestSchema,
  ListDevicesResponseSchema,
  ListHerWaitingRequestSchema,
  ListHerWaitingResponseSchema,
  ListMachineFoldersRequestSchema,
  ListMachineReposRequestSchema,
  ListMachineReposResponseSchema,
  ListMachinesRequestSchema,
  ListMachinesResponseSchema,
  ListPairingRequestsRequestSchema,
  ListPairingRequestsResponseSchema,
  ListProfilesRequestSchema,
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
  MaintainProviderRequestSchema,
  MaintainProviderResponseSchema,
  MigrateSessionProgressSchema,
  MigrateSessionRequestSchema,
  OpenWakeLinkRequestSchema,
  OpenWakeLinkResponseSchema,
  PreviewShareInviteRequestSchema,
  PreviewShareInviteResponseSchema,
  PublishSessionRequestSchema,
  PublishSessionResponseSchema,
  QueryWorkRequestSchema,
  QueryWorkResponseSchema,
  RegisterPushRequestSchema,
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
  RequestJoinRequestSchema,
  RequestJoinResponseSchema,
  RevokeClientRequestSchema,
  RevokeClientResponseSchema,
  RevokeShareRequestSchema,
  RevokeShareResponseSchema,
  SetAccountNameRequestSchema,
  SetAccountNameResponseSchema,
  SetAgentDefaultsRequestSchema,
  SetAgentDefaultsResponseSchema,
  SetAgentEnabledRequestSchema,
  SetAgentEnabledResponseSchema,
  SetHerAssistantModeRequestSchema,
  SetHerAssistantModeResponseSchema,
  SetHerCommandConnectorRequestSchema,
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
  SignInRequestSchema,
  SignInResponseSchema,
  SignOutRequestSchema,
  SignOutResponseSchema,
  SigningRequestSchema,
  SwitchProfileRequestSchema,
  SwitchProfileResponseSchema,
  TestMachineAgentRequestSchema,
  TestNetworkProxyRequestSchema,
  UpdateClientRequestSchema,
  UpdateClientResponseSchema,
  UpdateMachineRequestSchema,
  UpdateMachineResponseSchema,
  WaitJoinRequestSchema,
  WaitJoinResponseSchema,
  WatchRequestSchema,
  WatchResponseSchema,
  WatchSessionsRequestSchema,
  WatchSessionsResponseSchema,
  WatchSigningRequestsRequestSchema,
  type MigrateSessionProgress,
  type SigningRequest,
  type WatchResponse,
  type WatchSessionsResponse,
} from "@hermesh/proto/local";
import {
  ListFoldersResponseSchema,
  ListProjectPicturesResponseSchema,
  ListSessionModelsRequestSchema,
  ListSessionModelsResponseSchema,
  ListWorkspacesResponseSchema,
  ProjectPictureSchema,
  ReleaseWorkspacesResponseSchema,
  SetProjectIconResponseSchema,
  TestAgentResponseSchema,
  TestNetworkProxyResponseSchema,
} from "@hermesh/proto/machine";
import {
  AddPublishedSessionViewerRequestSchema,
  AddPublishedSessionViewerResponseSchema,
  AnswerPublishedSessionRequestRequestSchema,
  AnswerPublishedSessionRequestResponseSchema,
  RemovePublishedSessionViewerRequestSchema,
  RemovePublishedSessionViewerResponseSchema,
  SetPublishedSessionModeRequestSchema,
  SetPublishedSessionModeResponseSchema,
  UnpublishSessionRequestSchema,
  UnpublishSessionResponseSchema,
  type PublishMode,
} from "@hermesh/proto/publish";
import {
  ButtonSchema,
  ClipboardSchema,
  InputSchema,
  KeySchema,
  MouseButton,
  MoveSchema,
  NamedKey,
  Paste,
  ScreenEventSchema,
  ShowPointerSchema,
  TextSchema,
  WheelSchema,
  type ScreenEvent,
} from "@hermesh/proto/screen";
import {
  AbortSessionMigrationRequestSchema,
  AbortSessionMigrationResponseSchema,
  CheckArchiveRequestSchema,
  CheckArchiveResponseSchema,
  DeleteSessionRequestSchema,
  DeleteSessionResponseSchema,
  DispatchMessageRequestSchema,
  DispatchMessageResponseSchema,
  DownloadBlobRequestSchema,
  DownloadBlobResponseSchema,
  ForkSessionRequestSchema,
  ForkSessionResponseSchema,
  GetDiffRequestSchema,
  GetDiffResponseSchema,
  GetImportJobRequestSchema,
  GetSessionRequestSchema,
  GetSessionResponseSchema,
  ImportJobSchema,
  ImportSessionRequestSchema,
  ImportSessionResponseSchema,
  ImportSessionsRequestSchema,
  ImportSessionsResponseSchema,
  InterruptSessionRequestSchema,
  InterruptSessionResponseSchema,
  ListCheckpointsRequestSchema,
  ListCheckpointsResponseSchema,
  ListFilesRequestSchema,
  ListFilesResponseSchema,
  ListImportableSessionsRequestSchema,
  ListImportableSessionsResponseSchema,
  ListOutboxRequestSchema,
  ListOutboxResponseSchema,
  ListProvidersRequestSchema,
  ListProvidersResponseSchema,
  ManageQueueRequestSchema,
  ManageQueueResponseSchema,
  MarkSessionsSeenRequestSchema,
  MarkSessionsSeenResponseSchema,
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
  RespondRuntimeRequestRequestSchema,
  RespondRuntimeRequestResponseSchema,
  RollbackCheckpointRequestSchema,
  RollbackCheckpointResponseSchema,
  RunCommandEventSchema,
  RunCommandRequestSchema,
  SearchSessionsRequestSchema,
  SearchSessionsResponseSchema,
  SessionEventSchema,
  SetAutoImportRequestSchema,
  SetAutoImportResponseSchema,
  StartSessionRequestSchema,
  StartSessionResponseSchema,
  StopBackgroundTaskRequestSchema,
  StopBackgroundTaskResponseSchema,
  StopImportJobRequestSchema,
  SubscribeSessionRequestSchema,
  SyncMigrationIgnoredFilesRequestSchema,
  SyncMigrationIgnoredFilesResponseSchema,
  UpdateProposalRequestSchema,
  UpdateProposalResponseSchema,
  UpdateSessionRequestSchema,
  UpdateSessionResponseSchema,
  UploadBlobRequestSchema,
  UploadBlobResponseSchema,
  type RunCommandEvent,
  type SessionEvent,
} from "@hermesh/proto/session";
import {
  RpcClient,
  openCallTransport,
  type CallAdapter,
  type CallResult,
  type ConnectionEvent,
  type SetupRequest as HerSetupRequest,
} from "@hermesh/her-client";
import { currentBcp47Locale } from "./strings.ts";

export const SESSION_SERVICE_PREFIX = "/hermesh.session.v1.SessionService/";

const SIGNED_RPC_TIMEOUT_MS = 180000;

export interface FfiTransport {
  unary(method: string, reqBytes: Uint8Array, timeoutMs: number): Promise<ArrayBuffer>;
  openStream(
    method: string,
    reqBytes: Uint8Array,
    onFrame: (frame: ArrayBuffer) => void,
    onEnd: (err: string) => void,
  ): number;
  closeStream(streamId: number): void;
}

export interface StreamHandle {
  close(): void;
}

let nextCmdCounter = 1;
export function newCommandId(): string {
  const rand = Math.floor(Math.random() * 0xffffffff)
    .toString(16)
    .padStart(8, "0");
  return `cmd-${Date.now().toString(36)}-${nextCmdCounter++}-${rand}`;
}

function decodeHerResponse(r: HerProtoResponse | undefined): CallResult {
  if (!r) {
    return { result: {} };
  }
  if (r.error) {
    let data: unknown = undefined;
    if (r.error.data.length > 0) {
      try {
        data = JSON.parse(new TextDecoder().decode(r.error.data));
      } catch {
        // non-JSON error payload is left undefined
      }
    }
    return { error: { code: r.error.code, message: r.error.message, data } };
  }
  if (r.result.length === 0) {
    return { result: {} };
  }
  return { result: JSON.parse(new TextDecoder().decode(r.result)) };
}

export class HarmonyClient {
  readonly transport: FfiTransport;

  constructor(transport: FfiTransport) {
    this.transport = transport;
  }

  async call<Req extends DescMessage, Res extends DescMessage>(
    method: string,
    reqSchema: Req,
    resSchema: Res,
    init?: MessageInitShape<Req>,
    timeoutMs: number = 15000,
  ): Promise<MessageShape<Res>> {
    const reqMsg = create(reqSchema, init);
    const bytes = toBinary(reqSchema, reqMsg);
    const ab = await this.transport.unary(method, bytes, timeoutMs);
    return fromBinary(resSchema, new Uint8Array(ab));
  }

  stream<Req extends DescMessage, Res extends DescMessage>(
    method: string,
    reqSchema: Req,
    resSchema: Res,
    init: MessageInitShape<Req> | undefined,
    onMessage: (msg: MessageShape<Res>) => void,
    onEnd: (err: string) => void,
  ): StreamHandle {
    const reqMsg = create(reqSchema, init);
    const bytes = toBinary(reqSchema, reqMsg);
    let closed = false;
    const id = this.transport.openStream(
      method,
      bytes,
      (frame) => {
        if (closed) return;
        try {
          onMessage(fromBinary(resSchema, new Uint8Array(frame)));
        } catch (err) {
          closed = true;
          this.transport.closeStream(id);
          onEnd(err instanceof Error ? err.message : String(err));
        }
      },
      (err) => {
        if (closed) return;
        closed = true;
        onEnd(err);
      },
    );
    return {
      close: () => {
        if (closed) return;
        closed = true;
        this.transport.closeStream(id);
      },
    };
  }

  // --- Status, Profiles, World & Account ---
  getStatus() {
    return this.call("GetStatus", GetStatusRequestSchema, GetStatusResponseSchema);
  }

  watch(onEvent: (ev: WatchResponse) => void, onEnd: (err: string) => void): StreamHandle {
    return this.stream("Watch", WatchRequestSchema, WatchResponseSchema, {}, onEvent, onEnd);
  }

  listProfiles() {
    return this.call("ListProfiles", ListProfilesRequestSchema, ListProfilesResponseSchema);
  }

  switchProfile(id: string) {
    return this.call("SwitchProfile", SwitchProfileRequestSchema, SwitchProfileResponseSchema, { id });
  }

  addProfile() {
    return this.call("AddProfile", AddProfileRequestSchema, AddProfileResponseSchema, {});
  }

  signOut() {
    return this.call("SignOut", SignOutRequestSchema, SignOutResponseSchema, {});
  }

  signIn(init?: MessageInitShape<typeof SignInRequestSchema>) {
    return this.call("SignIn", SignInRequestSchema, SignInResponseSchema, init, SIGNED_RPC_TIMEOUT_MS);
  }

  watchSigningRequests(onReq: (req: SigningRequest) => void, onEnd: (err: string) => void): StreamHandle {
    return this.stream(
      "WatchSigningRequests",
      WatchSigningRequestsRequestSchema,
      SigningRequestSchema,
      { cancel: true },
      onReq,
      onEnd,
    );
  }

  completeSigningRequest(init: MessageInitShape<typeof CompleteSigningRequestRequestSchema>) {
    return this.call(
      "CompleteSigningRequest",
      CompleteSigningRequestRequestSchema,
      CompleteSigningRequestResponseSchema,
      init,
    );
  }

  setup(init: MessageInitShape<typeof SetupRequestSchema>) {
    return this.call("Setup", SetupRequestSchema, SetupResponseSchema, init, SIGNED_RPC_TIMEOUT_MS);
  }

  requestJoin(init: MessageInitShape<typeof RequestJoinRequestSchema>) {
    return this.call("RequestJoin", RequestJoinRequestSchema, RequestJoinResponseSchema, init, SIGNED_RPC_TIMEOUT_MS);
  }

  waitJoin(init: MessageInitShape<typeof WaitJoinRequestSchema>) {
    return this.call("WaitJoin", WaitJoinRequestSchema, WaitJoinResponseSchema, init, 120000);
  }

  confirmJoin(init: MessageInitShape<typeof ConfirmJoinRequestSchema>) {
    return this.call("ConfirmJoin", ConfirmJoinRequestSchema, ConfirmJoinResponseSchema, init, 30000);
  }

  lookupPairing(code: string) {
    return this.call("LookupPairing", LookupPairingRequestSchema, LookupPairingResponseSchema, { code });
  }

  listPairingRequests() {
    return this.call("ListPairingRequests", ListPairingRequestsRequestSchema, ListPairingRequestsResponseSchema);
  }

  createJoinInvite(init?: MessageInitShape<typeof CreateJoinInviteRequestSchema>) {
    return this.call("CreateJoinInvite", CreateJoinInviteRequestSchema, CreateJoinInviteResponseSchema, init);
  }

  approveDevicePairing(code: string) {
    return this.call(
      "ApproveDevicePairing",
      ApproveDevicePairingRequestSchema,
      ApproveDevicePairingResponseSchema,
      { code },
      SIGNED_RPC_TIMEOUT_MS,
    );
  }

  approveMachinePairing(code: string, machineName: string = "") {
    return this.call(
      "ApproveMachinePairing",
      ApproveMachinePairingRequestSchema,
      ApproveMachinePairingResponseSchema,
      { code, machineName },
      SIGNED_RPC_TIMEOUT_MS,
    );
  }

  approveClientPairing(init: MessageInitShape<typeof ApproveClientPairingRequestSchema>) {
    return this.call(
      "ApproveClientPairing",
      ApproveClientPairingRequestSchema,
      ApproveClientPairingResponseSchema,
      init,
      SIGNED_RPC_TIMEOUT_MS,
    );
  }

  listDevices() {
    return this.call("ListDevices", ListDevicesRequestSchema, ListDevicesResponseSchema);
  }

  removeDevice(keyId: string, eraseHer: boolean = false) {
    return this.call(
      "RemoveDevice",
      RemoveDeviceRequestSchema,
      RemoveDeviceResponseSchema,
      { keyId, eraseHer },
      SIGNED_RPC_TIMEOUT_MS,
    );
  }

  registerPush(init: MessageInitShape<typeof RegisterPushRequestSchema>) {
    return this.call("RegisterPush", RegisterPushRequestSchema, RegisterPushResponseSchema, init);
  }

  reportActivity(init: MessageInitShape<typeof ReportActivityRequestSchema>) {
    return this.call("ReportActivity", ReportActivityRequestSchema, ReportActivityResponseSchema, init);
  }

  setAccountName(name: string) {
    return this.call("SetAccountName", SetAccountNameRequestSchema, SetAccountNameResponseSchema, { name });
  }

  setMcpAllowed(allowed: boolean) {
    return this.call(
      "SetMCPAllowed",
      SetMCPAllowedRequestSchema,
      SetMCPAllowedResponseSchema,
      { allowed },
      SIGNED_RPC_TIMEOUT_MS,
    );
  }

  getDiagnostics() {
    return this.call("GetDiagnostics", GetDiagnosticsRequestSchema, GetDiagnosticsResponseSchema);
  }

  queryWork(init?: MessageInitShape<typeof QueryWorkRequestSchema>) {
    return this.call("QueryWork", QueryWorkRequestSchema, QueryWorkResponseSchema, init);
  }

  leave(init?: MessageInitShape<typeof LeaveRequestSchema>) {
    return this.call("Leave", LeaveRequestSchema, LeaveResponseSchema, init ?? {});
  }

  eraseEverything() {
    return this.call(
      "EraseEverything",
      EraseEverythingRequestSchema,
      EraseEverythingResponseSchema,
      {},
      SIGNED_RPC_TIMEOUT_MS,
    );
  }

  eraseStatus(eraseId: string = "") {
    return this.call("EraseStatus", EraseStatusRequestSchema, EraseStatusResponseSchema, { eraseId });
  }

  finishErase() {
    return this.call("FinishErase", FinishEraseRequestSchema, FinishEraseResponseSchema, {});
  }

  // --- Machines, Providers, Projects & Grants ---
  listMachines() {
    return this.call("ListMachines", ListMachinesRequestSchema, ListMachinesResponseSchema);
  }

  renameMachine(machineId: string, machineName: string) {
    return this.call(
      "RenameMachine",
      RenameMachineRequestSchema,
      RenameMachineResponseSchema,
      { machineId, machineName },
      SIGNED_RPC_TIMEOUT_MS,
    );
  }

  setMachinePaused(machineId: string, paused: boolean) {
    return this.call(
      "SetMachinePaused",
      SetMachinePausedRequestSchema,
      SetMachinePausedResponseSchema,
      { machineId, paused },
      SIGNED_RPC_TIMEOUT_MS,
    );
  }

  updateMachine(machineId: string, whenIdle: boolean = false) {
    return this.call("UpdateMachine", UpdateMachineRequestSchema, UpdateMachineResponseSchema, {
      machineId,
      whenIdle,
    });
  }

  removeMachine(machineId: string, eraseHer: boolean = false) {
    return this.call(
      "RemoveMachine",
      RemoveMachineRequestSchema,
      RemoveMachineResponseSchema,
      { machineId, eraseHer },
      SIGNED_RPC_TIMEOUT_MS,
    );
  }

  setMachineMaxRuntimeMode(machineId: string, mode: RuntimeMode) {
    return this.call(
      "SetMachineMaxRuntimeMode",
      SetMachineMaxRuntimeModeRequestSchema,
      SetMachineMaxRuntimeModeResponseSchema,
      { machineId, mode },
      SIGNED_RPC_TIMEOUT_MS,
    );
  }

  checkAgents(init?: MessageInitShape<typeof CheckAgentsRequestSchema>) {
    return this.call("CheckAgents", CheckAgentsRequestSchema, CheckAgentsResponseSchema, init, 60000);
  }

  testMachineAgent(machineId: string, agent: string) {
    return this.call(
      "TestMachineAgent",
      TestMachineAgentRequestSchema,
      TestAgentResponseSchema,
      { machineId, agent },
      120000,
    );
  }

  maintainProvider(init: MessageInitShape<typeof MaintainProviderRequestSchema>) {
    return this.call("MaintainProvider", MaintainProviderRequestSchema, MaintainProviderResponseSchema, init, 60000);
  }

  setAgentDefaults(init: MessageInitShape<typeof SetAgentDefaultsRequestSchema>) {
    return this.call("SetAgentDefaults", SetAgentDefaultsRequestSchema, SetAgentDefaultsResponseSchema, init);
  }

  setAgentEnabled(init: MessageInitShape<typeof SetAgentEnabledRequestSchema>) {
    return this.call("SetAgentEnabled", SetAgentEnabledRequestSchema, SetAgentEnabledResponseSchema, init);
  }

  setNetworkProxy(init: MessageInitShape<typeof SetNetworkProxyRequestSchema>) {
    return this.call("SetNetworkProxy", SetNetworkProxyRequestSchema, SetNetworkProxyResponseSchema, init);
  }

  testNetworkProxy(init: MessageInitShape<typeof TestNetworkProxyRequestSchema>) {
    return this.call("TestNetworkProxy", TestNetworkProxyRequestSchema, TestNetworkProxyResponseSchema, init, 30000);
  }

  setScreenPolicy(machineId: string, enabled: boolean) {
    return this.call(
      "SetScreenPolicy",
      SetScreenPolicyRequestSchema,
      SetScreenPolicyResponseSchema,
      { machineId, enabled },
      SIGNED_RPC_TIMEOUT_MS,
    );
  }

  listProjects(machineId: string = "") {
    return this.call("ListProjects", ListProjectsRequestSchema, ListProjectsResponseSchema, { machineId });
  }

  addProject(init: MessageInitShape<typeof AddProjectRequestSchema>) {
    return this.call("AddProject", AddProjectRequestSchema, AddProjectResponseSchema, init, SIGNED_RPC_TIMEOUT_MS);
  }

  removeProject(machineId: string, projectId: string) {
    return this.call(
      "RemoveProject",
      RemoveProjectRequestSchema,
      RemoveProjectResponseSchema,
      { machineId, projectId },
      SIGNED_RPC_TIMEOUT_MS,
    );
  }

  setProjectGroup(init: MessageInitShape<typeof SetProjectGroupRequestSchema>) {
    return this.call(
      "SetProjectGroup",
      SetProjectGroupRequestSchema,
      SetProjectGroupResponseSchema,
      init,
      SIGNED_RPC_TIMEOUT_MS,
    );
  }

  listProjectPictures(machineId: string, projectId: string, again: boolean = false) {
    return this.call(
      "ListProjectPictures",
      ListProjectPicturesRequestSchema,
      ListProjectPicturesResponseSchema,
      { machineId, projectId, again },
      30000,
    );
  }

  getProjectPicture(machineId: string, projectId: string, picture: string) {
    return this.call(
      "GetProjectPicture",
      GetProjectPictureRequestSchema,
      ProjectPictureSchema,
      { machineId, projectId, picture },
      30000,
    );
  }

  setProjectIcon(init: MessageInitShape<typeof SetProjectIconRequestSchema>) {
    return this.call(
      "SetProjectIcon",
      SetProjectIconRequestSchema,
      SetProjectIconResponseSchema,
      init,
      SIGNED_RPC_TIMEOUT_MS,
    );
  }

  listMachineRepos(machineId: string, under: string = "") {
    return this.call(
      "ListMachineRepos",
      ListMachineReposRequestSchema,
      ListMachineReposResponseSchema,
      { machineId, under },
      60000,
    );
  }

  listMachineFolders(machineId: string, path: string = "", hidden: boolean = false) {
    return this.call(
      "ListMachineFolders",
      ListMachineFoldersRequestSchema,
      ListFoldersResponseSchema,
      { machineId, path, hidden },
      60000,
    );
  }

  createMachineFolder(machineId: string, parent: string, name: string, gitInit: boolean = false) {
    return this.call(
      "CreateMachineFolder",
      CreateMachineFolderRequestSchema,
      CreateMachineFolderResponseSchema,
      { machineId, parent, name, gitInit },
      SIGNED_RPC_TIMEOUT_MS,
    );
  }

  listWorkspaces(machineId: string, cached: boolean = false) {
    return this.call(
      "ListWorkspaces",
      ListWorkspacesRequestSchema,
      ListWorkspacesResponseSchema,
      { machineId, cached },
      120000,
    );
  }

  releaseWorkspaces(init: MessageInitShape<typeof ReleaseWorkspacesRequestSchema>) {
    return this.call("ReleaseWorkspaces", ReleaseWorkspacesRequestSchema, ReleaseWorkspacesResponseSchema, init, 120000);
  }

  setWorkspacePolicy(init: MessageInitShape<typeof SetWorkspacePolicyRequestSchema>) {
    return this.call("SetWorkspacePolicy", SetWorkspacePolicyRequestSchema, SetWorkspacePolicyResponseSchema, init);
  }

  listClients() {
    return this.call("ListClients", ListClientsRequestSchema, ListClientsResponseSchema);
  }

  updateClient(init: MessageInitShape<typeof UpdateClientRequestSchema>) {
    return this.call(
      "UpdateClient",
      UpdateClientRequestSchema,
      UpdateClientResponseSchema,
      init,
      SIGNED_RPC_TIMEOUT_MS,
    );
  }

  renameClient(grantId: string, label: string, extra?: { icon?: string; image?: Uint8Array }) {
    return this.call(
      "RenameClient",
      RenameClientRequestSchema,
      RenameClientResponseSchema,
      { grantId, label, ...extra },
      SIGNED_RPC_TIMEOUT_MS,
    );
  }

  revokeClient(grantId: string) {
    return this.call("RevokeClient", RevokeClientRequestSchema, RevokeClientResponseSchema, { grantId }, 60000);
  }

  listWakes(clientId: string = "") {
    return this.call("ListWakes", ListWakesRequestSchema, ListWakesResponseSchema, { clientId });
  }

  setWake(init: MessageInitShape<typeof SetWakeRequestSchema>) {
    return this.call("SetWake", SetWakeRequestSchema, SetWakeResponseSchema, init);
  }

  checkWake(clientId: string, name: string) {
    return this.call("CheckWake", CheckWakeRequestSchema, CheckWakeResponseSchema, { clientId, name }, 30000);
  }

  clearWake(init: MessageInitShape<typeof ClearWakeRequestSchema>) {
    return this.call("ClearWake", ClearWakeRequestSchema, ClearWakeResponseSchema, init);
  }

  openWakeLink(code: string) {
    return this.call("OpenWakeLink", OpenWakeLinkRequestSchema, OpenWakeLinkResponseSchema, { code });
  }

  // --- Sessions, Migration, Import, Collaboration & Web Share ---
  listSessions(init?: MessageInitShape<typeof ListSessionsRequestSchema>) {
    return this.call("ListSessions", ListSessionsRequestSchema, ListSessionsResponseSchema, init);
  }

  watchSessions(
    init: MessageInitShape<typeof WatchSessionsRequestSchema> | undefined,
    onEvent: (ev: WatchSessionsResponse) => void,
    onEnd: (err: string) => void,
  ): StreamHandle {
    return this.stream("WatchSessions", WatchSessionsRequestSchema, WatchSessionsResponseSchema, init, onEvent, onEnd);
  }

  listProviders(init: MessageInitShape<typeof ListProvidersRequestSchema>) {
    return this.call(
      `${SESSION_SERVICE_PREFIX}ListProviders`,
      ListProvidersRequestSchema,
      ListProvidersResponseSchema,
      init,
      30000,
    );
  }

  getSession(init: MessageInitShape<typeof GetSessionRequestSchema>) {
    return this.call(
      `${SESSION_SERVICE_PREFIX}GetSession`,
      GetSessionRequestSchema,
      GetSessionResponseSchema,
      init,
      20000,
    );
  }

  subscribeSession(
    init: MessageInitShape<typeof SubscribeSessionRequestSchema>,
    onEvent: (ev: SessionEvent) => void,
    onEnd: (err: string) => void,
  ): StreamHandle {
    return this.stream(
      `${SESSION_SERVICE_PREFIX}SubscribeSession`,
      SubscribeSessionRequestSchema,
      SessionEventSchema,
      init,
      onEvent,
      onEnd,
    );
  }

  startSession(init: MessageInitShape<typeof StartSessionRequestSchema>) {
    return this.call(
      `${SESSION_SERVICE_PREFIX}StartSession`,
      StartSessionRequestSchema,
      StartSessionResponseSchema,
      {
        ...init,
        commandId: init.commandId || newCommandId(),
        locale: init.locale || currentBcp47Locale(),
      },
      30000,
    );
  }

  dispatchMessage(init: MessageInitShape<typeof DispatchMessageRequestSchema>) {
    return this.call(
      `${SESSION_SERVICE_PREFIX}DispatchMessage`,
      DispatchMessageRequestSchema,
      DispatchMessageResponseSchema,
      {
        ...init,
        commandId: init.commandId || newCommandId(),
        locale: init.locale || currentBcp47Locale(),
      },
      20000,
    );
  }

  interruptSession(init: MessageInitShape<typeof InterruptSessionRequestSchema>) {
    return this.call(
      `${SESSION_SERVICE_PREFIX}InterruptSession`,
      InterruptSessionRequestSchema,
      InterruptSessionResponseSchema,
      { ...init, commandId: init.commandId || newCommandId() },
    );
  }

  stopBackgroundTask(init: MessageInitShape<typeof StopBackgroundTaskRequestSchema>) {
    return this.call(
      `${SESSION_SERVICE_PREFIX}StopBackgroundTask`,
      StopBackgroundTaskRequestSchema,
      StopBackgroundTaskResponseSchema,
      { ...init, commandId: init.commandId || newCommandId() },
    );
  }

  manageQueue(init: MessageInitShape<typeof ManageQueueRequestSchema>) {
    return this.call(
      `${SESSION_SERVICE_PREFIX}ManageQueue`,
      ManageQueueRequestSchema,
      ManageQueueResponseSchema,
      { ...init, commandId: init.commandId || newCommandId() },
    );
  }

  updateProposal(init: MessageInitShape<typeof UpdateProposalRequestSchema>) {
    return this.call(
      `${SESSION_SERVICE_PREFIX}UpdateProposal`,
      UpdateProposalRequestSchema,
      UpdateProposalResponseSchema,
      { ...init, commandId: init.commandId || newCommandId() },
      20000,
    );
  }

  resolveProposal(init: MessageInitShape<typeof ResolveProposalRequestSchema>) {
    return this.call(
      `${SESSION_SERVICE_PREFIX}ResolveProposal`,
      ResolveProposalRequestSchema,
      ResolveProposalResponseSchema,
      { ...init, commandId: init.commandId || newCommandId() },
      20000,
    );
  }

  respondRuntimeRequest(init: MessageInitShape<typeof RespondRuntimeRequestRequestSchema>) {
    return this.call(
      `${SESSION_SERVICE_PREFIX}RespondRuntimeRequest`,
      RespondRuntimeRequestRequestSchema,
      RespondRuntimeRequestResponseSchema,
      { ...init, commandId: init.commandId || newCommandId() },
      20000,
    );
  }

  updateSession(init: MessageInitShape<typeof UpdateSessionRequestSchema>) {
    return this.call(
      `${SESSION_SERVICE_PREFIX}UpdateSession`,
      UpdateSessionRequestSchema,
      UpdateSessionResponseSchema,
      { ...init, commandId: init.commandId || newCommandId() },
    );
  }

  markSessionsSeen(init: MessageInitShape<typeof MarkSessionsSeenRequestSchema>) {
    return this.call(
      `${SESSION_SERVICE_PREFIX}MarkSessionsSeen`,
      MarkSessionsSeenRequestSchema,
      MarkSessionsSeenResponseSchema,
      init,
    );
  }

  deleteSession(machineId: string, sessionId: string) {
    return this.call(
      `${SESSION_SERVICE_PREFIX}DeleteSession`,
      DeleteSessionRequestSchema,
      DeleteSessionResponseSchema,
      { commandId: newCommandId(), machineId, sessionId },
    );
  }

  checkArchive(init: MessageInitShape<typeof CheckArchiveRequestSchema>) {
    return this.call(
      `${SESSION_SERVICE_PREFIX}CheckArchive`,
      CheckArchiveRequestSchema,
      CheckArchiveResponseSchema,
      init,
    );
  }

  forkSession(init: MessageInitShape<typeof ForkSessionRequestSchema>) {
    return this.call(
      `${SESSION_SERVICE_PREFIX}ForkSession`,
      ForkSessionRequestSchema,
      ForkSessionResponseSchema,
      {
        ...init,
        commandId: init.commandId || newCommandId(),
        locale: init.locale || currentBcp47Locale(),
      },
      25000,
    );
  }

  listCheckpoints(machineId: string, sessionId: string) {
    return this.call(
      `${SESSION_SERVICE_PREFIX}ListCheckpoints`,
      ListCheckpointsRequestSchema,
      ListCheckpointsResponseSchema,
      { machineId, sessionId },
    );
  }

  rollbackCheckpoint(init: MessageInitShape<typeof RollbackCheckpointRequestSchema>) {
    return this.call(
      `${SESSION_SERVICE_PREFIX}RollbackCheckpoint`,
      RollbackCheckpointRequestSchema,
      RollbackCheckpointResponseSchema,
      { ...init, commandId: init.commandId || newCommandId() },
      25000,
    );
  }

  getDiff(init: MessageInitShape<typeof GetDiffRequestSchema>) {
    return this.call(`${SESSION_SERVICE_PREFIX}GetDiff`, GetDiffRequestSchema, GetDiffResponseSchema, init, 20000);
  }

  refreshGitStatus(
    machineId: string,
    sessionIdOrIds: string | readonly string[],
    syncRemote: boolean = false,
    force: boolean = false,
  ) {
    const sessionIds = typeof sessionIdOrIds === "string" ? [sessionIdOrIds] : [...sessionIdOrIds];
    return this.call(
      `${SESSION_SERVICE_PREFIX}RefreshGitStatus`,
      RefreshGitStatusRequestSchema,
      RefreshGitStatusResponseSchema,
      { machineId, sessionIds, syncRemote, force },
    );
  }

  resolveFiles(init: MessageInitShape<typeof ResolveFilesRequestSchema>) {
    return this.call(
      `${SESSION_SERVICE_PREFIX}ResolveFiles`,
      ResolveFilesRequestSchema,
      ResolveFilesResponseSchema,
      init,
      20000,
    );
  }

  listFiles(init: MessageInitShape<typeof ListFilesRequestSchema>) {
    return this.call(`${SESSION_SERVICE_PREFIX}ListFiles`, ListFilesRequestSchema, ListFilesResponseSchema, init);
  }

  readFile(init: MessageInitShape<typeof ReadFileRequestSchema>) {
    return this.call(`${SESSION_SERVICE_PREFIX}ReadFile`, ReadFileRequestSchema, ReadFileResponseSchema, init, 20000);
  }

  readFileBytes(init: MessageInitShape<typeof ReadFileBytesRequestSchema>) {
    return this.call(
      `${SESSION_SERVICE_PREFIX}ReadFileBytes`,
      ReadFileBytesRequestSchema,
      ReadFileBytesResponseSchema,
      init,
      30000,
    );
  }

  uploadBlob(init: MessageInitShape<typeof UploadBlobRequestSchema>) {
    return this.call(
      `${SESSION_SERVICE_PREFIX}UploadBlob`,
      UploadBlobRequestSchema,
      UploadBlobResponseSchema,
      init,
      30000,
    );
  }

  downloadBlob(init: MessageInitShape<typeof DownloadBlobRequestSchema>) {
    return this.call(
      `${SESSION_SERVICE_PREFIX}DownloadBlob`,
      DownloadBlobRequestSchema,
      DownloadBlobResponseSchema,
      init,
      20000,
    );
  }

  runCommand(
    init: MessageInitShape<typeof RunCommandRequestSchema>,
    onEvent: (ev: RunCommandEvent) => void,
    onEnd: (err: string) => void,
  ): StreamHandle {
    return this.stream(
      `${SESSION_SERVICE_PREFIX}RunCommand`,
      RunCommandRequestSchema,
      RunCommandEventSchema,
      init,
      onEvent,
      onEnd,
    );
  }

  searchSessions(init: MessageInitShape<typeof SearchSessionsRequestSchema>) {
    return this.call(
      `${SESSION_SERVICE_PREFIX}SearchSessions`,
      SearchSessionsRequestSchema,
      SearchSessionsResponseSchema,
      init,
      30000,
    );
  }

  resolvePullRequests(init: MessageInitShape<typeof ResolvePullRequestsRequestSchema>) {
    return this.call(
      `${SESSION_SERVICE_PREFIX}ResolvePullRequests`,
      ResolvePullRequestsRequestSchema,
      ResolvePullRequestsResponseSchema,
      init,
      20000,
    );
  }

  listOutbox(init?: MessageInitShape<typeof ListOutboxRequestSchema>) {
    return this.call(`${SESSION_SERVICE_PREFIX}ListOutbox`, ListOutboxRequestSchema, ListOutboxResponseSchema, init);
  }

  listImportableSessions(init: MessageInitShape<typeof ListImportableSessionsRequestSchema>) {
    return this.call(
      `${SESSION_SERVICE_PREFIX}ListImportableSessions`,
      ListImportableSessionsRequestSchema,
      ListImportableSessionsResponseSchema,
      init,
      30000,
    );
  }

  importSession(init: MessageInitShape<typeof ImportSessionRequestSchema>) {
    return this.call(
      `${SESSION_SERVICE_PREFIX}ImportSession`,
      ImportSessionRequestSchema,
      ImportSessionResponseSchema,
      { ...init, commandId: init.commandId || newCommandId() },
      60000,
    );
  }

  importSessions(init: MessageInitShape<typeof ImportSessionsRequestSchema>) {
    return this.call(
      `${SESSION_SERVICE_PREFIX}ImportSessions`,
      ImportSessionsRequestSchema,
      ImportSessionsResponseSchema,
      { ...init, commandId: init.commandId || newCommandId() },
      60000,
    );
  }

  getImportJob(init: MessageInitShape<typeof GetImportJobRequestSchema>) {
    return this.call(`${SESSION_SERVICE_PREFIX}GetImportJob`, GetImportJobRequestSchema, ImportJobSchema, init);
  }

  stopImportJob(init: MessageInitShape<typeof StopImportJobRequestSchema>) {
    return this.call(`${SESSION_SERVICE_PREFIX}StopImportJob`, StopImportJobRequestSchema, ImportJobSchema, {
      ...init,
      commandId: init.commandId || newCommandId(),
    });
  }

  setAutoImport(init: MessageInitShape<typeof SetAutoImportRequestSchema>) {
    return this.call(
      `${SESSION_SERVICE_PREFIX}SetAutoImport`,
      SetAutoImportRequestSchema,
      SetAutoImportResponseSchema,
      { ...init, commandId: init.commandId || newCommandId() },
    );
  }

  migrateSession(
    init: MessageInitShape<typeof MigrateSessionRequestSchema>,
    onProgress: (p: MigrateSessionProgress) => void,
    onEnd: (err: string) => void,
  ): StreamHandle {
    return this.stream(
      "MigrateSession",
      MigrateSessionRequestSchema,
      MigrateSessionProgressSchema,
      init,
      onProgress,
      onEnd,
    );
  }

  cancelSessionMigration(migrationId: string) {
    return this.call(
      "CancelSessionMigration",
      CancelSessionMigrationRequestSchema,
      CancelSessionMigrationResponseSchema,
      { migrationId },
    );
  }

  abortSessionMigration(init: MessageInitShape<typeof AbortSessionMigrationRequestSchema>) {
    return this.call(
      `${SESSION_SERVICE_PREFIX}AbortSessionMigration`,
      AbortSessionMigrationRequestSchema,
      AbortSessionMigrationResponseSchema,
      init,
      20000,
    );
  }

  syncMigrationIgnoredFiles(init: MessageInitShape<typeof SyncMigrationIgnoredFilesRequestSchema>) {
    return this.call(
      `${SESSION_SERVICE_PREFIX}SyncMigrationIgnoredFiles`,
      SyncMigrationIgnoredFilesRequestSchema,
      SyncMigrationIgnoredFilesResponseSchema,
      init,
      60000,
    );
  }

  listSessionModels(sessionId: string) {
    return this.call("ListSessionModels", ListSessionModelsRequestSchema, ListSessionModelsResponseSchema, {
      sessionId,
    });
  }

  createShareInvite(init: MessageInitShape<typeof CreateShareInviteRequestSchema>) {
    return this.call("CreateShareInvite", CreateShareInviteRequestSchema, CreateShareInviteResponseSchema, init, 60000);
  }

  inviteShareByEmail(init: MessageInitShape<typeof InviteShareByEmailRequestSchema>) {
    return this.call(
      "InviteShareByEmail",
      InviteShareByEmailRequestSchema,
      InviteShareByEmailResponseSchema,
      { ...init, locale: init.locale || currentBcp47Locale() },
      30000,
    );
  }

  previewShareInvite(link: string) {
    return this.call("PreviewShareInvite", PreviewShareInviteRequestSchema, PreviewShareInviteResponseSchema, {
      link,
    });
  }

  acceptShareInvite(link: string) {
    return this.call("AcceptShareInvite", AcceptShareInviteRequestSchema, AcceptShareInviteResponseSchema, { link });
  }

  approveShareRequest(offerId: string) {
    return this.call(
      "ApproveShareRequest",
      ApproveShareRequestRequestSchema,
      ApproveShareRequestResponseSchema,
      { offerId },
      SIGNED_RPC_TIMEOUT_MS,
    );
  }

  declineShareRequest(offerId: string) {
    return this.call("DeclineShareRequest", DeclineShareRequestRequestSchema, DeclineShareRequestResponseSchema, {
      offerId,
    });
  }

  revokeShare(shareId: string) {
    return this.call("RevokeShare", RevokeShareRequestSchema, RevokeShareResponseSchema, { shareId });
  }

  changeShare(init: MessageInitShape<typeof ChangeShareRequestSchema>) {
    return this.call("ChangeShare", ChangeShareRequestSchema, ChangeShareResponseSchema, init, SIGNED_RPC_TIMEOUT_MS);
  }

  dropShare(shareId: string) {
    return this.call("DropShare", DropShareRequestSchema, DropShareResponseSchema, { shareId });
  }

  publishSession(init: MessageInitShape<typeof PublishSessionRequestSchema>) {
    return this.call(
      "PublishSession",
      PublishSessionRequestSchema,
      PublishSessionResponseSchema,
      init,
      SIGNED_RPC_TIMEOUT_MS,
    );
  }

  unpublishSession(publishId: string) {
    return this.call("UnpublishSession", UnpublishSessionRequestSchema, UnpublishSessionResponseSchema, { publishId }, 30000);
  }

  setPublishedSessionMode(publishId: string, mode: PublishMode) {
    return this.call(
      "SetPublishedSessionMode",
      SetPublishedSessionModeRequestSchema,
      SetPublishedSessionModeResponseSchema,
      { publishId, mode },
      30000,
    );
  }

  addPublishedSessionViewer(publishId: string, email: string, locale: string = currentBcp47Locale()) {
    return this.call(
      "AddPublishedSessionViewer",
      AddPublishedSessionViewerRequestSchema,
      AddPublishedSessionViewerResponseSchema,
      { publishId, email, locale },
      30000,
    );
  }

  removePublishedSessionViewer(publishId: string, viewerId: string) {
    return this.call(
      "RemovePublishedSessionViewer",
      RemovePublishedSessionViewerRequestSchema,
      RemovePublishedSessionViewerResponseSchema,
      { publishId, viewerId },
      30000,
    );
  }

  answerPublishedSessionRequest(publishId: string, viewerId: string, allow: boolean) {
    return this.call(
      "AnswerPublishedSessionRequest",
      AnswerPublishedSessionRequestRequestSchema,
      AnswerPublishedSessionRequestResponseSchema,
      { publishId, viewerId, allow },
      30000,
    );
  }

  // --- Her Assistant ---
  setHer(init: MessageInitShape<typeof SetHerRequestSchema>) {
    return this.call("SetHer", SetHerRequestSchema, SetHerResponseSchema, init, SIGNED_RPC_TIMEOUT_MS);
  }

  setHerAssistantMode(init: MessageInitShape<typeof SetHerAssistantModeRequestSchema>) {
    return this.call(
      "SetHerAssistantMode",
      SetHerAssistantModeRequestSchema,
      SetHerAssistantModeResponseSchema,
      init,
      SIGNED_RPC_TIMEOUT_MS,
    );
  }

  setHerCommandConnector(init: MessageInitShape<typeof SetHerCommandConnectorRequestSchema>) {
    return this.call(
      "SetHerCommandConnector",
      SetHerCommandConnectorRequestSchema,
      SetHerCommandConnectorResponseSchema,
      init,
      SIGNED_RPC_TIMEOUT_MS,
    );
  }

  getHerConversation(machineId: string) {
    return this.call(
      "GetHerConversation",
      GetHerConversationRequestSchema,
      GetHerConversationResponseSchema,
      { machineId },
    );
  }

  herSend(init: MessageInitShape<typeof HerSendRequestSchema>) {
    return this.call("HerSend", HerSendRequestSchema, HerSendResponseSchema, init, 25000);
  }

  listHerWaiting(machineId: string = "", botId: string = "") {
    return this.call("ListHerWaiting", ListHerWaitingRequestSchema, ListHerWaitingResponseSchema, {
      machineId,
      botId,
    });
  }

  deleteHerWaiting(machineIdOrId: string, maybeId?: string) {
    const init =
      maybeId !== undefined ? { machineId: machineIdOrId, id: maybeId } : { id: machineIdOrId };
    return this.call("DeleteHerWaiting", DeleteHerWaitingRequestSchema, DeleteHerWaitingResponseSchema, init);
  }

  getHerConsole(machineId: string) {
    return this.call("GetHerConsole", GetHerConsoleRequestSchema, GetHerConsoleResponseSchema, { machineId });
  }

  herUpload(machineId: string, botId: string, localPath: string) {
    return this.call(
      "HerUpload",
      HerUploadRequestSchema,
      HerUploadResponseSchema,
      { machineId, botId, localPath },
      120000,
    );
  }

  herDownloadToLocalDir(machineId: string, botId: string, path: string, localDir: string) {
    return this.call(
      "HerDownload",
      HerDownloadRequestSchema,
      HerDownloadResponseSchema,
      { machineId, botId, path, localDir },
      60000,
    );
  }

  async herCallAlone(
    machineId: string,
    method: string,
    params?: unknown,
    timeoutMs: number = 90000,
  ): Promise<CallResult> {
    const enc = new TextEncoder();
    const callProto = create(HerProtoCallRequestSchema, {
      connectionId: "",
      locale: currentBcp47Locale(),
      request: create(HerRequestSchema, {
        method,
        params: params !== undefined ? enc.encode(JSON.stringify(params)) : new Uint8Array(0),
      }),
    });
    const resp = await this.call(
      "HerCall",
      HerCallRequestSchema,
      HerProtoCallResponseSchema,
      { machineId, call: callProto },
      timeoutMs,
    );
    return decodeHerResponse(resp.response);
  }

  openHerRpcClient(
    machineId: string,
    options: {
      setup?: HerSetupRequest[];
      onOpened?: (responses: CallResult[], connectionId: string) => void;
    } = {},
  ): { rpc: RpcClient; close: () => void } {
    const enc = new TextEncoder();
    const dec = new TextDecoder();
    const adapter: CallAdapter = {
      open: (signal: AbortSignal, setup: HerSetupRequest[]): AsyncIterable<ConnectionEvent> => {
        const self = this;
        return {
          [Symbol.asyncIterator](): AsyncIterator<ConnectionEvent> {
            const queue: Array<ConnectionEvent | null> = [];
            let waiter: ((item: IteratorResult<ConnectionEvent>) => void) | null = null;
            let ended = false;

            const push = (ev: ConnectionEvent | null) => {
              if (waiter) {
                const w = waiter;
                waiter = null;
                if (ev === null) {
                  w({ value: undefined, done: true });
                } else {
                  w({ value: ev, done: false });
                }
              } else {
                queue.push(ev);
              }
            };

            const openReq = create(OpenRequestSchema, {
              setup: setup.map((s) =>
                create(HerRequestSchema, {
                  method: s.method,
                  params: s.params !== undefined ? enc.encode(JSON.stringify(s.params)) : new Uint8Array(0),
                }),
              ),
            });

            const handle = self.stream(
              "HerOpen",
              HerOpenRequestSchema,
              OpenEventSchema,
              { machineId, open: openReq },
              (frame) => {
                if (frame.kind.case === "opened") {
                  push({
                    opened: {
                      connectionId: frame.kind.value.connectionId,
                      responses: frame.kind.value.responses.map(decodeHerResponse),
                    },
                  });
                } else if (frame.kind.case === "notification") {
                  let params: unknown = {};
                  if (frame.kind.value.params.length > 0) {
                    try {
                      params = JSON.parse(dec.decode(frame.kind.value.params));
                    } catch {
                      params = {};
                    }
                  }
                  push({
                    notification: {
                      method: frame.kind.value.method,
                      params,
                    },
                  });
                }
              },
              () => {
                if (!ended) {
                  ended = true;
                  push(null);
                }
              },
            );

            signal.addEventListener("abort", () => {
              handle.close();
              if (!ended) {
                ended = true;
                push(null);
              }
            });

            return {
              next(): Promise<IteratorResult<ConnectionEvent>> {
                if (queue.length > 0) {
                  const item = queue.shift() ?? null;
                  if (item === null) return Promise.resolve({ value: undefined, done: true });
                  return Promise.resolve({ value: item, done: false });
                }
                if (ended) return Promise.resolve({ value: undefined, done: true });
                return new Promise((resolve) => {
                  waiter = resolve;
                });
              },
              return(): Promise<IteratorResult<ConnectionEvent>> {
                handle.close();
                ended = true;
                return Promise.resolve({ value: undefined, done: true });
              },
            };
          },
        };
      },
      call: async (connectionId: string, method: string, params: unknown): Promise<CallResult> => {
        const callProto = create(HerProtoCallRequestSchema, {
          connectionId,
          locale: currentBcp47Locale(),
          request: create(HerRequestSchema, {
            method,
            params: params !== undefined ? enc.encode(JSON.stringify(params)) : new Uint8Array(0),
          }),
        });
        const resp = await this.call(
          "HerCall",
          HerCallRequestSchema,
          HerProtoCallResponseSchema,
          { machineId, call: callProto },
          30000,
        );
        return decodeHerResponse(resp.response);
      },
    };
    const transport = openCallTransport(adapter, options);
    const rpc = new RpcClient(transport);
    return {
      rpc,
      close: () => transport.close(),
    };
  }
}

// --- Screen Computer Control Binary Helpers ---

export function encodeScreenMove(x: number, y: number, order: number = 0): Uint8Array {
  return toBinary(
    InputSchema,
    create(InputSchema, {
      order,
      event: { case: "move", value: create(MoveSchema, { x, y }) },
    }),
  );
}

export function encodeScreenButton(
  x: number,
  y: number,
  down: boolean,
  rightButton: boolean = false,
  clicks: number = 1,
  order: number = 0,
): Uint8Array {
  return toBinary(
    InputSchema,
    create(InputSchema, {
      order,
      event: {
        case: "button",
        value: create(ButtonSchema, {
          x,
          y,
          down,
          clicks,
          button: rightButton ? MouseButton.RIGHT : MouseButton.LEFT,
        }),
      },
    }),
  );
}

export function encodeScreenWheel(x: number, y: number, dx: number, dy: number, order: number = 0): Uint8Array {
  return toBinary(
    InputSchema,
    create(InputSchema, {
      order,
      event: { case: "wheel", value: create(WheelSchema, { x, y, dx, dy }) },
    }),
  );
}

export function encodeScreenKey(
  namedKey: NamedKey,
  character: string,
  mods: { command?: boolean; option?: boolean; control?: boolean; shift?: boolean } = {},
  order: number = 0,
): Uint8Array {
  return toBinary(
    InputSchema,
    create(InputSchema, {
      order,
      event: {
        case: "key",
        value: create(KeySchema, {
          key: namedKey,
          character,
          command: mods.command === true,
          option: mods.option === true,
          control: mods.control === true,
          shift: mods.shift === true,
        }),
      },
    }),
  );
}

export function encodeScreenText(text: string, terminalPaste: boolean = false, order: number = 0): Uint8Array {
  return toBinary(
    InputSchema,
    create(InputSchema, {
      order,
      event: {
        case: "text",
        value: create(TextSchema, {
          text,
          paste: terminalPaste ? Paste.TERMINAL : Paste.APP,
        }),
      },
    }),
  );
}

export function encodeScreenClipboard(text: string, terminalPaste: boolean, order: number = 0): Uint8Array {
  return toBinary(
    InputSchema,
    create(InputSchema, {
      order,
      event: {
        case: "clipboard",
        value: create(ClipboardSchema, {
          text,
          paste: terminalPaste ? Paste.TERMINAL : Paste.APP,
        }),
      },
    }),
  );
}

export function encodeScreenShowPointer(shown: boolean, order: number = 0): Uint8Array {
  return toBinary(
    InputSchema,
    create(InputSchema, {
      order,
      event: {
        case: "showPointer",
        value: create(ShowPointerSchema, { shown }),
      },
    }),
  );
}

export function decodeScreenEvent(protoBytes: ArrayBuffer | Uint8Array): ScreenEvent {
  const bytes = protoBytes instanceof Uint8Array ? protoBytes : new Uint8Array(protoBytes);
  return fromBinary(ScreenEventSchema, bytes);
}

export { NamedKey, type MigrateSessionProgress, type PublishMode, type RuntimeMode };
