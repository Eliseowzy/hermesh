import { create } from "@bufbuild/protobuf";
import { timestampFromMs } from "@bufbuild/protobuf/wkt";
import type { ConnectRouter } from "@connectrpc/connect";
import { connectNodeAdapter } from "@connectrpc/connect-node";
import { RuntimeMode } from "@hermesh/proto/identity";
import { LocalService, WatchResponseSchema, WatchSessionsResponseSchema, type WatchResponse, type WatchSessionsResponse } from "@hermesh/proto/local";
import {
  GetSessionResponseSchema, ListProvidersResponseSchema, ProviderInstanceSchema, RunSchema, RunStatus, SessionEventSchema,
  SessionProjectionSchema, SessionSchema, SessionService, SessionStatus, StartSessionResponseSchema, TurnItemKind, TurnItemSchema,
  type Session, type SessionEvent, type SessionProjection,
} from "@hermesh/proto/session";
import fs from "node:fs";
import http from "node:http";
import { world } from "./world";

// A stand-in for hermeshd for the new-session streaming benchmark (stream.spec.ts): StartSession answers after a set
// delay, then the session's reply streams as an agent's does, one small delta at a set pace. Every step's wall time is
// kept, so the page's own times can be laid over what was sent.

/** How one started session behaves. */
export type Script = {
  /** How long StartSession takes to answer (the machine's commit, over its link). */
  startMs: number;
  /** From StartSession's answer to the first piece of the reply (the agent's own start and the model's first token). */
  firstTokenMs: number;
  /** One delta every this long. */
  everyMs: number;
  /** The reply, already cut into the pieces sent. */
  pieces: string[];
  /** Tool calls before the reply, each an item of its own (0: the reply is the first thing). */
  toolsFirst?: number;
  /**
   * A far machine: every call's answer, and every event, arrives this much later than the machine made it (half a
   * round trip each way, added whole to the answer). An event made before the subscription reached the machine is
   * not sent, as with the real engine's deltas.
   */
  rttMs?: number;
};

export type Sent = { at: number; chars: number };
export type Timeline = {
  sessionId: string;
  startCalled: number;
  startAnswered: number;
  getSession: number[];
  subscribed: number[];
  /** Wall time each piece went out, and the reply's length with it. */
  sent: Sent[];
  completed: number;
};

export type StreamDaemon = {
  socket: string;
  /** What the next StartSession does. */
  script: (s: Script) => void;
  timeline: () => Timeline | undefined;
  /** Resolves once the scripted reply is complete. */
  done: () => Promise<void>;
  close: () => Promise<void>;
};

function channel<T>(signal: AbortSignal) {
  const queue: T[] = [];
  let wake: (() => void) | undefined;
  return {
    push(v: T) {
      queue.push(v);
      wake?.();
    },
    async *drain(): AsyncGenerator<T> {
      while (!signal.aborted) {
        while (queue.length) yield queue.shift()!;
        await new Promise<void>((r) => {
          wake = r;
          signal.addEventListener("abort", () => r(), { once: true });
        });
        wake = undefined;
      }
    },
  };
}

const delay = (ms: number) => new Promise<void>((r) => setTimeout(r, ms));

export async function startStreamDaemon(socket: string, opts: { sessions?: number } = {}): Promise<StreamDaemon> {
  const w = world();
  // A lighter sidebar than the heavy world's, unless asked: the page under test is the new session's.
  const keep = opts.sessions ?? 30;
  const listed = [...w.sessions.values()].filter((s) => s.status === SessionStatus.IDLE).slice(0, keep);
  const sessions = new Map<string, Session>(listed.map((s) => [s.sessionId, s]));
  const projections = new Map<string, SessionProjection>();
  const watchers = new Set<(m: WatchSessionsResponse) => void>();
  const screens = new Set<(m: WatchResponse) => void>();
  const followers = new Map<string, Set<(e: SessionEvent) => void>>();
  let next: Script | undefined;
  let tl: Timeline | undefined;
  let finished: Promise<void> = Promise.resolve();
  let n = 0;

  const announce = (s: Session) => {
    watchers.forEach((f) => f(create(WatchSessionsResponseSchema, { sessions: [s] })));
    screens.forEach((f) => f(create(WatchResponseSchema, { sessions: [s] })));
  };
  const emit = (id: string, ev: SessionEvent) => followers.get(id)?.forEach((f) => f(ev));

  /** Paced by the clock, not by one timer after another: a late timer sends what is due, as a socket's backlog does. */
  async function run(script: Script, s: Session, proj: SessionProjection, runId: string, timeline: Timeline) {
    const id = s.sessionId;
    let seq = 2n;
    const now = () => timestampFromMs(Date.now());
    await delay(script.firstTokenMs);
    for (let i = 0; i < (script.toolsFirst ?? 0); i++) {
      const item = create(TurnItemSchema, { itemId: `tool-${i}`, sessionId: id, runId, seq: ++seq, kind: TurnItemKind.TOOL_CALL, toolName: "Read", text: `Read src/file${i}.ts`, output: "ok\n", status: "completed", createdAt: now(), updatedAt: now() });
      proj.items.push(item);
      emit(id, create(SessionEventSchema, { seq, sessionId: id, type: "item.updated", item, occurredAt: now() }));
      await delay(40);
    }
    const itemId = "msg-1";
    const began = Date.now();
    let text = "";
    let item = create(TurnItemSchema, { itemId, sessionId: id, runId, seq: ++seq, kind: TurnItemKind.ASSISTANT_MESSAGE, text: "", streaming: true, status: "running", createdAt: now(), updatedAt: now() });
    const itemSeq = seq;
    for (let i = 0; i < script.pieces.length; ) {
      // Every piece due by now.
      const due = Math.min(script.pieces.length, Math.floor((Date.now() - began) / script.everyMs) + 1);
      for (; i < due; i++) {
        const piece = script.pieces[i]!;
        text += piece;
        timeline.sent.push({ at: Date.now(), chars: text.length });
        if (i === 0) {
          item = create(TurnItemSchema, { ...item, text });
          proj.items.push(item);
          emit(id, create(SessionEventSchema, { seq: itemSeq, sessionId: id, type: "item.updated", item, occurredAt: now() }));
        } else {
          proj.items[proj.items.length - 1] = create(TurnItemSchema, { ...item, text });
          emit(id, create(SessionEventSchema, { seq: 0n, sessionId: id, type: "item.delta", targetItemId: itemId, textDelta: piece, occurredAt: now() }));
        }
      }
      if (i < script.pieces.length) await delay(Math.max(1, began + i * script.everyMs - Date.now()));
    }
    const done = create(TurnItemSchema, { ...item, text, streaming: false, status: "completed", updatedAt: now() });
    proj.items[proj.items.length - 1] = done;
    const idle = create(SessionSchema, { ...s, status: SessionStatus.IDLE, activeRunId: "", updatedAt: now(), progress: { ...s.progress!, lastEventSeq: seq + 2n, phase: "", turnStartedAt: undefined } });
    sessions.set(id, idle);
    proj.session = idle;
    emit(id, create(SessionEventSchema, { seq: ++seq, sessionId: id, type: "item.updated", item: done, occurredAt: now() }));
    emit(id, create(SessionEventSchema, { seq: ++seq, sessionId: id, type: "run.completed", session: idle, run: create(RunSchema, { runId, sessionId: id, ordinal: 1, status: RunStatus.COMPLETED }), occurredAt: now() }));
    timeline.completed = Date.now();
    announce(idle);
  }

  const routes = (router: ConnectRouter) => {
    router.service(LocalService, {
      getStatus: () => w.status,
      listMachines: () => ({ machines: w.machines }),
      listClients: () => ({ clients: w.clients }),
      listProjects: () => ({ projects: w.projects, unreachable: [] }),
      listDevices: () => ({ devices: w.devices }),
      listPairingRequests: () => ({ pairings: [] }),
      listWakes: () => ({ wakes: [] }),
      listSessions: () => ({ sessions: [...sessions.values()], unreachable: [] }),
      async *watch(_req, ctx) {
        const ch = channel<WatchResponse>(ctx.signal);
        screens.add(ch.push);
        ctx.signal.addEventListener("abort", () => screens.delete(ch.push));
        yield create(WatchResponseSchema, { reset: true, status: w.status, machines: w.machines, clients: w.clients, projects: w.projects, devices: w.devices, sessions: [...sessions.values()] });
        yield* ch.drain();
      },
      async *watchSessions(_req, ctx) {
        const ch = channel<WatchSessionsResponse>(ctx.signal);
        watchers.add(ch.push);
        ctx.signal.addEventListener("abort", () => watchers.delete(ch.push));
        yield create(WatchSessionsResponseSchema, { machinesChanged: true, unreachable: [] });
        yield* ch.drain();
      },
      queryWork: () => ({ turns: [], sessions: [] }),
    });
    router.service(SessionService, {
      listProviders: () =>
        create(ListProvidersResponseSchema, {
          maxRuntimeMode: RuntimeMode.FULL_ACCESS,
          providers: [
            create(ProviderInstanceSchema, {
              instanceId: "claude", displayName: "Claude Code", driver: "claude", enabled: true, installed: true, authenticated: true,
              models: [{ slug: "claude-sonnet-4-6", name: "Claude Sonnet 4.6", shortName: "Sonnet 4.6", isDefault: true }],
            }),
          ],
        }),
      async startSession(req) {
        const script = next;
        if (!script) throw new Error("no script set");
        const id = `s-stream-${++n}`;
        const timeline: Timeline = { sessionId: id, startCalled: Date.now(), startAnswered: 0, getSession: [], subscribed: [], sent: [], completed: 0 };
        tl = timeline;
        await delay(script.startMs);
        const now = timestampFromMs(Date.now());
        const runId = `r-${id}`;
        const s = create(SessionSchema, {
          sessionId: id, machineId: req.machineId || "m-local", projectId: req.projectId || "hermesh", agent: "claude", status: SessionStatus.RUNNING,
          activeRunId: runId, createdBy: "owner-1", title: req.initialPrompt.slice(0, 40), createdAt: now, updatedAt: now,
          progress: { turnCount: 1, lastEventSeq: 2n, phase: "thinking", turnStartedAt: now },
        });
        const run = create(RunSchema, { runId, sessionId: id, ordinal: 1, status: RunStatus.RUNNING, prompt: req.initialPrompt });
        const proj = create(SessionProjectionSchema, {
          session: s,
          runs: [run],
          items: [create(TurnItemSchema, { itemId: "user-1", sessionId: id, runId, seq: 1n, kind: TurnItemKind.USER_MESSAGE, status: "completed", text: req.initialPrompt, createdAt: now, updatedAt: now })],
        });
        sessions.set(id, s);
        projections.set(id, proj);
        announce(s);
        finished = run_(script, s, proj, runId, timeline);
        timeline.startAnswered = Date.now();
        return create(StartSessionResponseSchema, { session: s, initialRun: run });
      },
      async getSession(req) {
        if (tl?.sessionId === req.sessionId) tl.getSession.push(Date.now());
        const rtt = (tl?.sessionId === req.sessionId && next?.rttMs) || 0;
        // The machine reads it half a round trip after the call, and the answer takes the other half.
        if (rtt) await delay(rtt / 2);
        const p0 = projections.get(req.sessionId);
        const snap = p0 ? create(SessionProjectionSchema, { ...p0, items: [...p0.items] }) : undefined;
        if (rtt) await delay(rtt / 2);
        const p = snap;
        if (p) return create(GetSessionResponseSchema, { projection: p });
        const s = sessions.get(req.sessionId);
        return create(GetSessionResponseSchema, { projection: create(SessionProjectionSchema, { session: s, items: [] }) });
      },
      async *subscribeSession(req, ctx) {
        if (tl?.sessionId === req.sessionId) tl.subscribed.push(Date.now());
        const rtt = (tl?.sessionId === req.sessionId && next?.rttMs) || 0;
        const ch = channel<SessionEvent>(ctx.signal);
        const set = followers.get(req.sessionId) ?? new Set();
        followers.set(req.sessionId, set);
        // The call reaches the machine half a round trip on; each event takes the other half back.
        if (rtt) await delay(rtt / 2);
        const push = rtt ? (e: SessionEvent) => void setTimeout(() => ch.push(e), rtt / 2) : ch.push;
        // What the machine keeps is sent again from the sequence asked for (items, not deltas).
        const p = projections.get(req.sessionId);
        if (p) for (const it of p.items) if (it.seq > req.afterSeq) push(create(SessionEventSchema, { seq: it.seq, sessionId: req.sessionId, type: "item.updated", item: it }));
        set.add(push);
        ctx.signal.addEventListener("abort", () => set.delete(push));
        yield* ch.drain();
      },
    });
    return router;
  };
  const run_ = (script: Script, s: Session, proj: SessionProjection, runId: string, timeline: Timeline) => run(script, s, proj, runId, timeline).catch((e) => console.error("stream script failed", e));

  fs.rmSync(socket, { force: true });
  const server = http.createServer(connectNodeAdapter({ routes }));
  await new Promise<void>((r) => server.listen(socket, r));
  return {
    socket,
    script: (s) => {
      next = s;
    },
    timeline: () => tl,
    done: () => finished,
    close: () => {
      server.closeAllConnections();
      return new Promise((r) => server.close(() => r()));
    },
  };
}

/**
 * A reply as an agent writes one, the same every run: prose in Chinese and English, lists, a table, code. Every
 * sentence starts with a mark (⟦n⟧ would be Markdown-safe but shows; a plain "§n " reads as text in every block), so
 * the page's text says how far into the source it has drawn.
 */
export function reply(chars: number, parts: { tables?: boolean; code?: boolean } = {}): { text: string; marks: number[] } {
  const marks: number[] = [];
  let text = "";
  let k = 0;
  const mark = () => {
    marks.push(text.length);
    return `§${k++} `;
  };
  const prose = [
    "先看调用链：会话页在收到首个事件前会先读一次快照，然后才开始订阅增量，这里的两次往返决定了首字时间。",
    "The reducer copies the item list on every delta, so the cost of one delta grows with the number of items on the page, not with the size of the delta itself.",
    "渲染侧只重解析仍在书写的那个块，已经定稿的块保持 memo，所以长回复的开销主要来自最后一个块的长度。",
    "Coalescing deltas that arrive within one frame keeps the visible cadence the same while cutting state updates by an order of magnitude.",
  ];
  let section = 0;
  while (text.length < chars) {
    section++;
    text += `### 第 ${section} 部分\n\n`;
    for (let i = 0; i < 3 && text.length < chars; i++) text += `${mark()}${prose[(section + i) % prose.length]}\n\n`;
    if (text.length >= chars) break;
    for (let i = 0; i < 3; i++) text += `- ${mark()}检查 \`packages/core/src/threads.ts\` 的第 ${section * 10 + i} 处，**确认** 增量合并后的行为。\n`;
    text += "\n";
    if (section % 2 === 0) {
      if (parts.tables === false) continue;
      text += "| 指标 | 现状 | 目标 |\n|---|---:|---:|\n";
      for (let i = 0; i < 3; i++) text += `| ${mark()}metric_${section}_${i} | ${section * 7 + i} ms | ${section + i} ms |\n`;
      text += "\n";
    } else if (parts.code !== false) {
      text += "```ts\n";
      for (let i = 0; i < 6; i++) text += `// ${mark()}\nexport const step_${section}_${i} = (xs: readonly string[]) => xs.slice(0, ${i + 1}).join("");\n`;
      text += "```\n\n";
    }
  }
  return { text, marks };
}

/** Cuts text into pieces of about `size` characters (never inside a surrogate pair), as a provider's stream does. */
export function pieces(text: string, size: number): string[] {
  const out: string[] = [];
  const chars = [...text];
  for (let i = 0; i < chars.length; i += size) out.push(chars.slice(i, i + size).join(""));
  return out;
}
