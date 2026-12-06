import { createClient, type Client as RpcClient } from "@connectrpc/connect";
import { createConnectTransport } from "@connectrpc/connect-node";
import {
  applyWatch,
  codingAgentTitle,
  displayTitle,
  emptyWorld,
  filterNotices,
  herNotices,
  herSnapshots,
  noticeDiff,
  noticeSnapshots,
  pairingNotice,
  pendingQuestion,
  requestNotice,
  stepMachineUpdates,
  turnDoneBody,
  withKnownState,
  type HerSnapshot,
  type MachineUpdateWatchState,
  type NoticeSnapshot,
} from "@hermesh/core";
import { LocalService, type Client, type GetStatusResponse, type Machine, type PairingDetails } from "@hermesh/proto/local";
import { HerLatestKind } from "@hermesh/proto/machine";
import { ActorKind, SessionService, SessionStatus, type Session } from "@hermesh/proto/session";
import { app, BrowserWindow, nativeTheme, Notification, type NativeImage } from "electron";
import fs from "node:fs";
import path from "node:path";
import { isAppearance, isDarkPalette, isLightPalette, resolvePalette, themeSourceOf, type Palette } from "../shared/appearance";
import type { Command, Preferences } from "../shared/bridge";
import { i18n, languages, type Language } from "../shared/i18n";
import { command } from "./ipc";
import { noticeIcon } from "./noticeIcon";
import { socketPath } from "./paths";
import { platform } from "./platform";
import { viewingNoticeTarget, syncWindowsAppearance } from "./windows";

// What reaches the owner while no window may be open: the main process
// follows hermeshd itself (LocalService.Watch: everything once, then each
// change, no polling), posts notifications for what changed, and keeps what
// it saw for the menu bar.

export type World = {
  /** null: hermeshd cannot be reached. */
  status: GetStatusResponse | null;
  sessions: Session[];
  clients: Client[];
  machines: Machine[];
  pairings: PairingDetails[];
};
export const world: World = { status: null, sessions: [], clients: [], machines: [], pairings: [] };

export const worldListeners = new Set<() => void>();
let watchMessages = 0;
let watchReconnects = 0;
let worldBroadcasts = 0;
export const notifyPerfStats = () => ({ watchMessages, watchReconnects, worldBroadcasts, worldListeners: worldListeners.size });
const changed = () => {
  worldBroadcasts++;
  worldListeners.forEach((f) => f());
};

// --- Preferences (the settings window sets them) ---

const defaults: Preferences = { appearance: "system", preferredLight: "light", preferredDark: "dark", notifyHerReply: true, notifyHerRequest: true, notifyStarted: true, notifyQuestion: true, notifyResult: true, menuBadge: true, language: "system", stayOnline: true, keepAwakeLidClosed: false };
let prefs: Preferences | undefined;
let legacy: { keepDaemonOnQuit?: boolean; stayOnline?: boolean } = {};
const prefsFile = () => path.join(app.getPath("userData"), "preferences.json");

export function preferences(): Preferences {
  if (!prefs) {
    try {
      const raw = JSON.parse(fs.readFileSync(prefsFile(), "utf8"));
      legacy = { keepDaemonOnQuit: raw.keepDaemonOnQuit, stayOnline: raw.stayOnline };
      delete raw.keepDaemonOnQuit;
      if (typeof raw.notifyResult !== "boolean") {
        const old = [raw.notifyFailed, raw.notifyTurnDone].filter((value) => typeof value === "boolean");
        raw.notifyResult = old.length === 0 || old.includes(true);
      }
      delete raw.notifyFailed;
      delete raw.notifyTurnDone;
      const appearance = isAppearance(raw.appearance) ? raw.appearance : defaults.appearance;
      const preferredLight = isLightPalette(raw.preferredLight) ? raw.preferredLight : isLightPalette(appearance) ? appearance : defaults.preferredLight;
      const preferredDark = isDarkPalette(raw.preferredDark) ? raw.preferredDark : isDarkPalette(appearance) ? appearance : defaults.preferredDark;
      prefs = { ...defaults, ...raw, appearance, preferredLight, preferredDark };
    } catch {
      prefs = { ...defaults };
    }
  }
  return prefs!;
}

export function activePalette(): Palette {
  return resolvePalette(preferences(), nativeTheme.shouldUseDarkColors);
}

export async function migrateStayOnline(loginItem: () => Promise<{ on: boolean }> | { on: boolean }, setLoginItem: (on: boolean) => unknown) {
  preferences();
  if (typeof legacy.stayOnline === "boolean") return;
  if (typeof legacy.keepDaemonOnQuit === "boolean") {
    const on = legacy.keepDaemonOnQuit || (await loginItem()).on;
    setPreferences({ stayOnline: on });
  } else {
    setPreferences({ stayOnline: preferences().stayOnline });
  }
  await setLoginItem(preferences().stayOnline);
}

export function applyAppearance() {
  const src = themeSourceOf(preferences().appearance);
  if (nativeTheme.themeSource !== src) nativeTheme.themeSource = src;
  syncWindowsAppearance();
}

export function setPreferences(p: Partial<Preferences>): Preferences {
  const before = preferences();
  const next = { ...before };
  for (const k of ["notifyHerReply", "notifyHerRequest", "notifyStarted", "notifyQuestion", "notifyResult", "menuBadge", "stayOnline", "keepAwakeLidClosed"] as const) if (typeof p[k] === "boolean") next[k] = p[k];
  if (p.language === "system" || languages.includes(p.language as Language)) next[kLanguage] = p.language!;
  if (isLightPalette(p.preferredLight)) next.preferredLight = p.preferredLight;
  if (isDarkPalette(p.preferredDark)) next.preferredDark = p.preferredDark;
  if (isAppearance(p.appearance)) {
    next.appearance = p.appearance;
    if (isLightPalette(p.appearance)) next.preferredLight = p.appearance;
    if (isDarkPalette(p.appearance)) next.preferredDark = p.appearance;
  }
  prefs = next;
  legacy.stayOnline = next.stayOnline;
  applyAppearance();
  fs.mkdirSync(path.dirname(prefsFile()), { recursive: true });
  fs.writeFileSync(prefsFile(), JSON.stringify(next));
  for (const w of BrowserWindow.getAllWindows()) if (!w.isDestroyed()) w.webContents.send("preferences", next);
  if (next.stayOnline !== before.stayOnline) stayOnlineListeners.forEach((f) => f(next.stayOnline));
  if (next.keepAwakeLidClosed !== before.keepAwakeLidClosed) lidSleepListeners.forEach((f) => f(next.keepAwakeLidClosed));
  changed();
  return next;
}
const kLanguage = "language" as const;

export const stayOnlineListeners = new Set<(on: boolean) => void>();
export const lidSleepListeners = new Set<(on: boolean) => void>();

// --- Notifications ---

const mac = platform.token === "mac";

export type Posted = { id: string; title: string; subtitle: string; body: string; click(): void };
export const posted: Posted[] = [];
const shown = new Map<string, Notification>();

function post(
  id: string,
  title: string,
  subtitle: string,
  body: string,
  open: Command,
  opts: { silent?: boolean; icon?: NativeImage } = {},
) {
  withdraw(id);
  const renderedBody = !mac && subtitle ? `${subtitle}\n${body}` : body;
  const n = new Notification({
    id,
    title,
    subtitle: mac && subtitle ? subtitle : undefined,
    body: renderedBody,
    icon: opts.icon,
    silent: opts.silent ?? false,
  });
  const p: Posted = { id, title, subtitle, body, click: () => command(open) };
  n.on("click", p.click);
  shown.set(id, n);
  posted.push(p);
  if (posted.length > 50) withdraw(posted[0].id);
  n.show();
}

function withdraw(id: string) {
  shown.get(id)?.close();
  shown.delete(id);
  const i = posted.findIndex((x) => x.id === id);
  if (i >= 0) posted.splice(i, 1);
}

let seen = new Map<string, NoticeSnapshot>();
let since: Date | undefined;

function noticeSessions(sessionApi: RpcClient<typeof SessionService>) {
  const unnamed = i18n.t(world.status?.machineOnly ? "main:anAgent" : "main:disconnectedGrant");
  const grant = (s: Session) => (s.createdBy === "owner" ? i18n.t("common:sidebar.you") : world.clients.find((c) => c.clientId === s.createdBy)?.label ?? unnamed);
  const look = new Date();
  for (const n of filterNotices(noticeDiff(seen, world.sessions, grant, since), preferences())) {
    const target = `session:${n.sessionId}`;
    if (viewingNoticeTarget(target)) continue;
    const icon =
      n.kind === "started"
        ? noticeIcon({ kind: "handoff", agent: n.agent, fromHer: Boolean(n.fromHer) })
        : noticeIcon({ kind: "agent", agent: n.agent });
    const silent = n.kind === "turnDone" || n.kind === "started";
    // The avatar says which agent; one without an avatar is named in the title.
    const show = (title: string, subtitle: string, body: string) =>
      post(`session-${n.kind}-${n.sessionId}`, icon ? title : [codingAgentTitle(n.agent), title].filter(Boolean).join(" · "), subtitle, body, `open:${n.sessionId}`, { silent, icon });

    if (n.kind === "question" && n.pendingRequestId) {
      const reqId = n.pendingRequestId;
      void sessionApi.getSession({ sessionId: n.sessionId }, { timeoutMs: 3000 }).then(
        ({ projection }) => projection?.requests.find((r) => r.requestId === reqId),
        () => undefined,
      ).then((req) => {
        const current = world.sessions.find((s) => s.sessionId === n.sessionId);
        if (current && current.pendingRequestId === reqId && preferences().notifyQuestion && !viewingNoticeTarget(target)) {
          const formatted = requestNotice(displayTitle(current), req);
          show(formatted.title, formatted.subtitle, formatted.body);
        }
      });
      continue;
    }

    if (n.kind !== "turnDone") {
      show(n.title, n.subtitle, n.body);
      continue;
    }
    // BASIC watch snapshots omit reply text and runs. Read the finished turn only when it will notify.
    const turn = world.sessions.find((s) => s.sessionId === n.sessionId)?.progress?.turnCount;
    void sessionApi.getSession({ sessionId: n.sessionId }, { timeoutMs: 3000 }).then(({ projection }) => {
      const s = projection?.session;
      if (s?.progress?.turnCount !== turn) return undefined;
      const run = projection?.runs.find((r) => r.ordinal === turn);
      return turnDoneBody(s?.result ?? "", run?.author?.kind === ActorKind.OWNER ? run.prompt : "");
    }, () => undefined).then((preview) => {
      const current = world.sessions.find((s) => s.sessionId === n.sessionId);
      if (current?.status === SessionStatus.IDLE && current.progress?.turnCount === turn &&
          preferences().notifyResult && !viewingNoticeTarget(target)) show(n.title, n.subtitle, preview || n.body);
    });
  }

  // Withdraw lingering question/request banners once answered or archived on any device.
  const waitingIds = new Set(
    world.sessions
      .filter((s) => s.status !== SessionStatus.ARCHIVED && Boolean(pendingQuestion(s)?.questionId || s.pendingRequestId))
      .map((s) => `session-question-${s.sessionId}`),
  );
  for (const p of posted.filter((x) => x.id.startsWith("session-question-"))) {
    if (!waitingIds.has(p.id)) withdraw(p.id);
  }

  seen = noticeSnapshots(world.sessions);
  since ??= look;
}

let herSeen: Map<string, HerSnapshot> | undefined;

function noticeHer() {
  if (herSeen) {
    for (const n of herNotices(herSeen, world.machines)) {
      const isRequest = n.kind === HerLatestKind.QUESTION || n.kind === HerLatestKind.APPROVAL;
      const enabled = isRequest ? preferences().notifyHerRequest : preferences().notifyHerReply;
      if (!enabled || viewingNoticeTarget(`her:${n.machineId}:${n.botId}`)) continue;
      const icon = !n.botName || n.botName === "Her"
        ? noticeIcon({ kind: "her", mood: isRequest ? "paw" : "happy" })
        : undefined;
      post(`her-${n.machineId}-${n.botId}`, n.title, n.subtitle, n.body, `her:${n.machineId}`, { icon });
    }
    for (const m of world.machines) {
      if (m.her?.enabled && m.her.unread === 0) for (const p of posted.filter((x) => x.id.startsWith(`her-${m.machineId}-`))) withdraw(p.id);
    }
  }
  herSeen = herSnapshots(world.machines);
}

const pairingId = (code: string) => `pairing-${code}`;
let notifiedPairings = new Set<string>();

function noticePairings() {
  const now = new Set(world.pairings.map((p) => p.code));
  for (const p of world.pairings) {
    if (notifiedPairings.has(p.code) || viewingNoticeTarget(`pairing:${p.code}`)) continue;
    const n = pairingNotice(p);
    post(pairingId(p.code), n.title, n.subtitle, n.body, `pairing:${p.code}`, { icon: noticeIcon({ kind: "shield" }) });
  }
  for (const code of notifiedPairings) if (!now.has(code)) withdraw(pairingId(code));
  notifiedPairings = now;
}

let machineUpdatesSeen = new Map<string, MachineUpdateWatchState>();
let machineUpdateFailures = new Set<string>();
let machineUpdatesSeenStatus = new Set<string>();

function noticeMachineUpdates() {
  const step = stepMachineUpdates(machineUpdatesSeen, machineUpdateFailures, world.machines, Date.now(), machineUpdatesSeenStatus);
  machineUpdatesSeen = step.next;
  machineUpdateFailures = step.failures;
  machineUpdatesSeenStatus = step.seenStatus;
  for (const n of step.notices) {
    if (world.machines.find((m) => m.machineId === n.machineId)?.local) continue;
    post(`machine-update-${n.machineId}`, n.title, "", n.body, `searchMachine:${n.machineId}`);
  }
}

export async function reportLocalUpdate(req: { availableVersion?: string; requestId?: string; phase?: string; error?: string }) {
  try {
    const transport = createConnectTransport({ baseUrl: "http://hermeshd", httpVersion: "1.1", useBinaryFormat: true, nodeOptions: { socketPath: socketPath() } });
    const local = createClient(LocalService, transport);
    await local.reportLocalUpdate(req, { timeoutMs: 2000 });
  } catch {
    // hermeshd may be restarting or unreachable.
  }
}

// --- Following hermeshd ---

let wakeRetry: (() => void) | undefined;
let watchAbort: AbortController | undefined;
let pauseWatch = false;

export function wakeWatch() {
  pauseWatch = false;
  wakeRetry?.();
  wakeRetry = undefined;
}

export async function resolveTerminalProxyEnv(agent: string): Promise<{ setEnv: Record<string, string>; unsetEnv: string[] } | undefined> {
  if (!agent) return undefined;
  try {
    const transport = createConnectTransport({ baseUrl: "http://hermeshd", httpVersion: "1.1", useBinaryFormat: true, nodeOptions: { socketPath: socketPath() } });
    const local = createClient(LocalService, transport);
    const res = await local.resolveTerminalProxyEnv({ agent }, { timeoutMs: 1500 });
    return { setEnv: res.setEnv, unsetEnv: res.unsetEnv };
  } catch {
    return undefined;
  }
}

export function setWatchPaused(paused: boolean) {
  pauseWatch = paused;
  if (paused) {
    watchAbort?.abort();
    if (world.status !== null) {
      world.status = null;
      world.sessions = [];
      world.clients = [];
      world.machines = [];
      world.pairings = [];
      changed();
    }
  } else {
    wakeWatch();
  }
}

export function watch() {
  (async () => {
    for (;;) {
      if (pauseWatch) {
        await new Promise<void>((r) => {
          const timer = setTimeout(r, 1000);
          wakeRetry = () => {
            clearTimeout(timer);
            r();
          };
        });
        wakeRetry = undefined;
        continue;
      }
      let w = emptyWorld;
      const transport = createConnectTransport({ baseUrl: "http://hermeshd", httpVersion: "1.1", useBinaryFormat: true, nodeOptions: { socketPath: socketPath() } });
      const local = createClient(LocalService, transport);
      const sessionApi = createClient(SessionService, transport);
      const abort = new AbortController();
      watchAbort = abort;
      watchReconnects++;
      try {
        for await (const m of local.watch({}, { signal: abort.signal })) {
          watchMessages++;
          if (pauseWatch) break;
          const before = w;
          w = applyWatch(w, m);
          world.status = w.status ?? null;
          world.clients = w.clients;
          world.machines = w.machines;
          world.sessions = withKnownState(w.sessions, world.machines);
          world.pairings = world.status?.initialized ? w.pairings : [];
          if (w.sessions !== before.sessions || w.machines !== before.machines) noticeSessions(sessionApi);
          if (w.machines !== before.machines) {
            noticeHer();
            noticeMachineUpdates();
          }
          if (w.pairings !== before.pairings) noticePairings();
          if (w !== before) changed();
        }
      } catch (e) {
        if (!pauseWatch && !abort.signal.aborted) console.warn("hermeshd watch:", e);
      } finally {
        abort.abort();
        if (watchAbort === abort) watchAbort = undefined;
      }
      if (world.status !== null) {
        world.status = null;
        changed();
      }
      if (pauseWatch) continue;
      await new Promise<void>((r) => {
        const timer = setTimeout(r, 1000);
        wakeRetry = () => {
          clearTimeout(timer);
          r();
        };
      });
      wakeRetry = undefined;
    }
  })();
}
