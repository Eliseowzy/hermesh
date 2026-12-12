package io.hermesh.her

import io.hermesh.kit.trimSpaces
import java.time.Instant

// The conversation with Her as the Mac's Her entry draws it (her-client's botChat.ts): the owner's messages, and each
// message Her sent with send_to_user (words, files, a question, or a secure card), in the order they were sent, with
// what a sub-agent told the owner, which reads the same, a card for each coding session she started or worked on,
// where she last did (docs/her-team.md §4.4), one for the team's work she counted (§6.3), and a failure where a task
// failed. What else Her did and wrote for herself never shows. An approval is no part of it: it waits above the
// composer.

const val sendToUser = "send_to_user"

/** The mesh tool that starts a coding session (docs/her-mesh.md §4.2). */
const val sessionStart = "session_start"

/** The mesh tools that ask more of a session she started or works on: its card follows them. */
internal val sessionAsks = setOf("session_send", "session_answer")

/** The mesh tool that counts the team's work (docs/her-team.md §6.3). */
const val workSummary = "work_summary"

/** The tool that makes and changes routines (bot-mode-design §6.21). */
const val manageRoutine = "manage_routine"

/** A row of the conversation. */
data class HerItem(
    val key: String,
    /** When it was sent (ms). */
    val ts: Double,
    val kind: Kind,
    /** The routine's run whose report this message passes on. */
    val source: HerRoutineSource? = null,
    /**
     * What the owner's message replies to or marks, in the order it was sent (docs/her-reply.md,
     * docs/message-select-reply.md §5.4).
     */
    val replies: List<HerReply> = emptyList(),
) {
    /** The first of them: what a message of one reply replies to. */
    val reply: HerReply? get() = replies.firstOrNull()

    val id: String get() = key

    sealed class Kind {
        /**
         * The owner's: its words, its pictures, the files it names (where they were uploaded on the machine). queued:
         * sent while Her was busy, not in the conversation yet.
         */
        data class User(val text: String, val images: List<HerImage>, val files: List<String>, val queued: Boolean) : Kind()

        /** Words from Her, in Markdown. */
        data class Her(val text: String) : Kind()

        /** Files and pictures Her sent, with her words if she had any. */
        data class Attachment(val files: List<HerFile>, val text: String?) : Kind()

        /** A question, with answers to tap if they can be listed; open: they can still be tapped. */
        data class Question(val text: String, val options: List<String>, val open: Boolean) : Kind()

        /** A secure card her made for the owner to answer (as send_to_user's result carries it), with Her's words if any. */
        data class Card(val card: JSON, val text: String?) : Kind()

        /** A task that failed; last: none ran since. */
        data class Failure(val failure: HerFailure, val last: Boolean) : Kind()

        /** A message this device keeps until the machine is back (HerSend); error: why the last try failed. */
        data class Waiting(val id: String, val text: String, val files: List<String>, val error: String) : Kind()

        /** A message this app is sending (HerSend has not answered), or couldn't: refused says why. */
        data class Sending(val id: String, val text: String, val images: List<HerImage>, val files: List<String>, val refused: String?) : Kind()

        /** Her's onboarding while no model works there (HerOnboarding). */
        data object Onboarding : Kind()

        /** A coding session Her started, where she last had to do with it: one row a session. */
        data class Session(val started: HerStarted) : Kind()

        /** The team's work over some days, as Her counted it for the owner. */
        data class Work(val work: HerWork) : Kind()

        /** What Her did to a routine, as a line of its own. */
        data class Routine(val change: HerRoutineChange) : Kind()
    }

    /** Drawn as the owner's: on the right. */
    val isOwner: Boolean get() = kind is Kind.User || kind is Kind.Waiting

    companion object {
        /** Swift's init(key:ts:kind:source:reply:replies:): one reply, or several. */
        fun of(key: String, ts: Double, kind: Kind, source: HerRoutineSource? = null, reply: HerReply? = null, replies: List<HerReply> = emptyList()) =
            HerItem(key, ts, kind, source, replies.ifEmpty { listOfNotNull(reply) })
    }
}

data class HerImage(
    val mime: String,
    /** Base64. */
    val data: String,
)

/** A file Her sent, as its call's result describes it. */
data class HerFile(
    /** On the machine, absolute. */
    val path: String,
    val name: String,
    val size: Long,
    /** One that shows as a picture. */
    val image: Boolean,
    /**
     * The copy her kept of it as it was when sent (docs/her-deliverables.md §4.1), absolute. Null from a her that keeps
     * none, and for a file too large.
     */
    val snapshot: String? = null,
) {
    /** What to read of it: the copy, as it was when sent, when her kept one; else the file where it is now. */
    val source: String get() = snapshot ?: path
}

/**
 * A coding session Her started or works on, as her session_start call's result names it (its details,
 * docs/her-team.md §6.2, or the CLI's document, docs/cli-output.md): enough to find the session, and to name it when the
 * phone holds it no more.
 */
data class HerStarted(
    val sessionID: String,
    val title: String,
    val agent: String,
    /** The machine's name. */
    val machine: String,
) {
    companion object {
        private fun of(id: String, s: JSON) = HerStarted(id, s["title"].string ?: "", s["agent"].string ?: "", s["machine"].string ?: "")

        /**
         * From a result: its details' session, or else its text, a command's document that succeeded and names one (a
         * Her Server on an older hermeshd sends no details); null when neither names a session.
         */
        fun result(r: HerResult): HerStarted? {
            if (r.details["session"].obj != null) {
                val id = r.details["session"]["session_id"].string?.takeIf { it.isNotEmpty() } ?: return null
                return of(id, r.details["session"])
            }
            val doc = runCatching { JSON.parse(r.text) }.getOrNull() ?: return null
            if (doc["ok"].bool != true) return null
            val id = doc["session"]["session_id"].string?.takeIf { it.isNotEmpty() } ?: return null
            return of(id, doc["session"])
        }

        /**
         * From news of a session (docs/her-mesh.md §6.2), its first line: `<session_news … session="…" title="…"
         * agent="…" project="machine/project" …>`, each value as Go quotes it. Null for any other text.
         */
        fun news(text: String): HerStarted? {
            if (!text.startsWith("<session_news ")) return null
            val head = text.substringBefore('\n')
            fun attr(name: String): String? {
                val at = head.indexOf(" $name=\"")
                if (at < 0) return null
                val value = StringBuilder()
                var escaped = false
                for (c in head.substring(at + name.length + 3)) {
                    when {
                        escaped -> { value.append(c); escaped = false }
                        c == '\\' -> escaped = true
                        c == '"' -> return value.toString()
                        else -> value.append(c)
                    }
                }
                return null
            }
            val id = attr("session")?.takeIf { it.isNotEmpty() } ?: return null
            val project = attr("project") ?: ""
            return HerStarted(id, attr("title") ?: "", attr("agent") ?: "", project.split('/').firstOrNull { it.isNotEmpty() } ?: project)
        }
    }
}

/** The team's work over some days, as Her's work_summary call's result details carry it (docs/her-team.md §6.3). */
data class HerWork(
    val days: Int,
    val sessions: Int,
    val done: Int,
    val turns: Int,
    val failedTurns: Int,
    val tokens: Long,
    /** Sessions at work in each hour (one day) or day. */
    val buckets: List<Int>,
    /** The busiest first. */
    val agents: List<Group>,
    val senders: List<Group>,
) {
    data class Group(
        /** The coding agent, or who sent the work: a client id, or "owner". */
        val id: String,
        val sessions: Int,
        val turns: Int,
    )

    companion object {
        /** From a result's details; null without counts. */
        fun details(d: JSON): HerWork? {
            val w = d["work"]
            if (w.obj == null) return null
            val sessions = w["sessions"].int ?: return null
            fun groups(key: String, id: String) = (w[key].array ?: emptyList()).mapNotNull { g ->
                g[id].string?.let { Group(it, g["sessions"].int ?: 0, g["turns"].int ?: 0) }
            }
            return HerWork(
                w["days"].int ?: 1, sessions, w["done"].int ?: 0, w["turns"].int ?: 0, w["failed_turns"].int ?: 0,
                (w["input_tokens"].long ?: 0) + (w["output_tokens"].long ?: 0), (w["buckets"].array ?: emptyList()).map { it.int ?: 0 },
                groups("by_agent", "agent"), groups("by_client", "client"),
            )
        }
    }
}

/** What a manage_routine call changed, as its result's details say; reading a routine changes nothing, and has none. */
data class HerRoutineChange(
    /** "create", "update", "pause", "resume" or "delete". */
    val action: String,
    val routineID: String,
    val name: String,
    val `when`: String,
    val nextRun: Instant? = null,
) {
    companion object {
        fun details(d: JSON): HerRoutineChange? {
            val action = d["action"].string ?: return null
            val id = d["routine_id"].string ?: return null
            return HerRoutineChange(action, id, d["name"].string ?: "", d["when"].string ?: "", herDate(d["next_run"]))
        }
    }
}

/** The run of a routine whose report a message passes on: the run's mail names it. */
data class HerRoutineSource(val routineID: String, val runID: String, val name: String)

/** How a tool call stands, from its result and the task under way. */
enum class CallState { DONE, FAILED, DENIED, LIVE, CANCELLED }

/** The conversation as rows, oldest first. */
fun herChat(v: HerSession): List<HerItem> {
    val results = HashMap<String, HerResult>()
    for (e in v.entries) if (e is HerEntry.Result) results[e.result.callID] = e.result
    val live = (v.live?.tools ?: emptyList()).associateBy { it.callID }
    // The last reply's calls may still run; earlier ones without a result were cancelled.
    val lastReply = v.entries.indexOfLast { it is HerEntry.Assistant }
    fun state(id: String, open: Boolean): CallState {
        results[id]?.let { r ->
            return if (r.isError) (if (live[id]?.phase == HerLiveTool.Phase.DENIED || deniedText(r.text)) CallState.DENIED else CallState.FAILED) else CallState.DONE
        }
        live[id]?.let { return if (it.phase == HerLiveTool.Phase.DENIED) CallState.DENIED else CallState.LIVE }
        return if (open) CallState.LIVE else CallState.CANCELLED
    }

    val out = ArrayList<HerItem>()
    // The run whose report the task under way passes on.
    var source: HerRoutineSource? = null
    // Each session as it was last named, and those whose news the task under way brought: their cards follow what
    // she then tells the owner.
    val named = HashMap<String, HerStarted>()
    var news = ArrayList<String>()
    // One card a session, the last: where each is in out, and those a later one took the place of. Its key stays the
    // same, so the card moves rather than is made again.
    val cards = HashMap<String, Int>()
    val gone = HashSet<Int>()
    fun card(id: String, ts: Double) {
        val s = named[id] ?: return
        cards[id]?.let { was ->
            if (ts < out[was].ts) return
            gone += was
        }
        cards[id] = out.size
        out += HerItem("session:$id", ts, HerItem.Kind.Session(s))
    }
    v.entries.forEachIndexed { i, e ->
        when (e) {
            is HerEntry.User -> {
                val mail = e.mail
                if (mail != null) {
                    // What a sub-agent told the owner reads as a message from Her.
                    if (mail.kind == "to_user") out += HerItem(e.id, e.ts, HerItem.Kind.Her(messageBody(texts(e.content))))
                    mail.routineID?.let { source = HerRoutineSource(it, mail.fromID, mail.fromName) }
                    // News comes from its session (hermeshd's herNews): its words are read only to name one not named yet.
                    if (mail.kind == "news") {
                        val id = mail.fromID
                        if (named[id] == null) HerStarted.news(texts(e.content))?.takeIf { it.sessionID == id }?.let { named[id] = it }
                        if (named[id] != null && id !in news) news += id
                    }
                } else {
                    out += HerItem(e.id, e.ts, ownerKind(e.content, queued = false), replies = ownerReplies(e.content))
                    source = null
                    news = ArrayList()
                }
            }
            is HerEntry.Assistant -> {
                val at = e.ts + e.duration
                // Sent when the reply that called send_to_user ended.
                for (c in e.calls) {
                    val (targetName, targetArgs) = herCallTarget(c.name, c.args)
                    val r = results[c.id]
                    if (c.name == sendToUser) {
                        val kind = delivered(c, state(c.id, v.live != null && i == lastReply), r)
                        if (kind != null) {
                            out += HerItem(c.id, at, kind, source)
                            // What she tells the owner of news: the card of its session under it.
                            for (id in news) card(id, at)
                        }
                        continue
                    }
                    val ok = r != null && !r.isError
                    val change = if (c.name == manageRoutine && ok) HerRoutineChange.details(r!!.details) else null
                    val started = if (change == null && targetName == sessionStart && ok) HerStarted.result(r!!) else null
                    when {
                        change != null -> out += HerItem("routine:${c.id}", at, HerItem.Kind.Routine(change))
                        started != null -> {
                            // A session she started: a call that was refused, failed or never ran started none.
                            named[started.sessionID] = started
                            card(started.sessionID, at)
                        }
                        targetName in sessionAsks && ok && targetArgs["session_id"].string != null -> {
                            // More asked of a session: its card comes down here. The result is read only to name one not named yet.
                            val id = targetArgs["session_id"].string!!
                            if (named[id] == null) HerStarted.result(r!!)?.takeIf { it.sessionID == id }?.let { named[id] = it }
                            card(id, at)
                        }
                        targetName == workSummary && ok -> HerWork.details(r!!.details)?.let { out += HerItem(c.id, at, HerItem.Kind.Work(it)) }
                    }
                }
            }
            is HerEntry.TaskEnd -> {
                if (e.outcome == "failed" && e.error != null) out += HerItem("end:$i", e.ts, HerItem.Kind.Failure(e.error, last = false))
                source = null
                news = ArrayList()
            }
            else -> {}
        }
    }
    if (v.live == null && v.failure != null) {
        val i = out.indexOfLast { it.kind is HerItem.Kind.Failure }
        if (i >= 0) out[i] = out[i].copy(kind = (out[i].kind as HerItem.Kind.Failure).copy(last = true))
    }
    // One that joined the conversation keeps its id there.
    for (q in v.queued) if (out.none { it.key == q.id }) out += HerItem(q.id, q.ts, ownerKind(q.content, queued = true), replies = ownerReplies(q.content))
    val kept = if (gone.isEmpty()) out else out.filterIndexed { i, _ -> i !in gone }
    // In the order things were sent; the same time keeps the history's order (a stable sort).
    val sorted = kept.sortedBy { it.ts }.toMutableList()
    // The latest question can be answered until the owner says anything.
    for (i in sorted.indices.reversed()) {
        val k = sorted[i].kind
        if (k is HerItem.Kind.User) break
        if (k is HerItem.Kind.Question) {
            sorted[i] = sorted[i].copy(kind = k.copy(open = true))
            break
        }
    }
    return sorted
}

/**
 * What a send_to_user call sent the owner. Words and questions show from the call's start (failed, refused and
 * cancelled ones did not reach them); files and cards once her let them through.
 */
internal fun delivered(c: HerCall, state: CallState, result: HerResult?): HerItem.Kind? {
    if (state != CallState.DONE && state != CallState.LIVE) return null
    val text = c.args["text"].text
    // Without a type, what a call carries says what it is.
    fun some(key: String) = !(c.args[key].array ?: emptyList()).isEmpty()
    return when (c.args["type"].string ?: if (some("files")) "attachment" else if (some("options")) "question" else "text") {
        "card" -> {
            val card = if (state == CallState.DONE) result?.details?.get("card") ?: JSON.Null else JSON.Null
            if (card.isNull) null else HerItem.Kind.Card(card, text)
        }
        "attachment" -> {
            val files = if (state == CallState.DONE) filesOf(result) else emptyList()
            if (files.isEmpty()) null else HerItem.Kind.Attachment(files, text)
        }
        "question" -> {
            val options = (c.args["options"].array ?: emptyList()).mapNotNull { o -> o["label"].string?.let(::trimSpaces) }
            text?.let { HerItem.Kind.Question(it, options, open = false) }
        }
        else -> text?.let { HerItem.Kind.Her(it) }
    }
}

/** The files of a message of files, from its result's details. */
private fun filesOf(r: HerResult?): List<HerFile> = (r?.details?.get("files")?.array ?: emptyList()).mapNotNull { f ->
    f["path"].string?.let { HerFile(it, baseName(it), f["size"].long ?: 0, f["image"].bool == true, f["snapshot"].string?.takeIf { s -> s.isNotEmpty() }) }
}

/**
 * The owner's message: its words, pictures and the files it names, either way they name them. What it replies to is
 * no part of its words (ownerReply).
 */
internal fun ownerKind(content: List<HerUserContent>, queued: Boolean): HerItem.Kind.User {
    val words = ArrayList<String>()
    var files = ArrayList<String>()
    val images = ArrayList<HerImage>()
    for (c in content) {
        when (c) {
            is HerUserContent.Text -> {
                val paths = attachedPaths(c.text)
                if (paths != null) files += paths else if (herReply(c.text) == null) words += c.text
            }
            is HerUserContent.Image -> images += HerImage(c.mime, c.data)
        }
    }
    var text = words.joinToString("\n")
    if (files.isEmpty()) {
        val (t, f) = splitAttached(text)
        text = t
        files = ArrayList(f)
    }
    return HerItem.Kind.User(text, images, files, queued)
}

/** What the owner's message replies to or marks, in order, when it says so. */
internal fun ownerReplies(content: List<HerUserContent>): List<HerReply> =
    content.mapNotNull { if (it is HerUserContent.Text) herReply(it.text) else null }

/**
 * What a message replies to or marks: an earlier message of the conversation, or a part of one (docs/her-reply.md,
 * docs/message-select-reply.md §5.4).
 */
data class HerReply(
    /** The quoted message's row key: the owner's message's id, or the id of her send_to_user call. */
    val ref: String,
    /** The quoted message is the owner's own. */
    val own: Boolean,
    val text: String,
    /** Text is a part of the message. */
    val partial: Boolean,
    /** What the owner wrote about the words; may be empty. */
    val note: String = "",
    /** Added with 标记 (true) or with Reply. */
    val mark: Boolean = false,
)

private fun refChar(c: Char) = c in '0'..'9' || c in 'A'..'Z' || c in 'a'..'z' || c == '_' || c == ':' || c == '.' || c == '-'

/**
 * The reply a text block tells her of, as the core writes it after the owner's words (its replyBlock, §4.1): the
 * conversation shows it as a quote. Null for any other text; both run the cases in internal/owner/testdata/her_reply.json.
 */
fun herReply(block: String): HerReply? {
    val lines = block.split("\n").toMutableList()
    if (lines.size < 4 || lines.removeAt(lines.size - 1) != "</resource>") return null
    val open = lines.removeAt(0)
    val head = lines.removeAt(0)
    val before = "<resource uri=\"her-reply:"
    val after = "\">"
    if (!open.startsWith(before) || !open.endsWith(after) || open.length <= before.length + after.length) return null
    val ref = open.substring(before.length, open.length - after.length)
    if (!ref.all(::refChar) || ref.length > 128) return null
    // "Replying to …" for a reply, "A note on …" for a mark (docs/message-select-reply.md §5.4).
    val mark = head.startsWith("A note on ")
    fun said(whose: String, how: String) = "${if (mark) "A note on" else "Replying to"} this earlier message of $whose, quoted in $how:"
    val own = head == said("mine", "part") || head == said("mine", "full")
    val partial = head == said("yours", "part") || head == said("mine", "part")
    if (!own && !partial && head != said("yours", "full")) return null
    // The quoted lines, then what the owner wrote about them, if anything: the rest of the block.
    val quoted = lines.takeWhile { it == ">" || it.startsWith("> ") }
    val rest = lines.drop(quoted.size)
    if (quoted.isEmpty()) return null
    var note = ""
    rest.firstOrNull()?.let { first ->
        if (!first.startsWith("My note: ")) return null
        note = (listOf(first.removePrefix("My note: ")) + rest.drop(1)).joinToString("\n")
        if (note.isEmpty()) return null
    }
    return HerReply(ref, own, quoted.joinToString("\n") { it.drop(2) }, partial, note, mark)
}

/** How much of a message a reply quotes, in characters (the core cuts at the same length). */
private const val replyMax = 2000

/** The reply to the message `ref`: the words `selected` in it, or all of `whole`. */
fun herQuote(ref: String, own: Boolean, whole: String, selected: String? = null): HerReply {
    val full = whole.trim()
    var text = (selected ?: full).trim()
    var partial = text != full
    if (text.codePointCount(0, text.length) > replyMax) {
        text = text.substring(0, text.offsetByCodePoints(0, replyMax)).trim() + "…"
        partial = true
    }
    return HerReply(ref, own, text, partial)
}

private val reCode = Regex("`+([^`]+?)`+")
private val reLink = Regex("!?\\[([^\\]]*)]\\([^)]*\\)")
private val reAutolink = Regex("<((?:https?|mailto):[^>\\s]+)>")
private val reStrong = Regex("(\\*\\*|__)(?=\\S)(.+?)(?<=\\S)\\1")
private val reStar = Regex("\\*(?=[^\\s*])(.+?)(?<=[^\\s*])\\*")
private val reUnderscore = Regex("(?<![\\p{L}\\p{N}_])_(?=[^\\s_])(.+?)(?<=[^\\s_])_(?![\\p{L}\\p{N}_])")
private val reStrike = Regex("~~(?=\\S)(.+?)(?<=\\S)~~")
private val reEscape = Regex("\\\\([!-/:-@\\[-`{-~])")

/**
 * A message's Markdown as plain words: the marks of emphasis, code and links gone, its lines and list marks as
 * written. What a quote's card shows of a whole message, and what Select Text offers to select from. (Swift reads it
 * with Foundation's inline-only Markdown; this does the same for what messages hold.)
 */
fun herPlainText(markdown: String): String {
    // Code spans keep what is in them as written: set them aside first.
    val codes = ArrayList<String>()
    var s = reCode.replace(markdown) { codes += it.groupValues[1].trim(); "\u0000${codes.size - 1}\u0000" }
    // An escaped mark is the mark itself, never the start or end of emphasis: set it aside too.
    s = reEscape.replace(s) { codes += it.groupValues[1]; "\u0000${codes.size - 1}\u0000" }
    s = reLink.replace(s) { it.groupValues[1] }
    s = reAutolink.replace(s) { it.groupValues[1] }
    repeat(2) {
        s = reStrong.replace(s) { it.groupValues[2] }
        s = reStrike.replace(s) { it.groupValues[1] }
        s = reStar.replace(s) { it.groupValues[1] }
        s = reUnderscore.replace(s) { it.groupValues[1] }
    }
    return Regex("\u0000(\\d+)\u0000").replace(s) { codes[it.groupValues[1].toInt()] }
}

internal fun texts(content: List<HerUserContent>): String =
    content.mapNotNull { (it as? HerUserContent.Text)?.text }.joinToString("\n")

private val reDenied = Regex("^(denied|rejected) by (the )?user", RegexOption.IGNORE_CASE)

/** A refusal's result: her answers a denied call with an error result. */
internal fun deniedText(text: String): Boolean = reDenied.containsMatchIn(text)

/** A message's own words: the mail's text without its agent_message or sent_to_user wrapper. */
internal fun messageBody(text: String): String {
    val t = text.trim()
    for (tag in listOf("agent_message", "sent_to_user")) {
        if (!(t.startsWith("<$tag") && t.endsWith("</$tag>"))) continue
        val open = t.indexOf('>')
        if (open < 0) break
        val end = t.length - (tag.length + 3)
        return if (open + 1 <= end) t.substring(open + 1, end).trim() else ""
    }
    return t
}

/** A path's last part, a Mac's or a PC's. */
fun baseName(path: String): String = path.split('/', '\\').lastOrNull { it.isNotEmpty() } ?: path

// What a message names

private const val attached = "Attached files:\n"
private const val attachedWithWorkbooks =
    "Attached files. For XLSX and XLSM workbooks, use the deferred doc tools (doc_open, then doc_read) instead of unpacking them or parsing them with shell/Python:\n"

private fun attachedPaths(text: String): List<String>? {
    for (prefix in listOf(attachedWithWorkbooks, attached)) {
        if (text.startsWith(prefix)) return text.removePrefix(prefix).split('\n').filter { it.isNotEmpty() }
    }
    return null
}

/**
 * A message hermeshd delivered with files (HerSend) names them after its words, "Attached files:" and a line
 * "- <path>" for each: its words, and the files' paths on the machine.
 */
fun splitAttached(text: String): Pair<String, List<String>> {
    val mark = "Attached files:\n- "
    val at = text.indexOf(mark)
    if (at < 0 || !(at == 0 || text.substring(0, at).endsWith("\n\n"))) return text to emptyList()
    val words = text.substring(0, at).trim()
    val files = text.substring(at + "Attached files:".length).split("\n- ").drop(1).filter { it.isNotEmpty() }
    return words to files
}

// The task under way

/** What waits for the owner, from herPendingApproval. */
data class HerPending(val approval: HerApproval, val agent: HerAgent?, val waiting: Int)

/**
 * What waits for the owner: Her's own question or, while she may be idle, a sub-agent's (her asks them one at a time),
 * and how many wait in all.
 */
fun herPendingApproval(v: HerSession): HerPending? {
    v.live?.let { live -> live.approvals.firstOrNull()?.let { return HerPending(it, null, live.approvals.size) } }
    for (agent in v.agents) {
        if (agent.status != "running") continue
        val live = agent.view.live ?: continue
        live.approvals.firstOrNull()?.let { return HerPending(it, agent, live.approvals.size) }
    }
    return null
}

/** Her is at work: a task runs that waits for no approval, or sub-agents work. */
fun herBusy(v: HerSession): Boolean = (v.live?.approvals?.isEmpty() ?: false) || v.agents.any { it.status == "running" }

/**
 * Who the busy bubble names (her-client's busyBubble, docs/her-team.md §15.6): Her, while she answers, and her
 * sub-agents at work that wait for nobody, the one that started last first. Only who, never what they are doing.
 */
data class HerBusyBubble(val her: Boolean, val agents: List<Agent>) {
    data class Agent(
        /** Its id, to open its record. */
        val id: String,
        /** What it is called, as an approval names it. */
        val name: String,
    )
}

/** What Her's name tag says in place of her name while she answers (never while waiting for approval). */
enum class HerStatus { TYPING, COMPACTING, RETRYING }

/** Her's own capsule status (her-client's herStatus): null while idle or waiting for approval. */
fun herStatus(v: HerSession, now: Double = System.currentTimeMillis().toDouble()): HerStatus? {
    val live = v.live ?: return null
    if (live.approvals.isNotEmpty()) return null
    val retryAt = live.retryAt
    if (retryAt != null && now - retryAt > 10_000) return HerStatus.RETRYING
    if (live.compacting != null) return HerStatus.COMPACTING
    return HerStatus.TYPING
}

/** Null when nothing is at work, and while Her waits for the owner: an approval in the composer's place says so. */
fun herBusyBubble(v: HerSession): HerBusyBubble? {
    v.live?.let { if (it.approvals.isNotEmpty()) return null }
    val agents = v.agents.filter { it.status == "running" && (it.view.live?.approvals?.isEmpty() ?: true) }
        .sortedByDescending { it.since }
        .map { HerBusyBubble.Agent(it.id, it.description.ifEmpty { it.name }) }
    return if (v.live != null || agents.isNotEmpty()) HerBusyBubble(v.live != null, agents) else null
}

/** The op that answers an approval: Her's own, or a sub-agent's. */
fun herApprovalOp(a: HerApproval, agent: HerAgent?, decision: JSON): JSON =
    if (agent != null) JSON.obj("type" to "agent_approval", "agent" to agent.id, "call_id" to a.callID, "decision" to decision)
    else JSON.obj("type" to "approval", "call_id" to a.callID, "decision" to decision)

/** The tool a call runs: itself, or the one call_tool names, with that tool's arguments. */
fun herCallTarget(name: String, args: JSON): Pair<String, JSON> {
    if (name == "call_tool") args["name"].string?.let { return it to args["arguments"] }
    return name to args
}

/** What a call does, when her has not said (tool_started): from her built-in tools' names. */
fun herToolCategory(name: String): String = when (name) {
    "bash" -> "execute"
    "read" -> "read"
    "write", "edit" -> "edit"
    "grep", "find", "ls", "web_search" -> "search"
    else -> "other"
}

private val toolVerbs = setOf("read", "write", "edit", "grep", "find", "ls", "fetch", "search", "open")

/** What a call acted on, without its tool's name in front: "read src/main.rs" is "src/main.rs" (the verb says it reads). */
fun herToolObject(name: String, title: String, category: String): String {
    if (category == "execute") return title
    val space = title.indexOf(' ')
    if (space < 0) return title
    val first = title.substring(0, space)
    return if (first == name || first in toolVerbs) trimSpaces(title.substring(space)) else title
}

/** The project a `mesh <machine>/<project>` rule remembers (docs/her-mesh.md §5): the choice names it, not the raw rule. */
fun herMeshProject(rule: List<String>?): String? = if (rule != null && rule.size == 2 && rule[0] == "mesh") rule[1] else null

private val reTrailingSpace = Regex("\\s+$")

/**
 * A summary of several lines ("Start Codex in homemini/hermesh", then the prompt): its first line is the question, the
 * rest shows under it. Null for a summary of one line.
 */
fun herSummaryParts(summary: String): Pair<String, String>? {
    val cut = summary.indexOf('\n')
    if (cut < 0) return null
    val title = trimSpaces(summary.substring(0, cut))
    val body = reTrailingSpace.replace(summary.substring(cut).trimStart('\n'), "")
    return if (title.isEmpty() || body.isEmpty()) null else title to body
}

/**
 * What an approval shows of the call it asks about: the command, the change as removed and added lines, what it
 * writes, or the arguments. Long ones are cut at `max` lines, with how many more there were.
 */
sealed class HerApprovalPreview {
    data class Command(val command: String) : HerApprovalPreview()
    data class Diff(val lines: List<Pair<Char, String>>, val more: Int) : HerApprovalPreview()
    data class Content(val lines: List<String>, val more: Int) : HerApprovalPreview()
    data class Args(val text: String) : HerApprovalPreview()
}

fun herApprovalPreview(a: HerApproval, max: Int = 12): HerApprovalPreview {
    val (name, args) = herCallTarget(a.name, a.args)
    // A text's lines; the newline that ends its last line starts no line of its own.
    fun lines(s: String) = s.removeSuffix("\n").split("\n")
    if (name == "bash") return HerApprovalPreview.Command(args["command"].string ?: a.summary)
    if (name == "edit") args["edits"].array?.let { edits ->
        val all = ArrayList<Pair<Char, String>>()
        for (e in edits) {
            all += lines(e["old_text"].string ?: "").map { '-' to it }
            all += lines(e["new_text"].string ?: "").map { '+' to it }
        }
        return HerApprovalPreview.Diff(all.take(max), maxOf(0, all.size - max))
    }
    val text = (if (name == "write") args["content"] else if (name == "browser_eval") args["expression"] else JSON.Null).string
    if (text != null) {
        val all = lines(text)
        return HerApprovalPreview.Content(all.take(max), maxOf(0, all.size - max))
    }
    return HerApprovalPreview.Args(a.summary.ifEmpty { args.encoded() })
}
