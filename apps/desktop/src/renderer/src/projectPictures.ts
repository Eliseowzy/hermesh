import type { ProjectPicture } from "@hermesh/proto/machine";

// Projects' pictures ready to show (docs/project-icons.md §6.1). They go into <img> and a canvas only, so nothing in
// an SVG runs or loads.

const SIDE = 64;

export interface Picture {
  /** ProjectIcon.picture. */
  name: string;
  /** Where it is in the project; empty when read for its icon only. */
  path: string;
  /** As a 64-pixel square, its see-through margins gone: a macOS icon is then as large as the others. */
  url: string;
  /** It fills its square, as an app's icon does: a hairline is drawn around it. */
  full: boolean;
  /** See-through, and too close to a light or a dark background: a plate goes under it there. */
  faintOn: { light: boolean; dark: boolean };
  /** 12 by 12, to tell look-alikes by. */
  thumb: Uint8ClampedArray;
}

/** Those read so far. A picture's name is its content's hash, so it is read once. */
const ready = new Map<string, Picture>();
const reading = new Map<string, Promise<Picture>>();

export const pictureNow = (name: string) => ready.get(name);

export function readPicture(name: string, get: () => Promise<ProjectPicture>): Promise<Picture> {
  const has = ready.get(name);
  if (has) return Promise.resolve(has);
  let p = reading.get(name);
  if (!p) {
    p = get()
      .then(prepare)
      .then((made) => (ready.set(name, made), made))
      .finally(() => reading.delete(name));
    reading.set(name, p);
  }
  return p;
}

function square(side: number) {
  const c = document.createElement("canvas");
  c.width = c.height = side;
  return c.getContext("2d", { willReadFrequently: true })!;
}

const linear = (v: number) => ((v /= 255) <= 0.04045 ? v / 12.92 : ((v + 0.055) / 1.055) ** 2.4);
const contrast = (a: number, b: number) => (Math.max(a, b) + 0.05) / (Math.min(a, b) + 0.05);
// The sidebar's luminance in the light looks, and in the dark ones.
const LIGHT = 0.905;
const DARK = 0.019;

async function prepare(p: ProjectPicture): Promise<Picture> {
  const src = URL.createObjectURL(new Blob([p.data as Uint8Array<ArrayBuffer>], { type: p.mediaType }));
  try {
    const img = new Image();
    img.src = src;
    await img.decode();
    const w = img.naturalWidth || SIDE;
    const h = img.naturalHeight || SIDE;
    /** Draws it whole in the middle of a 64-pixel square, with `cut` of each side left out. */
    const draw = (cut: number) => {
      const g = square(SIDE);
      const k = (SIDE / Math.max(w, h)) * (SIDE / (SIDE - 2 * cut));
      g.drawImage(img, (SIDE - w * k) / 2, (SIDE - h * k) / 2, w * k, h * k);
      return g;
    };
    const first = draw(0).getImageData(0, 0, SIDE, SIDE).data;
    let cut = SIDE / 2;
    for (let i = 0; i < SIDE * SIDE; i++) {
      const x = i % SIDE;
      const y = (i - x) / SIDE;
      if (first[i * 4 + 3]! > 127) cut = Math.min(cut, x, y, SIDE - 1 - x, SIDE - 1 - y);
    }
    const g = draw(cut === SIDE / 2 ? 0 : cut);
    const d = g.getImageData(0, 0, SIDE, SIDE).data;
    const alpha = (x: number, y: number) => d[(y * SIDE + x) * 4 + 3]!;
    let light = 0;
    let n = 0;
    for (let i = 0; i < d.length; i += 4) {
      if (d[i + 3]! <= 128) continue;
      light += 0.2126 * linear(d[i]!) + 0.7152 * linear(d[i + 1]!) + 0.0722 * linear(d[i + 2]!);
      n++;
    }
    // Its sides and, but for their rounding, its corners: a round picture is not a tile.
    const full = [alpha(32, 2), alpha(32, 61), alpha(2, 32), alpha(61, 32), alpha(7, 7), alpha(56, 7), alpha(7, 56), alpha(56, 56)].every((a) => a > 200);
    const faint = (back: number) => !full && n > 0 && contrast(light / n, back) < 2;
    const small = square(12);
    small.drawImage(g.canvas, 0, 0, 12, 12);
    return { name: p.picture, path: p.path, url: g.canvas.toDataURL(), full, faintOn: { light: faint(LIGHT), dark: faint(DARK) }, thumb: small.getImageData(0, 0, 12, 12).data };
  } finally {
    URL.revokeObjectURL(src);
  }
}

/** The pictures without those that look the same as one before; `shown` stays in place of its look-alike. */
export function distinct(list: readonly Picture[], shown: string): Picture[] {
  const out: Picture[] = [];
  for (const p of list) {
    const like = out.findIndex((q) => alike(p.thumb, q.thumb));
    if (like < 0) out.push(p);
    else if (p.name === shown) out[like] = p;
  }
  return out;
}

export function alike(a: Uint8ClampedArray, b: Uint8ClampedArray): boolean {
  let sum = 0;
  for (let i = 0; i < a.length; i++) {
    // What is see-through has no colour to differ by.
    const va = i % 4 === 3 ? a[i]! : (a[i]! * a[i - (i % 4) + 3]!) / 255;
    const vb = i % 4 === 3 ? b[i]! : (b[i]! * b[i - (i % 4) + 3]!) / 255;
    sum += Math.abs(va - vb);
  }
  return sum / a.length <= 9;
}
