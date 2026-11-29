import { create } from "@bufbuild/protobuf";
import { PairingKind } from "@hermesh/proto/identity";
import type { Machine, PairingDetails } from "@hermesh/proto/local";
import { HerLatestKind, type HerLatest } from "@hermesh/proto/machine";
import { FailureSchema, RuntimeRequestKind, SessionStatus, type RuntimeRequest, type Session } from "@hermesh/proto/session";
import { codingAgentShort, codingAgentTitle } from "./agents";
import { t } from "./i18n";
import { dateOf, displayTitle, herChildren, herParentOf, isActive, isFailed, pendingQuestion } from "./sessions";
import { failureAdvice, failureHeadline } from "./text";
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

/** A session as it was at the last look. */
export interface NoticeSnapshot {
  status: SessionStatus;
  turns: number;
  question: string;
  failed: boolean;
}

export function noticeSnapshot(s: Session): NoticeSnapshot {
  return {
    status: s.status,
    turns: s.progress?.turnCount ?? 0,
    question: pendingQuestion(s)?.questionId || s.pendingRequestId,
    failed: isFailed(s),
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

function sessionSubtitle(s: Session): string {
  return [displayTitle(s), s.projectId].filter(Boolean).join(" · ");
}

/** Formats a pending non-question runtime request (tool approval, plan review, secret input). */
export function requestNotice(
  agentId: string,
  sessionTitle: string,
  project: string,
  req?: RuntimeRequest,
): { title: string; subtitle: string; body: string } {
  const agent = codingAgentTitle(agentId) || "Agent";
  const subtitle = [sessionTitle, project].filter(Boolean).join(" · ");
  if (!req) {
    return { title: t("notice.requestTitle", { agent }), subtitle, body: t("notice.requestBody") };
  }
  switch (req.kind) {
    case RuntimeRequestKind.TOOL_APPROVAL: {
      const ap = req.approval;
      const cmd = noticeExcerpt(ap?.command ?? "");
      if (cmd) {
        return { title: t("notice.requestCommandTitle", { agent }), subtitle, body: cmd };
      }
      const detail = noticeExcerpt(ap?.targetPath || ap?.toolName || ap?.reason || "");
      return {
        title: t("notice.requestToolTitle", { agent }),
        subtitle,
        body: detail || t("notice.requestBody"),
      };
    }
    case RuntimeRequestKind.PLAN_REVIEW: {
      const pr = req.planReview;
      const detail = noticeExcerpt(pr?.title?.trim() || pr?.markdown || "");
      return {
        title: t("notice.requestPlanTitle", { agent }),
        subtitle,
        body: detail || t("notice.requestBody"),
      };
    }
    case RuntimeRequestKind.SECRET_INPUT: {
      const si = req.secretInput;
      const detail = noticeExcerpt(si?.label?.trim() || si?.reason || "");
      return {
        title: t("notice.requestSecretTitle", { agent }),
        subtitle,
        body: detail || t("notice.requestBody"),
      };
    }
    default:
      return { title: t("notice.requestTitle", { agent }), subtitle, body: t("notice.requestBody") };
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
    const agentFull = codingAgentTitle(agentId);
    const agentShort = codingAgentShort(agentId);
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
        title: by ? t("notice.startedTitle", { grant: by, agent: agentShort || "Agent" }) : t("notice.startedTitleAnon", { agent: agentFull || "Agent" }),
        subtitle: titleText,
        body: [agentFull, s.projectId].filter(Boolean).join(" · "),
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
          title: agentFull ? t("notice.questionTitle", { agent: agentFull }) : t("notice.questionTitleAnon"),
          subtitle: titleText,
          body: text,
        });
      } else {
        const formatted = requestNotice(agentId, titleText, s.projectId);
        out.push({
          kind: "question",
          sessionId: s.sessionId,
          agent: agentId,
          pendingRequestId: s.pendingRequestId,
          ...formatted,
        });
      }
    }
    if (!before && !newlyCreated) continue;
    const turns = s.progress?.turnCount ?? 0;
    if (isFailed(s) && !before?.failed) {
      const f = s.progress?.lastFailure ?? create(FailureSchema);
      out.push({
        kind: "failed",
        sessionId: s.sessionId,
        agent: agentId,
        title: failureHeadline(f.kind, agentFull || "Agent", f),
        subtitle: sessionSubtitle(s),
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
      const files = d?.filesChanged ?? 0;
      out.push({
        kind: "turnDone",
        sessionId: s.sessionId,
        agent: agentId,
        title: agentFull ? t("notice.turnDoneTitle", { agent: agentFull, turn: turns }) : t("notice.turnDoneTitleAnon", { turn: turns }),
        subtitle:
          files > 0
            ? t("notice.turnDoneSubtitleDiff", { title: titleText, insertions: d?.insertions ?? 0, deletions: d?.deletions ?? 0 })
            : titleText,
        body:
          files === 0
            ? t("notice.noChanges")
            : t("notice.changes", { count: files, insertions: d?.insertions ?? 0, deletions: d?.deletions ?? 0 }),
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
 * new sessions, questions and failures, and finished turns.
 */
export function filterNotices(items: NoticeItem[], prefs: Partial<NoticePrefs>): NoticeItem[] {
  return items.filter((item) => {
    switch (item.kind) {
      case "started":
        return prefs.notifyStarted ?? true;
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
      body: noticeExcerpt(latest.text) || latest.text.trim(),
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

/** The notification of a pending pairing request. */
export function pairingNotice(p: PairingDetails): { title: string; subtitle: string; body: string } {
  return {
    title: pairingTitle(p),
    subtitle: t("pairing.subtitle", { code: pairingCheckCode(p) }),
    body: t("pairing.body"),
  };
}
