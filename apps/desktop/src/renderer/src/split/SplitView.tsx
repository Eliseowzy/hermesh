import { lazy, memo, Suspense, useEffect, useLayoutEffect, useMemo, useRef, useState, type CSSProperties, type KeyboardEvent as ReactKeyboardEvent, type PointerEvent as ReactPointerEvent, type SyntheticEvent } from "react";
import { flushSync } from "react-dom";
import { useTranslation } from "react-i18next";
import { isHerConversation } from "@hermesh/core";
import { SessionPage } from "../SessionPage";
import { useStore } from "../store";
import { useReportSeen } from "../useReportSeen";
import { isSplit, paneMinHeight, paneMinWidth, paneRects, panesOf, resizeSplit, type Pane, type Rect, type Split } from "./model";
import { narrowPane, PaneProvider, roomyPane, sessionIn, setPaneUI, usePaneStore, type PaneInfo } from "./pane";
import { moveDivider } from "./room";
import type { SideNow } from "./useSide";

const HerConversationPage = lazy(() => import("../her/HerPage").then((m) => ({ default: m.HerConversationPage })));

const px = (r: Partial<Rect>): CSSProperties => ({
  left: `${r.x}px`,
  top: `${r.y}px`,
  ...(r.width !== undefined && { width: `${r.width}px` }),
  ...(r.height !== undefined && { height: `${r.height}px` }),
});
const whole: CSSProperties = { left: 0, top: 0, width: "100%", height: "100%" };

/** A line between two columns (col null) or two rows of a column: before the i-th of `sizes`. */
type Divider = { key: string; col: number | null; i: number; sizes: number[]; style: CSSProperties };

function dividersOf(s: Split, rects: ReadonlyMap<string, Rect>): Divider[] {
  const at = (p: Pane) => rects.get(p.id)!;
  const widths = s.cols.map((c) => at(c.rows[0]!).width);
  return s.cols.flatMap((c, col) => [
    ...(col > 0 ? [{ key: `c${col}`, col: null, i: col, sizes: widths, style: { ...px({ x: at(c.rows[0]!).x - 3, y: 0 }), height: "100%" } }] : []),
    ...c.rows.slice(1).map((p, j) => {
      const r = at(p);
      return { key: `r${col}.${j + 1}`, col, i: j + 1, sizes: c.rows.map((x) => at(x).height), style: px({ x: r.x, y: r.y - 3, width: r.width }) };
    }),
  ]);
}

/**
 * The session area: one pane, or several beside and under each other, and at their right the panel of one of them
 * (useSide.ts). The panes are one flat list, placed by the split: one that moves, or is the last left, is the same
 * page still, its scroll and what it plays with it.
 */
export function SplitView({ side }: { side: SideNow }) {
  const st = useStore();
  const { split } = st;
  const many = isSplit(split);
  const [slot, setSlot] = useState<HTMLElement | null>(null);
  const area = useRef<HTMLDivElement>(null);
  const [size, setSize] = useState<{ width: number; height: number } | null>(null);
  useLayoutEffect(() => {
    const el = area.current!;
    const measure = () => {
      const [width, height] = [el.clientWidth, el.clientHeight];
      // Hidden behind something enlarged, it keeps the size it had.
      if (width > 0 && height > 0) setSize((old) => (old?.width === width && old.height === height ? old : { width, height }));
    };
    measure();
    // Before it is painted, or the panes trail the window's edge by a frame.
    const ro = new ResizeObserver(() => flushSync(measure));
    ro.observe(el);
    return () => ro.disconnect();
  }, []);

  const rects = useMemo(() => (many && size ? paneRects(split, size.width, size.height) : null), [many, split, size]);
  const solo = many && side.solo;
  const covered = many && side.max;
  // The panes put away stay as they were, and lay nothing out again when they are back.
  const before = useRef<ReadonlyMap<string, Rect> | null>(null);
  if (rects && !solo) before.current = rects;
  const dividers = rects && !solo && !covered ? dividersOf(split, rects) : [];

  // The panes glide to their places when there is one more or less, or one moves; never while dragging or with the window.
  const gliding = useRef<ReturnType<typeof setTimeout>>(undefined);
  const glide = () => {
    area.current?.classList.add("gliding");
    clearTimeout(gliding.current);
    gliding.current = setTimeout(() => area.current?.classList.remove("gliding"), 320);
  };
  useEffect(() => () => clearTimeout(gliding.current), []);
  const structure = JSON.stringify([split.cols.map((c) => c.rows.map((p) => p.id)), solo && side.pane]);
  const latest = useRef(split);
  latest.current = split;
  const known = useRef<Set<string> | null>(null);
  useLayoutEffect(() => {
    const was = known.current;
    known.current = new Set(panesOf(latest.current).map((p) => p.id));
    if (!was) return;
    glide();
    if (matchMedia("(prefers-reduced-motion: reduce)").matches) return;
    for (const el of area.current!.querySelectorAll<HTMLElement>(":scope > .pane"))
      if (!was.has(el.dataset.paneId!)) el.animate([{ opacity: 0, transform: "scale(.985)" }, { opacity: 1, transform: "none" }], { duration: 260, easing: "cubic-bezier(.2,0,0,1)" });
  }, [structure]);

  // The keyboard goes with the current pane: not left in another one's field.
  useLayoutEffect(() => {
    const el = document.activeElement;
    const pane = el?.closest<HTMLElement>(".pane");
    if (pane && pane.dataset.paneId !== split.focus) (el as HTMLElement).blur();
  }, [split.focus]);

  const place = (s: Split) => {
    if (!size) return;
    const now = paneRects(s, size.width, size.height);
    const styles = new Map(dividersOf(s, now).map((d) => [d.key, d.style]));
    for (const el of area.current!.querySelectorAll<HTMLElement>(":scope > .pane")) Object.assign(el.style, px(now.get(el.dataset.paneId!)!));
    for (const el of area.current!.querySelectorAll<HTMLElement>(":scope > .split-grip")) Object.assign(el.style, styles.get(el.dataset.divider!));
  };

  const panes = panesOf(split);
  const lastCol = split.cols.length - 1;
  const spots = new Map(
    split.cols.flatMap((c, i) =>
      c.rows.map((p, j) => [p.id, [i === 0 && j === 0 && "corner", j === 0 && "top", i === lastCol && !side.owner && "right", i === lastCol && j === c.rows.length - 1 && "last"].filter(Boolean).join(" ")] as const),
    ),
  );
  const alone = side.owner ? "corner top last" : "corner top right last";
  return (
    <div className="splitwrap" ref={setSlot}>
      <div
        ref={area}
        className={`split ${many ? "many" : ""} ${covered ? "covered" : ""}`}
        data-testid="split"
        style={covered && size ? { width: size.width, height: size.height } : undefined}
      >
        {/* By id, not by place: a page moved in the document loses its scroll. */}
        {[...panes].sort((a, b) => (a.id < b.id ? -1 : 1)).map((p) => {
          const shown = !solo || p.id === side.pane;
          const r = many ? (solo ? undefined : rects?.get(p.id)) : undefined;
          const width = shown && r ? r.width : (size?.width ?? Infinity);
          return (
            <PaneFrame
              key={p.id}
              pane={p}
              split={many}
              active={p.id === split.focus}
              away={!shown}
              hidden={covered}
              narrow={many && width < narrowPane}
              roomy={!many || width >= roomyPane}
              spot={shown && solo ? alone : solo ? "" : spots.get(p.id)!}
              style={r ? px(r) : !shown && before.current?.has(p.id) ? px(before.current.get(p.id)!) : whole}
              side={many && side.owner && side.owner.session === sessionIn(p.show) ? side.owner.kind : null}
              room={side.room}
              slot={slot}
            />
          );
        })}
        {dividers.map((d) => (
          <Grip
            key={d.key}
            divider={d}
            live={(sizes) => place(resizeSplit(split, d.col, sizes))}
            onSizes={(sizes) => st.setSplit((s) => resizeSplit(s, d.col, sizes))}
            onEven={() => (glide(), st.setSplit((s) => resizeSplit(s, d.col)))}
          />
        ))}
      </div>
    </div>
  );
}

type FrameProps = Omit<PaneInfo, "id" | "root"> & { pane: Pane; hidden: boolean; spot: string; style: CSSProperties };

function PaneFrame({ pane, split, active, away, hidden, narrow, roomy, spot, style, side, room, slot }: FrameProps) {
  const st = useStore();
  const root = useRef<HTMLDivElement>(null);
  const info = useMemo<PaneInfo>(() => ({ id: pane.id, active, split, away: away || hidden, narrow, roomy, root, side, room, slot }), [pane.id, active, split, away, hidden, narrow, roomy, side, room, slot]);
  // What is in it only: React also hands on what happens in its panel beside the panes and in its dialogs.
  const focus = (e: SyntheticEvent<HTMLElement>) => {
    const el = e.target as Element;
    if (split && !active && e.currentTarget.contains(el) && !el.closest("[data-close-pane]")) st.focusPane(pane.id);
  };
  return (
    <div
      ref={root}
      className={`pane ${split && active ? "focus" : ""} ${away ? "away" : ""} ${narrow ? "narrow" : ""} ${roomy ? "" : "tight"} ${spot}`}
      data-pane-id={pane.id}
      style={style}
      inert={away}
      onPointerDownCapture={focus}
      onFocusCapture={focus}
    >
      <PanePage pane={pane} info={info} />
    </div>
  );
}

/** What a pane shows: Her's page for a conversation with her (docs/her-conversations.md §3.2), a session's, or a new session's. */
const PanePage = memo(function PanePage({ pane, info }: { pane: Pane; info: PaneInfo }) {
  const st = useStore();
  const store = usePaneStore(st, pane, info.split);
  const id = sessionIn(pane.show);
  const session = id ? st.sessions.find((x) => x.sessionId === id) : undefined;
  // Each session in view is seen, not only the current pane's.
  useReportSeen(st.sessionsLoaded && st.foreground && !info.away ? session : undefined);
  // Its card and the task shown do not wait for it to come back; that its background tasks were open does.
  useEffect(() => () => void (id && setPaneUI(id, { peek: null, bgTask: null })), [id]);
  return (
    <PaneProvider info={info} store={store}>
      {session && isHerConversation(session) && !st.status?.machineOnly ? (
        <Suspense fallback={<div className="ctool drag" />}>
          <HerConversationPage session={session} />
        </Suspense>
      ) : (
        <SessionPage />
      )}
    </PaneProvider>
  );
});

/** A divider: dragging it resizes at once, and the store learns of it on release; double-click evens out. */
function Grip({ divider, live, onSizes, onEven }: { divider: Divider; live: (sizes: number[]) => void; onSizes: (sizes: number[]) => void; onEven: () => void }) {
  const { t } = useTranslation("session");
  const { key, col, i, sizes, style } = divider;
  const min = col === null ? paneMinWidth : paneMinHeight;
  const end = useRef<(() => void) | null>(null);
  useEffect(() => () => end.current?.(), []);

  const onPointerDown = (e: ReactPointerEvent<HTMLElement>) => {
    if (e.button !== 0) return;
    e.preventDefault();
    end.current?.();
    const grip = e.currentTarget;
    const from = col === null ? e.clientX : e.clientY;
    let latest: number[] | null = null;
    let frame = 0;
    const move = (ev: PointerEvent) => {
      latest = moveDivider(sizes, i, (col === null ? ev.clientX : ev.clientY) - from, min);
      frame ||= requestAnimationFrame(() => {
        frame = 0;
        live(latest!);
      });
    };
    const finish = (commit: boolean) => {
      end.current?.();
      if (!latest) return;
      live(commit ? latest : sizes);
      if (commit) onSizes(latest);
    };
    const up = () => finish(true);
    const cancel = () => finish(false);
    const onKey = (ev: KeyboardEvent) => {
      if (ev.key !== "Escape") return;
      ev.preventDefault();
      finish(false);
    };
    end.current = () => {
      end.current = null;
      cancelAnimationFrame(frame);
      grip.classList.remove("dragging");
      document.documentElement.style.cursor = "";
      grip.removeEventListener("pointermove", move);
      grip.removeEventListener("pointerup", up);
      grip.removeEventListener("pointercancel", cancel);
      window.removeEventListener("keydown", onKey, true);
    };
    // The pages in the panes and the panel beside them would take the pointer.
    grip.setPointerCapture(e.pointerId);
    grip.classList.add("dragging");
    document.documentElement.style.cursor = col === null ? "col-resize" : "row-resize";
    grip.addEventListener("pointermove", move);
    grip.addEventListener("pointerup", up);
    grip.addEventListener("pointercancel", cancel);
    window.addEventListener("keydown", onKey, true);
  };
  const onKeyDown = (e: ReactKeyboardEvent) => {
    const step = e.shiftKey ? 32 : 16;
    const [less, more] = col === null ? ["ArrowLeft", "ArrowRight"] : ["ArrowUp", "ArrowDown"];
    const by = e.key === less ? -step : e.key === more ? step : e.key === "Home" ? -Infinity : e.key === "End" ? Infinity : 0;
    if (!by) return;
    e.preventDefault();
    onSizes(moveDivider(sizes, i, by, min));
  };
  const both = sizes[i - 1]! + sizes[i]!;
  return (
    <div
      className={`split-grip ${col === null ? "" : "row"}`}
      data-divider={key}
      style={style}
      role="separator"
      aria-orientation={col === null ? "vertical" : "horizontal"}
      aria-label={t("split.resize")}
      aria-valuemin={0}
      aria-valuemax={100}
      aria-valuenow={Math.round((sizes[i - 1]! / both) * 100)}
      tabIndex={0}
      onPointerDown={onPointerDown}
      onDoubleClick={onEven}
      onKeyDown={onKeyDown}
    />
  );
}
