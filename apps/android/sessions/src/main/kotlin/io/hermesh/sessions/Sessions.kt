package io.hermesh.sessions

import com.google.protobuf.Timestamp
import hermesh.local.v1.Local
import hermesh.session.v1.SessionOuterClass
import hermesh.session.v1.SessionOuterClass.FailureKind
import hermesh.session.v1.SessionOuterClass.GitState
import hermesh.session.v1.SessionOuterClass.PullRequestState
import hermesh.session.v1.SessionOuterClass.SessionStatus
import io.hermesh.kit.collapseWhitespace
import io.hermesh.kit.folded
import io.hermesh.kit.localizedStandardCompare
import kotlinx.serialization.SerialName
import kotlinx.serialization.Serializable
import java.time.Instant
import java.time.LocalDate
import java.time.ZoneId
import java.time.format.DateTimeFormatter

// What the app shows about sessions (the list and its filter, the overview), worked out from the sessions alone so it
// can be checked without a screen. A port of HermeshSessions/Sessions.swift (itself of @hermesh/core's sessions.ts).

typealias Session = SessionOuterClass.Session
typealias SessionEvent = SessionOuterClass.SessionEvent
typealias Question = SessionOuterClass.Question
typealias SessionCursor = SessionOuterClass.SessionCursor

enum class GitMark { Pushed, Draft, Merged }

data class TrackedPullRequest(
    val url: String,
    val number: Int,
    val state: PullRequestState,
    val title: String = "",
    val baseRef: String = "",
    val headRef: String = "",
    val repoUrl: String = "",
)

val SessionOuterClass.GitStatus.trackedPullRequests: List<TrackedPullRequest>
    get() {
        if (pullRequestsCount > 0) {
            val mapped = pullRequestsList.mapNotNull { pr ->
                if (pr.number <= 0 && pr.url.isEmpty()) return@mapNotNull null
                TrackedPullRequest(
                    url = pr.url,
                    number = pr.number,
                    state = pr.state,
                    title = pr.title,
                    baseRef = pr.baseRef,
                    headRef = pr.headRef,
                    repoUrl = pr.repoUrl,
                )
            }
            if (mapped.isNotEmpty()) return mapped
        }
        if (prNumber > 0 || prUrl.isNotEmpty()) {
            return listOf(
                TrackedPullRequest(
                    url = prUrl,
                    number = prNumber,
                    state = prState,
                    title = prTitle,
                    baseRef = targetRef,
                    headRef = branch,
                    repoUrl = repoUrl,
                ),
            )
        }
        return emptyList()
    }

val SessionOuterClass.GitStatus.primaryTrackedPullRequest: TrackedPullRequest?
    get() {
        var best: TrackedPullRequest? = null
        var bestRank = 0
        for (pr in trackedPullRequests) {
            val rank = when (pr.state) {
                PullRequestState.PULL_REQUEST_STATE_CLOSED -> 1
                PullRequestState.PULL_REQUEST_STATE_MERGED -> 2
                PullRequestState.PULL_REQUEST_STATE_DRAFT -> 3
                else -> 4
            }
            if (best == null || rank >= bestRank) {
                best = pr
                bestRank = rank
            }
        }
        return best
    }

fun SessionOuterClass.GitStatus.hasUntrackedPushedBranch(prs: List<TrackedPullRequest>): Boolean =
    state == GitState.GIT_STATE_PUSHED && branch.isNotEmpty() && prs.isNotEmpty() &&
        prs.all { it.headRef.isNotEmpty() && it.headRef != branch }

enum class DiffBlock { Add, Del, Empty }

/** A timestamp's instant; null for an unset timestamp. */
fun dateOf(ts: Timestamp, set: Boolean = true): Instant? = if (set && ts.seconds > 0) Instant.ofEpochSecond(ts.seconds, ts.nanos.toLong()) else null

val distantPast: Instant = Instant.ofEpochSecond(-62_135_596_800)

/** The title, falling back to the channel place name or project for older sessions. */
val Session.displayTitle get() = when {
    title.isNotEmpty() -> title
    hasHerSource() && herSource.placeName.isNotEmpty() -> herSource.placeName
    else -> projectId
}

/** Her's conversation for a group or someone else's chat on one of her chat channels: never unread, and cleared rather than deleted. */
val Session.isChannelPlace get() = hasHerSource()

/** Queued follow-up turns held until the owner resumes, edits or withdraws them. */
val Session.isQueuePaused get() = status == SessionStatus.SESSION_STATUS_QUEUED && queueHeld

/** Waiting on the owner, or stopped by a failure. */
val Session.needsAttention get() = status == SessionStatus.SESSION_STATUS_WAITING_INPUT || isFailed || isQueuePaused

/** Crashed, or its last turn failed (a turn stopped on purpose did not fail). */
val Session.isFailed
    get() = status == SessionStatus.SESSION_STATUS_CRASHED ||
        (status == SessionStatus.SESSION_STATUS_IDLE && progress.hasLastFailure() && progress.lastFailure.kind != FailureKind.FAILURE_KIND_INTERRUPTED)

val Session.isActive
    get() = (status == SessionStatus.SESSION_STATUS_QUEUED && !queueHeld) || status == SessionStatus.SESSION_STATUS_PREPARING ||
        status == SessionStatus.SESSION_STATUS_RUNNING || (status == SessionStatus.SESSION_STATUS_IDLE && activeBackgroundCount > 0)

/** A turn that the owner can interrupt. */
val Session.isInterruptible get() = isActive || status == SessionStatus.SESSION_STATUS_WAITING_INPUT

val Session.isArchivable
    get() = (status == SessionStatus.SESSION_STATUS_IDLE && activeBackgroundCount == 0) || status == SessionStatus.SESSION_STATUS_CRASHED || isQueuePaused

val Session.updatedDate: Instant get() = dateOf(updatedAt, hasUpdatedAt()) ?: distantPast

val Session.createdDate: Instant get() = dateOf(createdAt, hasCreatedAt()) ?: updatedDate

/** The question the agent waits on, if any. */
val Session.pendingQuestion: Question?
    get() = if (status == SessionStatus.SESSION_STATUS_WAITING_INPUT && progress.hasPendingQuestion()) progress.pendingQuestion else null

/** The turn in progress, or the last one (turn_count counts finished ones). */
val Session.currentTurn get() = progress.turnCount + (if (isActive || status == SessionStatus.SESSION_STATUS_WAITING_INPUT) 1 else 0)

/** When the turn in progress started, if the session says. */
val Session.turnStartedDate get() = dateOf(progress.turnStartedAt, progress.hasTurnStartedAt())

/** Whether this is a later state of its session than b: it has more events, or as many and changed no earlier. */
fun Session.isLaterState(than: Session): Boolean {
    val ea = progress.lastEventSeq
    val eb = than.progress.lastEventSeq
    return if (ea != eb) java.lang.Long.compareUnsigned(ea, eb) > 0 else updatedDate >= than.updatedDate
}

/** A conversation of the owner's with Her, a session of the her provider. */
val Session.isHerConversation get() = agent == HER_AGENT || modelSelection.instanceId == HER_AGENT

/** The conversation with Her that this work was sent from, if any. */
val Session.herParentId: String?
    get() = if (lineage.relationship == HER_AGENT && lineage.parentSessionId.isNotEmpty()) lineage.parentSessionId else null

/** The row's delivered-code mark: only when a settled session's code was pushed, opened as a PR, or merged. */
val Session.gitMark: GitMark?
    get() {
        if (needsAttention || isActive || status == SessionStatus.SESSION_STATUS_UNSPECIFIED || !hasGitStatus()) return null
        val st = gitStatus.state
        if (st == GitState.GIT_STATE_DIRTY || st == GitState.GIT_STATE_UNPUSHED) return null
        val prs = gitStatus.trackedPullRequests
        if (gitStatus.hasUntrackedPushedBranch(prs)) return GitMark.Pushed
        val primary = gitStatus.primaryTrackedPullRequest
        if (primary != null) {
            return when (primary.state) {
                PullRequestState.PULL_REQUEST_STATE_CLOSED -> null
                PullRequestState.PULL_REQUEST_STATE_MERGED -> GitMark.Merged
                PullRequestState.PULL_REQUEST_STATE_DRAFT -> when {
                    st == GitState.GIT_STATE_PUSHED -> GitMark.Draft
                    prs.any { it.state == PullRequestState.PULL_REQUEST_STATE_MERGED } -> GitMark.Merged
                    else -> null
                }
                else -> if (st == GitState.GIT_STATE_PUSHED || st == GitState.GIT_STATE_MERGED) GitMark.Pushed else null
            }
        }
        return when (st) {
            GitState.GIT_STATE_PUSHED -> GitMark.Pushed
            GitState.GIT_STATE_MERGED -> GitMark.Merged
            else -> null
        }
    }

/** The session's Git branch from live Git status, workspace strategy, or launch record. */
val Session.effectiveBranch: String
    get() {
        val gb = if (hasGitStatus()) gitStatus.branch.trim() else ""
        if (gb.isNotEmpty()) return gb
        val wb = if (hasWorkspaceStrategy()) workspaceStrategy.branch.trim() else ""
        if (wb.isNotEmpty()) return wb
        return branch.trim()
    }

/** A one-line summary for search snippets and previews: the question, the failure, what runs, or the latest reply. */
val Session.searchExcerpt: SessionExcerpt?
    get() {
        pendingQuestion?.itemsList?.firstOrNull()?.let { item ->
            val text = collapseWhitespace(item.text.ifEmpty { item.header })
            if (text.isNotEmpty()) return SessionExcerpt(SessionExcerpt.Kind.Waiting, text)
        }
        if (isFailed) {
            val raw = if (progress.hasLastFailure() && progress.lastFailure.message.isNotEmpty()) progress.lastFailure.message else error
            val text = collapseWhitespace(raw)
            if (text.isNotEmpty()) return SessionExcerpt(SessionExcerpt.Kind.Failed, text)
        }
        val msg = collapseWhitespace(progress.lastMessageExcerpt)
        if (isActive) {
            if (msg.isNotEmpty()) return SessionExcerpt(SessionExcerpt.Kind.Running, msg)
            val tool = collapseWhitespace(progress.currentTool)
            if (tool.isNotEmpty()) return SessionExcerpt(SessionExcerpt.Kind.Running, tool)
        }
        if (msg.isNotEmpty()) return SessionExcerpt(SessionExcerpt.Kind.Latest, msg)
        val res = collapseWhitespace(result)
        if (res.isNotEmpty()) return SessionExcerpt(SessionExcerpt.Kind.Latest, res)
        return null
    }

data class SessionExcerpt(val kind: Kind, val text: String) {
    enum class Kind { Waiting, Failed, Running, Latest }
}

data class HighlightSegment(val text: String, val highlighted: Boolean)

/** Splits text into plain and matched runs for case- and diacritic-insensitive search highlighting. */
fun highlightSegments(text: String, query: String): List<HighlightSegment> {
    val q = folded(query.trim())
    if (text.isEmpty()) return emptyList()
    if (q.isEmpty()) return listOf(HighlightSegment(text, false))
    // The folded text, and for each of its characters the index in text it came from.
    val f = StringBuilder()
    val from = mutableListOf<Int>()
    var i = 0
    while (i < text.length) {
        val n = Character.charCount(text.codePointAt(i))
        val piece = folded(text.substring(i, i + n))
        for (c in piece) {
            f.append(c)
            from += i
        }
        i += n
    }
    from += text.length
    val out = mutableListOf<HighlightSegment>()
    var cursor = 0
    var at = 0
    while (at <= f.length - q.length) {
        val m = f.indexOf(q, at)
        if (m < 0) break
        val start = from[m]
        var end = from[m + q.length]
        // Take the marks the match's last character carries.
        while (end < text.length && Character.getType(text[end]) == Character.NON_SPACING_MARK.toInt()) end++
        if (start > cursor) out += HighlightSegment(text.substring(cursor, start), false)
        if (end > start) out += HighlightSegment(text.substring(start, end), true)
        cursor = end
        at = m + q.length
    }
    if (cursor < text.length) out += HighlightSegment(text.substring(cursor), false)
    return out
}

/** GitHub-style 5-square proportional diff bar for +insertions / -deletions. */
fun diffBarBlocks(insertions: Int, deletions: Int): List<DiffBlock> {
    val total = insertions + deletions
    if (total == 0) return List(5) { DiffBlock.Empty }
    val addCount: Int
    val delCount: Int
    if (total < 5) {
        addCount = insertions; delCount = deletions
    } else {
        var a = Math.round(insertions.toDouble() / total * 5.0).toInt()
        if (insertions > 0 && a == 0) a = 1
        if (deletions > 0 && a == 5) a = 4
        addCount = a; delCount = 5 - a
    }
    val out = List(addCount) { DiffBlock.Add } + List(delCount) { DiffBlock.Del }
    return out + List(maxOf(0, 5 - out.size)) { DiffBlock.Empty }
}

/** Settled sessions whose Git/PR status may have advanced outside Hermesh, by priority and newest activity. */
fun sessionsNeedingGitRefresh(sessions: List<Session>, selectedId: String? = null, unreachable: Set<String> = emptySet(), limit: Int = GIT_REFRESH_BUDGET) =
    selectGitRefreshBatch(sessions, selectedId = selectedId, unreachable = unreachable, limit = limit)

/** The list with changes applied: each session replaces an earlier state of itself, or joins. Deleted ones leave. */
fun mergeSessions(list: List<Session>, changes: List<Session>, deleted: List<String> = emptyList()): List<Session> {
    val kept = if (deleted.isEmpty()) list else list.filter { it.sessionId !in deleted }
    if (changes.isEmpty()) return kept
    val out = kept.toMutableList()
    val at = HashMap<String, Int>()
    out.forEachIndexed { i, s -> at[s.sessionId] = i }
    for (c in changes) {
        val i = at[c.sessionId]
        if (i != null) {
            if (c.isLaterState(out[i])) out[i] = c
        } else {
            at[c.sessionId] = out.size
            out += c
        }
    }
    return out
}

/**
 * The sessions held once a watch's first message (a reset) came: merged, so older pages loaded stay, less the ones it
 * shows were deleted meanwhile (a held session of a machine read now, within the first page, that it doesn't list).
 */
fun resetSessions(held: List<Session>, reset: List<Session>, next: SessionCursor?, readNow: Set<String>): List<Session> {
    val listed = reset.map { it.sessionId }.toSet()
    val kept = held.filter { it.sessionId in listed || it.machineId !in readNow || isPast(it, next) }
    return mergeSessions(kept, reset)
}

/** The machines a watch message gives, each one being read again, with the state it was last shown with. */
fun holdingState(machines: List<Local.Machine>, known: List<Local.Machine>, relayConnected: Boolean = true): List<Local.Machine> = machines.map { m ->
    if (!(m.syncing || !relayConnected) || m.hasStatus()) return@map m
    val k = known.firstOrNull { it.machineId == m.machineId }
    if (k == null || !k.hasStatus()) m else m.toBuilder().setStatus(k.status).build()
}

/** The cursor naming s as where a page ends. */
fun cursorAt(s: Session): SessionCursor = SessionCursor.newBuilder().setUpdatedAt(s.updatedAt).setSessionId(s.sessionId).build()

/** Whether s comes after the cursor, in the lists' order (newest first, then by id); never without a cursor. */
fun isPast(s: Session, c: SessionCursor?): Boolean {
    if (c == null) return false
    val a = s.updatedAt
    val b = c.updatedAt
    return if (a.seconds != b.seconds || a.nanos != b.nanos) (a.seconds < b.seconds || (a.seconds == b.seconds && a.nanos < b.nanos))
    else s.sessionId < c.sessionId
}

/** The sessions as screens show them: one on a machine that can't be read now has an unspecified status. */
fun withKnownState(sessions: List<Session>, unreachable: Set<String>): List<Session> {
    if (unreachable.isEmpty()) return sessions
    return sessions.map { s ->
        if (s.status == SessionStatus.SESSION_STATUS_ARCHIVED || s.machineId !in unreachable) s
        else s.toBuilder().setStatus(SessionStatus.SESSION_STATUS_UNSPECIFIED).build()
    }
}

/** Where older pages go on after the first page was listed again: from the newer of the two ends. */
fun relistedCursor(loaded: SessionCursor?, first: SessionCursor?): SessionCursor? {
    fun key(c: SessionCursor?): Pair<Double, String> {
        if (c == null) return Double.NEGATIVE_INFINITY to ""
        return (dateOf(c.updatedAt, c.hasUpdatedAt())?.let { it.epochSecond + it.nano / 1e9 } ?: 0.0) to c.sessionId
    }
    val (la, li) = key(loaded)
    val (fa, fi) = key(first)
    return if (la > fa || (la == fa && li > fi)) loaded else first
}

/** How the session list groups its sessions. */
@Serializable
enum class SessionGrouping(val raw: String) {
    @SerialName("status")
    Status("status"),
    @SerialName("date")
    Date("date"),
    @SerialName("project")
    Project("project"),
    @SerialName("agent")
    Agent("agent"),
    @SerialName("machine")
    Machine("machine");

    companion object { fun of(raw: String) = entries.firstOrNull { it.raw == raw } }
}

/**
 * How the session list sorts each section: Default is by last activity, but by status its active sessions go by creation;
 * Updated orders the projects too.
 */
@Serializable
enum class SessionSort(val raw: String) {
    @SerialName("default")
    Default("default"),
    @SerialName("created")
    Created("created"),
    @SerialName("updated")
    Updated("updated");

    companion object { fun of(raw: String) = entries.firstOrNull { it.raw == raw } }
}

/** How the session list is laid out. The same as the Mac's; saved as JSON, where a key left out keeps its default. */
@Serializable
data class SessionListLayout(
    val group: SessionGrouping = SessionGrouping.Status,
    val sort: SessionSort = SessionSort.Default,
    val newestFirst: Boolean = true,
    val metadata: Boolean = false,
    /** The work Her sent from a conversation of the owner's with her sits under it. */
    val nest: Boolean = true,
)

/** The agent of a conversation of the owner's with Her. */
const val HER_AGENT = "her"

/** The key of the project section that holds Her's conversations: they belong to no project. */
const val HER_SECTION = "her"

/** Work under a conversation shows five at once; what runs or waits always shows. */
const val CHILDREN_INITIAL_LIMIT = 5

/** The mark a collapsed conversation's row shows: the most pressing of its own and its work's. */
enum class TreeMark { Waiting, Failed, Unread }

/** All non-archived work sent from each non-archived conversation with Her, newest first. */
fun herChildren(sessions: List<Session>): Map<String, List<Session>> {
    val parents = sessions.filter { it.isHerConversation && it.status != SessionStatus.SESSION_STATUS_ARCHIVED }.map { it.sessionId }.toSet()
    val out = LinkedHashMap<String, MutableList<Session>>()
    for (s in sessions) {
        val parent = s.herParentId ?: continue
        if (parent !in parents || s.status == SessionStatus.SESSION_STATUS_ARCHIVED) continue
        out.getOrPut(parent) { mutableListOf() } += s
    }
    return out.mapValues { (_, v) -> v.sortedByDescending { it.updatedDate } }
}

/** The work under each conversation with Her, while the view nests it. */
fun childrenOf(sessions: List<Session>, nest: Boolean = true) = if (nest) herChildren(sessions) else emptyMap()

fun childrenOf(sessions: List<Session>, view: SessionListLayout) = childrenOf(sessions, view.nest)

/** A conversation and the work under it: the most pressing state of them (needs you, runs, done). */
fun treeStatus(s: Session, children: List<Session> = emptyList()): SessionBucket {
    val tree = listOf(s) + children
    return when {
        tree.any { it.needsAttention } -> SessionBucket.Attention
        tree.any { it.isActive } -> SessionBucket.Active
        else -> SessionBucket.Done
    }
}

/** A conversation and the work under it: the last time any of them was active. */
fun treeUpdated(s: Session, children: List<Session> = emptyList()): Instant = (listOf(s) + children).maxOf { it.updatedDate }

/** The mark a collapsed conversation's row shows: waiting, failed, or settled with an unread completion. */
fun treeMark(s: Session, children: List<Session>, unreadIds: Set<String> = emptySet()): TreeMark? {
    val tree = listOf(s) + children
    if (tree.any { it.status == SessionStatus.SESSION_STATUS_WAITING_INPUT || it.isQueuePaused }) return TreeMark.Waiting
    if (tree.any { it.isFailed }) return TreeMark.Failed
    if (unreadIds.isNotEmpty() && tree.none { it.isActive } && tree.any { it.sessionId in unreadIds }) return TreeMark.Unread
    return null
}

/** A conversation with Her is archived with its work, so only once all of it can be. */
fun isTreeArchivable(s: Session, children: List<Session>) = s.isArchivable && children.all { it.isArchivable || it.status == SessionStatus.SESSION_STATUS_ARCHIVED }

/** The work a conversation's row shows, and how much stays behind "Show more". */
fun sliceChildren(children: List<Session>, expanded: Boolean, selectedId: String? = null): SectionSlice {
    if (expanded || children.size <= CHILDREN_INITIAL_LIMIT) return SectionSlice(children, 0)
    val keep = children.filter { it.sessionId == selectedId || it.needsAttention || it.isActive }.map { it.sessionId }.toMutableSet()
    for (c in children) {
        if (keep.size >= CHILDREN_INITIAL_LIMIT) break
        keep += c.sessionId
    }
    val visible = children.filter { it.sessionId in keep }
    return SectionSlice(visible, children.size - visible.size)
}

/** Pinned, a state or a day: what a section is called when the list groups by status or date. */
enum class SessionBucket(val raw: String) {
    Pinned("pinned"), Attention("attention"), Active("active"), Done("done"), Today("today"), Yesterday("yesterday"),
    Week("week"), Earlier("earlier"), Archived("archived");

    val title: String
        get() = when (this) {
            Pinned -> L("Pinned")
            Attention -> L("Needs You")
            Active -> L("In Progress")
            Done -> L("Done")
            Today -> L("Today")
            Yesterday -> L("Yesterday")
            Week -> L("Earlier This Week")
            Earlier -> L("Earlier")
            Archived -> L("Archived")
        }

    companion object { fun of(raw: String) = entries.firstOrNull { it.raw == raw } }
}

/** Needs the owner, runs, or is done. */
fun statusOf(s: Session) = if (s.needsAttention) SessionBucket.Attention else if (s.isActive) SessionBucket.Active else SessionBucket.Done

/** When a session's current state began, for activity sorting without intra-turn heartbeat jitter. */
fun activityDate(s: Session): Instant = if (s.isActive && !s.needsAttention) (s.turnStartedDate ?: s.createdDate) else s.updatedDate

/** Places movedId at insertion slot (0..currentIds.size) among currentIds. */
fun reorderIds(currentIds: List<String>, movedId: String, slot: Int): List<String> {
    val orig = currentIds.indexOf(movedId)
    val without = currentIds.filter { it != movedId }.toMutableList()
    val idx = if (orig >= 0 && orig < slot) slot - 1 else slot
    without.add(maxOf(0, minOf(without.size, idx)), movedId)
    return without
}

/** The day it was last active; "week" is the six days before today, not the calendar week. */
fun dayOf(s: Session, now: Instant, at: Instant? = null, zone: ZoneId = ZoneId.systemDefault()): SessionBucket {
    val d = at ?: s.updatedDate
    return when {
        sameDay(d, now, zone) -> SessionBucket.Today
        isYesterday(d, now, zone) -> SessionBucket.Yesterday
        withinWeek(d, now, zone) -> SessionBucket.Week
        else -> SessionBucket.Earlier
    }
}

/** A filter by grant (its client id), project, coding agent or machine (empty matches all), and whether archived show. */
data class SessionFilter(val grant: String = "", val project: String = "", val agent: String = "", val machine: String = "", val archived: Boolean = false) {
    val narrowed get() = grant.isNotEmpty() || project.isNotEmpty() || agent.isNotEmpty() || machine.isNotEmpty()
    val any get() = narrowed || archived

    fun matches(s: Session) = (grant.isEmpty() || s.createdBy == grant) && (project.isEmpty() || s.projectId == project) &&
        (agent.isEmpty() || s.agent == agent) && (machine.isEmpty() || s.machineId == machine)
}

data class SessionSection(
    /** The grouping, or null for the pinned and archived sessions' own sections. */
    val grouping: SessionGrouping?,
    /** A state or a day (a SessionBucket's raw value), a project, a coding agent, or a machine id. */
    val key: String,
    val sessions: List<Session>,
) {
    val id get() = "${grouping?.raw ?: key}:$key"
}

/** What a section header's ＋ button pre-selects for a new session. */
data class SectionNewTarget(
    val machineId: String = "",
    val preferredMachineId: String = "",
    val projectId: String = "",
    val fallbackProjectId: String = "",
    val agentId: String = "",
)

fun sectionNewTarget(section: SessionSection, machineFilter: String? = null, projectMachines: Map<String, String> = emptyMap(),
    projects: List<Local.Project> = emptyList(), machines: List<Local.Machine> = emptyList()): SectionNewTarget? {
    val filterMid = machineFilter.orEmpty()
    fun latestCoding() = section.sessions.filter { !it.isHerConversation }.maxByOrNull { it.updatedDate }
    return when (section.grouping) {
        SessionGrouping.Project -> {
            if (section.key == HER_SECTION) return SectionNewTarget(preferredMachineId = filterMid, agentId = HER_AGENT)
            val latest = latestCoding()
            val remembered = projectMachines[section.key].orEmpty()
            val machineValid = machines.isEmpty() || machines.any { it.machineId == remembered }
            val onRemembered = remembered.isNotEmpty() && machineValid &&
                (section.key == SCRATCH_PROJECT || projects.any { it.machineId == remembered && it.projectId == section.key })
            val mid = filterMid.ifEmpty { if (onRemembered) remembered else latest?.machineId.orEmpty() }
            SectionNewTarget(machineId = mid, projectId = section.key)
        }
        SessionGrouping.Machine -> SectionNewTarget(machineId = section.key, fallbackProjectId = latestCoding()?.projectId.orEmpty())
        SessionGrouping.Agent -> {
            if (section.key == HER_AGENT) return SectionNewTarget(preferredMachineId = filterMid, agentId = HER_AGENT)
            val latest = latestCoding()
            SectionNewTarget(machineId = filterMid, preferredMachineId = if (filterMid.isEmpty()) latest?.machineId.orEmpty() else "",
                fallbackProjectId = latest?.projectId.orEmpty(), agentId = section.key)
        }
        else -> null
    }
}

private fun sortWithManualOrder(list: List<Session>, timeOf: (Session) -> Instant, newestFirst: Boolean, manualOrder: List<String> = emptyList(),
    manualApplies: (Session) -> Boolean = { true }): List<Session> {
    fun cmp(a: Instant, b: Instant) = if (newestFirst) b.compareTo(a) else a.compareTo(b)
    if (manualOrder.isEmpty()) return list.sortedWith { a, b -> cmp(timeOf(a), timeOf(b)) }
    val present = HashMap<String, Session>()
    for (s in list) if (manualApplies(s)) present[s.sessionId] = s
    val ordered = manualOrder.filter { present[it] != null }
    if (ordered.isEmpty()) return list.sortedWith { a, b -> cmp(timeOf(a), timeOf(b)) }
    val slotTimes = ordered.map { timeOf(present[it]!!) }.sortedWith { a, b -> cmp(a, b) }
    val assigned = HashMap<String, Pair<Instant, Int>>()
    ordered.forEachIndexed { rank, id -> assigned[id] = slotTimes[rank] to rank }
    return list.sortedWith { a, b ->
        val ma = assigned[a.sessionId]
        val mb = assigned[b.sessionId]
        val ta = ma?.first ?: timeOf(a)
        val tb = mb?.first ?: timeOf(b)
        when {
            ta != tb -> cmp(ta, tb)
            ma != null && mb != null -> ma.second.compareTo(mb.second)
            ma != null || mb != null -> if ((ma != null) == newestFirst) -1 else 1
            else -> 0
        }
    }
}

/** A session's non-pinned section key ("group:bucket") in the given view. */
fun naturalSectionKey(view: SessionListLayout, s: Session, now: Instant, children: List<Session> = emptyList(), zone: ZoneId = ZoneId.systemDefault()): String {
    val k = when (view.group) {
        SessionGrouping.Status -> treeStatus(s, children).raw
        SessionGrouping.Date -> dayOf(s, now, treeUpdated(s, children), zone).raw
        SessionGrouping.Project -> if (s.isHerConversation) HER_SECTION else s.projectId
        SessionGrouping.Agent -> s.agent
        SessionGrouping.Machine -> s.machineId
    }
    return "${view.group.raw}:$k"
}

/**
 * The list as the view lays it out. Pinned sessions sit in their own section at the top; by status, active sessions sort
 * by creation time (plus any manual drag order), elsewhere by when their turn started, so concurrent tool heartbeats
 * never jump rows, while sessions needing attention or done sort by when they settled. alwaysActive keeps the running
 * section, empty, while nothing runs.
 */
fun sessionSections(sessions: List<Session>, view: SessionListLayout, archived: Boolean, now: Instant, machines: List<String> = emptyList(),
    includeEmptyMachines: Boolean = false, alwaysActive: Boolean = false, pinnedOrder: List<String> = emptyList(),
    activeOrder: List<String> = emptyList(), sectionOrder: Map<String, List<String>> = emptyMap(),
    zone: ZoneId = ZoneId.systemDefault()): List<SessionSection> {
    val by = LinkedHashMap<String, MutableList<Session>>()
    val pinned = mutableListOf<Session>()
    val gone = mutableListOf<Session>()
    val allChildren = herChildren(sessions)
    val children = if (view.nest) allChildren else emptyMap()
    val nested = children.values.flatten().map { it.sessionId }.toSet()
    fun kidsOf(s: Session) = allChildren[s.sessionId] ?: emptyList()
    for (s in sessions) {
        if (s.status == SessionStatus.SESSION_STATUS_ARCHIVED) {
            if (archived) gone += s
            continue
        }
        if (s.sessionId in nested) continue
        if (s.pinned) {
            pinned += s
            continue
        }
        val k = when (view.group) {
            SessionGrouping.Status -> treeStatus(s, kidsOf(s)).raw
            SessionGrouping.Date -> dayOf(s, now, treeUpdated(s, kidsOf(s)), zone).raw
            SessionGrouping.Project -> if (s.isHerConversation) HER_SECTION else s.projectId
            SessionGrouping.Agent -> s.agent
            SessionGrouping.Machine -> s.machineId
        }
        by.getOrPut(k) { mutableListOf() } += s
    }
    val keys = by.keys.toMutableList()
    if (view.group == SessionGrouping.Machine && includeEmptyMachines) for (m in machines) if (by[m] == null) keys += m
    fun timeFor(s: Session): Instant {
        if (view.sort == SessionSort.Created) return s.createdDate
        val kids = kidsOf(s)
        // A conversation with work under it moves with its latest activity, whatever is running.
        if (kids.isNotEmpty()) return treeUpdated(s, kids)
        if (view.sort == SessionSort.Updated || view.group != SessionGrouping.Status) return activityDate(s)
        return if (s.isActive && !s.needsAttention) s.createdDate else s.updatedDate
    }
    // Sorted by last activity, the projects follow their latest session; else they stay by name.
    fun compareProjects(a: String, b: String): Int {
        if ((a == HER_SECTION) != (b == HER_SECTION)) return if (a == HER_SECTION) -1 else 1
        if (view.sort == SessionSort.Updated) {
            val c = by.getValue(a).maxOf(::timeFor).compareTo(by.getValue(b).maxOf(::timeFor))
            if (c != 0) return if (view.newestFirst) -c else c
        }
        return localizedStandardCompare(a, b)
    }
    val days = listOf(SessionBucket.Today, SessionBucket.Yesterday, SessionBucket.Week, SessionBucket.Earlier)
    val order: List<String> = when (view.group) {
        SessionGrouping.Status -> listOf(SessionBucket.Attention, SessionBucket.Active, SessionBucket.Done).map { it.raw }
        SessionGrouping.Date -> (if (view.newestFirst) days else days.reversed()).map { it.raw }
        SessionGrouping.Project -> keys.sortedWith(::compareProjects)
        SessionGrouping.Agent -> keys.sortedWith { a, b -> if ((a == HER_AGENT) != (b == HER_AGENT)) (if (a == HER_AGENT) -1 else 1) else localizedStandardCompare(agentTitle(a), agentTitle(b)) }
        SessionGrouping.Machine -> keys.sortedWith(compareBy<String> { machines.indexOf(it).let { i -> if (i < 0) Int.MAX_VALUE else i } }.thenBy { it })
    }
    fun sorted(list: List<Session>, secId: String? = null, isActiveBucket: Boolean = false): List<Session> {
        val secManual = secId?.let { sectionOrder[it] }
        if (!secManual.isNullOrEmpty()) return sortWithManualOrder(list, ::timeFor, view.newestFirst, secManual)
        return sortWithManualOrder(list, ::timeFor, view.newestFirst, activeOrder) { isActiveBucket || treeStatus(it, kidsOf(it)) == SessionBucket.Active }
    }
    val active = SessionBucket.Active.raw
    val keep = alwaysActive && view.group == SessionGrouping.Status && (by.isNotEmpty() || pinned.isNotEmpty())
    val out = mutableListOf<SessionSection>()
    if (pinned.isNotEmpty()) {
        val pinTime: (Session) -> Instant = { if (view.sort == SessionSort.Updated) activityDate(it) else it.createdDate }
        val pinManual = sectionOrder["pinned:pinned"] ?: pinnedOrder
        out += SessionSection(null, SessionBucket.Pinned.raw, sortWithManualOrder(pinned, pinTime, view.newestFirst, pinManual))
    }
    for (k in order) {
        val secId = "${view.group.raw}:$k"
        val list = by[k]
        when {
            list != null -> out += SessionSection(view.group, k, sorted(list, secId, view.group == SessionGrouping.Status && k == active))
            keep && k == active -> out += SessionSection(SessionGrouping.Status, k, emptyList())
            view.group == SessionGrouping.Machine && includeEmptyMachines -> out += SessionSection(SessionGrouping.Machine, k, emptyList())
        }
    }
    if (gone.isNotEmpty()) out += SessionSection(null, SessionBucket.Archived.raw, sorted(gone))
    return out
}

const val SECTION_INITIAL_LIMIT = 5
const val SECTION_EXPAND_STEP = 10

fun isCappedGrouping(grouping: SessionGrouping?) = grouping == SessionGrouping.Project || grouping == SessionGrouping.Agent || grouping == SessionGrouping.Machine

data class SectionSlice(val visible: List<Session>, val hiddenCount: Int)

/**
 * The rows a section shows at once, and how many stay folded behind "Show more". Only entity sections fold, past
 * limit, unless folding would hide at most one row; anything active, waiting, failed or selected stays in view.
 */
fun sliceSectionSessions(sessions: List<Session>, grouping: SessionGrouping?, limit: Int = SECTION_INITIAL_LIMIT, selectedId: String? = null,
    trees: Map<String, List<Session>> = emptyMap()): SectionSlice {
    val cap = maxOf(0, limit)
    if (!isCappedGrouping(grouping) || sessions.size <= cap + 1) return SectionSlice(sessions, 0)
    val head = sessions.take(cap)
    val pinned = sessions.drop(cap).filter { it.sessionId == selectedId || treeStatus(it, trees[it.sessionId] ?: emptyList()) != SessionBucket.Done }
    val hidden = sessions.size - head.size - pinned.size
    if (hidden <= 1) return SectionSlice(sessions, 0)
    return SectionSlice(head + pinned, hidden)
}

/** Sessions matching a search, those needing the owner first, then running ones, then by when they last changed. */
fun searchSessions(sessions: List<Session>, query: String, filter: SessionFilter, text: (Session) -> String): List<Session> {
    val q = query.trim().lowercase()
    val kids = herChildren(sessions)
    fun rank(s: Session) = when (treeStatus(s, kids[s.sessionId] ?: emptyList())) {
        SessionBucket.Attention -> 0
        SessionBucket.Active -> 1
        else -> 2
    }
    return sessions.filter { (filter.archived || it.status != SessionStatus.SESSION_STATUS_ARCHIVED) && filter.matches(it) && (q.isEmpty() || q in text(it).lowercase()) }
        .sortedWith(compareBy<Session> { rank(it) }.thenByDescending { it.updatedDate })
}

/** The range the overview counts work over: today by hour, or the last 7 or 30 days, today included, by day. */
enum class WorkPeriod(val raw: String) {
    Today("today"), Week("week"), Month("month");

    val days get() = when (this) { Today -> 1; Week -> 7; Month -> 30 }
    val hourly get() = this == Today

    /** Its first day, at midnight, for now. */
    fun firstDay(now: Instant, zone: ZoneId = ZoneId.systemDefault()): LocalDate = now.atZone(zone).toLocalDate().minusDays((days - 1).toLong())

    /** The QueryWork question for now: grouped by who and which coding agent. */
    fun request(now: Instant, zone: ZoneId = ZoneId.systemDefault()): Local.QueryWorkRequest = Local.QueryWorkRequest.newBuilder()
        .setTimeZone(zone.id).setFirstDay(firstDay(now, zone).format(DateTimeFormatter.ISO_LOCAL_DATE)).setDays(days)
        .setBucket(if (hourly) Local.WorkBucket.WORK_BUCKET_HOUR else Local.WorkBucket.WORK_BUCKET_DAY)
        .addGroupBy(Local.WorkDimension.WORK_DIMENSION_CLIENT).addGroupBy(Local.WorkDimension.WORK_DIMENSION_AGENT).build()

    companion object { fun of(raw: String) = entries.firstOrNull { it.raw == raw } }
}

/**
 * Work over a range as the counts say (QueryWork): the sessions at work in each hour or day, in all and by coding agent;
 * the range's sessions and those now done, its turns and tokens; and, for each client and agent, its sessions and turns.
 */
class RangeWork(val period: WorkPeriod, val firstDay: String, r: Local.QueryWorkResponse) {
    /** The work of one client with one coding agent. */
    data class Pair(val client: String, val agent: String, var sessions: Int, var turns: Int, var tokens: Long)

    val buckets: List<Int>
    val byAgent: Map<String, List<Int>>
    val sessions: Int
    val done: Int
    val turns: Int
    val tokens: Long
    val pairs: List<Pair>
    /** The machines counted, and how current each one's counts are. */
    val sources: List<Local.WorkSource> = r.sourcesList

    init {
        val count = maxOf(if (period.hourly) 24 else period.days, (r.sessionsList.maxOfOrNull { it.bucket } ?: -1) + 1)
        val all = IntArray(count)
        val by = LinkedHashMap<String, IntArray>()
        for (x in r.sessionsList) {
            all[x.bucket] += x.sessions
            by.getOrPut(x.group.agent) { IntArray(count) }[x.bucket] += x.sessions
        }
        buckets = all.toList()
        byAgent = by.mapValues { it.value.toList() }
        sessions = r.rangeSessionsList.sumOf { it.sessions }
        done = r.rangeSessionsList.sumOf { it.done }
        turns = r.rangeTurnsList.sumOf { it.turns }
        tokens = r.rangeTurnsList.sumOf { it.inputTokens + it.outputTokens }
        val merged = mutableListOf<Pair>()
        fun pair(g: Local.WorkGroup): Int {
            val i = merged.indexOfFirst { it.client == g.client && it.agent == g.agent }
            if (i >= 0) return i
            merged += Pair(g.client, g.agent, 0, 0, 0)
            return merged.size - 1
        }
        for (x in r.rangeSessionsList) merged[pair(x.group)].sessions += x.sessions
        for (x in r.rangeTurnsList) {
            val i = pair(x.group)
            merged[i].turns += x.turns
            merged[i].tokens += x.inputTokens + x.outputTokens
        }
        pairs = merged
    }

    fun turns(agent: String) = pairs.filter { it.agent == agent }.sumOf { it.turns }
    fun sessions(agent: String) = pairs.filter { it.agent == agent }.sumOf { it.sessions }
}

/**
 * The work of a range as a flow from the clients that asked for it to the coding agents that did it, by turns: the
 * busiest few on each side, the rest together as one ("" names it). Work without an agent is left out.
 */
class WorkFlow(pairs: List<RangeWork.Pair>, keep: Int = 3) {
    data class Node(val id: String, val turns: Int, val count: Int = 1)
    data class Band(val client: String, val agent: String, var turns: Int, var tokens: Long = 0)

    val clients: List<Node>
    val agents: List<Node>
    val bands: List<Band>

    init {
        val known = pairs.filter { it.agent.isNotEmpty() }
        fun side(key: (RangeWork.Pair) -> String): kotlin.Pair<List<Node>, Set<String>> {
            val turns = HashMap<String, Int>()
            val sessions = HashMap<String, Int>()
            for (p in known) {
                turns[key(p)] = (turns[key(p)] ?: 0) + p.turns
                sessions[key(p)] = (sessions[key(p)] ?: 0) + p.sessions
            }
            val order = turns.keys.sortedWith(compareByDescending<String> { turns[it]!! }.thenByDescending { sessions[it]!! }.thenBy { it })
            val shown = if (order.size > keep) order.take(keep - 1) else order
            val nodes = shown.map { Node(it, turns[it]!!) }.toMutableList()
            val rest = order.drop(shown.size)
            if (rest.isNotEmpty()) nodes += Node("", rest.sumOf { turns[it]!! }, rest.size)
            return nodes to shown.toSet()
        }
        val c = side { it.client }
        val a = side { it.agent }
        clients = c.first
        agents = a.first
        val merged = mutableListOf<Band>()
        for (p in known) {
            val b = Band(if (p.client in c.second) p.client else "", if (p.agent in a.second) p.agent else "", p.turns, p.tokens)
            val i = merged.indexOfFirst { it.client == b.client && it.agent == b.agent }
            if (i >= 0) {
                merged[i].turns += b.turns
                merged[i].tokens += b.tokens
            } else merged += b
        }
        bands = merged
    }
}

// Calendar

fun sameDay(a: Instant, b: Instant, zone: ZoneId = ZoneId.systemDefault()) = a.atZone(zone).toLocalDate() == b.atZone(zone).toLocalDate()

fun isYesterday(d: Instant, now: Instant, zone: ZoneId = ZoneId.systemDefault()) = d.atZone(zone).toLocalDate() == now.atZone(zone).toLocalDate().minusDays(1)

/** On or after the start of the day six days before now's. */
fun withinWeek(d: Instant, now: Instant, zone: ZoneId = ZoneId.systemDefault()) =
    !d.isBefore(now.atZone(zone).toLocalDate().minusDays(6).atStartOfDay(zone).toInstant())
