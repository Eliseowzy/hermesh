import type { Her } from "./context";

// Her's chat channels as the app sees them (docs/her-channels.md §4.6, §6.8): hermeshd answers the
// channels/* calls on Her's own connection; nothing is pushed, so a page open on them reads again
// every two seconds.

export type ChannelKind = "feishu" | "lark" | "telegram" | "weixin";

export type ChannelAccount = {
  id: string;
  kind: ChannelKind;
  name: string;
  owner: { id: string; name: string };
  created: string;
  status: { state: "connecting" | "connected" | "reconnecting" | "unauthorized" | "failed"; reason?: string };
  places: number;
  claimed: boolean;
  /** What the owner has to do for the account to work. */
  problem?: "claim" | "unauthorized" | "failed";
  /** Telegram: the bot hears only commands in groups. */
  group_privacy?: boolean;
  /** Telegram's @handle, without the @. */
  username?: string;
};

export type ChannelAsker = { id: string; name: string; blocked: boolean; last: string; owner: boolean };

export type ChannelPlace = {
  key: string;
  place: { id: string; kind: "dm" | "group"; name: string };
  /** The owner's direct chat: Her's main conversation. */
  main: boolean;
  conv?: string;
  paused: boolean;
  /** Her is no longer in the group. */
  gone: boolean;
  askers: ChannelAsker[];
  updated: string;
};

/** What a Feishu or Lark app made by hand needs, as a scan sets it up: permissions to import, events and callbacks. */
export type ManualSetup = { scopes: unknown; events: string[]; callbacks: string[] };

/**
 * A QR registration. WeChat's also passes through scanned (confirm on the phone), need_code and bad_code (type the
 * digits the phone shows), or ends blocked (too many wrong digits); its url changes when an unscanned code is refreshed.
 */
export type Registration = {
  state: "waiting" | "scanned" | "need_code" | "bad_code" | "connected" | "expired" | "denied" | "blocked" | "failed";
  url?: string;
  account_id?: string;
  name?: string;
  error?: string;
};

type Calls = {
  "channels/list": [Record<string, never>, { accounts: ChannelAccount[]; kinds: ChannelKind[]; manual?: ManualSetup }];
  "channels/places": [{ account_id: string }, { places: ChannelPlace[] }];
  "channels/set_paused": [{ account_id: string; place: string; on: boolean }, Record<string, never>];
  "channels/set_blocked": [{ account_id: string; person: string; on: boolean }, Record<string, never>];
  "channels/clear": [{ account_id: string; place: string }, Record<string, never>];
  "channels/claim_code": [{ account_id: string }, { code: string; until: string }];
  "channels/remove": [{ account_id: string }, Record<string, never>];
  "channels/connect": [
    { kind: "telegram"; token: string } | { kind: "feishu" | "lark"; app_id: string; app_secret: string },
    { account_id: string; name: string; code: string; until: string },
  ];
  "channels/register": [{ kind: "feishu" | "lark" | "weixin" }, { id: string; url: string; expires: string }];
  "channels/registration": [{ id: string }, Registration];
  "channels/register_cancel": [{ id: string }, Record<string, never>];
  "channels/register_code": [{ id: string; code: string }, Record<string, never>];
};

/** A channels/* call on the environment's connection: hermeshd answers it, not her, so her protocol does not list it. */
export function channelCall<M extends keyof Calls>(her: Pick<Her, "call">, method: M, params: Calls[M][0]): Promise<Calls[M][1]> {
  const call = her.call as unknown as (method: string, params: unknown) => Promise<Calls[M][1]>;
  return call(method, params);
}

type StateKey = "ch.stateClaim" | "ch.stateUnauthorized" | "ch.stateReason" | "ch.stateFailed" | "ch.stateConnected" | "ch.stateConnecting";

/** An account's state in a few words (a key of her:ch.*), and whether the owner has something to do. */
export function accountState(a: ChannelAccount): { key: StateKey; reason?: string; warn: boolean } {
  if (a.problem === "claim") return { key: "ch.stateClaim", warn: true };
  if (a.problem === "unauthorized" || a.status.state === "unauthorized") return { key: "ch.stateUnauthorized", warn: true };
  if (a.problem === "failed" || a.status.state === "failed") {
    return a.status.reason ? { key: "ch.stateReason", reason: a.status.reason, warn: true } : { key: "ch.stateFailed", warn: true };
  }
  if (a.status.state === "connected") return { key: "ch.stateConnected", warn: false };
  return { key: "ch.stateConnecting", warn: false };
}

/** What the 渠道 card says: nothing yet, how many need the owner, or how many are in. */
export function cardState(accounts: ChannelAccount[]): { key: "ch.cardAttention" | "ch.cardNone" | "ch.cardOn"; count?: number; warn: boolean } {
  const problems = accounts.filter((a) => !!a.problem).length;
  if (problems > 0) return { key: "ch.cardAttention", count: problems, warn: true };
  if (accounts.length === 0) return { key: "ch.cardNone", warn: false };
  return { key: "ch.cardOn", count: accounts.length, warn: false };
}

/** The first line of a message a channel brought (docs/her-channels.md §6.3). */
const header = /^\[([^\]\n]+?) ?· 来自 ([^\]\n]+) · 消息号 (m\d+)\]$/;

/** A message a channel brought, apart: where and from whom, what was said, and the group's talk before it. */
export type ChannelMessage = { where: string; from: string; num: string; text: string; background: string };

/** The parts of a message a channel brought; null for the owner's own words in the app. */
export function channelMessage(text: string): ChannelMessage | null {
  const nl = text.indexOf("\n");
  const m = header.exec(nl < 0 ? text : text.slice(0, nl));
  if (!m) return null;
  let rest = nl < 0 ? "" : text.slice(nl + 1);
  let background = "";
  const b = /\n*<background>\n?([\s\S]*?)<\/background>\s*$/.exec(rest);
  if (b) {
    background = b[1].trim();
    rest = rest.slice(0, b.index);
  }
  return { where: m[1], from: m[2], num: m[3], text: rest.trimEnd(), background };
}
