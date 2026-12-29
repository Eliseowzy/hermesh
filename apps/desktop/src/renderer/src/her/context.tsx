import { createContext, useContext } from "react";
import type { BotSummary, DeliveredFile, Methods } from "@hermesh/her-protocol";
import type { Machine } from "@hermesh/proto/local";
import type { HerSource } from "@hermesh/proto/session";
import type { ProgressTaskRef } from "../store";
import type { Environment } from "./connection";

// What every part of the Her page shares: the environment shown, its
// connection, Her (its default assistant), and the page's own state.

/** Which of Her's routines is open, in the panel beside the conversation. */
export type RoutinesRoute = { routine?: string; run?: string };

/**
 * The one place beside the conversation: Her's page (docs/her-panel-demo.html; "settings", for what it was), and the
 * pages her cards and rows open there, each with a way back: her memory, her routines, the files she sent, her
 * skills (one of them by its folder), web search, the browsers, her model (a provider's models by its id), her
 * environment and its storage, and her chat channels: adding one, an account, and one of its places. Progress is a page of its own, and the console a window.
 */
export type Panel =
  | null
  | { kind: "settings"; page?: "memory" }
  | { kind: "routines"; route: RoutinesRoute }
  | { kind: "files"; preview?: { file: DeliveredFile; version: number } }
  | { kind: "reading" }
  | { kind: "skills" }
  | { kind: "skill"; dir: string }
  | { kind: "search" }
  | { kind: "browser" }
  | { kind: "computer" }
  | { kind: "model" }
  | { kind: "provider"; id: string }
  | { kind: "environment" }
  | { kind: "storage" }
  | { kind: "channels" }
  | { kind: "channelAdd"; channel: "weixin" | "feishu" | "telegram" | "lark" | "feishuByHand" }
  | { kind: "channelAccount"; id: string }
  | { kind: "channelPlace"; account: string; place: string };

/** A sheet over the page: another environment, full access for Her, or browser / computer setup. */
export type HerSheet =
  | null
  | { kind: "add" }
  | { kind: "access"; bot: BotSummary; onApproved?: () => void }
  | { kind: "chrome" }
  | { kind: "computer" };

export type Her = {
  /** The environment shown: a machine Her is on for. */
  machine: Machine;
  /**
   * The conversation shown, when it is one of Her's besides her main one: a session of the owner's with Her
   * (docs/her-conversations.md §3.2). Undefined on her page.
   */
  conversation?: string;
  /** Where the conversation shown is, when it is a place on a chat channel (docs/her-channels.md §4.6). */
  source?: HerSource;
  /** What the page's drafts, outbox and composer are kept by: the environment, and the conversation when there is one. */
  key: string;
  /** Every environment. */
  envs: Machine[];
  /** Shows another environment. */
  choose: (machineId: string) => void;
  env: Environment;
  /**
   * Her: the environment's default assistant, the one the apps show for now
   * (docs/her-server.md §9.1). Others her may hold are left alone.
   */
  bot: BotSummary | undefined;
  panel: Panel;
  setPanel: (p: Panel) => void;
  sheet: HerSheet;
  setSheet: (s: HerSheet) => void;
  /** A request on the environment's connection; fails while it is down. */
  call: <M extends keyof Methods & string>(method: M, params: Methods[M][0]) => Promise<Methods[M][1]>;
  /** An action whose failure becomes a toast; resolves to whether it worked. */
  run: (action: () => Promise<unknown>, done?: string) => Promise<boolean>;
  /** The environment's console, in a window of its own; at `page` when one is given ("connectors/github"). */
  openConsole: (page?: string) => void;
  /** Opens Progress (or one sub-agent's post in it) for the conversation on screen. */
  openProgress: (task?: ProgressTaskRef) => void;
  /** Returns from Progress to the conversation on screen. */
  closeProgress: () => void;
};

export const HerContext = createContext<Her | null>(null);

export function useHer(): Her {
  const her = useContext(HerContext);
  if (!her) throw new Error("useHer outside the Her page");
  return her;
}
