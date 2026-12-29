# Reading Her's files

How the files Her sends are read on the Mac (and Windows, Linux) and on the iPhone: beside the conversation instead of over it, put away and picked up again, shared, and opened where they were left on any device. The agreed design is drawn in [her-reading-demo.html](her-reading-demo.html).

## 1. What changes

| | Before | Now |
|---|---|---|
| Mac: Markdown, text | A floating preview over the window | A tab in the panel beside the conversation, with PDFs |
| Mac: putting it away | Closing it; nothing to come back to | Hide Side Panel; the top bar's panel button brings the tabs back as they were |
| Mac: more room | None | Enlarge: the window to the file alone |
| Mac: share | Save to Downloads | Share: macOS's share menu, and Save to Downloads |
| iPhone: reading | A sheet with its bar always shown | The bar steps aside while reading on, and comes back scrolling up |
| iPhone: putting it away | Pulling it down closed it | Pulled down part way, a row over Her's box brings it back where it was |
| Where it was left | PDFs on the Mac, while the app ran | Every file Her sent, on every device |
| A file's card | Its size | Its size, and how far it was read when part way |

Office files open for editing beside the conversation. See [Office editing and recovery](office.md).

## 2. The Mac

### 2.1 The reading panel

PDFs, Markdown and plain text open beside Her's conversation, a tab each (`her/preview/ReadingPanel.tsx`). Its bar: the tabs, Source (Markdown), Share, Enlarge / Restore, and Hide Side Panel. Hidden, the panel keeps its tabs; the top bar shows the panel button (Show Side Panel) only while there are tabs to bring back. The Files list's preview opens a PDF, Markdown or text file beside the conversation the same way.

Share is a menu: Share… (macOS's share menu for the file, `ShareMenu`) and Save to Downloads. Windows and Linux have no share menu: the button is Save to Downloads, as before.

### 2.2 Enlarge

Enlarged, the window holds the file alone: the conversation and the sidebar give way. Esc or Restore gives them back. Hiding the panel ends it.

### 2.3 The sidebar gives way, by width (Her's panel and a session's side panel alike)

One rule for both panels beside a conversation (`layout.ts`, `useSidebarYield`):

1. Where the window holds the sidebar, the conversation (at least its room) and the panel (its own width), nothing moves.
2. Narrower, the sidebar gives way while the panel is open, and comes back when it goes.
3. Narrower still, the panel narrows; at last it takes the window (Her: below 880, with no Enlarge button).
4. Enlarged, the sidebar gives way at any width.

The widths are each panel's: Her's files keep 400 for the conversation and 720 for the file (a line of prose and its margins), so with a sidebar of 288 the sidebar gives way below 1408; a session's side panel keeps 320 and opens at 420, so in the default window (1240) nothing changes there.

What the person does wins. The sidebar brought back while a panel has it give way stays while that panel is open; hidden again, the panel has the room. Brought back while a panel is enlarged, it stays in every enlarged panel from then on (kept, `sideInMax`), until they hide it there. Only what the app hid comes back: a sidebar the person hid stays hidden when the panel goes.

## 3. Where a file was left, on every device

Her's machine keeps one place per file for each bot (`her/crates/her-server/src/reading.rs`, table `reading`):

- A file is its content: the SHA-256 Her sent it with (the same report sent twice is read once, and a new version is read from its start); without one, its path.
- A place is how far through, in ten-thousandths (10000 is the end), and the page for a PDF.
- `reading/set {bot_id, path, sha256?, at, page?}` keeps it; `reading/list {bot_id}` lists the latest 500, the latest first. The bot's row carries `reading_latest`, which moves with every place kept, so every device reads the list again (`bots/changed`).
- A device writes when the file is left (another tab, the panel hidden, the page pulled down or closed, the app going to the background), never while it is read. It applies a place only when opening a file: an open page is never moved. The last place left wins, not the furthest. A file opened and not scrolled writes nothing, so it cannot overwrite a place left on another device.
- A place left while Her cannot be reached waits on the device and goes with the next list read.
- Not shared: the Mac's tabs, Enlarge, the iPhone's row.

A file's card in the conversation says how far it was read ("28 KB · 读到 70%") when it was left part way; nothing when not begun or read to its end.

## 4. The iPhone

Markdown and code open on the same page as before (`HerFilePage`); there is no full-screen button. Reading on, the navigation bar steps aside; scrolling up, or reaching the top, brings it back. Pulled down part way, the page is put away: a row over Her's box (where the environments are) reads "name · 读到 N%"; tapped, it opens the file where it was left, and × lets it go. Close, or a file read to its end, leaves no row. Share is the page's share button, as before.

Not in phase 1: PDFs on the iPhone (Quick Look gives no page to keep), iPad and the iPhone Duo open (the session side panel there), Android.
