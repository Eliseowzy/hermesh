package io.hermesh.sessions

import hermesh.machine.v1.Machine
import hermesh.session.v1.SessionOuterClass
import hermesh.session.v1.SessionOuterClass.FailureKind
import hermesh.session.v1.SessionOuterClass.SessionStatus
import io.hermesh.kit.Formats
import io.hermesh.kit.Strings
import kotlinx.serialization.json.Json
import kotlinx.serialization.json.JsonArray
import kotlinx.serialization.json.JsonPrimitive
import java.time.Instant
import java.time.ZoneId
import kotlin.math.ceil

// Words and times for sessions. A port of HermeshSessions/Text.swift (itself of @hermesh/core's text.ts and calendar.ts).

typealias Failure = SessionOuterClass.Failure

/** "09:05", on a 24-hour clock. */
fun hourMinute(d: Instant, zone: ZoneId = ZoneId.systemDefault()): String {
    val t = d.atZone(zone)
    return String.format(java.util.Locale.ROOT, "%02d:%02d", t.hour, t.minute)
}

/** "Oct 3" / "10月3日". */
fun monthDay(d: Instant, zone: ZoneId = ZoneId.systemDefault()) = Formats.monthDay(d, zone)

/** "Mon" / "周一". */
fun weekdayName(d: Instant, zone: ZoneId = ZoneId.systemDefault()) = Formats.weekday(d, zone)

/** When something last changed: "15:42" today, "Yesterday", a weekday within the week, else the date. */
fun shortTime(d: Instant, now: Instant, zone: ZoneId = ZoneId.systemDefault()): String = when {
    sameDay(d, now, zone) -> hourMinute(d, zone)
    isYesterday(d, now, zone) -> L("Yesterday")
    withinWeek(d, now, zone) -> weekdayName(d, zone)
    else -> monthDay(d, zone)
}

/** How long something has been running (seconds): "4:12", "1:02:03". */
fun clockText(seconds: Double): String {
    val s = maxOf(0, seconds.toInt())
    val m = s / 60
    return if (m >= 60) String.format(java.util.Locale.ROOT, "%d:%02d:%02d", m / 60, m % 60, s % 60) else String.format(java.util.Locale.ROOT, "%d:%02d", m, s % 60)
}

/** "just now", "12 min ago", "3 hr ago", "Yesterday 14:20", "Oct 15". */
fun agoText(d: Instant, now: Instant, zone: ZoneId = ZoneId.systemDefault()): String {
    val s = now.secondsSince(d)
    return when {
        s < 60 -> L("just now")
        s < 3600 -> L("%lld min ago", (s / 60).toLong())
        sameDay(d, now, zone) -> L("%lld hr ago", (s / 3600).toLong())
        isYesterday(d, now, zone) -> L("Yesterday %@", hourMinute(d, zone))
        else -> monthDay(d, zone)
    }
}

/** The session list's time: "just now", "12 min ago" today, then "Yesterday", a weekday, or the date. */
fun listTime(d: Instant, now: Instant, zone: ZoneId = ZoneId.systemDefault()) =
    if (sameDay(d, now, zone)) agoText(d, now, zone) else shortTime(d, now, zone)

/** A token count in the app's display language, independent of its region. The count is unsigned, as the wire's uint64. */
fun tokensText(count: Long, language: String = Strings.language): String {
    val n = count.toULong()
    if (n < 1000u) return n.toString()
    val lang = language.lowercase().substringBefore("-").substringBefore("_")
    if (lang == "ko" && n < 10_000u) {
        val rem = n % 1000u
        val tail = if (rem < 10u) "00$rem" else if (rem < 100u) "0$rem" else "$rem"
        return "${n / 1000u},$tail"
    }
    val cjkUnits: List<Pair<ULong, String>>? = when (lang) {
        "zh" -> listOf(1000uL to "千", 10_000uL to "万", 100_000_000uL to "亿", 1_000_000_000_000uL to "万亿")
        "ja" -> listOf(1000uL to "千", 10_000uL to "万", 100_000_000uL to "億", 1_000_000_000_000uL to "兆")
        "ko" -> listOf(10_000uL to "만", 100_000_000uL to "억", 1_000_000_000_000uL to "조")
        else -> null
    }
    if (cjkUnits == null && n < 1_000_000u) return "${n / 1000u}K"
    val units = cjkUnits ?: if (lang == "de") {
        listOf(1_000_000uL to " Mio.", 1_000_000_000uL to " Mrd.", 1_000_000_000_000uL to " Bio.")
    } else {
        listOf(1_000_000uL to "M", 1_000_000_000uL to "B", 1_000_000_000_000uL to "T")
    }
    var (scale, suffix) = units[0]
    for ((next, unit) in units.drop(1)) {
        if (n < next - scale / 20u) break
        scale = next
        suffix = unit
    }
    if (suffix == "M" || suffix == " Mio.") {
        val millions = Formats.fixed(n.toDouble() / 1e6, 1)
        val num = if (millions.endsWith(".0")) millions.dropLast(2) else millions
        return (if (lang == "de") num.replace(".", ",") else num) + suffix
    }
    val step = scale / 10u
    val tenths = n / step + (if (n % step >= step / 2u) 1u else 0u)
    val sep = if (lang == "de") "," else "."
    return (if (tenths % 10u == 0uL) "${tenths / 10u}" else "${tenths / 10u}$sep${tenths % 10u}") + suffix
}

/** "22 min left" until a question expires. */
fun minutesLeft(until: Instant, now: Instant): String {
    val m = maxOf(1, ceil(until.secondsSince(now) / 60).toLong())
    return L("%lld min left", m)
}

fun statusTitle(s: SessionStatus): String = when (s) {
    SessionStatus.SESSION_STATUS_QUEUED -> L("Queued")
    SessionStatus.SESSION_STATUS_PREPARING -> L("Preparing")
    SessionStatus.SESSION_STATUS_RUNNING -> L("Running")
    SessionStatus.SESSION_STATUS_IDLE -> L("Idle")
    SessionStatus.SESSION_STATUS_ARCHIVED -> L("Archived")
    SessionStatus.SESSION_STATUS_CRASHED -> L("Crashed")
    SessionStatus.SESSION_STATUS_WAITING_INPUT -> L("Waiting for you")
    else -> L("State unknown") // its machine cannot be read now
}

fun isDaemonRestartFailure(f: Failure?): Boolean =
    f != null && f.kind == FailureKind.FAILURE_KIND_AGENT_CRASHED && f.message.startsWith("hermeshd restarted")

private val busyStatus = Regex("(?:^|[^0-9])(502|503|504|529)(?:[^0-9]|$)")
private val busyWords = Regex(
    "no capacity|at capacity|over capacity|capacity exceeded|overloaded|serveroverloaded|experiencing high traffic|high traffic|" +
        "service unavailable|temporarily unavailable|currently unavailable|server busy|service busy|bad gateway|gateway timeout",
)

fun isServiceBusyFailure(f: Failure?): Boolean {
    if (f == null) return false
    if (f.kind != FailureKind.FAILURE_KIND_RATE_LIMIT && f.kind != FailureKind.FAILURE_KIND_PROVIDER_ERROR) return false
    if (f.httpStatus in setOf(502, 503, 504, 529)) return true
    val lower = f.message.lowercase()
    return busyStatus.containsMatchIn(lower) || busyWords.containsMatchIn(lower)
}

fun failureTitle(k: FailureKind, failure: Failure? = null): String {
    if (isDaemonRestartFailure(failure)) return L("Hermesh restarted")
    if (isServiceBusyFailure(failure)) return L("Service busy")
    return when (k) {
        FailureKind.FAILURE_KIND_AUTH -> L("Not signed in")
        FailureKind.FAILURE_KIND_QUOTA -> L("Out of quota")
        FailureKind.FAILURE_KIND_RATE_LIMIT -> L("Rate limited")
        FailureKind.FAILURE_KIND_PROVIDER_ERROR -> L("Model service error")
        FailureKind.FAILURE_KIND_NETWORK -> L("Network error")
        FailureKind.FAILURE_KIND_CONTEXT_OVERFLOW -> L("Context is full")
        FailureKind.FAILURE_KIND_MODEL_UNAVAILABLE -> L("Model unavailable")
        FailureKind.FAILURE_KIND_INVALID_REQUEST -> L("Request rejected")
        FailureKind.FAILURE_KIND_REFUSED -> L("The model refused")
        FailureKind.FAILURE_KIND_LIMIT_REACHED -> L("Step limit reached")
        FailureKind.FAILURE_KIND_RESUME_REJECTED -> L("Can’t resume the task")
        FailureKind.FAILURE_KIND_AGENT_CRASHED -> L("The agent quit unexpectedly")
        FailureKind.FAILURE_KIND_STALLED -> L("No progress for a long time")
        FailureKind.FAILURE_KIND_TIMEOUT -> L("Took too long")
        FailureKind.FAILURE_KIND_START_FAILED -> L("Couldn’t start the agent")
        FailureKind.FAILURE_KIND_BASE_REF_UNAVAILABLE -> L("Base ref not found")
        FailureKind.FAILURE_KIND_WORKSPACE -> L("Workspace unavailable")
        else -> L("Failed")
    }
}

/** A failure told of the coding agent, in a sentence ("Codex couldn’t start"): the title of a failed session's last card. */
fun failureHeadline(k: FailureKind, agent: String, failure: Failure? = null): String {
    if (isDaemonRestartFailure(failure)) return L("Hermesh restarted during this turn")
    if (isServiceBusyFailure(failure)) return L("%@’s service is busy", agent)
    return when (k) {
        FailureKind.FAILURE_KIND_AUTH -> L("%@ isn’t signed in", agent)
        FailureKind.FAILURE_KIND_QUOTA -> L("%@ is out of quota", agent)
        FailureKind.FAILURE_KIND_RATE_LIMIT -> L("%@ was rate limited", agent)
        FailureKind.FAILURE_KIND_PROVIDER_ERROR -> L("%@’s model service failed", agent)
        FailureKind.FAILURE_KIND_NETWORK -> L("%@ lost the network", agent)
        FailureKind.FAILURE_KIND_CONTEXT_OVERFLOW -> L("%@’s context is full", agent)
        FailureKind.FAILURE_KIND_MODEL_UNAVAILABLE -> L("This model isn’t available to %@", agent)
        FailureKind.FAILURE_KIND_INVALID_REQUEST -> L("%@’s request was rejected", agent)
        FailureKind.FAILURE_KIND_REFUSED -> L("The model refused this task")
        FailureKind.FAILURE_KIND_LIMIT_REACHED -> L("%@ reached its step limit", agent)
        FailureKind.FAILURE_KIND_RESUME_REJECTED -> L("%@ couldn’t pick up the earlier conversation", agent)
        FailureKind.FAILURE_KIND_AGENT_CRASHED -> L("%@ quit unexpectedly", agent)
        FailureKind.FAILURE_KIND_STALLED -> L("%@ made no progress for a long time", agent)
        FailureKind.FAILURE_KIND_TIMEOUT -> L("This turn ran past its time limit")
        FailureKind.FAILURE_KIND_START_FAILED -> L("%@ couldn’t start", agent)
        FailureKind.FAILURE_KIND_BASE_REF_UNAVAILABLE -> L("The worktree’s base ref was not found")
        FailureKind.FAILURE_KIND_WORKSPACE -> L("Couldn’t set up the workspace")
        else -> L("%@ ran into an error", agent)
    }
}

/** What to do about a failure; the daemon's hint when there is no advice of our own. */
fun failureAdvice(f: Failure): String = when (f.kind) {
    FailureKind.FAILURE_KIND_AUTH -> L("Sign in by running the coding agent’s CLI once on that machine, as the same user.")
    FailureKind.FAILURE_KIND_QUOTA -> L("Try again once the quota resets, or use another agent or model.")
    FailureKind.FAILURE_KIND_RATE_LIMIT, FailureKind.FAILURE_KIND_PROVIDER_ERROR, FailureKind.FAILURE_KIND_NETWORK ->
        L("A temporary problem: sending another message later will do.")
    FailureKind.FAILURE_KIND_CONTEXT_OVERFLOW, FailureKind.FAILURE_KIND_RESUME_REJECTED ->
        L("The next message continues in a new context; the changes in the worktree are all there.")
    FailureKind.FAILURE_KIND_MODEL_UNAVAILABLE -> L("Start a new task with another model.")
    FailureKind.FAILURE_KIND_LIMIT_REACHED -> L("Say “continue” to let it go on.")
    FailureKind.FAILURE_KIND_AGENT_CRASHED, FailureKind.FAILURE_KIND_STALLED -> L("The next message resumes the task.")
    FailureKind.FAILURE_KIND_START_FAILED -> L("Open that machine’s page in Hermesh Settings to see what keeps it from starting agents.")
    FailureKind.FAILURE_KIND_BASE_REF_UNAVAILABLE -> f.message + " " +
        L("Check the base ref name, and that the branch or tag is on the project’s remote (the machine fetches it from there). Then send another message in this task to retry the original request.")
    FailureKind.FAILURE_KIND_WORKSPACE ->
        L("Check the project folder or Git branch state (expand Details for the exact message), then retry or send another message.")
    else -> f.hint
}

private val shellWrapped = Regex("^(?:/bin/|/usr/bin/)?(?:ba|z)?sh -l?c '(.*)'$", RegexOption.DOT_MATCHES_ALL)

/** Shortens what a tool call shows: worktree paths made relative to it, and `sh -lc '…'` shown as the command. */
fun toolSummary(s: String, sessionId: String): String {
    var out = s
    if (sessionId.isNotEmpty()) out = Regex("\\S*/" + Regex.escape(sessionId) + "/").replace(out, "")
    return shellWrapped.replace(out) { it.groupValues[1] }
}

/** What a session is doing now, in a few words: "Editing store_test.go", "Running go test ./...", or its state. */
fun phaseText(s: Session): String {
    when (s.status) {
        SessionStatus.SESSION_STATUS_QUEUED -> return if (s.queueHeld) L("Queue paused") else L("Queued")
        SessionStatus.SESSION_STATUS_PREPARING -> return L("Preparing the worktree…")
        SessionStatus.SESSION_STATUS_WAITING_INPUT -> return L("Waiting for you")
        SessionStatus.SESSION_STATUS_RUNNING -> {}
        else -> return statusTitle(s.status)
    }
    val tool = s.progress.currentTool
    if (tool.isEmpty()) return L("Thinking")
    val name = tool.dropWhile { it == ':' }
    val i = name.indexOf(':')
    val parts = (if (i >= 0) listOf(name.substring(0, i), name.substring(i + 1)) else listOf(name))
        .filter { it.isNotEmpty() }.map { it.trim(' ', '\t') }
    val summary = toolSummary(if (parts.size > 1) parts[1] else parts.firstOrNull() ?: "", s.sessionId)
    return when (s.progress.phase) {
        "editing" -> L("Editing %@", summary)
        "running_shell" -> L("Running %@", summary)
        else -> if (parts.size > 1) "${parts[0]} $summary" else summary
    }
}

/** Coding agents by the id a session or grant names. */
fun agentTitle(id: String): String = when (id) {
    "claude" -> "Claude Code"
    "codex" -> "Codex"
    "gemini" -> "Gemini CLI"
    "antigravity" -> "Antigravity"
    "cursor" -> "Cursor"
    "copilot" -> "Copilot CLI"
    "opencode" -> "OpenCode"
    "qwen" -> "Qwen Code"
    "goose" -> "Goose"
    "omp" -> "OMP"
    "auggie" -> "Augment"
    "kimi" -> "Kimi"
    "kiro" -> "Kiro"
    "qoder" -> "Qoder"
    "qoder-cn" -> "Qoder CN"
    "deepseek" -> "DeepSeek Harness"
    "codebuddy" -> "CodeBuddy Code"
    "minimax" -> "MiniMax Code"
    "grok" -> "Grok"
    // Her, the provider of her own conversations (docs/her-conversations.md).
    "her" -> "Her"
    else -> id
}

/** A coding agent's short name, for dense lines. */
fun agentShortTitle(id: String): String = when (id) {
    "claude" -> "Claude"
    "copilot" -> "Copilot"
    "codebuddy" -> "CodeBuddy"
    "deepseek" -> "DeepSeek"
    "gemini" -> "Gemini"
    "minimax" -> "MiniMax"
    else -> agentTitle(id)
}

private val claudeModel = Regex("claude-([a-z]+)-(\\d+)(?:-(\\d{1,2}))?(?:-\\d{8})?(\\[1m\\])?")

/**
 * A model as people call it: the name its agent gives it, else a Claude model's ID read out ("claude-opus-5-5" →
 * "Opus 5.5"), else the ID itself.
 */
fun modelTitle(id: String, models: List<Machine.AgentModel> = emptyList()): String {
    models.firstOrNull { it.id == id }?.name?.takeIf { it.isNotEmpty() }?.let { return it }
    if (id.startsWith("[") && id.endsWith("]")) {
        val tuple = runCatching { Json.parseToJsonElement(id) as JsonArray }.getOrNull()
        val second = (tuple?.getOrNull(1) as? JsonPrimitive)?.takeIf { it.isString }?.content
        if (tuple != null && tuple.size == 2 && tuple.all { it is JsonPrimitive && it.isString } && !second.isNullOrEmpty()) return second
    }
    val m = claudeModel.matchEntire(id) ?: return id
    val (family, major, minor, wide) = m.destructured
    return family.take(1).uppercase() + family.drop(1) + " " + major + (if (minor.isNotEmpty()) ".$minor" else "") +
        (if (wide.isEmpty()) "" else " (1M)")
}

/** Items joined the way this language lists them ("a, b" / "a、b"). */
fun listText(items: List<String>) = items.joinToString(L(", "))

/** Swift's rounded(): to the nearest, halves away from zero (Kotlin's roundToLong takes halves up). */
internal fun roundAway(d: Double): Long = if (d < 0) -Math.round(-d) else Math.round(d)

/** The text for key, worded as HermeshSessions words it on iOS (its own bundle there), in the user's language. */
@Suppress("ktlint:standard:function-naming", "FunctionNaming") // as iOS names it
internal fun L(key: String, vararg args: Any?): String = io.hermesh.kit.Strings.get(key, args, io.hermesh.kit.Strings.SESSIONS)
