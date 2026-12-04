import { clone, create } from "@bufbuild/protobuf";
import { DiffStatSchema, FailureKind, FailureSchema, SessionSchema, SessionStatus, ToolCallSchema } from "@hermesh/proto/session";
import { afterAll, beforeAll, describe, expect, test } from "vitest";
import { i18n, pickLanguage } from "./i18n";
import { noticeDiff, noticeSnapshots } from "./notices";
import { stepSummary, turnTimeLine } from "./steps";
import { agoText, failureAdvice, failureHeadline, failureTitle, minutesLeft, shortTime, tokensText } from "./text";
import { at, now, progressOf, session } from "./testing";

describe("English", () => {
  beforeAll(async () => {
    await i18n.changeLanguage("en");
  });
  afterAll(async () => {
    await i18n.changeLanguage("zh-CN");
  });

  test("failures", () => {
    expect(failureTitle(FailureKind.CONTEXT_OVERFLOW)).toBe("Context full");
    expect(failureTitle(FailureKind.UNSPECIFIED)).toBe("Failed");
    expect(failureHeadline(FailureKind.START_FAILED, "Codex")).toBe("Codex couldn’t start");
    expect(failureHeadline(FailureKind.UNSPECIFIED, "Codex")).toBe("Codex ran into an error");
    const failure = create(FailureSchema, { kind: FailureKind.BASE_REF_UNAVAILABLE, message: 'Project "movieclaw": base ref "ios-v0.12.2" unavailable.' });
    expect(failureHeadline(failure.kind, "Codex")).toBe("The worktree’s base ref was not found");
    expect(failureAdvice(failure)).toBe(`${failure.message} Check the base ref name, and that the branch or tag is on the project’s remote (the environment fetches it from there). Then send another message in this task to retry the original request.`);
  });

  test("times", () => {
    expect(agoText(at(-30), now)).toBe("just now");
    expect(agoText(at(-12 * 60), now)).toBe("12 min ago");
    expect(agoText(at(-3 * 3600), now)).toBe("3 hr ago");
    expect(agoText(at(-86400), now)).toBe("Yesterday 15:42");
    expect(agoText(at(-4 * 86400), now)).toBe("Oct 15");
    expect(shortTime(at(-3 * 86400), now)).toBe("Fri");
    expect(minutesLeft(at(21 * 60 + 5), now)).toBe("22 min left");
  });

  test("token counts use K, M, B and T in English", () => {
    expect([1_250_000n, 1_750_000n, 1_050_000n, 999_999n].map(tokensText)).toEqual(["1.2M", "1.8M", "1.1M", "999K"]);
    expect([999_949_999n, 999_950_000n, 1_000_000_000n, 1_500_000_000n, 999_949_999_999n, 999_950_000_000n, 1_200_000_000_000n, 2n ** 64n - 1n].map(tokensText))
      .toEqual(["999.9M", "1B", "1B", "1.5B", "999.9B", "1T", "1.2T", "18446744.1T"]);
  });

  test("notices", () => {
    const running = session("s", SessionStatus.RUNNING, { title: "Fix sign-in" });
    const done = clone(SessionSchema, running);
    done.status = SessionStatus.IDLE;
    progressOf(done).turnCount = 1;
    progressOf(done).diffStat = create(DiffStatSchema, { filesChanged: 1, insertions: 5, deletions: 2 });
    expect(noticeDiff(noticeSnapshots([running]), [done], () => "Grok Bot")).toEqual([
      {
        kind: "turnDone",
        sessionId: "s",
        agent: "claude",
        title: "Done · +5 −2",
        subtitle: "Fix sign-in",
        body: "",
      },
    ]);
    const crashed = clone(SessionSchema, running);
    crashed.status = SessionStatus.CRASHED;
    expect(noticeDiff(noticeSnapshots([running]), [crashed], () => "Grok Bot")[0]).toMatchObject({
      title: "Failed",
      subtitle: "Fix sign-in",
      body: "Open the session for details.",
    });
    expect(noticeDiff(new Map(), [running], () => "Grok Bot", at(-600))).toEqual([
      {
        kind: "started",
        sessionId: "s",
        agent: "claude",
        fromHer: false,
        title: "New task · started by Grok Bot",
        subtitle: "Fix sign-in",
        body: "",
      },
    ]);
  });

  test("steps", () => {
    const call = (kind: string) => ({ call: create(ToolCallSchema, { kind }) });
    expect(stepSummary([call("read"), call("read"), call("shell")])).toBe("Read 2 files · Ran 1 command");
    expect(turnTimeLine(new Date(2026, 9, 19, 9, 5), undefined, now)).toBe("Today 09:05");
  });
});

describe("Japanese", () => {
  beforeAll(async () => {
    await i18n.changeLanguage("ja");
  });
  afterAll(async () => {
    await i18n.changeLanguage("zh-CN");
  });

  test("failures, times, token counts and steps", () => {
    expect(failureTitle(FailureKind.CONTEXT_OVERFLOW)).toBe("コンテキスト上限");
    expect(failureHeadline(FailureKind.START_FAILED, "Codex")).toBe("Codex を起動できませんでした");
    const kinds = Object.values(FailureKind).filter((k): k is FailureKind => typeof k === "number" && k !== FailureKind.UNSPECIFIED && k !== FailureKind.INTERRUPTED && k !== FailureKind.UNKNOWN);
    expect(kinds.filter((k) => failureHeadline(k, "Codex") === "Codex でエラーが発生しました")).toEqual([]);
    expect(agoText(at(-30), now)).toBe("たった今");
    expect(agoText(at(-12 * 60), now)).toBe("12 分前");
    expect(minutesLeft(at(21 * 60 + 5), now)).toBe("残り 22 分");
    expect([999, 1500, 9950, 412_000, 100_000_000, 1_000_000_000_000].map(tokensText)).toEqual(["999", "1.5千", "1万", "41.2万", "1億", "1兆"]);
    const call = (kind: string) => ({ call: create(ToolCallSchema, { kind }) });
    expect(stepSummary([call("read"), call("read"), call("shell")])).toBe("2 個のファイルを読み取り、1 件のコマンドを実行");
  });
});

describe("Korean", () => {
  beforeAll(async () => {
    await i18n.changeLanguage("ko");
  });
  afterAll(async () => {
    await i18n.changeLanguage("zh-CN");
  });

  test("failures, times, token counts and steps", () => {
    expect(failureTitle(FailureKind.CONTEXT_OVERFLOW)).toBe("컨텍스트 가득 참");
    expect(failureHeadline(FailureKind.START_FAILED, "Codex")).toBe("Codex 실행에 실패했습니다");
    const kinds = Object.values(FailureKind).filter((k): k is FailureKind => typeof k === "number" && k !== FailureKind.UNSPECIFIED && k !== FailureKind.INTERRUPTED && k !== FailureKind.UNKNOWN);
    expect(kinds.filter((k) => failureHeadline(k, "Codex") === "Codex 실행 중 오류가 발생했습니다")).toEqual([]);
    expect(agoText(at(-30), now)).toBe("방금");
    expect(agoText(at(-12 * 60), now)).toBe("12분 전");
    expect(minutesLeft(at(21 * 60 + 5), now)).toBe("22분 남음");
    expect([999, 1500, 9950, 412_000, 100_000_000, 1_000_000_000_000].map(tokensText)).toEqual(["999", "1,500", "9,950", "41.2만", "1억", "1조"]);
    const call = (kind: string) => ({ call: create(ToolCallSchema, { kind }) });
    expect(stepSummary([call("read"), call("read"), call("shell")])).toBe("파일 2개 읽음 · 명령어 1개 실행함");
  });
});

describe("German", () => {
  beforeAll(async () => {
    await i18n.changeLanguage("de");
  });
  afterAll(async () => {
    await i18n.changeLanguage("zh-CN");
  });

  test("failures, times, token counts and steps", () => {
    expect(failureTitle(FailureKind.CONTEXT_OVERFLOW)).toBe("Kontext voll");
    expect(failureHeadline(FailureKind.START_FAILED, "Codex")).toBe("Codex konnte nicht gestartet werden");
    const kinds = Object.values(FailureKind).filter((k): k is FailureKind => typeof k === "number" && k !== FailureKind.UNSPECIFIED && k !== FailureKind.INTERRUPTED && k !== FailureKind.UNKNOWN);
    expect(kinds.filter((k) => failureHeadline(k, "Codex") === "Bei Codex ist ein Fehler aufgetreten")).toEqual([]);
    expect(agoText(at(-30), now)).toBe("gerade eben");
    expect(agoText(at(-12 * 60), now)).toBe("vor 12 Min.");
    expect(minutesLeft(at(21 * 60 + 5), now)).toBe("noch 22 Min.");
    expect([999, 1500, 999_999, 1_000_000, 1_500_000, 999_000_000_000n, 1_000_000_000_000n].map(tokensText)).toEqual(["999", "1K", "999K", "1 Mio.", "1,5 Mio.", "999 Mrd.", "1 Bio."]);
    const call = (kind: string) => ({ call: create(ToolCallSchema, { kind }) });
    expect(stepSummary([call("read"), call("read"), call("shell")])).toBe("2 Dateien gelesen · 1 Befehl ausgeführt");
  });
});

test("the language for the system's preferred languages", () => {
  const cases: [string[], string][] = [
    [["zh-Hans-CN"], "zh-CN"],
    [["zh-CN"], "zh-CN"],
    [["zh"], "zh-CN"],
    [["zh-Hant-TW", "en"], "en"],
    [["zh-HK"], "en"],
    [["ja-JP"], "ja"],
    [["ja_JP"], "ja"],
    [["ja"], "ja"],
    [["ko-KR"], "ko"],
    [["ko_KR"], "ko"],
    [["ko"], "ko"],
    [["de-DE"], "de"],
    [["de_AT"], "de"],
    [["de"], "de"],
    [["fr-FR", "de-CH"], "de"],
    [["zh-Hant-TW", "ja-JP"], "ja"],
    [["fr-FR", "ko-KR"], "ko"],
    [["en-GB"], "en"],
    [["fr-FR", "zh-Hans"], "zh-CN"],
    [["fr"], "en"],
    [[], "en"],
  ];
  for (const [preferred, want] of cases) expect(pickLanguage(preferred), preferred.join(",")).toBe(want);
});
