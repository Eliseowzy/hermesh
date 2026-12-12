package io.hermesh.her

// Her's conversation as the phone follows it (packages/her-client's session.ts, cut to what the Her entry shows): the
// snapshot bots/open returned, then each session/event after it. What it keeps is what the conversation draws (the
// owner's messages, what Her sent with send_to_user and how each call went), the task under way with its approvals,
// the sub-agents with their own conversations whole (what each thought, said and called: the Progress page's record,
// docs/her-team.md §15), and how secure cards stand. Words being written are never asked for.
//
// A value, as the Swift struct is: its fields are read-only collections, and apply/prepend change only this copy
// (use applied/withHistory for a new one).

/** A conversation: its snapshot, with every event after it applied. */
data class HerSession(
    var sessionID: String,
    /** Optional server resume_epoch persisted across restarts for incremental bots/open. */
    var resumeEpoch: String? = null,
    /** The model it answers with ("provider/model"). */
    var model: String = "",
    /** How hard it thinks: "default" (the provider decides), "off", "low"… (her's ThinkingLevel). */
    var thinking: String = "default",
    /** "manual", "accept-edits" or "bypass-permissions". */
    var permissionMode: String = "",
    var lastSeq: Int = 0,
    var entries: List<HerEntry> = emptyList(),
    /** Where earlier history begins (session/history's cursor), while there is more than the snapshot's last items. */
    var before: String? = null,
    /** The task under way. */
    var live: HerLive? = null,
    /** The last task failed, and none ran since. */
    var failure: HerFailure? = null,
    /** Messages sent while a task runs, waiting for it. */
    var queued: List<HerQueued> = emptyList(),
    var agents: List<HerAgent> = emptyList(),
    /** Secure cards whose state changed since the snapshot, by card id. */
    var cards: Map<String, HerCardStatus> = emptyMap(),
    /** Tool calls as tool_started described them, by call id. */
    var descriptions: Map<String, HerToolDescription> = emptyMap(),
    /** Tokens of the running task's finished turns. */
    var liveTokens: Int = 0,
) {
    /** The conversation after an event, as a new value. */
    fun applied(e: JSON): HerSession = copy().also { it.apply(e) }

    /** Earlier history of a sub-agent's own conversation (session/history with its cursor) put before what it has. */
    fun prepend(history: JSON, agent: String) {
        agents = agents.map { if (it.id == agent) it.copy(view = it.view.copy().also { v -> v.prepend(history) }) else it }
    }

    /**
     * Earlier history (session/history's TranscriptPage) put before what it has, with the cursor to what came before
     * that page (packages/her-client's withHistory).
     */
    fun prepend(history: JSON) {
        entries = (history["items"].array ?: emptyList()).map(HerEntry::of) + entries
        before = history["before"].string
    }

    /** The conversation after an event (her's Event); one it has already (its seq at or below what it holds) changes nothing. */
    fun apply(e: JSON) {
        val seq = e["seq"].int ?: return
        if (seq <= lastSeq) return
        step(e)
        lastSeq = seq
    }

    private fun updateLive(f: (HerLive) -> HerLive) {
        live = live?.let(f)
    }

    private fun step(e: JSON) {
        val callID = e["call_id"].string ?: ""
        val ts = e["ts"].number ?: 0.0
        when (e["type"].string) {
            "card_changed" -> {
                val id = e["card_id"].string
                val state = e["state"].string
                if (id != null && state != null) cards = cards + (id to HerCardStatus(state, e["note"].string))
            }
            "session_started", "settings_changed" -> {
                model = e["model"].string ?: model
                thinking = e["thinking"].string ?: thinking
                permissionMode = e["permission_mode"].string ?: permissionMode
            }
            "task_started" -> {
                failure = null
                liveTokens = 0
                live = HerLive(e["task_id"].string ?: "", emptyList(), emptyList())
            }
            "turn_started", "message_started" -> updateLive { it.copy(retryAt = null) }
            "stream_retry" -> updateLive { it.copy(retryAt = ts) }
            "compaction_started" -> updateLive { it.copy(compacting = e["reason"].string ?: "auto") }
            "compaction_completed" -> updateLive { it.copy(compacting = null) }
            "turn_completed" -> liveTokens += herUsageTokens(e["usage"])
            "message_completed" -> {
                updateLive { it.copy(retryAt = null) }
                entries = entries + HerEntry.of(JSON.obj("type" to "message", "message_id" to e["message_id"], "message" to e["message"], "mail" to e["mail"]))
            }
            "queue_changed" -> queued = (e["queued"].array ?: emptyList()).mapNotNull(HerQueued::of)
            "session_rewound" -> {
                val at = entries.indexOfFirst { it is HerEntry.User && it.id == e["message_id"].string }
                entries = if (at >= 0) entries.subList(0, at).toList() else emptyList()
                failure = null
                val removed = (e["removed_agents"].array ?: emptyList()).mapNotNull { it.string }.toSet()
                agents = agents.filter { it.id !in removed }
            }
            "tool_started" -> {
                val tool = HerLiveTool(callID, e["name"].string ?: "", e["category"].string ?: "other", e["title"].string ?: "", HerLiveTool.Phase.PENDING)
                updateLive { l -> l.copy(retryAt = null, tools = l.tools.filter { it.callID != callID } + tool) }
                descriptions = descriptions + (callID to HerToolDescription(tool.category, tool.title))
            }
            "approval_requested" -> HerApproval.of(e)?.let { a ->
                updateLive { l -> l.copy(approvals = l.approvals.filter { it.callID != callID } + a) }
                setPhase(callID, HerLiveTool.Phase.AWAITING_APPROVAL)
            }
            "approval_resolved" -> {
                updateLive { l -> l.copy(approvals = l.approvals.filter { it.callID != callID }) }
                val refused = (e["decision"]["type"].string ?: "") in setOf("deny", "abort")
                setPhase(callID, if (refused) HerLiveTool.Phase.DENIED else HerLiveTool.Phase.PENDING)
            }
            "tool_running" -> setPhase(callID, HerLiveTool.Phase.RUNNING)
            "tool_completed" -> {
                entries = entries + HerEntry.Result(HerResult.of(callID, e["result"]))
                updateLive { l -> l.copy(tools = l.tools.filter { it.callID != callID }) }
            }
            "task_completed" -> end("completed", null, ts, e["usage"])
            "task_failed" -> {
                val error = HerFailure.of(e["error"])
                end("failed", error, ts, e["usage"])
                failure = error
                queued = emptyList()
            }
            "task_interrupted" -> {
                end("interrupted", null, ts, e["usage"])
                queued = emptyList()
            }
            "agent_started" -> {
                val id = e["agent_id"].string ?: return
                agents = agents.filter { it.id != id } + HerAgent(
                    id, e["name"].string ?: "", e["description"].string ?: "", "running", HerSession.of(id, JSON.Null),
                    callID = callID, since = ts,
                )
            }
            "agent_status" -> {
                val i = agents.indexOfFirst { it.id == e["agent_id"].string }
                if (i < 0) return
                var a = agents[i]
                a = a.copy(status = e["status"].string ?: a.status, since = ts)
                // A new round keeps what the last one reported until it reports itself.
                if (a.status != "running") {
                    a = a.copy(summary = e["summary"].string, error = HerFailure.of(e["error"]), elapsedMs = e["elapsed_ms"].number)
                }
                agents = agents.toMutableList().also { it[i] = a }
            }
            "agent_event" -> {
                val i = agents.indexOfFirst { it.id == e["agent_id"].string }
                if (i >= 0) agents = agents.toMutableList().also { it[i] = it[i].copy(view = it[i].view.applied(e["event"])) }
            }
            "session_closed" -> {
                live = null
                queued = emptyList()
            }
            else -> {} // a newer her's event, or one the conversation does not show
        }
    }

    private fun setPhase(callID: String, phase: HerLiveTool.Phase) {
        updateLive { l -> l.copy(tools = l.tools.map { if (it.callID == callID) it.copy(phase = phase) else it }) }
    }

    private fun end(outcome: String, error: HerFailure?, ts: Double, usage: JSON) {
        live = null
        liveTokens = 0
        entries = entries + HerEntry.TaskEnd(outcome, error, ts, herTotalTokens(usage))
    }

    companion object {
        /** The conversation a snapshot (her's SessionSnapshot) describes, or null without one. */
        fun snapshot(s: JSON): HerSession? {
            val id = s["session"]["session_id"].string ?: return null
            return of(id, s).also { v ->
                v.model = s["session"]["model"].string ?: ""
                v.thinking = s["session"]["thinking"].string ?: "default"
                v.permissionMode = s["session"]["permission_mode"].string ?: ""
                v.agents = (s["agents"].array ?: emptyList()).mapNotNull { a ->
                    val agentID = a["agent_id"].string ?: return@mapNotNull null
                    HerAgent(
                        agentID, a["name"].string ?: "", a["description"].string ?: "", a["status"].string ?: "", of(agentID, a),
                        callID = a["call_id"].string ?: "", since = a["since"].number ?: 0.0, elapsedMs = a["elapsed_ms"].number,
                        summary = a["summary"].string, error = HerFailure.of(a["error"]),
                    )
                }
            }
        }

        /** A conversation from a snapshot's transcript and task: a sub-agent's has no settings of its own. */
        internal fun of(id: String, s: JSON): HerSession {
            val entries = (s["transcript"]["items"].array ?: emptyList()).map(HerEntry::of)
            val task = s["active_task"]
            var live: HerLive? = null
            val descriptions = LinkedHashMap<String, HerToolDescription>()
            val taskID = task["task_id"].string
            if (taskID != null) {
                val approvals = (task["approvals"].array ?: emptyList()).mapNotNull(HerApproval::of)
                val asked = approvals.map { it.callID }.toSet()
                val tools = (task["tools"].array ?: emptyList()).mapNotNull { t ->
                    val callID = t["call_id"].string ?: return@mapNotNull null
                    HerLiveTool(
                        callID, t["name"].string ?: "", t["category"].string ?: "other", t["title"].string ?: "",
                        when {
                            callID in asked -> HerLiveTool.Phase.AWAITING_APPROVAL
                            t["running"].bool == true -> HerLiveTool.Phase.RUNNING
                            else -> HerLiveTool.Phase.PENDING
                        },
                    )
                }
                live = HerLive(taskID, tools, approvals)
                for (t in tools) descriptions[t.callID] = HerToolDescription(t.category, t.title)
            }
            val last = entries.lastOrNull()
            return HerSession(
                sessionID = id,
                resumeEpoch = s["resume_epoch"].string,
                lastSeq = s["last_seq"].int ?: 0,
                entries = entries,
                before = s["transcript"]["before"].string,
                queued = (s["queued"].array ?: emptyList()).mapNotNull(HerQueued::of),
                live = live,
                descriptions = descriptions,
                failure = if (live == null && last is HerEntry.TaskEnd && last.outcome == "failed") last.error else null,
            )
        }
    }
}

/** An item of the conversation's history (her's TranscriptItem), as far as the Her entry reads it. */
sealed class HerEntry {
    /** A message to the assistant: the owner's, or (with `mail`) one an agent of hers, or a routine's run, sent. */
    data class User(val id: String, val content: List<HerUserContent>, val ts: Double, val mail: HerMail?) : HerEntry()

    /**
     * A reply of the model's: its tool calls (send_to_user's are what the conversation shows), and all it holds in
     * order, its words and thoughts too (a sub-agent's record shows them).
     */
    data class Assistant(val id: String, val calls: List<HerCall>, val ts: Double, val duration: Double, val blocks: List<HerBlock>) : HerEntry()

    data class Result(val result: HerResult) : HerEntry()

    /** tokens: what the task used. */
    data class TaskEnd(val outcome: String, val error: HerFailure?, val ts: Double, val tokens: Int) : HerEntry()

    data class CardResolved(val id: String, val outcome: String, val note: String?) : HerEntry()

    data object Other : HerEntry()

    companion object {
        fun of(j: JSON): HerEntry = when (j["type"].string) {
            "message" -> {
                val m = j["message"]
                val id = j["message_id"].string ?: ""
                val ts = m["ts"].number ?: 0.0
                when (m["role"].string) {
                    "user" -> User(id, (m["content"].array ?: emptyList()).mapNotNull(HerUserContent::of), ts, HerMail.of(j["mail"]))
                    "assistant" -> {
                        val blocks = (m["content"].array ?: emptyList()).mapNotNull { c ->
                            when (c["type"].string) {
                                "text" -> HerBlock.Text(c["text"].string ?: "")
                                "thinking" -> HerBlock.Thinking(c["text"].string ?: "", c["redacted"].bool == true)
                                "tool_call" -> c["id"].string?.let { HerBlock.Call(HerCall(it, c["name"].string ?: "", c["arguments"])) }
                                else -> null
                            }
                        }
                        Assistant(id, blocks.mapNotNull { (it as? HerBlock.Call)?.call }, ts, m["duration_ms"].number ?: 0.0, blocks)
                    }
                    else -> Other
                }
            }
            "tool_result" -> Result(HerResult.of(j["call_id"].string ?: "", j["result"]))
            "task_end" -> TaskEnd(j["outcome"].string ?: "", HerFailure.of(j["error"]), j["ts"].number ?: 0.0, herTotalTokens(j["usage"]))
            "card_resolved" -> CardResolved(j["card_id"].string ?: "", j["outcome"].string ?: "", j["note"].string)
            else -> Other
        }
    }
}

/** Who sent a message that is mail (her's MailInfo): a sub-agent, or a routine's run. */
data class HerMail(
    /** "report", "message", "routine", "to_user" or "news". */
    val kind: String,
    val fromID: String,
    val fromName: String,
    /** The routine whose run sent it. */
    val routineID: String? = null,
) {
    companion object {
        fun of(j: JSON): HerMail? {
            val kind = j["kind"].string ?: return null
            return HerMail(kind, j["from"]["id"].string ?: "", j["from"]["name"].string ?: "", j["routine_id"].string)
        }
    }
}

/** A part of a reply, in the order the model wrote them. */
sealed class HerBlock {
    data class Text(val text: String) : HerBlock()
    data class Thinking(val text: String, val redacted: Boolean) : HerBlock()
    data class Call(val call: HerCall) : HerBlock()
}

/** A tool call as tool_started describes it. */
data class HerToolDescription(val category: String, val title: String)

/** Every token of a response (her's Usage): what it read, cached or not, and wrote. */
internal fun herUsageTokens(usage: JSON): Int =
    (usage["input"].int ?: 0) + (usage["output"].int ?: 0) + (usage["cache_read"].int ?: 0) + (usage["cache_write"].int ?: 0)

/** The tokens of her's UsageTotals, over its models. */
internal fun herTotalTokens(totals: JSON): Int = (totals["per_model"].obj ?: emptyMap()).values.sumOf { herUsageTokens(it) }

private val returnedTypes = setOf("task_failed", "task_interrupted")

/**
 * The words her handed back with a task that failed or was interrupted (its `returned_input`): what waited for it,
 * which goes back into the composer (docs/her-sending.md §5.1).
 */
fun herReturned(e: JSON): List<String> {
    if ((e["type"].string ?: "") !in returnedTypes) return emptyList()
    return (e["returned_input"].array ?: emptyList()).mapNotNull { m ->
        // What one replied to goes back as that (herReturnedReply), not as words.
        val text = (m["content"].array ?: emptyList()).mapNotNull { if (it["type"].string == "text") it["text"].string else null }
            .filter { herReply(it) == null }.joinToString("\n")
        text.ifEmpty { null }
    }
}

/** What the first of those messages that replied was replying to: it goes back into the composer with their words. */
fun herReturnedReply(e: JSON): HerReply? = herReturnedReplies(e).firstOrNull()

/** What those messages replied to or marked, in order: it goes back above the composer with their words. */
fun herReturnedReplies(e: JSON): List<HerReply> {
    if ((e["type"].string ?: "") !in returnedTypes) return emptyList()
    return (e["returned_input"].array ?: emptyList()).flatMap { m ->
        (m["content"].array ?: emptyList()).mapNotNull { c -> if (c["type"].string == "text") c["text"].string?.let(::herReply) else null }
    }
}

sealed class HerUserContent {
    data class Text(val text: String) : HerUserContent()

    /** Base64. */
    data class Image(val mime: String, val data: String) : HerUserContent()

    val json: JSON
        get() = when (this) {
            is Text -> JSON.obj("type" to "text", "text" to text)
            is Image -> JSON.obj("type" to "image", "mime_type" to mime, "data" to data)
        }

    companion object {
        fun of(c: JSON): HerUserContent? = when (c["type"].string) {
            "text" -> Text(c["text"].string ?: "")
            "image" -> Image(c["mime_type"].string ?: "", c["data"].string ?: "")
            else -> null
        }
    }
}

data class HerCall(val id: String, val name: String, val args: JSON)

/** A tool call's result (her's ToolResultMessage). */
data class HerResult(
    val callID: String,
    val toolName: String,
    val isError: Boolean,
    /** What it said to the model, its texts together. */
    val text: String,
    /** For user interfaces: a sent message's files, a card. */
    val details: JSON,
) {
    companion object {
        fun of(callID: String, r: JSON) = HerResult(
            callID, r["tool_name"].string ?: "", r["is_error"].bool ?: false,
            (r["content"].array ?: emptyList()).mapNotNull { if (it["type"].string == "text") it["text"].string else null }.joinToString("\n"),
            r["details"],
        )
    }
}

/** Why a task failed (her's ErrorInfo). */
data class HerFailure(val kind: String, val message: String) {
    companion object {
        fun of(j: JSON): HerFailure? {
            val message = j["message"].string ?: return null
            return HerFailure(j["kind"].string ?: "unknown", message)
        }
    }
}

/** A message sent while a task runs, not in the conversation yet. */
data class HerQueued(val id: String, val content: List<HerUserContent>, val ts: Double) {
    companion object {
        fun of(j: JSON): HerQueued? {
            val id = j["id"].string ?: return null
            return HerQueued(id, (j["message"]["content"].array ?: emptyList()).mapNotNull(HerUserContent::of), j["message"]["ts"].number ?: 0.0)
        }
    }
}

/** The task under way: its tool calls not completed, and the approvals they wait for, in the order asked. */
data class HerLive(
    val taskID: String,
    val tools: List<HerLiveTool>,
    val approvals: List<HerApproval>,
    val compacting: String? = null,
    /** Timestamp (ms) of the latest stream_retry while backoff is still under way. */
    val retryAt: Double? = null,
)

data class HerLiveTool(
    val callID: String,
    val name: String,
    /** "read", "edit", "delete", "move", "search", "execute", "fetch" or "other". */
    val category: String,
    val title: String,
    val phase: Phase,
) {
    enum class Phase { PENDING, AWAITING_APPROVAL, RUNNING, DENIED }
}

/** A tool call waiting for the owner (her's PendingApproval). */
data class HerApproval(
    val callID: String,
    val name: String,
    val args: JSON,
    val summary: String,
    val reason: String?,
    /** The command prefix approving for the conversation allows from then on. */
    val rule: List<String>?,
    /** The mode approving for the conversation switches to. */
    val mode: String?,
    /** Site and app permissions approving for the conversation may keep. */
    val grants: List<HerGrant>,
) {
    companion object {
        fun of(j: JSON): HerApproval? {
            val callID = j["call_id"].string ?: return null
            return HerApproval(
                callID, j["name"].string ?: "", j["args"], j["summary"].string ?: "", j["reason"].text,
                j["proposed_rule"]["prefix"].array?.mapNotNull { it.string }, j["proposed_mode"].string,
                (j["proposed_grants"].array ?: emptyList()).map { HerGrant(it["origin"].string ?: "", it["authority"].string ?: "") },
            )
        }
    }
}

data class HerGrant(val origin: String, val authority: String)

/** A sub-agent of the conversation, with its own conversation as its agent_events tell it. */
data class HerAgent(
    val id: String,
    val name: String,
    val description: String,
    /** "running", "completed", "failed", "interrupted" or "closed". */
    val status: String,
    val view: HerSession,
    /** The spawn_agent call that started it. */
    val callID: String = "",
    /** When the status was last set (ms): a running agent's round of work started then. */
    val since: Double = 0.0,
    /** How long its last finished round of work took. */
    val elapsedMs: Double? = null,
    /** The start of its last report. */
    val summary: String? = null,
    val error: HerFailure? = null,
)

/** How a secure card stands, with her's words (docs/her-secure-cards.md §3.5). */
data class HerCardStatus(val state: String, val note: String? = null)
