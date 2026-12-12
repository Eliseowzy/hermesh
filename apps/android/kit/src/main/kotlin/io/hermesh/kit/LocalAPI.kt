package io.hermesh.kit

import com.google.protobuf.MessageLite
import com.google.protobuf.Parser
import hermesh.local.v1.Local
import hermesh.session.v1.SessionOuterClass
import kotlinx.coroutines.CoroutineDispatcher
import kotlinx.coroutines.asCoroutineDispatcher
import kotlinx.coroutines.channels.Channel
import kotlinx.coroutines.channels.awaitClose
import kotlinx.coroutines.channels.trySendBlocking
import kotlinx.coroutines.flow.Flow
import kotlinx.coroutines.flow.callbackFlow
import kotlinx.coroutines.flow.channelFlow
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext
import java.util.concurrent.Executors
import java.util.concurrent.atomic.AtomicInteger

/** An error the core returned (a Connect protocol error code). */
class APIError(val code: String, override val message: String) : Exception(message.ifEmpty { code }) {
    companion object {
        /** The text for something a machine's Hermesh doesn't have yet: its version is older than this app's. */
        val needsUpdateText: String
            get() = kitL("Hermesh on that computer is older and doesn’t have this yet. Update Hermesh there, then try again.")

        /** An error as the core sent it: `unimplemented` only ever means a machine older than this app. */
        fun received(code: String, message: String) = APIError(code, if (code == "unimplemented") needsUpdateText else message)
    }
}

/** The core in this process, called with binary protobuf (the JNI bridge in the app implements it). */
interface LocalFFITransport {
    fun unary(method: String, request: ByteArray, timeoutSeconds: Int): ByteArray
    /** A stream's id, or 0 or less when the core isn't running. */
    fun openStream(method: String, request: ByteArray): Long
    /** The next frame, or null at the end of the stream; throws APIError. Blocks. */
    fun nextFrame(streamId: Long): ByteArray?
    fun closeStream(streamId: Long)
}

/**
 * The client for LocalService and SessionService of the core running in this app. Unary calls give up after 10 s
 * without an answer, unless given a longer timeout.
 *
 * Blocking calls run on threads of their own (an unbounded pool), never on a bounded dispatcher: a stream stays open
 * as long as a page shows, and a call may wait for the user to authenticate; on a bounded pool those would starve the
 * work they wait for.
 */
class LocalAPI(private val ffi: LocalFFITransport, val screenSocket: String = "", val token: String = "") {
    private val service = "hermesh.local.v1.LocalService"
    private val sessionService = "hermesh.session.v1.SessionService"

    suspend fun <Res> call(method: String, req: MessageLite, parser: Parser<Res>, timeout: Int = 10): Res {
        val body = req.toByteArray()
        val data = withContext(blocking) { ffi.unary(method, body, timeout) }
        return parser.parseFrom(data)
    }

    suspend fun <Res> callSession(method: String, req: MessageLite, parser: Parser<Res>, timeout: Int = 15): Res =
        call("/$sessionService/$method", req, parser, timeout)

    /** A server stream: closing the flow (its collector cancelled) closes the stream in the core. */
    fun <Res> stream(method: String, req: MessageLite, parser: Parser<Res>): Flow<Res> = callbackFlow {
        val state = StreamState()
        val reader = Thread({
            try {
                val sid = ffi.openStream(method, req.toByteArray())
                if (sid <= 0) throw APIError("unavailable", "Hermesh core is not running")
                if (!state.attach(sid)) {
                    ffi.closeStream(sid)
                    close()
                    return@Thread
                }
                try {
                    while (true) {
                        val frame = ffi.nextFrame(sid) ?: break
                        trySendBlocking(parser.parseFrom(frame))
                    }
                } finally {
                    if (state.markClosed()) ffi.closeStream(sid)
                }
                close()
            } catch (e: Throwable) {
                close(e)
            }
        }, "hermesh-stream")
        reader.isDaemon = true
        reader.start()
        awaitClose { state.cancel()?.let { ffi.closeStream(it) } }
    }

    fun <Res> streamSession(method: String, req: MessageLite, parser: Parser<Res>): Flow<Res> = stream("/$sessionService/$method", req, parser)

    /**
     * SubscribeSession, in batches: each batch is every event that arrived before the collector got to it, so a burst
     * costs one update of the page, not one per event.
     */
    fun subscribeSessionBatched(sessionId: String, machineId: String = "", afterSeq: Long = 0): Flow<List<SessionOuterClass.SessionEvent>> = channelFlow {
        val events = Channel<SessionOuterClass.SessionEvent>(Channel.UNLIMITED)
        val req = SessionOuterClass.SubscribeSessionRequest.newBuilder().setMachineId(machineId).setSessionId(sessionId).setAfterSeq(afterSeq).build()
        val job = launch(blocking) {
            try {
                streamSession("SubscribeSession", req, SessionOuterClass.SessionEvent.parser()).collect { events.send(it) }
                events.close()
            } catch (e: Throwable) {
                events.close(e)
            }
        }
        try {
            for (first in events) {
                val batch = mutableListOf(first)
                while (true) batch += events.tryReceive().getOrNull() ?: break
                send(batch)
            }
        } finally {
            job.cancel()
        }
    }

    // SessionService

    suspend fun listProviders(machineId: String, projectId: String = "", refresh: Boolean = false) =
        callSession("ListProviders", SessionOuterClass.ListProvidersRequest.newBuilder().setMachineId(machineId).setProjectId(projectId).setRefresh(refresh).build(),
            SessionOuterClass.ListProvidersResponse.parser())

    suspend fun startSession(req: SessionOuterClass.StartSessionRequest) = callSession("StartSession", req, SessionOuterClass.StartSessionResponse.parser(), 30)

    suspend fun listSessions(req: SessionOuterClass.ListSessionsRequest = SessionOuterClass.ListSessionsRequest.getDefaultInstance()) =
        callSession("ListSessions", req, SessionOuterClass.ListSessionsResponse.parser())

    suspend fun getSession(sessionId: String, machineId: String = "", cachedOnly: Boolean = false, compact: Boolean = false, itemLimit: Int = 0, beforeItemSeq: Long = 0) =
        callSession("GetSession", SessionOuterClass.GetSessionRequest.newBuilder().setMachineId(machineId).setSessionId(sessionId).setCachedOnly(cachedOnly)
            .setCompact(compact).setItemLimit(itemLimit).setBeforeItemSeq(beforeItemSeq).build(), SessionOuterClass.GetSessionResponse.parser())

    fun watchSessions(machineId: String = "", includeArchived: Boolean = false) =
        streamSession("WatchSessions", SessionOuterClass.WatchSessionsRequest.newBuilder().setMachineId(machineId).setIncludeArchived(includeArchived).build(),
            SessionOuterClass.WatchSessionsResponse.parser())

    fun subscribeSession(sessionId: String, machineId: String = "", afterSeq: Long = 0) =
        streamSession("SubscribeSession", SessionOuterClass.SubscribeSessionRequest.newBuilder().setMachineId(machineId).setSessionId(sessionId).setAfterSeq(afterSeq).build(),
            SessionOuterClass.SessionEvent.parser())

    fun runCommand(sessionId: String, command: String, machineId: String = "") =
        streamSession("RunCommand", SessionOuterClass.RunCommandRequest.newBuilder().setMachineId(machineId).setSessionId(sessionId).setCommand(command).build(),
            SessionOuterClass.RunCommandEvent.parser())

    suspend fun dispatchMessage(req: SessionOuterClass.DispatchMessageRequest) = callSession("DispatchMessage", req, SessionOuterClass.DispatchMessageResponse.parser(), 20)

    /** A file for a session's message, kept by the core until the message goes (and sent on to its machine then). */
    suspend fun uploadBlob(machineId: String = "", name: String, mimeType: String, data: ByteArray) =
        callSession("UploadBlob", SessionOuterClass.UploadBlobRequest.newBuilder().setMachineId(machineId).setName(name).setMimeType(mimeType)
            .setData(com.google.protobuf.ByteString.copyFrom(data)).build(), SessionOuterClass.UploadBlobResponse.parser(), 60)

    suspend fun interruptSession(sessionId: String, runId: String = "", force: Boolean = false) =
        callSession("InterruptSession", SessionOuterClass.InterruptSessionRequest.newBuilder().setSessionId(sessionId).setRunId(runId).setForce(force).build(),
            SessionOuterClass.InterruptSessionResponse.parser())

    suspend fun stopBackgroundTask(sessionId: String, taskId: String = "", machineId: String = "") =
        callSession("StopBackgroundTask", SessionOuterClass.StopBackgroundTaskRequest.newBuilder().setMachineId(machineId).setSessionId(sessionId).setTaskId(taskId).build(),
            SessionOuterClass.StopBackgroundTaskResponse.parser())

    suspend fun manageQueue(req: SessionOuterClass.ManageQueueRequest) = callSession("ManageQueue", req, SessionOuterClass.ManageQueueResponse.parser())

    suspend fun updateSession(req: SessionOuterClass.UpdateSessionRequest) = callSession("UpdateSession", req, SessionOuterClass.UpdateSessionResponse.parser())

    suspend fun deleteSession(sessionId: String, machineId: String = "") =
        callSession("DeleteSession", SessionOuterClass.DeleteSessionRequest.newBuilder().setMachineId(machineId).setSessionId(sessionId).build(),
            SessionOuterClass.DeleteSessionResponse.parser(), 60)

    suspend fun respondRuntimeRequest(req: SessionOuterClass.RespondRuntimeRequestRequest) =
        callSession("RespondRuntimeRequest", req, SessionOuterClass.RespondRuntimeRequestResponse.parser())

    suspend fun listCheckpoints(sessionId: String) =
        callSession("ListCheckpoints", SessionOuterClass.ListCheckpointsRequest.newBuilder().setSessionId(sessionId).build(), SessionOuterClass.ListCheckpointsResponse.parser())

    suspend fun rollbackCheckpoint(req: SessionOuterClass.RollbackCheckpointRequest) =
        callSession("RollbackCheckpoint", req, SessionOuterClass.RollbackCheckpointResponse.parser())

    suspend fun rollbackCheckpoint(sessionId: String, checkpointId: String, restoreFiles: Boolean) =
        rollbackCheckpoint(SessionOuterClass.RollbackCheckpointRequest.newBuilder().setSessionId(sessionId).setCheckpointId(checkpointId).setRestoreFiles(restoreFiles).build())

    suspend fun forkSession(req: SessionOuterClass.ForkSessionRequest) = callSession("ForkSession", req, SessionOuterClass.ForkSessionResponse.parser())

    suspend fun getSessionDiff(sessionId: String, checkpointId: String = "", machineId: String = "", statOnly: Boolean = false) =
        callSession("GetDiff", SessionOuterClass.GetDiffRequest.newBuilder().setMachineId(machineId).setSessionId(sessionId).setCheckpointId(checkpointId).setStatOnly(statOnly).build(),
            SessionOuterClass.GetDiffResponse.parser())

    fun migrateSession(req: Local.MigrateSessionRequest) = stream("MigrateSession", req, Local.MigrateSessionProgress.parser())

    suspend fun cancelSessionMigration(migrationId: String) =
        call("CancelSessionMigration", Local.CancelSessionMigrationRequest.newBuilder().setMigrationId(migrationId).build(), Local.CancelSessionMigrationResponse.parser(), 20)

    suspend fun abortSessionMigration(sessionId: String, migrationId: String = "") =
        callSession("AbortSessionMigration", SessionOuterClass.AbortSessionMigrationRequest.newBuilder().setSessionId(sessionId).setMigrationId(migrationId).build(),
            SessionOuterClass.AbortSessionMigrationResponse.parser(), 20)

    suspend fun syncMigrationIgnoredFiles(req: SessionOuterClass.SyncMigrationIgnoredFilesRequest) =
        callSession("SyncMigrationIgnoredFiles", req, SessionOuterClass.SyncMigrationIgnoredFilesResponse.parser(), 30)

    companion object {
        private val threads = AtomicInteger()

        /** Threads for blocking calls: as many as there are calls waiting. */
        val blocking: CoroutineDispatcher = Executors.newCachedThreadPool { r ->
            Thread(r, "hermesh-call-${threads.incrementAndGet()}").apply { isDaemon = true }
        }.asCoroutineDispatcher()

        /**
         * A request to a port on this device's loopback, without a token: the Her console's sign-in routes, which wait
         * a while before they answer. Cancelling the coroutine ends it.
         */
        suspend fun loopback(port: Int, method: String, path: String, body: ByteArray = ByteArray(0), contentType: String = "application/json",
            headers: Map<String, String> = emptyMap(), timeout: Int = 40): LoopbackHTTP.Response =
            LoopbackHTTP.exchange(port, "", method, path, body, contentType, headers, timeout)
    }
}

/** A stream's id once open, and whether it was closed (by its reader or by the collector going away). */
private class StreamState {
    private var sid = 0L
    private var closed = false

    @Synchronized fun attach(id: Long): Boolean {
        if (closed) return false
        sid = id
        return true
    }

    @Synchronized fun cancel(): Long? {
        if (closed) return null
        closed = true
        return if (sid > 0) sid else null
    }

    @Synchronized fun markClosed(): Boolean {
        if (closed) return false
        closed = true
        return true
    }
}
