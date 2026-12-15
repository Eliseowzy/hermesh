import { describe, expect, it } from "vitest";
import { create } from "@bufbuild/protobuf";
import { Workspace } from "@hermesh/proto/identity";
import { ClientSchema, GrantSpecSchema, MachineSchema, ProjectSchema } from "@hermesh/proto/local";
import { AgentStatusSchema, MachineStatusSchema } from "@hermesh/proto/machine";
import {
  ModelCatalogEntrySchema,
  ModelSelectionSchema,
  OptionChoiceSchema,
  OptionDescriptorSchema,
  OptionDescriptorType,
  OptionValueSchema,
  ProviderInstanceSchema,
  RunSchema,
  RunStatus,
  SessionProgressSchema,
  SessionProjectionSchema,
  SessionSchema,
  SessionStatus,
  WorkspaceStrategySchema,
} from "@hermesh/proto/session";
import {
  agentPresenceOf,
  allReachableAgentsKnown,
  busyInPlaceSession,
  crossProviderSwitchFrom,
  findModels,
  grantsReaching,
  hasAnyReadyAgent,
  pickAgentMachine,
  projectOnMachine,
  projectWorktree,
  providersForRole,
  providerUnusable,
  reasoningOf,
  selectModel,
  withReasoning,
} from "./composer";
import { projectIdFromFolder } from "./signin";

const effort = (ids: string[], def: string) =>
  create(OptionDescriptorSchema, {
    id: "effort",
    role: "reasoning",
    type: OptionDescriptorType.SELECT,
    choices: ids.map((id) => create(OptionChoiceSchema, { id, label: id, isDefault: id === def })),
    currentValue: create(OptionValueSchema, { kind: { case: "stringValue", value: def } }),
  });
const claude = create(ProviderInstanceSchema, {
  instanceId: "claude",
  driver: "claude",
  displayName: "Claude Code",
  enabled: true,
  installed: true,
  authenticated: true,
  models: [
    create(ModelCatalogEntrySchema, { slug: "opus", name: "Claude Opus", shortName: "Opus", optionDescriptors: [effort(["low", "medium", "high", "max"], "high")] }),
    create(ModelCatalogEntrySchema, { slug: "sonnet", name: "Claude Sonnet", shortName: "Sonnet", isDefault: true, optionDescriptors: [effort(["low", "medium", "high"], "medium")] }),
    create(ModelCatalogEntrySchema, { slug: "haiku", name: "Claude Haiku", shortName: "Haiku" }),
  ],
});
const gemini = create(ProviderInstanceSchema, {
  instanceId: "gemini",
  driver: "acp",
  acpFlavor: "gemini",
  displayName: "Gemini CLI",
  enabled: true,
  installed: true,
  authenticated: false,
  models: [create(ModelCatalogEntrySchema, { slug: "gemini-3-pro", name: "Gemini 3 Pro", isDefault: true })],
});
const providers = [claude, gemini];
const sel = (model: string, level?: string) =>
  create(ModelSelectionSchema, { instanceId: "claude", model, options: level ? { effort: create(OptionValueSchema, { kind: { case: "stringValue", value: level } }) } : {} });

describe("the unified session composer", () => {
  it("reads and sets how hard the model thinks", () => {
    expect(reasoningOf(providers, sel("opus"))).toMatchObject({ id: "effort", value: "high" });
    expect(reasoningOf(providers, sel("opus", "low"))?.value).toBe("low");
    expect(reasoningOf(providers, sel("haiku"))).toBeUndefined();
    expect(reasoningOf(providers, withReasoning(sel("sonnet"), "effort", "high"))?.value).toBe("high");
  });

  it("keeps the thinking level on another model when it has it, including across level-less models via preferredEffort", () => {
    expect(reasoningOf(providers, selectModel(providers, sel("opus", "low"), "claude", "sonnet").sel)?.value).toBe("low");
    const r = selectModel(providers, sel("opus", "max"), "claude", "sonnet");
    expect(r.changed).toEqual({ from: "max", to: "medium" });
    expect(reasoningOf(providers, r.sel)?.value).toBe("medium");
    const toHaiku = selectModel(providers, sel("opus", "high"), "claude", "haiku");
    expect(toHaiku.changed).toBeUndefined();
    const backToSonnet = selectModel(providers, toHaiku.sel, "claude", "sonnet", "high");
    expect(reasoningOf(providers, backToSonnet.sel)?.value).toBe("high");
    expect(backToSonnet.changed).toBeUndefined();
    const unofferedPreferred = selectModel(providers, toHaiku.sel, "claude", "sonnet", "max");
    expect(reasoningOf(providers, unofferedPreferred.sel)?.value).toBe("medium");
    expect(unofferedPreferred.changed).toBeUndefined();
  });

  it("finds models across providers by name or provider", () => {
    expect(findModels(providers, "son").map((g) => [g.inst.instanceId, g.models.map((m) => m.slug)])).toEqual([["claude", ["sonnet"]]]);
    expect(findModels(providers, "gemini").map((g) => g.inst.instanceId)).toEqual(["gemini"]);
    expect(findModels(providers, " ")).toEqual([]);
  });

  it("says why a provider can't be chosen", () => {
    expect(providerUnusable(claude, [])).toBe("");
    expect(providerUnusable(gemini, [])).toBe("signedOut");
    expect(providerUnusable(gemini, ["claude"])).toBe("notForProject");
    expect(providerUnusable(gemini, ["gemini"])).toBe("signedOut");
    expect(providerUnusable(create(ProviderInstanceSchema, { instanceId: "codex", enabled: true }), [])).toBe("notInstalled");
  });

  it("keeps Her and coding agent providers separate in the model picker", () => {
    const her = create(ProviderInstanceSchema, { instanceId: "her", displayName: "Her", enabled: true, installed: true, authenticated: true });
    const all = [claude, her, gemini];
    expect(providersForRole(all, false).map((p) => p.instanceId)).toEqual(["claude", "gemini"]);
    expect(providersForRole(all, true).map((p) => p.instanceId)).toEqual(["her"]);
  });

  it("keeps the project on another machine when it has one of that name", () => {
    const projects = [
      create(ProjectSchema, { machineId: "a", projectId: "hermesh" }),
      create(ProjectSchema, { machineId: "b", projectId: "hermesh" }),
      create(ProjectSchema, { machineId: "b", projectId: "relay", agents: ["claude"] }),
      create(ProjectSchema, { machineId: "b", projectId: "web" }),
    ];
    expect(projectOnMachine(projects, "b", "hermesh")).toBe("hermesh");
    expect(projectOnMachine(projects, "b", "website", "relay")).toBe("relay");
    expect(projectOnMachine(projects, "c", "hermesh", "relay")).toBe("scratch");
    // Respects remembered scratch over fallback, uses fallback when remembered is unset, and skips projects disallowing asked agent.
    expect(projectOnMachine(projects, "b", "", "scratch", { fallback: "web" })).toBe("scratch");
    expect(projectOnMachine(projects, "b", "", undefined, { fallback: "web" })).toBe("web");
    expect(projectOnMachine(projects, "b", "", "relay", { fallback: "web", agentId: "codex" })).toBe("web");
  });

  it("names the grants a new project reaches without a signature", () => {
    const grant = (clientId: string, machineIds: string[], projectIds: string[], revoked = false) =>
      create(ClientSchema, { clientId, label: clientId, revoked, spec: create(GrantSpecSchema, { machineIds, projectIds }) });
    const clients = [grant("her", ["*"], ["*"]), grant("grok", ["devbox"], ["relay"]), grant("gpt", ["mac"], ["relay"]), grant("old", ["*"], ["*"], true)];
    expect(grantsReaching(clients, "devbox", "relay").map((g) => [g.client.clientId, g.all])).toEqual([["her", true], ["grok", false]]);
    expect(grantsReaching(clients, "devbox", "app").map((g) => g.client.clientId)).toEqual(["her"]);
  });

  it("never names a project after the temporary workspace", () => {
    expect(projectIdFromFolder("scratch", new Set(), true)).toBe("scratch-2");
  });

  it("picks a project's working copy from what was remembered for it, falling back to its setting", () => {
    const repoWorktree = create(ProjectSchema, { repo: true, workspace: Workspace.WORKTREE });
    const repoInPlace = create(ProjectSchema, { repo: true, workspace: Workspace.IN_PLACE });
    const plainFolder = create(ProjectSchema, { repo: false, workspace: Workspace.IN_PLACE });

    expect(projectWorktree(repoWorktree)).toBe(true);
    expect(projectWorktree(repoWorktree, false)).toBe(false);
    expect(projectWorktree(repoInPlace)).toBe(false);
    expect(projectWorktree(repoInPlace, true)).toBe(true);
    expect(projectWorktree(plainFolder, true)).toBe(false);
    expect(projectWorktree(undefined, true)).toBe(false);
  });

  it("finds active in-place sessions blocking branch switches while ignoring idle, held, worktree, or other-project sessions", () => {
    const sess = (
      sessionId: string,
      opts: {
        machineId?: string;
        projectId?: string;
        mode?: Workspace;
        status: SessionStatus;
        queueHeld?: boolean;
        activeRunId?: string;
        title?: string;
      },
    ) =>
      create(SessionSchema, {
        sessionId,
        machineId: opts.machineId ?? "nasdev",
        projectId: opts.projectId ?? "hermesh",
        title: opts.title ?? sessionId,
        status: opts.status,
        queueHeld: opts.queueHeld ?? false,
        activeRunId: opts.activeRunId ?? "",
        workspace: opts.mode ?? Workspace.IN_PLACE,
        workspaceStrategy: create(WorkspaceStrategySchema, { mode: opts.mode ?? Workspace.IN_PLACE }),
      });

    const nonBlocking = [
      sess("s_idle", { status: SessionStatus.IDLE }),
      sess("s_crashed", { status: SessionStatus.CRASHED }),
      sess("s_held", { status: SessionStatus.QUEUED, queueHeld: true, activeRunId: "" }),
      sess("s_wt_running", { mode: Workspace.WORKTREE, status: SessionStatus.RUNNING }),
      sess("s_other_proj", { projectId: "other", status: SessionStatus.RUNNING }),
      sess("s_other_mac", { machineId: "mac-2", status: SessionStatus.RUNNING }),
    ];
    expect(busyInPlaceSession(nonBlocking, "nasdev", "hermesh")).toBeUndefined();
    expect(busyInPlaceSession([sess("s_scratch", { projectId: "scratch", status: SessionStatus.RUNNING })], "nasdev", "scratch")).toBeUndefined();

    for (const active of [
      sess("s_run", { status: SessionStatus.RUNNING, title: "移动端选区定位偏移" }),
      sess("s_prep", { status: SessionStatus.PREPARING, title: "准备中" }),
      sess("s_wait", { status: SessionStatus.WAITING_INPUT, title: "待确认" }),
      sess("s_queued", { status: SessionStatus.QUEUED, title: "排队中" }),
      sess("s_held_running", { status: SessionStatus.QUEUED, queueHeld: true, activeRunId: "r_1", title: "仍在执行" }),
    ]) {
      expect(busyInPlaceSession([...nonBlocking, active], "nasdev", "hermesh")?.sessionId).toBe(active.sessionId);
    }
  });

  it("asks to confirm cross-provider switches only on sessions with history and not when reverting before sending", () => {
    const claudeSel = create(ModelSelectionSchema, { instanceId: "claude", model: "sonnet" });
    const claudeOpus = create(ModelSelectionSchema, { instanceId: "claude", model: "opus" });
    const codexSel = create(ModelSelectionSchema, { instanceId: "codex", model: "gpt-5.4" });
    const codexMini = create(ModelSelectionSchema, { instanceId: "codex", model: "gpt-5.4-mini" });
    const geminiSel = create(ModelSelectionSchema, { instanceId: "gemini", model: "gemini-3-pro" });

    // Brand-new or unstarted session: never prompts.
    expect(crossProviderSwitchFrom(null, claudeSel, codexSel)).toBeUndefined();
    const unstarted = create(SessionProjectionSchema, {
      session: create(SessionSchema, { sessionId: "s_0", agent: "claude", modelSelection: claudeSel }),
    });
    expect(crossProviderSwitchFrom(unstarted, claudeSel, codexSel)).toBeUndefined();

    // Active Claude session with 1 completed turn:
    const active = create(SessionProjectionSchema, {
      session: create(SessionSchema, {
        sessionId: "s_1",
        agent: "claude",
        activeProviderSessionId: "ps_claude",
        modelSelection: claudeSel,
        progress: create(SessionProgressSchema, { turnCount: 1 }),
      }),
      runs: [
        create(RunSchema, {
          runId: "r_1",
          ordinal: 1,
          status: RunStatus.COMPLETED,
          modelSelection: claudeSel,
        }),
      ],
    });
    // Same-provider model switch -> no confirmation.
    expect(crossProviderSwitchFrom(active, claudeSel, claudeOpus)).toBeUndefined();
    // Cross-provider switch -> confirms from "claude".
    expect(crossProviderSwitchFrom(active, claudeSel, codexSel)).toBe("claude");

    // User confirmed Codex, hasn't sent Turn 2 yet:
    // - picking another Codex model needs no 2nd confirmation;
    // - reverting back to still-bound Claude is lossless -> no confirmation;
    // - picking a 3rd provider (Gemini) confirms from bound "claude".
    expect(crossProviderSwitchFrom(active, codexSel, codexMini)).toBeUndefined();
    expect(crossProviderSwitchFrom(active, codexSel, claudeOpus)).toBeUndefined();
    expect(crossProviderSwitchFrom(active, codexSel, geminiSel)).toBe("claude");

    // Once Turn 2 actually runs on Codex, switching back to Claude DOES confirm from "codex".
    const afterCodexTurn = create(SessionProjectionSchema, {
      session: create(SessionSchema, {
        sessionId: "s_1",
        agent: "codex",
        activeProviderSessionId: "ps_codex",
        modelSelection: codexSel,
        progress: create(SessionProgressSchema, { turnCount: 2 }),
      }),
      runs: [
        ...active.runs,
        create(RunSchema, { runId: "r_2", ordinal: 2, status: RunStatus.COMPLETED, modelSelection: codexSel }),
      ],
    });
    expect(crossProviderSwitchFrom(afterCodexTurn, codexSel, claudeSel)).toBe("codex");
  });

  it("derives dynamic coding-agent presence from live providers or machine status with active provider first", () => {
    const cursor = create(ProviderInstanceSchema, { instanceId: "cursor", displayName: "Cursor", enabled: true, installed: true, authenticated: true });
    const deepseek = create(ProviderInstanceSchema, { instanceId: "deepseek", displayName: "DeepSeek", enabled: true, installed: true, authenticated: true });
    const her = create(ProviderInstanceSchema, { instanceId: "her", displayName: "Her", enabled: true, installed: true, authenticated: true });
    const notInstalled = create(ProviderInstanceSchema, { instanceId: "codex", displayName: "Codex", enabled: true, installed: false, authenticated: false });

    // Live providers loaded: excludes Her & not-installed, separates signed-out, canonical order with active first.
    const res = agentPresenceOf({
      providers: [deepseek, her, gemini, cursor, notInstalled, claude],
      providersKnown: true,
      activeProviderId: "cursor",
    });
    expect(res).toEqual({ ready: ["cursor", "claude", "deepseek"], signedOut: ["gemini"], known: true });

    // Only signed-out coding agents -> empty ready, signedOut populated.
    const signedOutOnly = agentPresenceOf({
      providers: [her, gemini],
      providersKnown: true,
    });
    expect(signedOutOnly).toEqual({ ready: [], signedOut: ["gemini"], known: true });

    // Fallback to machine.status.agents before ListProviders returns.
    const fromStatus = agentPresenceOf({
      providers: [],
      providersKnown: false,
      machineAgents: [
        create(AgentStatusSchema, { name: "kimi", available: true, loggedIn: true }),
        create(AgentStatusSchema, { name: "gemini", available: true, loggedIn: true }),
        create(AgentStatusSchema, { name: "claude", available: true, loggedIn: false }),
      ],
      activeProviderId: "kimi",
    });
    expect(fromStatus).toEqual({ ready: ["kimi", "gemini"], signedOut: ["claude"], known: true });

    // While all agents are still checking, known stays false so UI does not flash empty state.
    const checking = agentPresenceOf({
      providers: [],
      providersKnown: false,
      machineAgents: [create(AgentStatusSchema, { name: "claude", available: false, checking: true })],
    });
    expect(checking).toEqual({ ready: [], signedOut: [], known: false });
  });

  it("prefers a machine with ready coding agents on first open, while keeping any remembered machine even when offline or signed out", () => {
    const emptyMac = create(MachineSchema, {
      machineId: "m-local",
      local: true,
      online: true,
      status: create(MachineStatusSchema, {
        agents: [create(AgentStatusSchema, { name: "claude", available: false, checking: false })],
      }),
    });
    const remoteMini = create(MachineSchema, {
      machineId: "m-mini",
      local: false,
      online: true,
      status: create(MachineStatusSchema, {
        agents: [create(AgentStatusSchema, { name: "codex", available: true, loggedIn: true })],
      }),
    });
    const offlineSignedOut = create(MachineSchema, {
      machineId: "m-devbox",
      local: false,
      online: false,
      status: create(MachineStatusSchema, {
        agents: [create(AgentStatusSchema, { name: "claude", available: true, loggedIn: false, checking: false })],
      }),
    });
    const machines = [emptyMac, remoteMini, offlineSignedOut];

    // Fresh open (no remembered machine): skips empty local Mac and picks online remote machine with ready agents.
    expect(pickAgentMachine(machines, {})?.machineId).toBe("m-mini");
    // Once remembered, keeps the chosen machine (even empty, offline, or signed-out) until unpaired.
    expect(pickAgentMachine(machines, { lastMachineId: "m-local" })?.machineId).toBe("m-local");
    expect(pickAgentMachine(machines, { lastMachineId: "m-devbox" })?.machineId).toBe("m-devbox");
    expect(pickAgentMachine(machines, { lastMachineId: "m-removed" })?.machineId).toBe("m-mini");
    // Explicit machine request always wins.
    expect(pickAgentMachine(machines, { askedMachineId: "m-local", lastMachineId: "m-mini" })?.machineId).toBe("m-local");
    // Agent-grouped ＋ prefers preferredMachine when it runs that agent, else falls back to a machine where that agent is ready.
    const claudeLocal = create(MachineSchema, {
      machineId: "m-claude",
      local: true,
      online: true,
      status: create(MachineStatusSchema, {
        agents: [create(AgentStatusSchema, { name: "claude", available: true, loggedIn: true })],
      }),
    });
    expect(pickAgentMachine([claudeLocal, remoteMini], { preferredMachineId: "m-mini", askedAgentId: "codex", lastMachineId: "m-claude" })?.machineId).toBe("m-mini");
    expect(pickAgentMachine([claudeLocal, remoteMini], { preferredMachineId: "m-claude", askedAgentId: "codex", lastMachineId: "m-claude" })?.machineId).toBe("m-mini");

    // Cross-machine ready check & settled check.
    const emptyPresence = { ready: [], signedOut: [], known: true };
    expect(hasAnyReadyAgent(machines, "m-local", emptyPresence)).toBe(true);
    expect(allReachableAgentsKnown(machines, "m-local", emptyPresence)).toBe(true);

    const allEmpty = [emptyMac];
    expect(hasAnyReadyAgent(allEmpty, "m-local", emptyPresence)).toBe(false);
    expect(allReachableAgentsKnown(allEmpty, "m-local", emptyPresence)).toBe(true);
  });
});
