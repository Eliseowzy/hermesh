import { useState } from "react";
import { useTranslation } from "react-i18next";
import { local } from "../api";
import { Icon } from "../icons";
import { useStore } from "../store";
import { copy, More } from "./common";
import { canShare } from "../share/model";
import { NicknameRow } from "../share/SettingsShare";

/**
 * Account: who this Mac belongs to, as a portrait at the top (the name others see, the account
 * under it); the nickname; the service it connects to and its web console; signing out.
 * Addresses and commands are folded under Advanced. The trusted devices are a page of their own
 * (Devices.tsx).
 */
export function Account() {
  const { t } = useTranslation("settings");
  const st = useStore();
  const s = st.status;
  const [advanced, setAdvanced] = useState(false);
  if (s?.machineOnly) return <MachineAccount />;
  const user = s?.account || window.hermesh?.userName || "—";
  const relay = s?.relayUrl ?? "";
  const host = URL.canParse(relay) ? new URL(relay).host : relay;
  const addr = s?.connectAddress ?? "";
  // Signing out keeps this Mac's machine, its sessions and Her (docs/cold-start-prd.md §7.4); a
  // device the others removed leaves instead.
  const signOut = () =>
    s?.removed
      ? st.set({
          sheet: {
            kind: "confirm",
            title: t("account.signOutTitle"),
            message: t("account.signOutRemovedMessage"),
            button: t("account.signOutButton"),
            run: async () => {
              await local.leave({});
              window.close();
            },
          },
        })
      : st.set({
          sheet: {
            kind: "confirm",
            title: t("account.signOutAsk"),
            message: t("account.signOutBody"),
            button: t("account.signOutButton"),
            safe: true,
            run: () => local.signOut({}),
            done: t("account.signedOutToast"),
          },
        });
  const signedIn = !!s?.initialized && !s.signedOut;
  const signedOut = !!s?.initialized && s.signedOut;
  const canUseAnother = signedOut && !s?.removed;
  if (!signedIn)
    return (
      <div className="form">
        <div className="set-hero acct-hero">
          <span className="av out" aria-hidden="true"><Icon name="user" /></span>
          <b>{t(signedOut ? "account.signedOut" : "account.notSignedIn")}</b>
          <span className="sub set-hero-desc">{signedOut && s.account ? t("account.lastAccount", { account: s.account }) : t("account.signedOutBody")}</span>
          <div className="acct-hero-acts">
            <button className="btn primary" onClick={() => st.set({ sheet: { kind: "signIn", way: "official" } })}>
              {t(signedOut ? "account.signInAgain" : "account.signIn")}
            </button>
            {canUseAnother && (
              <button className="btn" onClick={() => st.set({ sheet: { kind: "signIn", way: "another" } })}>{t("account.useAnother")}</button>
            )}
          </div>
        </div>
        <p className="set-note acct-note">
          {t("account.localNote")}{" "}
          <button className="link" onClick={() => st.set({ sheet: { kind: "signIn", way: "own" } })}>{t("account.useOwnServer")}</button>
        </p>
      </div>
    );
  // The name others see first, as on a profile; the account it signs in with under it.
  const nickname = canShare(st.sharing) ? (st.sharing?.accountName ?? "") : "";
  return (
    <div className="form">
      <div className="set-hero acct-hero">
        <span className="av" aria-hidden="true">{(nickname || user).slice(0, 1).toUpperCase()}</span>
        <b>{nickname || user}</b>
        {nickname && nickname !== user && <span className="sub">{user}</span>}
      </div>
      {canShare(st.sharing) && (
        <div className="fgroup">
          <NicknameRow />
        </div>
      )}
      <div className="fgroup">
        <div className="frow">
          <span className="fl">{t(s?.hosted ? "account.server" : "account.relay")}</span>
          <span className="fv">
            {s?.hosted ? t("account.hosted", { host }) : t("account.ownServer", { host: host || "—" })} <i className={`dotc ${s?.relayConnected ? "on" : "warn"}`} />
            {t(s?.relayConnected ? "account.connected" : "account.notConnected")}
          </span>
        </div>
        {s?.consoleUrl && (
          <div className="frow">
            <div className="ft">
              <div className="fn">{t("account.console")}</div>
              <div className="fdesc">{t("account.consoleDesc")}</div>
            </div>
            <button className="btn sm" onClick={() => window.hermesh?.openExternal(s.consoleUrl)}>
              <Icon name="ext" />
              {t("account.open")}
            </button>
          </div>
        )}
      </div>
      <div className="set-acts">
        <button className="btn" onClick={() => setAdvanced(true)}>{t("account.advancedButton")}</button>
        <span className="push" />
        {s && !s.removed && (
          <button className="btn danger" onClick={() => st.set({ sheet: { kind: "erase" } })}>{t("account.eraseAll")}</button>
        )}
        <button className="btn" onClick={signOut}>{t("account.signOut")}</button>
      </div>
      {advanced && (
        <>
          <div className="sheet-scrim" />
          <div className="sheet set-sheet" role="dialog" aria-label={t("account.advanced")}>
            <h3>{t("account.advanced")}</h3>
            <p className="sub">{t("account.advancedSub")}</p>
            <div className="fgroup">
              <CopyRow k={t("account.ownerId")} text={s?.ownerId ?? ""} />
              {/* Adding an environment and connecting an agent each give their own command; a device joins an own server by its address. */}
              {addr && !s?.hosted && <CopyRow k={t("account.connectAddress")} text={addr} />}
              {/* An own server's MCP address carries its key; the official one is on hermesh.io. */}
              {s?.mcpUrl && !s?.hosted && <CopyRow k={t("account.mcpUrl")} text={s.mcpUrl} />}
            </div>
            <div className="sheet-foot">
              <span className="push" />
              <button className="btn primary" onClick={() => setAdvanced(false)}>{t("account.done")}</button>
            </div>
          </div>
        </>
      )}
    </div>
  );
}

/**
 * A machine only's account: whose it is and where it connects, folded its
 * owner id; it approves nothing and has no devices to list. It can become a
 * trusted device (in the main window), or leave.
 */
function MachineAccount() {
  const { t } = useTranslation("settings");
  const { t: f } = useTranslation("firstrun");
  const st = useStore();
  const s = st.status!;
  const user = window.hermesh?.userName || "—";
  const host = URL.canParse(s.relayUrl) ? new URL(s.relayUrl).host : s.relayUrl;
  const leave = () =>
    st.set({
      sheet: {
        kind: "confirm",
        title: f("machineOnly.leaveTitle"),
        message: f("machineOnly.leaveMessage"),
        button: f("machineOnly.leaveButton"),
        run: async () => {
          await local.leave({});
          window.close();
        },
      },
    });
  return (
    <div className="form">
      <div className="dhero">
        <span className="av xl me" aria-hidden="true">{user.slice(0, 1).toUpperCase()}</span>
        <div>
          <b>{user}</b>
          <span>
            {s.hosted ? t("account.hosted", { host }) : t("account.ownServer", { host: host || "—" })}
            {!s.relayConnected && <span className="warn"> · {t("account.notConnected")}</span>}
          </span>
        </div>
      </div>
      <p className="set-note">{t("account.machineOnlyNote")}</p>
      <More label={t("account.advanced")}>
        <div className="fgroup">
          <div className="frow">
            <span className="fl">{t(s.hosted ? "account.server" : "account.relay")}</span>
            <span className="fv">
              {host || "—"} <i className={`dotc ${s.relayConnected ? "on" : "warn"}`} />
              {t(s.relayConnected ? "account.connected" : "account.notConnected")}
            </span>
          </div>
          <CopyRow k={t("account.ownerId")} text={s.ownerId} />
        </div>
      </More>
      <div className="set-acts">
        <button className="btn" onClick={() => { window.hermesh?.showUpgrade(); setTimeout(() => window.close(), 0); }}>{f("machineOnly.upgrade")}</button>
        <button className="btn danger push" onClick={leave}>{f("machineOnly.leave")}</button>
      </div>
    </div>
  );
}

function CopyRow({ k, text }: { k: string; text: string }) {
  const { t } = useTranslation("settings");
  const st = useStore();
  return (
    <div className="frow">
      <span className="fl">{k}</span>
      <span className="fv">
        <span className="mono sel-text cut">{text || "—"}</span>
        <button className="btn sm" aria-label={t("copyLabel", { label: k })} disabled={!text} onClick={() => copy(st, text)}>
          <Icon name="copy" />
          {t("copy")}
        </button>
      </span>
    </div>
  );
}
