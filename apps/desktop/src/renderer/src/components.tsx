import { SessionStatus, type Session } from "@hermesh/proto/session";
import { codingAgentShort, codingAgentTitle, isActive, isFailed, isQueuePaused, statusTitle } from "@hermesh/core";
import { AgentLogo, AgentTile, grantColor, grantLogo, grantPicture, type GrantLook, type PersonalAgentKind } from "@hermesh/ui";
import { useEffect, useLayoutEffect, useRef, useState, type KeyboardEvent as ReactKeyboardEvent, type ReactNode } from "react";
import { createPortal } from "react-dom";
import { useTranslation } from "react-i18next";
import { Cat } from "./her/Cat";
import { Icon } from "./icons";

/** How long a sheet, the search or a toast takes to go (`.leaving` in app.css), drawn as it was. */
export const LEAVE_MS = 140;

/**
 * `value` while it is there, and its last value for LEAVE_MS more once it goes (`leaving`),
 * for what shows it to fade out instead of vanishing. A new value shows at once.
 */
export function useLeaving<T>(value: T | null | undefined): { shown: T | null; leaving: boolean } {
  const [last, setLast] = useState<T | null>(value ?? null);
  if (value != null && value !== last) setLast(value);
  const leaving = value == null && last !== null;
  useEffect(() => {
    if (!leaving) return;
    const id = setTimeout(() => setLast(null), LEAVE_MS);
    return () => clearTimeout(id);
  }, [leaving]);
  return { shown: value ?? last, leaving };
}

/** The session's state as a small dot: orange waits on you, red failed, green runs. */
export function StatusDot({ s }: { s: Session }) {
  const { t } = useTranslation("common");
  const c =
    s.status === SessionStatus.WAITING_INPUT || isQueuePaused(s) ? "w"
    : isFailed(s) ? "c"
    : s.status === SessionStatus.RUNNING ? "r"
    : isActive(s) ? "p"
    : s.status === SessionStatus.ARCHIVED ? "a"
    : "i";
  const label = isQueuePaused(s)
    ? t("status.queuePaused")
    : isFailed(s) && s.status !== SessionStatus.CRASHED
      ? t("status.failed")
      : statusTitle(s.status);
  return <span className={`sdot ${c}`} role="img" aria-label={label} />;
}

/** A grant's picture or app logo, when it has one (null: draw its initial). Her's own grant has her cat until the owner picks another. */
export function grantFace(c: GrantLook & { herMachineId?: string }, size: number): ReactNode {
  const pic = grantPicture(c);
  if (pic) return <img className="gpic" src={pic} alt="" style={{ width: size, height: size, borderRadius: size * 0.28 }} />;
  if (c.herMachineId && !c.icon) return <span className="gcat" style={{ width: size, height: size }} aria-hidden="true"><Cat small={size <= 28} /></span>;
  const logo = grantLogo(c);
  return logo ? <AgentTile agent={logo} size={size} /> : null;
}

export function GrantAvatar({ c, size = "" }: { c: GrantLook & { herMachineId?: string }; size?: "" | "md" | "lg" | "xl" | "sm" }) {
  const style = size === "sm" ? { width: 16, height: 16, fontSize: 9 } : undefined;
  const face = grantFace(c, { sm: 16, md: 28, lg: 40, xl: 52, "": 22 }[size]);
  if (face) return face;
  return (
    <span className={`av ${size === "sm" ? "" : size}`} style={{ background: grantColor(c.label), ...style }} aria-hidden="true">
      {c.label.slice(0, 1).toUpperCase()}
    </span>
  );
}

/**
 * Small 16px face for an agent sender (Her, a connected grant, or a shared/disconnected external agent):
 * uses the grant's icon when present, Her's cat for Her, else a neutral robot icon rather than a localized initial.
 */
export function AgentSenderAvatar({ client, isHer }: { client?: GrantLook & { herMachineId?: string }; isHer?: boolean }) {
  if (client) return <GrantAvatar c={client} size="sm" />;
  if (isHer) return <GrantAvatar c={{ label: "Her", herMachineId: "her" }} size="sm" />;
  return (
    <span className="u-agent-ic" aria-hidden="true">
      <Icon name="robot" />
    </span>
  );
}

/**
 * A code compared with what the other side shows, as on the signer's panel:
 * a tile per group on a pale aurora block, what it is under its left end and
 * what to do under its right end.
 */
export function CodeTiles({ code, label: given, hint }: { code: string; label?: string; hint: string }) {
  const { t } = useTranslation("common");
  const label = given ?? t("codeTiles.label");
  return (
    <div className="ctiles" role="group" aria-label={label} data-code={code}>
      <div className="ctiles-row">
        {code.split("-").map((g, i) => (
          <span key={i}>{g}</span>
        ))}
      </div>
      <div className="ctiles-cap">
        <span>{label}</span>
        <b>{hint}</b>
      </div>
    </div>
  );
}

/** A personal agent kind's icon: its app's, its initial where it has none yet, or for Other Agent a plain tile. */
export function PersonalAgentIcon({ kind, size }: { kind: PersonalAgentKind; size: number }) {
  if (kind.logo) return <AgentTile agent={kind.logo} size={size} />;
  if (kind.id !== "other") {
    return (
      <span className="pa-icon letter" style={{ width: size, height: size }} aria-hidden="true">
        <i style={{ background: kind.color, fontSize: size * 0.42 }}>{kind.name.slice(0, 1)}</i>
      </span>
    );
  }
  return (
    <span className="pa-icon other" style={{ width: size, height: size }} aria-hidden="true">
      <i>
        <Icon name="terminal" />
      </i>
    </span>
  );
}

/** A coding agent: its logo and (short or full) name. */
export function AgentName({ agent, full }: { agent: string; full?: boolean }) {
  return (
    <span className="agc">
      <AgentLogo agent={agent} size={15} />
      {full ? codingAgentTitle(agent) : codingAgentShort(agent)}
    </span>
  );
}

export type MenuEntry = {
  id: string;
  label: string;
  icon?: string;
  hint?: string;
  disabled?: boolean;
  danger?: boolean;
  title?: string;
  run?: () => void;
  submenu?: (MenuEntry | null)[];
};

/** A menu's groups with `sep` between them; a group with nothing in it leaves no line. */
export function menuGroups<T>(groups: (T | null | undefined | false)[][], sep: T): T[] {
  return groups.map((g) => g.filter((it): it is T => !!it)).filter((g) => g.length > 0).flatMap((g, i) => (i ? [sep, ...g] : g));
}

/**
 * A menu drawn over the page (opaque), under the element it opened from and
 * aligned to its left or right edge (above it when there is no room below).
 * Arrows move, Esc or a press outside closes; opened by the keyboard, its first
 * item has the focus. Items with `submenu` open a second pane beside the menu
 * on hover, click, ArrowRight or Enter.
 */
export function PopMenu({
  label,
  items,
  anchor,
  keyboard,
  align = "left",
  onClose,
}: {
  label: string;
  items: (MenuEntry | null)[];
  anchor: HTMLElement;
  keyboard: boolean;
  align?: "left" | "right";
  onClose: () => void;
}) {
  const ref = useRef<HTMLDivElement>(null);
  const subRef = useRef<HTMLDivElement>(null);
  const [pos, setPos] = useState({ left: -9999, top: 0 });
  const [sub, setSub] = useState<{ id: string; key: boolean } | null>(null);
  const [subPos, setSubPos] = useState({ left: -9999, top: 0 });
  const activeSubEntry = sub ? items.find((it): it is MenuEntry => Boolean(it && it.id === sub.id && it.submenu?.length && !it.disabled)) : undefined;

  useLayoutEffect(() => {
    const el = ref.current!;
    const r = anchor.getBoundingClientRect();
    const top = r.bottom + 4 + el.offsetHeight > innerHeight - 8 ? r.top - 4 - el.offsetHeight : r.bottom + 4;
    const rawLeft = align === "right" ? r.right - el.offsetWidth : r.left;
    setPos({ left: Math.max(8, Math.min(rawLeft, innerWidth - 8 - el.offsetWidth)), top });
    (keyboard ? el.querySelector<HTMLElement>("[role=menuitem]:not(:disabled)") : el)?.focus();
  }, [anchor, keyboard, align]);

  useLayoutEffect(() => {
    if (!activeSubEntry || !ref.current || !subRef.current) return;
    const m = ref.current.getBoundingClientRect();
    const trigger = ref.current.querySelector<HTMLElement>(`[data-sub-id="${CSS.escape(activeSubEntry.id)}"]`);
    if (!trigger) return;
    const r = trigger.getBoundingClientRect();
    const sw = subRef.current.offsetWidth;
    const sh = subRef.current.offsetHeight;
    const left = m.right + sw + 8 > innerWidth ? Math.max(8, m.left - sw - 2) : m.right + 2;
    const top = Math.max(8, Math.min(r.top - 5, innerHeight - 8 - sh));
    setSubPos({ left, top });
    if (sub?.key) {
      subRef.current.querySelector<HTMLElement>("[role=menuitem]:not(:disabled)")?.focus();
    }
  }, [activeSubEntry, sub]);

  useEffect(() => {
    // Its own anchor toggles it (on click), so a press there isn't outside.
    const outside = (e: MouseEvent) =>
      !ref.current?.contains(e.target as Node) &&
      !subRef.current?.contains(e.target as Node) &&
      !anchor.contains(e.target as Node) &&
      onClose();
    document.addEventListener("mousedown", outside);
    window.addEventListener("blur", onClose);
    return () => {
      document.removeEventListener("mousedown", outside);
      window.removeEventListener("blur", onClose);
    };
  }, [anchor, onClose]);

  const moveFocus = (e: ReactKeyboardEvent, box: HTMLElement | null) => {
    const all = [...(box?.querySelectorAll<HTMLElement>("[role=menuitem]:not(:disabled)") ?? [])];
    if (all.length === 0) return false;
    const i = all.indexOf(document.activeElement as HTMLElement);
    const go = { ArrowDown: (i + 1) % all.length, ArrowUp: i <= 0 ? all.length - 1 : i - 1, Home: 0, End: all.length - 1 }[e.key];
    if (go === undefined) return false;
    e.preventDefault();
    all[go]?.focus();
    return true;
  };

  const onKeyDown = (e: ReactKeyboardEvent) => {
    e.stopPropagation();
    if (moveFocus(e, ref.current)) {
      setSub(null);
      return;
    }
    const subId = (document.activeElement as HTMLElement | null)?.dataset.subId;
    if (subId && (e.key === "ArrowRight" || e.key === "Enter" || e.key === " ")) {
      e.preventDefault();
      setSub({ id: subId, key: true });
      return;
    }
    if (e.key === "Escape" || e.key === "Tab") {
      e.preventDefault();
      onClose();
      anchor.focus();
    }
  };

  const onSubKeyDown = (e: ReactKeyboardEvent) => {
    e.stopPropagation();
    if (moveFocus(e, subRef.current)) return;
    if (e.key === "ArrowLeft" || e.key === "Escape") {
      e.preventDefault();
      const id = activeSubEntry?.id;
      setSub(null);
      if (id) ref.current?.querySelector<HTMLElement>(`[data-sub-id="${CSS.escape(id)}"]`)?.focus();
    } else if (e.key === "Tab") {
      e.preventDefault();
      onClose();
      anchor.focus();
    }
  };

  const stop = (e: { stopPropagation: () => void }) => e.stopPropagation();

  return createPortal(
    <>
      <div
        className="vmenu"
        role="menu"
        aria-label={label}
        tabIndex={-1}
        ref={ref}
        style={pos}
        onClick={stop}
        onDoubleClick={stop}
        onContextMenu={stop}
        onKeyDown={onKeyDown}
      >
        {items.map((it, idx) =>
          it ? (
            <button
              key={it.id}
              className={`mi ${it.danger ? "danger" : ""} ${activeSubEntry?.id === it.id ? "open" : ""}`}
              role="menuitem"
              aria-haspopup={it.submenu ? "menu" : undefined}
              aria-expanded={it.submenu ? activeSubEntry?.id === it.id : undefined}
              data-sub-id={it.submenu && !it.disabled ? it.id : undefined}
              tabIndex={-1}
              disabled={it.disabled}
              title={it.title}
              onMouseMove={(e) => {
                if (document.activeElement !== e.currentTarget) e.currentTarget.focus();
                if (it.submenu && !it.disabled) {
                  if (sub?.id !== it.id) setSub({ id: it.id, key: false });
                } else if (sub) {
                  setSub(null);
                }
              }}
              onClick={() => {
                if (it.submenu) {
                  if (!it.disabled) setSub({ id: it.id, key: false });
                  return;
                }
                onClose();
                it.run?.();
              }}
            >
              {it.icon && <Icon name={it.icon} />}
              <span>{it.label}</span>
              {(it.hint || it.submenu) && <span className="val">{it.hint ?? ""}</span>}
              {it.submenu && <Icon name="chevR" className="sm" />}
            </button>
          ) : (
            <div key={`sep-${idx}`} className="msep" role="separator" />
          ),
        )}
      </div>
      {activeSubEntry?.submenu && (
        <div
          className="vmenu"
          role="menu"
          aria-label={activeSubEntry.label}
          tabIndex={-1}
          ref={subRef}
          style={subPos}
          onClick={stop}
          onDoubleClick={stop}
          onContextMenu={stop}
          onKeyDown={onSubKeyDown}
        >
          {activeSubEntry.submenu.map((subIt, idx) =>
            subIt ? (
              <button
                key={subIt.id}
                className={`mi ${subIt.danger ? "danger" : ""}`}
                role="menuitem"
                tabIndex={-1}
                disabled={subIt.disabled}
                title={subIt.title}
                onMouseMove={(e) => e.currentTarget.focus()}
                onClick={() => {
                  onClose();
                  subIt.run?.();
                }}
              >
                {subIt.icon && <Icon name={subIt.icon} />}
                <span>{subIt.label}</span>
                {subIt.hint && <span className="val">{subIt.hint}</span>}
              </button>
            ) : (
              <div key={`sub-sep-${idx}`} className="msep" role="separator" />
            ),
          )}
        </div>
      )}
    </>,
    document.body,
  );
}

