import Foundation
import HermeshProto
import Testing
@testable import HermeshSessions

private func item(_ seq: UInt64, _ run: String, _ kind: Hermesh_Session_V1_TurnItemKind, _ more: (inout Hermesh_Session_V1_TurnItem) -> Void = { _ in }) -> Hermesh_Session_V1_TurnItem {
    var it = Hermesh_Session_V1_TurnItem()
    it.itemID = "i\(seq)"
    it.runID = run
    it.seq = seq
    it.kind = kind
    it.status = "completed"
    more(&it)
    return it
}

func call(_ kind: String, _ summary: String, id: String? = nil, name: String = "", decision: String = "") -> ToolCall {
    var c = ToolCall()
    c.callID = id ?? summary
    c.kind = kind
    c.summary = summary
    c.name = name
    c.decision = decision
    return c
}

private let projection: Hermesh_Session_V1_SessionProjection = .with {
    $0.session = .with { $0.sessionID = "s_1"; $0.status = .idle }
    $0.runs = [
        .with { $0.runID = "r1"; $0.ordinal = 1; $0.status = .completed; $0.startedAt = .init(date: Date(timeIntervalSince1970: 1_800_000_000)) },
        .with { $0.runID = "r2"; $0.ordinal = 2; $0.status = .interrupted },
    ]
    $0.items = [
        item(1, "r1", .userMessage) { $0.text = "hi" },
        item(2, "r1", .reasoning) { $0.text = "thinking" },
        item(3, "r1", .commandExecution) { $0.toolName = "Bash"; $0.command = "ls"; $0.output = "a\nb" },
        item(4, "r1", .commandExecution) { $0.command = "false"; $0.exitCode = 1; $0.status = "failed" },
        item(5, "r1", .toolCall) { $0.toolName = "Read"; $0.filePath = "README.md"; $0.status = "running" },
        item(6, "r1", .fileChange) { $0.filePath = "a.txt"; $0.diff = "+x" },
        item(7, "r1", .checkpoint) { $0.checkpointID = "c1" },
        item(8, "r1", .assistantMessage) { $0.text = "done" },
        item(9, "r2", .userMessage) { $0.text = "again" },
        item(10, "r2", .assistantMessage) { $0.text = "par" },
    ]
}

private func kind(_ it: TranscriptItem) -> String {
    switch it {
    case .turn: "turn"
    case .user: "user"
    case .agent: "agent"
    case .tool: "tool"
    case .question: "question"
    case .planReview: "planReview"
    case .turnEnd: "turnEnd"
    case .error: "error"
    case .message: "message"
    case .modelSwitch: "modelSwitch"
    case .workspace: "workspace"
    case .migration: "migration"
    }
}

@Test func sessionRowsAndStepsFromProjection() {
    let rows = sessionTranscript(projection)
    #expect(rows.map(kind) == ["turn", "user", "tool", "tool", "tool", "tool", "agent", "turn", "user", "agent", "turnEnd"])
    #expect(Set(rows.map(\.seq)).count == rows.count)
    #expect(rows.map(\.seq) == rows.map(\.seq).sorted())
    if case .turn(_, let n, let at, let wake) = rows[0] {
        #expect(n == 1)
        #expect(at == Date(timeIntervalSince1970: 1_800_000_000))
        #expect(wake.isEmpty)
    } else { Issue.record("no time line first") }
    if case .turnEnd(_, let end, _, _) = rows.last! { #expect(end.failure.kind == .interrupted) } else { Issue.record("no end") }

    guard case .tools(_, let calls)? = groupSteps(rows).first(where: { if case .tools = $0 { true } else { false } }) else {
        Issue.record("no tools"); return
    }
    #expect(calls.map(\.call.kind) == ["shell", "shell", "read", "edit"])
    #expect(calls[0].call.summary == "ls")
    #expect(calls[0].result?.summary == "a\nb")
    #expect(calls[1].result?.isError == true)
    #expect(calls[2].call.summary == "README.md")
    #expect(calls[2].running == false)
    #expect(calls[3].call.summary == "a.txt")
    #expect(calls[3].result?.summary == "+x")
}

@Test func sessionFailureAndQuestion() {
    #expect(sessionFailure(.with { $0.status = .crashed; $0.error = "boom" })?.message == "boom")
    #expect(sessionFailure(.with { $0.status = .idle; $0.error = "rejected" })?.message == "rejected")
    #expect(sessionFailure(.with { $0.status = .running }) == nil)
    let q = sessionQuestion(.with {
        $0.requestID = "req1"
        $0.kind = .userInput
        $0.userInput.questions = [.with { $0.id = "q1"; $0.text = "Color?"; $0.options = [.with { $0.label = "Red" }]; $0.allowOther = true; $0.optional = false }]
    })
    #expect(q.questionID == "req1")
    #expect(q.items[0].text == "Color?")
    #expect(q.items[0].allowOther && !q.items[0].optional)
    #expect(q.items[0].options[0].label == "Red")

    // Settled USER_INPUT runtime request renders as a resolved question row.
    let settledProj: Hermesh_Session_V1_SessionProjection = .with {
        $0.runs = [.with { $0.runID = "r1"; $0.ordinal = 1; $0.status = .completed }]
        $0.requests = [.with {
            $0.requestID = "req1"
            $0.kind = .userInput
            $0.status = .resolved
            $0.resolvedBy = .with { $0.kind = .owner; $0.id = "owner" }
            $0.userInput.questions = [.with { $0.id = "q1"; $0.text = "Proceed?" }]
            $0.resolvedAnswers = ["q1": .with { $0.selectedOptions = ["(Recommended) yes"] }]
        }]
        $0.items = [
            item(1, "r1", .toolCall) { $0.toolName = "Run ask_question"; $0.status = "completed" },
            item(2, "r1", .runtimeRequest) { $0.requestID = "req1" },
        ]
    }
    let qRows = sessionTranscript(settledProj)
    #expect(qRows.count == 2, "Run ask_question wrapper tool call is deduplicated when USER_INPUT exists")
    guard case .question(_, let settledQ, let res?) = qRows[1] else {
        Issue.record("expected resolved question row in \(qRows)")
        return
    }
    #expect(resolutionTitle(res) == "You answered: yes")
    let displayRows = settledQuestionRows(settledQ, resolution: res)
    #expect(displayRows == [
        SettledQuestionRow(prompt: "Proceed?", choices: [ParsedOptionLabel(recommended: true, text: "yes")], status: .answered),
    ])
}

@Test func proposedPlanFormattingAvoidsDuplicateHeadings() {
    let rows = sessionTranscript(.with {
        $0.items = [
            item(1, "r1", .proposedPlan) { $0.planTitle = "Unified Refactor"; $0.text = "1. Build\n2. Test" },
            item(2, "r1", .proposedPlan) { $0.planTitle = "Unified Refactor"; $0.text = "# Unified Refactor\n\n1. Build\n2. Test" },
        ]
    })
    let texts = rows.compactMap { row -> String? in
        if case .agent(_, let text, _) = row { return text }
        return nil
    }
    #expect(texts == [
        "### Unified Refactor\n\n1. Build\n2. Test",
        "# Unified Refactor\n\n1. Build\n2. Test",
    ])
}

@Test func settledPlanReviewEmitsQuietReceiptOnlyWhenResolved() {
    let proj: Hermesh_Session_V1_SessionProjection = .with {
        $0.runs = [.with { $0.runID = "r1"; $0.ordinal = 1; $0.status = .completed }]
        $0.requests = [
            .with {
                $0.requestID = "req-pending"
                $0.kind = .planReview
                $0.status = .pending
                $0.planReview.title = "Pending Plan"
            },
            .with {
                $0.requestID = "req-dismissed"
                $0.kind = .planReview
                $0.status = .dismissed
                $0.planReview.title = "Dismissed Plan"
            },
            .with {
                $0.requestID = "req-expired"
                $0.kind = .planReview
                $0.status = .expired
                $0.planReview.title = "Expired Plan"
            },
            .with {
                $0.requestID = "req-revised"
                $0.kind = .planReview
                $0.status = .resolved
                $0.resolvedDecision = .decline
                $0.resolvedBy = .with { $0.kind = .owner; $0.id = "owner" }
                $0.planReview.title = "  Plan v1  "
            },
            .with {
                $0.requestID = "req-approved"
                $0.kind = .planReview
                $0.status = .resolved
                $0.resolvedDecision = .acceptOnce
                $0.resolvedBy = .with { $0.kind = .owner; $0.id = "owner" }
                $0.planReview.title = "Plan v2"
            },
        ]
        $0.items = [
            item(1, "r1", .runtimeRequest) { $0.requestID = "req-pending" },
            item(2, "r1", .runtimeRequest) { $0.requestID = "req-dismissed" },
            item(3, "r1", .runtimeRequest) { $0.requestID = "req-expired" },
            item(4, "r1", .runtimeRequest) { $0.requestID = "req-revised" },
            item(5, "r1", .runtimeRequest) { $0.requestID = "req-approved" },
        ]
    }
    let rows = sessionTranscript(proj).filter {
        if case .planReview = $0 { return true }
        return false
    }
    #expect(rows == [
        .planReview(seq: 16, title: "Plan v1", approved: false, by: "owner"),
        .planReview(seq: 20, title: "Plan v2", approved: true, by: "owner"),
    ])
}

@Test func theRunUnderWaySaysWhetherItRunsAToolThinksOrReplies() {
    var p = projection
    p.session.status = .running
    p.session.activeRunID = "r2"
    #expect(sessionWork(p) == .working, "only r1 has items: r2 works")
    #expect(liveReasoningText(p) == nil)
    p.items.append(item(11, "r2", .reasoning) { $0.text = "  weigh it\nstep 2  "; $0.streaming = true })
    #expect(sessionWork(p) == .thinking)
    #expect(liveReasoningText(p) == "weigh it\nstep 2")
    p.items[p.items.count - 1].text = "   "
    #expect(liveReasoningText(p) == nil, "withheld or blank reasoning hides preview")
    p.items[p.items.count - 1].text = "weigh it"
    p.items[p.items.count - 1].streaming = false
    #expect(sessionWork(p) == .working, "done thinking, no reply yet")
    #expect(liveReasoningText(p) == nil)
    p.items.append(item(12, "r2", .assistantMessage) { $0.text = "On it"; $0.streaming = true })
    #expect(sessionWork(p) == .replying)
    p.items.append(item(13, "r2", .commandExecution) { $0.command = "go test ./..."; $0.status = "running" })
    #expect(sessionWork(p) == .tool, "a tool running comes first")
    p.items[p.items.count - 3].streaming = true
    #expect(liveReasoningText(p) == nil, "tool running overrides thinking preview")
    p.items[p.items.count - 3].streaming = false
    p.items[p.items.count - 1].status = "completed"
    p.items[p.items.count - 2].streaming = false
    #expect(sessionWork(p) == .working)
    p.session.activeRunID = ""
    #expect(sessionWork(p) == .working, "no run under way")
    #expect(liveReasoningText(p) == nil)
}

@Test func consecutiveToolCallsAreOneStep() {
    let items: [TranscriptItem] = [.user(seq: 1, text: "do", at: nil), .tool(ToolItem(seq: 2, call: call("read", "a.ts"), result: nil, running: false)),
                                   .tool(ToolItem(seq: 3, call: call("read", "b.ts"), result: nil, running: false)),
                                   .tool(ToolItem(seq: 4, call: call("shell", "go test"), result: nil, running: false)),
                                   .agent(seq: 5, text: "ok"), .tool(ToolItem(seq: 6, call: call("edit", "a.ts"), result: nil, running: false))]
    let steps = groupSteps(items)
    #expect(steps.count == 4)
    guard case .tools(_, let calls) = steps[1] else { return }
    #expect(stepSummary(calls) == "Read 2 files · Ran 1 command")
    #expect(stepSummary([ToolItem(seq: 1, call: call("x", "y", decision: "deny"), result: nil, running: false),
                         ToolItem(seq: 2, call: call("weird", "z"), result: nil, running: false)]) == "Denied 1 action · Used 1 tool")
}

@Test func aCallInAFewWords() {
    #expect(toolVerb(call("edit", "x"), running: false) == "Edited")
    #expect(toolVerb(call("shell", "x"), running: true) == "Running")
    #expect(toolVerb(call("shell", "x", decision: "deny"), running: false) == "Denied")
    #expect(toolObject(call("edit", "Write hello.txt", name: "edit")) == "hello.txt")
    #expect(toolObject(call("shell", "Bash go test ./...", name: "Bash")) == "go test ./...")
    #expect(toolObject(call("shell", "echo ran > ran.txt")) == "echo ran > ran.txt")
    #expect(toolObject(call("other", "", name: "Task")) == "Task")
}

@Test func localizedTokenCounts() {
    let counts: [UInt64] = [0, 999, 1000, 1500, 9949, 9950, 10_000, 100_000, 412_000, 1_800_000, 10_000_000,
                            99_999_499, 99_999_500, 1_000_000_000, 1_000_000_000_000, .max]
    #expect(counts.map { tokensText($0, language: "zh-Hans") } ==
        ["0", "999", "1千", "1.5千", "9.9千", "1万", "1万", "10万", "41.2万", "180万", "1000万", "9999.9万", "1亿", "10亿", "1万亿", "18446744.1万亿"])
    #expect(counts.map { tokensText($0, language: "ja") } ==
        ["0", "999", "1千", "1.5千", "9.9千", "1万", "1万", "10万", "41.2万", "180万", "1000万", "9999.9万", "1億", "10億", "1兆", "18446744.1兆"])
    #expect(counts.map { tokensText($0, language: "ko-KR") } ==
        ["0", "999", "1,000", "1,500", "9,949", "9,950", "1만", "10만", "41.2만", "180만", "1000만", "9999.9만", "1억", "10억", "1조", "18446744.1조"])
    #expect([999, 1_500, 412_345, 999_999, 1_000_000, 1_800_000, 999_950_000, 1_500_000_000, 999_950_000_000, 1_200_000_000_000].map { tokensText($0, language: "de-DE") } ==
        ["999", "1K", "412K", "999K", "1 Mio.", "1,8 Mio.", "1 Mrd.", "1,5 Mrd.", "1 Bio.", "1,2 Bio."])
    #expect([412_345, 1_800_000, 1_250_000, 1_000_000, 12].map { tokensText($0, language: "en") } == ["412K", "1.8M", "1.2M", "1M", "12"])
    let large: [UInt64] = [999_949_999, 999_950_000, 1_000_000_000, 1_500_000_000, 999_949_999_999, 999_950_000_000, 1_200_000_000_000, .max]
    #expect(large.map { tokensText($0, language: "en") } == ["999.9M", "1B", "1B", "1.5B", "999.9B", "1T", "1.2T", "18446744.1T"])
}

@Test func timesAndDurations() {
    #expect(clockText(252) == "4:12" && clockText(3723) == "1:02:03")
    #expect(durationText(42) == "42s" && durationText(185) == "3m 05s" && durationText(4320) == "1h 12m")
    #expect(agoText(now.addingTimeInterval(-30), now: now, calendar: utc) == "just now")
    #expect(agoText(now.addingTimeInterval(-720), now: now, calendar: utc) == "12 min ago")
    #expect(minutesLeft(until: now.addingTimeInterval(61), now: now) == "2 min left")
    #expect(turnTimeLine(now.addingTimeInterval(-300), previous: now.addingTimeInterval(-600), now: now, calendar: utc) == nil)
    #expect(turnTimeLine(now.addingTimeInterval(-300), previous: nil, now: now, calendar: utc)?.hasPrefix("Today ") == true)
}

@Test func whatASessionIsDoing() {
    var s = session("abc123", .running)
    s.progress.currentTool = "Edit:/work/abc123/store_test.go"
    s.progress.phase = "editing"
    #expect(phaseText(s) == "Editing store_test.go")
    s.progress.currentTool = "Bash:sh -lc 'go test ./...'"
    s.progress.phase = "running_shell"
    #expect(phaseText(s) == "Running go test ./...")
    s.progress.currentTool = ""
    #expect(phaseText(s) == "Thinking")
    s.status = .waitingInput
    #expect(phaseText(s) == "Waiting for you")
}

@Test func failuresSayWhatToDo() {
    var f = Failure()
    f.kind = .auth
    #expect(failureTitle(.auth) == "Not signed in" && failureAdvice(f).contains("CLI"))
    f.kind = .unknown
    f.hint = "check the logs"
    #expect(failureAdvice(f) == "check the logs")

    let dirtyProj: Hermesh_Session_V1_SessionProjection = .with {
        $0.runs = [.with { $0.runID = "r2"; $0.ordinal = 2; $0.status = .failed }]
        $0.items = [
            item(1, "r2", .workspace) {
                $0.status = "failed"
                $0.text = "/repo has uncommitted changes; commit or stash them before switching to main"
                $0.workspace = .with {
                    $0.mode = .inPlace
                    $0.action = .switch
                    $0.branch = "main"
                    $0.previousBranch = "fix/permission-mode-memory"
                }
            },
        ]
    }
    let dirtySw = failedWorkspaceSwitch(dirtyProj)
    #expect(dirtySw == FailedWorkspaceSwitch(currentBranch: "fix/permission-mode-memory", targetBranch: "main", busy: false))
    if let dirtySw {
        let copy = workspaceSwitchFailureCopy(dirtySw)
        #expect(copy.headline == "Couldn’t switch to main")
        #expect(copy.hint.contains("uncommitted changes"))
        #expect(copy.stayLabel == "Continue on fix/permission-mode-memory")
    }

    let busyProj: Hermesh_Session_V1_SessionProjection = .with {
        $0.runs = [.with { $0.runID = "r2"; $0.ordinal = 2; $0.status = .failed }]
        $0.items = [
            item(1, "r2", .workspace) {
                $0.status = "failed"
                $0.text = #"session "手机权限授权逻辑" is waiting for input in /repo now; finish or stop it before switching branches"#
                $0.workspace = .with {
                    $0.mode = .inPlace
                    $0.action = .switch
                    $0.branch = "main"
                    $0.previousBranch = "fix/permission-mode-memory"
                }
            },
        ]
    }
    let busySw = failedWorkspaceSwitch(busyProj)
    #expect(busySw == FailedWorkspaceSwitch(currentBranch: "fix/permission-mode-memory", targetBranch: "main", busy: true))
    if let busySw {
        let copy = workspaceSwitchFailureCopy(busySw)
        #expect(copy.headline == "Couldn’t switch to main")
        #expect(copy.hint.contains("Another session is currently using this folder"))
        #expect(copy.stayLabel.isEmpty)
    }
}

@Test func transcriptShowsMessagesWithTheOwnersAgentsAndAskers() {
    let p: Hermesh_Session_V1_SessionProjection = .with {
        $0.runs = [
            .with { $0.runID = "r1"; $0.ordinal = 1; $0.status = .completed; $0.author = .with { $0.kind = .externalAgent; $0.id = "c_grok" } },
            .with { $0.runID = "r2"; $0.ordinal = 2; $0.status = .completed; $0.author = .with { $0.kind = .her; $0.id = "c_her" } },
        ]
        $0.items = [
            item(1, "r1", .userMessage) { $0.text = "do it" },
            item(2, "r1", .messageReceived) { $0.mailAddress = "c_helper"; $0.mailName = "helper"; $0.text = "check staging"; $0.mailDelivered = "queued" },
            item(3, "r1", .messageSent) { $0.mailAddress = "c_bot"; $0.text = "halfway" },
            item(4, "r2", .userMessage) { $0.text = "next" },
        ]
    }
    let rows = sessionTranscript(p)
    let msgs = rows.filter { if case .message = $0 { true } else { false } }
    #expect(msgs == [
        .message(seq: 8, incoming: true, name: "helper", text: "check staging", queued: true),
        .message(seq: 12, incoming: false, name: "c_bot", text: "halfway", queued: false),
    ])
    let askers = rows.compactMap { row -> String? in
        if case .user(_, _, _, let asker, _, _, _, _, _) = row { return asker } else { return nil }
    }
    #expect(askers == ["c_grok", "c_her"])

    let att = Hermesh_Session_V1_AttachmentRef.with {
        $0.blobSha256 = String(repeating: "a", count: 64)
        $0.name = "Photo.jpg"
        $0.mimeType = "image/jpeg"
        $0.sizeBytes = 1024
    }
    let withAttachments = sessionTranscript(.with {
        $0.runs = [.with { $0.runID = "r1"; $0.ordinal = 1; $0.status = .running }]
        $0.items = [
            item(1, "r1", .userMessage) { $0.text = "initial"; $0.status = "completed" },
            item(2, "r1", .userMessage) { $0.text = "live steer"; $0.status = "steered" },
            item(3, "r1", .userMessage) { $0.text = ""; $0.attachments = [att]; $0.status = "promoted_to_steer" },
        ]
    })
    let steeredFlags = withAttachments.compactMap { row -> Bool? in
        if case .user(_, _, _, _, _, let steered, _, _, _) = row { return steered } else { return nil }
    }
    #expect(steeredFlags == [false, true, true])
    let userTurns = withAttachments.compactMap { row -> Int? in
        if case .user(_, _, _, _, _, _, _, let turn, _) = row { return turn } else { return nil }
    }
    #expect(userTurns == [1, 0, 0])
    guard case .user(_, let text, _, _, let gotAtts, let isSteered, _, _, _) = withAttachments.last else {
        Issue.record("expected user row with attachments")
        return
    }
    #expect(text == "" && gotAtts == [att] && isSteered)
}

// A message's quotes and marks reach its row as the machine kept them (docs/message-select-reply.md §5), words or none.
@Test func userRowsCarryTheirQuotes() {
    let q = Hermesh_Session_V1_MessageQuote.with { $0.itemID = "itm_a"; $0.text = "用 ScrollView 包住表单"; $0.partial = true; $0.note = "先不要"; $0.mark = true }
    let rows = sessionTranscript(.with {
        $0.runs = [.with { $0.runID = "r1"; $0.ordinal = 1; $0.status = .completed }]
        $0.items = [item(1, "r1", .userMessage) { $0.text = ""; $0.quotes = [q]; $0.status = "completed" }]
    })
    guard case .user(_, let text, _, _, _, _, _, _, let quotes) = rows.first(where: { if case .user = $0 { true } else { false } }) else {
        Issue.record("expected a user row")
        return
    }
    #expect(text == "" && quotes == [q])
    // A message's row and its turn item find each other: what the page quotes is the row's own item.
    let row = rows.first { if case .user = $0 { true } else { false } }!
    #expect(transcriptItemSeq(row.seq) == 1 && transcriptRowSeq(1) == row.seq)
    #expect(transcriptItemSeq(row.seq + 2) == nil)
}

@Test func partialOutputIsAPreviewOrLongerThanTheSummary() {
    var r = ToolResult()
    r.summary = "ok"
    r.size = 2
    #expect(!partialOutput(r))
    r.size = 70_000
    #expect(partialOutput(r))
    r.size = 2
    r.preview = true
    #expect(partialOutput(r))

    var c = ToolCall()
    c.input = "{\"path\":\"a.go\"}"
    c.inputSize = UInt64(c.input.utf8.count)
    #expect(!partialInput(c))
    c.inputTruncated = true
    c.inputBlobSha256 = "sha_in"
    c.inputSize = 40_000
    #expect(partialInput(c))

    let compactedEdit = sessionTranscript(.with {
        $0.runs = [.with { $0.runID = "r1"; $0.ordinal = 1; $0.status = .completed }]
        $0.items = [item(1, "r1", .fileChange) {
            $0.itemID = "edit_1"
            $0.filePath = "internal/kernel/files.go"
            $0.diff = ""
            $0.outputSize = 2_048
            $0.outputTruncated = true
            $0.outputBlobSha256 = "turnitem:s_1:edit_1:diff"
        }]
    })
    guard case .tool(let editTool) = compactedEdit.last, let editRes = editTool.result else {
        Issue.record("expected compacted fileChange tool row")
        return
    }
    #expect(partialOutput(editRes))
    #expect(editRes.blobSha256 == "turnitem:s_1:edit_1:diff")
}

@Test func interrupterIsWhoTheMachineRecorded() {
    var f = Failure()
    f.kind = .interrupted
    f.message = "interrupted by owner"
    #expect(interrupter(f) == "owner")
    f.message = "interrupted by c_abc"
    #expect(interrupter(f) == "c_abc")
    f.message = "steered by owner"
    #expect(interrupter(f) == "owner")
    f.message = "steered by c_abc"
    #expect(interrupter(f) == "c_abc")
    f.message = "agent revoked"
    #expect(interrupter(f) == nil)
    f.kind = .rateLimit
    f.message = "interrupted by owner"
    #expect(interrupter(f) == nil)
    #expect(interrupter(nil) == nil)
}

/// A first turn's WORKSPACE item is a row of its own, never in a group of tools; a failed one says why itself, so the
/// run's own error is not shown again.
@Test func workspaceStepIsARowOfItsOwn() {
    var p = Hermesh_Session_V1_SessionProjection()
    p.session.sessionID = "s"
    p.runs = [.with { $0.runID = "r1"; $0.ordinal = 1 }]
    let ws = Hermesh_Session_V1_WorkspaceStep.with {
        $0.mode = .worktree; $0.action = .create; $0.branch = "hermesh/s"; $0.baseRef = "main"; $0.path = "/wt/s"
    }
    p.items = [
        .with { $0.itemID = "u"; $0.runID = "r1"; $0.seq = 1; $0.kind = .userMessage; $0.text = "hi" },
        .with { $0.itemID = "w"; $0.runID = "r1"; $0.seq = 2; $0.kind = .workspace; $0.status = "running"; $0.workspace = ws },
        .with { $0.itemID = "t"; $0.runID = "r1"; $0.seq = 3; $0.kind = .commandExecution; $0.status = "completed"; $0.command = "ls" },
    ]
    var steps = groupSteps(sessionTranscript(p))
    guard case .item(.workspace(let row)) = steps[2] else { Issue.record("\(steps)"); return }
    #expect(row.state == .running && row.title.code == "main")
    #expect(steps.count == 4, "the tool after it is a group of its own")

    p.items[1].status = "completed"
    steps = groupSteps(sessionTranscript(p))
    guard case .item(.workspace(let done)) = steps[2] else { Issue.record("\(steps)"); return }
    #expect(done.state == .done && done.title.code == "hermesh/s")
    #expect(done.details.map(\.value) == ["Separate worktree", "hermesh/s", "main", "/wt/s"])

    // Failed: the row says why, and the run's error item is not a row too.
    p.items = [p.items[0], p.items[1], .with { $0.itemID = "e"; $0.runID = "r1"; $0.seq = 3; $0.kind = .error; $0.text = "no main" }]
    p.items[1].status = "failed"
    p.items[1].failure = .with { $0.message = "no main" }
    let rows = sessionTranscript(p)
    #expect(!rows.contains { if case .error = $0 { true } else { false } })
    guard case .workspace(let failed) = rows.last else { Issue.record("\(rows)"); return }
    #expect(failed.state == .failed && failed.details.map(\.value) == ["no main"])
    #expect(workspaceFailedRun(p) == "r1")

    // A switch says where the folder was.
    var sw = ws
    sw.mode = .inPlace; sw.action = .switch; sw.branch = "feat"; sw.previousBranch = "main"; sw.baseRef = ""
    let row2 = WorkspaceRow(seq: 1, state: .done, step: sw)
    #expect(row2.title.code == "feat" && row2.details.map(\.value) == ["In place", "feat (was main)", "/wt/s"])
}

@Test func projectGroupWorkspaceRowNamesEachRepository() {
    var ws = Hermesh_Session_V1_WorkspaceStep()
    ws.mode = .worktree; ws.action = .create; ws.branch = "hermesh/s"; ws.baseRef = "release"; ws.path = "/wt/s"
    ws.members = [
        .with { $0.projectID = "shop-api"; $0.mount = "api"; $0.baseRef = "release" },
        .with { $0.projectID = "shop-web"; $0.mount = "web"; $0.baseRef = "main"; $0.baseFellBack = true },
    ]
    #expect(WorkspaceRow(seq: 1, state: .running, step: ws).title == ("Making worktrees in 2 repositories", ""))
    let row = WorkspaceRow(seq: 1, state: .done, step: ws)
    #expect(row.title == ("New branch in 2 repositories", "hermesh/s"))
    #expect(row.details.map(\.label) == ["Where", "Branch", "shop-api", "shop-web", "Folder"])
    #expect(row.details[3].value == "web · from main · release isn’t in it: its own default base branch")
    ws.mode = .inPlace; ws.action = .keep; ws.branch = ""; ws.baseRef = ""
    let kept = WorkspaceRow(seq: 1, state: .done, step: ws)
    #expect(kept.title == ("Working in place in 2 repositories", ""))
    #expect(kept.details.map(\.value) == ["In place", "api · on release", "web · on main", "/wt/s"])
}

@Test func activeTodoStepsAndFocusTrackTurnChainAndAutoCollapse() {
    var p = Hermesh_Session_V1_SessionProjection()
    p.session = .with { $0.sessionID = "s_todo"; $0.status = .running; $0.activeRunID = "r1" }
    p.runs = [
        .with { $0.runID = "r1"; $0.ordinal = 1; $0.status = .running; $0.author = .with { $0.kind = .owner; $0.id = "dev" } },
    ]
    p.items = [
        item(1, "r1", .userMessage) { $0.text = "optimize halo" },
        item(2, "r1", .todoList) {
            $0.itemID = "r1:todo:todo"
            $0.text = "Inspecting motion constraints"
            $0.todoSteps = [
                .with { $0.text = "Check motion tests"; $0.status = "in_progress" },
                .with { $0.text = "Rewrite CALayer sprite"; $0.status = "pending" },
            ]
        },
    ]

    #expect(activeTodoSteps(p) == [
        TodoStepView(text: "Check motion tests", status: .inProgress),
        TodoStepView(text: "Rewrite CALayer sprite", status: .pending),
    ])
    #expect(sessionFocusText(p) == "Inspecting motion constraints")

    p.items.append(item(3, "r1", .reasoning) { $0.text = "thinking..."; $0.streaming = true })
    #expect(sessionFocusText(p) == nil)
    p.items[2].streaming = false

    p.items[1].text = ""
    p.items.append(item(4, "r1", .commandExecution) { $0.command = "pnpm bench"; $0.text = "Run GPU benchmark"; $0.status = "running" })
    #expect(sessionFocusText(p) == "Run GPU benchmark")
    p.items[3].status = "completed"
    #expect(sessionFocusText(p) == "Check motion tests")

    p.session.status = .idle
    p.session.activeRunID = ""
    p.session.activeBackgroundCount = 1
    #expect(activeTodoSteps(p).count == 2)

    p.runs.append(.with { $0.runID = "r2"; $0.ordinal = 2; $0.status = .running; $0.author = .with { $0.kind = .system }; $0.wakeReason = "Run GPU benchmark" })
    p.session.status = .running
    p.session.activeRunID = "r2"
    #expect(activeTodoSteps(p).count == 2)

    // Focus-only update in continuation run r2 updates focus without wiping r1's checklist steps:
    p.items.append(item(5, "r2", .todoList) {
        $0.itemID = "r2:todo:todo"
        $0.text = "Summarizing GPU benchmark results"
    })
    #expect(activeTodoSteps(p).count == 2)
    #expect(sessionFocusText(p) == "Summarizing GPU benchmark results")

    p.runs.append(.with { $0.runID = "r3"; $0.ordinal = 3; $0.status = .running; $0.author = .with { $0.kind = .owner } })
    p.session.activeRunID = "r3"
    #expect(activeTodoSteps(p).isEmpty)

    // Legacy leaked "Run update_steps" TOOL_CALL items are hidden from transcript rows and drive checklist + focus:
    p.items.append(item(6, "r3", .toolCall) {
        $0.itemID = "r3:call_legacy_steps"
        $0.toolName = "Run update_steps"
        $0.status = "completed"
        $0.input = #"{"steps":[{"title":"Add Git status helpers","status":"done"},{"title":"Verify with HermeshKit and iOS Simulator tests","status":"in_progress"}]}"#
    })
    #expect(!sessionTranscript(p).contains { if case .tool(let t) = $0 { t.call.name.contains("update_steps") } else { false } })
    #expect(activeTodoSteps(p) == [
        TodoStepView(text: "Add Git status helpers", status: .completed),
        TodoStepView(text: "Verify with HermeshKit and iOS Simulator tests", status: .inProgress),
    ])
    #expect(sessionFocusText(p) == "Verify with HermeshKit and iOS Simulator tests")

    p.items.append(item(7, "r3", .todoList) {
        $0.itemID = "r3:todo:todo"
        $0.todoSteps = [
            .with { $0.text = "Step A"; $0.status = "done" },
            .with { $0.text = "Step B"; $0.status = "skipped" },
        ]
    })
    #expect(activeTodoSteps(p).isEmpty)
}

@Test func windowTodoStepsExposesAllStepsInOrderAndDeduplicatesFocus() {
    #expect(windowTodoSteps([]) == nil)

    let short = windowTodoSteps([
        TodoStepView(text: "Check motion constraints", status: .completed),
        TodoStepView(text: "Rewrite CALayer halo", status: .inProgress),
        TodoStepView(text: "Verify GPU usage", status: .pending),
    ], workText: "Rewrite CALayer halo")!
    #expect(short.all.count == 3)
    #expect(short.stepNumber == 2)
    #expect(short.active.map(\.index) == [1])
    #expect(short.subFocus == nil)

    let long = windowTodoSteps([
        TodoStepView(text: "Sync main", status: .completed),
        TodoStepView(text: "Backup SQLite", status: .completed),
        TodoStepView(text: "Clean cache", status: .skipped),
        TodoStepView(text: "Subagent 1: Desktop E2E", status: .inProgress),
        TodoStepView(text: "Subagent 2: iOS XCUITest", status: .inProgress),
        TodoStepView(text: "Bundle Hermesh.app", status: .pending),
        TodoStepView(text: "Update docs", status: .pending),
    ], workText: "Running Playwright and Simulator suites")!
    #expect(long.all.count == 7)
    #expect(long.total == 7)
    #expect(long.stepNumber == 4)
    #expect(long.active.map(\.index) == [3, 4])
    #expect(long.subFocus == "Running Playwright and Simulator suites")
    // Neighbouring in-progress steps share one rail; every other step is off it:
    #expect(long.all.map(\.rail) == [nil, nil, nil, .first, .last, nil, nil])
    #expect(short.all.map(\.rail) == [nil, nil, nil])

    // Three together have a middle; a failed step is active but never on a rail, nor is a lone in-progress step:
    let mixed = windowTodoSteps([
        TodoStepView(text: "A", status: .inProgress),
        TodoStepView(text: "B", status: .inProgress),
        TodoStepView(text: "C", status: .inProgress),
        TodoStepView(text: "D", status: .failed),
        TodoStepView(text: "E", status: .inProgress),
        TodoStepView(text: "F", status: .pending),
    ])!
    #expect(mixed.all.map(\.rail) == [.first, .middle, .last, nil, nil, nil])
    #expect(mixed.active.map(\.index) == [0, 1, 2, 3, 4])
}

@Test func parseTransientRetryAndStepWaitDisambiguation() {
    #expect(parseTransientRetry(nil) == nil)
    #expect(parseTransientRetry("cargo build --workspace") == nil)
    #expect(parseTransientRetry("Analyzing network connection pool") == nil)

    #expect(
        parseTransientRetry(#"attempt 2 failed (Post "https://daily-cloudcode-pa.googleapis.com/v1internal:streamGenerateContent?alt=sse": EOF), retrying in 6.8s"#)
            == TransientRetryInfo(kind: .network, attempt: 2)
    )
    #expect(parseTransientRetry("Reconnecting... 3/5") == TransientRetryInfo(kind: .network, attempt: 3))
    #expect(
        parseTransientRetry("attempt 1 failed (HTTP 429 Too Many Requests), retrying in 5.0s")
            == TransientRetryInfo(kind: .rateLimit, attempt: 1)
    )
    #expect(parseTransientRetry("HTTP 503 Service Unavailable, retrying in 4s") == TransientRetryInfo(kind: .server))
    #expect(
        parseTransientRetry("attempt 3 failed (transport error (Unavailable, HTTP 503): No capacity available for model gemini-4-neon-high on the server: UNAVAILABLE (code 503): No capacity…")
            == TransientRetryInfo(kind: .server, attempt: 3)
    )
    #expect(
        parseTransientRetry("attempt 2 failed (HTTP 529 overloaded_error), retrying in 4.0s")
            == TransientRetryInfo(kind: .server, attempt: 2)
    )
    #expect(
        parseTransientRetry("Selected model is at capacity. Please try a different model.")
            == TransientRetryInfo(kind: .server)
    )
    #expect(
        parseTransientRetry("service busy, retrying in 15s (2 of 3)")
            == TransientRetryInfo(kind: .server, attempt: 2)
    )
    #expect(
        parseTransientRetry("rate limited, retrying in 15s (1 of 3)")
            == TransientRetryInfo(kind: .rateLimit, attempt: 1)
    )
    #expect(
        parseTransientRetry("connection interrupted, retrying in 5s (1 of 3)")
            == TransientRetryInfo(kind: .network, attempt: 1)
    )
    #expect(parseTransientRetry("API error, retrying in 2s") == TransientRetryInfo(kind: .generic))

    let t0 = Date(timeIntervalSince1970: 1_800_000_000)
    // First-step wait (<15s after turn start) does not show duplicate step timer:
    #expect(shouldShowStepWait(turnSince: t0, quietSince: t0.addingTimeInterval(10), now: t0.addingTimeInterval(60)) == nil)
    // Multi-step turn (<30s quiet wait) stays plain:
    let quiet = t0.addingTimeInterval(120)
    #expect(shouldShowStepWait(turnSince: t0, quietSince: quiet, now: quiet.addingTimeInterval(20)) == nil)
    // Multi-step turn (>=30s quiet wait) returns step wait seconds:
    #expect(shouldShowStepWait(turnSince: t0, quietSince: quiet, now: quiet.addingTimeInterval(45)) == 45)
}

@Test func sessionWaitKindDistinguishesFirstResponseAnalyzingAndGenerating() {
    func mkProj(items: [Hermesh_Session_V1_TurnItem], systemWake: Bool = false) -> Hermesh_Session_V1_SessionProjection {
        var p = Hermesh_Session_V1_SessionProjection()
        p.session.sessionID = "s_wait"
        p.session.status = .running
        p.session.activeRunID = "r1"
        p.session.progress.quietSince = .init(date: Date(timeIntervalSince1970: 1_800_000_020))
        var run = Hermesh_Session_V1_Run()
        run.runID = "r1"
        run.status = .running
        if systemWake {
            run.author.kind = .system
            run.author.id = "system"
        }
        p.runs = [run]
        p.items = items
        return p
    }

    func item(_ id: String, _ kind: Hermesh_Session_V1_TurnItemKind) -> Hermesh_Session_V1_TurnItem {
        var it = Hermesh_Session_V1_TurnItem()
        it.itemID = id
        it.runID = "r1"
        it.kind = kind
        it.status = "completed"
        return it
    }

    #expect(sessionWaitKind(mkProj(items: [item("u1", .userMessage), item("ws", .workspace), item("e1", .error)])) == .firstResponse)
    #expect(sessionWaitKind(mkProj(items: [], systemWake: true)) == .analyzingResults)

    let rsn1 = item("rsn1", .reasoning)
    #expect(sessionWaitKind(mkProj(items: [rsn1])) == .generatingContent)

    let tool1 = item("call1", .toolCall)
    #expect(sessionWaitKind(mkProj(items: [rsn1, tool1])) == .analyzingResults)

    let rsn2 = item("rsn2", .reasoning)
    #expect(sessionWaitKind(mkProj(items: [rsn1, tool1, rsn2])) == .generatingContent)
}

@Test func queuedInboundMailShowsOnlyInQueueUntilStartedAndClearsQueuedBadgeOnOwnTurn() {
    let herActor: Hermesh_Session_V1_Actor = .with {
        $0.kind = .her
        $0.id = "c_her"
        $0.label = "Her on yee-homebook"
    }
    let ownerActor: Hermesh_Session_V1_Actor = .with {
        $0.kind = .owner
        $0.id = "owner"
        $0.label = "Owner"
    }

    let whileQueued: Hermesh_Session_V1_SessionProjection = .with {
        $0.session = .with { $0.sessionID = "s_qm"; $0.status = .running; $0.activeRunID = "r2" }
        $0.runs = [
            .with { $0.runID = "r2"; $0.ordinal = 2; $0.status = .running; $0.author = ownerActor; $0.prompt = "clean disk" },
            .with {
                $0.runID = "r3"
                $0.ordinal = 0
                $0.status = .queued
                $0.queueOrder = 1000
                $0.author = herActor
                $0.prompt = "[Hermesh] wrapper\n\nplease commit and push"
            },
        ]
        $0.items = [
            item(1, "r2", .userMessage) { $0.text = "clean disk" },
            item(2, "r3", .messageReceived) {
                $0.mailName = "Her on yee-homebook"
                $0.mailAddress = "c_her"
                $0.text = "please commit and push"
                $0.mailDelivered = "queued"
            },
            item(3, "r2", .assistantMessage) { $0.text = "PR #63 created" },
        ]
    }

    let midRows = sessionTranscript(whileQueued)
    #expect(midRows.filter { if case .message = $0 { true } else { false } }.isEmpty)
    let midTurns = midRows.compactMap { row -> Int? in
        if case .turn(_, let t, _, _) = row { return t } else { return nil }
    }
    #expect(midTurns == [2])
    let qRuns = queuedRuns(of: whileQueued)
    #expect(qRuns.map(\.runID) == ["r3"])
    #expect(queuedRunSender(of: whileQueued, run: qRuns[0]) == "Her on yee-homebook")
    #expect(queuedRunText(of: whileQueued, run: qRuns[0]) == "please commit and push")

    let onceStarted: Hermesh_Session_V1_SessionProjection = .with {
        $0.session = .with { $0.sessionID = "s_qm"; $0.status = .idle }
        $0.runs = [
            .with { $0.runID = "r2"; $0.ordinal = 2; $0.status = .completed; $0.author = ownerActor; $0.prompt = "clean disk" },
            .with { $0.runID = "r3"; $0.ordinal = 3; $0.status = .completed; $0.author = herActor; $0.prompt = "please commit and push" },
        ]
        $0.items = [
            item(1, "r2", .userMessage) { $0.text = "clean disk" },
            item(3, "r2", .assistantMessage) { $0.text = "PR #63 created" },
            item(4, "r3", .messageReceived) {
                $0.mailName = "Her on yee-homebook"
                $0.mailAddress = "c_her"
                $0.text = "please commit and push"
                $0.mailDelivered = "queued"
            },
            item(5, "r3", .assistantMessage) { $0.text = "already clean" },
        ]
    }

    let doneRows = sessionTranscript(onceStarted)
    let doneTurns = doneRows.compactMap { row -> Int? in
        if case .turn(_, let t, _, _) = row { return t } else { return nil }
    }
    #expect(doneTurns == [2, 3])
    let doneMsgs = doneRows.filter { if case .message = $0 { true } else { false } }
    #expect(doneMsgs == [
        .message(seq: 16, incoming: true, name: "Her on yee-homebook", text: "please commit and push", queued: false),
    ])
}

@Test func modelSwitchRowsAppearBetweenTurnsAndSkipSameModelHandoffs() {
    let proj: Hermesh_Session_V1_SessionProjection = .with {
        $0.session = .with { $0.sessionID = "s_msw"; $0.status = .idle }
        $0.runs = [
            .with { $0.runID = "r1"; $0.ordinal = 1; $0.status = .completed },
            .with { $0.runID = "r2"; $0.ordinal = 2; $0.status = .completed },
            .with { $0.runID = "r3"; $0.ordinal = 3; $0.status = .completed },
            .with { $0.runID = "r4"; $0.ordinal = 4; $0.status = .completed },
        ]
        $0.items = [
            item(1, "r1", .userMessage) { $0.text = "turn 1" },
            item(2, "r1", .assistantMessage) { $0.text = "reply 1" },
            item(3, "r2", .modelSwitch) {
                $0.fromSelection = .with { $0.instanceID = "claude"; $0.model = "claude-sonnet-4-6" }
                $0.toSelection = .with { $0.instanceID = "claude"; $0.model = "claude-opus-4-6" }
            },
            item(4, "r2", .userMessage) { $0.text = "turn 2" },
            item(5, "r3", .handoff) {
                $0.fromSelection = .with { $0.instanceID = "claude"; $0.model = "claude-opus-4-6" }
                $0.toSelection = .with { $0.instanceID = "claude"; $0.model = "claude-opus-4-6" }
                $0.handoffStrategy = "transcript_pack"
            },
            item(6, "r3", .userMessage) { $0.text = "turn 3" },
            item(7, "r4", .handoff) {
                $0.fromSelection = .with { $0.instanceID = "claude"; $0.model = "claude-opus-4-6" }
                $0.toSelection = .with { $0.instanceID = "codex"; $0.model = "gpt-5.4" }
                $0.handoffStrategy = "cross_provider_summary"
            },
            item(8, "r4", .userMessage) { $0.text = "turn 4" },
        ]
    }
    let rows = sessionTranscript(proj)
    #expect(rows.map(kind) == [
        "turn", "user", "agent",
        "turn", "modelSwitch", "user",
        "turn", "user",
        "turn", "modelSwitch", "user",
    ])
    let switches = rows.compactMap { row -> ModelSwitchRow? in
        if case .modelSwitch(let m) = row { return m } else { return nil }
    }
    #expect(switches.count == 2)
    #expect(switchEndpointLabel(switches[0].from, crossProvider: false) == "Sonnet 4.6")
    #expect(switchEndpointLabel(switches[0].to, crossProvider: false) == "Opus 4.6")
    #expect(switchEndpointLabel(switches[1].from, crossProvider: true) == "Claude Code · Opus 4.6")
    #expect(switchEndpointLabel(switches[1].to, crossProvider: true) == "Codex · gpt-5.4")
}

@Test func turnRepliesJoinsTurnProseAtTurnEnd() {
    var shell = ToolCall()
    shell.callID = "c1"
    shell.kind = "shell"
    shell.summary = "ls"
    let steps = groupSteps([
        .turn(seq: 1, turn: 1, at: nil),
        .agent(seq: 2, text: "first part\n"),
        .tool(ToolItem(seq: 3, call: shell, result: nil, running: false)),
        .agent(seq: 4, text: "  indented final"),
        .tool(ToolItem(seq: 5, call: shell, result: nil, running: false)),
        .turn(seq: 6, turn: 2, at: nil),
        .agent(seq: 7, text: "next turn start"),
        .tool(ToolItem(seq: 8, call: shell, result: nil, running: false)),
        .agent(seq: 9, text: "next turn end"),
    ])
    #expect(turnReplies(steps, running: true) == [4: "first part\n\n  indented final"])
    #expect(turnReplies(steps, running: false) == [
        4: "first part\n\n  indented final",
        9: "next turn start\n\nnext turn end",
    ])
}

@Test func sessionTranscriptEmitsEnvironmentMigrationRow() {
    var proj = Hermesh_Session_V1_SessionProjection()
    proj.items = [
        .with {
            $0.itemID = "mig-item-1"
            $0.seq = 2
            $0.kind = .environmentMigration
            $0.migration = .with {
                $0.fromMachineName = "Mac mini"
                $0.toMachineName = "Linux Studio"
                $0.fromAgent = "claude"
                $0.toAgent = "codex"
            }
        }
    ]
    let rows = sessionTranscript(proj)
    #expect(rows.map(kind) == ["migration"])
    if case .migration(let mig) = rows.first {
        #expect(mig.itemID == "mig-item-1")
        #expect(mig.info.fromMachineName == "Mac mini")
        #expect(mig.info.toMachineName == "Linux Studio")
    }
}
