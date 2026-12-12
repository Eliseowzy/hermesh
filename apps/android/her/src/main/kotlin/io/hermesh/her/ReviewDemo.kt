package io.hermesh.her

import com.google.protobuf.ByteString
import hermesh.her.v1.Her
import hermesh.local.v1.Local
import kotlinx.coroutines.channels.ProducerScope
import kotlinx.coroutines.channels.awaitClose
import kotlinx.coroutines.flow.Flow
import kotlinx.coroutines.flow.callbackFlow
import java.util.UUID

/**
 * The public demo's Her. Only preset data and in-memory protocol events; no core, model, files or network. Its state
 * is guarded by its own lock (Swift keeps it on the main actor).
 */
class HerReviewDemo : HerLocal {
    enum class CodingState { RUNNING, DONE, FAILED, STOPPED }

    var codingState: CodingState? = null
        private set
    var codingChanged: (() -> Unit)? = null
    var session: HerSession
        private set
    private val initial: JSON = initialSnapshot()
    private val events = ArrayList<JSON>()
    private val streams = LinkedHashMap<String, ProducerScope<Her.OpenEvent>>()
    private val sent = HashSet<String>()
    private var pending: String? = null
    private var fails = false
    private var stopped = false
    private var round = 0
    private var codingCall = ""
    private var agentID = ""
    private var agentSeq = 0
    private val lock = Any()

    init {
        session = HerSession.snapshot(initial)!!
    }

    val keptBot: ByteArray get() = bot.data()
    val keptSnapshot: ByteArray get() = initial.data()

    override fun herOpen(req: Local.HerOpenRequest): Flow<Her.OpenEvent> = callbackFlow {
        val id = synchronized(lock) { open(req, this) }
        if (id == null) {
            close()
            return@callbackFlow
        }
        awaitClose { synchronized(lock) { streams.remove(id) } }
    }

    /** The stream's id once it is open; null when it ended at once. Throws her's error for a setup request it refuses. */
    private fun open(req: Local.HerOpenRequest, c: ProducerScope<Her.OpenEvent>): String? {
        if (stopped || req.machineId != "demo-mac") return null
        val id = UUID.randomUUID().toString().uppercase()
        val responses = req.open.setupList.map { r ->
            val value = request(r.method, JSON.parseOrNull(r.params.toByteArray()) ?: JSON.obj())
            Her.Response.newBuilder().setResult(ByteString.copyFrom(value.data())).build()
        }
        streams[id] = c
        c.trySend(Her.OpenEvent.newBuilder().setOpened(Her.Opened.newBuilder().setConnectionId(id).addAllResponses(responses)).build())
        if (req.open.setupList.any { it.method == "bots/open" }) for (event in events) c.trySend(notification(event))
        return id
    }

    override suspend fun herCall(req: Local.HerCallRequest): Her.CallResponse = synchronized(lock) {
        if (stopped || req.machineId != "demo-mac" || !(req.call.connectionId.isEmpty() || streams.containsKey(req.call.connectionId))) {
            throw HerRPCError.disconnected
        }
        val result = request(req.call.request.method, JSON.parseOrNull(req.call.request.params.toByteArray()) ?: JSON.obj())
        Her.CallResponse.newBuilder().setResponse(Her.Response.newBuilder().setResult(ByteString.copyFrom(result.data()))).build()
    }

    private fun request(method: String, r: JSON): JSON = when (method) {
        "bots/subscribe" -> JSON.obj("bots" to listOf(bot))
        "models/list" -> JSON.obj(
            "models" to listOf(JSON.obj("id" to "demo/sample", "name" to "Sample model (simulated)", "provider" to "demo", "available" to true, "shown" to true)),
            "providers" to emptyList<JSON>(),
        )
        "bots/open" -> JSON.obj("session_id" to "her-review", "snapshot" to initial)
        "bots/read", "deliveries/seen" -> JSON.obj()
        "session/op" -> {
            val op = r["op"]
            when (op["type"].string) {
                "prompt" -> send((op["input"].array ?: emptyList()).mapNotNull { it["text"].string }.joinToString("\n"), UUID.randomUUID().toString().uppercase())
                "approval" -> {
                    val pending = pending
                    if (pending == null || op["call_id"].string != pending) throw unavailable
                    val decision = op["decision"]["type"].string ?: "deny"
                    if (decision !in setOf("approve", "deny", "abort")) throw unavailable
                    this.pending = null
                    emit(JSON.obj("type" to "approval_resolved", "call_id" to pending, "decision" to JSON.obj("type" to decision)))
                    if (decision == "approve") begin() else {
                        result(pending, "call_tool", error = true)
                        say(L("Permission denied. No sample task was started. You can try again; nothing was changed on a computer."))
                        end()
                    }
                }
                "interrupt" -> interrupt()
                "agent_interrupt" -> {
                    if (op["agent"].string != agentID || codingState != CodingState.RUNNING) throw unavailable
                    interrupt()
                }
                else -> throw unavailable
            }
            JSON.obj()
        }
        else -> throw unavailable
    }

    private val unavailable: HerRPCError
        get() = HerRPCError(-32000, L("This demo uses sample tasks only. No real model, account, file or service is connected."), JSON.obj("kind" to "demo_only"))

    fun send(text: String, id: String): Unit = synchronized(lock) {
        if (stopped) throw HerRPCError.disconnected
        if (id in sent) return
        val userMessage = JSON.obj(
            "type" to "message_completed", "message_id" to id,
            "message" to JSON.obj("role" to "user", "ts" to now, "content" to listOf(JSON.obj("type" to "text", "text" to text))),
        )
        if (text == showResult) {
            if (codingState != CodingState.RUNNING || session.live == null) throw unavailable
            sent += id
            emit(userMessage)
            complete()
            return
        }
        if (session.live != null) throw unavailable
        sent += id
        round += 1
        fails = text == failure
        codingCall = "coding-$round"
        agentID = "reviewer-$round"
        agentSeq = 0
        emit(userMessage)
        emit(JSON.obj("type" to "task_started", "task_id" to "task-$round"))
        val args = JSON.obj(
            "name" to sessionStart,
            "arguments" to JSON.obj("machine" to "demo-linux", "project" to "hello-world", "agent" to "codex", "prompt" to "Update the sample welcome page", "title" to "Her sample task"),
        )
        assistant(codingCall, "call_tool", args)
        emit(JSON.obj("type" to "tool_started", "call_id" to codingCall, "name" to "call_tool", "category" to "execute", "title" to "Start a sample coding task"))
        pending = codingCall
        emit(
            JSON.obj(
                "type" to "approval_requested", "call_id" to codingCall, "name" to "call_tool", "args" to args,
                "summary" to L("Start a sample coding task?\nCodex · Linux Studio · hello-world\nSimulated only; no computer or agent will be contacted."),
            ),
        )
    }

    private fun begin() {
        emit(JSON.obj("type" to "tool_running", "call_id" to codingCall))
        result(codingCall, "call_tool", JSON.obj("session" to JSON.obj("session_id" to codingID, "title" to "Her sample task", "agent" to "codex", "machine" to "Linux Studio")))
        assistant("spawn-$round", "spawn_agent", JSON.obj("name" to "reviewer", "description" to "Check sample change", "task" to "Inspect the sample diff and test results."))
        result("spawn-$round", "spawn_agent", JSON.obj("agent_id" to agentID, "name" to "reviewer"))
        emit(JSON.obj("type" to "agent_started", "agent_id" to agentID, "call_id" to "spawn-$round", "name" to "reviewer", "description" to "Check sample change"))
        agent(JSON.obj("type" to "task_started", "task_id" to "check"))
        agent(
            JSON.obj(
                "type" to "message_completed", "message_id" to "check-input",
                "message" to JSON.obj("role" to "user", "ts" to now, "content" to listOf(JSON.obj("type" to "text", "text" to "Inspect the sample diff and test results."))),
            ),
        )
        agent(
            JSON.obj(
                "type" to "message_completed", "message_id" to "check-step",
                "message" to JSON.obj("role" to "assistant", "ts" to now, "content" to listOf(JSON.obj("type" to "text", "text" to "Checking the preset sample change. No tools are running."))),
            ),
        )
        say(L("The sample coding task is in progress. Inspect its card or Progress, stop it, or choose Show sample result to finish the simulation when you are ready."), listOf(showResult))
        codingState = CodingState.RUNNING
        codingChanged?.invoke()
    }

    /** Only the explicit sample-result action finishes work; reviewers can inspect or stop it at their own pace. */
    internal fun complete(): Unit = synchronized(lock) {
        if (stopped || codingState != CodingState.RUNNING || session.live == null) return
        val summary = if (fails) L("The sample check failed. This is an intentional simulated error; no live task ran.")
        else L("Sample task complete. The preset change and two simulated tests passed. No code ran, no PR was created and nothing was pushed or merged.")
        val error = if (fails) JSON.obj("message" to summary) else JSON.Null
        agent(
            JSON.obj(
                "type" to "message_completed", "message_id" to "check-result",
                "message" to JSON.obj("role" to "assistant", "ts" to now, "content" to listOf(JSON.obj("type" to "text", "text" to summary))),
            ),
        )
        agent(JSON.obj("type" to if (fails) "task_failed" else "task_completed", "error" to error))
        emit(JSON.obj("type" to "agent_status", "agent_id" to agentID, "status" to if (fails) "failed" else "completed", "summary" to summary, "error" to error))
        codingState = if (fails) CodingState.FAILED else CodingState.DONE
        codingChanged?.invoke()
        say(summary, listOf(retry))
        emit(JSON.obj("type" to if (fails) "task_failed" else "task_completed", "error" to error))
    }

    fun interrupt(): Unit = synchronized(lock) {
        if (session.live == null) return
        pending = null
        if (codingState == CodingState.RUNNING) {
            codingState = CodingState.STOPPED
            agent(JSON.obj("type" to "task_interrupted"))
            emit(JSON.obj("type" to "agent_status", "agent_id" to agentID, "status" to "interrupted"))
            codingChanged?.invoke()
        }
        say(L("The simulated task was stopped. Try again when you are ready."), listOf(retry))
        emit(JSON.obj("type" to "task_interrupted"))
    }

    fun stop() {
        val closing = synchronized(lock) {
            stopped = true
            codingChanged = null
            streams.values.toList().also { streams.clear() }
        }
        for (c in closing) c.channel.close()
    }

    private val now: JSON get() = JSON.Num(System.currentTimeMillis().toDouble())

    private fun end() = emit(JSON.obj("type" to "task_completed"))

    private fun say(text: String, choices: List<String> = emptyList()) {
        val args = if (choices.isEmpty()) JSON.obj("text" to text)
        else JSON.obj("type" to "question", "text" to text, "options" to choices.map { JSON.obj("label" to it) })
        val id = "reply-${events.size}"
        assistant(id, sendToUser, args)
        result(id, sendToUser)
    }

    private fun assistant(id: String, name: String, args: JSON) {
        emit(
            JSON.obj(
                "type" to "message_completed", "message_id" to "message-$id",
                "message" to JSON.obj("role" to "assistant", "ts" to now, "content" to listOf(JSON.obj("type" to "tool_call", "id" to id, "name" to name, "arguments" to args))),
            ),
        )
    }

    private fun result(id: String, name: String, details: JSON = JSON.obj(), error: Boolean = false) {
        emit(JSON.obj("type" to "tool_completed", "call_id" to id, "result" to JSON.obj("tool_name" to name, "is_error" to error, "details" to details)))
    }

    private fun agent(event: JSON) {
        agentSeq += 1
        val e = (event.obj ?: emptyMap()) + mapOf("seq" to JSON.Num(agentSeq.toDouble()), "ts" to now)
        emit(JSON.obj("type" to "agent_event", "agent_id" to agentID, "event" to JSON.Obj(e)))
    }

    private fun emit(event: JSON) {
        val value = JSON.Obj((event.obj ?: emptyMap()) + mapOf("seq" to JSON.Num((events.size + 1).toDouble()), "ts" to now))
        events += value
        session = session.applied(value)
        for (c in streams.values) c.trySend(notification(value))
    }

    private fun notification(event: JSON): Her.OpenEvent = Her.OpenEvent.newBuilder().setNotification(
        Her.Notification.newBuilder().setMethod("session/event")
            .setParams(ByteString.copyFrom(JSON.obj("session_id" to "her-review", "event" to event).data())),
    ).build()

    companion object {
        val delegate: String get() = L("Delegate a sample task")
        val failure: String get() = L("Simulate a failure")
        val retry: String get() = L("Retry sample task")
        val showResult: String get() = L("Show sample result")
        const val codingID = "demo-her-coding"

        private val bot: JSON get() = JSON.obj("id" to "her", "name" to "Her", "default" to true, "session_id" to "her-review")

        private fun initialSnapshot(): JSON {
            val welcome = L(
                "Explore Her with sample data. I can delegate a coding task, follow its checks and report back. Nothing is sent to a model or computer. Choose a sample below, or type a message to start the same simulated task.",
            )
            return JSON.obj(
                "session" to JSON.obj("session_id" to "her-review", "model" to "demo/sample", "permission_mode" to "manual"),
                "last_seq" to 0,
                "transcript" to JSON.obj(
                    "items" to listOf(
                        JSON.obj(
                            "type" to "message", "message_id" to "welcome",
                            "message" to JSON.obj(
                                "role" to "assistant", "ts" to System.currentTimeMillis().toDouble(),
                                "content" to listOf(
                                    JSON.obj(
                                        "type" to "tool_call", "id" to "welcome-call", "name" to sendToUser,
                                        "arguments" to JSON.obj("type" to "question", "text" to welcome, "options" to listOf(JSON.obj("label" to delegate), JSON.obj("label" to failure))),
                                    ),
                                ),
                            ),
                        ),
                        JSON.obj("type" to "tool_result", "call_id" to "welcome-call", "result" to JSON.obj()),
                    ),
                ),
            )
        }
    }
}
