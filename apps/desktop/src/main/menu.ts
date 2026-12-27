import { app, BrowserWindow, dialog, Menu, shell, webContents, type MenuItemConstructorOptions, type WebContents } from "electron";
import type { Command } from "../shared/bridge";
import { editContextItems, type EditContextAction } from "../shared/editMenu";
import { i18n } from "../shared/i18n";
import { keys, platformKeys } from "../shared/keys";
import { daemonControlAvailable, daemonListeners, daemonState, quitStoppingDaemon, startBackgroundService, stopBackgroundService } from "./daemon";
import { currentMenuState, menuCommand, menuStateListeners } from "./ipc";
import { world, worldListeners } from "./notify";
import { platform } from "./platform";
import { install, openUpdates, updateInfo, updateListeners } from "./updater";
import { bringForward, mainWindow, menuWindow, openSessionWindows, settingsVisible, showMain, showSettings, showAbout, showWhatsNew } from "./windows";

// The app menu. Its items are the page's commands (handled by
// renderer/src/commands.ts); what they enable and check follows what the
// page reports (MenuState). Every item that tests click has an id.
//
// Windows: the same menu, for its shortcuts, but the windows' menu bar
// stays hidden, since the caption buttons take the top band and the page
// has every action; the sidebar's menu button shows the whole menu.

const mac = platform.token === "mac";

const contextMenuAttached = new WeakSet<WebContents>();

function attachEditContextMenu(wc: WebContents) {
  if (contextMenuAttached.has(wc)) return;
  contextMenuAttached.add(wc);
  wc.on("context-menu", (_e, params) => {
    const entries = editContextItems(params);
    if (entries.length === 0) return;
    const t = i18n.getFixedT(null, "main", "menu");
    const run: Record<EditContextAction, () => void> = {
      cut: () => wc.cut(),
      copy: () => wc.copy(),
      paste: () => wc.paste(),
      selectAll: () => wc.selectAll(),
    };
    const items: MenuItemConstructorOptions[] = entries.map((entry) =>
      entry === "separator"
        ? { type: "separator" }
        : { id: `ctx-${entry.action}`, label: t(`edit.${entry.action}`), enabled: entry.enabled, click: run[entry.action] },
    );
    Menu.buildFromTemplate(items).popup({ window: BrowserWindow.fromWebContents(wc) ?? undefined });
  });
}

export function setAppMenu() {
  build(true);
  const refresh = () => build(false);
  menuStateListeners.add(refresh);
  updateListeners.add(refresh);
  daemonListeners.add(refresh);
  worldListeners.add(refresh);
  webContents.getAllWebContents().forEach(attachEditContextMenu);
  app.on("web-contents-created", (_e, wc) => attachEditContextMenu(wc));
  app.on("browser-window-created", (_e, w) => {
    if (!mac) w.setMenuBarVisibility(false);
    // The window menu checks the open windows.
    const rebuild = () => setImmediate(() => build(false));
    w.on("show", rebuild);
    w.on("hide", rebuild);
    w.on("closed", rebuild);
    // The menu is for the window in front, and lists sessions' own windows by title.
    w.on("focus", rebuild);
    w.on("blur", rebuild);
    w.on("page-title-updated", rebuild);
    rebuild();
  });
}

let lastMenuSig = "";
let appMenuBuilds = 0;
let appMenuBuildMs = 0;
export const menuPerfStats = () => ({ appMenuBuilds, appMenuBuildMs: Math.round(appMenuBuildMs * 100) / 100 });

/** ⌘W closes the current pane of the window in front while it has more than one. */
const closesPane = () => currentMenuState().panes > 1 && BrowserWindow.getFocusedWindow() === menuWindow();

function menuSignature(): string {
  const st = currentMenuState();
  const s = st.session;
  const main = ready();
  const owner = main && world.status?.machineOnly !== true;
  const u = updateInfo().update;
  return [
    i18n.language,
    main ? 1 : 0,
    owner ? 1 : 0,
    st.main ? 1 : 0,
    st.her ? 1 : 0,
    st.sidebar ? 1 : 0,
    st.undo ? 1 : 0,
    closesPane() ? 1 : 0,
    JSON.stringify(openSessionWindows().map((w) => [w.id, w.getTitle()])),
    s ? `${s.inspector ? 1 : 0}:${s.answerable ? 1 : 0}:${s.interruptible ? 1 : 0}:${s.archivable ? 1 : 0}:${s.archived ? 1 : 0}` : "-",
    daemonControlAvailable() ? daemonState() : "unmanaged",
    mainWindow()?.isVisible() ? 1 : 0,
    settingsVisible() ? 1 : 0,
    u.state === "ready" ? `ready:${u.version}` : "idle",
  ].join("|");
}

function build(force = false) {
  const sig = menuSignature();
  if (!force && sig === lastMenuSig) return;
  lastMenuSig = sig;
  const t0 = performance.now();
  Menu.setApplicationMenu(Menu.buildFromTemplate(template()));
  appMenuBuilds++;
  appMenuBuildMs += performance.now() - t0;
}

/** Past the first run: the commands work (opening the main window when it is closed). */
function ready(): boolean {
  return currentMenuState().main || world.status?.initialized === true || world.status?.machineOnly === true;
}

function daemonAppMenuItems(): MenuItemConstructorOptions[] {
  if (!daemonControlAvailable()) return [];
  const t = i18n.getFixedT(null, "main");
  const st = daemonState();
  const sep = { type: "separator" } as const;
  const control: MenuItemConstructorOptions =
    st === "running"
      ? { id: "stopDaemon", label: t("daemon.stopMenu"), click: () => void stopBackgroundService({ confirm: true }) }
      : st === "starting" || st === "stopping"
        ? { id: "daemonBusy", label: t(st === "starting" ? "daemon.startingMenu" : "daemon.stoppingMenu"), enabled: false }
        : { id: "startDaemon", label: t("daemon.startMenu"), click: () => void startBackgroundService() };
  return [sep, control];
}

function quitAppMenuItems(): MenuItemConstructorOptions[] {
  const t = i18n.getFixedT(null, "main");
  const items: MenuItemConstructorOptions[] = [{ role: "quit", label: t("menu.app.quit") }];
  if (daemonControlAvailable() && daemonState() === "running") {
    items.push({ id: "quitStopDaemon", label: t("daemon.quitAndStopMenu"), click: () => quitStoppingDaemon() });
  }
  return items;
}

function template(): MenuItemConstructorOptions[] {
  const t = i18n.getFixedT(null, "main", "menu");
  const st = currentMenuState();
  const s = st.session;
  const main = ready();
  // What only a trusted device does (a machine only approves nothing).
  const owner = main && world.status?.machineOnly !== true;
  const sep = { type: "separator" } as const;
  // Checkbox items flip themselves when clicked: rebuilt, they show the page's state again.
  const item = (id: string, label: string, c: Command, enabled: boolean, more: MenuItemConstructorOptions = {}): MenuItemConstructorOptions => ({
    id,
    label,
    enabled,
    click: () => {
      menuCommand(c);
      setImmediate(() => build(true));
    },
    ...more,
  });
  const settings: MenuItemConstructorOptions = { id: "settings", label: t("settings"), accelerator: "CmdOrCtrl+,", enabled: main, click: () => showSettings() };
  const settingsOpen = settingsVisible();
  const u = updateInfo().update;
  const updates: MenuItemConstructorOptions[] = [
    { id: "checkForUpdates", label: t("update.check"), click: () => openUpdates(true) },
    ...(u.state === "ready" ? [
      { id: "showUpdateDetails", label: t("update.details"), click: () => openUpdates() },
      { id: "installUpdate", label: t("update.install"), click: install },
    ] : []),
  ];

  return [
    ...(mac
      ? [
          {
            label: "Hermesh",
            submenu: [
              { id: "about", label: t("app.about"), click: showAbout },
              ...updates,
              sep,
              settings,
              sep,
              { role: "services", label: t("app.services") },
              sep,
              { role: "hide", label: t("app.hide") },
              { role: "hideOthers", label: t("app.hideOthers") },
              { role: "unhide", label: t("app.unhide") },
              ...daemonAppMenuItems(),
              sep,
              ...quitAppMenuItems(),
            ],
          } satisfies MenuItemConstructorOptions,
        ]
      : []),
    {
      label: t("file.title"),
      submenu: [
        item("newGrant", t("file.newGrant"), "newGrant", owner, { accelerator: "Shift+CmdOrCtrl+N" }),
        item("addMachine", t("file.addMachine"), "addMachine", owner),
        item("addProject", t("file.addProject"), "addProject", main),
        item("enterCode", t("file.enterCode"), "enterCode", owner, { accelerator: "Shift+CmdOrCtrl+P" }),
        sep,
        ...(mac ? [] : [settings, sep]),
        closesPane() ? item("closePane", t("file.closePane"), "closePane", true, { accelerator: "CmdOrCtrl+W" }) : { role: "close", label: t("file.close") },
      ],
    },
    {
      label: t("edit.title"),
      submenu: [
        {
          id: "undo",
          label: t("edit.undo"),
          accelerator: "CmdOrCtrl+Z",
          // What the window's toast offers to undo (an archive), unless typing there; otherwise the text field's own undo.
          click: () => {
            const w = BrowserWindow.getFocusedWindow();
            if (currentMenuState().undo && (!w || w === menuWindow())) menuCommand("undo");
            else w?.webContents.undo();
          },
        },
        { role: "redo", label: t("edit.redo") },
        sep,
        { role: "cut", label: t("edit.cut") },
        { role: "copy", label: t("edit.copy") },
        { role: "paste", label: t("edit.paste") },
        { role: "selectAll", label: t("edit.selectAll") },
        sep,
        item("find", t("edit.find"), "find", main, { accelerator: "CmdOrCtrl+F" }),
        // ⌘K, as the sidebar's Search shows; the menu lists ⌘F.
        item("search", t("edit.search"), "search", main, { accelerator: "CmdOrCtrl+K", visible: false }),
      ],
    },
    {
      label: t("view.title"),
      submenu: [
        item("overview", t("view.overview"), "overview", main, { accelerator: "CmdOrCtrl+1", type: "checkbox", checked: st.main && !s && !st.her }),
        item("nextAttention", t("view.nextAttention"), "nextAttention", main, { accelerator: "CmdOrCtrl+2" }),
        item("nextActive", t("view.nextActive"), "nextActive", main, { accelerator: "CmdOrCtrl+3" }),
        sep,
        item("toggleInspector", s?.inspector === false ? t("view.showInspector") : t("view.hideInspector"), "toggleInspector", !!s, { accelerator: platformKeys[platform.token].toggleInspector }),
        sep,
        item("toggleSidebar", st.sidebar ? t("view.hideSidebar") : t("view.showSidebar"), "toggleSidebar", main, { accelerator: platformKeys[platform.token].toggleSidebar }),
        { role: "togglefullscreen", label: t("view.fullScreen") },
      ],
    },
    {
      label: t("session.title"),
      submenu: [
        item("answer", t("session.answer"), "answer", !!s?.answerable, { accelerator: "CmdOrCtrl+R" }),
        item("interrupt", t("session.interrupt"), "interrupt", !!s?.interruptible, { accelerator: "CmdOrCtrl+." }),
        sep,
        item("copySessionId", t("session.copyId"), "copySessionId", !!s),
        sep,
        item("archive", t("session.archive"), "archive", !!s?.archivable, { accelerator: "CmdOrCtrl+E" }),
        item("unarchive", t("session.unarchive"), "unarchive", !!s?.archived),
      ],
    },
    {
      label: t("window.title"),
      submenu: [
        { role: "minimize", label: t("window.minimize") },
        ...(mac ? [{ role: "zoom", label: t("window.zoom") } as const] : []),
        sep,
        { id: "mainWindow", label: "Hermesh", type: "checkbox", checked: !!mainWindow()?.isVisible(), click: () => (showMain(), setImmediate(() => build(true))) },
        { id: "settingsWindow", label: t("window.settings"), type: "checkbox", checked: settingsOpen, enabled: main || settingsOpen, click: () => (showSettings(), setImmediate(() => build(true))) },
        ...(openSessionWindows().length ? [sep] : []),
        ...openSessionWindows().map((w) => ({ id: `sessionWindow:${w.id}`, label: w.getTitle(), click: () => bringForward(w) })),
      ],
    },
    {
      role: "help",
      label: t("help.title"),
      submenu: [
        { label: t("help.help"), click: () => shell.openExternal("https://hermesh.io") },
        { id: "whatsNew", label: t("help.whatsNew"), click: showWhatsNew },
        { id: "shortcuts", label: t("help.shortcuts"), click: showShortcuts },
        sep,
        item("copyDiagnostics", t("help.copyDiagnostics"), "copyDiagnostics", main),
        { label: t("help.report"), click: () => shell.openExternal("https://github.com/hermeshai/hermesh/issues") },
        // Windows keeps About in Help; the Microsoft Store updates the app.
        ...(mac ? [] : [sep, { id: "about", label: t("app.about"), click: showAbout }]),
      ],
    },
  ];
}

/** The shortcuts, as the menus list them. */
function showShortcuts() {
  const lines: string[] = [];
  for (const m of template()) {
    if (!Array.isArray(m.submenu)) continue;
    for (const i of m.submenu) if (i.accelerator && i.label && i.registerAccelerator !== false) lines.push(`${keys(String(i.accelerator), platform.token)}\t${i.label}`);
  }
  dialog.showMessageBox({ message: i18n.t("main:menu.help.shortcuts"), detail: lines.join("\n") });
}
