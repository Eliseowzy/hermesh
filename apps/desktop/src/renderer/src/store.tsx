import { createContext, useCallback, useContext, useEffect, useMemo, useRef, useState, useSyncExternalStore, type ReactNode } from "react";
import { clone } from "@bufbuild/protobuf";
import { timestampFromDate } from "@bufbuild/protobuf/wkt";
import { ConnectError } from "@connectrpc/connect";
import type { Activity, Client, Device, GetStatusResponse, Machine, MigrationDecision, MigrationRunningPolicy, PairingDetails, Project, Sharing, Unreachable, Wake } from "@hermesh/proto/local";
import { MigrationPhase } from "@hermesh/proto/local";
import type { ConnectMethod } from "@hermesh/ui";
import { RewindMode, SessionSchema, SessionStatus, type AttachmentRef, type ModelSelection, type Session } from "@hermesh/proto/session";
import { local, sessions as sessionApi } from "./api";
import { isMigrationActivePhase, migrationDropBadgeText, preflightForDesktop, type MigrationJob, type MigrationJobPhase } from "./migration";
import {
  createGitRefreshScheduler,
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
import { clampSidebarWidth, sidebarWidth as defaultSidebarWidth, type Peek, type SideYield } from "./layout";
import { useFirstRunDone, useProgress } from "./firstrun/progress";
import { notNow, setNotNow, startPage } from "./start";
import { useWorld } from "./useWorld";
import { i18n } from "../../shared/i18n";
import { needsUpdate, signingErrorKey, workspaceKeptError } from "./skew";
import { noteRelay } from "./connection";
import { useReportSeen } from "./useReportSeen";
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
  activity: Activity | undefined;
};

export type Selection =
  | { kind: "overview" }
  | ({ kind: "newSession" } & SectionNewTarget)
  | { kind: "session"; id: string }
  | { kind: "her"; machine?: string }
  | { kind: "progress"; machine?: string; task?: ProgressTaskRef };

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
  // Without an account (docs/cold-start-prd.md §6.2): what needs one says so first; then signing in.
  | { kind: "needSignIn"; what: "newGrant" | "addMachine" | "enterCode" }
  | { kind: "signIn"; way: "official" | "own" | "join" | "another"; link?: string; then?: "addDevice" }
  // Sharing a session with another person (docs/collaboration.md §3): its owner's panel, an invite opened here, an observer's list of who is here.
  | { kind: "share"; machineId: string; sessionId: string; title: string }
  | { kind: "shareAccept"; url: string }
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
  selection: Selection;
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
  searching: boolean;
  renaming: string | null;
  searchFor: Partial<SessionFilter>;
  sheet: Sheet | null;
  toast: Toast | null;
  dismissed: string[];
  frontRequest: string | null;
  upgrading: boolean;
  herAgents: { waits: number; running: number } | null;
  /** Environment shown in the right-side Remote Desktop split panel, or null. */
  screenMachineId: string | null;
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
    set: (patch: Partial<UI>) => void;
    select: (id: string) => void;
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

const Ctx = createContext<Store | null>(null);
const StoreRefCtx = createContext<{ readonly current: Store } | null>(null);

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

type SavedView = Pick<UI, "selection" | "sidebar" | "sidebarWidth" | "view" | "viewChosen" | "archived" | "collapsed" | "pinnedOrder" | "activeOrder" | "sectionOrder">;
function parseSectionOrder(raw: unknown): Record<string, string[]> | undefined {
  if (!raw || typeof raw !== "object" || Array.isArray(raw)) return undefined;
  const out: Record<string, string[]> = {};
  for (const [k, v] of Object.entries(raw)) {
    if (Array.isArray(v)) out[k] = v.filter((x): x is string => typeof x === "string");
  }
  return out;
}
function savedView(): Partial<SavedView> {
  if (location.hash.startsWith("#settings") || location.hash.startsWith("#screen/")) return {};
  try {
    const v = JSON.parse(localStorage.getItem("main-view") ?? "{}") as Omit<Partial<SavedView>, "selection"> & {
      selection?: { kind?: string; id?: string; machineId?: string; projectId?: string; machine?: string; task?: ProgressTaskRef };
    };
    const chosen = v.viewChosen === true;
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
    return {
      selection,
      sidebar: v.sidebar,
      sidebarWidth: typeof v.sidebarWidth === "number" && Number.isFinite(v.sidebarWidth) ? clampSidebarWidth(v.sidebarWidth) : undefined,
      view: chosen ? sessionView(v.view) : undefined,
      viewChosen: chosen,
      archived: v.archived,
      collapsed: Array.isArray(v.collapsed) ? v.collapsed : undefined,
      pinnedOrder: Array.isArray(v.pinnedOrder) ? v.pinnedOrder.filter((x): x is string => typeof x === "string") : undefined,
      activeOrder: Array.isArray(v.activeOrder) ? v.activeOrder.filter((x): x is string => typeof x === "string") : undefined,
      sectionOrder: parseSectionOrder(v.sectionOrder),
    };
  } catch {
    return {};
  }
}

function savedReadState(): SessionReadState | null {
  if (location.hash.startsWith("#settings") || location.hash.startsWith("#screen/")) return null;
  try {
    const raw = localStorage.getItem("session-read-state");
    return raw ? parseSessionReadState(JSON.parse(raw)) : null;
  } catch {
    return null;
  }
}

export function HermeshProvider({ children }: { children: ReactNode }) {
  const world = useWorld();
  const unreachable = useMemo(() => unreachableMachines(world.machines), [world.machines]);
  const status = world.down ? null : world.loaded ? world.status : undefined;
  const relayUp = status === undefined || status?.relayConnected === true;
  useEffect(() => noteRelay(relayUp), [relayUp]);
  useEffect(() => syncKnownPrsFromSessions(world.sessions), [world.sessions]);
  const data = useMemo<Data>(
    () => ({ status, clients: world.clients, machines: world.machines, projects: world.projects, projectsUnreachable: unreachable, pairings: world.pairings, devices: world.devices, sharing: world.sharing, activity: world.activity }),
    [status, world.clients, world.machines, world.projects, unreachable, world.pairings, world.devices, world.sharing, world.activity],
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
    searching: false,
    renaming: null,
    searchFor: {},
    sheet: null,
    toast: null,
    dismissed: [],
    frontRequest: null,
    upgrading: false,
    herAgents: null,
    screenMachineId: null,
    ...Object.fromEntries(Object.entries(savedView()).filter(([, v]) => v !== undefined)),
  }));
  const opened = useRef(ui.selection);
  const started = useRef(false);
  // The main window's first page is chosen once the first run is over (docs/cold-start-tech.md §3.4.3).
  const progress = useProgress();
  const firstRunDone = useFirstRunDone();
  const firstRun = progress !== null || !firstRunDone;
  useEffect(() => {
    const s = world.status;
    if (started.current || location.hash.startsWith("#settings") || location.hash.startsWith("#screen/") || !world.loaded || !s || !(s.initialized || s.machineOnly || s.localMachineEnabled)) return;
    if (firstRun && !s.initialized && !s.machineOnly) return;
    started.current = true;
    const kind = startPage({ machines: world.machines, machineOnly: s.machineOnly, notNow: notNow(), onSession: opened.current.kind === "session" });
    if (kind) setUI((u) => (u.selection === opened.current ? { ...u, selection: { kind } } : u));
  }, [world.loaded, world.status, world.machines, firstRun]);
  useEffect(() => {
    if (world.machines.some((m) => m.her?.enabled)) setNotNow(false);
  }, [world.machines]);
  useEffect(() => {
    if (location.hash.startsWith("#settings") || location.hash.startsWith("#screen/")) return;
    try {
      localStorage.setItem(
        "main-view",
        JSON.stringify({
          selection: ui.selection,
          sidebar: ui.sidebar,
          sidebarWidth: ui.sidebarWidth,
          view: ui.view,
          viewChosen: ui.viewChosen,
          archived: ui.archived,
          collapsed: ui.collapsed,
          pinnedOrder: ui.pinnedOrder,
          activeOrder: ui.activeOrder,
          sectionOrder: ui.sectionOrder,
        }),
      );
    } catch { /* Main-window context is optional when storage is unavailable. */ }
  }, [ui.selection, ui.sidebar, ui.sidebarWidth, ui.view, ui.viewChosen, ui.archived, ui.collapsed, ui.pinnedOrder, ui.activeOrder, ui.sectionOrder]);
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
    setUI((u) => ({ ...u, ...patch }));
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

  const [readState, setReadState] = useState<SessionReadState | null>(() => savedReadState());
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
  const isAuxiliaryWindow = location.hash.startsWith("#settings") || location.hash.startsWith("#screen/");
  const viewedSessionId = ui.selection.kind === "session" ? ui.selection.id : null;
  const readBootstrapNowRef = useRef<number | null>(null);
  const reconciledRead = useMemo(() => {
    if (!sessionsLoaded || isAuxiliaryWindow) return { state: readState, changed: false };
    if (readBootstrapNowRef.current === null) readBootstrapNowRef.current = Date.now();
    return reconcileSessionReadState(readState, sessions, {
      nowMs: readBootstrapNowRef.current,
      viewedSessionId,
      foreground: windowForeground,
    });
  }, [sessionsLoaded, isAuxiliaryWindow, readState, sessions, viewedSessionId, windowForeground]);
  const effectiveReadState = reconciledRead.state;
  useEffect(() => {
    if (!reconciledRead.changed || !reconciledRead.state) return;
    setReadState(reconciledRead.state);
    try {
      localStorage.setItem("session-read-state", JSON.stringify(reconciledRead.state));
    } catch { /* Read watermarks are optional when storage is unavailable. */ }
  }, [reconciledRead]);
  const inFront = sessionsLoaded && !isAuxiliaryWindow && windowForeground ? sessions.find((s) => s.sessionId === viewedSessionId) : undefined;
  useReportSeen(inFront);
  const unreadSessions = useMemo(
    () => (isAuxiliaryWindow ? new Set<string>() : unreadCompletedSessionIds(sessions, effectiveReadState)),
    [isAuxiliaryWindow, sessions, effectiveReadState],
  );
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

              if (uiRef.current.selection.kind === "session" && uiRef.current.selection.id === sourceSessionId && newId !== sourceSessionId) {
                setUI((u) => ({ ...u, selection: { kind: "session", id: newId } }));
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

  // Initial load sweep + P0 inspect on viewed session + focus/visibility sweeps + per-machine reconnect sweeps.
  const didInitialGitSweepRef = useRef(false);
  useEffect(() => {
    if (!sessionsLoaded || isAuxiliaryWindow) return;
    if (!didInitialGitSweepRef.current) {
      didInitialGitSweepRef.current = true;
      void gitSchedulerRef.current?.sweep();
    }
  }, [sessionsLoaded, isAuxiliaryWindow]);

  useEffect(() => {
    if (!sessionsLoaded || isAuxiliaryWindow || !viewedSessionId) return;
    void gitSchedulerRef.current?.inspect(viewedSessionId);
  }, [sessionsLoaded, isAuxiliaryWindow, viewedSessionId]);

  const prevReachableMachinesRef = useRef<Set<string> | null>(null);
  useEffect(() => {
    if (!sessionsLoaded || isAuxiliaryWindow) return;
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
  }, [sessionsLoaded, isAuxiliaryWindow, world.machines]);

  useEffect(() => {
    if (!sessionsLoaded || isAuxiliaryWindow) return;
    const triggerFocusSweep = () => {
      void gitSchedulerRef.current?.sweep({ resetCooldown: true });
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
  }, [sessionsLoaded, isAuxiliaryWindow]);

  const select = useCallback((id: string) => {
    setUI((u) => ({ ...u, selection: { kind: "session", id } }));
    const target = sessionsRef.current.find((s) => s.sessionId === id);
    if (!target) return;
    const turns = target.progress?.turnCount ?? 0;
    setReadState((prev) => {
      if (!prev) return prev;
      if ((prev.seenTurns[id] ?? -1) >= turns) return prev;
      const next: SessionReadState = { baselineMs: prev.baselineMs, seenTurns: { ...prev.seenTurns, [id]: turns } };
      try {
        localStorage.setItem("session-read-state", JSON.stringify(next));
      } catch { /* ignore */ }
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
      set,
      select,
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
    [data, sessions, unreadSessions, sessionsLoaded, world.next, world.loadOlder, world.workVersion, ui, width, set, select, refresh, run, show, migrations, requestMigrateSession, startMigration, cancelMigration, abortPendingMigration, dismissMigration, queueMigrationPrompt, setPendingArchived, noteArchiveCleanup, inspectSessionsGit, setVisibleSessionIds],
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
