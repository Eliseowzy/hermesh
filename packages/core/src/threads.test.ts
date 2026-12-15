import { describe, expect, it } from "vitest";
import { create } from "@bufbuild/protobuf";
import { RuntimeMode } from "@hermesh/proto/identity";
import {
  BackgroundTaskKind,
  BackgroundTaskSchema,
  BackgroundTaskStatus,
  CheckpointSchema,
  InteractionMode,
  MessageProposalSchema,
  ModelCatalogEntrySchema,
  OptionChoiceSchema,
  OptionDescriptorSchema,
  OptionDescriptorType,
  OptionValueSchema,
  ProposalStatus,
  ProviderInstanceSchema,
  RunSchema,
  RunStatus,
  RuntimeRequestKind,
  RuntimeRequestSchema,
  RuntimeRequestStatus,
  SessionEventSchema,
  SessionProgressSchema,
  SessionProjectionSchema,
  SessionSchema,
  SessionStatus,
  TurnItemKind,
  TurnItemSchema,
} from "@hermesh/proto/session";
import {
  activeBackgroundTasksOf,
  applySessionEvent,
  backgroundTasksOf,
  clampRuntimeMode,
  composerPrimaryAction,
  cycleReasoningSelection,
  defaultModelSelectionFor,
  isRuntimeModeAllowed,
  mergeSessionProjectionPage,
  paginateSessionProjection,
  pendingRequestOf,
  queuedRunsOf,
  toggleInteractionMode,
} from "./threads";

describe("unified session domain helpers & event reducer", () => {
  it("clamps runtime modes monotonically against cryptographic grant ceiling", () => {
    expect(clampRuntimeMode(RuntimeMode.UNSPECIFIED, RuntimeMode.UNSPECIFIED)).toBe(RuntimeMode.AUTO);
    expect(clampRuntimeMode(RuntimeMode.FULL_ACCESS, RuntimeMode.AUTO_EDITS)).toBe(RuntimeMode.AUTO_EDITS);
    expect(clampRuntimeMode(RuntimeMode.SUPERVISED, RuntimeMode.AUTO)).toBe(RuntimeMode.SUPERVISED);
    expect(isRuntimeModeAllowed(RuntimeMode.FULL_ACCESS, RuntimeMode.AUTO)).toBe(false);
    expect(isRuntimeModeAllowed(RuntimeMode.AUTO_EDITS, RuntimeMode.AUTO)).toBe(true);
  });

  it("derives adaptive composer primary actions across online, offline, steer, and stop states", () => {
    const idle = create(SessionSchema, { sessionId: "s1", status: SessionStatus.IDLE });
    const running = create(SessionSchema, { sessionId: "s1", status: SessionStatus.RUNNING });
    const waiting = create(SessionSchema, { sessionId: "s1", status: SessionStatus.WAITING_INPUT });

    expect(composerPrimaryAction(undefined, false, true, true)).toBe("queue_offline");
    expect(composerPrimaryAction(undefined, true, true, true)).toBe("start");
    expect(composerPrimaryAction(idle, true, true, true)).toBe("send");
    expect(composerPrimaryAction(running, true, false, true)).toBe("stop");
    expect(composerPrimaryAction(running, true, true, true)).toBe("steer");
    expect(composerPrimaryAction(running, true, true, false)).toBe("queue");
    expect(composerPrimaryAction(waiting, true, true, true)).toBe("send");
  });

  it("builds default selection and cycles reasoning effort descriptors", () => {
    const inst = create(ProviderInstanceSchema, {
      instanceId: "codex",
      driver: "codex",
      enabled: true,
      installed: true,
      models: [
        create(ModelCatalogEntrySchema, {
          slug: "gpt-5.4",
          name: "GPT-5.4",
          isDefault: true,
          optionDescriptors: [
            create(OptionDescriptorSchema, {
              id: "reasoningEffort",
              role: "reasoning",
              type: OptionDescriptorType.SELECT,
              currentValue: create(OptionValueSchema, { kind: { case: "stringValue", value: "medium" } }),
              choices: [
                create(OptionChoiceSchema, { id: "low", label: "Low" }),
                create(OptionChoiceSchema, { id: "medium", label: "Medium", isDefault: true }),
                create(OptionChoiceSchema, { id: "xhigh", label: "Extra High" }),
              ],
            }),
          ],
        }),
      ],
    });
    const sel0 = defaultModelSelectionFor(inst);
    expect(sel0.model).toBe("gpt-5.4");
    expect(sel0.options.reasoningEffort?.kind.value).toBe("medium");

    const sel1 = cycleReasoningSelection([inst], sel0);
    expect(sel1.options.reasoningEffort?.kind.value).toBe("xhigh");
    const sel2 = cycleReasoningSelection([inst], sel1);
    expect(sel2.options.reasoningEffort?.kind.value).toBe("low");
    expect(toggleInteractionMode(InteractionMode.CODE)).toBe(InteractionMode.PLAN);
  });

  it("reduces streaming item updates, pending requests, queued runs, and checkpoint rollbacks", () => {
    let proj = create(SessionProjectionSchema, {
      session: create(SessionSchema, { sessionId: "s_1", status: SessionStatus.RUNNING }),
      runs: [
        create(RunSchema, { runId: "r1", ordinal: 1, status: RunStatus.COMPLETED }),
        create(RunSchema, { runId: "r2", ordinal: 2, status: RunStatus.COMPLETED }),
        create(RunSchema, { runId: "q2", status: RunStatus.QUEUED, queueOrder: 2000 }),
        create(RunSchema, { runId: "q1", status: RunStatus.QUEUED, queueOrder: 1000 }),
      ],
      items: [
        create(TurnItemSchema, { itemId: "i1", runId: "r1", seq: 1n, kind: TurnItemKind.ASSISTANT_MESSAGE, text: "Step 1" }),
        create(TurnItemSchema, { itemId: "i2", runId: "r2", seq: 2n, kind: TurnItemKind.ASSISTANT_MESSAGE, text: "Step 2" }),
      ],
    });

    expect(queuedRunsOf(proj).map((r) => r.runId)).toEqual(["q1", "q2"]);
    // A queued run whose message is in the conversation (kept on this device for an offline machine) is its bubble.
    const kept = create(SessionProjectionSchema, {
      ...proj,
      items: [...proj.items, create(TurnItemSchema, { itemId: "u", runId: "q1", seq: 3n, kind: TurnItemKind.USER_MESSAGE, text: "hi" })],
    });
    expect(queuedRunsOf(kept).map((r) => r.runId)).toEqual(["q2"]);

    const req = create(RuntimeRequestSchema, {
      requestId: "req_1",
      sessionId: "s_1",
      runId: "r2",
      kind: RuntimeRequestKind.TOOL_APPROVAL,
      status: RuntimeRequestStatus.PENDING,
    });
    proj = applySessionEvent(
      proj,
      create(SessionEventSchema, {
        sessionId: "s_1",
        seq: 5n,
        type: "request.created",
        session: create(SessionSchema, { sessionId: "s_1", status: SessionStatus.WAITING_INPUT, pendingRequestId: "req_1" }),
        request: req,
      }),
    );
    expect(pendingRequestOf(proj)?.requestId).toBe("req_1");

    // If session.pendingRequestId is cleared even while a stale PENDING request remains in proj.requests,
    // pendingRequestOf must not resurface the stale card.
    const cleared = applySessionEvent(
      proj,
      create(SessionEventSchema, {
        sessionId: "s_1",
        seq: 6n,
        type: "run.interrupted",
        session: create(SessionSchema, { sessionId: "s_1", status: SessionStatus.IDLE, pendingRequestId: "" }),
      }),
    );
    expect(pendingRequestOf(cleared)).toBeUndefined();

    // A message that waits for the owner shows until it is sent; a declined one, until its author has seen it.
    const waiting = create(MessageProposalSchema, { proposalId: "p1", status: ProposalStatus.PENDING, text: "hi" });
    let withProposal = applySessionEvent(proj, create(SessionEventSchema, { sessionId: "s_1", seq: 7n, type: "proposal.updated", proposal: waiting }));
    expect(withProposal.proposals.map((p) => p.proposalId)).toEqual(["p1"]);
    withProposal = applySessionEvent(withProposal, create(SessionEventSchema, { sessionId: "s_1", seq: 8n, type: "proposal.updated", proposal: { ...waiting, status: ProposalStatus.DECLINED } }));
    expect(withProposal.proposals).toHaveLength(1);
    withProposal = applySessionEvent(withProposal, create(SessionEventSchema, { sessionId: "s_1", seq: 9n, type: "proposal.updated", proposal: { ...waiting, status: ProposalStatus.DECLINED, acknowledged: true } }));
    expect(withProposal.proposals).toHaveLength(0);
    expect(applySessionEvent(withProposal, create(SessionEventSchema, { sessionId: "s_1", seq: 10n, type: "item.updated" })).proposals).toHaveLength(0);

    proj = applySessionEvent(
      proj,
      create(SessionEventSchema, {
        sessionId: "s_1",
        seq: 6n,
        type: "session.rolled_back",
        session: create(SessionSchema, { sessionId: "s_1", status: SessionStatus.IDLE }),
        checkpoint: create(CheckpointSchema, { checkpointId: "cp_1", runOrdinal: 1 }),
      }),
    );
    expect(proj.items.map((i) => i.itemId)).toEqual(["i1"]);
    expect(proj.requests).toHaveLength(0);
    expect(pendingRequestOf(proj)).toBeUndefined();
    expect(queuedRunsOf(proj).map((r) => r.runId)).toEqual(["q1", "q2"]);

    const bumped = create(SessionProjectionSchema, {
      session: create(SessionSchema, {
        sessionId: "s_1",
        progress: create(SessionProgressSchema, { lastEventSeq: 20n }),
      }),
      runs: [],
      items: [],
    });
    const caughtUp = applySessionEvent(
      bumped,
      create(SessionEventSchema, {
        sessionId: "s_1",
        seq: 12n,
        type: "item.updated",
        item: create(TurnItemSchema, { itemId: "i_late", runId: "r1", seq: 11n, kind: TurnItemKind.ASSISTANT_MESSAGE, text: "Recovered" }),
      }),
    );
    expect(caughtUp.session?.progress?.lastEventSeq).toBe(20n);
    expect(caughtUp.items.map((i) => i.text)).toEqual(["Recovered"]);

    // Background task updates fold cleanly, sort awaited before daemons, and prune on rollback.
    let withBg = applySessionEvent(
      caughtUp,
      create(SessionEventSchema, {
        sessionId: "s_1",
        seq: 21n,
        type: "background_task.updated",
        backgroundTask: create(BackgroundTaskSchema, {
          taskId: "bg_daemon",
          runId: "r2",
          kind: BackgroundTaskKind.DAEMON,
          status: BackgroundTaskStatus.RUNNING,
          awaited: false,
        }),
      }),
    );
    withBg = applySessionEvent(
      withBg,
      create(SessionEventSchema, {
        sessionId: "s_1",
        seq: 22n,
        type: "background_task.updated",
        backgroundTask: create(BackgroundTaskSchema, {
          taskId: "bg_cmd",
          runId: "r1",
          kind: BackgroundTaskKind.COMMAND,
          status: BackgroundTaskStatus.RUNNING,
          awaited: true,
        }),
      }),
    );
    expect(activeBackgroundTasksOf(withBg).map((t) => t.taskId)).toEqual(["bg_cmd", "bg_daemon"]);
    expect(backgroundTasksOf(withBg).map((t) => t.taskId)).toEqual(["bg_cmd", "bg_daemon"]);

    // Scratch / non-Git rollback event with synthetic empty checkpointId prunes runs without polluting checkpoints[].
    const nonGitRolledBack = applySessionEvent(
      create(SessionProjectionSchema, {
        session: create(SessionSchema, { sessionId: "s_scratch", status: SessionStatus.IDLE }),
        runs: [
          create(RunSchema, { runId: "r1", ordinal: 1, status: RunStatus.COMPLETED }),
          create(RunSchema, { runId: "r2", ordinal: 2, status: RunStatus.COMPLETED }),
        ],
        items: [
          create(TurnItemSchema, { itemId: "u1", runId: "r1", seq: 1n, kind: TurnItemKind.USER_MESSAGE, text: "one" }),
          create(TurnItemSchema, { itemId: "u2", runId: "r2", seq: 2n, kind: TurnItemKind.USER_MESSAGE, text: "two" }),
        ],
      }),
      create(SessionEventSchema, {
        sessionId: "s_scratch",
        seq: 3n,
        type: "session.rolled_back",
        checkpoint: create(CheckpointSchema, { checkpointId: "", runOrdinal: 1 }),
      }),
    );
    expect(nonGitRolledBack.items.map((i) => i.itemId)).toEqual(["u1"]);
    expect(nonGitRolledBack.checkpoints).toHaveLength(0);
  });

  it("paginates tail and earlier pages on run boundaries, merges contiguously, and preserves hasEarlierItems across live events", () => {
    const runs = [];
    const items = [];
    let seq = 0n;
    for (let turn = 1; turn <= 10; turn++) {
      const runId = `run_${turn}`;
      runs.push(create(RunSchema, { runId, ordinal: turn, status: RunStatus.COMPLETED }));
      for (let k = 0; k < 4; k++) {
        seq += 1n;
        items.push(
          create(TurnItemSchema, {
            itemId: `${runId}_${k}`,
            runId,
            seq,
            kind: k === 0 ? TurnItemKind.USER_MESSAGE : k === 3 ? TurnItemKind.ASSISTANT_MESSAGE : TurnItemKind.TOOL_CALL,
            status: "completed",
            text: `Turn ${turn} part ${k}`,
          }),
        );
      }
    }
    const full = create(SessionProjectionSchema, {
      session: create(SessionSchema, {
        sessionId: "s_paged",
        status: SessionStatus.IDLE,
        progress: create(SessionProgressSchema, { lastEventSeq: seq }),
      }),
      runs,
      items,
    });

    // 1. Tail pagination snaps to complete run boundaries and sets hasEarlierItems.
    const { projection: tail, hasEarlier } = paginateSessionProjection(full, 10);
    expect(hasEarlier).toBe(true);
    expect(tail.hasEarlierItems).toBe(true);
    expect(tail.items).toHaveLength(12);
    expect(tail.items[0]?.seq).toBe(29n);
    expect(tail.items.at(-1)?.seq).toBe(40n);

    // 2. Live incremental events preserve hasEarlierItems until rolled back to ordinal 0.
    const afterLive = applySessionEvent(
      tail,
      create(SessionEventSchema, {
        sessionId: "s_paged",
        seq: 41n,
        type: "item.updated",
        item: create(TurnItemSchema, {
          itemId: "run_11_0",
          runId: "run_11",
          seq: 41n,
          kind: TurnItemKind.USER_MESSAGE,
          status: "completed",
          text: "Turn 11",
        }),
      }),
    );
    expect(afterLive.hasEarlierItems).toBe(true);
    expect(afterLive.items.at(-1)?.seq).toBe(41n);

    // 3. Upward pagination merges contiguously all the way to seq 1n with zero holes.
    let current = tail;
    while (current.hasEarlierItems) {
      const cursor = current.items[0]!.seq;
      const { projection: older } = paginateSessionProjection(full, 10, cursor);
      current = mergeSessionProjectionPage(current, older, cursor).projection;
    }
    expect(current.items).toHaveLength(40);
    expect(current.items.map((x) => x.seq)).toEqual(Array.from({ length: 40 }, (_, i) => BigInt(i + 1)));

    // 4. Disjoint tail replaces stale cached prefix cleanly instead of leaving a middle hole.
    const stale = create(SessionProjectionSchema, {
      ...full,
      items: full.items.slice(0, 8),
      hasEarlierItems: false,
    });
    const disjoint = mergeSessionProjectionPage(stale, tail, 0n);
    expect(disjoint.replacedDisjointTail).toBe(true);
    expect(disjoint.projection.hasEarlierItems).toBe(true);
    expect(disjoint.projection.items.map((x) => x.seq)).toEqual(Array.from({ length: 12 }, (_, i) => BigInt(29 + i)));
  });
});
