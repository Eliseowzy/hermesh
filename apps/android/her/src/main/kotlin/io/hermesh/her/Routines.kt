package io.hermesh.her

import java.time.Duration
import java.time.Instant

// An assistant's routines (docs/kernel/routine-design.md §8), as the Mac's routines panel shows them (her-client's
// routines.ts): bots/subscribe lists them with each assistant, bots/routine tells one whole, bots/routine_runs its
// runs and bots/routine_run one of them with its steps. New ones and changes go through the chat.

/** Seconds from a to b, as Swift's b.timeIntervalSince(a). */
internal fun secondsBetween(a: Instant, b: Instant): Double = Duration.between(a, b).toNanos() / 1e9

/** A routine's latest run, for its row (her's RoutineRunBrief). */
data class HerRoutineRunBrief(
    /** When it started, or was due if it was skipped. */
    val started: Instant?,
    /** Exact RFC 3339 timestamp string from the server, used to match seen failures. */
    val startedKey: String?,
    /** null while it runs: "failed", "reported", "quiet", "interrupted" or "skipped". */
    val outcome: String?,
    val delivered: Instant?,
) {
    companion object {
        fun of(j: JSON) = HerRoutineRunBrief(herDate(j["started"]), j["started"].string, j["outcome"].string, herDate(j["delivered"]))
    }
}

/** A routine as a list shows it (her's RoutineSummary). */
data class HerRoutine(
    val id: String,
    val name: String,
    /** The schedule in the owner's words, as the assistant wrote it. */
    val `when`: String,
    /** "active", "paused" or "finished". */
    val state: String,
    /** null when it is paused or finished. */
    val nextRun: Instant?,
    val running: Boolean,
    val lastRun: HerRoutineRunBrief?,
) {
    companion object {
        fun of(j: JSON): HerRoutine? {
            val id = j["id"].string ?: return null
            return HerRoutine(
                id, j["name"].string ?: "", j["when"].string ?: "", j["state"].string ?: "active", herDate(j["next_run"]),
                j["running"].bool ?: false, if (j["last_run"].obj == null) null else HerRoutineRunBrief.of(j["last_run"]),
            )
        }
    }
}

/** All about a routine (bots/routine's RoutineDetail). */
data class HerRoutineDetail(
    /** What each run is told to do. */
    val prompt: String,
    /** The next runs; none while it is paused or finished. */
    val upcoming: List<Instant>,
) {
    companion object {
        fun of(j: JSON) = HerRoutineDetail(j["prompt"].string ?: "", (j["upcoming"].array ?: emptyList()).mapNotNull(::herDate))
    }
}

/** One run of a routine (her's RoutineRunInfo). */
data class HerRoutineRun(
    val id: String,
    val scheduled: Instant?,
    /** null when it was skipped. */
    val started: Instant?,
    /** Exact RFC 3339 timestamp string (`started` or `scheduled`), matching `HerRoutineRunBrief.startedKey`. */
    val startedKey: String?,
    /** null while it runs. */
    val ended: Instant?,
    /** null while it runs: "failed", "reported", "quiet", "interrupted" or "skipped". */
    val outcome: String?,
    /** When the assistant next messaged the owner, after a report. */
    val delivered: Instant?,
    /** It started well after it was due: the computer was off or asleep. */
    val late: Boolean,
    /** What a quiet run says it checked; why a run was skipped. */
    val note: String?,
    /** What it reported, or the error it failed with. */
    val report: String?,
    val tokens: Int,
) {
    /** When it is told by: when it started, or when it was due if it never did. */
    val at: Instant? get() = started ?: scheduled

    /** How long it ran in seconds, one still running up to `now`; null when it never started, or nothing says how long. */
    fun took(now: Instant): Double? {
        val started = started ?: return null
        val end = ended ?: (if (outcome == null) now else null) ?: return null
        return maxOf(0.0, secondsBetween(started, end))
    }

    /** How late it started, in seconds; null when it was on time. */
    val lateBy: Double?
        get() {
            if (!late) return null
            val started = started ?: return null
            val scheduled = scheduled ?: return null
            return secondsBetween(scheduled, started)
        }

    companion object {
        fun of(j: JSON): HerRoutineRun? {
            val id = j["id"].string ?: return null
            return HerRoutineRun(
                id, herDate(j["scheduled"]), herDate(j["started"]), j["started"].string ?: j["scheduled"].string, herDate(j["ended"]),
                j["outcome"].string, herDate(j["delivered"]), j["late"].bool ?: false, j["note"].text, j["report"].text, herTotalTokens(j["usage"]),
            )
        }
    }
}

/** Whether a routine's latest run failed and the owner has not viewed that failure yet. */
fun herRoutineHasUnseenFailure(r: HerRoutine, seen: Map<String, String> = emptyMap()): Boolean {
    if (r.running || r.lastRun?.outcome != "failed") return false
    val key = r.lastRun.startedKey ?: return true
    return seen[r.id] != key
}

/** What marks the routines' card: an unseen failed run first, else one running. */
enum class HerRoutineDot { FAILED, RUNNING }

fun herRoutineDot(routines: List<HerRoutine>, seen: Map<String, String> = emptyMap()): HerRoutineDot? = when {
    routines.any { herRoutineHasUnseenFailure(it, seen) } -> HerRoutineDot.FAILED
    routines.any { it.running } -> HerRoutineDot.RUNNING
    else -> null
}

/** The list's groups: what runs on top, then what is paused, then one-offs that are over. */
data class HerRoutineGroups(val active: List<HerRoutine>, val paused: List<HerRoutine>, val finished: List<HerRoutine>)

fun herRoutineGroups(routines: List<HerRoutine>) =
    HerRoutineGroups(routines.filter { it.state == "active" }, routines.filter { it.state == "paused" }, routines.filter { it.state == "finished" })

/** A row's second line, the first that applies. */
sealed class HerRoutineLine {
    data class Running(val since: Instant?) : HerRoutineLine()
    data class Failed(val at: Instant?) : HerRoutineLine()
    data class Next(val `when`: String, val at: Instant) : HerRoutineLine()
    data class When(val `when`: String) : HerRoutineLine()
}

fun herRoutineLine(r: HerRoutine, seen: Map<String, String> = emptyMap()): HerRoutineLine {
    if (r.running) return HerRoutineLine.Running(r.lastRun?.started)
    if (herRoutineHasUnseenFailure(r, seen)) return HerRoutineLine.Failed(r.lastRun?.started)
    r.nextRun?.let { return HerRoutineLine.Next(r.`when`, it) }
    return HerRoutineLine.When(r.`when`)
}

/** A short category for a failed run's raw error text, when a plain hint applies. */
enum class HerRoutineErrorHint { TIMEOUT, AUTH, RATE_LIMIT, NETWORK }

private val re429 = Regex("\\b429\\b")
private val reAuthCode = Regex("\\b(401|403)\\b")

fun herRoutineErrorHint(report: String?): HerRoutineErrorHint? {
    val s = report?.lowercase()
    if (s.isNullOrEmpty()) return null
    fun has(vararg words: String) = words.any { s.contains(it) }
    return when {
        has("timeout", "timed out", "no response") -> HerRoutineErrorHint.TIMEOUT
        re429.containsMatchIn(s) || has("rate limit", "rate_limit", "too many requests") -> HerRoutineErrorHint.RATE_LIMIT
        reAuthCode.containsMatchIn(s) || has("unauthorized", "authentication", "invalid api key", "invalid_api_key") -> HerRoutineErrorHint.AUTH
        has("econn", "enotfound", "network", "dns", "offline", "connection refused") -> HerRoutineErrorHint.NETWORK
        else -> null
    }
}

/** One line of a routine's runs: a run, or several quiet ones in a row told as one. */
sealed class HerRunRow {
    data class Run(val run: HerRoutineRun) : HerRunRow()
    data class Quiet(val key: String, val runs: List<HerRoutineRun>) : HerRunRow()

    val id: String
        get() = when (this) {
            is Run -> run.id
            is Quiet -> "quiet:$key"
        }
}

/** Fewer than this many quiet runs in a row are shown one by one. */
private const val foldFrom = 3

/**
 * The runs as rows, newest first: quiet ones in a row fold together, unless `open` has the row's key (its first run's
 * id).
 */
fun herRunRows(runs: List<HerRoutineRun>, open: Set<String> = emptySet()): List<HerRunRow> {
    val rows = ArrayList<HerRunRow>()
    var i = 0
    while (i < runs.size) {
        var end = i
        while (end < runs.size && runs[end].outcome == "quiet") end++
        when {
            end - i >= foldFrom && runs[i].id !in open -> {
                rows += HerRunRow.Quiet(runs[i].id, runs.subList(i, end).toList())
                i = end
            }
            end > i -> {
                rows += runs.subList(i, end).map(HerRunRow::Run)
                i = end
            }
            else -> {
                rows += HerRunRow.Run(runs[i])
                i++
            }
        }
    }
    return rows
}

/**
 * A run's steps (bots/routine_run's transcript), as a sub-agent's record shows its own: what it was told and its last
 * words, its report or what it found, are told above them, so they are left out.
 */
fun herRunSteps(transcript: JSON, run: String): List<HerStep> {
    val all = herSteps(HerSession.of(run, JSON.obj("transcript" to JSON.obj("items" to transcript)))).filter { it.kind !is HerStep.Kind.Said }
    return if (all.lastOrNull()?.kind is HerStep.Kind.Text) all.dropLast(1) else all
}

/** A time as her writes it (RFC 3339, with or without its fractions of a second). */
internal fun herDate(j: JSON): Instant? = j.string?.let(::rfc3339)
