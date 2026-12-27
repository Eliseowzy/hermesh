import { memo, useEffect, useLayoutEffect, useMemo, useRef, useState, type KeyboardEvent as ReactKeyboardEvent, type PointerEvent as ReactPointerEvent, type RefObject } from "react";
import { createPortal } from "react-dom";
import { useTranslation } from "react-i18next";
import { SessionStatus, type ArchiveCheck, type Session } from "@hermesh/proto/session";
import {
  bucketTitle, childrenOf, clockText, HER_AGENT, HER_SECTION, herChildren, isHerConversation, isQueuePaused, isTreeArchivable, sliceChildren, treeMark, treeStatus, elapsedSeconds, agentLimits, codingAgentShort, codingAgentTitle, lowLimits, createdDate, dateOf, displayTitle, hasGitDeliveryBox, isActive, isArchivable, isFailed, listTime, naturalSectionKey, needsAttention,
  SECTION_EXPAND_STEP, SECTION_INITIAL_LIMIT, sectionNewTarget, sessionGitMark, sessionSections, sliceSectionSessions, statusTitle, teamState, updatedDate, type SessionBucket, type SessionSection, type SessionView,
  SCRATCH_PROJECT,
  canPublish,
  pageOf,
} from "@hermesh/core";
import { i18n } from "../../shared/i18n";
import { GitDeliveryBox } from "./GitDeliveryBox";
import { AgentLogo } from "@hermesh/ui";
import { SessionLogo } from "./her/ChannelMark";
import { createHoverController, type HoverCardState, type HoverController, type Rect } from "./hoverIntent";
import { buildSessionExcerpt } from "./searchModel";
import { MachineIconButton, machineMenu } from "./machineMenu";
import { ProjectIconButton } from "./ProjectMark";
import { lastProjects, remembered } from "./session/choices";
import { UpdateReminder } from "./update";
import { ImportReminder } from "./importReminder";
import { sessions as sessionApi } from "./api";
import type { MenuItem as NativeMenuItem } from "../../shared/bridge";
import { menuGroups, PopMenu, type MenuEntry } from "./components";
import { AppMenuButton } from "./MainWindow";
import { EnvironmentBadge, Icon } from "./icons";
import { setSidebar } from "./layout";
import { syncRunningAnimations, TitleShine } from "./runningMotion";
import { unreadCount } from "./her/environments";
import { expiringClients } from "./overview/Attention";
import { keys, ownKeys, platform } from "./platform";
import { openRemoteDesktop } from "./screen/ScreenPanel";
import { canShowRemoteDesktopInMenu } from "./screenModel";
import { continueOnMenuEntry, continueOnNativeMenuItem, isMigrationActivePhase, migrationDropBadgeText, preflightForDesktop, type MigrationJob } from "./migration";
import { openBeside, overSidebar, sessionDrag, swallowClick } from "./split/dragSession";
import { panesOf } from "./split/model";
import { showsPanes, useNow, useStore, type Store } from "./store";
import { SharedWithMe } from "./share/SharedList";
import { offersShare, sharedWithCount } from "./share/model";
import { openPublishPanel, openSharePanel } from "./commands";
import { forgetSessionDraft } from "./session/draftMemory";
import { usePilot } from "./settings/Explore";
import { accountFootModel, type AccountFootModel } from "./accountFoot";
import { clearStarArchive, noteStarArchive } from "./starModel";

export function grantLabel(st: Store, s: Session): string {
  // A session the owner started here (a v2 thread's): "You".
  if (s.createdBy === "owner") return i18n.t("common:sidebar.you");
  return st.clients.find((c) => c.clientId === s.createdBy)?.label ?? i18n.t("common:sidebar.disconnectedGrant");
}

/** Her's own grants: the clients that carry her_machine_id. */
export function herClients(st: Pick<Store, "clients">): string[] {
  return st.clients.filter((c) => c.herMachineId !== "").map((c) => c.clientId);
}

/** Who sent work, in a row (docs/her-team.md §4.7): Her by her name alone, the owner as "You", the others as their grants name them. */
export function senderName(st: Pick<Store, "clients">, clientId: string): string {
  if (clientId === "owner") return i18n.t("common:sidebar.you");
  if (herClients(st).includes(clientId)) return "Her";
  return st.clients.find((c) => c.clientId === clientId)?.label ?? i18n.t("common:sidebar.disconnectedGrant");
}

export function machineName(st: Store, id: string): string {
  return st.machines.find((m) => m.machineId === id)?.machineName ?? id;
}

/**
 * Where a session is, wherever it is listed: its project and the machine it runs on; a conversation with Her, which
 * has no project, the machine alone, and one that is a place on a chat channel the channel and the kind of place
 * first ("飞书 · 群", docs/her-channels.md §4.6).
 */
export function placeLine(st: Pick<Store, "machines">, s: Session): string {
  const m = st.machines.find((x) => x.machineId === s.machineId);
  const machine = m?.local ? i18n.t("common:sidebar.here") : (m?.machineName ?? s.machineId);
  const src = s.herSource;
  if (src) return `${i18n.t(`her:ch.kind.${src.channel}`, { defaultValue: src.channel })} · ${i18n.t(src.placeKind === "group" ? "her:ch.group" : "her:ch.dm")} · ${machine}`;
  return isHerConversation(s) ? machine : `${s.projectId} · ${machine}`;
}

const ARCHIVE_UNDO_GRACE_SECONDS = 6;
/** How long archiving waits to hear what is in the worktree. Without an answer it goes on: the machine then keeps what may matter. */
const ARCHIVE_CHECK_MS = 3000;
const setSessionArchived = (id: string, archived: boolean, graceSeconds = 0, archiveDeleteFiles: string[] = []) =>
  sessionApi.updateSession({ sessionId: id, hasArchived: true, archived, archiveGraceSeconds: archived ? graceSeconds : 0, archiveDeleteFiles });
const setSessionPinned = (id: string, pinned: boolean) => sessionApi.updateSession({ sessionId: id, hasPinned: true, pinned });

let archiveChain: Promise<void> = Promise.resolve();
const archiveOps = new Map<string, number>();
const archiveChecks = new Set<string>();

function insertAt(otherIds: readonly string[], movedId: string, slot: number): string[] {
  const next = otherIds.filter((x) => x !== movedId);
  next.splice(Math.max(0, Math.min(next.length, slot)), 0, movedId);
  return next;
}

export function togglePin(st: Store, s: Session, slot?: number) {
  const next = !s.pinned;
  const curPinned = listSections(st, new Date()).find((x) => x.grouping === "pinned")?.sessions.map((x) => x.sessionId) ?? [];
  const pinnedOrder = next ? insertAt(curPinned, s.sessionId, slot ?? 0) : st.pinnedOrder.filter((id) => id !== s.sessionId);
  st.set({ pinnedOrder });
  void st.run(() => setSessionPinned(s.sessionId, next));
}

/** The work a conversation with Her sent, nested in the list or not: it is archived with it (docs/her-conversations.md D14). */
function sentFrom(st: Pick<Store, "sessions">, s: Session): Session[] {
  return isHerConversation(s) ? (herChildren(st.sessions).get(s.sessionId) ?? []) : [];
}

/** How many non-archived child sessions would be archived together with this session. */
export function archiveChildCount(st: Pick<Store, "sessions">, s: Session): number {
  return sentFrom(st, s).length;
}

/** Menu label for Archive: adds an ellipsis when archiving a Her conversation will confirm archiving its child tasks too. */
export function archiveMenuLabel(st: Pick<Store, "sessions">, s: Session): string {
  return i18n.t(archiveChildCount(st, s) > 0 ? "common:sessionMenu.archiveWithChildren" : "common:sessionMenu.archive");
}

/** Whether a session can be archived now: a conversation with Her only once all it sent has stopped too. */
export function canArchive(st: Pick<Store, "sessions">, s: Session): boolean {
  return isTreeArchivable(s, sentFrom(st, s));
}

/** The local files the owner was asked about before archiving, and whether they are to be deleted. */
type AskedFiles = { files: string[]; remove: boolean };

function runTreeArchive(st: Store, tree: Session[], archived: boolean, toastText?: string, undo?: () => void, asked?: AskedFiles) {
  if (tree.length === 0) return Promise.resolve(true);
  const ids = tree.map((x) => x.sessionId);
  const ops = new Map<string, number>();
  for (const id of ids) {
    const next = (archiveOps.get(id) ?? 0) + 1;
    archiveOps.set(id, next);
    ops.set(id, next);
  }
  const root = tree[0]!;
  const title = displayTitle(root);
  const childCount = tree.length - 1;
  st.setPendingArchived(ids, archived);
  // Files the owner chose to keep are said to be kept at once, not again after the cleanup.
  st.noteArchiveCleanup(root.sessionId, archived && !(asked && !asked.remove) ? title : null);
  if (toastText) st.show(toastText, undo);

  const grace = archived ? ARCHIVE_UNDO_GRACE_SECONDS : 0;
  const runNext = archiveChain.then(async () => {
    let kept = false;
    const ok = await st.run(async () => {
      const res = await Promise.all(tree.map((x) => setSessionArchived(x.sessionId, archived, grace, asked?.remove ? asked.files : [])));
      kept = res.some((r) => r?.transitionApplied === "workspace_kept");
    });
    if (!ok) {
      const rollbackIds = ids.filter((id) => archiveOps.get(id) === ops.get(id));
      st.setPendingArchived(rollbackIds, null);
      if (archiveOps.get(root.sessionId) === ops.get(root.sessionId)) {
        st.noteArchiveCleanup(root.sessionId, null);
      }
      return false;
    }
    if (archived && kept && archiveOps.get(root.sessionId) === ops.get(root.sessionId)) {
      st.noteArchiveCleanup(root.sessionId, null);
      const keptText = childCount > 0
        ? i18n.t("common:sidebar.archivedTreeKept", { title, count: childCount })
        : i18n.t("common:sidebar.archivedKept", { title });
      st.show(keptText, undo);
    }
    return true;
  });
  archiveChain = runNext.then(() => undefined, () => undefined);
  return runNext;
}

function archiveTreeNow(st: Store, s: Session, children: Session[], asked?: AskedFiles) {
  const tree = [s, ...children];
  const title = displayTitle(s);
  const toastText = children.length > 0
    ? i18n.t("common:sidebar.archivedTree", { title, count: children.length })
    : i18n.t(asked && !asked.remove ? "common:sidebar.archivedKept" : "common:sidebar.archived", { title });
  noteStarArchive();
  void runTreeArchive(st, tree, true, toastText, () => {
    clearStarArchive();
    void unarchiveAll(st, tree);
  }, asked);
}

/**
 * Archives a session and what it sent, asking first when its worktree has changes not committed or files that may not
 * be temporary: only build output and caches go without a word.
 */
export function archive(st: Store, s: Session) {
  if (archiveChecks.has(s.sessionId)) return;
  archiveChecks.add(s.sessionId);
  const children = sentFrom(st, s);
  void sessionApi
    .checkArchive({ sessionIds: [s, ...children].map((x) => x.sessionId) }, { timeoutMs: ARCHIVE_CHECK_MS })
    .then((res) => res.checks, () => [])
    .then((checks) => {
      archiveChecks.delete(s.sessionId);
      askToArchive(st, s, children, checks);
    });
}

function askToArchive(st: Store, s: Session, children: Session[], checks: ArchiveCheck[]) {
  const title = displayTitle(s);
  if (children.length === 0) {
    const files = checks[0]?.localFiles ?? [];
    const uncommitted = checks[0]?.uncommittedFiles ?? 0;
    if (files.length === 0 && uncommitted === 0) {
      archiveTreeNow(st, s, []);
      return;
    }
    st.set({
      sheet: { kind: "archive", title, uncommitted, files, run: (remove) => archiveTreeNow(st, s, [], files.length > 0 ? { files, remove } : undefined) },
    });
    return;
  }
  const changed = checks.filter((c) => c.uncommittedFiles > 0).length;
  const count = children.length;
  st.set({
    sheet: {
      kind: "confirm",
      title: i18n.t("common:sessionMenu.archiveTreeTitle", { title, count }),
      message: i18n.t("common:sessionMenu.archiveTreeMessage", { count }) + (changed > 0 ? i18n.t("common:sessionMenu.archiveTreeUncommitted", { count: changed }) : ""),
      button: i18n.t("common:sessionMenu.archiveTreeButton"),
      safe: true,
      run: async () => {
        archiveTreeNow(st, s, children);
      },
    },
  });
}

function unarchiveAll(st: Store, tree: Session[]) {
  return runTreeArchive(st, tree, false);
}

export function unarchive(st: Store, s: Session, done?: string) {
  return runTreeArchive(st, [s], false, done);
}

/** Delete, once confirmed: what goes for good, what stays (the branch), and that a turn in progress is interrupted. */
export function confirmDelete(st: Store, s: Session) {
  const title = displayTitle(s);
  // A channel place's conversation: deleting it is clearing the place (D15); Her stays there.
  const src = s.herSource;
  if (src) {
    const within = i18n.t(`her:ch.in.${src.channel}`, { defaultValue: src.channel });
    st.set({
      sheet: {
        kind: "confirm",
        title: i18n.t("her:ch.clearTitle", { name: title }),
        message: src.placeKind === "group" ? i18n.t("her:ch.clearNoteGroup", { channel: within }) : i18n.t("her:ch.clearNote"),
        button: i18n.t("her:ch.clear"),
        run: () => sessionApi.deleteSession({ sessionId: s.sessionId }).then(() => {
          forgetSessionDraft(s.sessionId);
          st.leaveSession(s.sessionId);
        }),
        done: i18n.t("her:ch.cleared"),
      },
    });
    return;
  }
  const people = sharedWithCount(st.sharing, s.sessionId);
  const message = [
    i18n.t(s.branch ? "common:sessionMenu.deleteMessage" : "common:sessionMenu.deleteMessageNoBranch", { branch: s.branch }),
    isActive(s) ? i18n.t("common:sessionMenu.deleteRunning") : "",
    sentFrom(st, s).length > 0 ? i18n.t("common:sessionMenu.deleteKeepsChildren") : "",
    people > 0 ? i18n.t("common:sessionMenu.deleteEndsSharing", { count: people }) : "",
    pageOf(st.published, s.sessionId) ? i18n.t("share:web.deleteEnds") : "",
  ].filter(Boolean).join(" ");
  st.set({
    sheet: {
      kind: "confirm",
      title: i18n.t("common:sessionMenu.deleteTitle", { title }),
      message,
      button: i18n.t("common:sessionMenu.deleteButton"),
      run: () => sessionApi.deleteSession({ sessionId: s.sessionId }).then(() => {
        forgetSessionDraft(s.sessionId);
        st.leaveSession(s.sessionId);
      }),
      done: i18n.t("common:sessionMenu.deleted", { title }),
    },
  });
}

/**
 * The list as the sidebar shows it, in the owner's view; machines this Mac first, then by name. By status, the
 * running group stays while nothing runs, empty, so it is always there to look at (docs/her-team.md §16).
 */
export function listSections(
  st: Pick<Store, "sessions" | "view" | "archived" | "machines" | "clients"> & Partial<Pick<Store, "pinnedOrder" | "activeOrder" | "sectionOrder">>,
  now: Date,
): SessionSection[] {
  const machines = [...st.machines].sort((a, b) => Number(b.local) - Number(a.local) || a.machineName.localeCompare(b.machineName)).map((m) => m.machineId);
  return sessionSections(st.sessions, st.view, {
    archived: st.archived,
    now,
    machines,
    her: herClients(st),
    alwaysActive: true,
    includeEmptyMachines: st.view.group === "machine",
    pinnedOrder: st.pinnedOrder,
    activeOrder: st.activeOrder,
    sectionOrder: st.sectionOrder,
  });
}

export function sectionTitle(st: Store, sec: SessionSection): string {
  if (sec.grouping === "project" && sec.key === HER_SECTION) return i18n.t("common:sidebar.herSection");
  if (sec.grouping === "project") return sec.key === SCRATCH_PROJECT ? i18n.t("thread:launch.scratch") : sec.key;
  if (sec.grouping === "agent") return codingAgentTitle(sec.key);
  if (sec.grouping === "machine") return st.machines.find((m) => m.machineId === sec.key)?.local ? i18n.t("overview:thisMac") : machineName(st, sec.key);
  if (sec.grouping === "sender") return sec.key === "owner" ? i18n.t("common:sidebar.sentByYou") : i18n.t("common:sidebar.sentBy", { name: senderName(st, sec.key) });
  return bucketTitle(sec.key as SessionBucket);
}

export function Sidebar() {
  const st = useStore();
  const { t } = useTranslation("common");
  const now = useNow(30_000);
  return (
    <aside className="side" aria-label={t("sidebar.label")}>
      <div className="side-top drag">
        <AppMenuButton />
        <button className="tb" onClick={() => setSidebar(st, false)} title={`${t("window.hideSidebar")} ${keys(ownKeys.toggleSidebar)}`} aria-label={t("window.hideSidebar")}>
          <Icon name="sidebar" />
        </button>
        <button className="tb side-search" onClick={() => st.set({ searching: true })} title={`${t("sidebar.search")} ${keys("CmdOrCtrl+K")}`} aria-label={t("sidebar.search")}>
          <Icon name="search" />
        </button>
      </div>
      {/* Her and the overview, then every session, as the view lays them out (docs/her-team.md §16). */}
      <nav className="side-nav">
        <NewSessionItem />
        {!st.status?.machineOnly && <HerItem />}
        <OverviewItem now={now} />
      </nav>
      <div className="side-h">
        <span>{t("sidebar.sessions")}</span>
        <ListViewMenu />
      </div>
      <Sessions now={now} />
      <UpdateReminder other={<ImportReminder />} />
      <AccountMenu />
    </aside>
  );
}

/**
 * The Her entry (docs/her-server.md §9.1): a dot while what its assistants sent the owner is unread, over every
 * environment, as Watch brings each machine's Her; "Off" while she runs nowhere. The page opens Her's connections itself.
 */
function HerItem() {
  const st = useStore();
  const { t } = useTranslation("common");
  const unread = unreadCount(st.machines);
  const sel = st.selection.kind === "her" || st.selection.kind === "progress";
  const on = st.machines.some((m) => m.her?.enabled);
  return (
    <button className={`nav-i ${sel ? "sel" : ""}`} onClick={() => st.selection.kind !== "her" && st.set({ selection: { kind: "her" } })}>
      <Icon name="her" />
      <span>{t("sidebar.her")}</span>
      {!on ? <span className="cnt">{t("sidebar.herOff")}</span> : unread > 0 && <span className="nav-marks"><span className="dot-u" role="img" aria-label={t("sidebar.herUnread", { count: unread })} /></span>}
    </button>
  );
}

/** What the overview's mark says: how many things need the owner. */
function overviewMarks(st: Store, now: Date) {
  const team = teamState(st.sessions, st.pairings.length);
  return { waits: team.waiting.length + st.pairings.length + expiringClients(st, now).length };
}

/** The overview (⌘1): an orange dot when something needs the owner; nothing while sessions run (each row shows its own). */
function OverviewItem({ now }: { now: Date }) {
  const st = useStore();
  const { t } = useTranslation("common");
  const { waits } = overviewMarks(st, now);
  return (
    <button className={`nav-i ${st.selection.kind === "overview" ? "sel" : ""}`} onClick={() => st.set({ selection: { kind: "overview" } })}>
      <Icon name="grid" />
      <span>{t("sidebar.overview")}</span>
      <span className="nav-marks">
        {waits > 0 && <span className="dot-w" role="img" aria-label={t("sidebar.attention", { count: waits })} />}
        {waits === 0 && <span className="kbd">{keys("CmdOrCtrl+1")}</span>}
      </span>
    </button>
  );
}

/** New Session (⌘N), over Her: the composer, on the machine and project last used (docs/thread-composer.md §4.6). */
function NewSessionItem() {
  const st = useStore();
  const { t } = useTranslation("thread");
  return (
    <button className={`nav-i ${st.selection.kind === "newSession" ? "sel" : ""}`} data-testid="nav-new-thread" onClick={() => st.set({ selection: { kind: "newSession" } })}>
      <Icon name="plus" />
      <span>{t("nav.newThread")}</span>
      <span className="kbd">{keys("CmdOrCtrl+N")}</span>
    </button>
  );
}

/**
 * ＋ on an entity group (project, environment, or agent): starts a new session
 * pre-selecting that group's context (or a conversation with Her for Her groups).
 */
function NewInSection({ sec }: { sec: SessionSection }) {
  const st = useStore();
  const { t } = useTranslation("thread");
  const target = sectionNewTarget(sec);
  if (!target) return null;
  const name = sectionTitle(st, sec);
  const label =
    target.agentId === HER_AGENT ? t("nav.newHer")
    : sec.grouping === "machine" ? t("nav.newOn", { machine: name })
    : sec.grouping === "agent" ? t("nav.newWith", { agent: name })
    : t("nav.newIn", { project: name });
  return (
    <button
      className="tb grp-add"
      title={label}
      aria-label={label}
      onClick={() => {
        const offlineProjects = st.machines.filter((m) => !m.online && !m.local).flatMap((m) => lastProjects(m.machineId));
        const resolved =
          sectionNewTarget(sec, {
            projectMachines: remembered().byProject,
            projects: [...st.projects, ...offlineProjects],
            machines: st.machines,
          }) ?? target;
        st.set({ selection: { kind: "newSession", ...resolved } });
      }}
    >
      <Icon name="plus" />
    </button>
  );
}

/**
 * Every session, as the view lays them out (docs/her-team.md §16): grouped, each group collapsible, older ones
 * loaded as the end comes into view; archived ones on request.
 */
function Sessions({ now }: { now: Date }) {
  const st = useStore();
  const { t } = useTranslation("common");
  const { sessions, view, archived, machines, clients, pinnedOrder, activeOrder, sectionOrder } = st;
  const sections = useMemo(
    () => listSections({ sessions, view, archived, machines, clients, pinnedOrder, activeOrder, sectionOrder }, now),
    [sessions, view, archived, machines, clients, pinnedOrder, activeOrder, sectionOrder, now],
  );
  const total = sections.reduce((n, x) => n + x.sessions.length, 0);
  const [expanded, setExpanded] = useState<{ group: SessionView["group"]; limits: Record<string, number> }>({ group: view.group, limits: {} });
  const limits = expanded.group === view.group ? expanded.limits : {};
  const sel = st.selection;
  const selectedId = sel.kind === "session" ? sel.id : null;
  // What the panes show; the focused one's is the selected row.
  const inPanes = new Set(showsPanes(sel) ? panesOf(st.split).flatMap((p) => (p.show.kind === "session" ? [p.show.id] : [])) : []);
  // All non-archived work sent from each conversation with Her, and the subset nested in the list.
  const allTrees = useMemo(() => herChildren(archived ? sessions : sessions.filter((x) => x.status !== SessionStatus.ARCHIVED)), [sessions, archived]);
  const trees = useMemo(() => (view.nest ? allTrees : new Map<string, Session[]>()), [allTrees, view.nest]);
  const rendered = useMemo(
    () =>
      sections.map((sec) => {
        const id = `${sec.grouping}:${sec.key}`;
        const open = !st.collapsed.includes(id);
        const limit = limits[id] ?? SECTION_INITIAL_LIMIT;
        const slice = sliceSectionSessions(sec.sessions, sec.grouping, limit, selectedId, allTrees);
        return { sec, id, open, limit, slice };
      }),
    [sections, st.collapsed, limits, selectedId, allTrees],
  );
  const anyTruncated = rendered.some((r) => r.slice.hiddenCount > 0);
  const [allKids, setAllKids] = useState<ReadonlySet<string>>(() => new Set());
  const toggleTree = (id: string) => {
    const key = `tree:${id}`;
    const cur = latest.current;
    cur.set({ collapsed: cur.collapsed.includes(key) ? cur.collapsed.filter((c) => c !== key) : [...cur.collapsed, key] });
  };
  const row = (s: Session, _sec: SessionSection, tree?: { kids: Session[]; shut: boolean }, child?: boolean) => {
    const kids = child ? undefined : allTrees.get(s.sessionId);
    return (
      <SessionRow
        key={s.sessionId}
        s={s}
        sel={sel.kind === "session" && sel.id === s.sessionId}
        shown={inPanes.has(s.sessionId)}
        unread={st.unreadSessions.has(s.sessionId)}
        place={placeLine(st, s)}
        remote={!st.machines.find((m) => m.machineId === s.machineId)?.local}
        meta={view.metadata}
        migration={st.migrations[s.sessionId]}
        renaming={st.renaming === s.sessionId}
        store={latest}
        hover={hoverCtrl}
        child={child}
        twist={tree ? (tree.shut ? "shut" : "open") : undefined}
        treeRunning={kids?.length ? treeStatus(s, kids) === "active" : undefined}
        treeMark={(!tree || tree.shut) && kids?.length ? treeMark(s, kids, tree?.shut ? st.unreadSessions : undefined) : undefined}
        onTwist={tree ? toggleTree : undefined}
      />
    );
  };
  const withTree = (s: Session, sec: SessionSection) => {
    const kids = trees.get(s.sessionId);
    if (!kids?.length) return row(s, sec);
    const shut = st.collapsed.includes(`tree:${s.sessionId}`);
    const shown = sliceChildren(kids, allKids.has(s.sessionId), selectedId);
    return (
      <div key={s.sessionId} className="stree">
        {row(s, sec, { kids, shut })}
        {!shut && (
          <div className="kids" role="group" aria-label={displayTitle(s)}>
            {shown.visible.map((k) => row(k, sec, undefined, true))}
            {shown.hiddenCount > 0 && (
              <button className="grp-more" onClick={() => setAllKids((m) => new Set(m).add(s.sessionId))}>
                {t("sidebar.showMore", { count: shown.hiddenCount })}
              </button>
            )}
          </div>
        )}
      </div>
    );
  };
  const list = useRef<HTMLDivElement>(null);
  const end = useRef<HTMLDivElement>(null);
  // The rows get the store as of a click, so a change elsewhere doesn't render them again.
  const latest = useRef(st);
  latest.current = st;

  const [hovered, setHovered] = useState<HoverCardState | null>(null);
  const hoveredRef = useRef(hovered);
  hoveredRef.current = hovered;
  const hoverCtrlRef = useRef<RowHoverController | null>(null);
  if (!hoverCtrlRef.current) {
    hoverCtrlRef.current = createHoverController<HTMLElement>({
      onChange: setHovered,
      measureRow: (rowEl) => {
        if (!rowEl.isConnected) return null;
        const sideRect = rowEl.closest(".side")?.getBoundingClientRect();
        const rowRect = rowEl.getBoundingClientRect();
        if (rowRect.width === 0 && rowRect.height === 0) return null;
        return {
          top: rowRect.top,
          left: (sideRect ? sideRect.right : rowRect.right) + 8,
        };
      },
      canOpen: () => {
        const cur = latest.current;
        return !cur.renaming && !cur.searching && !cur.sheet && !document.body.classList.contains("is-dragging");
      },
    });
  }
  const hoverCtrl = hoverCtrlRef as RefObject<RowHoverController>;
  const hoverOpen = Boolean(hovered && !hovered.closing);
  useEffect(() => {
    if (!hoverOpen) return;
    const onMove = (e: MouseEvent) => {
      const t = e.target;
      if (t instanceof Element && t.closest(".srow[data-session-id], .shover-card")) return;
      hoverCtrl.current.outsideMove({ x: e.clientX, y: e.clientY });
    };
    const onDocLeave = () => hoverCtrl.current.windowLeave();
    window.addEventListener("mousemove", onMove, { passive: true });
    document.documentElement.addEventListener("mouseleave", onDocLeave);
    return () => {
      window.removeEventListener("mousemove", onMove);
      document.documentElement.removeEventListener("mouseleave", onDocLeave);
    };
  }, [hoverOpen]);
  useEffect(() => {
    if (st.renaming || st.searching || st.sheet) hoverCtrl.current.dismiss();
  }, [st.renaming, st.searching, st.sheet]);
  useEffect(() => {
    const onBlur = () => hoverCtrl.current.dismiss();
    const onKey = (e: KeyboardEvent) => {
      if (e.key === "Escape" && hoveredRef.current) hoverCtrl.current.dismiss();
    };
    window.addEventListener("blur", onBlur);
    window.addEventListener("keydown", onKey);
    return () => {
      window.removeEventListener("blur", onBlur);
      window.removeEventListener("keydown", onKey);
      hoverCtrl.current.dismiss();
    };
  }, []);

  // Sync visible sidebar rows to the shared priority scheduler, and immediately
  // inspect newly revealed rows (section expand / Show more) or hovered cards.
  const visibleSidebarIds = useMemo(() => {
    const out = new Set<string>();
    for (const r of rendered) {
      if (!r.open) continue;
      for (const s of r.slice.visible) {
        out.add(s.sessionId);
        const kids = trees.get(s.sessionId);
        if (kids?.length && !st.collapsed.includes(`tree:${s.sessionId}`)) {
          const shown = sliceChildren(kids, allKids.has(s.sessionId), selectedId);
          for (const k of shown.visible) out.add(k.sessionId);
        }
      }
    }
    return out;
  }, [rendered, trees, st.collapsed, allKids, selectedId]);

  const prevVisibleRef = useRef<ReadonlySet<string> | null>(null);
  useEffect(() => {
    st.setVisibleSessionIds(visibleSidebarIds);
    const prev = prevVisibleRef.current;
    prevVisibleRef.current = visibleSidebarIds;
    if (!st.sessionsLoaded || !prev) return;
    const newlyRevealed: string[] = [];
    for (const id of visibleSidebarIds) {
      if (!prev.has(id)) newlyRevealed.push(id);
    }
    if (newlyRevealed.length > 0) {
      st.inspectSessionsGit(newlyRevealed);
    }
  }, [st.sessionsLoaded, st.setVisibleSessionIds, st.inspectSessionsGit, visibleSidebarIds]);

  const activeHoverSessionId = hovered && !hovered.closing ? hovered.sessionId : undefined;
  useEffect(() => {
    if (!st.sessionsLoaded || !activeHoverSessionId) return;
    const t = setTimeout(() => st.inspectSessionsGit(activeHoverSessionId), 150);
    return () => clearTimeout(t);
  }, [st.sessionsLoaded, st.inspectSessionsGit, activeHoverSessionId]);

  // Older sessions load as the end of the list comes into view (again after each page, until the list is full or there are no more).
  // While an open group hides rows behind "Show more", ask on demand instead of pulling page after page into a folded tail.
  const { moreSessions, loadOlderSessions } = st;
  useEffect(() => {
    if (!moreSessions || anyTruncated || !end.current) return;
    const io = new IntersectionObserver((es) => es.some((e) => e.isIntersecting) && loadOlderSessions(), { root: list.current, rootMargin: "200px" });
    io.observe(end.current);
    return () => io.disconnect();
  }, [moreSessions, anyTruncated, loadOlderSessions, sessions]);
  const toggleGroup = (id: string, open: boolean) => {
    if (open && limits[id] !== undefined) {
      const next = { ...limits };
      delete next[id];
      setExpanded({ group: view.group, limits: next });
    }
    st.set({ collapsed: open ? [...st.collapsed, id] : st.collapsed.filter((c) => c !== id) });
  };
  const showMore = (id: string, curLimit: number, hiddenCount: number) => {
    setExpanded({ group: view.group, limits: { ...limits, [id]: curLimit + SECTION_EXPAND_STEP } });
    if (hiddenCount <= SECTION_EXPAND_STEP && moreSessions) loadOlderSessions();
  };
  const hoveredSession = hovered ? sessions.find((s) => s.sessionId === hovered.sessionId) : undefined;
  const onRowPointerDown = (e: ReactPointerEvent<HTMLDivElement>) => {
    if (e.button !== 0 || (e.target as Element).closest("button, input, [role=menu]")) return;
    const rowEl = (e.target as Element).closest<HTMLElement>(".srow[data-session-id]");
    const listEl = list.current;
    const container = rowEl?.closest<HTMLElement>(".side-sessions");
    if (!rowEl || !listEl || !container || rowEl.classList.contains("renaming")) return;
    // An archived row, and work under a conversation with Her, have no other place in the list: they are only dragged out of it.
    const placed = !rowEl.classList.contains("arch") && !rowEl.dataset.child;
    // A conversation with Her is dragged with the work under it (docs/her-conversations.md §3.7).
    const dragEl = rowEl.parentElement?.classList.contains("stree") ? rowEl.parentElement : rowEl;
    const id = rowEl.dataset.sessionId!;
    const sObj = latest.current.sessions.find((x) => x.sessionId === id);
    if (!sObj) return;

    const startX = e.clientX;
    const startY = e.clientY;
    const rect = dragEl.getBoundingClientRect();
    let lastClientY = startY;
    let started = false;
    let scrollRaf = 0;
    let ghost: HTMLElement | null = null;
    let ghostBadge: HTMLElement | null = null;
    // Over the session area or outside the window, the drag is dragSession.ts's.
    let outer: ReturnType<typeof sessionDrag> | null = null;
    let away = false;
    let dropLine: HTMLElement | null = null;
    let pinDropEl: HTMLElement | null = null;
    let envHoverEl: HTMLElement | null = null;
    let pendingEnvId: string | null = null;
    let envHoverTimer: ReturnType<typeof setTimeout> | null = null;
    type DropTarget =
      | { kind: "pin-dropzone" }
      | { kind: "unpin" }
      | { kind: "section"; secId: string; slot: number }
      | { kind: "migrate-machine"; machineId: string; status: "ready" | "resolve" | "blocked" }
      | null;
    let target: DropTarget = null;

    const clearEnvHighlight = () => {
      if (envHoverTimer) {
        clearTimeout(envHoverTimer);
        envHoverTimer = null;
      }
      pendingEnvId = null;
      if (envHoverEl) {
        envHoverEl.classList.remove("drop-ready", "drop-resolve", "drop-blocked");
        envHoverEl = null;
      }
      if (ghostBadge) {
        ghostBadge.style.display = "none";
        ghostBadge.className = "drag-badge";
      }
    };

    const hideIndicators = () => {
      if (dropLine) dropLine.style.display = "none";
      pinDropEl?.classList.remove("over");
      clearEnvHighlight();
      target = null;
    };

    const showLineAt = (viewportY: number, listRect: DOMRect) => {
      if (!dropLine) return;
      dropLine.style.top = `${viewportY - listRect.top + listEl.scrollTop}px`;
      dropLine.style.display = "block";
    };

    const updateTarget = (clientY: number) => {
      if (!started || !ghost || !dropLine) return;
      ghost.style.top = `${rect.top + (clientY - startY)}px`;

      const listRect = listEl.getBoundingClientRect();
      if (pinDropEl) {
        pinDropEl.style.top = `${listEl.scrollTop + 2}px`;
        const pr = pinDropEl.getBoundingClientRect();
        if (clientY >= listRect.top - 12 && clientY <= pr.bottom) {
          pinDropEl.classList.add("over");
          dropLine.style.display = "none";
          target = { kind: "pin-dropzone" };
          return;
        }
        pinDropEl.classList.remove("over");
      }

      const blockOf = (r: HTMLElement) => (r.parentElement?.classList.contains("stree") ? r.parentElement : r);
      const placeInSection = (groupEl: HTMLElement, secId: string) => {
        const rows = [...groupEl.querySelectorAll<HTMLElement>(".srow[data-session-id]:not([data-child])")];
        const origIdx = rows.findIndex((r) => r.dataset.sessionId === id);
        if (rows.length === 0) {
          if (origIdx !== -1) return hideIndicators();
          const hRect = (groupEl.querySelector(".grp-hrow") ?? groupEl).getBoundingClientRect();
          showLineAt(hRect.bottom + 2, listRect);
          target = { kind: "section", secId, slot: 0 };
          return;
        }
        if (origIdx !== -1 && rows.length <= 1) return hideIndicators();

        const otherRows = origIdx === -1 ? rows : rows.filter((_, i) => i !== origIdx);
        let slot = otherRows.length;
        for (let i = 0; i < otherRows.length; i++) {
          const cr = blockOf(otherRows[i]).getBoundingClientRect();
          // Require crossing 35% into an adjacent row when reordering within the same section; use 50% when entering from another section.
          const ratio = origIdx === -1 ? 0.5 : i < origIdx ? 0.65 : 0.35;
          if (clientY < cr.top + cr.height * ratio) {
            slot = i;
            break;
          }
        }
        if (origIdx !== -1 && slot === origIdx) return hideIndicators();

        const lineViewportY =
          slot === 0
            ? blockOf(otherRows[0]).getBoundingClientRect().top - 1
            : slot === otherRows.length
              ? blockOf(otherRows[otherRows.length - 1]).getBoundingClientRect().bottom + 1
              : (blockOf(otherRows[slot - 1]).getBoundingClientRect().bottom + blockOf(otherRows[slot]).getBoundingClientRect().top) / 2;
        showLineAt(lineViewportY, listRect);
        target = { kind: "section", secId, slot };
      };

      const pinnedGroup = container.querySelector<HTMLElement>('[data-sec-id="pinned:pinned"]');
      if (pinnedGroup) {
        const pRect = pinnedGroup.getBoundingClientRect();
        if (clientY <= pRect.bottom + 8) {
          placeInSection(pinnedGroup, "pinned:pinned");
          return;
        }
      }

      const curKids = sentFrom(latest.current, sObj);
      const natSecId = naturalSectionKey(latest.current.view, sObj, new Date(), curKids);

      // Cross-environment drag-and-drop when grouped by machine (3-state preflight + 140ms hover debounce).
      if (latest.current.view.group === "machine") {
        const machineGroups = [...container.querySelectorAll<HTMLElement>('[data-sec-id^="machine:"]')];
        const hitGroup = machineGroups.find((g) => {
          const gr = g.getBoundingClientRect();
          return clientY >= gr.top && clientY <= gr.bottom;
        });
        if (hitGroup) {
          const hitSecId = hitGroup.dataset.secId!;
          const targetMachineId = hitSecId.slice("machine:".length);
          if (targetMachineId && targetMachineId !== sObj.machineId) {
            dropLine.style.display = "none";
            const pre = preflightForDesktop(sObj, targetMachineId, latest.current.machines, latest.current.projects);
            if (pre.level === "same") return;
            const targetName = latest.current.machines.find((m) => m.machineId === targetMachineId)?.machineName || targetMachineId;
            target = { kind: "migrate-machine", machineId: targetMachineId, status: pre.level };
            const applyHighlight = () => {
              if (envHoverEl && envHoverEl !== hitGroup) {
                envHoverEl.classList.remove("drop-ready", "drop-resolve", "drop-blocked");
              }
              envHoverEl = hitGroup;
              hitGroup.classList.remove("drop-ready", "drop-resolve", "drop-blocked");
              hitGroup.classList.add(`drop-${pre.level}`);
              if (ghostBadge) {
                ghostBadge.textContent = migrationDropBadgeText(pre, targetName);
                ghostBadge.className = `drag-badge ${pre.level}`;
                ghostBadge.style.display = "inline-flex";
              }
            };
            if (envHoverEl === hitGroup) {
              applyHighlight();
            } else if (pendingEnvId !== targetMachineId) {
              clearEnvHighlight();
              pendingEnvId = targetMachineId;
              envHoverTimer = setTimeout(() => {
                envHoverTimer = null;
                if (pendingEnvId === targetMachineId) applyHighlight();
              }, 140);
            }
            return;
          }
        }
      }
      clearEnvHighlight();

      const natGroup = container.querySelector<HTMLElement>(`[data-sec-id="${CSS.escape(natSecId)}"]`);
      if (natGroup && !natGroup.querySelector(".grp-h.shut")) {
        const gRect = natGroup.getBoundingClientRect();
        if (clientY >= gRect.top - 6 && clientY <= gRect.bottom + 32) {
          placeInSection(natGroup, natSecId);
          return;
        }
      }

      if (sObj.pinned && pinnedGroup) {
        showLineAt(pinnedGroup.getBoundingClientRect().bottom + 6, listRect);
        target = { kind: "unpin" };
        return;
      }

      hideIndicators();
    };

    const tickAutoScroll = () => {
      scrollRaf = 0;
      if (!started || away || !placed) return;
      const lr = listEl.getBoundingClientRect();
      const edge = 34;
      let delta = 0;
      if (lastClientY < lr.top + edge && listEl.scrollTop > 0) {
        delta = -Math.ceil(((lr.top + edge - lastClientY) / edge) * 9);
      } else if (lastClientY > lr.bottom - edge && listEl.scrollTop < listEl.scrollHeight - listEl.clientHeight) {
        delta = Math.ceil(((lastClientY - (lr.bottom - edge)) / edge) * 9);
      }
      if (delta !== 0) {
        const prev = listEl.scrollTop;
        listEl.scrollTop += delta;
        if (listEl.scrollTop !== prev) updateTarget(lastClientY);
        scrollRaf = requestAnimationFrame(tickAutoScroll);
      }
    };

    const onMove = (ev: PointerEvent) => {
      lastClientY = ev.clientY;
      away = !overSidebar(ev.clientX, ev.clientY);
      if (!started) {
        if (Math.hypot(ev.clientX - startX, ev.clientY - startY) < 5 || (!placed && !away)) return;
        started = true;
        hoverCtrl.current.dismiss();
        document.body.classList.add("is-dragging");
        dragEl.classList.add("dragging-src");
        if (placed && !sObj.pinned && !container.querySelector('[data-sec-id="pinned:pinned"]')) {
          pinDropEl = document.createElement("div");
          pinDropEl.className = "pin-dropzone";
          pinDropEl.style.top = `${listEl.scrollTop + 2}px`;
          pinDropEl.textContent = i18n.t("common:sidebar.pinDrop");
          listEl.appendChild(pinDropEl);
        }
        ghost = dragEl.cloneNode(true) as HTMLElement;
        ghost.classList.remove("dragging-src", "menu-open", "sel", "shown");
        ghost.querySelectorAll(".rowacts").forEach((el) => el.remove());
        ghost.classList.add("drag-ghost");
        ghost.style.width = `${rect.width}px`;
        ghost.style.left = `${rect.left}px`;
        ghost.style.top = `${rect.top}px`;
        ghostBadge = document.createElement("div");
        ghostBadge.className = "drag-badge";
        ghostBadge.style.display = "none";
        ghost.appendChild(ghostBadge);
        document.body.appendChild(ghost);

        dropLine = document.createElement("div");
        dropLine.className = "drop-line";
        dropLine.style.display = "none";
        listEl.appendChild(dropLine);
        outer = sessionDrag(latest, sObj, ghost, ghostBadge);
      }

      if (away || !placed) {
        hideIndicators();
        ghost!.style.left = `${rect.left + (ev.clientX - startX)}px`;
        ghost!.style.top = `${rect.top + (ev.clientY - startY)}px`;
        if (away) outer!.over(ev.clientX, ev.clientY);
        else outer!.rest();
        return;
      }
      outer!.rest();
      ghost!.style.left = `${rect.left}px`;
      updateTarget(ev.clientY);
      if (!scrollRaf) scrollRaf = requestAnimationFrame(tickAutoScroll);
    };

    const cleanup = () => {
      window.removeEventListener("pointermove", onMove);
      window.removeEventListener("pointerup", finish);
      window.removeEventListener("pointercancel", cancel);
      window.removeEventListener("blur", cancel);
      window.removeEventListener("keydown", onKeyDown, true);
      if (scrollRaf) cancelAnimationFrame(scrollRaf);
      scrollRaf = 0;
      if (!started) return;
      document.body.classList.remove("is-dragging");
      dragEl.classList.remove("dragging-src");
      clearEnvHighlight();
      ghost?.remove();
      dropLine?.remove();
      pinDropEl?.remove();
      outer?.end();
    };

    const cancel = () => {
      target = null;
      cleanup();
    };

    const onKeyDown = (ke: KeyboardEvent) => {
      if (ke.key === "Escape" && started) {
        ke.preventDefault();
        ke.stopPropagation();
        cancel();
      }
    };

    const finish = () => {
      const wasStarted = started;
      const chosen = target;
      const flyBackGhost = chosen?.kind === "migrate-machine" && chosen.status === "blocked" ? ghost : null;
      if (flyBackGhost) {
        ghost = null;
        flyBackGhost.classList.add("drag-flyback");
        flyBackGhost.style.top = `${rect.top}px`;
        flyBackGhost.style.left = `${rect.left}px`;
        setTimeout(() => flyBackGhost.remove(), 220);
      }
      if (wasStarted && away) outer?.drop();
      cleanup();
      if (!wasStarted) return;
      swallowClick();

      const curSt = latest.current;
      const curSess = curSt.sessions.find((x) => x.sessionId === id);
      if (!curSess || !chosen) return;

      if (chosen.kind === "migrate-machine") {
        if (chosen.status !== "blocked") {
          curSt.requestMigrateSession(curSess, chosen.machineId);
        }
        return;
      }

      const curSections = listSections(curSt, new Date());
      if (chosen.kind === "pin-dropzone") {
        if (!curSess.pinned) togglePin(curSt, curSess, 0);
      } else if (chosen.kind === "unpin") {
        if (curSess.pinned) togglePin(curSt, curSess);
      } else if (chosen.kind === "section" && chosen.secId === "pinned:pinned") {
        const curPinnedIds = curSections.find((x) => x.grouping === "pinned")?.sessions.map((x) => x.sessionId) ?? [];
        const nextPinnedOrder = insertAt(curPinnedIds, id, chosen.slot);
        const collapsed = curSt.collapsed.filter((c) => c !== "pinned:pinned");
        curSt.set({ pinnedOrder: nextPinnedOrder, collapsed });
        if (!curSess.pinned) void curSt.run(() => setSessionPinned(id, true));
      } else if (chosen.kind === "section") {
        const domGroup = container.querySelector<HTMLElement>(`[data-sec-id="${CSS.escape(chosen.secId)}"]`);
        const visibleIds = domGroup
          ? [...domGroup.querySelectorAll<HTMLElement>(".srow[data-session-id]:not([data-child])")].map((r) => r.dataset.sessionId!)
          : [];
        const sec = curSections.find((x) => `${x.grouping}:${x.key}` === chosen.secId);
        const allSecIds = sec?.sessions.map((x) => x.sessionId) ?? [];
        const reorderedVisible = insertAt(visibleIds, id, chosen.slot);
        const hiddenIds = allSecIds.filter((x) => x !== id && !reorderedVisible.includes(x));
        const nextOrder = [...reorderedVisible, ...hiddenIds];
        const nextSectionOrder = { ...curSt.sectionOrder, [chosen.secId]: nextOrder };
        const patch: Partial<Store> = { sectionOrder: nextSectionOrder };
        if (chosen.secId === "status:active") patch.activeOrder = nextOrder;
        if (curSess.pinned) {
          patch.pinnedOrder = curSt.pinnedOrder.filter((x) => x !== id);
          curSt.set(patch);
          void curSt.run(() => setSessionPinned(id, false));
        } else {
          curSt.set(patch);
        }
      }
    };

    window.addEventListener("pointermove", onMove);
    window.addEventListener("pointerup", finish);
    window.addEventListener("pointercancel", cancel);
    window.addEventListener("blur", cancel);
    window.addEventListener("keydown", onKeyDown, true);
  };
  const iconed = view.group === "project" || view.group === "agent" || view.group === "machine";
  return (
    <div className="side-list" ref={list} onScroll={() => hoverCtrl.current.dismiss()}>
      <div className={`side-sessions ${iconed ? "iconed" : ""}`} role="list" aria-label={t("sidebar.sessions")} onPointerDown={onRowPointerDown}>
        {rendered.map(({ sec, id, open, limit, slice }) => {
          const groupMachine = sec.grouping === "machine" ? machines.find((m) => m.machineId === sec.key) : undefined;
          // A shut group keeps its most pressing mark in sight, as a shut tree does; a ring while any of it runs.
          const shutWork = open ? [] : sec.sessions.flatMap((s) => [s, ...(allTrees.get(s.sessionId) ?? [])]);
          const mark = shutWork.length ? (treeMark(shutWork[0]!, shutWork.slice(1), st.unreadSessions) ?? (shutWork.some(isActive) ? "running" : undefined)) : undefined;
          return (
          <div key={id} role="group" aria-label={sectionTitle(st, sec)} data-sec-id={id}>
            <div className="grp-hrow">
              {sec.grouping === "project" && sec.key !== HER_SECTION && <ProjectIconButton name={sec.key} />}
              {groupMachine && <MachineIconButton m={groupMachine} store={st} />}
              <button
                className={`grp-h ${open ? "" : "shut"}`}
                aria-expanded={open}
                onClick={() => toggleGroup(id, open)}
                onContextMenu={groupMachine && ((e) => (e.preventDefault(), void machineMenu(st, groupMachine)))}
              >
                {sec.grouping === "machine" && !groupMachine && (
                  <EnvironmentBadge size="sm" className="grp-dev" />
                )}
                {(sec.grouping === "agent" || (sec.grouping === "project" && sec.key === HER_SECTION)) && (
                  <span className="slogo grp-logo" aria-hidden="true"><AgentLogo agent={sec.grouping === "agent" ? sec.key : HER_AGENT} size={16} /></span>
                )}
                {iconed && (sec.grouping === "pinned" || sec.grouping === "archived") && (
                  <Icon name={sec.grouping === "pinned" ? "pin" : "archive"} className="grp-dev" />
                )}
                <span className="grp-t">{sectionTitle(st, sec)}</span>
                <span className="grp-tail">
                  {mark === "running" ? <RunWave label={t("status.running")} /> : mark && <TreeMark mark={mark} />}
                  <Icon name="caret" className="sm grp-caret" />
                </span>
              </button>
              <NewInSection sec={sec} />
            </div>
            {open && sec.grouping === "machine" && (() => {
              const incoming = Object.values(st.migrations).filter(
                (m) => m.targetMachineId === sec.key && isMigrationActivePhase(m.phase),
              );
              if (incoming.length === 0) return null;
              return incoming.map((job) => {
                const srcSess = sessions.find((x) => x.sessionId === job.sourceSessionId);
                const title = srcSess ? displayTitle(srcSess) : job.sourceSessionId;
                const pct =
                  job.phase === "transferring"
                    ? Math.min(82, 15 + Math.round((job.bytesTransferred / Math.max(job.bytesTotal, 1)) * 67))
                    : job.phase === "restoring"
                      ? 90
                      : job.phase === "finalizing"
                        ? 96
                        : 12;
                const sub =
                  job.phase === "waiting" || job.phase === "preparing"
                    ? t("migration.rowPreparingIn")
                    : job.phase === "restoring" || job.phase === "finalizing"
                      ? t("migration.rowRestoringIn")
                      : t("migration.rowMovingIn", { pct });
                const isSel = sel.kind === "session" && sel.id === job.sourceSessionId;
                return (
                  <div
                    key={`mig-in:${job.migrationId}`}
                    className={`srow mig-in ${isSel ? "sel" : ""}`}
                    role="listitem"
                    data-testid="migration-incoming-row"
                    onClick={() => st.select(job.sourceSessionId)}
                  >
                    <span className="slogo">
                      <span className="mig-row-spin" aria-hidden="true" />
                    </span>
                    <div className="smain">
                      <div className="sl1">
                        <span className="stitle">{title}</span>
                        {job.phase !== "finalizing" && (
                          <button
                            type="button"
                            className="mig-in-cancel"
                            onClick={(e) => {
                              e.stopPropagation();
                              void st.cancelMigration(job.migrationId);
                            }}
                          >
                            {t("migration.rowCancel")}
                          </button>
                        )}
                      </div>
                      <div className="sl2">
                        <span className="sl2t mig-in-sub">{sub}</span>
                      </div>
                    </div>
                  </div>
                );
              });
            })()}
            {open && sec.sessions.length === 0 && !(sec.grouping === "machine" && Object.values(st.migrations).some((m) => m.targetMachineId === sec.key && isMigrationActivePhase(m.phase))) && (
              <div className="side-none">
                {sec.grouping === "machine" ? t("migration.emptyMachineDrop") : t("sidebar.noneNow")}
              </div>
            )}
            {open && slice.visible.map((s) => withTree(s, sec))}
            {open && slice.hiddenCount > 0 && (
              <button className="grp-more" onClick={() => showMore(id, limit, slice.hiddenCount)}>
                {t("sidebar.showMore", { count: slice.hiddenCount })}
              </button>
            )}
          </div>
          );
        })}
        <SharedWithMe />
        {!st.sessionsLoaded ? null : moreSessions ? (
          anyTruncated ? (
            <div className="endrow">
              <button className="link" onClick={() => loadOlderSessions()}>{t("sidebar.loadOlder")}</button>
            </div>
          ) : (
            <div className="endrow" ref={end}>{t("sidebar.loadingOlder")}</div>
          )
        ) : total === 0 ? (
          <div className="side-empty">
            <b>{t("sidebar.emptyTitle")}</b>
            {t(st.status?.machineOnly ? "sidebar.emptyMachine" : "sidebar.emptyBody")}
          </div>
        ) : (
          <div className="endrow">
            {/* With every group shut, nothing says there is no more: the work is only folded away. */}
            {rendered.some((r) => r.open) && <>{t("sidebar.noOlder")}{" · "}</>}
            <button className="link" onClick={() => st.set({ archived: !st.archived })}>{t(st.archived ? "sidebar.hideArchived" : "sidebar.showArchived")}</button>
          </div>
        )}
      </div>
      {hovered && hoveredSession && (
        <SessionHoverCard
          s={hoveredSession}
          place={placeLine(st, hoveredSession)}
          now={now}
          anchor={hovered}
          onMeasure={(rect) => hoverCtrl.current.setCardRect(rect)}
          onOpen={() => {
            hoverCtrl.current.dismiss();
            st.select(hoveredSession.sessionId);
          }}
          onMouseEnter={() => hoverCtrl.current.cardEnter()}
          onMouseLeave={(e) => hoverCtrl.current.cardLeave({ x: e.clientX, y: e.clientY })}
        />
      )}
    </div>
  );
}


/**
 * The account menu, from the avatar at the sidebar's foot: it opens upward, as wide as the foot. Its head is the
 * account and its link to the server (a ring around the avatar, one line under the name) and opens the account's
 * settings; under it, Settings. Connecting an agent, environments and pairing codes are in the File menu, the
 * palette and the overview.
 */
export function AccountMenu() {
  const [pilot] = usePilot();
  const st = useStore();
  const { t } = useTranslation("common");
  // "key": opened from the keyboard, so the first item is chosen at once, as in a native menu.
  const [open, setOpen] = useState<false | "mouse" | "key">(false);
  const [brokenAvatar, setBrokenAvatar] = useState("");
  const ref = useRef<HTMLDivElement>(null);
  const menu = useRef<HTMLDivElement>(null);
  const foot = useRef<HTMLButtonElement>(null);
  const model = useMemo(() => accountFootModel(st.status, window.hermesh?.userName), [st.status]);
  // The agent with the least left, while a window of it runs low.
  const low = open ? lowLimits(agentLimits(st.machines, new Date()))[0] : undefined;
  const avatarBroken = !!model.avatarUrl && brokenAvatar === model.avatarUrl;
  useEffect(() => {
    if (!open) return;
    (open === "key" ? menu.current?.querySelector<HTMLElement>("[role=menuitem]") : menu.current)?.focus();
    const close = (e: MouseEvent) => ref.current && !ref.current.contains(e.target as Node) && setOpen(false);
    const blur = () => setOpen(false);
    document.addEventListener("mousedown", close);
    window.addEventListener("blur", blur);
    return () => {
      document.removeEventListener("mousedown", close);
      window.removeEventListener("blur", blur);
    };
  }, [open]);
  const choose = (page?: "account") => {
    setOpen(false);
    window.hermesh?.openSettings(page);
  };
  // The keyboard, as in a native menu: arrows move, Esc closes back to the avatar.
  const onKeyDown = (e: ReactKeyboardEvent) => {
    const all = [...(menu.current?.querySelectorAll<HTMLElement>("[role=menuitem]") ?? [])];
    const i = all.indexOf(document.activeElement as HTMLElement);
    const go = { ArrowDown: (i + 1) % all.length, ArrowUp: i <= 0 ? all.length - 1 : i - 1, Home: 0, End: all.length - 1 }[e.key];
    if (go !== undefined) {
      e.preventDefault();
      all[go]?.focus();
    } else if (e.key === "Escape" || e.key === "Tab") {
      e.preventDefault();
      e.stopPropagation();
      setOpen(false);
      foot.current?.focus();
    }
  };
  const linkText = {
    connected: t("sidebar.linkConnected"),
    reconnecting: t("sidebar.linkReconnecting"),
    offline: t("sidebar.linkOffline"),
    local: t("sidebar.localMode"),
  }[model.linkState];
  return (
    <div className="acct" ref={ref}>
      {open && (
        <div className="acct-menu" role="menu" aria-label={t("sidebar.account")} tabIndex={-1} ref={menu} onKeyDown={onKeyDown} onMouseLeave={() => menu.current?.focus()}>
          <button
            className="mi acct-head"
            role="menuitem"
            tabIndex={-1}
            data-link={model.signedIn ? model.linkState : "local"}
            onMouseEnter={(e) => e.currentTarget.focus()}
            onClick={() => choose("account")}
          >
            <AccountAvatar model={model} broken={avatarBroken} onError={() => setBrokenAvatar(model.avatarUrl)} />
            <span className="acct-meta">
              <span className="acct-name">{model.signedIn ? model.displayName : t("sidebar.signedOut")}</span>
              <span className="acct-link" data-testid="account-link">
                {model.signedIn ? (
                  <>
                    <i className="dotc" />
                    <span>{linkText}</span>
                    {model.serverHost && <span className="mono" title={model.serverHost}>· {model.serverHost}</span>}
                  </>
                ) : (
                  <span>{t("sidebar.signedOutHint")}</span>
                )}
              </span>
            </span>
            <Icon name="chevR" className="sm" />
          </button>
          <div className="msep" role="separator" />
          <button
            className="mi"
            role="menuitem"
            tabIndex={-1}
            onMouseEnter={(e) => e.currentTarget.focus()}
            onClick={() => {
              setOpen(false);
              st.set({ sheet: { kind: "usageLimits" } });
            }}
          >
            <Icon name="gauge" />
            <span className="acct-usage">{t("accountMenu.usage")}</span>
            {low && <span className="acct-low">{t("accountMenu.usageLow", { agent: codingAgentShort(low.card.agent), left: low.window.left })}</span>}
          </button>
          <button className="mi" role="menuitem" tabIndex={-1} onMouseEnter={(e) => e.currentTarget.focus()} onClick={() => choose()}>
            <Icon name="gear" />
            <span>{t("accountMenu.settings")}</span>
            <span className="kbd">{keys("CmdOrCtrl+,")}</span>
          </button>
        </div>
      )}
      <button
        className="side-foot"
        ref={foot}
        aria-label={t("sidebar.account")}
        aria-haspopup="menu"
        aria-expanded={!!open}
        data-signed-in={model.signedIn ? "true" : "false"}
        onClick={(e) => setOpen(open ? false : e.detail ? "mouse" : "key")}
      >
        <span className="av-wrap" aria-hidden="true">
          <AccountAvatar model={model} broken={avatarBroken} onError={() => setBrokenAvatar(model.avatarUrl)} />
          {model.signedIn && model.linkState !== "connected" && <i className="av-warn" />}
        </span>
        <span className={`foot-name${model.signedIn ? "" : " out"}`}>
          {model.signedIn ? model.displayName : t("sidebar.signedOut")}
        </span>
        <Icon name="chevD" className="sm chev" />
      </button>
      {pilot && <button className="pilot-open" title={i18n.t("settings:pilot.name")} aria-label={i18n.t("settings:pilot.name")}
        onClick={() => {
          void window.hermesh?.pilot?.("show").catch(() => false).then(ok => {
            if (!ok) window.hermesh?.openSettings("explore");
          });
        }}><Icon name="pilot" /></button>}
    </div>
  );
}

function AccountAvatar({ model, broken, onError }: { model: AccountFootModel; broken: boolean; onError: () => void }) {
  if (!model.signedIn) return <span className="av out" aria-hidden="true"><Icon name="user" /></span>;
  if (model.hosted) {
    if (model.avatarUrl && !broken) {
      return <span className="av" aria-hidden="true"><img src={model.avatarUrl} alt="" onError={onError} /></span>;
    }
    return <span className="av hosted" aria-hidden="true">{model.initial}</span>;
  }
  return <span className="av server" aria-hidden="true"><Icon name="server" /></span>;
}

type RowHoverController = HoverController<HTMLElement>;

type SideListRunTracker = {
  add: (el: HTMLElement) => void;
  remove: (el: HTMLElement) => void;
};

const sideListTrackers = new WeakMap<Element, SideListRunTracker>();

function sideListTrackerFor(scroller: Element): SideListRunTracker {
  let tracker = sideListTrackers.get(scroller);
  if (!tracker) {
    const rows = new Set<HTMLElement>();
    const syncRow = (el: HTMLElement, sr: DOMRect) => {
      if (sr.height <= 0) return;
      const r = el.getBoundingClientRect();
      const off = r.height > 0 && (r.bottom < sr.top - 120 || r.top > sr.bottom + 120);
      if (off !== el.hasAttribute("data-offscreen")) {
        if (off) el.setAttribute("data-offscreen", "1");
        else {
          el.removeAttribute("data-offscreen");
          syncRunningAnimations(el);
        }
      }
    };
    const syncAll = () => {
      if (rows.size === 0) return;
      const sr = scroller.getBoundingClientRect();
      for (const el of rows) syncRow(el, sr);
    };
    scroller.addEventListener("scroll", syncAll, { passive: true });
    if (typeof ResizeObserver !== "undefined") {
      new ResizeObserver(syncAll).observe(scroller);
    }
    tracker = {
      add(el) {
        rows.add(el);
        syncRow(el, scroller.getBoundingClientRect());
      },
      remove(el) {
        rows.delete(el);
        if (el.hasAttribute("data-offscreen")) el.removeAttribute("data-offscreen");
      },
    };
    sideListTrackers.set(scroller, tracker);
  }
  return tracker;
}

/**
 * A session in the sidebar (docs/her-team.md §16): Her's avatar when it is a conversation with Her (coding sessions
 * stay text-only) — inline on the left in single-line mode, or leading the metadata line in metadata mode so every
 * row's title aligns cleanly — the title (shimmering left to right while it runs), and one trailing mark (an orange
 * dot while it waits for the owner, a red one when it failed, a brand-blue three-dot wave while it runs, a brand-blue
 * dot when freshly completed and unread, or a delivered Git icon when pushed/merged); with metadata, the project and
 * the machine it runs on (a Her conversation, which has no project: the machine alone), a cloud when that machine is
 * not this one, and the time. Quick archive/unarchive (when applicable) and ⋯ in the mark's place on hover;
 * right-click for the native menu.
 */
export const SessionRow = memo(function SessionRow({ s, sel, shown, unread, place, remote, meta, renaming, store, hover, child, twist, treeRunning, treeMark, onTwist, migration }: {
  s: Session; sel: boolean; /** In a pane, the focused one or another. */ shown?: boolean; unread?: boolean; place: string; remote: boolean; meta: boolean; renaming: boolean; store: RefObject<Store>; hover?: RefObject<RowHoverController>;
  /** Work under a conversation with Her: no pin of its own, and it goes where the conversation goes. */
  child?: boolean;
  /** A conversation with work under it: open or shut, with the tree's most urgent mark while shut (D12). */
  twist?: "open" | "shut";
  treeRunning?: boolean;
  treeMark?: "waiting" | "failed" | "unread";
  onTwist?: (id: string) => void;
  migration?: MigrationJob;
}) {
  const { t } = useTranslation("common");
  const archived = s.status === SessionStatus.ARCHIVED;
  const running = (treeRunning ?? (isActive(s) && !needsAttention(s))) && !treeMark;
  const runLabel = running ? t(s.status === SessionStatus.QUEUED ? "status.queued" : s.status === SessionStatus.PREPARING ? "status.preparing" : "status.running") : undefined;
  const rowElRef = useRef<HTMLDivElement | null>(null);
  useLayoutEffect(() => {
    if (running && rowElRef.current) syncRunningAnimations(rowElRef.current);
  }, [running]);
  useEffect(() => {
    const el = rowElRef.current;
    if (!running || !el) return;
    const scroller = el.closest(".side-list");
    if (!scroller) return;
    const tracker = sideListTrackerFor(scroller);
    tracker.add(el);
    return () => tracker.remove(el);
  }, [running]);
  useEffect(() => {
    const el = rowElRef.current;
    if (!el || !hover) return;
    return () => hover.current.unmount(s.sessionId, el);
  }, [hover, s.sessionId]);
  // Where the ⋯ menu opens (under its button), while it is open.
  const [menu, setMenu] = useState<{ anchor: HTMLElement; key: boolean } | null>(null);
  const [pendingTitle, setPendingTitle] = useState<string | null>(null);
  const shownTitle = pendingTitle ?? displayTitle(s);
  const migActive = isMigrationActivePhase(migration?.phase);
  const migFailed = migration?.phase === "failed";
  const herConv = isHerConversation(s);
  const logoInMeta = herConv && meta;
  return (
    <div
      ref={rowElRef}
      className={`srow ${renaming ? "renaming" : "has-act"} ${sel ? "sel" : ""} ${shown ? "shown" : ""} ${menu ? "menu-open" : ""} ${archived ? "arch" : ""} ${twist ? "tree" : ""} ${migActive ? "migrating" : ""} ${migFailed ? "mig-failed" : ""}`}
      role="listitem"
      data-session-id={s.sessionId}
      data-child={child || undefined}
      aria-current={sel || undefined}
      tabIndex={0}
      onMouseEnter={(e) => !renaming && !menu && hover?.current.enter(s.sessionId, e.currentTarget, { x: e.clientX, y: e.clientY })}
      onMouseMove={(e) => !renaming && !menu && hover?.current.move(s.sessionId, e.currentTarget, { x: e.clientX, y: e.clientY })}
      onMouseLeave={(e) => hover?.current.leave(s.sessionId, { x: e.clientX, y: e.clientY })}
      onClick={(e) => {
        hover?.current.dismiss();
        if (renaming) return;
        if (toNewWindow(e)) window.hermesh?.openSessionWindow(s.sessionId);
        else store.current.select(s.sessionId);
      }}
      onDoubleClick={(e) => {
        hover?.current.dismiss();
        if (!renaming && !toNewWindow(e)) store.current.set({ renaming: s.sessionId });
      }}
      onKeyDown={(e) => !renaming && e.key === "Enter" && store.current.select(s.sessionId)}
      onContextMenu={(e) => {
        if (renaming) return;
        e.preventDefault();
        hover?.current.dismiss();
        sessionMenu(store.current, s);
      }}
    >
      {herConv && !logoInMeta && (
        <span className="slogo" aria-hidden="true">
          <SessionLogo s={s} size={16} />
        </span>
      )}
      <div className="smain">
        <div className="sl1">
          {renaming ? (
            <TitleInput
              initial={shownTitle}
              className="srename"
              onDone={(title) => {
                const st = store.current;
                st.set({ renaming: null });
                if (!title) return;
                setPendingTitle(title);
                void st.run(() => sessionApi.updateSession({ sessionId: s.sessionId, title })).finally(() => setPendingTitle(null));
              }}
            />
          ) : (
            <RowTitle s={s} title={shownTitle} running={running} />
          )}
          {!renaming && s.pendingProposals > 0 && (
            // Messages people it is shared with wrote, waiting for this owner (docs/collaboration-collaborator.md §3.5).
            <span className="cnt" data-testid="row-proposals" title={i18n.t("share:attention.proposalsShort", { count: s.pendingProposals })}>{s.pendingProposals}</span>
          )}
          {!renaming && <span className="smeta">{treeMark ? <TreeMark mark={treeMark} /> : <RowMark s={s} unread={unread} runLabel={runLabel} />}</span>}
          {!renaming && (
            <span className="rowacts">
              {(archived || canArchive(store.current, s)) && (() => {
                const kidsCount = archived ? 0 : archiveChildCount(store.current, s);
                const label = archived
                  ? t("sessionMenu.unarchive")
                  : kidsCount > 0
                    ? t("sessionMenu.archiveWithChildren")
                    : t("sessionMenu.archive");
                const tip = archived
                  ? t("sessionMenu.unarchive")
                  : kidsCount > 0
                    ? t("sessionMenu.archiveWithChildrenHint", { count: kidsCount })
                    : t("sessionMenu.archive");
                return (
                  <button
                    className="rowact"
                    title={tip}
                    aria-label={label}
                    onDoubleClick={(e) => e.stopPropagation()}
                    onClick={(e) => {
                      e.stopPropagation();
                      hover?.current.dismiss();
                      if (archived) void unarchive(store.current, s);
                      else archive(store.current, s);
                    }}
                  >
                    <Icon name={archived ? "unarchive" : "archive"} />
                  </button>
                );
              })()}
              <button
                className="rowact"
                title={t("sessionMenu.more")}
                aria-label={t("sessionMenu.more")}
                aria-haspopup="menu"
                aria-expanded={!!menu}
                onDoubleClick={(e) => e.stopPropagation()}
                onClick={(e) => {
                  e.stopPropagation();
                  hover?.current.dismiss();
                  setMenu(menu ? null : { anchor: e.currentTarget, key: e.detail === 0 });
                }}
              >
                <Icon name="more" />
              </button>
            </span>
          )}
          {!renaming && twist && (
            <button
              className={`twist ${twist}`}
              title={t(twist === "shut" ? "sidebar.expand" : "sidebar.collapse")}
              aria-label={t(twist === "shut" ? "sidebar.expand" : "sidebar.collapse")}
              aria-expanded={twist === "open"}
              onDoubleClick={(e) => e.stopPropagation()}
              onClick={(e) => {
                e.stopPropagation();
                onTwist?.(s.sessionId);
              }}
            >
              <Icon name="chevD" className="sm" />
            </button>
          )}
          {menu && <RowMenu s={s} at={menu} store={store} onClose={() => setMenu(null)} />}
        </div>
        {(meta || migActive || migFailed) && (
          <div className="sl2">
            {logoInMeta && (
              <span className="slogo slogo-meta" aria-hidden="true">
                <SessionLogo s={s} size={13} />
              </span>
            )}
            <span className={`sl2t ${migFailed ? "mig-err" : ""}`}>
              {migActive && migration
                ? t("migration.rowMovingOut", { name: migration.targetMachineName })
                : migFailed
                  ? t("migration.rowFailed")
                  : place}
            </span>
            {meta && !migActive && !migFailed && <RowTime s={s} />}
            {meta && !migActive && !migFailed && remote && (
              <span className="sremote" role="img" aria-label={t("sidebar.otherMachine")} title={t("sidebar.otherMachine")}>
                <Icon name="cloud" />
              </span>
            )}
          </div>
        )}
      </div>
    </div>
  );
});

/** ⌘-click (Ctrl elsewhere) opens a session in a window of its own. */
const toNewWindow = (e: { metaKey: boolean; ctrlKey: boolean }) => (platform === "mac" ? e.metaKey : e.ctrlKey);

/** The session's context menu (native): open, here, beside or in its own window; invite, continue on, Remote Desktop; pin, rename, archive; copy its id; delete. */
async function sessionMenu(st: Store, s: Session) {
  const archived = s.status === SessionStatus.ARCHIVED;
  const child = !!st.view.nest && [...childrenOf(st.sessions, st.view).values()].some((kids) => kids.includes(s));
  const m = st.machines.find((x) => x.machineId === s.machineId);
  const canRemote = canShowRemoteDesktopInMenu(m, Boolean(st.status?.initialized) && !st.status?.machineOnly);
  const continueOn = !archived && !child ? continueOnNativeMenuItem(s, st.machines, st.projects) : null;
  const beside = showsPanes(st.selection) && openBeside(st, s.sessionId);
  // The order of the ⋯ menus (RowMenu, the session page's), with Open first and the id to copy before delete.
  const id = await window.hermesh?.popupMenu(
    menuGroups<NativeMenuItem>(
      [
        [
          { id: "open", label: i18n.t("common:sessionMenu.open") },
          beside && { id: "openBeside", label: i18n.t("common:sessionMenu.openBeside"), enabled: beside.can },
          { id: "openInWindow", label: i18n.t("common:sessionMenu.openInWindow") },
        ],
        [
          offersShare(st.sharing, st.status) && !isHerConversation(s) && { id: "share", label: i18n.t("share:menu.share") },
          canPublish(st.published, s, st.status?.selfHosted) && { id: "publish", label: i18n.t("share:web.menu") },
          continueOn,
          canRemote && { id: "remoteDesktop", label: i18n.t("common:sessionMenu.remoteDesktop") },
        ],
        [
          !archived && !child && { id: s.pinned ? "unpin" : "pin", label: i18n.t(s.pinned ? "common:sessionMenu.unpin" : "common:sessionMenu.pin") },
          { id: "rename", label: i18n.t("common:sessionMenu.rename") },
          { id: archived ? "unarchive" : "archive", label: archived ? i18n.t("common:sessionMenu.unarchive") : archiveMenuLabel(st, s), enabled: archived || canArchive(st, s) },
        ],
        [{ id: "copy", label: i18n.t("common:sessionMenu.copyId") }],
        [{ id: "delete", label: i18n.t("common:sessionMenu.delete") }],
      ],
      { separator: true },
    ),
  );
  switch (id) {
    case "open":
      return st.select(s.sessionId);
    case "openBeside":
      return st.dropInPane(s.sessionId, st.split.focus, "right");
    case "openInWindow":
      return window.hermesh?.openSessionWindow(s.sessionId);
    case "remoteDesktop":
      return openRemoteDesktop(st, s.machineId);
    case "pin":
    case "unpin":
      return togglePin(st, s);
    case "share":
      return openSharePanel(st, s.sessionId);
    case "publish":
      return openPublishPanel(st, s.sessionId);
    case "rename":
      return st.set({ renaming: s.sessionId });
    case "archive":
      return archive(st, s);
    case "unarchive":
      return unarchive(st, s);
    case "delete":
      return confirmDelete(st, s);
    case "copy":
      return navigator.clipboard.writeText(s.sessionId);
    default:
      if (id?.startsWith("migrate:")) {
        return st.requestMigrateSession(s, id.slice("migrate:".length));
      }
  }
}

/**
 * A row's ⋯ menu: open beside or in its own window; invite, continue on, Remote Desktop; pin, rename, archive
 * (or unarchive); and delete after a separator. Drawn like the view menu, right-aligned under its button;
 * clicks stay in the menu, not the row.
 */
function RowMenu({ s, at, store, onClose }: { s: Session; at: { anchor: HTMLElement; key: boolean }; store: RefObject<Store>; onClose: () => void }) {
  const { t } = useTranslation("common");
  const archived = s.status === SessionStatus.ARCHIVED;
  const st = store.current;
  const child = !!st.view.nest && [...childrenOf(st.sessions, st.view).values()].some((kids) => kids.includes(s));
  // A conversation with Her waits for what it sent to stop (D14).
  const waits = !archived && isArchivable(s) && !canArchive(st, s);
  const m = st.machines.find((x) => x.machineId === s.machineId);
  const canRemote = canShowRemoteDesktopInMenu(m, Boolean(st.status?.initialized) && !st.status?.machineOnly);
  const continueOn = !archived && !child
    ? continueOnMenuEntry(s, st.machines, st.projects, (targetId) => store.current.requestMigrateSession(s, targetId))
    : null;
  const beside = showsPanes(st.selection) && openBeside(st, s.sessionId);
  // Where else to open it, what moves the session on, then what tidies the list, then delete (the session page's ⋯ in the same order).
  const items = menuGroups<MenuEntry | null>(
    [
      [
        beside && { id: "openBeside", label: t("sessionMenu.openBeside"), icon: "panelRight", disabled: !beside.can, title: beside.why, run: () => store.current.dropInPane(s.sessionId, store.current.split.focus, "right") },
        { id: "openInWindow", label: t("sessionMenu.openInWindow"), icon: "ext", hint: t("sessionMenu.modClick", { key: platform === "mac" ? "⌘" : "Ctrl" }), run: () => window.hermesh?.openSessionWindow(s.sessionId) },
      ],
      [
        offersShare(st.sharing, st.status) && !isHerConversation(s) && { id: "share", label: i18n.t("share:menu.share"), icon: "persons", run: () => openSharePanel(store.current, s.sessionId) },
        canPublish(st.published, s, st.status?.selfHosted) && { id: "publish", label: i18n.t("share:web.menu"), icon: "globe", run: () => openPublishPanel(store.current, s.sessionId) },
        continueOn,
        canRemote && { id: "remoteDesktop", label: t("sessionMenu.remoteDesktop"), icon: "display", run: () => openRemoteDesktop(store.current, s.machineId) },
      ],
      [
        !archived && !child && { id: s.pinned ? "unpin" : "pin", label: t(s.pinned ? "sessionMenu.unpin" : "sessionMenu.pin"), icon: "pin", run: () => togglePin(store.current, s) },
        { id: "rename", label: t("sessionMenu.rename"), icon: "edit", run: () => store.current.set({ renaming: s.sessionId }) },
        archived
          ? { id: "unarchive", label: t("sessionMenu.unarchive"), icon: "unarchive", run: () => unarchive(store.current, s) }
          : { id: "archive", label: archiveMenuLabel(st, s), icon: "archive", run: () => archive(store.current, s), disabled: !canArchive(st, s), title: waits ? t("sessionMenu.stillRunning") : undefined },
      ],
      [{ id: "delete", label: t("sessionMenu.delete"), icon: "trash", run: () => confirmDelete(store.current, s), danger: true }],
    ],
    null,
  );
  return (
    <PopMenu
      label={t("sessionMenu.more")}
      items={items}
      anchor={at.anchor}
      keyboard={at.key}
      align="right"
      onClose={onClose}
    />
  );
}

/** A row's title; while it runs (and nothing needs the owner), a fainter band crosses it left to right (app.css .stitle.run). */
function RowTitle({ s, title, running }: { s: Session; title: string; running: boolean }) {
  const run = running || s.titleGenerating;
  return (
    <span className={`stitle ${run ? "run" : ""}`} title={title}>
      {title}
      {run && <TitleShine text={title} />}
    </span>
  );
}

/** A session's title edited in place: ↩ or leaving the field keeps what is written, Esc puts it back. */
export function TitleInput({
  initial,
  className,
  testId,
  onDone,
}: {
  initial: string;
  className: string;
  testId?: string;
  onDone: (title: string | null) => void;
}) {
  const { t } = useTranslation("common");
  const [value, setValue] = useState(initial);
  const done = useRef(false);
  const finish = (keep: boolean) => {
    if (done.current) return;
    done.current = true;
    const title = value.trim();
    onDone(keep && title && title !== initial ? title : null);
  };
  return (
    <input
      className={className}
      aria-label={t("sessionMenu.renameLabel")}
      data-testid={testId}
      autoFocus
      spellCheck={false}
      placeholder={initial}
      value={value}
      onFocus={(e) => e.currentTarget.select()}
      onChange={(e) => setValue(e.target.value)}
      onClick={(e) => e.stopPropagation()}
      onDoubleClick={(e) => e.stopPropagation()}
      onContextMenu={(e) => e.stopPropagation()}
      onKeyDown={(e) => {
        e.stopPropagation();
        if (e.nativeEvent.isComposing || e.keyCode === 229) return;
        if (e.key === "Enter") {
          e.preventDefault();
          finish(true);
        } else if (e.key === "Escape") {
          e.preventDefault();
          finish(false);
        }
      }}
      onBlur={() => finish(true)}
    />
  );
}

/** A shut tree's most urgent mark: something in it waits for the owner, failed, or cleanly completed unread. */
function TreeMark({ mark }: { mark: "waiting" | "failed" | "unread" }) {
  const { t } = useTranslation("common");
  if (mark === "waiting") return <span className="dot-w" role="img" aria-label={t("status.waiting")} />;
  if (mark === "failed") return <span className="dot-r" role="img" aria-label={t("status.failed")} />;
  return <span className="dot-u" role="img" aria-label={t("status.unreadCompleted")} />;
}

/** Brand-blue three-dot wave for active sessions and collapsed active groups, phase-locked to document.timeline. */
function RunWave({ label }: { label: string }) {
  const ref = useRef<HTMLSpanElement | null>(null);
  useLayoutEffect(() => {
    if (ref.current) syncRunningAnimations(ref.current);
  }, []);
  return (
    <span ref={ref} className="run-dots" role="img" aria-label={label}>
      <i aria-hidden="true" />
      <i aria-hidden="true" />
      <i aria-hidden="true" />
    </span>
  );
}

/** A row's one mark, its state in words for screen readers; priority: waiting > failed > offline > running > unread completed > Git mark. */
function RowMark({ s, unread, runLabel }: { s: Session; unread?: boolean; runLabel?: string }) {
  const { t } = useTranslation("common");
  if (s.status === SessionStatus.WAITING_INPUT || isQueuePaused(s)) return <span className="dot-w" role="img" aria-label={t(isQueuePaused(s) ? "status.queuePaused" : "status.waiting")} />;
  if (isFailed(s)) return <span className="dot-r" role="img" aria-label={t(s.status === SessionStatus.CRASHED ? "status.crashed" : "status.failed")} />;
  // Its machine cannot be read now: show a compact offline indicator matching iOS instead of raw status text.
  if (s.status === SessionStatus.UNSPECIFIED) return <span className="row-off" role="img" aria-label={statusTitle(s.status)}><Icon name="wifiOff" className="sm" /></span>;
  if (runLabel) return <RunWave label={runLabel} />;
  if (unread) return <span className="dot-u" role="img" aria-label={t("status.unreadCompleted")} />;
  const gitMark = sessionGitMark(s);
  if (gitMark === "pushed") return <span className="gmark pushed" role="img" aria-label={t("git.pushed")}><Icon name="gitPushed" /></span>;
  if (gitMark === "draft") return <span className="gmark draft" role="img" aria-label={t("git.draft")}><Icon name="gitPushed" /></span>;
  if (gitMark === "merged") return <span className="gmark merged" role="img" aria-label={t("git.merged")}><Icon name="gitMerged" /></span>;
  return null;
}

/**
 * Interactive hover card anchored beside the sidebar: clickable header to jump
 * into the session, metadata, live/attention excerpt preview, and Git delivery
 * status with clickable GitHub PR/branch/commit/compare links and branch copy.
 */
function SessionHoverCard({ s, place, now, anchor, onMeasure, onOpen, onMouseEnter, onMouseLeave }: {
  s: Session;
  place: string;
  now: Date;
  anchor: HoverCardState;
  onMeasure: (rect: Rect) => void;
  onOpen: () => void;
  onMouseEnter: () => void;
  onMouseLeave: (e: React.MouseEvent<HTMLDivElement>) => void;
}) {
  const { t } = useTranslation("common");
  const ref = useRef<HTMLDivElement>(null);
  const sizeRef = useRef({ w: 312, h: 132 });
  const [clampedOverride, setClampedOverride] = useState<{ key: string; left: number; top: number; clamped: boolean } | null>(null);
  const anchorKey = `${s.sessionId}:${anchor.left}:${anchor.top}`;
  const defaultLeft = Math.max(8, Math.min(anchor.left, innerWidth - sizeRef.current.w - 8));
  const defaultTop = Math.max(8, Math.min(anchor.top - 4, innerHeight - sizeRef.current.h - 8));
  const pos = clampedOverride?.key === anchorKey
    ? clampedOverride
    : { left: defaultLeft, top: defaultTop, clamped: defaultLeft < anchor.left - 4 };

  useLayoutEffect(() => {
    const el = ref.current;
    if (!el) return;
    const h = el.offsetHeight;
    const w = el.offsetWidth;
    sizeRef.current = { w, h };
    const left = Math.max(8, Math.min(anchor.left, innerWidth - w - 8));
    const top = Math.max(8, Math.min(anchor.top - 4, innerHeight - h - 8));
    const clamped = left < anchor.left - 4;
    if (left !== pos.left || top !== pos.top || clamped !== pos.clamped) {
      setClampedOverride({ key: anchorKey, left, top, clamped });
    }
    onMeasure({ left, right: left + w, top, bottom: top + h });
  }, [anchor.left, anchor.top, anchorKey, pos.clamped, pos.left, pos.top, s]);

  const timeText = s.status === SessionStatus.RUNNING
    ? clockText(elapsedSeconds(dateOf(s.progress?.turnStartedAt) ?? createdDate(s), now))
    : listTime(updatedDate(s), now);
  const title = displayTitle(s);
  const excerpt = buildSessionExcerpt({
    waiting: s.status === SessionStatus.WAITING_INPUT || isQueuePaused(s),
    failed: isFailed(s),
    active: isActive(s),
    error: s.error,
    result: s.result,
    progress: s.progress,
  });
  const showExcerpt = Boolean(excerpt && (excerpt.kind !== "latest" || !hasGitDeliveryBox(s)));
  const excerptHeading =
    excerpt?.kind === "waiting" ? t("search.excerptWaiting")
    : excerpt?.kind === "failed" ? t("search.excerptFailed")
    : excerpt?.kind === "running" ? t("search.excerptRunning")
    : t("search.excerptLatest");
  const subParts = [place, timeText];

  const openIfNotSelecting = () => {
    if (window.getSelection()?.toString().trim()) return;
    onOpen();
  };

  return createPortal(
    <div
      className={`shover-card${pos.clamped ? " no-bridge" : ""}${anchor.gliding ? " gliding" : ""}${anchor.closing ? " closing" : ""}`}
      data-testid="session-hover-card"
      ref={ref}
      style={{ left: pos.left, top: pos.top }}
      role="region"
      aria-label={title}
      onMouseEnter={onMouseEnter}
      onMouseLeave={onMouseLeave}
    >
      <div
        className="shover-head is-clickable"
        role="button"
        tabIndex={0}
        onClick={openIfNotSelecting}
        onKeyDown={(e) => {
          if (e.key === "Enter" || e.key === " ") {
            e.preventDefault();
            onOpen();
          }
        }}
      >
        <span className="shover-logo"><SessionLogo s={s} size={18} /></span>
        <div className="shover-hmain">
          <div className="shover-title">{title}</div>
          <div className="shover-sub">{subParts.join(" · ")}</div>
        </div>
      </div>
      {showExcerpt && excerpt && (
        <div className={`shover-ex ${excerpt.kind}`}>
          {excerpt.kind !== "latest" && <div className="shover-ex-h">{excerptHeading}</div>}
          <div className="shover-ex-t">{excerpt.text}</div>
        </div>
      )}
      <GitDeliveryBox s={s} />
    </div>,
    document.body,
  );
}

/** The second line's right end, under the status: how long a running turn has run, else when the session last changed. */
function RowTime({ s }: { s: Session }) {
  const running = s.status === SessionStatus.RUNNING;
  const now = useNow(running ? 1000 : 30_000);
  const text = running ? clockText(elapsedSeconds(dateOf(s.progress?.turnStartedAt) ?? createdDate(s), now)) : listTime(updatedDate(s), now);
  return <span className="stime">{text}</span>;
}

type ViewPane = "group" | "sort" | "show";
type ViewChoice = {
  label: string;
  on: boolean;
  role: "menuitemradio" | "menuitemcheckbox" | "menuitem";
  patch?: Partial<SessionView>;
  run?: () => void;
} | null;

/**
 * The list's view menu, by "Sessions": grouping, sorting by last activity
 * and whether rows show their metadata, each a submenu. Drawn like the
 * account menu but opaque, over the list; the keyboard works as in a native
 * menu (→ opens a submenu, ← and Esc go back). Rows follow the mouse only as
 * it moves, so a menu opening under a resting pointer keeps the keyboard's choice.
 */
export function ListViewMenu() {
  const st = useStore();
  const { t } = useTranslation("common");
  const v = st.view;
  const [open, setOpen] = useState<false | "mouse" | "key">(false);
  const [pane, setPane] = useState<{ id: ViewPane; key: boolean } | null>(null);
  const [at, setAt] = useState({ x: 0, y: 0, sx: 0, sy: 0 });
  const btn = useRef<HTMLButtonElement>(null);
  const menu = useRef<HTMLDivElement>(null);
  const sub = useRef<HTMLDivElement>(null);
  const close = (back: boolean) => {
    setOpen(false);
    setPane(null);
    if (back) btn.current?.focus();
  };
  useEffect(() => {
    if (!open) return;
    (open === "key" ? menu.current?.querySelector<HTMLElement>("[role=menuitem]") : menu.current)?.focus();
    const outside = (e: MouseEvent) => ![btn, menu, sub].some((r) => r.current?.contains(e.target as Node)) && close(false);
    const blur = () => close(false);
    document.addEventListener("mousedown", outside);
    window.addEventListener("blur", blur);
    return () => {
      document.removeEventListener("mousedown", outside);
      window.removeEventListener("blur", blur);
    };
  }, [open]);
  // The submenu beside its row, on the left when there's no room on the right; from the keyboard its first item takes focus.
  useLayoutEffect(() => {
    if (!pane || !menu.current || !sub.current) return;
    const m = menu.current.getBoundingClientRect();
    const r = menu.current.querySelector(`[data-pane=${pane.id}]`)!.getBoundingClientRect();
    const w = sub.current.offsetWidth;
    setAt((a) => ({ ...a, sx: m.right + w + 4 > innerWidth ? m.left - w - 2 : m.right + 2, sy: r.top - 5 }));
    if (pane.key) sub.current.querySelector<HTMLElement>("[role^=menuitem]")?.focus();
  }, [pane]);
  const toggle = (e: { detail: number }) => {
    if (open) return close(false);
    const r = btn.current!.getBoundingClientRect();
    // Right-aligned to the button, so it opens leftward, over the sidebar.
    setAt({ x: innerWidth - r.right, y: r.bottom + 4, sx: 0, sy: 0 });
    setOpen(e.detail ? "mouse" : "key");
  };
  const choose = (patch: Partial<SessionView>) => {
    st.set({ view: { ...v, ...patch }, viewChosen: true });
    close(true);
  };
  const groups = { sender: t("listView.bySender"), status: t("listView.byStatus"), date: t("listView.byDate"), project: t("listView.byProject"), agent: t("listView.byAgent"), machine: t("listView.byMachine") };
  const panes: { id: ViewPane; label: string; value: string }[] = [
    { id: "group", label: t("listView.group"), value: groups[v.group] },
    { id: "sort", label: t("listView.sort"), value: t(v.newestFirst ? "listView.newestFirst" : "listView.oldestFirst") },
    { id: "show", label: t("listView.show"), value: t(v.metadata ? (v.nest ? "listView.metadataNested" : "listView.metadata") : v.nest ? "listView.nestedOnly" : "listView.titleOnly") },
  ];
  const hasCustomOrder = st.activeOrder.length > 0 || st.pinnedOrder.length > 0 || Object.keys(st.sectionOrder).length > 0;
  const choices: Record<ViewPane, ViewChoice[]> = {
    group: (Object.keys(groups) as SessionView["group"][]).map((g) => ({ label: groups[g], on: v.group === g, role: "menuitemradio", patch: { group: g } })),
    sort: [
      { label: t(v.group === "status" ? "listView.defaultSort" : "listView.defaultSortActive"), on: v.sort === "default", role: "menuitemradio", patch: { sort: "default" } },
      { label: t("listView.created"), on: v.sort === "created", role: "menuitemradio", patch: { sort: "created" } },
      { label: t("listView.lastActive"), on: v.sort === "updated", role: "menuitemradio", patch: { sort: "updated" } },
      null,
      { label: t("listView.newestFirst"), on: v.newestFirst, role: "menuitemradio", patch: { newestFirst: true } },
      { label: t("listView.oldestFirst"), on: !v.newestFirst, role: "menuitemradio", patch: { newestFirst: false } },
      ...(hasCustomOrder
        ? [
            null,
            {
              label: t("listView.resetOrder"),
              on: false,
              role: "menuitem" as const,
              run: () => {
                st.set({ activeOrder: [], pinnedOrder: [], sectionOrder: {} });
                close(true);
              },
            },
          ]
        : []),
    ],
    show: [
      { label: t("listView.metadata"), on: v.metadata, role: "menuitemcheckbox", patch: { metadata: !v.metadata } },
      { label: t("listView.nest"), on: v.nest, role: "menuitemcheckbox", patch: { nest: !v.nest } },
    ],
  };
  const move = (e: ReactKeyboardEvent, box: HTMLElement | null) => {
    const all = [...(box?.querySelectorAll<HTMLElement>("[role^=menuitem]") ?? [])];
    const i = all.indexOf(document.activeElement as HTMLElement);
    const go = { ArrowDown: (i + 1) % all.length, ArrowUp: i <= 0 ? all.length - 1 : i - 1, Home: 0, End: all.length - 1 }[e.key];
    if (go === undefined) return false;
    e.preventDefault();
    all[go]?.focus();
    return true;
  };
  const onMenuKey = (e: ReactKeyboardEvent) => {
    if (move(e, menu.current)) return setPane(null);
    const id = (document.activeElement as HTMLElement | null)?.dataset.pane as ViewPane | undefined;
    if (id && (e.key === "ArrowRight" || e.key === "Enter" || e.key === " ")) {
      e.preventDefault();
      setPane({ id, key: true });
    } else if (e.key === "Escape" || e.key === "Tab") {
      e.preventDefault();
      e.stopPropagation();
      close(true);
    }
  };
  const onSubKey = (e: ReactKeyboardEvent) => {
    e.stopPropagation();
    if (move(e, sub.current)) return;
    if (e.key === "ArrowLeft" || e.key === "Escape") {
      e.preventDefault();
      const id = pane?.id;
      setPane(null);
      menu.current?.querySelector<HTMLElement>(`[data-pane=${id}]`)?.focus();
    } else if (e.key === "Tab") {
      e.preventDefault();
      close(true);
    }
  };
  return (
    <>
      <button ref={btn} className={`tb ${open ? "on" : ""}`} title={t("listView.title")} aria-label={t("listView.title")} aria-haspopup="menu" aria-expanded={!!open} onClick={toggle}>
        <Icon name="sort" />
      </button>
      {open && (
        <div className="vmenu" role="menu" aria-label={t("listView.title")} tabIndex={-1} ref={menu} style={{ right: at.x, top: at.y }} onKeyDown={onMenuKey}>
          {panes.map((p) => (
            <button
              key={p.id}
              className={`mi ${pane?.id === p.id ? "open" : ""}`}
              role="menuitem"
              aria-haspopup="menu"
              aria-expanded={pane?.id === p.id}
              tabIndex={-1}
              data-pane={p.id}
              onMouseMove={(e) => document.activeElement !== e.currentTarget && (e.currentTarget.focus(), setPane({ id: p.id, key: false }))}
              onClick={() => setPane({ id: p.id, key: false })}
            >
              <span>{p.label}</span>
              <span className="val">{p.value}</span>
              <Icon name="chevR" className="sm" />
            </button>
          ))}
        </div>
      )}
      {open && pane && (
        <div className="vmenu" role="menu" aria-label={panes.find((p) => p.id === pane.id)!.label} tabIndex={-1} ref={sub} style={{ left: at.sx, top: at.sy }} onKeyDown={onSubKey}>
          {choices[pane.id].map((c, i) =>
            c ? (
              <button
                key={c.label}
                className="mi"
                role={c.role}
                aria-checked={c.role === "menuitem" ? undefined : c.on}
                tabIndex={-1}
                onMouseMove={(e) => e.currentTarget.focus()}
                onClick={() => (c.run ? c.run() : choose(c.patch ?? {}))}
              >
                <span className="ck">{c.on && <Icon name="check" className="sm" />}</span>
                <span>{c.label}</span>
              </button>
            ) : (
              <div key={i} className="msep" role="separator" />
            ),
          )}
        </div>
      )}
    </>
  );
}
