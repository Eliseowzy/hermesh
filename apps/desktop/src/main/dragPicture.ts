import { ipcMain, screen, type BrowserWindow, type WebContents } from "electron";
import type { SessionDrag } from "../shared/bridge";
import { dragPictureWindow, sessionWindowOf } from "./windows";

// A session dragged outside its window: a small picture of the window it would open follows the pointer, over
// every other window and display (renderer split/DragPicture.tsx draws it). A page cannot draw outside its window,
// so the picture is a window of its own: made as a drag starts, to be ready once the pointer leaves, and kept a
// while for the next one.

const size = { width: 380, height: 420 };
/** Where the pointer is in it: on the drawn window's title (picture.css: 46 px and 20 px in, 288 px wide). */
const grip = { x: 46 + 115, y: 20 + 9 };
/** The page fades it out. */
const fade = 160;
const keep = 60_000;

let picture: BrowserWindow | undefined;
/** Its page listens. */
let ready = false;
/** The page the drag is in, until it ends. */
let source: WebContents | undefined;
let shown: (SessionDrag & { open: boolean }) | undefined;
let following: ReturnType<typeof setInterval> | undefined;
let hiding: ReturnType<typeof setTimeout> | undefined;
let discarding: ReturnType<typeof setTimeout> | undefined;
const watched = new WeakSet<WebContents>();

ipcMain.on("drag-session-ready", (e) => {
  if (e.sender !== picture?.webContents) return;
  ready = true;
  update();
});

export function dragSession(sender: WebContents, drag: SessionDrag | null) {
  if (!drag) return sender === source ? end() : undefined;
  if (!watched.has(sender)) {
    watched.add(sender);
    const gone = () => sender === source && end();
    sender.on("destroyed", gone);
    sender.on("did-start-loading", gone);
    sender.on("render-process-gone", gone);
  }
  source = sender;
  clearTimeout(discarding);
  if (!picture) {
    const win = (picture = dragPictureWindow(size));
    win.on("closed", () => {
      clearInterval(following);
      clearTimeout(hiding);
      picture = following = undefined;
      ready = false;
    });
  }
  shown = { ...drag, open: sessionWindowOf(drag.sessionId) !== undefined };
  update();
}

function end() {
  source = undefined;
  if (shown) shown = { ...shown, out: false };
  update();
  discarding = setTimeout(() => picture?.destroy(), keep);
}

function update() {
  if (!picture || !ready || !shown) return;
  picture.webContents.send("drag-session", shown);
  if (shown.out && !following) {
    clearTimeout(hiding);
    follow();
    picture.showInactive();
    following = setInterval(follow, 16);
  } else if (!shown.out && following) {
    clearInterval(following);
    following = undefined;
    hiding = setTimeout(() => picture?.hide(), fade);
  }
}

function follow() {
  const p = screen.getCursorScreenPoint();
  // With its size: moved to a display of another scale, Windows would change it.
  picture?.setBounds({ x: p.x - grip.x, y: p.y - grip.y, ...size });
}
