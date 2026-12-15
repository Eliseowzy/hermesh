import { useTranslation } from "react-i18next";
import { RuntimeMode } from "@hermesh/proto/identity";
import type { Machine } from "@hermesh/proto/local";
import { i18n } from "../../../shared/i18n";
import { local } from "../api";
import { useStore } from "../store";
import { SRow } from "./common";

/** The machine's own limit on what its sessions may do (SetMaxRuntimeMode, docs/thread-composer.md §5.4). */
const maxModes = [
  [RuntimeMode.UNSPECIFIED, "settings:machines.maxModeNone"],
  [RuntimeMode.SUPERVISED, "thread:mode.supervised"],
  [RuntimeMode.AUTO_EDITS, "thread:mode.autoEdits"],
  [RuntimeMode.AUTO, "thread:mode.auto"],
  [RuntimeMode.FULL_ACCESS, "thread:mode.fullAccess"],
] as const;

export function MaxModeRow({ m }: { m: Machine }) {
  const st = useStore();
  const { t } = useTranslation("settings");
  const now = m.status?.maxRuntimeMode ?? RuntimeMode.UNSPECIFIED;
  const title = (mode: RuntimeMode): string => i18n.t(maxModes.find(([x]) => x === mode)?.[1] ?? "settings:machines.maxModeNone");
  const pick = async () => {
    const id = await window.hermesh?.popupMenu(maxModes.map(([mode, key]) => ({ id: String(mode), label: i18n.t(key), checked: mode === now })));
    if (id == null || Number(id) === now) return;
    const mode = Number(id) as RuntimeMode;
    void st.run(() => local.setMachineMaxRuntimeMode({ machineId: m.machineId, mode }), t("machines.maxModeSet", { name: m.machineName, mode: title(mode) }));
  };
  return (
    <SRow title={t("machines.maxMode")} desc={t("machines.maxModeDesc")}>
      <button className="btn sm" data-testid="machine-max-mode" disabled={!m.online && !m.local} onClick={() => void pick()}>
        {title(now)}
      </button>
    </SRow>
  );
}

