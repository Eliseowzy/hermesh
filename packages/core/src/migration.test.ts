import { create } from "@bufbuild/protobuf";
import { describe, expect, test } from "vitest";
import { MachineSchema, ProjectSchema, type Machine, type Project } from "@hermesh/proto/local";
import { AgentStatusSchema, MachineStatusSchema, RepoIdentitySchema } from "@hermesh/proto/machine";
import { SessionSchema, SessionStatus, type Session } from "@hermesh/proto/session";
import { evaluateContinueOnMenu, evaluateMigrationTarget, matchTargetProject, MIGRATION_MIN_FREE_BYTES } from "./migration";
import { SCRATCH_PROJECT } from "./composer";

function makeMachine(
  id: string,
  opts: {
    online?: boolean;
    local?: boolean;
    paused?: boolean;
    abilities?: string[];
    agents?: Array<{ name: string; available?: boolean; loggedIn?: boolean; disabled?: boolean }>;
    diskFreeBytes?: bigint;
  } = {},
): Machine {
  return create(MachineSchema, {
    machineId: id,
    machineName: id,
    online: opts.online ?? true,
    local: opts.local ?? false,
    status: create(MachineStatusSchema, {
      paused: opts.paused ?? false,
      abilities: opts.abilities ?? ["session_quotes", "session_migration", "git"],
      diskFreeBytes: opts.diskFreeBytes ?? MIGRATION_MIN_FREE_BYTES * 20n,
      agents: (opts.agents ?? [{ name: "antigravity" }, { name: "claude" }]).map((a) =>
        create(AgentStatusSchema, {
          name: a.name,
          available: a.available ?? true,
          loggedIn: a.loggedIn ?? true,
          disabled: a.disabled ?? false,
        }),
      ),
    }),
  });
}

function makeProject(
  machineId: string,
  projectId: string,
  opts: { canonicalRemote?: string; rootCommit?: string; repo?: boolean } = {},
): Project {
  return create(ProjectSchema, {
    machineId,
    projectId,
    repo: opts.repo ?? true,
    repoIdentity:
      opts.canonicalRemote || opts.rootCommit
        ? create(RepoIdentitySchema, {
            canonicalRemote: opts.canonicalRemote ?? "",
            rootCommit: opts.rootCommit ?? "",
          })
        : undefined,
  });
}

function makeSession(
  opts: Partial<{
    id: string;
    machineId: string;
    projectId: string;
    agent: string;
    status: SessionStatus;
  }> = {},
): Session {
  return create(SessionSchema, {
    sessionId: opts.id ?? "s_m1_01abc",
    machineId: opts.machineId ?? "m_mac",
    projectId: opts.projectId ?? "hermesh",
    agent: opts.agent ?? "antigravity",
    status: opts.status ?? SessionStatus.IDLE,
  });
}

describe("matchTargetProject", () => {
  test("matches across different project names via canonicalRemote", () => {
    const projects = [
      makeProject("m_mac", "hermesh", { canonicalRemote: "github.com/hermeshai/hermesh", rootCommit: "aaa" }),
      makeProject("m_jp", "hermesh-dev", { canonicalRemote: "github.com/hermeshai/hermesh", rootCommit: "aaa" }),
    ];
    const matched = matchTargetProject({ machineId: "m_mac", projectId: "hermesh" }, "m_jp", projects);
    expect(matched?.projectId).toBe("hermesh-dev");
  });

  test("prefers same projectId when multiple clones match", () => {
    const projects = [
      makeProject("m_mac", "hermesh", { canonicalRemote: "github.com/hermeshai/hermesh" }),
      makeProject("m_jp", "hermesh-alt", { canonicalRemote: "github.com/hermeshai/hermesh" }),
      makeProject("m_jp", "hermesh", { canonicalRemote: "github.com/hermeshai/hermesh" }),
    ];
    expect(matchTargetProject({ machineId: "m_mac", projectId: "hermesh" }, "m_jp", projects)?.projectId).toBe("hermesh");
  });

  test("rejects same name when canonical remotes conflict", () => {
    const projects = [
      makeProject("m_mac", "app", { canonicalRemote: "github.com/org/app-a" }),
      makeProject("m_jp", "app", { canonicalRemote: "github.com/org/app-b" }),
    ];
    expect(matchTargetProject({ machineId: "m_mac", projectId: "app" }, "m_jp", projects)).toBeUndefined();
  });

  test("matches local-only git repos by rootCommit", () => {
    const projects = [
      makeProject("m_mac", "notes", { rootCommit: "1234567890abcdef1234567890abcdef12345678" }),
      makeProject("m_jp", "notes-cloud", { rootCommit: "1234567890abcdef1234567890abcdef12345678" }),
    ];
    expect(matchTargetProject({ machineId: "m_mac", projectId: "notes" }, "m_jp", projects)?.projectId).toBe("notes-cloud");
  });
});

describe("evaluateMigrationTarget", () => {
  const mac = makeMachine("m_mac", { local: true });
  const jp = makeMachine("m_jp");
  const projects = [
    makeProject("m_mac", "hermesh", { canonicalRemote: "github.com/hermeshai/hermesh" }),
    makeProject("m_jp", "hermesh", { canonicalRemote: "github.com/hermeshai/hermesh" }),
  ];

  test("returns ready when target online, same repo, same agent, idle", () => {
    const res = evaluateMigrationTarget(makeSession(), jp, mac, projects);
    expect(res).toEqual({ level: "ready", targetProjectId: "hermesh" });
  });

  test("returns same when target equals source machine", () => {
    expect(evaluateMigrationTarget(makeSession(), mac, mac, projects)).toEqual({ level: "same" });
  });

  test("blocks Her conversations in V1", () => {
    const her = makeSession({ agent: "her" });
    expect(evaluateMigrationTarget(her, jp, mac, projects)).toEqual({ level: "blocked", reason: "her_unsupported" });
  });

  test("blocks archived sessions until they are unarchived", () => {
    const archived = makeSession({ status: SessionStatus.ARCHIVED });
    expect(evaluateMigrationTarget(archived, jp, mac, projects)).toEqual({ level: "blocked", reason: "source_archived" });
  });

  test("blocks offline, paused, missing project, missing git, low disk, and no ready agents", () => {
    expect(evaluateMigrationTarget(makeSession(), makeMachine("m_off", { online: false }), mac, projects)).toEqual({
      level: "blocked",
      reason: "target_offline",
    });
    expect(evaluateMigrationTarget(makeSession(), makeMachine("m_jp", { paused: true }), mac, projects)).toEqual({
      level: "blocked",
      reason: "target_paused",
    });
    expect(evaluateMigrationTarget(makeSession(), makeMachine("m_sg"), mac, projects)).toEqual({
      level: "blocked",
      reason: "project_missing",
      projectId: "hermesh",
    });
    expect(
      evaluateMigrationTarget(makeSession(), makeMachine("m_jp", { abilities: ["session_migration"] }), mac, projects),
    ).toEqual({ level: "blocked", reason: "target_no_git" });
    expect(
      evaluateMigrationTarget(makeSession(), makeMachine("m_jp", { diskFreeBytes: 400n * 1024n * 1024n }), mac, projects),
    ).toEqual({ level: "blocked", reason: "target_disk_low" });
    expect(
      evaluateMigrationTarget(
        makeSession(),
        makeMachine("m_jp", { agents: [{ name: "claude", loggedIn: false }] }),
        mac,
        projects,
      ),
    ).toEqual({ level: "blocked", reason: "no_ready_agent" });
  });

  test("returns resolve when target lacks source agent or session is running", () => {
    const bj = makeMachine("m_bj", { agents: [{ name: "claude" }] });
    const bjProjects = [...projects, makeProject("m_bj", "hermesh", { canonicalRemote: "github.com/hermeshai/hermesh" })];
    expect(evaluateMigrationTarget(makeSession({ agent: "antigravity" }), bj, mac, bjProjects)).toEqual({
      level: "resolve",
      targetProjectId: "hermesh",
      needsAgentSwitch: true,
      fallbackAgents: ["claude"],
      isRunning: false,
      isWaitingInput: false,
    });

    expect(evaluateMigrationTarget(makeSession({ status: SessionStatus.RUNNING }), jp, mac, projects)).toEqual({
      level: "resolve",
      targetProjectId: "hermesh",
      needsAgentSwitch: false,
      fallbackAgents: ["antigravity", "claude"],
      isRunning: true,
      isWaitingInput: false,
    });
  });

  test("blocks scratch (no-project) sessions", () => {
    const sg = makeMachine("m_sg");
    expect(evaluateMigrationTarget(makeSession({ projectId: SCRATCH_PROJECT }), sg, mac, projects)).toEqual({
      level: "blocked",
      reason: "scratch_unsupported",
    });
  });
});

describe("evaluateContinueOnMenu", () => {
  const mac = makeMachine("m_mac", { local: true });
  const devOnline = makeMachine("m_dev", { online: true });
  const noProjOnline = makeMachine("m_noproj", { online: true });
  const homeOffline = makeMachine("m_home", { online: false });
  const projects = [
    makeProject("m_mac", "hermesh", { canonicalRemote: "github.com/hermeshai/hermesh" }),
    makeProject("m_dev", "hermesh", { canonicalRemote: "github.com/hermeshai/hermesh" }),
    makeProject("m_home", "hermesh", { canonicalRemote: "github.com/hermeshai/hermesh" }),
  ];

  test("hides menu when archived, Her conversation, or single environment", () => {
    expect(evaluateContinueOnMenu(makeSession(), [mac], projects)).toEqual({ kind: "hidden" });
    expect(evaluateContinueOnMenu(makeSession({ status: SessionStatus.ARCHIVED }), [mac, devOnline], projects)).toEqual({
      kind: "hidden",
    });
    expect(evaluateContinueOnMenu(makeSession({ agent: "her" }), [mac, devOnline], projects)).toEqual({
      kind: "hidden",
    });
  });

  test("disables parent item when no other environment is online or session is scratch", () => {
    expect(evaluateContinueOnMenu(makeSession(), [mac, homeOffline], projects)).toEqual({
      kind: "disabled",
      reason: "no_online_env",
    });
    expect(evaluateContinueOnMenu(makeSession({ projectId: SCRATCH_PROJECT }), [mac, devOnline], projects)).toEqual({
      kind: "disabled",
      reason: "scratch_unsupported",
    });
  });

  test("lists only online target environments and preserves blocked reasons for online machines", () => {
    const state = evaluateContinueOnMenu(makeSession(), [mac, devOnline, noProjOnline, homeOffline], projects);
    expect(state.kind).toBe("submenu");
    if (state.kind !== "submenu") return;
    expect(state.targets.map((t) => t.machine.machineId)).toEqual(["m_dev", "m_noproj"]);
    expect(state.targets[0]?.preflight.level).toBe("ready");
    expect(state.targets[1]?.preflight).toEqual({
      level: "blocked",
      reason: "project_missing",
      projectId: "hermesh",
    });
  });
});
