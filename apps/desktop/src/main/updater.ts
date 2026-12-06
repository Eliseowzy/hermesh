import { SessionStatus } from "@hermesh/proto/session";
import { app, autoUpdater, BrowserWindow, net, powerMonitor } from "electron";
import { execFile } from "node:child_process";
import { createHash, verify } from "node:crypto";
import fs from "node:fs";
import path from "node:path";
import { Readable } from "node:stream";
import { pipeline } from "node:stream/promises";
import deNotes from "../locales/de/releases.json";
import enNotes from "../locales/en/releases.json";
import jaNotes from "../locales/ja/releases.json";
import koNotes from "../locales/ko/releases.json";
import zhNotes from "../locales/zh-CN/releases.json";
import { feedNotes, newer, nextCheckDelay, nextUpdate, releaseCatalog, squirrelFailure, type ReleaseNote, type Update, type UpdateEvent, type UpdateInfo } from "../shared/update";
import { prepareUpdateQuit } from "./daemon";
import { joinInFlight } from "./gateway";
import { command } from "./ipc";
import { reportLocalUpdate, world, worldListeners } from "./notify";
import { platform } from "./platform";
import { showSigner, signerBusy, signerListeners } from "./signer";
import { signInPending } from "./signin";
import { showUpdates } from "./windows";

// Squirrel.Mac verifies the Developer ID signature and installs on quit. The
// Windows app is unsigned: its feed is signed with the release key, and names
// the package's hash; the app checks both, and Squirrel.Windows installs the
// package from a folder of the app's beside the running version, which the
// next start runs (docs/windows.md §6.2). The Linux app is a package: its
// feed, signed the same way, names a .deb and an .rpm with their hashes; the
// app downloads the system's and, on Restart to Update, the package manager
// installs it, with the administrator's consent (pkexec), and the app starts
// again (docs/linux.md §7.2). All checks are quiet; opening the update window
// is always a deliberate user action.
declare const __HERMESH_UPDATE_FEED__: string;
declare const __HERMESH_RELEASE_VERSION__: string;
declare const __HERMESH_RELEASE_PUBKEY__: string;
const feedURL = `${__HERMESH_UPDATE_FEED__ || "https://github.com/hermeshai/hermesh/releases/latest/download"}/RELEASES-${process.platform}-${process.arch}.json`;
// The Windows app installed by its Setup.exe only (not development and test runs).
const supported = app.isPackaged && (platform.token === "mac" || platform.installed);
/** The Windows feed's package: where, its SHA-256, and Squirrel's RELEASES line for it. */
type WindowsPackage = { url: string; sha256: string; releases: string };
let windowsPackage: WindowsPackage | undefined;
/** The Linux feed's packages, by kind, and the one downloaded. */
type LinuxPackage = { url: string; sha256: string };
let linuxPackages: { deb?: LinuxPackage; rpm?: LinuxPackage } | undefined;
let linuxDownloaded: { file: string; kind: "deb" | "rpm" } | undefined;
let update: Update = { state: supported ? "idle" : "unsupported" };
let remoteRequestId = "";
export const updateListeners = new Set<() => void>();
const bundled = releaseCatalog(enNotes, zhNotes, __HERMESH_RELEASE_VERSION__, jaNotes, koNotes, deNotes);
let notes: ReleaseNote[] = bundled;

type Settings = {
  autoDownload: boolean;
  checkedAt: number | null;
  attemptedAt: number | null;
  failures: number;
  snoozedVersion: string;
  snoozedUntil: number;
};
const settingsFile = () => path.join(app.getPath("userData"), "updates.json");
let settings: Settings | undefined;
function prefs(): Settings {
  if (!settings) {
    let saved: Partial<Settings> = {};
    try {
      const value = JSON.parse(fs.readFileSync(settingsFile(), "utf8"));
      if (value && typeof value === "object") saved = value;
    } catch { /* First launch. */ }
    settings = {
      autoDownload: saved.autoDownload !== false,
      checkedAt: typeof saved.checkedAt === "number" ? saved.checkedAt : null,
      attemptedAt: typeof saved.attemptedAt === "number" ? saved.attemptedAt : null,
      failures: typeof saved.failures === "number" ? Math.max(0, saved.failures) : 0,
      snoozedVersion: typeof saved.snoozedVersion === "string" ? saved.snoozedVersion : "",
      snoozedUntil: typeof saved.snoozedUntil === "number" ? saved.snoozedUntil : 0,
    };
  }
  return settings;
}
function save() {
  try {
    fs.mkdirSync(path.dirname(settingsFile()), { recursive: true });
    fs.writeFileSync(settingsFile(), JSON.stringify(prefs()));
  } catch (e) { console.warn("could not save update preferences:", e); }
}

export function setAutoDownload(on: boolean): UpdateInfo {
  prefs().autoDownload = on;
  save();
  if (on && update.state === "available") download();
  else changed();
  return updateInfo();
}

export function snooze() {
  if (update.state !== "ready" && update.state !== "available") return;
  prefs().snoozedVersion = update.version;
  prefs().snoozedUntil = Date.now() + 24 * 60 * 60_000;
  save();
  changed();
}

const approvalBusy = () => signerBusy() || world.pairings.length > 0 || signInPending() || joinInFlight();

export function updateInfo(): UpdateInfo {
  const p = prefs();
  return { version: app.getVersion(), autoDownload: p.autoDownload, checkedAt: p.checkedAt,
    attemptedAt: p.attemptedAt, snoozedVersion: p.snoozedVersion, snoozedUntil: p.snoozedUntil,
    approvalPending: approvalBusy(), notes, update };
}
function apply(e: UpdateEvent): Update {
  update = nextUpdate(update, e);
  if (update.state === "available" || update.state === "downloading" || update.state === "ready") {
    if (update.version) void reportLocalUpdate({ availableVersion: update.version });
  }
  changed();
  if (remoteRequestId && update.state === "ready") {
    tryFinishRemoteUpdate();
  }
  return update;
}
function changed() {
  updateListeners.forEach((f) => f());
  const info = updateInfo();
  for (const w of BrowserWindow.getAllWindows()) w.webContents.send("update", info);
}

let timer: NodeJS.Timeout | undefined;
function delay() {
  const p = prefs();
  return nextCheckDelay(p.checkedAt, p.attemptedAt, p.failures, Date.now());
}
function schedule(minimum = 0) {
  clearTimeout(timer);
  if (!supported || ["unsupported", "downloading", "ready"].includes(update.state)) return;
  timer = setTimeout(() => net.isOnline() ? check() : schedule(5 * 60_000), Math.max(minimum, delay()));
}
/** A wake or online event catches up only if the last successful check is stale. */
export function catchUp() {
  if (update.state !== "checking") schedule(10_000);
}
function failed(reason: "network" | "location" | "download", message: string) {
  prefs().attemptedAt = Date.now();
  prefs().failures++;
  save();
  if (remoteRequestId) {
    const reqId = remoteRequestId;
    remoteRequestId = "";
    void reportLocalUpdate({ requestId: reqId, phase: "failed", error: message });
  }
  apply({ type: "error", reason, message });
  schedule();
}

function tryFinishRemoteUpdate() {
  if (!remoteRequestId || update.state !== "ready") return;
  if (approvalBusy()) return;
  if (platform.token === "linux") {
    const reqId = remoteRequestId;
    remoteRequestId = "";
    void reportLocalUpdate({ requestId: reqId, phase: "failed", error: "Linux package updates require local administrator confirmation." });
    return;
  }
  remoteRequestId = "";
  prepareUpdateQuit();
  autoUpdater.quitAndInstall();
}

function failRemoteRequest(error: string) {
  if (!remoteRequestId) return;
  const reqId = remoteRequestId;
  remoteRequestId = "";
  void reportLocalUpdate({ requestId: reqId, phase: "failed", error });
}

function syncRemoteUpdateRequest() {
  const localMachine = world.machines.find((m) => m.local);
  const req = localMachine?.status?.update;
  if (remoteRequestId && update.state === "ready" && !approvalBusy()) {
    tryFinishRemoteUpdate();
    return;
  }
  if (!req || req.phase !== "updating" || !req.requestId || req.requestId === remoteRequestId) return;
  if (world.status?.version && newer(app.getVersion(), world.status.version)) {
    restartStaleDaemon();
    return;
  }
  if (req.availableVersion && !newer(req.availableVersion, app.getVersion())) return;
  if (!supported || platform.token === "linux") {
    void reportLocalUpdate({ requestId: req.requestId, phase: "failed", error: "Remote self-update is not supported for this desktop installation." });
    return;
  }
  remoteRequestId = req.requestId;
  if (update.state === "ready") {
    tryFinishRemoteUpdate();
  } else if (update.state === "available") {
    download();
  } else if (update.state === "idle" || update.state === "current" || update.state === "error") {
    void check(true);
  }
}

export function startUpdater() {
  let pending = updateInfo().approvalPending;
  let hadDaemon = world.status !== null;
  worldListeners.add(() => {
    const hasDaemon = world.status !== null;
    if (hasDaemon && !hadDaemon && (update.state === "available" || update.state === "downloading" || update.state === "ready") && update.version) {
      void reportLocalUpdate({ availableVersion: update.version });
    }
    hadDaemon = hasDaemon;
    restartStaleDaemon();
    syncRemoteUpdateRequest();
    const next = updateInfo().approvalPending;
    if (pending !== next) { pending = next; changed(); }
  });
  signerListeners.add(changed);
  if (!supported) return;
  // Windows: set to the downloaded package's folder (startDownload).
  if (platform.token === "mac") {
    try { autoUpdater.setFeedURL({ url: feedURL, serverType: "json" }); }
    catch (e) { console.warn("updates off:", e); update = { state: "unsupported" }; return; }
  }
  autoUpdater.on("update-available", () => apply({ type: "download" }));
  autoUpdater.on("update-downloaded", (_e, _notes, name) => {
    prefs().failures = 0;
    save();
    apply({ type: "downloaded", version: name || ("version" in update ? update.version : "") });
    clearTimeout(timer);
  });
  autoUpdater.on("update-not-available", () => {
    prefs().failures = 0;
    save();
    failRemoteRequest("Update package is not available yet.");
    apply({ type: "not-available" });
    schedule();
  });
  autoUpdater.on("error", (e) => {
    console.warn("update:", e);
    if (update.state !== "ready") failed(squirrelFailure(e.message), e.message);
  });
  schedule(30_000);
  powerMonitor.on("resume", catchUp);
  let online = net.isOnline();
  setInterval(() => {
    const next = net.isOnline();
    if (next && !online) catchUp();
    online = next;
  }, 60_000);
}

/** Manual checks bypass freshness and backoff; concurrent calls share the active operation. */
export async function check(forceDownload = false) {
  if (["unsupported", "checking", "downloading", "ready"].includes(update.state)) return;
  clearTimeout(timer);
  prefs().attemptedAt = Date.now();
  apply({ type: "check" });
  try {
    const res = await net.fetch(feedURL, { cache: "no-store", signal: AbortSignal.timeout(30_000) });
    if (!res.ok && res.status !== 404) throw new Error(`${feedURL}: HTTP ${res.status}`);
    const body = res.status === 404 ? "" : await res.text();
    if (body && platform.token !== "mac") await verifyFeed(body);
    const feed = body ? JSON.parse(body) : { currentRelease: "" };
    if (typeof feed.currentRelease !== "string") throw new Error("Invalid update feed: currentRelease is missing");
    if (platform.token === "win") windowsPackage = feed.package;
    if (platform.token === "linux") linuxPackages = feed.packages;
    const remoteNotes = feedNotes(feed.hermeshNotes);
    notes = [...remoteNotes, ...bundled.filter((n) => !remoteNotes.some((r) => r.version === n.version))];
    prefs().checkedAt = Date.now();
    const next = apply({ type: "feed", latest: feed.currentRelease, current: app.getVersion(), autoDownload: forceDownload || Boolean(remoteRequestId) || prefs().autoDownload });
    if (next.state !== "downloading") prefs().failures = 0;
    save();
    if (next.state === "downloading") {
      startDownload();
    } else {
      if (remoteRequestId && next.state !== "ready") {
        if (world.status?.version && newer(app.getVersion(), world.status.version)) {
          remoteRequestId = "";
          restartStaleDaemon();
        } else {
          failRemoteRequest("Update package is not available yet.");
        }
      }
      schedule();
    }
  } catch (e) {
    console.warn("update check:", e);
    failed("network", e instanceof Error ? e.message : String(e));
  }
}
function startDownload() {
  const fail = (e: unknown) => failed("download", e instanceof Error ? e.message : String(e));
  if (platform.token === "mac") {
    try { autoUpdater.checkForUpdates(); }
    catch (e) { fail(e); }
    return;
  }
  if (platform.token === "linux") {
    const version = "version" in update ? update.version : "";
    void downloadLinuxPackage().then(() => {
      prefs().failures = 0;
      save();
      apply({ type: "downloaded", version });
      clearTimeout(timer);
    }).catch(fail);
    return;
  }
  void downloadPackage().then((dir) => {
    autoUpdater.setFeedURL({ url: dir });
    autoUpdater.checkForUpdates();
  }).catch(fail);
}

/** The package manager here: Debian's (dpkg), else an .rpm one. */
const linuxKind = (): "deb" | "rpm" => (fs.existsSync("/usr/bin/dpkg") ? "deb" : "rpm");

/** Downloads this system's package of the Linux feed; its hash must be the feed's. */
async function downloadLinuxPackage() {
  const kind = linuxKind();
  const p = linuxPackages?.[kind];
  if (!p || !/^[0-9a-f]{64}$/.test(p.sha256)) throw new Error(`Invalid update feed: no .${kind} package`);
  const dir = path.join(app.getPath("userData"), "update");
  fs.rmSync(dir, { recursive: true, force: true });
  fs.mkdirSync(dir, { recursive: true });
  const file = path.join(dir, `Hermesh.${kind}`);
  const res = await net.fetch(p.url, { cache: "no-store" });
  if (!res.ok || !res.body) throw new Error(`${p.url}: HTTP ${res.status}`);
  const hash = createHash("sha256");
  const body = Readable.fromWeb(res.body as import("node:stream/web").ReadableStream);
  body.on("data", (chunk: Buffer) => hash.update(chunk));
  await pipeline(body, fs.createWriteStream(file));
  if (hash.digest("hex") !== p.sha256) throw new Error(`${p.url}: not the package the feed names`);
  linuxDownloaded = { file, kind };
}

/** Installs the downloaded package with the administrator's consent, then starts the new app. */
function installLinuxPackage() {
  const d = linuxDownloaded;
  if (!d) return;
  const manager = d.kind === "deb" ? ["apt-get", "install", "-y", "--allow-downgrades", d.file] : fs.existsSync("/usr/bin/dnf") ? ["dnf", "install", "-y", d.file] : ["zypper", "--non-interactive", "install", "--allow-unsigned-rpm", d.file];
  execFile("pkexec", manager, (err, _out, stderr) => {
    if (err) return failed("download", stderr.trim() || err.message);
    app.relaunch();
    app.exit(0);
  });
}

/** The Windows feed, signed by the release key (.sig: openssl's DER signature), or an error. */
async function verifyFeed(body: string) {
  const res = await net.fetch(`${feedURL}.sig`, { cache: "no-store", signal: AbortSignal.timeout(30_000) });
  if (!res.ok) throw new Error(`${feedURL}.sig: HTTP ${res.status}`);
  if (!verify("sha256", Buffer.from(body), __HERMESH_RELEASE_PUBKEY__, Buffer.from(await res.arrayBuffer()))) {
    throw new Error("The update feed is not signed by the release key");
  }
}

/**
 * Downloads the Windows feed's package into a folder of its own, with its
 * RELEASES, as Squirrel reads an update from a folder; its hash must be
 * the feed's.
 */
async function downloadPackage(): Promise<string> {
  const p = windowsPackage;
  const name = p?.releases.split(/\s+/)[1];
  if (!p || !name || !/^[\w.-]+\.nupkg$/.test(name)) throw new Error("Invalid update feed: package is missing");
  const dir = path.join(app.getPath("userData"), "update");
  fs.rmSync(dir, { recursive: true, force: true });
  fs.mkdirSync(dir, { recursive: true });
  const res = await net.fetch(p.url, { cache: "no-store" });
  if (!res.ok || !res.body) throw new Error(`${p.url}: HTTP ${res.status}`);
  const hash = createHash("sha256");
  const body = Readable.fromWeb(res.body as import("node:stream/web").ReadableStream);
  body.on("data", (chunk: Buffer) => hash.update(chunk));
  await pipeline(body, fs.createWriteStream(path.join(dir, name)));
  if (hash.digest("hex") !== p.sha256) throw new Error(`${p.url}: not the package the feed names`);
  fs.writeFileSync(path.join(dir, "RELEASES"), p.releases);
  return dir;
}
export function download() {
  if (update.state !== "available") return;
  clearTimeout(timer);
  apply({ type: "download" });
  startDownload();
}
export function openUpdates(manual = false) {
  showUpdates();
  if (manual || update.state === "idle") void check();
}
export function returnToApproval() {
  if (signerBusy()) showSigner();
  else if (world.pairings[0]) command(`pairing:${world.pairings[0].code}`);
}
/** Recheck the live guard even when Restart to Update came from a native menu. */
export function install() {
  if (update.state !== "ready") return;
  if (updateInfo().approvalPending) { showUpdates(); changed(); return; }
  if (platform.token === "linux") return installLinuxPackage();
  prepareUpdateQuit();
  autoUpdater.quitAndInstall();
}

// --- hermeshd after an update ---

// hermeshd is a LaunchAgent and keeps running while the app is replaced,
// so a new app may find the previous version's daemon: restart it, once,
// to run the binary and plist now in the bundle. Not during a turn on this Mac: the
// restart would end it (the sessions themselves survive), so it waits for
// them to finish. It looks again 30 s after first seeing the old version,
// once the app has heard about the sessions too.
let daemonRestart: "no" | "soon" | "cooldown" = "no";

function staleDaemon(): string | undefined {
  if (approvalBusy()) return undefined;
  const st = world.status;
  if (!st?.version || st.version === app.getVersion()) return undefined;
  const localUpd = world.machines.find((m) => m.local)?.status?.update;
  if (localUpd?.phase === "updating" && localUpd.immediate) return st.version;
  const busy = world.sessions.some(
    (s) =>
      s.machineId === st.localMachineId &&
      !(s.status === SessionStatus.QUEUED && s.queueHeld) &&
      [SessionStatus.QUEUED, SessionStatus.PREPARING, SessionStatus.RUNNING, SessionStatus.WAITING_INPUT].includes(s.status),
  );
  return busy ? undefined : st.version;
}

function restartStaleDaemon() {
  if (daemonRestart !== "no" || !staleDaemon()) return;
  daemonRestart = "soon";
  const localUpd = world.machines.find((m) => m.local)?.status?.update;
  const waitMs = localUpd?.phase === "updating" ? 1_500 : 30_000;
  setTimeout(() => {
    const v = staleDaemon();
    if (!v) {
      daemonRestart = "no";
      return;
    }
    platform.restartDaemon(`hermeshd ${v} with Hermesh ${app.getVersion()}`);
    daemonRestart = "cooldown";
    setTimeout(() => {
      daemonRestart = "no";
      restartStaleDaemon();
    }, 120_000).unref();
  }, waitMs);
}
