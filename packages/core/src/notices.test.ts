import { clone, create } from "@bufbuild/protobuf";
import { PairingKind } from "@hermesh/proto/identity";
import { MachineSchema, PairingDetailsSchema } from "@hermesh/proto/local";
import { HerLatestKind, HerLatestSchema, HerStatusSchema } from "@hermesh/proto/machine";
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
  noticeExcerpt,
  noticeSnapshot,
  noticeSnapshots,
  pairingNotice,
  requestNotice,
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

describe("session notices", () => {
  test("a new question is noticed once and names the asking agent, never 'you waiting for you'", () => {
    const s = session("s", SessionStatus.WAITING_INPUT, { by: "owner", title: "修复登录" });
    ask(s);
    s.progress!.pendingQuestion!.items.push(create(QuestionItemSchema, { id: "note", text: "Anything else", optional: true }));
    const items = noticeDiff(new Map(), [s], () => "你");
    expect(items).toEqual([
      {
        kind: "question",
        sessionId: "s",
        agent: "claude",
        title: "Claude Code 等你拿主意",
        subtitle: "修复登录",
        body: "跳到哪里？",
      },
    ]);
    expect(noticeDiff(new Map([["s", noticeSnapshot(s)]]), [s], () => "你")).toEqual([]);
  });

  test("a pending approval formats specific command, plan, and secret details", () => {
    const s = session("s", SessionStatus.WAITING_INPUT, { title: "修复登录" });
    s.pendingRequestId = "req-1";
    expect(noticeDiff(new Map(), [s], grant)[0]).toMatchObject({
      kind: "question",
      pendingRequestId: "req-1",
      title: "Claude Code 等你处理请求",
      subtitle: "修复登录 · app",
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
    expect(requestNotice("codex", "修复登录", "hermesh", cmdReq)).toEqual({
      title: "Codex 申请运行命令",
      subtitle: "修复登录 · hermesh",
      body: "pnpm --filter desktop test",
    });

    const planReq = create(RuntimeRequestSchema, {
      kind: RuntimeRequestKind.PLAN_REVIEW,
      planReview: create(PlanReviewPayloadSchema, { title: "分两步重构登录鉴权" }),
    });
    expect(requestNotice("claude", "修复登录", "hermesh", planReq)).toEqual({
      title: "Claude Code 请求确认计划",
      subtitle: "修复登录 · hermesh",
      body: "分两步重构登录鉴权",
    });

    const secretReq = create(RuntimeRequestSchema, {
      kind: RuntimeRequestKind.SECRET_INPUT,
      secretInput: create(SecretInputPayloadSchema, { label: "OPENAI_API_KEY" }),
    });
    expect(requestNotice("codex", "修复登录", "hermesh", secretReq)).toEqual({
      title: "Codex 需要填写密钥",
      subtitle: "修复登录 · hermesh",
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
        title: "Grok Bot 给 Claude 派了个新活",
        subtitle: "修复登录",
        body: "Claude Code · app",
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
    expect(f[0].title).toBe("Claude Code 的上下文已满");
    expect(f[0].subtitle).toBe("s · app");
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
        title: "Claude Code · 第 1 轮完成",
        subtitle: "s · +5 −0",
        body: "2 个文件 +5 −0",
      },
    ]);
  });

  test("a crash without a failure has a clean fallback body, and a turn without changes omits diff in subtitle", () => {
    const running = session("s", SessionStatus.RUNNING);
    const crashed = clone(SessionSchema, running);
    crashed.status = SessionStatus.CRASHED;
    const f = noticeDiff(noticeSnapshots([running]), [crashed], grant);
    expect(f).toEqual([
      {
        kind: "failed",
        sessionId: "s",
        agent: "claude",
        title: "Claude Code 出错了",
        subtitle: "s · app",
        body: "打开会话查看错误详情。",
      },
    ]);

    const done = clone(SessionSchema, running);
    done.status = SessionStatus.IDLE;
    progressOf(done).turnCount = 1;
    const d = noticeDiff(noticeSnapshots([running]), [done], grant);
    expect(d[0]).toMatchObject({
      title: "Claude Code · 第 1 轮完成",
      subtitle: "s",
      body: "没有改动文件",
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
  test("each kind of request, with the code in subtitle", () => {
    const p = (kind: PairingKind, verificationCode = "4F7-2K9") =>
      create(PairingDetailsSchema, { kind, label: "gpu-box", code: "ABCD-EFGH", verificationCode });
    expect(pairingNotice(p(PairingKind.MACHINE))).toEqual({
      title: "「gpu-box」想作为环境加入",
      subtitle: "核对码 4F7-2K9",
      body: "与对方屏幕上的核对码一致再批准；如不认识请直接拒绝。",
    });
    expect(pairingNotice(p(PairingKind.CLIENT)).title).toBe("「gpu-box」想连接");
    expect(pairingNotice(p(PairingKind.DEVICE)).title).toBe("「gpu-box」想成为你的可信设备");
    expect(pairingNotice(p(PairingKind.CLIENT, "")).subtitle).toBe("核对码 ABCD-EFGH");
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

  test("a new message that grows the unread count is noticed once, named by its assistant", () => {
    const before = [env("m1", "Mac mini", 0, { text: "早", seconds: -600 })];
    const after = [env("m1", "Mac mini", 1, { name: "研究员", bot: "b2", text: "\n\n查好了，**见附件**", seconds: 0 })];
    expect(herNotices(herSnapshots(before), after)).toEqual([
      { machineId: "m1", botId: "b2", botName: "研究员", kind: HerLatestKind.MESSAGE, title: "研究员", subtitle: "", body: "查好了，见附件" },
    ]);
    expect(herNotices(herSnapshots(after), after)).toEqual([]);
  });

  test("with two environments, an approval puts the environment in subtitle and uses expressive title", () => {
    const before = [env("m1", "Mac mini", 0, null), env("m2", "cloud", 2, { text: "旧的", seconds: -60 })];
    const after = [env("m1", "Mac mini", 0, null), env("m2", "cloud", 3, { text: "重启 nginx", seconds: 0, kind: HerLatestKind.APPROVAL })];
    expect(herNotices(herSnapshots(before), after)).toEqual([
      { machineId: "m2", botId: "her", botName: "Her", kind: HerLatestKind.APPROVAL, title: "Her 等你点头", subtitle: "cloud", body: "重启 nginx" },
    ]);
  });

  test("a question says Her waits for an answer", () => {
    const before = [env("m1", "Mac mini", 0, { text: "早", seconds: -600 })];
    const after = [env("m1", "Mac mini", 1, { text: "现在就发吗？", seconds: 0, kind: HerLatestKind.QUESTION })];
    expect(herNotices(herSnapshots(before), after)).toEqual([
      { machineId: "m1", botId: "her", botName: "Her", kind: HerLatestKind.QUESTION, title: "Her 等你回答", subtitle: "", body: "现在就发吗？" },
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
