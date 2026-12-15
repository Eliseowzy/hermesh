import { clone, create } from "@bufbuild/protobuf";
import { PairingKind } from "@hermesh/proto/identity";
import { MachineSchema, PairingDetailsSchema } from "@hermesh/proto/local";
import { HerLatestKind, HerLatestSchema, HerStatusSchema, MachineStatusSchema, MachineUpdateStatusSchema } from "@hermesh/proto/machine";
import { timestampFromDate } from "@bufbuild/protobuf/wkt";
import {
  DiffStatSchema,
  FailureKind,
  FailureSchema,
  PlanReviewPayloadSchema,
  QuestionItemSchema,
  RuntimeRequestKind,
  RuntimeRequestSchema,
  SecretInputPayloadSchema,
  SessionSchema,
  SessionStatus,
  ToolApprovalPayloadSchema,
} from "@hermesh/proto/session";
import { describe, expect, test } from "vitest";
import {
  filterNotices,
  herNotices,
  herSnapshots,
  noticeDiff,
  noticeBrief,
  noticeExcerpt,
  noticeSnapshot,
  noticeSnapshots,
  newerVersion,
  pairingNotice,
  requestNotice,
  stepMachineUpdates,
  turnDoneBody,
  type NoticeItem,
} from "./notices";
import { ask, at, progressOf, session } from "./testing";

const grant = () => "Grok Bot";

describe("noticeExcerpt", () => {
  test("strips leading blank lines and Markdown chrome so banners never render blank", () => {
    expect(noticeExcerpt("\n\n   \t\n")).toBe("");
    expect(noticeExcerpt("\n\n## 改动说明\n\n**已完成** [Canvas.tsx](file:///tmp/Canvas.tsx) 与 `gesture` 重构。\n\n```ts\nconst ok = true;\n```\n"))
      .toBe("改动说明\n已完成 Canvas.tsx 与 gesture 重构。\nconst ok = true;");
  });
});

describe("noticeBrief", () => {
  test("puts the excerpt on one line and cuts it at about two banner lines, a CJK character counting two", () => {
    expect(noticeBrief("\n\n## Done\n\n**Finished** the draft.")).toBe("Done Finished the draft.");
    expect(noticeBrief("好".repeat(40))).toBe("好".repeat(40));
    expect(noticeBrief("好".repeat(41))).toBe("好".repeat(40) + "…");
    expect(noticeBrief("a".repeat(81))).toBe("a".repeat(80) + "…");
  });

  test("a finished turn's body: the reply in brief, then what the owner sent, on one line", () => {
    expect(turnDoneBody("卡死的原因找到了。\n我改了两处。", "")).toBe("卡死的原因找到了。 我改了两处。");
    expect(turnDoneBody("好了", "iPad 横屏点开会话详情就卡死，帮我查一下原因并修掉")).toBe("好了\n你：iPad 横屏点开会话详情就卡死，帮我…");
    expect(turnDoneBody("", "")).toBe("");
  });
});

describe("session notices", () => {
  test("a new question is noticed once: the state, then the session's title (the avatar names the agent)", () => {
    const s = session("s", SessionStatus.WAITING_INPUT, { by: "owner", title: "修复登录" });
    ask(s);
    s.progress!.pendingQuestion!.items.push(create(QuestionItemSchema, { id: "note", text: "Anything else", optional: true }));
    const items = noticeDiff(new Map(), [s], () => "你");
    expect(items).toEqual([
      {
        kind: "question",
        sessionId: "s",
        agent: "claude",
        title: "等你回答",
        subtitle: "修复登录",
        body: "跳到哪里？",
      },
    ]);
    expect(noticeDiff(new Map([["s", noticeSnapshot(s)]]), [s], () => "你")).toEqual([]);
  });

  test("a person's first waiting message is noticed; more from them only change the count", () => {
    const s = session("s", SessionStatus.IDLE, { by: "owner", title: "修复登录" });
    const before = new Map([["s", noticeSnapshot(s)]]);
    s.pendingProposals = 1;
    s.pendingProposalAuthors = ["周屿"];
    expect(noticeDiff(before, [s], () => "你")).toMatchObject([{ kind: "question", title: "周屿 的消息等你确认", subtitle: "修复登录", body: "" }]);
    const one = new Map([["s", noticeSnapshot(s)]]);
    s.pendingProposals = 2;
    expect(noticeDiff(one, [s], () => "你")).toEqual([]);
  });

  test("a pending approval formats specific command, plan, and secret details", () => {
    const s = session("s", SessionStatus.WAITING_INPUT, { title: "修复登录" });
    s.pendingRequestId = "req-1";
    expect(noticeDiff(new Map(), [s], grant)[0]).toMatchObject({
      kind: "question",
      pendingRequestId: "req-1",
      title: "等你处理请求",
      subtitle: "修复登录",
      body: expect.stringContaining("查看并处理请求"),
    });
    const before = noticeSnapshots([s]);
    expect(noticeDiff(before, [s], grant)).toEqual([]);
    s.pendingRequestId = "req-2";
    expect(noticeDiff(before, [s], grant)).toHaveLength(1);

    const cmdReq = create(RuntimeRequestSchema, {
      kind: RuntimeRequestKind.TOOL_APPROVAL,
      approval: create(ToolApprovalPayloadSchema, { command: "pnpm --filter desktop test" }),
    });
    expect(requestNotice("修复登录", cmdReq)).toEqual({
      title: "申请运行命令",
      subtitle: "修复登录",
      body: "pnpm --filter desktop test",
    });

    const planReq = create(RuntimeRequestSchema, {
      kind: RuntimeRequestKind.PLAN_REVIEW,
      planReview: create(PlanReviewPayloadSchema, { title: "分两步重构登录鉴权" }),
    });
    expect(requestNotice("修复登录", planReq)).toEqual({
      title: "请求确认计划",
      subtitle: "修复登录",
      body: "分两步重构登录鉴权",
    });

    const secretReq = create(RuntimeRequestSchema, {
      kind: RuntimeRequestKind.SECRET_INPUT,
      secretInput: create(SecretInputPayloadSchema, { label: "OPENAI_API_KEY" }),
    });
    expect(requestNotice("修复登录", secretReq)).toEqual({
      title: "需要填写密钥",
      subtitle: "修复登录",
      body: "OPENAI_API_KEY",
    });
  });

  test("a session created since the first look is new", () => {
    const s = session("s", SessionStatus.RUNNING, { title: "修复登录", updated: 0 });
    expect(noticeDiff(new Map(), [s], grant, at(-61))).toEqual([
      {
        kind: "started",
        sessionId: "s",
        agent: "claude",
        fromHer: false,
        title: "新任务 · Grok Bot 发起",
        subtitle: "修复登录",
        body: "",
      },
    ]);
    expect(noticeDiff(noticeSnapshots([s]), [s], grant, at(-61))).toEqual([]);
    expect(noticeDiff(new Map(), [s], grant)).toEqual([]);
    expect(noticeDiff(new Map(), [s], grant, at(-59))).toEqual([]);
    s.status = SessionStatus.WAITING_INPUT;
    ask(s);
    expect(noticeDiff(new Map(), [s], grant, at(-61)).map((i) => i.kind)).toEqual(["started", "question"]);
  });

  test("a quick first turn can already be complete in its first snapshot", () => {
    const done = session("s", SessionStatus.IDLE, { by: "owner", created: 0, turns: 1 });
    expect(noticeDiff(new Map(), [done], grant, at(-1)).map((n) => n.kind)).toEqual(["turnDone"]);
    expect(noticeDiff(new Map(), [done], grant)).toEqual([]);
  });

  test("a failure and a finished turn", () => {
    const running = session("s", SessionStatus.RUNNING);
    const crashed = clone(SessionSchema, running);
    crashed.status = SessionStatus.CRASHED;
    progressOf(crashed).lastFailure = create(FailureSchema, { kind: FailureKind.CONTEXT_OVERFLOW });
    const f = noticeDiff(new Map([["s", noticeSnapshot(running)]]), [crashed], grant);
    expect(f.map((i) => i.kind)).toEqual(["failed"]);
    expect(f[0].title).toBe("失败 · 上下文已满");
    expect(f[0].subtitle).toBe("s");
    expect(f[0].body).toContain("新上下文中继续");
    expect(noticeDiff(new Map([["s", noticeSnapshot(crashed)]]), [crashed], grant)).toEqual([]);
    const resumed = clone(SessionSchema, crashed);
    resumed.status = SessionStatus.RUNNING;
    expect(noticeDiff(noticeSnapshots([crashed]), [resumed], grant)).toEqual([]);
    const crashedAgain = clone(SessionSchema, resumed);
    crashedAgain.status = SessionStatus.CRASHED;
    expect(noticeDiff(noticeSnapshots([resumed]), [crashedAgain], grant).map((i) => i.kind)).toEqual(["failed"]);
    expect(noticeDiff(new Map(), [crashed], grant)).toEqual([]);

    const done = clone(SessionSchema, running);
    done.status = SessionStatus.IDLE;
    progressOf(done).turnCount = 1;
    progressOf(done).diffStat = create(DiffStatSchema, { filesChanged: 2, insertions: 5 });
    const d = noticeDiff(new Map([["s", noticeSnapshot(running)]]), [done], grant);
    expect(d).toEqual([
      {
        kind: "turnDone",
        sessionId: "s",
        agent: "claude",
        title: "已完成 · +5 −0",
        subtitle: "s",
        body: "",
      },
    ]);
  });

  test("a crash without a failure has a clean fallback body, and a turn without changes omits the diff", () => {
    const running = session("s", SessionStatus.RUNNING);
    const crashed = clone(SessionSchema, running);
    crashed.status = SessionStatus.CRASHED;
    const f = noticeDiff(noticeSnapshots([running]), [crashed], grant);
    expect(f).toEqual([
      {
        kind: "failed",
        sessionId: "s",
        agent: "claude",
        title: "失败",
        subtitle: "s",
        body: "打开会话查看错误详情。",
      },
    ]);

    const done = clone(SessionSchema, running);
    done.status = SessionStatus.IDLE;
    progressOf(done).turnCount = 1;
    const d = noticeDiff(noticeSnapshots([running]), [done], grant);
    expect(d[0]).toMatchObject({
      title: "已完成",
      subtitle: "s",
      body: "",
    });
  });

  test("a turn the owner interrupted is no news", () => {
    const running = session("s", SessionStatus.RUNNING);
    const stopped = clone(SessionSchema, running);
    stopped.status = SessionStatus.IDLE;
    progressOf(stopped).turnCount = 1;
    progressOf(stopped).lastFailure = create(FailureSchema, { kind: FailureKind.INTERRUPTED, message: "interrupted by owner" });
    expect(noticeDiff(noticeSnapshots([running]), [stopped], grant)).toEqual([]);
  });

  test("the owner's preferences", () => {
    const items: NoticeItem[] = (["started", "question", "failed", "turnDone"] as const).map((kind) => ({
      kind,
      sessionId: "s",
      agent: "claude",
      title: "",
      subtitle: "",
      body: "",
    }));
    const kinds = (list: NoticeItem[]) => list.map((i) => i.kind);
    expect(kinds(filterNotices(items, {}))).toEqual(["started", "question", "failed", "turnDone"]);
    expect(kinds(filterNotices(items, { notifyStarted: false, notifyQuestion: false, notifyResult: true }))).toEqual(["failed", "turnDone"]);
    expect(kinds(filterNotices(items, { notifyResult: false }))).toEqual(["started", "question"]);
  });
});

describe("pairing notices", () => {
  test("each kind of request, with who asks and the code in subtitle", () => {
    const p = (kind: PairingKind, verificationCode = "4F7-2K9") =>
      create(PairingDetailsSchema, { kind, label: "gpu-box", code: "ABCD-EFGH", verificationCode });
    expect(pairingNotice(p(PairingKind.MACHINE))).toEqual({
      title: "请求作为环境加入",
      subtitle: "gpu-box · 核对码 4F7-2K9",
      body: "核对码一致再批准，不认识就拒绝。",
    });
    expect(pairingNotice(p(PairingKind.CLIENT)).title).toBe("请求连接");
    expect(pairingNotice(p(PairingKind.DEVICE)).title).toBe("请求成为可信设备");
    expect(pairingNotice(p(PairingKind.CLIENT, "")).subtitle).toBe("gpu-box · 核对码 ABCD-EFGH");
  });
});

describe("Her notices", () => {
  type Latest = { bot?: string; name?: string; text: string; seconds: number; kind?: HerLatestKind; muted?: boolean };
  const env = (id: string, name: string, unread: number, latest: Latest | null, enabled = true) =>
    create(MachineSchema, {
      machineId: id,
      machineName: name,
      online: true,
      her: create(HerStatusSchema, {
        enabled,
        running: true,
        unread,
        latest: latest
          ? create(HerLatestSchema, {
              botId: latest.bot ?? "her",
              botName: latest.name ?? "Her",
              text: latest.text,
              at: timestampFromDate(at(latest.seconds)),
              kind: latest.kind ?? HerLatestKind.MESSAGE,
              muted: latest.muted ?? false,
            })
          : undefined,
      }),
    });

  test("a new message that grows the unread count is noticed once, named by its assistant, in brief", () => {
    const before = [env("m1", "Mac mini", 0, { text: "早", seconds: -600 })];
    const after = [env("m1", "Mac mini", 1, { name: "研究员", bot: "b2", text: "\n\n查好了，**见附件**\n\n" + "长".repeat(60), seconds: 0 })];
    expect(herNotices(herSnapshots(before), after)).toEqual([
      { machineId: "m1", botId: "b2", botName: "研究员", kind: HerLatestKind.MESSAGE, title: "研究员", subtitle: "", body: "查好了，见附件 " + "长".repeat(32) + "…" },
    ]);
    expect(herNotices(herSnapshots(after), after)).toEqual([]);
  });

  test("with two environments, an approval puts the environment in subtitle and says what it waits for", () => {
    const before = [env("m1", "Mac mini", 0, null), env("m2", "cloud", 2, { text: "旧的", seconds: -60 })];
    const after = [env("m1", "Mac mini", 0, null), env("m2", "cloud", 3, { text: "重启 nginx", seconds: 0, kind: HerLatestKind.APPROVAL })];
    expect(herNotices(herSnapshots(before), after)).toEqual([
      { machineId: "m2", botId: "her", botName: "Her", kind: HerLatestKind.APPROVAL, title: "Her · 等你批准", subtitle: "cloud", body: "重启 nginx" },
    ]);
  });

  test("a question says Her waits for an answer", () => {
    const before = [env("m1", "Mac mini", 0, { text: "早", seconds: -600 })];
    const after = [env("m1", "Mac mini", 1, { text: "现在就发吗？", seconds: 0, kind: HerLatestKind.QUESTION })];
    expect(herNotices(herSnapshots(before), after)).toEqual([
      { machineId: "m1", botId: "her", botName: "Her", kind: HerLatestKind.QUESTION, title: "Her · 等你回答", subtitle: "", body: "现在就发吗？" },
    ]);
  });

  test("no news: an environment seen for the first time, a muted assistant, unread that fell or stayed, the same message, Her turned off", () => {
    const first = [env("m1", "Mac mini", 4, { text: "以前的", seconds: -60 })];
    expect(herNotices(new Map(), first)).toEqual([]);
    const before = herSnapshots(first);
    expect(herNotices(before, [env("m1", "Mac mini", 5, { text: "别吵我", seconds: 0, muted: true })])).toEqual([]);
    expect(herNotices(before, [env("m1", "Mac mini", 0, { text: "新的", seconds: 0 })])).toEqual([]);
    expect(herNotices(before, [env("m1", "Mac mini", 4, { text: "新的", seconds: 0 })])).toEqual([]);
    expect(herNotices(before, [env("m1", "Mac mini", 5, { text: "以前的", seconds: -60 })])).toEqual([]);
    expect(herNotices(before, [env("m1", "Mac mini", 5, { text: "新的", seconds: 0 }, false)])).toEqual([]);
    expect(herSnapshots([env("m1", "Mac mini", 5, null, false)]).size).toBe(0);
  });
});

describe("machine update notices", () => {
  const machineAt = (version: string, online: boolean, phase = "", error = "", requestId = "") =>
    create(MachineSchema, {
      machineId: "m1",
      machineName: "Mac mini",
      online,
      version,
      status: online
        ? create(MachineStatusSchema, {
            version,
            update: create(MachineUpdateStatusSchema, { supported: true, phase, error, requestId }),
          })
        : undefined,
    });

  test("newerVersion compares semver numerically and skips dev builds when onlyReleased is set", () => {
    expect(newerVersion("0.10.0", "0.9.1")).toBe(true);
    expect(newerVersion("0.9.1", "0.10.0")).toBe(false);
    expect(newerVersion("1.0.0", "1.0.0-beta.1")).toBe(true);
    expect(newerVersion("0.2.0", "0.1.0-dev", true)).toBe(false);
    expect(newerVersion("0.2.0", "0.0.0", true)).toBe(false);
    expect(newerVersion("0.2.0", "0.1.0", true)).toBe(true);
  });

  test("stepMachineUpdates bridges the restart offline gap and notifies once on upgrade or failure", () => {
    const t0 = 1_000_000;
    const s1 = stepMachineUpdates(new Map(), new Set(), [machineAt("0.1.0", true, "waiting", "", "r1")], t0);
    expect(s1.notices).toEqual([]);
    expect(s1.next.get("m1")?.phase).toBe("waiting");

    // Machine disconnects while restarting into 0.2.0.
    const s2 = stepMachineUpdates(s1.next, s1.failures, [machineAt("0.1.0", false)], t0 + 5_000);
    expect(s2.notices).toEqual([]);
    expect(s2.next.has("m1")).toBe(true);

    // Intermediate Relay frame: online=true, but status has not arrived yet (m.version still 0.1.0, status undefined).
    const s2b = stepMachineUpdates(
      s2.next,
      s2.failures,
      [create(MachineSchema, { machineId: "m1", machineName: "Mac mini", online: true, version: "0.1.0" })],
      t0 + 8_000,
    );
    expect(s2b.notices).toEqual([]);
    expect(s2b.next.has("m1")).toBe(true);

    // Machine GetInfo arrives running 0.2.0.
    const s3 = stepMachineUpdates(s2b.next, s2b.failures, [machineAt("0.2.0", true)], t0 + 10_000);
    expect(s3.notices).toEqual([
      {
        kind: "updated",
        machineId: "m1",
        title: "「Mac mini」升级完成",
        body: "已升级至 Hermesh 0.2.0。",
      },
    ]);
    expect(s3.next.size).toBe(0);

    // Subsequent watch frames do not duplicate the completion notice.
    const s4 = stepMachineUpdates(s3.next, s3.failures, [machineAt("0.2.0", true)], t0 + 15_000);
    expect(s4.notices).toEqual([]);

    // Failure after an active update notifies once per requestId/error.
    const f1 = stepMachineUpdates(new Map(), new Set(), [machineAt("0.2.0", true, "updating", "", "r2")], t0 + 20_000);
    const f2 = stepMachineUpdates(f1.next, f1.failures, [machineAt("0.2.0", true, "failed", "checksum mismatch", "r2")], t0 + 22_000);
    expect(f2.notices).toEqual([
      {
        kind: "failed",
        machineId: "m1",
        title: "「Mac mini」升级失败",
        body: "checksum mismatch",
      },
    ]);
    const f3 = stepMachineUpdates(new Map([["m1", f1.next.get("m1")!]]), f2.failures, [machineAt("0.2.0", true, "failed", "checksum mismatch", "r2")], t0 + 25_000, f2.seenStatus);
    expect(f3.notices).toEqual([]);

    // Cold-start snapshot with an already-failed machine is seeded silently (even if Relay frame arrived before status).
    const c1 = stepMachineUpdates(
      new Map(),
      new Set(),
      [create(MachineSchema, { machineId: "m2", machineName: "VPS", online: true, version: "0.2.0" })],
      t0 + 30_000,
    );
    const c2 = stepMachineUpdates(
      c1.next,
      c1.failures,
      [create(MachineSchema, {
        machineId: "m2",
        machineName: "VPS",
        online: true,
        version: "0.2.0",
        status: { version: "0.2.0", update: { supported: true, phase: "failed", error: "old error", requestId: "r_old" } },
      })],
      t0 + 30_100,
      c1.seenStatus,
    );
    expect(c2.notices).toEqual([]);

    // Fast instant failure (<5ms, skipping intermediate "updating" frame) on an already-observed machine still notifies!
    const c3 = stepMachineUpdates(
      c2.next,
      c2.failures,
      [create(MachineSchema, {
        machineId: "m2",
        machineName: "VPS",
        online: true,
        version: "0.2.0",
        status: { version: "0.2.0", update: { supported: true, phase: "failed", error: "HTTP 503", requestId: "r_fast" } },
      })],
      t0 + 35_000,
      c2.seenStatus,
    );
    expect(c3.notices).toEqual([
      {
        kind: "failed",
        machineId: "m2",
        title: "「VPS」升级失败",
        body: "HTTP 503",
      },
    ]);
  });
});
