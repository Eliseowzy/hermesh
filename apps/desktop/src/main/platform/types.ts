import type { BrowserWindow, BrowserWindowConstructorOptions, Rectangle } from "electron";
import type { LidSleep, LoginItem, TerminalCommand } from "../../shared/bridge";
import { formatPosixProxyLines, formatPowerShellProxyPrefix, type TerminalProxyEnv } from "../../shared/terminalProxy";

/** The kinds of window, for their frames. */
export type WindowKind = "main" | "onboarding" | "settings" | "auxiliary" | "panel";

export { formatPosixProxyLines, formatPowerShellProxyPrefix, type TerminalProxyEnv };

/**
 * What differs between the systems the app runs on (docs/windows.md §5.1, docs/linux.md §7.1):
 * one implementation each, chosen once at start (platform/index.ts).
 */
export interface Platform {
  /** The pages' data-platform token. */
  token: "mac" | "win" | "linux";
  /** The installed app runs hermeshd itself; development and test runs use a daemon of their own. */
  installed: boolean;
  /** The window's material shows through the sidebar: macOS's vibrancy, Windows 11's Mica. */
  material: boolean;
  /** True when the app may start here; otherwise it has moved, or is quitting. */
  settle(): Promise<boolean>;
  /** The installer started this run to set the app up or remove it (Windows): it does that and quits. */
  installerEvent(): boolean;
  /** Takes hermesh:// links (sign-in, join and wake). */
  registerLinks(): void;
  /** Registers hermeshd with the OS and starts it now if it is not running. */
  registerDaemon(): void;
  /** Starts hermeshd now (and registers it if needed). */
  startDaemon(): Promise<void>;
  /** Gracefully stops hermeshd and waits briefly for it to exit. */
  stopDaemon(): Promise<void>;
  /** Restarts hermeshd (after an update brought another version). */
  restartDaemon(why: string): void;
  /** The owner turned hermeshd's start off in the system's settings. */
  daemonNeedsApproval(): boolean;
  /** Opening the app at login. */
  loginItem(): LoginItem | Promise<LoginItem>;
  setLoginItem(on: boolean): LoginItem | Promise<LoginItem>;
  /** Keeping a MacBook running when the lid is closed. */
  lidSleep(): LidSleep | Promise<LidSleep>;
  setLidSleep(on: boolean): LidSleep | Promise<LidSleep>;
  /** This run was started at login: the app lives in the menu bar or notification area only. */
  openedAtLogin(): boolean;
  /** The system's settings for what starts at login. */
  openLoginItems(): void;
  /** The signer's program and the arguments for the app's language, where it is the app's child (macOS). */
  signer(language: string): { bin: string; args: string[] } | undefined;
  /** Before hermeshd asks for a new root key: the signer is there (Windows sets it up, with one UAC prompt). */
  readySigner(): Promise<void>;
  /** Starts the signer when it is set up as an OS task of its own (Windows) and not watching hermeshd; never prompts. */
  startSigner(): void;
  /** The installed signer's version, when the app carries a newer one (Windows: the signer is a copy in Program Files). */
  signerUpdate(): Promise<string | undefined>;
  /** Sets the app's signer up over the installed one (Windows: one UAC prompt). */
  updateSigner(): Promise<void>;
  /** With the signer set up, programs become administrator here without asking (Windows' UAC off or set to Never notify), and so can approve. */
  elevatesSilently(): Promise<boolean>;
  /** The system's settings for that (User Account Control). */
  openElevationSettings(): void;
  /** Runs one of a fixed set of commands in a terminal window of the system's. */
  runInTerminal(c: TerminalCommand, command: string, proxyEnv?: TerminalProxyEnv): void;
  /** Opens a folder in the system's file browser (Finder, File Explorer) or a terminal there; anything but a folder, not at all. */
  openFolder(dir: string, to: "files" | "terminal"): void;
  /** Opens the system's list of processes (Activity Monitor, Task Manager). */
  openProcessMonitor(): void;
  /** This computer's name, as the person sees it. */
  computerName(): Promise<string>;
  /** A window's frame: its title bar and material. */
  frame(kind: WindowKind): BrowserWindowConstructorOptions;
  /** Updates a main or settings window's sidebar material and background when appearance changes. */
  applyMaterial(win: BrowserWindow, glass: boolean, backgroundColor: string): void;
  /** Places the window's own buttons for its mode (macOS's traffic lights). */
  placeButtons(win: BrowserWindow, kind: WindowKind): void;
  /** Moves the window to bounds, animated. */
  grow(win: BrowserWindow, bounds: Rectangle): void;
}
