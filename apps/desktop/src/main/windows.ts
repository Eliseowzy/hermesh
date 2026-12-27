import { language } from "@hermesh/core";
import { app, BrowserWindow, screen, session, shell, type Point, type Rectangle, type WebContents } from "electron";
import fs from "node:fs";
import os from "node:os";
import path from "node:path";
import { usesSidebarMaterial, windowBackgroundOf } from "../shared/appearance";
import type { WindowPanes } from "../shared/bridge";
import { isExternalWebUrl } from "../shared/externalUrl";
import { consoleURL, inConsole, opensOutside } from "../shared/herConsole";
import { i18n } from "../shared/i18n";
import { activePalette, preferences } from "./notify";
import { platform } from "./platform";

export const origin = "app://hermesh";
export const devURL = !app.isPackaged ? process.env.ELECTRON_RENDERER_URL : undefined;

let main: BrowserWindow | undefined;
// What each window shows of what notifications are about: one for each of its panes.
const noticeTargets = new WeakMap<WebContents, Set<string>>();
let settings: BrowserWindow | undefined;
const auxiliary = new Map<string, BrowserWindow>();
const screens = new Map<string, BrowserWindow>();
// Sessions in windows of their own (#session/<id>), and what the panes of each window that shows sessions have.
const sessionWindows = new Set<BrowserWindow>();
const panes = new WeakMap<BrowserWindow, WindowPanes>();
// The window opens at the size it had last time (the main window's on a
// first start, as most starts are), its page loading in the middle, so it
// seldom changes size.
let mode: "onboarding" | "main" | undefined;
const modeFile = () => path.join(app.getPath("userData"), "window.json");

function lastMode(): "onboarding" | "main" | undefined {
  try {
    return JSON.parse(fs.readFileSync(modeFile(), "utf8")).mode === "onboarding" ? "onboarding" : "main";
  } catch {
    return undefined;
  }
}
// A first start doesn't know its size: the window waits (hidden) for its page to say, so that
// a new install's first run doesn't open large and then shrink; hermeshd not answering, it shows
// anyway after a while, at the main window's size.
let reveal: (() => void) | undefined;
let reported = false;
const FIRST_SHOW_WAIT = 1500;

const sizes = {
  onboarding: { width: 720, height: 660, minWidth: 720, minHeight: 600 },
  // The conversation alone at the least; the info card and the sidebar give way before (renderer layout.ts).
  main: { width: 1240, height: 800, minWidth: 480, minHeight: 620 },
};

/** Is url one of our own pages (the only pages that may call the main process)? */
export function ours(url: string): boolean {
  return url.startsWith(origin + "/") || (devURL !== undefined && url.startsWith(devURL));
}

function page(hash = ""): string {
  return (devURL ?? `${origin}/index.html`) + hash;
}

function secure(win: BrowserWindow) {
  const wc = win.webContents;
  const clearTarget = () => noticeTargets.delete(wc);
  wc.on("did-start-loading", clearTarget);
  wc.on("render-process-gone", clearTarget);
  // Nothing but our own pages, ever; links open in the browser.
  wc.on("will-navigate", (e, url) => {
    if (!ours(url)) e.preventDefault();
  });
  wc.setWindowOpenHandler(({ url }) => {
    if (isExternalWebUrl(url)) shell.openExternal(url);
    return { action: "deny" };
  });
  // Its titles go grey while another window has the focus, as macOS titles do.
  const focus = () => !win.isDestroyed() && wc.send("window-focus", win.isFocused());
  const visible = () => !win.isDestroyed() && wc.send("window-visible", win.isVisible() && !win.isMinimized());
  win.on("focus", focus);
  win.on("blur", focus);
  win.on("show", visible);
  win.on("hide", visible);
  win.on("minimize", visible);
  win.on("restore", visible);
  wc.on("did-finish-load", () => {
    focus();
    visible();
  });
}

function webPreferences() {
  const p = preferences();
  return {
    preload: path.join(import.meta.dirname, "../preload/index.cjs"),
    sandbox: true,
    contextIsolation: true,
    nodeIntegration: false,
    spellcheck: false,
    additionalArguments: [
      `--hermesh-user=${os.userInfo().username}`,
      `--hermesh-version=${app.getVersion()}`,
      `--hermesh-lang=${language()}`,
      `--hermesh-material=${platform.material ? 1 : 0}`,
      `--hermesh-appearance=${p.appearance}`,
      `--hermesh-preferred-light=${p.preferredLight ?? "light"}`,
      `--hermesh-preferred-dark=${p.preferredDark ?? "dark"}`,
    ],
  };
}

function applyWindowMaterial(w: BrowserWindow) {
  const palette = activePalette();
  const glass = platform.material && usesSidebarMaterial(palette);
  platform.applyMaterial(w, glass, windowBackgroundOf(palette));
}

export function syncWindowsAppearance() {
  const bg = windowBackgroundOf(activePalette());
  for (const w of [main, settings, ...sessionWindows, ...screens.values()]) if (w && !w.isDestroyed()) applyWindowMaterial(w);
  for (const w of auxiliary.values()) if (!w.isDestroyed()) w.setBackgroundColor(bg);
}

export function mainWindow(): BrowserWindow | undefined {
  return main;
}

export function setNoticeTarget(contents: WebContents, target: string, visible: boolean) {
  const targets = noticeTargets.get(contents) ?? new Set();
  if (visible) targets.add(target);
  else targets.delete(target);
  noticeTargets.set(contents, targets);
}

export function viewingNoticeTarget(target: string): boolean {
  return BrowserWindow.getAllWindows().some((w) =>
    w.isVisible() && !w.isMinimized() && w.isFocused() && !!noticeTargets.get(w.webContents)?.has(target));
}

export function showMain(): BrowserWindow {
  const notifyVisible = (w: BrowserWindow | undefined) => w && !w.isDestroyed() && w.webContents.send("window-visible", w.isVisible() && !w.isMinimized());
  if (main) {
    main.show();
    notifyVisible(main);
    main.focus();
    return main;
  }
  const known = mode ?? lastMode();
  mode ??= known ?? "main";
  main = new BrowserWindow({
    ...sizes[mode],
    show: false,
    title: "Hermesh",
    ...platform.frame(mode),
    webPreferences: webPreferences(),
  });
  applyWindowMaterial(main);
  secure(main);
  main.once("ready-to-show", () => {
    if (known || reported) {
      main?.show();
      notifyVisible(main);
      return;
    }
    const timer = setTimeout(() => reveal?.(), FIRST_SHOW_WAIT);
    reveal = () => {
      reveal = undefined;
      clearTimeout(timer);
      main?.show();
      notifyVisible(main);
    };
  });
  main.on("closed", () => { main = undefined; });
  main.loadURL(page());
  return main;
}

/** The compact first-run window, or the main window (grown in place, animated). */
export function setMode(m: "onboarding" | "main") {
  reported = true;
  if (m === mode) return void reveal?.();
  mode = m;
  try {
    fs.writeFileSync(modeFile(), JSON.stringify({ mode }));
  } catch {} // it opens at the main window's size next time
  if (!main) return;
  const s = m === "main" ? { ...sizes.main, ...leastSize(main) } : sizes.onboarding;
  platform.placeButtons(main, m);
  const b = main.getBounds();
  const area = screen.getDisplayMatching(b).workArea;
  const width = Math.min(s.width, area.width);
  const height = Math.min(s.height, area.height);
  const x = Math.round(Math.min(Math.max(area.x, b.x + (b.width - width) / 2), area.x + area.width - width));
  const y = Math.round(Math.min(Math.max(area.y, b.y + (b.height - height) / 2), area.y + area.height - height));
  main.setMinimumSize(Math.min(s.minWidth, width), Math.min(s.minHeight, height));
  if (reveal) {
    // Not shown yet (a first start): at its size at once, then shown.
    main.setBounds({ x, y, width, height });
    reveal();
  } else platform.grow(main, { x, y, width, height });
}

const sessionWindow = { width: 720, height: 800 };
const sessionSizeFile = () => path.join(app.getPath("userData"), "session-window.json");

/** The size a session's window had last. */
function sessionSize(): { width: number; height: number } {
  try {
    const { width, height } = JSON.parse(fs.readFileSync(sessionSizeFile(), "utf8"));
    if (Number.isInteger(width) && Number.isInteger(height)) return { width: Math.max(width, sizes.main.minWidth), height: Math.max(height, sizes.main.minHeight) };
    return sessionWindow;
  } catch {
    return sessionWindow; // none was open yet
  }
}

/** Bounds moved, and made smaller if need be, to be within an area. */
function within(b: Rectangle, area: Rectangle): Rectangle {
  const width = Math.min(b.width, area.width);
  const height = Math.min(b.height, area.height);
  return {
    x: Math.round(Math.min(Math.max(area.x, b.x), area.x + area.width - width)),
    y: Math.round(Math.min(Math.max(area.y, b.y), area.y + area.height - height)),
    width,
    height,
  };
}

/** The window showing this session alone, of those opened for sessions. */
export const sessionWindowOf = (sessionId: string) => [...sessionWindows].find((w) => panes.get(w)?.only === sessionId);
export const openSessionWindows = (): readonly BrowserWindow[] => [...sessionWindows];

/** The window the app menu is for: the one in front if it shows sessions, the main window otherwise. */
export function menuWindow(): BrowserWindow | undefined {
  const w = BrowserWindow.getFocusedWindow();
  return w && sessionWindows.has(w) ? w : main;
}

export function bringForward(w: BrowserWindow) {
  if (w.isMinimized()) w.restore();
  w.show();
  w.focus();
}

/**
 * A session in a window of its own, or the one that shows it alone already. atPointer: where a session was dragged to,
 * the pointer on the window's title.
 */
export function openSessionWindow(sessionId: string, atPointer: boolean) {
  const pointer = atPointer ? screen.getCursorScreenPoint() : undefined;
  const under = (p: Point, size: { width: number; height: number }) =>
    within({ ...size, x: p.x - size.width * 0.4, y: p.y - 20 }, screen.getDisplayNearestPoint(p).workArea);
  const open = sessionWindowOf(sessionId);
  if (open) {
    if (pointer && !open.isFullScreen()) open.setBounds(under(pointer, open.getNormalBounds()));
    return bringForward(open);
  }
  const size = sessionSize();
  const from = BrowserWindow.getFocusedWindow() ?? main;
  let bounds: Partial<Rectangle> = within({ x: 0, y: 0, ...size }, screen.getPrimaryDisplay().workArea);
  if (pointer) bounds = under(pointer, size);
  else if (from) {
    const b = from.getBounds();
    const at = { x: b.x + 28, y: b.y + 28 };
    while ([...sessionWindows].some((w) => w.getBounds().x === at.x)) {
      at.x += 28;
      at.y += 28;
    }
    bounds = within({ ...at, ...size }, screen.getDisplayMatching(b).workArea);
  }
  const win = new BrowserWindow({
    ...bounds,
    minWidth: sizes.main.minWidth,
    minHeight: sizes.main.minHeight,
    show: false,
    title: "Hermesh",
    ...platform.frame("main"),
    webPreferences: webPreferences(),
  });
  applyWindowMaterial(win);
  sessionWindows.add(win);
  panes.set(win, { only: sessionId, cols: 1, rows: 1 });
  secure(win);
  win.once("ready-to-show", () => win.show());
  win.on("close", () => {
    const { width, height } = win.getNormalBounds();
    try {
      fs.writeFileSync(sessionSizeFile(), JSON.stringify({ width, height }));
    } catch {
      // The next opens at the usual size.
    }
  });
  win.on("closed", () => sessionWindows.delete(win));
  void win.loadURL(page(`#session/${encodeURIComponent(sessionId)}`));
}

/** The least a window can be made: a conversation, or its panes (renderer split/model.ts: 400 × 360 each). */
function leastSize(w: BrowserWindow) {
  const { cols, rows } = panes.get(w) ?? { cols: 1, rows: 1 };
  return { minWidth: Math.max(sizes.main.minWidth, cols * 400), minHeight: rows > 1 ? 720 : sizes.main.minHeight };
}

export function setWindowPanes(sender: WebContents, shown: WindowPanes) {
  const win = BrowserWindow.fromWebContents(sender);
  if (!win || (win !== main && !sessionWindows.has(win))) return;
  const was = leastSize(win);
  panes.set(win, shown);
  const least = leastSize(win);
  if ((win === main && mode === "onboarding") || (least.minWidth === was.minWidth && least.minHeight === was.minHeight)) return;
  const b = win.getBounds();
  const area = screen.getDisplayMatching(b).workArea;
  const width = Math.min(least.minWidth, area.width);
  const height = Math.min(least.minHeight, area.height);
  win.setMinimumSize(width, height);
  // Panes kept from a larger window.
  if (b.width < width || b.height < height) win.setBounds(within({ ...b, width: Math.max(b.width, width), height: Math.max(b.height, height) }, area));
}

/** The picture of the window a dragged session would open (main/dragPicture.ts): see-through, and never in the pointer's or the focus's way. */
export function dragPictureWindow(size: { width: number; height: number }): BrowserWindow {
  const win = new BrowserWindow({
    ...size,
    show: false,
    frame: false,
    transparent: true,
    hasShadow: false,
    focusable: false,
    resizable: false,
    minimizable: false,
    maximizable: false,
    fullscreenable: false,
    skipTaskbar: true,
    webPreferences: webPreferences(),
  });
  win.setAlwaysOnTop(true, "pop-up-menu");
  win.setIgnoreMouseEvents(true);
  secure(win);
  void win.loadURL(page("#drag-session"));
  return win;
}

/**
 * The menu bar panel: a small borderless window of the menu material under
 * the menu bar icon (main/tray.ts places, shows and hides it). It never
 * takes the Dock icon or the app's activation.
 */
export function trayPanel(): BrowserWindow {
  const win = new BrowserWindow({
    width: 268,
    height: 190,
    show: false,
    frame: false,
    resizable: false,
    movable: false,
    minimizable: false,
    maximizable: false,
    fullscreenable: false,
    skipTaskbar: true,
    alwaysOnTop: true,
    ...platform.frame("panel"),
    webPreferences: webPreferences(),
  });
  secure(win);
  win.loadURL(page("#tray"));
  return win;
}

export const settingsWindow = () => settings;
export const settingsVisible = () => !!settings && !settings.isDestroyed() && settings.isVisible();

export function showSettings(tab?: string) {
  if (settings) {
    if (tab) settings.webContents.send("settings-tab", tab);
    settings.show();
    settings.focus();
    return;
  }
  settings = new BrowserWindow({
    width: 820,
    height: 620,
    minWidth: 720,
    minHeight: 480,
    show: false,
    title: i18n.t("main:settingsWindow"),
    // As the main window's frame.
    ...platform.frame("settings"),
    minimizable: false,
    fullscreenable: false,
    webPreferences: webPreferences(),
  });
  applyWindowMaterial(settings);
  secure(settings);
  settings.once("ready-to-show", () => settings?.show());
  settings.on("closed", () => (settings = undefined));
  settings.loadURL(page(`#settings${tab ? "/" + tab : ""}`));
}

function showAuxiliary(route: "updates" | "about" | "whats-new", title: string) {
  const existing = auxiliary.get(route);
  if (existing) { existing.show(); existing.focus(); return; }
  const win = new BrowserWindow({
    width: 560, height: 360, minWidth: 440, minHeight: route === "about" ? 340 : 280,
    show: false, title, minimizable: false, fullscreenable: false,
    ...platform.frame("auxiliary"), webPreferences: webPreferences(),
  });
  auxiliary.set(route, win);
  secure(win);
  win.once("ready-to-show", () => win.show());
  win.on("closed", () => auxiliary.delete(route));
  win.loadURL(page(`#${route}`));
}
export const showUpdates = () => showAuxiliary("updates", i18n.t("updates:title"));
export const showAbout = () => showAuxiliary("about", i18n.t("main:menu.app.about"));
export const showWhatsNew = () => showAuxiliary("whats-new", i18n.t("updates:whatsNew"));

export function showScreenWindow(machineId: string, title: string) {
  const existing = screens.get(machineId);
  if (existing && !existing.isDestroyed()) {
    existing.setTitle(title);
    existing.show();
    existing.focus();
    return;
  }
  const win = new BrowserWindow({
    width: 1120,
    height: 740,
    minWidth: 640,
    minHeight: 440,
    show: false,
    title,
    ...platform.frame("auxiliary"),
    webPreferences: webPreferences(),
  });
  applyWindowMaterial(win);
  screens.set(machineId, win);
  secure(win);
  win.once("ready-to-show", () => win.show());
  win.on("closed", () => screens.delete(machineId));
  win.loadURL(page(`#screen/${encodeURIComponent(machineId)}`));
}

const consoles = new Map<string, BrowserWindow>();

/**
 * A machine's Her console (docs/her-server.md §5.3), in a window of its own: the page her ships,
 * served by this computer's hermeshd on 127.0.0.1 (`address`, GetHerConsole). It is not one of the
 * app's pages: no preload, sandboxed, in a session of its own that grants no permission. It stays on
 * the console's origin; https links, and the sign-in pages it opens, go to the default browser.
 */
export async function showHerConsole(machineId: string, title: string, address: () => Promise<string>, page?: string) {
  const url = consoleURL(await address());
  if (!url) throw new Error(i18n.t("main:herConsoleBad"));
  url.searchParams.set("lang", language());
  if (page) url.hash = page;
  const open = consoles.get(machineId);
  if (open && !open.isDestroyed()) {
    // hermeshd started again meanwhile: the console is at another port and token. A page asked for goes there.
    const now = open.webContents.getURL();
    if (!now.startsWith(url.href.split("#")[0])) open.loadURL(url.href);
    else if (page) open.webContents.executeJavaScript(`location.hash = ${JSON.stringify(page)}`).catch(() => {});
    open.show();
    open.focus();
    return;
  }
  const partition = `her-console-${machineId}`;
  const ses = session.fromPartition(partition);
  ses.setPermissionRequestHandler((_wc, _permission, grant) => grant(false));
  ses.setPermissionCheckHandler(() => false);
  const win = new BrowserWindow({
    width: 1040,
    height: 720,
    minWidth: 720,
    minHeight: 480,
    show: false,
    title,
    webPreferences: { sandbox: true, contextIsolation: true, nodeIntegration: false, partition, spellcheck: false },
  });
  consoles.set(machineId, win);
  const wc = win.webContents;
  win.on("page-title-updated", (e) => e.preventDefault());
  wc.on("will-navigate", (e, to) => {
    if (inConsole(url, to)) return;
    e.preventDefault();
    if (opensOutside(to)) shell.openExternal(to);
  });
  wc.on("will-redirect", (e, to) => {
    if (!inConsole(url, to)) e.preventDefault();
  });
  wc.on("will-attach-webview", (e) => e.preventDefault());
  wc.setWindowOpenHandler(({ url: to }) => {
    if (opensOutside(to)) shell.openExternal(to);
    return { action: "deny" };
  });
  win.once("ready-to-show", () => win.show());
  win.on("closed", () => consoles.delete(machineId));
  win.loadURL(url.href);
}

/** Only the update and release history windows can fit themselves; longer notes scroll. */
export function sizeUpdates(sender: WebContents, height: unknown) {
  const win = [auxiliary.get("updates"), auxiliary.get("whats-new")].find((w) => w && !w.isDestroyed() && w.webContents === sender);
  if (!win || typeof height !== "number" || !Number.isFinite(height) || height <= 0) return;
  const bounds = win.getBounds();
  const area = screen.getDisplayMatching(bounds).workArea;
  const frame = bounds.height - win.getContentBounds().height;
  const maximum = area.height - 42;
  const next = Math.min(maximum, Math.max(280, Math.ceil(height) + frame));
  if (bounds.height === next) return;
  const y = Math.max(area.y + 21, Math.min(bounds.y, area.y + area.height - next - 21));
  win.setBounds({ height: next, y });
}
