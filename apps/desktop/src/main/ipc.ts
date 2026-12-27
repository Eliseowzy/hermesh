import { app, BrowserWindow, dialog, ipcMain, Menu, nativeImage, powerSaveBlocker, shell, type IpcMainEvent, type IpcMainInvokeEvent, type WebContents } from "electron";
import path from "node:path";
import type { Command, MenuItem, MenuState, PageRect, Preferences, SessionDrag, TerminalCommand, WindowPanes } from "../shared/bridge";
import { isExternalWebUrl } from "../shared/externalUrl";
import { i18n } from "../shared/i18n";
import { registerPilot } from "./pilot";
import { openComputerPermission } from "./computer";
import { daemonInfo, quitForRelaunch, startBackgroundService, stopBackgroundService } from "./daemon";
import { dragSession } from "./dragPicture";
import { cancelHerChatGpt, cancelHerConnector, herConsoleURL, herFilesKept, reopenHerChatGpt, reopenHerConnector, readHerFile, saveHerFile, shareHerFile, signInHerChatGpt, signInHerConnector } from "./her";
import { preferences, resolveTerminalProxyEnv, setPreferences, world } from "./notify";
import { sendScreenMessage, startScreenStream, stopScreenStream } from "./screen";
import { closeSessionPage, openCheckedFolder, openSessionFileInTerminal, openSessionFolder, openSessionPage, openSessionPageInBrowser, placeSessionPage, quickLookSessionFile, refOf, revealSessionFile, saveSessionFile } from "./sessionFiles";
import { saveOfficeCopy } from "./officeSave";
import { officeFonts } from "./officeFonts";
import { moveWindow } from "./moveWindow";
import { platform } from "./platform";
import { cancelSignIn, completeResume, completeSignIn, connectURL, errorMessage, signIn, signInPending, takeLinks } from "./signin";
import { checkGitHubStar, starGitHubRepo } from "./star";
import { refreshTrayLid } from "./tray";
import { catchUp, check, download, install, openUpdates, returnToApproval, setAutoDownload, snooze, updateInfo } from "./updater";
import { bringForward, mainWindow, menuWindow, openSessionWindow, openSessionWindows, ours, sessionWindowOf, setMode, setNoticeTarget, settingsWindow, setWindowPanes, showHerConsole, showMain, showScreenWindow, showSettings, showWhatsNew, sizeUpdates } from "./windows";

const allowedSFSymbols = new Set([
  "macbook",
  "laptopcomputer",
  "macmini.fill",
  "macstudio.fill",
  "desktopcomputer",
  "macpro.gen3.fill",
  "server.rack",
]);
const sfSymbolCache = new Map<string, string>();

function renderSFSymbol(name: string): string {
  if (process.platform !== "darwin" || !allowedSFSymbols.has(name)) return "";
  const hit = sfSymbolCache.get(name);
  if (hit !== undefined) return hit;
  let url = "";
  try {
    const img = nativeImage.createFromNamedImage(name, { pointSize: 32, weight: "medium", scale: "medium" });
    if (!img.isEmpty()) url = img.toDataURL();
  } catch {
    url = "";
  }
  sfSymbolCache.set(name, url);
  return url;
}

// The page's requests to the main process (see shared/bridge.ts). Each
// handler checks the request comes from one of our own pages.
function trusted(e: IpcMainEvent | IpcMainInvokeEvent): boolean {
  return !!e.senderFrame && ours(e.senderFrame.url);
}

const noMenuState: MenuState = { main: false, her: false, session: null, sidebar: true, panes: 1, undo: false };
// What the main window's and sessions' own windows' pages report, each.
const menuStates = new Map<WebContents, MenuState>();
const menuStateOf = (w: BrowserWindow | undefined) => (w && menuStates.get(w.webContents)) ?? noMenuState;
/** What the app menu is for: the window in front that shows sessions, or else the main window. */
export const currentMenuState = () => menuStateOf(menuWindow());
export const menuStateListeners = new Set<() => void>();
const reporting = new WeakSet<WebContents>();
let pending: Command | undefined;
// The page waiting for pairing requests, in whichever window (waitForPairings).
let waiting: WebContents | undefined;
const watched = new WeakSet<WebContents>();

/**
 * Hands a command to the main window's page (app menu, menu bar,
 * notifications), opening the window first if needed; a page still loading
 * gets it once it reports its menu state. A pairing request's goes to the
 * page waiting for requests, if one is (the first run's included). A session
 * with a window to itself opens there, unless the main window is asked for.
 */
export function command(c: Command, inMain = false) {
  if (c.startsWith("pairing:") && waiting) {
    const win = BrowserWindow.fromWebContents(waiting);
    win?.show();
    win?.focus();
    waiting.send("command", c);
    return;
  }
  const own = !inMain && c.startsWith("open:") ? sessionWindowOf(c.slice("open:".length)) : undefined;
  if (own) return bringForward(own);
  const win = showMain();
  if (menuStateOf(win).main) win.webContents.send("command", c);
  else pending = c;
}

/** Hands an app menu's command to the window the menu is for. */
export function menuCommand(c: Command) {
  const win = menuWindow();
  if (win && win !== mainWindow()) win.webContents.send("command", c);
  else command(c);
}

// Commands run in a terminal, by key: the page never passes command text.
const terminalCommands: Record<TerminalCommand, string> = {
  codexLogin: "codex login",
  claudeLogin: "claude",
  antigravityLogin: "hermesh agent login antigravity",
  copilotLogin: "copilot",
  opencodeLogin: "opencode auth login",
  qoderLogin: "qodercli",
  qoderCnLogin: "qoderclicn",
  qwenLogin: "qwen",
  qwenpawLogin: "qwenpaw models config",
  kimiLogin: "kimi",
  codebuddyLogin: "codebuddy",
  minimaxLogin: "mcode login",
  grokLogin: "grok",
  auggieLogin: "auggie login",
};

export function registerIPC() {
  if (process.platform === "darwin" && Number.parseInt(process.getSystemVersion(), 10) >= 14) registerPilot(trusted);
  ipcMain.on("open-settings", (e, tab?: string) => trusted(e) && showSettings(typeof tab === "string" ? tab : undefined));
  // From the settings window: open a session or narrow search in the main window.
  ipcMain.on("show-in-main", (e, f: { grant?: unknown; machine?: unknown; session?: unknown; her?: unknown }) => {
    if (!trusted(e) || typeof f !== "object" || f === null) return;
    const c: Command | undefined =
      typeof f.session === "string"
        ? `open:${f.session}`
        : typeof f.grant === "string"
          ? `searchGrant:${f.grant}`
          : typeof f.machine === "string"
            ? `searchMachine:${f.machine}`
            : typeof f.her === "string" && /^[\w-]+(\/(browser|computer))?$/.test(f.her)
              ? `her:${f.her}`
              : undefined;
    if (!c) return;
    // Asked for in a session's own window, the main window is meant.
    command(c, BrowserWindow.fromWebContents(e.sender) !== settingsWindow());
  });
  ipcMain.on("show-upgrade", (e) => trusted(e) && command("upgrade"));
  ipcMain.on("relaunch", (e) => {
    if (!trusted(e)) return;
    quitForRelaunch();
  });
  ipcMain.on("window-mode", (e, m) => trusted(e) && BrowserWindow.fromWebContents(e.sender) === mainWindow() && (m === "onboarding" || m === "main") && setMode(m));
  ipcMain.on("open-external", (e, url: string) => {
    if (trusted(e) && typeof url === "string" && isExternalWebUrl(url)) shell.openExternal(url);
  });
  ipcMain.on("menu-state", (e, s: MenuState) => {
    const win = BrowserWindow.fromWebContents(e.sender);
    if (!trusted(e) || !win || (win !== mainWindow() && !openSessionWindows().includes(win))) return;
    // A closed window's page shows nothing any more.
    if (!reporting.has(e.sender)) {
      reporting.add(e.sender);
      e.sender.once("destroyed", () => {
        menuStates.delete(e.sender);
        menuStateListeners.forEach((f) => f());
      });
    }
    menuStates.set(e.sender, s);
    if (s.main && pending && win === mainWindow()) {
      e.sender.send("command", pending);
      pending = undefined;
    }
    menuStateListeners.forEach((f) => f());
  });
  ipcMain.on("notice-target", (e, target: unknown, visible: unknown) => {
    if (!trusted(e) || e.senderFrame !== e.sender.mainFrame) return;
    if (typeof target === "string" && typeof visible === "boolean") setNoticeTarget(e.sender, target, visible);
  });
  ipcMain.on("window-panes", (e, p: WindowPanes | null) => {
    if (!trusted(e) || typeof p !== "object" || p === null) return;
    const count = (v: unknown) => Number.isInteger(v) && (v as number) >= 1 && (v as number) <= 4;
    if ((p.only === null || typeof p.only === "string") && count(p.cols) && count(p.rows)) setWindowPanes(e.sender, { only: p.only, cols: p.cols, rows: p.rows });
  });
  ipcMain.on("open-session-window", (e, sessionId: unknown, atPointer: unknown) => {
    if (trusted(e) && typeof sessionId === "string" && sessionId) openSessionWindow(sessionId, atPointer === true);
  });
  ipcMain.on("move-window", (e, on: unknown) => {
    if (trusted(e)) moveWindow(e.sender, on === true);
  });
  ipcMain.on("drag-session", (e, d: SessionDrag | null) => {
    if (!trusted(e)) return;
    if (d === null) return dragSession(e.sender, null);
    if (typeof d !== "object" || [d.sessionId, d.title, d.agent, d.where].some((x) => typeof x !== "string") || !Array.isArray(d.lines)) return;
    const lines = d.lines.filter((l) => typeof l?.text === "string").map((l) => ({ own: l.own === true, text: l.text }));
    dragSession(e.sender, { sessionId: d.sessionId, title: d.title, agent: d.agent, where: d.where, lines, out: d.out === true });
  });
  ipcMain.on("wait-pairings", (e, on: boolean) => {
    if (!trusted(e)) return;
    if (!on) {
      if (waiting === e.sender) waiting = undefined;
      return;
    }
    // A page closed or loaded again waits no more.
    if (!watched.has(e.sender)) {
      watched.add(e.sender);
      const gone = () => waiting === e.sender && (waiting = undefined);
      e.sender.on("destroyed", gone);
      e.sender.on("did-start-loading", gone);
    }
    waiting = e.sender;
    // One clicked before the page showed (the first run, still setting up).
    if (pending?.startsWith("pairing:")) {
      e.sender.send("command", pending);
      pending = undefined;
    }
  });
  ipcMain.handle("pick-directory", async (e) => {
    if (!trusted(e)) return null;
    const win = BrowserWindow.fromWebContents(e.sender);
    const r = await (win ? dialog.showOpenDialog(win, { properties: ["openDirectory", "createDirectory"] }) : dialog.showOpenDialog({ properties: ["openDirectory"] }));
    return r.canceled ? null : (r.filePaths[0] ?? null);
  });
  ipcMain.on("app-menu", (e, x: unknown, y: unknown) => {
    if (!trusted(e) || typeof x !== "number" || typeof y !== "number") return;
    Menu.getApplicationMenu()?.popup({ window: BrowserWindow.fromWebContents(e.sender) ?? undefined, x: Math.round(x), y: Math.round(y) });
  });
  // at: where the menu opens in the window (under a pop-up button); the pointer otherwise.
  ipcMain.handle("popup-menu", (e, items: MenuItem[], at?: { x: number; y: number }) => {
    if (!trusted(e) || !Array.isArray(items)) return null;
    return new Promise<string | null>((resolve) => {
      let chosen: string | null = null;
      const build = (items: MenuItem[]): Electron.MenuItemConstructorOptions[] =>
        items.map((it) => {
          if ("separator" in it) return { type: "separator" as const };
          const detail = it.detail ? String(it.detail) : "";
          const label = detail && process.platform !== "darwin" ? `${it.label}    ${detail}` : String(it.label);
          const sublabel = detail && process.platform === "darwin" ? detail : undefined;
          // An item that opens a menu cannot carry a check: its own first line inside says what is chosen.
          if (Array.isArray(it.submenu)) return { label, sublabel, submenu: build(it.submenu) };
          const accelerator = typeof it.accelerator === "string" ? { accelerator: it.accelerator, registerAccelerator: false } : {};
          return { label, sublabel, ...accelerator, enabled: it.enabled !== false, type: it.checked === undefined ? ("normal" as const) : ("checkbox" as const), checked: it.checked, click: () => (chosen = it.id) };
        });
      const where = at && typeof at.x === "number" && typeof at.y === "number" ? { x: Math.round(at.x), y: Math.round(at.y) } : {};
      Menu.buildFromTemplate(build(items)).popup({ window: BrowserWindow.fromWebContents(e.sender) ?? undefined, ...where, callback: () => setTimeout(() => resolve(chosen)) });
    });
  });
  ipcMain.on("run-in-terminal", (e, c: TerminalCommand) => {
    if (!trusted(e) || !(c in terminalCommands)) return;
    const agent = c.replace(/Login$/, "");
    void resolveTerminalProxyEnv(agent).then((proxyEnv) => platform.runInTerminal(c, terminalCommands[c], proxyEnv));
  });

  // Signing in (main/signin.ts). Failures come back as { error } with a
  // message for the person (the preload throws it).
  const answer =
    <A extends unknown[], T>(f: (...a: A) => T | Promise<T>) =>
    async (e: IpcMainInvokeEvent, ...a: A) => {
      if (!trusted(e)) return { error: "not allowed" };
      try {
        return { value: await f(...a) };
      } catch (err) {
        return { error: errorMessage(err) };
      }
    };
  ipcMain.handle("sign-in", (e, center: unknown, owner: unknown, another: unknown) => {
    if (!trusted(e)) return { error: "not allowed" };
    return signIn(String(center), typeof owner === "string" && owner ? owner : undefined, another === true, e.sender).then(
      (value) => ({ value }),
      (err: unknown) => ({ error: errorMessage(err) }),
    );
  });
  ipcMain.handle("complete-resume", answer(completeResume));
  ipcMain.handle("sign-in-pending", answer(signInPending));
  ipcMain.handle("cancel-sign-in", answer(cancelSignIn));
  ipcMain.handle("complete-sign-in", answer((o: { localMachine?: unknown }) => completeSignIn({ localMachine: o?.localMachine === true })));
  ipcMain.handle("connect-url", answer((center: unknown) => connectURL(String(center))));
  ipcMain.handle("computer-name", answer(platform.computerName));
  ipcMain.handle("ready-signer", answer(platform.readySigner));
  ipcMain.handle("signer-update", answer(platform.signerUpdate));
  ipcMain.handle("update-signer", answer(platform.updateSigner));
  ipcMain.handle("elevates-silently", answer(platform.elevatesSilently));
  ipcMain.on("open-elevation-settings", (e) => trusted(e) && platform.openElevationSettings());
  ipcMain.handle("take-links", (e) => {
    if (!trusted(e)) return { error: "not allowed" };
    const win = BrowserWindow.fromWebContents(e.sender);
    if (!win || (win !== mainWindow() && win !== settingsWindow())) return { value: [] };
    return { value: takeLinks(win === settingsWindow()) };
  });

  // A coding session's files (main/sessionFiles.ts): a page over the window, Quick Look, Downloads, Finder.
  const pageRect = (v: unknown) => {
    const r = v as Record<string, unknown> | null;
    return r && ["x", "y", "width", "height"].every((k) => typeof r[k] === "number" && Number.isFinite(r[k])) ? (r as unknown as PageRect) : null;
  };
  const fileRef = (v: unknown) => {
    const ref = refOf(v);
    if (!ref) throw new Error("no file");
    return ref;
  };
  ipcMain.handle("session-page-open", (e, file: unknown, rect: unknown) => {
    const ref = refOf(file);
    const r = pageRect(rect);
    if (!trusted(e) || !ref || !r) return { value: false };
    return openSessionPage(e.sender, ref, r).then((value) => ({ value }), (err: unknown) => ({ error: errorMessage(err) }));
  });
  ipcMain.on("session-page-place", (e, rect: unknown) => {
    if (!trusted(e)) return;
    if (rect === null) return placeSessionPage(e.sender, null);
    const r = pageRect(rect);
    if (r) placeSessionPage(e.sender, r);
  });
  ipcMain.on("session-page-close", (e) => trusted(e) && closeSessionPage(e.sender));
  ipcMain.handle("session-page-browser", answer((file: unknown) => openSessionPageInBrowser(fileRef(file))));
  const her = process.platform === "win32" ? "her.exe" : "her";
  const fontBinary = app.isPackaged
    ? path.join(process.resourcesPath, "..", process.platform === "darwin" ? "Helpers" : "bin", her)
    : process.env.HERMESH_HER_BIN || path.resolve(import.meta.dirname, "../../../../her/target/debug", her);
  ipcMain.handle("office-font", answer(officeFonts(fontBinary)));
  const destinations = new WeakMap<WebContents, Map<string, string>>();
  ipcMain.on("office-close-copy", (e, id: string) => {
    if (trusted(e)) destinations.get(e.sender)?.delete(id);
  });
  ipcMain.handle("office-save-copy", (e, name: unknown, bytes: unknown, id?: unknown, saveAs?: unknown) => answer(async () => {
    const win = BrowserWindow.fromWebContents(e.sender);
    if (!win) return null;
    let targets = destinations.get(e.sender);
    if (!targets) {
      targets = new Map();
      destinations.set(e.sender, targets);
      e.sender.once("did-navigate", () => destinations.delete(e.sender));
    }
    return saveOfficeCopy(targets, async (defaultPath, ext) => {
      const result = await dialog.showSaveDialog(win, {
        defaultPath,
        filters: [{ name: ext.toUpperCase(), extensions: [ext] }],
        properties: ["createDirectory", "showOverwriteConfirmation"],
      });
      return result.canceled ? null : result.filePath;
    }, name, bytes, id, saveAs);
  })(e));
  ipcMain.handle("session-file-save", answer((file: unknown, name: unknown) => saveSessionFile(fileRef(file), typeof name === "string" ? name : "file")));
  ipcMain.handle("session-file-reveal", answer((file: unknown) => revealSessionFile(fileRef(file))));
  ipcMain.handle("session-file-terminal", answer((file: unknown) => openSessionFileInTerminal(fileRef(file))));
  ipcMain.handle("session-file-quicklook", (e, file: unknown, name: unknown) => {
    const ref = refOf(file);
    if (!trusted(e) || !ref) return { error: "no file" };
    return quickLookSessionFile(e.sender, ref, typeof name === "string" ? name : "file").then(() => ({ value: undefined }), (err: unknown) => ({ error: errorMessage(err) }));
  });

  // Her (main/her.ts): a machine's console in its own window, an assistant's file saved to Downloads, and
  // signing in to ChatGPT, or to a connector a secure card connects, for a machine's Her.
  const id = (v: unknown) => (typeof v === "string" && v !== "" ? v : null);
  ipcMain.handle(
    "her-console",
    answer((machineId: unknown, page: unknown) => {
      const m = id(machineId);
      if (!m) throw new Error("no machine");
      const name = world.machines.find((x) => x.machineId === m)?.machineName ?? m;
      // A console page and item by its address's hash, e.g. "browser/connect" or "connectors/my-mcp"; nothing else.
      const at = typeof page === "string" && /^[a-z]+(\/[A-Za-z0-9_-]{1,32})?$/.test(page) ? page : undefined;
      return showHerConsole(m, i18n.t("main:herConsole", { name }), () => herConsoleURL(m), at);
    }),
  );
  ipcMain.handle(
    "her-save-file",
    answer((machineId: unknown, botId: unknown, file: unknown, sha: unknown) => {
      const [m, b, p] = [id(machineId), id(botId), id(file)];
      if (!m || !b || !p) throw new Error("no file");
      return saveHerFile(m, b, p, id(sha) ?? undefined);
    }),
  );
  ipcMain.handle(
    "her-share-file",
    (e: IpcMainInvokeEvent, machineId: unknown, botId: unknown, file: unknown, sha: unknown, at: unknown) =>
      answer(async () => {
        const [m, b, p] = [id(machineId), id(botId), id(file)];
        if (!m || !b || !p) throw new Error("no file");
        if (process.platform !== "darwin") return;
        const point = at as { x?: unknown; y?: unknown } | null;
        const where = point && typeof point.x === "number" && typeof point.y === "number" ? { x: point.x, y: point.y } : undefined;
        await shareHerFile(BrowserWindow.fromWebContents(e.sender), m, b, p, id(sha) ?? undefined, where);
      })(e),
  );
  ipcMain.handle(
    "her-read-file",
    answer((machineId: unknown, botId: unknown, file: unknown, sha: unknown) => {
      const [m, b, p] = [id(machineId), id(botId), id(file)];
      if (!m || !b || !p) throw new Error("no file");
      return readHerFile(m, b, p, id(sha) ?? undefined);
    }),
  );
  ipcMain.handle(
    "her-files-kept",
    answer((machineId: unknown, files: unknown) => {
      const m = id(machineId);
      if (!m || !Array.isArray(files)) throw new Error("no files");
      const pairs = files.flatMap((f) => (Array.isArray(f) && typeof f[0] === "string" && typeof f[1] === "string" ? [[f[0], f[1]] as [string, string]] : []));
      return herFilesKept(m, pairs);
    }),
  );
  ipcMain.handle(
    "her-chatgpt",
    answer((machineId: unknown) => {
      const m = id(machineId);
      if (!m) throw new Error("no machine");
      return signInHerChatGpt(m);
    }),
  );
  ipcMain.on("her-chatgpt-reopen", (e, machineId: unknown) => {
    const m = id(machineId);
    if (trusted(e) && m) reopenHerChatGpt(m);
  });
  ipcMain.on("her-chatgpt-cancel", (e, machineId: unknown) => {
    const m = id(machineId);
    if (trusted(e) && m) cancelHerChatGpt(m);
  });
  ipcMain.handle(
    "her-connector",
    answer((machineId: unknown, name: unknown) => {
      const [m, n] = [id(machineId), id(name)];
      if (!m || !n) throw new Error("no connector");
      return signInHerConnector(m, n);
    }),
  );
  ipcMain.on("her-connector-reopen", (e, machineId: unknown, name: unknown) => {
    const [m, n] = [id(machineId), id(name)];
    if (trusted(e) && m && n) reopenHerConnector(m, n);
  });
  ipcMain.on("her-connector-cancel", (e, machineId: unknown, name: unknown) => {
    const [m, n] = [id(machineId), id(name)];
    if (trusted(e) && m && n) cancelHerConnector(m, n);
  });

  // Notifications, the menu bar and opening at login (main/notify.ts, main/platform).
  ipcMain.handle("sf-symbol", (e, name: unknown) => (trusted(e) && typeof name === "string" ? renderSFSymbol(name) : ""));
  ipcMain.handle("preferences", (e) => (trusted(e) ? preferences() : null));
  ipcMain.handle("set-preferences", (e, p: Partial<Preferences>) => (trusted(e) && typeof p === "object" && p !== null ? setPreferences(p) : null));
  ipcMain.handle("login-item", (e) => (trusted(e) ? platform.loginItem() : null));
  ipcMain.handle("set-login-item", (e, on: unknown) => (trusted(e) && typeof on === "boolean" ? platform.setLoginItem(on) : null));
  ipcMain.handle("lid-sleep", (e) => {
    if (!trusted(e)) return null;
    refreshTrayLid();
    return platform.lidSleep();
  });
  ipcMain.handle("set-lid-sleep", (e, on: unknown) => {
    if (!trusted(e) || typeof on !== "boolean") return null;
    const res = platform.setLidSleep(on);
    refreshTrayLid();
    return res;
  });
  ipcMain.handle("daemon-needs-approval", (e) => trusted(e) && platform.daemonNeedsApproval());
  ipcMain.handle("daemon-state", (e) => (trusted(e) ? daemonInfo() : null));
  ipcMain.handle("start-daemon", (e) => (trusted(e) ? startBackgroundService() : undefined));
  ipcMain.handle("stop-daemon", (e) => (trusted(e) ? stopBackgroundService({ confirm: true }) : false));
  ipcMain.on("open-login-items", (e) => trusted(e) && platform.openLoginItems());
  ipcMain.on("open-activity-monitor", (e) => trusted(e) && platform.openProcessMonitor());
  // Her's computer use & Remote Desktop: System Settings panes, standalone window, and loopback stream.
  ipcMain.on("open-computer-permission", (e, kind: unknown) => trusted(e) && void openComputerPermission(kind));
  ipcMain.on("open-screen-window", (e, machineId: unknown, title: unknown) => {
    const m = id(machineId);
    if (!trusted(e) || !m) return;
    const name = world.machines.find((x) => x.machineId === m)?.machineName ?? m;
    showScreenWindow(m, typeof title === "string" && title ? title : i18n.t("main:screenWindow", { name }));
  });
  ipcMain.handle("screen-start", async (e, machineId: unknown, viewerName: unknown) => {
    if (!trusted(e)) return { error: "not allowed" };
    const m = id(machineId);
    if (!m) return { error: "no machine" };
    try {
      return { value: await startScreenStream(e.sender, m, typeof viewerName === "string" ? viewerName : "") };
    } catch (err) {
      return { error: errorMessage(err) };
    }
  });
  ipcMain.on("screen-send", (e, sessionKey: unknown, kind: unknown, payload: unknown) => {
    if (!trusted(e) || typeof sessionKey !== "string" || typeof kind !== "number" || !(payload instanceof Uint8Array)) return;
    sendScreenMessage(e.sender, sessionKey, kind, payload);
  });
  ipcMain.on("screen-stop", (e, sessionKey: unknown) => {
    if (trusted(e) && typeof sessionKey === "string") stopScreenStream(e.sender, sessionKey);
  });
  // A folder only, opened by the system's file browser or a terminal there: never a file or an app run.
  ipcMain.on("open-folder", (e, dir: unknown, to: unknown) => {
    if (trusted(e) && (to === "files" || to === "terminal") && typeof dir === "string" && path.isAbsolute(dir)) void openCheckedFolder(dir, to);
  });
  ipcMain.handle("open-session-folder", (e, sessionId: unknown, to: unknown) => {
    if (!trusted(e) || (to !== "files" && to !== "terminal") || typeof sessionId !== "string") return false;
    return openSessionFolder(sessionId, to);
  });
  // Only what erasing everything kept (hermeshd's kept-worktrees), never any path the page names.
  ipcMain.on("reveal-kept-worktree", (e, p) => {
    if (trusted(e) && typeof p === "string" && path.isAbsolute(p) && path.normalize(p).split(path.sep).includes("kept-worktrees")) shell.showItemInFolder(path.normalize(p));
  });

  // Updates (main/updater.ts).
  ipcMain.on("open-updates", (e, manual) => trusted(e) && openUpdates(manual === true));
  ipcMain.on("update-window-height", (e, height: unknown) => trusted(e) && sizeUpdates(e.sender, height));
  ipcMain.on("open-whats-new", (e) => trusted(e) && showWhatsNew());
  ipcMain.handle("snooze-update", (e) => trusted(e) && snooze());
  ipcMain.on("return-to-approval", (e) => trusted(e) && returnToApproval());
  ipcMain.on("updates-online", (e) => trusted(e) && catchUp());
  ipcMain.handle("update", (e) => (trusted(e) ? updateInfo() : null));
  ipcMain.on("check-for-updates", (e) => trusted(e) && check());
  ipcMain.on("download-update", (e) => trusted(e) && download());
  ipcMain.on("install-update", (e) => trusted(e) && install());
  ipcMain.handle("set-auto-download", (e, on: unknown) => (trusted(e) && typeof on === "boolean" ? setAutoDownload(on) : null));
  ipcMain.handle("github-star-check", (e) => (trusted(e) ? checkGitHubStar() : "offline"));
  ipcMain.handle("github-star-put", (e, preferWeb: unknown) => (trusted(e) ? starGitHubRepo(preferWeb === true) : "opened"));

  // Prevent app suspension while cross-environment session migration is actively transferring.
  let migrationPowerBlockerId: number | null = null;
  // Each window tells of its own transfers.
  const migrating = new Set<WebContents>();
  const releaseMigrationPowerHold = () => {
    if (migrationPowerBlockerId !== null && powerSaveBlocker.isStarted(migrationPowerBlockerId)) {
      powerSaveBlocker.stop(migrationPowerBlockerId);
    }
    migrationPowerBlockerId = null;
  };
  app.on("before-quit", releaseMigrationPowerHold);
  ipcMain.on("migration-power-hold", (e, active: unknown) => {
    if (!trusted(e)) return;
    if (active === true) {
      if (!migrating.has(e.sender)) {
        migrating.add(e.sender);
        e.sender.once("destroyed", () => migrating.delete(e.sender) && migrating.size === 0 && releaseMigrationPowerHold());
      }
      if (migrationPowerBlockerId === null || !powerSaveBlocker.isStarted(migrationPowerBlockerId)) {
        migrationPowerBlockerId = powerSaveBlocker.start("prevent-app-suspension");
      }
    } else {
      migrating.delete(e.sender);
      if (migrating.size === 0) releaseMigrationPowerHold();
    }
  });
}
