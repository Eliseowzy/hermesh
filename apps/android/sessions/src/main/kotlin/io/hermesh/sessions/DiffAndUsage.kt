package io.hermesh.sessions

import hermesh.local.v1.Local
import hermesh.session.v1.SessionOuterClass.CheckpointFile
import io.hermesh.kit.localizedStandardCompare
import java.time.Instant
import java.time.LocalDate
import java.time.ZoneId
import java.time.temporal.ChronoUnit

// A session's diff, parsed for display, and the usage heatmap. A port of HermeshSessions/DiffAndUsage.swift (itself of
// @hermesh/core's diff.ts and usage.ts).

data class DiffLine(val kind: Kind, val old: Int?, val new: Int?, val text: String) {
    /** old: the line's number before the change (null for an added line or a note); new: after it. */
    enum class Kind { Context, Added, Removed, Note }
}

data class DiffHunk(val header: String, val lines: MutableList<DiffLine> = mutableListOf())

data class DiffFile(
    var path: String,
    var insertions: Int = 0,
    var deletions: Int = 0,
    var binary: Boolean = false,
    val hunks: MutableList<DiffHunk> = mutableListOf(),
) {
    val id get() = path
}

/** The first number of a hunk range ("-18,4" is 18), or 0. */
private fun rangeStart(range: String?): Int = range?.drop(1)?.split(",")?.firstOrNull()?.toIntOrNull() ?: 0

/** The files of a `git diff`, with numbered lines. */
fun parseUnifiedDiff(text: String): List<DiffFile> {
    val files = mutableListOf<DiffFile>()
    var old = 0
    var next = 0
    for (line in text.split("\n")) {
        when {
            line.startsWith("diff --git ") -> files += DiffFile(line.split(" b/").last())
            line.startsWith("+++ ") || line.startsWith("--- ") -> {
                val p = line.drop(4)
                if (files.isNotEmpty() && line.startsWith("+++ ") && p != "/dev/null") files.last().path = if (p.startsWith("b/")) p.drop(2) else p
            }
            line.startsWith("Binary files ") -> files.lastOrNull()?.binary = true
            line.startsWith("@@") -> {
                val nums = line.split(" ").filter { it.isNotEmpty() }.drop(1).take(2)
                old = rangeStart(nums.getOrNull(0))
                next = rangeStart(nums.getOrNull(1))
                files.lastOrNull()?.hunks?.add(DiffHunk(line))
            }
            files.isNotEmpty() && files.last().hunks.isNotEmpty() && line.isNotEmpty() -> {
                val f = files.last()
                val h = f.hunks.last()
                val rest = line.drop(1)
                when (line[0]) {
                    '+' -> {
                        h.lines += DiffLine(DiffLine.Kind.Added, null, next, rest)
                        f.insertions++
                        next++
                    }
                    '-' -> {
                        h.lines += DiffLine(DiffLine.Kind.Removed, old, null, rest)
                        f.deletions++
                        old++
                    }
                    ' ' -> {
                        h.lines += DiffLine(DiffLine.Kind.Context, old, next, rest)
                        old++
                        next++
                    }
                    '\\' -> h.lines += DiffLine(DiffLine.Kind.Note, null, null, line)
                }
            }
        }
    }
    return files
}

// Turn change summary, deduplication & directory grouping (docs/session-changes.md §2.2, §3)

data class ChangedFileEntry(
    val path: String,
    val status: String = "M",
    val additions: Int,
    val deletions: Int,
    /** A project group session's: the repository it is in; empty otherwise. */
    val projectId: String = "",
) {
    constructor(file: CheckpointFile) : this(file.path, file.status, file.additions, file.deletions, file.projectId)

    val id get() = path
}

/** A project group session's changes in one of its repositories, by directory. */
data class ChangedRepoGroup(val projectId: String, val dirs: List<ChangedDirGroup>, val additions: Int, val deletions: Int) {
    val id get() = projectId
}

/**
 * A project group session's changes under each repository, in the order they first come; null when
 * no file says its repository (a project's own session).
 */
fun groupChangesByRepo(files: List<ChangedFileEntry>, query: String = ""): List<ChangedRepoGroup>? {
    if (files.none { it.projectId.isNotEmpty() }) return null
    val byRepo = LinkedHashMap<String, MutableList<ChangedFileEntry>>()
    for (f in files) byRepo.getOrPut(f.projectId) { mutableListOf() } += f
    return byRepo.mapNotNull { (id, fs) ->
        val dirs = groupChangedFiles(fs, query)
        if (dirs.isEmpty()) null else ChangedRepoGroup(id, dirs, dirs.sumOf { it.additions }, dirs.sumOf { it.deletions })
    }
}

data class ChangedDirGroup(val dir: String, val files: List<ChangedFileEntry>, val additions: Int, val deletions: Int) {
    val id get() = dir
}

/** Hides the inline changed-files footnote when nothing changed, or when every changed file is a deliverable above. */
fun shouldHideChangeFootnote(changedPaths: List<String>, deliverablePaths: List<String>): Boolean {
    if (changedPaths.isEmpty()) return true
    if (deliverablePaths.isEmpty()) return false
    return changedPaths.all { cp -> deliverablePaths.any { dp -> sameImagePath(cp, dp) } }
}

/** Groups changed files by directory under an optional filter, root files (".") first, in natural order. */
fun groupChangedFiles(files: List<ChangedFileEntry>, query: String = ""): List<ChangedDirGroup> {
    val q = query.trim().lowercase()
    val byDir = HashMap<String, MutableList<ChangedFileEntry>>()
    for (f in files) {
        if (q.isNotEmpty() && q !in f.path.lowercase()) continue
        val slash = f.path.lastIndexOf('/')
        val dir = if (slash > 0) f.path.substring(0, slash) else "."
        byDir.getOrPut(dir) { mutableListOf() } += f
    }
    val dirs = byDir.keys.sortedWith { a, b ->
        when {
            a == "." && b != "." -> -1
            b == "." && a != "." -> 1
            else -> localizedStandardCompare(a, b)
        }
    }
    return dirs.map { dir ->
        val items = byDir[dir]!!.sortedWith { a, b -> localizedStandardCompare(fileBaseName(a.path), fileBaseName(b.path)) }
        ChangedDirGroup(dir, items, items.sumOf { it.additions }, items.sumOf { it.deletions })
    }
}

// Usage

/** One coding agent's turns on one day, as QueryWork counts them by day and agent from usageSince (bucket 0). */
typealias UsageDay = Local.TurnCount

data class UsageCell(val date: LocalDate, val key: String, val tokens: Long, val level: Int)

data class UsageYear(
    /** weeks × 7 cells, column by column (Sunday first); null past today. */
    val cells: List<UsageCell?>,
    val weeks: Int,
    val last30: Long,
    val today: Long,
    /** Days with any tokens. */
    val active: Int,
    /** Days in a row with tokens, ending today (or yesterday, before today's first turn). */
    val streak: Int,
    /** Each coding agent's share of the tokens, largest first. */
    val byAgent: List<kotlin.Pair<String, Double>>,
)

fun dayKey(d: LocalDate): String = String.format(java.util.Locale.ROOT, "%04d-%02d-%02d", d.year, d.monthValue, d.dayOfMonth)

fun dayKey(d: Instant, zone: ZoneId = ZoneId.systemDefault()) = dayKey(d.atZone(zone).toLocalDate())

/** The first day a year of weeks ending in today's week starts on (what to ask QueryWork from). */
fun usageSince(today: Instant, weeks: Int = 53, zone: ZoneId = ZoneId.systemDefault()): LocalDate {
    val start = today.atZone(zone).toLocalDate()
    val weekday = start.dayOfWeek.value % 7 // Sunday is 0
    return start.minusDays((weekday + (weeks - 1) * 7).toLong())
}

/** The QueryWork question for weeks of usage: from usageSince to today, by day and coding agent. */
fun usageRequest(today: Instant, weeks: Int = 53, zone: ZoneId = ZoneId.systemDefault()): Local.QueryWorkRequest {
    val since = usageSince(today, weeks, zone)
    return Local.QueryWorkRequest.newBuilder().setTimeZone(zone.id).setFirstDay(dayKey(since))
        .setDays((ChronoUnit.DAYS.between(since, today.atZone(zone).toLocalDate()) + 1).toInt())
        .setBucket(Local.WorkBucket.WORK_BUCKET_DAY).addGroupBy(Local.WorkDimension.WORK_DIMENSION_AGENT).build()
}

fun usageYear(days: List<UsageDay>, today: Instant, weeks: Int = 53, zone: ZoneId = ZoneId.systemDefault()): UsageYear {
    val since = usageSince(today, weeks, zone)
    val tokens = HashMap<String, Long>()
    val agents = LinkedHashMap<String, Long>()
    for (d in days) {
        val n = d.inputTokens + d.outputTokens
        val key = dayKey(since.plusDays(d.bucket.toLong()))
        tokens[key] = (tokens[key] ?: 0) + n
        agents[d.group.agent] = (agents[d.group.agent] ?: 0) + n
    }
    val todayKey = dayKey(today, zone)
    val cells = mutableListOf<UsageCell?>()
    var past = false
    for (i in 0 until weeks * 7) {
        val date = since.plusDays(i.toLong())
        val key = dayKey(date)
        cells += if (past) null else UsageCell(date, key, tokens[key] ?: 0, 0)
        if (key == todayKey) past = true
    }
    // Levels by the quartiles of the days with tokens, as GitHub's.
    val used = cells.mapNotNull { it?.tokens }.filter { it > 0 }.sorted()
    val cuts = if (used.isEmpty()) emptyList() else listOf(0.25, 0.5, 0.75).map { used[minOf(used.size - 1, (it * used.size).toInt())] }
    for (i in cells.indices) {
        val c = cells[i] ?: continue
        cells[i] = c.copy(level = if (c.tokens == 0L) 0 else minOf(4, 1 + cuts.count { c.tokens >= it }))
    }
    val shown = cells.filterNotNull()
    var streak = 0
    var i = shown.size - (if ((shown.lastOrNull()?.tokens ?: 0) > 0) 1 else 2)
    while (i >= 0 && shown[i].tokens > 0) {
        streak++
        i--
    }
    val total = shown.sumOf { it.tokens }
    return UsageYear(
        cells, weeks, shown.takeLast(30).sumOf { it.tokens }, shown.lastOrNull()?.tokens ?: 0, used.size, streak,
        agents.filter { it.value > 0 }.entries.sortedByDescending { it.value }.map { it.key to if (total > 0) it.value.toDouble() / total else 0.0 },
    )
}
