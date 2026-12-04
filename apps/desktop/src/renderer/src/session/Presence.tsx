import type { CSSProperties, ReactNode } from "react";
import { Trans, useTranslation } from "react-i18next";
import type { Machine } from "@hermesh/proto/local";
import { codingAgentTitle, type AgentPresence } from "@hermesh/core";
import { AgentLogo, AgentTile } from "@hermesh/ui";
import { DeviceIcon, Icon } from "../icons";
import { Cat } from "../her/Cat";
import { environments, pickEnvironment, reachable } from "../her/environments";
import { MenuButton } from "../her/menus";
import { nextWhoForKey, type Who } from "./presenceKeys";
import "./presence.css";

export { nextWhoForKey, type Who };

// Who a new session goes to (docs/her-conversations.md §3.1): a coding agent, or Her. The one chosen stands in the
// middle; the other waits small beside it, Agent on the left and Her on the right, and a click on it, or ⌘N again,
// swaps them. The page's light takes the colour of the one chosen.

const whoKey = "new-session-who";

/** Who the last new session went to; the first time, Agent (D19). */
export function rememberedWho(): Who {
  try {
    return localStorage.getItem(whoKey) === "her" ? "her" : "agent";
  } catch {
    return "agent";
  }
}

export function hasRememberedWho(): boolean {
  try {
    return localStorage.getItem(whoKey) !== null;
  } catch {
    return false;
  }
}

export function rememberWho(who: Who) {
  try {
    localStorage.setItem(whoKey, who);
  } catch {
    // A convenience: without storage the next one is Agent.
  }
}

/** Where Her runs for a new conversation: the environment her page showed last, else the first; none while she is off everywhere. */
export function herMachine(machines: Machine[]): Machine | undefined {
  let last: string | undefined;
  try {
    last = localStorage.getItem("her-env") ?? undefined;
  } catch {
    last = undefined;
  }
  return pickEnvironment(environments(machines), last);
}

/** Remember which Her environment the owner picked, shared with HerPage. */
export function rememberHerMachine(machineId: string) {
  try {
    localStorage.setItem("her-env", machineId);
  } catch {
    // A convenience: without storage the first environment shows.
  }
}

/** The light behind the page, in the colours of who is chosen. */
export function Aurora() {
  return (
    <div className="pr-aura" aria-hidden="true">
      <i />
      <i />
    </div>
  );
}

/**
 * Dynamic coding-agent emblem reflecting the providers actually connected on the target environment:
 * 1 ready -> single upright tile; 2 -> classic tilted overlap (active front-right);
 * 3+ -> balanced 3-tile fan (active center hero) with +N badge for 4+;
 * signed-out -> muted tile + amber dot; 0 -> tilted dashed ghost tiles.
 */
export function AgentTiles({ presence }: { presence: AgentPresence }) {
  const { ready, signedOut } = presence;
  if (ready.length === 0 && signedOut.length > 0) {
    const id = signedOut[0]!;
    return (
      <>
        <span className="pr-tiles pr-tiles-muted" data-n="1" data-state="signedOut">
          <AgentTile agent={id} size={48} />
        </span>
        <span className="pr-warn-dot" aria-hidden="true">!</span>
      </>
    );
  }
  if (ready.length === 0) {
    return (
      <span className="pr-tiles" data-n="0" data-state="empty" aria-hidden="true">
        <span className="pr-ghost pr-ghost-1" />
        <span className="pr-ghost pr-ghost-2">
          <Icon name="plus" />
        </span>
      </span>
    );
  }
  if (ready.length === 1) {
    return (
      <span className="pr-tiles" data-n="1" data-state="ready" data-providers={ready.join(",")}>
        <AgentTile agent={ready[0]!} size={50} />
      </span>
    );
  }
  if (ready.length === 2) {
    // Active provider (ready[0]) sits on front-right (:last-child); secondary (ready[1]) back-left (:first-child).
    return (
      <span className="pr-tiles" data-n="2" data-state="ready" data-providers={ready.join(",")}>
        <AgentTile agent={ready[1]!} size={40} />
        <AgentTile agent={ready[0]!} size={40} />
      </span>
    );
  }
  // 3+ ready providers: active (ready[0]) center hero, ready[1] left wing, ready[2] right wing.
  const extra = ready.length - 3;
  return (
    <>
      <span className="pr-tiles" data-n="3" data-state="ready" data-providers={ready.join(",")}>
        <AgentTile agent={ready[1]!} size={36} />
        <AgentTile agent={ready[2]!} size={36} />
        <AgentTile agent={ready[0]!} size={42} />
      </span>
      {extra > 0 && (
        <span className="pr-more" data-testid="presence-agent-more" aria-hidden="true">
          +{extra}
        </span>
      )}
    </>
  );
}

/** The role emblem(s) at the top of New Session: Agent + Her switcher when Her is on, or single centered Agent emblem when Her is off. */
export function Presence({
  who,
  onWho,
  presence,
  hasHer,
  showHerTip = false,
  herTipMuted = false,
  onDismissHerTip,
}: {
  who: Who;
  onWho: (who: Who) => void;
  presence: AgentPresence;
  hasHer: boolean;
  showHerTip?: boolean;
  herTipMuted?: boolean;
  onDismissHerTip?: () => void;
}) {
  const { t } = useTranslation("thread");
  const shortcut = "Tab";
  const tipOpen = hasHer && who === "agent" && showHerTip;
  const agentTooltip = presence.ready.length > 0
    ? presence.ready.map(codingAgentTitle).join(" · ")
    : undefined;
  const statusPill = who === "agent" && presence.known && presence.ready.length === 0
    ? (presence.signedOut.length > 0
        ? <span className="pr-st-pill warn">{t("launch.presenceSignedOut")}</span>
        : <span className="pr-st-pill">{t("launch.presenceUnconnected")}</span>)
    : null;

  if (!hasHer) {
    return (
      <div className="pr" data-testid="presence">
        <div className="pr-pair pr-single" data-who="agent">
          <div
            className="pr-a pr-agent"
            data-who="agent"
            title={agentTooltip}
            aria-label={t("launch.roleAgent")}
          >
            <AgentTiles presence={presence} />
          </div>
        </div>
        <div className="pr-name" data-testid="presence-name">
          {t("launch.roleAgent")}
          {statusPill}
        </div>
      </div>
    );
  }

  return (
    <div className="pr" data-testid="presence">
      <div className={`pr-pair${tipOpen && !herTipMuted ? " pr-tip-perk" : ""}`} data-who={who}>
        {tipOpen && (
          <div
            className={`pr-tip${herTipMuted ? " muted" : ""}`}
            role="region"
            aria-label={t("launch.herTipTitle")}
            aria-hidden={herTipMuted || undefined}
            data-testid="her-switch-tip"
          >
            <div className="pr-tip-top">
              <span className="pr-tip-title">
                <span className="pr-tip-cat">
                  <Cat small />
                </span>
                {t("launch.herTipTitle")}
              </span>
              <button
                type="button"
                className="pr-tip-x"
                aria-label={t("launch.herTipClose")}
                tabIndex={herTipMuted ? -1 : 0}
                onClick={onDismissHerTip}
              >
                ×
              </button>
            </div>
            <p className="pr-tip-body">
              <Trans t={t} i18nKey="launch.herTipBody" values={{ keys: shortcut }} components={{ kbd: <kbd /> }} />
            </p>
            <div className="pr-tip-foot">
              <button
                type="button"
                className="pr-tip-try"
                data-testid="her-switch-tip-try"
                tabIndex={herTipMuted ? -1 : 0}
                onClick={() => onWho("her")}
              >
                {t("launch.herTipTry")}
                <Icon name="chevR" className="sm" />
              </button>
              <button
                type="button"
                className="pr-tip-ok"
                data-testid="her-switch-tip-dismiss"
                tabIndex={herTipMuted ? -1 : 0}
                onClick={onDismissHerTip}
              >
                {t("launch.herTipDismiss")}
              </button>
            </div>
          </div>
        )}
        <button
          className="pr-a pr-agent"
          data-who="agent"
          aria-pressed={who === "agent"}
          aria-label={t("launch.roleAgent")}
          title={who === "agent" ? agentTooltip : t("launch.toAgent", { keys: shortcut })}
          onClick={() => onWho("agent")}
        >
          <AgentTiles presence={presence} />
        </button>
        <button
          className="pr-a pr-her"
          data-who="her"
          aria-pressed={who === "her"}
          aria-label={t("launch.roleHer")}
          title={who === "her" ? undefined : t("launch.toHer", { keys: shortcut })}
          onClick={() => onWho("her")}
        >
          <Cat small={false} greet={who === "her"} />
        </button>
      </div>
      <div className="pr-name" data-testid="presence-name">
        {t(who === "her" ? "launch.roleHer" : "launch.roleAgent")}
        {statusPill}
      </div>
    </div>
  );
}

/** What a new conversation with Her asks, and where she is; offline, that the message waits for her machine. */
export function HerAsk({
  top,
  machine,
  envs,
  rise,
  onMachine,
}: {
  top: ReactNode;
  machine: Machine;
  envs: Machine[];
  rise: boolean;
  onMachine: (id: string) => void;
}) {
  const { t } = useTranslation("thread");
  const label = (
    <>
      <Cat small />
      <span className="lbl">{t("launch.herWhere", { machine: machine.machineName })}</span>
      {!reachable(machine) && <span className="pr-off">· {t("launch.offlineQueues")}</span>}
    </>
  );
  return (
    <div className="th-ask">
      {top}
      <h1 key="her" className={rise ? "pr-rise" : undefined}>
        {t("launch.herAsk")}
      </h1>
      {envs.length > 1 ? (
        <MenuButton
          className={`th-on pr-where ${rise ? "pr-rise" : ""}`}
          style={{ "--d": "90ms" } as CSSProperties}
          below
          title={t("launch.environment")}
          testid="launch-her-where"
          label={
            <>
              {label}
              <Icon name="chevR" />
            </>
          }
        >
          {(close) => (
            <>
              <div className="mgh">{t("launch.environment")}</div>
              {envs.map((m) => (
                <button
                  key={m.machineId}
                  className="mi"
                  role="menuitemradio"
                  aria-checked={m.machineId === machine.machineId}
                  tabIndex={-1}
                  data-testid={`machine-item-${m.machineName}`}
                  onMouseMove={(e) => e.currentTarget.focus()}
                  onClick={() => (close(), onMachine(m.machineId))}
                >
                  <span className="ck">{m.machineId === machine.machineId && <Icon name="check" className="sm" />}</span>
                  <DeviceIcon machine={m} />
                  {reachable(m) ? (
                    <span>{m.machineName}</span>
                  ) : (
                    <span className="two">
                      {m.machineName}
                      <span>{t("launch.offlineQueues")}</span>
                    </span>
                  )}
                </button>
              ))}
            </>
          )}
        </MenuButton>
      ) : (
        <span className={`th-on pr-where ${rise ? "pr-rise" : ""}`} style={{ "--d": "90ms" } as CSSProperties} data-testid="launch-her-where">
          {label}
        </span>
      )}
    </div>
  );
}

/** Guidance shown on the Agent side when the selected machine has no ready coding agents (empty or signed-out). */
export function AgentEmptyAsk({
  top,
  presence,
  machineName,
  machinePicker,
  hasHer,
  rise,
  onSetupAgent,
  onLoginAgent,
  onTryHer,
  onEnableHer,
}: {
  top: ReactNode;
  presence: AgentPresence;
  machineName: string;
  machinePicker: ReactNode;
  hasHer: boolean;
  rise: boolean;
  onSetupAgent: () => void;
  onLoginAgent: (agentId: string) => void;
  onTryHer: () => void;
  onEnableHer: () => void;
}) {
  const { t } = useTranslation("thread");
  const signedOutId = presence.signedOut[0];
  const signedOutName = signedOutId ? codingAgentTitle(signedOutId) : "";

  return (
    <div className="th-ask" data-testid={signedOutId ? "agent-signedout-ask" : "agent-empty-ask"}>
      {top}
      <h1 key={signedOutId ? "signedout" : "empty"} className={rise ? "pr-rise" : undefined}>
        {signedOutId
          ? t("launch.signedOutTitle", { agent: signedOutName })
          : t("launch.emptyAgentTitle")}
      </h1>
      <p className={`pr-empty-sub ${rise ? "pr-rise" : ""}`} style={{ "--d": "60ms" } as CSSProperties}>
        {signedOutId
          ? t("launch.signedOutDesc", { agent: signedOutName, machine: machineName })
          : t("launch.emptyAgentDesc", { machine: machineName })}
      </p>
      <div className={`pr-cta-row ${rise ? "pr-rise" : ""}`} style={{ "--d": "110ms" } as CSSProperties}>
        {signedOutId ? (
          <>
            <button type="button" className="btn primary pr-cta" data-testid="launch-login-agent" onClick={() => onLoginAgent(signedOutId)}>
              {t("launch.signedOutAction", { agent: signedOutName })}
            </button>
            <button type="button" className="btn pr-cta" data-testid="launch-manage-agents" onClick={onSetupAgent}>
              {t("launch.signedOutManage")}
            </button>
          </>
        ) : (
          <>
            <button type="button" className="btn primary pr-cta" data-testid="launch-setup-agent" onClick={onSetupAgent}>
              <Icon name="plus" className="sm" />
              {t("launch.emptyAgentAction")}
            </button>
            {hasHer ? (
              <button type="button" className="btn pr-cta" data-testid="launch-try-her" onClick={onTryHer}>
                {t("launch.emptyAgentTryHer")}
              </button>
            ) : (
              <button type="button" className="btn pr-cta" data-testid="launch-enable-her" onClick={onEnableHer}>
                {t("launch.setupHerCardTitle")}
              </button>
            )}
          </>
        )}
      </div>
      {machinePicker}
    </div>
  );
}

/** Dual-asleep onboarding view when neither coding agents nor Her are connected yet (Style A). */
export function BothEmptyAsk({
  machinePicker,
  onSetupAgent,
  onEnableHer,
}: {
  machinePicker: ReactNode;
  onSetupAgent: () => void;
  onEnableHer: () => void;
}) {
  const { t } = useTranslation("thread");
  const emptyPresence: AgentPresence = { ready: [], signedOut: [], known: true };
  return (
    <div className="th-ask pr-both-empty" data-testid="launch-both-empty">
      <div className="pr" data-testid="presence">
        <div className="pr-pair pr-dual-asleep">
          <button type="button" className="pr-a pr-agent" aria-label={t("launch.setupAgentCardTitle")} onClick={onSetupAgent}>
            <AgentTiles presence={emptyPresence} />
          </button>
          <button type="button" className="pr-a pr-her" aria-label={t("launch.setupHerCardTitle")} onClick={onEnableHer}>
            <Cat small={false} mood="asleep" />
          </button>
        </div>
      </div>
      <h1>{t("launch.bothEmptyTitle")}</h1>
      <p className="pr-empty-sub">{t("launch.bothEmptyDesc")}</p>
      <div className="pr-setup-cards">
        <button type="button" className="pr-scard" data-testid="setup-card-agent" onClick={onSetupAgent}>
          <div className="pr-scard-top">
            <span className="pr-scard-ico">
              <Icon name="terminal" />
            </span>
            <span className="pr-scard-go">
              {t("launch.setupAgentCardGo")}
              <Icon name="chevR" className="sm" />
            </span>
          </div>
          <div className="pr-scard-text">
            <b>{t("launch.setupAgentCardTitle")}</b>
            <span>{t("launch.setupAgentCardDesc")}</span>
          </div>
          <div className="pr-scard-logos" aria-hidden="true">
            <AgentLogo agent="claude" size={16} />
            <AgentLogo agent="codex" size={16} />
            <AgentLogo agent="cursor" size={16} />
            <AgentLogo agent="gemini" size={16} />
            <em>{t("launch.setupAgentCardMore")}</em>
          </div>
        </button>
        <button type="button" className="pr-scard" data-testid="setup-card-her" onClick={onEnableHer}>
          <div className="pr-scard-top">
            <span className="pr-scard-ico pr-scard-her-ico">
              <Cat small mood="asleep" />
            </span>
            <span className="pr-scard-go">
              {t("launch.setupHerCardGo")}
              <Icon name="chevR" className="sm" />
            </span>
          </div>
          <div className="pr-scard-text">
            <b>{t("launch.setupHerCardTitle")}</b>
            <span>{t("launch.setupHerCardDesc")}</span>
          </div>
        </button>
      </div>
      {machinePicker}
    </div>
  );
}
