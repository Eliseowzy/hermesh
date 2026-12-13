package io.hermesh.sessions

import hermesh.identity.v1.Identity
import hermesh.session.v1.SessionOuterClass
import hermesh.session.v1.SessionOuterClass.ActorKind
import hermesh.session.v1.SessionOuterClass.ApprovalDecision
import hermesh.session.v1.SessionOuterClass.FailureKind
import hermesh.session.v1.SessionOuterClass.ModelSelection
import hermesh.session.v1.SessionOuterClass.RunStatus
import hermesh.session.v1.SessionOuterClass.RuntimeRequest
import hermesh.session.v1.SessionOuterClass.RuntimeRequestKind
import hermesh.session.v1.SessionOuterClass.RuntimeRequestStatus
import hermesh.session.v1.SessionOuterClass.SessionProjection
import hermesh.session.v1.SessionOuterClass.TurnItem
import hermesh.session.v1.SessionOuterClass.TurnItemKind
import hermesh.session.v1.SessionOuterClass.WorkspaceAction
import hermesh.session.v1.SessionOuterClass.WorkspaceStep
import java.time.Instant
import kotlin.test.Test
import kotlin.test.assertEquals
import kotlin.test.assertFalse
import kotlin.test.assertIs
import kotlin.test.assertNull
import kotlin.test.assertTrue
import kotlin.test.fail

private typealias K = TurnItemKind
private typealias Proj = SessionProjection.Builder

private fun ti(seq: Long, run: String, kind: TurnItemKind, more: TurnItem.Builder.() -> Unit = {}): TurnItem =
    TurnItem.newBuilder().setItemId("i$seq").setRunId(run).setSeq(seq).setKind(kind).setStatus("completed").apply(more).build()

fun call(kind: String, summary: String, id: String? = null, name: String = "", decision: String = ""): ToolCall =
    ToolCall.newBuilder().setCallId(id ?: summary).setKind(kind).setSummary(summary).setName(name).setDecision(decision).build()

private fun runB(id: String, ordinal: Int = 0, status: RunStatus = RunStatus.RUN_STATUS_UNSPECIFIED, more: SessionOuterClass.Run.Builder.() -> Unit = {}) =
    SessionOuterClass.Run.newBuilder().setRunId(id).setOrdinal(ordinal).setStatus(status).apply(more).build()

private fun actor(kind: ActorKind, id: String = "", label: String = "") = SessionOuterClass.Actor.newBuilder().setKind(kind).setId(id).setLabel(label).build()

private fun proj(b: Proj.() -> Unit): SessionProjection = SessionProjection.newBuilder().apply(b).build()

private val COMPLETED = RunStatus.RUN_STATUS_COMPLETED

private val projection = proj {
    session = Session.newBuilder().setSessionId("s_1").setStatus(IDLE).build()
    addRuns(runB("r1", 1, COMPLETED) { startedAt = ts(Instant.ofEpochSecond(1_800_000_000)) })
    addRuns(runB("r2", 2, RunStatus.RUN_STATUS_INTERRUPTED))
    addAllItems(
        listOf(
            ti(1, "r1", K.TURN_ITEM_KIND_USER_MESSAGE) { text = "hi" },
            ti(2, "r1", K.TURN_ITEM_KIND_REASONING) { text = "thinking" },
            ti(3, "r1", K.TURN_ITEM_KIND_COMMAND_EXECUTION) { toolName = "Bash"; command = "ls"; output = "a\nb" },
            ti(4, "r1", K.TURN_ITEM_KIND_COMMAND_EXECUTION) { command = "false"; exitCode = 1; status = "failed" },
            ti(5, "r1", K.TURN_ITEM_KIND_TOOL_CALL) { toolName = "Read"; filePath = "README.md"; status = "running" },
            ti(6, "r1", K.TURN_ITEM_KIND_FILE_CHANGE) { filePath = "a.txt"; diff = "+x" },
            ti(7, "r1", K.TURN_ITEM_KIND_CHECKPOINT) { checkpointId = "c1" },
            ti(8, "r1", K.TURN_ITEM_KIND_ASSISTANT_MESSAGE) { text = "done" },
            ti(9, "r2", K.TURN_ITEM_KIND_USER_MESSAGE) { text = "again" },
            ti(10, "r2", K.TURN_ITEM_KIND_ASSISTANT_MESSAGE) { text = "par" },
        ),
    )
}

private fun kind(it: TranscriptItem) = when (it) {
    is TranscriptItem.Turn -> "turn"
    is TranscriptItem.User -> "user"
    is TranscriptItem.Agent -> "agent"
    is TranscriptItem.Tool -> "tool"
    is TranscriptItem.QuestionRow -> "question"
    is TranscriptItem.PlanReview -> "planReview"
    is TranscriptItem.TurnEnd -> "turnEnd"
    is TranscriptItem.Error -> "error"
    is TranscriptItem.Message -> "message"
    is TranscriptItem.ModelSwitch -> "modelSwitch"
    is TranscriptItem.Workspace -> "workspace"
    is TranscriptItem.Migration -> "migration"
}

private fun sel(instance: String, model: String) = ModelSelection.newBuilder().setInstanceId(instance).setModel(model).build()

class TranscriptTest {
    @Test fun sessionRowsAndStepsFromProjection() {
        val rows = sessionTranscript(projection)
        assertEquals(listOf("turn", "user", "tool", "tool", "tool", "tool", "agent", "turn", "user", "agent", "turnEnd"), rows.map(::kind))
        assertEquals(rows.size, rows.map { it.seq }.toSet().size)
        assertEquals(rows.map { it.seq }.sorted(), rows.map { it.seq })
        val first = assertIs<TranscriptItem.Turn>(rows[0])
        assertEquals(1, first.turn)
        assertEquals(Instant.ofEpochSecond(1_800_000_000), first.at)
        assertTrue(first.wakeReason.isEmpty())
        assertEquals(FailureKind.FAILURE_KIND_INTERRUPTED, assertIs<TranscriptItem.TurnEnd>(rows.last()).end.failure.kind)

        val calls = groupSteps(rows).filterIsInstance<Step.Tools>().first().calls
        assertEquals(listOf("shell", "shell", "read", "edit"), calls.map { it.call.kind })
        assertEquals("ls", calls[0].call.summary)
        assertEquals("a\nb", calls[0].result?.summary)
        assertEquals(true, calls[1].result?.isError)
        assertEquals("README.md", calls[2].call.summary)
        assertFalse(calls[2].running)
        assertEquals("a.txt", calls[3].call.summary)
        assertEquals("+x", calls[3].result?.summary)
    }

    @Test fun sessionFailureAndQuestion() {
        assertEquals("boom", sessionFailure(Session.newBuilder().setStatus(CRASHED).setError("boom").build())?.message)
        assertEquals("rejected", sessionFailure(Session.newBuilder().setStatus(IDLE).setError("rejected").build())?.message)
        assertNull(sessionFailure(Session.newBuilder().setStatus(RUNNING).build()))
        val q = sessionQuestion(
            RuntimeRequest.newBuilder().setRequestId("req1").setKind(RuntimeRequestKind.RUNTIME_REQUEST_KIND_USER_INPUT)
                .setUserInput(
                    SessionOuterClass.UserInputPayload.newBuilder().addQuestions(
                        SessionOuterClass.QuestionItem.newBuilder().setId("q1").setText("Color?")
                            .addOptions(SessionOuterClass.QuestionOption.newBuilder().setLabel("Red")).setAllowOther(true).setOptional(false),
                    ),
                ).build(),
        )
        assertEquals("req1", q.questionId)
        assertEquals("Color?", q.itemsList[0].text)
        assertTrue(q.itemsList[0].allowOther && !q.itemsList[0].optional)
        assertEquals("Red", q.itemsList[0].optionsList[0].label)

        val settledProj = proj {
            addRuns(runB("r1", 1, COMPLETED))
            addRequests(
                RuntimeRequest.newBuilder().setRequestId("req1").setKind(RuntimeRequestKind.RUNTIME_REQUEST_KIND_USER_INPUT)
                    .setStatus(RuntimeRequestStatus.RUNTIME_REQUEST_STATUS_RESOLVED).setResolvedBy(actor(ActorKind.ACTOR_KIND_OWNER, "owner"))
                    .setUserInput(SessionOuterClass.UserInputPayload.newBuilder().addQuestions(SessionOuterClass.QuestionItem.newBuilder().setId("q1").setText("Proceed?")))
                    .putResolvedAnswers("q1", SessionOuterClass.QuestionAnswer.newBuilder().addSelectedOptions("(Recommended) yes").build()),
            )
            addItems(ti(1, "r1", K.TURN_ITEM_KIND_TOOL_CALL) { toolName = "Run ask_question"; status = "completed" })
            addItems(ti(2, "r1", K.TURN_ITEM_KIND_RUNTIME_REQUEST) { requestId = "req1" })
        }
        val qRows = sessionTranscript(settledProj)
        assertEquals(2, qRows.size, "Run ask_question wrapper tool call is deduplicated when USER_INPUT exists")
        val row = assertIs<TranscriptItem.QuestionRow>(qRows[1])
        val res = row.resolution ?: fail("expected a resolution")
        assertEquals("You answered: yes", resolutionTitle(res))
        assertEquals(
            listOf(SettledQuestionRow("Proceed?", listOf(ParsedOptionLabel(true, "yes")), SettledQuestionRow.StatusKind.Answered)),
            settledQuestionRows(row.question, res),
        )
    }

    @Test fun proposedPlanFormattingAvoidsDuplicateHeadings() {
        val rows = sessionTranscript(
            proj {
                addItems(ti(1, "r1", K.TURN_ITEM_KIND_PROPOSED_PLAN) { planTitle = "Unified Refactor"; text = "1. Build\n2. Test" })
                addItems(ti(2, "r1", K.TURN_ITEM_KIND_PROPOSED_PLAN) { planTitle = "Unified Refactor"; text = "# Unified Refactor\n\n1. Build\n2. Test" })
            },
        )
        assertEquals(
            listOf("### Unified Refactor\n\n1. Build\n2. Test", "# Unified Refactor\n\n1. Build\n2. Test"),
            rows.filterIsInstance<TranscriptItem.Agent>().map { it.text },
        )
    }

    @Test fun settledPlanReviewEmitsQuietReceiptOnlyWhenResolved() {
        fun req(id: String, status: RuntimeRequestStatus, title: String, decision: ApprovalDecision? = null) =
            RuntimeRequest.newBuilder().setRequestId(id).setKind(RuntimeRequestKind.RUNTIME_REQUEST_KIND_PLAN_REVIEW).setStatus(status)
                .setPlanReview(SessionOuterClass.PlanReviewPayload.newBuilder().setTitle(title)).apply {
                    if (decision != null) {
                        resolvedDecision = decision
                        resolvedBy = actor(ActorKind.ACTOR_KIND_OWNER, "owner")
                    }
                }.build()
        val p = proj {
            addRuns(runB("r1", 1, COMPLETED))
            addRequests(req("req-pending", RuntimeRequestStatus.RUNTIME_REQUEST_STATUS_PENDING, "Pending Plan"))
            addRequests(req("req-dismissed", RuntimeRequestStatus.RUNTIME_REQUEST_STATUS_DISMISSED, "Dismissed Plan"))
            addRequests(req("req-expired", RuntimeRequestStatus.RUNTIME_REQUEST_STATUS_EXPIRED, "Expired Plan"))
            addRequests(req("req-revised", RuntimeRequestStatus.RUNTIME_REQUEST_STATUS_RESOLVED, "  Plan v1  ", ApprovalDecision.APPROVAL_DECISION_DECLINE))
            addRequests(req("req-approved", RuntimeRequestStatus.RUNTIME_REQUEST_STATUS_RESOLVED, "Plan v2", ApprovalDecision.APPROVAL_DECISION_ACCEPT_ONCE))
            listOf("req-pending", "req-dismissed", "req-expired", "req-revised", "req-approved").forEachIndexed { i, id ->
                addItems(ti(i + 1L, "r1", K.TURN_ITEM_KIND_RUNTIME_REQUEST) { requestId = id })
            }
        }
        assertEquals(
            listOf(TranscriptItem.PlanReview(16, "Plan v1", false, "owner"), TranscriptItem.PlanReview(20, "Plan v2", true, "owner")),
            sessionTranscript(p).filterIsInstance<TranscriptItem.PlanReview>(),
        )
    }

    @Test fun theRunUnderWaySaysWhetherItRunsAToolThinksOrReplies() {
        val p = projection.toBuilder()
        p.session = p.session.toBuilder().setStatus(RUNNING).setActiveRunId("r2").build()
        fun edit(fromEnd: Int, f: TurnItem.Builder.() -> Unit) {
            val i = p.itemsCount - fromEnd
            p.setItems(i, p.getItems(i).toBuilder().apply(f))
        }
        assertEquals(SessionWork.Working, sessionWork(p.build()), "only r1 has items: r2 works")
        assertNull(liveReasoningText(p.build()))
        p.addItems(ti(11, "r2", K.TURN_ITEM_KIND_REASONING) { text = "  weigh it\nstep 2  "; streaming = true })
        assertEquals(SessionWork.Thinking, sessionWork(p.build()))
        assertEquals("weigh it\nstep 2", liveReasoningText(p.build()))
        edit(1) { text = "   " }
        assertNull(liveReasoningText(p.build()), "withheld or blank reasoning hides preview")
        edit(1) { text = "weigh it"; streaming = false }
        assertEquals(SessionWork.Working, sessionWork(p.build()), "done thinking, no reply yet")
        assertNull(liveReasoningText(p.build()))
        p.addItems(ti(12, "r2", K.TURN_ITEM_KIND_ASSISTANT_MESSAGE) { text = "On it"; streaming = true })
        assertEquals(SessionWork.Replying, sessionWork(p.build()))
        p.addItems(ti(13, "r2", K.TURN_ITEM_KIND_COMMAND_EXECUTION) { command = "go test ./..."; status = "running" })
        assertEquals(SessionWork.Tool, sessionWork(p.build()), "a tool running comes first")
        edit(3) { streaming = true }
        assertNull(liveReasoningText(p.build()), "tool running overrides thinking preview")
        edit(3) { streaming = false }
        edit(1) { status = "completed" }
        edit(2) { streaming = false }
        assertEquals(SessionWork.Working, sessionWork(p.build()))
        p.session = p.session.toBuilder().setActiveRunId("").build()
        assertEquals(SessionWork.Working, sessionWork(p.build()), "no run under way")
        assertNull(liveReasoningText(p.build()))
    }

    @Test fun consecutiveToolCallsAreOneStep() {
        fun tool(seq: Long, c: ToolCall) = TranscriptItem.Tool(ToolItem(seq, c, null, running = false))
        val items = listOf(
            TranscriptItem.User(1, "do", null), tool(2, call("read", "a.ts")), tool(3, call("read", "b.ts")), tool(4, call("shell", "go test")),
            TranscriptItem.Agent(5, "ok"), tool(6, call("edit", "a.ts")),
        )
        val steps = groupSteps(items)
        assertEquals(4, steps.size)
        assertEquals("Read 2 files · Ran 1 command", stepSummary(assertIs<Step.Tools>(steps[1]).calls))
        assertEquals(
            "Denied 1 action · Used 1 tool",
            stepSummary(listOf(ToolItem(1, call("x", "y", decision = "deny"), null, running = false), ToolItem(2, call("weird", "z"), null, running = false))),
        )
    }

    @Test fun aCallInAFewWords() {
        assertEquals("Edited", toolVerb(call("edit", "x"), false))
        assertEquals("Running", toolVerb(call("shell", "x"), true))
        assertEquals("Denied", toolVerb(call("shell", "x", decision = "deny"), false))
        assertEquals("hello.txt", toolObject(call("edit", "Write hello.txt", name = "edit")))
        assertEquals("go test ./...", toolObject(call("shell", "Bash go test ./...", name = "Bash")))
        assertEquals("echo ran > ran.txt", toolObject(call("shell", "echo ran > ran.txt")))
        assertEquals("Task", toolObject(call("other", "", name = "Task")))
    }

    @Test fun localizedTokenCounts() {
        val max = -1L // UInt64.max
        val counts = listOf(
            0L, 999, 1000, 1500, 9949, 9950, 10_000, 100_000, 412_000, 1_800_000, 10_000_000, 99_999_499, 99_999_500, 1_000_000_000,
            1_000_000_000_000, max,
        )
        assertEquals(
            listOf("0", "999", "1千", "1.5千", "9.9千", "1万", "1万", "10万", "41.2万", "180万", "1000万", "9999.9万", "1亿", "10亿", "1万亿", "18446744.1万亿"),
            counts.map { tokensText(it, "zh-Hans") },
        )
        assertEquals(
            listOf("0", "999", "1千", "1.5千", "9.9千", "1万", "1万", "10万", "41.2万", "180万", "1000万", "9999.9万", "1億", "10億", "1兆", "18446744.1兆"),
            counts.map { tokensText(it, "ja") },
        )
        assertEquals(
            listOf("0", "999", "1,000", "1,500", "9,949", "9,950", "1만", "10만", "41.2만", "180만", "1000만", "9999.9만", "1억", "10억", "1조", "18446744.1조"),
            counts.map { tokensText(it, "ko-KR") },
        )
        assertEquals(
            listOf("999", "1K", "412K", "999K", "1 Mio.", "1,8 Mio.", "1 Mrd.", "1,5 Mrd.", "1 Bio.", "1,2 Bio."),
            listOf(999L, 1_500, 412_345, 999_999, 1_000_000, 1_800_000, 999_950_000, 1_500_000_000, 999_950_000_000, 1_200_000_000_000).map { tokensText(it, "de-DE") },
        )
        assertEquals(listOf("412K", "1.8M", "1.2M", "1M", "12"), listOf(412_345L, 1_800_000, 1_250_000, 1_000_000, 12).map { tokensText(it, "en") })
        val large = listOf(999_949_999L, 999_950_000, 1_000_000_000, 1_500_000_000, 999_949_999_999, 999_950_000_000, 1_200_000_000_000, max)
        assertEquals(listOf("999.9M", "1B", "1B", "1.5B", "999.9B", "1T", "1.2T", "18446744.1T"), large.map { tokensText(it, "en") })
    }

    @Test fun timesAndDurations() {
        assertEquals("4:12", clockText(252.0))
        assertEquals("1:02:03", clockText(3723.0))
        assertEquals("42s", durationText(42.0))
        assertEquals("3m 05s", durationText(185.0))
        assertEquals("1h 12m", durationText(4320.0))
        assertEquals("just now", agoText(at(-30.0), NOW, UTC))
        assertEquals("12 min ago", agoText(at(-720.0), NOW, UTC))
        assertEquals("2 min left", minutesLeft(at(61.0), NOW))
        assertNull(turnTimeLine(at(-300.0), at(-600.0), NOW, UTC))
        assertEquals(true, turnTimeLine(at(-300.0), null, NOW, UTC)?.startsWith("Today "))
    }

    @Test fun whatASessionIsDoing() {
        fun s(tool: String, phase: String, status: SessionOuterClass.SessionStatus = RUNNING) = session("abc123", status) {
            progress = progress.toBuilder().setCurrentTool(tool).setPhase(phase).build()
        }
        assertEquals("Editing store_test.go", phaseText(s("Edit:/work/abc123/store_test.go", "editing")))
        assertEquals("Running go test ./...", phaseText(s("Bash:sh -lc 'go test ./...'", "running_shell")))
        assertEquals("Thinking", phaseText(s("", "running_shell")))
        assertEquals("Waiting for you", phaseText(s("", "running_shell", WAITING)))
    }

    @Test fun failuresSayWhatToDo() {
        val auth = Failure.newBuilder().setKind(FailureKind.FAILURE_KIND_AUTH).build()
        assertEquals("Not signed in", failureTitle(FailureKind.FAILURE_KIND_AUTH))
        assertTrue("CLI" in failureAdvice(auth))
        assertEquals("check the logs", failureAdvice(Failure.newBuilder().setKind(FailureKind.FAILURE_KIND_UNKNOWN).setHint("check the logs").build()))

        fun switchProj(text: String) = proj {
            addRuns(runB("r2", 2, RunStatus.RUN_STATUS_FAILED))
            addItems(
                ti(1, "r2", K.TURN_ITEM_KIND_WORKSPACE) {
                    status = "failed"
                    this.text = text
                    workspace = WorkspaceStep.newBuilder().setMode(Identity.Workspace.WORKSPACE_IN_PLACE).setAction(WorkspaceAction.WORKSPACE_ACTION_SWITCH)
                        .setBranch("main").setPreviousBranch("fix/permission-mode-memory").build()
                },
            )
        }
        val dirtySw = failedWorkspaceSwitch(switchProj("/repo has uncommitted changes; commit or stash them before switching to main"))
        assertEquals(FailedWorkspaceSwitch("fix/permission-mode-memory", "main", false), dirtySw)
        val dirty = workspaceSwitchFailureCopy(dirtySw!!)
        assertEquals("Couldn’t switch to main", dirty.headline)
        assertTrue("uncommitted changes" in dirty.hint)
        assertEquals("Continue on fix/permission-mode-memory", dirty.stayLabel)

        val busySw = failedWorkspaceSwitch(switchProj("session \"手机权限授权逻辑\" is waiting for input in /repo now; finish or stop it before switching branches"))
        assertEquals(FailedWorkspaceSwitch("fix/permission-mode-memory", "main", true), busySw)
        val busy = workspaceSwitchFailureCopy(busySw!!)
        assertEquals("Couldn’t switch to main", busy.headline)
        assertTrue("Another session is currently using this folder" in busy.hint)
        assertTrue(busy.stayLabel.isEmpty())
    }

    @Test fun transcriptShowsMessagesWithTheOwnersAgentsAndAskers() {
        val p = proj {
            addRuns(runB("r1", 1, COMPLETED) { author = actor(ActorKind.ACTOR_KIND_EXTERNAL_AGENT, "c_grok") })
            addRuns(runB("r2", 2, COMPLETED) { author = actor(ActorKind.ACTOR_KIND_HER, "c_her") })
            addItems(ti(1, "r1", K.TURN_ITEM_KIND_USER_MESSAGE) { text = "do it" })
            addItems(ti(2, "r1", K.TURN_ITEM_KIND_MESSAGE_RECEIVED) { mailAddress = "c_helper"; mailName = "helper"; text = "check staging"; mailDelivered = "queued" })
            addItems(ti(3, "r1", K.TURN_ITEM_KIND_MESSAGE_SENT) { mailAddress = "c_bot"; text = "halfway" })
            addItems(ti(4, "r2", K.TURN_ITEM_KIND_USER_MESSAGE) { text = "next" })
        }
        val rows = sessionTranscript(p)
        assertEquals(
            listOf(TranscriptItem.Message(8, true, "helper", "check staging", true), TranscriptItem.Message(12, false, "c_bot", "halfway", false)),
            rows.filterIsInstance<TranscriptItem.Message>(),
        )
        assertEquals(listOf("c_grok", "c_her"), rows.filterIsInstance<TranscriptItem.User>().map { it.asker })

        val att = SessionOuterClass.AttachmentRef.newBuilder().setBlobSha256("a".repeat(64)).setName("Photo.jpg").setMimeType("image/jpeg").setSizeBytes(1024).build()
        val withAttachments = sessionTranscript(
            proj {
                addRuns(runB("r1", 1, RunStatus.RUN_STATUS_RUNNING))
                addItems(ti(1, "r1", K.TURN_ITEM_KIND_USER_MESSAGE) { text = "initial"; status = "completed" })
                addItems(ti(2, "r1", K.TURN_ITEM_KIND_USER_MESSAGE) { text = "live steer"; status = "steered" })
                addItems(ti(3, "r1", K.TURN_ITEM_KIND_USER_MESSAGE) { text = ""; addAttachments(att); status = "promoted_to_steer" })
            },
        )
        val users = withAttachments.filterIsInstance<TranscriptItem.User>()
        assertEquals(listOf(false, true, true), users.map { it.steered })
        assertEquals(listOf(1, 0, 0), users.map { it.turn })
        val last = assertIs<TranscriptItem.User>(withAttachments.last())
        assertTrue(last.text == "" && last.attachments == listOf(att) && last.steered)
    }

    @Test fun userRowsCarryTheirQuotes() {
        val q = SessionOuterClass.MessageQuote.newBuilder().setItemId("itm_a").setText("用 ScrollView 包住表单").setPartial(true).setNote("先不要").setMark(true).build()
        val rows = sessionTranscript(
            proj {
                addRuns(runB("r1", 1, COMPLETED))
                addItems(ti(1, "r1", K.TURN_ITEM_KIND_USER_MESSAGE) { text = ""; addQuotes(q); status = "completed" })
            },
        )
        val row = rows.filterIsInstance<TranscriptItem.User>().first()
        assertTrue(row.text == "" && row.quotes == listOf(q))
        assertEquals(1L, transcriptItemSeq(row.seq))
        assertEquals(row.seq, transcriptRowSeq(1))
        assertNull(transcriptItemSeq(row.seq + 2))
    }

    @Test fun partialOutputIsAPreviewOrLongerThanTheSummary() {
        val r = ToolResult.newBuilder().setSummary("ok").setSize(2)
        assertFalse(partialOutput(r.build()))
        assertTrue(partialOutput(r.setSize(70_000).build()))
        assertTrue(partialOutput(r.setSize(2).setPreview(true).build()))

        val input = "{\"path\":\"a.go\"}"
        val c = ToolCall.newBuilder().setInput(input).setInputSize(input.toByteArray().size.toLong())
        assertFalse(partialInput(c.build()))
        assertTrue(partialInput(c.setInputTruncated(true).setInputBlobSha256("sha_in").setInputSize(40_000).build()))

        val compactedEdit = sessionTranscript(
            proj {
                addRuns(runB("r1", 1, COMPLETED))
                addItems(
                    ti(1, "r1", K.TURN_ITEM_KIND_FILE_CHANGE) {
                        itemId = "edit_1"; filePath = "internal/kernel/files.go"; diff = ""; outputSize = 2_048; outputTruncated = true
                        outputBlobSha256 = "turnitem:s_1:edit_1:diff"
                    },
                )
            },
        )
        val editRes = assertIs<TranscriptItem.Tool>(compactedEdit.last()).item.result ?: fail("expected compacted fileChange result")
        assertTrue(partialOutput(editRes))
        assertEquals("turnitem:s_1:edit_1:diff", editRes.blobSha256)
    }

    @Test fun interrupterIsWhoTheMachineRecorded() {
        fun f(msg: String, kind: FailureKind = FailureKind.FAILURE_KIND_INTERRUPTED) = Failure.newBuilder().setKind(kind).setMessage(msg).build()
        assertEquals("owner", interrupter(f("interrupted by owner")))
        assertEquals("c_abc", interrupter(f("interrupted by c_abc")))
        assertEquals("owner", interrupter(f("steered by owner")))
        assertEquals("c_abc", interrupter(f("steered by c_abc")))
        assertNull(interrupter(f("agent revoked")))
        assertNull(interrupter(f("interrupted by owner", FailureKind.FAILURE_KIND_RATE_LIMIT)))
        assertNull(interrupter(null))
    }

    @Test fun workspaceStepIsARowOfItsOwn() {
        val ws = WorkspaceStep.newBuilder().setMode(Identity.Workspace.WORKSPACE_WORKTREE).setAction(WorkspaceAction.WORKSPACE_ACTION_CREATE)
            .setBranch("hermesh/s").setBaseRef("main").setPath("/wt/s").build()
        val p = SessionProjection.newBuilder().setSession(Session.newBuilder().setSessionId("s")).addRuns(runB("r1", 1))
            .addItems(TurnItem.newBuilder().setItemId("u").setRunId("r1").setSeq(1).setKind(K.TURN_ITEM_KIND_USER_MESSAGE).setText("hi"))
            .addItems(TurnItem.newBuilder().setItemId("w").setRunId("r1").setSeq(2).setKind(K.TURN_ITEM_KIND_WORKSPACE).setStatus("running").setWorkspace(ws))
            .addItems(TurnItem.newBuilder().setItemId("t").setRunId("r1").setSeq(3).setKind(K.TURN_ITEM_KIND_COMMAND_EXECUTION).setStatus("completed").setCommand("ls"))
        var steps = groupSteps(sessionTranscript(p.build()))
        val row = assertIs<TranscriptItem.Workspace>(assertIs<Step.Item>(steps[2]).item).row
        assertTrue(row.state == WorkspaceRow.State.Running && row.title.second == "main")
        assertEquals(4, steps.size, "the tool after it is a group of its own")

        p.setItems(1, p.getItems(1).toBuilder().setStatus("completed"))
        steps = groupSteps(sessionTranscript(p.build()))
        val done = assertIs<TranscriptItem.Workspace>(assertIs<Step.Item>(steps[2]).item).row
        assertTrue(done.state == WorkspaceRow.State.Done && done.title.second == "hermesh/s")
        assertEquals(listOf("Separate worktree", "hermesh/s", "main", "/wt/s"), done.details.map { it.second })

        val w = p.getItems(1).toBuilder().setStatus("failed").setFailure(Failure.newBuilder().setMessage("no main")).build()
        val u = p.getItems(0)
        p.clearItems().addItems(u).addItems(w)
            .addItems(TurnItem.newBuilder().setItemId("e").setRunId("r1").setSeq(3).setKind(K.TURN_ITEM_KIND_ERROR).setText("no main"))
        val rows = sessionTranscript(p.build())
        assertTrue(rows.none { it is TranscriptItem.Error })
        val failed = assertIs<TranscriptItem.Workspace>(rows.last()).row
        assertTrue(failed.state == WorkspaceRow.State.Failed && failed.details.map { it.second } == listOf("no main"))
        assertEquals("r1", workspaceFailedRun(p.build()))

        val sw = ws.toBuilder().setMode(Identity.Workspace.WORKSPACE_IN_PLACE).setAction(WorkspaceAction.WORKSPACE_ACTION_SWITCH).setBranch("feat")
            .setPreviousBranch("main").setBaseRef("").build()
        val row2 = WorkspaceRow(1, WorkspaceRow.State.Done, sw)
        assertEquals("feat", row2.title.second)
        assertEquals(listOf("In place", "feat (was main)", "/wt/s"), row2.details.map { it.second })
    }

    @Test fun projectGroupWorkspaceRowNamesEachRepository() {
        fun member(id: String, mount: String, base: String, fell: Boolean = false) =
            SessionOuterClass.MemberWorktree.newBuilder().setProjectId(id).setMount(mount).setBaseRef(base).setBaseFellBack(fell).build()
        val ws = SessionOuterClass.WorkspaceStep.newBuilder().setMode(Identity.Workspace.WORKSPACE_WORKTREE)
            .setAction(WorkspaceAction.WORKSPACE_ACTION_CREATE).setBranch("hermesh/s").setBaseRef("release").setPath("/wt/s")
            .addMembers(member("shop-api", "api", "release")).addMembers(member("shop-web", "web", "main", fell = true)).build()
        assertEquals("Making worktrees in 2 repositories" to "", WorkspaceRow(1, WorkspaceRow.State.Running, ws).title)
        val row = WorkspaceRow(1, WorkspaceRow.State.Done, ws)
        assertEquals("New branch in 2 repositories" to "hermesh/s", row.title)
        assertEquals(listOf("Where", "Branch", "shop-api", "shop-web", "Folder"), row.details.map { it.first })
        assertEquals("web · from main · release isn’t in it: its own default base branch", row.details[3].second)
        val kept = WorkspaceRow(
            1, WorkspaceRow.State.Done,
            ws.toBuilder().setMode(Identity.Workspace.WORKSPACE_IN_PLACE).setAction(WorkspaceAction.WORKSPACE_ACTION_KEEP).setBranch("").setBaseRef("").build(),
        )
        assertEquals("Working in place in 2 repositories" to "", kept.title)
        assertEquals(listOf("In place", "api · on release", "web · on main", "/wt/s"), kept.details.map { it.second })
    }

    @Test fun activeTodoStepsAndFocusTrackTurnChainAndAutoCollapse() {
        fun step(text: String, status: String) = SessionOuterClass.TodoStep.newBuilder().setText(text).setStatus(status).build()
        val p = SessionProjection.newBuilder()
            .setSession(Session.newBuilder().setSessionId("s_todo").setStatus(RUNNING).setActiveRunId("r1"))
            .addRuns(runB("r1", 1, RunStatus.RUN_STATUS_RUNNING) { author = actor(ActorKind.ACTOR_KIND_OWNER, "dev") })
            .addItems(ti(1, "r1", K.TURN_ITEM_KIND_USER_MESSAGE) { text = "optimize halo" })
            .addItems(
                ti(2, "r1", K.TURN_ITEM_KIND_TODO_LIST) {
                    itemId = "r1:todo:todo"; text = "Inspecting motion constraints"
                    addTodoSteps(step("Check motion tests", "in_progress")); addTodoSteps(step("Rewrite CALayer sprite", "pending"))
                },
            )
        fun edit(i: Int, f: TurnItem.Builder.() -> Unit) { p.setItems(i, p.getItems(i).toBuilder().apply(f)) }
        fun sess(f: SessionOuterClass.Session.Builder.() -> Unit) { p.session = p.session.toBuilder().apply(f).build() }

        assertEquals(
            listOf(TodoStepView("Check motion tests", TodoStepStatus.InProgress), TodoStepView("Rewrite CALayer sprite", TodoStepStatus.Pending)),
            activeTodoSteps(p.build()),
        )
        assertEquals("Inspecting motion constraints", sessionFocusText(p.build()))

        p.addItems(ti(3, "r1", K.TURN_ITEM_KIND_REASONING) { text = "thinking..."; streaming = true })
        assertNull(sessionFocusText(p.build()))
        edit(2) { streaming = false }

        edit(1) { text = "" }
        p.addItems(ti(4, "r1", K.TURN_ITEM_KIND_COMMAND_EXECUTION) { command = "pnpm bench"; text = "Run GPU benchmark"; status = "running" })
        assertEquals("Run GPU benchmark", sessionFocusText(p.build()))
        edit(3) { status = "completed" }
        assertEquals("Check motion tests", sessionFocusText(p.build()))

        sess { status = IDLE; activeRunId = ""; activeBackgroundCount = 1 }
        assertEquals(2, activeTodoSteps(p.build()).size)

        p.addRuns(runB("r2", 2, RunStatus.RUN_STATUS_RUNNING) { author = actor(ActorKind.ACTOR_KIND_SYSTEM); wakeReason = "Run GPU benchmark" })
        sess { status = RUNNING; activeRunId = "r2" }
        assertEquals(2, activeTodoSteps(p.build()).size)

        p.addItems(ti(5, "r2", K.TURN_ITEM_KIND_TODO_LIST) { itemId = "r2:todo:todo"; text = "Summarizing GPU benchmark results" })
        assertEquals(2, activeTodoSteps(p.build()).size)
        assertEquals("Summarizing GPU benchmark results", sessionFocusText(p.build()))

        p.addRuns(runB("r3", 3, RunStatus.RUN_STATUS_RUNNING) { author = actor(ActorKind.ACTOR_KIND_OWNER) })
        sess { activeRunId = "r3" }
        assertTrue(activeTodoSteps(p.build()).isEmpty())

        p.addItems(
            ti(6, "r3", K.TURN_ITEM_KIND_TOOL_CALL) {
                itemId = "r3:call_legacy_steps"; toolName = "Run update_steps"; status = "completed"
                input = """{"steps":[{"title":"Add Git status helpers","status":"done"},{"title":"Verify with HermeshKit and iOS Simulator tests","status":"in_progress"}]}"""
            },
        )
        assertTrue(sessionTranscript(p.build()).none { it is TranscriptItem.Tool && "update_steps" in it.item.call.name })
        assertEquals(
            listOf(
                TodoStepView("Add Git status helpers", TodoStepStatus.Completed),
                TodoStepView("Verify with HermeshKit and iOS Simulator tests", TodoStepStatus.InProgress),
            ),
            activeTodoSteps(p.build()),
        )
        assertEquals("Verify with HermeshKit and iOS Simulator tests", sessionFocusText(p.build()))

        p.addItems(ti(7, "r3", K.TURN_ITEM_KIND_TODO_LIST) { itemId = "r3:todo:todo"; addTodoSteps(step("Step A", "done")); addTodoSteps(step("Step B", "skipped")) })
        assertTrue(activeTodoSteps(p.build()).isEmpty())
    }

    @Test fun windowTodoStepsExposesAllStepsInOrderAndDeduplicatesFocus() {
        assertNull(windowTodoSteps(emptyList()))
        fun v(t: String, s: TodoStepStatus) = TodoStepView(t, s)
        val short = windowTodoSteps(
            listOf(v("Check motion constraints", TodoStepStatus.Completed), v("Rewrite CALayer halo", TodoStepStatus.InProgress), v("Verify GPU usage", TodoStepStatus.Pending)),
            "Rewrite CALayer halo",
        )!!
        assertEquals(3, short.all.size)
        assertEquals(2, short.stepNumber)
        assertEquals(listOf(1), short.active.map { it.index })
        assertNull(short.subFocus)

        val long = windowTodoSteps(
            listOf(
                v("Sync main", TodoStepStatus.Completed), v("Backup SQLite", TodoStepStatus.Completed), v("Clean cache", TodoStepStatus.Skipped),
                v("Subagent 1: Desktop E2E", TodoStepStatus.InProgress), v("Subagent 2: iOS XCUITest", TodoStepStatus.InProgress),
                v("Bundle Hermesh.app", TodoStepStatus.Pending), v("Update docs", TodoStepStatus.Pending),
            ),
            "Running Playwright and Simulator suites",
        )!!
        assertEquals(7, long.all.size)
        assertEquals(7, long.total)
        assertEquals(4, long.stepNumber)
        assertEquals(listOf(3, 4), long.active.map { it.index })
        assertEquals("Running Playwright and Simulator suites", long.subFocus)
        assertEquals(listOf(null, null, null, TodoRailPosition.First, TodoRailPosition.Last, null, null), long.all.map { it.rail })
        assertEquals(listOf(null, null, null), short.all.map { it.rail })

        val mixed = windowTodoSteps(
            listOf(
                v("A", TodoStepStatus.InProgress), v("B", TodoStepStatus.InProgress), v("C", TodoStepStatus.InProgress),
                v("D", TodoStepStatus.Failed), v("E", TodoStepStatus.InProgress), v("F", TodoStepStatus.Pending),
            ),
        )!!
        assertEquals(listOf(TodoRailPosition.First, TodoRailPosition.Middle, TodoRailPosition.Last, null, null, null), mixed.all.map { it.rail })
        assertEquals(listOf(0, 1, 2, 3, 4), mixed.active.map { it.index })
    }

    @Test fun parseTransientRetryAndStepWaitDisambiguation() {
        assertNull(parseTransientRetry(null))
        assertNull(parseTransientRetry("cargo build --workspace"))
        assertNull(parseTransientRetry("Analyzing network connection pool"))
        val n = TransientRetryKind.Network
        val rl = TransientRetryKind.RateLimit
        val sv = TransientRetryKind.Server
        assertEquals(
            TransientRetryInfo(n, 2),
            parseTransientRetry("attempt 2 failed (Post \"https://daily-cloudcode-pa.googleapis.com/v1internal:streamGenerateContent?alt=sse\": EOF), retrying in 6.8s"),
        )
        assertEquals(TransientRetryInfo(n, 3), parseTransientRetry("Reconnecting... 3/5"))
        assertEquals(TransientRetryInfo(rl, 1), parseTransientRetry("attempt 1 failed (HTTP 429 Too Many Requests), retrying in 5.0s"))
        assertEquals(TransientRetryInfo(sv), parseTransientRetry("HTTP 503 Service Unavailable, retrying in 4s"))
        assertEquals(
            TransientRetryInfo(sv, 3),
            parseTransientRetry("attempt 3 failed (transport error (Unavailable, HTTP 503): No capacity available for model gemini-4-neon-high on the server: UNAVAILABLE (code 503): No capacity…"),
        )
        assertEquals(TransientRetryInfo(sv, 2), parseTransientRetry("attempt 2 failed (HTTP 529 overloaded_error), retrying in 4.0s"))
        assertEquals(TransientRetryInfo(sv), parseTransientRetry("Selected model is at capacity. Please try a different model."))
        assertEquals(TransientRetryInfo(sv, 2), parseTransientRetry("service busy, retrying in 15s (2 of 3)"))
        assertEquals(TransientRetryInfo(rl, 1), parseTransientRetry("rate limited, retrying in 15s (1 of 3)"))
        assertEquals(TransientRetryInfo(n, 1), parseTransientRetry("connection interrupted, retrying in 5s (1 of 3)"))
        assertEquals(TransientRetryInfo(TransientRetryKind.Generic), parseTransientRetry("API error, retrying in 2s"))

        val t0 = Instant.ofEpochSecond(1_800_000_000)
        assertNull(shouldShowStepWait(t0, t0.plusSeconds(10), t0.plusSeconds(60)))
        val quiet = t0.plusSeconds(120)
        assertNull(shouldShowStepWait(t0, quiet, quiet.plusSeconds(20)))
        assertEquals(45.0, shouldShowStepWait(t0, quiet, quiet.plusSeconds(45)))
    }

    @Test fun sessionWaitKindDistinguishesFirstResponseAnalyzingAndGenerating() {
        fun mk(items: List<TurnItem>, systemWake: Boolean = false) = SessionProjection.newBuilder()
            .setSession(
                Session.newBuilder().setSessionId("s_wait").setStatus(RUNNING).setActiveRunId("r1")
                    .setProgress(SessionOuterClass.SessionProgress.newBuilder().setQuietSince(ts(Instant.ofEpochSecond(1_800_000_020)))),
            )
            .addRuns(runB("r1", status = RunStatus.RUN_STATUS_RUNNING) { if (systemWake) author = actor(ActorKind.ACTOR_KIND_SYSTEM, "system") })
            .addAllItems(items).build()
        fun it(id: String, kind: TurnItemKind) = TurnItem.newBuilder().setItemId(id).setRunId("r1").setKind(kind).setStatus("completed").build()

        assertEquals(
            SessionWaitKind.FirstResponse,
            sessionWaitKind(mk(listOf(it("u1", K.TURN_ITEM_KIND_USER_MESSAGE), it("ws", K.TURN_ITEM_KIND_WORKSPACE), it("e1", K.TURN_ITEM_KIND_ERROR)))),
        )
        assertEquals(SessionWaitKind.AnalyzingResults, sessionWaitKind(mk(emptyList(), true)))
        val rsn1 = it("rsn1", K.TURN_ITEM_KIND_REASONING)
        assertEquals(SessionWaitKind.GeneratingContent, sessionWaitKind(mk(listOf(rsn1))))
        val tool1 = it("call1", K.TURN_ITEM_KIND_TOOL_CALL)
        assertEquals(SessionWaitKind.AnalyzingResults, sessionWaitKind(mk(listOf(rsn1, tool1))))
        assertEquals(SessionWaitKind.GeneratingContent, sessionWaitKind(mk(listOf(rsn1, tool1, it("rsn2", K.TURN_ITEM_KIND_REASONING)))))
    }

    @Test fun queuedInboundMailShowsOnlyInQueueUntilStartedAndClearsQueuedBadgeOnOwnTurn() {
        val her = actor(ActorKind.ACTOR_KIND_HER, "c_her", "Her on yee-homebook")
        val owner = actor(ActorKind.ACTOR_KIND_OWNER, "owner", "Owner")
        fun mail(seq: Long, run: String) = ti(seq, run, K.TURN_ITEM_KIND_MESSAGE_RECEIVED) {
            mailName = "Her on yee-homebook"; mailAddress = "c_her"; text = "please commit and push"; mailDelivered = "queued"
        }
        val whileQueued = proj {
            session = Session.newBuilder().setSessionId("s_qm").setStatus(RUNNING).setActiveRunId("r2").build()
            addRuns(runB("r2", 2, RunStatus.RUN_STATUS_RUNNING) { author = owner; prompt = "clean disk" })
            addRuns(runB("r3", 0, RunStatus.RUN_STATUS_QUEUED) { queueOrder = 1000.0; author = her; prompt = "[Hermesh] wrapper\n\nplease commit and push" })
            addItems(ti(1, "r2", K.TURN_ITEM_KIND_USER_MESSAGE) { text = "clean disk" })
            addItems(mail(2, "r3"))
            addItems(ti(3, "r2", K.TURN_ITEM_KIND_ASSISTANT_MESSAGE) { text = "PR #63 created" })
        }
        val midRows = sessionTranscript(whileQueued)
        assertTrue(midRows.none { it is TranscriptItem.Message })
        assertEquals(listOf(2), midRows.filterIsInstance<TranscriptItem.Turn>().map { it.turn })
        val qRuns = queuedRuns(whileQueued)
        assertEquals(listOf("r3"), qRuns.map { it.runId })
        assertEquals("Her on yee-homebook", queuedRunSender(whileQueued, qRuns[0]))
        assertEquals("please commit and push", queuedRunText(whileQueued, qRuns[0]))

        val onceStarted = proj {
            session = Session.newBuilder().setSessionId("s_qm").setStatus(IDLE).build()
            addRuns(runB("r2", 2, COMPLETED) { author = owner; prompt = "clean disk" })
            addRuns(runB("r3", 3, COMPLETED) { author = her; prompt = "please commit and push" })
            addItems(ti(1, "r2", K.TURN_ITEM_KIND_USER_MESSAGE) { text = "clean disk" })
            addItems(ti(3, "r2", K.TURN_ITEM_KIND_ASSISTANT_MESSAGE) { text = "PR #63 created" })
            addItems(mail(4, "r3"))
            addItems(ti(5, "r3", K.TURN_ITEM_KIND_ASSISTANT_MESSAGE) { text = "already clean" })
        }
        val doneRows = sessionTranscript(onceStarted)
        assertEquals(listOf(2, 3), doneRows.filterIsInstance<TranscriptItem.Turn>().map { it.turn })
        assertEquals(
            listOf(TranscriptItem.Message(16, true, "Her on yee-homebook", "please commit and push", false)),
            doneRows.filterIsInstance<TranscriptItem.Message>(),
        )
    }

    @Test fun modelSwitchRowsAppearBetweenTurnsAndSkipSameModelHandoffs() {
        val p = proj {
            session = Session.newBuilder().setSessionId("s_msw").setStatus(IDLE).build()
            for (i in 1..4) addRuns(runB("r$i", i, COMPLETED))
            addItems(ti(1, "r1", K.TURN_ITEM_KIND_USER_MESSAGE) { text = "turn 1" })
            addItems(ti(2, "r1", K.TURN_ITEM_KIND_ASSISTANT_MESSAGE) { text = "reply 1" })
            addItems(ti(3, "r2", K.TURN_ITEM_KIND_MODEL_SWITCH) { fromSelection = sel("claude", "claude-sonnet-4-6"); toSelection = sel("claude", "claude-opus-4-6") })
            addItems(ti(4, "r2", K.TURN_ITEM_KIND_USER_MESSAGE) { text = "turn 2" })
            addItems(
                ti(5, "r3", K.TURN_ITEM_KIND_HANDOFF) {
                    fromSelection = sel("claude", "claude-opus-4-6"); toSelection = sel("claude", "claude-opus-4-6"); handoffStrategy = "transcript_pack"
                },
            )
            addItems(ti(6, "r3", K.TURN_ITEM_KIND_USER_MESSAGE) { text = "turn 3" })
            addItems(
                ti(7, "r4", K.TURN_ITEM_KIND_HANDOFF) {
                    fromSelection = sel("claude", "claude-opus-4-6"); toSelection = sel("codex", "gpt-5.4"); handoffStrategy = "cross_provider_summary"
                },
            )
            addItems(ti(8, "r4", K.TURN_ITEM_KIND_USER_MESSAGE) { text = "turn 4" })
        }
        val rows = sessionTranscript(p)
        assertEquals(
            listOf("turn", "user", "agent", "turn", "modelSwitch", "user", "turn", "user", "turn", "modelSwitch", "user"),
            rows.map(::kind),
        )
        val switches = rows.filterIsInstance<TranscriptItem.ModelSwitch>().map { it.row }
        assertEquals(2, switches.size)
        assertEquals("Sonnet 4.6", switchEndpointLabel(switches[0].from, false))
        assertEquals("Opus 4.6", switchEndpointLabel(switches[0].to, false))
        assertEquals("Claude Code · Opus 4.6", switchEndpointLabel(switches[1].from, true))
        assertEquals("Codex · gpt-5.4", switchEndpointLabel(switches[1].to, true))
    }

    @Test fun turnRepliesJoinsTurnProseAtTurnEnd() {
        val shell = ToolCall.newBuilder().setCallId("c1").setKind("shell").setSummary("ls").build()
        fun tool(seq: Long) = TranscriptItem.Tool(ToolItem(seq, shell, null, running = false))
        val steps = groupSteps(
            listOf(
                TranscriptItem.Turn(1, 1, null), TranscriptItem.Agent(2, "first part\n"), tool(3), TranscriptItem.Agent(4, "  indented final"), tool(5),
                TranscriptItem.Turn(6, 2, null), TranscriptItem.Agent(7, "next turn start"), tool(8), TranscriptItem.Agent(9, "next turn end"),
            ),
        )
        assertEquals(mapOf(4L to "first part\n\n  indented final"), turnReplies(steps, true))
        assertEquals(mapOf(4L to "first part\n\n  indented final", 9L to "next turn start\n\nnext turn end"), turnReplies(steps, false))
    }

    @Test fun sessionTranscriptEmitsEnvironmentMigrationRow() {
        val rows = sessionTranscript(
            proj {
                addItems(
                    TurnItem.newBuilder().setItemId("mig-item-1").setSeq(2).setKind(K.TURN_ITEM_KIND_ENVIRONMENT_MIGRATION).setMigration(
                        SessionOuterClass.EnvironmentMigrationInfo.newBuilder().setFromMachineName("Mac mini").setToMachineName("Linux Studio")
                            .setFromAgent("claude").setToAgent("codex"),
                    ),
                )
            },
        )
        assertEquals(listOf("migration"), rows.map(::kind))
        val mig = assertIs<TranscriptItem.Migration>(rows.first()).row
        assertEquals("mig-item-1", mig.itemId)
        assertEquals("Mac mini", mig.info.fromMachineName)
        assertEquals("Linux Studio", mig.info.toMachineName)
    }
}
