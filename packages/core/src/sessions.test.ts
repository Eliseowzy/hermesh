import { create } from "@bufbuild/protobuf";
import { timestampFromDate } from "@bufbuild/protobuf/wkt";
import { DiffStatSchema, FailureKind, FailureSchema, GitState, GitStatusSchema, HerSourceSchema, PullRequestState, SessionCursorSchema, SessionPullRequestSchema, SessionStatus, UsageSchema, type Session } from "@hermesh/proto/session";
import { describe, expect, test } from "vitest";
import {
  createdDate,
  createGitRefreshScheduler,
  currentTurn,
  dateOf,
  dayOf,
  diffBarBlocks,
  displayTitle,
  hasGitDeliveryBox,
  isActive,
  isArchivable,
  isFailed,
  isInterruptible,
  mergeSessions,
  naturalSectionKey,
  needsAttention,
  needsGitRefresh,
  pendingQuestion,
  relistedCursor,
  reorderIds,
  searchSessions,
  SECTION_EXPAND_STEP,
  SECTION_INITIAL_LIMIT,
  sectionNewTarget,
  selectGitRefreshBatch,
  sessionFilter,
  sessionGitMark,
  sessionPullRequests,
  sessionSections,
  sessionsNeedingGitRefresh,
  sessionView,
  sliceSectionSessions,
  statusOf,
  todayStats,
  treeMark,
  updatedDate,
} from "./sessions";
import { ask, at, now, progressOf, session } from "./testing";

const ids = (list: Session[]) => list.map((s) => s.sessionId);

describe("session list", () => {
  test("by status (the default): needs you, running, done; archived only on request, last", () => {
    const waiting = session("w", SessionStatus.WAITING_INPUT, { updated: -600 });
    ask(waiting);
    const all = [
      session("today", SessionStatus.IDLE, { updated: -3600 }),
      session("old", SessionStatus.IDLE, { updated: -30 * 86400 }),
      session("run", SessionStatus.RUNNING),
      session("crash", SessionStatus.CRASHED, { updated: -120 }),
      waiting,
      session("arch", SessionStatus.ARCHIVED, { updated: -100 }),
    ];
    const secs = sessionSections(all, sessionView(), { archived: false, now });
    expect(secs.map((s) => s.key)).toEqual(["attention", "active", "done"]);
    // Each section by last activity, newest first: the failure was active after the question.
    expect(ids(secs[0].sessions)).toEqual(["crash", "w"]);
    expect(ids(secs[2].sessions)).toEqual(["today", "old"]);

    const withArchived = sessionSections(all, sessionView(), { archived: true, now });
    expect(withArchived.at(-1)).toMatchObject({ grouping: "archived", key: "archived" });
    expect(ids(withArchived.at(-1)!.sessions)).toEqual(["arch"]);

    // Oldest first turns each section around; the states keep their order.
    const oldest = sessionSections(all, sessionView({ newestFirst: false }), { archived: false, now });
    expect(oldest.map((s) => s.key)).toEqual(["attention", "active", "done"]);
    expect(ids(oldest[0].sessions)).toEqual(["w", "crash"]);
  });

  test("running sessions stay ordered by creation time while updatedAt ticks, and respect manual drag and pinned sections", () => {
    const rOld = session("rOld", SessionStatus.RUNNING, { created: -600, updated: -1 }); // updated most recently!
    const rMid = session("rMid", SessionStatus.RUNNING, { created: -300, updated: -50 });
    const rNew = session("rNew", SessionStatus.RUNNING, { created: -60, updated: -55 });
    const dOld = session("dOld", SessionStatus.IDLE, { created: -5000, updated: -10 }); // old session just finished
    const dEarly = session("dEarly", SessionStatus.IDLE, { created: -200, updated: -400 });

    // Default workbench sort: active by createdAt (rNew, rMid, rOld — never jumping on updatedAt), done by updatedAt (dOld first).
    const secs = sessionSections([rOld, rMid, rNew, dOld, dEarly], sessionView(), { archived: false, now });
    expect(secs.map((s) => [s.key, ids(s.sessions)])).toEqual([
      ["active", ["rNew", "rMid", "rOld"]],
      ["done", ["dOld", "dEarly"]],
    ]);

    // Manual drag order in active overrides creation order while new tasks still land at the top and old woken ones at the bottom.
    const draggedOrder = reorderIds(["rNew", "rMid", "rOld"], "rOld", 0);
    expect(draggedOrder).toEqual(["rOld", "rNew", "rMid"]);
    const brandNew = session("rBrandNew", SessionStatus.RUNNING, { created: -5, updated: -5 });
    const wokenAncient = session("rAncient", SessionStatus.RUNNING, { created: -86400, updated: -2 });
    const withDrag = sessionSections([rOld, rMid, rNew, brandNew, wokenAncient], sessionView(), {
      archived: false,
      now,
      activeOrder: draggedOrder,
    });
    expect(ids(withDrag[0].sessions)).toEqual(["rBrandNew", "rOld", "rNew", "rMid", "rAncient"]);

    // Pinned sessions sit in their own top section across all groupings, ordered by pinnedOrder, and keep empty active visible when alone.
    dEarly.pinned = true;
    rMid.pinned = true;
    const withPinned = sessionSections([rOld, rMid, rNew, dOld, dEarly], sessionView(), {
      archived: false,
      now,
      pinnedOrder: ["dEarly", "rMid"],
    });
    expect(withPinned.map((s) => [s.key, ids(s.sessions)])).toEqual([
      ["pinned", ["dEarly", "rMid"]],
      ["active", ["rNew", "rOld"]],
      ["done", ["dOld"]],
    ]);
    expect(sessionSections([dEarly], sessionView({ group: "project" }), { archived: false, now }).map((s) => s.key)).toEqual(["pinned"]);
    expect(sessionSections([dEarly], sessionView(), { archived: false, now, alwaysActive: true }).map((s) => s.key)).toEqual(["pinned", "active"]);
  });

  test("sectionOrder reorders arbitrary slots in any section, handles mixed statuses in project view, and maintains strict ordering on same-second timestamps", () => {
    const d1 = session("d1", SessionStatus.IDLE, { created: -50, updated: -10 });
    const d2 = session("d2", SessionStatus.IDLE, { created: -40, updated: -20 });
    const d3 = session("d3", SessionStatus.IDLE, { created: -30, updated: -30 });
    const d4 = session("d4", SessionStatus.IDLE, { created: -20, updated: -40 });
    const d5 = session("d5", SessionStatus.IDLE, { created: -10, updated: -50 });
    const doneList = [d1, d2, d3, d4, d5];

    // Bottom -> top, top -> middle, middle -> bottom, and adjacent swaps in status:done.
    for (const order of [
      ["d5", "d1", "d2", "d3", "d4"],
      ["d2", "d3", "d1", "d4", "d5"],
      ["d1", "d2", "d4", "d5", "d3"],
      ["d1", "d3", "d2", "d4", "d5"],
    ]) {
      const secs = sessionSections(doneList, sessionView(), {
        archived: false,
        now,
        sectionOrder: { "status:done": order },
      });
      expect(ids(secs[0].sessions)).toEqual(order);
    }

    // Same-second timestamp tie-breaking: unordered newcomer `sameNew` sits between `sameA` and `sameC` in input array;
    // comparator must remain strictly transitive so `sameC` still sorts ahead of `sameA`.
    const sameA = session("sameA", SessionStatus.IDLE, { created: -10, updated: -10 });
    const sameNew = session("sameNew", SessionStatus.IDLE, { created: -10, updated: -10 });
    const sameC = session("sameC", SessionStatus.IDLE, { created: -10, updated: -10 });
    const sameSecs = sessionSections([sameA, sameNew, sameC], sessionView(), {
      archived: false,
      now,
      sectionOrder: { "status:done": ["sameC", "sameA"] },
    });
    expect(ids(sameSecs[0].sessions)).toEqual(["sameNew", "sameC", "sameA"]);

    // Mixed-status project section (running + waiting + idle) respects arbitrary manual order.
    const pRun = session("pRun", SessionStatus.RUNNING, { created: -100, updated: -2 });
    const pWait = session("pWait", SessionStatus.WAITING_INPUT, { created: -200, updated: -15 });
    ask(pWait);
    const pIdle = session("pIdle", SessionStatus.IDLE, { created: -300, updated: -80 });
    const projSecs = sessionSections([pRun, pWait, pIdle], sessionView({ group: "project" }), {
      archived: false,
      now,
      sectionOrder: { "project:app": ["pIdle", "pRun", "pWait"] },
    });
    expect(ids(projSecs[0].sessions)).toEqual(["pIdle", "pRun", "pWait"]);

    // naturalSectionKey maps a session to its non-pinned home section in every grouping.
    expect(naturalSectionKey(sessionView({ group: "status" }), pIdle, now)).toBe("status:done");
    expect(naturalSectionKey(sessionView({ group: "status" }), pRun, now)).toBe("status:active");
    expect(naturalSectionKey(sessionView({ group: "status" }), pWait, now)).toBe("status:attention");
    expect(naturalSectionKey(sessionView({ group: "project" }), pIdle, now)).toBe("project:app");
    expect(naturalSectionKey(sessionView({ group: "date" }), d1, now)).toBe("date:today");
    expect(naturalSectionKey(sessionView({ group: "agent" }), pIdle, now)).toBe("agent:claude");
    expect(naturalSectionKey(sessionView({ group: "machine" }), pIdle, now)).toBe("machine:m1");
    expect(naturalSectionKey(sessionView({ group: "sender" }), pIdle, now)).toBe("sender:c1");
  });

  test("by status, the sidebar keeps the running section while nothing runs, empty; with no session, none", () => {
    const done = session("d", SessionStatus.IDLE);
    const waiting = session("w", SessionStatus.WAITING_INPUT);
    ask(waiting);
    const keep = (list: Session[], view = sessionView()) => sessionSections(list, view, { archived: true, now, alwaysActive: true }).map((s) => [s.key, ids(s.sessions)]);
    expect(keep([done])).toEqual([["active", []], ["done", ["d"]]]);
    expect(keep([waiting, done])).toEqual([["attention", ["w"]], ["active", []], ["done", ["d"]]]);
    expect(keep([])).toEqual([]);
    expect(keep([session("a", SessionStatus.ARCHIVED)])).toEqual([["archived", ["a"]]]);
    // Other groupings, and without the option, have no empty section.
    expect(keep([done], sessionView({ group: "agent" }))).toEqual([["claude", ["d"]]]);
    expect(sessionSections([done], sessionView(), { archived: false, now }).map((s) => s.key)).toEqual(["done"]);
  });

  test("by date, the days follow the sort", () => {
    const all = [
      session("today", SessionStatus.IDLE, { updated: -3600 }),
      session("yday", SessionStatus.IDLE, { updated: -86400 }),
      session("week", SessionStatus.IDLE, { updated: -4 * 86400 }),
      session("old", SessionStatus.IDLE, { updated: -30 * 86400 }),
      session("run", SessionStatus.RUNNING, { updated: -10 }),
    ];
    const secs = sessionSections(all, sessionView({ group: "date" }), { archived: false, now });
    expect(secs.map((s) => s.key)).toEqual(["today", "yesterday", "week", "earlier"]);
    expect(ids(secs[0].sessions)).toEqual(["run", "today"]);
    const oldest = sessionSections(all, sessionView({ group: "date", newestFirst: false }), { archived: false, now });
    expect(oldest.map((s) => s.key)).toEqual(["earlier", "week", "yesterday", "today"]);
  });

  test("by project and by coding agent, by name; by machine, in the order given", () => {
    const all = [
      session("a", SessionStatus.IDLE, { project: "web", agent: "gemini", machine: "m2", updated: -10 }),
      session("b", SessionStatus.IDLE, { project: "api", agent: "claude", machine: "m1", updated: -20 }),
      session("c", SessionStatus.IDLE, { project: "web", agent: "codex", machine: "m3", updated: -30 }),
    ];
    const projects = sessionSections(all, sessionView({ group: "project" }), { archived: false, now });
    expect(projects.map((s) => s.key)).toEqual(["api", "web"]);
    expect(ids(projects[1].sessions)).toEqual(["a", "c"]);
    expect(sessionSections(all, sessionView({ group: "agent" }), { archived: false, now }).map((s) => s.key)).toEqual(["claude", "codex", "gemini"]);
    expect(sessionSections(all, sessionView({ group: "machine" }), { archived: false, now, machines: ["m2", "m1"] }).map((s) => s.key)).toEqual(["m2", "m1", "m3"]);
  });

  test("by project, a session at work moves up as its turn starts; sorted by last activity, so does its project", () => {
    const day = 86400;
    const going = session("going", SessionStatus.RUNNING, { project: "web", created: -3 * day, updated: -1 });
    progressOf(going).turnStartedAt = timestampFromDate(at(-300));
    const all = [
      session("api1", SessionStatus.IDLE, { project: "api", updated: -5 * day }),
      session("web1", SessionStatus.IDLE, { project: "web", updated: -day }),
      session("web2", SessionStatus.IDLE, { project: "web", updated: -10 }), // done after that turn started
      going,
    ];
    const shown = (view: Parameters<typeof sessionView>[0]) => sessionSections(all, sessionView(view), { archived: false, now }).map((s) => [s.key, ...ids(s.sessions)]);
    expect(shown({ group: "project" })).toEqual([["api", "api1"], ["web", "web2", "going", "web1"]]);
    expect(shown({ group: "project", sort: "updated" })).toEqual([["web", "web2", "going", "web1"], ["api", "api1"]]);
    expect(shown({ group: "project", sort: "updated", newestFirst: false })).toEqual([["api", "api1"], ["web", "web1", "going", "web2"]]);
    expect(shown({ group: "project", sort: "created" })).toEqual([["api", "api1"], ["web", "web2", "web1", "going"]]);
    // By status, those at work stay by creation.
    const later = session("later", SessionStatus.RUNNING, { created: -2 * day });
    progressOf(later).turnStartedAt = timestampFromDate(at(-600));
    expect(ids(sessionSections([going, later], sessionView(), { archived: false, now })[0].sessions)).toEqual(["later", "going"]);
  });

  test("section ＋ target resolves project, machine, agent and Her regardless of sort direction", () => {
    const herConv = session("h1", SessionStatus.IDLE, { project: "scratch", agent: "her", machine: "m1", updated: -5 });
    const newerWeb = session("a", SessionStatus.IDLE, { project: "web", agent: "codex", machine: "m2", updated: -10 });
    const olderWeb = session("c", SessionStatus.IDLE, { project: "web", agent: "codex", machine: "m3", updated: -300 });
    const pinnedItem = session("p1", SessionStatus.IDLE, { project: "api", agent: "claude", machine: "m1", updated: -2 });
    pinnedItem.pinned = true;
    const archivedItem = session("ar", SessionStatus.ARCHIVED, { project: "api", agent: "claude", machine: "m1", updated: -1 });
    const all = [herConv, newerWeb, olderWeb, pinnedItem, archivedItem];

    // Even sorted oldestFirst or manually reordered, ＋ picks the most recently active coding session's context.
    const byProjectOldest = sessionSections(all, sessionView({ group: "project", newestFirst: false }), {
      archived: true,
      now,
      sectionOrder: { "project:web": ["c", "a"] },
    });
    expect(byProjectOldest.find((s) => s.grouping === "pinned") && sectionNewTarget(byProjectOldest.find((s) => s.grouping === "pinned")!)).toBeUndefined();
    expect(byProjectOldest.find((s) => s.grouping === "archived") && sectionNewTarget(byProjectOldest.find((s) => s.grouping === "archived")!)).toBeUndefined();
    expect(sectionNewTarget(byProjectOldest.find((s) => s.key === "her")!)).toEqual({ agentId: "her" });
    expect(sectionNewTarget(byProjectOldest.find((s) => s.key === "web")!)).toEqual({ machineId: "m2", projectId: "web" });
    expect(sectionNewTarget(byProjectOldest.find((s) => s.key === "web")!, { machineFilter: "m3" })).toEqual({ machineId: "m3", projectId: "web" });
    // Remembered machine for a project wins over a newer session on another machine while that project still exists there.
    expect(
      sectionNewTarget(byProjectOldest.find((s) => s.key === "web")!, {
        projectMachines: { web: "m3" },
        projects: [
          { machineId: "m2", projectId: "web" },
          { machineId: "m3", projectId: "web" },
        ],
        machines: [{ machineId: "m2" }, { machineId: "m3" }],
      }),
    ).toEqual({ machineId: "m3", projectId: "web" });
    // Falls back to latest session's machine when project was removed from remembered machine or machineFilter overrides.
    expect(
      sectionNewTarget(byProjectOldest.find((s) => s.key === "web")!, {
        projectMachines: { web: "m3" },
        projects: [{ machineId: "m2", projectId: "web" }],
        machines: [{ machineId: "m2" }, { machineId: "m3" }],
      }),
    ).toEqual({ machineId: "m2", projectId: "web" });
    expect(
      sectionNewTarget(byProjectOldest.find((s) => s.key === "web")!, {
        machineFilter: "m1",
        projectMachines: { web: "m3" },
        projects: [{ machineId: "m3", projectId: "web" }],
      }),
    ).toEqual({ machineId: "m1", projectId: "web" });

    // By machine: ignores newer Her conversation ("scratch") when deriving fallback coding project.
    const m1WithCoding = [...all, session("m1c", SessionStatus.IDLE, { project: "hermesh", agent: "claude", machine: "m1", updated: -60 })];
    const byMachine = sessionSections(m1WithCoding, sessionView({ group: "machine" }), { archived: false, now });
    expect(sectionNewTarget(byMachine.find((s) => s.key === "m1")!)).toEqual({ machineId: "m1", fallbackProjectId: "hermesh" });

    // By agent: Her -> agentId "her"; coding agent -> agentId + preferred machine & fallback project from latest session.
    const byAgent = sessionSections(all, sessionView({ group: "agent", newestFirst: false }), { archived: false, now });
    expect(sectionNewTarget(byAgent.find((s) => s.key === "her")!)).toEqual({ agentId: "her" });
    expect(sectionNewTarget(byAgent.find((s) => s.key === "codex")!)).toEqual({
      agentId: "codex",
      preferredMachineId: "m2",
      fallbackProjectId: "web",
    });
    expect(sectionNewTarget(byAgent.find((s) => s.key === "codex")!, { machineFilter: "m3" })).toEqual({
      agentId: "codex",
      machineId: "m3",
      fallbackProjectId: "web",
    });

    // Status, date and sender sections never offer ＋.
    for (const group of ["status", "date", "sender"] as const) {
      for (const sec of sessionSections(all, sessionView({ group }), { archived: false, now })) {
        expect(sectionNewTarget(sec)).toBeUndefined();
      }
    }
  });

  test("entity sections fold past five while status, date and pinned sessions stay visible", () => {
    const ten = Array.from({ length: 10 }, (_, i) => session(`s${i + 1}`, SessionStatus.IDLE, { updated: -(i + 1) * 10 }));
    for (const g of ["status", "date", "pinned", "archived"] as const) {
      expect(sliceSectionSessions(ten, g)).toEqual({ visible: ten, hiddenCount: 0 });
    }
    // 6 rows never fold for a single orphan row; 7 rows fold to 5 + 2.
    const six = ten.slice(0, 6);
    expect(sliceSectionSessions(six, "project")).toEqual({ visible: six, hiddenCount: 0 });
    const seven = ten.slice(0, 7);
    const folded7 = sliceSectionSessions(seven, "project");
    expect([ids(folded7.visible), folded7.hiddenCount]).toEqual([["s1", "s2", "s3", "s4", "s5"], 2]);

    for (const g of ["project", "agent", "machine", "sender"] as const) {
      const f = sliceSectionSessions(ten, g);
      expect([f.visible.length, f.hiddenCount]).toEqual([SECTION_INITIAL_LIMIT, 5]);
      const expanded = sliceSectionSessions(ten, g, SECTION_INITIAL_LIMIT + SECTION_EXPAND_STEP);
      expect([expanded.visible.length, expanded.hiddenCount]).toEqual([10, 0]);
    }

    // Running, waiting, failed and selected sessions in the tail stay visible in order.
    const run = session("s7", SessionStatus.RUNNING, { updated: -70 });
    const wait = session("s9", SessionStatus.WAITING_INPUT, { updated: -90 });
    ask(wait);
    const mixed = [...ten.slice(0, 6), run, ten[7], wait, ten[9]];
    const pinned = sliceSectionSessions(mixed, "project", SECTION_INITIAL_LIMIT, "s10");
    expect(ids(pinned.visible)).toEqual(["s1", "s2", "s3", "s4", "s5", "s7", "s9", "s10"]);
    expect(pinned.hiddenCount).toBe(2);

    // If pinning leaves at most 1 hidden idle row, all rows show.
    const sevenWithRunningTail = [...ten.slice(0, 6), run];
    expect(sliceSectionSessions(sevenWithRunningTail, "project")).toEqual({ visible: sevenWithRunningTail, hiddenCount: 0 });
  });

  test("a failed turn needs the owner until a new turn runs", () => {
    const s = session("f", SessionStatus.IDLE);
    progressOf(s).lastFailure = create(FailureSchema, { kind: FailureKind.AGENT_CRASHED, message: "hermeshd restarted during the turn" });
    expect(isFailed(s) && needsAttention(s)).toBe(true);
    expect(statusOf(s)).toBe("attention");

    for (const active of [SessionStatus.QUEUED, SessionStatus.PREPARING, SessionStatus.RUNNING]) {
      s.status = active;
      expect(isFailed(s)).toBe(false);
      expect(needsAttention(s)).toBe(false);
      expect(statusOf(s)).toBe("active");
    }
  });

  test("an interrupted turn did not fail", () => {
    const s = session("i", SessionStatus.IDLE);
    progressOf(s).lastFailure = create(FailureSchema, { kind: FailureKind.INTERRUPTED, message: "interrupted by owner" });
    expect(isFailed(s) || needsAttention(s)).toBe(false);
    expect(statusOf(s)).toBe("done");
  });

  test("a paused queue waits on the owner instead of pretending to run", () => {
    const held = session("hq", SessionStatus.QUEUED);
    held.queueHeld = true;
    held.queuedRunCount = 1;
    expect(isActive(held)).toBe(false);
    expect(isInterruptible(held)).toBe(false);
    expect(isFailed(held)).toBe(false);
    expect(needsAttention(held)).toBe(true);
    expect(isArchivable(held)).toBe(true);
    expect(statusOf(held)).toBe("attention");
    expect(treeMark(held, [])).toBe("waiting");
  });

  test("search matches text and ranks what needs the owner", () => {
    const all = [
      session("a", SessionStatus.IDLE, { updated: -10, title: "修复登录页" }),
      session("b", SessionStatus.CRASHED, { updated: -500, title: "登录重试" }),
      session("c", SessionStatus.ARCHIVED, { title: "登录归档" }),
      session("d", SessionStatus.RUNNING, { title: "别的" }),
    ];
    const text = (s: Session) => s.title;
    expect(ids(searchSessions(all, "登录", sessionFilter(), text))).toEqual(["b", "a"]);
    expect(ids(searchSessions(all, " 登录 ", sessionFilter({ archived: true }), text))).toEqual(["b", "a", "c"]);
    expect(ids(searchSessions(all, "", sessionFilter(), text))).toEqual(["b", "d", "a"]);
  });

  test("a session's question and turn", () => {
    const s = session("s", SessionStatus.WAITING_INPUT);
    ask(s);
    progressOf(s).turnCount = 2;
    expect(pendingQuestion(s)?.questionId).toBe("q1");
    expect(currentTurn(s)).toBe(3);
    // A question left over from a session no longer waiting is not pending.
    s.status = SessionStatus.IDLE;
    expect(pendingQuestion(s)).toBeUndefined();
    expect(currentTurn(s)).toBe(2);
  });

  test("unset timestamps", () => {
    const s = session("s", SessionStatus.IDLE);
    s.createdAt = undefined;
    expect(dateOf(undefined)).toBeUndefined();
    expect(createdDate(s)).toEqual(updatedDate(s));
    s.updatedAt = undefined;
    expect(dayOf(s, now)).toBe("earlier");
  });
});

describe("a channel place's conversation", () => {
  test("prefers the session title when set and falls back to the channel place name", () => {
    const s = session("g", SessionStatus.IDLE);
    s.title = "";
    s.herSource = create(HerSourceSchema, { channel: "feishu", placeKind: "group", placeName: "前端组" });
    expect(displayTitle(s)).toBe("前端组");
    s.title = "排查昨日报错日志";
    expect(displayTitle(s)).toBe("排查昨日报错日志");
  });
});

describe("today's stats", () => {
  test("counts today's work", () => {
    const a = session("a", SessionStatus.IDLE, { updated: -600, created: -3 * 3600, agent: "claude" });
    progressOf(a).diffStat = create(DiffStatSchema, { filesChanged: 3, insertions: 86, deletions: 12 });
    progressOf(a).usage = create(UsageSchema, { inputTokens: 400_000n, outputTokens: 18_000n, costUsd: 1.42 });
    const b = session("b", SessionStatus.CRASHED, { updated: -60, created: -1800, agent: "codex" });
    progressOf(b).usage = create(UsageSchema, { costUsd: 0.5 });
    const c = session("c", SessionStatus.RUNNING, { created: -120, agent: "claude" });
    const old = session("old", SessionStatus.IDLE, { updated: -3 * 86400, agent: "codex" });
    const t = todayStats([a, b, c, old], now);
    expect([t.sessions, t.done, t.failed]).toEqual([3, 1, 1]);
    expect([t.files, t.insertions, t.deletions]).toEqual([3, 86, 12]);
    expect(t.tokens).toBe(418_000n);
    expect(t.cost).toBeCloseTo(1.92, 3);
    expect(t.hours.length).toBe(9);
    expect(t.hours.at(-1)!.hour).toBe(15);
    expect(t.hours.find((h) => h.hour === 12)?.count).toBe(1);
    expect(t.hours.find((h) => h.hour === 15)?.count).toBe(2);
    expect(t.byAgent).toEqual([
      { agent: "claude", count: 2 },
      { agent: "codex", count: 1 },
    ]);
  });

  test("hours before midnight are yesterday's and count nothing", () => {
    const early = new Date(2026, 9, 19, 2, 10);
    const lastNight = session("n", SessionStatus.RUNNING);
    lastNight.createdAt = timestampFromDate(new Date(2026, 9, 18, 23, 30));
    const thisMorning = session("t", SessionStatus.RUNNING);
    thisMorning.createdAt = timestampFromDate(new Date(2026, 9, 19, 1, 30));
    const t = todayStats([lastNight, thisMorning], early);
    expect(t.hours.map((h) => h.hour)).toEqual([18, 19, 20, 21, 22, 23, 0, 1, 2]);
    expect(t.hours.map((h) => h.count)).toEqual([0, 0, 0, 0, 0, 0, 0, 1, 0]);
  });
});

describe("pushed and paged sessions", () => {
  test("a change replaces an earlier state, a new session joins, a stale one is dropped", () => {
    const run = session("a", SessionStatus.RUNNING, { updated: -60 });
    progressOf(run).lastEventSeq = 5n;
    const idle = session("a", SessionStatus.IDLE, { updated: -10 });
    progressOf(idle).lastEventSeq = 7n;
    // A diff stat computed after the turn: no new event, a later updated_at.
    const stat = session("a", SessionStatus.IDLE, { updated: -5 });
    progressOf(stat).lastEventSeq = 7n;
    progressOf(stat).diffStat = create(DiffStatSchema, { filesChanged: 2 });
    const other = session("b", SessionStatus.IDLE);

    const list = mergeSessions([run], [idle, other]);
    expect(ids(list)).toEqual(["a", "b"]);
    expect(list[0].status).toBe(SessionStatus.IDLE);
    expect(mergeSessions(list, [stat])[0].progress?.diffStat?.filesChanged).toBe(2);
    // A page listed before the change answers after the watch told of it.
    expect(mergeSessions(list, [run])[0].status).toBe(SessionStatus.IDLE);
    // A deleted session leaves the list.
    expect(ids(mergeSessions(list, [], ["a"]))).toEqual(["b"]);
  });

  test("relisting the first page goes on from the newer boundary", () => {
    const cursor = (seconds: number, id: string) =>
      create(SessionCursorSchema, { updatedAt: timestampFromDate(new Date(now.getTime() + seconds * 1000)), sessionId: id });
    const deep = cursor(-86400, "s1");
    const first = cursor(-60, "s9");
    expect(relistedCursor(deep, first)).toBe(first);
    expect(relistedCursor(first, deep)).toBe(first);
    expect(relistedCursor(undefined, first)).toBe(first);
    expect(relistedCursor(deep, undefined)).toBe(deep);
    expect(relistedCursor(undefined, undefined)).toBeUndefined();
    expect(relistedCursor(cursor(-60, "s1"), first)).toBe(first);
  });
});

describe("git status marks and diff bar", () => {
  test("only pushed or merged settled sessions show a sidebar mark", () => {
    const mk = (status: SessionStatus, gitState: GitState) => {
      const s = session("g", status);
      s.gitStatus = create(GitStatusSchema, { state: gitState, branch: "hermesh/g" });
      return s;
    };
    expect(sessionGitMark(mk(SessionStatus.IDLE, GitState.CLEAN))).toBeNull();
    expect(sessionGitMark(mk(SessionStatus.IDLE, GitState.DIRTY))).toBeNull();
    expect(sessionGitMark(mk(SessionStatus.IDLE, GitState.UNPUSHED))).toBeNull();
    expect(sessionGitMark(mk(SessionStatus.IDLE, GitState.PUSHED))).toBe("pushed");
    expect(sessionGitMark(mk(SessionStatus.ARCHIVED, GitState.MERGED))).toBe("merged");
    const draftPR = mk(SessionStatus.IDLE, GitState.PUSHED);
    draftPR.gitStatus!.prNumber = 71;
    draftPR.gitStatus!.prState = PullRequestState.DRAFT;
    expect(sessionGitMark(draftPR)).toBe("draft");
    const closedPR = mk(SessionStatus.IDLE, GitState.PUSHED);
    closedPR.gitStatus!.prNumber = 71;
    closedPR.gitStatus!.prState = PullRequestState.CLOSED;
    expect(sessionGitMark(closedPR)).toBeNull();
    expect(needsGitRefresh(draftPR)).toBe(true);
    expect(needsGitRefresh(closedPR)).toBe(false);
    const cleanClosedPR = mk(SessionStatus.IDLE, GitState.CLEAN);
    cleanClosedPR.gitStatus!.prNumber = 71;
    cleanClosedPR.gitStatus!.prState = PullRequestState.CLOSED;
    expect(hasGitDeliveryBox(cleanClosedPR)).toBe(true);
    // Active, waiting, failed, or unreachable sessions keep their primary status mark.
    expect(sessionGitMark(mk(SessionStatus.RUNNING, GitState.PUSHED))).toBeNull();
    expect(sessionGitMark(mk(SessionStatus.WAITING_INPUT, GitState.PUSHED))).toBeNull();
    expect(sessionGitMark(mk(SessionStatus.CRASHED, GitState.MERGED))).toBeNull();
    expect(sessionGitMark(mk(SessionStatus.UNSPECIFIED, GitState.PUSHED))).toBeNull();
  });

  test("diffBarBlocks renders 5 GitHub-style proportional squares", () => {
    expect(diffBarBlocks(0, 0)).toEqual(["empty", "empty", "empty", "empty", "empty"]);
    expect(diffBarBlocks(2, 1)).toEqual(["add", "add", "del", "empty", "empty"]);
    expect(diffBarBlocks(142, 38)).toEqual(["add", "add", "add", "add", "del"]);
    expect(diffBarBlocks(50, 1)).toEqual(["add", "add", "add", "add", "del"]);
    expect(diffBarBlocks(1, 50)).toEqual(["add", "del", "del", "del", "del"]);
  });

  test("sessionsNeedingGitRefresh prioritizes PR/pushed over local states, newest-first, and excludes Her/projectless", () => {
    const clean = session("clean", SessionStatus.IDLE);
    clean.gitStatus = create(GitStatusSchema, { state: GitState.CLEAN });
    const merged = session("merged", SessionStatus.IDLE);
    merged.gitStatus = create(GitStatusSchema, { state: GitState.MERGED });
    const dirty = session("dirty", SessionStatus.IDLE, { updated: -120 });
    dirty.gitStatus = create(GitStatusSchema, { state: GitState.DIRTY });
    const unpushed = session("unpushed", SessionStatus.IDLE, { updated: -90 });
    unpushed.gitStatus = create(GitStatusSchema, { state: GitState.UNPUSHED });
    const pushed = session("pushed", SessionStatus.IDLE, { updated: -300 });
    pushed.gitStatus = create(GitStatusSchema, { state: GitState.PUSHED });
    const newPrAtTail = session("pr113", SessionStatus.IDLE, { updated: -10 });
    newPrAtTail.gitStatus = create(GitStatusSchema, {
      state: GitState.PUSHED,
      prNumber: 113,
      prState: PullRequestState.OPEN,
    });
    const unset = session("unset", SessionStatus.IDLE, { updated: -200 });
    const her = session("herChat", SessionStatus.IDLE, { agent: "her", project: "" });
    const projectless = session("noProj", SessionStatus.IDLE, { project: "" });
    const running = session("run", SessionStatus.RUNNING);

    // Even when `newPrAtTail` is appended at the very end of `sessions` (as mergeSessions does),
    // it outranks older dirty/unset sessions at the head.
    expect(
      sessionsNeedingGitRefresh(
        [clean, merged, her, projectless, dirty, unpushed, pushed, unset, running, newPrAtTail],
        "dirty",
      ),
    ).toEqual(["dirty", "pr113", "pushed", "unpushed", "unset"]);

    expect(needsGitRefresh(clean)).toBe(false);
    expect(needsGitRefresh(merged)).toBe(false);
    expect(needsGitRefresh(running)).toBe(false);
    expect(needsGitRefresh(her)).toBe(false);
    expect(needsGitRefresh(projectless)).toBe(false);
    expect(needsGitRefresh(pushed)).toBe(true);
    expect(needsGitRefresh(dirty)).toBe(true);

    expect(hasGitDeliveryBox(clean)).toBe(false);
    expect(hasGitDeliveryBox(unset)).toBe(false);
    expect(hasGitDeliveryBox(dirty)).toBe(true);
    expect(hasGitDeliveryBox(unpushed)).toBe(true);
    expect(hasGitDeliveryBox(pushed)).toBe(true);
    expect(hasGitDeliveryBox(merged)).toBe(true);
  });

  test("selectGitRefreshBatch enforces 7d/48h recency windows for off-screen sweeps while promoting visible & focused items", () => {
    const stalePR = session("stalePR", SessionStatus.IDLE, { updated: -10 * 86400 });
    stalePR.gitStatus = create(GitStatusSchema, { state: GitState.PUSHED, prNumber: 50, prState: PullRequestState.OPEN });

    const staleDirty = session("staleDirty", SessionStatus.IDLE, { updated: -3 * 86400 });
    staleDirty.gitStatus = create(GitStatusSchema, { state: GitState.DIRTY });

    const recentPR = session("recentPR", SessionStatus.IDLE, { updated: -600 });
    recentPR.gitStatus = create(GitStatusSchema, { state: GitState.PUSHED, prNumber: 113, prState: PullRequestState.OPEN });

    const recentDirty = session("recentDirty", SessionStatus.IDLE, { updated: -3600 });
    recentDirty.gitStatus = create(GitStatusSchema, { state: GitState.DIRTY });

    // Ambient off-screen sweep skips >7d PR and >48h dirty sessions.
    expect(
      selectGitRefreshBatch([stalePR, staleDirty, recentDirty, recentPR], {
        now,
        applyRecency: true,
      }),
    ).toEqual(["recentPR", "recentDirty"]);

    // Once scrolled into view (`visibleIds`) or actively inspected (`focusedIds`), even old sessions are refreshed first!
    expect(
      selectGitRefreshBatch([stalePR, staleDirty, recentDirty, recentPR], {
        now,
        applyRecency: true,
        visibleIds: ["stalePR"],
        focusedIds: ["staleDirty"],
      }),
    ).toEqual(["staleDirty", "stalePR", "recentPR", "recentDirty"]);
  });

  test("createGitRefreshScheduler coalesces bursts, never drops work while busy, and rolls back failed cooldowns", async () => {
    let clockMs = now.getTime();
    const calls: Array<{ sessionIds: string[]; syncRemote: boolean; force: boolean }> = [];
    let releaseFirstRpc: (() => void) | null = null;
    let shouldFail = false;

    const pr1 = session("pr1", SessionStatus.IDLE, { updated: -30, machine: "m1" });
    pr1.gitStatus = create(GitStatusSchema, { state: GitState.PUSHED, prNumber: 1, prState: PullRequestState.OPEN });
    const pr2 = session("pr2", SessionStatus.IDLE, { updated: -60, machine: "m2" });
    pr2.gitStatus = create(GitStatusSchema, { state: GitState.PUSHED, prNumber: 2, prState: PullRequestState.OPEN });

    const sched = createGitRefreshScheduler({
      nowFn: () => clockMs,
      coalesceMs: 10,
      getSnapshot: () => ({
        ready: true,
        sessions: [pr1, pr2],
      }),
      runRpc: async (params) => {
        calls.push(params);
        if (releaseFirstRpc) {
          const wait = new Promise<void>((r) => {
            releaseFirstRpc = r;
          });
          await wait;
          releaseFirstRpc = null;
        }
        if (shouldFail) throw new Error("offline");
        return params.sessionIds;
      },
    });

    releaseFirstRpc = () => {};
    const p1 = sched.inspect("pr1");
    await new Promise((r) => setTimeout(r, 25));
    expect(calls).toEqual([{ sessionIds: ["pr1"], syncRemote: true, force: false }]);

    // Queue a sweep for m2 while pr1 RPC is still in flight — must NOT be dropped!
    const p2 = sched.sweep({ machineId: "m2" });
    releaseFirstRpc();
    await Promise.all([p1, p2]);
    expect(calls).toEqual([
      { sessionIds: ["pr1"], syncRemote: true, force: false },
      { sessionIds: ["pr2"], syncRemote: false, force: false },
    ]);

    // Within 5s cooldown, inspecting pr1 again is a no-op; failed RPC rolls back cooldown.
    clockMs += 1000;
    await sched.inspect("pr1");
    expect(calls.length).toBe(2);

    clockMs += 6000;
    shouldFail = true;
    await sched.inspect("pr1");
    expect(calls.length).toBe(3);

    // Immediately retryable after failure without waiting 5s!
    shouldFail = false;
    clockMs += 100;
    await sched.inspect("pr1");
    expect(calls.length).toBe(4);
    sched.dispose();
  });

  test("multi-PR sessions keep tracking every PR and roll up active state until all PRs settle", () => {
    const multi = session("multi", SessionStatus.IDLE);
    multi.gitStatus = create(GitStatusSchema, {
      state: GitState.PUSHED,
      branch: "fix/dm-routing",
      targetRef: "main",
      prNumber: 285,
      prUrl: "https://github.com/hermeshai/hermesh/pull/285",
      prState: PullRequestState.OPEN,
      pullRequests: [
        create(SessionPullRequestSchema, {
          number: 284,
          url: "https://github.com/hermeshai/hermesh/pull/284",
          state: PullRequestState.MERGED,
          title: "Telegram: auto-title unnamed DM topics",
          baseRef: "main",
          headRef: "fix/topic-titles",
        }),
        create(SessionPullRequestSchema, {
          number: 285,
          url: "https://github.com/hermeshai/hermesh/pull/285",
          state: PullRequestState.OPEN,
          title: "Channels/Her: stop mirroring owner app prompts",
          baseRef: "main",
          headRef: "fix/dm-routing",
        }),
      ],
    });
    expect(sessionPullRequests(multi.gitStatus).map((p) => p.number)).toEqual([284, 285]);
    expect(sessionGitMark(multi)).toBe("pushed");
    expect(needsGitRefresh(multi)).toBe(true);
    expect(hasGitDeliveryBox(multi)).toBe(true);

    // Even if the newer PR merges while an earlier PR is still OPEN, the session stays active/refreshable.
    multi.gitStatus.pullRequests[0]!.state = PullRequestState.OPEN;
    multi.gitStatus.pullRequests[1]!.state = PullRequestState.MERGED;
    expect(sessionGitMark(multi)).toBe("pushed");
    expect(needsGitRefresh(multi)).toBe(true);

    // When one PR is closed without merging and another is merged, the session mark shows merged (not null).
    multi.gitStatus.pullRequests[0]!.state = PullRequestState.CLOSED;
    multi.gitStatus.pullRequests[1]!.state = PullRequestState.MERGED;
    multi.gitStatus.state = GitState.MERGED;
    expect(sessionGitMark(multi)).toBe("merged");
    expect(needsGitRefresh(multi)).toBe(false);

    // When all PRs are merged, but a brand-new branch is pushed without a PR yet, keep refreshing & pushed mark.
    multi.gitStatus.pullRequests[0]!.state = PullRequestState.MERGED;
    multi.gitStatus.state = GitState.PUSHED;
    multi.gitStatus.branch = "fix/part-3";
    expect(sessionGitMark(multi)).toBe("pushed");
    expect(needsGitRefresh(multi)).toBe(true);
  });
});
