import { SessionStatus, type Question, type QuestionItem, type Session } from "@hermesh/proto/session";
import { createdDate, herChildren, isActive, isFailed, needsAttention, updatedDate } from "./sessions";

// What the owner's agents are doing, as Her's name tag, the team panel and
// Work show it (docs/her-team.md §4.2, §4.3, §14.6): the sessions that wait
// for the owner, those that failed, those at work and those that are done.
// The same rules as HermeshKit's Team.swift, so both apps say the same.

/** What the name tag says beside Her's name, the first that holds. */
export type TeamTag =
  | { kind: "waiting"; agent: string } // one session waits for an answer: its coding agent
  | { kind: "needYou"; count: number } // several things wait, or a request to connect
  | { kind: "failed"; count: number }
  | { kind: "working"; count: number }
  | { kind: "quiet" };

export interface TeamState {
  /** Waiting for an answer, the latest first. */
  waiting: Session[];
  /** Requests to connect that wait. */
  requests: number;
  /** Stopped by a failure, the latest first. */
  failed: Session[];
  /** At work, the newest first. */
  running: Session[];
  /** Neither at work nor in need of the owner, the latest first. */
  finished: Session[];
  tag: TeamTag;
  /** The coding agents at work, each once, in the order of their sessions. */
  runningAgents: string[];
}

/** The team's state from the sessions the app holds (archived ones are no part of it) and the requests to connect. */
export function teamState(sessions: Session[], requests: number): TeamState {
  const visible = sessions.filter((s) => s.status !== SessionStatus.ARCHIVED);
  const kids = herChildren(visible);
  const childActive = (s: Session) => kids.get(s.sessionId)?.some(isActive) ?? false;
  const childUnsettled = (s: Session) =>
    kids.get(s.sessionId)?.some((c) => isActive(c) || c.status === SessionStatus.WAITING_INPUT) ?? false;
  const latest = (list: Session[]) => list.sort((a, b) => updatedDate(b).getTime() - updatedDate(a).getTime());
  const waiting = latest(visible.filter((s) => s.status === SessionStatus.WAITING_INPUT));
  const failed = latest(visible.filter(isFailed));
  const running = visible
    .filter((s) => isActive(s) || (!needsAttention(s) && childActive(s)))
    .sort((a, b) => createdDate(b).getTime() - createdDate(a).getTime());
  const finished = latest(visible.filter((s) => !isActive(s) && !needsAttention(s) && !childUnsettled(s)));
  return withTag(waiting, requests, failed, running, finished);
}

function withTag(waiting: Session[], requests: number, failed: Session[], running: Session[], finished: Session[]): TeamState {
  const tag: TeamTag =
    waiting.length === 1 && requests === 0 ? { kind: "waiting", agent: waiting[0].agent }
    : waiting.length + requests > 0 ? { kind: "needYou", count: waiting.length + requests }
    : failed.length > 0 ? { kind: "failed", count: failed.length }
    : running.length > 0 ? { kind: "working", count: running.length }
    : { kind: "quiet" };
  return { waiting, requests, failed, running, finished, tag, runningAgents: [...new Set(running.map((s) => s.agent))] };
}

/** How long a finished task of a conversation stays in its list. */
export const CONVERSATION_FINISHED_MS = 24 * 60 * 60 * 1000;

/** The tasks of one Her conversation, as the capsule under her avatar and its list show them (docs/her-team.md §17). */
export interface ConversationTasks {
  /** The team's state over them alone: no requests to connect, and only what finished in the last 24 hours. */
  team: TeamState;
  /** What a click on the capsule goes through, the most urgent first: what waits, what failed, what runs. */
  active: Session[];
  /** The list's rows: the active ones, then what finished, the latest first. */
  list: Session[];
}

/**
 * The tasks of the conversation that holds a card of each of `ids` (Her started them there, or asked more of them
 * there): the team's state as the whole team's is drawn, so a task whose own Her sub-agents work still runs, kept to
 * those. What else waits, failed or runs is the sidebar's.
 */
export function conversationTasks(sessions: Session[], ids: Iterable<string>, now: Date): ConversationTasks {
  const mine = new Set(ids);
  const all = teamState(sessions, 0);
  const of = (list: Session[]) => list.filter((s) => mine.has(s.sessionId));
  const finished = of(all.finished).filter((s) => now.getTime() - updatedDate(s).getTime() < CONVERSATION_FINISHED_MS);
  const team = withTag(of(all.waiting), 0, of(all.failed), of(all.running), finished);
  const active = [...team.waiting, ...team.failed, ...team.running];
  return { team, active, list: [...active, ...finished] };
}

/**
 * The item one click can answer: a single, non-secret choice, with any other items optional. The item, not only
 * its options, so that an optional field before it cannot receive the answer.
 */
export function quickChoice(q: Question): QuestionItem | undefined {
  const items = q.items.length === 1 ? q.items : q.items.filter((i) => !i.optional);
  const item = items.length === 1 ? items[0] : undefined;
  return item && item.options.length > 0 && !item.multiSelect && !item.secret ? item : undefined;
}
