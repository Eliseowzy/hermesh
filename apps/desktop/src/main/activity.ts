import { createClient } from "@connectrpc/connect";
import { createConnectTransport } from "@connectrpc/connect-node";
import { LocalService } from "@hermesh/proto/local";
import { Notification, powerMonitor } from "electron";
import { preferences, world, worldListeners } from "./notify";
import { socketPath } from "./paths";
import { platform } from "./platform";

// Whether this Mac is in use, so that the owner's iPhone stays quiet
// meanwhile (docs/notifications-presence.md). hermeshd is told, and tells
// the relay a yes or a no; nothing is even read here until the owner turned
// it on, on the iPhone. On macOS only: elsewhere the app cannot tell whether
// the system shows its notifications, or (Linux) when the screen is locked.

const supported = platform.token === "mac";
const every = 10_000;

/** A person uses this Mac, as hermeshd last reckoned: Computer Control does not count. */
let inUse = true;
/** The system did not show the last notification: they are turned off there. */
let refused = false;
let asleep = false;
let locked = false;
/** Another account of this Mac's is in front. */
let switched = false;

/** A banner here would reach nobody, and the owner's other device shows its own. */
export const quiet = () => supported && !inUse && Boolean(world.activity?.on && world.activity.inUseElsewhere);

/** The system showed a notification, or would not. */
export function notificationShown(ok: boolean) {
  if (refused === !ok) return;
  refused = !ok;
  tell();
}

const alerts = () => {
  const p = preferences();
  return p.reportInUse && !refused && Notification.isSupported() && p.notifyQuestion && p.notifyResult && p.notifyHerReply && p.notifyHerRequest;
};

let telling = false;
let again = false;

/** Tells hermeshd how it is now; what changes meanwhile, right after. */
function tell() {
  if (!supported || !world.activity?.on) return;
  if (telling) {
    again = true;
    return;
  }
  telling = true;
  const local = createClient(LocalService, createConnectTransport({ baseUrl: "http://hermeshd", httpVersion: "1.1", useBinaryFormat: true, nodeOptions: { socketPath: socketPath() } }));
  const awake = !asleep && !locked && !switched && powerMonitor.getSystemIdleState(1) !== "locked";
  local.reportActivity({ awake, idleSeconds: Math.max(0, powerMonitor.getSystemIdleTime()), alerts: alerts() }, { timeoutMs: 3000 }).then(
    (r) => { inUse = r.inUse; },
    () => { inUse = true; }, // not known: its own banners go on
  ).finally(() => {
    telling = false;
    if (again) {
      again = false;
      tell();
    }
  });
}

export function watchActivity() {
  if (!supported) return;
  powerMonitor.on("suspend", () => { asleep = true; tell(); });
  powerMonitor.on("resume", () => { asleep = false; tell(); });
  powerMonitor.on("lock-screen", () => { locked = true; tell(); });
  powerMonitor.on("unlock-screen", () => { locked = false; tell(); });
  powerMonitor.on("user-did-resign-active", () => { switched = true; tell(); });
  powerMonitor.on("user-did-become-active", () => { switched = false; tell(); });
  setInterval(tell, every);
  let last = "";
  worldListeners.add(() => {
    const now = `${Boolean(world.activity?.on)} ${alerts()}`;
    if (now === last) return;
    last = now;
    tell();
  });
}
