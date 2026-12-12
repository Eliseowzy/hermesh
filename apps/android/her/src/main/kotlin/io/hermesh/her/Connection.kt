package io.hermesh.her

import hermesh.her.v1.Her
import hermesh.local.v1.Local
import io.hermesh.kit.Strings
import kotlinx.coroutines.flow.Flow
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.first
import kotlinx.coroutines.flow.flow
import kotlinx.coroutines.flow.update

// her's connections as hermeshd forwards them (proto/hermesh/her/v1/her.proto, docs/her-server.md §6): a connection is
// a stream (HerOpen) that opens it, says its id with what each setup request returned, then carries her's
// notifications; each request is a call of its own on that connection (HerCall), answered once. As her-client's
// openCallTransport does, a call waits for the connection's id, and `initialize` is answered here: hermeshd
// initialized the connection itself and does not pass her's answer on.

/** The text of the HermeshHer bundle, as Swift's `String(localized:bundle: .module)` there. */
@Suppress("ktlint:standard:function-naming", "FunctionNaming") // as iOS names it
internal fun L(key: String, vararg args: Any?): String = Strings.get(key, args, Strings.HER)

/** The part of LocalService a connection uses: the app's core, or a test's. */
interface HerLocal {
    fun herOpen(req: Local.HerOpenRequest): Flow<Her.OpenEvent>
    suspend fun herCall(req: Local.HerCallRequest): Her.CallResponse
}

/** A JSON-RPC error of her's, with the kind every her error carries. */
class HerRPCError(val code: Int, message: String, val data: JSON = JSON.Null) : Exception() {
    val kind: String = data["kind"].string ?: "internal_error"

    // her answers a method it doesn't have only when it is older than this app (docs/version-skew.md §6.3).
    override val message: String = if (kind == "method_not_found") needsUpdateText else message

    /** her on that machine is older than this app and lacks what was asked. */
    val needsUpdate: Boolean get() = kind == "method_not_found"

    override fun equals(other: Any?) = other is HerRPCError && code == other.code && message == other.message && kind == other.kind && data == other.data
    override fun hashCode() = listOf(code, message, kind, data).hashCode()
    override fun toString() = "HerRPCError($code, $kind: $message)"

    companion object {
        /** What a her older than this app says, for what it doesn't have. */
        val needsUpdateText: String
            get() = L("Hermesh on that computer is older and doesn’t have this yet. Update Hermesh there, then try again.")

        /** The connection ended before the answer came. */
        val disconnected: HerRPCError get() = HerRPCError(-32099, "disconnected from her", JSON.obj("kind" to "disconnected"))
    }
}

/** What a connection's stream carries: its opening, with what each setup request returned, then her's notifications. */
sealed class HerConnectionEvent {
    /** Each setup request's answer: its result, or her's error (a HerRPCError). */
    data class Opened(val responses: List<Result<JSON>>) : HerConnectionEvent()
    data class Notification(val method: String, val params: JSON) : HerConnectionEvent()
}

/**
 * One connection to her on a machine. Open it once, then call on it while its stream lasts; a new connection is
 * opened for a stream that ended, and what the old one opened is asked for again.
 */
class HerConnection(private val local: HerLocal, private val machineID: String) {
    private sealed class State {
        data object Opening : State()
        data class Open(val id: String) : State()
        data object Ended : State()
    }

    private val state = MutableStateFlow<State>(State.Opening)

    /**
     * Opens the connection, sending `setup` on it first: the flow ends when the connection does, and ending the
     * collection of the flow (cancelling it) ends the connection.
     */
    fun open(setup: List<Pair<String, JSON>>): Flow<HerConnectionEvent> = flow {
        val req = Local.HerOpenRequest.newBuilder().setMachineId(machineID).setOpen(
            Her.OpenRequest.newBuilder().addAllSetup(
                setup.map { (method, params) -> Her.Request.newBuilder().setMethod(method).setParams(com.google.protobuf.ByteString.copyFrom(params.data())).build() },
            ),
        ).build()
        try {
            local.herOpen(req).collect { e ->
                when (e.kindCase) {
                    Her.OpenEvent.KindCase.OPENED -> {
                        emit(HerConnectionEvent.Opened(e.opened.responsesList.map(::result)))
                        opened(e.opened.connectionId)
                    }
                    Her.OpenEvent.KindCase.NOTIFICATION ->
                        emit(HerConnectionEvent.Notification(e.notification.method, JSON.parseOrNull(e.notification.params.toByteArray()) ?: JSON.Null))
                    else -> {}
                }
            }
        } finally {
            state.value = State.Ended
        }
    }

    /**
     * her's answer to a request on this connection, or her's error thrown. A call made before the connection opened
     * waits for it; once it ended, calls fail as disconnected.
     */
    suspend fun call(method: String, params: JSON = JSON.obj()): JSON {
        if (method == "initialize") return initialized
        val id = connectionID() ?: throw HerRPCError.disconnected
        val req = Local.HerCallRequest.newBuilder().setMachineId(machineID).setCall(
            Her.CallRequest.newBuilder().setConnectionId(id).setRequest(request(method, params)),
        ).build()
        return result(local.herCall(req).response).getOrThrow()
    }

    /** Whether the connection has ended. */
    val isEnded: Boolean get() = state.value == State.Ended

    /** The connection's id while it is open: a message can be delivered on it (HerSend's connection_id). */
    val connectionID: String? get() = (state.value as? State.Open)?.id

    private suspend fun connectionID(): String? = when (val s = state.first { it != State.Opening }) {
        is State.Open -> s.id
        else -> null
    }

    private fun opened(connectionID: String) {
        state.update { if (it == State.Ended) it else State.Open(connectionID) }
    }

    companion object {
        /** her's answer to a request on a connection of its own (a sign-in's, which outlives the page's). */
        suspend fun call(local: HerLocal, machineID: String, method: String, params: JSON = JSON.obj()): JSON {
            val req = Local.HerCallRequest.newBuilder().setMachineId(machineID).setCall(Her.CallRequest.newBuilder().setRequest(request(method, params))).build()
            return result(local.herCall(req).response).getOrThrow()
        }

        private fun request(method: String, params: JSON) =
            Her.Request.newBuilder().setMethod(method).setParams(com.google.protobuf.ByteString.copyFrom(params.data())).build()

        /** A request's answer as her gave it: its result, or her's error. */
        internal fun result(r: Her.Response): Result<JSON> {
            if (r.hasError()) {
                return Result.failure(HerRPCError(r.error.code, r.error.message, JSON.parseOrNull(r.error.data.toByteArray()) ?: JSON.Null))
            }
            return Result.success(if (r.result.isEmpty) JSON.obj() else JSON.parseOrNull(r.result.toByteArray()) ?: JSON.obj())
        }

        /** What `initialize` answers: her's own (her-server's native.rs), as her-client has it. */
        val initialized: JSON = JSON.obj(
            "protocol_version" to 2,
            "server_info" to JSON.obj("name" to "her"),
            "capabilities" to JSON.obj(
                "bots" to true, "routines" to true, "auth" to true, "model_connections" to true, "input_queue" to true, "session_metadata" to true,
            ),
        )
    }
}
