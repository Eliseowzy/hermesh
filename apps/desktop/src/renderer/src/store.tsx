import { createContext, useCallback, useContext, useEffect, useLayoutEffect, useMemo, useRef, useState, useSyncExternalStore, type ReactNode } from "react";
import { clone } from "@bufbuild/protobuf";
import { timestampFromDate } from "@bufbuild/protobuf/wkt";
import { ConnectError } from "@connectrpc/connect";
import type { Activity, Client, Device, GetStatusResponse, Machine, MigrationDecision, MigrationRunningPolicy, PairingDetails, Project, PublishedSessions, Sharing, Unreachable, Wake } from "@hermesh/proto/local";
import { MigrationPhase } from "@hermesh/proto/local";
import type { ConnectMethod } from "@hermesh/ui";
import { RewindMode, SessionSchema, SessionStatus, type AttachmentRef, type ModelSelection, type Session } from "@hermesh/proto/session";
import { local, sessions as sessionApi } from "./api";
import { isMigrationActivePhase, migrationDropBadgeText, preflightForDesktop, type MigrationJob, type MigrationJobPhase } from "./migration";
import {
  createGitRefreshScheduler,
  displayTitle,
  parseSessionReadState,
  reconcileSessionReadState,
  sessionView,
  unreadCompletedSessionIds,
  unreachableMachines,
  withKnownState,
  type GitRefreshScheduler,
  type SectionNewTarget,
  type SessionFilter,
  type SessionReadState,
  type SessionView,
} from "@hermesh/core";
import { clampSidebarWidth, conversationMin, sidebarWidth as defaultSidebarWidth, type Peek, type SideYield } from "./layout";
import { closePane as closePaneOf, dropSession, focusedPane, focusPane as focusPaneOf, isSplit, paneById, paneMinWidth, panesOf, paneShowing, parseSplit, showIn, showMade, singlePane, type DropSide, type PaneSelection, type Split } from "./split/model";
import { openedSession, windowKind } from "./windowKind";
import { useFirstRunDone, useProgress } from "./firstrun/progress";
import { notNow, setNotNow, startPage } from "./start";
import { useWorld } from "./useWorld";
import { changedKeys, mergeReadState, withKeys } from "./windowSync";
import { i18n } from "../../shared/i18n";
import { needsUpdate, signingErrorKey, workspaceKeptError } from "./skew";
import { noteRelay } from "./connection";
import { syncKnownPrsFromSessions } from "./session/githubRefs";

// What the window knows: the owner's world as hermeshd pushes it
// (useWorld: no polling), plus the window's own state (selection, list
// view, open sheet, toast).

export type Data = {
  /** undefined until the first answer; null when hermeshd cannot be reached. */
  status: GetStatusResponse | null | undefined;
  clients: Client[];
  machines: Machine[];
  projects: Project[];
  projectsUnreachable: Unreachable[];
  pairings: PairingDetails[];
  devices: Device[];
  /** What this owner shares and is shared (docs/collaboration.md); undefined until it comes. */
  sharing: Sharing | undefined;
  /** The sessions this owner shares as web pages (docs/session-web-share.md); undefined until they come. */
  published: PublishedSessions | undefined;
  activity: Activity | undefined;
};

export type Selection =
  | { kind: "overview" }
  | ({ kind: "newSession" } & SectionNewTarget)
  | { kind: "session"; id: string }
  | { kind: "her"; machine?: string }
  | { kind: "progress"; machine?: string; task?: ProgressTaskRef };

/** The session area's panes show for these; any other page takes the whole area, the panes kept for when it goes. */
export const showsPanes = (s: Selection): s is PaneSelection => s.kind === "session" || s.kind === "newSession";

export type ProgressTaskRef = { agent: string; fromHer?: boolean };

export type RewindTurnChoice = {
  turn: number;
  text: string;
  attachments: AttachmentRef[];
  checkpointId?: string;
  hasGitCheckpoint: boolean;
};

/** An agent whose own conversations the import sheet offers (docs/session-import.md §2.2). */
export type ImportAgent = { instanceId: string; driver: string; name: string };

export type Sheet =
  | { kind: "newGrant"; method?: ConnectMethod }
  // Turning MCP connections on (docs/connect-methods.md); then: the sheet it was asked from.
  | { kind: "mcpOn"; then?: "newGrant" }
  | { kind: "addMachine" }
  | { kind: "addProject"; machineId?: string; agent?: string; then?: (projectId: string, worktree: boolean) => void; group?: { root?: string; id?: string } }
  | { kind: "projectGroup"; machineId: string; projectId: string }
  | { kind: "addDevice" }
  | { kind: "enterCode" }
  | { kind: "usageLimits" }
  | { kind: "pairing"; code: string; details?: PairingDetails }
  | { kind: "scope"; clientId: string; renew: boolean }
  | { kind: "wake"; clientId: string; agent: string; wake?: Wake; code?: string; name?: string }
  | {
      kind: "confirm";
      title: string;
      message: string;
      button: string;
      run: (eraseHer: boolean) => Promise<unknown>;
      done?: string;
      herData?: { name: string; offline: boolean };
      safe?: boolean;
      secondary?: { button: string; safe?: boolean; run: () => Promise<unknown>; done?: string };
    }
  | {
      kind: "rewind";
      sessionId: string;
      machineId?: string;
      turn: number;
      turns?: RewindTurnChoice[];
      promptText: string;
      attachments: AttachmentRef[];
      checkpointId?: string;
      hasGitCheckpoint: boolean;
      activeBgCount: number;
      running: boolean;
      hasDraft: boolean;
      onDone?: (mode: RewindMode, chosen: { turn: number; text: string; attachments: AttachmentRef[] }) => void;
    }
  | { kind: "installProvider"; machineId: string; agent: string }
  // An agent's own conversations in a project's folder, to import (docs/session-import.md).
  | { kind: "importSessions"; machineId: string; agents: ImportAgent[]; instanceId?: string; projectId?: string }
  | { kind: "providerProxy"; machineId: string; agent: string }
  | { kind: "erase" }
  | { kind: "herOff"; machineId: string; machineName: string }
  | { kind: "archive"; title: string; uncommitted: number; files: string[]; run: (deleteFiles: boolean) => void }
  // Without an account (docs/cold-start-prd.md §6.2): what needs one says so first; then signing in.
  | { kind: "needSignIn"; what: "newGrant" | "addMachine" | "enterCode" }
  | { kind: "signIn"; way: "official" | "own" | "join" | "another"; link?: string; then?: "addDevice" }
  // Sharing a session with another person (docs/collaboration.md §3): its owner's panel, an invite opened here, an observer's list of who is here.
  | { kind: "share"; machineId: string; sessionId: string; title: string }
  | { kind: "shareAccept"; url: string }
  // Sharing a session as a web page (docs/session-web-share.md).
  | { kind: "publish"; sessionId: string; title: string }
  | {
      kind: "migrate";
      sessionId: string;
      targetMachineId: string;
      initialDecision?: MigrationDecision;
      excludePaths?: string[];
      targetModel?: ModelSelection;
      runningPolicy?: MigrationRunningPolicy;
      queuedPrompt?: string;
    };

export type StartMigrationParams = {
  session: Session;
  targetMachineId: string;
  targetProjectId?: string;
  targetModel?: ModelSelection;
  runningPolicy?: MigrationRunningPolicy;
  excludePaths?: string[];
  allowLargeTransfer?: boolean;
  queuedPrompt?: string;
};

export type Toast = { text: string; undo?: () => void; failed?: boolean; action?: ToastAction; id: number };
/** A toast's own button besides Undo (e.g. Open). */
export type ToastAction = { label: string; run: () => void };

export const defaultView = () => sessionView({ metadata: false });

type UI = {
  /** What the window shows: with panes, what the focused one does. */
  selection: Selection;
  /** The session area's panes, one unless it is split; kept while another page shows. */
  split: Split;
  inspector: boolean;
  /** The background panel is shown, in the info card's place. */
  background: boolean;
  /** The background task open in the background panel. */
  bgTask: string | null;
  sidebar: boolean;
  sidebarWidth: number;
  peek: Peek;
  /** A panel beside the conversation wants the sidebar's room (layout.ts `useSidebarYield`): beside it, or enlarged. */
  sideYield: SideYield;
  /** The person brought the sidebar back while a panel beside the conversation had it give way, for as long as the panel is open. */
  sideKept: boolean;
  /** The person brought the sidebar back while a panel was enlarged: every enlarged panel keeps it, until they put it away there. */
  sideInMax: boolean;
  view: SessionView;
  viewChosen: boolean;
  archived: boolean;
  collapsed: string[];
  pinnedOrder: string[];
  activeOrder: string[];
  sectionOrder: Record<string, string[]>;
  /** Colours chosen for projects no machine keeps an icon for (ProjectMark.tsx), by name. */
  projectColors: Record<string, ProjectColor>;
  searching: boolean;
  renaming: string | null;
  searchFor: Partial<SessionFilter>;
  sheet: Sheet | null;
  toast: Toast | null;
  dismissed: string[];
  frontRequest: string | null;
  upgrading: boolean;
  herAgents: { waits: number; running: number } | null;
};

export type Store = Data &
  UI & {
    width: number;
    sessions: Session[];
    unreadSessions: ReadonlySet<string>;
    workVersion: number;
    sessionsUnreachable: Unreachable[];
    sessionsLoaded: boolean;
    moreSessions: boolean;
    loadOlderSessions: () => void;
    /** The window is in front and visible: what it shows counts as seen. */
    foreground: boolean;
    /** The least the session area needs beside the sidebar: a conversation, or its panes. */
    areaMin: number;
    /** A selection goes in the focused pane, unless a pane already shows it. */
    set: (patch: Partial<UI>) => void;
    select: (id: string) => void;
    /** Shows something in a pane, or, for a page that is no pane's, closes it (the last one: shows that page). */
    showInPane: (paneId: string, selection: Selection) => void;
    focusPane: (paneId: string) => void;
    closePane: (paneId: string) => void;
    /** A session dropped on a side of a pane, or in it. */
    dropInPane: (sessionId: string, paneId: string, side: DropSide) => void;
    setSplit: (change: (s: Split) => Split) => void;
    /** A session made from what a pane shows (`from`: a session's fork; null: a new session started) opens in that pane; the current one stays so. */
    openMade: (from: string | null, sessionId: string) => void;
    /** A session gone (archived, deleted, no longer shared): its pane closes, or the overview shows. */
    leaveSession: (sessionId: string) => void;
    refresh: () => Promise<void>;
    run: (action: () => Promise<unknown>, done?: string) => Promise<boolean>;
    show: (text: string, undo?: () => void, failed?: boolean, action?: ToastAction) => void;
    migrations: Record<string, MigrationJob>;
    requestMigrateSession: (session: Session, targetMachineId: string) => void;
    startMigration: (params: StartMigrationParams) => void;
    cancelMigration: (migrationId: string) => Promise<void>;
    abortPendingMigration: (sessionId: string, migrationId?: string) => Promise<void>;
    dismissMigration: (sessionId: string) => void;
    queueMigrationPrompt: (sessionId: string, text: string) => void;
    setPendingArchived: (ids: readonly string[], archived: boolean | null) => void;
    noteArchiveCleanup: (id: string, title: string | null) => void;
    inspectSessionsGit: (ids: string | Iterable<string>, opts?: { force?: boolean }) => void;
    setVisibleSessionIds: (ids: ReadonlySet<string>) => void;
  };

export const Ctx = createContext<Store | null>(null);
export const StoreRefCtx = createContext<{ readonly current: Store } | null>(null);

export function useStore(): Store {
  const s = useContext(Ctx);
  if (!s) throw new Error("useStore outside HermeshProvider");
  return s;
}

/**
 * Stable imperative handle to the latest Store that NEVER triggers consumer
 * re-renders when background sessions, window width, or toasts change.
 */
export function useStoreRef(): { readonly current: Store } {
  const ref = useContext(StoreRefCtx);
  if (!ref) throw new Error("useStoreRef outside HermeshProvider");
  return ref;
}

export function errorText(e: unknown): string {
  if (needsUpdate(e)) return i18n.t("common:needsUpdate.text");
  const signKey = signingErrorKey(e);
  if (signKey) return i18n.t(`common:signing.${signKey}`);
  // A Connect error's message starts with its code ("[permission_denied] …"); people see the words only.
  const raw = e instanceof ConnectError ? e.rawMessage : (e instanceof Error ? e.message : String(e)).replace(/^\[[a-z_]+\] /, "");
  const kept = workspaceKeptError(raw);
  if (kept) return kept.path ? i18n.t("common:workspaceKept.textPath", { path: kept.path }) : i18n.t("common:workspaceKept.text");
  return raw;
}

function saved(key: string, fallback: boolean): boolean {
  try {
    const v = localStorage.getItem(key);
    return v === null ? fallback : v === "1";
  } catch {
    return fallback;
  }
}

export function save(key: string, v: boolean) {
  try {
    localStorage.setItem(key, v ? "1" : "0");
  } catch {
    // Preferences are a convenience; without storage they just don't stick.
  }
}

export interface ProjectColor {
  color: number;
  noLetter: boolean;
}

// Kept in "main-view": what is the main window's own, and the sidebar's preferences, which sessions' own windows share.
const ownKeys = ["selection", "split", "sidebar", "sidebarWidth"] as const;
const sharedKeys = ["view", "viewChosen", "archived", "collapsed", "pinnedOrder", "activeOrder", "sectionOrder", "projectColors"] as const;
type SharedView = Pick<UI, (typeof sharedKeys)[number]>;
type SavedView = Pick<UI, (typeof ownKeys)[number]> & SharedView;
function parseProjectColors(raw: unknown): Record<string, ProjectColor> | undefined {
  if (!raw || typeof raw !== "object" || Array.isArray(raw)) return undefined;
  const out: Record<string, ProjectColor> = {};
  for (const [k, v] of Object.entries(raw as Record<string, Partial<ProjectColor> | null>)) {
    if (Number.isInteger(v?.color) && v!.color! >= 0) out[k] = { color: v!.color!, noLetter: v!.noLetter === true };
  }
  return out;
}
function parseSectionOrder(raw: unknown): Record<string, string[]> | undefined {
  if (!raw || typeof raw !== "object" || Array.isArray(raw)) return undefined;
  const out: Record<string, string[]> = {};
  for (const [k, v] of Object.entries(raw)) {
    if (Array.isArray(v)) out[k] = v.filter((x): x is string => typeof x === "string");
  }
  return out;
}
const strings = (v: unknown): string[] => (Array.isArray(v) ? v.filter((x): x is string => typeof x === "string") : []);
function sharedView(v: Partial<Record<keyof SharedView, unknown>>): SharedView {
  const chosen = v.viewChosen === true;
  return {
    view: chosen ? sessionView(v.view as Partial<SessionView> | undefined) : defaultView(),
    viewChosen: chosen,
    archived: v.archived === true,
    collapsed: strings(v.collapsed),
    pinnedOrder: strings(v.pinnedOrder),
    activeOrder: strings(v.activeOrder),
    sectionOrder: parseSectionOrder(v.sectionOrder) ?? {},
    projectColors: parseProjectColors(v.projectColors) ?? {},
  };
}
/** The state after a patch: a selection also shows in the panes. */
function patched(u: UI, patch: Partial<UI>): UI {
  const next = { ...u, ...patch };
  if (patch.selection && !patch.split && showsPanes(patch.selection)) next.split = showIn(u.split, patch.selection);
  return next;
}
/** The state with its panes changed: the window shows what the focused one does. */
const withSplit = (u: UI, split: Split): UI => (split === u.split ? u : { ...u, split, selection: showsPanes(u.selection) ? focusedPane(split).show : u.selection });
/** One session gone from the panes, or from the window when it is the only one. */
function left(u: UI, paneId: string, to: Selection = { kind: "overview" }): UI {
  return isSplit(u.split) ? withSplit(u, closePaneOf(u.split, paneId)) : { ...u, selection: to };
}

function savedView(): Partial<SavedView> {
  if (windowKind === "auxiliary") return {};
  try {
    const v = JSON.parse(localStorage.getItem("main-view") ?? "{}") as Omit<Partial<SavedView>, "selection"> & {
      split?: unknown;
      selection?: { kind?: string; id?: string; machineId?: string; projectId?: string; machine?: string; task?: ProgressTaskRef };
    };
    let selection: Selection | undefined;
    if (v.selection?.kind === "list") {
      selection = undefined;
    } else if (v.selection?.kind === "thread" && v.selection.id) {
      selection = { kind: "session", id: v.selection.id };
    } else if (v.selection?.kind === "newThread") {
      selection = { kind: "newSession", machineId: v.selection.machineId, projectId: v.selection.projectId };
    } else {
      selection = v.selection as Selection | undefined;
    }
    const own = openedSession(location.hash);
    if (own) selection = { kind: "session", id: own };
    // A session's own window opens with the session area alone.
    const split = windowKind === "session" ? undefined : parseSplit(v.split);
    return {
      selection,
      split: selection && showsPanes(selection) ? showIn(split ?? singlePane(selection), selection) : split,
      sidebar: windowKind === "session" ? false : v.sidebar,
      sidebarWidth: typeof v.sidebarWidth === "number" && Number.isFinite(v.sidebarWidth) ? clampSidebarWidth(v.sidebarWidth) : undefined,
      ...sharedView(v),
    };
  } catch {
    return {};
  }
}

function readStateOf(raw: string | null): SessionReadState | null {
  try {
    return raw ? parseSessionReadState(JSON.parse(raw)) : null;
  } catch {
    return null;
  }
}

function savedReadState(): SessionReadState | null {
  if (windowKind === "auxiliary") return null;
  try {
    return readStateOf(localStorage.getItem("session-read-state"));
  } catch {
    return null;
  }
}

/** Saves what is read here, with what was read in other windows. */
function saveReadState(state: SessionReadState) {
  try {
    localStorage.setItem("session-read-state", JSON.stringify(mergeReadState(state, savedReadState())));
  } catch { /* Read watermarks are optional when storage is unavailable. */ }
}

export function HermeshProvider({ children }: { children: ReactNode }) {
  const world = useWorld();
  const unreachable = useMemo(() => unreachableMachines(world.machines), [world.machines]);
  const status = world.down ? null : world.loaded ? world.status : undefined;
  const relayUp = status === undefined || status?.relayConnected === true;
  useEffect(() => noteRelay(relayUp), [relayUp]);
  useEffect(() => syncKnownPrsFromSessions(world.sessions), [world.sessions]);
  const data = useMemo<Data>(
    () => ({ status, clients: world.clients, machines: world.machines, projects: world.projects, projectsUnreachable: unreachable, pairings: world.pairings, devices: world.devices, sharing: world.sharing, published: world.published, activity: world.activity }),
    [status, world.clients, world.machines, world.projects, unreachable, world.pairings, world.devices, world.sharing, world.published, world.activity],
  );
  const [pendingArchived, setPendingArchivedState] = useState<Record<string, { archived: boolean; at: Date }>>({});
  const awaitingCleanup = useRef(new Map<string, string>());
  const sessions = useMemo(() => {
    const base = withKnownState(world.sessions, world.machines);
    const keys = Object.keys(pendingArchived);
    if (keys.length === 0) return base;
    return base.map((s) => {
      const p = pendingArchived[s.sessionId];
      if (!p || (s.status === SessionStatus.ARCHIVED) === p.archived) return s;
      const copy = clone(SessionSchema, s);
      copy.status = p.archived ? SessionStatus.ARCHIVED : SessionStatus.IDLE;
      copy.updatedAt = timestampFromDate(p.at);
      return copy;
    });
  }, [world.sessions, world.machines, pendingArchived]);
  const [ui, setUI] = useState<UI>(() => ({
    selection: { kind: "overview" },
    split: singlePane(),
    inspector: saved("inspector", true),
    background: false,
    bgTask: null,
    sidebar: true,
    sidebarWidth: defaultSidebarWidth,
    peek: null,
    sideYield: null,
    sideKept: false,
    sideInMax: saved("sideInMax", false),
    view: defaultView(),
    viewChosen: false,
    archived: false,
    collapsed: [],
    pinnedOrder: [],
    activeOrder: [],
    sectionOrder: {},
    projectColors: {},
    searching: false,
    renaming: null,
    searchFor: {},
    sheet: null,
    toast: null,
    dismissed: [],
    frontRequest: null,
    upgrading: false,
    herAgents: null,
    ...Object.fromEntries(Object.entries(savedView()).filter(([, v]) => v !== undefined)),
  }));
  const [readState, setReadState] = useState<SessionReadState | null>(() => savedReadState());
  const opened = useRef(ui.selection);
  const started = useRef(false);
  // The main window's first page is chosen once the first run is over (docs/cold-start-tech.md §3.4.3).
  const progress = useProgress();
  const firstRunDone = useFirstRunDone();
  const firstRun = progress !== null || !firstRunDone;
  useEffect(() => {
    const s = world.status;
    if (started.current || windowKind !== "main" || !world.loaded || !s || !(s.initialized || s.machineOnly || s.localMachineEnabled)) return;
    if (firstRun && !s.initialized && !s.machineOnly) return;
    started.current = true;
    const kind = startPage({ machines: world.machines, machineOnly: s.machineOnly, notNow: notNow(), onSession: opened.current.kind === "session" });
    if (kind) setUI((u) => (u.selection === opened.current ? patched(u, { selection: { kind } }) : u));
  }, [world.loaded, world.status, world.machines, firstRun]);
  useEffect(() => {
    if (world.machines.some((m) => m.her?.enabled)) setNotNow(false);
  }, [world.machines]);
  // Each window saves what changed in it only; what another one saved (`storage`) counts as saved here. In a layout
  // effect: none comes between a change and its save, which would take the other's for a change made here.
  const savedUI = useRef<SavedView>(ui);
  useLayoutEffect(() => {
    if (windowKind === "auxiliary") return;
    const changed = [...(windowKind === "main" ? ownKeys : []), ...sharedKeys].filter((k) => ui[k] !== savedUI.current[k]);
    savedUI.current = ui;
    if (changed.length === 0) return;
    try {
      localStorage.setItem("main-view", withKeys(localStorage.getItem("main-view"), Object.fromEntries(changed.map((k) => [k, ui[k]]))));
    } catch { /* Main-window context is optional when storage is unavailable. */ }
  }, [ui]);
  useEffect(() => {
    if (windowKind === "auxiliary") return;
    const onStorage = (e: StorageEvent) => {
      if (e.key === "session-read-state") {
        const other = readStateOf(e.newValue);
        setReadState((own) => mergeReadState(own, other));
      }
      if (e.key !== "main-view" || e.newValue === null) return;
      const changed = changedKeys(sharedKeys, e.oldValue, e.newValue);
      if (changed.length === 0) return;
      const theirs = sharedView(JSON.parse(e.newValue));
      const patch: Partial<SharedView> = Object.fromEntries(changed.map((k) => [k, theirs[k]]));
      savedUI.current = { ...savedUI.current, ...patch };
      setUI((u) => ({ ...u, ...patch }));
    };
    window.addEventListener("storage", onStorage);
    return () => window.removeEventListener("storage", onStorage);
  }, []);
  const [width, setWidth] = useState(() => window.innerWidth);
  useEffect(() => {
    const resize = () => setWidth(window.innerWidth);
    window.addEventListener("resize", resize);
    return () => window.removeEventListener("resize", resize);
  }, []);
  const toastTimer = useRef<ReturnType<typeof setTimeout>>(undefined);

  const refresh = world.refreshStatus;

  const set = useCallback((patch: Partial<UI>) => {
    if (patch.inspector !== undefined) save("inspector", patch.inspector);
    if (patch.sideInMax !== undefined) save("sideInMax", patch.sideInMax);
    setUI((u) => patched(u, patch));
  }, []);
  const setSplit = useCallback((change: (s: Split) => Split) => setUI((u) => withSplit(u, change(u.split))), []);
  const focusPane = useCallback((id: string) => setSplit((s) => focusPaneOf(s, id)), [setSplit]);
  const closePane = useCallback((id: string) => setSplit((s) => closePaneOf(s, id)), [setSplit]);
  const showInPane = useCallback((paneId: string, selection: Selection) => {
    setUI((u) => (!paneById(u.split, paneId) ? u : !showsPanes(selection) ? left(u, paneId, selection) : withSplit(u, showIn(u.split, selection, paneId))));
  }, []);
  const dropInPane = useCallback((sessionId: string, paneId: string, side: DropSide) => {
    setUI((u) => {
      const split = dropSession(u.split, sessionId, paneId, side);
      return { ...u, split, selection: focusedPane(split).show };
    });
  }, []);
  const openMade = useCallback((from: string | null, id: string) => {
    setUI((u) => {
      const split = showsPanes(u.selection) && showMade(u.split, from, id);
      return split ? withSplit(u, split) : patched(u, { selection: { kind: "session", id } });
    });
  }, []);
  const leaveSession = useCallback((id: string) => {
    setUI((u) => {
      const pane = paneShowing(u.split, id);
      if (pane && isSplit(u.split)) return left(u, pane.id);
      return u.selection.kind === "session" && u.selection.id === id ? { ...u, selection: { kind: "overview" } } : u;
    });
  }, []);

  const show = useCallback((text: string, undo?: () => void, failed?: boolean, action?: ToastAction) => {
    clearTimeout(toastTimer.current);
    const id = Date.now();
    setUI((u) => ({ ...u, toast: { text, undo, failed, action, id } }));
    toastTimer.current = setTimeout(() => setUI((u) => (u.toast?.id === id ? { ...u, toast: null } : u)), 5200);
  }, []);

  const setPendingArchived = useCallback((ids: readonly string[], archived: boolean | null) => {
    if (ids.length === 0) return;
    const at = new Date();
    setPendingArchivedState((prev) => {
      let changed = false;
      const next = { ...prev };
      for (const id of ids) {
        if (archived === null) {
          if (id in next) {
            delete next[id];
            changed = true;
          }
        } else if (next[id]?.archived !== archived) {
          next[id] = { archived, at };
          changed = true;
        }
      }
      return changed ? next : prev;
    });
  }, []);

  const noteArchiveCleanup = useCallback((id: string, title: string | null) => {
    if (title === null) awaitingCleanup.current.delete(id);
    else awaitingCleanup.current.set(id, title);
  }, []);

  useEffect(() => {
    setPendingArchivedState((prev) => {
      const keys = Object.keys(prev);
      if (keys.length === 0) return prev;
      let changed = false;
      const next = { ...prev };
      for (const s of world.sessions) {
        const p = next[s.sessionId];
        if (p && (s.status === SessionStatus.ARCHIVED) === p.archived) {
          delete next[s.sessionId];
          changed = true;
        }
      }
      return changed ? next : prev;
    });
    for (const s of world.sessions) {
      if (s.status === SessionStatus.ARCHIVED && !s.workspaceStrategy?.archiveCleanupPending && awaitingCleanup.current.has(s.sessionId)) {
        const title = awaitingCleanup.current.get(s.sessionId)!;
        awaitingCleanup.current.delete(s.sessionId);
        if (s.workspaceStrategy?.worktreeKept) {
          show(i18n.t("common:sidebar.archivedKept", { title }));
        }
      }
    }
  }, [world.sessions, show]);

  const run = useCallback(
    async (action: () => Promise<unknown>, done?: string) => {
      try {
        await action();
        if (done) show(done);
        await refresh();
        return true;
      } catch (e) {
        const signer = signingErrorKey(e) === "declined" ? await window.hermesh?.signerUpdate().catch(() => undefined) : undefined;
        if (signer) {
          setUI((u) => ({
            ...u,
            sheet: {
              kind: "confirm",
              title: i18n.t("common:signing.title"),
              message: i18n.t("common:signing.body", { version: signer }),
              button: i18n.t("common:signing.button"),
              done: i18n.t("common:signing.updated"),
              safe: true,
              run: async () => window.hermesh?.updateSigner(),
            },
          }));
        } else show(errorText(e), undefined, true);
        return false;
      }
    },
    [refresh, show],
  );

  const [windowForeground, setWindowForeground] = useState(() =>
    typeof document !== "undefined" ? !document.documentElement.classList.contains("blurred") && document.visibilityState === "visible" : true,
  );
  useEffect(() => {
    const syncVisibility = () => {
      setWindowForeground(!document.documentElement.classList.contains("blurred") && document.visibilityState === "visible");
    };
    const offFocus = window.hermesh?.onWindowFocus((focused) => {
      setWindowForeground(focused && document.visibilityState === "visible");
    });
    document.addEventListener("visibilitychange", syncVisibility);
    return () => {
      offFocus?.();
      document.removeEventListener("visibilitychange", syncVisibility);
    };
  }, []);
  const sessionsLoaded = world.loaded && world.status !== undefined && (world.status.initialized || world.status.machineOnly || world.status.localMachineEnabled);
  const isAuxiliaryWindow = windowKind === "auxiliary";
  const viewedSessionId = ui.selection.kind === "session" ? ui.selection.id : null;
  // Every session a pane shows is in view.
  const inPanes = showsPanes(ui.selection) ? panesOf(ui.split).flatMap((p) => (p.show.kind === "session" ? [p.show.id] : [])).join("\n") : "";
  const inPanesRef = useRef(inPanes);
  inPanesRef.current = inPanes;
  const readBootstrapNowRef = useRef<number | null>(null);
  const reconciledRead = useMemo(() => {
    if (!sessionsLoaded || isAuxiliaryWindow) return { state: readState, changed: false };
    if (readBootstrapNowRef.current === null) readBootstrapNowRef.current = Date.now();
    const nowMs = readBootstrapNowRef.current;
    let out: { state: SessionReadState | null; changed: boolean } = { state: readState, changed: false };
    for (const id of inPanes.split("\n")) {
      const next = reconcileSessionReadState(out.state, sessions, { nowMs, viewedSessionId: id || null, foreground: windowForeground });
      out = { state: next.state, changed: out.changed || next.changed };
    }
    return out;
  }, [sessionsLoaded, isAuxiliaryWindow, readState, sessions, inPanes, windowForeground]);
  const effectiveReadState = reconciledRead.state;
  useEffect(() => {
    if (!reconciledRead.changed || !reconciledRead.state) return;
    setReadState(reconciledRead.state);
    saveReadState(reconciledRead.state);
  }, [reconciledRead]);
  const unreadSessions = useMemo(
    () => (isAuxiliaryWindow ? new Set<string>() : unreadCompletedSessionIds(sessions, effectiveReadState)),
    [isAuxiliaryWindow, sessions, effectiveReadState],
  );
  // A session's own window is named by the session in its current pane (the Window menu lists it so).
  const shownSession = windowKind === "session" ? sessions.find((s) => s.sessionId === viewedSessionId) : undefined;
  const windowTitle = (shownSession && displayTitle(shownSession)) || "Hermesh";
  useEffect(() => {
    if (windowKind === "session") document.title = windowTitle;
  }, [windowTitle]);
  const sessionsRef = useRef(sessions);
  sessionsRef.current = sessions;
  const dataRef = useRef(data);
  dataRef.current = data;
  const uiRef = useRef(ui);
  uiRef.current = ui;

  const [migrations, setMigrations] = useState<Record<string, MigrationJob>>({});
  const migrationsRef = useRef(migrations);
  migrationsRef.current = migrations;
  const migrationTimers = useRef<Map<string, ReturnType<typeof setTimeout>>>(new Map());

  const hasActiveMigration = useMemo(
    () => Object.values(migrations).some((m) => isMigrationActivePhase(m.phase)),
    [migrations],
  );
  useEffect(() => {
    window.hermesh?.setMigrationPowerHold(hasActiveMigration);
    return () => {
      if (hasActiveMigration) window.hermesh?.setMigrationPowerHold(false);
    };
  }, [hasActiveMigration]);

  const clearMigrationTimer = useCallback((key: string) => {
    const old = migrationTimers.current.get(key);
    if (old) {
      clearTimeout(old);
      migrationTimers.current.delete(key);
    }
  }, []);

  const dismissMigration = useCallback(
    (sessionId: string) => {
      clearMigrationTimer(sessionId);
      setMigrations((prev) => {
        if (!prev[sessionId]) return prev;
        const next = { ...prev };
        delete next[sessionId];
        return next;
      });
    },
    [clearMigrationTimer],
  );

  const scheduleMigrationCollapse = useCallback(
    (sessionId: string, delayMs: number) => {
      clearMigrationTimer(sessionId);
      const t = setTimeout(() => {
        migrationTimers.current.delete(sessionId);
        setMigrations((prev) => {
          if (!prev[sessionId]) return prev;
          const next = { ...prev };
          delete next[sessionId];
          return next;
        });
      }, delayMs);
      migrationTimers.current.set(sessionId, t);
    },
    [clearMigrationTimer],
  );

  const queueMigrationPrompt = useCallback((sessionId: string, text: string) => {
    const clean = text.trim();
    if (!clean) return;
    setMigrations((prev) => {
      const cur = prev[sessionId];
      if (!cur) return prev;
      return {
        ...prev,
        [sessionId]: { ...cur, queuedPrompt: cur.queuedPrompt ? `${cur.queuedPrompt}\n${clean}` : clean, updatedAt: Date.now() },
      };
    });
  }, []);

  const cancelMigration = useCallback(async (migrationId: string) => {
    try {
      await local.cancelSessionMigration({ migrationId });
    } catch { /* stream will settle on its own */ }
  }, []);

  const startMigration = useCallback(
    (params: StartMigrationParams) => {
      const { session, targetMachineId, targetProjectId, targetModel, runningPolicy, excludePaths = [], allowLargeTransfer = false, queuedPrompt = "" } = params;
      const sourceSessionId = session.sessionId;
      const targetMachine = dataRef.current.machines.find((m) => m.machineId === targetMachineId);
      const targetMachineName = targetMachine?.machineName || targetMachineId;
      const migrationId = `mig_${Date.now().toString(36)}_${Math.random().toString(36).slice(2, 8)}`;

      clearMigrationTimer(sourceSessionId);
      const initialJob: MigrationJob = {
        migrationId,
        sourceSessionId,
        targetMachineId,
        targetMachineName,
        targetProjectId,
        targetModel,
        runningPolicy,
        excludePaths,
        allowLargeTransfer,
        queuedPrompt,
        queuedPromptDispatchedByServer: Boolean(queuedPrompt.trim()),
        phase: "preparing",
        bytesTransferred: 0,
        bytesTotal: 1,
        updatedAt: Date.now(),
      };
      setMigrations((prev) => ({ ...prev, [sourceSessionId]: initialJob }));

      void (async () => {
        const phaseMap: Partial<Record<MigrationPhase, MigrationJobPhase>> = {
          [MigrationPhase.WAITING_TURN]: "waiting",
          [MigrationPhase.PREPARING]: "preparing",
          [MigrationPhase.TRANSFERRING]: "transferring",
          [MigrationPhase.RESTORING]: "restoring",
          [MigrationPhase.FINALIZING]: "finalizing",
          [MigrationPhase.COMPLETED]: "completed",
          [MigrationPhase.CANCELLED]: "cancelled",
          [MigrationPhase.FAILED]: "failed",
        };
        try {
          for await (const prog of local.migrateSession({
            migrationId,
            sourceSessionId,
            targetMachineId,
            targetProjectId: targetProjectId ?? "",
            targetModel,
            runningPolicy,
            queuedPrompt,
            excludePaths,
            allowLargeTransfer,
            mobileInitiator: false,
          })) {
            if (prog.phase === MigrationPhase.NEEDS_DECISION && prog.decision) {
              dismissMigration(sourceSessionId);
              set({
                sheet: {
                  kind: "migrate",
                  sessionId: sourceSessionId,
                  targetMachineId,
                  initialDecision: prog.decision,
                  excludePaths,
                  targetModel,
                  runningPolicy,
                  queuedPrompt: migrationsRef.current[sourceSessionId]?.queuedPrompt || queuedPrompt,
                },
              });
              return;
            }

            const mapped = phaseMap[prog.phase];
            if (!mapped) continue;

            if (mapped === "completed") {
              const newId = prog.newSessionId || sourceSessionId;
              const liveJob = migrationsRef.current[sourceSessionId];
              const extraPrompt = liveJob && !liveJob.queuedPromptDispatchedByServer ? liveJob.queuedPrompt.trim() : "";

              setMigrations((prev) => {
                const cur = prev[sourceSessionId] ?? initialJob;
                const next = { ...prev };
                delete next[sourceSessionId];
                next[newId] = {
                  ...cur,
                  phase: "completed",
                  newSessionId: newId,
                  bytesTransferred: Number(prog.bytesTotal || cur.bytesTotal),
                  bytesTotal: Number(prog.bytesTotal || cur.bytesTotal),
                  skippedIgnoredFiles: prog.skippedIgnoredFiles,
                  updatedAt: Date.now(),
                };
                return next;
              });

              if (newId !== sourceSessionId) {
                setUI((u) => {
                  const pane = paneShowing(u.split, sourceSessionId);
                  return pane ? withSplit(u, { ...showIn(u.split, { kind: "session", id: newId }, pane.id), focus: u.split.focus }) : u;
                });
              }
              scheduleMigrationCollapse(newId, 3000);
              // Moved, but something after the commit did not go through (e.g. the queued message).
              if (prog.warning) show(prog.warning, undefined, true);

              if (extraPrompt && newId) {
                void sessionApi.dispatchMessage({ sessionId: newId, text: extraPrompt }).catch(() => {});
              }
              return;
            }

            if (mapped === "cancelled") {
              setMigrations((prev) => {
                const cur = prev[sourceSessionId] ?? initialJob;
                return { ...prev, [sourceSessionId]: { ...cur, phase: "cancelled", updatedAt: Date.now() } };
              });
              scheduleMigrationCollapse(sourceSessionId, 2500);
              return;
            }

            if (mapped === "failed") {
              setMigrations((prev) => {
                const cur = prev[sourceSessionId] ?? initialJob;
                return {
                  ...prev,
                  [sourceSessionId]: { ...cur, phase: "failed", error: prog.error || "migration failed", updatedAt: Date.now() },
                };
              });
              return;
            }

            setMigrations((prev) => {
              const cur = prev[sourceSessionId] ?? initialJob;
              return {
                ...prev,
                [sourceSessionId]: {
                  ...cur,
                  phase: mapped,
                  bytesTransferred: Number(prog.bytesTransferred),
                  bytesTotal: Math.max(Number(prog.bytesTotal), 1),
                  newSessionId: prog.newSessionId || cur.newSessionId,
                  updatedAt: Date.now(),
                },
              };
            });
          }
        } catch (e) {
          setMigrations((prev) => {
            const cur = prev[sourceSessionId] ?? initialJob;
            return {
              ...prev,
              [sourceSessionId]: { ...cur, phase: "failed", error: errorText(e), updatedAt: Date.now() },
            };
          });
        }
      })();
    },
    [clearMigrationTimer, dismissMigration, scheduleMigrationCollapse, set, show],
  );

  const requestMigrateSession = useCallback(
    (session: Session, targetMachineId: string) => {
      const pre = preflightForDesktop(session, targetMachineId, dataRef.current.machines, dataRef.current.projects);
      if (pre.level === "same") return;
      if (pre.level === "blocked") {
        const name = dataRef.current.machines.find((m) => m.machineId === targetMachineId)?.machineName || targetMachineId;
        show(migrationDropBadgeText(pre, name), undefined, true);
        return;
      }
      if (pre.level === "resolve") {
        set({ sheet: { kind: "migrate", sessionId: session.sessionId, targetMachineId } });
        return;
      }
      startMigration({
        session,
        targetMachineId,
        targetProjectId: pre.targetProjectId,
      });
    },
    [set, show, startMigration],
  );

  const visibleSessionIdsRef = useRef<ReadonlySet<string>>(new Set());
  const gitSnapRef = useRef({
    ready: false,
    sessions,
    selectedId: viewedSessionId,
    unreachableSet: new Set<string>(),
  });
  gitSnapRef.current = {
    ready: sessionsLoaded && !isAuxiliaryWindow,
    sessions,
    selectedId: viewedSessionId,
    unreachableSet: new Set(unreachable.map((u) => u.machineId)),
  };
  const applySessionsRef = useRef(world.applySessions);
  applySessionsRef.current = world.applySessions;

  const gitSchedulerRef = useRef<GitRefreshScheduler | null>(null);
  if (gitSchedulerRef.current === null) {
    gitSchedulerRef.current = createGitRefreshScheduler({
      getSnapshot: () => ({
        ready: gitSnapRef.current.ready,
        sessions: gitSnapRef.current.sessions,
        selectedId: gitSnapRef.current.selectedId,
        visibleIds: visibleSessionIdsRef.current,
        unreachable: gitSnapRef.current.unreachableSet,
      }),
      runRpc: async ({ sessionIds, syncRemote, force }) => {
        const res = await sessionApi.refreshGitStatus({ sessionIds, syncRemote, force });
        applySessionsRef.current(res.sessions);
        return res.sessions.map((s) => s.sessionId);
      },
    });
  }
  useEffect(() => () => gitSchedulerRef.current?.dispose(), []);

  const inspectSessionsGit = useCallback((ids: string | Iterable<string>, opts?: { force?: boolean }) => {
    void gitSchedulerRef.current?.inspect(ids, opts);
  }, []);

  const setVisibleSessionIds = useCallback((ids: ReadonlySet<string>) => {
    visibleSessionIdsRef.current = ids;
  }, []);

  // The sweeps are the main window's; a session's own window inspects what it shows.
  const sweeps = sessionsLoaded && windowKind === "main";
  // Initial load sweep + P0 inspect on viewed sessions + focus/visibility sweeps + per-machine reconnect sweeps.
  const didInitialGitSweepRef = useRef(false);
  useEffect(() => {
    if (!sweeps) return;
    if (!didInitialGitSweepRef.current) {
      didInitialGitSweepRef.current = true;
      void gitSchedulerRef.current?.sweep();
    }
  }, [sweeps]);

  useEffect(() => {
    if (!sessionsLoaded || isAuxiliaryWindow || !inPanes) return;
    void gitSchedulerRef.current?.inspect(inPanes.split("\n"));
  }, [sessionsLoaded, isAuxiliaryWindow, inPanes]);

  const prevReachableMachinesRef = useRef<Set<string> | null>(null);
  useEffect(() => {
    if (!sweeps) return;
    const nowReachable = new Set(
      world.machines.filter((m) => m.online && !m.unreachable && !m.syncing).map((m) => m.machineId),
    );
    const prev = prevReachableMachinesRef.current;
    prevReachableMachinesRef.current = nowReachable;
    if (!prev) return;
    for (const mid of nowReachable) {
      if (!prev.has(mid)) {
        void gitSchedulerRef.current?.sweep({ machineId: mid });
      }
    }
  }, [sweeps, world.machines]);

  useEffect(() => {
    if (!sessionsLoaded || isAuxiliaryWindow) return;
    const triggerFocusSweep = () => {
      if (sweeps) void gitSchedulerRef.current?.sweep({ resetCooldown: true });
      else void gitSchedulerRef.current?.inspect(inPanesRef.current.split("\n"));
    };
    const offIpc = window.hermesh?.onWindowFocus((focused) => {
      if (focused) triggerFocusSweep();
    });
    const onFocus = () => triggerFocusSweep();
    const onVis = () => {
      if (document.visibilityState === "visible") triggerFocusSweep();
    };
    window.addEventListener("focus", onFocus);
    document.addEventListener("visibilitychange", onVis);
    return () => {
      offIpc?.();
      window.removeEventListener("focus", onFocus);
      document.removeEventListener("visibilitychange", onVis);
    };
  }, [sessionsLoaded, isAuxiliaryWindow, sweeps]);

  const select = useCallback((id: string) => {
    setUI((u) => patched(u, { selection: { kind: "session", id } }));
    const target = sessionsRef.current.find((s) => s.sessionId === id);
    if (!target) return;
    const turns = target.progress?.turnCount ?? 0;
    setReadState((prev) => {
      if (!prev) return prev;
      if ((prev.seenTurns[id] ?? -1) >= turns) return prev;
      const next: SessionReadState = { baselineMs: prev.baselineMs, seenTurns: { ...prev.seenTurns, [id]: turns } };
      saveReadState(next);
      return next;
    });
  }, []);

  const abortPendingMigration = useCallback(async (sessionId: string, migrationId?: string) => {
    const res = await sessionApi.abortSessionMigration({ sessionId, migrationId: migrationId || "" });
    await refresh();
    if (res.committedSessionId) {
      select(res.committedSessionId);
    }
  }, [refresh, select]);

  const store = useMemo<Store>(
    () => ({
      ...data,
      pairings: data.pairings.filter((p) => !ui.dismissed.includes(p.code)),
      sessions,
      unreadSessions,
      sessionsUnreachable: data.projectsUnreachable,
      sessionsLoaded,
      moreSessions: world.next !== undefined,
      loadOlderSessions: world.loadOlder,
      workVersion: world.workVersion,
      ...ui,
      width,
      foreground: windowForeground,
      areaMin: showsPanes(ui.selection) && isSplit(ui.split) ? ui.split.cols.length * paneMinWidth : windowKind === "session" ? paneMinWidth : conversationMin,
      set,
      select,
      showInPane,
      focusPane,
      closePane,
      dropInPane,
      setSplit,
      openMade,
      leaveSession,
      refresh,
      run,
      show,
      migrations,
      requestMigrateSession,
      startMigration,
      cancelMigration,
      abortPendingMigration,
      dismissMigration,
      queueMigrationPrompt,
      setPendingArchived,
      noteArchiveCleanup,
      inspectSessionsGit,
      setVisibleSessionIds,
    }),
    [data, sessions, unreadSessions, sessionsLoaded, world.next, world.loadOlder, world.workVersion, ui, width, windowForeground, set, select, showInPane, focusPane, closePane, dropInPane, setSplit, openMade, leaveSession, refresh, run, show, migrations, requestMigrateSession, startMigration, cancelMigration, abortPendingMigration, dismissMigration, queueMigrationPrompt, setPendingArchived, noteArchiveCleanup, inspectSessionsGit, setVisibleSessionIds],
  );
  const storeRef = useRef<Store>(store);
  storeRef.current = store;
  return (
    <StoreRefCtx.Provider value={storeRef}>
      <Ctx.Provider value={store}>{children}</Ctx.Provider>
    </StoreRefCtx.Provider>
  );
}

export function useNow(interval = 1000): Date {
  const c = clock(interval);
  return useSyncExternalStore(c.subscribe, c.now);
}

const clocks = new Map<number, { subscribe: (f: () => void) => () => void; now: () => Date }>();

function clock(interval: number) {
  let c = clocks.get(interval);
  if (c) return c;
  const subs = new Set<() => void>();
  let now = new Date();
  let timer: ReturnType<typeof setTimeout> | undefined;
  c = {
    subscribe(f) {
      if (subs.size === 0) {
        now = new Date();
        const next = () => {
          timer = setTimeout(() => {
            now = new Date();
            subs.forEach((g) => g());
            next();
          }, interval - ((Date.now() + interval / 2) % interval));
        };
        next();
      }
      subs.add(f);
      return () => {
        subs.delete(f);
        if (subs.size === 0) clearTimeout(timer);
      };
    },
    now: () => now,
  };
  clocks.set(interval, c);
  return c;
}
