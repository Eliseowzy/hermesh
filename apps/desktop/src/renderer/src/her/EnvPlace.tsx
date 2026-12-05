import { useTranslation } from "react-i18next";
import { EnvironmentBadge, Icon } from "../icons";
import { useHer } from "./context";
import { unreadElsewhere } from "./environments";
import { MenuButton } from "./menus";
import { Item } from "./TopBar";

// Where Her runs, and going to another of her environments (docs/her-team.md §17).

/**
 * Over Her's box while she runs on more than one machine: the machine shown with its unified
 * Lit/Unlit hardware badge and corner status dot, opening the single-line environments menu;
 * and beside it another one with something unread, which goes there.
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
            <EnvironmentBadge machine={m} size="sm" className="her-env-dev" />
            <span className="lbl">{m.machineName}</span>
            <Icon name="chevD" />
          </>
        }
      >
        {(close) => <EnvMenu close={close} />}
      </MenuButton>
      {first && (
        <button className="mb her-else" data-testid="her-elsewhere" onClick={() => her.choose(first.machineId)}>
          <EnvironmentBadge machine={first} size="sm" />
          <span className="lbl">{t("env.elsewhere", { name: first.machineName, count: first.her!.unread })}</span>
          {there.length > 1 && <span className="her-else-more">{t("env.elsewhereMore", { count: there.length - 1 })}</span>}
        </button>
      )}
    </div>
  );
}

/** Single-line environment menu: Lit/Unlit hardware badge + status dot, name, and unread count; Add Environment. */
function EnvMenu({ close }: { close: () => void }) {
  const { t } = useTranslation("her");
  const her = useHer();
  const m = her.machine;
  return (
    <>
      {her.envs.map((e) => (
        <button
          key={e.machineId}
          className="mi"
          role="menuitemradio"
          aria-checked={e.machineId === m.machineId}
          tabIndex={-1}
          onMouseMove={(ev) => ev.currentTarget.focus()}
          onClick={() => (close(), her.choose(e.machineId))}
        >
          <span className="ck">{e.machineId === m.machineId && <Icon name="check" className="sm" />}</span>
          <EnvironmentBadge machine={e} tiled />
          <span>{e.machineName}</span>
          {(e.her?.unread ?? 0) > 0 && <span className="bbadge">{e.her!.unread}</span>}
        </button>
      ))}
      <div className="msep" role="separator" />
      <Item icon="plus" onClick={() => (close(), her.setSheet({ kind: "add" }))}>
        {t("page.addEnvironment")}
      </Item>
    </>
  );
}

/** Under Her's name on her page: where she runs, with unified Lit/Unlit badge + status dot. */
export function RunsOn() {
  const { t } = useTranslation("her");
  const her = useHer();
  const m = her.machine;
  return (
    <span className="bpn-runs" data-testid="her-runs-on">
      {t("hp.runsOn")}
      <EnvironmentBadge machine={m} size="sm" className="bpn-runs-ic" />
      <span className="bpn-runs-n">{m.machineName}</span>
    </span>
  );
}
