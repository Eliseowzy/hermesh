package io.hermesh.her

import kotlin.test.Test
import kotlin.test.assertEquals
import kotlin.test.assertIs
import kotlin.test.assertNull
import kotlin.test.assertTrue

// The Progress page's groups, cards and records (docs/her-team.md §15): what the owner said, and under it the
// sub-agents Her started for it, each as it stands now, with its whole record. Coding sessions she started are not
// her progress.

private val usage = j("per_model" to j("p/m" to j("input" to 100, "output" to 20, "cache_read" to 0, "cache_write" to 0)))

private fun spawn(id: String, name: String, description: String, task: String = "Do it."): JSON =
    call(id, "spawn_agent", j("name" to name, "description" to description, "task" to task))

private fun inner(seq: Int, agent: String, n: Int, vararg event: Pair<String, Any?>): JSON {
    val e = linkedMapOf(*event)
    e["seq"] = n
    if ("ts" !in e) e["ts"] = 1000 * seq
    return j("seq" to seq, "ts" to 1000 * seq, "type" to "agent_event", "agent_id" to agent, "event" to JSON.of(e))
}

private fun HerProgressTask.launch(): HerLaunch = assertIs<HerProgressTask.Agent>(this).launch

class ProgressTest {
    @Test fun eachThingTheOwnerSaidHeadsTheWorkHerSentOutForIt() {
        val v = snapshot(
            listOf(
                said("u1", "准备周报", 1000.0),
                reply("a1", listOf(call("c9", "send_to_user", j("text" to "分两路去办。")), spawn("c1", "data", "整理数据"), spawn("c2", "rivals", "", task = "**看竞品**的定价。\n整理成表。")), 2000.0),
                result("c9"), result("c1", details = j("agent_id" to "ag1", "name" to "data")), result("c2", details = j("agent_id" to "ag2", "name" to "rivals")),
                j("type" to "task_end", "task_id" to "t1", "outcome" to "completed", "ts" to 2100),
                said("u2", "今天天气怎么样", 3000.0),
                reply("a2", listOf(call("c8", "send_to_user", j("text" to "晴。"))), 3100.0), result("c8"),
                said("u3", "把 relay 的测试修一下", 4000.0),
                reply("a3", listOf(call("c3", "call_tool", j("name" to "session_start", "arguments" to j("prompt" to "fix it")))), 4100.0),
                result("c3", details = j("session" to j("session_id" to "S1", "title" to "修测试", "agent" to "claude", "machine" to "MacBook"))),
            ),
            agents = a(j("agent_id" to "ag1", "name" to "data", "description" to "整理数据", "call_id" to "c1", "status" to "running", "since" to 2000, "transcript" to j("items" to a()))),
        )
        val groups = herProgress(v)
        assertEquals(listOf("u1"), groups.map { it.key }, "what sent nothing out, or a coding session only, is no group")
        assertEquals(HerProgressParent.User("准备周报", 1000.0), groups[0].parent)
        assertEquals("分两路去办。", groups[0].said)
        val first = groups[0].tasks[0].launch()
        val second = groups[0].tasks[1].launch()
        assertEquals("ag1", first.agent?.id)
        assertEquals(HerAgentState.RUNNING, herAgentState(first))
        assertEquals("整理数据", herAgentTitle(first))
        // Its agent_started has not come: it is starting, and goes by its task's first line.
        assertNull(second.agent)
        assertEquals(HerAgentState.STARTING, herAgentState(second))
        assertEquals("看竞品的定价。", herAgentTitle(second))
    }

    @Test fun aSubAgentsCardAndRecordFollowItsOwnConversation() {
        val v = snapshot(listOf(said("u1", "go", 1000.0), reply("a1", listOf(spawn("c1", "data", "整理数据", task = "Sum the tables.")), 2000.0)), task = j("task_id" to "t1", "turn" to 1), seq = 10)
        fun launch(): HerLaunch = herProgress(v).first().tasks.first().launch()
        assertEquals(HerAgentPost(null, null, 0, emptyList()), herAgentPost(launch()))

        v.apply(j("seq" to 11, "ts" to 5000, "type" to "agent_started", "agent_id" to "ag1", "name" to "data", "description" to "整理数据", "call_id" to "c1", "session_file" to "/a"))
        v.apply(inner(12, "ag1", 1, "type" to "task_started", "task_id" to "x"))
        v.apply(
            inner(
                13, "ag1", 2, "type" to "message_completed", "message_id" to "x1",
                "message" to j("role" to "user", "ts" to 6000, "content" to a(j("type" to "text", "text" to "You are a sub-agent.\n<task>\nSum the tables.\n</task>"))),
            ),
        )
        v.apply(
            inner(
                14, "ag1", 3, "type" to "message_completed", "message_id" to "x2",
                "message" to j("role" to "assistant", "ts" to 7000, "content" to a(j("type" to "thinking", "text" to "先看表头。\n再算。"), call("k1", "read", j("path" to "a.csv")))),
            ),
        )
        v.apply(inner(15, "ag1", 4, "type" to "tool_started", "call_id" to "k1", "name" to "read", "category" to "read", "title" to "read a.csv"))
        v.apply(inner(16, "ag1", 5, "type" to "turn_completed", "task_id" to "x", "turn" to 1, "usage" to j("input" to 100, "output" to 20, "cache_read" to 0, "cache_write" to 0)))
        var ag = launch().agent!!
        assertEquals("c1", ag.callID)
        assertEquals(5000.0, ag.since)
        assertEquals(HerAgentState.RUNNING, herAgentState(launch()))
        // Its post: its latest thought, and the call it is on.
        val post = herAgentPost(launch())
        val now = post.now!!
        assertEquals("先看表头。", post.words)
        assertEquals(1, post.calls)
        assertEquals(listOf("read a.csv", "a.csv", "read"), listOf(now.title, now.obj, now.category))
        assertEquals(HerToolState.LIVE, now.state)
        assertEquals(120, herAgentTokens(ag), "its running task's turns count already")
        assertEquals(4200.0, herAgentElapsed(ag, now = ag.since + 4200))
        assertEquals("Sum the tables.", herAgentBrief(launch()))

        // It asks: the post says what, and the record's call waits.
        v.apply(inner(17, "ag1", 6, "type" to "approval_requested", "call_id" to "k1", "name" to "read", "args" to j(), "summary" to "读取 a.csv\n在项目外"))
        assertEquals(HerAgentState.WAITING, herAgentState(launch()))
        assertEquals("读取 a.csv", herAgentPost(launch()).words)
        assertEquals(HerToolState.AWAITING, herAgentPost(launch()).now?.state)
        assertEquals(
            HerStep.Kind.Tool(HerToolStep("k1", "read", "read", "read a.csv", HerToolState.AWAITING, "{\n  \"path\" : \"a.csv\"\n}", "")),
            herSteps(launch().agent!!.view).last().kind,
        )

        v.apply(inner(18, "ag1", 7, "type" to "approval_resolved", "call_id" to "k1", "decision" to j("type" to "approve")))
        v.apply(
            inner(
                19, "ag1", 8, "type" to "tool_completed", "call_id" to "k1",
                "result" to j("call_id" to "k1", "tool_name" to "read", "is_error" to false, "content" to a(j("type" to "text", "text" to "wau,dau"))),
            ),
        )
        v.apply(
            inner(
                20, "ag1", 9, "type" to "message_completed", "message_id" to "x3",
                "message" to j("role" to "assistant", "ts" to 9000, "content" to a(j("type" to "text", "text" to "**周活** 多了 12%。\n表在附件里。"))),
            ),
        )
        v.apply(inner(21, "ag1", 10, "type" to "task_completed", "task_id" to "x", "usage" to usage, "ts" to 40_000))
        v.apply(j("seq" to 22, "ts" to 41_000, "type" to "agent_status", "agent_id" to "ag1", "name" to "data", "status" to "completed", "summary" to "**周活** 多了 12%。", "elapsed_ms" to 30_000))
        ag = launch().agent!!
        assertEquals(HerAgentState.DONE, herAgentState(launch()))
        assertEquals(HerAgentPost("周活 多了 12%。", null, 1, emptyList()), herAgentPost(launch()))
        assertEquals(30_000.0, herAgentElapsed(ag, now = 0.0))
        assertEquals(120, herAgentTokens(ag))
        assertEquals(1, herAgentCalls(ag))
        // Its record: the task, its thought, its call with what came back, its words.
        assertEquals(
            listOf(
                HerStep.Kind.Said("You are a sub-agent.\n<task>\nSum the tables.\n</task>"),
                HerStep.Kind.Thinking("先看表头。\n再算。", redacted = false),
                HerStep.Kind.Tool(HerToolStep("k1", "read", "read", "read a.csv", HerToolState.DONE, "{\n  \"path\" : \"a.csv\"\n}", "wau,dau")),
                HerStep.Kind.Text("**周活** 多了 12%。\n表在附件里。"),
            ),
            herSteps(ag.view).map { it.kind },
        )

        // A round that failed says why, in the post and in the record.
        v.apply(inner(23, "ag1", 11, "type" to "task_started", "task_id" to "y"))
        v.apply(inner(24, "ag1", 12, "type" to "task_failed", "task_id" to "y", "error" to j("kind" to "provider", "message" to "模型没有回应"), "ts" to 50_000))
        v.apply(j("seq" to 25, "ts" to 51_000, "type" to "agent_status", "agent_id" to "ag1", "name" to "data", "status" to "failed", "error" to j("kind" to "provider", "message" to "模型没有回应")))
        assertEquals(HerAgentState.FAILED, herAgentState(launch()))
        assertEquals("模型没有回应", herAgentPost(launch()).words)
        assertEquals(HerStep.Kind.Ended("failed", launch().agent!!.error), herSteps(launch().agent!!.view).last().kind)
    }

    @Test fun aSubAgentsPostNamesTheFilesItWroteOnceEach() {
        val items = a(
            said("x0", "You are a sub-agent.\n<task>\nWrite it.\n</task>", 1000.0),
            reply(
                "x1",
                listOf(call("k1", "write", j("path" to "out/周报.md")), call("k2", "edit", j("path" to "out/周报.md")), call("k3", "edit", j("path" to "b.txt")), call("k4", "read", j("path" to "c.txt"))),
                2000.0,
            ),
            result("k1"), result("k2"), result("k3", error = true), result("k4"),
            j("type" to "message", "message_id" to "x2", "message" to j("role" to "assistant", "ts" to 3000, "content" to a(j("type" to "text", "text" to "写好了。")))),
        )
        val v = snapshot(
            listOf(said("u1", "go", 500.0), reply("a1", listOf(spawn("c1", "w", "写周报")), 600.0)),
            agents = a(j("agent_id" to "ag1", "name" to "w", "description" to "写周报", "call_id" to "c1", "status" to "completed", "since" to 4000, "transcript" to j("items" to items))),
        )
        // What failed wrote nothing; a read is no file of its.
        assertEquals(HerAgentPost("写好了。", null, 4, listOf("out/周报.md")), herAgentPost(herProgress(v).first().tasks.first().launch()))
    }

    @Test fun agentsOfEarlierPagesAreAGroupOfTheirOwnAndTheirHistoryIsReadByTheirCursor() {
        val old = j(
            "agent_id" to "ag0", "name" to "old", "description" to "旧的活", "call_id" to "c0", "status" to "completed", "since" to 5000,
            "transcript" to j("items" to a(said("m2", "second", 2000.0), j("type" to "task_end", "task_id" to "t", "outcome" to "completed", "ts" to 9000, "usage" to usage)), "before" to "ag0/i4"),
        )
        val v = HerSession.snapshot(
            j(
                "session" to info, "last_seq" to 10, "transcript" to j("items" to a(said("u1", "go", 1000.0), reply("a1", listOf(spawn("c1", "data", "整理数据")), 2000.0)), "before" to "i7"),
                "active_task" to null, "usage" to j("per_model" to j()), "queued" to a(), "agents" to a(old),
            ),
        )!!
        val groups = herProgress(v)
        assertEquals(listOf("earlier", "u1"), groups.map { it.key })
        assertEquals(HerProgressParent.Earlier, groups[0].parent)
        assertEquals(listOf("c0"), groups[0].tasks.map { it.id })
        val agent = v.agents[0]
        assertEquals("ag0/i4", herAgentHistoryCursor(agent))
        // From its first message to its last task's end, when her did not time it; its tokens from its ended tasks.
        assertEquals(7000.0, herAgentElapsed(agent, now = 0.0))
        assertEquals(120, herAgentTokens(agent))
        v.prepend(j("items" to a(said("m1", "first", 1000.0)), "before" to null), agent = "ag0")
        assertEquals(3, v.agents[0].view.entries.size)
        assertNull(herAgentHistoryCursor(v.agents[0]))
        assertEquals(8000.0, herAgentElapsed(v.agents[0], now = 0.0))
        // An older her's cursor is the main conversation's kind: not read with.
        val plain = agent.copy(view = agent.view.copy(before = "i4"))
        assertNull(herAgentHistoryCursor(plain))
    }

    @Test fun agentsWhoseLaunchAnEarlierPageBroughtAreReadWhenHerSentNoneOfTheirHistory() {
        fun record(id: String, call: String, items: JSON, before: String) = j(
            "agent_id" to id, "name" to "w", "description" to "", "call_id" to call, "status" to "completed", "since" to 1000,
            "transcript" to j("items" to items, "before" to before),
        )
        val v = snapshot(
            listOf(said("u2", "next", 3000.0)),
            agents = a(
                record("ag1", "c1", a(), "ag1/i6"), // launched on an earlier page, none of its history sent
                record("ag2", "c2", a(said("m", "work", 1500.0)), "ag2/i3"), // some of it sent
                record("ag3", "c3", a(), "ag3/i2"), // launched further back still
            ),
        )
        assertTrue(herAgentsToRead(v).isEmpty(), "none launched in what is read")
        v.prepend(j("items" to a(said("u1", "go", 1000.0), reply("a1", listOf(spawn("c1", "w", "写"), spawn("c2", "w", "写")), 1100.0), result("c1"), result("c2")), "before" to "i4"))
        assertEquals(listOf("ag1"), herAgentsToRead(v))
        v.prepend(j("items" to a(said("m1", "first", 1200.0)), "before" to null), agent = "ag1")
        assertTrue(herAgentsToRead(v).isEmpty())
    }

    @Test fun aRoutinesRunHeadsWhatHerStartsWhenItsReportWakesHer() {
        val v = snapshot(
            listOf(
                said("u1", "hi", 1000.0),
                j(
                    "type" to "message", "message_id" to "r1",
                    "mail" to j("id" to "m1", "kind" to "routine", "status" to "completed", "routine_id" to "rt1", "from" to j("id" to "run1", "name" to "晨报")),
                    "message" to j("role" to "user", "ts" to 9000, "content" to a(j("type" to "text", "text" to "<routine_report>该发晨报了</routine_report>"))),
                ),
                reply("a1", listOf(spawn("c1", "news", "收集新闻")), 9100.0),
            ),
        )
        val groups = herProgress(v)
        assertEquals(1, groups.size)
        assertEquals(HerProgressParent.Routine("晨报", 9000.0), groups[0].parent)
    }
}
