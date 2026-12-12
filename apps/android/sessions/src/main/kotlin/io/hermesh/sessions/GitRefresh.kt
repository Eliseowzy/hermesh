package io.hermesh.sessions

import hermesh.session.v1.SessionOuterClass.GitState
import hermesh.session.v1.SessionOuterClass.PullRequestState
import hermesh.session.v1.SessionOuterClass.SessionStatus
import kotlinx.coroutines.CompletableDeferred
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Job
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch
import java.time.Instant

// Which sessions' Git and pull request state to refresh, and when. A port of HermeshSessions/GitRefresh.swift.

const val GIT_REFRESH_BUDGET = 20
const val GIT_REFRESH_INSPECT_COOLDOWN = 5.0
const val GIT_REFRESH_SWEEP_THROTTLE = 1.5
const val GIT_REFRESH_COALESCE_MILLIS = 80L
const val GIT_REFRESH_REMOTE_RECENCY = 7 * 86_400.0
const val GIT_REFRESH_LOCAL_RECENCY = 48 * 3_600.0

/** Seconds from earlier to this instant (negative when earlier is later). */
fun Instant.secondsSince(earlier: Instant): Double = (epochSecond - earlier.epochSecond) + (nano - earlier.nano) / 1e9

/**
 * Whether this settled session is in a non-terminal Git/PR state whose delivery status can still advance externally.
 * Her conversations, projectless non-PR sessions, clean Q&A sessions, and merged/closed PRs are terminal and excluded.
 */
val Session.needsGitRefresh: Boolean
    get() {
        if (isHerConversation) return false
        if (isActive || status == SessionStatus.SESSION_STATUS_WAITING_INPUT || status == SessionStatus.SESSION_STATUS_ARCHIVED ||
            status == SessionStatus.SESSION_STATUS_UNSPECIFIED
        ) return false
        val hasGs = hasGitStatus()
        val prNum = if (hasGs) gitStatus.prNumber else 0
        val hasPr = prNum > 0 || (hasGs && gitStatus.prUrl.isNotEmpty())
        if (projectId.isEmpty() && !hasPr) return false
        val st = if (hasGs) gitStatus.state else GitState.GIT_STATE_UNSPECIFIED
        if (st == GitState.GIT_STATE_DIRTY || st == GitState.GIT_STATE_UNPUSHED) return true
        val prSt = if (hasGs) gitStatus.prState else PullRequestState.PULL_REQUEST_STATE_UNSPECIFIED
        if (prSt == PullRequestState.PULL_REQUEST_STATE_MERGED || prSt == PullRequestState.PULL_REQUEST_STATE_CLOSED) return false
        if (prSt == PullRequestState.PULL_REQUEST_STATE_OPEN || prSt == PullRequestState.PULL_REQUEST_STATE_DRAFT || hasPr) return true
        return st == GitState.GIT_STATE_UNSPECIFIED || st == GitState.GIT_STATE_PUSHED
    }

/** Whether the session's next expected transition can happen on a remote host (a pushed branch, or an open/draft PR). */
val Session.isRemotePendingGit: Boolean
    get() {
        val hasGs = hasGitStatus()
        val st = if (hasGs) gitStatus.state else GitState.GIT_STATE_UNSPECIFIED
        if (st == GitState.GIT_STATE_DIRTY || st == GitState.GIT_STATE_UNPUSHED) return false
        val prSt = if (hasGs) gitStatus.prState else PullRequestState.PULL_REQUEST_STATE_UNSPECIFIED
        if (prSt == PullRequestState.PULL_REQUEST_STATE_MERGED || prSt == PullRequestState.PULL_REQUEST_STATE_CLOSED) return false
        val hasPr = hasGs && (gitStatus.prNumber > 0 || gitStatus.prUrl.isNotEmpty())
        return prSt == PullRequestState.PULL_REQUEST_STATE_OPEN || prSt == PullRequestState.PULL_REQUEST_STATE_DRAFT || hasPr ||
            st == GitState.GIT_STATE_PUSHED
    }

/**
 * Selects up to limit non-terminal sessions for Git/PR refresh by attention and recency tiers (as @hermesh/core's
 * selectGitRefreshBatch): 0 focused, 1 visible with a PR or pushed branch, 2 visible local state, 3 off-screen remote
 * pending within 7 days, 4 off-screen local within 48 hours. Newest first within a tier.
 */
fun selectGitRefreshBatch(
    sessions: List<Session>,
    selectedId: String? = null,
    focusedIds: Set<String> = emptySet(),
    visibleIds: Set<String> = emptySet(),
    unreachable: Set<String> = emptySet(),
    machineIds: Set<String>? = null,
    refreshedAt: Map<String, Instant> = emptyMap(),
    cooldown: Double = GIT_REFRESH_INSPECT_COOLDOWN,
    now: Instant = Instant.now(),
    applyRecency: Boolean = false,
    force: Boolean = false,
    limit: Int = GIT_REFRESH_BUDGET,
): List<String> {
    if (limit <= 0 || sessions.isEmpty()) return emptyList()
    val focused = focusedIds.toMutableSet()
    if (!selectedId.isNullOrEmpty()) focused += selectedId

    data class Candidate(val id: String, val tier: Int, val isPrimarySelected: Boolean, val updated: Instant, val index: Int)

    val candidates = mutableListOf<Candidate>()
    val seen = mutableSetOf<String>()
    for ((idx, s) in sessions.withIndex()) {
        val id = s.sessionId
        if (id.isEmpty() || !seen.add(id)) continue
        if (s.machineId in unreachable) continue
        if (!machineIds.isNullOrEmpty() && s.machineId !in machineIds) continue
        if (!s.needsGitRefresh) continue
        if (!force) refreshedAt[id]?.let { if (now.secondsSince(it) < cooldown) continue }
        val updated = s.updatedDate
        val age = maxOf(0.0, now.secondsSince(updated))
        val isFocused = id in focused
        if (!isFocused && s.needsAttention) continue
        val isVisible = id in visibleIds
        val remotePending = s.isRemotePendingGit
        val tier = when {
            isFocused -> 0
            isVisible && remotePending -> 1
            isVisible -> if (applyRecency && age > GIT_REFRESH_REMOTE_RECENCY) continue else 2
            remotePending -> if (applyRecency && age > GIT_REFRESH_REMOTE_RECENCY) continue else 3
            else -> if (applyRecency && age > GIT_REFRESH_LOCAL_RECENCY) continue else 4
        }
        candidates += Candidate(id, tier, id == selectedId, updated, idx)
    }
    return candidates.sortedWith(
        compareBy<Candidate> { it.tier }.thenBy { !it.isPrimarySelected }.thenByDescending { it.updated }.thenBy { it.index },
    ).take(limit).map { it.id }
}

data class GitRefreshSnapshot(
    val ready: Boolean,
    val sessions: List<Session>,
    val selectedId: String? = null,
    val visibleIds: Set<String> = emptySet(),
    val unreachable: Set<String> = emptySet(),
)

data class GitRefreshRequestParams(val sessionIds: List<String>, val syncRemote: Boolean, val force: Boolean)

/**
 * Priority + budget Git refresh scheduler, as @hermesh/core's createGitRefreshScheduler: coalesces bursts, queues work
 * arriving while an RPC is in flight, dispatches inspections (syncRemote) ahead of sweeps, and rolls back cooldowns
 * when the RPC fails or skips a session. Every call must come on scope's one thread (the main thread in the app).
 */
class GitRefreshScheduler(
    private val scope: CoroutineScope,
    private val budget: Int = GIT_REFRESH_BUDGET,
    private val inspectCooldown: Double = GIT_REFRESH_INSPECT_COOLDOWN,
    private val sweepThrottle: Double = GIT_REFRESH_SWEEP_THROTTLE,
    private val coalesceMillis: Long = GIT_REFRESH_COALESCE_MILLIS,
    private val nowFn: () -> Instant = Instant::now,
    private val getSnapshot: () -> GitRefreshSnapshot,
    private val runRpc: suspend (GitRefreshRequestParams) -> List<String>,
) {
    private val refreshedAt = mutableMapOf<String, Instant>()
    private val pendingInspect = linkedSetOf<String>()
    private val pendingMachines = mutableSetOf<String>()
    private var pendingFullSweep = false
    private var pendingForce = false
    private var pendingResetCooldown = false
    private var lastFocusSweep: Instant = distantPast

    private var timerJob: Job? = null
    private var inFlight = false
    private var disposed = false
    private val drainWaiters = mutableListOf<CompletableDeferred<Unit>>()

    private val hasPendingWork get() = pendingInspect.isNotEmpty() || pendingFullSweep || pendingMachines.isNotEmpty()

    private fun releaseWaiters() {
        val waiters = drainWaiters.toList()
        drainWaiters.clear()
        waiters.forEach { it.complete(Unit) }
    }

    private fun resolveIdle() {
        if (inFlight || timerJob != null || hasPendingWork) return
        releaseWaiters()
    }

    private suspend fun waitForDrain() {
        if (disposed || (!inFlight && timerJob == null && !hasPendingWork)) return
        val w = CompletableDeferred<Unit>()
        drainWaiters += w
        w.await()
    }

    private fun scheduleFlush(immediate: Boolean) {
        if (disposed || inFlight) return
        if (immediate) {
            timerJob?.cancel()
            timerJob = null
            scope.launch { flush() }
            return
        }
        if (timerJob != null) return
        timerJob = scope.launch {
            delay(coalesceMillis)
            timerJob = null
            flush()
        }
    }

    private suspend fun flush() {
        if (disposed || inFlight) return
        val snap = getSnapshot()
        if (!snap.ready) {
            releaseWaiters()
            return
        }
        val now = nowFn()
        if (pendingResetCooldown) {
            pendingResetCooldown = false
            refreshedAt.clear()
        }

        // 1. Direct-attention inspections first (syncRemote), unless force merges everything into the sweep.
        if (pendingInspect.isNotEmpty() && !pendingForce) {
            val requested = pendingInspect.toList()
            pendingInspect.clear()
            val byId = snap.sessions.associateBy { it.sessionId }
            val ids = mutableListOf<String>()
            for (id in requested) {
                val s = byId[id] ?: continue
                if (s.machineId in snap.unreachable) continue
                if (!s.needsGitRefresh) continue
                refreshedAt[id]?.let { if (now.secondsSince(it) < inspectCooldown) continue }
                ids += id
                if (ids.size >= budget) break
            }
            if (ids.isNotEmpty()) {
                executeRpc(ids, syncRemote = true, force = false, start = now)
                if (!disposed && hasPendingWork) scheduleFlush(immediate = true) else resolveIdle()
                return
            }
        }

        // 2. The pending sweep (and any force-combined inspect ids).
        if (!pendingFullSweep && pendingMachines.isEmpty() && pendingInspect.isEmpty()) {
            resolveIdle()
            return
        }
        val force = pendingForce
        val machineFilter = if (pendingFullSweep || pendingMachines.isEmpty()) null else pendingMachines.toSet()
        val focusedIds = pendingInspect.toSet()
        pendingInspect.clear()
        pendingMachines.clear()
        pendingFullSweep = false
        pendingForce = false

        val ids = selectGitRefreshBatch(
            snap.sessions, selectedId = snap.selectedId, focusedIds = focusedIds, visibleIds = snap.visibleIds,
            unreachable = snap.unreachable, machineIds = machineFilter, refreshedAt = refreshedAt, cooldown = inspectCooldown,
            now = now, applyRecency = true, force = force, limit = budget,
        )
        if (ids.isNotEmpty()) executeRpc(ids, syncRemote = force, force = force, start = now)
        if (!disposed && hasPendingWork) scheduleFlush(immediate = true) else resolveIdle()
    }

    private suspend fun executeRpc(ids: List<String>, syncRemote: Boolean, force: Boolean, start: Instant) {
        inFlight = true
        val prev = ids.associateWith { refreshedAt[it] }
        ids.forEach { refreshedAt[it] = start }
        try {
            val returned = runRpc(GitRefreshRequestParams(ids, syncRemote, force)).toSet()
            for (id in ids) if (id !in returned) restore(id, prev[id])
        } catch (e: kotlinx.coroutines.CancellationException) {
            throw e
        } catch (_: Exception) {
            prev.forEach { (id, p) -> restore(id, p) }
        } finally {
            inFlight = false
        }
    }

    private fun restore(id: String, prev: Instant?) {
        if (prev != null) refreshedAt[id] = prev else refreshedAt.remove(id)
    }

    suspend fun inspect(ids: List<String>, force: Boolean = false) {
        if (disposed) return
        var added = false
        for (id in ids) if (id.isNotEmpty()) {
            pendingInspect += id
            added = true
        }
        if (!added) return
        if (force) pendingForce = true
        scheduleFlush(immediate = force)
        waitForDrain()
    }

    suspend fun sweep(machineId: String? = null, force: Boolean = false, resetCooldown: Boolean = false) {
        if (disposed) return
        val now = nowFn()
        if (resetCooldown && !force) {
            if (now.secondsSince(lastFocusSweep) < sweepThrottle) {
                waitForDrain()
                return
            }
            lastFocusSweep = now
        }
        if (resetCooldown || force) pendingResetCooldown = true
        if (force) pendingForce = true
        if (!machineId.isNullOrEmpty()) pendingMachines += machineId else pendingFullSweep = true
        scheduleFlush(immediate = force)
        waitForDrain()
    }

    fun dispose() {
        disposed = true
        timerJob?.cancel()
        timerJob = null
        pendingInspect.clear()
        pendingMachines.clear()
        pendingFullSweep = false
        releaseWaiters()
    }
}
