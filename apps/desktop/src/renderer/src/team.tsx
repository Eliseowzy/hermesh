import type { TFunction } from "i18next";
import { useTranslation } from "react-i18next";
import { create } from "@bufbuild/protobuf";
import { ApprovalDecision, QuestionAnswerSchema, type Question, type Session } from "@hermesh/proto/session";
import {
  clockText, createdDate, dateOf, displayTitle, elapsedSeconds, listTime, pendingQuestion, quickChoice, teamState, updatedDate,
  type TeamState,
} from "@hermesh/core";
import { AgentLogo } from "@hermesh/ui";
import { sessions } from "./api";
import { Icon } from "./icons";
import { summarizeQuestion } from "./session/question-state";
import { senderLine } from "./Sidebar";
import { useNow, useStore } from "./store";
import "./team.css";

// The team (docs/her-team.md §4.4, §14.4, §17): the rows Work lists, what runs and what just finished, and the
// answers one click gives, on Work and on a session's card in Her's conversation.

/** The team's state from the window's sessions and requests to connect. */
export function useTeam(): TeamState {
  const st = useStore();
  return teamState(st.sessions, st.pairings.length);
}

/** The buttons that answer a question with one click, when it is one (§4.3); null otherwise. */
export function QuickAnswer({ s }: { s: Session }) {
  const { t } = useTranslation("common");
  const st = useStore();
  const q = pendingQuestion(s);
  const item = q && quickChoice(q);
  if (!q || !item) return null;
  const answer = (label: string) =>
    st.run(
      () =>
        sessions.respondRuntimeRequest({
          sessionId: s.sessionId,
          requestId: q.questionId,
          decision: ApprovalDecision.ACCEPT_ONCE,
          answers: { [item.id]: create(QuestionAnswerSchema, { selectedOptions: [label] }) },
        }),
      t("team.answered", { answer: label }),
    );
  return (
    <span className="qa">
      {item.options.map((o) => (
        <button key={o.label} className="btn" onClick={() => answer(o.label)} title={o.description || undefined}>
          {o.label}
        </button>
      ))}
    </span>
  );
}

/** Concise single-line prompt summary for Overview and a session's card. */
export function questionWords(q: Question | undefined, t: TFunction<"common">): string {
  if (!q) return "";
  const { count, text } = summarizeQuestion(q.items);
  if (count <= 1) return text;
  return text ? t("team.questionSummary", { count, text }) : t("team.questionCount", { count });
}

/** A session at work: its agent, title, who sent it to whom, what it does now, and how long. */
export function RunningRow({ s, onOpen }: { s: Session; onOpen?: () => void }) {
  const st = useStore();
  const now = useNow(1000);
  const since = dateOf(s.progress?.turnStartedAt) ?? createdDate(s);
  const tool = s.progress?.currentTool ?? "";
  return (
    <button className="tm-row" onClick={() => (onOpen?.(), st.select(s.sessionId))}>
      <AgentLogo agent={s.agent} size={22} />
      <span className="tm-main">
        <b>{displayTitle(s)}</b>
        <span>{senderLine(st, s)}{tool && <> · <code>{tool}</code></>}</span>
      </span>
      <span className="tm-when">{clockText(elapsedSeconds(since, now))}</span>
    </button>
  );
}

/** A session done: what it changed, and when. */
export function FinishedRow({ s, onOpen }: { s: Session; onOpen?: () => void }) {
  const { t } = useTranslation("common");
  const st = useStore();
  const now = useNow(30_000);
  const d = s.progress?.diffStat;
  return (
    <button className="tm-row" onClick={() => (onOpen?.(), st.select(s.sessionId))}>
      <Icon name="check" className="tm-ok" />
      <span className="tm-main">
        <b>{displayTitle(s)}</b>
        <span>
          {senderLine(st, s)} · {d && d.filesChanged > 0 ? t("team.changed", { count: d.filesChanged, add: d.insertions, del: d.deletions }) : t("team.noChanges")}
        </span>
      </span>
      <span className="tm-when">{listTime(updatedDate(s), now)}</span>
    </button>
  );
}
