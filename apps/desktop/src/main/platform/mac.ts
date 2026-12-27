import { app, shell } from "electron";
import { execFile } from "node:child_process";
import fs from "node:fs";
import os from "node:os";
import path from "node:path";
import { promisify } from "node:util";
import type { TerminalCommand } from "../../shared/bridge";
import { windowBackgroundOf } from "../../shared/appearance";
import { chooseMacTerminal, parseRunningBundleIds } from "../../shared/terminal";
import { i18n } from "../../shared/i18n";
import { settleInApplications } from "../install";
import { activePalette } from "../notify";
import { testDataDir } from "../paths";
import { signerWatching, wakeSigner } from "../signer";
import { formatPosixProxyLines, type Platform, type TerminalProxyEnv, type WindowKind } from "./types";

// The installed app runs hermeshd as a LaunchAgent (its plist in
// Contents/Library/LaunchAgents, with RunAtLoad=false and KeepAlive only on
// non-zero exit), so the app controls when it starts and stops while keeping
// crash recovery, TCC attribution, and seamless updates. Development and test
// runs use a daemon of their own, and must not register the Electron binary to
// start at login. Nor does a packaged app pointed at another daemon
// (HERMESH_DATA_DIR, as tests do).
const installed = app.isPackaged && process.platform === "darwin" && !process.env.HERMESH_DATA_DIR && !testDataDir;
const agent = { type: "agentService", serviceName: "com.hermesh.app.daemon.plist" } as const;
const powerDaemon = { type: "daemonService", serviceName: "com.hermesh.app.power.plist" } as const;
const daemonJob = () => `gui/${process.getuid?.()}/com.hermesh.app.daemon`;
let devLoginItem = false;
let devLidSleep = false;
let lidSupported: boolean | undefined;

function detectLid(): Promise<boolean> {
  if (lidSupported !== undefined) return Promise.resolve(lidSupported);
  if (!app.isPackaged && process.env.HERMESH_TEST_HAS_LID !== undefined) {
    lidSupported = process.env.HERMESH_TEST_HAS_LID === "1";
    return Promise.resolve(lidSupported);
  }
  return new Promise<boolean>((resolve) => {
    execFile("/usr/sbin/ioreg", ["-r", "-k", "AppleClamshellState", "-d", "4"], { timeout: 2_000 }, (_err, stdout) => {
      lidSupported = String(stdout ?? "").includes('"AppleClamshellState"');
      resolve(lidSupported);
    });
  });
}

function launchctl(args: string[]): Promise<{ ok: boolean; stdout: string; stderr: string }> {
  return new Promise((resolve) => {
    execFile("launchctl", args, (err, stdout, stderr) => resolve({ ok: !err, stdout: String(stdout ?? ""), stderr: String(stderr ?? "") }));
  });
}

const pause = (ms: number) => new Promise((resolve) => setTimeout(resolve, ms));
// Which start of hermeshd is the latest: a newer one, or a stop, ends an older one's tries.
let starts = 0;

/**
 * Starts hermeshd's job, which launchd may still be loading, or not run until the owner allows it
 * in Login Items. Back once it started or after 3 s; until it does start, it is tried behind
 * (RunAtLoad is false: nothing else starts it, not even allowing it).
 */
async function kickstartDaemon() {
  const turn = ++starts;
  const kick = () => launchctl(["kickstart", daemonJob()]);
  let r = await kick();
  for (let i = 0; i < 15 && !r.ok && turn === starts && !mac.daemonNeedsApproval(); i++) {
    await pause(200);
    r = await kick();
  }
  if (r.ok || turn !== starts) return;
  console.warn("hermeshd not started, trying on:", mac.daemonNeedsApproval() ? "not allowed in Login Items" : r.stderr.trim());
  void (async () => {
    for (;;) {
      await pause(2_000);
      if (turn !== starts) return;
      if (!mac.daemonNeedsApproval() && (await kick()).ok) return;
    }
  })();
}

// The CLIs that come with the Claude and ChatGPT (Codex) desktop apps, after
// the person's own PATH, as hermeshd finds them: for those who have only the app.
const appCLIs = String.raw`path+=(~/.local/bin(N) ~/Library/Application\ Support/Claude/claude-code/*/*/claude.app/Contents/MacOS/claude(Nn[-1]:h) {,~}/Applications/{ChatGPT.app/Contents/Resources/codex-cli/bin,Codex.app/Contents/Resources}/codex(N:h))`;

export const mac: Platform = {
  token: "mac",
  installed,
  material: true,

  /** The installed app runs from the Applications folder (install.ts). */
  async settle() {
    const ok = installed ? await settleInApplications() : true;
    if (ok) await detectLid();
    return ok;
  },

  installerEvent() {
    return false;
  },

  registerLinks() {
    if (app.isPackaged) app.setAsDefaultProtocolClient("hermesh");
  },

  registerDaemon() {
    if (!installed) return;
    app.setLoginItemSettings({ ...agent, openAtLogin: true });
    void kickstartDaemon();
  },

  async startDaemon() {
    if (!installed) return;
    app.setLoginItemSettings({ ...agent, openAtLogin: true });
    await kickstartDaemon();
  },

  async stopDaemon() {
    if (!installed) return;
    starts++;
    const job = daemonJob();
    await launchctl(["kill", "SIGTERM", job]);
    const deadline = Date.now() + 5_000;
    while (Date.now() < deadline) {
      const r = await launchctl(["print", job]);
      if (!r.ok || !/^\s*pid = \d+/m.test(r.stdout)) return;
      await new Promise((res) => setTimeout(res, 150));
    }
    // Fallback if hermeshd did not exit after SIGTERM.
    await launchctl(["bootout", job]);
  },

  /**
   * Restarts the LaunchAgent from the bundle, plist included. launchd keeps a job as it
   * loaded it: a kickstart would run the new binary under the old plist. Booting the job
   * out (SIGTERM) leaves it registered and allowed, and registering again loads the plist;
   * kickstart then starts it (RunAtLoad is false).
   */
  restartDaemon(why) {
    if (!installed) return;
    console.warn(`restarting hermeshd: ${why}`);
    starts++;
    const job = daemonJob();
    const deadline = Date.now() + 15_000; // launchd kills it 5 s after the SIGTERM
    // SMAppService-submitted jobs reject `launchctl bootout`; unregistering
    // through SMAppService first cleanly unloads the old job and plist so
    // re-registering picks up the new bundle's binary and HERMESH_APP_VERSION.
    try {
      app.setLoginItemSettings({ ...agent, openAtLogin: false });
    } catch (e) {
      console.warn("unregistering hermeshd:", e);
    }
    const whenGone = () => execFile("launchctl", ["print", job], (notLoaded) => {
      if (notLoaded) {
        app.setLoginItemSettings({ ...agent, openAtLogin: true });
        void kickstartDaemon();
      } else if (Date.now() < deadline) setTimeout(whenGone, 200);
      else {
        app.setLoginItemSettings({ ...agent, openAtLogin: true });
        execFile("launchctl", ["kickstart", "-k", job], (err) => err && console.warn("restarting hermeshd:", err));
      }
    });
    execFile("launchctl", ["bootout", job], () => whenGone());
  },

  /** The owner turned hermeshd off in System Settings › Login Items (or never allowed it): it does not run until they do. */
  daemonNeedsApproval() {
    return installed && app.getLoginItemSettings(agent).status === "requires-approval";
  },

  loginItem() {
    if (!installed) return { on: devLoginItem, needsApproval: false };
    const { status } = app.getLoginItemSettings({ type: "mainAppService" });
    return { on: status === "enabled" || status === "requires-approval", needsApproval: status === "requires-approval" };
  },

  setLoginItem(on) {
    if (installed) app.setLoginItemSettings({ type: "mainAppService", openAtLogin: on });
    else devLoginItem = on;
    return mac.loginItem();
  },

  lidSleep() {
    if (!lidSupported) return { supported: false, on: false, needsApproval: false };
    if (!installed) return { supported: true, on: devLidSleep, needsApproval: false };
    try {
      const { status } = app.getLoginItemSettings(powerDaemon);
      return { supported: true, on: status === "enabled" || status === "requires-approval", needsApproval: status === "requires-approval" };
    } catch {
      return { supported: true, on: false, needsApproval: false };
    }
  },

  setLidSleep(on) {
    if (!lidSupported) return { supported: false, on: false, needsApproval: false };
    if (installed) {
      try {
        app.setLoginItemSettings({ ...powerDaemon, openAtLogin: on });
      } catch (e) {
        console.warn("setting power daemon:", e);
      }
    } else {
      devLidSleep = on;
    }
    return mac.lidSleep();
  },

  /** Opened at login: the app starts in the menu bar only, without its window. */
  openedAtLogin() {
    return installed && app.getLoginItemSettings().wasOpenedAtLogin;
  },

  openLoginItems() {
    shell.openExternal("x-apple.systempreferences:com.apple.LoginItems-Settings.extension");
  },

  // The signer (Hermesh Signer.app) holds the root key and shows what is
  // signed; it speaks the app's language (-AppleLanguages, as macOS reads it).
  signer(language) {
    const bin = !app.isPackaged ? process.env.HERMESH_SIGNER || undefined : path.join(process.resourcesPath, "..", "Helpers", "Hermesh Signer.app", "Contents", "MacOS", "HermeshSigner");
    const names: Record<string, string> = { en: "en", "zh-CN": "zh-Hans", ja: "ja", ko: "ko", de: "de" };
    return bin ? { bin, args: ["-AppleLanguages", `(${names[language] ?? "en"})`] } : undefined;
  },

  // The signer is the app's child (signer.ts), or an external/test one already watching hermeshd.
  async readySigner() {
    if (await signerWatching(200)) return;
    wakeSigner();
    const bin = mac.signer("en")?.bin;
    const wait = bin && fs.existsSync(bin) ? 10_000 : 1_000;
    if (!(await signerWatching(wait))) throw new Error(i18n.t("main:signer.notRunning"));
  },
  startSigner() {},

  // The signer comes and goes with the app.
  async signerUpdate() {
    return undefined;
  },
  async updateSigner() {},

  // Elevation is never silent on a Mac: Touch ID or the password, each time.
  async elevatesSilently() {
    return false;
  },
  openElevationSettings() {},

  runInTerminal(c: TerminalCommand, command: string, proxyEnv?: TerminalProxyEnv) {
    if (c === "antigravityLogin" && app.isPackaged) {
      const bin = path.join(process.resourcesPath, "..", "Helpers", "hermesh");
      command = `'${bin.replaceAll("'", "'\\''")}' agent login antigravity`;
    }
    // A .command file opens in Terminal and runs there, in the person's login shell.
    const dir = path.join(os.homedir(), "Library", "Caches", "Hermesh");
    fs.mkdirSync(dir, { recursive: true });
    const file = path.join(dir, `${c}.command`);
    fs.writeFileSync(file, `#!/bin/zsh -l\n${appCLIs}\n${formatPosixProxyLines(proxyEnv)}${command}\nexec "\${SHELL:-/bin/zsh}" -l\n`, { mode: 0o700 });
    shell.openPath(file);
  },

  openFolder(dir, to) {
    if (!fs.statSync(dir, { throwIfNoEntry: false })?.isDirectory()) return;
    if (to === "files") {
      execFile("open", ["-a", "Finder", dir]);
      return;
    }
    execFile("/usr/bin/lsappinfo", ["list"], { timeout: 1500 }, (_err, stdout) => {
      const running = parseRunningBundleIds(typeof stdout === "string" ? stdout : "");
      const terminalApp = chooseMacTerminal(os.homedir(), running, (p) => fs.existsSync(p));
      execFile("open", ["-a", terminalApp, dir]);
    });
  },

  openProcessMonitor() {
    void shell.openPath("/System/Applications/Utilities/Activity Monitor.app");
  },

  async computerName() {
    try {
      const { stdout } = await promisify(execFile)("/usr/sbin/scutil", ["--get", "ComputerName"]);
      if (stdout.trim()) return stdout.trim();
    } catch {
      // Fall back to the host name.
    }
    return os.hostname().replace(/\.local$/, "");
  },

  frame(kind: WindowKind) {
    const palette = activePalette();
    const backgroundColor = windowBackgroundOf(palette);
    switch (kind) {
      case "panel":
        return { type: "panel", vibrancy: "popover", visualEffectState: "active", backgroundColor: "#00000000" };
      case "auxiliary":
        return { titleBarStyle: "hiddenInset", trafficLightPosition: { x: 12, y: 15 }, backgroundColor };
      default:
        // Always initialize with sidebar vibrancy and a transparent backing store so Electron
        // marks NSWindow non-opaque and clears damaged tiles per frame; applyMaterial immediately
        // turns vibrancy off and sets the solid background before show() for matte palettes.
        return {
          titleBarStyle: "hiddenInset",
          trafficLightPosition: kind === "onboarding" ? { x: 24, y: 24 } : { x: 12, y: 15 },
          vibrancy: "sidebar",
          visualEffectState: "followWindow",
          backgroundColor: "#00000000",
        };
    }
  },

  applyMaterial(win, glass, backgroundColor) {
    win.setVibrancy(glass ? "sidebar" : null);
    win.setBackgroundColor(glass ? "#00000000" : backgroundColor);
  },

  placeButtons(win, kind) {
    // The traffic lights sit on the middle of the main window's 44 px top band.
    win.setWindowButtonPosition(kind === "main" ? { x: 12, y: 15 } : { x: 24, y: 24 });
  },

  grow(win, bounds) {
    win.setBounds(bounds, true);
  },
};
