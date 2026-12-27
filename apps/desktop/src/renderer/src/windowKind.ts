// Which of the app's windows this page is, by its address: the main window, a session's own window
// (#session/<id>: the session area alone at first, its sidebar hidden), or another (Settings, Remote Desktop, …).

export type WindowKind = "main" | "session" | "auxiliary";

export function windowKindOf(hash: string): WindowKind {
  if (hash.startsWith("#session/")) return "session";
  return hash.startsWith("#settings") || hash.startsWith("#screen/") ? "auxiliary" : "main";
}

/** The session a session's own window was opened with. */
export function openedSession(hash: string): string | undefined {
  return windowKindOf(hash) === "session" ? decodeURIComponent(hash.slice("#session/".length)) || undefined : undefined;
}

export const windowKind: WindowKind = typeof location === "undefined" ? "main" : windowKindOf(location.hash);
