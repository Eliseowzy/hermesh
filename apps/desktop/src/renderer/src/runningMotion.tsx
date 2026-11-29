import { useLayoutEffect, useRef } from "react";
import { pointOnRoundedSquare } from "./orbitPath";
import { SYNCED_RUNNING_ANIMATIONS, syncRunningAnimations } from "./runningSync";
import { onWindowHiddenChange } from "./visibility";

export { syncRunningAnimations };

const ORBIT_FRAMES = 60;
const ORBIT_SIZE = 20;

let lastOrbitKey = "";

function parseHexOrRgb(color: string): [number, number, number] {
  const probe = document.createElement("canvas");
  probe.width = 1;
  probe.height = 1;
  const ctx = probe.getContext("2d");
  if (!ctx) return [61, 91, 255];
  ctx.fillStyle = color;
  ctx.fillRect(0, 0, 1, 1);
  const d = ctx.getImageData(0, 0, 1, 1).data;
  return [d[0], d[1], d[2]];
}

function lerpRgb(a: [number, number, number], b: [number, number, number], t: number): [number, number, number] {
  return [
    Math.round(a[0] + (b[0] - a[0]) * t),
    Math.round(a[1] + (b[1] - a[1]) * t),
    Math.round(a[2] + (b[2] - a[2]) * t),
  ];
}

function rgbaStr(rgb: [number, number, number], alpha: number): string {
  return `rgba(${rgb[0]}, ${rgb[1]}, ${rgb[2]}, ${alpha.toFixed(4)})`;
}

/**
 * Renders the 20×20 zero-gap bezel comet ring once into a 60-frame sprite strip
 * on `--slogo-orbit-strip` whenever the theme or display scale changes, so every
 * running sidebar row animates with an axis-aligned `translate3d` (`CALayer`
 * direct composition on macOS) instead of per-frame `-webkit-mask-composite`.
 */
export function syncOrbitStrip(): void {
  if (typeof document === "undefined") return;
  const root = document.documentElement;
  const cs = getComputedStyle(root);
  const accent = cs.getPropertyValue("--accent").trim() || "#3d5bff";
  const dark = cs.getPropertyValue("color-scheme").trim() === "dark";
  const dpr = Math.min(3, Math.max(1, Math.ceil(window.devicePixelRatio || 2)));
  const key = `${accent}|${dark ? 1 : 0}|${dpr}`;
  if (key === lastOrbitKey) return;
  lastOrbitKey = key;

  const canvas = document.createElement("canvas");
  canvas.width = ORBIT_SIZE * ORBIT_FRAMES * dpr;
  canvas.height = ORBIT_SIZE * dpr;
  const ctx = canvas.getContext("2d");
  if (!ctx) return;
  ctx.scale(dpr, dpr);

  const scratch = document.createElement("canvas");
  scratch.width = ORBIT_SIZE * dpr;
  scratch.height = ORBIT_SIZE * dpr;
  const sctx = scratch.getContext("2d");
  if (!sctx) return;

  const accentRgb = parseHexOrRgb(accent);
  const crestRgb: [number, number, number] = dark
    ? lerpRgb(accentRgb, [255, 255, 255], 0.60)
    : [0, 122, 255];
  const track = rgbaStr(accentRgb, dark ? 0.24 : 0.18);

  // Concentric bezel around the unscaled 16×16 provider tile (fits cleanly inside 20×20 with AA headroom).
  const cx = ORBIT_SIZE / 2;
  const cy = ORBIT_SIZE / 2;
  const iconSize = 16;
  const iconR = iconSize * 0.255;
  const gap = 0.05;
  const sw = 1.55;
  const centerSpan = iconSize + 2 * gap + sw;
  const rCenter = iconR + gap + sw / 2;
  const arcFrac = 0.50;
  const steps = 64;

  const colorAt = (t: number): [number, number, number] => {
    if (t < 0.72) return accentRgb;
    if (t < 0.92) return lerpRgb(accentRgb, crestRgb, (t - 0.72) / 0.20);
    return lerpRgb(crestRgb, accentRgb, ((t - 0.92) / 0.08) * 0.35);
  };

  for (let f = 0; f < ORBIT_FRAMES; f++) {
    const uHead = f / ORBIT_FRAMES;

    sctx.setTransform(1, 0, 0, 1, 0, 0);
    sctx.clearRect(0, 0, scratch.width, scratch.height);
    sctx.scale(dpr, dpr);

    sctx.beginPath();
    for (let i = 0; i <= steps; i++) {
      const p = pointOnRoundedSquare(cx, cy, centerSpan, rCenter, uHead - arcFrac + (i / steps) * arcFrac);
      if (i === 0) sctx.moveTo(p.x, p.y);
      else sctx.lineTo(p.x, p.y);
    }
    sctx.strokeStyle = "#ffffff";
    sctx.lineWidth = sw;
    sctx.lineCap = "round";
    sctx.lineJoin = "round";
    sctx.stroke();

    sctx.globalCompositeOperation = "source-in";
    const pT = pointOnRoundedSquare(cx, cy, centerSpan, rCenter, uHead - arcFrac);
    const pH = pointOnRoundedSquare(cx, cy, centerSpan, rCenter, uHead);
    const aT = Math.atan2(pT.y - cy, pT.x - cx);
    const aH = Math.atan2(pH.y - cy, pH.x - cx);
    const span = ((((aH - aT) % (Math.PI * 2)) + Math.PI * 2) % (Math.PI * 2)) / (Math.PI * 2);

    const cg = sctx.createConicGradient(aT, cx, cy);
    cg.addColorStop(0, rgbaStr(colorAt(0), 0));
    const samples = 10;
    for (let s = 1; s <= samples; s++) {
      const t = s / samples;
      const pos = span * t;
      if (pos <= 1) cg.addColorStop(pos, rgbaStr(colorAt(t), Math.pow(t, 1.15)));
    }
    const capPad = Math.min(0.032, (1 - span) * 0.45);
    if (span + capPad <= 1) cg.addColorStop(span + capPad, rgbaStr(colorAt(0.94), 1));
    if (span + capPad + 0.015 <= 1) cg.addColorStop(span + capPad + 0.015, rgbaStr(colorAt(1), 0));

    sctx.fillStyle = cg;
    sctx.fillRect(0, 0, ORBIT_SIZE, ORBIT_SIZE);
    sctx.globalCompositeOperation = "source-over";

    ctx.save();
    ctx.translate(f * ORBIT_SIZE, 0);
    ctx.beginPath();
    ctx.roundRect(cx - centerSpan / 2, cy - centerSpan / 2, centerSpan, centerSpan, rCenter);
    ctx.strokeStyle = track;
    ctx.lineWidth = sw;
    ctx.stroke();
    // Subtle halo under the comet head so the orbit reads crisply on both light and dark sidebars.
    ctx.save();
    ctx.shadowColor = rgbaStr(accentRgb, dark ? 0.55 : 0.35);
    ctx.shadowBlur = 1.6;
    ctx.drawImage(scratch, 0, 0, ORBIT_SIZE, ORBIT_SIZE);
    ctx.restore();
    ctx.drawImage(scratch, 0, 0, ORBIT_SIZE, ORBIT_SIZE);
    ctx.restore();
  }

  root.style.setProperty("--slogo-orbit-strip", `url(${canvas.toDataURL()})`);
}

export function initRunningMotion(): void {
  if (typeof window === "undefined") return;
  const refresh = () => syncOrbitStrip();
  refresh();
  window.matchMedia("(prefers-color-scheme: dark)").addEventListener("change", refresh);
  window.addEventListener("resize", refresh, { passive: true });
  onWindowHiddenChange((hidden) => {
    if (!hidden) syncRunningAnimations();
  });
  document.addEventListener(
    "animationstart",
    (e) => {
      if (SYNCED_RUNNING_ANIMATIONS.has(e.animationName) && e.target instanceof Element) {
        syncRunningAnimations(e.target);
      }
    },
    { capture: true, passive: true },
  );
  if (typeof MutationObserver !== "undefined") {
    new MutationObserver(refresh).observe(document.documentElement, {
      attributes: true,
      attributeFilter: ["class", "data-dark-style", "data-light-style"],
    });
  }
}

/**
 * Sweeps a synchronized specular highlight band across a running title using
 * a sliding feathered window whose inner pseudo-element text counter-translates
 * by the exact inverse transform (`::before` keeps `.stitle`'s `textContent`
 * intact, `100cqi` tracks `.stitle`'s live width for native ellipsis, and
 * `syncRunningAnimations` locks every row to `document.timeline` origin 0).
 */
export function TitleShine({ text }: { text: string }) {
  const ref = useRef<HTMLSpanElement | null>(null);
  const normalized = text.replace(/\s+/g, " ");
  useLayoutEffect(() => {
    if (ref.current) syncRunningAnimations(ref.current);
  }, [normalized]);
  return (
    <span ref={ref} className="shine" aria-hidden="true">
      <i className="shine-win">
        <i className="shine-txt" data-t={normalized} />
      </i>
    </span>
  );
}
