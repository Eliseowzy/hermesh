import { _electron as electron, expect, type ElectronApplication, type Locator, type Page } from "@playwright/test";
import { execFile, execFileSync } from "node:child_process";
import fs from "node:fs";
import os from "node:os";
import path from "node:path";
import { promisify } from "node:util";

export type Fixture = {
  socket: string;
  sessions: Record<string, string>;
  cli: string;
  cliEnv: string[];
  /** Owner daemons nobody has set up yet (first-run tests; each can be set up once). */
  fresh: { socket: string; relayURL: string; claimCode: string; gate?: string }[];
  /** A second Mac's daemon (its process group), a machine only with a session on it; 0 when none. */
  otherMac: number;
  /** On Windows, the folder of an older signer, as if set up. */
  oldSigner?: string;
  /** A connector's service that signs in with OAuth, for Her to ask for on a secure card (TestDesktopHer). */
  connector?: string;
  /** This Mac's her home, to change a file Her sent as her model would (TestDesktopHerDeliveries). */
  herHome?: string;
  /** her-mock's model service, where a service added by its address answers under /gateway/v1 (TestDesktopHerPage). */
  modelService?: string;
  /** her's ChatGPT fixture, standing in for OpenAI (TestDesktopHerChatGPT). */
  chatgpt?: string;
  /** The file of the methods this Mac's her acts as if it lacked, read when her starts (TestDesktopHerOlder). */
  herWithout?: string;
  /** The socket of this fixture’s Her instance, for the spec to restart it as an update does (TestDesktopHerOlder). */
  herSocket?: string;
  /**
   * old-box, a machine from before Her (TestDesktopHerBeforeHer): the file that says so while it holds 1, and the
   * start of its hermeshd's command line, for the spec to stop it so that it starts again as it is now.
   */
  beforeHer?: string;
  beforeHerDaemon?: string;
  screenLog?: string;
  /** A phone of the owner's, played by the test (TestDesktopActivity). */
  phone?: string;
  githubMock?: string;
  remoteUpdate?: { machineId: string; controlURL: string };
  /** A fake Feishu, where POST /e2e/scan scans its QR code (TestDesktopHerChannels). */
  feishu?: string;
  /** A fake WeChat, where POST /e2e/scan {owner, code} scans its QR code (TestDesktopHerChannels). */
  weixin?: string;
  /** Project aurora's repository, which has icons, and where this Mac's hermeshd serves its metrics (project-icons.spec.ts). */
  iconRepo?: string;
  metrics?: string;
};

/** Loaded first in every launch: the app's windows open without taking focus. */
export const background = path.join(import.meta.dirname, "background.cjs");

export const fixture: Fixture = JSON.parse(fs.readFileSync(process.env.HERMESH_E2E_FIXTURE ?? "", "utf8"));

/**
 * Starts the built app (pnpm build) against the fixture's daemon (or the one
 * at socket), with a new profile unless given one. The app follows the
 * system's languages, which macOS lets a single run override
 * (-AppleLanguages; on Windows and Linux the app reads HERMESH_TEST_LANGUAGES); the
 * tests read the app in Chinese unless they ask for other languages
 * (language.spec.ts).
 */
export async function launch(
  socket = fixture.socket,
  // systemColors: pages see the app's own light or dark (Playwright makes them light otherwise).
  // dark: the app in dark; args: more of Electron's (the download page's screenshots).
  // start: leave the window on the start page it picks (docs/her-team.md §14.1); otherwise the fixture's owner
  // window is put on Work, where most specs begin.
  o: { systemLanguages?: string[]; profile?: string; systemColors?: boolean; dark?: boolean; args?: string[]; env?: Record<string, string>; start?: boolean } = {},
): Promise<{ app: ElectronApplication; page: Page }> {
  const languages = o.systemLanguages ?? ["zh-Hans"];
  const cleanEnv = { ...process.env };
  delete cleanEnv.ELECTRON_RUN_AS_NODE;
  const app = await electron.launch({
    args: ["-r", background, path.join(process.env.HERMESH_DESKTOP_OUT || path.join(import.meta.dirname, "..", "out"), "main", "index.js"), "-AppleLanguages", `(${languages.join(", ")})`, ...(o.args ?? [])],
    // Its own profile, so app instances of parallel runs don't meet.
    env: {
      ...cleanEnv,
      HERMESH_SOCKET: socket,
      ...(process.platform !== "darwin" ? { HERMESH_TEST_LANGUAGES: languages.join(",") } : {}),
      HERMESH_USER_DATA: o.profile ?? fs.mkdtempSync(path.join(os.tmpdir(), "hmdesk-")),
      ...o.env,
    },
    ...(o.systemColors ? { colorScheme: null } : o.dark ? { colorScheme: "dark" as const } : {}),
  });
  const page = await app.firstWindow();
  if (socket === fixture.socket && !o.start) await openWork(app, page);
  return { app, page };
}

/**
 * View → Work (⌘1), once the sidebar shows, so the window listens: a choice made before the start page is picked
 * keeps it from being picked.
 */
export async function openWork(app: ElectronApplication, page: Page): Promise<void> {
  await page.locator(".side-nav").waitFor({ timeout: 30_000 });
  await app.evaluate(({ Menu }) => Menu.getApplicationMenu()?.getMenuItemById("overview")?.click());
}

/** Runs the agent CLI, as the fixture's agent. */
export async function cli(...args: string[]): Promise<string> {
  const env = Object.fromEntries(fixture.cliEnv.map((kv) => kv.split(/=(.*)/s).slice(0, 2)));
  const { stdout } = await promisify(execFile)(fixture.cli, args, { env: { ...process.env, ...env } });
  return stdout;
}

/** Windows' words for this computer, where the app runs on a PC (src/shared/words.ts). */
export const onWindows = process.platform === "win32";
export const onMac = process.platform === "darwin";
export const thisComputer = onMac ? "这台 Mac" : "这台电脑";

/**
 * A Mac's words as the app says them on this system: elsewhere "this computer" where a Mac's say "this Mac"
 * (the _linux and _win variants of src/locales), or `elsewhere` for a sentence that differs more.
 */
export function sys(mac: string, elsewhere?: string): string {
  if (onMac) return mac;
  return elsewhere ?? mac.replaceAll("这台 Mac ", "这台电脑").replaceAll("这台 Mac", "这台电脑").replaceAll("公司的 Mac", "公司的电脑");
}

/** With HERMESH_SCREENS=<dir>, saves a screenshot of the page there (for looking at against the design). */
/**
 * Opens a menu with `open` and clicks `item` in it. A menu closes when its window is no longer the front one (as it
 * should), and specs running side by side take the front from each other: opened again until the item is clicked.
 */
export async function pickFrom(open: Locator, item: Locator): Promise<void> {
  for (let tries = 0; ; tries++) {
    if (!(await item.isVisible())) await open.click();
    try {
      await item.click({ timeout: 3000 });
      return;
    } catch (e) {
      if (tries >= 5) throw e;
    }
  }
}

/**
 * Puts on the system's clipboard what an app copies, then pastes it into the page's focused field as ⌘V (Edit ›
 * Paste) does: a picture, as a screenshot copies one; words; or both, as a spreadsheet copies its cells. Specs that
 * use it are among e2e/desktop_test.go's clipboardSpecs (or run alone), as the clipboard is the whole Mac's.
 */
export async function paste(app: ElectronApplication, page: Page, what: { picture?: boolean; text?: string }): Promise<void> {
  await app.evaluate(async ({ clipboard, ClipboardItem, nativeImage }, what) => {
    const items: Record<string, string | Blob> = {};
    if (what.text) items["text/plain"] = what.text;
    if (what.picture) {
      const png = nativeImage.createFromBitmap(Buffer.alloc(16 * 16 * 4, 0x80), { width: 16, height: 16 }).toPNG();
      items["image/png"] = new Blob([new Uint8Array(png)], { type: "image/png" });
    }
    await clipboard.write([new ClipboardItem(items)]);
  }, what);
  await (await app.browserWindow(page)).evaluate((w) => w.webContents.paste());
}

/**
 * Right-clicks `target`, captures the native Electron context menu built for it, checks the Paste item
 * is enabled, and invokes it — exercising the real `context-menu` handler without blocking on NSMenu.
 */
export async function contextMenuPaste(app: ElectronApplication, target: Locator, text: string): Promise<{ label: string; enabled: boolean; copyEnabled: boolean }> {
  await app.evaluate(({ Menu, clipboard }, text) => {
    clipboard.writeText(text);
    const orig = Menu.prototype.popup;
    const g = globalThis as unknown as { __ctxMenu?: Electron.Menu; __restorePopup?: () => void };
    g.__ctxMenu = undefined;
    g.__restorePopup = () => { Menu.prototype.popup = orig; };
    Menu.prototype.popup = function (this: Electron.Menu) {
      g.__ctxMenu = this;
    };
  }, text);
  try {
    await target.click({ button: "right" });
    await expect.poll(() => app.evaluate(() => Boolean((globalThis as unknown as { __ctxMenu?: Electron.Menu }).__ctxMenu))).toBe(true);
    return await app.evaluate(() => {
      const m = (globalThis as unknown as { __ctxMenu?: Electron.Menu }).__ctxMenu;
      const pasteItem = m?.getMenuItemById("ctx-paste");
      const copyItem = m?.getMenuItemById("ctx-copy");
      pasteItem?.click();
      return { label: pasteItem?.label ?? "", enabled: pasteItem?.enabled === true, copyEnabled: copyItem?.enabled === true };
    });
  } finally {
    await app.evaluate(() => {
      const g = globalThis as unknown as { __ctxMenu?: Electron.Menu; __restorePopup?: () => void };
      g.__restorePopup?.();
      g.__restorePopup = undefined;
      g.__ctxMenu = undefined;
    });
  }
}

/**
 * Drags files over the page's window as from Finder (by name, type and bytes in base64): they are over it once this
 * returns, and `drop` lets go of them there.
 */
export async function dragFiles(page: Page, files: { name: string; type: string; base64: string }[]): Promise<{ drop: () => Promise<void> }> {
  const transfer = await page.evaluateHandle((files) => {
    const dt = new DataTransfer();
    for (const f of files) dt.items.add(new File([Uint8Array.from(atob(f.base64), (c) => c.charCodeAt(0))], f.name, { type: f.type }));
    return dt;
  }, files);
  const fire = (type: string) =>
    page.evaluate(([dt, type]) => void document.body.dispatchEvent(new DragEvent(type, { dataTransfer: dt, bubbles: true, cancelable: true })), [transfer, type] as const);
  await fire("dragenter");
  await fire("dragover");
  return { drop: () => fire("drop") };
}

/**
 * Waits until a composer holds exactly these words. Its text is an editor (ComposerInput.tsx), not a field with a
 * value: the words are read from the editor's own state, line breaks and tabs as they are.
 */
export async function expectWords(box: Locator, words: string, options?: { timeout?: number }): Promise<void> {
  type Node = { type: string; text?: string; children?: Node[] };
  await expect
    .poll(
      () =>
        box.evaluate((el) => {
          const text = (n: Node): string => (n.type === "linebreak" ? "\n" : n.children ? n.children.map(text).join("") : (n.text ?? ""));
          const editor = (el as unknown as { __lexicalEditor?: { getEditorState(): { toJSON(): { root: Node } } } }).__lexicalEditor;
          // A composer that just mounted (a new or forked session's) has no editor yet: ask again.
          if (!editor) return null;
          return (editor.getEditorState().toJSON().root.children ?? []).map(text).join("\n\n");
        }),
      options,
    )
    .toBe(words);
}

export async function snap(page: Page, name: string, animations: "allow" | "disabled" = "allow"): Promise<void> {
  const dir = process.env.HERMESH_SCREENS;
  if (!dir) return;
  fs.mkdirSync(dir, { recursive: true });
  await page.waitForTimeout(300);
  await page.screenshot({ path: path.join(dir, `${name}.png`), animations });
}

/** A git repository named name, for a project. */
export function gitRepo(name: string): string {
  // The long path, as hermeshd reports it (Windows' temp folder may come as a short 8.3 one).
  const dir = path.join(fs.realpathSync.native(fs.mkdtempSync(path.join(os.tmpdir(), "hmrepo-"))), name);
  fs.mkdirSync(dir);
  fs.writeFileSync(path.join(dir, "README.md"), `# ${name}\n`);
  const env = { ...process.env, GIT_AUTHOR_NAME: "t", GIT_AUTHOR_EMAIL: "t@t", GIT_COMMITTER_NAME: "t", GIT_COMMITTER_EMAIL: "t@t" };
  for (const args of [["init", "-q", "-b", "main"], ["add", "-A"], ["commit", "-q", "-m", "init"]]) execFileSync("git", args, { cwd: dir, env });
  return dir;
}

/** The native folder panel can't be driven: it answers dir. */
export async function pickAnswers(app: ElectronApplication, dir: string) {
  await app.evaluate(({ dialog }, d) => {
    dialog.showOpenDialog = (async () => ({ canceled: false, filePaths: [d] })) as typeof dialog.showOpenDialog;
  }, dir);
}

/** The native menu can't be clicked: the next one shown answers id. */
export async function answerMenu(app: ElectronApplication, id: string) {
  await app.evaluate(({ ipcMain }, id) => {
    ipcMain.removeHandler("popup-menu");
    ipcMain.handle("popup-menu", () => id);
  }, id);
}


export { navTo, sessionList } from "./sessions";

/** Usage and Limits, from the account menu: it opens on its limits. */
export async function openUsageLimits(page: Page): Promise<Locator> {
  await page.locator(".side-foot").click();
  await page.locator(".acct-menu").getByRole("menuitem").nth(1).click();
  const sheet = page.locator(".sheet.usageLimits");
  await expect(sheet).toBeVisible();
  return sheet;
}

/** Measure after navigation's column transition and the map's resize delivery. */
export async function mapHeight(map: Locator): Promise<number> {
  await map.locator(".lmap-box").evaluate((box) => Promise.all(box.closest(".mainwrap")!.getAnimations().map((a) => a.finished)));
  await expect.poll(() => map.locator(".lmap-box").evaluate((box) => {
    const stage = box.querySelector<HTMLElement>(".lmap-stage")!;
    const expected = document.createElement("div").style;
    expected.transform = `scale(${Math.min(1.15, box.clientWidth / stage.offsetWidth)})`;
    return stage.style.transform === expected.transform;
  })).toBe(true);
  return (await map.boundingBox())!.height;
}

/** Closing the target can interrupt the input acknowledgement itself. */
export async function clickToClose(button: Locator): Promise<void> {
  const page = button.page();
  await Promise.all([
    page.waitForEvent("close"),
    button.click({ noWaitAfter: true }).catch((error: unknown) => {
      if (!page.isClosed() || !(error instanceof Error) || !/^locator\.click: Target page, context or browser has been closed(?:\n|$)/.test(error.message)) throw error;
    }),
  ]);
}
