import { useCallback, useEffect, useState, useSyncExternalStore } from "react";
import { useTranslation } from "react-i18next";
import type { RpcClient, SessionView } from "@hermesh/her-client";
import type { BotSummary, BrowserStatus, ConfigEdit, PermissionMode } from "@hermesh/her-protocol";
import type { Machine } from "@hermesh/proto/local";
import { local } from "../api";
import { useComputerUse } from "../her-computer/ComputerUse";
import { computerUseView, type ComputerUseView, type PermissionRow } from "../her-computer/status";
import { Icon } from "../icons";
import { herAnswers } from "../skew";
import { errorText, useStore } from "../store";
import { allSitesEdits, browserPillState, browsers, chromeName, controlEdits, defaultEdits, extensionEdits, type Browsers } from "./abilities";
import { useHer } from "./context";
import { permissionDesc, permissionTitle } from "./format";
import { MenuButton, MenuItem } from "./menus";

const modes: PermissionMode[] = ["bypass-permissions", "accept-edits", "manual"];

/** Dismissed in-chat capability cards, by machine id, for the life of the window. */
const dismissed = new Set<string>();
const dismissListeners = new Set<() => void>();
export function dismissInline(machineId: string) {
  dismissed.add(machineId);
  for (const l of dismissListeners) l();
}
function useInlineDismissed(machineId: string): boolean {
  return useSyncExternalStore(
    (l) => {
      dismissListeners.add(l);
      return () => void dismissListeners.delete(l);
    },
    () => dismissed.has(machineId),
  );
}

export type HerCapabilities = {
  browser: Browsers | null;
  extensionConnected: boolean;
  browserLabel: string;
  computer: ComputerUseView;
  refreshBrowser: () => Promise<void>;
  writeConfig: (edits: ConfigEdit[]) => Promise<void>;
};

/**
 * Live browser, site-access and local computer-use status for a Her environment: shared by Cold
 * Start's permissions step, the in-chat onboarding card, and the status bar below the composer.
 */
export function useHerCapabilities(machine: Machine | undefined, rpc: RpcClient | null): HerCapabilities {
  const [browser, setBrowser] = useState<Browsers | null>(null);
  const desktop = useComputerUse(machine?.local ? machine.machineId : "");
  const computer: ComputerUseView = machine?.local ? computerUseView(desktop, window.hermesh?.macos ?? 0) : { kind: "none" };

  const refreshBrowser = useCallback(async () => {
    if (!rpc || (machine && herAnswers(machine, "browser/status") === false)) return;
    try {
      const [status, config] = await Promise.all([rpc.request("browser/status", {}), rpc.request("config/read", {})]);
      setBrowser(browsers(status as BrowserStatus, config.config));
    } catch {
      // Environment still starting or older her without browser/status.
    }
  }, [rpc, machine]);

  useEffect(() => {
    setBrowser(null);
    if (!rpc) return;
    let live = true;
    const read = () => {
      if (!machine || herAnswers(machine, "browser/status") !== false) {
        Promise.all([rpc.request("browser/status", {}), rpc.request("config/read", {})]).then(
          ([status, config]) => live && setBrowser(browsers(status as BrowserStatus, config.config)),
          () => {},
        );
      }
    };
    read();
    const offConfig = rpc.on("config/changed", read);
    const offBrowser = rpc.on("browser/changed", read);
    return () => {
      live = false;
      offConfig();
      offBrowser();
    };
  }, [rpc, machine?.machineId]);

  const writeConfig = useCallback(
    async (edits: ConfigEdit[]) => {
      if (!rpc || edits.length === 0) return;
      await rpc.request("config/write", { layer: "user", edits });
      await refreshBrowser();
    },
    [rpc, refreshBrowser],
  );

  const extensionConnected = browser !== null && (browser.yours === "on" || browser.yours === "ready");
  const browserLabel = browser?.chrome ? chromeName(browser.chrome) : "Google Chrome";
  return { browser, extensionConnected, browserLabel, computer, refreshBrowser, writeConfig };
}

export { browserPillState };

/**
 * Inside the Chrome connection & site-access dialog (both Cold Start's .fr-sheet and the Her page's
 * HerDialog): guides connecting the local extension via browser/open_setup, then immediately offers
 * Full Access to All Sites (`browser.sites."*" = "act"`) so signed-in pages don't ask on every host.
 */
export function ChromeSetupContent({
  rpc,
  browser,
  browserLabel,
  recommendFullSites = true,
  onWriteConfig,
  onClose,
}: {
  rpc: RpcClient | null;
  browser: Browsers | null;
  browserLabel: string;
  recommendFullSites?: boolean;
  onWriteConfig: (edits: ConfigEdit[]) => Promise<void>;
  onClose: () => void;
}) {
  const { t } = useTranslation("her");
  const st = useStore();
  const connected = browser !== null && (browser.yours === "on" || browser.yours === "ready");
  const [siteAccess, setSiteAccess] = useState<"act" | "ask">(() =>
    browser?.yours === "on" ? (browser.allSites === "act" ? "act" : "ask") : recommendFullSites ? "act" : "ask",
  );
  const [defaultYours, setDefaultYours] = useState<boolean>(() => (browser?.yours === "on" ? browser.opensInYours : true));
  const [busy, setBusy] = useState(false);
  const [opened, setOpened] = useState(false);
  const [error, setError] = useState("");

  useEffect(() => {
    if (browser?.yours === "on") {
      setSiteAccess(browser.allSites === "act" ? "act" : "ask");
      setDefaultYours(browser.opensInYours);
    }
  }, [browser?.yours, browser?.allSites, browser?.opensInYours]);

  const openSetup = async () => {
    if (!rpc) return;
    setBusy(true);
    setError("");
    try {
      await rpc.request("browser/open_setup", { what: "extensions_page" });
      await rpc.request("browser/open_setup", { what: "extension_folder" });
      setOpened(true);
      st.show(t("caps.chromeSheet.openedToast"));
    } catch (e) {
      setError(errorText(e));
    } finally {
      setBusy(false);
    }
  };

  const save = async () => {
    setBusy(true);
    setError("");
    try {
      const edits: ConfigEdit[] = [
        ...extensionEdits(true, browser?.legacyBackend ?? false),
        ...allSitesEdits(siteAccess),
        ...defaultEdits(defaultYours),
        ...(browser && !browser.controlling ? controlEdits(true) : []),
      ];
      await onWriteConfig(edits);
      st.show(t("caps.chromeSheet.savedToast"));
      onClose();
    } catch (e) {
      setError(errorText(e));
    } finally {
      setBusy(false);
    }
  };

  const stop = async () => {
    setBusy(true);
    setError("");
    try {
      await onWriteConfig(extensionEdits(false, browser?.legacyBackend ?? false));
    } catch (e) {
      setError(errorText(e));
    } finally {
      setBusy(false);
    }
  };

  if (connected) {
    return (
      <div className="cap-sheet-in" data-testid="her-chrome-connected">
        <div className="cap-sheet-top">
          <div>
            <h3>{t("caps.chromeSheet.connectedTitle")}</h3>
            <p className="sub">{t("caps.chromeSheet.connectedSub", { browser: browserLabel })}</p>
          </div>
          <button type="button" className="tb" aria-label={t("panel.close")} title={t("panel.close")} onClick={onClose}>
            <Icon name="x" />
          </button>
        </div>

        <div className="cap-step ok">
          <span className="cap-step-n ok">
            <Icon name="check" />
          </span>
          <div className="cap-step-t">
            <b>{t("caps.chromeSheet.handshakeOk", { browser: browserLabel })}</b>
            <span>{t("caps.chromeSheet.handshakeNote")}</span>
          </div>
          {browser?.yours === "on" && (
            <button type="button" className="btn" disabled={busy} onClick={() => void stop()}>
              {t("caps.chromeSheet.stopUsing")}
            </button>
          )}
        </div>

        <div className="cap-sec-lbl">
          <span>{t("caps.chromeSheet.sitesHeading")}</span>
          <em>{t("caps.chromeSheet.sitesPrivateNote")}</em>
        </div>
        <div className="cap-modes" role="radiogroup" aria-label={t("caps.chromeSheet.sitesHeading")}>
          <button
            type="button"
            role="radio"
            aria-checked={siteAccess === "act"}
            className={`cap-mcard ${siteAccess === "act" ? "on" : ""}`}
            data-testid="her-site-access-full"
            onClick={() => setSiteAccess("act")}
          >
            <div className="cap-mcard-h">
              <span className="cap-mcard-i">
                <Icon name="bolt" />
              </span>
              <b>{t("caps.chromeSheet.sitesFullTitle")}</b>
              <span className="cap-rec">{t("caps.recommended")}</span>
              <span className="cap-radio">{siteAccess === "act" && <Icon name="check" />}</span>
            </div>
            <p>{t("caps.chromeSheet.sitesFullDesc")}</p>
          </button>
          <button
            type="button"
            role="radio"
            aria-checked={siteAccess === "ask"}
            className={`cap-mcard ${siteAccess === "ask" ? "on" : ""}`}
            data-testid="her-site-access-ask"
            onClick={() => setSiteAccess("ask")}
          >
            <div className="cap-mcard-h">
              <span className="cap-mcard-i">
                <Icon name="shield" />
              </span>
              <b>{t("caps.chromeSheet.sitesAskTitle")}</b>
              <span className="cap-radio">{siteAccess === "ask" && <Icon name="check" />}</span>
            </div>
            <p>{t("caps.chromeSheet.sitesAskDesc")}</p>
          </button>
        </div>

        <label className="cap-chk">
          <input type="checkbox" checked={defaultYours} onChange={(e) => setDefaultYours(e.target.checked)} />
          <span>{t("caps.chromeSheet.defaultYours", { browser: browserLabel })}</span>
        </label>

        {error && <p className="cap-err">{error}</p>}
        <div className="sheet-foot">
          <button type="button" className="btn" disabled={busy} onClick={onClose}>
            {t("sheet.cancel")}
          </button>
          <button type="button" className="btn primary" disabled={busy} data-testid="her-chrome-save" onClick={() => void save()}>
            {t("caps.chromeSheet.saveDone")}
          </button>
        </div>
      </div>
    );
  }

  return (
    <div className="cap-sheet-in" data-testid="her-chrome-connect">
      <div className="cap-sheet-top">
        <div>
          <h3>{t("caps.chromeSheet.connectTitle")}</h3>
          <p className="sub">{t("caps.chromeSheet.connectSub")}</p>
        </div>
        <button type="button" className="tb" aria-label={t("panel.close")} title={t("panel.close")} onClick={onClose}>
          <Icon name="x" />
        </button>
      </div>

      <div className="cap-step">
        <span className="cap-step-n ok">
          <Icon name="check" />
        </span>
        <div className="cap-step-t">
          <b>{t("caps.chromeSheet.step1Title")}</b>
          <span>{t("caps.chromeSheet.step1Desc")}</span>
        </div>
      </div>

      <div className="cap-step">
        <span className="cap-step-n">2</span>
        <div className="cap-step-t">
          <b>{t("caps.chromeSheet.step2Title")}</b>
          <span>{opened ? t("caps.chromeSheet.waitingHint") : t("caps.chromeSheet.step2Desc")}</span>
        </div>
        <button type="button" className="btn primary" disabled={!rpc || busy} data-testid="her-chrome-open-both" onClick={() => void openSetup()}>
          {t("caps.chromeSheet.openBoth")}
        </button>
      </div>

      {error && <p className="cap-err">{error}</p>}
      <div className="sheet-foot">
        <span className="cap-foot-note">{t("caps.chromeSheet.builtinFallbackNote")}</span>
        <button type="button" className="btn push" onClick={onClose}>
          {t("caps.chromeSheet.later")}
        </button>
      </div>
    </div>
  );
}

/** Inside the computer-use permission dialog on macOS. */
export function MacControlContent({ rows, onClose }: { rows: PermissionRow[]; onClose: () => void }) {
  const { t } = useTranslation("her");
  const { t: tc } = useTranslation("computer");
  const allReady = rows.length > 0 && rows.every((r) => r.granted);
  return (
    <div className="cap-sheet-in" data-testid="her-computer-sheet">
      <div className="cap-sheet-top">
        <div>
          <h3>{t("caps.macSheet.title")}</h3>
          <p className="sub">{t("caps.macSheet.sub")}</p>
        </div>
        <button type="button" className="tb" aria-label={t("panel.close")} title={t("panel.close")} onClick={onClose}>
          <Icon name="x" />
        </button>
      </div>
      <div className="fgroup">
        {rows.map((r) => (
          <div className="frow" key={r.kind}>
            <div className="ft">
              <span className="fn">{tc(r.list)}</span>
              <span className="fdesc">{tc(`${r.kind}Desc`)}</span>
            </div>
            {r.granted ? (
              <span className="cap-ok">
                <Icon name="check" />
                {tc("granted")}
              </span>
            ) : (
              <button type="button" className="btn primary" onClick={() => window.hermesh?.openComputerPermission(r.kind)}>
                {tc("open")}
              </button>
            )}
          </div>
        ))}
      </div>
      <div className="sheet-foot">
        {allReady && (
          <span className="cap-ok">
            <Icon name="check" />
            {t("caps.macSheet.allReady")}
          </span>
        )}
        <button type="button" className="btn primary push" onClick={onClose}>
          {t("caps.macSheet.done")}
        </button>
      </div>
    </div>
  );
}

/**
 * The two capability rows (Browser Control + Computer Use) shared by Cold Start Step 4 and the
 * in-chat onboarding card.
 */
export function CapabilitiesRows({
  caps,
  onOpenChrome,
  onOpenComputer,
  compact = false,
}: {
  caps: HerCapabilities;
  onOpenChrome: () => void;
  onOpenComputer: () => void;
  compact?: boolean;
}) {
  const { t } = useTranslation("her");
  const { t: tc } = useTranslation("computer");
  const b = caps.browser;
  const chromeOn = b?.yours === "on";
  const allSitesFull = chromeOn && b.allSites === "act";
  const builtinOn = !b || b.controlling || !!b.program;
  const rows = caps.computer.kind === "permissions" ? caps.computer.rows : null;
  const doneCount = rows ? rows.filter((r) => r.granted).length : 0;
  const macReady = !!rows && rows.length > 0 && doneCount === rows.length;

  return (
    <div className={`cap-list ${compact ? "compact" : ""}`}>
      <div className="cap-row" data-testid="her-cap-browser">
        <span className="cap-tile blue">
          <Icon name="web" />
        </span>
        <div className="cap-row-t">
          <div className="cap-row-n">
            <b>{t("caps.browserTitle")}</b>
            {builtinOn && (
              <span className="cap-mini ok">
                <Icon name="check" />
                {t("caps.builtinReady")}
              </span>
            )}
            {caps.extensionConnected && (
              <span className="cap-mini ok">
                <Icon name="check" />
                {t("caps.chromeConnected")}
              </span>
            )}
            {chromeOn && (
              <span className={`cap-mini ${allSitesFull ? "ok" : "warn"}`}>
                {allSitesFull && <Icon name="bolt" />}
                {t(allSitesFull ? "caps.allSitesFull" : "caps.allSitesAsk")}
              </span>
            )}
          </div>
          <div className="cap-row-d">
            {chromeOn
              ? t(allSitesFull ? "caps.browserDescFull" : "caps.browserDescAsk", { browser: caps.browserLabel })
              : t("caps.browserDescOff")}
          </div>
        </div>
        <button
          type="button"
          className={`btn ${!chromeOn || !allSitesFull ? "primary" : ""}`}
          data-testid="her-cap-browser-btn"
          onClick={onOpenChrome}
        >
          {chromeOn ? t(allSitesFull ? "caps.sitePermsDone" : "caps.turnOnSitePerms") : t("caps.installChrome")}
        </button>
      </div>

      {rows && (
        <div className="cap-row" data-testid="her-cap-computer">
          <span className="cap-tile plum">
            <Icon name="laptop" />
          </span>
          <div className="cap-row-t">
            <div className="cap-row-n">
              <b>{t("caps.computerTitle")}</b>
              {rows.map((r) => (
                <span key={r.kind} className={`cap-mini ${r.granted ? "ok" : ""}`}>
                  {r.granted && <Icon name="check" />}
                  {tc(r.list)}
                </span>
              ))}
            </div>
            <div className="cap-row-d">{t(macReady ? "caps.computerDescReady" : "caps.computerDescNeed")}</div>
          </div>
          {macReady ? (
            <span className="cap-ok">
              <Icon name="check" />
              {t("caps.computerGranted", { done: doneCount, total: rows.length })}
            </span>
          ) : (
            <button type="button" className="btn" data-testid="her-cap-computer-btn" onClick={onOpenComputer}>
              {doneCount > 0 ? t("caps.computerContinue", { done: doneCount, total: rows.length }) : t("caps.computerAuthorize")}
            </button>
          )}
        </div>
      )}
    </div>
  );
}

/**
 * Shown right under Her's greeting once a model is connected in-chat (ModelOnboarding.tsx), when
 * Cold Start was skipped or a new environment was added.
 */
export function InlineCapabilitiesCard({ bot, mode }: { bot: BotSummary; mode: PermissionMode }) {
  const { t } = useTranslation("her");
  const her = useHer();
  const id = her.machine.machineId;
  const hidden = useInlineDismissed(id);
  const caps = useHerCapabilities(her.machine, her.env.rpc);
  if (hidden) return null;

  const chooseMode = (next: PermissionMode) => {
    if (next === mode) return;
    void her.run(async () => {
      await local.setHerAssistantMode({ machineId: id, botId: bot.id, permissionMode: next });
      if (next === "bypass-permissions" && caps.browser && !caps.browser.controlling && caps.browser.program) {
        await caps.writeConfig(controlEdits(true));
      }
    }, next === "bypass-permissions" ? t("access.done", { name: bot.name }) : undefined);
  };

  return (
    <div className="inline-caps" data-testid="her-inline-caps">
      <div className="inline-caps-h">
        <b>
          <Icon name="bolt" />
          {t("caps.inlineTitle")}
        </b>
        <button type="button" className="link" onClick={() => dismissInline(id)}>
          {t("caps.inlineDismiss")}
        </button>
      </div>
      <div className="cap-modes" role="radiogroup" aria-label={t("panel.permissionMode")}>
        <button
          type="button"
          role="radio"
          aria-checked={mode === "bypass-permissions"}
          className={`cap-mcard ${mode === "bypass-permissions" ? "on" : ""}`}
          data-testid="her-inline-mode-full"
          onClick={() => chooseMode("bypass-permissions")}
        >
          <div className="cap-mcard-h">
            <span className="cap-mcard-i">
              <Icon name="bolt" />
            </span>
            <b>{permissionTitle("bypass-permissions")}</b>
            <span className="cap-rec">{t("caps.recommended")}</span>
            <span className="cap-radio">{mode === "bypass-permissions" && <Icon name="check" />}</span>
          </div>
          <p>{t("caps.fullShortDesc")}</p>
        </button>
        <button
          type="button"
          role="radio"
          aria-checked={mode === "manual"}
          className={`cap-mcard ${mode === "manual" ? "on" : ""}`}
          data-testid="her-inline-mode-ask"
          onClick={() => chooseMode("manual")}
        >
          <div className="cap-mcard-h">
            <span className="cap-mcard-i">
              <Icon name="shield" />
            </span>
            <b>{permissionTitle("manual")}</b>
            <span className="cap-radio">{mode === "manual" && <Icon name="check" />}</span>
          </div>
          <p>{t("caps.askShortDesc")}</p>
        </button>
      </div>
      <CapabilitiesRows
        caps={caps}
        compact
        onOpenChrome={() => her.setSheet({ kind: "chrome" })}
        onOpenComputer={() => her.setSheet({ kind: "computer" })}
      />
    </div>
  );
}

/**
 * Always-visible permission mode & capability bar under Her's composer: lets the owner see and
 * switch permission mode, Chrome/site-access and computer use in one click without hunting under
 * Her's avatar.
 */
export function ComposerMeta({ bot, view, onApprovePending }: { bot: BotSummary; view: SessionView; onApprovePending?: () => void }) {
  const { t } = useTranslation("her");
  const her = useHer();
  const mode = view.info.permission_mode;
  const caps = useHerCapabilities(her.machine, her.env.rpc);
  const bPill = browserPillState(caps.browser);
  const rows = caps.computer.kind === "permissions" ? caps.computer.rows : null;
  const macReady = !!rows && rows.length > 0 && rows.every((r) => r.granted);

  const chooseMode = (next: PermissionMode) => {
    if (next === mode) return;
    if (next === "bypass-permissions") {
      her.setSheet({ kind: "access", bot, onApproved: onApprovePending });
      return;
    }
    void her.run(() => local.setHerAssistantMode({ machineId: her.machine.machineId, botId: bot.id, permissionMode: next }));
  };

  return (
    <div className="cmp-meta" data-testid="her-composer-meta">
      <MenuButton
        className={`mode-pill ${mode === "bypass-permissions" ? "full" : mode === "manual" ? "ask" : "edits"}`}
        title={t("panel.permissionMode")}
        label={
          <span className="mode-pill-in" data-testid="her-mode-pill">
            <Icon name={mode === "bypass-permissions" ? "bolt" : "shield"} />
            <span>{permissionTitle(mode)}</span>
            <Icon name="chevD" className="chev" />
          </span>
        }
      >
        {(close) =>
          modes.map((m) => (
            <MenuItem
              key={m}
              checked={m === mode}
              label={m === "bypass-permissions" ? `${permissionTitle(m)} (${t("caps.recommended")})` : permissionTitle(m)}
              desc={permissionDesc(m)}
              onClick={() => (close(), chooseMode(m))}
            />
          ))
        }
      </MenuButton>

      {herAnswers(her.machine, "browser/status") !== false && (
        <button
          type="button"
          className={`cap-pill ${bPill.tone}`}
          data-testid="her-browser-pill"
          onClick={() => her.setSheet({ kind: "chrome" })}
        >
          <i className="cap-dot" aria-hidden="true" />
          <span>{t(`caps.${bPill.key}`)}</span>
        </button>
      )}

      {rows && (
        <button
          type="button"
          className={`cap-pill ${macReady ? "ok" : "off"}`}
          data-testid="her-computer-pill"
          onClick={() => her.setSheet({ kind: "computer" })}
        >
          <i className="cap-dot" aria-hidden="true" />
          <span>{t(macReady ? "caps.pillComputerOn" : "caps.pillComputerOff")}</span>
        </button>
      )}
    </div>
  );
}
