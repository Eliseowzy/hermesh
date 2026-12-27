/** Whether a path a reply wrote is a whole one, on any system. */
export const isAbsPath = (path: string) => /^([/\\]|~\/|[A-Za-z]:[/\\])/.test(path);

/**
 * Whether inline code that names something outside the session's folder names a file. One step from the root is as
 * often a route or a container's folder (`/library`, which is there as `/Library`); `.git` is no file of the person's.
 */
export const plainlyOutside = (path: string) => /^([A-Za-z]:)?[\\/][^\\/]+[\\/]+[^\\/]/.test(path) && !/[\\/]\.git([\\/]|$)/.test(path);

/** Where a file of a session's folder is on its machine, written as that machine's system does. */
export function fullPath(folder: string, path: string): string {
  if (!folder || isAbsPath(path)) return path;
  const full = `${folder.replace(/[\\/]+$/, "")}/${path}`;
  return /^([A-Za-z]:|\\\\)/.test(folder) ? full.replaceAll("/", "\\") : full;
}
