import type { AgentStatus } from "@hermesh/proto/machine";

const osTitles: Record<string, string> = { darwin: "macOS", macos: "macOS", linux: "Linux", windows: "Windows", ios: "iOS" };

export type DeviceKind = "macbook" | "mac_mini" | "mac_studio" | "imac" | "mac_pro" | "windows" | "linux";

export type MachineVisualKind = DeviceKind | "linux_ubuntu" | "linux_debian" | "linux_arch" | "linux_nixos";

export type MachineConnectionState = "online" | "slow" | "connecting" | "paused" | "unreachable" | "offline";

const knownDeviceKinds = new Set<string>(["macbook", "mac_mini", "mac_studio", "imac", "mac_pro", "windows", "linux"]);
const knownVisualKinds = new Set<string>([
  ...knownDeviceKinds,
  "linux_ubuntu",
  "linux_debian",
  "linux_arch",
  "linux_nixos",
]);

export interface MachineDeviceSource {
  local?: boolean;
  online?: boolean;
  unreachable?: string;
  syncing?: boolean;
  machineName?: string;
  deviceKind?: string;
  deviceModel?: string;
  tunnel?: {
    phase?: string;
    rttMs?: number;
  };
  status?: {
    deviceKind?: string;
    deviceModel?: string;
    platform?: string;
    paused?: boolean;
  };
}

/** Resolves a machine's hardware/environment kind, falling back to platform when older hermeshd omits it. */
export function machineDeviceKind(m?: MachineDeviceSource): DeviceKind {
  const raw = m?.status?.deviceKind || m?.deviceKind || "";
  if (knownDeviceKinds.has(raw)) return raw as DeviceKind;
  const p = (m?.status?.platform ?? "").toLowerCase();
  if (p.startsWith("windows")) return "windows";
  if (p.startsWith("linux")) return "linux";
  if (p.includes("darwin") || p.includes("mac")) return m?.local ? "macbook" : "mac_mini";
  return m?.local ? "macbook" : "linux";
}

function classifyLinuxDistro(hint: string): MachineVisualKind | null {
  const low = hint.toLowerCase();
  if (low.includes("ubuntu")) return "linux_ubuntu";
  if (low.includes("debian")) return "linux_debian";
  if (/(^|[^a-z])arch([^a-z]|$)|archlinux/.test(low)) return "linux_arch";
  if (/(^|[^a-z])nixos|(^|[^a-z])nix([^a-z]|$)/.test(low)) return "linux_nixos";
  return null;
}

/** Resolves the rich visual artwork kind for a machine, including specific Linux distributions from deviceModel or name. */
export function machineVisualKind(m?: MachineDeviceSource): MachineVisualKind {
  const raw = m?.status?.deviceKind || m?.deviceKind || "";
  if (knownVisualKinds.has(raw) && raw.startsWith("linux_")) return raw as MachineVisualKind;
  const base = machineDeviceKind(m);
  if (base !== "linux") return base;
  for (const hint of [m?.status?.deviceModel, m?.deviceModel, m?.machineName]) {
    if (hint) {
      const d = classifyLinuxDistro(hint);
      if (d) return d;
    }
  }
  return "linux";
}

/** Evaluates a machine's unified real-time connection state across Desktop and iOS surfaces. */
export function machineConnectionState(
  m?: MachineDeviceSource,
  opts?: { networkOffline?: boolean; relayConnecting?: boolean },
): MachineConnectionState {
  if (!m) return "offline";
  if (m.local) return m.status?.paused ? "paused" : "online";
  if (opts?.networkOffline) return "offline";
  if (opts?.relayConnecting) return "connecting";
  if (!m.online) return "offline";
  if (m.unreachable || m.tunnel?.phase === "unreachable") return "unreachable";
  if (m.syncing || m.tunnel?.phase === "dialing" || m.tunnel?.phase === "retrying") return "connecting";
  if (m.status?.paused) return "paused";
  if (m.tunnel?.phase === "ready" && (m.tunnel?.rttMs ?? 0) >= 250) return "slow";
  return "online";
}

/** Whether a machine's hardware icon should render in its powered-on Lit state rather than powered-off Unlit state. */
export function isMachineLit(state: MachineConnectionState): boolean {
  return state !== "offline" && state !== "unreachable";
}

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

export interface FolderCrumb {
  /** What the breadcrumb shows ("~" is rendered as "Home" by the UI). */
  label: string;
  /** The path ListFolders opens when clicked. */
  path: string;
}

/**
 * Whether path is a root container that must be opened rather than chosen as a
 * project itself ("~", "/", a Windows drive root "C:\", or a UNC share root).
 */
export function isUnchoosableFolderRoot(path: string): boolean {
  return path === "~" || path === "/" || /^[A-Za-z]:[\\/]*$/.test(path) || /^\\\\[^\\]+\\[^\\]+\\?$/.test(path);
}

/**
 * Cleans a path typed into the folder browser, keeping "/" and Windows drive
 * roots ("D:\") intact instead of stripping their trailing separator.
 */
export function normalizeBrowserPath(raw: string): string {
  const s = raw.trim();
  if (!s) return "~";
  if (s === "/") return "/";
  const drive = /^([A-Za-z]:)[\\/]*$/.exec(s);
  if (drive) return `${drive[1]}\\`;
  return s.replace(/[\\/]+$/, "");
}

/** Joins a child folder name onto a browsed parent path ("~", "/", "C:\", "/vol3"). */
export function joinFolderPath(parent: string, name: string): string {
  if (parent === "~") return `~/${name}`;
  if (parent.endsWith("/") || parent.endsWith("\\")) return `${parent}${name}`;
  const sep = parent.includes("\\") && !parent.includes("/") ? "\\" : "/";
  return `${parent}${sep}${name}`;
}

function absoluteCrumbs(abs: string): FolderCrumb[] {
  const win = /^([A-Za-z]:)(?:[\\/](.*))?$/.exec(abs);
  if (win) {
    const root = `${win[1]}\\`;
    const segs = (win[2] ?? "").split(/[\\/]+/).filter(Boolean);
    return [{ label: root, path: root }, ...segs.map((seg, i) => ({ label: seg, path: `${root}${segs.slice(0, i + 1).join("\\")}` }))];
  }
  if (abs.startsWith("/")) {
    const segs = abs.split("/").filter(Boolean);
    return [{ label: "/", path: "/" }, ...segs.map((seg, i) => ({ label: seg, path: `/${segs.slice(0, i + 1).join("/")}` }))];
  }
  return abs ? [{ label: abs, path: abs }] : [];
}

/**
 * Breadcrumb trail for a browsed folder. Under "~", ancestors above the home
 * folder ("/", "/home" or "C:\", "C:\Users") are prepended from homeFullPath
 * (or fullPath when non-symlinked) so the person can step up out of "~" to
 * reach other mounts such as "/vol3".
 */
export function folderCrumbs(shown: string, fullPath = "", homeFullPath = ""): FolderCrumb[] {
  if (shown === "~" || /^~[\\/]/.test(shown)) {
    const rel = shown === "~" ? [] : shown.slice(2).split(/[\\/]+/).filter(Boolean);
    const tail: FolderCrumb[] = [{ label: "~", path: "~" }, ...rel.map((seg, i) => ({ label: seg, path: `~/${rel.slice(0, i + 1).join("/")}` }))];
    if (homeFullPath) {
      const homeAbs = absoluteCrumbs(homeFullPath);
      if (homeAbs.length > 1) return [...homeAbs.slice(0, -1), ...tail];
      return tail;
    }
    if (fullPath) {
      const abs = absoluteCrumbs(fullPath);
      const matchesRel =
        abs.length > 1 + rel.length &&
        rel.every((seg, k) => abs[abs.length - rel.length + k]?.label.toLowerCase() === seg.toLowerCase());
      if (matchesRel) return [...abs.slice(0, abs.length - 1 - rel.length), ...tail];
    }
    return tail;
  }
  return absoluteCrumbs(shown);
}

/** The coding agents Hermesh helps install: shown even when missing. */
const suggestedAgents = ["claude", "codex"];

/**
 * A machine's coding agents as tiles: ready ones first, then installed but
 * not logged in, then the suggested ones that are missing; by name within each.
 */
export function agentTiles(agents: AgentStatus[]): AgentStatus[] {
  const rank = (a: AgentStatus) => (a.available && a.loggedIn ? 0 : a.available ? 1 : 2);
  return agents.filter((a) => !a.disabled && (a.available || suggestedAgents.includes(a.name))).sort((a, b) => rank(a) - rank(b) || a.name.localeCompare(b.name));
}

/**
 * A model as people call it: the name its agent gives it (Codex's display
 * names, Claude Code's aliases), else a Claude model's ID read out
 * ("claude-opus-5-5" → "Opus 5.5"), else the ID itself.
 */
export function modelTitle(id: string, models: AgentStatus["models"] = []): string {
  const named = models.find((m) => m.id === id)?.name;
  if (named) return named;
  if (id.startsWith("[") && id.endsWith("]")) {
    try {
      const parsed = JSON.parse(id);
      if (Array.isArray(parsed) && parsed.length === 2 && typeof parsed[0] === "string" && typeof parsed[1] === "string" && parsed[1]) {
        return parsed[1];
      }
    } catch {
      // Not a JSON tuple; fall through to raw ID.
    }
  }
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
 * Whether target is a newer stable release than current (matches newerProviderVersion in internal/machine/provider_maintenance.go).
 */
export function hasProviderUpdate(current?: string, target?: string): boolean {
  if (!current || !target) return false;
  const a = stableSemver.exec(current);
  const b = stableSemver.exec(target);
  if (!a || !b) return false;
  const major = compareDecimal(b[1], a[1]);
  if (major !== 0) return major > 0;
  const minor = compareDecimal(b[2] ?? "0", a[2] ?? "0");
  if (minor !== 0) return minor > 0;
  return compareDecimal(b[3] ?? "0", a[3] ?? "0") > 0;
}
