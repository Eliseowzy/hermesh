import { createdDate, isActive, needsAttention, updatedDate } from "@hermesh/core";
import { SessionStatus, type Session } from "@hermesh/proto/session";
import { app, BrowserWindow, ipcMain, Menu, nativeImage, nativeTheme, screen, Tray, type MenuItemConstructorOptions, type NativeImage } from "electron";
import glyph1x from "../../resources/menuBarIconTemplate.png?inline";
import glyph2x from "../../resources/menuBarIconTemplate@2x.png?inline";
import type { LidSleep, TrayAction, TrayView } from "../shared/bridge";
import { i18n } from "../shared/i18n";
import { daemonControlAvailable, daemonListeners, daemonState, quitKeepingDaemon, quitStoppingDaemon, startBackgroundService, stopBackgroundService } from "./daemon";
import { stopScreen } from "./her";
import { command } from "./ipc";
import { lidSleepListeners, preferences, setPreferences, world, worldListeners } from "./notify";
import { platform } from "./platform";
import { install, updateInfo, updateListeners } from "./updater";
import { ours, showMain, showSettings, trayPanel } from "./windows";

// The menu bar extra: a panel under the icon with how many sessions need the
// owner and how many run, whether agents can reach this Mac, which of the
// owner's devices operates its screen (Computer Control) with a button to
// stop it, settings and quit, also while no window is open. On Windows the same panel opens above
// the notification area's icon, and a right click opens a short menu
// (docs/windows.md §5.2).

const mac = platform.token === "mac";
let tray: Tray | undefined;
let panel: BrowserWindow | undefined;
let shownIcon = "";
let shownDock = "";
let shownDockBadge = "";
let shownView = "";
// Set while the panel's window is made (it is announced before panel is assigned).
let makingPanel = false;
// Its renderer goes 30 s after it is hidden: opened again soon it shows at once, idle it costs nothing.
let closing: NodeJS.Timeout | undefined;
// When it last hid on losing the focus: on Windows a click on the icon takes the focus first.
let blurredAt = 0;

export function showTray() {
  tray = new Tray(icon(false, true));
  tray.setToolTip("Hermesh");
  tray.on("click", toggle);
  tray.on("right-click", () => tray?.popUpContextMenu(contextMenu()));
  // Windows: the icon in the taskbar's colours, light or dark.
  if (!mac) nativeTheme.on("updated", () => ((shownIcon = "*"), update()));
  refreshTrayLid();
  update();
  worldListeners.add(update);
  updateListeners.add(update);
  daemonListeners.add(update);
  lidSleepListeners.add(refreshTrayLid);
  if (mac) app.on("browser-window-focus", refreshTrayLid);
  ipcMain.handle("tray-view", (e) => (e.senderFrame && ours(e.senderFrame.url) ? view() : null));
  ipcMain.on("tray-action", (e, a: TrayAction) => e.sender === panel?.webContents && act(a));
  ipcMain.on("tray-size", (e, h: unknown) => {
    if (e.sender !== panel?.webContents || typeof h !== "number" || h <= 0 || h >= 600) return;
    panel.setSize(268, Math.ceil(h));
    if (panel.isVisible()) place(panel);
  });
  // Opened silently at login (no window yet): stay in the menu bar only.
  // Once a window has been shown, keep the Dock icon visible even after closing
  // windows so the user can see Hermesh is still running and right-click it.
  app.on("browser-window-created", () => {
    if (makingPanel) return;
    app.dock?.show();
  });
  if (platform.openedAtLogin() && BrowserWindow.getAllWindows().length === 0) app.dock?.hide();
}

/** For tests: what the panel shows, whether it is open, whether the icon shows its dot, and the native menus. */
export function trayState() {
  return {
    view: view(),
    open: panel?.isVisible() ?? false,
    badge: shownIcon.startsWith("dot"),
    panel: () => panel,
    toggle,
    contextMenu,
    dockMenu,
  };
}

let lidInfo: LidSleep = { supported: false, on: false, needsApproval: false };

export function refreshTrayLid() {
  if (!mac) return;
  void Promise.resolve(platform.lidSleep()).then((next) => {
    if (next.supported !== lidInfo.supported || next.on !== lidInfo.on || next.needsApproval !== lidInfo.needsApproval) {
      lidInfo = next;
      update();
    }
  });
}

function toggleLidAwakeFromMenu() {
  const next = !preferences().keepAwakeLidClosed;
  setPreferences({ keepAwakeLidClosed: next });
  void Promise.resolve(platform.lidSleep()).then((info) => {
    lidInfo = info;
    update();
    if (next && info.needsApproval) showSettings("env");
  });
}

let trayUpdates = 0;
let trayIconDraws = 0;
let trayIconDrawMs = 0;
let dockMenuBuilds = 0;
let dockMenuBuildMs = 0;
export const trayPerfStats = () => ({
  trayUpdates,
  trayIconDraws,
  trayIconDrawMs: Math.round(trayIconDrawMs * 100) / 100,
  dockMenuBuilds,
  dockMenuBuildMs: Math.round(dockMenuBuildMs * 100) / 100,
  panelAllocated: panel !== undefined && !panel.isDestroyed(),
  panelVisible: panel?.isVisible() ?? false,
});

function update() {
  if (!tray) return;
  trayUpdates++;
  const v = view();
  const herUnread = world.machines.filter((m) => m.her?.enabled && m.her.unread > 0).length;
  const badge = preferences().menuBadge && (v.attention > 0 || herUnread > 0);
  const key = `${badge ? "dot" : ""}${v.state === "ok" ? "" : "faded"}`;
  if (key !== shownIcon) {
    const t0 = performance.now();
    tray.setImage(icon(badge, v.state !== "ok"));
    trayIconDraws++;
    trayIconDrawMs += performance.now() - t0;
    shownIcon = key;
  }
  if (mac) {
    const waitingCount =
      world.sessions.filter((s) => live(s) && s.status === SessionStatus.WAITING_INPUT).length +
      world.pairings.length +
      herUnread;
    const dockBadge = preferences().menuBadge && waitingCount > 0 ? String(waitingCount) : "";
    if (dockBadge !== shownDockBadge) {
      app.dock?.setBadge(dockBadge);
      shownDockBadge = dockBadge;
    }
    const dockKey = `${i18n.language}:${daemonControlAvailable() ? daemonState() : "off"}:${preferences().stayOnline ? 1 : 0}:${lidInfo.supported ? 1 : 0}:${preferences().keepAwakeLidClosed ? 1 : 0}`;
    if (dockKey !== shownDock) {
      const t0 = performance.now();
      app.dock?.setMenu(dockMenu());
      dockMenuBuilds++;
      dockMenuBuildMs += performance.now() - t0;
      shownDock = dockKey;
    }
  }
  if (panel && !panel.isDestroyed() && panel.isVisible()) {
    const vKey = JSON.stringify(v);
    if (vKey !== shownView) {
      shownView = vKey;
      panel.webContents.send("tray-view", v);
    }
  }
}

const live = (s: Session) => s.status !== SessionStatus.ARCHIVED;

/** What needs the owner: questions first, then failures, the newest first. */
function attention(): Session[] {
  const question = (s: Session) => (s.status === SessionStatus.WAITING_INPUT ? 0 : 1);
  return world.sessions
    .filter((s) => live(s) && needsAttention(s))
    .sort((a, b) => question(a) - question(b) || updatedDate(b).getTime() - updatedDate(a).getTime());
}

/** What runs, the latest started first. */
function running(): Session[] {
  return world.sessions.filter((s) => live(s) && !needsAttention(s) && isActive(s)).sort((a, b) => createdDate(b).getTime() - createdDate(a).getTime());
}

function sessionCounts(): { attentionCount: number; runningCount: number } {
  let attentionCount = 0;
  let runningCount = 0;
  for (const s of world.sessions) {
    if (!live(s)) continue;
    if (needsAttention(s)) attentionCount++;
    else if (isActive(s)) runningCount++;
  }
  return { attentionCount, runningCount };
}

function view(): TrayView {
  const st = world.status;
  const d = daemonState();
  const u = updateInfo().update;
  const { attentionCount, runningCount } = sessionCounts();
  const state: TrayView["state"] =
    d === "stopped" || d === "starting" || d === "stopping"
      ? d
      : !st
        ? "daemon"
        : !st.initialized && !st.machineOnly && !st.localMachineEnabled
          ? "setup"
          : st.relayConnected || ((!st.initialized || st.signedOut) && st.localMachineEnabled) // without an account, this computer works on its own
            ? "ok"
            : "down";
  return {
    state,
    online: world.machines.filter((m) => m.online).length,
    attention: attentionCount + world.pairings.length,
    running: runningCount,
    update: u.state === "ready" ? u.version : "",
    control: world.machines.find((m) => m.local)?.status?.screen?.viewer ?? "",
    manageable: daemonControlAvailable(),
    lidAwake: lidInfo.supported && preferences().keepAwakeLidClosed && !lidInfo.needsApproval && d === "running",
  };
}

/** Opens the panel under the icon, or closes it. It closes by itself when it loses focus. */
function toggle() {
  if (!tray) return;
  if (!panel) {
    makingPanel = true;
    panel = trayPanel();
    makingPanel = false;
    panel.on("blur", () => {
      if (!panel?.isVisible()) return; // hidden by a button of its own
      blurredAt = Date.now();
      panel.hide();
    });
    panel.on("hide", () => (closing = setTimeout(() => panel?.destroy(), 30_000)));
    panel.on("closed", () => (panel = undefined));
  }
  if (panel.isVisible()) return panel.hide();
  if (!mac && Date.now() - blurredAt < 300) return; // the click on the icon that just closed it
  clearTimeout(closing);
  place(panel);
  const v = view();
  shownView = JSON.stringify(v);
  panel.webContents.send("tray-view", v);
  panel.show();
}

/** Under the icon in a menu bar at the top of the screen, above it in a taskbar at the bottom. */
function place(p: BrowserWindow) {
  if (!tray) return;
  let b = tray.getBounds();
  // An icon hidden in the taskbar's overflow has no place of its own: where the click was.
  if (b.width === 0) b = { ...screen.getCursorScreenPoint(), width: 0, height: 0 };
  const area = screen.getDisplayMatching(b).workArea;
  const { width, height } = p.getBounds();
  const x = Math.round(Math.min(Math.max(area.x + 8, b.x + b.width / 2 - width / 2), area.x + area.width - width - 8));
  const below = b.y < area.y + area.height / 2;
  p.setPosition(x, Math.round(below ? b.y + b.height + 5 : Math.min(b.y, area.y + area.height) - height - 8));
}

function daemonMenuItems(): MenuItemConstructorOptions[] {
  if (!daemonControlAvailable()) return [];
  const t = i18n.getFixedT(null, "main");
  const st = daemonState();
  const status: MenuItemConstructorOptions = { id: "daemonStatus", label: t(`daemon.status.${st}`), enabled: false };
  const toggleItem: MenuItemConstructorOptions =
    st === "running"
      ? { id: "stopDaemon", label: t("daemon.stopMenu"), click: () => void stopBackgroundService({ confirm: true }) }
      : st === "starting" || st === "stopping"
        ? { id: "daemonBusy", label: t(st === "starting" ? "daemon.startingMenu" : "daemon.stoppingMenu"), enabled: false }
        : { id: "startDaemon", label: t("daemon.startMenu"), click: () => void startBackgroundService() };
  const lidItem: MenuItemConstructorOptions[] = lidInfo.supported
    ? [{ id: "lidAwake", type: "checkbox", checked: preferences().keepAwakeLidClosed, label: t("daemon.lidAwakeMenu"), click: toggleLidAwakeFromMenu }]
    : [];
  return [status, toggleItem, ...lidItem];
}

/** macOS Dock right-click menu (native Hide/Quit are appended by macOS below these items). */
function dockMenu(): Menu {
  const t = i18n.getFixedT(null, "main");
  const manageable = daemonControlAvailable();
  const runningDaemon = daemonState() === "running";
  return Menu.buildFromTemplate([
    { id: "open", label: t("tray.open"), click: () => showMain() },
    { id: "settings", label: t("menu.settings"), click: () => showSettings() },
    ...(manageable
      ? [
          { type: "separator" as const },
          ...daemonMenuItems(),
          ...(runningDaemon
            ? [
                { type: "separator" as const },
                preferences().stayOnline
                  ? { id: "quitStop", label: t("daemon.quitAndStopMenu"), click: () => quitStoppingDaemon() }
                  : { id: "quitKeep", label: t("daemon.quitKeepMenu"), click: () => quitKeepingDaemon() },
              ]
            : []),
        ]
      : []),
  ]);
}

/** Tray icon right-click menu (macOS, Windows, Linux). */
function contextMenu(): Menu {
  const t = i18n.getFixedT(null, "main");
  const manageable = daemonControlAvailable();
  const runningDaemon = daemonState() === "running";
  const quitItems: MenuItemConstructorOptions[] =
    manageable && runningDaemon
      ? preferences().stayOnline
        ? [
            { id: "quit", label: t("daemon.quitKeepMenu"), click: () => app.quit() },
            { id: "quitStop", label: t("daemon.quitAndStopMenu"), click: () => quitStoppingDaemon() },
          ]
        : [
            { id: "quitKeep", label: t("daemon.quitKeepMenu"), click: () => quitKeepingDaemon() },
            { id: "quit", label: t("menu.app.quit"), click: () => app.quit() },
          ]
      : [{ id: "quit", label: t("menu.app.quit"), click: () => app.quit() }];
  return Menu.buildFromTemplate([
    { id: "open", label: t("tray.open"), click: () => showMain() },
    { id: "settings", label: t("menu.settings"), click: () => showSettings() },
    ...(manageable ? [{ type: "separator" as const }, ...daemonMenuItems()] : []),
    { type: "separator" as const },
    ...quitItems,
  ]);
}

function act(a: TrayAction) {
  panel?.hide();
  if (a === "attention") {
    // A pairing request first (it times out), then the sessions in the sidebar's order.
    const p = world.pairings[0];
    const s = attention()[0];
    return p ? command(`pairing:${p.code}`) : s ? command(`open:${s.sessionId}`) : showMain();
  }
  if (a === "running") {
    const s = running()[0];
    return s ? command(`open:${s.sessionId}`) : showMain();
  }
  if (a === "open") return showMain();
  if (a === "settings") return showSettings();
  if (a === "install") return install();
  if (a === "stopControl") return void stopScreen().catch(() => {});
  if (a === "startDaemon") return void startBackgroundService();
  if (a === "stopDaemon") return void stopBackgroundService({ confirm: true });
  if (a === "quit") return app.quit();
}

// --- Images, drawn per pixel at 1x and 2x so their edges stay sharp ---

/** How much of a pixel (scale pixels per point) at d points from a circle's centre the circle of radius r covers. */
function cover(r: number, d: number, scale: number): number {
  return Math.min(1, Math.max(0, (r - d) * scale + 0.5));
}

/**
 * The brand's menu bar template (brand/macos/MenuBarIconTemplate.svg, as
 * PNGs). Not connected: 40% opacity. Something waits on the owner: a dot,
 * bottom right, with a gap that keeps it apart from the beam beneath.
 * macOS colours a template itself; on Windows it is white on a dark
 * taskbar and black on a light one.
 */
const iconCache = new Map<string, NativeImage>();

function icon(badge: boolean, faded: boolean): NativeImage {
  const ink = mac || !nativeTheme.shouldUseDarkColorsForSystemIntegratedUI ? 0 : 255;
  const cacheKey = `${ink}:${badge ? 1 : 0}:${faded ? 1 : 0}`;
  const cached = iconCache.get(cacheKey);
  if (cached) return cached;
  const img = nativeImage.createEmpty();
  [glyph1x, glyph2x].forEach((url, i) => {
    const scale = i + 1;
    const png = nativeImage.createFromDataURL(url);
    const { width, height } = png.getSize();
    const px = png.toBitmap();
    for (let y = 0; y < height; y++) {
      for (let x = 0; x < width; x++) {
        const k = (y * width + x) * 4;
        let a = (px[k + 3] / 255) * (faded ? 0.4 : 1);
        if (badge) {
          const d = Math.hypot((x + 0.5) / scale - 15.25, (y + 0.5) / scale - 15.25);
          a *= 1 - cover(3.45, d, scale);
          a += (1 - a) * cover(2.25, d, scale);
        }
        px.set([ink, ink, ink, Math.round(a * 255)], k);
      }
    }
    img.addRepresentation({ scaleFactor: scale, width, height, buffer: px });
  });
  if (mac) img.setTemplateImage(true);
  iconCache.set(cacheKey, img);
  return img;
}
