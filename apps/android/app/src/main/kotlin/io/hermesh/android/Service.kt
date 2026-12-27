@file:Suppress("ktlint:standard:no-wildcard-imports", "WildcardImport") // the generated protocol's many messages

package io.hermesh.android

import com.google.protobuf.ByteString
import com.google.protobuf.MessageLite
import com.google.protobuf.Parser
import hermesh.identity.v1.Identity
import hermesh.local.v1.Local
import hermesh.machine.v1.Machine
import hermesh.session.v1.SessionOuterClass.*
import io.hermesh.kit.APIError
import io.hermesh.kit.LocalAPI
import io.hermesh.kit.Strings
import kotlinx.coroutines.flow.Flow
import kotlinx.coroutines.flow.emptyFlow
import kotlinx.coroutines.flow.flow
import kotlinx.coroutines.flow.map
import java.util.UUID

/** The same messages drive both the real core and the in-memory demo. */
class AppAPI private constructor(val live: LocalAPI?, val demo: DemoService?) {
    constructor(live: LocalAPI) : this(live, null)
    constructor(demo: DemoService) : this(null, demo)

    suspend fun <Res> call(method: String, req: MessageLite, parser: Parser<Res>, timeout: Int = 10): Res {
        live?.let { return it.call(method, req, parser, timeout) }
        val demo = demo ?: throw kotlinx.coroutines.CancellationException()
        return parser.parseFrom(demo.call(method, req.toByteArray()))
    }

    fun <Res> stream(method: String, req: MessageLite, parser: Parser<Res>): Flow<Res> {
        live?.let { return it.stream(method, req, parser) }
        val demo = demo ?: return emptyFlow()
        return flow { demo.stream(method, req.toByteArray()).collect { emit(it) } }.map { parser.parseFrom(it) }
    }
}

/** How long a call that waits for the owner's fingerprint or screen lock may take. */
const val signingTimeout = 180

/** The language this app shows, as a BCP 47 tag ("zh-CN", "zh-TW", "en", ...) the machines take as the locale. */
object AppLocale {
    val current: String
        get() {
            val lower = Strings.language.replace('_', '-').lowercase()
            if (lower.startsWith("zh")) {
                return if (lower.contains("hant") || lower.contains("-tw") || lower.contains("-hk") || lower.contains("-mo")) "zh-TW" else "zh-CN"
            }
            if (lower.startsWith("en")) return "en"
            return lower.substringBefore('-').ifEmpty { "en" }
        }
}

private const val sessionSvc = "/hermesh.session.v1.SessionService"

private fun commandID() = UUID.randomUUID().toString().uppercase()

suspend fun AppAPI.status(): Local.GetStatusResponse = call("GetStatus", Local.GetStatusRequest.getDefaultInstance(), Local.GetStatusResponse.parser())

suspend fun AppAPI.listSessions(limit: Int = 50, before: SessionCursor? = null): Local.ListSessionsResponse {
    val r = Local.ListSessionsRequest.newBuilder().setLimit(limit).setView(SessionView.SESSION_VIEW_BASIC)
    before?.let { r.before = it }
    return call("ListSessions", r.build(), Local.ListSessionsResponse.parser())
}

/** The owner's world, then each change (docs/state-sync.md): nothing is polled. */
fun AppAPI.watch(): Flow<Local.WatchResponse> = stream("Watch", Local.WatchRequest.getDefaultInstance(), Local.WatchResponse.parser())

// Unified SessionService

suspend fun AppAPI.listProviders(machineID: String, projectID: String = "", refresh: Boolean = false): ListProvidersResponse =
    call("$sessionSvc/ListProviders", ListProvidersRequest.newBuilder().setMachineId(machineID).setProjectId(projectID).setRefresh(refresh).build(), ListProvidersResponse.parser(), 15)

suspend fun AppAPI.startSession(r: StartSessionRequest): StartSessionResponse {
    val req = if (r.locale.isEmpty()) r.toBuilder().setLocale(AppLocale.current).build() else r
    return call("$sessionSvc/StartSession", req, StartSessionResponse.parser(), 30)
}

suspend fun AppAPI.getSession(sessionID: String, machineID: String = "", cachedOnly: Boolean = false, compact: Boolean = false, itemLimit: Int = 0, beforeItemSeq: Long = 0): GetSessionResponse =
    call(
        "$sessionSvc/GetSession",
        GetSessionRequest.newBuilder().setMachineId(machineID).setSessionId(sessionID).setCachedOnly(cachedOnly).setCompact(compact).setItemLimit(itemLimit)
            .setBeforeItemSeq(beforeItemSeq).build(),
        GetSessionResponse.parser(), 15,
    )

fun AppAPI.subscribeSession(sessionID: String, machineID: String = "", afterSeq: Long = 0): Flow<SessionEvent> =
    stream("$sessionSvc/SubscribeSession", SubscribeSessionRequest.newBuilder().setMachineId(machineID).setSessionId(sessionID).setAfterSeq(afterSeq).build(), SessionEvent.parser())

/** SubscribeSession in batches: each batch is every event that arrived before the page got to it. */
fun AppAPI.subscribeSessionBatched(sessionID: String, machineID: String = "", afterSeq: Long = 0): Flow<List<SessionEvent>> =
    live?.subscribeSessionBatched(sessionID, machineID, afterSeq) ?: subscribeSession(sessionID, machineID, afterSeq).map { listOf(it) }

fun AppAPI.runCommand(sessionID: String, command: String, machineID: String = ""): Flow<RunCommandEvent> =
    stream("$sessionSvc/RunCommand", RunCommandRequest.newBuilder().setMachineId(machineID).setSessionId(sessionID).setCommand(command).build(), RunCommandEvent.parser())

suspend fun AppAPI.dispatchMessage(r: DispatchMessageRequest): DispatchMessageResponse {
    val req = if (r.locale.isEmpty()) r.toBuilder().setLocale(AppLocale.current).build() else r
    return call("$sessionSvc/DispatchMessage", req, DispatchMessageResponse.parser(), 20)
}

/** The owner sends or declines a message a collaborator wrote (docs/collaboration-collaborator.md §3.2). */
suspend fun AppAPI.resolveProposal(r: ResolveProposalRequest): ResolveProposalResponse =
    call("$sessionSvc/ResolveProposal", r, ResolveProposalResponse.parser(), 20)

/** Its author edits or withdraws a waiting message, or acknowledges that it was declined. */
suspend fun AppAPI.updateProposal(r: UpdateProposalRequest): UpdateProposalResponse =
    call("$sessionSvc/UpdateProposal", r, UpdateProposalResponse.parser(), 15)

suspend fun AppAPI.uploadBlob(machineID: String = "", name: String, mimeType: String, data: ByteArray): UploadBlobResponse =
    call(
        "$sessionSvc/UploadBlob",
        UploadBlobRequest.newBuilder().setMachineId(machineID).setName(name).setMimeType(mimeType).setData(ByteString.copyFrom(data)).build(),
        UploadBlobResponse.parser(), 60,
    )

// A session's files (docs/session-files.md §6): read when opened, as a turn left them or as they are now.

suspend fun AppAPI.resolveFiles(sessionID: String, run: String, paths: List<String>): ResolveFilesResponse =
    call("$sessionSvc/ResolveFiles", ResolveFilesRequest.newBuilder().setSessionId(sessionID).setRunId(run).addAllPaths(paths).build(), ResolveFilesResponse.parser(), 20)

suspend fun AppAPI.listFiles(sessionID: String, run: String, dir: String): ListFilesResponse =
    call("$sessionSvc/ListFiles", ListFilesRequest.newBuilder().setSessionId(sessionID).setRunId(run).setDir(dir).build(), ListFilesResponse.parser(), 20)

suspend fun AppAPI.readFile(sessionID: String, run: String, path: String): ReadFileResponse =
    call("$sessionSvc/ReadFile", ReadFileRequest.newBuilder().setSessionId(sessionID).setRunId(run).setPath(path).build(), ReadFileResponse.parser(), 30)

suspend fun AppAPI.readFileBytes(sessionID: String, run: String, path: String, offset: Long, length: Int = 0): ReadFileBytesResponse =
    call(
        "$sessionSvc/ReadFileBytes",
        ReadFileBytesRequest.newBuilder().setSessionId(sessionID).setRunId(run).setPath(path).setOffset(offset).setLength(length).build(),
        ReadFileBytesResponse.parser(), 30,
    )

/** A whole file, a part at a time: its bytes and its type. */
suspend fun AppAPI.readWholeFile(sessionID: String, run: String, path: String): Pair<ByteArray, String> {
    val data = java.io.ByteArrayOutputStream()
    var mime = ""
    var size = Long.MAX_VALUE
    while (data.size().toLong() < size) {
        val r = readFileBytes(sessionID, run, path, data.size().toLong())
        size = r.size
        if (mime.isEmpty()) mime = r.mimeType
        if (r.data.isEmpty) break
        r.data.writeTo(data)
    }
    return data.toByteArray() to mime
}

suspend fun AppAPI.downloadBlob(sessionID: String, sha256: String, machineID: String = ""): ByteArray =
    call(
        "$sessionSvc/DownloadBlob", DownloadBlobRequest.newBuilder().setMachineId(machineID).setSessionId(sessionID).setBlobSha256(sha256).build(),
        DownloadBlobResponse.parser(), 30,
    ).data.toByteArray()

suspend fun AppAPI.respondRuntimeRequest(r: RespondRuntimeRequestRequest): RespondRuntimeRequestResponse =
    call("$sessionSvc/RespondRuntimeRequest", r, RespondRuntimeRequestResponse.parser(), 15)

suspend fun AppAPI.answer(sessionID: String, question: String, answers: List<Answer>, decline: Boolean): Session {
    val r = RespondRuntimeRequestRequest.newBuilder().setCommandId(commandID()).setSessionId(sessionID).setRequestId(question).setDecline(decline)
        .setDecision(if (decline) ApprovalDecision.APPROVAL_DECISION_DECLINE else ApprovalDecision.APPROVAL_DECISION_ACCEPT_ONCE)
    if (!decline) {
        for (a in answers) r.putAnswers(a.itemId, QuestionAnswer.newBuilder().addAllSelectedOptions(a.selectedList).setCustomText(a.text).build())
    }
    return respondRuntimeRequest(r.build()).session
}

suspend fun AppAPI.interrupt(sessionID: String, runID: String = "", force: Boolean = false): Session =
    call(
        "$sessionSvc/InterruptSession", InterruptSessionRequest.newBuilder().setCommandId(commandID()).setSessionId(sessionID).setRunId(runID).setForce(force).build(),
        InterruptSessionResponse.parser(), 15,
    ).session

suspend fun AppAPI.stopBackgroundTask(sessionID: String, taskID: String = ""): StopBackgroundTaskResponse =
    call("$sessionSvc/StopBackgroundTask", StopBackgroundTaskRequest.newBuilder().setSessionId(sessionID).setTaskId(taskID).build(), StopBackgroundTaskResponse.parser(), 15)

suspend fun AppAPI.rollbackCheckpoint(r: RollbackCheckpointRequest): RollbackCheckpointResponse {
    val req = if (r.commandId.isEmpty()) r.toBuilder().setCommandId(commandID()).build() else r
    return call("$sessionSvc/RollbackCheckpoint", req, RollbackCheckpointResponse.parser(), 30)
}

suspend fun AppAPI.forkSession(r: ForkSessionRequest): ForkSessionResponse {
    val req = r.toBuilder()
    if (req.commandId.isEmpty()) req.commandId = commandID()
    if (req.locale.isEmpty()) req.locale = AppLocale.current
    return call("$sessionSvc/ForkSession", req.build(), ForkSessionResponse.parser(), 30)
}

/** The session's side chat (docs/side-chat.md): the one it has, or a new empty one. */
suspend fun AppAPI.openSideChat(sessionID: String): Session =
    call("$sessionSvc/OpenSideChat", OpenSideChatRequest.newBuilder().setParentSessionId(sessionID).build(), OpenSideChatResponse.parser(), 20).session

suspend fun AppAPI.getSessionDiff(sessionID: String, checkpointID: String = "", machineID: String = "", statOnly: Boolean = false): GetDiffResponse =
    call(
        "$sessionSvc/GetDiff", GetDiffRequest.newBuilder().setMachineId(machineID).setSessionId(sessionID).setCheckpointId(checkpointID).setStatOnly(statOnly).build(),
        GetDiffResponse.parser(), 15,
    )

suspend fun AppAPI.manageQueue(r: ManageQueueRequest): ManageQueueResponse = call("$sessionSvc/ManageQueue", r, ManageQueueResponse.parser(), 15)

suspend fun AppAPI.updateSession(r: UpdateSessionRequest): UpdateSessionResponse = call("$sessionSvc/UpdateSession", r, UpdateSessionResponse.parser(), 15)

/** The owner has seen how the session's turns ended, up to [turns]. */
suspend fun AppAPI.markSeen(sessionID: String, turns: Int) {
    val seen = SeenSession.newBuilder().setSessionId(sessionID).setTurns(turns)
    call("$sessionSvc/MarkSessionsSeen", MarkSessionsSeenRequest.newBuilder().addSessions(seen).build(), MarkSessionsSeenResponse.parser(), 15)
}

suspend fun AppAPI.archive(sessionID: String, archived: Boolean, graceSeconds: Int = 0, deleteFiles: List<String> = emptyList()): UpdateSessionResponse {
    val r = UpdateSessionRequest.newBuilder().setCommandId(commandID()).setSessionId(sessionID).setHasArchived(true).setArchived(archived).addAllArchiveDeleteFiles(deleteFiles)
    if (archived && graceSeconds > 0) r.archiveGraceSeconds = graceSeconds
    return call("$sessionSvc/UpdateSession", r.build(), UpdateSessionResponse.parser(), if (archived && graceSeconds > 0) 15 else 60)
}

/** What archiving these would find in their worktrees; one its machine didn't tell of is left out. */
suspend fun AppAPI.checkArchive(sessionIDs: List<String>): List<ArchiveCheck> =
    call("$sessionSvc/CheckArchive", CheckArchiveRequest.newBuilder().addAllSessionIds(sessionIDs).build(), CheckArchiveResponse.parser(), 3).checksList

suspend fun AppAPI.delete(sessionID: String) {
    call("$sessionSvc/DeleteSession", DeleteSessionRequest.newBuilder().setCommandId(commandID()).setSessionId(sessionID).build(), DeleteSessionResponse.parser(), 60)
}

suspend fun AppAPI.rename(sessionID: String, title: String): Session =
    updateSession(UpdateSessionRequest.newBuilder().setCommandId(commandID()).setSessionId(sessionID).setTitle(title).build()).session

suspend fun AppAPI.setPinned(sessionID: String, pinned: Boolean): Session =
    updateSession(UpdateSessionRequest.newBuilder().setCommandId(commandID()).setSessionId(sessionID).setHasPinned(true).setPinned(pinned).build()).session

fun AppAPI.migrateSession(r: Local.MigrateSessionRequest): Flow<Local.MigrateSessionProgress> = stream("MigrateSession", r, Local.MigrateSessionProgress.parser())

suspend fun AppAPI.cancelSessionMigration(migrationID: String): Local.CancelSessionMigrationResponse =
    call("CancelSessionMigration", Local.CancelSessionMigrationRequest.newBuilder().setMigrationId(migrationID).build(), Local.CancelSessionMigrationResponse.parser(), 20)

suspend fun AppAPI.abortSessionMigration(sessionID: String, migrationID: String = ""): AbortSessionMigrationResponse =
    call(
        "$sessionSvc/AbortSessionMigration", AbortSessionMigrationRequest.newBuilder().setSessionId(sessionID).setMigrationId(migrationID).build(),
        AbortSessionMigrationResponse.parser(), 20,
    )

suspend fun AppAPI.syncMigrationIgnoredFiles(r: SyncMigrationIgnoredFilesRequest): SyncMigrationIgnoredFilesResponse =
    call("$sessionSvc/SyncMigrationIgnoredFiles", r, SyncMigrationIgnoredFilesResponse.parser(), 30)

suspend fun AppAPI.diff(sessionID: String): String =
    call("$sessionSvc/GetDiff", GetDiffRequest.newBuilder().setSessionId(sessionID).build(), GetDiffResponse.parser(), 30).diff

suspend fun AppAPI.diffDetail(sessionID: String, machineID: String = "", turn: Int = 0, path: String = "", statOnly: Boolean = false): GetDiffResponse =
    call(
        "$sessionSvc/GetDiff", GetDiffRequest.newBuilder().setSessionId(sessionID).setMachineId(machineID).setTurn(turn).setPath(path).setStatOnly(statOnly).build(),
        GetDiffResponse.parser(), 30,
    )

suspend fun AppAPI.refreshGitStatus(sessionIDs: List<String>, machineID: String = "", syncRemote: Boolean = false, force: Boolean = false): RefreshGitStatusResponse =
    call(
        "$sessionSvc/RefreshGitStatus",
        RefreshGitStatusRequest.newBuilder().setMachineId(machineID).addAllSessionIds(sessionIDs).setSyncRemote(syncRemote).setForce(force).build(),
        RefreshGitStatusResponse.parser(), 15,
    )

// LocalService

/** Work counted over a range, from what the core holds (docs/work-stats.md §7). */
suspend fun AppAPI.queryWork(r: Local.QueryWorkRequest): Local.QueryWorkResponse = call("QueryWork", r, Local.QueryWorkResponse.parser(), 30)

suspend fun AppAPI.machines(): List<Local.Machine> =
    call("ListMachines", Local.ListMachinesRequest.getDefaultInstance(), Local.ListMachinesResponse.parser()).machinesList

suspend fun AppAPI.clients(): List<Local.Client> = call("ListClients", Local.ListClientsRequest.getDefaultInstance(), Local.ListClientsResponse.parser()).clientsList

suspend fun AppAPI.devices(): List<Local.Device> = call("ListDevices", Local.ListDevicesRequest.getDefaultInstance(), Local.ListDevicesResponse.parser()).devicesList

suspend fun AppAPI.projects(machine: String = ""): Local.ListProjectsResponse =
    call("ListProjects", Local.ListProjectsRequest.newBuilder().setMachineId(machine).build(), Local.ListProjectsResponse.parser(), 20)

suspend fun AppAPI.pairings(): List<Local.PairingDetails> =
    call("ListPairingRequests", Local.ListPairingRequestsRequest.getDefaultInstance(), Local.ListPairingRequestsResponse.parser()).pairingsList

suspend fun AppAPI.lookupPairing(code: String): Local.PairingDetails =
    call("LookupPairing", Local.LookupPairingRequest.newBuilder().setCode(code).build(), Local.LookupPairingResponse.parser()).details

suspend fun AppAPI.approveClient(code: String, spec: Local.GrantSpec) {
    call("ApproveClientPairing", Local.ApproveClientPairingRequest.newBuilder().setCode(code).setSpec(spec).build(), Local.ApproveClientPairingResponse.parser(), signingTimeout)
}

suspend fun AppAPI.approveMachine(code: String, name: String): Local.ApproveMachinePairingResponse =
    call("ApproveMachinePairing", Local.ApproveMachinePairingRequest.newBuilder().setCode(code).setMachineName(name).build(), Local.ApproveMachinePairingResponse.parser(), signingTimeout)

suspend fun AppAPI.approveDevice(code: String): Local.ApproveDevicePairingResponse =
    call("ApproveDevicePairing", Local.ApproveDevicePairingRequest.newBuilder().setCode(code).build(), Local.ApproveDevicePairingResponse.parser(), signingTimeout)

suspend fun AppAPI.updateClient(grantID: String, spec: Local.GrantSpec): Local.UpdateClientResponse =
    call("UpdateClient", Local.UpdateClientRequest.newBuilder().setGrantId(grantID).setSpec(spec).build(), Local.UpdateClientResponse.parser(), signingTimeout)

suspend fun AppAPI.renameClient(grantID: String, label: String) {
    call("RenameClient", Local.RenameClientRequest.newBuilder().setGrantId(grantID).setLabel(label).build(), Local.RenameClientResponse.parser(), signingTimeout)
}

/** Turns MCP connections on or off (docs/connect-methods.md): signed with the root key. Off returns how many it ended. */
suspend fun AppAPI.setMCPAllowed(allowed: Boolean): Int =
    call("SetMCPAllowed", Local.SetMCPAllowedRequest.newBuilder().setAllowed(allowed).build(), Local.SetMCPAllowedResponse.parser(), signingTimeout).disconnected

suspend fun AppAPI.revokeClient(grantID: String): List<Local.MachineAck> =
    call("RevokeClient", Local.RevokeClientRequest.newBuilder().setGrantId(grantID).build(), Local.RevokeClientResponse.parser(), 60).acksList

/** An agent's doorbells (docs/agent-names.md §7); null where the relay keeps none. */
suspend fun AppAPI.listWakes(clientID: String): List<Local.Wake>? =
    try {
        call("ListWakes", Local.ListWakesRequest.newBuilder().setClientId(clientID).build(), Local.ListWakesResponse.parser()).wakesList
    } catch (e: APIError) {
        if (e.code == "unimplemented") null else throw e
    }

suspend fun AppAPI.setWake(clientID: String, name: String, url: String, authorization: String, keep: Boolean): Local.SetWakeResponse =
    call(
        "SetWake", Local.SetWakeRequest.newBuilder().setClientId(clientID).setName(name).setUrl(url).setAuthorization(authorization).setKeep(keep).build(),
        Local.SetWakeResponse.parser(), 30,
    )

suspend fun AppAPI.checkWake(clientID: String, name: String): Local.CheckWakeResponse =
    call("CheckWake", Local.CheckWakeRequest.newBuilder().setClientId(clientID).setName(name).build(), Local.CheckWakeResponse.parser(), 30)

suspend fun AppAPI.clearWake(clientID: String, name: String) {
    call("ClearWake", Local.ClearWakeRequest.newBuilder().setClientId(clientID).setName(name).build(), Local.ClearWakeResponse.parser())
}

suspend fun AppAPI.renameMachine(id: String, name: String) {
    call("RenameMachine", Local.RenameMachineRequest.newBuilder().setMachineId(id).setMachineName(name).build(), Local.RenameMachineResponse.parser(), signingTimeout)
}

suspend fun AppAPI.setPaused(id: String, paused: Boolean) {
    call("SetMachinePaused", Local.SetMachinePausedRequest.newBuilder().setMachineId(id).setPaused(paused).build(), Local.SetMachinePausedResponse.parser(), signingTimeout)
}

suspend fun AppAPI.updateMachine(id: String, whenIdle: Boolean) {
    call("UpdateMachine", Local.UpdateMachineRequest.newBuilder().setMachineId(id).setWhenIdle(whenIdle).build(), Local.UpdateMachineResponse.parser())
}

suspend fun AppAPI.setAgentDefaults(id: String, d: Identity.AgentDefaults) {
    call("SetAgentDefaults", Local.SetAgentDefaultsRequest.newBuilder().setMachineId(id).setDefaults(d).build(), Local.SetAgentDefaultsResponse.parser())
}

suspend fun AppAPI.setAgentEnabled(id: String, agent: String, enabled: Boolean) {
    call("SetAgentEnabled", Local.SetAgentEnabledRequest.newBuilder().setMachineId(id).setAgent(agent).setEnabled(enabled).build(), Local.SetAgentEnabledResponse.parser())
}

suspend fun AppAPI.setNetworkProxy(id: String, agent: String = "", config: Identity.NetworkProxyConfig) {
    call("SetNetworkProxy", Local.SetNetworkProxyRequest.newBuilder().setMachineId(id).setAgent(agent).setConfig(config).build(), Local.SetNetworkProxyResponse.parser())
}

suspend fun AppAPI.testNetworkProxy(id: String, agent: String = "", config: Identity.NetworkProxyConfig): Machine.TestNetworkProxyResponse =
    call("TestNetworkProxy", Local.TestNetworkProxyRequest.newBuilder().setMachineId(id).setAgent(agent).setConfig(config).build(), Machine.TestNetworkProxyResponse.parser(), 15)

/** eraseHer: Her's data there is erased first (docs/her-server.md §5.6). */
suspend fun AppAPI.removeMachine(id: String, eraseHer: Boolean) {
    call("RemoveMachine", Local.RemoveMachineRequest.newBuilder().setMachineId(id).setEraseHer(eraseHer).build(), Local.RemoveMachineResponse.parser(), signingTimeout)
}

suspend fun AppAPI.checkAgents() {
    call("CheckAgents", Local.CheckAgentsRequest.getDefaultInstance(), Local.CheckAgentsResponse.parser(), 30)
}

/** Check Again on a machine: it looks at its coding agents now. */
suspend fun AppAPI.checkAgents(machine: String, limits: Boolean = false, updates: Boolean = false) {
    call("CheckAgents", Local.CheckAgentsRequest.newBuilder().setMachineId(machine).setLimits(limits).setUpdates(updates).build(), Local.CheckAgentsResponse.parser(), 60)
}

/** The git repositories under a machine's home folder. */
/** A machine's Git repositories, newest first; only those in under when given (a project group's root folder). */
suspend fun AppAPI.repos(machine: String, under: String = ""): List<Machine.Repo> =
    call("ListMachineRepos", Local.ListMachineReposRequest.newBuilder().setMachineId(machine).setUnder(under).build(), Local.ListMachineReposResponse.parser(), 30).reposList

/** The folders in one of a machine's folders ("~/code", or a full path). */
suspend fun AppAPI.folders(machine: String, path: String, hidden: Boolean = false): Machine.ListFoldersResponse =
    call("ListMachineFolders", Local.ListMachineFoldersRequest.newBuilder().setMachineId(machine).setPath(path).setHidden(hidden).build(), Machine.ListFoldersResponse.parser(), 60)

/** A new empty folder on a machine; a git repository with one empty commit when gitInit. */
suspend fun AppAPI.createFolder(machine: String, parent: String, name: String, gitInit: Boolean) {
    call(
        "CreateMachineFolder", Local.CreateMachineFolderRequest.newBuilder().setMachineId(machine).setParent(parent).setName(name).setGitInit(gitInit).build(),
        Local.CreateMachineFolderResponse.parser(), signingTimeout,
    )
}

/** Test: one fixed turn of a coding agent on a machine. */
suspend fun AppAPI.testAgent(machine: String, agent: String): Machine.TestAgentResponse =
    call("TestMachineAgent", Local.TestMachineAgentRequest.newBuilder().setMachineId(machine).setAgent(agent).build(), Machine.TestAgentResponse.parser(), 120)

/** A machine's storage: its tasks' worktrees (docs/settings-environments.md §5.7); cached, the last scan. */
suspend fun AppAPI.workspaces(machine: String, cached: Boolean): Machine.ListWorkspacesResponse =
    call("ListWorkspaces", Local.ListWorkspacesRequest.newBuilder().setMachineId(machine).setCached(cached).build(), Machine.ListWorkspacesResponse.parser(), 120)

/**
 * Releases tasks' worktrees on a machine; each one kept says why. compactData also cleans its caches and logs; async
 * starts that as a cleanup the machine runs in the background, and cancel stops the one running.
 */
suspend fun AppAPI.releaseWorkspaces(
    machine: String,
    sessions: List<String>,
    force: Boolean = false,
    compactData: Boolean = false,
    async: Boolean = false,
    cancel: Boolean = false,
    allowUnverified: Boolean = false,
): Machine.ReleaseWorkspacesResponse =
    call(
        "ReleaseWorkspaces",
        Local.ReleaseWorkspacesRequest.newBuilder().setMachineId(machine).addAllSessionIds(sessions).setForce(force).setCompactData(compactData)
            .setAsync(async).setCancel(cancel).setAllowUnverified(allowUnverified).build(),
        Machine.ReleaseWorkspacesResponse.parser(), 120,
    )

suspend fun AppAPI.setWorkspacePolicy(machine: String, autoRelease: Boolean) {
    call("SetWorkspacePolicy", Local.SetWorkspacePolicyRequest.newBuilder().setMachineId(machine).setAutoRelease(autoRelease).build(), Local.SetWorkspacePolicyResponse.parser())
}

suspend fun AppAPI.setScreenPolicy(machine: String, enabled: Boolean) {
    call("SetScreenPolicy", Local.SetScreenPolicyRequest.newBuilder().setMachineId(machine).setEnabled(enabled).build(), Local.SetScreenPolicyResponse.parser())
}

suspend fun AppAPI.addProject(r: Local.AddProjectRequest) {
    call("AddProject", r, Local.AddProjectResponse.parser(), signingTimeout)
}

suspend fun AppAPI.removeProject(machine: String, project: String) {
    call("RemoveProject", Local.RemoveProjectRequest.newBuilder().setMachineId(machine).setProjectId(project).build(), Local.RemoveProjectResponse.parser(), signingTimeout)
}

/** Creates or changes a project group (docs/project-groups.md §4.1.3). */
suspend fun AppAPI.setProjectGroup(machine: String, group: Identity.SetProjectGroup) {
    call("SetProjectGroup", Local.SetProjectGroupRequest.newBuilder().setMachineId(machine).setGroup(group).build(), Local.SetProjectGroupResponse.parser(), signingTimeout)
}

/** eraseHer: Her's data on its own machine is erased first, with the same approval (docs/her-server.md §5.6). */
suspend fun AppAPI.removeDevice(keyID: String, eraseHer: Boolean = false) {
    call("RemoveDevice", Local.RemoveDeviceRequest.newBuilder().setKeyId(keyID).setEraseHer(eraseHer).build(), Local.RemoveDeviceResponse.parser(), signingTimeout)
}

suspend fun AppAPI.signOut() {
    call("SignOut", Local.SignOutRequest.getDefaultInstance(), Local.SignOutResponse.parser(), 30)
}

suspend fun AppAPI.signIn(r: Local.SignInRequest = Local.SignInRequest.getDefaultInstance()) {
    call("SignIn", r, Local.SignInResponse.parser(), 30)
}

suspend fun AppAPI.listProfiles(): List<Local.Profile> =
    call("ListProfiles", Local.ListProfilesRequest.getDefaultInstance(), Local.ListProfilesResponse.parser(), 15).profilesList

suspend fun AppAPI.switchProfile(id: String) {
    call("SwitchProfile", Local.SwitchProfileRequest.newBuilder().setId(id).build(), Local.SwitchProfileResponse.parser(), 15)
}

suspend fun AppAPI.addProfile(): String = call("AddProfile", Local.AddProfileRequest.getDefaultInstance(), Local.AddProfileResponse.parser(), 15).id

suspend fun AppAPI.leave(forceLocal: Boolean) {
    call("Leave", Local.LeaveRequest.newBuilder().setForceLocal(forceLocal).build(), Local.LeaveResponse.parser(), 30)
}

suspend fun AppAPI.eraseEverything(): String =
    call("EraseEverything", Local.EraseEverythingRequest.getDefaultInstance(), Local.EraseEverythingResponse.parser(), signingTimeout).eraseId

suspend fun AppAPI.eraseStatus(eraseID: String): Local.EraseStatusResponse =
    call("EraseStatus", Local.EraseStatusRequest.newBuilder().setEraseId(eraseID).build(), Local.EraseStatusResponse.parser(), 30)

suspend fun AppAPI.finishErase() {
    call("FinishErase", Local.FinishEraseRequest.getDefaultInstance(), Local.FinishEraseResponse.parser(), 90)
}

suspend fun AppAPI.setup(r: Local.SetupRequest): Local.SetupResponse = call("Setup", r, Local.SetupResponse.parser(), signingTimeout)

suspend fun AppAPI.requestJoin(r: Local.RequestJoinRequest): Local.RequestJoinResponse = call("RequestJoin", r, Local.RequestJoinResponse.parser(), signingTimeout)

suspend fun AppAPI.waitJoin(code: String): Local.WaitJoinResponse = call("WaitJoin", Local.WaitJoinRequest.newBuilder().setCode(code).build(), Local.WaitJoinResponse.parser(), 90)

suspend fun AppAPI.confirmJoin(code: String, accept: Boolean, match: String = "") {
    call("ConfirmJoin", Local.ConfirmJoinRequest.newBuilder().setCode(code).setAccept(accept).setMatchCode(match).build(), Local.ConfirmJoinResponse.parser(), 60)
}
