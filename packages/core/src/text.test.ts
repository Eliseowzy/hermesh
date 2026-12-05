import { create } from "@bufbuild/protobuf";
import { FailureKind, FailureSchema, SessionStatus } from "@hermesh/proto/session";
import { describe, expect, test } from "vitest";
import { agoText, clockText, elapsedSeconds, failureAdvice, failureHeadline, failureTitle, listTime, minutesLeft, phaseText, shortTime, tokensText, toolSummary } from "./text";
import { at, now, progressOf, session } from "./testing";

describe("text", () => {
  test("times", () => {
    expect(shortTime(at(-3600), now)).toBe("14:42");
    expect(shortTime(at(-86400), now)).toBe("昨天");
    expect(shortTime(at(-3 * 86400), now)).toBe("周五");
    expect(shortTime(at(-20 * 86400), now)).toBe("9月29日");
    expect(agoText(at(-30), now)).toBe("刚刚");
    expect(agoText(at(-12 * 60), now)).toBe("12 分钟前");
    expect(agoText(at(-3 * 3600), now)).toBe("3 小时前");
    expect(agoText(at(-86400), now)).toBe("昨天 15:42");
    expect([clockText(252), clockText(3723), clockText(-5)]).toEqual(["4:12", "1:02:03", "0:00"]);
    // Counted in wall-clock seconds: two clocks started at different milliseconds change on the same boundary.
    const t0 = (ms: number) => new Date(Date.UTC(2026, 9, 26, 8, 0, 0) + ms);
    expect([elapsedSeconds(t0(900), t0(1_999)), elapsedSeconds(t0(100), t0(1_999))]).toEqual([1, 1]);
    expect([elapsedSeconds(t0(900), t0(2_000)), elapsedSeconds(t0(100), t0(2_000))]).toEqual([2, 2]);
    expect(minutesLeft(at(21 * 60 + 5), now)).toBe("还剩 22 分钟");
  });

  test("a failure is told of the coding agent, every kind in its own words", () => {
    expect(failureHeadline(FailureKind.START_FAILED, "Codex")).toBe("Codex 未能启动");
    expect(failureHeadline(FailureKind.AUTH, "Claude Code")).toBe("Claude Code 未登录");
    expect(failureHeadline(FailureKind.UNSPECIFIED, "Codex")).toBe("Codex 出错了");
    const kinds = Object.values(FailureKind).filter((k): k is FailureKind => typeof k === "number" && k !== FailureKind.UNSPECIFIED && k !== FailureKind.INTERRUPTED && k !== FailureKind.UNKNOWN);
    expect(kinds.filter((k) => failureHeadline(k, "Codex") === "Codex 出错了")).toEqual([]);
  });

  test("the session list's time is relative today and short after", () => {
    expect(listTime(at(-30), now)).toBe("刚刚");
    expect(listTime(at(-12 * 60), now)).toBe("12 分钟前");
    expect(listTime(at(-3 * 3600), now)).toBe("3 小时前");
    expect(listTime(at(-86400), now)).toBe("昨天");
    expect(listTime(at(-3 * 86400), now)).toBe("周五");
    expect(listTime(at(-20 * 86400), now)).toBe("9月29日");
  });

  test("a missing worktree base explains which ref failed and how to retry", () => {
    const failure = create(FailureSchema, { kind: FailureKind.BASE_REF_UNAVAILABLE, message: 'Project "movieclaw": base ref "ios-v0.12.2" unavailable.' });
    expect(failureHeadline(failure.kind, "Codex")).toBe("无法创建工作目录：找不到基准引用");
    expect(failureAdvice(failure)).toBe(`${failure.message} 请确认基准引用名称，以及项目的远端仓库里有这个分支或 tag（环境会从那里拉取），再在这个任务里发一条消息，重试原来的请求。`);
    const wsFailure = create(FailureSchema, { kind: FailureKind.WORKSPACE, message: "/repo has uncommitted changes" });
    expect(failureTitle(wsFailure.kind)).toBe("工作目录无法就绪");
    expect(failureHeadline(wsFailure.kind, "Antigravity")).toBe("无法准备工作目录");
    expect(failureAdvice(wsFailure)).toContain("Git 分支状态");
  });

  test("a morning hour has two digits", () => {
    expect(shortTime(new Date(2026, 9, 19, 9, 5), now)).toBe("09:05");
  });

  test("Chinese token counts promote at the displayed precision", () => {
    expect([0, 999, 1000, 1500, 9949, 9950, 10_000, 100_000, 412_000, 1_800_000, 10_000_000].map(tokensText)).toEqual([
      "0", "999", "1千", "1.5千", "9.9千", "1万", "1万", "10万", "41.2万", "180万", "1000万",
    ]);
    expect([99_999_499n, 99_999_500n, 1_000_000_000n, 1_000_000_000_000n, 2n ** 64n - 1n].map(tokensText)).toEqual([
      "9999.9万", "1亿", "10亿", "1万亿", "18446744.1万亿",
    ]);
  });

  test("phase", () => {
    const s = session("s", SessionStatus.RUNNING);
    expect(phaseText(s)).toBe("思考中");
    progressOf(s).currentTool = "Edit: /tmp/wt/s/internal/session/store_test.go";
    progressOf(s).phase = "editing";
    expect(phaseText(s)).toBe("编辑 internal/session/store_test.go");
    progressOf(s).currentTool = "Bash: go test ./...";
    progressOf(s).phase = "running_shell";
    expect(phaseText(s)).toBe("执行 go test ./...");
    expect(phaseText(session("q", SessionStatus.QUEUED))).toBe("排队中");
    const held = session("hq", SessionStatus.QUEUED);
    held.queueHeld = true;
    expect(phaseText(held)).toBe("队列已暂停");
  });

  test("daemon restart failure says Hermesh restarted instead of blaming the coding agent", () => {
    const restart = create(FailureSchema, {
      kind: FailureKind.AGENT_CRASHED,
      message: "hermeshd restarted while turn was active",
      retryable: true,
    });
    expect(failureHeadline(restart.kind, "Antigravity", restart)).toBe("Hermesh 后台服务重启，本轮已中断");
    const regularCrash = create(FailureSchema, { kind: FailureKind.AGENT_CRASHED, message: "signal: segmentation fault" });
    expect(failureHeadline(regularCrash.kind, "Antigravity", regularCrash)).toBe("Antigravity 意外退出了");
  });

  test("service busy failures say service busy instead of rate limited", () => {
    const agy503 = create(FailureSchema, {
      kind: FailureKind.RATE_LIMIT,
      httpStatus: 503,
      message: "UNAVAILABLE (code 503): No capacity available for model gemini-4-neon-high on the server",
    });
    expect(failureTitle(agy503.kind, agy503)).toBe("服务繁忙");
    expect(failureHeadline(agy503.kind, "Antigravity", agy503)).toBe("Antigravity 服务繁忙");

    const claude529 = create(FailureSchema, {
      kind: FailureKind.RATE_LIMIT,
      message: "API Error: 529 Overloaded",
    });
    expect(failureTitle(claude529.kind, claude529)).toBe("服务繁忙");
    expect(failureHeadline(claude529.kind, "Claude Code", claude529)).toBe("Claude Code 服务繁忙");

    const http503 = create(FailureSchema, {
      kind: FailureKind.PROVIDER_ERROR,
      httpStatus: 503,
      message: "Service Unavailable",
    });
    expect(failureTitle(http503.kind, http503)).toBe("服务繁忙");

    const true429 = create(FailureSchema, {
      kind: FailureKind.RATE_LIMIT,
      httpStatus: 429,
      message: "Too Many Requests",
    });
    expect(failureTitle(true429.kind, true429)).toBe("限流");
    expect(failureHeadline(true429.kind, "Codex", true429)).toBe("Codex 触发了限流");

    const server500 = create(FailureSchema, {
      kind: FailureKind.PROVIDER_ERROR,
      httpStatus: 500,
      message: "Internal server error",
    });
    expect(failureTitle(server500.kind, server500)).toBe("模型服务出错");
  });

  test("a tool with nothing after its name", () => {
    const s = session("s", SessionStatus.RUNNING);
    progressOf(s).currentTool = "Bash:";
    progressOf(s).phase = "running_shell";
    expect(phaseText(s)).toBe("执行 Bash");
    progressOf(s).currentTool = "Read: a:b";
    progressOf(s).phase = "";
    expect(phaseText(s)).toBe("Read a:b");
  });

  test("a command run through a shell", () => {
    expect(toolSummary("/bin/zsh -lc 'go test ./...'", "s")).toBe("go test ./...");
    expect(toolSummary("bash -c 'ls /tmp/wt/s/docs'", "s")).toBe("ls docs");
  });
});
