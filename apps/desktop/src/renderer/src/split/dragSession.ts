import type { PointerEvent as ReactPointerEvent } from "react";
import type { Session } from "@hermesh/proto/session";
import { displayTitle, isHerConversation, SCRATCH_PROJECT } from "@hermesh/core";
import { i18n } from "../../../shared/i18n";
import type { SessionDrag } from "../../../shared/bridge";
import { sharedSession } from "../share/model";
import { showsPanes, type Store } from "../store";
import { aimAt, inWindow, type Aim, type Places, type SessionDrop } from "./dropTarget";
import { dropRefusal, maxPanes, type Rect, type Refusal } from "./model";

type StoreRef = { readonly current: Store };

const rectOf = (el: Element): Rect => {
  const { x, y, width, height } = el.getBoundingClientRect();
  return { x, y, width, height };
};
const windowSize = () => ({ width: innerWidth, height: innerHeight });

/** The pointer is over the sidebar, docked or shown over the session area. */
export function overSidebar(x: number, y: number): boolean {
  return inWindow(windowSize(), x, y) && x < (document.querySelector(".mainwrap .side")?.getBoundingClientRect().right ?? 0);
}

function places(st: Store): Places {
  const content = document.querySelector(".mainwrap .content");
  const area = content ? rectOf(content) : { x: 0, y: 0, width: 0, height: 0 };
  if (!showsPanes(st.selection)) return { window: windowSize(), page: area, area, panes: [] };
  const panes = [...document.querySelectorAll<HTMLElement>(".split > [data-pane-id]:not(.away)")];
  return {
    window: windowSize(),
    page: null,
    area: panes[0] ? rectOf(panes[0].parentElement!) : area,
    panes: panes.map((el) => ({ id: el.dataset.paneId!, rect: rectOf(el) })),
  };
}

const refusalText = (r: Exclude<Refusal, "same">) => i18n.t(`common:sessionDrag.${r}`, { max: maxPanes });

/** The reason under the ghost, all of it readable near the window's right and lower edges. */
function keepInWindow(badge: HTMLElement) {
  badge.style.left = badge.style.top = badge.style.bottom = "";
  if (badge.style.display === "none") return;
  const r = badge.getBoundingClientRect();
  const beyond = r.right - (innerWidth - 8);
  if (beyond > 0) badge.style.left = `${badge.offsetLeft - beyond}px`;
  if (r.bottom > innerHeight - 8) {
    badge.style.top = "auto";
    badge.style.bottom = "calc(100% + 6px)";
  }
}

/** Whether a session can open right of the current pane; when not, why, if there is something to say. */
export function openBeside(st: Store, sessionId: string): { can: boolean; why?: string } {
  const no = dropRefusal(st.split, sessionId, st.split.focus, "right", windowSize());
  return { can: !no, why: no && no !== "same" ? refusalText(no) : undefined };
}

/** What the picture outside the window shows: what is known of the session without opening it. */
function pictureOf(st: Store, s: Session): Omit<SessionDrag, "out"> {
  const machine = st.machines.find((m) => m.machineId === s.machineId)?.machineName ?? (sharedSession(st.sharing, s.sessionId)?.machineName || s.machineId);
  const project = s.projectId === SCRATCH_PROJECT ? i18n.t("thread:launch.scratch") : s.projectId;
  const latest = s.progress?.lastMessageExcerpt.replace(/\s+/g, " ").trim().slice(0, 240);
  return {
    sessionId: s.sessionId,
    title: displayTitle(s),
    agent: s.agent,
    where: isHerConversation(s) ? machine : `${machine} · ${project}`,
    lines: latest ? [{ own: false, text: latest }] : [],
  };
}

/**
 * A session's drag while it is over the session area or outside the window, for the sidebar's rows and the panes'
 * titles alike: marks where it would go, and drops it there. The caller has the ghost (which it moves) and the drag.
 */
export function sessionDrag(store: StoreRef, s: Session, ghost: HTMLElement, badge: HTMLElement) {
  const picture = pictureOf(store.current, s);
  let out = false;
  let resting = true;
  let drop: SessionDrop | null = null;
  let mark: HTMLElement | null = null;
  window.hermesh?.dragSession({ ...picture, out });

  const show = (aim: Aim | null) => {
    drop = aim?.drop ?? null;
    const outside = drop?.kind === "window";
    if (outside !== out) {
      out = outside;
      window.hermesh?.dragSession({ ...picture, out });
    }
    // Outside, the picture of the window is what follows the pointer.
    ghost.style.display = out ? "none" : "";
    badge.className = "drag-badge why";
    badge.textContent = aim?.refused ? refusalText(aim.refused) : "";
    badge.style.display = aim?.refused ? "" : "none";
    if (!aim?.area || !aim.label) {
      mark?.remove();
      mark = null;
      return;
    }
    if (!mark) {
      mark = document.createElement("div");
      mark.className = "drop-area";
      mark.appendChild(document.createElement("span"));
      document.body.appendChild(mark);
    }
    mark.firstElementChild!.textContent = i18n.t(`common:sessionDrag.${aim.label}`);
    mark.style.left = `${aim.area.x}px`;
    mark.style.top = `${aim.area.y}px`;
    mark.style.width = `${aim.area.width}px`;
    mark.style.height = `${aim.area.height}px`;
  };

  return {
    over(x: number, y: number) {
      resting = false;
      show(aimAt(x, y, store.current.split, s.sessionId, places(store.current)));
      keepInWindow(badge);
    },
    /** Over the sidebar: nothing of this is marked, and the badge is the list's. */
    rest() {
      if (resting) return;
      resting = true;
      show(null);
      keepInWindow(badge);
    },
    drop() {
      if (drop?.kind === "window") window.hermesh?.openSessionWindow(s.sessionId, true);
      else if (drop?.kind === "open") store.current.select(s.sessionId);
      else if (drop) store.current.dropInPane(s.sessionId, drop.paneId, drop.side);
    },
    /** The drag is over, dropped or not. */
    end() {
      mark?.remove();
      mark = null;
      window.hermesh?.dragSession(null);
    },
  };
}

/** The click that ends a drag is not one on what is under the pointer. */
export function swallowClick() {
  const swallow = (e: MouseEvent) => {
    e.stopPropagation();
    e.preventDefault();
  };
  window.addEventListener("click", swallow, true);
  setTimeout(() => window.removeEventListener("click", swallow, true), 0);
}

/** Moves the window by the title: not of its drag region, since a double-click renames the session. */
export function moveByTitle(e: ReactPointerEvent<HTMLElement>): void {
  if (e.button !== 0 || (e.target as Element).closest("button, input")) return;
  const [startX, startY] = [e.clientX, e.clientY];
  let moving = false;
  const onMove = (ev: PointerEvent) => {
    if (moving || Math.hypot(ev.clientX - startX, ev.clientY - startY) < 4) return;
    moving = true;
    window.hermesh?.moveWindow(true);
  };
  const end = () => {
    window.removeEventListener("pointermove", onMove);
    window.removeEventListener("pointerup", end);
    window.removeEventListener("pointercancel", end);
    window.removeEventListener("blur", end);
    if (moving) window.hermesh?.moveWindow(false);
  };
  window.addEventListener("pointermove", onMove);
  window.addEventListener("pointerup", end);
  window.addEventListener("pointercancel", end);
  window.addEventListener("blur", end);
}

/** Starts dragging a session from a pane's title: to another side, another pane, or outside the window. */
export function dragSessionTitle(e: ReactPointerEvent<HTMLElement>, store: StoreRef, sessionId: string): void {
  if (e.button !== 0 || (e.target as Element).closest("button, input")) return;
  const s = store.current.sessions.find((x) => x.sessionId === sessionId) ?? sharedSession(store.current.sharing, sessionId)?.session;
  if (!s) return;
  const [startX, startY] = [e.clientX, e.clientY];
  let ghost: HTMLElement | null = null;
  let drag: ReturnType<typeof sessionDrag> | null = null;

  const onMove = (ev: PointerEvent) => {
    if (!ghost || !drag) {
      if (Math.hypot(ev.clientX - startX, ev.clientY - startY) < 5) return;
      ghost = document.createElement("div");
      ghost.className = "srow drag-ghost of-title";
      const title = document.createElement("span");
      title.className = "stitle";
      title.textContent = displayTitle(s);
      const badge = document.createElement("div");
      ghost.append(title, badge);
      document.body.appendChild(ghost);
      document.body.classList.add("is-dragging");
      drag = sessionDrag(store, s, ghost, badge);
    }
    ghost.style.left = `${ev.clientX - 30}px`;
    ghost.style.top = `${ev.clientY - 15}px`;
    if (overSidebar(ev.clientX, ev.clientY)) drag.rest();
    else drag.over(ev.clientX, ev.clientY);
  };
  const cancel = () => {
    window.removeEventListener("pointermove", onMove);
    window.removeEventListener("pointerup", finish);
    window.removeEventListener("pointercancel", cancel);
    window.removeEventListener("blur", cancel);
    window.removeEventListener("keydown", onKeyDown, true);
    if (!drag) return;
    document.body.classList.remove("is-dragging");
    ghost?.remove();
    drag.end();
  };
  const finish = () => {
    if (drag) {
      drag.drop();
      swallowClick();
    }
    cancel();
  };
  const onKeyDown = (ke: KeyboardEvent) => {
    if (ke.key !== "Escape" || !drag) return;
    ke.preventDefault();
    ke.stopPropagation();
    cancel();
  };
  window.addEventListener("pointermove", onMove);
  window.addEventListener("pointerup", finish);
  window.addEventListener("pointercancel", cancel);
  window.addEventListener("blur", cancel);
  window.addEventListener("keydown", onKeyDown, true);
}
