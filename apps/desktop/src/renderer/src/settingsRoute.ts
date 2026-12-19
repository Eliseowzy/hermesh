// The settings window's pages (#settings/<page>[/<item>], docs/settings-environments.md §4.3).

export const settingsPages = ["account", "general", "notifications", "providers", "projects", "her", "remote", "devices", "grants", "share", "explore", "env"] as const;
export type SettingsPage = (typeof settingsPages)[number];

/** The pages that are this computer's own environment, as they are in the sidebar. */
export const localPages = ["providers", "projects", "her", "remote"] as const;

/**
 * A page and the item opened in it. This computer's own settings are pages of their own: General
 * ("storage"), Agent providers ("<agent>", "history", "network"), Projects, Her, Remote Control.
 * Another environment's item is its machine id and what of it is open: "<id>", "<id>/providers",
 * "<id>/providers/<agent>", "<id>/projects", "<id>/her", "<id>/screen", "<id>/storage". Older
 * links still work: "machines[/<id>[/<agent>]]", and "env/this[/...]" or
 * "env/<this computer's id>[/...]" (localId), which go to this computer's pages.
 */
export function settingsRoute(hash: string, localId?: string): { page: SettingsPage; item: string } {
  const [p, ...rest] = hash.split("/").filter(Boolean);
  if (p === "machines") {
    const [id, agent] = rest;
    return settingsRoute(`env/${!id ? "this" : agent ? `${id}/providers/${agent}` : id}`, localId);
  }
  const page = settingsPages.find((x) => x === p) ?? "account";
  if (page === "env" && (!rest.length || rest[0] === "this" || rest[0] === localId)) return localRoute(rest.slice(1));
  return { page, item: rest.join("/") };
}

/** Where what was this computer's environment page ("providers/codex") is now. */
function localRoute([sub, ...rest]: string[]): { page: SettingsPage; item: string } {
  switch (sub) {
    case "providers":
      return { page: "providers", item: rest.join("/") };
    case "network":
      return { page: "providers", item: "network" };
    case "projects":
    case "her":
      return { page: sub, item: "" };
    case "screen":
      return { page: "remote", item: "" };
    case "storage":
      return { page: "general", item: "storage" };
    default:
      return { page: "general", item: "" };
  }
}

/** This computer's page as the environment's item it shows ("providers", "codex": "<id>/providers/codex"). */
export function localEnvItem(page: SettingsPage, item: string, localId: string): string | undefined {
  if (page === "providers") return item === "network" ? `${localId}/network` : `${localId}/providers${item ? `/${item}` : ""}`;
  if (page === "projects" || page === "her") return `${localId}/${page}`;
  if (page === "general" && item === "storage") return `${localId}/storage`;
  return undefined;
}

/** What the back button goes to: the item one level up, "" at the top. */
export function settingsUp(page: SettingsPage, item: string): string {
  const parts = item.split("/").filter(Boolean);
  // An environment is the top of its page; a grant's list is the top of Access.
  if (page === "env" && parts.length <= 1) return item;
  return parts.slice(0, -1).join("/");
}
