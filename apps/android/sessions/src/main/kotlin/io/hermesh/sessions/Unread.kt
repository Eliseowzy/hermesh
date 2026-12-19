package io.hermesh.sessions

import hermesh.session.v1.SessionOuterClass.SessionStatus
import kotlinx.serialization.Serializable
import java.time.Instant

// Local per-client read watermark for completed sessions (port of HermeshSessions/Unread.swift, itself of
// `@hermesh/core/unread.ts`). Sessions settled on or before baselineMs are seeded as seen on first load so signing in
// never floods the list with unread dots; thereafter a session that cleanly finishes a new turn while not viewed in
// the foreground shows an unread dot until opened. It goes up with what the owner saw on their other devices
// (Session.seenTurns).

@Serializable
data class SessionReadState(
    /** Unix ms when unread tracking was initialized on this client. */
    val baselineMs: Double,
    /** Maximum turnCount already seen (or seeded) per session id. */
    val seenTurns: Map<String, Int> = emptyMap(),
)

private fun ms(d: Instant) = d.epochSecond * 1000.0 + d.nano / 1e6

/**
 * Whether this session has cleanly finished at least one turn: idle, not active, not failed, not user-interrupted,
 * and (for Her parent conversations) with no active or waiting subtasks.
 */
fun Session.isCleanlyCompleted(children: List<Session> = emptyList()): Boolean {
    if (status != SessionStatus.SESSION_STATUS_IDLE || isActive || isFailed) return false
    if (progress.hasLastFailure() && isInterruption(progress.lastFailure)) return false
    if (progress.turnCount <= 0) return false
    return children.none { it.isActive || it.status == SessionStatus.SESSION_STATUS_WAITING_INPUT }
}

/**
 * The turns it has finished: turnCount counts a turn from its start, so one still running, or stopped on a question it
 * goes on from, is not yet seen.
 */
val Session.finishedTurns: Int
    get() {
        val turns = progress.turnCount
        return when (status) {
            SessionStatus.SESSION_STATUS_RUNNING, SessionStatus.SESSION_STATUS_PREPARING, SessionStatus.SESSION_STATUS_QUEUED -> if (turns > 0) turns - 1 else 0
            SessionStatus.SESSION_STATUS_WAITING_INPUT -> if (turns > 0 && activeRunId.isNotEmpty()) turns - 1 else turns
            else -> turns
        }
    }

data class ReadStateUpdate(val state: SessionReadState, val changed: Boolean)

/** Advances the local read watermark for the current sessions, foreground viewing state, and deletions. */
fun reconcileSessionReadState(
    prev: SessionReadState?,
    sessions: List<Session>,
    now: Instant,
    viewedSessionId: String? = null,
    foreground: Boolean = true,
    deletedIds: List<String> = emptyList(),
    maxEntries: Int = 2000,
): ReadStateUpdate {
    if (prev == null) {
        var baselineMs = ms(now)
        val seen = HashMap<String, Int>(sessions.size)
        for (s in sessions) {
            seen[s.sessionId] = s.finishedTurns
            if (s.status == SessionStatus.SESSION_STATUS_IDLE) baselineMs = maxOf(baselineMs, ms(s.updatedDate))
        }
        return ReadStateUpdate(SessionReadState(baselineMs, seen), true)
    }

    val nextSeen = HashMap(prev.seenTurns)
    var changed = false
    fun markSeen(id: String, turns: Int) {
        val cur = nextSeen[id]
        if (cur == null || turns > cur) {
            nextSeen[id] = turns
            changed = true
        }
    }
    for (id in deletedIds) if (nextSeen.remove(id) != null) changed = true

    val viewed = if (foreground) viewedSessionId else null
    for (s in sessions) {
        val id = s.sessionId
        val turns = s.finishedTurns
        if (s.seenTurns > 0) markSeen(id, s.seenTurns)
        if (viewed == id) {
            markSeen(id, turns)
            continue
        }
        if (s.status == SessionStatus.SESSION_STATUS_ARCHIVED || s.isFailed ||
            (s.status == SessionStatus.SESSION_STATUS_IDLE && s.progress.hasLastFailure() && isInterruption(s.progress.lastFailure))
        ) {
            markSeen(id, turns)
            continue
        }
        if (nextSeen[id] == null) {
            if (ms(s.updatedDate) <= prev.baselineMs || s.isActive || s.status == SessionStatus.SESSION_STATUS_WAITING_INPUT) markSeen(id, turns)
        }
    }

    if (nextSeen.size > maxEntries) {
        val live = sessions.map { it.sessionId }.toSet()
        val it = nextSeen.keys.iterator()
        while (it.hasNext() && nextSeen.size > maxEntries) {
            if (it.next() !in live) {
                it.remove()
                changed = true
            }
        }
    }

    if (!changed) return ReadStateUpdate(prev, false)
    return ReadStateUpdate(SessionReadState(prev.baselineMs, nextSeen), true)
}

/** The ids of sessions that cleanly completed a turn after the client's read watermark and have not been viewed. */
fun unreadCompletedSessionIds(sessions: List<Session>, state: SessionReadState?, allTrees: Map<String, List<Session>>? = null): Set<String> {
    if (state == null) return emptySet()
    val trees = allTrees ?: herChildren(sessions)
    val out = HashSet<String>()
    for (s in sessions) {
        // A chat place's replies went out on its channel, where the owner sees them; they are no news here.
        if (s.isChannelPlace || !s.isCleanlyCompleted(trees[s.sessionId] ?: emptyList())) continue
        val seen = state.seenTurns[s.sessionId]
        if (seen != null) {
            if (s.progress.turnCount > seen) out += s.sessionId
        } else if (ms(s.updatedDate) > state.baselineMs) {
            out += s.sessionId
        }
    }
    return out
}
