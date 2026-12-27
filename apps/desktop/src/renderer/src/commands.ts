import { useEffect, useRef } from "react";
import { SessionStatus, type Session } from "@hermesh/proto/session";
import { displayTitle, isActive, isInterruptible, needsAttention, pendingQuestion } from "@hermesh/core";
import type { Command, MenuState } from "../../shared/bridge";
import { i18n } from "../../shared/i18n";
import { local } from "./api";
import { layoutOf, setCard, setSidebar } from "./layout";
import { copySessionId, focusAnswer, interrupt } from "./session/actions";
import { frontRequest } from "./RequestCards";
import { panelOf } from "./session/files/panel";
import { archive, canArchive, grantLabel, listSections, unarchive } from "./Sidebar";
import { panesOf } from "./split/model";
import { showsPanes, useStore, type Store } from "./store";

// The app menu's and the menu bar's commands (main/menu.ts, main/tray.ts,
// notifications), and what the menus need to know about the window.
// searchGrant: and searchMachine: are MainWindow's.
export function useCommands() {
  const st = useStore();
  const latest = useRef(st);
  latest.current = st;
  useEffect(() => window.hermesh?.onCommand((c) => run(latest.current, c)), []);

  const s = selected(st);
  const state: MenuState = {
    main: true,
    her: st.selection.kind === "her",
    session: s
      ? {
          interruptible: isInterruptible(s),
          answerable: pendingQuestion(s) !== undefined,
          archivable: canArchive(st, s),
          archived: s.status === SessionStatus.ARCHIVED,
          inspector: layoutOf(st).card !== "hidden" && !st.background,
          grant: s.createdBy,
          grantLabel: grantLabel(st, s),
          project: s.projectId,
        }
      : null,
    sidebar: layoutOf(st).sidebar !== "hidden",
    panes: showsPanes(st.selection) ? panesOf(st.split).length : 1,
    undo: st.toast?.undo !== undefined,
  };
  const key = JSON.stringify(state);
  useEffect(() => window.hermesh?.setMenuState(JSON.parse(key)), [key]);
  useEffect(() => () => window.hermesh?.setMenuState({ main: false, her: false, session: null, sidebar: true, panes: 1, undo: false }), []);
}

/** The session the window shows. */
function selected(st: Store): Session | undefined {
  const sel = st.selection;
  return sel.kind === "session" ? st.sessions.find((s) => s.sessionId === sel.id) : undefined;
}

function run(st: Store & { cardFloats?: boolean }, c: Command) {
  const s = selected(st);
  switch (c) {
    case "overview":
      return st.set({ selection: { kind: "overview" } });
    case "newSession":
      return st.set({ selection: { kind: "newSession" } });
    case "search":
    case "find":
      return st.set({ searching: true });
    case "nextAttention":
      return next(st, needsAttention);
    case "nextActive":
      return next(st, isActive);
    case "toggleInspector":
      // Not while the side panel is open: the info card cannot show beside it, but for a split pane's, over the pane.
      return s && (st.cardFloats || !panelOf(s.sessionId).open) && setCard(st, layoutOf(st).card === "hidden" || (st.background && !st.cardFloats));
    case "toggleSidebar":
      return setSidebar(st, layoutOf(st).sidebar === "hidden");
    case "newGrant":
    case "addMachine":
    case "addProject":
    case "enterCode":
      return st.set({ sheet: { kind: c } });
    case "answer":
      if (!s || !pendingQuestion(s)) return;
      return setTimeout(focusAnswer);
    case "interrupt":
      return s && isInterruptible(s) && interrupt(st, s);
    case "archive":
      return s && canArchive(st, s) && archive(st, s);
    case "unarchive":
      return s?.status === SessionStatus.ARCHIVED && unarchive(st, s, i18n.t("common:sidebar.unarchived", { title: displayTitle(s) }));
    case "copySessionId":
      return s && copySessionId(st, s);
    case "copyDiagnostics":
      // What to send us with a report (Help).
      return void st.run(async () => {
        const { text } = await local.getDiagnostics({});
        await navigator.clipboard.writeText(text);
      }, i18n.t("settings:machines.diagnosticsCopied"));
    case "undo":
      return undo(st);
    case "closePane":
      return st.closePane(st.split.focus);
    case "upgrade":
      return st.status?.machineOnly && st.set({ upgrading: true });
  }
  const [verb, arg] = [c.slice(0, c.indexOf(":")), c.slice(c.indexOf(":") + 1)];
  switch (verb) {
    case "open":
      return open(st, arg);
    case "pairing":
      return frontRequest(st, arg);
    case "her":
      // A notification's: the Her entry, in its environment.
      return st.set({ selection: { kind: "her", machine: arg } });
    case "share":
      // A notification's: a request to observe the session, in its share panel.
      return openSharePanel(st, arg);
    case "publish":
      // A notification's: someone asks to see a session shared on the web.
      return openPublishPanel(st, arg);
    case "shareInvite": {
      // A notification's: an email invite, to accept as its link.
      const v = st.sharing?.invitesForMe.find((x) => x.offerId === arg);
      return v && st.set({ sheet: { kind: "shareAccept", url: v.link } });
    }
  }
}

/** The session after the selected one (from the top) that matches, in the sidebar's order. */
function next(st: Store, matches: (s: Session) => boolean) {
  const list = listSections(st, new Date())
    .flatMap((x) => x.sessions)
    .filter(matches);
  if (!list.length) return;
  const i = list.findIndex((s) => s.sessionId === selected(st)?.sessionId);
  st.select(list[(i + 1) % list.length].sessionId);
}

/** A session from a notification or the menu bar. One newer than the list is fetched first (the window would go back to the overview otherwise). */
async function open(st: Store, id: string) {
  const s = st.sessions.find((x) => x.sessionId === id);
  if (!s) await st.refresh();
  else if (s.status === SessionStatus.ARCHIVED && !st.archived) st.set({ archived: true });
  st.select(id);
}

/** ⌘Z: the text field's own undo while typing, otherwise what the toast offers to undo. */
function undo(st: Store) {
  const el = document.activeElement;
  if (el instanceof HTMLInputElement || el instanceof HTMLTextAreaElement || (el instanceof HTMLElement && el.isContentEditable)) {
    document.execCommand("undo");
    return;
  }
  const t = st.toast;
  if (!t?.undo) return;
  st.set({ toast: null });
  t.undo();
}

/** A session's web page: its panel, over the session (docs/session-web-share.md §5.4). */
export function openPublishPanel(st: Store, sessionId: string) {
  const s = st.sessions.find((x) => x.sessionId === sessionId);
  st.set({ selection: { kind: "session", id: sessionId }, sheet: { kind: "publish", sessionId, title: s ? displayTitle(s) : "" } });
}

/** A session's share panel, over the session (docs/collaboration.md §3.1). */
export function openSharePanel(st: Store, sessionId: string) {
  const s = st.sessions.find((x) => x.sessionId === sessionId);
  const r = st.sharing?.requests.find((x) => x.sessionId === sessionId);
  const machineId = s?.machineId ?? r?.machineId;
  if (!machineId) return;
  st.set({ selection: { kind: "session", id: sessionId }, sheet: { kind: "share", machineId, sessionId, title: s ? displayTitle(s) : sessionId } });
}
