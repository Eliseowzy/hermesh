import type { Panel } from "./context";

// A panel of Her's page waiting for the page to open at an environment: carried there from another
// environment's (docs/her-team.md §17).

let carried: Panel = null;

/** Keeps a panel for Her's page, to open as it opens next. */
export function carry(panel: Panel) {
  carried = panel;
}

/** The panel kept for Her's page, once. */
export function takeCarried(): Panel {
  const was = carried;
  carried = null;
  return was;
}
