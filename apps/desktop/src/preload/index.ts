import { contextBridge, ipcRenderer, webFrame, webUtils } from "electron";
import type { DaemonInfo } from "../shared/daemon";
import type { Language } from "../shared/i18n";
import type { Appearance, Bridge, Command, ComputerPermission, DarkPalette, LightPalette, MenuItem, MenuState, Preferences, ScreenStreamEvent, TerminalCommand, TrayAction, TrayView } from "../shared/bridge";
import type { UpdateInfo } from "../shared/update";

// The only things the page gets from outside its sandbox. Data comes from
// hermeshd through app://hermesh/api (see main/gateway.ts).
const arg = (name: string) => process.argv.find((a) => a.startsWith(`--hermesh-${name}=`))?.split("=").slice(1).join("=") ?? "";

const listen = <T>(channel: string, cb: (v: T) => void) => {
  const h = (_: unknown, v: T) => cb(v);
  ipcRenderer.on(channel, h);
  return () => {
    ipcRenderer.removeListener(channel, h);
  };
};

// A main-process call that answers { value } or { error } (a message for the person).
async function ask<T>(channel: string, ...args: unknown[]): Promise<T> {
  const r = await ipcRenderer.invoke(channel, ...args);
  if (r?.error !== undefined) throw new Error(r.error);
  return r?.value as T;
}

const linkListeners = new Set<(url: string, another: boolean) => void>();
const deliverLinks = () => {
  if (linkListeners.size === 0) return;
  void ask<{ url: string; another: boolean }[]>("take-links").then((links) => links.forEach(({ url, another }) => [...linkListeners].forEach((cb) => cb(url, another))));
};
ipcRenderer.on("link", deliverLinks);

const bridge: Bridge = {
  platform: process.platform,
  material: arg("material") === "1",
  userName: arg("user"),
  version: arg("version"),
  language: arg("lang") as Language,
  appearance: (arg("appearance") || "system") as Appearance,
  preferredLight: (arg("preferred-light") || "light") as LightPalette,
  preferredDark: (arg("preferred-dark") || "dark") as DarkPalette,
  macos: process.platform === "darwin" ? Number.parseInt(process.getSystemVersion(), 10) : 0,
  ...(process.platform === "darwin" && Number.parseInt(process.getSystemVersion(), 10) >= 14 ? {
    pilot: (op: string) => ipcRenderer.invoke("pilot", op),
    onPilotEnabled: (cb: (on: boolean) => void) => listen("pilot-enabled", cb),
  } : {}),
  openComputerPermission: (kind: ComputerPermission) => ipcRenderer.send("open-computer-permission", kind),
  openScreenWindow: (machineId: string, title: string) => ipcRenderer.send("open-screen-window", machineId, title),
  startScreenStream: (machineId: string, viewerName: string) => ask("screen-start", machineId, viewerName),
  sendScreenMessage: (sessionKey: string, kind: number, payload: Uint8Array) => ipcRenderer.send("screen-send", sessionKey, kind, payload),
  stopScreenStream: (sessionKey: string) => ipcRenderer.send("screen-stop", sessionKey),
  onScreenStream: (cb: (ev: ScreenStreamEvent) => void) => listen("screen-stream", cb),
  openSessionWindow: (sessionId, atPointer) => ipcRenderer.send("open-session-window", sessionId, atPointer === true),
  setWindowPanes: (panes) => ipcRenderer.send("window-panes", panes),
  moveWindow: (on) => ipcRenderer.send("move-window", on),
  dragSession: (drag) => ipcRenderer.send("drag-session", drag),
  onDragSession: (cb) => {
    const off = listen("drag-session", cb);
    ipcRenderer.send("drag-session-ready");
    return off;
  },
  openSettings: (tab?: string) => ipcRenderer.send("open-settings", tab),
  onSettingsTab: (cb: (tab: string) => void) => listen("settings-tab", cb),
  onWindowFocus: (cb: (focused: boolean) => void) => listen("window-focus", cb),
  onWindowVisible: (cb: (visible: boolean) => void) => listen("window-visible", cb),
  showInMain: (filter: { grant: string } | { machine: string } | { session: string } | { her: string }) => ipcRenderer.send("show-in-main", filter),
  showUpgrade: () => ipcRenderer.send("show-upgrade"),
  showAppMenu: (x: number, y: number) => ipcRenderer.send("app-menu", x, y),
  popupMenu: (items: MenuItem[], at?: { x: number; y: number }) => ipcRenderer.invoke("popup-menu", items, at),
  releaseMemory: () => webFrame.clearCache(),
  sfSymbol: (name: string) => ipcRenderer.invoke("sf-symbol", name),
  onCommand: (cb: (c: Command) => void) => listen("command", cb),
  setMenuState: (s: MenuState) => ipcRenderer.send("menu-state", s),
  setNoticeTarget: (target, visible) => ipcRenderer.send("notice-target", target, visible),
  waitForPairings: (on: boolean) => ipcRenderer.send("wait-pairings", on === true),
  openExternal: (url: string) => ipcRenderer.send("open-external", url),
  pickDirectory: () => ipcRenderer.invoke("pick-directory"),
  pathForFile: (file: File) => {
    try {
      return webUtils.getPathForFile(file);
    } catch {
      return "";
    }
  },
  openSessionPage: (file, rect) => ask("session-page-open", file, rect),
  placeSessionPage: (rect) => ipcRenderer.send("session-page-place", rect),
  closeSessionPage: () => ipcRenderer.send("session-page-close"),
  onSessionPage: (cb) => listen("session-page", cb),
  openSessionPageInBrowser: (file) => ask("session-page-browser", file),
  quickLookSessionFile: (file, name) => ask("session-file-quicklook", file, name),
  officeFont: (family, bold, italic) => ask("office-font", family, bold, italic),
  saveOfficeCopy: (name, bytes, id, saveAs) => ask("office-save-copy", name, bytes, id, saveAs),
  closeOfficeCopy: id => ipcRenderer.send("office-close-copy", id),
  saveSessionFile: (file, name) => ask("session-file-save", file, name),
  revealSessionFile: (file) => ask("session-file-reveal", file),
  openSessionFileInTerminal: (file) => ask("session-file-terminal", file),
  openHerConsole: (machineId: string, page?: string) => ask("her-console", machineId, page),
  saveHerFile: (machineId: string, botId: string, path: string, sha?: string) => ask("her-save-file", machineId, botId, path, sha),
  readHerFile: (machineId: string, botId: string, path: string, sha?: string) => ask("her-read-file", machineId, botId, path, sha),
  shareHerFile: (machineId: string, botId: string, path: string, sha?: string, at?: { x: number; y: number }) => ask("her-share-file", machineId, botId, path, sha, at),
  herFilesKept: (machineId: string, files: [string, string][]) => ask("her-files-kept", machineId, files),
  signInHerChatGpt: (machineId: string) => ask("her-chatgpt", machineId),
  reopenHerChatGpt: (machineId: string) => ipcRenderer.send("her-chatgpt-reopen", machineId),
  cancelHerChatGpt: (machineId: string) => ipcRenderer.send("her-chatgpt-cancel", machineId),
  signInHerConnector: (machineId: string, name: string) => ask("her-connector", machineId, name),
  reopenHerConnector: (machineId: string, name: string) => ipcRenderer.send("her-connector-reopen", machineId, name),
  cancelHerConnector: (machineId: string, name: string) => ipcRenderer.send("her-connector-cancel", machineId, name),
  runInTerminal: (c: TerminalCommand) => ipcRenderer.send("run-in-terminal", c),
  setWindowMode: (m: "onboarding" | "main") => ipcRenderer.send("window-mode", m),
  signIn: (center: string, owner?: string, another?: boolean) => ask("sign-in", center, owner ?? "", another),
  completeResume: () => ask("complete-resume"),
  signInPending: () => ask("sign-in-pending"),
  cancelSignIn: () => ask("cancel-sign-in"),
  completeSignIn: (o: { localMachine: boolean }) => ask("complete-sign-in", o),
  connectURL: (center: string) => ask("connect-url", center),
  computerName: () => ask("computer-name"),
  readySigner: () => ask("ready-signer"),
  signerUpdate: () => ask("signer-update"),
  updateSigner: () => ask("update-signer"),
  elevatesSilently: () => ask("elevates-silently"),
  openElevationSettings: () => ipcRenderer.send("open-elevation-settings"),
  onLink: (cb) => {
    // Links wait in the main process until taken; fan out to every listener in this window.
    linkListeners.add(cb);
    void deliverLinks();
    return () => {
      linkListeners.delete(cb);
    };
  },
  getPreferences: () => ipcRenderer.invoke("preferences"),
  setPreferences: (p: Partial<Preferences>) => ipcRenderer.invoke("set-preferences", p),
  onPreferences: (cb: (p: Preferences) => void) => listen("preferences", cb),
  relaunch: () => ipcRenderer.send("relaunch"),
  loginItem: () => ipcRenderer.invoke("login-item"),
  setLoginItem: (on: boolean) => ipcRenderer.invoke("set-login-item", on),
  lidSleep: () => ipcRenderer.invoke("lid-sleep"),
  setLidSleep: (on: boolean) => ipcRenderer.invoke("set-lid-sleep", on),
  daemonNeedsApproval: () => ipcRenderer.invoke("daemon-needs-approval"),
  daemonState: () => ipcRenderer.invoke("daemon-state"),
  onDaemonState: (cb: (d: DaemonInfo) => void) => listen("daemon-state", cb),
  startDaemon: () => ipcRenderer.invoke("start-daemon"),
  stopDaemon: () => ipcRenderer.invoke("stop-daemon"),
  openLoginItems: () => ipcRenderer.send("open-login-items"),
  openActivityMonitor: () => ipcRenderer.send("open-activity-monitor"),
  openFolder: (path: string, to: "files" | "terminal") => ipcRenderer.send("open-folder", path, to),
  openSessionFolder: (sessionId: string, to: "files" | "terminal") => ipcRenderer.invoke("open-session-folder", sessionId, to),
  revealKeptWorktree: (path: string) => ipcRenderer.send("reveal-kept-worktree", path),
  openUpdates: (manual = false) => ipcRenderer.send("open-updates", manual),
  updateWindowHeight: (height: number) => ipcRenderer.send("update-window-height", height),
  openWhatsNew: () => ipcRenderer.send("open-whats-new"),
  snoozeUpdate: () => ipcRenderer.invoke("snooze-update"),
  returnToApproval: () => ipcRenderer.send("return-to-approval"),
  getUpdate: () => ipcRenderer.invoke("update"),
  onUpdate: (cb: (u: UpdateInfo) => void) => listen("update", cb),
  checkForUpdates: () => ipcRenderer.send("check-for-updates"),
  downloadUpdate: () => ipcRenderer.send("download-update"),
  installUpdate: () => ipcRenderer.send("install-update"),
  setAutoDownload: (on: boolean) => ipcRenderer.invoke("set-auto-download", on),
  trayView: () => ipcRenderer.invoke("tray-view"),
  onTrayView: (cb: (v: TrayView) => void) => listen("tray-view", cb),
  trayAction: (a: TrayAction) => ipcRenderer.send("tray-action", a),
  traySize: (height: number) => ipcRenderer.send("tray-size", height),
  checkGitHubStar: () => ipcRenderer.invoke("github-star-check"),
  starGitHubRepo: (preferWeb = false) => ipcRenderer.invoke("github-star-put", preferWeb === true),
  setMigrationPowerHold: (active: boolean) => ipcRenderer.send("migration-power-hold", active === true),
};

window.addEventListener("online", () => ipcRenderer.send("updates-online"));

contextBridge.exposeInMainWorld("hermesh", bridge);
