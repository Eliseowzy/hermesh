import { createClient, ConnectError } from "@connectrpc/connect";
import { createConnectTransport } from "@connectrpc/connect-node";
import { appLoginURL, centerBase, connectURLFrom, discoveryURL, parseAppLink, pkceChallenge, rootPlatform } from "@hermesh/core";
import { LocalService } from "@hermesh/proto/local";
import { app, BrowserWindow, net, shell, type WebContents } from "electron";
import { randomBytes } from "node:crypto";
import fs from "node:fs";
import path from "node:path";
import { i18n } from "../shared/i18n";
import { socketPath } from "./paths";
import { platform } from "./platform";
import { settingsWindow, showMain } from "./windows";

// The browser sign-in (docs/desktop-app.md §5.3). The app keeps a random
// verifier and gives the browser only its SHA-256; the link code that comes
// back by hermesh://link is useless without the verifier, so another app
// that registered the scheme and caught the link cannot use it. The
// verifier stays here in the main process: the page never sees it.

// owner: signing in again to the owner this device signed out of (SignIn), not setting one up.
type Pending = { center: string; verifier: string; startedAt: number; code?: string; owner?: string; another?: boolean };

// Link codes last 15 minutes; so does a sign-in kept on disk, so the link
// still works when the browser has to start the app again.
const lifetime = 15 * 60_000;
let pending: Pending | undefined;
let signingIn: WebContents | undefined;
const watchedSenders = new WeakSet<WebContents>();

const file = () => path.join(app.getPath("userData"), "sign-in.json");

function save(p: Pending) {
  fs.mkdirSync(path.dirname(file()), { recursive: true, mode: 0o700 });
  fs.writeFileSync(file(), JSON.stringify(p), { mode: 0o600 });
  fs.chmodSync(file(), 0o600);
}

/** The sign-in under way, also one a previous run of the app started. */
function current(): Pending | undefined {
  if (!pending) {
    try {
      pending = JSON.parse(fs.readFileSync(file(), "utf8")) as Pending;
    } catch {
      return undefined;
    }
  }
  if (Date.now() - pending.startedAt > lifetime) {
    cancelSignIn();
    return undefined;
  }
  return pending;
}

/**
 * Starts the browser sign-in at center, or opens the browser again for the one under way. owner:
 * the owner this device signed out of, to sign in to again.
 */
export async function signIn(center: string, owner: string | undefined, another: boolean, sender: WebContents): Promise<void> {
  if (!watchedSenders.has(sender)) {
    watchedSenders.add(sender);
    const gone = () => signingIn === sender && (signingIn = undefined);
    sender.on("destroyed", gone);
    sender.on("did-start-loading", gone);
  }
  signingIn = sender;
  let p = current();
  if (!p || p.center !== centerBase(center) || p.code || p.owner !== owner || !!p.another !== another) {
    p = { center: centerBase(center), verifier: randomBytes(32).toString("base64url"), startedAt: Date.now(), owner, another };
    pending = p;
    save(p);
  }
  let owners = owner ? [owner] : [];
  if (another) {
    const [relay, { profiles }] = await Promise.all([connectURL(p.center), localClient().listProfiles({})]);
    owners = profiles.filter((profile) => profile.ownerId && !profile.machineOnly && profile.relayUrl === relay).map((profile) => profile.ownerId);
  }
  const challenge = await pkceChallenge(p.verifier);
  if (pending === p) await shell.openExternal(appLoginURL(p.center, challenge, owners, another));
}

export function signInPending(): boolean {
  return current() !== undefined;
}

export function cancelSignIn() {
  pending = undefined;
  signingIn = undefined;
  fs.rmSync(file(), { force: true });
}

// hermesh:// links for the page, kept per target window until taken (a window
// may still be loading when the browser opens the app with a link, and one
// window must never drain links meant for the other).
type QueuedLink = { url: string; another: boolean; to: "main" | "settings" };
const links: QueuedLink[] = [];
let watchedSettings: BrowserWindow | undefined;

/** A hermesh:// link the app was opened with: a link code (only while signing in), an owner to join or a wake link. */
export function receiveLink(url: string) {
  const l = parseAppLink(url);
  // Any other hermesh: link (hermesh://open) brings the app forward, as opening it would.
  if (!l) return void (app.isReady() && showMain());
  const p = l.kind === "wake" || l.kind === "share" ? undefined : current();
  if (l.kind === "link") {
    if (!p) return; // not ours, or not now
    p.code = l.code;
    save(p);
  }
  const settings = settingsWindow();
  const target =
    app.isReady() && l.kind !== "wake" && l.kind !== "share"
      ? signingIn && !signingIn.isDestroyed()
        ? BrowserWindow.fromWebContents(signingIn)
        : settings && !settings.isDestroyed() && settings.isVisible()
          ? settings
          : null
      : null;
  const toSettings = !!target && !target.isDestroyed() && target === settings;
  links.push({ url, another: p?.another === true, to: toSettings ? "settings" : "main" });
  if (!app.isReady()) return; // the window opens once ready, and takes it
  if (toSettings && settings) {
    if (watchedSettings !== settings) {
      watchedSettings = settings;
      settings.once("closed", () => {
        watchedSettings = undefined;
        let moved = false;
        for (const q of links) {
          if (q.to === "settings") {
            q.to = "main";
            moved = true;
          }
        }
        if (moved && app.isReady()) showMain().webContents.send("link");
      });
    }
    settings.show();
    settings.focus();
    settings.webContents.send("link");
    return;
  }
  const win = showMain();
  win.webContents.send("link");
}

export function takeLinks(fromSettings = false): { url: string; another: boolean }[] {
  const want = fromSettings ? "settings" : "main";
  const out: { url: string; another: boolean }[] = [];
  for (let i = links.length - 1; i >= 0; i--) {
    if (links[i].to === want) {
      const [{ url, another }] = links.splice(i, 1);
      out.unshift({ url, another });
    }
  }
  return out;
}

/** Where center's devices connect (its .well-known/hermesh.json; a center without one is its own). */
export async function connectURL(center: string): Promise<string> {
  const res = await net.fetch(discoveryURL(center), { signal: AbortSignal.timeout(10_000), cache: "no-store" });
  return connectURLFrom(center, res.status, await res.text());
}

function localClient() {
  const transport = createConnectTransport({ baseUrl: "http://hermeshd", httpVersion: "1.1", useBinaryFormat: true, nodeOptions: { socketPath: socketPath() } });
  return createClient(LocalService, transport);
}

/**
 * Makes this computer the owner's first trusted device with the link code
 * the browser sent back: hermeshd asks the signer for the new root key and
 * the one signature (Touch ID), then claims the account's owner with the
 * code and the verifier. localMachine: agents may work here too.
 */
export async function completeSignIn(o: { localMachine: boolean }): Promise<void> {
  const p = current();
  if (!p?.code) throw new Error(i18n.t("main:signInExpired"));
  const name = await platform.computerName();
  await platform.readySigner();
  await localClient().setup({
    relayUrl: await connectURL(p.center),
    claimCode: p.code,
    claimVerifier: p.verifier,
    rootLabel: name,
    rootPlatform: rootPlatform(process.platform),
    localMachineName: o.localMachine ? name : "",
  });
  cancelSignIn();
}

/**
 * Signs this device in again to the owner it signed out of, with the link code the browser sent
 * back (Claim with resume): no new key and no Touch ID.
 */
export async function completeResume(): Promise<void> {
  const p = current();
  if (!p?.code) throw new Error(i18n.t("main:signInExpired"));
  await localClient().signIn({ claimCode: p.code, claimVerifier: p.verifier });
  cancelSignIn();
}

/** An error's message for the person (a daemon error without its code). */
export function errorMessage(e: unknown): string {
  if (e instanceof ConnectError) return e.rawMessage;
  return e instanceof Error ? e.message : String(e);
}
