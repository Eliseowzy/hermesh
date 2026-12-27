import type { Appearance, DarkPalette, LightPalette } from "./appearance";
import type { DaemonInfo } from "./daemon";
import type { ChatGptSignIn, ConnectorSignIn } from "./herSignin";
import type { Language, LanguageChoice } from "./i18n";
import type { UpdateInfo } from "./update";

export type { Appearance, DarkPalette, LightPalette };

// What the preload script gives the page (window.hermesh). Everything else
// the page needs comes from hermeshd through app://hermesh/api.

/** detail: a second line under the label (macOS; elsewhere it follows the label). submenu: the item opens it and is not itself a choice. */
/** accelerator: a key shown beside the item (Electron's syntax), not registered: the page handles the key itself. */
export type MenuItem = { id: string; label: string; enabled?: boolean; checked?: boolean; detail?: string; accelerator?: string; submenu?: MenuItem[] } | { separator: true };

/** Commands from the app menu and the menu bar, handled by the page. */
export type Command =
  | "overview" | "newSession" | "search" | "find" | "nextAttention" | "nextActive"
  | "toggleInspector" | "toggleSidebar"
  | "newGrant" | "addMachine" | "addProject" | "enterCode"
  | "answer" | "interrupt" | "archive" | "unarchive" | "copySessionId" | "copyDiagnostics"
  | `open:${string}` | `pairing:${string}`
  | `searchGrant:${string}` | `searchMachine:${string}` | "undo" | "closePane" | "upgrade"
  /** The Her entry at an environment: `her:<machine id>` (a notification's). */
  | `her:${string}`
  /** A request to observe a session, answered in its share panel: `share:<session id>` (a notification's, docs/collaboration.md §3.1). */
  | `share:${string}`
  /** An email invite to this account, to accept: `shareInvite:<offer id>` (a notification's, §4.10). */
  | `shareInvite:${string}` | `publish:${string}`;

export type ScreenStreamEvent =
  | { sessionKey: string; kind: "video"; key: boolean; data: Uint8Array }
  | { sessionKey: string; kind: "state"; data: Uint8Array }
  | { sessionKey: string; kind: "status"; data: string }
  | { sessionKey: string; kind: "closed"; reason: string };

/**
 * What the menu bar panel shows (main/tray.ts): whether this Mac reaches the
 * Hermesh service (ok), is still being set up, or can't reach its own
 * background service; how many machines are online, how many sessions need
 * the owner (pairing requests included) and run; a downloaded update.
 */
export type TrayView = {
  state: "ok" | "down" | "setup" | "daemon" | "stopped" | "starting" | "stopping";
  online: number;
  attention: number;
  running: number;
  update: string;
  /** The device that sees and operates this Mac's screen now (Computer Control), "" when none does. */
  control: string;
  /** True when the app can start and stop the background service itself. */
  manageable: boolean;
  /** True when this MacBook stays awake with the lid closed while the background service runs. */
  lidAwake?: boolean;
};

/** The panel's buttons: the first session that needs the owner, the first that runs, the main window, settings, quit, restart to update, ending Computer Control, and starting/stopping the background service. */
export type TrayAction = "attention" | "running" | "open" | "settings" | "quit" | "install" | "stopControl" | "startDaemon" | "stopDaemon";

/** Fixed commands the page may ask to run in Terminal (by key, never by text). */
export type TerminalCommand =
  | "codexLogin"
  | "claudeLogin"
  | "antigravityLogin"
  | "copilotLogin"
  | "opencodeLogin"
  | "qoderLogin"
  | "qoderCnLogin"
  | "qwenLogin"
  | "qwenpawLogin"
  | "kimiLogin"
  | "codebuddyLogin"
  | "minimaxLogin"
  | "grokLogin"
  | "auggieLogin";

/** A macOS permission Her's computer use needs on this Mac (docs/her-server.md §4.4). */
export type ComputerPermission = "accessibility" | "screen";

/** A file of a coding session at a turn ("" for as it is now), within the session's folder (docs/session-files.md). */
export type SessionFileRef = {
  session: string;
  run: string;
  path: string;
  /** A file the owner sent with a prompt, read from its blob on the machine; `path` is its name. */
  blob?: { machine: string; sha: string };
};
/** Where a page's view goes over the window, in the page's coordinates. */
export type PageRect = { x: number; y: number; width: number; height: number };
/** What a page shown tells or asks of the app: a web address to open, or the page's document title. */
export type SessionPageEvent = { kind: "link"; url: string } | { kind: "title"; title: string };
export type StarCheck = "starred" | "canStar" | "openWeb" | "offline";
export type StarResult = "starred" | "opened";

/** only: the session shown, when it is shown alone. */
export type WindowPanes = { only: string | null; cols: number; rows: number };
/** What a dragged session's picture shows. out: the pointer is outside the window. */
export type SessionDrag = { sessionId: string; title: string; agent: string; where: string; lines: { own: boolean; text: string }[]; out: boolean };

export type Bridge = {
  platform: string;
  /** The window's material shows through the sidebar (macOS's vibrancy, Windows 11's Mica). */
  material: boolean;
  userName: string;
  version: string;
  /** The app's language, chosen by the main process for this run (main/language.ts). */
  language: Language;
  /** The app's appearance at the time this window was created, so its first frame matches without waiting for IPC. */
  appearance?: Appearance;
  preferredLight?: LightPalette;
  preferredDark?: DarkPalette;
  /** macOS's major version, 0 elsewhere: System Settings names its lists by it. */
  macos: number;
  pilot?(op: "status" | "enable" | "disable" | "settings" | "show"): Promise<boolean>;
  onPilotEnabled?(cb: (on: boolean) => void): () => void;
  /** Opens the pane of System Settings where the owner allows a computer use permission (main/computer.ts). */
  openComputerPermission(kind: ComputerPermission): void;
  /** Opens or focuses an environment's Remote Desktop window (#screen/<machineId>). */
  openScreenWindow(machineId: string, title: string): void;
  /** Starts a Remote Desktop stream after confirming OpenScreen in the signer. */
  startScreenStream(machineId: string, viewerName: string): Promise<string>;
  /** Sends an input/move/keyframe frame on an active Remote Desktop stream. */
  sendScreenMessage(sessionKey: string, kind: number, payload: Uint8Array): void;
  /** Ends an active Remote Desktop stream. */
  stopScreenStream(sessionKey: string): void;
  /** Receives frames and status updates from active Remote Desktop streams in this window. */
  onScreenStream(cb: (ev: ScreenStreamEvent) => void): () => void;
  /**
   * A session in a window of its own (#session/<id>), the window it is dragged from left as it is. One that already
   * shows this session alone is brought forward instead; atPointer: opened, or moved, to where the pointer is.
   */
  openSessionWindow(sessionId: string, atPointer?: boolean): void;
  /** What this window's session area shows: the window's least size follows it, and a session shown alone is found again. */
  setWindowPanes(panes: WindowPanes): void;
  /** This window follows the pointer, until false: dragged by something that is not of its drag region. */
  moveWindow(on: boolean): void;
  /** A session being dragged: outside the window, a small picture of the window it would open follows the pointer. null: let go. */
  dragSession(drag: SessionDrag | null): void;
  /** The picture's own page: what it shows, as the drag goes on. */
  onDragSession(cb: (drag: SessionDrag & { open: boolean }) => void): () => void;
  /** The settings window, on a tab ("grants"), optionally with an item in it selected ("env/<machine id>", "grants/<grant id>"; settingsRoute.ts). */
  openSettings(tab?: string): void;
  /** In the settings window: another tab was asked for while it is open ("grants", "env/<id>"). */
  onSettingsTab(cb: (tab: string) => void): () => void;
  /** Whether this window has the focus: now, and whenever it changes. */
  onWindowFocus(cb: (focused: boolean) => void): () => void;
  /** Whether this window is visible on screen (not hidden or minimized): now, and whenever it changes. */
  onWindowVisible?(cb: (visible: boolean) => void): () => void;
  /** Shows the main window with its session list narrowed to a grant (its client id) or a machine. */
  showInMain(filter: { grant: string } | { machine: string } | { session: string } | { her: string }): void;
  /** Shows the main window joining the owner as a trusted device (a machine only becoming one). */
  showUpgrade(): void;
  /** Windows: shows the app menu at x, y (the window's menu bar stays hidden). */
  showAppMenu(x: number, y: number): void;
  /** Shows a native menu at the pointer, or at `at` in the window (under a pop-up button); resolves to the chosen item's id. */
  popupMenu(items: MenuItem[], at?: { x: number; y: number }): Promise<string | null>;
  /** Tells the renderer memory is short (webFrame.clearCache): it drops caches and gives back what its allocators keep (renderer/src/memory.ts). */
  releaseMemory(): void;
  /** macOS: renders an allowlisted system SF Symbol to a PNG data URL ("" elsewhere or when unavailable). */
  sfSymbol?(name: string): Promise<string>;
  onCommand(cb: (c: Command) => void): () => void;
  /** Tells the app menu what the page shows, so its items enable and check right. */
  setMenuState(state: MenuState): void;
  /** Reports the notification target visible in this window. */
  setNoticeTarget(target: string, visible: boolean): void;
  /** The page waits for pairing requests (Connect Your Agent, Add Machine, Add Trusted Device): their notifications come to it. */
  waitForPairings(on: boolean): void;
  openExternal(url: string): void;
  pickDirectory(): Promise<string | null>;
  /** Where a file given to the page (picked, dropped, pasted) is on this computer; empty for one that is not a file there. */
  pathForFile(file: File): string;
  /** A machine's Her console, in a window of its own (docs/her-server.md §5.3); at `page`, its address's hash ("browser/connect"). */
  openHerConsole(machineId: string, page?: string): Promise<void>;
  /** Shows a session's page (an HTML file) in a view of its own over `rect`, with no network, reading its folder from the session's machine. */
  openSessionPage(file: SessionFileRef, rect: PageRect): Promise<boolean>;
  /** Moves the page's view to `rect`; null hides it (something of the app's is over it). */
  placeSessionPage(rect: PageRect | null): void;
  closeSessionPage(): void;
  onSessionPage(cb: (e: SessionPageEvent) => void): () => void;
  /** The page with the web files of its folder, in the default browser (the owner's click: it has the network there). */
  openSessionPageInBrowser(file: SessionFileRef): Promise<void>;
  /** A session's file in Quick Look, read from its machine. */
  quickLookSessionFile(file: SessionFileRef, name: string): Promise<void>;
  /** Exact installed font for desktop rendering, or null to use bundled fonts. */
  officeFont(family: string, bold: boolean, italic: boolean): Promise<Uint8Array | null>;
  /** Returns the selected name, or null on cancellation. Omit id for a one-off export. */
  saveOfficeCopy(name: string, bytes: Uint8Array, id?: string, saveAs?: boolean): Promise<string | null>;
  closeOfficeCopy(id: string): void;
  /** A session's file saved to Downloads (a number added when its name is taken), and shown there. */
  saveSessionFile(file: SessionFileRef, name: string): Promise<void>;
  /** A session's file or folder in the system's file browser, when the session works on this computer and it is there; false otherwise. */
  revealSessionFile(file: SessionFileRef): Promise<boolean>;
  /** A terminal in a session's folder, or in the folder its file is in, as `revealSessionFile`. */
  openSessionFileInTerminal(file: SessionFileRef): Promise<boolean>;
  /** Saves a file from an assistant's folder on its machine to Downloads, and shows it there; `sha`: a file Her sent, from this computer's copy when it has one. */
  saveHerFile(machineId: string, botId: string, path: string, sha?: string): Promise<void>;
  /** macOS's share menu for a file from an assistant's folder, at `at` in the window (nothing elsewhere); `sha`: a file Her sent. */
  shareHerFile(machineId: string, botId: string, path: string, sha?: string, at?: { x: number; y: number }): Promise<void>;
  /** A file from an assistant's folder on its machine, read whole to show in the window (a PDF); with `sha`, a file Her sent, kept on this computer by its hash once read (docs/her-deliverables.md §4.5). */
  readHerFile(machineId: string, botId: string, path: string, sha?: string): Promise<Uint8Array>;
  /** Which of the files Her sent this computer keeps, by their hash: [hash, name] each. */
  herFilesKept(machineId: string, files: [string, string][]): Promise<string[]>;
  /** Signs in to ChatGPT for a machine's Her in the browser (shared/herSignin.ts); resolves once it ended. */
  signInHerChatGpt(machineId: string): Promise<ChatGptSignIn>;
  /** Opens the browser again at the sign-in under way for a machine. */
  reopenHerChatGpt(machineId: string): void;
  /** Stops the sign-in under way for a machine: it ends cancelled. */
  cancelHerChatGpt(machineId: string): void;
  /** Signs in to a connector of a machine's Her in the browser, for a secure card (shared/herSignin.ts); resolves once it ended. */
  signInHerConnector(machineId: string, name: string): Promise<ConnectorSignIn>;
  /** Opens the browser again at a connector's sign-in under way. */
  reopenHerConnector(machineId: string, name: string): void;
  /** Stops a connector's sign-in under way: it ends cancelled, on her's side too. */
  cancelHerConnector(machineId: string, name: string): void;
  runInTerminal(c: TerminalCommand): void;
  /** The compact first-run window, or the main window. */
  setWindowMode(mode: "onboarding" | "main"): void;
  /** Starts the browser sign-in (or opens the browser again for the one under way); the link comes back through onLink. */
  signIn(center: string, owner?: string, another?: boolean): Promise<void>;
  /** Signs this device in again to the owner it signed out of, with the link code the browser sent back (no Touch ID). */
  completeResume(): Promise<void>;
  /** A browser sign-in is under way (also one started before the app was restarted). */
  signInPending(): Promise<boolean>;
  cancelSignIn(): Promise<void>;
  /** Makes this computer the owner's first trusted device with the link code the browser sent back (Setup, one Touch ID). */
  completeSignIn(o: { localMachine: boolean }): Promise<void>;
  /** Where a center's devices connect (its .well-known/hermesh.json). */
  connectURL(center: string): Promise<string>;
  /** This computer's name as the person sees it. */
  computerName(): Promise<string>;
  /** Before hermeshd asks for a new root key: the signer is there (Windows sets it up, with one UAC prompt). */
  readySigner(): Promise<void>;
  /** The installed signer's version, when the app carries a newer one. */
  signerUpdate(): Promise<string | undefined>;
  /** Puts the app's signer in place of the installed one (Windows: one UAC prompt). */
  updateSigner(): Promise<void>;
  /** With the signer set up, programs become administrator here without asking (Windows: UAC off or Never notify). */
  elevatesSilently(): Promise<boolean>;
  /** Opens the system's User Account Control settings. */
  openElevationSettings(): void;
  /** hermesh:// links the app received (sign-in, join and wake), also those that came before the page subscribed. */
  onLink(cb: (url: string, another: boolean) => void): () => void;
  /** What the main process does on its own: notifications and the menu bar (stored in the app's profile). */
  getPreferences(): Promise<Preferences>;
  setPreferences(p: Partial<Preferences>): Promise<Preferences>;
  onPreferences(cb: (p: Preferences) => void): () => void;
  /** Quits and opens the app again (a new language takes effect). */
  relaunch(): void;
  /** Whether the app opens at login (Open Hermesh at login). */
  loginItem(): Promise<LoginItem>;
  setLoginItem(on: boolean): Promise<LoginItem>;
  /** Whether this MacBook keeps running with the lid closed (SMAppService.daemon). */
  lidSleep(): Promise<LidSleep>;
  setLidSleep(on: boolean): Promise<LidSleep>;
  /** hermeshd's background service waits for the person to allow it in System Settings › Login Items. */
  daemonNeedsApproval(): Promise<boolean>;
  /** Current state of the background service and whether the app manages it. */
  daemonState(): Promise<DaemonInfo>;
  onDaemonState(cb: (d: DaemonInfo) => void): () => void;
  /** Starts the background service (when stopped). */
  startDaemon(): Promise<void>;
  /** Stops the background service after confirming its impact with the user; true when stopped. */
  stopDaemon(): Promise<boolean>;
  /** Opens System Settings › Login Items. */
  openLoginItems(): void;
  /** Opens Activity Monitor (this Mac out of processes: the person finds what holds them). */
  openActivityMonitor(): void;
  /** Opens a project's folder on this computer in its file browser or a terminal. */
  openFolder(path: string, to: "files" | "terminal"): void;
  /** Opens a local session's working folder (its git worktree when present, else its project folder) in Finder/Explorer or terminal. */
  openSessionFolder(sessionId: string, to: "files" | "terminal"): Promise<boolean>;
  /** Shows in Finder a worktree erasing everything kept (it had uncommitted changes). */
  revealKeptWorktree(path: string): void;
  /** The app's updates (main/updater.ts). */
  openUpdates(manual?: boolean): void;
  /** Fit the update window to its content, within the display work area. */
  updateWindowHeight(height: number): void;
  openWhatsNew(): void;
  snoozeUpdate(): Promise<void>;
  returnToApproval(): void;
  getUpdate(): Promise<UpdateInfo>;
  onUpdate(cb: (u: UpdateInfo) => void): () => void;
  checkForUpdates(): void;
  /** Downloads the available update (when automatic download is off). */
  downloadUpdate(): void;
  /** Restart to Update: quits, installs the downloaded update and opens the new version. */
  installUpdate(): void;
  /** Download updates automatically. */
  setAutoDownload(on: boolean): Promise<UpdateInfo>;
  /** The menu bar panel: what it shows, and its changes. */
  trayView(): Promise<TrayView | null>;
  onTrayView(cb: (v: TrayView) => void): () => void;
  trayAction(a: TrayAction): void;
  /** The panel's content height, which the window takes. */
  traySize(height: number): void;
  /** Checks whether Hermesh is already starred on GitHub or can be starred in one click via local `gh`. */
  checkGitHubStar(): Promise<StarCheck>;
  /** Stars Hermesh in one click via local `gh`, or opens the GitHub repository in the default browser. */
  starGitHubRepo(preferWeb?: boolean): Promise<StarResult>;
  /** Holds or releases a system sleep blocker while cross-environment session migration is in flight. */
  setMigrationPowerHold(active: boolean): void;
};

export type Preferences = {
  appearance: Appearance;
  /** Which light and dark palettes "system" switches between (updated when the person picks one directly). */
  preferredLight?: LightPalette;
  preferredDark?: DarkPalette;
  notifyHerReply: boolean;
  notifyHerRequest: boolean;
  notifyStarted: boolean;
  notifyQuestion: boolean;
  notifyResult: boolean;
  /** This computer says whether it is in use, once the owner asked for it on a phone (docs/notifications-presence.md). */
  reportInUse: boolean;
  /** A dot on the menu bar icon when something needs the owner. */
  menuBadge: boolean;
  /** The app's language; a change takes effect when the app next starts. */
  language: LanguageChoice;
  /**
   * Hermesh opens in the menu bar at login, and its background service with it (docs/settings-environments.md
   * §5.4). Quitting the app always leaves the service running; the menus stop it.
   */
  launchAtLogin: boolean;
  /** Keep this MacBook awake when the lid is closed while the background service runs. */
  keepAwakeLidClosed: boolean;
};

/** needsApproval: macOS waits for the person to allow it in System Settings › Login Items. */
export type LoginItem = { on: boolean; needsApproval: boolean };
export type LidSleep = { supported: boolean; on: boolean; needsApproval: boolean };

export type MenuState = {
  main: boolean;
  /** The Her entry shows. */
  her: boolean;
  session: null | {
    interruptible: boolean;
    answerable: boolean;
    archivable: boolean;
    archived: boolean;
    inspector: boolean;
    /** Its grant (client id and label) and project, for Show Only Sessions by/in “…”. */
    grant: string;
    grantLabel: string;
    project: string;
  };
  sidebar: boolean;
  /** How many panes the session area shows: ⌘W closes one while there are more. */
  panes: number;
  /** The toast offers Undo (⌘Z undoes it rather than typing). */
  undo: boolean;
};

declare global {
  interface Window {
    hermesh?: Bridge;
  }
}
