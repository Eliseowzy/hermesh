import { useEffect, useMemo, useRef, useState, useSyncExternalStore, type HTMLAttributes } from "react";
import { createPortal } from "react-dom";
import { useTranslation } from "react-i18next";
import { sameImagePath } from "@hermesh/her-client";
import type { AttachmentRef } from "@hermesh/proto/session";
import type { MenuItem } from "../../../../shared/bridge";
import { Icon } from "../../icons";
import { machineName } from "../../Sidebar";
import { useStore, type Store } from "../../store";
import { sessions } from "../../api";
import { DIAGRAM_NODE_CSS } from "../markdown/diagramStyle";
import { attachmentFailure, attachmentSnapshot, loadAttachmentBlob, retryAttachment, subscribeAttachments } from "../attachments";
import { baseName, sizeText, type FilesHome, type SessionFile } from "./files";
import { decodeDimensions, useSessionImage, type ImageState, type ReplyImageItem } from "./images";
import {
  clampView,
  doubleClickScale,
  fitScale,
  fitView,
  MAX_SCALE,
  minScale,
  overflow,
  panBy,
  resizeView,
  scrollerThumb,
  scrollerToPan,
  stepDown,
  stepUp,
  wheelPixels,
  wheelZoomFactor,
  zoomAt,
  type Size,
  type View,
} from "./viewport";

/** A picture already in the app (Her's conversation): where it is, its name, and how to keep a copy if it can be. */
export type PictureItem = { src: string; name: string; save?: () => void };

/** A reply's Mermaid diagram: its SVG (in the app's theme), what it is called, and how to keep it or its source. */
export type DiagramItem = { svg: string; name: string; save: () => void; copySource: () => void };

/**
 * What the Lightbox shows, every picture of the app: a reply's pictures (session files, with their menu); the
 * pictures the owner sent with a prompt (attachments, kept by the machine as blobs; a menu to copy one); pictures
 * already in the app (Her's conversation; a menu with Save when it can); a reply's diagram (a vector: it grows to fit).
 */
export type ShownLightbox =
  | { kind: "files"; home: FilesHome; run: string; items: ReplyImageItem[]; index: number; seq: number }
  | { kind: "attachments"; session: string; machine: string; items: AttachmentRef[]; index: number; seq: number }
  | { kind: "pictures"; items: PictureItem[]; index: number; seq: number }
  | { kind: "diagram"; items: [DiagramItem]; index: 0; seq: number };

let current: ShownLightbox | null = null;
let seq = 0;
const listeners = new Set<() => void>();
const emit = () => listeners.forEach((l) => l());

export function useShownLightbox(): ShownLightbox | null {
  return useSyncExternalStore(
    (l) => (listeners.add(l), () => listeners.delete(l)),
    () => current,
  );
}

export function closeSessionLightbox() {
  if (!current) return;
  current = null;
  emit();
}

export function openSessionLightbox(home: FilesHome, run: string, items: ReplyImageItem[], index: number) {
  if (items.length === 0) return;
  const clamped = Math.max(0, Math.min(items.length - 1, index));
  current = { kind: "files", home, run, items, index: clamped, seq: ++seq };
  emit();
}

/** The pictures of a prompt (in its bubble or the composer), from the one clicked. */
export function openAttachmentLightbox(session: string, machine: string, items: AttachmentRef[], index: number) {
  if (items.length === 0) return;
  current = { kind: "attachments", session, machine, items, index: Math.max(0, Math.min(items.length - 1, index)), seq: ++seq };
  emit();
}

/** Pictures already in the app, from the one clicked. */
export function openPictureLightbox(items: PictureItem[], index: number) {
  if (items.length === 0) return;
  current = { kind: "pictures", items, index: Math.max(0, Math.min(items.length - 1, index)), seq: ++seq };
  emit();
}

/** A reply's diagram, large (docs/image-viewer.md §11). */
export function openDiagramLightbox(item: DiagramItem) {
  current = { kind: "diagram", items: [item], index: 0, seq: ++seq };
  emit();
}

/** An SVG's own size: its viewBox (Mermaid's width may be "100%"), else its width and height. */
function svgSize(svg: string): Size {
  const root = new DOMParser().parseFromString(svg, "image/svg+xml").documentElement;
  const box = root.getAttribute("viewBox")?.trim().split(/[\s,]+/).map(Number);
  if (box?.length === 4 && box[2]! > 0 && box[3]! > 0) return { w: box[2]!, h: box[3]! };
  return { w: parseFloat(root.getAttribute("width") ?? "") || 0, h: parseFloat(root.getAttribute("height") ?? "") || 0 };
}

/** A picture already in the app, as the Lightbox reads it: its size worked out. */
function usePicture(p: PictureItem | null): ImageState | undefined {
  const [dims, setDims] = useState<{ src: string; width: number; height: number } | null>(null);
  useEffect(() => {
    if (!p) return;
    let live = true;
    void decodeDimensions(p.src).then((d) => live && setDims({ src: p.src, ...d }));
    return () => {
      live = false;
    };
  }, [p?.src]);
  if (!p) return undefined;
  const d = dims?.src === p.src ? dims : { width: 0, height: 0 };
  return { status: "ready", url: p.src, width: d.width, height: d.height, size: 0n, turn: 0, folder: "", resolvedPath: p.name };
}

const download = (session: string, machine: string) => (sha256: string) =>
  sessions.downloadBlob({ sessionId: session, machineId: machine, blobSha256: sha256 });

/** A prompt's picture as the Lightbox reads it: the bubble's own blob URL, its size as sent. */
function useAttachmentImage(att: AttachmentRef | null, session: string, machine: string, online: boolean): ImageState | undefined {
  const urls = useSyncExternalStore(subscribeAttachments, attachmentSnapshot);
  const url = att ? urls[att.blobSha256] : undefined;
  const [dims, setDims] = useState<{ url: string; width: number; height: number } | null>(null);
  useEffect(() => {
    if (att && url === undefined) void loadAttachmentBlob(att, download(session, machine));
  }, [att?.blobSha256, url === undefined]);
  // Its machine back: asked again, as a reply's picture is.
  useEffect(() => {
    if (att && url === null && online && attachmentFailure(att.blobSha256) === "offline") retryAttachment(att.blobSha256);
  }, [att?.blobSha256, url === null, online]);
  useEffect(() => {
    if (!url) return;
    let live = true;
    void decodeDimensions(url).then((d) => live && setDims({ url, ...d }));
    return () => {
      live = false;
    };
  }, [url]);
  if (!att) return undefined;
  if (url === undefined) return { status: "loading" };
  if (url === null) return attachmentFailure(att.blobSha256) === "offline" ? { status: "offline" } : { status: "missing" };
  const d = dims?.url === url ? dims : { width: 0, height: 0 };
  return { status: "ready", url, width: d.width, height: d.height, size: att.sizeBytes, turn: 0, folder: "", resolvedPath: att.name };
}

export function openFileInLightbox(home: FilesHome, file: SessionFile, gallery?: ReplyImageItem[] | null) {
  if (gallery && gallery.length > 0) {
    const idx = gallery.findIndex((g) => sameImagePath(g.path, file.path));
    if (idx >= 0) {
      openSessionLightbox(home, file.run, gallery, idx);
      return;
    }
  }
  openSessionLightbox(home, file.run, [{ path: file.path, caption: "" }], 0);
}

const isAbsPath = (p: string) => /^([/\\]|~\/|[A-Za-z]:[/\\])/.test(p);

export async function sessionImageMenu(
  st: Store,
  home: FilesHome,
  file: SessionFile,
  folder: string,
  opts: { at?: { x: number; y: number }; onOpen?: () => void; copy?: { enabled: boolean; run: () => void } } = {},
) {
  const t = (await import("../../../../shared/i18n")).i18n.getFixedT(null, "session");
  const name = baseName(file.path);
  const full = folder && !isAbsPath(file.path) ? `${folder.replace(/\/+$/, "")}/${file.path}` : file.path;
  const items: MenuItem[] = [
    ...(opts.onOpen ? [{ id: "open", label: t("files.open") }, { separator: true } as const] : []),
    ...(opts.copy ? [{ id: "copy", label: t("files.copyImage"), enabled: opts.copy.enabled }, { separator: true } as const] : []),
    { id: "save", label: t("files.save") },
    ...(home.local ? [{ id: "reveal", label: t("files.revealFinder") }] : []),
    { separator: true },
    { id: "copyPath", label: t("files.copyPath") },
  ];
  const id = await window.hermesh?.popupMenu(items, opts.at);
  if (id === "open") opts.onOpen?.();
  else if (id === "copy") opts.copy?.run();
  else if (id === "save") {
    void window.hermesh?.saveSessionFile(file, name).then(
      () => st.show(t("files.saved")),
      (e: unknown) => st.show(t("files.failed", { message: e instanceof Error ? e.message : String(e) })),
    );
  } else if (id === "reveal") {
    void window.hermesh?.revealSessionFile(file).then((ok) => ok || st.show(t("files.notFound")));
  } else if (id === "copyPath") {
    void navigator.clipboard.writeText(full).then(() => st.show(t("content.copied")));
  }
}

/**
 * The picture as shown, onto the clipboard as a PNG (docs/image-viewer.md §5): a picture at its own pixels; a
 * diagram twice its size, on the surface it is drawn on (its words are the theme's colour).
 */
async function copyPicture(img: HTMLImageElement, size?: Size, background?: string) {
  const k = size ? 2 : 1;
  const canvas = document.createElement("canvas");
  canvas.width = Math.round((size?.w ?? img.naturalWidth) * k);
  canvas.height = Math.round((size?.h ?? img.naturalHeight) * k);
  const g = canvas.getContext("2d")!;
  if (background) {
    g.fillStyle = background;
    g.fillRect(0, 0, canvas.width, canvas.height);
  }
  g.drawImage(img, 0, 0, canvas.width, canvas.height);
  const blob = await new Promise<Blob>((resolve, reject) => canvas.toBlob((b) => (b ? resolve(b) : reject(new Error("PNG"))), "image/png"));
  await navigator.clipboard.write([new ClipboardItem({ "image/png": blob })]);
}

/** A diagram's SVG as a picture to draw: its size set, its nodes styled as shown. */
async function diagramPicture(svg: string, size: Size): Promise<HTMLImageElement> {
  const doc = new DOMParser().parseFromString(svg, "image/svg+xml");
  const root = doc.documentElement;
  root.setAttribute("width", String(size.w));
  root.setAttribute("height", String(size.h));
  root.removeAttribute("style");
  const style = doc.createElementNS("http://www.w3.org/2000/svg", "style");
  style.textContent = DIAGRAM_NODE_CSS;
  root.insertBefore(style, root.firstChild);
  const url = URL.createObjectURL(new Blob([new XMLSerializer().serializeToString(doc)], { type: "image/svg+xml" }));
  try {
    const img = new Image();
    img.src = url;
    await img.decode();
    return img;
  } finally {
    URL.revokeObjectURL(url);
  }
}

/** A diagram in the Lightbox: its SVG in a shadow root, filling the box the view sizes. */
function DiagramView({ svg, ...rest }: { svg: string; "data-testid"?: string } & HTMLAttributes<HTMLDivElement>) {
  const ref = useRef<HTMLDivElement>(null);
  useEffect(() => {
    const el = ref.current!;
    const root = el.shadowRoot ?? el.attachShadow({ mode: "open" });
    root.innerHTML = `<style>:host{display:block}svg{display:block;width:100%!important;height:100%!important;max-width:none!important}${DIAGRAM_NODE_CSS}</style>${svg}`;
  }, [svg]);
  return <div ref={ref} role="img" {...rest} />;
}

export function ImageLightboxHost() {
  const shown = useShownLightbox();
  return shown ? <ImageLightbox key={shown.seq} shown={shown} onClose={closeSessionLightbox} /> : null;
}

const isMac = /Mac/.test(navigator.platform);
const EPS = 1e-6;

/** What the stage shows: the view, whether it is fit (so a resize keeps it fit), and whether it moves there smoothly. */
type Shown = { view: View; fitted: boolean; animate: boolean };

function ImageLightbox({ shown, onClose }: { shown: ShownLightbox; onClose: () => void }) {
  const { t } = useTranslation("session");
  const st = useStore();
  const [index, setIndex] = useState(shown.index);
  const dialogRef = useRef<HTMLDivElement>(null);
  const stageRef = useRef<HTMLDivElement>(null);
  const imgRef = useRef<HTMLImageElement>(null);
  const moreRef = useRef<HTMLButtonElement>(null);
  const zoomRef = useRef<HTMLButtonElement>(null);
  const [stage, setStage] = useState<Size>({ w: 0, h: 0 });
  const [natural, setNatural] = useState<{ url: string; w: number; h: number } | null>(null);
  const [vs, setVs] = useState<Shown | null>(null);
  const [dragging, setDragging] = useState(false);
  const [scrollers, setScrollers] = useState(false);
  const scrollTimer = useRef(0);
  const dragRef = useRef<{ x: number; y: number; from: View } | null>(null);
  const thumbDrag = useRef<{ axis: "x" | "y"; start: number; from: View } | null>(null);

  const files = shown.kind === "files" ? shown : null;
  const atts = shown.kind === "attachments" ? shown : null;
  const pics = shown.kind === "pictures" ? shown : null;
  const pic = pics ? (pics.items[index] ?? pics.items[0]!) : null;
  const item = files ? (files.items[index] ?? files.items[0]!) : null;
  const att = atts ? (atts.items[index] ?? atts.items[0]!) : null;
  const file: SessionFile | null = files && item ? { session: files.home.session, run: files.run, path: item.path } : null;
  const machineId = files ? files.home.machine : (atts?.machine ?? "");
  const machine = st.machines.find((m) => m.machineId === machineId);
  const online = (files?.home.local ?? false) || (st.status?.relayConnected !== false && (machine?.online ?? false));
  const fileState = useSessionImage(file, true, online, true);
  const attState = useAttachmentImage(att, atts?.session ?? "", machineId, online);
  const picState = usePicture(pic);
  const diagram = shown.kind === "diagram" ? shown.items[0] : null;
  const vector = !!diagram;
  const diagramSize = useMemo(() => (diagram ? svgSize(diagram.svg) : null), [diagram]);
  const diagramState: ImageState | undefined =
    diagram && diagramSize
      ? { status: "ready", url: "", width: Math.round(diagramSize.w), height: Math.round(diagramSize.h), size: 0n, turn: 0, folder: "", resolvedPath: diagram.name }
      : undefined;
  const state = files ? fileState : atts ? attState : diagram ? diagramState : picState;
  const caption = item?.caption ?? "";
  const askedPath = item?.path ?? att?.name ?? pic?.name ?? diagram?.name ?? "";

  const url = state?.status === "ready" ? state.url : "";
  const img: Size | null = diagramSize && diagramSize.w > 0 ? diagramSize : url && natural?.url === url && natural.w > 0 ? { w: natural.w, h: natural.h } : null;
  // Until moved (and after a step to another picture), the picture is at fit.
  const cur: Shown | null = img && stage.w > 0 ? (vs ?? { view: fitView(img, stage, vector), fitted: true, animate: false }) : null;
  const view = cur?.view ?? null;
  const over = view && img ? overflow(view, img, stage) : { x: false, y: false };

  // The newest of each for the stage's and the window's own listeners; the view is written as it changes,
  // so a burst of wheel events within one frame adds up.
  const live = useRef({ img, stage, vs: cur });
  live.current.img = img;
  live.current.stage = stage;
  live.current.vs = cur;

  const apply = (next: Shown | null) => {
    live.current.vs = next;
    setVs(next);
  };
  const flash = () => {
    setScrollers(true);
    window.clearTimeout(scrollTimer.current);
    scrollTimer.current = window.setTimeout(() => setScrollers(false), 1000);
  };
  const show = (v: View, animate: boolean) => {
    const { img, stage } = live.current;
    if (!img) return;
    apply({ view: v, fitted: Math.abs(v.s - fitScale(img, stage, vector)) < EPS, animate });
    flash();
  };
  const zoomTo = (s: number, at?: { x: number; y: number }) => {
    const { img, stage, vs } = live.current;
    if (img && vs) show(zoomAt(vs.view, s, at ?? { x: stage.w / 2, y: stage.h / 2 }, img, stage, vector), true);
  };
  const zoomIn = () => {
    const { img, stage, vs } = live.current;
    if (img && vs) zoomTo(stepUp(vs.view.s, fitScale(img, stage, vector)));
  };
  const zoomOut = () => {
    const { img, stage, vs } = live.current;
    if (img && vs) zoomTo(stepDown(vs.view.s, fitScale(img, stage, vector)));
  };
  const toFit = () => {
    const { img, stage } = live.current;
    if (img) show(fitView(img, stage, vector), true);
  };

  // A resized stage keeps fit fit (by having no view of its own) and any other scale at its centre.
  const onResize = useRef<(to: Size) => void>(() => {});
  onResize.current = (to) => {
    const { img, stage: from, vs } = live.current;
    live.current.stage = to;
    setStage(to);
    if (img && vs && !vs.fitted && (from.w !== to.w || from.h !== to.h)) apply({ ...vs, view: resizeView(vs.view, false, img, from, to, vector), animate: false });
    else if (vs?.fitted) apply(null);
  };
  // A wheel pans; a pinch (ctrl) or ⌘ + wheel zooms at the pointer. Not React's onWheel: it cannot preventDefault.
  const onWheel = useRef<(e: WheelEvent) => void>(() => {});
  onWheel.current = (e) => {
    e.preventDefault();
    const { img, stage, vs } = live.current;
    if (!img || !vs) return;
    const d = wheelPixels(e, stage);
    if (e.ctrlKey || e.metaKey) {
      const r = stageRef.current!.getBoundingClientRect();
      show(zoomAt(vs.view, vs.view.s * wheelZoomFactor(d.y), { x: e.clientX - r.left, y: e.clientY - r.top }, img, stage, vector), false);
      return;
    }
    const sideways = e.shiftKey && d.x === 0;
    const of = overflow(vs.view, img, stage);
    if (of.x || of.y) show(panBy(vs.view, sideways ? d.y : d.x, sideways ? 0 : d.y, img, stage), false);
  };
  useEffect(() => {
    const el = stageRef.current!;
    const ro = new ResizeObserver(() => onResize.current({ w: el.clientWidth, h: el.clientHeight }));
    ro.observe(el);
    const wheel = (e: WheelEvent) => onWheel.current(e);
    el.addEventListener("wheel", wheel, { passive: false });
    return () => {
      ro.disconnect();
      el.removeEventListener("wheel", wheel);
      window.clearTimeout(scrollTimer.current);
    };
  }, []);

  // The dialog takes the keys while it shows (not the composer beneath); they go back when it closes.
  useEffect(() => {
    const prev = document.activeElement instanceof HTMLElement ? document.activeElement : null;
    dialogRef.current?.focus({ preventScroll: true });
    return () => prev?.focus({ preventScroll: true });
  }, []);

  const stepTo = (next: number) => {
    const clamped = Math.max(0, Math.min(shown.items.length - 1, next));
    if (clamped === index) return;
    setIndex(clamped);
    apply(null);
  };

  const canCopy = !!view;
  const copy = () => {
    const el = imgRef.current;
    const shownDiagram = stageRef.current?.querySelector<HTMLElement>("[data-testid=lightbox-image]");
    const copied =
      diagram && diagramSize && shownDiagram
        ? diagramPicture(diagram.svg, diagramSize).then((p) => copyPicture(p, diagramSize, getComputedStyle(shownDiagram).backgroundColor))
        : el?.naturalWidth
          ? copyPicture(el)
          : null;
    void copied?.then(
      () => st.show(t("content.copied")),
      (e: unknown) => st.show(t("files.copyFailed", { message: e instanceof Error ? e.message : String(e) })),
    );
  };

  const onKey = useRef<(e: KeyboardEvent) => void>(() => {});
  onKey.current = (e) => {
    const take = () => {
      e.preventDefault();
      e.stopPropagation();
    };
    if (e.key === "Escape") {
      take();
      onClose();
      return;
    }
    const { img, stage, vs } = live.current;
    const v = img && vs ? vs.view : null;
    const mod = isMac ? e.metaKey : e.ctrlKey;
    if (mod && !e.altKey) {
      const key = e.key.toLowerCase();
      const act =
        key === "=" || key === "+" ? zoomIn
        : key === "-" ? zoomOut
        : key === "0" ? () => zoomTo(1)
        : key === "9" ? toFit
        : key === "c" && !e.shiftKey ? copy
        : null;
      if (act && v) {
        take();
        act();
      }
      return;
    }
    if (e.metaKey || e.ctrlKey || e.altKey) return;
    const of = v && img ? overflow(v, img, stage) : { x: false, y: false };
    const pan = (dx: number, dy: number) => {
      take();
      show(panBy(v!, dx, dy, img!, stage), false);
    };
    const page = stage.h * 0.9;
    switch (e.key) {
      case "ArrowLeft":
      case "ArrowRight": {
        const dir = e.key === "ArrowLeft" ? -1 : 1;
        if (of.x) pan(dir * 40, 0);
        else if (shown.items.length > 1) {
          take();
          stepTo(index + dir);
        }
        break;
      }
      case "ArrowUp":
        if (of.y) pan(0, -40);
        break;
      case "ArrowDown":
        if (of.y) pan(0, 40);
        break;
      case " ":
        if (of.y) pan(0, e.shiftKey ? -page : page);
        break;
      case "PageDown":
        if (of.y) pan(0, page);
        break;
      case "PageUp":
        if (of.y) pan(0, -page);
        break;
      case "Home":
        if (of.y) pan(0, -1e9);
        break;
      case "End":
        if (of.y) pan(0, 1e9);
        break;
    }
  };
  useEffect(() => {
    const on = (e: KeyboardEvent) => onKey.current(e);
    window.addEventListener("keydown", on, true);
    return () => window.removeEventListener("keydown", on, true);
  }, []);

  const resolvedPath = state?.status === "ready" ? state.resolvedPath : askedPath;
  const folder = state?.status === "ready" ? state.folder : "";
  const name = baseName(resolvedPath);
  const metaParts: string[] = [];
  if (shown.items.length > 1) metaParts.push(`${index + 1} / ${shown.items.length}`);
  if (state?.status === "ready" && state.width > 0 && state.height > 0) metaParts.push(`${state.width} × ${state.height}`);
  if (state?.status === "ready" && state.size > 0n) metaParts.push(sizeText(state.size));

  const menuAt = (from?: HTMLElement | null) => {
    const rect = from?.getBoundingClientRect();
    return rect ? { x: Math.round(rect.left), y: Math.round(rect.bottom + 4) } : undefined;
  };
  const openMore = (from?: HTMLElement | null) => {
    const at = menuAt(from);
    if (files && file) {
      void sessionImageMenu(st, files.home, { ...file, path: resolvedPath }, folder, { at, copy: { enabled: canCopy, run: copy } });
      return;
    }
    const save = diagram?.save ?? pic?.save;
    const items: MenuItem[] = [
      { id: "copy", label: t("files.copyImage"), enabled: canCopy },
      ...(diagram ? [{ separator: true } as const, { id: "save", label: t("markdown.exportSvg") }, { id: "source", label: t("markdown.copySource") }] : []),
      ...(pic?.save ? [{ id: "save", label: t("files.save") }] : []),
    ];
    void window.hermesh?.popupMenu(items, at).then((id) => {
      if (id === "copy") copy();
      else if (id === "save") save?.();
      else if (id === "source") diagram?.copySource();
    });
  };
  const openZoomMenu = () => {
    const v = live.current.vs;
    if (!v) return;
    const items: MenuItem[] = [
      { id: "fit", label: t("files.zoomFit"), checked: v.fitted, accelerator: "CmdOrCtrl+9" },
      { id: "actual", label: t("files.actualSize"), checked: Math.abs(v.view.s - 1) < EPS, accelerator: "CmdOrCtrl+0" },
      { separator: true },
      { id: "in", label: t("files.zoomIn"), enabled: v.view.s < MAX_SCALE - EPS, accelerator: "CmdOrCtrl+Plus" },
      { id: "out", label: t("files.zoomOut"), enabled: !atLeast, accelerator: "CmdOrCtrl+-" },
    ];
    void window.hermesh?.popupMenu(items, menuAt(zoomRef.current)).then((id) => {
      if (id === "fit") toFit();
      else if (id === "actual") zoomTo(1);
      else if (id === "in") zoomIn();
      else if (id === "out") zoomOut();
    });
  };

  /** An overlay scroller's thumb: dragging it moves the picture the other way, in proportion. */
  const scroller = (axis: "x" | "y") => {
    if (!view || !img) return null;
    const len = (axis === "x" ? img.w : img.h) * view.s;
    const room = axis === "x" ? stage.w : stage.h;
    const thumb = scrollerThumb(axis === "x" ? view.x : view.y, len, room);
    return (
      <div className={`slb-scroller ${axis}${scrollers ? " on" : ""}`} data-testid={`lightbox-scroller-${axis}`} onClick={(e) => e.stopPropagation()}>
        <div
          className="slb-sthumb"
          style={axis === "x" ? { left: thumb.start, width: thumb.size } : { top: thumb.start, height: thumb.size }}
          onPointerDown={(e) => {
            const vs = live.current.vs;
            if (e.button !== 0 || !vs) return;
            e.currentTarget.setPointerCapture(e.pointerId);
            thumbDrag.current = { axis, start: axis === "x" ? e.clientX : e.clientY, from: vs.view };
          }}
          onPointerMove={(e) => {
            const d = thumbDrag.current;
            const { img, stage } = live.current;
            if (!d || !img) return;
            const len = (d.axis === "x" ? img.w : img.h) * d.from.s;
            const p = scrollerToPan((d.axis === "x" ? e.clientX : e.clientY) - d.start, len, d.axis === "x" ? stage.w : stage.h);
            show(clampView(d.axis === "x" ? { ...d.from, x: d.from.x - p } : { ...d.from, y: d.from.y - p }, img, stage), false);
          }}
          onPointerUp={() => (thumbDrag.current = null)}
          onPointerCancel={() => (thumbDrag.current = null)}
        />
      </div>
    );
  };

  const zoomPct = view ? Math.round(view.s * 100) : 100;
  const atLeast = !!view && !!img && view.s <= minScale(fitScale(img, stage, vector)) + EPS;

  /** What the picture (or diagram) on the stage does: double-click zooms, a drag pans, right-click is ⋯'s menu. */
  const pictureProps: HTMLAttributes<HTMLElement> & { "data-testid": string } = {
    "data-testid": "lightbox-image",
    className: `slb-img${vector ? " slb-vector" : ""}${over.x || over.y ? (dragging ? " grabbing" : " grab") : ""}${cur?.animate ? " anim" : ""}`,
    style: view && img ? { width: img.w * view.s, height: img.h * view.s, transform: `translate3d(${view.x}px, ${view.y}px, 0)` } : { visibility: "hidden" },
    onClick: (e) => e.stopPropagation(),
    onDoubleClick: (e) => {
      e.stopPropagation();
      const { img, stage, vs } = live.current;
      if (!img || !vs) return;
      const fit = fitScale(img, stage, vector);
      const target = doubleClickScale(vs.view.s, fit);
      if (Math.abs(target - fit) < EPS) toFit();
      else {
        const r = stageRef.current!.getBoundingClientRect();
        zoomTo(target, { x: e.clientX - r.left, y: e.clientY - r.top });
      }
    },
    onPointerDown: (e) => {
      const { img, stage, vs } = live.current;
      if (e.button !== 0 || !img || !vs) return;
      const of = overflow(vs.view, img, stage);
      if (!of.x && !of.y) return;
      e.currentTarget.setPointerCapture(e.pointerId);
      setDragging(true);
      dragRef.current = { x: e.clientX, y: e.clientY, from: vs.view };
    },
    onPointerMove: (e) => {
      const d = dragRef.current;
      const { img, stage } = live.current;
      if (!d || !img) return;
      show(clampView({ s: d.from.s, x: d.from.x + e.clientX - d.x, y: d.from.y + e.clientY - d.y }, img, stage), false);
    },
    onPointerUp: () => {
      dragRef.current = null;
      setDragging(false);
    },
    onPointerCancel: () => {
      dragRef.current = null;
      setDragging(false);
    },
    onContextMenu: (e) => {
      e.preventDefault();
      e.stopPropagation();
      openMore();
    },
  };

  return createPortal(
    <div
      ref={dialogRef}
      tabIndex={-1}
      className="slb"
      role="dialog"
      aria-modal="true"
      aria-label={name}
      data-testid="image-lightbox"
      data-path={resolvedPath}
      data-source={shown.kind}
      data-zoom={view ? zoomPct : undefined}
      data-fitted={cur ? String(cur.fitted) : undefined}
    >
      <div className="slb-top">
        <div className="slb-spacer" aria-hidden="true" />
        <div className="slb-center">
          <div className="slb-title" title={resolvedPath} data-testid="lightbox-title">
            {name}
          </div>
          {metaParts.length > 0 && (
            <div className="slb-meta" data-testid="lightbox-meta">
              {metaParts.join(" · ")}
            </div>
          )}
        </div>
        <div className="slb-actions">
          {view && (
            <div className="slb-zoom" role="group" aria-label={t("files.zoom")} data-testid="lightbox-zoom">
              <button className="slb-zbtn" aria-label={t("files.zoomOut")} title={t("files.zoomOut")} disabled={atLeast} data-testid="lightbox-zoom-out" onClick={zoomOut}>
                <Icon name="minus" />
              </button>
              <button ref={zoomRef} className="slb-zlevel" aria-label={t("files.zoom")} title={t("files.zoom")} data-testid="lightbox-zoom-level" onClick={openZoomMenu}>
                {zoomPct}%
              </button>
              <button className="slb-zbtn" aria-label={t("files.zoomIn")} title={t("files.zoomIn")} disabled={view.s >= MAX_SCALE - EPS} data-testid="lightbox-zoom-in" onClick={zoomIn}>
                <Icon name="plus" />
              </button>
            </div>
          )}
          <button ref={moreRef} className="slb-btn" aria-label={t("files.more")} title={t("files.more")} data-testid="lightbox-more" onClick={() => openMore(moreRef.current)}>
            <Icon name="more" />
          </button>
          <button className="slb-btn" aria-label={t("markdown.close")} title={t("markdown.close")} data-testid="lightbox-close" onClick={onClose}>
            <Icon name="x" />
          </button>
        </div>
      </div>

      <div
        ref={stageRef}
        className="slb-stage"
        data-testid="lightbox-stage"
        onClick={(e) => {
          if (e.target === e.currentTarget) onClose();
        }}
        onPointerMove={(e) => {
          if (!over.x && !over.y) return;
          const r = e.currentTarget.getBoundingClientRect();
          if (r.right - e.clientX < 16 || r.bottom - e.clientY < 16) flash();
        }}
      >
        {diagram ? (
          <DiagramView svg={diagram.svg} aria-label={name} {...pictureProps} />
        ) : (
          state?.status === "ready" && (
            <img
              ref={imgRef}
              key={state.url}
              src={state.url}
              alt={caption || name}
              draggable={false}
              onLoad={(e) => setNatural({ url: state.url, w: e.currentTarget.naturalWidth, h: e.currentTarget.naturalHeight })}
              {...pictureProps}
            />
          )
        )}

        {(!state || state.status === "loading" || (state.status === "ready" && !view)) && (
          <div className="slb-fill">
            <span className="mini-spin" />
          </div>
        )}
        {state && state.status !== "loading" && state.status !== "ready" && (
          <div className="slb-fill">
            <div className="slb-err" onClick={(e) => e.stopPropagation()}>
              <Icon name={state.status === "offline" ? "cloudOff" : "doc"} />
              <b>{name}</b>
              <span>
                {state.status === "offline"
                  ? t("files.imageOffline", { machine: machineName(st, machineId) })
                  : state.status === "tooLarge"
                    ? t("files.tooLarge", { size: sizeText(state.size) })
                    : state.status === "missing"
                      ? t("files.notFound")
                      : state.message}
              </span>
              {att && state.status !== "tooLarge" && (
                <button className="slb-retry" data-testid="lightbox-retry" onClick={() => retryAttachment(att.blobSha256)}>
                  {t("files.retry")}
                </button>
              )}
            </div>
          </div>
        )}

        {over.y && scroller("y")}
        {over.x && scroller("x")}

        {shown.items.length > 1 && (
          <>
            <button
              className="slb-nav prev"
              disabled={index === 0}
              aria-label={t("files.prevImage")}
              data-testid="lightbox-prev"
              onClick={(e) => (e.stopPropagation(), stepTo(index - 1))}
            >
              <Icon name="chevL" />
            </button>
            <button
              className="slb-nav next"
              disabled={index === shown.items.length - 1}
              aria-label={t("files.nextImage")}
              data-testid="lightbox-next"
              onClick={(e) => (e.stopPropagation(), stepTo(index + 1))}
            >
              <Icon name="chevR" />
            </button>
          </>
        )}
      </div>

      {shown.items.length > 1 && <Filmstrip shown={shown} index={index} online={online} onPick={stepTo} />}
    </div>,
    document.body,
  );
}

/** Every picture of the Lightbox along its foot, the one shown ringed; a click shows another (docs/image-viewer.md §4.5). */
function Filmstrip({ shown, index, online, onPick }: { shown: ShownLightbox; index: number; online: boolean; onPick: (i: number) => void }) {
  const { t } = useTranslation("session");
  const ref = useRef<HTMLDivElement>(null);
  useEffect(() => {
    ref.current?.querySelector(".slb-thumb.on")?.scrollIntoView({ block: "nearest", inline: "nearest" });
  }, [index]);
  const at = (i: number) => ({ on: i === index, onClick: () => onPick(i) });
  return (
    <div ref={ref} className="slb-strip" role="group" aria-label={t("files.allImages")} data-testid="lightbox-strip">
      {shown.kind === "files"
        ? shown.items.map((it, i) => <FileThumb key={i} file={{ session: shown.home.session, run: shown.run, path: it.path }} online={online} {...at(i)} />)
        : shown.kind === "attachments"
          ? shown.items.map((a, i) => <AttachmentThumb key={i} att={a} session={shown.session} machine={shown.machine} {...at(i)} />)
          : shown.kind === "pictures"
            ? shown.items.map((p, i) => <Thumb key={i} url={p.src} failed={false} name={p.name} {...at(i)} />)
            : null}
    </div>
  );
}

function Thumb({ url, failed, name, on, onClick }: { url?: string; failed: boolean; name: string; on: boolean; onClick: () => void }) {
  return (
    <button className={`slb-thumb${on ? " on" : ""}`} aria-label={name} title={name} aria-current={on || undefined} data-testid="lightbox-thumb" onClick={onClick}>
      {url ? <img src={url} alt="" draggable={false} /> : failed ? <Icon name="doc" /> : null}
    </button>
  );
}

function FileThumb({ file, online, on, onClick }: { file: SessionFile; online: boolean; on: boolean; onClick: () => void }) {
  const state = useSessionImage(file, true, online);
  const failed = !!state && state.status !== "ready" && state.status !== "loading";
  return <Thumb url={state?.status === "ready" ? state.url : undefined} failed={failed} name={baseName(file.path)} on={on} onClick={onClick} />;
}

function AttachmentThumb({ att, session, machine, on, onClick }: { att: AttachmentRef; session: string; machine: string; on: boolean; onClick: () => void }) {
  const urls = useSyncExternalStore(subscribeAttachments, attachmentSnapshot);
  const url = urls[att.blobSha256];
  const missing = url === undefined;
  useEffect(() => {
    if (missing) void loadAttachmentBlob(att, download(session, machine));
  }, [missing, att, session, machine]);
  return <Thumb url={url ?? undefined} failed={url === null} name={att.name} on={on} onClick={onClick} />;
}
