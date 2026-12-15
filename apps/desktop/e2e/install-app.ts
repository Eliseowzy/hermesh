import { _electron as electron, test, type ElectronApplication } from "@playwright/test";
import fs from "node:fs";
import path from "node:path";
import { background, fixture } from "./app";

export type Hook = {
  installTest: {
    dialogs: { message: string; detail: string; buttons: string[]; defaultId: number; cancelId: number }[];
    loginItems: unknown[];
    launchctl: string[][];
    protocols: string[];
    moved: number;
    respond(response: number): void;
    feedFails: boolean;
    latest: string;
    feedRequests: number;
    holdFeed: boolean;
    downloads: number;
    installs: number;
    advance(ms: number): Promise<void>;
    signing(on: boolean): void;
    signerSignals: string[];
    online: boolean;
    badNotes: boolean;
    longNotes: boolean;
    links: string[];
    hasLid: boolean;
    powerStatus: "not-registered" | "enabled" | "requires-approval";
    powerOnApproval: "enabled" | "requires-approval";
    daemonStatus: "enabled" | "requires-approval";
  };
};
const instances: { app: ElectronApplication; home: string; closed: boolean }[] = [];

async function forceCloseInstance(instance: { app: ElectronApplication; closed: boolean }) {
  if (instance.closed) return;
  const proc = instance.app.process();
  const exited = new Promise<void>((resolve) => {
    if (instance.closed || proc.exitCode !== null) {
      resolve();
      return;
    }
    instance.app.once("close", () => resolve());
    proc.once("exit", () => resolve());
  });
  await instance.app
    .evaluate(({ app }) => {
      setImmediate(() => app.exit(0));
    })
    .catch(() => {});
  const killTimer = setTimeout(() => {
    try {
      proc.kill("SIGKILL");
    } catch {
      // Already exited.
    }
  }, 3_000);
  await exited;
  clearTimeout(killTimer);
  instance.closed = true;
}

test.afterEach(async () => {
  for (const instance of instances.splice(0)) {
    await forceCloseInstance(instance);
    fs.rmSync(instance.home, { recursive: true, force: true });
  }
});

export async function installer(
  inApplications = false,
  move: "success" | "cancel" | "error" = "success",
  // prefs: preferences.json as an older app left it (no launchAtLogin: migrated when the app starts); launchAtLogin off otherwise.
  options: {
    autoDownload?: boolean;
    checkedAt?: number;
    failures?: number;
    attemptedAt?: number;
    wasOpenedAtLogin?: boolean;
    launchAtLogin?: boolean;
    hasLid?: boolean;
    powerOnApproval?: "enabled" | "requires-approval";
    prefs?: Record<string, unknown>;
    /** hermeshd's socket, the fixture's otherwise (daemonSocket points the app at another later). */
    socket?: string;
    /** Whether Login Items lets hermeshd run; launchd starts it only then. */
    daemonStatus?: "enabled" | "requires-approval";
  } = {},
) {
  // Keep the daemon socket below macOS's Unix-domain socket path limit.
  const home = fs.mkdtempSync("/tmp/hminst-");
  const data = path.join(home, "Library", "Application Support", "Hermesh");
  fs.mkdirSync(path.join(data, "run"), { recursive: true });
  fs.symlinkSync(options.socket ?? fixture.socket, path.join(data, "run", "hermeshd.sock"));
  fs.mkdirSync(path.join(data, "desktop"));
  fs.writeFileSync(path.join(data, "desktop", "preferences.json"), JSON.stringify(options.prefs ?? { language: "zh-CN", launchAtLogin: options.launchAtLogin ?? false }));
  fs.writeFileSync(path.join(data, "desktop", "updates.json"), JSON.stringify(options));
  const entry = path.join(process.env.HERMESH_DESKTOP_OUT || path.join(import.meta.dirname, "..", "out"), "main", "index.js");
  const bootstrap = path.join(home, "start.cjs");
  fs.writeFileSync(bootstrap, `
    const { app, autoUpdater, dialog, net, shell } = require("electron");
    const config = ${JSON.stringify({ home, entry, inApplications, move, wasOpenedAtLogin: options.wasOpenedAtLogin === true, hasLid: options.hasLid ?? true, powerOnApproval: options.powerOnApproval ?? "enabled", daemonStatus: options.daemonStatus ?? "enabled" })};
    require("node:os").homedir = () => config.home;
    delete process.env.HERMESH_DATA_DIR;
    delete process.env.HERMESH_SOCKET;
    Object.defineProperty(app, "isPackaged", { get: () => true });
    const state = globalThis.installTest = { dialogs: [], loginItems: [], launchctl: [], protocols: [], moved: 0, feedFails: false, latest: "0.0.0", feedRequests: 0, holdFeed: false, downloads: 0, installs: 0, signerSignals: [], online: true, badNotes: false, longNotes: false, links: [], hasLid: config.hasLid, powerStatus: "not-registered", powerOnApproval: config.powerOnApproval, daemonStatus: config.daemonStatus };
    net.isOnline = () => state.online;
    shell.openExternal = async (url) => { state.links.push(url); };
    // Advance only long scheduling timers; daemon polling and renderer clocks remain real.
    const realTimeout = global.setTimeout, realClear = global.clearTimeout;
    const realNow = Date.now;
    let now = realNow();
    Date.now = () => now;
    const timers = new Map();
    global.setTimeout = (fn, ms, ...args) => {
      if (!Number.isFinite(ms) || ms < 5000) return realTimeout(fn, ms, ...args);
      const handle = { fake: true, unref() { return this; } };
      timers.set(handle, { at: now + ms, fn, args });
      return handle;
    };
    global.clearTimeout = (handle) => timers.delete(handle) || realClear(handle);
    const realInterval = global.setInterval;
    global.setInterval = (fn, ms, ...args) => ms < 60000 ? realInterval(fn, ms, ...args) : global.setTimeout(function tick() { fn(...args); global.setTimeout(tick, ms); }, ms);
    state.advance = async (ms) => {
      const end = now + ms;
      for (let i = 0; i < 500; i++) {
        const next = [...timers].sort((a,b) => a[1].at - b[1].at)[0];
        if (!next || next[1].at > end) break;
        now = next[1].at;
        timers.delete(next[0]);
        next[1].fn(...next[1].args);
        await new Promise((r) => realTimeout(r, 20));
      }
      now = end;
      await new Promise((r) => realTimeout(r, 20));
    };
    // A signer subprocess boundary, carrying the same busy bit as the real Swift signer.
    const { EventEmitter } = require("node:events");
    const { PassThrough } = require("node:stream");
    const fs = require("node:fs"), cp = require("node:child_process");
    const exists = fs.existsSync, spawn = cp.spawn, execFile = cp.execFile;
    // launchd: a job booted out is still there for one look, while it exits; kill SIGTERM stops its pid.
    let looksUntilGone = Infinity;
    let daemonPid = 4242;
    cp.execFile = (bin, ...args) => {
      if (bin === "/usr/sbin/ioreg") {
        const stdout = state.hasLid ? '  |   "AppleClamshellState" = No\\n' : "";
        const callback = args.at(-1);
        if (typeof callback === "function") setImmediate(() => callback(null, stdout, ""));
        return new EventEmitter();
      }
      if (bin !== "launchctl") return execFile(bin, ...args);
      const [argv] = args;
      state.launchctl.push(argv);
      if (argv[0] === "bootout") { looksUntilGone = 1; daemonPid = 0; }
      if (argv[0] === "kill") daemonPid = 0;
      const refused = argv[0] === "kickstart" && state.daemonStatus !== "enabled";
      if (argv[0] === "kickstart" && !refused) { looksUntilGone = Infinity; daemonPid = 4242; }
      const gone = refused || (argv[0] === "print" && looksUntilGone-- <= 0);
      const stdout = argv[0] === "print" ? (daemonPid ? "\\tpid = " + daemonPid + "\\n\\tstate = running\\n" : "\\tstate = not running\\n") : "";
      const callback = args.at(-1);
      if (typeof callback === "function") setImmediate(() => callback(gone ? new Error("not loaded") : null, stdout, ""));
      return new EventEmitter();
    };
    fs.existsSync = (p) => String(p).endsWith("/HermeshSigner") || exists(p);
    cp.spawn = (bin, ...args) => {
      if (!String(bin).endsWith("/HermeshSigner")) return spawn(bin, ...args);
      const child = new EventEmitter();
      child.stdout = new PassThrough();
      child.kill = (signal) => { state.signerSignals.push(signal); return true; };
      state.signing = (on) => child.stdout.write("HERMESH_SIGNER_BUSY=" + (on ? 1 : 0) + "\\n");
      setImmediate(() => state.signing(false));
      return child;
    };
    app.getVersion = () => "1.0.0";
    app.isInApplicationsFolder = () => config.inApplications;
    dialog.showMessageBox = (options) => {
      state.dialogs.push(options);
      return new Promise((resolve) => { state.respond = (response) => resolve({ response, checkboxChecked: false }); });
    };
    app.moveToApplicationsFolder = () => {
      state.moved++;
      if (config.move === "error") throw new Error("The copy failed");
      if (config.move === "cancel") return false;
      setImmediate(() => app.quit());
      return true;
    };
    app.setLoginItemSettings = (options) => {
      state.loginItems.push(options);
      if (options && options.serviceName === "com.hermesh.app.power.plist") {
        state.powerStatus = options.openAtLogin ? state.powerOnApproval : "not-registered";
      }
    };
    app.getLoginItemSettings = (options) => {
      if (options && options.serviceName === "com.hermesh.app.power.plist") {
        return { status: state.powerStatus, wasOpenedAtLogin: false };
      }
      if (options && options.serviceName === "com.hermesh.app.daemon.plist") {
        return { status: state.daemonStatus, wasOpenedAtLogin: false };
      }
      return { status: "not-registered", wasOpenedAtLogin: config.wasOpenedAtLogin };
    };
    app.setAsDefaultProtocolClient = (scheme) => { state.protocols.push(scheme); return true; };
    autoUpdater.setFeedURL = () => {};
    autoUpdater.checkForUpdates = () => { state.downloads++; autoUpdater.emit("update-available"); };
    autoUpdater.quitAndInstall = () => { state.installs++; };
    const fetch = net.fetch.bind(net);
    net.fetch = async (url, ...args) => {
      if (!String(url).includes("/RELEASES-darwin-")) return fetch(url, ...args);
      state.feedRequests++;
      while (state.holdFeed) await new Promise((r) => realTimeout(r, 10));
      const summary = { improvements: ["Read update highlights in Hermesh."], fixes: [] };
      const zh = { improvements: ["在 Hermesh 中阅读更新摘要。"], fixes: [] };
      if (state.longNotes) {
        summary.improvements = zh.improvements = Array.from({ length: 5 }, (_, i) => (i + 1) + ". " + "Improved update reliability and responsiveness. ".repeat(16));
      }
      return new Response(JSON.stringify({ currentRelease: state.latest, hermeshNotes: state.badNotes ? null : [
        { version: state.latest, summary: { en: summary, "zh-CN": zh } },
        { version: "1.1.0", summary: { en: summary, "zh-CN": zh } }
      ] }), { status: state.feedFails ? 503 : 200 });
    };
    require("node:module").syncBuiltinESMExports();
    import(require("node:url").pathToFileURL(config.entry).href);
  `);
  const app = await electron.launch({ args: ["-r", background, bootstrap] });
  const instance = { app, home, closed: false };
  app.on("close", () => { instance.closed = true; });
  instances.push(instance);
  return app;
}

/** Points an installed app at another hermeshd, as one that started there. */
export function daemonSocket(app: ElectronApplication, socket: string) {
  const at = path.join(instances.find((i) => i.app === app)!.home, "Library", "Application Support", "Hermesh", "run", "hermeshd.sock");
  fs.rmSync(at, { force: true });
  fs.symlinkSync(socket, at);
}

export async function restartInstaller(app: ElectronApplication) {
  const instance = instances.find((i) => i.app === app)!;
  await forceCloseInstance(instance);
  const next = await electron.launch({ args: ["-r", background, path.join(instance.home, "start.cjs")] });
  instance.app = next;
  instance.closed = false;
  next.on("close", () => { instance.closed = true; });
  return next;
}
