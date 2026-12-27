import { create } from "@bufbuild/protobuf";
import { Workspace } from "@hermesh/proto/identity";
import type { AgentStatus } from "@hermesh/proto/machine";
import {
  ActorKind,
  ApprovalDecision,
  AnswerSchema,
  BackgroundTaskKind,
  ErrorEventSchema,
  FailureKind,
  FailureSchema,
  QuestionItemSchema,
  QuestionOptionSchema,
  QuestionResolution,
  QuestionResolvedSchema,
  QuestionSchema,
  RunStatus,
  RuntimeRequestKind,
  RuntimeRequestStatus,
  SessionStatus,
  ToolCallSchema,
  ToolResultSchema,
  TurnCompletedSchema,
  TurnItemKind,
  WorkspaceAction,
  type Actor,
  type AttachmentRef,
  type EnvironmentMigrationInfo,
  type MessageQuote,
  type ErrorEvent,
  type Failure,
  type ModelSelection,
  type ProviderInstance,
  type Question,
  type QuestionItem,
  type QuestionResolved,
  type Run,
  type RuntimeRequest,
  type Session,
  type SessionProjection,
  type ToolCall,
  type ToolResult,
  type TurnCompleted,
  type TurnItem,
  type WorkspaceStep,
} from "@hermesh/proto/session";
import { codingAgentTitle } from "./agents";
import { t } from "./i18n";
import { modelTitle } from "./machines";
import { dateOf } from "./sessions";
import { elapsedSeconds } from "./text";
import { activeBackgroundItemIdsOf, activeBackgroundTasksOf } from "./threads";

// A unified session's conversation as the window shows it: its messages, tool
// calls, settled questions, inter-agent mail, time lines before turns, and
// run interruptions/failures.

/** Semantic sender kind mapped from proto ActorKind so UI layers don't depend on protobuf numeric enums. */
export type TranscriptActorKind = "owner" | "her" | "external_agent" | "subagent" | "system" | "person";

function transcriptActorKind(k: ActorKind | undefined): TranscriptActorKind | undefined {
  switch (k) {
    case ActorKind.OWNER:
      return "owner";
    case ActorKind.HER:
      return "her";
    case ActorKind.EXTERNAL_AGENT:
      return "external_agent";
    case ActorKind.SUBAGENT:
      return "subagent";
    case ActorKind.SYSTEM:
      return "system";
    case ActorKind.PERSON:
      return "person";
    case ActorKind.UNSPECIFIED:
    case undefined:
      return undefined;
  }
}

/** One row of the conversation. */
export type TranscriptItem =
  /** asker: who asked for the turn (a client id, "owner", or ""). wakeReason: when woken by a background task. */
  | { kind: "turn"; seq: bigint; turn: number; at: Date | undefined; asker: string; wakeReason?: string; actorKind?: TranscriptActorKind; actorLabel?: string }
  /**
   * asker: who asked for its turn (a client id, or "owner"; "" when the machine didn't say). person: the name of the
   * person a session is shared with who wrote it, and approved when its owner sent it for them
   * (docs/collaboration-collaborator.md §3.4). actorKind/actorLabel keep the machine's Actor metadata so shared
   * sessions and disconnected grants don't lose who sent a turn.
   */
  | { kind: "user"; seq: bigint; text: string; at: Date | undefined; asker: string; attachments?: AttachmentRef[]; runId?: string; turn?: number; quotes?: MessageQuote[]; itemId?: string; person?: string; approved?: boolean; actorKind?: TranscriptActorKind; actorLabel?: string }
  /** runId: the turn it belongs to, whose files its links open as that turn left them (docs/session-files.md §6.2). */
  | { kind: "agent"; seq: bigint; text: string; at: Date | undefined; runId?: string; itemId?: string }
  | { kind: "tool"; seq: bigint; call: ToolCall; result: ToolResult | undefined; resultSeq?: bigint; running: boolean }
  | { kind: "question"; seq: bigint; question: Question; resolution: QuestionResolved | undefined }
  | { kind: "turnEnd"; seq: bigint; end: TurnCompleted; actorKind?: TranscriptActorKind; actorId?: string; actorLabel?: string }
  | { kind: "error"; seq: bigint; error: ErrorEvent }
  | { kind: "message"; seq: bigint; direction: "in" | "out"; name: string; address: string; text: string; delivered: string }
  /** A note from the machine the conversation shows (e.g. "forked_copy" or "context_compacted"). */
  | { kind: "notice"; seq: bigint; code: string }
  /** A model or provider switch recorded between turns (`MODEL_SWITCH` or cross-provider `HANDOFF`). */
  | ModelSwitchRow
  /** Where the session works, set up by its first turn: a worktree made, a branch switched to, or the folder kept. */
  | WorkspaceRow
  /** Quiet single-line divider recording an environment migration. */
  | MigrationRow;

/** Quiet divider emitted when a session is migrated between environments. */
export type MigrationRow = { kind: "migration"; seq: bigint; itemId: string; info: EnvironmentMigrationInfo };

/** A model switch between records, showing the previous and target model selections. */
export type ModelSwitchRow = { kind: "modelSwitch"; seq: bigint; from: ModelSelection; to: ModelSelection; at: Date | undefined };

function normModelSlug(m: string): string {
  const s = m.trim();
  return s === "default" ? "" : s;
}

function isModelSwitchItem(it: TurnItem): boolean {
  if (it.kind !== TurnItemKind.MODEL_SWITCH && it.kind !== TurnItemKind.HANDOFF) return false;
  const from = it.fromSelection;
  const to = it.toSelection;
  if (!from || !to) return false;
  if (from.instanceId === "" && to.instanceId === "" && normModelSlug(from.model) === "" && normModelSlug(to.model) === "") return false;
  return from.instanceId !== to.instanceId || normModelSlug(from.model) !== normModelSlug(to.model);
}

/** Human-readable endpoint label for one side of a model switch divider. */
export function switchEndpointLabel(
  sel: ModelSelection,
  crossProvider: boolean,
  opts?: { providers?: readonly ProviderInstance[]; agents?: readonly AgentStatus[] },
): string {
  const inst = opts?.providers?.find((p) => p.instanceId === sel.instanceId);
  const agentName = inst?.displayName || codingAgentTitle(sel.instanceId);
  const slug = normModelSlug(sel.model);
  if (slug === "") return agentName;
  const fromCatalog = inst?.models.find((m) => m.slug === slug);
  const mName = fromCatalog
    ? fromCatalog.shortName || fromCatalog.name || slug
    : modelTitle(slug, opts?.agents?.find((a) => a.name === sel.instanceId)?.models);
  return crossProvider && agentName !== "" ? `${agentName} · ${mName}` : mName;
}

/** A session's first turn setting its folder up (a WORKSPACE item), as its row shows it. failure: why, as the machine said. */
export type WorkspaceRow = { kind: "workspace"; seq: bigint; state: "running" | "done" | "failed"; step: WorkspaceStep; failure: string };

/** Its words, then the part in code: "New branch from main" `hermesh/s_…`, "Switching to branch" `feature/login`. */
export function workspaceTitle(row: WorkspaceRow): { text: string; code: string } {
  const { baseRef: base, branch, action, members } = row.step;
  const st = row.state;
  // A project group's: a worktree in each repository on one branch, or each in place (docs/project-groups.md §3.5).
  if (members.length > 0 && st !== "failed") {
    if (action === WorkspaceAction.KEEP) return { text: t("workspace.groupKept", { count: members.length }), code: "" };
    if (action === WorkspaceAction.CREATE) return { text: t(st === "running" ? "workspace.groupCreating" : "workspace.groupCreated", { count: members.length }), code: st === "running" ? "" : branch };
  }
  switch (action) {
    case WorkspaceAction.FETCH:
      return { text: t(st === "running" ? "workspace.fetching" : "workspace.fetchFailed"), code: base };
    case WorkspaceAction.CREATE:
      if (st === "running") return { text: t("workspace.creating"), code: base };
      if (st === "done") return { text: t("workspace.created", { base }), code: branch };
      return { text: t("workspace.createFailed"), code: "" };
    case WorkspaceAction.SWITCH:
      return { text: t(st === "running" ? "workspace.switching" : st === "done" ? "workspace.switched" : "workspace.switchFailed"), code: branch };
    default:
      return { text: t("workspace.kept"), code: branch };
  }
}

/** Its details, opened: how, the branch, its base, the folder; or why it failed. */
export function workspaceDetails(row: WorkspaceRow): { label: string; value: string }[] {
  // Stopped while it was under way: no failure of its own.
  if (row.state === "failed") return [{ label: t("workspace.why"), value: row.failure || t("workspace.stopped") }];
  const s = row.step;
  const worktree = s.mode === Workspace.WORKTREE;
  const out = [{ label: t("workspace.where"), value: t(worktree ? "workspace.worktree" : "workspace.inPlace") }];
  if (s.branch) {
    const was = s.action === WorkspaceAction.SWITCH && s.previousBranch;
    out.push({ label: t("workspace.branch"), value: was ? t("workspace.was", { branch: s.branch, previous: s.previousBranch }) : s.branch });
  }
  if (s.members.length > 0) {
    // Each repository: its folder, where its worktree starts (or the branch it is on), and when it had no such branch.
    for (const m of s.members) {
      const value = worktree ? t("workspace.memberFrom", { folder: m.mount, base: m.baseRef }) : t("workspace.memberOn", { folder: m.mount, branch: m.baseRef });
      out.push({ label: m.projectId, value: m.baseFellBack && s.baseRef ? `${value} · ${t("workspace.memberFellBack", { asked: s.baseRef })}` : value });
    }
  } else if (worktree && s.baseRef) out.push({ label: t("workspace.from"), value: s.baseRef });
  if (s.path) out.push({ label: t("workspace.folder"), value: s.path });
  return out;
}

/** The run whose first turn could not set its folder up: its row says so, so the run's own error is not a row too (the session's failure card still says what to do). */
export function workspaceFailedRun(proj: SessionProjection | null | undefined): string | undefined {
  return proj?.items.findLast((it) => it.kind === TurnItemKind.WORKSPACE && it.status === "failed")?.runId;
}

export type FailedWorkspaceSwitch = {
  currentBranch: string;
  targetBranch: string;
  busy?: boolean;
};

const busyWorkspaceSwitchRE = /\bis (?:working|waiting for input) in\b/i;

/** If the latest (or given) run failed while switching an in_place folder's branch, return its current and target branches. */
export function failedWorkspaceSwitch(
  proj: SessionProjection | null | undefined,
  runId?: string,
): FailedWorkspaceSwitch | undefined {
  if (!proj) return undefined;
  const targetRunId = runId ?? proj.runs.findLast(
    (r) => r.status !== RunStatus.QUEUED && r.status !== RunStatus.ROLLED_BACK && r.status !== RunStatus.CANCELLED,
  )?.runId;
  const it = proj.items.findLast(
    (x) => x.kind === TurnItemKind.WORKSPACE && x.status === "failed" && (!targetRunId || x.runId === targetRunId),
  );
  if (!it?.workspace || it.workspace.action !== WorkspaceAction.SWITCH || !it.workspace.previousBranch) {
    return undefined;
  }
  const msg = it.failure?.message || it.text || "";
  const out: FailedWorkspaceSwitch = { currentBranch: it.workspace.previousBranch, targetBranch: it.workspace.branch };
  if (busyWorkspaceSwitchRE.test(msg)) out.busy = true;
  return out;
}

/** Localized headline, advice hint, and primary action label for a failed in_place branch switch. */
export function workspaceSwitchFailureCopy(sw: FailedWorkspaceSwitch): { headline: string; hint: string; stayLabel: string } {
  return {
    headline: t("workspace.switchFailedHeadline", { target: sw.targetBranch }),
    hint: sw.busy
      ? t("workspace.switchBusyHint", { current: sw.currentBranch })
      : t("workspace.switchFailedHint", { current: sw.currentBranch }),
    stayLabel: sw.busy ? "" : t("workspace.stayOnBranch", { branch: sw.currentBranch }),
  };
}

const itemSeq = (it: TurnItem) => it.seq * 4n;

/** Who an actor is, as a session's created_by and a turn's asker say it: "owner" for the owner (or none told), else its client id. */
export function actorClientId(a: Actor | undefined): string {
  return !a || a.kind === ActorKind.OWNER ? "owner" : a.id;
}

function toolKind(name: string): string {
  if (name.startsWith("mcp__") || name === "message_send") return "mcp";
  switch (name) {
    case "Read":
    case "NotebookRead":
    case "read_file":
    case "view":
      return "read";
    case "Grep":
    case "Glob":
    case "LS":
    case "search":
      return "search";
    case "Edit":
    case "MultiEdit":
    case "Write":
    case "WriteFile":
    case "NotebookEdit":
    case "apply_patch":
      return "edit";
    case "Bash":
    case "BashOutput":
    case "KillShell":
    case "shell":
      return "shell";
    case "WebFetch":
    case "WebSearch":
      return "network";
    default:
      return "other";
  }
}

function isRunActive(run: Run | undefined): boolean {
  if (!run) return true;
  return (
    run.status === RunStatus.PREPARING ||
    run.status === RunStatus.RUNNING ||
    run.status === RunStatus.WAITING_REQUEST
  );
}

function toolItem(it: TurnItem, run: Run | undefined, activeBgItems: ReadonlySet<string>): TranscriptItem {
  const seq = itemSeq(it);
  const callId = it.itemId;
  if (it.kind === TurnItemKind.FILE_CHANGE) {
    return {
      kind: "tool",
      seq,
      call: create(ToolCallSchema, {
        callId,
        kind: "edit",
        name: "Edit",
        summary: it.filePath,
        input: it.input,
        inputTruncated: it.inputTruncated,
        inputBlobSha256: it.inputBlobSha256,
        inputSize: it.inputSize,
      }),
      result: create(ToolResultSchema, {
        callId,
        summary: it.diff,
        truncated: it.outputTruncated,
        size: it.outputSize,
        blobSha256: it.outputBlobSha256,
      }),
      running: false,
    };
  }
  const shell = it.kind === TurnItemKind.COMMAND_EXECUTION;
  const name = it.toolName || (shell ? "Bash" : "");
  const running = it.status === "running" && (isRunActive(run) || activeBgItems.has(it.itemId));
  return {
    kind: "tool",
    seq,
    call: create(ToolCallSchema, {
      callId,
      kind: shell ? "shell" : toolKind(name),
      name,
      summary: shell ? it.command : it.filePath,
      input: it.input,
      inputTruncated: it.inputTruncated,
      inputBlobSha256: it.inputBlobSha256,
      inputSize: it.inputSize,
    }),
    result: running && it.output === ""
      ? undefined
      : create(ToolResultSchema, {
          callId,
          summary: it.output,
          isError: !running && (it.status === "failed" || it.exitCode !== 0),
          truncated: it.outputTruncated,
          preview: running,
          size: it.outputSize,
          blobSha256: it.outputBlobSha256,
        }),
    running,
  };
}

function actorIdString(run: Run | undefined): string {
  if (!run?.author) return "";
  return run.author.kind === ActorKind.OWNER ? "owner" : run.author.id;
}

function isRedundantQuestionToolCall(it: TurnItem): boolean {
  if (it.kind !== TurnItemKind.TOOL_CALL || it.status === "failed" || it.exitCode !== 0) return false;
  let norm = it.toolName.trim().toLowerCase();
  if (norm.startsWith("run ")) norm = norm.slice(4).trim();
  return norm === "ask_question" || norm === "askuserquestion" || norm === "request_user_input";
}

function settledResolutionOf(req: RuntimeRequest): QuestionResolved {
  const by = req.resolvedBy && req.resolvedBy.kind !== ActorKind.UNSPECIFIED ? actorClientId(req.resolvedBy) : "";
  let resolution = req.questionResolution;
  if (resolution === QuestionResolution.UNSPECIFIED) {
    if (req.status === RuntimeRequestStatus.EXPIRED) resolution = QuestionResolution.TIMED_OUT;
    else if (req.status === RuntimeRequestStatus.DISMISSED) resolution = QuestionResolution.CANCELLED;
    else resolution = req.resolvedDecision === ApprovalDecision.DECLINE ? QuestionResolution.DECLINED : QuestionResolution.ANSWERED;
  }
  const orderedIds = (req.userInput?.questions ?? []).map((q) => q.id);
  const seen = new Set<string>();
  const answers = [];
  if (resolution === QuestionResolution.ANSWERED) {
    for (const qid of orderedIds) {
      const a = req.resolvedAnswers[qid];
      if (a) {
        seen.add(qid);
        answers.push(create(AnswerSchema, { itemId: qid, selected: a.selectedOptions, text: a.customText }));
      }
    }
    for (const [itemId, a] of Object.entries(req.resolvedAnswers)) {
      if (!seen.has(itemId)) {
        answers.push(create(AnswerSchema, { itemId, selected: a.selectedOptions, text: a.customText }));
      }
    }
  }
  return create(QuestionResolvedSchema, {
    questionId: req.requestId,
    resolution,
    by,
    answers,
  });
}

/**
 * sessionTranscript converts a unified SessionProjection into conversation rows.
 */
export function sessionTranscript(proj: SessionProjection | null | undefined): TranscriptItem[] {
  if (!proj) return [];
  const runs = new Map(proj.runs.map((r) => [r.runId, r]));
  const reqs = new Map(proj.requests.map((r) => [r.requestId, r]));
  const questionRuns = new Set<string>();
  for (const r of proj.requests) {
    if (r.kind === RuntimeRequestKind.USER_INPUT && r.runId) questionRuns.add(r.runId);
  }
  for (const it of proj.items) {
    if (it.kind === TurnItemKind.RUNTIME_REQUEST && reqs.get(it.requestId)?.kind === RuntimeRequestKind.USER_INPUT && it.runId) {
      questionRuns.add(it.runId);
    }
  }
  const activeBgItems = activeBackgroundItemIdsOf(proj);
  const setupFailed = workspaceFailedRun(proj);
  const seenUserRuns = new Set<string>();
  const out: TranscriptItem[] = [];
  const items = proj.items.filter((it) => {
    const r = runs.get(it.runId);
    if (r?.status === RunStatus.CANCELLED) return false;
    if (r?.status === RunStatus.QUEUED && it.kind === TurnItemKind.MESSAGE_RECEIVED) return false;
    return true;
  });
  items.forEach((it, i) => {
    const run = runs.get(it.runId);
    const seq = itemSeq(it);
    if (run && items[i - 1]?.runId !== it.runId) {
      const wakeReason = run.author?.kind === ActorKind.SYSTEM && run.wakeReason ? run.wakeReason : undefined;
      const turnActorKind = transcriptActorKind(run.author?.kind);
      out.push({
        kind: "turn",
        seq: seq - 2n,
        turn: run.ordinal,
        at: dateOf(run.startedAt) ?? dateOf(run.createdAt) ?? dateOf(it.createdAt),
        asker: actorIdString(run),
        ...(turnActorKind ? { actorKind: turnActorKind } : {}),
        ...(run.author?.label ? { actorLabel: run.author.label } : {}),
        ...(wakeReason ? { wakeReason } : {}),
      });
    }
    const at = dateOf(it.createdAt);
    switch (it.kind) {
      case TurnItemKind.USER_MESSAGE: {
        const isRootTurnPrompt = Boolean(
          run &&
            run.ordinal > 0 &&
            !seenUserRuns.has(run.runId) &&
            it.status !== "steered" &&
            it.status !== "promoted_to_steer",
        );
        if (isRootTurnPrompt && run) seenUserRuns.add(run.runId);
        const actor = it.actor ?? run?.author;
        const kind = transcriptActorKind(actor?.kind);
        out.push({
          kind: "user",
          seq,
          text: it.text,
          at,
          asker: it.actor ? actorClientId(it.actor) : run ? actorClientId(run.author) : "",
          attachments: it.attachments,
          itemId: it.itemId,
          ...(actor?.kind === ActorKind.PERSON && { person: actor.label }),
          ...(kind ? { actorKind: kind } : {}),
          ...(actor?.label ? { actorLabel: actor.label } : {}),
          ...((it.actor ? it.approvedBy : run?.approvedBy) && { approved: true }),
          ...(it.quotes.length > 0 && { quotes: it.quotes }),
          ...(isRootTurnPrompt && run ? { runId: run.runId, turn: run.ordinal } : {}),
        });
        break;
      }
      case TurnItemKind.ASSISTANT_MESSAGE:
        out.push({ kind: "agent", seq, text: it.text, at, runId: it.runId, itemId: it.itemId });
        break;
      case TurnItemKind.PROPOSED_PLAN:
        out.push({ kind: "agent", seq, text: formatProposedPlan(it.planTitle, it.text), at, runId: it.runId });
        break;
      case TurnItemKind.TOOL_CALL:
        if (isMetaProgressToolItem(it) || (questionRuns.has(it.runId) && isRedundantQuestionToolCall(it))) break;
        out.push(toolItem(it, run, activeBgItems));
        break;
      case TurnItemKind.COMMAND_EXECUTION:
      case TurnItemKind.FILE_CHANGE:
        out.push(toolItem(it, run, activeBgItems));
        break;
      case TurnItemKind.RUNTIME_REQUEST: {
        const req = reqs.get(it.requestId);
        if (req && req.kind === RuntimeRequestKind.USER_INPUT && req.status !== RuntimeRequestStatus.PENDING) {
          out.push({
            kind: "question",
            seq,
            question: sessionQuestion(req),
            resolution: settledResolutionOf(req),
          });
        }
        break;
      }
      case TurnItemKind.MESSAGE_RECEIVED: {
        const startedOwnTurn = Boolean(
          run &&
            run.ordinal > 0 &&
            !seenUserRuns.has(run.runId) &&
            it.mailDelivered === "queued",
        );
        if (run && run.ordinal > 0 && !seenUserRuns.has(run.runId)) {
          seenUserRuns.add(run.runId);
        }
        out.push({
          kind: "message",
          seq,
          direction: "in",
          name: it.mailName,
          address: it.mailAddress,
          text: it.text,
          delivered: startedOwnTurn ? "turn" : it.mailDelivered,
        });
        break;
      }
      case TurnItemKind.MESSAGE_SENT:
        out.push({
          kind: "message",
          seq,
          direction: "out",
          name: it.mailName,
          address: it.mailAddress,
          text: it.text,
          delivered: "",
        });
        break;
      case TurnItemKind.MODEL_SWITCH:
      case TurnItemKind.HANDOFF:
        if (isModelSwitchItem(it)) {
          out.push({ kind: "modelSwitch", seq, from: it.fromSelection!, to: it.toSelection!, at });
        }
        break;
      case TurnItemKind.WORKSPACE:
        if (it.workspace) {
          const state = it.status === "completed" ? "done" : it.status === "running" ? "running" : "failed";
          out.push({ kind: "workspace", seq, state, step: it.workspace, failure: it.failure?.message || it.text });
        }
        break;
      case TurnItemKind.SYSTEM_NOTICE:
        if (it.code === "forked_copy" || it.code === "context_compacted") out.push({ kind: "notice", seq, code: it.code });
        break;
      case TurnItemKind.ENVIRONMENT_MIGRATION:
        if (it.migration) {
          out.push({ kind: "migration", seq, itemId: it.itemId, info: it.migration });
        }
        break;
      case TurnItemKind.ERROR:
        if (it.runId === setupFailed) break;
        out.push({
          kind: "error",
          seq,
          error: create(ErrorEventSchema, { message: it.text, failure: it.failure ?? runFailure(it.text) }),
        });
        break;
    }
    if (run?.status === RunStatus.INTERRUPTED && items[i + 1]?.runId !== it.runId) {
      const actor = run.interruptedBy;
      const actorKind = transcriptActorKind(actor?.kind);
      const message =
        run.failure?.message ||
        run.errorMessage ||
        (actorKind === "owner" ? "interrupted by owner" : actor?.id ? `interrupted by ${actor.id}` : "");
      out.push({
        kind: "turnEnd",
        seq: seq + 1n,
        end: create(TurnCompletedSchema, {
          turn: run.ordinal,
          isError: true,
          failure: create(FailureSchema, { kind: FailureKind.INTERRUPTED, message }),
        }),
        ...(actorKind ? { actorKind } : {}),
        ...(actor?.id ? { actorId: actor.id } : {}),
        ...(actor?.label ? { actorLabel: actor.label } : {}),
      });
    }
  });
  return out;
}

function formatProposedPlan(title: string, text: string): string {
  if (!title || text.trimStart().startsWith("#")) return text;
  return `### ${title}\n\n${text}`;
}

const runFailure = (message: string): Failure => create(FailureSchema, { kind: FailureKind.UNSPECIFIED, message });

export function sessionFailure(s: Session | undefined): Failure | undefined {
  if (!s) return undefined;
  if (s.progress?.lastFailure && s.progress.lastFailure.kind !== FailureKind.INTERRUPTED) {
    return s.progress.lastFailure;
  }
  if (s.error !== "") return runFailure(s.error);
  return undefined;
}

/** What the session's active run does now: runs a tool, thinks, writes its reply, waits quietly on the model, or works. */
export type SessionWork = "tool" | "thinking" | "replying" | "waiting" | "working";

export function sessionWork(proj: SessionProjection | null | undefined): SessionWork {
  const run = proj?.session?.activeRunId;
  if (!proj || !run) return "working";
  const now = proj.items.filter((it) => it.runId === run);
  const bgItemIds = activeBackgroundItemIdsOf(proj);
  const tools = [TurnItemKind.TOOL_CALL, TurnItemKind.COMMAND_EXECUTION, TurnItemKind.FILE_CHANGE];
  if (now.some((it) => it.status === "running" && !bgItemIds.has(it.itemId) && tools.includes(it.kind) && !isMetaProgressToolItem(it))) {
    return "tool";
  }
  if (now.some((it) => it.kind === TurnItemKind.REASONING && it.streaming)) return "thinking";
  if (now.some((it) => it.kind === TurnItemKind.ASSISTANT_MESSAGE && it.streaming)) return "replying";
  if (now.some((it) => it.status === "running" && bgItemIds.has(it.itemId) && tools.includes(it.kind))) return "tool";
  if (proj.session?.status === SessionStatus.RUNNING && proj.session.progress?.quietSince) return "waiting";
  return "working";
}

/** Sub-phase when `sessionWork(proj)` is `"waiting"`, disambiguating first-token wait, post-tool analysis, and post-reasoning content/tool-call generation. */
export type SessionWaitKind = "first_response" | "analyzing_results" | "generating_content";

export function sessionWaitKind(proj: SessionProjection | null | undefined): SessionWaitKind {
  const run = proj?.session?.activeRunId;
  if (!proj || !run) return "first_response";
  for (let i = proj.items.length - 1; i >= 0; i--) {
    const it = proj.items[i]!;
    if (it.runId !== run) continue;
    switch (it.kind) {
      case TurnItemKind.REASONING:
      case TurnItemKind.ASSISTANT_MESSAGE:
      case TurnItemKind.PROPOSED_PLAN:
        return "generating_content";
      case TurnItemKind.TOOL_CALL:
      case TurnItemKind.COMMAND_EXECUTION:
      case TurnItemKind.FILE_CHANGE:
      case TurnItemKind.TODO_LIST:
      case TurnItemKind.RUNTIME_REQUEST:
      case TurnItemKind.MESSAGE_SENT:
        return "analyzing_results";
      default:
        continue;
    }
  }
  const activeRun = proj.runs.find((r) => r.runId === run);
  if (activeRun?.author?.kind === ActorKind.SYSTEM) return "analyzing_results";
  return "first_response";
}

/** Live chain-of-thought text while the active run is thinking; undefined once thinking ends or when withheld. */
export function liveReasoningText(proj: SessionProjection | null | undefined): string | undefined {
  if (!proj || proj.session?.status !== SessionStatus.RUNNING) return undefined;
  const run = proj.session.activeRunId;
  if (!run || sessionWork(proj) !== "thinking") return undefined;
  for (let i = proj.items.length - 1; i >= 0; i--) {
    const it = proj.items[i]!;
    if (it.runId === run && it.kind === TurnItemKind.REASONING && it.streaming) {
      const text = it.text.trim();
      return text !== "" ? text : undefined;
    }
  }
  return undefined;
}

export type TodoStepStatus = "pending" | "in_progress" | "completed" | "skipped" | "failed";

export interface TodoStepView {
  text: string;
  status: TodoStepStatus;
}

export function normalizeTodoStepStatus(raw: string): TodoStepStatus {
  switch (raw.trim().toLowerCase()) {
    case "completed":
    case "complete":
    case "done":
      return "completed";
    case "in_progress":
    case "inprogress":
    case "active":
    case "running":
      return "in_progress";
    case "skipped":
    case "cancelled":
    case "canceled":
      return "skipped";
    case "failed":
    case "error":
      return "failed";
    default:
      return "pending";
  }
}

/** Run IDs belonging to the current turn and any consecutive system continuation wakes from background tasks. */
function currentTurnChainRunIds(proj: SessionProjection): Set<string> {
  const out = new Set<string>();
  const activeId = proj.session?.activeRunId ?? "";
  let idx = activeId !== "" ? proj.runs.findIndex((r) => r.runId === activeId) : -1;
  if (idx < 0) {
    for (let i = proj.runs.length - 1; i >= 0; i--) {
      const st = proj.runs[i].status;
      if (st !== RunStatus.QUEUED && st !== RunStatus.ROLLED_BACK) {
        idx = i;
        break;
      }
    }
  }
  if (idx < 0) {
    if (activeId !== "") out.add(activeId);
    return out;
  }
  while (idx >= 0) {
    const r = proj.runs[idx];
    out.add(r.runId);
    if (r.author?.kind !== ActorKind.SYSTEM) break;
    idx--;
  }
  return out;
}

function isSessionChecklistLive(proj: SessionProjection): boolean {
  const s = proj.session;
  if (!s) return false;
  if (
    s.status === SessionStatus.PREPARING ||
    s.status === SessionStatus.RUNNING ||
    s.status === SessionStatus.WAITING_INPUT
  ) {
    return true;
  }
  if (s.status === SessionStatus.IDLE) {
    return s.activeBackgroundCount > 0 || activeBackgroundTasksOf(proj).some((t) => t.awaited);
  }
  return false;
}

function normalizeMetaProgressToolName(rawName: string): string {
  let norm = rawName.trim().toLowerCase();
  for (const pfx of ["run ", "call ", "tool: ", "tool "]) {
    if (norm.startsWith(pfx)) {
      norm = norm.slice(pfx.length).trim();
      break;
    }
  }
  const dbl = norm.lastIndexOf("__");
  const slash = norm.lastIndexOf("/");
  const dot = norm.lastIndexOf(".");
  if (dbl >= 0) norm = norm.slice(dbl + 2);
  else if (slash >= 0) norm = norm.slice(slash + 1);
  else if (dot >= 0) norm = norm.slice(dot + 1);

  for (const sfx of ["update_focus", "update_steps", "todowrite", "todo_write", "update_plan"]) {
    if (norm === sfx || (norm.startsWith("mcp_") && norm.endsWith(`_${sfx}`))) return sfx;
  }
  if (["todoread", "taskcreate", "taskupdate", "tasklist", "taskget"].includes(norm)) return norm;
  return "";
}

function isMetaProgressToolItem(it: TurnItem): boolean {
  return it.kind === TurnItemKind.TOOL_CALL && it.command === "" && normalizeMetaProgressToolName(it.toolName) !== "";
}

function reduceChainProgress(proj: SessionProjection, chain: Set<string>): { steps: TodoStepView[]; focus: string } {
  let steps: TodoStepView[] = [];
  let focus = "";
  for (const it of proj.items) {
    if (!chain.has(it.runId)) continue;
    if (it.kind === TurnItemKind.TODO_LIST) {
      if (it.todoSteps.length > 0) {
        const parsed: TodoStepView[] = [];
        for (const s of it.todoSteps) {
          const text = s.text.trim();
          if (text) parsed.push({ text, status: normalizeTodoStepStatus(s.status) });
        }
        steps = parsed;
        const allSettled = parsed.length > 0 && parsed.every((s) => s.status === "completed" || s.status === "skipped");
        focus = allSettled ? "" : it.text.trim();
      } else {
        focus = it.text.trim();
      }
      continue;
    }
    if (it.kind !== TurnItemKind.TOOL_CALL || it.command !== "") continue;
    const meta = normalizeMetaProgressToolName(it.toolName);
    if (!meta || !it.input) continue;
    try {
      const obj = JSON.parse(it.input) as Record<string, unknown>;
      if (meta === "update_focus") {
        if (typeof obj.focus === "string" && obj.focus.trim()) focus = obj.focus.trim();
        continue;
      }
      const rawList = Array.isArray(obj.steps)
        ? obj.steps
        : Array.isArray(obj.todos)
          ? obj.todos
          : Array.isArray(obj.plan)
            ? obj.plan
            : Array.isArray(obj.items)
              ? obj.items
              : null;
      if (!rawList) continue;
      let nextFocus = typeof obj.focus === "string" ? obj.focus.trim() : typeof obj.explanation === "string" ? obj.explanation.trim() : "";
      const parsed: TodoStepView[] = [];
      for (const entry of rawList) {
        if (!entry || typeof entry !== "object") continue;
        const rec = entry as Record<string, unknown>;
        const rawText = [rec.title, rec.content, rec.step, rec.text].find((v) => typeof v === "string" && v.trim() !== "") as string | undefined;
        if (!rawText) continue;
        const status = normalizeTodoStepStatus(typeof rec.status === "string" ? rec.status : "");
        parsed.push({ text: rawText.trim(), status });
        if (!nextFocus && status === "in_progress" && typeof rec.activeForm === "string" && rec.activeForm.trim()) {
          nextFocus = rec.activeForm.trim();
        }
      }
      steps = parsed;
      const allSettled = parsed.length > 0 && parsed.every((s) => s.status === "completed" || s.status === "skipped");
      focus = allSettled ? "" : nextFocus;
    } catch {
      // Ignore malformed legacy tool input.
    }
  }
  return { steps, focus };
}

/**
 * Steps for the inline live checklist at the foot of the conversation while the session is working.
 * Automatically returns [] once the turn settles or all steps are completed/skipped.
 */
export function activeTodoSteps(proj: SessionProjection | null | undefined): TodoStepView[] {
  if (!proj || !isSessionChecklistLive(proj)) return [];
  const chain = currentTurnChainRunIds(proj);
  if (chain.size === 0) return [];
  const { steps } = reduceChainProgress(proj, chain);
  if (steps.length === 0 || steps.every((s) => s.status === "completed" || s.status === "skipped")) {
    return [];
  }
  return steps;
}

/** Where a step sits on the rail that steps running together share. */
export type TodoRailPosition = "first" | "middle" | "last";

export type IndexedTodoStep = TodoStepView & { index: number; rail?: TodoRailPosition };

export type TodoSpineWindow = {
  total: number;
  stepNumber: number;
  hasFailed: boolean;
  all: IndexedTodoStep[];
  active: IndexedTodoStep[];
  subFocus?: string;
};

/**
 * Computes the inline editorial spine view over an active checklist:
 * - Shows all steps in order without folding so completed progress stays visible.
 * - Highlights active (`in_progress` / `failed`, or fallback first `pending`) step(s).
 * - Puts two or more neighbouring `in_progress` steps on one rail: they run together.
 * - Deduplicates `workText` when it repeats an active step's title verbatim.
 */
export function windowTodoSteps(steps: readonly TodoStepView[], workText?: string): TodoSpineWindow | undefined {
  if (steps.length === 0) return undefined;
  const all: IndexedTodoStep[] = steps.map((s, index) => ({ index, text: s.text, status: s.status }));
  for (let i = 0; i < all.length; ) {
    let j = i;
    while (j < all.length && all[j]!.status === "in_progress") j++;
    if (j - i >= 2) for (let k = i; k < j; k++) all[k]!.rail = k === i ? "first" : k === j - 1 ? "last" : "middle";
    i = Math.max(j, i + 1);
  }
  let active = all.filter((s) => s.status === "in_progress" || s.status === "failed");
  if (active.length === 0) {
    const fallback = all.find((s) => s.status === "pending") ?? all[all.length - 1]!;
    active = [fallback];
  }
  const firstActive = active[0]!.index;
  const w = workText?.trim() ?? "";
  const subFocus = w && !active.some((a) => a.text.trim() === w) ? w : undefined;

  return {
    total: all.length,
    stepNumber: firstActive + 1,
    hasFailed: all.some((s) => s.status === "failed"),
    all,
    active,
    subFocus,
  };
}

/**
 * Native live focus phrase for the bottom working line when the model is not actively streaming
 * thoughts or reply prose; undefined falls back to the localized generic work label.
 */
export function sessionFocusText(proj: SessionProjection | null | undefined): string | undefined {
  const s = proj?.session;
  if (!proj || !s || s.status !== SessionStatus.RUNNING || !s.activeRunId) return undefined;
  const work = sessionWork(proj);
  if (work === "thinking" || work === "replying") return undefined;

  const chain = currentTurnChainRunIds(proj);
  const { focus: explicitFocus } = reduceChainProgress(proj, chain);
  const curTool = s.progress?.currentTool?.trim() ?? "";

  if (work === "waiting") {
    return curTool && curTool !== explicitFocus ? curTool : undefined;
  }

  const bgItemIds = activeBackgroundItemIdsOf(proj);

  const fgRunningTool = proj.items.findLast(
    (it) =>
      it.runId === s.activeRunId &&
      it.status === "running" &&
      !bgItemIds.has(it.itemId) &&
      (it.kind === TurnItemKind.COMMAND_EXECUTION || (it.kind === TurnItemKind.TOOL_CALL && !isMetaProgressToolItem(it))) &&
      it.text.trim() !== "",
  );
  if (fgRunningTool) return fgRunningTool.text.trim();

  const awaitedBgs = activeBackgroundTasksOf(proj).filter((bt) => bt.awaited && bt.kind !== BackgroundTaskKind.DAEMON);
  if (awaitedBgs.length > 0) {
    const latest = awaitedBgs[awaitedBgs.length - 1]!;
    const lbl = latest.title.trim() || latest.command.trim();
    if (lbl) return awaitedBgs.length > 1 ? `${lbl} (+${awaitedBgs.length - 1})` : lbl;
  }

  if (work === "working" && curTool && curTool !== explicitFocus) return curTool;
  if (explicitFocus) return explicitFocus;
  if (work === "working" && curTool) return curTool;

  const inProgressStep = activeTodoSteps(proj).find((st) => st.status === "in_progress");
  return inProgressStep?.text;
}

export type TransientRetryKind = "network" | "rate_limit" | "server" | "generic";

export interface TransientRetryInfo {
  kind: TransientRetryKind;
  attempt?: number;
}

const TRANSIENT_RETRY_RE =
  /\b(retrying|retry in|reconnecting|overloaded|no capacity|at capacity|over capacity|capacity exceeded|high traffic|server busy|service busy|rate[ _]limit|too many requests|429|503|529|temporarily unavailable|service is currently unavailable)\b/i;
const ATTEMPT_NUM_RE = /\battempt\s+(\d+)\b/i;
const RECONNECT_NUM_RE = /\breconnecting\.*\s*(\d+)\s*\/\s*\d+/i;
const OF_TOTAL_NUM_RE = /\((\d+)\s+of\s+\d+\)/i;

/**
 * Classifies a raw transient stderr/log retry hint into a structured cause + attempt number
 * so Desktop and iOS can render concise, locale-aware status copy instead of raw log lines.
 */
export function parseTransientRetry(text: string | null | undefined): TransientRetryInfo | null {
  const s = text?.trim() ?? "";
  if (!s || !TRANSIENT_RETRY_RE.test(s)) return null;

  let attempt: number | undefined;
  const mAttempt = ATTEMPT_NUM_RE.exec(s) ?? RECONNECT_NUM_RE.exec(s) ?? OF_TOTAL_NUM_RE.exec(s);
  if (mAttempt?.[1]) {
    const n = Number.parseInt(mAttempt[1], 10);
    if (Number.isFinite(n) && n > 0) attempt = n;
  }

  const lower = s.toLowerCase();
  let kind: TransientRetryKind = "generic";
  if (
    /\b(500|502|503|504|529)\b|overloaded|no capacity|at capacity|over capacity|capacity exceeded|high traffic|server busy|service busy|unavailable|bad gateway|gateway timeout|server error/.test(
      lower,
    )
  ) {
    kind = "server";
  } else if (/\b429\b|rate[ _]limit|too many requests|quota|resource[ _]exhausted/.test(lower)) {
    kind = "rate_limit";
  } else if (
    /\beof\b|connection|disconnect|reconnecting|reset|refused|timeout|timed out|network|tls|dns|stream|sending request|fetch failed|socket|post\s+"?https?:/.test(
      lower,
    )
  ) {
    kind = "network";
  }

  return attempt !== undefined ? { kind, attempt } : { kind };
}

export const STEP_WAIT_TURN_GAP_MS = 15_000;
export const STEP_WAIT_MIN_SECONDS = 30;

/**
 * Returns the current step's quiet wait duration (in seconds) when a multi-step turn has
 * already spent >=15s on earlier work and the current step itself has waited >=30s, so the UI
 * can disambiguate single-step waiting from cumulative turn elapsed time.
 */
export function shouldShowStepWait(
  turnSince: Date | undefined,
  quietSince: Date | undefined,
  now: Date,
): number | undefined {
  if (!quietSince) return undefined;
  if (turnSince && quietSince.getTime() - turnSince.getTime() < STEP_WAIT_TURN_GAP_MS) {
    return undefined;
  }
  const secs = elapsedSeconds(quietSince, now);
  return secs >= STEP_WAIT_MIN_SECONDS ? secs : undefined;
}

export function sessionLiveReplies(proj: SessionProjection | null | undefined): Set<bigint> {
  return new Set((proj?.items ?? []).filter((it) => it.kind === TurnItemKind.ASSISTANT_MESSAGE && it.streaming).map(itemSeq));
}

export function sessionQuestion(req: RuntimeRequest): Question {
  return create(QuestionSchema, {
    questionId: req.requestId,
    askedAt: req.createdAt,
    expiresAt: req.expiresAt,
    items: (req.userInput?.questions ?? []).map((q) =>
      create(QuestionItemSchema, {
        id: q.id,
        header: q.header,
        text: q.text,
        options: q.options.map((o) => create(QuestionOptionSchema, { id: o.id, label: o.label, description: o.description })),
        multiSelect: q.multiSelect,
        allowOther: q.allowOther,
        optional: q.optional,
        secret: q.secret,
      }),
    ),
  });
}

/** The turn was stopped on purpose (by the owner or the agent), not by a failure. */
export function isInterruption(f: Failure | undefined): boolean {
  return f?.kind === FailureKind.INTERRUPTED;
}

/** Who stopped an interrupted turn, as the machine recorded it: "owner" or an agent's client id. */
export function interrupter(f: Failure | undefined): string | undefined {
  if (!isInterruption(f)) return undefined;
  for (const prefix of ["interrupted by ", "steered by "]) {
    if (f!.message.startsWith(prefix)) return f!.message.slice(prefix.length);
  }
  return undefined;
}

export type InterrupterAttribution = { kind: "you" } | { kind: "named"; name: string } | { kind: "unknown" };

/** Resolves who interrupted a turn, preferring structured `Run.interruptedBy` Actor metadata over legacy failure strings. */
export function interruptAttribution(opts: {
  failure: Failure | undefined;
  actorKind?: TranscriptActorKind;
  actorId?: string;
  actorLabel?: string;
  myOwnerId?: string;
  sharedOwnerName?: string;
  clientName?: (id: string) => string | undefined;
  personName?: (id: string, label: string) => string | undefined;
}): InterrupterAttribution {
  const by = opts.actorKind === "owner" ? "owner" : (opts.actorId || interrupter(opts.failure));
  if (opts.actorKind === "owner" || (!opts.actorKind && by === "owner")) {
    if (opts.sharedOwnerName !== undefined) {
      const owner = opts.sharedOwnerName.trim() || opts.actorLabel?.trim() || "";
      return owner ? { kind: "named", name: owner } : { kind: "unknown" };
    }
    return { kind: "you" };
  }
  if (by && opts.myOwnerId && by === opts.myOwnerId) {
    return { kind: "you" };
  }
  if (opts.actorKind === "her") {
    return { kind: "named", name: opts.actorLabel?.trim() || "Her" };
  }
  if (by) {
    const cName = opts.clientName?.(by)?.trim();
    if (cName) return { kind: "named", name: cName };
  }
  if (opts.actorKind === "external_agent" && opts.actorLabel?.trim()) {
    return { kind: "named", name: opts.actorLabel.trim() };
  }
  const label = opts.actorLabel?.trim() ?? "";
  const pName = (by ? opts.personName?.(by, label)?.trim() : undefined) || label;
  if (pName) return { kind: "named", name: pName };
  return { kind: "unknown" };
}

const recPrefixRe = /^\s*(?:\(Recommended\)|（推荐）)\s*/i;
const genericQuestionTextRe = /^the agent has (?:a|\d+) questions?\.?$/i;

export type ParsedOptionLabel = { recommended: boolean; text: string };

export function parseOptionLabel(label: string): ParsedOptionLabel {
  const m = recPrefixRe.exec(label);
  return m ? { recommended: true, text: label.slice(m[0].length) } : { recommended: false, text: label };
}

export type SettledQuestionStatus = "answered" | "skipped" | "declined" | "timedOut" | "withdrawn";

export type SettledQuestionRow = {
  prompt: string;
  choices: ParsedOptionLabel[];
  status: SettledQuestionStatus;
  statusText: string;
};

function settledItemPrompt(it: Pick<QuestionItem, "header" | "text">): string {
  const header = it.header.trim();
  const text = it.text.trim();
  if (header && (!text || genericQuestionTextRe.test(text))) return header;
  if (header && header !== text) return `${header} · ${text}`;
  return text || header;
}

export function settledQuestionRows(
  question: Question,
  r: QuestionResolved,
  name: (by: string) => string = (by) => by,
): SettledQuestionRow[] {
  const you = r.by === "" || r.by === "owner";
  const items = question.items;
  if (r.resolution !== QuestionResolution.ANSWERED) {
    let status: SettledQuestionStatus = "withdrawn";
    let note = t("resolution.withdrawn");
    if (r.resolution === QuestionResolution.DECLINED) {
      status = "declined";
      note = you ? t("resolution.declinedByYou") : t("resolution.declinedBy", { name: name(r.by) });
    } else if (r.resolution === QuestionResolution.TIMED_OUT) {
      status = "timedOut";
      note = t("resolution.timedOut");
    }
    const prompts = items.map(settledItemPrompt).filter(Boolean);
    if (prompts.length === 0) return [{ prompt: "", choices: [], status, statusText: note }];
    return prompts.map((prompt, idx) => ({
      prompt,
      choices: [],
      status,
      statusText: idx === prompts.length - 1 ? note : "",
    }));
  }

  if (items.length === 0) {
    const choices = r.answers.flatMap((a) => [
      ...a.selected.map(parseOptionLabel),
      ...(a.text.trim() === "" ? [] : [{ recommended: false, text: a.text.trim() }]),
    ]);
    return [{ prompt: "", choices, status: choices.length === 0 ? "skipped" : "answered", statusText: choices.length === 0 ? t("resolution.skipped") : "" }];
  }

  return items.map((it) => {
    const prompt = settledItemPrompt(it);
    const matched = r.answers.find((a) => a.itemId === it.id) ?? (items.length === 1 && r.answers.length === 1 && r.answers[0]!.itemId === "" ? r.answers[0] : undefined);
    const choices: ParsedOptionLabel[] = (matched?.selected ?? []).map(parseOptionLabel);
    const custom = (matched?.text ?? "").trim();
    if (custom !== "") choices.push({ recommended: false, text: custom });
    if (choices.length === 0) {
      return { prompt, choices: [], status: "skipped", statusText: t("resolution.skipped") };
    }
    return { prompt, choices, status: "answered", statusText: "" };
  });
}

/**
 * How a question was settled. name: who answered, by the id the machine
 * recorded (the owner is "You").
 */
export function resolutionTitle(r: QuestionResolved, name: (by: string) => string = (by) => by): string {
  const you = r.by === "owner";
  switch (r.resolution) {
    case QuestionResolution.ANSWERED: {
      const answers = r.answers
        .map((x) => [...x.selected.map((s) => parseOptionLabel(s).text), ...(x.text.trim() === "" ? [] : [x.text.trim()])].join(", "))
        .filter(Boolean)
        .join(t("resolution.separator"));
      return you ? t("resolution.answeredByYou", { answers }) : t("resolution.answeredBy", { name: name(r.by), answers });
    }
    case QuestionResolution.DECLINED:
      return you ? t("resolution.declinedByYou") : t("resolution.declinedBy", { name: name(r.by) });
    case QuestionResolution.TIMED_OUT:
      return t("resolution.timedOut");
    default:
      return t("resolution.withdrawn");
  }
}
