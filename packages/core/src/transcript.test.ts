import { describe, expect, it, test } from "vitest";
import { create, type MessageInitShape } from "@bufbuild/protobuf";
import { timestampFromDate } from "@bufbuild/protobuf/wkt";
import {
  ActorKind,
  ActorSchema,
  BackgroundTaskKind,
  BackgroundTaskSchema,
  BackgroundTaskStatus,
  FailureKind,
  QuestionAnswerSchema,
  QuestionItemSchema,
  QuestionOptionSchema,
  QuestionResolution,
  QuestionResolvedSchema,
  RunSchema,
  RunStatus,
  RuntimeRequestKind,
  RuntimeRequestSchema,
  RuntimeRequestStatus,
  SessionProgressSchema,
  SessionProjectionSchema,
  SessionSchema,
  SessionStatus,
  TurnItemKind,
  TurnItemSchema,
  UserInputPayloadSchema,
  WorkspaceAction,
  WorkspaceStepSchema,
} from "@hermesh/proto/session";
import { Workspace } from "@hermesh/proto/identity";
import { groupSteps, replyEnds, stepSummary } from "./steps";
import {
  parseTransientRetry,
  sessionWaitKind,
  shouldShowStepWait,
  switchEndpointLabel,
} from "./transcript";
import {
  activeTodoSteps,
  windowTodoSteps,
  interruptAttribution,
  interrupter,
  isInterruption,
  resolutionTitle,
  sessionFocusText,
  sessionFailure,
  sessionLiveReplies,
  sessionQuestion,
  sessionWork,
  liveReasoningText,
  sessionTranscript,
  failedWorkspaceSwitch,
  workspaceDetails,
  workspaceFailedRun,
  workspaceSwitchFailureCopy,
  workspaceTitle,
  type WorkspaceRow,
} from "./transcript";

const at = new Date("2026-11-23T10:00:00Z");
const item = (seq: number, runId: string, kind: TurnItemKind, more: MessageInitShape<typeof TurnItemSchema> = {}) =>
  create(TurnItemSchema, { itemId: `i${seq}`, runId, seq: BigInt(seq), kind, status: "completed", ...more });

describe("unified session transcript", () => {
  const proj = create(SessionProjectionSchema, {
    session: create(SessionSchema, { sessionId: "s_1", status: SessionStatus.IDLE }),
    runs: [
      create(RunSchema, {
        runId: "r1",
        ordinal: 1,
        status: RunStatus.COMPLETED,
        startedAt: timestampFromDate(at),
        author: create(ActorSchema, { kind: ActorKind.EXTERNAL_AGENT, id: "c_bot" }),
      }),
      create(RunSchema, { runId: "r2", ordinal: 2, status: RunStatus.INTERRUPTED, errorMessage: "interrupted by owner" }),
    ],
    items: [
      item(1, "r1", TurnItemKind.USER_MESSAGE, { text: "hi" }),
      item(2, "r1", TurnItemKind.REASONING, { text: "thinking" }),
      item(3, "r1", TurnItemKind.COMMAND_EXECUTION, { toolName: "Bash", command: "ls", output: "a\nb" }),
      item(4, "r1", TurnItemKind.COMMAND_EXECUTION, { command: "false", exitCode: 1, status: "failed" }),
      item(5, "r1", TurnItemKind.TOOL_CALL, { toolName: "Read", filePath: "README.md", status: "running" }),
      item(6, "r1", TurnItemKind.FILE_CHANGE, { filePath: "a.txt", diff: "+x" }),
      item(7, "r1", TurnItemKind.CHECKPOINT, { checkpointId: "c1" }),
      item(8, "r1", TurnItemKind.ASSISTANT_MESSAGE, { text: "done" }),
      item(9, "r2", TurnItemKind.USER_MESSAGE, { text: "again" }),
      item(10, "r2", TurnItemKind.ASSISTANT_MESSAGE, { text: "par", streaming: true }),
    ],
  });

  it("makes conversation rows in order with turn asker and leaves out non-rendered metadata items", () => {
    const rows = sessionTranscript(proj);
    expect(rows.map((r) => r.kind)).toEqual(["turn", "user", "tool", "tool", "tool", "tool", "agent", "turn", "user", "agent", "turnEnd"]);
    expect(new Set(rows.map((r) => r.seq)).size).toBe(rows.length);
    const first = rows[0];
    expect(first.kind === "turn" && first.at?.getTime()).toBe(at.getTime());
    expect(first.kind === "turn" && first.asker).toBe("c_bot");
  });

  it("renders inter-agent messages, deduplicates ask_question tool calls, and strips Recommended prefix", () => {
    const withMailAndQ = create(SessionProjectionSchema, {
      requests: [
        create(RuntimeRequestSchema, {
          requestId: "req1",
          runId: "r1",
          kind: RuntimeRequestKind.USER_INPUT,
          status: RuntimeRequestStatus.RESOLVED,
          questionResolution: QuestionResolution.ANSWERED,
          resolvedBy: create(ActorSchema, { kind: ActorKind.OWNER, id: "owner" }),
          resolvedAnswers: { q1: create(QuestionAnswerSchema, { selectedOptions: ["(Recommended) Red"] }) },
          userInput: create(UserInputPayloadSchema, {
            questions: [create(QuestionItemSchema, { id: "q1", text: "Color?", options: [create(QuestionOptionSchema, { id: "o1", label: "(Recommended) Red" })] })],
          }),
        }),
      ],
      items: [
        item(1, "r1", TurnItemKind.MESSAGE_RECEIVED, { mailName: "helper", mailAddress: "c_helper", text: "check staging", mailDelivered: "queued" }),
        item(2, "r1", TurnItemKind.MESSAGE_SENT, { mailName: "bot", mailAddress: "c_bot", text: "halfway" }),
        item(3, "r1", TurnItemKind.TOOL_CALL, { toolName: "Run ask_question", status: "completed" }),
        item(4, "r1", TurnItemKind.RUNTIME_REQUEST, { requestId: "req1" }),
      ],
    });
    const rows = sessionTranscript(withMailAndQ);
    expect(rows.length).toBe(3);
    expect(rows[0]).toMatchObject({ kind: "message", direction: "in", name: "helper", address: "c_helper", text: "check staging", delivered: "queued" });
    expect(rows[1]).toMatchObject({ kind: "message", direction: "out", name: "bot", address: "c_bot", text: "halfway" });
    expect(rows[2]?.kind === "question" && rows[2].resolution?.by).toBe("owner");
    if (rows[2]?.kind === "question" && rows[2].resolution) {
      expect(resolutionTitle(rows[2].resolution)).not.toContain("(Recommended)");
    }
  });

  it("tells tool calls as grouped steps", () => {
    const steps = groupSteps(sessionTranscript(proj));
    const tools = steps.find((s) => s.kind === "tools");
    if (tools?.kind !== "tools") throw new Error("no tools");
    expect(tools.calls.map((c) => c.call.kind)).toEqual(["shell", "shell", "read", "edit"]);
    expect(tools.calls[0].call.summary).toBe("ls");
    expect(tools.calls[0].result?.summary).toBe("a\nb");
    expect(tools.calls[1].result?.isError).toBe(true);
    expect(tools.calls[2].call.summary).toBe("README.md");
    expect(tools.calls[2].running).toBe(false);
    expect(tools.calls[3].call.summary).toBe("a.txt");
    expect(tools.calls[3].result?.summary).toBe("+x");
    expect(stepSummary(tools.calls)).not.toBe("");
  });

  it("streams live output on running commands and preserves output blob references", () => {
    const liveProj = create(SessionProjectionSchema, {
      session: create(SessionSchema, { sessionId: "s_live", status: SessionStatus.RUNNING, activeRunId: "r_live" }),
      runs: [create(RunSchema, { runId: "r_live", ordinal: 1, status: RunStatus.RUNNING })],
      items: [
        item(1, "r_live", TurnItemKind.COMMAND_EXECUTION, { command: "go test ./...", status: "running", output: "ok pkg/a\n" }),
        item(2, "r_live", TurnItemKind.COMMAND_EXECUTION, {
          command: "cat big.log",
          input: '{\n  "command": "cat big.log"\n}',
          inputTruncated: true,
          inputBlobSha256: "sha_in_456",
          inputSize: 20480n,
          status: "completed",
          output: "head...",
          outputTruncated: true,
          outputBlobSha256: "sha_big_123",
          outputSize: 32768n,
        }),
      ],
    });
    const rows = sessionTranscript(liveProj);
    expect(rows[1]?.kind === "tool" && rows[1].running).toBe(true);
    expect(rows[1]?.kind === "tool" && rows[1].result?.summary).toBe("ok pkg/a\n");
    expect(rows[1]?.kind === "tool" && rows[1].result?.isError).toBe(false);
    expect(rows[2]?.kind === "tool" && rows[2].call.input).toContain('"command": "cat big.log"');
    expect(rows[2]?.kind === "tool" && rows[2].call.inputTruncated).toBe(true);
    expect(rows[2]?.kind === "tool" && rows[2].call.inputBlobSha256).toBe("sha_in_456");
    expect(rows[2]?.kind === "tool" && rows[2].call.inputSize).toBe(20480n);
    expect(rows[2]?.kind === "tool" && rows[2].result?.blobSha256).toBe("sha_big_123");
    expect(rows[2]?.kind === "tool" && rows[2].result?.size).toBe(32768n);
  });

  it("ends an interrupted run as an interrupted turn and marks live replies", () => {
    const rows = sessionTranscript(proj);
    const end = rows.at(-1);
    expect(end?.kind === "turnEnd" && end.end.failure?.kind).toBe(FailureKind.INTERRUPTED);
    const steps = groupSteps(rows);
    expect(replyEnds(steps, false).size).toBe(2);
    const live = sessionLiveReplies(proj);
    const agent = rows.filter((r) => r.kind === "agent");
    expect(agent.map((r) => live.has(r.seq))).toEqual([false, true]);
  });

  it("names the person who wrote a message, and whether its owner sent it", () => {
    const zhou = create(ActorSchema, { kind: ActorKind.PERSON, id: "o_zhou", label: "Zhou" });
    const owner = create(ActorSchema, { kind: ActorKind.OWNER, id: "owner" });
    const rows = sessionTranscript(
      create(SessionProjectionSchema, {
        runs: [
          create(RunSchema, { runId: "r1", ordinal: 1, status: RunStatus.COMPLETED, author: zhou, approvedBy: owner }),
        ],
        items: [
          item(1, "r1", TurnItemKind.USER_MESSAGE, { text: "check the tests" }),
          item(2, "r1", TurnItemKind.USER_MESSAGE, { text: "and the docs", actor: owner }),
          item(3, "r1", TurnItemKind.ASSISTANT_MESSAGE, { text: "On it" }),
        ],
      }),
    );
    const users = rows.filter((r) => r.kind === "user");
    expect(users.map((u) => [u.person, u.approved, u.actorKind, u.actorLabel])).toEqual([
      ["Zhou", true, "person", "Zhou"],
      [undefined, undefined, "owner", undefined],
    ]);
  });

  it("preserves actor kind and label for Her and external agents on turns and user messages", () => {
    const her = create(ActorSchema, { kind: ActorKind.HER, id: "c_her", label: "Her" });
    const bot = create(ActorSchema, { kind: ActorKind.EXTERNAL_AGENT, id: "c_bot", label: "Linear Bot" });
    const rows = sessionTranscript(
      create(SessionProjectionSchema, {
        runs: [
          create(RunSchema, { runId: "r1", ordinal: 1, status: RunStatus.COMPLETED, author: her }),
          create(RunSchema, { runId: "r2", ordinal: 2, status: RunStatus.COMPLETED, author: bot }),
        ],
        items: [
          item(1, "r1", TurnItemKind.USER_MESSAGE, { text: "run tests" }),
          item(2, "r2", TurnItemKind.USER_MESSAGE, { text: "close issue" }),
        ],
      }),
    );
    const turns = rows.filter((r) => r.kind === "turn");
    expect(turns.map((t) => [t.asker, t.actorKind, t.actorLabel])).toEqual([
      ["c_her", "her", "Her"],
      ["c_bot", "external_agent", "Linear Bot"],
    ]);
    const users = rows.filter((r) => r.kind === "user");
    expect(users.map((u) => [u.asker, u.actorKind, u.actorLabel, u.person])).toEqual([
      ["c_her", "her", "Her", undefined],
      ["c_bot", "external_agent", "Linear Bot", undefined],
    ]);
  });

  it("reports session failure, questions, proposed plans, and running tools", () => {
    expect(sessionFailure(create(SessionSchema, { status: SessionStatus.CRASHED, error: "boom" }))?.message).toBe("boom");
    expect(sessionFailure(create(SessionSchema, { status: SessionStatus.RUNNING }))).toBeUndefined();

    const q = sessionQuestion(
      create(RuntimeRequestSchema, {
        requestId: "req1",
        kind: RuntimeRequestKind.USER_INPUT,
        userInput: create(UserInputPayloadSchema, {
          questions: [create(QuestionItemSchema, { id: "q1", text: "Color?", options: [create(QuestionOptionSchema, { id: "o1", label: "Red" })], allowOther: true, optional: false })],
        }),
      }),
    );
    expect(q.questionId).toBe("req1");
    expect(q.items[0]).toMatchObject({ id: "q1", text: "Color?", allowOther: true, optional: false });

    const planRows = sessionTranscript(
      create(SessionProjectionSchema, {
        items: [
          item(1, "r1", TurnItemKind.PROPOSED_PLAN, { planTitle: "Unified Session", text: "1. Build\n2. Test" }),
          item(2, "r1", TurnItemKind.PROPOSED_PLAN, { planTitle: "Unified Session", text: "# Unified Session\n\n1. Build\n2. Test" }),
        ],
      }),
    );
    expect(planRows.map((r) => (r.kind === "agent" ? r.text : ""))).toEqual([
      "### Unified Session\n\n1. Build\n2. Test",
      "# Unified Session\n\n1. Build\n2. Test",
    ]);

    // Only the active run counts: r1's tool, reasoning and reply say nothing about r2.
    const workProj = create(SessionProjectionSchema, {
      session: create(SessionSchema, { sessionId: "s_1", status: SessionStatus.RUNNING, activeRunId: "r2" }),
      items: [
        item(1, "r1", TurnItemKind.TOOL_CALL, { toolName: "Read", status: "running" }),
        item(2, "r1", TurnItemKind.REASONING, { streaming: true }),
        item(3, "r1", TurnItemKind.ASSISTANT_MESSAGE, { streaming: true }),
      ],
    });
    expect(sessionWork(workProj)).toBe("working");
    expect(liveReasoningText(workProj)).toBeUndefined();
    workProj.items.push(item(4, "r2", TurnItemKind.REASONING, { text: "  weigh it\nstep 2  ", streaming: true }));
    expect(sessionWork(workProj)).toBe("thinking");
    expect(liveReasoningText(workProj)).toBe("weigh it\nstep 2");
    workProj.items[3].text = "   ";
    expect(liveReasoningText(workProj)).toBeUndefined();
    workProj.items[3].text = "weigh it";
    workProj.items[3].streaming = false;
    expect(sessionWork(workProj)).toBe("working");
    expect(liveReasoningText(workProj)).toBeUndefined();
    workProj.items.push(item(5, "r2", TurnItemKind.ASSISTANT_MESSAGE, { text: "On it", streaming: true }));
    expect(sessionWork(workProj)).toBe("replying");
    workProj.items.push(item(6, "r2", TurnItemKind.COMMAND_EXECUTION, { command: "go test ./...", status: "running" }));
    expect(sessionWork(workProj)).toBe("tool");
    workProj.items[3].streaming = true;
    expect(liveReasoningText(workProj)).toBeUndefined();
    workProj.items[3].streaming = false;
    workProj.items[5].status = "completed";
    workProj.items[4].streaming = false;
    expect(sessionWork(workProj)).toBe("working");
    workProj.session!.activeRunId = "";
    expect(sessionWork(workProj)).toBe("working");
    expect(liveReasoningText(workProj)).toBeUndefined();
  });

  test("prompts say who asked, background commands stay running, and continuation runs surface wakeReason", () => {
    const p = create(SessionProjectionSchema, {
      session: create(SessionSchema, { sessionId: "s_bg", status: SessionStatus.IDLE, activeBackgroundCount: 1 }),
      runs: [
        create(RunSchema, { runId: "r1", ordinal: 1, status: RunStatus.COMPLETED, author: create(ActorSchema, { kind: ActorKind.HER, id: "c_her" }) }),
        create(RunSchema, { runId: "r2", ordinal: 2, status: RunStatus.COMPLETED, author: create(ActorSchema, { kind: ActorKind.OWNER, id: "dev_1" }) }),
        create(RunSchema, { runId: "r3", ordinal: 3, status: RunStatus.COMPLETED, author: create(ActorSchema, { kind: ActorKind.SYSTEM, id: "background" }), wakeReason: "pytest -q" }),
      ],
      items: [
        item(1, "r1", TurnItemKind.USER_MESSAGE, { text: "log in, come back" }),
        item(2, "r1", TurnItemKind.COMMAND_EXECUTION, { itemId: "r1:cmd_bg", command: "make e2e", status: "running" }),
        item(3, "r2", TurnItemKind.USER_MESSAGE, { text: "keep the query too" }),
        item(4, "r3", TurnItemKind.USER_MESSAGE, { text: "also docs", actor: create(ActorSchema, { kind: ActorKind.HER, id: "c_her" }) }),
        item(5, "r3", TurnItemKind.ASSISTANT_MESSAGE, { text: "all passed" }),
      ],
      backgroundTasks: [
        create(BackgroundTaskSchema, {
          taskId: "cmd_bg",
          runId: "r1",
          itemId: "r1:cmd_bg",
          kind: BackgroundTaskKind.COMMAND,
          status: BackgroundTaskStatus.RUNNING,
          awaited: true,
        }),
      ],
    });
    const rows = sessionTranscript(p);
    expect(rows.flatMap((r) => (r.kind === "user" ? [r.asker] : []))).toEqual(["c_her", "owner", "c_her"]);
    const bgTool = rows.find((r) => r.kind === "tool");
    expect(bgTool?.kind === "tool" && bgTool.running).toBe(true);
    expect(bgTool?.kind === "tool" && bgTool.result).toBeUndefined();
    expect(rows.flatMap((r) => (r.kind === "turn" ? [r.wakeReason ?? ""] : []))).toEqual(["", "", "pytest -q"]);
  });

  test("how a question was settled and who interrupted", () => {
    const r = (o: object) => create(QuestionResolvedSchema, o);
    expect(resolutionTitle(r({ resolution: QuestionResolution.ANSWERED, by: "owner", answers: [{ selected: ["红"] }, { text: "深一点" }] }))).toBe(
      "你回答：红；深一点",
    );
    expect(resolutionTitle(r({ resolution: QuestionResolution.DECLINED, by: "c1" }), () => "bot")).toBe("bot 跳过了回答");
    expect(resolutionTitle(r({ resolution: QuestionResolution.TIMED_OUT, by: "hermesh" }))).toBe("无人回答，Agent 已自行继续");
    expect(isInterruption({ kind: FailureKind.INTERRUPTED } as never)).toBe(true);
    expect(interrupter({ kind: FailureKind.INTERRUPTED, message: "interrupted by owner" } as never)).toBe("owner");
    expect(interrupter({ kind: FailureKind.INTERRUPTED, message: "steered by owner" } as never)).toBe("owner");
    expect(interrupter({ kind: FailureKind.INTERRUPTED, message: "steered by c_abc" } as never)).toBe("c_abc");
  });
});

// A first turn's WORKSPACE item is a row of its own, never in a group of tools; a failed one says why itself, so the
// An imported session that went on in a copy says so; other notices are not rows yet.
test("a forked copy's notice is a row", () => {
  const proj = create(SessionProjectionSchema, {
    session: { sessionId: "s" },
    runs: [{ runId: "r1", ordinal: 1 }],
    items: [
      { itemId: "u", runId: "r1", seq: 1n, kind: TurnItemKind.USER_MESSAGE, text: "hi" },
      { itemId: "n", runId: "r1", seq: 2n, kind: TurnItemKind.SYSTEM_NOTICE, code: "forked_copy", text: "forked" },
      { itemId: "o", runId: "r1", seq: 3n, kind: TurnItemKind.SYSTEM_NOTICE, text: "other" },
    ],
  });
  expect(sessionTranscript(proj).map((s) => s.kind)).toEqual(["turn", "user", "notice"]);
});

test("a context compaction's notice is a row of its own, with its code", () => {
  const proj = create(SessionProjectionSchema, {
    session: { sessionId: "s" },
    runs: [{ runId: "r1", ordinal: 1 }],
    items: [
      { itemId: "u", runId: "r1", seq: 1n, kind: TurnItemKind.USER_MESSAGE, text: "hi" },
      { itemId: "n1", runId: "r1", seq: 2n, kind: TurnItemKind.SYSTEM_NOTICE, code: "context_compacted", text: "Context compacted" },
      { itemId: "n2", runId: "", seq: 3n, kind: TurnItemKind.SYSTEM_NOTICE, code: "context_compacted", text: "" },
    ],
  });
  const rows = sessionTranscript(proj);
  expect(rows.map((s) => s.kind)).toEqual(["turn", "user", "notice", "notice"]);
  expect((rows[2] as { code: string }).code).toBe("context_compacted");
  expect((rows[3] as { code: string }).code).toBe("context_compacted");
});

// run's own error is not a row too.
test("the workspace step is a row of its own", () => {
  const step = create(WorkspaceStepSchema, { mode: Workspace.WORKTREE, action: WorkspaceAction.CREATE, branch: "hermesh/s", baseRef: "main", path: "/wt/s" });
  const proj = (status: string, extra: MessageInitShape<typeof TurnItemSchema>[] = []) =>
    create(SessionProjectionSchema, {
      session: { sessionId: "s" },
      runs: [{ runId: "r1", ordinal: 1 }],
      items: [
        { itemId: "u", runId: "r1", seq: 1n, kind: TurnItemKind.USER_MESSAGE, text: "hi" },
        { itemId: "w", runId: "r1", seq: 2n, kind: TurnItemKind.WORKSPACE, status, workspace: step, failure: status === "failed" ? { message: "no main" } : undefined },
        ...extra,
      ],
    });
  const tool = { itemId: "t", runId: "r1", seq: 3n, kind: TurnItemKind.COMMAND_EXECUTION, status: "completed", command: "ls" };
  let steps = groupSteps(sessionTranscript(proj("running", [tool])));
  expect(steps.map((s) => s.kind)).toEqual(["turn", "user", "workspace", "tools"]);
  const running = steps[2] as WorkspaceRow;
  expect(running.state).toBe("running");
  expect(workspaceTitle(running).code).toBe("main");

  steps = groupSteps(sessionTranscript(proj("completed")));
  const done = steps[2] as WorkspaceRow;
  expect(workspaceTitle(done)).toEqual({ text: "从 main 新建了分支", code: "hermesh/s" });
  expect(workspaceDetails(done).map((d) => d.value)).toEqual(["独立 worktree", "hermesh/s", "main", "/wt/s"]);

  const failed = proj("failed", [{ itemId: "e", runId: "r1", seq: 3n, kind: TurnItemKind.ERROR, text: "no main" }]);
  const rows = sessionTranscript(failed);
  expect(rows.some((r) => r.kind === "error")).toBe(false);
  const row = rows.at(-1) as WorkspaceRow;
  expect(row.state).toBe("failed");
  expect(workspaceDetails(row)).toEqual([{ label: "原因", value: "no main" }]);
  expect(workspaceFailedRun(failed)).toBe("r1");

  // A switch says where the folder was.
  const sw = create(WorkspaceStepSchema, { mode: Workspace.IN_PLACE, action: WorkspaceAction.SWITCH, branch: "feat", previousBranch: "main", path: "/repo" });
  const swRow: WorkspaceRow = { kind: "workspace", seq: 1n, state: "done", step: sw, failure: "" };
  expect(workspaceTitle(swRow)).toEqual({ text: "切到了分支", code: "feat" });
  expect(workspaceDetails(swRow).map((d) => d.value)).toEqual(["原地", "feat（原来在 main）", "/repo"]);

  // A project group's: each repository, and the one without the branch asked for.
  const group = create(WorkspaceStepSchema, {
    mode: Workspace.WORKTREE,
    action: WorkspaceAction.CREATE,
    branch: "hermesh/g",
    baseRef: "release/2",
    path: "/wt/g",
    members: [
      { projectId: "shop-api", mount: "api", baseRef: "release/2" },
      { projectId: "shop-web", mount: "web", baseRef: "main", baseFellBack: true },
    ],
  });
  const gRow: WorkspaceRow = { kind: "workspace", seq: 1n, state: "done", step: group, failure: "" };
  expect(workspaceTitle(gRow)).toEqual({ text: "在 2 个仓库里新建了分支", code: "hermesh/g" });
  expect(workspaceDetails(gRow)).toEqual([
    { label: "方式", value: "独立 worktree" },
    { label: "分支", value: "hermesh/g" },
    { label: "shop-api", value: "api · 基于 release/2" },
    { label: "shop-web", value: "web · 基于 main · 没有 release/2，用了默认基准分支" },
    { label: "目录", value: "/wt/g" },
  ]);
  const kept = create(WorkspaceStepSchema, { mode: Workspace.IN_PLACE, action: WorkspaceAction.KEEP, path: "/code/shop", members: [{ projectId: "shop-api", mount: "api", baseRef: "dev" }, { projectId: "shop-web", mount: "web", baseRef: "main" }] });
  const kRow: WorkspaceRow = { kind: "workspace", seq: 1n, state: "done", step: kept, failure: "" };
  expect(workspaceTitle(kRow)).toEqual({ text: "在 2 个仓库里原地工作", code: "" });
  expect(workspaceDetails(kRow).map((d) => d.value)).toEqual(["原地", "api · 分支 dev", "web · 分支 main", "/code/shop"]);
});

test("failedWorkspaceSwitch detects in_place switch failure for the active failed run only", () => {
  const sw = create(WorkspaceStepSchema, {
    mode: Workspace.IN_PLACE,
    action: WorkspaceAction.SWITCH,
    branch: "feat/new",
    previousBranch: "main",
    path: "/repo",
  });
  const switchFailedProj = create(SessionProjectionSchema, {
    session: { sessionId: "s" },
    runs: [{ runId: "r2", ordinal: 2, status: RunStatus.FAILED }],
    items: [
      { itemId: "w2", runId: "r2", seq: 1n, kind: TurnItemKind.WORKSPACE, status: "failed", workspace: sw },
    ],
  });
  expect(failedWorkspaceSwitch(switchFailedProj)).toEqual({ currentBranch: "main", targetBranch: "feat/new" });
  expect(failedWorkspaceSwitch(switchFailedProj, "r2")).toEqual({ currentBranch: "main", targetBranch: "feat/new" });
  expect(workspaceSwitchFailureCopy({ currentBranch: "main", targetBranch: "feat/new" })).toEqual({
    headline: "无法切到分支 feat/new",
    hint: "当前目录位于 main 且有未提交改动。你可以直接留在 main 继续，或手动提交/暂存后再重试。",
    stayLabel: "留在 main 继续",
  });

  // Busy in_place folder (another session running or waiting for input) marks busy=true and omits stayLabel.
  const busyProj = create(SessionProjectionSchema, {
    session: { sessionId: "s" },
    runs: [{ runId: "r2", ordinal: 2, status: RunStatus.FAILED }],
    items: [
      {
        itemId: "w2",
        runId: "r2",
        seq: 1n,
        kind: TurnItemKind.WORKSPACE,
        status: "failed",
        text: 'session "手机权限授权逻辑" is waiting for input in /repo now; finish or stop it before switching branches',
        workspace: sw,
      },
    ],
  });
  expect(failedWorkspaceSwitch(busyProj)).toEqual({ currentBranch: "main", targetBranch: "feat/new", busy: true });
  expect(workspaceSwitchFailureCopy({ currentBranch: "main", targetBranch: "feat/new", busy: true })).toEqual({
    headline: "无法切到分支 feat/new",
    hint: "当前目录正被另一个会话占用（位于分支 main）。请先完成或停止该会话，再点击重试。",
    stayLabel: "",
  });

  // A later run failing for a different reason should not resurrect an earlier switch failure.
  const laterFailedProj = create(SessionProjectionSchema, {
    session: { sessionId: "s" },
    runs: [
      { runId: "r2", ordinal: 2, status: RunStatus.FAILED },
      { runId: "r3", ordinal: 3, status: RunStatus.COMPLETED },
      { runId: "r4", ordinal: 4, status: RunStatus.FAILED },
    ],
    items: [
      { itemId: "w2", runId: "r2", seq: 1n, kind: TurnItemKind.WORKSPACE, status: "failed", workspace: sw },
    ],
  });
  expect(failedWorkspaceSwitch(laterFailedProj)).toBeUndefined();
  expect(failedWorkspaceSwitch(laterFailedProj, "r4")).toBeUndefined();

  // Non-SWITCH workspace failures (e.g. CREATE) or missing previousBranch return undefined.
  const createFailedProj = create(SessionProjectionSchema, {
    session: { sessionId: "s" },
    runs: [{ runId: "r1", ordinal: 1, status: RunStatus.FAILED }],
    items: [
      {
        itemId: "w1",
        runId: "r1",
        seq: 1n,
        kind: TurnItemKind.WORKSPACE,
        status: "failed",
        workspace: create(WorkspaceStepSchema, { mode: Workspace.WORKTREE, action: WorkspaceAction.CREATE, branch: "hermesh/s", baseRef: "main" }),
      },
    ],
  });
  expect(failedWorkspaceSwitch(createFailedProj)).toBeUndefined();
});

  test("user messages preserve their attachments in the transcript, including attachment-only prompts", () => {
  const rows = sessionTranscript(
    create(SessionProjectionSchema, {
      runs: [{ runId: "r1", ordinal: 1 }],
      items: [
        item(1, "r1", TurnItemKind.USER_MESSAGE, {
          text: "",
          attachments: [{ blobSha256: "a".repeat(64), name: "shot.png", mimeType: "image/png", sizeBytes: 512n }],
        }),
        item(2, "r1", TurnItemKind.USER_MESSAGE, {
          text: "mid-turn steer",
          status: "steered",
        }),
      ],
    }),
  );
  const users = rows.filter((r) => r.kind === "user");
  expect(users[0]?.kind === "user" ? users[0].attachments?.map((a) => a.name) : []).toEqual(["shot.png"]);
  expect(users[0]?.kind === "user" ? { runId: users[0].runId, turn: users[0].turn } : {}).toEqual({ runId: "r1", turn: 1 });
  expect(users[1]?.kind === "user" ? users[1].turn : undefined).toBeUndefined();
});

test("activeTodoSteps and sessionFocusText track live turns, background continuations, and auto-collapse", () => {
  const p = create(SessionProjectionSchema, {
    session: create(SessionSchema, { sessionId: "s_todo", status: SessionStatus.RUNNING, activeRunId: "r1" }),
    runs: [
      create(RunSchema, { runId: "r1", ordinal: 1, status: RunStatus.RUNNING, author: create(ActorSchema, { kind: ActorKind.OWNER, id: "dev" }) }),
    ],
    items: [
      item(1, "r1", TurnItemKind.USER_MESSAGE, { text: "optimize halo" }),
      item(2, "r1", TurnItemKind.TODO_LIST, {
        itemId: "r1:todo:todo",
        text: "Inspecting motion constraints",
        todoSteps: [
          { text: "Check motion tests", status: "in_progress" },
          { text: "Rewrite CALayer sprite", status: "pending" },
        ],
      }),
    ],
  });

  // Explicit focus wins while working, but yields to thinking/replying:
  expect(activeTodoSteps(p)).toEqual([
    { text: "Check motion tests", status: "in_progress" },
    { text: "Rewrite CALayer sprite", status: "pending" },
  ]);
  expect(sessionFocusText(p)).toBe("Inspecting motion constraints");

  p.items.push(item(3, "r1", TurnItemKind.REASONING, { text: "weighing...", streaming: true }));
  expect(sessionFocusText(p)).toBeUndefined();
  p.items[2].streaming = false;

  // Without explicit focus, running tool summary wins over in_progress step, and empty summary falls back:
  p.items[1].text = "";
  p.items.push(item(4, "r1", TurnItemKind.COMMAND_EXECUTION, { command: "pnpm bench", text: "Run GPU benchmark", status: "running" }));
  expect(sessionFocusText(p)).toBe("Run GPU benchmark");
  p.items[3].status = "completed";
  expect(sessionFocusText(p)).toBe("Check motion tests");

  // Stays visible while idle waiting on an awaited background task, and carries into SYSTEM continuation run r2:
  p.session!.status = SessionStatus.IDLE;
  p.session!.activeRunId = "";
  p.session!.activeBackgroundCount = 1;
  expect(activeTodoSteps(p)).toHaveLength(2);

  p.runs.push(create(RunSchema, { runId: "r2", ordinal: 2, status: RunStatus.RUNNING, author: create(ActorSchema, { kind: ActorKind.SYSTEM, id: "bg" }), wakeReason: "Run GPU benchmark" }));
  p.session!.status = SessionStatus.RUNNING;
  p.session!.activeRunId = "r2";
  expect(activeTodoSteps(p)).toHaveLength(2);

  // Focus-only update in continuation run r2 updates focus without wiping r1's checklist steps:
  p.items.push(item(5, "r2", TurnItemKind.TODO_LIST, { itemId: "r2:todo:todo", text: "Summarizing GPU benchmark results" }));
  expect(activeTodoSteps(p)).toHaveLength(2);
  expect(sessionFocusText(p)).toBe("Summarizing GPU benchmark results");

  // New user turn r3 does not inherit stale incomplete steps from r1:
  p.runs.push(create(RunSchema, { runId: "r3", ordinal: 3, status: RunStatus.RUNNING, author: create(ActorSchema, { kind: ActorKind.OWNER, id: "dev" }) }));
  p.session!.activeRunId = "r3";
  expect(activeTodoSteps(p)).toEqual([]);

  // Legacy leaked "Run update_steps" / "Run update_focus" TOOL_CALL items are hidden from transcript rows and drive checklist + focus:
  p.items.push(
    item(6, "r3", TurnItemKind.TOOL_CALL, {
      itemId: "r3:call_legacy_steps",
      toolName: "Run update_steps",
      status: "completed",
      input: JSON.stringify({
        steps: [
          { title: "Add Git status helpers", status: "done" },
          { title: "Verify with HermeshKit and iOS Simulator tests", status: "in_progress" },
        ],
      }),
    }),
  );
  expect(sessionTranscript(p).some((r) => r.kind === "tool" && r.call.name.includes("update_steps"))).toBe(false);
  expect(activeTodoSteps(p)).toEqual([
    { text: "Add Git status helpers", status: "completed" },
    { text: "Verify with HermeshKit and iOS Simulator tests", status: "in_progress" },
  ]);
  expect(sessionFocusText(p)).toBe("Verify with HermeshKit and iOS Simulator tests");

  // Auto-collapses when all steps in the active turn are completed/skipped, and clears stale TODO_LIST.text focus:
  p.items.push(
    item(7, "r3", TurnItemKind.TODO_LIST, {
      itemId: "r3:todo:todo",
      text: "Inspecting stale focus before completion",
      todoSteps: [
        { text: "Step A", status: "done" },
        { text: "Step B", status: "skipped" },
      ],
    }),
  );
  expect(activeTodoSteps(p)).toEqual([]);
  expect(sessionFocusText(p)).toBeUndefined();

  // Single-run awaited background task surfaces as focus while awaiting, yields to streaming reply, and ignores DAEMON:
  p.backgroundTasks.push(
    create(BackgroundTaskSchema, {
      taskId: "bg_daemon",
      runId: "r3",
      itemId: "r3:daemon",
      kind: BackgroundTaskKind.DAEMON,
      status: BackgroundTaskStatus.RUNNING,
      title: "Vite dev server",
      awaited: false,
    }),
    create(BackgroundTaskSchema, {
      taskId: "bg_xcode",
      runId: "r3",
      itemId: "r3:xcode",
      kind: BackgroundTaskKind.COMMAND,
      status: BackgroundTaskStatus.RUNNING,
      title: "Run HermeshKit unit tests",
      awaited: true,
    }),
  );
  p.items.push(item(8, "r3", TurnItemKind.COMMAND_EXECUTION, { itemId: "r3:xcode", command: "xcodebuild test", status: "running" }));
  expect(sessionWork(p)).toBe("tool");
  expect(sessionFocusText(p)).toBe("Run HermeshKit unit tests");

  p.items.push(item(9, "r3", TurnItemKind.ASSISTANT_MESSAGE, { text: "All tests passed!", streaming: true }));
  expect(sessionWork(p)).toBe("replying");
  expect(sessionFocusText(p)).toBeUndefined();
});

test("windowTodoSteps exposes all steps in order, handles parallel active steps, and deduplicates focus text", () => {
  expect(windowTodoSteps([])).toBeUndefined();

  // Verbatim workText matching active step is deduplicated:
  const short = windowTodoSteps(
    [
      { text: "Check motion constraints", status: "completed" },
      { text: "Rewrite CALayer halo", status: "in_progress" },
      { text: "Verify GPU usage", status: "pending" },
    ],
    "Rewrite CALayer halo",
  )!;
  expect(short.all).toHaveLength(3);
  expect(short.stepNumber).toBe(2);
  expect(short.active.map((a) => a.index)).toEqual([1]);
  expect(short.subFocus).toBeUndefined();

  // Longer list with parallel in_progress steps and distinct tool focus keeps all steps un-folded:
  const long = windowTodoSteps(
    [
      { text: "Sync main", status: "completed" },
      { text: "Backup SQLite", status: "completed" },
      { text: "Clean cache", status: "skipped" },
      { text: "Subagent 1: Desktop E2E", status: "in_progress" },
      { text: "Subagent 2: iOS XCUITest", status: "in_progress" },
      { text: "Bundle Hermesh.app", status: "pending" },
      { text: "Update docs", status: "pending" },
    ],
    "Running Playwright and Simulator suites",
  )!;
  expect(long.all).toHaveLength(7);
  expect(long.total).toBe(7);
  expect(long.stepNumber).toBe(4);
  expect(long.active.map((a) => a.index)).toEqual([3, 4]);
  expect(long.subFocus).toBe("Running Playwright and Simulator suites");
  // Neighbouring in_progress steps share one rail; every other step is off it:
  expect(long.all.map((s) => s.rail)).toEqual([undefined, undefined, undefined, "first", "last", undefined, undefined]);
  expect(short.all.map((s) => s.rail)).toEqual([undefined, undefined, undefined]);

  // Three together have a middle; a failed step is active but never on a rail, nor is a lone in_progress step:
  const mixed = windowTodoSteps([
    { text: "A", status: "in_progress" },
    { text: "B", status: "in_progress" },
    { text: "C", status: "in_progress" },
    { text: "D", status: "failed" },
    { text: "E", status: "in_progress" },
    { text: "F", status: "pending" },
  ])!;
  expect(mixed.all.map((s) => s.rail)).toEqual(["first", "middle", "last", undefined, undefined, undefined]);
  expect(mixed.active.map((a) => a.index)).toEqual([0, 1, 2, 3, 4]);
});

test("sessionWork and sessionFocusText distinguish quiet model waits, retry hints, and live OS child commands", () => {
  const quietNoHint = create(SessionProjectionSchema, {
    session: create(SessionSchema, {
      sessionId: "s_quiet",
      status: SessionStatus.RUNNING,
      activeRunId: "r1",
      progress: create(SessionProgressSchema, {
        currentTool: "Old focus phrase",
        quietSince: timestampFromDate(new Date("2026-11-27T09:20:38Z")),
      }),
    }),
    runs: [create(RunSchema, { runId: "r1", status: RunStatus.RUNNING })],
    items: [
      create(TurnItemSchema, {
        itemId: "todo",
        runId: "r1",
        kind: TurnItemKind.TODO_LIST,
        status: "completed",
        text: "Old focus phrase",
      }),
    ],
  });
  expect(sessionWork(quietNoHint)).toBe("waiting");
  expect(sessionFocusText(quietNoHint)).toBeUndefined();

  const quietWithRetry = create(SessionProjectionSchema, {
    session: create(SessionSchema, {
      sessionId: "s_retry",
      status: SessionStatus.RUNNING,
      activeRunId: "r1",
      progress: create(SessionProgressSchema, {
        currentTool: "HTTP 503 Unavailable, retrying in 4s",
        quietSince: timestampFromDate(new Date("2026-11-27T09:20:38Z")),
      }),
    }),
    runs: [create(RunSchema, { runId: "r1", status: RunStatus.RUNNING })],
    items: [],
  });
  expect(sessionWork(quietWithRetry)).toBe("waiting");
  expect(sessionFocusText(quietWithRetry)).toBe("HTTP 503 Unavailable, retrying in 4s");

  const childCmd = create(SessionProjectionSchema, {
    session: create(SessionSchema, {
      sessionId: "s_child",
      status: SessionStatus.RUNNING,
      activeRunId: "r1",
      progress: create(SessionProgressSchema, {
        currentTool: "cargo build --workspace",
      }),
    }),
    runs: [create(RunSchema, { runId: "r1", status: RunStatus.RUNNING })],
    items: [],
  });
  expect(sessionWork(childCmd)).toBe("working");
  expect(sessionFocusText(childCmd)).toBe("cargo build --workspace");
});

test("parseTransientRetry classifies network, rate_limit, server, and generic retry hints", () => {
  expect(parseTransientRetry(undefined)).toBeNull();
  expect(parseTransientRetry("cargo build --workspace")).toBeNull();
  expect(parseTransientRetry("Analyzing network connection pool")).toBeNull();

  expect(
    parseTransientRetry(
      'attempt 2 failed (Post "https://daily-cloudcode-pa.googleapis.com/v1internal:streamGenerateContent?alt=sse": EOF), retrying in 6.8s',
    ),
  ).toEqual({ kind: "network", attempt: 2 });

  expect(parseTransientRetry("Reconnecting... 3/5")).toEqual({ kind: "network", attempt: 3 });
  expect(parseTransientRetry("attempt 1 failed (HTTP 429 Too Many Requests), retrying in 5.0s")).toEqual({
    kind: "rate_limit",
    attempt: 1,
  });
  expect(parseTransientRetry("HTTP 503 Service Unavailable, retrying in 4s")).toEqual({
    kind: "server",
  });
  expect(
    parseTransientRetry(
      "attempt 3 failed (transport error (Unavailable, HTTP 503): No capacity available for model gemini-4-neon-high on the server: UNAVAILABLE (code 503): No capacity…",
    ),
  ).toEqual({ kind: "server", attempt: 3 });
  expect(parseTransientRetry("attempt 2 failed (HTTP 529 overloaded_error), retrying in 4.0s")).toEqual({
    kind: "server",
    attempt: 2,
  });
  expect(parseTransientRetry("Selected model is at capacity. Please try a different model.")).toEqual({
    kind: "server",
  });
  expect(parseTransientRetry("service busy, retrying in 15s (2 of 3)")).toEqual({
    kind: "server",
    attempt: 2,
  });
  expect(parseTransientRetry("rate limited, retrying in 15s (1 of 3)")).toEqual({
    kind: "rate_limit",
    attempt: 1,
  });
  expect(parseTransientRetry("connection interrupted, retrying in 5s (1 of 3)")).toEqual({
    kind: "network",
    attempt: 1,
  });
  expect(parseTransientRetry("API error, retrying in 2s")).toEqual({
    kind: "generic",
  });
});

test("shouldShowStepWait only activates on multi-step turns after >=15s prior work and >=30s quiet wait", () => {
  const t0 = new Date("2026-11-29T08:00:00Z");
  // Single-step turn right at start (quietSince - turnSince < 15s): no duplicate timer.
  expect(
    shouldShowStepWait(t0, new Date("2026-11-29T08:00:10Z"), new Date("2026-11-29T08:01:00Z")),
  ).toBeUndefined();

  // Multi-step turn (prior work 120s), but current quiet wait is only 20s (< 30s): undefined.
  const quiet = new Date("2026-11-29T08:02:00Z");
  expect(shouldShowStepWait(t0, quiet, new Date("2026-11-29T08:02:20Z"))).toBeUndefined();

  // Multi-step turn (prior work 120s) and current quiet wait is 45s (>= 30s): returns 45s.
  expect(shouldShowStepWait(t0, quiet, new Date("2026-11-29T08:02:45Z"))).toBe(45);
});

test("sessionWaitKind distinguishes first response, post-tool analysis, and post-reasoning content generation", () => {
  const mkProj = (items: ReturnType<typeof create<typeof TurnItemSchema>>[], systemWake = false) =>
    create(SessionProjectionSchema, {
      session: create(SessionSchema, {
        sessionId: "s_wait",
        status: SessionStatus.RUNNING,
        activeRunId: "r1",
        progress: create(SessionProgressSchema, {
          quietSince: timestampFromDate(new Date("2026-11-30T04:00:20Z")),
        }),
      }),
      runs: [
        create(RunSchema, {
          runId: "r1",
          status: RunStatus.RUNNING,
          ...(systemWake ? { author: { kind: ActorKind.SYSTEM, id: "system" } } : {}),
        }),
      ],
      items,
    });

  // Fresh turn (even with setup/user/retry items) is waiting on the first model response:
  expect(
    sessionWaitKind(
      mkProj([
        create(TurnItemSchema, { itemId: "u1", runId: "r1", kind: TurnItemKind.USER_MESSAGE, status: "completed" }),
        create(TurnItemSchema, { itemId: "ws", runId: "r1", kind: TurnItemKind.WORKSPACE, status: "completed" }),
        create(TurnItemSchema, { itemId: "err", runId: "r1", kind: TurnItemKind.ERROR, status: "retrying" }),
      ]),
    ),
  ).toBe("first_response");

  // System continuation turn woken by a background task analyzes that result:
  expect(sessionWaitKind(mkProj([], true))).toBe("analyzing_results");

  // After reasoning finishes and before any tool call arrives, model is generating content/tool arguments:
  const rsnDone = create(TurnItemSchema, {
    itemId: "rsn1",
    runId: "r1",
    kind: TurnItemKind.REASONING,
    status: "completed",
    streaming: false,
  });
  expect(sessionWaitKind(mkProj([rsnDone]))).toBe("generating_content");

  // After a tool completes, model is analyzing the execution results:
  const toolDone = create(TurnItemSchema, {
    itemId: "call1",
    runId: "r1",
    kind: TurnItemKind.TOOL_CALL,
    status: "completed",
    toolName: "Read",
  });
  expect(sessionWaitKind(mkProj([rsnDone, toolDone]))).toBe("analyzing_results");

  // Next step's reasoning finishes -> back to generating content (e.g. assembling large Write payload):
  const rsn2Done = create(TurnItemSchema, {
    itemId: "rsn2",
    runId: "r1",
    kind: TurnItemKind.REASONING,
    status: "completed",
    streaming: false,
  });
  expect(sessionWaitKind(mkProj([rsnDone, toolDone, rsn2Done]))).toBe("generating_content");
});

test("compacted FILE_CHANGE items preserve output virtual blob keys on ToolResult", () => {
  const rows = sessionTranscript(
    create(SessionProjectionSchema, {
      session: create(SessionSchema, { sessionId: "s_compact", status: SessionStatus.IDLE }),
      runs: [create(RunSchema, { runId: "r1", ordinal: 1, status: RunStatus.COMPLETED })],
      items: [
        item(1, "r1", TurnItemKind.FILE_CHANGE, {
          filePath: "internal/owner/sessions.go",
          diff: "",
          outputTruncated: true,
          outputBlobSha256: "turnitem:s_compact:i1:diff",
          outputSize: 4096n,
        }),
      ],
    }),
  );
  const editRow = rows.find((r) => r.kind === "tool");
  expect(editRow?.kind === "tool" && editRow.result?.truncated).toBe(true);
  expect(editRow?.kind === "tool" && editRow.result?.blobSha256).toBe("turnitem:s_compact:i1:diff");
  expect(editRow?.kind === "tool" && editRow.result?.size).toBe(4096n);
});

test("queued inbound mail stays out of mid-turn transcript while queued and renders once without stale queued badge once started", () => {
  const herActor = create(ActorSchema, { kind: ActorKind.HER, id: "c_her", label: "Her on yee-homebook" });
  const ownerActor = create(ActorSchema, { kind: ActorKind.OWNER, id: "owner", label: "Owner" });

  // While Turn 2 (r2) is running and Her's mail (r3) is still QUEUED at seq=2 between Turn 2's items:
  const whileQueued = create(SessionProjectionSchema, {
    session: create(SessionSchema, { sessionId: "s_qmail", status: SessionStatus.RUNNING, activeRunId: "r2" }),
    runs: [
      create(RunSchema, { runId: "r2", ordinal: 2, status: RunStatus.RUNNING, author: ownerActor, prompt: "clean disk" }),
      create(RunSchema, {
        runId: "r3",
        ordinal: 0,
        status: RunStatus.QUEUED,
        queueOrder: 1000,
        author: herActor,
        prompt: "[Hermesh] wrapper\n\nplease commit and push",
      }),
    ],
    items: [
      item(1, "r2", TurnItemKind.USER_MESSAGE, { text: "clean disk" }),
      item(2, "r3", TurnItemKind.MESSAGE_RECEIVED, {
        mailName: "Her on yee-homebook",
        mailAddress: "c_her",
        text: "please commit and push",
        mailDelivered: "queued",
      }),
      item(3, "r2", TurnItemKind.ASSISTANT_MESSAGE, { text: "PR #63 created" }),
    ],
  });

  const midRows = sessionTranscript(whileQueued);
  expect(midRows.filter((r) => r.kind === "message")).toEqual([]);
  expect(midRows.filter((r) => r.kind === "turn").map((r) => r.turn)).toEqual([2]);

  // Once r3 starts its own Turn 3 at seq=4 (re-sequenced, no duplicate USER_MESSAGE):
  const onceStarted = create(SessionProjectionSchema, {
    session: create(SessionSchema, { sessionId: "s_qmail", status: SessionStatus.IDLE, activeRunId: "" }),
    runs: [
      create(RunSchema, { runId: "r2", ordinal: 2, status: RunStatus.COMPLETED, author: ownerActor, prompt: "clean disk" }),
      create(RunSchema, { runId: "r3", ordinal: 3, status: RunStatus.COMPLETED, author: herActor, prompt: "please commit and push" }),
    ],
    items: [
      item(1, "r2", TurnItemKind.USER_MESSAGE, { text: "clean disk" }),
      item(3, "r2", TurnItemKind.ASSISTANT_MESSAGE, { text: "PR #63 created" }),
      item(4, "r3", TurnItemKind.MESSAGE_RECEIVED, {
        mailName: "Her on yee-homebook",
        mailAddress: "c_her",
        text: "please commit and push",
        mailDelivered: "queued",
      }),
      item(5, "r3", TurnItemKind.ASSISTANT_MESSAGE, { text: "already clean" }),
    ],
  });

  const doneRows = sessionTranscript(onceStarted);
  expect(doneRows.filter((r) => r.kind === "turn").map((r) => r.turn)).toEqual([2, 3]);
  const msgRows = doneRows.filter((r) => r.kind === "message");
  expect(msgRows).toHaveLength(1);
  expect(msgRows[0]).toMatchObject({
    kind: "message",
    direction: "in",
    name: "Her on yee-homebook",
    text: "please commit and push",
    delivered: "turn",
  });
});

test("modelSwitch rows appear between records for model/provider changes and skip same-model handoffs or effort-only switches", () => {
  const proj = create(SessionProjectionSchema, {
    session: create(SessionSchema, { sessionId: "s_msw", status: SessionStatus.IDLE }),
    runs: [
      create(RunSchema, { runId: "r1", ordinal: 1, status: RunStatus.COMPLETED }),
      create(RunSchema, { runId: "r2", ordinal: 2, status: RunStatus.COMPLETED }),
      create(RunSchema, { runId: "r3", ordinal: 3, status: RunStatus.COMPLETED }),
      create(RunSchema, { runId: "r4", ordinal: 4, status: RunStatus.COMPLETED }),
    ],
    items: [
      item(1, "r1", TurnItemKind.USER_MESSAGE, { text: "turn 1" }),
      item(2, "r1", TurnItemKind.ASSISTANT_MESSAGE, { text: "reply 1" }),
      // Same provider model switch before Turn 2 user message:
      item(3, "r2", TurnItemKind.MODEL_SWITCH, {
        fromSelection: { instanceId: "claude", model: "claude-sonnet-4-6" },
        toSelection: { instanceId: "claude", model: "claude-opus-4-6" },
      }),
      item(4, "r2", TurnItemKind.USER_MESSAGE, { text: "turn 2" }),
      item(5, "r2", TurnItemKind.ASSISTANT_MESSAGE, { text: "reply 2" }),
      // Same-model handoff (e.g. unresumable restart) must NOT draw a false switch divider:
      item(6, "r3", TurnItemKind.HANDOFF, {
        fromSelection: { instanceId: "claude", model: "claude-opus-4-6" },
        toSelection: { instanceId: "claude", model: "claude-opus-4-6" },
        handoffStrategy: "transcript_pack",
      }),
      item(7, "r3", TurnItemKind.USER_MESSAGE, { text: "turn 3" }),
      // Cross-provider handoff before Turn 4 user message:
      item(8, "r4", TurnItemKind.HANDOFF, {
        fromSelection: { instanceId: "claude", model: "claude-opus-4-6" },
        toSelection: { instanceId: "codex", model: "gpt-5.4" },
        handoffStrategy: "cross_provider_summary",
      }),
      item(9, "r4", TurnItemKind.USER_MESSAGE, { text: "turn 4" }),
    ],
  });

  const rows = sessionTranscript(proj);
  expect(rows.map((r) => r.kind)).toEqual([
    "turn", "user", "agent",
    "turn", "modelSwitch", "user", "agent",
    "turn", "user",
    "turn", "modelSwitch", "user",
  ]);
  const switches = rows.filter((r) => r.kind === "modelSwitch");
  expect(switches).toHaveLength(2);
  expect(switchEndpointLabel(switches[0].from, false)).toBe("Sonnet 4.6");
  expect(switchEndpointLabel(switches[0].to, false)).toBe("Opus 4.6");
  expect(switchEndpointLabel(switches[1].from, true)).toBe("Claude Code · Opus 4.6");
  expect(switchEndpointLabel(switches[1].to, true)).toBe("Codex · gpt-5.4");
});

test("sessionTranscript emits quiet migration divider row for ENVIRONMENT_MIGRATION", () => {
  const proj = create(SessionProjectionSchema, {
    session: create(SessionSchema, { sessionId: "s_dst_1", status: SessionStatus.IDLE }),
    items: [
      item(1, "r1", TurnItemKind.USER_MESSAGE, { text: "start" }),
      item(2, "", TurnItemKind.ENVIRONMENT_MIGRATION, {
        migration: {
          fromMachineId: "m_a",
          fromMachineName: "MacBook",
          toMachineId: "m_b",
          toMachineName: "Cloud VPS",
          fromAgent: "claude",
          toAgent: "codex",
          skippedIgnoredFiles: [".env"],
        },
      }),
    ],
  });
  const rows = sessionTranscript(proj);
  const migRows = rows.filter((r) => r.kind === "migration");
  expect(migRows).toHaveLength(1);
  expect(migRows[0]).toMatchObject({
    kind: "migration",
    info: {
      fromMachineName: "MacBook",
      toMachineName: "Cloud VPS",
      fromAgent: "claude",
      toAgent: "codex",
      skippedIgnoredFiles: [".env"],
    },
  });
});

test("sessionTranscript preserves Run.interruptedBy Actor metadata and interruptAttribution disambiguates owner, self, and departed collaborators", () => {
  const bob = create(ActorSchema, { kind: ActorKind.PERSON, id: "o_bob1234567890123456789012", label: "Bob" });
  const proj = create(SessionProjectionSchema, {
    session: create(SessionSchema, { sessionId: "s_1", status: SessionStatus.IDLE }),
    runs: [
      create(RunSchema, {
        runId: "r_1",
        ordinal: 1,
        status: RunStatus.INTERRUPTED,
        interruptedBy: bob,
        errorMessage: `interrupted by ${bob.id}`,
      }),
    ],
    items: [create(TurnItemSchema, { itemId: "it_1", runId: "r_1", seq: 1n, kind: TurnItemKind.USER_MESSAGE, text: "hi" })],
  });

  const rows = sessionTranscript(proj);
  const endRow = rows.at(-1);
  expect(endRow?.kind).toBe("turnEnd");
  if (endRow?.kind !== "turnEnd") return;
  expect(endRow.actorKind).toBe("person");
  expect(endRow.actorId).toBe(bob.id);
  expect(endRow.actorLabel).toBe("Bob");

  // Departed collaborator (empty sharing lookup falls back to recorded actorLabel):
  expect(
    interruptAttribution({
      failure: endRow.end.failure,
      actorKind: endRow.actorKind,
      actorId: endRow.actorId,
      actorLabel: endRow.actorLabel,
      myOwnerId: "o_alice",
      personName: (_id, label) => label || undefined,
    }),
  ).toEqual({ kind: "named", name: "Bob" });

  // Collaborator interrupting themselves:
  expect(
    interruptAttribution({
      failure: endRow.end.failure,
      actorKind: endRow.actorKind,
      actorId: endRow.actorId,
      actorLabel: endRow.actorLabel,
      myOwnerId: bob.id,
      sharedOwnerName: "Alice",
    }),
  ).toEqual({ kind: "you" });

  // Owner interrupt viewed by owner vs viewed by guest on a shared session:
  const ownerFailure = { kind: FailureKind.INTERRUPTED, message: "interrupted by owner" } as never;
  expect(interruptAttribution({ failure: ownerFailure, actorKind: "owner", myOwnerId: "o_alice" })).toEqual({ kind: "you" });
  expect(
    interruptAttribution({
      failure: ownerFailure,
      actorKind: "owner",
      myOwnerId: bob.id,
      sharedOwnerName: "Alice",
    }),
  ).toEqual({ kind: "named", name: "Alice" });
});
