package io.hermesh.sessions

import hermesh.session.v1.SessionOuterClass.QuestionItem
import hermesh.session.v1.SessionOuterClass.SessionStatus
import java.time.Instant

// What the owner's agents are doing, as Her's name tag, the team panel and Work show it (docs/her-team.md §4.2, §4.3).
// A port of HermeshSessions/Team.swift.

data class TeamState(
    /** Waiting for an answer, the latest first. */
    val waiting: List<Session>,
    /** Requests to connect that wait. */
    val requests: Int,
    /** Stopped by a failure, the latest first. */
    val failed: List<Session>,
    /** At work, the newest first. */
    val running: List<Session>,
    /** Neither at work nor in need of the owner, the latest first. */
    val finished: List<Session>,
) {
    /** What the name tag says beside Her's name, the first that holds. */
    sealed class Tag {
        /** One session waits for an answer: its coding agent. */
        data class Waiting(val agent: String) : Tag()

        /** Several things wait, or a request to connect. */
        data class NeedYou(val count: Int) : Tag()
        data class Failed(val count: Int) : Tag()
        data class Working(val count: Int) : Tag()
        data object Quiet : Tag()
    }

    val tag: Tag
        get() = when {
            waiting.size == 1 && requests == 0 -> Tag.Waiting(waiting[0].agent)
            waiting.size + requests > 0 -> Tag.NeedYou(waiting.size + requests)
            failed.isNotEmpty() -> Tag.Failed(failed.size)
            running.isNotEmpty() -> Tag.Working(running.size)
            else -> Tag.Quiet
        }

    /** The coding agents at work, each once, in the order of their sessions. */
    val runningAgents: List<String> get() = running.map { it.agent }.distinct()
}

/** The team's state from the sessions the device holds (archived ones are no part of it) and the requests to connect. */
fun teamState(sessions: List<Session>, requests: Int): TeamState {
    val visible = sessions.filter { it.status != SessionStatus.SESSION_STATUS_ARCHIVED }
    val kids = herChildren(visible)
    fun childActive(s: Session) = kids[s.sessionId]?.any { it.isActive } ?: false
    fun childUnsettled(s: Session) = kids[s.sessionId]?.any { it.isActive || it.status == SessionStatus.SESSION_STATUS_WAITING_INPUT } ?: false
    return TeamState(
        waiting = visible.filter { it.status == SessionStatus.SESSION_STATUS_WAITING_INPUT }.sortedByDescending { it.updatedDate },
        requests = requests,
        failed = visible.filter { it.isFailed }.sortedByDescending { it.updatedDate },
        running = visible.filter { it.isActive || (!it.needsAttention && childActive(it)) }.sortedByDescending { it.createdDate },
        finished = visible.filter { !it.isActive && !it.needsAttention && !childUnsettled(it) }.sortedByDescending { it.updatedDate },
    )
}

/** How long a finished task of a conversation stays in its list, in seconds. */
const val CONVERSATION_FINISHED_WINDOW = 24 * 3600.0

/** The tasks of one Her conversation, as the capsule under her avatar and its list show them (docs/her-team.md §17). */
data class ConversationTasks(
    /** The team's state over them alone: no requests to connect, and only what finished in the last 24 hours. */
    val team: TeamState,
) {
    /** What a tap on the capsule goes through, the most urgent first: what waits, what failed, what runs. */
    val active: List<Session> get() = team.waiting + team.failed + team.running

    /** The list's rows: the active ones, then what finished, the latest first. */
    val list: List<Session> get() = active + team.finished
}

/** The tasks of the conversation that holds a card of each of ids, as the whole team's are drawn, kept to those. */
fun conversationTasks(sessions: List<Session>, ids: Iterable<String>, now: Instant): ConversationTasks {
    val mine = ids.toSet()
    val all = teamState(sessions, 0)
    fun of(list: List<Session>) = list.filter { it.sessionId in mine }
    return ConversationTasks(
        TeamState(
            of(all.waiting), 0, of(all.failed), of(all.running),
            of(all.finished).filter { now.secondsSince(it.updatedDate) < CONVERSATION_FINISHED_WINDOW },
        ),
    )
}

data class AgentSessions(val agent: String, val sessions: List<Session>)

/**
 * The sessions at hand by coding agent, as the menu's rail shows them (docs/her-team.md §16): waiting, then failed, then
 * at work; each agent once, in the order of its first session.
 */
fun liveByAgent(team: TeamState): List<AgentSessions> {
    val out = LinkedHashMap<String, MutableList<Session>>()
    for (s in team.waiting + team.failed + team.running) out.getOrPut(s.agent) { mutableListOf() } += s
    return out.map { AgentSessions(it.key, it.value) }
}

/** The item one tap can answer: a single, non-secret choice, with any other items optional. */
fun quickChoice(q: Question): QuestionItem? {
    val items = if (q.itemsCount == 1) q.itemsList else q.itemsList.filter { !it.optional }
    val item = items.singleOrNull() ?: return null
    if (item.optionsCount == 0 || item.multiSelect || item.secret) return null
    return item
}
