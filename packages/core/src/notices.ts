import { create } from "@bufbuild/protobuf";
import { PairingKind } from "@hermesh/proto/identity";
import type { Machine, PairingDetails } from "@hermesh/proto/local";
import { HerLatestKind, type HerLatest } from "@hermesh/proto/machine";
import { FailureSchema, RuntimeRequestKind, SessionStatus, type RuntimeRequest, type Session } from "@hermesh/proto/session";
import { t } from "./i18n";
import { dateOf, displayTitle, herChildren, herParentOf, isActive, isFailed, pendingQuestion } from "./sessions";
import { failureAdvice, failureTitle } from "./text";
import { isInterruption } from "./transcript";

// What a session's change reaches the owner as: a new session, a question,
// a failure, a finished turn. Kept apart from the notification center so it can be checked.

/**
 * Strips leading/trailing blank lines and raw Markdown chrome so notification
 * banners never render blank leading lines or raw markup tokens.
 */
export function noticeExcerpt(raw: string, maxChars = 240): string {
  const cleaned = raw
    .replace(/\x00/g, "")
    .replace(/\r\n/g, "\n")
    .replace(/^\s*```[^\n]*\n?/gm, "")
    .replace(/^\s*#{1,6}\s+/gm, "")
    .replace(/^\s*>\s?/gm, "")
    .replace(/!\[([^\]]*)\]\([^)]+\)/g, "$1")
    .replace(/\[([^\]]+)\]\([^)]+\)/g, "$1")
    .replace(/(\*\*|__)([^*_\n]+)(\*\*|__)/g, "$2")
    .replace(/`([^`\n]+)`/g, "$1")
    .split("\n")
    .map((line) => line.replace(/[ \t]+$/g, ""))
    .join("\n")
    .replace(/\n[ \t]*\n+/g, "\n")
    .trim();
  if (!cleaned) return "";
  const runes = Array.from(cleaned);
  if (runes.length <= maxChars) return cleaned;
  return runes.slice(0, maxChars).join("").trimEnd() + "…";
}

/**
 * A notice's progress in about two banner lines: the excerpt on one line, cut
 * at units half-width characters (a CJK or other full-width character counts two).
 */
export function noticeBrief(raw: string, units = 80): string {
  const line = noticeExcerpt(raw, Infinity).replace(/\s*\n\s*/g, " ");
  let width = 0;
  let out = "";
  for (const ch of line) {
    width += (ch.codePointAt(0) ?? 0) >= 0x2e80 ? 2 : 1;
    if (width > units) return out.trimEnd() + "…";
    out += ch;
  }
  return line;
}

/** A finished turn's body: the reply in brief, then what the owner sent for that turn. */
export function turnDoneBody(result: string, prompt: string): string {
  const said = noticeBrief(prompt, 34);
  return [noticeBrief(result), said && t("notice.youSaid", { text: said })].filter(Boolean).join("\n");
}

/** A session as it was at the last look. */
export interface NoticeSnapshot {
  status: SessionStatus;
  turns: number;
  question: string;
  failed: boolean;
  /** The people whose messages wait for the owner (docs/collaboration-collaborator.md §3.5). */
  proposers?: string[];
}

export function noticeSnapshot(s: Session): NoticeSnapshot {
  return {
    status: s.status,
    turns: s.progress?.turnCount ?? 0,
    question: pendingQuestion(s)?.questionId || s.pendingRequestId,
    failed: isFailed(s),
    proposers: s.pendingProposalAuthors,
  };
}

/** Each session's snapshot by its id; the first of a repeated id wins. */
export function noticeSnapshots(sessions: Session[]): Map<string, NoticeSnapshot> {
  const out = new Map<string, NoticeSnapshot>();
  for (const s of sessions) if (!out.has(s.sessionId)) out.set(s.sessionId, noticeSnapshot(s));
  return out;
}

export type NoticeKind = "started" | "question" | "failed" | "turnDone";

export interface NoticeItem {
  kind: NoticeKind;
  sessionId: string;
  title: string;
  subtitle: string;
  body: string;
  agent: string;
  fromHer?: boolean;
  pendingRequestId?: string;
}

function sessionAgentId(s: Session): string {
  return s.agent || s.modelSelection?.instanceId || "";
}

/** Formats a pending non-question runtime request (tool approval, plan review, secret input). */
export function requestNotice(subtitle: string, req?: RuntimeRequest): { title: string; subtitle: string; body: string } {
  if (!req) {
    return { title: t("notice.requestTitle"), subtitle, body: t("notice.requestBody") };
  }
  switch (req.kind) {
    case RuntimeRequestKind.TOOL_APPROVAL: {
      const ap = req.approval;
      const cmd = noticeExcerpt(ap?.command ?? "");
      if (cmd) {
        return { title: t("notice.requestCommandTitle"), subtitle, body: cmd };
      }
      const detail = noticeExcerpt(ap?.targetPath || ap?.toolName || ap?.reason || "");
      return {
        title: t("notice.requestToolTitle"),
        subtitle,
        body: detail || t("notice.requestBody"),
      };
    }
    case RuntimeRequestKind.PLAN_REVIEW: {
      const pr = req.planReview;
      const detail = noticeExcerpt(pr?.title?.trim() || pr?.markdown || "");
      return {
        title: t("notice.requestPlanTitle"),
        subtitle,
        body: detail || t("notice.requestBody"),
      };
    }
    case RuntimeRequestKind.SECRET_INPUT: {
      const si = req.secretInput;
      const detail = noticeExcerpt(si?.label?.trim() || si?.reason || "");
      return {
        title: t("notice.requestSecretTitle"),
        subtitle,
        body: detail || t("notice.requestBody"),
      };
    }
    default:
      return { title: t("notice.requestTitle"), subtitle, body: t("notice.requestBody") };
  }
}

/**
 * The notices since the last look (previous: each session as it was).
 * A session seen for the first time tells about a question, and is new
 * when it was created at or after since (the first look: the sessions from
 * before, or of a machine coming back, are no news).
 */
export function noticeDiff(
  previous: ReadonlyMap<string, NoticeSnapshot>,
  sessions: Session[],
  grant: (s: Session) => string,
  since?: Date,
): NoticeItem[] {
  const out: NoticeItem[] = [];
  const kids = herChildren(sessions);
  for (const s of sessions) {
    const before = previous.get(s.sessionId);
    const created = dateOf(s.createdAt);
    const newlyCreated = !before && since && created && created >= since;
    const agentId = sessionAgentId(s);
    const titleText = displayTitle(s);
    // New work from an agent; the owner knows of a session they started themself.
    if (newlyCreated && s.createdBy !== "owner") {
      const by = grant(s);
      const fromHer = s.createdBy === "her" || Boolean(herParentOf(s)) || by === "Her";
      out.push({
        kind: "started",
        sessionId: s.sessionId,
        agent: agentId,
        fromHer,
        title: by ? t("notice.startedTitle", { grant: by }) : t("notice.startedTitleAnon"),
        subtitle: titleText,
        body: "",
      });
    }
    const q = pendingQuestion(s);
    const request = q?.questionId || s.pendingRequestId;
    if (request && request !== before?.question) {
      if (q) {
        const required = q.items.filter((i) => !i.optional);
        const items = required.length > 0 ? required : q.items;
        const text = noticeExcerpt(items.map((i) => i.text).join("\n")) || t("notice.requestBody");
        out.push({
          kind: "question",
          sessionId: s.sessionId,
          agent: agentId,
          title: t("notice.questionTitle"),
          subtitle: titleText,
          body: text,
        });
      } else {
        const formatted = requestNotice(titleText);
        out.push({
          kind: "question",
          sessionId: s.sessionId,
          agent: agentId,
          pendingRequestId: s.pendingRequestId,
          ...formatted,
        });
      }
    }
    // A person's first message waiting for the owner; more from them only change the count (§3.5).
    for (const name of s.pendingProposalAuthors) {
      if (before?.proposers?.includes(name)) continue;
      out.push({ kind: "question", sessionId: s.sessionId, agent: agentId, title: t("notice.proposalTitle", { name }), subtitle: titleText, body: "" });
    }
    if (!before && !newlyCreated) continue;
    const turns = s.progress?.turnCount ?? 0;
    if (isFailed(s) && !before?.failed) {
      const f = s.progress?.lastFailure ?? create(FailureSchema);
      const reason = failureTitle(f.kind, f);
      out.push({
        kind: "failed",
        sessionId: s.sessionId,
        agent: agentId,
        title: reason === t("failure.other") ? reason : t("notice.failedTitle", { reason }),
        subtitle: titleText,
        body: failureAdvice(f) || noticeExcerpt(f.message || s.error) || t("notice.failedFallback"),
      });
    } else if (
      s.status === SessionStatus.IDLE &&
      !isActive(s) &&
      !isFailed(s) &&
      !isInterruption(s.progress?.lastFailure) &&
      !(kids.get(s.sessionId)?.some((c) => isActive(c) || c.status === SessionStatus.WAITING_INPUT)) &&
      turns > 0 && (!before || turns > before.turns || before.status === SessionStatus.RUNNING || before.status === SessionStatus.WAITING_INPUT)
    ) {
      const d = s.progress?.diffStat;
      out.push({
        kind: "turnDone",
        sessionId: s.sessionId,
        agent: agentId,
        title:
          (d?.filesChanged ?? 0) > 0
            ? t("notice.turnDoneTitleDiff", { insertions: d?.insertions ?? 0, deletions: d?.deletions ?? 0 })
            : t("notice.turnDoneTitle"),
        subtitle: titleText,
        body: "",
      });
    }
  }
  return out;
}

/** The notices the owner can switch off in settings, by their settings key. */
export interface NoticePrefs {
  notifyStarted: boolean;
  notifyQuestion: boolean;
  notifyResult: boolean;
}

/**
 * The notices the owner wants. A preference not set yet counts as on for
 * questions and failures, and finished turns, and as off for new sessions.
 */
export function filterNotices(items: NoticeItem[], prefs: Partial<NoticePrefs>): NoticeItem[] {
  return items.filter((item) => {
    switch (item.kind) {
      case "started":
        return prefs.notifyStarted ?? false;
      case "question":
        return prefs.notifyQuestion ?? true;
      case "failed":
      case "turnDone":
        return prefs.notifyResult ?? true;
    }
  });
}

/** An environment's Her as it was at the last look: what it had unread, and its newest message. */
export interface HerSnapshot {
  unread: number;
  latest: string;
}

const latestKey = (l: HerLatest | undefined) => (l ? `${l.botId}\0${l.at?.seconds ?? 0}\0${l.at?.nanos ?? 0}\0${l.text}` : "");

/** Each environment's snapshot, by its machine id (docs/her-server.md §9.3). */
export function herSnapshots(machines: Machine[]): Map<string, HerSnapshot> {
  const out = new Map<string, HerSnapshot>();
  for (const m of machines) if (m.her?.enabled) out.set(m.machineId, { unread: m.her.unread, latest: latestKey(m.her.latest) });
  return out;
}

export interface HerNotice {
  machineId: string;
  botId: string;
  botName: string;
  kind: HerLatestKind;
  title: string;
  subtitle: string;
  body: string;
}

/**
 * The notices since the last look: an environment whose unread count grew
 * with a newer message from an assistant. An environment seen for the first
 * time is no news (what it had before the look), nor is a muted assistant.
 * The title names the assistant, and its environment too when there is
 * more than one.
 */
export function herNotices(previous: ReadonlyMap<string, HerSnapshot>, machines: Machine[]): HerNotice[] {
  const environments = machines.filter((m) => m.her?.enabled);
  const out: HerNotice[] = [];
  for (const m of environments) {
    const before = previous.get(m.machineId);
    const her = m.her!;
    const latest = her.latest;
    if (!before || !latest || latest.muted || her.unread <= before.unread || latestKey(latest) === before.latest) continue;
    const name = latest.botName || t("notice.herName");
    const multiEnv = environments.length > 1;
    const title =
      latest.kind === HerLatestKind.APPROVAL
        ? t("notice.herApprovalTitle", { name })
        : latest.kind === HerLatestKind.QUESTION
          ? t("notice.herQuestionTitle", { name })
          : multiEnv
            ? t("notice.herTitle", { name, environment: m.machineName })
            : name;
    const subtitle =
      latest.kind === HerLatestKind.APPROVAL || latest.kind === HerLatestKind.QUESTION
        ? (multiEnv ? m.machineName : "")
        : "";
    out.push({
      machineId: m.machineId,
      botId: latest.botId,
      botName: name,
      kind: latest.kind,
      title,
      subtitle,
      body: (latest.kind === HerLatestKind.MESSAGE ? noticeBrief(latest.text) : noticeExcerpt(latest.text)) || latest.text.trim(),
    });
  }
  return out;
}

/** A pending pairing request, as the menu bar and its notification name it. */
export function pairingTitle(p: PairingDetails): string {
  switch (p.kind) {
    case PairingKind.MACHINE:
      return t("pairing.machine", { label: p.label });
    case PairingKind.DEVICE:
      return t("pairing.device", { label: p.label });
    default:
      return t("pairing.client", { label: p.label });
  }
}

/** The code the owner checks against the requester's (its pairing code when there is no verification code). */
export function pairingCheckCode(p: PairingDetails): string {
  return p.verificationCode || p.code;
}

/** The notification of a pending pairing request: what is asked, then who asks and the code to compare. */
export function pairingNotice(p: PairingDetails): { title: string; subtitle: string; body: string } {
  const title = p.kind === PairingKind.MACHINE ? "notice.pairingMachine" : p.kind === PairingKind.DEVICE ? "notice.pairingDevice" : "notice.pairingClient";
  return {
    title: t(title),
    subtitle: t("notice.pairingSubtitle", { label: p.label, code: pairingCheckCode(p) }),
    body: t("notice.pairingBody"),
  };
}

function compareVersionParts(a: string[], b: string[], empty: string): number {
  const n = Math.max(a.length, b.length);
  for (let i = 0; i < n; i++) {
    const x = a[i] ?? empty;
    const y = b[i] ?? empty;
    if (x === y) continue;
    if (/^\d+$/.test(x) && /^\d+$/.test(y)) {
      const diff = Number(x) - Number(y);
      if (diff !== 0) return diff;
      continue;
    }
    return x > y ? 1 : -1;
  }
  return 0;
}

/** True when semver string `a` is strictly newer than `b` (ignoring 0.0.0 dev placeholders as `b` when `onlyReleased` is set). */
export function newerVersion(a: string, b: string, onlyReleased = false): boolean {
  const cleanA = a.trim().replace(/^v/, "");
  const cleanB = b.trim().replace(/^v/, "");
  if (!cleanA || !cleanB) return false;
  if (onlyReleased && (cleanB === "0.0.0" || cleanB.endsWith("-dev") || cleanA === "0.0.0" || cleanA.endsWith("-dev"))) {
    return false;
  }
  const [coreA, ...preA] = cleanA.split("-");
  const [coreB, ...preB] = cleanB.split("-");
  if (!/^\d+\.\d+\.\d+$/.test(coreA) || !/^\d+\.\d+\.\d+$/.test(coreB)) return false;
  const c = compareVersionParts(coreA.split("."), coreB.split("."), "0");
  if (c !== 0) return c > 0;
  if (!preA.length || !preB.length) return !preA.length && preB.length > 0;
  return compareVersionParts(preA.join("-").split("."), preB.join("-").split("."), "") > 0;
}

export interface MachineUpdateWatchState {
  fromVersion: string;
  phase: "waiting" | "updating";
  requestId: string;
  startedAt: number;
  settledAt?: number;
}

export interface MachineUpdateNotice {
  kind: "updated" | "failed";
  machineId: string;
  title: string;
  body: string;
}

const MACHINE_UPDATE_GRACE_MS = 180_000;
const MACHINE_UPDATE_SETTLE_MS = 8_000;

/**
 * Tracks active remote machine updates across the restart disconnect gap and
 * emits a completion or failure notice when the machine settles.
 */
export function stepMachineUpdates(
  previous: ReadonlyMap<string, MachineUpdateWatchState>,
  notifiedFailures: ReadonlySet<string>,
  machines: Machine[],
  now = Date.now(),
  seenStatusMachines?: ReadonlySet<string>,
): {
  next: Map<string, MachineUpdateWatchState>;
  failures: Set<string>;
  seenStatus: Set<string>;
  notices: MachineUpdateNotice[];
} {
  const next = new Map<string, MachineUpdateWatchState>();
  const failures = new Set(notifiedFailures);
  const seenStatus = new Set(seenStatusMachines);
  const notices: MachineUpdateNotice[] = [];

  for (const m of machines) {
    const hadStatusBefore = seenStatus.has(m.machineId);
    if (m.status) seenStatus.add(m.machineId);
    const ver = m.status?.version || m.version || "";
    const upd = m.status?.update;
    const prev = previous.get(m.machineId);

    if (m.online && upd && (upd.phase === "waiting" || upd.phase === "updating")) {
      next.set(m.machineId, {
        fromVersion: prev?.fromVersion || ver,
        phase: upd.phase,
        requestId: upd.requestId || prev?.requestId || "",
        startedAt: now,
      });
      continue;
    }

    if (m.online && upd?.phase === "failed" && upd.error) {
      const failKey = `${m.machineId}:${upd.requestId}:${upd.error}`;
      if (!failures.has(failKey)) {
        failures.add(failKey);
        if (prev || hadStatusBefore) {
          notices.push({
            kind: "failed",
            machineId: m.machineId,
            title: t("notice.machineUpdateFailedTitle", { name: m.machineName }),
            body: noticeBrief(upd.error, 120),
          });
        }
      }
      continue;
    }

    if (prev) {
      const statusVer = m.status?.version || "";
      if (m.online && ver && prev.fromVersion && newerVersion(ver, prev.fromVersion)) {
        notices.push({
          kind: "updated",
          machineId: m.machineId,
          title: t("notice.machineUpdatedTitle", { name: m.machineName }),
          body: t("notice.machineUpdatedBody", { version: ver }),
        });
      } else if ((!m.online || !statusVer) && now - prev.startedAt < MACHINE_UPDATE_GRACE_MS) {
        // Keep tracking while offline OR on the intermediate Relay-online frame before GetInfo populates status.version.
        next.set(m.machineId, { ...prev, settledAt: undefined });
      } else if (m.online && statusVer && !upd?.phase) {
        const settledAt = prev.settledAt ?? now;
        if (now - settledAt < MACHINE_UPDATE_SETTLE_MS) {
          next.set(m.machineId, { ...prev, settledAt });
        }
      }
    }
  }
  return { next, failures, seenStatus, notices };
}
