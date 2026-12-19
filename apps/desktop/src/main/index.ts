import { app, nativeTheme, net, protocol } from "electron";
import path from "node:path";
import { pathToFileURL } from "node:url";
import { applySystemWords } from "../shared/i18n";
import { daemonInfo, initDaemonControl, startBackgroundService, stopBackgroundService } from "./daemon";
import { forward, forwardedCalls, openUpstream } from "./gateway";
import { registerIPC } from "./ipc";
import { chooseLanguage } from "./language";
import { setAppMenu } from "./menu";
import { watchActivity } from "./activity";
import { applyAppearance, lidSleepListeners, launchAtLoginListeners, migrateLaunchAtLogin, posted, preferences, watch } from "./notify";
import { dataDir, socketPath } from "./paths";
import { collectDesktopSnapshot, startPerfServer } from "./perf";
import { platform } from "./platform";
import { keepSignerRunning } from "./signer";
import { receiveLink } from "./signin";
import { showTray, trayState } from "./tray";
import { startUpdater } from "./updater";
import { devURL, mainWindow, showMain, syncWindowsAppearance } from "./windows";

const rendererDir = path.join(import.meta.dirname, "../renderer");
// pdf.js (a PDF over the window) decodes some images with WebAssembly and draws some through blob: URLs.
const csp = "default-src 'self'; script-src 'self' 'wasm-unsafe-eval'; img-src 'self' data: blob: https:; style-src 'self' 'unsafe-inline'; connect-src 'self'; object-src 'none'; base-uri 'none'; frame-ancestors 'none'";

// The window profile lives in a folder of its own inside Hermesh's data
// directory (Electron's default would be that directory itself, hermeshd's).
// Tests run each instance with its own profile (and so its own single-instance lock).
app.setPath("userData", !app.isPackaged && process.env.HERMESH_USER_DATA ? process.env.HERMESH_USER_DATA : path.join(dataDir(), "desktop"));
chooseLanguage();
if (platform.token !== "mac") applySystemWords(platform.token);

protocol.registerSchemesAsPrivileged([
  // codeCache: V8 keeps the renderer's compiled script between launches.
  { scheme: "app", privileges: { standard: true, secure: true, supportFetchAPI: true, corsEnabled: true, stream: true, codeCache: true } },
  // A coding session's page and its folder, read from the session's machine (main/sessionFiles.ts); video and audio by ranges.
  { scheme: "hermesh-file", privileges: { standard: true, secure: true, supportFetchAPI: true, corsEnabled: true, stream: true } },
]);

// Before the single-instance lock: an update's event comes while the app runs.
const installerEvent = platform.installerEvent();
if (installerEvent || !app.requestSingleInstanceLock()) app.quit();

function serve() {
  // In development the page comes from the Vite server, a different origin.
  const cors: Record<string, string> = devURL
    ? { "access-control-allow-origin": new URL(devURL).origin, "access-control-allow-headers": "*", "access-control-allow-methods": "POST", "access-control-expose-headers": "*" }
    : {};
  protocol.handle("app", async (req) => {
    const url = new URL(req.url);
    if (url.host !== "hermesh") return new Response("not found", { status: 404 });
    if (url.pathname.startsWith("/api/")) return forward(req, url.pathname.slice(4), socketPath(), cors);
    if (devURL) return new Response("not found", { status: 404 });
    // Static files of the renderer, never outside its directory.
    const file = path.normalize(path.join(rendererDir, decodeURIComponent(url.pathname === "/" ? "/index.html" : url.pathname)));
    if (!file.startsWith(rendererDir + path.sep)) return new Response("not found", { status: 404 });
    const res = await net.fetch(pathToFileURL(file).toString());
    const headers = new Headers(res.headers);
    if (file.endsWith(".html")) headers.set("content-security-policy", csp);
    return new Response(res.body, { status: res.status, headers });
  });
}

// hermesh:// links (sign-in, join and wake): macOS hands them to the running app;
// Windows and Linux start a second instance with the link as an argument.
// Only the installed app takes the scheme, not development and test runs.
const linkArg = (argv: string[]) => argv.find((a) => a.startsWith("hermesh://"));
let started = false;
const pendingLinks: string[] = [];
function openLink(url: string) {
  if (started) receiveLink(url);
  else pendingLinks.push(url);
}
app.on("open-url", (e, url) => {
  e.preventDefault();
  openLink(url);
});
app.on("second-instance", (_e, argv) => {
  const url = linkArg(argv);
  if (url) openLink(url);
  else if (started) showMain();
});

app.whenReady().then(async () => {
  // Quitting still reaches ready: nothing of the app's runs for the installer.
  if (installerEvent) return;
  applyAppearance();
  nativeTheme.on("updated", () => syncWindowsAppearance());
  if (!(await platform.settle())) return;
  platform.registerLinks();
  serve();
  registerIPC();
  initDaemonControl();
  platform.registerDaemon();
  void migrateLaunchAtLogin(() => platform.loginItem(), (on) => platform.setLoginItem(on));
  launchAtLoginListeners.add((on) => void platform.setLoginItem(on));
  if (preferences().keepAwakeLidClosed) void platform.setLidSleep(true);
  lidSleepListeners.add((on) => void platform.setLidSleep(on));
  setAppMenu();
  watch();
  watchActivity();
  const stopSigner = keepSignerRunning(socketPath());
  const stopPerf = startPerfServer();
  app.on("will-quit", () => {
    stopPerf();
    stopSigner();
  });
  started = true;
  const url = linkArg(process.argv);
  if (url) receiveLink(url);
  pendingLinks.splice(0).forEach(receiveLink);
  if (!platform.openedAtLogin()) showMain();
  showTray();
  startUpdater();
  app.on("activate", () => showMain());
});

// Hermesh stays in the menu bar or the notification area: notifications come from here.
app.on("window-all-closed", () => {});

// For end-to-end tests (evaluated in the main process by Playwright).
Object.assign(globalThis, {
  hermeshTest: {
    openUpstream,
    forwardedCalls,
    mainWindow,
    notifications: () => posted,
    tray: trayState,
    daemon: () => ({ info: daemonInfo(), start: startBackgroundService, stop: stopBackgroundService }),
    perfSnapshot: collectDesktopSnapshot,
    frame: (kind: "main" | "onboarding" | "settings" | "auxiliary" | "panel") => platform.frame(kind),
  },
});
