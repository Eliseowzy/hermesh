import { createClient, type Client as RpcClient } from "@connectrpc/connect";
import { createConnectTransport } from "@connectrpc/connect-node";
import {
  applyWatch,
  codingAgentTitle,
  displayTitle,
  emptyWorld,
  filterNotices,
  finishedTurns,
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
import { LocalService, type Activity, type Client, type GetStatusResponse, type InviteForMe, type Machine, type PairingDetails, type SharedSession, type ShareRequest } from "@hermesh/proto/local";
import { HerLatestKind } from "@hermesh/proto/machine";
import { PublishMode, PublishedViewerState, type PublishedSession } from "@hermesh/proto/publish";
import { ActorKind, SessionService, SessionStatus, type Session } from "@hermesh/proto/session";
import { app, BrowserWindow, nativeTheme, Notification } from "electron";
import fs from "node:fs";
import path from "node:path";
import { isAppearance, isDarkPalette, isLightPalette, resolvePalette, themeSourceOf, type Palette } from "../shared/appearance";
import type { Command, Preferences } from "../shared/bridge";
import { i18n, languages, type Language } from "../shared/i18n";
import { notificationShown, quiet } from "./activity";
import { command } from "./ipc";
import { noticeIcon } from "./noticeIcon";
import { createNotifier, guardNotice, type Posted } from "./notifyPost";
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
  activity?: Activity;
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

const defaults: Preferences = { appearance: "system", preferredLight: "light", preferredDark: "dark", notifyHerReply: true, notifyHerRequest: true, notifyStarted: false, notifyQuestion: true, notifyResult: true, reportInUse: true, menuBadge: true, language: "system", launchAtLogin: true, keepAwakeLidClosed: false };
let prefs: Preferences | undefined;
let legacy: { keepDaemonOnQuit?: boolean; stayOnline?: boolean; launchAtLogin?: boolean } = {};
const prefsFile = () => path.join(app.getPath("userData"), "preferences.json");

export function preferences(): Preferences {
  if (!prefs) {
    try {
      const raw = JSON.parse(fs.readFileSync(prefsFile(), "utf8"));
      legacy = { keepDaemonOnQuit: raw.keepDaemonOnQuit, stayOnline: raw.stayOnline, launchAtLogin: raw.launchAtLogin };
      delete raw.keepDaemonOnQuit;
      delete raw.stayOnline;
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

/**
 * Opening at login, as an older app chose it: its Run in Background (which also kept the service
 * on quit, as it now always does), or before that keeping the service on quit.
 */
export async function migrateLaunchAtLogin(loginItem: () => Promise<{ on: boolean }> | { on: boolean }, setLoginItem: (on: boolean) => unknown) {
  preferences();
  if (typeof legacy.launchAtLogin === "boolean") return;
  if (typeof legacy.stayOnline === "boolean") {
    setPreferences({ launchAtLogin: legacy.stayOnline });
  } else if (typeof legacy.keepDaemonOnQuit === "boolean") {
    setPreferences({ launchAtLogin: legacy.keepDaemonOnQuit || (await loginItem()).on });
  } else {
    setPreferences({ launchAtLogin: preferences().launchAtLogin });
  }
  await setLoginItem(preferences().launchAtLogin);
}

export function applyAppearance() {
  const src = themeSourceOf(preferences().appearance);
  if (nativeTheme.themeSource !== src) nativeTheme.themeSource = src;
  syncWindowsAppearance();
}

export function setPreferences(p: Partial<Preferences>): Preferences {
  const before = preferences();
  const next = { ...before };
  for (const k of ["notifyHerReply", "notifyHerRequest", "notifyStarted", "notifyQuestion", "notifyResult", "reportInUse", "menuBadge", "launchAtLogin", "keepAwakeLidClosed"] as const) if (typeof p[k] === "boolean") next[k] = p[k];
  if (p.language === "system" || languages.includes(p.language as Language)) next[kLanguage] = p.language!;
  if (isLightPalette(p.preferredLight)) next.preferredLight = p.preferredLight;
  if (isDarkPalette(p.preferredDark)) next.preferredDark = p.preferredDark;
  if (isAppearance(p.appearance)) {
    next.appearance = p.appearance;
    if (isLightPalette(p.appearance)) next.preferredLight = p.appearance;
    if (isDarkPalette(p.appearance)) next.preferredDark = p.appearance;
  }
  prefs = next;
  legacy.launchAtLogin = next.launchAtLogin;
  applyAppearance();
  fs.mkdirSync(path.dirname(prefsFile()), { recursive: true });
  fs.writeFileSync(prefsFile(), JSON.stringify(next));
  for (const w of BrowserWindow.getAllWindows()) if (!w.isDestroyed()) w.webContents.send("preferences", next);
  if (next.launchAtLogin !== before.launchAtLogin) launchAtLoginListeners.forEach((f) => f(next.launchAtLogin));
  if (next.keepAwakeLidClosed !== before.keepAwakeLidClosed) lidSleepListeners.forEach((f) => f(next.keepAwakeLidClosed));
  changed();
  return next;
}
const kLanguage = "language" as const;

export const launchAtLoginListeners = new Set<(on: boolean) => void>();
export const lidSleepListeners = new Set<(on: boolean) => void>();

// --- Notifications ---

const mac = platform.token === "mac";

export type { Posted };
const notifier = createNotifier<Command>({
  mac,
  createNotification: (opts) => new Notification(opts),
  onOpen: (open) => command(open),
  onShown: notificationShown,
});
export const posted: Posted[] = notifier.posted;
const { post, withdraw } = notifier;

let seen = new Map<string, NoticeSnapshot>();
let since: Date | undefined;

function noticeSessions(sessionApi: RpcClient<typeof SessionService>) {
  const previous = seen;
  const previousSince = since;
  const look = new Date();
  seen = noticeSnapshots(world.sessions);
  since ??= look;
  const unnamed = i18n.t(world.status?.machineOnly ? "main:anAgent" : "main:disconnectedGrant");
  const grant = (s: Session) => (s.createdBy === "owner" ? i18n.t("common:sidebar.you") : world.clients.find((c) => c.clientId === s.createdBy)?.label ?? unnamed);
  for (const n of filterNotices(noticeDiff(previous, world.sessions, grant, previousSince), preferences())) {
    const target = `session:${n.sessionId}`;
    if (viewingNoticeTarget(target) || (n.kind !== "started" && quiet())) continue;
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
          current.seenTurns < (turn ?? 0) && preferences().notifyResult && !viewingNoticeTarget(target)) show(n.title, n.subtitle, preview || n.body);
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
  // And how a turn ended, once the owner has seen it on any device.
  for (const s of world.sessions) {
    if (s.status !== SessionStatus.ARCHIVED && (s.seenTurns === 0 || s.seenTurns < finishedTurns(s))) continue;
    for (const id of [`session-turnDone-${s.sessionId}`, `session-failed-${s.sessionId}`]) {
      if (posted.some((p) => p.id === id)) withdraw(id);
    }
  }
}

let herSeen: Map<string, HerSnapshot> | undefined;

function noticeHer() {
  const previous = herSeen;
  herSeen = herSnapshots(world.machines);
  if (!previous) return;
  for (const n of herNotices(previous, world.machines)) {
    const isRequest = n.kind === HerLatestKind.QUESTION || n.kind === HerLatestKind.APPROVAL;
    const enabled = isRequest ? preferences().notifyHerRequest : preferences().notifyHerReply;
    if (!enabled || quiet() || viewingNoticeTarget(`her:${n.machineId}:${n.botId}`)) continue;
    const icon = !n.botName || n.botName === "Her"
      ? noticeIcon({ kind: "her", mood: isRequest ? "paw" : "happy" })
      : undefined;
    post(`her-${n.machineId}-${n.botId}`, n.title, n.subtitle, n.body, `her:${n.machineId}`, { icon });
  }
  for (const m of world.machines) {
    if (m.her?.enabled && m.her.unread === 0) for (const p of posted.filter((x) => x.id.startsWith(`her-${m.machineId}-`))) withdraw(p.id);
  }
}

const pairingId = (code: string) => `pairing-${code}`;
let notifiedPairings = new Set<string>();

function noticePairings() {
  const previous = notifiedPairings;
  const now = new Set(world.pairings.map((p) => p.code));
  notifiedPairings = now;
  for (const p of world.pairings) {
    if (previous.has(p.code) || viewingNoticeTarget(`pairing:${p.code}`)) continue;
    const n = pairingNotice(p);
    post(pairingId(p.code), n.title, n.subtitle, n.body, `pairing:${p.code}`, { icon: noticeIcon({ kind: "shield" }) });
  }
  for (const code of previous) if (!now.has(code)) withdraw(pairingId(code));
}

// A request to observe a session, once, on the device that made its link (only it can confirm, docs/collaboration.md §3.1).
const shareRequestId = (offerId: string) => `share-${offerId}`;
let notifiedShareRequests = new Set<string>();

function noticeShareRequests(requests: ShareRequest[]) {
  const previous = notifiedShareRequests;
  const here = requests.filter((r) => r.here);
  const now = new Set(here.map((r) => r.offerId));
  notifiedShareRequests = now;
  for (const r of here) {
    if (previous.has(r.offerId) || viewingNoticeTarget(`share:${r.sessionId}`)) continue;
    const s = world.sessions.find((x) => x.sessionId === r.sessionId);
    const name = r.requester?.name || (r.requester?.ownerId ?? "").slice(0, 8);
    post(shareRequestId(r.offerId), i18n.t("share:notice.title", { name }), s ? displayTitle(s) : "", i18n.t("share:notice.body"), `share:${r.sessionId}`, { icon: noticeIcon({ kind: "shield" }) });
  }
  for (const id of previous) if (!now.has(id)) withdraw(shareRequestId(id));
}

// Someone asks to see a session shared on the web, once (docs/session-web-share.md §5.4); withdrawn once answered.
const pageAskId = (viewerId: string) => `publish-${viewerId}`;
let notifiedPageAsks = new Set<string>();

function noticePageAsks(pages: PublishedSession[]) {
  const previous = notifiedPageAsks;
  const asks = pages.flatMap((p) => (p.mode === PublishMode.PEOPLE ? p.viewers.filter((v) => v.state === PublishedViewerState.ASKED).map((v) => ({ p, v })) : []));
  const now = new Set(asks.map(({ v }) => v.viewerId));
  notifiedPageAsks = now;
  for (const { p, v } of asks) {
    if (previous.has(v.viewerId) || viewingNoticeTarget(`publish:${p.sessionId}`)) continue;
    const s = world.sessions.find((x) => x.sessionId === p.sessionId);
    post(pageAskId(v.viewerId), i18n.t("share:web.notice", { name: v.name || v.accountHint }), s ? displayTitle(s) : "", i18n.t("share:web.noticeBody"), `publish:${p.sessionId}`, { icon: noticeIcon({ kind: "shield" }) });
  }
  for (const id of previous) if (!now.has(id)) withdraw(pageAskId(id));
}

// An email invite to this account (§4.10), once; withdrawn once taken or gone.
const shareInviteId = (offerId: string) => `share-invite-${offerId}`;
let notifiedShareInvites = new Set<string>();

function noticeShareInvites(invites: InviteForMe[]) {
  const previous = notifiedShareInvites;
  const now = new Set(invites.map((v) => v.offerId));
  notifiedShareInvites = now;
  for (const v of invites) {
    if (previous.has(v.offerId)) continue;
    const name = v.sharer?.name || (v.sharer?.ownerId ?? "").slice(0, 8);
    post(shareInviteId(v.offerId), i18n.t("share:notice.invited", { name }), "", i18n.t("share:notice.invitedBody"), `shareInvite:${v.offerId}`, { icon: noticeIcon({ kind: "shield" }) });
  }
  for (const id of previous) if (!now.has(id)) withdraw(shareInviteId(id));
}

// A session someone confirmed sharing with this account, once; not those
// already shared when the app started.
let notifiedSharedWithMe: Set<string> | undefined;

function noticeSharedWithMe(shared: SharedSession[]) {
  const previous = notifiedSharedWithMe;
  notifiedSharedWithMe = new Set(shared.map((x) => x.shareId));
  if (!previous) return;
  for (const x of shared) {
    if (previous.has(x.shareId) || viewingNoticeTarget(`session:${x.sessionId}`)) continue;
    const name = x.sharer?.name || (x.sharer?.ownerId ?? "").slice(0, 8);
    post(`share-ready-${x.shareId}`, i18n.t("share:notice.ready", { name }), x.session ? displayTitle(x.session) : "", i18n.t("share:notice.readyBody"), `open:${x.sessionId}`, { icon: noticeIcon({ kind: "shield" }) });
  }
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
      world.activity = undefined;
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
          world.activity = w.activity;
          if (w.sessions !== before.sessions || w.machines !== before.machines) guardNotice(() => noticeSessions(sessionApi));
          if (w.machines !== before.machines) {
            guardNotice(noticeHer);
            guardNotice(noticeMachineUpdates);
          }
          if (w.pairings !== before.pairings) guardNotice(noticePairings);
          if (w.sharing !== before.sharing && w.sharing) {
            const sh = w.sharing;
            guardNotice(() => noticeShareRequests(sh.requests));
            guardNotice(() => noticeShareInvites(sh.invitesForMe));
            guardNotice(() => noticeSharedWithMe(sh.sharedWithMe));
          }
          if (w.published !== before.published && w.published) {
            const pages = w.published.sessions;
            guardNotice(() => noticePageAsks(pages));
          }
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
