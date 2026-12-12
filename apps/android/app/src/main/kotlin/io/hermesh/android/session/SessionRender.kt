package io.hermesh.android.session

import hermesh.session.v1.SessionOuterClass.Checkpoint
import hermesh.session.v1.SessionOuterClass.SessionProjection
import hermesh.session.v1.SessionOuterClass.SessionStatus
import io.hermesh.sessions.Step
import io.hermesh.sessions.TodoStepView
import io.hermesh.sessions.TranscriptItem
import io.hermesh.sessions.activeTodoSteps
import io.hermesh.sessions.groupSteps
import io.hermesh.sessions.sessionLiveReplies
import io.hermesh.sessions.sessionTranscript
import io.hermesh.sessions.turnReplies
import java.time.Instant

// A port of SessionRenderCache (SessionPage.swift): the conversation's reduced steps and what is read off them, made
// once per change of the transcript and kept across drawings that change something else, and for the last few
// sessions opened, so going back to one draws at once.

/** What the conversation shows, made from a projection. */
class SessionRendered(
    val steps: List<Step>,
    /** When the turn before each step started, for the time lines. */
    val previousTurns: List<Instant?>,
    /** Agent rows whose words still stream in. */
    val writing: Set<Long>,
    /** Each finished turn's whole reply, by the seq of its last agent row. */
    val replies: Map<Long, String>,
    val todos: List<TodoStepView>,
    /** The agent rows that end a turn's reply. */
    val replyEnds: Set<Long>,
    val checkpointsByRun: Map<String, Checkpoint>,
)

object SessionRenderCache {
    private const val MAX_SESSIONS = 12

    private data class Key(
        val sessionID: String,
        val lastEventSeq: Long,
        val firstItemSeq: Long,
        val hasEarlier: Boolean,
        val itemCount: Int,
        val lastItemID: String,
        val lastTextLen: Int,
        val lastStatus: String,
        val lastStreaming: Boolean,
        val prevTextLen: Int,
        val runCount: Int,
        val lastRunStatus: Int,
        val reqCount: Int,
        val lastReqStatus: Int,
        val running: Boolean,
        val ckptCount: Int,
        val lastCkptID: String,
    )

    private val entries = LinkedHashMap<String, Pair<Key, SessionRendered>>(16, 0.75f, true)
    private val empty = SessionRendered(emptyList(), emptyList(), emptySet(), emptyMap(), emptyList(), emptySet(), emptyMap())

    @Synchronized
    fun resolve(proj: SessionProjection?, sessionID: String, running: Boolean): SessionRendered {
        proj ?: return empty
        val items = proj.itemsList
        val last = items.lastOrNull()
        val prev = if (items.size >= 2) items[items.size - 2] else null
        val key = Key(
            sessionID, proj.session.progress.lastEventSeq, items.firstOrNull()?.seq ?: 0, proj.hasEarlierItems, items.size,
            last?.itemId ?: "", last?.text?.length ?: 0, last?.status ?: "", last?.streaming ?: false, prev?.text?.length ?: 0,
            proj.runsCount, proj.runsList.lastOrNull()?.statusValue ?: 0, proj.requestsCount, proj.requestsList.lastOrNull()?.statusValue ?: 0,
            running, proj.checkpointsCount, proj.checkpointsList.lastOrNull()?.checkpointId ?: "",
        )
        entries[sessionID]?.let { (k, r) -> if (k == key) return r }
        val steps = groupSteps(sessionTranscript(proj))
        val previous = ArrayList<Instant?>(steps.size)
        var seen: Instant? = null
        for (s in steps) {
            previous += seen
            if (s is Step.Item && s.item is TranscriptItem.Turn) seen = (s.item as TranscriptItem.Turn).at
        }
        val isRunning = proj.session.status in setOf(
            SessionStatus.SESSION_STATUS_PREPARING, SessionStatus.SESSION_STATUS_RUNNING, SessionStatus.SESSION_STATUS_WAITING_INPUT,
            SessionStatus.SESSION_STATUS_QUEUED,
        )
        val ends = HashSet<Long>()
        var lastAgent: Long? = null
        for (s in steps) {
            if (s !is Step.Item) continue
            when (val it = s.item) {
                is TranscriptItem.Agent -> lastAgent = it.seq
                is TranscriptItem.TurnEnd, is TranscriptItem.Turn -> {
                    lastAgent?.let(ends::add)
                    lastAgent = null
                }
                else -> {}
            }
        }
        if (!isRunning) lastAgent?.let(ends::add)
        val ckpts = proj.checkpointsList.filter { it.runId.isNotEmpty() }.associateBy { it.runId }
        val r = SessionRendered(steps, previous, sessionLiveReplies(proj), turnReplies(steps, running), activeTodoSteps(proj), ends, ckpts)
        if (sessionID.isNotEmpty() && steps.isNotEmpty()) {
            entries[sessionID] = key to r
            while (entries.size > MAX_SESSIONS) entries.remove(entries.keys.first())
        }
        return r
    }
}
