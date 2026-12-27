import type { Machine } from "@hermesh/proto/local";
import type { MenuItem } from "../../shared/bridge";
import { i18n } from "../../shared/i18n";
import { menuGroups } from "./components";
import { EnvironmentBadge } from "./icons";
import { openRemoteDesktop } from "./screen/ScreenPanel";
import { remoteDesktopOf } from "./screenModel";
import type { Store } from "./store";

/** Whether this computer may open other computers' screens (a machine only can't). */
export const isTrustedDevice = (st: Pick<Store, "status">) => Boolean(st.status?.initialized) && !st.status?.machineOnly;

/** Remote Desktop in a computer's menu: greyed, saying why, while the computer is offline; none where it can't have one. */
export function remoteDesktopItem(st: Pick<Store, "status">, m: Machine): Extract<MenuItem, { id: string }> | null {
  const remote = remoteDesktopOf(m, isTrustedDevice(st));
  if (remote === "none") return null;
  const label = i18n.t("common:sessionMenu.remoteDesktop");
  return remote === "ready" ? { id: "remoteDesktop", label } : { id: "remoteDesktop", label, detail: i18n.t("overview:map.offline"), enabled: false };
}

const nameOf = (m: Machine) => (m.local ? i18n.t("overview:thisMac") : m.machineName);

/**
 * What can be done with a computer, wherever the main window shows one (native): Remote Desktop, a new session on it,
 * its settings. At the pointer, or at `at` under the button it opens from.
 */
export async function machineMenu(st: Store, m: Machine, at?: { x: number; y: number }) {
  const id = await window.hermesh?.popupMenu(
    menuGroups<MenuItem>(
      [
        [remoteDesktopItem(st, m)],
        [
          isTrustedDevice(st) && { id: "newSession", label: i18n.t("thread:nav.newOn", { machine: nameOf(m) }) },
          { id: "settings", label: i18n.t("overview:map.machineSettings") },
        ],
      ],
      { separator: true },
    ),
    at,
  );
  if (id === "remoteDesktop") openRemoteDesktop(st, m.machineId);
  if (id === "newSession") st.set({ selection: { kind: "newSession", machineId: m.machineId } });
  if (id === "settings") window.hermesh?.openSettings(`env/${m.machineId}`);
}

/** The computer over the left end of its group's header: a button of its own, as the header folds the group. */
export function MachineIconButton({ m, store: st }: { m: Machine; store: Store }) {
  const label = i18n.t("common:sidebar.machineMenu", { machine: nameOf(m) });
  return (
    <button
      className="grp-ico"
      data-testid={`machine-icon-${m.machineName}`}
      title={label}
      aria-label={label}
      aria-haspopup="menu"
      onClick={(e) => {
        const r = e.currentTarget.getBoundingClientRect();
        void machineMenu(st, m, { x: r.left, y: r.bottom + 4 });
      }}
    >
      <EnvironmentBadge machine={m} size="sm" className="grp-dev" />
    </button>
  );
}
