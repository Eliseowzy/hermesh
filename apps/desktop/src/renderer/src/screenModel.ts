import type { Machine } from "@hermesh/proto/local";
import type { ScreenStatus } from "@hermesh/proto/machine";
import type { PermissionRow } from "./her-computer/status";

export type EnvScreenState =
  | { kind: "none" }
  | { kind: "off"; way: string }
  | { kind: "permission"; way: string; error: string; canControl: boolean }
  | { kind: "locked"; way: string }
  | { kind: "watchOnly"; way: string; viewer: string }
  | { kind: "ready"; way: string; viewer: string };

/**
 * Classifies an environment's Remote Desktop capability from its MachineStatus.screen,
 * remaining compatible with older hermeshd versions that only set `available` and `viewer`.
 */
export function screenState(m?: Machine): EnvScreenState {
  const s = m?.status?.screen;
  if (!s) return { kind: "none" };
  const hasDesktop = s.available || s.way !== "" || s.off;
  if (!hasDesktop) return { kind: "none" };
  if (s.off) return { kind: "off", way: s.way };
  if (s.error === "screen_recording" || s.error === "consent") {
    return { kind: "permission", way: s.way, error: s.error, canControl: s.canControl };
  }
  if (s.error === "locked") return { kind: "locked", way: s.way };
  if (s.way === "darwin" && !s.canControl) {
    return { kind: "watchOnly", way: s.way, viewer: s.viewer };
  }
  if (!s.available) return { kind: "none" };
  return { kind: "ready", way: s.way, viewer: s.viewer };
}

/**
 * Scheme B menu visibility rule: shown in a session or Her ⋯ menu only when this
 * computer is a trusted device and the target environment is online, non-local
 * (!m.local), and has a desktop.
 */
export function canShowRemoteDesktopInMenu(m: Machine | undefined, trustedDevice: boolean): boolean {
  if (!trustedDevice || !m || m.local || !m.online) return false;
  return screenState(m).kind !== "none";
}

/**
 * Remote Desktop in a computer's own menu, by the same rule, but kept while the computer is offline, to say so there.
 * An offline computer's status is not known, so whether it has a desktop is not either.
 */
export function remoteDesktopOf(m: Machine, trustedDevice: boolean): "ready" | "offline" | "none" {
  if (canShowRemoteDesktopInMenu(m, trustedDevice)) return "ready";
  return trustedDevice && !m.local && !m.online ? "offline" : "none";
}

/**
 * macOS permission rows derived directly from hermeshd's ScreenStatus (no Her dependency).
 */
export function macosScreenPermissions(screen: ScreenStatus | undefined, macos: number): PermissionRow[] {
  const recGranted = screen ? screen.error !== "screen_recording" : false;
  const accGranted = screen ? (screen.way === "" || screen.canControl) : false;
  return [
    { kind: "screen", list: macos >= 15 ? "screenAudio" : "screen", granted: recGranted },
    { kind: "accessibility", list: macos >= 27 ? "deviceControl" : "accessibility", granted: accGranted },
  ];
}
