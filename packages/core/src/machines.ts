import type { AgentStatus } from "@hermesh/proto/machine";

const osTitles: Record<string, string> = { darwin: "macOS", macos: "macOS", linux: "Linux", windows: "Windows", ios: "iOS" };

/** A machine's "darwin/arm64" as "macOS · arm64"; a trusted device's "macos" as "macOS". */
export function platformTitle(platform: string): string {
  const [os, arch] = platform.split("/");
  return [osTitles[os] ?? os, arch].filter(Boolean).join(" · ");
}

/**
 * Whether path is absolute on a machine of this platform ("windows/amd64":
 * a drive, C:\…, or a share, \\server\share; elsewhere /…). "~" counts as
 * absolute: the machine starts it at its user's home.
 */
export function isAbsolutePath(path: string, platform: string): boolean {
  if (path === "~" || /^~[\\/]/.test(path)) return true;
  if (platform.split("/")[0] === "windows") return /^[A-Za-z]:[\\/]/.test(path) || /^\\\\[^\\]+\\[^\\]+/.test(path);
  return path.startsWith("/");
}

/** A path's last folder, on a machine of any platform ("/" or "\"). */
export function folderName(path: string): string {
  return path.split(/[\\/]/).filter(Boolean).pop() ?? "";
}

/** The coding agents Hermesh helps install: shown even when missing. */
const suggestedAgents = ["claude", "codex"];

/**
 * A machine's coding agents as tiles: ready ones first, then installed but
 * not logged in, then the suggested ones that are missing; by name within each.
 */
export function agentTiles(agents: AgentStatus[]): AgentStatus[] {
  const rank = (a: AgentStatus) => (a.available && a.loggedIn ? 0 : a.available ? 1 : 2);
  return agents.filter((a) => a.available || suggestedAgents.includes(a.name)).sort((a, b) => rank(a) - rank(b) || a.name.localeCompare(b.name));
}

/**
 * A model as people call it: the name its agent gives it (Codex's display
 * names, Claude Code's aliases), else a Claude model's ID read out
 * ("claude-opus-5-5" → "Opus 5.5"), else the ID itself.
 */
export function modelTitle(id: string, models: AgentStatus["models"] = []): string {
  const named = models.find((m) => m.id === id)?.name;
  if (named) return named;
  const c = /^claude-([a-z]+)-(\d+)(?:-(\d{1,2}))?(?:-\d{8})?(\[1m\])?$/.exec(id);
  if (!c) return id;
  return `${c[1][0].toUpperCase()}${c[1].slice(1)} ${c[2]}${c[3] ? `.${c[3]}` : ""}${c[4] ? " (1M)" : ""}`;
}

/**
 * A size as the platform's file manager shows it (docs/settings-environments.md, D14): Finder
 * and Linux file managers count 1000 bytes to a kB, Windows Explorer 1024; one decimal from GB up.
 */
export function formatBytes(bytes: number | bigint, platform: string): string {
  const base = platform.startsWith("win") ? 1024 : 1000;
  const units = ["B", "KB", "MB", "GB", "TB"];
  let v = Number(bytes);
  let u = 0;
  while (v >= base && u < units.length - 1) {
    v /= base;
    u++;
  }
  return `${u < 3 ? Math.round(v) : v.toFixed(1)} ${units[u]}`;
}

const stableSemver = /^(0|[1-9]\d*)(?:\.(0|[1-9]\d*)(?:\.(0|[1-9]\d*))?)?(?:\+[0-9A-Za-z-]+(?:\.[0-9A-Za-z-]+)*)?$/;

function compareDecimal(a: string, b: string): number {
  if (a.length !== b.length) return a.length - b.length;
  return a < b ? -1 : a > b ? 1 : 0;
}

/**
 * Whether target is an approved semver upgrade over current on the same major
 * release line (matches newerProviderVersion in internal/machine/provider_maintenance.go).
 */
export function hasProviderUpdate(current?: string, target?: string): boolean {
  if (!current || !target) return false;
  const a = stableSemver.exec(current);
  const b = stableSemver.exec(target);
  if (!a || !b || a[1] !== b[1]) return false;
  const minor = compareDecimal(b[2] ?? "0", a[2] ?? "0");
  if (minor !== 0) return minor > 0;
  return compareDecimal(b[3] ?? "0", a[3] ?? "0") > 0;
}
