package io.hermesh.sessions

import io.hermesh.kit.localizedStandardCompare
import java.time.Instant

// A port of HermeshSessions/EnvironmentOrder.swift.

/**
 * Coarse availability tier for ordering environment pills: responsive online environments first, slow, connecting,
 * paused, unreachable, and offline environments progressively toward the end. Declared in rank order.
 */
enum class EnvironmentSortTier {
    /** Online and responsive (green indicator). */
    Online,

    /** Online with elevated tunnel latency (orange indicator). */
    Slow,

    /** Connecting, reconnecting, or syncing (pulsing orange indicator). */
    Connecting,

    /** Online, paused from accepting new tasks (orange indicator). */
    Paused,

    /** Online on relay, tunnel unreachable / not responding (red indicator). */
    Unreachable,

    /** Offline (hollow gray indicator, dashed capsule). */
    Offline,
}

/** Live snapshot of one environment passed to EnvironmentOrderStabilizer. */
data class EnvironmentOrderItem(
    val id: String,
    val name: String,
    val tier: EnvironmentSortTier,
    /** Measured tunnel RTT in milliseconds when online (null for local machines or non-ready tunnels). */
    val rttMs: Long? = null,
)

/** Output of one stabilization pass over the environment list. */
data class EnvironmentOrderResult(
    /** Machine IDs in their committed display order. */
    val orderedIds: List<String>,
    /** Earliest time a pending tier change becomes eligible to commit, or null when settled/frozen. */
    val nextDeadline: Instant?,
    /** Whether the committed ID sequence changed compared to the previous pass. */
    val didReorder: Boolean,
)

/**
 * Anti-jitter order stabilizer for live connection-aware environment strips: coarse tiers with name/ID tie-breaking,
 * dual-threshold RTT hysteresis, asymmetric dwell with burst coalescing, and outage / interaction freezes.
 */
class EnvironmentOrderStabilizer(
    val slowEnterRttMs: Long = 250,
    val slowExitRttMs: Long = 180,
    /** Seconds. */
    val promoteDwell: Double = 1.0,
    val demoteDwell: Double = 2.5,
    val coalesceMinAge: Double = 0.4,
) {
    private data class PendingChange(val tier: EnvironmentSortTier, val since: Instant)

    private var hasSettledConnected = false
    private val committedTiers = HashMap<String, EnvironmentSortTier>()
    private val slowLatched = HashSet<String>()
    private val pending = HashMap<String, PendingChange>()
    private var lastOrderedIds: List<String> = emptyList()

    companion object {
        /** Maps an optional RTT into three hysteresis zones so views can skip reconciliation on noise inside one band. */
        fun rttZone(rttMs: Long?, enter: Long = 250, exit: Long = 180): Int = when {
            rttMs == null -> 0
            rttMs >= enter -> 2
            rttMs > exit -> 1
            else -> 0
        }
    }

    /** Updates internal hysteresis/dwell state and returns the stabilized display order. */
    fun update(items: List<EnvironmentOrderItem>, now: Instant, globalConnectivityDown: Boolean = false, interactionLocked: Boolean = false): EnvironmentOrderResult {
        val validIds = items.map { it.id }.toSet()
        committedTiers.keys.retainAll(validIds)
        slowLatched.retainAll(validIds)
        pending.keys.retainAll(validIds)

        if (globalConnectivityDown) {
            // Freeze committed tiers across phone/relay outages; only seed newly seen machines.
            pending.clear()
            for (item in items) {
                if (committedTiers[item.id] != null) continue
                committedTiers[item.id] = item.tier
                if (item.tier == EnvironmentSortTier.Slow) slowLatched += item.id
            }
            return finalize(items, null)
        }

        val isFirstConnectedSettle = !hasSettledConnected
        if (items.isNotEmpty()) hasSettledConnected = true

        for (item in items) {
            val observed = observedTier(item)
            val committed = committedTiers[item.id]
            if (isFirstConnectedSettle || committed == null) {
                committedTiers[item.id] = observed
                pending.remove(item.id)
                continue
            }
            if (observed == committed) {
                pending.remove(item.id)
            } else if (pending[item.id]?.tier != observed) {
                pending[item.id] = PendingChange(observed, now)
            }
        }

        if (!interactionLocked) {
            val hasRipe = pending.any { (id, change) ->
                val committed = committedTiers[id] ?: return@any false
                now.secondsSince(change.since) >= dwell(committed, change.tier)
            }
            if (hasRipe) {
                val committedIds = mutableListOf<String>()
                for ((id, change) in pending) {
                    val committed = committedTiers[id] ?: continue
                    val age = now.secondsSince(change.since)
                    if (age >= dwell(committed, change.tier) || age >= coalesceMinAge) {
                        committedTiers[id] = change.tier
                        committedIds += id
                    }
                }
                for (id in committedIds) pending.remove(id)
            }
        }

        val nextDeadline = if (interactionLocked) {
            null
        } else {
            pending.mapNotNull { (id, change) ->
                val committed = committedTiers[id] ?: return@mapNotNull null
                change.since.plusNanos((dwell(committed, change.tier) * 1e9).toLong())
            }.minOrNull()
        }
        return finalize(items, nextDeadline)
    }

    private fun observedTier(item: EnvironmentOrderItem): EnvironmentSortTier {
        if (item.tier != EnvironmentSortTier.Online && item.tier != EnvironmentSortTier.Slow) {
            slowLatched -= item.id
            return item.tier
        }
        val rtt = item.rttMs
        val isSlow = when {
            item.tier == EnvironmentSortTier.Slow -> true
            rtt != null -> if (item.id in slowLatched) rtt > slowExitRttMs else rtt >= slowEnterRttMs
            else -> false
        }
        return if (isSlow) {
            slowLatched += item.id
            EnvironmentSortTier.Slow
        } else {
            slowLatched -= item.id
            EnvironmentSortTier.Online
        }
    }

    private fun dwell(committed: EnvironmentSortTier, observed: EnvironmentSortTier) = if (observed < committed) promoteDwell else demoteDwell

    private fun finalize(items: List<EnvironmentOrderItem>, nextDeadline: Instant?): EnvironmentOrderResult {
        val orderedIds = items.sortedWith { a, b ->
            val ta = committedTiers[a.id] ?: a.tier
            val tb = committedTiers[b.id] ?: b.tier
            if (ta != tb) return@sortedWith ta.compareTo(tb)
            val cmp = localizedStandardCompare(a.name, b.name)
            if (cmp != 0) cmp else a.id.compareTo(b.id)
        }.map { it.id }
        val didReorder = lastOrderedIds.isNotEmpty() && orderedIds != lastOrderedIds
        lastOrderedIds = orderedIds
        return EnvironmentOrderResult(orderedIds, nextDeadline, didReorder)
    }
}
