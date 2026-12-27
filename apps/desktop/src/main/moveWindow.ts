import { BrowserWindow, screen, type WebContents } from "electron";
import { platform } from "./platform";

// A window moved by a title that also takes a double-click (renderer split/pane.tsx): the system's own drag region
// would swallow the click, so the window follows the pointer from here until the button is let go.

let moving: { sender: WebContents; timer: ReturnType<typeof setInterval> } | undefined;

export function moveWindow(sender: WebContents, on: boolean) {
  if (!on && moving?.sender !== sender) return;
  clearInterval(moving?.timer);
  moving = undefined;
  if (!on) return;
  const win = BrowserWindow.fromWebContents(sender);
  if (!win || win.isFullScreen() || (platform.token !== "mac" && win.isMaximized())) return;
  const from = screen.getCursorScreenPoint();
  const at = win.getBounds();
  const timer = setInterval(() => {
    // A page that is gone cannot say that the button was let go.
    if (win.isDestroyed() || sender.isCrashed() || sender.isLoadingMainFrame()) return moveWindow(sender, false);
    const p = screen.getCursorScreenPoint();
    // With its size: moved to a display of another scale, Windows would change it.
    win.setBounds({ ...at, x: at.x + p.x - from.x, y: at.y + p.y - from.y });
  }, 8);
  moving = { sender, timer };
}
