import { useCallback, useEffect, useRef, useState } from "react";
import { agentHistoryCursor, agentsToRead, applyEvents, fromSnapshot, mergeBots, openCallTransport, RpcClient, RpcError, sortBots, withAgentHistory, withHistory, type SessionView } from "@hermesh/her-client";
import type { BotSummary, Event, EventClass, ModelsListResult, PermissionMode, SessionNewResult } from "@hermesh/her-protocol";
import type { HerWaiting, Machine } from "@hermesh/proto/local";
import { local } from "../api";
import { errorText } from "../store";
import { herAdapter } from "./adapter";
import { reachable } from "./environments";
import { keptFrom, type Kept } from "./kept";

// Her's connections while the Her page shows an environment (docs/her-server.md
// §5.1): one for the environment, which follows its assistants (bots/subscribe)
// and models; one for the conversation on screen, opened with bots/open in its
// setup so the snapshot comes ahead of its events. Nothing is open while the
// page is not shown: the sidebar's count and the notifications come from Watch.

export const noModels: ModelsListResult = { models: [], providers: [] };

/** After a connection ended: again in 1 s, then up to every 30 s while it keeps failing. */
const retryIn = (failures: number) => Math.min(30_000, 1000 * 2 ** Math.max(0, failures - 1));

export type Environment = {
  /** Connected: calls go on it. */
  rpc: RpcClient | null;
  bots: BotSummary[];
  botsLoaded: boolean;
  models: ModelsListResult;
  /** Why the last connection failed, while it is down. */
  error: string | null;
};

/** What each environment showed last: it shows at once when the page comes back to it, and while it is offline. */
const keptEnvs = new Map<string, { bots: BotSummary[]; models: ModelsListResult }>();

function fromKept(id: string): Environment {
  const k = keptEnvs.get(id);
  return { rpc: null, bots: k?.bots ?? [], botsLoaded: !!k, models: k?.models ?? noModels, error: null };
}

/**
 * The environment's connection: its assistants and models as her pushes them.
 * It opens while the machine can be reached and her runs there (Watch says
 * when); one that ends opens again after a while. Offline, what was shown last
 * stays.
 */
export function useEnvironment(machine: Machine): Environment {
  const id = machine.machineId;
  const live = reachable(machine);
  const running = !!machine.her?.running;
  const [state, setState] = useState<Environment & { id: string }>(() => ({ id, ...fromKept(id) }));
  const [attempt, setAttempt] = useState(0);
  const failures = useRef(0);
  useEffect(() => {
    if (!live || !running) return;
    let stop = false;
    let rpc: RpcClient | null = null;
    const keep = (patch: Partial<Environment>) =>
      setState((s) => {
        const next = { ...(s.id === id ? s : { id, ...fromKept(id) }), ...patch };
        keptEnvs.set(id, { bots: next.bots, models: next.models });
        return next;
      });
    const transport = openCallTransport(herAdapter(local, id), {
      setup: [
        { method: "bots/subscribe", params: {} },
        { method: "models/list", params: {} },
      ],
      onOpened: ([bots, models]) => {
        if (!bots || "error" in bots) {
          keep({ error: bots && "error" in bots ? bots.error.message : null });
          return transport.close();
        }
        failures.current = 0;
        keep({
          rpc,
          bots: sortBots((bots.result as { bots: BotSummary[] }).bots),
          botsLoaded: true,
          models: models && "result" in models ? (models.result as ModelsListResult) : noModels,
          error: null,
        });
      },
    });
    rpc = new RpcClient(transport);
    const client = rpc;
    client.on("bots/changed", (c) => setState((s) => (s.id === id ? withKept(id, { ...s, bots: sortBots(mergeBots(s.bots, c.bots, c.deleted ?? [])) }) : s)));
    client.on("models/changed", () => {
      client.request("models/list", {}).then((models) => !stop && setState((s) => (s.id === id ? withKept(id, { ...s, models }) : s)), () => {});
    });
    client.onClose(() => {
      if (stop) return;
      setState((s) => (s.id === id ? { ...s, rpc: null } : s));
      failures.current += 1;
      setTimeout(() => !stop && setAttempt((a) => a + 1), retryIn(failures.current));
    });
    return () => {
      stop = true;
      transport.close();
      setState((s) => (s.id === id && s.rpc === client ? { ...s, rpc: null } : s));
    };
  }, [id, live, running, attempt]);
  return state.id === id ? state : { ...fromKept(id) };
}

function withKept<T extends Environment>(id: string, next: T): T {
  keptEnvs.set(id, { bots: next.bots, models: next.models });
  return next;
}

/** What a bot's page never shows: the words as they are written. */
const notStreamed = { exclude: ["text_delta", "thinking_delta", "tool_call_delta", "tool_progress"] as EventClass[] };

/** Initial raw transcript tail requested on a cold `bots/open`; earlier history pages on scroll via `session/history`. */
const initialHistoryLimit = 40;

type BotOpenReply =
  | (SessionNewResult & { resume_epoch?: string; incremental?: false })
  | { session_id: string; incremental: true; resume_epoch?: string; last_seq: number; events?: Event[] };

/** The conversations opened last, the newest last: going back to one shows it at once, and while its machine is offline. */
const keptViews = new Map<string, { session: string; view: SessionView; resumeEpoch?: string }>();

function keepView(key: string, session: string, view: SessionView, resumeEpoch?: string) {
  const prev = keptViews.get(key);
  const epoch = resumeEpoch ?? (prev?.session === session ? prev.resumeEpoch : undefined);
  keptViews.delete(key);
  keptViews.set(key, { session, view, ...(epoch ? { resumeEpoch: epoch } : {}) });
  if (keptViews.size > 10) keptViews.delete(keptViews.keys().next().value!);
}

export function peekHerMode(machineId: string): { botId?: string; mode?: PermissionMode } {
  if (!machineId) return {};
  const bots = keptEnvs.get(machineId)?.bots ?? [];
  const botId = (bots.find((b) => b.default) ?? bots[0])?.id;
  if (botId) {
    const v = keptViews.get(`${machineId}\0${botId}\0`)?.view;
    if (v?.info.permission_mode) return { botId, mode: v.info.permission_mode };
  }
  const prefix = `${machineId}\0`;
  for (const [k, entry] of keptViews) {
    if (k.startsWith(prefix) && entry.view.info.permission_mode) {
      const parts = k.split("\0");
      return { botId: botId ?? (parts[1] || undefined), mode: entry.view.info.permission_mode };
    }
  }
  return { botId };
}

export function noteHerMode(machineId: string, mode: PermissionMode) {
  if (!machineId) return;
  const prefix = `${machineId}\0`;
  for (const [k, entry] of keptViews) {
    if (k.startsWith(prefix)) {
      keptViews.set(k, {
        ...entry,
        view: { ...entry.view, info: { ...entry.view.info, permission_mode: mode } },
      });
    }
  }
}

export type Conversation = {
  view: SessionView | null;
  session: string | null;
  /** The conversation's connection, while it is open, and its id: a message is delivered on it (HerSend). */
  rpc: RpcClient | null;
  connectionId: string | null;
  /** The connection is opening again after it was open: a reply may take a moment. */
  reconnecting: boolean;
  /** her can't start the conversation: no model works in the environment. */
  noModel: boolean;
  loadEarlier: () => Promise<void>;
  /** The page of a sub-agent's own history before what its view has (docs/her-team.md §15.4). */
  loadAgentEarlier: (agentId: string) => Promise<void>;
};

/**
 * An assistant's conversation while its page shows it: opened with `bots/open` in the connection's setup, then
 * every event after it, applied once a frame. Earlier history comes a page
 * at a time when asked for. A cleared conversation is a new session: the page
 * opens that one. `conversation`: another of the assistant's conversations than its main one (docs/her-conversations.md
 * §3.2), opened by its id.
 */
export function useConversation(machine: Machine, bot: BotSummary | undefined, show: (text: string) => void, conversation?: string): Conversation {
  const id = machine.machineId;
  const botId = bot?.id ?? "";
  const key = `${id}\0${botId}\0${conversation ?? ""}`;
  const live = reachable(machine);
  const running = !!machine.her?.running;
  const modelReady = !!machine.her?.modelReady;
  const [got, setGot] = useState<{ key: string; session: string | null; view: SessionView | null; rpc: RpcClient | null; connectionId: string | null; reconnecting: boolean; noModel: boolean }>(() => ({
    key,
    session: keptViews.get(key)?.session ?? null,
    view: keptViews.get(key)?.view ?? null,
    rpc: null,
    connectionId: null,
    reconnecting: false,
    noModel: false,
  }));
  const earlier = useRef<() => Promise<void>>(async () => {});
  const agentEarlier = useRef<(agentId: string) => Promise<void>>(async () => {});
  // A conversation cleared, or detached by her, is opened again.
  const [generation, setGeneration] = useState(0);
  const attached = got.key === key ? got.session : null;
  const sessionNow = conversation ?? bot?.session_id ?? null;
  useEffect(() => {
    if (sessionNow && attached && sessionNow !== attached) setGeneration((g) => g + 1);
  }, [sessionNow]);
  const failures = useRef(0);
  const [attempt, setAttempt] = useState(0);
  // A model connected opens the conversation her refused for want of one; otherwise what the machine says of its
  // models changes nothing on an open conversation (docs/her-sending.md §5.4).
  const refused = got.key === key && got.noModel;
  useEffect(() => {
    if (modelReady && refused) setGeneration((g) => g + 1);
  }, [modelReady]);

  useEffect(() => {
    if (!botId || !live || !running) return;
    let stop = false;
    let session: string | null = null;
    let view: SessionView | null = null;
    let pending: Event[] = [];
    let frame = 0;
    let rpc: RpcClient | null = null;
    let connectionId: string | null = null;
    let resumeEpoch: string | undefined;
    const publish = (patch: Partial<typeof got> = {}) => {
      if (view && session) keepView(key, session, view, resumeEpoch);
      setGot((g) => ({
        ...(g.key === key ? g : { key, session: null, view: null, rpc: null, connectionId: null, reconnecting: false, noModel: false }),
        session,
        view,
        rpc,
        connectionId,
        ...patch,
      }));
    };
    const flush = () => {
      frame = 0;
      if (!view || !session || pending.length === 0) return;
      view = applyEvents(view, pending);
      pending = [];
      publish();
    };
    const prior = keptViews.get(key);
    const openParams = {
      bot_id: botId,
      events: notStreamed,
      history_limit: initialHistoryLimit,
      ...(conversation && { conversation }),
      ...(prior?.resumeEpoch && {
        session_id: prior.session,
        resume_epoch: prior.resumeEpoch,
        after_seq: prior.view.lastSeq,
      }),
    };
    const transport = openCallTransport(herAdapter(local, id), {
      setup: [{ method: "bots/open", params: openParams }],
      onOpened: ([r], opened) => {
        if (!r || "error" in r) {
          const kind = r && "error" in r ? new RpcError(r.error as never).kind : "";
          // Deleted meanwhile: the list hears of it too. Without a model, the page says so.
          if (kind === "no_model") publish({ noModel: true });
          else if (r && "error" in r && kind !== "bot_not_found") show(r.error.message);
          return;
        }
        failures.current = 0;
        const result = r.result as BotOpenReply;
        session = result.session_id;
        connectionId = opened;
        if (result.resume_epoch) resumeEpoch = result.resume_epoch;
        if (result.incremental && prior && prior.session === result.session_id) {
          let next = applyEvents(prior.view, [...(result.events ?? []), ...pending]);
          if (result.last_seq > next.lastSeq) next = { ...next, lastSeq: result.last_seq };
          view = next;
        } else if ("snapshot" in result) {
          // Events up to the snapshot are in it already: applyEvents skips them by seq.
          view = applyEvents(fromSnapshot(result.snapshot), pending);
        }
        pending = [];
        publish({ noModel: false, reconnecting: false });
      },
    });
    rpc = new RpcClient(transport);
    const client = rpc;
    client.on("session/event", (p) => {
      if (p.session_id !== session) return;
      pending.push(p.event);
      if (!frame) frame = requestAnimationFrame(flush);
    });
    client.on("session/detached", (p) => {
      if (p.session_id === session && !stop) setGeneration((g) => g + 1);
    });
    let paging: Promise<void> | null = null;
    earlier.current = () => {
      const cursor = view?.before;
      if (!cursor || !session) return Promise.resolve();
      paging ??= client
        .request("session/history", { session_id: session, before: cursor })
        .then((page) => {
          if (stop || !view || view.before !== cursor) return;
          view = withHistory(view, page);
          publish();
          // The sub-agents this page brought the launch of, whose history her did not send with the snapshot.
          for (const id of agentsToRead(view)) void agentEarlier.current(id);
        })
        .catch((e) => {
          if (!stop) show(errorText(e));
        })
        .finally(() => (paging = null));
      return paging;
    };
    // A sub-agent's earlier history is read on the same connection, with the cursor its page gave: one page at a
    // time for each agent, and a page that comes after its view moved on is dropped.
    const agentPaging = new Map<string, Promise<void>>();
    agentEarlier.current = (agentId) => {
      const agent = view?.agents.find((a) => a.id === agentId);
      const cursor = agent && agentHistoryCursor(agent);
      if (!cursor || !session) return Promise.resolve();
      let page = agentPaging.get(agentId);
      if (!page) {
        page = client
          .request("session/history", { session_id: session, before: cursor })
          .then((p) => {
            if (stop || !view || view.agents.find((a) => a.id === agentId)?.view.before !== cursor) return;
            view = withAgentHistory(view, agentId, p);
            publish();
          })
          .catch((e) => {
            if (!stop) show(errorText(e));
          })
          .finally(() => agentPaging.delete(agentId));
        agentPaging.set(agentId, page);
      }
      return page;
    };
    client.onClose(() => {
      if (stop) return;
      rpc = null;
      connectionId = null;
      setGot((g) => (g.key === key ? { ...g, rpc: null, connectionId: null, reconnecting: g.session !== null } : g));
      failures.current += 1;
      setTimeout(() => !stop && setAttempt((a) => a + 1), retryIn(failures.current));
    });
    return () => {
      stop = true;
      earlier.current = async () => {};
      agentEarlier.current = async () => {};
      cancelAnimationFrame(frame);
      transport.close();
      setGot((g) => (g.key === key && g.rpc === client ? { ...g, rpc: null, connectionId: null } : g));
    };
  }, [id, botId, conversation, live, running, generation, attempt]);

  const loadEarlier = useCallback(() => earlier.current(), []);
  const loadAgentEarlier = useCallback((agentId: string) => agentEarlier.current(agentId), []);
  if (got.key === key)
    return { view: got.view, session: got.session, rpc: got.rpc, connectionId: got.connectionId, reconnecting: got.reconnecting, noModel: got.noModel, loadEarlier, loadAgentEarlier };
  const kept = keptViews.get(key);
  return { view: kept?.view ?? null, session: kept?.session ?? null, rpc: null, connectionId: null, reconnecting: false, noModel: false, loadEarlier, loadAgentEarlier };
}

/**
 * What hermeshd keeps of the environment's Her (kept.ts), asked for when the
 * page shows the environment: what the page shows while the environment has
 * nothing of its own yet, such as after the app restarted.
 */
export function useKept(machineId: string): Kept | null {
  const [got, setGot] = useState<{ id: string; kept: Kept | null }>({ id: machineId, kept: null });
  useEffect(() => {
    let stop = false;
    local.getHerConversation({ machineId }).then(
      (r) => !stop && setGot({ id: machineId, kept: keptFrom(r) }),
      () => {},
    );
    return () => {
      stop = true;
    };
  }, [machineId]);
  return got.id === machineId ? got.kept : null;
}

/**
 * The messages this device keeps for an environment's assistants until it is
 * back (ListHerWaiting): asked for when the page shows the environment, when
 * the machine comes and goes, and when `refresh` says something changed.
 */
export function useWaiting(machine: Machine): { list: HerWaiting[]; refresh: () => Promise<HerWaiting[]> } {
  const id = machine.machineId;
  const live = reachable(machine);
  const [got, setGot] = useState<{ id: string; list: HerWaiting[] }>({ id, list: [] });
  useEffect(() => {
    let stop = false;
    local.listHerWaiting({ machineId: id }).then(
      (r) => !stop && setGot({ id, list: r.waiting }),
      () => {},
    );
    return () => {
      stop = true;
    };
  }, [id, live]);
  // The list as it is now, also to the caller: whether a message is kept there.
  const refresh = useCallback(
    () =>
      local.listHerWaiting({ machineId: id }).then(
        (r) => {
          setGot({ id, list: r.waiting });
          return r.waiting;
        },
        () => [] as HerWaiting[],
      ),
    [id],
  );
  return { list: got.id === id ? got.list : [], refresh };
}
