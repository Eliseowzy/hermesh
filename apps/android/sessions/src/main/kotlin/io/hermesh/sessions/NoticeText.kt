package io.hermesh.sessions

import hermesh.identity.v1.Identity.PairingKind
import hermesh.session.v1.SessionOuterClass
import io.hermesh.kit.trimSpaces
import java.text.BreakIterator

// A notice's words on the lock screen, as the app says them (a port of HermeshSessions/NoticeText.swift). iOS fills a
// UNMutableNotificationContent; here the words are a NoticeContent the app's notification code turns into a
// notification, so the words stay the same on both.

typealias Notice = SessionOuterClass.Notice

private val reNoticeFence = Regex("(?m)^\\s*```[^\\n]*\\n?")
private val reNoticeHeading = Regex("(?m)^\\s*#{1,6}\\s+")
private val reNoticeQuote = Regex("(?m)^\\s*>\\s?")
private val reNoticeImgLink = Regex("!\\[([^\\]]*)\\]\\([^)]+\\)")
private val reNoticeLink = Regex("\\[([^\\]]+)\\]\\([^)]+\\)")
private val reNoticeBold = Regex("(\\*\\*|__)([^*_\\n]+)(\\*\\*|__)")
private val reNoticeCode = Regex("`([^`\\n]+)`")
private val reNoticeBlankRun = Regex("\\n[ \\t]*\\n+")
private val reTrailingSpace = Regex("[ \\t]+$")
private val reLineBreak = Regex("\\s*\\n\\s*")

/** The end of each user-perceived character (Swift's Character) in s. */
private fun graphemeEnds(s: String): List<Int> {
    val it = BreakIterator.getCharacterInstance()
    it.setText(s)
    val out = mutableListOf<Int>()
    var end = it.next()
    while (end != BreakIterator.DONE) {
        out += end
        end = it.next()
    }
    return out
}

/** Strips leading/trailing blank lines and common Markdown tokens so banners never show blank lines or raw markup. */
fun noticeExcerpt(raw: String, maxChars: Int = 360): String {
    var s = raw.replace("\u0000", "").replace("\r\n", "\n")
    s = reNoticeFence.replace(s, "")
    s = reNoticeHeading.replace(s, "")
    s = reNoticeQuote.replace(s, "")
    s = reNoticeImgLink.replace(s, "$1")
    s = reNoticeLink.replace(s, "$1")
    s = reNoticeBold.replace(s, "$2")
    s = reNoticeCode.replace(s, "$1")
    val lines = s.split("\n").map { reTrailingSpace.replace(it, "") }
    s = reNoticeBlankRun.replace(lines.joinToString("\n"), "\n").trim()
    if (s.isEmpty()) return ""
    val ends = graphemeEnds(s)
    if (ends.size <= maxChars) return s
    return s.substring(0, ends[maxChars - 1]).trim() + "…"
}

/**
 * A notice's progress in about two banner lines: the excerpt on one line, cut at `units` half-width characters (a CJK
 * or other full-width character counts two).
 */
fun noticeBrief(raw: String, units: Int = 80): String {
    val line = reLineBreak.replace(noticeExcerpt(raw, Int.MAX_VALUE), " ")
    var width = 0
    var start = 0
    for (end in graphemeEnds(line)) {
        width += if (line.codePointAt(start) >= 0x2E80) 2 else 1
        if (width > units) return trimSpaces(line.substring(0, start)) + "…"
        start = end
    }
    return line
}

/** How a notification interrupts, as iOS names it. */
enum class NoticeInterruption { Passive, Active, TimeSensitive }

/**
 * What a notification says and how it is filed. info: what a tap or an answer needs (session, question, item,
 * pairing, her, bot, machine); options: the first question item's labels.
 */
data class NoticeContent(
    val title: String = "",
    val subtitle: String = "",
    val body: String = "",
    val threadId: String = "",
    val category: String = "",
    val interruption: NoticeInterruption = NoticeInterruption.Active,
    val silent: Boolean = false,
    val info: Map<String, String> = emptyMap(),
    val options: List<String> = emptyList(),
)

object NoticeText {
    /** herEnvironments: how many of the owner's machines run Her (a Her notice names its machine when there are several). */
    fun content(n: Notice, herEnvironments: Int = 1): NoticeContent {
        val info = linkedMapOf("session" to n.sessionId)
        var c = NoticeContent(threadId = if (n.kind == "pairing") "pairing" else n.sessionId)
        val openToReview = { L("Open the session to review the request.") }
        when (n.kind) {
            "question" -> {
                val required = n.question.itemsList.filter { !it.optional }
                val shownItems = required.ifEmpty { n.question.itemsList }
                val qText = noticeExcerpt(shownItems.joinToString("\n") { it.text })
                val first = n.question.itemsList.firstOrNull()
                info["question"] = n.question.questionId
                info["item"] = first?.id ?: ""
                c = c.copy(
                    title = L("Waiting for your answer"), subtitle = n.title, body = qText.ifEmpty { openToReview() },
                    category = "question", interruption = NoticeInterruption.TimeSensitive,
                    options = first?.optionsList?.map { it.label } ?: emptyList(),
                )
            }
            "session_request" -> {
                val title = when (n.requestKind) {
                    "tool_cmd" -> L("Wants to run a command")
                    "tool" -> L("Needs tool permission")
                    "plan" -> L("Plan ready for review")
                    "secret" -> L("Needs a secret")
                    // A collaborator's first message waiting for the owner (docs/collaboration-collaborator.md §3.5).
                    "proposal" -> L("%@’s message waits for you", n.person.ifEmpty { L("Someone") })
                    else -> L("Needs your review")
                }
                val summary = noticeExcerpt(n.text, 240)
                c = c.copy(title = title, subtitle = n.title, body = summary.ifEmpty { openToReview() }, interruption = NoticeInterruption.TimeSensitive)
            }
            "failure" -> {
                val f = Failure.newBuilder().setKind(n.failure).setMessage(n.failureMessage).build()
                val failed = L("Failed")
                val reason = failureTitle(n.failure, f)
                val advice = failureAdvice(f)
                val msg = noticeExcerpt(n.failureMessage, 240)
                c = c.copy(
                    title = if (reason == failed) failed else "$failed · $reason", subtitle = n.title,
                    body = advice.ifEmpty { msg.ifEmpty { L("Open the session for details.") } },
                )
            }
            "turn_done" -> {
                val done = L("notice.done")
                val said = noticeBrief(n.prompt, 34)
                c = c.copy(
                    title = if (n.diffStat.filesChanged > 0) "$done · +${n.diffStat.insertions} −${n.diffStat.deletions}" else done,
                    subtitle = n.title,
                    body = listOf(noticeBrief(n.text), if (said.isEmpty()) "" else L("You: %@", said)).filter { it.isNotEmpty() }.joinToString("\n"),
                )
            }
            "session_started" -> c = c.copy(
                title = if (n.grant.isEmpty()) L("New task") else L("New task · started by %@", n.grant),
                subtitle = n.title, interruption = NoticeInterruption.Passive, silent = true,
            )
            "pairing" -> {
                val title = when (n.pairingKind) {
                    PairingKind.PAIRING_KIND_DEVICE -> L("Wants to become a trusted device")
                    PairingKind.PAIRING_KIND_MACHINE -> L("Wants to join as an environment")
                    else -> L("Wants to connect")
                }
                val code = n.verificationCode.ifEmpty { n.pairingCode }
                info["pairing"] = n.pairingCode
                c = c.copy(
                    title = title, subtitle = L("%@ · Code %@", n.pairingLabel, code),
                    body = L("Approve only if the code matches; deny if you don’t recognize it."), interruption = NoticeInterruption.TimeSensitive,
                )
            }
            "her" -> {
                val name = n.botName.ifEmpty { "Her" }
                val multi = herEnvironments > 1 && n.machine.isNotEmpty()
                c = when (n.herKind) {
                    "approval" -> c.copy(title = "$name · ${L("Waiting for your approval")}", subtitle = if (multi) n.machine else "", interruption = NoticeInterruption.TimeSensitive)
                    "question" -> c.copy(title = "$name · ${L("Waiting for your answer")}", subtitle = if (multi) n.machine else "", interruption = NoticeInterruption.TimeSensitive)
                    else -> c.copy(title = if (multi) "$name · ${n.machine}" else name, subtitle = "")
                }
                val cleaned = if (n.herKind == "approval" || n.herKind == "question") noticeExcerpt(n.text) else noticeBrief(n.text)
                info["her"] = n.machineId
                info["bot"] = n.botId
                c = c.copy(body = cleaned.ifEmpty { n.text.trim() }, threadId = "her:${n.machineId}:${n.botId}")
            }
            "machine_updated" -> {
                val name = n.machine.ifEmpty { "Hermesh" }
                info["machine"] = n.machineId
                c = c.copy(title = L("%@ updated", name), subtitle = "", body = L("Now running Hermesh %@.", n.text), threadId = "machine:${n.machineId}")
            }
            "machine_update_failed" -> {
                val name = n.machine.ifEmpty { "Hermesh" }
                info["machine"] = n.machineId
                c = c.copy(title = L("%@ update failed", name), subtitle = "", body = noticeExcerpt(n.text, 240), threadId = "machine:${n.machineId}")
            }
            "share_request", "share_invite", "share_ready" -> {
                // docs/collaboration.md §3.1: the three moments of a share.
                val person = n.person.ifEmpty { L("Someone") }
                c = when (n.kind) {
                    "share_request" -> c.copy(
                        title = L("%@ accepted your invite", person),
                        body = L("They see the session only after you confirm."),
                        interruption = NoticeInterruption.TimeSensitive,
                    )
                    "share_invite" -> c.copy(
                        title = L("%@ invited you to collaborate on a session", person),
                        body = L("You’ll see it once you accept and they confirm."),
                    )
                    else -> c.copy(
                        title = L("%@ confirmed the share", person),
                        body = L("You can now open the session."),
                    )
                }.copy(subtitle = "", threadId = "share")
                if (n.offerId.isNotEmpty()) info["shareOffer"] = n.offerId
            }
            "publish_request" -> {
                info["publish"] = n.sessionId
                c = c.copy(
                    title = L("%@ asks to view what you shared", n.person.ifEmpty { L("Someone") }), subtitle = "",
                    body = L("Once you allow it, they can open the page."), interruption = NoticeInterruption.TimeSensitive, threadId = "share",
                )
            }
        }
        return c.copy(info = info)
    }

    /** A question one tap answers from the notification: its first item is a single choice, and the rest may be left out. */
    fun quickAnswerable(q: Question): Boolean {
        val item = q.itemsList.firstOrNull() ?: return false
        return item.optionsList.isNotEmpty() && !item.multiSelect && !item.secret && q.itemsList.drop(1).all { it.optional }
    }
}

/** Who a notice is from, as the conversation notification files it (a port of NoticeAvatar.senderID). */
fun noticeSenderId(n: Notice): String = when (n.kind) {
    "her" -> "her:${n.machineId}:${n.botId.ifEmpty { "her" }}:${n.herKind}"
    "pairing" -> "pairing"
    "session_started" -> "handoff:${n.grant}:${n.agent}"
    else -> "agent:${n.agent.ifEmpty { "hermesh" }}"
}
