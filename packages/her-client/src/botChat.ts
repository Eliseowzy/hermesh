import type { ErrorInfo } from "@hermesh/her-protocol";
import { callTarget, runningAgents, type SessionView } from "./session.ts";
import { conversation, detailsOf, userText, type ReplyQuote, type ToolView, type WorkItem } from "./steps.ts";
import { baseName } from "./text.ts";

// A bot's conversation as Bot mode shows it (docs/kernel/bot-design.md §3.4):
// the owner's messages, each message the bot sent with send_to_user (words,
// files, a question, §3.12, or a secure card), what its sub-agents told the
// owner, which reads the same (agent-messaging-design §17), a card for each
// coding session it started or worked on, where it last did, and for the
// team's work it counted (docs/her-team.md §4.4, §6.3, §14.3), and failures,
// in the order they were sent.
// What the bot did and wrote for itself does not show. An approval is no part of it:
// it pops up above the composer, as on a session's page.

export const SEND_TO_USER = "send_to_user";
export const MANAGE_ROUTINE = "manage_routine";
/** The mesh tools whose results the chat shows as cards (docs/her-mesh.md §4.2). */
export const SESSION_START = "session_start";
/** The mesh tools that ask more of a session the bot started or works on: its card follows them. */
const SESSION_ASKS = new Set(["session_send", "session_answer"]);
export const WORK_SUMMARY = "work_summary";

/** A coding session the bot started or works on, as its session_start call's result names it: enough to find the session, and to name it when the app holds it no more. */
export interface StartedSession {
  session_id: string;
  title: string;
  agent: string;
  /** The machine's name. */
  machine: string;
}

/** The team's work over some days, as a work_summary call's result details carry it. */
export interface TeamWork {
  days: number;
  sessions: number;
  done: number;
  turns: number;
  failed_turns: number;
  tokens: number;
  /** Sessions at work in each hour (one day) or day. */
  buckets: number[];
  /** The busiest first: coding agents, and who sent the work (a client id, or "owner"). */
  agents: { id: string; sessions: number; turns: number }[];
  senders: { id: string; sessions: number; turns: number }[];
}

/** What the bot did to a routine, which the chat shows as a line (bot-mode-design §6.21). */
export interface RoutineChange {
  action: "create" | "update" | "pause" | "resume" | "delete";
  routine_id: string;
  name: string;
  when: string;
  next_run?: string;
}

/** The run of a routine whose report a message passes on. */
export interface RoutineSource {
  routine_id: string;
  run_id: string;
  name: string;
  /** When the report came (ms). */
  at: number;
}

export type BotItem =
  /** queued: sent while the bot was busy, not in its conversation yet. replies: what it replies to or marks (docs/her-reply.md, docs/message-select-reply.md). */
  | { kind: "user"; key: string; text: string; images: { mime_type: string; data: string }[]; files: string[]; skills: string[]; ts: number; queued: boolean; replies?: ReplyQuote[] }
  /** A message from the bot. */
  | { kind: "bot"; key: string; text: string; ts: number; source?: RoutineSource }
  /** Files and images the bot sent, as one message, with its words if it had any. */
  | { kind: "attachment"; key: string; files: BotFile[]; text?: string; ts: number; source?: RoutineSource }
  /** A question, with answers to tap if they can be listed; open: they can still be tapped. */
  | { kind: "question"; key: string; text: string; options: string[]; open: boolean; ts: number; source?: RoutineSource }
  /** A secure card her made for the owner to answer (docs/her-secure-cards.md), with the bot's words if it had any; `card` is the result's, validated where it is shown. */
  | { kind: "card"; key: string; card: unknown; text?: string; ts: number; source?: RoutineSource }
  /** A coding session the bot started or works on, where it last had to do with it: one row a session, its key `session:<id>` wherever it stands. */
  | { kind: "session"; key: string; started: StartedSession; ts: number }
  /** The team's work the bot counted for the owner. */
  | { kind: "work"; key: string; work: TeamWork; ts: number }
  /** What the bot did to a routine, as a line in the chat. */
  | ({ kind: "routine"; key: string; ts: number } & RoutineChange)
  /** A change the bot made to a deck (deck_edit) or a Word document (docx_edit, docx_review), shown where the owner looks so it can be taken back; `details` is the tool's, validated where it is shown. */
  | { kind: "deck_edit"; key: string; details: unknown; ts: number }
  /** last: no task ran since, so it can be retried. */
  | { kind: "failure"; key: string; error: ErrorInfo; ts: number; last: boolean };

/** A file a bot sent, as its call's result describes it. */
export interface BotFile {
  /** Advisory checks on the actual delivered bytes. Absent for older servers. */
  verification?: "passed" | "failed" | "warning" | "not_checked";
  /** Absolute. */
  path: string;
  name: string;
  size: number;
  /** One that shows as a picture, with its size in pixels when known. */
  image: boolean;
  width?: number;
  height?: number;
  /** The copy her kept of it as it was when sent (docs/her-deliverables.md §4.1), absolute: what to read. None from a her that keeps none, or for a file too large. */
  snapshot?: string;
  sha256?: string;
}

/**
 * `read` of a sent file: of its copy, as it was when sent, when her kept one; of the file where it
 * is now when there is none, or when the copy cannot be read (docs/her-deliverables.md §4.8).
 */
export function readSent<T>(f: Pick<BotFile, "path" | "snapshot">, read: (path: string) => Promise<T>): Promise<T> {
  return f.snapshot === undefined ? read(f.path) : read(f.snapshot).catch(() => read(f.path));
}

/** When each message the bot sent was sent: the end of the reply that called send_to_user. */
function sendTimes(v: SessionView): Map<string, number> {
  const at = new Map<string, number>();
  for (const e of v.entries) {
    if (e.type !== "message" || e.message.role !== "assistant") continue;
    const done = e.message.ts + (e.message.duration_ms ?? 0);
    for (const c of e.message.content) {
      if (c.type !== "tool_call") continue;
      const target = callTarget(c.name, c.arguments).name;
      if (c.name === SEND_TO_USER || c.name === MANAGE_ROUTINE || target === SESSION_START || SESSION_ASKS.has(target) || target === WORK_SUMMARY) at.set(c.id, done);
    }
  }
  return at;
}

type Sent =
  | { kind: "bot"; text: string }
  | { kind: "attachment"; files: BotFile[]; text?: string }
  | { kind: "question"; text: string; options: string[]; open: boolean }
  | { kind: "card"; card: unknown; text?: string };

const some = (list: unknown): list is unknown[] => Array.isArray(list) && list.length > 0;

function officeStatus(check: { status?: unknown; sha256?: unknown } | undefined, hash: unknown): Pick<BotFile, "verification"> {
  if (!check) return {};
  if (typeof hash === "string" && check.sha256 !== hash) return { verification: "not_checked" };
  const s = check.status;
  return s === "passed" || s === "failed" || s === "warning" || s === "not_checked" ? { verification: s } : {};
}

/** The files of an attachment message, from its result's details. */
function filesOf(tool: ToolView): BotFile[] {
  const details = (tool.result as { details?: { files?: unknown } } | undefined)?.details;
  if (!Array.isArray(details?.files)) return [];
  return details.files.flatMap((f: { path?: unknown; size?: unknown; image?: unknown; width?: unknown; height?: unknown; snapshot?: unknown; verification?: { status?: unknown; sha256?: unknown }; sha256?: unknown }) =>
    typeof f?.path === "string"
      ? [{
          path: f.path,
          name: baseName(f.path),
          ...officeStatus(f.verification, f.sha256),
          ...(typeof f.sha256 === "string" && /^[0-9a-f]{64}$/.test(f.sha256) ? { sha256: f.sha256 } : {}),
          size: typeof f.size === "number" ? f.size : 0,
          image: f.image === true,
          ...(typeof f.width === "number" && typeof f.height === "number" ? { width: f.width, height: f.height } : {}),
          ...(typeof f.snapshot === "string" && f.snapshot ? { snapshot: f.snapshot } : {}),
        }]
      : [],
  );
}

/**
 * What a send_to_user call sent the owner. Words and questions show from the call's start: failed,
 * refused and cancelled ones did not reach them. Files and cards show once her let them through.
 */
function delivered(item: WorkItem): Sent | null {
  if (item.kind !== "tool" || item.tool.name !== SEND_TO_USER) return null;
  const { state, args } = item.tool;
  if (state === "failed" || state === "denied" || state === "cancelled" || state === "streaming") return null;
  const text = typeof args.text === "string" && args.text.trim() !== "" ? args.text : null;
  if (args.type === "card") {
    const card = state === "done" ? detailsOf(item.tool.result).card : undefined;
    return card ? { kind: "card", card, ...(text !== null ? { text } : {}) } : null;
  }
  // Without a type, what a call carries says what it is.
  if (args.type === "attachment" || (args.type === undefined && some(args.files))) {
    const files = state === "done" ? filesOf(item.tool) : [];
    return files.length > 0 ? { kind: "attachment", files, ...(text !== null ? { text } : {}) } : null;
  }
  if (args.type === "question" || (args.type === undefined && some(args.options))) {
    const options = some(args.options) ? args.options.flatMap((o) => (typeof (o as { label?: unknown })?.label === "string" ? [(o as { label: string }).label.trim()] : [])) : [];
    return text !== null ? { kind: "question", text, options, open: false } : null;
  }
  return text !== null ? { kind: "bot", text } : null;
}

/** The words a send_to_user call told the owner, with whatever else it carried; null for a call that told them none. */
export function saidTo(item: WorkItem): string | null {
  const sent = delivered(item);
  return sent?.text ?? null;
}

const docEdits = new Set(["deck_edit", "docx_edit", "docx_review"]);

/** The details of a deck_edit that changed the deck, or of a Word change (docx_edit, docx_review), itself or through call_tool. */
function deckEdit(item: WorkItem): Record<string, unknown> | null {
  if (item.kind !== "tool" || item.tool.state !== "done" || !docEdits.has(callTarget(item.tool.name, item.tool.args).name)) return null;
  const d = detailsOf(item.tool.result);
  if (typeof d.docx_id === "string") return typeof d.edit === "number" || typeof d.edit === "string" ? d : null;
  return typeof d.deck_id === "string" && typeof d.edit === "number" ? d : null;
}

const str = (v: unknown) => (typeof v === "string" ? v : "");
const num = (v: unknown) => (typeof v === "number" ? v : 0);
const record = (v: unknown): Record<string, unknown> | null => (v && typeof v === "object" && !Array.isArray(v) ? (v as Record<string, unknown>) : null);

/**
 * The session a session_start call started, itself or through call_tool: from its result's details, or else from
 * its text, the command's document (a Her Server on an older hermeshd sends no details). A call that failed, was
 * refused or never ran started none.
 */
export function startedSession(item: WorkItem): StartedSession | null {
  if (item.kind !== "tool" || item.tool.state !== "done" || callTarget(item.tool.name, item.tool.args).name !== SESSION_START) return null;
  return namedSession(item.tool);
}

/** The session a mesh call's result names: its details' session, or else its text's. */
function namedSession(tool: ToolView): StartedSession | null {
  let s = record(detailsOf(tool.result).session);
  if (!s && !("session" in detailsOf(tool.result))) {
    const text = (tool.result?.content ?? []).flatMap((c) => (c.type === "text" ? [c.text] : [])).join("\n");
    try {
      const doc = record(JSON.parse(text));
      if (doc?.ok === true) s = record(doc.session);
    } catch {
      // Not the command's document: no card.
    }
  }
  const id = str(s?.session_id);
  return s && id !== "" ? { session_id: id, title: str(s.title), agent: str(s.agent), machine: str(s.machine) } : null;
}

/** The session a session_send or session_answer call that went through asked more of (its `session_id`), itself or through call_tool. */
function askedSession(item: WorkItem): string | null {
  if (item.kind !== "tool" || item.tool.state !== "done") return null;
  const target = callTarget(item.tool.name, item.tool.args);
  return SESSION_ASKS.has(target.name) && typeof target.args.session_id === "string" ? target.args.session_id : null;
}

/**
 * The session news is of (docs/her-mesh.md §6.2), from its first line: `<session_news … session="…" title="…"
 * agent="…" project="machine/project" …>`, each value as Go quotes it. Null for any other text.
 */
function newsSession(text: string): StartedSession | null {
  if (!text.startsWith("<session_news ")) return null;
  const head = text.split("\n", 1)[0];
  const attr = (name: string) => (new RegExp(` ${name}="((?:[^"\\\\]|\\\\.)*)"`).exec(head)?.[1] ?? "").replace(/\\(.)/g, "$1");
  const id = attr("session");
  return id !== "" ? { session_id: id, title: attr("title"), agent: attr("agent"), machine: attr("project").split("/")[0] } : null;
}

/**
 * News of coding sessions, which comes from its session (hermeshd's herNews): each news's words, by its message,
 * and for each message the bot then sent the owner, the sessions whose news the task under way had brought. The
 * task's end and the owner's next message end it.
 */
function sessionNews(v: SessionView): { words: Map<string, string>; told: Map<string, string[]> } {
  const words = new Map<string, string>();
  const told = new Map<string, string[]>();
  let news: string[] = [];
  for (const e of v.entries) {
    if (e.type === "task_end") news = [];
    if (e.type !== "message") continue;
    const m = e.message;
    if (m.role === "user" && e.mail?.kind === "news") {
      words.set(e.message_id, m.content.flatMap((c) => (c.type === "text" ? [c.text] : [])).join("\n"));
      if (!news.includes(e.mail.from.id)) news = [...news, e.mail.from.id];
    } else if (m.role === "user" && !e.mail) {
      news = [];
    } else if (m.role === "assistant" && news.length > 0) {
      for (const c of m.content) if (c.type === "tool_call" && c.name === SEND_TO_USER) told.set(c.id, news);
    }
  }
  return { words, told };
}

/** The counts of a work_summary call that succeeded, itself or through call_tool. */
function teamWork(item: WorkItem): TeamWork | null {
  if (item.kind !== "tool" || item.tool.state !== "done" || callTarget(item.tool.name, item.tool.args).name !== WORK_SUMMARY) return null;
  const w = record(detailsOf(item.tool.result).work);
  if (!w || typeof w.sessions !== "number") return null;
  const groups = (list: unknown, id: string) =>
    (Array.isArray(list) ? list : []).flatMap((g) => (typeof record(g)?.[id] === "string" ? [{ id: str(record(g)![id]), sessions: num(record(g)!.sessions), turns: num(record(g)!.turns) }] : []));
  return {
    days: typeof w.days === "number" ? w.days : 1, sessions: w.sessions, done: num(w.done), turns: num(w.turns), failed_turns: num(w.failed_turns),
    tokens: num(w.input_tokens) + num(w.output_tokens), buckets: (Array.isArray(w.buckets) ? w.buckets : []).map(num),
    agents: groups(w.by_agent, "agent"), senders: groups(w.by_client, "client"),
  };
}

/** What a manage_routine call changed; reading a routine changes nothing, and has no details. */
function routineChange(item: WorkItem): RoutineChange | null {
  if (item.kind !== "tool" || item.tool.name !== MANAGE_ROUTINE || item.tool.state !== "done") return null;
  const d = detailsOf(item.tool.result);
  if (typeof d.action !== "string" || typeof d.routine_id !== "string") return null;
  return {
    action: d.action as RoutineChange["action"],
    routine_id: d.routine_id,
    name: String(d.name ?? ""),
    when: String(d.when ?? ""),
    next_run: typeof d.next_run === "string" ? d.next_run : undefined,
  };
}

/** The conversation as bubbles and failure cards, oldest first. */
export function botChat(v: SessionView): BotItem[] {
  const times = sendTimes(v);
  const out: BotItem[] = [];
  let since: number | undefined;
  // The run whose report this task passes on.
  let source: RoutineSource | undefined;
  // Each session as it was last named, and one card a session, the last (docs/her-team.md §4.4): those a later one
  // took the place of go. Its key stays the same, so the card moves rather than is made again.
  const news = sessionNews(v);
  const named = new Map<string, StartedSession>();
  const cards = new Map<string, BotItem>();
  const gone = new Set<BotItem>();
  const card = (id: string, ts: number) => {
    const started = named.get(id);
    const was = cards.get(id);
    if (!started || (was && ts < was.ts)) return;
    if (was) gone.add(was);
    const item: BotItem = { kind: "session", key: `session:${id}`, started, ts };
    cards.set(id, item);
    out.push(item);
  };
  for (const s of conversation(v)) {
    switch (s.kind) {
      case "user":
        out.push({ kind: "user", key: s.key, text: s.text, images: s.images, files: s.files, skills: s.skills, ts: s.ts, queued: false, ...(s.replies && { replies: s.replies }) });
        since ??= s.ts;
        source = undefined;
        break;
      case "work":
        for (const item of s.items) {
          const sent = delivered(item);
          if (sent === null) {
            const details = deckEdit(item);
            if (details) out.push({ kind: "deck_edit", key: `deck_edit:${item.key}`, details, ts: times.get(item.key) ?? since ?? Date.now() });
            const change = routineChange(item);
            if (change) out.push({ kind: "routine", key: `routine:${item.key}`, ts: times.get(item.key) ?? since ?? Date.now(), ...change });
            const started = startedSession(item);
            if (started) {
              named.set(started.session_id, started);
              card(started.session_id, times.get(item.key) ?? since ?? Date.now());
            }
            const asked = askedSession(item);
            if (asked !== null && item.kind === "tool") {
              // More asked of a session: its card comes down here. The result is read only to name one not named yet.
              const session = named.has(asked) ? null : namedSession(item.tool);
              if (session?.session_id === asked) named.set(asked, session);
              card(asked, times.get(item.key) ?? since ?? Date.now());
            }
            const work = teamWork(item);
            if (work) out.push({ kind: "work", key: item.key, work, ts: times.get(item.key) ?? since ?? Date.now() });
            continue;
          }
          const ts = times.get(item.key) ?? since ?? Date.now();
          out.push({ ...sent, key: item.key, ts, source });
          // What it tells the owner of news: the card of its session under it.
          for (const id of news.told.get(item.key) ?? []) card(id, ts);
          since = ts;
        }
        break;
      case "report":
        if (s.routine) {
          source = { routine_id: s.routine.id, run_id: s.routine.run, name: s.name, at: s.ts };
          since ??= s.ts;
        }
        // News's words are read only to name a session not named yet.
        if (news.words.has(s.key) && !named.has(s.agent_id)) {
          const session = newsSession(news.words.get(s.key)!);
          if (session?.session_id === s.agent_id) named.set(s.agent_id, session);
        }
        break;
      case "agent_message":
        // What a sub-agent told the owner is a message like the bot's own.
        if (s.to_user) out.push({ kind: "bot", key: s.key, text: s.text, ts: s.ts });
        break;
      case "end":
        if (s.end.outcome === "failed" && s.end.error) out.push({ kind: "failure", key: s.key, error: s.end.error, ts: s.end.ts, last: false });
        since = undefined;
        source = undefined;
        break;
    }
  }
  // A sub-agent's change is the owner's to take back all the same: the bot sent the agent to make it.
  const editId = (d: unknown) => { const x = d as { deck_id?: string; docx_id?: string; edit: number }; return `${x.deck_id ?? x.docx_id}:${x.edit}`; };
  const shown = new Set(out.flatMap((i) => (i.kind === "deck_edit" ? [editId(i.details)] : [])));
  for (const agent of v.agents) {
    for (const s of conversation(agent.view)) {
      if (s.kind !== "work") continue;
      for (const item of s.items) {
        const details = deckEdit(item);
        if (!details || item.kind !== "tool") continue;
        const id = editId(details);
        if (shown.has(id)) continue;
        shown.add(id);
        out.push({ kind: "deck_edit", key: `deck_edit:${agent.id}:${item.key}`, details, ts: item.tool.result?.ts ?? agent.since });
      }
    }
  }
  const lastFailure = out.findLastIndex((i) => i.kind === "failure");
  if (lastFailure >= 0 && !v.live && v.failure) out[lastFailure] = { ...(out[lastFailure] as Extract<BotItem, { kind: "failure" }>), last: true };
  for (const q of v.queued) {
    const { text, files, replies } = userText(q.message.content);
    const images = q.message.content.flatMap((c) => (c.type === "image" ? [{ mime_type: c.mime_type, data: c.data }] : []));
    out.push({ kind: "user", key: q.id, text, images, files, skills: [], ts: q.message.ts, queued: true, ...(replies && { replies }) });
  }
  // In the order things were sent; the same time keeps the history's order.
  const sorted = out.filter((item) => !gone.has(item)).map((item, i) => ({ item, i })).sort((a, b) => a.item.ts - b.item.ts || a.i - b.i).map((x) => x.item);
  // The latest question can be answered until the owner says anything.
  for (let i = sorted.length - 1; i >= 0; i--) {
    const item = sorted[i];
    if (item.kind === "user") break;
    if (item.kind === "question") {
      sorted[i] = { ...item, open: true };
      break;
    }
  }
  return sorted;
}

/** How many images each row of a message's holds: two or three, never one alone; the rows of two, larger, come first. */
export function imageRows(n: number): number[] {
  if (n <= 1) return n === 1 ? [1] : [];
  const twos = n % 3 === 0 ? 0 : n % 3 === 2 ? 1 : 2;
  return [...Array<number>(twos).fill(2), ...Array<number>((n - twos * 2) / 3).fill(3)];
}

const clamp = (v: number, low: number, high: number) => Math.min(high, Math.max(low, v));

/** The width over height an image shows at: its own, past which it is cut. Alone it has more room to be narrow or wide. */
export function imageRatio(f: Pick<BotFile, "width" | "height">, alone: boolean): number {
  const own = f.width && f.height ? f.width / f.height : 1.6;
  return alone ? clamp(own, 0.5, 4) : clamp(own, 0.75, 2);
}

/** A sub-agent the busy bubble names: its id, to open its record, and what it is called (as an approval names it). */
export interface BusyAgent {
  id: string;
  name: string;
}

/** What Her's name tag says in place of her name while she answers (never while waiting for approval). */
export type HerStatus = "typing" | "compacting" | "retrying";

export function herStatus(v: SessionView, now = Date.now()): HerStatus | null {
  if (!v.live || v.live.approvals.length > 0) return null;
  if (v.live.retry && now - v.live.retry.at > 10_000) return "retrying";
  if (v.live.compacting) return "compacting";
  return "typing";
}

/**
 * Who the busy bubble names (docs/her-team.md §15.6): the bot, while it answers, and its sub-agents at work that wait
 * for nobody, the one that started last first. Only who, never what they are doing. Null when nothing is at work, and
 * while the bot waits for the owner: an approval in the composer's place says so.
 */
export function busyBubble(v: SessionView): { her: boolean; agents: BusyAgent[] } | null {
  if (v.live?.approvals.length) return null;
  const agents = runningAgents(v)
    .filter((a) => !a.view.live?.approvals.length)
    .sort((a, b) => b.since - a.since)
    .map((a) => ({ id: a.id, name: a.description || a.name }));
  return v.live || agents.length ? { her: !!v.live, agents } : null;
}
