package io.hermesh.android

import android.util.Base64
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import hermesh.local.v1.Local
import io.hermesh.sessions.AgentLimitsCard
import io.hermesh.sessions.UsageFilter
import io.hermesh.sessions.UsageGroup
import io.hermesh.sessions.WorkPeriod
import io.hermesh.sessions.usageMenusRequest
import io.hermesh.sessions.usagePageRequest
import io.hermesh.sessions.usageWeeksRequest
import kotlinx.coroutines.currentCoroutineContext
import kotlinx.coroutines.isActive
import kotlinx.serialization.json.Json
import java.time.Instant

/**
 * Which of the overview's views shows (Live, Usage, Limits), and what Usage asks for (docs/overview-usage.md §6.7): the
 * range and the filter, and the answers to their three questions by question, so going back to a state shows its last
 * answer at once and the new one replaces it. Asked only while Usage shows, and again when the counts move.
 */
class StatsModel(private val isDemo: Boolean) {
    enum class Segment { LIVE, USAGE, LIMITS }

    var segment by mutableStateOf(Segment.LIVE)

    private var _period by mutableStateOf(if (isDemo) WorkPeriod.Week else AppPrefs.string("workPeriod")?.let(WorkPeriod::of) ?: WorkPeriod.Week)
    var period: WorkPeriod
        get() = _period
        set(v) {
            _period = v
            if (!isDemo) AppPrefs.set("workPeriod", v.raw)
        }
    var filter by mutableStateOf(UsageFilter())

    /** What the bars are in parts of (§6.9): the agents to start with. */
    var group by mutableStateOf(UsageGroup.Agent)

    /** Low-limit windows already seen by the owner, mapped to the epoch seconds when each resets. */
    var seenLowLimits by mutableStateOf<Map<String, Double>>(
        if (isDemo) emptyMap() else AppPrefs.string(SEEN_LIMITS_KEY)?.let { runCatching { Json.decodeFromString<Map<String, Double>>(it) }.getOrNull() } ?: emptyMap(),
    )
        private set
    var answers by mutableStateOf<Map<String, Local.QueryWorkResponse>>(emptyMap())
        private set

    /** The page's last answer shown, while a new state's is asked. */
    var lastPage by mutableStateOf<Local.QueryWorkResponse?>(null)
        private set
    private val asked = mutableListOf<String>()
    var shown = false

    fun markLowLimitsSeen(cards: List<AgentLimitsCard>, now: Instant) {
        val next = io.hermesh.sessions.markLowLimitsSeen(cards, seenLowLimits, now)
        if (next == seenLowLimits) return
        seenLowLimits = next
        if (!isDemo) AppPrefs.set(SEEN_LIMITS_KEY, Json.encodeToString(next))
    }

    fun pageRequest(now: Instant) = usagePageRequest(period, filter, group, now)
    fun menusRequest(now: Instant) = usageMenusRequest(period, now)
    fun weeksRequest(now: Instant) = usageWeeksRequest(filter, now)

    fun answer(r: Local.QueryWorkRequest): Local.QueryWorkResponse? = answers[key(r)]

    /** The page's answer for now, or the last one shown while it is asked. */
    fun page(now: Instant): Local.QueryWorkResponse? = answer(pageRequest(now)) ?: lastPage

    /** Asks the three questions of the state shown. A state left meanwhile keeps nothing of what came too late. */
    suspend fun load(api: AppAPI?, now: Instant) {
        api ?: return
        for (r in listOf(pageRequest(now), menusRequest(now), weeksRequest(now))) {
            val res = runCatching { api.queryWork(r) }.getOrNull() ?: return
            if (!currentCoroutineContext().isActive) return
            val k = key(r)
            val next = answers.toMutableMap()
            next[k] = res
            asked.remove(k)
            asked.add(k)
            while (asked.size > KEPT) next.remove(asked.removeAt(0))
            answers = next
            if (k == key(pageRequest(now))) lastPage = res
        }
    }

    companion object {
        /** At most this many answers are kept. */
        const val KEPT = 16
        private const val SEEN_LIMITS_KEY = "seenLowLimits"

        private fun key(r: Local.QueryWorkRequest) = Base64.encodeToString(r.toByteArray(), Base64.NO_WRAP)
    }
}
