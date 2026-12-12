package io.hermesh.her

import io.hermesh.kit.trimSpaces

// The work Her sent out, as the Progress page shows it (docs/her-team.md §15, her-client's progress.ts): for each
// thing the owner said to her, the sub-agents she started for that (the phone shows each as a post of its own, with
// what set it off at its foot); a sub-agent's post; and its record, everything it thought, said and called, in order.
// Coding sessions she started on the mesh are not her progress: the sessions' own pages hold them (§15, 2026-11-16).
// Worked out from the conversation the app already follows, sub-agents' own conversations included (their
// agent_events), so the page asks her for nothing more.

// The groups

/** A sub-agent Her started: the spawn_agent call, and the agent as it is now (once agent_started came). */
data class HerLaunch(
    val callID: String,
    /** Its handle: how Her addresses it. */
    val name: String,
    /** What the user sees for it; empty for calls from before it had one. */
    val description: String,
    val task: String,
    val agent: HerAgent?,
)

sealed class HerProgressTask {
    data class Agent(val launch: HerLaunch) : HerProgressTask()

    /** The call that started it. */
    val id: String
        get() = when (this) {
            is Agent -> launch.callID
        }
}

/** What set a group's work off. earlier: the calls that started these agents are on a page of the history not read yet. */
sealed class HerProgressParent {
    data class User(val text: String, val ts: Double) : HerProgressParent()
    data class Routine(val name: String, val ts: Double) : HerProgressParent()
    data object Earlier : HerProgressParent()
}

data class HerProgressGroup(
    val key: String,
    val parent: HerProgressParent,
    /** What Her last told the owner since then. */
    val said: String? = null,
    val tasks: List<HerProgressTask>,
    /** The routine's run that set it off. */
    val run: HerRoutineSource? = null,
) {
    val id: String get() = key
}

/** The groups, oldest first; only what sent work out is one. */
fun herProgress(v: HerSession): List<HerProgressGroup> {
    val results = HashMap<String, HerResult>()
    for (e in v.entries) if (e is HerEntry.Result) results[e.result.callID] = e.result
    val byCall = v.agents.associateBy { it.callID }
    val lastReply = v.entries.indexOfLast { it is HerEntry.Assistant }

    val out = ArrayList<HerProgressGroup>()
    var current: HerProgressGroup? = null
    val launched = HashSet<String>()
    fun begin(g: HerProgressGroup) {
        current?.let { if (it.tasks.isNotEmpty()) out += it }
        current = g
    }
    // Work with nothing before it in what the conversation holds belongs to a message on an earlier page.
    fun add(t: HerProgressTask) {
        val c = current ?: HerProgressGroup("earlier", HerProgressParent.Earlier, tasks = emptyList())
        current = c.copy(tasks = c.tasks + t)
    }
    v.entries.forEachIndexed { i, e ->
        when (e) {
            is HerEntry.User -> {
                val mail = e.mail
                if (mail != null) {
                    // A routine's run is Her's to act on, as the owner's message is.
                    if (mail.kind == "routine") {
                        val run = mail.routineID?.let { HerRoutineSource(it, mail.fromID, mail.fromName) }
                        begin(HerProgressGroup(e.id, HerProgressParent.Routine(mail.fromName, e.ts), tasks = emptyList(), run = run))
                    }
                } else {
                    val owner = ownerKind(e.content, queued = false)
                    begin(HerProgressGroup(e.id, HerProgressParent.User(owner.text, e.ts), tasks = emptyList()))
                }
            }
            is HerEntry.Assistant -> for (c in e.calls) {
                val r = results[c.id]
                if (c.name == "spawn_agent") {
                    if (r?.isError == true) continue
                    launched += c.id
                    val agent = byCall[c.id]
                    val name = agent?.name ?: r?.details?.get("name")?.string ?: c.args["name"].string ?: "agent"
                    val said = c.args["description"].string?.trim() ?: ""
                    add(HerProgressTask.Agent(HerLaunch(c.id, name, agent?.description?.ifEmpty { null } ?: said, c.args["task"].string ?: "", agent)))
                } else if (c.name == sendToUser && current != null) {
                    val state = r?.let { if (it.isError) CallState.FAILED else CallState.DONE }
                        ?: if (v.live != null && i == lastReply) CallState.LIVE else CallState.CANCELLED
                    val text = when (val k = delivered(c, state, r)) {
                        is HerItem.Kind.Her -> k.text
                        is HerItem.Kind.Question -> k.text
                        is HerItem.Kind.Attachment -> k.text
                        is HerItem.Kind.Card -> k.text
                        else -> null
                    }
                    if (text != null) current = current!!.copy(said = text)
                }
            }
            else -> {}
        }
    }
    current?.let { if (it.tasks.isNotEmpty()) out += it }
    // Agents whose spawn calls the conversation does not hold: started before its first item.
    val orphans = v.agents.filter { it.callID !in launched }
    if (orphans.isNotEmpty()) {
        var tasks: List<HerProgressTask> = orphans.map { HerProgressTask.Agent(HerLaunch(it.callID, it.name, it.description, "", it)) }
        if (out.firstOrNull()?.parent == HerProgressParent.Earlier) tasks = tasks + out.removeAt(0).tasks
        out.add(0, HerProgressGroup("earlier", HerProgressParent.Earlier, tasks = tasks))
    }
    return out
}

// A sub-agent's card

/** How a sub-agent stands, as its card says it. waiting: it asks the owner to approve a call. */
enum class HerAgentState { STARTING, RUNNING, WAITING, DONE, FAILED, STOPPED }

fun herAgentState(l: HerLaunch): HerAgentState {
    val a = l.agent ?: return HerAgentState.STARTING
    return when (a.status) {
        "running" -> if (a.view.live?.approvals?.isEmpty() == false) HerAgentState.WAITING else HerAgentState.RUNNING
        "completed" -> HerAgentState.DONE
        "failed" -> HerAgentState.FAILED
        else -> HerAgentState.STOPPED
    }
}

/** What a sub-agent is called: what Her called the work, else its task's first sentence, else its handle. */
fun herAgentTitle(l: HerLaunch): String {
    if (l.description.isNotEmpty()) return l.description
    return plainLine(firstLine(l.task)).ifEmpty { l.name }
}

/** What a sub-agent's post in the feed shows, from one pass over its record. */
data class HerAgentPost(
    /** A line of how it goes: what it asks, why it failed, the start of its report, else its latest words or thought. */
    val words: String?,
    /** The call it is on while it works; null while it thinks. */
    val now: HerToolStep?,
    /** How many calls it made. */
    val calls: Int,
    /** The files it wrote, in the order it first wrote them. */
    val files: List<String>,
)

fun herAgentPost(l: HerLaunch): HerAgentPost {
    val a = l.agent ?: return HerAgentPost(null, null, 0, emptyList())
    fun line(s: String?): String? = s?.let { plainLine(firstLine(it)).ifEmpty { null } }
    var calls = 0
    val files = ArrayList<String>()
    var latest: String? = null
    var said: String? = null
    var last: HerStep.Kind? = null
    for (s in herSteps(a.view)) {
        when (val k = s.kind) {
            is HerStep.Kind.Tool -> {
                calls++
                val t = k.step
                if (t.category == "edit" && t.state == HerToolState.DONE && t.obj.isNotEmpty() && t.obj !in files) files += t.obj
            }
            is HerStep.Kind.Text -> {
                latest = k.text
                said = k.text
            }
            is HerStep.Kind.Thinking -> if (!k.redacted) latest = k.text
            else -> {}
        }
        last = s.kind
    }
    val state = herAgentState(l)
    val words = when (state) {
        HerAgentState.WAITING -> line(a.view.live?.approvals?.firstOrNull()?.summary)
        HerAgentState.FAILED -> line(a.error?.message ?: a.view.failure?.message)
        HerAgentState.DONE -> line(a.summary) ?: line(said)
        else -> line(latest)
    }
    var now: HerToolStep? = null
    if ((state == HerAgentState.RUNNING || state == HerAgentState.WAITING) && last is HerStep.Kind.Tool) {
        val t = last.step
        if (t.state == HerToolState.LIVE || t.state == HerToolState.AWAITING) now = t
    }
    return HerAgentPost(words, now, calls, files)
}

/** The tokens an agent used: its ended tasks', and its running task's turns so far. */
fun herAgentTokens(a: HerAgent): Int =
    a.view.entries.fold(if (a.view.live == null) 0 else a.view.liveTokens) { n, e -> if (e is HerEntry.TaskEnd) n + e.tokens else n }

/**
 * How long an agent has worked, in ms: a running one, since its round began; an ended one, its last round, as her
 * timed it, else from its first message to its last task's end (an agent of an earlier run of her).
 */
fun herAgentElapsed(a: HerAgent, now: Double): Double {
    if (a.status == "running") return maxOf(0.0, now - a.since)
    a.elapsedMs?.let { return it }
    var first: Double? = null
    var end: Double? = null
    for (e in a.view.entries) {
        when (e) {
            is HerEntry.User -> if (first == null) first = e.ts
            is HerEntry.TaskEnd -> end = e.ts
            else -> {}
        }
    }
    if (first == null || end == null) return 0.0
    return maxOf(0.0, end - first)
}

/** How many calls an agent made: its record's length, as the page counts it. */
fun herAgentCalls(a: HerAgent): Int = herSteps(a.view).count { it.kind is HerStep.Kind.Tool }

/** What Her asked an agent to do: its spawn_agent call's task, else the task in its first message. */
fun herAgentBrief(l: HerLaunch): String {
    if (l.task.isNotEmpty()) return herTaskBrief(l.task)
    val a = l.agent ?: return ""
    val first = a.view.entries.firstOrNull { it is HerEntry.User } as HerEntry.User? ?: return ""
    return herTaskBrief(texts(first.content))
}

/** The task in a sub-agent's first message (the rest is how sub-agents work). */
internal fun herTaskBrief(text: String): String {
    val t = text.trim()
    val open = t.lastIndexOf("<task>")
    val close = t.lastIndexOf("</task>")
    if (open < 0 || close < 0 || open + "<task>".length > close || !t.endsWith("</task>")) return t
    return t.substring(open + "<task>".length, close).trim()
}

/**
 * The cursor to a sub-agent's earlier history, when her can read on from it: one that names the agent
 * ("<agent id>/i<n>"). An older her gives the agent's page a cursor of the main conversation's kind, which
 * session/history would answer with the main conversation's items.
 */
fun herAgentHistoryCursor(a: HerAgent): String? = a.view.before?.takeIf { it.contains("/") }

/**
 * The sub-agents to read a page of, as earlier pages of the conversation bring their launch: her sends the history of
 * only those launched in the last items it opens on (or still running), the rest none of theirs.
 */
fun herAgentsToRead(s: HerSession): List<String> {
    val launched = s.entries.mapNotNull { (it as? HerEntry.Result)?.result?.callID }.toSet()
    return s.agents.filter { it.view.entries.isEmpty() && it.callID in launched && herAgentHistoryCursor(it) != null }.map { it.id }
}

// A sub-agent's record

/** How a tool call stands. awaiting: it waits for the owner's approval. */
enum class HerToolState { LIVE, AWAITING, DONE, FAILED, DENIED, CANCELLED }

/** A call of the record: what it is, how it went, and what it took and gave back. */
data class HerToolStep(
    val callID: String,
    val name: String,
    /** "read", "edit", "delete", "move", "search", "execute", "fetch" or "other". */
    val category: String,
    /** One line: the command, or "read <path>". */
    val title: String,
    val state: HerToolState,
    /** Its arguments as formatted JSON, when non-empty. */
    val input: String = "",
    /** Its result's text. */
    val output: String,
) {
    /** What it acted on, without its tool's name in front (Swift's `object`). */
    val obj: String get() = herToolObject(name, title, category)
}

/** A step of a conversation's record, in the order things happened. */
data class HerStep(val key: String, val kind: Kind) {
    val id: String get() = key

    sealed class Kind {
        /** A message to it: its task first, then whatever Her told it later. */
        data class Said(val text: String) : Kind()
        data class Thinking(val text: String, val redacted: Boolean) : Kind()

        /** Its own words. */
        data class Text(val text: String) : Kind()
        data class Tool(val step: HerToolStep) : Kind()

        /** A task of its that failed or was interrupted. */
        data class Ended(val outcome: String, val error: HerFailure?) : Kind()
    }
}

/**
 * A conversation's record (her-client's conversation(), cut to what a sub-agent's has): the messages to it, its
 * thoughts, words and calls in the order it made them, and where a task failed or was stopped.
 */
fun herSteps(v: HerSession): List<HerStep> {
    val results = HashMap<String, HerResult>()
    for (e in v.entries) if (e is HerEntry.Result) results[e.result.callID] = e.result
    val live = (v.live?.tools ?: emptyList()).associateBy { it.callID }
    // The last reply's calls may still run; earlier ones without a result were cancelled.
    val lastReply = v.entries.indexOfLast { it is HerEntry.Assistant }
    val seen = HashSet<String>()
    fun tool(c: HerCall, open: Boolean): HerToolStep {
        val (targetName, targetArgs) = herCallTarget(c.name, c.args)
        val d = v.descriptions[c.id] ?: herDescribe(targetName, targetArgs)
        val r = results[c.id]
        val l = live[c.id]
        val state = when {
            r != null -> if (r.isError) (if (l?.phase == HerLiveTool.Phase.DENIED || deniedText(r.text)) HerToolState.DENIED else HerToolState.FAILED) else HerToolState.DONE
            l != null -> when (l.phase) {
                HerLiveTool.Phase.DENIED -> HerToolState.DENIED
                HerLiveTool.Phase.AWAITING_APPROVAL -> HerToolState.AWAITING
                else -> HerToolState.LIVE
            }
            else -> if (open) HerToolState.LIVE else HerToolState.CANCELLED
        }
        return HerToolStep(c.id, targetName, d.category, d.title, state, targetArgs.prettyObjectString, r?.text ?: "")
    }

    val out = ArrayList<HerStep>()
    v.entries.forEachIndexed { i, e ->
        when (e) {
            is HerEntry.User -> out += HerStep(e.id, HerStep.Kind.Said(messageBody(texts(e.content))))
            is HerEntry.Assistant -> e.blocks.forEachIndexed { j, b ->
                val key = "${e.id}:$j"
                when (b) {
                    is HerBlock.Thinking -> if (b.redacted || b.text.isNotBlank()) out += HerStep(key, HerStep.Kind.Thinking(b.text, b.redacted))
                    is HerBlock.Text -> if (b.text.isNotBlank()) out += HerStep(key, HerStep.Kind.Text(b.text))
                    is HerBlock.Call -> {
                        seen += b.call.id
                        out += HerStep(b.call.id, HerStep.Kind.Tool(tool(b.call, v.live != null && i == lastReply)))
                    }
                }
            }
            // A result whose call is on an earlier page of the history.
            is HerEntry.Result -> if (e.result.callID !in seen) {
                out += HerStep(e.result.callID, HerStep.Kind.Tool(tool(HerCall(e.result.callID, e.result.toolName, JSON.Null), false)))
            }
            is HerEntry.TaskEnd -> if (e.outcome != "completed") out += HerStep("end:$i", HerStep.Kind.Ended(e.outcome, e.error))
            else -> {}
        }
    }
    return out
}

/** A tool call described as tool_started would, from her built-in tools' arguments (her-client's describe). */
internal fun herDescribe(name: String, args: JSON): HerToolDescription {
    fun str(key: String) = args[key].string ?: ""
    fun line(vararg words: String) = words.filter { it.isNotEmpty() }.joinToString(" ")
    return when (name) {
        "bash" -> {
            val command = str("command")
            val first = command.substringBefore('\n')
            HerToolDescription("execute", if (first.isEmpty()) "bash" else if (first == command) first else "$first …")
        }
        "read" -> HerToolDescription("read", line("read", str("path")))
        "write", "edit" -> HerToolDescription("edit", line(name, str("path")))
        "grep" -> HerToolDescription("search", line("grep", str("pattern")))
        "find", "ls" -> HerToolDescription("search", line(name, str("path").ifEmpty { str("pattern") }))
        "web_search" -> HerToolDescription("search", str("query").ifEmpty { name })
        else -> HerToolDescription("other", name)
    }
}

// Words

/** A text's first line that says something. */
internal fun firstLine(text: String): String = text.split('\n').map(::trimSpaces).firstOrNull { it.isNotEmpty() } ?: ""

private val reMarkdownLead = Regex("^(#{1,6}\\s+|>\\s*|[-*+]\\s+|\\d+[.)]\\s+)")
private val reMarkdownLink = Regex("!?\\[([^\\]]*)]\\([^)]*\\)")
private val reMarkdownMarks = Regex("(\\*\\*|__|~~|`)")

/** A Markdown line as plain words: heading, quote and list marks, emphasis and code marks go. */
internal fun plainLine(line: String): String {
    var s = reMarkdownLead.replace(line, "")
    s = reMarkdownLink.replace(s, "$1")
    s = reMarkdownMarks.replace(s, "")
    return trimSpaces(s)
}
