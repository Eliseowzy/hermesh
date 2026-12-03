import { useTranslation } from "react-i18next";
import type { Machine } from "@hermesh/proto/local";
import { DeviceIcon, Icon } from "../icons";
import { useHer } from "./context";
import { reachable, unreadElsewhere } from "./environments";
import { MenuButton } from "./menus";
import { Item } from "./TopBar";

// Where Her runs, and going to another of her environments (docs/her-team.md §17).

/**
 * Over Her's box while she runs on more than one machine, as a new session's box shows its branch: the machine shown
 * (its device, "· 离线" while it is), opening the environments; and beside it another one with something unread,
 * which goes there. Not on a task's conversation, which is one machine's.
 */
export function EnvPlace() {
  const { t } = useTranslation("her");
  const her = useHer();
  if (her.conversation || her.envs.length < 2) return null;
  const m = her.machine;
  const there = unreadElsewhere(her.envs, m.machineId);
  const first = there[0];
  return (
    <div className="her-place" data-testid="her-place">
      <MenuButton
        className="mb her-env-btn"
        title={t("env.switch", { name: m.machineName })}
        testid="her-env"
        label={
          <>
            <DeviceIcon machine={m} className="her-env-dev" />
            <span className="lbl">{m.machineName}</span>
            {!reachable(m) && <span className="her-env-off">· {t("env.offlineShort")}</span>}
            <Icon name="chevD" />
          </>
        }
      >
        {(close) => <EnvMenu close={close} />}
      </MenuButton>
      {first && (
        <button className="mb her-else" data-testid="her-elsewhere" onClick={() => her.choose(first.machineId)}>
          <i className="dot-u" aria-hidden="true" />
          <span className="lbl">{t("env.elsewhere", { name: first.machineName, count: first.her!.unread })}</span>
          {there.length > 1 && <span className="her-else-more">{t("env.elsewhereMore", { count: there.length - 1 })}</span>}
        </button>
      )}
    </div>
  );
}

/** The environments: each with whether it is this Mac, online, and what is unread there, the one shown checked; Add Environment. */
function EnvMenu({ close }: { close: () => void }) {
  const { t } = useTranslation(["her", "overview"]);
  const her = useHer();
  const m = her.machine;
  const where = (e: Machine) => [e.local && t("overview:thisMac"), reachable(e) ? t("her:env.online") : t("her:env.offlineShort")].filter(Boolean).join(" · ");
  return (
    <>
      {her.envs.map((e) => (
        <button key={e.machineId} className="mi" role="menuitemradio" aria-checked={e.machineId === m.machineId} tabIndex={-1} onMouseMove={(ev) => ev.currentTarget.focus()} onClick={() => (close(), her.choose(e.machineId))}>
          <span className="ck">{e.machineId === m.machineId && <Icon name="check" className="sm" />}</span>
          <span className="two">
            {e.machineName}
            <span>{where(e)}</span>
          </span>
          {(e.her?.unread ?? 0) > 0 && <span className="bbadge">{e.her!.unread}</span>}
        </button>
      ))}
      <div className="msep" role="separator" />
      <Item icon="plus" onClick={() => (close(), her.setSheet({ kind: "add" }))}>
        {t("her:page.addEnvironment")}
      </Item>
    </>
  );
}

/** Under Her's name on her page: where she runs, in words ("· 离线" while it is); the environments are over her box. */
export function RunsOn() {
  const { t } = useTranslation("her");
  const her = useHer();
  const m = her.machine;
  return (
    <span className="bpn-runs" data-testid="her-runs-on">
      {t("hp.runsOn")}
      {m.local && <Icon name="laptop" className="sm bpn-runs-ic" />}
      <span className="bpn-runs-n">{m.machineName}</span>
      {!reachable(m) && <span className="bpn-runs-off">· {t("env.offlineShort")}</span>}
    </span>
  );
}
