import { useEffect, useLayoutEffect, useRef, useState, type KeyboardEvent, type ReactNode } from "react";
import { createPortal } from "react-dom";
import { useTranslation } from "react-i18next";
import { chosenOn, PROJECT_COLORS, projectIcon, SCRATCH_PROJECT, type ShownIcon } from "@hermesh/core";
import type { Project } from "@hermesh/proto/local";
import { local } from "./api";
import { Icon } from "./icons";
import { distinct, pictureNow, readPicture, type Picture } from "./projectPictures";
import "./projectmark.css";
import { lastProjects } from "./session/choices";
import { useStore, type Store } from "./store";

// A project's icon (docs/project-icons.md §6): what its files show, or a colour block with its first letter; in the
// sidebar a button whose panel changes it.

/** The projects that can be read now, and the offline machines' as last read; worked out once for each change. */
let known: { projects: Store["projects"]; machines: Store["machines"]; all: Project[] } | undefined;
function knownProjects({ projects, machines }: Store): Project[] {
  if (known?.projects !== projects || known.machines !== machines) {
    known = { projects, machines, all: [...projects, ...machines.filter((m) => !m.online && !m.local && !projects.some((p) => p.machineId === m.machineId)).flatMap((m) => lastProjects(m.machineId))] };
  }
  return known.all;
}

/** What to show for a project: when no machine keeps an icon for it (it was removed, or its machine is from before icons), the colour chosen in this app. */
function shownIcon(name: string, st: Store): ShownIcon {
  const shown = projectIcon(name, knownProjects(st), st.machines);
  const here = shown.from ? undefined : st.projectColors[name];
  return here ? { ...shown, icon: { picture: "", ...here } } : shown;
}

/** The picture to show, once it is read: undefined until then, null when it cannot be. */
function usePicture(name: string, { icon, machineId }: ShownIcon): Picture | null | undefined {
  const st = useStore();
  const reachable = st.machines.some((m) => m.machineId === machineId && (m.online || m.local));
  const [failed, setFailed] = useState("");
  const [, redraw] = useState(0);
  const { picture } = icon;
  useEffect(() => {
    if (!picture || pictureNow(picture)) return;
    let on = true;
    readPicture(picture, () => local.getProjectPicture({ machineId, projectId: name, picture })).then(
      () => on && redraw((n) => n + 1),
      () => on && setFailed(picture),
    );
    return () => void (on = false);
  }, [picture, machineId, name, reachable]);
  return pictureNow(picture) ?? (failed === picture ? null : undefined);
}

function Mark({ size, picture, color, letter, children }: { size: number; picture?: Picture; color?: number; letter?: string; children?: ReactNode }) {
  const style = { "--s": `${size}px`, background: color === undefined ? undefined : PROJECT_COLORS[color % PROJECT_COLORS.length] } as React.CSSProperties;
  if (!picture) return <span className={`picon ${children ? "none" : ""}`} style={style} aria-hidden="true">{children ?? letter}</span>;
  const { full, faintOn, url } = picture;
  return (
    <span className={`picon ${full ? "full" : ""} ${faintOn.light ? "plate-l" : ""} ${faintOn.dark ? "plate-d" : ""}`} style={style} aria-hidden="true">
      <img src={url} alt="" draggable={false} />
    </span>
  );
}

const firstLetter = (name: string) => [...name][0]?.toUpperCase();

/** A project's icon, as every list shows it. */
export function ProjectMark({ name, size }: { name: string; size: number }) {
  const st = useStore();
  const shown = shownIcon(name, st);
  const picture = usePicture(name, shown);
  if (name === SCRATCH_PROJECT) return <Mark size={size}><Icon name="folder" /></Mark>;
  if (shown.icon.picture && picture !== null) return picture ? <Mark size={size} picture={picture} /> : <Mark size={size} />; // being read: its place, empty
  return <Mark size={size} color={shown.icon.color} letter={shown.icon.noLetter ? undefined : firstLetter(name)} />;
}

/** The icon over the left end of a group's header: a button of its own, as the header folds the group. */
export function ProjectIconButton({ name }: { name: string }) {
  const st = useStore();
  const { t } = useTranslation("common");
  const btn = useRef<HTMLButtonElement>(null);
  const [open, setOpen] = useState<{ keyboard: boolean } | null>(null);
  const shown = shownIcon(name, st);
  const mark = <ProjectMark name={name} size={16} />;
  if (name === SCRATCH_PROJECT) return <span className="grp-ico">{mark}</span>;
  return (
    <>
      <button
        ref={btn}
        className={`grp-ico ${open ? "open" : ""} ${shown.from && !shown.writeTo ? "off" : ""}`}
        data-testid={`project-icon-${name}`}
        title={t("projectIcon.change")}
        aria-label={t("projectIcon.changeOf", { project: name })}
        aria-haspopup="dialog"
        aria-expanded={!!open}
        onClick={(e) => setOpen(open ? null : { keyboard: e.detail === 0 })}
      >
        {mark}
      </button>
      {open && <IconPanel name={name} shown={shown} anchor={btn.current!} keyboard={open.keyboard} onClose={() => setOpen(null)} />}
    </>
  );
}

/** How long the panel waits to open with the icons in it, rather than make room for them after. */
const WAIT = 300;
const ROW = 28;

/** The icons in a project's files; those that cannot be drawn are left out. */
async function look(machineId: string, projectId: string, again: boolean): Promise<Picture[]> {
  const { pictures } = await local.listProjectPictures({ machineId, projectId, again });
  const read = await Promise.allSettled(pictures.map((p) => readPicture(p.picture, () => Promise.resolve(p)).then((made) => ({ ...made, path: p.path }))));
  return read.flatMap((r) => (r.status === "fulfilled" ? [r.value] : []));
}

function IconPanel({ name, shown, anchor, keyboard, onClose }: { name: string; shown: ShownIcon; anchor: HTMLElement; keyboard: boolean; onClose: () => void }) {
  const st = useStore();
  const { t } = useTranslation("common");
  const panel = useRef<HTMLDivElement>(null);
  const { icon, writeTo, from } = shown;
  const current = usePicture(name, shown);
  const [found, setFound] = useState<Picture[]>();
  const [waited, setWaited] = useState(false);
  const [scan, setScan] = useState<"looking" | number>();
  const [at, setAt] = useState<{ left: number; top: number }>();
  const close = useRef(onClose);
  close.current = onClose;

  useEffect(() => {
    let on = true;
    const timer = setTimeout(() => setWaited(true), WAIT);
    void (writeTo ? look(writeTo, name, false) : Promise.resolve([])).then(
      (list) => on && setFound(list),
      () => on && setFound([]),
    );
    return () => {
      on = false;
      clearTimeout(timer);
    };
  }, [name, writeTo]);

  const pictures = distinct([...(found ?? []), ...(icon.picture && current && !found?.some((p) => p.name === current.name) ? [current] : [])], icon.picture);
  const editable = !!writeTo || !from;
  const custom = from ? !!icon.chosenAt : name in st.projectColors;
  const ready = found !== undefined || waited;

  // Where it opens is settled once, with room for the rows that choosing can add: what is being clicked never moves.
  useLayoutEffect(() => {
    const el = panel.current;
    if (!ready || !el || at) return;
    const r = anchor.getBoundingClientRect();
    const grow = (editable && !custom ? ROW : 0) + (writeTo ? 24 : 0) + (writeTo && icon.picture ? ROW : 0);
    const h = el.offsetHeight + grow;
    const below = r.bottom + 4 + h <= innerHeight - 8;
    setAt({ left: Math.min(below ? r.left : r.right + 4, innerWidth - el.offsetWidth - 8), top: below ? r.bottom + 4 : Math.max(8, innerHeight - 8 - h) });
  }, [ready, at, anchor, editable, writeTo, custom, icon.picture]);
  const placed = !!at;
  useLayoutEffect(() => {
    const el = panel.current; // what is hidden cannot be focused: once it is in place
    if (placed && el) (keyboard ? (el.querySelector<HTMLElement>("[role=radio][aria-checked=true]:not(:disabled)") ?? el) : el).focus();
  }, [placed, keyboard]);
  useEffect(() => {
    const outside = (e: MouseEvent) => !panel.current?.contains(e.target as Node) && !anchor.contains(e.target as Node) && close.current();
    const blur = () => close.current();
    document.addEventListener("mousedown", outside);
    window.addEventListener("blur", blur);
    return () => {
      document.removeEventListener("mousedown", outside);
      window.removeEventListener("blur", blur);
    };
  }, [anchor]);

  const set = (next: { picture?: string; color?: number; noLetter?: boolean }) => {
    const { color, noLetter } = { ...icon, ...next };
    if (!from) return st.set({ projectColors: { ...st.projectColors, [name]: { color, noLetter } } });
    void st.run(() => local.setProjectIcon({ machineId: writeTo, projectId: name, icon: { picture: next.picture ?? "", color, noLetter } }));
  };
  const reset = () => {
    if (!from) return st.set({ projectColors: Object.fromEntries(Object.entries(st.projectColors).filter(([k]) => k !== name)) });
    void st.run(() => Promise.all(chosenOn(name, knownProjects(st), st.machines).map((machineId) => local.setProjectIcon({ machineId, projectId: name }))));
  };
  const rescan = async () => {
    setScan("looking");
    let count: number | undefined;
    await st.run(async () => {
      const list = await look(writeTo!, name, true);
      setFound(list);
      count = distinct(list, icon.picture).length;
    });
    setScan(count);
  };
  const onKeyDown = (e: KeyboardEvent) => {
    e.stopPropagation();
    if (e.key === "Escape") {
      e.preventDefault();
      onClose();
      return anchor.focus();
    }
    const step = { ArrowRight: 1, ArrowDown: 1, ArrowLeft: -1, ArrowUp: -1 }[e.key];
    if (!step) return;
    e.preventDefault();
    const all = [...panel.current!.querySelectorAll<HTMLElement>("button:not(:disabled)")];
    const i = all.indexOf(document.activeElement as HTMLElement);
    all[i < 0 && step < 0 ? all.length - 1 : (i + step + all.length) % all.length]?.focus();
  };
  if (!ready) return null;
  const pick = (on: boolean, label: string, choose: () => void, mark: ReactNode) => (
    <button key={label} className="ipick" role="radio" aria-checked={on} aria-label={label} title={label} disabled={!editable} onClick={() => !on && choose()}>
      {mark}
    </button>
  );
  return createPortal(
    <div ref={panel} className="vmenu ipanel" role="dialog" aria-label={t("projectIcon.of", { project: name })} tabIndex={-1} style={at ?? { visibility: "hidden" }} onKeyDown={onKeyDown}>
      {(pictures.length > 0 || !found) && (
        <>
          <div className="mgh">{t("projectIcon.icons")}</div>
          <div className="igrid" role="radiogroup" aria-label={t("projectIcon.icons")}>
            {pictures.map((p) => pick(p.name === icon.picture, p.path || t("projectIcon.current"), () => set({ picture: p.name }), <Mark size={28} picture={p} />))}
            {pictures.length === 0 && <span className="ipick" />}
          </div>
        </>
      )}
      <div className="mgh">{t("projectIcon.colors")}</div>
      <div className="igrid col" role="radiogroup" aria-label={t("projectIcon.colors")}>
        {PROJECT_COLORS.map((_, i) =>
          pick(!icon.picture && icon.color === i, t(`projectIcon.color${i}` as "projectIcon.color0"), () => set({ color: i }), <Mark size={20} color={i} letter={icon.noLetter ? undefined : firstLetter(name)} />),
        )}
      </div>
      {!icon.picture && (
        <button className="mi" role="switch" aria-checked={!icon.noLetter} disabled={!editable} onClick={() => set({ noLetter: !icon.noLetter })}>
          <span>{t("projectIcon.letter")}</span>
          <span className={`sw ${icon.noLetter ? "" : "on"}`} />
        </button>
      )}
      {editable ? (
        <>
          {(custom || writeTo) && <div className="msep" role="separator" />}
          {custom && (
            <button className="mi" onClick={() => (reset(), panel.current?.focus())}>
              <Icon name="undo" />
              <span>{t("projectIcon.auto")}</span>
            </button>
          )}
          {writeTo && (
            <button className="mi" disabled={scan === "looking"} onClick={() => void rescan()}>
              <Icon name="retry" className={scan === "looking" ? "ispin" : ""} />
              <span>{t("projectIcon.again")}</span>
            </button>
          )}
          {typeof scan === "number" && <div className="inote" role="status">{scan ? t("projectIcon.found", { count: scan }) : t("projectIcon.foundNone")}</div>}
        </>
      ) : (
        <div className="inote">{t("projectIcon.offline", { env: st.machines.find((m) => m.machineId === from)?.machineName })}</div>
      )}
    </div>,
    document.body,
  );
}
