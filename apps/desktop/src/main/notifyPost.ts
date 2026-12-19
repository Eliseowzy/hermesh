import { createHash } from "node:crypto";
import type { NativeImage } from "electron";

export const MAX_NOTIFICATION_ID_UTF16 = 64;
const SAFE_NOTIFICATION_ID = /^[A-Za-z0-9_-]+$/;
const DIGEST_PREFIX = "sha256-";

/**
 * Maps a logical notification key to a stable OS/Electron notification tag
 * within Windows ToastNotification's 64-UTF-16-code-unit limit (Electron
 * throws synchronously above 64; `her-<26-char-machineId>-<36-char-botId>` is 67).
 */
export function nativeNotificationId(id: string): string {
  if (id.length <= MAX_NOTIFICATION_ID_UTF16 && SAFE_NOTIFICATION_ID.test(id) && !id.startsWith(DIGEST_PREFIX)) {
    return id;
  }
  const hex = createHash("sha256").update(id).digest("hex").slice(0, MAX_NOTIFICATION_ID_UTF16 - DIGEST_PREFIX.length);
  return `${DIGEST_PREFIX}${hex}`;
}

export type Posted = { id: string; title: string; subtitle: string; body: string; click(): void };

export interface NativeNotificationOptions {
  id: string;
  title: string;
  subtitle?: string;
  body: string;
  icon?: NativeImage;
  silent: boolean;
}

export interface NativeNotification {
  on(event: "click" | "show" | "failed", listener: () => void): unknown;
  show(): void;
  close(): void;
}

export function createNotifier<TCommand extends string = string>(deps: {
  mac: boolean;
  createNotification: (opts: NativeNotificationOptions) => NativeNotification;
  onOpen: (target: TCommand) => void;
  /** The system showed one, or said it would not (notifications are off). */
  onShown?: (ok: boolean) => void;
  onWarn?: (msg: string, err: unknown) => void;
}) {
  const posted: Posted[] = [];
  const shown = new Map<string, NativeNotification>();
  const warn = deps.onWarn ?? ((msg, err) => console.warn(msg, err));

  function withdraw(id: string) {
    const existing = shown.get(id);
    shown.delete(id);
    const i = posted.findIndex((x) => x.id === id);
    if (i >= 0) posted.splice(i, 1);
    try {
      existing?.close();
    } catch (e) {
      warn("notification close:", e);
    }
  }

  function post(
    id: string,
    title: string,
    subtitle: string,
    body: string,
    open: TCommand,
    opts: { silent?: boolean; icon?: NativeImage } = {},
  ) {
    withdraw(id);
    const renderedBody = !deps.mac && subtitle ? `${subtitle}\n${body}` : body;
    try {
      const n = deps.createNotification({
        id: nativeNotificationId(id),
        title,
        subtitle: deps.mac && subtitle ? subtitle : undefined,
        body: renderedBody,
        icon: opts.icon,
        silent: opts.silent ?? false,
      });
      const p: Posted = { id, title, subtitle, body, click: () => deps.onOpen(open) };
      n.on("click", p.click);
      n.on("show", () => deps.onShown?.(true));
      n.on("failed", () => deps.onShown?.(false));
      shown.set(id, n);
      posted.push(p);
      n.show();
      if (posted.length > 50) withdraw(posted[0].id);
    } catch (e) {
      shown.delete(id);
      const i = posted.findIndex((x) => x.id === id);
      if (i >= 0) posted.splice(i, 1);
      warn("notification:", e);
    }
  }

  return { posted, post, withdraw };
}

export function guardNotice(fn: () => void, onWarn: (msg: string, err: unknown) => void = (msg, err) => console.warn(msg, err)) {
  try {
    fn();
  } catch (e) {
    onWarn("hermeshd notice:", e);
  }
}
