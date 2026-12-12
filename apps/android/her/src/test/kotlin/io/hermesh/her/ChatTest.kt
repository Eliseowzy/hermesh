package io.hermesh.her

import kotlin.test.Test
import kotlin.test.assertEquals
import kotlin.test.assertFalse
import kotlin.test.assertNotNull
import kotlin.test.assertNull
import kotlin.test.assertTrue

class PasteTest {
    @Test fun wordsUpToTheLimitPasteAsWords() {
        assertNull(herLongPaste("看看", "看看" + "字".repeat(herPasteFileOver)))
        assertNull(herLongPaste("", "hello"))
    }

    @Test fun longerWordsLeaveTheComposerAsItWas() {
        val pasted = "字".repeat(herPasteFileOver + 1)
        assertEquals("看看这段" to pasted, herLongPaste("看看这段", "看看这段$pasted"))
        // Put in the middle, and over a selection.
        assertEquals("前面后面" to pasted, herLongPaste("前面后面", "前面${pasted}后面"))
        assertEquals("前面后面" to pasted, herLongPaste("前面[选中]后面", "前面${pasted}后面"))
    }

    @Test fun longWordsAlreadyThereAreNotAPaste() {
        val long = "a".repeat(30000)
        assertNull(herLongPaste(long, long + "b"))
        assertNull(herLongPaste(long, ""))
    }

    @Test fun aFileOfPastedWordsGoesBackAfterWhatIsWritten() {
        assertEquals("pasted", herWithPasted("", "pasted"))
        assertEquals("see this\npasted", herWithPasted("see this", "pasted"))
        assertEquals("see this\npasted", herWithPasted("see this\n", "pasted"))
    }

    @Test fun aBubbleShowsOnlyTheBeginningOfVeryLongWords() {
        assertNull(herBubbleStart("hello"))
        assertNull(herBubbleStart("字".repeat(herBubbleMax)))
        assertEquals("字".repeat(herBubbleMax), herBubbleStart("字".repeat(herBubbleMax) + "尾"))
        assertEquals(herBubbleMax, herBubbleStart("a".repeat(1_000_000))?.length)
        // A character is what one sees: a flag is one, though it is four UTF-16 units.
        assertEquals("🇨🇳".repeat(herBubbleMax), herBubbleStart("🇨🇳".repeat(herBubbleMax + 1)))
    }
}

class ChatTest {
    private fun user(text: String, files: List<String> = emptyList(), queued: Boolean = false, images: List<HerImage> = emptyList()) =
        HerItem.Kind.User(text, images, files, queued)

    @Test fun earlierHistoryGoesBeforeWhatTheSnapshotHas() {
        val json = j(
            "session" to info, "last_seq" to 10, "transcript" to j("items" to a(said("u3", "third", 3000.0)), "before" to "i2"), "active_task" to null,
            "usage" to j("per_model" to j()), "queued" to a(), "agents" to a(),
        )
        val v = HerSession.snapshot(json)!!
        assertEquals("i2", v.before)
        v.prepend(j("items" to a(said("u2", "second", 2000.0)), "before" to "i1"))
        assertEquals("i1", v.before)
        v.prepend(j("items" to a(said("u1", "first", 1000.0)), "before" to null))
        assertNull(v.before, "the first page has nothing before it")
        assertEquals(listOf("u1", "u2", "u3"), herChat(v).map { it.key })
        // A snapshot of a whole conversation has no cursor.
        assertNull(snapshot(listOf(said("u1", "first", 1000.0))).before)
    }

    @Test fun snapshotShowsTheOwnerAndWhatHerSent() {
        val v = snapshot(
            listOf(
                said("u1", "list my tasks", 1000.0),
                reply("a1", listOf(call("c0", "bash", j("command" to "ls")), call("c1", "send_to_user", j("text" to "Four are open."))), 2000.0, 500.0),
                result("c0"), result("c1"),
                reply("a2", listOf(call("c2", "send_to_user", j("type" to "attachment", "text" to "Here it is", "files" to a(j("path" to "/b/report.pdf"))))), 3000.0),
                result(
                    "c2",
                    details = j(
                        "files" to a(
                            j("path" to "/b/report.pdf", "size" to 2048, "image" to false),
                            j("path" to "/b/chart.png", "size" to 10, "image" to true, "sha256" to "3f9a", "snapshot" to "/b/sent/3f9a/chart.png"),
                        ),
                    ),
                ),
                j("type" to "task_end", "task_id" to "t1", "outcome" to "completed", "ts" to 3100),
            ),
        )
        val items = herChat(v)
        assertEquals(listOf("u1", "c1", "c2"), items.map { it.key }, "words Her wrote for herself and other tools never show")
        assertEquals(user("list my tasks"), items[0].kind)
        assertEquals(HerItem.Kind.Her("Four are open."), items[1].kind)
        assertEquals(2500.0, items[1].ts, "sent when the reply ended")
        val k = items[2].kind as HerItem.Kind.Attachment
        assertEquals("Here it is", k.text)
        assertEquals(listOf("report.pdf", "chart.png"), k.files.map { it.name })
        assertEquals(2048L, k.files[0].size)
        assertTrue(k.files[1].image)
        // A file is read from the copy her kept of it as it was sent, when there is one (docs/her-deliverables.md §4.1).
        assertEquals(listOf(null, "/b/sent/3f9a/chart.png"), k.files.map { it.snapshot })
        assertEquals(listOf("/b/report.pdf", "/b/sent/3f9a/chart.png"), k.files.map { it.source })
    }

    @Test fun failedRefusedAndCancelledMessagesDoNotShow() {
        val v = snapshot(
            listOf(
                said("u1", "go", 1.0),
                reply(
                    "a1",
                    listOf(call("c1", "send_to_user", j("text" to "refused")), call("c2", "send_to_user", j("text" to "broke")), call("c3", "send_to_user", j("text" to "never ran"))),
                    2.0,
                ),
                result("c1", error = true, text = "Denied by user"), result("c2", error = true, text = "boom"),
                reply("a2", listOf(call("c4", "send_to_user", j("type" to "attachment", "files" to a(j("path" to "/x"))))), 3.0),
            ),
        )
        assertEquals(listOf("u1"), herChat(v).map { it.key }, "c3's task ended without it; c4's files never came through")
    }

    @Test fun eventsAddToTheConversationOnce() {
        val v = snapshot(listOf(said("u1", "hi", 1.0)), seq = 5)
        v.apply(j("seq" to 3, "ts" to 2, "type" to "task_started", "task_id" to "old"))
        assertNull(v.live, "an event the snapshot holds already")
        v.apply(j("seq" to 6, "ts" to 10, "type" to "task_started", "task_id" to "t2"))
        v.apply(j("seq" to 7, "ts" to 11, "type" to "message_completed", "message_id" to "a1", "message" to reply("a1", listOf(call("c1", "send_to_user", j("text" to "On it."))), 11.0)["message"]))
        assertEquals(HerItem.Kind.Her("On it."), herChat(v).last().kind, "words show from the call's start")
        assertTrue(herBusy(v))
        v.apply(j("seq" to 8, "ts" to 12, "type" to "tool_completed", "call_id" to "c1", "result" to result("c1")["result"]))
        v.apply(j("seq" to 9, "ts" to 13, "type" to "task_completed", "task_id" to "t2", "reason" to "end_turn"))
        assertFalse(herBusy(v))
        assertEquals(9, v.lastSeq)
        assertEquals(listOf("u1", "c1"), herChat(v).map { it.key })
        assertEquals("default", v.thinking, "the snapshot's level")
        v.apply(j("seq" to 10, "ts" to 14, "type" to "settings_changed", "model" to "openai/gpt-5", "thinking" to "low", "permission_mode" to "bypass-permissions", "context_window" to 1))
        assertEquals(Triple("openai/gpt-5", "low", "bypass-permissions"), Triple(v.model, v.thinking, v.permissionMode))
    }

    @Test fun appliedLeavesTheEarlierValueAsItWas() {
        val v = snapshot(listOf(said("u1", "hi", 1.0)), seq = 5)
        val w = v.applied(j("seq" to 6, "ts" to 10, "type" to "task_started", "task_id" to "t2"))
        assertNull(v.live)
        assertEquals("t2", w.live?.taskID)
    }

    @Test fun theLatestQuestionIsOpenUntilTheOwnerAnswers() {
        val asked = listOf(
            said("u1", "paint it", 1.0),
            reply("a1", listOf(call("q1", "send_to_user", j("type" to "question", "text" to "Which colour?", "options" to a(j("label" to "Blue "), j("label" to "Red"))))), 2.0),
            result("q1"),
        )
        assertEquals(HerItem.Kind.Question("Which colour?", listOf("Blue", "Red"), true), herChat(snapshot(asked)).last().kind)
        // Options alone say it is a question too.
        val untyped = snapshot(
            listOf(said("u1", "x", 1.0), reply("a1", listOf(call("q2", "send_to_user", j("text" to "This or that?", "options" to a(j("label" to "This"))))), 2.0), result("q2")),
        )
        assertEquals(HerItem.Kind.Question("This or that?", listOf("This"), true), herChat(untyped).last().kind)
        val answered = herChat(snapshot(asked + said("u2", "Blue", 3.0)))
        assertEquals(HerItem.Kind.Question("Which colour?", listOf("Blue", "Red"), false), answered[1].kind)
    }

    @Test fun filesTheOwnerSentKeepWhereTheyWereUploaded() {
        val v = snapshot(
            listOf(
                j(
                    "type" to "message", "message_id" to "u1",
                    "message" to j(
                        "role" to "user", "ts" to 1,
                        "content" to a(
                            j("type" to "text", "text" to "look"), j("type" to "image", "mime_type" to "image/png", "data" to "iVBO"),
                            j("type" to "text", "text" to "Attached files:\n/b/uploads/a.txt\n/b/uploads/b.csv"),
                        ),
                    ),
                ),
                said("u2", "see these\n\nAttached files:\n- /b/uploads/c.pdf", 2.0),
            ),
        )
        val items = herChat(v)
        assertEquals(user("look", listOf("/b/uploads/a.txt", "/b/uploads/b.csv"), images = listOf(HerImage("image/png", "iVBO"))), items[0].kind)
        assertEquals(user("see these", listOf("/b/uploads/c.pdf")), items[1].kind, "as hermeshd delivers a message with files")
    }

    @Test fun queuedMessagesComeLastAndFailuresSayWhichIsLast() {
        val v = snapshot(
            listOf(
                said("u1", "go", 1.0),
                j("type" to "task_end", "task_id" to "t1", "outcome" to "failed", "error" to j("kind" to "quota_exceeded", "message" to "No credit", "retryable" to false), "ts" to 2),
                said("u2", "again", 3.0),
                j("type" to "task_end", "task_id" to "t2", "outcome" to "failed", "error" to j("kind" to "network", "message" to "Offline", "retryable" to true), "ts" to 4),
            ),
        )
        val items = herChat(v)
        assertEquals(listOf("u1", "end:1", "u2", "end:3"), items.map { it.key })
        assertEquals(HerItem.Kind.Failure(HerFailure("quota_exceeded", "No credit"), false), items[1].kind)
        assertEquals(HerItem.Kind.Failure(HerFailure("network", "Offline"), true), items[3].kind)
        val running = snapshot(
            listOf(said("u1", "go", 1.0)), task = j("task_id" to "t1", "turn" to 1),
            queued = a(j("id" to "q1", "mode" to "steer", "message" to j("content" to a(j("type" to "text", "text" to "and this")), "ts" to 5))),
        )
        assertEquals(HerItem("q1", 5.0, user("and this", queued = true)), herChat(running).last())
    }

    @Test fun whatASubAgentToldTheOwnerReadsAsHers() {
        val v = snapshot(
            listOf(
                said("u1", "check", 1.0),
                j(
                    "type" to "message", "message_id" to "m1", "mail" to j("id" to "x", "kind" to "to_user", "from" to j("id" to "ag1", "name" to "sales"), "status" to "running"),
                    "message" to j("role" to "user", "ts" to 2, "content" to a(j("type" to "text", "text" to "<sent_to_user from=\"sales\">\nMarch is missing.\n</sent_to_user>"))),
                ),
                j(
                    "type" to "message", "message_id" to "m2", "mail" to j("id" to "y", "kind" to "report", "from" to j("id" to "ag1", "name" to "sales"), "status" to "completed"),
                    "message" to j("role" to "user", "ts" to 3, "content" to a(j("type" to "text", "text" to "<agent_report>done</agent_report>"))),
                ),
                // News of a coding session Her started (docs/her-mesh.md §6) is hers to read, as a report is.
                j(
                    "type" to "message", "message_id" to "m3",
                    "mail" to j("id" to "z", "kind" to "news", "from" to j("id" to "s_1", "name" to "Fix the flaky relay test"), "status" to "completed"),
                    "message" to j(
                        "role" to "user", "ts" to 4,
                        "content" to a(
                            j(
                                "type" to "text",
                                "text" to "<session_news id=\"msg_1\" kind=\"turn_done\">\n<result>\nok\n</result>\n</session_news>\nNews of a coding session you started: its turn ended.",
                            ),
                        ),
                    ),
                ),
            ),
        )
        assertEquals(listOf(user("check"), HerItem.Kind.Her("March is missing.")), herChat(v).map { it.kind })
    }

    @Test fun anApprovalWaitsAboveTheComposerNotInTheConversation() {
        val ask = j("call_id" to "b1", "name" to "bash", "args" to j("command" to "brew upgrade"), "summary" to "brew upgrade", "proposed_rule" to j("prefix" to a("brew", "upgrade")))
        val v = snapshot(
            listOf(said("u1", "upgrade", 1.0)),
            task = j(
                "task_id" to "t1", "turn" to 1, "approvals" to a(ask),
                "tools" to a(j("call_id" to "b1", "name" to "bash", "category" to "execute", "title" to "brew upgrade", "running" to false, "args" to j())),
            ),
        )
        val pending = herPendingApproval(v)!!
        assertEquals("b1", pending.approval.callID)
        assertEquals(listOf("brew", "upgrade"), pending.approval.rule)
        assertNull(pending.agent)
        assertEquals(1, pending.waiting)
        assertEquals(HerApprovalPreview.Command("brew upgrade"), herApprovalPreview(pending.approval))
        assertEquals(HerLiveTool.Phase.AWAITING_APPROVAL, v.live?.tools?.first()?.phase)
        assertFalse(herBusy(v), "waiting for an approval alone is not busy")
        assertEquals(
            j("type" to "approval", "call_id" to "b1", "decision" to j("type" to "approve")),
            herApprovalOp(pending.approval, null, j("type" to "approve")),
        )
        v.apply(j("seq" to 11, "ts" to 2, "type" to "approval_resolved", "call_id" to "b1", "decision" to j("type" to "deny")))
        assertNull(herPendingApproval(v))
        assertEquals(HerLiveTool.Phase.DENIED, v.live?.tools?.first()?.phase)
        assertTrue(herBusy(v))

        // A sub-agent's, which its own conversation holds while Her may be idle.
        val w = snapshot(listOf(said("u1", "delegate", 1.0)))
        w.apply(j("seq" to 11, "ts" to 2, "type" to "agent_started", "agent_id" to "ag1", "name" to "writer", "description" to "写长文", "call_id" to "sp1", "session_file" to "/a"))
        w.apply(j("seq" to 12, "ts" to 3, "type" to "agent_event", "agent_id" to "ag1", "event" to j("seq" to 1, "ts" to 3, "type" to "task_started", "task_id" to "x")))
        w.apply(
            j(
                "seq" to 13, "ts" to 4, "type" to "agent_event", "agent_id" to "ag1",
                "event" to j(
                    "seq" to 2, "ts" to 4, "type" to "approval_requested", "call_id" to "e1", "name" to "edit", "summary" to "edit a.txt",
                    "args" to j("path" to "a.txt", "edits" to a(j("old_text" to "one\n", "new_text" to "two\nthree"))),
                ),
            ),
        )
        val theirs = herPendingApproval(w)!!
        assertEquals("ag1", theirs.agent?.id)
        assertTrue(herBusy(w))
        assertEquals(JSON.Str("agent_approval"), herApprovalOp(theirs.approval, theirs.agent, j("type" to "deny"))["type"])
        assertEquals(HerApprovalPreview.Diff(listOf('-' to "one", '+' to "two", '+' to "three"), 0), herApprovalPreview(theirs.approval))
    }

    @Test fun theBusyBubbleNamesWhoIsAtWorkNeverWhat() {
        val v = snapshot(listOf(said("u1", "看看磁盘", 1.0)), task = j("task_id" to "t1", "turn" to 1))
        assertEquals(HerBusyBubble(true, emptyList()), herBusyBubble(v), "she writes: Her alone")
        v.apply(j("seq" to 11, "ts" to 2, "type" to "tool_started", "call_id" to "b1", "name" to "bash", "category" to "execute", "title" to "df -h", "args" to j("command" to "df -h")))
        v.apply(j("seq" to 12, "ts" to 3, "type" to "tool_running", "call_id" to "b1"))
        assertEquals(HerBusyBubble(true, emptyList()), herBusyBubble(v), "on a call: still Her alone, not the call")
        v.apply(j("seq" to 15, "ts" to 6, "type" to "agent_started", "agent_id" to "ag1", "name" to "writer", "description" to "写长文", "call_id" to "s1", "session_file" to "/a"))
        v.apply(j("seq" to 16, "ts" to 7, "type" to "task_completed", "task_id" to "t1", "reason" to "end_turn"))
        assertEquals(HerBusyBubble(false, listOf(HerBusyBubble.Agent("ag1", "写长文"))), herBusyBubble(v), "she answered: the sub-agent at work, by its name")
        v.apply(j("seq" to 17, "ts" to 8, "type" to "agent_started", "agent_id" to "ag2", "name" to "checker", "description" to "", "call_id" to "s2", "session_file" to "/b"))
        assertEquals(listOf("checker", "写长文"), herBusyBubble(v)?.agents?.map { it.name }, "the latest first; a nameless one by its handle")
        val asking = v.copy()
        asking.apply(j("seq" to 18, "ts" to 9, "type" to "agent_event", "agent_id" to "ag2", "event" to j("seq" to 1, "ts" to 9, "type" to "task_started", "task_id" to "x")))
        asking.apply(
            j(
                "seq" to 19, "ts" to 10, "type" to "agent_event", "agent_id" to "ag2",
                "event" to j("seq" to 2, "ts" to 10, "type" to "approval_requested", "call_id" to "e1", "name" to "bash", "summary" to "rm", "args" to j("command" to "rm -rf build")),
            ),
        )
        assertEquals(listOf("ag1"), herBusyBubble(asking)?.agents?.map { it.id }, "one waiting for the owner is not at work")
        v.apply(j("seq" to 19, "ts" to 10, "type" to "agent_status", "agent_id" to "ag1", "status" to "completed", "summary" to "写完了"))
        v.apply(j("seq" to 20, "ts" to 11, "type" to "agent_status", "agent_id" to "ag2", "status" to "completed", "summary" to "查完了"))
        assertNull(herBusyBubble(v), "nothing at work, no bubble")
    }

    @Test fun herStatusReportsTypingCompactingAndRetryingForHerTag() {
        val v = snapshot(listOf(said("u1", "hi", 1.0)))
        assertNull(herStatus(v, 100_000.0))
        v.apply(j("seq" to 11, "ts" to 10_000, "type" to "task_started", "task_id" to "t1"))
        assertEquals(HerStatus.TYPING, herStatus(v, 12_000.0))
        v.apply(j("seq" to 12, "ts" to 15_000, "type" to "compaction_started", "reason" to "auto"))
        assertEquals(HerStatus.COMPACTING, herStatus(v, 16_000.0))
        v.apply(j("seq" to 13, "ts" to 20_000, "type" to "stream_retry", "attempt" to 1, "delay_ms" to 5000))
        assertEquals(HerStatus.COMPACTING, herStatus(v, 25_000.0), "retry under 10s does not outrank compacting")
        assertEquals(HerStatus.RETRYING, herStatus(v, 31_000.0), "retry past 10s takes precedence")
        v.apply(j("seq" to 14, "ts" to 32_000, "type" to "compaction_completed", "tokens_before" to 100, "tokens_after" to 50))
        v.apply(j("seq" to 15, "ts" to 33_000, "type" to "turn_started", "turn" to 2))
        assertEquals(HerStatus.TYPING, herStatus(v, 35_000.0), "turn_started clears retry")
        v.apply(j("seq" to 16, "ts" to 36_000, "type" to "approval_requested", "call_id" to "c1", "name" to "bash", "summary" to "Run ls", "args" to j()))
        assertNull(herStatus(v, 40_000.0), "awaiting approval yields back to Her's name")
    }

    @Test fun aSessionOnTheOwnersComputersAsksInItsOwnWords() {
        val ask = j(
            "call_id" to "c1", "name" to "session_start", "args" to j("project" to "homemini/hermesh"),
            "summary" to "Start Codex in homemini/hermesh\n\nFix the flaky relay test.\n  Keep the diff small.\n",
            "proposed_rule" to j("prefix" to a("mesh", "homemini/hermesh")),
        )
        val v = snapshot(listOf(said("u1", "fix it", 1.0)), task = j("task_id" to "t1", "turn" to 1, "approvals" to a(ask), "tools" to a()))
        val approval = herPendingApproval(v)!!.approval
        assertEquals("homemini/hermesh", herMeshProject(approval.rule))
        assertEquals(HerApprovalPreview.Args(approval.summary), herApprovalPreview(approval))
        assertEquals("Start Codex in homemini/hermesh" to "Fix the flaky relay test.\n  Keep the diff small.", herSummaryParts(approval.summary))
        // Any other rule, and a summary of one line, read as before.
        assertNull(herMeshProject(listOf("brew", "upgrade")))
        assertNull(herMeshProject(listOf("mesh")))
        assertNull(herMeshProject(null))
        assertNull(herSummaryParts("brew upgrade"))
        assertNull(herSummaryParts("Start Codex in homemini/hermesh\n\n"))
    }

    @Test fun theConversationGoesBackWhenRewound() {
        val v = snapshot(listOf(said("u1", "one", 1.0), said("u2", "two", 2.0)))
        v.apply(j("seq" to 11, "ts" to 3, "type" to "session_rewound", "message_id" to "u2"))
        assertEquals(listOf("u1"), herChat(v).map { it.key })
    }

    @Test fun anApprovalSaysWhatItActsOn() {
        assertEquals("src/main.rs", herToolObject("read", "read src/main.rs", "read"))
        assertEquals("brew upgrade", herToolObject("bash", "brew upgrade", "execute"))
        assertEquals("Search Notion", herToolObject("mcp__notion__search", "Search Notion", "other"))
        assertEquals("execute", herToolCategory("bash"))
        assertEquals("other", herToolCategory("mcp__x"))
        assertEquals("browser_navigate", herCallTarget("call_tool", j("name" to "browser_navigate", "arguments" to j("url" to "https://a.example"))).first)
    }

    @Test fun aSessionHerStartedIsARowWhereSheStartedIt() {
        val doc = """{"ok":true,"exit_code":0,"error":null,"session":{"session_id":"s_ab_12","title":"Fix the relay test","machine":"Mac mini","agent":"claude"}}"""
        val v = snapshot(
            listOf(
                said("u1", "fix the relay test", 1000.0),
                reply(
                    "a1",
                    listOf(call("c1", "send_to_user", j("text" to "Starting Claude Code.")), call("c2", "call_tool", j("name" to "session_start", "arguments" to j("project" to "mini/hermesh")))),
                    2000.0, 500.0,
                ),
                result("c1"), result("c2", text = doc),
                reply(
                    "a2",
                    listOf(call("c3", "session_start", j("project" to "mini/hermesh")), call("c4", "session_start", j()), call("c5", "session_start", j()), call("c7", "session_start", j())),
                    3000.0,
                ),
                result("c3", text = doc.replace("s_ab_12", "s_cd_34")),
                result("c4", error = true, text = """{"ok":false,"exit_code":3,"error":{"kind":"denied"}}"""),
                result("c5", text = "denied by the user"),
                j("type" to "task_end", "task_id" to "t1", "outcome" to "completed", "ts" to 3100),
            ),
        )
        val items = herChat(v)
        assertEquals(listOf("u1", "c1", "session:s_ab_12", "session:s_cd_34"), items.map { it.key }, "one row a session started: none for a call that failed, was refused or never ran")
        assertEquals(HerItem.Kind.Session(HerStarted("s_ab_12", "Fix the relay test", "claude", "Mac mini")), items[2].kind, "inside call_tool too")
        assertEquals(2500.0, items[2].ts)
        assertFalse(items[2].isOwner)
        assertEquals("s_cd_34", (items[3].kind as HerItem.Kind.Session).started.sessionID)
    }

    @Test fun aSessionsCardFollowsWhatSheAsksOfIt() {
        val doc = """{"ok":true,"session":{"session_id":"s_ab_12","title":"Fix the relay test","machine":"Mac mini","agent":"claude"}}"""
        val v = snapshot(
            listOf(
                said("u1", "fix the relay test", 1000.0),
                reply("a1", listOf(call("c1", "session_start", j("project" to "mini/hermesh"))), 2000.0),
                result("c1", text = doc),
                j("type" to "task_end", "task_id" to "t1", "outcome" to "completed", "ts" to 2100),
                said("u2", "also the flaky one", 900_000_000.0),
                reply(
                    "a2",
                    listOf(
                        call("c2", "send_to_user", j("text" to "Asking it.")),
                        call("c3", "call_tool", j("name" to "session_send", "arguments" to j("session_id" to "s_ab_12", "message" to "and the flaky one"))),
                        call("c4", "session_send", j("session_id" to "s_ab_12", "message" to "again")),
                        call("c5", "session_answer", j("session_id" to "s_zz_99", "text" to "yes")),
                    ),
                    900_001_000.0, 300.0,
                ),
                result("c2"), result("c3", text = """{"ok":true,"message":{"id":"m1","delivered":"queued"}}"""),
                result("c4", error = true, text = """{"ok":false}"""), result("c5", text = """{"ok":true}"""),
                j("type" to "task_end", "task_id" to "t2", "outcome" to "completed", "ts" to 900_001_400),
            ),
        )
        val items = herChat(v)
        assertEquals(listOf("u1", "u2", "c2", "session:s_ab_12"), items.map { it.key }, "one card, under what she said when she asked")
        assertEquals(900_001_300.0, items[3].ts)
        assertEquals(HerItem.Kind.Session(HerStarted("s_ab_12", "Fix the relay test", "claude", "Mac mini")), items[3].kind, "named as it was")
    }

    @Test fun aSessionsCardFollowsWhatSheSaysOfItsNews() {
        fun news(id: String, session: String, ts: Double) = j(
            "type" to "message", "message_id" to id,
            "mail" to j("id" to id, "kind" to "news", "from" to j("id" to session, "name" to "Fix"), "status" to "completed"),
            "message" to j(
                "role" to "user", "ts" to ts,
                "content" to a(
                    j(
                        "type" to "text",
                        "text" to """<session_news id="$id" kind="turn_done" session="$session" title="Fix \"the\" test" agent="codex" project="macbook/hermesh" sent="x">""" +
                            "\n<result>\nok\n</result>\n</session_news>\nNews of a coding session you started: its turn ended.",
                    ),
                ),
            ),
        )
        val v = snapshot(
            listOf(
                news("n1", "s_ab_12", 1000.0),
                reply("a1", listOf(call("c1", "send_to_user", j("text" to "Done."))), 2000.0, 100.0),
                result("c1"),
                reply("a2", listOf(call("c2", "send_to_user", j("text" to "Two files."))), 3000.0, 100.0),
                result("c2"),
                j("type" to "task_end", "task_id" to "t1", "outcome" to "completed", "ts" to 3200),
                news("n2", "s_cd_34", 4000.0),
                j("type" to "task_end", "task_id" to "t2", "outcome" to "completed", "ts" to 4100),
                said("u1", "thanks", 5000.0),
                reply("a3", listOf(call("c3", "send_to_user", j("text" to "You're welcome."))), 6000.0),
                result("c3"),
            ),
        )
        val items = herChat(v)
        assertEquals(listOf("c1", "c2", "session:s_ab_12", "u1", "c3"), items.map { it.key }, "under the last she said of it")
        assertEquals(HerItem.Kind.Session(HerStarted("s_ab_12", "Fix \"the\" test", "codex", "macbook")), items[2].kind)
        assertNull(HerStarted.news("<agent_report>done</agent_report>"))
        assertNull(HerStarted.news("""<session_news id="n" session="">"""))
    }

    @Test fun aSessionCardComesFromTheResultsDetails() {
        val details = j("session" to j("session_id" to "s_ef_56", "title" to "Fix the relay test", "agent" to "codex", "machine" to "Mac mini", "machine_id" to "m_ef"))
        val v = snapshot(
            listOf(
                reply("a1", listOf(call("c1", "session_start", j("project" to "mini/hermesh")), call("c2", "session_start", j("project" to "mini/hermesh"))), 2000.0),
                result("c1", details = details, text = """{"ok":true,"session":{"session_id":"s_ef_56","tit"""),
                result("c2", details = j("session" to j("title" to "no id")), text = "not a document"),
                j("type" to "task_end", "task_id" to "t1", "outcome" to "completed", "ts" to 2100),
            ),
        )
        val items = herChat(v)
        assertEquals(listOf("session:s_ef_56"), items.map { it.key }, "details without a session id make no card")
        assertEquals(HerItem.Kind.Session(HerStarted("s_ef_56", "Fix the relay test", "codex", "Mac mini")), items.first().kind)
    }

    @Test fun theTeamsWorkHerCountedIsACard() {
        val work = j(
            "work" to j(
                "days" to 1, "sessions" to 5, "done" to 3, "turns" to 9, "failed_turns" to 1, "input_tokens" to 1000, "output_tokens" to 200,
                "buckets" to a(0, 2, 3), "by_agent" to a(j("agent" to "claude", "sessions" to 4, "turns" to 8), j("agent" to "codex", "sessions" to 1, "turns" to 1)),
                "by_client" to a(j("client" to "c_her", "name" to "", "you" to true, "sessions" to 3, "turns" to 6), j("client" to "owner", "sessions" to 2, "turns" to 3)),
            ),
        )
        val v = snapshot(
            listOf(
                reply("a1", listOf(call("c1", "call_tool", j("name" to "work_summary", "arguments" to j())), call("c2", "work_summary", j()), call("c3", "work_summary", j())), 2000.0, 100.0),
                result("c1", details = work),
                result("c2", error = true, text = """{"ok":false}"""),
                result("c3", details = j("work" to j("by_agent" to a()))),
                j("type" to "task_end", "task_id" to "t1", "outcome" to "completed", "ts" to 2200),
            ),
        )
        val items = herChat(v)
        assertEquals(listOf("c1"), items.map { it.key })
        assertEquals(
            HerItem.Kind.Work(
                HerWork(
                    1, 5, 3, 9, 1, 1200, listOf(0, 2, 3),
                    listOf(HerWork.Group("claude", 4, 8), HerWork.Group("codex", 1, 1)),
                    listOf(HerWork.Group("c_her", 3, 6), HerWork.Group("owner", 2, 3)),
                ),
            ),
            items.first().kind,
        )
        assertEquals(2100.0, items.first().ts)
    }

    /** The cases the core writes its blocks from (internal/owner TestHerReplyBlock), so that what it writes is what is read. */
    @Test fun whatAMessageRepliesToIsReadBackFromItsBlock() {
        val shared = JSON.parse(repoFile("internal/owner/testdata/her_reply.json").readText())
        val cases = shared["cases"].array!!
        val not = shared["not"].array!!.map { it.string!! }
        assertTrue(cases.size >= 4 && not.size >= 8)
        for (c in cases) {
            val r = c["reply"]
            val block = c["block"].string!!
            assertEquals(
                HerReply(r["ref"].string!!, r["own"].bool!!, r["text"].string!!, r["partial"].bool!!, r["note"].string ?: "", r["mark"].bool ?: false),
                herReply(block), block,
            )
        }
        for (text in not) assertNull(herReply(text), text)

        // It shows as a quote, not as words, sent or still queued; words that only look like one stay words.
        val block = cases[0]["block"].string!!
        val reply = assertNotNull(herReply(block))
        val v = snapshot(
            listOf(
                j(
                    "type" to "message", "message_id" to "u1",
                    "message" to j(
                        "role" to "user", "ts" to 1,
                        "content" to a(j("type" to "text", "text" to "is it far?"), j("type" to "text", "text" to block), j("type" to "text", "text" to "Attached files:\n/b/uploads/a.txt")),
                    ),
                ),
                said("u2", not[0], 2.0),
            ),
            task = j("task_id" to "t1", "turn" to 1),
            queued = a(j("id" to "q1", "mode" to "steer", "message" to j("content" to a(j("type" to "text", "text" to "by car"), j("type" to "text", "text" to block)), "ts" to 5))),
        )
        val items = herChat(v)
        assertEquals(HerItem("u1", 1.0, user("is it far?", listOf("/b/uploads/a.txt")), replies = listOf(reply)), items[0])
        assertEquals(HerItem("u2", 2.0, user(not[0])), items[1])
        assertEquals(HerItem("q1", 5.0, user("by car", queued = true), replies = listOf(reply)), items[2])

        // What a message marks, with what the owner wrote, and replies to: all of them, in the order sent.
        val marks = cases.filter { it["reply"]["mark"].bool == true }
        assertTrue(marks.size >= 2 && marks.any { it["reply"]["note"].string != null })
        val many = herChat(
            snapshot(
                listOf(
                    j(
                        "type" to "message", "message_id" to "u3",
                        "message" to j("role" to "user", "ts" to 6, "content" to marks.map { j("type" to "text", "text" to it["block"]) } + j("type" to "text", "text" to block)),
                    ),
                ),
            ),
        )
        assertEquals(marks.mapNotNull { herReply(it["block"].string!!) } + reply, many.first().replies)
        assertEquals(true, many.first().replies.first().mark)
    }
}
